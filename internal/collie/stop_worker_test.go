package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func callSuperStop(t *testing.T, srv *Server, worker string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"worker": worker})
	req := httptest.NewRequest(http.MethodPost, "/api/super/stop", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.superStop(rec, req)
	return rec
}

func TestStopWorkerFailedSuppressesRecoveryAndFalseAlert(t *testing.T) {
	t.Parallel()
	// Simulate a failed Antigravity worker whose bare shell pane is still reported
	// by herdr (agent=nil, status=unknown) even after workspace.close fails/lags.
	node := &gcMockNode{
		panes: []gcMockPane{
			{
				name:   "wk-failed",
				paneID: "w10:p1",
				wsID:   "w10",
				kind:   "", // agent died, bare shell left
				status: "unknown",
				cwd:    "/tmp/work",
				screen: "Error: antigravity exited unexpectedly\n$ ",
			},
		},
		onClose: func(wsID string) (bool, error) {
			// Simulate workspace.close leaving the pane visible in herdr (e.g. error/lag/restore).
			return false, &HerdrError{Code: "busy", Message: "temporary error"}
		},
	}
	srv, sp := newWorkerGCTestEnv(t, node, nil)
	old := time.Now().Add(-5 * time.Minute)

	sp.mu.Lock()
	sp.st.Settings.Paused = true
	sp.st.Workers["wk-failed"] = &Worker{
		Name:          "wk-failed",
		Kind:          "antigravity",
		Cwd:           "/tmp/work",
		Task:          "investigate issue",
		Thread:        mainThread,
		PaneID:        "w10:p1",
		WorkspaceID:   "w10",
		CreatedBy:     routerName,
		CreatedAt:     old,
		Status:        "failed",
		Ended:         true,
		StartupFailed: true,
	}
	sp.threadLocked(mainThread).Subscribers = append(sp.threadLocked(mainThread).Subscribers, "wk-failed")
	sp.st.Triggers = append(sp.st.Triggers, &Trigger{
		ID:      "t-queued",
		Source:  "system",
		Thread:  mainThread,
		Text:    "follow up",
		Status:  "queued",
		Targets: []string{"wk-failed"},
	})
	sp.gc.recentCloseTTL = -1 // disable short in-memory TTL to prove Stopped + cleared PaneID hold permanently
	sp.mu.Unlock()

	rec := callSuperStop(t, srv, "wk-failed")
	if rec.Code != 200 {
		t.Fatalf("superStop status = %d, body = %s", rec.Code, rec.Body.String())
	}

	sp.mu.Lock()
	wk := sp.st.Workers["wk-failed"]
	if !wk.Stopped || !wk.Ended || wk.Status != "gone" || wk.PaneID != "" || wk.WorkspaceID != "" || wk.StartupFailed {
		sp.mu.Unlock()
		t.Fatalf("after stop: worker = %+v", wk)
	}
	if sp.st.Triggers[0].Status != "ignored" {
		sp.mu.Unlock()
		t.Fatalf("queued trigger should be ignored after stop, got %+v", sp.st.Triggers[0])
	}
	sp.mu.Unlock()

	// Run multiple ticks with the dead shell pane still visible in herdr and age noAgent past 30s.
	for i := 0; i < 3; i++ {
		sp.tick(context.Background())
		sp.mu.Lock()
		if _, hasNoAgent := sp.noAgent["wk-failed"]; hasNoAgent {
			sp.noAgent["wk-failed"] = time.Now().Add(-2 * time.Minute)
		}
		sp.mu.Unlock()
	}

	// Verify zero "is back" / "isn't running in its pane" triggers or error entries.
	sp.mu.Lock()
	for _, tr := range sp.st.Triggers {
		if strings.Contains(tr.Text, "is back") || strings.Contains(tr.Text, "isn't running in its pane") {
			sp.mu.Unlock()
			t.Fatalf("unexpected recovery/failure trigger after stop: %+v", tr)
		}
	}
	var stopEvents int
	for _, e := range sp.st.Entries {
		if e.Tone == "error" || strings.Contains(e.Text, "回来了") || strings.Contains(e.Text, "没有跑起来") {
			sp.mu.Unlock()
			t.Fatalf("unexpected recovery/error entry after stop: %+v", e)
		}
		if e.Ref == "wk-failed" && strings.Contains(e.Text, "已停止") {
			stopEvents++
		}
	}
	if stopEvents != 1 {
		sp.mu.Unlock()
		t.Fatalf("expected 1 stop event, got %d", stopEvents)
	}
	sp.mu.Unlock()

	// Repeat stop must be idempotent (no duplicate stop event).
	if rec2 := callSuperStop(t, srv, "wk-failed"); rec2.Code != 200 {
		t.Fatalf("repeat superStop status = %d", rec2.Code)
	}
	sp.mu.Lock()
	stopEvents = 0
	for _, e := range sp.st.Entries {
		if e.Ref == "wk-failed" && strings.Contains(e.Text, "已停止") {
			stopEvents++
		}
	}
	sp.mu.Unlock()
	if stopEvents != 1 {
		t.Fatalf("repeat stop should not duplicate event, got %d", stopEvents)
	}

	// Persist to SQLite and reload a fresh Super (simulating Hub restart with empty in-memory maps).
	sp.flush()
	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState failed: %v", err)
	}
	sp2 := &Super{
		s:           srv,
		db:          sp.db,
		dir:         sp.dir,
		bin:         "collie",
		st:          reloaded,
		subs:        map[chan struct{}]bool{},
		lastScreen:  map[string]screenMark{},
		transcripts: map[string]*transcript{},
		noAgent:     map[string]time.Time{},
		sayDedup:    map[string]sayReceipt{},
		gc: workerGCState{
			startedAt:      time.Now().Add(-10 * time.Minute),
			recentCloseTTL: -1,
		},
	}
	sp2.tick(context.Background())
	sp2.mu.Lock()
	wk2 := sp2.st.Workers["wk-failed"]
	if wk2 == nil || !wk2.Stopped || !wk2.Ended || wk2.Status != "gone" {
		sp2.mu.Unlock()
		t.Fatalf("after reload + tick: worker = %+v", wk2)
	}
	for _, tr := range sp2.st.Triggers {
		if strings.Contains(tr.Text, "is back") || strings.Contains(tr.Text, "isn't running in its pane") {
			sp2.mu.Unlock()
			t.Fatalf("unexpected trigger after reload + tick: %+v", tr)
		}
	}
	sp2.mu.Unlock()
}

func TestStopWorkerDoneWaitingAndRaces(t *testing.T) {
	t.Parallel()
	node := &gcMockNode{
		panes: []gcMockPane{
			{name: "wk-done", paneID: "w1:p1", wsID: "w1", kind: "claude", status: "done", cwd: "/tmp/a"},
			{name: "wk-wait", paneID: "w2:p1", wsID: "w2", kind: "codex", status: "waiting", cwd: "/tmp/b"},
			{name: "wk-unstopped", paneID: "w3:p1", wsID: "w3", kind: "claude", status: "idle", cwd: "/tmp/c"},
		},
		onClose: func(wsID string) (bool, error) {
			// Leave pane visible for wk-done / wk-wait to test strict suppression even on close failure.
			return false, nil
		},
	}
	srv, sp := newWorkerGCTestEnv(t, node, nil)
	old := time.Now().Add(-2 * time.Minute)

	sp.mu.Lock()
	sp.st.Settings.Paused = true
	sp.gc.recentCloseTTL = -1
	sp.st.Workers["wk-done"] = &Worker{
		Name: "wk-done", Kind: "claude", Cwd: "/tmp/a", Thread: mainThread,
		PaneID: "w1:p1", WorkspaceID: "w1", CreatedBy: routerName, CreatedAt: old,
		Status: "done", Ended: false,
	}
	sp.st.Workers["wk-wait"] = &Worker{
		Name: "wk-wait", Kind: "codex", Cwd: "/tmp/b", Thread: mainThread,
		PaneID: "w2:p1", WorkspaceID: "w2", CreatedBy: routerName, CreatedAt: old,
		Status: "waiting", Ended: false,
	}
	// Control: an UNSTOPPED worker that disappeared due to herdr restart must still recover cleanly.
	sp.st.Workers["wk-unstopped"] = &Worker{
		Name: "wk-unstopped", Kind: "claude", Cwd: "/tmp/c", Thread: mainThread,
		PaneID: "w3:p1", WorkspaceID: "w3", CreatedBy: routerName, CreatedAt: old,
		Status: "gone", Ended: true, Stopped: false,
	}
	sp.mu.Unlock()

	for _, name := range []string{"wk-done", "wk-wait"} {
		if rec := callSuperStop(t, srv, name); rec.Code != 200 {
			t.Fatalf("stop %s status = %d", name, rec.Code)
		}
	}

	// Simulate in-flight workerDead / workerSettled completing right after stop.
	sp.mu.Lock()
	wDone := sp.st.Workers["wk-done"]
	wWait := sp.st.Workers["wk-wait"]
	sp.mu.Unlock()
	sp.workerDead(context.Background(), wDone)
	sp.workerSettled(context.Background(), wWait, true, "blocked", old, false, false)
	sp.workerSettled(context.Background(), wWait, false, "idle", old, false, true)

	// Run tick: wk-done and wk-wait must stay stopped/gone, while wk-unstopped recovers.
	sp.tick(context.Background())

	sp.mu.Lock()
	defer sp.mu.Unlock()
	for _, name := range []string{"wk-done", "wk-wait"} {
		w := sp.st.Workers[name]
		if !w.Stopped || !w.Ended || w.Status != "gone" || w.PaneID != "" {
			t.Fatalf("%s drifted after stop+tick: %+v", name, w)
		}
	}
	if w := sp.st.Workers["wk-unstopped"]; w.Ended || w.Status != "idle" {
		t.Fatalf("control unstopped worker should recover on herdr pane restore, got %+v", w)
	}
	var recoveredUnstopped bool
	for _, tr := range sp.st.Triggers {
		if tr.From == "wk-done" || tr.From == "wk-wait" {
			t.Fatalf("stopped worker %s emitted unexpected trigger: %+v", tr.From, tr)
		}
		if tr.From == "wk-unstopped" && strings.Contains(tr.Text, "is back: herdr restored its pane") {
			recoveredUnstopped = true
		}
	}
	if !recoveredUnstopped {
		t.Fatalf("expected unstopped worker recovery trigger, got %+v", sp.st.Triggers)
	}
	for _, e := range sp.st.Entries {
		if (e.Ref == "wk-done" || e.Ref == "wk-wait") && (e.Tone == "error" || e.Tone == "blocked" || strings.Contains(e.Text, "回来了")) {
			t.Fatalf("stopped worker emitted unexpected entry: %+v", e)
		}
	}
}
