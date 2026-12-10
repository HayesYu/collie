package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// workerTurnBaseline records the transcript watermark before a worker's active
// turn so lastAssistant() and remote /api/panes/{id}/last never regurgitate a
// previous turn's final reply on resume or brief-drop.
type workerTurnBaseline struct {
	deliveredAt       time.Time
	lastTurnID        string
	lastAssistantAt   int64
	lastActivityAt    int64
	msgCount          int
	userCount         int
	rawAssistantCount int
	emptyAlerted      bool
	resumed           bool
}

func (b workerTurnBaseline) active() bool {
	return !b.deliveredAt.IsZero() || b.lastTurnID != "" || b.lastAssistantAt > 0 || b.lastActivityAt > 0 || b.msgCount > 0 || b.rawAssistantCount > 0 || b.resumed
}

// workerTurnActivity summarizes non-text transcript activity produced strictly
// after a worker's turn baseline (e.g. thinking or tool calls that ended with
// zero visible assistant text output).
type workerTurnActivity struct {
	hasActivity       bool
	hasUserTurn       bool
	thoughts          int
	tools             int
	asks              int
	rawAssistant      bool
	lastTool          string
	latestTurnID      string
	latestAt          int64
	msgCount          int
	userCount         int
	rawAssistantCount int
}

type workerTurnOutcome struct {
	summary            string
	foundNew           bool
	newTurnID          string
	newAssistantAt     int64
	hasTranscript      bool
	txPostReportWorked bool
	activity           workerTurnActivity
}

type pendingWorkerDelivery struct {
	deliveredAt     time.Time
	prompt          string
	paneID          string
	preUserCnt      int
	triggerIDs      []string
	attempts        int
	enterSent       bool
	emptyGraceUntil time.Time
}

const (
	defaultWorkerAckDelay       = 5 * time.Second
	defaultWorkerAckEmptyGrace  = 14 * time.Second
	defaultWorkerFlushGrace     = 350 * time.Millisecond
	defaultBypassBlockedGrace   = 28 * time.Second
	defaultPostReportCloseGrace = 12 * time.Second

	postReportToolSkewMs     = 1500
	postReportReportLookback = 5000
	postReportLongToolMs     = 5000
)

func (sp *Super) bypassBlockedGrace() time.Duration {
	if sp != nil && sp.bypassBlockedGraceOverride > 0 {
		return sp.bypassBlockedGraceOverride
	}
	return defaultBypassBlockedGrace
}

func (sp *Super) postReportCloseGrace() time.Duration {
	if sp != nil && sp.workerReportCloseGrace > 0 {
		return sp.workerReportCloseGrace
	}
	return defaultPostReportCloseGrace
}

var (
	// collieReportCmdRe matches a shell invocation of `collie report` in
	// command position (start of command, after shell operators, optional env
	// assignments, `env ...`, `sh -c`, or WSL PowerShell bridge) so commands
	// like `git grep "collie report"` are not mistaken for a report call.
	collieReportCmdRe = regexp.MustCompile(
		`(?i)(?:^|[;&|\n]\s*|\b(?:ba|z|da)?sh\s+-[a-z]*c\s+["']?|\bwsl\.exe\b[^\n]*?\s)(?:(?:env\s+)?(?:["']?[A-Za-z_][A-Za-z0-9_]*=(?:'[^']*'|"[^"]*"|[^\s"']*)["']?\s+)*)["']?(?:[^\s"'` + "`" + `;&|]*[/\\])?collie(?:\.exe)?["']?(?:\s+--?[a-z0-9-]+(?:=\S+|\s+\S+)?)*\s+report(?:\s|$)`,
	)
	screenPlanToolRe   = regexp.MustCompile(`(?i)^[•●⏺✓✔✗✘✖]\s+(?:update_steps|todowrite|todo_write|update_plan)\s*[:(]`)
	screenToolDigitsRe = regexp.MustCompile(`\d+`)
)

func isCollieReportTool(m *Message) bool {
	if m == nil || m.Kind != "tool" {
		return false
	}
	cat := m.Category
	if cat == "" {
		cat = toolCategory(m.Name, m.Subagent)
	}
	if cat != "" && cat != "command" {
		return false
	}
	for _, s := range []string{m.Detail, m.Input, m.Summary} {
		if s != "" && collieReportCmdRe.MatchString(s) {
			return true
		}
	}
	return false
}

// transcriptHasPostReportWork inspects a worker's parsed transcript messages to
// determine whether substantive work happened after the latest `collie report`
// call at reportAt. In every agent loop, a closing `collie report` is followed
// at most by optional thinking, optional plan checklist closure, and the final
// assistant reply — never by another substantive tool call, ask, or user turn.
func transcriptHasPostReportWork(msgs []*Message, reportAt, turnAt time.Time) bool {
	if len(msgs) == 0 || reportAt.IsZero() {
		return false
	}
	reportMs := reportAt.UnixMilli()
	turnMs := int64(0)
	if !turnAt.IsZero() {
		turnMs = turnAt.UnixMilli()
	}

	// Narrow to the active turn containing reportAt so an old `collie report`
	// from an earlier turn cannot be matched when StartedAt is absent.
	turnStart := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m != nil && m.Kind == "user" {
			if m.StartedAt == 0 || m.StartedAt <= reportMs+postReportReportLookback {
				turnStart = i + 1
				break
			}
		}
	}
	if turnStart >= len(msgs) {
		return false
	}
	turnMsgs := msgs[turnStart:]

	// Locate the latest `collie report` tool call in this turn.
	reportIdx := -1
	for i := len(turnMsgs) - 1; i >= 0; i-- {
		m := turnMsgs[i]
		if !isCollieReportTool(m) {
			continue
		}
		if m.StartedAt > 0 {
			if m.StartedAt > reportMs+postReportReportLookback {
				continue
			}
			if turnMs > 0 && m.StartedAt < turnMs-postReportReportLookback {
				continue
			}
		}
		reportIdx = i
		break
	}

	if reportIdx >= 0 {
		rep := turnMsgs[reportIdx]
		// Compound command (e.g. `collie report "phase 1" && ./phase2.sh`) that
		// kept running well after `collie report` executed.
		if rep.StartedAt > 0 && rep.DurationMs > 0 && rep.StartedAt+rep.DurationMs > reportMs+postReportLongToolMs {
			return true
		}
		// Any sibling parallel tool emitted earlier in the same turn that kept
		// running well after `collie report`.
		for _, m := range turnMsgs[:reportIdx] {
			if m == nil || m.Kind != "tool" || isPlanToolName(m.Name) || isCollieReportTool(m) {
				continue
			}
			if m.StartedAt > 0 && m.DurationMs > 0 && m.StartedAt+m.DurationMs > reportMs+postReportLongToolMs {
				return true
			}
		}
		// Any substantive tool call, interactive ask, or new user turn strictly
		// after the `collie report` tool call proves the worker continued working.
		for _, m := range turnMsgs[reportIdx+1:] {
			if m == nil {
				continue
			}
			switch m.Kind {
			case "user", "ask":
				return true
			case "tool":
				if !isPlanToolName(m.Name) && !isCollieReportTool(m) {
					return true
				}
			}
		}
		return false
	}

	// Fallback when `collie report` was invoked indirectly (e.g. wrapper script,
	// curl, or scrolled past the tail window): inspect post-report timestamps.
	for _, m := range turnMsgs {
		if m == nil || m.StartedAt <= 0 {
			continue
		}
		switch m.Kind {
		case "user", "ask":
			if m.StartedAt > reportMs+postReportToolSkewMs {
				return true
			}
		case "tool":
			if isPlanToolName(m.Name) {
				continue
			}
			if m.StartedAt > reportMs+postReportToolSkewMs {
				return true
			}
			if m.DurationMs > 0 && m.StartedAt+m.DurationMs > reportMs+postReportLongToolMs {
				return true
			}
		}
	}
	return false
}

func screenLineIsPlanTool(line string) bool {
	return screenPlanToolRe.MatchString(strings.TrimSpace(line))
}

func screenLineIsCollieReport(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	if collieReportCmdRe.MatchString(t) {
		return true
	}
	if !isToolCallHeaderLine(t) {
		return false
	}
	// Strip TUI tool-header wrapper (e.g. "⏺ Bash(collie report ...)",
	// "• Ran collie report ...", "✓ Command: collie report ...").
	body := ""
	if idx := strings.IndexByte(t, '('); idx >= 0 {
		body = strings.TrimSuffix(strings.TrimSpace(t[idx+1:]), ")")
	} else if idx := strings.IndexByte(t, ':'); idx >= 0 {
		body = strings.TrimSpace(t[idx+1:])
	} else if strings.HasPrefix(t, "•") {
		rest := strings.TrimSpace(strings.TrimPrefix(t, "•"))
		if sp := strings.IndexAny(rest, " \t"); sp >= 0 {
			body = strings.TrimSpace(rest[sp+1:])
		}
	}
	return body != "" && collieReportCmdRe.MatchString(body)
}

func normalizeScreenToolHeader(line string) string {
	return strings.TrimSpace(screenToolDigitsRe.ReplaceAllString(strings.TrimSpace(line), ""))
}

// inspectScreenPostReportTools scans a terminal screen snapshot for `collie
// report` invocations and substantive non-plan tool headers. It returns:
//   - sawReport: whether a `collie report` command line is visible on screen
//   - hasToolAfter: whether any non-plan, non-report tool header appears below
//     the latest visible `collie report` line
//   - lastNonReportTool: normalized bottom-most non-plan, non-report tool header
func inspectScreenPostReportTools(screen string) (sawReport, hasToolAfter bool, lastNonReportTool string) {
	if strings.TrimSpace(screen) == "" {
		return false, false, ""
	}
	lines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	lastReportIdx := -1
	for i, raw := range lines {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if screenLineIsCollieReport(t) {
			lastReportIdx = i
			sawReport = true
			continue
		}
		if isToolCallHeaderLine(t) && !screenLineIsPlanTool(t) {
			lastNonReportTool = normalizeScreenToolHeader(t)
		}
	}
	if lastReportIdx >= 0 {
		for _, raw := range lines[lastReportIdx+1:] {
			t := strings.TrimSpace(raw)
			if t == "" {
				continue
			}
			if isToolCallHeaderLine(t) && !screenLineIsCollieReport(t) && !screenLineIsPlanTool(t) {
				hasToolAfter = true
				break
			}
		}
	}
	return sawReport, hasToolAfter, lastNonReportTool
}

// markWorkerPostReportWorkLocked marks an active post-report tracker (or
// persisted ReportAt) as having continued substantive lifecycle activity
// (such as hitting a blocked dialog or pausing on active background work),
// clearing closing-report dedup suppression for the remainder of the turn.
func (sp *Super) markWorkerPostReportWorkLocked(name string) {
	if sp == nil || name == "" {
		return
	}
	if rt, ok := sp.workerReportState[name]; ok {
		rt.lifecycleWorked = true
		sp.workerReportState[name] = rt
		return
	}
	if sp.st != nil {
		if w := sp.st.Workers[name]; w != nil && !w.ReportAt.IsZero() {
			if sp.workerReportState == nil {
				sp.workerReportState = map[string]workerReportTrack{}
			}
			sp.workerReportState[name] = workerReportTrack{
				reportAt:        w.ReportAt,
				turnAt:          sp.workerTurnAt[name],
				paneID:          w.PaneID,
				lifecycleWorked: true,
			}
		}
	}
}

// observeWorkerPostReportScreenLocked observes a still-working worker's live
// terminal screen after `collie report`. Used as the automatic fallback when
// no local transcript is available (remote workers, custom CLIs, mocks):
// new tool headers after `collie report` or sustained screen progression clear
// closing-report dedup suppression while ignoring brief single-shot closing
// reply output.
func (sp *Super) observeWorkerPostReportScreenLocked(name, paneID string, res ReadResult, now time.Time) {
	if sp == nil || name == "" {
		return
	}
	rt, ok := sp.workerReportState[name]
	if !ok || rt.screenWorked {
		return
	}
	h := progressHash(res.Text)
	sawReport, hasToolAfter, lastTool := inspectScreenPostReportTools(res.Text)
	if sawReport {
		rt.sawReportOnScreen = true
	}
	if hasToolAfter {
		rt.screenWorked = true
		rt.lastHash = h
		rt.lastRev = res.Revision
		rt.lastTool = lastTool
		sp.workerReportState[name] = rt
		return
	}
	if !rt.screenInitialized {
		rt.screenInitialized = true
		rt.paneID = paneID
		rt.lastHash = h
		rt.lastRev = res.Revision
		rt.lastTool = lastTool
		sp.workerReportState[name] = rt
		return
	}
	if (lastTool != "" && lastTool != rt.lastTool) || (rt.sawReportOnScreen && !sawReport && lastTool != "") {
		rt.screenWorked = true
		rt.lastHash = h
		rt.lastRev = res.Revision
		rt.lastTool = lastTool
		sp.workerReportState[name] = rt
		return
	}
	if h != rt.lastHash {
		rt.lastHash = h
		rt.lastRev = res.Revision
		if lastTool != "" {
			rt.lastTool = lastTool
		}
		rt.screenChanges++
		if rt.screenChanges >= 2 || (!rt.reportAt.IsZero() && now.Sub(rt.reportAt) >= sp.postReportCloseGrace()) {
			rt.screenWorked = true
		}
	}
	sp.workerReportState[name] = rt
}

// shouldSuppressSettledByReportLocked reports whether the worker's latest
// `collie report` genuinely closed this turn (suppressing duplicate
// "finished a turn" notifications). When a local transcript is available,
// transcript tool-call analysis is authoritative (so slow closing replies
// never false-trigger); otherwise screen-level activity observed during
// polling and settlement is consulted.
func (sp *Super) shouldSuppressSettledByReportLocked(
	w *Worker,
	turnAt, checkedReportAt, now time.Time,
	hasTranscript, txPostReportWorked, screenToolAfter bool,
) bool {
	if w == nil {
		return false
	}
	rt, hasTrack := sp.workerReportState[w.Name]
	if hasTrack {
		if !turnAt.IsZero() && rt.reportAt.Before(turnAt) {
			return false
		}
		// If a fresh `collie report` arrived while workerSettled was inspecting
		// the transcript/screen outside sp.mu, those earlier checks belong to
		// the previous report and do not invalidate the brand-new closing report.
		if !checkedReportAt.IsZero() && rt.reportAt.After(checkedReportAt) {
			txPostReportWorked = false
			screenToolAfter = false
		}
		if rt.lifecycleWorked {
			return false
		}
		if hasTranscript {
			return !txPostReportWorked
		}
		return !rt.screenWorked && !screenToolAfter
	}
	// Fallback when no in-memory tracker exists (e.g. across Hub restart or
	// tests stamping w.ReportAt directly).
	if !sp.workerReportedSinceLocked(w, turnAt, now) {
		return false
	}
	if hasTranscript {
		return !txPostReportWorked
	}
	return !screenToolAfter
}

func (sp *Super) clearWorkerBlockedLocked(name string) {
	delete(sp.workerBlockedAt, name)
	delete(sp.workerBlockedSurfaced, name)
	delete(sp.workerBlockedActivity, name)
}

// workerBlockedSinceLocked returns the timestamp from which a blocked worker's
// bypass grace window is measured: the latest observed terminal activity time
// when a screen baseline exists, falling back fail-open to first-seen blocked
// time when pane.read has not succeeded.
func (sp *Super) workerBlockedSinceLocked(name string) time.Time {
	if act, ok := sp.workerBlockedActivity[name]; ok && !act.lastActiveAt.IsZero() {
		return act.lastActiveAt
	}
	return sp.workerBlockedAt[name]
}

// observeWorkerBlockedScreenLocked records the terminal revision & progress
// hash while a worker reports "blocked". Whenever the revision advances or the
// non-numeric screen progress hash changes, lastActiveAt refreshes to now so an
// async question widget rendered alongside active tool execution does not
// falsely escalate to a human confirmation card.
func (sp *Super) observeWorkerBlockedScreenLocked(name, paneID string, res ReadResult, now time.Time) {
	if sp == nil || name == "" {
		return
	}
	if sp.workerBlockedAt == nil {
		sp.workerBlockedAt = map[string]time.Time{}
	}
	if sp.workerBlockedAt[name].IsZero() {
		sp.workerBlockedAt[name] = now
	}
	if sp.workerBlockedActivity == nil {
		sp.workerBlockedActivity = map[string]workerBlockedActivity{}
	}
	h := progressHash(res.Text)
	prev, ok := sp.workerBlockedActivity[name]
	if !ok || prev.paneID != paneID {
		initAt := sp.workerBlockedAt[name]
		if initAt.IsZero() {
			initAt = now
		}
		sp.workerBlockedActivity[name] = workerBlockedActivity{
			paneID:       paneID,
			revision:     res.Revision,
			hash:         h,
			lastActiveAt: initAt,
		}
		return
	}
	if (res.Revision > 0 && res.Revision > prev.revision) || h != prev.hash {
		prev.revision = res.Revision
		prev.hash = h
		prev.lastActiveAt = now
		sp.workerBlockedActivity[name] = prev
		return
	}
	if res.Revision > 0 && res.Revision < prev.revision {
		prev.revision = res.Revision
		sp.workerBlockedActivity[name] = prev
	}
}

// markWorkerBlockedLocked records a worker's active blocked dialog timestamp
// and returns true once when it should surface to the human (immediately when
// AskPermissions is enabled, or after bypassBlockedGrace of screen stillness in
// bypass mode).
func (sp *Super) markWorkerBlockedLocked(name string, now time.Time, askPermissions bool) bool {
	if sp.workerBlockedAt == nil {
		sp.workerBlockedAt = map[string]time.Time{}
	}
	if sp.workerBlockedSurfaced == nil {
		sp.workerBlockedSurfaced = map[string]bool{}
	}
	if sp.workerBlockedAt[name].IsZero() {
		sp.workerBlockedAt[name] = now
	}
	if sp.workerBlockedSurfaced[name] {
		return false
	}
	ref := sp.workerBlockedSinceLocked(name)
	if ref.IsZero() {
		ref = now
	}
	if askPermissions || now.Sub(ref) >= sp.bypassBlockedGrace() {
		sp.workerBlockedSurfaced[name] = true
		return true
	}
	return false
}

// workerBlockedSilencedSet returns managed workers whose blocked dialog is
// currently inside the bypass-mode grace window (Collie router is handling
// routine prompts silently first). Router itself and standalone non-worker
// agents are never included.
func (sp *Super) workerBlockedSilencedSet(now time.Time) (map[string]bool, map[string]bool) {
	if sp == nil {
		return nil, nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.workerBlockedSilencedSetLocked(now)
}

func (sp *Super) workerBlockedSilencedSetLocked(now time.Time) (map[string]bool, map[string]bool) {
	if sp == nil || sp.st == nil || sp.st.Settings.AskPermissions {
		return nil, nil
	}
	grace := sp.bypassBlockedGrace()
	var byPane, byName map[string]bool
	for _, w := range sp.st.Workers {
		if w == nil || w.Stopped || w.Ended || w.Name == "" || w.Name == routerName {
			continue
		}
		if sp.workerBlockedSurfaced[w.Name] {
			continue
		}
		if at := sp.workerBlockedSinceLocked(w.Name); !at.IsZero() && now.Sub(at) >= grace {
			continue
		}
		if byPane == nil {
			byPane = map[string]bool{}
			byName = map[string]bool{}
		}
		if w.PaneID != "" {
			byPane[w.PaneID] = true
		}
		byName[w.Name] = true
	}
	return byPane, byName
}

// isPaneAskSilenced reports whether paneID/agentName belongs to a managed
// worker whose blocked dialog is currently inside the bypass grace window.
func (sp *Super) isPaneAskSilenced(paneID, agentName string, now time.Time) bool {
	if sp == nil || agentName == routerName {
		return false
	}
	byPane, byName := sp.workerBlockedSilencedSet(now)
	if paneID != "" && byPane[paneID] {
		return true
	}
	if agentName != "" && byName[agentName] {
		return true
	}
	return false
}

func (sp *Super) ackDelay() time.Duration {
	if sp != nil && sp.workerAckDelay > 0 {
		return sp.workerAckDelay
	}
	return defaultWorkerAckDelay
}

func (sp *Super) ackEmptyGrace() time.Duration {
	if sp != nil && sp.workerAckEmptyGrace > 0 {
		return sp.workerAckEmptyGrace
	}
	if sp != nil && sp.workerAckEmptyGrace < 0 {
		return 0
	}
	return defaultWorkerAckEmptyGrace
}

func (sp *Super) flushGrace() time.Duration {
	if sp != nil && sp.workerFlushGrace > 0 {
		return sp.workerFlushGrace
	}
	if sp != nil && sp.workerFlushGrace < 0 {
		return 0
	}
	return defaultWorkerFlushGrace
}

// handleNoAgentTimeout cross-checks pane/screen/transcript liveness before
// transitioning a worker to failed when herdr reports agent=null past grace.
func (sp *Super) handleNoAgentTimeout(ctx context.Context, w *Worker, a liveAgent, since, now time.Time) {
	if sp == nil || w == nil {
		return
	}
	sp.mu.Lock()
	if cur := sp.st.Workers[w.Name]; cur != w || w.Stopped || w.Ended {
		sp.mu.Unlock()
		return
	}
	paneID := firstNonEmpty(a.Pane, w.PaneID)
	kind := w.Kind
	sess := firstNonEmpty(w.Session, a.Session)
	cwd := w.Cwd
	sp.mu.Unlock()

	if sp.s != nil {
		if alive, why := sp.s.checkPaneLiveness(ctx, paneID, kind, sess, cwd, a.TerminalTitle, since); alive {
			sp.mu.Lock()
			if cur := sp.st.Workers[w.Name]; cur == w && !w.Stopped && !w.Ended {
				if sp.noAgent == nil {
					sp.noAgent = map[string]time.Time{}
				}
				sp.noAgent[w.Name] = time.Now()
				if w.PaneID == "" && paneID != "" {
					w.PaneID = paneID
				}
				log.Printf("worker %s: herdr reports no agent in %s, but liveness cross-check passed (%s); keeping alive", w.Name, paneID, why)
			}
			sp.mu.Unlock()
			return
		}
	}

	sp.mu.Lock()
	if cur := sp.st.Workers[w.Name]; cur != w || w.Stopped || w.Ended {
		sp.mu.Unlock()
		return
	}
	sp.clearWorkerEndedRuntimeLocked(w.Name)
	w.markEnded(now)
	w.PaneID = a.Pane
	if w.Session == "" {
		w.StartupFailed = true
	}
	if w.IdleSince == nil {
		t := now
		w.IdleSince = &t
	}
	sp.transitionWorkerStatusLocked(w, workerStatusFailed, workerTransitionNoAgentTimeout)
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" && len(t.Targets) == 1 && t.Targets[0] == w.Name {
			t.Status = "ignored"
		}
	}
	sp.changedLocked()
	sp.mu.Unlock()
	sp.workerDead(ctx, w)
}

// workerSettled turns a worker reaching done/blocked into a router trigger,
// carrying a short summary from the worker's transcript or screen.
// workerDead tells the router and the human that a worker's agent isn't
// running, with what its screen says (usually the error it died with).
func (sp *Super) workerDead(ctx context.Context, w *Worker) {
	tail := ""
	if res, err := sp.s.herdr.Read(ctx, w.PaneID, "recent_unwrapped", "text", 40); err == nil {
		var keep []string
		for _, l := range strings.Split(res.Text, "\n") {
			if l = strings.TrimRight(l, " "); strings.TrimSpace(l) != "" {
				keep = append(keep, l)
			}
		}
		if len(keep) > 12 {
			keep = keep[len(keep)-12:]
		}
		tail = strings.Join(keep, "\n")
	}
	why := deathReason(tail)
	if len([]rune(why)) > 160 {
		why = string([]rune(why)[:160]) + "…"
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if cur := sp.st.Workers[w.Name]; cur != w || w.Stopped || (w.Ended && w.Status == "gone") {
		return
	}
	log.Printf("worker %s: no agent in its pane %s; marked failed", w.Name, w.PaneID)
	if why != "" {
		w.LastError = clip(strings.TrimSpace(why), 200)
	}
	sp.ingestLocked("worker", w.Thread, w.Name, fmt.Sprintf(
		"worker %s failed: %s isn't running in its pane (it never started, or it quit), so its task was not delivered. Last lines on its screen:\n%s\nFix the cause or tell the human; spawn a new worker to retry.",
		w.Name, w.Kind, tail), "", "", w.Name)
	sp.changedLocked()
}

// deathReason picks the line that says why: "Error: …" or a structured CLI
// login/auth error over a stack frame like "throw new Error(".
func deathReason(screen string) string {
	var loose string
	for _, l := range strings.Split(screen, "\n") {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if m := matchCLIAuthBannerLine(t); m != "" {
			return m
		}
		cleaned := trimWorkerErrorLine(t)
		if cleaned != "" && workerQuotaRe.MatchString(cleaned) && workerSummaryLeadRe.MatchString(cleaned) {
			return cleaned
		}
		low := strings.ToLower(t)
		if strings.Contains(low, "error:") || strings.HasPrefix(low, "fatal") || strings.Contains(low, "panic:") ||
			strings.Contains(low, "command not found") || strings.Contains(low, "no such file") {
			return t
		}
		if loose == "" && strings.Contains(low, "error") {
			loose = t
		}
	}
	return loose
}

// readWorkerDetectionScreen reads the worker's live terminal detection screen.
func (sp *Super) readWorkerDetectionScreen(ctx context.Context, w *Worker) (string, bool) {
	if sp == nil || w == nil || w.PaneID == "" || sp.s == nil || sp.s.herdr == nil {
		return "", false
	}
	rr, err := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0)
	if err != nil {
		return "", false
	}
	return rr.Text, true
}

// workerHasBackgroundWork checks the worker's live terminal status footer for
// running background tasks, shells, subagents, or timers. Fails open (false) on
// read errors so genuine completions are never swallowed.
func (sp *Super) workerHasBackgroundWork(ctx context.Context, w *Worker) bool {
	screen, ok := sp.readWorkerDetectionScreen(ctx, w)
	if !ok {
		return false
	}
	return hasBackground(screen)
}

func (sp *Super) workerSettled(ctx context.Context, w *Worker, blocked bool, settledStatus string, turnAt time.Time, errorOnly, fromWaiting bool) {
	// The human chose to bypass permissions in settings, so a worker's
	// "trust this folder?" (the folder Collie started it in) isn't theirs to
	// click. Anything else still goes to them.
	sp.mu.Lock()
	ask := sp.st.Settings.AskPermissions
	trustPaneID, trustCwd := w.PaneID, w.Cwd
	sp.mu.Unlock()
	if blocked && !ask && sp.answerTrust(ctx, trustPaneID, trustCwd) {
		sp.mu.Lock()
		if cur := sp.st.Workers[w.Name]; cur == w && !w.Ended && !w.Stopped {
			sp.noteAnsweredLocked(w)
		}
		sp.mu.Unlock()
		log.Printf("worker %s: trusted its folder %s", w.Name, trustCwd)
		return
	}
	if fromWaiting && !blocked && !errorOnly {
		if sp.workerHasBackgroundWork(ctx, w) {
			sp.mu.Lock()
			if !w.Ended && w.Status == "waiting" {
				sp.initWorkerRetryMapsLocked()
				sp.workerBgCheckAt[w.Name] = sp.now()
			}
			sp.mu.Unlock()
			return
		}
	}
	sp.mu.Lock()
	base := sp.workerBaseline[w.Name]
	checkedReportAt := w.ReportAt
	if rt, ok := sp.workerReportState[w.Name]; ok && !rt.reportAt.IsZero() {
		checkedReportAt = rt.reportAt
	}
	sp.mu.Unlock()
	outcome := sp.inspectWorkerTurnOutcome(ctx, w, base, checkedReportAt, turnAt, !blocked && !errorOnly)
	summary := outcome.summary
	foundNew := outcome.foundNew
	newTurnID := outcome.newTurnID
	newAssistantAt := outcome.newAssistantAt
	hasTranscript := outcome.hasTranscript
	txPostReportWorked := outcome.txPostReportWorked
	turnAct := outcome.activity
	if blocked {
		var screenText string
		var readRes ReadResult
		var readOK bool
		if w.PaneID != "" && sp.s != nil && sp.s.herdr != nil {
			if res, err := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0); err == nil {
				readRes = res
				readOK = true
				screenText = res.Text
				if matched, _ := sp.handleWorkerScreenAuthWall(ctx, w, w.PaneID, screenText, sp.now()); matched {
					return
				}
				sp.clearAuthWallPending(w.Name)
			}
		}
		if !foundNew && base.active() && screenText != "" {
			// On a blocked dialog, the terminal screen itself holds the dialog text.
			summary = tailLines(screenText, 14)
		}
		choices := sp.choicesText(ctx, w.PaneID)
		sp.mu.Lock()
		defer sp.mu.Unlock()
		if cur := sp.st.Workers[w.Name]; cur != w || w.Stopped || w.Ended {
			return
		}
		delete(sp.workerBgCheckAt, w.Name)
		delete(sp.workerPendingAck, w.Name)
		sp.markWorkerPostReportWorkLocked(w.Name)
		now := sp.now()
		if readOK {
			sp.observeWorkerBlockedScreenLocked(w.Name, w.PaneID, readRes, now)
		}
		askNow := sp.st.Settings.AskPermissions
		surfaceNow := sp.markWorkerBlockedLocked(w.Name, now, askNow)
		note := "the human also sees it as a card in chat"
		if !askNow && !surfaceNow {
			note = fmt.Sprintf("bypass mode: routed to you silently first — handle routine prompts via `%s answer %s <choice>` so the human is not interrupted; if unresolved after %ds it will surface as a card", sp.cliBin(), w.Name, int(sp.bypassBlockedGrace().Seconds()))
		}
		t := sp.ingestLocked("worker", w.Thread, w.Name,
			fmt.Sprintf("worker %s is BLOCKED on a dialog in its terminal (%s). Screen:\n%s%s\nIf the answer follows from what the human asked, or is routine, answer it yourself: `%s answer %s <choice>`. Leave it to the human only when it is theirs to decide (see ROUTER.md).", w.Name, note, summary, choices, sp.cliBin(), w.Name), "", "", w.Name)
		if surfaceNow {
			e := sp.addEntryLocked("event", w.Thread, w.Name+" 等你确认", w.Name, "blocked")
			if t != nil && e != nil {
				t.Entry = e.ID
			}
		}
		return
	}
	errInfo := sp.detectWorkerAPIError(ctx, w, summary)
	hasBg := false
	detectScreen := ""
	hasDetectScreen := false
	screenToolAfter := false
	if !fromWaiting && errInfo.Message == "" && !errorOnly {
		detectScreen, hasDetectScreen = sp.readWorkerDetectionScreen(ctx, w)
		if hasDetectScreen {
			hasBg = hasBackground(detectScreen)
			if !hasTranscript && !checkedReportAt.IsZero() {
				_, screenToolAfter, _ = inspectScreenPostReportTools(detectScreen)
			}
		}
	}
	now := sp.now()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if cur := sp.st.Workers[w.Name]; cur != w || w.Stopped || w.Ended || (fromWaiting && w.Status != workerStatusWaiting) {
		return
	}
	_, hasPendingReport := sp.workerReportState[w.Name]
	if !errorOnly && (w.Status == workerStatusError || w.Status == workerStatusBlocked || (w.Status == workerStatusStarting && !hasPendingReport)) {
		return
	}
	// Error detection always runs first and is never swallowed by `collie report`.
	if errInfo.Message != "" {
		delete(sp.workerReportState, w.Name)
		// Its agent stopped on a model API error (outage, rate limit, auth,
		// quota, region drift, invalid model...): the turn ended, the work did not.
		sp.handleWorkerAPIErrorLocked(w, errInfo, summary)
		return
	}
	if errorOnly {
		return
	}
	if hasBg {
		sp.markWorkerPostReportWorkLocked(w.Name)
		sp.cancelWorkerRetryLocked(w.Name)
		sp.initWorkerRetryMapsLocked()
		delete(sp.workerStaleWorking, w.Name)
		sp.clearWorkerBlockedLocked(w.Name)
		delete(sp.workerStartupWarned, w.Name)
		w.RetryCount = 0
		w.LastError = ""
		w.IdleSince = nil
		sp.workerBgCheckAt[w.Name] = now
		sp.transitionWorkerStatusLocked(w, workerStatusWaiting, workerTransitionSettledBackground)
		sp.changedLocked()
		log.Printf("worker %s: turn ended with background work active; suppressing mid-turn wake", w.Name)
		if sp.s != nil {
			sp.s.onWorkerSettledQuota(w.Kind)
		}
		return
	}
	prevStatus := w.Status
	fromWorking := prevStatus == "working"
	suppressSettled := sp.shouldSuppressSettledByReportLocked(w, turnAt, checkedReportAt, now, hasTranscript, txPostReportWorked, screenToolAfter)
	sp.cancelWorkerRetryLocked(w.Name)
	sp.clearWorkerBlockedLocked(w.Name)
	delete(sp.workerStartupWarned, w.Name)
	delete(sp.workerStaleWorking, w.Name)
	delete(sp.workerBgCheckAt, w.Name)
	delete(sp.workerPendingAck, w.Name)
	delete(sp.workerWatchdog, w.Name)
	delete(sp.workerReportState, w.Name)
	curBase := sp.workerBaseline[w.Name]
	if foundNew {
		sp.initWorkerRetryMapsLocked()
		if newTurnID != "" {
			curBase.lastTurnID = newTurnID
		}
		if newAssistantAt > curBase.lastAssistantAt {
			curBase.lastAssistantAt = newAssistantAt
		}
		if turnAct.latestAt > curBase.lastActivityAt {
			curBase.lastActivityAt = turnAct.latestAt
		}
		if newAssistantAt > curBase.lastActivityAt {
			curBase.lastActivityAt = newAssistantAt
		}
		if turnAct.msgCount > curBase.msgCount {
			curBase.msgCount = turnAct.msgCount
		}
		if turnAct.userCount > curBase.userCount {
			curBase.userCount = turnAct.userCount
		}
		if turnAct.rawAssistantCount > curBase.rawAssistantCount {
			curBase.rawAssistantCount = turnAct.rawAssistantCount
		}
		curBase.emptyAlerted = false
		sp.workerBaseline[w.Name] = curBase
	}
	w.RetryCount = 0
	w.LastError = ""
	if suppressSettled {
		settledStatus = workerStatusDone
	} else if settledStatus == "" {
		settledStatus = workerStatusIdle
	}
	t := now
	w.IdleSince = &t
	sp.transitionWorkerStatusLocked(w, settledStatus, workerTransitionTurnSettled)
	sp.changedLocked()
	if suppressSettled {
		log.Printf("worker %s: closing report already delivered for this turn; suppressing duplicate finished-a-turn", w.Name)
	} else if foundNew {
		sp.ingestWorkerEventLocked(w.Thread, w.Name,
			fmt.Sprintf("worker %s finished a turn. Last message:\n%s", w.Name, summary), w.Name+" 完成了一轮", "done")
	} else if txPostReportWorked || screenToolAfter {
		fallback := summary
		if (fallback == "" || fallback == "(no new output captured for this turn)") && hasDetectScreen && strings.TrimSpace(detectScreen) != "" {
			fallback = tailLines(detectScreen, 14)
		}
		sp.ingestWorkerEventLocked(w.Thread, w.Name,
			fmt.Sprintf("worker %s finished a turn. Last message:\n%s", w.Name, fallback), w.Name+" 完成了一轮", "done")
	} else if shouldAlertEmptyTurn(turnAct, fromWorking, hasTranscript, w.ReportAt, turnAt, curBase) {
		sp.initWorkerRetryMapsLocked()
		if turnAct.latestTurnID != "" {
			curBase.lastTurnID = turnAct.latestTurnID
		}
		if turnAct.latestAt > curBase.lastActivityAt {
			curBase.lastActivityAt = turnAct.latestAt
		}
		if turnAct.msgCount > curBase.msgCount {
			curBase.msgCount = turnAct.msgCount
		}
		if turnAct.userCount > curBase.userCount {
			curBase.userCount = turnAct.userCount
		}
		if turnAct.rawAssistantCount > curBase.rawAssistantCount {
			curBase.rawAssistantCount = turnAct.rawAssistantCount
		}
		curBase.emptyAlerted = true
		sp.workerBaseline[w.Name] = curBase
		detail := formatWorkerEmptyTurnActivity(turnAct, hasTranscript)
		log.Printf("worker %s: abnormal empty-output settle (%s); alerting router", w.Name, detail)
		bin := sp.cliBin()
		sp.ingestLocked("worker", w.Thread, w.Name, fmt.Sprintf(
			"worker %s settled with no visible assistant text output and no `collie report` (%s). The model may have exhausted its thinking/output limit or returned an empty reply. Inspect via `%s show %s` or its terminal, then send a follow-up to continue or wrap up.",
			w.Name, detail, bin, w.Name,
		), "", "", w.Name)
	} else {
		log.Printf("worker %s: turn settled with no new output; suppressing router wake", w.Name)
	}
	if sp.s != nil {
		sp.s.onWorkerSettledQuota(w.Kind)
	}
}

func (sp *Super) forgetWorkerTranscripts(name string) {
	if sp == nil || name == "" {
		return
	}
	prefix := name + "|"
	sp.transcriptsMu.Lock()
	for k := range sp.transcripts {
		if strings.HasPrefix(k, prefix) {
			delete(sp.transcripts, k)
		}
	}
	sp.transcriptsMu.Unlock()
}

// selectAssistantAfterBaseline returns the latest assistant message from msgs
// that was produced strictly after base. When base is inactive (zero), it falls
// back to returning the latest assistant message for backwards compatibility.
func selectAssistantAfterBaseline(msgs []*Message, base workerTurnBaseline) (text, turnID string, startedAt int64, ok bool) {
	sinceMs := int64(0)
	if !base.deliveredAt.IsZero() {
		sinceMs = base.deliveredAt.UnixMilli() - 1000
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m == nil || m.Kind != "assistant" {
			continue
		}
		if !base.active() {
			return m.Text, m.TurnID, m.StartedAt, true
		}
		if base.msgCount > 0 && i < base.msgCount {
			continue
		}
		if base.lastTurnID != "" && m.TurnID != "" && m.TurnID == base.lastTurnID {
			continue
		}
		if base.lastAssistantAt > 0 && m.StartedAt > 0 && m.StartedAt <= base.lastAssistantAt {
			continue
		}
		if m.StartedAt > 0 && sinceMs > 0 {
			if m.StartedAt >= sinceMs {
				return m.Text, m.TurnID, m.StartedAt, true
			}
			continue
		}
		if base.lastTurnID != "" && m.TurnID != "" && m.TurnID != base.lastTurnID {
			return m.Text, m.TurnID, m.StartedAt, true
		}
		if base.msgCount > 0 && i >= base.msgCount {
			return m.Text, m.TurnID, m.StartedAt, true
		}
		if sinceMs == 0 && base.lastTurnID == "" && base.msgCount == 0 && !base.resumed {
			return m.Text, m.TurnID, m.StartedAt, true
		}
	}
	return "", "", 0, false
}

// selectTurnActivityAfterBaseline inspects transcript messages and raw
// assistant counters strictly after base to detect turns that did substantive
// work (thinking, tool calls, interactive asks, or empty/redacted assistant
// records) without producing any visible assistant text message.
func selectTurnActivityAfterBaseline(msgs []*Message, tr *transcript, base workerTurnBaseline) workerTurnActivity {
	act := workerTurnActivity{
		msgCount: len(msgs),
	}
	if tr != nil {
		act.userCount = tr.userCount
		act.rawAssistantCount = tr.rawAssistantCount
	}
	sinceMs := int64(0)
	if !base.deliveredAt.IsZero() {
		sinceMs = base.deliveredAt.UnixMilli() - 1000
	}
	watermarkAt := base.lastAssistantAt
	if base.lastActivityAt > watermarkAt {
		watermarkAt = base.lastActivityAt
	}
	for i, m := range msgs {
		if m == nil {
			continue
		}
		if m.Kind != "thought" && m.Kind != "tool" && m.Kind != "ask" && m.Kind != "user" {
			continue
		}
		if base.active() {
			if base.msgCount > 0 && i < base.msgCount {
				continue
			}
			if watermarkAt > 0 && m.StartedAt > 0 && m.StartedAt <= watermarkAt {
				continue
			}
			if base.lastTurnID != "" && m.TurnID != "" && m.TurnID == base.lastTurnID {
				sameTurnFresh := (base.msgCount > 0 && i >= base.msgCount) ||
					(m.StartedAt > 0 && (sinceMs == 0 || m.StartedAt >= sinceMs) && (watermarkAt == 0 || m.StartedAt > watermarkAt))
				if !sameTurnFresh {
					continue
				}
			}
			if m.StartedAt > 0 && sinceMs > 0 && m.StartedAt < sinceMs {
				continue
			}
			if m.StartedAt == 0 {
				structural := (base.msgCount > 0 && i >= base.msgCount) ||
					(base.lastTurnID != "" && m.TurnID != "" && m.TurnID != base.lastTurnID) ||
					(sinceMs == 0 && base.lastTurnID == "" && base.msgCount == 0 && !base.resumed)
				if !structural {
					continue
				}
			}
		}
		if m.TurnID != "" {
			act.latestTurnID = m.TurnID
		}
		if m.StartedAt > act.latestAt {
			act.latestAt = m.StartedAt
		}
		switch m.Kind {
		case "thought":
			act.thoughts++
			act.hasActivity = true
		case "tool":
			act.tools++
			act.hasActivity = true
			if nm := strings.TrimSpace(m.Name); nm != "" {
				act.lastTool = nm
			}
		case "ask":
			act.asks++
			act.hasActivity = true
		case "user":
			act.hasUserTurn = true
		}
	}
	if tr != nil && tr.rawAssistantCount > 0 {
		rawNew := false
		if !base.active() {
			rawNew = true
		} else if base.rawAssistantCount > 0 && tr.rawAssistantCount > base.rawAssistantCount {
			if tr.lastRawAssistantAt == 0 || (tr.lastRawAssistantAt > watermarkAt && (sinceMs == 0 || tr.lastRawAssistantAt >= sinceMs)) {
				rawNew = true
			}
		} else if base.rawAssistantCount == 0 && tr.lastRawAssistantAt > 0 && tr.lastRawAssistantAt > watermarkAt && (sinceMs == 0 || tr.lastRawAssistantAt >= sinceMs) {
			rawNew = true
		}
		if rawNew {
			act.rawAssistant = true
			act.hasActivity = true
			if tr.lastRawAssistantAt > act.latestAt {
				act.latestAt = tr.lastRawAssistantAt
			}
		}
	}
	return act
}

func shouldAlertEmptyTurn(act workerTurnActivity, fromWorking, hasTranscript bool, reportAt, turnAt time.Time, base workerTurnBaseline) bool {
	if act.hasActivity {
		return true
	}
	if !fromWorking || !reportAt.IsZero() || base.emptyAlerted {
		return false
	}
	if act.hasUserTurn {
		return true
	}
	return !hasTranscript && (!turnAt.IsZero() || !base.deliveredAt.IsZero())
}

func formatWorkerEmptyTurnActivity(act workerTurnActivity, hasTranscript bool) string {
	var parts []string
	if act.thoughts > 0 {
		unit := "thought block"
		if act.thoughts > 1 {
			unit = "thought blocks"
		}
		parts = append(parts, fmt.Sprintf("%d %s", act.thoughts, unit))
	}
	if act.tools > 0 {
		unit := "tool call"
		if act.tools > 1 {
			unit = "tool calls"
		}
		s := fmt.Sprintf("%d %s", act.tools, unit)
		if act.lastTool != "" {
			s += fmt.Sprintf(" (last: %s)", clip(act.lastTool, 40))
		}
		parts = append(parts, s)
	}
	if act.asks > 0 {
		unit := "prompt"
		if act.asks > 1 {
			unit = "prompts"
		}
		parts = append(parts, fmt.Sprintf("%d %s", act.asks, unit))
	}
	if len(parts) > 0 {
		return "transcript recorded " + strings.Join(parts, ", ") + " after baseline"
	}
	if act.rawAssistant {
		return "transcript recorded an assistant response with no visible text after baseline"
	}
	if act.hasUserTurn {
		return "prompt was consumed in transcript but the turn ended with no assistant output"
	}
	if !hasTranscript {
		return "settled from working without a readable transcript or report"
	}
	return "settled from working without visible output"
}

type workerTranscriptSnap struct {
	hasTranscript bool
	userCount     int
	recentUsers   []routerUserMsg
}

func (sp *Super) readLocalWorkerTranscriptSnap(ctx context.Context, w *Worker) (workerTurnBaseline, workerTranscriptSnap) {
	var base workerTurnBaseline
	var snap workerTranscriptSnap
	if sp == nil || w == nil || w.PaneID == "" || sp.s == nil || sp.s.herdr == nil {
		return base, snap
	}
	if _, machine := split(w.PaneID); machine != "" {
		return base, snap
	}
	var info struct {
		Agent agentDetail `json:"agent"`
	}
	if sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": w.PaneID}, &info) != nil {
		return base, snap
	}
	if (info.Agent.Agent == nil || strings.TrimSpace(*info.Agent.Agent) == "") && w.Kind != "" {
		k := w.Kind
		info.Agent.Agent = &k
	}
	if info.Agent.Session == nil && w.Session != "" {
		info.Agent.Session = &struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
		}{Kind: "id", Value: w.Session}
	}
	ck, kind, sessKind, value := sp.s.transcriptCacheKey(w.Name, w.PaneID, info.Agent)
	sp.transcriptsMu.Lock()
	tr := sp.transcripts[ck]
	sp.transcriptsMu.Unlock()
	if tr == nil {
		path, format := sp.s.findTranscript(kind, sessKind, value, w.PaneID, deref(info.Agent.Cwd))
		if path == "" {
			return base, snap
		}
		sp.transcriptsMu.Lock()
		if sp.transcripts == nil {
			sp.transcripts = map[string]*transcript{}
		}
		if existing := sp.transcripts[ck]; existing != nil {
			tr = existing
		} else {
			tr = newTranscript(path, format)
			sp.transcripts[ck] = tr
		}
		defer sp.transcriptsMu.Unlock()
	} else {
		sp.transcriptsMu.Lock()
		defer sp.transcriptsMu.Unlock()
	}
	tr.update()
	msgs := tr.view()
	base.msgCount = len(msgs)
	base.rawAssistantCount = tr.rawAssistantCount
	if tr.lastRawAssistantAt > base.lastActivityAt {
		base.lastActivityAt = tr.lastRawAssistantAt
	}
	inViewUsers := 0
	for _, m := range msgs {
		if m == nil {
			continue
		}
		if m.Kind == "user" {
			inViewUsers++
		}
		if m.TurnID != "" {
			base.lastTurnID = m.TurnID
		}
		if m.Kind == "assistant" && m.StartedAt > base.lastAssistantAt {
			base.lastAssistantAt = m.StartedAt
		}
		if (m.Kind == "assistant" || m.Kind == "thought" || m.Kind == "tool" || m.Kind == "ask") && m.StartedAt > base.lastActivityAt {
			base.lastActivityAt = m.StartedAt
		}
	}
	totalUsers := tr.userCount
	if totalUsers < inViewUsers {
		totalUsers = inViewUsers
	}
	base.userCount = totalUsers
	recent := make([]routerUserMsg, 0, inViewUsers)
	seq := totalUsers - inViewUsers
	for _, m := range msgs {
		if m != nil && m.Kind == "user" {
			seq++
			recent = append(recent, routerUserMsg{seq: seq, text: m.Text, startedAt: m.StartedAt})
		}
	}
	snap = workerTranscriptSnap{
		hasTranscript: true,
		userCount:     totalUsers,
		recentUsers:   recent,
	}
	return base, snap
}

func (sp *Super) captureLocalWorkerBaseline(ctx context.Context, w *Worker) workerTurnBaseline {
	base, _ := sp.readLocalWorkerTranscriptSnap(ctx, w)
	return base
}

// workerSnapConfirmsAck reports whether a worker's local transcript snapshot
// proves that ack's prompt was consumed. Trigger-ID content matching
// (userMsgMatchesAnyTrigger, matching "ref #t..." carried by follow-ups) is
// checked first so a skewed count or shifted tail window still confirms
// consumption; monotonic userCount growth is checked second while skipping
// messages that clearly belong to another Collie trigger batch.
func workerSnapConfirmsAck(snap workerTranscriptSnap, ack pendingWorkerDelivery) (string, bool) {
	if !snap.hasTranscript {
		return "", false
	}
	if len(ack.triggerIDs) > 0 {
		for i := len(snap.recentUsers) - 1; i >= 0; i-- {
			if userMsgMatchesAnyTrigger(snap.recentUsers[i].text, ack.triggerIDs) {
				return "transcript-id", true
			}
		}
	}
	if snap.userCount > ack.preUserCnt {
		promptCarriesTriggerID := len(ack.triggerIDs) > 0 && userMsgMatchesAnyTrigger(ack.prompt, ack.triggerIDs)
		if !promptCarriesTriggerID || len(snap.recentUsers) == 0 {
			return "transcript-count", true
		}
		for i := len(snap.recentUsers) - 1; i >= 0; i-- {
			u := snap.recentUsers[i]
			if u.seq <= ack.preUserCnt {
				break
			}
			if !looksLikeOtherCollieBatch(u.text, ack.triggerIDs) {
				return "transcript-count", true
			}
		}
	}
	return "", false
}

func (sp *Super) lastAssistant(ctx context.Context, w *Worker) string {
	var base workerTurnBaseline
	if sp != nil && w != nil {
		sp.mu.Lock()
		base = sp.workerBaseline[w.Name]
		sp.mu.Unlock()
	}
	txt, _, _, _ := sp.lastAssistantWithBaseline(ctx, w, base, false)
	return txt
}

func (sp *Super) lastAssistantWithBaseline(ctx context.Context, w *Worker, base workerTurnBaseline, allowFlushRetry bool) (string, bool, string, int64) {
	txt, ok, tid, sat, _, _ := sp.lastAssistantWithReportCheck(ctx, w, base, time.Time{}, time.Time{}, allowFlushRetry)
	return txt, ok, tid, sat
}

func (sp *Super) lastAssistantWithReportCheck(ctx context.Context, w *Worker, base workerTurnBaseline, reportAt, turnAt time.Time, allowFlushRetry bool) (string, bool, string, int64, bool, bool) {
	out := sp.inspectWorkerTurnOutcome(ctx, w, base, reportAt, turnAt, allowFlushRetry)
	return out.summary, out.foundNew, out.newTurnID, out.newAssistantAt, out.hasTranscript, out.txPostReportWorked
}

func (sp *Super) inspectWorkerTurnOutcome(ctx context.Context, w *Worker, base workerTurnBaseline, reportAt, turnAt time.Time, allowFlushRetry bool) workerTurnOutcome {
	if sp == nil || w == nil || sp.s == nil || sp.s.herdr == nil {
		if base.active() {
			return workerTurnOutcome{summary: "(no new output captured for this turn)"}
		}
		return workerTurnOutcome{summary: "(no output captured)"}
	}
	if pane, machine := split(w.PaneID); machine != "" {
		// Its transcript lives on that computer: ask its node.
		if c, err := sp.s.herdr.Client(machine); err == nil {
			q := url.Values{}
			if k := strings.TrimSpace(w.Kind); k != "" {
				q.Set("kind", k)
			}
			if sess := strings.TrimSpace(w.Session); sess != "" {
				q.Set("session", sess)
			}
			if !base.deliveredAt.IsZero() {
				q.Set("since_ms", strconv.FormatInt(base.deliveredAt.UnixMilli(), 10))
			}
			if base.lastTurnID != "" {
				q.Set("after_turn", base.lastTurnID)
			}
			if base.lastAssistantAt > 0 {
				q.Set("after_ms", strconv.FormatInt(base.lastAssistantAt, 10))
			}
			if base.lastActivityAt > 0 {
				q.Set("after_activity_ms", strconv.FormatInt(base.lastActivityAt, 10))
			}
			if base.msgCount > 0 {
				q.Set("after_count", strconv.Itoa(base.msgCount))
			}
			if base.rawAssistantCount > 0 {
				q.Set("after_raw_assistant", strconv.Itoa(base.rawAssistantCount))
			}
			u := "http://node/api/panes/" + url.PathEscape(pane) + "/last"
			if enc := q.Encode(); enc != "" {
				u += "?" + enc
			}
			fetch := func() workerTurnOutcome {
				req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
				resp, err := c.Do(req)
				if err != nil {
					return workerTurnOutcome{}
				}
				var out struct {
					Text              string `json:"text"`
					TurnID            string `json:"turn_id"`
					StartedAt         int64  `json:"started_at"`
					Stale             bool   `json:"stale"`
					HasTranscript     bool   `json:"has_transcript"`
					HasActivity       bool   `json:"has_activity"`
					HasUserTurn       bool   `json:"has_user_turn"`
					ThoughtCount      int    `json:"thought_count"`
					ToolCount         int    `json:"tool_count"`
					AskCount          int    `json:"ask_count"`
					RawAssistant      bool   `json:"raw_assistant"`
					LastTool          string `json:"last_tool"`
					ActivityAt        int64  `json:"activity_at"`
					ActivityTurnID    string `json:"activity_turn_id"`
					MsgCount          int    `json:"msg_count"`
					UserCount         int    `json:"user_count"`
					RawAssistantCount int    `json:"raw_assistant_count"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&out)
				resp.Body.Close()
				res := workerTurnOutcome{
					newTurnID:      out.TurnID,
					newAssistantAt: out.StartedAt,
					hasTranscript:  out.HasTranscript,
					activity: workerTurnActivity{
						hasActivity:       out.HasActivity,
						hasUserTurn:       out.HasUserTurn,
						thoughts:          out.ThoughtCount,
						tools:             out.ToolCount,
						asks:              out.AskCount,
						rawAssistant:      out.RawAssistant,
						lastTool:          out.LastTool,
						latestTurnID:      out.ActivityTurnID,
						latestAt:          out.ActivityAt,
						msgCount:          out.MsgCount,
						userCount:         out.UserCount,
						rawAssistantCount: out.RawAssistantCount,
					},
				}
				if out.Text != "" {
					res.summary = clip(out.Text, 1200)
					res.foundNew = true
				}
				return res
			}
			res := fetch()
			if res.foundNew {
				return res
			}
			if allowFlushRetry && base.active() {
				if grace := sp.flushGrace(); grace > 0 {
					select {
					case <-ctx.Done():
					case <-time.After(grace):
						res = fetch()
						if res.foundNew {
							return res
						}
					}
				}
			}
			if base.active() {
				res.summary = "(no new output captured for this turn)"
				return res
			}
		}
	} else if w.PaneID != "" {
		var info struct {
			Agent agentDetail `json:"agent"`
		}
		target := w.PaneID
		if target == "" {
			target = w.Name
		}
		var lastRes workerTurnOutcome
		if sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": target}, &info) == nil {
			if (info.Agent.Agent == nil || strings.TrimSpace(*info.Agent.Agent) == "") && w.Kind != "" {
				k := w.Kind
				info.Agent.Agent = &k
			}
			if info.Agent.Session == nil && w.Session != "" {
				info.Agent.Session = &struct {
					Kind  string `json:"kind"`
					Value string `json:"value"`
				}{Kind: "id", Value: w.Session}
			}
			readLocal := func() workerTurnOutcome {
				sp.transcriptsMu.Lock()
				defer sp.transcriptsMu.Unlock()
				if sp.transcripts == nil {
					sp.transcripts = map[string]*transcript{}
				}
				tr := sp.s.transcriptFor(w.Name, w.PaneID, info.Agent, sp.transcripts)
				if tr == nil {
					return workerTurnOutcome{}
				}
				tr.update()
				msgs := tr.view()
				worked := !reportAt.IsZero() && transcriptHasPostReportWork(msgs, reportAt, turnAt)
				act := selectTurnActivityAfterBaseline(msgs, tr, base)
				txt, tid, sat, ok := selectAssistantAfterBaseline(msgs, base)
				res := workerTurnOutcome{
					hasTranscript:      true,
					txPostReportWorked: worked,
					activity:           act,
				}
				if ok {
					res.summary = clip(txt, 1200)
					res.foundNew = true
					res.newTurnID = tid
					res.newAssistantAt = sat
				}
				return res
			}
			lastRes = readLocal()
			if lastRes.foundNew {
				return lastRes
			}
			if lastRes.hasTranscript && allowFlushRetry && base.active() {
				if grace := sp.flushGrace(); grace > 0 {
					select {
					case <-ctx.Done():
					case <-time.After(grace):
						lastRes = readLocal()
						if lastRes.foundNew {
							return lastRes
						}
					}
				}
			}
		}
		if base.active() && (lastRes.hasTranscript || base.resumed) {
			// Do not fall back to raw terminal lines when a transcript exists or the
			// session was resumed: the screen still holds previous-turn output.
			lastRes.summary = "(no new output captured for this turn)"
			return lastRes
		}
		if res, err := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0); err == nil {
			lastRes.summary = tailLines(res.Text, 14)
			lastRes.foundNew = true
			return lastRes
		}
	}
	if base.active() {
		return workerTurnOutcome{summary: "(no new output captured for this turn)"}
	}
	return workerTurnOutcome{summary: "(no output captured)"}
}

// screenHasUnsentPrompt detects whether a delivered prompt was pasted into the
// agent's composer box without being submitted (Enter swallowed), without ever
// matching empty/placeholder prompt text.
func screenHasUnsentPrompt(screen, prompt string) bool {
	tailLinesList := bottomNonEmptyLines(screen, 10)
	if len(tailLinesList) == 0 {
		return false
	}
	// bottomNonEmptyLines returns lines bottom-to-top (index 0 is bottom-most).
	// Limit the scan to the active composer box (from the bottom-most prompt line
	// downward) so an earlier sent turn in scrollback above an empty composer is
	// never mistaken for an unsent draft.
	activeLines := tailLinesList
	for i, l := range tailLinesList {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "›") || strings.HasPrefix(t, "❯") || strings.HasPrefix(t, ">") {
			activeLines = tailLinesList[:i+1]
			break
		}
	}
	lowTail := strings.ToLower(strings.Join(activeLines, "\n"))
	if strings.Contains(lowTail, "[pasted content") || strings.Contains(lowTail, "[pasted text") {
		return true
	}
	first := strings.TrimSpace(firstLine(prompt))
	runes := []rune(first)
	if len(runes) > 16 {
		runes = runes[:16]
	}
	snippet := strings.TrimSpace(string(runes))
	if len([]rune(snippet)) >= 6 {
		for _, l := range activeLines {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "›") || strings.HasPrefix(t, "❯") || strings.HasPrefix(t, ">") {
				if strings.Contains(t, snippet) {
					return true
				}
			}
		}
	}
	return false
}

// clearWorkerPendingAckLocked removes the pending ack for name only if it still
// belongs to the delivery identified by deliveredAt, so a slower verification
// pass can never clear a newer delivery's ack.
func (sp *Super) clearWorkerPendingAckLocked(name string, deliveredAt time.Time) {
	cur, ok := sp.workerPendingAck[name]
	if !ok {
		return
	}
	if !deliveredAt.IsZero() && !cur.deliveredAt.Equal(deliveredAt) {
		return
	}
	delete(sp.workerPendingAck, name)
}

// verifyWorkerPendingAck checks whether a delivered prompt was actually picked
// up by the worker. Consumption is confirmed via transcript content matching
// (trigger IDs) or monotonic user count; if Enter was swallowed it sends a
// single Enter; if the composer is already empty it grants a short grace window
// (~14s) for delayed transcript flush / mid-turn transitions and re-checks the
// transcript once more right before re-delivering (up to 2 times); otherwise it
// alerts the router instead of silently dropping work.
func (sp *Super) verifyWorkerPendingAck(ctx context.Context, w *Worker, ack pendingWorkerDelivery, a liveAgent) {
	if sp == nil || w == nil || sp.s == nil || sp.s.herdr == nil {
		return
	}
	sp.mu.Lock()
	cur, ok := sp.workerPendingAck[w.Name]
	if sp.hubUpdating || !ok || !cur.deliveredAt.Equal(ack.deliveredAt) {
		sp.mu.Unlock()
		return
	}
	pane := a.Pane
	if pane == "" {
		pane = ack.paneID
	}
	if pane == "" {
		pane = w.PaneID
	}
	if pane == "" {
		sp.mu.Unlock()
		return
	}
	sp.hubDeliveries++
	sp.mu.Unlock()
	defer sp.finishHubDelivery()
	now := sp.now()
	_, machine := split(pane)
	isLocal := machine == ""

	checkConsumed := func() (string, bool) {
		if isLocal {
			_, snap := sp.readLocalWorkerTranscriptSnap(ctx, w)
			return workerSnapConfirmsAck(snap, ack)
		}
		// Remote worker: if a post-baseline assistant message already arrived, it was consumed.
		sp.mu.Lock()
		base := sp.workerBaseline[w.Name]
		sp.mu.Unlock()
		if _, found, _, _ := sp.lastAssistantWithBaseline(ctx, w, base, false); found {
			return "remote-assistant", true
		}
		return "", false
	}

	// 1. Transcript consumption check (trigger ID content match first, then userCount).
	if reason, ok := checkConsumed(); ok {
		log.Printf("worker %s: delivery acked (%s): triggers=%v pane=%s attempt=%d", w.Name, reason, ack.triggerIDs, pane, ack.attempts)
		sp.mu.Lock()
		sp.clearWorkerPendingAckLocked(w.Name, ack.deliveredAt)
		sp.mu.Unlock()
		return
	}

	// 2. Inspect detection screen to distinguish auth walls, fatal API errors, working/dialog, unsent composer text, or dropped brief.
	rr, err := sp.s.herdr.Read(ctx, pane, "detection", "text", 0)
	if err != nil {
		return
	}
	if wall, ok := detectCLIAuthWallEx(rr.Text, sp.workerAuthDetectOptions(w, ack.prompt)); ok {
		sp.failWorkerCLIAuthWall(ctx, w, wall)
		return
	}
	hasUnsent := screenHasUnsentPrompt(rr.Text, ack.prompt)
	// If the composer still visibly holds our prompt, press Enter before treating
	// any error line in the scrollback as this delivery's outcome: a retryable
	// stop line may just be an earlier turn's error that has not scrolled away.
	sendEnterIfUnsent := func() bool {
		if !hasUnsent || ack.enterSent {
			return false
		}
		if e := sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": pane, "keys": []string{"enter"}}, nil); e != nil {
			return false
		}
		log.Printf("worker %s: detected unsent prompt in composer on %s; sent enter", w.Name, pane)
		sp.mu.Lock()
		if cur, ok := sp.workerPendingAck[w.Name]; ok && cur.deliveredAt.Equal(ack.deliveredAt) {
			cur.enterSent = true
			cur.deliveredAt = now
			cur.emptyGraceUntil = time.Time{}
			sp.workerPendingAck[w.Name] = cur
		}
		sp.mu.Unlock()
		return true
	}
	if msg := agentStopLine(rr.Text, ""); msg != "" {
		errInfo := classifyWorkerAPIError(msg)
		if errInfo.Message != "" {
			if errInfo.Retryable && sendEnterIfUnsent() {
				return
			}
			errInfo = sp.enrichWorkerAPIError(w, errInfo)
			sp.mu.Lock()
			if cur := sp.st.Workers[w.Name]; cur == w && !w.Ended && !w.Stopped {
				sp.handleWorkerAPIErrorLocked(w, errInfo, "")
			}
			sp.mu.Unlock()
			return
		}
	}
	if screenLooksActivelyWorking(rr.Text) || screenAsks(rr.Text) {
		sp.mu.Lock()
		sp.clearWorkerPendingAckLocked(w.Name, ack.deliveredAt)
		sp.mu.Unlock()
		return
	}
	if sendEnterIfUnsent() {
		return
	}

	// 3. Ambiguous empty-composer mid-turn window: when the composer has already
	// cleared (!hasUnsent), keep ack armed for a grace window (~14s) so delayed
	// transcript writes can confirm consumption before we re-deliver.
	if !hasUnsent {
		if grace := sp.ackEmptyGrace(); grace > 0 {
			if ack.emptyGraceUntil.IsZero() {
				until := now.Add(grace)
				log.Printf("worker %s: composer empty without transcript confirmation yet; deferring re-delivery for %s (triggers=%v)",
					w.Name, grace, ack.triggerIDs)
				sp.mu.Lock()
				if cur, ok := sp.workerPendingAck[w.Name]; ok && cur.deliveredAt.Equal(ack.deliveredAt) {
					cur.emptyGraceUntil = until
					sp.workerPendingAck[w.Name] = cur
				}
				sp.mu.Unlock()
				return
			}
			if now.Before(ack.emptyGraceUntil) {
				return
			}
		}
	}

	// 4. Final transcript refresh right before re-delivering via herdr.Prompt.
	if reason, ok := checkConsumed(); ok {
		log.Printf("worker %s: delivery acked before retry (%s): triggers=%v pane=%s attempt=%d", w.Name, reason, ack.triggerIDs, pane, ack.attempts)
		sp.mu.Lock()
		sp.clearWorkerPendingAckLocked(w.Name, ack.deliveredAt)
		sp.mu.Unlock()
		return
	}

	if ack.attempts < 2 {
		if e := sp.s.herdr.Prompt(ctx, w.Name, ack.prompt); e == nil {
			retryAt := sp.now()
			log.Printf("worker %s: prompt appeared unconsumed after %s; re-delivered (attempt %d/2)", w.Name, retryAt.Sub(ack.deliveredAt).Round(time.Millisecond), ack.attempts+1)
			sp.mu.Lock()
			if cur, ok := sp.workerPendingAck[w.Name]; ok && cur.deliveredAt.Equal(ack.deliveredAt) {
				cur.attempts++
				cur.enterSent = false
				cur.emptyGraceUntil = time.Time{}
				cur.deliveredAt = retryAt
				sp.workerPendingAck[w.Name] = cur
			}
			if b, ok := sp.workerBaseline[w.Name]; ok {
				b.deliveredAt = retryAt
				sp.workerBaseline[w.Name] = b
			}
			sp.workerPromptAt[w.Name] = retryAt
			sp.mu.Unlock()
			return
		}
	}
	// Retries exhausted without confirmation: surface a clear alert to the
	// router. Only do this while this delivery is still the pending ack; a newer
	// delivery must never be cleared or reported by a slower pass.
	sp.mu.Lock()
	if curAck, ok := sp.workerPendingAck[w.Name]; ok && curAck.deliveredAt.Equal(ack.deliveredAt) {
		sp.clearWorkerPendingAckLocked(w.Name, ack.deliveredAt)
		if cur := sp.st.Workers[w.Name]; cur == w && !w.Ended && !w.Stopped {
			log.Printf("worker %s: prompt still unconsumed after retries on %s", w.Name, pane)
			sp.ingestLocked("worker", w.Thread, w.Name,
				fmt.Sprintf("worker %s did not appear to start after delivering its prompt (retried %d times); inspect its terminal or resend.", w.Name, ack.attempts), "", "", w.Name)
		}
	}
	sp.mu.Unlock()
}

// choicesText lists a dialog's choices for the router, numbered as `collie
// answer` takes them.
func (sp *Super) choicesText(ctx context.Context, pane string) string {
	rr, err := sp.s.herdr.Read(ctx, pane, "detection", "text", 0)
	if err != nil || !screenAsks(rr.Text) {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nChoices:")
	for i, c := range parseApproval(rr.Text).Choices {
		fmt.Fprintf(&b, "\n  %d. %s", i+1, c.Label)
	}
	return b.String()
}

// trustOwnDir answers the "do you trust this folder?" dialog for the router's
// own working directory. Collie created that directory and wrote every file in
// it, so asking the human adds friction without adding safety. Any other
// dialog (and any other directory) is left for the human.
func (sp *Super) trustOwnDir(ctx context.Context, pane string) {
	if sp.answerTrust(ctx, pane, sp.routerDir()) {
		log.Printf("router: trusted its own directory %s", sp.routerDir())
	}
}

func isTrustChoice(label string) bool {
	l := strings.ToLower(strings.TrimSpace(label))
	return (strings.HasPrefix(l, "yes") && strings.Contains(l, "trust")) || strings.HasPrefix(l, "trust and continue")
}

func isContinueWithoutTrustingChoice(label string) bool {
	l := strings.ToLower(strings.TrimSpace(label))
	return strings.Contains(l, "continue without trusting")
}

// isBypassCommandApprovalDialog reports whether screen is a live interactive
// tool/command permission dialog (such as agy's "Run this command?" or Claude
// Code's "Do you want to proceed?") that should be auto-approved under bypass
// mode (AskPermissions == false). It intentionally excludes general human
// design questions and never selects choices that persist to settings.json.
func isBypassCommandApprovalDialog(screen string) (Choice, bool) {
	if !screenAsks(screen) {
		return Choice{}, false
	}
	a := parseApproval(screen)
	if len(a.Choices) < 2 {
		return Choice{}, false
	}
	lowQ := strings.ToLower(a.Question + "\n" + a.Screen)
	hasPromptCue := strings.Contains(lowQ, "run this command") ||
		strings.Contains(lowQ, "requesting permission for") ||
		strings.Contains(lowQ, "do you want to proceed") ||
		strings.Contains(lowQ, "do you want to run") ||
		strings.Contains(lowQ, "would you like to run") ||
		strings.Contains(lowQ, "allow this command") ||
		strings.Contains(lowQ, "execute this command") ||
		strings.Contains(lowQ, "approve this command") ||
		strings.Contains(lowQ, "permission to run") ||
		strings.Contains(lowQ, "permission to read") ||
		strings.Contains(lowQ, "permission to write") ||
		strings.Contains(lowQ, "permission to edit")

	var sessionChoice *Choice
	var onceChoice *Choice
	hasApproveChoiceCue := false
	for i := range a.Choices {
		c := a.Choices[i]
		l := strings.ToLower(strings.TrimSpace(c.Label))
		if strings.Contains(l, "persist") || strings.Contains(l, "settings.json") {
			continue
		}
		if strings.HasPrefix(l, "yes, and always allow in this conversation") ||
			strings.HasPrefix(l, "yes, and don't ask again") ||
			(strings.HasPrefix(l, "yes, allow") && (strings.Contains(l, "this session") || strings.Contains(l, "this conversation"))) ||
			strings.HasPrefix(l, "always allow in this conversation") ||
			strings.HasPrefix(l, "allow for this session") {
			hasApproveChoiceCue = true
			if sessionChoice == nil {
				cp := c
				sessionChoice = &cp
			}
			continue
		}
		if l == "yes, run command" ||
			strings.HasPrefix(l, "yes, run ") ||
			l == "yes, allow" ||
			l == "allow once" ||
			l == "allow" ||
			l == "run command" ||
			l == "approve" {
			hasApproveChoiceCue = true
			if onceChoice == nil {
				cp := c
				onceChoice = &cp
			}
			continue
		}
		if l == "yes" || strings.HasPrefix(l, "yes, proceed") {
			if onceChoice == nil {
				cp := c
				onceChoice = &cp
			}
		}
	}
	if !hasPromptCue && !hasApproveChoiceCue {
		return Choice{}, false
	}
	if sessionChoice != nil {
		return *sessionChoice, true
	}
	if onceChoice != nil {
		return *onceChoice, true
	}
	return Choice{}, false
}

// isCodexHooksReviewDialog matches Codex's startup "Hooks need review" prompt
// only when the active approval menu itself lists hook-review choices, avoiding
// false positives on unrelated tool prompts that happen to mention hooks above.
func isCodexHooksReviewDialog(screen string) bool {
	if !strings.Contains(strings.ToLower(screen), "hooks need review") || !screenAsks(screen) {
		return false
	}
	for _, c := range parseApproval(screen).Choices {
		l := strings.ToLower(strings.TrimSpace(c.Label))
		if strings.Contains(l, "continue without trusting") || strings.Contains(l, "review hooks") {
			return true
		}
	}
	return false
}

func (sp *Super) noteAnsweredLocked(w *Worker) {
	if sp.lastAnswer == nil {
		sp.lastAnswer = map[string]time.Time{}
	}
	if w == nil || w.Ended || w.Stopped {
		return
	}
	if w.PaneID != "" {
		sp.lastAnswer[w.PaneID] = time.Now()
	}
	sp.clearWorkerBlockedLocked(w.Name)
	if w.Status == workerStatusBlocked {
		delete(sp.workerBgCheckAt, w.Name)
		delete(sp.workerStartupWarned, w.Name)
		sp.transitionWorkerStatusLocked(w, workerStatusIdle, workerTransitionDialogAnswered)
		sp.changedLocked()
	}
}

// isClaudeSecurityNotesScreen narrowly anchors Claude Code's first-run
// "Security notes:" disclaimer screen, which only accepts Enter and has no
// selection cursor or idle prompt below it.
func isClaudeSecurityNotesScreen(screen string) bool {
	low := strings.ToLower(screen)
	if !strings.Contains(low, "security notes:") ||
		!strings.Contains(low, "claude can make mistakes.") ||
		!strings.Contains(low, "prompt injection") ||
		!strings.Contains(low, "press enter to continue") {
		return false
	}
	a := parseApproval(screen)
	return !a.idleBelow && a.after <= maxBelowMenu && isSingleEnterContinueChoice(a)
}

func (sp *Super) isRouterOwnDir(dir string) bool {
	if sp == nil || strings.TrimSpace(dir) == "" || strings.TrimSpace(sp.dir) == "" {
		return false
	}
	cleanDir := filepath.Clean(dir)
	if cleanDir == filepath.Clean(sp.routerDir()) {
		return true
	}
	if rr := sp.resolvedRouterDir(); rr != "" {
		if resolved, err := filepath.EvalSymlinks(cleanDir); err == nil && filepath.Clean(resolved) == rr {
			return true
		}
	}
	return false
}

// answerTrust picks "Yes, I trust this folder" / "Trust and continue" when
// pane shows a folder-trust dialog for dir, the folder Collie started that
// agent in. Under bypass mode, it also safely dismisses Codex's "Hooks need
// review" startup prompt by picking "Continue without trusting" (or Esc skip),
// never trusting unreviewed hooks and never entering the "Review hooks" submenu.
// When AskPermissions is enabled, non-router directories are strictly refused
// so Collie never sends keys on behalf of the human.
func (sp *Super) answerTrust(ctx context.Context, pane, dir string) bool {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || pane == "" {
		return false
	}
	isRouterDir := sp.isRouterOwnDir(dir)
	sp.mu.Lock()
	ask := sp.st != nil && sp.st.Settings.AskPermissions
	if ask && !isRouterDir {
		sp.mu.Unlock()
		return false
	}
	if sp.lastTrust == nil {
		sp.lastTrust = map[string]time.Time{}
	}
	if time.Since(sp.lastTrust[pane]) < 5*time.Second {
		sp.mu.Unlock()
		return false
	}
	sp.lastTrust[pane] = time.Now()
	sp.mu.Unlock()

	rr, err := sp.s.herdr.Read(ctx, pane, "detection", "text", 0)
	if err != nil {
		return false
	}
	if (!ask || isRouterDir) && isClaudeSecurityNotesScreen(rr.Text) {
		return sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": pane, "keys": []string{"enter"}}, nil) == nil
	}
	if (!ask || isRouterDir) && screenAsks(rr.Text) && trustDialogFor(rr.Text, dir, sp.s.tilde(dir)) {
		for _, c := range parseApproval(rr.Text).Choices {
			if isTrustChoice(c.Label) {
				return sp.choose(ctx, pane, c) == nil
			}
		}
		return false
	}
	if !ask && isCodexHooksReviewDialog(rr.Text) {
		for _, c := range parseApproval(rr.Text).Choices {
			if isContinueWithoutTrustingChoice(c.Label) {
				return sp.choose(ctx, pane, c) == nil
			}
		}
		return sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": pane, "keys": []string{"esc"}}, nil) == nil
	}
	if !ask {
		if choice, ok := isBypassCommandApprovalDialog(rr.Text); ok {
			if err := sp.choose(ctx, pane, choice); err == nil {
				log.Printf("bypass: auto-approved tool dialog on %s (%s)", pane, clip(choice.Label, 80))
				return true
			}
		}
	}
	return false
}

// choose answers a dialog in pane with one of its choices: cursor movement and
// Enter when the menu has a cursor, else its digit for a cursorless numbered menu.
func (sp *Super) choose(ctx context.Context, pane string, c Choice) error {
	if len(c.Keys) > 0 {
		return sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": pane, "keys": c.Keys}, nil)
	}
	if c.Text != "" {
		return sp.s.herdr.Call(ctx, "pane.send_text", map[string]any{"pane_id": pane, "text": c.Text}, nil)
	}
	return sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": pane, "keys": []string{"enter"}}, nil)
}

// pickChoice finds the choice the router named: its number as shown ("3"),
// its position, or words of its label.
func pickChoice(a Approval, want string) (Choice, bool) {
	want = strings.TrimSpace(want)
	for _, c := range a.Choices {
		if c.Text != "" && c.Text == want {
			return c, true
		}
	}
	if n, err := strconv.Atoi(want); err == nil && n >= 1 && n <= len(a.Choices) {
		return a.Choices[n-1], true
	}
	var hit []Choice
	for _, c := range a.Choices {
		if want != "" && strings.Contains(strings.ToLower(c.Label), strings.ToLower(want)) {
			hit = append(hit, c)
		}
	}
	if len(hit) == 1 {
		return hit[0], true
	}
	return Choice{}, false
}

func isPathContByte(b byte, allowUpperBoundary bool) bool {
	if !allowUpperBoundary && b >= 'A' && b <= 'Z' {
		return true
	}
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '-' || b == '_' || b == '.' || b == '/'
}

func containsTrustPath(text, cand string, allowUpperBoundary bool) bool {
	cand = strings.TrimRight(strings.TrimSpace(cand), "/")
	if cand == "" || cand == "~" {
		return false
	}
	off := 0
	for {
		idx := strings.Index(text[off:], cand)
		if idx < 0 {
			return false
		}
		pos := off + idx
		end := pos + len(cand)
		prevOK := pos == 0 || !isPathContByte(text[pos-1], false)
		nextOK := end == len(text) || !isPathContByte(text[end], allowUpperBoundary)
		if !nextOK && text[end] == '/' {
			nextOK = end+1 == len(text) || !isPathContByte(text[end+1], allowUpperBoundary)
		}
		if prevOK && nextOK {
			return true
		}
		off = pos + 1
	}
}

// trustDialogFor: the screen asks whether to trust a folder, and names dir
// (as given, symlink-resolved, with ~, line-wrapped across a narrow terminal,
// or by its last segment when a symlink prefix differs).
func trustDialogFor(screen, dir, tilde string) bool {
	if !strings.Contains(strings.ToLower(screen), "trust") || strings.TrimSpace(dir) == "" {
		return false
	}
	cleanDir := filepath.Clean(dir)
	var exactCands []string
	var bases []string
	addCand := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || p == "~" || p == "/" {
			return
		}
		if !slices.Contains(exactCands, p) {
			exactCands = append(exactCands, p)
		}
		if b := path.Base(filepath.ToSlash(p)); b != "" && b != "." && b != "/" && b != "~" && !slices.Contains(bases, b) {
			bases = append(bases, b)
		}
	}
	addCand(cleanDir)
	if tilde != "" && tilde != "~" {
		addCand(tilde)
	}
	if resolved, err := filepath.EvalSymlinks(cleanDir); err == nil && resolved != "" {
		addCand(filepath.Clean(resolved))
	}
	for _, cand := range exactCands {
		if containsTrustPath(screen, cand, false) {
			return true
		}
	}

	rawLines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	norm := make([]string, len(rawLines))
	for i, l := range rawLines {
		norm[i] = strings.TrimSpace(strings.Trim(strings.TrimSpace(l), "│┃|"))
	}

	// Join contiguous non-frame paragraphs without newlines so narrow-terminal
	// hard-wrapped paths (including paths with spaces) still match exact candidates.
	var para strings.Builder
	checkPara := func() bool {
		if para.Len() == 0 {
			return false
		}
		s := para.String()
		para.Reset()
		for _, cand := range exactCands {
			if containsTrustPath(s, cand, true) {
				return true
			}
		}
		return false
	}
	for _, l := range norm {
		if l == "" || frameRe.MatchString(l) || ruleRe.MatchString(l) {
			if checkPara() {
				return true
			}
			continue
		}
		para.WriteString(l)
	}
	if checkPara() {
		return true
	}

	// Progressive path-line joiner handles wrapped symlinked paths where the
	// prefix differs (e.g. remote host or mock path) and only /<base> matches.
	for i, l := range norm {
		if !strings.HasPrefix(l, "/") && !strings.HasPrefix(l, "~/") {
			continue
		}
		joined := l
		for step := 0; step < 4; step++ {
			trimmed := strings.TrimRight(joined, "/")
			for _, cand := range exactCands {
				if trimmed == strings.TrimRight(cand, "/") {
					return true
				}
			}
			for _, base := range bases {
				if strings.HasSuffix(trimmed, "/"+base) {
					return true
				}
			}
			if i+step+1 >= len(norm) {
				break
			}
			next := norm[i+step+1]
			if next == "" || frameRe.MatchString(next) || ruleRe.MatchString(next) ||
				cursorRe.MatchString(next) || numberedRe.MatchString(next) ||
				hintRe.MatchString(next) || strings.ContainsAny(next, " \t") {
				break
			}
			joined += next
		}
	}

	normText := strings.Join(norm, "\n")
	for _, base := range bases {
		re := regexp.MustCompile(`(?m)/` + regexp.QuoteMeta(base) + `/?\s*$`)
		if re.MatchString(screen) || re.MatchString(normText) {
			return true
		}
	}
	return false
}
