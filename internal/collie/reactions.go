package collie

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	ReactionAck      = "ack"
	ReactionWatching = "watching"
	ReactionApproved = "approved"

	ReactionByCollie = "collie"
	ReactionByYou    = "you"

	legacyReactionNoted  = "noted"
	maxReactionNoteRunes = 80
)

var (
	errInvalidReactionKind = errors.New("invalid reaction kind (supported: ack | watching | approved)")
	errInvalidReactionBy   = errors.New("invalid reaction actor (supported: collie | you)")
	errNotReactable        = errors.New("只能给主对话中的消息贴轻表态")
)

func normalizeReactionKind(raw string) (string, bool) {
	k := strings.ToLower(strings.TrimSpace(raw))
	switch k {
	case ReactionAck, "paw", "ok", "got_it", "got-it", "received", "on_it", "on-it":
		return ReactionAck, true
	case ReactionWatching, "eyes", "look", "looking", "listening":
		return ReactionWatching, true
	case ReactionApproved, "nod", "spark", "sparkle", "agree", "lgtm", "like", "check", "check_mark":
		return ReactionApproved, true
	default:
		return "", false
	}
}

// normalizeStoredReactionKind validates persisted reaction rows and gracefully
// degrades legacy "noted" records onto "ack" without accepting "noted" on new writes.
func normalizeStoredReactionKind(raw string) (string, bool) {
	if kind, ok := normalizeReactionKind(raw); ok {
		return kind, true
	}
	if strings.ToLower(strings.TrimSpace(raw)) == legacyReactionNoted {
		return ReactionAck, true
	}
	return "", false
}

func normalizeReactionBy(raw string) (string, bool) {
	b := strings.ToLower(strings.TrimSpace(raw))
	switch b {
	case "", ReactionByCollie, "assistant", "router":
		return ReactionByCollie, true
	case ReactionByYou, "human", "user":
		return ReactionByYou, true
	default:
		return "", false
	}
}

func cleanReactionNote(raw string) string {
	s := strings.TrimSpace(oneLine(raw))
	if s == "" {
		return ""
	}
	if len(s) <= maxReactionNoteRunes || utf8.RuneCountInString(s) <= maxReactionNoteRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxReactionNoteRunes {
			return strings.TrimRight(s[:i], " \t")
		}
		n++
	}
	return s
}

func reactionActorRank(by string) int {
	if by == ReactionByCollie {
		return 0
	}
	return 1
}

// normalizeEntryReactions validates, deduplicates (at most one active reaction
// per actor), and orders reactions deterministically (collie first, then you).
func normalizeEntryReactions(in []EntryReaction) []EntryReaction {
	if len(in) == 0 {
		return nil
	}
	var out []EntryReaction
	idxByActor := make(map[string]int, 2)
	for _, r := range in {
		kind, ok := normalizeStoredReactionKind(r.Kind)
		if !ok {
			continue
		}
		by, ok := normalizeReactionBy(r.By)
		if !ok {
			continue
		}
		clean := EntryReaction{
			Kind: kind,
			By:   by,
			Note: cleanReactionNote(r.Note),
			At:   r.At,
		}
		if idx, exists := idxByActor[by]; exists {
			out[idx] = clean
		} else {
			idxByActor[by] = len(out)
			out = append(out, clean)
		}
	}
	if len(out) == 0 {
		return nil
	}
	if len(out) > 1 && reactionActorRank(out[0].By) > reactionActorRank(out[1].By) {
		out[0], out[1] = out[1], out[0]
	}
	return out
}

func cloneEntryReactions(in []EntryReaction) []EntryReaction {
	if len(in) == 0 {
		return nil
	}
	cp := make([]EntryReaction, len(in))
	copy(cp, in)
	return cp
}

// ReactEntryOpts configures a lightweight monochrome reaction update on a chat entry.
type ReactEntryOpts struct {
	Target string // entry ID ("e42") or trigger ID ("t123" / "#t123")
	Kind   string // ack | watching | approved (empty allowed when Remove=true)
	Note   string // optional short semantic hover note (<= 80 runes)
	By     string // "collie" (default) | "you"
	Toggle bool   // if true: same (by, kind) removes it; different kind switches to it
	Remove bool   // if true: removes actor's reaction (if Kind specified, only when matching)
}

// ReactEntryResult summarizes the persisted post-mutation reaction state on an entry.
type ReactEntryResult struct {
	EntryID   string          `json:"entry_id"`
	Reactions []EntryReaction `json:"reactions"`
	SilentAck bool            `json:"silent_ack"`
	Changed   bool            `json:"changed"`
}

func (sp *Super) resolveReactionTargetIDLocked(raw string) (string, error) {
	id := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if id == "" {
		return "", errors.New("invalid entry_id")
	}
	if strings.HasPrefix(id, "t") && idNum(id) > 0 {
		trig := sp.findTriggerLocked(id)
		if trig == nil {
			return "", errEntryNotFound
		}
		if eid := chatTriggerEntryID(trig); isValidEntryID(eid) {
			return eid, nil
		}
		if ref := strings.TrimSpace(trig.Ref); isValidEntryID(ref) {
			return ref, nil
		}
		return "", errEntryNotFound
	}
	if !isValidEntryID(id) {
		return "", errors.New("invalid entry_id")
	}
	return id, nil
}

// ReactEntry sets, switches, toggles, or removes a lightweight monochrome hand-drawn
// reaction on a chat:main entry and persists it directly to SQLite without waking the
// router, creating triggers, adding a chat floor, or consuming tokens.
//
// Coexistence with SilentAck:
//   - Setting or switching Collie's explicit reaction preserves SilentAck so the
//     human retains the "ask for reply" affordance when Collie did not send text,
//     while the unified UI bottom-edge slot displays the explicit reaction alone
//     with zero duplicate paw.
//   - Removing Collie's "ack" reaction (or clearing with Kind="") or toggling off
//     an active/implicit "ack" clears SilentAck so no ghost paw remains.
func (sp *Super) ReactEntry(opts ReactEntryOpts) (ReactEntryResult, error) {
	if sp == nil {
		return ReactEntryResult{}, errors.New("super not initialized")
	}
	by, ok := normalizeReactionBy(opts.By)
	if !ok {
		return ReactEntryResult{}, errInvalidReactionBy
	}
	kind := ""
	if !opts.Remove {
		var okKind bool
		kind, okKind = normalizeReactionKind(opts.Kind)
		if !okKind {
			return ReactEntryResult{}, errInvalidReactionKind
		}
	} else if strings.TrimSpace(opts.Kind) != "" {
		var okKind bool
		kind, okKind = normalizeReactionKind(opts.Kind)
		if !okKind {
			return ReactEntryResult{}, errInvalidReactionKind
		}
	}
	note := cleanReactionNote(opts.Note)

	sp.mu.Lock()
	defer sp.mu.Unlock()

	id, err := sp.resolveReactionTargetIDLocked(opts.Target)
	if err != nil {
		return ReactEntryResult{}, err
	}

	memIdx := -1
	var target *Entry
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i] != nil && sp.st.Entries[i].ID == id {
			memIdx = i
			target = sp.st.Entries[i]
			break
		}
	}
	if target == nil && sp.entryCache != nil {
		if cached, ok := sp.entryCache[id]; ok && cached != nil {
			target = cached
		}
	}
	if target == nil && sp.db != nil {
		target = loadEntryByID(sp.db, id)
	}
	if target == nil {
		return ReactEntryResult{}, errEntryNotFound
	}
	if (target.Thread != "" && target.Thread != mainThread) || (target.Role != "user" && target.Role != "collie") {
		return ReactEntryResult{}, errNotReactable
	}

	cur := normalizeEntryReactions(target.Reactions)
	existIdx := -1
	for i := range cur {
		if cur[i].By == by {
			existIdx = i
			break
		}
	}

	next := cloneEntryReactions(cur)
	nextSilentAck := target.SilentAck
	changed := false
	now := sp.now()

	switch {
	case opts.Remove:
		if existIdx >= 0 && (kind == "" || next[existIdx].Kind == kind) {
			next = append(next[:existIdx], next[existIdx+1:]...)
			changed = true
		}
		if by == ReactionByCollie && nextSilentAck && (kind == "" || kind == ReactionAck) {
			nextSilentAck = false
			changed = true
		}

	case opts.Toggle:
		if existIdx >= 0 && next[existIdx].Kind == kind {
			next = append(next[:existIdx], next[existIdx+1:]...)
			changed = true
			if by == ReactionByCollie && kind == ReactionAck && nextSilentAck {
				nextSilentAck = false
			}
		} else if existIdx < 0 && by == ReactionByCollie && kind == ReactionAck && nextSilentAck && note == "" {
			nextSilentAck = false
			changed = true
		} else {
			rec := EntryReaction{Kind: kind, By: by, Note: note, At: now}
			if existIdx >= 0 {
				next[existIdx] = rec
			} else {
				next = append(next, rec)
			}
			changed = true
		}

	default: // idempotent set / switch
		if existIdx >= 0 && next[existIdx].Kind == kind && next[existIdx].Note == note {
			return ReactEntryResult{
				EntryID:   id,
				Reactions: cloneEntryReactions(cur),
				SilentAck: target.SilentAck,
				Changed:   false,
			}, nil
		}
		rec := EntryReaction{Kind: kind, By: by, Note: note, At: now}
		if existIdx >= 0 {
			next[existIdx] = rec
		} else {
			next = append(next, rec)
		}
		changed = true
	}

	next = normalizeEntryReactions(next)
	if !changed {
		return ReactEntryResult{
			EntryID:   id,
			Reactions: cloneEntryReactions(cur),
			SilentAck: target.SilentAck,
			Changed:   false,
		}, nil
	}

	// Copy-on-write so any concurrent JSON marshaling of a previous superView snapshot stays race-free.
	cp := *target
	cp.Reactions = next
	cp.SilentAck = nextSilentAck
	if sp.db != nil {
		if err := upsertEntryClapsPinned(sp.db, &cp, sp.pinnedSetLocked()); err != nil {
			return ReactEntryResult{}, err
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
	if target.SilentAck && !nextSilentAck && sp.routerSilentAck != nil && slices.Contains(sp.routerSilentAck.Entries, id) {
		sp.routerSilentAck = nil
	}
	sp.broadcastSSELocked()
	return ReactEntryResult{
		EntryID:   id,
		Reactions: cloneEntryReactions(next),
		SilentAck: nextSilentAck,
		Changed:   true,
	}, nil
}
