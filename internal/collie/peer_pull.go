package collie

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	peerLinkDirect     = "direct"
	peerLinkPullServer = "pull_server"
	peerLinkPullClient = "pull_client"

	peerOutboxTTL             = 7 * 24 * time.Hour
	peerOutboxMaxPerPeer      = 64
	peerOutboxMaxBytesPerPeer = 4 << 20 // 4 MB
	peerOutboxMaxGlobal       = 512
	peerOutboxMaxBytesGlobal  = 32 << 20 // 32 MB
	peerOutboxBatchLimit      = 10
	peerPollDefaultWaitSec    = 25
	peerPollMaxWaitSec        = 30
	peerPollAckMaxIDs         = 64
	peerPollOnlineWindow      = 40 * time.Second
	peerPollLastOKFlushEvery  = 60 * time.Second
	peerMaxPendingIncoming    = 20
	peerPairAcceptRatePerMin  = 10.0
	peerPairAcceptBurst       = 10.0
	peerPollClientTimeout     = 35 * time.Second
	peerPollMaxRespBytes      = 2 << 20
	peerPollRetry429Delay     = 15 * time.Second
	peerPollPausedDelay       = 45 * time.Second
)

var errPeerOutboxFull = errors.New("peer outbox full")

// PeerOutboxEvent is one transient downstream event returned by GET /api/peer/poll.
type PeerOutboxEvent struct {
	Seq       int64           `json:"-"`
	ID        string          `json:"id"`
	Type      string          `json:"type"` // activate | inbox | card | revoke
	Payload   json.RawMessage `json:"payload"`
	CreatedAt int64           `json:"created_at"`
}

type peerPollResp struct {
	Events  []PeerOutboxEvent `json:"events"`
	HasMore bool              `json:"has_more"`
}

type pollWakeKind int

const (
	pollWakeEvent pollWakeKind = iota + 1
	pollWakeRevoke
)

type pollWakeSignal struct {
	kind   pollWakeKind
	reason string
}

type pollWaiter struct {
	ch       chan pollWakeSignal
	replaced chan struct{}
	closed   bool
}

func (w *pollWaiter) closeReplacedLocked() {
	if w != nil && !w.closed {
		w.closed = true
		close(w.replaced)
	}
}

type peerPoller struct {
	peerID string
	cancel context.CancelFunc
}

func normalizePeerLinkMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case peerLinkPullServer:
		return peerLinkPullServer
	case peerLinkPullClient:
		return peerLinkPullClient
	default:
		return peerLinkDirect
	}
}

func hasNonLoopbackAddr(addrs []string) bool {
	for _, a := range addrs {
		if classifyPeerAddr(a) != peerAddrLoopback {
			return true
		}
	}
	return false
}

func newPeerOutboxID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return "po_" + hex.EncodeToString(b)
}

func formatPeerOfflineAgo(d time.Duration) string {
	if d < time.Minute {
		return "刚刚"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分钟前", int(d/time.Minute))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d 小时前", int(d/time.Hour))
	}
	return fmt.Sprintf("%d 天前", int(d/(24*time.Hour)))
}

func jitterDuration(base time.Duration) time.Duration {
	if base <= 0 {
		return 0
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	// Map to [0.8, 1.2) (±20% jitter).
	frac := float64(binary.LittleEndian.Uint64(b[:])%10000) / 10000.0
	factor := 0.8 + 0.4*frac
	return time.Duration(float64(base) * factor)
}

func (pm *PeerManager) allowPairAccept(now time.Time) bool {
	if pm == nil {
		return true
	}
	pm.mu.Lock()
	b := pm.pairAcceptBucket
	pm.mu.Unlock()
	if b == nil {
		return true
	}
	return b.allow(now)
}

func (pm *PeerManager) countPendingIncoming() int {
	if pm == nil || pm.db == nil {
		return 0
	}
	var n int
	_ = pm.db.QueryRow(`SELECT COUNT(*) FROM peers WHERE status = 'pending_incoming'`).Scan(&n)
	return n
}

func (pm *PeerManager) wakePollWaiter(peerID string, sig pollWakeSignal) {
	if pm == nil || peerID == "" {
		return
	}
	pm.mu.Lock()
	w := pm.pollWaiters[peerID]
	if w != nil {
		select {
		case w.ch <- sig:
		default:
		}
	}
	pm.mu.Unlock()
}

func (pm *PeerManager) closePollWaiter(peerID string) {
	if pm == nil || peerID == "" {
		return
	}
	pm.mu.Lock()
	if w := pm.pollWaiters[peerID]; w != nil {
		w.closeReplacedLocked()
		delete(pm.pollWaiters, peerID)
	}
	pm.mu.Unlock()
}

func (pm *PeerManager) isPullOnlineLocked(peerID string, now time.Time) bool {
	if pm.pollWaiters[peerID] != nil {
		return true
	}
	win := pm.pollOnlineWindow
	if win <= 0 {
		win = peerPollOnlineWindow
	}
	if t, ok := pm.lastPollAt[peerID]; ok && !t.IsZero() {
		delta := now.Sub(t)
		if delta >= -win && delta <= win {
			return true
		}
	}
	if pm.clientPollOnline[peerID] {
		return true
	}
	return false
}

func (pm *PeerManager) isPullOnline(peerID string) bool {
	if pm == nil || peerID == "" {
		return false
	}
	now := pm.now()
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return pm.isPullOnlineLocked(peerID, now)
}

func (pm *PeerManager) activePollerCount() int {
	if pm == nil {
		return 0
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return len(pm.pollers)
}

func (pm *PeerManager) activeWaiterCount() int {
	if pm == nil {
		return 0
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return len(pm.pollWaiters)
}

func (pm *PeerManager) pollWaitSeconds() int {
	pm.mu.Lock()
	w := pm.pollWaitSec
	pm.mu.Unlock()
	if w <= 0 {
		return peerPollDefaultWaitSec
	}
	if w > peerPollMaxWaitSec {
		return peerPollMaxWaitSec
	}
	return w
}

func (pm *PeerManager) pollRetry429Duration() time.Duration {
	pm.mu.Lock()
	d := pm.pollRetry429
	pm.mu.Unlock()
	if d > 0 {
		return d
	}
	return peerPollRetry429Delay
}

func (pm *PeerManager) pollPausedDuration() time.Duration {
	pm.mu.Lock()
	d := pm.pollPausedInterval
	pm.mu.Unlock()
	if d > 0 {
		return d
	}
	return peerPollPausedDelay
}

func (pm *PeerManager) pollBackoffBaseDuration() time.Duration {
	pm.mu.Lock()
	d := pm.pollBackoffBase
	pm.mu.Unlock()
	if d > 0 {
		return d
	}
	return time.Second
}

// ---------------------------------------------------------------- peer_outbox persistence

func pruneExpiredOutboxTx(tx *sql.Tx, nowUnix int64) (int, error) {
	rows, err := tx.Query(`SELECT DISTINCT msg_id FROM peer_outbox WHERE expires_at <= ? AND msg_id != ''`, nowUnix)
	if err != nil {
		return 0, err
	}
	var expiredMsgIDs []string
	for rows.Next() {
		var mid string
		if rows.Scan(&mid) == nil && mid != "" {
			expiredMsgIDs = append(expiredMsgIDs, mid)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, mid := range expiredMsgIDs {
		if _, err := tx.Exec(`UPDATE peer_messages SET status = 'expired' WHERE msg_id = ? AND status = 'queued'`, mid); err != nil {
			return 0, err
		}
	}
	res, err := tx.Exec(`DELETE FROM peer_outbox WHERE expires_at <= ?`, nowUnix)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (pm *PeerManager) pruneExpiredOutbox() int {
	if pm == nil || pm.db == nil {
		return 0
	}
	nowUnix := pm.now().Unix()
	tx, err := pm.db.Begin()
	if err != nil {
		return 0
	}
	defer tx.Rollback()
	n, err := pruneExpiredOutboxTx(tx, nowUnix)
	if err != nil || n == 0 {
		return 0
	}
	if err := tx.Commit(); err != nil {
		return 0
	}
	pm.notifyChanged()
	return n
}

func checkOutboxQuotaTx(tx *sql.Tx, peerID string, addBytes int64) error {
	if addBytes > peerMaxReqBytes {
		return fmt.Errorf("事件载荷超过 256 KB 限制")
	}
	var peerCount int
	var peerBytes int64
	if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(CAST(payload AS BLOB))), 0) FROM peer_outbox WHERE peer_id = ?`, peerID).
		Scan(&peerCount, &peerBytes); err != nil {
		return err
	}
	if peerCount >= peerOutboxMaxPerPeer || peerBytes+addBytes > peerOutboxMaxBytesPerPeer {
		return fmt.Errorf("%w: 该好友暂存信箱已满（上限 %d 条 / 4 MB），请待对方上线后重试", errPeerOutboxFull, peerOutboxMaxPerPeer)
	}
	var globalCount int
	var globalBytes int64
	if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(LENGTH(CAST(payload AS BLOB))), 0) FROM peer_outbox`).
		Scan(&globalCount, &globalBytes); err != nil {
		return err
	}
	if globalCount >= peerOutboxMaxGlobal || globalBytes+addBytes > peerOutboxMaxBytesGlobal {
		return fmt.Errorf("%w: 本机暂存信箱总量已达上限（%d 条 / 32 MB），请稍后再试", errPeerOutboxFull, peerOutboxMaxGlobal)
	}
	return nil
}

func (pm *PeerManager) enqueueOutboxInbox(peerID, msgID string, payload []byte, msg PeerMessage) error {
	if pm == nil || pm.db == nil {
		return errors.New("peer db unavailable")
	}
	now := pm.now()
	nowUnix := now.Unix()
	expUnix := now.Add(peerOutboxTTL).Unix()
	ts := msg.CreatedAt.Unix()
	if msg.CreatedAt.IsZero() {
		ts = nowUnix
	}

	tx, err := pm.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := pruneExpiredOutboxTx(tx, nowUnix); err != nil {
		return err
	}
	if err := checkOutboxQuotaTx(tx, peerID, int64(len(payload))); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO peer_outbox(id, peer_id, event_type, msg_id, payload, created_at, expires_at)
		VALUES(?,?,?,?,?,?,?)`,
		newPeerOutboxID(), peerID, "inbox", msgID, string(payload), nowUnix, expUnix,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT OR IGNORE INTO peer_messages(msg_id, peer_id, topic_id, thread, direction, kind, subject, body, in_reply_to, trigger_id, entry_id, status, hop, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		msg.MsgID, msg.PeerID, msg.TopicID, msg.Thread, msg.Direction, msg.Kind, msg.Subject, msg.Body,
		msg.InReplyTo, msg.TriggerID, msg.EntryID, msg.Status, msg.Hop, ts,
	); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	pm.wakePollWaiter(peerID, pollWakeSignal{kind: pollWakeEvent})
	return nil
}

func (pm *PeerManager) enqueueOutboxCard(peerID string, payload []byte) error {
	if pm == nil || pm.db == nil {
		return errors.New("peer db unavailable")
	}
	now := pm.now()
	nowUnix := now.Unix()
	expUnix := now.Add(peerOutboxTTL).Unix()

	tx, err := pm.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := pruneExpiredOutboxTx(tx, nowUnix); err != nil {
		return err
	}
	// Coalesce unacked card updates per peer so repeated avatar edits never pile up.
	if _, err := tx.Exec(`DELETE FROM peer_outbox WHERE peer_id = ? AND event_type = 'card'`, peerID); err != nil {
		return err
	}
	if err := checkOutboxQuotaTx(tx, peerID, int64(len(payload))); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO peer_outbox(id, peer_id, event_type, msg_id, payload, created_at, expires_at)
		VALUES(?,?,?,?,?,?,?)`,
		newPeerOutboxID(), peerID, "card", "", string(payload), nowUnix, expUnix,
	); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	pm.wakePollWaiter(peerID, pollWakeSignal{kind: pollWakeEvent})
	return nil
}

func (pm *PeerManager) ackOutboxEvents(peerID string, ids []string) (int, error) {
	if pm == nil || pm.db == nil || len(ids) == 0 {
		return 0, nil
	}
	tx, err := pm.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	acked := 0
	for _, id := range ids {
		var msgID string
		err := tx.QueryRow(`SELECT msg_id FROM peer_outbox WHERE peer_id = ? AND id = ?`, peerID, id).Scan(&msgID)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return 0, err
		}
		res, err := tx.Exec(`DELETE FROM peer_outbox WHERE peer_id = ? AND id = ?`, peerID, id)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			acked++
			if msgID != "" {
				if _, err := tx.Exec(`UPDATE peer_messages SET status = 'delivered' WHERE msg_id = ? AND peer_id = ? AND status = 'queued'`, msgID, peerID); err != nil {
					return 0, err
				}
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return acked, nil
}

func (pm *PeerManager) fetchOutboxBatch(peerID string, limit int) ([]PeerOutboxEvent, bool, error) {
	if pm == nil || pm.db == nil {
		return nil, false, nil
	}
	if limit <= 0 {
		limit = peerOutboxBatchLimit
	}
	pm.pruneExpiredOutbox()
	nowUnix := pm.now().Unix()
	rows, err := pm.db.Query(`
		SELECT seq, id, event_type, payload, created_at
		FROM peer_outbox
		WHERE peer_id = ? AND expires_at > ?
		ORDER BY seq ASC
		LIMIT ?`, peerID, nowUnix, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	out := make([]PeerOutboxEvent, 0, limit)
	hasMore := false
	for rows.Next() {
		var ev PeerOutboxEvent
		var rawPayload string
		if err := rows.Scan(&ev.Seq, &ev.ID, &ev.Type, &rawPayload, &ev.CreatedAt); err != nil {
			return nil, false, err
		}
		if len(out) >= limit {
			hasMore = true
			break
		}
		if json.Valid([]byte(rawPayload)) {
			ev.Payload = json.RawMessage(rawPayload)
		} else {
			ev.Payload = json.RawMessage(`{}`)
		}
		out = append(out, ev)
	}
	return out, hasMore, rows.Err()
}

func (pm *PeerManager) outboxCountsByPeer() map[string]int {
	out := map[string]int{}
	if pm == nil || pm.db == nil {
		return out
	}
	pm.pruneExpiredOutbox()
	nowUnix := pm.now().Unix()
	rows, err := pm.db.Query(`SELECT peer_id, COUNT(*) FROM peer_outbox WHERE event_type = 'inbox' AND expires_at > ? GROUP BY peer_id`, nowUnix)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var pid string
		var cnt int
		if rows.Scan(&pid, &cnt) == nil {
			out[pid] = cnt
		}
	}
	return out
}

func (pm *PeerManager) outboxPendingForPeer(peerID string) int {
	if pm == nil || pm.db == nil || peerID == "" {
		return 0
	}
	pm.pruneExpiredOutbox()
	var cnt int
	_ = pm.db.QueryRow(`SELECT COUNT(*) FROM peer_outbox WHERE peer_id = ? AND event_type = 'inbox' AND expires_at > ?`, peerID, pm.now().Unix()).Scan(&cnt)
	return cnt
}

func (pm *PeerManager) touchPeerLastOK(peerID string, force bool) {
	if pm == nil || pm.db == nil || peerID == "" {
		return
	}
	now := pm.now()
	shouldWrite := force
	pm.mu.Lock()
	if !shouldWrite {
		last := pm.lastPollDBSync[peerID]
		if last.IsZero() || now.Sub(last) >= peerPollLastOKFlushEvery {
			shouldWrite = true
		}
	}
	if shouldWrite {
		pm.lastPollDBSync[peerID] = now
	}
	pm.mu.Unlock()
	if shouldWrite {
		_, _ = pm.db.Exec(`UPDATE peers SET last_ok_at=? WHERE id=?`, now.Unix(), peerID)
	}
}

// ---------------------------------------------------------------- GET /api/peer/poll (server side)

func parsePollAckParam(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		id := strings.TrimSpace(s)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) > peerPollAckMaxIDs {
			return nil, fmt.Errorf("too many ack ids (max %d)", peerPollAckMaxIDs)
		}
	}
	return out, nil
}

func parsePollWaitParam(raw string) int {
	s := strings.TrimSpace(raw)
	if s == "" {
		return peerPollDefaultWaitSec
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return peerPollDefaultWaitSec
	}
	if n < 0 {
		return 0
	}
	if n > peerPollMaxWaitSec {
		return peerPollMaxWaitSec
	}
	return n
}

func makeSyntheticRevokeEvent(reason string, nowUnix int64) PeerOutboxEvent {
	b, _ := json.Marshal(map[string]string{"reason": orStr(strings.TrimSpace(reason), "revoked")})
	return PeerOutboxEvent{
		ID:        newPeerOutboxID(),
		Type:      "revoke",
		Payload:   json.RawMessage(b),
		CreatedAt: nowUnix,
	}
}

func (s *Server) peerPoll(w http.ResponseWriter, r *http.Request) {
	p := peerFromCtx(r)
	if p == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	s.sup.peerManager().HandlePoll(w, r, p)
}

// HandlePoll serves `GET /api/peer/poll?wait=25&ack=po_1,po_2` on pull_server
// hubs. Piggybacked ACKs are applied transactionally before waiting, strictly
// blocked while the peer is still `pending_incoming`.
func (pm *PeerManager) HandlePoll(w http.ResponseWriter, r *http.Request, p *Peer) {
	if pm == nil || p == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	if normalizePeerLinkMode(p.LinkMode) != peerLinkPullServer {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer not in pull mode"})
		return
	}
	ackIDs, err := parsePollAckParam(r.URL.Query().Get("ack"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	// Hard pre-approval boundary: pending_incoming peers must never mutate or
	// acknowledge outbox rows.
	if p.Status == "pending_incoming" && len(ackIDs) > 0 {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer pending approval"})
		return
	}
	waitSec := parsePollWaitParam(r.URL.Query().Get("wait"))

	// Process piggybacked ACK immediately for active peers (single-endpoint
	// confirmation before entering any long-poll wait).
	if p.Status == "active" && len(ackIDs) > 0 {
		acked, ackErr := pm.ackOutboxEvents(p.ID, ackIDs)
		if ackErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": ackErr.Error()})
			return
		}
		if acked > 0 {
			pm.touchPeerLastOK(p.ID, true)
			pm.notifyChanged()
		}
	}

	// Register this waiter BEFORE checking DB outbox to eliminate lost-wakeup
	// races with concurrent ApprovePeer / SendToPeer / RejectPeer calls.
	now := pm.now()
	waiter := &pollWaiter{
		ch:       make(chan pollWakeSignal, 1),
		replaced: make(chan struct{}),
	}
	pm.mu.Lock()
	if pm.stopped {
		pm.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	wasOnline := pm.isPullOnlineLocked(p.ID, now)
	if old := pm.pollWaiters[p.ID]; old != nil {
		old.closeReplacedLocked()
	}
	pm.pollWaiters[p.ID] = waiter
	pm.lastPollAt[p.ID] = now
	pm.mu.Unlock()

	if p.Status == "active" {
		pm.touchPeerLastOK(p.ID, false)
	}
	if !wasOnline {
		pm.notifyChanged()
	}

	revoked := false
	clientAborted := false
	dropOnlineLease := false
	defer func() {
		wentOffline := false
		pm.mu.Lock()
		isActiveWaiter := pm.pollWaiters[p.ID] == waiter
		if isActiveWaiter {
			delete(pm.pollWaiters, p.ID)
		}
		switch {
		case revoked:
			delete(pm.lastPollAt, p.ID)
			delete(pm.lastPollDBSync, p.ID)
		case (clientAborted || dropOnlineLease) && isActiveWaiter:
			// Client cancelled the in-flight long-poll (e.g. local pause or
			// clean shutdown) or peer was paused/blocked; drop the in-memory
			// online lease immediately so PingPeer and UI dots reflect offline
			// state without waiting 40s.
			delete(pm.lastPollAt, p.ID)
			wentOffline = true
		case !clientAborted && isActiveWaiter:
			pm.lastPollAt[p.ID] = pm.now()
		}
		pm.mu.Unlock()
		if wentOffline {
			pm.notifyChanged()
		}
	}()

	// Re-check persisted peer status and deliver any queued events immediately.
	cur, err := pm.GetPeer(p.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if cur == nil {
		revoked = true
		writeJSON(w, http.StatusOK, peerPollResp{
			Events:  []PeerOutboxEvent{makeSyntheticRevokeEvent("revoked", pm.now().Unix())},
			HasMore: false,
		})
		return
	}
	switch cur.Status {
	case "paused":
		dropOnlineLease = true
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer paused"})
		return
	case "blocked":
		dropOnlineLease = true
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "peer blocked"})
		return
	case "active":
		events, hasMore, err := pm.fetchOutboxBatch(p.ID, peerOutboxBatchLimit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if len(events) > 0 {
			pm.touchPeerLastOK(p.ID, true)
			writeJSON(w, http.StatusOK, peerPollResp{Events: events, HasMore: hasMore})
			return
		}
	case "pending_incoming":
		// Never read or expose outbox events while pending approval.
	default:
		revoked = true
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "peer revoked"})
		return
	}

	if waitSec <= 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	timer := time.NewTimer(time.Duration(waitSec) * time.Second)
	defer timer.Stop()

	select {
	case <-waiter.replaced:
		w.WriteHeader(http.StatusNoContent)
		return
	case sig := <-waiter.ch:
		select {
		case <-waiter.replaced:
			w.WriteHeader(http.StatusNoContent)
			return
		default:
		}
		if sig.kind == pollWakeRevoke {
			revoked = true
			writeJSON(w, http.StatusOK, peerPollResp{
				Events:  []PeerOutboxEvent{makeSyntheticRevokeEvent(sig.reason, pm.now().Unix())},
				HasMore: false,
			})
			return
		}
		cur, err := pm.GetPeer(p.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if cur == nil {
			revoked = true
			writeJSON(w, http.StatusOK, peerPollResp{
				Events:  []PeerOutboxEvent{makeSyntheticRevokeEvent("revoked", pm.now().Unix())},
				HasMore: false,
			})
			return
		}
		if cur.Status != "active" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		events, hasMore, err := pm.fetchOutboxBatch(p.ID, peerOutboxBatchLimit)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		if len(events) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		pm.touchPeerLastOK(p.ID, true)
		writeJSON(w, http.StatusOK, peerPollResp{Events: events, HasMore: hasMore})
		return
	case <-timer.C:
		w.WriteHeader(http.StatusNoContent)
		return
	case <-r.Context().Done():
		clientAborted = true
		return
	}
}

// ---------------------------------------------------------------- pull_client background pollers

// Start launches background long-poll workers for every eligible pull_client
// peer and enables automatic reconciliation on state changes.
func (pm *PeerManager) Start(ctx context.Context) {
	if pm == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pm.mu.Lock()
	if pm.started {
		pm.mu.Unlock()
		return
	}
	pm.pollerCtx, pm.pollerCancel = context.WithCancel(ctx)
	pm.started = true
	pm.stopped = false
	pm.mu.Unlock()

	pm.reconcilePollers()
}

// Stop cancels all active client pollers and server-side poll waiters and waits
// up to timeout for all poller goroutines to exit cleanly.
func (pm *PeerManager) Stop(timeout time.Duration) {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	pm.stopped = true
	pm.started = false
	cancel := pm.pollerCancel
	pm.pollerCancel = nil
	for pid, w := range pm.pollWaiters {
		w.closeReplacedLocked()
		delete(pm.pollWaiters, pid)
	}
	for pid, pl := range pm.pollers {
		pl.cancel()
		delete(pm.pollers, pid)
	}
	for pid := range pm.clientPollOnline {
		delete(pm.clientPollOnline, pid)
	}
	pm.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	done := make(chan struct{})
	go func() {
		pm.pollerWG.Wait()
		close(done)
	}()
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	select {
	case <-done:
	case <-time.After(timeout):
		log.Printf("peer pollers did not stop within %v", timeout)
	}
}

func (pm *PeerManager) reconcilePollers() {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	running := pm.started && !pm.stopped
	pm.mu.Unlock()
	if !running {
		return
	}

	_, _, enabled := pm.Identity()
	want := map[string]struct{}{}
	if enabled {
		if peers, err := pm.ListPeers(); err == nil {
			for _, p := range peers {
				if p == nil || normalizePeerLinkMode(p.LinkMode) != peerLinkPullClient {
					continue
				}
				if p.Status != "active" && p.Status != "pending_outgoing" {
					continue
				}
				if len(p.Addrs) == 0 {
					continue
				}
				if pm.secrets == nil || pm.secrets.GetKey("peer:"+p.ID, "outbound_token") == "" {
					continue
				}
				want[p.ID] = struct{}{}
			}
		}
	}

	pm.mu.Lock()
	if !pm.started || pm.stopped || pm.pollerCtx == nil {
		pm.mu.Unlock()
		return
	}
	for pid, pl := range pm.pollers {
		if _, keep := want[pid]; !keep {
			pl.cancel()
			delete(pm.pollers, pid)
			delete(pm.clientPollOnline, pid)
		}
	}
	for pid := range want {
		if _, exists := pm.pollers[pid]; !exists {
			pCtx, pCancel := context.WithCancel(pm.pollerCtx)
			pl := &peerPoller{peerID: pid, cancel: pCancel}
			pm.pollers[pid] = pl
			pm.pollerWG.Add(1)
			go pm.runPoller(pCtx, pl)
		}
	}
	pm.mu.Unlock()
}

func (pm *PeerManager) setClientPollOnline(peerID string, online bool) {
	pm.mu.Lock()
	prev := pm.clientPollOnline[peerID]
	if online {
		pm.clientPollOnline[peerID] = true
	} else {
		delete(pm.clientPollOnline, peerID)
	}
	pm.mu.Unlock()
	if prev != online {
		pm.notifyChanged()
	}
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (pm *PeerManager) nextPollBackoff(cur time.Duration) time.Duration {
	base := pm.pollBackoffBaseDuration()
	maxBackoff := 60 * base
	if maxBackoff > 60*time.Second {
		maxBackoff = 60 * time.Second
	}
	if cur <= 0 {
		return base
	}
	next := cur * 2
	if next > 30*base && cur < 30*base {
		next = 30 * base
	}
	if next > maxBackoff {
		next = maxBackoff
	}
	return next
}

func (pm *PeerManager) flushPullAck(client *http.Client, addrs []string, outTok string, ackIDs []string) bool {
	if len(ackIDs) == 0 || outTok == "" || len(addrs) == 0 {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	q := "/api/peer/poll?wait=0&ack=" + url.QueryEscape(strings.Join(ackIDs, ","))
	for _, addr := range addrs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr+q, nil)
		if err != nil {
			continue
		}
		req.Header.Set("Authorization", "Bearer "+outTok)
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, peerPollMaxRespBytes))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
			return true
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return false
		}
	}
	return false
}

func (pm *PeerManager) runPoller(ctx context.Context, pl *peerPoller) {
	defer func() {
		pl.cancel()
		pm.mu.Lock()
		if pm.pollers[pl.peerID] == pl {
			delete(pm.pollers, pl.peerID)
		}
		delete(pm.clientPollOnline, pl.peerID)
		pm.mu.Unlock()
		pm.pollerWG.Done()
	}()

	client := newPeerHTTPClient(peerPollClientTimeout)
	var pendingAck []string
	var backoff time.Duration

	for {
		if ctx.Err() != nil {
			return
		}
		_, _, enabled := pm.Identity()
		if !enabled {
			return
		}
		p, err := pm.GetPeer(pl.peerID)
		if err != nil {
			backoff = pm.nextPollBackoff(backoff)
			if !sleepContext(ctx, jitterDuration(backoff)) {
				return
			}
			continue
		}
		if p == nil || normalizePeerLinkMode(p.LinkMode) != peerLinkPullClient || (p.Status != "active" && p.Status != "pending_outgoing") {
			return
		}
		outTok := ""
		if pm.secrets != nil {
			outTok = pm.secrets.GetKey("peer:"+p.ID, "outbound_token")
		}
		if outTok == "" || len(p.Addrs) == 0 {
			return
		}

		if p.Status != "active" {
			pendingAck = nil
		}
		waitSec := pm.pollWaitSeconds()
		path := fmt.Sprintf("/api/peer/poll?wait=%d", waitSec)
		if len(pendingAck) > 0 {
			path += "&ack=" + url.QueryEscape(strings.Join(pendingAck, ","))
		}

		pollStart := time.Now()
		var (
			gotResp     bool
			statusCode  int
			respBody    []byte
			workingAddr string
		)
		for _, addr := range p.Addrs {
			if ctx.Err() != nil {
				return
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr+path, nil)
			if err != nil {
				continue
			}
			req.Header.Set("Authorization", "Bearer "+outTok)
			resp, err := client.Do(req)
			if err != nil {
				continue
			}
			body, _ := io.ReadAll(io.LimitReader(resp.Body, peerPollMaxRespBytes))
			resp.Body.Close()
			if resp.StatusCode >= 500 {
				continue
			}
			gotResp = true
			statusCode = resp.StatusCode
			respBody = body
			workingAddr = addr
			break
		}

		if !gotResp {
			if ctx.Err() != nil {
				return
			}
			pm.setClientPollOnline(p.ID, false)
			backoff = pm.nextPollBackoff(backoff)
			if !sleepContext(ctx, jitterDuration(backoff)) {
				return
			}
			continue
		}

		switch statusCode {
		case http.StatusNoContent:
			pendingAck = nil
			backoff = 0
			pm.setClientPollOnline(p.ID, true)
			pm.promotePeerAddr(p, workingAddr)
			pm.touchPeerLastOK(p.ID, false)
			if time.Since(pollStart) < 500*time.Millisecond {
				if !sleepContext(ctx, 100*time.Millisecond) {
					return
				}
			}

		case http.StatusOK:
			pendingAck = nil
			backoff = 0
			pm.setClientPollOnline(p.ID, true)
			pm.promotePeerAddr(p, workingAddr)
			pm.touchPeerLastOK(p.ID, true)

			var pr peerPollResp
			if err := json.Unmarshal(respBody, &pr); err != nil {
				log.Printf("peer pull %s: invalid poll JSON: %v", p.ID, err)
				backoff = pm.nextPollBackoff(backoff)
				if !sleepContext(ctx, jitterDuration(backoff)) {
					return
				}
				continue
			}
			if len(pr.Events) == 0 {
				if !sleepContext(ctx, 100*time.Millisecond) {
					return
				}
				continue
			}

			acked, hit429, stopPoller, transientErr := pm.consumePollEvents(p.ID, pr.Events)
			if stopPoller {
				return
			}
			if len(acked) > 0 {
				pendingAck = acked
			}
			if hit429 {
				if len(pendingAck) > 0 && pm.flushPullAck(client, moveAddrFirst(p.Addrs, workingAddr), outTok, pendingAck) {
					pendingAck = nil
				}
				if !sleepContext(ctx, pm.pollRetry429Duration()) {
					return
				}
				continue
			}
			if transientErr {
				if len(pendingAck) > 0 && pm.flushPullAck(client, moveAddrFirst(p.Addrs, workingAddr), outTok, pendingAck) {
					pendingAck = nil
				}
				backoff = pm.nextPollBackoff(backoff)
				if !sleepContext(ctx, jitterDuration(backoff)) {
					return
				}
				continue
			}
			// Immediately loop to piggyback ACK on next poll (or drain has_more).

		case http.StatusUnauthorized:
			pm.setClientPollOnline(p.ID, false)
			_ = pm.HandleRemoteRevoke(p, "revoked")
			return

		case http.StatusForbidden:
			pm.setClientPollOnline(p.ID, false)
			var errObj struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(respBody, &errObj)
			errLower := strings.ToLower(strings.TrimSpace(errObj.Error))
			if strings.Contains(errLower, "blocked") {
				_ = pm.HandleRemoteRevoke(p, "blocked")
				return
			}
			if strings.Contains(errLower, "pending") {
				pendingAck = nil
				backoff = pm.nextPollBackoff(backoff)
				if !sleepContext(ctx, jitterDuration(backoff)) {
					return
				}
				continue
			}
			// Remote peer paused: gentle 30-60s probe until resumed.
			if !sleepContext(ctx, jitterDuration(pm.pollPausedDuration())) {
				return
			}

		default:
			pm.setClientPollOnline(p.ID, false)
			backoff = pm.nextPollBackoff(backoff)
			if !sleepContext(ctx, jitterDuration(backoff)) {
				return
			}
		}
	}
}

func (pm *PeerManager) promotePeerAddr(p *Peer, workingAddr string) {
	if pm == nil || pm.db == nil || p == nil || workingAddr == "" {
		return
	}
	if len(p.Addrs) > 0 && p.Addrs[0] == workingAddr {
		return
	}
	reordered := moveAddrFirst(p.Addrs, workingAddr)
	addrsJSON, _ := json.Marshal(reordered)
	_, _ = pm.db.Exec(`UPDATE peers SET addrs=?, updated_at=? WHERE id=?`, string(addrsJSON), pm.now().Unix(), p.ID)
}

func (pm *PeerManager) consumePollEvents(peerID string, events []PeerOutboxEvent) (acked []string, hit429, stopPoller, transientErr bool) {
	for _, ev := range events {
		cur, err := pm.GetPeer(peerID)
		if err != nil {
			transientErr = true
			return
		}
		if cur == nil {
			stopPoller = true
			return
		}
		switch ev.Type {
		case "activate":
			if err := pm.applyPullActivate(cur, ev.Payload); err != nil {
				log.Printf("peer pull %s: apply activate %s: %v", peerID, ev.ID, err)
			}
			acked = append(acked, ev.ID)

		case "inbox":
			var msg PeerInboxPayload
			if err := json.Unmarshal(ev.Payload, &msg); err != nil {
				log.Printf("peer pull %s: skip malformed inbox event %s: %v", peerID, ev.ID, err)
				acked = append(acked, ev.ID)
				continue
			}
			_, code := pm.handleInboundWithOpts(cur, msg, inboundOpts{fromPull: true})
			switch {
			case code == http.StatusOK || code == http.StatusAccepted:
				// The inbox handler confirms a durable duplicate or a committed receipt.
				acked = append(acked, ev.ID)
			case code == http.StatusTooManyRequests:
				hit429 = true
				return
			case code == http.StatusBadRequest || code == http.StatusRequestEntityTooLarge || code == http.StatusConflict:
				// Deterministic poison pill: log and ACK so it never wedges the queue.
				log.Printf("peer pull %s: skip poison inbox event %s (HTTP %d)", peerID, ev.ID, code)
				acked = append(acked, ev.ID)
			case code == http.StatusForbidden:
				stopPoller = true
				return
			default:
				transientErr = true
				return
			}

		case "card":
			var card PeerCardPayload
			if err := json.Unmarshal(ev.Payload, &card); err != nil {
				log.Printf("peer pull %s: skip malformed card event %s: %v", peerID, ev.ID, err)
				acked = append(acked, ev.ID)
				continue
			}
			_, code := pm.HandleCard(cur, card)
			switch {
			case code == http.StatusOK || code == http.StatusBadRequest:
				acked = append(acked, ev.ID)
			case code == http.StatusForbidden:
				stopPoller = true
				return
			default:
				transientErr = true
				return
			}

		case "revoke":
			var body struct {
				Reason string `json:"reason"`
			}
			_ = json.Unmarshal(ev.Payload, &body)
			_ = pm.HandleRemoteRevoke(cur, body.Reason)
			stopPoller = true
			return

		default:
			log.Printf("peer pull %s: skip unknown event type %q (%s)", peerID, ev.Type, ev.ID)
			acked = append(acked, ev.ID)
		}
	}
	return
}

func (pm *PeerManager) applyPullActivate(p *Peer, raw json.RawMessage) error {
	if pm == nil || p == nil {
		return nil
	}
	if p.Status == "active" {
		return nil
	}
	if p.Status != "pending_outgoing" {
		return nil
	}
	var req peerPairActivateReq
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return err
		}
	}
	if h := strings.TrimSpace(req.HubID); h != "" && h != p.HubID {
		return fmt.Errorf("activate hub_id mismatch")
	}
	nowUnix := pm.now().Unix()
	if len(req.Addrs) > 0 {
		primary := ""
		if len(p.Addrs) > 0 {
			primary = p.Addrs[0]
		}
		p.Addrs = moveAddrFirst(selectPeerAddrs(append(p.Addrs, req.Addrs...), 6), primary)
	}
	if req.ProtocolVer > 0 {
		p.ProtocolVer = req.ProtocolVer
	}
	if p.Note == "" {
		if b := normalizePeerBio(req.Bio); b != "" {
			p.Note = normalizePeerNote(b)
		}
	}
	p.Avatar = SanitizePeerAvatar(req.Avatar)
	p.Status = "active"
	p.LastOKAt = nowUnix
	p.LastActiveAt = nowUnix
	p.UpdatedAt = nowUnix
	if err := pm.savePeer(p); err != nil {
		return err
	}
	if pm.sp != nil {
		pm.sp.mu.Lock()
		pm.sp.addEntryLocked("event", mainThread, fmt.Sprintf("%s 已通过你的好狗友申请，现在可以双向协作了", p.Name), "peer:"+p.ID, "done")
		pm.sp.mu.Unlock()
	}
	pm.notifyChanged()
	return nil
}
