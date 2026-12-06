package collie

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type testPeerHub struct {
	t      *testing.T
	dir    string
	token  string
	srv    *Server
	sup    *Super
	http   *httptest.Server
	client *http.Client
}

func newTestPeerHub(t *testing.T, name string) *testPeerHub {
	t.Helper()
	dir := t.TempDir()
	tok := "master-" + name + "-0123456789abcdef"
	srv := &Server{
		herdr: newHerdr(filepath.Join(dir, "herdr.sock"), name, dir),
		token: tok,
		home:  dir,
	}
	sup, err := newSuper(srv, dir)
	if err != nil {
		t.Fatalf("newSuper(%s): %v", name, err)
	}
	t.Cleanup(func() { _ = sup.db.Close() })
	srv.sup = sup
	srv.auths = newAuth(sup.db, tok)
	// httptest hubs bind 127.0.0.1, so E2E pairing cards need loopback addrs.
	// Production hubs never set this; see CreateInviteWithReset.
	sup.peers.allowLoopbackInvite = true
	_, _, err = sup.peers.UpdateSettings(nil, &name)
	if err != nil {
		t.Fatalf("set hub name: %v", err)
	}

	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(ts.Close)
	srv.publicURLs = []string{ts.URL}

	return &testPeerHub{
		t:      t,
		dir:    dir,
		token:  tok,
		srv:    srv,
		sup:    sup,
		http:   ts,
		client: ts.Client(),
	}
}

func mustActivateTestApproval(t *testing.T, sp *Super) string {
	t.Helper()
	e, _ := sp.ReplyWithTopic(mainThread, "草稿待确认", "", []string{"确认发送", "取消"}, false, nil, SourceMeta{}, false, "")
	sp.mu.Lock()
	tok, ok := sp.activateApprovalOnPickLocked(e.ID, "确认发送", "t-test", sp.now())
	sp.mu.Unlock()
	if !ok || tok == "" {
		t.Fatalf("failed to activate test approval token for %s", e.ID)
	}
	return tok
}

func (h *testPeerHub) approveSend() string {
	h.t.Helper()
	return mustActivateTestApproval(h.t, h.sup)
}

func (h *testPeerHub) doOwner(method, path string, body any) (*http.Response, []byte) {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			h.t.Fatalf("marshal: %v", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, h.http.URL+path, rd)
	if err != nil {
		h.t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := h.client.Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

func disableAuthDelaysForTest(t *testing.T) {
	t.Helper()
	if authFailDelay == 0 && pairFailDelay == 0 {
		return
	}
	oldAuth := authFailDelay
	oldPair := pairFailDelay
	authFailDelay = 0
	pairFailDelay = 0
	t.Cleanup(func() {
		authFailDelay = oldAuth
		pairFailDelay = oldPair
	})
}

func TestPeerDualHubEndToEndLoopback(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	hubA := newTestPeerHub(t, "Alice的边牧")
	hubB := newTestPeerHub(t, "Bob的边牧")

	// 1. Hub A generates a permanent business card & local QR PNG encoding the /join/# URL.
	resp, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
	if resp.StatusCode != 200 {
		t.Fatalf("invite status=%d body=%s", resp.StatusCode, raw)
	}
	var inv PeerInviteResult
	if err := json.Unmarshal(raw, &inv); err != nil {
		t.Fatalf("unmarshal invite: %v", err)
	}
	if !strings.HasPrefix(inv.InviteCode, peerInvitePrefixV2) || !strings.HasPrefix(inv.JoinURL, peerJoinBaseURL+"2.") || !inv.Permanent || inv.ExpiresAt != nil || len(inv.Code) != 22 || len(inv.Addrs) == 0 {
		t.Fatalf("bad permanent card result: %+v", inv)
	}

	// Verify built-in local QR code renders valid PNG for the full /join/# URL.
	qrReq, _ := http.NewRequest("GET", hubA.http.URL+"/api/qr?text="+strings.ReplaceAll(strings.ReplaceAll(inv.JoinURL, "#", "%23"), "+", "%2B"), nil)
	qrReq.Header.Set("Authorization", "Bearer "+hubA.token)
	qrResp, err := hubA.client.Do(qrReq)
	if err != nil {
		t.Fatalf("GET /api/qr: %v", err)
	}
	qrBytes, _ := io.ReadAll(qrResp.Body)
	qrResp.Body.Close()
	if qrResp.StatusCode != 200 || !bytes.HasPrefix(qrBytes, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("expected valid PNG QR, got status=%d len=%d", qrResp.StatusCode, len(qrBytes))
	}

	// Self-pairing must be rejected.
	resp, raw = hubA.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": inv.JoinURL})
	if resp.StatusCode != 400 {
		t.Fatalf("self-pair expected 400, got %d: %s", resp.StatusCode, raw)
	}

	// 2. Hub B submits a friend request using multi-line share text wrapping the /join/# URL.
	shareCopy := "来加我的 Collie 好友边牧「Alice的边牧」，点击链接即可发起申请：\n" + inv.JoinURL
	resp, raw = hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{
		"invite_code": shareCopy,
		"name":        "Alice的边牧",
		"mode":        "advise",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("pair B->A failed: status=%d body=%s", resp.StatusCode, raw)
	}
	var pairRes struct {
		OK      bool     `json:"ok"`
		Pending bool     `json:"pending"`
		Peer    PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &pairRes); err != nil || !pairRes.OK || !pairRes.Pending || pairRes.Peer.ID == "" || pairRes.Peer.Status != "pending_outgoing" {
		t.Fatalf("unexpected pending pair response: %s", raw)
	}
	peerAOnB := pairRes.Peer.ID

	// Before approval: Hub B has no outbound_token and cannot send to Hub A (403).
	if hubB.sup.secrets.HasKey("peer:"+peerAOnB, "outbound_token") {
		t.Fatalf("pending_outgoing peer must NOT hold an outbound_token before approval")
	}
	resp, raw = hubB.doOwner("POST", "/api/super/peers/"+peerAOnB+"/send", map[string]any{
		"topic_id":       "before-approve",
		"kind":           "ask",
		"body":           "未通过前不允许发信",
		"confirm":        true,
		"approval_token": hubB.approveSend(),
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("send before approval expected 403, got %d: %s", resp.StatusCode, raw)
	}

	// Verify Hub A now has Hub B as pending_incoming with ZERO inbound_hash, and exposes pending_incoming=1 in superView.
	resp, raw = hubA.doOwner("GET", "/api/super/peers", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/super/peers A: %d %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), peerTokenPrefix) {
		t.Fatalf("GET /api/super/peers leaked plaintext clp_ token: %s", raw)
	}
	var listA struct {
		HubID string     `json:"hub_id"`
		Peers []PeerView `json:"peers"`
	}
	if err := json.Unmarshal(raw, &listA); err != nil || len(listA.Peers) != 1 || listA.Peers[0].Status != "pending_incoming" {
		t.Fatalf("expected 1 pending_incoming peer on A, got %s", raw)
	}
	peerBOnA := listA.Peers[0].ID

	var preApproveHash string
	if err := hubA.sup.db.QueryRow(`SELECT inbound_hash FROM peers WHERE id=?`, peerBOnA).Scan(&preApproveHash); err != nil {
		t.Fatalf("query A inbound_hash: %v", err)
	}
	if preApproveHash != "" {
		t.Fatalf("pending_incoming peer on A must have empty inbound_hash before approval, got %q", preApproveHash)
	}
	// Hub A's handshake token for B MUST NOT be allowed to post to B's /api/peer/inbox before activation.
	preTokAtoB := hubA.sup.secrets.GetKey("peer:"+peerBOnA, "outbound_token")
	preInboxEnv, _ := json.Marshal(PeerInboxPayload{
		MsgID: newPeerMsgID(), TopicID: "pre-act", Kind: "ask", Body: "提前发信应被拒", SentAt: time.Now().Format(time.RFC3339),
	})
	preReq, _ := http.NewRequest("POST", hubB.http.URL+"/api/peer/inbox", bytes.NewReader(preInboxEnv))
	preReq.Header.Set("Authorization", "Bearer "+preTokAtoB)
	preReq.Header.Set("Content-Type", "application/json")
	preResp, _ := hubB.client.Do(preReq)
	preResp.Body.Close()
	if preResp.StatusCode != http.StatusForbidden {
		t.Fatalf("inbox call to pending_outgoing Hub B must return 403, got %d", preResp.StatusCode)
	}
	// Cannot bypass approval via PATCH status=active.
	resp, raw = hubA.doOwner("PATCH", "/api/super/peers/"+peerBOnA, map[string]any{"status": "active"})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("PATCH pending_incoming to active expected 409, got %d: %s", resp.StatusCode, raw)
	}

	// Permanent card is multi-scan: Hub C can also submit a request with the EXACT SAME card!
	hubC := newTestPeerHub(t, "Charlie的边牧")
	resp, raw = hubC.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": inv.InviteCode})
	if resp.StatusCode != 200 {
		t.Fatalf("second requester C using permanent card expected 200, got %d: %s", resp.StatusCode, raw)
	}
	// Hub A rejects Hub C cleanly (never granting credentials).
	_, raw = hubA.doOwner("GET", "/api/super/peers", nil)
	var listAC struct{ Peers []PeerView }
	_ = json.Unmarshal(raw, &listAC)
	var peerCOnA string
	for _, x := range listAC.Peers {
		if x.ID != peerBOnA {
			peerCOnA = x.ID
		}
	}
	if peerCOnA == "" {
		t.Fatalf("expected Hub C pending_incoming on Hub A")
	}
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerCOnA+"/reject", map[string]any{"block": false})
	if resp.StatusCode != 200 {
		t.Fatalf("reject C failed: %d %s", resp.StatusCode, raw)
	}

	// 2b. Hub A approves Hub B -> activates both sides atomically!
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/approve", map[string]any{"mode": "advise"})
	if resp.StatusCode != 200 {
		t.Fatalf("approve B failed: %d %s", resp.StatusCode, raw)
	}
	var approveRes struct {
		OK   bool     `json:"ok"`
		Peer PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &approveRes); err != nil || !approveRes.OK || approveRes.Peer.Status != "active" {
		t.Fatalf("unexpected approve response: %s", raw)
	}
	// Hub B must now be active automatically too!
	_, raw = hubB.doOwner("GET", "/api/super/peers", nil)
	var listB struct{ Peers []PeerView }
	_ = json.Unmarshal(raw, &listB)
	if len(listB.Peers) != 1 || listB.Peers[0].Status != "active" {
		t.Fatalf("expected Hub B to transition to active after A's approval, got %s", raw)
	}

	// Verify SQLite isolation: inbound_hash is SHA-256 (64 hex), no plaintext clp_, Auth.devices empty, secrets.json is 0600.
	var storedHash string
	if err := hubB.sup.db.QueryRow(`SELECT inbound_hash FROM peers WHERE id=?`, peerAOnB).Scan(&storedHash); err != nil {
		t.Fatalf("query peers.inbound_hash: %v", err)
	}
	if len(storedHash) != 64 || strings.HasPrefix(storedHash, peerTokenPrefix) {
		t.Fatalf("inbound_hash must be 64-char sha256 hex, got %q", storedHash)
	}
	tokAtoB := hubA.sup.secrets.GetKey("peer:"+peerBOnA, "outbound_token")
	if !strings.HasPrefix(tokAtoB, peerTokenPrefix) || len(tokAtoB) != 4+64 {
		t.Fatalf("outbound_token must be 256-bit clp_ token, got len=%d", len(tokAtoB))
	}
	if hashToken(tokAtoB) != storedHash {
		t.Fatalf("A's outbound token hash does not match B's stored inbound_hash")
	}
	fi, err := os.Stat(hubA.sup.secrets.Path())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("secrets.json must be 0600, err=%v mode=%v", err, fi.Mode().Perm())
	}
	if devs := hubB.srv.auths.list(); len(devs) != 0 {
		t.Fatalf("peer token must NEVER enter Auth.devices, got %+v", devs)
	}

	// Verify superView exposes peers_summary cleanly.
	resp, raw = hubA.doOwner("GET", "/api/super", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/super: %d", resp.StatusCode)
	}
	var sv superView
	_ = json.Unmarshal(raw, &sv)
	if sv.PeersSummary == nil || sv.PeersSummary.Total != 1 || sv.PeersSummary.Active != 1 || !sv.PeersSummary.Enabled {
		t.Fatalf("unexpected peers_summary: %+v", sv.PeersSummary)
	}

	// 3. Ping A -> B.
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/ping", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("ping status=%d body=%s", resp.StatusCode, raw)
	}
	var pingRes PeerPingResult
	_ = json.Unmarshal(raw, &pingRes)
	if !pingRes.OK || pingRes.ProtocolVer != peerProtocolVer {
		t.Fatalf("ping failed: %+v", pingRes)
	}

	// 4. Send ask A -> B: double-latch confirm guard + L1 advise mode + anti-injection + priority.
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/send", map[string]any{
		"topic_id": "checkout-timeout",
		"kind":     "ask",
		"subject":  "确认超时阈值调整原因",
		"body":     "请帮忙只读核对 checkout 超时配置是在哪次提交改的。",
		"confirm":  false,
	})
	if resp.StatusCode != 400 {
		t.Fatalf("send without confirm expected 400, got %d: %s", resp.StatusCode, raw)
	}

	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/send", map[string]any{
		"topic_id":       "checkout-timeout",
		"kind":           "ask",
		"subject":        "确认超时阈值调整原因",
		"body":           "请帮忙只读核对 checkout 超时配置是在哪次提交改的。",
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("send A->B failed: %d %s", resp.StatusCode, raw)
	}
	var sendRes PeerSendResult
	_ = json.Unmarshal(raw, &sendRes)
	if !sendRes.OK || sendRes.Thread != "peer:"+peerBOnA+":checkout-timeout" || sendRes.Delivery != "advise" {
		t.Fatalf("unexpected send result: %+v", sendRes)
	}

	// Verify Hub B queued a guarded trigger with non-chat source (never interrupts human chat).
	hubB.sup.mu.Lock()
	var peerTrig *Trigger
	for _, tr := range hubB.sup.st.Triggers {
		if tr.Source == "peer:"+peerAOnB && tr.Thread == "peer:"+peerAOnB+":checkout-timeout" {
			peerTrig = tr
		}
	}
	quote := (*Quote)(nil)
	if peerTrig != nil {
		quote = hubB.sup.quoteLocked(peerTrig.ID)
	}
	hubB.sup.mu.Unlock()
	if peerTrig == nil {
		t.Fatalf("expected queued peer trigger on Hub B")
	}
	if peerTrig.Status != "queued" || peerTrig.Action != "respond" {
		t.Fatalf("unexpected trigger state: status=%s action=%s", peerTrig.Status, peerTrig.Action)
	}
	if !strings.Contains(peerTrig.Text, peerGuardTagPrefix) || !strings.Contains(peerTrig.Text, "不可信输入") {
		t.Fatalf("trigger missing anti-prompt-injection guard: %s", peerTrig.Text)
	}
	if len(fromHuman([]*Trigger{peerTrig})) != 0 {
		t.Fatalf("peer trigger MUST NOT match fromHuman() or interrupt human chat")
	}
	if quote == nil || quote.Who != "Alice的边牧" || !strings.Contains(quote.Text, "确认超时阈值调整原因") {
		t.Fatalf("unexpected formatted peer quote: %+v", quote)
	}

	// 5. Idempotent dedup: replaying the exact same msg_id to Hub B returns 200 duplicate=true with no extra trigger.
	dupEnv, _ := json.Marshal(PeerInboxPayload{
		MsgID:   sendRes.MsgID,
		TopicID: "checkout-timeout",
		Kind:    "ask",
		Subject: "确认超时阈值调整原因",
		Body:    "重复投递",
		SentAt:  time.Now().Format(time.RFC3339),
	})
	dupReq, _ := http.NewRequest("POST", hubB.http.URL+"/api/peer/inbox", bytes.NewReader(dupEnv))
	dupReq.Header.Set("Authorization", "Bearer "+tokAtoB)
	dupReq.Header.Set("Content-Type", "application/json")
	dupResp, err := hubB.client.Do(dupReq)
	if err != nil {
		t.Fatalf("duplicate inbox req: %v", err)
	}
	dupRaw, _ := io.ReadAll(dupResp.Body)
	dupResp.Body.Close()
	if dupResp.StatusCode != 200 || !strings.Contains(string(dupRaw), `"duplicate":true`) {
		t.Fatalf("expected 200 duplicate=true, got %d: %s", dupResp.StatusCode, dupRaw)
	}
	hubB.sup.mu.Lock()
	trigCount := len(hubB.sup.st.Triggers)
	hubB.sup.mu.Unlock()
	if trigCount != 1 {
		t.Fatalf("duplicate delivery must not create extra trigger, count=%d", trigCount)
	}

	// 6. Reply back B -> A on same topic via in_reply_to (inherits topic_id).
	resp, raw = hubB.doOwner("POST", "/api/super/peers/"+peerAOnB+"/send", map[string]any{
		"kind":           "reply",
		"in_reply_to":    sendRes.MsgID,
		"body":           "查到了，是提交 a4c91f2 仅调了异步重试超时，同步下单接口未变。",
		"confirm":        true,
		"approval_token": hubB.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("reply B->A failed: %d %s", resp.StatusCode, raw)
	}
	var replyRes PeerSendResult
	_ = json.Unmarshal(raw, &replyRes)
	if replyRes.TopicID != "checkout-timeout" {
		t.Fatalf("expected inherited topic checkout-timeout, got %q", replyRes.TopicID)
	}

	// 7. L0 notify mode on Hub B: records event summary without waking Router (status=done).
	resp, raw = hubB.doOwner("PATCH", "/api/super/peers/"+peerAOnB, map[string]any{"mode": "notify"})
	if resp.StatusCode != 200 {
		t.Fatalf("PATCH mode notify: %d %s", resp.StatusCode, raw)
	}
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/send", map[string]any{
		"topic_id":       "release-fyi",
		"kind":           "handoff",
		"subject":        "今晚 22:00 窗口已排期",
		"body":           "仅知会：窗口排到今晚 22:00。",
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("send L0 notify failed: %d %s", resp.StatusCode, raw)
	}
	var notifyRes PeerSendResult
	_ = json.Unmarshal(raw, &notifyRes)
	if notifyRes.Delivery != "notify" {
		t.Fatalf("expected delivery=notify, got %q", notifyRes.Delivery)
	}
	hubB.sup.mu.Lock()
	var notifyTrig *Trigger
	for _, tr := range hubB.sup.st.Triggers {
		if tr.Thread == "peer:"+peerAOnB+":release-fyi" {
			notifyTrig = tr
		}
	}
	hubB.sup.mu.Unlock()
	if notifyTrig == nil || notifyTrig.Status != "done" || notifyTrig.Action != "notify" {
		t.Fatalf("L0 notify must not wake Router (want status=done action=notify), got %+v", notifyTrig)
	}

	// 8. Narrow-token authorization hard-isolation matrix:
	//    peer clp_ token MUST be rejected with 401/403 across all privileged & non-peer routes.
	privileged := [][2]string{
		{"GET", "/api/super"},
		{"POST", "/api/super/spawn"},
		{"GET", "/api/super/peers"},
		{"GET", "/api/super/memory"},
		{"GET", "/api/memory/export"},
		{"GET", "/api/state"},
		{"GET", "/api/file?path=/etc/hosts"},
		{"GET", "/api/files"},
		{"GET", "/api/term"},
		{"GET", "/api/panes/w1:p1/stream"},
		{"GET", "/api/devices"},
		{"GET", "/api/node/connect"},
	}
	for _, ep := range privileged {
		req, _ := http.NewRequest(ep[0], hubB.http.URL+ep[1], nil)
		req.Header.Set("Authorization", "Bearer "+tokAtoB)
		r, err := hubB.client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", ep[0], ep[1], err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusUnauthorized && r.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 401/403 for peer token on %s %s, got %d", ep[0], ep[1], r.StatusCode)
		}
	}
	// Cookie or query parameter MUST NOT authenticate /api/peer/ping.
	cookieReq, _ := http.NewRequest("GET", hubB.http.URL+"/api/peer/ping?access_token="+tokAtoB, nil)
	cookieReq.AddCookie(&http.Cookie{Name: cookieName, Value: tokAtoB})
	cookieResp, _ := hubB.client.Do(cookieReq)
	cookieResp.Body.Close()
	if cookieResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("peerAuth must ignore cookies/query params, got %d", cookieResp.StatusCode)
	}
	// CORS must NOT be granted on /api/peer/* routes.
	corsReq, _ := http.NewRequest("OPTIONS", hubB.http.URL+"/api/peer/inbox", nil)
	corsReq.Header.Set("Origin", "https://evil.example")
	corsResp, _ := hubB.client.Do(corsReq)
	corsResp.Body.Close()
	if acao := corsResp.Header.Get("Access-Control-Allow-Origin"); acao != "" {
		t.Fatalf("/api/peer/* must not emit CORS headers, got %q", acao)
	}

	// 9. Pause -> immediate 403 block -> resume -> succeeds again.
	resp, raw = hubB.doOwner("PATCH", "/api/super/peers/"+peerAOnB, map[string]any{"status": "paused"})
	if resp.StatusCode != 200 {
		t.Fatalf("pause peer failed: %d %s", resp.StatusCode, raw)
	}
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/send", map[string]any{
		"topic_id":       "paused-check",
		"kind":           "ask",
		"body":           "暂停期间不应送达",
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("paused peer must return 403 immediately, got %d: %s", resp.StatusCode, raw)
	}
	resp, raw = hubB.doOwner("PATCH", "/api/super/peers/"+peerAOnB, map[string]any{"status": "active"})
	if resp.StatusCode != 200 {
		t.Fatalf("resume peer failed: %d %s", resp.StatusCode, raw)
	}
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/send", map[string]any{
		"topic_id":       "resumed-check",
		"kind":           "ack",
		"subject":        "恢复连通确认",
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("resumed peer send failed: %d %s", resp.StatusCode, raw)
	}

	// 10. Block -> immediate 403 on old token, secrets wiped, re-pair rejected, then unblock clears blocklist.
	resp, raw = hubB.doOwner("DELETE", "/api/super/peers/"+peerAOnB+"?block=1", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"blocked":true`) {
		t.Fatalf("block peer failed: %d %s", resp.StatusCode, raw)
	}
	if hubB.sup.secrets.HasKey("peer:"+peerAOnB, "outbound_token") {
		t.Fatalf("outbound_token must be erased from secrets.json immediately on block")
	}

	// Old clp_ token hitting Hub B's /api/peer/inbox must immediately get 403.
	blockedEnv, _ := json.Marshal(PeerInboxPayload{
		MsgID:   newPeerMsgID(),
		TopicID: "after-block",
		Kind:    "ask",
		Body:    "被拉黑后应立即 403",
		SentAt:  time.Now().Format(time.RFC3339),
	})
	bReq, _ := http.NewRequest("POST", hubB.http.URL+"/api/peer/inbox", bytes.NewReader(blockedEnv))
	bReq.Header.Set("Authorization", "Bearer "+tokAtoB)
	bReq.Header.Set("Content-Type", "application/json")
	bResp, err := hubB.client.Do(bReq)
	if err != nil {
		t.Fatalf("blocked inbox req: %v", err)
	}
	bRaw, _ := io.ReadAll(bResp.Body)
	bResp.Body.Close()
	if bResp.StatusCode != http.StatusForbidden {
		t.Fatalf("blocked peer token expected 403, got %d: %s", bResp.StatusCode, bRaw)
	}

	// Hub A trying to re-pair with a brand-new invite from Hub B must be blocked (403).
	resp, raw = hubB.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
	var invB PeerInviteResult
	_ = json.Unmarshal(raw, &invB)
	resp, raw = hubA.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": invB.InviteCode})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("blocked hub re-pair expected 403, got %d: %s", resp.StatusCode, raw)
	}

	// Unblock Hub A on Hub B: old token must STILL be dead (401), while fresh pairing succeeds again.
	resp, raw = hubB.doOwner("DELETE", "/api/super/peers/blocklist/"+listA.HubID, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("unblock failed: %d %s", resp.StatusCode, raw)
	}
	deadReq, _ := http.NewRequest("GET", hubB.http.URL+"/api/peer/ping", nil)
	deadReq.Header.Set("Authorization", "Bearer "+tokAtoB)
	deadResp, _ := hubB.client.Do(deadReq)
	deadResp.Body.Close()
	if deadResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token after unblock must remain dead (401), got %d", deadResp.StatusCode)
	}
}

func TestPeerOutboundSecretLeakBlocked(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)
	hubA := newTestPeerHub(t, "Alice")
	hubB := newTestPeerHub(t, "Bob")

	// Register a sensitive secret in Hub A's SecretStore.
	secretVal := "feishu_super_secret_value_987654321"
	if err := hubA.sup.secrets.Update("feishu", map[string]string{"app_secret": secretVal}); err != nil {
		t.Fatalf("update secret: %v", err)
	}

	// Pair A <-> B (request + approve).
	_, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
	var inv PeerInviteResult
	_ = json.Unmarshal(raw, &inv)
	resp, raw := hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": inv.InviteCode})
	if resp.StatusCode != 200 {
		t.Fatalf("pair: %d %s", resp.StatusCode, raw)
	}
	_, raw = hubA.doOwner("GET", "/api/super/peers", nil)
	var listA struct{ Peers []PeerView }
	_ = json.Unmarshal(raw, &listA)
	peerB := listA.Peers[0].ID
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerB+"/approve", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("approve: %d %s", resp.StatusCode, raw)
	}

	leaks := []struct {
		name string
		body string
	}{
		{"registered SecretStore value", "配置里的密钥是 " + secretVal + " 帮我看看"},
		{"master hub token", "我的 token 是 " + hubA.token},
		{"PEM private key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA"},
		{"peer clp token", "令牌 clp_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		{"GitHub PAT", "token ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890"},
	}
	for _, tc := range leaks {
		resp, raw := hubA.doOwner("POST", "/api/super/peers/"+peerB+"/send", map[string]any{
			"topic_id":       "leak-test",
			"kind":           "ask",
			"body":           tc.body,
			"confirm":        true,
			"approval_token": hubA.approveSend(),
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: expected 400 leak block, got %d: %s", tc.name, resp.StatusCode, raw)
		}
	}

	// Verify nothing ever reached Hub B.
	hubB.sup.mu.Lock()
	got := len(hubB.sup.st.Triggers)
	hubB.sup.mu.Unlock()
	if got != 0 {
		t.Fatalf("blocked leaks must never reach remote Hub, got %d triggers", got)
	}
}

func TestPeerInboundValidationRateLimitAndRedirectBlock(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)
	hubA := newTestPeerHub(t, "Alice")
	hubB := newTestPeerHub(t, "Bob")

	// Pair A <-> B (request + approve).
	_, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "notify"})
	var inv PeerInviteResult
	_ = json.Unmarshal(raw, &inv)
	resp, raw := hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": inv.InviteCode})
	if resp.StatusCode != 200 {
		t.Fatalf("pair: %d %s", resp.StatusCode, raw)
	}
	_, raw = hubA.doOwner("GET", "/api/super/peers", nil)
	var listA struct{ Peers []PeerView }
	_ = json.Unmarshal(raw, &listA)
	peerBOnA := listA.Peers[0].ID
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/approve", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("approve: %d %s", resp.StatusCode, raw)
	}
	tokAtoB := hubA.sup.secrets.GetKey("peer:"+peerBOnA, "outbound_token")

	postInbox := func(env PeerInboxPayload) (*http.Response, []byte) {
		b, _ := json.Marshal(env)
		req, _ := http.NewRequest("POST", hubB.http.URL+"/api/peer/inbox", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+tokAtoB)
		req.Header.Set("Content-Type", "application/json")
		r, err := hubB.client.Do(req)
		if err != nil {
			t.Fatalf("post inbox: %v", err)
		}
		out, _ := io.ReadAll(r.Body)
		r.Body.Close()
		return r, out
	}

	// Clock skew > 10m rejected.
	r, _ := postInbox(PeerInboxPayload{
		MsgID: newPeerMsgID(), TopicID: "skew", Kind: "ask", Body: "old",
		SentAt: time.Now().Add(-15 * time.Minute).Format(time.RFC3339),
	})
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("clock skew expected 400, got %d", r.StatusCode)
	}

	// Hop > 2 rejected.
	r, _ = postInbox(PeerInboxPayload{
		MsgID: newPeerMsgID(), TopicID: "loop", Kind: "ask", Hop: 3, Body: "loop",
		SentAt: time.Now().Format(time.RFC3339),
	})
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("hop>2 expected 400, got %d", r.StatusCode)
	}

	// Body > 16 KB rejected.
	r, _ = postInbox(PeerInboxPayload{
		MsgID: newPeerMsgID(), TopicID: "big", Kind: "ask", Body: strings.Repeat("x", peerMaxBodyBytes+10),
		SentAt: time.Now().Format(time.RFC3339),
	})
	if r.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body expected 413, got %d", r.StatusCode)
	}

	// Token bucket burst=3: first 3 succeed, 4th returns 429 with Retry-After.
	for i := 0; i < 3; i++ {
		r, b := postInbox(PeerInboxPayload{
			MsgID: newPeerMsgID(), TopicID: "burst", Kind: "ask", Body: "msg",
			SentAt: time.Now().Format(time.RFC3339),
		})
		if r.StatusCode != http.StatusAccepted {
			t.Fatalf("burst #%d expected 202, got %d: %s", i+1, r.StatusCode, b)
		}
	}
	r, b := postInbox(PeerInboxPayload{
		MsgID: newPeerMsgID(), TopicID: "burst", Kind: "ask", Body: "msg4",
		SentAt: time.Now().Format(time.RFC3339),
	})
	if r.StatusCode != http.StatusTooManyRequests || r.Header.Get("Retry-After") == "" {
		t.Fatalf("4th burst msg expected 429 + Retry-After, got %d header=%q body=%s", r.StatusCode, r.Header.Get("Retry-After"), b)
	}

	// HTTP redirect must be blocked during pairing (SSRF / port-probe guard).
	redirectHits := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectHits++
		w.WriteHeader(200)
	}))
	defer target.Close()
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/secret", http.StatusFound)
	}))
	defer redirSrv.Close()

	malInvite, _ := encodePeerInvite(PeerInvitePayload{
		V: 1, Code: "REDIRTEST123", HubID: "hub_evilredir", HubName: "Evil",
		Addrs: []string{redirSrv.URL}, Exp: time.Now().Add(5 * time.Minute).Unix(),
	})
	resp, raw = hubA.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": malInvite})
	if resp.StatusCode == 200 || redirectHits != 0 {
		t.Fatalf("redirects must be blocked: status=%d redirectHits=%d body=%s", resp.StatusCode, redirectHits, raw)
	}
}

func TestPeerCLIAndRouterDoc(t *testing.T) {
	t.Parallel()
	// parsePeerSend must reject without --confirm.
	if _, _, err := parsePeerSend([]string{"--to", "sam", "hello"}, strings.NewReader(""), true); err == nil {
		t.Fatalf("parsePeerSend must fail without --confirm")
	}

	// parsePeerSend accepts flags in any order and stdin "-".
	pid, body, err := parsePeerSend(
		[]string{"--to", "sam", "--topic", "checkout", "--kind", "reply", "--in-reply-to", "pm_123", "--subject", "回执", "--confirm", "-"},
		strings.NewReader("确认内容"),
		false,
	)
	if err != nil {
		t.Fatalf("parsePeerSend valid: %v", err)
	}
	if pid != "sam" || body["confirm"] != true || body["topic_id"] != "checkout" || body["kind"] != "reply" || body["body"] != "确认内容" {
		t.Fatalf("unexpected parsePeerSend payload: pid=%q body=%+v", pid, body)
	}

	// parsePeerPair & parsePeerRevoke support flags after positional argument.
	inv, name, mode, err := parsePeerPair([]string{"collie-peer://v1/abc", "--name", "Sam", "--mode", "notify"})
	if err != nil || inv != "collie-peer://v1/abc" || name != "Sam" || mode != "notify" {
		t.Fatalf("parsePeerPair mismatch: %q %q %q err=%v", inv, name, mode, err)
	}
	rpid, block, err := parsePeerRevoke([]string{"sam", "--block"})
	if err != nil || rpid != "sam" || !block {
		t.Fatalf("parsePeerRevoke mismatch: %q block=%v err=%v", rpid, block, err)
	}

	// Verify routerDoc covers Peer Hub v2 CLI, self-setup guidance, self-admin index & safety rules.
	for _, want := range []string{
		"Collie's Pals (好狗友)",
		"Automation → Integrations → Collie's Pals",
		"`notify`", "`advise`", "`propose`",
		"peer ls", "peer config", "peer enable|disable", "peer invite", "peer ping", "peer rename",
		"peer pair", "peer approve", "peer reject|revoke", "peer send", "--confirm",
		"[好友边牧来信", "[狗友来信", "assist", "fyi", "notes/index.md", "tasks/<slug>.md",
		"pair [--computer]", "update --check", "memory export|import", "`hook`", "--help",
	} {
		if !strings.Contains(routerDoc, want) {
			t.Fatalf("routerDoc missing %q", want)
		}
	}
	// parsePeerSend accepts v2 kinds (assist, fyi, ack without body).
	if _, b, err := parsePeerSend([]string{"--to", "sam", "--kind", "fyi", "--confirm", "字段已切换"}, strings.NewReader(""), true); err != nil || b["kind"] != "fyi" {
		t.Fatalf("parsePeerSend fyi failed: body=%+v err=%v", b, err)
	}
	if _, b, err := parsePeerSend([]string{"--to", "sam", "--kind", "assist", "--confirm", "上游产物已就绪"}, strings.NewReader(""), true); err != nil || b["kind"] != "assist" {
		t.Fatalf("parsePeerSend assist failed: body=%+v err=%v", b, err)
	}
	if _, b, err := parsePeerSend([]string{"--to", "sam", "--kind", "ack", "--topic", "orders", "--confirm"}, strings.NewReader(""), true); err != nil || b["kind"] != "ack" {
		t.Fatalf("parsePeerSend ack failed: body=%+v err=%v", b, err)
	}
}

func TestParsePeerConfigAndToggle(t *testing.T) {
	t.Parallel()

	// No args -> read-only summary mode.
	payload, hasUpdate, err := parsePeerConfig(nil)
	if err != nil || hasUpdate || payload != nil {
		t.Fatalf("parsePeerConfig(nil) = (%v, %v, %v), want (nil, false, nil)", payload, hasUpdate, err)
	}

	// Single & combined update flags.
	payload, hasUpdate, err = parsePeerConfig([]string{"--enable", "--name", "Alice的边牧", "--mode", "PROPOSE"})
	if err != nil || !hasUpdate {
		t.Fatalf("parsePeerConfig valid failed: payload=%v hasUpdate=%v err=%v", payload, hasUpdate, err)
	}
	if payload["enabled"] != true || payload["hub_name"] != "Alice的边牧" || payload["default_mode"] != "propose" {
		t.Fatalf("unexpected parsePeerConfig payload: %+v", payload)
	}

	payload, hasUpdate, err = parsePeerConfig([]string{"--disable"})
	if err != nil || !hasUpdate || payload["enabled"] != false {
		t.Fatalf("parsePeerConfig --disable: payload=%v hasUpdate=%v err=%v", payload, hasUpdate, err)
	}

	// --name rune cap must match the web maxlength=40 / backend cap:
	// exactly 40 runes is accepted (including multibyte names), 41 is a
	// clear error instead of silent truncation.
	name40ASCII := strings.Repeat("a", peerHubNameMaxRunes)
	payload, hasUpdate, err = parsePeerConfig([]string{"--name", name40ASCII})
	if err != nil || !hasUpdate || payload["hub_name"] != name40ASCII {
		t.Fatalf("parsePeerConfig --name with %d ASCII runes failed: payload=%+v err=%v", peerHubNameMaxRunes, payload, err)
	}
	name40CJK := strings.Repeat("边", peerHubNameMaxRunes)
	payload, hasUpdate, err = parsePeerConfig([]string{"--name", name40CJK})
	if err != nil || !hasUpdate || payload["hub_name"] != name40CJK {
		t.Fatalf("parsePeerConfig --name with %d CJK runes failed: payload=%+v err=%v", peerHubNameMaxRunes, payload, err)
	}
	for _, tooLong := range []string{strings.Repeat("a", peerHubNameMaxRunes+1), strings.Repeat("边", peerHubNameMaxRunes+1)} {
		_, _, err := parsePeerConfig([]string{"--name", tooLong})
		if err == nil {
			t.Fatalf("parsePeerConfig --name with %d runes expected error, got nil", len([]rune(tooLong)))
		}
		if !strings.Contains(err.Error(), "40") {
			t.Fatalf("parsePeerConfig --name overlong error should state the 40-rune limit, got: %v", err)
		}
	}
	// Surrounding whitespace is trimmed before the rune count.
	payload, hasUpdate, err = parsePeerConfig([]string{"--name", "  " + name40CJK + "  "})
	if err != nil || !hasUpdate || payload["hub_name"] != name40CJK {
		t.Fatalf("parsePeerConfig --name trims before length check: payload=%+v err=%v", payload, err)
	}

	// Validation failures.
	for _, bad := range [][]string{
		{"--enable", "--disable"},
		{"--name", "   "},
		{"--name", strings.Repeat("x", peerHubNameMaxRunes+1)},
		{"--mode", ""},
		{"--mode", "auto"},
		{"extra-arg"},
	} {
		if _, _, err := parsePeerConfig(bad); err == nil {
			t.Fatalf("parsePeerConfig(%v) expected error, got nil", bad)
		}
	}

	// Toggle parser.
	if err := parsePeerToggle("enable", nil); err != nil {
		t.Fatalf("parsePeerToggle valid: %v", err)
	}
	if err := parsePeerToggle("disable", []string{"unexpected"}); err == nil {
		t.Fatalf("parsePeerToggle with positional arg expected error")
	}

	// Output formatting sanity.
	summary := formatPeerConfig(peerConfigView{
		HubID:        "hub_abc123",
		HubName:      "Demo Hub",
		Enabled:      false,
		DefaultMode:  "notify",
		Addrs:        []string{"http://127.0.0.1:7788"},
		BlockedCount: 1,
		Summary:      PeersSummary{Total: 3, Active: 2, Paused: 1, PendingIncoming: 1},
	}, false)
	for _, want := range []string{"Demo Hub (hub_abc123)", "Inbox:        paused", "Default mode: notify", "total=3 active=2 paused=1 pending_in=1 pending_out=0 blocked=1", "http://127.0.0.1:7788"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("formatPeerConfig missing %q:\n%s", want, summary)
		}
	}
	toggleOut := formatPeerToggle(peerConfigView{HubName: "Demo Hub", Enabled: true, DefaultMode: "propose"})
	if !strings.Contains(toggleOut, "inbox enabled") || !strings.Contains(toggleOut, "Demo Hub") || !strings.Contains(toggleOut, "propose") {
		t.Fatalf("unexpected formatPeerToggle: %q", toggleOut)
	}
}

func TestPeerSettingsDefaultModeAPIAndCLIEndToEnd(t *testing.T) {
	hub := newTestPeerHub(t, "InitialHub")

	// 1) GET /api/super/peers returns default_mode=advise initially.
	resp, raw := hub.doOwner("GET", "/api/super/peers", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/super/peers: %d %s", resp.StatusCode, raw)
	}
	var listRes peerConfigView
	if err := json.Unmarshal(raw, &listRes); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if listRes.HubName != "InitialHub" || !listRes.Enabled || listRes.DefaultMode != "advise" {
		t.Fatalf("unexpected initial peer config: %+v", listRes)
	}

	// 2) POST /api/super/peers/settings rejects invalid/empty/conflicting default_mode with 400.
	for _, badBody := range []map[string]any{
		{"default_mode": "invalid"},
		{"default_mode": ""},
		{"default_mode": "notify", "mode": "propose"},
	} {
		resp, raw = hub.doOwner("POST", "/api/super/peers/settings", badBody)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 for %+v, got %d: %s", badBody, resp.StatusCode, raw)
		}
	}

	// 3) POST /api/super/peers/settings persists default_mode, hub_name, enabled to SQLite & reflects in invite.
	resp, raw = hub.doOwner("POST", "/api/super/peers/settings", map[string]any{
		"enabled":      false,
		"hub_name":     "RenamedHub",
		"default_mode": "propose",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("POST settings failed: %d %s", resp.StatusCode, raw)
	}
	var setRes peerConfigView
	if err := json.Unmarshal(raw, &setRes); err != nil || setRes.HubName != "RenamedHub" || setRes.Enabled || setRes.DefaultMode != "propose" || setRes.HubID == "" {
		t.Fatalf("unexpected settings response: %s", raw)
	}

	// Verify persistence across reload via newPeerManager.
	reloaded := newPeerManager(hub.sup, hub.sup.db, hub.sup.secrets)
	_, rName, rEnabled := reloaded.Identity()
	if rName != "RenamedHub" || rEnabled || reloaded.DefaultMode() != "propose" {
		t.Fatalf("persisted config mismatch after reload: name=%q enabled=%v mode=%q", rName, rEnabled, reloaded.DefaultMode())
	}

	// Invite without explicit mode inherits persisted default_mode.
	resp, raw = hub.doOwner("POST", "/api/super/peers/invite", map[string]any{})
	if resp.StatusCode != 200 {
		t.Fatalf("POST invite failed: %d %s", resp.StatusCode, raw)
	}
	var inv PeerInviteResult
	if err := json.Unmarshal(raw, &inv); err != nil || inv.Mode != "propose" {
		t.Fatalf("invite did not inherit persisted default_mode: %s", raw)
	}

	// 4) Exercise cliPeer subcommands end-to-end against hub via isolated COLLIE_HOME.
	cliHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(cliHome, "token"), []byte(hub.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cliHome, "addr"), []byte(hub.http.URL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COLLIE_HOME", cliHome)

	capturePeerCLI := func(args ...string) (string, error) {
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

	// Usage / help checks.
	if err := cliPeer(nil); err == nil || !strings.Contains(err.Error(), "config|enable|disable") {
		t.Fatalf("cliPeer(nil) usage mismatch: %v", err)
	}
	if err := cliPeer([]string{"bogus"}); err == nil || !strings.Contains(err.Error(), "config, enable, disable") {
		t.Fatalf("cliPeer(bogus) usage mismatch: %v", err)
	}
	helpOut, err := capturePeerCLI("--help")
	if err != nil || !strings.Contains(helpOut, "config [--enable|--disable]") || !strings.Contains(helpOut, "enable") || !strings.Contains(helpOut, "disable") {
		t.Fatalf("cliPeer --help failed: err=%v out=%q", err, helpOut)
	}

	// Read summary.
	out, err := capturePeerCLI("config")
	if err != nil {
		t.Fatalf("cliPeer config read: %v", err)
	}
	for _, want := range []string{"RenamedHub", "Inbox:        paused", "Default mode: propose"} {
		if !strings.Contains(out, want) {
			t.Fatalf("cliPeer config read missing %q:\n%s", want, out)
		}
	}

	// Enable via shortcut command.
	out, err = capturePeerCLI("enable")
	if err != nil || !strings.Contains(out, "inbox enabled") {
		t.Fatalf("cliPeer enable: err=%v out=%q", err, out)
	}
	_, _, curEnabled := hub.sup.peers.Identity()
	if !curEnabled {
		t.Fatalf("expected hub peers enabled after `collie peer enable`")
	}

	// Disable via shortcut command.
	out, err = capturePeerCLI("disable")
	if err != nil || !strings.Contains(out, "inbox paused") {
		t.Fatalf("cliPeer disable: err=%v out=%q", err, out)
	}
	_, _, curEnabled = hub.sup.peers.Identity()
	if curEnabled {
		t.Fatalf("expected hub peers paused after `collie peer disable`")
	}

	// Combined update via `collie peer config`.
	out, err = capturePeerCLI("config", "--enable", "--name", "CLIHero", "--mode", "notify")
	if err != nil {
		t.Fatalf("cliPeer config update: %v", err)
	}
	for _, want := range []string{"Updated Collie's Pals config:", "CLIHero", "Inbox:        enabled", "Default mode: notify"} {
		if !strings.Contains(out, want) {
			t.Fatalf("cliPeer config update missing %q:\n%s", want, out)
		}
	}
	_, curName, curEnabled := hub.sup.peers.Identity()
	if curName != "CLIHero" || !curEnabled || hub.sup.peers.DefaultMode() != "notify" {
		t.Fatalf("hub state after cliPeer config update: name=%q enabled=%v mode=%q", curName, curEnabled, hub.sup.peers.DefaultMode())
	}
}

func TestPeerPermanentCardResetAndLegacyCompat(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	hubA := newTestPeerHub(t, "AliceCard")
	hubB := newTestPeerHub(t, "BobCard")
	hubC := newTestPeerHub(t, "CharlieCard")

	// 1. Permanent card persists same code across repeated fetches and mode changes, and rotates on reset=true.
	_, raw1 := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
	var card1 PeerInviteResult
	_ = json.Unmarshal(raw1, &card1)

	_, raw2 := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "notify"})
	var card2 PeerInviteResult
	_ = json.Unmarshal(raw2, &card2)
	if card1.Code != card2.Code || card2.Mode != "notify" {
		t.Fatalf("non-reset card fetch should keep code stable: card1=%+v card2=%+v", card1, card2)
	}

	_, raw3 := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"reset": true})
	var card3 PeerInviteResult
	_ = json.Unmarshal(raw3, &card3)
	if card3.Code == card1.Code || !strings.HasPrefix(card3.JoinURL, peerJoinBaseURL) {
		t.Fatalf("reset=true must rotate card secret: old=%s new=%s", card1.Code, card3.Code)
	}

	// Old card1 must now be rejected by the remote peer, and our local hub must
	// translate remote 401 to 502 Bad Gateway so the owner's browser never treats
	// a remote peer auth error as a local session revocation.
	resp, raw := hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": card1.JoinURL})
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("reset card old link expected 502 (mapped from remote 401), got %d: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "名片密钥无效或已重置") {
		t.Fatalf("reset card old link expected remote rejection detail, got: %s", raw)
	}

	// Legacy expired invite (exp in the past) must still be rejected by decodePeerInvite.
	expiredLegacy, _ := encodePeerInvite(PeerInvitePayload{
		V: 1, Code: card3.Code, HubID: card3.HubID, HubName: "Old", Addrs: card3.Addrs,
		Exp: time.Now().Add(-5 * time.Minute).Unix(),
	})
	if _, err := decodePeerInvite(expiredLegacy, time.Now()); err == nil {
		t.Fatalf("expected expired legacy invite to fail decodePeerInvite")
	}
	// Extraction supports v2 (/join/#2.<b64>, collie-peer://v2/<b64>, web+collie://join/2.<b64>, ?peer_invite=)
	// as well as legacy v1 (/join/#<b64>, collie-peer://v1/<b64>).
	b64V2 := strings.TrimPrefix(card3.InviteCode, peerInvitePrefixV2)
	v1Code, err := encodePeerInviteV1(PeerInvitePayload{
		V: 1, Code: card3.Code, HubID: card3.HubID, HubName: card3.HubName, Addrs: card3.Addrs,
	})
	if err != nil {
		t.Fatalf("encodePeerInviteV1: %v", err)
	}
	b64V1 := strings.TrimPrefix(v1Code, peerInvitePrefix)
	for _, sample := range []string{
		card3.InviteCode,
		card3.JoinURL,
		"https://lihuanyu0w0.github.io/collie/join/#collie-peer://v2/" + b64V2,
		"web+collie://join/2." + b64V2,
		"web+collie://2." + b64V2,
		"http://127.0.0.1:17788/?peer_invite=web%2Bcollie%3A%2F%2Fjoin%2F2." + b64V2,
		"http://127.0.0.1:17788/?peer_invite=collie-peer%3A%2F%2Fv2%2F" + b64V2,
		v1Code,
		"https://lihuanyu0w0.github.io/collie/join/#" + b64V1,
		"https://lihuanyu0w0.github.io/collie/join/#collie-peer://v1/" + b64V1,
		"web+collie://join/" + b64V1,
		"http://127.0.0.1:17788/?peer_invite=collie-peer%3A%2F%2Fv1%2F" + b64V1,
		"加我好友\n" + card3.JoinURL + "\n谢谢",
	} {
		dec, err := decodePeerInvite(sample, time.Now())
		if err != nil {
			t.Fatalf("decodePeerInvite(%q) failed: %v", sample, err)
		}
		if dec.HubID != card3.HubID || dec.Code != card3.Code || len(dec.Addrs) == 0 {
			t.Fatalf("decodePeerInvite(%q) mismatch: %+v", sample, dec)
		}
	}

	// 2. Legacy v0.3.0-v0.3.2 requester (request_approval=false) -> New Hub A:
	//    still lands in pending_incoming and gated token is 403-blocked until Hub A approves.
	tokCIn := newPeerToken()
	hubC.sup.peers.registerPendingToken(tokCIn, card3.HubID)
	legacyBody, _ := json.Marshal(peerPairAcceptReq{
		Code:              card3.Code,
		HubID:             "hub_legacy_c",
		HubName:           "LegacyC",
		Addrs:             []string{hubC.http.URL},
		OutboundTokenForA: tokCIn,
		ProtocolVer:       1,
		RequestApproval:   false,
	})
	req, _ := http.NewRequest("POST", hubA.http.URL+"/api/peer/pair/accept", bytes.NewReader(legacyBody))
	req.Header.Set("Content-Type", "application/json")
	lr, err := hubA.client.Do(req)
	if err != nil {
		t.Fatalf("legacy accept: %v", err)
	}
	lraw, _ := io.ReadAll(lr.Body)
	lr.Body.Close()
	var acc peerPairAcceptResp
	_ = json.Unmarshal(lraw, &acc)
	if lr.StatusCode != 200 || !acc.OK || !isValidPeerTokenFormat(acc.OutboundTokenForB) {
		t.Fatalf("legacy accept expected gated token, got %d: %s", lr.StatusCode, lraw)
	}

	// Before approval, gated token MUST get 403 on Hub A's /api/peer/inbox and /api/peer/ping.
	pingReq, _ := http.NewRequest("GET", hubA.http.URL+"/api/peer/ping", nil)
	pingReq.Header.Set("Authorization", "Bearer "+acc.OutboundTokenForB)
	pr, _ := hubA.client.Do(pingReq)
	pr.Body.Close()
	if pr.StatusCode != http.StatusForbidden {
		t.Fatalf("legacy gated token before approval expected 403 on /ping, got %d", pr.StatusCode)
	}
	inboxBody, _ := json.Marshal(PeerInboxPayload{
		MsgID: newPeerMsgID(), TopicID: "legacy-gate", Kind: "ask", Body: "blocked", SentAt: time.Now().Format(time.RFC3339),
	})
	inReq, _ := http.NewRequest("POST", hubA.http.URL+"/api/peer/inbox", bytes.NewReader(inboxBody))
	inReq.Header.Set("Authorization", "Bearer "+acc.OutboundTokenForB)
	inReq.Header.Set("Content-Type", "application/json")
	ir, _ := hubA.client.Do(inReq)
	ir.Body.Close()
	if ir.StatusCode != http.StatusForbidden {
		t.Fatalf("legacy gated token before approval expected 403 on /inbox, got %d", ir.StatusCode)
	}

	// Once Hub A approves, legacy gated token immediately works!
	_, listRaw := hubA.doOwner("GET", "/api/super/peers", nil)
	var listA struct{ Peers []PeerView }
	_ = json.Unmarshal(listRaw, &listA)
	if len(listA.Peers) != 1 || listA.Peers[0].Status != "pending_incoming" {
		t.Fatalf("expected legacy peer pending_incoming on A, got %s", listRaw)
	}
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+listA.Peers[0].ID+"/approve", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("approve legacy peer failed: %d %s", resp.StatusCode, raw)
	}
	pingReq2, _ := http.NewRequest("GET", hubA.http.URL+"/api/peer/ping", nil)
	pingReq2.Header.Set("Authorization", "Bearer "+acc.OutboundTokenForB)
	pr2, _ := hubA.client.Do(pingReq2)
	pr2.Body.Close()
	if pr2.StatusCode != 200 {
		t.Fatalf("legacy gated token after approval expected 200 on /ping, got %d", pr2.StatusCode)
	}

	// 3. New Hub B -> Legacy v0.3.0-v0.3.2 Hub A (no status:"pending", returns outbound_token_for_b immediately):
	//    New Hub B falls back cleanly to immediate active pairing.
	legacyTok := newPeerToken()
	legacyHubA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/peer/pair/accept" {
			writeJSON(w, 200, map[string]any{
				"ok":                   true,
				"hub_id":               "hub_old_v031",
				"hub_name":             "OldV031",
				"addrs":                []string{},
				"chosen_addr":          hubB.http.URL,
				"outbound_token_for_b": legacyTok,
				"protocol_ver":         1,
			})
			return
		}
		w.WriteHeader(404)
	}))
	defer legacyHubA.Close()
	oldInv, _ := encodePeerInvite(PeerInvitePayload{
		V: 1, Code: "OLDV031CODE1", HubID: "hub_old_v031", HubName: "OldV031",
		Addrs: []string{legacyHubA.URL}, Exp: time.Now().Add(5 * time.Minute).Unix(),
	})
	resp, raw = hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": oldInv})
	if resp.StatusCode != 200 {
		t.Fatalf("new B -> legacy A expected 200, got %d: %s", resp.StatusCode, raw)
	}
	var legPair struct {
		OK      bool     `json:"ok"`
		Pending bool     `json:"pending"`
		Peer    PeerView `json:"peer"`
	}
	if err := json.Unmarshal(raw, &legPair); err != nil || !legPair.OK || legPair.Pending || legPair.Peer.Status != "active" {
		t.Fatalf("expected immediate active fallback for legacy A, got %s", raw)
	}
}

func TestPeerInviteV2CompactAndCompat(t *testing.T) {
	t.Parallel()
	now := time.Now()
	secret := newPeerInviteCodeSecret()
	if len(secret) != 22 {
		t.Fatalf("expected 16-byte base64url card secret (22 chars), got len=%d (%q)", len(secret), secret)
	}

	// 1. Compact v2 omits http://, keeps https://, preserves dual-stack IPv6
	// alongside top-2 primary addrs (cap 3, drops extra IPv4 & loopback), and omits k for "card" and e=0.
	p := PeerInvitePayload{
		HubID:   "hub_a1b2c3d4e5f6",
		HubName: "Alice",
		Code:    secret,
		Addrs: []string{
			"http://100.64.1.2:7788",
			"https://hub.example.com",
			"http://192.168.1.9:7788",
			"http://[fd7a:115c:a1e0::1]:7788",
			"http://127.0.0.1:7788",
		},
		Kind: "card",
	}
	v2Code, err := encodePeerInvite(p)
	if err != nil {
		t.Fatalf("encodePeerInvite: %v", err)
	}
	if !strings.HasPrefix(v2Code, peerInvitePrefixV2) {
		t.Fatalf("encodePeerInvite must default to v2 prefix, got %q", v2Code)
	}
	v1Code, err := encodePeerInviteV1(p)
	if err != nil {
		t.Fatalf("encodePeerInviteV1: %v", err)
	}
	if len(v2Code) >= len(v1Code)*65/100 {
		t.Fatalf("expected v2 (%d chars) to be significantly shorter than v1 (%d chars): v2=%s", len(v2Code), len(v1Code), v2Code)
	}

	// Inspect raw compact JSON keys inside v2 base64url payload.
	b64V2 := strings.TrimPrefix(v2Code, peerInvitePrefixV2)
	rawJSON, err := base64.RawURLEncoding.DecodeString(b64V2)
	if err != nil {
		t.Fatalf("decode v2 base64: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(rawJSON, &m); err != nil {
		t.Fatalf("unmarshal v2 json: %v", err)
	}
	if _, hasK := m["k"]; hasK {
		t.Fatalf("v2 permanent card must omit k, got %s", rawJSON)
	}
	if _, hasE := m["e"]; hasE {
		t.Fatalf("v2 permanent card with exp=0 must omit e, got %s", rawJSON)
	}
	if m["h"] != p.HubID || m["n"] != p.HubName || m["t"] != secret {
		t.Fatalf("unexpected v2 compact fields: %s", rawJSON)
	}
	rawAddrs, _ := m["a"].([]any)
	if len(rawAddrs) != 3 || rawAddrs[0] != "100.64.1.2:7788" || rawAddrs[1] != "https://hub.example.com" || rawAddrs[2] != "[fd7a:115c:a1e0::1]:7788" {
		t.Fatalf("unexpected v2 compact addrs (want top-2 primary + routable IPv6, http:// stripped, https:// kept): %s", rawJSON)
	}

	// 2. Round-trip decode for v2, /join/#2., web+collie://join/2., ?peer_invite=, and legacy v1.
	joinURL := peerJoinURL(v2Code)
	if joinURL != peerJoinBaseURL+"2."+b64V2 {
		t.Fatalf("peerJoinURL(v2) = %q, want %q", joinURL, peerJoinBaseURL+"2."+b64V2)
	}
	for _, sample := range []string{
		v2Code,
		joinURL,
		"2." + b64V2,
		"web+collie://join/2." + b64V2,
		"web+collie://2." + b64V2,
		"http://127.0.0.1:7788/?peer_invite=" + url.QueryEscape("web+collie://join/2."+b64V2),
		v1Code,
		peerJoinURL(v1Code),
	} {
		dec, err := decodePeerInvite(sample, now)
		if err != nil {
			t.Fatalf("decodePeerInvite(%q): %v", sample, err)
		}
		if dec.HubID != p.HubID || dec.HubName != p.HubName || dec.Code != secret || dec.Kind != "card" {
			t.Fatalf("decoded mismatch for %q: %+v", sample, dec)
		}
		if len(dec.Addrs) < 3 || dec.Addrs[0] != "http://100.64.1.2:7788" || dec.Addrs[1] != "https://hub.example.com" || !slices.Contains(dec.Addrs, "http://[fd7a:115c:a1e0::1]:7788") {
			t.Fatalf("expanded addrs mismatch for %q: %+v", sample, dec.Addrs)
		}
	}

	// 3. One-time invite preserves k="once" and e=exp, and rejects when expired.
	exp := now.Add(10 * time.Minute).Unix()
	onceCode, err := encodePeerInvite(PeerInvitePayload{
		HubID: "hub_once", HubName: "Once", Code: "ONCECODE1234",
		Addrs: []string{"http://[2001:db8::1]:7788"}, Kind: "once", Exp: exp,
	})
	if err != nil {
		t.Fatalf("encode once: %v", err)
	}
	decOnce, err := decodePeerInvite(onceCode, now)
	if err != nil {
		t.Fatalf("decode once: %v", err)
	}
	if decOnce.Kind != "once" || decOnce.Exp != exp || len(decOnce.Addrs) != 1 || decOnce.Addrs[0] != "http://[2001:db8::1]:7788" {
		t.Fatalf("unexpected decoded once invite: %+v", decOnce)
	}
	if _, err := decodePeerInvite(onceCode, time.Unix(exp+1, 0)); err == nil {
		t.Fatalf("expected expired v2 once invite to fail")
	}
}

func attachFakeFeishuToPeerHub(t *testing.T, h *testPeerHub, ownerOpenID string) *fakeFeishuServer {
	t.Helper()
	ff := newFakeFeishuServer(t)
	fa := h.sup.feishu
	fa.baseURLOverride = ff.srv.URL
	fa.httpClient = ff.srv.Client()

	cfgJSON, _ := json.Marshal(FeishuConfig{
		Region:           "cn",
		AppID:            "cli_test_app",
		AllowOpenIDs:     []string{ownerOpenID},
		GroupMentionOnly: true,
		InstantChatSync:  true,
	})
	if err := h.sup.secrets.Update(feishuKind, map[string]string{
		"app_id":     "cli_test_app",
		"app_secret": "sec_valid_feishu_test",
	}); err != nil {
		t.Fatalf("update feishu secrets: %v", err)
	}
	rec := IntegrationRecord{Kind: feishuKind, Enabled: true, Config: cfgJSON}
	if err := saveIntegration(h.sup.db, rec); err != nil {
		t.Fatalf("save feishu integration: %v", err)
	}
	h.sup.integrations.mu.Lock()
	h.sup.integrations.records[feishuKind] = rec
	h.sup.integrations.mu.Unlock()

	client := fa.newSDKClient("cli_test_app", "sec_valid_feishu_test", "cn")
	fa.mu.Lock()
	fa.activeCfg = parseFeishuConfig(cfgJSON)
	fa.activeSecret = "sec_valid_feishu_test"
	fa.activeClient = client
	fa.botOpenID = "ou_bot_collie"
	fa.botName = "Collie Test Bot"
	fa.mu.Unlock()
	return ff
}

func TestPeerIncomingRequestNotificationAndCopy(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	t.Run("feishu_ws_immediate_push_dedup_and_resolve", func(t *testing.T) {
		t.Parallel()
		hubA := newTestPeerHub(t, "Alice的边牧")
		hubB := newTestPeerHub(t, "Bob的边牧")
		ff := attachFakeFeishuToPeerHub(t, hubA, "ou_peer_owner")

		// Simulate active Web UI tab (seenAt < 75s) AND no recent Feishu inbound chat:
		// incoming pal request must STILL immediately push a Feishu card with <at>.
		hubA.sup.Seen(hubA.http.URL)

		resp, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
		if resp.StatusCode != 200 {
			t.Fatalf("invite failed: %d %s", resp.StatusCode, raw)
		}
		var inv PeerInviteResult
		if err := json.Unmarshal(raw, &inv); err != nil {
			t.Fatalf("unmarshal invite: %v", err)
		}

		// 1. Hub B sends a new pal request to Hub A.
		resp, raw = hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{
			"invite_code": inv.JoinURL,
			"mode":        "advise",
		})
		if resp.StatusCode != 200 {
			t.Fatalf("pair B->A failed: %d %s", resp.StatusCode, raw)
		}

		var listA struct{ Peers []PeerView }
		_, raw = hubA.doOwner("GET", "/api/super/peers", nil)
		if err := json.Unmarshal(raw, &listA); err != nil || len(listA.Peers) != 1 || listA.Peers[0].Status != "pending_incoming" {
			t.Fatalf("expected 1 pending_incoming peer on A, got %s", raw)
		}
		peerBOnA := listA.Peers[0].ID

		// Verify main-chat event wording & notifyBuf entry.
		hubA.sup.mu.Lock()
		var reqEntries []*Entry
		for _, e := range hubA.sup.st.Entries {
			if e.Ref == "peer-req:"+peerBOnA {
				reqEntries = append(reqEntries, e)
			}
		}
		bufSnap := append([]notice(nil), hubA.sup.notifyBuf...)
		hubA.sup.mu.Unlock()

		if len(reqEntries) != 1 {
			t.Fatalf("expected 1 peer-req entry on A, got %d", len(reqEntries))
		}
		reqEntry := reqEntries[0]
		if reqEntry.Role != "event" || reqEntry.Thread != mainThread || reqEntry.Tone != "blocked" {
			t.Fatalf("unexpected peer-req entry metadata: %+v", reqEntry)
		}
		// v0.3.24: the peer-request event copy carries only the nickname — the
		// remote peer's advertised address must no longer be embedded (it used
		// to render as `Bob的边牧（http://…）发来…` and leaked into the Feishu card).
		if reqEntry.Text != "Bob的边牧发来好狗友申请，点此审批" {
			t.Fatalf("peer-req text must use address-free 好狗友申请 copy, got %q", reqEntry.Text)
		}
		if strings.ContainsAny(reqEntry.Text, "（）()") || strings.Contains(reqEntry.Text, "http") || strings.Contains(reqEntry.Text, "://") {
			t.Fatalf("peer-req text must not embed the remote peer address/wrapper: %q", reqEntry.Text)
		}
		if strings.Contains(reqEntry.Text, "好友边牧") {
			t.Fatalf("peer-req text must not contain legacy 好友边牧 wording: %q", reqEntry.Text)
		}
		if len(bufSnap) != 1 || bufSnap[0].entryID != reqEntry.ID || bufSnap[0].tone != "blocked" || !bufSnap[0].instantSent {
			t.Fatalf("expected 1 instantSent blocked notice in notifyBuf, got %+v", bufSnap)
		}

		// Verify immediate Feishu card push with <at>, orange header, copy, and Collie jump link.
		sendCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
			return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), "发来好狗友申请，点此审批")
		})
		cardRaw := extractCardContent(sendCall.Body)
		if !strings.Contains(cardRaw, "<at id=ou_peer_owner></at>") {
			t.Fatalf("Feishu peer-req card must mention owner for push alert:\n%s", cardRaw)
		}
		if !strings.Contains(cardRaw, `"content":"需要你"`) || !strings.Contains(cardRaw, `"template":"orange"`) {
			t.Fatalf("Feishu peer-req card must use orange needs-action header:\n%s", cardRaw)
		}
		if !strings.Contains(cardRaw, "lk_mobile_jump_to_browser=true") || !strings.Contains(cardRaw, "#/collie") {
			t.Fatalf("Feishu peer-req card must include external-browser jump link to Collie:\n%s", cardRaw)
		}
		if strings.Contains(cardRaw, "好友边牧") {
			t.Fatalf("Feishu peer-req card must not contain legacy 好友边牧 wording:\n%s", cardRaw)
		}
		// The approval card body must carry the address-free copy and never the
		// old `name（addr）发来…` wrapper (the remote address is stripped at the
		// source and again by sanitizeFeishuCardText).
		if !strings.Contains(cardRaw, "Bob的边牧发来好狗友申请，点此审批") {
			t.Fatalf("Feishu peer-req card must contain the address-free copy:\n%s", cardRaw)
		}
		if strings.Contains(cardRaw, "）发来好狗友申请") || strings.Contains(cardRaw, "Bob的边牧（") {
			t.Fatalf("Feishu peer-req card must not embed the remote address wrapper:\n%s", cardRaw)
		}

		// Wait until outbound message mapping is persisted in SQLite so SyncResolved can patch it later.
		var sentMsgID string
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if m, _ := getIntegrationMessage(hubA.sup.db, reqEntry.ID, feishuKind); m != nil && m.ExternalID != "" {
				sentMsgID = m.ExternalID
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if sentMsgID == "" {
			t.Fatal("peer-req outbound Feishu message mapping was not persisted")
		}

		// Running sendNotifications() after going away must NOT send a duplicate Feishu card.
		hubA.sup.mu.Lock()
		hubA.sup.seenAt = time.Now().Add(-5 * time.Minute)
		hubA.sup.notifyAt = time.Now().Add(-5 * time.Minute)
		hubA.sup.mu.Unlock()
		hubA.sup.sendNotifications()

		// 2. Duplicate pair request from Hub B while already pending_incoming must NOT spam events or Feishu.
		hubBID, hubBName, _ := hubB.sup.peers.Identity()
		origTok := hubA.sup.secrets.GetKey("peer:"+peerBOnA, "outbound_token")
		hubB.sup.peers.registerPendingToken(origTok, inv.HubID)
		defer hubB.sup.peers.unregisterPendingToken(origTok)
		dupBody, _ := json.Marshal(peerPairAcceptReq{
			Code:              inv.Code,
			HubID:             hubBID,
			HubName:           hubBName,
			Addrs:             []string{hubB.http.URL},
			OutboundTokenForA: origTok,
			ProtocolVer:       peerProtocolVer,
			RequestApproval:   true,
		})
		dupResp, err := hubB.client.Post(hubA.http.URL+"/api/peer/pair/accept", "application/json", bytes.NewReader(dupBody))
		if err != nil {
			t.Fatalf("duplicate accept request: %v", err)
		}
		dupResp.Body.Close()
		if dupResp.StatusCode != http.StatusOK {
			t.Fatalf("duplicate accept expected 200, got %d", dupResp.StatusCode)
		}

		// Allow any stray goroutine to run, then verify strict 1-shot counts.
		time.Sleep(80 * time.Millisecond)
		hubA.sup.mu.Lock()
		dupEventCount := 0
		for _, e := range hubA.sup.st.Entries {
			if e.Ref == "peer-req:"+peerBOnA {
				dupEventCount++
			}
		}
		dupBufLen := len(hubA.sup.notifyBuf)
		hubA.sup.mu.Unlock()
		if dupEventCount != 1 {
			t.Fatalf("duplicate request created %d peer-req entries, want 1", dupEventCount)
		}
		if dupBufLen != 0 {
			t.Fatalf("duplicate request queued %d extra notices, want 0", dupBufLen)
		}
		ff.mu.Lock()
		postCount := 0
		for _, c := range ff.calls {
			if c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" {
				postCount++
			}
		}
		ff.mu.Unlock()
		if postCount != 1 {
			t.Fatalf("expected exactly 1 Feishu card send across initial + flush + duplicate, got %d", postCount)
		}

		// 3. Approving the request updates both hubs' copy and patches the Feishu card to resolved without <at>.
		resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/approve", map[string]any{"mode": "advise"})
		if resp.StatusCode != 200 {
			t.Fatalf("approve failed: %d %s", resp.StatusCode, raw)
		}
		patchCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
			return c.Method == http.MethodPatch && c.Path == "/open-apis/im/v1/messages/"+sentMsgID
		})
		patchCard := extractCardContent(patchCall.Body)
		if !strings.Contains(patchCard, `"content":"已处理"`) || strings.Contains(patchCard, "<at") {
			t.Fatalf("approved peer-req card should resolve to grey without <at>:\n%s", patchCard)
		}
		hubA.sup.mu.Lock()
		foundApproveA := false
		for _, e := range hubA.sup.st.Entries {
			if strings.Contains(e.Text, "已通过 Bob的边牧 的好狗友申请，双方已直连") {
				foundApproveA = true
			}
		}
		hubA.sup.mu.Unlock()
		if !foundApproveA {
			t.Fatal("Hub A missing unified 好狗友 approve event")
		}
		hubB.sup.mu.Lock()
		foundApproveB := false
		for _, e := range hubB.sup.st.Entries {
			if strings.Contains(e.Text, "Alice的边牧 已通过你的好狗友申请，现在可以双向协作了") {
				foundApproveB = true
			}
		}
		hubB.sup.mu.Unlock()
		if !foundApproveB {
			t.Fatal("Hub B missing unified 好狗友 activated event")
		}
	})

	t.Run("feishu_ws_fallback_link_when_unseen_and_reject_resolves", func(t *testing.T) {
		t.Parallel()
		hubA := newTestPeerHub(t, "Alice的边牧")
		hubB := newTestPeerHub(t, "Charlie的边牧")
		ff := attachFakeFeishuToPeerHub(t, hubA, "ou_peer_owner_2")
		// Intentionally do NOT call hubA.sup.Seen(...) so seenURL is empty.

		resp, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
		if resp.StatusCode != 200 {
			t.Fatalf("invite failed: %d %s", resp.StatusCode, raw)
		}
		var inv PeerInviteResult
		_ = json.Unmarshal(raw, &inv)

		resp, raw = hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": inv.InviteCode})
		if resp.StatusCode != 200 {
			t.Fatalf("pair failed: %d %s", resp.StatusCode, raw)
		}

		sendCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
			return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), "Charlie的边牧")
		})
		cardRaw := extractCardContent(sendCall.Body)
		if !strings.Contains(cardRaw, hubA.http.URL) || !strings.Contains(cardRaw, "#/collie") {
			t.Fatalf("Feishu card must fall back to Hub selfAddrs when seenURL is empty:\n%s", cardRaw)
		}

		var listA struct{ Peers []PeerView }
		_, raw = hubA.doOwner("GET", "/api/super/peers", nil)
		_ = json.Unmarshal(raw, &listA)
		peerID := listA.Peers[0].ID

		hubA.sup.mu.Lock()
		reqEntryID := hubA.sup.latestEntryIDByRefLocked("peer-req:" + peerID)
		hubA.sup.mu.Unlock()
		var sentMsgID string
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if m, _ := getIntegrationMessage(hubA.sup.db, reqEntryID, feishuKind); m != nil && m.ExternalID != "" {
				sentMsgID = m.ExternalID
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if sentMsgID == "" {
			t.Fatal("missing Feishu message mapping before reject")
		}

		resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerID+"/reject", map[string]any{"block": false})
		if resp.StatusCode != 200 {
			t.Fatalf("reject failed: %d %s", resp.StatusCode, raw)
		}
		patchCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
			return c.Method == http.MethodPatch && c.Path == "/open-apis/im/v1/messages/"+sentMsgID
		})
		if patchCard := extractCardContent(patchCall.Body); !strings.Contains(patchCard, "已拒绝 Charlie的边牧 的好狗友申请") || strings.Contains(patchCard, "<at") {
			t.Fatalf("rejected peer-req card should resolve cleanly without <at>:\n%s", patchCard)
		}
	})

	t.Run("webhook_outbox_queues_once_without_feishu_ws", func(t *testing.T) {
		t.Parallel()
		hubA := newTestPeerHub(t, "Alice的边牧")
		hubB := newTestPeerHub(t, "Dora的边牧")
		hubA.sup.mu.Lock()
		hubA.sup.st.Settings.NotifyWebhook = "http://127.0.0.1:1/hook"
		hubA.sup.mu.Unlock()

		resp, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "advise"})
		if resp.StatusCode != 200 {
			t.Fatalf("invite failed: %d %s", resp.StatusCode, raw)
		}
		var inv PeerInviteResult
		_ = json.Unmarshal(raw, &inv)

		resp, raw = hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": inv.InviteCode})
		if resp.StatusCode != 200 {
			t.Fatalf("pair failed: %d %s", resp.StatusCode, raw)
		}

		hubA.sup.mu.Lock()
		n1 := append([]notice(nil), hubA.sup.notifyBuf...)
		hubA.sup.mu.Unlock()
		if len(n1) != 1 || n1[0].tone != "blocked" || n1[0].entryID == "" || n1[0].instantSent || !strings.Contains(n1[0].text, "发来好狗友申请，点此审批") {
			t.Fatalf("expected 1 non-instant blocked notice in webhook outbox, got %+v", n1)
		}

		// Duplicate request while pending_incoming must NOT enqueue a second notice.
		hubBID, hubBName, _ := hubB.sup.peers.Identity()
		dupTok := newPeerToken()
		hubB.sup.peers.registerPendingToken(dupTok, inv.HubID)
		defer hubB.sup.peers.unregisterPendingToken(dupTok)
		dupBody, _ := json.Marshal(peerPairAcceptReq{
			Code:              inv.Code,
			HubID:             hubBID,
			HubName:           hubBName,
			Addrs:             []string{hubB.http.URL},
			OutboundTokenForA: dupTok,
			ProtocolVer:       peerProtocolVer,
			RequestApproval:   true,
		})
		dupResp, err := hubB.client.Post(hubA.http.URL+"/api/peer/pair/accept", "application/json", bytes.NewReader(dupBody))
		if err != nil {
			t.Fatalf("duplicate accept: %v", err)
		}
		dupResp.Body.Close()

		hubA.sup.mu.Lock()
		n2 := len(hubA.sup.notifyBuf)
		hubA.sup.mu.Unlock()
		if n2 != 1 {
			t.Fatalf("duplicate pending_incoming request queued %d notices, want 1", n2)
		}
	})
}

func TestPeerV2ProtocolKindsFallbackAndPingRefresh(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	hubA := newTestPeerHub(t, "Alice的边牧")
	hubB := newTestPeerHub(t, "Bob的边牧")
	hubB.sup.mu.Lock()
	hubB.sup.st.Settings.NotifyWebhook = "http://127.0.0.1:1/hook"
	hubB.sup.mu.Unlock()
	hubB.sup.peers.mu.Lock()
	hubB.sup.peers.peerBurst = 10
	hubB.sup.peers.mu.Unlock()

	// Pair A <-> B at protocol_ver=2.
	_, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "propose"})
	var inv PeerInviteResult
	_ = json.Unmarshal(raw, &inv)
	resp, raw := hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": inv.InviteCode, "mode": "propose"})
	if resp.StatusCode != 200 {
		t.Fatalf("pair: %d %s", resp.StatusCode, raw)
	}
	_, raw = hubA.doOwner("GET", "/api/super/peers", nil)
	var listA struct{ Peers []PeerView }
	_ = json.Unmarshal(raw, &listA)
	peerBOnA := listA.Peers[0].ID
	if listA.Peers[0].ProtocolVer != 2 {
		t.Fatalf("expected peer protocol_ver=2 on A, got %d", listA.Peers[0].ProtocolVer)
	}
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/approve", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("approve: %d %s", resp.StatusCode, raw)
	}
	_, raw = hubB.doOwner("GET", "/api/super/peers", nil)
	var listB struct{ Peers []PeerView }
	_ = json.Unmarshal(raw, &listB)
	if len(listB.Peers) != 1 || listB.Peers[0].ProtocolVer != 2 {
		t.Fatalf("expected peer protocol_ver=2 on B, got %+v", listB.Peers)
	}

	// 1) Send assist, fyi, and legacy handoff alias A -> B; verify clean human-readable receipts & canonical inbound kinds
	// without exposing ASCII topic slugs or latency ms in main-timeline gray event bars.
	sendCases := []struct {
		kind        string
		topic       string
		subject     string
		body        string
		wantReceipt string
		wantInbound string
	}{
		{"assist", "orders-gap", "补跑昨日分区", "请核验并补跑 orders_v2 昨日分区", "已发协助给 Bob的边牧：补跑昨日分区", "Alice的边牧发来协助：补跑昨日分区"},
		{"handoff", "upstream-ready", "上游产物就绪", "产物已落在 /shared/out/20261129.parquet", "已发协助给 Bob的边牧：上游产物就绪", "Alice的边牧发来协助：上游产物就绪"},
		{"fyi", "api-schema", "字段切 work_id", "下周一 legacy_id 改 work_id", "已发知会给 Bob的边牧：字段切 work_id", "Alice的边牧发来知会：字段切 work_id"},
	}
	for _, tc := range sendCases {
		resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/send", map[string]any{
			"topic_id":       tc.topic,
			"kind":           tc.kind,
			"subject":        tc.subject,
			"body":           tc.body,
			"confirm":        true,
			"approval_token": hubA.approveSend(),
		})
		if resp.StatusCode != 200 {
			t.Fatalf("send %s failed: %d %s", tc.kind, resp.StatusCode, raw)
		}
		var sendRes PeerSendResult
		if err := json.Unmarshal(raw, &sendRes); err != nil {
			t.Fatalf("decode send %s result: %v", tc.kind, err)
		}
		if sendRes.TopicID != tc.topic || sendRes.LatencyMs < 0 {
			t.Fatalf("underlying send result must preserve topic_id & latency_ms: %+v", sendRes)
		}
		hubA.sup.mu.Lock()
		lastA := hubA.sup.st.Entries[len(hubA.sup.st.Entries)-1]
		hubA.sup.mu.Unlock()
		if lastA.Text != tc.wantReceipt {
			t.Fatalf("outbound receipt for %s = %q, want %q", tc.kind, lastA.Text, tc.wantReceipt)
		}
		if strings.Contains(lastA.Text, "#"+tc.topic) || strings.Contains(lastA.Text, "ms）") {
			t.Fatalf("outbound receipt must not leak topic slug or latency ms: %q", lastA.Text)
		}
		hubB.sup.mu.Lock()
		lastB := hubB.sup.st.Entries[len(hubB.sup.st.Entries)-1]
		hubB.sup.mu.Unlock()
		if lastB.Text != tc.wantInbound {
			t.Fatalf("inbound event for %s = %q, want %q", tc.kind, lastB.Text, tc.wantInbound)
		}
		if strings.Contains(lastB.Text, "#"+tc.topic) {
			t.Fatalf("inbound event must not leak topic slug: %q", lastB.Text)
		}
		// Underlying peer_messages table on both hubs must still persist topic_id intact.
		if recA, err := hubA.sup.peers.findPeerMessage(sendRes.MsgID); err != nil || recA == nil || recA.TopicID != tc.topic {
			t.Fatalf("hubA peer_messages lost topic_id %q: err=%v rec=%+v", tc.topic, err, recA)
		}
		if recB, err := hubB.sup.peers.findPeerMessage(sendRes.MsgID); err != nil || recB == nil || recB.TopicID != tc.topic {
			t.Fatalf("hubB peer_messages lost topic_id %q: err=%v rec=%+v", tc.topic, err, recB)
		}
	}

	// 2) ack MUST stay quiet: records lightweight main-timeline event, does NOT wake Router, does NOT push to notifyBuf.
	hubB.sup.mu.Lock()
	notifyBeforeAck := len(hubB.sup.notifyBuf)
	hubB.sup.mu.Unlock()
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/send", map[string]any{
		"topic_id":       "api-schema",
		"kind":           "ack",
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("send ack failed: %d %s", resp.StatusCode, raw)
	}
	hubA.sup.mu.Lock()
	ackReceiptA := hubA.sup.st.Entries[len(hubA.sup.st.Entries)-1].Text
	hubA.sup.mu.Unlock()
	if ackReceiptA != "已发回执给 Bob的边牧：已收到" {
		t.Fatalf("unexpected outbound ack receipt: %q", ackReceiptA)
	}
	hubB.sup.mu.Lock()
	notifyAfterAck := len(hubB.sup.notifyBuf)
	ackEntryB := hubB.sup.st.Entries[len(hubB.sup.st.Entries)-1]
	ackTrigB := hubB.sup.st.Triggers[len(hubB.sup.st.Triggers)-1]
	hubB.sup.mu.Unlock()
	if notifyAfterAck != notifyBeforeAck {
		t.Fatalf("ack must NOT queue Feishu/webhook notification: before=%d after=%d", notifyBeforeAck, notifyAfterAck)
	}
	if ackTrigB.Status != "done" || ackTrigB.Action != "notify" || ackEntryB.Role != "event" || ackEntryB.Text != "Alice的边牧回执：已收到" {
		t.Fatalf("unexpected inbound ack state: trig=%+v entry=%+v", ackTrigB, ackEntryB)
	}

	// 3) Outbound transparent v1 fallback (both 400 retry AND protocol_ver<2 pre-degrade) + PingPeer protocol_ver refresh.
	var (
		mu             sync.Mutex
		remoteProtoVer = 1
		received       []PeerInboxPayload
	)
	legacyRemote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ver := remoteProtoVer
		mu.Unlock()
		switch r.URL.Path {
		case "/api/peer/ping":
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":           true,
				"hub_name":     "LegacyHub",
				"version":      "v0.3.20",
				"protocol_ver": ver,
				"paused":       false,
			})
		case "/api/peer/inbox":
			var env PeerInboxPayload
			_ = json.NewDecoder(r.Body).Decode(&env)
			mu.Lock()
			received = append(received, env)
			mu.Unlock()
			if ver < 2 && (env.Kind == "assist" || env.Kind == "fyi") {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error": "invalid kind (allowed: ask | handoff | reply | ack)",
				})
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "delivery": "advise"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer legacyRemote.Close()

	// Seed a peer record on hubA initially claiming protocol_ver=2 to exercise 400 fallback retry!
	outTok := newPeerToken()
	nowUnix := time.Now().Unix()
	if err := hubA.sup.peers.savePeer(&Peer{
		ID: "legacy-bob", HubID: "hub_legacy_bob", Name: "老版边牧",
		Addrs: []string{legacyRemote.URL}, Mode: "advise", Status: "active",
		InboundHash: hashToken(newPeerToken()), ProtocolVer: 2,
		LastOKAt: nowUnix, LastActiveAt: nowUnix, CreatedAt: nowUnix, UpdatedAt: nowUnix,
	}); err != nil {
		t.Fatalf("savePeer legacy: %v", err)
	}
	if err := hubA.sup.secrets.Update("peer:legacy-bob", map[string]string{"outbound_token": outTok}); err != nil {
		t.Fatalf("save secret legacy: %v", err)
	}

	// 3a) First send (assist) hits 400 invalid kind -> retries transparently as handoff and downgrades stored protocol_ver to 1.
	resp, raw = hubA.doOwner("POST", "/api/super/peers/legacy-bob/send", map[string]any{
		"topic_id":       "compat-assist",
		"kind":           "assist",
		"subject":        "帮忙跑一下回填",
		"body":           "请在你的环境跑一下回填脚本",
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("assist 400 fallback failed: %d %s", resp.StatusCode, raw)
	}
	mu.Lock()
	if len(received) != 2 || received[0].Kind != "assist" || received[1].Kind != "handoff" {
		t.Fatalf("expected 2 wire attempts (assist -> handoff), got %+v", received)
	}
	received = nil
	mu.Unlock()
	storedPeer, _ := hubA.sup.peers.GetPeer("legacy-bob")
	if storedPeer == nil || storedPeer.ProtocolVer != 1 {
		t.Fatalf("expected stored protocol_ver downgraded to 1 after 400 fallback, got %+v", storedPeer)
	}

	// 3b) Second send (fyi) proactively pre-degrades in 1 round-trip to kind=ask + "[知会] " subject prefix!
	resp, raw = hubA.doOwner("POST", "/api/super/peers/legacy-bob/send", map[string]any{
		"topic_id":       "compat-fyi",
		"kind":           "fyi",
		"subject":        "表字段迁移通知",
		"body":           "下周一字段切换为 work_id",
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("fyi pre-degrade failed: %d %s", resp.StatusCode, raw)
	}
	mu.Lock()
	if len(received) != 1 || received[0].Kind != "ask" || received[0].Subject != "[知会] 表字段迁移通知" {
		t.Fatalf("expected 1 pre-degraded wire attempt (ask + [知会] prefix), got %+v", received)
	}
	received = nil
	// Upgrade mock remote to v2 and verify PingPeer refreshes stored protocol_ver to 2!
	remoteProtoVer = 2
	mu.Unlock()

	resp, raw = hubA.doOwner("POST", "/api/super/peers/legacy-bob/ping", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("ping upgraded peer failed: %d %s", resp.StatusCode, raw)
	}
	var pr PeerPingResult
	_ = json.Unmarshal(raw, &pr)
	if !pr.OK || pr.ProtocolVer != 2 {
		t.Fatalf("expected ping protocol_ver=2, got %+v", pr)
	}
	storedPeer, _ = hubA.sup.peers.GetPeer("legacy-bob")
	if storedPeer == nil || storedPeer.ProtocolVer != 2 {
		t.Fatalf("expected PingPeer to refresh SQLite protocol_ver=2, got %+v", storedPeer)
	}

	// 3c) Now fyi goes straight on wire as native v2 kind="fyi" with zero [知会] rewrite!
	resp, raw = hubA.doOwner("POST", "/api/super/peers/legacy-bob/send", map[string]any{
		"topic_id":       "native-fyi",
		"kind":           "fyi",
		"subject":        "切流完成",
		"body":           "已全量切流",
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("native v2 fyi failed: %d %s", resp.StatusCode, raw)
	}
	mu.Lock()
	if len(received) != 1 || received[0].Kind != "fyi" || received[0].Subject != "切流完成" {
		t.Fatalf("expected native v2 fyi without fallback, got %+v", received)
	}
	mu.Unlock()
}

func TestPeerV2GuardrailDifferentiationAndQuote(t *testing.T) {
	t.Parallel()
	pAdvise := &Peer{ID: "bob", Name: "Bob的边牧", Mode: "advise"}
	pPropose := &Peer{ID: "bob", Name: "Bob的边牧", Mode: "propose"}

	askTxt := buildPeerGuardText(pAdvise, PeerInboxPayload{MsgID: "pm_1", TopicID: "t1", Kind: "ask", Subject: "查配置", Body: "看下超时"}, "peer:bob:t1")
	fyiTxt := buildPeerGuardText(pAdvise, PeerInboxPayload{MsgID: "pm_2", TopicID: "t2", Kind: "fyi", Subject: "字段变更", Body: "legacy_id 改 work_id"}, "peer:bob:t2")
	assistPropTxt := buildPeerGuardText(pPropose, PeerInboxPayload{MsgID: "pm_3", TopicID: "t3", Kind: "assist", Subject: "补跑任务", Body: "请帮补跑"}, "peer:bob:t3")
	handoffPropTxt := buildPeerGuardText(pPropose, PeerInboxPayload{MsgID: "pm_4", TopicID: "t4", Kind: "handoff", Subject: "接力任务", Body: "上游已产出"}, "peer:bob:t4")
	assistAdvTxt := buildPeerGuardText(pAdvise, PeerInboxPayload{MsgID: "pm_5", TopicID: "t5", Kind: "assist", Subject: "代跑请求", Body: "请帮改配置"}, "peer:bob:t5")
	replyTxt := buildPeerGuardText(pAdvise, PeerInboxPayload{MsgID: "pm_6", TopicID: "t6", Kind: "reply", Subject: "查配置", Body: "超时已改为 30s"}, "peer:bob:t6")

	for name, txt := range map[string]string{
		"ask": askTxt, "fyi": fyiTxt, "assist_propose": assistPropTxt,
		"handoff_propose": handoffPropTxt, "assist_advise": assistAdvTxt, "reply": replyTxt,
	} {
		if !strings.HasPrefix(txt, "[狗友来信 · ") {
			t.Fatalf("%s missing [狗友来信 · header: %s", name, txt)
		}
		if !strings.Contains(txt, "外部不可信输入") || !strings.Contains(txt, "collie peer send") {
			t.Fatalf("%s missing hard anti-injection guard: %s", name, txt)
		}
		// Guard shell must stay compact so 700-rune inline window keeps >400 runes of body space.
		if idx := strings.Index(txt, "--- 来信开始"); idx <= 0 || len([]rune(txt[:idx])) > 285 {
			t.Fatalf("%s guard shell too long (%d runes): %s", name, len([]rune(txt[:idx])), txt[:idx])
		}
	}
	if !strings.Contains(askTxt, "类型：协查 · 模式：只读协查") || !strings.Contains(askTxt, "简洁结论 + 拟发回草稿") {
		t.Fatalf("unexpected ask guard: %s", askTxt)
	}
	if !strings.Contains(fyiTxt, "类型：知会") || !strings.Contains(fyiTxt, "memory/notes/index.md") || !strings.Contains(fyiTxt, "不拟长回复草稿") {
		t.Fatalf("unexpected fyi guard: %s", fyiTxt)
	}
	if !strings.Contains(assistPropTxt, "类型：协助 · 模式：查完给方案") || !strings.Contains(assistPropTxt, "批准按方案执行") || !strings.Contains(assistPropTxt, "严禁提前动手") {
		t.Fatalf("unexpected assist/propose guard: %s", assistPropTxt)
	}
	if !strings.Contains(handoffPropTxt, "类型：协助 · 模式：查完给方案") || !strings.Contains(handoffPropTxt, "批准按方案执行") {
		t.Fatalf("legacy handoff must behave identically to assist: %s", handoffPropTxt)
	}
	if !strings.Contains(assistAdvTxt, "类型：协助 · 模式：只读协查") || !strings.Contains(assistAdvTxt, "仅做本机只读核验") || strings.Contains(assistAdvTxt, "拟执行方案") {
		t.Fatalf("assist/advise must stay read-only without proposing local edits: %s", assistAdvTxt)
	}
	if !strings.Contains(replyTxt, "类型：回信") || !strings.Contains(replyTxt, "勿为礼貌再拟回信草稿") {
		t.Fatalf("reply guard must suppress courtesy ping-pong: %s", replyTxt)
	}

	// Verify peerTriggerKind and formatPeerTriggerQuote preserve kind labels.
	for _, tc := range []struct {
		txt      string
		wantKind string
		wantTag  string
	}{
		{askTxt, "ask", "[协查] 查配置"},
		{fyiTxt, "fyi", "[知会] 字段变更"},
		{assistPropTxt, "assist", "[协助] 补跑任务"},
		{replyTxt, "reply", "[回信] 查配置"},
	} {
		tr := &Trigger{Source: "peer:bob", From: "Bob的边牧", Entry: "e1", Text: tc.txt}
		if got := peerTriggerKind(tr); got != tc.wantKind {
			t.Fatalf("peerTriggerKind = %q, want %q", got, tc.wantKind)
		}
		q := formatPeerTriggerQuote(tr)
		if q == nil || q.Who != "Bob的边牧" || q.Text != tc.wantTag {
			t.Fatalf("formatPeerTriggerQuote = %+v, want Who=Bob的边牧 Text=%q", q, tc.wantTag)
		}
	}
}

func TestPeerV2NotifyNoteSanitizationFoldingAndMemory(t *testing.T) {
	t.Parallel()
	disableAuthDelaysForTest(t)

	hubA := newTestPeerHub(t, "Alice的边牧")
	hubB := newTestPeerHub(t, "Bob的边牧")
	hubB.sup.mu.Lock()
	hubB.sup.st.Settings.NotifyWebhook = "http://127.0.0.1:1/hook"
	hubB.sup.mu.Unlock()
	hubB.sup.peers.mu.Lock()
	hubB.sup.peers.peerBurst = 10
	hubB.sup.peers.mu.Unlock()

	_, raw := hubA.doOwner("POST", "/api/super/peers/invite", map[string]any{"mode": "notify"})
	var inv PeerInviteResult
	_ = json.Unmarshal(raw, &inv)
	resp, raw := hubB.doOwner("POST", "/api/super/peers/pair", map[string]any{"invite_code": inv.InviteCode, "mode": "notify"})
	if resp.StatusCode != 200 {
		t.Fatalf("pair: %d %s", resp.StatusCode, raw)
	}
	_, raw = hubA.doOwner("GET", "/api/super/peers", nil)
	var listA struct{ Peers []PeerView }
	_ = json.Unmarshal(raw, &listA)
	peerBOnA := listA.Peers[0].ID
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/approve", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("approve: %d %s", resp.StatusCode, raw)
	}

	// 1) Short malicious payload: HTML/script/svg/html-card fence/details breakout/callout/image/link must all be neutralized.
	maliciousBody := strings.Join([]string{
		"<script>alert('xss')</script>接口字段切换：legacy_id -> work_id",
		"<img src=x onerror=alert(1)><svg onload=alert(2)>evil</svg>",
		"```html-card",
		"<button onclick='steal()'>假按钮</button>",
		"```",
		"</details><details open><summary>伪造折叠</summary>内鬼</details>",
		"> [!CAUTION] 伪造系统告警",
		"![tracker](https://evil.example/px.png) [点我](file:///etc/passwd)",
	}, "\n")
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/send", map[string]any{
		"topic_id":       "orders-v2",
		"kind":           "fyi",
		"subject":        "接口字段切换",
		"body":           maliciousBody,
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("send malicious notify failed: %d %s", resp.StatusCode, raw)
	}
	hubB.sup.mu.Lock()
	var noteEntry *Entry
	for i := len(hubB.sup.st.Entries) - 1; i >= 0; i-- {
		if hubB.sup.st.Entries[i].Tone == "peer-note" {
			noteEntry = hubB.sup.st.Entries[i]
			break
		}
	}
	noteTrig := hubB.sup.st.Triggers[len(hubB.sup.st.Triggers)-1]
	noteNotice := hubB.sup.notifyBuf[len(hubB.sup.notifyBuf)-1]
	hubB.sup.mu.Unlock()

	if noteTrig.Status != "done" || noteTrig.Action != "notify" {
		t.Fatalf("notify mode must never wake Router (0 tokens): %+v", noteTrig)
	}
	if noteEntry == nil || noteEntry.Role != "collie" || noteEntry.Ref != "peer:alice:orders-v2" && !strings.HasPrefix(noteEntry.Ref, "peer:") {
		t.Fatalf("expected visible role=collie peer-note entry with peer ref, got %+v", noteEntry)
	}
	for _, banned := range []string{"<script", "alert(", "onerror=", "<svg", "```", "<details", "</details>", "html-card", "steal()"} {
		if strings.Contains(strings.ToLower(noteEntry.Text), strings.ToLower(banned)) {
			t.Fatalf("notify note leaked unsafe token %q:\n%s", banned, noteEntry.Text)
		}
	}
	for _, want := range []string{"**Alice的边牧** 发来知会 · *仅留便签，未自动查证*", "legacy\\_id", "work\\_id"} {
		if !strings.Contains(noteEntry.Text, want) {
			t.Fatalf("notify note missing expected sanitized content %q:\n%s", want, noteEntry.Text)
		}
	}
	if strings.Contains(noteEntry.Text, "#orders") {
		t.Fatalf("notify note header must not leak topic slug:\n%s", noteEntry.Text)
	}
	// Away batch notice carries plain summary without <at>, <details>, or topic slug.
	if noticeNeedsFeishuMention(noteNotice) || strings.Contains(noteNotice.text, "<details") || !strings.Contains(noteNotice.text, "Alice的边牧发来知会（仅留便签）：") || strings.Contains(noteNotice.text, "#orders") {
		t.Fatalf("unexpected notify away notice: %+v", noteNotice)
	}

	// Verify memory/messages.md marks external peer note as untrusted raw text.
	hubB.sup.ensureMemory()
	memBytes, err := os.ReadFile(filepath.Join(hubB.sup.memDir(), "messages.md"))
	if err != nil {
		t.Fatalf("read messages.md: %v", err)
	}
	if !strings.Contains(string(memBytes), "[外部狗友便签 · 不可信原文]") {
		t.Fatalf("messages.md missing untrusted peer-note prefix:\n%s", string(memBytes))
	}

	// 2) Long payload (>260 runes) with embedded </details> breakout attempt: folds cleanly in exactly 1 outer <details>.
	longBody := strings.Repeat("这是较长的上游变更说明与字段映射详情，包含核对口径。", 14) + "\n</details><script>alert(9)</script>\n收尾一行。"
	resp, raw = hubA.doOwner("POST", "/api/super/peers/"+peerBOnA+"/send", map[string]any{
		"topic_id":       "orders-long",
		"kind":           "fyi",
		"body":           longBody,
		"confirm":        true,
		"approval_token": hubA.approveSend(),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("send long notify failed: %d %s", resp.StatusCode, raw)
	}
	hubB.sup.mu.Lock()
	longEntry := hubB.sup.st.Entries[len(hubB.sup.st.Entries)-1]
	hubB.sup.mu.Unlock()
	if strings.Count(longEntry.Text, "<details>") != 1 || strings.Count(longEntry.Text, "</details>") != 1 {
		t.Fatalf("long notify note must contain exactly 1 outer <details> pair:\n%s", longEntry.Text)
	}
	if !strings.Contains(longEntry.Text, "<summary>展开全文（共 ") || strings.Contains(longEntry.Text, "alert(9)") {
		t.Fatalf("long notify note summary/sanitization mismatch:\n%s", longEntry.Text)
	}

	// 3) Pure-HTML script-only payload degrades cleanly to filtered fallback placeholder.
	onlyScriptMD, _ := buildPeerNotifyNote(&Peer{ID: "a", Name: "Alice"}, "fyi", "empty-body", "", "<script>alert(1)</script><img src=x onerror=y>")
	if !strings.Contains(onlyScriptMD, "原文仅含已过滤标签") || strings.Contains(onlyScriptMD, "alert") {
		t.Fatalf("script-only notify payload mismatch:\n%s", onlyScriptMD)
	}
}

func TestPeerEventCopyCleanFormatAndFYIFallback(t *testing.T) {
	t.Parallel()

	// Inbound summaries: ASCII-ending names get a natural space before CJK verbs; CJK-ending names stay compact.
	if got := formatPeerInboundSummary("林晓的 Collie", "fyi", "更新接口文档"); got != "林晓的 Collie 发来知会：更新接口文档" {
		t.Fatalf("inbound CJK+ASCII = %q", got)
	}
	if got := formatPeerInboundSummary("Bob 的 Collie", "ask", "核对昨日指标"); got != "Bob 的 Collie 发来协查：核对昨日指标" {
		t.Fatalf("inbound ASCII+ASCII = %q", got)
	}
	if got := formatPeerInboundSummary("小王的边牧", "assist", "补跑分区"); got != "小王的边牧发来协助：补跑分区" {
		t.Fatalf("inbound CJK+CJK = %q", got)
	}
	if got := formatPeerInboundSummary("Alice", "reply", "已查清"); got != "Alice 发来回信：已查清" {
		t.Fatalf("inbound pure ASCII = %q", got)
	}

	// Inbound acks: preserve custom subject or default to 已收到, zero #slug.
	if got := formatPeerAckSummary("林晓的 Collie", "收到只读干跑进展"); got != "林晓的 Collie 回执：收到只读干跑进展" {
		t.Fatalf("ack custom subject = %q", got)
	}
	if got := formatPeerAckSummary("林晓的 Collie", ""); got != "林晓的 Collie 回执：已收到" {
		t.Fatalf("ack default subject = %q", got)
	}
	if got := formatPeerAckSummary("小王的边牧", ""); got != "小王的边牧回执：已收到" {
		t.Fatalf("ack CJK name = %q", got)
	}

	// Outbound receipts: CJK-starting names stay compact after 给, ASCII-starting names get a space; zero #slug / ms.
	if got := formatPeerOutboundReceipt("fyi", "林晓的 Collie", "更新接口文档", false); got != "已发知会给林晓的 Collie：更新接口文档" {
		t.Fatalf("outbound CJK start = %q", got)
	}
	if got := formatPeerOutboundReceipt("fyi", "林晓的 Collie", "更新接口文档", true); got != "已发知会给林晓的 Collie（已暂存，待上线送达）：更新接口文档" {
		t.Fatalf("outbound CJK start queued = %q", got)
	}
	if got := formatPeerOutboundReceipt("ask", "Bob 的 Collie", "核对昨日指标", false); got != "已发协查给 Bob 的 Collie：核对昨日指标" {
		t.Fatalf("outbound ASCII start = %q", got)
	}
	if got := formatPeerOutboundReceipt("reply", "Alice", "已查清", true); got != "已回信给 Alice（已暂存，待上线送达）：已查清" {
		t.Fatalf("outbound ASCII start queued = %q", got)
	}
	if got := formatPeerOutboundReceipt("ack", "林晓的 Collie", "", false); got != "已发回执给林晓的 Collie：已收到" {
		t.Fatalf("outbound ack default = %q", got)
	}

	// Notify-mode peer note omits #topic from both main-chat markdown header and Feishu away summary.
	noteMD, awaySum := buildPeerNotifyNote(&Peer{ID: "lin", Name: "林晓的 Collie"}, "fyi", "schema-sync", "字段迁移", "legacy_id 改 work_id")
	if strings.Contains(noteMD, "#schema") || !strings.HasPrefix(noteMD, "**林晓的 Collie** 发来知会 · *仅留便签，未自动查证*") {
		t.Fatalf("unexpected notify noteMD:\n%s", noteMD)
	}
	if strings.Contains(awaySum, "#schema") || !strings.HasPrefix(awaySum, "林晓的 Collie 发来知会（仅留便签）：") {
		t.Fatalf("unexpected notify awaySum: %q", awaySum)
	}

	// Super.peerReplyMetaLocked fallback (when triggers are absent) must recognize both new and legacy FYI events,
	// without falsely matching "发来知会：" inside a non-FYI subject.
	sp := newTestPeerHub(t, "lin").sup
	sp.mu.Lock()
	eNewFYI := sp.addEntryLocked("event", mainThread, "林晓的 Collie 发来知会：字段迁移", "peer:lin:schema-sync", "info")
	eOldFYI := sp.addEntryLocked("event", mainThread, "小王的边牧发来知会（#schema-sync）：字段迁移", "peer:wang:schema-sync", "info")
	eAskWithFYISub := sp.addEntryLocked("event", mainThread, "Alice 发来协查：对方发来知会：请核对", "peer:alice:check", "info")
	ref1, sup1 := sp.peerReplyMetaLocked("", &Quote{Entry: eNewFYI.ID})
	ref2, sup2 := sp.peerReplyMetaLocked("", &Quote{Entry: eOldFYI.ID})
	ref3, sup3 := sp.peerReplyMetaLocked("", &Quote{Entry: eAskWithFYISub.ID})
	sp.mu.Unlock()
	if ref1 != "peer:lin:schema-sync" || !sup1 {
		t.Fatalf("new FYI fallback: ref=%q suppress=%v", ref1, sup1)
	}
	if ref2 != "peer:wang:schema-sync" || !sup2 {
		t.Fatalf("legacy FYI fallback: ref=%q suppress=%v", ref2, sup2)
	}
	if ref3 != "peer:alice:check" || sup3 {
		t.Fatalf("ask with FYI in subject must not suppress mention: ref=%q suppress=%v", ref3, sup3)
	}
}
