package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------- trigger delivery & debounce

// isStandaloneCustomKind reports whether rawKind names a non-built-in
// standalone agent plugin (e.g. a derived custom TUI plugin with detect_as="codex").
func isStandaloneCustomKind(rawKind string) bool {
	k := strings.ToLower(strings.TrimSpace(rawKind))
	if k == "" {
		return false
	}
	_, builtin := kinds[k]
	return !builtin
}

// isCustomCodexTargetLocked reports whether target (router or worker) runs
// Codex through a custom TUI plugin or built-in engine command override rather
// than Herdr's native `agent.start --kind codex` path. Caller holds sp.mu.
func (sp *Super) isCustomCodexTargetLocked(target string, a liveAgent) (custom bool, needLocalOverrideCheck bool) {
	if sp == nil {
		return false, false
	}
	if sp.s != nil && sp.s.isCustomCommandPane(a.Pane) {
		return true, false
	}
	if target == routerName {
		rk := strings.ToLower(strings.TrimSpace(sp.effectiveRouterSettingsLocked().RouterKind))
		if isStandaloneCustomKind(rk) {
			return true, false
		}
		if kinds[rk] == "codex" {
			if ov, ok := sp.st.Settings.EngineOverrides["codex"]; ok && strings.TrimSpace(ov.Command) != "" {
				return true, false
			}
			return false, true
		}
		return false, false
	}
	if w := sp.st.Workers[target]; w != nil {
		if sp.s != nil && sp.s.isCustomCommandPane(w.PaneID) {
			return true, false
		}
		if isStandaloneCustomKind(w.Kind) {
			return true, false
		}
		if kinds[strings.ToLower(strings.TrimSpace(w.Kind))] == "codex" {
			if ov, ok := sp.st.Settings.EngineOverrides["codex"]; ok && strings.TrimSpace(ov.Command) != "" {
				return true, false
			}
			if w.Machine == "" && machineOf(firstNonEmpty(a.Pane, w.PaneID)) == "" {
				return false, true
			}
		}
	}
	return false, false
}

func (sp *Super) isCustomCodexTarget(target string, a liveAgent) bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	custom, checkLocal := sp.isCustomCodexTargetLocked(target, a)
	sp.mu.Unlock()
	if custom {
		return true
	}
	if checkLocal && sp.s != nil && sp.s.localBuiltinOverridePlugin("codex") != nil {
		return true
	}
	return false
}

// agentReadyForAckLocked reports whether a live agent pane is ready for
// post-delivery consumption ACK verification. Caller holds sp.mu.
func (sp *Super) agentReadyForAckLocked(target string, a liveAgent) bool {
	if a.Kind == "" || a.Status == "blocked" || a.LaunchPending {
		return false
	}
	if a.Ready {
		return true
	}
	if a.Status == "unknown" || a.Status == "starting" || a.Status == "" {
		return false
	}
	if a.Kind != "codex" {
		return true
	}
	if a.Status == "done" {
		return true
	}
	custom, checkLocal := sp.isCustomCodexTargetLocked(target, a)
	if custom {
		return true
	}
	if checkLocal && sp.s != nil && sp.s.localBuiltinOverridePlugin("codex") != nil {
		return true
	}
	return false
}

// agentReadyForDelivery reports whether a live agent pane can safely receive a
// queued prompt on this tick. For custom Codex TUI plugins / overrides launched
// via shell input (HERDR_AGENT=codex), Herdr reports launch_pending=false and
// agent_status=idle|done with interactive_ready=false; once the detection
// screen is verified free of dialogs, auth walls, and boot banners, delivery
// proceeds reliably without stalling on interactive_ready.
func (sp *Super) agentReadyForDelivery(ctx context.Context, target string, a liveAgent) bool {
	if a.Kind == "" || a.Status == "blocked" || a.LaunchPending {
		return false
	}
	if a.Ready {
		return true
	}
	if a.Status == "unknown" || a.Status == "starting" || a.Status == "" {
		return false
	}
	if a.Kind != "codex" {
		return true
	}
	isCustom := sp.isCustomCodexTarget(target, a)
	if isCustom && sp.s != nil && sp.s.herdr != nil && a.Pane != "" {
		sp.s.herdr.MarkCustomCommand(a.Pane)
	}
	if isCustom && a.Status == "working" {
		return true
	}
	if target != routerName && a.Status == "working" {
		if _, stale := sp.workerStalePane(target); stale {
			return true
		}
	}
	if a.Status != "idle" && a.Status != "done" {
		return false
	}
	// Check live detection screen when Herdr leaves interactive_ready=false so
	// we never paste into a trust/approval dialog, auth wall, or booting TUI.
	var screen string
	var hasScreen bool
	if a.Pane != "" && sp.s != nil && sp.s.herdr != nil {
		rctx, rcancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		rr, rerr := sp.s.herdr.Read(rctx, a.Pane, "detection", "text", 0)
		rcancel()
		if rerr == nil && strings.TrimSpace(rr.Text) != "" {
			screen = rr.Text
			hasScreen = true
		}
	}
	if hasScreen {
		if screenAsks(screen) {
			return false
		}
		var authOpts cliAuthDetectOptions
		if target == routerName {
			authOpts = sp.routerAuthDetectOptions()
		} else {
			sp.mu.Lock()
			w := sp.st.Workers[target]
			sp.mu.Unlock()
			authOpts = sp.workerAuthDetectOptions(w)
		}
		if _, isAuth := detectCLIAuthWallEx(screen, authOpts); isAuth {
			return false
		}
		if screenLooksCodexBooting(screen) {
			return false
		}
	}
	if isCustom || a.Status == "done" {
		return true
	}
	// Native built-in Codex still in "idle" with interactive_ready=false:
	// require positive screen confirmation of the live interactive composer.
	return hasScreen && screenLooksCodexReady(screen)
}

// fromHuman keeps what the human said in the chat.
func fromHuman(list []*Trigger) []*Trigger {
	var out []*Trigger
	for _, t := range list {
		if t != nil && t.Source == "chat" {
			out = append(out, t)
		}
	}
	return out
}

const (
	routerTriggerPrioHumanMain  = 0
	routerTriggerPrioHumanOther = 1
	routerTriggerPrioNormal     = 2
	routerTriggerPrioLow        = 3

	routerLowPrioDeferMaxAge = 3 * time.Minute
	maxDeliverBatchSize      = 20

	// Dual-track & typing-aware router coalescing windows:
	// - Option picks: 0ms immediate dispatch
	// - Web human: ~1s quiet window, auto-extended while typing/uploading (cap 7s)
	// - External channel human (Feishu, bridges): 1.8s quiet window (cap 4.5s)
	// - Non-human events (worker/timer/watchdog/peer/webhook): 3.5s quiet window (cap 6s)
	routerDebounceBackground       = 3500 * time.Millisecond
	routerDebounceBackgroundMax    = 6 * time.Second
	routerDebounceExternalHuman    = 1800 * time.Millisecond
	routerDebounceExternalHumanMax = 4500 * time.Millisecond
	routerDebounceWebHuman         = 1000 * time.Millisecond
	routerDebounceWebHumanMax      = 7 * time.Second
	routerTypingTTL                = 2200 * time.Millisecond
)

type routerDeliveryTrack int

const (
	routerTrackOptionPick routerDeliveryTrack = iota
	routerTrackWebHuman
	routerTrackExternalHuman
	routerTrackBackground
)

func routerTriggerTrack(t *Trigger) routerDeliveryTrack {
	if t == nil || t.Source != "chat" {
		return routerTrackBackground
	}
	if t.Immediate || strings.HasPrefix(t.Text, "[The human picked option \"") {
		return routerTrackOptionPick
	}
	if t.Channel != "" || cleanSourceLabel(t.SourceLabel) != "" || (t.From != "" && t.From != "you" && t.From != "human") {
		return routerTrackExternalHuman
	}
	return routerTrackWebHuman
}

// routerDeliveryWait returns how long the router should hold a queued batch to
// coalesce bursts before waking up, or 0 when ready to deliver immediately.
func routerDeliveryWait(list []*Trigger, typingUntil, now time.Time) time.Duration {
	if len(list) == 0 {
		return 0
	}
	var (
		hasWeb, hasExt, hasBg bool
		webFirst, webLast     time.Time
		extFirst, extLast     time.Time
		bgFirst, bgLast       time.Time
	)
	updateBounds := func(ts time.Time, has *bool, first, last *time.Time) {
		if ts.IsZero() {
			return
		}
		if !*has {
			*has = true
			*first, *last = ts, ts
			return
		}
		if ts.Before(*first) {
			*first = ts
		}
		if ts.After(*last) {
			*last = ts
		}
	}
	for _, t := range list {
		if t == nil {
			continue
		}
		switch routerTriggerTrack(t) {
		case routerTrackOptionPick:
			return 0
		case routerTrackWebHuman:
			updateBounds(t.At, &hasWeb, &webFirst, &webLast)
		case routerTrackExternalHuman:
			updateBounds(t.At, &hasExt, &extFirst, &extLast)
		default:
			updateBounds(t.At, &hasBg, &bgFirst, &bgLast)
		}
	}
	windowWait := func(first, last time.Time, quiet, maxWait time.Duration, activeUntil time.Time) time.Duration {
		capAt := first.Add(maxWait)
		if !now.Before(capAt) {
			return 0
		}
		due := last.Add(quiet)
		if !activeUntil.IsZero() && activeUntil.After(due) {
			due = activeUntil
		}
		if due.After(capAt) {
			due = capAt
		}
		if !now.Before(due) {
			return 0
		}
		return due.Sub(now)
	}
	if hasWeb || hasExt {
		best := time.Duration(-1)
		if hasWeb {
			best = windowWait(webFirst, webLast, routerDebounceWebHuman, routerDebounceWebHumanMax, typingUntil)
		}
		if hasExt {
			w := windowWait(extFirst, extLast, routerDebounceExternalHuman, routerDebounceExternalHumanMax, time.Time{})
			if best < 0 || w < best {
				best = w
			}
		}
		if best < 0 {
			return 0
		}
		return best
	}
	if hasBg {
		return windowWait(bgFirst, bgLast, routerDebounceBackground, routerDebounceBackgroundMax, time.Time{})
	}
	return 0
}

func (sp *Super) routerDebounceRemaining(list []*Trigger, now time.Time) time.Duration {
	if sp == nil || len(list) == 0 {
		return 0
	}
	sp.mu.Lock()
	disabled := sp.routerDebounceDisabled
	typingUntil := sp.webTypingUntil
	sp.mu.Unlock()
	if disabled {
		return 0
	}
	return routerDeliveryWait(list, typingUntil, now)
}

func (sp *Super) wakeRouterLoop() {
	if sp == nil || sp.routerWakeCh == nil {
		return
	}
	select {
	case sp.routerWakeCh <- struct{}{}:
	default:
	}
}

func (sp *Super) scheduleRouterDebounceWakeLocked(wait time.Duration, now time.Time) {
	if sp == nil || sp.routerWakeCh == nil || sp.routerDebounceDisabled {
		return
	}
	if wait <= 0 {
		sp.wakeRouterLoop()
		return
	}
	due := now.Add(wait)
	if sp.routerDebounceTimer != nil && !sp.routerDebounceDueAt.IsZero() && !due.Before(sp.routerDebounceDueAt) {
		return
	}
	if sp.routerDebounceTimer != nil {
		sp.routerDebounceTimer.Stop()
	}
	sp.routerDebounceDueAt = due
	sp.routerDebounceTimer = time.AfterFunc(wait, sp.wakeRouterLoop)
}

func (sp *Super) stopRouterDebounceTimer() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	if sp.routerDebounceTimer != nil {
		sp.routerDebounceTimer.Stop()
		sp.routerDebounceTimer = nil
	}
	if sp.chatDeleteHoldTimer != nil {
		sp.chatDeleteHoldTimer.Stop()
		sp.chatDeleteHoldTimer = nil
	}
	sp.routerDebounceDueAt = time.Time{}
	sp.mu.Unlock()
}

func (sp *Super) hasQueuedWebHumanLocked() bool {
	if sp == nil || sp.st == nil {
		return false
	}
	now := sp.now()
	for _, t := range sp.st.Triggers {
		if t != nil && t.Status == "queued" && routerTriggerTrack(t) == routerTrackWebHuman && !sp.isChatDeleteHeldLocked(t, now) {
			return true
		}
	}
	return false
}

// SetWebTyping updates the browser's active typing/uploading signal used to
// extend the Web human coalescing window (up to routerDebounceWebHumanMax).
// Clearing active while a Web human message is queued immediately pokes the
// router loop so dispatch happens without waiting for the next periodic tick.
func (sp *Super) SetWebTyping(active bool) {
	sp.setWebTypingAt(active, sp.now())
}

func (sp *Super) setWebTypingAt(active bool, now time.Time) {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	wasActive := now.Before(sp.webTypingUntil)
	if active {
		sp.webTypingUntil = now.Add(routerTypingTTL)
		sp.mu.Unlock()
		return
	}
	sp.webTypingUntil = time.Time{}
	shouldWake := wasActive && sp.hasQueuedWebHumanLocked()
	sp.mu.Unlock()
	if shouldWake {
		sp.wakeRouterLoop()
	}
}

func isWorkerTurnFinishedTrigger(t *Trigger) bool {
	if t == nil || t.Source != "worker" {
		return false
	}
	if t.From != "" && strings.HasPrefix(t.Text, "worker "+t.From+" finished a turn.") {
		return true
	}
	return strings.HasPrefix(t.Text, "worker ") && strings.Contains(firstLine(t.Text), " finished a turn.")
}

func routerTriggerPriority(t *Trigger) int {
	if t == nil {
		return routerTriggerPrioLow
	}
	if t.Source == "chat" {
		if t.Thread == "" || t.Thread == mainThread {
			return routerTriggerPrioHumanMain
		}
		return routerTriggerPrioHumanOther
	}
	if t.Action == "candidate" || t.Source == "timer" || isWorkerTurnFinishedTrigger(t) {
		return routerTriggerPrioLow
	}
	return routerTriggerPrioNormal
}

// routerBatchForDelivery orders queued router triggers by priority (human chat:main
// first, then other human chat, then urgent/actionable events such as worker reports,
// BLOCKED, exits and system notices, and finally low-priority background pings) before
// applying the batch size cap. Whenever the router is being woken, ready low-priority
// events already sitting in the queue are piggybacked into the same batch rather than
// deferred into an artificial extra LLM turn; aged low-priority pings (>=
// routerLowPrioDeferMaxAge) sort ahead of fresh low-priority pings so burst truncation
// never starves them.
func routerBatchForDelivery(list []*Trigger, now time.Time, maxBatch int) []*Trigger {
	if len(list) == 0 {
		return nil
	}
	out := make([]*Trigger, 0, len(list))
	for _, t := range list {
		if t == nil {
			continue
		}
		out = append(out, t)
	}
	effPrio := func(t *Trigger) int {
		p := routerTriggerPriority(t)
		if p == routerTriggerPrioLow && !t.At.IsZero() && now.Sub(t.At) >= routerLowPrioDeferMaxAge {
			return routerTriggerPrioNormal
		}
		return p
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := effPrio(out[i]), effPrio(out[j])
		if pi != pj {
			return pi < pj
		}
		return out[i].At.Before(out[j].At)
	})
	if maxBatch > 0 && len(out) > maxBatch {
		out = out[:maxBatch]
	}
	return out
}

func (sp *Super) rerouteToRouter(target string, list []*Trigger) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	w := sp.st.Workers[target]
	if w != nil && !w.Ended && (w.Status == "starting" || time.Since(w.CreatedAt) < 2*time.Minute || sp.workerMissed[target] > 0) {
		return // still launching or transiently missing
	}
	for _, t := range list {
		t.Targets = replace(t.Targets, target, routerName)
	}
	sp.changedLocked()
}

func replace(list []string, from, to string) []string {
	out := []string{}
	for _, x := range list {
		if x == from {
			x = to
		}
		if !contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

const (
	defaultDeliverSpillRunes      = 700
	routerInlineDeliverSpillRunes = 2800
	workerBriefDeliverSpillRunes  = 6000
	// workerBriefFooterHeading is the plain heading that starts the local
	// collaboration notes appended after the task body of every Worker's
	// first brief. It is the stable anchor for the oversized-brief spill
	// logic and for the web drawer's prompt cleaner / agy transcript pairing.
	workerBriefFooterHeading = "Local collaboration notes"
	// workerBriefFooterMarker is the blank-line anchor immediately before
	// the footer heading.
	workerBriefFooterMarker = "\n\n" + workerBriefFooterHeading
)

// deliverSpillLimit returns the per-trigger inline rune budget before spilling
// behind `collie show <id>`:
//   - Worker initial briefs: 6000 runes.
//   - High-locality router events (human chat, substantive worker reports, and
//     worker BLOCKED dialogs — never candidate webhooks): 2800 runes so long
//     product requirements and worker summaries arrive inline without a round-trip.
//   - Low-locality / noisy events (candidate webhooks, external webhooks,
//     timers, routine system pings): 700 runes to keep router context compact.
func deliverSpillLimit(target string, t *Trigger) int {
	if t == nil {
		return defaultDeliverSpillRunes
	}
	if target != routerName && t.Source == "system" {
		return workerBriefDeliverSpillRunes
	}
	if target == routerName && t.Action != "candidate" {
		switch t.Source {
		case "chat", "worker":
			return routerInlineDeliverSpillRunes
		case "system":
			if strings.Contains(t.Text, "is BLOCKED") {
				return routerInlineDeliverSpillRunes
			}
		}
	}
	return defaultDeliverSpillRunes
}

// workerBriefFooterIndex locates the trailing collaboration notes footer
// appended by workerBrief. Matching from the end and validating the footer's
// structure prevents an embedded mention inside the task body from shadowing
// the real footer and bypassing the 6000-rune spill cap.
func workerBriefFooterIndex(text string) int {
	idx := strings.LastIndex(text, workerBriefFooterMarker)
	if idx <= 0 {
		return -1
	}
	foot := text[idx:]
	if !strings.HasPrefix(foot, workerBriefFooterMarker+" for worker ") {
		return -1
	}
	if strings.Contains(foot[2:], "\n\n") || !strings.Contains(foot, "\n- ") || strings.Count(foot[2:], "\n") > 3 {
		return -1
	}
	return idx
}

func formatTriggerBody(target string, t *Trigger, bin string) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	text := strings.TrimSpace(strings.ToValidUTF8(t.Text, "\ufffd"))
	limit := deliverSpillLimit(target, t)
	isWorkerSystem := target != routerName && t.Source == "system"
	body := text
	runes := []rune(text)
	if len(runes) > limit {
		spillNote := fmt.Sprintf(" … [spilled; run `%s show %s`]", bin, t.ID)
		// For oversized worker initial briefs (>6000 runes), spill only the task body and
		// preserve the trailing collaboration footer so the worker never loses its
		// report/BLOCKED instructions.
		if isWorkerSystem {
			if idx := workerBriefFooterIndex(text); idx > 0 {
				head := []rune(text[:idx])
				foot := text[idx:]
				headLimit := limit - len([]rune(foot))
				if headLimit < 400 {
					headLimit = 400
				}
				if len(head) > headLimit {
					body = string(head[:headLimit]) + spillNote + foot
				} else if !strings.Contains(foot, "BLOCKED:") {
					body = string(runes[:limit]) + spillNote
				}
			} else {
				body = string(runes[:limit]) + spillNote
			}
		} else {
			body = string(runes[:limit]) + spillNote
		}
	}
	if sc := cleanSourceContext(t.SourceContext); sc != "" {
		if body == "" {
			return "Quoted context:\n" + sc
		}
		return "Quoted context:\n" + sc + "\n\n" + body
	}
	return body
}

func formatDeliverPrompt(target string, fresh bool, sessionPreamble string, words int, bin string, list []*Trigger) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	// Worker agents receive a plain, task-first prompt: the spawn brief is
	// the task itself followed by local collaboration notes, and later
	// follow-ups use a light [collie] header. The Router keeps the historical
	// "[collie] N new event(s)" batch envelope exactly as before.
	if target != routerName {
		return formatWorkerDeliverPrompt(target, bin, list)
	}
	var b strings.Builder
	if fresh {
		b.WriteString(sessionPreamble)
		b.WriteString("\n")
	}
	if len(list) == 1 {
		b.WriteString("[collie] 1 new event\n")
	} else {
		fmt.Fprintf(&b, "[collie] %d new events (batched)\n", len(list))
	}
	for _, t := range list {
		fmt.Fprintf(&b, "\n#%s · %s · %s", t.ID, t.Thread, t.Source)
		if t.From != "" {
			fmt.Fprintf(&b, " · from %s", t.From)
		}
		if lbl := cleanSourceLabel(t.SourceLabel); lbl != "" {
			fmt.Fprintf(&b, " · via %s", lbl)
		}
		if tp := cleanTopic(t.Topic); tp != "" {
			fmt.Fprintf(&b, " · [topic: %s]", tp)
		}
		if t.Action == "candidate" {
			b.WriteString(" · candidate (act only if a rule or memory says so; otherwise stay silent)")
		}
		fmt.Fprintf(&b, " · %s\n", t.At.Format("15:04"))
		if tok := strings.TrimSpace(t.ApprovalToken); tok != "" {
			fmt.Fprintf(&b, "  [approval_token: %s — valid for one confirmed external send via --confirm=%s or --approval-token %s]\n", tok, tok, tok)
		}
		if timerID, rKinds := timerRunTargetsForTrigger(t); timerID != "" || len(rKinds) > 0 {
			fmt.Fprintf(&b, "  [if replying to this scheduled check, include `--re #%s`]\n", t.ID)
		}
		text := formatTriggerBody(target, t, bin)
		b.WriteString(indent(text, "  "))
		b.WriteString("\n")
	}
	if target == routerName {
		fmt.Fprintf(&b, "\nUse `%s reply` only when the human needs a response (usually ≤%d chars for plain updates).", bin, words)
	}
	return b.String()
}

// isWorkerInitialBrief reports whether a worker-directed trigger is the
// spawn-time first task brief. That brief is ingested as
// source=system/from=collie with the worker name as target and ref; no other
// worker-directed trigger shares the pair (send follow-ups are source
// "router", the stall watchdog is source "system" from "watchdog").
func isWorkerInitialBrief(t *Trigger) bool {
	return t != nil && t.Source == "system" && t.From == routerName
}

// formatWorkerDeliverPrompt renders prompts destined for a Worker agent
// without bracketed "[collie]" control headers or "#id · thread · source · from"
// metadata lines that tripped model safety classifiers as injected instructions.
// The lone initial brief is delivered verbatim (task body first, collaboration
// footer last); later follow-ups use a plain natural heading carrying only ref id.
func formatWorkerDeliverPrompt(target, bin string, list []*Trigger) string {
	if len(list) == 1 && isWorkerInitialBrief(list[0]) {
		return formatTriggerBody(target, list[0], bin)
	}
	var b strings.Builder
	if len(list) == 1 {
		t := list[0]
		fmt.Fprintf(&b, "Follow-up (ref #%s):\n%s\n", t.ID, formatTriggerBody(target, t, bin))
		return b.String()
	}
	fmt.Fprintf(&b, "Follow-ups (%d):\n", len(list))
	for _, t := range list {
		fmt.Fprintf(&b, "\nRef #%s:\n%s\n", t.ID, formatTriggerBody(target, t, bin))
	}
	return b.String()
}

const (
	defaultDeliveryBaselineTimeout      = 750 * time.Millisecond
	defaultDeliveryPromptTimeout        = 10 * time.Second
	defaultDeliveryBaselineWarnInterval = 30 * time.Second
)

func (sp *Super) deliveryBaselineBudget() time.Duration {
	if sp != nil && sp.deliveryBaselineTimeout > 0 {
		return sp.deliveryBaselineTimeout
	}
	return defaultDeliveryBaselineTimeout
}

func (sp *Super) deliveryPromptBudget() time.Duration {
	if sp != nil && sp.deliveryPromptTimeout > 0 {
		return sp.deliveryPromptTimeout
	}
	return defaultDeliveryPromptTimeout
}

func (sp *Super) deliveryBaselineWarnWindow() time.Duration {
	if sp != nil && sp.deliveryBaselineWarnInterval > 0 {
		return sp.deliveryBaselineWarnInterval
	}
	return defaultDeliveryBaselineWarnInterval
}

func (sp *Super) tryStartBaselineRead(key string) bool {
	if sp == nil {
		return false
	}
	sp.baselineMu.Lock()
	if sp.baselineInFlight == nil {
		sp.baselineInFlight = map[string]bool{}
	}
	if sp.baselineInFlight[key] {
		sp.baselineMu.Unlock()
		return false
	}
	sp.baselineInFlight[key] = true
	sp.baselineMu.Unlock()
	return true
}

func (sp *Super) finishBaselineRead(key string) {
	if sp == nil {
		return
	}
	sp.baselineMu.Lock()
	delete(sp.baselineInFlight, key)
	sp.baselineMu.Unlock()
}

func (sp *Super) warnDeliveryBaselineTimeout(key, target string, budget time.Duration, reason string) bool {
	if sp == nil {
		return false
	}
	now := sp.now()
	win := sp.deliveryBaselineWarnWindow()
	sp.baselineMu.Lock()
	if sp.baselineWarnAt == nil {
		sp.baselineWarnAt = map[string]time.Time{}
	}
	last := sp.baselineWarnAt[key]
	emit := last.IsZero() || now.Sub(last) >= win
	if emit {
		sp.baselineWarnAt[key] = now
	}
	sp.baselineMu.Unlock()
	if emit {
		log.Printf("deliver to %s: pre-delivery baseline skipped (%s, budget=%v); degrading to empty baseline", target, reason, budget)
	}
	return emit
}

func (sp *Super) readRouterTranscriptSnapBounded(ctx context.Context, srv *Server, kind, sess, pane, routerDir string) routerTranscriptSnap {
	if sp == nil || srv == nil {
		return routerTranscriptSnap{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return routerTranscriptSnap{}
	}
	budget := sp.deliveryBaselineBudget()
	key := "router:" + firstNonEmpty(pane, sess, routerName)
	if !sp.tryStartBaselineRead(key) {
		sp.warnDeliveryBaselineTimeout(key, routerName, budget, "previous baseline read still in flight")
		return routerTranscriptSnap{}
	}
	bctx, bcancel := context.WithTimeout(ctx, budget)
	defer bcancel()
	resCh := make(chan routerTranscriptSnap, 1)
	go func() {
		finished := false
		defer func() {
			if !finished {
				sp.finishBaselineRead(key)
			}
		}()
		snap := sp.readRouterTranscriptSnap(srv, kind, sess, pane, routerDir)
		finished = true
		sp.finishBaselineRead(key)
		resCh <- snap
	}()
	select {
	case snap := <-resCh:
		return snap
	case <-bctx.Done():
		sp.warnDeliveryBaselineTimeout(key, routerName, budget, bctx.Err().Error())
		return routerTranscriptSnap{}
	}
}

func (sp *Super) captureLocalWorkerBaselineBounded(ctx context.Context, w *Worker) workerTurnBaseline {
	if sp == nil || w == nil {
		return workerTurnBaseline{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return workerTurnBaseline{}
	}
	budget := sp.deliveryBaselineBudget()
	key := "worker:" + firstNonEmpty(w.Name, w.PaneID)
	if !sp.tryStartBaselineRead(key) {
		sp.warnDeliveryBaselineTimeout(key, w.Name, budget, "previous baseline read still in flight")
		return workerTurnBaseline{}
	}
	bctx, bcancel := context.WithTimeout(ctx, budget)
	defer bcancel()
	resCh := make(chan workerTurnBaseline, 1)
	go func() {
		finished := false
		defer func() {
			if !finished {
				sp.finishBaselineRead(key)
			}
		}()
		base := sp.captureLocalWorkerBaseline(bctx, w)
		finished = true
		sp.finishBaselineRead(key)
		resCh <- base
	}()
	select {
	case base := <-resCh:
		return base
	case <-bctx.Done():
		sp.warnDeliveryBaselineTimeout(key, w.Name, budget, bctx.Err().Error())
		return workerTurnBaseline{}
	}
}

// deliveryPromptContext returns a context for herdr.Prompt with an independent
// guaranteed budget (at least defaultDeliveryPromptTimeout) so slow earlier
// tick stages or baseline reads never starve prompt delivery. Explicit
// context.Canceled (such as Hub shutdown) still cancels promptly.
func (sp *Super) deliveryPromptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	budget := sp.deliveryPromptBudget()
	if ctx == nil {
		return context.WithTimeout(context.Background(), budget)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return context.WithTimeout(ctx, budget)
	}
	if dl, ok := ctx.Deadline(); !ok || time.Until(dl) >= budget {
		return context.WithTimeout(ctx, budget)
	}
	base := context.WithoutCancel(ctx)
	if ctx.Err() != nil {
		return context.WithTimeout(base, budget)
	}
	pctx, pcancel := context.WithTimeout(base, budget)
	stop := context.AfterFunc(ctx, func() {
		if errors.Is(ctx.Err(), context.Canceled) {
			pcancel()
		}
	})
	return pctx, func() {
		stop()
		pcancel()
	}
}

// deliver submits pending triggers for one session as a single prompt.
func (sp *Super) deliver(ctx context.Context, target string, list []*Trigger) {
	sp.deliverWithLive(ctx, target, list, nil, false)
}

func (sp *Super) deliverWithLive(ctx context.Context, target string, list []*Trigger, routerLive *liveAgent, routerStale bool) {
	if target == routerName {
		list = routerBatchForDelivery(list, sp.now(), maxDeliverBatchSize)
	} else {
		list = append([]*Trigger(nil), list...)
		sort.SliceStable(list, func(i, j int) bool { return list[i].At.Before(list[j].At) })
		if len(list) > maxDeliverBatchSize {
			list = list[:maxDeliverBatchSize]
		}
	}
	if len(list) == 0 {
		return
	}
	sp.mu.Lock()
	if sp.hubUpdating || (target == routerName && (sp.handoverBusyLocked() || sp.dream != nil ||
		(sp.routerRestoredTurn != nil && sp.routerRestoredTurn.hotRestart && len(sp.routerPendingAck) > 0))) {
		sp.mu.Unlock()
		return
	}
	filtered := make([]*Trigger, 0, len(list))
	seenID := make(map[string]bool, len(list))
	for _, t := range list {
		if t == nil {
			continue
		}
		if t.ID != "" {
			if seenID[t.ID] {
				continue
			}
			seenID[t.ID] = true
		}
		if t.Status != "" && t.Status != "queued" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, target) {
			continue
		}
		if target == routerName && sp.isChatDeleteHeldLocked(t, sp.now()) {
			continue
		}
		if target == routerName && t.ID != "" {
			if sp.routerDelivering[t.ID] || sp.isRouterTriggerHandledLocked(t.ID) {
				continue
			}
		}
		filtered = append(filtered, t)
	}
	list = filtered
	if len(list) == 0 {
		sp.mu.Unlock()
		return
	}
	sp.hubDeliveries++
	defer sp.finishHubDelivery()
	fresh := target == routerName && sp.routerFresh
	words := sp.st.Settings.ReplyChars
	promptList := list
	var routerPane, routerKind, routerSession, routerDir string
	var wasMidTurn bool
	var freshRouterTurnBoundary bool
	var deliverAfterEntryNum int64
	var reservedRouterIDs []string
	if target == routerName {
		if n := len(sp.st.Entries); n > 0 && sp.st.Entries[n-1] != nil {
			deliverAfterEntryNum = idNum(sp.st.Entries[n-1].ID)
		}
		if sp.routerDelivering == nil {
			sp.routerDelivering = map[string]bool{}
		}
		promptList = make([]*Trigger, len(list))
		for i, t := range list {
			if t.ID != "" {
				sp.routerDelivering[t.ID] = true
				reservedRouterIDs = append(reservedRouterIDs, t.ID)
			}
			cp := *t
			if cleanTopic(cp.Topic) == "" {
				if tp := sp.workerEventTopicLocked(cp.Source, cp.From, cp.Ref); tp != "" {
					cp.Topic = tp
				}
			}
			promptList[i] = &cp
		}
		routerDir = sp.routerDir()
		routerKind = sp.effectiveRouterSettingsLocked().RouterKind
		routerPane = sp.routerWorkingPane
		if routerLive != nil {
			if routerLive.Pane != "" {
				routerPane = routerLive.Pane
			}
			if routerLive.Kind != "" {
				routerKind = routerLive.Kind
			}
			routerSession = routerLive.Session
			wasMidTurn = routerLive.Status == "working" && !routerStale
			freshRouterTurnBoundary = !wasMidTurn && (routerLive.Status == "idle" || routerLive.Status == "done" || routerStale)
		}
		routerKind = normalizeRouterLiveKind(routerKind)
	}
	var targetWorker *Worker
	var prevBase workerTurnBaseline
	if target != routerName {
		if w := sp.st.Workers[target]; w != nil && !w.Ended {
			cp := *w
			targetWorker = &cp
		}
		prevBase = sp.workerBaseline[target]
	}
	sp.mu.Unlock()
	if len(reservedRouterIDs) > 0 {
		defer func() {
			sp.mu.Lock()
			for _, id := range reservedRouterIDs {
				delete(sp.routerDelivering, id)
			}
			if len(sp.routerDelivering) == 0 {
				sp.notifyPendingUpdateWakeLocked()
			}
			sp.mu.Unlock()
		}()
	}

	preRouterUserCnt := 0
	if target == routerName {
		preRouterUserCnt = sp.readRouterTranscriptSnapBounded(ctx, sp.s, routerKind, routerSession, routerPane, routerDir).userCount
	}
	var preBase workerTurnBaseline
	if targetWorker != nil {
		preBase = sp.captureLocalWorkerBaselineBounded(ctx, targetWorker)
		if preBase.lastTurnID == "" && prevBase.lastTurnID != "" {
			preBase.lastTurnID = prevBase.lastTurnID
		}
		if preBase.lastAssistantAt == 0 && prevBase.lastAssistantAt > 0 {
			preBase.lastAssistantAt = prevBase.lastAssistantAt
		}
		if preBase.lastActivityAt == 0 && prevBase.lastActivityAt > 0 {
			preBase.lastActivityAt = prevBase.lastActivityAt
		}
		if preBase.msgCount == 0 && prevBase.msgCount > 0 {
			preBase.msgCount = prevBase.msgCount
		}
		if preBase.rawAssistantCount == 0 && prevBase.rawAssistantCount > 0 {
			preBase.rawAssistantCount = prevBase.rawAssistantCount
		}
	}

	preamble := ""
	if fresh {
		preamble = sp.sessionStart()
	}
	bin := sp.binForTarget(target)
	prompt := formatDeliverPrompt(target, fresh, preamble, words, bin, promptList)

	pctx, pcancel := sp.deliveryPromptContext(ctx)
	defer pcancel()

	err := sp.s.herdr.Prompt(pctx, target, prompt)
	var he *HerdrError
	if err != nil && target == routerName && errors.As(err, &he) && isAgentBlockedWorkingErr(he) {
		if pane, stale := sp.routerStalePane(); stale && pane != "" {
			if err2 := sp.s.herdr.PromptPaneDirect(pctx, pane, prompt); err2 == nil {
				log.Printf("deliver to %s: recovered from stale working status on %s via direct dispatch", target, pane)
				routerPane = pane
				wasMidTurn = false
				freshRouterTurnBoundary = true
				err = nil
			} else {
				err = err2
			}
		}
	} else if err != nil && target != routerName && errors.As(err, &he) && (isAgentBlockedWorkingErr(he) || he.Code == "agent_not_ready") {
		if pane, stale := sp.workerStalePane(target); stale && pane != "" {
			if err2 := sp.s.herdr.PromptPaneDirect(pctx, pane, prompt); err2 == nil {
				log.Printf("deliver to %s: recovered from stale working status on %s via direct dispatch", target, pane)
				err = nil
			} else {
				err = err2
			}
		}
	}
	if err != nil && errors.As(err, &he) && (he.Code == "agent_blocked" || he.Code == "agent_not_ready") {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if err != nil {
		log.Printf("deliver to %s: %v", target, err)
		return
	}
	if fresh {
		sp.routerFresh = false
		sp.routerPrevUnflushed = nil
		sp.resetRouterBaselineLocked(true)
	}
	if target == routerName {
		now := sp.now()
		sp.cancelRouterRetryLocked()
		sp.routerStaleWorking = false
		sp.routerIdleScreen = screenMark{}
		sp.routerIdleSince = time.Time{}
		sp.routerWorkingSince = now
		hasChat := false
		deliveredIDs := make([]string, 0, len(list))
		for _, t := range list {
			if t.ID != "" {
				deliveredIDs = append(deliveredIDs, t.ID)
			}
			if t.Source == "chat" {
				hasChat = true
			}
		}
		if hasChat {
			sp.routerSilentAck = nil
			sp.clearMissedForTriggersLocked(deliveredIDs)
		}
		sp.routerRestoredTurn = nil
		startNewTurn := sp.routerAskedAt.IsZero() || (freshRouterTurnBoundary && len(sp.routerPendingAck) == 0)
		if startNewTurn {
			sp.routerAskedAt = now // a message mid-turn keeps the turn's start
			sp.routerAskedChat = hasChat
			sp.routerTurnTriggers = deliveredIDs
			sp.routerTurnDeliverAfter = make(map[string]int64, len(deliveredIDs))
			sp.routerTurnPane = routerPane
			sp.routerTurnSession = routerSession
			sp.routerTurnPreUserCnt = preRouterUserCnt
		} else {
			if hasChat {
				sp.routerAskedChat = true
			}
			if routerPane != "" {
				sp.routerTurnPane = routerPane
			}
			if routerSession != "" {
				sp.routerTurnSession = routerSession
			}
			sp.routerTurnTriggers = append(sp.routerTurnTriggers, deliveredIDs...)
			if len(sp.routerTurnTriggers) > 40 {
				sp.routerTurnTriggers = append([]string(nil), sp.routerTurnTriggers[len(sp.routerTurnTriggers)-40:]...)
			}
			if sp.routerTurnDeliverAfter == nil {
				sp.routerTurnDeliverAfter = make(map[string]int64, len(deliveredIDs))
			}
		}
		for _, id := range deliveredIDs {
			sp.routerTurnDeliverAfter[id] = deliverAfterEntryNum
		}
		sp.saveActiveTurnCheckpointLocked()
		sp.recordRouterPromptLocked(prompt)
		sp.routerAckSeq++
		sp.routerPendingAck = append(sp.routerPendingAck, pendingRouterDelivery{
			Seq:         sp.routerAckSeq,
			DeliveredAt: now,
			PaneID:      routerPane,
			Kind:        routerKind,
			Session:     routerSession,
			Prompt:      prompt,
			TriggerIDs:  append([]string(nil), deliveredIDs...),
			PreUserCnt:  preRouterUserCnt,
			WasMidTurn:  wasMidTurn,
		})
		log.Printf("router delivered: triggers=%v pane=%s mid_turn=%v pre_user=%d", deliveredIDs, routerPane, wasMidTurn, preRouterUserCnt)
	}
	if target != routerName {
		now := sp.now()
		sp.touchWorkerActivityLocked(target, now, true)
		sp.cancelWorkerRetryLocked(target)
		sp.initWorkerRetryMapsLocked()
		delete(sp.workerStaleWorking, target)
		delete(sp.workerBgCheckAt, target)
		delete(sp.workerWatchdog, target)
		delete(sp.lastScreen, target)
		sp.markWorkerPostReportWorkLocked(target)
		sp.workerPromptAt[target] = now
		sp.workerTurnAt[target] = now
		preBase.deliveredAt = now
		preBase.resumed = false
		sp.workerBaseline[target] = preBase
		paneID := ""
		if w := sp.st.Workers[target]; w != nil && !w.Ended {
			paneID = w.PaneID
			w.LastError = ""
			w.RetryCount = 0
			if w.Status == workerStatusError || w.Status == workerStatusRetrying || w.Status == workerStatusWaiting {
				sp.clearWorkerBlockedLocked(target)
				delete(sp.workerStartupWarned, target)
				sp.transitionWorkerStatusLocked(w, workerStatusIdle, workerTransitionPromptDelivered)
			}
		}
		deliveredIDs := make([]string, 0, len(list))
		for _, t := range list {
			if t != nil && t.ID != "" {
				deliveredIDs = append(deliveredIDs, t.ID)
				if t.Source == "timer" {
					sp.markTimerRunDispatchedLocked(t, target, firstLine(t.Text), now)
				}
			}
		}
		sp.recordWorkerPromptLocked(target, prompt)
		sp.workerPendingAck[target] = pendingWorkerDelivery{
			deliveredAt: now,
			prompt:      prompt,
			paneID:      paneID,
			preUserCnt:  preBase.userCount,
			triggerIDs:  deliveredIDs,
		}
	}
	for _, t := range list {
		t.Targets = remove(t.Targets, target)
		if len(t.Targets) == 0 {
			t.Status = "delivered"
		}
	}
	sp.changedLocked()
}

func remove(list []string, v string) []string {
	out := list[:0:0]
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func indent(s, p string) string {
	return p + strings.ReplaceAll(s, "\n", "\n"+p)
}
