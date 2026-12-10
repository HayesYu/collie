package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
)

// ---------------------------------------------------------------- outbox

func (sp *Super) queueNotifyLocked(role, text, tone string, re *Quote, check bool, opts ...string) {
	sp.queueNotifyWithOriginLocked(role, text, tone, re, check, isExternalQuote(re), opts...)
}

func (sp *Super) queueNotifyWithOriginLocked(role, text, tone string, re *Quote, check, externalOrigin bool, opts ...string) bool {
	hasFeishuWS := sp.feishu != nil && sp.feishu.CanSendFallback()
	if sp.st.Settings.NotifyWebhook == "" && !sp.st.Settings.NotifyLark && !hasFeishuWS {
		return false
	}
	if sp.st.Settings.NotifyLevel == "quiet" && role == "collie" && len(opts) == 0 && !check && !externalOrigin {
		return false
	}
	sp.notifyBuf = append(sp.notifyBuf, notice{
		tone:           tone,
		text:           text,
		re:             re,
		options:        opts,
		check:          check,
		externalOrigin: externalOrigin,
	})
	return true
}

// A notice is one thing to tell you: what Collie said (and what about), or
// what needs you.
type notice struct {
	tone, text      string
	topic           string
	workerLabel     string
	re              *Quote
	options         []string
	check           bool
	entryID         string
	instantSent     bool
	suppressMention bool
	externalOrigin  bool
}

func isExternalQuote(q *Quote) bool {
	if q == nil {
		return false
	}
	return cleanSourceURL(q.SourceURL) != "" || cleanSourceLabel(q.SourceLabel) != ""
}

func isExternalChatTrigger(t *Trigger) bool {
	if t == nil {
		return false
	}
	if t.Source == "webhook:"+feishuKind {
		return true
	}
	if t.Source != "chat" {
		return false
	}
	if cleanSourceLabel(t.SourceLabel) != "" {
		return true
	}
	from := strings.TrimSpace(t.From)
	return from != "" && !strings.EqualFold(from, "you")
}

func (sp *Super) hasExternalOriginChainLocked(chain []string) bool {
	if sp == nil || sp.st == nil || len(chain) == 0 {
		return false
	}
	for _, oid := range chain {
		if ref := sp.findEntryLocked(oid); ref != nil && isExternalEntry(ref) {
			return true
		}
	}
	if sp.feishu != nil {
		if _, ok := sp.feishu.lookupFirstOrigin(chain, ""); ok {
			return true
		}
	}
	return false
}

// isExternalReplyOriginLocked reports whether a Collie reply originates from an
// external chat channel (e.g. Feishu WS, Feishu /c or /collie sidecar/bridge
// messages carrying external source metadata/anchors, or workers spawned from
// them). Ordinary Web UI replies—including Web messages that quote an earlier
// external message—return false so Web-active silence stays strict.
func (sp *Super) isExternalReplyOriginLocked(thread, tp string, re *Quote, reID string, originChain []string, sm SourceMeta, reFromFeishu bool, now time.Time) bool {
	if reFromFeishu {
		return true
	}
	if sm.URL != "" || sm.Label != "" {
		return true
	}
	if isExternalQuote(re) {
		return true
	}
	if sp.hasExternalOriginChainLocked(originChain) {
		return true
	}
	if tid := strings.TrimPrefix(strings.TrimSpace(reID), "#"); tid != "" {
		if trig := sp.findTriggerLocked(tid); trig != nil && isExternalChatTrigger(trig) {
			return true
		}
		return false
	}
	// Unquoted reply (reID == "" and re == nil): fall back conservatively to the
	// unambiguous active delivered Router turn on this thread (refusing queued
	// triggers, mixed batches, stale turns, non-chat turns, and cross-topic replies).
	if re == nil {
		if originID := sp.captureDeliveredReplyOriginLocked(thread, tp); originID != "" {
			wantThread := normalizeThreadID(thread)
			fresh := false
			hasExternalTurnTrigger := false
			for _, tid := range sp.routerTurnTriggers {
				trig := sp.findTriggerLocked(tid)
				if trig == nil || trig.Status == "ignored" || trig.Source == "router" {
					continue
				}
				if len(trig.Targets) > 0 && !contains(trig.Targets, routerName) {
					continue
				}
				if trig.Source == "system" && !strings.HasPrefix(trig.From, "routine:") && trig.From != "watchdog" {
					continue
				}
				if normalizeThreadID(trig.Thread) != wantThread {
					continue
				}
				if now.IsZero() || trig.At.IsZero() || now.Sub(trig.At) <= autoSourceReMaxAge {
					fresh = true
				}
				if isExternalChatTrigger(trig) {
					hasExternalTurnTrigger = true
				}
			}
			if !fresh {
				return false
			}
			if hasExternalTurnTrigger {
				return true
			}
			turnChain := append([]string{originID}, sp.originEntryChainLocked(&Quote{Entry: originID}, "")...)
			if sp.hasExternalOriginChainLocked(turnChain) {
				return true
			}
		}
	}
	return false
}

func (sp *Super) noticeHasExternalOriginLocked(n notice) bool {
	if n.externalOrigin || isExternalQuote(n.re) {
		return true
	}
	if sp == nil || sp.st == nil {
		return false
	}
	if n.entryID != "" {
		if e := sp.findEntryLocked(n.entryID); e != nil {
			if isExternalEntry(e) || isExternalQuote(e.Re) {
				return true
			}
			if sp.hasExternalOriginChainLocked(e.feishuOriginChain) {
				return true
			}
			if e.Re != nil && sp.hasExternalOriginChainLocked(sp.originEntryChainLocked(e.Re, "")) {
				return true
			}
		}
	}
	if n.re != nil && sp.hasExternalOriginChainLocked(sp.originEntryChainLocked(n.re, "")) {
		return true
	}
	return false
}

func (n notice) needsYou() bool {
	return n.tone == "blocked" || len(n.options) > 0 || n.check
}

func (n notice) label() string {
	switch {
	case n.needsYou():
		return "Collie · 需要你"
	case n.tone == "error":
		return "Collie · 出错了"
	}
	return "Collie"
}

// noticesText is the plain form (webhooks, and the card's fallback).
func noticesText(ns []notice) string {
	var parts []string
	for _, n := range ns {
		p := n.label() + "：" + clip(n.text, 400)
		if n.re != nil {
			p = "↩ " + n.re.line() + "\n" + p
		}
		if len(n.options) > 0 {
			p += "\n可选：" + strings.Join(n.options, " / ")
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "\n\n")
}

// Seen notes that a page of Collie is open in front of you (the page says so
// every 30 seconds while it is visible). Loopback or unspecified origins (such
// as a local PWA at http://127.0.0.1:17788) still refresh seenAt for active
// notification suppression, but never overwrite seenURL used for cross-device
// links.
func (sp *Super) Seen(url string) {
	sp.mu.Lock()
	sp.seenAt = time.Now()
	if norm, ok := externalWebBaseURL(url, false); ok {
		sp.seenURL = norm
	}
	sp.mu.Unlock()
}

func (sp *Super) resolveJumpLink(seenURL, fallbackBaseURL string) string {
	var base string
	if sp != nil && sp.s != nil {
		base = sp.s.externalWebBaseURL(seenURL, fallbackBaseURL)
	} else {
		base = resolveExternalWebBaseURL(nil, seenURL, fallbackBaseURL, nil, 0, nil)
	}
	if base == "" && (sp == nil || sp.s == nil || sp.s.port <= 0) {
		if u, ok := parseHTTPBaseURL(fallbackBaseURL, false); ok {
			base = normalizeParsedBaseURL(u)
		}
	}
	if base == "" {
		return ""
	}
	return buildCollieJumpURL(base)
}

func (sp *Super) jumpLinkLocked() string {
	if sp == nil {
		return ""
	}
	return sp.resolveJumpLink(sp.seenURL, "")
}

func (sp *Super) jumpLink() string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	seenURL := sp.seenURL
	sp.mu.Unlock()
	return sp.resolveJumpLink(seenURL, "")
}

// sendNotifications paces outgoing notifications: messages are coalesced and
// sent at most every 20 seconds, and normally held back while you are looking
// at Collie (within 75 seconds of Seen) unless AlwaysNotify is on. Replies
// originating from an external chat channel (e.g. Feishu /c, /collie, or a
// tracked external origin) are exempt from the 75-second Web-active silence so
// external triggers still receive their bot reply, while Web-originated notices
// in the same batch remain suppressed.
func (sp *Super) sendNotifications() {
	sp.mu.Lock()
	if len(sp.notifyBuf) == 0 || time.Since(sp.notifyAt) < 20*time.Second {
		sp.mu.Unlock()
		return
	}
	notices := sp.notifyBuf
	for i := range notices {
		if notices[i].entryID != "" {
			if e := sp.findEntryLocked(notices[i].entryID); e != nil {
				if cleanTopic(notices[i].topic) == "" {
					notices[i].topic = sp.effectiveEntryTopicDisplayLocked(e)
				}
				if strings.TrimSpace(notices[i].workerLabel) == "" {
					notices[i].workerLabel = sp.effectiveEntryWorkerLabelLocked(e)
				}
			}
		}
		if !notices[i].externalOrigin {
			notices[i].externalOrigin = sp.noticeHasExternalOriginLocked(notices[i])
		}
	}
	url, toLark := sp.st.Settings.NotifyWebhook, sp.st.Settings.NotifyLark
	alwaysNotify := sp.st.Settings.AlwaysNotify
	looking := time.Since(sp.seenAt) < 75*time.Second
	seenURL := sp.seenURL
	feishuWS := sp.feishu
	useFeishuWS := feishuWS != nil && feishuWS.CanSendFallback()
	sp.notifyBuf, sp.notifyAt = nil, time.Now()
	sp.mu.Unlock()
	if looking && !alwaysNotify {
		var exempt []notice
		for _, n := range notices {
			if n.externalOrigin {
				exempt = append(exempt, n)
			}
		}
		if len(exempt) == 0 {
			return
		}
		notices = exempt
	}
	text := noticesText(notices)
	link := sp.resolveJumpLink(seenURL, "")
	if useFeishuWS {
		var pending []notice
		for _, n := range notices {
			if !n.instantSent {
				pending = append(pending, n)
			}
		}
		if len(pending) > 0 {
			if err := feishuWS.SendNotices(context.Background(), pending, link); err != nil {
				log.Printf("notify feishu ws: %v", err)
			}
		}
	} else if toLark {
		if err := larkSend(notices, link); err != nil {
			log.Printf("notify lark: %v", err)
		}
	}
	if url == "" {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"msg_type": "text", "content": map[string]string{"text": text}, // Feishu/Lark bot
		"text": text, // Slack-style
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if resp, err := http.DefaultClient.Do(req); err != nil {
		log.Printf("notify: %v", err)
	} else {
		resp.Body.Close()
	}
}

// pendingMaxAge bounds unanswered quick-option prompts and standalone --check
// cards in the active pending queue to 24 hours so stale cards fade out of
// active badges while remaining intact in the chat stream and briefings.
const (
	pendingMaxAge      = 24 * time.Hour
	pendingCheckMaxAge = 24 * time.Hour
)

// PendingItem is one active Collie message in chat:main (--opt or --check)
// within pendingMaxAge that still awaits the human's answer or acknowledgement.
type PendingItem struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	Summary    string    `json:"summary"`
	Topic      string    `json:"topic,omitempty"`
	Options    []string  `json:"options,omitempty"`
	Check      bool      `json:"check,omitempty"`
	Reversible bool      `json:"reversible,omitempty"`
	Kind       string    `json:"kind,omitempty"` // "opt" | "check"
}

// PinnedItem is one message in chat:main manually pinned by the human for
// reference/archiving. Unlike PendingItem, pins never expire on a 24h timer,
// do not mix into the pending bar/badge, and stay until explicitly unpinned.
type PinnedItem struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Summary string    `json:"summary"`
	Role    string    `json:"role"`
	Topic   string    `json:"topic,omitempty"`
}

func pinnableEntry(e *Entry) bool {
	return e != nil && e.ID != "" && (e.Thread == "" || e.Thread == mainThread) && (e.Role == "collie" || e.Role == "user")
}

func (sp *Super) entryByIDCachedLocked(id string) *Entry {
	if id == "" {
		return nil
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if e := sp.st.Entries[i]; e != nil && e.ID == id {
			return e
		}
	}
	if e, ok := sp.entryCache[id]; ok {
		return e
	}
	if sp.db != nil {
		if e := loadEntryByID(sp.db, id); e != nil {
			if sp.entryCache == nil {
				sp.entryCache = map[string]*Entry{}
			}
			sp.entryCache[id] = e
			return e
		}
	}
	return nil
}

func (sp *Super) pruneEntryCacheIfUnusedLocked(id string) {
	if sp.entryCache == nil || id == "" {
		return
	}
	if slices.Contains(sp.st.Pinned, id) || slices.Contains(sp.st.PendingIDs, id) {
		return
	}
	delete(sp.entryCache, id)
}

func (sp *Super) persistEntryMutationLocked(e *Entry) {
	if sp == nil || e == nil || e.ID == "" {
		return
	}
	cp := *cloneEntry(e)
	if sp.entryCache != nil {
		if _, ok := sp.entryCache[e.ID]; ok {
			sp.entryCache[e.ID] = &cp
		}
	}
	inMem := false
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i] != nil && sp.st.Entries[i].ID == e.ID {
			inMem = true
			break
		}
	}
	if !inMem && sp.db != nil {
		if err := upsertEntryClapsPinned(sp.db, &cp, sp.pinnedSetLocked()); err != nil {
			log.Printf("persist off-window entry %s: %v", e.ID, err)
		}
	}
}

func (sp *Super) trackPendingLocked(id string) {
	if sp == nil || sp.st == nil || id == "" {
		return
	}
	if slices.Contains(sp.st.PendingIDs, id) {
		return
	}
	sp.st.PendingIDs = append(sp.st.PendingIDs, id)
	if n := len(sp.st.PendingIDs); n > maxTrackedPending {
		dropped := append([]string(nil), sp.st.PendingIDs[:n-maxTrackedPending]...)
		sp.st.PendingIDs = append([]string(nil), sp.st.PendingIDs[n-maxTrackedPending:]...)
		for _, drop := range dropped {
			sp.pruneEntryCacheIfUnusedLocked(drop)
		}
	}
}

func (sp *Super) untrackPendingLocked(id string) bool {
	if sp == nil || sp.st == nil || id == "" {
		return false
	}
	idx := slices.Index(sp.st.PendingIDs, id)
	if idx < 0 {
		return false
	}
	sp.st.PendingIDs = slices.Delete(sp.st.PendingIDs, idx, idx+1)
	sp.pruneEntryCacheIfUnusedLocked(id)
	return true
}

// Pin idempotently pins or unpins one chat:main message and persists it.
func (sp *Super) Pin(id string, pinned bool) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("id is required")
	}
	sp.mu.Lock()
	idx := slices.Index(sp.st.Pinned, id)
	changed := false
	refreshIDs := []string{id}
	if pinned {
		if idx < 0 {
			e := sp.entryByIDCachedLocked(id)
			if !pinnableEntry(e) {
				sp.mu.Unlock()
				return errors.New("找不到这条可钉住的消息")
			}
			sp.st.Pinned = append(sp.st.Pinned, id)
			if n := len(sp.st.Pinned); n > maxPinned {
				dropped := append([]string(nil), sp.st.Pinned[:n-maxPinned]...)
				sp.st.Pinned = append([]string(nil), sp.st.Pinned[n-maxPinned:]...)
				for _, drop := range dropped {
					sp.pruneEntryCacheIfUnusedLocked(drop)
					// The lost +0.35 boost must leave the index too.
					refreshIDs = append(refreshIDs, drop)
				}
			}
			changed = true
		}
	} else if idx >= 0 {
		sp.st.Pinned = slices.Delete(sp.st.Pinned, idx, idx+1)
		sp.pruneEntryCacheIfUnusedLocked(id)
		changed = true
	}
	if changed {
		sp.changedLocked()
	}
	hasDB := sp.db != nil
	sp.mu.Unlock()
	if changed && hasDB {
		sp.flush()
		// flush skips unchanged entry rows, so pin changes never reach the index
		// without this explicit refresh.
		for _, rid := range refreshIDs {
			sp.refreshEntrySearchDoc(rid)
		}
	}
	return nil
}

// Later is kept as a one-release compatibility alias for Pin.
func (sp *Super) Later(id string, on bool) error {
	return sp.Pin(id, on)
}

var errTopicRequired = errors.New("topic is required")

// PinTopic sets or toggles a pinned topic in state, persists it to SQLite, and
// triggers an SSE broadcast when the pinned list changes. Passing nil for
// pinned toggles the topic's current pinned state. Matching is case-insensitive
// over trimmed topic names; on persistence error the in-memory state is kept
// unchanged and no SSE broadcast is emitted.
func (sp *Super) PinTopic(topic string, pinned *bool) (bool, []string, error) {
	topic = cleanPinnedTopicName(topic)
	if topic == "" {
		return false, nil, errTopicRequired
	}
	if sp == nil {
		return false, nil, errors.New("super unavailable")
	}

	sp.flushMu.Lock()
	defer sp.flushMu.Unlock()

	sp.mu.Lock()
	if sp.st == nil {
		sp.mu.Unlock()
		return false, nil, errors.New("state unavailable")
	}
	cur := normalizePinnedTopics(sp.st.PinnedTopics)
	exists := slices.ContainsFunc(cur, func(existing string) bool {
		return pinnedTopicEqual(existing, topic)
	})
	want := !exists
	if pinned != nil {
		want = *pinned
	}
	changed := false
	next := cur
	if want {
		if !exists {
			next = append(slices.Clone(cur), topic)
			if n := len(next); n > maxPinnedTopics {
				next = append([]string(nil), next[n-maxPinnedTopics:]...)
			}
			changed = true
		}
	} else if exists {
		next = slices.DeleteFunc(slices.Clone(cur), func(existing string) bool {
			return pinnedTopicEqual(existing, topic)
		})
		changed = true
	}
	if !changed {
		out := slices.Clone(cur)
		if out == nil {
			out = []string{}
		}
		sp.mu.Unlock()
		return want, out, nil
	}
	if sp.db == nil {
		sp.st.PinnedTopics = next
		out := sp.pinnedTopicsLocked()
		sp.changedLocked()
		sp.mu.Unlock()
		return want, out, nil
	}
	sp.mu.Unlock()

	var out []string
	err := sp.flushLocked(true, func(snap *State) {
		snap.PinnedTopics = slices.Clone(next)
	}, func() {
		sp.st.PinnedTopics = slices.Clone(next)
		out = sp.pinnedTopicsLocked()
		sp.broadcastSSELocked()
	})
	if err != nil {
		return false, nil, err
	}
	return want, out, nil
}

func (sp *Super) pinnedTopicsLocked() []string {
	if sp == nil || sp.st == nil || len(sp.st.PinnedTopics) == 0 {
		return []string{}
	}
	return normalizePinnedTopics(sp.st.PinnedTopics)
}

func (sp *Super) pinnedLocked() []PinnedItem {
	return sp.pinnedWithIndexLocked(nil)
}

func (sp *Super) pinnedWithIndexLocked(byID map[string]*Entry) []PinnedItem {
	if len(sp.st.Pinned) == 0 {
		return []PinnedItem{}
	}
	if byID == nil {
		byID = make(map[string]*Entry, len(sp.st.Entries))
		for _, x := range sp.st.Entries {
			if x != nil && x.ID != "" {
				byID[x.ID] = x
			}
		}
	}
	out := make([]PinnedItem, 0, len(sp.st.Pinned))
	for i := len(sp.st.Pinned) - 1; i >= 0; i-- {
		id := sp.st.Pinned[i]
		e := byID[id]
		if e == nil {
			e = sp.entryByIDCachedLocked(id)
		}
		if !pinnableEntry(e) {
			continue
		}
		sum := pendingEntrySummary(e, e.Options)
		if e.Role == "user" {
			sum = pendingSummary(humanText(e.Text), nil)
			if sum == "" && len(e.Files) > 0 {
				sum = path.Base(strings.ReplaceAll(e.Files[0], "\\", "/"))
			}
		}
		out = append(out, PinnedItem{
			ID:      e.ID,
			At:      e.At,
			Summary: sum,
			Role:    e.Role,
			Topic:   sp.effectiveEntryTopicDisplayWithCacheLocked(e, byID),
		})
	}
	return out
}

// isValidEntryID reports whether id has the canonical entry form "e<positive-int>".
func isValidEntryID(id string) bool {
	if len(id) < 2 || len(id) > 32 || id[0] != 'e' {
		return false
	}
	for i := 1; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return idNum(id) > 0
}

// LastReadEntryID returns the persisted chat:main read cursor, or "" if unset.
func (sp *Super) LastReadEntryID() string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.st.LastReadEntryID
}

// MarkChatRead monotonically advances the persisted chat:main read cursor and
// writes it straight to SQLite kv without a full state rewrite.
func (sp *Super) MarkChatRead(entryID string) (string, bool, error) {
	id := strings.TrimSpace(entryID)
	if !isValidEntryID(id) {
		return "", false, errors.New("invalid entry_id")
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	cur := sp.st.LastReadEntryID
	if idNum(id) <= idNum(cur) {
		return cur, false, nil
	}
	if sp.db != nil {
		if _, err := sp.db.Exec(
			`INSERT INTO kv(k,v) VALUES('last_read_entry_id',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
			id,
		); err != nil {
			return cur, false, err
		}
	} else {
		sp.dirty = true
	}
	sp.st.LastReadEntryID = id
	for ch := range sp.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return id, true, nil
}

var (
	errEntryNotFound  = errors.New("找不到这条消息")
	errNotClappable   = errors.New("只能给 Collie 的回复点赞")
	errNotDownvotable = errors.New("只能给 Collie 的回复点踩")
)

// ClapEntry increments or sets lightweight applause on a Collie reply and persists
// it directly to SQLite without waking the router, creating triggers, or consuming tokens.
// Clapping (> 0) silently clears any active downvote on the same reply.
func (sp *Super) ClapEntry(entryID string, delta int, setVal *int) (int, bool, error) {
	id := strings.TrimSpace(entryID)
	if !isValidEntryID(id) {
		return 0, false, errors.New("invalid entry_id")
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()

	memIdx := -1
	var target *Entry
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i].ID == id {
			memIdx = i
			target = sp.st.Entries[i]
			break
		}
	}
	if target == nil && sp.db != nil {
		target = loadEntryByID(sp.db, id)
	}
	if target == nil {
		return 0, false, errEntryNotFound
	}
	if target.Role != "collie" || (target.Thread != "" && target.Thread != mainThread) {
		return 0, false, errNotClappable
	}
	cur := clampClaps(target.Claps)
	next := cur
	if setVal != nil {
		next = clampClaps(*setVal)
	} else {
		next = clampClaps(cur + delta)
	}
	nextDownvoted := target.Downvoted
	if next > 0 && nextDownvoted {
		nextDownvoted = false
	}
	if next == cur && nextDownvoted == target.Downvoted {
		return cur, false, nil
	}
	// Copy-on-write so any concurrent JSON marshaling of a previous superView snapshot stays race-free.
	cp := *target
	cp.Claps = next
	cp.Downvoted = nextDownvoted
	if sp.db != nil {
		if err := upsertEntryClapsPinned(sp.db, &cp, sp.pinnedSetLocked()); err != nil {
			return cur, false, err
		}
	} else {
		sp.dirty = true
	}
	if memIdx >= 0 {
		sp.st.Entries[memIdx] = &cp
	}
	if sp.entryCache != nil {
		if _, ok := sp.entryCache[id]; ok {
			sp.entryCache[id] = &cp
		}
	}
	for ch := range sp.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return next, true, nil
}

// DownvoteEntry toggles or sets lightweight negative feedback on a Collie reply
// and persists it directly to SQLite without waking the router, creating triggers,
// or consuming tokens. Setting downvoted=true silently clears claps on the same reply.
func (sp *Super) DownvoteEntry(entryID string, setVal *bool) (bool, int, bool, error) {
	id := strings.TrimSpace(entryID)
	if !isValidEntryID(id) {
		return false, 0, false, errors.New("invalid entry_id")
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()

	memIdx := -1
	var target *Entry
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i].ID == id {
			memIdx = i
			target = sp.st.Entries[i]
			break
		}
	}
	if target == nil && sp.db != nil {
		target = loadEntryByID(sp.db, id)
	}
	if target == nil {
		return false, 0, false, errEntryNotFound
	}
	if target.Role != "collie" || (target.Thread != "" && target.Thread != mainThread) {
		return false, 0, false, errNotDownvotable
	}
	cur := target.Downvoted
	curClaps := clampClaps(target.Claps)
	next := !cur
	if setVal != nil {
		next = *setVal
	}
	nextClaps := curClaps
	if next && nextClaps > 0 {
		nextClaps = 0
	}
	if next == cur && nextClaps == curClaps {
		return cur, curClaps, false, nil
	}
	// Copy-on-write so any concurrent JSON marshaling of a previous superView snapshot stays race-free.
	cp := *target
	cp.Downvoted = next
	cp.Claps = nextClaps
	if sp.db != nil {
		if err := upsertEntryClapsPinned(sp.db, &cp, sp.pinnedSetLocked()); err != nil {
			return cur, curClaps, false, err
		}
	} else {
		sp.dirty = true
	}
	if memIdx >= 0 {
		sp.st.Entries[memIdx] = &cp
	}
	if sp.entryCache != nil {
		if _, ok := sp.entryCache[id]; ok {
			sp.entryCache[id] = &cp
		}
	}
	for ch := range sp.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return next, nextClaps, true, nil
}

// Dismiss marks one pending message as acknowledged/ignored by the human and persists it.
func (sp *Super) Dismiss(id string) {
	sp.dismiss(id, true)
}

func (sp *Super) dismissWithoutSync(id string) {
	sp.dismiss(id, false)
}

func (sp *Super) dismiss(id string, syncExternal bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	now := time.Now()
	sp.mu.Lock()
	if sp.st.Dismissed == nil {
		sp.st.Dismissed = map[string]bool{}
	}
	e := sp.entryByIDCachedLocked(id)
	isAction := e == nil || (e.Role == "collie" && (len(cleanOptions(e.Options)) > 0 || e.Check))
	untracked := sp.untrackPendingLocked(id)
	changed := untracked
	if isAction && !sp.st.Dismissed[id] {
		sp.st.Dismissed[id] = true
		changed = true
	}
	if e != nil && e.Role == "collie" && len(cleanOptions(e.Options)) > 0 && (e.Pick == nil || e.Pick.State == PickStateReceded) {
		e.Pick = &DecisionPick{State: "dismissed", At: now}
		sp.persistEntryMutationLocked(e)
		changed = true
	}
	sp.revokeApprovalForEntryLocked(id)
	if changed {
		sp.dropNotifyBufLocked(map[string]bool{id: true})
		sp.changedLocked()
	}
	hasDB := sp.db != nil
	mgr := sp.integrations
	sp.mu.Unlock()
	if changed && hasDB {
		sp.flush()
	}
	if changed && syncExternal && isAction && mgr != nil {
		go mgr.SyncResolved(context.Background(), id, "已在网页端标记已处理", "")
	}
}

// inReplyChain reports whether startID reaches targetID by following Quote
// parent pointers (with a cycle-safe hop cap).
func inReplyChain(startID, targetID string, parentOf map[string]string) bool {
	if startID == "" || targetID == "" {
		return false
	}
	cur := startID
	for step := 0; step < 64 && cur != ""; step++ {
		if cur == targetID {
			return true
		}
		cur = parentOf[cur]
	}
	return false
}

// pendingLocked computes unanswered --opt and --check Collie messages in chat:main.
func (sp *Super) pendingLocked(now time.Time) []PendingItem {
	return sp.pendingForThreadLocked(mainThread, now)
}

// pendingWithIndexLocked returns pendingLocked's items along with the in-memory
// entry lookup maps it already constructed, so snapshot assembly can reuse them
// in pinnedWithIndexLocked and superTopicsWithIndexLocked without rebuilding.
func (sp *Super) pendingWithIndexLocked(now time.Time) ([]PendingItem, superEntryIndex) {
	return sp.pendingForThreadWithIndexLocked(mainThread, now, pendingMaxAge)
}

var (
	pendingFenceRe = regexp.MustCompile("(?s)```.*?```")
	pendingImgRe   = regexp.MustCompile(`\[image:[^\]]+\]`)
	pendingLinkRe  = regexp.MustCompile(`\[([^\]\n]+)\]\([^)\n]+\)`)
	pendingListRe  = regexp.MustCompile(`^\s*(?:[#>*•\-]+|\d+[.)])\s+`)
)

func pendingEntrySummary(e *Entry, opts []string) string {
	if e == nil {
		return ""
	}
	if s := pendingSummary(e.Text, opts); s != "" {
		return s
	}
	for _, fp := range e.Files {
		fp = strings.TrimSpace(fp)
		if fp != "" {
			return clip(path.Base(strings.ReplaceAll(fp, "\\", "/")), 120)
		}
	}
	return ""
}

func pendingSummary(text string, opts []string) string {
	s := pendingFenceRe.ReplaceAllString(text, " ")
	s = pendingImgRe.ReplaceAllString(s, " ")
	s = pendingLinkRe.ReplaceAllString(s, "$1")
	var parts []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(pendingListRe.ReplaceAllString(l, ""))
		l = strings.TrimSpace(mdMarks.Replace(l))
		if l != "" {
			parts = append(parts, l)
		}
	}
	out := oneLine(strings.Join(parts, " "))
	if out == "" {
		out = strings.Join(opts, " / ")
	}
	if out == "" {
		out = oneLine(text)
	}
	return clip(out, 120)
}

// humanText is your message as you wrote it: without the attachment list and
// the notes the hub adds for Collie.
func humanText(t string) string {
	if i := strings.Index(t, "\n\n[The human picked"); i >= 0 {
		t = t[:i]
	}
	if i := strings.LastIndex(t, "附件：\n"); i >= 0 {
		t = strings.TrimSpace(t[:i]) + " 📎"
	}
	return strings.TrimSpace(t)
}

const (
	defaultSearchLimit = 30
	maxSearchLimit     = 50
	searchSnippetRunes = 140
	searchLeadRunes    = 36
)

var (
	searchCodeFenceRe     = regexp.MustCompile("(?s)```[^\\n`]*\\n?(.*?)(?:```|$)")
	searchLinkKeepURLRe   = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\n]+)\)`)
	searchQuoteLeadRe     = regexp.MustCompile(`^\s*[#>*•]+\s+`)
	searchBulletRe        = regexp.MustCompile(`^\s*-\s+`)
	searchWorkerChatterRe = regexp.MustCompile(`\s(完成了一轮|等你确认|已停止|已退出|回来了（herdr 恢复了它的窗格）)$`)
)

func entryInThread(e *Entry, thread string) bool {
	if e == nil || e.ID == "" {
		return false
	}
	if thread == mainThread {
		return e.Thread == "" || e.Thread == mainThread
	}
	return e.Thread == thread
}

// isHiddenMainEntry mirrors the frontend's isHiddenSuperEntry so main-chat
// search never returns an un-jumpable hidden target.
func isHiddenMainEntry(e *Entry) bool {
	if e == nil || e.ID == "" {
		return true
	}
	if e.Role == "user" && e.InPlace && e.Re != nil && e.Re.Entry != "" {
		return true
	}
	if e.Ref == routerName && e.Tone == "info" && e.Role != "user" && e.Role != "collie" {
		return true
	}
	if e.Role == "event" && e.Ref != "" && e.Ref != routerName &&
		(e.Tone == "done" || e.Tone == "info" || e.Tone == "blocked") &&
		searchWorkerChatterRe.MatchString(e.Text) {
		return true
	}
	if e.Role == "event" && e.Ref != "" && e.Ref != routerName &&
		e.Tone == "error" && workerErrorChatterRe.MatchString(e.Text) {
		return true
	}
	return false
}

func toLowerRunes(s string) []rune {
	rs := []rune(s)
	out := make([]rune, len(rs))
	for i, r := range rs {
		out[i] = unicode.ToLower(r)
	}
	return out
}

func runesIndexFold(hayLow, needleLow []rune) int {
	n, m := len(hayLow), len(needleLow)
	if m == 0 {
		return 0
	}
	if m > n {
		return -1
	}
	first := needleLow[0]
	limit := n - m
	for i := 0; i <= limit; i++ {
		if hayLow[i] != first {
			continue
		}
		ok := true
		for j := 1; j < m; j++ {
			if hayLow[i+j] != needleLow[j] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// cleanSearchText turns raw Markdown entry text into clean single-line plain text
// while preserving code block bodies, numbers, paths, and (when includeURLs is set)
// link target URLs and quick-reply options.
func cleanSearchText(e *Entry, includeURLs bool) string {
	t := e.Text
	if e.Role == "user" {
		if i := strings.Index(t, "\n\n[The human picked"); i >= 0 {
			t = t[:i]
		}
		if i := strings.LastIndex(t, "附件：\n"); i >= 0 {
			head := strings.TrimSpace(t[:i])
			att := strings.Join(strings.Fields(t[i+len("附件：\n"):]), " ")
			if att != "" {
				t = strings.TrimSpace(head + " 📎 " + att)
			} else {
				t = head
			}
		}
	}
	t = searchCodeFenceRe.ReplaceAllString(t, " $1 ")
	if !includeURLs {
		t = pendingImgRe.ReplaceAllString(t, " ")
		t = pendingLinkRe.ReplaceAllString(t, "$1")
	} else {
		t = searchLinkKeepURLRe.ReplaceAllString(t, "$1 ($2)")
	}
	var parts []string
	for _, l := range strings.Split(t, "\n") {
		l = searchQuoteLeadRe.ReplaceAllString(l, "")
		l = searchBulletRe.ReplaceAllString(l, "")
		l = strings.TrimSpace(mdMarks.Replace(l))
		if l != "" {
			parts = append(parts, l)
		}
	}
	if includeURLs && len(e.Options) > 0 {
		parts = append(parts, strings.Join(e.Options, " / "))
	}
	if includeURLs {
		if sl := cleanSourceLabel(e.SourceLabel); sl != "" {
			parts = append(parts, sl)
		}
	}
	out := oneLine(strings.Join(parts, " "))
	if out == "" {
		out = oneLine(e.Text)
	}
	return out
}

func matchTermsSnippet(text string, terms [][]rune) (string, bool) {
	if text == "" {
		return "", false
	}
	orig := []rune(text)
	low := make([]rune, len(orig))
	for i, r := range orig {
		low[i] = unicode.ToLower(r)
	}
	firstIdx := -1
	for ti, tr := range terms {
		idx := runesIndexFold(low, tr)
		if idx < 0 {
			return "", false
		}
		if ti == 0 {
			firstIdx = idx
		}
	}
	if len(orig) <= searchSnippetRunes {
		return text, true
	}
	start := max(0, firstIdx-searchLeadRunes)
	end := start + searchSnippetRunes
	if end > len(orig) {
		end = len(orig)
		start = max(0, end-searchSnippetRunes)
	}
	if termEnd := firstIdx + len(terms[0]); termEnd > end && termEnd <= len(orig) {
		if len(terms[0]) >= searchSnippetRunes {
			start = firstIdx
			end = min(len(orig), firstIdx+searchSnippetRunes)
		} else {
			end = termEnd
			start = max(0, end-searchSnippetRunes)
		}
	}
	out := string(orig[start:end])
	if start > 0 {
		out = "…" + strings.TrimLeft(out, " ")
	}
	if end < len(orig) {
		out = strings.TrimRight(out, " ") + "…"
	}
	return out, true
}

// ---------------------------------------------------------------- recall

func formatShowAgo(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds ago", int(d/time.Second))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	}
	if d < 24*time.Hour {
		h := int(d / time.Hour)
		m := int((d % time.Hour) / time.Minute)
		if m > 0 {
			return fmt.Sprintf("%dh%dm ago", h, m)
		}
		return fmt.Sprintf("%dh ago", h)
	}
	days := int(d / (24 * time.Hour))
	h := int((d % (24 * time.Hour)) / time.Hour)
	if h > 0 {
		return fmt.Sprintf("%dd%dh ago", days, h)
	}
	return fmt.Sprintf("%dd ago", days)
}

func formatShowProgress(todo *TodoProgress) string {
	if todo == nil || todo.Total <= 0 {
		return ""
	}
	step := todo.Step
	if step <= 0 {
		step = todo.Done
	}
	if cur := strings.TrimSpace(firstLine(todo.Current)); cur != "" {
		return fmt.Sprintf("step %d/%d · %s", step, todo.Total, clip(cur, 90))
	}
	if todo.Done >= todo.Total {
		return fmt.Sprintf("step %d/%d (done)", todo.Total, todo.Total)
	}
	return fmt.Sprintf("step %d/%d", step, todo.Total)
}

func (sp *Super) workerShowSignals(w *Worker, isLocal bool, lastActive time.Time) (time.Time, *TodoProgress) {
	var todo *TodoProgress
	sess := w.Session
	localPane, machine := split(w.PaneID)
	if !w.Ended && localPane != "" {
		titles.Lock()
		if c := titles.by[machine]; c != nil && c.m != nil {
			if ps, ok := c.m[localPane]; ok {
				todo = cloneTodoProgress(ps.Todo)
				if sess == "" {
					sess = ps.Session
				}
			}
		}
		titles.Unlock()
	}
	if isLocal && sp.s != nil && w.Kind != "" && (sess != "" || (!w.Ended && localPane != "")) {
		txKind := sp.s.resolveTranscriptKind(w.Kind)
		var txPath, txFormat string
		if sess != "" {
			txPath, txFormat = sp.s.findTranscript(txKind, "id", sess, localPane, w.Cwd)
		} else {
			txPath, txFormat = sp.s.findTranscript(txKind, "", "", localPane, w.Cwd)
		}
		if txPath != "" {
			if mtime, ok := fileModTimeWithFull(txPath); ok && mtime.After(lastActive) {
				lastActive = mtime
			}
			if fresh := transcriptTodoProgress(txPath, txFormat); fresh != nil {
				todo = fresh
			}
		}
	}
	return lastActive, todo
}

// Show renders any object by id with links to related ids (chain of recall).
func (sp *Super) Show(id string) (string, bool) {
	return sp.show(id, true)
}

func (sp *Super) show(id string, includeApprovalToken bool) (string, bool) {
	rawID := strings.TrimSpace(id)
	cleanID := strings.TrimPrefix(rawID, "#")
	if rawID == "" {
		return "", false
	}
	sp.mu.Lock()
	var b strings.Builder
	if t := sp.findTriggerLocked(cleanID); t != nil {
		fmt.Fprintf(&b, "trigger %s\nsource: %s  thread: %s  from: %s  at: %s  status: %s  action: %s\n", t.ID, t.Source, t.Thread, t.From, t.At.Format(time.RFC3339), t.Status, t.Action)
		if lbl := cleanSourceLabel(t.SourceLabel); lbl != "" {
			fmt.Fprintf(&b, "via: %s\n", lbl)
		}
		tp := cleanTopic(t.Topic)
		if tp == "" {
			tp = sp.workerEventTopicLocked(t.Source, t.From, t.Ref)
		}
		if tp != "" {
			fmt.Fprintf(&b, "topic: %s\n", tp)
		}
		if t.Ref != "" {
			fmt.Fprintf(&b, "ref: %s\n", t.Ref)
		}
		if t.Entry != "" {
			fmt.Fprintf(&b, "entry: %s\n", t.Entry)
		}
		if tok := strings.TrimSpace(t.ApprovalToken); includeApprovalToken && tok != "" {
			fmt.Fprintf(&b, "approval_token: %s\n", tok)
		}
		if sc := cleanSourceContext(t.SourceContext); sc != "" {
			fmt.Fprintf(&b, "\nQuoted context:\n%s\n", sc)
		}
		fmt.Fprintf(&b, "\n%s\n", t.Text)
		sp.mu.Unlock()
		return b.String(), true
	}
	if isValidEntryID(cleanID) {
		if e := sp.findEntryLocked(cleanID); e != nil {
			fmt.Fprintf(&b, "entry %s\nrole: %s  thread: %s  at: %s", e.ID, e.Role, orStr(e.Thread, mainThread), e.At.Format(time.RFC3339))
			if e.Channel != "" {
				fmt.Fprintf(&b, "  channel: %s", e.Channel)
			}
			if e.Tone != "" {
				fmt.Fprintf(&b, "  tone: %s", e.Tone)
			}
			b.WriteString("\n")
			if lbl := cleanSourceLabel(e.SourceLabel); lbl != "" {
				fmt.Fprintf(&b, "via: %s\n", lbl)
			}
			if tp := cleanTopic(e.Topic); tp != "" {
				fmt.Fprintf(&b, "topic: %s\n", tp)
			}
			if e.Ref != "" {
				fmt.Fprintf(&b, "ref: %s\n", e.Ref)
			}
			if e.Re != nil && (e.Re.Entry != "" || e.Re.Text != "") {
				fmt.Fprintf(&b, "in_reply_to: %s (%s): %s\n", e.Re.Entry, e.Re.Who, oneLine(e.Re.Text))
			}
			if len(e.Files) > 0 {
				fmt.Fprintf(&b, "files: %s\n", strings.Join(e.Files, ", "))
			}
			if len(e.Options) > 0 {
				fmt.Fprintf(&b, "options: %s\n", strings.Join(e.Options, " | "))
			}
			if e.Pick != nil {
				fmt.Fprintf(&b, "pick: %s (%s)\n", e.Pick.State, oneLine(e.Pick.Text))
			}
			fmt.Fprintf(&b, "\n%s\n", e.Text)
			sp.mu.Unlock()
			return b.String(), true
		}
	}
	if th := sp.st.Threads[rawID]; th != nil {
		fmt.Fprintf(&b, "thread %s\nsubscribers: %s\nrecent triggers:\n", th.ID, strings.Join(th.Subscribers, ", "))
		ids := th.Triggers
		if len(ids) > 15 {
			ids = ids[len(ids)-15:]
		}
		for _, tid := range ids {
			if t := sp.findTriggerLocked(tid); t != nil {
				fmt.Fprintf(&b, "  #%s %s %s: %s\n", t.ID, t.At.Format("01-02 15:04"), t.Source, clip(firstLine(t.Text), 90))
			}
		}
		sp.mu.Unlock()
		return b.String(), true
	}
	w := sp.st.Workers[rawID]
	if w == nil {
		sp.mu.Unlock()
		return "", false
	}
	wc := *w
	now := sp.now()
	isLocal := sp.isLocalMachine(w.Machine)
	lastActive := w.CreatedAt
	for _, ts := range []time.Time{
		w.ReportAt,
		sp.gc.activity[w.Name],
		sp.workerTurnAt[w.Name],
		sp.workerPromptAt[w.Name],
		sp.lastScreen[w.Name].since,
	} {
		if ts.After(lastActive) {
			lastActive = ts
		}
	}
	if w.IdleSince != nil && w.IdleSince.After(lastActive) {
		lastActive = *w.IdleSince
	}
	sp.mu.Unlock()

	lastActive, todo := sp.workerShowSignals(&wc, isLocal, lastActive)

	fmt.Fprintf(&b, "worker %s (%s)\n", wc.Name, wc.Kind)
	if wc.Label != "" {
		fmt.Fprintf(&b, "label: %s\n", wc.Label)
	}
	if wc.Topic != "" {
		fmt.Fprintf(&b, "topic: %s\n", wc.Topic)
	}
	if wc.OriginEntry != "" {
		fmt.Fprintf(&b, "origin: %s\n", wc.OriginEntry)
	}
	fmt.Fprintf(&b, "status: %s  thread: %s  pane: %s  cwd: %s\ncreated: %s by %s\n", wc.Status, wc.Thread, wc.PaneID, wc.Cwd, wc.CreatedAt.Format("01-02 15:04"), wc.CreatedBy)
	if !lastActive.IsZero() {
		fmt.Fprintf(&b, "last active: %s (%s)\n", lastActive.Format("01-02 15:04"), formatShowAgo(now.Sub(lastActive)))
	}
	if prog := formatShowProgress(todo); prog != "" {
		fmt.Fprintf(&b, "progress: %s\n", prog)
	}
	fmt.Fprintf(&b, "\ntask:\n%s\n", wc.Task)
	if wc.LastError != "" {
		fmt.Fprintf(&b, "\nlast error: %s\n", wc.LastError)
	}
	if wc.LastReport != "" {
		fmt.Fprintf(&b, "\nlast report (%s):\n%s\n", wc.ReportAt.Format("01-02 15:04"), wc.LastReport)
	}
	if wc.Note != "" {
		fmt.Fprintf(&b, "\nnote: %s\n", wc.Note)
	}
	src := "recent-unwrapped"
	if wc.Status == "working" || wc.Status == "starting" {
		src = "visible"
	}
	if !isLocal {
		fmt.Fprintf(&b, "\nmachine: %s (remote worker)", wc.Machine)
	}
	fmt.Fprintf(&b, "\nterminal: %s show --screen %s --source %s --lines 80\n", sp.cliBin(), wc.Name, src)
	return b.String(), true
}

func (sp *Super) List() string {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "machines (pass the name to `%s spawn --machine`):\n", sp.cliBin())
	if sp.s != nil && sp.s.herdr != nil {
		for _, m := range sp.s.herdr.Machines() {
			state := "online"
			if !m.Local && !m.Online {
				state = "offline"
			}
			id := m.ID
			if m.Local {
				id = "hub"
			}
			displayName := firstNonEmpty(strings.TrimSpace(m.Alias), strings.TrimSpace(m.Name), id)
			fmt.Fprintf(&b, "  %-14s %-8s %s  home=%s\n", id, state, displayName, m.Home)
		}
	}
	b.WriteString("workers:\n")
	names := make([]string, 0, len(sp.st.Workers))
	for n := range sp.st.Workers {
		names = append(names, n)
	}
	sort.Strings(names)
	any := false
	for _, n := range names {
		w := sp.st.Workers[n]
		if w.Ended && time.Since(w.CreatedAt) > 24*time.Hour {
			continue
		}
		any = true
		labelCol := ""
		if w.Label != "" {
			labelCol = fmt.Sprintf("label=%q  ", w.Label)
		}
		fmt.Fprintf(&b, "  %-14s %-8s %-8s thread=%s  %s%s\n", w.Name, w.Kind, w.Status, w.Thread, labelCol, clip(firstLine(w.Task), 70))
	}
	if !any {
		b.WriteString("  (none)\n")
	}
	b.WriteString("threads:\n")
	ths := make([]*Thread, 0, len(sp.st.Threads))
	for _, th := range sp.st.Threads {
		ths = append(ths, th)
	}
	sort.Slice(ths, func(i, j int) bool { return ths[i].LastAt.After(ths[j].LastAt) })
	for i, th := range ths {
		if i >= 12 {
			break
		}
		fmt.Fprintf(&b, "  %-28s last=%s subscribers=%s\n", th.ID, th.LastAt.Format("01-02 15:04"), strings.Join(th.Subscribers, ","))
	}
	b.WriteString("timers:\n")
	for _, t := range sp.st.Timers {
		if t.Enabled {
			fmt.Fprintf(&b, "  %s %q next=%s → %s\n", t.ID, t.Spec, t.NextRun.Format("01-02 15:04"), clip(t.Text, 60))
		}
	}
	return b.String()
}
