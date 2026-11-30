package collie

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ───────────────────────────────────────────────────────────────────────────
// v0.3.25 #t16540「三项一起上hub」backend contracts for the optional hub bio
// (≤80 runes) and per-peer note (≤120 runes): normalization/validation, the
// idempotent peers.note SQLite migration from a pre-note schema, owner API
// round-trips with *string presence semantics, the `collie peer note` /
// `collie peer config --bio` / `peer approve --note` CLI surface, compact v2
// invite bio transport, and the two-hub bio→initial-note propagation with
// approval-card name/note overrides.
// ───────────────────────────────────────────────────────────────────────────

func TestV0325BioNoteNormalizationAndValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		bio  string
		note string
	}{
		{name: "trim and collapse whitespace", in: "  你好\t世界\n再见  ", bio: "你好 世界 再见", note: "你好 世界 再见"},
		{name: "empty and whitespace-only", in: "  \n\t\v\f ", bio: "", note: ""},
		{name: "bio rune cap 80", in: strings.Repeat("简", 100), bio: strings.Repeat("简", peerBioMaxRunes), note: strings.Repeat("简", 100)},
		{name: "note rune cap 120", in: strings.Repeat("备", 130), bio: strings.Repeat("备", peerBioMaxRunes), note: strings.Repeat("备", peerNoteMaxRunes)},
		{name: "ascii length counts runes not bytes", in: strings.Repeat("a", 200), bio: strings.Repeat("a", peerBioMaxRunes), note: strings.Repeat("a", peerNoteMaxRunes)},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := normalizePeerBio(tc.in); got != tc.bio {
				t.Fatalf("normalizePeerBio() = %q (runes=%d), want %q (runes=%d)", got, len([]rune(got)), tc.bio, len([]rune(tc.bio)))
			}
			if got := normalizePeerNote(tc.in); got != tc.note {
				t.Fatalf("normalizePeerNote() = %q (runes=%d), want %q (runes=%d)", got, len([]rune(got)), tc.note, len([]rune(tc.note)))
			}
		})
	}

	if err := validatePeerBioLength(strings.Repeat("字", peerBioMaxRunes)); err != nil {
		t.Fatalf("bio at cap must be valid: %v", err)
	}
	if err := validatePeerBioLength(strings.Repeat("字", peerBioMaxRunes+1)); err == nil || !strings.Contains(err.Error(), "80") {
		t.Fatalf("bio over cap must error mentioning 80, got %v", err)
	}
	if err := validatePeerNoteLength(strings.Repeat("字", peerNoteMaxRunes)); err != nil {
		t.Fatalf("note at cap must be valid: %v", err)
	}
	if err := validatePeerNoteLength("   "); err != nil {
		t.Fatalf("blank note (clear) must be valid: %v", err)
	}
	if err := validatePeerNoteLength(strings.Repeat("字", peerNoteMaxRunes+1)); err == nil || !strings.Contains(err.Error(), "120") {
		t.Fatalf("note over cap must error mentioning 120, got %v", err)
	}
}

// TestV0325PeersNoteMigrationFromLegacySchema builds a pre-v0.3.25 peers table
// (12 columns, no note), inserts a row, then opens the DB through the real
// openDB/migrateDB path and verifies the additive ALTER is idempotent and the
// legacy row scans with note="" and remains writable.
func TestV0325PeersNoteMigrationFromLegacySchema(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "herd.db")

	legacyDB, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	_, err = legacyDB.Exec(`
CREATE TABLE peers (
    id TEXT PRIMARY KEY,
    hub_id TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    addrs TEXT NOT NULL DEFAULT '[]',
    mode TEXT NOT NULL DEFAULT 'advise',
    status TEXT NOT NULL DEFAULT 'active',
    inbound_hash TEXT NOT NULL DEFAULT '',
    protocol_ver INTEGER NOT NULL DEFAULT 1,
    last_ok_at INTEGER NOT NULL DEFAULT 0,
    last_active_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
INSERT INTO peers (id, hub_id, name, addrs, mode, status, created_at, updated_at)
VALUES ('p-legacy', 'hub-legacy', '老狗友', '["http://127.0.0.1:18080"]', 'advise', 'pending_incoming', 100, 200);
`)
	if err != nil {
		t.Fatalf("create legacy peers schema: %v", err)
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	db, err := openDB(path)
	if err != nil {
		t.Fatalf("openDB after legacy schema: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	hasNote, err := tableHasColumn(db, "peers", "note")
	if err != nil {
		t.Fatalf("tableHasColumn note: %v", err)
	}
	if !hasNote {
		t.Fatal("migration must add peers.note")
	}
	// Running migrateDB again must be a no-op (idempotent).
	if err := migrateDB(db); err != nil {
		t.Fatalf("second migrateDB must be idempotent: %v", err)
	}

	pm := &PeerManager{db: db}
	peers, err := pm.ListPeers()
	if err != nil {
		t.Fatalf("ListPeers after migration: %v", err)
	}
	if len(peers) != 1 {
		t.Fatalf("expected 1 legacy peer, got %d", len(peers))
	}
	got := peers[0]
	if got.ID != "p-legacy" || got.Name != "老狗友" || got.HubID != "hub-legacy" {
		t.Fatalf("legacy row corrupted by migration: %+v", got)
	}
	if got.Note != "" {
		t.Fatalf("legacy row note must default to empty, got %q", got.Note)
	}

	// The migrated column is writable and scanPeer picks the new value up.
	if _, err := db.Exec(`UPDATE peers SET note = ? WHERE id = ?`, "迁移后补上的备注", "p-legacy"); err != nil {
		t.Fatalf("update migrated note: %v", err)
	}
	peers, err = pm.ListPeers()
	if err != nil {
		t.Fatalf("ListPeers re-read: %v", err)
	}
	if peers[0].Note != "迁移后补上的备注" {
		t.Fatalf("migrated note read back = %q", peers[0].Note)
	}
}

// TestV0325PeerBioNoteOwnerAPI exercises the owner HTTP surface: hub bio
// read/write/normalize/clear/validation and per-peer note PATCH with
// absent-vs-empty pointer semantics, plus persistence across a manager reopen.
func TestV0325PeerBioNoteOwnerAPI(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "BioAPIHub")

	resp, raw := hub.doOwner("GET", "/api/super/peers", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET peers: %d %s", resp.StatusCode, raw)
	}
	if r := decodePeerList(t, raw); r.HubBio != "" {
		t.Fatalf("fresh hub bio must be empty, got %q", r.HubBio)
	}
	if got := hub.sup.peers.HubBio(); got != "" {
		t.Fatalf("HubBio() fresh = %q", got)
	}

	// Bio write goes through POST settings and is normalized to one line.
	resp, raw = hub.doOwner("POST", "/api/super/peers/settings", map[string]any{
		"bio": "  擅长\tGo 与\n分布式  ",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("settings bio: %d %s", resp.StatusCode, raw)
	}
	var settingsResp struct {
		OK      bool   `json:"ok"`
		HubBio  string `json:"hub_bio"`
		HubName string `json:"hub_name"`
	}
	if err := json.Unmarshal(raw, &settingsResp); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if settingsResp.HubBio != "擅长 Go 与 分布式" {
		t.Fatalf("settings hub_bio = %q", settingsResp.HubBio)
	}
	if settingsResp.HubName != "BioAPIHub" {
		t.Fatalf("bio-only update must preserve hub name, got %q", settingsResp.HubName)
	}
	if r := decodePeerList(t, mustGetList(t, hub)); r.HubBio != "擅长 Go 与 分布式" {
		t.Fatalf("list hub_bio = %q", r.HubBio)
	}
	if got := hub.sup.peers.HubBio(); got != "擅长 Go 与 分布式" {
		t.Fatalf("manager HubBio() = %q", got)
	}

	// Over-cap bio is a 400 with the rune limit in the message.
	resp, raw = hub.doOwner("POST", "/api/super/peers/settings", map[string]any{
		"bio": strings.Repeat("简", peerBioMaxRunes+1),
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(raw), "80") {
		t.Fatalf("over-cap bio expected 400 mentioning 80, got %d %s", resp.StatusCode, raw)
	}
	// The rejected write must not have changed the stored bio.
	if got := hub.sup.peers.HubBio(); got != "擅长 Go 与 分布式" {
		t.Fatalf("rejected bio write changed state to %q", got)
	}

	// Explicit empty bio clears and persists the empty kv value.
	resp, raw = hub.doOwner("POST", "/api/super/peers/settings", map[string]any{"bio": ""})
	if resp.StatusCode != 200 {
		t.Fatalf("clear bio: %d %s", resp.StatusCode, raw)
	}
	if r := decodePeerList(t, raw); r.HubBio != "" {
		t.Fatalf("cleared hub_bio = %q", r.HubBio)
	}
	var kvBio string
	if err := hub.sup.db.QueryRow(`SELECT v FROM kv WHERE k='peer_hub_bio'`).Scan(&kvBio); err != nil {
		t.Fatalf("read peer_hub_bio kv: %v", err)
	}
	if kvBio != "" {
		t.Fatalf("peer_hub_bio kv must be persisted as empty string, got %q", kvBio)
	}

	// A non-empty bio survives a full PeerManager reopen on the same HOME/DB.
	const restartBio = "重启后仍在的名片简介"
	if resp, raw = hub.doOwner("POST", "/api/super/peers/settings", map[string]any{"bio": restartBio}); resp.StatusCode != 200 {
		t.Fatalf("set restart bio: %d %s", resp.StatusCode, raw)
	}
	srv2 := &Server{
		herdr: newHerdr(filepath.Join(hub.dir, "herdr.sock"), "BioAPIHub-restart", hub.dir),
		token: hub.token,
		home:  hub.dir,
	}
	sup2, err := newSuper(srv2, hub.dir)
	if err != nil {
		t.Fatalf("reopen super on same dir: %v", err)
	}
	t.Cleanup(func() { _ = sup2.db.Close() })
	if got := sup2.peers.HubBio(); got != restartBio {
		t.Fatalf("reopened manager HubBio() = %q, want %q", got, restartBio)
	}

	// Per-peer note PATCH semantics.
	const pid = "peer-bio-api"
	now := time.Now().Unix()
	if err := hub.sup.peers.savePeer(&Peer{
		ID: pid, HubID: "hub_remote_bio_api", Name: "旧名字", Note: "种子备注",
		Addrs: []string{"http://127.0.0.1:18080"}, Mode: "advise", Status: "active",
		ProtocolVer: 1, LastOKAt: now, LastActiveAt: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("seed peer: %v", err)
	}

	resp, raw = hub.doOwner("PATCH", "/api/super/peers/"+pid, map[string]any{"note": "API 新备注 🐶"})
	if resp.StatusCode != 200 {
		t.Fatalf("PATCH note: %d %s", resp.StatusCode, raw)
	}
	var upd struct {
		OK   bool     `json:"ok"`
		Peer PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &upd); err != nil || !upd.OK || upd.Peer.Note != "API 新备注 🐶" {
		t.Fatalf("PATCH note response unexpected: %s", raw)
	}
	if got, _ := hub.sup.peers.GetPeer(pid); got.Note != "API 新备注 🐶" {
		t.Fatalf("persisted note = %q", got.Note)
	}

	// Explicit empty string clears.
	resp, raw = hub.doOwner("PATCH", "/api/super/peers/"+pid, map[string]any{"note": ""})
	if resp.StatusCode != 200 {
		t.Fatalf("PATCH clear note: %d %s", resp.StatusCode, raw)
	}
	if got, _ := hub.sup.peers.GetPeer(pid); got.Note != "" {
		t.Fatalf("note after clear = %q", got.Note)
	}

	// Over-cap note -> 400.
	resp, raw = hub.doOwner("PATCH", "/api/super/peers/"+pid, map[string]any{"note": strings.Repeat("字", peerNoteMaxRunes+1)})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(raw), "120") {
		t.Fatalf("over-cap note expected 400 mentioning 120, got %d %s", resp.StatusCode, raw)
	}

	// A PATCH that omits note entirely must leave the stored note untouched
	// (the *string presence contract), and a name-only PATCH works alongside.
	if resp, raw = hub.doOwner("PATCH", "/api/super/peers/"+pid, map[string]any{"note": "保留我"}); resp.StatusCode != 200 {
		t.Fatalf("set preserve note: %d %s", resp.StatusCode, raw)
	}
	resp, raw = hub.doOwner("PATCH", "/api/super/peers/"+pid, map[string]any{"name": "只改名字"})
	if resp.StatusCode != 200 {
		t.Fatalf("name-only PATCH: %d %s", resp.StatusCode, raw)
	}
	got, err := hub.sup.peers.GetPeer(pid)
	if err != nil || got == nil {
		t.Fatalf("reload peer: %v", err)
	}
	if got.Name != "只改名字" || got.Note != "保留我" {
		t.Fatalf("name-only PATCH must preserve note: name=%q note=%q", got.Name, got.Note)
	}

	// Unknown peer -> 404.
	resp, raw = hub.doOwner("PATCH", "/api/super/peers/peer-does-not-exist", map[string]any{"note": "x"})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("PATCH unknown peer expected 404, got %d %s", resp.StatusCode, raw)
	}
}

func mustGetList(t *testing.T, h *testPeerHub) []byte {
	t.Helper()
	resp, raw := h.doOwner("GET", "/api/super/peers", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET peers: %d %s", resp.StatusCode, raw)
	}
	return raw
}

type peerListResp struct {
	HubBio string     `json:"hub_bio"`
	Peers  []PeerView `json:"peers"`
}

func decodePeerList(t *testing.T, raw []byte) peerListResp {
	t.Helper()
	var r peerListResp
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatalf("decode peer list: %v raw=%s", err, raw)
	}
	return r
}

// TestV0325ParsePeerNoteAndConfigBio is the pure parser coverage for the new
// CLI flags/command, including the empty-note clear and rune caps.
func TestV0325ParsePeerNoteAndConfigBio(t *testing.T) {
	t.Parallel()

	pid, note, err := parsePeerNote([]string{"  peer-1  ", "  一句备注 🐕  "})
	if err != nil || pid != "peer-1" || note != "一句备注 🐕" {
		t.Fatalf("parsePeerNote happy = (%q,%q,%v)", pid, note, err)
	}
	if _, note, err := parsePeerNote([]string{"peer-1", ""}); err != nil || note != "" {
		t.Fatalf("empty note must parse as clear: note=%q err=%v", note, err)
	}
	if _, _, err := parsePeerNote([]string{"peer-1"}); err == nil || !strings.Contains(err.Error(), "usage: collie peer note") {
		t.Fatalf("one arg should be usage error, got %v", err)
	}
	if _, _, err := parsePeerNote([]string{"peer-1", "a", "b"}); err == nil {
		t.Fatal("three args should be usage error")
	}
	if _, _, err := parsePeerNote([]string{"   ", "x"}); err == nil || !strings.Contains(err.Error(), "peer_id must not be empty") {
		t.Fatalf("blank pid should error, got %v", err)
	}
	if _, _, err := parsePeerNote([]string{"peer-1", strings.Repeat("备", peerNoteMaxRunes+1)}); err == nil || !strings.Contains(err.Error(), "120") {
		t.Fatalf("over-cap note should mention 120, got %v", err)
	}

	payload, hasUpdate, err := parsePeerConfig(nil)
	if err != nil || hasUpdate || payload != nil {
		t.Fatalf("no config flags should be a no-op: payload=%v has=%v err=%v", payload, hasUpdate, err)
	}
	payload, hasUpdate, err = parsePeerConfig([]string{"--bio", "  CLI 简介  "})
	if err != nil || !hasUpdate || payload["bio"] != "CLI 简介" {
		t.Fatalf("parsePeerConfig --bio = %v has=%v err=%v", payload, hasUpdate, err)
	}
	payload, hasUpdate, err = parsePeerConfig([]string{"--bio", ""})
	if err != nil || !hasUpdate {
		t.Fatalf("empty --bio must be an explicit update: %v", err)
	}
	if b, _ := payload["bio"].(string); b != "" {
		t.Fatalf("empty --bio payload = %q", b)
	}
	payload, _, err = parsePeerConfig([]string{"--name", "  我的边牧  ", "--bio", "擅长测试", "--mode", "notify"})
	if err != nil {
		t.Fatalf("combined config flags: %v", err)
	}
	if payload["hub_name"] != "我的边牧" || payload["bio"] != "擅长测试" || payload["default_mode"] != "notify" {
		t.Fatalf("combined payload unexpected: %+v", payload)
	}
	if _, _, err := parsePeerConfig([]string{"--bio", strings.Repeat("简", peerBioMaxRunes+1)}); err == nil || !strings.Contains(err.Error(), "80") {
		t.Fatalf("over-cap --bio should mention 80, got %v", err)
	}
	if _, _, err := parsePeerConfig([]string{"--enable", "--disable"}); err == nil {
		t.Fatal("--enable and --disable together must error")
	}
	if _, _, err := parsePeerConfig([]string{"bogus-positional"}); err == nil || !strings.Contains(err.Error(), "usage: collie peer config") {
		t.Fatalf("positional arg should be usage error, got %v", err)
	}
}

// capturePeerCLIOutput runs cliPeer with stdout redirected to a pipe and
// returns the printed output together with the command error.
func capturePeerCLIOutput(t *testing.T, args ...string) (string, error) {
	t.Helper()
	oldOut := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := cliPeer(args)
	_ = w.Close()
	os.Stdout = oldOut
	out, _ := io.ReadAll(r)
	_ = r.Close()
	return string(out), runErr
}

// TestV0325PeerNoteAndBioCLIHarness drives the real CLI dispatch against a
// test hub over HTTP: `peer note` set/clear + `peer ls` rendering,
// `peer config --bio` read/write/clear, and `peer approve --name --note`
// completing the activation against a mock remote activate endpoint.
func TestV0325PeerNoteAndBioCLIHarness(t *testing.T) {
	// Not parallel: the CLI capture swaps os.Stdout and COLLIE_HOME is process
	// global, matching TestPeerRenameCLIAndAPI.
	hub := newTestPeerHub(t, "BioCLIHub")

	cliHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(cliHome, "token"), []byte(hub.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cliHome, "addr"), []byte(hub.http.URL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COLLIE_HOME", cliHome)

	const pid = "peer-cli-note"
	now := time.Now().Unix()
	if err := hub.sup.peers.savePeer(&Peer{
		ID: pid, HubID: "hub_remote_cli_note", Name: "CLI 狗友", Note: "原有备注",
		Addrs: []string{"http://127.0.0.1:18080"}, Mode: "advise", Status: "active",
		ProtocolVer: 1, LastOKAt: now, LastActiveAt: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("seed peer: %v", err)
	}

	// `peer note` happy path with trimming + CJK/emoji preservation.
	out, err := capturePeerCLIOutput(t, "note", pid, "  CLI 一句话备注 🐕  ")
	if err != nil {
		t.Fatalf("peer note set: %v\noutput=%s", err, out)
	}
	wantLine := "已更新狗友一句话备注：CLI 狗友（" + pid + " · active）· CLI 一句话备注 🐕"
	if !strings.Contains(out, wantLine) {
		t.Fatalf("note set confirmation missing %q\noutput=%s", wantLine, out)
	}
	if got, _ := hub.sup.peers.GetPeer(pid); got.Note != "CLI 一句话备注 🐕" {
		t.Fatalf("CLI note persisted = %q", got.Note)
	}

	// `peer ls` renders the note as a faint trailing field.
	out, err = capturePeerCLIOutput(t, "ls")
	if err != nil {
		t.Fatalf("peer ls: %v\noutput=%s", err, out)
	}
	if !strings.Contains(out, pid) || !strings.Contains(out, "note: CLI 一句话备注 🐕") {
		t.Fatalf("ls output missing note field:\n%s", out)
	}

	// Empty positional note clears.
	out, err = capturePeerCLIOutput(t, "note", pid, "")
	if err != nil {
		t.Fatalf("peer note clear: %v\noutput=%s", err, out)
	}
	if !strings.Contains(out, "已清除狗友一句话备注：CLI 狗友（"+pid+" · active）") {
		t.Fatalf("clear confirmation missing:\n%s", out)
	}
	if got, _ := hub.sup.peers.GetPeer(pid); got.Note != "" {
		t.Fatalf("note after CLI clear = %q", got.Note)
	}

	// `peer config --bio` writes the card bio and the config view prints it.
	out, err = capturePeerCLIOutput(t, "config", "--bio", "CLI 名片简介 🐶")
	if err != nil {
		t.Fatalf("peer config --bio: %v\noutput=%s", err, out)
	}
	if !strings.Contains(out, "Bio:") || !strings.Contains(out, "CLI 名片简介 🐶") {
		t.Fatalf("config output missing Bio line:\n%s", out)
	}
	if r := decodePeerList(t, mustGetList(t, hub)); r.HubBio != "CLI 名片简介 🐶" {
		t.Fatalf("CLI bio persisted = %q", r.HubBio)
	}

	// `peer config` with no flags reads the current view including Bio.
	out, err = capturePeerCLIOutput(t, "config")
	if err != nil {
		t.Fatalf("peer config read: %v", err)
	}
	if !strings.Contains(out, "Bio:") || !strings.Contains(out, "CLI 名片简介 🐶") {
		t.Fatalf("config read missing Bio:\n%s", out)
	}

	// `peer config --bio ""` clears and the view shows the neutral placeholder.
	out, err = capturePeerCLIOutput(t, "config", "--bio", "")
	if err != nil {
		t.Fatalf("peer config --bio clear: %v\noutput=%s", err, out)
	}
	if !strings.Contains(out, "Bio:") || !strings.Contains(out, "(none)") {
		t.Fatalf("cleared bio should render (none):\n%s", out)
	}
	if r := decodePeerList(t, mustGetList(t, hub)); r.HubBio != "" {
		t.Fatalf("CLI bio clear persisted = %q", r.HubBio)
	}

	// CLI-side validation errors surface without an HTTP call.
	if _, err := capturePeerCLIOutput(t, "note", pid, strings.Repeat("长", peerNoteMaxRunes+1)); err == nil || !strings.Contains(err.Error(), "120") {
		t.Fatalf("CLI note over-cap should fail with 120, got %v", err)
	}
	if _, err := capturePeerCLIOutput(t, "config", "--bio", strings.Repeat("长", peerBioMaxRunes+1)); err == nil || !strings.Contains(err.Error(), "80") {
		t.Fatalf("CLI bio over-cap should fail with 80, got %v", err)
	}
	if err := cliPeer([]string{"note"}); err == nil || !strings.Contains(err.Error(), "usage: collie peer note") {
		t.Fatalf("peer note without args should print usage error, got %v", err)
	}

	// `peer approve <id> --name ... --note ...` drives the real approve path;
	// the modern activation push hits a mock remote that accepts immediately.
	mockRemote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"hub_id":"hub_cli_remote","hub_name":"CLI 远端狗友","addrs":["http://127.0.0.1:18099"],"protocol_ver":2}`)
	}))
	t.Cleanup(mockRemote.Close)

	const pidApprove = "peer-cli-approve"
	if err := hub.sup.peers.savePeer(&Peer{
		ID: pidApprove, HubID: "hub_cli_remote", Name: "CLI 远端狗友",
		Addrs: []string{mockRemote.URL}, Mode: "advise", Status: "pending_incoming",
		ProtocolVer: 1, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("seed pending peer: %v", err)
	}
	if err := hub.sup.secrets.Update("peer:"+pidApprove, map[string]string{"outbound_token": newPeerToken()}); err != nil {
		t.Fatalf("seed outbound token: %v", err)
	}
	out, err = capturePeerCLIOutput(t, "approve", pidApprove, "--name", "CLI 审批改名", "--note", "CLI 审批备注")
	if err != nil {
		t.Fatalf("peer approve --note: %v\noutput=%s", err, out)
	}
	approved, err := hub.sup.peers.GetPeer(pidApprove)
	if err != nil || approved == nil {
		t.Fatalf("reload approved peer: %v", err)
	}
	if approved.Status != "active" || approved.Name != "CLI 审批改名" || approved.Note != "CLI 审批备注" {
		t.Fatalf("CLI approve did not apply name+note+activation: %+v", approved)
	}
}

// TestV0325CompactInviteCarriesBio verifies the compact v2 `b` short key and
// the legacy v1 JSON bio field round-trip, and that invites from old peers
// without bio decode to an empty bio.
func TestV0325CompactInviteCarriesBio(t *testing.T) {
	t.Parallel()

	payload := PeerInvitePayload{
		V: 2, Code: "0123456789abcdef0123456789ab", HubID: "hub_codec_bio",
		HubName: "Codec的边牧", Bio: "  简介\t一行 ", Addrs: []string{"http://127.0.0.1:18080"},
	}
	code, err := encodePeerInvite(payload)
	if err != nil {
		t.Fatalf("encode v2: %v", err)
	}
	if !strings.HasPrefix(code, peerInvitePrefixV2) {
		t.Fatalf("encoded invite must be compact v2, got prefix %q", code[:min(20, len(code))])
	}
	dec, err := decodePeerInvite(code, time.Now())
	if err != nil {
		t.Fatalf("decode v2 with bio: %v", err)
	}
	if dec.Bio != "简介 一行" {
		t.Fatalf("v2 bio round-trip = %q", dec.Bio)
	}
	if dec.HubID != "hub_codec_bio" || dec.HubName != "Codec的边牧" {
		t.Fatalf("v2 identity round-trip mismatch: %+v", dec)
	}

	v1, err := encodePeerInviteV1(PeerInvitePayload{
		V: peerProtocolVer, Code: "0123456789abcdef0123456789ab", HubID: "hub_v1_old",
		HubName: "Old的边牧", Addrs: []string{"http://127.0.0.1:18081"},
	})
	if err != nil {
		t.Fatalf("encode v1: %v", err)
	}
	dec1, err := decodePeerInvite(v1, time.Now())
	if err != nil {
		t.Fatalf("decode v1 without bio: %v", err)
	}
	if dec1.Bio != "" {
		t.Fatalf("legacy v1 invite without bio must decode empty, got %q", dec1.Bio)
	}
}

// TestV0325TwoHubBioPropagationAndApprovalEdits is the end-to-end protocol
// coverage for Feature 3: each hub's bio rides the invite/accept/activate
// handshake and seeds the other side's initial note; the approval card's
// edited name+note win on approve; an omitted note preserves the seed while
// an explicit empty note clears it; and the requester side activates with
// its seeded note intact.
func TestV0325TwoHubBioPropagationAndApprovalEdits(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	hubA := newTestPeerHub(t, "Alpha的边牧")
	hubB := newTestPeerHub(t, "Beta的边牧")
	hubC := newTestPeerHub(t, "Gamma的边牧")
	hubD := newTestPeerHub(t, "Delta的边牧")

	const bioA = "Alpha 名片简介：擅长把复杂系统讲清楚"
	const bioB = "Beta 名片简介：专治各种线上疑难杂症"
	const bioC = "Gamma 名片简介：喜欢写测试的边牧"
	const bioD = "Delta 名片简介：只在周末部署的边牧"

	setBio := func(h *testPeerHub, bio string) {
		t.Helper()
		resp, raw := h.doOwner("POST", "/api/super/peers/settings", map[string]any{"bio": bio})
		if resp.StatusCode != 200 {
			t.Fatalf("set bio on %s: %d %s", h.http.URL, resp.StatusCode, raw)
		}
	}
	setBio(hubA, bioA)
	setBio(hubB, bioB)
	setBio(hubC, bioC)
	setBio(hubD, bioD)

	// A's permanent card carries its bio in the invite result/payload.
	resp, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
	if resp.StatusCode != 200 {
		t.Fatalf("A invite: %d %s", resp.StatusCode, raw)
	}
	var invA PeerInviteResult
	if err := json.Unmarshal(raw, &invA); err != nil {
		t.Fatalf("decode A invite: %v", err)
	}
	if invA.HubBio != bioA {
		t.Fatalf("invite result hub_bio = %q, want %q", invA.HubBio, bioA)
	}

	// B pairs with A's join URL; B's accept request carries bioB.
	resp, raw = hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{
		"invite_code": invA.JoinURL,
		"mode":        "advise",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("B pair A: %d %s", resp.StatusCode, raw)
	}
	var pairB struct {
		OK      bool     `json:"ok"`
		Pending bool     `json:"pending"`
		Peer    PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &pairB); err != nil || !pairB.OK || !pairB.Pending {
		t.Fatalf("B pair response unexpected: %s", raw)
	}
	peerAOnB := pairB.Peer.ID
	if pairB.Peer.Note != bioA {
		t.Fatalf("B pending_outgoing note seeded from A bio = %q, want %q", pairB.Peer.Note, bioA)
	}
	if got, _ := hubB.sup.peers.GetPeer(peerAOnB); got.Note != bioA {
		t.Fatalf("B persisted outgoing note = %q", got.Note)
	}

	// A's pending card for B is seeded with B's bio.
	listA := decodePeerList(t, mustGetList(t, hubA))
	if len(listA.Peers) != 1 || listA.Peers[0].Status != "pending_incoming" {
		t.Fatalf("A expected exactly one pending_incoming B, got %+v", listA.Peers)
	}
	peerBOnA := listA.Peers[0].ID
	if listA.Peers[0].Note != bioB {
		t.Fatalf("A pending card note seeded from B bio = %q, want %q", listA.Peers[0].Note, bioB)
	}

	// A approves B with an edited name AND an edited note: both must win.
	const editedName = "Beta-审批昵称"
	const editedNote = "A 给 B 写的备注：线上问题找 Beta"
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/approve", map[string]any{
		"name": editedName, "note": editedNote, "mode": "advise",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("A approve B with edits: %d %s", resp.StatusCode, raw)
	}
	var approveB struct {
		OK   bool     `json:"ok"`
		Peer PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &approveB); err != nil || !approveB.OK {
		t.Fatalf("approve B decode: %v raw=%s", err, raw)
	}
	if approveB.Peer.Status != "active" || approveB.Peer.Name != editedName || approveB.Peer.Note != editedNote {
		t.Fatalf("approve B view wrong: %+v", approveB.Peer)
	}
	if got, _ := hubA.sup.peers.GetPeer(peerBOnA); got.Name != editedName || got.Note != editedNote || got.Status != "active" {
		t.Fatalf("A persisted approved B wrong: %+v", got)
	}

	// B's side auto-activates; its note for A stays the seeded A bio.
	listB := decodePeerList(t, mustGetList(t, hubB))
	if len(listB.Peers) != 1 || listB.Peers[0].Status != "active" {
		t.Fatalf("B expected one active peer after approval, got %+v", listB.Peers)
	}
	if listB.Peers[0].ID != peerAOnB || listB.Peers[0].Note != bioA {
		t.Fatalf("B activated peer note must keep seeded A bio: %+v", listB.Peers[0])
	}

	// C uses the SAME permanent card; A approves C with no note field at all:
	// the handshake-seeded bioC must be preserved (nil *string semantics).
	resp, raw = hubC.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": invA.InviteCode})
	if resp.StatusCode != 200 {
		t.Fatalf("C pair A via compact code: %d %s", resp.StatusCode, raw)
	}
	listA = decodePeerList(t, mustGetList(t, hubA))
	var peerCOnA string
	for _, p := range listA.Peers {
		if p.Status == "pending_incoming" {
			peerCOnA = p.ID
			if p.Note != bioC {
				t.Fatalf("C pending card note = %q, want bioC %q", p.Note, bioC)
			}
		}
	}
	if peerCOnA == "" {
		t.Fatal("A did not list C as pending_incoming")
	}
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerCOnA+"/approve", map[string]any{"mode": "notify"})
	if resp.StatusCode != 200 {
		t.Fatalf("A approve C without note: %d %s", resp.StatusCode, raw)
	}
	var approveC struct {
		Peer PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &approveC); err != nil {
		t.Fatalf("decode approve C: %v", err)
	}
	if approveC.Peer.Note != bioC {
		t.Fatalf("nil note override must preserve seeded bioC, got %q", approveC.Peer.Note)
	}
	if approveC.Peer.Mode != "notify" {
		t.Fatalf("mode override not applied: %q", approveC.Peer.Mode)
	}

	// D pairs and A approves with an explicit empty note: the seed is cleared.
	resp, raw = hubD.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": invA.JoinURL})
	if resp.StatusCode != 200 {
		t.Fatalf("D pair A: %d %s", resp.StatusCode, raw)
	}
	listA = decodePeerList(t, mustGetList(t, hubA))
	var peerDOnA string
	for _, p := range listA.Peers {
		if p.Status == "pending_incoming" {
			peerDOnA = p.ID
			if p.Note != bioD {
				t.Fatalf("D pending card note = %q, want bioD %q", p.Note, bioD)
			}
		}
	}
	if peerDOnA == "" {
		t.Fatal("A did not list D as pending_incoming")
	}
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerDOnA+"/approve", map[string]any{"note": ""})
	if resp.StatusCode != 200 {
		t.Fatalf("A approve D with empty note: %d %s", resp.StatusCode, raw)
	}
	var approveD struct {
		Peer PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &approveD); err != nil {
		t.Fatalf("decode approve D: %v", err)
	}
	if approveD.Peer.Note != "" {
		t.Fatalf("explicit empty note on approve must clear seeded bio, got %q", approveD.Peer.Note)
	}
	if got, _ := hubA.sup.peers.GetPeer(peerDOnA); got.Note != "" || got.Status != "active" {
		t.Fatalf("D persisted state wrong: %+v", got)
	}

	// Final A list: three active pals (B/C/D) with the expected notes.
	listA = decodePeerList(t, mustGetList(t, hubA))
	notes := map[string]string{}
	statuses := map[string]string{}
	for _, p := range listA.Peers {
		notes[p.ID] = p.Note
		statuses[p.ID] = p.Status
	}
	if statuses[peerBOnA] != "active" || notes[peerBOnA] != editedNote {
		t.Fatalf("B final state wrong: status=%s note=%q", statuses[peerBOnA], notes[peerBOnA])
	}
	if statuses[peerCOnA] != "active" || notes[peerCOnA] != bioC {
		t.Fatalf("C final state wrong: status=%s note=%q", statuses[peerCOnA], notes[peerCOnA])
	}
	if statuses[peerDOnA] != "active" || notes[peerDOnA] != "" {
		t.Fatalf("D final state wrong: status=%s note=%q", statuses[peerDOnA], notes[peerDOnA])
	}
}
