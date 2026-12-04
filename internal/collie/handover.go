package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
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

// What a session reads up front from memory/. upFrontBudget covers the files
// Collie writes (instructions.md, notes/index.md, open tasks) and is the number
// every prompt and the memory page judge against (10 KB fits ~3K tokens of
// 3-byte UTF-8 Chinese); messages.md is written by the hub and shown separately.
const upFrontBudget = 10 << 10

const (
	// routerRotateMaxTokens caps automatic handover regardless of model window
	// size (e.g. 512K/1M models) so rotation triggers at min(RotatePct%, 150K).
	routerRotateMaxTokens = 150000

	// Default / short-TTL prompt-cache profile for engines whose prompt cache
	// expires within minutes (such as 5-minute Anthropic API/Bedrock/Vertex
	// caches, OpenAI Codex default 5–10m caches, or unrecognized engines
	// without verified long-cache retention).
	routerIdleDefaultCacheTTL          = 5 * time.Minute
	routerIdleDefaultCacheRotateTokens = 48000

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

// idleColdCachePolicyForSession resolves the idle cold-cache rotation policy
// for a router session.
//   - antigravity (agy): always uses the 60m / 100K long-cache profile.
//   - claude: checks observed transcript cache TTL first (subscription Claude
//     Code logs ephemeral_1h_input_tokens), then explicit settings/env, falling
//     back to the 5m / 48K default (API key / Bedrock / Vertex).
//   - codex and all other engines: use the conservative 5m / 48K default.
func idleColdCachePolicyForSession(kind string, u ctxUsage, claudeCfg claudeSettings) idleColdCachePolicy {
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
		return defaultIdleColdCachePolicy
	default:
		return defaultIdleColdCachePolicy
	}
}

// shouldRotateForSize reports whether a router context usage warrants automatic
// handover under min(rotatePct%, routerRotateMaxTokens). rotatePct <= 0
// disables automatic rotation completely.
func shouldRotateForSize(u ctxUsage, rotatePct int) (bool, string) {
	if rotatePct <= 0 || u.Used <= 0 {
		return false, ""
	}
	if u.Pct() >= rotatePct {
		return true, "pct"
	}
	if u.Used >= routerRotateMaxTokens {
		return true, "tokens"
	}
	return false, ""
}

// shouldRotateIdleColdCache reports whether an idle router session has crossed
// its engine-specific prompt-cache TTL while holding a heavy context, so a
// lightweight pre-wake rotation avoids paying full cold-cache recomputation.
func shouldRotateIdleColdCache(kind string, u ctxUsage, rotatePct int, idleDur time.Duration, claudeCfg claudeSettings) bool {
	if rotatePct <= 0 {
		return false
	}
	p := idleColdCachePolicyForSession(kind, u, claudeCfg)
	return idleDur >= p.ttl && u.Used >= p.minTokens
}

type handover struct {
	at      time.Time
	kind    string
	session string
	pct     int
	worked  bool // the router picked up the flush prompt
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

// claudeWindow is the context window Claude Code compacts against. Its logs
// don't record it: a setup can say so (CLAUDE_CODE_AUTO_COMPACT_WINDOW, or
// CLAUDE_CODE_MAX_CONTEXT_TOKENS, in settings.json's env); otherwise 1M for a
// "[1m]" model, 200k for the rest.
func (s *Server) claudeWindow(args []string) int {
	cfg := s.readClaudeSettings()
	for _, k := range []string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW", "CLAUDE_CODE_MAX_CONTEXT_TOKENS"} {
		if n, err := strconv.Atoi(strings.TrimSpace(cfg.env(k))); err == nil && n >= 8000 {
			return n
		}
	}
	model := cfg.Model
	for i, a := range args {
		if a == "--model" && i+1 < len(args) {
			model = args[i+1]
		} else if strings.HasPrefix(a, "--model=") {
			model = strings.TrimPrefix(a, "--model=")
		}
	}
	if model == "" {
		model = os.Getenv("ANTHROPIC_MODEL")
	}
	if strings.Contains(strings.ToLower(model), "[1m]") {
		return 1000000
	}
	return 200000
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
// router when its transcript omits an explicit window size. Claude consults
// ~/.claude/settings.json; Cursor and ACP bridge routers derive 1M vs 200k
// solely from their own model selection so Claude settings never bleed across.
func (sp *Super) routerWindowLocked() int {
	eff := sp.effectiveRouterSettingsLocked()
	kind := normalizeRouterLiveKind(eff.RouterKind)
	args := sp.routerArgsLocked()
	if kind == "" || kind == "claude" {
		return sp.s.claudeWindow(args)
	}
	model := strings.TrimSpace(eff.RouterModel)
	for i, a := range args {
		if a == "--model" && i+1 < len(args) {
			model = args[i+1]
		} else if strings.HasPrefix(a, "--model=") {
			model = strings.TrimPrefix(a, "--model=")
		}
	}
	low := strings.ToLower(model)
	if strings.Contains(low, "[1m]") || strings.Contains(low, "context=1m") {
		return 1000000
	}
	return 200000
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
	window := sp.routerWindowLocked()
	at := sp.rotateAtLocked()
	paused := sp.st.Settings.Paused
	hubUpdating := sp.hubUpdating
	launched, asked := sp.routerLaunchAt, sp.routerAskedAt
	sp.mu.Unlock()

	kind := normalizeRouterLiveKind(a.Kind)
	u, sess := sp.routerContextUsage(a, window)
	sp.mu.Lock()
	sp.routerUsage = u
	sp.mu.Unlock()

	idle := a.Status == "idle" || a.Status == "done"
	if h != nil {
		sp.mu.Lock()
		if a.Status == "working" {
			h.worked = true
		}
		worked := h.worked
		sp.mu.Unlock()
		wait := now.Sub(h.at)
		if (worked && idle && wait > 5*time.Second) || (!worked && idle && wait > 90*time.Second) || wait > 5*time.Minute {
			sp.finishHandover(ctx, h)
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
	sp.mu.Lock()
	sp.handover = &handover{at: now, kind: kind, session: sess, pct: u.Pct()}
	sp.routerIdleSince = time.Time{}
	notice := fmt.Sprintf("Collie 的上下文用了 %d%%，正在把要记住的事写进记忆，马上换一个新会话", u.Pct())
	if reason == "tokens" && u.Pct() < at {
		notice = fmt.Sprintf("Collie 的上下文已达 %dK tokens（%d%%），正在把要记住的事写进记忆，马上换一个新会话", (u.Used+500)/1000, u.Pct())
	}
	sp.addEntryLocked("event", mainThread, notice, "", "info")
	sp.mu.Unlock()
}

// maybeRotateIdleColdRouter checks whether an idle router about to be woken
// has exceeded its engine-specific prompt-cache TTL and context-size threshold
// (see idleColdCachePolicyForSession). When true, it performs a lightweight
// session rotation (refreshing memory/messages.md, archiving the previous
// session as unflushed, recording a one-shot startup pointer to that session's
// transcript, and restarting fresh without sending an expensive cold-cache
// flush prompt to the old session) and returns true so queued triggers wait
// for the fresh router session.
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
	minTTL := idleColdCacheMinTTLForKind(kind)
	sp.mu.Lock()
	at := sp.rotateAtLocked()
	if at <= 0 || sp.st.Settings.Paused || sp.hubUpdating || sp.handover != nil || sp.dream != nil ||
		sp.routerLaunching || sp.routerRetrying || !sp.routerAskedAt.IsZero() || len(sp.routerPendingAck) > 0 {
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
	if idleDur < minTTL || (!launched.IsZero() && now.Sub(launched) < minTTL) {
		sp.mu.Unlock()
		return false
	}
	window := sp.routerWindowLocked()
	sp.mu.Unlock()

	u, sess, trPath := sp.routerContextUsageWithPath(a, window)
	var claudeCfg claudeSettings
	if kind == "claude" && u.CacheTTL <= 0 && sp.s != nil {
		claudeCfg = sp.s.readClaudeSettings()
	}
	policy := idleColdCachePolicyForSession(kind, u, claudeCfg)
	sp.mu.Lock()
	sp.routerUsage = u
	if (!launched.IsZero() && now.Sub(launched) < policy.ttl) ||
		!shouldRotateIdleColdCache(kind, u, at, idleDur, claudeCfg) ||
		sp.st.Settings.Paused || sp.hubUpdating || sp.handover != nil || sp.dream != nil || sp.routerLaunching {
		sp.mu.Unlock()
		return false
	}
	sp.mu.Unlock()

	sp.writeMessages()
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
	var prevPtr *routerUnflushedPrev
	if trPath != "" || sess != "" || ref != "" {
		prevPtr = &routerUnflushedPrev{
			Kind:       kind,
			Session:    sess,
			HistoryRef: ref,
			Transcript: trPath,
		}
		sp.mu.Lock()
		sp.routerPrevUnflushed = prevPtr
		sp.mu.Unlock()
	}
	if err := sp.RestartRouter(ctx); err != nil {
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
	tokK := (u.Used + 500) / 1000
	msg := fmt.Sprintf("Collie 空闲超过 %d 分钟且上下文较重（约 %dK tokens），已轻量切换新会话以避免缓存失效重算", int(idleDur.Minutes()), tokK)
	if ref != "" {
		msg += "，点此翻看之前的对话"
	}
	sp.addEntryLocked("event", mainThread, msg, ref, "info")
	sp.mu.Unlock()
	log.Printf("router idle cold-cache rotate: kind=%s idle=%s ttl=%s cache_ttl=%s used=%d min=%d (%d%%) session=%s", kind, idleDur.Round(time.Second), policy.ttl, u.CacheTTL, u.Used, policy.minTokens, u.Pct(), sess)
	return true
}

// routerContextUsage reads the router transcript usage and backfills the
// session id for kinds whose live agent does not report one.
func (sp *Super) routerContextUsage(a liveAgent, window int) (u ctxUsage, sess string) {
	u, sess, _ = sp.routerContextUsageWithPath(a, window)
	return u, sess
}

// routerContextUsageWithPath reads the router transcript usage, backfills the
// session id when omitted, and returns the resolved transcript file path.
func (sp *Super) routerContextUsageWithPath(a liveAgent, window int) (u ctxUsage, sess, trPath string) {
	kind := normalizeRouterLiveKind(a.Kind)
	sess = a.Session
	bridgeOrACP := isACPBridgeRouterKind(sp.s, kind)
	if sess != "" || kind == "agy" || kind == "codex" || bridgeOrACP {
		if path, format := sp.s.findTranscript(kind, "id", sess, a.Pane, sp.routerDir()); path != "" {
			trPath = path
			u = contextUsage(path, format, window)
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
	if u.Used >= routerRotateMaxTokens {
		sizeDesc = fmt.Sprintf("%d%% full (about %dK tokens)", u.Pct(), (u.Used+500)/1000)
	}
	return fmt.Sprintf(`[collie] Handover. Your context window is %s, so Collie will restart you in a fresh session as soon as you finish this. Nothing from this conversation carries over except memory/ (layout in ROUTER.md), so bring it up to date now:
- instructions.md: every standing instruction or preference the human gave; merge duplicates.
- tasks/: one file per piece of open work, saying where it stands and the next step. Move finished ones to tasks/done/.
- notes/: what you learned that will matter later; keep notes/index.md in step.
Keep the up-front files (instructions, notes/index.md, open tasks) under ~%d KB together.%s
This turn is for the files alone: edit them, then stop. Your next session handles the human and the workers.`, sizeDesc, upFrontBudget/1024, func() string {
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
	case sp.hubUpdating:
		sp.mu.Unlock()
		return 0, ErrHandoverHubUpdating
	}
	window := sp.routerWindowLocked()
	sp.mu.Unlock()
	if !alive || isRouterDeadStatus(a.Status) {
		return 0, ErrHandoverRouterDown
	}
	if a.Status != "idle" && a.Status != "done" {
		return 0, ErrHandoverRouterBusy
	}
	u, sess := sp.routerContextUsage(a, window)
	kind := normalizeRouterLiveKind(a.Kind)
	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router files: %v", err)
	}
	if err := sp.s.herdr.Prompt(ctx, routerName, sp.handoverPrompt(u)); err != nil {
		log.Printf("manual handover prompt: %v", err)
		return 0, fmt.Errorf("deliver handover prompt: %w", err)
	}
	sp.mu.Lock()
	sp.handover = &handover{at: time.Now(), kind: kind, session: sess, pct: u.Pct()}
	sp.addEntryLocked("event", mainThread, fmt.Sprintf("Collie 的上下文用了 %d%%，正在把要记住的事写进记忆，马上换一个新会话", u.Pct()), "", "info")
	sp.mu.Unlock()
	return u.Pct(), nil
}

func (sp *Super) finishHandover(ctx context.Context, h *handover) {
	e := &Ended{
		Kind: h.kind, Cwd: sp.routerDir(), Name: routerName, Session: h.session, Ended: time.Now(),
		Title: "Collie · 交接前的会话（" + h.at.Format("01-02 15:04") + "）",
	}
	sp.s.remember(e)
	if err := sp.RestartRouter(ctx); err != nil {
		log.Printf("handover restart: %v", err)
	}
	sp.mu.Lock()
	sp.handover = nil
	sp.routerUsage = ctxUsage{}
	sp.routerPrevUnflushed = nil
	sp.addEntryLocked("event", mainThread, "Collie 换了一个新会话，记忆已交接，点此翻看之前的对话", "h:"+e.ID, "info")
	sp.mu.Unlock()
}
