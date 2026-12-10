package collie

import (
	"context"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	defaultGroundingScanTimeout  = 150 * time.Millisecond
	defaultAgyBackfillRetryDelay = 250 * time.Millisecond
	maxGroundingEvidence         = 5
	maxGroundingSummaryRunes     = 60
)

func cloneEntryGrounding(g *EntryGrounding) *EntryGrounding {
	if g == nil {
		return nil
	}
	cp := *g
	cp.Evidence = slices.Clone(g.Evidence)
	return &cp
}

type routerToolClass int

const (
	routerToolIgnore routerToolClass = iota
	routerToolLiveCheck
	routerToolMemory
	routerToolDispatch
	routerToolAdmin
	routerToolGlue
)

type routerToolClassification struct {
	Class       routerToolClass
	HasLive     bool
	HasMemory   bool
	HasDispatch bool
	HasAdmin    bool
	Evidence    []GroundingEvidence
}

type groundingTurnSnap struct {
	srv          *Server
	routerKind   string
	routerDir    string
	turnPane     string
	turnSession  string
	preUserCnt   int
	askedAt      time.Time
	turnTriggers []string
	noActiveTurn bool
	scanFn       func(ctx context.Context, snap groundingTurnSnap) routerTurnScan
	timeout      time.Duration
}

type routerTurnScan struct {
	HasTranscript     bool
	TurnNotFlushed    bool
	TimedOut          bool
	HasLiveCheck      bool
	HasMemory         bool
	HasDispatch       bool
	HasAdmin          bool
	HasUserAttachment bool
	Evidence          []GroundingEvidence
}

type groundingBackfillJob struct {
	entryIDs      []string
	snap          groundingTurnSnap
	backfillDelay time.Duration
	hook          func(entryID string, g *EntryGrounding)
}

func (sp *Super) captureGroundingTurnSnapLocked() groundingTurnSnap {
	if sp == nil {
		return groundingTurnSnap{noActiveTurn: true}
	}
	effKind := ""
	if sp.st != nil {
		effKind = sp.effectiveRouterSettingsLocked().RouterKind
	}
	pane := strings.TrimSpace(sp.routerTurnPane)
	sess := strings.TrimSpace(sp.routerTurnSession)
	askedAt := sp.routerAskedAt
	noActive := pane == "" && sess == "" && askedAt.IsZero() && sp.groundingScanFn == nil
	return groundingTurnSnap{
		srv:          sp.s,
		routerKind:   effKind,
		routerDir:    sp.routerDir(),
		turnPane:     pane,
		turnSession:  sess,
		preUserCnt:   sp.routerTurnPreUserCnt,
		askedAt:      askedAt,
		turnTriggers: append([]string(nil), sp.routerTurnTriggers...),
		noActiveTurn: noActive,
		scanFn:       sp.groundingScanFn,
		timeout:      sp.groundingScanTimeout,
	}
}

// scanRouterTurnGrounding inspects the active Router turn transcript outside
// sp.mu with a strict 150ms bound so POST /api/super/reply never stalls.
func (sp *Super) scanRouterTurnGrounding(ctx context.Context) *routerTurnScan {
	if sp == nil {
		return nil
	}
	sp.mu.Lock()
	snap := sp.captureGroundingTurnSnapLocked()
	sp.mu.Unlock()
	res := sp.executeGroundingScan(ctx, snap)
	return &res
}

func (sp *Super) executeGroundingScan(ctx context.Context, snap groundingTurnSnap) routerTurnScan {
	if snap.noActiveTurn {
		return routerTurnScan{}
	}
	if snap.srv == nil && snap.scanFn == nil {
		return routerTurnScan{}
	}
	timeout := snap.timeout
	if timeout <= 0 {
		timeout = defaultGroundingScanTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	scanCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ch := make(chan routerTurnScan, 1)
	go func() {
		if snap.scanFn != nil {
			ch <- snap.scanFn(scanCtx, snap)
			return
		}
		ch <- sp.runRouterTurnTranscriptScan(scanCtx, snap)
	}()

	select {
	case res := <-ch:
		return res
	case <-scanCtx.Done():
		return routerTurnScan{TimedOut: true}
	}
}

func (sp *Super) runRouterTurnTranscriptScan(ctx context.Context, snap groundingTurnSnap) routerTurnScan {
	if ctx.Err() != nil {
		return routerTurnScan{TimedOut: true}
	}
	msgs, userCount, ok := sp.loadRouterTranscript(snap.srv, snap.routerKind, snap.turnSession, snap.turnPane, snap.routerDir)
	if !ok {
		return routerTurnScan{HasTranscript: false}
	}
	return analyzeRouterTurnMessages(msgs, userCount, snap.preUserCnt, snap.turnTriggers)
}

func analyzeRouterTurnMessages(msgs []*Message, userCount, preUserCnt int, turnTriggers []string) routerTurnScan {
	scan := routerTurnScan{HasTranscript: true}
	turnMsgs, flushed := extractCurrentTurnMessages(msgs, userCount, preUserCnt, turnTriggers)
	if !flushed {
		scan.TurnNotFlushed = true
		return scan
	}
	sawNonUser := false
	for _, m := range turnMsgs {
		if m == nil {
			continue
		}
		if m.Kind == "user" {
			if textHasAttachmentOrImage(m.Text) {
				scan.HasUserAttachment = true
			}
			continue
		}
		sawNonUser = true
		if m.Kind != "tool" {
			continue
		}
		res := classifyRouterToolCall(m)
		if res.HasLive {
			scan.HasLiveCheck = true
		}
		if res.HasMemory {
			scan.HasMemory = true
		}
		if res.HasDispatch {
			scan.HasDispatch = true
		}
		if res.HasAdmin {
			scan.HasAdmin = true
		}
		for _, ev := range res.Evidence {
			scan.Evidence = appendGroundingEvidence(scan.Evidence, ev)
		}
	}
	if !sawNonUser {
		scan.TurnNotFlushed = true
	}
	return scan
}

func extractCurrentTurnMessages(msgs []*Message, userCount, preUserCnt int, turnTriggers []string) ([]*Message, bool) {
	if len(msgs) == 0 {
		return nil, false
	}
	inView := 0
	for _, m := range msgs {
		if m != nil && m.Kind == "user" {
			inView++
		}
	}
	if preUserCnt > 0 {
		if userCount <= preUserCnt {
			return nil, false
		}
		firstSeq := userCount - inView
		if firstSeq >= preUserCnt+1 {
			// The turn's starting user prompt scrolled off the front of the tail view;
			// everything in view belongs to the active turn.
			return msgs, true
		}
		seq := firstSeq
		for i, m := range msgs {
			if m != nil && m.Kind == "user" {
				seq++
				if seq == preUserCnt+1 {
					return msgs[i:], true
				}
			}
		}
		return nil, false
	}

	// preUserCnt == 0 (first turn of session or pre-count unavailable).
	if userCount == 0 {
		// No user message recorded yet; wait for flush unless tool/assistant already exists without user header.
		return nil, false
	}
	if len(turnTriggers) > 0 {
		for i, m := range msgs {
			if m != nil && m.Kind == "user" && userMsgMatchesAnyTrigger(m.Text, turnTriggers) {
				return msgs[i:], true
			}
		}
		// If the latest user message clearly belongs to a different Collie trigger batch,
		// our current batch has not landed on disk yet.
		for i := len(msgs) - 1; i >= 0; i-- {
			if m := msgs[i]; m != nil && m.Kind == "user" {
				if looksLikeOtherCollieBatch(m.Text, turnTriggers) {
					return nil, false
				}
				return msgs[i:], true
			}
		}
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if m := msgs[i]; m != nil && m.Kind == "user" {
			return msgs[i:], true
		}
	}
	return msgs, true
}

// resolveReplyGroundingLocked merges Source 1 (Hub-native worker report chain)
// with Source 2 (lock-free Router transcript scan) and applies silent exemptions.
func (sp *Super) resolveReplyGroundingLocked(e *Entry, thread, effReID, explicitWorker, resolvedWorker, topic string, scan *routerTurnScan) *EntryGrounding {
	if sp == nil || e == nil || isSystemGroundingExempt(e) {
		return nil
	}
	workers := sp.resolveWorkerGroundingSourcesLocked(e, thread, effReID, explicitWorker, resolvedWorker, topic)
	if len(workers) > 0 {
		primary := workers[0]
		label := sp.readableWorkerLabelLocked(primary)
		var evs []GroundingEvidence
		for _, wn := range workers {
			wl := sp.readableWorkerLabelLocked(wn)
			if wl == "" {
				wl = wn
			}
			evs = appendGroundingEvidence(evs, GroundingEvidence{
				Kind:    "worker",
				Summary: sanitizeGroundingSummary(wl),
				Worker:  wn,
			})
		}
		if scan != nil && scan.HasLiveCheck {
			for _, ev := range scan.Evidence {
				evs = appendGroundingEvidence(evs, ev)
			}
		}
		return &EntryGrounding{
			Mode:     GroundingModeFromTask,
			Label:    sanitizeGroundingSummary(label),
			Worker:   primary,
			Evidence: evs,
		}
	}
	if scan == nil {
		return nil
	}
	return sp.finalizeScanGroundingLocked(e, *scan, sp.routerAskedAt, sp.routerTurnTriggers, effReID, topic)
}

func (sp *Super) finalizeScanGroundingLocked(e *Entry, scan routerTurnScan, turnAskedAt time.Time, turnTriggers []string, effReID, replyTopic string) *EntryGrounding {
	if e == nil || isSystemGroundingExempt(e) {
		return nil
	}
	if scan.HasLiveCheck {
		return &EntryGrounding{
			Mode:     GroundingModeChecked,
			Evidence: slices.Clone(scan.Evidence),
		}
	}
	// Exempt replies triggered by user attachments/images (e.g. screenshot reviews
	// or reading uploaded files directly via multimodal vision without calling tools).
	if sp.turnHasAttachmentTriggerLocked(e, e.Thread, effReID, firstNonEmpty(replyTopic, e.Topic), turnTriggers, &scan) {
		return nil
	}
	hasRecentSpawn := sp.hasRecentSpawnSinceLocked(turnAskedAt)
	if !scan.HasTranscript || scan.TimedOut || scan.TurnNotFlushed {
		// Before transcript flush (or on unknown engines), non-factual replies and
		// pure Hub-observed spawn receipts never need a backfill or warning.
		if (hasRecentSpawn && len(e.Options) == 0 && len(e.Files) == 0 && utf8.RuneCountInString(strings.TrimSpace(e.Text)) <= 120) ||
			!replyHasFactualOrStateClaim(e.Text, e.Files) {
			return nil
		}
		return &EntryGrounding{Mode: GroundingModeUnknown}
	}
	// Pure dispatch receipt exemption (collie spawn / collie send without live check).
	if scan.HasDispatch || hasRecentSpawn {
		if !scan.HasMemory || (len(e.Options) == 0 && len(e.Files) == 0 && utf8.RuneCountInString(strings.TrimSpace(e.Text)) <= 120) {
			return nil
		}
	}
	// Management operation confirmation exemption (collie timer/stop/subscribe/answer).
	if scan.HasAdmin {
		if !scan.HasMemory || (len(e.Options) == 0 && len(e.Files) == 0 && utf8.RuneCountInString(strings.TrimSpace(e.Text)) <= 120) {
			return nil
		}
	}
	// Only flag abnormal unverified states when the reply asserts concrete state,
	// data, or factual conclusions (keep short acks, greetings, and pure opinion
	// discussions completely silent).
	if !replyHasFactualOrStateClaim(e.Text, e.Files) {
		return nil
	}
	mode := GroundingModeNoCheck
	if scan.HasMemory {
		mode = GroundingModeMemory
	}
	return &EntryGrounding{Mode: mode}
}

func (sp *Super) resolveWorkerGroundingSourcesLocked(e *Entry, thread, effReID, explicitWorker, resolvedWorker, topic string) []string {
	if sp == nil || sp.st == nil {
		return nil
	}
	var out []string
	addWorker := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || name == routerName || isPeerGroundingRef(name) || slices.Contains(out, name) {
			return
		}
		out = append(out, name)
	}
	if wn := strings.TrimSpace(resolvedWorker); wn != "" {
		addWorker(wn)
	}
	if wn := strings.TrimSpace(explicitWorker); wn != "" && sp.st.Workers[wn] != nil {
		addWorker(wn)
	}
	if e != nil && e.Re != nil && strings.TrimSpace(e.Re.Worker) != "" {
		addWorker(e.Re.Worker)
	}
	// Inspect any explicit --re target (trigger or entry) and any resolved
	// e.Re.Entry (auto external source quote or resent chat trigger):
	//   - Worker / watchdog targets attribute directly to that worker.
	//   - A non-worker trigger in this turn (routerTurnTriggers or mid-flight
	//     routerDelivering) or a current-turn chat entry (direct or linked via
	//     quote chain) means the reply is answering this turn's own non-worker
	//     prompt, so it must never borrow an unrelated worker.
	//   - An earlier historical non-worker target (user/collie entry or earlier
	//     chat/timer/routine trigger) only serves as topic/origin context when it
	//     does not conflict with the reply topic or the turn's workers; the
	//     allWorkers fallback is disabled on this path so cross-topic memory
	//     replies are never mislabelled as from_task.
	var (
		explicitTurnNonWorker bool
		historicalRe          bool
		reRefEntry            *Entry
		reTopic               string
		checkEntryID          string
	)
	if tid := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); tid != "" {
		if trig := sp.findTriggerLocked(tid); trig != nil {
			if trig.Source == "worker" {
				addWorker(firstNonEmpty(trig.Ref, trig.From))
			} else if trig.Source == "system" && trig.From == "watchdog" {
				addWorker(trig.Ref)
			} else if sp.isCurrentTurnTriggerLocked(trig.ID) {
				explicitTurnNonWorker = true
			} else {
				historicalRe = true
				var eid string
				if trig.Source == "chat" {
					eid = chatTriggerEntryID(trig)
					checkEntryID = eid
				} else {
					eid = strings.TrimSpace(trig.Entry)
				}
				if eid != "" {
					reRefEntry = sp.findEntryLocked(eid)
				}
				reTopic = firstNonEmpty(sp.effectiveEntryTopicDisplayLocked(reRefEntry), cleanTopic(trig.Topic))
			}
		} else if ref := sp.findEntryLocked(tid); ref != nil {
			if ref.Role == "event" && isWorkerEntryRef(ref.Ref) && ref.Tone != "spawn" {
				addWorker(ref.Ref)
			} else if ref.Role == "user" || ref.Role == "collie" {
				historicalRe = true
				reRefEntry = ref
				checkEntryID = ref.ID
				reTopic = sp.effectiveEntryTopicDisplayLocked(ref)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	if explicitTurnNonWorker {
		return nil
	}

	// Unified check for resolved e.Re.Entry (covers explicit --re entry,
	// older chat triggers whose entry was resent in this turn, and auto
	// external source quotes where effReID is empty).
	if reRefEntry == nil && e != nil && e.Re != nil {
		if eid := strings.TrimSpace(e.Re.Entry); eid != "" {
			if ref := sp.findEntryLocked(eid); ref != nil && (ref.Role == "user" || ref.Role == "collie") {
				reRefEntry = ref
				if checkEntryID == "" {
					checkEntryID = ref.ID
				}
				if reTopic == "" {
					reTopic = sp.effectiveEntryTopicDisplayLocked(ref)
				}
				historicalRe = true
			}
		}
	}
	if checkEntryID == "" && reRefEntry != nil && (reRefEntry.Role == "user" || reRefEntry.Role == "collie") {
		checkEntryID = reRefEntry.ID
	}
	if checkEntryID != "" && sp.isCurrentTurnChatEntryLocked(checkEntryID) {
		return nil
	}

	if historicalRe {
		if topicsConflict(reTopic, topic) {
			return nil
		}
		effTopic := firstNonEmpty(cleanTopic(topic), reTopic)
		var candidates []string
		if wn := sp.singleTurnWorkerLocked(thread, effTopic); wn != "" {
			candidates = []string{wn}
		} else {
			candidates = sp.pureTurnWorkersLocked(thread, effTopic, false)
		}
		for _, wn := range candidates {
			if sp.workerMatchesHistoricalReLocked(wn, reRefEntry, effTopic) {
				addWorker(wn)
			}
		}
		return out
	}

	if wn := sp.singleTurnWorkerLocked(thread, topic); wn != "" {
		addWorker(wn)
		return out
	}
	// Resolve batch worker triggers (pure worker turn or exact-topic match in mixed turn).
	for _, wn := range sp.pureTurnWorkersLocked(thread, topic, true) {
		addWorker(wn)
	}
	return out
}

// isCurrentTurnTriggerLocked reports whether trigID belongs to the Router's
// active turn (either already recorded in routerTurnTriggers or currently
// mid-flight in routerDelivering).
func (sp *Super) isCurrentTurnTriggerLocked(trigID string) bool {
	if sp == nil {
		return false
	}
	trigID = strings.TrimSpace(trigID)
	if trigID == "" {
		return false
	}
	return slices.Contains(sp.routerTurnTriggers, trigID) || sp.routerDelivering[trigID]
}

// isCurrentTurnChatEntryLocked reports whether entryID names (or is linked in
// the quote chain of) a human/collie message referenced by any chat trigger in
// the Router's active turn, including triggers mid-flight in routerDelivering.
func (sp *Super) isCurrentTurnChatEntryLocked(entryID string) bool {
	if sp == nil || sp.st == nil {
		return false
	}
	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		return false
	}
	matchesChatTrig := func(tid string) bool {
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Source != "chat" || t.Status == "ignored" {
			return false
		}
		eid := chatTriggerEntryID(t)
		return eid != "" && sp.isLinkedToEntryLocked(eid, entryID)
	}
	for _, tid := range sp.routerTurnTriggers {
		if matchesChatTrig(tid) {
			return true
		}
	}
	for tid, delivering := range sp.routerDelivering {
		if delivering && matchesChatTrig(tid) {
			return true
		}
	}
	return false
}

// workerMatchesHistoricalReLocked verifies positive attribution evidence tying
// a candidate turn worker to a historical --re target: the worker's topic must
// not conflict with targetTopic, and EITHER the worker links to refEntry (via
// OriginEntry in either quote-chain direction or refEntry.Re.Worker) OR both
// workerTopic and targetTopic are non-empty and compatible. When refEntry is an
// untagged, unlinked historical message and --topic was omitted (targetTopic ==
// ""), lack of conflict alone is NOT positive evidence and returns false.
func (sp *Super) workerMatchesHistoricalReLocked(workerName string, refEntry *Entry, targetTopic string) bool {
	if sp == nil || sp.st == nil {
		return false
	}
	workerName = strings.TrimSpace(workerName)
	if workerName == "" {
		return false
	}
	wTopic := sp.workerTopicLocked(workerName)
	targetTopic = cleanTopic(targetTopic)
	if topicsConflict(wTopic, targetTopic) {
		return false
	}
	if refEntry != nil && refEntry.ID != "" {
		if w := sp.st.Workers[workerName]; w != nil {
			if orig := strings.TrimSpace(w.OriginEntry); orig != "" &&
				(sp.isLinkedToEntryLocked(orig, refEntry.ID) || sp.isLinkedToEntryLocked(refEntry.ID, orig)) {
				return true
			}
		}
		if refEntry.Re != nil && strings.TrimSpace(refEntry.Re.Worker) == workerName {
			return true
		}
	}
	return wTopic != "" && targetTopic != ""
}

func (sp *Super) pureTurnWorkersLocked(thread, replyTopic string, allowAllFallback bool) []string {
	if sp == nil || sp.st == nil || len(sp.routerTurnTriggers) == 0 {
		return nil
	}
	wantThread := normalizeThreadID(thread)
	tp := cleanTopic(replyTopic)
	var allWorkers, exactTopicWorkers, compatibleWorkers []string
	hasNonWorker := false
	nonWorkerMatchesTopic := false
	appendUnique := func(dst []string, name string) []string {
		if name == "" || slices.Contains(dst, name) {
			return dst
		}
		return append(dst, name)
	}
	recordNonWorker := func(t *Trigger) {
		hasNonWorker = true
		if tp == "" || normalizeThreadID(t.Thread) != wantThread {
			return
		}
		nt := cleanTopic(t.Topic)
		if nt == "" {
			if eid := chatTriggerEntryID(t); eid != "" {
				nt = sp.effectiveEntryTopicDisplayLocked(sp.findEntryLocked(eid))
			}
		}
		if nt != "" && !topicsConflict(nt, tp) {
			nonWorkerMatchesTopic = true
		}
	}
	for _, tid := range sp.routerTurnTriggers {
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Status == "ignored" || t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			continue
		}
		if normalizeThreadID(t.Thread) != wantThread {
			hasNonWorker = true
			continue
		}
		var wName string
		if t.Source == "worker" {
			wName = firstNonEmpty(strings.TrimSpace(t.Ref), strings.TrimSpace(t.From))
		} else if t.Source == "system" && t.From == "watchdog" {
			wName = strings.TrimSpace(t.Ref)
		} else {
			recordNonWorker(t)
			continue
		}
		if wName == "" {
			hasNonWorker = true
			continue
		}
		allWorkers = appendUnique(allWorkers, wName)
		if tp == "" {
			compatibleWorkers = appendUnique(compatibleWorkers, wName)
			continue
		}
		wTopic := cleanTopic(t.Topic)
		if wTopic == "" {
			wTopic = sp.workerEventTopicLocked(t.Source, t.From, t.Ref)
		}
		if wTopic != "" && !topicsConflict(wTopic, tp) {
			exactTopicWorkers = appendUnique(exactTopicWorkers, wName)
			compatibleWorkers = appendUnique(compatibleWorkers, wName)
		} else if wTopic == "" {
			compatibleWorkers = appendUnique(compatibleWorkers, wName)
		}
	}
	if len(allWorkers) == 0 {
		return nil
	}
	// Include in-flight non-worker triggers in routerDelivering (e.g. a human
	// chat message already written to the Router before delivery confirms) so
	// replies during the delivery confirmation window cannot borrow a worker
	// when a competing same-topic human trigger is mid-flight.
	for tid, delivering := range sp.routerDelivering {
		if !delivering || slices.Contains(sp.routerTurnTriggers, tid) {
			continue
		}
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Status == "ignored" || t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			continue
		}
		if t.Source == "worker" || (t.Source == "system" && t.From == "watchdog") {
			continue
		}
		recordNonWorker(t)
	}
	if !hasNonWorker {
		// Pure worker/watchdog turn: prefer topic-matching workers (skipping
		// unrelated sibling topics rather than vetoing the whole batch). If the
		// Router normalized/rewrote --topic so no literal topic matched, still
		// attribute to this turn's workers unless allowAllFallback is disabled
		// (historical --re paths disable this fallback so cross-topic memory
		// replies are never mislabelled as from_task).
		if len(exactTopicWorkers) > 0 {
			return exactTopicWorkers
		}
		if len(compatibleWorkers) > 0 {
			return compatibleWorkers
		}
		if allowAllFallback {
			return allWorkers
		}
		return nil
	}
	// Mixed turn (contains human chat / timer / webhook triggers): stay strict
	// and only attribute to exact topic-matching workers when no non-worker
	// trigger in the turn shares that topic.
	if tp != "" && len(exactTopicWorkers) > 0 && !nonWorkerMatchesTopic {
		return exactTopicWorkers
	}
	return nil
}

func (sp *Super) hasRecentSpawnSinceLocked(since time.Time) bool {
	if sp == nil || sp.st == nil || since.IsZero() {
		return false
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil {
			continue
		}
		if e.At.Before(since) {
			break
		}
		if e.Role == "event" && e.Tone == "spawn" {
			return true
		}
	}
	return false
}

func isPeerGroundingRef(ref string) bool {
	return strings.HasPrefix(ref, "peer:") || strings.HasPrefix(ref, "peer-req:")
}

func isSystemGroundingExempt(e *Entry) bool {
	if e == nil || e.Role != "collie" {
		return true
	}
	if strings.TrimSpace(e.Tone) != "" {
		return true
	}
	if len(e.SwitchOptions) > 0 {
		return true
	}
	if isPeerGroundingRef(e.Ref) {
		return true
	}
	return false
}

var (
	chitchatURLOrPathRe = regexp.MustCompile(`(?i)(?:https?://|[a-z]:\\|(?:^|[\s(「『【'"` + "`" + `])(?:~|\.{1,2})?/[^\s]+|[a-z0-9_.-]+/[a-z0-9_.-]+|\b[a-z0-9_-]+\.(?:go|js|jsx|ts|tsx|py|rb|rs|java|c|cc|cpp|h|hpp|sh|bash|zsh|md|json|ya?ml|toml|sql|css|scss|html?|xml|txt|log|csv|pdf|png|jpe?g|svg|zip|tar|gz|env|conf|ini)\b)`)
	chitchatTableRe     = regexp.MustCompile(`(?m)^\s*\|.*\|`)
	orderedListMarkerRe = regexp.MustCompile(`(?m)^\s*\d+[.)、]\s+`)
	attachBlockInlineRe = regexp.MustCompile(`(?i)(?:^|\n)(?:附件[：:]|attachments?[：:])[ \t]*(?:\n|(?:~|\.{1,2})?/|/|[a-z]:\\)`)
	attachImageTokenRe  = regexp.MustCompile(`(?i)\[image(?::[^\]]*)?\]|!\[[^\]\n]*\]\([^)\n]+\)`)
	attachColliePathRe  = regexp.MustCompile(`(?i)(?:/\.collie/(?:uploads|images)/|/api/uploads/)`)
	factualClaimZHRe    = regexp.MustCompile(`(?:线上|现网|进程|端口|集群|节点|主机|数据库|报错|日志|监控|告警|延迟|吞吐|负载|内存|磁盘|配额|余额|额度|分支|提交|单测|热替|发版|上线|部署|合入|合并|定时任务|默认值|配置(?:为|是|里)|目前(?:已|正在|还是|处于|没有|正常|异常|在线|离线)|当前(?:已|正在|还是|处于|没有|正常|异常|在线|离线|配置|默认|状态)|已经(?:上线|发布|部署|合入|合并|修复|完成|解决|关闭|恢复|跑完|通过|开启|停掉|更新|同步|结束)|还没(?:上线|发布|部署|合入|合并|修复|完成|同步)|最新(?:版本|状态|数据|结果|进展|记录|日志|提交)|实测|查到|显示为|统计|总数|条数|行数|按(?:之前|上次|记忆|记录)|根据(?:记忆|之前|上次|记录)|记忆(?:里|中)|印象(?:里|中)|记得(?:是|之前|上次)|上次(?:跑|发版|检查|看|改|提)|服务.{0,8}(?:正常|异常|在线|离线|挂了|恢复|运行|启动|停止|重启)|测试.{0,8}(?:通过|失败|挂了))`)
	factualClaimENRe    = regexp.MustCompile(`(?i)\b(?:currently|already|latest)\s+(?:running|deployed|merged|fixed|online|offline|healthy|active|passing|failing|live|enabled|disabled|synced|updated|completed|closed|up|down)\b|\b(?:is|are|was|were)\s+(?:online|offline|running|healthy|deployed|merged|failing|passing|enabled|disabled|down|up)\b|\b(?:tests?\s+(?:pass|passed|fail|failed)|no\s+errors?|zero\s+errors?|default(?:s|\s+is|\s+to)|configured\s+(?:to|as)|from\s+memory|as\s+i\s+recall|if\s+i\s+remember|last\s+run|status\s+is|currently\s+on\s+branch|commit\s+[0-9a-f]{6,}|port\s+\d+|version\s+v?\d)\b`)
)

func textHasAttachmentOrImage(s string) bool {
	if s == "" {
		return false
	}
	if strings.Contains(s, "附件：\n") || strings.Contains(s, "附件:\n") || strings.Contains(s, "[引用前文附件：") {
		return true
	}
	if attachImageTokenRe.MatchString(s) || attachColliePathRe.MatchString(s) || attachBlockInlineRe.MatchString(s) {
		return true
	}
	return false
}

func (sp *Super) entryOrQuotedHasAttachmentLocked(e *Entry) bool {
	if e == nil {
		return false
	}
	if len(e.Files) > 0 || textHasAttachmentOrImage(e.Text) {
		return true
	}
	if e.Re != nil {
		if textHasAttachmentOrImage(e.Re.Text) {
			return true
		}
		if pid := strings.TrimSpace(e.Re.Entry); pid != "" && sp != nil && sp.st != nil {
			if parent := sp.findEntryLocked(pid); parent != nil {
				if len(parent.Files) > 0 || textHasAttachmentOrImage(parent.Text) {
					return true
				}
			}
		}
	}
	return false
}

func (sp *Super) turnHasAttachmentTriggerLocked(e *Entry, thread, effReID, replyTopic string, turnTriggers []string, scan *routerTurnScan) bool {
	if sp == nil || sp.st == nil {
		return scan != nil && scan.HasUserAttachment
	}
	explicitRe := strings.TrimPrefix(strings.TrimSpace(effReID), "#")
	if explicitRe != "" {
		if trig := sp.findTriggerLocked(explicitRe); trig != nil {
			if textHasAttachmentOrImage(trig.Text) {
				return true
			}
			if eid := chatTriggerEntryID(trig); eid != "" {
				if sp.entryOrQuotedHasAttachmentLocked(sp.findEntryLocked(eid)) {
					return true
				}
			}
			return scan != nil && scan.HasUserAttachment && len(turnTriggers) <= 1
		}
		if ref := sp.findEntryLocked(explicitRe); ref != nil {
			if sp.entryOrQuotedHasAttachmentLocked(ref) {
				return true
			}
			return scan != nil && scan.HasUserAttachment && len(turnTriggers) <= 1
		}
	}
	if e != nil && e.Re != nil {
		if textHasAttachmentOrImage(e.Re.Text) {
			return true
		}
		if reID := strings.TrimSpace(e.Re.Entry); reID != "" {
			if ref := sp.findEntryLocked(reID); ref != nil {
				if sp.entryOrQuotedHasAttachmentLocked(ref) {
					return true
				}
				// Explicit quote onto a specific non-attachment entry in a multi-trigger
				// batch should not inherit another trigger's attachment.
				if len(turnTriggers) > 1 {
					return false
				}
			}
		}
	}
	if e != nil && strings.TrimSpace(e.TurnOrigin) != "" {
		if sp.entryOrQuotedHasAttachmentLocked(sp.findEntryLocked(strings.TrimSpace(e.TurnOrigin))) {
			return true
		}
	}
	wantThread := normalizeThreadID(thread)
	tp := cleanTopic(replyTopic)
	for _, tid := range turnTriggers {
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Status == "ignored" || t.Source == "router" || t.Source == "worker" {
			continue
		}
		if normalizeThreadID(t.Thread) != wantThread {
			continue
		}
		if tp != "" && topicsConflict(t.Topic, tp) {
			continue
		}
		if textHasAttachmentOrImage(t.Text) {
			return true
		}
		if eid := chatTriggerEntryID(t); eid != "" {
			u := sp.findEntryLocked(eid)
			if u != nil && (tp == "" || !topicsConflict(sp.effectiveEntryTopicDisplayLocked(u), tp)) {
				if sp.entryOrQuotedHasAttachmentLocked(u) {
					return true
				}
			}
		}
	}
	return scan != nil && scan.HasUserAttachment
}

// replyHasFactualOrStateClaim reports whether a Collie reply asserts concrete
// live state, data, code/file references, or factual conclusions (as opposed to
// brief confirmations, greetings, or pure opinion/design discussions).
func replyHasFactualOrStateClaim(text string, files []string) bool {
	if len(files) > 0 {
		return true
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	if strings.Contains(trimmed, "`") || strings.Contains(trimmed, "~~~") {
		return true
	}
	if chitchatURLOrPathRe.MatchString(trimmed) || chitchatTableRe.MatchString(trimmed) {
		return true
	}
	// Strip leading ordered-list markers ("1. ", "2) ", "1、") so pure opinion
	// lists do not count as numeric data while real metrics/ports/versions do.
	bodyNoListNums := orderedListMarkerRe.ReplaceAllString(trimmed, "")
	for _, r := range bodyNoListNums {
		if unicode.IsDigit(r) {
			return true
		}
	}
	if factualClaimZHRe.MatchString(trimmed) || factualClaimENRe.MatchString(trimmed) {
		return true
	}
	return false
}

// prepareGroundingBackfillLocked collects unknown-grounding replies from the
// just-finished router turn so routerSettled can run one bounded async rescan.
func (sp *Super) prepareGroundingBackfillLocked(asked time.Time, pane string) *groundingBackfillJob {
	if sp == nil || sp.st == nil || asked.IsZero() {
		return nil
	}
	var ids []string
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil {
			continue
		}
		if e.At.Before(asked) {
			break
		}
		if e.Role == "collie" && e.Grounding != nil && e.Grounding.Mode == GroundingModeUnknown {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	snap := sp.captureGroundingTurnSnapLocked()
	if snap.turnPane == "" && strings.TrimSpace(pane) != "" {
		snap.turnPane = strings.TrimSpace(pane)
		snap.noActiveTurn = false
	}
	if snap.srv == nil && snap.scanFn == nil {
		return nil
	}
	return &groundingBackfillJob{
		entryIDs:      ids,
		snap:          snap,
		backfillDelay: sp.groundingBackfillDelay,
		hook:          sp.groundingBackfillHook,
	}
}

func (sp *Super) runGroundingBackfill(ctx context.Context, job *groundingBackfillJob) {
	if sp == nil || job == nil || len(job.entryIDs) == 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	scan := sp.executeGroundingScan(ctx, job.snap)
	// Antigravity may flush transcript.jsonl slightly after routerSettled fires:
	// allow one brief bounded retry when still waiting on disk flush.
	if (scan.TurnNotFlushed || !scan.HasTranscript) && !scan.HasLiveCheck && normalizeRouterLiveKind(job.snap.routerKind) == "agy" {
		wait := job.backfillDelay
		if wait <= 0 {
			wait = defaultAgyBackfillRetryDelay
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		scan = sp.executeGroundingScan(ctx, job.snap)
	}
	if scan.TimedOut || scan.TurnNotFlushed || !scan.HasTranscript {
		if job.hook != nil {
			for _, id := range job.entryIDs {
				job.hook(id, &EntryGrounding{Mode: GroundingModeUnknown})
			}
		}
		return
	}

	var updated []struct {
		id string
		g  *EntryGrounding
	}
	sp.mu.Lock()
	changed := false
	for _, eid := range job.entryIDs {
		e := sp.findEntryLocked(eid)
		if e == nil || e.Grounding == nil || e.Grounding.Mode != GroundingModeUnknown {
			continue
		}
		resolved := sp.finalizeScanGroundingLocked(e, scan, job.snap.askedAt, job.snap.turnTriggers, "", e.Topic)
		if resolved != nil && resolved.Mode == GroundingModeUnknown {
			continue
		}
		e.Grounding = resolved
		sp.persistEntryMutationLocked(e)
		changed = true
		updated = append(updated, struct {
			id string
			g  *EntryGrounding
		}{id: eid, g: cloneEntryGrounding(resolved)})
	}
	if changed {
		sp.changedLocked()
	}
	hasDB := sp.db != nil
	sp.mu.Unlock()

	if changed && hasDB {
		sp.flush()
	}
	if job.hook != nil {
		for _, u := range updated {
			job.hook(u.id, u.g)
		}
	}
}

// ---------------------------------------------------------------- tool classifier

var groundingIgnoredTools = map[string]bool{
	"todowrite":        true,
	"todo_write":       true,
	"todoread":         true,
	"todo_read":        true,
	"update_steps":     true,
	"updatesteps":      true,
	"update_plan":      true,
	"updateplan":       true,
	"ask_question":     true,
	"askuserquestion":  true,
	"enterplanmode":    true,
	"exitplanmode":     true,
	"define_subagent":  true,
	"manage_subagents": true,
	"manage_task":      true,
	"schedule":         true,
	"sleep":            true,
	"send_message":     true,
}

var groundingShellTools = map[string]bool{
	"bash":               true,
	"run_command":        true,
	"local_shell_call":   true,
	"exec_command":       true,
	"shell":              true,
	"shell_command":      true,
	"terminal.exec":      true,
	"execute":            true,
	"command_status":     true,
	"send_command_input": true,
}

var groundingFileToolKind = map[string]string{
	"read":                       "read",
	"read_file":                  "read",
	"view_file":                  "read",
	"view_file_outline":          "read",
	"view_code_item":             "read",
	"list_dir":                   "read",
	"fs.read":                    "read",
	"edit":                       "edit",
	"edit_file":                  "edit",
	"multiedit":                  "edit",
	"multi_edit":                 "edit",
	"write":                      "edit",
	"write_file":                 "edit",
	"write_to_file":              "edit",
	"replace_file_content":       "edit",
	"multi_replace_file_content": "edit",
	"apply_patch":                "edit",
	"notebookedit":               "edit",
	"fs.patch":                   "edit",
	"fs.write":                   "edit",
	"grep":                       "search",
	"grep_search":                "search",
	"glob":                       "search",
	"find_by_name":               "search",
	"workspace.search":           "search",
	"ripgrep":                    "search",
	"rg":                         "search",
	"search":                     "search",
}

var groundingWebTools = map[string]bool{
	"search_web":       true,
	"websearch":        true,
	"webfetch":         true,
	"read_url_content": true,
	"fetch":            true,
}

var groundingSubagentTools = map[string]bool{
	"invoke_subagent": true,
	"agent":           true,
	"task":            true,
	"spawn_agent":     true,
	"swarm":           true,
}

var groundingMemoryOnlyTools = map[string]bool{
	"memory_read":   true,
	"read_memory":   true,
	"memory_write":  true,
	"write_memory":  true,
	"save_memory":   true,
	"memory_search": true,
	"search_memory": true,
	"list_memory":   true,
}

func normalizeGroundingToolName(name string) string {
	low := strings.ToLower(strings.TrimSpace(name))
	for _, pfx := range []string{"default_api:", "functions.", "tools.", "tool:"} {
		low = strings.TrimPrefix(low, pfx)
	}
	return low
}

// classifyRouterToolCall is the table-driven anti-false-positive classifier for
// Router transcript tool calls across Claude, Codex, Antigravity, and ACP.
func classifyRouterToolCall(m *Message) routerToolClassification {
	if m == nil || m.Kind != "tool" {
		return routerToolClassification{Class: routerToolIgnore}
	}
	status := strings.ToLower(strings.TrimSpace(m.Status))
	if m.Error || status == "error" || status == "failed" || status == "canceled" {
		return routerToolClassification{Class: routerToolIgnore}
	}
	low := normalizeGroundingToolName(m.Name)
	if groundingIgnoredTools[low] || isPlanToolName(low) {
		return routerToolClassification{Class: routerToolIgnore}
	}
	if groundingMemoryOnlyTools[low] {
		return routerToolClassification{Class: routerToolMemory, HasMemory: true}
	}
	if groundingShellTools[low] || m.Category == "command" {
		return classifyShellToolMessage(m)
	}
	if groundingWebTools[low] || m.Category == "web" {
		sum := sanitizeGroundingSummary(firstNonEmpty(m.Input, m.Summary, m.Name))
		return routerToolClassification{
			Class:    routerToolLiveCheck,
			HasLive:  true,
			Evidence: appendGroundingEvidence(nil, GroundingEvidence{Kind: "web", Summary: sum}),
		}
	}
	if groundingSubagentTools[low] || m.Category == "subagent" || m.Subagent != nil {
		sum := sanitizeGroundingSummary(firstNonEmpty(m.Input, m.Summary, m.Name))
		return routerToolClassification{
			Class:    routerToolLiveCheck,
			HasLive:  true,
			Evidence: appendGroundingEvidence(nil, GroundingEvidence{Kind: "subagent", Summary: sum}),
		}
	}
	if kind, ok := groundingFileToolKind[low]; ok || m.Category == "read" || m.Category == "edit" || m.Category == "search" {
		if kind == "" {
			kind = m.Category
		}
		paths := extractToolFilePaths(m, kind)
		if len(paths) > 0 && allMemoryOrInstructionPaths(paths) {
			return routerToolClassification{Class: routerToolMemory, HasMemory: true}
		}
		target := firstNonEmpty(m.Input, m.Summary, m.Name)
		if len(paths) > 0 && kind != "search" {
			target = paths[0]
		}
		sum := sanitizeGroundingSummary(target)
		return routerToolClassification{
			Class:    routerToolLiveCheck,
			HasLive:  true,
			Evidence: appendGroundingEvidence(nil, GroundingEvidence{Kind: kind, Summary: sum}),
		}
	}
	// Unknown external / MCP tool (not excluded above): counts as live check.
	sum := sanitizeGroundingSummary(joinNonEmpty(" ", strings.TrimSpace(m.Name), firstNonEmpty(m.Input, m.Summary)))
	return routerToolClassification{
		Class:    routerToolLiveCheck,
		HasLive:  true,
		Evidence: appendGroundingEvidence(nil, GroundingEvidence{Kind: "tool", Summary: sum}),
	}
}

func extractShellCommandText(m *Message) string {
	if m == nil {
		return ""
	}
	if d := strings.TrimSpace(m.Detail); d != "" {
		if strings.HasPrefix(d, "{") {
			var obj map[string]any
			if json.Unmarshal([]byte(d), &obj) == nil {
				if cmd := argString(obj, "command", "cmd", "CommandLine"); cmd != "" {
					return cmd
				}
			}
		} else {
			return d
		}
	}
	return strings.TrimSpace(firstNonEmpty(m.Input, m.Summary))
}

func classifyShellToolMessage(m *Message) routerToolClassification {
	raw := extractShellCommandText(m)
	if raw == "" {
		return routerToolClassification{Class: routerToolIgnore}
	}
	stripped := stripShellHeredocs(raw)
	stmts := splitShellStatements(stripped)
	var agg routerToolClassification
	for _, stmt := range stmts {
		stages := splitShellPipeline(stmt)
		res := classifyShellPipeline(stages)
		if res.HasLive {
			agg.HasLive = true
		}
		if res.HasMemory {
			agg.HasMemory = true
		}
		if res.HasDispatch {
			agg.HasDispatch = true
		}
		if res.HasAdmin {
			agg.HasAdmin = true
		}
		for _, ev := range res.Evidence {
			agg.Evidence = appendGroundingEvidence(agg.Evidence, ev)
		}
		if agg.Class == routerToolIgnore && res.Class != routerToolIgnore {
			agg.Class = res.Class
		}
	}
	switch {
	case agg.HasLive:
		agg.Class = routerToolLiveCheck
	case agg.HasDispatch:
		agg.Class = routerToolDispatch
	case agg.HasAdmin:
		agg.Class = routerToolAdmin
	case agg.HasMemory:
		agg.Class = routerToolMemory
	}
	return agg
}

var (
	shellHeredocStartRe = regexp.MustCompile(`<<-?\s*(?:'([^']+)'|"([^"]+)"|\\?([A-Za-z0-9_.-]+))`)
	collieEntryRefRe    = regexp.MustCompile(`^#?[te]\d+$`)
)

// stripShellHeredocs removes heredoc body lines while preserving the header
// command line so reply prose inside `collie reply <<'EOF' ... EOF` is never
// mistaken for shell commands.
func stripShellHeredocs(cmd string) string {
	norm := strings.ReplaceAll(cmd, "\r\n", "\n")
	if !strings.Contains(norm, "<<") {
		return norm
	}
	lines := strings.Split(norm, "\n")
	out := make([]string, 0, len(lines))
	var pendingDelims []string
	for _, line := range lines {
		if len(pendingDelims) > 0 {
			if strings.TrimLeft(line, "\t ") == pendingDelims[0] {
				pendingDelims = pendingDelims[1:]
			}
			continue
		}
		out = append(out, line)
		for _, m := range shellHeredocStartRe.FindAllStringSubmatch(line, -1) {
			delim := firstNonEmpty(m[1], m[2], m[3])
			if delim != "" {
				pendingDelims = append(pendingDelims, delim)
			}
		}
	}
	return strings.Join(out, "\n")
}

// splitShellStatements splits a shell command on top-level &&, ||, ;, and \n
// outside quotes and subshell/group parentheses.
func splitShellStatements(cmd string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	parenDepth := 0
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		if quote != 0 {
			cur.WriteByte(c)
			if c == '\\' && quote == '"' && i+1 < len(cmd) {
				i++
				cur.WriteByte(cmd[i])
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\\' && i+1 < len(cmd) {
			cur.WriteByte(c)
			i++
			cur.WriteByte(cmd[i])
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			cur.WriteByte(c)
			continue
		}
		if c == '(' {
			parenDepth++
			cur.WriteByte(c)
			continue
		}
		if c == ')' && parenDepth > 0 {
			parenDepth--
			cur.WriteByte(c)
			continue
		}
		if parenDepth == 0 {
			if c == ';' || c == '\n' {
				flush()
				continue
			}
			if (c == '&' && i+1 < len(cmd) && cmd[i+1] == '&') ||
				(c == '|' && i+1 < len(cmd) && cmd[i+1] == '|') {
				flush()
				i++
				continue
			}
		}
		cur.WriteByte(c)
	}
	flush()
	return out
}

// splitShellPipeline splits one statement on top-level single '|' characters.
func splitShellPipeline(stmt string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	parenDepth := 0
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			out = append(out, s)
		}
		cur.Reset()
	}
	for i := 0; i < len(stmt); i++ {
		c := stmt[i]
		if quote != 0 {
			cur.WriteByte(c)
			if c == '\\' && quote == '"' && i+1 < len(stmt) {
				i++
				cur.WriteByte(stmt[i])
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\\' && i+1 < len(stmt) {
			cur.WriteByte(c)
			i++
			cur.WriteByte(stmt[i])
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			cur.WriteByte(c)
			continue
		}
		if c == '(' {
			parenDepth++
			cur.WriteByte(c)
			continue
		}
		if c == ')' && parenDepth > 0 {
			parenDepth--
			cur.WriteByte(c)
			continue
		}
		if parenDepth == 0 && c == '|' {
			flush()
			continue
		}
		cur.WriteByte(c)
	}
	flush()
	return out
}

var purePipeFilterBins = map[string]bool{
	"head": true, "tail": true, "grep": true, "egrep": true, "fgrep": true, "rg": true,
	"sed": true, "awk": true, "cut": true, "tr": true, "sort": true, "uniq": true,
	"wc": true, "jq": true, "yq": true, "cat": true, "nl": true, "fmt": true,
	"column": true, "fold": true, "rev": true, "less": true, "more": true,
}

func classifyShellPipeline(stages []string) routerToolClassification {
	if len(stages) == 0 {
		return routerToolClassification{Class: routerToolIgnore}
	}
	// Common Collie plumbing: `printf ... | collie reply` / `cat <<EOF | collie reply`.
	if len(stages) >= 2 {
		lastBin, lastArgs := parseShellCommandHead(stages[len(stages)-1])
		if lastBin == "collie" && len(lastArgs) > 0 {
			sub := strings.ToLower(lastArgs[0])
			if sub == "reply" || sub == "react" || sub == "send" || sub == "spawn" {
				allPlumbing := true
				for _, st := range stages[:len(stages)-1] {
					b, a, redirs := parseShellStageFull(st)
					if len(redirs) > 0 {
						allPlumbing = false
						break
					}
					if b == "echo" || b == "printf" || (b == "cat" && len(nonFlagArgs(a)) == 0) {
						continue
					}
					allPlumbing = false
					break
				}
				if allPlumbing {
					if sub == "send" || sub == "spawn" {
						return routerToolClassification{Class: routerToolDispatch, HasDispatch: true}
					}
					return routerToolClassification{Class: routerToolIgnore}
				}
			}
		}
	}

	first := classifyShellStage(stages[0], false)
	if len(stages) == 1 {
		return first
	}
	agg := first
	for _, st := range stages[1:] {
		bin, args, redirs := parseShellStageFull(st)
		if !first.HasLive && purePipeFilterBins[bin] && len(redirs) == 0 && !filterHasNonMemoryFileArg(bin, args) {
			continue
		}
		next := classifyShellStage(st, true)
		if next.HasLive {
			agg.HasLive = true
		}
		if next.HasMemory {
			agg.HasMemory = true
		}
		if next.HasDispatch {
			agg.HasDispatch = true
		}
		if next.HasAdmin {
			agg.HasAdmin = true
		}
		for _, ev := range next.Evidence {
			agg.Evidence = appendGroundingEvidence(agg.Evidence, ev)
		}
	}
	switch {
	case agg.HasLive:
		agg.Class = routerToolLiveCheck
	case agg.HasDispatch:
		agg.Class = routerToolDispatch
	case agg.HasAdmin:
		agg.Class = routerToolAdmin
	case agg.HasMemory:
		agg.Class = routerToolMemory
	}
	return agg
}

func filterHasNonMemoryFileArg(bin string, args []string) bool {
	if bin == "cat" || bin == "head" || bin == "tail" || bin == "wc" || bin == "sort" || bin == "uniq" || bin == "nl" || bin == "cut" || bin == "tr" {
		files := extractSimpleFileArgs(bin, args)
		return len(files) > 0 && !allMemoryOrInstructionPaths(files)
	}
	return false
}

var shellNoopBuiltins = map[string]bool{
	"cd": true, "pushd": true, "popd": true, "export": true, "unset": true,
	"set": true, "shopt": true, "true": true, "false": true, ":": true,
	"sleep": true, "wait": true, "hash": true, "alias": true, "unalias": true,
}

var shellFileInspectBins = map[string]bool{
	"cat": true, "head": true, "tail": true, "less": true, "more": true,
	"nl": true, "wc": true, "sed": true, "awk": true, "grep": true,
	"egrep": true, "fgrep": true, "rg": true, "ag": true, "ls": true,
	"ll": true, "find": true, "fd": true, "stat": true, "file": true,
	"tee": true, "touch": true, "mkdir": true, "rm": true, "cp": true,
	"mv": true, "bat": true, "tree": true,
}

func classifyShellStage(stage string, inPipeline bool) routerToolClassification {
	bin, args, redirs := parseShellStageFull(stage)
	if bin == "" {
		return routerToolClassification{Class: routerToolIgnore}
	}
	if shellNoopBuiltins[bin] {
		return routerToolClassification{Class: routerToolIgnore}
	}
	if bin == "echo" || bin == "printf" {
		if len(redirs) == 0 {
			return routerToolClassification{Class: routerToolIgnore}
		}
		if allMemoryOrInstructionPaths(redirs) {
			return routerToolClassification{Class: routerToolMemory, HasMemory: true}
		}
		return routerToolClassification{
			Class:    routerToolLiveCheck,
			HasLive:  true,
			Evidence: appendGroundingEvidence(nil, GroundingEvidence{Kind: "command", Summary: sanitizeGroundingSummary(stage)}),
		}
	}
	if bin == "collie" {
		return classifyCollieSubcommand(args, stage)
	}
	if (bin == "sh" || bin == "bash" || bin == "zsh") && len(args) >= 2 && (args[0] == "-c" || args[0] == "-lc") {
		return classifyShellToolMessage(&Message{Kind: "tool", Name: bin, Input: args[1]})
	}
	if shellFileInspectBins[bin] {
		paths := extractShellCommandPaths(bin, args, redirs)
		if len(paths) > 0 && allMemoryOrInstructionPaths(paths) {
			return routerToolClassification{Class: routerToolMemory, HasMemory: true}
		}
		if len(paths) == 0 && (bin == "cat" || bin == "head" || bin == "tail" || bin == "wc" || bin == "tee") {
			if inPipeline {
				return routerToolClassification{Class: routerToolIgnore}
			}
			// Bare cat/head/tail/wc/tee with no files (e.g. heredoc to stdout).
			return routerToolClassification{Class: routerToolIgnore}
		}
		return routerToolClassification{
			Class:    routerToolLiveCheck,
			HasLive:  true,
			Evidence: appendGroundingEvidence(nil, GroundingEvidence{Kind: "command", Summary: sanitizeGroundingSummary(stage)}),
		}
	}
	return routerToolClassification{
		Class:    routerToolLiveCheck,
		HasLive:  true,
		Evidence: appendGroundingEvidence(nil, GroundingEvidence{Kind: "command", Summary: sanitizeGroundingSummary(stage)}),
	}
}

func classifyCollieSubcommand(args []string, rawStage string) routerToolClassification {
	sub := ""
	subIdx := -1
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			sub = strings.ToLower(a)
			subIdx = i
			break
		}
	}
	if sub == "" {
		return routerToolClassification{Class: routerToolGlue}
	}
	rest := args[subIdx+1:]
	switch sub {
	case "reply", "react":
		return routerToolClassification{Class: routerToolIgnore}
	case "memory", "search":
		return routerToolClassification{Class: routerToolMemory, HasMemory: true}
	case "spawn", "send":
		return routerToolClassification{Class: routerToolDispatch, HasDispatch: true}
	case "timer", "stop", "subscribe", "unsubscribe", "answer", "pause", "resume", "pin", "unpin", "cancel", "delete":
		return routerToolClassification{Class: routerToolAdmin, HasAdmin: true}
	case "list", "ls", "version", "help", "whoami":
		return routerToolClassification{Class: routerToolGlue}
	case "show":
		return classifyCollieShow(rest, rawStage)
	default:
		return routerToolClassification{
			Class:    routerToolLiveCheck,
			HasLive:  true,
			Evidence: appendGroundingEvidence(nil, GroundingEvidence{Kind: "command", Summary: sanitizeGroundingSummary(rawStage)}),
		}
	}
}

func classifyCollieShow(args []string, rawStage string) routerToolClassification {
	hasScreen := false
	target := ""
	valueFlags := map[string]bool{
		"-n": true, "--lines": true, "-lines": true, "--tail": true, "-tail": true,
		"--limit": true, "-limit": true, "--format": true, "-format": true,
		"--since": true, "--until": true,
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		low := strings.ToLower(a)
		if low == "--screen" || low == "-screen" {
			hasScreen = true
			continue
		}
		if strings.HasPrefix(low, "--screen=") || strings.HasPrefix(low, "-screen=") {
			hasScreen = true
			if val := strings.TrimSpace(a[strings.IndexByte(a, '=')+1:]); val != "" && val != "true" && val != "1" && target == "" {
				target = val
			}
			continue
		}
		if valueFlags[low] {
			i++ // skip flag value
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		if target == "" {
			target = a
		}
	}
	if hasScreen {
		wk := target
		if collieEntryRefRe.MatchString(strings.ToLower(wk)) {
			wk = ""
		}
		return routerToolClassification{
			Class:   routerToolLiveCheck,
			HasLive: true,
			Evidence: appendGroundingEvidence(nil, GroundingEvidence{
				Kind:    "screen",
				Summary: sanitizeGroundingSummary(rawStage),
				Worker:  wk,
			}),
		}
	}
	if target == "" {
		return routerToolClassification{Class: routerToolGlue}
	}
	if collieEntryRefRe.MatchString(strings.ToLower(target)) {
		return routerToolClassification{Class: routerToolMemory, HasMemory: true}
	}
	return routerToolClassification{
		Class:   routerToolLiveCheck,
		HasLive: true,
		Evidence: appendGroundingEvidence(nil, GroundingEvidence{
			Kind:    "worker",
			Summary: sanitizeGroundingSummary(rawStage),
			Worker:  target,
		}),
	}
}

func parseShellCommandHead(stage string) (string, []string) {
	bin, args, _ := parseShellStageFull(stage)
	return bin, args
}

func parseShellStageFull(stage string) (bin string, args []string, redirs []string) {
	toks := splitShellTokens(stage)
	if len(toks) == 0 {
		return "", nil, nil
	}
	cleaned := make([]string, 0, len(toks))
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		// Handle redirection tokens: >, >>, <, 2>, &>, 1>, etc.
		if isRedirOp(t) {
			if i+1 < len(toks) {
				target := toks[i+1]
				if !strings.HasPrefix(target, "&") && target != "/dev/null" {
					redirs = append(redirs, target)
				}
				i++
			}
			continue
		}
		if op, target, ok := splitAttachedRedir(t); ok {
			_ = op
			if target != "" && !strings.HasPrefix(target, "&") && target != "/dev/null" {
				redirs = append(redirs, target)
			}
			continue
		}
		cleaned = append(cleaned, t)
	}
	i := 0
	for i < len(cleaned) {
		t := cleaned[i]
		if isEnvAssignToken(t) {
			i++
			continue
		}
		b := strings.ToLower(path.Base(strings.ReplaceAll(t, "\\", "/")))
		if b == "env" {
			i++
			for i < len(cleaned) {
				nt := cleaned[i]
				if nt == "-u" || nt == "-C" || nt == "--unset" {
					i += 2
					continue
				}
				if strings.HasPrefix(nt, "-") || isEnvAssignToken(nt) {
					i++
					continue
				}
				break
			}
			continue
		}
		if b == "command" || b == "exec" || b == "nohup" || b == "time" {
			i++
			for i < len(cleaned) && strings.HasPrefix(cleaned[i], "-") {
				i++
			}
			continue
		}
		if b == "timeout" {
			i++
			for i < len(cleaned) && strings.HasPrefix(cleaned[i], "-") {
				if cleaned[i] == "-s" || cleaned[i] == "-k" || cleaned[i] == "--signal" || cleaned[i] == "--kill-after" {
					i += 2
				} else {
					i++
				}
			}
			if i < len(cleaned) {
				i++ // skip duration argument
			}
			continue
		}
		return b, cleaned[i+1:], redirs
	}
	return "", nil, redirs
}

func splitShellTokens(s string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	inTok := false
	flush := func() {
		if inTok {
			out = append(out, cur.String())
			cur.Reset()
			inTok = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote == '"' && i+1 < len(s) {
				i++
				cur.WriteByte(s[i])
				continue
			}
			if c == quote {
				quote = 0
				continue
			}
			cur.WriteByte(c)
			continue
		}
		if c == '\\' && i+1 < len(s) {
			i++
			cur.WriteByte(s[i])
			inTok = true
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			inTok = true
			continue
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			flush()
			continue
		}
		cur.WriteByte(c)
		inTok = true
	}
	flush()
	return out
}

func isEnvAssignToken(t string) bool {
	eq := strings.IndexByte(t, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := t[i]
		ok := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_' || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			return false
		}
	}
	return true
}

func isRedirOp(t string) bool {
	switch t {
	case ">", ">>", "<", "1>", "1>>", "2>", "2>>", "&>", "&>>", ">|", "<<<":
		return true
	}
	return false
}

func splitAttachedRedir(t string) (op, target string, ok bool) {
	for _, pfx := range []string{"2>>", "1>>", "&>>", ">>", "2>", "1>", "&>", ">|", ">", "<"} {
		if strings.HasPrefix(t, pfx) && len(t) > len(pfx) {
			return pfx, t[len(pfx):], true
		}
	}
	return "", "", false
}

func nonFlagArgs(args []string) []string {
	var out []string
	afterDD := false
	for _, a := range args {
		if !afterDD && a == "--" {
			afterDD = true
			continue
		}
		if !afterDD && strings.HasPrefix(a, "-") && a != "-" {
			continue
		}
		out = append(out, a)
	}
	return out
}

func extractSimpleFileArgs(bin string, args []string) []string {
	valueFlags := map[string]bool{}
	switch bin {
	case "head", "tail":
		valueFlags = map[string]bool{"-n": true, "-c": true, "--lines": true, "--bytes": true}
	case "cut":
		valueFlags = map[string]bool{"-d": true, "-f": true, "-c": true, "-b": true}
	case "sort":
		valueFlags = map[string]bool{"-k": true, "-t": true, "-o": true}
	}
	var out []string
	afterDD := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !afterDD && a == "--" {
			afterDD = true
			continue
		}
		if !afterDD && valueFlags[a] {
			i++
			continue
		}
		if !afterDD && strings.HasPrefix(a, "-") {
			continue
		}
		out = append(out, a)
	}
	return out
}

func extractShellCommandPaths(bin string, args, redirs []string) []string {
	var paths []string
	paths = append(paths, redirs...)
	switch bin {
	case "grep", "egrep", "fgrep", "rg", "ag":
		hasExplicitPattern := false
		valFlags := map[string]bool{
			"-e": true, "-f": true, "-m": true, "-A": true, "-B": true, "-C": true,
			"-g": true, "-t": true, "-T": true, "--glob": true, "--type": true,
			"--max-count": true, "--regexp": true, "--file": true,
		}
		var pos []string
		afterDD := false
		for i := 0; i < len(args); i++ {
			a := args[i]
			if !afterDD && a == "--" {
				afterDD = true
				continue
			}
			if !afterDD && valFlags[a] {
				if a == "-e" || a == "--regexp" || a == "-f" || a == "--file" {
					hasExplicitPattern = true
				}
				i++
				continue
			}
			if !afterDD && strings.HasPrefix(a, "-") {
				continue
			}
			pos = append(pos, a)
		}
		if hasExplicitPattern {
			paths = append(paths, pos...)
		} else if len(pos) > 1 {
			paths = append(paths, pos[1:]...)
		}
	case "sed", "awk":
		hasScriptFlag := false
		var pos []string
		afterDD := false
		for i := 0; i < len(args); i++ {
			a := args[i]
			if !afterDD && a == "--" {
				afterDD = true
				continue
			}
			if !afterDD && (a == "-e" || a == "-f" || a == "-F" || a == "-v" || a == "-i") {
				if a == "-e" || a == "-f" {
					hasScriptFlag = true
				}
				if a != "-i" {
					i++
				}
				continue
			}
			if !afterDD && strings.HasPrefix(a, "-") {
				continue
			}
			pos = append(pos, a)
		}
		if hasScriptFlag {
			paths = append(paths, pos...)
		} else if len(pos) > 1 {
			paths = append(paths, pos[1:]...)
		}
	case "find":
		for _, a := range args {
			if strings.HasPrefix(a, "-") || a == "(" || a == "!" {
				break
			}
			paths = append(paths, a)
		}
	case "head", "tail", "cut", "sort":
		paths = append(paths, extractSimpleFileArgs(bin, args)...)
	default:
		paths = append(paths, nonFlagArgs(args)...)
	}
	return paths
}

// isMemoryOrInstructionPath identifies Router memory files (memory/...) and
// agent instruction files (ROUTER.md, CLAUDE.md, AGENTS.md, GEMINI.md) so
// reading/writing them never triggers a false-positive "Checked tools" hint.
func isMemoryOrInstructionPath(raw string) bool {
	p := strings.TrimSpace(raw)
	p = strings.Trim(p, "\"'`(),:")
	if p == "" {
		return false
	}
	p = strings.ReplaceAll(p, "\\", "/")
	// Strip line-range suffixes like path/to/file.md:10-20 or #L10.
	if idx := strings.IndexByte(p, '#'); idx > 0 {
		p = p[:idx]
	}
	if idx := strings.LastIndexByte(p, ':'); idx > 1 {
		if suffix := p[idx+1:]; suffix != "" && allDigitsOrDash(suffix) {
			p = p[:idx]
		}
	}
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return false
	}
	base := strings.ToLower(path.Base(p))
	switch base {
	case "router.md", "claude.md", "agents.md", "gemini.md":
		return true
	}
	low := strings.ToLower(p)
	for _, seg := range strings.Split(low, "/") {
		if seg == "memory" {
			return true
		}
	}
	return false
}

func allDigitsOrDash(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || c == '-' || c == ',') {
			return false
		}
	}
	return true
}

func allMemoryOrInstructionPaths(paths []string) bool {
	if len(paths) == 0 {
		return false
	}
	for _, p := range paths {
		if !isMemoryOrInstructionPath(p) {
			return false
		}
	}
	return true
}

func extractToolFilePaths(m *Message, kind string) []string {
	if m == nil {
		return nil
	}
	var paths []string
	addPath := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	if kind == "search" {
		// Search tools store the pattern in Input and optional directory/path in Detail.
		if d := strings.TrimSpace(m.Detail); d != "" {
			if strings.HasPrefix(d, "{") {
				var obj map[string]any
				if json.Unmarshal([]byte(d), &obj) == nil {
					if p := argString(obj, "path", "Path", "SearchPath", "directory", "dir", "file_path"); p != "" {
						addPath(p)
					}
				}
			} else {
				for _, line := range strings.Split(d, "\n") {
					low := strings.ToLower(strings.TrimSpace(line))
					for _, pfx := range []string{"path:", "searchpath:", "directory:", "dir:", "file_path:"} {
						if strings.HasPrefix(low, pfx) {
							addPath(strings.TrimSpace(line[len(pfx):]))
						}
					}
				}
			}
		}
		if len(paths) == 0 {
			if inp := strings.TrimSpace(m.Input); inp != "" && (strings.Contains(inp, "/") || strings.Contains(inp, "\\") || strings.HasSuffix(strings.ToLower(inp), ".md")) {
				addPath(inp)
			}
		}
		return paths
	}
	// Read / Edit tools: check Input (which may be comma-separated for apply_patch) and Detail.
	inp := strings.TrimSpace(firstNonEmpty(m.Input, m.Summary))
	if inp != "" {
		if strings.EqualFold(normalizeGroundingToolName(m.Name), "apply_patch") && strings.Contains(inp, ",") {
			for _, part := range strings.Split(inp, ",") {
				addPath(part)
			}
		} else {
			addPath(inp)
		}
	}
	if len(paths) == 0 && strings.TrimSpace(m.Detail) != "" {
		if strings.HasPrefix(strings.TrimSpace(m.Detail), "{") {
			var obj map[string]any
			if json.Unmarshal([]byte(m.Detail), &obj) == nil {
				if p := argString(obj, "file_path", "path", "Path", "AbsolutePath", "TargetFile"); p != "" {
					addPath(p)
				}
			}
		}
	}
	return paths
}

// ---------------------------------------------------------------- evidence sanitization

var (
	groundingRedactAuthHdrRe   = regexp.MustCompile(`(?i)\b(Authorization\s*:\s*(?:(?:Bearer|Basic|Token)\s+)?)([^\s;"']+)`)
	groundingRedactBearerRe    = regexp.MustCompile(`(?i)\b(Bearer|Basic|Token)\s+[A-Za-z0-9._~+/=-]{4,}`)
	groundingRedactFlagValRe   = regexp.MustCompile(`(?i)(--?(?:token|api[-_]?key|secret|password|passwd|auth|cookie)(?:=|\s+))(?:"[^"]*"|'[^']*'|[^\s;&|]+)`)
	groundingRedactEnvSecretRe = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:KEY|TOKEN|SECRET|PASSWORD|PASSWD|AUTH|CREDENTIAL|COOKIE|PRIVATE)[A-Z0-9_]*)(=)(?:"[^"]*"|'[^']*'|[^\s;&|]+)`)
	groundingRedactURLQueryRe  = regexp.MustCompile(`(?i)([?&](?:token|access_token|api_key|apikey|key|secret|auth|sig|signature|password)=)([^&\s"'` + "`" + `]+)`)
	groundingRedactURLAuthRe   = regexp.MustCompile(`(https?://)([^/\s:@]+:[^/\s@]+@)`)
	groundingRedactKnownTokRe  = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{10,}|github_pat_[A-Za-z0-9_]{10,}|sk-[A-Za-z0-9_-]{12,}|xox[baprs]-[A-Za-z0-9-]{8,}|AKIA[0-9A-Z]{16}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{4,})\b`)
)

// sanitizeGroundingSummary strips control chars, masks credentials/tokens/keys,
// collapses whitespace to one line, and caps rune length to <= 60.
func sanitizeGroundingSummary(s string) string {
	s = strings.ToValidUTF8(s, "\ufffd")
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	s = groundingRedactAuthHdrRe.ReplaceAllString(s, "${1}[REDACTED]")
	s = groundingRedactBearerRe.ReplaceAllString(s, "$1 [REDACTED]")
	s = groundingRedactFlagValRe.ReplaceAllString(s, "${1}[REDACTED]")
	s = groundingRedactEnvSecretRe.ReplaceAllString(s, "${1}${2}[REDACTED]")
	s = groundingRedactURLQueryRe.ReplaceAllString(s, "${1}[REDACTED]")
	s = groundingRedactURLAuthRe.ReplaceAllString(s, "${1}[REDACTED]@")
	s = groundingRedactKnownTokRe.ReplaceAllString(s, "[REDACTED]")
	return clipGroundingRunes(s, maxGroundingSummaryRunes)
}

func clipGroundingRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	n := 0
	for i := range s {
		if n == maxRunes-1 {
			return strings.TrimSpace(s[:i]) + "…"
		}
		n++
	}
	return s
}

func appendGroundingEvidence(dst []GroundingEvidence, ev GroundingEvidence) []GroundingEvidence {
	if len(dst) >= maxGroundingEvidence {
		return dst
	}
	ev.Kind = strings.TrimSpace(ev.Kind)
	if ev.Kind == "" {
		ev.Kind = "tool"
	}
	ev.Summary = sanitizeGroundingSummary(ev.Summary)
	ev.Worker = strings.TrimSpace(ev.Worker)
	if ev.Summary == "" {
		return dst
	}
	for _, cur := range dst {
		if cur.Kind == ev.Kind && cur.Summary == ev.Summary && cur.Worker == ev.Worker {
			return dst
		}
	}
	return append(dst, ev)
}
