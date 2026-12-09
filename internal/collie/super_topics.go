package collie

import (
	"encoding/binary"
	"hash/maphash"
	"slices"
	"sort"
	"strings"
	"time"
)

func (sp *Super) entryOriginFromTriggerLocked(t *Trigger, depth int) string {
	if t == nil || depth > 4 {
		return ""
	}
	switch t.Source {
	case "chat":
		if eid := strings.TrimSpace(t.Ref); eid != "" {
			return eid
		}
		if eid := strings.TrimSpace(t.Entry); eid != "" {
			return eid
		}
		return ""
	case "worker":
		name := strings.TrimSpace(t.Ref)
		if name == "" {
			name = strings.TrimSpace(t.From)
		}
		if name != "" {
			if w := sp.st.Workers[name]; w != nil && strings.TrimSpace(w.OriginEntry) != "" {
				return strings.TrimSpace(w.OriginEntry)
			}
		}
		return ""
	default:
		return ""
	}
}

func (sp *Super) resolveSpawnOriginLocked(thread, name, by, resume, explicitOrigin string) string {
	explicitOrigin = strings.TrimSpace(explicitOrigin)
	var prevOrigin string
	if resume != "" {
		if old := sp.st.Workers[name]; old != nil && strings.TrimSpace(old.OriginEntry) != "" {
			prevOrigin = strings.TrimSpace(old.OriginEntry)
		} else {
			var best *Worker
			for _, cand := range sp.st.Workers {
				if cand == nil || cand.Session != resume || strings.TrimSpace(cand.OriginEntry) == "" {
					continue
				}
				if best == nil || cand.CreatedAt.After(best.CreatedAt) || (cand.CreatedAt.Equal(best.CreatedAt) && cand.Name < best.Name) {
					best = cand
				}
			}
			if best != nil {
				prevOrigin = strings.TrimSpace(best.OriginEntry)
			}
		}
	}
	switch {
	case explicitOrigin != "":
		return sp.resolveExplicitOriginLocked(explicitOrigin)
	case by == "" || isRouterCreatedBy(by):
		if captured, _ := sp.captureActiveOriginLocked(thread); captured != "" {
			return captured
		}
		// On resume without an explicit --origin, keep the worker's prior
		// origin whenever auto-capture returns empty (e.g. a multi-topic
		// router batch hitting the ambiguity guard or a non-chat turn) so
		// existing topic ownership is never silently wiped out.
		return prevOrigin
	default:
		return prevOrigin
	}
}

func (sp *Super) workerTopicLocked(name string) string {
	if sp == nil || sp.st == nil || name == "" {
		return ""
	}
	w := sp.st.Workers[name]
	if w == nil {
		return ""
	}
	if tp := cleanTopic(w.Topic); tp != "" {
		return tp
	}
	if orig := sp.findEntryLocked(w.OriginEntry); orig != nil {
		return cleanTopic(orig.Topic)
	}
	return ""
}

// effectiveEntryTopicDisplayLocked resolves e's display topic title (preserving
// original casing after cleanTopic) by checking e.Topic first, then its quoted
// or referenced worker's topic (and OriginEntry), then walking its Re.Entry and
// pre-resolved origin chain (cycle-safe, bounded depth). Returns "" when untagged.
func (sp *Super) effectiveEntryTopicDisplayLocked(e *Entry) string {
	if e == nil {
		return ""
	}
	if tp := cleanTopic(e.Topic); tp != "" {
		return tp
	}
	if sp == nil || sp.st == nil {
		return ""
	}
	seenEntries := map[string]bool{}
	if e.ID != "" {
		seenEntries[e.ID] = true
	}
	seenWorkers := map[string]bool{}

	var walkEntry func(cur *Entry, depth int) string
	walkWorker := func(name string, depth int) string {
		name = strings.TrimSpace(name)
		if name == "" || depth > 64 || seenWorkers[name] {
			return ""
		}
		seenWorkers[name] = true
		w := sp.st.Workers[name]
		if w == nil {
			return ""
		}
		if tp := cleanTopic(w.Topic); tp != "" {
			return tp
		}
		if origID := strings.TrimSpace(w.OriginEntry); origID != "" && !seenEntries[origID] {
			seenEntries[origID] = true
			if orig := sp.findEntryLocked(origID); orig != nil {
				return walkEntry(orig, depth+1)
			}
		}
		return ""
	}
	walkEntry = func(cur *Entry, depth int) string {
		if cur == nil || depth > 64 {
			return ""
		}
		if tp := cleanTopic(cur.Topic); tp != "" {
			return tp
		}
		if cur.Re != nil && cur.Re.Worker != "" {
			if tp := walkWorker(cur.Re.Worker, depth+1); tp != "" {
				return tp
			}
		}
		if cur.Role == "event" && isWorkerEntryRef(cur.Ref) {
			if tp := walkWorker(cur.Ref, depth+1); tp != "" {
				return tp
			}
		}
		if cur.Re != nil && cur.Re.Entry != "" && !seenEntries[cur.Re.Entry] {
			seenEntries[cur.Re.Entry] = true
			if parent := sp.findEntryLocked(cur.Re.Entry); parent != nil {
				if tp := walkEntry(parent, depth+1); tp != "" {
					return tp
				}
			}
		}
		for _, oid := range cur.feishuOriginChain {
			oid = strings.TrimSpace(oid)
			if oid == "" || seenEntries[oid] {
				continue
			}
			seenEntries[oid] = true
			if orig := sp.findEntryLocked(oid); orig != nil {
				if tp := walkEntry(orig, depth+1); tp != "" {
					return tp
				}
			}
		}
		return ""
	}
	return walkEntry(e, 0)
}

func (sp *Super) effectiveEntryTopicDisplay(e *Entry) string {
	if e == nil {
		return ""
	}
	if tp := cleanTopic(e.Topic); tp != "" {
		return tp
	}
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.effectiveEntryTopicDisplayLocked(e)
}

func isWorkerEntryRef(ref string) bool {
	return ref != "" && ref != routerName && ref != memGuardRef &&
		!strings.HasPrefix(ref, "h:") &&
		!strings.HasPrefix(ref, "peer:") &&
		!strings.HasPrefix(ref, "peer-req:")
}

func (sp *Super) readableWorkerLabelLocked(name string) string {
	if sp == nil || sp.st == nil {
		return ""
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	w := sp.st.Workers[name]
	if w == nil {
		return ""
	}
	lbl := cleanWorkerLabel(w.Label)
	if !isReadableWorkerLabel(lbl, w.Name) {
		return ""
	}
	return lbl
}

// effectiveEntryWorkerLabelLocked resolves a human-readable Worker.Label
// associated with e (without altering topic aggregation or persisted fields).
func (sp *Super) effectiveEntryWorkerLabelLocked(e *Entry) string {
	if e == nil {
		return ""
	}
	if lbl := cleanWorkerLabel(e.feishuWorkerLabel); isReadableWorkerLabel(lbl, "") {
		return lbl
	}
	if sp == nil || sp.st == nil {
		return ""
	}
	if e.Re != nil && e.Re.Worker != "" {
		if lbl := sp.readableWorkerLabelLocked(e.Re.Worker); lbl != "" {
			return lbl
		}
	}
	if e.Role == "event" && isWorkerEntryRef(e.Ref) {
		if lbl := sp.readableWorkerLabelLocked(e.Ref); lbl != "" {
			return lbl
		}
	}
	if e.Re != nil && e.Re.Entry != "" {
		if ref := sp.findEntryLocked(e.Re.Entry); ref != nil && ref.Role == "event" && isWorkerEntryRef(ref.Ref) {
			if lbl := sp.readableWorkerLabelLocked(ref.Ref); lbl != "" {
				return lbl
			}
		}
	}
	return ""
}

func (sp *Super) effectiveEntryWorkerLabel(e *Entry) string {
	if e == nil {
		return ""
	}
	if lbl := cleanWorkerLabel(e.feishuWorkerLabel); isReadableWorkerLabel(lbl, "") {
		return lbl
	}
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.effectiveEntryWorkerLabelLocked(e)
}

func (sp *Super) workerEventTopicLocked(source, from, ref string) string {
	switch {
	case source == "worker":
		name := strings.TrimSpace(ref)
		if name == "" {
			name = strings.TrimSpace(from)
		}
		return sp.workerTopicLocked(name)
	case source == "system" && from == "watchdog":
		return sp.workerTopicLocked(strings.TrimSpace(ref))
	default:
		return ""
	}
}

func (sp *Super) resolveSpawnTopicLocked(name, resume, originEntry, explicitTopic string) string {
	if tp := cleanTopic(explicitTopic); tp != "" {
		return tp
	}
	if resume != "" {
		if old := sp.st.Workers[name]; old != nil {
			if tp := cleanTopic(old.Topic); tp != "" {
				return tp
			}
		}
		var best *Worker
		for _, cand := range sp.st.Workers {
			if cand == nil || cand.Session != resume || cleanTopic(cand.Topic) == "" {
				continue
			}
			if best == nil || cand.CreatedAt.After(best.CreatedAt) || (cand.CreatedAt.Equal(best.CreatedAt) && cand.Name < best.Name) {
				best = cand
			}
		}
		if best != nil {
			return cleanTopic(best.Topic)
		}
	}
	if originEntry != "" {
		if orig := sp.findEntryLocked(originEntry); orig != nil {
			if tp := cleanTopic(orig.Topic); tp != "" {
				return tp
			}
		}
	}
	return ""
}

// bindEntryTopicLocked attaches topic to an existing user/collie entry only
// when it has no explicit topic yet. Uses copy-on-write on sp.st.Entries so
// concurrent JSON marshaling of a previous superView stays race-free.
func (sp *Super) bindEntryTopicLocked(eid, topic string) bool {
	eid = strings.TrimSpace(eid)
	topic = cleanTopic(topic)
	if eid == "" || topic == "" {
		return false
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || e.ID != eid {
			continue
		}
		if (e.Role != "user" && e.Role != "collie") || cleanTopic(e.Topic) != "" {
			return false
		}
		cp := *e
		cp.Topic = topic
		sp.st.Entries[i] = &cp
		if sp.entryCache != nil {
			if _, ok := sp.entryCache[eid]; ok {
				sp.entryCache[eid] = &cp
			}
		}
		sp.dirty = true
		if cp.Role == "user" && cp.Re == nil {
			sp.recedeAdjacentOptionForEntryLocked(cp.ID)
		}
		return true
	}
	if sp.db != nil {
		if e := loadEntryByID(sp.db, eid); e != nil {
			if (e.Role != "user" && e.Role != "collie") || cleanTopic(e.Topic) != "" {
				return false
			}
			e.Topic = topic
			_ = upsertEntryClapsPinned(sp.db, e, sp.pinnedSetLocked())
			if sp.entryCache != nil {
				if _, ok := sp.entryCache[eid]; ok {
					cp := *e
					sp.entryCache[eid] = &cp
				}
			}
			return true
		}
	}
	return false
}

func (sp *Super) resolveExplicitOriginLocked(raw string) string {
	id := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if id == "" {
		return ""
	}
	if e := sp.findEntryLocked(id); e != nil {
		switch e.Role {
		case "user", "collie":
			return e.ID
		case "event":
			if isWorkerEntryRef(e.Ref) {
				if w := sp.st.Workers[e.Ref]; w != nil && strings.TrimSpace(w.OriginEntry) != "" {
					return strings.TrimSpace(w.OriginEntry)
				}
			}
			return ""
		}
	}
	if t := sp.findTriggerLocked(id); t != nil {
		return sp.entryOriginFromTriggerLocked(t, 0)
	}
	if isValidEntryID(id) {
		return id
	}
	return ""
}

func (sp *Super) captureActiveOriginLocked(thread string) (string, bool) {
	wantThread := normalizeThreadID(thread)
	sameThread := func(t *Trigger) bool {
		return t != nil && normalizeThreadID(t.Thread) == wantThread
	}
	// 1. Deterministic pass-through from the Router's active/latest delivered turn:
	//    capture automatically ONLY when the turn's triggers on this thread map to
	//    a single unambiguous origin entry. If multiple distinct origins share the
	//    same turn batch, refuse to guess — leave topic ownership to explicit
	//    --origin / --re from the Router model (falling back safely to main chat).
	if len(sp.routerTurnTriggers) > 0 {
		foundOnThread := false
		var uniqueOrigin string
		ambiguous := false
		hasUnattributed := false
		for _, tid := range sp.routerTurnTriggers {
			t := sp.findTriggerLocked(tid)
			if !sameThread(t) {
				continue
			}
			foundOnThread = true
			eid := sp.entryOriginFromTriggerLocked(t, 0)
			if eid == "" {
				// A timer/system/unattributed trigger shares this Router batch
				// with human messages: never guess that replies/spawns belong
				// solely to the human message's origin.
				hasUnattributed = true
				continue
			}
			if uniqueOrigin == "" {
				uniqueOrigin = eid
			} else if uniqueOrigin != eid {
				ambiguous = true
				break
			}
		}
		if foundOnThread {
			if !ambiguous && !hasUnattributed && uniqueOrigin != "" {
				return uniqueOrigin, false
			}
			return "", true
		}
	}
	// 2. Cold fallback right after a Hub restart (before the next deliver call)
	//    or direct Spawn without a live Router loop: check the latest delivered
	//    trigger on this thread, or if none has been delivered yet, pass through
	//    ONLY when queued triggers on this thread point to one unambiguous origin.
	var latestDelivered *Trigger
	var uniqueQueued string
	queuedAmbiguous := false
	queuedHasUnattributed := false
	hasQueued := false
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if !sameThread(t) || t.Status == "ignored" {
			continue
		}
		if t.Status == "delivered" {
			latestDelivered = t
			break
		}
		if t.Status == "queued" {
			hasQueued = true
			if eid := sp.entryOriginFromTriggerLocked(t, 0); eid != "" {
				if uniqueQueued == "" {
					uniqueQueued = eid
				} else if uniqueQueued != eid {
					queuedAmbiguous = true
				}
			} else {
				queuedHasUnattributed = true
			}
		}
	}
	if latestDelivered != nil {
		if eid := sp.entryOriginFromTriggerLocked(latestDelivered, 0); eid != "" {
			return eid, false
		}
		return "", true
	}
	if hasQueued {
		if !queuedAmbiguous && !queuedHasUnattributed && uniqueQueued != "" {
			return uniqueQueued, false
		}
		return "", true
	}
	return "", false
}

// originEntryChainLocked returns candidate chat entry IDs to inspect when
// routing a reply back to its originating external topic (ordered most-specific
// first, deduplicated). It walks worker reports through worker.OriginEntry and
// Collie reply chains without ever walking past a human ("user") entry.
func (sp *Super) originEntryChainLocked(re *Quote, reID string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}

	var walkQuote func(q *Quote, depth int)
	var walkEntry func(eid string, depth int)

	walkWorker := func(name string, depth int) {
		name = strings.TrimSpace(name)
		if name == "" || depth > 6 {
			return
		}
		if w := sp.st.Workers[name]; w != nil && strings.TrimSpace(w.OriginEntry) != "" {
			orig := strings.TrimSpace(w.OriginEntry)
			add(orig)
			walkEntry(orig, depth+1)
		}
	}

	walkEntry = func(eid string, depth int) {
		eid = strings.TrimSpace(eid)
		if eid == "" || depth > 6 {
			return
		}
		e := sp.findEntryLocked(eid)
		if e == nil {
			return
		}
		switch e.Role {
		case "user":
			// Stop at leaf human messages so a Web UI message quoting a Feishu
			// message cannot inherit that Feishu group/topic route.
			return
		case "event":
			if isWorkerEntryRef(e.Ref) {
				walkWorker(e.Ref, depth+1)
			}
		case "collie":
			if e.Re != nil {
				walkQuote(e.Re, depth+1)
			}
		}
	}

	walkQuote = func(q *Quote, depth int) {
		if q == nil || depth > 6 {
			return
		}
		if q.Entry != "" {
			add(q.Entry)
		}
		if q.Worker != "" {
			walkWorker(q.Worker, depth+1)
		}
		if q.Entry != "" {
			walkEntry(q.Entry, depth+1)
		}
	}

	if re != nil {
		walkQuote(re, 0)
	}
	if tid := strings.TrimPrefix(strings.TrimSpace(reID), "#"); tid != "" {
		if t := sp.findTriggerLocked(tid); t != nil {
			switch t.Source {
			case "chat":
				if t.Ref != "" {
					add(t.Ref)
					walkEntry(t.Ref, 1)
				}
			case "worker":
				name := strings.TrimSpace(t.Ref)
				if name == "" {
					name = strings.TrimSpace(t.From)
				}
				walkWorker(name, 1)
			}
		}
	}
	return out
}

func (sp *Super) originEntryChain(e *Entry) []string {
	if sp == nil || e == nil || e.Re == nil {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.originEntryChainLocked(e.Re, "")
}

func (sp *Super) isLinkedToEntryLocked(entryID, targetID string) bool {
	if entryID == "" || targetID == "" {
		return false
	}
	if entryID == targetID {
		return true
	}
	cur := entryID
	for steps := 0; steps < 8 && cur != ""; steps++ {
		ent := sp.findEntryLocked(cur)
		if ent == nil {
			return false
		}
		next := ""
		if ent.Re != nil && ent.Re.Entry != "" {
			next = ent.Re.Entry
		} else if ent.Role == "event" && isWorkerEntryRef(ent.Ref) && sp.st != nil {
			if w := sp.st.Workers[ent.Ref]; w != nil {
				next = strings.TrimSpace(w.OriginEntry)
			}
		}
		if next == "" {
			return false
		}
		if next == targetID {
			return true
		}
		cur = next
	}
	return false
}

func isExternalEntry(e *Entry) bool {
	if e == nil {
		return false
	}
	return cleanSourceURL(e.SourceURL) != "" || strings.TrimSpace(e.Channel) != "" || cleanSourceLabel(e.SourceLabel) != ""
}

// topicConflictsWithExternalEntryLocked reports whether an explicit reply
// --topic conflicts with attaching or backbinding an external human message
// target when --re was omitted:
//   - Always conflicts when target (or a quoted ancestor of target) already
//     carries a different topic.
//   - Allows a brand-new topic title that does not exist on other entries or
//     workers, or a topic already linked to target.
//   - When tp already exists elsewhere (e.g. an ongoing Web UI / worker /
//     other-group topic), conflicts unless an existing entry/origin in topic tp
//     shares target's external source (same Feishu chat/thread or external
//     source label/URL).
func (sp *Super) topicConflictsWithExternalEntryLocked(tp string, target *Entry) bool {
	tpKey := normalizeTopicKey(tp)
	if tpKey == "" || target == nil {
		return false
	}
	if targetKey := normalizeTopicKey(target.Topic); targetKey != "" {
		return targetKey != tpKey
	}
	if target.Re != nil && target.Re.Entry != "" {
		cur := target.Re.Entry
		for steps := 0; steps < 8 && cur != ""; steps++ {
			anc := sp.findEntryLocked(cur)
			if anc == nil {
				break
			}
			if ancKey := normalizeTopicKey(anc.Topic); ancKey != "" {
				return ancKey != tpKey
			}
			if anc.Re == nil {
				break
			}
			cur = anc.Re.Entry
		}
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || e.ID == target.ID {
			continue
		}
		if normalizeTopicKey(e.Topic) == tpKey && sp.isLinkedToEntryLocked(e.ID, target.ID) {
			return false
		}
	}

	targetLabel := cleanSourceLabel(target.SourceLabel)
	targetURL := cleanSourceURL(target.SourceURL)
	targetChannel := strings.TrimSpace(target.Channel)
	var targetFeishuRoute feishuRoute
	hasTargetFeishuRoute := false
	if targetChannel == feishuKind && sp.feishu != nil {
		targetFeishuRoute, hasTargetFeishuRoute = sp.feishu.lookupFirstOrigin([]string{target.ID}, "")
	}

	sharesExternalSource := func(e *Entry) bool {
		if e == nil {
			return false
		}
		eLabel := cleanSourceLabel(e.SourceLabel)
		eURL := cleanSourceURL(e.SourceURL)
		if eLabel == "" && e.Re != nil {
			eLabel = cleanSourceLabel(e.Re.SourceLabel)
		}
		if eURL == "" && e.Re != nil {
			eURL = cleanSourceURL(e.Re.SourceURL)
		}
		eChannel := strings.TrimSpace(e.Channel)
		if eChannel == "" && e.Re != nil && e.Re.Entry != "" {
			if ref := sp.findEntryLocked(e.Re.Entry); ref != nil {
				eChannel = strings.TrimSpace(ref.Channel)
			}
		}
		if targetChannel != "" && eChannel != "" && targetChannel != eChannel {
			return false
		}
		if hasTargetFeishuRoute && sp.feishu != nil {
			var cands []string
			if e.ID != "" {
				cands = append(cands, e.ID)
			}
			if e.Re != nil && e.Re.Entry != "" {
				cands = append(cands, e.Re.Entry)
			}
			if er, ok := sp.feishu.lookupFirstOrigin(cands, ""); ok {
				if er.chatID != targetFeishuRoute.chatID {
					return false
				}
				if targetFeishuRoute.threadID != "" && er.threadID != "" && er.threadID != targetFeishuRoute.threadID {
					return false
				}
				return true
			}
		}
		if targetLabel != "" && eLabel != "" {
			if targetChannel != "" && eChannel == "" && eURL == "" {
				return false
			}
			return strings.EqualFold(targetLabel, eLabel)
		}
		if targetURL != "" && eURL != "" {
			return targetURL == eURL
		}
		return false
	}

	existsElsewhere := false
	matchedSource := false
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || e.ID == target.ID || sp.isLinkedToEntryLocked(e.ID, target.ID) {
			continue
		}
		if normalizeTopicKey(e.Topic) != tpKey {
			continue
		}
		existsElsewhere = true
		if sharesExternalSource(e) {
			matchedSource = true
			break
		}
	}
	if !matchedSource {
		for _, w := range sp.st.Workers {
			if w == nil {
				continue
			}
			if w.OriginEntry != "" && sp.isLinkedToEntryLocked(w.OriginEntry, target.ID) {
				continue
			}
			if normalizeTopicKey(w.Topic) != tpKey {
				continue
			}
			existsElsewhere = true
			if w.OriginEntry != "" {
				if orig := sp.findEntryLocked(w.OriginEntry); orig != nil && sharesExternalSource(orig) {
					matchedSource = true
					break
				}
			}
		}
	}
	if !existsElsewhere && sp.db != nil && len(sp.st.Entries) >= 600 {
		for _, activeTp := range sp.recentActiveTopicsLocked(time.Now()) {
			if normalizeTopicKey(activeTp) == tpKey {
				existsElsewhere = true
				break
			}
		}
	}
	return existsElsewhere && !matchedSource
}

// captureDeliveredReplyOriginLocked resolves the unambiguous origin entry of
// the Router's active/latest delivered turn on thread for unquoted --topic
// backbinding. Unlike captureActiveOriginLocked (which keeps a cold-start
// queued fallback for direct Spawn), replies NEVER backbind to queued /
// undelivered triggers, NEVER guess across mixed batches, and refuse to
// cross-tag an external entry with an unrelated existing topic.
func (sp *Super) captureDeliveredReplyOriginLocked(thread, replyTopic string) string {
	if len(sp.routerTurnTriggers) == 0 {
		return ""
	}
	wantThread := normalizeThreadID(thread)
	tp := cleanTopic(replyTopic)
	var uniqueOrigin string
	for _, tid := range sp.routerTurnTriggers {
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Status == "ignored" {
			continue
		}
		if t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			continue
		}
		if normalizeThreadID(t.Thread) != wantThread {
			return ""
		}
		if tp != "" && (t.Source == "worker" || (t.Source == "system" && t.From == "watchdog")) {
			wTopic := cleanTopic(t.Topic)
			if wTopic == "" {
				wTopic = sp.workerEventTopicLocked(t.Source, t.From, t.Ref)
			}
			if topicsConflict(wTopic, tp) {
				return ""
			}
		}
		eid := sp.entryOriginFromTriggerLocked(t, 0)
		if eid == "" {
			return ""
		}
		if uniqueOrigin == "" {
			uniqueOrigin = eid
		} else if uniqueOrigin != eid {
			return ""
		}
	}
	if uniqueOrigin == "" {
		return ""
	}
	ref := sp.findEntryLocked(uniqueOrigin)
	if ref == nil || (ref.Role != "user" && ref.Role != "collie") {
		return ""
	}
	if tp != "" {
		if topicsConflict(ref.Topic, tp) {
			return ""
		}
		if ref.Re != nil && ref.Re.Entry != "" {
			cur := ref.Re.Entry
			for steps := 0; steps < 8 && cur != ""; steps++ {
				anc := sp.findEntryLocked(cur)
				if anc == nil {
					break
				}
				if cleanTopic(anc.Topic) != "" {
					if topicsConflict(anc.Topic, tp) {
						return ""
					}
					break
				}
				if anc.Re == nil {
					break
				}
				cur = anc.Re.Entry
			}
		}
		if isExternalEntry(ref) && sp.topicConflictsWithExternalEntryLocked(tp, ref) {
			return ""
		}
	}
	return ref.ID
}

// captureActiveTurnTopicLocked resolves the single unambiguous topic of the
// Router's active delivered turn on thread. It returns "" whenever there is no
// active turn, any trigger belongs to a different thread or has no topic, or
// the batch spans multiple distinct topics (matched via cleanTopic +
// normalizeTopicKey).
func (sp *Super) captureActiveTurnTopicLocked(thread string) string {
	if sp == nil || sp.st == nil || len(sp.routerTurnTriggers) == 0 {
		return ""
	}
	wantThread := normalizeThreadID(thread)
	var uniqueKey, uniqueDisplay string
	for _, tid := range sp.routerTurnTriggers {
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Status == "ignored" {
			continue
		}
		if t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			continue
		}
		if normalizeThreadID(t.Thread) != wantThread {
			return ""
		}
		tp := cleanTopic(t.Topic)
		if tp == "" && (t.Source == "worker" || (t.Source == "system" && t.From == "watchdog")) {
			tp = sp.workerEventTopicLocked(t.Source, t.From, t.Ref)
		}
		if tp == "" {
			if eid := sp.entryOriginFromTriggerLocked(t, 0); eid != "" {
				if e := sp.findEntryLocked(eid); e != nil {
					tp = sp.effectiveEntryTopicDisplayLocked(e)
				}
			}
		}
		if tp == "" {
			return ""
		}
		tk := normalizeTopicKey(tp)
		if tk == "" {
			return ""
		}
		if uniqueKey == "" {
			uniqueKey = tk
			uniqueDisplay = tp
		} else if tk != uniqueKey {
			return ""
		}
	}
	return uniqueDisplay
}

// WaitingTimerView summarizes the earliest active one-shot waiting timer for a
// main-chat topic so both in-window and off-window topics render a quiet
// waiting indicator.
type WaitingTimerView struct {
	Topic   string    `json:"topic"`
	NextRun time.Time `json:"next_run"`
}

func (sp *Super) activeWaitingTimersByTopicLocked() map[string]WaitingTimerView {
	if sp == nil || sp.st == nil || len(sp.st.Timers) == 0 {
		return nil
	}
	var byTopic map[string]WaitingTimerView
	for _, t := range sp.st.Timers {
		if !isActiveOneShotTimer(t) || normalizeThreadID(t.Thread) != mainThread {
			continue
		}
		tp := cleanTopic(t.Topic)
		tk := normalizeTopicKey(tp)
		if tp == "" || tk == "" {
			continue
		}
		if byTopic == nil {
			byTopic = make(map[string]WaitingTimerView)
		}
		prev, ok := byTopic[tk]
		if !ok || t.NextRun.Before(prev.NextRun) || (t.NextRun.Equal(prev.NextRun) && tp < prev.Topic) {
			byTopic[tk] = WaitingTimerView{Topic: tp, NextRun: t.NextRun}
		}
	}
	return byTopic
}

func (sp *Super) activeWaitingTimersViewLocked() []WaitingTimerView {
	byTopic := sp.activeWaitingTimersByTopicLocked()
	if len(byTopic) == 0 {
		return nil
	}
	keys := make([]string, 0, len(byTopic))
	for tk := range byTopic {
		keys = append(keys, tk)
	}
	sort.Strings(keys)
	out := make([]WaitingTimerView, 0, len(keys))
	for _, tk := range keys {
		out = append(out, byTopic[tk])
	}
	return out
}

// SuperTopicView carries lightweight metadata for chat:main topics that extend
// before the truncated first-screen window (superView.Entries), so the web UI's
// Notebook "Topics" tab and pending/unread dots stay complete even when the
// first-screen entry window is tightened to 60 entries or older DOM is trimmed.
type SuperTopicView struct {
	RootID              string     `json:"root_id"`
	LatestID            string     `json:"latest_id"`
	LatestAt            time.Time  `json:"latest_at,omitempty"`
	LatestRole          string     `json:"latest_role,omitempty"`
	Topic               string     `json:"topic,omitempty"`
	Title               string     `json:"title,omitempty"`
	Preview             string     `json:"preview,omitempty"`
	TotalCount          int        `json:"total_count"`
	ReplyCount          int        `json:"reply_count,omitempty"`
	PendingIDs          []string   `json:"pending_ids,omitempty"`
	PendingKind         string     `json:"pending_kind,omitempty"` // "opt" | "check" | "later"
	Workers             []string   `json:"workers,omitempty"`
	HasInPlace          bool       `json:"has_in_place,omitempty"`
	RouterBusy          bool       `json:"router_busy,omitempty"`
	HasWaitingTimer     bool       `json:"has_waiting_timer,omitempty"`
	WaitingTimerNextRun *time.Time `json:"waiting_timer_next_run,omitempty"`
}

func peerThreadKeyGo(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "peer:") {
		return ""
	}
	rest := s[5:]
	sep := strings.IndexByte(rest, ':')
	if sep > 0 && sep < len(rest)-1 {
		return s
	}
	return ""
}

func isIgnoredThreadWorkerName(name string) bool {
	if name == "" || name == routerName || strings.HasPrefix(name, "h:") || strings.HasPrefix(name, "peer:") || strings.HasPrefix(name, "peer-req:") {
		return true
	}
	switch strings.ToLower(name) {
	case "you", "user", "system", "watchdog", "collie", "assistant", "router", "feishu", "lark", "github", "gitlab", "webhook", "timer", "cron", memGuardRef:
		return true
	}
	return false
}

func topicEntrySummaryText(e *Entry, maxRunes int) string {
	if e == nil {
		return ""
	}
	txt := e.Text
	if e.Role == "user" {
		txt = humanText(txt)
	}
	return clip(pendingSummary(txt, nil), maxRunes)
}

var superTopicsHashSeed = maphash.MakeSeed()

// superTopicsCacheKey captures a verifiable fingerprint of every non-clock input
// read by superTopicsLocked so the cached snapshot never needs scattered
// invalidation hooks across mutation sites.
type superTopicsCacheKey struct {
	cutStart           int
	entriesLen         int
	firstEntryID       string
	lastEntryID        string
	entriesDigest      uint64
	workersLen         int
	workersSum         uint64
	workersXor         uint64
	pendingLen         int
	pendingDigest      uint64
	processingCount    int
	processingSum      uint64
	processingXor      uint64
	waitingTimersCount int
	waitingTimersSum   uint64
	waitingTimersXor   uint64
	pinnedTopicsLen    int
	pinnedTopicsDigest uint64
}

// superTopicsCache stores the latest immutable []SuperTopicView computed under
// Super.mu along with the exact 24h active-window bounds [validAfter, validUntil]
// within which advancing or rewinding now cannot change any topic's inclusion.
type superTopicsCache struct {
	valid         bool
	key           superTopicsCacheKey
	hasValidAfter bool
	validAfter    time.Time // exclusive lower bound: !now.After(validAfter) invalidates
	hasValidUntil bool
	validUntil    time.Time // inclusive upper bound: now.After(validUntil) invalidates
	views         []SuperTopicView
	builds        uint64
}

func (c *superTopicsCache) matches(key superTopicsCacheKey, now time.Time) bool {
	if !c.valid || c.key != key {
		return false
	}
	if c.hasValidUntil && now.After(c.validUntil) {
		return false
	}
	if c.hasValidAfter && !now.After(c.validAfter) {
		return false
	}
	return true
}

func mixHash64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func (sp *Super) superTopicsCacheKeyLocked(cutStart int, pending []PendingItem, processingEntries map[string]bool) superTopicsCacheKey {
	es := sp.st.Entries
	key := superTopicsCacheKey{
		cutStart:   cutStart,
		entriesLen: len(es),
	}
	if len(es) > 0 {
		if first := es[0]; first != nil {
			key.firstEntryID = first.ID
		}
		if last := es[len(es)-1]; last != nil {
			key.lastEntryID = last.ID
		}
	}

	var h maphash.Hash
	h.SetSeed(superTopicsHashSeed)

	// 1. Entries fingerprint in slice order covering every field read by superTopicsLocked.
	//    Common Role ("user"|"collie"|"event") and Thread (""|"chat:main") values are packed
	//    into the header byte so every entry takes minimal Write calls while remaining injective.
	var ehdr [33]byte
	var rhdr [16]byte
	for _, e := range es {
		if e == nil {
			_ = h.WriteByte(0)
			continue
		}
		flags := byte(0x80)
		if e.InPlace {
			flags |= 1
		}
		var sec uint64
		var nsec uint32
		var tzOff uint32
		if !e.At.IsZero() {
			flags |= 2
			sec = uint64(e.At.Unix())
			nsec = uint32(e.At.Nanosecond())
			if e.At.Location() != time.UTC {
				_, off := e.At.Zone()
				tzOff = uint32(int32(off))
			}
		}
		if e.Re != nil {
			flags |= 4
		}
		roleCode := byte(0)
		switch e.Role {
		case "user":
			roleCode = 1
		case "collie":
			roleCode = 2
		case "event":
			roleCode = 3
		}
		flags |= roleCode << 3
		threadCode := byte(0)
		switch e.Thread {
		case "":
			threadCode = 1
		case mainThread:
			threadCode = 2
		}
		flags |= threadCode << 5

		ehdr[0] = flags
		binary.LittleEndian.PutUint64(ehdr[1:9], sec)
		binary.LittleEndian.PutUint32(ehdr[9:13], nsec)
		binary.LittleEndian.PutUint32(ehdr[13:17], tzOff)
		binary.LittleEndian.PutUint32(ehdr[17:21], uint32(len(e.ID)))
		binary.LittleEndian.PutUint32(ehdr[21:25], uint32(len(e.Topic)))
		binary.LittleEndian.PutUint32(ehdr[25:29], uint32(len(e.Ref)))
		binary.LittleEndian.PutUint32(ehdr[29:33], uint32(len(e.Text)))
		_, _ = h.Write(ehdr[:])
		if e.ID != "" {
			_, _ = h.WriteString(e.ID)
		}
		if roleCode == 0 {
			var lb [4]byte
			binary.LittleEndian.PutUint32(lb[:], uint32(len(e.Role)))
			_, _ = h.Write(lb[:])
			if e.Role != "" {
				_, _ = h.WriteString(e.Role)
			}
		}
		if threadCode == 0 {
			var lb [4]byte
			binary.LittleEndian.PutUint32(lb[:], uint32(len(e.Thread)))
			_, _ = h.Write(lb[:])
			_, _ = h.WriteString(e.Thread)
		}
		if e.Topic != "" {
			_, _ = h.WriteString(e.Topic)
		}
		if e.Ref != "" {
			_, _ = h.WriteString(e.Ref)
		}
		if e.Text != "" {
			_, _ = h.WriteString(e.Text)
		}
		if e.Re != nil {
			binary.LittleEndian.PutUint32(rhdr[0:4], uint32(len(e.Re.Entry)))
			binary.LittleEndian.PutUint32(rhdr[4:8], uint32(len(e.Re.Worker)))
			binary.LittleEndian.PutUint32(rhdr[8:12], uint32(len(e.Re.Who)))
			binary.LittleEndian.PutUint32(rhdr[12:16], uint32(len(e.Re.Text)))
			_, _ = h.Write(rhdr[:])
			if e.Re.Entry != "" {
				_, _ = h.WriteString(e.Re.Entry)
			}
			if e.Re.Worker != "" {
				_, _ = h.WriteString(e.Re.Worker)
			}
			if e.Re.Who != "" {
				_, _ = h.WriteString(e.Re.Who)
			}
			if e.Re.Text != "" {
				_, _ = h.WriteString(e.Re.Text)
			}
		}
	}
	key.entriesDigest = h.Sum64()

	// 2. Workers fingerprint (order-independent commutative digest over map entries).
	var whdr [29]byte
	for name, w := range sp.st.Workers {
		if w == nil {
			continue
		}
		key.workersLen++
		h.Reset()
		var flags byte
		if w.Ended {
			flags |= 1
		}
		var sec uint64
		var nsec uint32
		if !w.CreatedAt.IsZero() {
			flags |= 2
			sec = uint64(w.CreatedAt.Unix())
			nsec = uint32(w.CreatedAt.Nanosecond())
		}
		whdr[0] = flags
		binary.LittleEndian.PutUint64(whdr[1:9], sec)
		binary.LittleEndian.PutUint32(whdr[9:13], nsec)
		binary.LittleEndian.PutUint32(whdr[13:17], uint32(len(name)))
		binary.LittleEndian.PutUint32(whdr[17:21], uint32(len(w.Status)))
		binary.LittleEndian.PutUint32(whdr[21:25], uint32(len(w.Topic)))
		binary.LittleEndian.PutUint32(whdr[25:29], uint32(len(w.OriginEntry)))
		_, _ = h.Write(whdr[:])
		if name != "" {
			_, _ = h.WriteString(name)
		}
		if w.Status != "" {
			_, _ = h.WriteString(w.Status)
		}
		if w.Topic != "" {
			_, _ = h.WriteString(w.Topic)
		}
		if w.OriginEntry != "" {
			_, _ = h.WriteString(w.OriginEntry)
		}
		wh := h.Sum64()
		key.workersSum += wh
		key.workersXor ^= mixHash64(wh)
	}

	// 3. Pending items fingerprint covering every PendingItem field inspected below.
	if len(pending) > 0 {
		h.Reset()
		var phdr [9]byte
		for _, p := range pending {
			if p.ID == "" {
				continue
			}
			key.pendingLen++
			var flags byte
			if len(p.Options) > 0 {
				flags |= 1
			}
			if p.Check {
				flags |= 2
			}
			phdr[0] = flags
			binary.LittleEndian.PutUint32(phdr[1:5], uint32(len(p.ID)))
			binary.LittleEndian.PutUint32(phdr[5:9], uint32(len(p.Kind)))
			_, _ = h.Write(phdr[:])
			_, _ = h.WriteString(p.ID)
			if p.Kind != "" {
				_, _ = h.WriteString(p.Kind)
			}
		}
		if key.pendingLen > 0 {
			key.pendingDigest = h.Sum64()
		}
	}

	// 4. Processing entries fingerprint (order-independent over active IDs).
	for eid, active := range processingEntries {
		if !active || eid == "" {
			continue
		}
		key.processingCount++
		ph := maphash.String(superTopicsHashSeed, eid)
		key.processingSum += ph
		key.processingXor ^= mixHash64(ph)
	}

	// 5. Active one-shot waiting timers fingerprint (order-independent over main-chat topic timers).
	var thdr [20]byte
	for _, t := range sp.st.Timers {
		if !isActiveOneShotTimer(t) || normalizeThreadID(t.Thread) != mainThread {
			continue
		}
		tp := cleanTopic(t.Topic)
		tk := normalizeTopicKey(tp)
		if tp == "" || tk == "" {
			continue
		}
		key.waitingTimersCount++
		h.Reset()
		var tzOff uint32
		if t.NextRun.Location() != time.UTC {
			_, off := t.NextRun.Zone()
			tzOff = uint32(int32(off))
		}
		binary.LittleEndian.PutUint64(thdr[0:8], uint64(t.NextRun.Unix()))
		binary.LittleEndian.PutUint32(thdr[8:12], uint32(t.NextRun.Nanosecond()))
		binary.LittleEndian.PutUint32(thdr[12:16], tzOff)
		binary.LittleEndian.PutUint32(thdr[16:20], uint32(len(tk)))
		_, _ = h.Write(thdr[:])
		_, _ = h.WriteString(tk)
		th := h.Sum64()
		key.waitingTimersSum += th
		key.waitingTimersXor ^= mixHash64(th)
	}

	// 6. Pinned topics fingerprint covering trimmed pinned_topics entries.
	if len(sp.st.PinnedTopics) > 0 {
		h.Reset()
		var pthdr [4]byte
		for _, raw := range sp.st.PinnedTopics {
			pt := strings.TrimSpace(raw)
			if pt == "" {
				continue
			}
			key.pinnedTopicsLen++
			binary.LittleEndian.PutUint32(pthdr[:], uint32(len(pt)))
			_, _ = h.Write(pthdr[:])
			_, _ = h.WriteString(pt)
		}
		if key.pinnedTopicsLen > 0 {
			key.pinnedTopicsDigest = h.Sum64()
		}
	}

	return key
}

// superTopicsLocked summarizes recent chat:main topics from sp.st.Entries that
// have at least one message before cutStart (wholly off-window or split across
// the window boundary). Caller holds sp.mu. Output is deterministically sorted
// so SSE JSON diffing never produces spurious updates.
func (sp *Super) superTopicsLocked(now time.Time, cutStart int, pending []PendingItem, processingEntries map[string]bool) []SuperTopicView {
	return sp.superTopicsWithIndexLocked(now, cutStart, pending, processingEntries, superEntryIndex{})
}

func (sp *Super) superTopicsWithIndexLocked(now time.Time, cutStart int, pending []PendingItem, processingEntries map[string]bool, idx superEntryIndex) []SuperTopicView {
	if sp == nil || sp.st == nil || cutStart <= 0 || cutStart >= len(sp.st.Entries) {
		return nil
	}
	cacheKey := sp.superTopicsCacheKeyLocked(cutStart, pending, processingEntries)
	if sp.topicsCache.matches(cacheKey, now) {
		return sp.topicsCache.views
	}

	es := sp.st.Entries
	byID := idx.byID
	idxByID := idx.idxByID
	needIndex := byID == nil || idxByID == nil
	if needIndex {
		byID = make(map[string]*Entry, len(es))
		idxByID = make(map[string]int, len(es))
	}
	knownWorkers := map[string]bool{}
	addKnownWorker := func(raw string) {
		name := strings.TrimSpace(raw)
		if !isIgnoredThreadWorkerName(name) {
			knownWorkers[name] = true
		}
	}

	// Deterministic worker ordering for tie-breaking when two workers share OriginEntry.
	workerNames := make([]string, 0, len(sp.st.Workers))
	for name := range sp.st.Workers {
		workerNames = append(workerNames, name)
	}
	sort.Strings(workerNames)

	activeWorkers := map[string]bool{}
	waitingTimersByTopic := sp.activeWaitingTimersByTopicLocked()
	workerTopicByName := map[string]string{}
	workerOriginByName := map[string]string{}
	type originTopicMeta struct {
		topic     string
		ended     bool
		createdAt time.Time
		name      string
	}
	workerTopicByOrigin := map[string]originTopicMeta{}
	workersByTopic := map[string][]string{}
	workersByOrigin := map[string][]string{}
	for _, name := range workerNames {
		w := sp.st.Workers[name]
		if w == nil {
			continue
		}
		addKnownWorker(name)
		if !w.Ended {
			activeWorkers[name] = true
		}
		wt := cleanTopic(w.Topic)
		if wt != "" {
			workerTopicByName[name] = wt
			tk := normalizeTopicKey(wt)
			workersByTopic[tk] = append(workersByTopic[tk], name)
		}
		wo := strings.TrimSpace(w.OriginEntry)
		if wo != "" {
			workerOriginByName[name] = wo
			workersByOrigin[wo] = append(workersByOrigin[wo], name)
			if wt != "" {
				prev, ok := workerTopicByOrigin[wo]
				better := !ok || (prev.ended && !w.Ended) ||
					(prev.ended == w.Ended && (w.CreatedAt.After(prev.createdAt) || (w.CreatedAt.Equal(prev.createdAt) && name < prev.name)))
				if better {
					workerTopicByOrigin[wo] = originTopicMeta{topic: wt, ended: w.Ended, createdAt: w.CreatedAt, name: name}
				}
			}
		}
	}

	eventsByReEntry := map[string][]*Entry{}
	for i, e := range es {
		if e == nil || e.ID == "" {
			continue
		}
		if needIndex {
			byID[e.ID] = e
			idxByID[e.ID] = i
		}
		if e.Role == "event" {
			addKnownWorker(e.Ref)
			if e.Re != nil && e.Re.Entry != "" {
				eventsByReEntry[e.Re.Entry] = append(eventsByReEntry[e.Re.Entry], e)
			}
		} else if e.Role == "collie" && e.Re != nil {
			addKnownWorker(e.Re.Worker)
		}
	}

	pendingByID := make(map[string]PendingItem, len(pending))
	for _, p := range pending {
		if p.ID != "" {
			pendingByID[p.ID] = p
		}
	}

	replyQuoteWorker := func(m *Entry) string {
		if m == nil || m.Role != "collie" || m.Re == nil {
			return ""
		}
		q := m.Re
		pick := func(raw string, requireKnown bool) string {
			name := strings.TrimSpace(raw)
			if isIgnoredThreadWorkerName(name) {
				return ""
			}
			if requireKnown && !knownWorkers[name] {
				return ""
			}
			return name
		}
		if w := pick(q.Worker, false); w != "" {
			return w
		}
		if q.Entry != "" {
			if target := byID[q.Entry]; target != nil && target.Role == "event" {
				if w := pick(target.Ref, false); w != "" {
					return w
				}
			}
		}
		if q.Entry == "" || byID[q.Entry] == nil {
			if w := pick(q.Who, true); w != "" {
				return w
			}
		}
		return ""
	}

	parentOf := func(m *Entry) string {
		if m == nil || m.Re == nil || m.Re.Entry == "" {
			return ""
		}
		pid := m.Re.Entry
		if target := byID[pid]; target != nil {
			if target.Role == "user" || target.Role == "collie" {
				return pid
			}
			return ""
		}
		if m.Re.Worker != "" {
			return ""
		}
		if knownWorkers[strings.TrimSpace(m.Re.Who)] {
			return ""
		}
		return pid
	}

	peerThreadOf := func(m *Entry) string {
		if m == nil {
			return ""
		}
		if direct := peerThreadKeyGo(m.Ref); direct != "" {
			return direct
		}
		if m.Re != nil && m.Re.Entry != "" {
			if target := byID[m.Re.Entry]; target != nil {
				return peerThreadKeyGo(target.Ref)
			}
		}
		return ""
	}

	missingRootText := map[string]string{}
	mergedRoot := map[string]string{}
	workerReportOf := map[string]string{}
	originRootByWorker := map[string]string{}
	originRootByPeer := map[string]string{}
	resolvedCache := map[string]string{}

	resolveRoot := func(id string) string {
		if r, ok := resolvedCache[id]; ok {
			return r
		}
		curID := id
		seen := map[string]bool{}
		for curID != "" && !seen[curID] {
			seen[curID] = true
			if mr, ok := mergedRoot[curID]; ok {
				curID = mr
				continue
			}
			cur := byID[curID]
			if cur == nil {
				break
			}
			pid := parentOf(cur)
			if pid == "" {
				break
			}
			if byID[pid] == nil {
				if _, ok := missingRootText[pid]; !ok && cur.Re != nil {
					missingRootText[pid] = cur.Re.Text
				}
			}
			curID = pid
		}
		resolvedCache[id] = curID
		return curID
	}

	recordOrigin := func(rawName, rootID string) {
		name := strings.TrimSpace(rawName)
		if name == "" || rootID == "" || !knownWorkers[name] {
			return
		}
		if _, exists := originRootByWorker[name]; !exists {
			originRootByWorker[name] = rootID
		}
	}

	type baseGroup struct {
		rootID string
		list   []*Entry
	}
	baseOrder := []string{}
	baseGroups := map[string]*baseGroup{}

	for _, m := range es {
		if m == nil || m.ID == "" || (m.Role != "user" && m.Role != "collie") {
			continue
		}
		if m.Thread != "" && m.Thread != mainThread {
			continue
		}
		directPid := parentOf(m)
		repW := ""
		if directPid == "" {
			repW = replyQuoteWorker(m)
		}
		if repW != "" {
			workerReportOf[m.ID] = repW
		}
		peerTh := peerThreadOf(m)
		var r string
		if repW != "" {
			existingOrigin := originRootByWorker[repW]
			if existingOrigin == "" {
				if origID := workerOriginByName[repW]; origID != "" {
					if origEntry := byID[origID]; origEntry != nil && (origEntry.Role == "user" || origEntry.Role == "collie") {
						existingOrigin = resolveRoot(origEntry.ID)
						originRootByWorker[repW] = existingOrigin
					}
				}
			}
			if existingOrigin != "" {
				r = existingOrigin
				mergedRoot[m.ID] = r
				resolvedCache[m.ID] = r
			} else {
				r = resolveRoot(m.ID)
				originRootByWorker[repW] = r
			}
		} else if directPid == "" && peerTh != "" {
			if existingPeer, ok := originRootByPeer[peerTh]; ok {
				r = existingPeer
				mergedRoot[m.ID] = r
				resolvedCache[m.ID] = r
			} else {
				r = resolveRoot(m.ID)
				originRootByPeer[peerTh] = r
			}
		} else {
			r = resolveRoot(m.ID)
			if peerTh != "" {
				if _, ok := originRootByPeer[peerTh]; !ok {
					originRootByPeer[peerTh] = r
				}
			}
		}
		recordOrigin(m.Ref, r)
		if m.Re != nil {
			recordOrigin(m.Re.Worker, r)
		}
		grp, ok := baseGroups[r]
		if !ok {
			grp = &baseGroup{rootID: r}
			baseGroups[r] = grp
			baseOrder = append(baseOrder, r)
		}
		grp.list = append(grp.list, m)
	}

	type finalGroup struct {
		rootID          string
		list            []*Entry
		topic           string
		topicKey        string
		missingRoot     bool
		missingRootText string
		hasDirectTopic  bool
	}
	var finalGroups []*finalGroup
	topicGroupByKey := map[string]*finalGroup{}

	explicitTopicOf := func(m *Entry) string {
		if direct := cleanTopic(m.Topic); direct != "" {
			return direct
		}
		if repW := workerReportOf[m.ID]; repW != "" {
			if wt := workerTopicByName[repW]; wt != "" {
				return wt
			}
		}
		return ""
	}

	for _, baseRootID := range baseOrder {
		grp := baseGroups[baseRootID]
		list := grp.list
		chainFirstTopic := ""
		type directHit struct {
			tp       string
			isDirect bool
		}
		directByID := map[string]directHit{}
		listIDSet := make(map[string]bool, len(list))
		for _, m := range list {
			listIDSet[m.ID] = true
			rawDirect := cleanTopic(m.Topic)
			tp := rawDirect
			if tp == "" {
				tp = explicitTopicOf(m)
			}
			if tp != "" {
				directByID[m.ID] = directHit{tp: tp, isDirect: rawDirect != ""}
				if chainFirstTopic == "" {
					chainFirstTopic = tp
				}
			}
		}
		if chainFirstTopic == "" {
			if wt, ok := workerTopicByOrigin[baseRootID]; ok && wt.topic != "" {
				chainFirstTopic = wt.topic
			} else {
				for _, m := range list {
					if wt, ok := workerTopicByOrigin[m.ID]; ok && wt.topic != "" {
						chainFirstTopic = wt.topic
						break
					}
				}
			}
		}
		mrText, hasMR := missingRootText[baseRootID]
		if chainFirstTopic == "" {
			finalGroups = append(finalGroups, &finalGroup{
				rootID:          baseRootID,
				list:            list,
				missingRoot:     hasMR,
				missingRootText: mrText,
			})
			continue
		}
		type partGroup struct {
			tk       string
			display  string
			isDirect bool
			list     []*Entry
		}
		partOrder := []string{}
		partsByTk := map[string]*partGroup{}
		for _, m := range list {
			chosen, ok := directByID[m.ID]
			if !ok {
				cur := m
				seen := map[string]bool{m.ID: true}
				for cur != nil {
					pid := parentOf(cur)
					if pid == "" || !listIDSet[pid] || seen[pid] {
						break
					}
					seen[pid] = true
					if hit, hok := directByID[pid]; hok {
						chosen = hit
						ok = true
						break
					}
					cur = byID[pid]
				}
			}
			tp := chainFirstTopic
			isDirect := false
			if ok {
				tp = chosen.tp
				isDirect = chosen.isDirect
			}
			tk := normalizeTopicKey(tp)
			part, pok := partsByTk[tk]
			if !pok {
				part = &partGroup{tk: tk, display: tp, isDirect: isDirect}
				partsByTk[tk] = part
				partOrder = append(partOrder, tk)
			} else if isDirect {
				part.display = tp
				part.isDirect = true
			}
			part.list = append(part.list, m)
		}
		for _, tk := range partOrder {
			part := partsByTk[tk]
			coversBase := len(part.list) == len(list) || part.list[0].ID == baseRootID || (hasMR && part.list[0] == list[0])
			candRootID := part.list[0].ID
			candMR := false
			candMRText := ""
			if coversBase {
				candRootID = baseRootID
				candMR = hasMR
				candMRText = mrText
			}
			if tg, exists := topicGroupByKey[tk]; !exists {
				tg = &finalGroup{
					rootID:          candRootID,
					list:            append([]*Entry(nil), part.list...),
					topic:           part.display,
					topicKey:        tk,
					missingRoot:     candMR,
					missingRootText: candMRText,
					hasDirectTopic:  part.isDirect,
				}
				topicGroupByKey[tk] = tg
				finalGroups = append(finalGroups, tg)
			} else {
				tg.list = append(tg.list, part.list...)
				if part.isDirect || !tg.hasDirectTopic {
					tg.topic = part.display
					if part.isDirect {
						tg.hasDirectTopic = true
					}
				}
				if len(tg.list) > 1 {
					sort.Slice(tg.list, func(i, j int) bool {
						return idxByID[tg.list[i].ID] < idxByID[tg.list[j].ID]
					})
				}
			}
		}
	}

	const (
		superTopicsMax      = 30
		superTopicsMinTail  = 200
		superTopicsWindow24 = 24 * time.Hour
	)
	old200Floor := len(es) - superTopicsMinTail
	if old200Floor < 0 {
		old200Floor = 0
	}

	type scoredTopic struct {
		view      SuperTopicView
		tier      int
		latestAt  time.Time
		latestNum int64
		pinned    bool
	}
	pinnedTopics := normalizePinnedTopics(sp.st.PinnedTopics)
	var out []scoredTopic
	var (
		hasValidAfter bool
		validAfter    time.Time
		hasValidUntil bool
		validUntil    time.Time
	)

	for _, g := range finalGroups {
		if len(g.list) == 0 {
			continue
		}
		firstIdx := idxByID[g.list[0].ID]
		// Topics completely inside v.Entries are natively constructed by the frontend.
		if firstIdx >= cutStart {
			continue
		}
		latest := g.list[len(g.list)-1]
		latestIdx := idxByID[latest.ID]

		var pendingIDs []string
		pendingKind := ""
		hasInPlace := false
		hasRouterBusy := processingEntries[g.rootID]
		wSet := map[string]bool{}
		addW := func(name string) {
			name = strings.TrimSpace(name)
			if !isIgnoredThreadWorkerName(name) && sp.st.Workers[name] != nil {
				wSet[name] = true
			}
		}
		nodeIDs := make(map[string]bool, len(g.list)+1)
		if g.rootID != "" {
			nodeIDs[g.rootID] = true
		}
		for _, m := range g.list {
			nodeIDs[m.ID] = true
			if processingEntries[m.ID] {
				hasRouterBusy = true
			}
			if m.InPlace {
				hasInPlace = true
			}
			if p, ok := pendingByID[m.ID]; ok {
				pendingIDs = append(pendingIDs, m.ID)
				if p.Kind == "opt" || len(p.Options) > 0 {
					pendingKind = "opt"
				} else if p.Kind == "check" || p.Check {
					if pendingKind != "opt" {
						pendingKind = "check"
					}
				} else if p.Kind == "later" && pendingKind == "" {
					pendingKind = "later"
				}
			}
			addW(m.Ref)
			if m.Re != nil {
				addW(m.Re.Worker)
				if target := byID[m.Re.Entry]; target != nil && target.Role == "event" {
					addW(target.Ref)
				}
			}
		}
		if g.topicKey != "" {
			for _, wn := range workersByTopic[g.topicKey] {
				addW(wn)
			}
		}
		for nid := range nodeIDs {
			for _, wn := range workersByOrigin[nid] {
				wTk := normalizeTopicKey(workerTopicByName[wn])
				if wTk != "" && g.topicKey != "" && wTk != g.topicKey {
					continue
				}
				addW(wn)
			}
			for _, ev := range eventsByReEntry[nid] {
				addW(ev.Ref)
			}
		}

		hasActiveWorker := false
		var workers []string
		for wn := range wSet {
			workers = append(workers, wn)
			if activeWorkers[wn] {
				hasActiveWorker = true
			}
		}
		sort.Strings(workers)

		hasWaitingTimer := false
		var waitingTimerNextRun *time.Time
		if g.topicKey != "" {
			if wt, ok := waitingTimersByTopic[g.topicKey]; ok {
				hasWaitingTimer = true
				if !wt.NextRun.IsZero() {
					nr := wt.NextRun
					waitingTimerNextRun = &nr
				}
			}
		}

		totalCount := len(g.list)
		if g.missingRoot {
			totalCount++
		}
		root := byID[g.rootID]
		resolveTitle := func() string {
			if g.topic != "" {
				return g.topic
			}
			if root != nil {
				return topicEntrySummaryText(root, 48)
			}
			if g.missingRootText != "" {
				return clip(pendingSummary(g.missingRootText, nil), 48)
			}
			return topicEntrySummaryText(g.list[0], 48)
		}
		title := ""
		titleResolved := false
		isPinned := false
		if len(pinnedTopics) > 0 {
			for _, pt := range pinnedTopics {
				if (g.topic != "" && pinnedTopicEqual(g.topic, pt)) ||
					(g.rootID != "" && pinnedTopicEqual(g.rootID, pt)) {
					isPinned = true
					break
				}
			}
			if !isPinned && g.topic == "" {
				title = resolveTitle()
				titleResolved = true
				for _, pt := range pinnedTopics {
					if title != "" && pinnedTopicEqual(title, pt) {
						isPinned = true
						break
					}
				}
			}
		}
		isRecent24h := !latest.At.IsZero() && now.Sub(latest.At) <= superTopicsWindow24
		isInOld200 := latestIdx >= old200Floor
		// Match frontend filter: keep >=3 msg, pending, active worker, active router turn,
		// active one-shot waiting timer, explicit topic, pinned topic, or recent Collie replies that may still carry an unread dot.
		passesShapeFilter := !(totalCount < 3 && len(pendingIDs) == 0 && !hasActiveWorker && !hasRouterBusy && !hasWaitingTimer && !isPinned && g.topic == "" && latest.Role != "collie")
		if passesShapeFilter && len(pendingIDs) == 0 && !hasActiveWorker && !hasRouterBusy && !hasWaitingTimer && !isPinned && !isInOld200 && !latest.At.IsZero() {
			cutoff := latest.At.Add(superTopicsWindow24)
			if isRecent24h {
				if !hasValidUntil || cutoff.Before(validUntil) {
					validUntil = cutoff
					hasValidUntil = true
				}
			} else {
				if !hasValidAfter || cutoff.After(validAfter) {
					validAfter = cutoff
					hasValidAfter = true
				}
			}
		}
		if len(pendingIDs) == 0 && !hasActiveWorker && !hasRouterBusy && !hasWaitingTimer && !isPinned && !isRecent24h && !isInOld200 {
			continue
		}
		if !passesShapeFilter {
			continue
		}

		if !titleResolved {
			title = resolveTitle()
		}
		preview := ""
		if latest != root || g.topic != "" {
			preview = topicEntrySummaryText(latest, 100)
		}

		tier := 4
		if pendingKind == "opt" || pendingKind == "check" {
			tier = 0
		} else if hasActiveWorker || hasRouterBusy {
			tier = 1
		} else if hasWaitingTimer {
			tier = 2
		} else if totalCount >= 3 || pendingKind == "later" {
			tier = 3
		}

		out = append(out, scoredTopic{
			view: SuperTopicView{
				RootID:              g.rootID,
				LatestID:            latest.ID,
				LatestAt:            latest.At,
				LatestRole:          latest.Role,
				Topic:               g.topic,
				Title:               title,
				Preview:             preview,
				TotalCount:          totalCount,
				ReplyCount:          max(0, totalCount-1),
				PendingIDs:          slices.Clip(pendingIDs),
				PendingKind:         pendingKind,
				Workers:             slices.Clip(workers),
				HasInPlace:          hasInPlace,
				RouterBusy:          hasRouterBusy,
				HasWaitingTimer:     hasWaitingTimer,
				WaitingTimerNextRun: waitingTimerNextRun,
			},
			tier:      tier,
			latestAt:  latest.At,
			latestNum: idNum(latest.ID),
			pinned:    isPinned,
		})
	}

	if len(out) == 0 {
		sp.topicsCache = superTopicsCache{
			valid:         true,
			key:           cacheKey,
			hasValidAfter: hasValidAfter,
			validAfter:    validAfter,
			hasValidUntil: hasValidUntil,
			validUntil:    validUntil,
			views:         nil,
			builds:        sp.topicsCache.builds + 1,
		}
		return nil
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].tier != out[j].tier {
			return out[i].tier < out[j].tier
		}
		if !out[i].latestAt.Equal(out[j].latestAt) {
			return out[i].latestAt.After(out[j].latestAt)
		}
		if out[i].latestNum != out[j].latestNum {
			return out[i].latestNum > out[j].latestNum
		}
		return out[i].view.RootID > out[j].view.RootID
	})
	if len(out) > superTopicsMax {
		pinnedCount := 0
		for i := range out {
			if out[i].pinned {
				pinnedCount++
			}
		}
		if pinnedCount == 0 {
			out = out[:superTopicsMax]
		} else {
			unpinnedBudget := max(0, superTopicsMax-pinnedCount)
			kept := make([]scoredTopic, 0, max(superTopicsMax, pinnedCount))
			unpinnedKept := 0
			for i := range out {
				if out[i].pinned {
					kept = append(kept, out[i])
				} else if unpinnedKept < unpinnedBudget {
					kept = append(kept, out[i])
					unpinnedKept++
				}
			}
			out = kept
		}
	}
	res := make([]SuperTopicView, len(out))
	for i := range out {
		res[i] = out[i].view
	}
	sp.topicsCache = superTopicsCache{
		valid:         true,
		key:           cacheKey,
		hasValidAfter: hasValidAfter,
		validAfter:    validAfter,
		hasValidUntil: hasValidUntil,
		validUntil:    validUntil,
		views:         res,
		builds:        sp.topicsCache.builds + 1,
	}
	return res
}
