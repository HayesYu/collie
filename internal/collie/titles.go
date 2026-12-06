package collie

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Each agent names its own session: claude puts the topic in the terminal
// title, codex keeps thread names in session_index.jsonl, antigravity keeps
// titles in conversation_summaries.db. Those beat names like "agy-1".
// The files live on the agent's machine, so every machine reads its own and
// the hub collects them from the nodes.

var genericTitles = map[string]bool{"": true, "claude": true, "claude code": true, "codex": true, "agy": true, "antigravity": true, "doubao": true, "cursor": true, "cursor-agent": true, "pi": true, "omp": true, "oh-my-pi": true, "bash": true, "zsh": true}

// isPathLikeTerminalTitle reports whether raw looks like a filesystem path or
// executable command line leaked as a terminal title (including clipped titles
// whose leading slash was already stripped by an earlier cleanTitle pass).
func isPathLikeTerminalTitle(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
		return false
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return false
	}
	first := strings.TrimRight(fields[0], "…")
	if first == "" {
		return false
	}
	if len(fields) == 1 && (strings.HasPrefix(first, "/") || strings.HasPrefix(first, "~/")) {
		return true
	}
	if !strings.Contains(first, "/") {
		return false
	}
	for _, r := range first {
		if r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("/._-+~:@", r)) {
			return false
		}
	}
	norm := strings.TrimLeft(first, "/")
	normLow := strings.ToLower(norm)
	if strings.HasSuffix(normLow, "/collie") || strings.HasSuffix(normLow, "/collie.exe") ||
		strings.Contains(normLow, "/.local/bin/") || strings.Contains(normLow, "/usr/local/bin/") ||
		strings.Contains(normLow, "/usr/bin/") {
		return true
	}
	slashes := strings.Count(norm, "/")
	if slashes >= 2 {
		seg0 := normLow[:strings.IndexByte(normLow, '/')]
		switch seg0 {
		case "home", "users", "usr", "opt", "var", "tmp", "mnt", "volumes", "root", "bin", "sbin", "etc", "private", "library", "applications":
			return true
		}
		if strings.HasPrefix(seg0, "data") && len(seg0) > 4 {
			allDigits := true
			for i := 4; i < len(seg0); i++ {
				if seg0[i] < '0' || seg0[i] > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				return true
			}
		}
	}
	return strings.HasPrefix(first, "/") && slashes >= 3
}

// isDirtyTerminalTitle reports whether t is a raw bridge launch command or
// filesystem/binary path terminal title that should never be shown or persisted
// as a session title.
func isDirtyTerminalTitle(t string) bool {
	raw := strings.TrimSpace(t)
	if raw == "" {
		return false
	}
	if isBridgeTerminalTitle(raw) || isPathLikeTerminalTitle(raw) {
		return true
	}
	trimmed := strings.TrimSpace(strings.TrimLeftFunc(raw, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }))
	return trimmed != "" && (isBridgeTerminalTitle(trimmed) || isPathLikeTerminalTitle(trimmed))
}

// cleanTitle drops the spinner/status glyphs claude puts in front of the topic
// and rejects bridge launch command lines or filesystem path terminal titles.
func cleanTitle(t string) string {
	if isDirtyTerminalTitle(t) {
		return ""
	}
	t = strings.TrimLeftFunc(t, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	t = strings.TrimSpace(t)
	if genericTitles[strings.ToLower(t)] {
		return ""
	}
	return clip(t, 60)
}

var codexNames struct {
	sync.Mutex
	mod    time.Time
	m      map[string]string
	byName map[string]string
}

func (s *Server) codexThreadName(id string) string {
	s.loadCodexNames()
	codexNames.Lock()
	defer codexNames.Unlock()
	return codexNames.m[id]
}

func (s *Server) codexIDByName(name string) string {
	s.loadCodexNames()
	codexNames.Lock()
	defer codexNames.Unlock()
	return codexNames.byName[name]
}

func (s *Server) loadCodexNames() {
	path := filepath.Join(envOr("CODEX_HOME", filepath.Join(s.home, ".codex")), "session_index.jsonl")
	fi, err := tccPermGuard.stat(path)
	if err != nil {
		return
	}
	codexNames.Lock()
	defer codexNames.Unlock()
	if !fi.ModTime().Equal(codexNames.mod) {
		m, byName := map[string]string{}, map[string]string{}
		if f, err := tccPermGuard.open(path); err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 64<<10), 1<<20)
			for sc.Scan() {
				var e struct {
					ID   string `json:"id"`
					Name string `json:"thread_name"`
				}
				if json.Unmarshal(sc.Bytes(), &e) == nil && e.ID != "" {
					m[e.ID] = e.Name // later lines are renames
					byName[e.Name] = e.ID
				}
			}
			f.Close()
		}
		codexNames.mod, codexNames.m, codexNames.byName = fi.ModTime(), m, byName
	}
}

var agyTitles struct {
	sync.Mutex
	home string
	at   time.Time
	m    map[string]string
}

func (s *Server) agyTitle(id string) string {
	agyTitles.Lock()
	defer agyTitles.Unlock()
	if agyTitles.home != s.home || time.Since(agyTitles.at) > 5*time.Second {
		agyTitles.home, agyTitles.at = s.home, time.Now()
		m := map[string]string{}
		// Read desktop app first, then CLI so CLI overrides when both exist.
		roots := []string{filepath.Join(s.home, ".gemini", "antigravity")}
		if cli := s.agyCLIHome(); cli != roots[0] {
			roots = append(roots, cli)
		}
		cutoff := time.Now().Add(-7 * 24 * time.Hour).UTC().Format("2006-01-02 15:04:05")
		for _, root := range roots {
			path := filepath.Join(root, "conversation_summaries.db")
			if !tccPermGuard.probeFile(path) {
				continue
			}
			db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(2000)")
			if err != nil {
				continue
			}
			if rows, err := db.Query(`SELECT conversation_id, title FROM conversation_summaries WHERE last_modified_time > ?`, cutoff); err == nil {
				for rows.Next() {
					var cid, t string
					if rows.Scan(&cid, &t) == nil && t != "" {
						m[cid] = t
					}
				}
				rows.Close()
			}
			db.Close()
		}
		agyTitles.m = m
	}
	return agyTitles.m[id]
}

// paneSession is what a machine knows about one of its agents' sessions.
type paneSession struct {
	Title   string        `json:"title,omitempty"`
	Session string        `json:"session,omitempty"` // id to resume it by
	Run     *[2]string    `json:"run,omitempty"`     // model, effort it was started with
	Todo    *TodoProgress `json:"todo,omitempty"`    // latest structured todo progress while working
}

// localSessions maps this machine's agent panes (local ids) to their sessions.
func (s *Server) localSessions(ctx context.Context) map[string]paneSession {
	out := map[string]paneSession{}
	agents, err := s.herdr.Agents(ctx)
	if err != nil {
		return out
	}
	if panes, err := s.herdr.Panes(ctx); err == nil {
		alive := map[string]bool{}
		for _, p := range panes {
			alive[p.ID] = true
		}
		s.herdr.pruneRuns(alive, func(m string) bool { return m == "" })
	}
	// Pass 1: record live agent names and claim all explicit herdr sessions
	// before any heuristic guess runs so an unbound pane can never steal a
	// sibling pane's explicit session.
	s.recordLiveHerdrSessions(agents)
	for _, a := range agents {
		local, machine := split(a.PaneID)
		if machine != "" {
			continue
		}
		sess := ""
		if a.Session != nil {
			if id := sessionID(a.Session.Kind, a.Session.Value); !strings.ContainsAny(id, "/") {
				sess = id
			}
		}
		kind := deref(a.Agent)
		var t string
		var txPath, txFormat string
		var metaRun *[2]string
		switch kind {
		case "claude":
			if sess == "" {
				if p, f := s.findTranscript("claude", "", "", local, deref(a.Cwd)); p != "" {
					txPath, txFormat = p, f
					sess = claudeSessionID(p)
				}
			}
		case "codex":
			if sess == "" {
				if tt := codexTitlePart(a.TerminalTitle); cleanTitle(tt) != "" {
					if id := s.codexIDByName(tt); id != "" {
						if p, ok := s.canBindCodexTitleSession(local, deref(a.Cwd), id); ok {
							txPath, txFormat = p, "codex"
							sess = id
							claimTranscript(p, local)
						}
					}
				}
			}
			if sess == "" {
				if p, f := s.findTranscript("codex", "", "", local, deref(a.Cwd)); p != "" {
					txPath, txFormat = p, f
					sess = codexSessionID(p)
				}
			}
			t = s.codexThreadName(sess)
		case "agy":
			if sess == "" {
				// Antigravity doesn't tell herdr its conversation; pair it like the chat view does.
				if p, f := s.findTranscript("agy", "", "", local, deref(a.Cwd)); p != "" {
					txPath, txFormat = p, f
					sess = filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(p))))
				}
			}
			t = s.agyTitle(sess)
		default:
			if kind != "" && kind != "claude" {
				if meta, ok := readACPPaneMeta(s.bridgeTranscriptDir(kind), local); ok {
					if sess == "" {
						sess = meta.SessionID
					}
					if meta.Title != "" {
						t = meta.Title
					}
					if meta.Path != "" {
						txPath, txFormat = meta.Path, "acp"
					}
					if m, e := strings.TrimSpace(meta.Model), cleanEffortForView(meta.Effort); m != "" || e != "" {
						r := [2]string{m, e}
						metaRun = &r
					}
				}
			}
		}
		if t = cleanTitle(t); t == "" {
			tt := a.TerminalTitle
			if kind == "codex" {
				// codex titles its terminal "<thread name> | <user>"
				tt = codexTitlePart(tt)
			}
			t = cleanTitle(tt)
		}
		var todo *TodoProgress
		if a.AgentStatus == "working" && deref(a.Name) != routerName && kind != "" {
			if txPath == "" {
				if a.Session != nil && a.Session.Value != "" {
					txPath, txFormat = s.findTranscript(kind, a.Session.Kind, a.Session.Value, local, deref(a.Cwd))
				} else if sess != "" {
					txPath, txFormat = s.findTranscript(kind, "id", sess, local, deref(a.Cwd))
				} else {
					txPath, txFormat = s.findTranscript(kind, "", "", local, deref(a.Cwd))
				}
			}
			if txPath != "" {
				todo = transcriptTodoProgress(txPath, txFormat)
			}
		}
		run, _ := s.herdr.Run(local)
		if run == nil && metaRun != nil {
			run = metaRun
		}
		if t != "" || sess != "" || run != nil || todo != nil {
			out[local] = paneSession{Title: t, Session: sess, Run: run, Todo: todo}
		}
	}
	return out
}

func (s *Server) getTitles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"sessions": s.titlesFor("", r.Context())})
}

// titlesFor returns the cached titles of one machine ("" = this one) and
// refreshes them in the background, so building the state never waits.
type titleCache struct {
	at      time.Time
	m       map[string]paneSession
	loading bool
}

var titles = struct {
	sync.Mutex
	by map[string]*titleCache
}{by: map[string]*titleCache{}}

func forgetTitlePane(pane string) {
	if pane == "" {
		return
	}
	local, machine := split(pane)
	titles.Lock()
	defer titles.Unlock()
	c := titles.by[machine]
	if c == nil || c.m == nil {
		return
	}
	if _, ok := c.m[local]; !ok {
		return
	}
	// Copy-on-write so concurrent readers of the previously returned map never race.
	cp := make(map[string]paneSession, len(c.m)-1)
	for k, v := range c.m {
		if k != local {
			cp[k] = v
		}
	}
	c.m = cp
}

func (s *Server) titlesFor(machine string, ctx context.Context) map[string]paneSession {
	titles.Lock()
	c := titles.by[machine]
	if c == nil {
		c = &titleCache{}
		titles.by[machine] = c
	}
	stale := time.Since(c.at) > 4*time.Second && !c.loading
	if stale {
		c.loading = true
	}
	m := c.m
	titles.Unlock()
	if !stale {
		return m
	}
	load := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		var got map[string]paneSession
		if machine == "" {
			got = s.localSessions(ctx)
		} else if client, err := s.herdr.Client(machine); err == nil {
			req, _ := http.NewRequestWithContext(ctx, "GET", "http://node/api/titles", nil)
			if resp, err := client.Do(req); err == nil {
				var body struct {
					Sessions map[string]paneSession `json:"sessions"`
				}
				if json.NewDecoder(resp.Body).Decode(&body) == nil && body.Sessions != nil {
					for k, ps := range body.Sessions {
						if isDirtyTerminalTitle(ps.Title) {
							ps.Title = ""
							body.Sessions[k] = ps
						}
					}
					got = body.Sessions
				}
				resp.Body.Close()
			}
		}
		titles.Lock()
		c.loading, c.at = false, time.Now()
		if got != nil {
			c.m = got
		}
		titles.Unlock()
	}
	if m == nil {
		load() // first time: worth the wait
		titles.Lock()
		m = c.m
		titles.Unlock()
		return m
	}
	go load()
	return m
}

// freeName picks an unused handle like "claude-2" for an agent the human
// didn't name; the UI shows the session's title instead.
func (s *Server) freeName(ctx context.Context, kind string) string {
	base := kind
	if base == "antigravity" {
		base = "agy"
	} else if base == "cursor-agent" {
		base = "cursor"
	} else if base == "oh-my-pi" {
		base = "omp"
	}
	taken := map[string]bool{}
	if agents, err := s.herdr.Agents(ctx); err == nil {
		for _, a := range agents {
			taken[deref(a.Name)] = true
		}
	}
	for i := 1; ; i++ {
		if n := base + "-" + strconv.Itoa(i); !taken[n] {
			return n
		}
	}
}
