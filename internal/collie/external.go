package collie

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// External sessions are claude / codex / agy running in an ordinary terminal
// (iTerm, VS Code, tmux, an SSH session…) rather than inside herdr. Collie
// cannot type into those terminals, but every agent keeps its conversation on
// disk, so it can show them read-only, and take one over: stop the original
// process and resume the same conversation in a herdr pane, where it becomes
// a normal agent you can talk to from anywhere.
type External struct {
	ID      string    `json:"id"` // "<kind>-<pid>", plus "@machine" on the hub
	Kind    string    `json:"kind"`
	PID     int       `json:"pid"`
	Cwd     string    `json:"cwd"`
	App     string    `json:"app,omitempty"` // the terminal it runs in
	Started time.Time `json:"started"`
	Session string    `json:"session,omitempty"`
	Title   string    `json:"title,omitempty"`
	Updated time.Time `json:"updated,omitempty"`
	Machine string    `json:"machine,omitempty"`
	Status  string    `json:"status,omitempty"` // working | idle | blocked, when the agent says
	// CanSend: a message can go to it where it runs (Claude's peer inbox, the
	// Codex daemon); otherwise ReadOnly says why.
	CanSend  bool   `json:"can_send,omitempty"`
	ReadOnly string `json:"read_only,omitempty"`
	// Live: it runs right now (a process, or a turn the app is running). A
	// desktop app's conversation is listed while it rests too.
	Live bool `json:"live"`
	// CanTakeOver: it can be continued in a herdr pane from here.
	CanTakeOver bool `json:"can_take_over,omitempty"`

	path, format string
	reg          *claudeReg
	desktop      bool   // listed from a desktop app's index (desktop.go)
	via          string // "app": a message goes through the Codex App's message bus
}

type proc struct {
	pid, ppid int
	tty       string
	age       time.Duration
	args      []string
	name      string // what the process is, by its program name
}

// externalKinds maps program names to agent kinds.
var externalKinds = map[string]string{"claude": "claude", "codex": "codex", "agy": "agy", "antigravity": "agy", "cursor-agent": "cursor"}

func listProcs() (map[int]*proc, error) {
	out, err := exec.Command("ps", "-axww", "-o", "pid=,ppid=,tty=,etime=,command=").Output()
	if err != nil {
		return nil, err
	}
	ps := map[int]*proc{}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		p := &proc{pid: pid, ppid: ppid, tty: f[2], age: parseEtime(f[3]), args: f[4:]}
		p.name = progName(p.args)
		ps[pid] = p
	}
	return ps, nil
}

// progName is the program a command line runs; for "node …/codex.js" it is
// the script.
func progName(args []string) string {
	n := strings.TrimPrefix(filepath.Base(args[0]), "-")
	if (n == "node" || n == "bun") && len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		n = filepath.Base(args[1])
	}
	return strings.TrimSuffix(strings.TrimSuffix(n, ".js"), ".mjs")
}

// parseEtime reads ps's [[dd-]hh:]mm:ss.
func parseEtime(s string) time.Duration {
	var d, h, m, sec int
	if i := strings.IndexByte(s, '-'); i >= 0 {
		d, _ = strconv.Atoi(s[:i])
		s = s[i+1:]
	}
	parts := strings.Split(s, ":")
	switch len(parts) {
	case 3:
		h, _ = strconv.Atoi(parts[0])
		m, _ = strconv.Atoi(parts[1])
		sec, _ = strconv.Atoi(parts[2])
	case 2:
		m, _ = strconv.Atoi(parts[0])
		sec, _ = strconv.Atoi(parts[1])
	}
	return time.Duration(((d*24+h)*60+m)*60+sec) * time.Second
}

var shells = map[string]bool{"zsh": true, "bash": true, "fish": true, "sh": true, "login": true, "sudo": true, "su": true, "nu": true, "env": true, "script": true}

// terminalApp names what an agent process runs in, from its ancestors.
func terminalApp(ps map[int]*proc, p *proc) (app string, inHerdr bool) {
	for q, n := ps[p.ppid], 0; q != nil && n < 30; q, n = ps[q.ppid], n+1 {
		name := strings.ToLower(q.name)
		if strings.HasPrefix(name, "herdr") {
			return "", true
		}
		if app == "" && !shells[name] && externalKindOf(q) == "" {
			app = q.name
			switch {
			case strings.HasPrefix(name, "sshd"):
				app = "SSH"
			case strings.HasPrefix(name, "tmux"):
				app = "tmux"
			case strings.HasPrefix(name, "code") || strings.Contains(name, "electron"):
				app = "VS Code"
			case name == "iterm2":
				app = "iTerm2"
			}
		}
		if q.ppid <= 1 {
			break
		}
	}
	return app, false
}

func cwdOf(pids []int) map[int]string {
	m := map[int]string{}
	if runtime.GOOS == "linux" {
		for _, pid := range pids {
			if c, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid)); err == nil {
				m[pid] = c
			}
		}
		return m
	}
	if len(pids) == 0 {
		return m
	}
	ids := make([]string, len(pids))
	for i, p := range pids {
		ids[i] = strconv.Itoa(p)
	}
	out, _ := exec.Command("lsof", "-nP", "-a", "-d", "cwd", "-p", strings.Join(ids, ","), "-Fpn").Output()
	pid := 0
	for _, l := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(l, "p"):
			pid, _ = strconv.Atoi(l[1:])
		case strings.HasPrefix(l, "n") && pid != 0:
			m[pid] = l[1:]
		}
	}
	return m
}

// externalCache keeps discovery cheap when several viewers poll.
type externalSnapshot struct {
	at   time.Time
	list []*External
}

var externalCache struct {
	sync.Mutex // serializes discovery; readers can use the previous snapshot
	snapshot   atomic.Pointer[externalSnapshot]
}

func forgetExternalSessions() {
	externalCache.Lock()
	externalCache.snapshot.Store(nil)
	externalCache.Unlock()
}

// externalSessions finds interactive agents on this machine outside herdr.
func (s *Server) externalSessions() []*External {
	externalCache.Lock()
	defer externalCache.Unlock()
	cached := externalCache.snapshot.Load()
	if cached != nil && time.Since(cached.at) < 4*time.Second {
		return cached.list
	}
	ps, err := listProcs()
	if err != nil {
		return []*External{}
	}
	var cands []*proc
	listed := map[string]bool{}
	for id := range s.activeBridgeCursorSessions() {
		listed[id] = true
	}
	for _, p := range ps {
		// Record cursor sessions currently running inside Collie's ACP bridge
		// so their resting CLI rows are not duplicated in the sidebar.
		if id := collieBridgeCursorSession(p.args); id != "" {
			listed[id] = true
		}
		kind := externalKindOf(p)
		if kind == "" || p.tty == "" || strings.HasPrefix(p.tty, "?") {
			continue
		}
		// One agent can be a wrapper plus its real process; keep the outer one.
		if parent := ps[p.ppid]; parent != nil && externalKindOf(parent) == kind {
			continue
		}
		cands = append(cands, p)
	}
	now := time.Now()
	list := []*External{}
	// Claude registers each interactive process (maybe a wrapper's child).
	regs := s.claudeRegs()
	regOf := map[int]*claudeReg{}
	for pid, r := range regs {
		for q, n := ps[pid], 0; q != nil && n < 4; q, n = ps[q.ppid], n+1 {
			if externalKinds[q.name] == "claude" {
				regOf[q.pid] = r
			}
		}
	}
	type candMeta struct {
		app     string
		inHerdr bool
	}
	metaOf := make([]candMeta, len(cands))
	hasExternalTmuxCodex := false
	for i, p := range cands {
		app, inHerdr := terminalApp(ps, p)
		metaOf[i] = candMeta{app: app, inHerdr: inHerdr}
		if !inHerdr && externalKinds[p.name] == "codex" && app == "tmux" {
			hasExternalTmuxCodex = true
		}
	}
	cwds := map[int]string{}
	pids := make([]int, 0, len(cands))
	for i, p := range cands {
		if metaOf[i].inHerdr {
			if hasExternalTmuxCodex && externalKinds[p.name] == "codex" {
				pids = append(pids, p.pid)
			}
			continue
		}
		if r := regOf[p.pid]; r != nil && r.Cwd != "" {
			cwds[p.pid] = r.Cwd
			continue
		}
		pids = append(pids, p.pid)
	}
	for pid, c := range cwdOf(pids) {
		cwds[pid] = c
	}
	codexDirs := make(map[string]int)
	for _, p := range cands {
		if externalKinds[p.name] == "codex" {
			if c := cwds[p.pid]; c != "" {
				codexDirs[c]++
			}
		}
	}
	tmuxTitles := sync.OnceValue(tmuxPaneTitles)
	threadNames := sync.OnceValue(s.uniqueCodexThreadNames)
	used := map[int]bool{}
	var codex []*External
	for i, p := range cands {
		app, inHerdr := metaOf[i].app, metaOf[i].inHerdr
		if r := regOf[p.pid]; r != nil {
			used[r.PID] = true
		}
		if inHerdr {
			switch externalKindOf(p) {
			case "agy":
				if id := agyConversationArg(p.args); id != "" {
					listed[id] = true
				}
			case "cursor":
				if id := cursorResumeArg(p.args); id != "" {
					listed[id] = true
				}
			}
			continue
		}
		kind := externalKindOf(p)
		e := &External{ID: fmt.Sprintf("%s-%d", kind, p.pid), Kind: kind, PID: p.pid, Cwd: cwds[p.pid], App: app, Started: now.Add(-p.age), Live: true}
		if kind == "codex" {
			handled := false
			if app == "tmux" {
				title := tmuxProcessTitle(ps, p, tmuxTitles())
				handled = s.locateTmuxCodex(e, p, title, threadNames(), codexDirs[e.Cwd] > 1)
			}
			if !handled {
				codex = append(codex, e)
			}
		} else {
			s.locateExternal(e, p)
		}
		e.reg = regOf[p.pid]
		list = append(list, e)
	}
	s.locateExternalCodex(codex)
	for _, e := range list {
		s.reachable(e)
		if e.path != "" && !shouldSkipMacOSBackgroundPath(s.home, e.path) {
			if fi, err := tccPermGuard.stat(e.path); err == nil {
				e.Updated = fi.ModTime()
			}
			if e.format == "cursor-store" {
				if _, newest, ok := cursorStoreFingerprint(e.path); ok && newest.After(e.Updated) {
					e.Updated = newest
				}
			}
			if e.Title == "" {
				e.Title = firstUserLine(e.path, e.format)
			}
		}
		e.CanTakeOver = e.Session != "" && (e.Kind != "cursor" || s.cursorCLIResumeData(e.Session, e.Cwd, e.path))
		if e.Session != "" {
			listed[e.Session] = true
		}
	}
	// The desktop apps' conversations, running or resting (desktop.go).
	list = append(list, s.desktopSessions(regs, listed, now)...)
	// Collie's own workers (a herdr pane while they run, its history after)
	// are listed as Collie's, not as the computer's other sessions. Task-first
	// briefs no longer start with a "[collie]" title prefix, so the transcript
	// body is checked for the stable brief/envelope markers as well.
	kept := list[:0]
	for _, e := range list {
		if collieSession(e.Title) || collieTranscriptMarked(e.path) {
			continue
		}
		kept = append(kept, e)
	}
	list = kept
	if cached != nil {
		prevStarted := make(map[string]time.Time, len(cached.list))
		for _, e := range cached.list {
			if e.Live && !e.Started.IsZero() {
				prevStarted[e.ID] = e.Started
			}
		}
		for _, e := range list {
			if !e.Live {
				continue
			}
			if prev, ok := prevStarted[e.ID]; ok && (!e.desktop || e.Started.Equal(now)) {
				e.Started = prev
			}
		}
	}
	sortSessions(list)
	externalCache.snapshot.Store(&externalSnapshot{at: time.Now(), list: list})
	return list
}

// reachable works out whether a message can reach e where it runs.
func (s *Server) reachable(e *External) {
	switch e.Kind {
	case "claude":
		if e.reg == nil {
			e.ReadOnly = "找不到这个 Claude 会话的登记信息，只能看"
			return
		}
		e.Status = e.reg.state()
		if e.Session == "" {
			e.Session = e.reg.SessionID
		}
		e.CanSend, e.ReadOnly = e.reg.canSend()
	case "codex":
		if e.Session == "" {
			if e.ReadOnly == "" {
				e.ReadOnly = "这个 Codex 还没开始对话：先在那边说第一句，之后就能从这里发消息"
			}
			return
		}
		ids, err := s.codexLoaded()
		switch {
		case err != nil:
			e.ReadOnly = err.Error()
		case !ids[e.Session]:
			e.ReadOnly = "这个 Codex 会话没有在共享后台里运行（旧版本，或用了独立的后台），只能看"
		default:
			e.CanSend = true
		}
	case "cursor":
		e.ReadOnly = "Cursor 不支持从外面发消息；要对话可以在 herdr 里接管"
	default:
		e.ReadOnly = "Antigravity 不支持从外面发消息；要对话可以在 herdr 里接管"
	}
}

var conversationRe = regexp.MustCompile(`^[0-9a-f-]{16,}$`)

// locateExternal finds the conversation file an external agent is writing.
func (s *Server) locateExternal(e *External, p *proc) {
	since := e.Started.Add(-5 * time.Second)
	switch e.Kind {
	case "claude":
		root := envOr("CLAUDE_CONFIG_DIR", filepath.Join(s.home, ".claude"))
		// Claude Code registers each interactive process with its session id.
		var reg struct {
			SessionID string `json:"sessionId"`
		}
		if b, err := tccPermGuard.readFile(filepath.Join(root, "sessions", strconv.Itoa(p.pid)+".json")); err == nil && json.Unmarshal(b, &reg) == nil && reg.SessionID != "" {
			e.Session = reg.SessionID
			if f := findClaudeSessionByID(root, reg.SessionID, e.Cwd); f != "" {
				e.path, e.format = f, "claude"
				return
			}
		}
		if e.Cwd != "" {
			slug := strings.NewReplacer("/", "-", ".", "-", "_", "-").Replace(e.Cwd)
			if f := newestSince(filepath.Join(root, "projects", slug, "*.jsonl"), since); f != "" {
				e.path, e.format = f, "claude"
				e.Session = strings.TrimSuffix(filepath.Base(f), ".jsonl")
			}
		}
	case "agy":
		brain := filepath.Join(s.agyCLIHome(), "brain")
		if id := agyConversationArg(p.args); id != "" {
			if f := s.agyTranscriptByID(brain, id); f != "" {
				e.Session, e.path, e.format = id, f, "agy"
				return
			}
			// Even before the transcript file appears, record the explicit
			// conversation id so the session remains identifiable/takeoverable.
			e.Session = id
		}
		if e.Cwd == "" {
			return
		}
		wantCwd := normPath(e.Cwd)
		index := agyWorkspaces(filepath.Dir(brain))
		var bestAt time.Time
		for id, wss := range index {
			match := false
			for _, w := range wss {
				if normPath(w) == wantCwd {
					match = true
					break
				}
			}
			if !match {
				continue
			}
			f := filepath.Join(brain, id, ".system_generated", "logs", "transcript.jsonl")
			fi, err := tccPermGuard.stat(f)
			if err != nil || fi.ModTime().Before(since) || fi.ModTime().Before(bestAt) || agyTranscriptMeta(f).subagent {
				continue
			}
			e.Session, e.path, e.format, bestAt = id, f, "agy", fi.ModTime()
		}
	case "cursor":
		s.locateExternalCursor(e, p, since)
	}
}

// locateExternalCodex scans rollout headers once per discovery pass. Each
// process uses the newest rollout in its cwd active since its own start.
func (s *Server) locateExternalCodex(sessions []*External) {
	if len(sessions) == 0 {
		return
	}
	const slack = 5 * time.Second
	oldest := sessions[0].Started
	for _, e := range sessions {
		if e.Started.Before(oldest) {
			oldest = e.Started
		}
	}
	cutoff := oldest.Add(-slack)
	type rollout struct {
		path, id string
		updated  time.Time
	}
	latest := map[string]rollout{}
	walkCodexRolloutsRecent(s.codexHome(), cutoff, func(f string, _ os.DirEntry) bool {
		fi, err := tccPermGuard.stat(f)
		if err != nil || fi.ModTime().Before(cutoff) {
			return true
		}
		id, cwd := codexMeta(f)
		if fi.ModTime().After(latest[cwd].updated) {
			latest[cwd] = rollout{f, id, fi.ModTime()}
		}
		return true
	})
	for _, e := range sessions {
		if r, ok := latest[e.Cwd]; ok && !r.updated.Before(e.Started.Add(-slack)) {
			e.path, e.format, e.Session = r.path, "codex", r.id
		}
	}
}

func newestSince(glob string, since time.Time) string {
	files, _ := tccPermGuard.glob(glob)
	var best string
	var at time.Time
	for _, f := range files {
		if fi, err := tccPermGuard.stat(f); err == nil && !fi.ModTime().Before(since) && fi.ModTime().After(at) {
			best, at = f, fi.ModTime()
		}
	}
	return best
}

// codexMeta reads a rollout's session id and cwd from its first line.
func codexMeta(path string) (id, cwd string) {
	f, err := tccPermGuard.open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	line, _ := r.ReadBytes('\n')
	var m struct {
		Payload struct {
			ID  string `json:"id"`
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	json.Unmarshal(line, &m)
	return m.Payload.ID, m.Payload.Cwd
}

// externalByID looks a session up in a list at most a few seconds old.
func (s *Server) externalByID(id string) *External {
	for _, e := range s.externalSessions() {
		if e.ID == id {
			return e
		}
	}
	return nil
}

// viewableByID is for reading only: the list the page just showed is almost
// always still there, so use it rather than look at every process again.
func (s *Server) viewableByID(id string) *External {
	if cached := externalCache.snapshot.Load(); cached != nil && time.Since(cached.at) < time.Minute {
		for _, e := range cached.list {
			if e.ID == id {
				return e
			}
		}
	}
	for _, e := range s.externalSessions() {
		if e.ID == id {
			return e
		}
	}
	return nil
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// ---------------------------------------------------------------- HTTP

// listExternal answers for this machine; the hub adds every connected node's.
func (s *Server) listExternal(w http.ResponseWriter, r *http.Request) {
	list := s.externalSessions()
	if s.node {
		writeJSON(w, 200, map[string]any{"sessions": list})
		return
	}
	all := append([]*External{}, list...)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, m := range s.herdr.Machines() {
		if m.Local || !m.Online {
			continue
		}
		// Answer from the last copy and refresh it behind the scenes: the
		// link to a computer can take a good part of a second each way.
		if cached, fresh := remoteExternal.get(m.ID); cached != nil {
			all = append(all, cached...)
			if !fresh {
				go s.refreshRemoteExternal(m)
			}
			continue
		}
		wg.Add(1)
		go func(m Machine) {
			defer wg.Done()
			got := s.refreshRemoteExternal(m)
			mu.Lock()
			all = append(all, got...)
			mu.Unlock()
		}(m)
	}
	wg.Wait()
	all = s.filterCollieOwnedExternal(all)
	sortSessions(all)
	writeJSONETag(w, r, map[string]any{"sessions": all})
}

// filterCollieOwnedExternal strips external disk sessions that belong to
// Collie's own router or dispatched workers (matched by machine+session across
// both active/historical workers and ended history), preventing stopped workers
// from leaking into the sidebar's "Recent" list.
func (s *Server) filterCollieOwnedExternal(list []*External) []*External {
	if len(list) == 0 || s == nil {
		return list
	}
	workerNames, owned := s.sup.ownedWorkerSessions()
	history.Lock()
	s.loadHistory()
	for _, h := range history.list {
		if h == nil || h.Session == "" {
			continue
		}
		if h.Name == routerName || h.CreatedBy != "" || workerNames[h.Name] {
			owned[workerMachineSessionKey{machine: h.Machine, session: h.Session}] = true
		}
	}
	history.Unlock()
	kept := make([]*External, 0, len(list))
	for _, e := range list {
		if e == nil {
			continue
		}
		if e.Session != "" && owned[workerMachineSessionKey{machine: e.Machine, session: e.Session}] {
			continue
		}
		if collieSession(e.Title) {
			continue
		}
		kept = append(kept, e)
	}
	return kept
}

// remoteExternal is the hub's last copy of each computer's session list.
var remoteExternal = &remoteLists{m: map[string]*remoteList{}}

type remoteLists struct {
	sync.Mutex
	m map[string]*remoteList
}

type remoteList struct {
	at   time.Time
	list []*External
	busy bool
}

const (
	remoteFresh = 2 * time.Second  // younger copies are served as they are
	remoteStale = 60 * time.Second // older ones are not served at all
)

// get: the copy (nil if there is none or it is too old) and whether it is fresh.
func (r *remoteLists) get(machine string) ([]*External, bool) {
	r.Lock()
	defer r.Unlock()
	c := r.m[machine]
	if c == nil || c.list == nil || time.Since(c.at) > remoteStale {
		return nil, false
	}
	return c.list, time.Since(c.at) < remoteFresh || c.busy
}

// refreshRemoteExternal asks a computer for its sessions and keeps the answer.
func (s *Server) refreshRemoteExternal(m Machine) []*External {
	r := remoteExternal
	r.Lock()
	c := r.m[m.ID]
	if c == nil {
		c = &remoteList{}
		r.m[m.ID] = c
	}
	if c.busy {
		list := c.list
		r.Unlock()
		return list
	}
	c.busy = true
	r.Unlock()
	list := s.fetchRemoteExternal(m)
	r.Lock()
	c.busy = false
	if list != nil {
		c.at, c.list = time.Now(), list
	}
	r.Unlock()
	return list
}

func (s *Server) fetchRemoteExternal(m Machine) []*External {
	client, err := s.herdr.Client(m.ID)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://node/api/external", nil)
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var body struct {
		Sessions []*External `json:"sessions"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return nil
	}
	for _, e := range body.Sessions {
		e.ID, e.Machine = join(e.ID, m.ID), m.ID
	}
	if body.Sessions == nil {
		body.Sessions = []*External{}
	}
	return body.Sessions
}

// externalSnapshot returns the same initial view as the live stream in a
// finite response, for viewers still waiting for the first complete SSE event.
func (s *Server) externalSnapshot(w http.ResponseWriter, r *http.Request) {
	e := s.viewableByID(r.PathValue("id"))
	if e == nil || e.path == "" {
		writeJSON(w, 404, map[string]any{"error": "没有找到这个会话的记录"})
		return
	}
	tr := newTranscript(e.path, e.format)
	tr.openTail()
	var ms msgSync
	writeJSON(w, 200, ms.patch(tr))
}

// streamExternal follows an external agent's conversation, read-only.
func (s *Server) streamExternal(w http.ResponseWriter, r *http.Request) {
	e := s.viewableByID(r.PathValue("id"))
	if e == nil {
		writeJSON(w, 404, map[string]any{"error": "这个会话已经结束了"})
		return
	}
	sse, ok := newSSE(w)
	if !ok {
		return
	}
	send := func(ev string, v any) bool { b, _ := json.Marshal(v); return sse.send(ev, b) == nil }
	if !send("meta", map[string]any{"structured": e.path != ""}) {
		return
	}
	var tr *transcript
	var ms msgSync
	if e.path != "" {
		tr = newTranscript(e.path, e.format)
		tr.openTail()
	}
	first, beat := true, time.Now()
	checked := time.Now()
	for {
		if tr != nil && (tr.update() || first) {
			if p := ms.patch(tr); p != nil {
				if !send("patch", p) {
					return
				}
				beat = time.Now()
			}
		}
		first = false
		if time.Since(checked) >= time.Second {
			checked = time.Now()
			if !e.desktop && !alive(e.PID) {
				send("gone", map[string]any{})
				return
			}
		}
		if time.Since(beat) > 15*time.Second {
			sse.comment()
			beat = time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// takeOverExternal stops an external agent and resumes its conversation in a
// new herdr pane on the same machine, in the same directory.
func (s *Server) takeOverExternal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if strings.HasPrefix(id, "ag-cli-") {
		if _, busy := s.agyResuming.LoadOrStore(id, true); busy {
			writeJSON(w, 409, map[string]any{"error": "正在恢复这个会话"})
			return
		}
		defer s.agyResuming.Delete(id)
		// A second viewer or a terminal may already have resumed it.
		forgetExternalSessions()
		defer forgetExternalSessions()
	} else if strings.HasPrefix(id, "cu-cli-") {
		if _, busy := s.cursorResuming.LoadOrStore(id, true); busy {
			writeJSON(w, 409, map[string]any{"error": "正在恢复这个会话"})
			return
		}
		defer s.cursorResuming.Delete(id)
		forgetExternalSessions()
		defer forgetExternalSessions()
	}
	e := s.externalByID(id)
	if e == nil {
		writeJSON(w, 404, map[string]any{"error": "这个会话已经结束了"})
		return
	}
	if e.Session == "" || e.Cwd == "" {
		writeJSON(w, 409, map[string]any{"error": "找不到这个会话的记录，没法在 herdr 里续上"})
		return
	}
	if !e.CanTakeOver {
		writeJSON(w, 409, map[string]any{"error": "这个会话要在 " + e.App + " 里继续"})
		return
	}
	args := resumeArgs(e.Kind, e.Session)
	// Two processes writing one conversation would garble it: stop the
	// original first, the way Ctrl-C would, and give it a moment to save.
	if e.PID > 0 && alive(e.PID) {
		syscall.Kill(e.PID, syscall.SIGINT)
		for i := 0; i < 30 && alive(e.PID); i++ {
			if i == 10 {
				syscall.Kill(e.PID, syscall.SIGTERM)
			}
			time.Sleep(200 * time.Millisecond)
		}
		if alive(e.PID) {
			writeJSON(w, 409, map[string]any{"error": "原来的进程没有退出（PID " + strconv.Itoa(e.PID) + "），请先在那个终端里退出它"})
			return
		}
	}
	forgetExternalSessions()
	if e.Kind == "cursor" {
		if err := s.prepareCursorACPResume(e.Session, e.Cwd, e.Title, e.path); err != nil {
			writeJSON(w, 409, map[string]any{"error": "无法准备 Cursor 会话数据：" + err.Error()})
			return
		}
	}
	name := e.Kind + "-" + strconv.Itoa(e.PID)
	if e.PID == 0 {
		name = e.Kind + "-" + strings.SplitN(e.Session, "-", 2)[0]
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	pane, ws, err := s.startAgent(ctx, "", kinds[e.Kind], name, e.Cwd, name, args)
	var he *HerdrError
	if err != nil && !(errors.As(err, &he) && he.Code == "agent_not_ready") {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"pane_id": pane, "workspace_id": ws, "name": name})
}

// sortSessions puts running sessions first (newest created first with stable
// ID tie-breaker), then resting sessions by most recently active.
func sortSessions(list []*External) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Live != list[j].Live {
			return list[i].Live
		}
		if list[i].Live {
			if !list[i].Started.Equal(list[j].Started) {
				return list[i].Started.After(list[j].Started)
			}
			return list[i].ID < list[j].ID
		}
		ai, aj := lastActive(list[i]), lastActive(list[j])
		if !ai.Equal(aj) {
			return ai.After(aj)
		}
		return list[i].ID < list[j].ID
	})
}

func lastActive(e *External) time.Time {
	if e.Updated.After(e.Started) {
		return e.Updated
	}
	return e.Started
}

// collieSession: a conversation Collie started, recognised by its first
// message (a worker's brief, or the event batches Collie delivers).
func collieSession(title string) bool {
	t := strings.TrimSpace(title)
	return strings.HasPrefix(t, "[collie]") || strings.HasPrefix(t, "You are worker ")
}

// collieTranscriptMarkers are stable substrings that only appear in prompts
// Collie itself delivered: the task-first brief's collaboration footer, the
// legacy role-override brief opening, the Router event-batch headers and the
// Router session preamble. They are matched in the transcript's head so a
// Worker conversation whose first line is now the bare task body is still
// recognised as Collie-owned and kept out of the computer's external list.
var collieTranscriptMarkers = []string{
	workerBriefFooterHeading, // "Local collaboration notes" (new task-first briefs)
	`You are worker "`,       // legacy role-override briefs still on disk
	"[collie] 1 new event",   // Router single-event envelope
	"new events (batched)",   // Router multi-event envelope ("[collie] N new events (batched)")
	"[collie] Follow-up",     // legacy Worker follow-up batch headers
	"Follow-up (ref #t",      // clean Worker follow-up header
	"[collie] Session start.",
	"Scheduled offline memory-maintenance session", // Dream offline memory session
}

var collieFollowBatchRe = regexp.MustCompile(`(?m)^Follow-ups \(\d+\):\n\nRef #t\d+:`)

var collieMarkCache = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

// collieTranscriptMarked reports whether the head of a transcript file
// contains a Collie-delivered prompt marker. Results are cached by path: the
// identifying prompt lives in the first message and is immutable.
func collieTranscriptMarked(path string) bool {
	if path == "" {
		return false
	}
	collieMarkCache.Lock()
	marked, ok := collieMarkCache.m[path]
	collieMarkCache.Unlock()
	if ok {
		return marked
	}
	f, err := tccPermGuard.open(path)
	if err != nil {
		return false
	}
	headText, _ := io.ReadAll(io.LimitReader(f, 1<<20))
	f.Close()
	sHead := string(headText)
	for _, marker := range collieTranscriptMarkers {
		if strings.Contains(sHead, marker) {
			marked = true
			break
		}
	}
	if !marked && collieFollowBatchRe.MatchString(sHead) {
		marked = true
	}
	collieMarkCache.Lock()
	if len(collieMarkCache.m) > 2000 {
		collieMarkCache.m = map[string]bool{}
	}
	collieMarkCache.m[path] = marked
	collieMarkCache.Unlock()
	return marked
}

// revealExternal brings the session up in the app it runs in, on this
// computer: Claude's desktop app opens it where it waits for you (its own
// dialogs can only be answered there), the Codex App opens the thread.
func (s *Server) revealExternal(w http.ResponseWriter, r *http.Request) {
	e := s.viewableByID(r.PathValue("id"))
	if e == nil {
		writeJSON(w, 404, map[string]any{"error": "这个会话已经结束了"})
		return
	}
	if runtime.GOOS != "darwin" {
		writeJSON(w, 409, map[string]any{"error": "只能在 Mac 上打开 " + e.App})
		return
	}
	var link string
	switch {
	case e.Kind == "claude" && strings.HasPrefix(e.ID, "cd-"):
		link = "claude://code/needs-input?source=collie&session=" + url.QueryEscape("local_"+strings.TrimPrefix(e.ID, "cd-"))
	case e.Kind == "codex" && e.via == "app" && e.Session != "":
		link = "codex://threads/" + url.PathEscape(e.Session)
	default:
		writeJSON(w, 409, map[string]any{"error": "这个会话没法从这里在 " + e.App + " 里打开"})
		return
	}
	if err := exec.CommandContext(r.Context(), "open", link).Run(); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
