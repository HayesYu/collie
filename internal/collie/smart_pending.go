package collie

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Smart pending resolution rules (#t17337):
//
//  1. Quoted text reply closes the referenced pending --opt or --check card in
//     the same thread immediately (Pick.State = "custom" + Dismissed).
//  2. Unquoted plain-text reply checks ONLY the immediately preceding chat
//     message (role user/collie, skipping system/worker events) in the same
//     thread: if it is an open --opt card sent within adjacentRecedeMaxAge
//     (5 minutes), ONLY that card recedes out of pending (Pick.State =
//     "receded") while staying softly dimmed and clickable in the chat stream.
//     Older cards, --check items, and async earlier pending cards are NEVER
//     touched.
//  3. Batch DismissAll clears all currently pending items in a thread in one
//     idempotent call and broadcasts immediately over SSE.
//
// Locking convention: helpers with the Locked suffix require sp.mu to be held.

const (
	// PickStateReceded marks an immediately-preceding --opt card that stepped
	// back from the pending count/bar after an unquoted direct reply within
	// adjacentRecedeMaxAge. Unlike dismissed/picked, its buttons remain
	// clickable so the human can still tap one if the direct reply was another
	// topic.
	PickStateReceded = "receded"

	// adjacentRecedeMaxAge bounds Rule 2 so stale --opt cards older than 5
	// minutes are never auto-receded by an unquoted message.
	adjacentRecedeMaxAge = 5 * time.Minute
)

// effectiveEntryTopicInMap resolves an entry's canonical topic key by checking
// its own Topic first, then its quoted worker's Topic, then walking its
// Re.Entry parent chain (cycle-safe, max 64 hops). Returns "" when untagged.
func effectiveEntryTopicInMap(e *Entry, byID map[string]*Entry, workers map[string]*Worker) string {
	cur := e
	for step := 0; step < 64 && cur != nil; step++ {
		if k := normalizeTopicKey(cur.Topic); k != "" {
			return k
		}
		if cur.Re != nil && cur.Re.Worker != "" && workers != nil {
			if w := workers[cur.Re.Worker]; w != nil {
				if k := normalizeTopicKey(w.Topic); k != "" {
					return k
				}
			}
		}
		if cur.Re == nil || cur.Re.Entry == "" || byID == nil {
			break
		}
		cur = byID[cur.Re.Entry]
	}
	return ""
}

// effectiveEntryTopicDisplayInMap mirrors effectiveEntryTopicInMap while
// preserving display casing (after cleanTopic) for UI badges and summaries.
func effectiveEntryTopicDisplayInMap(e *Entry, byID map[string]*Entry, workers map[string]*Worker) string {
	cur := e
	for step := 0; step < 64 && cur != nil; step++ {
		if tp := cleanTopic(cur.Topic); tp != "" {
			return tp
		}
		if cur.Re != nil && cur.Re.Worker != "" && workers != nil {
			if w := workers[cur.Re.Worker]; w != nil {
				if tp := cleanTopic(w.Topic); tp != "" {
					return tp
				}
			}
		}
		if cur.Re == nil || cur.Re.Entry == "" || byID == nil {
			break
		}
		cur = byID[cur.Re.Entry]
	}
	return ""
}

// effectiveEntryTopicLocked resolves e's canonical topic key under sp.mu.
func (sp *Super) effectiveEntryTopicLocked(e *Entry) string {
	if e == nil {
		return ""
	}
	if k := normalizeTopicKey(e.Topic); k != "" {
		return k
	}
	if e.Re != nil && e.Re.Worker != "" && sp.st.Workers != nil {
		if w := sp.st.Workers[e.Re.Worker]; w != nil {
			if k := normalizeTopicKey(w.Topic); k != "" {
				return k
			}
		}
	}
	if e.Re == nil || e.Re.Entry == "" {
		return ""
	}
	byID := make(map[string]*Entry, len(sp.st.Entries))
	for _, x := range sp.st.Entries {
		if x != nil && x.ID != "" {
			byID[x.ID] = x
		}
	}
	return effectiveEntryTopicInMap(e, byID, sp.st.Workers)
}

func pendingKindRank(p PendingItem) int {
	switch p.Kind {
	case "opt":
		if p.Reversible {
			return 1
		}
		return 0
	case "check":
		return 2
	}
	if len(p.Options) > 0 {
		if p.Reversible {
			return 1
		}
		return 0
	}
	if p.Check {
		return 2
	}
	return 3
}

func (sp *Super) effectiveEntryTopicDisplayWithCacheLocked(e *Entry, byID map[string]*Entry) string {
	cur := e
	for step := 0; step < 64 && cur != nil; step++ {
		if tp := cleanTopic(cur.Topic); tp != "" {
			return tp
		}
		if cur.Re != nil && cur.Re.Worker != "" && sp.st.Workers != nil {
			if w := sp.st.Workers[cur.Re.Worker]; w != nil {
				if tp := cleanTopic(w.Topic); tp != "" {
					return tp
				}
			}
		}
		if cur.Re == nil || cur.Re.Entry == "" {
			break
		}
		if next := byID[cur.Re.Entry]; next != nil {
			cur = next
		} else if step < 8 {
			cur = sp.entryByIDCachedLocked(cur.Re.Entry)
		} else {
			break
		}
	}
	return ""
}

// pendingForThreadLocked computes active unanswered --opt and --check Collie
// messages in thread (empty defaults to chat:main) within pendingMaxAge (24h).
//
// Tracked --opt/--check IDs (st.PendingIDs) fall back to SQLite when an entry
// has rolled off the 600-entry in-memory window within 24h. Pinned messages are
// completely separate and never included here.
// Output is sorted by priority: opt > check, newest first within each kind.
func (sp *Super) pendingForThreadLocked(thread string, now time.Time) []PendingItem {
	return sp.pendingForThreadWithMaxAgeLocked(thread, now, pendingMaxAge)
}

type superEntryIndex struct {
	byID    map[string]*Entry
	idxByID map[string]int
}

func (sp *Super) pendingForThreadWithMaxAgeLocked(thread string, now time.Time, optMaxAge time.Duration) []PendingItem {
	items, _ := sp.pendingForThreadWithIndexLocked(thread, now, optMaxAge)
	return items
}

func (sp *Super) pendingForThreadWithIndexLocked(thread string, now time.Time, optMaxAge time.Duration) ([]PendingItem, superEntryIndex) {
	th := normalizeThreadID(thread)
	es := sp.st.Entries
	parentOf := make(map[string]string, len(es))
	byID := make(map[string]*Entry, len(es))
	idxByID := make(map[string]int, len(es))
	type userReplyRef struct {
		idx int
		ent *Entry
	}
	var userReplies []userReplyRef
	for i, x := range es {
		if x == nil || x.ID == "" {
			continue
		}
		byID[x.ID] = x
		idxByID[x.ID] = i
		if x.Re != nil && x.Re.Entry != "" {
			parentOf[x.ID] = x.Re.Entry
			if x.Role == "user" && normalizeThreadID(x.Thread) == th {
				userReplies = append(userReplies, userReplyRef{idx: i, ent: x})
			}
		}
	}

	resolvedByReply := func(e *Entry, startIdx int, eTopic string) bool {
		if len(userReplies) == 0 {
			return false
		}
		eNum := idNum(e.ID)
		for _, ur := range userReplies {
			if startIdx >= 0 && ur.idx <= startIdx {
				continue
			}
			next := ur.ent
			if startIdx < 0 && eNum > 0 && idNum(next.ID) > 0 && idNum(next.ID) <= eNum {
				continue
			}
			reID := next.Re.Entry
			if reID == e.ID {
				return true
			}
			// Only walk upward from reID to its ancestors: quoting an upstream
			// message must never cascade downward to close later descendant
			// pending cards in the same reply chain.
			if inReplyChain(reID, e.ID, parentOf) {
				nextTopic := effectiveEntryTopicInMap(next, byID, sp.st.Workers)
				if topicsConflict(eTopic, nextTopic) {
					continue
				}
				return true
			}
		}
		return false
	}

	var out []PendingItem
	seen := map[string]bool{}
	considerAction := func(e *Entry, idx int) {
		if e == nil || e.Role != "collie" || normalizeThreadID(e.Thread) != th || e.ID == "" || seen[e.ID] {
			return
		}
		if len(e.Options) == 0 && !e.Check {
			return
		}
		if sp.st.Dismissed[e.ID] || e.Pick != nil {
			return
		}
		opts := cleanOptions(e.Options)
		if len(opts) == 0 && !e.Check {
			return
		}
		maxAge := optMaxAge
		if len(opts) == 0 && e.Check {
			maxAge = pendingCheckMaxAge
		}
		if !now.IsZero() && !e.At.IsZero() && maxAge > 0 && now.Sub(e.At) > maxAge {
			return
		}
		if idx < 0 && e.Re != nil && e.Re.Entry != "" {
			if _, ok := parentOf[e.ID]; !ok {
				parentOf[e.ID] = e.Re.Entry
			}
		}
		topicDisplay := sp.effectiveEntryTopicDisplayWithCacheLocked(e, byID)
		if resolvedByReply(e, idx, normalizeTopicKey(topicDisplay)) {
			return
		}
		kind := "check"
		if len(opts) > 0 {
			kind = "opt"
		}
		seen[e.ID] = true
		out = append(out, PendingItem{
			ID:         e.ID,
			At:         e.At,
			Summary:    pendingEntrySummary(e, opts),
			Topic:      topicDisplay,
			Options:    opts,
			Check:      e.Check,
			Reversible: e.Reversible && len(opts) > 0 && len(e.SwitchOptions) == 0,
			Kind:       kind,
		})
	}

	for _, id := range sp.st.PendingIDs {
		if id == "" || seen[id] {
			continue
		}
		e := byID[id]
		idx := -1
		if e != nil {
			idx = idxByID[id]
		} else {
			e = sp.entryByIDCachedLocked(id)
		}
		considerAction(e, idx)
	}
	for i, e := range es {
		considerAction(e, i)
	}

	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := pendingKindRank(out[i]), pendingKindRank(out[j])
		if ri != rj {
			return ri < rj
		}
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.After(out[j].At)
		}
		ni, nj := idNum(out[i].ID), idNum(out[j].ID)
		if ni != nj {
			return ni > nj
		}
		return out[i].ID > out[j].ID
	})
	return out, superEntryIndex{byID: byID, idxByID: idxByID}
}

// resolvePendingChainForUserReplyLocked durably closes tracked --opt/--check
// items resolved via reply chain by userEntry so they never resurrect after
// userEntry rolls off the 600-entry memory window. Caller holds sp.mu.
func (sp *Super) resolvePendingChainForUserReplyLocked(userEntry *Entry, thread string) []string {
	if sp == nil || sp.st == nil || len(sp.st.PendingIDs) == 0 || userEntry == nil || userEntry.Role != "user" {
		return nil
	}
	if userEntry.Re == nil || userEntry.Re.Entry == "" {
		return nil
	}
	th := normalizeThreadID(thread)
	es := sp.st.Entries
	byID := make(map[string]*Entry, len(es))
	parentOf := make(map[string]string, len(es))
	for _, x := range es {
		if x == nil || x.ID == "" {
			continue
		}
		byID[x.ID] = x
		if x.Re != nil && x.Re.Entry != "" {
			parentOf[x.ID] = x.Re.Entry
		}
	}
	reID := userEntry.Re.Entry
	// Seed parentOf along reID's ancestor chain (falling back to SQLite for
	// off-window entries) so quoting a reply still closes tracked ancestor
	// pending items without ever cascading downward to descendants.
	cur := reID
	for step := 0; step < 64 && cur != ""; step++ {
		if p, ok := parentOf[cur]; ok {
			cur = p
			continue
		}
		anc := byID[cur]
		if anc == nil {
			anc = sp.entryByIDCachedLocked(cur)
		}
		if anc == nil || anc.Re == nil || anc.Re.Entry == "" {
			break
		}
		parentOf[cur] = anc.Re.Entry
		cur = anc.Re.Entry
	}
	userTopic := normalizeTopicKey(sp.effectiveEntryTopicDisplayWithCacheLocked(userEntry, byID))
	var closed []string
	kept := make([]string, 0, len(sp.st.PendingIDs))
	for _, id := range sp.st.PendingIDs {
		e := sp.entryByIDCachedLocked(id)
		if e == nil || normalizeThreadID(e.Thread) != th {
			kept = append(kept, id)
			continue
		}
		match := reID == id
		if !match && inReplyChain(reID, id, parentOf) {
			eTopic := normalizeTopicKey(sp.effectiveEntryTopicDisplayWithCacheLocked(e, byID))
			if !topicsConflict(eTopic, userTopic) {
				match = true
			}
		}
		if match {
			if sp.st.Dismissed == nil {
				sp.st.Dismissed = map[string]bool{}
			}
			sp.st.Dismissed[id] = true
			closed = append(closed, id)
			continue
		}
		kept = append(kept, id)
	}
	if len(closed) > 0 {
		sp.st.PendingIDs = kept
		for _, id := range closed {
			sp.pruneEntryCacheIfUnusedLocked(id)
		}
		sp.changedLocked()
	}
	return closed
}

// resolveQuotedPendingLocked implements Rule 1: when the human sends a quoted
// plain-text reply referencing an unresolved --opt (including a soft-receded
// one) or --check Collie entry in the same thread, settle it as "custom" and
// record Dismissed durably. Caller holds sp.mu.
func (sp *Super) resolveQuotedPendingLocked(target *Entry, thread, text string, now time.Time, inPlace bool) bool {
	if target == nil || target.ID == "" || target.Role != "collie" {
		return false
	}
	if normalizeThreadID(target.Thread) != normalizeThreadID(thread) {
		return false
	}
	hasOpts := len(cleanOptions(target.Options)) > 0
	if !hasOpts && !target.Check {
		return false
	}
	if target.Pick != nil && target.Pick.State != PickStateReceded {
		return false
	}
	if !hasOpts && sp.st.Dismissed[target.ID] {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	if sp.st.Dismissed == nil {
		sp.st.Dismissed = map[string]bool{}
	}
	target.Pick = &DecisionPick{
		State:   "custom",
		Text:    strings.TrimSpace(text),
		At:      now,
		InPlace: inPlace,
	}
	sp.st.Dismissed[target.ID] = true
	sp.untrackPendingLocked(target.ID)
	sp.persistEntryMutationLocked(target)
	sp.dropNotifyBufLocked(map[string]bool{target.ID: true})
	sp.changedLocked()
	return true
}

// recedeAdjacentOptionLocked implements Rule 2: when the human sends an
// unquoted plain-text message in thread, inspect ONLY the immediately
// preceding same-topic chat message (user or collie; system/worker events —
// and, when userEntry has an explicit topic, entries from conflicting topics —
// are skipped) before beforeIdx. If that single entry is an open --opt card
// sharing the exact same effective topic (or both untagged) created within
// adjacentRecedeMaxAge (5 minutes), mark it PickStateReceded so it leaves the
// pending count/bar while staying softly dimmed and clickable in the stream.
// Cross-topic cards, earlier pending cards, and --check cards are never
// touched. Returns the receded entry ID, or "" if nothing changed.
// Caller holds sp.mu.
func (sp *Super) recedeAdjacentOptionLocked(thread string, beforeIdx int, userEntry *Entry, now time.Time) string {
	th := normalizeThreadID(thread)
	if beforeIdx > len(sp.st.Entries) {
		beforeIdx = len(sp.st.Entries)
	}
	if beforeIdx <= 0 {
		return ""
	}
	if now.IsZero() {
		now = time.Now()
	}
	byID := make(map[string]*Entry, len(sp.st.Entries))
	for _, x := range sp.st.Entries {
		if x != nil && x.ID != "" {
			byID[x.ID] = x
		}
	}
	uTopic := effectiveEntryTopicInMap(userEntry, byID, sp.st.Workers)
	var prev *Entry
	var prevTopic string
	for i := beforeIdx - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || normalizeThreadID(e.Thread) != th {
			continue
		}
		if e.Role == "event" {
			continue
		}
		eTopic := effectiveEntryTopicInMap(e, byID, sp.st.Workers)
		if uTopic != "" && eTopic != uTopic {
			continue
		}
		prev = e
		prevTopic = eTopic
		break
	}
	if prev == nil || prev.Role != "collie" || prev.ID == "" {
		return ""
	}
	// Cross-topic safety: require the exact same effective topic (or both
	// untagged). An unquoted user message arriving before topic classification
	// (uTopic == "") must never prematurely recede a named-topic --opt card;
	// if the router later binds the same topic onto the user message,
	// recedeAdjacentOptionForEntryLocked handles the recede then.
	if prevTopic != uTopic {
		return ""
	}
	// Strictly --opt cards only: pure --check todos never auto-recede.
	if len(cleanOptions(prev.Options)) == 0 {
		return ""
	}
	// Already settled, dismissed, or receded.
	if prev.Pick != nil || sp.st.Dismissed[prev.ID] {
		return ""
	}
	if prev.At.IsZero() {
		return ""
	}
	age := now.Sub(prev.At)
	if age < 0 {
		age = 0
	}
	if age > adjacentRecedeMaxAge {
		return ""
	}
	prev.Pick = &DecisionPick{State: PickStateReceded, At: now}
	sp.untrackPendingLocked(prev.ID)
	sp.persistEntryMutationLocked(prev)
	sp.dropNotifyBufLocked(map[string]bool{prev.ID: true})
	sp.changedLocked()
	return prev.ID
}

// recedeAdjacentOptionForEntryLocked re-evaluates Rule 2 for an unquoted user
// entry after a topic is backbound onto it (e.g. via reply/spawn --topic).
// Caller holds sp.mu.
func (sp *Super) recedeAdjacentOptionForEntryLocked(eid string) string {
	idx := sp.entryIndexLocked(eid)
	if idx <= 0 {
		return ""
	}
	u := sp.st.Entries[idx]
	if u == nil || u.Role != "user" || u.Re != nil {
		return ""
	}
	return sp.recedeAdjacentOptionLocked(u.Thread, idx, u, u.At)
}

type topicUserFollow struct {
	idx     int
	reID    string
	reIdx   int
	reIsDec bool
	reKnown bool
}

// collectTopicUserFollowsLocked gathers all user messages before beforeIdx in
// the same thread and canonical topic, along with metadata about any entry they
// quote, so both recedeTopicProgressedOptionsLocked and
// supersedeTopicProgressedOptionsLocked share the exact same Signal (a)
// progression predicate. Caller holds sp.mu.
func (sp *Super) collectTopicUserFollowsLocked(th, rTopic string, beforeIdx int, byID map[string]*Entry, idxByID map[string]int) []topicUserFollow {
	var userFollows []topicUserFollow
	for j := 0; j < beforeIdx; j++ {
		u := sp.st.Entries[j]
		if u == nil || u.Role != "user" || normalizeThreadID(u.Thread) != th {
			continue
		}
		if effectiveEntryTopicInMap(u, byID, sp.st.Workers) != rTopic {
			continue
		}
		uf := topicUserFollow{idx: j, reIdx: -1}
		if u.Re != nil && u.Re.Entry != "" {
			uf.reID = u.Re.Entry
			if reEntry := byID[uf.reID]; reEntry != nil {
				uf.reKnown = true
				uf.reIdx = idxByID[uf.reID]
				uf.reIsDec = reEntry.Role == "collie" && (len(cleanOptions(reEntry.Options)) > 0 || reEntry.Check)
			}
		}
		userFollows = append(userFollows, uf)
	}
	return userFollows
}

// hasTopicUserProgression reports whether userFollows contains at least one
// qualifying same-topic user message strictly after candIdx. A user message
// quoting an earlier upstream entry (reIdx < candIdx) or a different decision
// card is a side-branch / targeted reply and must never recede or supersede a
// later open --opt card.
func hasTopicUserProgression(candID string, candIdx int, userFollows []topicUserFollow) bool {
	for k := len(userFollows) - 1; k >= 0; k-- {
		uf := userFollows[k]
		if uf.idx <= candIdx {
			break
		}
		if uf.reID == "" || uf.reID == candID || (uf.reKnown && !uf.reIsDec && uf.reIdx > candIdx) {
			return true
		}
	}
	return false
}

func withinBurstWindow(a, b time.Time, max time.Duration) bool {
	if a.IsZero() || b.IsZero() {
		return false
	}
	d := b.Sub(a)
	if d < 0 {
		d = -d
	}
	return d <= max
}

// recedeTopicProgressedOptionsLocked relaxes Rule 2 for named-topic threads:
// when Collie posts a substantive progression reply in a named topic, any
// earlier still-open --opt card in the exact same thread and canonical topic
// that has at least one subsequent qualifying user message in the same topic
// before this Collie reply is marked PickStateReceded — even if more than
// adjacentRecedeMaxAge (5 minutes) has elapsed or other topics were
// interleaved in between.
//
// Safety invariants:
//   - Requires a non-empty canonical topic on collieReply (untagged chat never
//     triggers this rule).
//   - Never touches --opt cards from a different topic or untagged cards.
//   - Never touches pure --check items (only cards with options).
//   - Requires a subsequent user message in the same topic between the old
//     --opt card and collieReply (a follow-up Collie note alone never recedes).
//   - A user message explicitly targeting a DIFFERENT --opt/--check card does
//     not count as answering a sibling --opt card.
//
// Caller holds sp.mu.
func (sp *Super) recedeTopicProgressedOptionsLocked(collieReply *Entry, now time.Time) []string {
	if sp == nil || sp.st == nil || collieReply == nil || collieReply.Role != "collie" || collieReply.ID == "" {
		return nil
	}
	if len(collieReply.SwitchOptions) > 0 || collieReply.Tone == "peer-note" || strings.TrimSpace(collieReply.Text) == "" {
		return nil
	}
	rIdx := sp.entryIndexLocked(collieReply.ID)
	if rIdx <= 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	th := normalizeThreadID(collieReply.Thread)
	byID := make(map[string]*Entry, len(sp.st.Entries))
	idxByID := make(map[string]int, len(sp.st.Entries))
	for idx, x := range sp.st.Entries {
		if x != nil && x.ID != "" {
			byID[x.ID] = x
			idxByID[x.ID] = idx
		}
	}
	rTopic := effectiveEntryTopicInMap(collieReply, byID, sp.st.Workers)
	if rTopic == "" {
		return nil
	}

	userFollows := sp.collectTopicUserFollowsLocked(th, rTopic, rIdx, byID, idxByID)
	if len(userFollows) == 0 {
		return nil
	}

	var receded []string
	recededSet := map[string]bool{}
	for i := 0; i < rIdx; i++ {
		cand := sp.st.Entries[i]
		if cand == nil || cand.Role != "collie" || cand.ID == "" || normalizeThreadID(cand.Thread) != th {
			continue
		}
		// Strictly --opt cards only: pure --check todos never auto-recede.
		if len(cleanOptions(cand.Options)) == 0 || len(cand.SwitchOptions) > 0 {
			continue
		}
		if cand.Pick != nil || sp.st.Dismissed[cand.ID] {
			continue
		}
		if effectiveEntryTopicInMap(cand, byID, sp.st.Workers) != rTopic {
			continue
		}
		if !hasTopicUserProgression(cand.ID, i, userFollows) {
			continue
		}
		cand.Pick = &DecisionPick{State: PickStateReceded, At: now}
		sp.untrackPendingLocked(cand.ID)
		sp.persistEntryMutationLocked(cand)
		receded = append(receded, cand.ID)
		recededSet[cand.ID] = true
	}
	if len(receded) > 0 {
		sp.dropNotifyBufLocked(recededSet)
		sp.changedLocked()
	}
	return receded
}

// supersedeTopicProgressedOptionsLocked upgrades earlier open or softly
// receded --opt cards in the exact same thread and canonical named topic to
// PickStateSuperseded (pointing at newE, with chain compression) when Collie
// writes a newer --opt card backed by one of two human progression signals:
//
//  1. Regular same-topic progression: a qualifying same-topic user message
//     appeared in (idx(cand), idx(newE)), reusing hasTopicUserProgression so
//     upstream quotes (#t26614) and sibling decision cards remain protected.
//  2. Burst-inversion progression: cand replied to a user message candOrigin
//     (originIdx < idx(cand)), while newE explicitly replies to an unquoted
//     same-topic user message uNew (newE.Re.Entry == uNew.ID && uNew.Re == nil)
//     that arrived in (originIdx, idx(cand)) within adjacentRecedeMaxAge (5m)
//     of both candOrigin and cand.
//
// Safety invariants:
//   - Requires a non-empty canonical topic on newE (cross-topic and untagged
//     cards are strictly isolated).
//   - Skips SwitchOptions and peer-note replies; never touches pure --check
//     cards or SwitchOptions cards.
//   - Protects parallel sibling --opt cards emitted without a qualifying human
//     progression signal (including two cards replying to the same user turn).
//
// Caller holds sp.mu.
func (sp *Super) supersedeTopicProgressedOptionsLocked(newE *Entry, now time.Time) []string {
	if sp == nil || sp.st == nil || newE == nil || newE.Role != "collie" || newE.ID == "" {
		return nil
	}
	if len(cleanOptions(newE.Options)) == 0 || len(newE.SwitchOptions) > 0 || newE.Tone == "peer-note" {
		return nil
	}
	if newE.Pick != nil && newE.Pick.State == PickStateSuperseded {
		return nil
	}
	newIdx := sp.entryIndexLocked(newE.ID)
	if newIdx <= 0 {
		return nil
	}
	if now.IsZero() {
		now = newE.At
	}
	if now.IsZero() {
		now = time.Now()
	}
	th := normalizeThreadID(newE.Thread)
	byID := make(map[string]*Entry, len(sp.st.Entries))
	idxByID := make(map[string]int, len(sp.st.Entries))
	for idx, x := range sp.st.Entries {
		if x != nil && x.ID != "" {
			byID[x.ID] = x
			idxByID[x.ID] = idx
		}
	}
	rTopic := effectiveEntryTopicInMap(newE, byID, sp.st.Workers)
	if rTopic == "" {
		return nil
	}

	userFollows := sp.collectTopicUserFollowsLocked(th, rTopic, newIdx, byID, idxByID)

	// Signal (b) pre-check: newE explicitly replies to an unquoted same-topic
	// user message uNew in the same thread.
	var uNew *Entry
	uNewIdx := -1
	if newE.Re != nil && newE.Re.Entry != "" {
		if u := byID[newE.Re.Entry]; u != nil && u.Role == "user" &&
			normalizeThreadID(u.Thread) == th && u.Re == nil &&
			effectiveEntryTopicInMap(u, byID, sp.st.Workers) == rTopic {
			if idx, ok := idxByID[u.ID]; ok && idx < newIdx {
				uNew = u
				uNewIdx = idx
			}
		}
	}
	if len(userFollows) == 0 && uNew == nil {
		return nil
	}

	var superseded []string
	supersededSet := map[string]bool{}
	for i := 0; i < newIdx; i++ {
		cand := sp.st.Entries[i]
		if cand == nil || cand.ID == "" || cand.ID == newE.ID || normalizeThreadID(cand.Thread) != th {
			continue
		}
		if len(cand.SwitchOptions) > 0 || !sp.optionCardOpenLocked(cand) {
			continue
		}
		if effectiveEntryTopicInMap(cand, byID, sp.st.Workers) != rTopic {
			continue
		}

		progressed := hasTopicUserProgression(cand.ID, i, userFollows)
		if !progressed && uNew != nil && uNewIdx < i && cand.Re != nil && cand.Re.Entry != "" {
			if candOrigin := byID[cand.Re.Entry]; candOrigin != nil &&
				candOrigin.Role == "user" && normalizeThreadID(candOrigin.Thread) == th &&
				!topicsConflict(effectiveEntryTopicInMap(candOrigin, byID, sp.st.Workers), rTopic) {
				if originIdx, ok := idxByID[candOrigin.ID]; ok && originIdx < uNewIdx &&
					withinBurstWindow(candOrigin.At, uNew.At, adjacentRecedeMaxAge) &&
					withinBurstWindow(uNew.At, cand.At, adjacentRecedeMaxAge) {
					progressed = true
				}
			}
		}
		if !progressed {
			continue
		}
		if sp.markSupersededLocked(cand, newE.ID, now) {
			superseded = append(superseded, cand.ID)
			supersededSet[cand.ID] = true
		}
	}
	if len(superseded) > 0 {
		sp.dropNotifyBufLocked(supersededSet)
		sp.changedLocked()
	}
	return superseded
}

// DismissAll implements Rule 3: idempotently marks all currently pending items
// in thread (default chat:main), or the specified subset of IDs if non-empty,
// as dismissed, persists immediately, wakes SSE subscribers, and syncs
// external cards. Returns the slice of newly dismissed entry IDs.
func (sp *Super) DismissAll(thread string, ids []string) []string {
	th := normalizeThreadID(thread)
	now := time.Now()

	sp.mu.Lock()
	var targets []string
	seen := map[string]bool{}
	if len(ids) > 0 {
		for _, raw := range ids {
			id := strings.TrimSpace(raw)
			if id == "" || seen[id] {
				continue
			}
			if e := sp.entryByIDCachedLocked(id); e != nil && normalizeThreadID(e.Thread) != th {
				continue
			}
			seen[id] = true
			targets = append(targets, id)
		}
	} else {
		for _, p := range sp.pendingForThreadLocked(th, now) {
			if p.ID == "" || seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			targets = append(targets, p.ID)
		}
	}

	dismissed := make([]string, 0, len(targets))
	dismissedSet := map[string]bool{}
	syncIDs := make([]string, 0, len(targets))
	for _, id := range targets {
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
			dismissed = append(dismissed, id)
			dismissedSet[id] = true
			if isAction {
				syncIDs = append(syncIDs, id)
			}
		}
	}
	if len(dismissed) > 0 {
		sp.dropNotifyBufLocked(dismissedSet)
		sp.changedLocked()
	}
	hasDB := sp.db != nil
	mgr := sp.integrations
	sp.mu.Unlock()

	if len(dismissed) > 0 && hasDB {
		sp.flush()
	}
	if len(syncIDs) > 0 && mgr != nil {
		idsCopy := append([]string(nil), syncIDs...)
		go func() {
			for _, id := range idsCopy {
				mgr.SyncResolved(context.Background(), id, "已在网页端标记已处理", "")
			}
		}()
	}
	return dismissed
}

// errBatchApplyRejected signals that an explicit batch apply-recommended request
// included a non-reversible item, terminal approval, or entry without options.
var errBatchApplyRejected = errors.New("batch apply-recommended rejected")

// AppliedRecommendedDecision describes one reversible pending card resolved by
// ApplyRecommended via its recommended first option.
type AppliedRecommendedDecision struct {
	ID      string `json:"id"`
	Option  string `json:"option"`
	Trigger string `json:"trigger,omitempty"`
}

// ApplyRecommended atomically applies the recommended (first) option for
// explicitly reversible --opt pending cards in thread.
//
// Safety invariants:
//   - Only Collie --opt entries with Reversible == true, non-empty options, and
//     no SwitchOptions are eligible.
//   - When ids is non-empty, EVERY requested ID is validated up front; if ANY
//     ID is a terminal approval (e.g. "ask:..."), unknown, wrong-thread,
//     non-reversible, lacks options, or is a quota-switch card, the entire batch
//     is rejected with errBatchApplyRejected and zero mutations occur.
//   - When ids is empty, only currently pending reversible --opt items in thread
//     are applied; irreversible cards, --check, later, and terminal approvals are
//     never touched.
func (sp *Super) ApplyRecommended(thread string, ids []string) ([]AppliedRecommendedDecision, error) {
	th := normalizeThreadID(thread)
	now := time.Now()

	sp.mu.Lock()
	var targets []*Entry
	var targetOpts []string
	seen := map[string]bool{}

	if len(ids) > 0 {
		for _, raw := range ids {
			id := strings.TrimSpace(raw)
			if id == "" || !isValidEntryID(id) {
				sp.mu.Unlock()
				return nil, fmt.Errorf("%w: %q is not a reversible pending entry", errBatchApplyRejected, raw)
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			e := sp.entryByIDCachedLocked(id)
			if e == nil || e.Role != "collie" || normalizeThreadID(e.Thread) != th {
				sp.mu.Unlock()
				return nil, fmt.Errorf("%w: entry %s not found in %s", errBatchApplyRejected, id, th)
			}
			opts := cleanOptions(e.Options)
			if !e.Reversible || len(opts) == 0 || len(e.SwitchOptions) > 0 {
				sp.mu.Unlock()
				return nil, fmt.Errorf("%w: entry %s is not marked reversible with options", errBatchApplyRejected, id)
			}
			// Already resolved (idempotent skip after confirming the item itself was reversible).
			if sp.st.Dismissed[e.ID] || (e.Pick != nil && e.Pick.State != PickStateReceded) {
				continue
			}
			if !e.At.IsZero() && now.Sub(e.At) > pendingMaxAge {
				continue
			}
			targets = append(targets, e)
			targetOpts = append(targetOpts, opts[0])
		}
	} else {
		for _, p := range sp.pendingForThreadLocked(th, now) {
			if p.Kind != "opt" || !p.Reversible || len(p.Options) == 0 || p.ID == "" || seen[p.ID] {
				continue
			}
			e := sp.entryByIDCachedLocked(p.ID)
			if e == nil || !e.Reversible || len(e.SwitchOptions) > 0 {
				continue
			}
			opts := cleanOptions(e.Options)
			if len(opts) == 0 {
				continue
			}
			seen[p.ID] = true
			targets = append(targets, e)
			targetOpts = append(targetOpts, opts[0])
		}
	}

	applied := make([]AppliedRecommendedDecision, 0, len(targets))
	type resolvedSync struct {
		id      string
		summary string
	}
	var syncs []resolvedSync
	dropSet := make(map[string]bool, len(targets))
	for i, e := range targets {
		pickedLabel := targetOpts[i]
		e.Pick = &DecisionPick{State: "picked", Text: pickedLabel, At: now}
		sp.untrackPendingLocked(e.ID)
		sp.persistEntryMutationLocked(e)
		dropSet[e.ID] = true
		swept := sp.supersedeExactPeersOnPickLocked(e, now)
		for _, sid := range swept {
			dropSet[sid] = true
			syncs = append(syncs, resolvedSync{id: sid, summary: "相同选项组已随该提问的回答自动顶替"})
		}
		text := "[The human picked option \"" + clip(oneLine(pickedLabel), 300) + "\" in reply to your message \"" + clip(e.Text, 240) + "\"]\n" + pickedLabel
		t := sp.ingestLocked("chat", th, "you", text, "", "", e.ID)
		trigID := ""
		if t != nil {
			t.Immediate = true
			trigID = t.ID
			if tok, ok := sp.activateApprovalOnPickLocked(e.ID, pickedLabel, t.ID, now); ok {
				t.ApprovalToken = tok
			}
		}
		applied = append(applied, AppliedRecommendedDecision{
			ID:      e.ID,
			Option:  pickedLabel,
			Trigger: trigID,
		})
		syncs = append(syncs, resolvedSync{id: e.ID, summary: "已在网页端按推荐选择：" + clip(oneLine(pickedLabel), 40)})
	}
	if len(applied) > 0 {
		sp.dropNotifyBufLocked(dropSet)
		sp.changedLocked()
	}
	hasDB := sp.db != nil
	mgr := sp.integrations
	sp.mu.Unlock()

	if len(applied) > 0 {
		if hasDB {
			sp.flush()
		}
		sp.wakeRouterLoop()
		if mgr != nil && len(syncs) > 0 {
			syncsCopy := append([]resolvedSync(nil), syncs...)
			go func() {
				for _, sc := range syncsCopy {
					mgr.SyncResolved(context.Background(), sc.id, sc.summary, "")
				}
			}()
		}
	}
	return applied, nil
}
