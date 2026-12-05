package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"
)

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
				if p != "" {
					sp.s.markCustomCommandPane(p)
				}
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
		var authErr *CLIAuthRequiredError
		blocked := err != nil && errors.As(err, &he) && he.Code == "agent_not_ready"
		if blocked && pane != "" && sp.s != nil && sp.s.herdr != nil {
			rctx, rcancel := context.WithTimeout(context.Background(), 3*time.Second)
			rr, rerr := sp.s.herdr.Read(rctx, pane, "detection", "text", 0)
			rcancel()
			if rerr == nil {
				if wall, ok := detectCLIAuthWall(rr.Text); ok {
					err = &CLIAuthRequiredError{Kind: canon, Reason: wall.Reason, Rule: wall.Rule, Waiting: wall.Waiting}
					blocked = false
				}
			}
		}
		isCLIAuthErr := errors.As(err, &authErr)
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
			errText := err.Error()
			if isCLIAuthErr {
				errText = formatWorkerCLIAuthError(canon)
			}
			w.Status, w.Ended, w.Note = "failed", true, errText
			w.LastError = clip(strings.TrimSpace(errText), 200)
			if w.Session == "" {
				w.StartupFailed = true
			}
			now := time.Now()
			w.IdleSince = &now
			sp.changed()
			sp.mu.Unlock()
			if !tell(err) {
				sp.mu.Lock()
				trigBody := fmt.Sprintf("worker %s failed to start: %v", name, err)
				if isCLIAuthErr {
					trigBody = formatWorkerCLIAuthTrigger(name, canon, firstNonEmpty(authErr.Rule, authErr.Reason))
				}
				sp.ingestLocked("worker", thread, name, trigBody, "", "", name)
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
	if canonicalSessionKind(w.Kind) == windowsCodexKind {
		// The backend shell is native Windows, not the Herdr/WSL shell.
		// The bridge exports the originating distro and Collie data directory.
		psQuote := func(v string) string { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }
		cmd := fmt.Sprintf(`wsl.exe --distribution $env:COLLIE_WSL_DISTRO --exec env "COLLIE_HOME=$env:COLLIE_WSL_HOME" %s report --worker %s`, psQuote(bin), psQuote(w.Name))
		fmt.Fprintf(&b, "- Optional status update when done: from Windows PowerShell, if permitted, use `%s` followed by your quoted summary. Prefix blocked updates with BLOCKED:. If the environment or permission is unavailable, just reply in this chat; do not bypass approvals.\n", cmd)
		return b.String()
	}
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
	delete(sp.workerWatchdog, name)
	delete(sp.lastScreen, name)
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

// relaunchWorkerWithBypass losslessly relaunches an idle/done native CLI
// worker whose live process argv lost its bypass flag (for example after herdr
// restarts and restores a bare `agy --conversation <id>` pane). Requires a
// known sessionID so conversation history is never lost.
func (sp *Super) relaunchWorkerWithBypass(ctx context.Context, name, oldPane, canon, sessionID string) bool {
	sessionID = strings.TrimSpace(sessionID)
	if sp == nil || sp.s == nil || sp.s.herdr == nil || name == "" || oldPane == "" || sessionID == "" || !isNativeBypassCheckedKind(canon) {
		return false
	}
	now := sp.now()
	sp.mu.Lock()
	w := sp.st.Workers[name]
	if w == nil || w.Ended || w.Hibernating || w.Stopped || w.PaneID != oldPane {
		sp.mu.Unlock()
		return false
	}
	if sp.bypassRelaunching[name] {
		sp.mu.Unlock()
		return false
	}
	if sp.bypassRelaunchAt == nil {
		sp.bypassRelaunchAt = map[string]time.Time{}
	}
	if last := sp.bypassRelaunchAt[name]; !last.IsZero() && now.Sub(last) < 45*time.Second {
		sp.mu.Unlock()
		return false
	}
	if sp.bypassRelaunching == nil {
		sp.bypassRelaunching = map[string]bool{}
	}
	sp.bypassRelaunching[name] = true
	sp.bypassRelaunchAt[name] = now
	delete(sp.workerNeedsBypassRelaunch, name)
	wsID, cwd, machine := w.WorkspaceID, w.Cwd, workerMachineID(w)
	wKind, wModel, wEffort := w.Kind, w.Model, w.Effort
	if wModel == "" && wEffort == "" && w.Run != nil {
		wModel, wEffort = w.Run[0], w.Run[1]
	}
	sp.mu.Unlock()
	bin := sp.binForTarget(name)

	defer func() {
		sp.mu.Lock()
		delete(sp.bypassRelaunching, name)
		sp.mu.Unlock()
	}()

	if wsID == "" {
		var p Pane
		if sp.s.herdr.Call(ctx, "pane.get", map[string]any{"pane_id": oldPane}, &struct {
			Pane *Pane `json:"pane"`
		}{&p}) == nil && p.WorkspaceID != "" {
			wsID = p.WorkspaceID
		}
	}
	if wsID != "" {
		closeCtx, closeCancel := context.WithTimeout(ctx, 8*time.Second)
		_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil)
		closeCancel()
	}

	wargs := withBypass(modelArgs(wKind, wModel, wEffort), wKind, false)
	args := append(resumeArgs(canon, sessionID), wargs...)
	if canon == "claude" {
		args = append(args, "--allowedTools", strings.Join(collieAllow(bin), ","))
	}
	lctx, lcancel := context.WithTimeout(ctx, 90*time.Second)
	newPane, newWS, err := sp.s.startAgent(lctx, machine, canon, name, cwd, name, args)
	lcancel()

	var he *HerdrError
	if err != nil && !(errors.As(err, &he) && he.Code == "agent_not_ready") {
		log.Printf("worker %s bypass relaunch failed (kind=%s session=%s): %v", name, canon, sessionID, err)
		sp.mu.Lock()
		if sp.workerNeedsBypassRelaunch == nil {
			sp.workerNeedsBypassRelaunch = map[string]bool{}
		}
		sp.workerNeedsBypassRelaunch[name] = true
		sp.mu.Unlock()
		return false
	}

	sp.mu.Lock()
	if cur := sp.st.Workers[name]; cur != nil && !cur.Ended {
		if newPane != "" {
			cur.PaneID = newPane
		}
		if newWS != "" {
			cur.WorkspaceID = newWS
		}
		cur.Session = sessionID
		if sp.workerReadyAt == nil {
			sp.workerReadyAt = map[string]time.Time{}
		}
		sp.workerReadyAt[name] = time.Now()
		delete(sp.workerMissed, name)
		sp.clearWorkerBlockedLocked(name)
		sp.changed()
	}
	if sp.bypassVerified == nil {
		sp.bypassVerified = map[string]bool{}
	}
	delete(sp.bypassVerified, oldPane)
	if newPane != "" {
		sp.bypassVerified[newPane] = true
	}
	hasDB := sp.db != nil
	sp.mu.Unlock()
	if hasDB {
		sp.flush()
	}
	log.Printf("worker %s bypass relaunch succeeded: kind=%s pane=%s->%s session=%s", name, canon, oldPane, newPane, sessionID)
	return true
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
