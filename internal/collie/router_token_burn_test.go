package collie

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lihuanyu0w0/collie/web"
)

func TestWriteRouterFilesSingleEngineMirrorAndStaleCleanup(t *testing.T) {
	// Intentionally non-parallel because subtest overrides package-level symlinkRouterMirrorFn.
	cases := []struct {
		kind       string
		wantMirror string
	}{
		{"claude", "CLAUDE.md"},
		{"", "CLAUDE.md"},
		{"antigravity", "GEMINI.md"},
		{"agy", "GEMINI.md"},
		{"codex", "AGENTS.md"},
		{"cursor", "AGENTS.md"},
		{"cursor-agent", "AGENTS.md"},
		{"doubao", "AGENTS.md"},
		{"pi", "AGENTS.md"},
		{"omp", "AGENTS.md"},
		{"oh-my-pi", "AGENTS.md"},
		{"custom-acp", "AGENTS.md"},
	}
	for _, tc := range cases {
		if got := routerInstructionFile(tc.kind); got != tc.wantMirror {
			t.Errorf("routerInstructionFile(%q) = %q, want %q", tc.kind, got, tc.wantMirror)
		}
	}

	sp, _, call := newPendingTestEnv(t)
	sp.bin = "collie"
	dir := sp.routerDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Seed legacy regular duplicate files and a wrong/absolute symlink to verify upgrade migration.
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("legacy-CLAUDE.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "ROUTER.md"), filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("wrong-target.md", filepath.Join(dir, "GEMINI.md")); err != nil {
		t.Fatal(err)
	}

	assertMasterAndRelativeSymlinks := func(label string) []byte {
		t.Helper()
		masterPath := filepath.Join(dir, "ROUTER.md")
		mfi, err := os.Lstat(masterPath)
		if err != nil {
			t.Fatalf("%s: Lstat ROUTER.md: %v", label, err)
		}
		if !mfi.Mode().IsRegular() || mfi.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("%s: ROUTER.md must be a regular file, got mode %v", label, mfi.Mode())
		}
		rb, err := os.ReadFile(masterPath)
		if err != nil {
			t.Fatalf("%s: read ROUTER.md: %v", label, err)
		}
		for _, mirror := range routerInstructionMirrors {
			p := filepath.Join(dir, mirror)
			fi, err := os.Lstat(p)
			if err != nil {
				t.Fatalf("%s: Lstat %s: %v", label, mirror, err)
			}
			if fi.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("%s: %s must be a symlink, got mode %v", label, mirror, fi.Mode())
			}
			target, err := os.Readlink(p)
			if err != nil || target != "ROUTER.md" {
				t.Fatalf("%s: %s readlink = (%q, %v), want exact relative \"ROUTER.md\"", label, mirror, target, err)
			}
			mb, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("%s: read through %s: %v", label, mirror, err)
			}
			if !bytes.Equal(rb, mb) {
				t.Fatalf("%s: %s content diverged from ROUTER.md", label, mirror)
			}
		}
		return rb
	}

	var symlinkCalls int
	origSymlink := symlinkRouterMirrorFn
	t.Cleanup(func() { symlinkRouterMirrorFn = origSymlink })
	symlinkRouterMirrorFn = func(oldname, newname string) error {
		symlinkCalls++
		return os.Symlink(oldname, newname)
	}

	// 1) First run migrates legacy regular file + wrong/absolute symlinks into 3 relative symlinks -> "ROUTER.md".
	sp.st.Settings.RouterKind = "antigravity"
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles(antigravity): %v", err)
	}
	assertMasterAndRelativeSymlinks("initial-migration")
	if symlinkCalls != 3 {
		t.Fatalf("expected 3 symlink creations on migration, got %d", symlinkCalls)
	}

	// 2) Subsequent runs across engine switches are idempotent: 0 new os.Symlink calls, while content updates propagate through ROUTER.md.
	sp.st.Settings.RouterKind = "claude"
	sp.st.Settings.ReplyChars = 260
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles(claude): %v", err)
	}
	rbUpdated := assertMasterAndRelativeSymlinks("idempotent-update")
	if symlinkCalls != 3 {
		t.Fatalf("idempotent writeRouterFiles must skip recreating valid symlinks, got %d total calls", symlinkCalls)
	}
	if !strings.Contains(string(rbUpdated), "≤260") {
		t.Fatalf("updated ROUTER.md did not reflect ReplyChars=260")
	}

	// 3) Memory budget, memory API, search, and zip export/import are unaffected by router symlinks (no double counting or loops).
	upBefore := sp.upFrontSize()
	if upBefore >= int64(len(rbUpdated)) {
		t.Fatalf("upFrontSize() = %d must never count ~12 KB ROUTER.md or its symlinks", upBefore)
	}
	if mRec := call("GET", "/api/super/memory", nil); mRec.Code != 200 {
		t.Fatalf("GET /api/super/memory = %d: %s", mRec.Code, mRec.Body.String())
	}
	var zipBuf bytes.Buffer
	if _, err := exportMemoryZip(sp.memDir(), &zipBuf); err != nil {
		t.Fatalf("exportMemoryZip failed with router symlinks present: %v", err)
	}

	// 4) Fallback: when os.Symlink fails (e.g. restricted filesystem), writeRouterFiles smoothly writes plain copies.
	for _, m := range routerInstructionMirrors {
		_ = os.Remove(filepath.Join(dir, m))
	}
	symlinkRouterMirrorFn = func(_, _ string) error {
		return os.ErrPermission
	}
	sp.st.Settings.ReplyChars = 180
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles(fallback copy): %v", err)
	}
	rbFallback, err := os.ReadFile(filepath.Join(dir, "ROUTER.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, mirror := range routerInstructionMirrors {
		p := filepath.Join(dir, mirror)
		fi, err := os.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("fallback %s expected regular file copy, got fi=%v err=%v", mirror, fi, err)
		}
		mb, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(rbFallback, mb) {
			t.Fatalf("fallback %s content mismatch", mirror)
		}
	}

	// Restoring symlink support upgrades plain fallback copies back into relative symlinks cleanly.
	symlinkRouterMirrorFn = origSymlink
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles(re-upgrade symlinks): %v", err)
	}
	assertMasterAndRelativeSymlinks("re-upgraded-symlinks")
}

func TestRouterRotationAbsoluteTokenCapAndIdleColdCache(t *testing.T) {
	t.Parallel()

	t.Run("shouldRotateForSize enforces min(RotatePct, 150K tokens)", func(t *testing.T) {
		t.Parallel()
		// 1M window: 105K and 149K (14%) stay; 150K (15%) rotates via absolute cap instead of waiting for 600K.
		if ok, _ := shouldRotateForSize(ctxUsage{Used: 105000, Window: 1000000}, 60); ok {
			t.Fatal("105K/1M should not rotate yet under 150K cap")
		}
		if ok, _ := shouldRotateForSize(ctxUsage{Used: 149000, Window: 1000000}, 60); ok {
			t.Fatal("149K/1M should not rotate yet")
		}
		if ok, why := shouldRotateForSize(ctxUsage{Used: 150000, Window: 1000000}, 60); !ok || why != "tokens" {
			t.Fatalf("150K/1M = (%v, %q), want (true, tokens)", ok, why)
		}
		// 512K window: 150K (29%) rotates via absolute cap.
		if ok, why := shouldRotateForSize(ctxUsage{Used: 150000, Window: 512000}, 60); !ok || why != "tokens" {
			t.Fatalf("150K/512K = (%v, %q), want (true, tokens)", ok, why)
		}
		// 200K window: 120K (60%) rotates via pct before reaching 150K.
		if ok, why := shouldRotateForSize(ctxUsage{Used: 120000, Window: 200000}, 60); !ok || why != "pct" {
			t.Fatalf("120K/200K = (%v, %q), want (true, pct)", ok, why)
		}
		// 128K window: 77K (60%) rotates via pct before reaching 150K.
		if ok, why := shouldRotateForSize(ctxUsage{Used: 77000, Window: 128000}, 60); !ok || why != "pct" {
			t.Fatalf("77K/128K = (%v, %q), want (true, pct)", ok, why)
		}
		// Disabled rotation (rotatePct == 0) never rotates.
		if ok, _ := shouldRotateForSize(ctxUsage{Used: 250000, Window: 1000000}, 0); ok {
			t.Fatal("disabled rotation must not rotate")
		}
	})

	t.Run("checkHandoverAt triggers on 150K cap for 1M context window", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "cursor", status: "idle", cwd: "/tmp", screen: "❯ "},
		})
		sp.nowFn = func() time.Time { return now }
		sp.routerLaunching = false
		sp.routerLaunchAt = now.Add(-10 * time.Minute)
		sp.st.Settings.RouterKind = "cursor"
		sp.st.Settings.RotatePct = 60

		// Write Cursor/ACP bridge transcript showing 155K / 1M (only 15%, but >= 150K cap).
		sid := "cur-cap-1m"
		curDir := filepath.Join(sp.dir, "transcripts", "cursor")
		if err := os.MkdirAll(curDir, 0o700); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(curDir, sid+".jsonl")
		if err := os.WriteFile(logPath, []byte(`{"type":"usage","used":155000,"window":1000000}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := writeACPPaneMeta(curDir, acpPaneMeta{
			PaneID: "w0:p0", SessionID: sid, Path: logPath, Cwd: sp.routerDir(),
		}); err != nil {
			t.Fatal(err)
		}

		sp.checkHandoverAt(context.Background(), map[string]liveAgent{
			routerName: {Name: routerName, Pane: "w0:p0", Kind: "cursor", Status: "idle", Session: sid},
		}, false, now)

		sp.mu.Lock()
		h := sp.handover
		entries := append([]*Entry(nil), sp.st.Entries...)
		sp.mu.Unlock()
		if h == nil {
			t.Fatal("expected checkHandoverAt to start handover at 155K/1M via absolute token cap")
		}
		if mock.promptCount() != 1 {
			t.Fatalf("expected 1 handover prompt, got %d", mock.promptCount())
		}
		_, promptText := mock.lastPrompt()
		if !strings.Contains(promptText, "155K tokens") {
			t.Fatalf("handover prompt missing token count hint: %s", promptText)
		}
		if len(entries) == 0 || !strings.Contains(entries[len(entries)-1].Text, "155K tokens") {
			t.Fatalf("expected token-cap handover event in timeline, got %+v", entries)
		}
	})

	t.Run("default cursor router rotates lightly at 30m/85K and passes unflushed transcript pointer to fresh session", func(t *testing.T) {
		t.Parallel()
		now := time.Date(2026, 12, 3, 14, 0, 0, 0, time.UTC)
		var clockMu sync.Mutex
		curNow := now
		getNow := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return curNow
		}
		setNow := func(ts time.Time) {
			clockMu.Lock()
			curNow = ts
			clockMu.Unlock()
		}

		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "cursor", status: "idle", cwd: "/tmp", screen: "❯ "},
		})
		sp.nowFn = getNow
		sp.routerLaunching = false
		sp.routerLaunchAt = now.Add(-45 * time.Minute)
		sp.st.Settings.RouterKind = "cursor"
		sp.st.Settings.RotatePct = 60

		sid := "cur-cold-85k"
		curDir := filepath.Join(sp.dir, "transcripts", "cursor")
		if err := os.MkdirAll(curDir, 0o700); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(curDir, sid+".jsonl")
		writeUsage := func(used int) {
			t.Helper()
			line := `{"type":"usage","used":` + jsonNumber(used) + `,"window":1000000}` + "\n"
			if err := os.WriteFile(logPath, []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			// Touch mtime so usageCache refreshes deterministically.
			ts := getNow().Add(time.Second)
			_ = os.Chtimes(logPath, ts, ts)
		}
		if err := writeACPPaneMeta(curDir, acpPaneMeta{
			PaneID: "w0:p0", SessionID: sid, Path: logPath, Cwd: sp.routerDir(),
		}); err != nil {
			t.Fatal(err)
		}
		writeUsage(85000)

		// Tick 1 at t=0 (idle, no triggers): records routerIdleSince without rotating eagerly.
		sp.tick(context.Background())
		if mock.promptCount() != 0 {
			t.Fatalf("idle router with 85K must not prompt eagerly, got %d", mock.promptCount())
		}

		// At t=29m50s (under 30m default short-TTL floor): must NOT rotate.
		setNow(now.Add(29*time.Minute + 50*time.Second))
		sp.tick(context.Background())
		sp.mu.Lock()
		idleSince := sp.routerIdleSince
		sp.mu.Unlock()
		if !idleSince.Equal(now) {
			t.Fatalf("routerIdleSince = %v, want %v", idleSince, now)
		}

		// At t=30m10s with 85K and NO triggers: still dormant, 0 prompts.
		setNow(now.Add(30*time.Minute + 10*time.Second))
		sp.tick(context.Background())
		if mock.promptCount() != 0 {
			t.Fatalf("dormant cold-cache router with no events must stay quiet, got %d prompts", mock.promptCount())
		}

		// Now a human message arrives -> pre-wake lightweight rotation fires BEFORE delivering!
		trig := sp.Ingest("chat", mainThread, "you", "继续昨晚那个基准脚本", "", "", "e1")
		sp.tick(context.Background())

		// Wait briefly for RestartRouter's async ensureRouter goroutine to settle.
		waitUntil(t, 2*time.Second, "lightweight rotation launch settled", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return !sp.routerLaunching
		})

		// Zero cold-cache flush prompt and zero delivery to old pane!
		if mock.promptCount() != 0 {
			t.Fatalf("lightweight idle-cache rotation must send 0 prompts to old cold session, got %d", mock.promptCount())
		}
		sp.mu.Lock()
		trigStatus := trig.Status
		entries := append([]*Entry(nil), sp.st.Entries...)
		prevPtr := sp.routerPrevUnflushed
		sp.mu.Unlock()
		if trigStatus != "queued" {
			t.Fatalf("incoming trigger status = %q, want queued for fresh router session", trigStatus)
		}
		if prevPtr == nil || prevPtr.Session != sid || prevPtr.Transcript != logPath || prevPtr.HistoryRef == "" {
			t.Fatalf("routerPrevUnflushed = %+v, want session=%q transcript=%q and non-empty history ref", prevPtr, sid, logPath)
		}
		for _, e := range entries {
			if e.Role == "event" && e.Thread == mainThread && e.Tone == "info" {
				t.Fatalf("routine idle cold-cache rotation must stay silent in chat:main, got info entry: %+v", e)
			}
		}

		// Verify archived Ended entry carries Unflushed=true and Reason="idle_cold_cache".
		history.Lock()
		var archived *Ended
		for _, h := range history.list {
			if h.Session == sid && h.Name == routerName {
				cp := *h
				archived = &cp
				break
			}
		}
		history.Unlock()
		if archived == nil || !archived.Unflushed || archived.Reason != "idle_cold_cache" {
			t.Fatalf("archived Ended entry = %+v, want Unflushed=true Reason=idle_cold_cache", archived)
		}

		// Next tick delivers the queued message to the fresh router session:
		// its sessionStart preamble MUST include the one-shot transcript pointer,
		// and clear routerPrevUnflushed immediately after delivery.
		sp.mu.Lock()
		sp.routerFresh = true
		sp.routerLaunchAt = getNow()
		sp.mu.Unlock()
		sp.tick(context.Background())
		if mock.promptCount() != 1 {
			t.Fatalf("fresh router should receive queued trigger on next tick, prompts=%d", mock.promptCount())
		}
		_, firstPrompt := mock.lastPrompt()
		for _, want := range []string{
			"without a memory flush",
			prevPtr.HistoryRef,
			"session " + sid,
			"transcript: " + logPath,
			"继续昨晚那个基准脚本",
		} {
			if !strings.Contains(firstPrompt, want) {
				t.Fatalf("fresh session prompt missing %q:\n%s", want, firstPrompt)
			}
		}
		sp.mu.Lock()
		afterPtr := sp.routerPrevUnflushed
		sp.mu.Unlock()
		if afterPtr != nil {
			t.Fatalf("routerPrevUnflushed must be cleared after fresh session delivery, got %+v", afterPtr)
		}
		if nextStart := sp.sessionStart(); strings.Contains(nextStart, "without a memory flush") {
			t.Fatalf("subsequent sessionStart must not leak cleared unflushed pointer:\n%s", nextStart)
		}
	})
}

func TestRouterIdleColdCacheRotationByEngine(t *testing.T) {
	// Subtests use t.Setenv for CLAUDE_CONFIG_DIR / CODEX_HOME / Claude cache env isolation, so run sequentially.
	clearClaudeCacheEnv := func(t *testing.T) {
		t.Helper()
		for _, k := range []string{
			"ENABLE_PROMPT_CACHING_1H",
			"DISABLE_PROMPT_CACHING_1H",
			"ENABLE_PROMPT_CACHING_5M",
			"DISABLE_PROMPT_CACHING",
			"CLAUDE_CODE_PROMPT_CACHE_TTL",
			"ANTHROPIC_PROMPT_CACHE_TTL",
		} {
			t.Setenv(k, "")
		}
	}
	hasChatMainInfoEvent := func(entries []*Entry) bool {
		for _, e := range entries {
			if e != nil && e.Role == "event" && e.Thread == mainThread && e.Tone == "info" {
				return true
			}
		}
		return false
	}
	cleanupTestHistory := func(t *testing.T, prefix string) {
		t.Helper()
		t.Cleanup(func() {
			history.Lock()
			kept := history.list[:0]
			for _, e := range history.list {
				if e != nil && strings.HasPrefix(e.Cwd, prefix) {
					continue
				}
				kept = append(kept, e)
			}
			history.list = kept
			history.Unlock()
		})
	}

	t.Run("policy matrix covers claude 1h/env/short, antigravity 60m, codex, default 30m/80K, and adaptive baselines", func(t *testing.T) {
		clearClaudeCacheEnv(t)
		emptyCfg := claudeSettings{}
		env1hCfg := claudeSettings{Env: map[string]string{"ENABLE_PROMPT_CACHING_1H": "1"}}
		envTTLCfg := claudeSettings{Env: map[string]string{"CLAUDE_CODE_PROMPT_CACHE_TTL": "1h"}}
		env45mTTLCfg := claudeSettings{Env: map[string]string{"CLAUDE_CODE_PROMPT_CACHE_TTL": "45m"}}
		env10mTTLCfg := claudeSettings{Env: map[string]string{"CLAUDE_CODE_PROMPT_CACHE_TTL": "10m"}}
		envDisable1hCfg := claudeSettings{Env: map[string]string{"ENABLE_PROMPT_CACHING_1H": "1", "DISABLE_PROMPT_CACHING_1H": "1"}}
		env5mCfg := claudeSettings{Env: map[string]string{"ENABLE_PROMPT_CACHING_5M": "true"}}

		policyCases := []struct {
			name    string
			kind    string
			u       ctxUsage
			cfg     claudeSettings
			wantTTL time.Duration
			wantMin int
		}{
			{"antigravity long cache", "antigravity", ctxUsage{}, emptyCfg, 60 * time.Minute, 100000},
			{"agy canonical long cache", "agy", ctxUsage{}, emptyCfg, 60 * time.Minute, 100000},
			{"claude transcript 1h", "claude", ctxUsage{CacheTTL: time.Hour}, emptyCfg, 60 * time.Minute, 100000},
			{"claude transcript 5m clamped to 30m floor", "claude", ctxUsage{CacheTTL: 5 * time.Minute}, env1hCfg, 30 * time.Minute, 80000},
			{"claude env ENABLE_PROMPT_CACHING_1H", "claude", ctxUsage{}, env1hCfg, 60 * time.Minute, 100000},
			{"claude env CLAUDE_CODE_PROMPT_CACHE_TTL=1h", "claude", ctxUsage{}, envTTLCfg, 60 * time.Minute, 100000},
			{"claude env CLAUDE_CODE_PROMPT_CACHE_TTL=45m", "claude", ctxUsage{}, env45mTTLCfg, 45 * time.Minute, 80000},
			{"claude env CLAUDE_CODE_PROMPT_CACHE_TTL=10m clamped to 30m", "claude", ctxUsage{}, env10mTTLCfg, 30 * time.Minute, 80000},
			{"claude env DISABLE_PROMPT_CACHING_1H", "claude", ctxUsage{}, envDisable1hCfg, 30 * time.Minute, 80000},
			{"claude env ENABLE_PROMPT_CACHING_5M", "claude", ctxUsage{}, env5mCfg, 30 * time.Minute, 80000},
			{"claude fallback 30m/80K", "claude", ctxUsage{}, emptyCfg, 30 * time.Minute, 80000},
			{"codex uses relaxed 30m/80K", "codex", ctxUsage{}, emptyCfg, 30 * time.Minute, 80000},
			{"cursor uses relaxed 30m/80K", "cursor", ctxUsage{}, emptyCfg, 30 * time.Minute, 80000},
			{"cursor-agent uses relaxed 30m/80K", "cursor-agent", ctxUsage{}, emptyCfg, 30 * time.Minute, 80000},
			{"custom-acp uses relaxed 30m/80K", "custom-acp", ctxUsage{}, emptyCfg, 30 * time.Minute, 80000},
			{"empty kind uses relaxed 30m/80K", "", ctxUsage{}, emptyCfg, 30 * time.Minute, 80000},
		}
		for _, tc := range policyCases {
			got := idleColdCachePolicyForSession(tc.kind, tc.u, tc.cfg, 0)
			if got.ttl != tc.wantTTL || got.minTokens != tc.wantMin {
				t.Errorf("%s: idleColdCachePolicyForSession(%q) = {ttl:%v min:%d}, want {ttl:%v min:%d}",
					tc.name, tc.kind, got.ttl, got.minTokens, tc.wantTTL, tc.wantMin)
			}
		}

		// Plugin manifest declared cache_ttl enforces >=30m/80K short floor and 60m/100K long floor.
		declaredPolicyCases := []struct {
			name        string
			kind        string
			u           ctxUsage
			cfg         claudeSettings
			declaredTTL time.Duration
			wantTTL     time.Duration
			wantMin     int
		}{
			{"declared 10m clamped to 30m/80K for non-claude", "custom-acp", ctxUsage{}, emptyCfg, 10 * time.Minute, 30 * time.Minute, 80000},
			{"declared 45m keeps 45m/80K", "custom-acp", ctxUsage{}, emptyCfg, 45 * time.Minute, 45 * time.Minute, 80000},
			{"declared 1h uses 60m/100K", "custom-acp", ctxUsage{}, emptyCfg, time.Hour, time.Hour, 100000},
			{"declared 10m overrides claude transcript 5m with 30m/80K floor", "claude", ctxUsage{CacheTTL: 5 * time.Minute}, emptyCfg, 10 * time.Minute, 30 * time.Minute, 80000},
			{"declared 45m overrides claude env 1h with 45m/80K floor", "claude", ctxUsage{}, env1hCfg, 45 * time.Minute, 45 * time.Minute, 80000},
		}
		for _, tc := range declaredPolicyCases {
			got := idleColdCachePolicyForSession(tc.kind, tc.u, tc.cfg, tc.declaredTTL)
			if got.ttl != tc.wantTTL || got.minTokens != tc.wantMin {
				t.Errorf("%s: idleColdCachePolicyForSession(%q, declared=%v) = {ttl:%v min:%d}, want {ttl:%v min:%d}",
					tc.name, tc.kind, tc.declaredTTL, got.ttl, got.minTokens, tc.wantTTL, tc.wantMin)
			}
		}

		// Adaptive baseline formula: effectiveMin = max(floorMin, baseline+30K, baseline*3/2).
		for _, bc := range []struct {
			name     string
			floor    int
			baseline int
			want     int
		}{
			{"adopted codex (baseline=0)", 80000, 0, 80000},
			{"adopted claude short-TTL (baseline=0)", 80000, 0, 80000},
			{"codex 15K baseline -> 80K", 80000, 15000, 80000},
			{"short-TTL 25K baseline -> 80K", 80000, 25000, 80000},
			{"claude 50K baseline -> 80K", 80000, 50000, 80000},
			{"heavy-MCP claude 80K baseline -> 120K", 80000, 80000, 120000},
			{"heavy-MCP codex 80K baseline -> 120K", 80000, 80000, 120000},
			{"long-cache 25K baseline -> 100K", 100000, 25000, 100000},
			{"long-cache 80K baseline -> 120K", 100000, 80000, 120000},
		} {
			if got := effectiveIdleColdCacheMinTokens(bc.floor, bc.baseline); got != bc.want {
				t.Errorf("%s: effectiveIdleColdCacheMinTokens(%d, %d) = %d, want %d", bc.name, bc.floor, bc.baseline, got, bc.want)
			}
		}

		rotateCases := []struct {
			name      string
			kind      string
			u         ctxUsage
			cfg       claudeSettings
			rotatePct int
			idleDur   time.Duration
			want      bool
		}{
			// Claude 1h (subscription transcript) -> 60m / 100K
			{"claude 1h at 5m10s/55K stays warm", "claude", ctxUsage{Used: 55000, Window: 1000000, CacheTTL: time.Hour}, emptyCfg, 60, 5*time.Minute + 10*time.Second, false},
			{"claude 1h at 45m/110K stays warm", "claude", ctxUsage{Used: 110000, Window: 1000000, CacheTTL: time.Hour}, emptyCfg, 60, 45 * time.Minute, false},
			{"claude 1h at 60m/99999 stays warm", "claude", ctxUsage{Used: 99999, Window: 1000000, CacheTTL: time.Hour}, emptyCfg, 60, 60 * time.Minute, false},
			{"claude 1h at 60m/100K rotates", "claude", ctxUsage{Used: 100000, Window: 1000000, CacheTTL: time.Hour}, emptyCfg, 60, 60 * time.Minute, true},
			{"claude 1h disabled never rotates", "claude", ctxUsage{Used: 120000, Window: 1000000, CacheTTL: time.Hour}, emptyCfg, 0, 75 * time.Minute, false},

			// Claude short-TTL fallback -> 30m / 80K floor
			{"claude short at 15m/90K stays warm", "claude", ctxUsage{Used: 90000, Window: 200000}, emptyCfg, 60, 15 * time.Minute, false},
			{"claude short below 30m stays warm", "claude", ctxUsage{Used: 90000, Window: 200000}, emptyCfg, 60, 29*time.Minute + 59*time.Second, false},
			{"claude short at 60K stays warm", "claude", ctxUsage{Used: 60000, Window: 200000}, emptyCfg, 60, 30 * time.Minute, false},
			{"claude short below 80K stays warm", "claude", ctxUsage{Used: 79999, Window: 200000}, emptyCfg, 60, 30 * time.Minute, false},
			{"claude short at 30m/80K rotates", "claude", ctxUsage{Used: 80000, Window: 200000}, emptyCfg, 60, 30 * time.Minute, true},

			// Antigravity -> 60m / 100K
			{"antigravity at 15m/80K stays warm", "antigravity", ctxUsage{Used: 80000, Window: 1000000}, emptyCfg, 60, 15 * time.Minute, false},
			{"agy at 59m59s/120K stays warm", "agy", ctxUsage{Used: 120000, Window: 1000000}, emptyCfg, 60, 59*time.Minute + 59*time.Second, false},
			{"agy at 60m/99999 stays warm", "agy", ctxUsage{Used: 99999, Window: 1000000}, emptyCfg, 60, 60 * time.Minute, false},
			{"agy at 60m/100K rotates", "agy", ctxUsage{Used: 100000, Window: 1000000}, emptyCfg, 60, 60 * time.Minute, true},

			// Codex -> relaxed 30m / 80K policy (no 5m/48K mid-conversation amnesia)
			{"codex at 10m/60K stays warm", "codex", ctxUsage{Used: 60000, Window: 400000}, emptyCfg, 60, 10 * time.Minute, false},
			{"codex below 30m stays warm", "codex", ctxUsage{Used: 90000, Window: 400000}, emptyCfg, 60, 29*time.Minute + 59*time.Second, false},
			{"codex at 30m/79999 stays warm", "codex", ctxUsage{Used: 79999, Window: 400000}, emptyCfg, 60, 30 * time.Minute, false},
			{"codex at 30m/80K rotates", "codex", ctxUsage{Used: 80000, Window: 400000}, emptyCfg, 60, 30 * time.Minute, true},
			{"codex disabled never rotates", "codex", ctxUsage{Used: 120000, Window: 400000}, emptyCfg, 0, 45 * time.Minute, false},
		}
		for _, tc := range rotateCases {
			got := shouldRotateIdleColdCache(tc.kind, tc.u, tc.rotatePct, tc.idleDur, tc.cfg, 0)
			if got != tc.want {
				t.Errorf("%s: shouldRotateIdleColdCache = %v, want %v", tc.name, got, tc.want)
			}
		}

		declaredRotateCases := []struct {
			name        string
			kind        string
			u           ctxUsage
			cfg         claudeSettings
			declaredTTL time.Duration
			baseline    int
			rotatePct   int
			idleDur     time.Duration
			want        bool
		}{
			{"declared 10m clamped to 30m at 15m/90K stays warm", "custom-acp", ctxUsage{Used: 90000, Window: 200000}, emptyCfg, 10 * time.Minute, 0, 60, 15 * time.Minute, false},
			{"declared 10m at 30m/79999 stays warm", "custom-acp", ctxUsage{Used: 79999, Window: 200000}, emptyCfg, 10 * time.Minute, 0, 60, 30 * time.Minute, false},
			{"declared 10m at 30m/80K rotates", "custom-acp", ctxUsage{Used: 80000, Window: 200000}, emptyCfg, 10 * time.Minute, 0, 60, 30 * time.Minute, true},
			{"declared 45m at 35m/90K stays warm", "custom-acp", ctxUsage{Used: 90000, Window: 200000}, emptyCfg, 45 * time.Minute, 25000, 60, 35 * time.Minute, false},
			{"declared 45m at 45m/80K rotates", "custom-acp", ctxUsage{Used: 80000, Window: 200000}, emptyCfg, 45 * time.Minute, 25000, 60, 45 * time.Minute, true},
			{"declared 1h at 59m/120K stays warm", "custom-acp", ctxUsage{Used: 120000, Window: 500000}, emptyCfg, time.Hour, 0, 60, 59 * time.Minute, false},
			{"declared 1h at 60m/99999 stays warm", "custom-acp", ctxUsage{Used: 99999, Window: 500000}, emptyCfg, time.Hour, 0, 60, 60 * time.Minute, false},
			{"declared 1h at 60m/100K rotates", "custom-acp", ctxUsage{Used: 100000, Window: 500000}, emptyCfg, time.Hour, 0, 60, 60 * time.Minute, true},
			{"declared 10m overrides transcript 5m at 20m", "claude", ctxUsage{Used: 90000, Window: 200000, CacheTTL: 5 * time.Minute}, emptyCfg, 10 * time.Minute, 0, 60, 20 * time.Minute, false},
			{"declared 10m claude stays warm at 60K/35m", "claude", ctxUsage{Used: 60000, Window: 200000}, env1hCfg, 10 * time.Minute, 50000, 60, 35 * time.Minute, false},
			{"declared 10m overrides env 1h at 30m/80K", "claude", ctxUsage{Used: 80000, Window: 200000}, env1hCfg, 10 * time.Minute, 50000, 60, 30 * time.Minute, true},
			{"declared 10m heavy-MCP claude 80K baseline stays warm at 110K/35m", "claude", ctxUsage{Used: 110000, Window: 200000}, emptyCfg, 10 * time.Minute, 80000, 60, 35 * time.Minute, false},
			{"declared 10m heavy-MCP claude 80K baseline rotates at 120K/30m", "claude", ctxUsage{Used: 120000, Window: 200000}, emptyCfg, 10 * time.Minute, 80000, 60, 30 * time.Minute, true},
		}
		for _, tc := range declaredRotateCases {
			got := shouldRotateIdleColdCacheWithBaseline(tc.kind, tc.u, tc.rotatePct, tc.idleDur, tc.cfg, tc.declaredTTL, tc.baseline)
			if got != tc.want {
				t.Errorf("%s: shouldRotateIdleColdCacheWithBaseline(declared=%v, base=%d) = %v, want %v", tc.name, tc.declaredTTL, tc.baseline, got, tc.want)
			}
		}

		// Plugin manifest validation rejects invalid or non-positive cache_ttl, and Server.routerDeclaredCacheTTL resolves valid declarations.
		for _, badTTL := range []string{"not-a-duration", "0s", "-5m", "10"} {
			spec := AgentPluginSpec{ID: "my-bridge", Protocol: "acp", Command: "my-cli", CacheTTL: badTTL}
			if err := normalizeAndValidatePluginSpec(&spec); err == nil {
				t.Errorf("normalizeAndValidatePluginSpec(cache_ttl=%q) = nil, want validation error", badTTL)
			}
		}
		goodSpec := AgentPluginSpec{ID: "my-bridge", Protocol: "acp", Command: "my-cli", CacheTTL: " 10m "}
		if err := normalizeAndValidatePluginSpec(&goodSpec); err != nil {
			t.Fatalf("normalizeAndValidatePluginSpec(valid 10m) = %v", err)
		}
		if goodSpec.CacheTTL != "10m" {
			t.Fatalf("normalized CacheTTL = %q, want 10m", goodSpec.CacheTTL)
		}
		// End-to-end Server.routerDeclaredCacheTTL lookup from plugin.json agent block and engine override.
		collieDir := t.TempDir()
		plugDir := filepath.Join(collieDir, "plugins", "my-bridge")
		if err := os.MkdirAll(plugDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(plugDir, "plugin.json"), []byte(`{
			"schema_version": 1,
			"id": "my-bridge",
			"name": "My Bridge",
			"description": "Test bridge plugin",
			"version": "1.0.0",
			"kind": "bridge",
			"agent": {
				"id": "my-bridge",
				"protocol": "acp",
				"command": "my-cli",
				"cache_ttl": "10m"
			}
		}`), 0o600); err != nil {
			t.Fatal(err)
		}
		srv := &Server{home: collieDir, sup: &Super{dir: collieDir, st: defaultState(collieDir)}}
		if got := srv.routerDeclaredCacheTTL("my-bridge"); got != 10*time.Minute {
			t.Fatalf("routerDeclaredCacheTTL(my-bridge) = %v, want 10m", got)
		}
		srv.sup.st.Settings.EngineOverrides = map[string]EngineLaunchOverride{
			"codex": {Command: "custom-codex", CacheTTL: "15m"},
		}
		if got := srv.routerDeclaredCacheTTL("codex"); got != 15*time.Minute {
			t.Fatalf("routerDeclaredCacheTTL(codex override) = %v, want 15m", got)
		}
		if got := srv.routerDeclaredCacheTTL("claude"); got != 0 {
			t.Fatalf("routerDeclaredCacheTTL(undeclared claude) = %v, want 0", got)
		}
	})

	t.Run("claude subscription 1h cache (ephemeral_1h_input_tokens) stays warm across 5m-59m and rotates after 60m/110K", func(t *testing.T) {
		clearClaudeCacheEnv(t)
		now := time.Date(2026, 12, 3, 15, 30, 0, 0, time.UTC)
		var clockMu sync.Mutex
		curNow := now
		getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
		setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

		sid := "claude-sub-1h-1"
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "claude", status: "idle", cwd: "/tmp", screen: "❯ ", session: sid},
		})
		claudeDir := filepath.Join(sp.s.home, ".claude")
		t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
		sp.nowFn = getNow
		sp.routerLaunching = false
		sp.routerLaunchAt = now.Add(-90 * time.Minute)
		sp.st.Settings.RouterKind = "claude"
		sp.st.Settings.RotatePct = 60

		projDir := filepath.Join(claudeDir, "projects", claudeProjectSlug(sp.routerDir()))
		if err := os.MkdirAll(projDir, 0o700); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(projDir, sid+".jsonl")
		writeClaude1hUsage := func(used int) {
			t.Helper()
			line := `{"type":"assistant","message":{"usage":{"input_tokens":500,"cache_creation_input_tokens":3000,"cache_read_input_tokens":` + jsonNumber(used-4000) + `,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":3000},"output_tokens":500}}}` + "\n"
			if err := os.WriteFile(logPath, []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			ts := getNow().Add(time.Second)
			_ = os.Chtimes(logPath, ts, ts)
		}

		// 1) 80K context, idle 15m (past 5m): 1h cache active -> MUST deliver directly!
		writeClaude1hUsage(80000)
		sp.tick(context.Background())
		setNow(now.Add(15 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "订阅版 15 分钟续聊", "", "", "e-cl1h-1")
		sp.tick(context.Background())
		if mock.promptCount() != 1 {
			t.Fatalf("claude 1h session at 15m/80K must NOT rotate, prompts=%d", mock.promptCount())
		}

		// 2) 90K (< 100K) at 65m idle: MUST NOT rotate!
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		t2 := now.Add(20 * time.Minute)
		setNow(t2)
		writeClaude1hUsage(90000)
		sp.tick(context.Background())
		setNow(t2.Add(65 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "订阅版 65 分钟低水位", "", "", "e-cl1h-2")
		sp.tick(context.Background())
		if mock.promptCount() != 2 {
			t.Fatalf("claude 1h session at 65m/90K must NOT rotate under 100K, prompts=%d", mock.promptCount())
		}

		// 3) 110K (>= 100K) at 45m (< 60m) idle: MUST NOT rotate!
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		t3 := t2.Add(70 * time.Minute)
		setNow(t3)
		writeClaude1hUsage(110000)
		sp.tick(context.Background())
		setNow(t3.Add(45 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "订阅版 45 分钟高水位仍热命中", "", "", "e-cl1h-3")
		sp.tick(context.Background())
		if mock.promptCount() != 3 {
			t.Fatalf("claude 1h session at 45m/110K must NOT rotate under 60m TTL, prompts=%d", mock.promptCount())
		}

		// 4) 110K (>= 100K) at 60m10s idle: rotates lightly without cold flush!
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		t4 := t3.Add(50 * time.Minute)
		setNow(t4)
		sp.tick(context.Background())
		setNow(t4.Add(60*time.Minute + 10*time.Second))
		trig := sp.Ingest("chat", mainThread, "you", "订阅版超 1 小时高水位唤醒", "", "", "e-cl1h-4")
		sp.tick(context.Background())
		waitUntil(t, 2*time.Second, "claude 1h idle rotate settled", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return !sp.routerLaunching
		})
		if mock.promptCount() != 3 {
			t.Fatalf("claude 1h lightweight rotation must send 0 prompts to old pane, prompts=%d", mock.promptCount())
		}
		sp.mu.Lock()
		status := trig.Status
		entries := append([]*Entry(nil), sp.st.Entries...)
		prevPtr := sp.routerPrevUnflushed
		sp.mu.Unlock()
		if status != "queued" {
			t.Fatalf("claude 1h trigger status = %q, want queued", status)
		}
		if hasChatMainInfoEvent(entries) {
			t.Fatalf("claude 1h lightweight rotation must stay silent in chat:main, got %+v", entries)
		}
		if prevPtr == nil || prevPtr.Transcript != logPath || prevPtr.HistoryRef == "" {
			t.Fatalf("expected unflushed pointer to %q with history ref, got %+v", logPath, prevPtr)
		}
	})

	t.Run("claude settings.json ENABLE_PROMPT_CACHING_1H grants 60m TTL when transcript omits cache_creation", func(t *testing.T) {
		clearClaudeCacheEnv(t)
		now := time.Date(2026, 12, 3, 15, 45, 0, 0, time.UTC)
		var clockMu sync.Mutex
		curNow := now
		getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
		setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

		sid := "claude-env-1h-1"
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "claude", status: "idle", cwd: "/tmp", screen: "❯ ", session: sid},
		})
		claudeDir := filepath.Join(sp.s.home, ".claude")
		t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
		if err := os.MkdirAll(claudeDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{"env":{"ENABLE_PROMPT_CACHING_1H":"1"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		sp.nowFn = getNow
		sp.routerLaunching = false
		sp.routerLaunchAt = now.Add(-90 * time.Minute)
		sp.st.Settings.RouterKind = "claude"
		sp.st.Settings.RotatePct = 60

		projDir := filepath.Join(claudeDir, "projects", claudeProjectSlug(sp.routerDir()))
		if err := os.MkdirAll(projDir, 0o700); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(projDir, sid+".jsonl")
		// Usage omits cache_creation breakdown, so settings.json env drives 1h detection.
		line := `{"type":"assistant","message":{"usage":{"input_tokens":1000,"cache_read_input_tokens":78500,"cache_creation_input_tokens":0,"output_tokens":500}}}` + "\n"
		if err := os.WriteFile(logPath, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		sp.tick(context.Background())
		setNow(now.Add(15 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "显式 1h 配置 15 分钟跟进", "", "", "e-clenv-1")
		sp.tick(context.Background())
		if mock.promptCount() != 1 {
			t.Fatalf("claude with settings.json ENABLE_PROMPT_CACHING_1H=1 at 15m/80K must NOT rotate, prompts=%d", mock.promptCount())
		}
	})

	t.Run("claude without 1h evidence falls back to 30m/80K floor and silent rotation", func(t *testing.T) {
		clearClaudeCacheEnv(t)
		now := time.Date(2026, 12, 3, 16, 0, 0, 0, time.UTC)
		var clockMu sync.Mutex
		curNow := now
		getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
		setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

		sid := "claude-idle-ttl-5m"
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "claude", status: "idle", cwd: "/tmp", screen: "❯ ", session: sid},
		})
		claudeDir := filepath.Join(sp.s.home, ".claude")
		t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
		sp.nowFn = getNow
		sp.routerLaunching = false
		sp.routerLaunchAt = now.Add(-45 * time.Minute)
		sp.st.Settings.RouterKind = "claude"
		sp.st.Settings.RotatePct = 60

		projDir := filepath.Join(claudeDir, "projects", claudeProjectSlug(sp.routerDir()))
		if err := os.MkdirAll(projDir, 0o700); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(projDir, sid+".jsonl")
		writeClaude5mUsage := func(used int) {
			t.Helper()
			line := `{"type":"assistant","message":{"usage":{"input_tokens":1000,"cache_read_input_tokens":` + jsonNumber(used-2500) + `,"cache_creation_input_tokens":1000,"cache_creation":{"ephemeral_5m_input_tokens":1000,"ephemeral_1h_input_tokens":0},"output_tokens":500}}}` + "\n"
			if err := os.WriteFile(logPath, []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			ts := getNow().Add(time.Second)
			_ = os.Chtimes(logPath, ts, ts)
		}

		// 1) Adopted Claude session at 60K (< 80K floor) even past 30m idle: must deliver directly without rotating!
		writeClaude5mUsage(60000)
		sp.tick(context.Background())
		setNow(now.Add(35 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "轻量问题", "", "", "e-cl-1")
		sp.tick(context.Background())
		if mock.promptCount() != 1 {
			t.Fatalf("claude short 60K at 35m idle must deliver directly without rotating, prompts=%d", mock.promptCount())
		}

		// 2) Heavy context (85K >= 80K) under 30m idle (15m): active discussion window stays warm, must NOT rotate.
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		tWarm := now.Add(40 * time.Minute)
		setNow(tWarm)
		writeClaude5mUsage(85000)
		sp.tick(context.Background())
		setNow(tWarm.Add(15 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "活跃讨论窗内追问", "", "", "e-cl-2")
		sp.tick(context.Background())
		if mock.promptCount() != 2 {
			t.Fatalf("claude short 85K at 15m idle must stay warm and deliver directly, prompts=%d", mock.promptCount())
		}

		// 3) Heavy context (85K >= 80K) past 30m idle (30m10s): dormant when quiet, rotates silently on wakeup.
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		tCold := tWarm.Add(20 * time.Minute)
		setNow(tCold)
		sp.tick(context.Background())
		setNow(tCold.Add(30*time.Minute + 10*time.Second))
		sp.tick(context.Background())
		if mock.promptCount() != 2 {
			t.Fatalf("dormant cold claude router with no events must stay quiet, prompts=%d", mock.promptCount())
		}
		trig := sp.Ingest("chat", mainThread, "you", "冷缓存唤醒", "", "", "e-cl-3")
		sp.tick(context.Background())
		waitUntil(t, 2*time.Second, "claude short idle rotate settled", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return !sp.routerLaunching
		})
		if mock.promptCount() != 2 {
			t.Fatalf("claude lightweight cold-cache rotation must send 0 prompts to old pane, prompts=%d", mock.promptCount())
		}
		sp.mu.Lock()
		status := trig.Status
		entries := append([]*Entry(nil), sp.st.Entries...)
		prevPtr := sp.routerPrevUnflushed
		sp.mu.Unlock()
		if status != "queued" {
			t.Fatalf("claude trigger status = %q, want queued", status)
		}
		if hasChatMainInfoEvent(entries) {
			t.Fatalf("claude silent idle rotation must write 0 grey info events to chat:main, got %+v", entries)
		}
		if prevPtr == nil || prevPtr.Transcript != logPath || prevPtr.HistoryRef == "" {
			t.Fatalf("expected claude unflushed pointer to %q with history ref, got %+v", logPath, prevPtr)
		}
	})

	t.Run("antigravity preserves hot cache within 60m or under 100K and rotates after 60m at 110K", func(t *testing.T) {
		now := time.Date(2026, 12, 3, 17, 0, 0, 0, time.UTC)
		var clockMu sync.Mutex
		curNow := now
		getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
		setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

		sid := "agy-idle-ttl-1"
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "agy", status: "idle", cwd: "/tmp", screen: "❯ ", session: sid},
		})
		sp.nowFn = getNow
		sp.routerLaunching = false
		sp.routerLaunchAt = now.Add(-90 * time.Minute)
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RotatePct = 60

		writeAgyUsage := func(used, window int) {
			t.Helper()
			writeTestAgyUsage(t, sp.s.home, sid, used, window, getNow())
		}

		// 1) 80K context, idle 15m (well past 5m): MUST stay warm and deliver directly!
		writeAgyUsage(80000, 1000000)
		sp.tick(context.Background())
		setNow(now.Add(15 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "15分钟后继续聊", "", "", "e-agy-1")
		sp.tick(context.Background())
		if mock.promptCount() != 1 {
			t.Fatalf("agy 80K at 15m idle must NOT rotate, prompts=%d", mock.promptCount())
		}

		// 2) 90K context (< 100K), idle 65m: MUST NOT rotate, delivers directly!
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		t2 := now.Add(20 * time.Minute)
		setNow(t2)
		writeAgyUsage(90000, 1000000)
		sp.tick(context.Background())
		setNow(t2.Add(65 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "65分钟但上下文未超100K", "", "", "e-agy-2")
		sp.tick(context.Background())
		if mock.promptCount() != 2 {
			t.Fatalf("agy 90K at 65m idle must NOT rotate under 100K threshold, prompts=%d", mock.promptCount())
		}

		// 3) 110K context (>= 100K), idle 45m (< 60m): MUST stay warm, delivers directly!
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		t3 := t2.Add(70 * time.Minute)
		setNow(t3)
		writeAgyUsage(110000, 1000000)
		sp.tick(context.Background())
		setNow(t3.Add(45 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "45分钟仍热命中", "", "", "e-agy-3")
		sp.tick(context.Background())
		if mock.promptCount() != 3 {
			t.Fatalf("agy 110K at 45m idle must NOT rotate under 60m TTL, prompts=%d", mock.promptCount())
		}
		sp.mu.Lock()
		if hasChatMainInfoEvent(sp.st.Entries) {
			sp.mu.Unlock()
			t.Fatalf("agy must have 0 rotation notices before 60m/100K, got %+v", sp.st.Entries)
		}
		sp.mu.Unlock()

		// 4) 110K context (>= 100K), idle 60m10s: dormant when quiet, rotates lightly on wakeup!
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		t4 := t3.Add(50 * time.Minute)
		setNow(t4)
		sp.tick(context.Background())
		setNow(t4.Add(60*time.Minute + 10*time.Second))
		sp.tick(context.Background())
		if mock.promptCount() != 3 {
			t.Fatalf("dormant cold agy router with no events must stay quiet, prompts=%d", mock.promptCount())
		}
		trig := sp.Ingest("chat", mainThread, "you", "超1小时且110K唤醒", "", "", "e-agy-4")
		sp.tick(context.Background())
		waitUntil(t, 2*time.Second, "agy idle rotate settled", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return !sp.routerLaunching
		})
		if mock.promptCount() != 3 {
			t.Fatalf("agy lightweight cold-cache rotation must send 0 prompts to old pane, prompts=%d", mock.promptCount())
		}
		sp.mu.Lock()
		status := trig.Status
		entries := append([]*Entry(nil), sp.st.Entries...)
		prevPtr := sp.routerPrevUnflushed
		sp.mu.Unlock()
		if status != "queued" {
			t.Fatalf("agy trigger status = %q, want queued", status)
		}
		if hasChatMainInfoEvent(entries) {
			t.Fatalf("agy silent idle rotation must write 0 grey info events to chat:main, got %+v", entries)
		}
		wantTr := filepath.Join(sp.s.home, ".gemini", "antigravity-cli", "brain", sid, ".system_generated", "logs", "transcript.jsonl")
		if prevPtr == nil || prevPtr.Transcript != wantTr || prevPtr.HistoryRef == "" {
			t.Fatalf("expected agy unflushed pointer to %q with history ref, got %+v", wantTr, prevPtr)
		}
	})

	t.Run("codex uses relaxed 30m/80K policy (no 5m/48K silent amnesia)", func(t *testing.T) {
		now := time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC)
		var clockMu sync.Mutex
		curNow := now
		getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
		setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

		sid := "019a0000-0000-7000-8000-000000000001"
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "codex", status: "idle", cwd: "/tmp", screen: "❯ ", session: sid},
		})
		codexHome := filepath.Join(sp.s.home, ".codex")
		t.Setenv("CODEX_HOME", codexHome)
		sp.nowFn = getNow
		sp.routerLaunching = false
		sp.routerLaunchAt = now.Add(-45 * time.Minute)
		sp.st.Settings.RouterKind = "codex"
		sp.st.Settings.RotatePct = 60

		sessDir := filepath.Join(codexHome, "sessions", "2026", "12", "03")
		if err := os.MkdirAll(sessDir, 0o700); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(sessDir, "rollout-2026-12-03-"+sid+".jsonl")
		writeCodexUsage := func(used int) {
			t.Helper()
			line := `{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":` + jsonNumber(used) + `},"model_context_window":400000}}}` + "\n"
			if err := os.WriteFile(logPath, []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			ts := getNow().Add(time.Second)
			_ = os.Chtimes(logPath, ts, ts)
		}

		// 1) 60K (< 80K) at 35m idle: stays warm, delivers directly.
		writeCodexUsage(60000)
		sp.tick(context.Background())
		setNow(now.Add(35 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "codex 35分钟低水位", "", "", "e-cx-1")
		sp.tick(context.Background())
		if mock.promptCount() != 1 {
			t.Fatalf("codex 60K at 35m idle must NOT rotate, prompts=%d", mock.promptCount())
		}

		// 2) 85K (>= 80K) at 15m (< 30m): active discussion window stays warm, delivers directly.
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		t2 := now.Add(40 * time.Minute)
		setNow(t2)
		writeCodexUsage(85000)
		sp.tick(context.Background())
		setNow(t2.Add(15 * time.Minute))
		sp.Ingest("chat", mainThread, "you", "codex 15m 活跃讨论不失忆", "", "", "e-cx-2")
		sp.tick(context.Background())
		if mock.promptCount() != 2 {
			t.Fatalf("codex 85K at 15m idle must NOT rotate, prompts=%d", mock.promptCount())
		}

		// 3) 85K (>= 80K) at 30m10s idle: rotates lightly via relaxed 30m/80K policy!
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		t3 := t2.Add(20 * time.Minute)
		setNow(t3)
		sp.tick(context.Background())
		setNow(t3.Add(30*time.Minute + 10*time.Second))
		trig := sp.Ingest("chat", mainThread, "you", "codex 超30分钟85K唤醒", "", "", "e-cx-3")
		sp.tick(context.Background())
		waitUntil(t, 2*time.Second, "codex idle rotate settled", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return !sp.routerLaunching
		})
		if mock.promptCount() != 2 {
			t.Fatalf("codex lightweight cold-cache rotation must send 0 prompts to old pane, prompts=%d", mock.promptCount())
		}
		sp.mu.Lock()
		status := trig.Status
		entries := append([]*Entry(nil), sp.st.Entries...)
		prevPtr := sp.routerPrevUnflushed
		sp.mu.Unlock()
		if status != "queued" {
			t.Fatalf("codex trigger status = %q, want queued", status)
		}
		if hasChatMainInfoEvent(entries) {
			t.Fatalf("codex silent idle rotation must write 0 grey info events to chat:main, got %+v", entries)
		}
		if prevPtr == nil || prevPtr.Transcript != logPath || prevPtr.HistoryRef == "" {
			t.Fatalf("expected codex unflushed pointer to %q with history ref, got %+v", logPath, prevPtr)
		}
	})

	t.Run("adaptive startup baseline across engines (15K codex, 50K claude, 80K heavy-MCP claude) and reset on rotation", func(t *testing.T) {
		clearClaudeCacheEnv(t)

		// A) Fresh Codex session with 15K baseline -> floor 80K wins: 70K delivers directly, 82K at 31m rotates silently.
		{
			now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
			var clockMu sync.Mutex
			curNow := now
			getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
			setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

			sid := "019a0000-0000-7000-8000-000000000015"
			_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
				{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "codex", status: "idle", cwd: "/tmp", screen: "❯ ", session: sid},
			})
			cleanupTestHistory(t, sp.dir)
			codexHome := filepath.Join(sp.s.home, ".codex")
			t.Setenv("CODEX_HOME", codexHome)
			sp.nowFn = getNow
			sp.routerLaunching = false
			sp.routerLaunchAt = now.Add(-45 * time.Minute)
			sp.routerBaselineArmed = true
			sp.st.Settings.RouterKind = "codex"
			sp.st.Settings.RotatePct = 60

			sessDir := filepath.Join(codexHome, "sessions", "2026", "12", "05")
			if err := os.MkdirAll(sessDir, 0o700); err != nil {
				t.Fatal(err)
			}
			logPath := filepath.Join(sessDir, "rollout-2026-12-05-"+sid+".jsonl")
			writeCodex := func(used int) {
				t.Helper()
				line := `{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":` + jsonNumber(used) + `},"model_context_window":400000}}}` + "\n"
				if err := os.WriteFile(logPath, []byte(line), 0o600); err != nil {
					t.Fatal(err)
				}
				ts := getNow().Add(time.Second)
				_ = os.Chtimes(logPath, ts, ts)
			}

			// First non-zero observation samples 15K baseline.
			writeCodex(15000)
			sp.tick(context.Background())
			sp.mu.Lock()
			if sp.routerBaselineTokens != 15000 {
				sp.mu.Unlock()
				t.Fatalf("codex sampled baseline = %d, want 15000", sp.routerBaselineTokens)
			}
			sp.mu.Unlock()

			// 70K (< 80K floor) at 31m idle -> delivers directly.
			writeCodex(70000)
			setNow(now.Add(31 * time.Minute))
			sp.Ingest("chat", mainThread, "you", "codex 70K 原地投递", "", "", "e-ab-cx-1")
			sp.tick(context.Background())
			if mock.promptCount() != 1 {
				t.Fatalf("codex 15K baseline at 70K/31m must deliver directly, prompts=%d", mock.promptCount())
			}

			// 82K (>= 80K) at 31m idle -> rotates silently and resets baseline for fresh session.
			sp.mu.Lock()
			sp.resetRouterTurnStateLocked()
			sp.mu.Unlock()
			t2 := now.Add(40 * time.Minute)
			setNow(t2)
			writeCodex(82000)
			sp.tick(context.Background())
			setNow(t2.Add(31 * time.Minute))
			trig := sp.Ingest("chat", mainThread, "you", "codex 82K 静默轮换", "", "", "e-ab-cx-2")
			sp.tick(context.Background())
			waitUntil(t, 2*time.Second, "codex adaptive rotate settled", func() bool {
				sp.mu.Lock()
				defer sp.mu.Unlock()
				return !sp.routerLaunching
			})
			sp.mu.Lock()
			st := trig.Status
			entries := append([]*Entry(nil), sp.st.Entries...)
			baseAfter := sp.routerBaselineTokens
			armedAfter := sp.routerBaselineArmed
			prevPtr := sp.routerPrevUnflushed
			sp.mu.Unlock()
			if st != "queued" || mock.promptCount() != 1 {
				t.Fatalf("codex 82K should rotate silently (status=%q prompts=%d)", st, mock.promptCount())
			}
			if hasChatMainInfoEvent(entries) {
				t.Fatalf("codex silent rotation wrote info event to chat:main: %+v", entries)
			}
			if baseAfter != 0 || !armedAfter {
				t.Fatalf("baseline must reset and re-arm after rotation: base=%d armed=%v", baseAfter, armedAfter)
			}
			if prevPtr == nil || prevPtr.Transcript != logPath || prevPtr.HistoryRef == "" {
				t.Fatalf("expected valid archive/transcript pointer, got %+v", prevPtr)
			}
		}

		// B) Fresh Claude session with declared 10m TTL (clamped to 30m) and 50K startup baseline -> 60K delivers directly, 82K at 31m rotates silently.
		{
			now := time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC)
			var clockMu sync.Mutex
			curNow := now
			getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
			setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

			sid := "claude-base-50k"
			_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
				{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "claude", status: "idle", cwd: "/tmp", screen: "❯ ", session: sid},
			})
			cleanupTestHistory(t, sp.dir)
			claudeDir := filepath.Join(sp.s.home, ".claude")
			t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
			sp.nowFn = getNow
			sp.routerLaunching = false
			sp.routerLaunchAt = now.Add(-45 * time.Minute)
			sp.routerBaselineArmed = true
			sp.st.Settings.RouterKind = "claude"
			sp.st.Settings.RotatePct = 60
			sp.st.Settings.EngineOverrides = map[string]EngineLaunchOverride{
				"claude": {Command: "custom-claude", CacheTTL: "10m"},
			}

			projDir := filepath.Join(claudeDir, "projects", claudeProjectSlug(sp.routerDir()))
			if err := os.MkdirAll(projDir, 0o700); err != nil {
				t.Fatal(err)
			}
			logPath := filepath.Join(projDir, sid+".jsonl")
			writeClaude := func(used int) {
				t.Helper()
				line := `{"type":"assistant","message":{"usage":{"input_tokens":1000,"cache_read_input_tokens":` + jsonNumber(used-2500) + `,"cache_creation_input_tokens":1000,"output_tokens":500}}}` + "\n"
				if err := os.WriteFile(logPath, []byte(line), 0o600); err != nil {
					t.Fatal(err)
				}
				ts := getNow().Add(time.Second)
				_ = os.Chtimes(logPath, ts, ts)
			}

			// First non-zero observation samples 50K startup baseline.
			writeClaude(50000)
			sp.tick(context.Background())
			sp.mu.Lock()
			if sp.routerBaselineTokens != 50000 {
				sp.mu.Unlock()
				t.Fatalf("claude sampled baseline = %d, want 50000", sp.routerBaselineTokens)
			}
			sp.mu.Unlock()

			// 60K after 31m idle (< 80K effectiveMin): delivers directly in-place!
			writeClaude(60000)
			setNow(now.Add(31 * time.Minute))
			sp.Ingest("chat", mainThread, "you", "60K 空闲唤醒直接投递", "", "", "e-ab-cl50-1")
			sp.tick(context.Background())
			if mock.promptCount() != 1 {
				t.Fatalf("claude 50K baseline at 60K/31m must deliver directly without rotating, prompts=%d", mock.promptCount())
			}

			// 82K after 31m idle (>= 80K effectiveMin): silent rotation, 0 grey bars, valid archive & transcript pointer!
			sp.mu.Lock()
			sp.resetRouterTurnStateLocked()
			sp.mu.Unlock()
			t2 := now.Add(40 * time.Minute)
			setNow(t2)
			writeClaude(82000)
			sp.tick(context.Background())
			setNow(t2.Add(31 * time.Minute))
			trig := sp.Ingest("chat", mainThread, "you", "82K 达门槛静默轮换", "", "", "e-ab-cl50-2")
			sp.tick(context.Background())
			waitUntil(t, 2*time.Second, "claude 50K-baseline rotate settled", func() bool {
				sp.mu.Lock()
				defer sp.mu.Unlock()
				return !sp.routerLaunching
			})
			sp.mu.Lock()
			st := trig.Status
			entries := append([]*Entry(nil), sp.st.Entries...)
			prevPtr := sp.routerPrevUnflushed
			sp.mu.Unlock()
			if st != "queued" || mock.promptCount() != 1 {
				t.Fatalf("claude 82K/31m should rotate silently (status=%q prompts=%d)", st, mock.promptCount())
			}
			if hasChatMainInfoEvent(entries) {
				t.Fatalf("claude silent idle rotation must not write grey event/info entries to chat:main, got %+v", entries)
			}
			if prevPtr == nil || prevPtr.Session != sid || prevPtr.Transcript != logPath || prevPtr.HistoryRef == "" {
				t.Fatalf("expected archive/transcript pointer for %q, got %+v", sid, prevPtr)
			}
		}

		// C) Heavy-MCP Claude session starting at 80K baseline -> effectiveMin = 120K:
		// 105K at 31m idle delivers directly; 120K at 20m stays warm; 120K at 31m rotates silently.
		{
			now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
			var clockMu sync.Mutex
			curNow := now
			getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
			setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

			sid := "claude-heavy-mcp-80k"
			_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
				{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "claude", status: "idle", cwd: "/tmp", screen: "❯ ", session: sid},
			})
			cleanupTestHistory(t, sp.dir)
			claudeDir := filepath.Join(sp.s.home, ".claude")
			t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
			sp.nowFn = getNow
			sp.routerLaunching = false
			sp.routerLaunchAt = now.Add(-45 * time.Minute)
			sp.routerBaselineArmed = true
			sp.st.Settings.RouterKind = "claude"
			sp.st.Settings.RotatePct = 60
			sp.st.Settings.EngineOverrides = map[string]EngineLaunchOverride{
				"claude": {Command: "custom-claude", ContextWindow: 1000000, CacheTTL: "10m"},
			}

			projDir := filepath.Join(claudeDir, "projects", claudeProjectSlug(sp.routerDir()))
			if err := os.MkdirAll(projDir, 0o700); err != nil {
				t.Fatal(err)
			}
			logPath := filepath.Join(projDir, sid+".jsonl")
			writeClaude := func(used int) {
				t.Helper()
				line := `{"type":"assistant","message":{"usage":{"input_tokens":1000,"cache_read_input_tokens":` + jsonNumber(used-2500) + `,"cache_creation_input_tokens":1000,"output_tokens":500}}}` + "\n"
				if err := os.WriteFile(logPath, []byte(line), 0o600); err != nil {
					t.Fatal(err)
				}
				ts := getNow().Add(time.Second)
				_ = os.Chtimes(logPath, ts, ts)
			}

			// First non-zero observation samples 80K startup baseline -> effectiveMin = max(80K, 110K, 120K) = 120K.
			writeClaude(80000)
			sp.tick(context.Background())
			sp.mu.Lock()
			if sp.routerBaselineTokens != 80000 {
				sp.mu.Unlock()
				t.Fatalf("heavy-MCP claude sampled baseline = %d, want 80000", sp.routerBaselineTokens)
			}
			sp.mu.Unlock()

			// 105K (< 120K) at 31m idle -> must NOT rotate!
			writeClaude(105000)
			setNow(now.Add(31 * time.Minute))
			sp.Ingest("chat", mainThread, "you", "重度 MCP 105K 原地投递", "", "", "e-ab-mcp-1")
			sp.tick(context.Background())
			if mock.promptCount() != 1 {
				t.Fatalf("heavy-MCP 80K baseline at 105K/31m must deliver directly, prompts=%d", mock.promptCount())
			}

			// 120K (>= 120K) at 20m idle (< 30m floor) -> stays warm, delivers directly!
			sp.mu.Lock()
			sp.resetRouterTurnStateLocked()
			sp.mu.Unlock()
			tWarm := now.Add(40 * time.Minute)
			setNow(tWarm)
			writeClaude(120000)
			sp.tick(context.Background())
			setNow(tWarm.Add(20 * time.Minute))
			sp.Ingest("chat", mainThread, "you", "30m 地板内 20m 仍热命中", "", "", "e-ab-mcp-1b")
			sp.tick(context.Background())
			if mock.promptCount() != 2 {
				t.Fatalf("clamped 30m TTL at 20m/120K must stay warm, prompts=%d", mock.promptCount())
			}

			// 120K (>= 120K) at 31m idle (> 30m floor) -> rotates silently!
			sp.mu.Lock()
			sp.resetRouterTurnStateLocked()
			sp.mu.Unlock()
			t2 := tWarm.Add(25 * time.Minute)
			setNow(t2)
			sp.tick(context.Background())
			setNow(t2.Add(31 * time.Minute))
			trig := sp.Ingest("chat", mainThread, "you", "重度 MCP 120K 静默轮换", "", "", "e-ab-mcp-2")
			sp.tick(context.Background())
			waitUntil(t, 2*time.Second, "heavy-MCP claude rotate settled", func() bool {
				sp.mu.Lock()
				defer sp.mu.Unlock()
				return !sp.routerLaunching
			})
			sp.mu.Lock()
			st := trig.Status
			entries := append([]*Entry(nil), sp.st.Entries...)
			prevPtr := sp.routerPrevUnflushed
			sp.mu.Unlock()
			if st != "queued" || mock.promptCount() != 2 {
				t.Fatalf("heavy-MCP 120K/31m should rotate silently (status=%q prompts=%d)", st, mock.promptCount())
			}
			if hasChatMainInfoEvent(entries) {
				t.Fatalf("heavy-MCP silent idle rotation wrote grey info event to chat:main: %+v", entries)
			}
			if prevPtr == nil || prevPtr.Transcript != logPath || prevPtr.HistoryRef == "" {
				t.Fatalf("expected archive/transcript pointer, got %+v", prevPtr)
			}
		}

		// C2) Short-TTL non-Claude session (cursor) starting at 60K baseline -> effectiveMin = max(80K, 90K, 90K) = 90K:
		// 85K at 31m delivers directly; 90K at 31m rotates silently.
		{
			now := time.Date(2026, 12, 5, 12, 30, 0, 0, time.UTC)
			var clockMu sync.Mutex
			curNow := now
			getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
			setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

			sid := "cur-base-60k"
			_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
				{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "cursor", status: "idle", cwd: "/tmp", screen: "❯ ", session: sid},
			})
			cleanupTestHistory(t, sp.dir)
			sp.nowFn = getNow
			sp.routerLaunching = false
			sp.routerLaunchAt = now.Add(-45 * time.Minute)
			sp.routerBaselineArmed = true
			sp.st.Settings.RouterKind = "cursor"
			sp.st.Settings.RotatePct = 60

			curDir := filepath.Join(sp.dir, "transcripts", "cursor")
			if err := os.MkdirAll(curDir, 0o700); err != nil {
				t.Fatal(err)
			}
			logPath := filepath.Join(curDir, sid+".jsonl")
			writeCur := func(used int) {
				t.Helper()
				line := `{"type":"usage","used":` + jsonNumber(used) + `,"window":1000000}` + "\n"
				if err := os.WriteFile(logPath, []byte(line), 0o600); err != nil {
					t.Fatal(err)
				}
				ts := getNow().Add(time.Second)
				_ = os.Chtimes(logPath, ts, ts)
			}
			if err := writeACPPaneMeta(curDir, acpPaneMeta{
				PaneID: "w0:p0", SessionID: sid, Path: logPath, Cwd: sp.routerDir(),
			}); err != nil {
				t.Fatal(err)
			}

			// First non-zero observation samples 60K baseline -> effectiveMin = max(80K, 90K, 90K) = 90K.
			writeCur(60000)
			sp.tick(context.Background())
			sp.mu.Lock()
			if sp.routerBaselineTokens != 60000 {
				sp.mu.Unlock()
				t.Fatalf("cursor sampled baseline = %d, want 60000", sp.routerBaselineTokens)
			}
			sp.mu.Unlock()

			// 85K (< 90K) at 31m -> delivers directly.
			writeCur(85000)
			setNow(now.Add(31 * time.Minute))
			sp.Ingest("chat", mainThread, "you", "60K基线85K原地投递", "", "", "e-ab-c60-1")
			sp.tick(context.Background())
			if mock.promptCount() != 1 {
				t.Fatalf("60K baseline at 85K/31m must deliver directly, prompts=%d", mock.promptCount())
			}

			// 90K (>= 90K) at 31m -> rotates silently.
			sp.mu.Lock()
			sp.resetRouterTurnStateLocked()
			sp.mu.Unlock()
			t2 := now.Add(40 * time.Minute)
			setNow(t2)
			writeCur(90000)
			sp.tick(context.Background())
			setNow(t2.Add(31 * time.Minute))
			trig := sp.Ingest("chat", mainThread, "you", "60K基线90K静默轮换", "", "", "e-ab-c60-2")
			sp.tick(context.Background())
			waitUntil(t, 2*time.Second, "60K-baseline rotate settled", func() bool {
				sp.mu.Lock()
				defer sp.mu.Unlock()
				return !sp.routerLaunching
			})
			sp.mu.Lock()
			st := trig.Status
			entries := append([]*Entry(nil), sp.st.Entries...)
			prevPtr := sp.routerPrevUnflushed
			sp.mu.Unlock()
			if st != "queued" || mock.promptCount() != 1 {
				t.Fatalf("60K baseline at 90K/31m should rotate silently (status=%q prompts=%d)", st, mock.promptCount())
			}
			if hasChatMainInfoEvent(entries) {
				t.Fatalf("60K baseline silent rotation wrote grey info event to chat:main: %+v", entries)
			}
			if prevPtr == nil || prevPtr.Transcript != logPath || prevPtr.HistoryRef == "" {
				t.Fatalf("expected archive/transcript pointer, got %+v", prevPtr)
			}
		}

		// D) Hub restart adopting an already-grown Claude session (routerBaselineArmed=false)
		// keeps baselineTokens==0 instead of adopting 95K as baseline, so 80K floor applies.
		{
			now := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
			var clockMu sync.Mutex
			curNow := now
			getNow := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
			setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

			sid := "claude-adopted-95k"
			_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
				{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "claude", status: "idle", cwd: "/tmp", screen: "❯ ", session: sid},
			})
			cleanupTestHistory(t, sp.dir)
			claudeDir := filepath.Join(sp.s.home, ".claude")
			t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
			sp.nowFn = getNow
			sp.routerLaunching = false
			sp.routerLaunchAt = now.Add(-45 * time.Minute)
			// routerBaselineArmed stays false (simulating Hub restart adopting a live session).
			sp.st.Settings.RouterKind = "claude"
			sp.st.Settings.RotatePct = 60

			projDir := filepath.Join(claudeDir, "projects", claudeProjectSlug(sp.routerDir()))
			if err := os.MkdirAll(projDir, 0o700); err != nil {
				t.Fatal(err)
			}
			logPath := filepath.Join(projDir, sid+".jsonl")
			line := `{"type":"assistant","message":{"usage":{"input_tokens":1000,"cache_read_input_tokens":92500,"cache_creation_input_tokens":1000,"output_tokens":500}}}` + "\n"
			if err := os.WriteFile(logPath, []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}

			sp.tick(context.Background())
			sp.mu.Lock()
			if sp.routerBaselineTokens != 0 {
				sp.mu.Unlock()
				t.Fatalf("adopted session must keep routerBaselineTokens=0, got %d", sp.routerBaselineTokens)
			}
			sp.mu.Unlock()

			setNow(now.Add(31 * time.Minute))
			trig := sp.Ingest("chat", mainThread, "you", "接管会话 95K 冷缓存唤醒", "", "", "e-ab-adopt-1")
			sp.tick(context.Background())
			waitUntil(t, 2*time.Second, "adopted claude rotate settled", func() bool {
				sp.mu.Lock()
				defer sp.mu.Unlock()
				return !sp.routerLaunching
			})
			if trig.Status != "queued" || mock.promptCount() != 0 {
				t.Fatalf("adopted claude 95K (>=80K floor) must rotate silently, status=%q prompts=%d", trig.Status, mock.promptCount())
			}
		}
	})
}

func TestDreamPrioritizesUnflushedIdleRotatedSessions(t *testing.T) {
	t.Run("selectDreamSessionParts preserves older unflushed session over flushed sessions under budget", func(t *testing.T) {
		parts := []dreamSessionPart{
			{text: "OLD_UNFLUSHED:" + strings.Repeat("a", 80), unflushed: true},
			{text: "MID_FLUSHED:" + strings.Repeat("b", 120), unflushed: false},
			{text: "NEW_FLUSHED:" + strings.Repeat("c", 100), unflushed: false},
		}
		kept, omitted := selectDreamSessionParts(parts, 220)
		if omitted != 1 || len(kept) != 2 {
			t.Fatalf("selectDreamSessionParts kept=%d omitted=%d, want kept=2 omitted=1", len(kept), omitted)
		}
		if !strings.HasPrefix(kept[0], "OLD_UNFLUSHED:") || !strings.HasPrefix(kept[1], "NEW_FLUSHED:") {
			t.Fatalf("expected [OLD_UNFLUSHED, NEW_FLUSHED] in chronological order, got [%q, %q]", kept[0][:16], kept[1][:16])
		}
	})

	t.Run("writeDreamInput tags unflushed idle-rotated session in dream/input.md", func(t *testing.T) {
		_, sp, _ := newWorkerErrTestEnv(t, nil)
		sid := "dream-unflushed-1"
		curDir := filepath.Join(sp.dir, "transcripts", "cursor")
		if err := os.MkdirAll(curDir, 0o700); err != nil {
			t.Fatal(err)
		}
		logPath := filepath.Join(curDir, sid+".jsonl")
		if err := os.WriteFile(logPath, []byte(`{"type":"user","text":"记得明天跑 16 并发压测"}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		sp.s.remember(&Ended{
			Kind:      "cursor",
			Cwd:       sp.routerDir(),
			Name:      routerName,
			Session:   sid,
			Reason:    "idle_cold_cache",
			Unflushed: true,
			Ended:     now,
			Title:     "Collie · 缓存过期轻量轮换（" + now.Format("01-02 15:04") + "）",
		})
		if err := sp.writeDreamInput(); err != nil {
			t.Fatalf("writeDreamInput: %v", err)
		}
		b, err := os.ReadFile(filepath.Join(sp.routerDir(), "dream", "input.md"))
		if err != nil {
			t.Fatalf("read dream/input.md: %v", err)
		}
		doc := string(b)
		if !strings.Contains(doc, "[unflushed — rotated without memory handover]") {
			t.Fatalf("dream/input.md missing unflushed marker:\n%s", doc)
		}
		if !strings.Contains(doc, "记得明天跑 16 并发压测") {
			t.Fatalf("dream/input.md missing user turn from unflushed session:\n%s", doc)
		}
	})
}

func writeTestAgyUsage(t *testing.T, home, sid string, used, window int, now time.Time) {
	t.Helper()
	agyHome := filepath.Join(home, ".gemini", "antigravity-cli")
	logsDir := filepath.Join(agyHome, "brain", sid, ".system_generated", "logs")
	convDir := filepath.Join(agyHome, "conversations")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(convDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(convDir, sid+".db")
	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`CREATE TABLE IF NOT EXISTS gen_metadata (idx INTEGER PRIMARY KEY, data BLOB)`); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	if _, err := conn.Exec(`DELETE FROM gen_metadata`); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	if _, err := conn.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (1, ?)`, encodeTestAgyMeter(used, window)); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	// Rewrite transcript.jsonl with unique payload + mtime so usageCache refreshes deterministically.
	trPath := filepath.Join(logsDir, "transcript.jsonl")
	line := `{"type":"assistant","used":` + jsonNumber(used) + `,"ts":` + jsonNumber(int(now.Unix())) + `}` + "\n"
	if err := os.WriteFile(trPath, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	ts := now.Add(time.Second)
	_ = os.Chtimes(trPath, ts, ts)
}

func encodeTestAgyMeter(used, window int) []byte {
	varint := func(v uint64) []byte {
		var out []byte
		for {
			b := byte(v & 0x7f)
			v >>= 7
			if v != 0 {
				out = append(out, b|0x80)
			} else {
				out = append(out, b)
				return out
			}
		}
	}
	tagVarint := func(num int, v uint64) []byte {
		out := varint(uint64(num<<3 | 0))
		return append(out, varint(v)...)
	}
	tagBytes := func(num int, sub []byte) []byte {
		out := varint(uint64(num<<3 | 2))
		out = append(out, varint(uint64(len(sub)))...)
		return append(out, sub...)
	}
	f10 := append(tagVarint(1, uint64(used)), tagVarint(4, uint64(window))...)
	f9 := tagBytes(10, f10)
	f1 := tagBytes(9, f9)
	return tagBytes(1, f1)
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestWorkerFinishedTurnSuppressesNoNewOutputWake(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Use a Claude transcript so workerBaseline tracks the prior assistant turn cleanly.
	_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
		{name: "wk-quiet", paneID: "w1:p1", wsID: "w1", kind: "claude", status: "working", cwd: "/tmp/proj", screen: "❯ "},
	})
	sp.workerFlushGrace = -1 // deterministic 0ms settle without sleep

	projDir := filepath.Join(sp.s.home, ".claude", "projects", "-tmp-proj")
	if err := os.MkdirAll(projDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sid := "sess-quiet-1"
	logPath := filepath.Join(projDir, sid+".jsonl")
	priorLine := `{"type":"assistant","timestamp":"2026-12-03T10:00:00Z","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"prior turn answer"}]}}` + "\n"
	if err := os.WriteFile(logPath, []byte(priorLine), 0o600); err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 12, 3, 10, 5, 0, 0, time.UTC)
	sp.st.Workers["wk-quiet"] = &Worker{
		Name: "wk-quiet", Kind: "claude", Cwd: "/tmp/proj", Task: "check",
		Thread: mainThread, PaneID: "w1:p1", WorkspaceID: "w1", Session: sid,
		CreatedBy: routerName, CreatedAt: t0.Add(-time.Minute), Status: "working",
	}
	sp.mu.Lock()
	sp.initWorkerRetryMapsLocked()
	sp.workerBaseline["wk-quiet"] = workerTurnBaseline{
		deliveredAt:     t0,
		lastAssistantAt: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC).UnixMilli(),
		msgCount:        1,
	}
	sp.mu.Unlock()

	// Worker transitions working -> done with NO new assistant message in transcript (foundNew == false).
	mock.setPane("wk-quiet", "done", "❯ ")
	sp.tick(ctx)

	sp.mu.Lock()
	w := sp.st.Workers["wk-quiet"]
	if w.Status != "done" || w.IdleSince == nil {
		sp.mu.Unlock()
		t.Fatalf("worker must still settle cleanly: status=%q idle=%v", w.Status, w.IdleSince)
	}
	if len(sp.st.Triggers) != 0 {
		sp.mu.Unlock()
		t.Fatalf("foundNew=false must suppress router wakeup, got triggers=%+v", sp.st.Triggers)
	}
	if len(sp.st.Entries) != 0 {
		sp.mu.Unlock()
		t.Fatalf("foundNew=false must suppress '完成了一轮' noise entry, got %+v", sp.st.Entries)
	}
	sp.mu.Unlock()

	// Now worker actually produces a new assistant message -> MUST wake router.
	mock.setPane("wk-quiet", "working", "Working...")
	sp.tick(ctx)
	newLine := `{"type":"assistant","timestamp":"2026-12-03T10:06:00Z","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"all checks green"}]}}` + "\n"
	if err := os.WriteFile(logPath, []byte(priorLine+newLine), 0o600); err != nil {
		t.Fatal(err)
	}
	mock.setPane("wk-quiet", "done", "all checks green\n❯ ")
	sp.tick(ctx)

	sp.mu.Lock()
	defer sp.mu.Unlock()
	if len(sp.st.Triggers) != 1 || !strings.Contains(sp.st.Triggers[0].Text, "all checks green") {
		t.Fatalf("foundNew=true must emit finished-a-turn trigger, got %+v", sp.st.Triggers)
	}
}

func TestWatchdogExponentialBackoff12m30m60m(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Pure schedule check.
	base := 12 * time.Minute
	if got := workerWatchdogThreshold(base, 0); got != 12*time.Minute {
		t.Fatalf("alert 0 threshold = %v, want 12m", got)
	}
	if got := workerWatchdogThreshold(base, 1); got != 30*time.Minute {
		t.Fatalf("alert 1 threshold = %v, want 30m", got)
	}
	if got := workerWatchdogThreshold(base, 2); got != 60*time.Minute {
		t.Fatalf("alert 2 threshold = %v, want 60m", got)
	}
	if got := workerWatchdogThreshold(base, 5); got != 60*time.Minute {
		t.Fatalf("alert 5 threshold = %v, want capped 60m", got)
	}

	// Deterministic end-to-end watchdog progression across screen twitches.
	t0 := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	curNow := t0
	setNow := func(ts time.Time) {
		clockMu.Lock()
		curNow = ts
		clockMu.Unlock()
	}

	_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
		{name: "wk-long", paneID: "w1:p1", wsID: "w1", kind: "codex", status: "working", cwd: "/tmp", screen: "Running batch stage A..."},
	})
	sp.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	}
	sp.st.Settings.StallMinutes = 12
	sp.st.Workers["wk-long"] = &Worker{
		Name: "wk-long", Kind: "codex", Cwd: "/tmp", Task: "ray batch",
		Thread: mainThread, PaneID: "w1:p1", WorkspaceID: "w1",
		CreatedBy: routerName, CreatedAt: t0, Status: "working",
	}
	sp.mu.Lock()
	sp.initWorkerRetryMapsLocked()
	sp.workerTurnAt["wk-long"] = t0
	sp.mu.Unlock()
	live := map[string]liveAgent{
		"wk-long": {Name: "wk-long", Pane: "w1:p1", Kind: "codex", Status: "working"},
	}

	watchdogCount := func() int {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		n := 0
		for _, tr := range sp.st.Triggers {
			if tr.From == "watchdog" {
				n++
			}
		}
		return n
	}

	// Seed baseline hash at t0.
	sp.watchdogAt(ctx, live, false, false, t0)
	if watchdogCount() != 0 {
		t.Fatalf("expected 0 alerts at t0")
	}

	// t0 + 11m: still below 12m.
	setNow(t0.Add(11 * time.Minute))
	sp.watchdogAt(ctx, live, false, false, t0.Add(11*time.Minute))
	if watchdogCount() != 0 {
		t.Fatalf("expected 0 alerts at 11m")
	}

	// t0 + 12m: Alert #1 fires.
	setNow(t0.Add(12 * time.Minute))
	sp.watchdogAt(ctx, live, false, false, t0.Add(12*time.Minute))
	if watchdogCount() != 1 {
		t.Fatalf("expected 1 alert at 12m, got %d", watchdogCount())
	}

	// t0 + 13m: minor screen twitch changes hash during the same long-running turn.
	mock.setPane("wk-long", "working", "Running batch stage A (heartbeat)...")
	setNow(t0.Add(13 * time.Minute))
	sp.watchdogAt(ctx, live, false, false, t0.Add(13*time.Minute))

	// t0 + 26m (13m after twitch, 14m after Alert #1): MUST NOT re-alert at 12m!
	setNow(t0.Add(26 * time.Minute))
	sp.watchdogAt(ctx, live, false, false, t0.Add(26*time.Minute))
	if watchdogCount() != 1 {
		t.Fatalf("backoff failed: fired second alert too early at +13m after twitch (count=%d)", watchdogCount())
	}

	// t0 + 42m (29m after twitch): still under 30m backoff.
	setNow(t0.Add(42 * time.Minute))
	sp.watchdogAt(ctx, live, false, false, t0.Add(42*time.Minute))
	if watchdogCount() != 1 {
		t.Fatalf("expected still 1 alert at +29m after twitch, got %d", watchdogCount())
	}

	// t0 + 43m (30m after twitch and 31m after Alert #1): Alert #2 fires!
	setNow(t0.Add(43 * time.Minute))
	sp.watchdogAt(ctx, live, false, false, t0.Add(43*time.Minute))
	if watchdogCount() != 2 {
		t.Fatalf("expected alert #2 at 30m backoff, got %d", watchdogCount())
	}

	// t0 + 44m: another screen twitch; next threshold is now 60m!
	mock.setPane("wk-long", "working", "Running batch stage B...")
	setNow(t0.Add(44 * time.Minute))
	sp.watchdogAt(ctx, live, false, false, t0.Add(44*time.Minute))

	// t0 + 80m (+36m after twitch): still quiet under 60m backoff.
	setNow(t0.Add(80 * time.Minute))
	sp.watchdogAt(ctx, live, false, false, t0.Add(80*time.Minute))
	if watchdogCount() != 2 {
		t.Fatalf("expected 2 alerts at +36m under 60m backoff, got %d", watchdogCount())
	}

	// t0 + 104m (+60m after twitch and +61m after Alert #2): Alert #3 fires!
	setNow(t0.Add(104 * time.Minute))
	sp.watchdogAt(ctx, live, false, false, t0.Add(104*time.Minute))
	if watchdogCount() != 3 {
		t.Fatalf("expected alert #3 at 60m backoff, got %d", watchdogCount())
	}

	// Worker calls Report -> resets backoff back to 12m for subsequent stall.
	if err := sp.Report("wk-long", "stage B complete, starting stage C"); err != nil {
		t.Fatalf("Report: %v", err)
	}
	tReset := t0.Add(105 * time.Minute)
	setNow(tReset)
	sp.watchdogAt(ctx, live, false, false, tReset)
	setNow(tReset.Add(12 * time.Minute))
	sp.watchdogAt(ctx, live, false, false, tReset.Add(12*time.Minute))
	if watchdogCount() != 4 {
		t.Fatalf("expected backoff reset to 12m after Report, got count=%d", watchdogCount())
	}
}

func TestDualTrackAndTypingAwareDebounce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("non-human events coalesce over 3.5s window and respect 6s cap", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)
		var clockMu sync.Mutex
		curNow := t0
		setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "agy", status: "idle", cwd: "/tmp", screen: "❯ "},
		})
		sp.routerDebounceDisabled = false
		sp.nowFn = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }

		sp.Ingest("worker", mainThread, "wk-a", "report from wk-a:\nstep 1 done", "", routerName, "wk-a")
		sp.tick(ctx)
		if mock.promptCount() != 0 {
			t.Fatalf("at t=0s background report must wait 3.5s, got %d prompts", mock.promptCount())
		}

		// At t=2.0s: second worker reports -> extends quiet window to 5.5s.
		setNow(t0.Add(2 * time.Second))
		sp.Ingest("worker", mainThread, "wk-b", "report from wk-b:\nstep 2 done", "", routerName, "wk-b")
		sp.tick(ctx)
		if mock.promptCount() != 0 {
			t.Fatalf("at t=2.0s coalescing background reports must stay held, got %d prompts", mock.promptCount())
		}

		// At t=4.0s (only 2.0s after wk-b): still held.
		setNow(t0.Add(4 * time.Second))
		sp.tick(ctx)
		if mock.promptCount() != 0 {
			t.Fatalf("at t=4.0s should still wait until t=5.5s, got %d prompts", mock.promptCount())
		}

		// At t=5.5s: both reports delivered together in 1 single router turn.
		setNow(t0.Add(5500 * time.Millisecond))
		sp.tick(ctx)
		if mock.promptCount() != 1 {
			t.Fatalf("at t=5.5s expected 1 coalesced router prompt, got %d", mock.promptCount())
		}
		_, prompt := mock.lastPrompt()
		if !strings.Contains(prompt, "step 1 done") || !strings.Contains(prompt, "step 2 done") {
			t.Fatalf("expected both worker reports in single prompt:\n%s", prompt)
		}

		// Burst cap check (pure): continuous 1s events cap at 6s.
		burst := []*Trigger{
			{ID: "b1", Source: "timer", At: t0},
			{ID: "b2", Source: "worker", At: t0.Add(2 * time.Second)},
			{ID: "b3", Source: "webhook:gh", At: t0.Add(4 * time.Second)},
			{ID: "b4", Source: "peer:sam", At: t0.Add(5500 * time.Millisecond)},
		}
		if w := routerDeliveryWait(burst, time.Time{}, t0.Add(5800*time.Millisecond)); w != 200*time.Millisecond {
			t.Fatalf("burst wait at 5.8s = %v, want 200ms (6s cap)", w)
		}
		if w := routerDeliveryWait(burst, time.Time{}, t0.Add(6*time.Second)); w != 0 {
			t.Fatalf("burst wait at 6.0s = %v, want 0", w)
		}
	})

	t.Run("option pick dispatches at 0ms and piggybacks queued background event", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 3, 15, 10, 0, 0, time.UTC)
		srv, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "agy", status: "idle", cwd: "/tmp", screen: "❯ "},
		})
		sp.routerDebounceDisabled = false
		sp.routerWakeCh = make(chan struct{}, 1)
		sp.nowFn = func() time.Time { return t0 }
		srv.token = "tok-debounce"
		mux := http.NewServeMux()
		srv.superRoutes(mux)

		// Seed a Collie option card and a freshly queued background report (at t0).
		sp.mu.Lock()
		optEntry := sp.addEntryReplyLocked("collie", mainThread, "选哪个方案？", "", "", nil, []string{"方案 A", "方案 B"}, false)
		sp.mu.Unlock()
		sp.Ingest("worker", mainThread, "wk-bg", "worker wk-bg finished a turn. Last message:\nprogress note", "", routerName, "wk-bg")

		// Click option button via POST /api/super/say with pick=true at the exact same instant t0.
		body, _ := json.Marshal(map[string]any{"text": "方案 A", "re": optEntry.ID, "pick": true})
		req := httptest.NewRequest(http.MethodPost, "/api/super/say", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok-debounce")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/super/say pick status = %d: %s", rec.Code, rec.Body.String())
		}

		// Option pick must also have poked routerWakeCh immediately.
		select {
		case <-sp.routerWakeCh:
		default:
			t.Fatal("option pick must signal routerWakeCh immediately for 0ms dispatch")
		}

		// Tick at exact t0 (0ms elapsed!) -> MUST deliver immediately and piggyback wk-bg.
		sp.tick(ctx)
		if mock.promptCount() != 1 {
			t.Fatalf("option pick must dispatch at 0ms, got %d prompts", mock.promptCount())
		}
		_, prompt := mock.lastPrompt()
		if !strings.Contains(prompt, "方案 A") || !strings.Contains(prompt, "progress note") {
			t.Fatalf("expected option pick + piggybacked background event in 1 prompt:\n%s", prompt)
		}
	})

	t.Run("Feishu external human messages coalesce text plus follow-up image in 1.8s window", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 3, 15, 20, 0, 0, time.UTC)
		var clockMu sync.Mutex
		curNow := t0
		setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "agy", status: "idle", cwd: "/tmp", screen: "❯ "},
		})
		sp.routerDebounceDisabled = false
		sp.nowFn = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }

		t1 := sp.Ingest("chat", mainThread, "feishu", "帮我看看这张图", "", routerName, "e1")
		t1.Channel = "feishu"
		sp.tick(ctx)
		if mock.promptCount() != 0 {
			t.Fatalf("Feishu msg at t=0s must wait 1.8s, got %d prompts", mock.promptCount())
		}

		// Follow-up image arrives at t=1.0s.
		setNow(t0.Add(1 * time.Second))
		t2 := sp.Ingest("chat", mainThread, "feishu", "附件：\n/tmp/shot.png", "", routerName, "e2")
		t2.Channel = "feishu"
		sp.tick(ctx)
		if mock.promptCount() != 0 {
			t.Fatalf("at t=1.0s Feishu follow-up must extend window to 2.8s, got %d prompts", mock.promptCount())
		}

		// At t=2.7s: still waiting 100ms.
		setNow(t0.Add(2700 * time.Millisecond))
		sp.tick(ctx)
		if mock.promptCount() != 0 {
			t.Fatalf("at t=2.7s Feishu burst should still wait 100ms, got %d prompts", mock.promptCount())
		}

		// At t=2.8s: both text and image delivered in 1 prompt!
		setNow(t0.Add(2800 * time.Millisecond))
		sp.tick(ctx)
		if mock.promptCount() != 1 {
			t.Fatalf("at t=2.8s expected 1 coalesced Feishu prompt, got %d", mock.promptCount())
		}
		_, prompt := mock.lastPrompt()
		if !strings.Contains(prompt, "帮我看看这张图") || !strings.Contains(prompt, "/tmp/shot.png") {
			t.Fatalf("expected Feishu text + image in single prompt:\n%s", prompt)
		}
	})

	t.Run("Web human message uses 1s window, extends while typing/uploading, dispatches on stop or 7s cap", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 3, 15, 30, 0, 0, time.UTC)
		var clockMu sync.Mutex
		curNow := t0
		setNow := func(ts time.Time) { clockMu.Lock(); curNow = ts; clockMu.Unlock() }

		srv, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: routerName, paneID: "w0:p0", wsID: "w0", kind: "agy", status: "idle", cwd: "/tmp", screen: "❯ "},
		})
		sp.routerDebounceDisabled = false
		sp.routerWakeCh = make(chan struct{}, 1)
		sp.nowFn = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return curNow }
		srv.token = "tok-web-typing"
		mux := http.NewServeMux()
		srv.superRoutes(mux)

		postJSON := func(path string, payload any) {
			t.Helper()
			b, _ := json.Marshal(payload)
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
			req.Header.Set("Authorization", "Bearer tok-web-typing")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("POST %s status=%d body=%s", path, rec.Code, rec.Body.String())
			}
		}

		// Pre-send typing active before message #1 -> /api/super/say MUST clear stale typing!
		postJSON("/api/super/typing", map[string]any{"active": true})
		postJSON("/api/super/say", map[string]any{"text": "先看下第一条"})

		setNow(t0.Add(600 * time.Millisecond))
		sp.tick(ctx)
		if mock.promptCount() != 0 {
			t.Fatalf("at 0.6s Web msg should wait for 1s window, got %d", mock.promptCount())
		}

		// User does NOT type again -> dispatches cleanly at 1.0s!
		setNow(t0.Add(1 * time.Second))
		sp.tick(ctx)
		if mock.promptCount() != 1 {
			t.Fatalf("at 1.0s with no active typing Web msg must dispatch, got %d", mock.promptCount())
		}

		// Reset router turn state for Case 2: active typing extends past 1s, then stop dispatches immediately.
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		t1 := t0.Add(10 * time.Second)
		setNow(t1)
		postJSON("/api/super/say", map[string]any{"text": "第一句"})

		// User starts typing follow-up at +0.4s -> extends window past 1.0s.
		setNow(t1.Add(400 * time.Millisecond))
		postJSON("/api/super/typing", map[string]any{"active": true})
		setNow(t1.Add(1500 * time.Millisecond))
		sp.tick(ctx)
		if mock.promptCount() != 1 {
			t.Fatalf("active typing must hold Web msg past 1s (prompts=%d)", mock.promptCount())
		}

		// User stops typing at +1.6s -> clears typing, wakes loop, dispatches immediately!
		// Drain any prior wake signal first.
		select {
		case <-sp.routerWakeCh:
		default:
		}
		setNow(t1.Add(1600 * time.Millisecond))
		postJSON("/api/super/typing", map[string]any{"active": false})
		select {
		case <-sp.routerWakeCh:
		default:
			t.Fatal("stopping typing with queued Web msg must poke routerWakeCh")
		}
		sp.tick(ctx)
		if mock.promptCount() != 2 {
			t.Fatalf("stopping typing must dispatch held Web msg immediately (prompts=%d)", mock.promptCount())
		}

		// Case 3: continuous typing/uploading hits hard 7s cap.
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.mu.Unlock()
		t2 := t0.Add(30 * time.Second)
		setNow(t2)
		postJSON("/api/super/say", map[string]any{"text": "持续上传测试"})
		for sec := 1; sec <= 6; sec++ {
			setNow(t2.Add(time.Duration(sec) * time.Second))
			postJSON("/api/super/typing", map[string]any{"active": true, "uploading": true})
			sp.tick(ctx)
			if mock.promptCount() != 2 {
				t.Fatalf("at +%ds while uploading, msg must still be held under 7s cap (prompts=%d)", sec, mock.promptCount())
			}
		}
		setNow(t2.Add(7 * time.Second))
		sp.tick(ctx)
		if mock.promptCount() != 3 {
			t.Fatalf("at +7s hard cap must force-dispatch even while uploading (prompts=%d)", mock.promptCount())
		}

		// Case 4: concurrent typing + tick race safety check.
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				sp.SetWebTyping(i%2 == 0)
			}
		}()
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				sp.tick(ctx)
			}
		}()
		wg.Wait()
	})
}

func TestFrontendSuperTypingSignalContract(t *testing.T) {
	t.Parallel()
	requireNode(t)

	appJS := string(web.AppJS())
	i18nJS, err := web.FS.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	script := `
const assert = require("assert");
const vm = require("vm");

function makeEl(id = "") {
  const listeners = new Map();
  const attrs = new Map();
  const classes = new Set();
  const el = {
    id, tagName: "DIV", value: "", innerHTML: "", textContent: "",
    hidden: false, disabled: false, scrollHeight: 40, scrollTop: 0, clientHeight: 400,
    dataset: {}, style: { setProperty() {}, removeProperty() {} }, className: "",
    classList: {
      add: (...cs) => cs.forEach((c) => classes.add(c)),
      remove: (...cs) => cs.forEach((c) => classes.delete(c)),
      toggle: (c, force) => { if (force === undefined) { classes.has(c) ? classes.delete(c) : classes.add(c); } else if (force) classes.add(c); else classes.delete(c); },
      contains: (c) => classes.has(c),
    },
    children: [], options: [], selectedOptions: [], parentElement: null, _qs: {},
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const a = listeners.get(type) || []; listeners.set(type, a.filter((x) => x !== fn)); },
    dispatch(type, ev = {}) {
      const event = { type, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath() { return [el]; }, target: el, ...ev };
      for (const fn of listeners.get(type) || []) fn(event);
      return event;
    },
    requestSubmit() { return el.dispatch("submit"); },
    querySelector(sel) { if (!el._qs[sel]) el._qs[sel] = makeEl(id + ":" + sel); return el._qs[sel]; },
    querySelectorAll: () => [],
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest: () => null, contains: () => false, append() {}, prepend() {}, remove() {}, after() {},
    focus() {}, blur() {}, click() {}, scrollIntoView() {},
    getBoundingClientRect: () => ({ top: 0, bottom: 40, left: 0, right: 300, width: 300, height: 40 }),
  };
  for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
  return el;
}

const bySel = new Map();
function getEl(sel) {
  if (!bySel.has(sel)) {
    const el = makeEl(sel);
    el.parentElement = makeEl(sel + ":parent");
    bySel.set(sel, el);
  }
  return bySel.get(sel);
}
for (const [fSel, iSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"]]) {
  const f = getEl(fSel);
  f._qs["textarea"] = getEl(iSel);
  f._qs[".send"] = makeEl(fSel + " .send");
  f._qs[".files"] = makeEl(fSel + " .files");
  f._qs[".attach"] = makeEl(fSel + " .attach");
  f._qs['input[type="file"]'] = makeEl(fSel + " input[type=file]");
}
getEl("#login").hidden = true;
getEl("#login-screen").hidden = true;

const fetchCalls = [];
const timers = [];
const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  hidden: false,
  createElement: (tag) => makeEl(tag),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => getEl(sel),
  querySelectorAll: () => [],
  addEventListener() {},
  removeEventListener() {},
  hasFocus: () => true,
};

const ctx = {
  console: { log() {}, info() {}, warn() {}, error() {} },
  document: doc,
  window: null,
  location: { hash: "#/collie", search: "", pathname: "/", origin: "http://127.0.0.1", hostname: "127.0.0.1" },
  history: { state: {}, replaceState() {}, back() {} },
  navigator: { userAgent: "NodeTest" },
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  MutationObserver: class { observe() {} disconnect() {} },
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  CSS: { escape: (s) => String(s), supports: () => false },
  URL: { createObjectURL: () => "blob:x", revokeObjectURL() {} },
  URLSearchParams,
  AbortController,
  AbortSignal,
  crypto: { randomUUID: () => "cid-1" },
  performance: { now: () => 0 },
  requestAnimationFrame: () => 0,
  cancelAnimationFrame() {},
  setTimeout: (fn, ms) => { const id = timers.length + 1; timers.push({ id, fn, ms, cleared: false }); return id; },
  clearTimeout: (id) => { const t = timers[id - 1]; if (t) t.cleared = true; },
  setInterval: () => 0,
  clearInterval() {},
  addEventListener() {},
  removeEventListener() {},
  dispatchEvent() {},
  Event,
  HTMLDialogElement: { prototype: {} },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  innerWidth: 1440,
  innerHeight: 900,
  fetch: async (url, init = {}) => {
    const u = String(url);
    fetchCalls.push({ url: u, method: init.method || "GET", body: init.body ? JSON.parse(init.body) : null, priority: init.priority, keepalive: !!init.keepalive });
    const ok = (obj) => ({ ok: true, status: 200, headers: { get: () => null }, text: async () => JSON.stringify(obj), json: async () => obj });
    if (u === "/api/super/say") return ok({ entry: "e1", trigger: "t1" });
    return ok({ ok: true });
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
assert.ok(appCode.includes(marker), "expected boot() tail in web/app.js");
const instrumented = appCode.replace(marker, "  booted = true; globalThis.__test = { sup, sendSuper };\n})();");
vm.runInNewContext(i18nCode, ctx);
vm.runInNewContext(instrumented, ctx);

const flush = () => new Promise((r) => setImmediate(r));
const settle = async (n = 6) => { for (let i = 0; i < n; i++) await flush(); };

(async () => {
  const superForm = getEl("#super-composer");
  const superInput = getEl("#super-input");
  fetchCalls.length = 0;

  // 1) Typing BEFORE any Web send emits ZERO /api/super/typing calls.
  superInput.value = "hello before send";
  superInput.dispatch("input");
  await settle();
  assert.equal(fetchCalls.filter((c) => c.url === "/api/super/typing").length, 0, "no typing heartbeat before first send");

  // 2) Option pick emits ZERO /api/super/typing calls and does not open coalesce window.
  await ctx.__test.sendSuper("方案 A", { entry: "e0", who: "Collie", text: "选哪个？" }, false, "cid-opt", { pick: true });
  await settle();
  superInput.value = "after pick";
  superInput.dispatch("input");
  await settle();
  assert.equal(fetchCalls.filter((c) => c.url === "/api/super/typing").length, 0, "option pick must not emit typing heartbeats");

  // 3) Submit Web message #1 -> sends /api/super/say, 0 typing calls yet.
  superInput.value = "第一条消息";
  superForm.requestSubmit();
  await settle();
  assert.equal(fetchCalls.filter((c) => c.url === "/api/super/say").length, 2, "expected option pick + message #1");
  assert.equal(fetchCalls.filter((c) => c.url === "/api/super/typing").length, 0, "no typing heartbeat on bare send");

  // 4) Follow-up keystroke within post-send window -> emits low-priority { active: true }.
  superInput.value = "补充一句";
  superInput.dispatch("input");
  await settle();
  const pings1 = fetchCalls.filter((c) => c.url === "/api/super/typing");
  assert.equal(pings1.length, 1, "expected 1 typing active ping right after follow-up keystroke");
  assert.deepEqual(pings1[0].body, { active: true });
  assert.equal(pings1[0].priority, "low", "typing heartbeat must use fetch priority: low");

  // Rapid second keystroke within throttle window -> must NOT spam another POST.
  superInput.value = "补充一句细节";
  superInput.dispatch("input");
  await settle();
  assert.equal(fetchCalls.filter((c) => c.url === "/api/super/typing").length, 1, "typing heartbeat must be throttled");

  // 5) Clearing follow-up box -> immediately sends { active: false } with keepalive + priority: low.
  superInput.value = "";
  superInput.dispatch("input");
  await settle();
  const pings2 = fetchCalls.filter((c) => c.url === "/api/super/typing");
  assert.equal(pings2.length, 2, "clearing follow-up draft must send immediate stop signal");
  assert.deepEqual(pings2[1].body, { active: false });
  assert.equal(pings2[1].priority, "low");
  assert.equal(pings2[1].keepalive, true);
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	tmp := t.TempDir()
	runner := filepath.Join(tmp, "check_typing.js")
	harness := "const i18nCode = " + mustJSONString(t, string(i18nJS)) + ";\n" +
		"const appCode = " + mustJSONString(t, appJS) + ";\n" + script
	if err := os.WriteFile(runner, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runNodeFile(t, "", runner); err != nil {
		t.Fatalf("frontend typing contract failed: %v\n%s", err, out)
	}
}

func mustJSONString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
