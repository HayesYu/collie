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

// pendingForThreadLocked computes unanswered --opt and --check Collie messages
// in thread (empty defaults to chat:main).
//
// An item leaves pending when:
//  1. the human dismissed it (/api/super/dismiss or /api/super/dismiss-all),
//  2. it has any DecisionPick (picked, custom, dismissed, superseded, receded),
//  3. the human replied on its reply chain (re.entry reaches e.id or vice versa).
func (sp *Super) pendingForThreadLocked(thread string, now time.Time) []PendingItem {
	th := normalizeThreadID(thread)
	es := sp.st.Entries
	parentOf := make(map[string]string, len(es))
	for _, x := range es {
		if x != nil && x.ID != "" && x.Re != nil && x.Re.Entry != "" {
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
			if inReplyChain(reID, e.ID, parentOf) || inReplyChain(e.ID, reID, parentOf) {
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
// preceding chat message (user or collie; system/worker events are skipped)
// before beforeIdx. If that single entry is an open --opt card created within
// adjacentRecedeMaxAge (5 minutes), mark it PickStateReceded so it leaves the
// pending count/bar while staying softly dimmed and clickable in the stream.
// Earlier pending cards and --check cards are never touched.
// Returns the receded entry ID, or "" if nothing changed. Caller holds sp.mu.
func (sp *Super) recedeAdjacentOptionLocked(thread string, beforeIdx int, now time.Time) string {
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
	var prev *Entry
	for i := beforeIdx - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || normalizeThreadID(e.Thread) != th {
			continue
		}
		if e.Role == "event" {
			continue
		}
		prev = e
		break
	}
	if prev == nil || prev.Role != "collie" || prev.ID == "" {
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
