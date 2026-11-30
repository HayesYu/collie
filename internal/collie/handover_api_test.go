package collie

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newHandoverTestSuper(t *testing.T) (*Server, *Super) {
	t.Helper()
	dir := t.TempDir()
	srv := &Server{token: "handover-test-tok", home: dir}
	sp := &Super{
		s:    srv,
		dir:  dir,
		st:   defaultState(dir),
		subs: map[chan struct{}]bool{},
	}
	srv.sup = sp
	return srv, sp
}

func TestRequestHandoverGuards(t *testing.T) {
	t.Parallel()

	// No herdr wired (and no live router) -> router down.
	_, sp := newHandoverTestSuper(t)
	if pct, err := sp.RequestHandover(context.Background()); !errors.Is(err, ErrHandoverRouterDown) || pct != 0 {
		t.Fatalf("down router: pct=%d err=%v, want ErrHandoverRouterDown", pct, err)
	}

	// A handover already in flight wins over the router-down check.
	sp.handover = &handover{at: time.Now(), kind: "claude", session: "s1", pct: 80}
	if _, err := sp.RequestHandover(context.Background()); !errors.Is(err, ErrHandoverInProgress) {
		t.Fatalf("in-flight handover: err=%v, want ErrHandoverInProgress", err)
	}
	sp.handover = nil

	// A dream flush in flight is treated the same as a handover.
	sp.dream = &dreamRun{}
	if _, err := sp.RequestHandover(context.Background()); !errors.Is(err, ErrHandoverInProgress) {
		t.Fatalf("dream in flight: err=%v, want ErrHandoverInProgress", err)
	}
	sp.dream = nil

	// Hub update in progress -> 503-class guard.
	sp.hubUpdating = true
	if _, err := sp.RequestHandover(context.Background()); !errors.Is(err, ErrHandoverHubUpdating) {
		t.Fatalf("hub updating: err=%v, want ErrHandoverHubUpdating", err)
	}
}

func TestSuperHandoverAPIMapping(t *testing.T) {
	t.Parallel()
	srv, sp := newHandoverTestSuper(t)
	mux := http.NewServeMux()
	srv.superRoutes(mux)

	call := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/super/handover", nil)
		req.Header.Set("Authorization", "Bearer handover-test-tok")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Fresh isolated Super with no router: 503 router_down.
	rec := call()
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("down status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	var downBody struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &downBody); err != nil {
		t.Fatal(err)
	}
	if downBody.Code != "router_down" || downBody.Error == "" {
		t.Fatalf("down body = %+v, want code router_down with message", downBody)
	}

	// In-flight handover: 409 handover_in_progress.
	sp.handover = &handover{at: time.Now(), kind: "claude", session: "s1", pct: 80}
	rec = call()
	if rec.Code != http.StatusConflict {
		t.Fatalf("in-progress status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	var busyBody struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &busyBody); err != nil {
		t.Fatal(err)
	}
	if busyBody.Code != "handover_in_progress" {
		t.Fatalf("in-progress code = %q, want handover_in_progress", busyBody.Code)
	}
}

func TestHandoverPromptAndUsageHelper(t *testing.T) {
	t.Parallel()
	_, sp := newHandoverTestSuper(t)

	prompt := sp.handoverPrompt(ctxUsage{Used: 156000, Window: 200000})
	for _, want := range []string{"78%", "~10 KB", "[collie] Handover.", "instructions.md", "tasks/", "notes/"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("handover prompt missing %q:\n%s", want, prompt)
		}
	}

	// With no transcript reachable in the temp home, usage stays zero and the
	// session id is echoed from the live agent.
	a := liveAgent{Kind: "claude", Session: "sess-xyz", Pane: "pane-1"}
	u, sess := sp.routerContextUsage(a, 200000)
	if sess != "sess-xyz" {
		t.Fatalf("session = %q, want sess-xyz", sess)
	}
	if u.Pct() != 0 {
		t.Fatalf("usage = %+v, want zero without transcript", u)
	}
}
