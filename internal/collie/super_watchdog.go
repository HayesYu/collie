package collie

import (
	"context"
	"crypto/sha1"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"
)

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
	type watchCandidate struct {
		w         *Worker
		name      string
		thread    string
		task      string
		createdAt time.Time
	}
	sp.mu.Lock()
	stall := time.Duration(sp.st.Settings.StallMinutes) * time.Minute
	var watch []watchCandidate
	for _, w := range sp.st.Workers {
		if w != nil && !w.Ended && !w.Stopped && w.Status == "working" {
			watch = append(watch, watchCandidate{
				w:         w,
				name:      w.Name,
				thread:    w.Thread,
				task:      w.Task,
				createdAt: w.CreatedAt,
			})
		}
	}
	sp.mu.Unlock()
	for _, cand := range watch {
		w := cand.w
		a, ok := live[cand.name]
		if !ok {
			continue
		}
		res, err := sp.s.herdr.Read(ctx, a.Pane, "detection", "text", 0)
		if err != nil {
			continue
		}
		sp.mu.Lock()
		cur, sameGen := sp.workerMatchesGenerationLocked(cand.name, w, cand.createdAt)
		stillWorking := sameGen && !cur.Ended && !cur.Stopped && cur.Status == "working" &&
			(cur.PaneID == "" || a.Pane == "" || cur.PaneID == a.Pane)
		sp.mu.Unlock()
		if !stillWorking {
			continue
		}
		if wall, ok := detectCLIAuthWallEx(res.Text, sp.workerAuthDetectOptions(w)); ok {
			if sp.confirmAuthWall(cand.name, a.Pane, wall, now) {
				sp.failWorkerCLIAuthWall(ctx, w, wall)
			}
			continue
		}
		if msg, ok := detectWorkerHardQuotaScreen(res.Text, cand.task); ok {
			// Hard quota exhaustion cannot be fixed by the CLI's built-in retries;
			// abort early so the Router can switch to a backup engine.
			if sp.confirmAuthWall(cand.name, a.Pane, cliAuthWall{Rule: workerHardQuotaRule, Reason: msg}, now) {
				sp.failWorkerHardQuota(ctx, w, msg)
			}
			continue
		}
		if errInfo, ok := sp.detectWorkerStaleAPIError(ctx, w, res.Text, a.TerminalTitle); ok {
			if sp.confirmAuthWall(cand.name, a.Pane, cliAuthWall{Rule: workerStaleAPIErrorRule, Reason: errInfo.Message}, now) {
				screenHash := progressHash(res.Text)
				sp.mu.Lock()
				if cur, ok := sp.workerMatchesGenerationLocked(cand.name, w, cand.createdAt); ok && !cur.Stopped && !cur.Ended && cur.Status == "working" &&
					(cur.PaneID == "" || a.Pane == "" || cur.PaneID == a.Pane) {
					sp.handleWorkerStaleWorkingErrorLocked(w, a.Pane, errInfo, screenHash, now)
				}
				sp.mu.Unlock()
			}
			continue
		}
		h := progressHash(res.Text)
		sp.mu.Lock()
		if cur, ok := sp.workerMatchesGenerationLocked(cand.name, w, cand.createdAt); !ok || cur.Ended || cur.Stopped || cur.Status != "working" ||
			(cur.PaneID != "" && a.Pane != "" && cur.PaneID != a.Pane) {
			sp.mu.Unlock()
			continue
		}
		delete(sp.authWallPending, cand.name)
		sp.observeWorkerPostReportScreenLocked(cand.name, a.Pane, res, now)
		if sp.lastScreen == nil {
			sp.lastScreen = map[string]screenMark{}
		}
		if sp.workerWatchdog == nil {
			sp.workerWatchdog = map[string]workerWatchdogState{}
		}
		turnAt := sp.workerTurnAt[cand.name]
		ws := sp.workerWatchdog[cand.name]
		if (!turnAt.IsZero() && !ws.turnAt.Equal(turnAt)) || (!w.ReportAt.IsZero() && !ws.lastAlertAt.IsZero() && w.ReportAt.After(ws.lastAlertAt)) {
			ws = workerWatchdogState{turnAt: turnAt}
		} else if ws.turnAt.IsZero() && !turnAt.IsZero() {
			ws.turnAt = turnAt
		}
		m := sp.lastScreen[cand.name]
		if m.hash != h {
			sp.lastScreen[cand.name] = screenMark{hash: h, since: now}
			sp.workerWatchdog[cand.name] = ws
			sp.mu.Unlock()
			continue
		}
		var fireMins int
		threshold := workerWatchdogThreshold(stall, ws.alerts)
		if threshold > 0 && now.Sub(m.since) >= threshold && (ws.lastAlertAt.IsZero() || now.Sub(ws.lastAlertAt) >= threshold) {
			ws.alerts++
			ws.lastAlertAt = now
			sp.workerWatchdog[cand.name] = ws
			m.flag = true
			sp.lastScreen[cand.name] = m
			fireMins = int(now.Sub(m.since).Minutes())
			if minTh := int(threshold.Minutes()); fireMins < minTh {
				fireMins = minTh
			}
		}
		if fireMins > 0 {
			sp.ingestLocked("system", cand.thread, "watchdog",
				fmt.Sprintf("watchdog: worker %s has shown no visible progress for %d min while 'working'. Inspect with `%s show %s`; send guidance, stop it, or tell the human.", cand.name, fireMins, sp.cliBin(), cand.name), "", "", cand.name)
		}
		sp.mu.Unlock()
	}
	sp.watchStartingWorkersAt(ctx, live, now)
	sp.watchRouter(ctx, live, stall, routerStale, now)
}

func (sp *Super) hasStartingRecoveryPending() bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.startingRecoveryPending
}

// recoverStartingWorkers reconciles DB-loaded workers stuck in "starting"
// across a Hub restart. For each non-ended, non-stopped starting worker whose
// machine answered, it locates the surviving herdr pane by PaneID, WorkspaceID,
// or workspace label (ws.Label == w.Name && machineOf(ws.ID) == w.Machine):
//   - Found: re-binds PaneID/WorkspaceID, calls agent.rename + herdr.Remember,
//     reads detection screen, and handles auth wall (fail), blocked/screenAsks
//     (workerSettled blocked=true), or adopts its live status.
//   - Not found: converges to failed/StartupFailed=true and notifies the Router.
func (sp *Super) recoverStartingWorkers(ctx context.Context) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || sp.st == nil {
		return
	}
	sp.mu.Lock()
	var candidates []*Worker
	claimedPane := map[string]string{}
	claimedWS := map[string]string{}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.Stopped {
			continue
		}
		if w.PaneID != "" {
			claimedPane[w.PaneID] = w.Name
		}
		if w.WorkspaceID != "" {
			claimedWS[w.WorkspaceID] = w.Name
		}
		if w.Status == "starting" && !sp.isWorkerSpawningLocked(w) {
			candidates = append(candidates, w)
		}
	}
	if len(candidates) == 0 {
		sp.startingRecoveryPending = false
		sp.mu.Unlock()
		return
	}
	sp.mu.Unlock()

	qctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	agents, answered, agentsErr := sp.s.herdr.AgentsWithStatus(qctx)
	if agentsErr != nil {
		sp.mu.Lock()
		sp.startingRecoveryPending = true
		sp.mu.Unlock()
		return
	}
	wss, wsErr := sp.s.herdr.Workspaces(qctx)
	panes, paneErr := sp.s.herdr.Panes(qctx)
	if wsErr != nil && paneErr != nil {
		sp.mu.Lock()
		sp.startingRecoveryPending = true
		sp.mu.Unlock()
		return
	}

	agentByPane := make(map[string]Agent, len(agents))
	agentByNameMachine := make(map[string]Agent, len(agents))
	agentsByWS := make(map[string][]Agent, len(agents))
	for _, a := range agents {
		if a.PaneID != "" {
			agentByPane[a.PaneID] = a
		}
		if a.WorkspaceID != "" {
			agentsByWS[a.WorkspaceID] = append(agentsByWS[a.WorkspaceID], a)
		}
		if a.Name != nil && *a.Name != "" {
			agentByNameMachine[*a.Name+"\x00"+machineOf(a.PaneID)] = a
		}
	}
	paneByID := make(map[string]Pane, len(panes))
	panesByWS := make(map[string][]Pane, len(panes))
	for _, p := range panes {
		if p.ID != "" {
			paneByID[p.ID] = p
		}
		if p.WorkspaceID != "" {
			panesByWS[p.WorkspaceID] = append(panesByWS[p.WorkspaceID], p)
		}
	}

	now := sp.now()
	unanswered := false
	anyChanged := false

	for _, w := range candidates {
		sp.mu.Lock()
		if cur := sp.st.Workers[w.Name]; cur != w || w.Ended || w.Stopped || w.Status != "starting" || sp.isWorkerSpawningLocked(w) {
			sp.mu.Unlock()
			continue
		}
		wName := w.Name
		wCreatedAt := w.CreatedAt
		wPane := w.PaneID
		wWS := w.WorkspaceID
		wMachine := workerMachineID(w)
		sp.mu.Unlock()

		if !answered[wMachine] {
			unanswered = true
			continue
		}

		var foundPane, foundWS string
		var foundAgent *Agent
		var foundPaneObj *Pane

		// 1. Direct PaneID lookup.
		if wPane != "" {
			if ag, ok := agentByPane[wPane]; ok {
				cp := ag
				foundAgent = &cp
				foundPane = wPane
				foundWS = firstNonEmpty(ag.WorkspaceID, wWS)
			}
			if p, ok := paneByID[wPane]; ok {
				cp := p
				foundPaneObj = &cp
				foundPane = wPane
				foundWS = firstNonEmpty(foundWS, p.WorkspaceID, wWS)
			}
		}

		// 2. Direct WorkspaceID lookup.
		if foundPane == "" && wWS != "" {
			for _, p := range panesByWS[wWS] {
				if owner := claimedPane[p.ID]; owner != "" && owner != wName {
					continue
				}
				cp := p
				foundPaneObj = &cp
				foundPane = p.ID
				foundWS = wWS
				if ag, ok := agentByPane[p.ID]; ok {
					acp := ag
					foundAgent = &acp
				}
				break
			}
		}

		// 3. Fallback workspace lookup by label + machine (never stealing another active worker's ws).
		var emptyMatchedWS string
		if foundPane == "" && !isHubSystemName(wName) {
			for _, ws := range wss {
				if ws.ID == "" || ws.Label != wName || machineOf(ws.ID) != wMachine {
					continue
				}
				if owner := claimedWS[ws.ID]; owner != "" && owner != wName {
					continue
				}
				ownedByOther := false
				for _, ag := range agentsByWS[ws.ID] {
					if ag.Name != nil && *ag.Name != "" && *ag.Name != wName {
						ownedByOther = true
						break
					}
					if owner := claimedPane[ag.PaneID]; owner != "" && owner != wName {
						ownedByOther = true
						break
					}
				}
				if ownedByOther {
					continue
				}
				for _, p := range panesByWS[ws.ID] {
					if owner := claimedPane[p.ID]; owner != "" && owner != wName {
						ownedByOther = true
						break
					}
				}
				if ownedByOther {
					continue
				}
				if ps := panesByWS[ws.ID]; len(ps) > 0 {
					cp := ps[0]
					foundPaneObj = &cp
					foundPane = cp.ID
					foundWS = ws.ID
					if ag, ok := agentByPane[cp.ID]; ok {
						acp := ag
						foundAgent = &acp
					}
					break
				}
				if as := agentsByWS[ws.ID]; len(as) > 0 {
					acp := as[0]
					foundAgent = &acp
					foundPane = acp.PaneID
					foundWS = ws.ID
					break
				}
				if emptyMatchedWS == "" {
					emptyMatchedWS = ws.ID
				}
			}
		}

		// 4. Fallback live agent lookup by name + machine.
		if foundPane == "" {
			if ag, ok := agentByNameMachine[wName+"\x00"+wMachine]; ok && ag.PaneID != "" {
				if (claimedPane[ag.PaneID] == "" || claimedPane[ag.PaneID] == wName) &&
					(ag.WorkspaceID == "" || claimedWS[ag.WorkspaceID] == "" || claimedWS[ag.WorkspaceID] == wName) {
					acp := ag
					foundAgent = &acp
					foundPane = ag.PaneID
					foundWS = firstNonEmpty(ag.WorkspaceID, wWS)
					if p, ok := paneByID[foundPane]; ok {
						cp := p
						foundPaneObj = &cp
					}
				}
			}
		}

		if foundPane == "" {
			if emptyMatchedWS != "" && sp.workerMatchesGeneration(wName, w, wCreatedAt) {
				closeCtx, closeCancel := context.WithTimeout(qctx, 5*time.Second)
				_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": emptyMatchedWS}, nil)
				closeCancel()
			}
			sp.failStartingWorker(qctx, w, "worker pane was lost across hub restart during startup", "", false, now)
			anyChanged = true
			continue
		}

		claimedPane[foundPane] = wName
		if foundWS != "" {
			claimedWS[foundWS] = wName
		}

		sp.mu.Lock()
		if cur, ok := sp.workerMatchesGenerationLocked(wName, w, wCreatedAt); !ok || cur.Ended || cur.Stopped || cur.Status != "starting" {
			sp.mu.Unlock()
			continue
		}
		w.PaneID = foundPane
		if foundWS != "" {
			w.WorkspaceID = foundWS
			w.WorkspaceHistory = appendUniqueWorkspace(w.WorkspaceHistory, foundWS)
		}
		if foundAgent != nil && foundAgent.Session != nil {
			if sid := sessionID(foundAgent.Session.Kind, foundAgent.Session.Value); sid != "" && w.Session == "" &&
				!sp.sessionOwnedByOtherWorkerLocked(wMachine, w.Kind, sid, wName) {
				w.Session = sid
			}
		}
		sp.changedLocked()
		sp.mu.Unlock()
		anyChanged = true

		if !sp.workerMatchesGeneration(wName, w, wCreatedAt) {
			continue
		}
		_ = sp.s.herdr.Call(qctx, "agent.rename", map[string]any{"target": foundPane, "name": wName}, nil)
		if sp.workerMatchesGeneration(wName, w, wCreatedAt) {
			sp.s.herdr.Remember(foundPane, wName)
		}

		rr, rerr := sp.s.herdr.Read(qctx, foundPane, "detection", "text", 0)
		if rerr == nil {
			if wall, ok := detectCLIAuthWallEx(rr.Text, sp.workerAuthDetectOptions(w)); ok {
				sp.failWorkerCLIAuthWall(qctx, w, wall)
				continue
			}
		}

		liveKind, liveStatus := "", ""
		if foundAgent != nil {
			liveKind = deref(foundAgent.Agent)
			liveStatus = foundAgent.AgentStatus
		}
		if foundPaneObj != nil {
			if liveKind == "" {
				liveKind = deref(foundPaneObj.Agent)
			}
			if liveStatus == "" {
				liveStatus = foundPaneObj.AgentStatus
			}
		}

		if liveStatus == "blocked" || (rerr == nil && screenAsks(rr.Text)) {
			sp.mu.Lock()
			if cur, ok := sp.workerMatchesGenerationLocked(wName, w, wCreatedAt); ok && !cur.Ended && !cur.Stopped && cur.Status == workerStatusStarting {
				w.IdleSince = nil
				delete(sp.workerPendingAck, wName)
				sp.recordWorkerBlockedAtLocked(wName, now)
				delete(sp.workerStartupWarned, wName)
				sp.clearWorkerSpawnLocked(w)
				sp.transitionWorkerStatusLocked(w, workerStatusBlocked, workerTransitionStartupRecoverBlock)
				sp.changedLocked()
			}
			sp.mu.Unlock()
			sp.workerSettled(qctx, w, true, "blocked", time.Time{}, false, false)
			continue
		}

		sp.mu.Lock()
		if cur, ok := sp.workerMatchesGenerationLocked(wName, w, wCreatedAt); ok && !cur.Ended && !cur.Stopped && cur.Status == workerStatusStarting {
			if sp.workerSeenLive == nil {
				sp.workerSeenLive = map[string]bool{}
			}
			sp.workerSeenLive[wName] = true
			delete(sp.workerMissed, wName)
			delete(sp.workerStartupWarned, wName)
			if liveKind != "" {
				switch liveStatus {
				case workerStatusWorking:
					sp.clearWorkerBlockedLocked(wName)
					sp.clearWorkerSpawnLocked(w)
					w.IdleSince = nil
					sp.noteWorkerEnteredWorkingLocked(wName, now)
					sp.transitionWorkerStatusLocked(w, workerStatusWorking, workerTransitionStartupRecoverWork)
				case workerStatusIdle, workerStatusDone:
					sp.clearWorkerBlockedLocked(wName)
					sp.clearWorkerSpawnLocked(w)
					t := now
					w.IdleSince = &t
					if sp.workerReadyAt == nil {
						sp.workerReadyAt = map[string]time.Time{}
					}
					sp.workerReadyAt[wName] = now
					sp.transitionWorkerStatusLocked(w, liveStatus, workerTransitionStartupRecoverReady)
				}
			}
			sp.changedLocked()
		}
		sp.mu.Unlock()
	}

	sp.mu.Lock()
	sp.startingRecoveryPending = unanswered
	hasDB := sp.db != nil
	sp.mu.Unlock()
	if anyChanged && hasDB {
		sp.flush()
	}
}

func (sp *Super) failStartingWorker(ctx context.Context, w *Worker, reason, screenTail string, closeWS bool, now time.Time) {
	if sp == nil || w == nil {
		return
	}
	sp.mu.Lock()
	if cur := sp.st.Workers[w.Name]; cur != w || w.Stopped || w.Ended || w.Status != "starting" {
		sp.mu.Unlock()
		return
	}
	createdAt := w.CreatedAt
	name, thread, paneID, wsID, kind := w.Name, w.Thread, w.PaneID, w.WorkspaceID, w.Kind
	sp.clearWorkerEndedRuntimeLocked(name)

	errMsg := strings.TrimSpace(reason)
	if why := deathReason(screenTail); why != "" {
		errMsg = why
	}
	w.markEnded(now)
	w.StartupFailed = true
	w.LastError = clip(errMsg, 200)
	w.Note = errMsg
	t := now
	w.IdleSince = &t
	sp.transitionWorkerStatusLocked(w, workerStatusFailed, workerTransitionStartupFailed)
	for _, tr := range sp.st.Triggers {
		if tr != nil && tr.Status == "queued" && len(tr.Targets) == 1 && tr.Targets[0] == name {
			tr.Status = "ignored"
		}
	}
	trigBody := fmt.Sprintf("worker %s failed to start (%s): %s. Spawn a new worker to retry.", name, kind, reason)
	if tail := strings.TrimSpace(screenTail); tail != "" {
		trigBody = fmt.Sprintf("worker %s failed to start (%s): %s\nLast lines on its screen:\n%s\nFix the cause or tell the human; spawn a new worker to retry.", name, kind, reason, tail)
	}
	sp.ingestLocked("worker", thread, name, trigBody, "", "", name)
	sp.changedLocked()
	sp.mu.Unlock()

	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	if !sp.workerMatchesGeneration(name, w, createdAt) {
		return
	}
	if closeWS && wsID != "" {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		cerr := sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil)
		closeCancel()
		if cerr == nil || isHerdrNotFoundErr(cerr) {
			if paneID != "" {
				sp.s.herdr.ForgetPane(paneID)
			}
			if sp.workerMatchesGeneration(name, w, createdAt) {
				sp.s.herdr.ForgetName(name)
			}
			sp.mu.Lock()
			if cur, ok := sp.workerMatchesGenerationLocked(name, w, createdAt); ok {
				cur.PaneID = ""
				cur.WorkspaceID = ""
				cur.WorkspaceHistory = remove(cur.WorkspaceHistory, wsID)
				sp.changedLocked()
			}
			sp.mu.Unlock()
		}
	} else if !closeWS && paneID == "" && sp.workerMatchesGeneration(name, w, createdAt) {
		sp.s.herdr.ForgetName(name)
	}
}

func (sp *Super) watchStartingWorkersAt(ctx context.Context, live map[string]liveAgent, now time.Time) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || sp.st == nil {
		return
	}
	sp.mu.Lock()
	var starting []*Worker
	for _, w := range sp.st.Workers {
		if w != nil && !w.Ended && !w.Stopped && w.Status == "starting" {
			starting = append(starting, w)
		}
	}
	sp.mu.Unlock()
	for _, w := range starting {
		sp.checkStartingWorker(ctx, w, live, now)
	}
}

// checkStartingWorker enforces soft (default 75s) and hard (default 3m) startup
// watchdog thresholds for workers stuck in "starting":
//   - Past soft threshold with no live pane → fail + notify Router.
//   - Past soft threshold with live pane → read detection screen:
//   - auth wall → failWorkerCLIAuthWall
//   - screenAsks / blocked dialog → escalate to "blocked" + workerSettled(..., blocked=true) (never blindly press keys)
//   - past hard threshold (3m) with no active agent → fail + close workspace + notify Router
//   - otherwise → emit a deduplicated startup watchdog warning with screen tail.
func (sp *Super) checkStartingWorker(ctx context.Context, w *Worker, live map[string]liveAgent, now time.Time) {
	if sp == nil || w == nil || sp.s == nil || sp.s.herdr == nil {
		return
	}
	sp.mu.Lock()
	if cur := sp.st.Workers[w.Name]; cur != w || w.Ended || w.Stopped || w.Status != "starting" {
		sp.mu.Unlock()
		return
	}
	soft := sp.startupSoftTimeout()
	hard := sp.startupHardTimeout()
	if hard < soft {
		hard = soft
	}
	createdAt := w.CreatedAt
	if createdAt.IsZero() || now.Sub(createdAt) < soft {
		sp.mu.Unlock()
		return
	}
	name := w.Name
	thread := w.Thread
	paneID := w.PaneID
	wsID := w.WorkspaceID
	wMachine := workerMachineID(w)
	spawning := sp.isWorkerSpawningLocked(w)
	bin := sp.cliBin()
	otherActiveWS := map[string]bool{}
	otherActivePane := map[string]bool{}
	for _, ow := range sp.st.Workers {
		if ow == nil || ow.Name == name || ow.Ended || ow.Stopped {
			continue
		}
		if ow.WorkspaceID != "" {
			otherActiveWS[ow.WorkspaceID] = true
		}
		if ow.PaneID != "" {
			otherActivePane[ow.PaneID] = true
		}
	}
	sp.mu.Unlock()

	var liveAg liveAgent
	var hasLiveAgent, paneExists, herdrReachable bool
	if live != nil {
		if a, ok := live[name]; ok && a.Pane != "" {
			paneID = a.Pane
			liveAg = a
			hasLiveAgent = a.Kind != ""
			paneExists = true
			herdrReachable = true
		}
	}
	if !paneExists || wsID == "" {
		if panes, perr := sp.s.herdr.PanesOnMachine(ctx, wMachine); perr == nil {
			herdrReachable = true
			for _, p := range panes {
				if (paneID != "" && p.ID == paneID) || (paneID == "" && wsID != "" && p.WorkspaceID == wsID && !otherActivePane[p.ID]) {
					paneID = p.ID
					if p.WorkspaceID != "" {
						wsID = p.WorkspaceID
					}
					paneExists = true
					if !hasLiveAgent && deref(p.Agent) != "" {
						hasLiveAgent = true
						liveAg = liveAgent{Name: name, Pane: p.ID, Status: p.AgentStatus, Kind: deref(p.Agent), TerminalTitle: deref(p.Title)}
					}
					break
				}
			}
			if !paneExists && !isHubSystemName(name) {
				if wss, werr := sp.s.herdr.Workspaces(ctx); werr == nil {
					for _, ws := range wss {
						if ws.ID == "" || ws.Label != name || machineOf(ws.ID) != wMachine || otherActiveWS[ws.ID] {
							continue
						}
						for _, p := range panes {
							if p.WorkspaceID == ws.ID && !otherActivePane[p.ID] {
								paneID = p.ID
								wsID = ws.ID
								paneExists = true
								if deref(p.Agent) != "" {
									hasLiveAgent = true
									liveAg = liveAgent{Name: name, Pane: p.ID, Status: p.AgentStatus, Kind: deref(p.Agent), TerminalTitle: deref(p.Title)}
								}
								break
							}
						}
						if paneExists {
							break
						}
					}
				}
			}
		}
	}

	var rr ReadResult
	var haveScreen bool
	if paneID != "" && (paneExists || !herdrReachable) {
		var rerr error
		rr, rerr = sp.s.herdr.Read(ctx, paneID, "detection", "text", 0)
		if rerr == nil {
			haveScreen = true
			paneExists = true
			herdrReachable = true
		} else if isHerdrNotFoundErr(rerr) {
			paneExists = false
			herdrReachable = true
		}
	}
	if !herdrReachable {
		return
	}

	if paneExists && paneID != "" {
		sp.mu.Lock()
		sameGen := false
		if cur, ok := sp.workerMatchesGenerationLocked(name, w, createdAt); ok && !cur.Ended && !cur.Stopped {
			sameGen = true
			boundChanged := false
			if w.PaneID == "" {
				w.PaneID = paneID
				boundChanged = true
			}
			if wsID != "" && w.WorkspaceID == "" {
				w.WorkspaceID = wsID
				w.WorkspaceHistory = appendUniqueWorkspace(w.WorkspaceHistory, wsID)
				boundChanged = true
			}
			if boundChanged {
				sp.changedLocked()
			}
		}
		sp.mu.Unlock()
		if sameGen {
			sp.s.herdr.Remember(paneID, name)
		}
	}

	if !paneExists {
		sp.failStartingWorker(ctx, w, fmt.Sprintf("no live pane found after %s in starting state", now.Sub(createdAt).Round(time.Second)), "", false, now)
		return
	}

	if haveScreen {
		if wall, ok := detectCLIAuthWallEx(rr.Text, sp.workerAuthDetectOptions(w)); ok {
			sp.failWorkerCLIAuthWall(ctx, w, wall)
			return
		}
	}

	if liveAg.Status == "blocked" || (haveScreen && screenAsks(rr.Text)) {
		sp.mu.Lock()
		if cur, ok := sp.workerMatchesGenerationLocked(name, w, createdAt); !ok || cur.Ended || cur.Stopped || cur.Status != workerStatusStarting {
			sp.mu.Unlock()
			return
		}
		w.IdleSince = nil
		if paneID != "" {
			w.PaneID = paneID
		}
		if wsID != "" {
			w.WorkspaceID = wsID
			w.WorkspaceHistory = appendUniqueWorkspace(w.WorkspaceHistory, wsID)
		}
		delete(sp.workerPendingAck, name)
		sp.recordWorkerBlockedAtLocked(name, now)
		delete(sp.workerStartupWarned, name)
		sp.cancelWorkerSpawnLocked(name)
		sp.transitionWorkerStatusLocked(w, workerStatusBlocked, workerTransitionStartupWatchdogBlock)
		sp.changedLocked()
		sp.mu.Unlock()
		sp.workerSettled(ctx, w, true, "blocked", time.Time{}, false, false)
		return
	}

	if now.Sub(createdAt) >= hard {
		activeWorking := hasLiveAgent && (liveAg.Status == "working" || (haveScreen && screenLooksActivelyWorking(rr.Text)))
		readyIdle := hasLiveAgent && (liveAg.Status == "idle" || liveAg.Status == "done")
		if !activeWorking && !readyIdle {
			tail := ""
			if haveScreen {
				tail = tailLines(rr.Text, 12)
			}
			sp.failStartingWorker(ctx, w, fmt.Sprintf("startup timed out after %s with no active agent", now.Sub(createdAt).Round(time.Second)), tail, true, now)
			return
		}
		if !spawning {
			sp.mu.Lock()
			if cur, ok := sp.workerMatchesGenerationLocked(name, w, createdAt); ok && !cur.Ended && !cur.Stopped && cur.Status == workerStatusStarting {
				delete(sp.workerStartupWarned, name)
				sp.clearWorkerBlockedLocked(name)
				sp.clearWorkerSpawnLocked(w)
				if activeWorking {
					w.IdleSince = nil
					sp.noteWorkerEnteredWorkingLocked(name, now)
					sp.transitionWorkerStatusLocked(w, workerStatusWorking, workerTransitionStartupWatchdogWork)
				} else {
					t := now
					w.IdleSince = &t
					sp.transitionWorkerStatusLocked(w, liveAg.Status, workerTransitionStartupWatchdogReady)
				}
				sp.changedLocked()
			}
			sp.mu.Unlock()
		}
		return
	}

	sp.mu.Lock()
	if cur := sp.st.Workers[name]; cur != w || w.Ended || w.Stopped || w.Status != "starting" {
		sp.mu.Unlock()
		return
	}
	if sp.workerStartupWarned != nil && !sp.workerStartupWarned[name].IsZero() {
		sp.mu.Unlock()
		return
	}
	if sp.workerStartupWarned == nil {
		sp.workerStartupWarned = map[string]time.Time{}
	}
	sp.workerStartupWarned[name] = now
	sp.mu.Unlock()

	tail := ""
	if haveScreen {
		tail = tailLines(rr.Text, 12)
	}
	secs := int(now.Sub(createdAt).Seconds())
	msg := fmt.Sprintf("watchdog: worker %s has been stuck in 'starting' for %ds without becoming ready. Inspect with `%s show %s`; send guidance, stop it, or tell the human.", name, secs, bin, name)
	if tail != "" {
		msg += "\nLast lines on its screen:\n" + tail
	}
	sp.Ingest("system", thread, "watchdog", msg, "", "", name)
}

// watchRouter catches Collie itself hanging mid-turn (a stream that never
// ends, a tool that never returns): nothing but the timer moves on its screen.
// The first time it interrupts and tells Collie to carry on; if that turn
// hangs again, it tells the human instead of looping.
func (sp *Super) watchRouter(ctx context.Context, live map[string]liveAgent, stall time.Duration, routerStale bool, now time.Time) {
	a, ok := live[routerName]
	if !ok || a.Status != "working" || routerStale {
		sp.mu.Lock()
		delete(sp.lastScreen, routerName)
		if !ok || (a.Status != "working" && a.Status != "blocked") {
			delete(sp.authWallPending, routerName)
		}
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
	// open automatically") without stalling for StallMinutes or pressing Esc
	// into an infinite Select-login-method loop, after a short re-scan confirms
	// the sign-in screen is persistent rather than transient command output.
	if wall, ok := detectCLIAuthWallEx(res.Text, sp.routerAuthDetectOptions()); ok {
		if sp.confirmAuthWall(routerName, a.Pane, wall, now) {
			sp.handleRouterAuthWall(ctx, a.Pane, a.Kind, wall)
		}
		return
	}
	sp.clearAuthWallPending(routerName)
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
	sp.addSilentEntryLocked("event", mainThread, fmt.Sprintf("Collie 卡住了 %d 分钟没有动静，已自动打断让它继续", mins), "", "info")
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
