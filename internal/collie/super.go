package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// Super is Collie's super-agent: one resident Router session (the herdr agent
// named "collie") that talks to the human and dispatches work, plus isolated
// Worker sessions (other herdr agents) that do it. Everything that reaches the
// system is a Trigger in a durable inbox; Collie filters, routes, batches and
// delivers triggers whenever the target session is free.
//
// Runtime state is organized into five embedded subdomains by lifecycle and
// lock responsibility:
//   - routerRuntime: resident router lifecycle, turns, retries, context window, and bypass self-heal
//   - workerRuntime: worker liveness, turn/ack/blocked tracking, retry backoff, transcripts, and GC
//   - dreamHandover: handover, nightly/manual dream, routines, and hub self-update restart gates
//   - deliveryQueue: router delivery/debounce/ack queue, say-dedup, approval tokens, outbox, and presence
//   - searchSync:    memory I/O locks, metadata cache, FTS5 search backfill/sync, and WAL checkpointing
type Super struct {
	s   *Server
	db  *sql.DB
	bin string
	dir string // ~/.config/collie

	mu            sync.Mutex
	flushMu       sync.Mutex // serializes SQLite state flushes outside Super.mu
	st            *State
	saved         *flushCache
	topicsCache   superTopicsCache // cached superTopicsLocked snapshot; guarded by mu
	dirty         bool
	dirtyGen      uint64
	sseGen        atomic.Uint64
	deletedTimers []string
	subs          map[chan struct{}]bool
	nowFn         func() time.Time                                                                                  // optional deterministic test clock (defaults to time.Now)
	flushSaveFn   func(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) // optional test hook; defaults to saveStateCachedWithSearchDelta
	herdrWasDown  bool                                                                                              // local herdr was unreachable on a prior tick

	routerRuntime
	workerRuntime
	dreamHandover
	deliveryQueue
	searchSync
	memGuard memGuardState

	secrets       *SecretStore
	integrations  *IntegrationManager
	feishu        *FeishuAdapter
	feishuOnboard *feishuOnboarder
	peers         *PeerManager
	plugins       *LocalPluginManager
	autoApprove   *unattendedApprovalAllowlist
}

// routerRuntime holds the resident router's in-memory session lifecycle,
// turn/retry state, stale-working & idle/cache-TTL tracking, context-window
// probes, quota fallback, and bypass self-heal flags. Guarded by Super.mu.
type routerRuntime struct {
	routerLaunching        bool
	rereadTrig             *Trigger // the pending "re-read ROUTER.md", if any
	routerLaunchAt         time.Time
	routerFresh            bool
	routerWasAlive         bool                        // router was observed alive; guides immediate recovery after herdr restart
	routerAskedAt          time.Time                   // last delivery to the router not yet followed by a reply or check
	routerAskedChat        bool                        // whether the active router turn includes a human chat trigger
	routerTurnTriggers     []string                    // trigger IDs delivered to the router in the active/latest turn
	routerTurnDeliverAfter map[string]int64            // trigger ID → max Entry idNum right before prompt delivery (immune to st.Entries head trimming)
	routerSilentAckSeq     uint64                      // monotonic counter for live silent-ack flashes
	routerSilentAck        *routerSilentAckState       // ephemeral silent-ack signal emitted when a human chat turn finishes cleanly without a reply
	routerMissed           map[string]missedHumanEntry // persisted unclosed human entries whose turn errored, crashed, or dropped on restart
	routerMissedLoaded     bool
	routerRestoredTurn     *routerActiveTurnCheckpoint // active human turn restored from SQLite across a Hub restart, awaiting first-tick reconciliation
	routerTurnPane         string                      // pane ID of the active router turn (for restart-drop detection)
	routerTurnSession      string                      // session ID of the active router turn (for restart-drop detection)
	routerTurnPreUserCnt   int                         // router transcript user message count before active turn delivery
	routerRetries          int                         // turns in a row that ended on a retryable error
	routerRetryGen         uint64                      // monotonic token guarding scheduled router retry timers
	routerRetryTimer       *time.Timer                 // pending automatic retry timer for the router
	routerRetrying         bool                        // true while waiting on a silent automatic router retry
	routerRetryWasChat     bool                        // whether the turn being retried was a human chat turn
	routerRetryNextAt      time.Time                   // scheduled fire time of the active router retry timer
	routerRetryWaits       []time.Duration             // optional test override for router server-backoff waits
	routerQuickRetryWaits  []time.Duration             // optional test override for router quick-retry waits
	routerRegionRetryWaits []time.Duration             // optional test override for router region-restricted retry waits
	routerLastPrompts      []string                    // recent prompts delivered to router (for auth-wall self-trigger exclusion)
	// routerErr is the classified last hard router failure (launch failure or
	// exhausted API-error retries), surfaced as router.error for the Style A
	// onboarding fail state. Cleared on successful launch, recovery, restart
	// and engine switch. Guarded by mu; the pointed-to view is immutable once
	// published (replace the pointer, never mutate).
	routerErr             *RouterErrorView
	routerFallback        *routerFallbackState
	routerFallbackLoaded  bool
	routerBlockedTriggers []string
	routerBlockedLoaded   bool
	routerHandledTriggers map[string]time.Time // trigger IDs already handled by a router session (prevents duplicate re-delivery on switch/handover)
	quotaModelProbe       func(ctx context.Context, canonKind string) *ModelInfo
	routerNudged          bool // the watchdog interrupted this turn once already
	routerUsage           ctxUsage
	// The model and effort the running router was launched with (unknown after a hub restart).
	routerRun                 *[2]string
	routerLaunch              *routerLaunchConfig
	routerCanonical           *routerCanonicalState
	routerCanonicalLoaded     bool
	routerWindowProbe         *routerWindowProbeCache
	routerWorkingSince        time.Time            // when router was first seen continuously "working"
	routerWorkingPane         string               // pane id tied to routerWorkingSince
	routerIdleScreen          screenMark           // static idle-looking screen observed while router reports "working"
	routerIdleCheckedAt       time.Time            // throttle pane.read checks during stale-working detection
	routerStaleWorking        bool                 // router is verified idle despite herdr reporting "working"
	routerIdleSince           time.Time            // when alive router entered continuous idle/done state (long-absence idle rotation)
	routerBaselineTokens      int                  // first non-zero context usage observed in a freshly started router session (0 when adopted/unsampled)
	routerBaselineKey         string               // session or pane identity bound to routerBaselineTokens
	routerBaselineArmed       bool                 // true after Hub launches/rotates a fresh router session until its first non-zero usage is sampled
	routerPrevUnflushed       *routerUnflushedPrev // one-shot pointer to the session rotated lightly without a memory flush
	routerNeedsBypassRelaunch bool                 // router pane missing bypass/model flags; heal once idle
	routerBypassPane          string               // pane ID tied to routerNeedsBypassRelaunch
	routerBypassSession       string               // session ID tied to routerNeedsBypassRelaunch
	groundingScanFn           func(ctx context.Context, snap groundingTurnSnap) routerTurnScan
	groundingScanTimeout      time.Duration
	groundingBackfillDelay    time.Duration
	groundingBackfillHook     func(entryID string, g *EntryGrounding)
}

// workerRuntime holds per-worker and pane-level liveness, turn/prompt/ack
// watermarks, blocked-dialog & auth-wall guards, bypass self-heal tracking,
// retry backoff timers, transcript caches, and hibernation GC state.
// Guarded by Super.mu except transcripts (guarded by transcriptsMu).
type workerRuntime struct {
	lastTrust                  map[string]time.Time // pane → when its trust dialog was last answered
	lastAnswer                 map[string]time.Time // pane → when a dialog there was just answered
	bypassVerified             map[string]bool      // pane → live process argv verified to have bypass/model flags
	bypassRelaunchAt           map[string]time.Time // target (router or worker name) → last bypass self-heal relaunch
	bypassRelaunching          map[string]bool      // worker name → in-flight lossless bypass relaunch (shields missing-pane check)
	workerNeedsBypassRelaunch  map[string]bool      // worker name → pane missing bypass flags; heal once idle
	lastScreen                 map[string]screenMark
	workerWatchdog             map[string]workerWatchdogState // worker → exponential stall-reminder backoff per working turn
	transcriptsMu              sync.Mutex
	transcripts                map[string]*transcript
	noAgent                    map[string]time.Time              // worker → since when its pane has had no agent in it
	workerReadyAt              map[string]time.Time              // worker → when startAgent finished and left "starting"
	workerSeenLive             map[string]bool                   // worker → observed alive in at least one live snapshot
	workerMissed               map[string]int                    // worker → consecutive ticks absent from live snapshot
	workerRetryWaits           []time.Duration                   // optional test override for worker API error retry backoff
	workerRateLimitRetryWaits  []time.Duration                   // optional test override for worker 429/rate-limit retry backoff
	workerRegionRetryWaits     []time.Duration                   // optional test override for worker region-restricted 400 retry backoff
	workerFastSettleDelay      time.Duration                     // optional test override for fast-settle detection delay
	workerBgRecheckInterval    time.Duration                     // optional test override for waiting-worker background recheck interval
	workerAckDelay             time.Duration                     // optional test override for post-delivery consumption check delay
	workerAckEmptyGrace        time.Duration                     // optional test override for empty-composer grace before re-delivery (<0 disables)
	workerFlushGrace           time.Duration                     // optional test override for transcript flush grace re-check
	bypassBlockedGraceOverride time.Duration                     // optional test override for bypass-mode worker blocked silence window
	workerReportCloseGrace     time.Duration                     // optional test override for no-transcript post-report closing-reply grace
	authWallConfirmDelay       time.Duration                     // optional test override for double-tick auth-wall re-scan confirmation (default 2.5s; <0 disables)
	authWallPending            map[string]authWallPendingHit     // target ("collie" or worker name) → first-seen unconfirmed auth-wall candidate
	workerLastPrompts          map[string][]string               // worker name → recent prompts delivered (for auth-wall self-trigger exclusion)
	workerBlockedAt            map[string]time.Time              // worker → when current blocked dialog was first seen
	workerBlockedSurfaced      map[string]bool                   // worker → whether current blocked dialog has surfaced to the human
	workerBlockedActivity      map[string]workerBlockedActivity  // worker → screen/revision activity baseline while blocked
	workerRetryGen             map[string]uint64                 // worker → monotonic retry generation token
	workerRetryTimers          map[string]*time.Timer            // worker → active backoff retry timer
	workerRetryInFlight        map[string]bool                   // worker → retry prompt delivery in progress / just sent
	workerRetrySentAt          map[string]time.Time              // worker → when the latest retry prompt was delivered
	workerTurnAt               map[string]time.Time              // worker → when the current turn started
	workerPromptAt             map[string]time.Time              // worker → when a prompt was delivered, awaiting work/settle
	workerBgCheckAt            map[string]time.Time              // worker → when its background-task footer was last checked while waiting
	workerBaseline             map[string]workerTurnBaseline     // worker → watermark before current turn (blocks stale resume replay)
	workerPendingAck           map[string]pendingWorkerDelivery  // worker → post-delivery consumption verification state
	workerReportState          map[string]workerReportTrack      // worker → post-report activity tracker for automatic mid-turn vs closing detection
	workerStaleWorking         map[string]workerStaleWorkingMark // worker → stale herdr "working" status override after mid-response API error
	workerSpawnCancels         map[string]workerSpawnHandle      // worker → in-flight SpawnWithTopic cancellation handle
	workerStartupWarned        map[string]time.Time              // worker → when startup watchdog warning was emitted (dedup)
	workerStartupSoftTimeout   time.Duration                     // optional test override for startup watchdog soft threshold
	workerStartupHardTimeout   time.Duration                     // optional test override for startup watchdog hard threshold
	startingRecoveryPending    bool                              // DB-loaded starting workers waiting for herdr/node to answer
	gc                         workerGCState
}

type workerSpawnHandle struct {
	w      *Worker
	cancel context.CancelFunc
}

const (
	defaultWorkerStartupSoftTimeout = 75 * time.Second
	defaultWorkerStartupHardTimeout = 3 * time.Minute
)

func (sp *Super) startupSoftTimeout() time.Duration {
	if sp != nil && sp.workerStartupSoftTimeout > 0 {
		return sp.workerStartupSoftTimeout
	}
	return defaultWorkerStartupSoftTimeout
}

func (sp *Super) startupHardTimeout() time.Duration {
	if sp != nil && sp.workerStartupHardTimeout > 0 {
		return sp.workerStartupHardTimeout
	}
	return defaultWorkerStartupHardTimeout
}

func (sp *Super) registerWorkerSpawnLocked(w *Worker, cancel context.CancelFunc) {
	if sp == nil || w == nil || w.Name == "" || cancel == nil {
		return
	}
	if sp.workerSpawnCancels == nil {
		sp.workerSpawnCancels = map[string]workerSpawnHandle{}
	}
	sp.workerSpawnCancels[w.Name] = workerSpawnHandle{w: w, cancel: cancel}
}

func (sp *Super) clearWorkerSpawnLocked(w *Worker) {
	if sp == nil || w == nil || w.Name == "" {
		return
	}
	if cur, ok := sp.workerSpawnCancels[w.Name]; ok && cur.w == w {
		delete(sp.workerSpawnCancels, w.Name)
	}
}

func (sp *Super) cancelWorkerSpawnLocked(name string) {
	if sp == nil || name == "" {
		return
	}
	if cur, ok := sp.workerSpawnCancels[name]; ok {
		delete(sp.workerSpawnCancels, name)
		if cur.cancel != nil {
			cur.cancel()
		}
	}
}

func (sp *Super) isWorkerSpawningLocked(w *Worker) bool {
	if sp == nil || w == nil || w.Name == "" {
		return false
	}
	cur, ok := sp.workerSpawnCancels[w.Name]
	return ok && cur.w == w
}

// dreamHandover tracks memory handover, nightly/manual dream consolidation,
// scheduled routines, and hub self-update restart window gates. Guarded by Super.mu.
type dreamHandover struct {
	handover                  *handover                // set while the router writes its memory before a fresh session
	pendingHandoverRetryAfter time.Time                // backoff gate before retrying auto-handover for pending router config
	pendingEngineSwitch       *pendingEngineSwitch     // queued cross-engine switch waiting for active router turn to finish
	pendingEngineSwitchSeq    uint64                   // monotonic sequence for queued cross-engine switch instances
	dream                     *dreamRun                // set while Collie sleeps and a dream session tidies its memory
	activeDreamPending        bool                     // persisted active_dream marker waiting for restart cleanup
	dreamRetryAfter           time.Time                // backoff gate before retrying a deferred nightly dream
	dreamNightlyRetries       int                      // deferred nightly dream attempts used today
	dreamRetryDay             string                   // local YYYY-MM-DD for dreamNightlyRetries
	routineDates              map[string]string        // official routine kind → last evaluated local YYYY-MM-DD
	routineStates             map[string]*routineState // official routine kind → cached routineState (incl. recent runs)
	proactiveState            *routineState            // cached multi-run daytime state for proactive_checkin
	hubUpdating               bool                     // set while Hub self-update has reserved an idle restart window
	hubRestartWaiters         int                      // count of Hub self-update restart paths currently waiting for an active dream to finish
	pendingUpdate             *pendingUpdate           // active queued/pre-downloading/cutting-over Hub self-update
	pendingUpdateSeq          uint64                   // monotonic sequence for pendingUpdate instances
	pendingUpdWG              sync.WaitGroup           // tracks active pendingUpdate background goroutines (clean shutdown / tests)
	lastUpdateErr             *UpdateErrorView         // ephemeral manual queued-update failure surfaced to UI
	autoUpdTag                string                   // release tag tracked for auto-update failure backoff / explicit cancel skip
	autoUpdFailures           int                      // consecutive auto-update failure count for autoUpdTag
	autoUpdNextTryAt          time.Time                // earliest retry timestamp for autoUpdTag
	autoUpdWakeCh             chan struct{}            // non-blocking wake signal for auto-update evaluation in Run()
}

// deliveryQueue tracks router delivery in-flight/ack/debounce/wake state,
// /say deduplication, approval tokens, entry cache, away notification outbox,
// and browser presence. Guarded by Super.mu.
type deliveryQueue struct {
	routerDelivering             map[string]bool         // trigger IDs currently mid-flight in deliverWithLive for router
	routerPendingAck             []pendingRouterDelivery // post-delivery consumption verification queue for the router
	routerAckSeq                 uint64                  // monotonic id generator for pendingRouterDelivery entries
	routerAckDelay               time.Duration           // optional test override for router post-delivery ack delay
	routerDebounceDisabled       bool                    // optional test override to bypass router delivery debounce
	deliveryBaselineTimeout      time.Duration           // optional test override for pre-delivery baseline read timeout
	deliveryPromptTimeout        time.Duration           // optional test override for herdr.Prompt guaranteed timeout budget
	deliveryBaselineWarnInterval time.Duration           // optional test override for rate-limited baseline timeout warning interval
	baselineMu                   sync.Mutex              // guards baselineInFlight and baselineWarnAt outside Super.mu
	baselineInFlight             map[string]bool         // key → whether a pre-delivery baseline read is currently executing
	baselineWarnAt               map[string]time.Time    // key → last time a baseline timeout warning was emitted
	webTypingUntil               time.Time               // deadline until which Web UI reports active typing/upload
	routerWakeCh                 chan struct{}           // non-blocking wake signal for Run() on immediate/debounce-due delivery
	routerDebounceTimer          *time.Timer             // one-shot wake timer aligned to the next router debounce deadline
	routerDebounceDueAt          time.Time               // scheduled fire time of routerDebounceTimer
	lastChatDelete               []string
	lastChatDeleteUntil          time.Time
	chatDeleteHold               map[string]time.Time  // entry ID → hold deadline during client 5s undo window
	chatDeleteHoldTimer          *time.Timer           // wakes router loop when earliest delete hold expires
	entryCache                   map[string]*Entry     // older later/pending entries resolved from SQLite
	sayDedup                     map[string]sayReceipt // client_msg_id → recent /api/super/say receipt
	approvalTokens               map[string]*approvalToken
	approvalLoaded               bool
	notifyBuf                    []notice
	notifyAt                     time.Time
	seenAt                       time.Time // when a page of Collie was last open in front of you
	seenURL                      string    // where that page was, for the link in a notification
}

// searchSync isolates memory file I/O locks, memory metadata caching, FTS5
// search backfill/synchronization, and SQLite WAL checkpoint scheduling so
// heavy I/O never contends with Super.mu.
type searchSync struct {
	memIOMu            sync.Mutex
	memMetaMu          sync.Mutex
	memMeta            map[string]memMetaEntry
	memGen             atomic.Uint64
	msgWriteMu         sync.Mutex
	taskIndexWriteMu   sync.Mutex
	memTaskMoveMu      sync.Mutex
	searchSyncMu       sync.Mutex
	walCheckpointMu    sync.Mutex
	lastWALPassive     time.Time
	lastWALTruncate    time.Time
	dbMaintMu          sync.Mutex
	dbMaintRunning     atomic.Bool
	dbMaintWG          sync.WaitGroup
	lastDBMaint        time.Time
	lastDBMaintLoaded  bool
	searchBackfillOnce sync.Once
	searchBackfillDone chan struct{}
	searchStop         chan struct{} // closed on shutdown to abort a running backfill
	searchStopOnce     sync.Once
	searchHashesInit   bool
}

type sayReceipt struct {
	entry   string
	trigger string
	picked  bool
	inPlace bool
	at      time.Time
}

type screenMark struct {
	hash  string
	since time.Time
	flag  bool
}

type workerWatchdogState struct {
	turnAt      time.Time
	alerts      int
	lastAlertAt time.Time
}

type workerBlockedActivity struct {
	paneID       string
	revision     uint64
	hash         string
	lastActiveAt time.Time
}

// workerReportTrack records a worker's latest `collie report` within its active
// turn so Hub can automatically tell whether the report closed the turn (suppress
// duplicate "finished a turn") or was merely a mid-turn progress update followed
// by further work (clear suppression so settlement notifies normally).
type workerReportTrack struct {
	reportAt          time.Time // when Report() was invoked
	turnAt            time.Time // sp.workerTurnAt[name] at the time of Report()
	paneID            string    // worker's pane ID when tracked
	lifecycleWorked   bool      // authoritative post-report lifecycle activity (blocked dialog, waiting bg work)
	screenWorked      bool      // screen-level post-report work observed while no local transcript is available
	screenInitialized bool      // true once first post-report working screen was sampled
	sawReportOnScreen bool      // true if a `collie report` command line was observed on screen
	lastHash          string    // latest observed progressHash while working after Report()
	lastRev           uint64    // latest observed pane revision while working after Report()
	lastTool          string    // bottom-most non-report tool header observed on screen
	screenChanges     int       // distinct progressHash updates after the initial post-report working sample
}

const (
	defaultAuthWallConfirmDelay   = 2500 * time.Millisecond
	coldStartAuthWallConfirmDelay = 6 * time.Second
	coldStartAuthWallGraceWindow  = 15 * time.Second
	authWallPendingStaleWindow    = 15 * time.Second
	maxTrackedPromptsPerTarget    = 4
)

type authWallPendingHit struct {
	paneID       string
	rule         string
	firstAt      time.Time
	lastAt       time.Time
	confirmDelay time.Duration
}

func (sp *Super) recordRouterPromptLocked(prompt string) {
	if sp == nil || strings.TrimSpace(prompt) == "" {
		return
	}
	sp.routerLastPrompts = append(sp.routerLastPrompts, prompt)
	if len(sp.routerLastPrompts) > maxTrackedPromptsPerTarget {
		sp.routerLastPrompts = append([]string(nil), sp.routerLastPrompts[len(sp.routerLastPrompts)-maxTrackedPromptsPerTarget:]...)
	}
}

func (sp *Super) recordWorkerPromptLocked(name, prompt string) {
	if sp == nil || name == "" || strings.TrimSpace(prompt) == "" {
		return
	}
	if sp.workerLastPrompts == nil {
		sp.workerLastPrompts = map[string][]string{}
	}
	ps := append(sp.workerLastPrompts[name], prompt)
	if len(ps) > maxTrackedPromptsPerTarget {
		ps = append([]string(nil), ps[len(ps)-maxTrackedPromptsPerTarget:]...)
	}
	sp.workerLastPrompts[name] = ps
}

func (sp *Super) routerAuthDetectOptions(extraSpans ...string) cliAuthDetectOptions {
	if sp == nil {
		return cliAuthDetectOptions{
			IgnoreSpans:             extraSpans,
			AnchorAfterRouterPrompt: true,
		}
	}
	sp.mu.Lock()
	spans := make([]string, 0, len(sp.routerLastPrompts)+len(sp.routerPendingAck)+len(extraSpans))
	spans = append(spans, sp.routerLastPrompts...)
	for _, p := range sp.routerPendingAck {
		if strings.TrimSpace(p.prompt) != "" {
			spans = append(spans, p.prompt)
		}
	}
	sp.mu.Unlock()
	for _, s := range extraSpans {
		if strings.TrimSpace(s) != "" {
			spans = append(spans, s)
		}
	}
	return cliAuthDetectOptions{
		IgnoreSpans:             spans,
		AnchorAfterRouterPrompt: true,
	}
}

func (sp *Super) workerAuthDetectOptions(w *Worker, extraSpans ...string) cliAuthDetectOptions {
	if sp == nil || w == nil {
		return cliAuthDetectOptions{IgnoreSpans: extraSpans}
	}
	sp.mu.Lock()
	ps := sp.workerLastPrompts[w.Name]
	spans := make([]string, 0, len(ps)+len(extraSpans)+2)
	spans = append(spans, ps...)
	if ack, ok := sp.workerPendingAck[w.Name]; ok && strings.TrimSpace(ack.prompt) != "" {
		spans = append(spans, ack.prompt)
	}
	if strings.TrimSpace(w.Task) != "" {
		spans = append(spans, w.Task)
	}
	sp.mu.Unlock()
	for _, s := range extraSpans {
		if strings.TrimSpace(s) != "" {
			spans = append(spans, s)
		}
	}
	return cliAuthDetectOptions{
		IgnoreSpans: spans,
	}
}

// authWallConfirmDelayLocked resolves the required re-scan confirmation window
// for targetKey. Newly spawned workers (and freshly launched routers) within
// coldStartAuthWallGraceWindow receive a slightly longer confirmation window
// (6s) so transient credential-loading banners during cold start never false-kill
// while genuine unauthenticated sessions still fail promptly (~10s).
func (sp *Super) authWallConfirmDelayLocked(targetKey, rule string, now time.Time) time.Duration {
	if sp == nil {
		return 0
	}
	if sp.authWallConfirmDelay != 0 {
		return sp.authWallConfirmDelay
	}
	delay := defaultAuthWallConfirmDelay
	if rule == workerHardQuotaRule || rule == workerStaleAPIErrorRule {
		return delay
	}
	var startedAt time.Time
	if targetKey == routerName {
		startedAt = sp.routerLaunchAt
	} else if sp.st != nil {
		if w := sp.st.Workers[targetKey]; w != nil {
			startedAt = w.CreatedAt
		}
	}
	if !startedAt.IsZero() {
		age := now.Sub(startedAt)
		if age >= -time.Second && age < coldStartAuthWallGraceWindow {
			delay = coldStartAuthWallConfirmDelay
		}
	}
	return delay
}

// confirmAuthWall enforces a short re-scan confirmation window (default 2.5s,
// or 6s during a target's cold-start grace window) on live sessions before
// stopping a router or worker, so transient tool/search output or cold-start
// credential-loading flashes never trigger a false kill while genuine
// interactive sign-in screens stay pinned and confirm promptly.
func (sp *Super) confirmAuthWall(targetKey, paneID string, wall cliAuthWall, now time.Time) bool {
	if sp == nil {
		return true
	}
	rule := firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason))
	sp.mu.Lock()
	delay := sp.authWallConfirmDelayLocked(targetKey, rule, now)
	if delay < 0 {
		sp.mu.Unlock()
		return true
	}
	if sp.authWallPending == nil {
		sp.authWallPending = map[string]authWallPendingHit{}
	}
	prev, ok := sp.authWallPending[targetKey]
	if !ok || prev.paneID != paneID || prev.rule != rule || now.Sub(prev.lastAt) > authWallPendingStaleWindow {
		sp.authWallPending[targetKey] = authWallPendingHit{
			paneID:       paneID,
			rule:         rule,
			firstAt:      now,
			lastAt:       now,
			confirmDelay: delay,
		}
		sp.mu.Unlock()
		log.Printf("auth-wall candidate on %s (pane=%s rule=%s); awaiting %.1fs re-scan confirmation", targetKey, paneID, rule, delay.Seconds())
		return false
	}
	needed := prev.confirmDelay
	if needed <= 0 {
		needed = delay
	}
	if now.Sub(prev.firstAt) < needed {
		prev.lastAt = now
		sp.authWallPending[targetKey] = prev
		sp.mu.Unlock()
		return false
	}
	delete(sp.authWallPending, targetKey)
	sp.mu.Unlock()
	return true
}

type workerAuthCheckResult uint8

const (
	workerAuthNone workerAuthCheckResult = iota
	workerAuthPending
	workerAuthConfirmed
)

// evaluateWorkerAuthWall runs context-aware CLI auth-wall detection on screen
// and gates termination through confirmAuthWall so startup, blocked, and live
// watchdog paths share one source of truth.
func (sp *Super) evaluateWorkerAuthWall(w *Worker, paneID, screen string, now time.Time, extraSpans ...string) (cliAuthWall, workerAuthCheckResult) {
	if sp == nil || w == nil {
		return cliAuthWall{}, workerAuthNone
	}
	wall, ok := detectCLIAuthWallEx(screen, sp.workerAuthDetectOptions(w, extraSpans...))
	if !ok {
		return cliAuthWall{}, workerAuthNone
	}
	if paneID == "" {
		paneID = w.PaneID
	}
	if sp.confirmAuthWall(w.Name, paneID, wall, now) {
		return wall, workerAuthConfirmed
	}
	return wall, workerAuthPending
}

// handleWorkerScreenAuthWall evaluates screen for a CLI auth wall on w and
// terminates the worker only once confirmAuthWall confirms persistence.
func (sp *Super) handleWorkerScreenAuthWall(ctx context.Context, w *Worker, paneID, screen string, now time.Time, extraSpans ...string) (matched, confirmed bool) {
	wall, res := sp.evaluateWorkerAuthWall(w, paneID, screen, now, extraSpans...)
	switch res {
	case workerAuthConfirmed:
		sp.failWorkerCLIAuthWall(ctx, w, wall)
		return true, true
	case workerAuthPending:
		return true, false
	default:
		return false, false
	}
}

func (sp *Super) clearAuthWallPending(targetKey string) {
	if sp == nil || targetKey == "" {
		return
	}
	sp.mu.Lock()
	delete(sp.authWallPending, targetKey)
	sp.mu.Unlock()
}

func (sp *Super) now() time.Time {
	if sp != nil && sp.nowFn != nil {
		return sp.nowFn()
	}
	return time.Now()
}

const (
	routerName  = "collie"
	routerLabel = "collie · router"
)

const mainThread = "chat:main"

var detectInitialSettingsFn = func(s *Server, home string) Settings {
	return s.detectInitialSettings(home)
}

func newSuper(s *Server, dir string) (*Super, error) {
	bin, _ := os.Executable()
	if r, err := filepath.EvalSymlinks(bin); err == nil {
		bin = r
	}
	bin = stableBin(bin, dir)
	sp := &Super{
		s: s, dir: dir, bin: bin,
		subs: map[chan struct{}]bool{},
		workerRuntime: workerRuntime{
			lastScreen:            map[string]screenMark{},
			workerWatchdog:        map[string]workerWatchdogState{},
			workerStaleWorking:    map[string]workerStaleWorkingMark{},
			transcripts:           map[string]*transcript{},
			noAgent:               map[string]time.Time{},
			workerReadyAt:         map[string]time.Time{},
			workerSeenLive:        map[string]bool{},
			workerMissed:          map[string]int{},
			workerRetryGen:        map[string]uint64{},
			workerRetryTimers:     map[string]*time.Timer{},
			workerRetryInFlight:   map[string]bool{},
			workerRetrySentAt:     map[string]time.Time{},
			workerTurnAt:          map[string]time.Time{},
			workerPromptAt:        map[string]time.Time{},
			workerBlockedActivity: map[string]workerBlockedActivity{},
			workerBaseline:        map[string]workerTurnBaseline{},
			workerPendingAck:      map[string]pendingWorkerDelivery{},
			workerReportState:     map[string]workerReportTrack{},
			gc:                    workerGCState{startedAt: time.Now()},
		},
		deliveryQueue: deliveryQueue{
			routerWakeCh: make(chan struct{}, 1),
			sayDedup:     map[string]sayReceipt{},
		},
		searchSync: searchSync{
			searchStop: make(chan struct{}),
		},
		autoApprove: loadAutoApproveAllowlistFromEnv(),
	}
	if len(sp.autoApprove.feishuChats) > 0 || len(sp.autoApprove.peers) > 0 {
		log.Printf("collie: unattended approval allowlist enabled (feishu_chats=%d, peers=%d)", len(sp.autoApprove.feishuChats), len(sp.autoApprove.peers))
	}
	db, err := openDB(filepath.Join(dir, "herd.db")) // ~/.collie/collie.db belongs to another app
	if err != nil {
		return nil, err
	}
	sp.db = db
	if sp.st, err = initState(db, s.home, func(home string) Settings { return detectInitialSettingsFn(s, home) }); err != nil {
		return nil, err
	}
	sp.loadLastDBMaint()
	_, sp.activeDreamPending = sp.loadActiveDream()
	if hm, ok := sp.loadActiveHandover(); ok {
		sp.handover = &handover{
			at:      hm.At,
			kind:    hm.Kind,
			session: hm.Session,
			pane:    hm.Pane,
			pct:     hm.Pct,
			worked:  hm.Worked,
		}
	}
	sec, err := openSecretStore(dir)
	if err != nil {
		return nil, err
	}
	sp.secrets = sec
	sp.integrations = newIntegrationManager(sp, db, sec)
	sp.feishu = newFeishuAdapter(sp, sp.integrations)
	sp.feishuOnboard = newFeishuOnboarder(sp, sp.integrations)
	sp.integrations.Register(sp.feishu)
	sp.integrations.Register(newGitForgeAdapter(sp, sp.integrations, newGitHubProvider()))
	for _, cliProv := range DiscoverCLIProviders(dir) {
		sp.integrations.Register(newGitForgeAdapter(sp, sp.integrations, cliProv))
	}
	sp.peers = newPeerManager(sp, db, sec)
	sp.plugins = newLocalPluginManager(dir, s.home, sec, sp.integrations, func() {
		sp.mu.Lock()
		sp.changedLocked()
		sp.mu.Unlock()
	})
	sp.plugins.defaultWebPluginFn = sp.defaultWebPlugin
	// #t17087: collapse duplicate open option groups already in the loaded
	// state (stacks accumulated before this feature or cards written through
	// direct entry paths) so the first snapshot after upgrade is clean.
	sp.mu.Lock()
	sp.loadActiveTurnCheckpointLocked()
	reconciledIDs := sp.reconcileDuplicateOptionsLocked(time.Now())
	sp.mu.Unlock()
	if len(reconciledIDs) > 0 {
		sp.flush()
		if sp.integrations != nil {
			summary := "相同选项组已被更新的重复提问自动顶替"
			for _, id := range reconciledIDs {
				id := id
				go sp.integrations.SyncResolved(context.Background(), id, summary, "")
			}
		}
	}
	// First boot after the FTS5 upgrade builds the unified index in the
	// background (500 rows/batch, 10ms yield) so startup never blocks on it.
	sp.startSearchBackfill()
	return sp, nil
}

// ---------------------------------------------------------------- state plumbing

func (sp *Super) changedLocked() {
	sp.dirty = true
	sp.dirtyGen++
	sp.broadcastSSELocked()
}

// broadcastSSELocked wakes live /api/super/events SSE subscribers for ephemeral
// UI-only state updates (such as router micro-status) without dirtying persisted
// SQLite state or emitting chat/Feishu notifications.
func (sp *Super) broadcastSSELocked() {
	sp.sseGen.Add(1)
	for ch := range sp.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (sp *Super) sseGeneration() uint64 {
	if sp == nil {
		return 0
	}
	return sp.sseGen.Load()
}

func (sp *Super) subscribe() (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	sp.mu.Lock()
	sp.subs[ch] = true
	sp.mu.Unlock()
	return ch, func() { sp.mu.Lock(); delete(sp.subs, ch); sp.mu.Unlock() }
}

func cloneEntry(e *Entry) *Entry {
	if e == nil {
		return nil
	}
	ec := *e
	if e.Re != nil {
		re := *e.Re
		ec.Re = &re
	}
	ec.Options = slices.Clone(e.Options)
	ec.SwitchOptions = slices.Clone(e.SwitchOptions)
	if e.Pick != nil {
		pk := *e.Pick
		ec.Pick = &pk
	}
	ec.Files = slices.Clone(e.Files)
	ec.Reactions = cloneEntryReactions(e.Reactions)
	ec.Grounding = cloneEntryGrounding(e.Grounding)
	ec.feishuOriginChain = nil
	return &ec
}

func cloneWorker(w *Worker) *Worker {
	if w == nil {
		return nil
	}
	wc := *w
	wc.WorkspaceHistory = slices.Clone(w.WorkspaceHistory)
	if w.Run != nil {
		r := *w.Run
		wc.Run = &r
	}
	if w.IdleSince != nil {
		ts := *w.IdleSince
		wc.IdleSince = &ts
	}
	return &wc
}

func clonePolicies(ps []Policy) []Policy {
	if ps == nil {
		return nil
	}
	out := make([]Policy, len(ps))
	for i, p := range ps {
		p.Allow = slices.Clone(p.Allow)
		out[i] = p
	}
	return out
}

func cloneStateForFlush(st *State) *State {
	if st == nil {
		return nil
	}
	cp := &State{
		Seq:             st.Seq,
		ChatRevision:    st.ChatRevision,
		Pinned:          slices.Clone(st.Pinned),
		PinnedTopics:    slices.Clone(st.PinnedTopics),
		PendingIDs:      slices.Clone(st.PendingIDs),
		LastReadEntryID: st.LastReadEntryID,
		Settings:        cloneSettingsForFlush(st.Settings),
	}
	if st.Triggers != nil {
		cp.Triggers = make([]*Trigger, 0, len(st.Triggers))
		for _, t := range st.Triggers {
			if t == nil {
				continue
			}
			tc := *t
			tc.Targets = slices.Clone(t.Targets)
			cp.Triggers = append(cp.Triggers, &tc)
		}
	}
	if st.Threads != nil {
		cp.Threads = make(map[string]*Thread, len(st.Threads))
		for k, th := range st.Threads {
			if th == nil {
				continue
			}
			thc := *th
			thc.Subscribers = slices.Clone(th.Subscribers)
			thc.Triggers = slices.Clone(th.Triggers)
			cp.Threads[k] = &thc
		}
	}
	if st.Workers != nil {
		cp.Workers = make(map[string]*Worker, len(st.Workers))
		for k, w := range st.Workers {
			if w == nil {
				continue
			}
			cp.Workers[k] = cloneWorker(w)
		}
	}
	if st.Entries != nil {
		cp.Entries = make([]*Entry, 0, len(st.Entries))
		for _, e := range st.Entries {
			if e == nil {
				continue
			}
			cp.Entries = append(cp.Entries, cloneEntry(e))
		}
	}
	if st.Dismissed != nil {
		cp.Dismissed = make(map[string]bool, len(st.Dismissed))
		for k, v := range st.Dismissed {
			cp.Dismissed[k] = v
		}
	}
	if st.Timers != nil {
		cp.Timers = make([]*Timer, 0, len(st.Timers))
		for _, tm := range st.Timers {
			if tm == nil {
				continue
			}
			tmc := *tm
			if tm.LastRun != nil {
				ts := *tm.LastRun
				tmc.LastRun = &ts
			}
			tmc.Runs = cloneTimerRuns(tm.Runs)
			cp.Timers = append(cp.Timers, &tmc)
		}
	}
	if st.Policies != nil {
		cp.Policies = clonePolicies(st.Policies)
	}
	return cp
}

func cloneSettingsForFlush(s Settings) Settings {
	s.RouterArgs = slices.Clone(s.RouterArgs)
	s.EngineOverrides = cloneEngineOverrides(s.EngineOverrides)
	s.MorningBrief = cloneRoutineConfig(s.MorningBrief)
	s.WeeklyReview = cloneRoutineConfig(s.WeeklyReview)
	s.StaleFollow = cloneRoutineConfig(s.StaleFollow)
	s.ProactiveCheckin = cloneRoutineConfig(s.ProactiveCheckin)
	return s
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// stateSilentlyChangedSinceSnapshot catches rare in-place mutations that set
// sp.dirty = true directly without bumping sp.dirtyGen via sp.changedLocked()
// (e.g. worker Session/IdleSince updates in super_loop.go or topic backbinding),
// ensuring flush never drops their dirty flag or trims unflushed state.
func stateSilentlyChangedSinceSnapshot(snap, cur *State) bool {
	if snap == nil || cur == nil {
		return snap != cur
	}
	if cur.Seq != snap.Seq ||
		cur.LastReadEntryID != snap.LastReadEntryID ||
		len(cur.Triggers) != len(snap.Triggers) ||
		len(cur.Threads) != len(snap.Threads) ||
		len(cur.Workers) != len(snap.Workers) ||
		len(cur.Entries) != len(snap.Entries) ||
		len(cur.Timers) != len(snap.Timers) ||
		len(cur.Pinned) != len(snap.Pinned) ||
		!slices.Equal(cur.PinnedTopics, snap.PinnedTopics) ||
		len(cur.PendingIDs) != len(snap.PendingIDs) ||
		len(cur.Dismissed) != len(snap.Dismissed) {
		return true
	}
	for name, sw := range snap.Workers {
		cw := cur.Workers[name]
		if cw == nil || cw.Session != sw.Session || !timePtrEqual(cw.IdleSince, sw.IdleSince) || cw.Status != sw.Status || cw.Topic != sw.Topic {
			return true
		}
	}
	for i, se := range snap.Entries {
		ce := cur.Entries[i]
		if se == nil || ce == nil {
			if se != ce {
				return true
			}
			continue
		}
		if ce.ID != se.ID || ce.Topic != se.Topic || ce.Claps != se.Claps || ce.Downvoted != se.Downvoted {
			return true
		}
	}
	return false
}

func (sp *Super) flush() {
	_ = sp.flushErr()
}

func (sp *Super) flushErr() error {
	if sp == nil || sp.db == nil {
		return nil
	}
	sp.flushMu.Lock()
	defer sp.flushMu.Unlock()
	return sp.flushLocked(false, nil, nil)
}

// flushLocked persists sp.st to SQLite while the caller holds sp.flushMu (and
// NOT sp.mu). When force is false it skips clean state. Optional mutateSnap
// stages a candidate change onto the flushed snapshot without exposing
// uncommitted state in sp.st, and applyOnSuccess commits that change under
// sp.mu only after the save succeeds.
func (sp *Super) flushLocked(force bool, mutateSnap func(*State), applyOnSuccess func()) error {
	sp.mu.Lock()
	if sp.st == nil || (!force && !sp.dirty) {
		sp.mu.Unlock()
		return nil
	}
	if sp.saved == nil {
		sp.saved = newFlushCache()
	} else {
		sp.saved.ensureMaps()
	}
	snap := cloneStateForFlush(sp.st)
	if mutateSnap != nil {
		mutateSnap(snap)
	}
	delTimers := slices.Clone(sp.deletedTimers)
	delCount := len(sp.deletedTimers)
	gen := sp.dirtyGen
	saveFn := sp.flushSaveFn
	// Non-search maps in sp.saved are exclusively accessed under sp.flushMu.
	// Only sp.saved.search is shared with search_index.go under sp.mu, so pass
	// a snapshot copy and merge newly indexed hashes back under sp.mu after commit.
	workCache := &flushCache{
		kv:       sp.saved.kv,
		triggers: sp.saved.triggers,
		threads:  sp.saved.threads,
		workers:  sp.saved.workers,
		entries:  sp.saved.entries,
		timers:   sp.saved.timers,
		search:   cloneStringMap(sp.saved.search),
	}
	if workCache.search == nil {
		workCache.search = map[string]string{}
	}
	sp.mu.Unlock()

	if saveFn == nil {
		saveFn = saveStateCachedWithSearchDelta
	}
	searchDelta, err := saveFn(sp.db, snap, delTimers, workCache)
	if err != nil {
		log.Printf("save state: %v", err)
		return err
	}

	sp.mu.Lock()
	if sp.saved == nil {
		sp.saved = newFlushCache()
	} else {
		sp.saved.ensureMaps()
	}
	for k, v := range searchDelta {
		sp.saved.search[k] = v
	}
	if delCount > 0 {
		if len(sp.deletedTimers) <= delCount {
			sp.deletedTimers = nil
		} else {
			sp.deletedTimers = append([]string(nil), sp.deletedTimers[delCount:]...)
		}
	}
	if applyOnSuccess != nil {
		applyOnSuccess()
	}
	if sp.dirtyGen == gen && !stateSilentlyChangedSinceSnapshot(snap, sp.st) {
		sp.st.trim() // history beyond the working set stays in SQLite
		sp.saved.prune(sp.st)
		sp.dirty = false
	}
	sp.mu.Unlock()
	return nil
}

func (sp *Super) addEntryLocked(role, thread, text, ref, tone string) *Entry {
	return sp.addEntryReplyLocked(role, thread, text, ref, tone, nil, nil, false)
}

// addSilentEntryLocked records an Entry in the local timeline without queuing
// any external push notifications (Lark/Feishu/webhook). Used by offline
// background maintenance such as nightly dreaming so it never wakes the human.
func (sp *Super) addSilentEntryLocked(role, thread, text, ref, tone string) *Entry {
	e := &Entry{ID: sp.st.nextID("e"), Role: role, Thread: thread, Text: text, At: time.Now(), Ref: ref, Tone: tone}
	sp.st.Entries = append(sp.st.Entries, e)
	sp.changedLocked()
	return e
}

func (sp *Super) addEntryReLocked(role, thread, text, ref, tone string, re *Quote) *Entry {
	return sp.addEntryReplyLocked(role, thread, text, ref, tone, re, nil, false)
}

func (sp *Super) addEntryReplyLocked(role, thread, text, ref, tone string, re *Quote, opts []string, check bool, files ...string) *Entry {
	return sp.addEntryReplyWithOriginLocked(role, thread, text, ref, tone, re, opts, check, false, files...)
}

func (sp *Super) addEntryReplyWithOriginLocked(role, thread, text, ref, tone string, re *Quote, opts []string, check, externalOrigin bool, files ...string) *Entry {
	e := &Entry{ID: sp.st.nextID("e"), Role: role, Thread: thread, Text: text, At: time.Now(), Ref: ref, Tone: tone, Re: re, Options: opts, Files: files, Check: check}
	if role == "event" && isWorkerEntryRef(ref) && sp.st != nil {
		if w := sp.st.Workers[ref]; w != nil {
			if tp := cleanTopic(w.Topic); tp != "" {
				e.Topic = tp
			}
		}
	}
	sp.st.Entries = append(sp.st.Entries, e)
	if role == "collie" && e.ID != "" && (len(cleanOptions(opts)) > 0 || check) {
		sp.trackPendingLocked(e.ID)
	}
	if role == "collie" || tone == "blocked" || tone == "error" {
		ext := externalOrigin || isExternalQuote(re)
		if sp.queueNotifyWithOriginLocked(role, text, tone, re, check, ext, opts...) {
			idx := len(sp.notifyBuf) - 1
			sp.notifyBuf[idx].entryID = e.ID
			sp.notifyBuf[idx].topic = sp.effectiveEntryTopicDisplayLocked(e)
			sp.notifyBuf[idx].workerLabel = sp.effectiveEntryWorkerLabelLocked(e)
		}
	}
	sp.changedLocked()
	return e
}

const (
	maxReplyOptions     = 6
	maxReplyOptionRunes = 240
	maxReplyFiles       = 12
	topicInputMaxRunes  = 40
	sayDedupTTL         = 2 * time.Minute
	maxSayDedup         = 512
	// autoSourceReMaxAge bounds how old the human's latest external chat:main
	// message may be for an unquoted Collie reply (`collie reply` without --re)
	// to automatically inherit its quote so the UI Copy & open button resolves.
	autoSourceReMaxAge = time.Hour
)

func cleanOptions(raw []string) []string {
	var out []string
	for _, s := range raw {
		s = oneLine(s)
		if r := []rune(s); len(r) > maxReplyOptionRunes {
			s = strings.TrimSpace(string(r[:maxReplyOptionRunes]))
		}
		if s == "" || slices.Contains(out, s) {
			continue
		}
		out = append(out, s)
		if len(out) >= maxReplyOptions {
			break
		}
	}
	return out
}

func cleanFiles(raw []string) []string {
	var out []string
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" || strings.ContainsAny(s, "\r\n\x00") || slices.Contains(out, s) {
			continue
		}
		out = append(out, s)
		if len(out) >= maxReplyFiles {
			break
		}
	}
	return out
}

// ---------------------------------------------------------------- router tool guardrails

var externalChannelRoutingTagRe = regexp.MustCompile(
	`(?i)(?:\[|【)\s*(?:` +
		`群只读反馈` +
		`|受控回群(?:指引)?` +
		`|(?:好?狗友|好友边牧)来信` +
		`|模式[:：]\s*(?:无在线订阅\s*Agent[，,]?\s*降级为)?只读调研建议` +
		`|(?:(?:collie\s+|friend\s+collie\s+)?pal|peer)\s+mail` +
		`|(?:(?:feishu|lark)\s+)?(?:read[- ]?only\s+)?group\s+(?:read[- ]?only\s+)?feedback` +
		`|(?:feishu|lark)\s+read[- ]?only\s+feedback` +
		`|read[- ]?only\s+feedback` +
		`|controlled\s+group\s+reply` +
		`|mode[:：]\s*read[- ]?only\s+advise` +
		`)(?:\s*[\]】]|[\s·:：\-—–|/….,][^\r\n\]】]*[\]】])`,
)

func stripInlineBackticks(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		j := i
		for j < len(line) && line[j] == '`' {
			j++
		}
		ticks := j - i
		closeEnd := -1
		for k := j; k < len(line); {
			if line[k] != '`' {
				k++
				continue
			}
			m := k
			for m < len(line) && line[m] == '`' {
				m++
			}
			if m-k == ticks {
				closeEnd = m
				break
			}
			k = m
		}
		if closeEnd >= 0 {
			b.WriteByte(' ')
			i = closeEnd
		} else {
			b.WriteString(line[i:j])
			i = j
		}
	}
	return b.String()
}

func stripMarkdownCodeSpans(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	inFence := false
	var fenceChar byte
	fenceLen := 0
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if !inFence {
			if len(trim) >= 3 && (trim[0] == '`' || trim[0] == '~') {
				ch := trim[0]
				n := 0
				for n < len(trim) && trim[n] == ch {
					n++
				}
				if n >= 3 && (ch == '~' || !strings.ContainsRune(trim[n:], '`')) {
					inFence = true
					fenceChar = ch
					fenceLen = n
					continue
				}
			}
			out = append(out, stripInlineBackticks(line))
		} else if len(trim) >= fenceLen && trim[0] == fenceChar {
			n := 0
			for n < len(trim) && trim[n] == fenceChar {
				n++
			}
			if n >= fenceLen && strings.TrimSpace(trim[n:]) == "" {
				inFence = false
			}
		}
	}
	return strings.Join(out, "\n")
}

// findExternalChannelRoutingTag scans a worker brief or send payload for copied
// router-only external channel routing tags (Feishu group feedback, Pal mail,
// GitForge read-only advise headers, and their English forms), ignoring code
// spans/fences and Markdown links.
func findExternalChannelRoutingTag(text string) string {
	cleaned := stripMarkdownCodeSpans(text)
	for _, loc := range externalChannelRoutingTagRe.FindAllStringIndex(cleaned, -1) {
		// Skip Markdown links like [Group feedback](https://...).
		if loc[1] < len(cleaned) && cleaned[loc[1]] == '(' {
			continue
		}
		return cleaned[loc[0]:loc[1]]
	}
	return ""
}

// validateWorkerBrief rejects router-only external channel routing headers
// accidentally copied verbatim into `collie spawn` or `collie send`.
func validateWorkerBrief(text string) error {
	if tag := findExternalChannelRoutingTag(text); tag != "" {
		return fmt.Errorf(
			"brief contains copied external channel routing tag %q; remove router-only channel wrappers and write a self-contained worker brief (goal, context, constraints, done criteria; wrap literal tag names in backticks if referencing them in code)",
			clip(oneLine(tag), 64),
		)
	}
	return nil
}

// validateReplyCheckOptExclusion enforces mutual exclusion between --check
// (pure offline wrap-up) and --opt (actionable buttons that wake Collie).
func validateReplyCheckOptExclusion(check bool, options []string) error {
	if check && len(options) > 0 {
		return fmt.Errorf("--check and --opt cannot be used together (use --check alone for a pure offline finish needing no Collie follow-up, or --opt alone when Collie should act on the human's pick)")
	}
	return nil
}

const (
	topicDatePattern = `(?:` +
		`20\d{2}[-/.](?:1[0-2]|0?[1-9])[-/.](?:3[01]|[12]\d|0?[1-9])` +
		`|20\d{2}(?:1[0-2]|0[1-9])(?:3[01]|[12]\d|0[1-9])` +
		`|20\d{2}-?[Ww](?:5[0-3]|[1-4]\d|0?[1-9])` +
		`|(?:1[0-2]|0?[1-9])[-/](?:3[01]|[12]\d|0?[1-9])(?:[-/]20\d{2})?` +
		`|(?:20\d{2}年)?(?:1[0-2]|0?[1-9])月(?:3[01]|[12]\d|0?[1-9])[日号]` +
		`|(?:[Jj]an(?:uary)?|[Ff]eb(?:ruary)?|[Mm]ar(?:ch)?|[Aa]pr(?:il)?|[Mm]ay|[Jj]un(?:e)?|[Jj]ul(?:y)?|[Aa]ug(?:ust)?|[Ss]ep(?:t(?:ember)?)?|[Oo]ct(?:ober)?|[Nn]ov(?:ember)?|[Dd]ec(?:ember)?)\.?\s+(?:3[01]|[12]\d|0?[1-9])(?:st|nd|rd|th)?(?:,\s*20\d{2})?` +
		`)`
	topicTimePattern = `(?:2[0-3]|1\d|0?\d):[0-5]\d(?::[0-5]\d)?(?:\s*[AaPp][Mm])?`
)

var topicDateTimeExprRe = regexp.MustCompile(`^(?:` + topicDatePattern + `(?:\s+` + topicTimePattern + `)?|` + topicTimePattern + `)`)

func cleanTopicSpaces(s string) string {
	if s == "" {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func trimTopicPrefixSeparators(s string) string {
	return strings.TrimLeft(s, " \t-–—:：·|/_、，,")
}

func isTopicPrefixBoundary(rest string) bool {
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	if strings.ContainsRune(" \t-–—:：·|/_、，,", r) {
		return true
	}
	return r >= 0x80 && !unicode.IsDigit(r)
}

func stripLeadingTopicDateTime(s string) (string, bool) {
	cur := strings.TrimSpace(s)
	stripped := false
	for pass := 0; pass < 3 && cur != ""; pass++ {
		var closeStr string
		var openLen int
		switch {
		case strings.HasPrefix(cur, "["):
			closeStr, openLen = "]", 1
		case strings.HasPrefix(cur, "("):
			closeStr, openLen = ")", 1
		case strings.HasPrefix(cur, "【"):
			closeStr, openLen = "】", len("【")
		case strings.HasPrefix(cur, "（"):
			closeStr, openLen = "）", len("（")
		}
		if openLen > 0 {
			if idx := strings.Index(cur[openLen:], closeStr); idx > 0 {
				inner := strings.TrimSpace(cur[openLen : openLen+idx])
				if loc := topicDateTimeExprRe.FindStringIndex(inner); loc != nil && loc[1] == len(inner) {
					cur = trimTopicPrefixSeparators(cur[openLen+idx+len(closeStr):])
					stripped = true
					continue
				}
			}
		}
		loc := topicDateTimeExprRe.FindStringIndex(cur)
		if loc == nil {
			break
		}
		rest := cur[loc[1]:]
		if !isTopicPrefixBoundary(rest) {
			break
		}
		cur = trimTopicPrefixSeparators(rest)
		stripped = true
	}
	return strings.TrimSpace(cur), stripped
}

// normalizeTopicInput cleans an explicit --topic value from CLI/API callers:
// collapses control characters/whitespace, strips leading date/time prefixes
// (rejecting pure date/time topics), and enforces topicInputMaxRunes.
func normalizeTopicInput(raw string) (topic, warn string, err error) {
	orig := cleanTopicSpaces(raw)
	if orig == "" {
		return "", "", nil
	}
	cleaned, stripped := stripLeadingTopicDateTime(orig)
	if stripped && cleaned == "" {
		return "", "", fmt.Errorf("--topic %q contains only a date/time; pass a short fixed title without a date/time prefix", orig)
	}
	if n := utf8.RuneCountInString(cleaned); n > topicInputMaxRunes {
		return "", "", fmt.Errorf("--topic is too long (%d chars, max %d); pass a concise title (4–12 CJK chars or a few English words)", n, topicInputMaxRunes)
	}
	if stripped {
		warn = fmt.Sprintf("stripped date/time prefix from --topic (%q -> %q); routines should use a fixed title without a date/time prefix", orig, cleaned)
	}
	return cleaned, warn, nil
}

func joinWarnings(parts ...string) string {
	var out []string
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "; ")
}

func (sp *Super) lookupSayDedupLocked(id string, now time.Time) (sayReceipt, bool) {
	if id == "" || len(sp.sayDedup) == 0 {
		return sayReceipt{}, false
	}
	r, ok := sp.sayDedup[id]
	if !ok {
		return sayReceipt{}, false
	}
	if now.Sub(r.at) > sayDedupTTL {
		delete(sp.sayDedup, id)
		return sayReceipt{}, false
	}
	return r, true
}

func (sp *Super) recordSayDedupLocked(id, entryID, triggerID string, now time.Time) {
	if id == "" {
		return
	}
	if sp.sayDedup == nil {
		sp.sayDedup = map[string]sayReceipt{}
	}
	for k, v := range sp.sayDedup {
		if now.Sub(v.at) > sayDedupTTL {
			delete(sp.sayDedup, k)
		}
	}
	for len(sp.sayDedup) >= maxSayDedup {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range sp.sayDedup {
			if oldestKey == "" || v.at.Before(oldestAt) {
				oldestKey, oldestAt = k, v.at
			}
		}
		if oldestKey == "" {
			break
		}
		delete(sp.sayDedup, oldestKey)
	}
	sp.sayDedup[id] = sayReceipt{entry: entryID, trigger: triggerID, at: now}
}

// Reply posts Collie's message to a conversation thread, with optional quote,
// quick-reply buttons or --check review flag, and returns any soft warning for the CLI.
func (sp *Super) Reply(thread, text, reID string, options []string, check ...bool) (*Entry, string) {
	chk := len(check) > 0 && check[0]
	return sp.ReplyFiles(thread, text, reID, options, chk, nil)
}

// ReplyFiles posts Collie's message with optional attached deliverable file paths.
func (sp *Super) ReplyFiles(thread, text, reID string, options []string, check bool, files []string) (*Entry, string) {
	return sp.ReplyWithSource(thread, text, reID, options, check, files, SourceMeta{})
}

// ReplyWithSource posts Collie's message with optional deliverable file paths,
// external source badge metadata (source_label + http(s):// or native app scheme://
// source_url + source_handoff), and optional noCopyOpen opt-out flag.
func (sp *Super) ReplyWithSource(thread, text, reID string, options []string, check bool, files []string, src SourceMeta, noCopyOpen ...bool) (*Entry, string) {
	hideCopyOpen := len(noCopyOpen) > 0 && noCopyOpen[0]
	return sp.ReplyWithTopic(thread, text, reID, options, check, files, src, hideCopyOpen, "")
}

// ReplyWithTopic posts Collie's message with optional source metadata,
// noCopyOpen flag, and optional short topic title. When topic is non-empty,
// it is persisted on the reply and auto-backbound to the originating untagged
// message (from --re or the unique active trigger on thread).
func (sp *Super) ReplyWithTopic(thread, text, reID string, options []string, check bool, files []string, src SourceMeta, noCopyOpen bool, topic string, reversible ...bool) (*Entry, string) {
	return sp.ReplyWithTopicWorker(thread, text, reID, "", options, check, files, src, noCopyOpen, topic, reversible...)
}

// ReplyWithTopicWorker posts Collie's message like ReplyWithTopic, additionally
// accepting an optional worker name when --re is omitted. Provenance resolves
// strictly in priority order: explicit --re > explicit --worker / single-worker
// active turn (tracing OriginEntry first, falling back to worker label) > topic.
func (sp *Super) ReplyWithTopicWorker(thread, text, reID, worker string, options []string, check bool, files []string, src SourceMeta, noCopyOpen bool, topic string, reversible ...bool) (*Entry, string) {
	isReversible := len(reversible) > 0 && reversible[0]
	return sp.replyWithTopicWorkerGrounding(thread, text, reID, worker, options, check, files, src, noCopyOpen, topic, isReversible, nil)
}

func (sp *Super) replyWithTopicWorkerGrounding(thread, text, reID, worker string, options []string, check bool, files []string, src SourceMeta, noCopyOpen bool, topic string, isReversible bool, scan *routerTurnScan) (*Entry, string) {
	text = strings.TrimSpace(text)
	if thread == "" {
		thread = mainThread
	}
	opts := cleanOptions(options)
	if check && len(opts) > 0 {
		check = false
	}
	fs := cleanFiles(files)
	sm := cleanSourceMeta(src)
	tp := cleanTopic(topic)
	sp.mu.Lock()
	now := time.Now()
	limit := sp.st.Settings.ReplyChars
	re, effReID, reWarn := sp.resolveReplyQuoteLocked(reID, tp)
	var workerWarn, resolvedWorker string
	if re == nil && strings.TrimSpace(reID) == "" {
		if wn := strings.TrimSpace(worker); wn != "" {
			re, workerWarn = sp.workerProvenanceQuoteLocked(wn, tp, true)
			if re != nil {
				resolvedWorker = wn
			}
		} else {
			if sm.URL == "" && normalizeThreadID(thread) == mainThread {
				re = sp.autoExternalSourceQuoteLocked(now, tp)
			}
			if re == nil {
				if wn := sp.singleTurnWorkerLocked(thread, tp); wn != "" {
					re, _ = sp.workerProvenanceQuoteLocked(wn, tp, false)
					if re != nil {
						resolvedWorker = wn
					}
				}
			}
		}
	}
	originChain := sp.originEntryChainLocked(re, effReID)
	reFromFeishu := false
	for _, oid := range originChain {
		if ref := sp.findEntryLocked(oid); ref != nil && ref.Channel == feishuKind {
			reFromFeishu = true
			break
		}
	}
	if !reFromFeishu {
		if tid := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); tid != "" {
			if trig := sp.findTriggerLocked(tid); trig != nil && (trig.Source == "webhook:"+feishuKind || (trig.Source == "chat" && trig.From == feishuKind)) {
				reFromFeishu = true
			}
		}
	}
	externalOrigin := sp.isExternalReplyOriginLocked(thread, tp, re, effReID, originChain, sm, reFromFeishu, now)
	peerRef, suppressMention := sp.peerReplyMetaLocked(effReID, re)
	e := sp.addEntryReplyWithOriginLocked("collie", thread, text, peerRef, "", re, opts, check, externalOrigin, fs...)
	if re == nil && reID == "" && thread == mainThread {
		e.TurnOrigin = sp.captureDeliveredReplyOriginLocked(thread, tp)
	}
	sp.routerErr = nil
	sp.routerRetries = 0
	sp.routerSilentAck = nil
	if re != nil && strings.TrimSpace(re.Entry) != "" {
		reIDClean := strings.TrimSpace(re.Entry)
		if ref := sp.findEntryLocked(reIDClean); ref != nil && ref.SilentAck {
			ref.SilentAck = false
			sp.persistEntryMutationLocked(ref)
		}
		sp.clearMissedEntryLocked(reIDClean)
	}
	var explicitReTrig *Trigger
	if reTrigID := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); reTrigID != "" {
		explicitReTrig = sp.findTriggerLocked(reTrigID)
		if explicitReTrig != nil {
			sp.markRouterTriggersHandledLocked([]string{explicitReTrig.ID}, now)
		}
	}
	if len(sp.routerTurnTriggers) > 0 {
		answeredNow, _ := sp.classifyChatTriggersLocked(sp.routerTurnTriggers, sp.routerAskedAt, sp.routerTurnDeliverAfter)
		if len(answeredNow) > 0 {
			answeredIDs := triggerIDSlice(answeredNow)
			sp.clearMissedForTriggersLocked(answeredIDs)
			if explicitReTrig == nil || explicitReTrig.Source == "chat" {
				sp.markRouterTriggersHandledLocked(answeredIDs, now)
			}
		}
	}
	sp.cancelRouterRetryLocked()
	sp.clearBlockedTriggersLocked()
	sp.attributeTimerReplyLocked(reID, effReID, e.ID, text, sp.now())
	e.feishuOriginChain = originChain
	e.SourceLabel = sm.Label
	e.SourceURL = sm.URL
	e.SourceHandoff = sm.Handoff
	if noCopyOpen {
		e.NoCopyOpen = true
	}
	if isReversible && len(opts) > 0 {
		e.Reversible = true
	}
	if len(opts) > 0 {
		sp.issueApprovalTokenLocked(e, now)
	}
	e.Grounding = sp.resolveReplyGroundingLocked(e, thread, effReID, worker, resolvedWorker, tp, scan)
	if tp != "" {
		e.Topic = tp
		var backbindID string
		if re != nil && re.Entry != "" {
			if ref := sp.findEntryLocked(re.Entry); ref != nil && (ref.Role == "user" || ref.Role == "collie") {
				backbindID = ref.ID
			}
		}
		if backbindID == "" {
			for _, oid := range originChain {
				if ref := sp.findEntryLocked(oid); ref != nil && (ref.Role == "user" || ref.Role == "collie") {
					backbindID = ref.ID
					break
				}
			}
		}
		if backbindID == "" && strings.TrimSpace(reID) == "" {
			if originID := sp.captureDeliveredReplyOriginLocked(thread, tp); originID != "" {
				backbindID = originID
			}
		}
		if backbindID != "" {
			sp.bindEntryTopicLocked(backbindID, tp)
		}
	}
	effectiveTopic := tp
	if effectiveTopic == "" {
		effectiveTopic = sp.effectiveEntryTopicDisplayLocked(e)
	}
	if effectiveTopic == "" {
		if tid := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); tid != "" {
			if trig := sp.findTriggerLocked(tid); trig != nil {
				if ttp := cleanTopic(trig.Topic); ttp != "" {
					effectiveTopic = ttp
					if trig.Source == "timer" && cleanTopic(e.Topic) == "" {
						e.Topic = ttp
					}
				}
			}
		}
	}
	if effectiveTopic == "" && strings.TrimSpace(reID) == "" && strings.TrimSpace(effReID) == "" {
		if trig := sp.uniquePureTimerTurnTriggerLocked(); trig != nil && trig.Source == "timer" {
			if ttp := cleanTopic(trig.Topic); ttp != "" {
				effectiveTopic = ttp
				if cleanTopic(e.Topic) == "" {
					e.Topic = ttp
				}
			}
		}
	}
	effectiveWorkerLabel := sp.effectiveEntryWorkerLabelLocked(e)
	if effectiveWorkerLabel == "" && resolvedWorker != "" {
		effectiveWorkerLabel = sp.readableWorkerLabelLocked(resolvedWorker)
	}
	if effectiveWorkerLabel == "" {
		if tid := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); tid != "" {
			if trig := sp.findTriggerLocked(tid); trig != nil && trig.Source == "worker" {
				wname := strings.TrimSpace(trig.Ref)
				if wname == "" {
					wname = strings.TrimSpace(trig.From)
				}
				effectiveWorkerLabel = sp.readableWorkerLabelLocked(wname)
			}
		}
	}
	if len(sp.notifyBuf) > 0 && sp.notifyBuf[len(sp.notifyBuf)-1].entryID == e.ID {
		if effectiveTopic != "" {
			sp.notifyBuf[len(sp.notifyBuf)-1].topic = effectiveTopic
		}
		if effectiveWorkerLabel != "" {
			sp.notifyBuf[len(sp.notifyBuf)-1].workerLabel = effectiveWorkerLabel
		}
	}
	if suppressMention {
		e.suppressFeishuMention = true
		if len(sp.notifyBuf) > 0 && sp.notifyBuf[len(sp.notifyBuf)-1].entryID == e.ID {
			sp.notifyBuf[len(sp.notifyBuf)-1].suppressMention = true
		}
	}
	instant := sp.feishu != nil && sp.feishu.ShouldInstantSync(e, reFromFeishu)
	if instant && len(sp.notifyBuf) > 0 && sp.notifyBuf[len(sp.notifyBuf)-1].entryID == e.ID {
		sp.notifyBuf[len(sp.notifyBuf)-1].instantSent = true
	}
	// #t17087: a new option card that duplicates an open card in the same
	// thread auto-supersedes the older one(s) before the snapshot is served.
	supersededIDs := sp.supersedeDuplicatesOnWriteLocked(e)
	var topicSupersededIDs, progressedRecededIDs []string
	if len(opts) > 0 {
		// Same-topic option iteration: when Collie posts a newer --opt card in
		// a named topic after human progression (regular follow-up or a <=5m
		// burst-inverted user turn), upgrade older open/receded --opt cards in
		// that same topic to "superseded" pointing to this new card.
		topicSupersededIDs = sp.supersedeTopicProgressedOptionsLocked(e, now)
	} else {
		// #t23607: once the human follows up in the same named topic and Collie
		// replies substantively without --opt to progress it, older open --opt
		// cards in that same topic recede automatically even past 5 minutes or
		// across interleaved topics (cross-topic cards and pure --check items
		// are never touched).
		progressedRecededIDs = sp.recedeTopicProgressedOptionsLocked(e, now)
	}
	seenURL := sp.seenURL
	eCopy := *e
	if cleanTopic(eCopy.Topic) == "" && effectiveTopic != "" {
		eCopy.Topic = effectiveTopic
	}
	if strings.TrimSpace(eCopy.feishuWorkerLabel) == "" && effectiveWorkerLabel != "" {
		eCopy.feishuWorkerLabel = effectiveWorkerLabel
	}
	wroteTopic := tp != "" || cleanTopic(e.Topic) != ""
	dir := sp.dir
	sp.mu.Unlock()
	if wroteTopic && dir != "" {
		sp.writeMessages()
	}
	if instant && sp.integrations != nil {
		link := sp.resolveJumpLink(seenURL, "")
		go sp.integrations.SendReply(context.Background(), &eCopy, link)
	}
	if (len(supersededIDs) > 0 || len(topicSupersededIDs) > 0 || len(progressedRecededIDs) > 0) && sp.db != nil {
		// Persist the supersession/recede receipts promptly (the 2s flush loop
		// is a backstop).
		sp.flush()
	}
	if sp.integrations != nil {
		if len(supersededIDs) > 0 {
			summary := "相同选项组已被更新的重复提问自动顶替"
			for _, id := range supersededIDs {
				id := id
				go sp.integrations.SyncResolved(context.Background(), id, summary, "")
			}
		}
		if len(topicSupersededIDs) > 0 {
			summary := "已被同话题更新的选项提问自动顶替"
			for _, id := range topicSupersededIDs {
				id := id
				go sp.integrations.SyncResolved(context.Background(), id, summary, "")
			}
		}
	}
	var warn string
	if reWarn != "" {
		warn = reWarn
	} else if workerWarn != "" {
		warn = workerWarn
	} else if strings.TrimSpace(reID) != "" && re == nil {
		warn = "--re " + reID + " is not an event or message I know; the reply went out without it"
	}
	if n := replyLen(text); limit > 0 && n > limit {
		lenWarn := fmt.Sprintf("reply is %d characters; chat replies are usually ≤%d. Fine if the human asked for detail or the result needs a list; otherwise keep the next one shorter", n, limit)
		if warn != "" {
			warn += "; " + lenWarn
		} else {
			warn = lenWarn
		}
	}
	return e, warn
}

// notifyEventImmediate records an actionable system event on thread and,
// whenever Feishu WS fallback delivery is configured, mirrors it immediately
// via OutboundIntegration (bypassing the 20s batch delay and 75s browser-seen
// silence so high-priority events like incoming pal requests still trigger a
// mobile push with <at>). The notice stays in notifyBuf (marked instantSent
// when mirrored) so webhook/legacy-lark channels keep working without
// double-sending to Feishu WS.
func (sp *Super) notifyEventImmediate(thread, text, ref, tone, fallbackBaseURL string) *Entry {
	if sp == nil {
		return nil
	}
	if thread == "" {
		thread = mainThread
	}
	sp.mu.Lock()
	e := sp.addEntryLocked("event", thread, text, ref, tone)
	instant := sp.integrations != nil && sp.feishu != nil && sp.feishu.CanSendFallback()
	if instant && len(sp.notifyBuf) > 0 && sp.notifyBuf[len(sp.notifyBuf)-1].entryID == e.ID {
		sp.notifyBuf[len(sp.notifyBuf)-1].instantSent = true
	}
	seenURL := sp.seenURL
	eCopy := *e
	if cleanTopic(eCopy.Topic) == "" {
		eCopy.Topic = sp.effectiveEntryTopicDisplayLocked(e)
	}
	if strings.TrimSpace(eCopy.feishuWorkerLabel) == "" {
		eCopy.feishuWorkerLabel = sp.effectiveEntryWorkerLabelLocked(e)
	}
	mgr := sp.integrations
	sp.mu.Unlock()
	if instant && mgr != nil {
		link := sp.resolveJumpLink(seenURL, fallbackBaseURL)
		go mgr.SendReply(context.Background(), &eCopy, link)
	}
	return e
}

func (sp *Super) latestEntryIDByRefLocked(ref string) string {
	if ref == "" {
		return ""
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i].Ref == ref {
			return sp.st.Entries[i].ID
		}
	}
	return ""
}

func (sp *Super) threadLocked(id string) *Thread {
	th := sp.st.Threads[id]
	if th == nil {
		th = &Thread{ID: id, Subscribers: []string{}, Triggers: []string{}}
		sp.st.Threads[id] = th
	}
	return th
}

// Ingest puts one trigger in the inbox after the fast-path policy check.
// It returns the trigger (nil when it was a duplicate).
func (sp *Super) Ingest(source, thread, from, text, key, target, ref string) *Trigger {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.ingestLocked(source, thread, from, text, key, target, ref)
}

// IngestIntegration puts an active-integration trigger in the inbox with an
// explicit action override (e.g. "respond") so user-enabled integrations are
// not downgraded by default webhook policies.
func (sp *Super) IngestIntegration(source, thread, from, text, key, target, ref, action string) *Trigger {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	t := sp.ingestLocked(source, thread, from, text, key, target, ref)
	if t == nil {
		return nil
	}
	if action != "" {
		t.Action = action
		if action == "ignore" {
			t.Status = "ignored"
		} else {
			t.Status = "queued"
		}
		sp.changedLocked()
	}
	return t
}

// IngestNotify records a notify-only integration event in the inbox without
// waking Router (status="done") and posts a concise summary to the user stream
// and configured notification channels.
func (sp *Super) IngestNotify(source, thread, from, text, key, ref, summary, tone string) *Trigger {
	return sp.ingestNotify(source, thread, from, text, key, ref, summary, tone, true)
}

// IngestSilentNotify records a lightweight event in the inbox and user stream
// without waking Router and without pushing to Feishu/webhook outboxes (e.g.
// peer ack receipts).
func (sp *Super) IngestSilentNotify(source, thread, from, text, key, ref, summary, tone string) *Trigger {
	return sp.ingestNotify(source, thread, from, text, key, ref, summary, tone, false)
}

func (sp *Super) ingestNotify(source, thread, from, text, key, ref, summary, tone string, pushOutbox bool) *Trigger {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if key != "" {
		for i := len(sp.st.Triggers) - 1; i >= 0 && i > len(sp.st.Triggers)-400; i-- {
			if sp.st.Triggers[i].Key == key {
				return nil
			}
		}
	}
	if thread == "" {
		thread = mainThread
	}
	t := &Trigger{
		ID: sp.st.nextID("t"), Source: source, Thread: thread, From: from, Text: text,
		At: time.Now(), Action: "notify", Status: "done", Key: key, Ref: ref,
	}
	sp.st.Triggers = append(sp.st.Triggers, t)
	th := sp.threadLocked(thread)
	th.LastAt = t.At
	th.Triggers = append(th.Triggers, t.ID)

	sum := strings.TrimSpace(summary)
	if sum == "" {
		sum = clip(oneLine(text), 220)
	}
	if tone == "" {
		tone = "info"
	}
	e := sp.addEntryLocked("event", mainThread, sum, ref, tone)
	t.Entry = e.ID
	if pushOutbox && tone == "info" {
		// addEntryLocked only auto-queues error/blocked events; notify-only
		// summaries should still reach Feishu/webhook outbox when away.
		sp.queueNotifyLocked("event", sum, tone, nil, false)
		if n := len(sp.notifyBuf); n > 0 {
			sp.notifyBuf[n-1].entryID = e.ID
			sp.notifyBuf[n-1].topic = sp.effectiveEntryTopicDisplayLocked(e)
			sp.notifyBuf[n-1].workerLabel = sp.effectiveEntryWorkerLabelLocked(e)
		}
	}
	sp.changedLocked()
	return t
}

// IngestPeerNote records a sanitized, visible notify-mode pal message directly
// in the main conversation without waking Router (0 tokens), queuing only a
// quiet plain-text summary for away Feishu/webhook batches (no <at> mention).
func (sp *Super) IngestPeerNote(source, thread, from, triggerText, key, ref, noteMarkdown, notifySummary string) *Trigger {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if key != "" {
		for i := len(sp.st.Triggers) - 1; i >= 0 && i > len(sp.st.Triggers)-400; i-- {
			if sp.st.Triggers[i].Key == key {
				return nil
			}
		}
	}
	if thread == "" {
		thread = mainThread
	}
	now := time.Now()
	t := &Trigger{
		ID: sp.st.nextID("t"), Source: source, Thread: thread, From: from, Text: triggerText,
		At: now, Action: "notify", Status: "done", Key: key, Ref: ref,
	}
	sp.st.Triggers = append(sp.st.Triggers, t)
	th := sp.threadLocked(thread)
	th.LastAt = now
	th.Triggers = append(th.Triggers, t.ID)

	e := &Entry{
		ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread,
		Text: noteMarkdown, At: now, Ref: ref, Tone: "peer-note",
	}
	sp.st.Entries = append(sp.st.Entries, e)
	t.Entry = e.ID

	sum := strings.TrimSpace(notifySummary)
	if sum == "" {
		sum = clip(oneLine(stripPeerNoteMarkup(noteMarkdown)), 220)
	}
	sp.queueNotifyLocked("event", sum, "info", nil, false)
	if n := len(sp.notifyBuf); n > 0 {
		sp.notifyBuf[n-1].entryID = e.ID
	}
	sp.changedLocked()
	return t
}

func (sp *Super) peerReplyMetaLocked(reID string, re *Quote) (peerRef string, suppressMention bool) {
	if tid := strings.TrimPrefix(strings.TrimSpace(reID), "#"); tid != "" {
		if trig := sp.findTriggerLocked(tid); trig != nil && strings.HasPrefix(trig.Source, "peer:") {
			if strings.HasPrefix(trig.Thread, "peer:") {
				peerRef = trig.Thread
			}
			if peerTriggerKind(trig) == "fyi" {
				suppressMention = true
			}
			return peerRef, suppressMention
		}
	}
	if re != nil && re.Entry != "" {
		if refEntry := sp.findEntryLocked(re.Entry); refEntry != nil && strings.HasPrefix(refEntry.Ref, "peer:") {
			peerRef = refEntry.Ref
			for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
				trig := sp.st.Triggers[i]
				if trig.Entry == refEntry.ID && strings.HasPrefix(trig.Source, "peer:") {
					if peerTriggerKind(trig) == "fyi" {
						suppressMention = true
					}
					return peerRef, suppressMention
				}
			}
			if refEntry.Role == "event" {
				header, _, _ := strings.Cut(refEntry.Text, "：")
				if strings.HasSuffix(header, "发来知会") || strings.Contains(header, "发来知会（#") {
					suppressMention = true
				}
			}
		}
	}
	return peerRef, suppressMention
}

func (sp *Super) isPeerFYIEntry(entryID string) bool {
	if sp == nil || strings.TrimSpace(entryID) == "" {
		return false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	_, suppress := sp.peerReplyMetaLocked("", &Quote{Entry: entryID})
	return suppress
}

func (sp *Super) ingestLocked(source, thread, from, text, key, target, ref string) *Trigger {
	text = strings.ToValidUTF8(text, "\ufffd")
	if key != "" {
		for i := len(sp.st.Triggers) - 1; i >= 0 && i > len(sp.st.Triggers)-400; i-- {
			if sp.st.Triggers[i].Key == key {
				return nil
			}
		}
	}
	if thread == "" {
		thread = mainThread
	}
	pol := sp.st.policyFor(source)
	action := pol.Action
	if len(pol.Allow) > 0 && !contains(pol.Allow, from) {
		action = "ignore"
	}
	topic := ""
	if target == "" {
		topic = sp.workerEventTopicLocked(source, from, ref)
	}
	entry := ""
	if source == "chat" {
		entry = ref
	}
	t := &Trigger{
		ID: sp.st.nextID("t"), Source: source, Thread: thread, From: from, Topic: topic, Text: text,
		At: sp.now(), Action: action, Status: "queued", Key: key, Ref: ref, Entry: entry,
	}
	if action == "ignore" {
		t.Status = "ignored"
	} else if target != "" {
		t.Targets = []string{target}
	}
	sp.st.Triggers = append(sp.st.Triggers, t)
	th := sp.threadLocked(thread)
	th.LastAt = t.At
	th.Triggers = append(th.Triggers, t.ID)
	if t.Status == "queued" && (len(t.Targets) == 0 || slices.Contains(t.Targets, routerName)) && t.Source != "chat" {
		sp.scheduleRouterDebounceWakeLocked(routerDebounceBackground, t.At)
	}
	sp.changedLocked()
	return t
}

// ingestWorkerEventLocked queues a worker trigger and records the hidden
// timeline row it stands for, linking t.Entry back to that row. Without this
// link, --re dereferencing cannot tell that a trigger represents an invisible
// chatter/error/exit row once the worker also has a visible spawn row.
func (sp *Super) ingestWorkerEventLocked(thread, name, text, entryText, tone string) *Trigger {
	t := sp.ingestLocked("worker", thread, name, text, "", "", name)
	e := sp.addEntryLocked("event", thread, entryText, name, tone)
	if t != nil && e != nil {
		t.Entry = e.ID
	}
	return t
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (sp *Super) findEntryLocked(eid string) *Entry {
	if eid == "" {
		return nil
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if e := sp.st.Entries[i]; e.ID == eid {
			return e
		}
	}
	if sp.db != nil {
		var raw string
		var e Entry
		if sp.db.QueryRow(`SELECT data FROM entries WHERE id = ?`, eid).Scan(&raw) == nil &&
			json.Unmarshal([]byte(raw), &e) == nil {
			return &e
		}
	}
	return nil
}

func (sp *Super) findTriggerLocked(tid string) *Trigger {
	if tid == "" {
		return nil
	}
	if t := sp.st.trigger(tid); t != nil {
		return t
	}
	if sp.db != nil {
		var raw string
		var t Trigger
		if sp.db.QueryRow(`SELECT data FROM triggers WHERE id = ?`, tid).Scan(&raw) == nil &&
			json.Unmarshal([]byte(raw), &t) == nil {
			return &t
		}
	}
	return nil
}

func (sp *Super) cliBin() string {
	if sp != nil && strings.TrimSpace(sp.bin) != "" {
		return sp.bin
	}
	return "collie"
}

func (sp *Super) isLocalMachine(machine string) bool {
	m := strings.TrimSpace(machine)
	if m == "" || m == "hub" {
		return true
	}
	if sp != nil && sp.s != nil && sp.s.herdr != nil {
		if mc, err := sp.s.herdr.machine(m); err == nil {
			return mc.Local
		}
	}
	return false
}

func (sp *Super) binForTarget(target string) string {
	if sp == nil || target == "" || target == routerName {
		return sp.cliBin()
	}
	sp.mu.Lock()
	var machine string
	if sp.st != nil {
		if w := sp.st.Workers[target]; w != nil {
			machine = w.Machine
		}
	}
	sp.mu.Unlock()
	if machine != "" && sp.s != nil && sp.s.herdr != nil {
		if m, err := sp.s.herdr.machine(machine); err == nil && !m.Local {
			return orStr(strings.TrimSpace(m.Bin), "collie")
		}
	}
	return sp.cliBin()
}

// stableBin returns a path to this binary that agents can keep calling. A
// `go run` build lives in a temp dir that vanishes on restart, so in that case
// copy the executable to ~/.collie/bin/collie and hand out that path instead.
func stableBin(exe, dir string) string {
	if !strings.Contains(exe, "go-build") {
		return exe
	}
	dst := filepath.Join(dir, "bin", "collie")
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return exe
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		return exe
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		return exe
	}
	if err := os.Rename(tmp, dst); err != nil {
		return exe
	}
	return dst
}

func (sp *Super) settings() Settings {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.st.Settings
}

// ---------------------------------------------------------------- narrow cross-file accessors

func (sp *Super) dataDir() string {
	if sp == nil {
		return ""
	}
	return sp.dir
}

func (sp *Super) executableBin() string {
	if sp == nil {
		return ""
	}
	return sp.bin
}

func (sp *Super) hasDB() bool {
	return sp != nil && sp.db != nil
}

func (sp *Super) loadKV(key string) (string, bool) {
	if sp == nil || sp.db == nil || key == "" {
		return "", false
	}
	var raw string
	if err := sp.db.QueryRow(`SELECT v FROM kv WHERE k = ?`, key).Scan(&raw); err != nil {
		return "", false
	}
	return raw, true
}

func (sp *Super) saveKV(key, val string) error {
	if sp == nil || sp.db == nil {
		return fmt.Errorf("kv store unavailable")
	}
	_, err := sp.db.Exec(
		`INSERT INTO kv(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`,
		key, val,
	)
	return err
}

func (sp *Super) peerManager() *PeerManager {
	if sp == nil {
		return nil
	}
	return sp.peers
}

func (sp *Super) localPlugins() *LocalPluginManager {
	if sp == nil {
		return nil
	}
	return sp.plugins
}

func (sp *Super) secretStore() *SecretStore {
	if sp == nil {
		return nil
	}
	return sp.secrets
}

func (sp *Super) redactSecret(s string) string {
	if sp == nil || sp.secrets == nil {
		return s
	}
	return sp.secrets.Redact(s)
}

func (sp *Super) memoryGeneration() uint64 {
	if sp == nil {
		return 0
	}
	return sp.memGen.Load()
}

func (sp *Super) markChanged() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	sp.changedLocked()
	sp.mu.Unlock()
}

func (sp *Super) workerMatchesGenerationLocked(name string, old *Worker, createdAt time.Time) (*Worker, bool) {
	if sp == nil || sp.st == nil || name == "" || old == nil {
		return nil, false
	}
	cur := sp.st.Workers[name]
	if cur == nil || cur != old || !cur.CreatedAt.Equal(createdAt) {
		return nil, false
	}
	return cur, true
}

func (sp *Super) workerMatchesGeneration(name string, old *Worker, createdAt time.Time) bool {
	if sp == nil || name == "" || old == nil {
		return false
	}
	sp.mu.Lock()
	_, ok := sp.workerMatchesGenerationLocked(name, old, createdAt)
	sp.mu.Unlock()
	return ok
}

func (sp *Super) feishuOwnerDisplayName() (string, bool) {
	if sp == nil || sp.feishu == nil {
		return "", false
	}
	return sp.feishu.ownerDisplayName(), true
}

func (sp *Super) effectiveRouterKind() string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.effectiveRouterSettingsLocked().RouterKind
}

func (sp *Super) defaultWebPlugin() string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(sp.st.Settings.DefaultWebPlugin))
}

func (sp *Super) engineOverride(canonKind string) (EngineLaunchOverride, bool) {
	if sp == nil {
		return EngineLaunchOverride{}, false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return EngineLaunchOverride{}, false
	}
	raw, exists := sp.st.Settings.EngineOverrides[canonKind]
	if !exists || strings.TrimSpace(raw.Command) == "" {
		return EngineLaunchOverride{}, false
	}
	return EngineLaunchOverride{
		Command:           raw.Command,
		Args:              slices.Clone(raw.Args),
		Env:               cloneStringMap(raw.Env),
		DetectAs:          raw.DetectAs,
		QuotaKind:         raw.QuotaKind,
		ContextWindow:     raw.ContextWindow,
		AutoCompactWindow: raw.AutoCompactWindow,
		CacheTTL:          raw.CacheTTL,
	}, true
}

func (sp *Super) activeThreadSubscribers(thread string) []string {
	if sp == nil || thread == "" {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return nil
	}
	th := sp.st.Threads[thread]
	if th == nil || len(th.Subscribers) == 0 {
		return nil
	}
	var active []string
	for _, sub := range th.Subscribers {
		if w := sp.st.Workers[sub]; w != nil && !w.Ended {
			active = append(active, sub)
		}
	}
	return active
}

type workerStateSnap struct {
	lastReadEntryID string
	labelByPane     map[string]string
	labelByName     map[string]string
	createdByPane   map[string]time.Time
	createdByName   map[string]time.Time
	errByPane       map[string]workerStatusOverlay
	errByName       map[string]workerStatusOverlay
	silencedByPane  map[string]bool
	silencedByName  map[string]bool
	activeByPane    map[string]activeWorkerPaneInfo
	activeByName    map[string]activeWorkerPaneInfo
}

// workerStateSnapshot captures all active worker overlays and the persisted
// read cursor needed by Server.stateFromSnapshot under a single sp.mu lock.
func (sp *Super) workerStateSnapshot(pollNow time.Time) workerStateSnap {
	if sp == nil {
		return workerStateSnap{}
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return workerStateSnap{}
	}
	snap := workerStateSnap{
		lastReadEntryID: sp.st.LastReadEntryID,
	}
	if len(sp.st.Workers) == 0 {
		return snap
	}
	snap.silencedByPane, snap.silencedByName = sp.workerBlockedSilencedSetLocked(pollNow)
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended {
			continue
		}
		if lbl := cleanWorkerLabel(w.Label); lbl != "" {
			if w.PaneID != "" {
				if snap.labelByPane == nil {
					snap.labelByPane = map[string]string{}
				}
				snap.labelByPane[w.PaneID] = lbl
			}
			if w.Name != "" {
				if snap.labelByName == nil {
					snap.labelByName = map[string]string{}
				}
				snap.labelByName[w.Name] = lbl
			}
		}
		if !w.CreatedAt.IsZero() {
			if w.PaneID != "" {
				if snap.createdByPane == nil {
					snap.createdByPane = map[string]time.Time{}
				}
				snap.createdByPane[w.PaneID] = w.CreatedAt
			}
			if w.Name != "" {
				if snap.createdByName == nil {
					snap.createdByName = map[string]time.Time{}
				}
				snap.createdByName[w.Name] = w.CreatedAt
			}
		}
		if w.Status == "error" || w.Status == "retrying" {
			staleMark, hasStale := sp.workerStaleWorking[w.Name]
			overrideWorking := hasStale && (staleMark.paneID == "" || w.PaneID == "" || staleMark.paneID == w.PaneID)
			ov := workerStatusOverlay{
				Status:          w.Status,
				LastError:       w.LastError,
				RetryCount:      w.RetryCount,
				OverrideWorking: overrideWorking,
			}
			if w.PaneID != "" {
				if snap.errByPane == nil {
					snap.errByPane = map[string]workerStatusOverlay{}
				}
				snap.errByPane[w.PaneID] = ov
			}
			if w.Name != "" {
				if snap.errByName == nil {
					snap.errByName = map[string]workerStatusOverlay{}
				}
				snap.errByName[w.Name] = ov
			}
		}
		k := strings.TrimSpace(w.Kind)
		if k != "" && !strings.EqualFold(k, "shell") {
			st := strings.TrimSpace(w.Status)
			if st == "" || st == "shell" {
				st = "starting"
			}
			model, effort, run := resolveWorkerEffectiveRun(w)
			info := activeWorkerPaneInfo{
				Name:   w.Name,
				Kind:   k,
				Status: st,
				Model:  model,
				Effort: effort,
				Run:    run,
			}
			if w.Name != "" {
				if snap.activeByName == nil {
					snap.activeByName = map[string]activeWorkerPaneInfo{}
				}
				snap.activeByName[w.Name] = info
			}
			if w.PaneID != "" {
				if snap.activeByPane == nil {
					snap.activeByPane = map[string]activeWorkerPaneInfo{}
				}
				snap.activeByPane[w.PaneID] = info
				if w.Machine == "" {
					if local, _ := split(w.PaneID); local != "" && local != w.PaneID {
						snap.activeByPane[local] = info
					}
				}
			}
		}
	}
	return snap
}

func (sp *Super) notebookSnapshot(now time.Time) (entries []*Entry, pending []PendingItem, workers []*Worker, timers []*Timer, pinnedTopics []string, memDir string) {
	if sp == nil {
		return nil, nil, nil, nil, []string{}, ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st != nil {
		entries = append([]*Entry(nil), sp.st.Entries...)
		pending = sp.pendingLocked(now)
		workers = make([]*Worker, 0, len(sp.st.Workers))
		for _, wk := range sp.st.Workers {
			cp := *wk
			workers = append(workers, &cp)
		}
		timers = sortedTimers(sp.st.Timers)
		pinnedTopics = sp.pinnedTopicsLocked()
	} else {
		pinnedTopics = []string{}
	}
	memDir = sp.memDir()
	return entries, pending, workers, timers, pinnedTopics, memDir
}
