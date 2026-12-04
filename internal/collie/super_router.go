package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ---------------------------------------------------------------- router

func (sp *Super) routerDir() string { return filepath.Join(sp.dir, "router") }

func (sp *Super) ensureRouter(ctx context.Context) {
	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	sp.mu.Lock()
	if sp.routerLaunching || time.Since(sp.routerLaunchAt) < 45*time.Second {
		sp.mu.Unlock()
		return
	}
	// Do not auto-respawn every 45s while paused on an underlying CLI auth
	// failure: wait for explicit retry, engine switch, or a fresh message.
	if sp.routerErr != nil && sp.routerErr.Code == "auth" {
		sp.mu.Unlock()
		return
	}
	sp.routerLaunching, sp.routerLaunchAt = true, time.Now()
	eff := sp.effectiveRouterSettingsLocked()
	kind := eff.RouterKind
	args := sp.routerArgsLocked()
	sp.setRouterRun([2]string{eff.RouterModel, effectiveEffort(kind, eff.RouterModel, eff.RouterEffort)})
	sp.setRouterLaunch(routerLaunchOf(eff))
	sp.changed()
	sp.mu.Unlock()

	go func() {
		defer func() { sp.mu.Lock(); sp.routerLaunching = false; sp.mu.Unlock() }()
		sp.closeStaleRouterWorkspaces(context.Background())
		sp.s.herdr.ForgetName(routerName)
		if err := sp.writeRouterFiles(); err != nil {
			log.Printf("router files: %v", err)
		}
		sp.routerReadsFresh()
		lctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		rkind := kinds[kind]
		if rkind == "" {
			rkind = kind
		}
		paneID, _, err := sp.s.startAgent(lctx, "", rkind, routerName, sp.routerDir(), routerLabel, args)
		var authErr *CLIAuthRequiredError
		var he *HerdrError
		if errors.As(err, &authErr) {
			sp.closeRouterWorkspaces(context.Background(), paneID)
			sp.mu.Lock()
			sp.recordRouterCLIAuthLocked(kind, authErr.Reason)
			sp.mu.Unlock()
			log.Printf("router launch paused: underlying %s CLI not signed in (%s)", kind, authErr.Reason)
			return
		}
		if err != nil && errors.As(err, &he) && he.Code == "agent_not_ready" && paneID != "" {
			rctx, rcancel := context.WithTimeout(context.Background(), 3*time.Second)
			rr, rerr := sp.s.herdr.Read(rctx, paneID, "detection", "text", 0)
			rcancel()
			if rerr == nil {
				if wall, ok := detectCLIAuthWall(rr.Text); ok {
					sp.closeRouterWorkspaces(context.Background(), paneID)
					sp.mu.Lock()
					sp.recordRouterCLIAuthLocked(kind, wall.Reason)
					sp.mu.Unlock()
					log.Printf("router launch paused on agent_not_ready auth wall (%s): %s", kind, wall.Reason)
					return
				}
			}
		}
		sp.mu.Lock()
		defer sp.mu.Unlock()
		he = nil
		if err != nil && !(errors.As(err, &he) && he.Code == "agent_not_ready") {
			if isHerdrUnavailableErr(err) {
				// Transient herdr restart: retry soon instead of burning the full 45s cooldown.
				sp.routerLaunchAt = time.Now().Add(-40 * time.Second)
				sp.herdrWasDown = true
				log.Printf("router launch deferred while herdr unavailable: %v", err)
				return
			}
			msg := "Collie 启动失败：" + err.Error()
			if strings.Contains(err.Error(), "没装") {
				msg += "。装上它，或在 自动化 → 设置 → Collie 自己 里换一个 agent"
			}
			sp.routerErr = classifyRouterError(kind, msg, 0)
			sp.addEntryLocked("event", mainThread, msg, routerName, "error")
			return
		}
		sp.resetRouterTurnStateLocked()
		sp.routerErr = nil
		sp.routerFresh = true
		sp.routerWasAlive = true
		sp.addEntryLocked("event", mainThread, "Collie 已唤醒（"+kind+"）", routerName, "info")
	}()
}

// recordRouterCLIAuthLocked records an underlying CLI sign-in block, posts a
// single deduplicated plain-language notice in chat:main, and keeps queued
// messages intact until the user signs in and retries or switches engines.
func (sp *Super) recordRouterCLIAuthLocked(kind, detail string) {
	if kind == "" {
		kind = sp.effectiveRouterSettingsLocked().RouterKind
	}
	if len(sp.routerTurnTriggers) > 0 {
		sp.recordBlockedTriggersLocked(sp.routerTurnTriggers)
	}
	sp.resetRouterTurnStateLocked()
	sp.routerErr = newCLIAuthRouterError(kind, detail)
	text := formatRouterCLIAuthNotice(kind)
	dup := false
	for i := len(sp.st.Entries) - 1; i >= 0 && i >= len(sp.st.Entries)-6; i-- {
		if e := sp.st.Entries[i]; e.Role == "event" && e.Ref == routerName && e.Tone == "error" && e.Text == text && time.Since(e.At) < 10*time.Minute {
			dup = true
			break
		}
	}
	if !dup {
		sp.addEntryLocked("event", mainThread, text, routerName, "error")
		return
	}
	sp.changed()
}

// handleRouterAuthWall stops a live router pane that is sitting on an
// interactive CLI sign-in prompt or OAuth browser redirect so it never hangs
// indefinitely or loops on watchdog Esc interrupts.
func (sp *Super) handleRouterAuthWall(ctx context.Context, pane, kind string, wall cliAuthWall) {
	if sp == nil {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	sp.closeRouterWorkspaces(closeCtx, pane)
	cancel()
	sp.mu.Lock()
	if kind == "" {
		kind = sp.effectiveRouterSettingsLocked().RouterKind
	}
	sp.recordRouterCLIAuthLocked(kind, wall.Reason)
	sp.mu.Unlock()
	log.Printf("router stopped on underlying %s CLI sign-in wall (waiting=%v): %s", kind, wall.Waiting, wall.Reason)
}

// resetRouterTurnStateLocked clears ephemeral per-session turn and stale-working
// tracking whenever the router session is closed, rotated, or freshly launched.
func (sp *Super) resetRouterTurnStateLocked() {
	sp.routerAskedAt = time.Time{}
	sp.routerAskedChat = false
	sp.routerTurnTriggers = nil
	sp.routerPendingAck = nil
	sp.routerNudged = false
	sp.routerRetries = 0
	sp.cancelRouterRetryLocked()
	sp.routerWorkingSince = time.Time{}
	sp.routerWorkingPane = ""
	sp.routerIdleScreen = screenMark{}
	sp.routerIdleCheckedAt = time.Time{}
	sp.routerStaleWorking = false
	sp.routerIdleSince = time.Time{}
	sp.clearRouterActivityLocked()
	delete(sp.lastScreen, routerName)
}

func (sp *Super) closeRouterWorkspaces(ctx context.Context, paneID string) {
	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	if paneID != "" {
		var p Pane
		if err := sp.s.herdr.Call(ctx, "pane.get", map[string]any{"pane_id": paneID}, &struct {
			Pane *Pane `json:"pane"`
		}{&p}); err == nil && p.WorkspaceID != "" {
			sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": p.WorkspaceID}, nil)
		}
	}
	sp.closeWorkspaces(ctx, routerLabel)
	sp.s.herdr.ForgetName(routerName)
}

// closeStaleRouterWorkspaces removes router workspaces whose agent has exited,
// so a crashed router does not leave an orphan shell behind.
func (sp *Super) closeStaleRouterWorkspaces(ctx context.Context) {
	wss, err := sp.s.herdr.Workspaces(ctx)
	if err != nil {
		return
	}
	for _, ws := range wss {
		if _, m := split(ws.ID); ws.Label == routerLabel && m == "" {
			sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": ws.ID}, nil)
		}
	}
}

func (sp *Super) RestartRouter(ctx context.Context) error {
	var routerPane string
	if live, ok := sp.liveAgents(ctx); ok {
		if a, ok := live[routerName]; ok {
			routerPane = a.Pane
		}
	}
	sp.closeRouterWorkspaces(ctx, routerPane)
	sp.mu.Lock()
	sp.resetRouterTurnStateLocked()
	sp.routerLaunchAt = time.Time{}
	sp.routerErr = nil
	if blocked := slices.Clone(sp.routerBlockedTriggersLocked()); len(blocked) > 0 {
		sp.requeueTriggersForRouterLocked(blocked)
		sp.clearBlockedTriggersLocked()
	}
	sp.changed()
	sp.mu.Unlock()
	sp.ensureRouter(ctx)
	return nil
}

// followLocked is the soonest one-off timer Collie set itself ("in 30m",
// "at …"): a follow-up. Routines like a weekday check are not one.
func (sp *Super) followLocked() *followView {
	var f *followView
	for _, t := range sp.st.Timers {
		if t.Enabled && t.Owner != "you" && (strings.HasPrefix(t.Spec, "in ") || strings.HasPrefix(t.Spec, "at ")) && t.NextRun.After(time.Now()) {
			if f == nil || t.NextRun.Before(f.Next) {
				f = &followView{Next: t.NextRun, NextText: clip(firstLine(t.Text), 80)}
			}
		}
	}
	return f
}

// routerReadFile keeps a copy of the ROUTER.md the running Collie read.
const routerReadFile = ".router-read.md"

// routerDocChanged: ROUTER.md was just written (a new build, new settings).
// The running Collie read it when its session began; if it now says
// something else, have it read it again.
func (sp *Super) routerDocChanged(dir string, doc []byte) {
	read, err := os.ReadFile(filepath.Join(dir, routerReadFile))
	if err != nil || bytes.Equal(read, doc) {
		return // no session has read it yet, or nothing changed
	}
	os.WriteFile(filepath.Join(dir, routerReadFile), doc, 0o600)
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if t := sp.rereadTrig; t != nil && t.Status == "queued" {
		return // already asked
	}
	sp.rereadTrig = sp.ingestLocked("system", mainThread, "collie", "ROUTER.md changed (a new Collie build or new settings). Re-read it now and work by it from here on. Nothing to tell the human.", "", "", "")
}

// routerReadsFresh: a new session is starting and reads ROUTER.md as it is.
func (sp *Super) routerReadsFresh() {
	dir := sp.routerDir()
	if b, err := os.ReadFile(filepath.Join(dir, "ROUTER.md")); err == nil {
		os.WriteFile(filepath.Join(dir, routerReadFile), b, 0o600)
	}
	sp.mu.Lock()
	if t := sp.rereadTrig; t != nil && t.Status == "queued" {
		t.Status = "ignored" // it reads them anyway
	}
	sp.rereadTrig = nil
	sp.mu.Unlock()
}

// routerInstructionMirrors lists the engine-specific instruction filenames
// auto-discovered by supported router CLIs in the router working directory.
var routerInstructionMirrors = []string{"CLAUDE.md", "AGENTS.md", "GEMINI.md"}

// routerInstructionFile returns the single engine-native project instruction
// filename auto-loaded by routerKind. Writing only the active engine's mirror
// alongside ROUTER.md (and removing stale mirrors) prevents multi-file loaders
// such as Antigravity (GEMINI.md + AGENTS.md) or Cursor/Pi (AGENTS.md +
// CLAUDE.md) from injecting duplicate ~12 KB rule blocks into every turn.
func routerInstructionFile(kind string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if canon, ok := kinds[k]; ok {
		k = canon
	}
	switch k {
	case "", "claude":
		return "CLAUDE.md"
	case "agy", "antigravity", "gemini", "gemini-cli":
		return "GEMINI.md"
	default:
		// codex, cursor, doubao, pi, omp, and generic ACP/TUI plugins read
		// AGENTS.md; ROUTER.md remains on disk for sessionStart fallback.
		return "AGENTS.md"
	}
}

func (sp *Super) writeRouterFiles() error {
	dir := sp.routerDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sp.mu.Lock()
	st := sp.st.Settings
	eff := sp.effectiveRouterSettingsLocked()
	sp.mu.Unlock()
	words := st.ReplyChars
	wkind := st.WorkerKind
	wcwd := sp.s.tilde(st.WorkerCwd)
	bin := sp.cliBin()
	permsMode := "bypass"
	if st.AskPermissions {
		permsMode = "ask-before-tool"
	}
	defaultsParts := []string{"kind " + wkind, "cwd " + wcwd}
	if m := strings.TrimSpace(st.WorkerMachine); m != "" {
		defaultsParts = append(defaultsParts, "machine "+m)
	}
	if m := strings.TrimSpace(st.WorkerModel); m != "" {
		defaultsParts = append(defaultsParts, "model "+m)
	}
	if e := strings.TrimSpace(st.WorkerEffort); e != "" {
		defaultsParts = append(defaultsParts, "effort "+e)
	}
	defaultsParts = append(defaultsParts, "permissions "+permsMode)
	wdefaults := strings.Join(defaultsParts, ", ")
	layout := "   " + strings.ReplaceAll(memoryLayout, "\n", "\n   ")
	doc := strings.NewReplacer(
		"{{LAYOUT}}", layout,
		"{{BIN}}", bin,
		"{{WORDS}}", fmt.Sprint(words),
		"{{WKIND}}", wkind,
		"{{WCWD}}", wcwd,
		"{{WDEFAULTS}}", wdefaults,
		"{{PERMS}}", permsMode,
		"{{BUDGET}}", fmt.Sprint(upFrontBudget>>10),
	).Replace(routerDoc)
	activeMirror := routerInstructionFile(eff.RouterKind)
	for _, name := range []string{"ROUTER.md", activeMirror} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(doc), 0o600); err != nil {
			return err
		}
	}
	for _, stale := range routerInstructionMirrors {
		if stale == activeMirror {
			continue
		}
		if err := os.Remove(filepath.Join(dir, stale)); err != nil && !os.IsNotExist(err) {
			log.Printf("router files: remove stale %s: %v", stale, err)
		}
	}
	sp.routerDocChanged(dir, []byte(doc))
	// Claude Code asks before every shell command; the router's whole job is
	// running the collie CLI and keeping memory/, so allow exactly that.
	perms, _ := json.MarshalIndent(map[string]any{"permissions": map[string]any{
		"allow": collieAllow(sp.bin, append(memoryRules(dir),
			// Read-only peeks at a worker's terminal.
			"Bash(herdr agent read:*)", "Bash(herdr agent list:*)", "Bash(herdr agent get:*)", "Bash(herdr pane read:*)")...),
	}}, "", "  ")
	os.MkdirAll(filepath.Join(dir, ".claude"), 0o700)
	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), perms, 0o600); err != nil {
		return err
	}
	sp.ensureMemory()
	return nil
}

const agentFatalErrPattern = `\bapi error:\s*\d{3}\b|^[\W]*(?:⚠|■|⎿)?\s*api error\s*[:：]|please run /login|invalid api key|not\s+signed\s+in|not\s+logged\s+in|not\s+authenticated|\bunauthenticated\b|authentication\s+(?:required|failed)|please\s+(?:sign|log)\s*in|select\s+login\s+method|launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|quota\s+(?:reached|exceeded|exhausted|limit)|exceeded\s+your(?:\s+\w+){0,2}\s+quota|\binsufficient[_\s-]+quota\b|usage\s+limit|spending\s+limit|billing\s+limit|(?:daily|weekly|monthly|5[\s-]*hour)\s+limit|limit\s+reached|hit\s+your(?:\s+\w+){0,2}\s+limit|reached\s+your(?:\s+\w+){0,2}\s+limit|rate.?limit(ed)?\b|overloaded|unauthori[sz]ed|credit\s+balance|insufficient\s+(?:balance|credits?)|out\s+of\s+credits?|unexpected status \d{3}|未登录|登录已?失效|请重新登录|额度已?(?:用完|耗尽|满|不足|达到上限)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足`

// agentFatalErrRe matches explicit API, auth, quota, and HTTP status failures
// from an agent CLI regardless of line prefix.
var agentFatalErrRe = regexp.MustCompile(`(?i)(` + agentFatalErrPattern + `)`)

// agentErrRe matches what an agent CLI prints when it can't run (the API
// refused, the login expired, the quota ran out), not Collie's own words about
// a task: "the backup failed twice" and "its error output" are work, not errors.
var agentErrRe = regexp.MustCompile(`(?i)(` + agentFatalErrPattern + `|^[\W]*(⚠|■|error\b|error:|agent\s+executor\s+error\b|rpc\s+error\b|grpc\s+error\b))`)

// agentWarnRe matches non-fatal CLI warnings (such as "⚠ Warning" and
// model-fallback notices) so a silent router turn does not mistake a soft
// warning for a fatal API error.
var agentWarnRe = regexp.MustCompile(`(?i)^[\W]*⚠(?:[\s:：\-—–·•|│\[\(【（]*(?:warn(?:ing)?\b|警告)|.*(?:is no longer available\.?\s+using\b|falling back to\b))`)

// isAgentErrLine reports whether a single terminal line looks like a fatal
// agent/API error rather than normal output, tool JSON stdout, or a non-fatal
// CLI warning.
func isAgentErrLine(line string) bool {
	l := strings.TrimSpace(line)
	if l == "" {
		return false
	}
	if looksLikeToolJSONLine(stripToolOutputPrefix(l)) {
		return false
	}
	if agentFatalErrRe.MatchString(l) {
		return true
	}
	if agentWarnRe.MatchString(l) {
		return false
	}
	return agentErrRe.MatchString(l)
}

func isWarnContinuation(s string) bool {
	for _, p := range []string{"└", "├", "│", "⎿", "╰", "┃"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// routerScreenError scans the router's recent screen output after our last
// prompt and returns the first fatal agent/API error block, skipping non-fatal
// CLI warnings and their tree-indented continuation lines.
func routerScreenError(screen string) string {
	lines := strings.Split(screen, "\n")
	// Only look at what the agent printed after our prompt, never at the event text itself.
	start := 0
	for i, l := range lines {
		if strings.Contains(l, "collie reply") || strings.Contains(l, " reply`") || strings.Contains(l, "only when the human needs a response") || strings.Contains(l, "yourself.") || strings.Contains(l, routerRetryMark) || strings.HasPrefix(strings.TrimSpace(l), "> [collie]") {
			start = i + 1
		}
	}
	for i := start; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if l == "" {
			continue
		}
		if agentWarnRe.MatchString(l) && !agentFatalErrRe.MatchString(l) {
			for i+1 < len(lines) {
				next := strings.TrimSpace(lines[i+1])
				if !isWarnContinuation(next) || agentFatalErrRe.MatchString(next) {
					break
				}
				i++
			}
			continue
		}
		if !isAgentErrLine(l) {
			continue
		}
		// Messages wrap in the terminal: keep following lines of the same block.
		msg := l
		for j := i + 1; j < len(lines) && j <= i+3; j++ {
			next := strings.TrimSpace(lines[j])
			if next == "" || strings.HasPrefix(next, "─") || strings.HasPrefix(next, "✻") || strings.HasPrefix(next, "Error ID") {
				break
			}
			msg += " " + next
		}
		if r := []rune(msg); len(r) > 240 {
			msg = string(r[:240]) + "…"
		}
		return msg
	}
	return ""
}

// routerSettled runs once after the router finishes a turn that we prompted.
// If it went quiet without a `collie reply` and its screen shows an error
// (bad credentials, region block, quota…), surface that in the chat instead of
// leaving the human staring at silence.
func (sp *Super) routerSettled(ctx context.Context, pane string) {
	sp.mu.Lock()
	asked := sp.routerAskedAt
	if asked.IsZero() || time.Since(asked) < 4*time.Second || len(sp.routerPendingAck) > 0 {
		sp.mu.Unlock()
		return
	}
	wasChat := sp.routerAskedChat
	sp.routerAskedAt = time.Time{}
	sp.routerAskedChat = false
	sp.clearRouterActivityLocked()
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e.At.Before(asked) {
			break
		}
		if e.Role == "collie" && len(e.SwitchOptions) == 0 {
			sp.routerRetries = 0
			sp.cancelRouterRetryLocked()
			sp.routerErr = nil // a real reply means the router recovered
			sp.routerIdleSince = sp.now()
			sp.clearBlockedTriggersLocked()
			sp.mu.Unlock()
			return
		}
	}
	sp.mu.Unlock()

	rr, err := sp.s.herdr.Read(ctx, pane, "recent", "text", 60)
	if err != nil {
		return
	}
	if wall, ok := detectCLIAuthWall(rr.Text); ok {
		sp.mu.Lock()
		curKind := sp.effectiveRouterSettingsLocked().RouterKind
		sp.mu.Unlock()
		sp.handleRouterAuthWall(ctx, pane, curKind, wall)
		return
	}
	if msg := routerScreenError(rr.Text); msg != "" {
		// Deterministic quota / usage-limit / credit exhaustion never recovers
		// from short backoff retries: skip all 3 retries immediately and either
		// auto-switch to the configured fallback or present one-click switch
		// options synced across Web UI and Feishu.
		if exhausted, reset := classifyRouterQuotaError(msg); exhausted {
			sp.handleRouterQuotaExhausted(ctx, pane, msg, reset)
			return
		}
		class := classifyRouterTurnError(msg)
		sp.mu.Lock()
		if class != routerErrPermanent {
			waits := sp.routerRetryScheduleLocked(class)
			if n := sp.routerRetries; n < len(waits) {
				sp.routerRetries++
				wait := waits[n]
				log.Printf("router %s error (%d/%d), retrying silently in %s: %s", class.logLabel(), sp.routerRetries, len(waits), wait, msg)
				sp.scheduleRouterRetryLocked(wait, wasChat)
				sp.mu.Unlock()
				return
			}
		}
		attempts := sp.routerRetries
		if class == routerErrPermanent {
			attempts = 0
		}
		sp.routerRetries = 0
		sp.cancelRouterRetryLocked()
		log.Printf("router %s error surfaced (retries=%d): %s", class.logLabel(), attempts, msg)
		text := formatRouterErrorNotice(msg, class, attempts)
		for i := len(sp.st.Entries) - 1; i >= 0 && i >= len(sp.st.Entries)-6; i-- {
			if e := sp.st.Entries[i]; e.Role == "event" && e.Ref == routerName && e.Tone == "error" && e.Text == text && time.Since(e.At) < 10*time.Minute {
				sp.mu.Unlock()
				return // same failure again; one notice is enough
			}
		}
		sp.addEntryLocked("event", mainThread, text, routerName, "error")
		sp.routerErr = classifyRouterError(sp.effectiveRouterSettingsLocked().RouterKind, msg, attempts)
		sp.mu.Unlock()
		return
	}
	sp.mu.Lock()
	sp.routerRetries = 0 // a quiet turn, no error: it is working again
	sp.cancelRouterRetryLocked()
	sp.routerErr = nil
	sp.routerIdleSince = sp.now()
	sp.clearBlockedTriggersLocked()
	sp.mu.Unlock()
}

type routerErrorClass int

const (
	routerErrServerTransient routerErrorClass = iota // upstream 5xx / 429 burst / overload / network / timeout
	routerErrQuickTransient                          // local executor state glitch / canceled / aborted / interrupted
	routerErrPermanent                               // deterministic auth / model / bad-request / region / not-installed
)

func (c routerErrorClass) logLabel() string {
	switch c {
	case routerErrQuickTransient:
		return "transient-cancel"
	case routerErrPermanent:
		return "permanent"
	default:
		return "transient-api"
	}
}

var (
	// routerPermanentErrRe matches deterministic non-transient failures (auth,
	// invalid model, invalid request, context limit, region restriction, missing
	// CLI binary) that cannot self-heal via blind backoff retries.
	routerPermanentErrRe = regexp.MustCompile(`(?i)(` +
		`api error:\s*(?:400|401|403|404|422)\b|` +
		`unexpected status\s*(?:400|401|403|404|422)\b|` +
		`(?:http(?:\s+error)?\s+|status(?:\s+code)?[\s:=]+)(?:400|401|403|404|422)\b|` +
		`\b(?:401\s+unauthorized|403\s+forbidden)\b|` +
		`invalid api key|no api key|missing api key|api key is invalid|credentials or api key are invalid|` +
		`please run /login|run ['"]?(?:cursor-)?agent login['"]?|cursor login|` +
		`not logged in|not signed in|not authenticated|authentication (?:required|failed)|` +
		`\bunauthori[sz]ed\b|\bunauthenticated\b|\bpermission[_\s]+denied\b|` +
		`token(?:\s+has)?\s+expired|auth_unavailable|\breauth\b|` +
		`invalid model|unsupported model|unknown model|model not found|no models?\s+(?:available|configured)|` +
		`invalid_request_error|failed_precondition|` +
		`context\s+length\s+exceeded|maximum\s+context\s+length|prompt\s+is\s+too\s+long|input\s+is\s+too\s+long|too\s+many\s+tokens|request\s+too\s+large|` +
		`region\s+is\s+not\s+supported|unsupported\s+region|not\s+available\s+in\s+your\s+(?:country|region)|country,\s*region,\s*or\s*territory\s+not\s+supported|` +
		`executable\s+file\s+not\s+found|command\s+not\s+found|failed\s+to\s+initialize\s+session\s+services|` +
		`登录已?失效|未登录|请重新登录|凭[据证]失效|鉴权失败|认证失败|账号被禁用|账号异常|触发风控|内容审核|登录二维码已过期|模型不可用|不支持的模型|上下文超限` +
		`)`)

	// routerServerBackoffErrRe matches upstream rate-limit, overload, 5xx,
	// and network/timeout failures that should use standard slow backoff rather
	// than fast local-cancel retries. Status codes require HTTP/API/reason context
	// so step indices (e.g. "at index 503") are never mistaken for HTTP 503.
	routerServerBackoffErrRe = regexp.MustCompile(`(?i)(` +
		`api error:\s*(?:429|500|502|503|504|529)\b|` +
		`unexpected status\s*(?:429|500|502|503|504|529)\b|` +
		`(?:http(?:\s+error)?\s+|status(?:\s+code)?[\s:=]+)(?:429|500|502|503|504|529)\b|` +
		`\b(?:429\s+too\s+many\s+requests|500\s+internal\s+server\s+error|502\s+bad\s+gateway|503\s+service\s+unavailable|504\s+gateway\s+timeout|529\s+overloaded)\b|` +
		`rate.?limit(?:ed|_error|\s+exceeded|\s+reached)?\b|too\s+many\s+requests|retry-after|` +
		`overloaded(?:_error)?\b|service[\s_-]+unavailable|\btemporarily\s+unavailable\b|bad[\s_-]+gateway|gateway[\s_-]+timeout|internal\s+server\s+error|` +
		`connection\s+reset(?:\s+by\s+peer)?|\beconnreset\b|connection\s+refused|dial\s+tcp|no\s+such\s+host|network\s+is\s+unreachable|` +
		`broken\s+pipe|unexpected\s+eof|tls\s+handshake\s+timeout|deadline[_\s]+exceeded|request\s+timed?\s*out|\btimed?\s*out\b|` +
		`upstream\s+stream\s+error|stream\s+error|` +
		`请求频率过高|触发限流|频率限制|网络连接|连接超时` +
		`)`)

	// routerQuickTransientErrRe matches local cancellation / executor state
	// glitches (not upstream rate-limit or outage) that usually self-heal
	// within a few seconds.
	routerQuickTransientErrRe = regexp.MustCompile(`(?i)(` +
		`cortex_step_status_cancell?ed|step_status_cancell?ed|` +
		`expected\s+pending(?:\s+\w+){0,3}\s+step|` +
		`agent\s+executor\s+error|executor\s+error|` +
		`invalid\s+step\s+state|unexpected\s+step\s+status|step\s+already\s+completed|step\s+not\s+pending|` +
		`(?:context|operation|request|turn|step|stream|execution|task)\s+cancell?ed|` +
		`(?:code|status)\s*[:=]\s*cancell?ed|\bstatus\s+[a-z0-9_]*cancell?ed\b|\bcancell?ed\b|` +
		`(?:request|operation|stream|turn|execution)\s+aborted|\berr_aborted\b|\babort\s*error\b|` +
		`(?:turn|execution|step)\s+interrupted|` +
		`操作被取消|请求已取消|执行被中断|已取消` +
		`)`)

	routerModelErrRe   = regexp.MustCompile(`(?i)(invalid model|unsupported model|unknown model|model not found|no models?\s+(?:available|configured)|模型不可用|不支持的模型)`)
	routerContextErrRe = regexp.MustCompile(`(?i)(context\s+length\s+exceeded|maximum\s+context\s+length|prompt\s+is\s+too\s+long|input\s+is\s+too\s+long|too\s+many\s+tokens|request\s+too\s+large|上下文超限)`)
	routerRegionErrRe  = regexp.MustCompile(`(?i)(region\s+is\s+not\s+supported|unsupported\s+region|not\s+available\s+in\s+your\s+(?:country|region)|country,\s*region,\s*or\s*territory\s+not\s+supported)`)
)

// classifyRouterTurnError distinguishes deterministic non-transient failures,
// upstream rate-limit/outage/network backoff errors, and local transient
// cancellation/executor glitches.
func classifyRouterTurnError(msg string) routerErrorClass {
	s := strings.TrimSpace(msg)
	if s == "" {
		return routerErrServerTransient
	}
	if routerPermanentErrRe.MatchString(s) {
		return routerErrPermanent
	}
	if routerServerBackoffErrRe.MatchString(s) {
		return routerErrServerTransient
	}
	if routerQuickTransientErrRe.MatchString(s) {
		return routerErrQuickTransient
	}
	return routerErrServerTransient
}

// formatRouterErrorNotice builds a single concise, human-readable main-chat
// notice without leaking raw CLI internals, stack traces, or truncated error dumps.
func formatRouterErrorNotice(rawMsg string, class routerErrorClass, retries int) string {
	code := classifyRouterErrorCode(rawMsg)
	if class == routerErrPermanent {
		switch {
		case code == "not_installed":
			return "Collie 当前配置的引擎未安装或不可用，请在 自动化 → 设置 里更换引擎"
		case routerModelErrRe.MatchString(rawMsg):
			return "Collie 当前配置的模型不可用，请在 自动化 → 设置 里更换模型或引擎"
		case routerContextErrRe.MatchString(rawMsg):
			return "Collie 当前会话上下文超出模型限制，可以发起交接或重启会话后再试"
		case routerRegionErrRe.MatchString(rawMsg):
			return "Collie 当前模型服务在当前网络地区不可用，请检查代理，或在 自动化 → 设置 里更换引擎"
		case code == "auth":
			return "Collie 当前引擎登录态或鉴权失效，请重新登录后再试，或在 自动化 → 设置 里更换引擎"
		default:
			return "Collie 当前请求被模型服务拒绝，请稍后再试，或在 自动化 → 设置 里切换模型或引擎"
		}
	}
	if retries <= 0 {
		retries = 1
	}
	if class == routerErrQuickTransient {
		return fmt.Sprintf("Collie 刚才连续遇到执行中断，自动重试 %d 次后仍未恢复；可以再发一次消息，或在 自动化 → 设置 里换一个引擎", retries)
	}
	switch code {
	case "rate":
		return fmt.Sprintf("Collie 触发了模型频率限制，自动重试 %d 次后仍未恢复；可以稍后再试，或在 自动化 → 设置 里换一个引擎", retries)
	case "network":
		return fmt.Sprintf("Collie 连接模型服务超时或网络异常，自动重试 %d 次后仍未恢复；请检查网络或代理后再试", retries)
	default:
		return fmt.Sprintf("Collie 刚才遇到模型服务异常，自动重试 %d 次后仍未恢复；可以稍后再试，或在 自动化 → 设置 里换一个引擎", retries)
	}
}

// routerRetryWait: how long to wait before each retry of a turn that ended
// on an upstream API / network / rate-limit transient error.
var routerRetryWait = []time.Duration{20 * time.Second, time.Minute, 3 * time.Minute}

// routerQuickRetryWait: short retry delays for transient local cancellation or
// executor state glitches that are not upstream rate-limits or outages.
var routerQuickRetryWait = []time.Duration{2 * time.Second, 5 * time.Second}

// routerRetryMark starts the retry prompt; the error scan reads from there.
// The prompt deliberately omits raw error text so wrapped terminal lines never
// self-trigger routerScreenError.
const (
	routerRetryMark   = "[collie] Your last turn stopped"
	routerRetryPrompt = routerRetryMark + " after a temporary interruption. Carry on with what you were doing; the events you had are still yours to handle."
)

func (sp *Super) routerRetryScheduleLocked(class routerErrorClass) []time.Duration {
	if class == routerErrQuickTransient {
		if sp != nil && len(sp.routerQuickRetryWaits) > 0 {
			return sp.routerQuickRetryWaits
		}
		return routerQuickRetryWait
	}
	if sp != nil && len(sp.routerRetryWaits) > 0 {
		return sp.routerRetryWaits
	}
	return routerRetryWait
}

func (sp *Super) cancelRouterRetryLocked() {
	if sp == nil {
		return
	}
	sp.routerRetryGen++
	if sp.routerRetryTimer != nil {
		sp.routerRetryTimer.Stop()
		sp.routerRetryTimer = nil
	}
	wasRetrying := sp.routerRetrying
	sp.routerRetrying = false
	sp.routerRetryWasChat = false
	sp.routerRetryNextAt = time.Time{}
	if wasRetrying {
		sp.broadcastSSELocked()
	}
}

func (sp *Super) cancelRouterRetry() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	sp.cancelRouterRetryLocked()
	sp.mu.Unlock()
}

func (sp *Super) scheduleRouterRetryLocked(wait time.Duration, wasChat bool) {
	if wait < 0 {
		wait = 0
	}
	sp.routerRetryGen++
	gen := sp.routerRetryGen
	if sp.routerRetryTimer != nil {
		sp.routerRetryTimer.Stop()
	}
	sp.routerRetrying = true
	sp.routerRetryWasChat = wasChat
	sp.routerRetryNextAt = time.Now().Add(wait)
	sp.routerRetryTimer = time.AfterFunc(wait, func() {
		sp.runRouterRetry(gen, wasChat)
	})
	sp.broadcastSSELocked()
}

// runRouterRetry nudges Collie to carry on after a transient error, unless
// another turn, reply, restart, or switch has already superseded it.
func (sp *Super) runRouterRetry(gen uint64, wasChat bool) {
	sp.mu.Lock()
	if sp.routerRetryGen != gen {
		sp.mu.Unlock()
		return
	}
	sp.routerRetryTimer = nil
	sp.routerRetryNextAt = time.Time{}
	busy := !sp.routerAskedAt.IsZero() || sp.routerLaunching || sp.hasQueuedRouterChatLocked()
	if busy {
		sp.routerRetrying = false
		sp.routerRetryWasChat = false
		sp.broadcastSSELocked()
		sp.mu.Unlock()
		return
	}
	srv := sp.s
	sp.mu.Unlock()

	if srv == nil || srv.herdr == nil {
		sp.mu.Lock()
		if sp.routerRetryGen == gen {
			sp.routerRetrying = false
			sp.routerRetryWasChat = false
			sp.broadcastSSELocked()
		}
		sp.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.herdr.Prompt(ctx, routerName, routerRetryPrompt); err != nil {
		log.Printf("router retry: %v", err)
		sp.mu.Lock()
		if sp.routerRetryGen == gen {
			sp.routerRetrying = false
			sp.routerRetryWasChat = false
			sp.broadcastSSELocked()
		}
		sp.mu.Unlock()
		return
	}
	sp.mu.Lock()
	if sp.routerRetryGen == gen {
		sp.routerRetrying = false
		sp.routerRetryWasChat = false
		if sp.routerAskedAt.IsZero() {
			sp.routerAskedAt = time.Now() // so this turn is checked like any other
			sp.routerAskedChat = wasChat
		}
		sp.broadcastSSELocked()
	}
	sp.mu.Unlock()
}

// collieAllow is the Claude Code permission rule set for calling the collie
// CLI, by its absolute path and by name.
func collieAllow(bin string, extra ...string) []string {
	rules := []string{"Bash(collie:*)", "Bash(collie *)", "Read(~/.collie/uploads/**)"}
	// Claude matches the resolved path too; home is often a symlink.
	if up, err := filepath.EvalSymlinks(filepath.Join(collieDir(), "uploads")); err == nil {
		rules = append(rules, "Read(/"+up+"/**)")
	}
	if bin != "" && bin != "collie" {
		rules = append(rules, "Bash("+bin+":*)", "Bash("+bin+" *)")
	}
	return append(rules, extra...)
}

// routerArgsLocked: the extra launch flags plus the chosen model and effort.
func (sp *Super) routerArgsLocked() []string {
	st := sp.effectiveRouterSettingsLocked()
	if sp.s != nil {
		if p := sp.s.localStandalonePlugin(st.RouterKind); p != nil {
			args := append(append([]string{}, st.RouterArgs...), modelArgsForPlugin(p, st.RouterModel, st.RouterEffort)...)
			return withBypassPlugin(args, p, st.AskPermissions)
		}
	}
	args := append(append([]string{}, st.RouterArgs...), modelArgs(st.RouterKind, st.RouterModel, st.RouterEffort)...)
	return withBypass(args, st.RouterKind, st.AskPermissions)
}

// The model and effort the router was launched with, kept across hub restarts.
func (sp *Super) setRouterRun(run [2]string) {
	sp.routerRun = &run
	if sp.db != nil {
		b, _ := json.Marshal(run)
		sp.db.Exec(`INSERT INTO kv(k,v) VALUES('router_run',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
	}
}

func (sp *Super) routerRunLocked() *[2]string {
	if sp.routerRun == nil && sp.db != nil {
		var raw string
		var run [2]string
		if sp.db.QueryRow(`SELECT v FROM kv WHERE k='router_run'`).Scan(&raw) == nil && json.Unmarshal([]byte(raw), &run) == nil {
			sp.routerRun = &run
		}
	}
	return sp.routerRun
}

// routerLaunchConfig captures every setting that requires a fresh Collie router
// session to take effect.
type routerLaunchConfig struct {
	Kind           string   `json:"kind"`
	Model          string   `json:"model,omitempty"`
	Effort         string   `json:"effort,omitempty"`
	Args           []string `json:"args,omitempty"`
	AskPermissions bool     `json:"ask_permissions,omitempty"`
	OverrideCmd    string   `json:"override_cmd,omitempty"`
}

func routerLaunchOf(st Settings) routerLaunchConfig {
	k := kinds[st.RouterKind]
	if k == "" {
		k = st.RouterKind
	}
	args := make([]string, 0, len(st.RouterArgs))
	for _, a := range st.RouterArgs {
		if t := strings.TrimSpace(a); t != "" {
			args = append(args, t)
		}
	}
	ovCmd := ""
	if !isBridgeKind(k) {
		if ov, ok := st.EngineOverrides[k]; ok {
			ovCmd = strings.TrimSpace(ov.Command)
		}
	}
	return routerLaunchConfig{
		Kind:           k,
		Model:          strings.TrimSpace(st.RouterModel),
		Effort:         effectiveEffort(st.RouterKind, st.RouterModel, st.RouterEffort),
		Args:           args,
		AskPermissions: st.AskPermissions,
		OverrideCmd:    ovCmd,
	}
}

func routerLaunchEqual(a, b routerLaunchConfig) bool {
	if a.Kind != b.Kind || a.Model != b.Model || a.Effort != b.Effort || a.AskPermissions != b.AskPermissions || a.OverrideCmd != b.OverrideCmd {
		return false
	}
	return slices.Equal(a.Args, b.Args)
}

func (sp *Super) setRouterLaunch(cfg routerLaunchConfig) {
	cp := cfg
	sp.routerLaunch = &cp
	if sp.db != nil {
		b, _ := json.Marshal(cp)
		sp.db.Exec(`INSERT INTO kv(k,v) VALUES('router_launch',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
	}
}

func (sp *Super) routerLaunchLocked() *routerLaunchConfig {
	if sp.routerLaunch == nil && sp.db != nil {
		var raw string
		var cfg routerLaunchConfig
		if sp.db.QueryRow(`SELECT v FROM kv WHERE k='router_launch'`).Scan(&raw) == nil && json.Unmarshal([]byte(raw), &cfg) == nil && cfg.Kind != "" {
			sp.routerLaunch = &cfg
		}
	}
	return sp.routerLaunch
}

func (sp *Super) routerPendingLocked(liveKind string, st Settings) bool {
	want := routerLaunchOf(st)
	if launch := sp.routerLaunchLocked(); launch != nil {
		if !routerLaunchEqual(*launch, want) {
			return true
		}
	} else if run := sp.routerRunLocked(); run != nil {
		if *run != [2]string{want.Model, want.Effort} {
			return true
		}
	}
	liveNorm := kinds[liveKind]
	if liveNorm == "" {
		liveNorm = liveKind
	}
	return liveNorm != "" && want.Kind != "" && liveNorm != want.Kind
}

// ---------------------------------------------------------------- router micro-status (P1)

const (
	routerActivityDebounce = 2 * time.Second

	routerActivityMemory   = "memory"
	routerActivityProgress = "progress"
	routerActivityReading  = "reading"
	routerActivityDispatch = "dispatch"
	routerActivityReplying = "replying"
	routerActivityRetrying = "retrying"
)

var (
	routerCollieCmdRe = regexp.MustCompile(`(?i)(?:^|[\s;&|("'` + "`" + `])(?:[^\s"'` + "`" + `;&|()]*/)?collie\s+([a-z0-9_-]+)(?:\s+([a-z0-9_-]+))?`)
	routerHerdrCmdRe  = regexp.MustCompile(`(?i)(?:^|[\s;&|("'` + "`" + `])(?:[^\s"'` + "`" + `;&|()]*/)?herdr\s+(agent|pane)\b`)
	routerMemoryRefRe = regexp.MustCompile(`(?i)(?:^|[\s"'=/~\\(])memory[/\\]|[/\\]memory(?:$|[\s"'/)])|(?:^|[\s"'=/~\\])memory\.md\b|(?:^|[\s"'=/~\\])instructions\.md\b`)
)

// normalizeRouterActivity enforces the strict semantic allowlist so raw paths,
// worker names, command flags, or jargon can never leave the hub.
func normalizeRouterActivity(act string) string {
	switch act {
	case routerActivityMemory,
		routerActivityProgress,
		routerActivityReading,
		routerActivityDispatch,
		routerActivityReplying,
		routerActivityRetrying:
		return act
	default:
		return ""
	}
}

func (sp *Super) routerActivityHoldDuration() time.Duration {
	if sp != nil && sp.routerActivityHold > 0 {
		return sp.routerActivityHold
	}
	return routerActivityDebounce
}

// clearRouterActivityLocked resets the ephemeral router micro-status immediately
// (no debounce) whenever the router settles, replies, or leaves an active chat turn.
func (sp *Super) clearRouterActivityLocked() bool {
	changed := sp.routerActivity != ""
	sp.routerActivity = ""
	sp.routerActivityChangedAt = time.Time{}
	if changed {
		sp.broadcastSSELocked()
	}
	return changed
}

// applyRouterActivityLocked updates sp.routerActivity with a 2s minimum-hold
// debounce so rapid tool bursts never flicker in the waiting indicator.
func (sp *Super) applyRouterActivityLocked(raw string, now time.Time) bool {
	next := normalizeRouterActivity(raw)
	if next == sp.routerActivity {
		return false
	}
	hold := sp.routerActivityHoldDuration()
	if sp.routerActivity == "" {
		if sp.routerActivityChangedAt.IsZero() || now.Sub(sp.routerActivityChangedAt) >= hold {
			sp.routerActivity = next
			sp.routerActivityChangedAt = now
			sp.broadcastSSELocked()
			return true
		}
		return false
	}
	if !sp.routerActivityChangedAt.IsZero() && now.Sub(sp.routerActivityChangedAt) < hold {
		return false
	}
	sp.routerActivity = next
	sp.routerActivityChangedAt = now
	sp.broadcastSSELocked()
	return true
}

func (sp *Super) routerHasRepliedLocked(asked time.Time) bool {
	if asked.IsZero() {
		return false
	}
	for i := len(sp.st.Entries) - 1; i >= 0 && !sp.st.Entries[i].At.Before(asked); i-- {
		ent := sp.st.Entries[i]
		if ent.Role == "collie" && len(ent.SwitchOptions) > 0 {
			continue
		}
		if r := ent.Role; r == "collie" || r == "user" {
			return r == "collie"
		}
	}
	return false
}

func (sp *Super) hasQueuedRouterChatLocked() bool {
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" && t.Source == "chat" && (len(t.Targets) == 0 || slices.Contains(t.Targets, routerName)) {
			return true
		}
	}
	return false
}

// refreshRouterActivity samples the router's live transcript only during an
// active human chat turn and updates the ephemeral semantic micro-status.
func (sp *Super) refreshRouterActivity(ctx context.Context, live map[string]liveAgent, routerStale bool, now time.Time) {
	a, alive := live[routerName]
	sp.mu.Lock()
	activeChat := alive && a.Status == "working" && !routerStale &&
		sp.dream == nil && sp.handover == nil &&
		!sp.routerHasRepliedLocked(sp.routerAskedAt) &&
		(sp.routerAskedChat || sp.hasQueuedRouterChatLocked())
	if !activeChat {
		sp.clearRouterActivityLocked()
		sp.mu.Unlock()
		return
	}
	askedAt := sp.routerAskedAt
	dir := sp.routerDir()
	srv := sp.s
	sp.mu.Unlock()

	raw := ""
	if srv != nil {
		raw = sp.probeRouterTranscriptActivity(srv, a, dir, askedAt)
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	stillActive := sp.dream == nil && sp.handover == nil &&
		!sp.routerHasRepliedLocked(sp.routerAskedAt) &&
		(sp.routerAskedChat || sp.hasQueuedRouterChatLocked())
	if !stillActive {
		sp.clearRouterActivityLocked()
		return
	}
	sp.applyRouterActivityLocked(raw, now)
}

func (sp *Super) probeRouterTranscriptActivity(srv *Server, a liveAgent, routerDir string, askedAt time.Time) string {
	msgs, _, ok := sp.loadRouterTranscript(srv, a.Kind, a.Session, a.Pane, routerDir)
	if !ok {
		return ""
	}
	return classifyRouterActivity(msgs, askedAt)
}

type pendingRouterDelivery struct {
	seq             uint64
	deliveredAt     time.Time
	paneID          string
	kind            string
	session         string
	prompt          string
	triggerIDs      []string
	preUserCnt      int
	wasMidTurn      bool
	midTurnSettled  bool
	observedWorking bool
	enterSent       bool
	attempts        int
}

const (
	defaultRouterAckDelay    = 5 * time.Second
	maxRouterDeliveryRetries = 2
)

func (sp *Super) routerAckWait() time.Duration {
	if sp != nil && sp.routerAckDelay > 0 {
		return sp.routerAckDelay
	}
	return defaultRouterAckDelay
}

type routerUserMsg struct {
	seq       int
	text      string
	startedAt int64
}

type routerTranscriptSnap struct {
	hasTranscript bool
	userCount     int
	recentUsers   []routerUserMsg
}

func (sp *Super) loadRouterTranscript(srv *Server, kind, sess, pane, routerDir string) ([]*Message, int, bool) {
	if sp == nil || srv == nil {
		return nil, 0, false
	}
	kind = normalizeRouterLiveKind(kind)
	path, format := srv.findTranscript(kind, "id", sess, pane, routerDir)
	if path == "" && sess != "" {
		path, format = srv.findTranscript(kind, "", "", pane, routerDir)
	}
	if path == "" {
		return nil, 0, false
	}
	sp.transcriptsMu.Lock()
	defer sp.transcriptsMu.Unlock()
	if sp.transcripts == nil {
		sp.transcripts = map[string]*transcript{}
	}
	ck := "router-act|" + path + "|" + format
	tr := sp.transcripts[ck]
	if tr == nil {
		tr = newTranscript(path, format)
		tr.openTail()
		for k := range sp.transcripts {
			if strings.HasPrefix(k, "router-act|") && k != ck {
				delete(sp.transcripts, k)
			}
		}
		sp.transcripts[ck] = tr
	} else {
		tr.update()
	}
	view := tr.view()
	out := make([]*Message, len(view))
	copy(out, view)
	return out, tr.userCount, true
}

func (sp *Super) readRouterTranscriptSnap(srv *Server, kind, sess, pane, routerDir string) routerTranscriptSnap {
	msgs, userCount, ok := sp.loadRouterTranscript(srv, kind, sess, pane, routerDir)
	if !ok {
		return routerTranscriptSnap{}
	}
	inView := 0
	for _, m := range msgs {
		if m != nil && m.Kind == "user" {
			inView++
		}
	}
	recent := make([]routerUserMsg, 0, inView)
	seq := userCount - inView
	for _, m := range msgs {
		if m != nil && m.Kind == "user" {
			seq++
			recent = append(recent, routerUserMsg{seq: seq, text: m.Text, startedAt: m.StartedAt})
		}
	}
	return routerTranscriptSnap{
		hasTranscript: true,
		userCount:     userCount,
		recentUsers:   recent,
	}
}

var collieTriggerTagRe = regexp.MustCompile(`#t\d+\b`)

func isTriggerIDChar(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '-'
}

func hasTriggerIDMarker(text, triggerID string) bool {
	tid := strings.TrimPrefix(strings.TrimSpace(triggerID), "#")
	if tid == "" || text == "" {
		return false
	}
	needle := "#" + tid
	for off := 0; off < len(text); {
		idx := strings.Index(text[off:], needle)
		if idx < 0 {
			return false
		}
		end := off + idx + len(needle)
		if end == len(text) || !isTriggerIDChar(text[end]) {
			return true
		}
		off = end
	}
	return false
}

func userMsgMatchesAnyTrigger(text string, triggerIDs []string) bool {
	for _, tid := range triggerIDs {
		if hasTriggerIDMarker(text, tid) {
			return true
		}
	}
	return false
}

func looksLikeOtherCollieBatch(text string, wantIDs []string) bool {
	if !collieTriggerTagRe.MatchString(text) {
		return false
	}
	return !userMsgMatchesAnyTrigger(text, wantIDs)
}

func (sp *Super) routerHasCollieReplySinceLocked(since time.Time) bool {
	if since.IsZero() {
		return false
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e.At.Before(since) {
			break
		}
		if e.Role == "collie" && len(e.SwitchOptions) == 0 && e.Tone != "peer-note" && e.Tone != "quota-switch" {
			return true
		}
	}
	return false
}

// verifyRouterPendingAck verifies that prompts delivered to the router were
// actually consumed into a turn. It returns true when it took a recovery action
// (sent Enter, re-delivered, handed off to error handling, or requeued) so the
// same tick skips overlapping router deliveries.
func (sp *Super) verifyRouterPendingAck(ctx context.Context, live map[string]liveAgent, routerStale bool, now time.Time) bool {
	if sp == nil || sp.s == nil || sp.s.herdr == nil {
		return false
	}
	sp.mu.Lock()
	if len(sp.routerPendingAck) == 0 || sp.st.Settings.Paused || sp.handover != nil || sp.dream != nil || sp.hubUpdating {
		sp.mu.Unlock()
		return false
	}
	a, alive := live[routerName]
	if !alive || a.Kind == "" || a.Status == "blocked" || a.LaunchPending || (!a.Ready && (a.Status == "unknown" || a.Kind == "codex")) {
		sp.mu.Unlock()
		return false
	}
	pending := append([]pendingRouterDelivery(nil), sp.routerPendingAck...)
	routerDir := sp.routerDir()
	effKind := sp.effectiveRouterSettingsLocked().RouterKind
	sp.mu.Unlock()

	pane := firstNonEmpty(a.Pane, pending[0].paneID)
	kind := normalizeRouterLiveKind(firstNonEmpty(a.Kind, pending[0].kind, effKind))
	sess := firstNonEmpty(a.Session, pending[0].session)
	snap := sp.readRouterTranscriptSnap(sp.s, kind, sess, pane, routerDir)

	confirmed := make([]string, len(pending))
	claimedSeq := map[int]bool{}
	maxClaimedSeq := 0
	if snap.hasTranscript {
		for i, ack := range pending {
			if len(ack.triggerIDs) == 0 {
				continue
			}
			minMs := ack.deliveredAt.Add(-5 * time.Second).UnixMilli()
			for _, u := range snap.recentUsers {
				if u.seq <= ack.preUserCnt && (u.startedAt == 0 || u.startedAt < minMs) {
					continue
				}
				if userMsgMatchesAnyTrigger(u.text, ack.triggerIDs) {
					confirmed[i] = "transcript-id"
					claimedSeq[u.seq] = true
					if u.seq > maxClaimedSeq {
						maxClaimedSeq = u.seq
					}
					break
				}
			}
		}
		for i, ack := range pending {
			if confirmed[i] != "" || snap.userCount <= ack.preUserCnt {
				continue
			}
			matched := false
			for _, u := range snap.recentUsers {
				if u.seq <= ack.preUserCnt || claimedSeq[u.seq] {
					continue
				}
				if len(ack.triggerIDs) > 0 && looksLikeOtherCollieBatch(u.text, ack.triggerIDs) {
					continue
				}
				claimedSeq[u.seq] = true
				if u.seq > maxClaimedSeq {
					maxClaimedSeq = u.seq
				}
				matched = true
				break
			}
			if !matched && len(snap.recentUsers) == 0 {
				matched = true
				if snap.userCount > maxClaimedSeq {
					maxClaimedSeq = snap.userCount
				}
			}
			if matched {
				confirmed[i] = "transcript-count"
			}
		}
	}

	routerWorking := a.Status == "working" && !routerStale
	routerIdle := a.Status == "idle" || a.Status == "done" || routerStale

	var due *pendingRouterDelivery
	sp.mu.Lock()
	confirmedBySeq := map[uint64]string{}
	for i, ack := range pending {
		reason := confirmed[i]
		if reason == "" {
			if (!ack.wasMidTurn || !snap.hasTranscript) && sp.routerHasCollieReplySinceLocked(ack.deliveredAt) {
				reason = "collie-reply"
			} else if !snap.hasTranscript && routerWorking && (!ack.wasMidTurn || ack.midTurnSettled) {
				reason = "working"
			}
		}
		if reason != "" {
			confirmedBySeq[ack.seq] = reason
			log.Printf("router delivery acked (%s): triggers=%v pane=%s mid_turn=%v attempt=%d elapsed=%s",
				reason, ack.triggerIDs, firstNonEmpty(pane, ack.paneID), ack.wasMidTurn, ack.attempts, now.Sub(ack.deliveredAt).Round(time.Millisecond))
		}
	}
	kept := sp.routerPendingAck[:0]
	for _, cur := range sp.routerPendingAck {
		if _, ok := confirmedBySeq[cur.seq]; ok {
			continue
		}
		if maxClaimedSeq > 0 && cur.preUserCnt < maxClaimedSeq {
			cur.preUserCnt = maxClaimedSeq
		}
		if routerWorking {
			if !cur.wasMidTurn || cur.midTurnSettled {
				cur.observedWorking = true
			} else {
				// Still finishing the turn that was already active on mid-turn send;
				// defer the idle ack timer until that turn completes.
				cur.deliveredAt = now
			}
		} else if routerIdle && cur.wasMidTurn {
			cur.midTurnSettled = true
		}
		kept = append(kept, cur)
	}
	if len(kept) == 0 {
		sp.routerPendingAck = nil
	} else {
		sp.routerPendingAck = kept
		if routerIdle {
			wait := sp.routerAckWait()
			for i := range sp.routerPendingAck {
				if now.Sub(sp.routerPendingAck[i].deliveredAt) >= wait {
					cp := sp.routerPendingAck[i]
					due = &cp
					break
				}
			}
		}
	}
	sp.mu.Unlock()

	if due == nil {
		return false
	}
	checkPane := firstNonEmpty(pane, due.paneID)
	if checkPane == "" {
		return false
	}
	rr, err := sp.s.herdr.Read(ctx, checkPane, "detection", "text", 0)
	if err != nil {
		return false
	}
	if wall, ok := detectCLIAuthWall(rr.Text); ok {
		log.Printf("router delivery ack: auth wall on %s (%s); hand off to router error path (triggers=%v)", checkPane, wall.Reason, due.triggerIDs)
		sp.mu.Lock()
		sp.routerPendingAck = nil
		sp.mu.Unlock()
		return true
	}
	if msg := routerScreenError(rr.Text); msg != "" {
		log.Printf("router delivery ack: screen error on %s; hand off to router error path (triggers=%v)", checkPane, due.triggerIDs)
		sp.mu.Lock()
		sp.routerPendingAck = nil
		sp.mu.Unlock()
		return true
	}
	if screenLooksActivelyWorking(rr.Text) || screenAsks(rr.Text) {
		log.Printf("router delivery acked (screen-active): triggers=%v pane=%s mid_turn=%v attempt=%d elapsed=%s",
			due.triggerIDs, checkPane, due.wasMidTurn, due.attempts, now.Sub(due.deliveredAt).Round(time.Millisecond))
		sp.mu.Lock()
		sp.removeRouterPendingAckLocked(due.seq)
		sp.mu.Unlock()
		return false
	}
	if screenHasUnsentPrompt(rr.Text, due.prompt) && !due.enterSent {
		if e := sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": checkPane, "keys": []string{"enter"}}, nil); e == nil {
			sentAt := time.Now()
			log.Printf("router delivery send-enter: triggers=%v pane=%s mid_turn=%v attempt=%d elapsed=%s",
				due.triggerIDs, checkPane, due.wasMidTurn, due.attempts, now.Sub(due.deliveredAt).Round(time.Millisecond))
			sp.mu.Lock()
			if idx := sp.findRouterPendingAckLocked(due.seq); idx >= 0 {
				sp.routerPendingAck[idx].enterSent = true
				sp.routerPendingAck[idx].deliveredAt = sentAt
				sp.routerPendingAck[idx].midTurnSettled = true
			}
			sp.mu.Unlock()
			return true
		}
	}
	if due.attempts < maxRouterDeliveryRetries {
		e := sp.s.herdr.Prompt(ctx, routerName, due.prompt)
		if e != nil && routerStale && isAgentBlockedWorkingErr(e) {
			e = sp.s.herdr.PromptPaneDirect(ctx, checkPane, due.prompt)
		}
		if e == nil {
			retryAt := time.Now()
			log.Printf("router delivery retry: triggers=%v pane=%s mid_turn=%v attempt=%d/%d elapsed=%s",
				due.triggerIDs, checkPane, due.wasMidTurn, due.attempts+1, maxRouterDeliveryRetries, now.Sub(due.deliveredAt).Round(time.Millisecond))
			sp.mu.Lock()
			if idx := sp.findRouterPendingAckLocked(due.seq); idx >= 0 {
				cur := &sp.routerPendingAck[idx]
				cur.attempts++
				cur.enterSent = false
				cur.deliveredAt = retryAt
				cur.midTurnSettled = true
				cur.observedWorking = false
				cur.paneID = checkPane
				if cur.kind == "" {
					cur.kind = kind
				}
				if cur.session == "" {
					cur.session = sess
				}
			}
			sp.routerStaleWorking = false
			sp.routerIdleScreen = screenMark{}
			sp.mu.Unlock()
			return true
		}
		var he *HerdrError
		if errors.As(e, &he) && (he.Code == "agent_blocked" || he.Code == "agent_not_ready") {
			log.Printf("router delivery retry deferred (%s): triggers=%v pane=%s attempt=%d/%d", he.Code, due.triggerIDs, checkPane, due.attempts+1, maxRouterDeliveryRetries)
			return false
		}
		log.Printf("router delivery retry failed: triggers=%v pane=%s attempt=%d/%d err=%v", due.triggerIDs, checkPane, due.attempts+1, maxRouterDeliveryRetries, e)
		sp.mu.Lock()
		if idx := sp.findRouterPendingAckLocked(due.seq); idx >= 0 {
			sp.routerPendingAck[idx].attempts++
			sp.routerPendingAck[idx].enterSent = false
			sp.routerPendingAck[idx].deliveredAt = time.Now()
		}
		sp.mu.Unlock()
		return true
	}

	// Retries exhausted: restore queued triggers and surface an explicit alert in chat:main.
	sp.mu.Lock()
	if !sp.removeRouterPendingAckLocked(due.seq) {
		sp.mu.Unlock()
		return false
	}
	requeued := sp.requeueTriggersForRouterLocked(due.triggerIDs)
	if len(due.triggerIDs) > 0 && len(sp.routerTurnTriggers) > 0 {
		dropSet := map[string]bool{}
		for _, id := range due.triggerIDs {
			dropSet[id] = true
		}
		rem := sp.routerTurnTriggers[:0]
		for _, id := range sp.routerTurnTriggers {
			if !dropSet[id] {
				rem = append(rem, id)
			}
		}
		sp.routerTurnTriggers = rem
	}
	if len(sp.routerPendingAck) == 0 {
		sp.routerAskedAt = time.Time{}
		sp.routerAskedChat = false
		sp.routerTurnTriggers = nil
		sp.clearRouterActivityLocked()
	}
	log.Printf("router delivery requeued: triggers=%v requeued=%d pane=%s mid_turn=%v attempts=%d elapsed=%s",
		due.triggerIDs, requeued, checkPane, due.wasMidTurn, due.attempts, now.Sub(due.deliveredAt).Round(time.Millisecond))
	text := fmt.Sprintf("Collie 投递消息后连续 %d 次未被终端消费，已将消息放回队列等待重投；可以在终端里检查 Collie 会话，或在 自动化 → 设置 里重启/切换引擎", due.attempts)
	dup := false
	for i := len(sp.st.Entries) - 1; i >= 0 && i >= len(sp.st.Entries)-6; i-- {
		if e := sp.st.Entries[i]; e.Role == "event" && e.Ref == routerName && e.Tone == "error" && e.Text == text && time.Since(e.At) < 10*time.Minute {
			dup = true
			break
		}
	}
	if !dup {
		sp.addEntryLocked("event", mainThread, text, routerName, "error")
	}
	sp.mu.Unlock()
	return true
}

func (sp *Super) findRouterPendingAckLocked(seq uint64) int {
	for i := range sp.routerPendingAck {
		if sp.routerPendingAck[i].seq == seq {
			return i
		}
	}
	return -1
}

func (sp *Super) removeRouterPendingAckLocked(seq uint64) bool {
	idx := sp.findRouterPendingAckLocked(seq)
	if idx < 0 {
		return false
	}
	sp.routerPendingAck = append(sp.routerPendingAck[:idx], sp.routerPendingAck[idx+1:]...)
	if len(sp.routerPendingAck) == 0 {
		sp.routerPendingAck = nil
	}
	return true
}

// classifyRouterActivity inspects the current turn's transcript messages and
// maps the router's latest tool/output into one of the five semantic codes
// (or "" for the default thinking state).
func classifyRouterActivity(msgs []*Message, since time.Time) string {
	if len(msgs) == 0 {
		return ""
	}
	var minStartMs int64
	if !since.IsZero() {
		minStartMs = since.Add(-5 * time.Second).UnixMilli()
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m == nil {
			continue
		}
		if m.Kind == "user" || m.Kind == "compaction" {
			break
		}
		if minStartMs > 0 && m.StartedAt > 0 && m.StartedAt < minStartMs {
			break
		}
		switch m.Kind {
		case "tool":
			if isPlanToolName(m.Name) {
				continue
			}
			return classifyRouterToolActivity(m)
		case "assistant":
			if m.Phase == "interim" {
				continue
			}
			if strings.TrimSpace(m.Text) != "" {
				return routerActivityReplying
			}
		case "thought":
			return ""
		}
	}
	return ""
}

func classifyRouterToolActivity(m *Message) string {
	if m == nil {
		return ""
	}
	name := strings.ToLower(strings.TrimSpace(m.Name))
	cat := strings.ToLower(strings.TrimSpace(m.Category))
	if cat == "" {
		cat = toolCategory(m.Name, m.Subagent)
	}
	blob := strings.TrimSpace(m.Input + "\n" + m.Summary + "\n" + m.Detail)

	if matches := routerCollieCmdRe.FindAllStringSubmatch(blob, -1); len(matches) > 0 {
		best := ""
		for _, sub := range matches {
			cmd := strings.ToLower(sub[1])
			arg := ""
			if len(sub) > 2 {
				arg = strings.ToLower(sub[2])
			}
			switch cmd {
			case "reply":
				return routerActivityReplying
			case "feishu":
				if arg == "reply" {
					return routerActivityReplying
				}
				if best == "" {
					best = routerActivityProgress
				}
			case "forge":
				if arg == "comment" {
					return routerActivityReplying
				}
				if best == "" {
					best = routerActivityProgress
				}
			case "spawn", "send", "stop", "answer", "subscribe":
				best = routerActivityDispatch
			case "memory":
				if best == "" {
					best = routerActivityMemory
				}
			case "list", "show", "timer", "peer", "plugin", "hook", "status":
				if best == "" {
					best = routerActivityProgress
				}
			}
		}
		if best != "" {
			return best
		}
	}
	if routerHerdrCmdRe.MatchString(blob) {
		return routerActivityProgress
	}
	if cat == "subagent" || name == "manage_task" || name == "manage_subagents" {
		if name == "manage_task" || name == "manage_subagents" {
			return routerActivityProgress
		}
		return routerActivityDispatch
	}
	if routerMemoryRefRe.MatchString(blob) {
		return routerActivityMemory
	}
	switch cat {
	case "read", "search", "web", "command":
		return routerActivityReading
	}
	return ""
}
