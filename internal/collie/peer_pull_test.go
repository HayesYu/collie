package collie

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func waitPeerPullCond(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s (after %v)", desc, timeout)
}

func makeTestPNGAvatar(t *testing.T, c color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func createTestInvite(t *testing.T, hub *testPeerHub) PeerInviteResult {
	t.Helper()
	resp, raw := hub.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create invite failed: status=%d body=%s", resp.StatusCode, raw)
	}
	var inv PeerInviteResult
	if err := json.Unmarshal(raw, &inv); err != nil {
		t.Fatalf("unmarshal invite: %v", err)
	}
	return inv
}

func setupPullPair(t *testing.T, approve bool) (hubA, hubB *testPeerHub, peerBOnA, peerAOnB *Peer) {
	t.Helper()
	hubA = newTestPeerHub(t, "Alice")
	hubB = newTestPeerHub(t, "Bob")
	t.Cleanup(func() {
		hubB.sup.peers.Stop(2 * time.Second)
		hubA.sup.peers.Stop(2 * time.Second)
	})
	hubB.sup.peers.pollWaitSec = 2
	hubB.sup.peers.pollBackoffBase = 50 * time.Millisecond
	hubB.sup.peers.pollPausedInterval = 150 * time.Millisecond
	hubB.sup.peers.pollRetry429 = 150 * time.Millisecond

	inv := createTestInvite(t, hubA)
	// Pass nil selfAddrs so Side B cannot be reached inbound and Side A immediately
	// degrades to pull_server without wasting 2s on a probe.
	viewB, code, err := hubB.sup.peers.PairWithInvite(context.Background(), inv.InviteCode, "", "advise", nil)
	if err != nil || code != http.StatusOK {
		t.Fatalf("PairWithInvite(nil selfAddrs): code=%d err=%v", code, err)
	}
	if viewB.LinkMode != peerLinkPullClient || viewB.Status != "pending_outgoing" {
		t.Fatalf("unexpected view on B: %+v", viewB)
	}

	peersA, err := hubA.sup.peers.ListPeers()
	if err != nil || len(peersA) != 1 {
		t.Fatalf("ListPeers on A: len=%d err=%v", len(peersA), err)
	}
	peerBOnA = peersA[0]
	if peerBOnA.LinkMode != peerLinkPullServer || peerBOnA.Status != "pending_incoming" {
		t.Fatalf("unexpected peer on A: %+v", peerBOnA)
	}
	peerAOnB, err = hubB.sup.peers.GetPeer(viewB.ID)
	if err != nil || peerAOnB == nil {
		t.Fatalf("GetPeer on B: %v", err)
	}

	if approve {
		if _, code, err := hubA.sup.peers.ApprovePeer(context.Background(), peerBOnA.ID, "", "", nil, hubA.srv.publicURLs); err != nil || code != http.StatusOK {
			t.Fatalf("ApprovePeer on A: code=%d err=%v", code, err)
		}
		peerBOnA, _ = hubA.sup.peers.GetPeer(peerBOnA.ID)
	}
	return hubA, hubB, peerBOnA, peerAOnB
}

func countOutboxRows(t *testing.T, db *sql.DB, peerID string) int {
	t.Helper()
	var n int
	var err error
	if peerID == "" {
		err = db.QueryRow(`SELECT COUNT(*) FROM peer_outbox`).Scan(&n)
	} else {
		err = db.QueryRow(`SELECT COUNT(*) FROM peer_outbox WHERE peer_id = ?`, peerID).Scan(&n)
	}
	if err != nil {
		t.Fatalf("count peer_outbox: %v", err)
	}
	return n
}

func peerMessageStatus(t *testing.T, db *sql.DB, msgID string) string {
	t.Helper()
	var st string
	if err := db.QueryRow(`SELECT status FROM peer_messages WHERE msg_id = ?`, msgID).Scan(&st); err != nil {
		t.Fatalf("query peer_messages(%s): %v", msgID, err)
	}
	return st
}

// T1: Auto-fallback when Side B advertises an unreachable address (connection refused or blackhole timeout).
func TestPeerPullAutoFallbackUnreachable(t *testing.T) {
	t.Parallel()

	t.Run("connection refused degrades automatically", func(t *testing.T) {
		t.Parallel()
		hubA := newTestPeerHub(t, "Alice-Refused")
		hubB := newTestPeerHub(t, "Bob-Refused")
		t.Cleanup(func() {
			hubB.sup.peers.Stop(2 * time.Second)
			hubA.sup.peers.Stop(2 * time.Second)
		})

		// Allocate and immediately close a local port so dialing it gets ECONNREFUSED.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		deadAddr := "http://" + ln.Addr().String()
		_ = ln.Close()

		inv := createTestInvite(t, hubA)
		viewB, code, err := hubB.sup.peers.PairWithInvite(context.Background(), inv.InviteCode, "", "advise", []string{deadAddr})
		if err != nil || code != http.StatusOK {
			t.Fatalf("PairWithInvite expected auto fallback, got code=%d err=%v", code, err)
		}
		if viewB.LinkMode != peerLinkPullClient || viewB.Status != "pending_outgoing" {
			t.Fatalf("expected pull_client pending_outgoing on B, got %+v", viewB)
		}

		peersA, _ := hubA.sup.peers.ListPeers()
		if len(peersA) != 1 || peersA[0].LinkMode != peerLinkPullServer || peersA[0].Status != "pending_incoming" {
			t.Fatalf("expected pull_server pending_incoming on A, got %+v", peersA)
		}
		if len(peersA[0].Addrs) != 0 {
			t.Fatalf("pull_server must store empty remote addrs, got %v", peersA[0].Addrs)
		}
		if peersA[0].InboundHash == "" {
			t.Fatalf("pull_server must store single inbound token hash")
		}
		if tok := hubA.sup.peers.secrets.GetKey("peer:"+peersA[0].ID, "outbound_token"); tok != "" {
			t.Fatalf("pull_server must not retain outbound_token, got %q", tok)
		}
		peerB, _ := hubB.sup.peers.GetPeer(viewB.ID)
		if peerB.InboundHash != "" {
			t.Fatalf("pull_client must not retain inbound_hash, got %q", peerB.InboundHash)
		}
		if tok := hubB.sup.peers.secrets.GetKey("peer:"+peerB.ID, "outbound_token"); !isValidPeerTokenFormat(tok) {
			t.Fatalf("pull_client must persist outbound_token for polling, got %q", tok)
		}
	})

	t.Run("blackhole timeout degrades after 2s probe", func(t *testing.T) {
		t.Parallel()
		hubA := newTestPeerHub(t, "Alice-Blackhole")
		hubB := newTestPeerHub(t, "Bob-Blackhole")
		t.Cleanup(func() {
			hubB.sup.peers.Stop(2 * time.Second)
			hubA.sup.peers.Stop(2 * time.Second)
		})

		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		doneCh := make(chan struct{})
		t.Cleanup(func() {
			close(doneCh)
			_ = ln.Close()
		})
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go func(c net.Conn) {
					defer c.Close()
					<-doneCh
				}(conn)
			}
		}()

		inv := createTestInvite(t, hubA)
		start := time.Now()
		viewB, code, err := hubB.sup.peers.PairWithInvite(context.Background(), inv.InviteCode, "", "advise", []string{"http://" + ln.Addr().String()})
		elapsed := time.Since(start)
		if err != nil || code != http.StatusOK {
			t.Fatalf("PairWithInvite blackhole expected fallback, got code=%d err=%v", code, err)
		}
		if viewB.LinkMode != peerLinkPullClient {
			t.Fatalf("expected pull_client after blackhole timeout, got %+v", viewB)
		}
		if elapsed < 1800*time.Millisecond || elapsed > 5*time.Second {
			t.Fatalf("expected ~2s probe timeout, elapsed=%v", elapsed)
		}
	})
}

// T2: Loopback filtering against remote hub skips probe + legacy client compatibility.
func TestPeerPullLoopbackSkipAndLegacyCompat(t *testing.T) {
	t.Parallel()

	t.Run("empty selfAddrs skips 2s probe", func(t *testing.T) {
		t.Parallel()
		hubA := newTestPeerHub(t, "Alice-EmptyAddr")
		hubB := newTestPeerHub(t, "Bob-EmptyAddr")
		t.Cleanup(func() {
			hubB.sup.peers.Stop(2 * time.Second)
			hubA.sup.peers.Stop(2 * time.Second)
		})
		inv := createTestInvite(t, hubA)
		start := time.Now()
		viewB, code, err := hubB.sup.peers.PairWithInvite(context.Background(), inv.InviteCode, "", "advise", nil)
		if err != nil || code != http.StatusOK {
			t.Fatalf("PairWithInvite(nil): code=%d err=%v", code, err)
		}
		if viewB.LinkMode != peerLinkPullClient {
			t.Fatalf("expected pull_client, got %+v", viewB)
		}
		if time.Since(start) > time.Second {
			t.Fatalf("empty selfAddrs should skip 2s probe, took %v", time.Since(start))
		}
	})

	t.Run("loopback selfAddrs omitted when invite has non-loopback addr", func(t *testing.T) {
		t.Parallel()
		hubB := newTestPeerHub(t, "Bob-LoopbackFilter")
		t.Cleanup(func() { hubB.sup.peers.Stop(2 * time.Second) })

		// Unit assertions for hasNonLoopbackAddr.
		if hasNonLoopbackAddr([]string{"http://127.0.0.1:7788", "http://[::1]:7788", "http://localhost:7788"}) {
			t.Fatalf("loopback-only slice must report hasNonLoopbackAddr=false")
		}
		if !hasNonLoopbackAddr([]string{"http://127.0.0.1:7788", "http://192.0.2.10:7788"}) {
			t.Fatalf("slice with non-loopback addr must report hasNonLoopbackAddr=true")
		}

		// Bind a mock Hub A on an actual local non-loopback interface IP if available
		// so decodePeerInvite keeps the non-loopback URL and PairWithInvite exercises
		// the loopback-omission path over real HTTP.
		var ln net.Listener
		if ifAddrs, err := net.InterfaceAddrs(); err == nil {
			for _, a := range ifAddrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() || ipNet.IP.IsLinkLocalMulticast() || ipNet.IP.IsUnspecified() {
					continue
				}
				if l, lerr := net.Listen("tcp", net.JoinHostPort(ipNet.IP.String(), "0")); lerr == nil {
					ln = l
					break
				}
			}
		}
		if ln == nil {
			t.Skip("no bindable non-loopback interface address in test environment")
		}

		var gotReq peerPairAcceptReq
		mockA := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/peer/pair/accept" {
				http.NotFound(w, r)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&gotReq)
			writeJSON(w, http.StatusOK, peerPairAcceptResp{
				OK:                true,
				Status:            "pending",
				HubID:             "hub_remote_nonloop",
				HubName:           "RemoteA",
				Addrs:             []string{"http://" + ln.Addr().String()},
				OutboundTokenForB: newPeerToken(),
				LinkMode:          peerLinkPullServer,
				ProtocolVer:       peerProtocolVer,
			})
		}))
		mockA.Listener = ln
		mockA.Start()
		t.Cleanup(mockA.Close)

		invCode, err := encodePeerInvite(PeerInvitePayload{
			V:       2,
			Code:    "TESTCARDSECRET12345678",
			HubID:   "hub_remote_nonloop",
			HubName: "RemoteA",
			Addrs:   []string{mockA.URL},
			Kind:    "card",
		})
		if err != nil {
			t.Fatalf("encode invite: %v", err)
		}
		viewB, code, err := hubB.sup.peers.PairWithInvite(context.Background(), invCode, "", "advise", []string{"http://127.0.0.1:7788", "http://[::1]:7788"})
		if err != nil || code != http.StatusOK {
			t.Fatalf("PairWithInvite: code=%d err=%v", code, err)
		}
		if viewB.LinkMode != peerLinkPullClient {
			t.Fatalf("expected pull_client, got %+v", viewB)
		}
		if !gotReq.AcceptPullFallback {
			t.Fatalf("expected accept_pull_fallback=true")
		}
		if len(gotReq.Addrs) != 0 || gotReq.OutboundTokenForA != "" {
			t.Fatalf("expected loopback-only selfAddrs & outbound token to be omitted for remote invite, got addrs=%v tok=%q", gotReq.Addrs, gotReq.OutboundTokenForA)
		}
	})

	t.Run("legacy Hub A returning 422 appends upgrade hint", func(t *testing.T) {
		t.Parallel()
		hubB := newTestPeerHub(t, "Bob-OldRemote")
		t.Cleanup(func() { hubB.sup.peers.Stop(2 * time.Second) })
		oldA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "双向连通性校验失败"})
		}))
		t.Cleanup(oldA.Close)

		invCode, err := encodePeerInvite(PeerInvitePayload{
			V:       2,
			Code:    "TESTCARDSECRET12345678",
			HubID:   "hub_old_remote",
			HubName: "OldA",
			Addrs:   []string{oldA.URL},
			Kind:    "card",
		})
		if err != nil {
			t.Fatalf("encode invite: %v", err)
		}
		_, code, err := hubB.sup.peers.PairWithInvite(context.Background(), invCode, "", "advise", []string{hubB.http.URL})
		if err == nil || code != http.StatusUnprocessableEntity || !strings.Contains(err.Error(), "升级至最新版 Collie") {
			t.Fatalf("expected 422 with upgrade hint, got code=%d err=%v", code, err)
		}
	})

	t.Run("legacy client without accept_pull_fallback still gets 400 and 422", func(t *testing.T) {
		t.Parallel()
		hubA := newTestPeerHub(t, "Alice-Legacy")
		t.Cleanup(func() { hubA.sup.peers.Stop(2 * time.Second) })
		inv := createTestInvite(t, hubA)

		// Empty addrs without accept_pull_fallback -> 400.
		_, code, err := hubA.sup.peers.AcceptPair(context.Background(), peerPairAcceptReq{
			Code:              inv.Code,
			HubID:             "hub_legacy_1",
			HubName:           "Legacy1",
			Addrs:             nil,
			OutboundTokenForA: "",
			RequestApproval:   true,
		}, hubA.srv.publicURLs)
		if err == nil || code != http.StatusBadRequest {
			t.Fatalf("expected 400 for legacy empty addrs, got code=%d err=%v", code, err)
		}

		// Unreachable addr without accept_pull_fallback -> 422.
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		deadAddr := "http://" + ln.Addr().String()
		_ = ln.Close()
		_, code, err = hubA.sup.peers.AcceptPair(context.Background(), peerPairAcceptReq{
			Code:              inv.Code,
			HubID:             "hub_legacy_2",
			HubName:           "Legacy2",
			Addrs:             []string{deadAddr},
			OutboundTokenForA: newPeerToken(),
			RequestApproval:   true,
		}, hubA.srv.publicURLs)
		if err == nil || code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 for legacy unreachable addr, got code=%d err=%v", code, err)
		}
	})
}

// T3: Pre-approval security boundary — pending_incoming token strictly blocked on
// /inbox, /card, /ping, /poll?ack=..., and never sees outbox rows.
func TestPeerPullPreApprovalSecurityBoundary(t *testing.T) {
	t.Parallel()
	hubA, hubB, peerBOnA, peerAOnB := setupPullPair(t, false)
	tok := hubB.sup.peers.secrets.GetKey("peer:"+peerAOnB.ID, "outbound_token")
	if !isValidPeerTokenFormat(tok) {
		t.Fatalf("expected valid clp_ token on B")
	}

	// Seed a synthetic outbox row on A to prove pending_incoming cannot read or ACK it.
	seededID := "po_seeded_pending_guard"
	_, err := hubA.sup.db.Exec(`
		INSERT INTO peer_outbox(id, peer_id, event_type, msg_id, payload, created_at, expires_at)
		VALUES(?,?,?,?,?,?,?)`,
		seededID, peerBOnA.ID, "inbox", "pmsg_guard", `{"body":"secret"}`, time.Now().Unix(), time.Now().Add(time.Hour).Unix())
	if err != nil {
		t.Fatalf("seed outbox: %v", err)
	}

	doPeerReq := func(method, path string, body string) int {
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req, _ := http.NewRequest(method, hubA.http.URL+path, rd)
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := hubA.client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}

	if code := doPeerReq("POST", "/api/peer/inbox", `{"msg_id":"pmsg_1","topic_id":"t","kind":"ask","body":"hi","sent_at":"2026-12-01T00:00:00Z"}`); code != http.StatusForbidden {
		t.Fatalf("pending_incoming POST /inbox expected 403, got %d", code)
	}
	if code := doPeerReq("POST", "/api/peer/card", `{"hub_id":"`+peerBOnA.HubID+`"}`); code != http.StatusForbidden {
		t.Fatalf("pending_incoming POST /card expected 403, got %d", code)
	}
	if code := doPeerReq("GET", "/api/peer/ping", ""); code != http.StatusForbidden {
		t.Fatalf("pending_incoming GET /ping expected 403, got %d", code)
	}
	if code := doPeerReq("GET", "/api/peer/poll?wait=0&ack="+seededID, ""); code != http.StatusForbidden {
		t.Fatalf("pending_incoming GET /poll?ack=... expected 403, got %d", code)
	}
	if code := doPeerReq("GET", "/api/peer/poll?wait=0", ""); code != http.StatusNoContent {
		t.Fatalf("pending_incoming GET /poll?wait=0 expected 204 (no leak), got %d", code)
	}
	if got := countOutboxRows(t, hubA.sup.db, peerBOnA.ID); got != 1 {
		t.Fatalf("seeded outbox row must remain untouched while pending_incoming, count=%d", got)
	}
}

// T4: Zero-inbound approval + long-poll activation + A->B send + piggybacked ACK + cross-peer ACK isolation + B->A push.
func TestPeerPullZeroInboundApproveAndBidirectional(t *testing.T) {
	t.Parallel()
	hubA, hubB, peerBOnA, peerAOnB := setupPullPair(t, false)

	// Shut down hubB's HTTP listener completely to prove zero inbound reachability is needed.
	hubB.http.Close()

	// Start B's poller while still pending_outgoing.
	hubB.sup.peers.Start(context.Background())
	waitPeerPullCond(t, 3*time.Second, "B connected to A poll waiter", func() bool {
		return hubA.sup.peers.activeWaiterCount() == 1
	})

	// Approve on A: must succeed immediately (200 OK, zero 502).
	approveStart := time.Now()
	viewA, code, err := hubA.sup.peers.ApprovePeer(context.Background(), peerBOnA.ID, "", "", nil, hubA.srv.publicURLs)
	if err != nil || code != http.StatusOK {
		t.Fatalf("ApprovePeer pull_server: code=%d err=%v", code, err)
	}
	if time.Since(approveStart) > time.Second {
		t.Fatalf("ApprovePeer pull_server should be instant, took %v", time.Since(approveStart))
	}
	if viewA.Status != "active" || viewA.LinkMode != peerLinkPullServer {
		t.Fatalf("unexpected approved view on A: %+v", viewA)
	}

	// B receives activate event via long-poll, becomes active, and piggybacks ACK.
	waitPeerPullCond(t, 4*time.Second, "B activated and activate event ACKed", func() bool {
		p, _ := hubB.sup.peers.GetPeer(peerAOnB.ID)
		return p != nil && p.Status == "active" && countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0
	})

	// A -> B send via outbox; B receives and piggybacks ACK -> outbox deleted & status='delivered'.
	sendRes, code, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
		TopicID:       "hello-pull",
		Kind:          "ask",
		Subject:       "Can you check this?",
		Body:          "Hello across NAT!",
		Confirm:       true,
		ApprovalToken: hubA.approveSend(),
	}, hubA.token)
	if err != nil || code != http.StatusOK {
		t.Fatalf("SendToPeer A->B: code=%d err=%v", code, err)
	}
	if sendRes.Delivery != "queued" || sendRes.MsgID == "" {
		t.Fatalf("expected queued delivery, got %+v", sendRes)
	}

	waitPeerPullCond(t, 4*time.Second, "B received A->B message and ACKed outbox", func() bool {
		return hubB.sup.peers.hasPeerMessage(sendRes.MsgID) &&
			countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0 &&
			peerMessageStatus(t, hubA.sup.db, sendRes.MsgID) == "delivered"
	})

	// Cross-peer ACK isolation: seed an outbox row for another peer C on A, try ACKing it with B's token.
	otherOutboxID := "po_other_peer_isolated"
	_, err = hubA.sup.db.Exec(`
		INSERT INTO peer_outbox(id, peer_id, event_type, msg_id, payload, created_at, expires_at)
		VALUES(?,?,?,?,?,?,?)`,
		otherOutboxID, "other-peer-c", "inbox", "pmsg_other", `{}`, time.Now().Unix(), time.Now().Add(time.Hour).Unix())
	if err != nil {
		t.Fatalf("insert other peer outbox: %v", err)
	}
	tokB := hubB.sup.peers.secrets.GetKey("peer:"+peerAOnB.ID, "outbound_token")
	req, _ := http.NewRequest("GET", hubA.http.URL+"/api/peer/poll?wait=0&ack="+otherOutboxID, nil)
	req.Header.Set("Authorization", "Bearer "+tokB)
	resp, err := hubA.client.Do(req)
	if err != nil {
		t.Fatalf("cross-peer ack poll: %v", err)
	}
	resp.Body.Close()
	if got := countOutboxRows(t, hubA.sup.db, "other-peer-c"); got != 1 {
		t.Fatalf("cross-peer ACK must never delete another peer's outbox row, got count=%d", got)
	}

	// B -> A direct push over POST /api/peer/inbox using the single shared clp_ token.
	replyRes, code, err := hubB.sup.peers.SendToPeer(context.Background(), peerAOnB.ID, PeerSendRequest{
		TopicID:       "hello-pull",
		Kind:          "reply",
		InReplyTo:     sendRes.MsgID,
		Subject:       "Re: Can you check this?",
		Body:          "Looks good from behind NAT!",
		Confirm:       true,
		ApprovalToken: hubB.approveSend(),
	}, hubB.token)
	if err != nil || code != http.StatusOK {
		t.Fatalf("SendToPeer B->A: code=%d err=%v", code, err)
	}
	if !hubA.sup.peers.hasPeerMessage(replyRes.MsgID) {
		t.Fatalf("expected Hub A to receive B->A reply %s", replyRes.MsgID)
	}
}

// T5: Offline queueing + avatar card coalescing + 4-hour clock window acceptance (vs direct 10m rejection & future rejection).
func TestPeerPullOfflineQueueCardCoalesceAnd7DayClock(t *testing.T) {
	t.Parallel()
	hubA, hubB, peerBOnA, peerAOnB := setupPullPair(t, true)

	var clockUnix atomic.Int64
	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clockUnix.Store(baseTime.Unix())
	nowFn := func() time.Time { return time.Unix(clockUnix.Load(), 0).UTC() }
	hubA.sup.peers.nowFn = nowFn
	hubB.sup.peers.nowFn = nowFn

	// B is offline (poller not started yet). A sends 2 messages and 2 avatar card updates.
	m1, code, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
		TopicID: "offline-sync", Kind: "fyi", Subject: "First", Body: "Msg 1 while offline", Confirm: true, ApprovalToken: hubA.approveSend(),
	}, hubA.token)
	if err != nil || code != http.StatusOK {
		t.Fatalf("send M1: code=%d err=%v", code, err)
	}
	m2, code, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
		TopicID: "offline-sync", Kind: "fyi", Subject: "Second", Body: "Msg 2 while offline", Confirm: true, ApprovalToken: hubA.approveSend(),
	}, hubA.token)
	if err != nil || code != http.StatusOK {
		t.Fatalf("send M2: code=%d err=%v", code, err)
	}

	av1 := makeTestPNGAvatar(t, color.RGBA{R: 200, G: 50, B: 50, A: 255})
	av2 := makeTestPNGAvatar(t, color.RGBA{R: 40, G: 180, B: 90, A: 255})
	if err := hubA.sup.peers.PushCardToPeer(context.Background(), peerBOnA, av1); err != nil {
		t.Fatalf("PushCardToPeer av1: %v", err)
	}
	if err := hubA.sup.peers.PushCardToPeer(context.Background(), peerBOnA, av2); err != nil {
		t.Fatalf("PushCardToPeer av2: %v", err)
	}

	// Verify card coalescing: only 1 card row in peer_outbox, plus 2 inbox rows + 1 activate row.
	var cardRows int
	_ = hubA.sup.db.QueryRow(`SELECT COUNT(*) FROM peer_outbox WHERE peer_id = ? AND event_type = 'card'`, peerBOnA.ID).Scan(&cardRows)
	if cardRows != 1 {
		t.Fatalf("expected card coalescing to keep 1 card row, got %d", cardRows)
	}
	if pending := hubA.sup.peers.outboxPendingForPeer(peerBOnA.ID); pending != 2 {
		t.Fatalf("expected outboxPendingForPeer=2 inbox messages, got %d", pending)
	}

	// Advance clock by 4 hours (>10m direct skew window, well within 7-day pull window).
	clockUnix.Store(baseTime.Add(4 * time.Hour).Unix())

	// Direct HandleInbound must still reject a 4-hour-old message.
	_, directCode := hubB.sup.peers.HandleInbound(peerAOnB, PeerInboxPayload{
		MsgID:   "pmsg_direct_old",
		TopicID: "t",
		Kind:    "fyi",
		Body:    "too old for direct",
		SentAt:  baseTime.Format(time.RFC3339),
	})
	if directCode != http.StatusBadRequest {
		t.Fatalf("direct HandleInbound 4h old expected 400, got %d", directCode)
	}

	// Pull path must still reject future timestamp (>10m ahead).
	_, futureCode := hubB.sup.peers.handleInboundWithOpts(peerAOnB, PeerInboxPayload{
		MsgID:   "pmsg_pull_future",
		TopicID: "t",
		Kind:    "fyi",
		Body:    "from the future",
		SentAt:  baseTime.Add(4*time.Hour + 20*time.Minute).Format(time.RFC3339),
	}, inboundOpts{fromPull: true})
	if futureCode != http.StatusBadRequest {
		t.Fatalf("pull HandleInbound +20m future expected 400, got %d", futureCode)
	}

	// Start B's poller at T0+4h -> drains activate + M1 + M2 + coalesced card(av2).
	hubB.sup.peers.Start(context.Background())
	waitPeerPullCond(t, 4*time.Second, "offline batch consumed & ACKed at T0+4h", func() bool {
		p, _ := hubB.sup.peers.GetPeer(peerAOnB.ID)
		return p != nil &&
			p.Status == "active" &&
			p.Avatar == av2 &&
			hubB.sup.peers.hasPeerMessage(m1.MsgID) &&
			hubB.sup.peers.hasPeerMessage(m2.MsgID) &&
			countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0 &&
			peerMessageStatus(t, hubA.sup.db, m1.MsgID) == "delivered" &&
			peerMessageStatus(t, hubA.sup.db, m2.MsgID) == "delivered"
	})
}

// T6: Idempotent dedup on ACK loss / redelivery + poison-pill isolation + 429 partial ACK & retry.
func TestPeerPullIdempotencyPoisonPillAnd429(t *testing.T) {
	t.Parallel()

	t.Run("idempotent redelivery when first ACK is lost", func(t *testing.T) {
		t.Parallel()
		hubA, hubB, peerBOnA, peerAOnB := setupPullPair(t, true)
		// Activate B first.
		hubB.sup.peers.Start(context.Background())
		waitPeerPullCond(t, 3*time.Second, "B active", func() bool {
			p, _ := hubB.sup.peers.GetPeer(peerAOnB.ID)
			return p != nil && p.Status == "active" && countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0
		})
		hubB.sup.peers.Stop(2 * time.Second)

		// Proxy that drops the first request carrying ?ack= (simulating ACK loss over network).
		var droppedAck atomic.Bool
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("ack") != "" && !droppedAck.Swap(true) {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			req, _ := http.NewRequestWithContext(r.Context(), r.Method, hubA.http.URL+r.URL.RequestURI(), r.Body)
			req.Header = r.Header.Clone()
			resp, err := hubA.client.Do(req)
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			for k, vals := range resp.Header {
				for _, v := range vals {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
		}))
		t.Cleanup(proxy.Close)

		// Point B at proxy.
		addrsJSON, _ := json.Marshal([]string{proxy.URL})
		_, _ = hubB.sup.db.Exec(`UPDATE peers SET addrs=? WHERE id=?`, string(addrsJSON), peerAOnB.ID)

		res, code, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
			TopicID: "dedup-pull", Kind: "ask", Subject: "Once only", Body: "Deliver once", Confirm: true, ApprovalToken: hubA.approveSend(),
		}, hubA.token)
		if err != nil || code != http.StatusOK {
			t.Fatalf("send: code=%d err=%v", code, err)
		}

		hubB.sup.peers.Start(context.Background())
		waitPeerPullCond(t, 4*time.Second, "redelivered event deduped and eventually ACKed", func() bool {
			return droppedAck.Load() &&
				hubB.sup.peers.hasPeerMessage(res.MsgID) &&
				countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0
		})

		var msgCount int
		_ = hubB.sup.db.QueryRow(`SELECT COUNT(*) FROM peer_messages WHERE msg_id = ?`, res.MsgID).Scan(&msgCount)
		if msgCount != 1 {
			t.Fatalf("expected exactly 1 peer_messages row on B, got %d", msgCount)
		}
		hubB.sup.mu.Lock()
		trigCount := 0
		for _, tr := range hubB.sup.st.Triggers {
			if tr.Key == "peer:"+peerAOnB.ID+":"+res.MsgID {
				trigCount++
			}
		}
		hubB.sup.mu.Unlock()
		if trigCount != 1 {
			t.Fatalf("expected exactly 1 trigger on B after redelivery, got %d", trigCount)
		}
	})

	t.Run("poison pill skipped and ACKed without blocking subsequent valid event", func(t *testing.T) {
		t.Parallel()
		hubA, hubB, peerBOnA, _ := setupPullPair(t, true)
		now := time.Now()
		exp := now.Add(time.Hour).Unix()

		// 1) Malformed JSON payload (poison pill).
		_, _ = hubA.sup.db.Exec(`
			INSERT INTO peer_outbox(id, peer_id, event_type, msg_id, payload, created_at, expires_at)
			VALUES(?,?,?,?,?,?,?)`,
			"po_poison_json", peerBOnA.ID, "inbox", "", `{not-json`, now.Unix(), exp)
		// 2) Valid JSON but +30m future timestamp (deterministic 400 poison pill).
		futurePayload, _ := json.Marshal(PeerInboxPayload{
			MsgID:   "pmsg_poison_future",
			TopicID: "bad",
			Kind:    "ask",
			Body:    "future poison",
			SentAt:  now.Add(30 * time.Minute).Format(time.RFC3339),
		})
		_, _ = hubA.sup.db.Exec(`
			INSERT INTO peer_outbox(id, peer_id, event_type, msg_id, payload, created_at, expires_at)
			VALUES(?,?,?,?,?,?,?)`,
			"po_poison_future", peerBOnA.ID, "inbox", "pmsg_poison_future", string(futurePayload), now.Unix(), exp)

		// 3) Valid message behind the poison pills.
		goodRes, code, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
			TopicID: "after-poison", Kind: "fyi", Subject: "Good", Body: "Must arrive!", Confirm: true, ApprovalToken: hubA.approveSend(),
		}, hubA.token)
		if err != nil || code != http.StatusOK {
			t.Fatalf("send good msg: code=%d err=%v", code, err)
		}

		hubB.sup.peers.Start(context.Background())
		waitPeerPullCond(t, 4*time.Second, "poison skipped & good msg delivered", func() bool {
			return hubB.sup.peers.hasPeerMessage(goodRes.MsgID) && countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0
		})
		if hubB.sup.peers.hasPeerMessage("pmsg_poison_future") {
			t.Fatalf("future poison message must not be accepted into peer_messages")
		}
	})

	t.Run("429 backpressure flushes partial ACK and retries remainder", func(t *testing.T) {
		t.Parallel()
		hubA, hubB, peerBOnA, peerAOnB := setupPullPair(t, true)
		// Activate B first so activate event is cleared.
		hubB.sup.peers.Start(context.Background())
		waitPeerPullCond(t, 3*time.Second, "B active", func() bool {
			p, _ := hubB.sup.peers.GetPeer(peerAOnB.ID)
			return p != nil && p.Status == "active" && countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0
		})
		hubB.sup.peers.Stop(2 * time.Second)

		// Tighten per-peer bucket on B: burst=1, refill=5/sec (~200ms per token), retry429=250ms.
		hubB.sup.peers.mu.Lock()
		hubB.sup.peers.peerBurst = 1
		hubB.sup.peers.peerRatePerMin = 300 // 5/sec -> refills in 200ms
		delete(hubB.sup.peers.peerBuckets, peerAOnB.ID)
		hubB.sup.peers.pollRetry429 = 250 * time.Millisecond
		hubB.sup.peers.mu.Unlock()

		m1, _, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
			TopicID: "rl-pull", Kind: "fyi", Subject: "One", Body: "Msg 1", Confirm: true, ApprovalToken: hubA.approveSend(),
		}, hubA.token)
		if err != nil {
			t.Fatalf("send m1: %v", err)
		}
		m2, _, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
			TopicID: "rl-pull", Kind: "fyi", Subject: "Two", Body: "Msg 2", Confirm: true, ApprovalToken: hubA.approveSend(),
		}, hubA.token)
		if err != nil {
			t.Fatalf("send m2: %v", err)
		}

		hubB.sup.peers.Start(context.Background())
		waitPeerPullCond(t, 4*time.Second, "both messages delivered across 429 retry", func() bool {
			return hubB.sup.peers.hasPeerMessage(m1.MsgID) &&
				hubB.sup.peers.hasPeerMessage(m2.MsgID) &&
				countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0
		})
	})
}

// T7: Reject pending, revoke online, and revoke+block offline all converge cleanly.
func TestPeerPullRejectRevokeAndBlockConvergence(t *testing.T) {
	t.Parallel()

	t.Run("reject pending wakes hanging poll immediately", func(t *testing.T) {
		t.Parallel()
		hubA, hubB, peerBOnA, peerAOnB := setupPullPair(t, false)
		hubB.sup.peers.Start(context.Background())
		waitPeerPullCond(t, 3*time.Second, "B hanging on poll", func() bool {
			return hubA.sup.peers.activeWaiterCount() == 1
		})

		if _, code, err := hubA.sup.peers.RejectPeer(context.Background(), peerBOnA.ID, false); err != nil || code != http.StatusOK {
			t.Fatalf("RejectPeer: code=%d err=%v", code, err)
		}
		waitPeerPullCond(t, 3*time.Second, "B converged to revoked_by_peer and poller stopped", func() bool {
			p, _ := hubB.sup.peers.GetPeer(peerAOnB.ID)
			return p != nil && p.Status == "revoked_by_peer" && hubB.sup.peers.activePollerCount() == 0
		})
	})

	t.Run("revoke active online wakes poll and wipes outbox", func(t *testing.T) {
		t.Parallel()
		hubA, hubB, peerBOnA, peerAOnB := setupPullPair(t, true)
		hubB.sup.peers.Start(context.Background())
		waitPeerPullCond(t, 3*time.Second, "B active & polling", func() bool {
			p, _ := hubB.sup.peers.GetPeer(peerAOnB.ID)
			return p != nil && p.Status == "active" && hubA.sup.peers.activeWaiterCount() == 1
		})

		if _, code, err := hubA.sup.peers.RevokePeer(context.Background(), peerBOnA.ID, false); err != nil || code != http.StatusOK {
			t.Fatalf("RevokePeer: code=%d err=%v", code, err)
		}
		waitPeerPullCond(t, 3*time.Second, "B converged to revoked_by_peer", func() bool {
			p, _ := hubB.sup.peers.GetPeer(peerAOnB.ID)
			return p != nil && p.Status == "revoked_by_peer" && hubB.sup.peers.activePollerCount() == 0
		})
		if got := countOutboxRows(t, hubA.sup.db, peerBOnA.ID); got != 0 {
			t.Fatalf("outbox must be wiped on revoke, got %d", got)
		}
	})

	t.Run("revoke and block while B offline wipes outbox and B converges on 403", func(t *testing.T) {
		t.Parallel()
		hubA, hubB, peerBOnA, peerAOnB := setupPullPair(t, true)
		// Queue a message while B is offline.
		if _, _, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
			TopicID: "before-block", Kind: "fyi", Subject: "Bye", Body: "Will be wiped", Confirm: true, ApprovalToken: hubA.approveSend(),
		}, hubA.token); err != nil {
			t.Fatalf("send before block: %v", err)
		}
		if countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0 {
			t.Fatalf("expected queued outbox rows before revoke")
		}

		if _, code, err := hubA.sup.peers.RevokePeer(context.Background(), peerBOnA.ID, true); err != nil || code != http.StatusOK {
			t.Fatalf("RevokePeer(block=true): code=%d err=%v", code, err)
		}
		if got := countOutboxRows(t, hubA.sup.db, peerBOnA.ID); got != 0 {
			t.Fatalf("outbox must be wiped on revoke+block, got %d", got)
		}

		// B comes back online -> hits 403 peer blocked -> converges to revoked_by_peer and exits poller.
		hubB.sup.peers.Start(context.Background())
		waitPeerPullCond(t, 3*time.Second, "B converged to revoked_by_peer on 403 blocked", func() bool {
			p, _ := hubB.sup.peers.GetPeer(peerAOnB.ID)
			return p != nil && p.Status == "revoked_by_peer" && hubB.sup.peers.activePollerCount() == 0
		})
	})
}

// T8: Per-peer 64-message quota, 7-day TTL expiry, single-connection replacement, and graceful Stop.
func TestPeerPullQuotaTTLDualConnectAndGracefulStop(t *testing.T) {
	t.Parallel()

	t.Run("64 quota cap and 7-day TTL expiration", func(t *testing.T) {
		t.Parallel()
		hubA, _, peerBOnA, _ := setupPullPair(t, true)
		// Clear the initial activate row so all 64 slots are inbox messages.
		_, _ = hubA.sup.db.Exec(`DELETE FROM peer_outbox WHERE peer_id = ?`, peerBOnA.ID)

		var clockUnix atomic.Int64
		base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
		clockUnix.Store(base.Unix())
		hubA.sup.peers.nowFn = func() time.Time { return time.Unix(clockUnix.Load(), 0).UTC() }

		msgIDs := make([]string, 0, peerOutboxMaxPerPeer)
		for i := 0; i < peerOutboxMaxPerPeer; i++ {
			res, code, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
				TopicID: "quota", Kind: "fyi", Subject: fmt.Sprintf("M%d", i), Body: fmt.Sprintf("body %d", i), Confirm: true, ApprovalToken: hubA.approveSend(),
			}, hubA.token)
			if err != nil || code != http.StatusOK {
				t.Fatalf("send #%d failed: code=%d err=%v", i, code, err)
			}
			msgIDs = append(msgIDs, res.MsgID)
		}
		// 65th message must fail with 429.
		_, code, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
			TopicID: "quota", Kind: "fyi", Subject: "Overflow", Body: "65th", Confirm: true, ApprovalToken: hubA.approveSend(),
		}, hubA.token)
		if err == nil || code != http.StatusTooManyRequests {
			t.Fatalf("expected 429 on 65th message, got code=%d err=%v", code, err)
		}

		// Advance clock past 7-day TTL -> prune deletes all outbox rows & marks peer_messages='expired'.
		clockUnix.Store(base.Add(peerOutboxTTL + time.Minute).Unix())
		pruned := hubA.sup.peers.pruneExpiredOutbox()
		if pruned != peerOutboxMaxPerPeer {
			t.Fatalf("expected %d expired rows pruned, got %d", peerOutboxMaxPerPeer, pruned)
		}
		if got := countOutboxRows(t, hubA.sup.db, peerBOnA.ID); got != 0 {
			t.Fatalf("expected 0 outbox rows after TTL prune, got %d", got)
		}
		if st := peerMessageStatus(t, hubA.sup.db, msgIDs[0]); st != "expired" {
			t.Fatalf("expected expired status on msg %s, got %q", msgIDs[0], st)
		}
		if st := peerMessageStatus(t, hubA.sup.db, msgIDs[len(msgIDs)-1]); st != "expired" {
			t.Fatalf("expected expired status on last msg, got %q", st)
		}
	})

	t.Run("concurrent second poll replaces first with immediate 204", func(t *testing.T) {
		t.Parallel()
		hubA, hubB, peerBOnA, peerAOnB := setupPullPair(t, true)
		// Clear activate row so polls actually block waiting.
		_, _ = hubA.sup.db.Exec(`DELETE FROM peer_outbox WHERE peer_id = ?`, peerBOnA.ID)
		tok := hubB.sup.peers.secrets.GetKey("peer:"+peerAOnB.ID, "outbound_token")

		poll1Done := make(chan int, 1)
		go func() {
			req, _ := http.NewRequest("GET", hubA.http.URL+"/api/peer/poll?wait=25", nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			resp, err := hubA.client.Do(req)
			if err != nil {
				poll1Done <- -1
				return
			}
			resp.Body.Close()
			poll1Done <- resp.StatusCode
		}()

		waitPeerPullCond(t, 2*time.Second, "poll 1 registered", func() bool {
			return hubA.sup.peers.activeWaiterCount() == 1
		})

		ctx2, cancel2 := context.WithCancel(context.Background())
		defer cancel2()
		poll2Done := make(chan int, 1)
		go func() {
			req, _ := http.NewRequestWithContext(ctx2, "GET", hubA.http.URL+"/api/peer/poll?wait=25", nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			resp, err := hubA.client.Do(req)
			if err != nil {
				poll2Done <- -1
				return
			}
			resp.Body.Close()
			poll2Done <- resp.StatusCode
		}()

		select {
		case code1 := <-poll1Done:
			if code1 != http.StatusNoContent {
				t.Fatalf("replaced poll 1 expected 204, got %d", code1)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("poll 1 was not immediately replaced by poll 2")
		}
		if got := hubA.sup.peers.activeWaiterCount(); got != 1 {
			t.Fatalf("expected 1 active waiter after replacement, got %d", got)
		}
		cancel2()
		<-poll2Done
	})

	t.Run("graceful Stop exits all pollers and waiters cleanly", func(t *testing.T) {
		t.Parallel()
		hubA, hubB, _, peerAOnB := setupPullPair(t, true)
		hubB.sup.peers.Start(context.Background())
		waitPeerPullCond(t, 3*time.Second, "B active & waiter registered", func() bool {
			p, _ := hubB.sup.peers.GetPeer(peerAOnB.ID)
			return p != nil && p.Status == "active" && hubA.sup.peers.activeWaiterCount() == 1
		})

		stopStart := time.Now()
		hubB.sup.peers.Stop(2 * time.Second)
		hubA.sup.peers.Stop(2 * time.Second)
		if time.Since(stopStart) > 2*time.Second {
			t.Fatalf("Stop took too long: %v", time.Since(stopStart))
		}
		if got := hubB.sup.peers.activePollerCount(); got != 0 {
			t.Fatalf("expected 0 active pollers on B after Stop, got %d", got)
		}
		if got := hubA.sup.peers.activeWaiterCount(); got != 0 {
			t.Fatalf("expected 0 active waiters on A after Stop, got %d", got)
		}
	})
}

// T9: PingPeer reflects pull_online & outbox_pending across peer pause/resume and global inbox toggle.
func TestPeerPullPingOnlinePauseAndGlobalToggle(t *testing.T) {
	t.Parallel()
	hubA, hubB, peerBOnA, peerAOnB := setupPullPair(t, true)
	hubB.sup.peers.Start(context.Background())

	waitPeerPullCond(t, 3*time.Second, "B online on A", func() bool {
		p, _ := hubB.sup.peers.GetPeer(peerAOnB.ID)
		return p != nil && p.Status == "active" && hubA.sup.peers.isPullOnline(peerBOnA.ID) && countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0
	})

	ping1, code := hubA.sup.peers.PingPeer(context.Background(), peerBOnA.ID)
	if code != http.StatusOK || !ping1.OK || !ping1.PullOnline || ping1.LinkMode != peerLinkPullServer || ping1.OutboxPending != 0 {
		t.Fatalf("expected online pull_server ping, got code=%d res=%+v", code, ping1)
	}

	// Pause peer A on B -> B stops poller -> A's PingPeer reports offline immediately.
	paused := "paused"
	if _, _, code, err := hubB.sup.peers.UpdatePeer(context.Background(), peerAOnB.ID, nil, nil, &paused, nil); err != nil || code != http.StatusOK {
		t.Fatalf("pause peer on B: code=%d err=%v", code, err)
	}
	waitPeerPullCond(t, 3*time.Second, "B stopped polling and A sees offline", func() bool {
		return hubB.sup.peers.activePollerCount() == 0 && !hubA.sup.peers.isPullOnline(peerBOnA.ID)
	})

	// While B is paused, A queues a message -> PingPeer reports offline + outbox_pending=1.
	queuedMsg, _, err := hubA.sup.peers.SendToPeer(context.Background(), peerBOnA.ID, PeerSendRequest{
		TopicID: "while-paused", Kind: "fyi", Subject: "Queued", Body: "Wait for resume", Confirm: true, ApprovalToken: hubA.approveSend(),
	}, hubA.token)
	if err != nil {
		t.Fatalf("send while paused: %v", err)
	}
	ping2, _ := hubA.sup.peers.PingPeer(context.Background(), peerBOnA.ID)
	if ping2.OK || ping2.PullOnline || ping2.OutboxPending != 1 || ping2.Error == "" {
		t.Fatalf("expected offline ping with outbox_pending=1, got %+v", ping2)
	}

	// Resume peer A on B -> B restarts poller, drains queued message, A sees online again.
	active := "active"
	if _, _, code, err := hubB.sup.peers.UpdatePeer(context.Background(), peerAOnB.ID, nil, nil, &active, nil); err != nil || code != http.StatusOK {
		t.Fatalf("resume peer on B: code=%d err=%v", code, err)
	}
	waitPeerPullCond(t, 4*time.Second, "B resumed, drained queued msg, and online on A", func() bool {
		return hubB.sup.peers.hasPeerMessage(queuedMsg.MsgID) &&
			hubA.sup.peers.isPullOnline(peerBOnA.ID) &&
			countOutboxRows(t, hubA.sup.db, peerBOnA.ID) == 0
	})
	ping3, _ := hubA.sup.peers.PingPeer(context.Background(), peerBOnA.ID)
	if !ping3.OK || !ping3.PullOnline || ping3.OutboxPending != 0 {
		t.Fatalf("expected online ping after resume, got %+v", ping3)
	}

	// Global peer inbox toggle off on B -> stops poller -> A sees offline; toggle on -> recovers.
	off := false
	if _, _, err := hubB.sup.peers.UpdateSettings(&off, nil); err != nil {
		t.Fatalf("disable global peer inbox: %v", err)
	}
	waitPeerPullCond(t, 3*time.Second, "global toggle off stops poller & A sees offline", func() bool {
		return hubB.sup.peers.activePollerCount() == 0 && !hubA.sup.peers.isPullOnline(peerBOnA.ID)
	})
	on := true
	if _, _, err := hubB.sup.peers.UpdateSettings(&on, nil); err != nil {
		t.Fatalf("enable global peer inbox: %v", err)
	}
	waitPeerPullCond(t, 3*time.Second, "global toggle on reconnects poller", func() bool {
		return hubB.sup.peers.activePollerCount() == 1 && hubA.sup.peers.isPullOnline(peerBOnA.ID)
	})
}

// Verify legacy SQLite databases without peers.link_mode or peer_outbox migrate cleanly.
func TestPeerPullLegacyDBMigration(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "herd.db")

	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	_, err = rawDB.Exec(`
		CREATE TABLE peers (
			id TEXT PRIMARY KEY,
			hub_id TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			note TEXT NOT NULL DEFAULT '',
			avatar TEXT NOT NULL DEFAULT '',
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
		INSERT INTO peers(id, hub_id, name, addrs, mode, status, inbound_hash, protocol_ver, created_at, updated_at)
		VALUES('legacy-pal', 'hub_legacy_migr', 'Legacy Pal', '["http://127.0.0.1:7788"]', 'advise', 'active', '', 2, 1700000000, 1700000000);
	`)
	if err != nil {
		t.Fatalf("seed legacy schema: %v", err)
	}
	_ = rawDB.Close()

	db, err := openDB(dbPath)
	if err != nil {
		t.Fatalf("openDB migrate: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	pm := newPeerManager(nil, db, nil)
	p, err := pm.GetPeer("legacy-pal")
	if err != nil || p == nil {
		t.Fatalf("GetPeer legacy-pal after migration: p=%+v err=%v", p, err)
	}
	if p.LinkMode != peerLinkDirect {
		t.Fatalf("expected migrated legacy peer link_mode='direct', got %q", p.LinkMode)
	}
	if err := pm.enqueueOutboxCard("legacy-pal", []byte(`{"hub_id":"hub_x"}`)); err != nil {
		t.Fatalf("peer_outbox should exist after migration, got err=%v", err)
	}
	if got := countOutboxRows(t, db, "legacy-pal"); got != 1 {
		t.Fatalf("expected 1 outbox row after migration, got %d", got)
	}
}

// Verify AcceptPair rate-limiting and max 20 pending_incoming cap protect pull fallback against abuse.
func TestPeerPullAcceptRateLimitAndPendingCap(t *testing.T) {
	t.Parallel()
	hubA := newTestPeerHub(t, "Alice-Cap")
	t.Cleanup(func() { hubA.sup.peers.Stop(2 * time.Second) })
	inv := createTestInvite(t, hubA)

	// Allow high burst temporarily to fill up the 20 pending_incoming cap.
	hubA.sup.peers.mu.Lock()
	hubA.sup.peers.pairAcceptBucket = newTokenBucket(1000, 1000)
	hubA.sup.peers.mu.Unlock()

	for i := 0; i < peerMaxPendingIncoming; i++ {
		_, code, err := hubA.sup.peers.AcceptPair(context.Background(), peerPairAcceptReq{
			Code:               inv.Code,
			HubID:              fmt.Sprintf("hub_pending_%02d", i),
			HubName:            fmt.Sprintf("Pending %d", i),
			RequestApproval:    true,
			AcceptPullFallback: true,
		}, hubA.srv.publicURLs)
		if err != nil || code != http.StatusOK {
			t.Fatalf("pending #%d failed: code=%d err=%v", i, code, err)
		}
	}
	// 21st distinct pending_incoming must be rejected with 429.
	_, code, err := hubA.sup.peers.AcceptPair(context.Background(), peerPairAcceptReq{
		Code:               inv.Code,
		HubID:              "hub_pending_overflow",
		HubName:            "Overflow",
		RequestApproval:    true,
		AcceptPullFallback: true,
	}, hubA.srv.publicURLs)
	if err == nil || code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 21st pending_incoming, got code=%d err=%v", code, err)
	}

	// Rate-limit check on a fresh Hub A with default 10-burst bucket.
	hubA2 := newTestPeerHub(t, "Alice-RL")
	t.Cleanup(func() { hubA2.sup.peers.Stop(2 * time.Second) })
	inv2 := createTestInvite(t, hubA2)
	var hit429 bool
	for i := 0; i < 12; i++ {
		_, code, _ := hubA2.sup.peers.AcceptPair(context.Background(), peerPairAcceptReq{
			Code:               inv2.Code,
			HubID:              fmt.Sprintf("hub_rl_%02d", i),
			HubName:            fmt.Sprintf("RL %d", i),
			RequestApproval:    true,
			AcceptPullFallback: true,
		}, hubA2.srv.publicURLs)
		if code == http.StatusTooManyRequests {
			hit429 = true
			break
		}
	}
	if !hit429 {
		t.Fatalf("expected AcceptPair rate limit (429) after burst")
	}
}
