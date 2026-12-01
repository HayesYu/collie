package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Dreaming: while Collie sleeps (nightly, or on demand) a separate session
// reviews what happened since the last dream (the chat with the human and
// Collie's own session logs), tidies memory/, and performs safe environment
// and resource hygiene (silently cleaning provably safe leftovers while only
// inventorying anything risky for the human). Collie then wakes up in a fresh
// session.

const (
	dreamName             = "collie-dream"
	dreamLabel            = "collie · dream"
	activeDreamKVKey      = "active_dream"
	lastDreamOutcomeKVKey = "last_dream_outcome"
)

type activeDreamMarker struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason,omitempty"`
}

type dreamRun struct {
	at        time.Time
	started   bool // the dream session is up and has its prompt
	worked    bool
	idleAt    time.Time
	reason    string
	blockedAt time.Time
	told      bool
}

func (sp *Super) dreaming() bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.dream != nil
}

func (sp *Super) lastDream() time.Time {
	if sp.db == nil {
		return time.Time{}
	}
	var raw string
	if sp.db.QueryRow(`SELECT v FROM kv WHERE k='last_dream'`).Scan(&raw) == nil {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (sp *Super) setLastDream(t time.Time) {
	if sp.db == nil {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES('last_dream',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, t.Format(time.RFC3339))
}

func (sp *Super) setLastDreamOutcome(outcome string) {
	if sp.db == nil || outcome == "" {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, lastDreamOutcomeKVKey, outcome)
}

func (sp *Super) setActiveDream(at time.Time, reason string) {
	if sp.db == nil {
		return
	}
	b, err := json.Marshal(activeDreamMarker{At: at, Reason: reason})
	if err != nil {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, activeDreamKVKey, string(b))
}

func (sp *Super) clearActiveDream() {
	if sp.db == nil {
		return
	}
	sp.db.Exec(`DELETE FROM kv WHERE k=?`, activeDreamKVKey)
}

func (sp *Super) loadActiveDream() (activeDreamMarker, bool) {
	if sp.db == nil {
		return activeDreamMarker{}, false
	}
	var raw string
	if sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, activeDreamKVKey).Scan(&raw) != nil || strings.TrimSpace(raw) == "" {
		return activeDreamMarker{}, false
	}
	var m activeDreamMarker
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return activeDreamMarker{}, true
	}
	return m, true
}

// recoverActiveDream cleans up any orphan dream workspace left behind if the
// hub restarted mid-dream, clears the SQLite active_dream marker, and advances
// the nightly watermark so a crashed nightly run cannot spin in a loop.
func (sp *Super) recoverActiveDream(ctx context.Context) {
	marker, ok := sp.loadActiveDream()
	if !ok {
		sp.mu.Lock()
		sp.activeDreamPending = false
		sp.mu.Unlock()
		return
	}
	sp.mu.Lock()
	if sp.dream != nil {
		sp.activeDreamPending = false
		sp.mu.Unlock()
		return
	}
	sp.mu.Unlock()

	closed := 0
	if sp.s != nil && sp.s.herdr != nil {
		wss, err := sp.s.herdr.Workspaces(ctx)
		if err != nil {
			// Keep the marker until herdr responds so orphan workspaces are not leaked.
			sp.mu.Lock()
			sp.activeDreamPending = true
			sp.mu.Unlock()
			return
		}
		for _, ws := range wss {
			if _, m := split(ws.ID); ws.Label == dreamLabel && m == "" {
				if sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": ws.ID}, nil) == nil {
					closed++
				}
			}
		}
	}

	sp.clearActiveDream()
	if marker.Reason == "nightly" {
		wm := time.Now()
		if !marker.At.IsZero() && time.Since(marker.At) > 3*time.Hour {
			wm = marker.At
		}
		if sp.lastDream().Before(wm) {
			sp.setLastDream(wm)
		}
	}
	sp.setLastDreamOutcome("recovered")
	sp.mu.Lock()
	sp.activeDreamPending = false
	if closed > 0 {
		sp.routerLaunchAt = time.Time{}
		sp.addEntryLocked("event", mainThread, "Hub 重启后已自动清理上次未完成的整理记忆工作区", "", "info")
	}
	sp.mu.Unlock()
	log.Printf("dream: recovered active_dream marker after hub restart (closed=%d, reason=%s)", closed, marker.Reason)
}

// dreamAtLocked parses the nightly time ("04:00" by default; "off" disables).
func (sp *Super) dreamAtLocked() (h, m int, ok bool) {
	v := sp.st.Settings.DreamAt
	if v == "" {
		v = "04:00"
	}
	if v == "off" {
		return 0, 0, false
	}
	if _, err := fmt.Sscanf(v, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 4, 0, true
	}
	return h, m, true
}

// nextDream is when the nightly dream is due next (zero when off).
func (sp *Super) nextDream(now time.Time) time.Time {
	sp.mu.Lock()
	h, m, ok := sp.dreamAtLocked()
	sp.mu.Unlock()
	if !ok {
		return time.Time{}
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	if !sp.lastDream().Before(t) || now.After(t.Add(3*time.Hour)) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

// somethingHappenedLocked: was there any conversation since t?
func (sp *Super) somethingHappenedLocked(t time.Time) bool {
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e.At.Before(t) {
			return false
		}
		if e.Role == "user" || e.Role == "collie" {
			return true
		}
	}
	return false
}

// checkDream runs every tick: drives a dream in progress, or starts the nightly one.
func (sp *Super) checkDream(ctx context.Context, live map[string]liveAgent, queued bool) {
	sp.mu.Lock()
	d := sp.dream
	pendingRecovery := sp.activeDreamPending
	sp.mu.Unlock()
	if pendingRecovery && d == nil {
		sp.recoverActiveDream(ctx)
	}
	if d != nil {
		sp.driveDream(ctx, d, live)
		return
	}
	now := time.Now()
	next := sp.nextDream(now)
	if next.IsZero() || now.Before(next) || now.After(next.Add(3*time.Hour)) {
		return
	}
	a, alive := live[routerName]
	sp.mu.Lock()
	busy := sp.handover != nil || sp.hubUpdating || sp.st.Settings.Paused || queued || !sp.routerAskedAt.IsZero() ||
		(alive && a.Status != "idle" && a.Status != "done")
	happened := sp.somethingHappenedLocked(sp.lastDream())
	sp.mu.Unlock()
	if busy {
		return
	}
	if !happened {
		sp.setLastDream(now) // a quiet day: nothing to dream about
		sp.setLastDreamOutcome("skipped")
		return
	}
	sp.StartDream(ctx, "nightly")
}

// StartDream puts Collie to sleep and starts the dream session.
func (sp *Super) StartDream(ctx context.Context, reason string) error {
	sp.mu.Lock()
	if sp.hubUpdating {
		sp.mu.Unlock()
		return errors.New("Hub 正在更新重启，请稍后再整理记忆")
	}
	if sp.dream != nil || sp.handover != nil {
		sp.mu.Unlock()
		return errors.New("Collie 正在整理记忆")
	}
	sp.dream = &dreamRun{at: time.Now(), reason: reason}
	kind := sp.st.Settings.RouterKind
	args := sp.dreamArgsLocked()
	at := sp.dream.at
	entry := sp.addEntryLocked("event", mainThread, "Collie 睡一会儿，回顾最近的对话、整理记忆（做梦）", "", "info")
	sp.mu.Unlock()
	sp.setActiveDream(at, reason)

	go func() {
		bg, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		fail := func(err error) {
			log.Printf("dream: %v", err)
			sp.closeWorkspaces(context.Background(), dreamLabel)
			sp.clearActiveDream()
			if reason == "nightly" {
				// Always advance nightly watermark on failure to avoid a 2-minute retry spin.
				sp.setLastDream(time.Now())
			}
			sp.setLastDreamOutcome("failed")
			sp.mu.Lock()
			sp.dream = nil
			sp.addEntryLocked("event", mainThread, "整理记忆没能开始："+err.Error(), "", "error")
			sp.mu.Unlock()
		}
		// Collie's current session ends here; its log is part of what gets reviewed.
		if live, ok := sp.liveAgents(bg); ok {
			if a, ok := live[routerName]; ok && a.Session != "" {
				k := normalizeRouterLiveKind(a.Kind)
				e := &Ended{Kind: k, Cwd: sp.routerDir(), Name: routerName, Session: a.Session, Ended: time.Now(),
					Title: "Collie · 做梦前的会话（" + time.Now().Format("01-02 15:04") + "）"}
				sp.s.remember(e)
				sp.mu.Lock()
				entry.Ref = "h:" + e.ID
				sp.changed()
				sp.mu.Unlock()
			}
		}
		sp.closeWorkspaces(bg, routerLabel)
		sp.closeWorkspaces(bg, dreamLabel)
		if err := sp.writeRouterFiles(); err != nil {
			log.Printf("router files: %v", err)
		}
		if err := sp.writeDreamInput(); err != nil {
			fail(err)
			return
		}
		os.MkdirAll(filepath.Join(sp.routerDir(), "dreams"), 0o700)
		dreamKind := kinds[kind]
		if dreamKind == "" {
			dreamKind = kind
		}
		if _, _, err := sp.s.startAgent(bg, "", dreamKind, dreamName, sp.routerDir(), dreamLabel, args); err != nil {
			var he *HerdrError
			if !(errors.As(err, &he) && he.Code == "agent_not_ready") {
				fail(err)
				return
			}
		}
		migrate := ""
		if sp.legacyMemory() {
			migrate = "\nFirst: " + migrateNote + "\n"
		}
		sp.mu.Lock()
		askPerms := sp.st.Settings.AskPermissions
		sp.mu.Unlock()
		prompt := renderDreamPrompt(journalName(at), sp.cliBin(), upFrontBudget>>10, migrate, askPerms)
		deadline := time.Now().Add(90 * time.Second)
		for {
			err := sp.s.herdr.Prompt(bg, dreamName, prompt)
			var he *HerdrError
			if err == nil {
				break
			}
			if !errors.As(err, &he) || (he.Code != "agent_not_ready" && he.Code != "agent_not_found") || time.Now().After(deadline) {
				sp.closeWorkspaces(context.Background(), dreamLabel)
				fail(err)
				return
			}
			time.Sleep(2 * time.Second)
		}
		sp.mu.Lock()
		if sp.dream != nil {
			sp.dream.started = true
		}
		sp.mu.Unlock()
	}()
	return nil
}

func (sp *Super) driveDream(ctx context.Context, d *dreamRun, live map[string]liveAgent) {
	sp.mu.Lock()
	started := d.started
	sp.mu.Unlock()
	if !started {
		if time.Since(d.at) > 5*time.Minute { // the launcher goroutine is stuck
			sp.finishDream(ctx, d, false)
		}
		return
	}
	a, alive := live[dreamName]
	if alive && a.Status == "blocked" {
		sp.trustOwnDir(ctx, a.Pane)
		sp.mu.Lock()
		if d.blockedAt.IsZero() {
			d.blockedAt = time.Now()
		} else if !d.told && time.Since(d.blockedAt) > time.Minute {
			d.told = true
			sp.addEntryLocked("event", mainThread, "Collie 整理记忆时停在一个确认上，点这里看看", dreamName, "blocked")
		}
		sp.mu.Unlock()
	} else {
		sp.mu.Lock()
		d.blockedAt = time.Time{}
		sp.mu.Unlock()
	}
	sp.mu.Lock()
	switch {
	case alive && a.Status == "working":
		d.worked, d.idleAt = true, time.Time{}
	case alive && (a.Status == "idle" || a.Status == "done") && d.idleAt.IsZero():
		d.idleAt = time.Now()
	}
	worked, idleAt := d.worked, d.idleAt
	sp.mu.Unlock()
	wait := time.Since(d.at)
	switch {
	case worked && !idleAt.IsZero() && time.Since(idleAt) > 6*time.Second:
		sp.finishDream(ctx, d, true)
	case !alive && worked, wait > 25*time.Minute, !worked && !idleAt.IsZero() && time.Since(idleAt) > 2*time.Minute:
		sp.finishDream(ctx, d, worked)
	}
}

func (sp *Super) finishDream(ctx context.Context, d *dreamRun, ok bool) {
	sp.closeWorkspaces(ctx, dreamLabel)
	sp.clearActiveDream()
	summary, skills, fixes := "", "", ""
	if ok {
		sp.setLastDream(time.Now())
		sp.setLastDreamOutcome("ok")
		journal := filepath.Join(sp.routerDir(), "dreams", journalName(d.at)+".md")
		summary = dreamSummary(journal)
		skills = dreamLineAny(journal, dreamSkillsPrefix, dreamSkillsPrefixEN)
		fixes = dreamLineAny(journal, dreamFixPrefix, dreamFixPrefixEN)
	} else {
		if d != nil && d.reason == "nightly" {
			// Advance nightly watermark on failure too so the 3-hour window does not spin every 2 minutes.
			sp.setLastDream(time.Now())
		}
		sp.setLastDreamOutcome("failed")
	}
	sp.mu.Lock()
	sp.dream = nil
	sp.routerLaunchAt = time.Time{}
	switch {
	case !ok:
		sp.addEntryLocked("event", mainThread, "这次整理记忆没有完成，Collie 先醒过来了", "", "error")
	case summary != "":
		sp.addEntryLocked("event", mainThread, "Collie 醒了。整理记忆："+summary, "", "info")
	default:
		sp.addEntryLocked("event", mainThread, "Collie 醒了，记忆整理好了", "", "info")
	}
	if skills != "" {
		// Yours to decide, so it is said to you with one-tap choices, not left in the journal.
		sp.addEntryReplyLocked("collie", mainThread,
			"整理记忆时发现这几件事做熟了，可以做成 skill，以后哪个 agent 都能直接用："+skills+"。要做的话选一下放在哪（放项目仓库的话再告诉我哪个仓库）：",
			"", "", nil, []string{"做成个人 skill", "放到项目仓库", "先不用"}, false)
	}
	if fixes != "" {
		sp.addEntryReplyLocked("collie", mainThread,
			"整理记忆时发现已有的 skill 有地方不好用："+fixes+"。要不要派人去修？",
			"", "", nil, []string{"派人去修", "先不用"}, false)
	}
	sp.mu.Unlock()
	sp.ensureRouter(ctx)
}

// dreamSummary is the journal's first line of prose.
// Explicit prefixes for machine-parsed dream journal lines (bilingual CN/EN).
const (
	dreamSkillsPrefix      = "可做成 skill："
	dreamSkillsPrefixEN    = "Skill candidates:"
	dreamFixPrefix         = "可改进 skill："
	dreamFixPrefixEN       = "Skills to fix:"
	dreamAttentionPrefixZH = "待关注："
	dreamAttentionPrefixEN = "Attention:"
)

// journalName names one dream's journal: one file per run, so the hub reads
// this run's summary, never an earlier one's from the same day.
func journalName(at time.Time) string { return at.Format("2006-01-02-1504") }

// dreamArgsLocked: dreaming runs as Collie's agent but on the model its
// workers use. Collie itself is tuned for quick routing; tidying memory is
// judgement work that runs once a day with nobody waiting.
func (sp *Super) dreamArgsLocked() []string {
	st := sp.st.Settings
	if st.WorkerModel == "" || kinds[st.RouterKind] == "" || kinds[st.WorkerKind] != kinds[st.RouterKind] {
		return sp.routerArgsLocked()
	}
	args := append(append([]string{}, st.RouterArgs...), modelArgs(st.RouterKind, st.WorkerModel, st.WorkerEffort)...)
	return withBypass(args, st.RouterKind, st.AskPermissions)
}

func trimDreamPrefix(line, prefix string) (string, bool) {
	if s, ok := strings.CutPrefix(line, prefix); ok {
		return strings.TrimRight(strings.TrimSpace(s), "。."), true
	}
	if len(line) >= len(prefix) && strings.EqualFold(line[:len(prefix)], prefix) {
		return strings.TrimRight(strings.TrimSpace(line[len(prefix):]), "。."), true
	}
	return "", false
}

// dreamLine is what the journal's line starting with prefix lists, or "".
func dreamLine(path, prefix string) string {
	return dreamLineAny(path, prefix)
}

func dreamLineAny(path string, prefixes ...string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for i, l := range strings.Split(string(b), "\n") {
		if i > 8 {
			break // it is up top, not in the reasons below
		}
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), ">-* "))
		for _, prefix := range prefixes {
			if s, ok := trimDreamPrefix(l, prefix); ok {
				return s
			}
		}
	}
	return ""
}

func isDreamStructuredLine(l string) bool {
	for _, p := range []string{dreamSkillsPrefix, dreamSkillsPrefixEN, dreamFixPrefix, dreamFixPrefixEN} {
		if _, ok := trimDreamPrefix(l, p); ok {
			return true
		}
	}
	return false
}

func dreamSummary(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "#") {
			continue
		}
		l = strings.TrimSpace(strings.TrimLeft(l, ">-* "))
		if l == "" || isDreamStructuredLine(l) {
			continue // the title; the skills, said on their own
		}
		if r := []rune(l); len(r) > 160 {
			l = string(r[:160]) + "…"
		}
		return l
	}
	return ""
}

func (sp *Super) closeWorkspaces(ctx context.Context, label string) {
	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	wss, err := sp.s.herdr.Workspaces(ctx)
	if err != nil {
		return
	}
	for _, ws := range wss {
		if _, m := split(ws.ID); ws.Label == label && m == "" {
			sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": ws.ID}, nil)
		}
	}
}

// writeDreamInput condenses what happened since the last dream into dream/input.md.
func (sp *Super) writeDreamInput() error {
	since := sp.lastDream()
	var b strings.Builder
	fmt.Fprintf(&b, "# What happened since the last dream (%s)\n\n", func() string {
		if since.IsZero() {
			return "never"
		}
		return since.Format("2006-01-02 15:04")
	}())

	b.WriteString("## Chat with the human and Collie's event log\n\n")
	sp.mu.Lock()
	var lines []string
	var applauded []*Entry
	for _, e := range sp.st.Entries {
		if e.At.Before(since) {
			continue
		}
		who := map[string]string{"user": "human", "collie": "Collie"}[e.Role]
		if who == "" {
			who = "event"
		}
		clapTag := ""
		if e.Role == "collie" && e.Claps > 0 {
			clapTag = fmt.Sprintf(" [claps:%d]", e.Claps)
			cp := *e
			applauded = append(applauded, &cp)
		}
		lines = append(lines, fmt.Sprintf("- %s %s%s: %s", e.At.Format("01-02 15:04"), who, clapTag, clip(oneLine(e.Text), 600)))
	}
	sp.mu.Unlock()
	if len(lines) > 500 {
		lines = lines[len(lines)-500:]
	}
	b.WriteString(strings.Join(lines, "\n"))
	if len(applauded) > 0 {
		sort.SliceStable(applauded, func(i, j int) bool {
			if applauded[i].Claps != applauded[j].Claps {
				return applauded[i].Claps > applauded[j].Claps
			}
			return applauded[i].At.After(applauded[j].At)
		})
		if len(applauded) > 8 {
			applauded = applauded[:8]
		}
		b.WriteString("\n\n### Replies the human applauded (positive feedback signal)\n\n")
		for _, e := range applauded {
			fmt.Fprintf(&b, "- [claps:%d] %s: %s\n", e.Claps, e.At.Format("01-02 15:04"), clip(oneLine(e.Text), 240))
		}
	}
	b.WriteString("\n\n## Collie's own sessions (its reasoning and the commands it ran)\n")

	history.Lock()
	sp.s.loadHistory()
	var sess []*Ended
	for _, h := range history.list {
		if h.Name == routerName && h.Ended.After(since) {
			sess = append(sess, h)
		}
	}
	history.Unlock()
	sort.Slice(sess, func(i, j int) bool { return sess[i].Ended.Before(sess[j].Ended) })
	const budget = 240 << 10
	var parts []string
	for _, h := range sess {
		path, format := sp.s.findTranscript(h.Kind, "id", h.Session, "", "")
		if path == "" {
			continue
		}
		tr := newTranscript(path, format)
		tr.update()
		var p strings.Builder
		fmt.Fprintf(&p, "\n### %s (ended %s)\n\n", h.Title, h.Ended.Format("01-02 15:04"))
		for _, m := range tr.msgs {
			switch m.Kind {
			case "user":
				fmt.Fprintf(&p, "IN: %s\n\n", clip(m.Text, 1500))
			case "assistant":
				fmt.Fprintf(&p, "COLLIE: %s\n\n", clip(m.Text, 1500))
			case "tool":
				fmt.Fprintf(&p, "TOOL %s: %s → %s\n\n", m.Name, clip(oneLine(m.Input), 300), clip(oneLine(m.Output), 300))
			}
		}
		parts = append(parts, p.String())
	}
	// Newest sessions matter most: drop the oldest when over budget.
	total := 0
	keep := 0
	for i := len(parts) - 1; i >= 0; i-- {
		if total+len(parts[i]) > budget && keep > 0 {
			break
		}
		total += len(parts[i])
		keep++
	}
	if keep < len(parts) {
		fmt.Fprintf(&b, "\n(%d older sessions left out for length.)\n", len(parts)-keep)
	}
	for _, p := range parts[len(parts)-keep:] {
		if len(p) > budget {
			p = "…(start cut)…\n" + p[len(p)-budget:]
		}
		b.WriteString(p)
	}
	if len(parts) == 0 {
		b.WriteString("\n(no session logs found)\n")
	}
	dir := filepath.Join(sp.routerDir(), "dream")
	os.MkdirAll(dir, 0o700)
	return os.WriteFile(filepath.Join(dir, "input.md"), []byte(b.String()), 0o600)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func renderDreamPrompt(date, bin string, budgetKB int, migrate string, askPermissions bool) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	hygienePerms := "Permissions mode is bypass: only run cleanup commands that execute non-interactively without confirmation prompts (if any command would prompt, skip deletion and record it as read-only inventory instead)."
	if askPermissions {
		hygienePerms = "Permissions mode is ask-before-tool (unattended): do NOT run destructive/write cleanup commands (such as `git worktree remove`/`prune` or `rm`) that could block on an approval prompt — skip silent deletion and perform read-only inventory only."
	}
	return strings.NewReplacer(
		"{{DATE}}", date,
		"{{BIN}}", bin,
		"{{BUDGET}}", fmt.Sprint(budgetKB),
		"{{MIGRATE}}", migrate,
		"{{HYGIENE_PERMS}}", hygienePerms,
	).Replace(dreamPrompt)
}

const dreamPrompt = `[collie] Dream. Ignore the router instructions in CLAUDE.md/AGENTS.md/GEMINI.md — you are ONLY Collie's offline memory keeper, running while Collie sleeps (do not message the human or spawn workers). Refer to ROUTER.md only for memory/ layout if not already loaded; your job is tidying memory/ and doing a safe environment & resource hygiene pass. Your inputs, all in this directory:
- memory/: Collie's memory, laid out as ROUTER.md describes.
- dream/input.md: what happened since the last dream: the chat with the human (including applauded replies tagged [claps:N]) and Collie's own session logs.
- dreams/: earlier dream journals, if any.
Run ` + "`{{BIN}} list`" + ` to see which agents and active timers are actually still around.
{{MIGRATE}}
Tidy memory/. Every session reads the up-front files Collie writes (instructions.md, notes/index.md, open tasks; messages.md is written by the hub and counted separately) before anything else, so each line there has to earn its place: keep them under ~{{BUDGET}} KB together, and smaller is better.
1. Replace stale entries: tasks that are finished, abandoned or whose agents are gone go to tasks/done/ with a last line on how they ended; facts the logs show have changed get fixed.
2. Rewrite instructions.md line by line. Each line is one concise rule or preference (one short sentence): what to do, not why, not the incidents behind it, not the steps. Move the steps, examples, dates and history into the note the line points to ("see notes/x.md" / "见 notes/x.md"). Recurring automation that already has an active timer and its workflow in notes/ can be removed directly from instructions.md (exempt from rule 6): its schedule lives in the timer and its how-to in its note, not duplicated here. Merge lines that say the same thing.
3. Look for patterns that only show across sessions: requests the human repeats, corrections they keep making, preferences they never stated outright, mistakes Collie made more than once, and replies the human applauded (` + "`[claps:N]`" + ` under "Replies the human applauded" — positive signals of the style, format, or level of detail they value). Write the ones that should change how Collie behaves into instructions.md (or a note), marked "(inferred)", in the same short form. Each is backed by the logs and seen more than once.
4. Finished work that taught something reusable (where data lives, the command or query that worked, a pitfall, where results are) belongs in notes/, filed by topic so the next similar job finds it; read the task files and the logs for it. Add what Collie missed; skip one-off details. Pointers (paths, thread ids, URLs), not copies; merge duplicates. Each note gets one line in notes/index.md. What the logs show about agents (availability, failures/workarounds on each computer, and explicit human preferences — not subjective quality recommendations to override the default model) goes into notes/agents.md. Dated facts that are old enough to have changed: check them (` + "`{{BIN}} list`" + `, the files) and fix or drop them.
5. Skills. Find existing skills (check notes/skills.md if present, plus standard agent skill directories or project repos). A note whose how-to is now a skill shrinks to a pointer to it.
   - A how-to in notes/ that three or more jobs have used, whose steps stopped changing and that no skill covers yet, could become one. The human decides about skills: list these on a line starting "可做成 skill：" (or "Skill candidates: "), separated by 、 or commas (each a short recognizable name).
   - An existing skill the logs show agents working around, failing with, or correcting by hand needs fixing: list it on a line starting "可改进 skill：" (or "Skills to fix: ") as "name（what to fix, a few words）" (or "name (what to fix)"), separated by 、 or commas.
   Both lines go right under the journal's first line; the human gets them as messages from Collie. Leave a line out when it has nothing; a skill that already exists belongs on the second line or nowhere.
6. Keep every explicit instruction from the human unless a later one overrides it, or unless it is a recurring routine already backed by an active timer and a notes/ file (rule 2; shortening wording is fine). memory/messages.md is the hub's to write; read it as input.

Environment & resource hygiene. After tidying memory/, do a brief, low-risk sweep of local workspaces and resources (when in doubt, inventory rather than delete). {{HYGIENE_PERMS}}
- Safe to clean silently (ONLY when permissions allow non-interactive execution, 100% certain there is zero data-loss risk, and no active worker in ` + "`{{BIN}} list`" + ` is using it):
  * Temporary git worktrees (never the primary repository checkout) whose branch is already merged into the main/default branch and whose working tree is clean (` + "`git status --porcelain`" + ` is empty, with no unpushed or unmerged commits); run ` + "`git worktree prune`" + ` afterward.
  * Stale ` + "`/tmp/collie-*`" + ` verification/scratch directories older than 7 days and dead orphan socket files (confirm no live process holds them).
- Inventory only — NEVER auto-delete:
  * Git worktrees with uncommitted changes or unmerged branches.
  * Large workspaces or artifact directories (e.g. >1 GB) and noticeably high disk usage.
  * Suspected forgotten long-running orphan processes or idle external compute resources.
- Reporting: record routine safe cleanup and normal inventory silently in tonight's ` + "`dreams/{{DATE}}.md`" + ` journal with zero interruption (do NOT use the attention prefix for routine cleanup). Only when inventory finds anomalies that genuinely need a human decision (e.g. critically high disk usage, piled-up dirty/unmerged worktrees, or suspected forgotten long-running orphan processes), flag each item on a line starting with ` + "`Attention: `" + ` (or ` + "`待关注：`" + `) in ` + "`dreams/{{DATE}}.md`" + ` and optionally leave a short reminder in ` + "`memory/`" + ` (an open task or note) so Collie can bring it up naturally next time it talks to the human.
- Hard redlines — NEVER delete user project source code, databases, configs, credentials, or any active worker's workspace.

Then write a new file dreams/{{DATE}}.md. Its first line: one concise sentence in the human's language (matching recent chat/memory) saying what you changed (and cleaned, if any); the human sees it. Then the skill lines, if any. Then, in under 30 lines: what you changed and why, patterns you noticed but didn't act on, and any environment/resource cleanup done or inventory items flagged with ` + "`Attention: `" + `/` + "`待关注：`" + ` for human review.

Do not message the human or spawn workers: finish memory/, safe hygiene above (if any), and the journal, then stop. Collie tells the human what you found.`
