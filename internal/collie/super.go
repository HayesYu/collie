package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Super is Collie's super-agent: one resident Router session (the herdr agent
// named "collie") that talks to the human and dispatches work, plus isolated
// Worker sessions (other herdr agents) that do it. Everything that reaches the
// system is a Trigger in a durable inbox; Collie filters, routes, batches and
// delivers triggers whenever the target session is free.
type Super struct {
	s   *Server
	db  *sql.DB
	bin string
	dir string // ~/.config/collie

	mu            sync.Mutex
	memIOMu       sync.Mutex
	memMetaMu     sync.Mutex
	memMeta       map[string]memMetaEntry
	memGen        atomic.Uint64
	st            *State
	saved         *flushCache
	dirty         bool
	deletedTimers []string
	subs          map[chan struct{}]bool

	routerLaunching        bool
	rereadTrig             *Trigger // the pending "re-read ROUTER.md", if any
	routerLaunchAt         time.Time
	routerFresh            bool
	routerWasAlive         bool                    // router was observed alive; guides immediate recovery after herdr restart
	herdrWasDown           bool                    // local herdr was unreachable on a prior tick
	routerAskedAt          time.Time               // last delivery to the router not yet followed by a reply or check
	routerAskedChat        bool                    // whether the active router turn includes a human chat trigger
	routerTurnTriggers     []string                // trigger IDs delivered to the router in the active/latest turn
	routerTurnDeliverAfter map[string]int64        // trigger ID → max Entry idNum right before prompt delivery (immune to st.Entries head trimming)
	routerSilentAckSeq     uint64                  // monotonic counter for live silent-ack flashes
	routerSilentAck        *routerSilentAckState   // ephemeral silent-ack signal emitted when a human chat turn finishes cleanly without a reply
	routerPendingAck       []pendingRouterDelivery // post-delivery consumption verification queue for the router
	routerAckSeq           uint64                  // monotonic id generator for pendingRouterDelivery entries
	routerAckDelay         time.Duration           // optional test override for router post-delivery ack delay
	routerRetries          int                     // turns in a row that ended on a retryable error
	routerRetryGen         uint64                  // monotonic token guarding scheduled router retry timers
	routerRetryTimer       *time.Timer             // pending automatic retry timer for the router
	routerRetrying         bool                    // true while waiting on a silent automatic router retry
	routerRetryWasChat     bool                    // whether the turn being retried was a human chat turn
	routerRetryNextAt      time.Time               // scheduled fire time of the active router retry timer
	routerRetryWaits       []time.Duration         // optional test override for router server-backoff waits
	routerQuickRetryWaits  []time.Duration         // optional test override for router quick-retry waits
	routerRegionRetryWaits []time.Duration         // optional test override for router region-restricted retry waits
	routerLastPrompts      []string                // recent prompts delivered to router (for auth-wall self-trigger exclusion)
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
	quotaModelProbe       func(ctx context.Context, canonKind string) *ModelInfo
	routerNudged          bool // the watchdog interrupted this turn once already
	routerUsage           ctxUsage
	// The model and effort the running router was launched with (unknown after a hub restart).
	routerRun                  *[2]string
	routerLaunch               *routerLaunchConfig
	routerCanonical            *routerCanonicalState
	routerCanonicalLoaded      bool
	routerWindowProbe          *routerWindowProbeCache
	handover                   *handover            // set while the router writes its memory before a fresh session
	pendingHandoverRetryAfter  time.Time            // backoff gate before retrying auto-handover for pending router config
	dream                      *dreamRun            // set while Collie sleeps and a dream session tidies its memory
	activeDreamPending         bool                 // persisted active_dream marker waiting for restart cleanup
	dreamRetryAfter            time.Time            // backoff gate before retrying a deferred nightly dream
	dreamNightlyRetries        int                  // deferred nightly dream attempts used today
	dreamRetryDay              string               // local YYYY-MM-DD for dreamNightlyRetries
	routerWorkingSince         time.Time            // when router was first seen continuously "working"
	routerWorkingPane          string               // pane id tied to routerWorkingSince
	routerIdleScreen           screenMark           // static idle-looking screen observed while router reports "working"
	routerIdleCheckedAt        time.Time            // throttle pane.read checks during stale-working detection
	routerStaleWorking         bool                 // router is verified idle despite herdr reporting "working"
	nowFn                      func() time.Time     // optional deterministic test clock (defaults to time.Now)
	routerIdleSince            time.Time            // when alive router entered continuous idle/done state (Prompt Cache TTL)
	routerBaselineTokens       int                  // first non-zero context usage observed in a freshly started router session (0 when adopted/unsampled)
	routerBaselineKey          string               // session or pane identity bound to routerBaselineTokens
	routerBaselineArmed        bool                 // true after Hub launches/rotates a fresh router session until its first non-zero usage is sampled
	routerPrevUnflushed        *routerUnflushedPrev // one-shot pointer to the session rotated lightly without a memory flush
	routerDebounceDisabled     bool                 // optional test override to bypass router delivery debounce
	webTypingUntil             time.Time            // deadline until which Web UI reports active typing/upload
	routerWakeCh               chan struct{}        // non-blocking wake signal for Run() on immediate/debounce-due delivery
	routerDebounceTimer        *time.Timer          // one-shot wake timer aligned to the next router debounce deadline
	routerDebounceDueAt        time.Time            // scheduled fire time of routerDebounceTimer
	routineDates               map[string]string    // official routine kind → last evaluated local YYYY-MM-DD
	proactiveState             *routineState        // cached multi-run daytime state for proactive_checkin
	hubUpdating                bool                 // set while Hub self-update has reserved an idle restart window
	hubRestartWaiters          int                  // count of Hub self-update restart paths currently waiting for an active dream to finish
	lastTrust                  map[string]time.Time // pane → when its trust dialog was last answered
	lastAnswer                 map[string]time.Time // pane → when a dialog there was just answered
	bypassVerified             map[string]bool      // pane → live process argv verified to have bypass/model flags
	bypassRelaunchAt           map[string]time.Time // target (router or worker name) → last bypass self-heal relaunch
	bypassRelaunching          map[string]bool      // worker name → in-flight lossless bypass relaunch (shields missing-pane check)
	routerNeedsBypassRelaunch  bool                 // router pane missing bypass/model flags; heal once idle
	routerBypassPane           string               // pane ID tied to routerNeedsBypassRelaunch
	routerBypassSession        string               // session ID tied to routerNeedsBypassRelaunch
	workerNeedsBypassRelaunch  map[string]bool      // worker name → pane missing bypass flags; heal once idle
	routerDelivering           map[string]bool      // trigger IDs currently mid-flight in deliverWithLive for router
	lastScreen                 map[string]screenMark
	workerWatchdog             map[string]workerWatchdogState // worker → exponential stall-reminder backoff per working turn
	transcriptsMu              sync.Mutex
	transcripts                map[string]*transcript
	msgWriteMu                 sync.Mutex
	taskIndexWriteMu           sync.Mutex
	approvalTokens             map[string]*approvalToken
	approvalLoaded             bool
	noAgent                    map[string]time.Time             // worker → since when its pane has had no agent in it
	workerReadyAt              map[string]time.Time             // worker → when startAgent finished and left "starting"
	workerSeenLive             map[string]bool                  // worker → observed alive in at least one live snapshot
	workerMissed               map[string]int                   // worker → consecutive ticks absent from live snapshot
	workerRetryWaits           []time.Duration                  // optional test override for worker API error retry backoff
	workerRegionRetryWaits     []time.Duration                  // optional test override for worker region-restricted 400 retry backoff
	workerFastSettleDelay      time.Duration                    // optional test override for fast-settle detection delay
	workerBgRecheckInterval    time.Duration                    // optional test override for waiting-worker background recheck interval
	workerAckDelay             time.Duration                    // optional test override for post-delivery consumption check delay
	workerFlushGrace           time.Duration                    // optional test override for transcript flush grace re-check
	bypassBlockedGraceOverride time.Duration                    // optional test override for bypass-mode worker blocked silence window
	authWallConfirmDelay       time.Duration                    // optional test override for double-tick auth-wall re-scan confirmation (default 2.5s; <0 disables)
	authWallPending            map[string]authWallPendingHit    // target ("collie" or worker name) → first-seen unconfirmed auth-wall candidate
	workerLastPrompts          map[string][]string              // worker name → recent prompts delivered (for auth-wall self-trigger exclusion)
	workerBlockedAt            map[string]time.Time             // worker → when current blocked dialog was first seen
	workerBlockedSurfaced      map[string]bool                  // worker → whether current blocked dialog has surfaced to the human
	workerBlockedActivity      map[string]workerBlockedActivity // worker → screen/revision activity baseline while blocked
	workerRetryGen             map[string]uint64                // worker → monotonic retry generation token
	workerRetryTimers          map[string]*time.Timer           // worker → active backoff retry timer
	workerRetryInFlight        map[string]bool                  // worker → retry prompt delivery in progress / just sent
	workerRetrySentAt          map[string]time.Time             // worker → when the latest retry prompt was delivered
	workerTurnAt               map[string]time.Time             // worker → when the current turn started
	workerPromptAt             map[string]time.Time             // worker → when a prompt was delivered, awaiting work/settle
	workerBgCheckAt            map[string]time.Time             // worker → when its background-task footer was last checked while waiting
	workerBaseline             map[string]workerTurnBaseline    // worker → watermark before current turn (blocks stale resume replay)
	workerPendingAck           map[string]pendingWorkerDelivery // worker → post-delivery consumption verification state
	entryCache                 map[string]*Entry                // older later/pending entries resolved from SQLite
	sayDedup                   map[string]sayReceipt            // client_msg_id → recent /api/super/say receipt
	notifyBuf                  []notice
	notifyAt                   time.Time
	seenAt                     time.Time // when a page of Collie was last open in front of you
	seenURL                    string    // where that page was, for the link in a notification

	secrets       *SecretStore
	integrations  *IntegrationManager
	feishu        *FeishuAdapter
	feishuOnboard *feishuOnboarder
	peers         *PeerManager
	plugins       *LocalPluginManager
	gc            workerGCState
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

const (
	defaultAuthWallConfirmDelay = 2500 * time.Millisecond
	authWallPendingStaleWindow  = 15 * time.Second
	maxTrackedPromptsPerTarget  = 4
)

type authWallPendingHit struct {
	paneID  string
	rule    string
	firstAt time.Time
	lastAt  time.Time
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

// confirmAuthWall enforces a short re-scan confirmation window (default 2.5s)
// on live running sessions before stopping a router or worker, so transient
// tool/search output that scrolls off within a tick never triggers a false kill
// while genuine interactive sign-in screens stay pinned and confirm promptly.
func (sp *Super) confirmAuthWall(targetKey, paneID string, wall cliAuthWall, now time.Time) bool {
	if sp == nil {
		return true
	}
	delay := sp.authWallConfirmDelay
	if delay < 0 {
		return true
	}
	if delay == 0 {
		delay = defaultAuthWallConfirmDelay
	}
	rule := firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason))
	sp.mu.Lock()
	if sp.authWallPending == nil {
		sp.authWallPending = map[string]authWallPendingHit{}
	}
	prev, ok := sp.authWallPending[targetKey]
	if !ok || prev.paneID != paneID || prev.rule != rule || now.Sub(prev.lastAt) > authWallPendingStaleWindow {
		sp.authWallPending[targetKey] = authWallPendingHit{
			paneID:  paneID,
			rule:    rule,
			firstAt: now,
			lastAt:  now,
		}
		sp.mu.Unlock()
		log.Printf("auth-wall candidate on %s (pane=%s rule=%s); awaiting %.1fs re-scan confirmation", targetKey, paneID, rule, delay.Seconds())
		return false
	}
	if now.Sub(prev.firstAt) < delay {
		prev.lastAt = now
		sp.authWallPending[targetKey] = prev
		sp.mu.Unlock()
		return false
	}
	delete(sp.authWallPending, targetKey)
	sp.mu.Unlock()
	return true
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
		subs:                  map[chan struct{}]bool{},
		lastScreen:            map[string]screenMark{},
		workerWatchdog:        map[string]workerWatchdogState{},
		routerWakeCh:          make(chan struct{}, 1),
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
		sayDedup:              map[string]sayReceipt{},
		gc:                    workerGCState{startedAt: time.Now()},
	}
	db, err := openDB(filepath.Join(dir, "herd.db")) // ~/.collie/collie.db belongs to another app
	if err != nil {
		return nil, err
	}
	sp.db = db
	if sp.st, err = initState(db, s.home, func(home string) Settings { return detectInitialSettingsFn(s, home) }); err != nil {
		return nil, err
	}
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
		sp.changed()
		sp.mu.Unlock()
	})
	// #t17087: collapse duplicate open option groups already in the loaded
	// state (stacks accumulated before this feature or cards written through
	// direct entry paths) so the first snapshot after upgrade is clean.
	sp.mu.Lock()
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
	return sp, nil
}

// ---------------------------------------------------------------- state plumbing

func (sp *Super) changed() {
	sp.dirty = true
	sp.broadcastSSELocked()
}

// broadcastSSELocked wakes live /api/super/events SSE subscribers for ephemeral
// UI-only state updates (such as router micro-status) without dirtying persisted
// SQLite state or emitting chat/Feishu notifications.
func (sp *Super) broadcastSSELocked() {
	for ch := range sp.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (sp *Super) subscribe() (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	sp.mu.Lock()
	sp.subs[ch] = true
	sp.mu.Unlock()
	return ch, func() { sp.mu.Lock(); delete(sp.subs, ch); sp.mu.Unlock() }
}

func (sp *Super) flush() {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if !sp.dirty {
		return
	}
	if sp.saved == nil {
		sp.saved = newFlushCache()
	}
	if err := saveStateCached(sp.db, sp.st, sp.deletedTimers, sp.saved); err != nil {
		log.Printf("save state: %v", err)
		return
	}
	sp.st.trim() // history beyond the working set stays in SQLite
	sp.saved.prune(sp.st)
	sp.dirty, sp.deletedTimers = false, nil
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
	sp.changed()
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
	sp.changed()
	return e
}

const (
	maxReplyOptions     = 6
	maxReplyOptionRunes = 240
	maxReplyFiles       = 12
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
	isReversible := len(reversible) > 0 && reversible[0]
	text = strings.TrimSpace(text)
	if thread == "" {
		thread = mainThread
	}
	opts := cleanOptions(options)
	fs := cleanFiles(files)
	sm := cleanSourceMeta(src)
	tp := cleanTopic(topic)
	sp.mu.Lock()
	now := time.Now()
	limit := sp.st.Settings.ReplyChars
	re, effReID, reWarn := sp.resolveReplyQuoteLocked(reID, tp)
	if re == nil && strings.TrimSpace(reID) == "" && sm.URL == "" && normalizeThreadID(thread) == mainThread {
		re = sp.autoExternalSourceQuoteLocked(now, tp)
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
	sp.routerErr = nil
	sp.routerRetries = 0
	sp.routerSilentAck = nil
	if re != nil && strings.TrimSpace(re.Entry) != "" {
		if ref := sp.findEntryLocked(strings.TrimSpace(re.Entry)); ref != nil && ref.SilentAck {
			ref.SilentAck = false
			sp.persistEntryMutationLocked(ref)
		}
	}
	sp.cancelRouterRetryLocked()
	sp.clearBlockedTriggersLocked()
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
				}
			}
		}
	}
	effectiveWorkerLabel := sp.effectiveEntryWorkerLabelLocked(e)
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
	// #t23607: once the human follows up in the same named topic and Collie
	// replies substantively to progress it, older open --opt cards in that
	// same topic recede automatically even past 5 minutes or across interleaved
	// topics (cross-topic cards and pure --check items are never touched).
	progressedRecededIDs := sp.recedeTopicProgressedOptionsLocked(e, now)
	seenURL := sp.seenURL
	eCopy := *e
	if cleanTopic(eCopy.Topic) == "" && effectiveTopic != "" {
		eCopy.Topic = effectiveTopic
	}
	if strings.TrimSpace(eCopy.feishuWorkerLabel) == "" && effectiveWorkerLabel != "" {
		eCopy.feishuWorkerLabel = effectiveWorkerLabel
	}
	dir := sp.dir
	sp.mu.Unlock()
	if tp != "" && dir != "" {
		sp.writeMessages()
	}
	if instant && sp.integrations != nil {
		link := sp.resolveJumpLink(seenURL, "")
		go sp.integrations.SendReply(context.Background(), &eCopy, link)
	}
	if (len(supersededIDs) > 0 || len(progressedRecededIDs) > 0) && sp.db != nil {
		// Persist the supersession/recede receipts promptly (the 2s flush loop
		// is a backstop).
		sp.flush()
	}
	if len(supersededIDs) > 0 && sp.integrations != nil {
		summary := "相同选项组已被更新的重复提问自动顶替"
		for _, id := range supersededIDs {
			id := id
			go sp.integrations.SyncResolved(context.Background(), id, summary, "")
		}
	}
	var warn string
	if reWarn != "" {
		warn = reWarn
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
		sp.changed()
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
	sp.changed()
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
	sp.changed()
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
	sp.changed()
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
