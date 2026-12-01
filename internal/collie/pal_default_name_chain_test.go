package collie

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLarkAuthUserName(t *testing.T) {
	t.Parallel()

	fullFixture := []byte(`{
  "ok": true,
  "identities": {
    "user": {
      "userId": "ou_fake_audit",
      "userName": "  林晓  ",
      "enName": "Lin Xiao"
    },
    "tenant": { "tenantName": "Example Org" }
  }
}`)

	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{name: "full real-shape document", raw: fullFixture, want: "林晓"},
		{name: "userName without surrounding spaces", raw: []byte(`{"identities":{"user":{"userName":"Alice"}}}`), want: "Alice"},
		{name: "missing identities", raw: []byte(`{"ok":true}`), want: ""},
		{name: "missing user block", raw: []byte(`{"identities":{"tenant":{"name":"x"}}}`), want: ""},
		{name: "empty userName", raw: []byte(`{"identities":{"user":{"userName":"   "}}}`), want: ""},
		{name: "malformed JSON", raw: []byte(`{not json`), want: ""},
		{name: "empty payload", raw: nil, want: ""},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := parseLarkAuthUserName(tc.raw); got != tc.want {
				t.Fatalf("parseLarkAuthUserName() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEmailLocalPartAndPrincipals(t *testing.T) {
	t.Parallel()

	if got := emailLocalPart("alice@example.com"); got != "alice" {
		t.Fatalf("emailLocalPart = %q, want alice", got)
	}
	if got := emailLocalPart("  bob.smith@mail.example.org "); got != "bob.smith" {
		t.Fatalf("emailLocalPart = %q, want bob.smith", got)
	}
	for _, bad := range []string{"", "no-at-sign", "@example.com", "alice@", "alice@@example.com"} {
		if got := emailLocalPart(bad); got != "" {
			t.Fatalf("emailLocalPart(%q) = %q, want empty", bad, got)
		}
	}

	got := emailDomainPrincipals("alice@acme.com")
	if len(got) != 1 || got[0] != "acme" {
		t.Fatalf("emailDomainPrincipals(alice@acme.com) = %v, want [acme]", got)
	}
	// Country-code TLD and generic infrastructure labels are stripped.
	got = emailDomainPrincipals("ops@mail.example.co.uk")
	if len(got) != 1 || got[0] != "example" {
		t.Fatalf("emailDomainPrincipals(mail.example.co.uk) = %v, want [example]", got)
	}
	got = emailDomainPrincipals("a@gmail.com")
	if len(got) != 1 || got[0] != "gmail" {
		t.Fatalf("emailDomainPrincipals(gmail.com) = %v, want [gmail]", got)
	}
	if got := emailDomainPrincipals("bad-email"); got != nil {
		t.Fatalf("emailDomainPrincipals(bad) = %v, want nil", got)
	}
}

func TestNameCollidesWithEmailDomain(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		cand  string
		email string
		want  bool
	}{
		{name: "exact company principal", cand: "acme", email: "alice@acme.com", want: true},
		{name: "case-insensitive", cand: "ACME", email: "alice@acme.com", want: true},
		{name: "separator-compacted variant", cand: "Acme-Corp", email: "bob@acmecorp.com", want: true},
		{name: "separator/dot variants compact-match", cand: "acme.corp", email: "bob@acme-corp.example", want: true},
		{name: "personal handle does not collide", cand: "linxia", email: "lin.xia@example.com", want: false},
		{name: "full dotted login tidied shape", cand: "lin.xia", email: "lin.xia@example.com", want: false},
		{name: "generic TLD-only domain has no principal", cand: "com", email: "a@com", want: false},
		{name: "no email", cand: "acme", email: "", want: false},
		{name: "empty candidate", cand: "  ", email: "a@acme.com", want: false},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := nameCollidesWithEmailDomain(tc.cand, tc.email); got != tc.want {
				t.Fatalf("nameCollidesWithEmailDomain(%q, %q) = %v, want %v", tc.cand, tc.email, got, tc.want)
			}
		})
	}
}

func TestResolveDefaultHubBaseNameChain(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		src      defaultNameSources
		wantBase string
		wantTier string
	}{
		{
			name: "p1 lark userName wins",
			src: defaultNameSources{
				LarkUserName: "  林晓  ",
				GitUserName:  "Lin Xiao",
				GitUserEmail: "lin@example.com",
				GECOSName:    "Root",
				LoginName:    "root",
				HostName:     "root-box",
			},
			wantBase: "林晓",
			wantTier: "lark",
		},
		{
			name: "p1 empty falls to p2 git name",
			src: defaultNameSources{
				LarkUserName: "",
				GitUserName:  "  Ada Lovelace  ",
			},
			wantBase: "Ada Lovelace",
			wantTier: "git_name",
		},
		{
			name: "p2 generic falls to p3 email local",
			src: defaultNameSources{
				GitUserName:  "admin",
				GitUserEmail: "alice@example.com",
			},
			wantBase: "alice",
			wantTier: "git_email",
		},
		{
			name: "p3 role mailbox filtered",
			src: defaultNameSources{
				GitUserEmail: "noreply@example.com",
				GECOSName:    "Grace Hopper",
			},
			wantBase: "Grace Hopper",
			wantTier: "os_gecos",
		},
		{
			name: "p3 company principal local collides and is skipped",
			src: defaultNameSources{
				GitUserEmail: "acme@acme.com",
				LoginName:    "ada",
			},
			wantBase: "ada",
			wantTier: "os_login",
		},
		{
			name: "p4 login company-domain collision skipped",
			src: defaultNameSources{
				GitUserEmail: "noreply@acme.com",
				LoginName:    "acme",
				HostName:     "localhost",
			},
			wantBase: "",
			wantTier: "",
		},
		{
			name: "task example shape: personal email local wins before OS company login",
			src: defaultNameSources{
				GitUserEmail: "alice@acme.com",
				LoginName:    "acme",
			},
			wantBase: "alice",
			wantTier: "git_email",
		},
		{
			name: "real-world dotted handle shape tidies and does not collide",
			src: defaultNameSources{
				GitUserEmail: "lin.xia@example.com",
				LoginName:    "lin.xia",
			},
			wantBase: "lin",
			wantTier: "git_email",
		},
		{
			name: "p4 GECOS generic skipped then login wins",
			src: defaultNameSources{
				GECOSName: "Administrator",
				LoginName: "ada",
			},
			wantBase: "ada",
			wantTier: "os_login",
		},
		{
			name: "macbook login generic skipped to host",
			src: defaultNameSources{
				LoginName: "macbook",
				HostName:  "mike-desk",
			},
			wantBase: "mike-desk",
			wantTier: "host",
		},
		{
			name: "work login generic skipped",
			src: defaultNameSources{
				LoginName: "work",
				HostName:  "",
			},
			wantBase: "",
			wantTier: "",
		},
		{
			name: "all sources unusable yields empty tier",
			src: defaultNameSources{
				GitUserName:  "root",
				GitUserEmail: "admin@noreply.example",
				GECOSName:    "ubuntu",
				LoginName:    "ec2-user",
				HostName:     "guest",
			},
			wantBase: "",
			wantTier: "",
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			base, tier := resolveDefaultHubBaseName(tc.src)
			if base != tc.wantBase {
				t.Fatalf("base = %q, want %q (tier=%q)", base, tc.wantBase, tier)
			}
			if tier != tc.wantTier {
				t.Fatalf("tier = %q, want %q (base=%q)", tier, tc.wantTier, base)
			}
		})
	}
}

// TestLarkUserNameRunnerFakeCLI exercises the production runner closure
// against a fake executable placed first on PATH.
func TestLarkUserNameRunnerFakeCLI(t *testing.T) {
	// Happy path: fake lark-cli emits the real JSON contract.
	bin := t.TempDir()
	script := filepath.Join(bin, "lark-cli")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s' '{\"identities\":{\"user\":{\"userName\":\"Fake Lark Name\"}}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got := larkUserNameRunner(); got != "Fake Lark Name" {
		t.Fatalf("larkUserNameRunner() = %q, want Fake Lark Name", got)
	}

	// Invalid JSON -> silent empty.
	badBin := t.TempDir()
	bad := filepath.Join(badBin, "lark-cli")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\necho 'not json'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", badBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got := larkUserNameRunner(); got != "" {
		t.Fatalf("invalid JSON: larkUserNameRunner() = %q, want empty", got)
	}

	// Non-zero exit -> silent empty.
	exitBin := t.TempDir()
	exitScript := filepath.Join(exitBin, "lark-cli")
	if err := os.WriteFile(exitScript, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", exitBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got := larkUserNameRunner(); got != "" {
		t.Fatalf("exit 1: larkUserNameRunner() = %q, want empty", got)
	}

	// No executable anywhere on the probed PATH/HOME -> silent empty.
	emptyBin := t.TempDir()
	fakeHome := t.TempDir()
	t.Setenv("PATH", emptyBin)
	t.Setenv("HOME", fakeHome)
	if got := larkUserNameRunner(); got != "" {
		t.Fatalf("missing CLI: larkUserNameRunner() = %q, want empty", got)
	}
}

// TestGitConfigRunnersFakeGit exercises the git-config runner closures
// against a fake git executable first on PATH, proving the real exec wiring
// (config --global --get <key>) and whitespace trimming.
func TestGitConfigRunnersFakeGit(t *testing.T) {
	bin := t.TempDir()
	script := filepath.Join(bin, "git")
	body := "#!/bin/sh\n" +
		"case \"$*\" in\n" +
		"  *user.name) printf '  Git Xiao Man  \\n' ;;\n" +
		"  *user.email) printf 'lin.xia@example.com\\n' ;;\n" +
		"  *) exit 1 ;;\n" +
		"esac\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got := gitUserNameRunner(); got != "Git Xiao Man" {
		t.Fatalf("gitUserNameRunner() = %q, want Git Xiao Man", got)
	}
	if got := gitUserEmailRunner(); got != "lin.xia@example.com" {
		t.Fatalf("gitUserEmailRunner() = %q, want lin.xia@example.com", got)
	}

	// git exiting non-zero (key absent / git missing) -> silent empty.
	emptyBin := t.TempDir()
	emptyGit := filepath.Join(emptyBin, "git")
	if err := os.WriteFile(emptyGit, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", emptyBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got := gitUserNameRunner(); got != "" {
		t.Fatalf("absent user.name: gitUserNameRunner() = %q, want empty", got)
	}
	if got := gitUserEmailRunner(); got != "" {
		t.Fatalf("absent user.email: gitUserEmailRunner() = %q, want empty", got)
	}
}

// TestPeerNameAutoMarkerLifecycle verifies the name_auto marker end-to-end
// through the owner HTTP API, a manager restart (reload), and the legacy
// no-marker compatibility path.
func TestPeerNameAutoMarkerLifecycle(t *testing.T) {
	injectEmptyIdentityProbes(t)

	newHarness := func(t *testing.T, label string) (*Server, *Super, *httptest.Server, string) {
		t.Helper()
		dir := t.TempDir()
		tok := "master-pal-" + label + "-0123456789abcdef"
		srv := &Server{
			herdr: newHerdr(filepath.Join(dir, "herdr.sock"), "pal-"+label, dir),
			token: tok,
			home:  dir,
		}
		sup, err := newSuper(srv, dir)
		if err != nil {
			t.Fatalf("newSuper(%s): %v", label, err)
		}
		t.Cleanup(func() { _ = sup.db.Close() })
		srv.sup = sup
		srv.auths = newAuth(sup.db, tok)
		ts := httptest.NewServer(srv.Routes())
		t.Cleanup(ts.Close)
		srv.publicURLs = []string{ts.URL}
		return srv, sup, ts, tok
	}

	doJSON := func(t *testing.T, ts *httptest.Server, tok, method, path string, body any) (int, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			rd = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, ts.URL+path, rd)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}

	// Hub A: fresh identity -> name_auto true; explicit save flips it.
	_, supA, tsA, tokA := newHarness(t, "marker-a")
	status, peers := doJSON(t, tsA, tokA, http.MethodGet, "/api/super/peers", nil)
	if status != http.StatusOK {
		t.Fatalf("GET peers status = %d", status)
	}
	if peers["name_auto"] != true {
		t.Fatalf("fresh hub name_auto = %v, want true (payload=%v)", peers["name_auto"], peers)
	}
	seedName, _ := peers["hub_name"].(string)
	if strings.TrimSpace(seedName) == "" {
		t.Fatal("fresh hub hub_name empty")
	}
	if got := supA.peers.NameAuto(); !got {
		t.Fatal("NameAuto() = false on fresh manager, want true")
	}

	status, saved := doJSON(t, tsA, tokA, http.MethodPost, "/api/super/peers/settings",
		map[string]any{"hub_name": "我的自定义名片"})
	if status != http.StatusOK {
		t.Fatalf("POST settings status = %d body=%v", status, saved)
	}
	if saved["name_auto"] != false {
		t.Fatalf("after save name_auto = %v, want false", saved["name_auto"])
	}
	if saved["hub_name"] != "我的自定义名片" {
		t.Fatalf("saved hub_name = %v", saved["hub_name"])
	}

	status, peers = doJSON(t, tsA, tokA, http.MethodGet, "/api/super/peers", nil)
	if peers["name_auto"] != false || peers["hub_name"] != "我的自定义名片" {
		t.Fatalf("reload GET peers = %v", peers)
	}

	// Restart simulation: a brand-new PeerManager over the same DB must load
	// the marker and preserve the manual name.
	pmReloaded := newPeerManager(supA, supA.db, supA.secrets)
	if pmReloaded.NameAuto() {
		t.Fatal("reloaded manager NameAuto() = true, want false")
	}
	if _, name, _ := pmReloaded.Identity(); name != "我的自定义名片" {
		t.Fatalf("reloaded identity name = %q", name)
	}

	// Legacy compatibility: marker row missing but peer_hub_name present ->
	// treated as confirmed (the old key was only written by explicit saves).
	if _, err := supA.db.Exec(`DELETE FROM kv WHERE k='peer_hub_name_confirmed'`); err != nil {
		t.Fatal(err)
	}
	pmLegacy := newPeerManager(supA, supA.db, supA.secrets)
	if pmLegacy.NameAuto() {
		t.Fatal("legacy persisted name without marker should be confirmed (NameAuto=false)")
	}
	if _, name, _ := pmLegacy.Identity(); name != "我的自定义名片" {
		t.Fatalf("legacy identity name = %q, want manual name preserved", name)
	}

	// Hub B: toggling Pals enabled without touching the name stays unconfirmed;
	// re-confirming the prefilled seed via a name save flips the marker.
	_, supB, tsB, tokB := newHarness(t, "marker-b")
	_, peersB := doJSON(t, tsB, tokB, http.MethodGet, "/api/super/peers", nil)
	if peersB["name_auto"] != true {
		t.Fatalf("hub B fresh name_auto = %v, want true", peersB["name_auto"])
	}
	status, toggled := doJSON(t, tsB, tokB, http.MethodPost, "/api/super/peers/settings",
		map[string]any{"enabled": true})
	if status != http.StatusOK {
		t.Fatalf("toggle status = %d", status)
	}
	if toggled["name_auto"] != true {
		t.Fatalf("toggle-only settings name_auto = %v, want true", toggled["name_auto"])
	}
	seedB, _ := peersB["hub_name"].(string)
	status, confirmed := doJSON(t, tsB, tokB, http.MethodPost, "/api/super/peers/settings",
		map[string]any{"hub_name": seedB})
	if status != http.StatusOK {
		t.Fatalf("reconfirm seed status = %d body=%v", status, confirmed)
	}
	if confirmed["name_auto"] != false {
		t.Fatalf("reconfirm seed name_auto = %v, want false", confirmed["name_auto"])
	}
	if supB.peers.NameAuto() {
		t.Fatal("NameAuto() after reconfirming seed = true, want false")
	}
}
