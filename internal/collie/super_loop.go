package collie

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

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
	if sp.plugins != nil {
		sp.plugins.StartWarmup(ctx)
	}
	tick := time.NewTicker(1500 * time.Millisecond)
	defer tick.Stop()
	save := time.NewTicker(2 * time.Second)
	defer save.Stop()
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
			sp.stopRouterDebounceTimer()
			sp.cancelAllWorkerRetries()
			sp.cancelRouterRetry()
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
			return
		case <-save.C:
			sp.flush()
			sp.sendNotifications()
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
	snapAt := sp.now()
	live, liveByPane, answered, ok := sp.liveSnapshot(ctx)
	if !ok {
		sp.mu.Lock()
		sp.herdrWasDown = true
		sp.mu.Unlock()
		return // herdr unavailable; keep everything queued
	}
	now := sp.now()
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
	type goneArchive struct {
		wk   Worker
		subs []string
	}
	var fin []finished
	var goneArchives []goneArchive
	var noAgentChecks []noAgentCheck // candidate no-agent timeouts awaiting liveness cross-check
	var trustWorkers []*Worker       // bypass-mode workers sitting on a blocked screen (may be folder trust)
	var blockedAuthWorkers []*Worker // blocked workers to inspect for underlying CLI sign-in walls
	var reconcile []gcReconcile
	var pendingAcks []ackCheck
	var rememberPanes [][2]string
	deliveries := map[string][]*Trigger{}
	var blockedRouterPane string
	var blockedRouterKind string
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
			delete(sp.workerWatchdog, w.Name)
			delete(sp.lastScreen, w.Name)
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
				delete(sp.workerWatchdog, w.Name)
				delete(sp.lastScreen, w.Name)
				sp.clearWorkerBlockedLocked(w.Name)
				w.Ended, w.Status = true, "gone"
				if strings.TrimSpace(w.Session) != "" {
					goneArchives = append(goneArchives, goneArchive{wk: *w, subs: sp.workerSubscribersLocked(w.Name)})
				}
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
				delete(sp.workerWatchdog, w.Name)
				delete(sp.lastScreen, w.Name)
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
				delete(sp.workerWatchdog, w.Name)
				delete(sp.lastScreen, w.Name)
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
				delete(sp.workerWatchdog, w.Name)
				delete(sp.lastScreen, w.Name)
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
				w.PaneID = a.Pane
				blockedAuthWorkers = append(blockedAuthWorkers, w)
				if !askPermissions {
					// A worker that started or recovered directly in "blocked" (e.g.
					// agent_not_ready on folder trust or herdr pane restore) did not
					// transition status; still check folder trust proactively.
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
			blockedRouterKind = ra.Kind
		}
		if ra.Status == "working" && !sp.routerStaleWorking {
			sp.routerIdleSince = time.Time{}
		} else if (ra.Status == "idle" || ra.Status == "done") && sp.routerAskedAt.IsZero() && len(sp.routerPendingAck) == 0 && !sp.routerLaunching && !sp.routerRetrying && sp.handover == nil && sp.dream == nil {
			if sp.routerIdleSince.IsZero() {
				sp.routerIdleSince = now
			}
		}
	} else {
		sp.routerIdleSince = time.Time{}
		if localOK && herdrRecovered && sp.routerWasAlive {
			wakeRouterAfterHerdr = true
		}
	}
	if !sp.routerDebounceDueAt.IsZero() && !now.Before(sp.routerDebounceDueAt) {
		sp.routerDebounceDueAt = time.Time{}
	}
	sp.mu.Unlock()

	for _, p := range rememberPanes {
		sp.s.herdr.Remember(p[0], p[1])
	}

	// Detect an underlying CLI sign-in wall on a blocked router pane before
	// auto-trusting folders or queuing delivery, and close it cleanly instead
	// of letting the user hit a misleading "Collie needs confirmation" loop.
	routerAuthStopped := false
	if blockedRouterPane != "" {
		if rr, rerr := sp.s.herdr.Read(ctx, blockedRouterPane, "detection", "text", 0); rerr == nil {
			if wall, ok := detectCLIAuthWall(rr.Text); ok {
				sp.handleRouterAuthWall(ctx, blockedRouterPane, blockedRouterKind, wall)
				routerAuthStopped = true
				delete(live, routerName)
				routerAlive = false
			}
		}
		if !routerAuthStopped {
			sp.trustOwnDir(ctx, blockedRouterPane)
		}
	}
	authStoppedWorkers := map[string]bool{}
	for _, w := range blockedAuthWorkers {
		if w.PaneID == "" {
			continue
		}
		if rr, rerr := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0); rerr == nil {
			if wall, ok := detectCLIAuthWall(rr.Text); ok {
				sp.failWorkerCLIAuthWall(ctx, w, wall)
				authStoppedWorkers[w.Name] = true
			}
		}
	}
	for _, w := range trustWorkers {
		if authStoppedWorkers[w.Name] {
			continue
		}
		if sp.answerTrust(ctx, w.PaneID, w.Cwd) {
			sp.mu.Lock()
			sp.noteAnsweredLocked(w)
			sp.mu.Unlock()
			log.Printf("worker %s: trusted its folder %s", w.Name, w.Cwd)
		}
	}

	// Worker completion summaries need file/screen IO: do it outside the lock.
	for _, ga := range goneArchives {
		wk := ga.wk
		sp.archiveWorkerSession(&wk, ga.subs, "gone", now)
	}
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
	routerAckActed := sp.verifyRouterPendingAck(ctx, live, routerStale, now)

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
		if target == routerName && (routerAckActed || !localOK || sp.handingOver() || sp.dreaming() || sp.isHubUpdating()) {
			continue // events wait for local herdr recovery, ack retry/handoff, fresh session, or hub restart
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
			sp.deliverWithLive(ctx, target, list, &a, routerStale)
		} else {
			sp.deliverWithLive(ctx, target, list, nil, false)
		}
	}

	if a, ok := live[routerName]; ok && (a.Status == "done" || a.Status == "idle" || routerStale) {
		sp.routerSettled(ctx, a.Pane)
	}
	sp.refreshRouterActivity(ctx, live, routerStale, now)
	sp.checkHandoverAt(ctx, live, len(deliveries[routerName]) > 0, now)
	sp.checkDream(ctx, live, len(deliveries[routerName]) > 0, routerStale)
	sp.checkRoutines(ctx, live, len(deliveries[routerName]) > 0)

	// 5. Watchdog & lossless worker hibernation GC.
	sp.watchdogAt(ctx, live, routerAlive, routerStale, now)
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

	// Dual-track & typing-aware router coalescing windows:
	// - Option picks: 0ms immediate dispatch
	// - Web human: ~1s quiet window, auto-extended while typing/uploading (cap 7s)
	// - External channel human (Feishu, bridges): 1.8s quiet window (cap 4.5s)
	// - Non-human events (worker/timer/watchdog/peer/webhook): 3.5s quiet window (cap 6s)
	routerDebounceBackground       = 3500 * time.Millisecond
	routerDebounceBackgroundMax    = 6 * time.Second
	routerDebounceExternalHuman    = 1800 * time.Millisecond
	routerDebounceExternalHumanMax = 4500 * time.Millisecond
	routerDebounceWebHuman         = 1000 * time.Millisecond
	routerDebounceWebHumanMax      = 7 * time.Second
	routerTypingTTL                = 2200 * time.Millisecond
)

type routerDeliveryTrack int

const (
	routerTrackOptionPick routerDeliveryTrack = iota
	routerTrackWebHuman
	routerTrackExternalHuman
	routerTrackBackground
)

func routerTriggerTrack(t *Trigger) routerDeliveryTrack {
	if t == nil || t.Source != "chat" {
		return routerTrackBackground
	}
	if t.Immediate || strings.HasPrefix(t.Text, "[The human picked option \"") {
		return routerTrackOptionPick
	}
	if t.Channel != "" || cleanSourceLabel(t.SourceLabel) != "" || (t.From != "" && t.From != "you" && t.From != "human") {
		return routerTrackExternalHuman
	}
	return routerTrackWebHuman
}

// routerDeliveryWait returns how long the router should hold a queued batch to
// coalesce bursts before waking up, or 0 when ready to deliver immediately.
func routerDeliveryWait(list []*Trigger, typingUntil, now time.Time) time.Duration {
	if len(list) == 0 {
		return 0
	}
	var (
		hasWeb, hasExt, hasBg bool
		webFirst, webLast     time.Time
		extFirst, extLast     time.Time
		bgFirst, bgLast       time.Time
	)
	updateBounds := func(ts time.Time, has *bool, first, last *time.Time) {
		if ts.IsZero() {
			return
		}
		if !*has {
			*has = true
			*first, *last = ts, ts
			return
		}
		if ts.Before(*first) {
			*first = ts
		}
		if ts.After(*last) {
			*last = ts
		}
	}
	for _, t := range list {
		if t == nil {
			continue
		}
		switch routerTriggerTrack(t) {
		case routerTrackOptionPick:
			return 0
		case routerTrackWebHuman:
			updateBounds(t.At, &hasWeb, &webFirst, &webLast)
		case routerTrackExternalHuman:
			updateBounds(t.At, &hasExt, &extFirst, &extLast)
		default:
			updateBounds(t.At, &hasBg, &bgFirst, &bgLast)
		}
	}
	windowWait := func(first, last time.Time, quiet, maxWait time.Duration, activeUntil time.Time) time.Duration {
		capAt := first.Add(maxWait)
		if !now.Before(capAt) {
			return 0
		}
		due := last.Add(quiet)
		if !activeUntil.IsZero() && activeUntil.After(due) {
			due = activeUntil
		}
		if due.After(capAt) {
			due = capAt
		}
		if !now.Before(due) {
			return 0
		}
		return due.Sub(now)
	}
	if hasWeb || hasExt {
		best := time.Duration(-1)
		if hasWeb {
			best = windowWait(webFirst, webLast, routerDebounceWebHuman, routerDebounceWebHumanMax, typingUntil)
		}
		if hasExt {
			w := windowWait(extFirst, extLast, routerDebounceExternalHuman, routerDebounceExternalHumanMax, time.Time{})
			if best < 0 || w < best {
				best = w
			}
		}
		if best < 0 {
			return 0
		}
		return best
	}
	if hasBg {
		return windowWait(bgFirst, bgLast, routerDebounceBackground, routerDebounceBackgroundMax, time.Time{})
	}
	return 0
}

func (sp *Super) routerDebounceRemaining(list []*Trigger, now time.Time) time.Duration {
	if sp == nil || len(list) == 0 {
		return 0
	}
	sp.mu.Lock()
	disabled := sp.routerDebounceDisabled
	typingUntil := sp.webTypingUntil
	sp.mu.Unlock()
	if disabled {
		return 0
	}
	return routerDeliveryWait(list, typingUntil, now)
}

func (sp *Super) wakeRouterLoop() {
	if sp == nil || sp.routerWakeCh == nil {
		return
	}
	select {
	case sp.routerWakeCh <- struct{}{}:
	default:
	}
}

func (sp *Super) scheduleRouterDebounceWakeLocked(wait time.Duration, now time.Time) {
	if sp == nil || sp.routerWakeCh == nil || sp.routerDebounceDisabled {
		return
	}
	if wait <= 0 {
		sp.wakeRouterLoop()
		return
	}
	due := now.Add(wait)
	if sp.routerDebounceTimer != nil && !sp.routerDebounceDueAt.IsZero() && !due.Before(sp.routerDebounceDueAt) {
		return
	}
	if sp.routerDebounceTimer != nil {
		sp.routerDebounceTimer.Stop()
	}
	sp.routerDebounceDueAt = due
	sp.routerDebounceTimer = time.AfterFunc(wait, sp.wakeRouterLoop)
}

func (sp *Super) stopRouterDebounceTimer() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	if sp.routerDebounceTimer != nil {
		sp.routerDebounceTimer.Stop()
		sp.routerDebounceTimer = nil
	}
	sp.routerDebounceDueAt = time.Time{}
	sp.mu.Unlock()
}

func (sp *Super) hasQueuedWebHumanLocked() bool {
	if sp == nil || sp.st == nil {
		return false
	}
	for _, t := range sp.st.Triggers {
		if t != nil && t.Status == "queued" && routerTriggerTrack(t) == routerTrackWebHuman {
			return true
		}
	}
	return false
}

// SetWebTyping updates the browser's active typing/uploading signal used to
// extend the Web human coalescing window (up to routerDebounceWebHumanMax).
// Clearing active while a Web human message is queued immediately pokes the
// router loop so dispatch happens without waiting for the next periodic tick.
func (sp *Super) SetWebTyping(active bool) {
	sp.setWebTypingAt(active, sp.now())
}

func (sp *Super) setWebTypingAt(active bool, now time.Time) {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	wasActive := now.Before(sp.webTypingUntil)
	if active {
		sp.webTypingUntil = now.Add(routerTypingTTL)
		sp.mu.Unlock()
		return
	}
	sp.webTypingUntil = time.Time{}
	shouldWake := wasActive && sp.hasQueuedWebHumanLocked()
	sp.mu.Unlock()
	if shouldWake {
		sp.wakeRouterLoop()
	}
}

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
// applying the batch size cap. Whenever the router is being woken, ready low-priority
// events already sitting in the queue are piggybacked into the same batch rather than
// deferred into an artificial extra LLM turn; aged low-priority pings (>=
// routerLowPrioDeferMaxAge) sort ahead of fresh low-priority pings so burst truncation
// never starves them.
func routerBatchForDelivery(list []*Trigger, now time.Time, maxBatch int) []*Trigger {
	if len(list) == 0 {
		return nil
	}
	out := make([]*Trigger, 0, len(list))
	for _, t := range list {
		if t == nil {
			continue
		}
		out = append(out, t)
	}
	effPrio := func(t *Trigger) int {
		p := routerTriggerPriority(t)
		if p == routerTriggerPrioLow && !t.At.IsZero() && now.Sub(t.At) >= routerLowPrioDeferMaxAge {
			return routerTriggerPrioNormal
		}
		return p
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := effPrio(out[i]), effPrio(out[j])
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
	sp.deliverWithLive(ctx, target, list, nil, false)
}

func (sp *Super) deliverWithLive(ctx context.Context, target string, list []*Trigger, routerLive *liveAgent, routerStale bool) {
	if target == routerName {
		list = routerBatchForDelivery(list, sp.now(), maxDeliverBatchSize)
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
	var routerPane, routerKind, routerSession, routerDir string
	var wasMidTurn bool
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
		routerDir = sp.routerDir()
		routerKind = sp.effectiveRouterSettingsLocked().RouterKind
		routerPane = sp.routerWorkingPane
		if routerLive != nil {
			if routerLive.Pane != "" {
				routerPane = routerLive.Pane
			}
			if routerLive.Kind != "" {
				routerKind = routerLive.Kind
			}
			routerSession = routerLive.Session
			wasMidTurn = routerLive.Status == "working" && !routerStale
		}
		routerKind = normalizeRouterLiveKind(routerKind)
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

	preRouterUserCnt := 0
	if target == routerName {
		preRouterUserCnt = sp.readRouterTranscriptSnap(sp.s, routerKind, routerSession, routerPane, routerDir).userCount
	}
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
				routerPane = pane
				wasMidTurn = false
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
		sp.routerPrevUnflushed = nil
	}
	if target == routerName {
		now := sp.now()
		sp.cancelRouterRetryLocked()
		sp.routerStaleWorking = false
		sp.routerIdleScreen = screenMark{}
		sp.routerIdleSince = time.Time{}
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
		sp.routerAckSeq++
		sp.routerPendingAck = append(sp.routerPendingAck, pendingRouterDelivery{
			seq:         sp.routerAckSeq,
			deliveredAt: now,
			paneID:      routerPane,
			kind:        routerKind,
			session:     routerSession,
			prompt:      prompt,
			triggerIDs:  append([]string(nil), deliveredIDs...),
			preUserCnt:  preRouterUserCnt,
			wasMidTurn:  wasMidTurn,
		})
		log.Printf("router delivered: triggers=%v pane=%s mid_turn=%v pre_user=%d", deliveredIDs, routerPane, wasMidTurn, preRouterUserCnt)
	}
	if target != routerName {
		now := sp.now()
		sp.touchWorkerActivityLocked(target, now, true)
		sp.cancelWorkerRetryLocked(target)
		sp.initWorkerRetryMapsLocked()
		delete(sp.workerBgCheckAt, target)
		delete(sp.workerWatchdog, target)
		delete(sp.lastScreen, target)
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

// ---------------------------------------------------------------- watchdog

// workerWatchdogThreshold returns the stall threshold for a worker's Nth
// reminder within the same continuous working turn, backing off exponentially
// (for the default 12m base: 12m → 30m → 60m, capped at 60m).
func workerWatchdogThreshold(base time.Duration, alerts int) time.Duration {
	if base <= 0 {
		return 0
	}
	switch {
	case alerts <= 0:
		return base
	case alerts == 1:
		return base * 5 / 2
	default:
		return base * 5
	}
}

// watchdog is the external control loop: it restarts the router when work is
// waiting and flags workers that look stuck (screen unchanged while working).
func (sp *Super) watchdog(ctx context.Context, live map[string]liveAgent, routerAlive, routerStale bool) {
	sp.watchdogAt(ctx, live, routerAlive, routerStale, sp.now())
}

func (sp *Super) watchdogAt(ctx context.Context, live map[string]liveAgent, routerAlive, routerStale bool, now time.Time) {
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
		if wall, ok := detectCLIAuthWall(res.Text); ok {
			sp.failWorkerCLIAuthWall(ctx, w, wall)
			continue
		}
		h := progressHash(res.Text)
		var fireMins int
		sp.mu.Lock()
		if sp.lastScreen == nil {
			sp.lastScreen = map[string]screenMark{}
		}
		if sp.workerWatchdog == nil {
			sp.workerWatchdog = map[string]workerWatchdogState{}
		}
		turnAt := sp.workerTurnAt[w.Name]
		ws := sp.workerWatchdog[w.Name]
		if (!turnAt.IsZero() && !ws.turnAt.Equal(turnAt)) || (!w.ReportAt.IsZero() && !ws.lastAlertAt.IsZero() && w.ReportAt.After(ws.lastAlertAt)) {
			ws = workerWatchdogState{turnAt: turnAt}
		} else if ws.turnAt.IsZero() && !turnAt.IsZero() {
			ws.turnAt = turnAt
		}
		m := sp.lastScreen[w.Name]
		if m.hash != h {
			sp.lastScreen[w.Name] = screenMark{hash: h, since: now}
			sp.workerWatchdog[w.Name] = ws
			sp.mu.Unlock()
			continue
		}
		threshold := workerWatchdogThreshold(stall, ws.alerts)
		if threshold > 0 && now.Sub(m.since) >= threshold && (ws.lastAlertAt.IsZero() || now.Sub(ws.lastAlertAt) >= threshold) {
			ws.alerts++
			ws.lastAlertAt = now
			sp.workerWatchdog[w.Name] = ws
			m.flag = true
			sp.lastScreen[w.Name] = m
			fireMins = int(now.Sub(m.since).Minutes())
			if minTh := int(threshold.Minutes()); fireMins < minTh {
				fireMins = minTh
			}
		}
		sp.mu.Unlock()
		if fireMins > 0 {
			sp.Ingest("system", w.Thread, "watchdog",
				fmt.Sprintf("watchdog: worker %s has shown no visible progress for %d min while 'working'. Inspect with `%s show %s`; send guidance, stop it, or tell the human.", w.Name, fireMins, sp.cliBin(), w.Name), "", "", w.Name)
		}
	}
	sp.watchRouter(ctx, live, stall, routerStale)
}

// watchRouter catches Collie itself hanging mid-turn (a stream that never
// ends, a tool that never returns): nothing but the timer moves on its screen.
// The first time it interrupts and tells Collie to carry on; if that turn
// hangs again, it tells the human instead of looping.
func (sp *Super) watchRouter(ctx context.Context, live map[string]liveAgent, stall time.Duration, routerStale bool) {
	a, ok := live[routerName]
	if !ok || a.Status != "working" || routerStale {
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
	// Catch an OAuth browser-wait screen ("Signing in... Your browser should
	// open automatically") immediately — never stall for StallMinutes or press
	// Esc into an infinite Select-login-method loop.
	if wall, ok := detectCLIAuthWall(res.Text); ok {
		sp.handleRouterAuthWall(ctx, a.Pane, a.Kind, wall)
		return
	}
	if stall <= 0 {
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
