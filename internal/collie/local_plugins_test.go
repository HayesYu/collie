package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestPluginServer(t *testing.T) (*Server, string, string) {
	t.Helper()
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	if err := os.MkdirAll(collieDir, 0o700); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		token:   "test-token",
		home:    home,
		dataDir: collieDir,
	}
	sp, err := newSuper(s, collieDir)
	if err != nil {
		t.Fatalf("newSuper: %v", err)
	}
	t.Cleanup(func() {
		if sp.db != nil {
			_ = sp.db.Close()
		}
	})
	s.sup = sp
	return s, home, collieDir
}

func doPluginReq(t *testing.T, handler http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Authorization", "Bearer test-token")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func writeTestExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestLocalPluginManifestValidation(t *testing.T) {
	t.Parallel()

	minVal := 1.0
	maxVal := 120.0
	valid := LocalPluginManifest{
		ID:          "custom-chat-bridge",
		Name:        "Custom Chat Bridge",
		Description: "Polls local channels and forwards matched commands.",
		Kind:        "service",
		Version:     "0.4.2",
		Icon:        "chat",
		StatusCmd:   []string{"${PLUGIN_DIR}/bin/ctl", "status", "--json"},
		StartCmd:    []string{"${PLUGIN_DIR}/bin/ctl", "start"},
		StopCmd:     []string{"${PLUGIN_DIR}/bin/ctl", "stop"},
		Logs:        &LocalPluginLogsSpec{Type: "file", Path: "${PLUGIN_DIR}/bridge.log", TailLines: 120},
		ConfigSchema: []LocalPluginField{
			{Key: "poll_interval_sec", Label: "Poll interval", Type: "number", Min: &minVal, Max: &maxVal, Default: 3},
			{Key: "webhook_secret", Label: "Secret", Type: "secret", Env: "CHAT_SECRET", Target: "config"},
		},
	}
	if err := validateLocalPluginManifest(&valid, "custom-chat-bridge"); err != nil {
		t.Fatalf("expected valid manifest, got error: %v", err)
	}
	if valid.ConfigSchema[1].Target != "" {
		t.Fatalf("secret field target must be forced empty, got %q", valid.ConfigSchema[1].Target)
	}

	badCases := []struct {
		name string
		mod  func(m *LocalPluginManifest)
		want string
	}{
		{"reserved id", func(m *LocalPluginManifest) { m.ID = "github" }, "reserved"},
		{"invalid id chars", func(m *LocalPluginManifest) { m.ID = "../evil" }, "invalid plugin id"},
		{"invalid kind", func(m *LocalPluginManifest) { m.Kind = "daemon" }, "invalid kind"},
		{"invalid version", func(m *LocalPluginManifest) { m.Version = "latest" }, "invalid version"},
		{"shell metachar in argv0", func(m *LocalPluginManifest) { m.StartCmd = []string{"sh -c evil"} }, "forbidden shell"},
		{"unknown var in argv0", func(m *LocalPluginManifest) { m.StartCmd = []string{"${EVIL}/bin"} }, "forbidden shell"},
		{"newline injection in arg", func(m *LocalPluginManifest) { m.StatusCmd = []string{"echo", "ok\nrm -rf /"} }, "control character"},
		{"path traversal config_file", func(m *LocalPluginManifest) { m.ConfigFile = "../../etc/passwd" }, "path traversal"},
		{"path traversal provider_file", func(m *LocalPluginManifest) { m.ProviderFile = "../providers/x.json" }, "path traversal"},
		{"path traversal logs path", func(m *LocalPluginManifest) { m.Logs = &LocalPluginLogsSpec{Type: "file", Path: "../../../etc/shadow"} }, "path traversal"},
		{"select without options", func(m *LocalPluginManifest) {
			m.ConfigSchema = []LocalPluginField{{Key: "mode", Label: "Mode", Type: "select"}}
		}, "requires options"},
		{"bad secret env", func(m *LocalPluginManifest) {
			m.ConfigSchema = []LocalPluginField{{Key: "tok", Label: "Token", Type: "secret", Env: "BAD-ENV"}}
		}, "invalid env"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			cp := valid
			cp.ConfigSchema = append([]LocalPluginField(nil), valid.ConfigSchema...)
			tc.mod(&cp)
			err := validateLocalPluginManifest(&cp, "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestLocalPluginSecurityGuards(t *testing.T) {
	t.Parallel()
	s, home, collieDir := newTestPluginServer(t)
	h := s.Routes()

	// 1) Source URL validation rejects http://, file://, ext::, flag injection, relative paths.
	badSources := []string{
		"http://example.com/repo.git",
		"file:///tmp/repo",
		"ext::sh -c touch% /tmp/pwn",
		"git://example.com/repo.git",
		"--upload-pack=evil",
		"relative/path/without/root",
		"/nonexistent/path/for/test",
	}
	for _, src := range badSources {
		rec := doPluginReq(t, h, "POST", "/api/super/plugins/install/preview", map[string]any{"source": src})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("source %q: expected 400, got %d (%s)", src, rec.Code, rec.Body.String())
		}
	}

	// 2) Group/world-writable plugin.json refuses command execution and surfaces chmod go-w error.
	plugDir := filepath.Join(collieDir, "plugins", "unsafe-perm")
	if err := os.MkdirAll(plugDir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(home, "should-not-exist")
	ctl := filepath.Join(plugDir, "ctl.sh")
	writeTestExecutable(t, ctl, "#!/bin/sh\ntouch "+marker+"\nexit 0\n")
	mfPath := filepath.Join(plugDir, "plugin.json")
	mfBytes := []byte(`{
		"id": "unsafe-perm",
		"name": "Unsafe Perm",
		"description": "Plugin with world-writable manifest",
		"kind": "service",
		"version": "0.1.0",
		"status_cmd": ["${PLUGIN_DIR}/ctl.sh"],
		"start_cmd": ["${PLUGIN_DIR}/ctl.sh"]
	}`)
	if err := os.WriteFile(mfPath, mfBytes, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(mfPath, 0o666); err != nil {
		t.Fatal(err)
	}

	rec := doPluginReq(t, h, "GET", "/api/super/plugins?refresh=1", nil)
	if rec.Code != 200 {
		t.Fatalf("list status %d: %s", rec.Code, rec.Body.String())
	}
	var listResp LocalPluginsListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Plugins) != 1 || listResp.Plugins[0].State != "error" || !strings.Contains(listResp.Plugins[0].Error, "chmod go-w") {
		t.Fatalf("expected chmod go-w error state, got %+v", listResp.Plugins)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("status_cmd must NOT execute when plugin.json is world-writable")
	}
	actRec := doPluginReq(t, h, "POST", "/api/super/plugins/unsafe-perm/action", map[string]any{"action": "start"})
	if actRec.Code != http.StatusBadRequest {
		t.Fatalf("action on world-writable plugin: expected 400, got %d (%s)", actRec.Code, actRec.Body.String())
	}

	// 3) Redaction scrubs registered secrets, Bearer tokens, key=value secrets, and PEM keys.
	if err := s.sup.secrets.Update("plugin:demo", map[string]string{"tok": "super_secret_registered_value_99"}); err != nil {
		t.Fatal(err)
	}
	raw := "ok super_secret_registered_value_99 Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.abcdef token=my_inline_tok_123 -----BEGIN RSA PRIVATE KEY-----\nMIIE...\n-----END RSA PRIVATE KEY-----"
	redacted := redactPluginText(s.sup.secrets, raw)
	for _, leaked := range []string{"super_secret_registered_value_99", "eyJhbGciOiJIUzI1NiJ9", "my_inline_tok_123", "MIIE..."} {
		if strings.Contains(redacted, leaked) {
			t.Fatalf("redaction leaked %q in %q", leaked, redacted)
		}
	}
}

func TestLocalPluginServiceLifecycleConfigLogsAPI(t *testing.T) {
	t.Parallel()
	s, _, collieDir := newTestPluginServer(t)
	h := s.Routes()

	plugDir := filepath.Join(collieDir, "plugins", "demo-svc")
	stateFile := filepath.Join(plugDir, "running.state")
	logFile := filepath.Join(plugDir, "service.log")
	envDump := filepath.Join(plugDir, "last-env.txt")
	ctlPath := filepath.Join(plugDir, "ctl.sh")

	script := `#!/bin/sh
STATE_FILE="` + stateFile + `"
LOG_FILE="` + logFile + `"
ENV_DUMP="` + envDump + `"
case "$1" in
  status)
    if [ -f "$STATE_FILE" ]; then
      printf '{"state":"running","summary":"PID 41820 · Bearer leak_should_redact_12345","pid":41820,"uptime_sec":3600}\n'
      exit 0
    else
      printf '{"state":"stopped","summary":"service stopped"}\n'
      exit 3
    fi
    ;;
  start)
    echo "started" > "$STATE_FILE"
    printf 'SECRET=%s CFG=%s\n' "$DEMO_API_SECRET" "$COLLIE_CONFIG_FILE" > "$ENV_DUMP"
    echo "2026-12-01 INFO started token=raw_tok_987654321 secret=$DEMO_API_SECRET" >> "$LOG_FILE"
    echo "started ok"
    exit 0
    ;;
  stop)
    rm -f "$STATE_FILE"
    echo "2026-12-01 INFO stopped" >> "$LOG_FILE"
    echo "stopped ok"
    exit 0
    ;;
esac
exit 1
`
	writeTestExecutable(t, ctlPath, script)
	mf := `{
		"id": "demo-svc",
		"name": "Demo Service",
		"subtitle": "Local polling sidecar",
		"description": "Generic local service plugin for unit testing.",
		"kind": "service",
		"version": "1.2.3",
		"icon": "chat",
		"status_cmd": ["${PLUGIN_DIR}/ctl.sh", "status"],
		"start_cmd": ["${PLUGIN_DIR}/ctl.sh", "start"],
		"stop_cmd": ["${PLUGIN_DIR}/ctl.sh", "stop"],
		"logs": { "type": "file", "path": "${PLUGIN_DIR}/service.log", "tail_lines": 50 },
		"config_schema": [
			{ "key": "poll_interval", "label": "Poll Interval", "type": "number", "default": 5, "min": 1, "max": 60 },
			{ "key": "allow_self", "label": "Self Only", "type": "boolean", "default": true },
			{ "key": "prefixes", "label": "Prefixes", "type": "string_list", "default": ["/c"] },
			{ "key": "mode", "label": "Mode", "type": "select", "default": "direct", "options": [{"value":"direct","label":"Direct"},{"value":"webhook","label":"Webhook"}] },
			{ "key": "api_secret", "label": "API Secret", "type": "secret", "env": "DEMO_API_SECRET" }
		]
	}`
	if err := os.WriteFile(filepath.Join(plugDir, "plugin.json"), []byte(mf), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1) Initial list shows stopped (disabled).
	rec := doPluginReq(t, h, "GET", "/api/super/plugins?refresh=1", nil)
	if rec.Code != 200 {
		t.Fatalf("GET /api/super/plugins -> %d: %s", rec.Code, rec.Body.String())
	}
	var listResp LocalPluginsListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Plugins) != 1 || listResp.Plugins[0].State != "disabled" || listResp.Summary.Total != 1 || listResp.Summary.Stopped != 1 {
		t.Fatalf("unexpected initial list: %+v", listResp)
	}
	if !listResp.Plugins[0].Capabilities.Start || !listResp.Plugins[0].Capabilities.Restart || !listResp.Plugins[0].Capabilities.Logs {
		t.Fatalf("expected start/restart/logs capabilities, got %+v", listResp.Plugins[0].Capabilities)
	}

	// 2) Save config + secret; verify zero plaintext secret in response and config.json.
	cfgSave := LocalPluginConfigSaveRequest{
		Values: map[string]any{
			"poll_interval": 15,
			"allow_self":    false,
			"prefixes":      []string{"/collie", "/c"},
			"mode":          "webhook",
		},
		Secrets: map[string]string{
			"api_secret": "ultra_secret_token_xyz_789",
		},
	}
	rec = doPluginReq(t, h, "POST", "/api/super/plugins/demo-svc/config", cfgSave)
	if rec.Code != 200 {
		t.Fatalf("POST config -> %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "ultra_secret_token_xyz_789") {
		t.Fatalf("POST config response echoed plaintext secret!")
	}
	// Check config.json permissions & content.
	cfgPath := filepath.Join(plugDir, "config.json")
	fi, err := os.Stat(cfgPath)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("config.json must have mode 0600, err=%v mode=%v", err, fi)
	}
	rawCfg, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(rawCfg), "ultra_secret_token_xyz_789") || strings.Contains(string(rawCfg), "api_secret") {
		t.Fatalf("config.json must never contain secret key/value: %s", string(rawCfg))
	}

	// GET config returns secret_set: true and never plaintext.
	rec = doPluginReq(t, h, "GET", "/api/super/plugins/demo-svc/config", nil)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "ultra_secret_token_xyz_789") {
		t.Fatalf("GET config failed or leaked secret: %d %s", rec.Code, rec.Body.String())
	}
	var cfgResp LocalPluginConfigResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &cfgResp)
	if !cfgResp.SecretSet["api_secret"] {
		t.Fatalf("expected secret_set.api_secret=true, got %+v", cfgResp.SecretSet)
	}

	// Validation error on out-of-range number.
	badCfg := doPluginReq(t, h, "POST", "/api/super/plugins/demo-svc/config", map[string]any{
		"values": map[string]any{"poll_interval": 999},
	})
	if badCfg.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on out-of-range number, got %d", badCfg.Code)
	}

	// 3) Start action injects secret env, transitions to connected, and redacts summary.
	rec = doPluginReq(t, h, "POST", "/api/super/plugins/demo-svc/action", map[string]any{"action": "start"})
	if rec.Code != 200 {
		t.Fatalf("start action -> %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "leak_should_redact_12345") || strings.Contains(rec.Body.String(), "ultra_secret_token_xyz_789") {
		t.Fatalf("start action leaked secret in response: %s", rec.Body.String())
	}
	dumped, _ := os.ReadFile(envDump)
	if !strings.Contains(string(dumped), "SECRET=ultra_secret_token_xyz_789") {
		t.Fatalf("expected DEMO_API_SECRET injected into start_cmd env, got %q", string(dumped))
	}

	// 4) Logs endpoint returns redacted lines.
	rec = doPluginReq(t, h, "GET", "/api/super/plugins/demo-svc/logs?lines=20", nil)
	if rec.Code != 200 {
		t.Fatalf("logs -> %d: %s", rec.Code, rec.Body.String())
	}
	var logsResp LocalPluginLogsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &logsResp)
	joinedLogs := strings.Join(logsResp.Lines, "\n")
	if len(logsResp.Lines) == 0 {
		t.Fatalf("expected non-empty logs")
	}
	if strings.Contains(joinedLogs, "raw_tok_987654321") || strings.Contains(joinedLogs, "ultra_secret_token_xyz_789") {
		t.Fatalf("logs leaked secrets: %s", joinedLogs)
	}

	// 5) Restart (stop+start fallback) & stop actions.
	rec = doPluginReq(t, h, "POST", "/api/super/plugins/demo-svc/action", map[string]any{"action": "restart"})
	if rec.Code != 200 {
		t.Fatalf("restart -> %d: %s", rec.Code, rec.Body.String())
	}
	rec = doPluginReq(t, h, "POST", "/api/super/plugins/demo-svc/action", map[string]any{"action": "stop"})
	if rec.Code != 200 {
		t.Fatalf("stop -> %d: %s", rec.Code, rec.Body.String())
	}

	// 6) Clear secret removes key from SecretStore.
	rec = doPluginReq(t, h, "POST", "/api/super/plugins/demo-svc/config", map[string]any{
		"clear_secrets": []string{"api_secret"},
	})
	if rec.Code != 200 {
		t.Fatalf("clear secret -> %d: %s", rec.Code, rec.Body.String())
	}
	if s.sup.secrets.HasKey("plugin:demo-svc", "api_secret") {
		t.Fatalf("expected api_secret cleared from secrets.json")
	}

	// 7) Super snapshot includes plugins_summary.
	snapRec := doPluginReq(t, h, "GET", "/api/super", nil)
	if snapRec.Code != 200 {
		t.Fatalf("GET /api/super -> %d", snapRec.Code)
	}
	var snap map[string]any
	_ = json.Unmarshal(snapRec.Body.Bytes(), &snap)
	if snap["plugins_summary"] == nil {
		t.Fatalf("expected plugins_summary in /api/super snapshot")
	}
}

func TestLocalPluginInstallUpdateUninstallAndLegacyCompat(t *testing.T) {
	t.Parallel()
	s, _, collieDir := newTestPluginServer(t)
	h := s.Routes()

	// 1) Seed legacy ~/.collie/providers/legacy-git.json and ~/.collie/agents/legacy-acp.json
	if err := os.MkdirAll(filepath.Join(collieDir, "providers"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(collieDir, "agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	legacyProv := `{"kind":"legacy-git","name":"Legacy Git","probe":{"cmd":["sh","-c","echo ok"]},"poll_cmd":["echo","[]"]}`
	if err := os.WriteFile(filepath.Join(collieDir, "providers", "legacy-git.json"), []byte(legacyProv), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyAgent := `{"id":"legacy-acp","label":"Legacy ACP","protocol":"acp","command":"sh"}`
	if err := os.WriteFile(filepath.Join(collieDir, "agents", "legacy-acp.json"), []byte(legacyAgent), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := doPluginReq(t, h, "GET", "/api/super/plugins?refresh=1", nil)
	var listResp LocalPluginsListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &listResp)
	if len(listResp.Plugins) != 2 {
		t.Fatalf("expected 2 legacy projected plugins, got %+v", listResp.Plugins)
	}
	for _, p := range listResp.Plugins {
		if !p.ReadOnly || p.LegacySource == "" {
			t.Fatalf("expected read-only legacy projection, got %+v", p)
		}
	}
	// Deleting a read-only legacy projection must return 409 Conflict with file hint.
	delRec := doPluginReq(t, h, "DELETE", "/api/super/plugins/legacy-git", nil)
	if delRec.Code != http.StatusConflict || !strings.Contains(delRec.Body.String(), "legacy-git.json") {
		t.Fatalf("expected 409 with path for legacy delete, got %d %s", delRec.Code, delRec.Body.String())
	}

	// 2) Create a multi-plugin pack source directory (collie-plugins.json) with a bridge plugin + service plugin.
	srcRoot := t.TempDir()
	packJSON := `{"plugins":["a/plugin.json","b/plugin.json"]}`
	if err := os.WriteFile(filepath.Join(srcRoot, "collie-plugins.json"), []byte(packJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	aDir := filepath.Join(srcRoot, "a")
	bDir := filepath.Join(srcRoot, "b")
	_ = os.MkdirAll(aDir, 0o755)
	_ = os.MkdirAll(bDir, 0o755)

	writeTestExecutable(t, filepath.Join(aDir, "install.sh"), "#!/bin/sh\necho installed_ok > \"${COLLIE_PLUGIN_DIR}/installed.marker\"\n")
	mfA := `{
		"id": "pack-svc",
		"name": "Pack Service",
		"description": "Installed via multi-plugin pack.",
		"kind": "service",
		"version": "1.0.0",
		"install_cmd": ["${PLUGIN_DIR}/install.sh"],
		"config_schema": [{"key":"endpoint","label":"Endpoint","type":"string","default":"http://127.0.0.1:9000"}]
	}`
	_ = os.WriteFile(filepath.Join(aDir, "plugin.json"), []byte(mfA), 0o600)

	mfB := `{
		"id": "legacy-acp",
		"name": "Pack ACP Bridge",
		"description": "Authoritative bridge overriding legacy agents/legacy-acp.json.",
		"kind": "bridge",
		"version": "0.2.0",
		"agent_file": "./agent.json",
		"config_schema": [
			{"key":"BRIDGE_ENDPOINT","label":"Endpoint","type":"string","target":"agent_env","default":"http://127.0.0.1:9100"},
			{"key":"BRIDGE_KEY","label":"Key","type":"secret","env":"BRIDGE_KEY"}
		]
	}`
	_ = os.WriteFile(filepath.Join(bDir, "plugin.json"), []byte(mfB), 0o600)
	_ = os.WriteFile(filepath.Join(bDir, "agent.json"), []byte(`{"id":"legacy-acp","label":"Pack ACP Bridge","protocol":"acp","command":"sh","env":{"BRIDGE_ENDPOINT":"http://127.0.0.1:9100"}}`), 0o600)

	// Step 1: Preview does NOT execute install_cmd.
	pvRec := doPluginReq(t, h, "POST", "/api/super/plugins/install/preview", map[string]any{"source": srcRoot})
	if pvRec.Code != 200 {
		t.Fatalf("preview -> %d: %s", pvRec.Code, pvRec.Body.String())
	}
	var pvResp LocalPluginPreviewResponse
	_ = json.Unmarshal(pvRec.Body.Bytes(), &pvResp)
	if pvResp.PreviewToken == "" || len(pvResp.Plugins) != 2 {
		t.Fatalf("expected preview_token and 2 plugins, got %+v", pvResp)
	}
	if _, err := os.Stat(filepath.Join(collieDir, "plugins", "pack-svc", "installed.marker")); err == nil {
		t.Fatalf("preview must NOT execute install_cmd")
	}

	// Step 2: Confirm install both plugins.
	instRec := doPluginReq(t, h, "POST", "/api/super/plugins/install", map[string]any{
		"preview_token": pvResp.PreviewToken,
		"selected_ids":  []string{"pack-svc", "legacy-acp"},
	})
	if instRec.Code != 200 {
		t.Fatalf("confirm install -> %d: %s", instRec.Code, instRec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(collieDir, "plugins", "pack-svc", "installed.marker")); err != nil {
		t.Fatalf("expected install_cmd to run during confirm install: %v", err)
	}
	// Replay of one-time token must fail.
	replayRec := doPluginReq(t, h, "POST", "/api/super/plugins/install", map[string]any{
		"preview_token": pvResp.PreviewToken,
		"selected_ids":  []string{"pack-svc"},
	})
	if replayRec.Code != http.StatusBadRequest {
		t.Fatalf("replayed preview_token must return 400, got %d", replayRec.Code)
	}

	// Check authoritative override + duplicate warning for legacy-acp, and DiscoverAgentPlugins integration.
	rec = doPluginReq(t, h, "GET", "/api/super/plugins?refresh=1", nil)
	listResp = LocalPluginsListResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	var foundBridge *LocalPluginView
	for i := range listResp.Plugins {
		if listResp.Plugins[i].ID == "legacy-acp" {
			foundBridge = &listResp.Plugins[i]
		}
	}
	if foundBridge == nil || foundBridge.ReadOnly || foundBridge.DuplicateWarning == "" {
		t.Fatalf("expected authoritative legacy-acp with duplicate_warning, got %+v", foundBridge)
	}
	cat := DiscoverAgentPlugins(collieDir)
	foundDiscovered := false
	for _, sp := range cat.Plugins {
		if sp.ID == "legacy-acp" && sp.Label == "Pack ACP Bridge" {
			foundDiscovered = true
		}
	}
	if !foundDiscovered {
		t.Fatalf("DiscoverAgentPlugins must prioritize plugins/legacy-acp/ over agents/legacy-acp.json")
	}

	// Save agent_env config on bridge plugin and verify agent.json updated without secret.
	cfgRec := doPluginReq(t, h, "POST", "/api/super/plugins/legacy-acp/config", map[string]any{
		"values":  map[string]any{"BRIDGE_ENDPOINT": "http://127.0.0.1:9222"},
		"secrets": map[string]string{"BRIDGE_KEY": "bridge_secret_abc_999"},
	})
	if cfgRec.Code != 200 {
		t.Fatalf("save bridge config -> %d: %s", cfgRec.Code, cfgRec.Body.String())
	}
	agentRaw, _ := os.ReadFile(filepath.Join(collieDir, "plugins", "legacy-acp", "agent.json"))
	if !strings.Contains(string(agentRaw), "http://127.0.0.1:9222") || strings.Contains(string(agentRaw), "bridge_secret_abc_999") {
		t.Fatalf("unexpected agent.json after config save: %s", string(agentRaw))
	}

	// 3) Save config on pack-svc, bump version in source, update dry_run -> confirm, ensure config preserved!
	_ = doPluginReq(t, h, "POST", "/api/super/plugins/pack-svc/config", map[string]any{
		"values": map[string]any{"endpoint": "http://127.0.0.1:9999"},
	})
	mfAv2 := strings.ReplaceAll(mfA, `"1.0.0"`, `"1.1.0"`)
	_ = os.WriteFile(filepath.Join(aDir, "plugin.json"), []byte(mfAv2), 0o600)

	updDryRec := doPluginReq(t, h, "POST", "/api/super/plugins/pack-svc/update", map[string]any{"dry_run": true})
	if updDryRec.Code != 200 {
		t.Fatalf("update dry_run -> %d: %s", updDryRec.Code, updDryRec.Body.String())
	}
	var updDry LocalPluginUpdateResponse
	_ = json.Unmarshal(updDryRec.Body.Bytes(), &updDry)
	if !updDry.HasUpdate || updDry.CurrentVersion != "1.0.0" || updDry.LatestVersion != "1.1.0" || updDry.PreviewToken == "" {
		t.Fatalf("unexpected update dry_run response: %+v", updDry)
	}

	// Test TOCTOU tampering check: mutate manifest after dry_run? We'll test confirm first while intact.
	updApplyRec := doPluginReq(t, h, "POST", "/api/super/plugins/pack-svc/update", map[string]any{
		"preview_token": updDry.PreviewToken,
	})
	if updApplyRec.Code != 200 {
		t.Fatalf("update apply -> %d: %s", updApplyRec.Code, updApplyRec.Body.String())
	}
	var updApply LocalPluginUpdateResponse
	_ = json.Unmarshal(updApplyRec.Body.Bytes(), &updApply)
	if updApply.Plugin == nil || updApply.Plugin.Version != "1.1.0" {
		t.Fatalf("expected version 1.1.0 after update, got %+v", updApply)
	}
	// Config must be preserved across update.
	cfgAfterUpd, err := s.sup.plugins.GetConfig("pack-svc")
	if err != nil || cfgAfterUpd.Values["endpoint"] != "http://127.0.0.1:9999" {
		t.Fatalf("config.json not preserved on update: err=%v values=%+v", err, cfgAfterUpd.Values)
	}

	// 4) Uninstall with keep_config=1 backs up config and restores on reinstall.
	delKeep := doPluginReq(t, h, "DELETE", "/api/super/plugins/pack-svc?keep_config=1", nil)
	if delKeep.Code != 200 {
		t.Fatalf("uninstall keep_config=1 -> %d: %s", delKeep.Code, delKeep.Body.String())
	}
	if _, err := os.Stat(filepath.Join(collieDir, "plugins", "pack-svc")); !os.IsNotExist(err) {
		t.Fatalf("expected plugin dir removed after uninstall")
	}
	// Reinstall pack-svc -> should restore backed-up endpoint!
	pv2, err := s.sup.plugins.PreviewInstall(context.Background(), aDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.sup.plugins.ConfirmInstall(context.Background(), LocalPluginInstallRequest{
		PreviewToken: pv2.PreviewToken,
		SelectedIDs:  []string{"pack-svc"},
	}); err != nil {
		t.Fatal(err)
	}
	cfgRestored, err := s.sup.plugins.GetConfig("pack-svc")
	if err != nil || cfgRestored.Values["endpoint"] != "http://127.0.0.1:9999" {
		t.Fatalf("expected config restored after reinstall, got %+v", cfgRestored)
	}

	// 5) Uninstall with keep_config=0 removes secrets too.
	delPurge := doPluginReq(t, h, "DELETE", "/api/super/plugins/legacy-acp?keep_config=0", nil)
	if delPurge.Code != 200 {
		t.Fatalf("uninstall keep_config=0 -> %d: %s", delPurge.Code, delPurge.Body.String())
	}
	if s.sup.secrets.HasKey("plugin:legacy-acp", "BRIDGE_KEY") {
		t.Fatalf("expected secrets cleared when keep_config=0")
	}

	// 6) Symlink uninstall unlinks symlink ONLY without deleting dev target directory.
	devTarget := t.TempDir()
	_ = os.WriteFile(filepath.Join(devTarget, "plugin.json"), []byte(`{
		"id":"sym-plug","name":"Symlink Plug","description":"Dev symlink","kind":"service","version":"0.1.0"
	}`), 0o600)
	_ = os.WriteFile(filepath.Join(devTarget, "keepme.txt"), []byte("precious"), 0o600)
	if err := os.Symlink(devTarget, filepath.Join(collieDir, "plugins", "sym-plug")); err != nil {
		t.Fatal(err)
	}
	delSym := doPluginReq(t, h, "DELETE", "/api/super/plugins/sym-plug?keep_config=1", nil)
	if delSym.Code != 200 {
		t.Fatalf("symlink uninstall -> %d: %s", delSym.Code, delSym.Body.String())
	}
	if _, err := os.Stat(filepath.Join(devTarget, "keepme.txt")); err != nil {
		t.Fatalf("symlink uninstall must NOT delete target directory contents: %v", err)
	}

	// 7) TOCTOU manifest change between preview & confirm must fail with 409 Conflict.
	pv3Rec := doPluginReq(t, h, "POST", "/api/super/plugins/install/preview", map[string]any{"source": devTarget})
	var pv3 LocalPluginPreviewResponse
	_ = json.Unmarshal(pv3Rec.Body.Bytes(), &pv3)
	_ = os.WriteFile(filepath.Join(devTarget, "plugin.json"), []byte(`{
		"id":"sym-plug","name":"Tampered","description":"Changed after preview","kind":"service","version":"9.9.9"
	}`), 0o600)
	tamperRec := doPluginReq(t, h, "POST", "/api/super/plugins/install", map[string]any{
		"preview_token": pv3.PreviewToken,
		"selected_ids":  []string{"sym-plug"},
	})
	if tamperRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on manifest change after preview, got %d %s", tamperRec.Code, tamperRec.Body.String())
	}
}

func TestLocalPluginManagedLegacyFilesDuplicateWarning(t *testing.T) {
	t.Parallel()
	s, home, collieDir := newTestPluginServer(t)
	h := s.Routes()

	if err := os.MkdirAll(filepath.Join(collieDir, "providers"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(collieDir, "agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	writePlugin := func(id, manifest string) string {
		t.Helper()
		dir := filepath.Join(collieDir, "plugins", id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	// 1) Bridge plugin explicitly referencing ~/.collie/agents/managed-acp.json -> NO duplicate_warning.
	_ = os.WriteFile(filepath.Join(collieDir, "agents", "managed-acp.json"), []byte(
		`{"id":"managed-acp","label":"Managed ACP","protocol":"acp","command":"sh"}`,
	), 0o600)
	writePlugin("managed-acp", `{
		"id": "managed-acp",
		"name": "Managed ACP",
		"description": "Bridge plugin managing legacy agent file directly.",
		"kind": "bridge",
		"version": "1.0.0",
		"agent_file": "~/.collie/agents/managed-acp.json"
	}`)

	// 2) Provider plugin explicitly referencing ~/.collie/providers/managed-git.json -> NO duplicate_warning.
	_ = os.WriteFile(filepath.Join(collieDir, "providers", "managed-git.json"), []byte(
		`{"kind":"managed-git","name":"Managed Git","probe":{"cmd":["sh","-c","echo ok"]},"poll_cmd":["echo","[]"]}`,
	), 0o600)
	writePlugin("managed-git", `{
		"id": "managed-git",
		"name": "Managed Git",
		"description": "Provider plugin managing legacy provider file directly.",
		"kind": "provider",
		"version": "1.0.0",
		"provider_file": "~/.collie/providers/managed-git.json"
	}`)

	// 3) Bridge plugin referencing ${COLLIE_DIR}/agents/envref-acp.json -> NO duplicate_warning.
	_ = os.WriteFile(filepath.Join(collieDir, "agents", "envref-acp.json"), []byte(
		`{"id":"envref-acp","label":"EnvRef ACP","protocol":"acp","command":"sh"}`,
	), 0o600)
	writePlugin("envref-acp", `{
		"id": "envref-acp",
		"name": "EnvRef ACP",
		"description": "Bridge plugin managing agent file via COLLIE_DIR placeholder.",
		"kind": "bridge",
		"version": "1.0.0",
		"agent_file": "${COLLIE_DIR}/agents/envref-acp.json"
	}`)

	// 4) Bridge plugin with its own ${PLUGIN_DIR}/agent.json + legacy agents/split-acp.json -> MUST warn.
	_ = os.WriteFile(filepath.Join(collieDir, "agents", "split-acp.json"), []byte(
		`{"id":"split-acp","label":"Legacy Split ACP","protocol":"acp","command":"sh"}`,
	), 0o600)
	splitBridgeDir := writePlugin("split-acp", `{
		"id": "split-acp",
		"name": "Split ACP",
		"description": "Bridge plugin with independent agent_file.",
		"kind": "bridge",
		"version": "1.0.0",
		"agent_file": "${PLUGIN_DIR}/agent.json"
	}`)
	_ = os.WriteFile(filepath.Join(splitBridgeDir, "agent.json"), []byte(
		`{"id":"split-acp","label":"Plugin Split ACP","protocol":"acp","command":"sh"}`,
	), 0o600)

	// 5) Provider plugin with its own ${PLUGIN_DIR}/provider.json + legacy providers/split-git.json -> MUST warn.
	_ = os.WriteFile(filepath.Join(collieDir, "providers", "split-git.json"), []byte(
		`{"kind":"split-git","name":"Legacy Split Git","probe":{"cmd":["sh","-c","echo ok"]},"poll_cmd":["echo","[]"]}`,
	), 0o600)
	splitProvDir := writePlugin("split-git", `{
		"id": "split-git",
		"name": "Split Git",
		"description": "Provider plugin with independent provider_file.",
		"kind": "provider",
		"version": "1.0.0",
		"provider_file": "${PLUGIN_DIR}/provider.json"
	}`)
	_ = os.WriteFile(filepath.Join(splitProvDir, "provider.json"), []byte(
		`{"kind":"split-git","name":"Plugin Split Git","probe":{"cmd":["sh","-c","echo ok"]},"poll_cmd":["echo","[]"]}`,
	), 0o600)

	// 6) Provider plugin with inline provider (no provider_file) + legacy providers/inline-git.json -> MUST warn.
	_ = os.WriteFile(filepath.Join(collieDir, "providers", "inline-git.json"), []byte(
		`{"kind":"inline-git","name":"Legacy Inline Git","probe":{"cmd":["sh","-c","echo ok"]},"poll_cmd":["echo","[]"]}`,
	), 0o600)
	writePlugin("inline-git", `{
		"id": "inline-git",
		"name": "Inline Git",
		"description": "Provider plugin with inline spec.",
		"kind": "provider",
		"version": "1.0.0",
		"provider": {"kind":"inline-git","name":"Inline Git","probe":{"cmd":["sh","-c","echo ok"]},"poll_cmd":["echo","[]"]}
	}`)

	// 7) Bridge plugin omitting agent_file + legacy agents/unmanaged-acp.json -> MUST warn.
	_ = os.WriteFile(filepath.Join(collieDir, "agents", "unmanaged-acp.json"), []byte(
		`{"id":"unmanaged-acp","label":"Legacy Unmanaged","protocol":"acp","command":"sh"}`,
	), 0o600)
	writePlugin("unmanaged-acp", `{
		"id": "unmanaged-acp",
		"name": "Unmanaged ACP",
		"description": "Bridge plugin without agent_file.",
		"kind": "bridge",
		"version": "1.0.0"
	}`)

	rec := doPluginReq(t, h, "GET", "/api/super/plugins?refresh=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/super/plugins -> %d: %s", rec.Code, rec.Body.String())
	}
	var listResp LocalPluginsListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	byID := map[string]LocalPluginView{}
	for _, p := range listResp.Plugins {
		byID[p.ID] = p
	}

	for _, id := range []string{"managed-acp", "managed-git", "envref-acp"} {
		p, ok := byID[id]
		if !ok {
			t.Fatalf("missing plugin %q in /api/super/plugins", id)
		}
		if p.DuplicateWarning != "" {
			t.Fatalf("plugin %q referencing managed legacy file should have empty duplicate_warning, got %q", id, p.DuplicateWarning)
		}
	}
	for _, tc := range []struct {
		id   string
		want string
	}{
		{"split-acp", "~/.collie/agents/split-acp.json"},
		{"split-git", "~/.collie/providers/split-git.json"},
		{"inline-git", "~/.collie/providers/inline-git.json"},
		{"unmanaged-acp", "~/.collie/agents/unmanaged-acp.json"},
	} {
		p, ok := byID[tc.id]
		if !ok {
			t.Fatalf("missing plugin %q in /api/super/plugins", tc.id)
		}
		if p.DuplicateWarning == "" || !strings.Contains(p.DuplicateWarning, tc.want) {
			t.Fatalf("plugin %q expected duplicate_warning containing %q, got %q", tc.id, tc.want, p.DuplicateWarning)
		}
	}

	// Verify DiscoverAgentPlugins & /api/agent-plugins work with "~/.collie/agents/..." without errors
	// and expose accurate source_file paths.
	cat := DiscoverAgentPlugins(collieDir)
	if len(cat.Errors) != 0 {
		t.Fatalf("DiscoverAgentPlugins returned unexpected errors: %+v", cat.Errors)
	}
	agentByID := map[string]*AgentPluginSpec{}
	for _, sp := range cat.Plugins {
		agentByID[sp.ID] = sp
	}
	if sp := agentByID["managed-acp"]; sp == nil || sp.SourceFile != "agents/managed-acp.json" {
		t.Fatalf("managed-acp spec = %+v, want source_file=agents/managed-acp.json", sp)
	}
	if sp := agentByID["split-acp"]; sp == nil || sp.Label != "Plugin Split ACP" || sp.SourceFile != "plugins/split-acp/agent.json" {
		t.Fatalf("split-acp spec = %+v, want Plugin Split ACP from plugins/split-acp/agent.json", sp)
	}

	// Verify DiscoverCLIProviders loads managed-git cleanly via ~/.collie/providers/... without duplicates.
	provs := DiscoverCLIProviders(collieDir)
	provCount := map[string]int{}
	for _, p := range provs {
		provCount[p.Name()]++
	}
	if provCount["managed-git"] != 1 || provCount["split-git"] != 1 || provCount["inline-git"] != 1 {
		t.Fatalf("unexpected CLIProvider discovery counts: %+v", provCount)
	}

	// Verify symlinked home directory (e.g. /home/user -> /srv/home/user) still matches managed files.
	symParent := t.TempDir()
	homeLink := filepath.Join(symParent, "home-link")
	if err := os.Symlink(home, homeLink); err != nil {
		t.Fatal(err)
	}
	symMgr := newLocalPluginManager(collieDir, homeLink, nil, nil, nil)
	symItems, symErrs := symMgr.discover()
	if len(symErrs) != 0 {
		t.Fatalf("symlinked home discover errors: %+v", symErrs)
	}
	for _, it := range symItems {
		if (it.id == "managed-acp" || it.id == "managed-git") && it.duplicateWarning != "" {
			t.Fatalf("symlinked home: plugin %q should have empty duplicateWarning, got %q", it.id, it.duplicateWarning)
		}
		if (it.id == "split-acp" || it.id == "split-git") && it.duplicateWarning == "" {
			t.Fatalf("symlinked home: plugin %q should keep duplicateWarning", it.id)
		}
	}

	// Verify disabling a bridge or provider plugin does not silently fall back to legacy files.
	if err := writeLocalPluginMeta(filepath.Join(collieDir, "plugins", "managed-acp"), LocalPluginMeta{Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := writeLocalPluginMeta(filepath.Join(collieDir, "plugins", "managed-git"), LocalPluginMeta{Disabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, sp := range DiscoverAgentPlugins(collieDir).Plugins {
		if sp.ID == "managed-acp" {
			t.Fatalf("disabled bridge plugin managed-acp must not resurrect from legacy agents/")
		}
	}
	for _, p := range DiscoverCLIProviders(collieDir) {
		if p.Name() == "managed-git" {
			t.Fatalf("disabled provider plugin managed-git must not resurrect from legacy providers/")
		}
	}
}
