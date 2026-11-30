package collie

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// capturePeerCLIRename runs cliPeer with stdout redirected to a pipe and
// returns the printed output together with the command error.
func capturePeerCLIRename(t *testing.T, args ...string) (string, error) {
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

// TestPeerRenameCLIAndAPI covers the Phase-1 note-rename surface:
//   - `collie peer rename <id> <name>` calls PATCH /api/super/peers/{id}
//     with the trimmed name and prints the updated PeerView;
//   - help / usage / length / empty validation on the CLI;
//   - the backend rejects blank and over-long names with 400 instead of the
//     old silent no-op / truncation behaviour;
//   - a valid PATCH persists and returns the updated peer.
func TestPeerRenameCLIAndAPI(t *testing.T) {
	hub := newTestPeerHub(t, "RenameHub")
	now := time.Now().Unix()
	const pid = "peer-rename-demo"
	if err := hub.sup.peers.savePeer(&Peer{
		ID: pid, HubID: "hub_remote_rename", Name: "旧备注",
		Addrs: []string{"http://127.0.0.1:18080"}, Mode: "advise", Status: "active",
		ProtocolVer: 1, LastOKAt: now, LastActiveAt: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("seed peer: %v", err)
	}

	cliHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(cliHome, "token"), []byte(hub.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cliHome, "addr"), []byte(hub.http.URL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COLLIE_HOME", cliHome)

	// Help text advertises the new command; the no-arg / unknown-command
	// usage lists it too.
	helpOut, err := capturePeerCLIRename(t, "--help")
	if err != nil {
		t.Fatalf("peer --help: %v", err)
	}
	if !strings.Contains(helpOut, "rename <peer_id> <new_name>") {
		t.Fatalf("usage text missing rename command:\n%s", helpOut)
	}
	if err := cliPeer(nil); err == nil || !strings.Contains(err.Error(), "rename") {
		t.Fatalf("cliPeer(nil) usage should list rename: %v", err)
	}
	if err := cliPeer([]string{"frobnicate"}); err == nil || !strings.Contains(err.Error(), "rename") {
		t.Fatalf("unknown command error should list rename: %v", err)
	}

	// Argument validation.
	if _, err := capturePeerCLIRename(t, "rename"); err == nil || !strings.Contains(err.Error(), "usage: collie peer rename") {
		t.Fatalf("rename without args should print usage error, got %v", err)
	}
	if _, err := capturePeerCLIRename(t, "rename", pid, "   "); err == nil || !strings.Contains(err.Error(), "new note name must not be empty") {
		t.Fatalf("rename with blank name should fail, got %v", err)
	}
	longName := strings.Repeat("边", peerHubNameMaxRunes+1)
	if _, err := capturePeerCLIRename(t, "rename", pid, longName); err == nil || !strings.Contains(err.Error(), "40") {
		t.Fatalf("rename with %d runes should fail with the 40-char limit, got %v", len([]rune(longName)), err)
	}
	if _, err := capturePeerCLIRename(t, "rename", "", "新名字"); err == nil {
		t.Fatalf("rename with empty peer id should fail")
	}
	// -h inside the subcommand triggers flag.ErrHelp, which cliPeer maps to
	// nil (the FlagSet usage line is written to stderr by the flag package).
	if _, err := capturePeerCLIRename(t, "rename", "-h"); err != nil {
		t.Fatalf("rename -h should be handled as help: %v", err)
	}

	// Happy path: surrounding whitespace is trimmed, emoji/CJK preserved.
	out, err := capturePeerCLIRename(t, "rename", pid, "  新备注 🐶  ")
	if err != nil {
		t.Fatalf("cli peer rename: %v\noutput=%s", err, out)
	}
	if !strings.Contains(out, "已更新狗友备注：新备注 🐶") || !strings.Contains(out, pid) || !strings.Contains(out, "active") {
		t.Fatalf("rename confirmation missing expected fields:\n%s", out)
	}
	got, err := hub.sup.peers.GetPeer(pid)
	if err != nil || got == nil {
		t.Fatalf("reload renamed peer: %v peer=%+v", err, got)
	}
	if got.Name != "新备注 🐶" {
		t.Fatalf("persisted name = %q, want trimmed %q", got.Name, "新备注 🐶")
	}

	// Backend validation via the owner API: blank and over-long -> 400.
	resp, raw := hub.doOwner("PATCH", "/api/super/peers/"+pid, map[string]any{"name": "   "})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank rename status=%d body=%s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "备注名不能为空") {
		t.Fatalf("blank rename error body missing message: %s", raw)
	}
	resp, raw = hub.doOwner("PATCH", "/api/super/peers/"+pid, map[string]any{"name": strings.Repeat("a", peerHubNameMaxRunes+1)})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("over-long rename status=%d body=%s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "40") {
		t.Fatalf("over-long rename error body missing limit: %s", raw)
	}

	// Valid API PATCH returns the updated PeerView and persists.
	resp, raw = hub.doOwner("PATCH", "/api/super/peers/"+pid, map[string]any{"name": "API 备注"})
	if resp.StatusCode != 200 {
		t.Fatalf("valid rename status=%d body=%s", resp.StatusCode, raw)
	}
	var upd struct {
		OK      bool     `json:"ok"`
		Peer    PeerView `json:"peer"`
		Blocked bool     `json:"blocked"`
	}
	if err := json.Unmarshal(raw, &upd); err != nil {
		t.Fatalf("decode rename response: %v", err)
	}
	if !upd.OK || upd.Peer.ID != pid || upd.Peer.Name != "API 备注" || upd.Peer.Status != "active" {
		t.Fatalf("rename response unexpected: %+v", upd)
	}
	got, _ = hub.sup.peers.GetPeer(pid)
	if got.Name != "API 备注" {
		t.Fatalf("persisted API name = %q", got.Name)
	}

	// Unknown peer -> 404.
	resp, raw = hub.doOwner("PATCH", "/api/super/peers/peer-does-not-exist", map[string]any{"name": "x"})
	if resp.StatusCode != 404 {
		t.Fatalf("rename unknown peer status=%d body=%s", resp.StatusCode, raw)
	}
}
