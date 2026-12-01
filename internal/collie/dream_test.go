package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFinishDreamSkillOptionsPendingDBAndLark(t *testing.T) {
	sent := fakeLark(t)
	sp, db, call := newPendingTestEnv(t)
	sp.bin = "collie"
	sp.st.Settings.NotifyLark = true
	sp.st.Settings.NotifyLevel = "quiet"
	sp.seenAt = time.Now().Add(-5 * time.Minute)
	sp.Seen("http://hub:7788")
	sp.seenAt = time.Now().Add(-5 * time.Minute)

	at := time.Date(2026, 11, 24, 4, 5, 0, 0, time.Local)
	dreamsDir := filepath.Join(sp.routerDir(), "dreams")
	if err := os.MkdirAll(dreamsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	journal := strings.Join([]string{
		"精简了 instructions.md 并归档 2 个已完成任务。",
		"可做成 skill：Collie 双端同步发版、Dorado 草稿只读巡检。",
		"可改进 skill：feishu-todo（补齐群话题游标容错）。",
		"",
		"- 移除了已有活跃定时器覆盖的重复指令",
	}, "\n")
	if err := os.WriteFile(filepath.Join(dreamsDir, journalName(at)+".md"), []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}

	sp.mu.Lock()
	sp.dream = &dreamRun{at: at, started: true, worked: true}
	sp.mu.Unlock()

	sp.finishDream(context.Background(), &dreamRun{at: at}, true)

	wantSkillOpts := []string{"做成个人 skill", "放到项目仓库", "先不用"}
	wantFixOpts := []string{"派人去修", "先不用"}

	snapRec := call("GET", "/api/super", nil)
	if snapRec.Code != 200 {
		t.Fatalf("GET /api/super = %d", snapRec.Code)
	}
	var snap superView
	if err := json.Unmarshal(snapRec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Entries) != 3 {
		t.Fatalf("entries len = %d, want 3: %+v", len(snap.Entries), snap.Entries)
	}
	ev, eSkill, eFix := snap.Entries[0], snap.Entries[1], snap.Entries[2]
	if ev.Role != "event" || !strings.Contains(ev.Text, "精简了 instructions.md") {
		t.Fatalf("unexpected dream wake event: %+v", ev)
	}
	if eSkill.Role != "collie" || !strings.Contains(eSkill.Text, "Collie 双端同步发版、Dorado 草稿只读巡检") || !slices.Equal(eSkill.Options, wantSkillOpts) {
		t.Fatalf("unexpected skills entry: %+v", eSkill)
	}
	if eFix.Role != "collie" || !strings.Contains(eFix.Text, "feishu-todo（补齐群话题游标容错）") || !slices.Equal(eFix.Options, wantFixOpts) {
		t.Fatalf("unexpected fixes entry: %+v", eFix)
	}

	// Both appear in Pending in order, with their options intact.
	if len(snap.Pending) != 2 || snap.Pending[0].ID != eSkill.ID || snap.Pending[1].ID != eFix.ID {
		t.Fatalf("pending = %+v, want [%s, %s]", snap.Pending, eSkill.ID, eFix.ID)
	}
	if !slices.Equal(snap.Pending[0].Options, wantSkillOpts) || !slices.Equal(snap.Pending[1].Options, wantFixOpts) {
		t.Fatalf("pending options mismatch: %+v", snap.Pending)
	}

	// Lark notification in quiet mode: both option messages notify as orange "Collie · 需要你" card.
	sp.notifyAt = time.Time{}
	sp.sendNotifications()
	larkRaw, err := os.ReadFile(sent)
	if err != nil {
		t.Fatalf("expected lark notification for dream skill options: %v", err)
	}
	larkStr := string(larkRaw)
	for _, want := range []string{
		`"template":"orange"`,
		"Collie · 需要你",
		"可选：「做成个人 skill」 · 「放到项目仓库」 · 「先不用」",
		"可选：「派人去修」 · 「先不用」",
	} {
		if !strings.Contains(larkStr, want) {
			t.Errorf("lark card missing %q in:\n%s", want, larkStr)
		}
	}

	// Persistence across SQLite flush + loadState.
	sp.flush()
	reloaded, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Entries) != 3 || !slices.Equal(reloaded.Entries[1].Options, wantSkillOpts) || !slices.Equal(reloaded.Entries[2].Options, wantFixOpts) {
		t.Fatalf("reloaded entries lost options: %+v", reloaded.Entries)
	}

	// Clicking option on eSkill (POST /api/super/say with re: eSkill.ID) resolves eSkill while keeping eFix pending.
	if rec := call("POST", "/api/super/say", map[string]any{"text": "做成个人 skill", "re": eSkill.ID}); rec.Code != 200 {
		t.Fatalf("say status = %d", rec.Code)
	}
	if got := pendingIDs(t, call); !slices.Equal(got, []string{eFix.ID}) {
		t.Fatalf("pending after answering eSkill = %v, want [%s]", got, eFix.ID)
	}

	// Clicking option on eFix resolves eFix too.
	if rec := call("POST", "/api/super/say", map[string]any{"text": "派人去修", "re": eFix.ID}); rec.Code != 200 {
		t.Fatalf("say status = %d", rec.Code)
	}
	if got := pendingIDs(t, call); len(got) != 0 {
		t.Fatalf("pending after answering eFix = %v, want empty", got)
	}
}

func TestMemoryUpFrontSplitAnd10KBBudget(t *testing.T) {
	t.Parallel()
	sp, _, call := newPendingTestEnv(t)
	sp.bin = "collie"

	if upFrontBudget != 10<<10 {
		t.Fatalf("upFrontBudget = %d, want %d (10 KB)", upFrontBudget, 10<<10)
	}

	// Verify routerDoc and dreamPrompt carry 10 KB budget, have no hardcoded "6 KB",
	// and dreamPrompt explicitly allows removing recurring items covered by active timers + notes/.
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatal(err)
	}
	routerBytes, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatal(err)
	}
	routerStr := string(routerBytes)
	if !strings.Contains(routerStr, "~10 KB") || strings.Contains(routerStr, "6 KB") {
		t.Fatalf("ROUTER.md budget text unexpected:\n%s", routerStr)
	}
	if !strings.Contains(routerStr, "create a timer + a notes/ workflow directly,") ||
		!strings.Contains(routerStr, "worthwhile one-tap next step") ||
		!strings.Contains(routerStr, "do low-risk in-scope steps yourself") ||
		strings.Contains(routerStr, "whenever you propose an actionable suggestion") {
		t.Fatalf("ROUTER.md missing timer-in-notes or disciplined --opt guidance:\n%s", routerStr)
	}
	for _, want := range []string{
		"Strictly respect the human's default agent/model/effort from settings",
		"Only pass",
		"memory/instructions.md",
		"unavailable or actually failed on that",
		"NEVER override or upgrade to another (especially",
		"subjective quality preferences in `notes/agents.md`",
	} {
		if !strings.Contains(routerStr, want) {
			t.Fatalf("ROUTER.md missing strict default model policy %q:\n%s", want, routerStr)
		}
	}
	for _, mirror := range []string{"AGENTS.md", "GEMINI.md", "CLAUDE.md"} {
		b, err := os.ReadFile(filepath.Join(sp.routerDir(), mirror))
		if err != nil {
			t.Fatalf("read %s: %v", mirror, err)
		}
		if string(b) != routerStr {
			t.Fatalf("%s diverged from ROUTER.md", mirror)
		}
	}
	renderedDream := strings.ReplaceAll(dreamPrompt, "{{BUDGET}}", "10")
	if !strings.Contains(renderedDream, "~10 KB") || strings.Contains(renderedDream, "6 KB") {
		t.Fatalf("dreamPrompt budget text unexpected:\n%s", renderedDream)
	}
	if !strings.Contains(dreamPrompt, "exempt from rule 6") || !strings.Contains(dreamPrompt, "active timer") {
		t.Fatalf("dreamPrompt missing active-timer deduplication rule")
	}

	// Seed controllable up-front files (~5.5 KB) + large hub-written messages.md (~6 KB)
	// + non-upfront notes/topic.md & tasks/done/old.md (~8 KB).
	memDir := sp.memDir()
	insBody := "# 指令\n" + strings.Repeat("中文规则测试行\n", 120)        // ~2.6 KB
	idxBody := "# 笔记索引\n" + strings.Repeat("- topic.md：说明\n", 60) // ~1.5 KB
	taskBody := "# 进行中任务\n" + strings.Repeat("步骤详情\n", 90)        // ~1.2 KB
	doneBody := "# 已归档任务\n" + strings.Repeat("历史记录\n", 300)       // not counted in upFront
	noteBody := "# 专题笔记\n" + strings.Repeat("长篇复盘经验\n", 300)      // not counted in upFront
	msgBody := "# 近期消息\n" + strings.Repeat("- 11-24 08:00 [chat:main] 最近回复内容\n", 120)

	mustWrite := func(rel, content string) int64 {
		p := filepath.Join(memDir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return int64(len(content))
	}
	wantUpFront := mustWrite("instructions.md", insBody) +
		mustWrite("notes/index.md", idxBody) +
		mustWrite("tasks/active.md", taskBody)
	mustWrite("tasks/done/old.md", doneBody)
	mustWrite("notes/topic.md", noteBody)
	wantMsgs := mustWrite("messages.md", msgBody)

	if got := sp.upFrontSize(); got != wantUpFront {
		t.Fatalf("upFrontSize() = %d, want %d", got, wantUpFront)
	}
	if got := sp.messagesSize(); got != wantMsgs {
		t.Fatalf("messagesSize() = %d, want %d", got, wantMsgs)
	}
	if got := sp.loadedSize(); got != wantUpFront+wantMsgs {
		t.Fatalf("loadedSize() = %d, want %d", got, wantUpFront+wantMsgs)
	}

	rec := call("GET", "/api/super/memory", nil)
	if rec.Code != 200 {
		t.Fatalf("GET /api/super/memory = %d: %s", rec.Code, rec.Body.String())
	}
	var apiOut struct {
		UpFront  int64 `json:"up_front"`
		Messages int64 `json:"messages"`
		Loaded   int64 `json:"loaded"`
		Budget   int64 `json:"budget"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &apiOut); err != nil {
		t.Fatal(err)
	}
	if apiOut.UpFront != wantUpFront || apiOut.Messages != wantMsgs || apiOut.Loaded != wantUpFront+wantMsgs || apiOut.Budget != 10<<10 {
		t.Fatalf("/api/super/memory = %+v, want up_front=%d messages=%d loaded=%d budget=%d",
			apiOut, wantUpFront, wantMsgs, wantUpFront+wantMsgs, 10<<10)
	}
	// Even though loaded (up_front + messages) > 10 KB, up_front itself is well under 10 KB!
	if apiOut.Loaded <= apiOut.Budget || apiOut.UpFront >= apiOut.Budget {
		t.Fatalf("expected loaded (%d) > budget (%d) while up_front (%d) < budget", apiOut.Loaded, apiOut.Budget, apiOut.UpFront)
	}

	// sessionStart only warns when upFrontSize > upFrontBudget*2 (20 KB).
	if s := sp.sessionStart(); strings.Contains(s, "a lot for every session") {
		t.Fatalf("unexpected sessionStart bloat warning below 20 KB:\n%s", s)
	}
	mustWrite("tasks/huge.md", strings.Repeat("超长活跃任务内容\n", 900)) // pushes upFrontSize > 20 KB
	if s := sp.sessionStart(); !strings.Contains(s, "bring them to ~10 KB") {
		t.Fatalf("expected ~10 KB sessionStart warning above 20 KB, got:\n%s", s)
	}
}

func TestNightlyDreamFailureAdvancesWatermarkAndManualDoesNot(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	sp.setLastDream(yesterday)

	// 1) Manual dream failure must NOT advance last_dream, but must clear active_dream.
	manualAt := now.Add(-5 * time.Minute)
	sp.setActiveDream(manualAt, "manual")
	sp.mu.Lock()
	sp.dream = &dreamRun{at: manualAt, started: true, reason: "manual"}
	sp.mu.Unlock()
	sp.finishDream(context.Background(), &dreamRun{at: manualAt, reason: "manual"}, false)

	if _, active := sp.loadActiveDream(); active {
		t.Fatal("active_dream marker must be cleared after failed manual dream")
	}
	if got := sp.lastDream(); !got.Equal(yesterday.Truncate(time.Second)) && got.After(yesterday.Add(time.Minute)) {
		t.Fatalf("failed manual dream unexpectedly advanced last_dream to %v (was %v)", got, yesterday)
	}

	// 2) Nightly dream failure MUST advance last_dream so nextDream moves to tomorrow (no 2-min spin loop).
	sp.mu.Lock()
	sp.st.Settings.DreamAt = fmt.Sprintf("%02d:%02d", now.Hour(), now.Minute())
	sp.mu.Unlock()
	nightlyAt := now.Add(-2 * time.Minute)
	sp.setActiveDream(nightlyAt, "nightly")
	sp.mu.Lock()
	sp.dream = &dreamRun{at: nightlyAt, started: true, reason: "nightly"}
	sp.mu.Unlock()
	sp.finishDream(context.Background(), &dreamRun{at: nightlyAt, reason: "nightly"}, false)

	if _, active := sp.loadActiveDream(); active {
		t.Fatal("active_dream marker must be cleared after failed nightly dream")
	}
	if got := sp.lastDream(); got.Before(now.Add(-5 * time.Second)) {
		t.Fatalf("failed nightly dream did not advance last_dream: got %v, now %v", got, now)
	}
	next := sp.nextDream(now)
	if !next.After(now.Add(12 * time.Hour)) {
		t.Fatalf("nextDream(%v) = %v, want tomorrow after failed nightly dream", now, next)
	}
}

func TestRecoverActiveDreamClosesOrphanWorkspaceOnHubRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st, err := loadState(db, dir)
	if err != nil {
		t.Fatal(err)
	}

	// Fake herdr unix socket serving workspace.list (with one orphan dream workspace + one normal workspace)
	// and recording workspace.close calls.
	sockPath := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var closedIDs []string
	var closedMu sync.Mutex
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				dec := json.NewDecoder(conn)
				enc := json.NewEncoder(conn)
				for {
					var req struct {
						ID     string         `json:"id"`
						Method string         `json:"method"`
						Params map[string]any `json:"params"`
					}
					if err := dec.Decode(&req); err != nil {
						return
					}
					switch req.Method {
					case "workspace.list":
						_ = enc.Encode(map[string]any{
							"id": req.ID,
							"ok": true,
							"result": map[string]any{
								"workspaces": []map[string]any{
									{"workspace_id": "ws-dream-1", "label": dreamLabel},
									{"workspace_id": "ws-normal-1", "label": "user-work"},
								},
							},
						})
					case "workspace.close":
						wsID, _ := req.Params["workspace_id"].(string)
						closedMu.Lock()
						closedIDs = append(closedIDs, wsID)
						closedMu.Unlock()
						_ = enc.Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
					default:
						_ = enc.Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
					}
				}
			}(c)
		}
	}()

	herdr := newHerdr(sockPath, "hub", dir)
	srv := &Server{herdr: herdr, home: dir}
	sp := &Super{s: srv, db: db, dir: dir, st: st, subs: map[chan struct{}]bool{}, activeDreamPending: true}
	srv.sup = sp

	startedAt := time.Now().Add(-10 * time.Minute)
	sp.setActiveDream(startedAt, "nightly")
	sp.setLastDream(time.Now().AddDate(0, 0, -1))

	sp.recoverActiveDream(context.Background())

	closedMu.Lock()
	gotClosed := append([]string(nil), closedIDs...)
	closedMu.Unlock()
	if !slices.Equal(gotClosed, []string{"ws-dream-1"}) {
		t.Fatalf("closed workspaces = %v, want [ws-dream-1]", gotClosed)
	}
	if _, active := sp.loadActiveDream(); active {
		t.Fatal("active_dream marker should be cleared after recovery")
	}
	if sp.activeDreamPending {
		t.Fatal("activeDreamPending should be false after recovery")
	}
	if sp.lastDream().Before(startedAt) {
		t.Fatalf("nightly recovery should advance last_dream past %v, got %v", startedAt, sp.lastDream())
	}
}

func TestDreamPromptEnvironmentHygieneContractAndNoInternalTerms(t *testing.T) {
	t.Parallel()

	rendered := renderDreamPrompt("2026-11-28-0400", "collie", 10, "", false)

	if strings.Contains(rendered, "{{") || strings.Contains(rendered, "}}") {
		t.Fatalf("rendered dreamPrompt still has unreplaced template placeholders:\n%s", rendered)
	}

	required := []string{
		"Environment & resource hygiene.",
		"Safe to clean silently",
		"100% certain",
		"collie list",
		"Temporary git worktrees",
		"git status --porcelain",
		"git worktree prune",
		"/tmp/collie-*",
		"older than 7 days",
		"dead orphan socket files",
		"Inventory only — NEVER auto-delete",
		"uncommitted changes or unmerged branches",
		">1 GB",
		"noticeably high disk usage",
		"long-running orphan processes",
		"idle external compute resources",
		"dreams/2026-11-28-0400.md",
		"zero interruption",
		"anomalies that genuinely need a human decision",
		"Hard redlines — NEVER delete",
		"user project source code",
		"databases",
		"configs",
		"credentials",
		"active worker's workspace",
		"Do not message the human or spawn workers",
	}
	for _, want := range required {
		if !strings.Contains(rendered, want) {
			t.Errorf("dreamPrompt missing required hygiene contract clause %q", want)
		}
	}

	low := strings.ToLower(rendered)
	// Generic open-source prompt must never assume a personal scheduled morning briefing
	// or embed internal domains, hostnames, IPs, paths, or proprietary tool names.
	forbidden := []string{
		"晨报",
		"morning briefing",
		"daily briefing",
		"09:00",
		"9:00",
		strings.Join([]string{"byted", "cli"}, ""),
		strings.Join([]string{"code.", "byted", ".org"}, ""),
		strings.Join([]string{"byted", "ance"}, ""),
		strings.Join([]string{"dor", "ado"}, ""),
		strings.Join([]string{"arn", "old"}, ""),
		strings.Join([]string{"byte", "faas"}, ""),
		strings.Join([]string{"mee", "go"}, ""),
		strings.Join([]string{"/data", "00/"}, ""),
		strings.Join([]string{"li", "huanyu"}, ""),
	}
	for _, bad := range forbidden {
		if strings.Contains(low, strings.ToLower(bad)) {
			t.Errorf("dreamPrompt must not contain %q", bad)
		}
	}
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`\b10\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`),
		regexp.MustCompile(`\bn\d+-\d+-\d+\b`),
	} {
		if m := re.FindString(low); m != "" {
			t.Errorf("dreamPrompt must not contain private IP/host pattern %q", m)
		}
	}
}

func TestDreamScreenHeuristicsAndSpinnerTitle(t *testing.T) {
	t.Parallel()

	titleCases := map[string]bool{
		"⠋ Claude Code":  true,
		"⠐ Working":      true,
		"◐ Busy":         true,
		"✳ Claude Code":  false, // static idle glyph, not a working spinner
		"Claude Code":    false,
		"Collie session": false,
		"":               false,
	}
	for title, want := range titleCases {
		if got := hasWorkingSpinnerTitle(title); got != want {
			t.Errorf("hasWorkingSpinnerTitle(%q) = %v, want %v", title, got, want)
		}
	}

	workingScreens := []string{
		"✻ Pondering… (42s · ↓ 1.8k tokens)\n❯ ",
		"✻ Interrupting Claude…\n\n────────\n❯ \n────────\n  ⏵⏵ auto mode on · esc to interrupt",
		"● Earlier output line\n\n✶ Thinking… (12s · ↓ 1.2k tokens · esc to interrupt)\n\n╭──────╮\n│ > draft │\n╰──────╯\n  ? for shortcuts",
		"● Explored 2 files\n⣻  Creating a note file...\n────\n> Auto mode: edits auto-approved (shift+tab to cycle)\n────\nesc to cancel        auto · Gemini",
		"• Working (5s • esc to interrupt)\n\n› Ask Codex to do anything\n\n  ⏎ send   ⇧⏎ newline",
		"• Working (5s)\n› Ask Codex to do anything",
		"✻ Reading (src/main.go)\n❯ ",
	}
	for _, s := range workingScreens {
		if !screenLooksActivelyWorking(s) {
			t.Errorf("screenLooksActivelyWorking(%q) = false, want true", s)
		}
		if screenLooksIdle(s) {
			t.Errorf("screenLooksIdle(%q) = true, want false", s)
		}
	}

	idleScreens := []string{
		"● All checks passed.\n✻ Worked for 12s\n\n────────\n❯ \n────────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)",
		"* Fixed the parser edge case\n✻ Brewed for 1m 23s\n\n❯ \n  ? for shortcuts",
		"› Ask Codex to do anything\n\n  ⏎ send   ⇧⏎ newline",
		"> Type your message or @path/to/file\n? for shortcuts      auto · Gemini",
	}
	for _, s := range idleScreens {
		if screenLooksActivelyWorking(s) {
			t.Errorf("screenLooksActivelyWorking(%q) = true, want false", s)
		}
		if !screenLooksIdle(s) {
			t.Errorf("screenLooksIdle(%q) = false, want true", s)
		}
	}

	// Dialogs, background-task footers, and blank/loading screens must NOT be treated as idle.
	nonIdleScreens := []string{
		"",
		"Loading MCP servers...",
		"Do you trust the files in this folder?\n❯ 1. Yes, proceed\n  2. No, exit\nEnter to confirm · Esc to cancel",
		"❯ \n  ⏵⏵ bypass permissions on · 1 background task · ↓ to manage",
	}
	for _, s := range nonIdleScreens {
		if screenLooksIdle(s) {
			t.Errorf("screenLooksIdle(%q) = true, want false", s)
		}
	}
}

func TestFriendlyDreamStartErrorNoRawInternalCodes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want string
	}{
		{"working", &HerdrError{Code: "agent_blocked", Message: "agent is working"}, "忙碌"},
		{"dialog", &HerdrError{Code: "agent_blocked", Message: "agent is showing a question"}, "确认"},
		{"not_ready", &HerdrError{Code: "agent_not_ready", Message: "launch pending"}, "超时"},
		{"not_found", &HerdrError{Code: "agent_not_found", Message: "missing"}, "未就绪"},
		{"deadline", context.DeadlineExceeded, "超时"},
		{"socket", errors.New("herdr socket unavailable: connection refused"), "终端服务"},
	}
	for _, tc := range cases {
		got := friendlyDreamStartError(tc.err)
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: friendlyDreamStartError(%v) = %q, want substring %q", tc.name, tc.err, got, tc.want)
		}
		for _, raw := range []string{"agent_blocked", "agent is working", "agent_not_ready", "agent_not_found"} {
			if strings.Contains(strings.ToLower(got), raw) {
				t.Errorf("%s: friendlyDreamStartError leaked internal string %q in %q", tc.name, raw, got)
			}
		}
	}
}

func overrideDreamTestTimings(t *testing.T) {
	t.Helper()
	origLaunchTimeout := dreamLaunchTimeout
	origPromptTimeout := dreamPromptTimeout
	origPromptFirst := dreamPromptFirstTimeout
	origPromptPoll := dreamPromptPoll
	origStaleSettle := dreamStaleWorkingSettle
	origRelaunchWorking := dreamRelaunchAfterWorking
	origRelaunchStatic := dreamRelaunchStaticMin
	origNightlyWaits := dreamNightlyRetryWaits
	origMaxLaunches := dreamMaxLaunchAttempts
	origPasteDelay := promptPasteEnterDelay
	origRouterLaunchGrace := routerStaleLaunchGrace
	origRouterQuiet := routerStaleQuietAfter
	origRouterObserve := routerStaleObserveWindow
	origRouterReadInterval := routerStaleReadInterval
	origRouterSettle := routerStaleScreenSettle
	origRouterLongQuiet := routerStaleLongQuiet
	origRouterLongSettle := routerStaleLongSettle
	t.Cleanup(func() {
		dreamLaunchTimeout = origLaunchTimeout
		dreamPromptTimeout = origPromptTimeout
		dreamPromptFirstTimeout = origPromptFirst
		dreamPromptPoll = origPromptPoll
		dreamStaleWorkingSettle = origStaleSettle
		dreamRelaunchAfterWorking = origRelaunchWorking
		dreamRelaunchStaticMin = origRelaunchStatic
		dreamNightlyRetryWaits = origNightlyWaits
		dreamMaxLaunchAttempts = origMaxLaunches
		promptPasteEnterDelay = origPasteDelay
		routerStaleLaunchGrace = origRouterLaunchGrace
		routerStaleQuietAfter = origRouterQuiet
		routerStaleObserveWindow = origRouterObserve
		routerStaleReadInterval = origRouterReadInterval
		routerStaleScreenSettle = origRouterSettle
		routerStaleLongQuiet = origRouterLongQuiet
		routerStaleLongSettle = origRouterLongSettle
	})
}

func newFakeHerdrSuper(t *testing.T, handler func(method string, params map[string]any) (any, *HerdrError, bool)) (*Super, *Herdr) {
	t.Helper()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st, err := loadState(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Settings.RouterKind = "fake-cli"
	st.Settings.WorkerKind = "fake-cli"

	sock := filepath.Join(dir, "herdr.sock")
	startFakeHerdrSocket(t, sock, handler)
	herdr := newHerdr(sock, "hub", dir)
	srv := &Server{herdr: herdr, home: dir}
	sp := &Super{
		s:           srv,
		db:          db,
		dir:         dir,
		bin:         "collie",
		st:          st,
		subs:        map[chan struct{}]bool{},
		lastScreen:  map[string]screenMark{},
		transcripts: map[string]*transcript{},
		noAgent:     map[string]time.Time{},
	}
	srv.sup = sp
	return sp, herdr
}

func TestRouterStaleWorkingVsTrulyBusyInCheckDreamAndDeliver(t *testing.T) {
	overrideDreamTestTimings(t)
	promptPasteEnterDelay = 5 * time.Millisecond
	routerStaleLaunchGrace = 10 * time.Millisecond
	routerStaleQuietAfter = 50 * time.Millisecond
	routerStaleObserveWindow = 20 * time.Millisecond
	routerStaleReadInterval = 5 * time.Millisecond
	routerStaleScreenSettle = 20 * time.Millisecond
	dreamPromptPoll = 10 * time.Millisecond
	dreamPromptTimeout = 200 * time.Millisecond

	var (
		mu            sync.Mutex
		routerScreen  = "✻ Pondering… (12s · esc to interrupt)\n❯ "
		sentTexts     []string
		sentKeys      [][]string
		closedWS      []string
		dreamPrompted atomic.Int32
	)

	sp, herdr := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
		mu.Lock()
		scr := routerScreen
		mu.Unlock()
		switch method {
		case "agent.list":
			return map[string]any{
				"agents": []map[string]any{
					{
						"name":                    routerName,
						"pane_id":                 "w1:p1",
						"workspace_id":            "w1",
						"agent":                   "fake-cli",
						"agent_status":            "working",
						"interactive_ready":       true,
						"terminal_title_stripped": "⠋ Claude Code",
					},
				},
			}, nil, false
		case "agent.get":
			target, _ := params["target"].(string)
			if target == "w1:p1" || target == routerName {
				return map[string]any{
					"agent": map[string]any{
						"pane_id":      "w1:p1",
						"agent":        "fake-cli",
						"agent_status": "working",
					},
				}, nil, false
			}
			return map[string]any{
				"agent": map[string]any{
					"pane_id":      target,
					"agent":        "fake-cli",
					"agent_status": "idle",
				},
			}, nil, false
		case "pane.get":
			paneID, _ := params["pane_id"].(string)
			return map[string]any{"pane": map[string]any{"pane_id": paneID, "workspace_id": "w1"}}, nil, false
		case "pane.read":
			return map[string]any{"read": map[string]any{"text": scr, "revision": 1}}, nil, false
		case "agent.prompt":
			target, _ := params["target"].(string)
			if target == "w1:p1" || target == routerName {
				return nil, &HerdrError{Code: "agent_not_ready", Message: "launch pending"}, false
			}
			dreamPrompted.Add(1)
			return map[string]any{}, nil, false
		case "pane.send_text":
			txt, _ := params["text"].(string)
			mu.Lock()
			sentTexts = append(sentTexts, txt)
			mu.Unlock()
			return map[string]any{}, nil, false
		case "pane.send_keys":
			var ks []string
			if raw, ok := params["keys"].([]any); ok {
				for _, v := range raw {
					if s, ok := v.(string); ok {
						ks = append(ks, s)
					}
				}
			}
			mu.Lock()
			sentKeys = append(sentKeys, ks)
			mu.Unlock()
			return map[string]any{}, nil, false
		case "workspace.list":
			return map[string]any{
				"workspaces": []map[string]any{
					{"workspace_id": "w1", "label": routerLabel},
				},
			}, nil, false
		case "workspace.close":
			wsID, _ := params["workspace_id"].(string)
			mu.Lock()
			closedWS = append(closedWS, wsID)
			mu.Unlock()
			return map[string]any{}, nil, false
		case "workspace.create":
			return map[string]any{
				"workspace": map[string]any{"workspace_id": "w2"},
				"root_pane": map[string]any{"pane_id": "w2:p1"},
			}, nil, false
		case "agent.start":
			return map[string]any{}, nil, false
		default:
			return map[string]any{}, nil, false
		}
	})
	herdr.Remember("w1:p1", routerName)

	ctx := context.Background()
	now := time.Now()
	sp.mu.Lock()
	sp.st.Settings.DreamAt = fmt.Sprintf("%02d:%02d", now.Hour(), now.Minute())
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID: "e1", Role: "user", Thread: mainThread, Text: "earlier chat", At: now.Add(-2 * time.Hour),
	})
	sp.mu.Unlock()
	sp.setLastDream(now.AddDate(0, 0, -1))

	live := map[string]liveAgent{
		routerName: {Pane: "w1:p1", Status: "working", Ready: true, Kind: "fake-cli", TerminalTitle: "⠋ Claude Code"},
	}

	// 1) Truly busy router (active working screen): must NOT be treated as stale,
	// and checkDream must smoothly defer without error or advancing last_dream.
	base := now
	if sp.detectRouterStaleWorking(ctx, live, base) {
		t.Fatal("actively working router must not be marked stale on first tick")
	}
	if sp.detectRouterStaleWorking(ctx, live, base.Add(30*time.Millisecond)) {
		t.Fatal("actively working router with esc-to-interrupt cue must not be marked stale")
	}
	sp.checkDream(ctx, live, false, false)
	if sp.dreaming() {
		t.Fatal("checkDream must defer while router is truly busy")
	}

	// 2) Stale working (leftover Braille title spinner while screen is static idle prompt):
	// after observe + settle window, detectRouterStaleWorking returns true.
	mu.Lock()
	routerScreen = "● Done.\n✻ Worked for 8s\n\n❯ \n  ? for shortcuts"
	mu.Unlock()
	if sp.detectRouterStaleWorking(ctx, live, base.Add(40*time.Millisecond)) {
		t.Fatal("stale working should require screen settle before confirming")
	}
	if !sp.detectRouterStaleWorking(ctx, live, base.Add(70*time.Millisecond)) {
		t.Fatal("expected stale working to be confirmed once idle prompt stays static")
	}

	// 3) Delivering to router when herdr.Prompt hits agent_blocked: agent is working
	// self-heals via PromptPaneDirect because stale working is verified.
	trig := sp.Ingest("timer", mainThread, "tm1", "check status", "", routerName, "tm1")
	sp.deliver(ctx, routerName, []*Trigger{trig})
	if trig.Status != "delivered" {
		t.Fatalf("trigger status = %q, want delivered via stale-working direct dispatch", trig.Status)
	}
	mu.Lock()
	gotTexts := len(sentTexts)
	gotKeys := len(sentKeys)
	mu.Unlock()
	if gotTexts != 1 || gotKeys != 1 {
		t.Fatalf("expected 1 direct paste + 1 enter key, got texts=%d keys=%d", gotTexts, gotKeys)
	}

	// 4) RestartRouter clears router turn/stale state and forgets cached name→pane mapping.
	sp.mu.Lock()
	sp.routerAskedAt = time.Now()
	sp.routerNudged = true
	sp.routerStaleWorking = true
	sp.mu.Unlock()
	if err := sp.RestartRouter(ctx); err != nil {
		t.Fatalf("RestartRouter: %v", err)
	}
	sp.mu.Lock()
	askedCleared := sp.routerAskedAt.IsZero() && !sp.routerNudged && !sp.routerStaleWorking
	sp.mu.Unlock()
	if !askedCleared {
		t.Fatal("RestartRouter must reset routerAskedAt, routerNudged, and routerStaleWorking")
	}
	if got := herdr.Name("w1:p1"); got != "" {
		t.Fatalf("RestartRouter should forget old router pane name, still got %q", got)
	}

	// 5) checkDream with routerStale=true proceeds cleanly into StartDream even though live status is "working".
	sp.mu.Lock()
	sp.routerLaunching = false
	sp.routerAskedAt = time.Now().Add(-time.Hour) // stale leftover turn timestamp
	sp.mu.Unlock()
	sp.checkDream(ctx, live, false, true)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if dreamPrompted.Load() > 0 {
			sp.mu.Lock()
			started := sp.dream != nil && sp.dream.started
			sp.mu.Unlock()
			if started {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	sp.mu.Lock()
	started := sp.dream != nil && sp.dream.started
	sp.mu.Unlock()
	if !started || dreamPrompted.Load() == 0 {
		t.Fatalf("expected checkDream to start dream past stale-working router (started=%v prompted=%d)", started, dreamPrompted.Load())
	}
	mu.Lock()
	sawCloseW1 := slices.Contains(closedWS, "w1")
	mu.Unlock()
	if !sawCloseW1 {
		t.Fatalf("expected StartDream to close stale router workspace w1, closed=%v", closedWS)
	}
}

func TestStartDreamTransientRetryStaleSelfHealRelaunchAndDeferredFail(t *testing.T) {
	overrideDreamTestTimings(t)
	promptPasteEnterDelay = 5 * time.Millisecond
	dreamLaunchTimeout = 3 * time.Second
	dreamPromptTimeout = 160 * time.Millisecond
	dreamPromptFirstTimeout = 120 * time.Millisecond
	dreamPromptPoll = 15 * time.Millisecond
	dreamStaleWorkingSettle = 25 * time.Millisecond
	dreamRelaunchAfterWorking = 40 * time.Millisecond
	dreamRelaunchStaticMin = 20 * time.Millisecond
	dreamMaxLaunchAttempts = 2
	dreamNightlyRetryWaits = []time.Duration{50 * time.Millisecond}

	t.Run("transient agent_blocked working retries and succeeds", func(t *testing.T) {
		var promptCalls atomic.Int32
		sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			switch method {
			case "workspace.list":
				return map[string]any{"workspaces": []any{}}, nil, false
			case "agent.list":
				return map[string]any{"agents": []any{}}, nil, false
			case "workspace.create":
				return map[string]any{
					"workspace": map[string]any{"workspace_id": "w-d1"},
					"root_pane": map[string]any{"pane_id": "w-d1:p1"},
				}, nil, false
			case "agent.start":
				return map[string]any{}, nil, false
			case "agent.prompt":
				n := promptCalls.Add(1)
				if n <= 2 {
					return nil, &HerdrError{Code: "agent_not_ready", Message: "launch pending"}, false
				}
				return map[string]any{}, nil, false
			case "agent.get":
				return map[string]any{"agent": map[string]any{"pane_id": "w-d1:p1", "agent": "fake-cli", "agent_status": "working"}}, nil, false
			case "pane.read":
				return map[string]any{"read": map[string]any{"text": "Loading session...", "revision": promptCalls.Load()}}, nil, false
			default:
				return map[string]any{}, nil, false
			}
		})
		if err := sp.StartDream(context.Background(), "nightly"); err != nil {
			t.Fatalf("StartDream: %v", err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			sp.mu.Lock()
			ok := sp.dream != nil && sp.dream.started
			sp.mu.Unlock()
			if ok {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		sp.mu.Lock()
		started := sp.dream != nil && sp.dream.started
		entries := append([]*Entry(nil), sp.st.Entries...)
		sp.mu.Unlock()
		if !started {
			t.Fatalf("expected dream to start after transient working retries (promptCalls=%d, entries=%+v)", promptCalls.Load(), entries)
		}
		for _, e := range entries {
			if e.Tone == "error" {
				t.Fatalf("unexpected error entry on transient retry: %+v", e)
			}
		}
	})

	t.Run("stale working on dream pane self-heals via verified-idle direct dispatch", func(t *testing.T) {
		var sentText atomic.Int32
		var sentEnter atomic.Int32
		sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			switch method {
			case "workspace.list":
				return map[string]any{"workspaces": []any{}}, nil, false
			case "agent.list":
				return map[string]any{"agents": []any{}}, nil, false
			case "workspace.create":
				return map[string]any{
					"workspace": map[string]any{"workspace_id": "w-d2"},
					"root_pane": map[string]any{"pane_id": "w-d2:p1"},
				}, nil, false
			case "agent.start":
				return map[string]any{}, nil, false
			case "agent.prompt":
				return nil, &HerdrError{Code: "agent_not_ready", Message: "launch pending"}, false
			case "agent.get":
				return map[string]any{"agent": map[string]any{"pane_id": "w-d2:p1", "agent": "fake-cli", "agent_status": "working"}}, nil, false
			case "pane.read":
				return map[string]any{"read": map[string]any{"text": "❯ \n  ? for shortcuts", "revision": 1}}, nil, false
			case "pane.send_text":
				sentText.Add(1)
				return map[string]any{}, nil, false
			case "pane.send_keys":
				sentEnter.Add(1)
				return map[string]any{}, nil, false
			default:
				return map[string]any{}, nil, false
			}
		})
		if err := sp.StartDream(context.Background(), "manual"); err != nil {
			t.Fatalf("StartDream: %v", err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			sp.mu.Lock()
			ok := sp.dream != nil && sp.dream.started
			sp.mu.Unlock()
			if ok {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		sp.mu.Lock()
		started := sp.dream != nil && sp.dream.started
		entries := append([]*Entry(nil), sp.st.Entries...)
		sp.mu.Unlock()
		if !started || sentText.Load() != 1 || sentEnter.Load() != 1 {
			t.Fatalf("expected direct dispatch self-heal (started=%v text=%d enter=%d)", started, sentText.Load(), sentEnter.Load())
		}
		for _, e := range entries {
			if e.Tone == "error" {
				t.Fatalf("unexpected error entry after self-heal: %+v", e)
			}
		}
	})

	t.Run("stuck working on non-idle screen relaunches clean dream session", func(t *testing.T) {
		var creates atomic.Int32
		sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			switch method {
			case "workspace.list":
				return map[string]any{"workspaces": []map[string]any{{"workspace_id": "w-d3-1", "label": dreamLabel}}}, nil, false
			case "agent.list":
				return map[string]any{"agents": []any{}}, nil, false
			case "workspace.create":
				n := creates.Add(1)
				return map[string]any{
					"workspace": map[string]any{"workspace_id": fmt.Sprintf("w-d3-%d", n)},
					"root_pane": map[string]any{"pane_id": fmt.Sprintf("w-d3-%d:p1", n)},
				}, nil, false
			case "agent.start":
				return map[string]any{}, nil, false
			case "agent.prompt":
				if creates.Load() == 1 {
					return nil, &HerdrError{Code: "agent_not_ready", Message: "launch pending"}, false
				}
				return map[string]any{}, nil, false
			case "agent.get":
				return map[string]any{"agent": map[string]any{"pane_id": "w-d3-1:p1", "agent": "fake-cli", "agent_status": "working"}}, nil, false
			case "pane.read":
				return map[string]any{"read": map[string]any{"text": "Initializing plugins...", "revision": 1}}, nil, false
			default:
				return map[string]any{}, nil, false
			}
		})
		if err := sp.StartDream(context.Background(), "nightly"); err != nil {
			t.Fatalf("StartDream: %v", err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			sp.mu.Lock()
			ok := sp.dream != nil && sp.dream.started
			sp.mu.Unlock()
			if ok {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		sp.mu.Lock()
		started := sp.dream != nil && sp.dream.started
		sp.mu.Unlock()
		if !started || creates.Load() < 2 {
			t.Fatalf("expected clean relaunch to succeed (started=%v creates=%d)", started, creates.Load())
		}
	})

	t.Run("persistent working defers nightly first then reports friendly message without raw code", func(t *testing.T) {
		var routerStarts atomic.Int32
		sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			switch method {
			case "workspace.list":
				return map[string]any{"workspaces": []any{}}, nil, false
			case "agent.list":
				return map[string]any{"agents": []any{}}, nil, false
			case "workspace.create":
				lbl, _ := params["label"].(string)
				if lbl == routerLabel {
					routerStarts.Add(1)
					return map[string]any{
						"workspace": map[string]any{"workspace_id": "w-r"},
						"root_pane": map[string]any{"pane_id": "w-r:p1"},
					}, nil, false
				}
				return map[string]any{
					"workspace": map[string]any{"workspace_id": "w-d4"},
					"root_pane": map[string]any{"pane_id": "w-d4:p1"},
				}, nil, false
			case "agent.start":
				return map[string]any{}, nil, false
			case "agent.prompt":
				return nil, &HerdrError{Code: "agent_not_ready", Message: "launch pending"}, false
			case "agent.get":
				return map[string]any{"agent": map[string]any{"pane_id": "w-d4:p1", "agent": "fake-cli", "agent_status": "working"}}, nil, false
			case "pane.read":
				return map[string]any{"read": map[string]any{"text": "✻ Thinking… (8s · esc to interrupt)\n❯ ", "revision": 1}}, nil, false
			default:
				return map[string]any{}, nil, false
			}
		})
		now := time.Now()
		yesterday := now.AddDate(0, 0, -1)
		sp.setLastDream(yesterday)
		sp.mu.Lock()
		sp.st.Settings.DreamAt = fmt.Sprintf("%02d:%02d", now.Hour(), now.Minute())
		sp.mu.Unlock()

		// Nightly attempt #1: fails transiently -> silently deferred, NO error entry, last_dream unchanged!
		if err := sp.StartDream(context.Background(), "nightly"); err != nil {
			t.Fatalf("StartDream #1: %v", err)
		}
		waitDreamNil := func() {
			dl := time.Now().Add(3 * time.Second)
			for time.Now().Before(dl) {
				if !sp.dreaming() {
					return
				}
				time.Sleep(15 * time.Millisecond)
			}
			t.Fatal("timed out waiting for StartDream goroutine to finish")
		}
		waitDreamNil()

		sp.mu.Lock()
		retries1 := sp.dreamNightlyRetries
		retryAfter1 := sp.dreamRetryAfter
		var errEntries1 []*Entry
		for _, e := range sp.st.Entries {
			if e.Tone == "error" {
				errEntries1 = append(errEntries1, e)
			}
		}
		sp.mu.Unlock()
		if retries1 != 1 || retryAfter1.IsZero() {
			t.Fatalf("expected silent nightly deferral (retries=%d retryAfter=%v)", retries1, retryAfter1)
		}
		if len(errEntries1) != 0 {
			t.Fatalf("first transient nightly failure must NOT emit red error entry: %+v", errEntries1)
		}
		if got := sp.lastDream(); got.After(yesterday.Add(time.Minute)) {
			t.Fatalf("deferred nightly failure must not advance last_dream yet: got %v", got)
		}

		// Wait out the short backoff and run attempt #2 (exhausts retries -> friendly error + advances last_dream + wakes router).
		time.Sleep(60 * time.Millisecond)
		if err := sp.StartDream(context.Background(), "nightly"); err != nil {
			t.Fatalf("StartDream #2: %v", err)
		}
		waitDreamNil()

		sp.mu.Lock()
		var errEntries2 []*Entry
		for _, e := range sp.st.Entries {
			if e.Tone == "error" {
				errEntries2 = append(errEntries2, e)
			}
		}
		sp.mu.Unlock()
		if len(errEntries2) != 1 {
			t.Fatalf("expected exactly 1 friendly error entry after retry exhaustion, got %+v", errEntries2)
		}
		msg := errEntries2[0].Text
		if !strings.Contains(msg, "忙碌") || strings.Contains(msg, "agent_blocked") || strings.Contains(msg, "agent is working") {
			t.Fatalf("error message not human-friendly or leaked raw code: %q", msg)
		}
		if got := sp.lastDream(); got.Before(now.Add(-5 * time.Second)) {
			t.Fatalf("final nightly failure must advance last_dream: got %v", got)
		}
		dl := time.Now().Add(time.Second)
		for time.Now().Before(dl) {
			sp.mu.Lock()
			launching := sp.routerLaunching
			sp.mu.Unlock()
			if routerStarts.Load() > 0 && !launching {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if routerStarts.Load() == 0 {
			t.Fatal("expected failed StartDream to wake the router back up via ensureRouter")
		}
	})
}
