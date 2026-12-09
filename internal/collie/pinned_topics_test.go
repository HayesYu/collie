package collie

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

type topicPinTestEnv struct {
	dir string
	db  *sql.DB
	srv *Server
	sp  *Super
	mux *http.ServeMux
}

func newTopicPinTestEnv(t *testing.T) *topicPinTestEnv {
	t.Helper()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st, err := loadState(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{token: "test-tok", home: dir, web: fstest.MapFS{}}
	sp := &Super{s: srv, db: db, dir: dir, st: st, subs: map[chan struct{}]bool{}}
	srv.sup = sp
	mux := http.NewServeMux()
	srv.superRoutes(mux)
	return &topicPinTestEnv{dir: dir, db: db, srv: srv, sp: sp, mux: mux}
}

func (e *topicPinTestEnv) call(method, path string, body any) *httptest.ResponseRecorder {
	var rd *bytes.Reader
	switch v := body.(type) {
	case nil:
		rd = bytes.NewReader(nil)
	case string:
		rd = bytes.NewReader([]byte(v))
	default:
		b, _ := json.Marshal(v)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Authorization", "Bearer test-tok")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func decodeTopicPinResp(t *testing.T, rec *httptest.ResponseRecorder) (ok bool, pinned bool, topic string, topics []string) {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw response: %v (body=%s)", err, rec.Body.String())
	}
	if _, exists := raw["pinned_topics"]; !exists {
		t.Fatalf("response missing pinned_topics field: %s", rec.Body.String())
	}
	if raw["pinned_topics"] == nil {
		t.Fatalf("response pinned_topics must be JSON array, got null: %s", rec.Body.String())
	}
	var out struct {
		OK           bool     `json:"ok"`
		Pinned       bool     `json:"pinned"`
		Topic        string   `json:"topic"`
		PinnedTopics []string `json:"pinned_topics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response struct: %v", err)
	}
	return out.OK, out.Pinned, out.Topic, out.PinnedTopics
}

func assertJSONArrayField(t *testing.T, body []byte, field string, want []string) {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("unmarshal raw JSON: %v (body=%s)", err, string(body))
	}
	val, ok := raw[field]
	if !ok {
		t.Fatalf("JSON missing field %q: %s", field, string(body))
	}
	arr, ok := val.([]any)
	if !ok {
		t.Fatalf("JSON field %q = %T (%v), want JSON array", field, val, val)
	}
	got := make([]string, 0, len(arr))
	for _, item := range arr {
		s, ok := item.(string)
		if !ok {
			t.Fatalf("JSON field %q element = %T, want string", field, item)
		}
		got = append(got, s)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("JSON field %q = %v, want %v", field, got, want)
	}
}

func TestPinnedTopicsEmptyJSONContract(t *testing.T) {
	t.Parallel()
	env := newTopicPinTestEnv(t)

	supRec := env.call(http.MethodGet, "/api/super", nil)
	if supRec.Code != http.StatusOK {
		t.Fatalf("GET /api/super = %d: %s", supRec.Code, supRec.Body.String())
	}
	assertJSONArrayField(t, supRec.Body.Bytes(), "pinned_topics", []string{})

	nbRec := env.call(http.MethodGet, "/api/super/notebook", nil)
	if nbRec.Code != http.StatusOK {
		t.Fatalf("GET /api/super/notebook = %d: %s", nbRec.Code, nbRec.Body.String())
	}
	assertJSONArrayField(t, nbRec.Body.Bytes(), "pinned_topics", []string{})
}

func TestPinnedTopicsPinUnpinToggleIdempotentAndOrder(t *testing.T) {
	t.Parallel()
	env := newTopicPinTestEnv(t)

	ch, unsub := env.sp.subscribe()
	defer unsub()
	drainSub := func() {
		for {
			select {
			case <-ch:
			default:
				return
			}
		}
	}
	expectSubFired := func(desc string) {
		t.Helper()
		select {
		case <-ch:
		default:
			t.Fatalf("%s: expected SSE subscriber notification", desc)
		}
	}
	expectSubQuiet := func(desc string) {
		t.Helper()
		select {
		case <-ch:
			t.Fatalf("%s: unexpected SSE subscriber notification on no-op/error", desc)
		default:
		}
	}

	// Validation: empty, whitespace-only, and malformed JSON return 400 without side effects.
	for _, tc := range []struct {
		name string
		body any
	}{
		{"empty", map[string]any{"topic": ""}},
		{"whitespace", map[string]any{"topic": "  \t\n  ", "pinned": true}},
		{"malformed", "{bad-json"},
	} {
		drainSub()
		rec := env.call(http.MethodPost, "/api/super/topics/pin", tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (body=%s)", tc.name, rec.Code, rec.Body.String())
		}
		expectSubQuiet(tc.name)
	}

	// Explicit pin=true preserves pin order and trims outer whitespace.
	drainSub()
	rec := env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Alpha", "pinned": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("pin Alpha status = %d: %s", rec.Code, rec.Body.String())
	}
	ok, pinned, topic, list := decodeTopicPinResp(t, rec)
	if !ok || !pinned || topic != "Alpha" || !slices.Equal(list, []string{"Alpha"}) {
		t.Fatalf("pin Alpha resp = ok:%v pinned:%v topic:%q list:%v", ok, pinned, topic, list)
	}
	expectSubFired("pin Alpha")

	rec = env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "  Beta  ", "pinned": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("pin Beta status = %d", rec.Code)
	}
	_, pinned, topic, list = decodeTopicPinResp(t, rec)
	if !pinned || topic != "Beta" || !slices.Equal(list, []string{"Alpha", "Beta"}) {
		t.Fatalf("pin Beta resp = pinned:%v topic:%q list:%v", pinned, topic, list)
	}
	expectSubFired("pin Beta")

	rec = env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Gamma", "pinned": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("pin Gamma status = %d", rec.Code)
	}
	_, _, _, list = decodeTopicPinResp(t, rec)
	if !slices.Equal(list, []string{"Alpha", "Beta", "Gamma"}) {
		t.Fatalf("pin Gamma list = %v, want [Alpha Beta Gamma]", list)
	}
	expectSubFired("pin Gamma")

	// Duplicate pin=true is idempotent: preserves original order, adds no duplicates, and stays quiet on SSE.
	drainSub()
	for _, dup := range []string{"Beta", "  Alpha  "} {
		rec = env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": dup, "pinned": true})
		if rec.Code != http.StatusOK {
			t.Fatalf("duplicate pin %q status = %d", dup, rec.Code)
		}
		_, pinned, _, list = decodeTopicPinResp(t, rec)
		if !pinned || !slices.Equal(list, []string{"Alpha", "Beta", "Gamma"}) {
			t.Fatalf("duplicate pin %q = pinned:%v list:%v", dup, pinned, list)
		}
		expectSubQuiet("duplicate pin " + dup)
	}

	// Both /api/super and /api/super/notebook reflect the pinned topics stably.
	assertJSONArrayField(t, env.call(http.MethodGet, "/api/super", nil).Body.Bytes(), "pinned_topics", []string{"Alpha", "Beta", "Gamma"})
	assertJSONArrayField(t, env.call(http.MethodGet, "/api/super/notebook", nil).Body.Bytes(), "pinned_topics", []string{"Alpha", "Beta", "Gamma"})

	// Explicit unpin=false removes only the target topic and keeps remaining order.
	drainSub()
	rec = env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Beta", "pinned": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("unpin Beta status = %d", rec.Code)
	}
	_, pinned, _, list = decodeTopicPinResp(t, rec)
	if pinned || !slices.Equal(list, []string{"Alpha", "Gamma"}) {
		t.Fatalf("unpin Beta = pinned:%v list:%v", pinned, list)
	}
	expectSubFired("unpin Beta")

	// Repeat unpin=false is idempotent and quiet.
	drainSub()
	rec = env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Beta", "pinned": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("repeat unpin Beta status = %d", rec.Code)
	}
	_, pinned, _, list = decodeTopicPinResp(t, rec)
	if pinned || !slices.Equal(list, []string{"Alpha", "Gamma"}) {
		t.Fatalf("repeat unpin Beta = pinned:%v list:%v", pinned, list)
	}
	expectSubQuiet("repeat unpin Beta")

	// Omitting pinned toggles ON (appending to tail) and then toggles OFF.
	drainSub()
	rec = env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Beta"})
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle on Beta status = %d", rec.Code)
	}
	_, pinned, _, list = decodeTopicPinResp(t, rec)
	if !pinned || !slices.Equal(list, []string{"Alpha", "Gamma", "Beta"}) {
		t.Fatalf("toggle on Beta = pinned:%v list:%v", pinned, list)
	}
	expectSubFired("toggle on Beta")

	rec = env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "  Alpha  "})
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle off Alpha status = %d", rec.Code)
	}
	_, pinned, topic, list = decodeTopicPinResp(t, rec)
	if pinned || topic != "Alpha" || !slices.Equal(list, []string{"Gamma", "Beta"}) {
		t.Fatalf("toggle off Alpha = pinned:%v topic:%q list:%v", pinned, topic, list)
	}
	expectSubFired("toggle off Alpha")

	// Clear remaining topics via toggle and verify JSON empty array [].
	env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Gamma"})
	rec = env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Beta"})
	_, pinned, _, list = decodeTopicPinResp(t, rec)
	if pinned || len(list) != 0 {
		t.Fatalf("cleared list = pinned:%v list:%v, want empty", pinned, list)
	}
	assertJSONArrayField(t, env.call(http.MethodGet, "/api/super", nil).Body.Bytes(), "pinned_topics", []string{})
	assertJSONArrayField(t, env.call(http.MethodGet, "/api/super/notebook", nil).Body.Bytes(), "pinned_topics", []string{})
}

func TestPinnedTopicsCapTruncationAndSQLiteNormalization(t *testing.T) {
	t.Parallel()
	env := newTopicPinTestEnv(t)

	const total = maxPinnedTopics + 5
	for i := 1; i <= total; i++ {
		name := fmt.Sprintf("topic-%02d", i)
		rec := env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": name, "pinned": true})
		if rec.Code != http.StatusOK {
			t.Fatalf("pin %s status = %d: %s", name, rec.Code, rec.Body.String())
		}
	}

	want := make([]string, 0, maxPinnedTopics)
	for i := total - maxPinnedTopics + 1; i <= total; i++ {
		want = append(want, fmt.Sprintf("topic-%02d", i))
	}
	assertJSONArrayField(t, env.call(http.MethodGet, "/api/super", nil).Body.Bytes(), "pinned_topics", want)
	assertJSONArrayField(t, env.call(http.MethodGet, "/api/super/notebook", nil).Body.Bytes(), "pinned_topics", want)

	// State.trim also enforces maxPinnedTopics while retaining the newest tail.
	st := defaultState(env.dir)
	for i := 1; i <= total; i++ {
		st.PinnedTopics = append(st.PinnedTopics, fmt.Sprintf("topic-%02d", i))
	}
	st.trim()
	if !slices.Equal(st.PinnedTopics, want) {
		t.Fatalf("State.trim() pinned_topics = %v, want %v", st.PinnedTopics, want)
	}

	// Dirty kv["pinned_topics"] in SQLite (blanks, outer spaces, duplicates, >cap) is normalized on loadState.
	dirty := []string{"", "   ", "  dup  ", "dup"}
	for i := 1; i <= maxPinnedTopics+3; i++ {
		dirty = append(dirty, fmt.Sprintf("  keep-%02d ", i))
	}
	dirty = append(dirty, "keep-05") // duplicate must not shift order or count twice
	raw, _ := json.Marshal(dirty)
	if _, err := env.db.Exec(`INSERT INTO kv(k,v) VALUES('pinned_topics',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(raw)); err != nil {
		t.Fatal(err)
	}
	reloaded, err := loadState(env.db, env.dir)
	if err != nil {
		t.Fatal(err)
	}
	// Unique sequence before cap: dup, keep-01..keep-53 (54 items) -> last 50 are keep-04..keep-53.
	wantLoaded := make([]string, 0, maxPinnedTopics)
	for i := 4; i <= maxPinnedTopics+3; i++ {
		wantLoaded = append(wantLoaded, fmt.Sprintf("keep-%02d", i))
	}
	if !slices.Equal(reloaded.PinnedTopics, wantLoaded) {
		t.Fatalf("normalized reload pinned_topics = %v, want %v", reloaded.PinnedTopics, wantLoaded)
	}

	// Malformed JSON in kv["pinned_topics"] degrades safely to empty without failing loadState.
	if _, err := env.db.Exec(`INSERT INTO kv(k,v) VALUES('pinned_topics',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, "{corrupt"); err != nil {
		t.Fatal(err)
	}
	reloadedBad, err := loadState(env.db, env.dir)
	if err != nil {
		t.Fatalf("loadState with corrupt pinned_topics: %v", err)
	}
	if len(reloadedBad.PinnedTopics) != 0 {
		t.Fatalf("corrupt pinned_topics = %v, want empty", reloadedBad.PinnedTopics)
	}
}

func TestPinnedTopicsPersistenceAcrossRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "herd.db")

	newEnvFromPath := func() (*topicPinTestEnv, func()) {
		db, err := openDB(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		st, err := loadState(db, dir)
		if err != nil {
			db.Close()
			t.Fatal(err)
		}
		srv := &Server{token: "test-tok", home: dir, web: fstest.MapFS{}}
		sp := &Super{s: srv, db: db, dir: dir, st: st, subs: map[chan struct{}]bool{}}
		srv.sup = sp
		mux := http.NewServeMux()
		srv.superRoutes(mux)
		return &topicPinTestEnv{dir: dir, db: db, srv: srv, sp: sp, mux: mux}, func() { db.Close() }
	}

	env1, close1 := newEnvFromPath()
	for _, tp := range []string{"Design", "Release", "Metrics"} {
		if rec := env1.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": tp, "pinned": true}); rec.Code != http.StatusOK {
			close1()
			t.Fatalf("pin %s = %d", tp, rec.Code)
		}
	}
	if rec := env1.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Release", "pinned": false}); rec.Code != http.StatusOK {
		close1()
		t.Fatalf("unpin Release = %d", rec.Code)
	}
	close1()

	// Reopen DB from disk into a brand-new Hub instance.
	env2, close2 := newEnvFromPath()
	want := []string{"Design", "Metrics"}
	if !slices.Equal(env2.sp.st.PinnedTopics, want) {
		close2()
		t.Fatalf("reloaded State.PinnedTopics = %v, want %v", env2.sp.st.PinnedTopics, want)
	}
	assertJSONArrayField(t, env2.call(http.MethodGet, "/api/super", nil).Body.Bytes(), "pinned_topics", want)
	assertJSONArrayField(t, env2.call(http.MethodGet, "/api/super/notebook", nil).Body.Bytes(), "pinned_topics", want)

	// Unpin everything on restarted Hub, then restart again to verify deletion sticks.
	for _, tp := range want {
		if rec := env2.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": tp, "pinned": false}); rec.Code != http.StatusOK {
			close2()
			t.Fatalf("unpin %s = %d", tp, rec.Code)
		}
	}
	close2()

	env3, close3 := newEnvFromPath()
	defer close3()
	assertJSONArrayField(t, env3.call(http.MethodGet, "/api/super", nil).Body.Bytes(), "pinned_topics", []string{})
	assertJSONArrayField(t, env3.call(http.MethodGet, "/api/super/notebook", nil).Body.Bytes(), "pinned_topics", []string{})
}

func TestPinnedTopicsSSEBroadcast(t *testing.T) {
	t.Parallel()
	env := newTopicPinTestEnv(t)
	// Use a long poll interval so updates can only arrive via immediate SSE broadcast.
	env.srv.broadcaster().pollInterval = 10 * time.Second

	ts := httptest.NewServer(env.mux)
	defer ts.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/super/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer test-tok")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/super/events = %d", resp.StatusCode)
	}

	type sseMsg struct {
		id    string
		event string
		data  string
	}
	events := make(chan sseMsg, 16)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		var cur sseMsg
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if cur.event != "" || cur.data != "" {
					events <- cur
					cur = sseMsg{}
				}
			case strings.HasPrefix(line, "id: "):
				cur.id = strings.TrimPrefix(line, "id: ")
			case strings.HasPrefix(line, "event: "):
				cur.event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				cur.data = strings.TrimPrefix(line, "data: ")
			}
		}
		close(events)
	}()

	waitSuperTopics := func(want []string) string {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case msg, ok := <-events:
				if !ok {
					t.Fatalf("SSE stream closed before receiving pinned_topics=%v", want)
				}
				if msg.event != "super" {
					continue
				}
				var sv superView
				if err := json.Unmarshal([]byte(msg.data), &sv); err != nil {
					t.Fatalf("unmarshal SSE super payload: %v", err)
				}
				if slices.Equal(sv.PinnedTopics, want) {
					return msg.id
				}
			case <-deadline:
				t.Fatalf("timed out waiting for SSE super event with pinned_topics=%v", want)
			}
		}
	}

	// 1) Initial SSE snapshot reports empty pinned_topics [].
	id0 := waitSuperTopics([]string{})

	// 2) Pinning a topic immediately triggers an SSE broadcast with the new list and ETag.
	if rec := env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Launch Checklist", "pinned": true}); rec.Code != http.StatusOK {
		t.Fatalf("pin status = %d: %s", rec.Code, rec.Body.String())
	}
	id1 := waitSuperTopics([]string{"Launch Checklist"})
	if id1 == "" || id1 == id0 {
		t.Fatalf("expected SSE ETag to advance on pin: id0=%q id1=%q", id0, id1)
	}

	// 3) Toggling it off immediately triggers an SSE broadcast returning to [].
	if rec := env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Launch Checklist"}); rec.Code != http.StatusOK {
		t.Fatalf("toggle off status = %d: %s", rec.Code, rec.Body.String())
	}
	id2 := waitSuperTopics([]string{})
	if id2 == "" || id2 == id1 {
		t.Fatalf("expected SSE ETag to advance on unpin: id1=%q id2=%q", id1, id2)
	}
}
