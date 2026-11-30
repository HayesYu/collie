package collie

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestClassifyRouterErrorCode(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		detail string
		want   string
	}{
		{"missing binary unix", `exec: "agy": executable file not found in $PATH`, "not_installed"},
		{"missing command shell", "bash: claude: command not found", "not_installed"},
		{"enoent", "open /usr/bin/codex: no such file or directory", "not_installed"},
		{"chinese not installed", "Collie 启动失败：本机没有安装 claude", "not_installed"},
		{"rate 429", "API error: HTTP 429 Too Many Requests, retry-after: 60", "rate"},
		{"rate limit words", "Antigravity 当前触发频率限制（rate limit）", "rate"},
		{"auth expired en", "401 Unauthorized: token expired, please reauth", "auth"},
		{"auth login zh", "Antigravity 登录态已过期，凭据失效，请重新登录", "auth"},
		{"auth 403", "403 Forbidden: permission denied", "auth"},
		{"quota", "quota exceeded: insufficient balance, billing required", "quota"},
		{"quota zh", "额度已用完，账户余额不足，请充值", "quota"},
		{"network refused", "dial tcp 127.0.0.1:443: connect: connection refused", "network"},
		{"network timeout", "context deadline exceeded: request timed out after 30s", "network"},
		{"network zh", "网络连接超时，无法连接到服务", "network"},
		{"launch failed", "startAgent failed: agent_not_ready after 2m", "launch_failed"},
		{"launch zh", "router 启动失败：无法启动 agent 进程", "launch_failed"},
		{"unknown", "something unexpected happened inside the CLI", "unknown"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := classifyRouterErrorCode(tc.detail); got != tc.want {
				t.Fatalf("classifyRouterErrorCode(%q) = %q, want %q", tc.detail, got, tc.want)
			}
		})
	}

	v := classifyRouterError("agy", "401 token expired", 2)
	if v.Code != "auth" || v.Kind != "agy" || v.Retries != 2 || v.At.IsZero() {
		t.Fatalf("classifyRouterError view wrong: %+v", v)
	}
	if v.Detail != "401 token expired" {
		t.Fatalf("detail = %q", v.Detail)
	}
	long := make([]rune, 2500)
	for i := range long {
		long[i] = 'x'
	}
	v = classifyRouterError("claude", string(long), 0)
	if r := []rune(v.Detail); len(r) > 2002 { // 2000 + ellipsis rune + space
		t.Fatalf("detail not clipped: %d runes", len(r))
	}
}

func TestOnbFastBin(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// Unique name so exec.LookPath cannot hit a real host CLI; the home-dir
	// fallback must still resolve the file we create.
	const binName = "onb-fast-bin-probe-xyz"
	binDir := dir + "/.local/bin"
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wantPath := binDir + "/" + binName
	if err := os.WriteFile(wantPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := onbFastBin(binName, dir); got != wantPath {
		t.Fatalf("fast bin = %q, want %q", got, wantPath)
	}
	if got := onbFastBin("does-not-exist-onb-xyz", dir); got != "" {
		t.Fatalf("missing bin = %q, want empty", got)
	}
}

func TestBuildOnboardingViewCatalog(t *testing.T) {
	t.Parallel()

	srv, sp := newHandoverTestSuper(t)
	srv.engineLookup = engineTestLookup("claude", "agy", "cursor-agent")
	srv.onbVersionProbe = func(bin, path string) string { return "vprobe-" + bin }
	sp.st.Settings.RouterKind = "antigravity"
	sp.st.Settings.RouterModel = "agy-model-x"
	sp.routerErr = classifyRouterError("antigravity", "401 Unauthorized: token expired", 2)

	// Fast aggregate (GET): injected lookup is honored; version probes do not run.
	view := buildOnboardingView(srv, false)
	if len(view.Clis) != 4 {
		t.Fatalf("clis len = %d, want 4", len(view.Clis))
	}
	wantIDs := []string{"claude", "codex", "antigravity", "cursor"}
	for i, wantID := range wantIDs {
		c := view.Clis[i]
		if c.ID != wantID {
			t.Fatalf("clis[%d].ID = %q, want %q", i, c.ID, wantID)
		}
	}
	byID := map[string]OnbCliView{}
	for _, c := range view.Clis {
		byID[c.ID] = c
	}
	claude := byID["claude"]
	if !claude.Installed || claude.Path != "/fake/bin/claude" || !claude.Router || !claude.Recommended {
		t.Fatalf("claude row wrong: %+v", claude)
	}
	if claude.InstallCmd != "npm i -g @anthropic-ai/claude-code" || claude.WebKind != "claude" || claude.Bin != "claude" {
		t.Fatalf("claude catalog fields wrong: %+v", claude)
	}
	codex := byID["codex"]
	if codex.Installed || codex.InstallCmd != "npm i -g @openai/codex" || codex.WebKind != "codex" {
		t.Fatalf("codex row wrong: %+v", codex)
	}
	agy := byID["antigravity"]
	if !agy.Installed || agy.Path != "/fake/bin/agy" || agy.WebKind != "antigravity" || agy.InstallCmd != "brew install antigravity-cli" {
		t.Fatalf("antigravity row wrong: %+v", agy)
	}
	cursor := byID["cursor"]
	if !cursor.Installed || cursor.Bin != "cursor-agent" || cursor.Router || cursor.WebKind != "" {
		t.Fatalf("cursor row wrong (must be a non-router bridge CLI): %+v", cursor)
	}
	if cursor.InstallCmd != "curl https://cursor.com/install -fsS | bash" {
		t.Fatalf("cursor install cmd wrong: %q", cursor.InstallCmd)
	}
	if claude.Version != "" || agy.Version != "" {
		t.Fatalf("fast GET must not probe versions: claude=%q agy=%q", claude.Version, agy.Version)
	}

	// Engines are the installed router subset in fixed web-kind order.
	if len(view.Engines) != 2 {
		t.Fatalf("engines = %#v, want claude + antigravity", view.Engines)
	}
	if view.Engines[0].Kind != "claude" || view.Engines[1].Kind != "antigravity" {
		t.Fatalf("engine order wrong: %+v", view.Engines)
	}
	if view.Current != "antigravity" || view.Model != "agy-model-x" {
		t.Fatalf("current/model = %q/%q", view.Current, view.Model)
	}
	if view.Error == nil || view.Error.Code != "auth" || view.Error.Retries != 2 || view.Error.Kind != "antigravity" {
		t.Fatalf("error view wrong: %+v", view.Error)
	}
	if view.ScannedAt.IsZero() {
		t.Fatal("scanned_at must be set")
	}

	// Full rescan pass runs version probes for installed rows only.
	full := buildOnboardingView(srv, true)
	fullByID := map[string]OnbCliView{}
	for _, c := range full.Clis {
		fullByID[c.ID] = c
	}
	if fullByID["claude"].Version != "vprobe-claude" {
		t.Fatalf("claude version = %q", fullByID["claude"].Version)
	}
	if fullByID["antigravity"].Version != "vprobe-agy" {
		t.Fatalf("agy version = %q", fullByID["antigravity"].Version)
	}
	if fullByID["cursor"].Version != "vprobe-cursor-agent" {
		t.Fatalf("cursor version = %q", fullByID["cursor"].Version)
	}
	if fullByID["codex"].Version != "" {
		t.Fatalf("missing codex must not get a version: %q", fullByID["codex"].Version)
	}
}

func TestSuperOnboardingEndpoints(t *testing.T) {
	t.Parallel()

	srv, sp := newHandoverTestSuper(t)
	srv.engineLookup = engineTestLookup("claude", "codex", "agy")
	srv.onbVersionProbe = func(bin, path string) string { return "ver-" + bin }
	sp.st.Settings.RouterKind = "claude"

	rec := engineSwitchRequest(t, srv, http.MethodGet, "/api/super/onboarding", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET onboarding status = %d body=%s", rec.Code, rec.Body.String())
	}
	var view OnboardingView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode onboarding: %v", err)
	}
	if len(view.Clis) != 4 || len(view.Engines) != 3 || view.Current != "claude" {
		t.Fatalf("aggregate shape wrong: clis=%d engines=%d current=%q", len(view.Clis), len(view.Engines), view.Current)
	}
	// JSON tag contract: error omitempty and nested code.
	raw := rec.Body.String()
	if !strings.Contains(raw, `"scanned_at"`) || !strings.Contains(raw, `"install_cmd"`) || !strings.Contains(raw, `"router"`) {
		t.Fatalf("onboarding JSON missing contract fields: %s", raw)
	}

	rec = engineSwitchRequest(t, srv, http.MethodPost, "/api/super/onboarding/detect", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST detect status = %d body=%s", rec.Code, rec.Body.String())
	}
	var detected OnboardingView
	if err := json.Unmarshal(rec.Body.Bytes(), &detected); err != nil {
		t.Fatalf("decode detect: %v", err)
	}
	if detected.Clis[0].Version != "ver-claude" {
		t.Fatalf("detect must include versions: %+v", detected.Clis[0])
	}

	// Auth is required: no token -> 401 from the shared auth wrapper.
	mux := http.NewServeMux()
	srv.superRoutes(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/super/onboarding", nil)
	recNoAuth := httptest.NewRecorder()
	mux.ServeHTTP(recNoAuth, req)
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated onboarding status = %d, want 401", recNoAuth.Code)
	}
}

func TestSuperSnapshotCarriesRouterError(t *testing.T) {
	t.Parallel()

	srv, sp := newHandoverTestSuper(t)
	sp.routerErr = classifyRouterError("codex", "429 rate limit exceeded", 3)

	rec := engineSwitchRequest(t, srv, http.MethodGet, "/api/super", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET super status = %d body=%s", rec.Code, rec.Body.String())
	}
	var snap struct {
		Router struct {
			Error *RouterErrorView `json:"error"`
		} `json:"router"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode super: %v", err)
	}
	if snap.Router.Error == nil || snap.Router.Error.Code != "rate" || snap.Router.Error.Retries != 3 {
		t.Fatalf("router.error not embedded: %+v", snap.Router.Error)
	}
}

func TestSwitchEngineClearsRouterError(t *testing.T) {
	t.Parallel()

	srv, sp := newHandoverTestSuper(t)
	srv.engineLookup = engineTestLookup("agy", "claude", "codex")
	sp.st.Settings.RouterKind = "antigravity"
	sp.routerErr = classifyRouterError("antigravity", "401 token expired", 1)

	rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
		`{"kind":"codex","model":"","confirm":true}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("switch status = %d body=%s", rec.Code, rec.Body.String())
	}
	sp.mu.Lock()
	errCleared := sp.routerErr == nil
	kind := sp.st.Settings.RouterKind
	sp.mu.Unlock()
	if !errCleared {
		t.Fatal("engine switch must clear sp.routerErr immediately")
	}
	if kind != "codex" {
		t.Fatalf("kind = %q, want codex", kind)
	}
	waitRouterFilesSettled(t, sp.dir)
}

func TestRestartRouterClearsRouterError(t *testing.T) {
	t.Parallel()

	srv, sp := newHandoverTestSuper(t)
	srv.engineLookup = engineTestLookup("claude")
	sp.st.Settings.RouterKind = "claude"
	sp.routerErr = classifyRouterError("claude", "launch failed: boom", 0)

	rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/restart", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("restart status = %d body=%s", rec.Code, rec.Body.String())
	}
	sp.mu.Lock()
	cleared := sp.routerErr == nil
	sp.mu.Unlock()
	if !cleared {
		t.Fatal("restart must clear sp.routerErr")
	}
}
