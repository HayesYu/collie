package collie

import (
	"bytes"
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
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

	routerLaunching    bool
	rereadTrig         *Trigger // the pending "re-read ROUTER.md", if any
	routerLaunchAt     time.Time
	routerFresh        bool
	routerWasAlive     bool      // router was observed alive; guides immediate recovery after herdr restart
	herdrWasDown       bool      // local herdr was unreachable on a prior tick
	routerAskedAt      time.Time // last delivery to the router not yet followed by a reply or check
	routerAskedChat    bool      // whether the active router turn includes a human chat trigger
	routerTurnTriggers []string  // trigger IDs delivered to the router in the active/latest turn
	routerRetries      int       // turns in a row that ended on an API error, each retried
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
	handover                   *handover            // set while the router writes its memory before a fresh session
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
	routerActivity             string               // ephemeral semantic micro-status code while working on a chat turn
	routerActivityChangedAt    time.Time            // when routerActivity last changed (2s hold/debounce)
	routerActivityHold         time.Duration        // optional test override for routerActivityDebounce
	routineDates               map[string]string    // official routine kind → last evaluated local YYYY-MM-DD
	hubUpdating                bool                 // set while Hub self-update has reserved an idle restart window
	lastTrust                  map[string]time.Time // pane → when its trust dialog was last answered
	lastAnswer                 map[string]time.Time // pane → when a dialog there was just answered
	lastScreen                 map[string]screenMark
	transcriptsMu              sync.Mutex
	transcripts                map[string]*transcript
	msgWriteMu                 sync.Mutex
	noAgent                    map[string]time.Time             // worker → since when its pane has had no agent in it
	workerReadyAt              map[string]time.Time             // worker → when startAgent finished and left "starting"
	workerSeenLive             map[string]bool                  // worker → observed alive in at least one live snapshot
	workerMissed               map[string]int                   // worker → consecutive ticks absent from live snapshot
	workerRetryWaits           []time.Duration                  // optional test override for worker API error retry backoff
	workerFastSettleDelay      time.Duration                    // optional test override for fast-settle detection delay
	workerBgRecheckInterval    time.Duration                    // optional test override for waiting-worker background recheck interval
	workerAckDelay             time.Duration                    // optional test override for post-delivery consumption check delay
	workerFlushGrace           time.Duration                    // optional test override for transcript flush grace re-check
	bypassBlockedGraceOverride time.Duration                    // optional test override for bypass-mode worker blocked silence window
	workerBlockedAt            map[string]time.Time             // worker → when current blocked dialog was first seen
	workerBlockedSurfaced      map[string]bool                  // worker → whether current blocked dialog has surfaced to the human
	workerRetryGen             map[string]uint64                // worker → monotonic retry generation token
	workerRetryTimers          map[string]*time.Timer           // worker → active backoff retry timer
	workerRetryInFlight        map[string]bool                  // worker → retry prompt delivery in progress / just sent
	workerRetrySentAt          map[string]time.Time             // worker → when the latest retry prompt was delivered
	workerTurnAt               map[string]time.Time             // worker → when the current turn started
	workerPromptAt             map[string]time.Time             // worker → when a prompt was delivered, awaiting work/settle
	workerBgCheckAt            map[string]time.Time             // worker → when its background-task footer was last checked while waiting
	workerBaseline             map[string]workerTurnBaseline    // worker → watermark before current turn (blocks stale resume replay)
	workerPendingAck           map[string]pendingWorkerDelivery // worker → post-delivery consumption verification state
	pinnedCache                map[string]*Entry                // older pinned entries resolved from SQLite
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
}

// markWorkerBlockedLocked records a worker's active blocked dialog timestamp
// and returns true once when it should surface to the human (immediately when
// AskPermissions is enabled, or after bypassBlockedGrace in bypass mode).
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
	if askPermissions || now.Sub(sp.workerBlockedAt[name]) >= sp.bypassBlockedGrace() {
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
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil || sp.st.Settings.AskPermissions {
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
		if at := sp.workerBlockedAt[w.Name]; !at.IsZero() && now.Sub(at) >= grace {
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
		subs:                map[chan struct{}]bool{},
		lastScreen:          map[string]screenMark{},
		transcripts:         map[string]*transcript{},
		noAgent:             map[string]time.Time{},
		workerReadyAt:       map[string]time.Time{},
		workerSeenLive:      map[string]bool{},
		workerMissed:        map[string]int{},
		workerRetryGen:      map[string]uint64{},
		workerRetryTimers:   map[string]*time.Timer{},
		workerRetryInFlight: map[string]bool{},
		workerRetrySentAt:   map[string]time.Time{},
		workerTurnAt:        map[string]time.Time{},
		workerPromptAt:      map[string]time.Time{},
		workerBaseline:      map[string]workerTurnBaseline{},
		workerPendingAck:    map[string]pendingWorkerDelivery{},
		sayDedup:            map[string]sayReceipt{},
		gc:                  workerGCState{startedAt: time.Now()},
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
	e := &Entry{ID: sp.st.nextID("e"), Role: role, Thread: thread, Text: text, At: time.Now(), Ref: ref, Tone: tone, Re: re, Options: opts, Files: files, Check: check}
	sp.st.Entries = append(sp.st.Entries, e)
	if role == "collie" || tone == "blocked" || tone == "error" {
		sp.queueNotifyLocked(role, text, tone, re, check, opts...)
		if n := len(sp.notifyBuf); n > 0 {
			sp.notifyBuf[n-1].entryID = e.ID
			sp.notifyBuf[n-1].topic = sp.effectiveEntryTopicDisplayLocked(e)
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
func (sp *Super) ReplyWithTopic(thread, text, reID string, options []string, check bool, files []string, src SourceMeta, noCopyOpen bool, topic string) (*Entry, string) {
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
	re := sp.quoteLocked(reID)
	if re == nil && strings.TrimSpace(reID) == "" && sm.URL == "" && normalizeThreadID(thread) == mainThread {
		re = sp.autoExternalSourceQuoteLocked(now, tp)
	}
	originChain := sp.originEntryChainLocked(re, reID)
	reFromFeishu := false
	for _, oid := range originChain {
		if ref := sp.findEntryLocked(oid); ref != nil && ref.Channel == feishuKind {
			reFromFeishu = true
			break
		}
	}
	if !reFromFeishu {
		if tid := strings.TrimPrefix(strings.TrimSpace(reID), "#"); tid != "" {
			if trig := sp.findTriggerLocked(tid); trig != nil && (trig.Source == "webhook:"+feishuKind || (trig.Source == "chat" && trig.From == feishuKind)) {
				reFromFeishu = true
			}
		}
	}
	peerRef, suppressMention := sp.peerReplyMetaLocked(reID, re)
	e := sp.addEntryReplyLocked("collie", thread, text, peerRef, "", re, opts, check, fs...)
	if normalizeThreadID(thread) == mainThread {
		sp.clearRouterActivityLocked()
	}
	sp.routerErr = nil
	sp.routerRetries = 0
	sp.clearBlockedTriggersLocked()
	e.feishuOriginChain = originChain
	e.SourceLabel = sm.Label
	e.SourceURL = sm.URL
	e.SourceHandoff = sm.Handoff
	if noCopyOpen {
		e.NoCopyOpen = true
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
		if tid := strings.TrimPrefix(strings.TrimSpace(reID), "#"); tid != "" {
			if trig := sp.findTriggerLocked(tid); trig != nil {
				if ttp := cleanTopic(trig.Topic); ttp != "" {
					effectiveTopic = ttp
				}
			}
		}
	}
	if effectiveTopic != "" && len(sp.notifyBuf) > 0 && sp.notifyBuf[len(sp.notifyBuf)-1].entryID == e.ID {
		sp.notifyBuf[len(sp.notifyBuf)-1].topic = effectiveTopic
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
	link := sp.jumpLinkLocked()
	eCopy := *e
	if cleanTopic(eCopy.Topic) == "" && effectiveTopic != "" {
		eCopy.Topic = effectiveTopic
	}
	dir := sp.dir
	sp.mu.Unlock()
	if tp != "" && dir != "" {
		sp.writeMessages()
	}
	if instant && sp.integrations != nil {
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
	if strings.TrimSpace(reID) != "" && re == nil {
		warn = "--re " + reID + " is not an event or message I know; the reply went out without it"
	}
	if n := replyLen(text); limit > 0 && n > limit {
		warn = fmt.Sprintf("reply is %d characters; chat replies are usually ≤%d. Fine if the human asked for detail or the result needs a list; otherwise keep the next one shorter", n, limit)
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
	link := sp.jumpLinkLocked()
	if link == "" && strings.TrimSpace(fallbackBaseURL) != "" {
		link = larkJumpURL(strings.TrimRight(strings.TrimSpace(fallbackBaseURL), "/") + "/#/collie")
	}
	eCopy := *e
	if cleanTopic(eCopy.Topic) == "" {
		eCopy.Topic = sp.effectiveEntryTopicDisplayLocked(e)
	}
	mgr := sp.integrations
	sp.mu.Unlock()
	if instant && mgr != nil {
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
	t := &Trigger{
		ID: sp.st.nextID("t"), Source: source, Thread: thread, From: from, Topic: topic, Text: text,
		At: time.Now(), Action: action, Status: "queued", Key: key, Ref: ref,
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

// ---------------------------------------------------------------- run loop

func (sp *Super) Run(ctx context.Context) {
	// A new build may change the router's instructions: the next session
	// (a handover, a dream, a restart) reads them fresh.
	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router files: %v", err)
	}
	sp.recoverActiveDream(ctx)
	if sp.integrations != nil {
		sp.integrations.Start(ctx)
	}
	if sp.peers != nil {
		sp.peers.Start(ctx)
	}
	tick := time.NewTicker(1500 * time.Millisecond)
	defer tick.Stop()
	save := time.NewTicker(2 * time.Second)
	defer save.Stop()
	for {
		select {
		case <-ctx.Done():
			sp.cancelAllWorkerRetries()
			if sp.feishuOnboard != nil {
				sp.feishuOnboard.Close()
			}
			if sp.integrations != nil {
				sp.integrations.Stop(3 * time.Second)
			}
			if sp.peers != nil {
				sp.peers.Stop(3 * time.Second)
			}
			sp.flush()
			return
		case <-save.C:
			sp.flush()
			sp.sendNotifications()
		case <-tick.C:
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("super tick panic: %v", r)
					}
				}()
				sp.tick(ctx)
			}()
		}
	}
}

const (
	workerStartGrace    = 8 * time.Second
	workerMissThreshold = 3
)

type liveAgent struct {
	Name          string
	Pane          string
	Status        string
	Ready         bool
	Kind          string
	Session       string
	TerminalTitle string
	LaunchPending bool
}

var uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// sessionID is what an agent's conversation is resumed by. herdr gives some
// (Codex) as the path of their log, whose name ends in the id.
func sessionID(kind, value string) string {
	if kind != "path" {
		return value
	}
	ids := uuidRe.FindAllString(filepath.Base(value), -1)
	if len(ids) == 0 {
		return ""
	}
	return ids[len(ids)-1]
}

func (sp *Super) liveAgents(ctx context.Context) (map[string]liveAgent, bool) {
	live, _, ok := sp.liveAgentsWithStatus(ctx)
	return live, ok
}

func (sp *Super) liveAgentsWithStatus(ctx context.Context) (map[string]liveAgent, map[string]bool, bool) {
	live, _, answered, ok := sp.liveSnapshot(ctx)
	return live, answered, ok
}

func (sp *Super) liveSnapshot(ctx context.Context) (map[string]liveAgent, map[string]liveAgent, map[string]bool, bool) {
	if sp.s == nil || sp.s.herdr == nil {
		return nil, nil, nil, false
	}
	list, answered, err := sp.s.herdr.AgentsWithStatus(ctx)
	if err != nil {
		return nil, nil, answered, false
	}
	sp.s.recordLiveHerdrSessions(list)
	m := map[string]liveAgent{}
	byPane := map[string]liveAgent{}
	var byMachine map[string]map[string]paneSession
	for _, a := range list {
		name := ""
		if a.Name != nil {
			name = *a.Name
		}
		la := liveAgent{
			Name:          name,
			Pane:          a.PaneID,
			Status:        a.AgentStatus,
			Ready:         a.Ready,
			Kind:          deref(a.Agent),
			TerminalTitle: a.TerminalTitle,
			LaunchPending: a.LaunchPending,
		}
		if a.Session != nil {
			la.Session = sessionID(a.Session.Kind, a.Session.Value)
		}
		if name == "" {
			if a.PaneID != "" {
				byPane[a.PaneID] = la
			}
			continue
		}
		// Router and Dream are strictly Hub-local system sessions: ignore
		// any same-named leftover pane on remote nodes.
		if isHubSystemName(name) && !isHubLocalPane(a.PaneID) {
			continue
		}
		isBridgeOrPlugin := isBridgeKind(la.Kind) || (la.Kind != "" && la.Kind != "claude" && la.Kind != "codex" && la.Kind != "agy" && la.Kind != "antigravity")
		if la.Session == "" && la.Kind == "claude" {
			local, machine := split(a.PaneID)
			if machine == "" {
				if p, _ := sp.s.findTranscript("claude", "", "", local, deref(a.Cwd)); p != "" {
					la.Session = claudeSessionID(p)
				}
			} else {
				if byMachine == nil {
					byMachine = map[string]map[string]paneSession{}
				}
				ts, ok := byMachine[machine]
				if !ok {
					ts = sp.s.titlesFor(machine, ctx)
					byMachine[machine] = ts
				}
				if ps := ts[local]; ps.Session != "" {
					la.Session = ps.Session
				}
			}
		} else if la.Session == "" && (la.Kind == "codex" || la.Kind == "agy" || la.Kind == "antigravity" || isBridgeOrPlugin) {
			local, machine := split(a.PaneID)
			if byMachine == nil {
				byMachine = map[string]map[string]paneSession{}
			}
			ts, ok := byMachine[machine]
			if !ok {
				ts = sp.s.titlesFor(machine, ctx)
				byMachine[machine] = ts
			}
			if ps := ts[local]; ps.Session != "" {
				la.Session = ps.Session
			} else if machine == "" && la.Kind == "codex" {
				if p, _ := sp.s.findTranscript("codex", "", "", local, deref(a.Cwd)); p != "" {
					la.Session = codexSessionID(p)
				}
			} else if machine == "" && isBridgeOrPlugin {
				if meta, ok := readACPPaneMeta(sp.s.bridgeTranscriptDir(la.Kind), local); ok {
					la.Session = meta.SessionID
				}
			}
		}
		m[name] = la
		if a.PaneID != "" {
			byPane[a.PaneID] = la
		}
	}
	return m, byPane, answered, true
}

func (sp *Super) tick(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	snapAt := time.Now()
	live, liveByPane, answered, ok := sp.liveSnapshot(ctx)
	if !ok {
		sp.mu.Lock()
		sp.herdrWasDown = true
		sp.mu.Unlock()
		return // herdr unavailable; keep everything queued
	}
	now := time.Now()
	localOK := answered[""]

	type finished struct {
		w             *Worker
		blocked       bool
		settledStatus string
		turnAt        time.Time
		errorOnly     bool
		fromWaiting   bool
	}
	type ackCheck struct {
		w   *Worker
		ack pendingWorkerDelivery
		a   liveAgent
	}
	type noAgentCheck struct {
		w     *Worker
		a     liveAgent
		since time.Time
	}
	var fin []finished
	var noAgentChecks []noAgentCheck // candidate no-agent timeouts awaiting liveness cross-check
	var trustWorkers []*Worker       // bypass-mode workers sitting on a blocked screen (may be folder trust)
	var reconcile []gcReconcile
	var pendingAcks []ackCheck
	var rememberPanes [][2]string
	deliveries := map[string][]*Trigger{}
	var blockedRouterPane string
	var wakeRouterAfterHerdr bool

	sp.mu.Lock()
	paused := sp.st.Settings.Paused
	askPermissions := sp.st.Settings.AskPermissions
	herdrRecovered := false
	if !localOK {
		sp.herdrWasDown = true
	} else if sp.herdrWasDown {
		sp.herdrWasDown = false
		sp.routerLaunchAt = time.Time{} // allow immediate router recovery after herdr restarts
		herdrRecovered = true
		log.Printf("super: local herdr reconnected")
	}
	// 1. Timers → triggers.
	for _, t := range sp.st.Timers {
		if t.Enabled && !t.NextRun.After(now) {
			at := now
			t.LastRun = &at
			t.advance(now)
			sp.ingestLocked("timer", t.Thread, t.ID, t.Text, "", t.Target, t.ID)
		}
	}
	// 2. Worker lifecycle → triggers for the router.
	for _, w := range sp.st.Workers {
		wMachine := w.Machine
		if wMachine == "" && w.PaneID != "" {
			wMachine = machineOf(w.PaneID)
		}
		if !answered[wMachine] {
			// That machine's herdr is restarting or unreachable right now:
			// leave worker state and queued triggers intact until it answers again.
			continue
		}
		if w.Hibernating {
			if !sp.isWorkerGCClosingLocked(w.Name) {
				_, alive := live[w.Name]
				reconcile = append(reconcile, gcReconcile{name: w.Name, alive: alive})
			}
			continue
		}
		if w.Stopped {
			delete(sp.noAgent, w.Name)
			delete(sp.workerBgCheckAt, w.Name)
			delete(sp.workerReadyAt, w.Name)
			delete(sp.workerSeenLive, w.Name)
			delete(sp.workerMissed, w.Name)
			sp.clearWorkerBlockedLocked(w.Name)
			continue
		}
		if w.Ended {
			// herdr restored its pane (a herdr restart or update): it's back.
			if a, ok := live[w.Name]; ok && w.Status == "gone" && w.PaneID != "" && !sp.isRecentlyClosedPaneLocked(a.Pane, now) && (a.Pane == w.PaneID || machineOf(a.Pane) == wMachine) {
				w.Ended, w.Status, w.PaneID = false, a.Status, a.Pane
				if sp.workerSeenLive == nil {
					sp.workerSeenLive = map[string]bool{}
				}
				sp.workerSeenLive[w.Name] = true
				delete(sp.workerMissed, w.Name)
				sp.ingestLocked("worker", w.Thread, w.Name, fmt.Sprintf("worker %s is back: herdr restored its pane (status %s).", w.Name, a.Status), "", "", w.Name)
				sp.addEntryLocked("event", w.Thread, w.Name+" 回来了（herdr 恢复了它的窗格）", w.Name, "info")
				if a.Status == "blocked" {
					if !askPermissions {
						trustWorkers = append(trustWorkers, w)
					}
					if sp.markWorkerBlockedLocked(w.Name, now, askPermissions) {
						sp.addEntryLocked("event", w.Thread, w.Name+" 等你确认", w.Name, "blocked")
					}
				} else {
					sp.clearWorkerBlockedLocked(w.Name)
				}
				sp.changed()
			}
			continue
		}
		a, alive := live[w.Name]
		if !alive && w.PaneID != "" {
			if pa, ok := liveByPane[w.PaneID]; ok && (pa.Name == "" || pa.Name == w.Name) {
				a, alive = pa, true
				live[w.Name] = pa
				if pa.Name == "" {
					rememberPanes = append(rememberPanes, [2]string{w.PaneID, w.Name})
				}
			}
		}
		if !alive {
			if w.Status != "starting" && w.Status != "failed" {
				readyAt := sp.workerReadyAt[w.Name]
				// Causality guard: if this live snapshot started before the worker
				// was created or before startAgent completed, the snapshot cannot
				// prove the pane is gone.
				if (!w.CreatedAt.IsZero() && snapAt.Before(w.CreatedAt)) ||
					(!readyAt.IsZero() && snapAt.Before(readyAt)) {
					continue
				}
				// Startup grace: before we have seen a new worker alive at least
				// once, allow a brief window for herdr/remote nodes to surface it.
				if !sp.workerSeenLive[w.Name] {
					ref := readyAt
					if ref.IsZero() {
						ref = w.CreatedAt
					}
					if !ref.IsZero() && now.Sub(ref) < workerStartGrace {
						continue
					}
				}
				// Consecutive-miss debounce (3 ticks ≈ 4.5s) absorbs single-frame
				// herdr/tunnel glitches without falsely emitting exited -> is back.
				if sp.workerMissed == nil {
					sp.workerMissed = map[string]int{}
				}
				sp.workerMissed[w.Name]++
				if sp.workerMissed[w.Name] < workerMissThreshold {
					continue
				}
				delete(sp.workerMissed, w.Name)
				delete(sp.workerReadyAt, w.Name)
				delete(sp.workerSeenLive, w.Name)
				sp.cancelWorkerRetryLocked(w.Name)
				delete(sp.workerBgCheckAt, w.Name)
				delete(sp.workerBaseline, w.Name)
				delete(sp.workerPendingAck, w.Name)
				sp.clearWorkerBlockedLocked(w.Name)
				w.Ended, w.Status = true, "gone"
				sp.ingestLocked("worker", w.Thread, w.Name, fmt.Sprintf("worker %s exited (its herdr pane is gone).", w.Name), "", "", w.Name)
				sp.addEntryLocked("event", w.Thread, w.Name+" 已退出", w.Name, "info")
			}
			continue
		}
		if sp.workerSeenLive == nil {
			sp.workerSeenLive = map[string]bool{}
		}
		sp.workerSeenLive[w.Name] = true
		delete(sp.workerMissed, w.Name)
		// No agent in the pane for a while: cross-check liveness outside the
		// lock before marking failed, so a transient herdr detector drop never
		// kills or misreports a still-running worker.
		if a.Kind == "" {
			since, seen := sp.noAgent[w.Name]
			if !seen {
				sp.noAgent[w.Name], since = now, now
			}
			if now.Sub(since) > 30*time.Second && now.Sub(w.CreatedAt) > 45*time.Second {
				noAgentChecks = append(noAgentChecks, noAgentCheck{w: w, a: a, since: since})
			}
			continue
		}
		delete(sp.noAgent, w.Name)
		if a.Session != "" && a.Session != w.Session {
			if !sp.sessionOwnedByOtherWorkerLocked(wMachine, w.Kind, a.Session, w.Name) {
				w.Session = a.Session
				sp.dirty = true
			}
		}
		prev := w.Status
		if a.Status == "blocked" && now.Sub(sp.lastAnswer[a.Pane]) < 2*time.Second {
			continue // give a just-answered dialog a moment to clear (or show the next one)
		}
		if prev == "error" || prev == "retrying" {
			w.PaneID = a.Pane
			switch a.Status {
			case "working":
				if prev == "error" {
					sp.cancelWorkerRetryLocked(w.Name)
					w.LastError = ""
					w.RetryCount = 0
				} else if !sp.workerRetryInFlight[w.Name] && sp.workerRetrySentAt[w.Name].IsZero() {
					// Someone manually woke the worker during backoff wait: cancel our retry timer.
					sp.cancelWorkerRetryLocked(w.Name)
					w.LastError = ""
					w.RetryCount = 0
				} else {
					// Our scheduled retry started executing; keep RetryCount until this turn settles cleanly.
					delete(sp.workerRetryInFlight, w.Name)
					delete(sp.workerRetrySentAt, w.Name)
					w.LastError = ""
				}
				w.Status = "working"
				w.IdleSince = nil
				sp.initWorkerRetryMapsLocked()
				sp.workerTurnAt[w.Name] = now
				delete(sp.workerPromptAt, w.Name)
				delete(sp.workerPendingAck, w.Name)
				sp.changed()
			case "blocked":
				sp.cancelWorkerRetryLocked(w.Name)
				w.Status = "blocked"
				w.IdleSince = nil
				if sp.workerBlockedAt == nil {
					sp.workerBlockedAt = map[string]time.Time{}
				}
				if sp.workerBlockedAt[w.Name].IsZero() {
					sp.workerBlockedAt[w.Name] = now
				}
				sp.changed()
				fin = append(fin, finished{w: w, blocked: true})
			default:
				// Keep "error" or "retrying" sticky while herdr reports "idle"/"done"/"unknown"
				// so an errored worker is never mislabeled as "done".
				if prev == "retrying" {
					sentAt := sp.workerRetrySentAt[w.Name]
					if !sentAt.IsZero() && now.Sub(sentAt) >= sp.fastSettleDelay() && (a.Status == "idle" || a.Status == "done") {
						turnAt := sp.workerTurnAt[w.Name]
						delete(sp.workerRetrySentAt, w.Name)
						delete(sp.workerRetryInFlight, w.Name)
						if sp.workerReportedSinceLocked(w, turnAt, now) {
							w.Status = a.Status
							w.LastError = ""
							w.RetryCount = 0
							t := now
							w.IdleSince = &t
							sp.changed()
						} else {
							fin = append(fin, finished{w: w, blocked: false, settledStatus: a.Status, turnAt: turnAt})
						}
					} else if sentAt.IsZero() && !sp.workerRetryInFlight[w.Name] && sp.workerRetryTimers[w.Name] == nil && !paused {
						// Orphaned "retrying" restored across a hub restart: resume backoff or fail cleanly.
						waits := sp.retryWaits()
						if w.RetryCount > 0 && w.RetryCount <= len(waits) {
							sp.scheduleWorkerRetryLocked(w.Name, waits[w.RetryCount-1], w.LastError)
						} else {
							sp.failWorkerAPIErrorLocked(w, w.LastError, "", w.RetryCount)
						}
					}
				}
			}
			continue
		}
		if prev == "waiting" {
			w.PaneID = a.Pane
			switch a.Status {
			case "working":
				delete(sp.workerBgCheckAt, w.Name)
				w.Status = "working"
				w.IdleSince = nil
				sp.initWorkerRetryMapsLocked()
				sp.workerTurnAt[w.Name] = now
				delete(sp.workerPromptAt, w.Name)
				delete(sp.workerPendingAck, w.Name)
				sp.changed()
			case "blocked":
				delete(sp.workerBgCheckAt, w.Name)
				w.Status = "blocked"
				w.IdleSince = nil
				if sp.workerBlockedAt == nil {
					sp.workerBlockedAt = map[string]time.Time{}
				}
				if sp.workerBlockedAt[w.Name].IsZero() {
					sp.workerBlockedAt[w.Name] = now
				}
				sp.changed()
				fin = append(fin, finished{w: w, blocked: true})
			case "idle", "done":
				turnAt := sp.workerTurnAt[w.Name]
				if sp.workerReportedSinceLocked(w, turnAt, now) {
					delete(sp.workerBgCheckAt, w.Name)
					w.Status = a.Status
					w.LastError = ""
					w.RetryCount = 0
					t := now
					w.IdleSince = &t
					sp.changed()
				} else if lastCheck := sp.workerBgCheckAt[w.Name]; lastCheck.IsZero() || now.Sub(lastCheck) >= sp.bgRecheckInterval() {
					// Background task/timer may have finished without starting a new turn.
					// Re-check the footer via workerSettled so genuine completion is never missed.
					sp.initWorkerRetryMapsLocked()
					sp.workerBgCheckAt[w.Name] = now
					fin = append(fin, finished{w: w, blocked: false, settledStatus: a.Status, turnAt: turnAt, fromWaiting: true})
				}
			}
			continue
		}
		if a.Status != prev {
			w.PaneID = a.Pane
			if prev == "working" && (a.Status == "done" || a.Status == "idle") {
				turnAt := sp.workerTurnAt[w.Name]
				delete(sp.workerPromptAt, w.Name)
				delete(sp.workerPendingAck, w.Name)
				if base, hasBase := sp.workerBaseline[w.Name]; hasBase && base.resumed && base.deliveredAt.IsZero() {
					// Startup/reconnect jitter during `spawn --resume` before the new
					// brief has even been delivered must never settle and emit a prior
					// turn's final message.
					w.Status = a.Status
					t := now
					w.IdleSince = &t
					sp.changed()
					continue
				}
				if sp.workerReportedSinceLocked(w, turnAt, now) {
					w.Status = a.Status
					w.LastError = ""
					w.RetryCount = 0
					t := now
					w.IdleSince = &t
					sp.changed()
				} else {
					// Defer setting w.Status until workerSettled checks for model API errors
					// so an errored turn never flickers through "done".
					fin = append(fin, finished{w: w, blocked: false, settledStatus: a.Status, turnAt: turnAt})
				}
				continue
			}
			w.Status = a.Status
			if a.Status != "blocked" {
				sp.clearWorkerBlockedLocked(w.Name)
			}
			if a.Status == "working" {
				sp.initWorkerRetryMapsLocked()
				sp.workerTurnAt[w.Name] = now
				delete(sp.workerPromptAt, w.Name)
				delete(sp.workerPendingAck, w.Name)
			}
			if a.Status == "idle" || a.Status == "done" {
				t := now
				w.IdleSince = &t
			} else {
				w.IdleSince = nil
			}
			if a.Status == "blocked" {
				delete(sp.workerPendingAck, w.Name)
				if sp.workerBlockedAt == nil {
					sp.workerBlockedAt = map[string]time.Time{}
				}
				if sp.workerBlockedAt[w.Name].IsZero() {
					sp.workerBlockedAt[w.Name] = now
				}
				fin = append(fin, finished{w: w, blocked: true})
			}
			sp.changed()
		} else {
			if a.Status != "blocked" {
				sp.clearWorkerBlockedLocked(w.Name)
			}
			if (a.Status == "idle" || a.Status == "done") && w.IdleSince == nil {
				t := now
				w.IdleSince = &t
				sp.dirty = true
			} else if (a.Status == "working" || a.Status == "blocked" || a.Status == "starting") && w.IdleSince != nil {
				w.IdleSince = nil
				sp.dirty = true
			}
			if a.Status == "blocked" {
				if !askPermissions {
					// A worker that started or recovered directly in "blocked" (e.g.
					// agent_not_ready on folder trust or herdr pane restore) did not
					// transition status; still check folder trust proactively.
					w.PaneID = a.Pane
					trustWorkers = append(trustWorkers, w)
				}
				if sp.markWorkerBlockedLocked(w.Name, now, askPermissions) {
					sp.addEntryLocked("event", w.Thread, w.Name+" 等你确认", w.Name, "blocked")
					sp.changed()
				}
			}
			if a.Status == "idle" || a.Status == "done" {
				if asked := sp.workerPromptAt[w.Name]; !asked.IsZero() && now.Sub(asked) >= sp.fastSettleDelay() {
					turnAt := sp.workerTurnAt[w.Name]
					delete(sp.workerPromptAt, w.Name)
					if !sp.workerReportedSinceLocked(w, turnAt, now) {
						fin = append(fin, finished{w: w, blocked: false, settledStatus: a.Status, turnAt: turnAt, errorOnly: true})
					}
				}
				if ack, ok := sp.workerPendingAck[w.Name]; ok && !paused && !a.LaunchPending && (a.Ready || a.Kind != "codex") {
					if sp.workerReportedSinceLocked(w, ack.deliveredAt, now) {
						delete(sp.workerPendingAck, w.Name)
					} else if now.Sub(ack.deliveredAt) >= sp.ackDelay() {
						w.PaneID = a.Pane
						pendingAcks = append(pendingAcks, ackCheck{w: w, ack: ack, a: a})
					}
				}
			}
		}
	}
	// 3. Route queued triggers to sessions: subscribed workers first (fast path), router otherwise.
	for _, t := range sp.st.Triggers {
		if t.Status != "queued" {
			continue
		}
		if len(t.Targets) == 0 {
			if t.Source != "worker" && t.Source != "chat" {
				if th := sp.st.Threads[t.Thread]; th != nil {
					for _, sub := range th.Subscribers {
						if w := sp.st.Workers[sub]; w != nil && !w.Ended && sub != t.From {
							t.Targets = append(t.Targets, sub)
						}
					}
				}
			}
			if len(t.Targets) == 0 {
				t.Targets = []string{routerName}
			}
		}
		for _, target := range t.Targets {
			deliveries[target] = append(deliveries[target], t)
		}
	}
	ra, routerAlive := live[routerName]
	if routerAlive {
		sp.routerWasAlive = true
		if ra.Status == "blocked" {
			blockedRouterPane = ra.Pane
		}
	} else if localOK && herdrRecovered && sp.routerWasAlive {
		wakeRouterAfterHerdr = true
	}
	sp.mu.Unlock()

	for _, p := range rememberPanes {
		sp.s.herdr.Remember(p[0], p[1])
	}

	// Proactively auto-trust router's own directory and bypass-mode workers'
	// own folders without waiting for a new human message or manual approval.
	if blockedRouterPane != "" {
		sp.trustOwnDir(ctx, blockedRouterPane)
	}
	for _, w := range trustWorkers {
		if sp.answerTrust(ctx, w.PaneID, w.Cwd) {
			sp.mu.Lock()
			sp.noteAnsweredLocked(w)
			sp.mu.Unlock()
			log.Printf("worker %s: trusted its folder %s", w.Name, w.Cwd)
		}
	}

	// Worker completion summaries need file/screen IO: do it outside the lock.
	for _, r := range reconcile {
		sp.reconcileHibernatingWorker(ctx, r.name, r.alive, now)
	}
	for _, f := range fin {
		sp.workerSettled(ctx, f.w, f.blocked, f.settledStatus, f.turnAt, f.errorOnly, f.fromWaiting)
	}
	for _, ck := range pendingAcks {
		sp.verifyWorkerPendingAck(ctx, ck.w, ck.ack, ck.a)
	}
	for _, nc := range noAgentChecks {
		sp.handleNoAgentTimeout(ctx, nc.w, nc.a, nc.since, now)
	}

	if paused {
		return
	}

	if wakeRouterAfterHerdr && !sp.handingOver() && !sp.dreaming() && !sp.isHubUpdating() {
		sp.ensureRouter(ctx)
	}

	routerStale := sp.detectRouterStaleWorking(ctx, live, now)

	// 4. Deliver batches to free sessions (deliver human router messages first so
	// slow remote worker RPCs never add latency ahead of chat:main replies).
	targets := make([]string, 0, len(deliveries))
	for target := range deliveries {
		targets = append(targets, target)
	}
	routerHasHuman := len(fromHuman(deliveries[routerName])) > 0
	sort.Slice(targets, func(i, j int) bool {
		if routerHasHuman {
			if targets[i] == routerName {
				return true
			}
			if targets[j] == routerName {
				return false
			}
		}
		return targets[i] < targets[j]
	})
	for _, target := range targets {
		list := deliveries[target]
		if target == routerName && (!localOK || sp.handingOver() || sp.dreaming() || sp.isHubUpdating()) {
			continue // events wait for local herdr recovery, fresh session, or hub restart
		}
		a, alive := live[target]
		if !alive {
			if target == routerName {
				sp.ensureRouter(ctx)
			} else {
				sp.mu.Lock()
				w := sp.st.Workers[target]
				wMachine := ""
				if w != nil {
					wMachine = w.Machine
					if wMachine == "" && w.PaneID != "" {
						wMachine = machineOf(w.PaneID)
					}
				}
				sp.mu.Unlock()
				if w != nil && !answered[wMachine] {
					continue // worker's machine herdr is mid-restart; keep queued
				}
				sp.rerouteToRouter(target, list)
			}
			continue
		}
		if target == routerName && a.Status == "blocked" {
			sp.trustOwnDir(ctx, a.Pane)
		}
		// Nothing is typed over a dialog or into an agent that is still
		// starting. Otherwise a message goes in mid-turn: Claude, Codex and agy
		// queue typed input and pick it up between steps, so corrections and
		// questions arrive now rather than after the current step. Collie's
		// other events (reports, timers) batch up while it works; the human's
		// own messages don't wait.
		if a.Kind == "" || a.Status == "blocked" || a.LaunchPending || (!a.Ready && (a.Status == "unknown" || a.Kind == "codex")) {
			continue
		}
		if a.Status == "working" && target == routerName && !routerStale {
			if list = fromHuman(list); len(list) == 0 {
				continue
			}
		}
		sp.deliver(ctx, target, list)
	}

	if a, ok := live[routerName]; ok && (a.Status == "done" || a.Status == "idle" || routerStale) {
		sp.routerSettled(ctx, a.Pane)
	}
	sp.refreshRouterActivity(ctx, live, routerStale, now)
	sp.checkHandover(ctx, live, len(deliveries[routerName]) > 0)
	sp.checkDream(ctx, live, len(deliveries[routerName]) > 0, routerStale)
	sp.checkRoutines(ctx, live, len(deliveries[routerName]) > 0)

	// 5. Watchdog & lossless worker hibernation GC.
	sp.watchdog(ctx, live, routerAlive, routerStale)
	sp.maybeRunWorkerGC(parent, live, answered, now)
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
)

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
// applying the batch size cap. When human chat is present, fresh low-priority pings
// stay queued for the next turn so short human replies never wait behind noisy pings,
// while aged pings (>= routerLowPrioDeferMaxAge) are promoted after human messages to
// guarantee zero starvation.
func routerBatchForDelivery(list []*Trigger, now time.Time, maxBatch int) []*Trigger {
	if len(list) == 0 {
		return nil
	}
	hasHuman := len(fromHuman(list)) > 0
	out := make([]*Trigger, 0, len(list))
	for _, t := range list {
		if t == nil {
			continue
		}
		if hasHuman && routerTriggerPriority(t) == routerTriggerPrioLow && (t.At.IsZero() || now.Sub(t.At) < routerLowPrioDeferMaxAge) {
			continue
		}
		out = append(out, t)
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := routerTriggerPriority(out[i]), routerTriggerPriority(out[j])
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
	sp.changed()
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

const (
	defaultDeliverSpillRunes     = 700
	workerBriefDeliverSpillRunes = 6000
	// workerBriefFooterHeading is the plain heading that starts the local
	// collaboration notes appended after the task body of every Worker's
	// first brief. It is the stable anchor for the oversized-brief spill
	// logic and for the web drawer's prompt cleaner / agy transcript pairing.
	workerBriefFooterHeading = "Local collaboration notes"
	// workerBriefFooterMarker is the blank-line anchor immediately before
	// the footer heading.
	workerBriefFooterMarker = "\n\n" + workerBriefFooterHeading
)

func formatTriggerBody(target string, t *Trigger, bin string) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	text := strings.TrimSpace(t.Text)
	limit := defaultDeliverSpillRunes
	isWorkerSystem := target != routerName && t.Source == "system"
	if isWorkerSystem {
		limit = workerBriefDeliverSpillRunes
	}
	body := text
	runes := []rune(text)
	if len(runes) > limit {
		spillNote := fmt.Sprintf(" … [spilled; run `%s show %s`]", bin, t.ID)
		// For oversized worker initial briefs (>6000 runes), spill only the task body and
		// preserve the trailing collaboration footer so the worker never loses its
		// report/BLOCKED instructions.
		if isWorkerSystem {
			if idx := strings.Index(text, workerBriefFooterMarker); idx > 0 {
				head := []rune(text[:idx])
				foot := text[idx:]
				headLimit := limit - len([]rune(foot))
				if headLimit < 400 {
					headLimit = 400
				}
				if len(head) > headLimit {
					body = string(head[:headLimit]) + spillNote + foot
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

// deliver submits pending triggers for one session as a single prompt.
func (sp *Super) deliver(ctx context.Context, target string, list []*Trigger) {
	if target == routerName {
		list = routerBatchForDelivery(list, time.Now(), maxDeliverBatchSize)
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
	fresh := target == routerName && sp.routerFresh
	words := sp.st.Settings.ReplyChars
	promptList := list
	if target == routerName {
		promptList = make([]*Trigger, len(list))
		for i, t := range list {
			if t == nil {
				continue
			}
			cp := *t
			if cleanTopic(cp.Topic) == "" {
				if tp := sp.workerEventTopicLocked(cp.Source, cp.From, cp.Ref); tp != "" {
					cp.Topic = tp
				}
			}
			promptList[i] = &cp
		}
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

	var preBase workerTurnBaseline
	if targetWorker != nil {
		preBase = sp.captureLocalWorkerBaseline(ctx, targetWorker)
		if preBase.lastTurnID == "" && prevBase.lastTurnID != "" {
			preBase.lastTurnID = prevBase.lastTurnID
		}
		if preBase.lastAssistantAt == 0 && prevBase.lastAssistantAt > 0 {
			preBase.lastAssistantAt = prevBase.lastAssistantAt
		}
	}

	preamble := ""
	if fresh {
		preamble = sp.sessionStart()
	}
	bin := sp.binForTarget(target)
	prompt := formatDeliverPrompt(target, fresh, preamble, words, bin, promptList)

	err := sp.s.herdr.Prompt(ctx, target, prompt)
	var he *HerdrError
	if err != nil && target == routerName && errors.As(err, &he) && isAgentBlockedWorkingErr(he) {
		if pane, stale := sp.routerStalePane(); stale && pane != "" {
			if err2 := sp.s.herdr.PromptPaneDirect(ctx, pane, prompt); err2 == nil {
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
	}
	if target == routerName {
		now := time.Now()
		sp.routerStaleWorking = false
		sp.routerIdleScreen = screenMark{}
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
		if sp.routerAskedAt.IsZero() {
			sp.routerAskedAt = now // a message mid-turn keeps the turn's start
			sp.routerAskedChat = hasChat
			sp.routerTurnTriggers = deliveredIDs
			sp.routerActivity = ""
			sp.routerActivityChangedAt = time.Time{}
		} else {
			if hasChat {
				sp.routerAskedChat = true
			}
			sp.routerTurnTriggers = append(sp.routerTurnTriggers, deliveredIDs...)
			if len(sp.routerTurnTriggers) > 40 {
				sp.routerTurnTriggers = append([]string(nil), sp.routerTurnTriggers[len(sp.routerTurnTriggers)-40:]...)
			}
		}
	}
	if target != routerName {
		now := time.Now()
		sp.touchWorkerActivityLocked(target, now, true)
		sp.cancelWorkerRetryLocked(target)
		sp.initWorkerRetryMapsLocked()
		delete(sp.workerBgCheckAt, target)
		sp.workerPromptAt[target] = now
		sp.workerTurnAt[target] = now
		preBase.deliveredAt = now
		preBase.resumed = false
		sp.workerBaseline[target] = preBase
		paneID := ""
		if w := sp.st.Workers[target]; w != nil && !w.Ended {
			paneID = w.PaneID
			if w.Status == "error" || w.Status == "retrying" || w.Status == "waiting" {
				w.Status = "idle"
			}
			w.LastError = ""
			w.RetryCount = 0
		}
		sp.workerPendingAck[target] = pendingWorkerDelivery{
			deliveredAt: now,
			prompt:      prompt,
			paneID:      paneID,
			preUserCnt:  preBase.userCount,
		}
	}
	for _, t := range list {
		t.Targets = remove(t.Targets, target)
		if len(t.Targets) == 0 {
			t.Status = "delivered"
		}
	}
	sp.changed()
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

// deathReason picks the line that says why: "Error: …" over a stack frame
// like "throw new Error(".
func deathReason(screen string) string {
	var loose string
	for _, l := range strings.Split(screen, "\n") {
		t := strings.TrimSpace(l)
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
		if !foundNew && base.active() {
			// On a blocked dialog, the terminal screen itself holds the dialog text.
			if res, err := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0); err == nil {
				summary = tailLines(res.Text, 14)
			}
		}
		choices := sp.choicesText(ctx, w.PaneID)
		sp.mu.Lock()
		defer sp.mu.Unlock()
		if cur := sp.st.Workers[w.Name]; cur != w || w.Stopped || w.Ended {
			return
		}
		delete(sp.workerBgCheckAt, w.Name)
		delete(sp.workerPendingAck, w.Name)
		askNow := sp.st.Settings.AskPermissions
		surfaceNow := sp.markWorkerBlockedLocked(w.Name, time.Now(), askNow)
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
		// quota, invalid model...): the turn ended, the work did not.
		waits := sp.retryWaits()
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
	sp.ingestLocked("worker", w.Thread, w.Name,
		fmt.Sprintf("worker %s finished a turn. Last message:\n%s", w.Name, summary), "", "", w.Name)
	sp.addEntryLocked("event", w.Thread, w.Name+" 完成了一轮", w.Name, "done")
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
	lowTail := strings.ToLower(strings.Join(tailLinesList, "\n"))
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
		for _, l := range tailLinesList {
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

	// 2. Inspect detection screen to distinguish working/dialog, unsent composer text, or dropped brief.
	rr, err := sp.s.herdr.Read(ctx, pane, "detection", "text", 0)
	if err != nil {
		return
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
		_, _, err := sp.s.startAgent(lctx, "", rkind, routerName, sp.routerDir(), routerLabel, args)
		sp.mu.Lock()
		defer sp.mu.Unlock()
		var he *HerdrError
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

// resetRouterTurnStateLocked clears ephemeral per-session turn and stale-working
// tracking whenever the router session is closed, rotated, or freshly launched.
func (sp *Super) resetRouterTurnStateLocked() {
	sp.routerAskedAt = time.Time{}
	sp.routerAskedChat = false
	sp.routerTurnTriggers = nil
	sp.routerNudged = false
	sp.routerRetries = 0
	sp.routerWorkingSince = time.Time{}
	sp.routerWorkingPane = ""
	sp.routerIdleScreen = screenMark{}
	sp.routerIdleCheckedAt = time.Time{}
	sp.routerStaleWorking = false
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

func (sp *Super) writeRouterFiles() error {
	dir := sp.routerDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sp.mu.Lock()
	st := sp.st.Settings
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
	for _, name := range []string{"ROUTER.md", "CLAUDE.md", "AGENTS.md", "GEMINI.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(doc), 0o600); err != nil {
			return err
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

// ---------------------------------------------------------------- workers

var workerNameRe = regexp.MustCompile(`[^a-z0-9_-]+`)

// Spawn starts a worker session asynchronously (start() returns at once; the
// outcome arrives later as a trigger — the async ReAct pattern).
// model and effort are launch choices for this worker; "" falls back to the
// default worker settings when kind is the default kind, else the agent's own.
// resumeFrom is what `spawn --resume` carries over from a stopped worker:
// where it ran and the conversation to open again.
func (sp *Super) resumeFrom(name string) (*Worker, error) {
	sp.mu.Lock()
	w := sp.st.Workers[name]
	switch {
	case w != nil && w.Hibernating:
		sp.mu.Unlock()
		return nil, fmt.Errorf("%s is hibernating; retry in a moment", name)
	case w != nil && !w.Ended:
		sp.mu.Unlock()
		return nil, fmt.Errorf("%s is still running: `send` it instead", name)
	case w != nil && w.Session != "":
		c := *w
		sp.mu.Unlock()
		return &c, nil
	}
	var fallback *Worker
	if w != nil {
		cp := *w
		fallback = &cp
	}
	srv := sp.s
	sp.mu.Unlock()

	if e := srv.findEndedByName(name); e != nil {
		res := &Worker{
			Name:      e.Name,
			Label:     e.Label,
			Kind:      e.Kind,
			Machine:   e.Machine,
			Cwd:       e.Cwd,
			Model:     e.Model,
			Effort:    e.Effort,
			Thread:    e.Thread,
			CreatedBy: e.CreatedBy,
			Session:   e.Session,
			Ended:     true,
		}
		if fallback != nil {
			if res.Label == "" {
				res.Label = fallback.Label
			}
			if res.Model == "" && res.Effort == "" {
				res.Model, res.Effort = fallback.Model, fallback.Effort
				res.Run = fallback.Run
			}
			if res.Thread == "" {
				res.Thread = fallback.Thread
			}
			if res.CreatedBy == "" {
				res.CreatedBy = fallback.CreatedBy
			}
		}
		return res, nil
	}
	if fallback != nil {
		return nil, fmt.Errorf("%s left no conversation to resume; spawn a fresh worker", name)
	}
	return nil, fmt.Errorf("no worker named %s", name)
}

func (sp *Super) Spawn(kind, cwd, task, thread, name, label, by, machine, model, effort string, subscribe bool, resume string, origin ...string) (*Worker, <-chan error, error) {
	var explicitOrigin string
	if len(origin) > 0 {
		explicitOrigin = strings.TrimSpace(origin[0])
	}
	return sp.SpawnWithTopic(kind, cwd, task, thread, name, label, by, machine, model, effort, subscribe, resume, explicitOrigin, "")
}

func (sp *Super) SpawnWithTopic(kind, cwd, task, thread, name, label, by, machine, model, effort string, subscribe bool, resume, explicitOrigin, explicitTopic string) (*Worker, <-chan error, error) {
	m, err := sp.s.herdr.machine(machine)
	if err != nil {
		return nil, nil, fmt.Errorf("machine %q is not connected", machine)
	}
	sp.mu.Lock()
	if kind == "" {
		kind = sp.st.Settings.WorkerKind
	}
	canon, isBuiltin := kinds[kind]
	var localPlugin *AgentPluginSpec
	var remotePlugin *AgentPluginView
	if !isBuiltin {
		norm := strings.ToLower(strings.TrimSpace(kind))
		if m.Local {
			localPlugin = sp.s.localStandalonePlugin(norm)
			if localPlugin == nil {
				sp.mu.Unlock()
				return nil, nil, fmt.Errorf("unknown kind %q (claude, codex, antigravity, doubao, cursor, pi, omp, or a local plugin id)", kind)
			}
			if resolvePluginCommand(localPlugin.Command, sp.s.home) == "" {
				sp.mu.Unlock()
				return nil, nil, fmt.Errorf("%s has no %s installed (command %q not found)", m.Name, localPlugin.Label, localPlugin.Command)
			}
			canon = localPlugin.ID
			kind = localPlugin.ID
		} else {
			sp.mu.Unlock()
			rlist, rerr := sp.s.remoteAgentPlugins(context.Background(), m.ID)
			sp.mu.Lock()
			if rerr == nil {
				for i := range rlist {
					if !rlist[i].BuiltinOverride && rlist[i].ID == norm {
						cp := rlist[i]
						remotePlugin = &cp
						break
					}
				}
			}
			if remotePlugin == nil {
				sp.mu.Unlock()
				return nil, nil, fmt.Errorf("unknown kind %q on %s (claude, codex, antigravity, doubao, cursor, pi, omp, or a registered plugin id)", kind, m.Name)
			}
			if !remotePlugin.Installed {
				sp.mu.Unlock()
				return nil, nil, fmt.Errorf("%s has no %s installed (command %q not found)", m.Name, remotePlugin.Label, remotePlugin.Command)
			}
			canon = remotePlugin.ID
			kind = remotePlugin.ID
		}
	} else {
		// Say so now, while the router can still pick another computer or kind.
		have := m.Agents
		if m.Local {
			have = localAgents(sp.s.home, false)
		}
		hasOverride := false
		if !isBridgeKind(canon) {
			if m.Local {
				if ov, ok := sp.st.Settings.EngineOverrides[canon]; ok && strings.TrimSpace(ov.Command) != "" && resolvePluginCommand(ov.Command, sp.s.home) != "" {
					hasOverride = true
				} else if fp := sp.s.localBuiltinOverridePlugin(canon); fp != nil && resolvePluginCommand(fp.Command, sp.s.home) != "" {
					hasOverride = true
				}
			} else if ov, ok := sp.st.Settings.EngineOverrides[canon]; ok && strings.TrimSpace(ov.Command) != "" {
				hasOverride = true
			}
		}
		if !hasOverride && have != nil && !slices.Contains(have, canon) {
			sp.mu.Unlock()
			return nil, nil, fmt.Errorf("%s has no %s installed (it has: %s); pick another computer or kind", m.Name, kind, strings.Join(append(have, "none")[:max(len(have), 1)], ", "))
		}
	}
	if cwd == "" && (m.ID == sp.st.Settings.WorkerMachine || (m.Local && sp.st.Settings.WorkerMachine == "")) {
		cwd = sp.st.Settings.WorkerCwd
	}
	if thread == "" {
		thread = mainThread
	}
	if name == "" {
		base := kind
		if base == "antigravity" {
			base = "agy"
		} else if base == "cursor-agent" {
			base = "cursor"
		} else if base == "oh-my-pi" {
			base = "omp"
		}
		for i := 1; ; i++ {
			n := fmt.Sprintf("%s-%d", base, i)
			if w := sp.st.Workers[n]; w == nil || w.Ended {
				name = n
				break
			}
		}
	}
	name = strings.Trim(workerNameRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if !nameRe.MatchString(name) || isHubSystemName(name) {
		sp.mu.Unlock()
		return nil, nil, fmt.Errorf("invalid worker name %q", name)
	}
	if w := sp.st.Workers[name]; w != nil && !w.Ended {
		sp.mu.Unlock()
		return nil, nil, fmt.Errorf("worker %s already exists", name)
	}
	dir := expandIn(m.Home, cwd)
	var cwdFallbackNote string
	if m.Local {
		resolved, created, fbNote, derr := ensureWorkerDirLocal(dir, m.Home)
		if derr != nil {
			sp.mu.Unlock()
			return nil, nil, derr
		}
		if created {
			log.Printf("spawn: created missing worker cwd %s for %s", resolved, name)
		}
		dir = resolved
		cwdFallbackNote = fbNote
	} else {
		sp.mu.Unlock()
		rctx, rcancel := context.WithTimeout(context.Background(), 5*time.Second)
		resolved, created, fbNote, handled := sp.s.ensureRemoteDir(rctx, m.ID, dir)
		rcancel()
		sp.mu.Lock()
		if w := sp.st.Workers[name]; w != nil && !w.Ended {
			sp.mu.Unlock()
			return nil, nil, fmt.Errorf("worker %s already exists", name)
		}
		if handled {
			if created {
				log.Printf("spawn: created missing worker cwd %s on %s for %s", resolved, m.Name, name)
			}
			dir = resolved
			cwdFallbackNote = fbNote
		}
	}
	explicitOrigin = strings.TrimSpace(explicitOrigin)
	var retiredKind, retiredMachine, retiredSession string
	var prevPane, prevWS, prevSess string
	var prevHist []string
	if prev := sp.st.Workers[name]; prev != nil {
		if prev.Session != "" && prev.Session != resume {
			retiredKind, retiredMachine, retiredSession = prev.Kind, prev.Machine, prev.Session
		}
		prevPane, prevWS, prevSess = prev.PaneID, prev.WorkspaceID, prev.Session
		prevHist = appendUniqueWorkspace(prev.WorkspaceHistory, prev.WorkspaceID)
	}
	originEntry := sp.resolveSpawnOriginLocked(thread, name, by, resume, explicitOrigin)
	topic := sp.resolveSpawnTopicLocked(name, resume, originEntry, explicitTopic)
	w := &Worker{Name: name, Label: cleanWorkerLabel(label), Kind: kind, Model: model, Effort: effort, Machine: m.ID, Cwd: dir, Task: task, Thread: thread, WorkspaceHistory: prevHist, CreatedBy: by, CreatedAt: time.Now(), Status: "starting", OriginEntry: originEntry, Topic: topic, Session: resume, cwdFallbackNote: cwdFallbackNote}
	if topic != "" && originEntry != "" {
		sp.bindEntryTopicLocked(originEntry, topic)
	}
	sp.cancelWorkerRetryLocked(name)
	delete(sp.workerTurnAt, name)
	delete(sp.workerPromptAt, name)
	delete(sp.workerBgCheckAt, name)
	delete(sp.workerReadyAt, name)
	delete(sp.workerSeenLive, name)
	delete(sp.workerMissed, name)
	sp.st.Workers[name] = w
	if subscribe {
		th := sp.threadLocked(thread)
		if !contains(th.Subscribers, name) {
			th.Subscribers = append(th.Subscribers, name)
		}
	}
	where := ""
	if !m.Local {
		where = " @ " + m.Name
	}
	verb := "派出"
	if resume != "" {
		verb = "续上"
	}
	sp.addEntryLocked("event", thread, fmt.Sprintf("%s %s（%s%s）：%s", verb, name, kind, where, clip(cleanIntentSummary(task), 120)), name, "spawn")
	if cwdFallbackNote != "" {
		log.Printf("spawn: %s: %s", name, cwdFallbackNote)
		sp.addEntryLocked("event", thread, name+"："+cwdFallbackNote, name, "info")
	}
	spDir := sp.dir
	sp.mu.Unlock()
	if topic != "" && spDir != "" {
		sp.writeMessages()
	}
	sp.forgetWorkerTranscripts(name)
	if retiredSession != "" && retiredMachine == "" && sp.s != nil {
		sp.s.excludeSession(retiredKind, retiredSession)
	}
	if resume != "" && sp.s != nil {
		sp.s.forgetSession(canon, m.ID, resume)
		if m.Local {
			sp.s.unexcludeSession(canon, resume)
		}
	}

	// The default model applies to the default kind of worker.
	sp.mu.Lock()
	defWorkerCanon := kinds[sp.st.Settings.WorkerKind]
	if defWorkerCanon == "" {
		defWorkerCanon = sp.st.Settings.WorkerKind
	}
	if canon == defWorkerCanon {
		if model == "" {
			model = sp.st.Settings.WorkerModel
		}
		if effort == "" {
			effort = sp.st.Settings.WorkerEffort
		}
	}
	if localPlugin != nil {
		if !localPlugin.supportsEffort() {
			effort = ""
		}
	} else if remotePlugin != nil {
		if len(remotePlugin.Efforts) == 0 {
			effort = ""
		}
	} else {
		effort = effectiveEffort(kind, model, effort)
	}
	w.Run = &[2]string{model, effort}
	ask := sp.st.Settings.AskPermissions
	sp.mu.Unlock()

	var wargs []string
	switch {
	case localPlugin != nil:
		wargs = withBypassPlugin(modelArgsForPlugin(localPlugin, model, effort), localPlugin, ask)
	case remotePlugin != nil:
		if remotePlugin.Protocol == "acp" {
			if strings.TrimSpace(model) != "" {
				wargs = append(wargs, "--model", strings.TrimSpace(model))
			}
			if strings.TrimSpace(effort) != "" {
				wargs = append(wargs, "--effort", strings.TrimSpace(effort))
			}
			if !ask {
				wargs = append(wargs, "-y")
			}
		}
	default:
		wargs = withBypass(modelArgs(kind, model, effort), kind, ask)
	}

	// started answers whoever is still waiting on the spawn (superSpawn waits
	// a few seconds): a failure it hears it can say at once, as the spawn's
	// own error, instead of as an event after it already said "started".
	started := make(chan error)
	tell := func(err error) bool {
		select {
		case started <- err:
			return true
		default:
			return false
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		bin := workerCollieBin(sp.bin, m, kind)
		var pane, ws string
		var rebound bool
		var err error
		initialPrompt := ""
		if resume == "" {
			initialPrompt = task
		}
		anchor := startAgentAnchor{
			paneID:    prevPane,
			wsID:      prevWS,
			sessionID: firstNonEmpty(resume, prevSess),
			resume:    resume != "",
		}
		launchIn := func(launchDir string) (string, string, bool, error) {
			switch {
			case remotePlugin != nil && remotePlugin.Protocol == "acp":
				args := append(resumeArgs(canon, resume), wargs...)
				p, wsID, e := sp.s.startBridgeAgent(ctx, m.ID, canon, name, launchDir, name, args)
				return p, wsID, false, e
			case remotePlugin != nil && remotePlugin.Protocol == "tui":
				p, wsID, e := sp.s.launchRemoteNodeAgent(ctx, m.ID, canon, name, launchDir, name, resumeArgs(canon, resume), model, effort)
				return p, wsID, false, e
			case localPlugin != nil && localPlugin.Protocol == "tui":
				ov := applyTUIPluginEnv(localPlugin.toLaunchOverride(), localPlugin, model, effort, !ask)
				args := append(resumeArgs(canon, resume), wargs...)
				p, wsID, e := sp.s.startCustomCommandAgentWithPrompt(ctx, "", canon, ov, name, launchDir, name, args, initialPrompt)
				return p, wsID, false, e
			default:
				// codex's resume is a subcommand: it goes first, the flags after it.
				args := append(resumeArgs(canon, resume), wargs...)
				if canon == "claude" {
					// Reporting back is part of the job; don't make it a permission prompt.
					args = append(args, "--allowedTools", strings.Join(collieAllow(bin), ","))
				}
				return sp.s.startAgentWithAnchor(ctx, m.ID, canon, name, launchDir, name, args, initialPrompt, anchor)
			}
		}
		pane, ws, rebound, err = launchIn(dir)
		if err != nil && !m.Local && isMissingDirErr(err) && m.Home != "" && dir != m.Home {
			if ws != "" && ws != prevWS && sp.s != nil && sp.s.herdr != nil {
				closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": ws}, nil)
				closeCancel()
			}
			origDir := dir
			dir = m.Home
			pane, ws, rebound, err = launchIn(dir)
			var retryHE *HerdrError
			if err == nil || (errors.As(err, &retryHE) && retryHE.Code == "agent_not_ready") {
				fbNote := fmt.Sprintf("目录 %s 在 %s 上不存在，已自动回退到家目录 %s", origDir, m.Name, dir)
				log.Printf("spawn: %s: %s", name, fbNote)
				sp.mu.Lock()
				if cur := sp.st.Workers[name]; cur == w {
					w.Cwd = dir
					w.cwdFallbackNote = fbNote
				}
				sp.addEntryLocked("event", thread, name+"："+fbNote, name, "info")
				sp.mu.Unlock()
			}
		}
		var he *HerdrError
		blocked := err != nil && errors.As(err, &he) && he.Code == "agent_not_ready"
		if pane != "" && (err == nil || blocked) {
			sp.s.herdr.RememberRun(pane, model, effort)
		}
		closedFailedWS := false
		if err != nil && !blocked && ws != "" && ws != prevWS && sp.s != nil && sp.s.herdr != nil {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
			cerr := sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": ws}, nil)
			closeCancel()
			if cerr == nil || isHerdrNotFoundErr(cerr) {
				closedFailedWS = true
			} else {
				log.Printf("spawn %s: cleanup failed workspace %s: %v", name, ws, cerr)
			}
		}
		sp.mu.Lock()
		if cur := sp.st.Workers[name]; cur != w || w.Stopped {
			stopped := w.Stopped
			sp.mu.Unlock()
			if ws != "" && !closedFailedWS && (!rebound || stopped) && sp.s != nil && sp.s.herdr != nil {
				sp.s.herdr.Call(context.Background(), "workspace.close", map[string]any{"workspace_id": ws}, nil)
			}
			tell(errors.New("worker stopped"))
			return
		}
		if err != nil && !blocked {
			// Preserve the prior pane/workspace anchor when a spawn/resume fails
			// so a follow-up stop or resume never loses track of the original pane.
			if prevPane != "" || prevWS != "" {
				w.PaneID, w.WorkspaceID = prevPane, prevWS
				if ws != "" && !closedFailedWS {
					w.WorkspaceHistory = appendUniqueWorkspace(w.WorkspaceHistory, ws)
				}
			} else if !closedFailedWS {
				w.PaneID, w.WorkspaceID = pane, ws
				w.WorkspaceHistory = appendUniqueWorkspace(w.WorkspaceHistory, ws)
			}
			w.Status, w.Ended, w.Note = "failed", true, err.Error()
			w.LastError = clip(strings.TrimSpace(err.Error()), 200)
			if w.Session == "" {
				w.StartupFailed = true
			}
			now := time.Now()
			w.IdleSince = &now
			sp.changed()
			sp.mu.Unlock()
			if !tell(err) {
				sp.mu.Lock()
				sp.ingestLocked("worker", thread, name, fmt.Sprintf("worker %s failed to start: %v", name, err), "", "", name)
				sp.mu.Unlock()
			}
			return
		}
		w.PaneID, w.WorkspaceID = pane, ws
		w.WorkspaceHistory = appendUniqueWorkspace(w.WorkspaceHistory, ws)
		if rebound {
			if w.Session == "" && prevSess != "" {
				w.Session = prevSess
			}
			log.Printf("spawn %s: re-bound existing live pane %s (ws %s) on agent_name_taken", name, pane, ws)
		}
		now := time.Now()
		if rebound {
			if sp.noAgent == nil {
				sp.noAgent = map[string]time.Time{}
			}
			sp.noAgent[w.Name] = now
		}
		if sp.workerReadyAt == nil {
			sp.workerReadyAt = map[string]time.Time{}
		}
		sp.initWorkerRetryMapsLocked()
		sp.workerReadyAt[w.Name] = now
		delete(sp.workerMissed, w.Name)
		delete(sp.workerPendingAck, w.Name)
		if resume != "" {
			// Mark resumed baseline before unlocking so startup working->idle
			// jitter cannot settle and replay a prior turn's final reply.
			cp := *w
			sp.mu.Unlock()
			resumeBase := sp.captureLocalWorkerBaseline(ctx, &cp)
			resumeBase.resumed = true
			sp.mu.Lock()
			if cur := sp.st.Workers[name]; cur != w || w.Stopped {
				sp.mu.Unlock()
				tell(errors.New("worker stopped"))
				return
			}
			sp.initWorkerRetryMapsLocked()
			sp.workerBaseline[w.Name] = resumeBase
		} else {
			delete(sp.workerBaseline, w.Name)
		}
		w.Status = "idle"
		if blocked {
			w.Status = "blocked"
		} else {
			w.IdleSince = &now
		}
		sp.changed()
		sp.mu.Unlock()
		tell(nil)
		// The task brief is delivered like any other trigger, so it waits
		// politely if the worker is stuck on a startup dialog.
		sp.Ingest("system", thread, routerName, workerBrief(bin, w), "", name, name)
	}()
	return w, started, nil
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

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

var (
	intentFenceRe     = regexp.MustCompile("(?s)```.*?```")
	intentImgRe       = regexp.MustCompile(`\[image:[^\]]+\]|!\[[^\]\n]*\]\([^)\n]+\)`)
	intentMdLinkRe    = regexp.MustCompile(`\[([^\]\n]+)\]\([^)\n]+\)`)
	intentLeadMdRe    = regexp.MustCompile(`^\s*(?:[#>*•\-]+|\d+[.)])\s+`)
	intentHeadingRe   = regexp.MustCompile(`^\s*(?:#{1,6}\s+.*|\*\*[^*]{1,28}\*\*\s*[:：]?|【[^】]{1,18}】|\[[^\]]{1,18}\])$`)
	intentGoalOnlyRe  = regexp.MustCompile(`(?i)^(?:任务目标|核心目标|目标|任务说明|目的|需求|工作目标|Goal|Objective|Task)\s*[:：]?\s*$`)
	intentSecOnlyRe   = regexp.MustCompile(`(?i)^(?:背景|上下文|约束|注意|安全红线|交付物|要求|前置条件|验收标准|Context|Background|Constraints|Requirements|Deliverables)\s*[:：]?\s*$`)
	intentInlineGoalR = regexp.MustCompile(`(?i)^(?:任务目标|核心目标|目标|任务说明|目的|Goal|Objective)\s*[:：]\s*(.+)$`)
)

// cleanIntentSummary extracts the first meaningful human-readable intent line
// from a worker task brief, skipping Markdown heading shells like "### 目标"
// and bare section headers while promoting the line immediately following a
// goal heading.
func cleanIntentSummary(task string) string {
	raw := strings.TrimSpace(task)
	if raw == "" {
		return ""
	}
	if idx := strings.Index(raw, workerBriefFooterHeading); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	raw = intentFenceRe.ReplaceAllString(raw, " ")
	raw = intentImgRe.ReplaceAllString(raw, " ")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return firstLine(task)
	}
	stripLine := func(line string) string {
		s := intentLeadMdRe.ReplaceAllString(line, "")
		s = intentMdLinkRe.ReplaceAllString(s, "$1")
		s = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "").Replace(s)
		return strings.Join(strings.Fields(s), " ")
	}
	var goalCands, bodyCands []string
	expectGoalNext := false
	for _, rawLine := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		plain := stripLine(trimmed)
		if plain == "" {
			continue
		}
		if m := intentInlineGoalR.FindStringSubmatch(plain); len(m) > 1 && strings.TrimSpace(m[1]) != "" {
			goalCands = append(goalCands, strings.TrimSpace(m[1]))
			expectGoalNext = false
			continue
		}
		isMdHeading := strings.HasPrefix(trimmed, "#") && intentLeadMdRe.MatchString(trimmed)
		if intentGoalOnlyRe.MatchString(plain) {
			expectGoalNext = true
			continue
		}
		if intentSecOnlyRe.MatchString(plain) || (isMdHeading && len([]rune(plain)) <= 16) || intentHeadingRe.MatchString(trimmed) {
			expectGoalNext = false
			continue
		}
		if expectGoalNext {
			goalCands = append(goalCands, plain)
			expectGoalNext = false
		} else {
			bodyCands = append(bodyCands, plain)
		}
	}
	if len(goalCands) > 0 {
		return goalCands[0]
	}
	if len(bodyCands) > 0 {
		return bodyCands[0]
	}
	return firstLine(task)
}

// workerBrief builds the first task prompt handed to a freshly spawned
// Worker. The task body leads; the closing notes are plain, neutral local CLI
// collaboration guidance (keeping the stable "Local collaboration notes" footer
// anchor without bracketed control headers or exfiltration-shaped wording).
func workerBrief(bin string, w *Worker) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	task := strings.TrimSpace(w.Task)
	var b strings.Builder
	b.WriteString(task)
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "%s for worker %q (thread %s):\n", workerBriefFooterHeading, w.Name, w.Thread)
	fmt.Fprintf(&b, "- Optional status update when done: run `%s report` with a brief summary of your result.\n", bin)
	fmt.Fprintf(&b, "- If you are blocked on a user decision or missing access, note it via `%s report` prefixed with BLOCKED: and your suggested option.\n", bin)
	return b.String()
}

func (sp *Super) Report(name, text string) error {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	w := sp.st.Workers[name]
	if w == nil {
		return fmt.Errorf("unknown worker %s", name)
	}
	now := time.Now()
	sp.cancelWorkerRetryLocked(name)
	delete(sp.workerPromptAt, name)
	delete(sp.workerBgCheckAt, name)
	delete(sp.workerPendingAck, name)
	w.LastReport, w.ReportAt = text, now
	w.LastError = ""
	w.RetryCount = 0
	if w.Status == "error" || w.Status == "retrying" || w.Status == "waiting" {
		w.Status = "done"
		t := now
		w.IdleSince = &t
	}
	sp.touchWorkerActivityLocked(name, now, false)
	t := sp.ingestLocked("worker", w.Thread, name, fmt.Sprintf("report from %s:\n%s", name, text), "", "", name)
	e := sp.addEntryLocked("event", w.Thread, name+" 回报："+clip(text, 160), name, "done")
	if t != nil {
		t.Entry = e.ID
	}
	return nil
}

func (sp *Super) workerByPane(pane string) string {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for _, w := range sp.st.Workers {
		if w.PaneID == pane && !w.Ended {
			return w.Name
		}
	}
	return ""
}

// workerLabels returns the display labels of active workers, keyed by pane_id
// and ASCII worker name, so GET /api/state can expose them without holding
// sp.mu across herdr RPCs.
func (sp *Super) workerLabels() (byPane, byName map[string]string) {
	if sp == nil {
		return nil, nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended {
			continue
		}
		lbl := cleanWorkerLabel(w.Label)
		if lbl == "" {
			continue
		}
		if w.PaneID != "" {
			if byPane == nil {
				byPane = map[string]string{}
			}
			byPane[w.PaneID] = lbl
		}
		if w.Name != "" {
			if byName == nil {
				byName = map[string]string{}
			}
			byName[w.Name] = lbl
		}
	}
	return byPane, byName
}

// workerCreatedAt returns the creation timestamps of active workers, keyed by
// pane_id and ASCII worker name, so GET /api/state can expose durable ordering.
func (sp *Super) workerCreatedAt() (byPane, byName map[string]time.Time) {
	if sp == nil {
		return nil, nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.CreatedAt.IsZero() {
			continue
		}
		if w.PaneID != "" {
			if byPane == nil {
				byPane = map[string]time.Time{}
			}
			byPane[w.PaneID] = w.CreatedAt
		}
		if w.Name != "" {
			if byName == nil {
				byName = map[string]time.Time{}
			}
			byName[w.Name] = w.CreatedAt
		}
	}
	return byPane, byName
}

// ---------------------------------------------------------------- watchdog

// watchdog is the external control loop: it restarts the router when work is
// waiting and flags workers that look stuck (screen unchanged while working).
func (sp *Super) watchdog(ctx context.Context, live map[string]liveAgent, routerAlive, routerStale bool) {
	sp.mu.Lock()
	stall := time.Duration(sp.st.Settings.StallMinutes) * time.Minute
	var watch []*Worker
	for _, w := range sp.st.Workers {
		if !w.Ended && w.Status == "working" {
			watch = append(watch, w)
		}
	}
	sp.mu.Unlock()
	for _, w := range watch {
		a, ok := live[w.Name]
		if !ok {
			continue
		}
		res, err := sp.s.herdr.Read(ctx, a.Pane, "detection", "text", 0)
		if err != nil {
			continue
		}
		h := progressHash(res.Text)
		m := sp.lastScreen[w.Name]
		if m.hash != h {
			sp.lastScreen[w.Name] = screenMark{hash: h, since: time.Now()}
			continue
		}
		if !m.flag && stall > 0 && time.Since(m.since) > stall {
			m.flag = true
			sp.lastScreen[w.Name] = m
			sp.Ingest("system", w.Thread, "watchdog",
				fmt.Sprintf("watchdog: worker %s has shown no visible progress for %d min while 'working'. Inspect with `%s show %s`; send guidance, stop it, or tell the human.", w.Name, int(stall.Minutes()), sp.cliBin(), w.Name), "", "", w.Name)
		}
	}
	sp.watchRouter(ctx, live, stall, routerStale)
}

// workerCollieBin is the collie command a worker of kind on machine m is
// told to run: the hub's own binary here, the node's there, and for claude
// under claude-sg the relay shim on the container's PATH.
func workerCollieBin(hubBin string, m *Machine, kind string) string {
	if kinds[kind] == "claude" {
		if m.ClaudeBin != "" {
			return m.ClaudeBin
		}
		if m.Local && claudeSGLauncher() != "" {
			return claudeSGContainerCollie
		}
	}
	switch {
	case m.Local:
		return hubBin
	case m.Bin != "":
		return m.Bin
	}
	return "collie"
}

// watchRouter catches Collie itself hanging mid-turn (a stream that never
// ends, a tool that never returns): nothing but the timer moves on its screen.
// The first time it interrupts and tells Collie to carry on; if that turn
// hangs again, it tells the human instead of looping.
func (sp *Super) watchRouter(ctx context.Context, live map[string]liveAgent, stall time.Duration, routerStale bool) {
	a, ok := live[routerName]
	if !ok || stall <= 0 || a.Status != "working" || routerStale {
		sp.mu.Lock()
		delete(sp.lastScreen, routerName)
		if ok && (a.Status == "done" || a.Status == "idle" || routerStale) {
			sp.routerNudged = false
		}
		sp.mu.Unlock()
		return
	}
	res, err := sp.s.herdr.Read(ctx, a.Pane, "detection", "text", 0)
	if err != nil {
		return
	}
	h := progressHash(res.Text)
	sp.mu.Lock()
	m := sp.lastScreen[routerName]
	if m.hash != h {
		sp.lastScreen[routerName] = screenMark{hash: h, since: time.Now()}
		sp.mu.Unlock()
		return
	}
	if m.flag || time.Since(m.since) < stall {
		sp.mu.Unlock()
		return
	}
	m.flag = true
	sp.lastScreen[routerName] = m
	mins := int(time.Since(m.since).Minutes())
	if sp.routerNudged {
		sp.addEntryLocked("event", mainThread, fmt.Sprintf("Collie 又卡住了（%d 分钟没有动静，自动打断过一次没好）；可以在终端里看看它，或在 自动化 → 设置 里给 Collie 换一个 agent", mins), routerName, "error")
		sp.mu.Unlock()
		return
	}
	sp.routerNudged = true
	sp.addEntryLocked("event", mainThread, fmt.Sprintf("Collie 卡住了 %d 分钟没有动静，已自动打断让它继续", mins), "", "info")
	sp.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": a.Pane, "keys": []string{"esc"}}, nil)
		time.Sleep(2 * time.Second)
		if err := sp.s.herdr.Prompt(ctx, routerName, fmt.Sprintf("%s: nothing on your screen changed for %d min, so Collie interrupted it. Carry on with what you were doing; the events you had are still yours to handle. A command that hangs is a job for a worker: hand it over.", routerRetryMark, mins)); err != nil {
			log.Printf("router nudge: %v", err)
			return
		}
		sp.mu.Lock()
		if sp.routerAskedAt.IsZero() {
			sp.routerAskedAt = time.Now()
		}
		sp.mu.Unlock()
	}()
}

// progressHash fingerprints a pane's screen for the watchdog, leaving out what
// moves on its own while an agent waits: the spinner line ("✻ Thinking… (3m
// 21s · esc to interrupt)", "Working (12s • esc to interrupt)") and numbers.
func progressHash(screen string) string {
	var b strings.Builder
	for _, l := range strings.Split(screen, "\n") {
		if strings.Contains(strings.ToLower(l), "esc to interrupt") || strings.Contains(strings.ToLower(l), "esc to cancel") {
			continue
		}
		b.WriteString(strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) {
				return -1
			}
			return r
		}, l))
		b.WriteByte('\n')
	}
	return fmt.Sprintf("%x", sha1.Sum([]byte(b.String())))
}

// ---------------------------------------------------------------- outbox

func (sp *Super) queueNotifyLocked(role, text, tone string, re *Quote, check bool, opts ...string) {
	hasFeishuWS := sp.feishu != nil && sp.feishu.CanSendFallback()
	if sp.st.Settings.NotifyWebhook == "" && !sp.st.Settings.NotifyLark && !hasFeishuWS {
		return
	}
	if sp.st.Settings.NotifyLevel == "quiet" && role == "collie" && len(opts) == 0 && !check {
		return
	}
	sp.notifyBuf = append(sp.notifyBuf, notice{tone: tone, text: text, re: re, options: opts, check: check})
}

// A notice is one thing to tell you: what Collie said (and what about), or
// what needs you.
type notice struct {
	tone, text      string
	topic           string
	re              *Quote
	options         []string
	check           bool
	entryID         string
	instantSent     bool
	suppressMention bool
}

func (n notice) needsYou() bool {
	return n.tone == "blocked" || len(n.options) > 0 || n.check
}

// quoteLine is a Quote as one line: "你：首页加一个暗色模式…".
func (q *Quote) line() string {
	t := strings.Join(strings.Fields(q.Text), " ")
	return q.Who + "：" + clip(t, 60)
}

// workerChatterRe and workerErrorChatterRe mirror web/app.js CHATTER /
// WORKER_ERR_CHATTER so quotes never target an event row that the main chat
// timeline intentionally hides.
var workerChatterRe = regexp.MustCompile(`\s(完成了一轮|等你确认|已停止|已退出|回来了（herdr 恢复了它的窗格）)$`)
var workerErrorChatterRe = regexp.MustCompile(`\s(?:出错了(?:（已自动重试\s*\d+\s*次）)?[：:]|的\s+\S+\s+没有跑起来（或已退出），任务没发出去)`)

func isVisibleTimelineEvent(e *Entry) bool {
	if e == nil || e.ID == "" || e.Role != "event" {
		return false
	}
	if e.Ref == routerName && e.Tone == "info" {
		return false
	}
	if e.Ref != "" && e.Ref != routerName && (e.Tone == "done" || e.Tone == "info" || e.Tone == "blocked") && workerChatterRe.MatchString(e.Text) {
		return false
	}
	if e.Ref != "" && e.Ref != routerName && e.Tone == "error" && workerErrorChatterRe.MatchString(e.Text) {
		return false
	}
	return true
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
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

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// workerTriggerEntryLocked finds the visible main-chat timeline entry that
// corresponds to a worker trigger (its explicit Report/error event, or for
// older/chatter-only triggers the nearest matching visible event of that worker).
func (sp *Super) workerTriggerEntryLocked(t *Trigger, name string) (string, *Entry) {
	var linked *Entry
	if t.Entry != "" {
		if e := sp.findEntryLocked(t.Entry); e != nil {
			linked = e
			if isVisibleTimelineEvent(e) {
				return e.ID, e
			}
		}
	}
	if name == "" {
		return "", linked
	}
	raw := strings.TrimSpace(t.Text)
	reportBody, isReport := cutPrefixFold(raw, "report from "+name+":")
	reportBody = strings.TrimSpace(reportBody)
	// Worker API/process failures no longer emit visible error rows into
	// chat:main, so only legacy start-failure triggers search for a dedicated
	// Tone=="error" entry; other failure triggers fall through to anchor on the
	// worker's latest visible timeline row at or before the trigger.
	isStartFailure := strings.HasPrefix(raw, "worker "+name+" failed to start:")
	sameThread := func(e *Entry) bool {
		if t.Thread == "" || e.Thread == "" {
			return true
		}
		return e.Thread == t.Thread
	}

	if isReport {
		wantPrefix := name + " 回报："
		wantClip := clip(reportBody, 160)
		var best *Entry
		var bestDiff time.Duration
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			e := sp.st.Entries[i]
			if !isVisibleTimelineEvent(e) || e.Ref != name || e.Tone != "done" || !strings.HasPrefix(e.Text, wantPrefix) || !sameThread(e) {
				continue
			}
			gotBody := strings.TrimPrefix(e.Text, wantPrefix)
			exact := wantClip != "" && gotBody == wantClip
			if !t.At.IsZero() && !e.At.IsZero() {
				diff := absDuration(e.At.Sub(t.At))
				if diff <= 10*time.Second && (best == nil || diff < bestDiff) {
					best, bestDiff = e, diff
					if exact && diff <= 2*time.Second {
						break
					}
				}
			} else if exact {
				return e.ID, e
			} else if best == nil {
				best = e
			}
		}
		if best != nil {
			return best.ID, best
		}
	}

	if isStartFailure {
		var best *Entry
		var bestDiff time.Duration
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			e := sp.st.Entries[i]
			if !isVisibleTimelineEvent(e) || e.Ref != name || e.Tone != "error" || !sameThread(e) {
				continue
			}
			if !t.At.IsZero() && !e.At.IsZero() {
				diff := absDuration(e.At.Sub(t.At))
				if diff <= 10*time.Second && (best == nil || diff < bestDiff) {
					best, bestDiff = e, diff
				}
			} else if best == nil {
				best = e
				break
			}
		}
		if best != nil {
			return best.ID, best
		}
	}

	// Chatter-only triggers (finished a turn, blocked dialog, exited, watchdog)
	// have no dedicated visible timeline row: anchor to the worker's latest
	// visible event (typically its spawn line) at or before the trigger.
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if !isVisibleTimelineEvent(e) || e.Ref != name || !sameThread(e) {
			continue
		}
		if !t.At.IsZero() && !e.At.IsZero() && e.At.After(t.At.Add(2*time.Second)) {
			continue
		}
		if linked == nil {
			linked = e
		}
		return e.ID, linked
	}
	return "", linked
}

func cleanWorkerEventText(text, name string) string {
	s := strings.TrimSpace(text)
	if name == "" {
		return s
	}
	for _, p := range []string{name + " 回报：", name + " 的 ", name + " "} {
		if strings.HasPrefix(s, p) {
			return strings.TrimSpace(strings.TrimPrefix(s, p))
		}
	}
	return s
}

func workerQuoteText(t *Trigger, linked *Entry, w *Worker, name string) string {
	raw := strings.TrimSpace(t.Text)
	if raw != "" {
		if body, ok := cutPrefixFold(raw, "report from "+name+":"); ok {
			if body = strings.TrimSpace(body); body != "" {
				return clip(body, 600)
			}
		}
		if body, ok := cutPrefixFold(raw, "worker "+name+" finished a turn. Last message:"); ok {
			body = strings.TrimSpace(body)
			if body != "" && body != "(no output captured)" {
				return clip(body, 600)
			}
			return "完成了一轮"
		}
		if body, ok := cutPrefixFold(raw, "worker "+name+" stopped on an error from its agent, not because it was done:"); ok {
			if i := strings.Index(body, "\nLast message before it:"); i >= 0 {
				body = body[:i]
			}
			if body = strings.TrimSpace(body); body != "" {
				return clip("出错了："+body, 600)
			}
			return "出错了"
		}
		if strings.HasPrefix(raw, "worker "+name+" is BLOCKED on a dialog") {
			body := ""
			if _, after, ok := strings.Cut(raw, "Screen:\n"); ok {
				body = after
				if i := strings.Index(body, "\nIf the answer follows"); i >= 0 {
					body = body[:i]
				}
				body = strings.TrimSpace(body)
			}
			if body != "" && body != "(no output captured)" {
				return clip("等你确认："+body, 600)
			}
			return "等你确认"
		}
		if body, ok := cutPrefixFold(raw, "worker "+name+" failed to start:"); ok {
			if body = strings.TrimSpace(body); body != "" {
				return clip("启动失败："+body, 600)
			}
			return "启动失败"
		}
		if strings.HasPrefix(raw, "worker "+name+" failed:") {
			if linked != nil && linked.Tone == "error" && strings.TrimSpace(linked.Text) != "" {
				return clip(cleanWorkerEventText(linked.Text, name), 600)
			}
			body := raw
			if i := strings.Index(body, "\nFix the cause"); i >= 0 {
				body = body[:i]
			}
			return clip(strings.TrimSpace(strings.TrimPrefix(body, "worker "+name+" ")), 600)
		}
		if strings.HasPrefix(raw, "worker "+name+" exited") {
			return "已退出"
		}
		if strings.HasPrefix(raw, "worker "+name+" is back") {
			return "回来了（herdr 恢复了它的窗格）"
		}
		if t.From == "watchdog" && strings.HasPrefix(raw, "watchdog:") {
			body := strings.TrimSpace(strings.TrimPrefix(raw, "watchdog:"))
			if i := strings.Index(body, " Inspect with"); i >= 0 {
				body = body[:i]
			}
			if body != "" {
				return clip(strings.TrimSpace(body), 600)
			}
		}
		if t.Source == "system" && t.From == routerName && w != nil && strings.TrimSpace(w.Task) != "" {
			// The spawn brief wraps the clean task in collaboration notes
			// (legacy role-override wording or the new task-first footer):
			// quote the worker's task itself for the sidebar/timeline.
			if strings.HasPrefix(raw, "You are worker ") || strings.Contains(raw, workerBriefFooterMarker) {
				return clip(strings.TrimSpace(w.Task), 600)
			}
		}
		return clip(raw, 600)
	}
	if linked != nil && linked.Tone != "spawn" && strings.TrimSpace(linked.Text) != "" {
		return clip(cleanWorkerEventText(linked.Text, name), 600)
	}
	if w != nil && strings.TrimSpace(w.Task) != "" {
		return clip(strings.TrimSpace(w.Task), 600)
	}
	return ""
}

// quoteLocked finds what a reply's --re points at: an event Collie was given
// (#t942), or an entry. Unknown ids give nil: the reply goes out anyway.
func (sp *Super) quoteLocked(id string) *Quote {
	id = strings.TrimPrefix(strings.TrimSpace(id), "#")
	if id == "" {
		return nil
	}
	entryQuote := func(eid string, allowAny bool) *Quote {
		e := sp.findEntryLocked(eid)
		if e == nil {
			return nil
		}
		if e.Role == "user" {
			sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
			return &Quote{
				Entry:         e.ID,
				Who:           "你",
				Text:          humanText(e.Text),
				SourceLabel:   sm.Label,
				SourceURL:     sm.URL,
				SourceHandoff: sm.Handoff,
			}
		}
		if !allowAny {
			return nil
		}
		if e.Role == "collie" {
			sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
			return &Quote{
				Entry:         e.ID,
				Who:           "Collie",
				Text:          clip(e.Text, 600),
				SourceLabel:   sm.Label,
				SourceURL:     sm.URL,
				SourceHandoff: sm.Handoff,
			}
		}
		if e.Role == "event" {
			who, worker, text := "事件", "", strings.TrimSpace(e.Text)
			if e.Ref != "" && !strings.HasPrefix(e.Ref, "h:") && !strings.HasPrefix(e.Ref, "peer:") && !strings.HasPrefix(e.Ref, "peer-req:") {
				who = e.Ref
				if e.Ref != routerName {
					worker = e.Ref
				}
				text = cleanWorkerEventText(e.Text, e.Ref)
			}
			targetID := ""
			if isVisibleTimelineEvent(e) {
				targetID = e.ID
			} else if worker != "" {
				targetID, _ = sp.workerTriggerEntryLocked(&Trigger{Thread: e.Thread, At: e.At}, worker)
			}
			return &Quote{Entry: targetID, Worker: worker, Who: who, Text: clip(text, 600)}
		}
		return nil
	}
	if q := entryQuote(id, true); q != nil {
		return q
	}
	t := sp.findTriggerLocked(id)
	if t == nil {
		return nil
	}
	switch t.Source {
	case "chat":
		if q := entryQuote(t.Ref, false); q != nil {
			return q
		}
		if e := sp.findEntryLocked(t.Ref); e != nil && e.Role == "collie" && e.Pick != nil && e.Pick.State == "picked" && e.Pick.Text != "" {
			return &Quote{Entry: e.ID, Who: "你选择了", Text: "「" + e.Pick.Text + "」"}
		}
		return &Quote{Who: "你", Text: humanText(t.Text)}
	case "timer":
		return &Quote{Who: "定时", Text: t.Text}
	case "webhook:feishu":
		if strings.HasPrefix(strings.TrimSpace(t.Text), feishuGroupFeedbackTag) {
			who := "群反馈"
			if from := strings.TrimSpace(t.From); from != "" {
				who = "群反馈·" + from
			}
			body := strings.TrimSpace(t.Text)
			if idx := strings.Index(body, "\n反馈内容：\n"); idx >= 0 {
				body = strings.TrimSpace(body[idx+len("\n反馈内容：\n"):])
			}
			for _, cut := range []string{"\n\n[群聊最近上下文]", "\n\n[受控回群"} {
				if idx := strings.Index(body, cut); idx >= 0 {
					body = strings.TrimSpace(body[:idx])
				}
			}
			return &Quote{Who: who, Text: clip(oneLine(body), 300)}
		}
	}
	if strings.HasPrefix(t.Source, "peer:") {
		if q := formatPeerTriggerQuote(t); q != nil {
			return q
		}
	}
	name := t.Ref
	if name == "" {
		name = t.From
	}
	w := sp.st.Workers[name]
	if w != nil || (t.Source == "worker" && name != "") {
		entryID, linked := sp.workerTriggerEntryLocked(t, name)
		text := workerQuoteText(t, linked, w, name)
		if text == "" {
			return nil
		}
		return &Quote{Entry: entryID, Worker: name, Who: name, Text: text}
	}
	return nil
}

func (sp *Super) entryOriginFromTriggerLocked(t *Trigger, depth int) string {
	if t == nil || depth > 4 {
		return ""
	}
	switch t.Source {
	case "chat":
		if eid := strings.TrimSpace(t.Ref); eid != "" {
			return eid
		}
		if eid := strings.TrimSpace(t.Entry); eid != "" {
			return eid
		}
		return ""
	case "worker":
		name := strings.TrimSpace(t.Ref)
		if name == "" {
			name = strings.TrimSpace(t.From)
		}
		if name != "" {
			if w := sp.st.Workers[name]; w != nil && strings.TrimSpace(w.OriginEntry) != "" {
				return strings.TrimSpace(w.OriginEntry)
			}
		}
		return ""
	default:
		return ""
	}
}

func (sp *Super) resolveSpawnOriginLocked(thread, name, by, resume, explicitOrigin string) string {
	explicitOrigin = strings.TrimSpace(explicitOrigin)
	var prevOrigin string
	if resume != "" {
		if old := sp.st.Workers[name]; old != nil && strings.TrimSpace(old.OriginEntry) != "" {
			prevOrigin = strings.TrimSpace(old.OriginEntry)
		} else {
			var best *Worker
			for _, cand := range sp.st.Workers {
				if cand == nil || cand.Session != resume || strings.TrimSpace(cand.OriginEntry) == "" {
					continue
				}
				if best == nil || cand.CreatedAt.After(best.CreatedAt) || (cand.CreatedAt.Equal(best.CreatedAt) && cand.Name < best.Name) {
					best = cand
				}
			}
			if best != nil {
				prevOrigin = strings.TrimSpace(best.OriginEntry)
			}
		}
	}
	switch {
	case explicitOrigin != "":
		return sp.resolveExplicitOriginLocked(explicitOrigin)
	case by == "" || by == routerName:
		if captured, _ := sp.captureActiveOriginLocked(thread); captured != "" {
			return captured
		}
		// On resume without an explicit --origin, keep the worker's prior
		// origin whenever auto-capture returns empty (e.g. a multi-topic
		// router batch hitting the ambiguity guard or a non-chat turn) so
		// existing topic ownership is never silently wiped out.
		return prevOrigin
	default:
		return prevOrigin
	}
}

func (sp *Super) workerTopicLocked(name string) string {
	if sp == nil || sp.st == nil || name == "" {
		return ""
	}
	w := sp.st.Workers[name]
	if w == nil {
		return ""
	}
	if tp := cleanTopic(w.Topic); tp != "" {
		return tp
	}
	if orig := sp.findEntryLocked(w.OriginEntry); orig != nil {
		return cleanTopic(orig.Topic)
	}
	return ""
}

// effectiveEntryTopicDisplayLocked resolves e's display topic title (preserving
// original casing after cleanTopic) by checking e.Topic first, then its quoted
// or referenced worker's topic (and OriginEntry), then walking its Re.Entry and
// pre-resolved origin chain (cycle-safe, bounded depth). Returns "" when untagged.
func (sp *Super) effectiveEntryTopicDisplayLocked(e *Entry) string {
	if e == nil {
		return ""
	}
	if tp := cleanTopic(e.Topic); tp != "" {
		return tp
	}
	if sp == nil || sp.st == nil {
		return ""
	}
	seenEntries := map[string]bool{}
	if e.ID != "" {
		seenEntries[e.ID] = true
	}
	seenWorkers := map[string]bool{}

	var walkEntry func(cur *Entry, depth int) string
	walkWorker := func(name string, depth int) string {
		name = strings.TrimSpace(name)
		if name == "" || depth > 64 || seenWorkers[name] {
			return ""
		}
		seenWorkers[name] = true
		w := sp.st.Workers[name]
		if w == nil {
			return ""
		}
		if tp := cleanTopic(w.Topic); tp != "" {
			return tp
		}
		if origID := strings.TrimSpace(w.OriginEntry); origID != "" && !seenEntries[origID] {
			seenEntries[origID] = true
			if orig := sp.findEntryLocked(origID); orig != nil {
				return walkEntry(orig, depth+1)
			}
		}
		return ""
	}
	walkEntry = func(cur *Entry, depth int) string {
		if cur == nil || depth > 64 {
			return ""
		}
		if tp := cleanTopic(cur.Topic); tp != "" {
			return tp
		}
		if cur.Re != nil && cur.Re.Worker != "" {
			if tp := walkWorker(cur.Re.Worker, depth+1); tp != "" {
				return tp
			}
		}
		if cur.Role == "event" && cur.Ref != "" && cur.Ref != routerName &&
			!strings.HasPrefix(cur.Ref, "h:") &&
			!strings.HasPrefix(cur.Ref, "peer:") &&
			!strings.HasPrefix(cur.Ref, "peer-req:") {
			if tp := walkWorker(cur.Ref, depth+1); tp != "" {
				return tp
			}
		}
		if cur.Re != nil && cur.Re.Entry != "" && !seenEntries[cur.Re.Entry] {
			seenEntries[cur.Re.Entry] = true
			if parent := sp.findEntryLocked(cur.Re.Entry); parent != nil {
				if tp := walkEntry(parent, depth+1); tp != "" {
					return tp
				}
			}
		}
		for _, oid := range cur.feishuOriginChain {
			oid = strings.TrimSpace(oid)
			if oid == "" || seenEntries[oid] {
				continue
			}
			seenEntries[oid] = true
			if orig := sp.findEntryLocked(oid); orig != nil {
				if tp := walkEntry(orig, depth+1); tp != "" {
					return tp
				}
			}
		}
		return ""
	}
	return walkEntry(e, 0)
}

func (sp *Super) effectiveEntryTopicDisplay(e *Entry) string {
	if e == nil {
		return ""
	}
	if tp := cleanTopic(e.Topic); tp != "" {
		return tp
	}
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.effectiveEntryTopicDisplayLocked(e)
}

func (sp *Super) workerEventTopicLocked(source, from, ref string) string {
	switch {
	case source == "worker":
		name := strings.TrimSpace(ref)
		if name == "" {
			name = strings.TrimSpace(from)
		}
		return sp.workerTopicLocked(name)
	case source == "system" && from == "watchdog":
		return sp.workerTopicLocked(strings.TrimSpace(ref))
	default:
		return ""
	}
}

func (sp *Super) resolveSpawnTopicLocked(name, resume, originEntry, explicitTopic string) string {
	if tp := cleanTopic(explicitTopic); tp != "" {
		return tp
	}
	if resume != "" {
		if old := sp.st.Workers[name]; old != nil {
			if tp := cleanTopic(old.Topic); tp != "" {
				return tp
			}
		}
		var best *Worker
		for _, cand := range sp.st.Workers {
			if cand == nil || cand.Session != resume || cleanTopic(cand.Topic) == "" {
				continue
			}
			if best == nil || cand.CreatedAt.After(best.CreatedAt) || (cand.CreatedAt.Equal(best.CreatedAt) && cand.Name < best.Name) {
				best = cand
			}
		}
		if best != nil {
			return cleanTopic(best.Topic)
		}
	}
	if originEntry != "" {
		if orig := sp.findEntryLocked(originEntry); orig != nil {
			if tp := cleanTopic(orig.Topic); tp != "" {
				return tp
			}
		}
	}
	return ""
}

// bindEntryTopicLocked attaches topic to an existing user/collie entry only
// when it has no explicit topic yet. Uses copy-on-write on sp.st.Entries so
// concurrent JSON marshaling of a previous superView stays race-free.
func (sp *Super) bindEntryTopicLocked(eid, topic string) bool {
	eid = strings.TrimSpace(eid)
	topic = cleanTopic(topic)
	if eid == "" || topic == "" {
		return false
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || e.ID != eid {
			continue
		}
		if (e.Role != "user" && e.Role != "collie") || cleanTopic(e.Topic) != "" {
			return false
		}
		cp := *e
		cp.Topic = topic
		sp.st.Entries[i] = &cp
		if sp.pinnedCache != nil {
			if _, ok := sp.pinnedCache[eid]; ok {
				sp.pinnedCache[eid] = &cp
			}
		}
		sp.dirty = true
		if cp.Role == "user" && cp.Re == nil {
			sp.recedeAdjacentOptionForEntryLocked(cp.ID)
		}
		return true
	}
	if sp.db != nil {
		if e := loadEntryByID(sp.db, eid); e != nil {
			if (e.Role != "user" && e.Role != "collie") || cleanTopic(e.Topic) != "" {
				return false
			}
			e.Topic = topic
			_ = upsertEntryClaps(sp.db, e)
			if sp.pinnedCache != nil {
				if _, ok := sp.pinnedCache[eid]; ok {
					cp := *e
					sp.pinnedCache[eid] = &cp
				}
			}
			return true
		}
	}
	return false
}

func (sp *Super) resolveExplicitOriginLocked(raw string) string {
	id := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if id == "" {
		return ""
	}
	if e := sp.findEntryLocked(id); e != nil {
		switch e.Role {
		case "user", "collie":
			return e.ID
		case "event":
			if e.Ref != "" && e.Ref != routerName &&
				!strings.HasPrefix(e.Ref, "h:") &&
				!strings.HasPrefix(e.Ref, "peer:") &&
				!strings.HasPrefix(e.Ref, "peer-req:") {
				if w := sp.st.Workers[e.Ref]; w != nil && strings.TrimSpace(w.OriginEntry) != "" {
					return strings.TrimSpace(w.OriginEntry)
				}
			}
			return ""
		}
	}
	if t := sp.findTriggerLocked(id); t != nil {
		return sp.entryOriginFromTriggerLocked(t, 0)
	}
	if isValidEntryID(id) {
		return id
	}
	return ""
}

func (sp *Super) captureActiveOriginLocked(thread string) (string, bool) {
	wantThread := normalizeThreadID(thread)
	sameThread := func(t *Trigger) bool {
		return t != nil && normalizeThreadID(t.Thread) == wantThread
	}
	// 1. Deterministic pass-through from the Router's active/latest delivered turn:
	//    capture automatically ONLY when the turn's triggers on this thread map to
	//    a single unambiguous origin entry. If multiple distinct origins share the
	//    same turn batch, refuse to guess — leave topic ownership to explicit
	//    --origin / --re from the Router model (falling back safely to main chat).
	if len(sp.routerTurnTriggers) > 0 {
		foundOnThread := false
		var uniqueOrigin string
		ambiguous := false
		hasUnattributed := false
		for _, tid := range sp.routerTurnTriggers {
			t := sp.findTriggerLocked(tid)
			if !sameThread(t) {
				continue
			}
			foundOnThread = true
			eid := sp.entryOriginFromTriggerLocked(t, 0)
			if eid == "" {
				// A timer/system/unattributed trigger shares this Router batch
				// with human messages: never guess that replies/spawns belong
				// solely to the human message's origin.
				hasUnattributed = true
				continue
			}
			if uniqueOrigin == "" {
				uniqueOrigin = eid
			} else if uniqueOrigin != eid {
				ambiguous = true
				break
			}
		}
		if foundOnThread {
			if !ambiguous && !hasUnattributed && uniqueOrigin != "" {
				return uniqueOrigin, false
			}
			return "", true
		}
	}
	// 2. Cold fallback right after a Hub restart (before the next deliver call)
	//    or direct Spawn without a live Router loop: check the latest delivered
	//    trigger on this thread, or if none has been delivered yet, pass through
	//    ONLY when queued triggers on this thread point to one unambiguous origin.
	var latestDelivered *Trigger
	var uniqueQueued string
	queuedAmbiguous := false
	queuedHasUnattributed := false
	hasQueued := false
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if !sameThread(t) || t.Status == "ignored" {
			continue
		}
		if t.Status == "delivered" {
			latestDelivered = t
			break
		}
		if t.Status == "queued" {
			hasQueued = true
			if eid := sp.entryOriginFromTriggerLocked(t, 0); eid != "" {
				if uniqueQueued == "" {
					uniqueQueued = eid
				} else if uniqueQueued != eid {
					queuedAmbiguous = true
				}
			} else {
				queuedHasUnattributed = true
			}
		}
	}
	if latestDelivered != nil {
		if eid := sp.entryOriginFromTriggerLocked(latestDelivered, 0); eid != "" {
			return eid, false
		}
		return "", true
	}
	if hasQueued {
		if !queuedAmbiguous && !queuedHasUnattributed && uniqueQueued != "" {
			return uniqueQueued, false
		}
		return "", true
	}
	return "", false
}

// originEntryChainLocked returns candidate chat entry IDs to inspect when
// routing a reply back to its originating external topic (ordered most-specific
// first, deduplicated). It walks worker reports through worker.OriginEntry and
// Collie reply chains without ever walking past a human ("user") entry.
func (sp *Super) originEntryChainLocked(re *Quote, reID string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}

	var walkQuote func(q *Quote, depth int)
	var walkEntry func(eid string, depth int)

	walkWorker := func(name string, depth int) {
		name = strings.TrimSpace(name)
		if name == "" || depth > 6 {
			return
		}
		if w := sp.st.Workers[name]; w != nil && strings.TrimSpace(w.OriginEntry) != "" {
			orig := strings.TrimSpace(w.OriginEntry)
			add(orig)
			walkEntry(orig, depth+1)
		}
	}

	walkEntry = func(eid string, depth int) {
		eid = strings.TrimSpace(eid)
		if eid == "" || depth > 6 {
			return
		}
		e := sp.findEntryLocked(eid)
		if e == nil {
			return
		}
		switch e.Role {
		case "user":
			// Stop at leaf human messages so a Web UI message quoting a Feishu
			// message cannot inherit that Feishu group/topic route.
			return
		case "event":
			if e.Ref != "" && e.Ref != routerName &&
				!strings.HasPrefix(e.Ref, "h:") &&
				!strings.HasPrefix(e.Ref, "peer:") &&
				!strings.HasPrefix(e.Ref, "peer-req:") {
				walkWorker(e.Ref, depth+1)
			}
		case "collie":
			if e.Re != nil {
				walkQuote(e.Re, depth+1)
			}
		}
	}

	walkQuote = func(q *Quote, depth int) {
		if q == nil || depth > 6 {
			return
		}
		if q.Entry != "" {
			add(q.Entry)
		}
		if q.Worker != "" {
			walkWorker(q.Worker, depth+1)
		}
		if q.Entry != "" {
			walkEntry(q.Entry, depth+1)
		}
	}

	if re != nil {
		walkQuote(re, 0)
	}
	if tid := strings.TrimPrefix(strings.TrimSpace(reID), "#"); tid != "" {
		if t := sp.findTriggerLocked(tid); t != nil {
			switch t.Source {
			case "chat":
				if t.Ref != "" {
					add(t.Ref)
					walkEntry(t.Ref, 1)
				}
			case "worker":
				name := strings.TrimSpace(t.Ref)
				if name == "" {
					name = strings.TrimSpace(t.From)
				}
				walkWorker(name, 1)
			}
		}
	}
	return out
}

func (sp *Super) originEntryChain(e *Entry) []string {
	if sp == nil || e == nil || e.Re == nil {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.originEntryChainLocked(e.Re, "")
}

func (sp *Super) isLinkedToEntryLocked(entryID, targetID string) bool {
	if entryID == "" || targetID == "" {
		return false
	}
	if entryID == targetID {
		return true
	}
	cur := entryID
	for steps := 0; steps < 8 && cur != ""; steps++ {
		ent := sp.findEntryLocked(cur)
		if ent == nil || ent.Re == nil || ent.Re.Entry == "" {
			return false
		}
		if ent.Re.Entry == targetID {
			return true
		}
		cur = ent.Re.Entry
	}
	return false
}

func isExternalEntry(e *Entry) bool {
	if e == nil {
		return false
	}
	return cleanSourceURL(e.SourceURL) != "" || strings.TrimSpace(e.Channel) != "" || cleanSourceLabel(e.SourceLabel) != ""
}

// topicConflictsWithExternalEntryLocked reports whether an explicit reply
// --topic conflicts with attaching or backbinding an external human message
// target when --re was omitted:
//   - Always conflicts when target (or a quoted ancestor of target) already
//     carries a different topic.
//   - Allows a brand-new topic title that does not exist on other entries or
//     workers, or a topic already linked to target.
//   - When tp already exists elsewhere (e.g. an ongoing Web UI / worker /
//     other-group topic), conflicts unless an existing entry/origin in topic tp
//     shares target's external source (same Feishu chat/thread or external
//     source label/URL).
func (sp *Super) topicConflictsWithExternalEntryLocked(tp string, target *Entry) bool {
	tpKey := normalizeTopicKey(tp)
	if tpKey == "" || target == nil {
		return false
	}
	if targetKey := normalizeTopicKey(target.Topic); targetKey != "" {
		return targetKey != tpKey
	}
	if target.Re != nil && target.Re.Entry != "" {
		cur := target.Re.Entry
		for steps := 0; steps < 8 && cur != ""; steps++ {
			anc := sp.findEntryLocked(cur)
			if anc == nil {
				break
			}
			if ancKey := normalizeTopicKey(anc.Topic); ancKey != "" {
				return ancKey != tpKey
			}
			if anc.Re == nil {
				break
			}
			cur = anc.Re.Entry
		}
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || e.ID == target.ID {
			continue
		}
		if normalizeTopicKey(e.Topic) == tpKey && sp.isLinkedToEntryLocked(e.ID, target.ID) {
			return false
		}
	}

	targetLabel := cleanSourceLabel(target.SourceLabel)
	targetURL := cleanSourceURL(target.SourceURL)
	targetChannel := strings.TrimSpace(target.Channel)
	var targetFeishuRoute feishuRoute
	hasTargetFeishuRoute := false
	if targetChannel == feishuKind && sp.feishu != nil {
		targetFeishuRoute, hasTargetFeishuRoute = sp.feishu.lookupFirstOrigin([]string{target.ID}, "")
	}

	sharesExternalSource := func(e *Entry) bool {
		if e == nil {
			return false
		}
		eLabel := cleanSourceLabel(e.SourceLabel)
		eURL := cleanSourceURL(e.SourceURL)
		if eLabel == "" && e.Re != nil {
			eLabel = cleanSourceLabel(e.Re.SourceLabel)
		}
		if eURL == "" && e.Re != nil {
			eURL = cleanSourceURL(e.Re.SourceURL)
		}
		eChannel := strings.TrimSpace(e.Channel)
		if eChannel == "" && e.Re != nil && e.Re.Entry != "" {
			if ref := sp.findEntryLocked(e.Re.Entry); ref != nil {
				eChannel = strings.TrimSpace(ref.Channel)
			}
		}
		if targetChannel != "" && eChannel != "" && targetChannel != eChannel {
			return false
		}
		if hasTargetFeishuRoute && sp.feishu != nil {
			var cands []string
			if e.ID != "" {
				cands = append(cands, e.ID)
			}
			if e.Re != nil && e.Re.Entry != "" {
				cands = append(cands, e.Re.Entry)
			}
			if er, ok := sp.feishu.lookupFirstOrigin(cands, ""); ok {
				if er.chatID != targetFeishuRoute.chatID {
					return false
				}
				if targetFeishuRoute.threadID != "" && er.threadID != "" && er.threadID != targetFeishuRoute.threadID {
					return false
				}
				return true
			}
		}
		if targetLabel != "" && eLabel != "" {
			if targetChannel != "" && eChannel == "" && eURL == "" {
				return false
			}
			return strings.EqualFold(targetLabel, eLabel)
		}
		if targetURL != "" && eURL != "" {
			return targetURL == eURL
		}
		return false
	}

	existsElsewhere := false
	matchedSource := false
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || e.ID == target.ID || sp.isLinkedToEntryLocked(e.ID, target.ID) {
			continue
		}
		if normalizeTopicKey(e.Topic) != tpKey {
			continue
		}
		existsElsewhere = true
		if sharesExternalSource(e) {
			matchedSource = true
			break
		}
	}
	if !matchedSource {
		for _, w := range sp.st.Workers {
			if w == nil {
				continue
			}
			if w.OriginEntry != "" && sp.isLinkedToEntryLocked(w.OriginEntry, target.ID) {
				continue
			}
			if normalizeTopicKey(w.Topic) != tpKey {
				continue
			}
			existsElsewhere = true
			if w.OriginEntry != "" {
				if orig := sp.findEntryLocked(w.OriginEntry); orig != nil && sharesExternalSource(orig) {
					matchedSource = true
					break
				}
			}
		}
	}
	if !existsElsewhere && sp.db != nil && len(sp.st.Entries) >= 600 {
		for _, activeTp := range sp.recentActiveTopicsLocked(time.Now()) {
			if normalizeTopicKey(activeTp) == tpKey {
				existsElsewhere = true
				break
			}
		}
	}
	return existsElsewhere && !matchedSource
}

// captureDeliveredReplyOriginLocked resolves the unambiguous origin entry of
// the Router's active/latest delivered turn on thread for unquoted --topic
// backbinding. Unlike captureActiveOriginLocked (which keeps a cold-start
// queued fallback for direct Spawn), replies NEVER backbind to queued /
// undelivered triggers, NEVER guess across mixed batches, and refuse to
// cross-tag an external entry with an unrelated existing topic.
func (sp *Super) captureDeliveredReplyOriginLocked(thread, replyTopic string) string {
	if len(sp.routerTurnTriggers) == 0 {
		return ""
	}
	wantThread := normalizeThreadID(thread)
	tp := cleanTopic(replyTopic)
	var uniqueOrigin string
	for _, tid := range sp.routerTurnTriggers {
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Status == "ignored" {
			continue
		}
		if t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			continue
		}
		if normalizeThreadID(t.Thread) != wantThread {
			return ""
		}
		if tp != "" && (t.Source == "worker" || (t.Source == "system" && t.From == "watchdog")) {
			wTopic := cleanTopic(t.Topic)
			if wTopic == "" {
				wTopic = sp.workerEventTopicLocked(t.Source, t.From, t.Ref)
			}
			if topicsConflict(wTopic, tp) {
				return ""
			}
		}
		eid := sp.entryOriginFromTriggerLocked(t, 0)
		if eid == "" {
			return ""
		}
		if uniqueOrigin == "" {
			uniqueOrigin = eid
		} else if uniqueOrigin != eid {
			return ""
		}
	}
	if uniqueOrigin == "" {
		return ""
	}
	ref := sp.findEntryLocked(uniqueOrigin)
	if ref == nil || (ref.Role != "user" && ref.Role != "collie") {
		return ""
	}
	if tp != "" {
		if topicsConflict(ref.Topic, tp) {
			return ""
		}
		if ref.Re != nil && ref.Re.Entry != "" {
			cur := ref.Re.Entry
			for steps := 0; steps < 8 && cur != ""; steps++ {
				anc := sp.findEntryLocked(cur)
				if anc == nil {
					break
				}
				if cleanTopic(anc.Topic) != "" {
					if topicsConflict(anc.Topic, tp) {
						return ""
					}
					break
				}
				if anc.Re == nil {
					break
				}
				cur = anc.Re.Entry
			}
		}
		if isExternalEntry(ref) && sp.topicConflictsWithExternalEntryLocked(tp, ref) {
			return ""
		}
	}
	return ref.ID
}

// autoExternalSourceQuoteLocked implements a conservative fallback for unquoted
// Collie replies (`collie reply` without --re) in chat:main. When the router
// omits --re while answering an external inbound message carrying a valid
// source_url, this inherits its quote so the UI Copy & open button resolves.
//
// Guardrails against false attachment:
//   - Only inspects chat:main (caller guarantees empty reID and own src.URL).
//   - Stops at the very latest human (`role == "user"`) entry in chat:main; if
//     that entry is in-place or lacks a valid source_url, returns nil (never
//     skips past a newer non-external human message to an older external one).
//   - Enforces autoSourceReMaxAge so stale external messages are never linked.
//   - Hard prerequisite 1: latestUser's chat trigger (or a silent option pick
//     trigger linked to latestUser) MUST actually be delivered into the current
//     sp.routerTurnTriggers batch; freshly queued / undelivered external
//     messages are never stolen by an in-flight earlier turn.
//   - Hard prerequisite 2: rejects when sp.routerTurnTriggers contains only
//     non-human triggers or any conflicting trigger in the same batch (timer,
//     routine, webhook, peer, unrelated chat, or unrelated worker/watchdog),
//     when an unrelated silent option pick or delivered trigger supersedes
//     latestUser, or when replyTopic points to an unrelated existing topic.
func (sp *Super) autoExternalSourceQuoteLocked(now time.Time, replyTopic string) *Quote {
	if len(sp.routerTurnTriggers) == 0 {
		return nil
	}
	var latestUser *Entry
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || normalizeThreadID(e.Thread) != mainThread {
			continue
		}
		if e.Role == "user" {
			latestUser = e
			break
		}
	}
	if latestUser == nil || latestUser.ID == "" || latestUser.InPlace {
		return nil
	}
	sm := cleanSourceMeta(SourceMeta{
		Label:   latestUser.SourceLabel,
		URL:     latestUser.SourceURL,
		Handoff: latestUser.SourceHandoff,
	})
	if sm.URL == "" {
		return nil
	}
	if !now.IsZero() && !latestUser.At.IsZero() && now.Sub(latestUser.At) > autoSourceReMaxAge {
		return nil
	}

	isLinkedToLatestUser := func(entryID string) bool {
		return sp.isLinkedToEntryLocked(entryID, latestUser.ID)
	}

	// Guard against a silent --opt pick on an unrelated earlier card after latestUser.
	if !latestUser.At.IsZero() {
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			e := sp.st.Entries[i]
			if e == nil || e.Role != "collie" || normalizeThreadID(e.Thread) != mainThread {
				continue
			}
			if e.Pick == nil || (e.Pick.State != "picked" && e.Pick.State != "custom") {
				continue
			}
			if !e.Pick.At.IsZero() && e.Pick.At.After(latestUser.At) && !isLinkedToLatestUser(e.ID) {
				return nil
			}
		}
	}

	// Locate latestUser's chat trigger in sp.st.Triggers.
	uTrigIdx := -1
	var uTrig *Trigger
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if t == nil || t.Source != "chat" {
			continue
		}
		ref := strings.TrimSpace(t.Ref)
		if ref == "" {
			ref = strings.TrimSpace(t.Entry)
		}
		if ref == latestUser.ID {
			uTrigIdx = i
			uTrig = t
			break
		}
	}

	findTriggerIdx := func(tid string) (*Trigger, int) {
		for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
			if t := sp.st.Triggers[i]; t != nil && t.ID == tid {
				return t, i
			}
		}
		return sp.findTriggerLocked(tid), -1
	}

	isWorkerTimer := func(timerID string) bool {
		if timerID == "" {
			return false
		}
		for _, tm := range sp.st.Timers {
			if tm != nil && tm.ID == timerID {
				return tm.Target != "" && tm.Target != routerName
			}
		}
		return false
	}

	isWorkerTriggerRelated := func(t *Trigger, trigIdx int) bool {
		if t == nil {
			return false
		}
		name := strings.TrimSpace(t.Ref)
		if name == "" && t.Source == "worker" {
			name = strings.TrimSpace(t.From)
		}
		w := sp.st.Workers[name]
		if w == nil || w.CreatedAt.IsZero() || (!latestUser.At.IsZero() && w.CreatedAt.Before(latestUser.At)) {
			return false
		}
		// A worker spawned for latestUser cannot emit a trigger before latestUser's trigger.
		if uTrigIdx >= 0 && trigIdx >= 0 && trigIdx <= uTrigIdx {
			return false
		}
		if uTrig != nil && (uTrigIdx < 0 || trigIdx < 0) {
			if idNum(t.ID) > 0 && idNum(uTrig.ID) > 0 && idNum(t.ID) <= idNum(uTrig.ID) {
				return false
			}
		}
		if w.OriginEntry != "" {
			if !isLinkedToLatestUser(w.OriginEntry) {
				return false
			}
		} else {
			if w.CreatedBy != "" && w.CreatedBy != routerName {
				return false
			}
			if wtp := cleanTopic(w.Topic); wtp != "" {
				if cleanTopic(latestUser.Topic) == "" || topicsConflict(wtp, latestUser.Topic) {
					return false
				}
			}
		}
		if wtp := cleanTopic(w.Topic); wtp != "" {
			if topicsConflict(wtp, latestUser.Topic) || topicsConflict(wtp, replyTopic) {
				return false
			}
		}
		return true
	}

	// Hard prerequisite 1 + batch conflict guard: latestUser's chat trigger (or
	// a silent pick trigger linked to latestUser) must actually be delivered in
	// sp.routerTurnTriggers, and the same delivered turn batch must not contain
	// any conflicting trigger (regardless of whether it arrived before or after
	// latestUser).
	deliveredLatestUserChat := false
	for _, tid := range sp.routerTurnTriggers {
		t, trigIdx := findTriggerIdx(tid)
		if t == nil || t.Status == "ignored" {
			continue
		}
		if t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		switch {
		case t.Source == "chat":
			if normalizeThreadID(t.Thread) != mainThread {
				return nil
			}
			ref := strings.TrimSpace(t.Ref)
			if ref == "" {
				ref = strings.TrimSpace(t.Entry)
			}
			if isLinkedToLatestUser(ref) {
				deliveredLatestUserChat = true
			} else {
				return nil
			}
		case t.Source == "system":
			if strings.HasPrefix(t.From, "routine:") {
				return nil
			}
			if t.From == "watchdog" && !isWorkerTriggerRelated(t, trigIdx) {
				return nil
			}
		case t.Source == "timer":
			if !isWorkerTimer(t.Ref) {
				return nil
			}
		case strings.HasPrefix(t.Source, "webhook:") || strings.HasPrefix(t.Source, "peer:"):
			return nil
		case t.Source == "worker":
			if !isWorkerTriggerRelated(t, trigIdx) {
				return nil
			}
		default:
			return nil
		}
	}
	if !deliveredLatestUserChat {
		return nil
	}

	// Guard against conflicting router triggers arriving after latestUser.
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		if uTrigIdx >= 0 && i <= uTrigIdx {
			break
		}
		t := sp.st.Triggers[i]
		if t == nil || t.Status == "ignored" {
			continue
		}
		if uTrigIdx < 0 {
			if latestUser.At.IsZero() || t.At.IsZero() || !t.At.After(latestUser.At) {
				continue
			}
		}
		// Skip triggers directed exclusively at workers (never delivered to router).
		if t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		switch {
		case t.Source == "chat":
			// A newer chat trigger (even while still queued, e.g. a silent pick)
			// for an unrelated entry supersedes latestUser.
			ref := strings.TrimSpace(t.Ref)
			if ref == "" {
				ref = strings.TrimSpace(t.Entry)
			}
			if !isLinkedToLatestUser(ref) {
				return nil
			}
		case t.Source == "system":
			// Ignore silent ROUTER.md reload and worker spawn briefs; block
			// delivered scheduled routine briefings and unrelated watchdog alerts.
			if strings.HasPrefix(t.From, "routine:") && t.Status == "delivered" {
				return nil
			}
			if t.From == "watchdog" && t.Status == "delivered" && !isWorkerTriggerRelated(t, i) {
				return nil
			}
		case t.Source == "timer":
			if t.Status == "delivered" && !isWorkerTimer(t.Ref) {
				return nil
			}
		case strings.HasPrefix(t.Source, "webhook:") || strings.HasPrefix(t.Source, "peer:"):
			if t.Status == "delivered" {
				return nil
			}
		case t.Source == "worker":
			if t.Status == "delivered" && !isWorkerTriggerRelated(t, i) {
				return nil
			}
		}
	}

	// Hard prerequisite 2 (topic guard): refuse to attach an external message
	// when the reply explicitly targets an unrelated existing topic.
	if tp := cleanTopic(replyTopic); tp != "" && sp.topicConflictsWithExternalEntryLocked(tp, latestUser) {
		return nil
	}

	return &Quote{
		Entry:         latestUser.ID,
		Who:           "你",
		Text:          humanText(latestUser.Text),
		SourceLabel:   sm.Label,
		SourceURL:     sm.URL,
		SourceHandoff: sm.Handoff,
	}
}

// collieQuoteLocked is a message of Collie's you answer, as a Quote.
func (sp *Super) collieQuoteLocked(id string) *Quote {
	if id == "" {
		return nil
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if e := sp.st.Entries[i]; e.ID == id && e.Role == "collie" {
			sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
			return &Quote{
				Entry:         e.ID,
				Who:           "Collie",
				Text:          clip(e.Text, 600),
				SourceLabel:   sm.Label,
				SourceURL:     sm.URL,
				SourceHandoff: sm.Handoff,
			}
		}
	}
	if sp.db != nil {
		var raw, colSourceLabel, colSourceURL string
		var colSourceHandoff int
		var e Entry
		if sp.db.QueryRow(`SELECT data, source_label, source_url, source_handoff FROM entries WHERE id = ?`, id).Scan(&raw, &colSourceLabel, &colSourceURL, &colSourceHandoff) == nil &&
			json.Unmarshal([]byte(raw), &e) == nil && e.Role == "collie" {
			if e.SourceLabel == "" {
				e.SourceLabel = colSourceLabel
			}
			if e.SourceURL == "" {
				e.SourceURL = colSourceURL
			}
			if !e.SourceHandoff && colSourceHandoff != 0 {
				e.SourceHandoff = true
			}
			sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
			return &Quote{
				Entry:         e.ID,
				Who:           "Collie",
				Text:          clip(e.Text, 600),
				SourceLabel:   sm.Label,
				SourceURL:     sm.URL,
				SourceHandoff: sm.Handoff,
			}
		}
	}
	return nil
}

// sayQuoteLocked resolves a chat message the human is replying to (either
// Collie's message or an earlier message of their own, e.g. continuing a reply
// thread whose latest node is a user message).
func (sp *Super) sayQuoteLocked(id string) *Quote {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	e := sp.findEntryLocked(id)
	if e == nil {
		return nil
	}
	sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
	switch e.Role {
	case "collie":
		return &Quote{
			Entry:         e.ID,
			Who:           "Collie",
			Text:          clip(e.Text, 600),
			SourceLabel:   sm.Label,
			SourceURL:     sm.URL,
			SourceHandoff: sm.Handoff,
		}
	case "user":
		return &Quote{
			Entry:         e.ID,
			Who:           "你",
			Text:          humanText(e.Text),
			SourceLabel:   sm.Label,
			SourceURL:     sm.URL,
			SourceHandoff: sm.Handoff,
		}
	default:
		return nil
	}
}

// pendingMaxAge bounds unanswered quick-option prompts so forgotten topics from
// past weeks never pile up as stale badges.
const pendingMaxAge = 7 * 24 * time.Hour

// PendingItem is one Collie message in chat:main (--opt or --check) that still
// awaits the human's answer, acknowledgement or dismissal.
type PendingItem struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Summary string    `json:"summary"`
	Options []string  `json:"options,omitempty"`
	Check   bool      `json:"check,omitempty"`
}

// PinnedItem is one message in chat:main manually pinned by the human. Unlike
// PendingItem, pins never expire on a 7-day timer and stay until unpinned.
type PinnedItem struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Summary string    `json:"summary"`
	Role    string    `json:"role"`
}

func pinnableEntry(e *Entry) bool {
	return e != nil && e.ID != "" && (e.Thread == "" || e.Thread == mainThread) && (e.Role == "collie" || e.Role == "user")
}

func (sp *Super) entryForPinLocked(id string) *Entry {
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if e := sp.st.Entries[i]; e.ID == id {
			if pinnableEntry(e) {
				return e
			}
			return nil
		}
	}
	if e, ok := sp.pinnedCache[id]; ok {
		return e
	}
	if sp.db != nil {
		var raw string
		var e Entry
		if sp.db.QueryRow(`SELECT data FROM entries WHERE id = ?`, id).Scan(&raw) == nil &&
			json.Unmarshal([]byte(raw), &e) == nil && pinnableEntry(&e) {
			if sp.pinnedCache == nil {
				sp.pinnedCache = map[string]*Entry{}
			}
			sp.pinnedCache[id] = &e
			return &e
		}
	}
	return nil
}

// Pin idempotently pins or unpins one chat:main message and persists it.
func (sp *Super) Pin(id string, pinned bool) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("id is required")
	}
	sp.mu.Lock()
	idx := slices.Index(sp.st.Pinned, id)
	changed := false
	if pinned {
		if idx < 0 {
			if sp.entryForPinLocked(id) == nil {
				sp.mu.Unlock()
				return errors.New("找不到这条可钉住的消息")
			}
			sp.st.Pinned = append(sp.st.Pinned, id)
			if n := len(sp.st.Pinned); n > maxPinned {
				for _, drop := range sp.st.Pinned[:n-maxPinned] {
					delete(sp.pinnedCache, drop)
				}
				sp.st.Pinned = append([]string(nil), sp.st.Pinned[n-maxPinned:]...)
			}
			changed = true
		}
	} else if idx >= 0 {
		sp.st.Pinned = slices.Delete(sp.st.Pinned, idx, idx+1)
		delete(sp.pinnedCache, id)
		changed = true
	}
	if changed {
		sp.changed()
	}
	hasDB := sp.db != nil
	sp.mu.Unlock()
	if changed && hasDB {
		sp.flush()
	}
	return nil
}

func (sp *Super) pinnedLocked() []PinnedItem {
	if len(sp.st.Pinned) == 0 {
		return []PinnedItem{}
	}
	out := make([]PinnedItem, 0, len(sp.st.Pinned))
	for _, id := range sp.st.Pinned {
		e := sp.entryForPinLocked(id)
		if e == nil {
			continue
		}
		sum := pendingSummary(e.Text, e.Options)
		if e.Role == "user" {
			sum = pendingSummary(humanText(e.Text), nil)
		}
		out = append(out, PinnedItem{
			ID:      e.ID,
			At:      e.At,
			Summary: sum,
			Role:    e.Role,
		})
	}
	return out
}

// isValidEntryID reports whether id has the canonical entry form "e<positive-int>".
func isValidEntryID(id string) bool {
	if len(id) < 2 || len(id) > 32 || id[0] != 'e' {
		return false
	}
	for i := 1; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return idNum(id) > 0
}

// LastReadEntryID returns the persisted chat:main read cursor, or "" if unset.
func (sp *Super) LastReadEntryID() string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.st.LastReadEntryID
}

// MarkChatRead monotonically advances the persisted chat:main read cursor and
// writes it straight to SQLite kv without a full state rewrite.
func (sp *Super) MarkChatRead(entryID string) (string, bool, error) {
	id := strings.TrimSpace(entryID)
	if !isValidEntryID(id) {
		return "", false, errors.New("invalid entry_id")
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	cur := sp.st.LastReadEntryID
	if idNum(id) <= idNum(cur) {
		return cur, false, nil
	}
	if sp.db != nil {
		if _, err := sp.db.Exec(
			`INSERT INTO kv(k,v) VALUES('last_read_entry_id',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
			id,
		); err != nil {
			return cur, false, err
		}
	} else {
		sp.dirty = true
	}
	sp.st.LastReadEntryID = id
	for ch := range sp.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return id, true, nil
}

var (
	errEntryNotFound  = errors.New("找不到这条消息")
	errNotClappable   = errors.New("只能给 Collie 的回复点赞")
	errNotDownvotable = errors.New("只能给 Collie 的回复点踩")
)

// ClapEntry increments or sets lightweight applause on a Collie reply and persists
// it directly to SQLite without waking the router, creating triggers, or consuming tokens.
// Clapping (> 0) silently clears any active downvote on the same reply.
func (sp *Super) ClapEntry(entryID string, delta int, setVal *int) (int, bool, error) {
	id := strings.TrimSpace(entryID)
	if !isValidEntryID(id) {
		return 0, false, errors.New("invalid entry_id")
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()

	memIdx := -1
	var target *Entry
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i].ID == id {
			memIdx = i
			target = sp.st.Entries[i]
			break
		}
	}
	if target == nil && sp.db != nil {
		target = loadEntryByID(sp.db, id)
	}
	if target == nil {
		return 0, false, errEntryNotFound
	}
	if target.Role != "collie" || (target.Thread != "" && target.Thread != mainThread) {
		return 0, false, errNotClappable
	}
	cur := clampClaps(target.Claps)
	next := cur
	if setVal != nil {
		next = clampClaps(*setVal)
	} else {
		next = clampClaps(cur + delta)
	}
	nextDownvoted := target.Downvoted
	if next > 0 && nextDownvoted {
		nextDownvoted = false
	}
	if next == cur && nextDownvoted == target.Downvoted {
		return cur, false, nil
	}
	// Copy-on-write so any concurrent JSON marshaling of a previous superView snapshot stays race-free.
	cp := *target
	cp.Claps = next
	cp.Downvoted = nextDownvoted
	if sp.db != nil {
		if err := upsertEntryClaps(sp.db, &cp); err != nil {
			return cur, false, err
		}
	} else {
		sp.dirty = true
	}
	if memIdx >= 0 {
		sp.st.Entries[memIdx] = &cp
	}
	if sp.pinnedCache != nil {
		if _, ok := sp.pinnedCache[id]; ok {
			sp.pinnedCache[id] = &cp
		}
	}
	for ch := range sp.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return next, true, nil
}

// DownvoteEntry toggles or sets lightweight negative feedback on a Collie reply
// and persists it directly to SQLite without waking the router, creating triggers,
// or consuming tokens. Setting downvoted=true silently clears claps on the same reply.
func (sp *Super) DownvoteEntry(entryID string, setVal *bool) (bool, int, bool, error) {
	id := strings.TrimSpace(entryID)
	if !isValidEntryID(id) {
		return false, 0, false, errors.New("invalid entry_id")
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()

	memIdx := -1
	var target *Entry
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if sp.st.Entries[i].ID == id {
			memIdx = i
			target = sp.st.Entries[i]
			break
		}
	}
	if target == nil && sp.db != nil {
		target = loadEntryByID(sp.db, id)
	}
	if target == nil {
		return false, 0, false, errEntryNotFound
	}
	if target.Role != "collie" || (target.Thread != "" && target.Thread != mainThread) {
		return false, 0, false, errNotDownvotable
	}
	cur := target.Downvoted
	curClaps := clampClaps(target.Claps)
	next := !cur
	if setVal != nil {
		next = *setVal
	}
	nextClaps := curClaps
	if next && nextClaps > 0 {
		nextClaps = 0
	}
	if next == cur && nextClaps == curClaps {
		return cur, curClaps, false, nil
	}
	// Copy-on-write so any concurrent JSON marshaling of a previous superView snapshot stays race-free.
	cp := *target
	cp.Downvoted = next
	cp.Claps = nextClaps
	if sp.db != nil {
		if err := upsertEntryClaps(sp.db, &cp); err != nil {
			return cur, curClaps, false, err
		}
	} else {
		sp.dirty = true
	}
	if memIdx >= 0 {
		sp.st.Entries[memIdx] = &cp
	}
	if sp.pinnedCache != nil {
		if _, ok := sp.pinnedCache[id]; ok {
			sp.pinnedCache[id] = &cp
		}
	}
	for ch := range sp.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return next, nextClaps, true, nil
}

// Dismiss marks one pending message as acknowledged/ignored by the human and persists it.
func (sp *Super) Dismiss(id string) {
	sp.dismiss(id, true)
}

func (sp *Super) dismissWithoutSync(id string) {
	sp.dismiss(id, false)
}

func (sp *Super) dismiss(id string, syncExternal bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	sp.mu.Lock()
	if sp.st.Dismissed == nil {
		sp.st.Dismissed = map[string]bool{}
	}
	changed := !sp.st.Dismissed[id]
	if e := sp.findEntryLocked(id); e != nil && e.Role == "collie" && len(e.Options) > 0 && (e.Pick == nil || e.Pick.State == PickStateReceded) {
		e.Pick = &DecisionPick{State: "dismissed", At: time.Now()}
		changed = true
	}
	if changed {
		sp.st.Dismissed[id] = true
		sp.changed()
	}
	hasDB := sp.db != nil
	mgr := sp.integrations
	sp.mu.Unlock()
	if changed && hasDB {
		sp.flush()
	}
	if changed && syncExternal && mgr != nil {
		go mgr.SyncResolved(context.Background(), id, "已在网页端标记已处理", "")
	}
}

// inReplyChain reports whether startID reaches targetID by following Quote
// parent pointers (with a cycle-safe hop cap).
func inReplyChain(startID, targetID string, parentOf map[string]string) bool {
	if startID == "" || targetID == "" {
		return false
	}
	cur := startID
	for step := 0; step < 64 && cur != ""; step++ {
		if cur == targetID {
			return true
		}
		cur = parentOf[cur]
	}
	return false
}

// pendingLocked computes unanswered --opt and --check Collie messages in chat:main.
func (sp *Super) pendingLocked(now time.Time) []PendingItem {
	return sp.pendingForThreadLocked(mainThread, now)
}

var (
	pendingFenceRe = regexp.MustCompile("(?s)```.*?```")
	pendingImgRe   = regexp.MustCompile(`\[image:[^\]]+\]`)
	pendingLinkRe  = regexp.MustCompile(`\[([^\]\n]+)\]\([^)\n]+\)`)
	pendingListRe  = regexp.MustCompile(`^\s*(?:[#>*•\-]+|\d+[.)])\s+`)
)

func pendingSummary(text string, opts []string) string {
	s := pendingFenceRe.ReplaceAllString(text, " ")
	s = pendingImgRe.ReplaceAllString(s, " ")
	s = pendingLinkRe.ReplaceAllString(s, "$1")
	var parts []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(pendingListRe.ReplaceAllString(l, ""))
		l = strings.TrimSpace(mdMarks.Replace(l))
		if l != "" {
			parts = append(parts, l)
		}
	}
	out := oneLine(strings.Join(parts, " "))
	if out == "" {
		out = strings.Join(opts, " / ")
	}
	if out == "" {
		out = oneLine(text)
	}
	return clip(out, 120)
}

// humanText is your message as you wrote it: without the attachment list and
// the notes the hub adds for Collie.
func humanText(t string) string {
	if i := strings.Index(t, "\n\n[The human picked"); i >= 0 {
		t = t[:i]
	}
	if i := strings.LastIndex(t, "附件：\n"); i >= 0 {
		t = strings.TrimSpace(t[:i]) + " 📎"
	}
	return strings.TrimSpace(t)
}

const (
	defaultSearchLimit = 30
	maxSearchLimit     = 50
	searchSnippetRunes = 140
	searchLeadRunes    = 36
)

var (
	searchCodeFenceRe     = regexp.MustCompile("(?s)```[^\\n`]*\\n?(.*?)(?:```|$)")
	searchLinkKeepURLRe   = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\n]+)\)`)
	searchQuoteLeadRe     = regexp.MustCompile(`^\s*[#>*•]+\s+`)
	searchBulletRe        = regexp.MustCompile(`^\s*-\s+`)
	searchWorkerChatterRe = regexp.MustCompile(`\s(完成了一轮|等你确认|已停止|已退出|回来了（herdr 恢复了它的窗格）)$`)
)

func entryInThread(e *Entry, thread string) bool {
	if e == nil || e.ID == "" {
		return false
	}
	if thread == mainThread {
		return e.Thread == "" || e.Thread == mainThread
	}
	return e.Thread == thread
}

func searchableEntry(e *Entry, thread string) bool {
	if e == nil || e.ID == "" || (e.Role != "user" && e.Role != "collie") {
		return false
	}
	return entryInThread(e, thread)
}

// isHiddenMainEntry mirrors the frontend's isHiddenSuperEntry so main-chat
// search never returns an un-jumpable hidden target.
func isHiddenMainEntry(e *Entry) bool {
	if e == nil || e.ID == "" {
		return true
	}
	if e.Role == "user" && e.InPlace && e.Re != nil && e.Re.Entry != "" {
		return true
	}
	if e.Ref == routerName && e.Tone == "info" && e.Role != "user" && e.Role != "collie" {
		return true
	}
	if e.Role == "event" && e.Ref != "" && e.Ref != routerName &&
		(e.Tone == "done" || e.Tone == "info" || e.Tone == "blocked") &&
		searchWorkerChatterRe.MatchString(e.Text) {
		return true
	}
	if e.Role == "event" && e.Ref != "" && e.Ref != routerName &&
		e.Tone == "error" && workerErrorChatterRe.MatchString(e.Text) {
		return true
	}
	return false
}

// resolveSearchTarget maps a matched entry to the visible DOM entry ID it
// renders under in chat:main. Normal entries map to themselves; hidden in_place
// user replies walk re.entry until reaching their visible parent bubble.
func resolveSearchTarget(e *Entry, byID map[string]*Entry, thread string) (string, bool) {
	if e == nil || e.ID == "" {
		return "", false
	}
	if thread != mainThread {
		return e.ID, true
	}
	if !isHiddenMainEntry(e) {
		return e.ID, true
	}
	if e.Role != "user" || !e.InPlace || e.Re == nil || e.Re.Entry == "" {
		return "", false
	}
	seen := map[string]bool{e.ID: true}
	cur := e.Re.Entry
	for cur != "" && !seen[cur] {
		seen[cur] = true
		parent := byID[cur]
		if parent == nil || !entryInThread(parent, thread) {
			return "", false
		}
		if !isHiddenMainEntry(parent) {
			return parent.ID, true
		}
		if parent.Role == "user" && parent.InPlace && parent.Re != nil && parent.Re.Entry != "" {
			cur = parent.Re.Entry
			continue
		}
		return "", false
	}
	return "", false
}

func toLowerRunes(s string) []rune {
	rs := []rune(s)
	out := make([]rune, len(rs))
	for i, r := range rs {
		out[i] = unicode.ToLower(r)
	}
	return out
}

func runesIndexFold(hayLow, needleLow []rune) int {
	n, m := len(hayLow), len(needleLow)
	if m == 0 {
		return 0
	}
	if m > n {
		return -1
	}
	first := needleLow[0]
	limit := n - m
	for i := 0; i <= limit; i++ {
		if hayLow[i] != first {
			continue
		}
		ok := true
		for j := 1; j < m; j++ {
			if hayLow[i+j] != needleLow[j] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// cleanSearchText turns raw Markdown entry text into clean single-line plain text
// while preserving code block bodies, numbers, paths, and (when includeURLs is set)
// link target URLs and quick-reply options.
func cleanSearchText(e *Entry, includeURLs bool) string {
	t := e.Text
	if e.Role == "user" {
		if i := strings.Index(t, "\n\n[The human picked"); i >= 0 {
			t = t[:i]
		}
		if i := strings.LastIndex(t, "附件：\n"); i >= 0 {
			head := strings.TrimSpace(t[:i])
			att := strings.Join(strings.Fields(t[i+len("附件：\n"):]), " ")
			if att != "" {
				t = strings.TrimSpace(head + " 📎 " + att)
			} else {
				t = head
			}
		}
	}
	t = searchCodeFenceRe.ReplaceAllString(t, " $1 ")
	if !includeURLs {
		t = pendingImgRe.ReplaceAllString(t, " ")
		t = pendingLinkRe.ReplaceAllString(t, "$1")
	} else {
		t = searchLinkKeepURLRe.ReplaceAllString(t, "$1 ($2)")
	}
	var parts []string
	for _, l := range strings.Split(t, "\n") {
		l = searchQuoteLeadRe.ReplaceAllString(l, "")
		l = searchBulletRe.ReplaceAllString(l, "")
		l = strings.TrimSpace(mdMarks.Replace(l))
		if l != "" {
			parts = append(parts, l)
		}
	}
	if includeURLs && len(e.Options) > 0 {
		parts = append(parts, strings.Join(e.Options, " / "))
	}
	if includeURLs {
		if sl := cleanSourceLabel(e.SourceLabel); sl != "" {
			parts = append(parts, sl)
		}
	}
	out := oneLine(strings.Join(parts, " "))
	if out == "" {
		out = oneLine(e.Text)
	}
	return out
}

func matchTermsSnippet(text string, terms [][]rune) (string, bool) {
	if text == "" {
		return "", false
	}
	orig := []rune(text)
	low := make([]rune, len(orig))
	for i, r := range orig {
		low[i] = unicode.ToLower(r)
	}
	firstIdx := -1
	for ti, tr := range terms {
		idx := runesIndexFold(low, tr)
		if idx < 0 {
			return "", false
		}
		if ti == 0 {
			firstIdx = idx
		}
	}
	if len(orig) <= searchSnippetRunes {
		return text, true
	}
	start := max(0, firstIdx-searchLeadRunes)
	end := start + searchSnippetRunes
	if end > len(orig) {
		end = len(orig)
		start = max(0, end-searchSnippetRunes)
	}
	if termEnd := firstIdx + len(terms[0]); termEnd > end && termEnd <= len(orig) {
		if len(terms[0]) >= searchSnippetRunes {
			start = firstIdx
			end = min(len(orig), firstIdx+searchSnippetRunes)
		} else {
			end = termEnd
			start = max(0, end-searchSnippetRunes)
		}
	}
	out := string(orig[start:end])
	if start > 0 {
		out = "…" + strings.TrimLeft(out, " ")
	}
	if end < len(orig) {
		out = strings.TrimRight(out, " ") + "…"
	}
	return out, true
}

// Search queries full conversation history across in-memory and SQLite entries
// for case-insensitive multi-term AND matches on user/collie messages.
func (sp *Super) Search(thread, query string, limit int) SearchResult {
	if thread = strings.TrimSpace(thread); thread == "" {
		thread = mainThread
	}
	if limit <= 0 {
		limit = defaultSearchLimit
	} else if limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return SearchResult{Query: "", Results: []SearchHit{}}
	}
	fields := strings.Fields(q)
	terms := make([][]rune, 0, len(fields))
	seenTerms := map[string]bool{}
	for _, f := range fields {
		lr := toLowerRunes(f)
		key := string(lr)
		if key != "" && !seenTerms[key] {
			seenTerms[key] = true
			terms = append(terms, lr)
		}
	}
	if len(terms) == 0 {
		return SearchResult{Query: "", Results: []SearchHit{}}
	}

	if sp.db != nil {
		sp.flush()
	}
	sp.mu.Lock()
	mem := make([]*Entry, len(sp.st.Entries))
	for i, e := range sp.st.Entries {
		if e != nil {
			cp := *e
			mem[i] = &cp
		}
	}
	sp.mu.Unlock()

	seenID := make(map[string]bool, len(mem))
	allByID := make(map[string]*Entry, len(mem))
	var candidates []*Entry
	for i := len(mem) - 1; i >= 0; i-- {
		e := mem[i]
		if e == nil || e.ID == "" || seenID[e.ID] {
			continue
		}
		seenID[e.ID] = true
		if entryInThread(e, thread) {
			allByID[e.ID] = e
			if searchableEntry(e, thread) {
				candidates = append(candidates, e)
			}
		}
	}
	if sp.db != nil {
		for _, e := range threadEntries(sp.db, thread) {
			if e == nil || e.ID == "" || seenID[e.ID] {
				continue
			}
			seenID[e.ID] = true
			if entryInThread(e, thread) {
				allByID[e.ID] = e
				if searchableEntry(e, thread) {
					candidates = append(candidates, e)
				}
			}
		}
	}

	type hitPair struct {
		e        *Entry
		snippet  string
		targetID string
	}
	var hits []hitPair
	for _, e := range candidates {
		targetID, okTarget := resolveSearchTarget(e, allByID, thread)
		if !okTarget {
			continue
		}
		clean := cleanSearchText(e, false)
		snip, ok := matchTermsSnippet(clean, terms)
		if !ok {
			full := cleanSearchText(e, true)
			if full != clean {
				snip, ok = matchTermsSnippet(full, terms)
			}
		}
		if ok {
			hits = append(hits, hitPair{e: e, snippet: snip, targetID: targetID})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		ai, aj := hits[i].e.At, hits[j].e.At
		if !ai.Equal(aj) {
			return ai.After(aj)
		}
		return idNum(hits[i].e.ID) > idNum(hits[j].e.ID)
	})
	total := len(hits)
	hasMore := total > limit
	if hasMore {
		hits = hits[:limit]
	}
	res := make([]SearchHit, len(hits))
	for i, h := range hits {
		sm := cleanSourceMeta(SourceMeta{Label: h.e.SourceLabel, URL: h.e.SourceURL, Handoff: h.e.SourceHandoff})
		topic := strings.TrimSpace(h.e.Topic)
		if topic == "" && h.targetID != "" && h.targetID != h.e.ID {
			if parent, ok := allByID[h.targetID]; ok {
				topic = strings.TrimSpace(parent.Topic)
			}
		}
		hit := SearchHit{
			ID:            h.e.ID,
			Role:          h.e.Role,
			At:            h.e.At,
			Snippet:       h.snippet,
			Topic:         topic,
			SourceLabel:   sm.Label,
			SourceURL:     sm.URL,
			SourceHandoff: sm.Handoff,
		}
		if h.e.InPlace && h.targetID != "" && h.targetID != h.e.ID {
			hit.InPlace = true
			hit.TargetID = h.targetID
		}
		res[i] = hit
	}
	return SearchResult{
		Query:   q,
		Results: res,
		Total:   total,
		HasMore: hasMore,
	}
}

func (n notice) label() string {
	switch {
	case n.needsYou():
		return "Collie · 需要你"
	case n.tone == "error":
		return "Collie · 出错了"
	}
	return "Collie"
}

// noticesText is the plain form (webhooks, and the card's fallback).
func noticesText(ns []notice) string {
	var parts []string
	for _, n := range ns {
		p := n.label() + "：" + clip(n.text, 400)
		if n.re != nil {
			p = "↩ " + n.re.line() + "\n" + p
		}
		if len(n.options) > 0 {
			p += "\n可选：" + strings.Join(n.options, " / ")
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "\n\n")
}

// Seen notes that a page of Collie is open in front of you (the page says so
// every 30 seconds while it is visible).
func (sp *Super) Seen(url string) {
	sp.mu.Lock()
	sp.seenAt = time.Now()
	if url != "" {
		sp.seenURL = url
	}
	sp.mu.Unlock()
}

func (sp *Super) jumpLinkLocked() string {
	if sp.seenURL == "" {
		return ""
	}
	return larkJumpURL(strings.TrimRight(sp.seenURL, "/") + "/#/collie")
}

func (sp *Super) jumpLink() string {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.jumpLinkLocked()
}

// sendNotifications paces outgoing notifications: messages are coalesced and
// sent at most every 20 seconds, and not at all while you are looking at
// Collie (you see them there) unless AlwaysNotify is on, in which case the
// Web-active silence is skipped and every configured channel still pushes.
func (sp *Super) sendNotifications() {
	sp.mu.Lock()
	if len(sp.notifyBuf) == 0 || time.Since(sp.notifyAt) < 20*time.Second {
		sp.mu.Unlock()
		return
	}
	notices := sp.notifyBuf
	for i := range notices {
		if cleanTopic(notices[i].topic) == "" && notices[i].entryID != "" {
			if e := sp.findEntryLocked(notices[i].entryID); e != nil {
				notices[i].topic = sp.effectiveEntryTopicDisplayLocked(e)
			}
		}
	}
	text := noticesText(notices)
	url, toLark := sp.st.Settings.NotifyWebhook, sp.st.Settings.NotifyLark
	alwaysNotify := sp.st.Settings.AlwaysNotify
	looking := time.Since(sp.seenAt) < 75*time.Second
	link := sp.seenURL
	feishuWS := sp.feishu
	useFeishuWS := feishuWS != nil && feishuWS.CanSendFallback()
	sp.notifyBuf, sp.notifyAt = nil, time.Now()
	sp.mu.Unlock()
	if looking && !alwaysNotify {
		return
	}
	if link != "" {
		link = larkJumpURL(strings.TrimRight(link, "/") + "/#/collie")
	}
	if useFeishuWS {
		var pending []notice
		for _, n := range notices {
			if !n.instantSent {
				pending = append(pending, n)
			}
		}
		if len(pending) > 0 {
			if err := feishuWS.SendNotices(context.Background(), pending, link); err != nil {
				log.Printf("notify feishu ws: %v", err)
			}
		}
	} else if toLark {
		if err := larkSend(notices, link); err != nil {
			log.Printf("notify lark: %v", err)
		}
	}
	if url == "" {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"msg_type": "text", "content": map[string]string{"text": text}, // Feishu/Lark bot
		"text": text, // Slack-style
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if resp, err := http.DefaultClient.Do(req); err != nil {
		log.Printf("notify: %v", err)
	} else {
		resp.Body.Close()
	}
}

// ---------------------------------------------------------------- recall

// Show renders any object by id with links to related ids (chain of recall).
func (sp *Super) Show(id string) (string, bool) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	var b strings.Builder
	if t := sp.st.trigger(id); t != nil {
		fmt.Fprintf(&b, "trigger %s\nsource: %s  thread: %s  from: %s  at: %s  status: %s  action: %s\n", t.ID, t.Source, t.Thread, t.From, t.At.Format(time.RFC3339), t.Status, t.Action)
		if lbl := cleanSourceLabel(t.SourceLabel); lbl != "" {
			fmt.Fprintf(&b, "via: %s\n", lbl)
		}
		tp := cleanTopic(t.Topic)
		if tp == "" {
			tp = sp.workerEventTopicLocked(t.Source, t.From, t.Ref)
		}
		if tp != "" {
			fmt.Fprintf(&b, "topic: %s\n", tp)
		}
		if t.Ref != "" {
			fmt.Fprintf(&b, "ref: %s\n", t.Ref)
		}
		if sc := cleanSourceContext(t.SourceContext); sc != "" {
			fmt.Fprintf(&b, "\nQuoted context:\n%s\n", sc)
		}
		fmt.Fprintf(&b, "\n%s\n", t.Text)
		return b.String(), true
	}
	if th := sp.st.Threads[id]; th != nil {
		fmt.Fprintf(&b, "thread %s\nsubscribers: %s\nrecent triggers:\n", th.ID, strings.Join(th.Subscribers, ", "))
		ids := th.Triggers
		if len(ids) > 15 {
			ids = ids[len(ids)-15:]
		}
		for _, tid := range ids {
			if t := sp.st.trigger(tid); t != nil {
				fmt.Fprintf(&b, "  #%s %s %s: %s\n", t.ID, t.At.Format("01-02 15:04"), t.Source, clip(firstLine(t.Text), 90))
			}
		}
		return b.String(), true
	}
	if w := sp.st.Workers[id]; w != nil {
		fmt.Fprintf(&b, "worker %s (%s)\n", w.Name, w.Kind)
		if w.Label != "" {
			fmt.Fprintf(&b, "label: %s\n", w.Label)
		}
		if w.Topic != "" {
			fmt.Fprintf(&b, "topic: %s\n", w.Topic)
		}
		if w.OriginEntry != "" {
			fmt.Fprintf(&b, "origin: %s\n", w.OriginEntry)
		}
		fmt.Fprintf(&b, "status: %s  thread: %s  pane: %s  cwd: %s\ncreated: %s by %s\n", w.Status, w.Thread, w.PaneID, w.Cwd, w.CreatedAt.Format("01-02 15:04"), w.CreatedBy)
		fmt.Fprintf(&b, "\ntask:\n%s\n", w.Task)
		if w.LastError != "" {
			fmt.Fprintf(&b, "\nlast error: %s\n", w.LastError)
		}
		if w.LastReport != "" {
			fmt.Fprintf(&b, "\nlast report (%s):\n%s\n", w.ReportAt.Format("01-02 15:04"), w.LastReport)
		}
		if w.Note != "" {
			fmt.Fprintf(&b, "\nnote: %s\n", w.Note)
		}
		if sp.isLocalMachine(w.Machine) {
			fmt.Fprintf(&b, "\nterminal: herdr agent read %s --source recent-unwrapped --lines 80\n", w.Name)
		} else {
			fmt.Fprintf(&b, "\nmachine: %s (remote worker; local `herdr agent read` only works on hub workers)\n", w.Machine)
		}
		return b.String(), true
	}
	return "", false
}

func (sp *Super) List() string {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "machines (pass the name to `%s spawn --machine`):\n", sp.cliBin())
	if sp.s != nil && sp.s.herdr != nil {
		for _, m := range sp.s.herdr.Machines() {
			state := "online"
			if !m.Local && !m.Online {
				state = "offline"
			}
			id := m.ID
			if m.Local {
				id = "hub"
			}
			fmt.Fprintf(&b, "  %-14s %-8s %s  home=%s\n", id, state, m.Name, m.Home)
		}
	}
	b.WriteString("workers:\n")
	names := make([]string, 0, len(sp.st.Workers))
	for n := range sp.st.Workers {
		names = append(names, n)
	}
	sort.Strings(names)
	any := false
	for _, n := range names {
		w := sp.st.Workers[n]
		if w.Ended && time.Since(w.CreatedAt) > 24*time.Hour {
			continue
		}
		any = true
		labelCol := ""
		if w.Label != "" {
			labelCol = fmt.Sprintf("label=%q  ", w.Label)
		}
		fmt.Fprintf(&b, "  %-14s %-8s %-8s thread=%s  %s%s\n", w.Name, w.Kind, w.Status, w.Thread, labelCol, clip(firstLine(w.Task), 70))
	}
	if !any {
		b.WriteString("  (none)\n")
	}
	b.WriteString("threads:\n")
	ths := make([]*Thread, 0, len(sp.st.Threads))
	for _, th := range sp.st.Threads {
		ths = append(ths, th)
	}
	sort.Slice(ths, func(i, j int) bool { return ths[i].LastAt.After(ths[j].LastAt) })
	for i, th := range ths {
		if i >= 12 {
			break
		}
		fmt.Fprintf(&b, "  %-28s last=%s subscribers=%s\n", th.ID, th.LastAt.Format("01-02 15:04"), strings.Join(th.Subscribers, ","))
	}
	b.WriteString("timers:\n")
	for _, t := range sp.st.Timers {
		if t.Enabled {
			fmt.Fprintf(&b, "  %s %q next=%s → %s\n", t.ID, t.Spec, t.NextRun.Format("01-02 15:04"), clip(t.Text, 60))
		}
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

const agentFatalErrPattern = `\bapi error:\s*\d{3}\b|^[\W]*(?:⚠|■|⎿)?\s*api error\s*[:：]|please run /login|invalid api key|quota\s+(?:reached|exceeded|exhausted|limit)|exceeded\s+your(?:\s+\w+){0,2}\s+quota|\binsufficient[_\s-]+quota\b|usage\s+limit|spending\s+limit|billing\s+limit|(?:daily|weekly|monthly|5[\s-]*hour)\s+limit|limit\s+reached|hit\s+your(?:\s+\w+){0,2}\s+limit|reached\s+your(?:\s+\w+){0,2}\s+limit|rate.?limit(ed)?\b|overloaded|unauthori[sz]ed|credit\s+balance|insufficient\s+(?:balance|credits?)|out\s+of\s+credits?|unexpected status \d{3}|额度已?(?:用完|耗尽|满|不足|达到上限)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足`

// agentFatalErrRe matches explicit API, auth, quota, and HTTP status failures
// from an agent CLI regardless of line prefix.
var agentFatalErrRe = regexp.MustCompile(`(?i)(` + agentFatalErrPattern + `)`)

// agentErrRe matches what an agent CLI prints when it can't run (the API
// refused, the login expired, the quota ran out), not Collie's own words about
// a task: "the backup failed twice" and "its error output" are work, not errors.
var agentErrRe = regexp.MustCompile(`(?i)(` + agentFatalErrPattern + `|^[\W]*(⚠|■|error\b|error:))`)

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
	if asked.IsZero() || time.Since(asked) < 4*time.Second {
		sp.mu.Unlock()
		return
	}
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
			sp.routerErr = nil // a real reply means the router recovered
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
	if msg := routerScreenError(rr.Text); msg != "" {
		// Deterministic quota / usage-limit / credit exhaustion never recovers
		// from short backoff retries: skip all 3 retries immediately and either
		// auto-switch to the configured fallback or present one-click switch
		// options synced across Web UI and Feishu.
		if exhausted, reset := classifyRouterQuotaError(msg); exhausted {
			sp.handleRouterQuotaExhausted(ctx, pane, msg, reset)
			return
		}
		sp.mu.Lock()
		// Transient network / 5xx / overload / short rate-limit jitter: try
		// again before calling it an error.
		if n := sp.routerRetries; n < len(routerRetryWait) {
			sp.routerRetries++
			wait := routerRetryWait[n]
			sp.addEntryLocked("event", mainThread, fmt.Sprintf("Collie 遇到 API 错误（%s），%s后自动重试", clip(msg, 80), waitText(wait)), "", "info")
			sp.mu.Unlock()
			go sp.retryRouter(wait, msg)
			return
		}
		sp.routerRetries = 0
		text := "Collie 出错了：" + msg + "（自动重试了 " + fmt.Sprint(len(routerRetryWait)) + " 次都没好；可以在终端里让它继续，或在 自动化 → 设置 里给 Collie 换一个 agent）"
		for i := len(sp.st.Entries) - 1; i >= 0 && i >= len(sp.st.Entries)-6; i-- {
			if e := sp.st.Entries[i]; e.Text == text && time.Since(e.At) < 10*time.Minute {
				sp.mu.Unlock()
				return // same failure again; one notice is enough
			}
		}
		sp.addEntryLocked("event", mainThread, text, routerName, "error")
		sp.routerErr = classifyRouterError(sp.effectiveRouterSettingsLocked().RouterKind, text, len(routerRetryWait))
		sp.mu.Unlock()
		return
	}
	sp.mu.Lock()
	sp.routerRetries = 0 // a quiet turn, no error: it is working again
	sp.routerErr = nil
	sp.clearBlockedTriggersLocked()
	sp.mu.Unlock()
}

// routerRetryWait: how long to wait before each retry of a turn that ended
// on an API error.
var routerRetryWait = []time.Duration{20 * time.Second, time.Minute, 3 * time.Minute}

// routerRetryMark starts the retry prompt; the error scan reads from there.
const routerRetryMark = "[collie] Your last turn stopped"

func waitText(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d 秒", int(d.Seconds()))
	}
	return fmt.Sprintf("%d 分钟", int(d.Minutes()))
}

// retryRouter nudges Collie to carry on after an API error, unless something
// else has got it going meanwhile (your next message, a worker's event).
func (sp *Super) retryRouter(wait time.Duration, msg string) {
	time.Sleep(wait)
	sp.mu.Lock()
	busy := !sp.routerAskedAt.IsZero() || sp.routerLaunching
	sp.mu.Unlock()
	if busy {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := sp.s.herdr.Prompt(ctx, routerName, routerRetryMark+" on an error from your model's API ("+msg+"). It may have passed: carry on with what you were doing; the events you had are still yours to handle."); err != nil {
		log.Printf("router retry: %v", err)
		return
	}
	sp.mu.Lock()
	if sp.routerAskedAt.IsZero() {
		sp.routerAskedAt = time.Now() // so this turn is checked like any other
	}
	sp.mu.Unlock()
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
		routerActivityReplying:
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
	kind := normalizeRouterLiveKind(a.Kind)
	sess := a.Session
	path, format := srv.findTranscript(kind, "id", sess, a.Pane, routerDir)
	if path == "" && sess != "" {
		path, format = srv.findTranscript(kind, "", "", a.Pane, routerDir)
	}
	if path == "" {
		return ""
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
	return classifyRouterActivity(tr.view(), askedAt)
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
