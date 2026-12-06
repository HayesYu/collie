package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Worker stop orchestration: post-report graceful drain, guarded stop with
// rollback on workspace.close failure, and superseded same-topic error cleanup.

// stopDrainTimings configures superStop's post-report graceful drain behavior.
// When a worker has just called `collie report`, its agent CLI still needs a
// short window to finish streaming and flushing its closing assistant reply;
// sending Esc + workspace.close immediately truncates that reply mid-sentence
// (e.g. Antigravity writes status:"CANCELED" with an unclosed Markdown line).
type stopDrainTimings struct {
	freshWindow time.Duration
	maxWait     time.Duration
	poll        time.Duration
	idleSettle  time.Duration
	escSettle   time.Duration
}

var (
	defaultStopDrainTimings = stopDrainTimings{
		freshWindow: 90 * time.Second,
		maxWait:     30 * time.Second,
		poll:        350 * time.Millisecond,
		idleSettle:  1500 * time.Millisecond,
		escSettle:   700 * time.Millisecond,
	}
	stopDrainTimingsMu       sync.RWMutex
	stopDrainTimingsOverride = map[*Super]stopDrainTimings{}
)

func stopTimingsFor(sp *Super) stopDrainTimings {
	if sp != nil {
		stopDrainTimingsMu.RLock()
		cfg, ok := stopDrainTimingsOverride[sp]
		stopDrainTimingsMu.RUnlock()
		if ok {
			return cfg
		}
	}
	return defaultStopDrainTimings
}

type stopDrainEntry struct {
	done   chan struct{}
	cancel context.CancelFunc
}

var stopDrainGuard = struct {
	sync.Mutex
	m map[string]*stopDrainEntry
}{m: map[string]*stopDrainEntry{}}

func stopDrainKey(sp *Super, paneID string) string {
	return fmt.Sprintf("%p:%s", sp, paneID)
}

func hasTriggerForWorkerAfterLocked(triggers []*Trigger, workerName string, after time.Time) bool {
	if workerName == "" || after.IsZero() {
		return false
	}
	for _, t := range triggers {
		if t == nil || !t.At.After(after) || t.Status == "ignored" {
			continue
		}
		if contains(t.Targets, workerName) {
			return true
		}
	}
	return false
}

// probePaneStopState queries the pane's live status on its machine so
// superStop can tell whether a recently-reported worker is still streaming its
// final turn vs already idle/done or gone.
func (s *Server) probePaneStopState(ctx context.Context, paneID string) (alive, working, blocked, known bool) {
	if s == nil || s.herdr == nil || paneID == "" {
		return false, false, false, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	panes, err := s.herdr.PanesOnMachine(probeCtx, machineOf(paneID))
	if err == nil {
		for _, p := range panes {
			if p.ID != paneID {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(p.AgentStatus))
			if deref(p.Agent) == "" && !isActiveAgentStatus(st) {
				return false, false, false, true
			}
			if st == "working" {
				return true, true, false, true
			}
			if st == "blocked" {
				return true, false, true, true
			}
			if rr, rerr := s.herdr.Read(probeCtx, paneID, "detection", "text", 0); rerr == nil {
				if screenAsks(rr.Text) {
					return true, false, true, true
				}
				if screenLooksActivelyWorking(rr.Text) {
					return true, true, false, true
				}
			} else if isHerdrNotFoundErr(rerr) {
				return false, false, false, true
			}
			return true, false, false, true
		}
		return false, false, false, true
	}
	if rr, rerr := s.herdr.Read(probeCtx, paneID, "detection", "text", 0); rerr == nil {
		if screenAsks(rr.Text) {
			return true, false, true, true
		}
		if screenLooksActivelyWorking(rr.Text) {
			return true, true, false, true
		}
		return true, false, false, true
	} else if isHerdrNotFoundErr(rerr) {
		return false, false, false, true
	}
	return false, false, false, false
}

// waitForPostReportDrain gives a worker that just invoked `collie report` a
// bounded grace window to finish streaming and flushing its final assistant
// turn before superStop interrupts or closes its workspace. It returns true
// when the pane still needs an Esc interrupt (timeout, blocked dialog, or
// canceled context) and false once the turn has settled cleanly.
func (s *Server) waitForPostReportDrain(ctx context.Context, sp *Super, wk *Worker, cfg stopDrainTimings) bool {
	if s == nil || s.herdr == nil || wk == nil || wk.PaneID == "" || cfg.maxWait <= 0 {
		return true
	}
	deadline := time.Now().Add(cfg.maxWait)
	canonKind := kinds[wk.Kind]
	if canonKind == "" {
		canonKind = canonicalSessionKind(wk.Kind)
	}
	localPane, machine := split(wk.PaneID)
	var idleSince time.Time
	var sawWorking bool

	resolveAgyPath := func() string {
		if machine != "" || canonKind != "agy" {
			return ""
		}
		brain := filepath.Join(s.agyCLIHome(), "brain")
		if wk.Session != "" {
			if p := s.agyTranscriptByID(brain, wk.Session); p != "" {
				return p
			}
		}
		if p := claimedTranscriptForPane(localPane); p != "" {
			if wk.Session == "" {
				wk.Session = agySessionIDFromPath(p)
			}
			return p
		}
		if p, _ := s.findTranscript("agy", "", "", localPane, wk.Cwd); p != "" {
			if wk.Session == "" {
				wk.Session = agySessionIDFromPath(p)
			}
			return p
		}
		return ""
	}

	for {
		if ctx.Err() != nil {
			return true
		}
		alive, working, blocked, known := s.probePaneStopState(ctx, wk.PaneID)
		if known && !alive {
			return false
		}
		if blocked {
			return true
		}
		agySettled, agyPending := false, false
		if canonKind == "agy" && machine == "" {
			if p := resolveAgyPath(); p != "" {
				agySettled, agyPending = agyPostReportReplyState(p, wk.ReportAt)
			}
		}
		if agySettled {
			return false
		}
		if known && !working {
			if !agyPending {
				if sawWorking || time.Since(wk.ReportAt) >= cfg.idleSettle {
					return false
				}
			}
			if idleSince.IsZero() {
				idleSince = time.Now()
			} else if time.Since(idleSince) >= cfg.idleSettle {
				return false
			}
		} else {
			if working {
				sawWorking = true
			}
			idleSince = time.Time{}
			if !known && !agyPending {
				return true
			}
		}
		now := time.Now()
		if sp != nil {
			sp.mu.Lock()
			sp.recordRecentlyClosedPaneLocked(wk.PaneID, now)
			sp.mu.Unlock()
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return true
		}
		wait := cfg.poll
		if wait <= 0 {
			wait = 10 * time.Millisecond
		}
		if rem < wait {
			wait = rem
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return true
		case <-timer.C:
		}
	}
}

// stopWorkerGuard is an optional atomic precondition evaluated under sp.mu
// immediately before a stop is applied. It lets a caller that decided to stop a
// worker outside the lock (e.g. superseded-error cleanup) re-check the worker's
// identity and state so a concurrent revive, replacement, or state change does
// not get killed by a stale decision (TOCTOU).
type stopWorkerGuard func(wk *Worker) bool

func (s *Server) stopWorker(ctx context.Context, workerName string, force bool) (int, map[string]any) {
	return s.stopWorkerGuarded(ctx, workerName, force, nil)
}

func (s *Server) stopWorkerGuarded(ctx context.Context, workerName string, force bool, guard stopWorkerGuard) (int, map[string]any) {
	if ctx == nil {
		ctx = context.Background()
	}
	sp := s.sup
	cfg := stopTimingsFor(sp)
	now := time.Now()
	sp.mu.Lock()
	wk := sp.st.Workers[workerName]
	if wk == nil {
		sp.mu.Unlock()
		return 404, map[string]any{"error": "unknown worker"}
	}
	if guard != nil && !guard(wk) {
		sp.mu.Unlock()
		return 409, map[string]any{"error": "worker state changed before stop", "skipped": true}
	}
	prevStopped := wk.Stopped
	prevEnded := wk.Ended
	prevStatus := wk.Status
	prevHibernating := wk.Hibernating
	prevStartupFailed := wk.StartupFailed
	var prevIdleSince *time.Time
	if wk.IdleSince != nil {
		t := *wk.IdleSince
		prevIdleSince = &t
	}
	createdAt := wk.CreatedAt
	wkCopy := *wk
	wkCopy.WorkspaceHistory = append([]string(nil), wk.WorkspaceHistory...)
	subs := sp.workerSubscribersLocked(wk.Name)
	shouldDrain := !force &&
		wkCopy.PaneID != "" &&
		!prevStopped &&
		!prevEnded &&
		prevStatus != "failed" &&
		prevStatus != "gone" &&
		!wkCopy.ReportAt.IsZero() &&
		now.Sub(wkCopy.ReportAt) <= cfg.freshWindow &&
		now.Sub(wkCopy.ReportAt) >= -5*time.Second &&
		!hasTriggerForWorkerAfterLocked(sp.st.Triggers, wk.Name, wkCopy.ReportAt)
	// Mark stopped and record the closing pane immediately BEFORE any sleep or
	// herdr RPC so a concurrent tick() / workerDead() / workerSettled() cannot
	// resurrect the worker or emit a duplicate failure alert.
	wk.Stopped = true
	wk.markEnded(now)
	wk.Hibernating = false
	wk.StartupFailed = false
	wk.IdleSince = nil
	wk.Status = "gone"
	sp.cancelWorkerRetryLocked(wk.Name)
	sp.cancelWorkerSpawnLocked(wk.Name)
	delete(sp.noAgent, wk.Name)
	delete(sp.workerBgCheckAt, wk.Name)
	delete(sp.workerReadyAt, wk.Name)
	delete(sp.workerSeenLive, wk.Name)
	delete(sp.workerMissed, wk.Name)
	delete(sp.workerReportState, wk.Name)
	delete(sp.workerStartupWarned, wk.Name)
	sp.clearWorkerBlockedLocked(wk.Name)
	if wkCopy.PaneID != "" {
		sp.recordRecentlyClosedPaneLocked(wkCopy.PaneID, now)
	}
	for _, th := range sp.st.Threads {
		if th != nil {
			th.Subscribers = remove(th.Subscribers, wk.Name)
		}
	}
	for _, t := range sp.st.Triggers {
		if t != nil && t.Status == "queued" && contains(t.Targets, wk.Name) {
			t.Targets = remove(t.Targets, wk.Name)
			if len(t.Targets) == 0 {
				t.Status = "ignored"
			}
		}
	}
	sp.changedLocked()
	sp.mu.Unlock()

	var drainCtx context.Context
	var drainCancel context.CancelFunc
	if wkCopy.PaneID != "" {
		key := stopDrainKey(sp, wkCopy.PaneID)
		stopDrainGuard.Lock()
		existing := stopDrainGuard.m[key]
		if existing != nil {
			stopDrainGuard.Unlock()
			if force {
				existing.cancel()
			}
			select {
			case <-existing.done:
			case <-ctx.Done():
			}
		} else if shouldDrain {
			drainCtx, drainCancel = context.WithCancel(ctx)
			entry := &stopDrainEntry{done: make(chan struct{}), cancel: drainCancel}
			stopDrainGuard.m[key] = entry
			stopDrainGuard.Unlock()
			defer func() {
				drainCancel()
				stopDrainGuard.Lock()
				if stopDrainGuard.m[key] == entry {
					delete(stopDrainGuard.m, key)
				}
				stopDrainGuard.Unlock()
				close(entry.done)
			}()
		} else {
			stopDrainGuard.Unlock()
		}
	}

	if wkCopy.Session == "" && wkCopy.PaneID != "" && !prevStopped {
		// herdr does not always know (Antigravity, or Codex without hook): ask the pane's machine.
		local, m := split(wkCopy.PaneID)
		sess := s.titlesFor(m, ctx)[local].Session
		txKind := s.resolveTranscriptKind(wkCopy.Kind)
		if sess == "" && m == "" && txKind == "claude" {
			if p, _ := s.findTranscript("claude", "", "", local, wkCopy.Cwd); p != "" {
				sess = claudeSessionID(p)
			}
		} else if sess == "" && m == "" && txKind == "codex" {
			if p, _ := s.findTranscript("codex", "", "", local, wkCopy.Cwd); p != "" {
				sess = codexSessionID(p)
			}
		} else if sess == "" && m == "" && txKind == "agy" {
			if p, _ := s.findTranscript("agy", "", "", local, wkCopy.Cwd); p != "" {
				sess = agySessionIDFromPath(p)
			}
		} else if sess == "" && m == "" && wkCopy.Kind != "" {
			if meta, ok := readACPPaneMeta(s.bridgeTranscriptDir(canonicalSessionKind(wkCopy.Kind)), local); ok && meta.SessionID != "" {
				sess = meta.SessionID
			}
		}
		if sess != "" {
			wkCopy.Session = sess
			sp.mu.Lock()
			if cur, ok := sp.workerMatchesGenerationLocked(workerName, wk, createdAt); ok {
				cur.Session = sess
				sp.changedLocked()
			}
			sp.mu.Unlock()
		}
	}
	needInterrupt := wkCopy.PaneID != "" && !prevEnded && prevStatus != "failed" && prevStatus != "gone" && prevStatus != "error"
	if shouldDrain && needInterrupt && drainCtx != nil {
		prevSess := wkCopy.Session
		if !s.waitForPostReportDrain(drainCtx, sp, &wkCopy, cfg) {
			needInterrupt = false
		}
		if wkCopy.Session != "" && wkCopy.Session != prevSess {
			sp.mu.Lock()
			if cur, ok := sp.workerMatchesGenerationLocked(workerName, wk, createdAt); ok && cur.Session == "" {
				cur.Session = wkCopy.Session
				sp.changedLocked()
			}
			sp.mu.Unlock()
		}
	}
	// Re-check worker generation under sp.mu BEFORE any destructive RPC so a
	// fast stop -> same-name respawn never has its new generation interrupted or killed.
	if !sp.workerMatchesGeneration(workerName, wk, createdAt) {
		return 200, map[string]any{"ok": true, "superseded": true}
	}
	stopCtx := ctx
	var stopCancel context.CancelFunc
	if stopCtx.Err() != nil {
		stopCtx, stopCancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
	}
	if needInterrupt {
		// Esc stops the turn it is on, the way you would before closing it:
		// Codex's turn lives in a shared daemon and would carry on without
		// its window.
		s.herdr.Call(stopCtx, "pane.send_keys", map[string]any{"pane_id": wkCopy.PaneID, "keys": []string{"esc"}}, nil)
		if cfg.escSettle > 0 {
			time.Sleep(cfg.escSettle)
		}
		if !sp.workerMatchesGeneration(workerName, wk, createdAt) {
			return 200, map[string]any{"ok": true, "superseded": true}
		}
	}
	if kinds[wkCopy.Kind] == "codex" && wkCopy.Session != "" {
		// Its turn runs in Codex's shared daemon and outlives the terminal.
		if err := s.stopCodexTurn(stopCtx, wkCopy.Machine, wkCopy.Session); err != nil {
			log.Printf("stop %s: interrupt its codex turn: %v", wkCopy.Name, err)
		}
	}
	closeWS := appendUniqueWorkspace(wkCopy.WorkspaceHistory, wkCopy.WorkspaceID)
	knownWS := make(map[string]bool, len(closeWS))
	for _, wsID := range closeWS {
		knownWS[wsID] = true
	}
	closedPanes := appendUniqueWorkspace(nil, wkCopy.PaneID)
	wsToPane := map[string]string{}
	if wkCopy.WorkspaceID != "" && wkCopy.PaneID != "" {
		wsToPane[wkCopy.WorkspaceID] = wkCopy.PaneID
	}
	if s.herdr != nil {
		wsOwner := map[string]string{}
		if agents, _, err := s.herdr.AgentsWithStatus(stopCtx); err == nil {
			for _, a := range agents {
				if a.WorkspaceID != "" && a.Name != nil && *a.Name != "" {
					wsOwner[a.WorkspaceID] = *a.Name
				}
				// Only match targets captured in this generation's PaneID or
				// WorkspaceHistory/WorkspaceID — never pull in an unknown
				// workspace solely by Name, which could belong to a newer
				// same-name generation spawned after this stop started.
				if (wkCopy.PaneID != "" && a.PaneID == wkCopy.PaneID) || (a.WorkspaceID != "" && knownWS[a.WorkspaceID]) {
					closeWS = appendUniqueWorkspace(closeWS, a.WorkspaceID)
					if a.WorkspaceID != "" {
						knownWS[a.WorkspaceID] = true
					}
					closedPanes = appendUniqueWorkspace(closedPanes, a.PaneID)
					if a.WorkspaceID != "" && a.PaneID != "" && wsToPane[a.WorkspaceID] == "" {
						wsToPane[a.WorkspaceID] = a.PaneID
					}
				}
			}
		}
		for _, cand := range parseNameTakenCandidates(wkCopy.Note, wkCopy.Machine) {
			if cand.WorkspaceID == "" {
				continue
			}
			if owner := wsOwner[cand.WorkspaceID]; owner != "" && owner != wkCopy.Name {
				continue
			}
			closeWS = appendUniqueWorkspace(closeWS, cand.WorkspaceID)
			closedPanes = appendUniqueWorkspace(closedPanes, cand.PaneID)
			if cand.PaneID != "" && wsToPane[cand.WorkspaceID] == "" {
				wsToPane[cand.WorkspaceID] = cand.PaneID
			}
		}
		if (len(closeWS) == 0 || prevStatus == "starting" || wkCopy.WorkspaceID == "") && !isHubSystemName(wkCopy.Name) {
			if !sp.workerMatchesGeneration(workerName, wk, createdAt) {
				return 200, map[string]any{"ok": true, "superseded": true}
			}
			wkMachine := workerMachineID(&wkCopy)
			if wss, err := s.herdr.Workspaces(stopCtx); err == nil {
				otherActiveWS := map[string]bool{}
				otherActivePane := map[string]bool{}
				sp.mu.Lock()
				if _, ok := sp.workerMatchesGenerationLocked(workerName, wk, createdAt); !ok {
					sp.mu.Unlock()
					return 200, map[string]any{"ok": true, "superseded": true}
				}
				for _, ow := range sp.st.Workers {
					if ow == nil || ow.Name == wkCopy.Name || ow.Ended || ow.Stopped {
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

				var machinePanes []Pane
				if ps, perr := s.herdr.PanesOnMachine(stopCtx, wkMachine); perr == nil {
					machinePanes = ps
				}
				for _, ws := range wss {
					if ws.ID == "" || ws.Label != wkCopy.Name || machineOf(ws.ID) != wkMachine {
						continue
					}
					if otherActiveWS[ws.ID] {
						continue
					}
					if owner := wsOwner[ws.ID]; owner != "" && owner != wkCopy.Name {
						continue
					}
					ownedByOtherPane := false
					var wsPanes []string
					for _, p := range machinePanes {
						if p.WorkspaceID != ws.ID {
							continue
						}
						if otherActivePane[p.ID] {
							ownedByOtherPane = true
							break
						}
						wsPanes = append(wsPanes, p.ID)
					}
					if ownedByOtherPane {
						continue
					}
					closeWS = appendUniqueWorkspace(closeWS, ws.ID)
					for _, pid := range wsPanes {
						closedPanes = appendUniqueWorkspace(closedPanes, pid)
						if wsToPane[ws.ID] == "" {
							wsToPane[ws.ID] = pid
						}
					}
				}
			}
		}
	}
	var failedCloseWS []string
	var failedCloseErrs []string
	var firstCloseErr error
	if s.herdr != nil {
		for _, wsID := range closeWS {
			if !sp.workerMatchesGeneration(workerName, wk, createdAt) {
				return 200, map[string]any{"ok": true, "superseded": true}
			}
			if err := s.herdr.Call(stopCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil); err != nil && !isHerdrNotFoundErr(err) {
				log.Printf("stop %s: workspace.close %s: %v", wkCopy.Name, wsID, err)
				failedCloseWS = append(failedCloseWS, wsID)
				failedCloseErrs = append(failedCloseErrs, fmt.Sprintf("%s: %v", wsID, err))
				if firstCloseErr == nil {
					firstCloseErr = err
				}
			}
		}
		if len(failedCloseWS) == 0 && sp.workerMatchesGeneration(workerName, wk, createdAt) {
			s.herdr.ForgetName(wkCopy.Name)
		}
	}
	if len(failedCloseWS) > 0 {
		sp.mu.Lock()
		if cur, ok := sp.workerMatchesGenerationLocked(workerName, wk, createdAt); ok {
			if sp.gc.recentlyClosed != nil {
				delete(sp.gc.recentlyClosed, wkCopy.PaneID)
				for _, wsID := range failedCloseWS {
					if pid := wsToPane[wsID]; pid != "" {
						delete(sp.gc.recentlyClosed, pid)
					}
				}
			}
			cur.Stopped = prevStopped
			cur.Ended, cur.EndedAt = prevEnded, wkCopy.EndedAt
			cur.Hibernating = prevHibernating
			cur.StartupFailed = prevStartupFailed
			cur.Status = prevStatus
			cur.IdleSince = prevIdleSince
			if !cur.Ended && (cur.Status == "idle" || cur.Status == "done") && cur.IdleSince == nil {
				t := time.Now()
				cur.IdleSince = &t
			}
			if wkCopy.WorkspaceID != "" && slices.Contains(failedCloseWS, wkCopy.WorkspaceID) {
				cur.WorkspaceID = wkCopy.WorkspaceID
				if wkCopy.PaneID != "" {
					cur.PaneID = wkCopy.PaneID
				} else if pid := wsToPane[cur.WorkspaceID]; pid != "" {
					cur.PaneID = pid
				}
			} else {
				cur.WorkspaceID = failedCloseWS[0]
				if pid := wsToPane[cur.WorkspaceID]; pid != "" {
					cur.PaneID = pid
				} else if wkCopy.PaneID != "" {
					cur.PaneID = wkCopy.PaneID
				}
			}
			cur.WorkspaceHistory = failedCloseWS
			if !cur.Ended {
				for _, tid := range subs {
					if th := sp.st.Threads[tid]; th != nil && !slices.Contains(th.Subscribers, cur.Name) {
						th.Subscribers = append(th.Subscribers, cur.Name)
					}
				}
			}
			sp.changedLocked()
		}
		sp.mu.Unlock()
		code := http.StatusBadGateway
		var he *HerdrError
		if errors.As(firstCloseErr, &he) {
			code = http.StatusConflict
		}
		return code, map[string]any{
			"error":             fmt.Sprintf("close workspace failed (%s)", strings.Join(failedCloseErrs, "; ")),
			"failed_workspaces": failedCloseWS,
		}
	}
	closeAt := time.Now()
	sp.mu.Lock()
	cur, sameGen := sp.workerMatchesGenerationLocked(workerName, wk, createdAt)
	if sameGen {
		sp.cancelWorkerRetryLocked(cur.Name)
		sp.cancelWorkerSpawnLocked(cur.Name)
		delete(sp.noAgent, cur.Name)
		delete(sp.workerBgCheckAt, cur.Name)
		delete(sp.workerStartupWarned, cur.Name)
		sp.clearWorkerBlockedLocked(cur.Name)
		for _, pid := range closedPanes {
			sp.recordRecentlyClosedPaneLocked(pid, closeAt)
		}
		cur.Stopped = true
		cur.markEnded(closeAt)
		cur.Hibernating = false
		cur.StartupFailed = false
		cur.IdleSince = nil
		cur.Status = "gone"
		cur.PaneID = ""
		cur.WorkspaceID = ""
		cur.WorkspaceHistory = nil
		for _, th := range sp.st.Threads {
			if th != nil {
				th.Subscribers = remove(th.Subscribers, cur.Name)
			}
		}
		if !(prevStopped && prevEnded && prevStatus == "gone") {
			sp.addEntryLocked("event", cur.Thread, cur.Name+" 已停止", cur.Name, "info")
		} else {
			sp.changedLocked()
		}
		sp.forgetWorkerTranscripts(wkCopy.Name)
	}
	sp.mu.Unlock()
	if !sameGen {
		return 200, map[string]any{"ok": true, "superseded": true}
	}
	if wkCopy.Session != "" && !prevStopped {
		sp.archiveWorkerSession(&wkCopy, subs, "stopped", closeAt)
		if wkCopy.Machine == "" && !sp.hasActiveWorkerWithSession(wkCopy.Kind, wkCopy.Session, wkCopy.Machine) {
			s.excludeSession(wkCopy.Kind, wkCopy.Session)
		}
	}
	return 200, map[string]any{"ok": true}
}

// supersededErrorStopGuard builds the atomic precondition used right before
// stopping an error worker captured in an earlier superseded-cleanup snapshot.
// It runs under sp.mu and rejects a worker that was revived (Ended/Stopped
// cleared, status changed), replaced (different pointer or CreatedAt), moved to
// another topic, or whose fresh relay worker has itself gone away.
func supersededErrorStopGuard(sp *Super, target *Worker, createdAt time.Time, topicKey, newName string, newW *Worker) stopWorkerGuard {
	return func(wk *Worker) bool {
		if wk != target || !wk.CreatedAt.Equal(createdAt) {
			return false
		}
		if wk.Ended || wk.Stopped || wk.Status != "error" {
			return false
		}
		if normalizeTopicKey(wk.Topic) != topicKey {
			return false
		}
		curNew := sp.st.Workers[newName]
		if curNew != newW || curNew.Stopped || curNew.Ended {
			return false
		}
		return true
	}
}

// cleanupSupersededErrorWorkers deterministically stops lingering terminal
// "error" workers on the same normalized topic when the router spawns a fresh
// relay worker to carry on that topic, preventing stale error panes from
// hanging around if the router omitted an explicit `collie stop`.
func (s *Server) cleanupSupersededErrorWorkers(ctx context.Context, newW *Worker) []string {
	if s == nil || s.sup == nil || newW == nil {
		return nil
	}
	sp := s.sup
	type supersededTarget struct {
		name      string
		worker    *Worker
		createdAt time.Time
	}
	sp.mu.Lock()
	cur := sp.st.Workers[newW.Name]
	if cur != newW || cur.Stopped || cur.Ended {
		sp.mu.Unlock()
		return nil
	}
	if cur.CreatedBy != "" && cur.CreatedBy != routerName {
		sp.mu.Unlock()
		return nil
	}
	topicKey := normalizeTopicKey(cur.Topic)
	if topicKey == "" {
		sp.mu.Unlock()
		return nil
	}
	newName := cur.Name
	newCreated := cur.CreatedAt
	newPane := cur.PaneID
	newWS := cur.WorkspaceID
	var targets []supersededTarget
	for _, w := range sp.st.Workers {
		if w == nil || w == cur || w.Name == newName || w.Name == routerName {
			continue
		}
		if w.Ended || w.Stopped || w.Status != "error" {
			continue
		}
		if normalizeTopicKey(w.Topic) != topicKey {
			continue
		}
		if !newCreated.IsZero() && !w.CreatedAt.IsZero() && w.CreatedAt.After(newCreated) {
			continue
		}
		if (newPane != "" && w.PaneID != "" && w.PaneID == newPane) ||
			(newWS != "" && w.WorkspaceID != "" && w.WorkspaceID == newWS) {
			continue
		}
		targets = append(targets, supersededTarget{name: w.Name, worker: w, createdAt: w.CreatedAt})
	}
	sp.mu.Unlock()
	if len(targets) == 0 {
		return nil
	}
	slices.SortFunc(targets, func(a, b supersededTarget) int { return strings.Compare(a.name, b.name) })
	var stopped []string
	for _, tgt := range targets {
		// Re-check the snapshot atomically under sp.mu right before stopping: if
		// the worker was revived, replaced, or the fresh relay worker went away
		// while we were scanning, leave it alone instead of killing live work.
		guard := supersededErrorStopGuard(sp, tgt.worker, tgt.createdAt, topicKey, newName, newW)
		stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		code, res := s.stopWorkerGuarded(stopCtx, tgt.name, true, guard)
		cancel()
		if code == 200 {
			stopped = append(stopped, tgt.name)
			log.Printf("spawn %s: auto-stopped superseded same-topic error worker %s (topic=%q)", newName, tgt.name, topicKey)
			continue
		}
		if skipped, _ := res["skipped"].(bool); skipped {
			log.Printf("spawn %s: skipped superseded error worker %s (state changed since snapshot)", newName, tgt.name)
			continue
		}
		log.Printf("spawn %s: auto-stop superseded error worker %s failed (status=%d): %v", newName, tgt.name, code, res["error"])
	}
	return stopped
}
