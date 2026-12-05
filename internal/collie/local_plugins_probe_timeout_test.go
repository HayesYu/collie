package collie

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func createTestPluginWithManifest(t *testing.T, collieDir string, mf LocalPluginManifest) string {
	t.Helper()
	dir := filepath.Join(collieDir, "plugins", mf.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir plugin %s: %v", mf.ID, err)
	}
	raw, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest %s: %v", mf.ID, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), raw, 0o644); err != nil {
		t.Fatalf("write manifest %s: %v", mf.ID, err)
	}
	return dir
}

func waitForPluginFlightDone(t *testing.T, mgr *LocalPluginManager, id string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mgr.mu.Lock()
		fl := mgr.probeFlights[id]
		mgr.mu.Unlock()
		if fl == nil {
			return
		}
		select {
		case <-fl.done:
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatalf("timed out waiting for probe flight %q to finish", id)
}

func TestLocalPluginStatusTimeoutManifestAndRunProbe(t *testing.T) {
	t.Parallel()

	// 1) Pure effectiveStatusTimeout fallback & upper-bound clamping.
	cases := []struct {
		name string
		mf   *LocalPluginManifest
		want time.Duration
	}{
		{"nil manifest", nil, localPluginStatusTimeout},
		{"omitted zero", &LocalPluginManifest{}, localPluginStatusTimeout},
		{"negative invalid", &LocalPluginManifest{StatusTimeoutSec: -5}, localPluginStatusTimeout},
		{"valid 1s", &LocalPluginManifest{StatusTimeoutSec: 1}, 1 * time.Second},
		{"valid 8s", &LocalPluginManifest{StatusTimeoutSec: 8}, 8 * time.Second},
		{"valid max 15s", &LocalPluginManifest{StatusTimeoutSec: 15}, 15 * time.Second},
		{"above max clamped", &LocalPluginManifest{StatusTimeoutSec: 45}, 15 * time.Second},
	}
	for _, tc := range cases {
		if got := effectiveStatusTimeout(tc.mf); got != tc.want {
			t.Fatalf("%s: effectiveStatusTimeout = %v, want %v", tc.name, got, tc.want)
		}
	}

	// 2) Manifest file parsing, normalization, clamping, and strict validate recognition.
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")

	manifestCases := []struct {
		id      string
		rawSec  string // JSON fragment or "" to omit
		wantSec int
		wantDur time.Duration
	}{
		{"t-omit", "", 0, 5 * time.Second},
		{"t-zero", `"status_timeout_sec": 0,`, 0, 5 * time.Second},
		{"t-neg", `"status_timeout_sec": -7,`, 0, 5 * time.Second},
		{"t-custom", `"status_timeout_sec": 9,`, 9, 9 * time.Second},
		{"t-clamp", `"status_timeout_sec": 99,`, 15, 15 * time.Second},
	}
	for _, tc := range manifestCases {
		dir := filepath.Join(collieDir, "plugins", tc.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		raw := `{
  "id": "` + tc.id + `",
  "name": "Plugin ` + tc.id + `",
  "description": "Timeout test plugin",
  "kind": "service",
  "version": "1.0.0",
  ` + tc.rawSec + `
  "status_cmd": ["/bin/true"]
}`
		mfPath := filepath.Join(dir, "plugin.json")
		if err := os.WriteFile(mfPath, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		mf, permErr, err := loadLocalPluginManifestFile(mfPath, tc.id)
		if err != nil || permErr != "" {
			t.Fatalf("%s: loadLocalPluginManifestFile err=%v permErr=%q", tc.id, err, permErr)
		}
		if mf.StatusTimeoutSec != tc.wantSec {
			t.Fatalf("%s: StatusTimeoutSec = %d, want %d", tc.id, mf.StatusTimeoutSec, tc.wantSec)
		}
		if got := effectiveStatusTimeout(&mf); got != tc.wantDur {
			t.Fatalf("%s: effectiveStatusTimeout = %v, want %v", tc.id, got, tc.wantDur)
		}
		if tc.id == "t-custom" {
			valRes, err := ValidatePluginDir(dir, collieDir, home, true)
			if err != nil || len(valRes) != 1 || !valRes[0].Valid {
				t.Fatalf("ValidatePluginDir strict failed for status_timeout_sec: err=%v res=%+v", err, valRes)
			}
			for _, chk := range valRes[0].Checks {
				if chk.Name == "unknown_fields" {
					t.Fatalf("status_timeout_sec flagged as unknown field: %+v", chk)
				}
			}
		}
	}

	if runtime.GOOS == "windows" {
		return
	}

	// 3) Real runProbe honors manifest status_timeout_sec and distinguishes explicit JSON errors.
	t.Run("runProbe_honors_manifest_timeout", func(t *testing.T) {
		t.Parallel()
		subHome := t.TempDir()
		subCollie := filepath.Join(subHome, ".collie")
		subMgr := newLocalPluginManager(subCollie, subHome, nil, nil, nil)
		t.Cleanup(func() { subMgr.Stop(2 * time.Second) })

		dir := createTestPluginWithManifest(t, subCollie, LocalPluginManifest{
			ID:               "slow-1s",
			Name:             "Slow 1s",
			Description:      "Exceeds 1s status timeout",
			Kind:             "service",
			Version:          "1.0.0",
			StatusCmd:        []string{"${PLUGIN_DIR}/status.sh"},
			StatusTimeoutSec: 1,
		})
		writeTestExecutable(t, filepath.Join(dir, "status.sh"), "#!/bin/sh\nsleep 3\necho '{\"state\":\"running\"}'\n")

		it, err := subMgr.findByID("slow-1s")
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		probe := subMgr.runProbe(context.Background(), it)
		elapsed := time.Since(start)
		if elapsed > 2800*time.Millisecond {
			t.Fatalf("runProbe took %v with status_timeout_sec=1 (expected ~1s, not default 5s)", elapsed)
		}
		if probe.state != "error" || !probe.timedOut || probe.hasExplicitErrJSON {
			t.Fatalf("unexpected timeout probe: %+v", probe)
		}
		if !isTransientTimeoutProbe(probe) {
			t.Fatalf("expected transient timeout probe, got %+v", probe)
		}
	})

	t.Run("runProbe_explicit_error_json_not_transient", func(t *testing.T) {
		t.Parallel()
		subHome := t.TempDir()
		subCollie := filepath.Join(subHome, ".collie")
		subMgr := newLocalPluginManager(subCollie, subHome, nil, nil, nil)
		t.Cleanup(func() { subMgr.Stop(2 * time.Second) })

		dir := createTestPluginWithManifest(t, subCollie, LocalPluginManifest{
			ID:               "err-json-hang",
			Name:             "Err JSON Hang",
			Description:      "Outputs explicit business error JSON before hanging",
			Kind:             "service",
			Version:          "1.0.0",
			StatusCmd:        []string{"${PLUGIN_DIR}/status.sh"},
			StatusTimeoutSec: 1,
		})
		writeTestExecutable(t, filepath.Join(dir, "status.sh"), "#!/bin/sh\nprintf '{\"state\":\"error\",\"error\":\"invalid token\"}\\n'\nsleep 3\n")

		it, err := subMgr.findByID("err-json-hang")
		if err != nil {
			t.Fatal(err)
		}
		probe := subMgr.runProbe(context.Background(), it)
		if probe.state != "error" || !probe.timedOut || !probe.hasExplicitErrJSON {
			t.Fatalf("expected timedOut+hasExplicitErrJSON, got %+v", probe)
		}
		if isTransientTimeoutProbe(probe) {
			t.Fatalf("explicit business error JSON must NOT be classified as transient timeout: %+v", probe)
		}
	})
}

func TestLocalPluginProbeFlightDeadlineStartsAfterSemaphore(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	createTestPluginWithManifest(t, collieDir, LocalPluginManifest{
		ID:               "holder",
		Name:             "Holder",
		Description:      "Holds probe semaphore",
		Kind:             "service",
		Version:          "1.0.0",
		StatusCmd:        []string{"/bin/true"},
		StatusTimeoutSec: 1,
	})
	createTestPluginWithManifest(t, collieDir, LocalPluginManifest{
		ID:               "waiter",
		Name:             "Waiter",
		Description:      "Waits on semaphore then expects full custom timeout",
		Kind:             "service",
		Version:          "1.0.0",
		StatusCmd:        []string{"/bin/true"},
		StatusTimeoutSec: 12,
	})

	mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
	mgr.probeSem = make(chan struct{}, 1)
	t.Cleanup(func() { mgr.Stop(2 * time.Second) })

	holderEntered := make(chan struct{})
	holderRelease := make(chan struct{})
	var waiterRemaining time.Duration
	var waiterCtxErr error
	var mu sync.Mutex

	mgr.runProbeFn = func(ctx context.Context, it *discoveredLocalPlugin) cachedPluginProbe {
		if it.id == "holder" {
			close(holderEntered)
			<-holderRelease
			return cachedPluginProbe{state: "connected", rawState: "running", enabled: true, summary: "holder-ok"}
		}
		dl, ok := ctx.Deadline()
		mu.Lock()
		waiterCtxErr = ctx.Err()
		if ok {
			waiterRemaining = time.Until(dl)
		}
		mu.Unlock()
		return cachedPluginProbe{state: "connected", rawState: "running", enabled: true, summary: "waiter-ok"}
	}

	itHolder, err := mgr.findByID("holder")
	if err != nil {
		t.Fatal(err)
	}
	itWaiter, err := mgr.findByID("waiter")
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = mgr.probeOne(context.Background(), itHolder, true)
	}()
	select {
	case <-holderEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("holder never entered runProbeFn")
	}

	// Start waiter while probeSem (cap 1) is occupied by holder, then keep holder
	// occupied for 600ms so any pre-semaphore deadline would be noticeably eroded.
	var waiterRes cachedPluginProbe
	go func() {
		defer wg.Done()
		waiterRes = mgr.probeOne(context.Background(), itWaiter, true)
	}()
	time.Sleep(600 * time.Millisecond)
	close(holderRelease)
	wg.Wait()

	if waiterRes.state != "connected" || waiterRes.summary != "waiter-ok" {
		t.Fatalf("waiter probe failed: %+v", waiterRes)
	}
	mu.Lock()
	rem := waiterRemaining
	cerr := waiterCtxErr
	mu.Unlock()
	if cerr != nil {
		t.Fatalf("waiter probeCtx already errored upon entering runProbeFn: %v", cerr)
	}
	// status_timeout_sec=12 + 2s grace = 14s. Since deadline starts AFTER semaphore
	// acquisition, remaining budget should be close to 14s (certainly > 13.5s).
	if rem < 13500*time.Millisecond {
		t.Fatalf("waiter probeCtx remaining deadline = %v, want >= 13.5s (deadline must start after probeSem and honor status_timeout_sec=12)", rem)
	}
}

func TestLocalPluginProbeSWRTransientTimeoutTolerance(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	createMinimalTestPlugin(t, collieDir, "alpha")

	var onChangeCount atomic.Int32
	mgr := newLocalPluginManager(collieDir, home, nil, nil, func() {
		onChangeCount.Add(1)
	})
	mgr.probeTTL = 30 * time.Millisecond
	t.Cleanup(func() { mgr.Stop(2 * time.Second) })

	var (
		mu   sync.Mutex
		next cachedPluginProbe
	)
	setNext := func(p cachedPluginProbe) {
		mu.Lock()
		next = p
		mu.Unlock()
	}
	mgr.runProbeFn = func(_ context.Context, _ *discoveredLocalPlugin) cachedPluginProbe {
		mu.Lock()
		p := next
		mu.Unlock()
		return p
	}

	// 1) Initial healthy connected cache.
	setNext(cachedPluginProbe{state: "connected", rawState: "running", enabled: true, summary: "healthy-v1"})
	r0 := mgr.List(context.Background(), false)
	if len(r0.Plugins) != 1 || r0.Plugins[0].State != "connected" || r0.Plugins[0].Summary != "healthy-v1" {
		t.Fatalf("initial List = %+v", r0)
	}
	changesAfterInit := onChangeCount.Load()

	// 2) First SWR transient timeout keeps healthy connected cache and increments streak to 1.
	time.Sleep(40 * time.Millisecond)
	setNext(cachedPluginProbe{
		state:    "error",
		rawState: "error",
		enabled:  true,
		summary:  "command timed out after 5s",
		errMsg:   "command timed out after 5s",
		timedOut: true,
	})
	_ = mgr.List(context.Background(), false)
	waitForPluginFlightDone(t, mgr, "alpha")

	r1 := mgr.List(context.Background(), false)
	if len(r1.Plugins) != 1 || r1.Plugins[0].State != "connected" || r1.Plugins[0].Summary != "healthy-v1" {
		t.Fatalf("after 1st transient timeout expected preserved healthy-v1/connected, got %+v", r1)
	}
	if onChangeCount.Load() != changesAfterInit {
		t.Fatalf("1st transient timeout must not emit state-change notification")
	}
	mgr.mu.Lock()
	streak1 := mgr.probeCache["alpha"].consecutiveTimeouts
	mgr.mu.Unlock()
	if streak1 != 1 {
		t.Fatalf("consecutiveTimeouts after 1st timeout = %d, want 1", streak1)
	}

	// 3) Next SWR succeeds -> resets consecutiveTimeouts back to 0.
	time.Sleep(40 * time.Millisecond)
	setNext(cachedPluginProbe{state: "connected", rawState: "running", enabled: true, summary: "healthy-v2"})
	_ = mgr.List(context.Background(), false)
	waitForPluginFlightDone(t, mgr, "alpha")

	r2 := mgr.List(context.Background(), false)
	if len(r2.Plugins) != 1 || r2.Plugins[0].State != "connected" || r2.Plugins[0].Summary != "healthy-v2" {
		t.Fatalf("after recovery expected healthy-v2/connected, got %+v", r2)
	}
	mgr.mu.Lock()
	streakRecovered := mgr.probeCache["alpha"].consecutiveTimeouts
	mgr.mu.Unlock()
	if streakRecovered != 0 {
		t.Fatalf("consecutiveTimeouts after recovery = %d, want 0", streakRecovered)
	}

	// 4) Isolated timeout after recovery is tolerated again (streak=1), then 2nd consecutive
	// timeout crosses threshold (2) and switches cached state to error.
	time.Sleep(40 * time.Millisecond)
	setNext(cachedPluginProbe{
		state:    "error",
		rawState: "error",
		enabled:  true,
		summary:  "command timed out after 5s",
		errMsg:   "command timed out after 5s",
		timedOut: true,
	})
	_ = mgr.List(context.Background(), false)
	waitForPluginFlightDone(t, mgr, "alpha")

	r3 := mgr.List(context.Background(), false)
	if len(r3.Plugins) != 1 || r3.Plugins[0].State != "connected" || r3.Plugins[0].Summary != "healthy-v2" {
		t.Fatalf("1st timeout after recovery should still preserve healthy-v2, got %+v", r3)
	}

	time.Sleep(40 * time.Millisecond)
	_ = mgr.List(context.Background(), false)
	waitForPluginFlightDone(t, mgr, "alpha")

	r4 := mgr.List(context.Background(), false)
	if len(r4.Plugins) != 1 || r4.Plugins[0].State != "error" || !strings.Contains(r4.Plugins[0].Error, "timed out") {
		t.Fatalf("2nd consecutive transient timeout must switch to error, got %+v", r4)
	}
	if sum := mgr.Summary(); sum.Error != 1 || sum.Running != 0 {
		t.Fatalf("Summary after 2nd timeout = %+v, want Error=1 Running=0", sum)
	}
	if onChangeCount.Load() <= changesAfterInit {
		t.Fatalf("expected onChange notification when 2nd consecutive timeout switched state to error")
	}

	// 5) Explicit business error JSON must switch to error immediately (even when timedOut=true).
	setNext(cachedPluginProbe{state: "connected", rawState: "running", enabled: true, summary: "healthy-v3"})
	_ = mgr.List(context.Background(), true)

	time.Sleep(40 * time.Millisecond)
	setNext(cachedPluginProbe{
		state:              "error",
		rawState:           "error",
		enabled:            true,
		summary:            "auth rejected",
		errMsg:             "auth rejected",
		timedOut:           true,
		hasExplicitErrJSON: true,
	})
	_ = mgr.List(context.Background(), false)
	waitForPluginFlightDone(t, mgr, "alpha")

	r5 := mgr.List(context.Background(), false)
	if len(r5.Plugins) != 1 || r5.Plugins[0].State != "error" || r5.Plugins[0].Error != "auth rejected" {
		t.Fatalf("explicit business error JSON must not be suppressed on 1st SWR failure, got %+v", r5)
	}
}

func TestLocalPluginForceRefreshTimeoutRetry(t *testing.T) {
	t.Parallel()

	t.Run("action_check_retries_once_and_recovers", func(t *testing.T) {
		t.Parallel()
		home := t.TempDir()
		collieDir := filepath.Join(home, ".collie")
		createMinimalTestPlugin(t, collieDir, "flaky")

		mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
		mgr.probeRetryBackoff = 10 * time.Millisecond
		t.Cleanup(func() { mgr.Stop(2 * time.Second) })

		var calls atomic.Int32
		mgr.runProbeFn = func(ctx context.Context, _ *discoveredLocalPlugin) cachedPluginProbe {
			if ctx.Err() != nil {
				t.Errorf("attempt received already-expired context: %v", ctx.Err())
			}
			n := calls.Add(1)
			if n == 1 {
				return cachedPluginProbe{
					state:    "error",
					rawState: "error",
					enabled:  true,
					summary:  "command timed out after 5s",
					errMsg:   "command timed out after 5s",
					timedOut: true,
				}
			}
			return cachedPluginProbe{
				state:    "connected",
				rawState: "running",
				enabled:  true,
				summary:  "recovered-on-retry",
			}
		}

		view, _, err := mgr.Action(context.Background(), "flaky", "check")
		if err != nil {
			t.Fatalf("Action(check) error = %v", err)
		}
		if got := calls.Load(); got != 2 {
			t.Fatalf("Action(check) probe attempts = %d, want 2", got)
		}
		if view.State != "connected" || view.Summary != "recovered-on-retry" {
			t.Fatalf("Action(check) view = %+v, want connected/recovered-on-retry", view)
		}
	})

	t.Run("force_refresh_still_timeout_reports_error", func(t *testing.T) {
		t.Parallel()
		home := t.TempDir()
		collieDir := filepath.Join(home, ".collie")
		createMinimalTestPlugin(t, collieDir, "stuck")

		mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
		mgr.probeRetryBackoff = 10 * time.Millisecond
		t.Cleanup(func() { mgr.Stop(2 * time.Second) })

		var mode atomic.Int32 // 0 = healthy, 1 = always timeout
		var calls atomic.Int32
		mgr.runProbeFn = func(_ context.Context, _ *discoveredLocalPlugin) cachedPluginProbe {
			calls.Add(1)
			if mode.Load() == 0 {
				return cachedPluginProbe{state: "connected", rawState: "running", enabled: true, summary: "initial-ok"}
			}
			return cachedPluginProbe{
				state:    "error",
				rawState: "error",
				enabled:  true,
				summary:  "command timed out after 5s",
				errMsg:   "command timed out after 5s",
				timedOut: true,
			}
		}

		// Seed healthy cache first.
		initResp := mgr.List(context.Background(), false)
		if len(initResp.Plugins) != 1 || initResp.Plugins[0].State != "connected" {
			t.Fatalf("seed List = %+v", initResp)
		}

		// Manual force refresh: must retry once (2 total calls) and report error when retry also times out.
		mode.Store(1)
		before := calls.Load()
		resp := mgr.List(context.Background(), true)
		if got := calls.Load() - before; got != 2 {
			t.Fatalf("List(refresh=true) timeout attempts = %d, want 2", got)
		}
		if len(resp.Plugins) != 1 || resp.Plugins[0].State != "error" {
			t.Fatalf("List(refresh=true) after double timeout = %+v, want error", resp)
		}
	})

	t.Run("force_refresh_does_not_retry_explicit_error_json", func(t *testing.T) {
		t.Parallel()
		home := t.TempDir()
		collieDir := filepath.Join(home, ".collie")
		createMinimalTestPlugin(t, collieDir, "biz-err")

		mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
		mgr.probeRetryBackoff = 10 * time.Millisecond
		t.Cleanup(func() { mgr.Stop(2 * time.Second) })

		var calls atomic.Int32
		mgr.runProbeFn = func(_ context.Context, _ *discoveredLocalPlugin) cachedPluginProbe {
			calls.Add(1)
			return cachedPluginProbe{
				state:              "error",
				rawState:           "error",
				enabled:            true,
				summary:            "quota exhausted",
				errMsg:             "quota exhausted",
				timedOut:           true,
				hasExplicitErrJSON: true,
			}
		}

		view, _, err := mgr.Action(context.Background(), "biz-err", "check")
		if err != nil {
			t.Fatalf("Action(check) error = %v", err)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("explicit business error JSON triggered %d calls, want 1 (no retry)", got)
		}
		if view.State != "error" || view.Error != "quota exhausted" {
			t.Fatalf("unexpected view: %+v", view)
		}
	})
}

func TestIntegrationsErrorStylesUseSemanticDangerNotAccent(t *testing.T) {
	t.Parallel()
	mustRead := func(rel ...string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, rel...)...))
		if err != nil {
			t.Fatalf("read %v: %v", rel, err)
		}
		return string(b)
	}

	intCSS := mustRead("web", "css", "04-integrations-peers.css")
	tokensCSS := mustRead("web", "css", "00-tokens-layout.css")
	demoCSS := mustRead("docs", "demo", "app.css")

	// Extract every rule block for a selector and assert semantic danger tokens
	// instead of theme accent tokens (--attn / --attn-soft).
	checkRule := func(fileName, src, selector string, wantSubstrings []string) {
		t.Helper()
		re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(selector) + `\s*\{([^}]*)\}`)
		m := re.FindStringSubmatch(src)
		if len(m) < 2 {
			t.Fatalf("%s: selector %q rule not found", fileName, selector)
		}
		body := m[1]
		if strings.Contains(body, "--attn") {
			t.Fatalf("%s: selector %q still references theme accent token (--attn): %s", fileName, selector, strings.TrimSpace(body))
		}
		for _, want := range wantSubstrings {
			if !strings.Contains(body, want) {
				t.Fatalf("%s: selector %q missing %q in rule body: %s", fileName, selector, want, strings.TrimSpace(body))
			}
		}
	}

	for _, pair := range [][2]string{
		{"web/css/04-integrations-peers.css", intCSS},
		{"docs/demo/app.css", demoCSS},
	} {
		checkRule(pair[0], pair[1], ".sdot.error", []string{"var(--danger)"})
		checkRule(pair[0], pair[1], ".int-card.is-error", []string{"var(--danger)"})
		checkRule(pair[0], pair[1], ".int-status.is-error .int-state-lbl", []string{"var(--danger)"})
		checkRule(pair[0], pair[1], ".int-card.is-error .int-act", []string{"var(--danger)"})
		checkRule(pair[0], pair[1], ".int-modal-alert", []string{"var(--danger)", "var(--danger-soft)"})
		checkRule(pair[0], pair[1], ".int-modal-alert strong", []string{"var(--danger)"})
	}

	// Verify pine theme overrides --attn to green while leaving --danger red in :root.
	pineRe := regexp.MustCompile(`(?s):root\[data-accent="pine"\]\s*\{([^}]*)\}`)
	pineMatch := pineRe.FindStringSubmatch(tokensCSS)
	if len(pineMatch) < 2 {
		t.Fatal("web/css/00-tokens-layout.css missing :root[data-accent=\"pine\"] block")
	}
	if strings.Contains(pineMatch[1], "--danger") {
		t.Fatalf("pine accent preset must not override semantic --danger token: %s", pineMatch[1])
	}
	if !strings.Contains(tokensCSS, "--danger: #b42318;") || !strings.Contains(tokensCSS, "--danger-soft: #fdf3f2;") {
		t.Fatal("00-tokens-layout.css missing semantic red --danger / --danger-soft root definitions")
	}
}
