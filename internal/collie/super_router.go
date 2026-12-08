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
	sp.ensureRouterOpts(ctx, false)
}

func (sp *Super) ensureRouterOpts(ctx context.Context, silent bool) {
	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	sp.mu.Lock()
	if sp.routerLaunching || sp.hubUpdating || sp.hubRestartWaiters > 0 || time.Since(sp.routerLaunchAt) < 45*time.Second {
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
	sp.changedLocked()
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
			log.Printf("router launch paused: underlying %s CLI not signed in (rule=%s)", kind, firstNonEmpty(authErr.Rule, classifyCLIAuthRule(authErr.Reason)))
			return
		}
		if err != nil && errors.As(err, &he) && he.Code == "agent_not_ready" && paneID != "" {
			rctx, rcancel := context.WithTimeout(context.Background(), 3*time.Second)
			rr, rerr := sp.s.herdr.Read(rctx, paneID, "detection", "text", 0)
			rcancel()
			if rerr == nil {
				if wall, ok := detectCLIAuthWallEx(rr.Text, sp.routerAuthDetectOptions()); ok {
					sp.closeRouterWorkspaces(context.Background(), paneID)
					sp.mu.Lock()
					sp.recordRouterCLIAuthLocked(kind, wall.Reason)
					sp.mu.Unlock()
					log.Printf("router launch paused on agent_not_ready auth wall (%s, rule=%s)", kind, firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason)))
					return
				}
			}
		}
		var explicitSess string
		var launchWin contextWindowSpec
		var launchWinFromProc bool
		if paneID != "" && sp.s != nil {
			explicitSess = sp.s.boundSessionFor(rkind, paneID)
			he = nil
			if err == nil || (errors.As(err, &he) && he.Code == "agent_not_ready") {
				launchWin, launchWinFromProc = sp.resolveLaunchedRouterWindow(lctx, paneID, rkind, eff)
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
		sp.resetRouterBaselineLocked(true)
		sp.routerErr = nil
		sp.routerFresh = true
		sp.routerLastPrompts = nil
		delete(sp.authWallPending, routerName)
		sp.routerWasAlive = true
		if paneID != "" {
			now := sp.now()
			persistedWin := launchWin
			if err != nil && !launchWinFromProc {
				persistedWin = contextWindowSpec{}
			}
			sp.recordCanonicalRouterLaunchWithWindowLocked(paneID, rkind, explicitSess, persistedWin, now)
			if launchWinFromProc && launchWin.effectiveWindow() > 0 {
				sp.routerWindowProbe = &routerWindowProbeCache{
					paneID:  paneID,
					session: explicitSess,
					at:      now,
					found:   true,
					spec:    launchWin,
				}
			}
			if !eff.AskPermissions {
				if sp.bypassVerified == nil {
					sp.bypassVerified = map[string]bool{}
				}
				sp.bypassVerified[paneID] = true
			}
		}
		if !silent {
			sp.addEntryLocked("event", mainThread, "Collie 已唤醒（"+kind+"）", routerName, "info")
		} else {
			sp.changedLocked()
			log.Printf("router woken silently (%s, pane=%s)", kind, paneID)
		}
	}()
}

// recordRouterCLIAuthLocked records an underlying CLI sign-in block, posts a
// single deduplicated plain-language notice in chat:main, and keeps queued
// messages intact until the user signs in and retries or switches engines.
func (sp *Super) recordRouterCLIAuthLocked(kind, detail string) {
	eff := sp.effectiveRouterSettingsLocked()
	if kind == "" {
		kind = eff.RouterKind
	}
	if expected := sp.routerExpectedLiveKindLocked(kind, eff); expected != "" {
		if _, isBuiltin := kinds[expected]; isBuiltin {
			kind = expected
		}
	}
	if len(sp.routerTurnTriggers) > 0 {
		sp.recordBlockedTriggersLocked(sp.routerTurnTriggers)
	}
	var authFailedIDs []string
	authFailedIDs = append(authFailedIDs, sp.routerTurnTriggers...)
	for _, ack := range sp.routerPendingAck {
		authFailedIDs = append(authFailedIDs, ack.triggerIDs...)
	}
	if len(authFailedIDs) > 0 {
		sp.settleRunningTimerTriggersLocked(authFailedIDs, timerRunStatusFailed, firstLine(detail), sp.now())
	}
	sp.resetRouterTurnStateLocked()
	sp.routerLastPrompts = nil
	delete(sp.authWallPending, routerName)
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
	sp.changedLocked()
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
	log.Printf("router stopped on underlying %s CLI sign-in wall (waiting=%v, rule=%s)", kind, wall.Waiting, firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason)))
}

// resetRouterTurnStateLocked clears ephemeral per-session turn and stale-working
// tracking whenever the router session is closed, rotated, or freshly launched.
func (sp *Super) resetRouterTurnStateLocked() {
	sp.routerAskedAt = time.Time{}
	sp.routerAskedChat = false
	sp.routerTurnTriggers = nil
	sp.routerTurnDeliverAfter = nil
	sp.routerRestoredTurn = nil
	sp.routerTurnPane = ""
	sp.routerTurnSession = ""
	sp.routerTurnPreUserCnt = 0
	sp.routerPendingAck = nil
	sp.routerNudged = false
	sp.routerRetries = 0
	sp.cancelRouterRetryLocked()
	sp.clearActiveTurnCheckpointLocked()
	sp.routerWorkingSince = time.Time{}
	sp.routerWorkingPane = ""
	sp.routerIdleScreen = screenMark{}
	sp.routerIdleCheckedAt = time.Time{}
	sp.routerStaleWorking = false
	sp.routerIdleSince = time.Time{}
	sp.routerNeedsBypassRelaunch = false
	sp.routerBypassPane = ""
	sp.routerBypassSession = ""
	delete(sp.authWallPending, routerName)
	delete(sp.lastScreen, routerName)
}

const routerCanonicalKVKey = "router_canonical"

// routerCanonicalState tracks the active canonical router pane and session
// across Hub restarts and handovers so self-healing recovery never resurrects
// an obsolete generation into a duplicate router pane, and resolved session
// context windows survive Hub restarts.
type routerCanonicalState struct {
	PaneID            string    `json:"pane_id,omitempty"`
	Kind              string    `json:"kind,omitempty"`
	Session           string    `json:"session,omitempty"`
	ContextWindow     int       `json:"context_window,omitempty"`
	AutoCompactWindow int       `json:"auto_compact_window,omitempty"`
	Generation        uint64    `json:"generation,omitempty"`
	UpdatedAt         time.Time `json:"updated_at,omitempty"`
}

func (sp *Super) routerCanonicalLocked() *routerCanonicalState {
	if sp == nil {
		return nil
	}
	if !sp.routerCanonicalLoaded && sp.db != nil {
		sp.routerCanonicalLoaded = true
		var raw string
		var st routerCanonicalState
		if sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, routerCanonicalKVKey).Scan(&raw) == nil &&
			json.Unmarshal([]byte(raw), &st) == nil &&
			(st.PaneID != "" || st.Session != "") {
			st.Kind = canonicalSessionKind(normalizeRouterLiveKind(st.Kind))
			sp.routerCanonical = &st
		}
	}
	return sp.routerCanonical
}

func (sp *Super) setRouterCanonicalLocked(st *routerCanonicalState) {
	if sp == nil {
		return
	}
	sp.routerCanonicalLoaded = true
	if st == nil || (strings.TrimSpace(st.PaneID) == "" && strings.TrimSpace(st.Session) == "") {
		sp.routerCanonical = nil
		if sp.db != nil {
			sp.db.Exec(`DELETE FROM kv WHERE k=?`, routerCanonicalKVKey)
		}
		return
	}
	cp := *st
	cp.PaneID = strings.TrimSpace(cp.PaneID)
	cp.Kind = canonicalSessionKind(normalizeRouterLiveKind(cp.Kind))
	cp.Session = strings.TrimSpace(cp.Session)
	sp.routerCanonical = &cp
	if sp.db != nil {
		if b, err := json.Marshal(&cp); err == nil {
			sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, routerCanonicalKVKey, string(b))
		}
	}
}

func (sp *Super) recordCanonicalRouterLaunchLocked(paneID, kind, session string, now time.Time) {
	sp.recordCanonicalRouterLaunchWithWindowLocked(paneID, kind, session, contextWindowSpec{}, now)
}

func (sp *Super) recordCanonicalRouterLaunchWithWindowLocked(paneID, kind, session string, win contextWindowSpec, now time.Time) {
	if sp == nil {
		return
	}
	paneID = strings.TrimSpace(paneID)
	session = strings.TrimSpace(session)
	if paneID == "" && session == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	win = sanitizeContextWindowSpec(win.ContextWindow, win.AutoCompactWindow)
	var gen uint64
	if prev := sp.routerCanonicalLocked(); prev != nil {
		gen = prev.Generation
	}
	sp.routerWindowProbe = nil
	sp.setRouterCanonicalLocked(&routerCanonicalState{
		PaneID:            paneID,
		Kind:              kind,
		Session:           session,
		ContextWindow:     win.ContextWindow,
		AutoCompactWindow: win.AutoCompactWindow,
		Generation:        gen + 1,
		UpdatedAt:         now,
	})
}

func (sp *Super) setRouterCanonicalWindowLocked(pane, kind, session string, win contextWindowSpec, now time.Time) {
	if sp == nil {
		return
	}
	win = sanitizeContextWindowSpec(win.ContextWindow, win.AutoCompactWindow)
	if win.effectiveWindow() <= 0 {
		return
	}
	pane = strings.TrimSpace(pane)
	session = strings.TrimSpace(session)
	if pane == "" && session == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	normKind := canonicalSessionKind(normalizeRouterLiveKind(kind))
	cur := sp.routerCanonicalLocked()
	if cur == nil {
		sp.setRouterCanonicalLocked(&routerCanonicalState{
			PaneID:            pane,
			Kind:              normKind,
			Session:           session,
			ContextWindow:     win.ContextWindow,
			AutoCompactWindow: win.AutoCompactWindow,
			Generation:        1,
			UpdatedAt:         now,
		})
		return
	}
	matched := (cur.PaneID != "" && pane != "" && cur.PaneID == pane) ||
		(cur.Session != "" && session != "" && cur.Session == session)
	if !matched {
		return
	}
	if cur.ContextWindow == win.ContextWindow && cur.AutoCompactWindow == win.AutoCompactWindow {
		return
	}
	next := *cur
	if pane != "" && next.PaneID == "" {
		next.PaneID = pane
	}
	if session != "" && next.Session == "" {
		next.Session = session
	}
	if normKind != "" && next.Kind == "" {
		next.Kind = normKind
	}
	next.ContextWindow = win.ContextWindow
	next.AutoCompactWindow = win.AutoCompactWindow
	next.UpdatedAt = now
	sp.setRouterCanonicalLocked(&next)
}

func (sp *Super) observeCanonicalRouterLocked(a liveAgent, now time.Time) {
	if sp == nil || strings.TrimSpace(a.Pane) == "" {
		return
	}
	pane := strings.TrimSpace(a.Pane)
	kind := canonicalSessionKind(normalizeRouterLiveKind(a.Kind))
	sess := strings.TrimSpace(a.Session)
	cur := sp.routerCanonicalLocked()
	if cur == nil {
		sp.setRouterCanonicalLocked(&routerCanonicalState{
			PaneID:     pane,
			Kind:       kind,
			Session:    sess,
			Generation: 1,
			UpdatedAt:  now,
		})
		return
	}
	if cur.PaneID == pane {
		if (sess != "" && cur.Session != sess) || (kind != "" && cur.Kind != kind) {
			next := *cur
			if kind != "" {
				next.Kind = kind
			}
			if sess != "" {
				next.Session = sess
			}
			next.UpdatedAt = now
			sp.setRouterCanonicalLocked(&next)
		}
		return
	}
	if sess != "" && cur.Session != "" && cur.Session == sess {
		// Same canonical session restored under a new pane ID after herdr restart.
		next := *cur
		next.PaneID = pane
		if kind != "" {
			next.Kind = kind
		}
		next.UpdatedAt = now
		sp.setRouterCanonicalLocked(&next)
	}
}

// isEndedRouterSession reports whether (kind, session) was already archived as
// a retired local router session (e.g. completed handover, idle rotation,
// fallback switch, or dream). Must be called WITHOUT holding sp.mu.
func (sp *Super) isEndedRouterSession(kind, session string) bool {
	if sp == nil {
		return false
	}
	session = strings.TrimSpace(session)
	if session == "" {
		return false
	}
	kind = canonicalSessionKind(normalizeRouterLiveKind(kind))
	matches := func(e *Ended) bool {
		if e == nil || e.Name != routerName || e.Machine != "" || strings.TrimSpace(e.Session) != session {
			return false
		}
		if kind != "" && e.Kind != "" && canonicalSessionKind(normalizeRouterLiveKind(e.Kind)) != kind {
			return false
		}
		return true
	}
	if sp.db != nil {
		var raw string
		if sp.db.QueryRow(`SELECT v FROM kv WHERE k='ended_sessions'`).Scan(&raw) == nil && strings.TrimSpace(raw) != "" {
			var list []*Ended
			if json.Unmarshal([]byte(raw), &list) == nil {
				for _, e := range list {
					if matches(e) {
						return true
					}
				}
			}
		}
	}
	rdir := ""
	if sp.dir != "" {
		rdir = sp.routerDir()
	}
	history.Lock()
	defer history.Unlock()
	if sp.s != nil {
		sp.s.loadHistory()
	}
	for _, e := range history.list {
		if !matches(e) {
			continue
		}
		if rdir != "" && e.Cwd != "" && !sameCleanPath(e.Cwd, rdir) {
			continue
		}
		return true
	}
	return false
}

func (sp *Super) workspaceOfPane(ctx context.Context, paneID string) string {
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return ""
	}
	if sp != nil && sp.s != nil && sp.s.herdr != nil {
		var p Pane
		if err := sp.s.herdr.Call(ctx, "pane.get", map[string]any{"pane_id": paneID}, &struct {
			Pane *Pane `json:"pane"`
		}{&p}); err == nil && strings.TrimSpace(p.WorkspaceID) != "" {
			return strings.TrimSpace(p.WorkspaceID)
		}
	}
	local, machine := split(paneID)
	if ws, _, ok := strings.Cut(local, ":"); ok && ws != "" {
		return join(ws, machine)
	}
	return ""
}

func (sp *Super) clearRouterBypassState(paneID string) {
	if sp == nil {
		return
	}
	paneID = strings.TrimSpace(paneID)
	sp.mu.Lock()
	if paneID != "" && sp.bypassVerified != nil {
		delete(sp.bypassVerified, paneID)
	}
	if paneID == "" || sp.routerBypassPane == "" || sp.routerBypassPane == paneID {
		sp.routerNeedsBypassRelaunch = false
		sp.routerBypassPane = ""
		sp.routerBypassSession = ""
	}
	sp.mu.Unlock()
}

// closeRouterPaneOnly closes ONLY obsoletePane's workspace without closing
// keepPane or unrelated router workspaces, and cleans up stale state bound to
// obsoletePane.
func (sp *Super) closeRouterPaneOnly(ctx context.Context, obsoletePane, keepPane string) {
	if sp == nil {
		return
	}
	obsoletePane = strings.TrimSpace(obsoletePane)
	keepPane = strings.TrimSpace(keepPane)
	if obsoletePane == "" || obsoletePane == keepPane {
		return
	}
	if sp.s != nil && sp.s.herdr != nil {
		closeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		obsWS := sp.workspaceOfPane(closeCtx, obsoletePane)
		keepWS := ""
		if keepPane != "" {
			keepWS = sp.workspaceOfPane(closeCtx, keepPane)
		}
		if obsWS != "" && (keepWS == "" || obsWS != keepWS) {
			sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": obsWS}, nil)
		}
		sp.s.herdr.ForgetPane(obsoletePane)
	}
	sp.clearRouterBypassState(obsoletePane)
}

func (sp *Super) liveLocalRouterAgents(ctx context.Context) ([]liveAgent, bool) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil {
		return nil, false
	}
	_, _, candidates, answered, ok := sp.liveSnapshotWithRouters(ctx)
	if !ok || !answered[""] {
		return nil, false
	}
	return candidates, true
}

// checkRouterSessionObsolete verifies before any router self-heal/resurrection
// whether (oldPane, kind, sessionID) has already completed handover, is part
// of an active/persisted handover, or has been superseded by a newer canonical
// router. Must be called WITHOUT holding sp.mu.
func (sp *Super) checkRouterSessionObsolete(ctx context.Context, oldPane, kind, sessionID string) (obsolete bool, reason string, keepPane string) {
	if sp == nil {
		return false, "", ""
	}
	oldPane = strings.TrimSpace(oldPane)
	sessionID = strings.TrimSpace(sessionID)
	canonKind := canonicalSessionKind(normalizeRouterLiveKind(kind))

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

	liveRouters, liveOK := sp.liveLocalRouterAgents(ctx)
	findBestKeep := func() string {
		var best string
		bestScore := -1
		for _, a := range liveRouters {
			if a.Pane == "" || a.Pane == oldPane {
				continue
			}
			if a.Session != "" && sp.isEndedRouterSession(a.Kind, a.Session) {
				continue
			}
			if hCopy != nil && hCopy.matchesPaneOrSession(a.Pane, a.Kind, a.Session) {
				continue
			}
			score := 1
			if canonCopy != nil {
				if canonCopy.PaneID != "" && a.Pane == canonCopy.PaneID {
					score += 200
				}
				if canonCopy.Session != "" && a.Session != "" && a.Session == canonCopy.Session {
					score += 150
				}
			}
			if verified[a.Pane] {
				score += 50
			}
			if a.Ready {
				score += 10
			}
			if score > bestScore {
				bestScore = score
				best = a.Pane
			}
		}
		return best
	}

	// 1. Session already archived as a completed handover / rotated router.
	if sessionID != "" && sp.isEndedRouterSession(canonKind, sessionID) {
		return true, "session_ended_handover", findBestKeep()
	}

	// 2. Session or pane matches an in-flight or persisted handover across Hub restart.
	if hCopy != nil && hCopy.matchesPaneOrSession(oldPane, canonKind, sessionID) {
		return true, "handover_in_progress", findBestKeep()
	}

	// 3. Superseded by persisted/in-memory canonical router state.
	if canonCopy != nil {
		if canonCopy.Session != "" && sessionID != "" && canonCopy.Session != sessionID {
			return true, "superseded_by_canonical_session", findBestKeep()
		}
		if canonCopy.PaneID != "" && oldPane != "" && canonCopy.PaneID != oldPane {
			for _, a := range liveRouters {
				if a.Pane == canonCopy.PaneID && (a.Session == "" || !sp.isEndedRouterSession(a.Kind, a.Session)) {
					return true, "superseded_by_canonical_pane", canonCopy.PaneID
				}
			}
		}
	}

	// 4. Fresh live herdr verification guards against TOCTOU races and dual routers.
	if liveOK {
		var oldLive *liveAgent
		for i := range liveRouters {
			if liveRouters[i].Pane == oldPane {
				cp := liveRouters[i]
				oldLive = &cp
				break
			}
		}
		if oldLive == nil {
			return true, "pane_no_longer_live", findBestKeep()
		}
		liveSess := strings.TrimSpace(oldLive.Session)
		if liveSess != "" && sp.isEndedRouterSession(firstNonEmpty(oldLive.Kind, canonKind), liveSess) {
			return true, "session_ended_handover", findBestKeep()
		}
		if sessionID != "" && liveSess != "" && liveSess != sessionID {
			return true, "session_changed", oldPane
		}
		if keep := findBestKeep(); keep != "" {
			for _, a := range liveRouters {
				if a.Pane != keep {
					continue
				}
				if (canonCopy != nil && (a.Pane == canonCopy.PaneID || (canonCopy.Session != "" && a.Session == canonCopy.Session))) ||
					(a.Session != "" && sessionID != "" && a.Session != sessionID) ||
					verified[a.Pane] {
					return true, "superseded_by_live_canonical", keep
				}
			}
		}
	}

	return false, "", ""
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
	return sp.restartRouter(ctx, false)
}

func (sp *Super) restartRouter(ctx context.Context, silent bool) error {
	var routerPane string
	if live, ok := sp.liveAgents(ctx); ok {
		if a, ok := live[routerName]; ok {
			routerPane = a.Pane
		}
	}
	sp.closeRouterWorkspaces(ctx, routerPane)
	sp.mu.Lock()
	blocked := slices.Clone(sp.routerBlockedTriggersLocked())
	blockedSet := make(map[string]bool, len(blocked))
	for _, bid := range blocked {
		blockedSet[bid] = true
	}
	var interruptedIDs []string
	if !sp.routerAskedAt.IsZero() || sp.routerRetrying || len(sp.routerPendingAck) > 0 {
		for _, id := range sp.routerTurnTriggers {
			if id != "" && !blockedSet[id] {
				interruptedIDs = append(interruptedIDs, id)
			}
		}
		for _, ack := range sp.routerPendingAck {
			for _, id := range ack.triggerIDs {
				if id != "" && !blockedSet[id] {
					interruptedIDs = append(interruptedIDs, id)
				}
			}
		}
	}
	interruptedAsked := sp.routerAskedAt
	interruptedDA := cloneDeliverAfter(sp.routerTurnDeliverAfter)
	sp.resetRouterTurnStateLocked()
	sp.resetRouterBaselineLocked(true)
	sp.routerLaunchAt = time.Time{}
	sp.routerErr = nil
	sp.routerWindowProbe = nil
	if len(blocked) > 0 {
		sp.requeueTriggersForRouterLocked(blocked)
		sp.clearBlockedTriggersLocked()
	}
	if len(interruptedIDs) > 0 {
		now := sp.now()
		sp.markMissedChatTriggersLocked(interruptedIDs, interruptedAsked, interruptedDA, "interrupted", now)
		sp.settleRunningTimerTriggersLocked(interruptedIDs, timerRunStatusFailed, "", now)
	}
	sp.changedLocked()
	sp.mu.Unlock()
	sp.ensureRouterOpts(ctx, silent)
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

const routerMasterFile = "ROUTER.md"

// routerInstructionMirrors lists the engine-specific instruction filenames
// auto-discovered by supported router CLIs in the router working directory.
// Each is maintained as a relative symlink -> "ROUTER.md" (with a plain-copy
// fallback when the underlying filesystem disallows symlinks).
var routerInstructionMirrors = []string{"CLAUDE.md", "AGENTS.md", "GEMINI.md"}

// symlinkRouterMirrorFn is overridden in unit tests to exercise restricted
// filesystems where os.Symlink is unsupported or denied.
var symlinkRouterMirrorFn = os.Symlink

// routerInstructionFile returns the primary engine-native project instruction
// filename auto-loaded by routerKind.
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
		// AGENTS.md; ROUTER.md is the single regular-file source of truth.
		return "AGENTS.md"
	}
}

func writeRouterMasterFile(dir string, doc []byte) error {
	dst := filepath.Join(dir, routerMasterFile)
	if fi, err := os.Lstat(dst); err == nil && (fi.Mode()&os.ModeSymlink != 0 || fi.IsDir()) {
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	if existing, err := os.ReadFile(dst); err == nil && bytes.Equal(existing, doc) {
		return nil
	}
	tmp, err := os.CreateTemp(dir, ".router-md-*.tmp")
	if err != nil {
		return os.WriteFile(dst, doc, 0o600)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(doc); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return os.WriteFile(dst, doc, 0o600)
	}
	return nil
}

// syncRouterInstructionMirror ensures dir/<mirrorName> is a relative symlink to
// "ROUTER.md". If it already points to "ROUTER.md", it skips without touching
// the inode; if it is a legacy duplicate file or wrong symlink, it replaces it
// with os.Symlink("ROUTER.md", dst), falling back to a plain file copy only
// when symlinks fail on the host filesystem.
func syncRouterInstructionMirror(dir, mirrorName string, doc []byte) error {
	dst := filepath.Join(dir, mirrorName)
	if fi, err := os.Lstat(dst); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			if target, rerr := os.Readlink(dst); rerr == nil && target == routerMasterFile {
				return nil
			}
		}
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := symlinkRouterMirrorFn(routerMasterFile, dst); err == nil {
		return nil
	}
	// Fallback for filesystems where symlinks are disabled/unsupported.
	_ = os.Remove(dst)
	return os.WriteFile(dst, doc, 0o600)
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
		"{{MEMDIR}}", sp.routerMemDisplayDir(),
		"{{BIN}}", bin,
		"{{WORDS}}", fmt.Sprint(words),
		"{{WKIND}}", wkind,
		"{{WCWD}}", wcwd,
		"{{WDEFAULTS}}", wdefaults,
		"{{PERMS}}", permsMode,
		"{{BUDGET}}", fmt.Sprint(upFrontBudget>>10),
	).Replace(routerDoc)
	docBytes := []byte(doc)
	if err := writeRouterMasterFile(dir, docBytes); err != nil {
		return err
	}
	for _, mirror := range routerInstructionMirrors {
		if err := syncRouterInstructionMirror(dir, mirror, docBytes); err != nil {
			return err
		}
	}
	sp.routerDocChanged(dir, docBytes)
	if err := sp.writeRouterGuardFiles(dir); err != nil {
		log.Printf("router guard files: %v", err)
	}
	// Claude Code asks before every shell command; the router's whole job is
	// running the collie CLI and keeping memory/, so allow strictly that
	// (dream-only unrestricted shell inspection lives in memoryRules/dreamArgsLocked).
	perms, _ := json.MarshalIndent(map[string]any{"permissions": map[string]any{
		"allow": collieAllow(sp.bin, append(routerMemoryRules(dir),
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

const (
	routerAgySettingsFile    = ".agy-router-settings.json"
	routerClaudeGuardRelPath = ".claude/router-guard.json"
)

func dedupCleanPaths(paths ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
		if res, err := filepath.EvalSymlinks(p); err == nil {
			res = filepath.Clean(res)
			if res != "" && !seen[res] {
				seen[res] = true
				out = append(out, res)
			}
		}
	}
	return out
}

func (sp *Super) routerAgySettingsPath() string {
	if sp == nil || sp.dir == "" {
		return ""
	}
	return filepath.Join(sp.routerDir(), routerAgySettingsFile)
}

func (sp *Super) routerClaudeGuardPath() string {
	if sp == nil || sp.dir == "" {
		return ""
	}
	return filepath.Join(sp.routerDir(), routerClaudeGuardRelPath)
}

// agyRouterSettings builds session-scoped Antigravity CLI settings for the
// router: non-workspace access is confined to ~/.collie (router/, uploads/,
// token/addr via --add-dir and read_file/write_file grants), terminal bwrap
// sandbox is disabled so collie CLI always reads ~/.collie/token cleanly, and
// direct git execution is denied so coding/repo inspection stays on workers.
func agyRouterSettings(collieRoot, routerDir, bin string) map[string]any {
	allow := []string{"command(collie)"}
	if b := strings.TrimSpace(bin); b != "" && b != "collie" {
		allow = append(allow, "command("+b+")")
	}
	allow = append(allow, "command(herdr)")
	for _, p := range dedupCleanPaths(collieRoot) {
		allow = append(allow, "read_file("+p+")")
	}
	for _, p := range dedupCleanPaths(routerDir) {
		allow = append(allow, "write_file("+p+")")
	}
	return map[string]any{
		"allowNonWorkspaceAccess": false,
		"enableTerminalSandbox":   false,
		"permissions": map[string]any{
			"allow": allow,
			"deny":  []string{"command(git)"},
		},
	}
}

// claudeRouterGuardSettings builds a router-only Claude Code --settings overlay
// (never loaded by unattended dream runs) that denies direct git and notebook
// editing while leaving memory/, uploads/, collie CLI, and herdr peeks intact.
func claudeRouterGuardSettings() map[string]any {
	return map[string]any{
		"permissions": map[string]any{
			"deny": []string{"NotebookEdit", "Bash(git:*)"},
		},
	}
}

func (sp *Super) writeRouterGuardFiles(dir string) error {
	if sp == nil || sp.dir == "" || dir == "" {
		return nil
	}
	agyCfg, err := json.MarshalIndent(agyRouterSettings(sp.dir, dir, sp.bin), "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, routerAgySettingsFile), agyCfg, 0o600); err != nil {
		return err
	}
	claudeCfg, err := json.MarshalIndent(claudeRouterGuardSettings(), "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, routerClaudeGuardRelPath), claudeCfg, 0o600)
}

// agentHardNonQuotaErrPattern matches explicit CLI/API/auth/region/gRPC/HTTP
// crash markers that are unambiguous errors regardless of surrounding quota
// discussion phrasing.
const agentHardNonQuotaErrPattern = `\bapi error:\s*\d{3}\b|^[\W]*(?:⚠|■|⎿)?\s*api error\s*[:：]|(?:please\s+)?(?:run|type|use)\s+/login\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired)\b|invalid api key|not\s+signed\s+in|not\s+logged\s+in|not\s+authenticated|\bunauthenticated\b|authentication\s+(?:required|failed|timed?\s*out)|please\s+(?:sign|log)\s*in|select\s+login\s+method|launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|failed_precondition|user\s+location\s+is\s+not\s+supported(?:\s+for\s+the\s+api\s+use)?|location\s+is\s+not\s+supported|region\s+is\s+not\s+supported|unsupported\s+region|not\s+available\s+in\s+your\s+(?:country|region)|country,\s*region,\s*or\s*territory\s+not\s+supported|\bresource_exhausted\b|\b429\s+too\s+many\s+requests\b|overloaded|unauthori[sz]ed|unexpected status \d{3}|rpc error\s+-32000\b|has no llm config\b|no provider is configured\b|未登录|登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|请重新登录|当前(?:网络出口落在了该引擎不支持的)?地区不支持|所在地区不支持`

// agentQuotaErrPattern matches explicit quota, credit, and rate-limit
// exhaustion banners while avoiding bare status nouns ("weekly limit",
// "usage limit", "credit balance") without exhaustion predicates.
const agentQuotaErrPattern = `quota\s+(?:reached|exceeded|exhausted)|quota\s+limit\s+(?:reached|exceeded|exhausted|hit)|exceeded\s+your(?:\s+[\w-]+){0,3}\s+quota|\binsufficient[_\s-]+quota\b|(?:usage|spending|billing|daily|weekly|monthly|5[\s-]*hour)\s+limit\s+(?:reached|exceeded|exhausted|hit)|limit\s+reached|(?:hit|reached)\s+your(?:\s+[\w-]+){0,3}\s+limit|rate.?limit(?:ed|\s*(?:reached|exceeded)|_error)\b|credit\s+balance(?:\s+is)?\s+(?:too\s+low|exhausted|depleted|insufficient|empty|zero|0)\b|insufficient\s+(?:balance|credits?)|out\s+of\s+credits?|额度已?(?:用完|耗尽|满|不足|达到上限)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足`

const agentFatalErrPattern = agentHardNonQuotaErrPattern + `|` + agentQuotaErrPattern

// agentHardNonQuotaErrRe matches explicit non-quota API, auth, region, gRPC,
// and HTTP status failures regardless of line prefix.
var agentHardNonQuotaErrRe = regexp.MustCompile(`(?i)(` + agentHardNonQuotaErrPattern + `)`)

// agentFatalErrRe matches explicit API, auth, quota, and HTTP status failures
// from an agent CLI regardless of line prefix.
var agentFatalErrRe = regexp.MustCompile(`(?i)(` + agentFatalErrPattern + `)`)

// agentErrPrefixRe matches explicit CLI error prefixes at the start of a line.
var agentErrPrefixRe = regexp.MustCompile(`(?i)^[\W]*(⚠|■|error\b|error:|agent\s+executor\s+error\b|rpc\s+error\b|grpc\s+error\b)`)

// agentErrRe matches what an agent CLI prints when it can't run (the API
// refused, the login expired, the quota ran out), not Collie's own words about
// a task: "the backup failed twice" and "its error output" are work, not errors.
var agentErrRe = regexp.MustCompile(`(?i)(` + agentFatalErrPattern + `|^[\W]*(⚠|■|error\b|error:|agent\s+executor\s+error\b|rpc\s+error\b|grpc\s+error\b))`)

// agentWarnRe matches non-fatal CLI warnings (such as "⚠ Warning" and
// model-fallback notices) so a silent router turn does not mistake a soft
// warning for a fatal API error.
var agentWarnRe = regexp.MustCompile(`(?i)^[\W]*⚠(?:[\s:：\-—–·•|│\[\(【（]*(?:warn(?:ing)?\b|警告)|.*(?:is no longer available\.?\s+using\b|falling back to\b))`)

// agentWarnHardAPIErrRe matches explicit HTTP/API/RPC crash headers that must
// still be caught even when prefixed by "⚠ Warning" (e.g. "⚠ Warning: API Error: 529 overloaded"
// or a "└ unexpected status 429 ..." continuation), while preventing broad prose
// in agentFatalErrRe from overriding non-fatal warnings.
var agentWarnHardAPIErrRe = regexp.MustCompile(`(?i)(?:\bapi error:\s*\d{3}\b|^[\W]*(?:⚠|■|⎿|└|├|│|╰|┃)?\s*api error\s*[:：]|unexpected status\s+\d{3}\b|rpc error\s+-32000\b|\bresource_exhausted\b)`)

// routerThinkingLineRe matches CLI thinking/reasoning chrome lines that must
// never be read as fatal agent errors even when discussing quotas or limits.
var routerThinkingLineRe = regexp.MustCompile(`^(?:○\s*Thought\b|[✻✶✳✢·]\s*Thinking\b)`)

// routerQuotaProseVetoRe matches English/Chinese availability, remaining, or
// percentage-status wording on an unprefixed line so normal quota analysis
// prose ("Gemini weekly limit at 67% remaining", "Claude quota reached; Gemini
// remains available") never triggers a fatal router error.
var routerQuotaProseVetoRe = regexp.MustCompile(`(?i)(?:\b(?:remaining|remains?\s+available|available|left|approaching|healthy|plenty)\b|\bat\s+[1-9]\d*(?:\.\d+)?%|\b[1-9]\d*(?:\.\d+)?%\s*(?:remaining|left|available|used|free)\b|(?:仍|还|依然)可用|剩余)`)

// routerAssistantFatalLeadRe matches fatal CLI error banners that appear right
// after an assistant bullet (e.g. "● Gemini quota reached." or "● Please run /login ..."),
// distinguishing them from normal assistant narrative prose ("● Checked status: ...").
var routerAssistantFatalLeadRe = regexp.MustCompile(`(?i)^(?:(?:third[\s-]*party|gemini|claude|gpt|openai|model|account|plan|individual)\s+)?quota\s+(?:reached|exceeded|exhausted)\b`)

// isAgentErrLine reports whether a single terminal line looks like a fatal
// agent/API error rather than normal output, thinking chrome, tool JSON stdout,
// quota-status discussion prose, or a non-fatal CLI warning.
func isAgentErrLine(line string) bool {
	l := strings.TrimSpace(line)
	if l == "" {
		return false
	}
	if routerThinkingLineRe.MatchString(l) {
		return false
	}
	if looksLikeToolJSONLine(stripToolOutputPrefix(l)) {
		return false
	}
	if agentWarnRe.MatchString(l) {
		return agentWarnHardAPIErrRe.MatchString(l)
	}
	if agentHardNonQuotaErrRe.MatchString(l) || agentErrPrefixRe.MatchString(l) {
		return true
	}
	if !agentFatalErrRe.MatchString(l) {
		return false
	}
	if workerHardQuotaNegEnRe.MatchString(l) ||
		(workerHardQuotaNegZhRe.MatchString(l) && !workerHardQuotaExplicitZhRe.MatchString(l)) ||
		routerQuotaProseVetoRe.MatchString(l) {
		return false
	}
	return true
}

func hasRouterAssistantBullet(trimmed string) bool {
	if trimmed == "" || isToolCallHeaderLine(trimmed) {
		return false
	}
	for _, p := range []string{"●", "⏺", "✦", "•"} {
		if strings.HasPrefix(trimmed, p) {
			return true
		}
	}
	return false
}

func isRouterNormalAssistantLine(trimmed string) bool {
	if !hasRouterAssistantBullet(trimmed) {
		return false
	}
	body := trimWorkerErrorLine(trimmed)
	if body == "" {
		return false
	}
	if agentHardNonQuotaErrRe.MatchString(body) || agentErrPrefixRe.MatchString(body) {
		return false
	}
	if (workerSummaryLeadRe.MatchString(body) || routerAssistantFatalLeadRe.MatchString(body)) &&
		!workerHardQuotaNegEnRe.MatchString(body) &&
		!(workerHardQuotaNegZhRe.MatchString(body) && !workerHardQuotaExplicitZhRe.MatchString(body)) &&
		!routerQuotaProseVetoRe.MatchString(body) {
		return false
	}
	return true
}

func isRouterPromptChromeLine(trimmed string) bool {
	for _, p := range []string{"❯", "›", "─", "✻", "○", "●", "⏺", "✦", "•"} {
		if strings.HasPrefix(trimmed, p) {
			return true
		}
	}
	return codexFooterStopRe.MatchString(trimmed)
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
// prompt (and after the last normal assistant reply block) and returns the
// first fatal agent/API error block, skipping tool output, code/diff lines,
// thinking chrome, and non-fatal CLI warnings with their continuation lines.
func routerScreenError(screen string) string {
	lines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	// Only look at what the agent printed after our prompt, never at the event text itself.
	start := 0
	for i, l := range lines {
		if strings.Contains(l, "collie reply") || strings.Contains(l, " reply`") || strings.Contains(l, "only when the human needs a response") || strings.Contains(l, "yourself.") || strings.Contains(l, routerRetryMark) || strings.HasPrefix(strings.TrimSpace(l), "> [collie]") {
			start = i + 1
		}
	}
	// Prefer scanning only the tail after the last normal assistant reply block
	// so stale errors from earlier on screen or wrapped prose inside a completed
	// assistant reply cannot trigger false fatal/quota errors.
	lastReply := -1
	for i := start; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if isRouterNormalAssistantLine(trimmed) {
			lastReply = i
		}
	}
	if lastReply >= start {
		tailStart := lastReply + 1
		for j := lastReply + 1; j < len(lines); j++ {
			raw := lines[j]
			next := strings.TrimSpace(raw)
			if next == "" {
				break
			}
			// Only absorb indented wrapped continuation lines belonging to the
			// assistant reply paragraph; stop immediately on chrome, tool output,
			// or explicit CLI/API error lines.
			if raw == strings.TrimLeft(raw, " \t") {
				break
			}
			if isRouterPromptChromeLine(next) || isToolCallHeaderLine(next) || isToolOutputLine(next) ||
				hasExplicitErrorPrefix(next) || strings.HasPrefix(next, "⎿") ||
				agentHardNonQuotaErrRe.MatchString(next) || agentErrPrefixRe.MatchString(next) {
				break
			}
			tailStart = j + 1
		}
		start = tailStart
	}
	formatErrBlock := func(idx int, first string) string {
		// Messages wrap in the terminal: keep following lines of the same block.
		msg := first
		for j := idx + 1; j < len(lines) && j <= idx+3; j++ {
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
	for i := start; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if l == "" {
			continue
		}
		if isCollieRelayOrMetaLine(l) || isToolCallHeaderLine(l) || isDetectorSourceOrGrepLine(l) ||
			isToolOutputLine(l) || isCodeOrDiffLine(l) || routerThinkingLineRe.MatchString(l) {
			continue
		}
		if agentWarnRe.MatchString(l) && !agentWarnHardAPIErrRe.MatchString(l) {
			for i+1 < len(lines) {
				next := strings.TrimSpace(lines[i+1])
				if !isWarnContinuation(next) {
					break
				}
				if agentWarnHardAPIErrRe.MatchString(next) {
					return formatErrBlock(i+1, next)
				}
				i++
			}
			continue
		}
		if !isAgentErrLine(l) {
			continue
		}
		return formatErrBlock(i, l)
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
	turnTriggers := append([]string(nil), sp.routerTurnTriggers...)
	deliverAfter := cloneDeliverAfter(sp.routerTurnDeliverAfter)
	restoredTurn := sp.routerRestoredTurn
	routerDir := sp.routerDir()
	effKind := sp.effectiveRouterSettingsLocked().RouterKind
	turnSession := sp.routerTurnSession
	_, unansweredChat := sp.classifyChatTriggersLocked(turnTriggers, asked, deliverAfter)
	unansweredIDs := triggerIDSlice(unansweredChat)
	hadAnyReply := sp.hasCollieReplySinceLocked(asked)
	sp.routerAskedAt = time.Time{}
	sp.routerAskedChat = false
	sp.routerRestoredTurn = nil
	if hadAnyReply && len(unansweredIDs) == 0 {
		now := sp.now()
		sp.markRouterTriggersHandledLocked(turnTriggers, now)
		sp.settleRunningTimerTriggersLocked(turnTriggers, timerRunStatusSilent, "", now)
		sp.routerRetries = 0
		sp.cancelRouterRetryLocked()
		sp.routerErr = nil // a real reply means the router recovered
		sp.routerIdleSince = now
		sp.routerTurnTriggers = nil
		sp.routerTurnDeliverAfter = nil
		sp.routerTurnPane = ""
		sp.routerTurnSession = ""
		sp.routerTurnPreUserCnt = 0
		sp.clearBlockedTriggersLocked()
		sp.clearActiveTurnCheckpointLocked()
		sp.notifyPendingUpdateWakeLocked()
		sp.mu.Unlock()
		return
	}
	if hadAnyReply && len(unansweredIDs) > 0 {
		unansweredSet := make(map[string]bool, len(unansweredIDs))
		for _, id := range unansweredIDs {
			unansweredSet[id] = true
		}
		handledPartial := make([]string, 0, len(turnTriggers))
		for _, id := range turnTriggers {
			if !unansweredSet[id] {
				handledPartial = append(handledPartial, id)
			}
		}
		sp.markRouterTriggersHandledLocked(handledPartial, sp.now())
		sp.routerTurnTriggers = append([]string(nil), unansweredIDs...)
		sp.saveActiveTurnCheckpointLocked()
	}
	sp.mu.Unlock()

	rr, err := sp.s.herdr.Read(ctx, pane, "recent_unwrapped", "text", 60)
	if err != nil {
		if isHerdrNotFoundErr(err) || restoredTurn != nil {
			reason := "interrupted"
			if restoredTurn != nil {
				reason = "restart"
			}
			sp.mu.Lock()
			if sp.routerAskedAt.IsZero() {
				now := sp.now()
				if len(unansweredIDs) > 0 {
					sp.markMissedChatTriggersLocked(unansweredIDs, asked, deliverAfter, reason, now)
				}
				sp.settleRunningTimerTriggersLocked(turnTriggers, timerRunStatusFailed, "", now)
				sp.routerTurnTriggers = nil
				sp.routerTurnDeliverAfter = nil
				sp.clearActiveTurnCheckpointLocked()
				sp.notifyPendingUpdateWakeLocked()
			}
			sp.mu.Unlock()
		}
		return
	}
	if wall, ok := detectCLIAuthWallEx(rr.Text, sp.routerAuthDetectOptions()); ok {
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
		quotaMismatch := false
		if exhausted, reset := classifyRouterQuotaError(msg); exhausted {
			sp.mu.Lock()
			curKind, curModel := sp.activeRouterTargetLocked()
			sp.mu.Unlock()
			if sp.confirmRouterQuotaErrorMatchesActivePool(curKind, curModel, msg) {
				sp.handleRouterQuotaExhausted(ctx, pane, msg, reset)
				return
			}
			quotaMismatch = true
			log.Printf("router quota error mismatch with active pool (%s/%s), downgrading to backoff retry: %s", curKind, curModel, msg)
		}
		class := classifyRouterTurnError(msg)
		if quotaMismatch && class == routerErrPermanent {
			class = routerErrServerTransient
		}
		sp.mu.Lock()
		if class != routerErrPermanent {
			waits := sp.routerRetryScheduleLocked(class)
			if n := sp.routerRetries; n < len(waits) {
				sp.routerRetries++
				wait := waits[n]
				log.Printf("router %s error (%d/%d), retrying silently in %s: %s", class.logLabel(), sp.routerRetries, len(waits), wait, msg)
				retryChat := len(unansweredIDs) > 0 || (wasChat && len(turnTriggers) == 0)
				sp.scheduleRouterRetryLocked(wait, retryChat)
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
		classifiedErr := classifyRouterError(sp.effectiveRouterSettingsLocked().RouterKind, msg, attempts)
		isRegion := class == routerErrRegionTransient || isRegionRestrictedError(msg)
		if isRegion && len(sp.routerTurnTriggers) > 0 {
			sp.recordBlockedTriggersLocked(sp.routerTurnTriggers)
		}
		if classifiedErr != nil && classifiedErr.Code == "auth" && len(sp.routerTurnTriggers) > 0 {
			sp.recordBlockedTriggersLocked(sp.routerTurnTriggers)
		} else if len(unansweredIDs) > 0 {
			missReason := "error"
			if isRegion {
				missReason = "region"
			}
			sp.markMissedChatTriggersLocked(unansweredIDs, asked, deliverAfter, missReason, sp.now())
		}
		failedTimerIDs := make([]string, 0, len(turnTriggers)+len(sp.routerTurnTriggers))
		failedTimerIDs = append(failedTimerIDs, turnTriggers...)
		failedTimerIDs = append(failedTimerIDs, sp.routerTurnTriggers...)
		sp.settleRunningTimerTriggersLocked(failedTimerIDs, timerRunStatusFailed, firstLine(msg), sp.now())
		sp.routerTurnTriggers = nil
		sp.routerTurnDeliverAfter = nil
		sp.routerTurnPane = ""
		sp.routerTurnSession = ""
		sp.routerTurnPreUserCnt = 0
		sp.clearActiveTurnCheckpointLocked()
		text := formatRouterErrorNotice(msg, class, attempts)
		for i := len(sp.st.Entries) - 1; i >= 0 && i >= len(sp.st.Entries)-6; i-- {
			if e := sp.st.Entries[i]; e.Role == "event" && e.Ref == routerName && e.Tone == "error" && e.Text == text && time.Since(e.At) < 10*time.Minute {
				sp.routerErr = classifiedErr
				sp.changedLocked()
				sp.notifyPendingUpdateWakeLocked()
				sp.mu.Unlock()
				return // same failure again; one notice is enough
			}
		}
		sp.addEntryLocked("event", mainThread, text, routerName, "error")
		sp.routerErr = classifiedErr
		sp.notifyPendingUpdateWakeLocked()
		sp.mu.Unlock()
		return
	}
	restoredDropped := false
	if restoredTurn != nil && len(unansweredIDs) > 0 {
		snap := sp.readRouterTranscriptSnap(sp.s, effKind, turnSession, pane, routerDir)
		consumed := false
		if snap.hasTranscript {
			for _, u := range snap.recentUsers {
				if userMsgMatchesAnyTrigger(u.text, unansweredIDs) {
					consumed = true
					break
				}
			}
		}
		if !consumed {
			restoredDropped = true
		}
	}
	sp.mu.Lock()
	now := sp.now()
	sp.routerRetries = 0 // a quiet turn, no error: it is working again
	sp.cancelRouterRetryLocked()
	sp.routerErr = nil
	sp.routerIdleSince = now
	sp.clearBlockedTriggersLocked()
	if sp.routerAskedAt.IsZero() {
		sp.routerTurnTriggers = nil
		sp.routerTurnDeliverAfter = nil
		sp.routerTurnPane = ""
		sp.routerTurnSession = ""
		sp.routerTurnPreUserCnt = 0
		sp.clearActiveTurnCheckpointLocked()
		if restoredDropped {
			sp.markMissedChatTriggersLocked(unansweredIDs, asked, deliverAfter, "restart", now)
			sp.settleRunningTimerTriggersLocked(turnTriggers, timerRunStatusFailed, "", now)
		} else {
			sp.markRouterTriggersHandledLocked(turnTriggers, now)
			sp.settleRunningTimerTriggersLocked(turnTriggers, timerRunStatusSilent, "", now)
			checkIDs := unansweredIDs
			if len(checkIDs) == 0 && len(turnTriggers) > 0 {
				checkIDs = turnTriggers
			}
			ackEntries := sp.markSilentAckTriggersLocked(checkIDs, asked, deliverAfter)
			if len(ackEntries) > 0 {
				for _, eid := range ackEntries {
					sp.clearMissedEntryLocked(eid)
				}
			}
			if len(ackEntries) > 0 || (wasChat && len(turnTriggers) == 0 && !sp.hasCollieReplySinceLocked(asked)) {
				sp.routerSilentAckSeq++
				sp.routerSilentAck = &routerSilentAckState{
					Seq:     sp.routerSilentAckSeq,
					Entries: ackEntries,
					At:      now,
				}
				sp.changedLocked()
			}
		}
	}
	sp.notifyPendingUpdateWakeLocked()
	sp.mu.Unlock()
}

type routerErrorClass int

const (
	routerErrServerTransient routerErrorClass = iota // upstream 5xx / 429 burst / overload / network / timeout
	routerErrQuickTransient                          // local executor state glitch / canceled / aborted / interrupted
	routerErrRegionTransient                         // region-restricted 400 (proxy node drift): 1 short silent retry, then fallback card
	routerErrPermanent                               // deterministic auth / model / bad-request / not-installed
)

func (c routerErrorClass) logLabel() string {
	switch c {
	case routerErrQuickTransient:
		return "transient-cancel"
	case routerErrRegionTransient:
		return "transient-region"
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
		`(?:please\s+)?(?:run|type|use)\s+/login\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired|failed|required)\b|run ['"]?(?:claude\s+auth\s+login|codex\s+login|(?:cursor-)?agent\s+login)['"]?|cursor login|` +
		`not logged in|not signed in|not authenticated|authentication (?:required|failed|timed?\s*out)|` +
		`\bunauthori[sz]ed\b|\bunauthenticated\b|\bpermission[_\s]+denied\b|` +
		`token(?:\s+has)?\s+expired|auth_unavailable|\breauth\b|` +
		`invalid model|unsupported model|unknown model|model not found|no models?\s+(?:available|configured)|` +
		`invalid_request_error|failed_precondition|` +
		`context\s+length\s+exceeded|maximum\s+context\s+length|prompt\s+is\s+too\s+long|input\s+is\s+too\s+long|too\s+many\s+tokens|request\s+too\s+large|` +
		`region\s+is\s+not\s+supported|unsupported\s+region|not\s+available\s+in\s+your\s+(?:country|region)|country,\s*region,\s*or\s*territory\s+not\s+supported|` +
		`executable\s+file\s+not\s+found|command\s+not\s+found|failed\s+to\s+initialize\s+session\s+services|` +
		`登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|未登录|请重新登录|凭[据证]失效|鉴权失败|认证失败|账号被禁用|账号异常|触发风控|内容审核|登录二维码已过期|模型不可用|不支持的模型|上下文超限` +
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
		`upstream\s+stream\s+error|stream\s+error|server\s+error\s+mid-response|the\s+response\s+above\s+may\s+be\s+incomplete|api\s+error:\s*server\s+error\b|` +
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
	routerRegionErrRe  = workerRegionRestrictedRe
)

// classifyRouterTurnError distinguishes region-restricted 400 drift (1 short
// silent retry), deterministic non-transient failures, upstream
// rate-limit/outage/network backoff errors, and local transient
// cancellation/executor glitches.
func classifyRouterTurnError(msg string) routerErrorClass {
	s := strings.TrimSpace(msg)
	if s == "" {
		return routerErrServerTransient
	}
	if isRegionRestrictedError(s) {
		return routerErrRegionTransient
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
	if class == routerErrRegionTransient || code == "region" || routerRegionErrRe.MatchString(rawMsg) {
		if retries > 0 {
			return fmt.Sprintf("当前网络出口落在了该引擎不支持的地区（常见为代理节点波动），自动重试 %d 次后仍未恢复；可点击下方「重试」或「切换其他引擎」（排队消息不会丢）", retries)
		}
		return "当前网络出口落在了该引擎不支持的地区（常见为代理节点波动）；可切换代理后点「重试」，或「切换其他引擎」（排队消息不会丢）"
	}
	if class == routerErrPermanent {
		switch {
		case code == "not_installed":
			return "Collie 当前配置的引擎未安装或不可用，请在 自动化 → 设置 里更换引擎"
		case routerModelErrRe.MatchString(rawMsg):
			return "Collie 当前配置的模型不可用，请在 自动化 → 设置 里更换模型或引擎"
		case routerContextErrRe.MatchString(rawMsg):
			return "Collie 当前会话上下文超出模型限制，可以发起交接或重启会话后再试"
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

// routerRegionRetryWait: a single short retry (2.5s) for region-restricted 400
// errors caused by transient proxy node drift.
var routerRegionRetryWait = []time.Duration{2500 * time.Millisecond}

// routerRetryMark starts the retry prompt; the error scan reads from there.
// The prompt deliberately omits raw error text so wrapped terminal lines never
// self-trigger routerScreenError.
const (
	routerRetryMark   = "[collie] Your last turn stopped"
	routerRetryPrompt = routerRetryMark + " after a temporary interruption. Carry on with what you were doing; the events you had are still yours to handle."
)

func (sp *Super) routerRetryScheduleLocked(class routerErrorClass) []time.Duration {
	switch class {
	case routerErrQuickTransient:
		if sp != nil && len(sp.routerQuickRetryWaits) > 0 {
			return sp.routerQuickRetryWaits
		}
		return routerQuickRetryWait
	case routerErrRegionTransient:
		if sp != nil && len(sp.routerRegionRetryWaits) > 0 {
			return sp.routerRegionRetryWaits
		}
		return routerRegionRetryWait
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
	busy := !sp.routerAskedAt.IsZero() || sp.routerLaunching || sp.hubUpdating || sp.hasQueuedRouterChatLocked()
	if busy {
		sp.routerRetrying = false
		sp.routerRetryWasChat = false
		sp.broadcastSSELocked()
		sp.notifyPendingUpdateWakeLocked()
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
			if sp.routerAskedAt.IsZero() && len(sp.routerTurnTriggers) > 0 {
				ids := append([]string(nil), sp.routerTurnTriggers...)
				da := cloneDeliverAfter(sp.routerTurnDeliverAfter)
				sp.routerTurnTriggers = nil
				sp.routerTurnDeliverAfter = nil
				sp.clearActiveTurnCheckpointLocked()
				now := sp.now()
				sp.markMissedChatTriggersLocked(ids, time.Time{}, da, "error", now)
				sp.settleRunningTimerTriggersLocked(ids, timerRunStatusFailed, "", now)
			}
			sp.broadcastSSELocked()
			sp.notifyPendingUpdateWakeLocked()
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
			if sp.routerAskedAt.IsZero() && len(sp.routerTurnTriggers) > 0 {
				ids := append([]string(nil), sp.routerTurnTriggers...)
				da := cloneDeliverAfter(sp.routerTurnDeliverAfter)
				sp.routerTurnTriggers = nil
				sp.routerTurnDeliverAfter = nil
				sp.clearActiveTurnCheckpointLocked()
				now := sp.now()
				sp.markMissedChatTriggersLocked(ids, time.Time{}, da, "error", now)
				sp.settleRunningTimerTriggersLocked(ids, timerRunStatusFailed, "", now)
			}
			sp.broadcastSSELocked()
			sp.notifyPendingUpdateWakeLocked()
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

// routerBaseArgsLocked builds the router's base launch flags (extra args +
// model/effort + bypass) without router-only tool/directory guardrails so
// unattended dream sessions can inherit the base launch config cleanly.
func (sp *Super) routerBaseArgsLocked() []string {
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

func argsHaveFlag(args []string, flag string) bool {
	prefix := flag + "="
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

// routerGuardArgsLocked appends lightweight, engine-native tool/directory
// guardrails for the router session itself (never applied to dream or workers).
func (sp *Super) routerGuardArgsLocked(kind string, existing []string) []string {
	if sp == nil || sp.dir == "" {
		return nil
	}
	canon := kinds[strings.ToLower(strings.TrimSpace(kind))]
	switch canon {
	case "agy":
		var out []string
		for _, p := range dedupCleanPaths(sp.dir) {
			out = append(out, "--add-dir", p)
		}
		if !argsHaveFlag(existing, "--settings") {
			if p := sp.routerAgySettingsPath(); p != "" {
				out = append(out, "--settings", p)
			}
		}
		return out
	case "claude":
		var out []string
		for _, p := range dedupCleanPaths(sp.dir) {
			out = append(out, "--add-dir", p)
		}
		if !argsHaveFlag(existing, "--settings") {
			if p := sp.routerClaudeGuardPath(); p != "" {
				out = append(out, "--settings", p)
			}
		}
		return out
	default:
		return nil
	}
}

// routerArgsLocked: the extra launch flags plus the chosen model, effort,
// bypass flag, and engine-native router tool/directory guardrails.
func (sp *Super) routerArgsLocked() []string {
	st := sp.effectiveRouterSettingsLocked()
	args := sp.routerBaseArgsLocked()
	if sp.s != nil && sp.s.localStandalonePlugin(st.RouterKind) != nil {
		return args
	}
	return append(args, sp.routerGuardArgsLocked(st.RouterKind, args)...)
}

// relaunchRouterWithFlags losslessly relaunches a live router pane whose
// process argv drifted from the configured bypass/model flags (for example
// after herdr restarts and restores a bare `agy --conversation <id>` pane).
// Before resurrecting oldPane/sessionID, it verifies that the session has not
// completed handover or been superseded by a newer canonical router.
func (sp *Super) relaunchRouterWithFlags(ctx context.Context, oldPane, canonKind, sessionID string) bool {
	relaunched, _, _ := sp.relaunchRouterWithFlagsResult(ctx, oldPane, canonKind, sessionID)
	return relaunched
}

func (sp *Super) relaunchRouterWithFlagsResult(ctx context.Context, oldPane, canonKind, sessionID string) (relaunched bool, retired bool, keepPane string) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || oldPane == "" {
		return false, false, ""
	}
	now := sp.now()
	sp.mu.Lock()
	if sp.routerLaunching || sp.handover != nil || sp.dream != nil || sp.isHubUpdatingLocked() {
		sp.mu.Unlock()
		return false, false, ""
	}
	if sp.bypassRelaunchAt == nil {
		sp.bypassRelaunchAt = map[string]time.Time{}
	}
	prevRelaunchAt := sp.bypassRelaunchAt[routerName]
	if !prevRelaunchAt.IsZero() && now.Sub(prevRelaunchAt) < 45*time.Second {
		sp.mu.Unlock()
		return false, false, ""
	}
	eff := sp.effectiveRouterSettingsLocked()
	rkind := kinds[eff.RouterKind]
	if rkind == "" {
		rkind = canonKind
	}
	if !isNativeBypassCheckedKind(rkind) {
		sp.mu.Unlock()
		return false, false, ""
	}
	sp.routerLaunching = true
	sp.bypassRelaunchAt[routerName] = now
	sp.routerNeedsBypassRelaunch = false
	sp.routerBypassPane = ""
	sp.routerBypassSession = ""
	routerArgs := sp.routerArgsLocked()
	launchCfg := routerLaunchOf(eff)
	runCfg := [2]string{eff.RouterModel, effectiveEffort(eff.RouterKind, eff.RouterModel, eff.RouterEffort)}
	sp.mu.Unlock()

	defer func() {
		sp.mu.Lock()
		sp.routerLaunching = false
		sp.mu.Unlock()
	}()

	sessionID = strings.TrimSpace(sessionID)
	if obsolete, reason, keep := sp.checkRouterSessionObsolete(ctx, oldPane, rkind, sessionID); obsolete {
		log.Printf("router bypass self-heal skipped (obsolete=%s): pane=%s kind=%s session=%s keep=%s", reason, oldPane, rkind, sessionID, keep)
		retiredOld := false
		switch reason {
		case "pane_no_longer_live":
			if oldPane != keep {
				sp.s.herdr.ForgetPane(oldPane)
			}
			sp.clearRouterBypassState(oldPane)
			retiredOld = true
		case "session_changed":
			sp.clearRouterBypassState(oldPane)
		case "handover_in_progress":
			// Handover is still finishing or waiting to retire cleanly; clear stale
			// bypass self-heal flags without killing a pane that may still be flushing
			// memory unless a newer canonical router already replaced it.
			if keep != "" && keep != oldPane {
				sp.closeRouterPaneOnly(ctx, oldPane, keep)
				retiredOld = true
			} else {
				sp.clearRouterBypassState(oldPane)
			}
		default:
			if oldPane != keep {
				sp.closeRouterPaneOnly(ctx, oldPane, keep)
				retiredOld = true
			} else {
				sp.clearRouterBypassState(oldPane)
			}
		}
		if keep != "" {
			sp.s.herdr.Remember(keep, routerName)
		}
		sp.mu.Lock()
		if sp.bypassRelaunchAt != nil && sp.bypassRelaunchAt[routerName].Equal(now) {
			if prevRelaunchAt.IsZero() {
				delete(sp.bypassRelaunchAt, routerName)
			} else {
				sp.bypassRelaunchAt[routerName] = prevRelaunchAt
			}
		}
		sp.mu.Unlock()
		return false, retiredOld, keep
	}

	sp.mu.Lock()
	if sp.handover != nil || sp.dream != nil || sp.isHubUpdatingLocked() {
		sp.mu.Unlock()
		return false, false, ""
	}
	sp.mu.Unlock()

	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router bypass relaunch: writeRouterFiles: %v", err)
	}
	closeCtx, closeCancel := context.WithTimeout(ctx, 8*time.Second)
	sp.closeRouterPaneOnly(closeCtx, oldPane, "")
	closeCancel()

	args := append(resumeArgs(rkind, sessionID), routerArgs...)
	lctx, lcancel := context.WithTimeout(ctx, 90*time.Second)
	paneID, _, err := sp.s.startAgent(lctx, "", rkind, routerName, sp.routerDir(), routerLabel, args)
	lcancel()

	var he *HerdrError
	if err != nil && !(errors.As(err, &he) && he.Code == "agent_not_ready") {
		log.Printf("router bypass relaunch failed (kind=%s session=%s): %v", rkind, sessionID, err)
		sp.mu.Lock()
		sp.routerNeedsBypassRelaunch = true
		sp.routerBypassPane = oldPane
		sp.routerBypassSession = sessionID
		sp.mu.Unlock()
		return false, false, ""
	}

	var launchWin contextWindowSpec
	var launchWinFromProc bool
	if paneID != "" {
		launchWin, launchWinFromProc = sp.resolveLaunchedRouterWindow(ctx, paneID, rkind, eff)
	}

	sp.mu.Lock()
	sp.setRouterRun(runCfg)
	sp.setRouterLaunch(launchCfg)
	sp.routerWasAlive = true
	if sessionID == "" {
		sp.routerFresh = true
		sp.resetRouterBaselineLocked(true)
	}
	if sp.bypassVerified == nil {
		sp.bypassVerified = map[string]bool{}
	}
	delete(sp.bypassVerified, oldPane)
	if paneID != "" {
		sp.bypassVerified[paneID] = true
		nowLaunch := sp.now()
		sp.recordCanonicalRouterLaunchWithWindowLocked(paneID, rkind, sessionID, launchWin, nowLaunch)
		if launchWinFromProc && launchWin.effectiveWindow() > 0 {
			sp.routerWindowProbe = &routerWindowProbeCache{
				paneID:  paneID,
				session: sessionID,
				at:      nowLaunch,
				found:   true,
				spec:    launchWin,
			}
		}
	}
	sp.mu.Unlock()
	log.Printf("router bypass relaunch succeeded: kind=%s pane=%s->%s resumed=%v", rkind, oldPane, paneID, sessionID != "")
	return true, false, paneID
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

func normalizeKindToken(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	if canon, ok := kinds[k]; ok {
		return canon
	}
	return k
}

// routerExpectedLiveKindLocked resolves the canonical Herdr agent kind expected
// on the live router pane for wantKind. Standalone TUI plugins reuse their
// launch detection rule (detect_as, falling back to the plugin ID) so a pane
// reported as the underlying native engine matches when config is in sync while
// mismatched pane types still report pending=true.
func (sp *Super) routerExpectedLiveKindLocked(wantKind string, st Settings) string {
	wantNorm := normalizeKindToken(wantKind)
	if wantNorm == "" {
		return ""
	}
	if _, isBuiltin := kinds[wantNorm]; isBuiltin {
		if ov, ok := st.EngineOverrides[wantNorm]; ok && strings.TrimSpace(ov.Command) != "" {
			if det := customCommandDetectKind(ov, wantNorm); det != "" && !strings.EqualFold(det, "none") {
				return normalizeKindToken(det)
			}
		} else if sp != nil && sp.s != nil && (sp.s.dataDir != "" || sp.dir != "" || sp.s.home != "") {
			if p := sp.s.localBuiltinOverridePlugin(wantNorm); p != nil {
				if det := customCommandDetectKind(p.toLaunchOverride(), wantNorm); det != "" && !strings.EqualFold(det, "none") {
					return normalizeKindToken(det)
				}
			}
		}
		return wantNorm
	}
	var spec *AgentPluginSpec
	if sp != nil {
		if sp.s != nil {
			spec = sp.s.localStandalonePlugin(wantNorm)
		} else if sp.dir != "" {
			for _, p := range DiscoverAgentPlugins(sp.dir).Plugins {
				if !p.BuiltinOverride && p.ID == wantNorm {
					spec = p
					break
				}
			}
		}
	}
	if spec != nil && spec.Protocol == "tui" {
		if det := customCommandDetectKind(spec.toLaunchOverride(), spec.ID); det != "" && !strings.EqualFold(det, "none") {
			return normalizeKindToken(det)
		}
	}
	return wantNorm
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
	liveNorm := normalizeKindToken(liveKind)
	wantNorm := normalizeKindToken(want.Kind)
	if liveNorm == "" || wantNorm == "" || liveNorm == wantNorm {
		return false
	}
	expected := sp.routerExpectedLiveKindLocked(wantNorm, st)
	return expected != "" && liveNorm != expected
}

// routerActiveAgentKindLocked resolves the logical router agent kind currently
// running (or configured to launch when asleep). For live panes launched from a
// standalone TUI plugin declaring detect_as, this recovers the launched plugin
// ID while preserving Herdr's detected kind on routerView.Kind.
func (sp *Super) routerActiveAgentKindLocked(alive bool, liveKind string, eff Settings) string {
	effNorm := normalizeKindToken(eff.RouterKind)
	if !alive {
		return effNorm
	}
	liveNorm := normalizeKindToken(liveKind)
	if launch := sp.routerLaunchLocked(); launch != nil && strings.TrimSpace(launch.Kind) != "" {
		launchNorm := normalizeKindToken(launch.Kind)
		if liveNorm == "" || liveNorm == launchNorm {
			return launchNorm
		}
		if expected := sp.routerExpectedLiveKindLocked(launchNorm, eff); expected != "" && liveNorm == expected {
			return launchNorm
		}
	} else if effNorm != "" {
		if liveNorm == "" || liveNorm == effNorm {
			return effNorm
		}
		if expected := sp.routerExpectedLiveKindLocked(effNorm, eff); expected != "" && liveNorm == expected {
			return effNorm
		}
	}
	return firstNonEmpty(liveNorm, effNorm)
}

// resolveRouterQuotaKind resolves the /api/quota agent kind backing agentKind.
// Precedence:
//  1. Explicit quota_kind on EngineLaunchOverride or matching plugin manifest/agent spec.
//  2. Observed quota.kind from an enabled plugin's in-memory probe cache.
//  3. Cached quota snapshot mapping (including persisted cache/quota.json agent_kinds).
//  4. Normalized agentKind itself (preserving honest unknown degradation when untracked).
func (s *Server) resolveRouterQuotaKind(agentKind string, overrides map[string]EngineLaunchOverride) string {
	norm := normalizeKindToken(agentKind)
	if norm == "" {
		return ""
	}
	hasLocalDir := s != nil && (s.dataDir != "" || s.home != "" || (s.sup != nil && s.sup.dir != ""))
	if _, isBuiltin := kinds[norm]; isBuiltin {
		if ov, ok := overrides[norm]; ok && strings.TrimSpace(ov.Command) != "" {
			if qk := normalizeQuotaKind(ov.QuotaKind); qk != "" {
				return qk
			}
		}
		if hasLocalDir {
			if p := s.localBuiltinOverridePlugin(norm); p != nil {
				if qk := normalizeQuotaKind(p.QuotaKind); qk != "" {
					return qk
				}
			}
		}
	} else if hasLocalDir {
		if p := s.localStandalonePlugin(norm); p != nil {
			if qk := normalizeQuotaKind(p.QuotaKind); qk != "" {
				return qk
			}
		}
	}

	if s != nil {
		var supPlugins *LocalPluginManager
		if s.sup != nil {
			supPlugins = s.sup.plugins
		}
		if supPlugins != nil {
			if qk := supPlugins.CachedQuotaKindForAgent(norm); qk != "" {
				return qk
			}
		}
		if s.quota != nil && s.quota.pluginMgr != nil && s.quota.pluginMgr != supPlugins {
			if qk := s.quota.pluginMgr.CachedQuotaKindForAgent(norm); qk != "" {
				return qk
			}
		}
		if s.quota != nil {
			if qk := s.quota.CachedQuotaKindForAgent(norm); qk != "" {
				return qk
			}
		} else if cacheRoot := firstNonEmpty(s.quotaDir, s.dataDir, func() string {
			if s.sup != nil {
				return s.sup.dir
			}
			return ""
		}()); cacheRoot != "" {
			if qk := cachedQuotaKindFromFile(filepath.Join(cacheRoot, "cache", "quota.json"), norm); qk != "" {
				return qk
			}
		}
	}
	return normalizeQuotaKind(norm)
}

// ---------------------------------------------------------------- router micro-status

const routerActivityRetrying = "retrying"

func (sp *Super) hasQueuedRouterChatLocked() bool {
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" && t.Source == "chat" && (len(t.Targets) == 0 || slices.Contains(t.Targets, routerName)) {
			return true
		}
	}
	return false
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
	if !alive || !sp.agentReadyForAckLocked(routerName, a) {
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
		sp.notifyPendingUpdateWakeLocked()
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
	if wall, ok := detectCLIAuthWallEx(rr.Text, sp.routerAuthDetectOptions(due.prompt)); ok {
		log.Printf("router delivery ack: auth wall on %s (rule=%s); hand off to router error path (triggers=%v)", checkPane, firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason)), due.triggerIDs)
		sp.mu.Lock()
		sp.routerPendingAck = nil
		sp.notifyPendingUpdateWakeLocked()
		sp.mu.Unlock()
		return true
	}
	if msg := routerScreenError(rr.Text); msg != "" {
		log.Printf("router delivery ack: screen error on %s; hand off to router error path (triggers=%v)", checkPane, due.triggerIDs)
		sp.mu.Lock()
		sp.routerPendingAck = nil
		sp.notifyPendingUpdateWakeLocked()
		sp.mu.Unlock()
		return true
	}
	if screenLooksActivelyWorking(rr.Text) || screenAsks(rr.Text) {
		log.Printf("router delivery acked (screen-active): triggers=%v pane=%s mid_turn=%v attempt=%d elapsed=%s",
			due.triggerIDs, checkPane, due.wasMidTurn, due.attempts, now.Sub(due.deliveredAt).Round(time.Millisecond))
		sp.mu.Lock()
		sp.removeRouterPendingAckLocked(due.seq)
		if len(sp.routerPendingAck) == 0 {
			sp.notifyPendingUpdateWakeLocked()
		}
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
	sp.settleRunningTimerTriggersLocked(due.triggerIDs, timerRunStatusFailed, "", now)
	if len(due.triggerIDs) > 0 && len(sp.routerTurnTriggers) > 0 {
		dropSet := map[string]bool{}
		for _, id := range due.triggerIDs {
			dropSet[id] = true
			delete(sp.routerTurnDeliverAfter, id)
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
		sp.routerTurnDeliverAfter = nil
		sp.routerTurnPane = ""
		sp.routerTurnSession = ""
		sp.routerTurnPreUserCnt = 0
		sp.clearActiveTurnCheckpointLocked()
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
