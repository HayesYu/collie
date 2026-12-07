package collie

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func resetNoteAuditHistoryForTest(t *testing.T) {
	t.Helper()
	history.Lock()
	origList := append([]*Ended(nil), history.list...)
	origLoaded := history.loaded
	history.list = nil
	history.loaded = true
	history.Unlock()
	t.Cleanup(func() {
		history.Lock()
		history.list = origList
		history.loaded = origLoaded
		history.Unlock()
	})
}

func newNoteAuditTestSuper(t *testing.T) (*Super, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(dir, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(dir, ".codex"))
	t.Setenv("AGY_CLI_HOME", filepath.Join(dir, ".gemini", "antigravity-cli"))

	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st := defaultState(dir)
	srv := &Server{home: dir, dataDir: dir, web: fstest.MapFS{}}
	sp := &Super{
		s:    srv,
		db:   db,
		dir:  dir,
		bin:  "collie",
		st:   st,
		subs: map[chan struct{}]bool{},
		workerRuntime: workerRuntime{
			lastScreen:  map[string]screenMark{},
			transcripts: map[string]*transcript{},
			noAgent:     map[string]time.Time{},
		},
	}
	srv.sup = sp
	sp.ensureMemory()
	return sp, dir
}

func writeNoteFixture(t *testing.T, sp *Super, rel, content string, mtime time.Time) {
	t.Helper()
	p := filepath.Join(sp.memDir(), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if !mtime.IsZero() {
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExtractNoteRefsBoundariesAndFilters(t *testing.T) {
	t.Parallel()
	known := map[string]string{
		"deploy.md":    "deploy.md",
		"api-guide.md": "API-Guide.md",
		"项目复盘.md":      "项目复盘.md",
	}

	collect := func(text string) []string {
		var got []string
		extractNoteRefs(text, known, func(base string) {
			got = append(got, base)
		})
		return got
	}

	cases := []struct {
		name string
		text string
		want []string
	}{
		{"posix relative", "Read memory/notes/deploy.md now", []string{"deploy.md"}},
		{"windows backslash", `cat C:\work\memory\notes\deploy.md`, []string{"deploy.md"}},
		{"case insensitive and punctuation", "See notes/api-guide.md. Also notes/deploy.md#L10 and notes/deploy.md:42", []string{"API-Guide.md", "deploy.md", "deploy.md"}},
		{"unicode with CJK neighbors", "请看notes/项目复盘.md，顺便核对 notes/deploy.md", []string{"项目复盘.md", "deploy.md"}},
		{"ignores archive subpath", "Read memory/notes/archive/deploy.md", nil},
		{"ignores non-boundary prefix", "See footnotes/deploy.md and release-notes/deploy.md and my_notes/deploy.md", nil},
		{"ignores extended filename suffix", "Backup at notes/deploy.md.bak or notes/deploy.mdx", nil},
		{"ignores index.md", "Read memory/notes/index.md", nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := collect(tc.text)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("extractNoteRefs(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

func TestAuditNoteReadRates30DayHotAndColdAcrossFormats(t *testing.T) {
	resetNoteAuditHistoryForTest(t)
	sp, dir := newNoteAuditTestSuper(t)
	now := time.Now().UTC().Truncate(time.Second)

	// Seed top-level topic notes (plus index.md and archive/ which must never enter the audit).
	writeNoteFixture(t, sp, "notes/index.md", "# Notes\n- deploy.md\n- stale-unused.md\n- index-mentioned-only.md\n", now.AddDate(0, 0, -1))
	writeNoteFixture(t, sp, "notes/archive/legacy-history.md", "# Archived\nold log\n", now.AddDate(0, 0, -60))

	writeNoteFixture(t, sp, "notes/deploy.md", "# Deploy\nactive deploy note\n", now.AddDate(0, 0, -5))
	writeNoteFixture(t, sp, "notes/codex-ops.md", "# Codex Ops\nactive ops note\n", now.AddDate(0, 0, -6))
	writeNoteFixture(t, sp, "notes/agy-guide.md", "# Agy Guide\nactive guide\n", now.AddDate(0, 0, -7))
	writeNoteFixture(t, sp, "notes/acp-runbook.md", "# ACP Runbook\nactive runbook\n", now.AddDate(0, 0, -8))
	writeNoteFixture(t, sp, "notes/项目复盘.md", "# 项目复盘\n中文笔记\n", now.AddDate(0, 0, -9))

	writeNoteFixture(t, sp, "notes/stale-unused.md", "# Stale\nnever read\n", now.AddDate(0, 0, -28))
	writeNoteFixture(t, sp, "notes/old-expired.md", "# Expired\nread 35 days ago only\n", now.AddDate(0, 0, -25))
	writeNoteFixture(t, sp, "notes/write-only.md", "# Write Only\nwritten recently, never read\n", now.AddDate(0, 0, -10))
	writeNoteFixture(t, sp, "notes/index-mentioned-only.md", "# Index Only\n"+strings.Repeat("line\n", 120), now.AddDate(0, 0, -20))

	tsRecent := func(daysAgo int) string { return now.AddDate(0, 0, -daysAgo).Format(time.RFC3339) }
	tsOld := now.AddDate(0, 0, -40).Format(time.RFC3339)

	// 1) Claude recent session (in router's native Claude project dir):
	//    - Session-start preamble mentions oversized notes/index-mentioned-only.md (MUST NOT count!)
	//    - Read(memory/notes/index.md) returns tool_result listing notes/index-mentioned-only.md and notes/stale-unused.md (MUST NOT count!)
	//    - Write(memory/notes/write-only.md) is Category="edit" (MUST NOT count!)
	//    - Old turn (40d ago) reads notes/old-expired.md (MUST NOT count!)
	//    - Recent turn reads notes/deploy.md via Read tool + references notes/deploy.md in assistant reply (= 2 hits, 1 session)
	//    - Recent turn reads notes/\u9879\u76ee\u590d\u76d8.md (JSON \u-escaped UTF-8!)
	claudeProjDir := filepath.Join(dir, ".claude", "projects", claudeProjectSlug(sp.routerDir()))
	if err := os.MkdirAll(claudeProjDir, 0o700); err != nil {
		t.Fatal(err)
	}
	claudePath := filepath.Join(claudeProjDir, "sess-claude-recent.jsonl")
	claudeLines := []string{
		fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"content":"[collie] Session start. If ROUTER.md is not already loaded in your project instructions, read ROUTER.md.\nOversized memory files: notes/index-mentioned-only.md (12.0 KB > 10.0 KB). Once these events are handled, split oversized notes.\n\n[human] 帮我检查部署流程"}}`, tsRecent(3)),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m1","content":[{"type":"tool_use","id":"tu-idx","name":"Read","input":{"file_path":"memory/notes/index.md"}}]}}`, tsRecent(3)),
		fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"content":[{"type":"tool_result","tool_use_id":"tu-idx","content":"- notes/index-mentioned-only.md: foo\n- notes/stale-unused.md: bar"}]}}`, tsRecent(3)),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m2","content":[{"type":"tool_use","id":"tu-write","name":"Write","input":{"file_path":"memory/notes/write-only.md","content":"# Write Only"}}]}}`, tsRecent(3)),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m3","content":[{"type":"tool_use","id":"tu-old","name":"Read","input":{"file_path":"memory/notes/old-expired.md"}}]}}`, tsOld),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m4","content":[{"type":"tool_use","id":"tu-deploy","name":"Read","input":{"file_path":"memory/notes/deploy.md"}}]}}`, tsRecent(2)),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m5","content":[{"type":"text","text":"已按 memory/notes/deploy.md 核对完步骤。"}]}}`, tsRecent(2)),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m6","content":[{"type":"tool_use","id":"tu-cn","name":"Read","input":{"file_path":"memory/notes/\u9879\u76ee\u590d\u76d8.md"}}]}}`, tsRecent(1)),
	}
	if err := os.WriteFile(claudePath, []byte(strings.Join(claudeLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp.s.remember(&Ended{Kind: "claude", Cwd: sp.routerDir(), Name: routerName, Session: "sess-claude-recent", Ended: now.AddDate(0, 0, -1)})

	// 2) Dream session in the SAME Claude project dir reading stale-unused.md & index-mentioned-only.md:
	//    MUST be skipped automatically (even when discovered on disk without history entry!).
	dreamDiskPath := filepath.Join(claudeProjDir, "sess-dream-disk.jsonl")
	dreamLines := []string{
		fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"content":"Scheduled offline memory-maintenance session (not a live user-routing turn)."}}`, tsRecent(1)),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"md1","content":[{"type":"tool_use","id":"tu-dr","name":"Read","input":{"file_path":"memory/notes/stale-unused.md"}}]}}`, tsRecent(1)),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"md2","content":[{"type":"tool_use","id":"tu-dr2","name":"Read","input":{"file_path":"memory/notes/index-mentioned-only.md"}}]}}`, tsRecent(1)),
	}
	if err := os.WriteFile(dreamDiskPath, []byte(strings.Join(dreamLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3) Codex session reading notes/codex-ops.md via function_call.
	codexDay := now.AddDate(0, 0, -2)
	codexDir := filepath.Join(dir, ".codex", "sessions", codexDay.Format("2006"), codexDay.Format("01"), codexDay.Format("02"))
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	codexPath := filepath.Join(codexDir, "rollout-"+codexDay.Format("2006-01-02T15-04-05")+"-sess-codex-1.jsonl")
	codexLines := []string{
		fmt.Sprintf(`{"type":"response_item","timestamp":%q,"payload":{"type":"message","role":"user","content":[{"text":"check ops"}]}}`, tsRecent(2)),
		fmt.Sprintf(`{"type":"response_item","timestamp":%q,"payload":{"type":"function_call","name":"exec_command","call_id":"c1","arguments":"{\"cmd\":\"cat memory/notes/codex-ops.md\"}"}}`, tsRecent(2)),
	}
	if err := os.WriteFile(codexPath, []byte(strings.Join(codexLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp.s.remember(&Ended{Kind: "codex", Cwd: sp.routerDir(), Name: "worker-ops", Session: "sess-codex-1", Ended: now.AddDate(0, 0, -2)})

	// 4) Antigravity (agy) session reading notes/agy-guide.md via read_file.
	agyLogsDir := filepath.Join(dir, ".gemini", "antigravity-cli", "brain", "sess-agy-1", ".system_generated", "logs")
	if err := os.MkdirAll(agyLogsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	agyPath := filepath.Join(agyLogsDir, "transcript.jsonl")
	agyLines := []string{
		fmt.Sprintf(`{"type":"USER_INPUT","created_at":%q,"content":"<USER_REQUEST>read the guide</USER_REQUEST>"}`, tsRecent(4)),
		fmt.Sprintf(`{"type":"PLANNER_RESPONSE","created_at":%q,"content":"Checking guide.","tool_calls":[{"name":"read_file","args":{"Path":"memory/notes/agy-guide.md"}}]}`, tsRecent(4)),
	}
	if err := os.WriteFile(agyPath, []byte(strings.Join(agyLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp.s.remember(&Ended{Kind: "agy", Cwd: sp.routerDir(), Name: routerName, Session: "sess-agy-1", Ended: now.AddDate(0, 0, -4)})

	// 5) ACP bridge session with split assistant_chunk referencing notes/acp-runbook.md.
	acpDir := filepath.Join(sp.dir, "transcripts", "cursor")
	if err := os.MkdirAll(acpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	acpPath := filepath.Join(acpDir, "sess-acp-1.jsonl")
	acpLines := []string{
		fmt.Sprintf(`{"type":"user","ts":%d,"text":"runbook check"}`, now.AddDate(0, 0, -5).UnixMilli()),
		fmt.Sprintf(`{"type":"assistant_chunk","id":"a1","ts":%d,"text":"Follow memory/notes/acp-"}`, now.AddDate(0, 0, -5).UnixMilli()),
		fmt.Sprintf(`{"type":"assistant_chunk","id":"a1","ts":%d,"text":"runbook.md carefully."}`, now.AddDate(0, 0, -5).UnixMilli()),
	}
	if err := os.WriteFile(acpPath, []byte(strings.Join(acpLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp.s.remember(&Ended{Kind: "cursor", Cwd: sp.routerDir(), Name: routerName, Session: "sess-acp-1", Ended: now.AddDate(0, 0, -5)})

	// 6) Expired session (>30 days old in history.list, even though file mtime is fresh) reading notes/old-expired.md:
	//    MUST be excluded so old-expired.md remains cold!
	oldAcpPath := filepath.Join(acpDir, "sess-acp-old.jsonl")
	oldAcpLines := []string{
		`{"type":"user","text":"old session"}`,
		`{"type":"tool","id":"t-old","kind":"read","title":"Read","input":"memory/notes/old-expired.md"}`,
	}
	if err := os.WriteFile(oldAcpPath, []byte(strings.Join(oldAcpLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp.s.remember(&Ended{Kind: "cursor", Cwd: sp.routerDir(), Name: routerName, Session: "sess-acp-old", Ended: now.AddDate(0, 0, -35)})

	rep := sp.auditNoteReadRates(now)
	if rep.ScannedSessions != 4 {
		t.Fatalf("ScannedSessions = %d, want 4 (claude + codex + agy + acp; excluding dream & 35d-old session)", rep.ScannedSessions)
	}
	if rep.TotalNotes != 9 || rep.ReadNotes != 5 || len(rep.ColdNotes) != 4 {
		t.Fatalf("counts = total:%d read:%d cold:%d, want 9 / 5 / 4; stats=%+v", rep.TotalNotes, rep.ReadNotes, len(rep.ColdNotes), rep.Stats)
	}

	byName := map[string]noteReadStat{}
	for _, st := range rep.Stats {
		byName[st.Name] = st
	}
	if byName["deploy.md"].Reads != 2 || byName["deploy.md"].Sessions != 1 {
		t.Fatalf("deploy.md = %+v, want Reads=2 Sessions=1", byName["deploy.md"])
	}
	for _, hot := range []string{"codex-ops.md", "agy-guide.md", "acp-runbook.md", "项目复盘.md"} {
		if byName[hot].Reads != 1 || byName[hot].Sessions != 1 {
			t.Fatalf("%s = %+v, want Reads=1 Sessions=1", hot, byName[hot])
		}
	}

	var coldOrder []string
	for _, c := range rep.ColdNotes {
		coldOrder = append(coldOrder, c.Name)
	}
	wantColdOrder := []string{"stale-unused.md", "old-expired.md", "index-mentioned-only.md", "write-only.md"}
	if !slices.Equal(coldOrder, wantColdOrder) {
		t.Fatalf("ColdNotes order = %v, want %v (oldest mtime first)", coldOrder, wantColdOrder)
	}
}

func TestAuditNoteReadRatesDefensiveEmptyCorruptAndLargeJSONL(t *testing.T) {
	t.Run("empty, missing, and completely corrupt transcripts never emit false cold suggestions", func(t *testing.T) {
		resetNoteAuditHistoryForTest(t)
		sp, _ := newNoteAuditTestSuper(t)
		now := time.Now()
		writeNoteFixture(t, sp, "notes/active-a.md", "# A\n", now.AddDate(0, 0, -10))

		acpDir := filepath.Join(sp.dir, "transcripts", "cursor")
		if err := os.MkdirAll(acpDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(acpDir, "empty.jsonl"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(acpDir, "corrupt.jsonl"), []byte("not-json\n{broken\n\x00\xff\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		sp.s.remember(&Ended{Kind: "cursor", Cwd: sp.routerDir(), Name: routerName, Session: "missing-on-disk", Ended: now.Add(-time.Hour)})
		sp.s.remember(&Ended{Kind: "cursor", Cwd: sp.routerDir(), Name: routerName, Session: "empty", Ended: now.Add(-time.Hour)})
		sp.s.remember(&Ended{Kind: "cursor", Cwd: sp.routerDir(), Name: routerName, Session: "corrupt", Ended: now.Add(-time.Hour)})

		rep := sp.auditNoteReadRates(now)
		if rep.ScannedSessions != 0 {
			t.Fatalf("ScannedSessions = %d, want 0", rep.ScannedSessions)
		}
		if rep.SkippedSessions < 2 {
			t.Fatalf("SkippedSessions = %d, want >= 2 (empty + corrupt)", rep.SkippedSessions)
		}
		sec := rep.formatDreamSection()
		if !strings.Contains(sec, "Audited 0 non-dream session transcripts") || !strings.Contains(sec, "skipping cold-note archive suggestions") {
			t.Fatalf("unexpected fallback section when 0 sessions readable:\n%s", sec)
		}
		if strings.Contains(sec, "notes/active-a.md") {
			t.Fatalf("must not list active-a.md as cold when 0 transcripts were readable:\n%s", sec)
		}
	})

	t.Run("mixed corrupt lines, oversized base64 line, and missing trailing newline still count valid reads", func(t *testing.T) {
		resetNoteAuditHistoryForTest(t)
		origMaxLine := noteAuditMaxLineBytes
		noteAuditMaxLineBytes = 4 << 10 // 4 KiB cap for fast test
		t.Cleanup(func() { noteAuditMaxLineBytes = origMaxLine })

		sp, dir := newNoteAuditTestSuper(t)
		now := time.Now()
		writeNoteFixture(t, sp, "notes/after-blob.md", "# After Blob\n", now.AddDate(0, 0, -3))
		writeNoteFixture(t, sp, "notes/still-cold.md", "# Cold\n", now.AddDate(0, 0, -20))

		claudeProjDir := filepath.Join(dir, ".claude", "projects", claudeProjectSlug(sp.routerDir()))
		if err := os.MkdirAll(claudeProjDir, 0o700); err != nil {
			t.Fatal(err)
		}
		hugeLine := fmt.Sprintf(`{"type":"user","message":{"content":"%s"}}`, strings.Repeat("A", 16<<10))
		content := strings.Join([]string{
			"{corrupt json line",
			"",
			fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"content":"hello"}}`, now.Add(-time.Hour).Format(time.RFC3339)),
			hugeLine,
			// Final line intentionally omits trailing newline.
			fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m-ok","content":[{"type":"tool_use","id":"tu-1","name":"Read","input":{"file_path":"memory/notes/after-blob.md"}}]}}`, now.Add(-time.Hour).Format(time.RFC3339)),
		}, "\n")
		if err := os.WriteFile(filepath.Join(claudeProjDir, "sess-mixed.jsonl"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		rep := sp.auditNoteReadRates(now)
		if rep.ScannedSessions != 1 || rep.ReadNotes != 1 || len(rep.ColdNotes) != 1 {
			t.Fatalf("unexpected mixed-file report: scanned=%d read=%d cold=%d stats=%+v", rep.ScannedSessions, rep.ReadNotes, len(rep.ColdNotes), rep.Stats)
		}
		if rep.ColdNotes[0].Name != "still-cold.md" {
			t.Fatalf("cold note = %q, want still-cold.md", rep.ColdNotes[0].Name)
		}
	})

	t.Run("byte budget cap truncates cleanly without OOM or hang", func(t *testing.T) {
		resetNoteAuditHistoryForTest(t)
		origFileMax := noteAuditMaxFileBytes
		origTotalMax := noteAuditMaxTotalBytes
		noteAuditMaxFileBytes = 512
		noteAuditMaxTotalBytes = 512
		t.Cleanup(func() {
			noteAuditMaxFileBytes = origFileMax
			noteAuditMaxTotalBytes = origTotalMax
		})

		sp, dir := newNoteAuditTestSuper(t)
		now := time.Now()
		writeNoteFixture(t, sp, "notes/capped.md", "# Capped\n", now.AddDate(0, 0, -15))

		claudeProjDir := filepath.Join(dir, ".claude", "projects", claudeProjectSlug(sp.routerDir()))
		if err := os.MkdirAll(claudeProjDir, 0o700); err != nil {
			t.Fatal(err)
		}
		var lines []string
		lines = append(lines, fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"content":"start"}}`, now.Add(-time.Hour).Format(time.RFC3339)))
		for i := 0; i < 40; i++ {
			lines = append(lines, fmt.Sprintf(`{"type":"assistant","message":{"id":"p%d","content":[{"type":"text","text":"filler line %d padding padding padding"}]}}`, i, i))
		}
		if err := os.WriteFile(filepath.Join(claudeProjDir, "sess-big.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		rep := sp.auditNoteReadRates(now)
		if !rep.Truncated {
			t.Fatalf("expected Truncated=true when byte budget is exceeded")
		}
		if sec := rep.formatDreamSection(); !strings.Contains(sec, "(scan capped for latency/memory)") {
			t.Fatalf("expected capped marker in dream section:\n%s", sec)
		}
	})
}

func TestWriteDreamInputInjects30DayColdNotesSection(t *testing.T) {
	resetNoteAuditHistoryForTest(t)
	sp, dir := newNoteAuditTestSuper(t)
	now := time.Now()

	writeNoteFixture(t, sp, "notes/hot-deploy.md", "# Hot Deploy\nsteps\n", now.AddDate(0, 0, -2))
	writeNoteFixture(t, sp, "notes/cold-oldest.md", "# Oldest\n"+strings.Repeat("x", 1500), now.AddDate(0, 0, -26))
	writeNoteFixture(t, sp, "notes/cold-newer.md", "# Newer Cold\n"+strings.Repeat("y", 500), now.AddDate(0, 0, -12))

	claudeProjDir := filepath.Join(dir, ".claude", "projects", claudeProjectSlug(sp.routerDir()))
	if err := os.MkdirAll(claudeProjDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sessLines := []string{
		fmt.Sprintf(`{"type":"user","timestamp":%q,"message":{"content":"check deploy"}}`, now.Add(-2*time.Hour).Format(time.RFC3339)),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"memory/notes/hot-deploy.md"}}]}}`, now.Add(-2*time.Hour).Format(time.RFC3339)),
	}
	if err := os.WriteFile(filepath.Join(claudeProjDir, "sess-1.jsonl"), []byte(strings.Join(sessLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp.s.remember(&Ended{Kind: "claude", Cwd: sp.routerDir(), Name: routerName, Session: "sess-1", Ended: now.Add(-time.Hour)})

	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries, &Entry{ID: "e1", Role: "user", Thread: mainThread, Text: "检查发布", At: now.Add(-30 * time.Minute)})
	sp.mu.Unlock()

	if err := sp.writeDreamInput(); err != nil {
		t.Fatalf("writeDreamInput: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(sp.routerDir(), "dream", "input.md"))
	if err != nil {
		t.Fatalf("read dream/input.md: %v", err)
	}
	doc := string(raw)

	auditIdx := strings.Index(doc, "## 30-day note read audit (memory/notes/*.md)")
	sessionsIdx := strings.Index(doc, "## Collie's own sessions")
	if auditIdx < 0 || sessionsIdx < 0 || auditIdx >= sessionsIdx {
		t.Fatalf("expected 30-day note read audit section before sessions section (audit=%d, sessions=%d):\n%s", auditIdx, sessionsIdx, doc)
	}
	auditBlock := doc[auditIdx:sessionsIdx]
	for _, want := range []string{
		"Scanned 1 non-dream session(s) in the last 30 days across 3 active topic note(s): 1 read/referenced, 2 cold (0 reads).",
		"### Cold notes (0 reads in last 30 days — prioritize archiving/merging/retiring stale ones over size-only cuts)",
		"- notes/cold-oldest.md (",
		"- notes/cold-newer.md (",
		"updated " + now.AddDate(0, 0, -26).Format("2006-01-02"),
	} {
		if !strings.Contains(auditBlock, want) {
			t.Fatalf("dream/input.md audit block missing %q:\n%s", want, auditBlock)
		}
	}
	if strings.Contains(auditBlock, "notes/hot-deploy.md") || strings.Contains(auditBlock, "notes/index.md") {
		t.Fatalf("hot note or index.md must not appear in cold notes list:\n%s", auditBlock)
	}
	if strings.Index(auditBlock, "notes/cold-oldest.md") > strings.Index(auditBlock, "notes/cold-newer.md") {
		t.Fatalf("cold notes should list oldest-updated first:\n%s", auditBlock)
	}

	// When all notes are read (0 cold notes), concise summary omits Cold notes subsection.
	if err := os.Remove(filepath.Join(sp.memDir(), "notes", "cold-oldest.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(sp.memDir(), "notes", "cold-newer.md")); err != nil {
		t.Fatal(err)
	}
	if err := sp.writeDreamInput(); err != nil {
		t.Fatalf("writeDreamInput (all hot): %v", err)
	}
	rawHot, err := os.ReadFile(filepath.Join(sp.routerDir(), "dream", "input.md"))
	if err != nil {
		t.Fatal(err)
	}
	docHot := string(rawHot)
	if !strings.Contains(docHot, "all 1 read/referenced at least once, 0 cold notes.") || strings.Contains(docHot, "### Cold notes") {
		t.Fatalf("unexpected all-hot dream/input.md:\n%s", docHot)
	}
}

func TestDreamPromptSeparatesHumanPreferencesAndCodeGuardrailTODOs(t *testing.T) {
	t.Parallel()

	for _, askPerms := range []bool{false, true} {
		prompt := renderDreamPrompt("2026-12-07-0400", "collie", 10, "", askPerms)
		if strings.Contains(prompt, "{{") || strings.Contains(prompt, "}}") {
			t.Fatalf("unreplaced placeholder in dreamPrompt (askPerms=%v):\n%s", askPerms, prompt)
		}
		for _, want := range []string{
			"the 30-day note read audit (listing unread cold notes)",
			"route them to two distinct places",
			"Human preferences & style:",
			`Write only durable human preferences, tone, or workflow conventions into ` + "`instructions.md`",
			"Recurring mechanical or tool-call mistakes by Collie",
			`do NOT stack another "(inferred)" text patch into ` + "`instructions.md`",
			"`## Code Guardrail TODOs`",
			"dreams/2026-12-07-0400.md",
			"suggested code/CLI/validation guardrail",
			"30-day read-rate audit",
			"30-day cold-note list in `dream/input.md`",
			"0 reads over 30 days",
			"rather than trimming active notes by file size alone",
			"omit the section when none were observed",
		} {
			if !strings.Contains(prompt, want) {
				t.Errorf("renderDreamPrompt(askPerms=%v) missing %q", askPerms, want)
			}
		}
	}

	// Verify dreamSummary, dreamLineAny, and appendDreamVolumeStats stay compatible with a
	// dream journal that includes a trailing "## Code Guardrail TODOs" section.
	journalPath := filepath.Join(t.TempDir(), "2026-12-07-0400.md")
	journalBody := strings.Join([]string{
		"Archived 2 cold notes unread for 30 days and logged 1 code guardrail TODO.",
		"Skill candidates: release-audit",
		"",
		"- Archived `notes/old-vendor.md` and `notes/legacy-setup.md` to `notes/archive/`.",
		"",
		"## Code Guardrail TODOs",
		"- Repeated invalid `--flag` usage on worker spawn: validate CLI flags strictly before dispatch.",
	}, "\n")
	if err := os.WriteFile(journalPath, []byte(journalBody), 0o600); err != nil {
		t.Fatal(err)
	}
	appendDreamVolumeStats(journalPath, "- Memory volume: up-front 4.2 KB / 10.0 KB; messages 1.0 KB; open tasks 0.")

	if got := dreamSummary(journalPath); got != "Archived 2 cold notes unread for 30 days and logged 1 code guardrail TODO." {
		t.Fatalf("dreamSummary = %q", got)
	}
	if got := dreamLineAny(journalPath, dreamSkillsPrefix, dreamSkillsPrefixEN); got != "release-audit" {
		t.Fatalf("dreamLineAny(skills) = %q", got)
	}
	b, err := os.ReadFile(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "## Code Guardrail TODOs") || !strings.Contains(string(b), "- Memory volume:") {
		t.Fatalf("journal missing expected sections after appendDreamVolumeStats:\n%s", string(b))
	}
}
