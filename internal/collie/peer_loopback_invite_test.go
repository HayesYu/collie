package collie

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// A card that only carries loopback addresses can never cross machines: the
// recipient dials its own Hub. Generation must refuse it outright instead of
// silently shipping a card that always fails.
func TestPeerInviteRefusesLoopbackOnlyCard(t *testing.T) {
	t.Parallel()

	hub := newTestPeerHub(t, "LoopbackOnlyHub")
	// The shared test harness allows loopback for E2E pairing; this test
	// restores the production behavior.
	hub.sup.peers.allowLoopbackInvite = false

	for _, addrs := range [][]string{
		{"http://127.0.0.1:7788"},
		{"http://localhost:7788"},
		{"http://[::1]:7788"},
	} {
		_, err := hub.sup.peers.CreateInvite("advise", addrs)
		if err == nil {
			t.Fatalf("CreateInvite(%v) must refuse loopback-only cards", addrs)
		}
		if code := peerErrorCode(err); code != peerErrCodeLoopbackOnlyGenerate {
			t.Fatalf("CreateInvite(%v) code = %q, want %q (err=%v)", addrs, code, peerErrCodeLoopbackOnlyGenerate, err)
		}
		if !strings.Contains(err.Error(), "回环地址") {
			t.Fatalf("CreateInvite(%v) error should explain the loopback problem: %v", addrs, err)
		}
	}

	// The owner API surfaces both the message and the stable code.
	resp, raw := hub.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
	if resp.StatusCode != 400 {
		t.Fatalf("POST /api/super/peers/invite status = %d, want 400 (body=%s)", resp.StatusCode, raw)
	}
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode invite error body: %v (%s)", err, raw)
	}
	if body.Code != peerErrCodeLoopbackOnlyGenerate {
		t.Fatalf("invite error code = %q, want %q", body.Code, peerErrCodeLoopbackOnlyGenerate)
	}
	if !strings.Contains(body.Error, "回环地址") {
		t.Fatalf("invite error should explain the loopback problem: %q", body.Error)
	}
}

// A mixed card keeps its reachable LAN/public entries and simply drops the
// loopback ones, so the generated card never points back at the recipient.
func TestPeerInviteFiltersLoopbackFromMixedAddrs(t *testing.T) {
	t.Parallel()

	hub := newTestPeerHub(t, "MixedAddrHub")
	hub.sup.peers.allowLoopbackInvite = false

	inv, err := hub.sup.peers.CreateInvite("advise", []string{
		"http://127.0.0.1:7788",
		"http://10.1.2.3:7788",
		"http://[::1]:7788",
	})
	if err != nil {
		t.Fatalf("CreateInvite: %v", err)
	}
	want := []string{"http://10.1.2.3:7788"}
	if !slices.Equal(inv.Addrs, want) {
		t.Fatalf("invite addrs = %v, want %v", inv.Addrs, want)
	}

	dec, err := decodePeerInvite(inv.InviteCode, hub.sup.peers.now())
	if err != nil {
		t.Fatalf("decode created invite: %v", err)
	}
	if !slices.Equal(dec.Addrs, want) {
		t.Fatalf("encoded invite addrs = %v, want %v (no loopback may leak into the card)", dec.Addrs, want)
	}
}

// An old card whose loopback address happens to land on our own Hub must say
// "this card only has a loopback address", not the misleading
// "you can't add your own Collie".
func TestPeerPairLoopbackCardReportsLoopbackNotSelf(t *testing.T) {
	t.Parallel()

	hub := newTestPeerHub(t, "LoopbackRecipient")
	selfID, selfName, _ := hub.sup.peers.Identity()

	card, err := encodePeerInvite(PeerInvitePayload{
		V:       2,
		Code:    "card-secret-123",
		HubID:   "hub_remote_peer",
		HubName: "Remote Pal",
		Addrs:   []string{hub.http.URL}, // loopback: points straight back at us
	})
	if err != nil {
		t.Fatalf("encode invite: %v", err)
	}

	resp, raw := hub.doOwner("POST", "/api/super/peers/pair", map[string]any{
		"invite_code": card,
		"mode":        "advise",
	})
	if resp.StatusCode != 400 {
		t.Fatalf("pair status = %d, want 400 (body=%s)", resp.StatusCode, raw)
	}
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode pair error: %v (%s)", err, raw)
	}
	if body.Code != peerErrCodeLoopbackCard {
		t.Fatalf("pair error code = %q, want %q", body.Code, peerErrCodeLoopbackCard)
	}
	if strings.Contains(body.Error, "不能添加自己的 Collie") {
		t.Fatalf("loopback card must not be reported as self-add: %q", body.Error)
	}
	if !strings.Contains(body.Error, "回环地址") {
		t.Fatalf("pair error should explain the loopback problem: %q", body.Error)
	}

	// A card that genuinely targets this Hub still gets the self-add error.
	selfCard, err := encodePeerInvite(PeerInvitePayload{
		V:       2,
		Code:    "card-secret-123",
		HubID:   selfID,
		HubName: selfName,
		Addrs:   []string{hub.http.URL},
	})
	if err != nil {
		t.Fatalf("encode self invite: %v", err)
	}
	_, code, err := hub.sup.peers.PairWithInvite(context.Background(), selfCard, "", "advise", nil)
	if code != 400 || err == nil || err.Error() != "不能添加自己的 Collie" {
		t.Fatalf("self-target invite = (%d, %v), want 400 + self-add error", code, err)
	}
}

// Same-machine multi-instance pairing stays supported: the first loopback
// candidate is our own Hub (skip it), and the second loopback port is a sibling
// instance that answers with its own hub_id and accepts the pair.
func TestPeerPairSkipsOwnLoopbackAndReachesSiblingInstance(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	hubA := newTestPeerHub(t, "Sibling A")
	hubB := newTestPeerHub(t, "Sibling B")
	aID, _, _ := hubA.sup.peers.Identity()

	// Mint a real card secret on A, then rebuild its addrs so B's own loopback
	// address is tried first and A's loopback port second.
	invA, err := hubA.sup.peers.CreateInvite("advise", []string{hubA.http.URL})
	if err != nil {
		t.Fatalf("CreateInvite on A: %v", err)
	}
	card, err := encodePeerInvite(PeerInvitePayload{
		V:       2,
		Code:    invA.Code,
		HubID:   aID,
		HubName: invA.HubName,
		Addrs:   []string{hubB.http.URL, hubA.http.URL},
	})
	if err != nil {
		t.Fatalf("encode mixed loopback card: %v", err)
	}

	view, code, err := hubB.sup.peers.PairWithInvite(context.Background(), card, "", "advise", []string{hubB.http.URL})
	if err != nil {
		t.Fatalf("PairWithInvite should skip B's own loopback candidate and reach A: code=%d err=%v", code, err)
	}
	if view == nil || view.HubID != aID {
		t.Fatalf("paired view = %+v, want hub_id %q", view, aID)
	}
}
