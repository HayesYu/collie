package collie

import (
	"bytes"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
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
	raw, err := json.Marshal(r.msg)
	if err != nil {
		t.Fatal(err)
	}
	r.event = PeerOutboxEvent{ID: newPeerOutboxID(), Type: "inbox", Payload: raw}
	r.open(t)
	if err := r.sp.peers.savePeer(r.pal); err != nil {
		t.Fatal(err)
	}
	return r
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
				// The failed connection is discarded, including its PRAGMA state.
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
	t.Parallel()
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
