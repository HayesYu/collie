package collie

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"time"
)

func (pm *PeerManager) commitInbound(p *Peer, msg PeerInboxPayload, now time.Time) (map[string]any, int) {
	sp := pm.sp
	if pm.db == nil || sp == nil {
		return map[string]any{"error": "peer inbox unavailable"}, http.StatusServiceUnavailable
	}
	source := "peer:" + p.ID
	thread := source + ":" + msg.TopicID
	duplicateResponse := map[string]any{"ok": true, "msg_id": msg.MsgID, "thread": thread, "duplicate": true}
	subject := msg.Subject
	if subject == "" {
		subject = clip(oneLine(msg.Body), 80)
	}
	avatar := SanitizePeerAvatar(msg.Avatar)

	fail := func(err error) (map[string]any, int) {
		log.Printf("peer inbox %s: %v", p.ID, err)
		return map[string]any{"error": "could not save peer message"}, http.StatusInternalServerError
	}

	// Serialize with flush snapshots, and reserve IDs and the thread under
	// sp.mu through commit, as in chat deletion. An older flush must not
	// overwrite the committed sequence or thread.
	sp.flushMu.Lock()
	defer sp.flushMu.Unlock()
	recorded, duplicate, err := pm.priorInbound(p.ID, source, thread, msg.MsgID, now)
	if err != nil {
		return fail(err)
	}
	if duplicate {
		return duplicateResponse, http.StatusOK
	}

	pm.mu.Lock()
	pb, gb, fw := pm.peerBucketLocked(p.ID), pm.globalBucket, pm.foldWindow
	pm.mu.Unlock()

	sp.mu.Lock()
	defer sp.mu.Unlock()
	queued := 0
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" && t.Source == source {
			queued++
		}
	}
	if queued >= peerMaxQueuedPerPeer {
		return map[string]any{"error": "peer inbox queue full", "retry_after": 15}, http.StatusTooManyRequests
	}
	if !pb.allow(now) {
		if folded := pb.takeFolded(now, fw); folded > 0 {
			sum := fmt.Sprintf("好狗友 %s 触发频率限制，过去 1 分钟已折叠 %d 条来信", p.Name, folded)
			sp.ingestNotifyLocked(source, thread, p.Name, sum, fmt.Sprintf("peer-rl:%s:%d", p.ID, now.Unix()/60), thread, sum, "info")
		}
		return map[string]any{"error": "peer rate limited", "retry_after": 15}, http.StatusTooManyRequests
	}
	if !gb.allow(now) {
		return map[string]any{"error": "global peer inbox rate limited", "retry_after": 15}, http.StatusTooManyRequests
	}

	rec := PeerMessage{
		MsgID: msg.MsgID, PeerID: p.ID, TopicID: msg.TopicID, Thread: thread, Direction: "in",
		Kind: msg.Kind, Subject: subject, Body: msg.Body, InReplyTo: msg.InReplyTo,
		Status: "received", Hop: msg.Hop, CreatedAt: now,
	}
	received, err := pm.saveInboundLocked(p, source, rec, msg.Subject, avatar, recorded)
	if err != nil {
		return fail(err)
	}

	pm.invalidateSummaryCache()
	if received.entry == nil {
		sp.broadcastSSELocked()
		return duplicateResponse, http.StatusOK
	}
	sp.publishPeerReceiptLocked(received)
	return map[string]any{
		"ok": true, "msg_id": msg.MsgID, "thread": thread,
		"delivery": received.delivery, "trigger_id": received.trigger.ID,
	}, http.StatusAccepted
}

// Within the retry window, a legacy correspondence row needs a matching
// durable trigger to justify an ACK. Older receipts can outlive trigger GC.
func (pm *PeerManager) priorInbound(peerID, source, thread, msgID string, now time.Time) (recorded, duplicate bool, err error) {
	var samePeer, hasTrigger bool
	var storedThread string
	var createdAt int64
	err = pm.db.QueryRow(`SELECT m.peer_id = ? AND m.direction = 'in', m.thread, m.created_at,
		EXISTS(SELECT 1 FROM triggers t WHERE t.id=m.trigger_id AND t.source=?
			AND json_extract(t.data, '$.key')=? AND json_extract(t.data, '$.entry') <> '')
		FROM peer_messages m WHERE m.msg_id=?`, peerID, source, source+":"+msgID, msgID).
		Scan(&samePeer, &storedThread, &createdAt, &hasTrigger)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if !samePeer {
		return false, false, errors.New("peer message ID conflicts with existing correspondence")
	}
	if hasTrigger || createdAt < now.Add(-peerOutboxTTL).Unix() {
		return true, true, nil
	}
	if storedThread != thread {
		return false, false, errors.New("peer message ID conflicts with existing thread")
	}
	return true, false, nil
}

func (pm *PeerManager) saveInboundLocked(p *Peer, source string, rec PeerMessage, rawSubject, avatar string, recorded bool) (peerReceipt, error) {
	ctx := context.Background()
	conn, err := pm.db.Conn(ctx)
	if err != nil {
		return peerReceipt{}, err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return peerReceipt{}, err
	}
	// A failed SQLite COMMIT can leave the transaction open even though
	// database/sql marked Tx done. Discard the reserved connection on that
	// path so no other caller can inherit partially written rows.
	discardConn := func() { _ = conn.Raw(func(any) error { return driver.ErrBadConn }) }
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			discardConn()
		}
	}()

	sp := pm.sp
	previous, err := legacyPeerTrigger(tx, source, rec, recorded)
	if err != nil {
		return peerReceipt{}, err
	}
	if err := execPeerReceiptRow(tx, `INSERT INTO integration_dedup(source,dedup_key,seen_at) VALUES(?,?,?)
		ON CONFLICT(source,dedup_key) DO UPDATE SET seen_at=excluded.seen_at`, source, rec.MsgID, rec.CreatedAt.Unix()); err != nil {
		return peerReceipt{}, fmt.Errorf("dedup: %w", err)
	}
	// If the old receiver already persisted the trigger and its Entry link,
	// rebuild only the receipt. A missing link can be from the old flush
	// window between enqueueing and appending the timeline Entry.
	received := peerReceipt{trigger: previous}
	if previous == nil || previous.Entry == "" {
		th, err := sp.peerThreadForReceiptLocked(tx, rec.Thread)
		if err != nil {
			return peerReceipt{}, err
		}
		received = sp.preparePeerReceiptLocked(p, source, rec, rawSubject, th, previous)
		if err := received.saveState(tx); err != nil {
			return peerReceipt{}, err
		}
	}
	rec.TriggerID, rec.EntryID = received.trigger.ID, received.trigger.Entry
	if recorded {
		err = execPeerReceiptRow(tx, `UPDATE peer_messages SET trigger_id=?, entry_id=? WHERE msg_id=?`,
			rec.TriggerID, rec.EntryID, rec.MsgID)
	} else {
		err = expectPeerReceiptRow(pm.writePeerMessage(tx, rec))
	}
	if err != nil {
		return peerReceipt{}, fmt.Errorf("correspondence: %w", err)
	}
	now := rec.CreatedAt.Unix()
	if err := execPeerReceiptRow(tx, `UPDATE peers SET last_ok_at=?, last_active_at=?, updated_at=?, avatar=? WHERE id=?`,
		now, now, now, avatar, rec.PeerID); err != nil {
		return peerReceipt{}, fmt.Errorf("peer activity: %w", err)
	}
	if err := tx.Commit(); err != nil {
		discardConn()
		return peerReceipt{}, fmt.Errorf("commit: %w", err)
	}
	return received, nil
}

type peerReceipt struct {
	seq             int
	trigger         *Trigger
	entry           *Entry
	thread          *Thread
	delivery        string
	notifySummary   string
	wakeRouter      bool
	existingTrigger bool
}

func legacyPeerTrigger(tx *sql.Tx, source string, rec PeerMessage, recorded bool) (*Trigger, error) {
	if !recorded {
		var seen bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM integration_dedup WHERE source=? AND dedup_key=?)`,
			source, rec.MsgID).Scan(&seen); err != nil {
			return nil, fmt.Errorf("read legacy dedup: %w", err)
		}
		if !seen {
			return nil, nil
		}
	}
	// Old receivers could also flush state after losing the correspondence
	// write. Reuse an existing durable Trigger to avoid repeating delivery.
	key := source + ":" + rec.MsgID
	var raw string
	err := tx.QueryRow(`SELECT data FROM triggers WHERE thread=? AND source=?
		AND json_extract(data, '$.key')=? ORDER BY n DESC LIMIT 1`, rec.Thread, source, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read legacy trigger: %w", err)
	}
	var t Trigger
	if err := json.Unmarshal([]byte(raw), &t); err != nil {
		return nil, fmt.Errorf("decode legacy trigger: %w", err)
	}
	return &t, nil
}

func (sp *Super) preparePeerReceiptLocked(p *Peer, source string, rec PeerMessage, rawSubject string, th Thread, previous *Trigger) peerReceipt {
	thread, subject := rec.Thread, rec.Subject
	r := peerReceipt{delivery: p.Mode}

	msg := PeerInboxPayload{MsgID: rec.MsgID, Kind: rec.Kind, Subject: rawSubject, Body: rec.Body}
	guardedText := buildPeerGuardTextWithBin(sp.cliBin(), p, msg, thread)
	key := source + ":" + msg.MsgID
	seq := State{Seq: sp.st.Seq}
	t := &Trigger{
		Source: source, Thread: thread, From: p.Name, Text: guardedText,
		At: time.Now(), Action: "notify", Status: "done", Key: key, Ref: thread,
	}
	e := &Entry{Role: "event", Thread: mainThread, At: t.At, Ref: thread, Tone: "info"}
	switch {
	case previous != nil:
		if live := sp.st.trigger(previous.ID); live != nil {
			previous = live
		}
		prior := *previous
		t = &prior
		r.existingTrigger = true
		e.Text = formatPeerInboundSummary(p.Name, msg.Kind, subject)
	case msg.Kind == "ack":
		r.delivery = "ack"
		e.Text = formatPeerAckSummary(p.Name, subject)
	case p.Mode == "notify":
		e.Role, e.Tone = "collie", "peer-note"
		e.Text, r.notifySummary = buildPeerNotifyNote(p, rec.Kind, rec.TopicID, rawSubject, rec.Body)
	default:
		// Preserve integration routing, including the policy's existing
		// target and wake behavior before the explicit action override.
		t = sp.newTriggerLocked(source, thread, p.Name, guardedText, key, routerName, thread)
		r.wakeRouter = t.Status == "queued"
		t.Action, t.Status = "respond", "queued"
		e.Text = formatPeerInboundSummary(p.Name, msg.Kind, subject)
		e.At = time.Now()
	}
	if !r.existingTrigger {
		t.ID = seq.nextID("t")
		th.LastAt = t.At
		th.Triggers = append(slices.Clone(th.Triggers), t.ID)
	}
	e.ID = seq.nextID("e")
	t.Entry = e.ID
	r.seq = seq.Seq
	if t.Status == "queued" && th.Title == "" {
		th.Title = subject
	}
	r.trigger, r.entry, r.thread = t, e, &th
	return r
}

func (sp *Super) peerThreadForReceiptLocked(tx *sql.Tx, id string) (Thread, error) {
	if th := sp.st.Threads[id]; th != nil {
		return *th, nil
	}
	// Only the most recent threads are loaded on startup.
	var raw string
	err := tx.QueryRow(`SELECT data FROM threads WHERE id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{ID: id, Subscribers: []string{}, Triggers: []string{}}, nil
	}
	if err != nil {
		return Thread{}, fmt.Errorf("read thread: %w", err)
	}
	var th Thread
	if err := json.Unmarshal([]byte(raw), &th); err != nil {
		return Thread{}, fmt.Errorf("decode thread: %w", err)
	}
	return th, nil
}

func (sp *Super) publishPeerReceiptLocked(r peerReceipt) {
	sp.st.Seq = r.seq
	sp.st.Threads[r.thread.ID] = r.thread
	if !r.existingTrigger {
		sp.st.Triggers = append(sp.st.Triggers, r.trigger)
	} else if live := sp.st.trigger(r.trigger.ID); live != nil {
		live.Entry = r.entry.ID
	}
	sp.st.Entries = append(sp.st.Entries, r.entry)
	if r.notifySummary != "" && sp.queueNotifyWithOriginLocked("event", r.notifySummary, "info", nil, false, false) {
		sp.notifyBuf[len(sp.notifyBuf)-1].entryID = r.entry.ID
	}
	if r.wakeRouter {
		sp.wakeForTriggerLocked(r.trigger)
	}
	sp.changedLocked()
}

func (r peerReceipt) saveState(tx *sql.Tx) error {
	if err := execPeerReceiptRow(tx, upsertKVSQL, "seq", strconv.Itoa(r.seq)); err != nil {
		return fmt.Errorf("sequence: %w", err)
	}
	t, e, th := r.trigger, r.entry, r.thread
	tRaw, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("encode trigger: %w", err)
	}
	putTrigger := insertTriggerSQL
	if r.existingTrigger {
		putTrigger = upsertTriggerSQL
	}
	if err := execPeerReceiptRow(tx, putTrigger, t.ID, idNum(t.ID), t.At.Unix(), t.Status, t.Source, t.Thread, string(tRaw)); err != nil {
		return fmt.Errorf("trigger: %w", err)
	}
	eRaw, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode entry: %w", err)
	}
	if err := execPeerReceiptRow(tx, insertEntrySQL, e.ID, idNum(e.ID), e.At.Unix(), e.Thread, string(eRaw), 0, 0, "", "", 0); err != nil {
		return fmt.Errorf("entry: %w", err)
	}
	thRaw, err := json.Marshal(th)
	if err != nil {
		return fmt.Errorf("encode thread: %w", err)
	}
	if err := execPeerReceiptRow(tx, upsertThreadSQL, th.ID, th.LastAt.Unix(), string(thRaw)); err != nil {
		return fmt.Errorf("thread: %w", err)
	}
	if err := upsertSearchDoc(tx, searchDocForThread(th)); err != nil {
		return fmt.Errorf("thread search document: %w", err)
	}
	if searchEntryIndexable(e) {
		if err := upsertSearchDoc(tx, searchDocForEntry(e, nil)); err != nil {
			return fmt.Errorf("entry search document: %w", err)
		}
		for _, doc := range searchDocsForEntryFiles(e) {
			if err := upsertSearchDoc(tx, doc); err != nil {
				return fmt.Errorf("file search document: %w", err)
			}
		}
	}
	return nil
}

func execPeerReceiptRow(tx *sql.Tx, query string, args ...any) error {
	return expectPeerReceiptRow(tx.Exec(query, args...))
}

func expectPeerReceiptRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("expected one changed row, got %d", n)
	}
	return nil
}
