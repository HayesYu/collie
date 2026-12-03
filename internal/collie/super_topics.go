package collie

import (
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
	case by == "" || by == routerName:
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
		if cur.Role == "event" && cur.Ref != "" && cur.Ref != routerName &&
			!strings.HasPrefix(cur.Ref, "h:") &&
			!strings.HasPrefix(cur.Ref, "peer:") &&
			!strings.HasPrefix(cur.Ref, "peer-req:") {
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
	return ref != "" && ref != routerName &&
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
		if sp.pinnedCache != nil {
			if _, ok := sp.pinnedCache[eid]; ok {
				sp.pinnedCache[eid] = &cp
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
			_ = upsertEntryClaps(sp.db, e)
			if sp.pinnedCache != nil {
				if _, ok := sp.pinnedCache[eid]; ok {
					cp := *e
					sp.pinnedCache[eid] = &cp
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
			if e.Ref != "" && e.Ref != routerName &&
				!strings.HasPrefix(e.Ref, "h:") &&
				!strings.HasPrefix(e.Ref, "peer:") &&
				!strings.HasPrefix(e.Ref, "peer-req:") {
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
			if e.Ref != "" && e.Ref != routerName &&
				!strings.HasPrefix(e.Ref, "h:") &&
				!strings.HasPrefix(e.Ref, "peer:") &&
				!strings.HasPrefix(e.Ref, "peer-req:") {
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
		if ent == nil || ent.Re == nil || ent.Re.Entry == "" {
			return false
		}
		if ent.Re.Entry == targetID {
			return true
		}
		cur = ent.Re.Entry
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
