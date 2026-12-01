package collie

// Cross-hub contracts for #t17085 (Pals avatar sync):
//
//   - custom assistant avatars set via /api/identity ride the pair accept /
//     activate handshakes and land on both peers' rows;
//   - GET /api/super/peers exposes the local hub's own avatar as hub_avatar
//     and every peer row's avatar;
//   - POST /api/peer/card (authenticated peer surface) refreshes one peer's
//     avatar, enforces hub_id consistency and fails closed on dangerous
//     payloads;
//   - ping responses and inbox message metadata refresh the stored avatar;
//   - a legacy node that omits the field entirely pairs/pings cleanly and
//     keeps the default border-collie fallback ("");
//   - the idempotent peers.avatar ALTER migration from the pre-avatar schema;
//   - saving a reset identity fans the empty avatar out to active pals.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

type avatarPeerListResp struct {
	HubAvatar string     `json:"hub_avatar"`
	Peers     []PeerView `json:"peers"`
}

func decodeAvatarPeerList(t *testing.T, raw []byte) avatarPeerListResp {
	t.Helper()
	var r avatarPeerListResp
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatalf("decode avatar peer list: %v raw=%s", err, raw)
	}
	return r
}

func postPeerCardRaw(t *testing.T, h *testPeerHub, token string, card PeerCardPayload) (int, map[string]any) {
	t.Helper()
	b, err := json.Marshal(card)
	if err != nil {
		t.Fatalf("marshal card: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, h.http.URL+"/api/peer/card", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("new card request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/peer/card: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return resp.StatusCode, m
}

// pairTwoAvatarHubs brings hubA and hubB through invite -> pair -> approve
// with both hubs already holding custom avatars, and returns the cross
// peer IDs plus the canonical avatar strings.
func pairTwoAvatarHubs(t *testing.T, hubA, hubB *testPeerHub, avA, avB string) (peerBOnA, peerAOnB, canonA, canonB string) {
	t.Helper()
	code, _, vA := identityPost(t, hubA, map[string]any{"assistant_name": "阿牧A", "assistant_avatar": avA})
	if code != http.StatusOK {
		t.Fatalf("hubA set identity: %d", code)
	}
	code, _, vB := identityPost(t, hubB, map[string]any{"assistant_name": "阿牧B", "assistant_avatar": avB})
	if code != http.StatusOK {
		t.Fatalf("hubB set identity: %d", code)
	}
	canonA, canonB = vA.AssistantAvatar, vB.AssistantAvatar
	if canonA == "" || canonB == "" {
		t.Fatalf("canonical avatars empty: A=%q B=%q", canonA, canonB)
	}

	resp, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("A invite: %d %s", resp.StatusCode, raw)
	}
	var invA PeerInviteResult
	if err := json.Unmarshal(raw, &invA); err != nil {
		t.Fatalf("decode A invite: %v", err)
	}

	// B pairs with A's card; B's accept request stamps avB, and A's accept
	// response stamps avA back to B.
	resp, raw = hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{
		"invite_code": invA.JoinURL,
		"mode":        "advise",
	})
	if resp.StatusCode != http.StatusOK {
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
	peerAOnB = pairB.Peer.ID
	if pairB.Peer.Avatar != canonA {
		t.Fatalf("B outgoing seed avatar = %.60q, want A canonical %.60q", pairB.Peer.Avatar, canonA)
	}

	listA := decodeAvatarPeerList(t, mustGetList(t, hubA))
	if listA.HubAvatar != canonA {
		t.Fatalf("A list hub_avatar = %.60q, want own canon avatar", listA.HubAvatar)
	}
	if len(listA.Peers) != 1 || listA.Peers[0].Status != "pending_incoming" {
		t.Fatalf("A expected one pending_incoming B: %+v", listA.Peers)
	}
	peerBOnA = listA.Peers[0].ID
	if listA.Peers[0].Avatar != canonB {
		t.Fatalf("A pending seed avatar = %.60q, want B canonical %.60q", listA.Peers[0].Avatar, canonB)
	}

	// A approves; the activate exchange refreshes both sides authoritatively.
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/approve", map[string]any{"mode": "advise"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("A approve B: %d %s", resp.StatusCode, raw)
	}
	var approveA struct {
		OK   bool     `json:"ok"`
		Peer PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &approveA); err != nil || !approveA.OK {
		t.Fatalf("approve decode: %v raw=%s", err, raw)
	}
	if approveA.Peer.Status != "active" || approveA.Peer.Avatar != canonB {
		t.Fatalf("A approved peer avatar wrong: status=%s avatar=%.60q want %.60q",
			approveA.Peer.Status, approveA.Peer.Avatar, canonB)
	}

	listB := decodeAvatarPeerList(t, mustGetList(t, hubB))
	if listB.HubAvatar != canonB {
		t.Fatalf("B list hub_avatar = %.60q, want own canon avatar", listB.HubAvatar)
	}
	if len(listB.Peers) != 1 || listB.Peers[0].Status != "active" {
		t.Fatalf("B expected one active A after approval: %+v", listB.Peers)
	}
	if listB.Peers[0].ID != peerAOnB || listB.Peers[0].Avatar != canonA {
		t.Fatalf("B active peer A avatar wrong: id=%s avatar=%.60q want %.60q",
			listB.Peers[0].ID, listB.Peers[0].Avatar, canonA)
	}

	// DB-level reads through the manager (scan + sanitize path).
	if got, err := hubA.sup.peers.GetPeer(peerBOnA); err != nil || got == nil || got.Avatar != canonB {
		t.Fatalf("A DB peer B avatar wrong: got=%+v err=%v want %.60q", got, err, canonB)
	}
	if got, err := hubB.sup.peers.GetPeer(peerAOnB); err != nil || got == nil || got.Avatar != canonA {
		t.Fatalf("B DB peer A avatar wrong: got=%+v err=%v want %.60q", got, err, canonA)
	}
	return
}

func TestAssistantAvatarSyncThroughAllCarriers(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	hubA := newTestPeerHub(t, "AvatarCarrierA")
	hubB := newTestPeerHub(t, "AvatarCarrierB")

	avA := dataURL("image/png", pngBytes(200))
	avB := dataURL("image/jpeg", jpegBytes(200))
	peerBOnA, peerAOnB, canonA, canonB := pairTwoAvatarHubs(t, hubA, hubB, avA, avB)

	// A's outbound token for B is the clp_ credential B accepts as peer A.
	tokAtoB := hubA.sup.secrets.GetKey("peer:"+peerBOnA, "outbound_token")
	if !isValidPeerTokenFormat(tokAtoB) {
		t.Fatalf("A->B outbound token missing/malformed: len=%d", len(tokAtoB))
	}
	peerAOnBRow, err := hubB.sup.peers.GetPeer(peerAOnB)
	if err != nil || peerAOnBRow == nil {
		t.Fatalf("load B row for A: %v", err)
	}

	// 1) Dedicated card push: valid avatar lands on B's peer row.
	cardAv1 := SanitizePeerAvatar(dataURL("image/png", pngBytes(400)))
	code, ack := postPeerCardRaw(t, hubB, tokAtoB, PeerCardPayload{HubID: peerAOnBRow.HubID, Avatar: cardAv1})
	if code != http.StatusOK || ack["ok"] != true || ack["avatar"] != cardAv1 {
		t.Fatalf("card push valid: code=%d ack=%v", code, ack)
	}
	if got, _ := hubB.sup.peers.GetPeer(peerAOnB); got.Avatar != cardAv1 {
		t.Fatalf("B row after card = %.60q, want %.60q", got.Avatar, cardAv1)
	}

	// 2) hub_id mismatch is a protocol violation -> 400 and no mutation.
	code, ack = postPeerCardRaw(t, hubB, tokAtoB, PeerCardPayload{HubID: "hub_someone_else", Avatar: cardAv1})
	if code != http.StatusBadRequest {
		t.Fatalf("card hub mismatch expected 400, got %d ack=%v", code, ack)
	}
	if got, _ := hubB.sup.peers.GetPeer(peerAOnB); got.Avatar != cardAv1 {
		t.Fatalf("mismatched card must not mutate avatar, got %.60q", got.Avatar)
	}

	// 3) Dangerous SVG avatar from a peer fails closed to "" (stored default),
	//    but the endpoint still acks ok so the push loop does not retry forever.
	evilCard := dataURL("image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	code, ack = postPeerCardRaw(t, hubB, tokAtoB, PeerCardPayload{HubID: peerAOnBRow.HubID, Avatar: evilCard})
	if code != http.StatusOK || ack["ok"] != true || ack["avatar"] != "" {
		t.Fatalf("evil card must sanitize to empty with 200 ack: code=%d ack=%v", code, ack)
	}
	if got, _ := hubB.sup.peers.GetPeer(peerAOnB); got.Avatar != "" {
		t.Fatalf("evil SVG avatar must be stored as empty, got %.80q", got.Avatar)
	}

	// 4) No/garbage credential -> 401.
	code, _ = postPeerCardRaw(t, hubB, "", PeerCardPayload{Avatar: cardAv1})
	if code != http.StatusUnauthorized {
		t.Fatalf("card without token expected 401, got %d", code)
	}
	code, _ = postPeerCardRaw(t, hubB, "clp_not-a-real-token", PeerCardPayload{Avatar: cardAv1})
	if code != http.StatusUnauthorized {
		t.Fatalf("card with bad token expected 401, got %d", code)
	}

	// Restore a valid card avatar for the next carrier assertions.
	cardAv2 := SanitizePeerAvatar(dataURL("image/webp", webpBytes(600)))
	if code, ack = postPeerCardRaw(t, hubB, tokAtoB, PeerCardPayload{HubID: peerAOnBRow.HubID, Avatar: cardAv2}); code != http.StatusOK {
		t.Fatalf("restore card: %d %v", code, ack)
	}

	// 5) Ping refresh: B changes its own avatar; A's owner ping reads B's
	//    anonymous /api/peer/ping snapshot and updates A's row for B.
	avB2 := SanitizePeerAvatar(dataURL("image/png", pngBytes(500)))
	if code, _, _ := identityPost(t, hubB, map[string]any{"assistant_avatar": avB2}); code != http.StatusOK {
		t.Fatalf("hubB change avatar: %d", code)
	}
	resp, raw := hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/ping", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("A ping B: %d %s", resp.StatusCode, raw)
	}
	var pingRes PeerPingResult
	if err := json.Unmarshal(raw, &pingRes); err != nil {
		t.Fatalf("decode ping result: %v raw=%s", err, raw)
	}
	if !pingRes.OK || pingRes.Avatar != avB2 {
		t.Fatalf("ping result avatar = %.60q ok=%v, want %.60q", pingRes.Avatar, pingRes.OK, avB2)
	}
	if got, _ := hubA.sup.peers.GetPeer(peerBOnA); got.Avatar != avB2 {
		t.Fatalf("A row for B after ping = %.60q, want %.60q", got.Avatar, avB2)
	}

	// 6) Inbox message metadata stamps the sender's current avatar and the
	//    receiver refreshes its peer row even though message processing is
	//    independent of the avatar field.
	inboxAv := SanitizePeerAvatar(dataURL("image/jpeg", jpegBytes(700)))
	msg := PeerInboxPayload{
		MsgID:   newPeerMsgID(),
		TopicID: "avatar-sync-topic",
		Kind:    "fyi",
		Body:    "avatar metadata carrier probe",
		SentAt:  time.Now().Format(time.RFC3339),
		Avatar:  inboxAv,
	}
	b, _ := json.Marshal(msg)
	req, _ := http.NewRequest(http.MethodPost, hubB.http.URL+"/api/peer/inbox", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+tokAtoB)
	req.Header.Set("Content-Type", "application/json")
	ir, err := hubB.client.Do(req)
	if err != nil {
		t.Fatalf("post inbox: %v", err)
	}
	inRaw, _ := io.ReadAll(ir.Body)
	ir.Body.Close()
	if ir.StatusCode != http.StatusAccepted {
		t.Fatalf("inbox with avatar expected 202, got %d body=%s", ir.StatusCode, inRaw)
	}
	if got, _ := hubB.sup.peers.GetPeer(peerAOnB); got.Avatar != inboxAv {
		t.Fatalf("B row for A after inbox = %.60q, want inbox avatar %.60q", got.Avatar, inboxAv)
	}

	// 7) The direct manager push client (used by the save fan-out) delivers a
	//    card over the real loopback HTTP stack and updates the far row.
	pushAv := SanitizePeerAvatar(dataURL("image/png", pngBytes(800)))
	peerBOnARow, err := hubA.sup.peers.GetPeer(peerBOnA)
	if err != nil || peerBOnARow == nil {
		t.Fatalf("load A row for B: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := hubA.sup.peers.PushCardToPeer(ctx, peerBOnARow, pushAv); err != nil {
		t.Fatalf("PushCardToPeer: %v", err)
	}
	if got, _ := hubB.sup.peers.GetPeer(peerAOnB); got.Avatar != pushAv {
		t.Fatalf("B row after PushCardToPeer = %.60q, want %.60q", got.Avatar, pushAv)
	}

	// Sanity: the original handshake avatars were non-empty and the hubs' own
	// identity views still report their canonical values.
	if canonA == "" || canonB == "" {
		t.Fatal("canonical handshake avatars must be non-empty")
	}
}

// TestAssistantAvatarOldNodeOmitsField proves additive backward compatibility:
// a legacy peer whose accept/ping JSON has no avatar field pairs as active and
// pings successfully, with the stored avatar staying "" (default border
// collie) instead of failing decode or sync.
func TestAssistantAvatarOldNodeOmitsField(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	hub := newTestPeerHub(t, "AvatarOldNodeHub")
	legacyTok := newPeerToken()
	legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/peer/pair/accept":
			// Old v0.3.x shape: immediate active pairing, no status:"pending",
			// and no avatar field anywhere.
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":                   true,
				"hub_id":               "hub_old_avatar_node",
				"hub_name":             "OldDogNoAvatar",
				"addrs":                []string{},
				"outbound_token_for_b": legacyTok,
				"protocol_ver":         1,
			})
		case "/api/peer/ping":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"hub_name":     "OldDogNoAvatar",
				"version":      "v0.3.2",
				"protocol_ver": 1,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer legacy.Close()

	oldInv, err := encodePeerInvite(PeerInvitePayload{
		V: 1, Code: "OLD-AVATAR-CODE", HubID: "hub_old_avatar_node", HubName: "OldDogNoAvatar",
		Addrs: []string{legacy.URL}, Exp: time.Now().Add(5 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("encode legacy invite: %v", err)
	}
	resp, raw := hub.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": oldInv})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pair with old node expected 200, got %d %s", resp.StatusCode, raw)
	}
	var pairRes struct {
		OK      bool     `json:"ok"`
		Pending bool     `json:"pending"`
		Peer    PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &pairRes); err != nil || !pairRes.OK || pairRes.Pending || pairRes.Peer.Status != "active" {
		t.Fatalf("old-node pair should fall back to immediate active: %s", raw)
	}
	if pairRes.Peer.Avatar != "" {
		t.Fatalf("old node without avatar must seed empty (default), got %.80q", pairRes.Peer.Avatar)
	}
	got, err := hub.sup.peers.GetPeer(pairRes.Peer.ID)
	if err != nil || got == nil {
		t.Fatalf("load old peer: %v", err)
	}
	if got.Avatar != "" {
		t.Fatalf("persisted old peer avatar = %.80q, want empty", got.Avatar)
	}

	// Owner ping against the old node's avatar-less ping snapshot must succeed
	// and keep the empty fallback.
	resp, raw = hub.doOwner("POST", "/api/super/peers/"+pairRes.Peer.ID+"/ping", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ping old node: %d %s", resp.StatusCode, raw)
	}
	var pingRes PeerPingResult
	if err := json.Unmarshal(raw, &pingRes); err != nil {
		t.Fatalf("decode old ping: %v", err)
	}
	if !pingRes.OK || pingRes.Avatar != "" {
		t.Fatalf("old-node ping must be ok with empty avatar, got %+v", pingRes)
	}
	if got, _ := hub.sup.peers.GetPeer(pairRes.Peer.ID); got.Avatar != "" {
		t.Fatalf("old peer avatar after ping = %.80q, want empty", got.Avatar)
	}
}

// TestPeersAvatarMigrationFromLegacySchema builds the pre-avatar peers table
// (note column present, avatar absent), opens it through the real
// openDB/migrateDB path, and verifies the additive ALTER is idempotent and the
// legacy row scans with avatar="" and remains writable.
func TestPeersAvatarMigrationFromLegacySchema(t *testing.T) {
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
    note TEXT NOT NULL DEFAULT '',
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
INSERT INTO peers (id, hub_id, name, note, addrs, mode, status, created_at, updated_at)
VALUES ('p-pre-avatar', 'hub-pre-avatar', '老狗友', '旧备注', '["http://127.0.0.1:18099"]', 'advise', 'active', 100, 200);
`)
	if err != nil {
		t.Fatalf("create pre-avatar peers schema: %v", err)
	}
	if err := legacyDB.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	db, err := openDB(path)
	if err != nil {
		t.Fatalf("openDB after legacy schema: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	hasAvatar, err := tableHasColumn(db, "peers", "avatar")
	if err != nil {
		t.Fatalf("tableHasColumn avatar: %v", err)
	}
	if !hasAvatar {
		t.Fatal("migration must add peers.avatar")
	}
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
	if got.ID != "p-pre-avatar" || got.Name != "老狗友" || got.Note != "旧备注" {
		t.Fatalf("legacy row corrupted by avatar migration: %+v", got)
	}
	if got.Avatar != "" {
		t.Fatalf("legacy row avatar must default to empty, got %.80q", got.Avatar)
	}

	// The migrated column is writable and scanPeer picks the new value up.
	newAv := dataURL("image/png", pngBytes(64))
	if err := pm.SetPeerAvatar("p-pre-avatar", newAv); err != nil {
		t.Fatalf("SetPeerAvatar on migrated row: %v", err)
	}
	peers, err = pm.ListPeers()
	if err != nil {
		t.Fatalf("ListPeers re-read: %v", err)
	}
	if peers[0].Avatar != SanitizePeerAvatar(newAv) {
		t.Fatalf("migrated avatar read back = %.60q", peers[0].Avatar)
	}
}

// TestIdentityResetBroadcastsAvatarClearToPals drives the real save endpoint
// with reset:true and waits for the asynchronous card fan-out to clear the
// active pal's stored avatar (the "one-click restore default" cross-end path).
func TestIdentityResetBroadcastsAvatarClearToPals(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	hubA := newTestPeerHub(t, "ResetBroadcastA")
	hubB := newTestPeerHub(t, "ResetBroadcastB")
	avA := dataURL("image/png", pngBytes(128))
	avB := dataURL("image/jpeg", jpegBytes(128))
	peerBOnA, peerAOnB, _, _ := pairTwoAvatarHubs(t, hubA, hubB, avA, avB)

	// Sanity: the sync established non-empty avatars on B's row for A.
	if got, _ := hubB.sup.peers.GetPeer(peerAOnB); got.Avatar == "" {
		t.Fatal("precondition: B row for A should carry A's avatar")
	}

	// A clicks "恢复默认边牧" (reset both name and avatar). The save handler
	// fans the empty canonical avatar out to every active pal.
	code, _, v := identityPost(t, hubA, map[string]any{"reset": true})
	if code != http.StatusOK || v.AssistantAvatar != "" || v.Name != DefaultAssistantName {
		t.Fatalf("reset on A: code=%d view=%+v", code, v)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		got, err := hubB.sup.peers.GetPeer(peerAOnB)
		if err == nil && got != nil && got.Avatar == "" {
			// Also confirm A's row for B is unaffected by A's own reset (the
			// fan-out only carries A's avatar to B; B's avatar stays).
			if bRow, _ := hubA.sup.peers.GetPeer(peerBOnA); bRow != nil && bRow.Avatar == "" {
				t.Fatal("A's row for B must keep B's synced avatar after A resets its own")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	got, _ := hubB.sup.peers.GetPeer(peerAOnB)
	t.Fatalf("timed out waiting for reset card fan-out to clear B row; avatar=%.80q", got.Avatar)
}
