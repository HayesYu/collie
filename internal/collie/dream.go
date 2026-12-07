package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Dreaming: while Collie sleeps (nightly, or on demand) a separate session
// reviews what happened since the last dream (the chat with the human and
// Collie's own session logs), tidies memory/, and performs safe environment
// and resource hygiene (silently cleaning provably safe leftovers while only
// inventorying anything risky for the human). Collie then wakes up in a fresh
// session.

const (
	dreamName             = "collie-dream"
	dreamLabel            = "collie · dream"
	activeDreamKVKey      = "active_dream"
	lastDreamOutcomeKVKey = "last_dream_outcome"
)

var (
	dreamLaunchTimeout        = 4 * time.Minute
	dreamPromptTimeout        = 90 * time.Second
	dreamPromptFirstTimeout   = 60 * time.Second
	dreamPromptPoll           = 2 * time.Second
	dreamStaleWorkingSettle   = 6 * time.Second
	dreamRelaunchAfterWorking = 20 * time.Second
	dreamRelaunchStaticMin    = 10 * time.Second
	dreamNightlyRetryWaits    = []time.Duration{5 * time.Minute, 15 * time.Minute}
	dreamMaxLaunchAttempts    = 2

	routerStaleLaunchGrace   = 2 * time.Minute
	routerStaleQuietAfter    = 5 * time.Minute
	routerStaleObserveWindow = 20 * time.Second
	routerStaleReadInterval  = 5 * time.Second
	routerStaleScreenSettle  = 15 * time.Second
	routerStaleLongQuiet     = 15 * time.Minute
	routerStaleLongSettle    = 15 * time.Minute
)

var (
	activeInterruptRe    = regexp.MustCompile(`(?i)\b(esc|ctrl\+c)\s+to\s+(interrupt|cancel)\b`)
	brailleSpinnerRe     = regexp.MustCompile(`^[\x{2801}-\x{28ff}]`)
	activeGlyphSpinnerRe = regexp.MustCompile(`^[✻✽✢✶✳✺✹✸✷◐◓◑◒◔◕]`)
	completedSummaryRe   = regexp.MustCompile(`(?i)\bfor\s+\d+\s*[hms]\b`)
	activeWorkingVerbRe  = regexp.MustCompile(`(?i)\b(working|thinking|pondering|running|interrupting|connecting|loading|compacting|searching|reading|writing|editing|executing|fetching)\b`)
	idlePromptLineRe     = regexp.MustCompile(`(?i)^\s*[❯›>](?:\s*$|\s+(?:try\s+|ask\s+|type\s+|message\s+|what\s+|describe\s+|enter\s+|resend\s+|auto mode:))`)
	idleFooterLineRe     = regexp.MustCompile(`(?i)\?\s*for shortcuts\b|\bshift\+tab to cycle\b|⏎\s*send\b|\bbypass permissions on\b|\baccept edits on\b|\bplan mode on\b|\bauto mode on\b|\b\d{1,3}%\s+context\s+left\b|[·•|]\s*\d{1,3}%\s+left\b`)
	codexPromptLineRe    = regexp.MustCompile(`^\s*›(?:\s*$|\s+\S)`)
	codexNumberedItemRe  = regexp.MustCompile(`^\s*›\s*\d+[.)]\s`)
	codexBootOnlyLineRe  = regexp.MustCompile(`(?i)^(?:booting|starting|loading|initializing|connecting|launching)\b`)
)

func bottomNonEmptyLines(screen string, n int) []string {
	raw := strings.Split(screen, "\n")
	out := make([]string, 0, n)
	for i := len(raw) - 1; i >= 0 && len(out) < n; i-- {
		l := strings.TrimSpace(strings.Trim(strings.TrimSpace(raw[i]), "│┃|"))
		if l == "" || strings.Trim(l, "─━═╭╮╰╯┌┐└┘╌┄┈ ") == "" {
			continue
		}
		out = append(out, l)
	}
	return out
}

// hasWorkingSpinnerTitle reports whether a terminal title starts with an
// animated working spinner (e.g. Braille frames left behind in OSC title).
// Static idle glyphs such as Claude's "✳" are intentionally excluded.
func hasWorkingSpinnerTitle(title string) bool {
	for _, r := range strings.TrimSpace(title) {
		if (r >= 0x2801 && r <= 0x28ff) || (r >= 0x25d0 && r <= 0x25d5) {
			return true
		}
		return false
	}
	return false
}

// screenLooksActivelyWorking reports whether the bottom area of a detection
// screen displays a live working/interrupt cue (as opposed to finished output,
// a static completed-turn summary such as "✻ Worked for 12s", or an active
// interactive approval/question dialog whose footer says "Esc to cancel").
func screenLooksActivelyWorking(screen string) bool {
	matched := false
	for _, l := range bottomNonEmptyLines(screen, 12) {
		if activeInterruptRe.MatchString(l) || brailleSpinnerRe.MatchString(l) {
			matched = true
			break
		}
		if activeGlyphSpinnerRe.MatchString(l) {
			if completedSummaryRe.MatchString(l) &&
				!strings.Contains(l, "…") &&
				!strings.Contains(l, "...") &&
				!strings.Contains(l, "↓") {
				continue
			}
			matched = true
			break
		}
		if strings.HasPrefix(l, "•") || strings.HasPrefix(l, "·") || strings.HasPrefix(l, "*") {
			if _, meta := splitCounters(l); meta != "" {
				matched = true
				break
			}
			if activeWorkingVerbRe.MatchString(l) && (strings.Contains(l, "…") || strings.Contains(l, "...")) {
				matched = true
				break
			}
		}
	}
	if !matched {
		return false
	}
	return !screenAsks(screen)
}

// screenLooksIdle reports whether a pane's screen positively shows an idle
// prompt or shortcut footer with no dialog, no active working cue, no
// background-task footer, and no bare shell prompt.
func screenLooksIdle(screen string) bool {
	if strings.TrimSpace(screen) == "" {
		return false
	}
	if screenAsks(screen) || screenLooksActivelyWorking(screen) || hasBackground(screen) || screenLooksLikeBareShell(screen) {
		return false
	}
	for _, l := range bottomNonEmptyLines(screen, 8) {
		if idlePromptLineRe.MatchString(l) || idleFooterLineRe.MatchString(l) {
			return true
		}
	}
	return false
}

// screenLooksCodexReady reports whether a detection screen positively displays
// a live, idle Codex interactive composer/footer (no dialog, no auth wall, no
// active working spinner, no bare shell prompt).
func screenLooksCodexReady(screen string) bool {
	if strings.TrimSpace(screen) == "" {
		return false
	}
	if screenAsks(screen) || screenLooksActivelyWorking(screen) || hasBackground(screen) || screenLooksLikeBareShell(screen) {
		return false
	}
	if _, authWall := detectCLIAuthWall(screen); authWall {
		return false
	}
	for _, l := range bottomNonEmptyLines(screen, 8) {
		if idleFooterLineRe.MatchString(l) || idlePromptLineRe.MatchString(l) {
			return true
		}
		if codexPromptLineRe.MatchString(l) && !codexNumberedItemRe.MatchString(l) {
			return true
		}
	}
	return false
}

// screenLooksCodexBooting reports whether a Codex detection screen still shows
// startup/booting output (or a bare shell) without any interactive TUI composer.
func screenLooksCodexBooting(screen string) bool {
	if strings.TrimSpace(screen) == "" || screenLooksCodexReady(screen) {
		return false
	}
	if screenLooksLikeBareShell(screen) {
		return true
	}
	lines := bottomNonEmptyLines(screen, 6)
	if len(lines) == 0 {
		return false
	}
	for _, l := range lines {
		if codexBootOnlyLineRe.MatchString(l) {
			return true
		}
	}
	return false
}

func isAgentBlockedWorkingErr(err error) bool {
	var he *HerdrError
	if !errors.As(err, &he) || he.Code != "agent_blocked" {
		return false
	}
	return strings.Contains(strings.ToLower(he.Message), "working")
}

func isDreamRetryableStartErr(err error) bool {
	if err == nil {
		return false
	}
	if isHerdrUnavailableErr(err) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var he *HerdrError
	if errors.As(err, &he) {
		switch he.Code {
		case "agent_not_ready", "agent_not_found":
			return true
		case "agent_blocked":
			return isAgentBlockedWorkingErr(he)
		}
	}
	return false
}

func friendlyDreamStartError(err error) string {
	if err == nil {
		return "整理记忆暂时没能开始，Collie 已先恢复日常对话，稍后可手动再试"
	}
	var he *HerdrError
	if errors.As(err, &he) {
		low := strings.ToLower(he.Message)
		switch he.Code {
		case "agent_blocked":
			if strings.Contains(low, "working") {
				return "整理记忆暂时没能开始：会话状态一直显示忙碌，多次等待并重建会话后仍未恢复空闲，Collie 已先恢复日常对话，稍后可手动再试"
			}
			return "整理记忆暂时没能开始：整理会话停在了一个需要确认的界面，无法自动继续，Collie 已先恢复日常对话"
		case "agent_not_ready", "agent_not_found":
			return "整理记忆暂时没能开始：整理会话启动超时，重试后仍未就绪，Collie 已先恢复日常对话，稍后可手动再试"
		case "machine_offline":
			return "整理记忆暂时没能开始：运行环境暂时离线，Collie 已先恢复日常对话"
		}
	}
	if isHerdrUnavailableErr(err) {
		return "整理记忆暂时没能开始：本地终端服务暂时不可用，Collie 已先恢复日常对话，稍后可手动再试"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "整理记忆暂时没能开始：等待整理会话就绪超时，Collie 已先恢复日常对话，稍后可手动再试"
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return "整理记忆暂时没能开始，Collie 已先恢复日常对话，稍后可手动再试"
	}
	return "整理记忆暂时没能开始：" + msg
}

func (sp *Super) lastCollieReplyAtLocked() time.Time {
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i].Role == "collie" {
			return sp.st.Entries[i].At
		}
	}
	return time.Time{}
}

func (sp *Super) routerStalePane() (string, bool) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.routerWorkingPane, sp.routerStaleWorking
}

// detectRouterStaleWorking distinguishes a genuinely busy router turn from a
// false "working" status (e.g. a leftover spinner glyph in the terminal title
// after an earlier session switch or finished turn).
func (sp *Super) detectRouterStaleWorking(ctx context.Context, live map[string]liveAgent, now time.Time) bool {
	a, alive := live[routerName]
	if !alive || a.Status != "working" || a.Pane == "" {
		sp.mu.Lock()
		sp.routerWorkingSince = time.Time{}
		sp.routerWorkingPane = ""
		sp.routerIdleScreen = screenMark{}
		sp.routerIdleCheckedAt = time.Time{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	sp.mu.Lock()
	if sp.handover != nil || sp.dream != nil {
		sp.routerIdleScreen = screenMark{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	if sp.routerWorkingSince.IsZero() || sp.routerWorkingPane != a.Pane {
		sp.routerWorkingSince = now
		sp.routerWorkingPane = a.Pane
		sp.routerIdleScreen = screenMark{}
		sp.routerIdleCheckedAt = time.Time{}
		sp.routerStaleWorking = false
	}
	if !sp.routerLaunchAt.IsZero() && now.Sub(sp.routerLaunchAt) < routerStaleLaunchGrace {
		sp.routerIdleScreen = screenMark{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	lastReplyAt := sp.lastCollieReplyAtLocked()
	recentTurn := !sp.routerAskedAt.IsZero() && now.Sub(sp.routerAskedAt) < routerStaleQuietAfter
	recentReply := !lastReplyAt.IsZero() && now.Sub(lastReplyAt) < routerStaleQuietAfter
	if recentTurn || recentReply || now.Sub(sp.routerWorkingSince) < routerStaleObserveWindow {
		sp.routerIdleScreen = screenMark{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	if !sp.routerIdleCheckedAt.IsZero() && now.Sub(sp.routerIdleCheckedAt) < routerStaleReadInterval {
		stale := sp.routerStaleWorking
		sp.mu.Unlock()
		return stale
	}
	sp.routerIdleCheckedAt = now
	longQuiet := (sp.routerAskedAt.IsZero() || now.Sub(sp.routerAskedAt) >= routerStaleLongQuiet) &&
		(lastReplyAt.IsZero() || now.Sub(lastReplyAt) >= routerStaleLongQuiet) &&
		(sp.routerLaunchAt.IsZero() || now.Sub(sp.routerLaunchAt) >= routerStaleLongQuiet)
	workingSince := sp.routerWorkingSince
	sp.mu.Unlock()

	if sp.s == nil || sp.s.herdr == nil {
		return false
	}
	res, err := sp.s.herdr.Read(ctx, a.Pane, "detection", "text", 0)
	if err != nil {
		sp.mu.Lock()
		stale := sp.routerStaleWorking
		sp.mu.Unlock()
		return stale
	}
	if screenAsks(res.Text) || screenLooksActivelyWorking(res.Text) || hasBackground(res.Text) {
		sp.mu.Lock()
		sp.routerIdleScreen = screenMark{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	idlePrompt := screenLooksIdle(res.Text)
	spinnerTitleFallback := !idlePrompt && longQuiet && hasWorkingSpinnerTitle(a.TerminalTitle)
	if !idlePrompt && !spinnerTitleFallback {
		sp.mu.Lock()
		sp.routerIdleScreen = screenMark{}
		sp.routerStaleWorking = false
		sp.mu.Unlock()
		return false
	}
	h := progressHash(res.Text)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.routerWorkingPane != a.Pane {
		return false
	}
	if sp.routerIdleScreen.hash != h {
		sp.routerIdleScreen = screenMark{hash: h, since: now}
		sp.routerStaleWorking = false
		return false
	}
	needSettle := routerStaleScreenSettle
	if !idlePrompt {
		needSettle = routerStaleLongSettle
	}
	if now.Sub(sp.routerIdleScreen.since) >= needSettle {
		if !sp.routerStaleWorking {
			log.Printf("router: stale working detected on %s (title=%q, idle_prompt=%v, static=%s, working_since=%s)",
				a.Pane, a.TerminalTitle, idlePrompt, now.Sub(sp.routerIdleScreen.since).Round(time.Second), now.Sub(workingSince).Round(time.Second))
		}
		sp.routerStaleWorking = true
	}
	return sp.routerStaleWorking
}

type activeDreamMarker struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason,omitempty"`
}

type dreamRun struct {
	at        time.Time
	started   bool // the dream session is up and has its prompt
	worked    bool
	idleAt    time.Time
	reason    string
	blockedAt time.Time
	told      bool
}

func (sp *Super) dreaming() bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.dream != nil
}

// dreamInProgress reports whether a live dream session is currently running
// (in-memory sp.dream, or an active_dream SQLite marker that is not merely an
// orphan left over from a prior Hub crash awaiting startup recovery).
func (sp *Super) dreamInProgress() bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	inMem := sp.dream != nil
	pendingRecovery := sp.activeDreamPending
	sp.mu.Unlock()
	if inMem {
		return true
	}
	if pendingRecovery {
		return false
	}
	_, active := sp.loadActiveDream()
	return active
}

func (sp *Super) lastDream() time.Time {
	if sp.db == nil {
		return time.Time{}
	}
	var raw string
	if sp.db.QueryRow(`SELECT v FROM kv WHERE k='last_dream'`).Scan(&raw) == nil {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (sp *Super) setLastDream(t time.Time) {
	if sp.db == nil {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES('last_dream',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, t.Format(time.RFC3339))
}

func (sp *Super) setLastDreamOutcome(outcome string) {
	if sp.db == nil || outcome == "" {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, lastDreamOutcomeKVKey, outcome)
}

func (sp *Super) setActiveDream(at time.Time, reason string) {
	if sp.db == nil {
		return
	}
	b, err := json.Marshal(activeDreamMarker{At: at, Reason: reason})
	if err != nil {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, activeDreamKVKey, string(b))
}

func (sp *Super) clearActiveDream() {
	if sp.db == nil {
		return
	}
	sp.db.Exec(`DELETE FROM kv WHERE k=?`, activeDreamKVKey)
}

func (sp *Super) loadActiveDream() (activeDreamMarker, bool) {
	if sp.db == nil {
		return activeDreamMarker{}, false
	}
	var raw string
	if sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, activeDreamKVKey).Scan(&raw) != nil || strings.TrimSpace(raw) == "" {
		return activeDreamMarker{}, false
	}
	var m activeDreamMarker
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return activeDreamMarker{}, true
	}
	return m, true
}

// recoverActiveDream cleans up any orphan dream workspace left behind if the
// hub restarted mid-dream, clears the SQLite active_dream marker, and advances
// the nightly watermark so a crashed nightly run cannot spin in a loop.
func (sp *Super) recoverActiveDream(ctx context.Context) {
	marker, ok := sp.loadActiveDream()
	if !ok {
		sp.mu.Lock()
		sp.activeDreamPending = false
		sp.mu.Unlock()
		return
	}
	sp.mu.Lock()
	if sp.dream != nil {
		sp.activeDreamPending = false
		sp.mu.Unlock()
		return
	}
	sp.mu.Unlock()

	closed := 0
	if sp.s != nil && sp.s.herdr != nil {
		wss, err := sp.s.herdr.Workspaces(ctx)
		if err != nil {
			// Keep the marker until herdr responds so orphan workspaces are not leaked.
			sp.mu.Lock()
			sp.activeDreamPending = true
			sp.mu.Unlock()
			return
		}
		for _, ws := range wss {
			if _, m := split(ws.ID); ws.Label == dreamLabel && m == "" {
				if sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": ws.ID}, nil) == nil {
					closed++
				}
			}
		}
	}

	sp.clearActiveDream()
	if marker.Reason == "nightly" {
		wm := time.Now()
		if !marker.At.IsZero() && time.Since(marker.At) > 3*time.Hour {
			wm = marker.At
		}
		if sp.lastDream().Before(wm) {
			sp.setLastDream(wm)
		}
	}
	sp.setLastDreamOutcome("recovered")
	sp.mu.Lock()
	sp.activeDreamPending = false
	if closed > 0 {
		sp.routerLaunchAt = time.Time{}
		sp.addSilentEntryLocked("event", mainThread, "Hub 重启后已自动清理上次未完成的整理记忆工作区", "", "info")
	}
	sp.mu.Unlock()
	log.Printf("dream: recovered active_dream marker after hub restart (closed=%d, reason=%s)", closed, marker.Reason)
}

// dreamAtLocked parses the nightly time ("04:00" by default; "off" disables).
func (sp *Super) dreamAtLocked() (h, m int, ok bool) {
	v := sp.st.Settings.DreamAt
	if v == "" {
		v = "04:00"
	}
	if v == "off" {
		return 0, 0, false
	}
	if _, err := fmt.Sscanf(v, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 4, 0, true
	}
	return h, m, true
}

// nextDream is when the nightly dream is due next (zero when off).
func (sp *Super) nextDream(now time.Time) time.Time {
	sp.mu.Lock()
	h, m, ok := sp.dreamAtLocked()
	sp.mu.Unlock()
	if !ok {
		return time.Time{}
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	if !sp.lastDream().Before(t) || now.After(t.Add(3*time.Hour)) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

// somethingHappenedLocked: was there any conversation since t?
func (sp *Super) somethingHappenedLocked(t time.Time) bool {
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e.At.Before(t) {
			return false
		}
		if e.Role == "user" || e.Role == "collie" {
			return true
		}
	}
	return false
}

// nightlyDreamWindowEndLocked returns the end of today's 3-hour nightly dream
// window (zero when dreaming is disabled).
func (sp *Super) nightlyDreamWindowEndLocked(now time.Time) time.Time {
	h, m, ok := sp.dreamAtLocked()
	if !ok {
		return time.Time{}
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	return t.Add(3 * time.Hour)
}

// checkDream runs every tick: drives a dream in progress, or starts the nightly one.
func (sp *Super) checkDream(ctx context.Context, live map[string]liveAgent, queued, routerStale bool) {
	sp.mu.Lock()
	d := sp.dream
	pendingRecovery := sp.activeDreamPending
	sp.mu.Unlock()
	if pendingRecovery && d == nil {
		sp.recoverActiveDream(ctx)
	}
	if d != nil {
		sp.driveDream(ctx, d, live)
		return
	}
	now := time.Now()
	next := sp.nextDream(now)
	if next.IsZero() || now.Before(next) || now.After(next.Add(3*time.Hour)) {
		return
	}
	a, alive := live[routerName]
	sp.mu.Lock()
	if !sp.dreamRetryAfter.IsZero() && now.Before(sp.dreamRetryAfter) {
		sp.mu.Unlock()
		return
	}
	routerBusy := alive && a.Status != "idle" && a.Status != "done" && !(a.Status == "working" && routerStale)
	askedBusy := (!sp.routerAskedAt.IsZero() && !routerStale) || sp.routerRetrying
	busy := sp.handover != nil || sp.isHubUpdatingLocked() || sp.st.Settings.Paused || queued || askedBusy || routerBusy
	happened := sp.somethingHappenedLocked(sp.lastDream())
	sp.mu.Unlock()
	if busy {
		return
	}
	if !happened {
		sp.setLastDream(now) // a quiet day: nothing to dream about
		sp.setLastDreamOutcome("skipped")
		return
	}
	if alive && a.Status == "working" && routerStale {
		log.Printf("dream: router %s appears stale-working (title=%q); proceeding with nightly dream", a.Pane, a.TerminalTitle)
	}
	sp.StartDream(ctx, "nightly")
}

// StartDream puts Collie to sleep and starts the dream session.
func (sp *Super) StartDream(ctx context.Context, reason string) error {
	sp.mu.Lock()
	if sp.isHubUpdatingLocked() {
		sp.mu.Unlock()
		return errors.New("Hub 正在更新重启，请稍后再整理记忆")
	}
	if sp.dream != nil || sp.handover != nil {
		sp.mu.Unlock()
		return errors.New("Collie 正在整理记忆")
	}
	at := time.Now()
	sp.dream = &dreamRun{at: at, reason: reason}
	kind := sp.st.Settings.RouterKind
	args := sp.dreamArgsLocked()
	if reason != "nightly" {
		sp.dreamRetryAfter = time.Time{}
		sp.dreamNightlyRetries = 0
		sp.dreamRetryDay = ""
	}
	var entry *Entry
	if reason != "nightly" {
		entry = sp.addSilentEntryLocked("event", mainThread, "Collie 睡一会儿，回顾最近的对话、整理记忆（做梦）", "", "info")
	}
	sp.mu.Unlock()
	sp.setActiveDream(at, reason)

	go func() {
		bg, cancel := context.WithTimeout(context.Background(), dreamLaunchTimeout)
		defer cancel()
		var preDreamRef string
		fail := func(err error) {
			log.Printf("dream (%s): %v", reason, err)
			sp.closeDreamWorkspaces(context.Background())
			sp.clearActiveDream()
			retryScheduled := false
			sp.mu.Lock()
			sp.dream = nil
			sp.routerLaunchAt = time.Time{}
			sp.resetRouterTurnStateLocked()
			sp.resetRouterBaselineLocked(true)
			skipEnsureRouter := sp.isHubUpdatingLocked() || sp.hasReadyPendingUpdateLocked()
			if reason == "nightly" && isDreamRetryableStartErr(err) {
				nowFail := time.Now()
				today := nowFail.Format("2006-01-02")
				if sp.dreamRetryDay != today {
					sp.dreamRetryDay = today
					sp.dreamNightlyRetries = 0
				}
				if sp.dreamNightlyRetries < len(dreamNightlyRetryWaits) {
					wait := dreamNightlyRetryWaits[sp.dreamNightlyRetries]
					if winEnd := sp.nightlyDreamWindowEndLocked(nowFail); !winEnd.IsZero() && nowFail.Add(wait).Before(winEnd) {
						sp.dreamNightlyRetries++
						sp.dreamRetryAfter = nowFail.Add(wait)
						retryScheduled = true
						log.Printf("dream: nightly start deferred (%d/%d), retrying in %s", sp.dreamNightlyRetries, len(dreamNightlyRetryWaits), wait)
					}
				}
			}
			if !retryScheduled {
				if reason == "nightly" {
					sp.dreamRetryAfter = time.Time{}
					sp.dreamNightlyRetries = 0
					sp.dreamRetryDay = ""
				}
				sp.addSilentEntryLocked("event", mainThread, friendlyDreamStartError(err), "", "error")
			}
			sp.mu.Unlock()
			if !retryScheduled {
				if reason == "nightly" {
					// Always advance nightly watermark on final failure to avoid a 2-minute retry spin.
					sp.setLastDream(time.Now())
				}
				sp.setLastDreamOutcome("failed")
			}
			if !skipEnsureRouter {
				sp.ensureRouter(context.Background())
			}
			sp.notifyPendingUpdateWake()
		}
		// Collie's current session ends here; its log is part of what gets reviewed.
		var routerPane string
		if live, ok := sp.liveAgents(bg); ok {
			if a, ok := live[routerName]; ok {
				routerPane = a.Pane
				if a.Session != "" {
					k := normalizeRouterLiveKind(a.Kind)
					e := &Ended{Kind: k, Cwd: sp.routerDir(), Name: routerName, Session: a.Session, Ended: time.Now(),
						Title: "Collie · 做梦前的会话（" + time.Now().Format("01-02 15:04") + "）"}
					sp.s.remember(e)
					preDreamRef = "h:" + e.ID
					if entry != nil {
						sp.mu.Lock()
						entry.Ref = preDreamRef
						sp.changedLocked()
						sp.mu.Unlock()
					}
				}
			}
		}
		sp.closeRouterWorkspaces(bg, routerPane)
		sp.closeDreamWorkspaces(bg)
		sp.mu.Lock()
		sp.resetRouterTurnStateLocked()
		sp.resetRouterBaselineLocked(true)
		sp.mu.Unlock()
		if err := sp.writeRouterFiles(); err != nil {
			log.Printf("router files: %v", err)
		}
		if err := sp.writeDreamInput(); err != nil {
			fail(err)
			return
		}
		os.MkdirAll(filepath.Join(sp.routerDir(), "dreams"), 0o700)
		dreamKind := kinds[kind]
		if dreamKind == "" {
			dreamKind = kind
		}
		migrate := ""
		if sp.legacyMemory() {
			migrate = "\nFirst: " + migrateNote + "\n"
		}
		sp.mu.Lock()
		askPerms := sp.st.Settings.AskPermissions
		sp.mu.Unlock()
		prompt := renderDreamPrompt(journalName(at), sp.cliBin(), upFrontBudget>>10, migrate, askPerms)
		if err := sp.launchAndPromptDream(bg, dreamKind, args, prompt); err != nil {
			fail(err)
			return
		}
		sp.mu.Lock()
		if sp.dream != nil {
			sp.dream.started = true
		}
		if reason == "nightly" {
			sp.dreamRetryAfter = time.Time{}
			sp.dreamNightlyRetries = 0
			sp.dreamRetryDay = ""
			if entry == nil {
				sp.addSilentEntryLocked("event", mainThread, "Collie 睡一会儿，回顾最近的对话、整理记忆（做梦）", preDreamRef, "info")
			}
		}
		sp.mu.Unlock()
	}()
	return nil
}

func (sp *Super) launchAndPromptDream(ctx context.Context, dreamKind string, args []string, prompt string) error {
	if sp.s == nil || sp.s.herdr == nil {
		return errors.New("herdr unavailable")
	}
	attempts := dreamMaxLaunchAttempts
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			if lastErr != nil {
				return lastErr
			}
			return ctx.Err()
		}
		if attempt > 0 {
			log.Printf("dream: relaunching clean dream session (attempt %d/%d, prev=%v)", attempt+1, attempts, lastErr)
		}
		sp.closeDreamWorkspaces(ctx)
		paneID, _, err := sp.s.startAgent(ctx, "", dreamKind, dreamName, sp.routerDir(), dreamLabel, args)
		if err != nil {
			var he *HerdrError
			if !(errors.As(err, &he) && he.Code == "agent_not_ready") {
				lastErr = err
				if isDreamRetryableStartErr(err) && attempt+1 < attempts {
					continue
				}
				return err
			}
		}
		timeout := dreamPromptTimeout
		if attempt+1 < attempts && dreamPromptFirstTimeout > 0 && dreamPromptFirstTimeout < timeout {
			timeout = dreamPromptFirstTimeout
		}
		err, relaunch := sp.promptDreamSession(ctx, paneID, prompt, timeout, attempt+1 < attempts)
		if err == nil {
			return nil
		}
		lastErr = err
		if !relaunch || attempt+1 >= attempts {
			return err
		}
	}
	return lastErr
}

func (sp *Super) promptDreamSession(ctx context.Context, paneID, prompt string, timeout time.Duration, canRelaunch bool) (error, bool) {
	deadline := time.Now().Add(timeout)
	poll := dreamPromptPoll
	if poll <= 0 {
		poll = 2 * time.Second
	}
	var (
		workingSince time.Time
		lastHash     string
		hashSince    time.Time
		lastErr      error
	)
	for {
		err := sp.s.herdr.Prompt(ctx, dreamName, prompt)
		if err == nil {
			return nil, false
		}
		lastErr = err
		var he *HerdrError
		if !errors.As(err, &he) {
			return err, isHerdrUnavailableErr(err) && canRelaunch
		}
		now := time.Now()
		pane := paneID
		if pane == "" {
			pane = sp.s.herdr.paneOfName(ctx, dreamName)
		}
		switch he.Code {
		case "agent_not_ready", "agent_not_found":
			workingSince = time.Time{}
			lastHash = ""
			hashSince = time.Time{}
			if pane != "" {
				sp.trustOwnDir(ctx, pane)
			}
		case "agent_blocked":
			if isAgentBlockedWorkingErr(he) {
				if workingSince.IsZero() {
					workingSince = now
				}
				if pane != "" {
					if rr, rerr := sp.s.herdr.Read(ctx, pane, "detection", "text", 0); rerr == nil {
						h := progressHash(rr.Text)
						if h != lastHash {
							lastHash = h
							hashSince = now
						}
						if screenLooksIdle(rr.Text) && now.Sub(hashSince) >= dreamStaleWorkingSettle {
							if derr := sp.s.herdr.PromptPaneDirect(ctx, pane, prompt); derr == nil {
								log.Printf("dream: recovered from stale working status on %s via direct dispatch", pane)
								return nil, false
							} else {
								lastErr = derr
							}
						}
						if canRelaunch && now.Sub(workingSince) >= dreamRelaunchAfterWorking && now.Sub(hashSince) >= dreamRelaunchStaticMin {
							return lastErr, true
						}
					} else if canRelaunch && now.Sub(workingSince) >= dreamRelaunchAfterWorking {
						return lastErr, true
					}
				} else if canRelaunch && now.Sub(workingSince) >= dreamRelaunchAfterWorking {
					return lastErr, true
				}
			} else {
				workingSince = time.Time{}
				lastHash = ""
				hashSince = time.Time{}
				if pane != "" && sp.answerTrust(ctx, pane, sp.routerDir()) {
					log.Printf("dream: trusted router directory %s on %s", sp.routerDir(), pane)
				}
			}
		default:
			return err, false
		}
		if now.After(deadline) || ctx.Err() != nil {
			return lastErr, canRelaunch && isDreamRetryableStartErr(lastErr)
		}
		select {
		case <-ctx.Done():
			return lastErr, false
		case <-time.After(poll):
		}
	}
}

func (sp *Super) driveDream(ctx context.Context, d *dreamRun, live map[string]liveAgent) {
	sp.mu.Lock()
	started := d.started
	sp.mu.Unlock()
	if !started {
		if time.Since(d.at) > 5*time.Minute { // the launcher goroutine is stuck
			sp.finishDream(ctx, d, false)
		}
		return
	}
	a, alive := live[dreamName]
	if alive && a.Status == "blocked" {
		if a.Pane != "" && sp.s != nil && sp.s.herdr != nil {
			sp.trustOwnDir(ctx, a.Pane)
		}
		sp.mu.Lock()
		if d.blockedAt.IsZero() {
			d.blockedAt = time.Now()
		} else if !d.told && time.Since(d.blockedAt) > time.Minute {
			d.told = true
			sp.addSilentEntryLocked("event", mainThread, "Collie 整理记忆时停在一个确认上，点这里看看", dreamName, "blocked")
		}
		sp.mu.Unlock()
	} else {
		sp.mu.Lock()
		d.blockedAt = time.Time{}
		sp.mu.Unlock()
	}
	sp.mu.Lock()
	switch {
	case alive && a.Status == "working":
		d.worked, d.idleAt = true, time.Time{}
	case alive && (a.Status == "idle" || a.Status == "done") && d.idleAt.IsZero():
		d.idleAt = time.Now()
	}
	worked, idleAt := d.worked, d.idleAt
	sp.mu.Unlock()
	wait := time.Since(d.at)
	switch {
	case worked && !idleAt.IsZero() && time.Since(idleAt) > 6*time.Second:
		sp.finishDream(ctx, d, true)
	case !alive && worked, wait > 25*time.Minute, !worked && !idleAt.IsZero() && time.Since(idleAt) > 2*time.Minute:
		sp.finishDream(ctx, d, worked)
	}
}

func appendDreamVolumeStats(journalPath, statsLine string) {
	if journalPath == "" || strings.TrimSpace(statsLine) == "" {
		return
	}
	b, err := os.ReadFile(journalPath)
	if err != nil {
		return
	}
	content := string(b)
	for _, raw := range strings.Split(content, "\n") {
		l := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), ">-*• "))
		if isDreamStatsLine(l) {
			return
		}
	}
	if len(content) > 0 && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += statsLine + "\n"
	_ = os.WriteFile(journalPath, []byte(content), 0o600)
}

func (sp *Super) finishDream(ctx context.Context, d *dreamRun, ok bool) {
	sp.closeDreamWorkspaces(ctx)
	sp.clearActiveDream()
	sp.refreshTasksIndex()
	audit := sp.auditMemoryBudget()
	statsLine := audit.dreamStatsLine()
	log.Printf("dream memory audit (ok=%v): %s", ok, statsLine)
	summary := ""
	if ok {
		sp.setLastDream(time.Now())
		sp.setLastDreamOutcome("ok")
		journal := filepath.Join(sp.routerDir(), "dreams", journalName(d.at)+".md")
		summary = dreamSummary(journal)
		appendDreamVolumeStats(journal, statsLine)
	} else {
		if d != nil && d.reason == "nightly" {
			// Advance nightly watermark on failure too so the 3-hour window does not spin every 2 minutes.
			sp.setLastDream(time.Now())
		}
		sp.setLastDreamOutcome("failed")
	}
	sp.mu.Lock()
	sp.dream = nil
	sp.dreamRetryAfter = time.Time{}
	sp.dreamNightlyRetries = 0
	sp.dreamRetryDay = ""
	sp.routerLaunchAt = time.Time{}
	if ok {
		sp.routerPrevUnflushed = nil
	}
	sp.resetRouterTurnStateLocked()
	sp.resetRouterBaselineLocked(true)
	skipEnsureRouter := sp.isHubUpdatingLocked() || sp.hasReadyPendingUpdateLocked()
	// Dreaming is strictly silent: never emit proactive "collie" messages or
	// push Feishu/Lark/webhook notifications that could wake the human. Any
	// skill candidates, skill fixes, or flagged anomalies stay recorded in
	// dreams/<date>.md for daytime routines and the Memory view to surface.
	switch {
	case !ok:
		sp.addSilentEntryLocked("event", mainThread, "这次整理记忆没有完成，Collie 先醒过来了", "", "error")
	case summary != "":
		sp.addSilentEntryLocked("event", mainThread, "Collie 醒了。整理记忆："+summary, "", "info")
	default:
		sp.addSilentEntryLocked("event", mainThread, "Collie 醒了，记忆整理好了", "", "info")
	}
	sp.mu.Unlock()
	if !skipEnsureRouter {
		sp.ensureRouter(ctx)
	}
	sp.notifyPendingUpdateWake()
}

// dreamSummary is the journal's first line of prose.
// Explicit prefixes for machine-parsed dream journal lines (bilingual CN/EN).
const (
	dreamSkillsPrefix      = "可做成 skill："
	dreamSkillsPrefixEN    = "Skill candidates:"
	dreamFixPrefix         = "可改进 skill："
	dreamFixPrefixEN       = "Skills to fix:"
	dreamAttentionPrefixZH = "待关注："
	dreamAttentionPrefixEN = "Attention:"
)

// journalName names one dream's journal: one file per run, so the hub reads
// this run's summary, never an earlier one's from the same day.
func journalName(at time.Time) string { return at.Format("2006-01-02-1504") }

// dreamArgsLocked: dreaming runs as Collie's agent but on the model its
// workers use. Collie itself is tuned for quick routing; tidying memory is
// judgement work that runs once a day with nobody waiting.
func (sp *Super) dreamArgsLocked() []string {
	st := sp.st.Settings
	var args []string
	if st.WorkerModel == "" || kinds[st.RouterKind] == "" || kinds[st.WorkerKind] != kinds[st.RouterKind] {
		args = sp.routerBaseArgsLocked()
	} else {
		args = append(append([]string{}, st.RouterArgs...), modelArgs(st.RouterKind, st.WorkerModel, st.WorkerEffort)...)
		args = withBypass(args, st.RouterKind, st.AskPermissions)
	}
	if kinds[st.RouterKind] == "claude" && sp.dir != "" {
		// Unattended dream retains read-only disk/git inventory tools even
		// though the router's own .claude/settings.json omits them.
		args = append(args, "--allowedTools", strings.Join(collieAllow(sp.bin, memoryRules(sp.routerDir())...), ","))
	}
	return args
}

func trimDreamPrefix(line, prefix string) (string, bool) {
	if s, ok := strings.CutPrefix(line, prefix); ok {
		return strings.TrimRight(strings.TrimSpace(s), "。."), true
	}
	if len(line) >= len(prefix) && strings.EqualFold(line[:len(prefix)], prefix) {
		return strings.TrimRight(strings.TrimSpace(line[len(prefix):]), "。."), true
	}
	return "", false
}

// dreamLine is what the journal's line starting with prefix lists, or "".
func dreamLine(path, prefix string) string {
	return dreamLineAny(path, prefix)
}

func dreamLineAny(path string, prefixes ...string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for i, l := range strings.Split(string(b), "\n") {
		if i > 8 {
			break // it is up top, not in the reasons below
		}
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), ">-* "))
		for _, prefix := range prefixes {
			if s, ok := trimDreamPrefix(l, prefix); ok {
				return s
			}
		}
	}
	return ""
}

func isDreamStructuredLine(l string) bool {
	for _, p := range []string{dreamSkillsPrefix, dreamSkillsPrefixEN, dreamFixPrefix, dreamFixPrefixEN} {
		if _, ok := trimDreamPrefix(l, p); ok {
			return true
		}
	}
	return false
}

func dreamSummary(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "#") {
			continue
		}
		l = strings.TrimSpace(strings.TrimLeft(l, ">-* "))
		if l == "" || isDreamStructuredLine(l) || isDreamStatsLine(l) {
			continue // the title; the skills and hub stats, kept out of summary
		}
		if r := []rune(l); len(r) > 160 {
			l = string(r[:160]) + "…"
		}
		return l
	}
	return ""
}

func (sp *Super) closeDreamWorkspaces(ctx context.Context) {
	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	sp.closeWorkspaces(ctx, dreamLabel)
	sp.s.herdr.ForgetName(dreamName)
}

func (sp *Super) closeWorkspaces(ctx context.Context, label string) {
	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	wss, err := sp.s.herdr.Workspaces(ctx)
	if err != nil {
		return
	}
	for _, ws := range wss {
		if _, m := split(ws.ID); ws.Label == label && m == "" {
			sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": ws.ID}, nil)
		}
	}
}

// writeDreamInput condenses what happened since the last dream into dream/input.md.
func (sp *Super) writeDreamInput() error {
	since := sp.lastDream()
	var b strings.Builder
	fmt.Fprintf(&b, "# What happened since the last dream (%s)\n\n", func() string {
		if since.IsZero() {
			return "never"
		}
		return since.Format("2006-01-02 15:04")
	}())

	b.WriteString("## Chat with the human and Collie's event log\n\n")
	sp.mu.Lock()
	var lines []string
	var applauded []*Entry
	var downvoted []*Entry
	downvotedSeen := map[string]bool{}
	entryByID := make(map[string]*Entry, len(sp.st.Entries))
	for _, e := range sp.st.Entries {
		if e != nil && e.ID != "" {
			entryByID[e.ID] = e
		}
	}
	correctionsByTarget := map[string][]*Entry{}
	for _, e := range sp.st.Entries {
		if e == nil || e.At.Before(since) {
			continue
		}
		who := map[string]string{"user": "human", "collie": "Collie"}[e.Role]
		if who == "" {
			who = "event"
		}
		var feedbackTags strings.Builder
		if e.Role == "collie" && e.Claps > 0 {
			fmt.Fprintf(&feedbackTags, " [claps:%d]", e.Claps)
			cp := *e
			applauded = append(applauded, &cp)
		}
		if e.Role == "collie" && e.Downvoted {
			feedbackTags.WriteString(" [downvoted]")
			if !downvotedSeen[e.ID] {
				downvotedSeen[e.ID] = true
				cp := *e
				downvoted = append(downvoted, &cp)
			}
		}
		if e.Role == "user" && e.Re != nil {
			if targetID := strings.TrimSpace(e.Re.Entry); targetID != "" {
				cp := *e
				correctionsByTarget[targetID] = append(correctionsByTarget[targetID], &cp)
				if target := entryByID[targetID]; target != nil && target.Role == "collie" && target.Downvoted && !downvotedSeen[target.ID] {
					downvotedSeen[target.ID] = true
					tcp := *target
					downvoted = append(downvoted, &tcp)
				}
			}
		}
		lines = append(lines, fmt.Sprintf("- %s %s%s: %s", e.At.Format("01-02 15:04"), who, feedbackTags.String(), clip(oneLine(e.Text), 600)))
	}
	sp.mu.Unlock()
	if len(lines) > 500 {
		lines = lines[len(lines)-500:]
	}
	b.WriteString(strings.Join(lines, "\n"))
	if len(applauded) > 0 {
		sort.SliceStable(applauded, func(i, j int) bool {
			if applauded[i].Claps != applauded[j].Claps {
				return applauded[i].Claps > applauded[j].Claps
			}
			return applauded[i].At.After(applauded[j].At)
		})
		if len(applauded) > 8 {
			applauded = applauded[:8]
		}
		b.WriteString("\n\n### Replies the human applauded (positive feedback signal)\n\n")
		for _, e := range applauded {
			fmt.Fprintf(&b, "- [claps:%d] %s: %s\n", e.Claps, e.At.Format("01-02 15:04"), clip(oneLine(e.Text), 240))
		}
	}
	if len(downvoted) > 0 {
		sort.SliceStable(downvoted, func(i, j int) bool {
			if !downvoted[i].At.Equal(downvoted[j].At) {
				return downvoted[i].At.After(downvoted[j].At)
			}
			return idNum(downvoted[i].ID) > idNum(downvoted[j].ID)
		})
		if len(downvoted) > 8 {
			downvoted = downvoted[:8]
		}
		b.WriteString("\n\n### Replies the human downvoted (negative feedback / correction signal)\n\n")
		for _, e := range downvoted {
			fmt.Fprintf(&b, "- [downvoted] %s: %s\n", e.At.Format("01-02 15:04"), clip(oneLine(e.Text), 240))
			notes := correctionsByTarget[e.ID]
			if len(notes) > 3 {
				notes = notes[len(notes)-3:]
			}
			for _, u := range notes {
				fmt.Fprintf(&b, "  - human correction (%s): %s\n", u.At.Format("01-02 15:04"), clip(oneLine(u.Text), 240))
			}
		}
	}
	if noteAudit := sp.auditNoteReadRates(time.Now()).formatDreamSection(); noteAudit != "" {
		b.WriteString("\n\n")
		b.WriteString(strings.TrimRight(noteAudit, "\n"))
	}
	b.WriteString("\n\n## Collie's own sessions (its reasoning and the commands it ran)\n")

	history.Lock()
	sp.s.loadHistory()
	var sess []*Ended
	for _, h := range history.list {
		if h.Name == routerName && h.Ended.After(since) {
			sess = append(sess, h)
		}
	}
	history.Unlock()
	sort.Slice(sess, func(i, j int) bool { return sess[i].Ended.Before(sess[j].Ended) })
	const budget = 240 << 10
	var parts []dreamSessionPart
	for _, h := range sess {
		path, format := sp.s.findTranscript(h.Kind, "id", h.Session, "", "")
		if path == "" {
			continue
		}
		tr := newTranscript(path, format)
		tr.update()
		var p strings.Builder
		tag := ""
		if h.Unflushed {
			tag = " [unflushed — rotated without memory handover]"
		}
		fmt.Fprintf(&p, "\n### %s (ended %s)%s\n\n", h.Title, h.Ended.Format("01-02 15:04"), tag)
		for _, m := range tr.msgs {
			switch m.Kind {
			case "user":
				fmt.Fprintf(&p, "IN: %s\n\n", clip(m.Text, 1500))
			case "assistant":
				fmt.Fprintf(&p, "COLLIE: %s\n\n", clip(m.Text, 1500))
			case "tool":
				fmt.Fprintf(&p, "TOOL %s: %s → %s\n\n", m.Name, clip(oneLine(m.Input), 300), clip(oneLine(m.Output), 300))
			}
		}
		parts = append(parts, dreamSessionPart{text: p.String(), unflushed: h.Unflushed})
	}
	kept, omitted := selectDreamSessionParts(parts, budget)
	if omitted > 0 {
		fmt.Fprintf(&b, "\n(%d older sessions left out for length.)\n", omitted)
	}
	for _, p := range kept {
		b.WriteString(p)
	}
	if len(parts) == 0 {
		b.WriteString("\n(no session logs found)\n")
	}
	dir := filepath.Join(sp.routerDir(), "dream")
	os.MkdirAll(dir, 0o700)
	return os.WriteFile(filepath.Join(dir, "input.md"), []byte(b.String()), 0o600)
}

type dreamSessionPart struct {
	text      string
	unflushed bool
}

// selectDreamSessionParts chooses chronological session logs within budget,
// prioritizing unflushed sessions (lightweight idle rotations that skipped
// memory handover) before filling remaining capacity with newest flushed logs.
func selectDreamSessionParts(parts []dreamSessionPart, budget int) (kept []string, omitted int) {
	if len(parts) == 0 {
		return nil, 0
	}
	selected := make([]bool, len(parts))
	total := 0
	keptCount := 0
	for i := len(parts) - 1; i >= 0; i-- {
		if !parts[i].unflushed {
			continue
		}
		n := len(parts[i].text)
		if total+n > budget && keptCount > 0 {
			continue
		}
		selected[i] = true
		if n > budget {
			total += budget
		} else {
			total += n
		}
		keptCount++
	}
	for i := len(parts) - 1; i >= 0; i-- {
		if selected[i] || parts[i].unflushed {
			continue
		}
		n := len(parts[i].text)
		if total+n > budget && keptCount > 0 {
			break
		}
		selected[i] = true
		if n > budget {
			total += budget
		} else {
			total += n
		}
		keptCount++
	}
	kept = make([]string, 0, keptCount)
	for i, p := range parts {
		if !selected[i] {
			continue
		}
		txt := p.text
		if len(txt) > budget {
			txt = "…(start cut)…\n" + txt[len(txt)-budget:]
		}
		kept = append(kept, txt)
	}
	return kept, len(parts) - len(kept)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func renderDreamPrompt(date, bin string, budgetKB int, migrate string, askPermissions bool) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	hygienePerms := "Permissions mode is bypass: only run cleanup commands that execute non-interactively without confirmation prompts (if any command would prompt, skip deletion and record it as read-only inventory instead)."
	if askPermissions {
		hygienePerms = "Permissions mode is ask-before-tool (unattended): do NOT run destructive/write cleanup commands (such as `git worktree remove`/`prune` or `rm`) that could block on an approval prompt — skip silent deletion and perform read-only inventory only."
	}
	return strings.NewReplacer(
		"{{DATE}}", date,
		"{{BIN}}", bin,
		"{{BUDGET}}", fmt.Sprint(budgetKB),
		"{{MIGRATE}}", migrate,
		"{{HYGIENE_PERMS}}", hygienePerms,
	).Replace(dreamPrompt)
}

const dreamPrompt = `Scheduled offline memory-maintenance session (not a live user-routing turn). Do not follow the live routing loop in CLAUDE.md/AGENTS.md/GEMINI.md — act solely as Collie's offline memory keeper while Collie sleeps (do not message the human or spawn workers). Refer to ROUTER.md only for memory/ layout and to deduplicate instructions.md; your job is tidying memory/ and doing a safe environment & resource hygiene pass. Your inputs, all in this directory:
- memory/: Collie's memory, laid out as ROUTER.md describes.
- dream/input.md: what happened since the last dream: the chat with the human (including applauded replies tagged [claps:N] and downvoted replies tagged [downvoted]), the 30-day note read audit (listing unread cold notes), and Collie's own session logs.
- dreams/: earlier dream journals, if any.
Run ` + "`{{BIN}} list`" + ` to see which agents and active timers are actually still around.
{{MIGRATE}}
Tidy memory/. Every session reads the up-front files (instructions.md, notes/index.md, tasks/index.md; tasks/index.md and messages.md are maintained by the hub, with messages.md counted separately) before anything else, so each line there has to earn its place: keep them under ~{{BUDGET}} KB together, and smaller is better.
1. Archive tasks conservatively (when in doubt, keep open): move a task into ` + "`tasks/done/`" + ` (with a closing line on how it ended) ONLY when logs or the task file show clear closure evidence (explicit human sign-off/abandonment or verified final deliverable with no follow-up). Hard redline — NEVER auto-archive a task into ` + "`tasks/done/`" + ` if any linked worker is still running or recently hibernated/idle awaiting human decision, if the task is still in read-only triage/diagnosis/proposal phase, if an unresolved decision card (` + "`pending`" + `) exists for it, or if an enabled timer is attached to it (a missing or hibernated worker in ` + "`{{BIN}} list`" + ` is NOT closure evidence). For long-stalled tasks without clear closure evidence, leave the file in ` + "`tasks/`" + ` and only suggest closing it in tonight's dream journal (for the morning brief); update stale facts that the logs show have changed.
1b. Keep open tasks lean and single-purpose (without deleting active work): inspect every open ` + "`memory/tasks/<slug>.md`" + ` (do not hand-edit hub-maintained ` + "`tasks/index.md`" + `). Never delete or auto-archive an open task file merely because it tracks a single worker; instead, split or slim any open task exceeding 1.5 KB or bundling multiple goals down to a ≤1 KB pointer (goal, worker/timer pointers, next step), move verbose progress logs/history into ` + "`notes/archive/<topic>-history.md`" + `, and move umbrella plans or work queues into ` + "`notes/<topic>.md`" + ` or ` + "`okr.md`" + `.
2. Rewrite instructions.md line by line. Each line is one concise rule or preference (one short sentence): what to do, not why, not the incidents behind it, not the steps. Move the steps, examples, dates and history into the note the line points to ("see notes/x.md" / "见 notes/x.md"). Remove directly (exempt from rule 6): recurring automation already backed by an active timer and a notes/ workflow (schedule lives in the timer, how-to in the note), and rules already fully covered or internalized by ROUTER.md or an installed skill. Prune or merge "(inferred)" entries once internalized into ROUTER.md or a skill, moved into notes/, or no longer needed. Merge only duplicates that say the same thing — keep one standing rule or redline per short bullet, prefer deleting outdated items, and never pack distinct active rules into a dense comma-separated paragraph (hard constraints buried in long paragraphs get missed when scanning).
3. Look for patterns that only show across sessions — and route them to two distinct places (each backed by the logs and seen more than once):
   - Human preferences & style: requests the human repeats, corrections they keep making, preferences they never stated outright, replies the human applauded (` + "`[claps:N]`" + ` under "Replies the human applauded" — positive signals of the style, format, or level of detail they value), and style/tone takeaways from replies the human downvoted (` + "`[downvoted]`" + ` under "Replies the human downvoted", along with any linked correction note). Write only durable human preferences, tone, or workflow conventions into ` + "`instructions.md`" + ` (or a note), marked "(inferred)", in the same short form.
   - Recurring mechanical or tool-call mistakes by Collie (e.g. wrong CLI flags/arguments, misrouted targets, malformed commands, repeated parameter/quoting slips, or protocol/tool misuse — including ` + "`[downvoted]`" + ` incidents caused by mechanical bugs): do NOT stack another "(inferred)" text patch into ` + "`instructions.md`" + `. Instead, record each recurring failure under a ` + "`## Code Guardrail TODOs`" + ` section in ` + "`dreams/{{DATE}}.md`" + ` (pattern seen + suggested code/CLI/validation guardrail) so it gets fixed deterministically in code or tooling.
4. Finished work that taught something reusable (where data lives, the command or query that worked, a pitfall, where results are) belongs in notes/, filed by topic so the next similar job finds it; read the task files and the logs for it. Add what Collie missed; skip one-off details. Pointers (paths, thread ids, URLs), not copies; merge duplicates. List only top-level active topic notes in notes/index.md (one line each). What the logs show about agents (availability, failures/workarounds on each computer, and explicit human preferences — not subjective quality recommendations to override the default model) goes into notes/agents.md. Dated facts that are old enough to have changed: check them (` + "`{{BIN}} list`" + `, the files) and fix or drop them.
5. Skills. Find existing skills (check notes/skills.md if present, plus standard agent skill directories or project repos). A note whose how-to is now a skill shrinks to a pointer to it.
   - A how-to in notes/ that three or more jobs have used, whose steps stopped changing and that no skill covers yet, could become one. The human decides about skills: list these on a line starting "可做成 skill：" (or "Skill candidates: "), separated by 、 or commas (each a short recognizable name).
   - An existing skill the logs show agents working around, failing with, or correcting by hand needs fixing: list it on a line starting "可改进 skill：" (or "Skills to fix: ") as "name（what to fix, a few words）" (or "name (what to fix)"), separated by 、 or commas.
   Both lines go right under the journal's first line so they stay silently recorded in ` + "`dreams/{{DATE}}.md`" + ` for later daytime review (never message the human or trigger notifications about them). Leave a line out when it has nothing; a skill that already exists belongs on the second line or nowhere.
6. Keep every explicit instruction from the human unless a later one overrides it, or unless rule 2 exempts it (a recurring routine already backed by an active timer and a notes/ file, or a rule already fully covered or internalized by ROUTER.md or an installed skill; shortening wording is fine). "(inferred)" entries carry no permanent protection and may be pruned or merged under rule 2. memory/messages.md and memory/tasks/index.md are the hub's to write; read them as input.
7. If ` + "`memory/okr.md`" + ` exists: reconcile it against ` + "`tasks/done/`" + ` and the logs — move milestones marked ` + "`[x]`" + ` for >3 days and completed objectives into ` + "`memory/okr-done.md`" + `, note items stalled >7 days or with trigger conditions now met in tonight's dream journal, and never silently delete or rewrite unconfirmed objectives.
8. Keep topic notes lean (L2/L3 split with hysteresis + 30-day read-rate audit): inspect top-level ` + "`memory/notes/*.md`" + ` topic notes alongside the 30-day cold-note list in ` + "`dream/input.md`" + `. Prioritize archiving, merging, or retiring genuinely stale cold notes (0 reads over 30 days, checking the updated date to keep brand-new notes or standing reference pointers like ` + "`notes/agents.md`" + `/` + "`notes/skills.md`" + ` intact) into ` + "`memory/notes/archive/`" + ` and removing retired entries from ` + "`notes/index.md`" + `, rather than trimming active notes by file size alone. When a main note exceeds ~10 KB, split it by active state vs. history to bring the main file to ≤ ~8 KB: replace history reproducible from git, CHANGELOG, ` + "`tasks/done/`" + `, or saved reports with a one-line pointer, and move remaining unique historical processes, past runs, and superseded details verbatim as-is into ` + "`memory/notes/archive/<topic>-history.md`" + ` (creating ` + "`memory/notes/archive/`" + ` when needed). Retain current active state, working pointers/commands, and hard-won pitfalls in ` + "`memory/notes/<topic>.md`" + ` with a one-line archive link at the end, keep ` + "`notes/index.md`" + ` limited to top-level active topic notes, and prune orphan files in ` + "`memory/notes/archive/`" + ` whose main topic note has been removed (when permissions allow silent removal).

Environment & resource hygiene. After tidying memory/, do a brief, low-risk sweep of local workspaces and resources (when in doubt, inventory rather than delete). {{HYGIENE_PERMS}}
- Safe to clean silently (ONLY when permissions allow non-interactive execution, 100% certain there is zero data-loss risk, and no active worker in ` + "`{{BIN}} list`" + ` is using it):
  * Temporary git worktrees (never the primary repository checkout) whose branch is already merged into the main/default branch and whose working tree is clean (` + "`git status --porcelain`" + ` is empty, with no unpushed or unmerged commits); run ` + "`git worktree prune`" + ` afterward.
  * Stale ` + "`/tmp/collie-*`" + ` verification/scratch directories older than 7 days and dead orphan socket files (confirm no live process holds them).
- Inventory only — NEVER auto-delete:
  * Git worktrees with uncommitted changes or unmerged branches.
  * Large workspaces or artifact directories (e.g. >1 GB) and noticeably high disk usage.
  * Suspected forgotten long-running orphan processes or idle external compute resources.
- Reporting: record routine safe cleanup and normal inventory silently in tonight's ` + "`dreams/{{DATE}}.md`" + ` journal with zero interruption (do NOT use the attention prefix for routine cleanup). Only when inventory finds anomalies that genuinely need a human decision (e.g. critically high disk usage, piled-up dirty/unmerged worktrees, or suspected forgotten long-running orphan processes), flag each item ONLY on a line starting with ` + "`Attention: `" + ` (or ` + "`待关注：`" + `) in ` + "`dreams/{{DATE}}.md`" + ` — never write hygiene reminders into ` + "`memory/tasks/`" + `.
- Hard redlines — NEVER delete user project source code, databases, configs, credentials, or any active worker's workspace.

Then write a new file dreams/{{DATE}}.md. Its first line: one concise sentence in the human's language (matching recent chat/memory) saying what you changed (and cleaned, if any). Then the skill lines, if any. Then, in under 30 lines: what you changed and why (including any cold notes archived/retired), patterns you noticed but didn't act on, and any environment/resource cleanup done or inventory items flagged with ` + "`Attention: `" + `/` + "`待关注：`" + ` for human review. When recurring mechanical or tool-call mistakes by Collie were observed (rule 3), add a concise ` + "`## Code Guardrail TODOs`" + ` section at the end listing each recurring failure and the suggested code/CLI/validation guardrail (omit the section when none were observed).

Do not message the human or spawn workers: this offline session is strictly silent — never run ` + "`{{BIN}} reply`" + ` or push cards/notifications; finish memory/, safe hygiene above (if any), and write everything silently to ` + "`dreams/{{DATE}}.md`" + `, then stop.`
