package collie

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type peerReceiptTest struct {
	path  string
	sp    *Super
	pal   *Peer
	token string
	msg   PeerInboxPayload
	event PeerOutboxEvent
	push  http.Handler
}

func newPeerReceiptTest(t *testing.T, mode, kind string) *peerReceiptTest {
	t.Helper()
	token := newPeerToken()
	r := &peerReceiptTest{
		path:  filepath.Join(t.TempDir(), "herd.db"),
		pal:   &Peer{ID: "p_sender", HubID: "sender-hub", Name: "Sender", Mode: mode, Status: "active", InboundHash: hashToken(token)},
		token: token,
		msg: PeerInboxPayload{
			MsgID: "pmsg_atomic", TopicID: "atomic-inbox", Kind: kind, Subject: "Atomic inbox", Body: "One delivery",
			SentAt: time.Now().Format(time.RFC3339Nano),
		},
	}
	r.event = peerReceiptEvent(t, r.msg)
	r.open(t)
	if err := r.sp.peers.savePeer(r.pal); err != nil {
		t.Fatal(err)
	}
	return r
}

func peerReceiptEvent(t *testing.T, msg PeerInboxPayload) PeerOutboxEvent {
	t.Helper()
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	return PeerOutboxEvent{ID: newPeerOutboxID(), Type: "inbox", Payload: raw}
}

func (r *peerReceiptTest) open(t *testing.T) {
	t.Helper()
	db, err := openDB(r.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st, err := loadState(db, filepath.Dir(r.path))
	if err != nil {
		t.Fatal(err)
	}
	st.Settings.NotifyWebhook = "https://example.com/unused"
	r.sp = &Super{
		db: db, st: st, subs: map[chan struct{}]bool{},
		deliveryQueue: deliveryQueue{routerWakeCh: make(chan struct{}, 1)},
	}
	t.Cleanup(r.sp.stopRouterDebounceTimer)
	r.sp.peers = newPeerManager(r.sp, db, nil)
	s := &Server{sup: r.sp}
	mux := http.NewServeMux()
	s.peerRoutes(mux)
	r.push = mux
}

func (r *peerReceiptTest) post() *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/peer/inbox", bytes.NewReader(r.event.Payload))
	req.Header.Set("Authorization", "Bearer "+r.token)
	w := httptest.NewRecorder()
	r.push.ServeHTTP(w, req)
	return w
}

func (r *peerReceiptTest) source() string { return "peer:" + r.pal.ID }
func (r *peerReceiptTest) thread() string { return r.source() + ":" + r.msg.TopicID }

func execPeerTestSQL(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func (r *peerReceiptTest) checkRows(t *testing.T, want int) {
	t.Helper()
	var dedup, messages, triggers, entries, threads int
	err := r.sp.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM integration_dedup WHERE source=? AND dedup_key=?),
		(SELECT COUNT(*) FROM peer_messages WHERE msg_id=?),
		(SELECT COUNT(*) FROM triggers WHERE source=? AND thread=?),
		(SELECT COUNT(*) FROM entries WHERE json_extract(data,'$.ref')=?),
		(SELECT COUNT(*) FROM threads WHERE id=?)`,
		r.source(), r.msg.MsgID, r.msg.MsgID, r.source(), r.thread(), r.thread(), r.thread()).
		Scan(&dedup, &messages, &triggers, &entries, &threads)
	if err != nil {
		t.Fatal(err)
	}
	if dedup != want || messages != want || triggers != want || entries != want || threads != want {
		t.Fatalf("rows (dedup, message, trigger, entry, thread) = (%d, %d, %d, %d, %d), want %d each",
			dedup, messages, triggers, entries, threads, want)
	}
}

func (r *peerReceiptTest) checkReceipt(t *testing.T) {
	t.Helper()
	r.checkRows(t, 1)
	// Read SQLite independently of the live state. The IDs and their links must
	// survive even with no periodic flush.
	st, err := loadState(r.sp.db, filepath.Dir(r.path))
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Triggers) != 1 || len(st.Entries) != 1 || st.Seq != 2 {
		t.Fatalf("persisted state: seq=%d triggers=%d entries=%d", st.Seq, len(st.Triggers), len(st.Entries))
	}
	tr, entry := st.Triggers[0], st.Entries[0]
	th := st.Threads[r.thread()]
	msg, err := r.sp.peers.findPeerMessage(r.msg.MsgID)
	if err != nil || msg == nil || msg.TriggerID != tr.ID || msg.EntryID != entry.ID ||
		tr.Entry != entry.ID || tr.Key != r.source()+":"+r.msg.MsgID || th == nil || !slices.Equal(th.Triggers, []string{tr.ID}) {
		t.Fatalf("receipt links: message=%+v err=%v trigger=%+v entry=%+v thread=%+v", msg, err, tr, entry, th)
	}

	r.sp.mu.Lock()
	defer r.sp.mu.Unlock()
	if len(r.sp.st.Triggers) != 1 || r.sp.st.Triggers[0].ID != tr.ID ||
		len(r.sp.st.Entries) != 1 || r.sp.st.Entries[0].ID != entry.ID ||
		r.sp.st.Seq != st.Seq || r.sp.st.Threads[th.ID] == nil {
		t.Fatalf("receipt was not published exactly once: seq=%d triggers=%d entries=%d",
			r.sp.st.Seq, len(r.sp.st.Triggers), len(r.sp.st.Entries))
	}
}

func TestPeerReceiptWriteAndCommitFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		on      string
		failure string
	}{
		{"dedup", "BEFORE INSERT ON integration_dedup", "SELECT RAISE(ABORT, 'write failure')"},
		{"sequence", "BEFORE INSERT ON kv WHEN NEW.k='seq'", "SELECT RAISE(ABORT, 'write failure')"},
		{"trigger", "BEFORE INSERT ON triggers", "SELECT RAISE(ABORT, 'write failure')"},
		{"entry", "BEFORE INSERT ON entries", "SELECT RAISE(ABORT, 'write failure')"},
		{"thread", "BEFORE INSERT ON threads", "SELECT RAISE(ABORT, 'write failure')"},
		{"message", "BEFORE INSERT ON peer_messages", "SELECT RAISE(ABORT, 'write failure')"},
		{"ignored_message", "BEFORE INSERT ON peer_messages", "SELECT RAISE(IGNORE)"},
		{"activity", "BEFORE UPDATE ON peers", "SELECT RAISE(ABORT, 'write failure')"},
		{"search", "BEFORE INSERT ON search_docs", "SELECT RAISE(ABORT, 'write failure')"},
		{"commit", "AFTER INSERT ON peer_messages", "INSERT INTO fail_commit VALUES (1)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newPeerReceiptTest(t, "notify", "fyi")
			sub, unsub := r.sp.subscribe()
			defer unsub()
			db := r.sp.db
			if tc.name == "commit" {
				// Deferred foreign keys let all statements succeed and fail COMMIT.
				execPeerTestSQL(t, db, `PRAGMA foreign_keys=ON;
					CREATE TABLE commit_parent(id INTEGER PRIMARY KEY);
					CREATE TABLE fail_commit(parent INTEGER
						REFERENCES commit_parent(id) DEFERRABLE INITIALLY DEFERRED)`)
			}
			execPeerTestSQL(t, db, "CREATE TRIGGER fail_receipt "+tc.on+" BEGIN "+tc.failure+"; END")
			acked, limited, stopped, transient := r.sp.peers.consumePollEvents(r.pal.ID, []PeerOutboxEvent{r.event})
			if len(acked) != 0 || limited || stopped || !transient {
				t.Fatalf("pull: ack=%v limited=%v stopped=%v transient=%v", acked, limited, stopped, transient)
			}
			if tc.name == "commit" {
				// Ensure foreign-key checks are on for the push attempt too.
				execPeerTestSQL(t, db, "PRAGMA foreign_keys=ON")
			}
			if w := r.post(); w.Code != http.StatusInternalServerError {
				t.Fatalf("push: HTTP %d %s", w.Code, w.Body)
			}
			r.checkRows(t, 0)
			st := r.sp.st
			if st.Seq != 0 || len(st.Triggers)+len(st.Entries)+len(st.Threads)+len(r.sp.notifyBuf) != 0 ||
				r.sp.dirty || r.sp.sseGeneration() != 0 || len(sub) != 0 {
				t.Fatal("failed storage published a receipt")
			}
			if p, err := r.sp.peers.GetPeer(r.pal.ID); err != nil || p == nil || p.LastActiveAt != 0 {
				t.Fatalf("failed storage updated peer activity: %+v, %v", p, err)
			}
			execPeerTestSQL(t, db, "DROP TRIGGER fail_receipt")
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			r.open(t)
			r.checkRows(t, 0)
			sub, unsub = r.sp.subscribe()
			defer unsub()
			acked, limited, stopped, transient = r.sp.peers.consumePollEvents(r.pal.ID, []PeerOutboxEvent{r.event})
			if !slices.Equal(acked, []string{r.event.ID}) || limited || stopped || transient {
				t.Fatalf("pull retry: ack=%v limited=%v stopped=%v transient=%v", acked, limited, stopped, transient)
			}
			r.checkReceipt(t)
			if len(sub) != 1 || len(r.sp.notifyBuf) != 1 || r.sp.notifyBuf[0].entryID != r.sp.st.Entries[0].ID {
				t.Fatal("successful commit did not publish the notification")
			}
			if err := r.sp.db.Close(); err != nil {
				t.Fatal(err)
			}
			r.open(t)
			if w := r.post(); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"duplicate":true`) {
				t.Fatalf("push after restart: HTTP %d %s", w.Code, w.Body)
			}
			r.checkReceipt(t)
		})
	}
}

func TestPeerReceiptConcurrentPushPull(t *testing.T) {
	t.Parallel()
	r := newPeerReceiptTest(t, "advise", "ask")
	sub, unsub := r.sp.subscribe()
	defer unsub()
	start := make(chan struct{})
	results := make(chan error, 24)
	for i := range cap(results) {
		go func() {
			<-start
			if i%2 == 0 {
				w := r.post()
				if w.Code != http.StatusAccepted && (w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"duplicate":true`)) {
					results <- fmt.Errorf("push: HTTP %d %s", w.Code, w.Body)
					return
				}
			} else {
				acked, limited, stopped, transient := r.sp.peers.consumePollEvents(r.pal.ID, []PeerOutboxEvent{r.event})
				if !slices.Equal(acked, []string{r.event.ID}) || limited || stopped || transient {
					results <- fmt.Errorf("pull: ack=%v limited=%v stopped=%v transient=%v", acked, limited, stopped, transient)
					return
				}
			}
			results <- nil
		}()
	}
	close(start)
	for range cap(results) {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	r.checkReceipt(t)
	if tgr := r.sp.st.Triggers[0]; tgr.Status != "queued" || tgr.Action != "respond" || !slices.Equal(tgr.Targets, []string{routerName}) {
		t.Fatalf("expected one queued Router trigger, got %+v", tgr)
	}
	if len(sub) != 1 || r.sp.sseGeneration() != 1 {
		t.Fatal("concurrent retries published more than one receipt")
	}
}

func TestPeerReceiptConcurrentFlushSameThread(t *testing.T) {
	r := newPeerReceiptTest(t, "advise", "ask")
	sp := r.sp
	if w := r.post(); w.Code != http.StatusAccepted {
		t.Fatalf("seed receipt: HTTP %d %s", w.Code, w.Body)
	}

	// Pause a flush with an older snapshot of this thread and its sequence.
	snapshot, release, flushed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseFlush := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFlush()
	sp.flushSaveFn = func(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) {
		close(snapshot)
		<-release
		return saveStateCachedWithSearchDelta(db, st, deletedTimers, cache)
	}
	go func() {
		sp.flush()
		close(flushed)
	}()
	select {
	case <-snapshot:
	case <-time.After(5 * time.Second):
		t.Fatal("flush did not take a snapshot")
	}

	now := sp.peers.now()
	started := make(chan struct{}, 2)
	finished := make(chan int, 2)
	ids := []string{r.msg.MsgID, "pmsg_same_thread_2", "pmsg_same_thread_3"}
	for _, id := range ids[1:] {
		go func() {
			msg := r.msg
			msg.MsgID = id
			started <- struct{}{}
			_, code := sp.peers.commitInbound(r.pal, msg, now)
			finished <- code
		}()
	}
	<-started
	<-started
	select {
	case code := <-finished:
		t.Fatalf("receipt finished while an older flush held its snapshot: HTTP %d", code)
	case <-time.After(50 * time.Millisecond):
	}
	releaseFlush()
	select {
	case <-flushed:
	case <-time.After(5 * time.Second):
		t.Fatal("flush did not finish")
	}
	for range ids[1:] {
		select {
		case code := <-finished:
			if code != http.StatusAccepted {
				t.Fatalf("concurrent receipt: HTTP %d", code)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent receipt did not finish")
		}
	}

	// Load the persisted state before the next flush can mask a stale write.
	st, err := loadState(sp.db, filepath.Dir(r.path))
	if err != nil {
		t.Fatal(err)
	}
	if st.Seq != 2*len(ids) || len(st.Triggers) != len(ids) || len(st.Entries) != len(ids) {
		t.Fatalf("reloaded state: seq=%d triggers=%d entries=%d", st.Seq, len(st.Triggers), len(st.Entries))
	}
	th := st.Threads[r.thread()]
	if th == nil || len(th.Triggers) != len(ids) {
		t.Fatalf("reloaded thread: %+v", th)
	}
	for i, tr := range st.Triggers {
		if tr.ID != th.Triggers[i] || tr.Entry != st.Entries[i].ID || tr.Status != "queued" {
			t.Fatalf("receipt %d: trigger=%+v thread=%+v entry=%+v", i, tr, th, st.Entries[i])
		}
	}
	for _, id := range ids {
		msg, err := sp.peers.findPeerMessage(id)
		if err != nil || msg == nil {
			t.Fatalf("cannot reload %s: %v", id, err)
		}
		tr := st.trigger(msg.TriggerID)
		if tr == nil || tr.Key != r.source()+":"+id || tr.Entry != msg.EntryID {
			t.Fatalf("correspondence %s: message=%+v trigger=%+v", id, msg, tr)
		}
	}
	if sp.st.Seq != st.Seq || !slices.Equal(sp.st.Threads[th.ID].Triggers, th.Triggers) {
		t.Fatalf("live thread disagrees with SQLite: live=%+v durable=%+v", sp.st.Threads[th.ID], th)
	}
	sp.flushSaveFn = nil
	if err := sp.flushErr(); err != nil {
		t.Fatalf("subsequent flush: %v", err)
	}
	stAfter, err := loadState(sp.db, filepath.Dir(r.path))
	if err != nil {
		t.Fatal(err)
	}
	if stAfter.Seq != st.Seq || stAfter.Threads[th.ID] == nil || !slices.Equal(stAfter.Threads[th.ID].Triggers, th.Triggers) {
		t.Fatalf("subsequent flush diverged: after=%+v want_seq=%d want_triggers=%v", stAfter.Threads[th.ID], st.Seq, th.Triggers)
	}
}

func TestPeerReceiptAdviseRollbackKeepsThreadAndRouterQuiet(t *testing.T) {
	r := newPeerReceiptTest(t, "advise", "ask")
	sp := r.sp
	sp.mu.Lock()
	thread := sp.threadLocked(r.thread())
	thread.LastAt = time.Now().Add(-time.Hour)
	thread.Subscribers = []string{"worker"}
	thread.Triggers = make([]string, 1, 4)
	thread.Triggers[0] = "t1"
	thread.Triggers[:cap(thread.Triggers)][1] = "sentinel"
	sp.st.Seq = 1
	sp.changedLocked()
	sp.mu.Unlock()
	if err := sp.flushErr(); err != nil {
		t.Fatal(err)
	}
	before := *thread
	before.Triggers = slices.Clone(thread.Triggers)
	before.Subscribers = slices.Clone(thread.Subscribers)
	generation := sp.sseGeneration()
	execPeerTestSQL(t, sp.db, `CREATE TRIGGER fail_advise BEFORE INSERT ON peer_messages
		BEGIN SELECT RAISE(ABORT, 'write failure'); END`)
	if w := r.post(); w.Code != http.StatusInternalServerError {
		t.Fatalf("failed receipt: HTTP %d %s", w.Code, w.Body)
	}
	if sp.st.Threads[thread.ID] != thread || !reflect.DeepEqual(*thread, before) || thread.Triggers[:cap(thread.Triggers)][1] != "sentinel" ||
		sp.st.Seq != 1 || len(sp.st.Triggers) != 0 || len(sp.st.Entries) != 0 || sp.sseGeneration() != generation ||
		sp.routerDebounceTimer != nil || !sp.routerDebounceDueAt.IsZero() || len(sp.routerWakeCh) != 0 {
		t.Fatalf("rollback leaked live state: thread=%+v seq=%d", thread, sp.st.Seq)
	}
	st, err := loadState(sp.db, filepath.Dir(r.path))
	if err != nil {
		t.Fatal(err)
	}
	dbThread := st.Threads[thread.ID]
	if dbThread == nil || dbThread.Title != before.Title || !dbThread.LastAt.Equal(before.LastAt) ||
		!slices.Equal(dbThread.Triggers, before.Triggers) || !slices.Equal(dbThread.Subscribers, before.Subscribers) ||
		st.Seq != 1 || len(st.Triggers) != 0 || len(st.Entries) != 0 || sp.peers.hasPeerMessage(r.msg.MsgID) {
		t.Fatalf("rollback changed persisted state: thread=%+v seq=%d", dbThread, st.Seq)
	}

	execPeerTestSQL(t, sp.db, "DROP TRIGGER fail_advise")
	if w := r.post(); w.Code != http.StatusAccepted {
		t.Fatalf("retry: HTTP %d %s", w.Code, w.Body)
	}
	select {
	case <-sp.routerWakeCh: // Super.Run consumes this to tick the Router.
	case <-time.After(routerDebounceBackground + 5*time.Second):
		t.Fatal("committed advise receipt did not wake the Router")
	}
	r.checkRows(t, 1)
	tr := sp.st.Triggers[0]
	after := sp.st.Threads[thread.ID]
	if tr.Status != "queued" || !slices.Equal(tr.Targets, []string{routerName}) ||
		!slices.Equal(after.Triggers, []string{"t1", tr.ID}) || !slices.Equal(after.Subscribers, before.Subscribers) ||
		after.Title != r.msg.Subject {
		t.Fatalf("committed advise receipt: trigger=%+v thread=%+v", tr, after)
	}
}

func TestPeerReceiptConflictDoesNotBlockPullBatch(t *testing.T) {
	for _, name := range []string{"outbound_id", "cross_peer_id", "different_thread", "duplicate_in_different_thread"} {
		t.Run(name, func(t *testing.T) {
			r := newPeerReceiptTest(t, "advise", "ask")
			pm := r.sp.peers
			conflict := r.msg
			if name == "duplicate_in_different_thread" {
				if w := r.post(); w.Code != http.StatusAccepted {
					t.Fatalf("seed receipt: HTTP %d %s", w.Code, w.Body)
				}
				conflict.TopicID = "other-thread"
			} else {
				rec := PeerMessage{
					MsgID: conflict.MsgID, PeerID: r.pal.ID, TopicID: conflict.TopicID, Thread: r.thread(),
					Direction: "in", Kind: conflict.Kind, Status: "received", CreatedAt: time.Now(),
				}
				switch name {
				case "outbound_id":
					rec.Direction, rec.Status = "out", "delivered"
				case "cross_peer_id":
					rec.PeerID, rec.Thread = "p_other", "peer:p_other:"+rec.TopicID
				case "different_thread":
					rec.TopicID, rec.Thread = "other-thread", r.source()+":other-thread"
				}
				if err := pm.insertPeerMessage(rec); err != nil {
					t.Fatal(err)
				}
			}
			before, err := pm.findPeerMessage(conflict.MsgID)
			if err != nil || before == nil {
				t.Fatalf("read seeded message: %v, %v", before, err)
			}
			seq := r.sp.st.Seq
			r.event = peerReceiptEvent(t, conflict)
			if w := r.post(); w.Code != http.StatusConflict {
				t.Fatalf("push conflict: HTTP %d %s", w.Code, w.Body)
			}
			if r.sp.st.Seq != seq {
				t.Fatal("conflicting push created timeline state")
			}

			valid := r.msg
			valid.MsgID = "pmsg_after_conflict"
			batch := []PeerOutboxEvent{r.event, peerReceiptEvent(t, valid)}
			acked, limited, stopped, transient := pm.consumePollEvents(r.pal.ID, batch)
			if !slices.Equal(acked, []string{batch[0].ID, batch[1].ID}) || limited || stopped || transient {
				t.Fatalf("pull batch: ack=%v limited=%v stopped=%v transient=%v", acked, limited, stopped, transient)
			}
			after, err := pm.findPeerMessage(conflict.MsgID)
			if err != nil || !reflect.DeepEqual(before, after) || r.sp.st.Seq != seq+2 {
				t.Fatalf("pull conflict changed receipt: before=%+v after=%+v err=%v seq=%d", before, after, err, r.sp.st.Seq)
			}
			got, err := pm.findPeerMessage(valid.MsgID)
			if err != nil || got == nil || got.Status != "received" || got.TriggerID == "" || got.EntryID == "" {
				t.Fatalf("next inbox event missing: %+v, %v", got, err)
			}
		})
	}
}

func TestPeerReceiptWriterDeadline(t *testing.T) {
	for _, lock := range []string{"connection_pool", "sqlite_writer"} {
		t.Run(lock, func(t *testing.T) {
			r := newPeerReceiptTest(t, "advise", "ask")
			db := r.sp.db
			lockedDB := db
			if lock == "sqlite_writer" {
				var err error
				lockedDB, err = sql.Open("sqlite", r.path)
				if err != nil {
					t.Fatal(err)
				}
				defer lockedDB.Close()
			}
			conn, err := lockedDB.Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if lock == "sqlite_writer" {
				if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
					t.Fatal(err)
				}
			}
			const timeout = 550 * time.Millisecond
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			rec := PeerMessage{MsgID: r.msg.MsgID, PeerID: r.pal.ID, Thread: r.thread(), CreatedAt: time.Now()}
			done := make(chan error, 1)
			go func() {
				r.sp.flushMu.Lock()
				defer r.sp.flushMu.Unlock()
				r.sp.mu.Lock()
				defer r.sp.mu.Unlock()
				_, err := r.sp.peers.saveInboundLocked(ctx, r.pal, r.source(), rec, r.msg.Subject, "")
				done <- err
			}()
			select {
			case err := <-done:
				var sqliteErr *sqlite.Error
				switch {
				case lock == "connection_pool" && errors.Is(err, context.DeadlineExceeded):
				case lock == "sqlite_writer" && errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_BUSY && strings.Contains(err.Error(), "begin peer receipt"):
				default:
					t.Fatalf("unexpected receipt failure: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("receipt did not respect its deadline")
			}
			if lock == "sqlite_writer" {
				if _, err := conn.ExecContext(t.Context(), "ROLLBACK"); err != nil {
					t.Fatal(err)
				}
			}
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
			var busyTimeout int
			if err := r.sp.db.QueryRow(`PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil || busyTimeout != 5000 {
				t.Fatalf("busy_timeout after deadline = %d, err=%v; want 5000", busyTimeout, err)
			}
			r.checkRows(t, 0)
			if w := r.post(); w.Code != http.StatusAccepted {
				t.Fatalf("retry after lock release: HTTP %d %s", w.Code, w.Body)
			}
			r.checkReceipt(t)
		})
	}
}

func TestPeerReceiptRepairsLegacyDedup(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		trigger bool
		entry   bool
		message bool
	}{
		{name: "dedup_only"},
		{name: "dedup_and_trigger", trigger: true},
		{name: "dedup_and_timeline", trigger: true, entry: true},
		{name: "message_without_timeline", message: true},
		{name: "complete_receipt", trigger: true, entry: true, message: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPeerReceiptTest(t, "advise", "ask")
			db := r.sp.db
			execPeerTestSQL(t, db, `INSERT INTO integration_dedup(source,dedup_key,seen_at) VALUES(?,?,?)`,
				r.source(), r.msg.MsgID, time.Now().Unix())
			trigID, entryID := "t1", "e2"
			if tc.trigger {
				// Simulate the old receiver persisting state after its message insert failed.
				tr := r.sp.IngestIntegration(r.source(), r.thread(), r.pal.Name, r.msg.Body,
					r.source()+":"+r.msg.MsgID, routerName, r.thread(), "respond")
				trigID = tr.ID
				if tc.entry {
					r.sp.mu.Lock()
					entryID = r.sp.addEntryLocked("event", mainThread, r.msg.Subject, r.thread(), "info").ID
					tr.Entry = entryID
					r.sp.mu.Unlock()
				}
				if err := r.sp.flushErr(); err != nil {
					t.Fatal(err)
				}
			}
			if tc.message {
				if err := r.sp.peers.insertPeerMessage(PeerMessage{
					MsgID: r.msg.MsgID, PeerID: r.pal.ID, TopicID: r.msg.TopicID, Thread: r.thread(), Direction: "in",
					Kind: r.msg.Kind, Subject: r.msg.Subject, Body: r.msg.Body, TriggerID: trigID, EntryID: entryID,
					Status: "received", CreatedAt: time.Now(),
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			r.open(t)

			wantCode := http.StatusAccepted
			if tc.entry {
				wantCode = http.StatusOK
			}
			if w := r.post(); w.Code != wantCode {
				t.Fatalf("legacy retry: HTTP %d %s; want %d", w.Code, w.Body, wantCode)
			}
			r.checkReceipt(t)
		})
	}
}

func TestPeerReceiptProcessExitBeforeCommit(t *testing.T) {
	const childDB = "COLLIE_TEST_PEER_RECEIPT_EXIT_DB"
	const exitCode = 42
	if path := os.Getenv(childDB); path != "" {
		sqlite.MustRegisterScalarFunction("test_exit_before_commit", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			os.Exit(exitCode)
			return nil, nil
		})
		r := &peerReceiptTest{path: path}
		r.open(t)
		pal, err := r.sp.peers.GetPeer("p_sender")
		if err != nil || pal == nil {
			t.Fatalf("load sender: %+v, %v", pal, err)
		}
		resp, code := r.sp.peers.HandleInbound(pal, PeerInboxPayload{
			MsgID: "pmsg_atomic", TopicID: "atomic-inbox", Kind: "ask", Subject: "Atomic inbox", Body: "One delivery",
			SentAt: time.Now().Format(time.RFC3339Nano),
		})
		t.Fatalf("expected process exit during receipt transaction, got HTTP %d %v", code, resp)
	}
	r := newPeerReceiptTest(t, "advise", "ask")
	execPeerTestSQL(t, r.sp.db, `CREATE TRIGGER crash_receipt AFTER UPDATE OF avatar ON peers
		BEGIN SELECT test_exit_before_commit(); END`)
	if err := r.sp.db.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestPeerReceiptProcessExitBeforeCommit$")
	cmd.Env = append(os.Environ(), childDB+"="+r.path)
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != exitCode {
		t.Fatalf("expected child exit %d, got %v\n%s", exitCode, err, out)
	}
	r.open(t)
	r.checkRows(t, 0)
	execPeerTestSQL(t, r.sp.db, "DROP TRIGGER crash_receipt")
	if w := r.post(); w.Code != http.StatusAccepted {
		t.Fatalf("push retry: HTTP %d %s", w.Code, w.Body)
	}
	r.checkReceipt(t)
	if r.sp.st.Triggers[0].Status != "queued" {
		t.Fatal("message was not queued after restart")
	}
}
