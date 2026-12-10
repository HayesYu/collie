package collie

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPairedNodeCannotActivateOrReadApprovalToken(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "approval-owner")
	h := hub.srv.Routes()
	pair := func(kind, osName string) (*Device, string) {
		t.Helper()
		code, _ := hub.srv.auths.newCode(kind)
		d, token, err := hub.srv.auths.redeem(code, kind, kind, osName)
		if err != nil {
			t.Fatal(err)
		}
		return d, token
	}
	machine, machineToken := pair("machine", "linux")
	_, browserToken := pair("browser", "iOS")
	machineAuth := "Bearer " + machineToken
	ownerAuth := "Bearer " + hub.token
	ownerCookie := &http.Cookie{Name: hub.srv.cookieName(), Value: browserToken}
	local := doJSONReq(t, h, http.MethodPost, "/api/node/local-session", nil, machineAuth)
	var localSession struct{ Token string }
	if err := json.Unmarshal(local.Body.Bytes(), &localSession); local.Code != http.StatusOK || err != nil || localSession.Token == "" {
		t.Fatalf("node local session: HTTP %d %s", local.Code, local.Body)
	}
	localCookie := &http.Cookie{Name: hub.srv.cookieName(), Value: localSession.Token}
	for _, path := range []string{"/api/pair/new", "/api/super/settings", "/api/super/plugins/install"} {
		if r := doJSONReq(t, h, http.MethodPost, path, nil, "", localCookie); r.Code != http.StatusForbidden {
			t.Fatalf("node UI POST %s: HTTP %d %s", path, r.Code, r.Body)
		}
	}
	if r := doJSONReq(t, h, http.MethodGet, "/api/file", nil, "", localCookie); r.Code != http.StatusForbidden {
		t.Fatalf("node UI file read: HTTP %d %s", r.Code, r.Body)
	}
	if r := doJSONReq(t, h, http.MethodPost, "/api/super/settings", nil, machineAuth); r.Code != http.StatusUnauthorized {
		t.Fatalf("machine settings change: HTTP %d %s", r.Code, r.Body)
	}

	entry, pending := createReplyApprovalCard(t, hub, map[string]any{
		"text": "Send the draft?", "options": []string{"Send", "Cancel"},
		"reversible": true, "approval_action": "plugin:mail:send",
	})
	pick := map[string]any{"re": entry, "pick": true, "text": "Send"}
	nodes := []struct {
		name    string
		bearer  string
		cookies []*http.Cookie
	}{
		{name: "machine bearer", bearer: machineAuth},
		{name: "machine cookie", cookies: []*http.Cookie{{Name: hub.srv.cookieName(), Value: machineToken}}},
		{name: "node UI cookie", cookies: []*http.Cookie{localCookie}},
	}
	for _, node := range nodes {
		for path, body := range map[string]any{
			"/api/super/say":               pick,
			"/api/super/apply-recommended": map[string]any{"ids": []string{entry}},
		} {
			r := doJSONReq(t, h, http.MethodPost, path, body, node.bearer, node.cookies...)
			if r.Code != http.StatusForbidden || !strings.Contains(r.Body.String(), `"code":"owner_required"`) {
				t.Fatalf("%s POST %s: HTTP %d %s", node.name, path, r.Code, r.Body)
			}
		}
	}
	if rec, ok := hub.sup.approvalStatusForEntry(entry); !ok || rec.Status != approvalStatusPending || rec.TriggerID != "" {
		t.Fatalf("denied picks changed approval state: %+v", rec)
	}
	if r := doJSONReq(t, h, http.MethodPost, "/api/super/say", pick, "", ownerCookie); r.Code != http.StatusOK {
		t.Fatalf("owner browser pick: HTTP %d %s", r.Code, r.Body)
	}
	active, ok := hub.sup.approvalStatusForEntry(entry)
	if !ok || active.Status != approvalStatusActive || active.Token != pending.Token || active.TriggerID == "" {
		t.Fatalf("owner browser pick did not activate approval: %+v", active)
	}
	for _, path := range []string{"/api/super/triggers", "/api/super/show/" + active.TriggerID} {
		for _, node := range nodes {
			r := doJSONReq(t, h, http.MethodGet, path, nil, node.bearer, node.cookies...)
			if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), active.TriggerID) || strings.Contains(r.Body.String(), active.Token) {
				t.Fatalf("%s GET %s: HTTP %d %s", node.name, path, r.Code, r.Body)
			}
		}
		if r := doJSONReq(t, h, http.MethodGet, path, nil, ownerAuth); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), active.Token) {
			t.Fatalf("owner GET %s: HTTP %d %s", path, r.Code, r.Body)
		}
	}

	// The node can report by pane, sync memory, and consume a supplied token.
	hub.sup.mu.Lock()
	hub.sup.st.Workers["worker"] = &Worker{Name: "worker", Thread: mainThread, Machine: machine.ID, PaneID: join("p1", machine.ID)}
	hub.sup.mu.Unlock()
	if r := doJSONReq(t, h, http.MethodPost, "/api/super/report", map[string]any{"pane": "p1", "text": "Done"}, machineAuth); r.Code != http.StatusOK {
		t.Fatalf("machine report: HTTP %d %s", r.Code, r.Body)
	}
	if r := doJSONReq(t, h, http.MethodGet, "/api/memory/export", nil, machineAuth); r.Code != http.StatusOK {
		t.Fatalf("machine memory export: HTTP %d %s", r.Code, r.Body)
	}
	if r := doJSONReq(t, h, http.MethodPost, "/api/super/approvals/consume", approvalConsumeRequest{Token: active.Token, Action: active.Action}, machineAuth); r.Code != http.StatusOK {
		t.Fatalf("machine consume with supplied token: HTTP %d %s", r.Code, r.Body)
	}
}

func TestReplyApprovalScopeIsDurableAtPublication(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "approval-publication")
	sp := hub.sup
	h := hub.srv.Routes()
	digest := testSHA256Hex("draft")
	if _, err := sp.db.Exec(`CREATE TRIGGER no_pending_approval_rebind BEFORE UPDATE ON approval_tokens
		WHEN OLD.status = 'pending' AND NEW.status = 'pending'
		BEGIN SELECT RAISE(ABORT, 'pending scope must be present on insert'); END`); err != nil {
		t.Fatal(err)
	}
	changed, unsubscribe := sp.subscribe()
	defer unsubscribe()
	// Keep the reply request open after the card becomes visible.
	sp.flushMu.Lock()
	replied := make(chan *httptest.ResponseRecorder, 1)
	defer func() {
		sp.flushMu.Unlock()
		if r := <-replied; r.Code != http.StatusOK {
			t.Errorf("reply: HTTP %d %s", r.Code, r.Body)
		}
	}()
	go func() {
		replied <- doJSONReq(t, h, http.MethodPost, "/api/super/reply", map[string]any{
			"text": "Send the draft?", "options": []string{"2", "Review"},
			"approval_action": "plugin:mail:send", "approval_target": "inbox",
			"approval_payload_sha256": digest, "approval_options": []string{"1"},
		}, "Bearer "+hub.token)
	}()
	select {
	case <-changed:
	case <-time.After(10 * time.Second):
		t.Fatal("reply did not publish a card")
	}
	sp.mu.Lock()
	entry := cloneEntry(sp.st.Entries[len(sp.st.Entries)-1])
	sp.mu.Unlock()
	if entry.ApprovalAction != "plugin:mail:send" {
		t.Fatalf("published card missing approval action: %+v", entry)
	}
	rec, err := scanApprovalTokenRowErr(sp.db.QueryRow(`SELECT `+approvalTokenSelectCols+` FROM approval_tokens WHERE entry_id = ?`, entry.ID))
	if err != nil || rec.Action != entry.ApprovalAction || rec.Target != "inbox" || rec.PayloadSHA256 != digest ||
		rec.Status != approvalStatusPending || !slices.Equal(rec.ApproveOpts, []string{"2"}) {
		t.Fatalf("published card missing durable approval binding: %+v, %v", rec, err)
	}
	// The selected numeric label is already resolved. It must not be read
	// again as the index of the other option.
	if got := activateReplyApprovalCard(t, hub, entry.ID, "Review"); got.Status != approvalStatusRevoked {
		t.Fatalf("pick outside bound options: %+v", got)
	}
}

func TestReplyApprovalBindingFailureDoesNotPublishCard(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "approval-binding-error")
	sp := hub.sup
	before := sp.sseGeneration()
	if _, err := sp.db.Exec(`CREATE TRIGGER reject_approval_insert BEFORE INSERT ON approval_tokens
		BEGIN SELECT RAISE(ABORT, 'approval storage unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		options, approve []string
		status           int
		message          string
	}{
		{[]string{" "}, nil, http.StatusBadRequest, "approval scope requires reply options"},
		{[]string{"Send"}, []string{"2"}, http.StatusBadRequest, "does not match a reply option"},
		{[]string{"Send"}, []string{"1"}, http.StatusInternalServerError, "approval_binding_failed"},
	} {
		r, body := hub.doOwner(http.MethodPost, "/api/super/reply", map[string]any{
			"text": "Send the draft?", "options": tc.options, "approval_options": tc.approve, "approval_action": "plugin:mail:send",
		})
		if r.StatusCode != tc.status || !strings.Contains(string(body), tc.message) {
			t.Fatalf("invalid binding: HTTP %d %s, want %d %s", r.StatusCode, body, tc.status, tc.message)
		}
	}
	sp.mu.Lock()
	entries, pending, notifications := len(sp.st.Entries), len(sp.st.PendingIDs), len(sp.notifyBuf)
	sp.mu.Unlock()
	if entries != 0 || pending != 0 || notifications != 0 || sp.sseGeneration() != before {
		t.Fatalf("failed reply published state: entries=%d pending=%d notifications=%d", entries, pending, notifications)
	}
}
