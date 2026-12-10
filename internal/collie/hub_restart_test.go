package collie

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHubManualUpdateWithLiveRouter(t *testing.T) {
	for _, status := range []string{"working", "blocked"} {
		t.Run(status, func(t *testing.T) {
			saveUpdateHooks(t)
			srv, sp, mock, _ := newRouterAckTestEnv(t, "claude", status, "", false)
			_, exe, _, release := newTestReleaseFixture(t, "v0.4.3", "v0.4.4", nil, nil)
			version, releaseRepoURL = "v0.4.3", release.URL
			executablePath = func() (string, error) { return exe, nil }
			var execPath string
			execUpdated = func(path string) { execPath = path }

			if status == "working" {
				sp.routerAskedAt = time.Now()
			}
			// A stale Dream marker from a prior process is startup recovery work.
			sp.setActiveDream(time.Now().Add(-time.Hour), "nightly")
			sp.activeDreamPending = true
			rec := httptest.NewRecorder()
			srv.selfUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/update", nil))
			if rec.Code != http.StatusOK || execPath != exe || sp.pendingUpdateView() != nil {
				t.Fatalf("update with %s router = %d %s, exec=%q", status, rec.Code, rec.Body, execPath)
			}
			mock.mu.Lock()
			defer mock.mu.Unlock()
			if mock.pane.status != status || len(mock.prompts) != 0 {
				t.Fatalf("upgrade touched the running Router: status=%s prompts=%d", mock.pane.status, len(mock.prompts))
			}
		})
	}
}

func TestHubRestartDrainsDeliveryAndRestoresAcksInOrder(t *testing.T) {
	saveUpdateHooks(t)
	srv, sp, mock, transcript := newRouterAckTestEnv(t, "claude", "working", "", true)
	_, exe, _, release := newTestReleaseFixture(t, "v0.4.3", "v0.4.4", nil, nil)
	version, releaseRepoURL = "v0.4.3", release.URL
	executablePath = func() (string, error) { return exe, nil }
	execUpdated = func(string) {}
	srv.token = "test-hub-owner"
	srv.auths = newAuth(sp.db, srv.token)
	code, _ := srv.auths.newCode("browser")
	_, browserToken, err := srv.auths.redeem(code, "browser", "test browser", "node-local-ui")
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	router := liveAgent{Name: routerName, Kind: "claude", Status: "working", Pane: mock.pane.paneID, Session: mock.session, Ready: true}
	live := map[string]liveAgent{routerName: router}
	first := sp.Ingest("chat", mainThread, "you", "first", "", "", "")
	sp.deliverWithLive(ctx, routerName, []*Trigger{first}, &router, false)
	appendRouterUserLog(t, transcript, mock.promptTexts()[0], time.Now())

	promptInFlight := make(chan struct{})
	promptDone := make(chan struct{})
	releasePrompt := sync.OnceFunc(func() { close(promptDone) })
	defer releasePrompt()
	mock.mu.Lock()
	mock.onPrompt = func(num int, _, _ string) {
		if num == 2 {
			close(promptInFlight)
			<-promptDone
		}
	}
	mock.mu.Unlock()
	second := sp.Ingest("chat", mainThread, "you", "second", "", "", "")
	delivered := make(chan struct{})
	go func() {
		defer close(delivered)
		sp.deliverWithLive(ctx, routerName, []*Trigger{second}, &router, false)
	}()
	select {
	case <-promptInFlight:
	case <-time.After(time.Second):
		t.Fatal("second prompt never reached herdr")
	}

	rec := httptest.NewRecorder()
	updated := make(chan struct{})
	go func() {
		defer close(updated)
		srv.selfUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/update", nil))
	}()
	t.Cleanup(func() {
		<-delivered
		<-updated
	})
	waitUntil(t, time.Second, "cutover waiting for the prompt RPC", func() bool {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		return sp.hubUpdating && sp.hubDeliveriesDrained != nil
	})
	third := sp.Ingest("chat", mainThread, "you", "third", "", "", "")
	sp.deliverWithLive(ctx, routerName, []*Trigger{third}, &router, false)
	releasePrompt()
	select {
	case <-updated:
	case <-time.After(2 * time.Second):
		t.Fatal("cutover stayed blocked on acknowledgement after the prompt completed")
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	if mock.promptCount() != 2 {
		t.Fatalf("unexpected extra prompt before cutover: %v", mock.promptTexts())
	}

	// Open the same SQLite file through the production startup path.
	version = "v0.4.4"
	nextServer := &Server{herdr: srv.herdr, home: srv.home, token: srv.token}
	next, err := newSuper(nextServer, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	nextServer.sup = next
	nextServer.auths = newAuth(next.db, nextServer.token)
	t.Cleanup(func() {
		next.stopSearchBackfill()
		if next.searchBackfillDone != nil {
			<-next.searchBackfillDone
		}
		next.db.Close()
	})
	session := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	session.AddCookie(&http.Cookie{Name: srv.cookieName(), Value: browserToken})
	sessionReceipt := httptest.NewRecorder()
	nextServer.Routes().ServeHTTP(sessionReceipt, session)
	if sessionReceipt.Code != http.StatusOK {
		t.Fatalf("existing browser cookie rejected after restart: %d", sessionReceipt.Code)
	}

	next.mu.Lock()
	next.reconcileRestoredRouterTurnLocked(live, true, time.Now())
	var ackIDs []string
	for _, ack := range next.routerPendingAck {
		ackIDs = append(ackIDs, ack.TriggerIDs...)
	}
	nextFirst, nextSecond, nextThird := next.st.trigger(first.ID), next.st.trigger(second.ID), next.st.trigger(third.ID)
	next.mu.Unlock()
	if !slices.Equal(ackIDs, []string{first.ID, second.ID}) || nextFirst == nil || nextFirst.Status != "delivered" ||
		nextSecond == nil || nextSecond.Status != "delivered" || nextThird == nil || nextThird.Status != "queued" {
		t.Fatalf("restored acks=%v, first=%+v second=%+v third=%+v", ackIDs, nextFirst, nextSecond, nextThird)
	}
	next.verifyRouterPendingAck(ctx, live, false, time.Now()) // transcript already proves the first prompt
	next.deliverWithLive(ctx, routerName, []*Trigger{nextThird}, &router, false)
	if mock.promptCount() != 2 {
		t.Fatal("new prompt overtook the unfinished acknowledgement")
	}
	appendRouterUserLog(t, transcript, mock.promptTexts()[1], time.Now())
	next.verifyRouterPendingAck(ctx, live, false, time.Now())
	next.deliverWithLive(ctx, routerName, []*Trigger{nextThird}, &router, false)
	prompts := mock.promptTexts()
	if len(prompts) != 3 || !strings.Contains(prompts[2], "#"+third.ID+" ") {
		t.Fatalf("expected one new prompt after the two restored ones, got %v", prompts)
	}
	var raw string
	if err := next.db.QueryRow(`SELECT v FROM kv WHERE k=?`, kvHubRestartCheckpoint).Scan(&raw); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("checkpoint was not consumed: %v", err)
	}
}

func TestHubUpdateDefersWhileHandoverPromptIsInFlight(t *testing.T) {
	saveUpdateHooks(t)
	srv, sp, mock, _ := newRouterAckTestEnv(t, "claude", "idle", "", true)
	_, exe, _, release := newTestReleaseFixture(t, "v0.4.3", "v0.4.4", nil, nil)
	version, releaseRepoURL = "v0.4.3", release.URL
	executablePath = func() (string, error) { return exe, nil }
	restarted := make(chan string, 1)
	execUpdated = func(path string) { restarted <- path }
	t.Cleanup(func() {
		sp.cancelPendingUpdate(false, false)
		sp.pendingUpdWG.Wait()
	})

	promptStarted := make(chan struct{})
	promptDone := make(chan struct{})
	releasePrompt := sync.OnceFunc(func() { close(promptDone) })
	defer releasePrompt()
	mock.onPrompt = func(int, string, string) {
		close(promptStarted)
		<-promptDone
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	handoverResult := make(chan error, 1)
	go func() {
		_, err := sp.RequestHandover(ctx)
		handoverResult <- err
	}()
	select {
	case <-promptStarted:
	case err := <-handoverResult:
		t.Fatalf("handover failed before sending its prompt: %v", err)
	case <-ctx.Done():
		t.Fatal("handover prompt never reached herdr")
	}
	rec := httptest.NewRecorder()
	srv.selfUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/update", nil))
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"reason":"handover"`) {
		t.Fatalf("update during handover startup = %d %s", rec.Code, rec.Body)
	}
	releasePrompt()
	if err := <-handoverResult; err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Second, "handover update is staged", func() bool {
		view := sp.pendingUpdateView()
		return view != nil && view.DownloadState == "ready"
	})
	select {
	case <-restarted:
		t.Fatal("cutover interrupted the handover")
	default:
	}
	sp.mu.Lock()
	sp.clearActiveHandover()
	sp.handover = nil
	sp.notifyPendingUpdateWakeLocked()
	sp.mu.Unlock()
	select {
	case <-restarted:
	case <-ctx.Done():
		t.Fatal("cutover did not run after the handover completed")
	}
}

func TestHubCutoverFlushFailureLeavesExecutableAndQueue(t *testing.T) {
	saveUpdateHooks(t)
	srv, sp, _, _ := newRouterAckTestEnv(t, "claude", "working", "", false)
	_, exe, _, release := newTestReleaseFixture(t, "v0.4.3", "v0.4.4", nil, nil)
	version, releaseRepoURL = "v0.4.3", release.URL
	executablePath = func() (string, error) { return exe, nil }
	execUpdated = func(string) { t.Error("exec on failed SQLite checkpoint") }
	sp.flushSaveFn = func(*sql.DB, *State, []string, *flushCache) (map[string]string, error) {
		return nil, errors.New("test SQLite write failure")
	}
	trigger := sp.Ingest("chat", mainThread, "you", "keep this queued", "", "", "")
	rec := httptest.NewRecorder()
	srv.selfUpdate(rec, httptest.NewRequest(http.MethodPost, "/api/update", nil))
	current, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusBadGateway || !strings.Contains(string(current), "v0.4.3") ||
		sp.isHubUpdating() || trigger.Status != "queued" {
		t.Fatalf("bad recovery after flush failure: status=%d binary=%q updating=%v trigger=%+v",
			rec.Code, current, sp.isHubUpdating(), trigger)
	}
}
