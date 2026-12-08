package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"
)

// Manual handover guard errors, mapped to HTTP status codes by the API layer.
var (
	ErrHandoverRouterDown  = errors.New("collie router is not running")
	ErrHandoverInProgress  = errors.New("a handover is already in progress")
	ErrHandoverRouterBusy  = errors.New("collie is still answering; wait for the turn to finish")
	ErrHandoverHubUpdating = errors.New("hub is updating")
)

// Collie's own session grows with every event it handles. Before it fills up,
// Collie hands over: it writes what matters into memory/, then the hub
// starts it again in a fresh session that begins by reading it. The
// old session stays readable from the handover line in chat.

// What a session reads up front from memory/. upFrontBudget covers the up-front
// files (instructions.md, notes/index.md, tasks/index.md) and is the number
// every prompt and the memory page judge against (10 KB fits ~3K tokens of
// 3-byte UTF-8 Chinese); messages.md is written by the hub and shown separately.
const upFrontBudget = 10 << 10

const (
	// routerRotateMaxTokens caps automatic handover regardless of model window
	// size (e.g. 512K/1M models) so rotation triggers at min(RotatePct%, 150K).
	routerRotateMaxTokens = 150000

	// Short-TTL / default idle rotation profile for engines whose prompt cache
	// expires within minutes (such as 5-minute Anthropic API/Bedrock/Vertex
	// caches, OpenAI Codex, Cursor, or unrecognized engines without verified
	// long-cache retention). Enforcing >= 30m idle and >= 80K tokens avoids
	// silent mid-conversation amnesia during active multi-turn collaboration.
	routerIdleDefaultCacheTTL              = 30 * time.Minute
	routerIdleDefaultCacheRotateTokens     = 80000
	routerIdleClaudeShortCacheRotateTokens = 80000
	// routerIdleActiveHumanProtectWindow blocks unflushed silent rotation while
	// the human has been actively conversing within this window.
	routerIdleActiveHumanProtectWindow = 30 * time.Minute
	// Minimum context growth above a freshly sampled startup baseline before
	// idle cold-cache rotation triggers (effectiveMin = max(floor, baseline+30K, baseline*1.5)).
	routerIdleBaselineMinGrowthTokens = 30000

	// Long-TTL prompt-cache profile for engines with verified ~1h+ prompt
	// cache retention (Antigravity/Gemini, and Claude Code sessions observed
	// or explicitly configured with 1-hour ephemeral prompt caching).
	routerIdleLongCacheTTL          = 60 * time.Minute
	routerIdleLongCacheRotateTokens = 100000
)

// idleColdCachePolicy defines the idle duration and context-size thresholds
// for lightweight pre-wake rotation of an idle router session.
type idleColdCachePolicy struct {
	ttl       time.Duration
	minTokens int
}

var (
	// defaultIdleColdCachePolicy applies to short-TTL and default engines
	// (including Codex and non-1h Claude setups).
	defaultIdleColdCachePolicy = idleColdCachePolicy{
		ttl:       routerIdleDefaultCacheTTL,
		minTokens: routerIdleDefaultCacheRotateTokens,
	}

	// longIdleColdCachePolicy applies only to engines with verified long-lived
	// prompt caching (Antigravity/Gemini, and Claude Code with 1h cache).
	longIdleColdCachePolicy = idleColdCachePolicy{
		ttl:       routerIdleLongCacheTTL,
		minTokens: routerIdleLongCacheRotateTokens,
	}
)

func parseTruthyEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// claudeEnvCacheTTL resolves an explicit prompt-cache TTL override from
// Claude Code settings.json env or process environment. Returns 0 when no
// explicit TTL setting is present so callers can fall back to the 5m default.
func claudeEnvCacheTTL(cfg claudeSettings) time.Duration {
	for _, k := range []string{"DISABLE_PROMPT_CACHING", "DISABLE_PROMPT_CACHING_1H", "ENABLE_PROMPT_CACHING_5M"} {
		if parseTruthyEnv(cfg.env(k)) {
			return routerIdleDefaultCacheTTL
		}
	}
	if parseTruthyEnv(cfg.env("ENABLE_PROMPT_CACHING_1H")) {
		return routerIdleLongCacheTTL
	}
	for _, k := range []string{"CLAUDE_CODE_PROMPT_CACHE_TTL", "ANTHROPIC_PROMPT_CACHE_TTL"} {
		raw := strings.ToLower(strings.TrimSpace(cfg.env(k)))
		if raw == "" {
			continue
		}
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return 0
}

// idleColdCacheMinTTLForKind returns the shortest possible idle TTL for kind
// before reading transcript metadata, avoiding disk I/O on clearly warm turns.
func idleColdCacheMinTTLForKind(kind string) time.Duration {
	if normalizeRouterLiveKind(strings.ToLower(strings.TrimSpace(kind))) == "agy" {
		return routerIdleLongCacheTTL
	}
	return routerIdleDefaultCacheTTL
}

// idleColdCacheFloorTokens returns the fallback floor token threshold for an
// idle cold-cache policy when a session's startup baseline has not been
// sampled (e.g. Hub restarted and adopted an already-running session) or is
// small: 100K for long-TTL (>= 60m) and 80K for all short-TTL engines
// (Codex, non-1h Claude, Cursor, custom short-TTL plugins).
func idleColdCacheFloorTokens(kind string, ttl time.Duration) int {
	if ttl >= routerIdleLongCacheTTL {
		return routerIdleLongCacheRotateTokens
	}
	if normalizeRouterLiveKind(strings.ToLower(strings.TrimSpace(kind))) == "claude" {
		return routerIdleClaudeShortCacheRotateTokens
	}
	return routerIdleDefaultCacheRotateTokens
}

func clampShortIdleTTL(ttl time.Duration) time.Duration {
	if ttl < routerIdleDefaultCacheTTL {
		return routerIdleDefaultCacheTTL
	}
	return ttl
}

// effectiveIdleColdCacheMinTokens computes the adaptive context-size threshold
// for idle cold-cache rotation from the policy floor and the session's first
// observed non-zero startup baseline:
//
//	effectiveMin = max(floorMin, baselineTokens + 30000, baselineTokens * 3 / 2)
//
// When baselineTokens <= 0 (e.g. after a Hub restart adopts an existing
// session without observing its first turn), it falls back cleanly to floorMin.
func effectiveIdleColdCacheMinTokens(floorMin, baselineTokens int) int {
	eff := floorMin
	if baselineTokens > 0 {
		if byGrowth := baselineTokens + routerIdleBaselineMinGrowthTokens; byGrowth > eff {
			eff = byGrowth
		}
		if byRatio := baselineTokens * 3 / 2; byRatio > eff {
			eff = byRatio
		}
	}
	return eff
}

// idleColdCachePolicyForSession resolves the idle cold-cache rotation policy
// (TTL and floor token threshold) for a router session.
//   - declaredTTL > 0 (from an agent plugin manifest `cache_ttl` or override):
//     enforces at least routerIdleDefaultCacheTTL (30m) and 100K floor when
//     >= 60m (80K otherwise).
//   - antigravity (agy): always uses the 60m / 100K long-cache profile.
//   - claude: checks observed transcript cache TTL first (subscription Claude
//     Code logs ephemeral_1h_input_tokens), then explicit settings/env, falling
//     back to the 30m / 80K short-TTL floor (API key / Bedrock / Vertex).
//   - codex and all other engines: use the relaxed 30m / 80K default so active
//     multi-turn discussions are never silently dropped after brief pauses.
func idleColdCachePolicyForSession(kind string, u ctxUsage, claudeCfg claudeSettings, declaredTTL time.Duration) idleColdCachePolicy {
	if declaredTTL > 0 {
		ttl := clampShortIdleTTL(declaredTTL)
		return idleColdCachePolicy{
			ttl:       ttl,
			minTokens: idleColdCacheFloorTokens(kind, ttl),
		}
	}
	switch normalizeRouterLiveKind(strings.ToLower(strings.TrimSpace(kind))) {
	case "agy":
		return longIdleColdCachePolicy
	case "claude":
		ttl := u.CacheTTL
		if ttl <= 0 {
			ttl = claudeEnvCacheTTL(claudeCfg)
		}
		if ttl >= routerIdleLongCacheTTL {
			return longIdleColdCachePolicy
		}
		ttl = clampShortIdleTTL(ttl)
		return idleColdCachePolicy{
			ttl:       ttl,
			minTokens: routerIdleClaudeShortCacheRotateTokens,
		}
	default:
		return defaultIdleColdCachePolicy
	}
}

// shouldRotateForSize reports whether a router context usage warrants automatic
// handover under min(rotatePct%, routerRotateMaxTokens, autoCompactWindow).
// rotatePct <= 0 disables automatic rotation completely.
func shouldRotateForSize(u ctxUsage, rotatePct int) (bool, string) {
	if rotatePct <= 0 || u.Used <= 0 {
		return false, ""
	}
	if u.Pct() >= rotatePct {
		return true, "pct"
	}
	capTokens := routerRotateMaxTokens
	if u.AutoCompactWindow > 0 && u.AutoCompactWindow < capTokens {
		capTokens = u.AutoCompactWindow
	}
	if u.Used >= capTokens {
		return true, "tokens"
	}
	return false, ""
}

// shouldRotateIdleColdCache reports whether an idle router session has crossed
// its engine-specific prompt-cache TTL while holding a heavy context (using
// the policy floor without a sampled startup baseline).
func shouldRotateIdleColdCache(kind string, u ctxUsage, rotatePct int, idleDur time.Duration, claudeCfg claudeSettings, declaredTTL time.Duration) bool {
	return shouldRotateIdleColdCacheWithBaseline(kind, u, rotatePct, idleDur, claudeCfg, declaredTTL, 0)
}

// shouldRotateIdleColdCacheWithBaseline reports whether an idle router session
// has crossed its engine-specific prompt-cache TTL and grown substantially
// beyond its sampled startup baseline (or fallback floor when baselineTokens==0).
func shouldRotateIdleColdCacheWithBaseline(kind string, u ctxUsage, rotatePct int, idleDur time.Duration, claudeCfg claudeSettings, declaredTTL time.Duration, baselineTokens int) bool {
	if rotatePct <= 0 {
		return false
	}
	p := idleColdCachePolicyForSession(kind, u, claudeCfg, declaredTTL)
	minTokens := effectiveIdleColdCacheMinTokens(p.minTokens, baselineTokens)
	return idleDur >= p.ttl && u.Used >= minTokens
}

func (sp *Super) resetRouterBaselineLocked(arm bool) {
	if sp == nil {
		return
	}
	sp.routerBaselineTokens = 0
	sp.routerBaselineKey = ""
	sp.routerBaselineArmed = arm
}

func routerBaselineIdentity(sess, pane string) string {
	if s := strings.TrimSpace(sess); s != "" {
		return "s:" + s
	}
	if p := strings.TrimSpace(pane); p != "" {
		return "p:" + p
	}
	return ""
}

// observeRouterBaselineLocked samples the first non-zero context usage of a
// freshly launched/rotated router session as its startup baseline. Sessions
// adopted across a Hub restart keep routerBaselineTokens==0 (falling back to
// policy floorMin) unless the underlying session ID visibly rotates later.
func (sp *Super) observeRouterBaselineLocked(sess, pane string, used int, ended bool) {
	if sp == nil || sp.routerLaunching || sp.handover != nil || sp.dream != nil || ended {
		return
	}
	key := routerBaselineIdentity(sess, pane)
	if prev := sp.routerBaselineKey; prev != "" && key != "" && prev != key {
		sameKind := (strings.HasPrefix(prev, "s:") && strings.HasPrefix(key, "s:")) ||
			(strings.HasPrefix(prev, "p:") && strings.HasPrefix(key, "p:"))
		if sameKind {
			sp.routerBaselineTokens = 0
			sp.routerBaselineKey = ""
			sp.routerBaselineArmed = true
		} else if strings.HasPrefix(prev, "p:") && strings.HasPrefix(key, "s:") {
			// Session ID became known for the same pane: upgrade identity without resetting.
			sp.routerBaselineKey = key
		}
	}
	if used <= 0 {
		return
	}
	if sp.routerBaselineArmed {
		sp.routerBaselineTokens = used
		sp.routerBaselineKey = key
		sp.routerBaselineArmed = false
		return
	}
	if sp.routerBaselineKey == "" && key != "" {
		sp.routerBaselineKey = key
	}
}

const activeHandoverKVKey = "active_handover"

type activeHandoverMarker struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind,omitempty"`
	Session string    `json:"session,omitempty"`
	Pane    string    `json:"pane,omitempty"`
	Pct     int       `json:"pct,omitempty"`
	Worked  bool      `json:"worked,omitempty"`
}

type handover struct {
	at      time.Time
	kind    string
	session string
	pane    string
	pct     int
	worked  bool // the router picked up the flush prompt
}

func (sp *Super) setActiveHandover(h *handover) {
	if sp == nil || sp.db == nil || h == nil {
		return
	}
	m := activeHandoverMarker{
		At:      h.at,
		Kind:    h.kind,
		Session: strings.TrimSpace(h.session),
		Pane:    strings.TrimSpace(h.pane),
		Pct:     h.pct,
		Worked:  h.worked,
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, activeHandoverKVKey, string(b))
}

func (sp *Super) clearActiveHandover() {
	if sp == nil || sp.db == nil {
		return
	}
	sp.db.Exec(`DELETE FROM kv WHERE k=?`, activeHandoverKVKey)
}

func (sp *Super) loadActiveHandover() (activeHandoverMarker, bool) {
	if sp == nil || sp.db == nil {
		return activeHandoverMarker{}, false
	}
	var raw string
	if sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, activeHandoverKVKey).Scan(&raw) != nil || strings.TrimSpace(raw) == "" {
		return activeHandoverMarker{}, false
	}
	var m activeHandoverMarker
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return activeHandoverMarker{}, false
	}
	if m.Session == "" && m.Pane == "" {
		return activeHandoverMarker{}, false
	}
	if m.At.IsZero() {
		m.At = time.Now()
	}
	return m, true
}

func (h *handover) matchesPaneOrSession(pane, kind, session string) bool {
	if h == nil {
		return false
	}
	pane = strings.TrimSpace(pane)
	session = strings.TrimSpace(session)
	if session != "" && strings.TrimSpace(h.session) != "" && session == strings.TrimSpace(h.session) {
		if kind == "" || h.kind == "" || canonicalSessionKind(normalizeRouterLiveKind(kind)) == canonicalSessionKind(normalizeRouterLiveKind(h.kind)) {
			return true
		}
	}
	if pane != "" && strings.TrimSpace(h.pane) != "" && pane == strings.TrimSpace(h.pane) {
		if session == "" || strings.TrimSpace(h.session) == "" || session == strings.TrimSpace(h.session) {
			return true
		}
	}
	return false
}

func (sp *Super) handingOver() bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.handover != nil
}

// rotateAtLocked is the usage (percent) that triggers a handover; 0 = never.
func (sp *Super) rotateAtLocked() int {
	switch p := sp.st.Settings.RotatePct; {
	case p < 0:
		return 0
	case p == 0:
		return 60
	default:
		return p
	}
}

// claudeWindow returns the effective context window for native Claude Code
// sessions. Its logs omit the window size: explicit --settings / settings.json
// env (CLAUDE_CODE_MAX_CONTEXT_TOKENS, falling back to CLAUDE_CODE_AUTO_COMPACT_WINDOW)
// takes priority; otherwise 1M for a "[1m]" model and 200k for the rest.
func (s *Server) claudeWindow(args []string) int {
	return s.claudeWindowSpec(args).effectiveWindow()
}

// normalizeRouterLiveKind canonicalizes a live router agent kind reported by
// Herdr or settings into the transcript/history canonical kind.
func normalizeRouterLiveKind(kind string) string {
	switch kind {
	case "antigravity":
		return "agy"
	case "cursor-agent":
		return "cursor"
	case "oh-my-pi":
		return "omp"
	default:
		return kind
	}
}

// isACPBridgeRouterKind reports whether kind runs through Collie's ACP bridge
// transcript pipeline (`collie _bridge <kind>`): either a built-in bridge kind
// (such as Cursor) or a local standalone ACP plugin. Native engines and local
// standalone TUI plugins return false.
func isACPBridgeRouterKind(s *Server, kind string) bool {
	if isBridgeKind(kind) {
		return true
	}
	if kind == "" || kind == "claude" || kind == "codex" || kind == "agy" || kind == "antigravity" {
		return false
	}
	if s != nil {
		if p := s.localStandalonePlugin(kind); p != nil {
			return p.Protocol == "acp"
		}
	}
	return true
}

// routerWindowLocked returns the fallback context window for the configured
// router when its transcript omits an explicit window size. Plugin/override
// declarations, per-model windows, and native Claude settings are resolved
// cleanly without bleeding ~/.claude/settings.json onto unrelated engines.
func (sp *Super) routerWindowLocked() int {
	eff := sp.effectiveRouterSettingsLocked()
	activeKind := sp.routerActiveAgentKindLocked(false, "", eff)
	activeModel := sp.routerActiveModelLocked(false, eff)
	args := sp.routerArgsLocked()
	var configured contextWindowSpec
	if sp.s != nil {
		configured = sp.s.resolveConfiguredRouterWindow(activeKind, activeModel, eff.EngineOverrides, eff.AskPermissions)
	}
	return sp.routerFallbackWindow(activeKind, activeModel, args, configured).effectiveWindow()
}

func (sp *Super) checkHandover(ctx context.Context, live map[string]liveAgent, queued bool) {
	sp.checkHandoverAt(ctx, live, queued, sp.now())
}

func (sp *Super) checkHandoverAt(ctx context.Context, live map[string]liveAgent, queued bool, now time.Time) {
	a, alive := live[routerName]
	sp.mu.Lock()
	h := sp.handover
	if !alive || sp.dream != nil {
		sp.routerUsage = ctxUsage{}
		sp.mu.Unlock()
		return
	}
	at := sp.rotateAtLocked()
	paused := sp.st.Settings.Paused
	hubUpdating := sp.isHubUpdatingLocked()
	launched, asked := sp.routerLaunchAt, sp.routerAskedAt
	eff := sp.effectiveRouterSettingsLocked()
	pending := sp.routerPendingLocked(a.Kind, eff)
	launching, retrying := sp.routerLaunching, sp.routerRetrying
	pendingAck := len(sp.routerPendingAck) > 0
	typing := now.Before(sp.webTypingUntil)
	retryAfter := sp.pendingHandoverRetryAfter
	sp.mu.Unlock()

	kind := normalizeRouterLiveKind(a.Kind)
	win := sp.resolveRouterWindow(ctx, a, now)
	u, sess := sp.routerContextUsageWithSpec(a, win)
	endedSess := sess != "" && sp.isEndedRouterSession(kind, sess)
	sp.mu.Lock()
	sp.observeRouterBaselineLocked(sess, a.Pane, u.Used, endedSess)
	usageChanged := sp.routerUsage != u
	sp.routerUsage = u
	if usageChanged {
		sp.broadcastSSELocked()
	}
	sp.mu.Unlock()

	idle := a.Status == "idle" || a.Status == "done"
	if h != nil {
		// If a newer canonical router has already replaced the handover pane/session
		// (for example across a hub restart right after handover), retire the stale
		// handover marker without restarting the healthy canonical router.
		if !h.matchesPaneOrSession(a.Pane, kind, sess) &&
			((h.pane != "" && a.Pane != "" && a.Pane != h.pane) || (h.session != "" && sess != "" && sess != h.session)) &&
			!sp.isEndedRouterSession(kind, sess) {
			sp.retireSupersededHandover(ctx, h, a, now)
			return
		}
		var persistWorked *handover
		sp.mu.Lock()
		if a.Status == "working" && !h.worked {
			h.worked = true
			cp := *h
			persistWorked = &cp
		}
		worked := h.worked
		sp.mu.Unlock()
		if persistWorked != nil {
			sp.setActiveHandover(persistWorked)
		}
		wait := now.Sub(h.at)
		if (worked && idle && wait > 5*time.Second) || (!worked && idle && wait > 90*time.Second) || wait > 5*time.Minute {
			sp.finishHandover(ctx, h)
		}
		return
	}
	// Automatically and silently apply pending router settings (e.g. model switch)
	// in the first safe idle window without requiring a manual banner click.
	if pending && !paused && !hubUpdating && idle && !queued && asked.IsZero() && !pendingAck && !launching && !retrying && !typing &&
		(retryAfter.IsZero() || !now.Before(retryAfter)) && sp.s != nil && sp.s.herdr != nil {
		if sess != "" {
			if err := sp.writeRouterFiles(); err != nil {
				log.Printf("router files: %v", err)
			}
			if err := sp.s.herdr.Prompt(ctx, routerName, sp.handoverPrompt(u)); err != nil {
				log.Printf("pending auto-handover prompt: %v", err)
				sp.mu.Lock()
				sp.pendingHandoverRetryAfter = now.Add(30 * time.Second)
				sp.mu.Unlock()
				return
			}
			hNew := &handover{at: now, kind: kind, session: sess, pane: a.Pane, pct: u.Pct()}
			sp.mu.Lock()
			sp.handover = hNew
			sp.routerIdleSince = time.Time{}
			sp.pendingHandoverRetryAfter = time.Time{}
			sp.addSilentEntryLocked("event", mainThread, "Collie 新模型配置已保存，正在无感交接记忆并切换新会话", "", "info")
			sp.mu.Unlock()
			sp.setActiveHandover(hNew)
			return
		}
		sp.mu.Lock()
		sp.pendingHandoverRetryAfter = now.Add(30 * time.Second)
		sp.mu.Unlock()
		if err := sp.RestartRouter(ctx); err != nil {
			log.Printf("pending auto-restart: %v", err)
		} else {
			sp.mu.Lock()
			sp.pendingHandoverRetryAfter = time.Time{}
			sp.mu.Unlock()
		}
		return
	}
	// Only between conversations: nothing queued, the last batch answered, and
	// not right after a (re)start.
	rotate, reason := shouldRotateForSize(u, at)
	if !rotate || paused || hubUpdating || !idle || queued || !asked.IsZero() || (!launched.IsZero() && now.Sub(launched) < 5*time.Minute) || sess == "" {
		return
	}
	prompt := sp.handoverPrompt(u)
	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router files: %v", err)
	}
	if err := sp.s.herdr.Prompt(ctx, routerName, prompt); err != nil {
		log.Printf("handover prompt: %v", err)
		return
	}
	hNew := &handover{at: now, kind: kind, session: sess, pane: a.Pane, pct: u.Pct()}
	sp.mu.Lock()
	sp.handover = hNew
	sp.routerIdleSince = time.Time{}
	notice := fmt.Sprintf("Collie 的上下文用了 %d%%，正在把要记住的事写进记忆，马上换一个新会话", u.Pct())
	if reason == "tokens" && u.Pct() < at {
		notice = fmt.Sprintf("Collie 的上下文已达 %dK tokens（%d%%），正在把要记住的事写进记忆，马上换一个新会话", (u.Used+500)/1000, u.Pct())
	}
	sp.addSilentEntryLocked("event", mainThread, notice, "", "info")
	sp.mu.Unlock()
	sp.setActiveHandover(hNew)
}

func (sp *Super) queuedTriggerEntryIDsLocked() map[string]bool {
	if sp == nil || sp.st == nil {
		return nil
	}
	var out map[string]bool
	for _, t := range sp.st.Triggers {
		if t == nil || t.Entry == "" {
			continue
		}
		if t.Status == "queued" || sp.routerDelivering[t.ID] {
			if out == nil {
				out = map[string]bool{}
			}
			out[t.Entry] = true
		}
	}
	return out
}

// hasRecentHumanInteractionLocked reports whether a prior human message
// (excluding entries belonging to triggers currently queued/delivering to wake
// the router) occurred within window of now. Caller holds sp.mu.
func (sp *Super) hasRecentHumanInteractionLocked(now time.Time, window time.Duration) bool {
	if sp == nil || sp.st == nil || window <= 0 {
		return false
	}
	if now.IsZero() {
		now = sp.now()
	}
	cutoff := now.Add(-window)
	exclude := sp.queuedTriggerEntryIDsLocked()
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil {
			continue
		}
		if !e.At.IsZero() && e.At.Before(cutoff) {
			return false
		}
		if e.Role != "user" {
			continue
		}
		if e.ID != "" && exclude[e.ID] {
			continue
		}
		if !e.At.IsZero() {
			return true
		}
	}
	if sp.db != nil && len(sp.st.Entries) >= 600 {
		if oldest := sp.st.Entries[0]; oldest != nil && !oldest.At.IsZero() && !oldest.At.Before(cutoff) {
			rows, err := sp.db.Query(`SELECT data FROM entries WHERE at >= ? ORDER BY n DESC LIMIT 100`, cutoff.Unix())
			if err == nil {
				defer rows.Close()
				for rows.Next() {
					var raw string
					if rows.Scan(&raw) != nil {
						continue
					}
					var e Entry
					if json.Unmarshal([]byte(raw), &e) != nil || e.Role != "user" || e.At.IsZero() || e.At.Before(cutoff) {
						continue
					}
					if e.ID != "" && exclude[e.ID] {
						continue
					}
					return true
				}
			}
		}
	}
	return false
}

// hasUnresolvedPendingApprovalLocked reports whether there is an open approval
// token (pending or activated-not-yet-used), a queued trigger carrying an
// approval token, or an unanswered --opt decision card awaiting confirmation.
// Caller holds sp.mu.
func (sp *Super) hasUnresolvedPendingApprovalLocked(now time.Time) bool {
	if sp == nil || sp.st == nil {
		return false
	}
	if now.IsZero() {
		now = sp.now()
	}
	sp.ensureApprovalTokensLoadedLocked()
	for _, rec := range sp.approvalTokens {
		if rec == nil {
			continue
		}
		if rec.Status != approvalStatusPending && rec.Status != approvalStatusActive {
			continue
		}
		if !rec.ExpiresAt.IsZero() && !rec.ExpiresAt.After(now) {
			continue
		}
		return true
	}
	for _, t := range sp.st.Triggers {
		if t != nil && t.Status == "queued" && strings.TrimSpace(t.ApprovalToken) != "" {
			return true
		}
	}
	for _, p := range sp.pendingLocked(now) {
		if len(p.Options) > 0 {
			return true
		}
	}
	return false
}

// maybeRotateIdleColdRouter checks whether an idle router about to be woken
// has exceeded its engine-specific prompt-cache TTL and context-size threshold
// (see idleColdCachePolicyForSession) outside the active-conversation
// protection window (no recent human turn within 30m and no unresolved pending
// approval / open --opt card). When true, it performs a lightweight session
// rotation (refreshing memory/messages.md, archiving the previous session as
// unflushed, recording a one-shot startup pointer + deterministic <=3KB recent
// conversation snapshot, and restarting fresh without sending an expensive
// cold-cache flush prompt to the old session) and returns true so queued
// triggers wait for the fresh router session.
func (sp *Super) maybeRotateIdleColdRouter(ctx context.Context, live map[string]liveAgent, routerStale bool, now time.Time) bool {
	a, alive := live[routerName]
	if !alive || a.Kind == "" || a.LaunchPending {
		return false
	}
	idle := a.Status == "idle" || a.Status == "done" || routerStale
	if !idle {
		return false
	}
	kind := normalizeRouterLiveKind(a.Kind)
	sp.mu.Lock()
	routerKind := sp.st.Settings.RouterKind
	at := sp.rotateAtLocked()
	if at <= 0 || sp.st.Settings.Paused || sp.isHubUpdatingLocked() || sp.handover != nil || sp.dream != nil ||
		sp.routerLaunching || sp.routerRetrying || !sp.routerAskedAt.IsZero() || len(sp.routerPendingAck) > 0 {
		sp.mu.Unlock()
		return false
	}
	if sp.hasRecentHumanInteractionLocked(now, routerIdleActiveHumanProtectWindow) || sp.hasUnresolvedPendingApprovalLocked(now) {
		sp.mu.Unlock()
		return false
	}
	idleSince := sp.routerIdleSince
	launched := sp.routerLaunchAt
	if idleSince.IsZero() {
		sp.mu.Unlock()
		return false
	}
	idleDur := now.Sub(idleSince)
	sp.mu.Unlock()

	declaredTTL := time.Duration(0)
	if sp.s != nil {
		declaredTTL = sp.s.routerDeclaredCacheTTL(firstNonEmpty(routerKind, a.Kind))
	}
	minTTL := idleColdCacheMinTTLForKind(kind)
	if declaredTTL > 0 {
		minTTL = clampShortIdleTTL(declaredTTL)
	}
	if idleDur < minTTL || (!launched.IsZero() && now.Sub(launched) < minTTL) {
		return false
	}

	win := sp.resolveRouterWindow(ctx, a, now)
	u, sess, trPath := sp.routerContextUsageWithPathSpec(a, win)
	var claudeCfg claudeSettings
	if declaredTTL <= 0 && kind == "claude" && u.CacheTTL <= 0 && sp.s != nil {
		claudeCfg = sp.s.readClaudeSettings()
	}
	endedSess := sess != "" && sp.isEndedRouterSession(kind, sess)
	policy := idleColdCachePolicyForSession(kind, u, claudeCfg, declaredTTL)
	sp.mu.Lock()
	sp.observeRouterBaselineLocked(sess, a.Pane, u.Used, endedSess)
	baseline := sp.routerBaselineTokens
	effectiveMin := effectiveIdleColdCacheMinTokens(policy.minTokens, baseline)
	sp.routerUsage = u
	if (!launched.IsZero() && now.Sub(launched) < policy.ttl) ||
		!shouldRotateIdleColdCacheWithBaseline(kind, u, at, idleDur, claudeCfg, declaredTTL, baseline) ||
		sp.hasRecentHumanInteractionLocked(now, routerIdleActiveHumanProtectWindow) ||
		sp.hasUnresolvedPendingApprovalLocked(now) ||
		sp.st.Settings.Paused || sp.isHubUpdatingLocked() || sp.handover != nil || sp.dream != nil || sp.routerLaunching {
		sp.mu.Unlock()
		return false
	}
	sp.mu.Unlock()

	sp.writeMessages()
	sp.refreshTasksIndex()
	ref := ""
	if sess != "" && sp.s != nil {
		e := &Ended{
			Kind:      kind,
			Cwd:       sp.routerDir(),
			Name:      routerName,
			Session:   sess,
			Reason:    "idle_cold_cache",
			Unflushed: true,
			Ended:     now,
			Title:     "Collie · 缓存过期轻量轮换（" + now.Format("01-02 15:04") + "）",
		}
		sp.s.remember(e)
		ref = "h:" + e.ID
	}
	prevPtr := &routerUnflushedPrev{
		Kind:       kind,
		Session:    sess,
		HistoryRef: ref,
		Transcript: trPath,
	}
	sp.mu.Lock()
	sp.routerPrevUnflushed = prevPtr
	sp.mu.Unlock()
	if err := sp.restartRouter(ctx, true); err != nil {
		if prevPtr != nil {
			sp.mu.Lock()
			if sp.routerPrevUnflushed == prevPtr {
				sp.routerPrevUnflushed = nil
			}
			sp.mu.Unlock()
		}
		log.Printf("idle cache rotate restart: %v", err)
		return false
	}
	sp.mu.Lock()
	sp.routerUsage = ctxUsage{}
	sp.routerIdleSince = time.Time{}
	sp.changedLocked()
	sp.mu.Unlock()
	log.Printf("router idle cold-cache rotate: kind=%s idle=%s ttl=%s declared=%s cache_ttl=%s used=%d baseline=%d floor=%d min=%d (%d%%) session=%s ref=%s", kind, idleDur.Round(time.Second), policy.ttl, declaredTTL, u.CacheTTL, u.Used, baseline, policy.minTokens, effectiveMin, u.Pct(), sess, ref)
	return true
}

// routerContextUsage reads the router transcript usage and backfills the
// session id for kinds whose live agent does not report one.
func (sp *Super) routerContextUsage(a liveAgent, window int) (u ctxUsage, sess string) {
	u, sess, _ = sp.routerContextUsageWithPathSpec(a, contextWindowSpec{ContextWindow: window})
	return u, sess
}

func (sp *Super) routerContextUsageWithSpec(a liveAgent, win contextWindowSpec) (u ctxUsage, sess string) {
	u, sess, _ = sp.routerContextUsageWithPathSpec(a, win)
	return u, sess
}

// routerContextUsageWithPath reads the router transcript usage, backfills the
// session id when omitted, and returns the resolved transcript file path.
func (sp *Super) routerContextUsageWithPath(a liveAgent, window int) (u ctxUsage, sess, trPath string) {
	return sp.routerContextUsageWithPathSpec(a, contextWindowSpec{ContextWindow: window})
}

func (sp *Super) routerContextUsageWithPathSpec(a liveAgent, win contextWindowSpec) (u ctxUsage, sess, trPath string) {
	kind := normalizeRouterLiveKind(a.Kind)
	sess = a.Session
	bridgeOrACP := isACPBridgeRouterKind(sp.s, kind)
	if sess != "" || kind == "agy" || kind == "codex" || bridgeOrACP {
		if path, format := sp.s.findTranscript(kind, "id", sess, a.Pane, sp.routerDir()); path != "" {
			trPath = path
			u = contextUsage(path, format, win.effectiveWindow())
			if ac := win.effectiveAutoCompact(); ac > 0 && (u.Window <= 0 || ac < u.Window) {
				u.AutoCompactWindow = ac
			}
			if sess == "" {
				switch kind {
				case "codex":
					sess = codexSessionID(path)
				case "agy":
					sess = filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
				default:
					if bridgeOrACP || isACPUsageFormat(format) {
						sess = strings.TrimSuffix(filepath.Base(path), ".jsonl")
					}
				}
			}
		}
	}
	return u, sess, trPath
}

// handoverPrompt is the memory-flush instruction delivered to the router.
func (sp *Super) handoverPrompt(u ctxUsage) string {
	sizeDesc := fmt.Sprintf("%d%% full", u.Pct())
	if u.Used >= routerRotateMaxTokens || (u.AutoCompactWindow > 0 && u.Used >= u.AutoCompactWindow) {
		sizeDesc = fmt.Sprintf("%d%% full (about %dK tokens)", u.Pct(), (u.Used+500)/1000)
	}
	memRef := "memory/"
	if mdir := sp.resolvedMemDir(); mdir != "" {
		memRef = filepath.ToSlash(mdir) + "/"
	}
	return fmt.Sprintf(`[collie] Handover. Your context window is %s, so Collie will restart you in a fresh session as soon as you finish this. Nothing from this conversation carries over except %s (layout in ROUTER.md), so bring it up to date now:
- instructions.md: every standing instruction or preference the human gave; merge duplicates.
- tasks/: skip one-off single-worker jobs (%s list is the live source of truth); keep only ≤1 KB pointer files (goal, worker/timer pointers, next step) for multi-step work or items waiting on the human, external replies, or a timer. Put umbrella plans/queues in notes/<topic>.md or okr.md. Move a task to tasks/done/ ONLY with clear closure evidence — NEVER archive tasks whose worker is running or recently hibernated awaiting human decision, still in read-only triage/diagnosis/proposal phase, holding an unresolved pending decision card, or tied to an enabled timer (when in doubt, keep open; the hub maintains tasks/index.md automatically).
- notes/: what you learned that will matter later; keep notes/index.md in step.
Keep the up-front files (instructions.md, notes/index.md, tasks/index.md) under ~%d KB together, and keep open tasks ≤1.5 KB and main notes ≤10 KB.%s
This turn is for the files alone: edit them, then stop. Your next session handles the human and the workers.`, sizeDesc, memRef, sp.cliBin(), upFrontBudget/1024, func() string {
		if sp.legacyMemory() {
			return "\n" + migrateNote
		}
		return ""
	}())
}

// isRouterDeadStatus reports whether a live agent status already indicates a
// dead/errored process that cannot process a memory-flush handover prompt.
func isRouterDeadStatus(status string) bool {
	switch status {
	case "gone", "stopped", "error", "failed":
		return true
	default:
		return false
	}
}

// RequestHandover starts a memory handover at the human's explicit request,
// bypassing the automatic rotate threshold and the launch/queue timing guards.
// The router must be alive and idle/done; no handover, dream or hub update
// may already be in flight. It returns the measured context percentage.
func (sp *Super) RequestHandover(ctx context.Context) (int, error) {
	live, _ := sp.liveAgents(ctx)
	a, alive := live[routerName]
	sp.mu.Lock()
	switch {
	case sp.handover != nil:
		sp.mu.Unlock()
		return 0, ErrHandoverInProgress
	case sp.dream != nil:
		sp.mu.Unlock()
		return 0, ErrHandoverInProgress
	case sp.isHubUpdatingLocked():
		sp.mu.Unlock()
		return 0, ErrHandoverHubUpdating
	}
	sp.mu.Unlock()
	if !alive || isRouterDeadStatus(a.Status) {
		return 0, ErrHandoverRouterDown
	}
	if a.Status != "idle" && a.Status != "done" {
		return 0, ErrHandoverRouterBusy
	}
	win := sp.resolveRouterWindow(ctx, a, sp.now())
	u, sess := sp.routerContextUsageWithSpec(a, win)
	kind := normalizeRouterLiveKind(a.Kind)
	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router files: %v", err)
	}
	if err := sp.s.herdr.Prompt(ctx, routerName, sp.handoverPrompt(u)); err != nil {
		log.Printf("manual handover prompt: %v", err)
		return 0, fmt.Errorf("deliver handover prompt: %w", err)
	}
	hNew := &handover{at: time.Now(), kind: kind, session: sess, pane: a.Pane, pct: u.Pct()}
	sp.mu.Lock()
	sp.handover = hNew
	// The old router was verified idle/done and has accepted handover: mark its
	// already-delivered turn triggers handled and clear active turn state so
	// finishHandover -> RestartRouter never re-queues or re-delivers them.
	if len(sp.routerTurnTriggers) > 0 {
		sp.markRouterTriggersHandledLocked(sp.routerTurnTriggers, sp.now())
	}
	sp.routerAskedAt = time.Time{}
	sp.routerAskedChat = false
	sp.routerTurnTriggers = nil
	sp.routerTurnDeliverAfter = nil
	sp.routerTurnPane = ""
	sp.routerTurnSession = ""
	sp.routerTurnPreUserCnt = 0
	sp.routerPendingAck = nil
	sp.clearActiveTurnCheckpointLocked()
	sp.addSilentEntryLocked("event", mainThread, fmt.Sprintf("Collie 的上下文用了 %d%%，正在把要记住的事写进记忆，马上换一个新会话", u.Pct()), "", "info")
	sp.mu.Unlock()
	sp.setActiveHandover(hNew)
	return u.Pct(), nil
}

// retireSupersededHandover archives an obsolete handover marker when a newer
// canonical router is already running (e.g. after a hub restart mid-handover),
// closes only the old handover pane if it still lingers, and leaves the newer
// canonical router untouched.
func (sp *Super) retireSupersededHandover(ctx context.Context, h *handover, canonical liveAgent, now time.Time) {
	if sp == nil || h == nil {
		return
	}
	if h.session != "" && sp.s != nil && !sp.isEndedRouterSession(h.kind, h.session) {
		endedAt := now
		if endedAt.IsZero() {
			endedAt = time.Now()
		}
		hAt := h.at
		if hAt.IsZero() {
			hAt = endedAt
		}
		sp.s.remember(&Ended{
			Kind:    h.kind,
			Cwd:     sp.routerDir(),
			Name:    routerName,
			Session: h.session,
			Ended:   endedAt,
			Title:   "Collie · 交接前的会话（" + hAt.Format("01-02 15:04") + "）",
		})
	}
	if h.pane != "" && h.pane != canonical.Pane {
		sp.closeRouterPaneOnly(ctx, h.pane, canonical.Pane)
	}
	if canonical.Pane != "" && sp.s != nil && sp.s.herdr != nil {
		sp.s.herdr.Remember(canonical.Pane, routerName)
	}
	sp.mu.Lock()
	if sp.handover == h || (sp.handover != nil && sp.handover.matchesPaneOrSession(h.pane, h.kind, h.session)) {
		sp.handover = nil
	}
	sp.routerUsage = ctxUsage{}
	sp.routerPrevUnflushed = nil
	sp.resetRouterBaselineLocked(false)
	if canonical.Pane != "" {
		sp.observeCanonicalRouterLocked(canonical, now)
	}
	sp.mu.Unlock()
	sp.clearActiveHandover()
	sp.notifyPendingUpdateWake()
	log.Printf("handover: retired superseded handover pane=%s session=%s in favor of canonical pane=%s session=%s", h.pane, h.session, canonical.Pane, canonical.Session)
}

func (sp *Super) finishHandover(ctx context.Context, h *handover) {
	sp.refreshTasksIndex()
	audit := sp.auditMemoryBudget()
	log.Printf("handover memory audit: %s", audit.dreamStatsLine())

	var histRef string
	if h != nil && h.session != "" && sp.s != nil {
		e := &Ended{
			Kind: h.kind, Cwd: sp.routerDir(), Name: routerName, Session: h.session, Ended: time.Now(),
			Title: "Collie · 交接前的会话（" + h.at.Format("01-02 15:04") + "）",
		}
		sp.s.remember(e)
		if e.ID != "" {
			histRef = "h:" + e.ID
		}
	}
	if h != nil && h.pane != "" {
		sp.closeRouterPaneOnly(ctx, h.pane, "")
	}
	if err := sp.RestartRouter(ctx); err != nil {
		log.Printf("handover restart: %v", err)
	}
	msg := "Collie 换了一个新会话，记忆已交接，点此翻看之前的对话"
	if audit.HasViolations() {
		if warn := audit.handoverWarningZH(); warn != "" {
			msg += "（" + warn + "）"
		}
	}
	sp.mu.Lock()
	sp.handover = nil
	sp.routerUsage = ctxUsage{}
	sp.routerPrevUnflushed = nil
	sp.resetRouterBaselineLocked(true)
	sp.addSilentEntryLocked("event", mainThread, msg, histRef, "info")
	sp.mu.Unlock()
	sp.clearActiveHandover()
	sp.notifyPendingUpdateWake()
}
