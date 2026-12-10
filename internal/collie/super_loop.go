package collie

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------- run loop

func (sp *Super) Run(ctx context.Context) {
	// A new build may change the router's instructions: the next session
	// (a handover, a dream, a restart) reads them fresh.
	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router files: %v", err)
	}
	sp.recoverActiveDream(ctx)
	sp.recoverStartingWorkers(ctx)
	sp.mu.Lock()
	sp.resumeRouterRetryLocked()
	sp.mu.Unlock()
	if sp.integrations != nil {
		sp.integrations.Start(ctx)
	}
	if sp.peers != nil {
		sp.peers.Start(ctx)
	}
	if sp.plugins != nil {
		sp.plugins.StartWarmup(ctx)
	}
	tick := time.NewTicker(1500 * time.Millisecond)
	defer tick.Stop()
	save := time.NewTicker(2 * time.Second)
	defer save.Stop()
	walTick := time.NewTicker(walPassiveInterval)
	defer walTick.Stop()
	latestCh, unsubLatest := subscribeLatestTag()
	defer unsubLatest()
	autoUpdWakeCh := sp.ensureAutoUpdateWakeCh()
	autoInterval := autoUpdateCheckInterval
	if autoInterval <= 0 {
		autoInterval = time.Minute
	}
	autoUpdTick := time.NewTicker(autoInterval)
	defer autoUpdTick.Stop()
	if sp.s != nil && !sp.s.node {
		ensureLatestLoop()
	}
	runTick := func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("super tick panic: %v", r)
			}
		}()
		sp.tick(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			sp.cancelPendingUpdate(false, false)
			sp.stopRouterDebounceTimer()
			sp.cancelAllWorkerRetries()
			sp.cancelRouterRetry()
			// Abort a running index backfill so shutdown never waits on it and a
			// half-built index is never marked complete.
			sp.stopSearchBackfill()
			if sp.feishuOnboard != nil {
				sp.feishuOnboard.Close()
			}
			if sp.integrations != nil {
				sp.integrations.Stop(3 * time.Second)
			}
			if sp.peers != nil {
				sp.peers.Stop(3 * time.Second)
			}
			if sp.plugins != nil {
				sp.plugins.Stop(2 * time.Second)
			}
			sp.flush()
			sp.waitDBMaintenance()
			if sp.db != nil {
				_, _ = walCheckpoint(sp.db, "TRUNCATE")
			}
			return
		case <-save.C:
			sp.flush()
			sp.sendNotifications()
		case <-walTick.C:
			now := sp.now()
			sp.maybeCheckpointWAL(now)
			sp.maybeRunScheduledDBMaintenance(now)
		case tag := <-latestCh:
			if sp.s != nil && !sp.s.node {
				sp.s.maybeAutoUpdate(ctx, tag)
			}
		case <-autoUpdWakeCh:
			if sp.s != nil && !sp.s.node {
				sp.s.maybeAutoUpdate(ctx, latestVersion(false))
			}
		case <-autoUpdTick.C:
			if sp.s != nil && !sp.s.node {
				sp.s.maybeAutoUpdate(ctx, latestVersion(false))
			}
		case <-sp.routerWakeCh:
			runTick()
		case <-tick.C:
			runTick()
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
	live, byPane, _, answered, ok := sp.liveSnapshotWithRouters(ctx)
	return live, byPane, answered, ok
}

func (sp *Super) liveSnapshotWithRouters(ctx context.Context) (map[string]liveAgent, map[string]liveAgent, []liveAgent, map[string]bool, bool) {
	if sp.s == nil || sp.s.herdr == nil {
		return nil, nil, nil, nil, false
	}
	list, answered, err := sp.s.herdr.AgentsWithStatus(ctx)
	if err != nil {
		return nil, nil, nil, answered, false
	}
	m, byPane, routerCandidates := sp.liveAgentsFromList(ctx, list)
	return m, byPane, routerCandidates, answered, true
}

func (sp *Super) liveAgentsFromList(ctx context.Context, list []Agent) (map[string]liveAgent, map[string]liveAgent, []liveAgent) {
	sp.s.recordLiveHerdrSessions(list)
	m := map[string]liveAgent{}
	byPane := map[string]liveAgent{}
	var routerCandidates []liveAgent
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
		if name == routerName {
			routerCandidates = append(routerCandidates, la)
		} else {
			m[name] = la
		}
		if a.PaneID != "" {
			byPane[a.PaneID] = la
		}
	}
	if len(routerCandidates) == 1 {
		m[routerName] = routerCandidates[0]
	} else if len(routerCandidates) > 1 {
		winner, _ := sp.partitionRouterCandidates(routerCandidates)
		if winner.Pane != "" {
			m[routerName] = winner
			sp.s.herdr.Remember(winner.Pane, routerName)
		}
	}
	return m, byPane, routerCandidates
}

// partitionRouterCandidates selects the canonical router winner among multiple
// local router panes, demoting already-handed-over and stale handover panes so
// duplicate router panes never hijack routing. Must be called WITHOUT sp.mu.
func (sp *Super) partitionRouterCandidates(candidates []liveAgent) (winner liveAgent, obsolete []liveAgent) {
	if len(candidates) == 0 {
		return liveAgent{}, nil
	}
	ended := make([]bool, len(candidates))
	for i, c := range candidates {
		if c.Session != "" && sp.isEndedRouterSession(c.Kind, c.Session) {
			ended[i] = true
		}
	}

	sp.mu.Lock()
	var hCopy *handover
	if sp.handover != nil {
		cp := *sp.handover
		hCopy = &cp
	}
	var canonCopy *routerCanonicalState
	if c := sp.routerCanonicalLocked(); c != nil {
		cp := *c
		canonCopy = &cp
	}
	verified := make(map[string]bool, len(sp.bypassVerified))
	for k, v := range sp.bypassVerified {
		verified[k] = v
	}
	sp.mu.Unlock()

	if hCopy == nil {
		if hm, ok := sp.loadActiveHandover(); ok {
			hCopy = &handover{
				at:      hm.At,
				kind:    hm.Kind,
				session: hm.Session,
				pane:    hm.Pane,
				pct:     hm.Pct,
				worked:  hm.Worked,
			}
		}
	}

	bestIdx := -1
	bestScore := -1
	for i, c := range candidates {
		if ended[i] {
			continue
		}
		score := 1000
		if hCopy == nil || !hCopy.matchesPaneOrSession(c.Pane, c.Kind, c.Session) {
			score += 500
		}
		if canonCopy != nil {
			if canonCopy.PaneID != "" && c.Pane == canonCopy.PaneID {
				score += 200
			}
			if canonCopy.Session != "" && c.Session != "" && c.Session == canonCopy.Session {
				score += 150
			}
		}
		if verified[c.Pane] {
			score += 80
		}
		if c.Ready {
			score += 20
		}
		if c.Status != "" && c.Status != "unknown" {
			score += 10
		}
		score += i
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}

	if bestIdx >= 0 {
		winner = candidates[bestIdx]
	}
	for i, c := range candidates {
		if i == bestIdx {
			continue
		}
		obsolete = append(obsolete, c)
	}
	return winner, obsolete
}

// reconcileRouterHandoverAndDuplicates resolves duplicate local router panes,
// cleans up obsolete handover markers across Hub restarts, and keeps persisted
// canonical router state aligned with the active healthy router.
func (sp *Super) reconcileRouterHandoverAndDuplicates(ctx context.Context, live map[string]liveAgent, routerCandidates []liveAgent, localOK bool, now time.Time) {
	if sp == nil || !localOK {
		return
	}
	if len(routerCandidates) > 1 {
		winner, obsolete := sp.partitionRouterCandidates(routerCandidates)
		if winner.Pane != "" {
			live[routerName] = winner
			if sp.s != nil && sp.s.herdr != nil {
				sp.s.herdr.Remember(winner.Pane, routerName)
			}
		} else {
			delete(live, routerName)
		}
		for _, dup := range obsolete {
			if dup.Pane == "" || dup.Pane == winner.Pane {
				continue
			}
			sp.closeRouterPaneOnly(ctx, dup.Pane, winner.Pane)
			log.Printf("router dedup: retired obsolete duplicate router pane=%s session=%s (canonical pane=%s session=%s)", dup.Pane, dup.Session, winner.Pane, winner.Session)
		}
	}

	sp.mu.Lock()
	var hCopy *handover
	if sp.handover != nil {
		cp := *sp.handover
		hCopy = &cp
	}
	launching := sp.routerLaunching
	dreaming := sp.dream != nil
	fresh := sp.routerFresh
	var canonCopy *routerCanonicalState
	if c := sp.routerCanonicalLocked(); c != nil {
		cp := *c
		canonCopy = &cp
	}
	sp.mu.Unlock()

	// Pick up a persisted active_handover marker if present in SQLite (e.g. after Hub restart).
	if hCopy == nil {
		if hm, ok := sp.loadActiveHandover(); ok {
			restored := &handover{
				at:      hm.At,
				kind:    hm.Kind,
				session: hm.Session,
				pane:    hm.Pane,
				pct:     hm.Pct,
				worked:  hm.Worked,
			}
			if ra, alive := live[routerName]; alive && !restored.matchesPaneOrSession(ra.Pane, ra.Kind, ra.Session) && !sp.isEndedRouterSession(ra.Kind, ra.Session) {
				sp.retireSupersededHandover(ctx, restored, ra, now)
				return
			}
			sp.mu.Lock()
			if sp.handover == nil {
				sp.handover = restored
			}
			cp := *sp.handover
			hCopy = &cp
			sp.mu.Unlock()
		}
	}

	ra, alive := live[routerName]
	if hCopy != nil {
		if alive {
			if !hCopy.matchesPaneOrSession(ra.Pane, ra.Kind, ra.Session) &&
				((hCopy.pane != "" && ra.Pane != "" && ra.Pane != hCopy.pane) || (hCopy.session != "" && ra.Session != "" && ra.Session != hCopy.session)) &&
				!sp.isEndedRouterSession(ra.Kind, ra.Session) {
				sp.retireSupersededHandover(ctx, hCopy, ra, now)
			}
		} else if !launching && !dreaming {
			// The old router pane undergoing handover is already gone (e.g. closed
			// during a Hub restart): archive its session and clear the handover guard
			// so a fresh canonical router can launch cleanly without wedging.
			if hCopy.session != "" && sp.s != nil && !sp.isEndedRouterSession(hCopy.kind, hCopy.session) {
				endedAt := now
				if endedAt.IsZero() {
					endedAt = time.Now()
				}
				hAt := hCopy.at
				if hAt.IsZero() {
					hAt = endedAt
				}
				sp.s.remember(&Ended{
					Kind:    hCopy.kind,
					Cwd:     sp.routerDir(),
					Name:    routerName,
					Session: hCopy.session,
					Ended:   endedAt,
					Title:   "Collie · 交接前的会话（" + hAt.Format("01-02 15:04") + "）",
				})
			}
			if hCopy.pane != "" {
				sp.closeRouterPaneOnly(ctx, hCopy.pane, "")
			}
			sp.mu.Lock()
			if sp.handover != nil && sp.handover.matchesPaneOrSession(hCopy.pane, hCopy.kind, hCopy.session) {
				sp.clearActiveHandover()
				sp.handover = nil
			}
			sp.routerUsage = ctxUsage{}
			sp.routerPrevUnflushed = nil
			sp.resetRouterBaselineLocked(true)
			sp.routerLaunchAt = time.Time{}
			sp.notifyPendingUpdateWakeLocked()
			sp.mu.Unlock()
			log.Printf("handover: cleared orphaned handover for gone pane=%s session=%s", hCopy.pane, hCopy.session)
		}
		return
	}

	if alive && !fresh && ra.Session != "" && sp.isEndedRouterSession(ra.Kind, ra.Session) && canonCopy != nil &&
		((canonCopy.Session != "" && canonCopy.Session != ra.Session) || (canonCopy.PaneID != "" && canonCopy.PaneID != ra.Pane)) {
		// An already-handed-over router pane superseded by a newer canonical router
		// reappeared alone (e.g. herdr restored an old pane after restart): retire it
		// so a fresh canonical session starts instead of resurrecting the old one.
		sp.closeRouterPaneOnly(ctx, ra.Pane, "")
		delete(live, routerName)
		log.Printf("router recovery: retired superseded ended router pane=%s session=%s (canonical pane=%s session=%s)", ra.Pane, ra.Session, canonCopy.PaneID, canonCopy.Session)
		return
	}

	if alive && !launching {
		sp.mu.Lock()
		if !sp.routerLaunching && !sp.handoverBusyLocked() {
			sp.observeCanonicalRouterLocked(ra, now)
		}
		sp.mu.Unlock()
	}
}

type tickFinishedWorker struct {
	w             *Worker
	blocked       bool
	settledStatus string
	turnAt        time.Time
	errorOnly     bool
	fromWaiting   bool
}

type tickWorkerAckCheck struct {
	w   *Worker
	ack pendingWorkerDelivery
	a   liveAgent
}

type tickNoAgentCheck struct {
	w     *Worker
	a     liveAgent
	since time.Time
}

type tickGoneArchive struct {
	wk   Worker
	subs []string
}

type tickStaleWorkingCheck struct {
	w        *Worker
	a        liveAgent
	mark     workerStaleWorkingMark
	prev     string
	sentAt   time.Time
	inFlight bool
	hasTimer bool
	turnAt   time.Time
}

// tickPlan carries the immutable/owned work items computed under Super.mu during
// Phase 1 so subsequent phases execute herdr/file I/O strictly outside the lock.
type tickPlan struct {
	paused                bool
	askPermissions        bool
	routerAlive           bool
	wakeRouterAfterHerdr  bool
	blockedRouterPane     string
	blockedRouterKind     string
	rememberPanes         [][2]string
	fin                   []tickFinishedWorker
	staleWorkingChecks    []tickStaleWorkingCheck
	goneArchives          []tickGoneArchive
	noAgentChecks         []tickNoAgentCheck
	trustWorkers          []*Worker
	blockedAuthWorkers    []*Worker
	blockedSurfaceWorkers []*Worker
	reconcile             []gcReconcile
	pendingAcks           []tickWorkerAckCheck
	startingChecks        []*Worker
	deliveries            map[string][]*Trigger
}

func (sp *Super) tick(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	snapAt := sp.now()
	live, liveByPane, routerCandidates, answered, ok := sp.liveSnapshotWithRouters(ctx)
	if !ok {
		sp.mu.Lock()
		sp.herdrWasDown = true
		sp.mu.Unlock()
		return // herdr unavailable; keep everything queued
	}
	if sp.hasStartingRecoveryPending() {
		sp.recoverStartingWorkers(ctx)
		if l2, lbp2, rc2, ans2, ok2 := sp.liveSnapshotWithRouters(ctx); ok2 {
			live, liveByPane, routerCandidates, answered = l2, lbp2, rc2, ans2
		}
	}
	now := sp.now()
	localOK := answered[""]
	sp.reconcileRouterHandoverAndDuplicates(ctx, live, routerCandidates, localOK, now)

	// Phase 1 (lock-only snapshot & pure state transitions, zero external I/O):
	// fire due timers, reconcile worker lifecycle state, route queued triggers,
	// and update router presence/idle watermarks.
	plan := sp.snapshotTickState(live, liveByPane, answered, localOK, snapAt, now)

	// Phase 2 (lock-free I/O + narrow lock commits):
	// remember unnamed panes, screen-check blocked router/worker panes for CLI
	// auth walls, auto-trust folders, and commit blocked-dialog activity/surfacing.
	sp.processBlockedTickPanes(ctx, live, &plan, now)

	// Phase 3 (lock-free worker I/O):
	// archive gone sessions, reconcile hibernating workers, settle completed turns,
	// verify post-delivery worker acks, and cross-check no-agent/startup timeouts.
	sp.runWorkerTickIO(ctx, live, &plan, now)

	if plan.paused {
		return
	}

	// Phase 4 (router health + lock-free delivery dispatch):
	// recover router after herdr restart, reconcile bypass launch flags, detect
	// stale-working & verify router acks, then deliver trigger batches.
	routerStale := sp.dispatchTickDeliveries(parent, ctx, live, answered, localOK, &plan, now)

	// Phase 5 (post-delivery router settlement, lifecycle hooks, watchdog & GC):
	sp.finalizeTickMaintenance(parent, ctx, live, answered, &plan, routerStale, now)
}

// snapshotTickState executes Phase 1 of tick() under Super.mu with zero I/O,
// updating pure in-memory state transitions and collecting the lock-free work
// plan for Phases 2–5.
func (sp *Super) snapshotTickState(live, liveByPane map[string]liveAgent, answered map[string]bool, localOK bool, snapAt, now time.Time) tickPlan {
	plan := tickPlan{
		deliveries: map[string][]*Trigger{},
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()

	plan.paused = sp.st.Settings.Paused
	plan.askPermissions = sp.st.Settings.AskPermissions
	herdrRecovered := false
	if !localOK {
		sp.herdrWasDown = true
	} else if sp.herdrWasDown {
		sp.herdrWasDown = false
		sp.routerLaunchAt = time.Time{} // allow immediate router recovery after herdr restarts
		sp.bypassVerified = nil         // re-verify live bypass/model flags on panes herdr restored
		herdrRecovered = true
		log.Printf("super: local herdr reconnected")
	}

	sp.fireDueTimersLocked(now)
	sp.reconcileWorkersTickLocked(live, liveByPane, answered, snapAt, now, &plan)
	sp.routeQueuedTriggersLocked(&plan)
	sp.updateRouterPresenceLocked(live, localOK, herdrRecovered, now, &plan)
	return plan
}

func (sp *Super) fireDueTimersLocked(now time.Time) {
	for _, t := range sp.st.Timers {
		if t.Enabled && !t.NextRun.After(now) {
			at := now
			t.LastRun = &at
			t.advance(now)
			trig := sp.ingestLocked("timer", t.Thread, t.ID, t.Text, "", t.Target, t.ID)
			if trig != nil {
				if tp := cleanTopic(t.Topic); tp != "" {
					trig.Topic = tp
				}
				t.FireCount++
				run := TimerRun{
					TriggerID: trig.ID,
					FiredAt:   at,
					Status:    timerRunStatusRunning,
				}
				if trig.Status == "ignored" {
					end := at
					run.EndedAt = &end
					run.Status = timerRunStatusSilent
				}
				t.Runs = prependTimerRun(t.Runs, run)
				sp.changedLocked()
			}
		}
	}
}

func (sp *Super) recordWorkerBlockedAtLocked(name string, now time.Time) {
	if sp.workerBlockedAt == nil {
		sp.workerBlockedAt = map[string]time.Time{}
	}
	if sp.workerBlockedAt[name].IsZero() {
		sp.workerBlockedAt[name] = now
	}
}

func (sp *Super) noteWorkerEnteredWorkingLocked(name string, now time.Time) {
	sp.initWorkerRetryMapsLocked()
	sp.workerTurnAt[name] = now
	delete(sp.workerPromptAt, name)
	delete(sp.workerPendingAck, name)
	delete(sp.workerWatchdog, name)
	delete(sp.lastScreen, name)
	sp.markWorkerPostReportWorkLocked(name)
}

func (sp *Super) reconcileWorkersTickLocked(live, liveByPane map[string]liveAgent, answered map[string]bool, snapAt, now time.Time, plan *tickPlan) {
	for _, w := range sp.st.Workers {
		sp.reconcileWorkerTickLocked(w, live, liveByPane, answered, snapAt, now, plan)
	}
}

func (sp *Super) reconcileWorkerTickLocked(w *Worker, live, liveByPane map[string]liveAgent, answered map[string]bool, snapAt, now time.Time, plan *tickPlan) {
	wMachine := w.Machine
	if wMachine == "" && w.PaneID != "" {
		wMachine = machineOf(w.PaneID)
	}
	if !answered[wMachine] {
		// That machine's herdr is restarting or unreachable right now:
		// leave worker state and queued triggers intact until it answers again.
		return
	}
	if w.Hibernating {
		if !sp.isWorkerGCClosingLocked(w) {
			_, alive := live[w.Name]
			plan.reconcile = append(plan.reconcile, gcReconcile{name: w.Name, worker: w, createdAt: w.CreatedAt, alive: alive})
		}
		return
	}
	if w.Stopped {
		sp.clearWorkerEndedRuntimeLocked(w.Name)
		return
	}
	if w.Ended {
		// herdr restored its pane (a herdr restart or update): it's back.
		if a, ok := live[w.Name]; ok && w.Status == workerStatusGone && w.PaneID != "" && !sp.isRecentlyClosedPaneLocked(a.Pane, now) && (a.Pane == w.PaneID || machineOf(a.Pane) == wMachine) {
			restoredStatus, okStatus := normalizeLiveWorkerStatus(a.Status)
			if !okStatus {
				restoredStatus = workerStatusUnknown
			}
			w.Ended = false
			w.EndedAt = time.Time{}
			w.PaneID = a.Pane
			if sp.workerSeenLive == nil {
				sp.workerSeenLive = map[string]bool{}
			}
			sp.workerSeenLive[w.Name] = true
			delete(sp.workerMissed, w.Name)
			if restoredStatus == workerStatusBlocked {
				w.IdleSince = nil
				plan.blockedAuthWorkers = append(plan.blockedAuthWorkers, w)
				sp.recordWorkerBlockedAtLocked(w.Name, now)
				if !plan.askPermissions {
					plan.trustWorkers = append(plan.trustWorkers, w)
					plan.blockedSurfaceWorkers = append(plan.blockedSurfaceWorkers, w)
				} else if sp.markWorkerBlockedLocked(w.Name, now, plan.askPermissions) {
					sp.addEntryLocked("event", w.Thread, w.Name+" 等你确认", w.Name, "blocked")
				}
			} else {
				sp.clearWorkerBlockedLocked(w.Name)
				switch restoredStatus {
				case workerStatusWorking:
					w.IdleSince = nil
					sp.noteWorkerEnteredWorkingLocked(w.Name, now)
				case workerStatusIdle, workerStatusDone:
					t := now
					w.IdleSince = &t
				default:
					w.IdleSince = nil
				}
			}
			sp.transitionWorkerStatusLocked(w, restoredStatus, workerTransitionHerdrPaneRestored)
			sp.ingestWorkerEventLocked(w.Thread, w.Name, fmt.Sprintf("worker %s is back: herdr restored its pane (status %s).", w.Name, restoredStatus), w.Name+" 回来了（herdr 恢复了它的窗格）", "info")
			sp.changedLocked()
		}
		return
	}
	a, alive := live[w.Name]
	if !alive && w.PaneID != "" {
		if pa, ok := liveByPane[w.PaneID]; ok && (pa.Name == "" || pa.Name == w.Name) {
			a, alive = pa, true
			live[w.Name] = pa
			if pa.Name == "" {
				plan.rememberPanes = append(plan.rememberPanes, [2]string{w.PaneID, w.Name})
			}
		}
	}
	if !alive {
		sp.reconcileMissingWorkerLocked(w, snapAt, now, plan)
		return
	}
	if w.Status == "starting" {
		if sp.isWorkerSpawningLocked(w) {
			return
		}
		if a.Kind == "" || a.Status == "" || a.Status == "unknown" || a.Status == "starting" {
			return
		}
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
			plan.noAgentChecks = append(plan.noAgentChecks, tickNoAgentCheck{w: w, a: a, since: since})
		}
		return
	}
	delete(sp.noAgent, w.Name)
	if a.Status != "working" {
		delete(sp.workerStaleWorking, w.Name)
	}
	if a.Session != "" && a.Session != w.Session {
		if !sp.sessionOwnedByOtherWorkerLocked(wMachine, w.Kind, a.Session, w.Name) {
			w.Session = a.Session
			sp.dirty = true
		}
	}
	prev := w.Status
	if a.Status == "blocked" && now.Sub(sp.lastAnswer[a.Pane]) < 2*time.Second {
		return // give a just-answered dialog a moment to clear (or show the next one)
	}
	if prev == "error" || prev == "retrying" {
		sp.reconcileWorkerErrorOrRetryingLocked(w, a, prev, now, plan)
		return
	}
	if prev == "waiting" {
		sp.reconcileWorkerWaitingLocked(w, a, now, plan)
		return
	}
	if a.Status != prev {
		if prev == workerStatusDone && a.Status == workerStatusIdle {
			if _, hasAck := sp.workerPendingAck[w.Name]; !hasAck && sp.workerPromptAt[w.Name].IsZero() {
				// Keep sticky "done" across idle-prompt polls after a closing
				// `collie report` until a new prompt or turn begins.
				w.PaneID = a.Pane
				sp.reconcileWorkerSteadyStateLocked(w, a, now, plan)
				return
			}
		}
		sp.reconcileWorkerStatusChangeLocked(w, a, prev, now, plan)
		return
	}
	sp.reconcileWorkerSteadyStateLocked(w, a, now, plan)
}

func (sp *Super) reconcileMissingWorkerLocked(w *Worker, snapAt, now time.Time, plan *tickPlan) {
	if sp.bypassRelaunching[w.Name] {
		return
	}
	if w.Status == "starting" {
		if !w.CreatedAt.IsZero() && !snapAt.Before(w.CreatedAt) && now.Sub(w.CreatedAt) >= sp.startupSoftTimeout() {
			plan.startingChecks = append(plan.startingChecks, w)
		}
		return
	}
	if w.Status == "failed" {
		return
	}
	readyAt := sp.workerReadyAt[w.Name]
	// Causality guard: if this live snapshot started before the worker
	// was created or before startAgent completed, the snapshot cannot
	// prove the pane is gone.
	if (!w.CreatedAt.IsZero() && snapAt.Before(w.CreatedAt)) ||
		(!readyAt.IsZero() && snapAt.Before(readyAt)) {
		return
	}
	// Startup grace: before we have seen a new worker alive at least
	// once, allow a brief window for herdr/remote nodes to surface it.
	if !sp.workerSeenLive[w.Name] {
		ref := readyAt
		if ref.IsZero() {
			ref = w.CreatedAt
		}
		if !ref.IsZero() && now.Sub(ref) < workerStartGrace {
			return
		}
	}
	// Consecutive-miss debounce (3 ticks ≈ 4.5s) absorbs single-frame
	// herdr/tunnel glitches without falsely emitting exited -> is back.
	if sp.workerMissed == nil {
		sp.workerMissed = map[string]int{}
	}
	sp.workerMissed[w.Name]++
	if sp.workerMissed[w.Name] < workerMissThreshold {
		return
	}
	sp.clearWorkerEndedRuntimeLocked(w.Name)
	w.markEnded(now)
	w.IdleSince = nil
	sp.transitionWorkerStatusLocked(w, workerStatusGone, workerTransitionPaneMissing)
	if strings.TrimSpace(w.Session) != "" {
		plan.goneArchives = append(plan.goneArchives, tickGoneArchive{wk: *w, subs: sp.workerSubscribersLocked(w.Name)})
	}
	sp.ingestWorkerEventLocked(w.Thread, w.Name, fmt.Sprintf("worker %s exited (its herdr pane is gone).", w.Name), w.Name+" 已退出", "info")
}

func (sp *Super) reconcileWorkerErrorOrRetryingLocked(w *Worker, a liveAgent, prev string, now time.Time, plan *tickPlan) {
	w.PaneID = a.Pane
	staleMark, hasStale := sp.workerStaleWorking[w.Name]
	validStale := hasStale && (staleMark.paneID == "" || a.Pane == "" || staleMark.paneID == a.Pane)
	if hasStale && !validStale {
		delete(sp.workerStaleWorking, w.Name)
	}
	switch a.Status {
	case "working":
		if validStale {
			plan.staleWorkingChecks = append(plan.staleWorkingChecks, tickStaleWorkingCheck{
				w:        w,
				a:        a,
				mark:     staleMark,
				prev:     prev,
				sentAt:   sp.workerRetrySentAt[w.Name],
				inFlight: sp.workerRetryInFlight[w.Name],
				hasTimer: sp.workerRetryTimers[w.Name] != nil,
				turnAt:   sp.workerTurnAt[w.Name],
			})
			return
		}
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
			if t := sp.workerRetryTimers[w.Name]; t != nil {
				t.Stop()
				delete(sp.workerRetryTimers, w.Name)
				sp.workerRetryGen[w.Name]++
			}
			delete(sp.workerRetryInFlight, w.Name)
			delete(sp.workerRetrySentAt, w.Name)
			w.LastError = ""
		}
		sp.clearWorkerBlockedLocked(w.Name)
		delete(sp.workerBgCheckAt, w.Name)
		delete(sp.workerStartupWarned, w.Name)
		w.IdleSince = nil
		sp.noteWorkerEnteredWorkingLocked(w.Name, now)
		sp.transitionWorkerStatusLocked(w, workerStatusWorking, workerTransitionLiveWorking)
		sp.changedLocked()
	case "blocked":
		sp.cancelWorkerRetryLocked(w.Name)
		delete(sp.workerBgCheckAt, w.Name)
		delete(sp.workerPendingAck, w.Name)
		delete(sp.workerStartupWarned, w.Name)
		sp.markWorkerPostReportWorkLocked(w.Name)
		w.IdleSince = nil
		sp.recordWorkerBlockedAtLocked(w.Name, now)
		sp.transitionWorkerStatusLocked(w, workerStatusBlocked, workerTransitionLiveBlocked)
		sp.changedLocked()
		plan.fin = append(plan.fin, tickFinishedWorker{w: w, blocked: true})
	default:
		// Keep "error" or "retrying" sticky while herdr reports "idle"/"done"/"unknown"
		// so an errored worker is never mislabeled as "done".
		if prev == "retrying" {
			sentAt := sp.workerRetrySentAt[w.Name]
			if !sentAt.IsZero() && now.Sub(sentAt) >= sp.fastSettleDelay() && (a.Status == "idle" || a.Status == "done") {
				turnAt := sp.workerTurnAt[w.Name]
				delete(sp.workerRetrySentAt, w.Name)
				delete(sp.workerRetryInFlight, w.Name)
				// Always route through workerSettled so API error detection and
				// post-report work verification are never bypassed by `collie report`.
				plan.fin = append(plan.fin, tickFinishedWorker{w: w, blocked: false, settledStatus: a.Status, turnAt: turnAt})
			} else if sentAt.IsZero() && !sp.workerRetryInFlight[w.Name] && sp.workerRetryTimers[w.Name] == nil && !plan.paused {
				// Orphaned "retrying" restored across a hub restart: resume backoff or fail cleanly.
				cls := classifyWorkerAPIError(w.LastError)
				waits := sp.workerRetryWaitsFor(cls)
				if !cls.ContentBlocked && w.RetryCount > 0 && w.RetryCount <= len(waits) {
					sp.scheduleWorkerRetryLocked(w.Name, waits[w.RetryCount-1], w.LastError)
				} else {
					sp.failWorkerAPIErrorLocked(w, w.LastError, "", w.RetryCount)
				}
			}
		}
	}
}

func (sp *Super) reconcileWorkerWaitingLocked(w *Worker, a liveAgent, now time.Time, plan *tickPlan) {
	w.PaneID = a.Pane
	switch a.Status {
	case "working":
		delete(sp.workerBgCheckAt, w.Name)
		sp.clearWorkerBlockedLocked(w.Name)
		delete(sp.workerStartupWarned, w.Name)
		w.IdleSince = nil
		sp.noteWorkerEnteredWorkingLocked(w.Name, now)
		sp.transitionWorkerStatusLocked(w, workerStatusWorking, workerTransitionLiveWorking)
		sp.changedLocked()
	case "blocked":
		delete(sp.workerBgCheckAt, w.Name)
		delete(sp.workerPendingAck, w.Name)
		delete(sp.workerStartupWarned, w.Name)
		sp.markWorkerPostReportWorkLocked(w.Name)
		w.IdleSince = nil
		sp.recordWorkerBlockedAtLocked(w.Name, now)
		sp.transitionWorkerStatusLocked(w, workerStatusBlocked, workerTransitionLiveBlocked)
		sp.changedLocked()
		plan.fin = append(plan.fin, tickFinishedWorker{w: w, blocked: true})
	case "idle", "done":
		turnAt := sp.workerTurnAt[w.Name]
		if lastCheck := sp.workerBgCheckAt[w.Name]; lastCheck.IsZero() || now.Sub(lastCheck) >= sp.bgRecheckInterval() {
			// Background task/timer may have finished without starting a new turn.
			// Re-check the footer via workerSettled so genuine completion is never missed.
			sp.initWorkerRetryMapsLocked()
			sp.workerBgCheckAt[w.Name] = now
			plan.fin = append(plan.fin, tickFinishedWorker{w: w, blocked: false, settledStatus: a.Status, turnAt: turnAt, fromWaiting: true})
		}
	}
}

func (sp *Super) reconcileWorkerStatusChangeLocked(w *Worker, a liveAgent, prev string, now time.Time, plan *tickPlan) {
	w.PaneID = a.Pane
	nextStatus, ok := normalizeLiveWorkerStatus(a.Status)
	if !ok {
		return
	}
	if nextStatus == prev {
		return
	}
	if prev == workerStatusStarting && nextStatus != workerStatusStarting {
		delete(sp.workerStartupWarned, w.Name)
	}
	rt, hasPendingReport := sp.workerReportState[w.Name]
	pendingReportReady := hasPendingReport && !rt.reportAt.IsZero()
	if (prev == workerStatusWorking || ((prev == workerStatusStarting || prev == workerStatusIdle) && pendingReportReady)) &&
		(nextStatus == workerStatusDone || nextStatus == workerStatusIdle) {
		turnAt := sp.workerTurnAt[w.Name]
		delete(sp.workerPromptAt, w.Name)
		delete(sp.workerPendingAck, w.Name)
		if base, hasBase := sp.workerBaseline[w.Name]; hasBase && base.resumed && base.deliveredAt.IsZero() {
			// Startup/reconnect jitter during `spawn --resume` before the new
			// brief has even been delivered must never settle and emit a prior
			// turn's final message.
			sp.clearWorkerBlockedLocked(w.Name)
			t := now
			w.IdleSince = &t
			sp.transitionWorkerStatusLocked(w, nextStatus, workerTransitionResumedJitter)
			sp.changedLocked()
			return
		}
		// Always defer settlement to workerSettled so model API error detection
		// always runs (never swallowed by `collie report`) and Hub can verify
		// whether `collie report` genuinely closed the turn or was followed by more work.
		plan.fin = append(plan.fin, tickFinishedWorker{w: w, blocked: false, settledStatus: nextStatus, turnAt: turnAt})
		return
	}
	if nextStatus != workerStatusBlocked {
		sp.clearWorkerBlockedLocked(w.Name)
	}
	if nextStatus == workerStatusWorking {
		sp.noteWorkerEnteredWorkingLocked(w.Name, now)
	}
	if nextStatus == workerStatusIdle || nextStatus == workerStatusDone {
		t := now
		w.IdleSince = &t
		if nextStatus == workerStatusDone {
			turnAt := sp.workerTurnAt[w.Name]
			base, hasBase := sp.workerBaseline[w.Name]
			if !(hasBase && base.resumed && base.deliveredAt.IsZero()) {
				plan.fin = append(plan.fin, tickFinishedWorker{w: w, blocked: false, settledStatus: nextStatus, turnAt: turnAt, errorOnly: true})
			}
		}
	} else {
		w.IdleSince = nil
	}
	if nextStatus == workerStatusBlocked {
		delete(sp.workerPendingAck, w.Name)
		sp.markWorkerPostReportWorkLocked(w.Name)
		sp.recordWorkerBlockedAtLocked(w.Name, now)
		plan.fin = append(plan.fin, tickFinishedWorker{w: w, blocked: true})
	}
	sp.transitionWorkerStatusLocked(w, nextStatus, workerTransitionLiveSync)
	sp.changedLocked()
}

func (sp *Super) reconcileWorkerSteadyStateLocked(w *Worker, a liveAgent, now time.Time, plan *tickPlan) {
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
		w.PaneID = a.Pane
		plan.blockedAuthWorkers = append(plan.blockedAuthWorkers, w)
		sp.recordWorkerBlockedAtLocked(w.Name, now)
		if !plan.askPermissions {
			// A worker that started or recovered directly in "blocked" (e.g.
			// agent_not_ready on folder trust or herdr pane restore) did not
			// transition status; still check folder trust proactively.
			plan.trustWorkers = append(plan.trustWorkers, w)
			plan.blockedSurfaceWorkers = append(plan.blockedSurfaceWorkers, w)
		} else if sp.markWorkerBlockedLocked(w.Name, now, plan.askPermissions) {
			sp.addEntryLocked("event", w.Thread, w.Name+" 等你确认", w.Name, "blocked")
			sp.changedLocked()
		}
	}
	if a.Status == "idle" || a.Status == "done" {
		if rt, ok := sp.workerReportState[w.Name]; ok && !rt.reportAt.IsZero() &&
			(a.Status == workerStatusDone || now.Sub(rt.reportAt) >= sp.fastSettleDelay()) {
			base, hasBase := sp.workerBaseline[w.Name]
			if !(hasBase && base.resumed && base.deliveredAt.IsZero()) {
				turnAt := sp.workerTurnAt[w.Name]
				delete(sp.workerPromptAt, w.Name)
				delete(sp.workerPendingAck, w.Name)
				w.PaneID = a.Pane
				plan.fin = append(plan.fin, tickFinishedWorker{w: w, blocked: false, settledStatus: a.Status, turnAt: turnAt})
			}
		} else if asked := sp.workerPromptAt[w.Name]; !asked.IsZero() && now.Sub(asked) >= sp.fastSettleDelay() {
			turnAt := sp.workerTurnAt[w.Name]
			delete(sp.workerPromptAt, w.Name)
			plan.fin = append(plan.fin, tickFinishedWorker{w: w, blocked: false, settledStatus: a.Status, turnAt: turnAt, errorOnly: true})
		}
		if ack, ok := sp.workerPendingAck[w.Name]; ok && !plan.paused && sp.agentReadyForAckLocked(w.Name, a) {
			if sp.workerReportedSinceLocked(w, ack.deliveredAt, now) {
				delete(sp.workerPendingAck, w.Name)
			} else if now.Sub(ack.deliveredAt) >= sp.ackDelay() {
				w.PaneID = a.Pane
				plan.pendingAcks = append(plan.pendingAcks, tickWorkerAckCheck{w: w, ack: ack, a: a})
			}
		}
	}
}

func (sp *Super) routeQueuedTriggersLocked(plan *tickPlan) {
	// Route queued triggers to sessions: subscribed workers first (fast path), router otherwise.
	now := sp.now()
	for _, t := range sp.st.Triggers {
		if t.Status != "queued" {
			continue
		}
		if sp.isChatDeleteHeldLocked(t, now) {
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
			plan.deliveries[target] = append(plan.deliveries[target], t)
		}
	}
}

func (sp *Super) updateRouterPresenceLocked(live map[string]liveAgent, localOK, herdrRecovered bool, now time.Time, plan *tickPlan) {
	ra, routerAlive := live[routerName]
	plan.routerAlive = routerAlive
	sp.reconcileRestoredRouterTurnLocked(live, localOK, now)
	sp.reconcileCrashedRouterTurnLocked(routerAlive, localOK, now)
	if routerAlive {
		sp.routerWasAlive = true
		if ra.Status == "blocked" {
			plan.blockedRouterPane = ra.Pane
			plan.blockedRouterKind = ra.Kind
		}
		if ra.Status == "working" && !sp.routerStaleWorking {
			sp.routerIdleSince = time.Time{}
		} else if (ra.Status == "idle" || ra.Status == "done") && sp.routerAskedAt.IsZero() && len(sp.routerPendingAck) == 0 && !sp.routerLaunching && !sp.routerRetrying && !sp.handoverBusyLocked() && sp.dream == nil {
			if sp.routerIdleSince.IsZero() {
				sp.routerIdleSince = now
			}
		}
	} else {
		sp.routerIdleSince = time.Time{}
		if localOK && herdrRecovered && sp.routerWasAlive {
			plan.wakeRouterAfterHerdr = true
		}
	}
	if !sp.routerDebounceDueAt.IsZero() && !now.Before(sp.routerDebounceDueAt) {
		sp.routerDebounceDueAt = time.Time{}
	}
}

// processBlockedTickPanes executes Phase 2 of tick() strictly outside Super.mu:
// herdr pane remember/read/trust/auth-wall I/O runs lock-free, followed by narrow
// lock commits for screen activity, answered dialogs, and blocked-dialog surfacing.
func (sp *Super) processBlockedTickPanes(ctx context.Context, live map[string]liveAgent, plan *tickPlan, now time.Time) {
	for _, p := range plan.rememberPanes {
		sp.s.herdr.Remember(p[0], p[1])
	}

	// Detect an underlying CLI sign-in wall on a blocked router pane before
	// auto-trusting folders or queuing delivery, and close it cleanly instead
	// of letting the user hit a misleading "Collie needs confirmation" loop.
	routerAuthStopped := false
	routerAuthPending := false
	if plan.blockedRouterPane != "" {
		if rr, rerr := sp.s.herdr.Read(ctx, plan.blockedRouterPane, "detection", "text", 0); rerr == nil {
			if wall, ok := detectCLIAuthWallEx(rr.Text, sp.routerAuthDetectOptions()); ok {
				if sp.confirmAuthWall(routerName, plan.blockedRouterPane, wall, now) {
					sp.handleRouterAuthWall(ctx, plan.blockedRouterPane, plan.blockedRouterKind, wall)
					routerAuthStopped = true
					delete(live, routerName)
					plan.routerAlive = false
				} else {
					routerAuthPending = true
				}
			} else {
				sp.clearAuthWallPending(routerName)
			}
		}
		if !routerAuthStopped && !routerAuthPending {
			sp.trustOwnDir(ctx, plan.blockedRouterPane)
		}
	}
	authStoppedWorkers := map[string]bool{}
	for _, w := range plan.blockedAuthWorkers {
		if w.PaneID == "" {
			continue
		}
		if rr, rerr := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0); rerr == nil {
			if matched, _ := sp.handleWorkerScreenAuthWall(ctx, w, w.PaneID, rr.Text, now); matched {
				authStoppedWorkers[w.Name] = true
			} else {
				sp.clearAuthWallPending(w.Name)
				sp.mu.Lock()
				if cur := sp.st.Workers[w.Name]; cur == w && !w.Stopped && !w.Ended && w.Status == "blocked" {
					sp.observeWorkerBlockedScreenLocked(w.Name, w.PaneID, rr, now)
				}
				sp.mu.Unlock()
			}
		}
	}
	for _, w := range plan.trustWorkers {
		if authStoppedWorkers[w.Name] {
			continue
		}
		if sp.answerTrust(ctx, w.PaneID, w.Cwd) {
			sp.mu.Lock()
			if cur := sp.st.Workers[w.Name]; cur == w && !w.Ended && !w.Stopped {
				sp.noteAnsweredLocked(w)
			}
			sp.mu.Unlock()
			log.Printf("worker %s: trusted its folder %s", w.Name, w.Cwd)
		}
	}
	for _, w := range plan.blockedSurfaceWorkers {
		if authStoppedWorkers[w.Name] {
			continue
		}
		sp.mu.Lock()
		if cur := sp.st.Workers[w.Name]; cur == w && !w.Stopped && !w.Ended && w.Status == "blocked" {
			if sp.markWorkerBlockedLocked(w.Name, now, sp.st.Settings.AskPermissions) {
				sp.addEntryLocked("event", w.Thread, w.Name+" 等你确认", w.Name, "blocked")
				sp.changedLocked()
			}
		}
		sp.mu.Unlock()
	}
}

// runWorkerTickIO executes Phase 3 of tick() outside Super.mu so worker session
// archiving, hibernation reconciliation, turn settlement, ack verification, and
// no-agent/startup liveness checks never hold the state mutex across file/herdr I/O.
func (sp *Super) runWorkerTickIO(ctx context.Context, live map[string]liveAgent, plan *tickPlan, now time.Time) {
	for _, ga := range plan.goneArchives {
		wk := ga.wk
		sp.archiveWorkerSession(&wk, ga.subs, "gone", now)
	}
	for _, r := range plan.reconcile {
		sp.reconcileHibernatingWorker(ctx, r, now)
	}
	for _, f := range plan.fin {
		sp.workerSettled(ctx, f.w, f.blocked, f.settledStatus, f.turnAt, f.errorOnly, f.fromWaiting)
	}
	for _, sc := range plan.staleWorkingChecks {
		sp.reconcileStaleWorkingWorker(ctx, sc, plan.paused, now)
	}
	for _, ck := range plan.pendingAcks {
		sp.verifyWorkerPendingAck(ctx, ck.w, ck.ack, ck.a)
	}
	for _, nc := range plan.noAgentChecks {
		sp.handleNoAgentTimeout(ctx, nc.w, nc.a, nc.since, now)
	}
	for _, sw := range plan.startingChecks {
		sp.checkStartingWorker(ctx, sw, live, now)
	}
}

// reconcileStaleWorkingWorker performs lock-free screen verification in Phase 3
// for an error/retrying worker whose herdr pane still reports "working".
func (sp *Super) reconcileStaleWorkingWorker(ctx context.Context, ck tickStaleWorkingCheck, paused bool, now time.Time) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || ck.w == nil || ck.a.Pane == "" {
		return
	}
	res, err := sp.s.herdr.Read(ctx, ck.a.Pane, "detection", "text", 0)
	if err != nil {
		return
	}
	screen := res.Text
	if screenLooksActivelyWorking(screen) {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		cur := sp.st.Workers[ck.w.Name]
		if cur != ck.w || cur.Stopped || cur.Ended || (cur.Status != "error" && cur.Status != "retrying") {
			return
		}
		delete(sp.workerStaleWorking, cur.Name)
		if cur.Status == "error" {
			sp.cancelWorkerRetryLocked(cur.Name)
			cur.LastError = ""
			cur.RetryCount = 0
		} else if !sp.workerRetryInFlight[cur.Name] && sp.workerRetrySentAt[cur.Name].IsZero() {
			sp.cancelWorkerRetryLocked(cur.Name)
			cur.LastError = ""
			cur.RetryCount = 0
		} else {
			if t := sp.workerRetryTimers[cur.Name]; t != nil {
				t.Stop()
				delete(sp.workerRetryTimers, cur.Name)
				sp.workerRetryGen[cur.Name]++
			}
			delete(sp.workerRetryInFlight, cur.Name)
			delete(sp.workerRetrySentAt, cur.Name)
			cur.LastError = ""
		}
		sp.clearWorkerBlockedLocked(cur.Name)
		delete(sp.workerBgCheckAt, cur.Name)
		delete(sp.workerStartupWarned, cur.Name)
		cur.IdleSince = nil
		sp.noteWorkerEnteredWorkingLocked(cur.Name, now)
		sp.transitionWorkerStatusLocked(cur, workerStatusWorking, workerTransitionStaleWorkingActive)
		sp.changedLocked()
		return
	}
	if ck.prev != "retrying" {
		return
	}
	retryAt := ck.sentAt
	if ck.mark.retriedAt.After(retryAt) {
		retryAt = ck.mark.retriedAt
	}
	if retryAt.IsZero() {
		if !ck.inFlight && !ck.hasTimer && !paused {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			cur := sp.st.Workers[ck.w.Name]
			if cur != ck.w || cur.Stopped || cur.Ended || cur.Status != "retrying" || sp.st.Settings.Paused {
				return
			}
			if !sp.workerRetrySentAt[cur.Name].IsZero() || sp.workerRetryInFlight[cur.Name] || sp.workerRetryTimers[cur.Name] != nil {
				return
			}
			cls := classifyWorkerAPIError(cur.LastError)
			waits := sp.workerRetryWaitsFor(cls)
			if !cls.ContentBlocked && cur.RetryCount > 0 && cur.RetryCount <= len(waits) {
				sp.scheduleWorkerRetryLocked(cur.Name, waits[cur.RetryCount-1], cur.LastError)
			} else {
				sp.failWorkerAPIErrorLocked(cur, cur.LastError, "", cur.RetryCount)
			}
		}
		return
	}
	elapsed := now.Sub(retryAt)
	if elapsed < sp.fastSettleDelay() {
		return
	}
	screenHash := progressHash(screen)
	if screenLooksIdle(screen) {
		if errInfo, isErr := sp.detectWorkerStaleAPIError(ctx, ck.w, screen, ck.a.TerminalTitle); isErr {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			cur := sp.st.Workers[ck.w.Name]
			if cur != ck.w || cur.Stopped || cur.Ended || cur.Status != "retrying" {
				return
			}
			delete(sp.workerRetryInFlight, cur.Name)
			delete(sp.workerRetrySentAt, cur.Name)
			sp.handleWorkerStaleWorkingErrorLocked(cur, ck.a.Pane, errInfo, screenHash, now)
			return
		}
		if ck.mark.hash != "" && screenHash != ck.mark.hash {
			sp.mu.Lock()
			cur := sp.st.Workers[ck.w.Name]
			if cur == ck.w && !cur.Stopped && !cur.Ended && cur.Status == "retrying" {
				delete(sp.workerRetryInFlight, cur.Name)
				delete(sp.workerRetrySentAt, cur.Name)
			}
			sp.mu.Unlock()
			sp.workerSettled(ctx, ck.w, false, "idle", ck.turnAt, false, false)
			return
		}
	}
	if elapsed >= workerStaleRetryStuckTimeout && (ck.mark.hash == "" || screenHash == ck.mark.hash) {
		fallbackMsg := firstNonEmpty(ck.mark.lastErr, ck.w.LastError, workerResendFallbackErrorText)
		errInfo := classifyWorkerAPIError(fallbackMsg)
		if errInfo.Message == "" {
			errInfo = workerAPIError{Message: workerResendFallbackErrorText, Retryable: true}
		}
		errInfo = sp.enrichWorkerAPIError(ck.w, errInfo)
		sp.mu.Lock()
		defer sp.mu.Unlock()
		cur := sp.st.Workers[ck.w.Name]
		if cur != ck.w || cur.Stopped || cur.Ended || cur.Status != "retrying" {
			return
		}
		delete(sp.workerRetryInFlight, cur.Name)
		delete(sp.workerRetrySentAt, cur.Name)
		sp.handleWorkerStaleWorkingErrorLocked(cur, ck.a.Pane, errInfo, screenHash, now)
	}
}

// dispatchTickDeliveries executes Phase 4 of tick() outside Super.mu:
// recovers the router after herdr reconnects, reconciles bypass launch flags,
// checks stale-working/router acks, and delivers queued trigger batches with
// human chat triggers prioritized ahead of background/remote targets.
func (sp *Super) dispatchTickDeliveries(parent, ctx context.Context, live map[string]liveAgent, answered map[string]bool, localOK bool, plan *tickPlan, now time.Time) bool {
	if plan.wakeRouterAfterHerdr && !sp.handingOver() && !sp.dreaming() && !sp.isHubUpdating() {
		sp.ensureRouter(ctx)
	}

	if !plan.askPermissions && !sp.handingOver() && !sp.dreaming() && !sp.isHubUpdating() {
		if sp.reconcileLiveBypassFlags(ctx, live, localOK, now) {
			delete(live, routerName)
			plan.routerAlive = false
		}
	}

	routerStale := sp.detectRouterStaleWorking(ctx, live, now)
	routerAckActed := sp.verifyRouterPendingAck(ctx, live, routerStale, now)

	// Deliver batches to free sessions (deliver human router messages first so
	// slow remote worker RPCs never add latency ahead of chat:main replies).
	targets := make([]string, 0, len(plan.deliveries))
	for target := range plan.deliveries {
		targets = append(targets, target)
	}
	routerHasHuman := len(fromHuman(plan.deliveries[routerName])) > 0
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
		list := plan.deliveries[target]
		if target == routerName && (routerAckActed || !localOK || sp.handingOver() || sp.dreaming() || sp.isHubUpdating()) {
			continue // events wait for local herdr recovery, ack retry/handoff, fresh session, or hub restart
		}
		a, alive := live[target]
		if target == routerName && sp.hasPendingEngineSwitch() && (!alive || isRouterDeadStatus(a.Status) || a.Status == "idle" || a.Status == "done" || routerStale) {
			continue // let finalizeTickMaintenance drain the queued engine switch before starting a new turn on the old engine
		}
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
		if !sp.agentReadyForDelivery(ctx, target, a) {
			continue
		}
		retrying := false
		if target == routerName {
			sp.mu.Lock()
			retrying = sp.routerRetrying
			sp.mu.Unlock()
		}
		routerBusy := target == routerName && (a.Status == "working" || retrying) && !routerStale
		if routerBusy {
			if list = fromHuman(list); len(list) == 0 {
				continue
			}
		}
		if target == routerName {
			if wait := sp.routerDebounceRemaining(list, now); wait > 0 {
				sp.mu.Lock()
				sp.scheduleRouterDebounceWakeLocked(wait, now)
				sp.mu.Unlock()
				continue
			}
			if !routerBusy && sp.maybeRotateIdleColdRouter(ctx, live, routerStale, now) {
				continue
			}
			sp.deliverWithLive(parent, target, list, &a, routerStale)
		} else {
			sp.deliverWithLive(parent, target, list, nil, false)
		}
	}
	return routerStale
}

// finalizeTickMaintenance executes Phase 5 of tick() outside Super.mu:
// settles an idle router, runs handover/dream/routine checks, runs the stall
// watchdog, and schedules lossless worker hibernation GC.
func (sp *Super) finalizeTickMaintenance(parent, ctx context.Context, live map[string]liveAgent, answered map[string]bool, plan *tickPlan, routerStale bool, now time.Time) {
	if a, ok := live[routerName]; ok && (a.Status == "done" || a.Status == "idle" || routerStale) {
		sp.routerSettled(ctx, a.Pane)
	}
	hasRouterDeliveries := len(plan.deliveries[routerName]) > 0
	sp.checkHandoverAt(ctx, live, hasRouterDeliveries, now)
	sp.checkDream(ctx, live, hasRouterDeliveries, routerStale)
	sp.checkRoutines(ctx, live, hasRouterDeliveries)

	// Watchdog, lossless worker hibernation GC & host memory watermark guard.
	sp.watchdogAt(ctx, live, plan.routerAlive, routerStale, now)
	sp.maybeRunWorkerGC(parent, live, answered, now)
	sp.maybeRunMemGuard(parent, live, answered, now)
}

// reconcileLiveBypassFlags inspects unverified native CLI (agy/claude/codex)
// router and worker panes in bypass mode via herdr's pane.process_info.
// When herdr restarted and restored a bare resume command (such as
// `agy --conversation <id>`) without bypass/model flags, idle panes are
// losslessly relaunched with full flags immediately while active panes are
// flagged to self-heal as soon as their current turn settles.
// Returns true if the router pane was relaunched during this tick.
func (sp *Super) reconcileLiveBypassFlags(ctx context.Context, live map[string]liveAgent, localOK bool, now time.Time) bool {
	if sp == nil || sp.s == nil || sp.s.herdr == nil {
		return false
	}
	type target struct {
		isRouter    bool
		name        string
		pane        string
		kind        string
		status      string
		session     string
		wantModel   string
		needsHeal   bool
		canRelaunch bool
	}
	var checkList []target

	sp.mu.Lock()
	eff := sp.effectiveRouterSettingsLocked()
	if eff.AskPermissions {
		sp.mu.Unlock()
		return false
	}
	if ra, ok := live[routerName]; ok && localOK && ra.Pane != "" && !sp.routerLaunching && !ra.LaunchPending {
		if sp.routerNeedsBypassRelaunch && sp.routerBypassPane != "" && sp.routerBypassPane != ra.Pane {
			// A newer router pane already replaced the pane that needed bypass self-heal.
			sp.routerNeedsBypassRelaunch = false
			sp.routerBypassPane = ""
			sp.routerBypassSession = ""
		}
		rk := kinds[ra.Kind]
		if rk == "" {
			rk = kinds[eff.RouterKind]
		}
		needsHeal := sp.routerNeedsBypassRelaunch && (sp.routerBypassPane == "" || sp.routerBypassPane == ra.Pane)
		if isStandaloneCustomKind(eff.RouterKind) {
			// Standalone plugin router is managed by its plugin manifest rather than native CLI relaunch.
		} else if isNativeBypassCheckedKind(rk) && (needsHeal || !sp.bypassVerified[ra.Pane]) {
			idle := (ra.Status == "idle" || ra.Status == "done") && sp.routerAskedAt.IsZero() && !sp.routerRetrying
			sess := strings.TrimSpace(ra.Session)
			if sess == "" && needsHeal && sp.routerBypassSession != "" {
				sess = sp.routerBypassSession
			}
			checkList = append(checkList, target{
				isRouter:    true,
				name:        routerName,
				pane:        ra.Pane,
				kind:        rk,
				status:      ra.Status,
				session:     sess,
				wantModel:   strings.TrimSpace(eff.RouterModel),
				needsHeal:   needsHeal,
				canRelaunch: idle,
			})
		}
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.Hibernating || w.Stopped || w.PaneID == "" || sp.bypassRelaunching[w.Name] {
			continue
		}
		a, alive := live[w.Name]
		if !alive || a.Pane == "" || a.LaunchPending {
			continue
		}
		if isStandaloneCustomKind(w.Kind) {
			continue
		}
		wk := kinds[a.Kind]
		if wk == "" {
			wk = kinds[w.Kind]
		}
		if !isNativeBypassCheckedKind(wk) {
			continue
		}
		needs := sp.workerNeedsBypassRelaunch[w.Name]
		if !needs && sp.bypassVerified[a.Pane] {
			continue
		}
		sess := strings.TrimSpace(a.Session)
		if sess == "" {
			sess = strings.TrimSpace(w.Session)
		}
		idle := (a.Status == "idle" || a.Status == "done") && (w.Status == "idle" || w.Status == "done") && sess != ""
		checkList = append(checkList, target{
			name:        w.Name,
			pane:        a.Pane,
			kind:        wk,
			status:      a.Status,
			session:     sess,
			needsHeal:   needs,
			canRelaunch: idle,
		})
	}
	sp.mu.Unlock()

	routerRelaunched := false
	for _, c := range checkList {
		drifted := c.needsHeal
		if !drifted {
			pctx, pcancel := context.WithTimeout(ctx, 3*time.Second)
			pi, err := sp.s.herdr.ProcessInfo(pctx, c.pane)
			pcancel()
			if err != nil {
				continue
			}
			var matched *PaneProcess
			for i := range pi.ForegroundProcesses {
				if matchesNativeAgentProcess(c.kind, pi.ForegroundProcesses[i]) {
					matched = &pi.ForegroundProcesses[i]
					break
				}
			}
			if matched == nil {
				continue
			}
			argv := processArgv(*matched)
			if len(argv) == 0 {
				continue
			}
			if c.session == "" {
				c.session = explicitSessionArg(c.kind, argv)
			}
			drifted = liveArgvMissingBypass(c.kind, argv)
			if !drifted && c.isRouter {
				drifted = liveArgvBareRestoreMissingModel(c.kind, c.wantModel, argv)
			}
			if !drifted {
				sp.mu.Lock()
				if sp.bypassVerified == nil {
					sp.bypassVerified = map[string]bool{}
				}
				sp.bypassVerified[c.pane] = true
				sp.mu.Unlock()
				continue
			}
			log.Printf("bypass self-heal: detected stripped launch flags on %s (%s, pane=%s, status=%s, argv=%q)", c.name, c.kind, c.pane, c.status, strings.Join(argv, " "))
		}
		if c.isRouter {
			if c.canRelaunch {
				relaunched, retired, keep := sp.relaunchRouterWithFlagsResult(ctx, c.pane, c.kind, c.session)
				if relaunched || (retired && (keep == "" || live[routerName].Pane == c.pane)) {
					routerRelaunched = true
				}
			} else {
				if obsolete, reason, keep := sp.checkRouterSessionObsolete(ctx, c.pane, c.kind, c.session); obsolete {
					log.Printf("bypass self-heal: skipped deferring obsolete router (%s): pane=%s session=%s keep=%s", reason, c.pane, c.session, keep)
					sp.clearRouterBypassState(c.pane)
					continue
				}
				sp.mu.Lock()
				sp.routerNeedsBypassRelaunch = true
				sp.routerBypassPane = c.pane
				sp.routerBypassSession = c.session
				sp.mu.Unlock()
			}
		} else {
			if c.canRelaunch {
				sp.relaunchWorkerWithBypass(ctx, c.name, c.pane, c.kind, c.session)
			} else {
				sp.mu.Lock()
				if sp.workerNeedsBypassRelaunch == nil {
					sp.workerNeedsBypassRelaunch = map[string]bool{}
				}
				sp.workerNeedsBypassRelaunch[c.name] = true
				sp.mu.Unlock()
			}
		}
	}
	return routerRelaunched
}
