package collie

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	kvRouterMissedEntriesKey = "router_missed_entries"
	kvRouterActiveTurnKey    = "router_active_turn"
	maxRouterMissedEntries   = 64
	routerMissedMaxAge       = 7 * 24 * time.Hour
)

// MsgStateView describes the live lifecycle status of an unclosed human
// chat:main message (or resolved decision receipt). Closed/replied messages
// are omitted completely from snapshots.
type MsgStateView struct {
	State  string    `json:"state"`            // "queued" | "processing" | "missed"
	Reason string    `json:"reason,omitempty"` // queued: paused|rotating|auth; processing: retrying; missed: error|interrupted|restart|quota|region
	Since  time.Time `json:"since,omitempty"`
}

type missedHumanEntry struct {
	EntryID   string    `json:"entry_id"`
	TriggerID string    `json:"trigger_id,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	At        time.Time `json:"at"`
}

type routerActiveTurnCheckpoint struct {
	AskedAt      time.Time        `json:"asked_at"`
	PaneID       string           `json:"pane_id,omitempty"`
	Session      string           `json:"session,omitempty"`
	PreUserCnt   int              `json:"pre_user_cnt,omitempty"`
	Triggers     []string         `json:"triggers"`
	DeliverAfter map[string]int64 `json:"deliver_after,omitempty"`
	hotRestart   bool
}

var (
	errMsgNotFound = errors.New("entry not found")
	errMsgNotHuman = errors.New("entry is not a resendable human message")
	errMsgNotAcked = errors.New("entry is not silently absorbed")
)

func cloneDeliverAfter(src map[string]int64) map[string]int64 {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]int64, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func isHumanActionableEntry(e *Entry) bool {
	if e == nil || e.ID == "" || normalizeThreadID(e.Thread) != mainThread {
		return false
	}
	if e.Role == "user" {
		return true
	}
	return e.Role == "collie" && e.Pick != nil && (e.Pick.State == "picked" || e.Pick.State == "custom")
}

// pairedInPlaceCardIDLocked returns the option card entry ID paired with an
// in-place user reply, or "" when e is not an in-place option note.
func (sp *Super) pairedInPlaceCardIDLocked(e *Entry) string {
	if sp == nil || e == nil || e.Role != "user" || !e.InPlace || e.Re == nil {
		return ""
	}
	cid := strings.TrimSpace(e.Re.Entry)
	if cid == "" {
		return ""
	}
	card := sp.findEntryLocked(cid)
	if card != nil && card.Role == "collie" && card.Pick != nil && card.Pick.InPlace &&
		(card.Pick.State == "picked" || card.Pick.State == "custom") {
		return card.ID
	}
	return ""
}

// resolveHumanTargetEntryLocked maps either a user entry or an in-place option
// card receipt back to the canonical entry ID that owns its trigger.
func (sp *Super) resolveHumanTargetEntryLocked(entryID string) (*Entry, *Entry) {
	e := sp.findEntryLocked(entryID)
	if e == nil {
		return nil, nil
	}
	if e.Role == "user" {
		if cid := sp.pairedInPlaceCardIDLocked(e); cid != "" {
			return e, sp.findEntryLocked(cid)
		}
		return e, nil
	}
	if e.Role == "collie" && e.Pick != nil && e.Pick.InPlace && e.Pick.State == "custom" {
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			u := sp.st.Entries[i]
			if u != nil && u.Role == "user" && u.InPlace && u.Re != nil && strings.TrimSpace(u.Re.Entry) == e.ID {
				return u, e
			}
		}
	}
	return e, nil
}

// ---------------------------------------------------------------- persistence

func (sp *Super) routerMissedEntriesLocked() map[string]missedHumanEntry {
	if sp == nil {
		return nil
	}
	if !sp.routerMissedLoaded && sp.db != nil {
		sp.routerMissedLoaded = true
		var raw string
		var list []missedHumanEntry
		if sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, kvRouterMissedEntriesKey).Scan(&raw) == nil &&
			json.Unmarshal([]byte(raw), &list) == nil && len(list) > 0 {
			m := make(map[string]missedHumanEntry, len(list))
			now := sp.now()
			for _, item := range list {
				id := strings.TrimSpace(item.EntryID)
				if id == "" {
					continue
				}
				if !item.At.IsZero() && now.Sub(item.At) > routerMissedMaxAge {
					continue
				}
				item.EntryID = id
				m[id] = item
			}
			if len(m) > 0 {
				sp.routerMissed = m
			}
		}
	}
	return sp.routerMissed
}

func (sp *Super) saveRouterMissedEntriesLocked() {
	if sp == nil {
		return
	}
	sp.routerMissedLoaded = true
	now := sp.now()
	list := make([]missedHumanEntry, 0, len(sp.routerMissed))
	for id, item := range sp.routerMissed {
		if id == "" {
			delete(sp.routerMissed, id)
			continue
		}
		if !item.At.IsZero() && now.Sub(item.At) > routerMissedMaxAge {
			delete(sp.routerMissed, id)
			continue
		}
		list = append(list, item)
	}
	if len(list) == 0 {
		sp.routerMissed = nil
		if sp.db != nil {
			sp.db.Exec(`DELETE FROM kv WHERE k=?`, kvRouterMissedEntriesKey)
		}
		return
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].At.Equal(list[j].At) {
			return list[i].At.Before(list[j].At)
		}
		return idNum(list[i].EntryID) < idNum(list[j].EntryID)
	})
	if len(list) > maxRouterMissedEntries {
		dropped := list[:len(list)-maxRouterMissedEntries]
		for _, d := range dropped {
			delete(sp.routerMissed, d.EntryID)
		}
		list = list[len(list)-maxRouterMissedEntries:]
	}
	if sp.db != nil {
		if b, err := json.Marshal(list); err == nil {
			sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, kvRouterMissedEntriesKey, string(b))
		}
	}
}

func (sp *Super) clearMissedEntryLocked(entryID string) bool {
	if sp == nil {
		return false
	}
	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		return false
	}
	m := sp.routerMissedEntriesLocked()
	if len(m) == 0 {
		return false
	}
	removed := false
	drop := func(id string) {
		if id != "" {
			if _, ok := m[id]; ok {
				delete(m, id)
				removed = true
			}
		}
	}
	drop(entryID)
	if primary, paired := sp.resolveHumanTargetEntryLocked(entryID); primary != nil {
		drop(primary.ID)
		if paired != nil {
			drop(paired.ID)
		}
	}
	if removed {
		sp.saveRouterMissedEntriesLocked()
	}
	return removed
}

func (sp *Super) clearMissedForTriggersLocked(triggerIDs []string) bool {
	if sp == nil || len(triggerIDs) == 0 {
		return false
	}
	cleared := false
	for _, tid := range triggerIDs {
		t := sp.findTriggerLocked(strings.TrimSpace(tid))
		if t == nil || t.Source != "chat" {
			continue
		}
		if eid := chatTriggerEntryID(t); eid != "" {
			if sp.clearMissedEntryLocked(eid) {
				cleared = true
			}
		}
	}
	return cleared
}

func (sp *Super) saveActiveTurnCheckpointLocked() {
	if sp == nil || sp.db == nil {
		return
	}
	if sp.routerAskedAt.IsZero() || len(sp.routerTurnTriggers) == 0 {
		sp.clearActiveTurnCheckpointLocked()
		return
	}
	hasChat := false
	for _, tid := range sp.routerTurnTriggers {
		if t := sp.findTriggerLocked(tid); t != nil && t.Source == "chat" && normalizeThreadID(t.Thread) == mainThread && t.Status != "ignored" {
			hasChat = true
			break
		}
	}
	if !hasChat {
		sp.clearActiveTurnCheckpointLocked()
		return
	}
	cp := routerActiveTurnCheckpoint{
		AskedAt:      sp.routerAskedAt,
		PaneID:       strings.TrimSpace(sp.routerTurnPane),
		Session:      strings.TrimSpace(sp.routerTurnSession),
		PreUserCnt:   sp.routerTurnPreUserCnt,
		Triggers:     append([]string(nil), sp.routerTurnTriggers...),
		DeliverAfter: cloneDeliverAfter(sp.routerTurnDeliverAfter),
	}
	if b, err := json.Marshal(&cp); err == nil {
		sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, kvRouterActiveTurnKey, string(b))
	}
}

func (sp *Super) clearActiveTurnCheckpointLocked() {
	if sp == nil || sp.db == nil {
		return
	}
	sp.db.Exec(`DELETE FROM kv WHERE k=?`, kvRouterActiveTurnKey)
}

func (sp *Super) loadActiveTurnCheckpointLocked() {
	if sp == nil || sp.db == nil {
		return
	}
	var raw string
	var cp routerActiveTurnCheckpoint
	if sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, kvRouterActiveTurnKey).Scan(&raw) != nil ||
		json.Unmarshal([]byte(raw), &cp) != nil ||
		cp.AskedAt.IsZero() || len(cp.Triggers) == 0 {
		return
	}
	_, unanswered := sp.classifyChatTriggersLocked(cp.Triggers, cp.AskedAt, cp.DeliverAfter)
	if len(unanswered) == 0 {
		sp.clearActiveTurnCheckpointLocked()
		return
	}
	ids := make([]string, 0, len(unanswered))
	for _, t := range unanswered {
		ids = append(ids, t.ID)
	}
	cp.Triggers = ids
	sp.routerAskedAt = cp.AskedAt
	sp.routerAskedChat = true
	sp.routerTurnTriggers = append([]string(nil), ids...)
	sp.routerTurnDeliverAfter = cloneDeliverAfter(cp.DeliverAfter)
	sp.routerTurnPane = cp.PaneID
	sp.routerTurnSession = cp.Session
	sp.routerTurnPreUserCnt = cp.PreUserCnt
	sp.routerRestoredTurn = &cp
}

// ---------------------------------------------------------------- per-trigger accounting

// classifyChatTriggersLocked partitions delivered human chat:main triggers in
// triggerIDs into those already answered by a Collie reply vs those still
// unanswered. Pure background triggers (worker/timer/system/webhook) and
// ignored/queued triggers are excluded.
func (sp *Super) classifyChatTriggersLocked(triggerIDs []string, asked time.Time, deliverAfter map[string]int64) (answered []*Trigger, unanswered []*Trigger) {
	if sp == nil || sp.st == nil || len(triggerIDs) == 0 {
		return nil, nil
	}
	entries := sp.st.Entries
	entryIdx := make(map[string]int, len(entries))
	for i, e := range entries {
		if e != nil && e.ID != "" {
			entryIdx[e.ID] = i
		}
	}
	var chatTrigs []*Trigger
	chatEntries := make(map[string]bool, len(triggerIDs))
	seenTrig := make(map[string]bool, len(triggerIDs))
	for _, tid := range triggerIDs {
		tid = strings.TrimSpace(tid)
		if tid == "" || seenTrig[tid] {
			continue
		}
		seenTrig[tid] = true
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Source != "chat" || normalizeThreadID(t.Thread) != mainThread || t.Status == "ignored" || t.Status == "queued" {
			continue
		}
		chatTrigs = append(chatTrigs, t)
		if eid := chatTriggerEntryID(t); eid != "" {
			chatEntries[eid] = true
		}
	}
	if len(chatTrigs) == 0 {
		return nil, nil
	}
	for _, t := range chatTrigs {
		eid := chatTriggerEntryID(t)
		ti := -1
		var u *Entry
		if eid != "" {
			if idx, ok := entryIdx[eid]; ok {
				ti = idx
				u = entries[idx]
			}
		}
		var afterNum int64
		if deliverAfter != nil {
			afterNum = deliverAfter[t.ID]
		}
		startIdx := 0
		if ti >= 0 {
			startIdx = ti + 1
		}
		hit := false
		for ci := len(entries) - 1; ci >= startIdx; ci-- {
			if sp.collieReplyAnswersChatTriggerLocked(entries[ci], ci, t, ti, u, eid, afterNum, asked, entryIdx, entries, chatEntries) {
				hit = true
				break
			}
		}
		if hit {
			answered = append(answered, t)
		} else {
			unanswered = append(unanswered, t)
		}
	}
	return answered, unanswered
}

func triggerIDSlice(list []*Trigger) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, t := range list {
		if t != nil && t.ID != "" {
			out = append(out, t.ID)
		}
	}
	return out
}

// markMissedChatTriggersLocked persists unanswered human chat:main entries from
// an interrupted/errored/restarted turn as missed so the UI surfaces a low-noise
// inline resend prompt without ever marking already-answered entries.
func (sp *Super) markMissedChatTriggersLocked(triggerIDs []string, asked time.Time, deliverAfter map[string]int64, reason string, now time.Time) []string {
	if sp == nil || sp.st == nil || len(triggerIDs) == 0 {
		return nil
	}
	if now.IsZero() {
		now = sp.now()
	}
	_, unanswered := sp.classifyChatTriggersLocked(triggerIDs, asked, deliverAfter)
	if len(unanswered) == 0 {
		return nil
	}
	m := sp.routerMissedEntriesLocked()
	if m == nil {
		m = map[string]missedHumanEntry{}
		sp.routerMissed = m
	}
	var marked []string
	seen := map[string]bool{}
	record := func(e *Entry, trigID string) {
		if !isHumanActionableEntry(e) {
			return
		}
		if e.SilentAck {
			e.SilentAck = false
			sp.persistEntryMutationLocked(e)
		}
		m[e.ID] = missedHumanEntry{
			EntryID:   e.ID,
			TriggerID: trigID,
			Reason:    reason,
			At:        now,
		}
		if !seen[e.ID] {
			seen[e.ID] = true
			marked = append(marked, e.ID)
		}
	}
	for _, t := range unanswered {
		eid := chatTriggerEntryID(t)
		if eid == "" {
			continue
		}
		// Skip if a newer queued trigger already supersedes this entry.
		if sp.hasQueuedChatTriggerForEntryLocked(eid) {
			continue
		}
		u := sp.findEntryLocked(eid)
		if !isHumanActionableEntry(u) {
			continue
		}
		record(u, t.ID)
		if cid := sp.pairedInPlaceCardIDLocked(u); cid != "" {
			if card := sp.findEntryLocked(cid); card != nil {
				record(card, t.ID)
			}
		}
	}
	if len(marked) > 0 {
		sp.saveRouterMissedEntriesLocked()
		sp.changedLocked()
	}
	return marked
}

func (sp *Super) hasQueuedChatTriggerForEntryLocked(entryID string) bool {
	if sp == nil || sp.st == nil || entryID == "" {
		return false
	}
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if t == nil || t.Status != "queued" || t.Source != "chat" || normalizeThreadID(t.Thread) != mainThread {
			continue
		}
		if len(t.Targets) > 0 && !slices.Contains(t.Targets, routerName) {
			continue
		}
		if chatTriggerEntryID(t) == entryID {
			return true
		}
	}
	return false
}

// reconcileRestoredRouterTurnLocked resolves a turn checkpoint restored after
// a Hub restart once live herdr agent info is available. Caller holds sp.mu.
func (sp *Super) reconcileRestoredRouterTurnLocked(live map[string]liveAgent, localOK bool, now time.Time) {
	if sp == nil || sp.routerRestoredTurn == nil || !localOK {
		return
	}
	cp := sp.routerRestoredTurn
	_, unanswered := sp.classifyChatTriggersLocked(sp.routerTurnTriggers, sp.routerAskedAt, sp.routerTurnDeliverAfter)
	if len(unanswered) == 0 && !cp.hotRestart {
		sp.routerRestoredTurn = nil
		sp.routerAskedAt = time.Time{}
		sp.routerAskedChat = false
		sp.routerTurnTriggers = nil
		sp.routerTurnDeliverAfter = nil
		sp.routerTurnPane = ""
		sp.routerTurnSession = ""
		sp.routerTurnPreUserCnt = 0
		sp.clearActiveTurnCheckpointLocked()
		return
	}
	ra, alive := live[routerName]
	if !alive {
		if sp.routerLaunching || sp.handoverBusyLocked() || sp.dream != nil || sp.hubUpdating {
			return
		}
		ids := triggerIDSlice(unanswered)
		allTurnIDs := append([]string(nil), sp.routerTurnTriggers...)
		asked := sp.routerAskedAt
		da := cloneDeliverAfter(sp.routerTurnDeliverAfter)
		sp.routerRestoredTurn = nil
		sp.resetRouterTurnStateLocked()
		sp.markMissedChatTriggersLocked(ids, asked, da, "restart", now)
		sp.settleRunningTimerTriggersLocked(allTurnIDs, timerRunStatusFailed, "", now)
		return
	}
	sessionChanged := cp.Session != "" && strings.TrimSpace(ra.Session) != "" && strings.TrimSpace(ra.Session) != cp.Session
	paneChanged := cp.PaneID != "" && strings.TrimSpace(ra.Pane) != "" && strings.TrimSpace(ra.Pane) != cp.PaneID &&
		(cp.Session == "" || strings.TrimSpace(ra.Session) == "" || strings.TrimSpace(ra.Session) != cp.Session)
	if sessionChanged || paneChanged {
		ids := triggerIDSlice(unanswered)
		allTurnIDs := append([]string(nil), sp.routerTurnTriggers...)
		asked := sp.routerAskedAt
		da := cloneDeliverAfter(sp.routerTurnDeliverAfter)
		sp.routerRestoredTurn = nil
		sp.resetRouterTurnStateLocked()
		sp.markMissedChatTriggersLocked(ids, asked, da, "restart", now)
		sp.settleRunningTimerTriggersLocked(allTurnIDs, timerRunStatusFailed, "", now)
		return
	}
	if cp.hotRestart {
		// Keep the original acknowledgement queue ahead of new deliveries to
		// this pane. The same herdr session continues even if it is blocked.
		if len(sp.routerPendingAck) == 0 {
			sp.routerRestoredTurn = nil
		}
		return
	}
	if ra.Status == "working" {
		// Same router session is still running the exact turn across Hub restart.
		sp.routerRestoredTurn = nil
		return
	}
	// Router is idle/done on the same pane: keep routerRestoredTurn for Phase 5
	// routerSettled so screen/transcript checks determine restart-drop vs silent_ack.
}

// reconcileCrashedRouterTurnLocked catches an unexpected router pane exit while
// a human chat turn was active, marking unanswered triggers as missed instead
// of silently dropping them on the next relaunch. Caller holds sp.mu.
func (sp *Super) reconcileCrashedRouterTurnLocked(routerAlive, localOK bool, now time.Time) {
	if sp == nil || !localOK || routerAlive || sp.routerRestoredTurn != nil {
		return
	}
	if sp.routerLaunching || sp.handoverBusyLocked() || sp.dream != nil || sp.hubUpdating {
		return
	}
	if sp.routerAskedAt.IsZero() && !sp.routerRetrying && len(sp.routerPendingAck) == 0 {
		return
	}
	var ids []string
	ids = append(ids, sp.routerTurnTriggers...)
	for _, ack := range sp.routerPendingAck {
		ids = append(ids, ack.TriggerIDs...)
	}
	if len(ids) == 0 {
		return
	}
	blockedSet := map[string]bool{}
	for _, bid := range sp.routerBlockedTriggersLocked() {
		blockedSet[bid] = true
	}
	filtered := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" && !blockedSet[id] {
			filtered = append(filtered, id)
		}
	}
	asked := sp.routerAskedAt
	da := cloneDeliverAfter(sp.routerTurnDeliverAfter)
	sp.resetRouterTurnStateLocked()
	if len(filtered) > 0 {
		sp.markMissedChatTriggersLocked(filtered, asked, da, "interrupted", now)
		sp.settleRunningTimerTriggersLocked(filtered, timerRunStatusFailed, "", now)
	}
}

// ---------------------------------------------------------------- snapshot view

func (sp *Super) computeMsgStatesLocked(router routerView, retrying bool, now time.Time) (map[string]MsgStateView, map[string]bool) {
	if sp == nil || sp.st == nil {
		return nil, nil
	}
	out := map[string]MsgStateView{}
	processingEntries := map[string]bool{}

	setState := func(eid string, st MsgStateView) {
		if eid == "" {
			return
		}
		out[eid] = st
		if st.State == "processing" {
			processingEntries[eid] = true
		}
		if u := sp.findEntryLocked(eid); u != nil {
			if cid := sp.pairedInPlaceCardIDLocked(u); cid != "" {
				out[cid] = st
				if st.State == "processing" {
					processingEntries[cid] = true
				}
			}
		}
	}

	// 1. Persisted missed human entries (lowest precedence; superseded by active queued/processing).
	for eid, m := range sp.routerMissedEntriesLocked() {
		if !m.At.IsZero() && now.Sub(m.At) > routerMissedMaxAge {
			continue
		}
		u := sp.findEntryLocked(eid)
		if !isHumanActionableEntry(u) || u.SilentAck {
			continue
		}
		out[eid] = MsgStateView{
			State:  "missed",
			Reason: m.Reason,
			Since:  m.At,
		}
	}

	// 2. Auth-blocked triggers waiting on CLI login.
	authBlocked := sp.routerErr != nil && sp.routerErr.Code == "auth"
	if authBlocked {
		blockedIDs := sp.routerBlockedTriggersLocked()
		_, unansweredBlocked := sp.classifyChatTriggersLocked(blockedIDs, time.Time{}, nil)
		for _, t := range unansweredBlocked {
			if eid := chatTriggerEntryID(t); eid != "" {
				setState(eid, MsgStateView{
					State:  "queued",
					Reason: "auth",
					Since:  t.At,
				})
			}
		}
	}

	// 3. Active processing triggers (mid-flight delivery, pending ack, active turn, or silent retry).
	var activeIDs []string
	activeSet := map[string]bool{}
	addActive := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !activeSet[id] {
			activeSet[id] = true
			activeIDs = append(activeIDs, id)
		}
	}
	for id := range sp.routerDelivering {
		addActive(id)
	}
	for _, ack := range sp.routerPendingAck {
		for _, id := range ack.TriggerIDs {
			addActive(id)
		}
	}
	routerActiveTurn := retrying || len(sp.routerPendingAck) > 0 || len(sp.routerDelivering) > 0 ||
		(!sp.routerAskedAt.IsZero() && router.Alive && !router.Dreaming && !router.Handover &&
			(router.Status == "working" || router.Status == "starting" ||
				(sp.routerRestoredTurn == nil && (router.Status == "idle" || router.Status == "done"))))
	if routerActiveTurn {
		for _, id := range sp.routerTurnTriggers {
			addActive(id)
		}
	}
	if len(activeIDs) > 0 {
		// Include queued triggers currently mid-flight in sp.routerDelivering.
		for id := range sp.routerDelivering {
			t := sp.findTriggerLocked(id)
			if t == nil || t.Source != "chat" || normalizeThreadID(t.Thread) != mainThread || t.Status == "ignored" {
				continue
			}
			if eid := chatTriggerEntryID(t); eid != "" {
				since := sp.routerAskedAt
				if since.IsZero() {
					since = t.At
				}
				setState(eid, MsgStateView{
					State: "processing",
					Since: since,
				})
			}
		}
		_, unansweredActive := sp.classifyChatTriggersLocked(activeIDs, sp.routerAskedAt, sp.routerTurnDeliverAfter)
		reason := ""
		if retrying || router.Activity == routerActivityRetrying || sp.routerRetries > 0 {
			reason = "retrying"
		}
		for _, t := range unansweredActive {
			eid := chatTriggerEntryID(t)
			if eid == "" {
				continue
			}
			since := sp.routerAskedAt
			if since.IsZero() {
				since = t.At
			}
			setState(eid, MsgStateView{
				State:  "processing",
				Reason: reason,
				Since:  since,
			})
		}
	} else if sp.routerRestoredTurn != nil && !router.Alive && !sp.routerLaunching {
		// Pre-first-tick read after a Hub restart while router is down: surface honestly as missed.
		_, unansweredRestored := sp.classifyChatTriggersLocked(sp.routerTurnTriggers, sp.routerAskedAt, sp.routerTurnDeliverAfter)
		for _, t := range unansweredRestored {
			if eid := chatTriggerEntryID(t); eid != "" {
				setState(eid, MsgStateView{
					State:  "missed",
					Reason: "restart",
					Since:  sp.routerAskedAt,
				})
			}
		}
	}

	// 4. Queued human chat:main triggers waiting for router delivery.
	queuedReason := ""
	switch {
	case sp.st.Settings.Paused:
		queuedReason = "paused"
	case authBlocked:
		queuedReason = "auth"
	case sp.isHubUpdatingLocked():
		queuedReason = "updating"
	case sp.handoverBusyLocked() || sp.dream != nil:
		queuedReason = "rotating"
	}
	for _, t := range sp.st.Triggers {
		if t == nil || t.Status != "queued" || t.Source != "chat" || normalizeThreadID(t.Thread) != mainThread {
			continue
		}
		if len(t.Targets) > 0 && !slices.Contains(t.Targets, routerName) {
			continue
		}
		if sp.routerDelivering[t.ID] {
			continue
		}
		if eid := chatTriggerEntryID(t); eid != "" {
			setState(eid, MsgStateView{
				State:  "queued",
				Reason: queuedReason,
				Since:  t.At,
			})
		}
	}

	if len(out) == 0 {
		return nil, nil
	}
	return out, processingEntries
}

// ---------------------------------------------------------------- in-place resend & ask-reply

func (sp *Super) findActiveChatTriggerForEntryLocked(entryID string) (string, string) {
	if sp == nil || sp.st == nil || entryID == "" {
		return "", ""
	}
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if t == nil || t.Status != "queued" || t.Source != "chat" || normalizeThreadID(t.Thread) != mainThread {
			continue
		}
		if len(t.Targets) > 0 && !slices.Contains(t.Targets, routerName) {
			continue
		}
		if chatTriggerEntryID(t) == entryID {
			if sp.routerDelivering[t.ID] {
				return t.ID, "processing"
			}
			return t.ID, "queued"
		}
	}
	var inFlight []string
	for id := range sp.routerDelivering {
		inFlight = append(inFlight, id)
	}
	for _, ack := range sp.routerPendingAck {
		inFlight = append(inFlight, ack.TriggerIDs...)
	}
	if !sp.routerAskedAt.IsZero() || sp.routerRetrying {
		inFlight = append(inFlight, sp.routerTurnTriggers...)
	}
	if len(inFlight) > 0 {
		_, unanswered := sp.classifyChatTriggersLocked(inFlight, sp.routerAskedAt, sp.routerTurnDeliverAfter)
		for _, t := range unanswered {
			if chatTriggerEntryID(t) == entryID {
				return t.ID, "processing"
			}
		}
	}
	return "", ""
}

func (sp *Super) latestChatTriggerForEntryLocked(entryID string) *Trigger {
	if sp == nil || sp.st == nil || entryID == "" {
		return nil
	}
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if t != nil && t.Source == "chat" && normalizeThreadID(t.Thread) == mainThread && chatTriggerEntryID(t) == entryID {
			return t
		}
	}
	return nil
}

func (sp *Super) removeTriggerFromBlockedLocked(trigID string) {
	if trigID == "" {
		return
	}
	cur := sp.routerBlockedTriggersLocked()
	if !slices.Contains(cur, trigID) {
		return
	}
	next := make([]string, 0, len(cur)-1)
	for _, id := range cur {
		if id != trigID {
			next = append(next, id)
		}
	}
	sp.setRouterBlockedTriggersLocked(next)
}

func (sp *Super) rebuildChatTriggerTextLocked(e *Entry) string {
	if e == nil {
		return ""
	}
	if e.Role == "collie" && e.Pick != nil {
		picked := strings.TrimSpace(e.Pick.Text)
		return "[The human picked option \"" + clip(oneLine(picked), 300) + "\" in reply to your message \"" + clipQuoteRunes(e.Text, silentPickTargetClipRunes) + "\"]\n" + picked
	}
	text := e.Text
	if e.Re != nil {
		text = formatReplyQuoteContext(e.Re) + "\n" + text
	}
	return text
}

// ResendEntry re-enqueues an existing human message (or resolved option receipt)
// in place without creating a duplicate chat bubble. Calling it when the entry
// is already queued or actively processing is idempotent and returns
// alreadyActive=true without spawning duplicate work.
func (sp *Super) ResendEntry(entryID string) (triggerID string, state string, alreadyActive bool, err error) {
	if sp == nil {
		return "", "", false, errors.New("super not initialized")
	}
	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		return "", "", false, errMsgNotFound
	}
	sp.mu.Lock()
	primary, paired := sp.resolveHumanTargetEntryLocked(entryID)
	if primary == nil {
		sp.mu.Unlock()
		return "", "", false, errMsgNotFound
	}
	if !isHumanActionableEntry(primary) {
		sp.mu.Unlock()
		return "", "", false, errMsgNotHuman
	}
	canonID := primary.ID
	if existing, existingState := sp.findActiveChatTriggerForEntryLocked(canonID); existing != "" {
		sp.mu.Unlock()
		return existing, existingState, true, nil
	}
	orig := sp.latestChatTriggerForEntryLocked(canonID)
	text := ""
	from := "you"
	channel := strings.TrimSpace(primary.Channel)
	srcLabel := cleanSourceLabel(primary.SourceLabel)
	srcCtx := ""
	topic := cleanTopic(primary.Topic)
	if orig != nil {
		text = orig.Text
		if orig.From != "" {
			from = orig.From
		}
		if orig.Channel != "" {
			channel = orig.Channel
		}
		if orig.SourceLabel != "" {
			srcLabel = orig.SourceLabel
		}
		srcCtx = orig.SourceContext
		if orig.Topic != "" {
			topic = orig.Topic
		}
		sp.removeTriggerFromBlockedLocked(orig.ID)
	}
	if strings.TrimSpace(text) == "" {
		text = sp.rebuildChatTriggerTextLocked(primary)
	}
	if primary.SilentAck {
		primary.SilentAck = false
		sp.persistEntryMutationLocked(primary)
	}
	if paired != nil && paired.SilentAck {
		paired.SilentAck = false
		sp.persistEntryMutationLocked(paired)
	}
	sp.clearMissedEntryLocked(canonID)
	if paired != nil {
		sp.clearMissedEntryLocked(paired.ID)
	}
	if sp.routerSilentAck != nil && (slices.Contains(sp.routerSilentAck.Entries, canonID) || (paired != nil && slices.Contains(sp.routerSilentAck.Entries, paired.ID))) {
		sp.routerSilentAck = nil
	}
	if sp.routerErr != nil {
		if sp.routerErr.Code != "auth" || (!sp.routerLaunching && time.Since(sp.routerErr.At) >= 10*time.Second) {
			sp.routerErr = nil
			sp.routerLaunchAt = time.Time{}
		}
	}
	t := sp.ingestLocked("chat", mainThread, from, text, "", routerName, canonID)
	if t == nil {
		sp.mu.Unlock()
		return "", "", false, errors.New("failed to enqueue trigger")
	}
	t.Immediate = true
	t.Channel = channel
	t.SourceLabel = srcLabel
	t.SourceContext = srcCtx
	t.Topic = topic
	sp.webTypingUntil = time.Time{}
	paused := sp.st.Settings.Paused
	sp.changedLocked()
	sp.mu.Unlock()
	if !paused {
		sp.wakeRouterLoop()
	}
	return t.ID, "queued", false, nil
}

// AskReplyEntry sends a lightweight zero-bubble nudge asking Collie to give a
// brief direct reply to a human message that was previously absorbed silently
// (SilentAck=true). Idempotent when already queued or processing.
func (sp *Super) AskReplyEntry(entryID string) (triggerID string, state string, alreadyActive bool, err error) {
	if sp == nil {
		return "", "", false, errors.New("super not initialized")
	}
	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		return "", "", false, errMsgNotFound
	}
	sp.mu.Lock()
	primary, paired := sp.resolveHumanTargetEntryLocked(entryID)
	if primary == nil {
		sp.mu.Unlock()
		return "", "", false, errMsgNotFound
	}
	if !isHumanActionableEntry(primary) {
		sp.mu.Unlock()
		return "", "", false, errMsgNotHuman
	}
	canonID := primary.ID
	if existing, existingState := sp.findActiveChatTriggerForEntryLocked(canonID); existing != "" {
		sp.mu.Unlock()
		return existing, existingState, true, nil
	}
	isAcked := primary.SilentAck || (paired != nil && paired.SilentAck)
	if !isAcked {
		sp.mu.Unlock()
		return "", "", false, errMsgNotAcked
	}
	if primary.SilentAck {
		primary.SilentAck = false
		sp.persistEntryMutationLocked(primary)
	}
	if paired != nil && paired.SilentAck {
		paired.SilentAck = false
		sp.persistEntryMutationLocked(paired)
	}
	sp.clearMissedEntryLocked(canonID)
	if paired != nil {
		sp.clearMissedEntryLocked(paired.ID)
	}
	if sp.routerSilentAck != nil && (slices.Contains(sp.routerSilentAck.Entries, canonID) || (paired != nil && slices.Contains(sp.routerSilentAck.Entries, paired.ID))) {
		sp.routerSilentAck = nil
	}
	if sp.routerErr != nil {
		if sp.routerErr.Code != "auth" || (!sp.routerLaunching && time.Since(sp.routerErr.At) >= 10*time.Second) {
			sp.routerErr = nil
			sp.routerLaunchAt = time.Time{}
		}
	}
	snippet := primary.Text
	if primary.Role == "collie" && primary.Pick != nil && strings.TrimSpace(primary.Pick.Text) != "" {
		snippet = primary.Pick.Text
	}
	snippet = clip(oneLine(humanText(snippet)), 240)
	nudgeText := fmt.Sprintf("[The human tapped \"Reply to this\" on their earlier message (entry %s) which you absorbed silently without replying: %q. Please give a brief direct reply with `--re %s`.]", canonID, snippet, canonID)
	t := sp.ingestLocked("chat", mainThread, "you", nudgeText, "", routerName, canonID)
	if t == nil {
		sp.mu.Unlock()
		return "", "", false, errors.New("failed to enqueue ask-reply trigger")
	}
	t.Immediate = true
	t.Topic = cleanTopic(primary.Topic)
	sp.webTypingUntil = time.Time{}
	paused := sp.st.Settings.Paused
	sp.changedLocked()
	sp.mu.Unlock()
	if !paused {
		sp.wakeRouterLoop()
	}
	return t.ID, "queued", false, nil
}

// ---------------------------------------------------------------- HTTP handlers

func (s *Server) superResend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EntryID string `json:"entry_id"`
		ID      string `json:"id"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.EntryID)
	if id == "" {
		id = strings.TrimSpace(body.ID)
	}
	if id == "" || !isValidEntryID(id) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid entry_id"})
		return
	}
	trigID, state, alreadyActive, err := s.sup.ResendEntry(id)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, errMsgNotFound) {
			code = http.StatusNotFound
		} else if errors.Is(err, errMsgNotHuman) {
			code = http.StatusBadRequest
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"entry_id":       id,
		"trigger":        trigID,
		"state":          state,
		"already_active": alreadyActive,
	})
}

func (s *Server) superAskReply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EntryID string `json:"entry_id"`
		ID      string `json:"id"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.EntryID)
	if id == "" {
		id = strings.TrimSpace(body.ID)
	}
	if id == "" || !isValidEntryID(id) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid entry_id"})
		return
	}
	trigID, state, alreadyActive, err := s.sup.AskReplyEntry(id)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, errMsgNotFound) {
			code = http.StatusNotFound
		} else if errors.Is(err, errMsgNotHuman) || errors.Is(err, errMsgNotAcked) {
			code = http.StatusConflict
			if errors.Is(err, errMsgNotHuman) {
				code = http.StatusBadRequest
			}
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"entry_id":       id,
		"trigger":        trigID,
		"state":          state,
		"already_active": alreadyActive,
	})
}
