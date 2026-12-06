package collie

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newSuperLockSplitTestEnv(t *testing.T) (*Server, *Super, *PeerManager) {
	t.Helper()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	srv := &Server{home: dir, dataDir: dir}
	sp := &Super{
		s:    srv,
		db:   db,
		dir:  dir,
		st:   defaultState(dir),
		subs: map[chan struct{}]bool{},
	}
	pm := newPeerManager(sp, db, nil)
	sp.peers = pm
	srv.sup = sp
	return srv, sp, pm
}

func testPeerRecord(id, hubID, name, status string, lastOK int64) *Peer {
	return &Peer{
		ID:           id,
		HubID:        hubID,
		Name:         name,
		Addrs:        []string{"http://192.0.2.10:7788"},
		Mode:         "advise",
		Status:       status,
		LinkMode:     peerLinkDirect,
		ProtocolVer:  peerProtocolVer,
		LastOKAt:     lastOK,
		LastActiveAt: lastOK,
		CreatedAt:    lastOK,
		UpdatedAt:    lastOK,
	}
}

func TestFlushReleasesSuperLockDuringDBWrite(t *testing.T) {
	t.Parallel()
	srv, sp, _ := newSuperLockSplitTestEnv(t)

	// Warm peers cache so superStateWithLive won't contend on SQLite either.
	_ = sp.peers.Summary()

	entered := make(chan struct{})
	release := make(chan struct{})
	sp.flushSaveFn = func(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) {
		close(entered)
		<-release
		return saveStateCachedWithSearchDelta(db, st, deletedTimers, cache)
	}

	sp.mu.Lock()
	sp.addEntryLocked("collie", mainThread, "hello before flush", "", "")
	sp.mu.Unlock()

	flushDone := make(chan struct{})
	go func() {
		defer close(flushDone)
		sp.flush()
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for flush to reach DB write phase")
	}

	// While flush is blocked inside DB write, Super.mu and superStateWithLive
	// must stay completely unblocked.
	lockDone := make(chan struct{})
	go func() {
		sp.mu.Lock()
		_ = len(sp.st.Entries)
		sp.mu.Unlock()
		close(lockDone)
	}()
	select {
	case <-lockDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Super.mu remained blocked while flush was inside DB write")
	}

	viewDone := make(chan superView, 1)
	go func() {
		viewDone <- srv.superStateWithLive(nil)
	}()
	select {
	case v := <-viewDone:
		if len(v.Entries) != 1 || v.Entries[0].Text != "hello before flush" {
			t.Fatalf("unexpected superStateWithLive entries during flush: %+v", v.Entries)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("superStateWithLive blocked while flush was inside DB write")
	}

	close(release)
	select {
	case <-flushDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for flush completion")
	}

	sp.mu.Lock()
	dirty := sp.dirty
	sp.mu.Unlock()
	if dirty {
		t.Fatal("expected sp.dirty=false after uncontested flush commit")
	}
	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if len(reloaded.Entries) != 1 || reloaded.Entries[0].Text != "hello before flush" {
		t.Fatalf("reloaded entries = %+v, want persisted entry", reloaded.Entries)
	}
}

func TestFlushDirtyGenPreservesConcurrentWritesAndSkipsPrematureTrim(t *testing.T) {
	t.Parallel()
	_, sp, _ := newSuperLockSplitTestEnv(t)

	now := time.Now().Truncate(time.Second)
	// Seed 605 entries (>600 trim threshold) plus two timers in SQLite so we
	// verify both dirtyGen preservation, skipped trim, and deletedTimers prefix draining.
	sp.mu.Lock()
	for i := 1; i <= 605; i++ {
		sp.st.Entries = append(sp.st.Entries, &Entry{
			ID:     sp.st.nextID("e"),
			Role:   "user",
			Thread: mainThread,
			Text:   fmt.Sprintf("msg-%03d", i),
			At:     now.Add(time.Duration(i) * time.Second),
		})
	}
	sp.st.Timers = []*Timer{
		{ID: "m_early", Spec: "daily 09:00", Thread: mainThread, Text: "early", NextRun: now, Enabled: true},
		{ID: "m_late", Spec: "daily 10:00", Thread: mainThread, Text: "late", NextRun: now, Enabled: true},
	}
	sp.changedLocked()
	sp.mu.Unlock()

	// Persist both timers first so deleting them can be verified in SQLite.
	sp.flush()

	// Now re-seed >600 entries in memory, mark m_early deleted, and pause mid-flush.
	sp.mu.Lock()
	sp.st.Entries = nil
	for i := 1; i <= 605; i++ {
		sp.st.Entries = append(sp.st.Entries, &Entry{
			ID:     fmt.Sprintf("e%d", 1000+i),
			Role:   "user",
			Thread: mainThread,
			Text:   fmt.Sprintf("batch-%03d", i),
			At:     now.Add(time.Duration(i) * time.Second),
		})
	}
	sp.st.Timers = []*Timer{
		{ID: "m_late", Spec: "daily 10:00", Thread: mainThread, Text: "late", NextRun: now, Enabled: true},
	}
	sp.deletedTimers = []string{"m_early"}
	sp.changedLocked()
	sp.mu.Unlock()

	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	sp.flushSaveFn = func(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return saveStateCachedWithSearchDelta(db, st, deletedTimers, cache)
	}

	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		sp.flush()
	}()

	<-entered

	// Concurrent writes arrive while flush #1 is committing snapshot #1.
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e1606", Role: "collie", Thread: mainThread, Text: "concurrent-1", At: now.Add(700 * time.Second)},
		&Entry{ID: "e1607", Role: "collie", Thread: mainThread, Text: "concurrent-2", At: now.Add(701 * time.Second)},
	)
	sp.st.Timers = nil
	sp.deletedTimers = append(sp.deletedTimers, "m_late")
	sp.changedLocked()
	sp.mu.Unlock()

	close(release)
	<-done1

	sp.mu.Lock()
	dirtyAfterFirst := sp.dirty
	entriesAfterFirst := len(sp.st.Entries)
	deletedAfterFirst := append([]string(nil), sp.deletedTimers...)
	sp.mu.Unlock()

	if !dirtyAfterFirst {
		t.Fatal("sp.dirty must stay true when concurrent writes bumped dirtyGen during flush")
	}
	if entriesAfterFirst != 607 {
		t.Fatalf("entries len after contested flush = %d, want 607 (must skip trim until clean)", entriesAfterFirst)
	}
	if len(deletedAfterFirst) != 1 || deletedAfterFirst[0] != "m_late" {
		t.Fatalf("deletedTimers after contested flush = %v, want [m_late]", deletedAfterFirst)
	}

	// Second flush persists the concurrent writes, drains m_late, trims to 600, and clears dirty.
	sp.flush()

	sp.mu.Lock()
	dirtyAfterSecond := sp.dirty
	entriesAfterSecond := len(sp.st.Entries)
	deletedAfterSecond := append([]string(nil), sp.deletedTimers...)
	sp.mu.Unlock()

	if dirtyAfterSecond {
		t.Fatal("sp.dirty should be false after second clean flush")
	}
	if entriesAfterSecond != 600 {
		t.Fatalf("entries len after clean flush trim = %d, want 600", entriesAfterSecond)
	}
	if len(deletedAfterSecond) != 0 {
		t.Fatalf("deletedTimers after clean flush = %v, want empty", deletedAfterSecond)
	}

	// Verify both concurrent entries reached SQLite and both deleted timers are gone.
	if e := loadEntryByID(sp.db, "e1607"); e == nil || e.Text != "concurrent-2" {
		t.Fatalf("loadEntryByID(e1607) = %+v, want concurrent-2", e)
	}
	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if len(reloaded.Timers) != 0 {
		t.Fatalf("reloaded timers = %+v, want empty after deleting m_early and m_late", reloaded.Timers)
	}
}

func TestFlushPreservesDirectDirtyMutationDuringInFlightWrite(t *testing.T) {
	t.Parallel()
	_, sp, _ := newSuperLockSplitTestEnv(t)

	now := time.Now().Truncate(time.Second)
	sp.mu.Lock()
	sp.st.Workers["wk1"] = &Worker{
		Name:      "wk1",
		Kind:      "claude",
		Status:    "working",
		Session:   "sess-1",
		CreatedAt: now,
	}
	sp.changedLocked()
	sp.mu.Unlock()

	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	sp.flushSaveFn = func(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return saveStateCachedWithSearchDelta(db, st, deletedTimers, cache)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		sp.flush()
	}()
	<-entered

	// Mirror super_loop.go direct sp.dirty = true (without sp.changedLocked()).
	idleAt := now.Add(5 * time.Second)
	sp.mu.Lock()
	sp.st.Workers["wk1"].Session = "sess-2"
	sp.st.Workers["wk1"].IdleSince = &idleAt
	sp.dirty = true
	sp.mu.Unlock()

	close(release)
	<-done

	sp.mu.Lock()
	dirtyAfterFirst := sp.dirty
	sp.mu.Unlock()
	if !dirtyAfterFirst {
		t.Fatal("sp.dirty must stay true when direct dirty mutation changed worker Session/IdleSince mid-flush")
	}

	sp.flush()
	sp.mu.Lock()
	dirtyAfterSecond := sp.dirty
	sp.mu.Unlock()
	if dirtyAfterSecond {
		t.Fatal("sp.dirty should be false after second flush")
	}

	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	w := reloaded.Workers["wk1"]
	if w == nil || w.Session != "sess-2" || w.IdleSince == nil || !w.IdleSince.Equal(idleAt) {
		t.Fatalf("reloaded worker = %+v, want Session=sess-2 IdleSince=%v", w, idleAt)
	}
}

func TestFlushSerializesConcurrentFlushesAndPreservesOrder(t *testing.T) {
	t.Parallel()
	_, sp, _ := newSuperLockSplitTestEnv(t)

	sp.mu.Lock()
	sp.st.Seq = 10
	sp.st.Entries = append(sp.st.Entries, &Entry{ID: "e10", Role: "user", Thread: mainThread, Text: "v10", At: time.Now()})
	sp.changedLocked()
	sp.mu.Unlock()

	firstEntered := make(chan struct{})
	firstRelease := make(chan struct{})
	secondEntered := make(chan struct{})
	secondRelease := make(chan struct{})

	var (
		inFlight   atomic.Int32
		maxOverlap atomic.Int32
		seqMu      sync.Mutex
		savedSeqs  []int
		callNum    atomic.Int32
	)
	sp.flushSaveFn = func(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) {
		cur := inFlight.Add(1)
		for {
			prev := maxOverlap.Load()
			if cur <= prev || maxOverlap.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)

		n := callNum.Add(1)
		switch n {
		case 1:
			close(firstEntered)
			<-firstRelease
		case 2:
			close(secondEntered)
			<-secondRelease
		}
		delta, err := saveStateCachedWithSearchDelta(db, st, deletedTimers, cache)
		seqMu.Lock()
		savedSeqs = append(savedSeqs, st.Seq)
		seqMu.Unlock()
		return delta, err
	}

	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		sp.flush()
	}()
	<-firstEntered

	// Mutate to Seq=20 and launch a concurrent flush(). flushMu must serialize
	// flush #2 strictly behind flush #1 so flush #2 neither overlaps nor gets
	// overwritten by flush #1.
	sp.mu.Lock()
	sp.st.Seq = 20
	sp.st.Entries = append(sp.st.Entries, &Entry{ID: "e20", Role: "collie", Thread: mainThread, Text: "v20", At: time.Now()})
	sp.changedLocked()
	sp.mu.Unlock()

	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		sp.flush()
	}()

	select {
	case <-secondEntered:
		t.Fatal("second flush entered DB write while first flush was still running")
	case <-time.After(40 * time.Millisecond):
	}

	close(firstRelease)
	<-done1

	select {
	case <-secondEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("second flush did not start after first flush released flushMu")
	}
	close(secondRelease)
	<-done2

	if got := maxOverlap.Load(); got != 1 {
		t.Fatalf("max concurrent DB writes = %d, want 1", got)
	}
	seqMu.Lock()
	gotSeqs := append([]int(nil), savedSeqs...)
	seqMu.Unlock()
	if len(gotSeqs) != 2 || gotSeqs[0] != 10 || gotSeqs[1] != 20 {
		t.Fatalf("saved seq order = %v, want [10 20]", gotSeqs)
	}

	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if reloaded.Seq != 20 || loadEntryByID(sp.db, "e20") == nil {
		t.Fatalf("expected Seq=20 and e20 persisted in SQLite, got Seq=%d", reloaded.Seq)
	}
}

func TestFlushErrorKeepsDirtyAndDeletedTimers(t *testing.T) {
	t.Parallel()
	_, sp, _ := newSuperLockSplitTestEnv(t)

	now := time.Now().Truncate(time.Second)
	sp.mu.Lock()
	sp.st.Timers = []*Timer{{ID: "m1", Spec: "daily 09:00", Thread: mainThread, Text: "t1", NextRun: now, Enabled: true}}
	sp.changedLocked()
	sp.mu.Unlock()
	sp.flush()

	sp.mu.Lock()
	sp.st.Timers = nil
	sp.deletedTimers = []string{"m1"}
	sp.changedLocked()
	sp.flushSaveFn = func(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) {
		return nil, errors.New("injected disk busy")
	}
	sp.mu.Unlock()

	sp.flush()

	sp.mu.Lock()
	if !sp.dirty {
		sp.mu.Unlock()
		t.Fatal("sp.dirty must remain true after failed flush")
	}
	if len(sp.deletedTimers) != 1 || sp.deletedTimers[0] != "m1" {
		got := append([]string(nil), sp.deletedTimers...)
		sp.mu.Unlock()
		t.Fatalf("deletedTimers after failed flush = %v, want [m1]", got)
	}
	sp.flushSaveFn = nil
	sp.mu.Unlock()

	sp.flush()

	sp.mu.Lock()
	dirty := sp.dirty
	del := append([]string(nil), sp.deletedTimers...)
	sp.mu.Unlock()
	if dirty || len(del) != 0 {
		t.Fatalf("after retry flush: dirty=%v deletedTimers=%v, want false []", dirty, del)
	}
	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if len(reloaded.Timers) != 0 {
		t.Fatalf("expected timer m1 deleted on retry flush, got %+v", reloaded.Timers)
	}
}

func TestFlushDeepSnapshotAndConcurrentRace(t *testing.T) {
	t.Parallel()
	_, sp, _ := newSuperLockSplitTestEnv(t)

	now := time.Now().Truncate(time.Second)
	run := [2]string{"sonnet", "high"}
	idle := now
	lastRun := now

	sp.mu.Lock()
	sp.st.Triggers = []*Trigger{{
		ID: "t1", Source: "chat", Thread: mainThread, Text: "seed", At: now, Status: "queued",
		Targets: []string{"collie"},
	}}
	sp.st.Threads[mainThread] = &Thread{
		ID: mainThread, Title: "main", LastAt: now,
		Subscribers: []string{"w1"},
		Triggers:    []string{"t1"},
	}
	sp.st.Workers["w1"] = &Worker{
		Name: "w1", Kind: "claude", Status: "working", CreatedAt: now,
		WorkspaceHistory: []string{"ws-0"},
		Run:              &run,
		IdleSince:        &idle,
		Topic:            "lock-split",
	}
	sp.st.Entries = []*Entry{{
		ID: "e1", Role: "collie", Thread: mainThread, Text: "initial /tmp/a.go", At: now,
		Re:            &Quote{Entry: "e0", Who: "你", Text: "q"},
		Options:       []string{"optA", "optB"},
		SwitchOptions: []RouterSwitchOption{{Label: "S", Kind: "claude", Model: "m1"}},
		Pick:          &DecisionPick{State: "picked", Text: "optA", At: now},
		Files:         []string{"/tmp/a.go"},
		Topic:         "lock-split",
	}}
	sp.st.Dismissed["e0"] = true
	sp.st.Pinned = []string{"e1"}
	sp.st.PendingIDs = []string{"e1"}
	runEnd := now
	sp.st.Timers = []*Timer{{
		ID: "m1", Spec: "daily 09:00", Thread: mainThread, Text: "ping",
		NextRun: now, LastRun: &lastRun, Enabled: true, FireCount: 1,
		Runs: []TimerRun{{TriggerID: "t1", FiredAt: now, EndedAt: &runEnd, Status: timerRunStatusRunning, Summary: "init"}},
	}}
	sp.st.Policies = []Policy{{Source: "webhook:github", Action: "candidate", Allow: []string{"alice"}}}
	sp.st.Settings.RouterArgs = []string{"--fast"}
	sp.st.Settings.EngineOverrides = map[string]EngineLaunchOverride{
		"claude": {Command: "custom-claude", Args: []string{"-v"}, Env: map[string]string{"A": "1"}},
	}
	sp.st.Settings.MorningBrief = &RoutineConfig{Enabled: true, At: "09:00"}
	sp.changedLocked()
	sp.mu.Unlock()

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// Mutator goroutine aggressively mutates every nested slice, map, and pointer
	// in-place under sp.mu to prove cloneStateForFlush has zero shared aliasing.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 80; i++ {
			ts := now.Add(time.Duration(i+1) * time.Second)
			sp.mu.Lock()
			sp.st.Seq++
			sp.st.Triggers[0].Targets[0] = fmt.Sprintf("tgt-%d", i)
			sp.st.Threads[mainThread].Subscribers[0] = fmt.Sprintf("sub-%d", i)
			sp.st.Threads[mainThread].Triggers[0] = fmt.Sprintf("t%d", i)
			w := sp.st.Workers["w1"]
			w.Status = fmt.Sprintf("working-%d", i%3)
			w.WorkspaceHistory[0] = fmt.Sprintf("ws-%d", i)
			w.Run[0] = fmt.Sprintf("model-%d", i)
			*w.IdleSince = ts
			e := sp.st.Entries[0]
			e.Text = fmt.Sprintf("updated-%d /tmp/a.go", i)
			e.Re.Text = fmt.Sprintf("q-%d", i)
			e.Options[0] = fmt.Sprintf("opt-%d", i)
			e.SwitchOptions[0].Model = fmt.Sprintf("sw-%d", i)
			e.Pick.Text = fmt.Sprintf("pick-%d", i)
			e.Files[0] = fmt.Sprintf("/tmp/f%d.go", i)
			sp.st.Dismissed[fmt.Sprintf("d%d", i%8)] = i%2 == 0
			sp.st.Pinned[0] = fmt.Sprintf("e%d", i%4+1)
			sp.st.PendingIDs[0] = fmt.Sprintf("e%d", i%4+1)
			*sp.st.Timers[0].LastRun = ts
			sp.st.Timers[0].FireCount = i + 1
			sp.st.Timers[0].Runs[0].Status = timerRunStatusReplied
			sp.st.Timers[0].Runs[0].Summary = fmt.Sprintf("run-%d", i)
			*sp.st.Timers[0].Runs[0].EndedAt = ts
			sp.st.Policies[0].Allow[0] = fmt.Sprintf("u-%d", i)
			sp.st.Settings.RouterArgs[0] = fmt.Sprintf("--arg-%d", i)
			ov := sp.st.Settings.EngineOverrides["claude"]
			ov.Args[0] = fmt.Sprintf("-a%d", i)
			ov.Env["A"] = fmt.Sprintf("%d", i)
			sp.st.Settings.EngineOverrides["claude"] = ov
			sp.st.Settings.MorningBrief.At = fmt.Sprintf("09:%02d", i%60)
			sp.changedLocked()
			sp.mu.Unlock()
		}
		close(stop)
	}()

	// Concurrent flushers exercising flushMu serialization + deep snapshot reads.
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				sp.flush()
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
	}

	wg.Wait()
	sp.flush()

	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState after concurrent race stress: %v", err)
	}
	if reloaded.Seq < 80 || len(reloaded.Entries) == 0 || reloaded.Workers["w1"] == nil {
		t.Fatalf("unexpected reloaded state after race stress: seq=%d entries=%d workers=%v",
			reloaded.Seq, len(reloaded.Entries), reloaded.Workers)
	}
}

func TestFlushConcurrentWithSearchSyncAndSuperState(t *testing.T) {
	t.Parallel()
	srv, sp, _ := newSuperLockSplitTestEnv(t)

	now := time.Now().Truncate(time.Second)
	sp.mu.Lock()
	sp.st.Workers["w1"] = &Worker{
		Name: "w1", Kind: "claude", Status: "working", CreatedAt: now, Topic: "search-sync",
	}
	sp.addEntryReplyLocked("collie", mainThread, "seed message /tmp/seed.go", "", "", &Quote{Entry: "e0", Who: "你", Text: "q"}, []string{"go"}, false, "/tmp/seed.go")
	sp.mu.Unlock()

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// Realistic production-style mutations (append entries + COW topic/pick updates
	// + worker updates) running concurrently with flush, syncPendingSearchDocs
	// (which shares sp.saved.search under sp.mu), and superStateWithLive.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 60; i++ {
			sp.mu.Lock()
			e := sp.addEntryLocked("collie", mainThread, fmt.Sprintf("msg-%d /tmp/doc%d.md", i, i), "", "")
			cp := *e
			cp.Topic = fmt.Sprintf("topic-%d", i%5)
			sp.st.Entries[len(sp.st.Entries)-1] = &cp
			sp.st.Workers["w1"].Status = fmt.Sprintf("working-%d", i%3)
			sp.changedLocked()
			sp.mu.Unlock()
		}
		close(stop)
	}()

	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				sp.flush()
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			sp.syncPendingSearchDocs()
			select {
			case <-stop:
				return
			default:
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			_ = srv.superStateWithLive(nil)
			select {
			case <-stop:
				return
			default:
			}
		}
	}()

	wg.Wait()
	sp.flush()
	sp.syncPendingSearchDocs()

	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if len(reloaded.Entries) < 61 {
		t.Fatalf("reloaded entries = %d, want >= 61", len(reloaded.Entries))
	}
}

func TestPeerSummaryCacheHitInvalidationAndTTL(t *testing.T) {
	t.Parallel()
	_, sp, pm := newSuperLockSplitTestEnv(t)

	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	pm.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	pm.summaryTTL = 5 * time.Second
	setClock := func(ts time.Time) {
		clockMu.Lock()
		curTime = ts
		clockMu.Unlock()
	}

	// 1. Seed one active peer via savePeer and populate Summary cache.
	if err := pm.savePeer(testPeerRecord("p1", "hub_p1", "Alice", "active", curTime.Unix())); err != nil {
		t.Fatalf("savePeer: %v", err)
	}
	s1 := pm.Summary()
	if s1.Total != 1 || s1.Active != 1 || s1.Online != 1 || s1.Paused != 0 || !s1.Enabled {
		t.Fatalf("initial Summary = %+v, want Total=1 Active=1 Online=1 Enabled=true", s1)
	}

	// 2. Directly mutate SQLite bypassing PeerManager: within TTL, Summary must
	// serve the cached snapshot without touching SQLite (even while SQLite's
	// single connection is held by an open transaction!).
	if _, err := sp.db.Exec(`UPDATE peers SET status='paused' WHERE id='p1'`); err != nil {
		t.Fatalf("raw SQL update: %v", err)
	}
	setClock(curTime.Add(1 * time.Second))

	tx, err := sp.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin: %v", err)
	}
	cachedDone := make(chan PeersSummary, 1)
	go func() {
		cachedDone <- pm.Summary()
	}()
	select {
	case sCached := <-cachedDone:
		if sCached.Active != 1 || sCached.Paused != 0 {
			_ = tx.Rollback()
			t.Fatalf("expected cached Active=1 Paused=0 within TTL, got %+v", sCached)
		}
	case <-time.After(500 * time.Millisecond):
		_ = tx.Rollback()
		t.Fatal("warm-cache PeerManager.Summary blocked on busy SQLite connection")
	}
	_ = tx.Rollback()

	// 3. Invalidation via UpdateSettings immediately refreshes without waiting for TTL.
	off := false
	if _, _, err := pm.UpdateSettings(&off, nil); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	sAfterToggle := pm.Summary()
	if sAfterToggle.Enabled || sAfterToggle.Paused != 1 || sAfterToggle.Active != 0 {
		t.Fatalf("Summary after UpdateSettings = %+v, want Enabled=false Paused=1 Active=0", sAfterToggle)
	}

	// 4. Invalidation via UpdatePeer.
	activeStatus := "active"
	if _, _, _, err := pm.UpdatePeer(context.Background(), "p1", nil, nil, &activeStatus, nil); err != nil {
		t.Fatalf("UpdatePeer: %v", err)
	}
	if s := pm.Summary(); s.Active != 1 || s.Paused != 0 {
		t.Fatalf("Summary after UpdatePeer(active) = %+v, want Active=1 Paused=0", s)
	}

	// 5. Invalidation via HandleRemoteRevoke.
	p1, err := pm.GetPeer("p1")
	if err != nil || p1 == nil {
		t.Fatalf("GetPeer(p1): %v, %v", p1, err)
	}
	if err := pm.HandleRemoteRevoke(p1, "revoked"); err != nil {
		t.Fatalf("HandleRemoteRevoke: %v", err)
	}
	if s := pm.Summary(); s.Revoked != 1 || s.Active != 0 {
		t.Fatalf("Summary after HandleRemoteRevoke = %+v, want Revoked=1 Active=0", s)
	}

	// 6. Invalidation via RevokePeer (deletes row).
	if _, _, err := pm.RevokePeer(context.Background(), "p1", false); err != nil {
		t.Fatalf("RevokePeer: %v", err)
	}
	if s := pm.Summary(); s.Total != 0 || s.Revoked != 0 {
		t.Fatalf("Summary after RevokePeer = %+v, want Total=0 Revoked=0", s)
	}

	// 7. Invalidation via savePeer & ReloadAfterImport.
	if err := pm.savePeer(testPeerRecord("p2", "hub_p2", "Bob", "active", curTime.Unix())); err != nil {
		t.Fatalf("savePeer p2: %v", err)
	}
	if s := pm.Summary(); s.Total != 1 || s.Active != 1 {
		t.Fatalf("Summary after savePeer p2 = %+v, want Total=1 Active=1", s)
	}
	if _, err := sp.db.Exec(
		`INSERT INTO peers(id, hub_id, name, addrs, mode, status, link_mode, inbound_hash, protocol_ver, last_ok_at, last_active_at, created_at, updated_at)
		 VALUES('p3','hub_p3','Carol','[]','advise','active','direct','',2,?,?,?,?)`,
		curTime.Unix(), curTime.Unix(), curTime.Unix(), curTime.Unix(),
	); err != nil {
		t.Fatalf("raw SQL insert p3: %v", err)
	}
	// Still cached until ReloadAfterImport invalidates.
	if s := pm.Summary(); s.Total != 1 {
		t.Fatalf("Summary before ReloadAfterImport = %+v, want cached Total=1", s)
	}
	pm.ReloadAfterImport()
	if s := pm.Summary(); s.Total != 2 || s.Active != 2 {
		t.Fatalf("Summary after ReloadAfterImport = %+v, want Total=2 Active=2", s)
	}

	// 8. TTL expiry picks up raw SQL mutation automatically once TTL elapses.
	if _, err := sp.db.Exec(`UPDATE peers SET status='paused' WHERE id='p3'`); err != nil {
		t.Fatalf("raw SQL pause p3: %v", err)
	}
	setClock(curTime.Add(4 * time.Second))
	if s := pm.Summary(); s.Active != 2 || s.Paused != 0 {
		t.Fatalf("Summary at +4s (before 5s TTL) = %+v, want cached Active=2", s)
	}
	setClock(curTime.Add(2 * time.Second)) // total +6s past cachedAt
	if s := pm.Summary(); s.Active != 1 || s.Paused != 1 {
		t.Fatalf("Summary after 5s TTL expiry = %+v, want Active=1 Paused=1", s)
	}

	// 9. Clock moving backwards invalidates safely instead of pinning stale cache.
	if _, err := sp.db.Exec(`UPDATE peers SET status='active' WHERE id='p3'`); err != nil {
		t.Fatalf("raw SQL reactivate p3: %v", err)
	}
	setClock(curTime.Add(-10 * time.Second))
	if s := pm.Summary(); s.Active != 2 || s.Paused != 0 {
		t.Fatalf("Summary after clock jump backwards = %+v, want refreshed Active=2", s)
	}
}

func TestPeerSummaryStaleInFlightAndConcurrentRace(t *testing.T) {
	t.Parallel()
	srv, sp, pm := newSuperLockSplitTestEnv(t)

	now := time.Now().Unix()
	if err := pm.savePeer(testPeerRecord("p1", "hub_p1", "Alice", "active", now)); err != nil {
		t.Fatalf("savePeer: %v", err)
	}
	pm.invalidateSummaryCache()

	// Hold the single SQLite connection so a cold Summary() blocks inside ListPeers().
	tx, err := sp.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin: %v", err)
	}
	sumCh := make(chan PeersSummary, 1)
	go func() {
		sumCh <- pm.Summary()
	}()

	// Give the goroutine a moment to pass the initial cache check and block on ListPeers().
	time.Sleep(25 * time.Millisecond)

	// Invalidate while Summary() is in-flight; the in-flight call must NOT cache its result.
	pm.mu.Lock()
	pm.enabled = false
	pm.invalidateSummaryCacheLocked()
	pm.mu.Unlock()

	_ = tx.Rollback()

	got := <-sumCh
	if got.Enabled {
		t.Fatalf("expected fresh Enabled=false after in-flight mutation, got %+v", got)
	}
	pm.mu.Lock()
	cached := pm.summaryCached
	pm.mu.Unlock()
	if cached {
		t.Fatal("stale in-flight Summary() must not populate summaryCache after generation bump")
	}

	// Concurrent stress under -race across Summary, mutations, and superStateWithLive.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			en := i%2 == 0
			_, _, _ = pm.UpdateSettings(&en, nil)
			_ = pm.savePeer(testPeerRecord("p1", "hub_p1", "Alice", "active", time.Now().Unix()))
			pm.notifyChanged()
		}
		close(stop)
	}()
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				_ = pm.Summary()
				_ = srv.superStateWithLive(nil)
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
	}
	wg.Wait()
}

func TestSuperStateWithLiveDoesNotHoldSuperLockDuringPeersSummary(t *testing.T) {
	t.Parallel()
	srv, sp, pm := newSuperLockSplitTestEnv(t)

	if err := pm.savePeer(testPeerRecord("p1", "hub_p1", "Alice", "active", time.Now().Unix())); err != nil {
		t.Fatalf("savePeer: %v", err)
	}
	pm.invalidateSummaryCache()

	// Hold the single SQLite connection (simulating a WAL checkpoint or FTS5 backfill).
	tx, err := sp.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin: %v", err)
	}

	// Cold superStateWithLive waits on sp.peers.Summary() -> SQLite SELECT,
	// but MUST NOT hold sp.mu while waiting.
	viewCh := make(chan superView, 1)
	go func() {
		viewCh <- srv.superStateWithLive(nil)
	}()

	time.Sleep(25 * time.Millisecond)

	lockOK := make(chan struct{})
	go func() {
		sp.mu.Lock()
		sp.addEntryLocked("user", mainThread, "concurrent while peers summary waits", "", "")
		sp.mu.Unlock()
		close(lockOK)
	}()
	select {
	case <-lockOK:
	case <-time.After(500 * time.Millisecond):
		_ = tx.Rollback()
		t.Fatal("Super.mu was blocked while superStateWithLive waited on sp.peers.Summary()")
	}

	_ = tx.Rollback()

	select {
	case v := <-viewCh:
		if v.PeersSummary == nil || v.PeersSummary.Total != 1 || v.PeersSummary.Active != 1 {
			t.Fatalf("cold superStateWithLive PeersSummary = %+v, want Total=1 Active=1", v.PeersSummary)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for superStateWithLive after SQLite tx released")
	}

	// Now that peers summary cache is warm, superStateWithLive must complete
	// immediately even while SQLite's single connection is blocked again.
	tx2, err := sp.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin #2: %v", err)
	}
	defer tx2.Rollback()

	warmCh := make(chan superView, 1)
	go func() {
		warmCh <- srv.superStateWithLive(nil)
	}()
	select {
	case v := <-warmCh:
		if v.PeersSummary == nil || v.PeersSummary.Total != 1 {
			t.Fatalf("warm superStateWithLive PeersSummary = %+v, want Total=1", v.PeersSummary)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("warm-cache superStateWithLive blocked while SQLite connection was busy")
	}
}
