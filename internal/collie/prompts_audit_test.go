package collie

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestCLITimerAddAndReorderKnownFlagsFirst(t *testing.T) {
	t.Parallel()

	// Flags before positional args.
	body1, err := parseTimerAdd([]string{"--to", "w1", "--thread", "t-build", "in 30m", "check", "status"})
	if err != nil {
		t.Fatalf("parseTimerAdd flags-first: %v", err)
	}
	if body1["target"] != "w1" || body1["thread"] != "t-build" || body1["spec"] != "in 30m" || body1["text"] != "check status" {
		t.Fatalf("unexpected flags-first body: %+v", body1)
	}

	// Flags after positional args (previously silently dropped by Go flag.Parse).
	body2, err := parseTimerAdd([]string{"in 30m", "check status", "--to", "w1", "--thread", "t-build"})
	if err != nil {
		t.Fatalf("parseTimerAdd flags-last: %v", err)
	}
	if body2["target"] != "w1" || body2["thread"] != "t-build" || body2["spec"] != "in 30m" || body2["text"] != "check status" {
		t.Fatalf("unexpected flags-last body: %+v", body2)
	}

	// Inline --to=w2 syntax after positional args, plus dash-prefixed body token must not fail.
	body3, err := parseTimerAdd([]string{"every 2h", "review", "- item 1", "--to=w2"})
	if err != nil {
		t.Fatalf("parseTimerAdd inline flag + dash text: %v", err)
	}
	if body3["target"] != "w2" || body3["spec"] != "every 2h" || body3["text"] != "review - item 1" {
		t.Fatalf("unexpected inline body: %+v", body3)
	}

	// parseReply with trailing flags after positional text.
	rBody, err := parseReply([]string{"Ship it?", "--re", "t42", "--opt", "Yes", "--opt", "No", "--file", "/tmp/report.md"}, nil, true)
	if err != nil {
		t.Fatalf("parseReply trailing flags: %v", err)
	}
	if rBody["text"] != "Ship it?" || rBody["re"] != "t42" {
		t.Fatalf("unexpected parseReply body: %+v", rBody)
	}
	if opts, _ := rBody["options"].([]string); len(opts) != 2 || opts[0] != "Yes" || opts[1] != "No" {
		t.Fatalf("unexpected parseReply options: %+v", rBody["options"])
	}
	if files, _ := rBody["files"].([]string); len(files) != 1 || files[0] != "/tmp/report.md" {
		t.Fatalf("unexpected parseReply files: %+v", rBody["files"])
	}

	// parseSpawn with trailing flags after task text.
	sBody, err := parseSpawn([]string{"investigate logs", "--name", "log-check", "--label", "查日志", "--machine", "mac", "--subscribe"}, nil, true)
	if err != nil {
		t.Fatalf("parseSpawn trailing flags: %v", err)
	}
	if sBody["task"] != "investigate logs" || sBody["name"] != "log-check" || sBody["label"] != "查日志" || sBody["machine"] != "mac" || sBody["subscribe"] != true {
		t.Fatalf("unexpected parseSpawn body: %+v", sBody)
	}

	// parseFeishuReply & parseForgeComment with trailing --confirm.
	fBody, err := parseFeishuReply([]string{"已修复，请刷新验证", "--chat", "oc_1", "--reply-to", "om_1", "--confirm"}, nil, true)
	if err != nil || fBody["chat_id"] != "oc_1" || fBody["reply_to_message_id"] != "om_1" || fBody["text"] != "已修复，请刷新验证" {
		t.Fatalf("parseFeishuReply trailing flags: body=%+v err=%v", fBody, err)
	}
	prov, gBody, err := parseForgeComment([]string{"LGTM", "--thread", "github:org/repo#9", "--confirm"}, nil, true)
	if err != nil || prov != "github" || gBody["body"] != "LGTM" || gBody["repo"] != "org/repo" || gBody["number"] != 9 {
		t.Fatalf("parseForgeComment trailing flags: prov=%q body=%+v err=%v", prov, gBody, err)
	}

	// routerDoc lists [--to WORKER] [--thread T] before positional arguments.
	if !strings.Contains(routerDoc, "{{BIN}} timer add [--to WORKER] [--thread T]") {
		t.Fatalf("routerDoc timer add must place [--to WORKER] before positional args")
	}

	// parsePeerPair usage no longer references outdated collie-peer://v1/.
	if _, _, _, err := parsePeerPair(nil); err == nil || strings.Contains(err.Error(), "collie-peer://v1/") {
		t.Fatalf("parsePeerPair error = %v, want updated link-or-code usage", err)
	}
}

func TestDeliverSpillPreservesGuardrailsAndWorkerBrief(t *testing.T) {
	t.Parallel()

	// 1. GitForge advise event with 1200-rune body: 700-rune spill keeps guardrail, thread, and forge comment command intact.
	sp, mgr, adapter, _ := newTestForgeEnv(t, &stubForgeProvider{name: "mockforge"})
	sp.bin = "/opt/bin/collie"
	sink := &managerSink{mgr: mgr, kind: "mockforge"}
	longBody := strings.Repeat("详细的 PR 变更说明与压测数据记录，", 80) // >1200 runes
	ok, err := adapter.emitItem(context.Background(), ForgeConfig{HandleMode: forgeModeAdvise}, ForgeItem{
		Kind:   "review",
		Repo:   "octo/collie",
		Number: 88,
		Title:  "Fix prompt truncation",
		Author: "alice",
		Body:   longBody,
		URL:    "https://example.com/octo/collie/pull/88",
		At:     time.Now(),
	}, sink)
	if err != nil || !ok {
		t.Fatalf("emitItem advise: ok=%v err=%v", ok, err)
	}
	forgeTrig := sp.st.Triggers[len(sp.st.Triggers)-1]
	deliveredForge := formatDeliverPrompt(routerName, false, "", 200, sp.cliBin(), []*Trigger{forgeTrig})
	for _, want := range []string{
		"严禁未经人类确认",
		"mockforge:octo/collie#88",
		`/opt/bin/collie forge comment --thread mockforge:octo/collie#88 --confirm`,
		"[spilled; run `/opt/bin/collie show " + forgeTrig.ID + "`]",
	} {
		if !strings.Contains(deliveredForge, want) {
			t.Fatalf("delivered GitForge prompt missing %q:\n%s", want, deliveredForge)
		}
	}

	// 2. Feishu group feedback with huge groupCtx (2500 runes): 700-rune spill preserves tag, guardrail, feishu reply cmd, and feedback body!
	hugeCtx := "[群聊最近上下文]\n" + strings.Repeat("甲同学：讨论了一些背景闲聊内容\n", 120)
	fbText := formatFeishuGroupFeedbackWithBin("/opt/bin/collie", "林同学 (ou_a…1)", "oc_grp1", "om_msg9", "暗黑模式按钮对比度偏低", hugeCtx)
	fbTrig := &Trigger{ID: "t55", Source: "webhook:feishu", Thread: mainThread, From: "林同学", Text: fbText, At: time.Now()}
	deliveredFB := formatDeliverPrompt(routerName, false, "", 200, "/opt/bin/collie", []*Trigger{fbTrig})
	for _, want := range []string{
		feishuGroupFeedbackTag,
		"群 ID：oc_grp1",
		"消息 ID：om_msg9",
		`/opt/bin/collie feishu reply --chat oc_grp1 --reply-to om_msg9 --confirm`,
		"反馈内容：\n  暗黑模式按钮对比度偏低",
		"[spilled; run `/opt/bin/collie show t55`]",
	} {
		if !strings.Contains(deliveredFB, want) {
			t.Fatalf("delivered Feishu feedback prompt missing %q:\n%s", want, deliveredFB)
		}
	}
	// Trigger quote extraction keeps only the feedback content without trailing group context.
	sp.mu.Lock()
	sp.st.Triggers = append(sp.st.Triggers, fbTrig)
	q := sp.quoteLocked(fbTrig.ID)
	sp.mu.Unlock()
	if q == nil || q.Text != "暗黑模式按钮对比度偏低" {
		t.Fatalf("feedback trigger quote = %+v, want clean feedback text only", q)
	}

	// 3. Worker initial brief (2000 runes) is NOT spilled at 700 runes; the
	// task leads and the new plain collaboration footer (report / BLOCKED) is
	// preserved, with none of the old role-override / fake-system wording.
	w := &Worker{Name: "wk-long", Thread: mainThread, Task: strings.Repeat("Implement step detail. ", 90)}
	brief := workerBrief("/remote/bin/collie", w)
	wkTrig := &Trigger{ID: "t77", Source: "system", Thread: mainThread, From: routerName, Text: brief, At: time.Now()}
	deliveredWk := formatDeliverPrompt("wk-long", false, "", 200, "/remote/bin/collie", []*Trigger{wkTrig})
	if strings.Contains(deliveredWk, "[spilled;") {
		t.Fatalf("normal 2000-rune worker brief should not be spilled:\n%s", deliveredWk)
	}
	for _, want := range []string{
		workerBriefFooterHeading + ` for worker "wk-long" (thread ` + mainThread + `):`,
		"`/remote/bin/collie report`",
		"BLOCKED:",
	} {
		if !strings.Contains(deliveredWk, want) {
			t.Fatalf("worker brief missing collaboration note %q:\n%s", want, deliveredWk)
		}
	}
	if strings.Contains(deliveredWk, "`[collie]`") {
		t.Fatalf("softened worker brief must not reintroduce bracketed [collie] tag note:\n%s", deliveredWk)
	}
	for _, banned := range []string{"You are worker", "managed by Collie", "Collie relays between you and the human", "system · from collie", "How this works:"} {
		if strings.Contains(deliveredWk, banned) {
			t.Fatalf("task-first worker brief must not contain old injection-shaped wording %q:\n%s", banned, deliveredWk)
		}
	}
	if !strings.HasPrefix(deliveredWk, strings.TrimSpace(w.Task)[:32]) {
		t.Fatalf("worker brief must lead with the task body:\n%s", deliveredWk)
	}

	// 4. Oversized worker brief (>6500 runes) spills only the task body with
	// the target bin while preserving the trailing collaboration footer
	// (report / BLOCKED notes) after the spill note.
	wHuge := &Worker{Name: "wk-huge", Thread: mainThread, Task: strings.Repeat("Very long specification line.\n", 260)}
	hugeBrief := workerBrief("/remote/bin/collie", wHuge)
	wkHugeTrig := &Trigger{ID: "t78", Source: "system", Thread: mainThread, From: routerName, Text: hugeBrief, At: time.Now()}
	deliveredHuge := formatDeliverPrompt("wk-huge", false, "", 200, "/remote/bin/collie", []*Trigger{wkHugeTrig})
	if !strings.Contains(deliveredHuge, "[spilled; run `/remote/bin/collie show t78`]") {
		t.Fatalf("oversized worker brief missing target-bin spill note:\n%s", deliveredHuge)
	}
	for _, want := range []string{
		workerBriefFooterHeading,
		"`/remote/bin/collie report`",
		"BLOCKED:",
	} {
		if !strings.Contains(deliveredHuge, want) {
			t.Fatalf("oversized worker brief lost collaboration footer %q:\n%s", want, deliveredHuge)
		}
	}
	spillIdx := strings.Index(deliveredHuge, "[spilled;")
	footIdx := strings.Index(deliveredHuge, workerBriefFooterHeading)
	if spillIdx < 0 || footIdx < 0 || spillIdx > footIdx {
		t.Fatalf("spill note must precede the preserved collaboration footer (spill=%d foot=%d):\n%s", spillIdx, footIdx, deliveredHuge)
	}
	if !strings.HasSuffix(deliveredHuge, "your suggested option.") {
		t.Fatalf("oversized brief must keep the softened collaboration footer as its tail:\n%s", deliveredHuge)
	}
}

func TestWriteRouterFilesInjectsPermissionsDefaultsAndOpenSourceClean(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	sp.bin = "/usr/local/bin/collie"

	// 1. Bypass mode with machine/model/effort set.
	sp.mu.Lock()
	sp.st.Settings.AskPermissions = false
	sp.st.Settings.WorkerKind = "codex"
	sp.st.Settings.WorkerCwd = sp.s.home
	sp.st.Settings.WorkerMachine = "macbook"
	sp.st.Settings.WorkerModel = "o4-mini"
	sp.st.Settings.WorkerEffort = "high"
	sp.mu.Unlock()
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles bypass: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	if re := regexp.MustCompile(`\{\{[^}]+\}\}`); re.MatchString(doc) {
		t.Fatalf("ROUTER.md has unreplaced placeholders: %v", re.FindAllString(doc, -1))
	}
	for _, want := range []string{
		"Defaults: kind codex, cwd ~, machine macbook, model o4-mini, effort high, permissions bypass.",
		"currently `bypass`",
		"Live screen (local & remote)",
		"auto-hibernates",
		"machines/workers/threads/timers",
		"`--file PATH`",
		"`peer`",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("ROUTER.md missing %q:\n%s", want, doc)
		}
	}
	// Zero personal / non-public leftovers.
	for _, bad := range []string{"book-df.md", "GPT-6.1-Sol", "6.1sol"} {
		if strings.Contains(doc, bad) {
			t.Fatalf("ROUTER.md must not contain leftover %q", bad)
		}
	}
	// Size guard: rendered ROUTER.md stays within the slimmed ~7–8 KB budget.
	if len(b) > 8600 {
		t.Fatalf("ROUTER.md size = %d bytes, expected <= 8600 bytes after slimming", len(b))
	}

	// 2. AskPermissions=true updates ROUTER.md permissions mode to ask-before-tool.
	sp.mu.Lock()
	sp.st.Settings.AskPermissions = true
	sp.mu.Unlock()
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles ask-before-tool: %v", err)
	}
	b2, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc2 := string(b2)
	if !strings.Contains(doc2, "permissions ask-before-tool.") || !strings.Contains(doc2, "currently `ask-before-tool`") {
		t.Fatalf("ROUTER.md did not reflect AskPermissions=true:\n%s", doc2)
	}
}

func TestShowWorkerLocalVsRemoteAndListFlag(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	sp.bin = "/opt/collie/bin/collie"
	sp.s.herdr = newHerdr("", "hub", sp.dir)

	sp.mu.Lock()
	sp.st.Workers["local-wk"] = &Worker{Name: "local-wk", Kind: "claude", Machine: "", Cwd: "/tmp", Status: "idle", Thread: mainThread, CreatedAt: time.Now()}
	sp.st.Workers["remote-wk"] = &Worker{Name: "remote-wk", Kind: "claude", Machine: "mac", Cwd: "/Users/me", Status: "idle", Thread: mainThread, CreatedAt: time.Now()}
	sp.mu.Unlock()

	localOut, ok := sp.Show("local-wk")
	if !ok || !strings.Contains(localOut, "terminal: /opt/collie/bin/collie show --screen local-wk --source recent-unwrapped --lines 80") {
		t.Fatalf("Show(local-wk) missing unified show --screen hint: %q", localOut)
	}
	remoteOut, ok := sp.Show("remote-wk")
	if !ok {
		t.Fatalf("Show(remote-wk) not found")
	}
	if strings.Contains(remoteOut, "herdr agent read") {
		t.Fatalf("Show(remote-wk) must not reference local herdr agent read:\n%s", remoteOut)
	}
	if !strings.Contains(remoteOut, "machine: mac (remote worker)") || !strings.Contains(remoteOut, "terminal: /opt/collie/bin/collie show --screen remote-wk --source recent-unwrapped --lines 80") {
		t.Fatalf("Show(remote-wk) missing remote machine or unified show --screen hint:\n%s", remoteOut)
	}

	listOut := sp.List()
	if !strings.Contains(listOut, "`/opt/collie/bin/collie spawn --machine`") {
		t.Fatalf("List() should use double-dash --machine and sp.bin:\n%s", listOut)
	}
}

func TestShowWorkerActivityAndProgressSignals(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude", "projects", "-tmp-show-proj")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))

	db, err := openDB(filepath.Join(home, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st, err := loadState(db, home)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 5, 2, 54, 30, 0, time.Local)
	srv := &Server{home: home, herdr: newHerdr("", "hub", home)}
	sp := &Super{
		s:     srv,
		db:    db,
		dir:   home,
		st:    st,
		subs:  map[chan struct{}]bool{},
		nowFn: func() time.Time { return now },
	}
	srv.sup = sp

	// 1. Local working worker with transcript todo progress -> exposes last active, step progress, and --source visible.
	sessWithTodo := "sess-show-todo-1"
	txWithTodo := filepath.Join(claudeDir, sessWithTodo+".jsonl")
	todoLine := `{"type":"assistant","timestamp":"2026-12-05T02:54:00Z","message":{"id":"m1","role":"assistant","content":[{"type":"tool_use","id":"tu1","name":"TodoWrite","input":{"todos":[{"content":"Inspect bug","status":"completed"},{"content":"Patch loop","status":"completed"},{"content":"Add tests","status":"completed"},{"content":"Fix show signals","status":"in_progress"},{"content":"Run race suite","status":"pending"},{"content":"Hot swap hub","status":"pending"}]}}]}}` + "\n"
	if err := os.WriteFile(txWithTodo, []byte(todoLine), 0o600); err != nil {
		t.Fatal(err)
	}
	activeAt := now.Add(-30 * time.Second)
	if err := os.Chtimes(txWithTodo, activeAt, activeAt); err != nil {
		t.Fatal(err)
	}

	// 2. Local idle worker with NO todo progress -> exposes last active without progress line or extra blank line.
	sessNoTodo := "sess-show-notodo-2"
	txNoTodo := filepath.Join(claudeDir, sessNoTodo+".jsonl")
	if err := os.WriteFile(txNoTodo, []byte(`{"type":"user","message":{"role":"user","content":"hi"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	idleActiveAt := now.Add(-5 * time.Minute)
	if err := os.Chtimes(txNoTodo, idleActiveAt, idleActiveAt); err != nil {
		t.Fatal(err)
	}

	sp.mu.Lock()
	sp.st.Workers["wk-progress"] = &Worker{
		Name:      "wk-progress",
		Kind:      "claude",
		Cwd:       "/tmp/show-proj",
		Task:      "Implement show signals",
		Thread:    mainThread,
		PaneID:    "w5:p1",
		Session:   sessWithTodo,
		Status:    "working",
		CreatedBy: "collie",
		CreatedAt: now.Add(-10 * time.Minute),
	}
	sp.st.Workers["wk-plain"] = &Worker{
		Name:      "wk-plain",
		Kind:      "claude",
		Cwd:       "/tmp/show-proj",
		Task:      "Simple lookup",
		Thread:    mainThread,
		PaneID:    "w6:p1",
		Session:   sessNoTodo,
		Status:    "idle",
		CreatedBy: "collie",
		CreatedAt: now.Add(-12 * time.Minute),
	}
	sp.mu.Unlock()

	outProg, ok := sp.Show("wk-progress")
	if !ok {
		t.Fatal("Show(wk-progress) not found")
	}
	wantLast := "last active: " + activeAt.Format("01-02 15:04") + " (30s ago)\n"
	wantProg := "progress: step 4/6 · Fix show signals\n"
	if !strings.Contains(outProg, wantLast) {
		t.Fatalf("Show(wk-progress) missing %q:\n%s", wantLast, outProg)
	}
	if !strings.Contains(outProg, wantProg) {
		t.Fatalf("Show(wk-progress) missing %q:\n%s", wantProg, outProg)
	}
	if !strings.Contains(outProg, "terminal: collie show --screen wk-progress --source visible --lines 80") {
		t.Fatalf("working worker Show() should recommend --source visible:\n%s", outProg)
	}

	outPlain, ok := sp.Show("wk-plain")
	if !ok {
		t.Fatal("Show(wk-plain) not found")
	}
	wantPlainLast := "last active: " + idleActiveAt.Format("01-02 15:04") + " (5m ago)\n\ntask:\n"
	if !strings.Contains(outPlain, wantPlainLast) {
		t.Fatalf("Show(wk-plain) should omit progress with no extra blank line (want %q):\n%s", wantPlainLast, outPlain)
	}
	if strings.Contains(outPlain, "progress:") {
		t.Fatalf("Show(wk-plain) must omit progress line when absent:\n%s", outPlain)
	}
	if !strings.Contains(outPlain, "terminal: collie show --screen wk-plain --source recent-unwrapped --lines 80") {
		t.Fatalf("idle worker Show() should keep --source recent-unwrapped:\n%s", outPlain)
	}
}

func TestRouterDocThinRoutingPositiveGuidance(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	sp.bin = "collie"
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 8200 {
		t.Fatalf("ROUTER.md exceeded 8200 byte budget: %d", len(b))
	}
	doc := string(b)
	for _, want := range []string{
		"on human messages, reply via `collie reply` or dispatch first",
		"prefer over `list`",
		"show --screen WORKER --source visible --lines 80",
		"check status/`show`/`show --screen`",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("ROUTER.md missing thin-routing guidance %q:\n%s", want, doc)
		}
	}
}

func TestSessionStartAndDreamPromptImprovements(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)

	// P1-1: sessionStart avoids unconditionally re-reading already-loaded ROUTER.md.
	s := sp.sessionStart()
	if !strings.Contains(s, "If ROUTER.md is not already loaded") {
		t.Fatalf("sessionStart should conditionally read ROUTER.md: %q", s)
	}

	// P0-3, P0-6, P1-1, P1-4, P1-5, P1-6 in dreamPrompt.
	bypassPrompt := renderDreamPrompt("2026-11-29-0400", "/opt/collie", 10, "", false)
	if !strings.HasPrefix(bypassPrompt, "Scheduled offline memory-maintenance session") {
		t.Fatalf("dreamPrompt must open neutrally without injection-shaped override wording:\n%s", bypassPrompt)
	}
	if strings.Contains(bypassPrompt, "Ignore the router instructions") {
		t.Fatalf("dreamPrompt must not contain literal prompt-injection phrase 'Ignore the router instructions':\n%s", bypassPrompt)
	}
	for _, want := range []string{
		"[claps:N]",
		"check notes/skills.md if present",
		"in the human's language",
		"Attention:",
		"待关注：",
		"/opt/collie list",
	} {
		if !strings.Contains(bypassPrompt, want) {
			t.Fatalf("bypass dreamPrompt missing %q", want)
		}
	}
	for _, bad := range []string{"notes/skills.md says where they live", "80 Chinese characters", "one sentence in Chinese"} {
		if strings.Contains(bypassPrompt, bad) {
			t.Fatalf("dreamPrompt must not contain %q", bad)
		}
	}

	askPrompt := renderDreamPrompt("2026-11-29-0400", "/opt/collie", 10, "", true)
	if !strings.Contains(askPrompt, "ask-before-tool") || !strings.Contains(askPrompt, "skip silent deletion and perform read-only inventory only") {
		t.Fatalf("AskPermissions=true dreamPrompt must restrict hygiene to read-only inventory:\n%s", askPrompt)
	}

	// P0-6: memoryRules includes read-only inspection without whitelisting destructive cleanup.
	rules := memoryRules("/tmp/router")
	hasRule := func(want string) bool {
		for _, r := range rules {
			if r == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"Bash(df:*)", "Bash(git status:*)", "Bash(git worktree list:*)", "Bash(git branch:*)"} {
		if !hasRule(want) {
			t.Fatalf("memoryRules missing read-only rule %q", want)
		}
	}
	for _, r := range rules {
		if strings.Contains(r, "git worktree remove") || strings.Contains(r, "rm -rf") {
			t.Fatalf("memoryRules must not whitelist destructive rule %q", r)
		}
	}

	// Bilingual dream journal skill/fix prefixes.
	enJournal := filepath.Join(t.TempDir(), "2026-11-29-0400.md")
	if err := os.WriteFile(enJournal, []byte("# Dream\nTidied memory and pruned 1 merged worktree.\nSkill candidates: db-readonly-query, release-check\nSkills to fix: feishu-todo (missed threads)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := dreamSummary(enJournal); got != "Tidied memory and pruned 1 merged worktree." {
		t.Fatalf("dreamSummary(en) = %q", got)
	}
	if got := dreamLineAny(enJournal, dreamSkillsPrefix, dreamSkillsPrefixEN); got != "db-readonly-query, release-check" {
		t.Fatalf("dreamLineAny(skills) = %q", got)
	}
	if got := dreamLineAny(enJournal, dreamFixPrefix, dreamFixPrefixEN); got != "feishu-todo (missed threads)" {
		t.Fatalf("dreamLineAny(fixes) = %q", got)
	}
}

func TestDreamAttentionGateAvoidsRoutineCleanupFalsePositives(t *testing.T) {
	t.Parallel()

	// Routine cleanup mentioning sockets / disk usage must NOT trigger morning brief alerts.
	routineJournal := strings.Join([]string{
		"整理了近期记忆并完成了常规清理。",
		"",
		"- 已清理 1 个孤儿 socket，磁盘使用率 38%。",
		"- Cleaned 2 merged worktrees and 1 stale socket; disk usage 42%.",
		"- 常规巡检：工作盘磁盘占用 35%，无遗留异常。",
	}, "\n")
	if hits := dreamAttentionLines(routineJournal); len(hits) != 0 {
		t.Fatalf("routine cleanup journal falsely triggered attention hits: %v", hits)
	}

	// Explicit Attention: / 待关注： lines MUST be captured cleanly.
	flaggedJournal := strings.Join([]string{
		"整理了近期记忆并巡检了磁盘。",
		"",
		"- 已清理 1 个孤儿 socket。",
		"- Attention: /data disk is 94% full with 5 unmerged worktrees.",
		"- 待关注：有 2 个长时间空闲的外部计算节点待确认是否释放。",
	}, "\n")
	hits := dreamAttentionLines(flaggedJournal)
	if len(hits) != 2 {
		t.Fatalf("flagged journal hits = %v, want 2 explicit attention lines", hits)
	}
	if !strings.Contains(hits[0], "Attention:") || !strings.Contains(hits[1], "待关注：") {
		t.Fatalf("unexpected explicit hits: %v", hits)
	}
}

func TestReplyLenStripsRichBlocksAndRouterScreenErrorAnchor(t *testing.T) {
	t.Parallel()

	richReply := strings.Join([]string{
		"回归测试全部通过：",
		"",
		"```metrics",
		"通过率 | 100% | +2%",
		"总耗时 | 12.4s | -1.8s",
		"```",
		"",
		"```steps",
		"[x] 静态检查 | go vet 通过",
		"[x] 竞态测试 | go test -race 全绿",
		"```",
		"",
		"```mermaid",
		"graph LR",
		"  A[Start] --> B[Verify] --> C[Done]",
		"```",
		"",
		"```html-card",
		"<div style=\"color:var(--collie-fg)\">" + strings.Repeat("long html card content ", 60) + "</div>",
		"```",
		"",
		"<details><summary>展开详细日志</summary>",
		strings.Repeat("hidden detail line word ", 120),
		"</details>",
	}, "\n")

	n := replyLen(richReply)
	// Visible prose: "回归测试全部通过：" (9) + "展开详细日志" (6) = 15.
	if n != 15 {
		t.Fatalf("replyLen(richReply) = %d, want 15", n)
	}

	// Ordinary code blocks still count toward visible length.
	withCode := "结果：\n```go\nfmt.Println(\"ok\")\n```"
	if replyLen(withCode) <= 3 {
		t.Fatalf("ordinary code block should still be counted, got %d", replyLen(withCode))
	}

	// routerScreenError anchors after the new deliver() footer (both default and custom bin paths).
	for _, footer := range []string{
		"Use `collie reply` only when the human needs a response (usually ≤200 chars for plain updates).",
		"Use `/opt/bin/mycollie reply` only when the human needs a response (usually ≤200 chars for plain updates).",
	} {
		screen := strings.Join([]string{
			"  API Error: 500 mentioned inside event body above footer",
			footer,
			"⎿  API Error: 529 overloaded",
			"❯ ",
		}, "\n")
		if got := routerScreenError(screen); got != "⎿  API Error: 529 overloaded ❯" {
			t.Fatalf("routerScreenError(%q) = %q, want overloaded error", footer, got)
		}

		cleanScreen := strings.Join([]string{
			"  API Error: 500 mentioned inside event body above footer",
			footer,
			"❯ ",
		}, "\n")
		if got := routerScreenError(cleanScreen); got != "" {
			t.Fatalf("routerScreenError(%q) on clean screen = %q, want empty", footer, got)
		}
	}

	// Peer guard text respects custom bin and avoids rigid 3-line rule.
	peerText := buildPeerGuardTextWithBin("/opt/bin/collie", &Peer{ID: "sam", Name: "Sam", Mode: "advise"}, PeerInboxPayload{
		MsgID: "pm_1", TopicID: "build", Kind: "ask", Subject: "CI", Body: "Is main green?",
	}, "peer:sam:build")
	if !strings.Contains(peerText, "`/opt/bin/collie peer send`") || !strings.Contains(peerText, "`/opt/bin/collie reply --re <trigger_id>`") {
		t.Fatalf("buildPeerGuardTextWithBin did not propagate bin:\n%s", peerText)
	}
	if strings.Contains(peerText, "3 行结论") {
		t.Fatalf("buildPeerGuardTextWithBin should not hardcode rigid 3-line conclusion:\n%s", peerText)
	}
}
