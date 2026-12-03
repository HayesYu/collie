package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func newTestPluginCLIRunner(t *testing.T, s *Server, home, collieDir, cwd string) (*pluginCLIRunner, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	ts := httptest.NewServer(s.Routes())
	t.Cleanup(ts.Close)

	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}
	r := &pluginCLIRunner{
		callAPI: func(method, path string, body any, timeout time.Duration) ([]byte, error) {
			var rd io.Reader
			if body != nil {
				b, err := json.Marshal(body)
				if err != nil {
					return nil, err
				}
				rd = bytes.NewReader(b)
			}
			req, err := http.NewRequest(method, ts.URL+path, rd)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", "Bearer test-token")
			if body != nil {
				req.Header.Set("Content-Type", "application/json")
			}
			if timeout <= 0 {
				timeout = 30 * time.Second
			}
			resp, err := (&http.Client{Timeout: timeout}).Do(req)
			if err != nil {
				return nil, err
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode >= 300 {
				var e struct{ Error string }
				if json.Unmarshal(raw, &e) == nil && e.Error != "" {
					return nil, fmt.Errorf("%s", e.Error)
				}
				return nil, fmt.Errorf("%s", strings.TrimSpace(string(raw)))
			}
			return raw, nil
		},
		in:        strings.NewReader(""),
		out:       out,
		errOut:    errOut,
		collieDir: collieDir,
		home:      home,
		cwd:       cwd,
	}
	return r, out, errOut
}

func TestPluginCLICommandParsingAndRegistration(t *testing.T) {
	t.Parallel()
	if cliCommands["plugin"] == nil {
		t.Fatalf("expected 'plugin' command registered in cliCommands")
	}

	s, home, collieDir := newTestPluginServer(t)
	r, out, _ := newTestPluginCLIRunner(t, s, home, collieDir, home)

	// Help output
	if err := r.run([]string{"--help"}); err != nil {
		t.Fatalf("plugin --help failed: %v", err)
	}
	for _, want := range []string{"ls", "info", "add", "start", "stop", "restart", "enable", "disable", "update", "remove", "doctor", "validate"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("help text missing %q:\n%s", want, out.String())
		}
	}

	// Usage / bad args errors
	badInvocations := [][]string{
		{},
		{"unknown-subcmd"},
		{"ls", "extra"},
		{"info"},
		{"add"},
		{"start"},
		{"stop"},
		{"restart"},
		{"enable"},
		{"disable"},
		{"update"},
		{"remove"},
		{"logs"},
		{"doctor", "a", "b"},
		{"validate", "a", "b"},
	}
	for _, args := range badInvocations {
		if err := r.run(args); err == nil {
			t.Fatalf("expected error for args %v, got nil", args)
		}
	}
}

func TestPluginSubprocessEnvIsolation(t *testing.T) {
	// 1) Pure unit tests on sanitizePluginBaseEnv and stripCollieSecretEnv.
	sampleBase := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/tmp/home",
		"LANG=en_US.UTF-8",
		"COLLIE_TOKEN=master_hub_token_secret",
		"COLLIE_AUTH_TOKEN=auth_secret_123",
		"COLLIE_WEBHOOK_SECRET=wh_secret_456",
		"COLLIE_PEER_TOKEN=peer_secret_789",
		"COLLIE_URL=http://127.0.0.1:7788",
		"COLLIE_ADDR=:7788",
		"COLLIE_HOME=/tmp/collie-home",
		"HERDR_SOCKET_PATH=/tmp/herdr.sock",
		"HERDR_PANE_ID=pane-router-1",
		"HERDR_TOKEN=herdr_secret",
		"CUSTOM_SAFE_VAR=keep_me",
	}
	sanitized := sanitizePluginBaseEnv(sampleBase)
	joined := "\n" + strings.Join(sanitized, "\n") + "\n"
	for _, mustStrip := range []string{
		"COLLIE_TOKEN=",
		"COLLIE_AUTH_TOKEN=",
		"COLLIE_WEBHOOK_SECRET=",
		"COLLIE_PEER_TOKEN=",
		"COLLIE_URL=",
		"COLLIE_ADDR=",
		"COLLIE_HOME=",
		"HERDR_SOCKET_PATH=",
		"HERDR_PANE_ID=",
		"HERDR_TOKEN=",
	} {
		if strings.Contains(joined, "\n"+mustStrip) {
			t.Fatalf("sanitizePluginBaseEnv leaked %q in:\n%s", mustStrip, joined)
		}
	}
	for _, mustKeep := range []string{"PATH=/usr/bin:/bin", "HOME=/tmp/home", "LANG=en_US.UTF-8", "CUSTOM_SAFE_VAR=keep_me"} {
		if !strings.Contains(joined, "\n"+mustKeep+"\n") {
			t.Fatalf("sanitizePluginBaseEnv dropped %q from:\n%s", mustKeep, joined)
		}
	}

	strippedBridge := stripCollieSecretEnv(sampleBase)
	joinedBridge := "\n" + strings.Join(strippedBridge, "\n") + "\n"
	for _, mustStrip := range []string{"COLLIE_TOKEN=", "COLLIE_AUTH_TOKEN=", "COLLIE_WEBHOOK_SECRET=", "COLLIE_PEER_TOKEN=", "COLLIE_URL=", "COLLIE_ADDR="} {
		if strings.Contains(joinedBridge, "\n"+mustStrip) {
			t.Fatalf("stripCollieSecretEnv leaked %q in:\n%s", mustStrip, joinedBridge)
		}
	}
	for _, mustKeep := range []string{"COLLIE_HOME=/tmp/collie-home", "HERDR_PANE_ID=pane-router-1", "PATH=/usr/bin:/bin"} {
		if !strings.Contains(joinedBridge, "\n"+mustKeep+"\n") {
			t.Fatalf("stripCollieSecretEnv dropped %q from:\n%s", mustKeep, joinedBridge)
		}
	}

	// 2) End-to-end subprocess check through runPluginCmd & CLIProvider.runCmdWithInput.
	t.Setenv("COLLIE_TOKEN", "hub_master_secret_should_not_leak")
	t.Setenv("COLLIE_AUTH_TOKEN", "hub_auth_secret_should_not_leak")
	t.Setenv("COLLIE_URL", "http://127.0.0.1:7788")
	t.Setenv("HERDR_SOCKET_PATH", "/tmp/secret-herdr.sock")
	t.Setenv("HERDR_PANE_ID", "router-pane-99")

	s, _, collieDir := newTestPluginServer(t)
	if err := s.sup.secrets.Update("plugin:iso-svc", map[string]string{"own_secret": "iso_own_secret_value_111"}); err != nil {
		t.Fatal(err)
	}
	if err := s.sup.secrets.Update("plugin:other-svc", map[string]string{"other_secret": "other_plugin_secret_222"}); err != nil {
		t.Fatal(err)
	}

	plugDir := filepath.Join(collieDir, "plugins", "iso-svc")
	envDump := filepath.Join(plugDir, "env.dump")
	ctlPath := filepath.Join(plugDir, "ctl.sh")
	writeTestExecutable(t, ctlPath, "#!/bin/sh\nenv > \""+envDump+"\"\nexit 0\n")
	mf := `{
		"schema_version": 2,
		"id": "iso-svc",
		"name": "Isolated Service",
		"description": "Verifies Hub sensitive env stripping.",
		"kind": "service",
		"version": "1.0.0",
		"start_cmd": ["${PLUGIN_DIR}/ctl.sh"],
		"status_cmd": ["${PLUGIN_DIR}/ctl.sh"],
		"config_schema": [
			{"key": "own_secret", "label": "Own Secret", "type": "secret", "env": "ISO_OWN_SECRET"}
		]
	}`
	if err := os.WriteFile(filepath.Join(plugDir, "plugin.json"), []byte(mf), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.sup.plugins.Action(context.Background(), "iso-svc", "start"); err != nil {
		t.Fatalf("start iso-svc: %v", err)
	}
	rawEnv, err := os.ReadFile(envDump)
	if err != nil {
		t.Fatalf("read env dump: %v", err)
	}
	envText := "\n" + string(rawEnv) + "\n"
	for _, leaked := range []string{
		"COLLIE_TOKEN=",
		"hub_master_secret_should_not_leak",
		"COLLIE_AUTH_TOKEN=",
		"hub_auth_secret_should_not_leak",
		"COLLIE_URL=",
		"HERDR_SOCKET_PATH=",
		"HERDR_PANE_ID=",
		"other_plugin_secret_222",
	} {
		if strings.Contains(envText, leaked) {
			t.Fatalf("runPluginCmd leaked %q into subprocess env:\n%s", leaked, envText)
		}
	}
	for _, expected := range []string{
		"\nISO_OWN_SECRET=iso_own_secret_value_111\n",
		"\nCOLLIE_PLUGIN_ID=iso-svc\n",
		"\nCOLLIE_PLUGIN_DIR=",
		"\nCOLLIE_CONFIG_FILE=",
		"\nCOLLIE_DIR=",
		"\nPATH=",
	} {
		if !strings.Contains(envText, expected) {
			t.Fatalf("runPluginCmd missing expected %q in subprocess env:\n%s", expected, envText)
		}
	}

	// Also verify CLIProvider.runCmdWithInput strips COLLIE_TOKEN & HERDR_SOCKET_PATH.
	prov, err := buildCLIProviderFromSpec(CLIProviderSpec{
		Kind:    "env-check-prov",
		Name:    "Env Check Provider",
		Probe:   CLIProbeSpec{Cmd: []string{"sh", "-c", "env"}},
		PollCmd: []string{"echo", "[]"},
	}, "")
	if err != nil {
		t.Fatalf("buildCLIProviderFromSpec: %v", err)
	}
	provOut, err := prov.runCmdWithInput(context.Background(), []string{"sh", "-c", "env"}, nil)
	if err != nil {
		t.Fatalf("CLIProvider runCmdWithInput: %v", err)
	}
	if strings.Contains(string(provOut), "COLLIE_TOKEN=") || strings.Contains(string(provOut), "HERDR_SOCKET_PATH=") {
		t.Fatalf("CLIProvider leaked Hub env vars:\n%s", string(provOut))
	}
}

func TestPluginUpgradeDiffDetection(t *testing.T) {
	t.Parallel()
	mgr := newLocalPluginManager(t.TempDir(), t.TempDir(), nil, nil, nil)

	base := LocalPluginManifest{
		SchemaVersion: 2,
		ID:            "diff-demo",
		Name:          "Diff Demo",
		Description:   "Base version",
		Kind:          "service",
		Version:       "1.0.0",
		StatusCmd:     []string{"${PLUGIN_DIR}/ctl.sh", "status"},
		StartCmd:      []string{"${PLUGIN_DIR}/ctl.sh", "start"},
		StopCmd:       []string{"${PLUGIN_DIR}/ctl.sh", "stop"},
		Permissions: &LocalPluginPermissions{
			Access:            "read_only",
			HubScopes:         []string{"channel:reply"},
			Network:           []string{"api.example.com"},
			WriteConfirmation: "owner_only",
		},
	}

	// 1) Identical manifest -> no diff
	same := base
	dSame := mgr.computePluginManifestDiff(&base, &same)
	if dSame.HasChanges || dSame.RequiresConfirmation || len(dSame.Changes) != 0 {
		t.Fatalf("expected no changes for identical manifest, got %+v", dSame)
	}

	// 2) Safe downgrade (remove stop_cmd, narrow access to read_only) -> HasChanges=true, RequiresConfirmation=false
	safer := base
	safer.StopCmd = nil
	safer.Permissions = &LocalPluginPermissions{
		Access:            "read_only",
		HubScopes:         []string{"channel:reply"},
		Network:           []string{"api.example.com"},
		WriteConfirmation: "always",
	}
	dSafer := mgr.computePluginManifestDiff(&base, &safer)
	if !dSafer.HasChanges || dSafer.RequiresConfirmation {
		t.Fatalf("expected HasChanges=true RequiresConfirmation=false for non-escalating diff, got %+v", dSafer)
	}

	// 3) Escalating changes: new install_cmd, modified start_cmd, read_only->read_write, new hub_scope, new network domain, relaxed write_confirmation
	risky := base
	risky.InstallCmd = []string{"${PLUGIN_DIR}/install.sh"}
	risky.StartCmd = []string{"${PLUGIN_DIR}/ctl.sh", "start", "--privileged"}
	risky.Permissions = &LocalPluginPermissions{
		Access:            "read_write",
		HubScopes:         []string{"channel:reply", "channel:human"},
		Network:           []string{"api.example.com", "evil.example.net"},
		WriteConfirmation: "none",
	}
	dRisky := mgr.computePluginManifestDiff(&base, &risky)
	if !dRisky.HasChanges || !dRisky.RequiresConfirmation {
		t.Fatalf("expected HasChanges=true & RequiresConfirmation=true, got %+v", dRisky)
	}
	gotFields := map[string]string{}
	for _, ch := range dRisky.Changes {
		gotFields[ch.Field] = ch.Category
	}
	for field, wantCat := range map[string]string{
		"install_cmd":                    "command_added",
		"start_cmd":                      "command_changed",
		"permissions.access":             "permission_escalated",
		"permissions.hub_scopes":         "permission_escalated",
		"permissions.network":            "permission_escalated",
		"permissions.write_confirmation": "permission_escalated",
	} {
		if gotFields[field] != wantCat {
			t.Fatalf("diff field %q: got category %q, want %q (all changes: %+v)", field, gotFields[field], wantCat, dRisky.Changes)
		}
	}
}

func TestPluginManifestV2ValidateAndDoctor(t *testing.T) {
	// Uses injectable version/bin probe overrides, so keep serial.
	origVer := pluginCurrentVersionFn
	origOS := pluginCurrentOSFn
	origLook := pluginLookPathFn
	origProbe := pluginProbeBinVersionFn
	t.Cleanup(func() {
		pluginCurrentVersionFn = origVer
		pluginCurrentOSFn = origOS
		pluginLookPathFn = origLook
		pluginProbeBinVersionFn = origProbe
	})

	pluginCurrentVersionFn = func() string { return "v0.3.6" }
	pluginCurrentOSFn = func() string { return runtime.GOOS }
	pluginLookPathFn = resolvePluginCommand
	pluginProbeBinVersionFn = func(binPath string) string {
		if strings.HasSuffix(binPath, "/sh") || filepath.Base(binPath) == "sh" {
			return "3.11.4"
		}
		return ""
	}

	// 1) Manifest validation accepts valid v2 fields and rejects malformed v2 fields.
	validV2 := LocalPluginManifest{
		SchemaVersion:    2,
		ID:               "v2-demo",
		Name:             "V2 Demo",
		Description:      "Manifest v2 validation test.",
		Kind:             "service",
		Version:          "1.0.0",
		MinCollieVersion: "0.3.5",
		Author:           "community-dev",
		License:          "MIT",
		Repository:       "https://github.com/example/collie-plugin-demo",
		Keywords:         []string{"demo", "v2"},
		Requires: &LocalPluginRequires{
			OS:          []string{"linux", "darwin"},
			Bins:        []string{"sh"},
			MinVersions: map[string]string{"sh": "3.10"},
		},
		Permissions: &LocalPluginPermissions{
			Access:            "read_only",
			HubScopes:         []string{"channel:reply"},
			Network:           []string{"api.example.com"},
			WriteConfirmation: "owner_only",
		},
		DoctorCmd: []string{"${PLUGIN_DIR}/doctor.sh"},
	}
	if err := validateLocalPluginManifest(&validV2, "v2-demo"); err != nil {
		t.Fatalf("valid v2 manifest rejected: %v", err)
	}

	badCases := []struct {
		name string
		mod  func(*LocalPluginManifest)
		want string
	}{
		{"unsupported schema_version", func(m *LocalPluginManifest) { m.SchemaVersion = 9 }, "unsupported schema_version"},
		{"negative schema_version", func(m *LocalPluginManifest) { m.SchemaVersion = -1 }, "unsupported schema_version"},
		{"bad min_collie_version", func(m *LocalPluginManifest) { m.MinCollieVersion = "next" }, "min_collie_version"},
		{"insecure repository", func(m *LocalPluginManifest) { m.Repository = "http://example.com/a" }, "repository"},
		{"bad requires os", func(m *LocalPluginManifest) { m.Requires = &LocalPluginRequires{OS: []string{"plan9"}} }, "requires.os"},
		{"shell metachar in requires bin", func(m *LocalPluginManifest) { m.Requires = &LocalPluginRequires{Bins: []string{"sh;evil"}} }, "requires.bins"},
		{"bad min_version value", func(m *LocalPluginManifest) {
			m.Requires = &LocalPluginRequires{MinVersions: map[string]string{"sh": "latest"}}
		}, "requires.min_versions"},
		{"bad permissions access", func(m *LocalPluginManifest) { m.Permissions = &LocalPluginPermissions{Access: "root"} }, "permissions.access"},
		{"bad hub_scope", func(m *LocalPluginManifest) {
			m.Permissions = &LocalPluginPermissions{HubScopes: []string{"BAD SCOPE"}}
		}, "permissions.hub_scopes"},
		{"bad write_confirmation", func(m *LocalPluginManifest) { m.Permissions = &LocalPluginPermissions{WriteConfirmation: "maybe"} }, "permissions.write_confirmation"},
		{"bad doctor_cmd", func(m *LocalPluginManifest) { m.DoctorCmd = []string{"sh -c bad"} }, "doctor_cmd"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			cp := validV2
			tc.mod(&cp)
			err := validateLocalPluginManifest(&cp, "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}

	// 2) ValidatePluginDir: valid v2 dir + unknown field warn vs --strict fail + missing bin fail + min_collie_version fail.
	s, home, collieDir := newTestPluginServer(t)
	r, out, _ := newTestPluginCLIRunner(t, s, home, collieDir, home)

	plugDir := filepath.Join(home, "dev-v2")
	writeTestExecutable(t, filepath.Join(plugDir, "ctl.sh"), "#!/bin/sh\necho ok\n")
	writeJSON := func(dir, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Valid v2 with an unknown future field: default validate passes (with warning), --strict fails.
	writeJSON(plugDir, `{
		"schema_version": 2,
		"id": "dev-v2",
		"name": "Dev V2",
		"description": "Valid v2 plugin with forward-compat unknown field.",
		"kind": "service",
		"version": "1.0.0",
		"min_collie_version": "0.3.5",
		"requires": {"os": ["`+runtime.GOOS+`"], "bins": ["sh"], "min_versions": {"sh": "3.10"}},
		"permissions": {"access": "read_only", "network": ["api.example.com"]},
		"status_cmd": ["${PLUGIN_DIR}/ctl.sh"],
		"future_extension_field": true
	}`)

	out.Reset()
	if err := r.run([]string{"validate", plugDir}); err != nil {
		t.Fatalf("validate (non-strict) should pass with unknown field warning, got err=%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "future_extension_field") {
		t.Fatalf("expected unknown field warning in validate output:\n%s", out.String())
	}

	out.Reset()
	if err := r.run([]string{"validate", "--strict", plugDir}); err == nil {
		t.Fatalf("validate --strict must fail on unknown field, got output:\n%s", out.String())
	}

	// Missing prerequisite binary fails validate.
	writeJSON(plugDir, `{
		"schema_version": 2,
		"id": "dev-v2",
		"name": "Dev V2",
		"description": "Missing prerequisite binary.",
		"kind": "service",
		"version": "1.0.0",
		"requires": {"bins": ["definitely_missing_binary_for_collie_test_999"]},
		"permissions": {"access": "read_only"}
	}`)
	out.Reset()
	if err := r.run([]string{"validate", plugDir}); err == nil {
		t.Fatalf("validate must fail when requires.bins is missing, output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "definitely_missing_binary_for_collie_test_999") {
		t.Fatalf("expected missing binary name in validate output:\n%s", out.String())
	}

	// min_collie_version higher than current Collie version fails validate.
	writeJSON(plugDir, `{
		"schema_version": 2,
		"id": "dev-v2",
		"name": "Dev V2",
		"description": "Requires newer collie.",
		"kind": "service",
		"version": "1.0.0",
		"min_collie_version": "0.9.0",
		"permissions": {"access": "read_only"}
	}`)
	out.Reset()
	if err := r.run([]string{"validate", plugDir}); err == nil {
		t.Fatalf("validate must fail when min_collie_version > current collie version")
	}
	if !strings.Contains(out.String(), "requires collie >= 0.9.0") {
		t.Fatalf("expected min_collie_version failure message, got:\n%s", out.String())
	}

	// requires.min_versions higher than probed version fails validate.
	writeJSON(plugDir, `{
		"schema_version": 2,
		"id": "dev-v2",
		"name": "Dev V2",
		"description": "Requires newer sh.",
		"kind": "service",
		"version": "1.0.0",
		"requires": {"bins": ["sh"], "min_versions": {"sh": "4.0"}},
		"permissions": {"access": "read_only"}
	}`)
	out.Reset()
	if err := r.run([]string{"validate", plugDir}); err == nil {
		t.Fatalf("validate must fail when bin version < requires.min_versions")
	}
	if !strings.Contains(out.String(), "3.11.4 < required 4.0") {
		t.Fatalf("expected min_versions failure message, got:\n%s", out.String())
	}

	// 3) Doctor catches missing requires.bins and failing doctor_cmd via Hub API.
	instDir := filepath.Join(collieDir, "plugins", "bad-doc")
	writeTestExecutable(t, filepath.Join(instDir, "ctl.sh"), "#!/bin/sh\necho '{\"state\":\"running\",\"summary\":\"up\"}'\nexit 0\n")
	writeTestExecutable(t, filepath.Join(instDir, "doc.sh"), "#!/bin/sh\necho 'missing oauth token' >&2\nexit 1\n")
	writeJSON(instDir, `{
		"schema_version": 2,
		"id": "bad-doc",
		"name": "Bad Doctor",
		"description": "Installed plugin with missing bin and failing doctor_cmd.",
		"kind": "service",
		"version": "1.0.0",
		"min_collie_version": "0.3.5",
		"requires": {"bins": ["definitely_missing_binary_for_collie_test_999"]},
		"permissions": {"access": "read_only"},
		"status_cmd": ["${PLUGIN_DIR}/ctl.sh"],
		"doctor_cmd": ["${PLUGIN_DIR}/doc.sh"]
	}`)

	out.Reset()
	err := r.run([]string{"doctor", "bad-doc"})
	if err == nil {
		t.Fatalf("doctor must return error for unhealthy plugin, output:\n%s", out.String())
	}
	for _, want := range []string{"definitely_missing_binary_for_collie_test_999", "doctor_cmd", "missing oauth token"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("doctor output missing %q:\n%s", want, out.String())
		}
	}
}

func TestPluginCLIEndToEndLifecycleAndConfirmations(t *testing.T) {
	t.Parallel()
	s, home, collieDir := newTestPluginServer(t)

	// Prepare a local source directory for a v2 service plugin.
	srcParent := t.TempDir()
	srcDir := filepath.Join(srcParent, "my-svc")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ctlScript := `#!/bin/sh
STATE_FILE="${COLLIE_PLUGIN_DIR}/running.state"
LOG_FILE="${COLLIE_PLUGIN_DIR}/svc.log"
case "$1" in
  status)
    if [ -f "$STATE_FILE" ]; then
      printf '{"state":"running","summary":"PID 1234 · ok","pid":1234,"uptime_sec":120}\n'
      exit 0
    fi
    printf '{"state":"stopped","summary":"stopped"}\n'
    exit 3
    ;;
  start)
    echo "on" > "$STATE_FILE"
    echo "INFO started ok" >> "$LOG_FILE"
    echo "started"
    exit 0
    ;;
  stop)
    rm -f "$STATE_FILE"
    echo "INFO stopped ok" >> "$LOG_FILE"
    echo "stopped"
    exit 0
    ;;
  doctor)
    echo "all self-checks passed"
    exit 0
    ;;
  install)
    echo "installed" > "${COLLIE_PLUGIN_DIR}/install.flag"
    echo "install hook ran"
    exit 0
    ;;
esac
exit 1
`
	writeTestExecutable(t, filepath.Join(srcDir, "ctl.sh"), ctlScript)
	v1Manifest := `{
		"schema_version": 2,
		"id": "cli-svc",
		"name": "CLI Demo Service",
		"description": "End-to-end CLI lifecycle test plugin.",
		"kind": "service",
		"version": "1.0.0",
		"author": "tester",
		"license": "MIT",
		"requires": {"os": ["` + runtime.GOOS + `"], "bins": ["sh"]},
		"permissions": {
			"access": "read_only",
			"network": ["api.example.com"],
			"write_confirmation": "owner_only"
		},
		"status_cmd": ["${PLUGIN_DIR}/ctl.sh", "status"],
		"start_cmd": ["${PLUGIN_DIR}/ctl.sh", "start"],
		"stop_cmd": ["${PLUGIN_DIR}/ctl.sh", "stop"],
		"doctor_cmd": ["${PLUGIN_DIR}/ctl.sh", "doctor"],
		"logs": {"type": "file", "path": "${PLUGIN_DIR}/svc.log", "tail_lines": 50}
	}`
	if err := os.WriteFile(filepath.Join(srcDir, "plugin.json"), []byte(v1Manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	r, out, _ := newTestPluginCLIRunner(t, s, home, collieDir, srcParent)

	// 1) Empty list
	if err := r.run([]string{"ls"}); err != nil {
		t.Fatalf("ls empty: %v", err)
	}
	if !strings.Contains(out.String(), "No plugins installed") {
		t.Fatalf("expected empty list hint, got:\n%s", out.String())
	}

	// 2) `add ./my-svc` declined via interactive "n" must NOT install!
	out.Reset()
	r.in = strings.NewReader("n\n")
	if err := r.run([]string{"add", "./my-svc"}); err != nil {
		t.Fatalf("add canceled returned error: %v", err)
	}
	for _, want := range []string{"Source:", "Compatibility & Prerequisites:", "Permissions:", "read_only", "Commands:", "start_cmd:", "Install canceled."} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("add preview missing %q:\n%s", want, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(collieDir, "plugins", "cli-svc")); !os.IsNotExist(err) {
		t.Fatalf("plugin must NOT be installed when user answered 'n'")
	}

	// 3) `add ./my-svc` confirmed via interactive "y" installs cleanly.
	out.Reset()
	r.in = strings.NewReader("y\n")
	if err := r.run([]string{"add", "./my-svc"}); err != nil {
		t.Fatalf("add confirmed failed: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "✓ Installed cli-svc v1.0.0") {
		t.Fatalf("expected install confirmation, got:\n%s", out.String())
	}

	// 4) `ls` & `info cli-svc`
	out.Reset()
	if err := r.run([]string{"ls", "--refresh"}); err != nil {
		t.Fatalf("ls failed: %v", err)
	}
	if !strings.Contains(out.String(), "cli-svc") || !strings.Contains(out.String(), "1.0.0") {
		t.Fatalf("ls missing cli-svc:\n%s", out.String())
	}

	out.Reset()
	if err := r.run([]string{"info", "cli-svc"}); err != nil {
		t.Fatalf("info failed: %v", err)
	}
	for _, want := range []string{"ID:           cli-svc", "Author:       tester", "access:             read_only", "start_cmd:"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("info output missing %q:\n%s", want, out.String())
		}
	}

	// 5) `start`, `logs`, `restart`, `stop`, `disable`, `enable`
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"start", "cli-svc"}, "state=connected"},
		{[]string{"logs", "cli-svc", "--lines", "10"}, "INFO started ok"},
		{[]string{"restart", "cli-svc"}, "state=connected"},
		{[]string{"stop", "cli-svc"}, "state=disabled"},
		{[]string{"enable", "cli-svc"}, "state=connected"},
		{[]string{"disable", "cli-svc"}, "state=disabled"},
		{[]string{"enable", "cli-svc"}, "state=connected"},
	} {
		out.Reset()
		if err := r.run(tc.args); err != nil {
			t.Fatalf("plugin %v failed: %v\n%s", tc.args, err, out.String())
		}
		if !strings.Contains(out.String(), tc.want) {
			t.Fatalf("plugin %v output missing %q:\n%s", tc.args, tc.want, out.String())
		}
	}

	// 6) `doctor cli-svc` reports healthy (including doctor_cmd)
	out.Reset()
	if err := r.run([]string{"doctor", "cli-svc"}); err != nil {
		t.Fatalf("doctor cli-svc failed: %v\n%s", err, out.String())
	}
	for _, want := range []string{"healthy", "requires.bin:sh", "doctor_cmd", "all self-checks passed"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("doctor output missing %q:\n%s", want, out.String())
		}
	}

	// 7) `update cli-svc` when unchanged -> already up to date.
	out.Reset()
	r.in = strings.NewReader("")
	if err := r.run([]string{"update", "cli-svc"}); err != nil {
		t.Fatalf("update unchanged failed: %v", err)
	}
	if !strings.Contains(out.String(), "already up to date") {
		t.Fatalf("expected already up to date message, got:\n%s", out.String())
	}

	// 8) Upgrade with new install_cmd, modified start_cmd, and read_only -> read_write permission escalation!
	v2Manifest := `{
		"schema_version": 2,
		"id": "cli-svc",
		"name": "CLI Demo Service",
		"description": "Upgraded with new install_cmd and read_write permissions.",
		"kind": "service",
		"version": "1.1.0",
		"author": "tester",
		"license": "MIT",
		"requires": {"os": ["` + runtime.GOOS + `"], "bins": ["sh"]},
		"permissions": {
			"access": "read_write",
			"hub_scopes": ["channel:human"],
			"network": ["api.example.com", "hooks.example.org"],
			"write_confirmation": "owner_only"
		},
		"install_cmd": ["${PLUGIN_DIR}/ctl.sh", "install"],
		"status_cmd": ["${PLUGIN_DIR}/ctl.sh", "status"],
		"start_cmd": ["${PLUGIN_DIR}/ctl.sh", "start", "--extra"],
		"stop_cmd": ["${PLUGIN_DIR}/ctl.sh", "stop"],
		"doctor_cmd": ["${PLUGIN_DIR}/ctl.sh", "doctor"],
		"logs": {"type": "file", "path": "${PLUGIN_DIR}/svc.log", "tail_lines": 50}
	}`
	if err := os.WriteFile(filepath.Join(srcDir, "plugin.json"), []byte(v2Manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	// Declining interactive prompt aborts update while highlighting high-risk diffs.
	out.Reset()
	r.in = strings.NewReader("n\n")
	if err := r.run([]string{"update", "cli-svc"}); err != nil {
		t.Fatalf("update canceled failed: %v", err)
	}
	for _, want := range []string{
		"1.0.0 -> 1.1.0",
		"Security Diff",
		"[HIGH]",
		"install_cmd",
		"start_cmd",
		"permissions.access",
		"permissions.hub_scopes",
		"WARNING: Candidate adds/modifies executable commands or escalates permissions",
		"Update canceled.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("update diff output missing %q:\n%s", want, out.String())
		}
	}
	// Verify still at 1.0.0.
	out.Reset()
	_ = r.run([]string{"info", "cli-svc"})
	if !strings.Contains(out.String(), "Version:      1.0.0") {
		t.Fatalf("canceled update should not have changed version:\n%s", out.String())
	}

	// Confirming with `--yes` applies update non-interactively.
	out.Reset()
	r.in = strings.NewReader("")
	if err := r.run([]string{"update", "cli-svc", "--yes"}); err != nil {
		t.Fatalf("update --yes failed: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "✓ Updated cli-svc -> v1.1.0") {
		t.Fatalf("expected updated 1.1.0 output, got:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(collieDir, "plugins", "cli-svc", "install.flag")); err != nil {
		t.Fatalf("expected install_cmd to run during update: %v", err)
	}

	// 9) `remove` (default keeps config backup) + re-add `--yes` + `remove --purge`.
	out.Reset()
	if err := r.run([]string{"remove", "cli-svc"}); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	if !strings.Contains(out.String(), "config backup preserved") {
		t.Fatalf("expected backup preserved notice:\n%s", out.String())
	}

	out.Reset()
	if err := r.run([]string{"add", "./my-svc", "--yes"}); err != nil {
		t.Fatalf("add --yes failed: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := r.run([]string{"remove", "cli-svc", "--purge"}); err != nil {
		t.Fatalf("remove --purge failed: %v", err)
	}
	if !strings.Contains(out.String(), "purged") {
		t.Fatalf("expected purge notice:\n%s", out.String())
	}
}

func TestPluginLegacyCompatV1ProvidersAgentsCLI(t *testing.T) {
	t.Parallel()
	s, home, collieDir := newTestPluginServer(t)

	// 1) Legacy v1 plugin (no schema_version, no min_collie_version, no requires, no permissions).
	v1Dir := filepath.Join(collieDir, "plugins", "legacy-v1-svc")
	writeTestExecutable(t, filepath.Join(v1Dir, "status.sh"), "#!/bin/sh\necho '{\"state\":\"running\",\"summary\":\"v1 ok\"}'\nexit 0\n")
	if err := os.WriteFile(filepath.Join(v1Dir, "plugin.json"), []byte(`{
		"id": "legacy-v1-svc",
		"name": "Legacy V1 Service",
		"description": "Original v1 manifest without v2 fields.",
		"kind": "service",
		"version": "0.1.0",
		"status_cmd": ["${PLUGIN_DIR}/status.sh"]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2) Legacy ~/.collie/providers/*.json and ~/.collie/agents/*.json.
	if err := os.MkdirAll(filepath.Join(collieDir, "providers"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(collieDir, "agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(collieDir, "providers", "old-git.json"), []byte(
		`{"kind":"old-git","name":"Old Git","probe":{"cmd":["sh","-c","echo ok"]},"poll_cmd":["echo","[]"]}`,
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(collieDir, "agents", "old-acp.json"), []byte(
		`{"id":"old-acp","label":"Old ACP","protocol":"acp","command":"sh"}`,
	), 0o600); err != nil {
		t.Fatal(err)
	}

	r, out, _ := newTestPluginCLIRunner(t, s, home, collieDir, home)

	// `ls` lists all 3 cleanly.
	if err := r.run([]string{"ls", "--refresh"}); err != nil {
		t.Fatalf("ls legacy plugins failed: %v", err)
	}
	for _, id := range []string{"legacy-v1-svc", "old-git", "old-acp"} {
		if !strings.Contains(out.String(), id) {
			t.Fatalf("ls missing legacy plugin %q:\n%s", id, out.String())
		}
	}

	// `info` works on both v1 plugin and legacy read-only projections.
	for _, id := range []string{"legacy-v1-svc", "old-git", "old-acp"} {
		out.Reset()
		if err := r.run([]string{"info", id}); err != nil {
			t.Fatalf("info %s failed: %v", id, err)
		}
		if !strings.Contains(out.String(), "ID:           "+id) {
			t.Fatalf("info %s unexpected output:\n%s", id, out.String())
		}
	}

	// `validate` passes on v1 plugin directory (even under --strict, since v1 does not require v2 permissions).
	out.Reset()
	if err := r.run([]string{"validate", "--strict", v1Dir}); err != nil {
		t.Fatalf("validate --strict on legacy v1 plugin failed: %v\n%s", err, out.String())
	}

	// `doctor` passes across all 3 (v1 plugin + legacy provider + legacy agent).
	out.Reset()
	if err := r.run([]string{"doctor"}); err != nil {
		t.Fatalf("doctor on legacy setup failed: %v\n%s", err, out.String())
	}
	for _, id := range []string{"legacy-v1-svc", "old-git", "old-acp"} {
		if !strings.Contains(out.String(), id) {
			t.Fatalf("doctor output missing %q:\n%s", id, out.String())
		}
	}

	// `disable` / `enable` works cleanly on v1 service plugin without start_cmd/stop_cmd.
	out.Reset()
	if err := r.run([]string{"disable", "legacy-v1-svc"}); err != nil {
		t.Fatalf("disable v1 plugin without stop_cmd failed: %v", err)
	}
	out.Reset()
	if err := r.run([]string{"enable", "legacy-v1-svc"}); err != nil {
		t.Fatalf("enable v1 plugin without start_cmd failed: %v", err)
	}
}

func TestPluginCLIEdgeCasesRefPackJSONAndCheck(t *testing.T) {
	t.Parallel()
	s, home, collieDir := newTestPluginServer(t)

	// 1) Verify `--ref` is forwarded verbatim to /api/super/plugins/install/preview.
	var capturedSource, capturedRef string
	out := &bytes.Buffer{}
	mockRunner := &pluginCLIRunner{
		callAPI: func(method, path string, body any, _ time.Duration) ([]byte, error) {
			if method == "POST" && path == "/api/super/plugins/install/preview" {
				m, _ := body.(map[string]any)
				capturedSource, _ = m["source"].(string)
				capturedRef, _ = m["ref"].(string)
				return json.Marshal(LocalPluginPreviewResponse{
					PreviewToken: "tok-ref-test",
					SourceType:   "git_https",
					ResolvedRef:  capturedRef,
					Commit:       "abc1234",
					Plugins: []LocalPluginPreviewManifest{{
						ID:             "ref-plug",
						Name:           "Ref Plug",
						Description:    "Test ref forwarding",
						Kind:           "service",
						Version:        "1.0.0",
						TargetDir:      "~/.collie/plugins/ref-plug",
						ManifestSHA256: "0123456789abcdef0123456789abcdef",
						Commands:       map[string][]string{"start_cmd": {"${PLUGIN_DIR}/run.sh"}},
					}},
				})
			}
			return nil, fmt.Errorf("unexpected API call: %s %s", method, path)
		},
		in:        strings.NewReader("n\n"),
		out:       out,
		errOut:    &bytes.Buffer{},
		collieDir: collieDir,
		home:      home,
		cwd:       home,
	}
	if err := mockRunner.run([]string{"add", "https://github.com/example/collie-plugin-ref.git", "--ref", "v1.2.0"}); err != nil {
		t.Fatalf("add --ref failed: %v", err)
	}
	if capturedSource != "https://github.com/example/collie-plugin-ref.git" || capturedRef != "v1.2.0" {
		t.Fatalf("expected source+ref forwarded, got source=%q ref=%q", capturedSource, capturedRef)
	}
	if !strings.Contains(out.String(), "ref=v1.2.0") || !strings.Contains(out.String(), "commit=abc1234") {
		t.Fatalf("preview output missing ref/commit:\n%s", out.String())
	}

	// 2) Multi-plugin pack validate + insecure 0666 manifest fail + --json output.
	packRoot := t.TempDir()
	_ = os.WriteFile(filepath.Join(packRoot, "collie-plugins.json"), []byte(`{"plugins":["p1/plugin.json","p2/plugin.json"]}`), 0o600)
	_ = os.MkdirAll(filepath.Join(packRoot, "p1"), 0o755)
	_ = os.MkdirAll(filepath.Join(packRoot, "p2"), 0o755)
	_ = os.WriteFile(filepath.Join(packRoot, "p1", "plugin.json"), []byte(`{
		"schema_version": 2,
		"id": "pack-one",
		"name": "Pack One",
		"description": "First plugin in pack.",
		"kind": "service",
		"version": "1.0.0",
		"permissions": {"access": "read_only"}
	}`), 0o600)
	p2Manifest := filepath.Join(packRoot, "p2", "plugin.json")
	_ = os.WriteFile(p2Manifest, []byte(`{
		"schema_version": 2,
		"id": "pack-two",
		"name": "Pack Two",
		"description": "Second plugin in pack with bad perms.",
		"kind": "service",
		"version": "1.0.0",
		"permissions": {"access": "read_only"}
	}`), 0o666)
	_ = os.Chmod(p2Manifest, 0o666)

	r, rOut, _ := newTestPluginCLIRunner(t, s, home, collieDir, packRoot)
	if err := r.run([]string{"validate", "--json"}); err == nil {
		t.Fatalf("expected pack validate to fail due to 0666 perms on p2/plugin.json")
	}
	var valRes []LocalPluginValidateResult
	if err := json.Unmarshal(rOut.Bytes(), &valRes); err != nil || len(valRes) != 2 {
		t.Fatalf("expected 2 JSON validate results, err=%v out=%s", err, rOut.String())
	}
	if !valRes[0].Valid || valRes[1].Valid {
		t.Fatalf("expected p1 valid & p2 invalid, got %+v", valRes)
	}

	// Fix perms -> pack validate passes.
	_ = os.Chmod(p2Manifest, 0o600)
	rOut.Reset()
	if err := r.run([]string{"validate", packRoot}); err != nil {
		t.Fatalf("pack validate after chmod failed: %v\n%s", err, rOut.String())
	}

	// 3) Install pack-one via --id and check `ls --json`, `info --json`, `doctor --json`, and `update --check`.
	rOut.Reset()
	if err := r.run([]string{"add", packRoot, "--id", "pack-one", "--yes"}); err != nil {
		t.Fatalf("add --id pack-one --yes failed: %v\n%s", err, rOut.String())
	}
	for _, args := range [][]string{
		{"ls", "--json"},
		{"info", "pack-one", "--json"},
		{"doctor", "pack-one", "--json"},
	} {
		rOut.Reset()
		if err := r.run(args); err != nil {
			t.Fatalf("plugin %v failed: %v\n%s", args, err, rOut.String())
		}
		if !json.Valid(rOut.Bytes()) {
			t.Fatalf("plugin %v did not emit valid JSON:\n%s", args, rOut.String())
		}
	}

	// Bump p1 version and run `update pack-one --check`: should preview without applying!
	_ = os.WriteFile(filepath.Join(packRoot, "p1", "plugin.json"), []byte(`{
		"schema_version": 2,
		"id": "pack-one",
		"name": "Pack One",
		"description": "Updated description.",
		"kind": "service",
		"version": "1.2.0",
		"permissions": {"access": "read_write"}
	}`), 0o600)
	rOut.Reset()
	if err := r.run([]string{"update", "pack-one", "--check"}); err != nil {
		t.Fatalf("update --check failed: %v\n%s", err, rOut.String())
	}
	if !strings.Contains(rOut.String(), "1.0.0 -> 1.2.0") || !strings.Contains(rOut.String(), "permissions.access") {
		t.Fatalf("update --check missing version/permission diff:\n%s", rOut.String())
	}
	rOut.Reset()
	_ = r.run([]string{"info", "pack-one"})
	if !strings.Contains(rOut.String(), "Version:      1.0.0") {
		t.Fatalf("update --check must not apply update:\n%s", rOut.String())
	}
}
