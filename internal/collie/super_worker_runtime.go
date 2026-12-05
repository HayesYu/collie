package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// workerTurnBaseline records the transcript watermark before a worker's active
// turn so lastAssistant() and remote /api/panes/{id}/last never regurgitate a
// previous turn's final reply on resume or brief-drop.
type workerTurnBaseline struct {
	deliveredAt     time.Time
	lastTurnID      string
	lastAssistantAt int64
	msgCount        int
	userCount       int
	resumed         bool
}

func (b workerTurnBaseline) active() bool {
	return !b.deliveredAt.IsZero() || b.lastTurnID != "" || b.lastAssistantAt > 0 || b.msgCount > 0 || b.resumed
}

type pendingWorkerDelivery struct {
	deliveredAt time.Time
	prompt      string
	paneID      string
	preUserCnt  int
	attempts    int
	enterSent   bool
}

const (
	defaultWorkerAckDelay     = 5 * time.Second
	defaultWorkerFlushGrace   = 350 * time.Millisecond
	defaultBypassBlockedGrace = 28 * time.Second
)

func (sp *Super) bypassBlockedGrace() time.Duration {
	if sp != nil && sp.bypassBlockedGraceOverride > 0 {
		return sp.bypassBlockedGraceOverride
	}
	return defaultBypassBlockedGrace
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
	delete(sp.noAgent, w.Name)
	sp.cancelWorkerRetryLocked(w.Name)
	delete(sp.workerBgCheckAt, w.Name)
	delete(sp.workerBaseline, w.Name)
	delete(sp.workerPendingAck, w.Name)
	sp.clearWorkerBlockedLocked(w.Name)
	w.Ended, w.Status, w.PaneID = true, "failed", a.Pane
	if w.Session == "" {
		w.StartupFailed = true
	}
	if w.IdleSince == nil {
		t := now
		w.IdleSince = &t
	}
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" && len(t.Targets) == 1 && t.Targets[0] == w.Name {
			t.Status = "ignored"
		}
	}
	sp.changed()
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
	sp.changed()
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

// workerHasBackgroundWork checks the worker's live terminal status footer for
// running background tasks, shells, subagents, or timers. Fails open (false) on
// read errors so genuine completions are never swallowed.
func (sp *Super) workerHasBackgroundWork(ctx context.Context, w *Worker) bool {
	if sp == nil || w == nil || w.PaneID == "" || sp.s == nil || sp.s.herdr == nil {
		return false
	}
	rr, err := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0)
	if err != nil {
		return false
	}
	return hasBackground(rr.Text)
}

func (sp *Super) workerSettled(ctx context.Context, w *Worker, blocked bool, settledStatus string, turnAt time.Time, errorOnly, fromWaiting bool) {
	// The human chose to bypass permissions in settings, so a worker's
	// "trust this folder?" (the folder Collie started it in) isn't theirs to
	// click. Anything else still goes to them.
	sp.mu.Lock()
	ask := sp.st.Settings.AskPermissions
	sp.mu.Unlock()
	if blocked && !ask && sp.answerTrust(ctx, w.PaneID, w.Cwd) {
		sp.mu.Lock()
		sp.noteAnsweredLocked(w)
		sp.mu.Unlock()
		log.Printf("worker %s: trusted its folder %s", w.Name, w.Cwd)
		return
	}
	if fromWaiting && !blocked && !errorOnly {
		if sp.workerHasBackgroundWork(ctx, w) {
			sp.mu.Lock()
			if !w.Ended && w.Status == "waiting" {
				sp.initWorkerRetryMapsLocked()
				sp.workerBgCheckAt[w.Name] = time.Now()
			}
			sp.mu.Unlock()
			return
		}
	}
	sp.mu.Lock()
	base := sp.workerBaseline[w.Name]
	sp.mu.Unlock()
	summary, foundNew, newTurnID, newAssistantAt := sp.lastAssistantWithBaseline(ctx, w, base, !blocked && !errorOnly)
	if blocked {
		var screenText string
		var readRes ReadResult
		var readOK bool
		if w.PaneID != "" && sp.s != nil && sp.s.herdr != nil {
			if res, err := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0); err == nil {
				readRes = res
				readOK = true
				screenText = res.Text
				if wall, ok := detectCLIAuthWallEx(screenText, sp.workerAuthDetectOptions(w)); ok {
					sp.failWorkerCLIAuthWall(ctx, w, wall)
					return
				}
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
		sp.ingestLocked("worker", w.Thread, w.Name,
			fmt.Sprintf("worker %s is BLOCKED on a dialog in its terminal (%s). Screen:\n%s%s\nIf the answer follows from what the human asked, or is routine, answer it yourself: `%s answer %s <choice>`. Leave it to the human only when it is theirs to decide (see ROUTER.md).", w.Name, note, summary, choices, sp.cliBin(), w.Name), "", "", w.Name)
		if surfaceNow {
			sp.addEntryLocked("event", w.Thread, w.Name+" 等你确认", w.Name, "blocked")
		}
		return
	}
	errInfo := sp.detectWorkerAPIError(ctx, w, summary)
	hasBg := false
	if !fromWaiting && errInfo.Message == "" && !errorOnly {
		hasBg = sp.workerHasBackgroundWork(ctx, w)
	}
	now := time.Now()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if cur := sp.st.Workers[w.Name]; cur != w || w.Stopped || w.Ended || (fromWaiting && w.Status != "waiting") {
		return
	}
	if sp.workerReportedSinceLocked(w, turnAt, now) {
		delete(sp.workerBgCheckAt, w.Name)
		delete(sp.workerPendingAck, w.Name)
		if settledStatus == "" {
			settledStatus = "done"
		}
		w.Status = settledStatus
		w.LastError = ""
		w.RetryCount = 0
		t := now
		w.IdleSince = &t
		sp.changed()
		return
	}
	if errInfo.Message != "" {
		delete(sp.workerBgCheckAt, w.Name)
		delete(sp.workerPendingAck, w.Name)
		// Its agent stopped on a model API error (outage, rate limit, auth,
		// quota, region drift, invalid model...): the turn ended, the work did not.
		waits := sp.retryWaits()
		if errInfo.Region {
			waits = sp.regionRetryWaits()
		}
		if errInfo.Retryable && !sp.st.Settings.Paused && w.RetryCount < len(waits) {
			wait := waits[w.RetryCount]
			w.RetryCount++
			w.Status = "retrying"
			w.LastError = errInfo.Message
			w.IdleSince = nil
			sp.scheduleWorkerRetryLocked(w.Name, wait, errInfo.Message)
			sp.changed()
			log.Printf("worker %s: transient API error (%s); scheduling retry %d/%d in %s", w.Name, errInfo.Message, w.RetryCount, len(waits), wait)
			return
		}
		sp.failWorkerAPIErrorLocked(w, errInfo.Message, summary, w.RetryCount)
		return
	}
	if errorOnly {
		return
	}
	if hasBg {
		sp.cancelWorkerRetryLocked(w.Name)
		sp.initWorkerRetryMapsLocked()
		w.RetryCount = 0
		w.LastError = ""
		w.Status = "waiting"
		w.IdleSince = nil
		sp.workerBgCheckAt[w.Name] = now
		sp.changed()
		log.Printf("worker %s: turn ended with background work active; suppressing mid-turn wake", w.Name)
		if sp.s != nil {
			sp.s.onWorkerSettledQuota(w.Kind)
		}
		return
	}
	sp.cancelWorkerRetryLocked(w.Name)
	delete(sp.workerBgCheckAt, w.Name)
	delete(sp.workerPendingAck, w.Name)
	delete(sp.workerWatchdog, w.Name)
	if foundNew {
		sp.initWorkerRetryMapsLocked()
		curBase := sp.workerBaseline[w.Name]
		if newTurnID != "" {
			curBase.lastTurnID = newTurnID
		}
		if newAssistantAt > curBase.lastAssistantAt {
			curBase.lastAssistantAt = newAssistantAt
		}
		sp.workerBaseline[w.Name] = curBase
	}
	w.RetryCount = 0
	w.LastError = ""
	if settledStatus == "" {
		settledStatus = "idle"
	}
	w.Status = settledStatus
	t := now
	w.IdleSince = &t
	sp.changed()
	if foundNew {
		sp.ingestLocked("worker", w.Thread, w.Name,
			fmt.Sprintf("worker %s finished a turn. Last message:\n%s", w.Name, summary), "", "", w.Name)
		sp.addEntryLocked("event", w.Thread, w.Name+" 完成了一轮", w.Name, "done")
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

func (sp *Super) captureLocalWorkerBaseline(ctx context.Context, w *Worker) workerTurnBaseline {
	var base workerTurnBaseline
	if sp == nil || w == nil || w.PaneID == "" || sp.s == nil || sp.s.herdr == nil {
		return base
	}
	if _, machine := split(w.PaneID); machine != "" {
		return base
	}
	var info struct {
		Agent agentDetail `json:"agent"`
	}
	if sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": w.PaneID}, &info) != nil {
		return base
	}
	if info.Agent.Session == nil && w.Session != "" {
		info.Agent.Session = &struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
		}{Kind: "id", Value: w.Session}
	}
	sp.transcriptsMu.Lock()
	defer sp.transcriptsMu.Unlock()
	if sp.transcripts == nil {
		sp.transcripts = map[string]*transcript{}
	}
	tr := sp.s.transcriptFor(w.Name, w.PaneID, info.Agent, sp.transcripts)
	if tr == nil {
		return base
	}
	tr.update()
	msgs := tr.view()
	base.msgCount = len(msgs)
	for _, m := range msgs {
		if m.Kind == "user" {
			base.userCount++
		}
		if m.TurnID != "" {
			base.lastTurnID = m.TurnID
		}
		if m.Kind == "assistant" && m.StartedAt > base.lastAssistantAt {
			base.lastAssistantAt = m.StartedAt
		}
	}
	return base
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
	if pane, machine := split(w.PaneID); machine != "" {
		// Its transcript lives on that computer: ask its node.
		if c, err := sp.s.herdr.Client(machine); err == nil {
			q := url.Values{}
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
			u := "http://node/api/panes/" + url.PathEscape(pane) + "/last"
			if enc := q.Encode(); enc != "" {
				u += "?" + enc
			}
			fetch := func() (string, string, int64, bool) {
				req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
				resp, err := c.Do(req)
				if err != nil {
					return "", "", 0, false
				}
				var out struct {
					Text      string `json:"text"`
					TurnID    string `json:"turn_id"`
					StartedAt int64  `json:"started_at"`
					Stale     bool   `json:"stale"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&out)
				resp.Body.Close()
				if out.Text != "" {
					return clip(out.Text, 1200), out.TurnID, out.StartedAt, true
				}
				return "", out.TurnID, out.StartedAt, false
			}
			if txt, tid, sat, ok := fetch(); ok {
				return txt, true, tid, sat
			}
			if allowFlushRetry && base.active() {
				if grace := sp.flushGrace(); grace > 0 {
					select {
					case <-ctx.Done():
					case <-time.After(grace):
						if txt, tid, sat, ok := fetch(); ok {
							return txt, true, tid, sat
						}
					}
				}
			}
			if base.active() {
				return "(no new output captured for this turn)", false, "", 0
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
		hasTranscript := false
		if sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": target}, &info) == nil {
			if info.Agent.Session == nil && w.Session != "" {
				info.Agent.Session = &struct {
					Kind  string `json:"kind"`
					Value string `json:"value"`
				}{Kind: "id", Value: w.Session}
			}
			readLocal := func() (string, string, int64, bool, bool) {
				sp.transcriptsMu.Lock()
				defer sp.transcriptsMu.Unlock()
				if sp.transcripts == nil {
					sp.transcripts = map[string]*transcript{}
				}
				tr := sp.s.transcriptFor(w.Name, w.PaneID, info.Agent, sp.transcripts)
				if tr == nil {
					return "", "", 0, false, false
				}
				tr.update()
				msgs := tr.view()
				txt, tid, sat, ok := selectAssistantAfterBaseline(msgs, base)
				if ok {
					return clip(txt, 1200), tid, sat, true, true
				}
				return "", "", 0, false, true
			}
			txt, tid, sat, ok, trFound := readLocal()
			hasTranscript = trFound
			if ok {
				return txt, true, tid, sat
			}
			if trFound && allowFlushRetry && base.active() {
				if grace := sp.flushGrace(); grace > 0 {
					select {
					case <-ctx.Done():
					case <-time.After(grace):
						if txt2, tid2, sat2, ok2, _ := readLocal(); ok2 {
							return txt2, true, tid2, sat2
						}
					}
				}
			}
		}
		if base.active() && (hasTranscript || base.resumed) {
			// Do not fall back to raw terminal lines when a transcript exists or the
			// session was resumed: the screen still holds previous-turn output.
			return "(no new output captured for this turn)", false, "", 0
		}
		if res, err := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0); err == nil {
			return tailLines(res.Text, 14), true, "", 0
		}
	}
	if base.active() {
		return "(no new output captured for this turn)", false, "", 0
	}
	return "(no output captured)", false, "", 0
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

// verifyWorkerPendingAck checks whether a delivered prompt was actually picked
// up by the worker. If Enter was swallowed it sends a single Enter; if the
// prompt was dropped at an empty composer it retries up to 2 times; otherwise
// it alerts the router instead of silently dropping work.
func (sp *Super) verifyWorkerPendingAck(ctx context.Context, w *Worker, ack pendingWorkerDelivery, a liveAgent) {
	if sp == nil || w == nil || sp.s == nil || sp.s.herdr == nil {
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
		return
	}
	// 1. Local transcript check: if user message count grew, the agent received it.
	if _, machine := split(pane); machine == "" {
		curBase := sp.captureLocalWorkerBaseline(ctx, w)
		if curBase.userCount > ack.preUserCnt {
			sp.mu.Lock()
			delete(sp.workerPendingAck, w.Name)
			sp.mu.Unlock()
			return
		}
	} else {
		// Remote worker: if a post-baseline assistant message already arrived, it was consumed.
		sp.mu.Lock()
		base := sp.workerBaseline[w.Name]
		sp.mu.Unlock()
		if _, found, _, _ := sp.lastAssistantWithBaseline(ctx, w, base, false); found {
			sp.mu.Lock()
			delete(sp.workerPendingAck, w.Name)
			sp.mu.Unlock()
			return
		}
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
	if msg := agentStopLine(rr.Text, ""); msg != "" {
		errInfo := classifyWorkerAPIError(msg)
		if !errInfo.Retryable && errInfo.Message != "" {
			sp.mu.Lock()
			if cur := sp.st.Workers[w.Name]; cur == w && !w.Ended && !w.Stopped {
				delete(sp.workerPendingAck, w.Name)
				delete(sp.workerPromptAt, w.Name)
				sp.failWorkerAPIErrorLocked(w, errInfo.Message, "", w.RetryCount)
			}
			sp.mu.Unlock()
			return
		}
	}
	if screenLooksActivelyWorking(rr.Text) || screenAsks(rr.Text) {
		sp.mu.Lock()
		delete(sp.workerPendingAck, w.Name)
		sp.mu.Unlock()
		return
	}
	if screenHasUnsentPrompt(rr.Text, ack.prompt) && !ack.enterSent {
		if e := sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": pane, "keys": []string{"enter"}}, nil); e == nil {
			log.Printf("worker %s: detected unsent prompt in composer on %s; sent enter", w.Name, pane)
			sp.mu.Lock()
			if cur, ok := sp.workerPendingAck[w.Name]; ok {
				cur.enterSent = true
				cur.deliveredAt = time.Now()
				sp.workerPendingAck[w.Name] = cur
			}
			sp.mu.Unlock()
			return
		}
	}
	if ack.attempts < 2 {
		if e := sp.s.herdr.Prompt(ctx, w.Name, ack.prompt); e == nil {
			now := time.Now()
			log.Printf("worker %s: prompt appeared unconsumed after %s; re-delivered (attempt %d/2)", w.Name, sp.ackDelay(), ack.attempts+1)
			sp.mu.Lock()
			if cur, ok := sp.workerPendingAck[w.Name]; ok {
				cur.attempts++
				cur.enterSent = false
				cur.deliveredAt = now
				sp.workerPendingAck[w.Name] = cur
			}
			if b, ok := sp.workerBaseline[w.Name]; ok {
				b.deliveredAt = now
				sp.workerBaseline[w.Name] = b
			}
			sp.workerPromptAt[w.Name] = now
			sp.mu.Unlock()
			return
		}
	}
	// Retries exhausted without confirmation: surface a clear alert to the router.
	sp.mu.Lock()
	delete(sp.workerPendingAck, w.Name)
	if cur := sp.st.Workers[w.Name]; cur == w && !w.Ended && !w.Stopped {
		log.Printf("worker %s: prompt still unconsumed after retries on %s", w.Name, pane)
		sp.ingestLocked("worker", w.Thread, w.Name,
			fmt.Sprintf("worker %s did not appear to start after delivering its prompt (retried %d times); inspect its terminal or resend.", w.Name, ack.attempts), "", "", w.Name)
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
	if w != nil {
		if w.PaneID != "" {
			sp.lastAnswer[w.PaneID] = time.Now()
		}
		if w.Status == "blocked" {
			w.Status = "idle"
		}
		sp.clearWorkerBlockedLocked(w.Name)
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

// answerTrust picks "Yes, I trust this folder" / "Trust and continue" when
// pane shows a folder-trust dialog for dir, the folder Collie started that
// agent in. Under bypass mode, it also safely dismisses Codex's "Hooks need
// review" startup prompt by picking "Continue without trusting" (or Esc skip),
// never trusting unreviewed hooks and never entering the "Review hooks" submenu.
func (sp *Super) answerTrust(ctx context.Context, pane, dir string) bool {
	sp.mu.Lock()
	if sp.lastTrust == nil {
		sp.lastTrust = map[string]time.Time{}
	}
	if time.Since(sp.lastTrust[pane]) < 5*time.Second {
		sp.mu.Unlock()
		return false
	}
	sp.lastTrust[pane] = time.Now()
	ask := sp.st != nil && sp.st.Settings.AskPermissions
	sp.mu.Unlock()

	rr, err := sp.s.herdr.Read(ctx, pane, "detection", "text", 0)
	if err != nil {
		return false
	}
	if (!ask || (dir != "" && dir == sp.routerDir())) && isClaudeSecurityNotesScreen(rr.Text) {
		return sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": pane, "keys": []string{"enter"}}, nil) == nil
	}
	if trustDialogFor(rr.Text, dir, sp.s.tilde(dir)) {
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

// trustDialogFor: the screen asks whether to trust a folder, and names dir
// (as given, with ~, or by its last part: the screen may show the path a
// symlink resolves to).
func trustDialogFor(screen, dir, tilde string) bool {
	if !strings.Contains(strings.ToLower(screen), "trust") || dir == "" {
		return false
	}
	if strings.Contains(screen, dir) || strings.Contains(screen, tilde) {
		return true
	}
	return regexp.MustCompile(`(?m)/` + regexp.QuoteMeta(path.Base(dir)) + `/?\s*$`).MatchString(screen)
}
