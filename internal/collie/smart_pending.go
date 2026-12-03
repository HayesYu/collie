package collie

import (
	"context"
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

// pendingForThreadLocked computes unanswered --opt and --check Collie messages
// in thread (empty defaults to chat:main).
//
// An item leaves pending when:
//  1. the human dismissed it (/api/super/dismiss or /api/super/dismiss-all),
//  2. it has any DecisionPick (picked, custom, dismissed, superseded, receded),
//  3. the human replied directly to e (re.entry == e.id) or replied on its
//     same-topic reply chain (never resolved by an indirect reply belonging to
//     a different topic).
func (sp *Super) pendingForThreadLocked(thread string, now time.Time) []PendingItem {
	th := normalizeThreadID(thread)
	es := sp.st.Entries
	parentOf := make(map[string]string, len(es))
	byID := make(map[string]*Entry, len(es))
	for _, x := range es {
		if x == nil || x.ID == "" {
			continue
		}
		byID[x.ID] = x
		if x.Re != nil && x.Re.Entry != "" {
			parentOf[x.ID] = x.Re.Entry
		}
	}
	var out []PendingItem
	for i, e := range es {
		if e == nil || e.Role != "collie" || normalizeThreadID(e.Thread) != th || (len(e.Options) == 0 && !e.Check) || e.ID == "" {
			continue
		}
		if sp.st.Dismissed[e.ID] || e.Pick != nil {
			continue
		}
		if !now.IsZero() && !e.At.IsZero() && now.Sub(e.At) > pendingMaxAge {
			continue
		}
		opts := cleanOptions(e.Options)
		if len(opts) == 0 && !e.Check {
			continue
		}
		eTopic := effectiveEntryTopicInMap(e, byID, sp.st.Workers)
		resolved := false
		for j := i + 1; j < len(es); j++ {
			next := es[j]
			if next == nil || normalizeThreadID(next.Thread) != th {
				continue
			}
			if next.Role != "user" || next.Re == nil || next.Re.Entry == "" {
				continue
			}
			reID := next.Re.Entry
			if reID == e.ID {
				resolved = true
				break
			}
			if inReplyChain(reID, e.ID, parentOf) || inReplyChain(e.ID, reID, parentOf) {
				nextTopic := effectiveEntryTopicInMap(next, byID, sp.st.Workers)
				if topicsConflict(eTopic, nextTopic) {
					continue
				}
				resolved = true
				break
			}
		}
		if !resolved {
			out = append(out, PendingItem{
				ID:      e.ID,
				At:      e.At,
				Summary: pendingSummary(e.Text, opts),
				Options: opts,
				Check:   e.Check,
			})
		}
	}
	return out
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
	sp.dropNotifyBufLocked(map[string]bool{target.ID: true})
	sp.changed()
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
	sp.dropNotifyBufLocked(map[string]bool{prev.ID: true})
	sp.changed()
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
	for _, x := range sp.st.Entries {
		if x != nil && x.ID != "" {
			byID[x.ID] = x
		}
	}
	rTopic := effectiveEntryTopicInMap(collieReply, byID, sp.st.Workers)
	if rTopic == "" {
		return nil
	}

	type userFollow struct {
		idx     int
		reID    string
		reIsDec bool
		reKnown bool
	}
	var userFollows []userFollow
	for j := 0; j < rIdx; j++ {
		u := sp.st.Entries[j]
		if u == nil || u.Role != "user" || normalizeThreadID(u.Thread) != th {
			continue
		}
		if effectiveEntryTopicInMap(u, byID, sp.st.Workers) != rTopic {
			continue
		}
		uf := userFollow{idx: j}
		if u.Re != nil && u.Re.Entry != "" {
			uf.reID = u.Re.Entry
			if reEntry := byID[uf.reID]; reEntry != nil {
				uf.reKnown = true
				uf.reIsDec = reEntry.Role == "collie" && (len(cleanOptions(reEntry.Options)) > 0 || reEntry.Check)
			}
		}
		userFollows = append(userFollows, uf)
	}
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
		if len(cleanOptions(cand.Options)) == 0 {
			continue
		}
		if cand.Pick != nil || sp.st.Dismissed[cand.ID] {
			continue
		}
		if effectiveEntryTopicInMap(cand, byID, sp.st.Workers) != rTopic {
			continue
		}
		hasQualifyingUser := false
		for k := len(userFollows) - 1; k >= 0; k-- {
			uf := userFollows[k]
			if uf.idx <= i {
				break
			}
			if uf.reID == "" || uf.reID == cand.ID || (uf.reKnown && !uf.reIsDec) {
				hasQualifyingUser = true
				break
			}
		}
		if !hasQualifyingUser {
			continue
		}
		cand.Pick = &DecisionPick{State: PickStateReceded, At: now}
		receded = append(receded, cand.ID)
		recededSet[cand.ID] = true
	}
	if len(receded) > 0 {
		sp.dropNotifyBufLocked(recededSet)
		sp.changed()
	}
	return receded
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
			if e := sp.findEntryLocked(id); e != nil && normalizeThreadID(e.Thread) != th {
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
	for _, id := range targets {
		if sp.st.Dismissed == nil {
			sp.st.Dismissed = map[string]bool{}
		}
		changed := !sp.st.Dismissed[id]
		if e := sp.findEntryLocked(id); e != nil && e.Role == "collie" && len(cleanOptions(e.Options)) > 0 && (e.Pick == nil || e.Pick.State == PickStateReceded) {
			e.Pick = &DecisionPick{State: "dismissed", At: now}
			changed = true
		}
		if changed {
			sp.st.Dismissed[id] = true
			dismissed = append(dismissed, id)
			dismissedSet[id] = true
		}
	}
	if len(dismissed) > 0 {
		sp.dropNotifyBufLocked(dismissedSet)
		sp.changed()
	}
	hasDB := sp.db != nil
	mgr := sp.integrations
	sp.mu.Unlock()

	if len(dismissed) > 0 && hasDB {
		sp.flush()
	}
	if len(dismissed) > 0 && mgr != nil {
		idsCopy := append([]string(nil), dismissed...)
		go func() {
			for _, id := range idsCopy {
				mgr.SyncResolved(context.Background(), id, "已在网页端标记已处理", "")
			}
		}()
	}
	return dismissed
}
