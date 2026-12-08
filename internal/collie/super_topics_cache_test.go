package collie

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"
)

func uncachedSuperTopics(st *State, now time.Time, cutStart int, pending []PendingItem, processingEntries map[string]bool) []SuperTopicView {
	fresh := &Super{st: st}
	return fresh.superTopicsLocked(now, cutStart, pending, processingEntries)
}

func makeTopicsCacheFixture(baseNow time.Time) (*Super, int) {
	st := &State{
		Workers: map[string]*Worker{
			"wk-alpha": {
				Name:        "wk-alpha",
				Kind:        "codex",
				Thread:      mainThread,
				Status:      "working",
				Topic:       "Alpha Work",
				OriginEntry: "e1",
				CreatedAt:   baseNow.Add(-2 * time.Hour),
			},
			"wk-beta": {
				Name:        "wk-beta",
				Kind:        "claude",
				Thread:      mainThread,
				Status:      "done",
				Ended:       true,
				EndedAt:     baseNow.Add(-30 * time.Minute),
				Topic:       "Beta Work",
				OriginEntry: "e4",
				CreatedAt:   baseNow.Add(-90 * time.Minute),
			},
		},
		Dismissed: map[string]bool{},
		Threads:   map[string]*Thread{mainThread: {ID: mainThread}},
	}

	entries := []*Entry{
		{ID: "e1", Role: "user", Thread: mainThread, Topic: "Alpha Work", Text: "Kick off alpha investigation", At: baseNow.Add(-3 * time.Hour)},
		{ID: "e2", Role: "collie", Thread: mainThread, Topic: "Alpha Work", Text: "Dispatched wk-alpha to inspect logs", At: baseNow.Add(-175 * time.Minute), Re: &Quote{Entry: "e1", Who: "you", Text: "Kick off alpha investigation"}},
		{ID: "e3", Role: "collie", Thread: mainThread, Topic: "Alpha Work", Text: "Alpha checkpoint ready for review", At: baseNow.Add(-170 * time.Minute), Re: &Quote{Entry: "e2", Who: "Collie", Worker: "wk-alpha", Text: "Dispatched wk-alpha"}, Options: []string{"Ship", "Hold"}},
		{ID: "e4", Role: "user", Thread: mainThread, Topic: "Beta Work", Text: "Audit beta query plan", At: baseNow.Add(-100 * time.Minute)},
		{ID: "e5", Role: "collie", Thread: mainThread, Topic: "Beta Work", Text: "Query plan audited by wk-beta", At: baseNow.Add(-95 * time.Minute), Re: &Quote{Entry: "e4", Who: "you", Text: "Audit beta query plan"}},
		{ID: "e6", Role: "collie", Thread: mainThread, Topic: "Beta Work", Text: "Beta summary posted", At: baseNow.Add(-90 * time.Minute), Re: &Quote{Entry: "e5", Who: "Collie", Text: "Query plan audited"}},
		{ID: "e7", Role: "user", Thread: mainThread, Text: "Untagged topic root", At: baseNow.Add(-80 * time.Minute)},
		{ID: "e8", Role: "collie", Thread: mainThread, Text: "Untagged reply one", At: baseNow.Add(-75 * time.Minute), Re: &Quote{Entry: "e7", Who: "you", Text: "Untagged topic root"}},
		{ID: "e9", Role: "collie", Thread: mainThread, Text: "Untagged reply two", At: baseNow.Add(-70 * time.Minute), Re: &Quote{Entry: "e8", Who: "Collie", Text: "Untagged reply one"}},
	}
	for i := 10; i <= 80; i++ {
		role := "user"
		if i%2 == 0 {
			role = "collie"
		}
		entries = append(entries, &Entry{
			ID:     fmt.Sprintf("e%d", i),
			Role:   role,
			Thread: mainThread,
			Text:   fmt.Sprintf("Filler message #%d", i),
			At:     baseNow.Add(-time.Duration(81-i) * time.Minute),
		})
	}
	st.Entries = entries
	st.Seq = 80

	sp := &Super{
		st:    st,
		subs:  map[chan struct{}]bool{},
		nowFn: func() time.Time { return baseNow },
	}
	cutStart := len(st.Entries) - 60 // 20
	return sp, cutStart
}

func TestSuperTopicsCacheHitAndInvalidation(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	sp, cutStart := makeTopicsCacheFixture(now)

	assertMatchesFresh := func(label string, got []SuperTopicView, curNow time.Time, curCut int, pend []PendingItem, proc map[string]bool) {
		t.Helper()
		want := uncachedSuperTopics(sp.st, curNow, curCut, pend, proc)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: cached topics mismatch\ngot:  %+v\nwant: %+v", label, got, want)
		}
	}

	// 1) Initial miss builds cache; 15 repeated calls hit cache and produce identical JSON.
	first := sp.superTopicsLocked(now, cutStart, nil, nil)
	if sp.topicsCache.builds != 1 {
		t.Fatalf("initial builds = %d, want 1", sp.topicsCache.builds)
	}
	assertMatchesFresh("initial", first, now, cutStart, nil, nil)
	wantJSON, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 15; i++ {
		var proc map[string]bool
		if i%3 == 1 {
			proc = map[string]bool{}
		} else if i%3 == 2 {
			proc = map[string]bool{"e1": false}
		}
		got := sp.superTopicsLocked(now, cutStart, nil, proc)
		if sp.topicsCache.builds != 1 {
			t.Fatalf("hit iteration %d unexpectedly rebuilt cache (builds=%d)", i, sp.topicsCache.builds)
		}
		gotJSON, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("iteration %d JSON drift:\ngot:  %s\nwant: %s", i, gotJSON, wantJSON)
		}
	}

	// 2) Unrelated entry/state mutations must NOT invalidate the topics cache.
	sp.st.Entries[2].Claps = 7
	sp.st.Entries[2].Downvoted = true
	sp.st.Entries[0].SilentAck = true
	sp.dirtyGen++
	got := sp.superTopicsLocked(now, cutStart, nil, nil)
	if sp.topicsCache.builds != 1 {
		t.Fatalf("unrelated metadata mutation rebuilt cache (builds=%d, want 1)", sp.topicsCache.builds)
	}
	assertMatchesFresh("unrelated metadata", got, now, cutStart, nil, nil)

	wantBuilds := uint64(1)
	expectRebuild := func(label string, curCut int, pend []PendingItem, proc map[string]bool) []SuperTopicView {
		t.Helper()
		wantBuilds++
		res := sp.superTopicsLocked(now, curCut, pend, proc)
		if sp.topicsCache.builds != wantBuilds {
			t.Fatalf("%s: builds = %d, want %d (stale cache hit)", label, sp.topicsCache.builds, wantBuilds)
		}
		assertMatchesFresh(label, res, now, curCut, pend, proc)
		return res
	}

	// 3) Entries length change (append new reply to Beta Work).
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID:     "e81",
		Role:   "collie",
		Thread: mainThread,
		Topic:  "Beta Work",
		Text:   "Beta follow-up note",
		At:     now.Add(-30 * time.Second),
		Re:     &Quote{Entry: "e6", Who: "Collie", Text: "Beta summary posted"},
	})
	expectRebuild("entries append", cutStart, nil, nil)

	// 4) Same entries length after head trim + tail append (firstEntryID & lastEntryID shift).
	sp.st.Entries = append(append([]*Entry(nil), sp.st.Entries[1:]...), &Entry{
		ID:     "e82",
		Role:   "user",
		Thread: mainThread,
		Text:   "Trim-and-append filler",
		At:     now.Add(-15 * time.Second),
	})
	expectRebuild("entries trim+append same len", cutStart, nil, nil)

	// 5) Entry Topic backbinding via bindEntryTopicLocked (sets sp.dirty=true without changedLocked).
	if !sp.bindEntryTopicLocked("e7", "Gamma Backbound") {
		t.Fatal("expected bindEntryTopicLocked(e7) to succeed")
	}
	resTopic := expectRebuild("entry topic backbind", cutStart, nil, nil)
	foundGamma := false
	for _, tp := range resTopic {
		if tp.Topic == "Gamma Backbound" {
			foundGamma = true
			break
		}
	}
	if !foundGamma {
		t.Fatalf("backbound topic Gamma Backbound missing after invalidation: %+v", resTopic)
	}

	// 6) Direct in-place Entry field mutations (Text, InPlace, Ref, Re).
	sp.st.Entries[len(sp.st.Entries)-1].Text = "Edited filler text"
	expectRebuild("entry text edit", cutStart, nil, nil)

	for _, e := range sp.st.Entries {
		if e.ID == "e9" {
			e.InPlace = true
			break
		}
	}
	resInPlace := expectRebuild("entry in_place toggle", cutStart, nil, nil)
	foundInPlace := false
	for _, tp := range resInPlace {
		if tp.Topic == "Gamma Backbound" && tp.HasInPlace {
			foundInPlace = true
			break
		}
	}
	if !foundInPlace {
		t.Fatalf("expected HasInPlace=true on Gamma Backbound: %+v", resInPlace)
	}

	// 7) Worker mutations: status, Ended, Topic, OriginEntry, CreatedAt, add, delete.
	sp.st.Workers["wk-alpha"].Status = "blocked"
	expectRebuild("worker status change", cutStart, nil, nil)

	sp.st.Workers["wk-alpha"].Ended = true
	expectRebuild("worker ended toggle", cutStart, nil, nil)

	sp.st.Workers["wk-beta"].Topic = "Gamma Backbound"
	resWTopic := expectRebuild("worker topic change", cutStart, nil, nil)
	foundBetaOnGamma := false
	for _, tp := range resWTopic {
		if tp.Topic == "Gamma Backbound" {
			for _, wn := range tp.Workers {
				if wn == "wk-beta" {
					foundBetaOnGamma = true
				}
			}
		}
	}
	if !foundBetaOnGamma {
		t.Fatalf("expected wk-beta attached to Gamma Backbound after worker topic change: %+v", resWTopic)
	}

	sp.st.Workers["wk-beta"].OriginEntry = "e7"
	expectRebuild("worker origin_entry change", cutStart, nil, nil)

	sp.st.Workers["wk-beta"].CreatedAt = now.Add(-5 * time.Minute)
	expectRebuild("worker created_at change", cutStart, nil, nil)

	sp.st.Workers["wk-new"] = &Worker{
		Name:        "wk-new",
		Kind:        "codex",
		Thread:      mainThread,
		Status:      "working",
		Topic:       "Beta Work",
		OriginEntry: "e4",
		CreatedAt:   now.Add(-1 * time.Minute),
	}
	expectRebuild("worker added", cutStart, nil, nil)

	delete(sp.st.Workers, "wk-new")
	expectRebuild("worker deleted", cutStart, nil, nil)

	// 8) Pending input mutations: opt -> check -> later -> empty.
	pendOpt := []PendingItem{{ID: "e3", Kind: "opt", Options: []string{"Ship", "Hold"}}}
	resPendOpt := expectRebuild("pending opt added", cutStart, pendOpt, nil)
	if len(resPendOpt) == 0 || resPendOpt[0].PendingKind != "opt" {
		t.Fatalf("expected top topic to have pending_kind=opt, got %+v", resPendOpt)
	}

	pendCheck := []PendingItem{{ID: "e3", Kind: "check", Check: true}}
	resPendCheck := expectRebuild("pending opt->check", cutStart, pendCheck, nil)
	if len(resPendCheck) == 0 || resPendCheck[0].PendingKind != "check" {
		t.Fatalf("expected top topic to have pending_kind=check, got %+v", resPendCheck)
	}

	pendLater := []PendingItem{{ID: "e3", Kind: "later"}}
	expectRebuild("pending check->later", cutStart, pendLater, nil)

	expectRebuild("pending cleared", cutStart, nil, nil)

	// 9) processingEntries mutations: add, change, clear.
	resBusy := expectRebuild("processingEntries add", cutStart, nil, map[string]bool{"e4": true})
	foundBusy := false
	for _, tp := range resBusy {
		if tp.RootID == "e4" && tp.RouterBusy {
			foundBusy = true
			break
		}
	}
	if !foundBusy {
		t.Fatalf("expected e4 topic RouterBusy=true, got %+v", resBusy)
	}
	expectRebuild("processingEntries change", cutStart, nil, map[string]bool{"e7": true})
	expectRebuild("processingEntries clear", cutStart, nil, nil)

	// 10) cutStart mutation.
	expectRebuild("cutStart change", cutStart-5, nil, nil)
}

func TestSuperTopicsCache24hBoundaryAndEmptyCache(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	st := &State{
		Workers:   map[string]*Worker{},
		Dismissed: map[string]bool{},
		Threads:   map[string]*Thread{mainThread: {ID: mainThread}},
	}
	// Two 3-msg off-window topics placed BEFORE old200Floor (so inclusion depends
	// purely on the 24h recency window).
	entries := []*Entry{
		{ID: "e1", Role: "user", Thread: mainThread, Topic: "Window Topic A", Text: "A1", At: t0.Add(-2 * time.Minute)},
		{ID: "e2", Role: "collie", Thread: mainThread, Topic: "Window Topic A", Text: "A2", At: t0.Add(-1 * time.Minute), Re: &Quote{Entry: "e1", Who: "you", Text: "A1"}},
		{ID: "e3", Role: "collie", Thread: mainThread, Topic: "Window Topic A", Text: "A3", At: t0, Re: &Quote{Entry: "e2", Who: "Collie", Text: "A2"}},
		{ID: "e4", Role: "user", Thread: mainThread, Topic: "Window Topic B", Text: "B1", At: t0.Add(8 * time.Minute)},
		{ID: "e5", Role: "collie", Thread: mainThread, Topic: "Window Topic B", Text: "B2", At: t0.Add(9 * time.Minute), Re: &Quote{Entry: "e4", Who: "you", Text: "B1"}},
		{ID: "e6", Role: "collie", Thread: mainThread, Topic: "Window Topic B", Text: "B3", At: t0.Add(10 * time.Minute), Re: &Quote{Entry: "e5", Who: "Collie", Text: "B2"}},
	}
	// Add 220 recent filler entries so e1..e6 sit strictly before old200Floor (len-200 = 26)
	// and before cutStart (len-60 = 166). All filler entries inside [old200Floor..cutStart) are
	// single user messages (filtered out by shape filter) so only A and B are candidates.
	for i := 7; i <= 226; i++ {
		entries = append(entries, &Entry{
			ID:     fmt.Sprintf("e%d", i),
			Role:   "user",
			Thread: mainThread,
			Text:   fmt.Sprintf("Solo filler %d", i),
			At:     t0.Add(20*time.Minute + time.Duration(i)*time.Second),
		})
	}
	st.Entries = entries
	sp := &Super{st: st, subs: map[chan struct{}]bool{}}
	cutStart := len(st.Entries) - 60

	topicNames := func(vs []SuperTopicView) []string {
		out := make([]string, 0, len(vs))
		for _, v := range vs {
			out = append(out, v.Topic)
		}
		return out
	}
	checkStep := func(label string, now time.Time, wantBuilds uint64, wantNames []string) {
		t.Helper()
		got := sp.superTopicsLocked(now, cutStart, nil, nil)
		want := uncachedSuperTopics(sp.st, now, cutStart, nil, nil)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: mismatch vs uncached\ngot:  %+v\nwant: %+v", label, got, want)
		}
		if sp.topicsCache.builds != wantBuilds {
			t.Fatalf("%s: builds = %d, want %d", label, sp.topicsCache.builds, wantBuilds)
		}
		if !reflect.DeepEqual(topicNames(got), wantNames) {
			t.Fatalf("%s: topics = %v, want %v", label, topicNames(got), wantNames)
		}
	}

	// Both A (latest=t0) and B (latest=t0+10m) within 24h.
	checkStep("23h (cold)", t0.Add(23*time.Hour), 1, []string{"Window Topic B", "Window Topic A"})
	checkStep("23h59m59s (hit)", t0.Add(24*time.Hour-time.Second), 1, []string{"Window Topic B", "Window Topic A"})
	checkStep("exact 24h for A (hit)", t0.Add(24*time.Hour), 1, []string{"Window Topic B", "Window Topic A"})

	// 1ns past A's 24h cutoff -> immediate invalidation, A drops while B stays.
	checkStep("24h+1ns A expires (miss)", t0.Add(24*time.Hour+time.Nanosecond), 2, []string{"Window Topic B"})
	checkStep("24h+5m (hit)", t0.Add(24*time.Hour+5*time.Minute), 2, []string{"Window Topic B"})
	checkStep("exact 24h for B (hit)", t0.Add(24*time.Hour+10*time.Minute), 2, []string{"Window Topic B"})

	// 1ns past B's 24h cutoff -> immediate invalidation, empty (nil) result cached.
	checkStep("24h+10m+1ns B expires (miss)", t0.Add(24*time.Hour+10*time.Minute+time.Nanosecond), 3, []string{})
	if got := sp.superTopicsLocked(t0.Add(25*time.Hour), cutStart, nil, nil); got != nil || sp.topicsCache.builds != 3 {
		t.Fatalf("empty cache hit at 25h failed: got=%v builds=%d, want nil / 3", got, sp.topicsCache.builds)
	}

	// Clock rewind across B and then A boundaries -> immediate invalidation each time.
	checkStep("rewind to 24h+5m (miss)", t0.Add(24*time.Hour+5*time.Minute), 4, []string{"Window Topic B"})
	checkStep("rewind to 23h (miss)", t0.Add(23*time.Hour), 5, []string{"Window Topic B", "Window Topic A"})
}

func TestSuperStateWithLiveTopicsCacheDeterminismAndRaceFree(t *testing.T) {
	t.Parallel()
	baseNow := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	st, live := buildBenchState(baseNow, 260, 16, 40)

	srv := &Server{
		token:   "test-token",
		home:    t.TempDir(),
		dataDir: t.TempDir(),
	}
	sp := &Super{
		s:     srv,
		st:    st,
		subs:  map[chan struct{}]bool{},
		nowFn: func() time.Time { return baseNow },
		routerRuntime: routerRuntime{
			routerMissedLoaded: true,
			routerUsage:        ctxUsage{Used: 32000, Window: 200000},
		},
		workerRuntime: workerRuntime{
			workerSeenLive: map[string]bool{},
		},
	}
	srv.sup = sp

	// 1) Snapshot matches uncached Topics & Pinned and stays strictly deterministic across 15 calls.
	first := srv.superStateWithLive(live)
	if len(first.Topics) == 0 || len(first.Pinned) == 0 {
		t.Fatalf("expected non-empty topics (%d) and pinned (%d)", len(first.Topics), len(first.Pinned))
	}
	if sp.topicsCache.builds != 1 {
		t.Fatalf("expected 1 topics build after first snapshot, got %d", sp.topicsCache.builds)
	}
	sp.mu.Lock()
	wantPinned := sp.pinnedLocked()
	sp.mu.Unlock()
	if !reflect.DeepEqual(first.Pinned, wantPinned) {
		t.Fatalf("pinnedWithIndexLocked mismatch vs pinnedLocked:\ngot:  %+v\nwant: %+v", first.Pinned, wantPinned)
	}

	wantJSON, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 15; i++ {
		v := srv.superStateWithLive(live)
		if sp.topicsCache.builds != 1 {
			t.Fatalf("snapshot iteration %d rebuilt topics cache (builds=%d)", i, sp.topicsCache.builds)
		}
		gotJSON, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("superStateWithLive JSON non-deterministic on iteration %d", i)
		}
	}

	// 2) Concurrent -race stress: mutate entries/workers under sp.mu while readers call
	//    superStateWithLive + json.Marshal / writeJSONETag.
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < 80; i++ {
			sp.mu.Lock()
			if i%2 == 0 {
				cp := *sp.st.Entries[5]
				cp.Topic = fmt.Sprintf("Rotated Topic %d", i%5)
				sp.st.Entries[5] = &cp
			} else if w := sp.st.Workers["worker-01"]; w != nil {
				w.Ended = i%4 == 1
				w.Topic = fmt.Sprintf("Rotated Topic %d", i%3)
			}
			sp.changedLocked()
			sp.mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 80; i++ {
			v := srv.superStateWithLive(live)
			if _, err := json.Marshal(v); err != nil {
				t.Errorf("marshal superStateWithLive: %v", err)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 80; i++ {
			req := httptest.NewRequest(http.MethodGet, "/api/super", nil)
			rec := httptest.NewRecorder()
			writeJSONETag(rec, req, srv.superStateWithLive(live))
			if rec.Code != http.StatusOK {
				t.Errorf("writeJSONETag status = %d", rec.Code)
			}
		}
	}()
	wg.Wait()
}

func BenchmarkSuperTopicsLocked(b *testing.B) {
	baseNow := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	_, sp, _ := newBenchSuperServer(b, baseNow, 420, 32, 120, false)
	cutStart := len(sp.st.Entries) - 60

	sp.mu.Lock()
	pending, entryIdx := sp.pendingWithIndexLocked(baseNow)
	warm := sp.superTopicsWithIndexLocked(baseNow, cutStart, pending, nil, entryIdx)
	sp.mu.Unlock()
	if len(warm) == 0 {
		b.Fatal("expected non-empty topics for benchmark fixture")
	}

	b.Run("CacheHit", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			sp.mu.Lock()
			got := sp.superTopicsWithIndexLocked(baseNow, cutStart, pending, nil, entryIdx)
			sp.mu.Unlock()
			benchSinkInt = len(got)
		}
	})

	b.Run("CacheMissWithIndex", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			sp.mu.Lock()
			sp.topicsCache.valid = false
			got := sp.superTopicsWithIndexLocked(baseNow, cutStart, pending, nil, entryIdx)
			sp.mu.Unlock()
			benchSinkInt = len(got)
		}
	})

	b.Run("CacheMissNoIndex", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			sp.mu.Lock()
			sp.topicsCache.valid = false
			got := sp.superTopicsLocked(baseNow, cutStart, pending, nil)
			sp.mu.Unlock()
			benchSinkInt = len(got)
		}
	})
}
