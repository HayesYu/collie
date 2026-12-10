package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	kvRouterFallbackKey        = "router_fallback"
	kvRouterBlockedTriggersKey = "router_blocked_triggers"
	quotaSwitchMaxOptions      = 3
	quotaModelProbeTimeout     = 2500 * time.Millisecond
)

// routerFallbackState is persisted in SQLite kv['router_fallback'] so an active
// temporary fallback survives Hub restarts, session handovers, and nightly
// dreams without overwriting the user's primary Settings.RouterKind/RouterModel
// and without bouncing back into an exhausted model loop.
type routerFallbackState struct {
	Active         bool      `json:"active"`
	FromKind       string    `json:"from_kind,omitempty"`
	FromModel      string    `json:"from_model,omitempty"`
	ToKind         string    `json:"to_kind,omitempty"`
	ToModel        string    `json:"to_model,omitempty"`
	ActivatedAt    time.Time `json:"activated_at,omitempty"`
	ResetHint      string    `json:"reset_hint,omitempty"`
	AutoSwitchUsed bool      `json:"auto_switch_used,omitempty"`
	ExhaustedKeys  []string  `json:"exhausted_keys,omitempty"`
}

func (f *routerFallbackState) clone() *routerFallbackState {
	if f == nil {
		return nil
	}
	cp := *f
	cp.ExhaustedKeys = slices.Clone(f.ExhaustedKeys)
	return &cp
}

func (f *routerFallbackState) hasExhausted(key string) bool {
	if f == nil || key == "" {
		return false
	}
	return slices.Contains(f.ExhaustedKeys, key)
}

func (f *routerFallbackState) markExhausted(key string) {
	if f == nil || key == "" || slices.Contains(f.ExhaustedKeys, key) {
		return
	}
	f.ExhaustedKeys = append(f.ExhaustedKeys, key)
}

// normalizeRouterWebKind canonicalizes web-facing RouterKind aliases
// ("agy" -> "antigravity", "cursor-agent" -> "cursor", "oh-my-pi" -> "omp").
func normalizeRouterWebKind(kind string) string {
	k := strings.TrimSpace(kind)
	switch k {
	case "agy":
		return "antigravity"
	case "cursor-agent":
		return "cursor"
	case "oh-my-pi":
		return "omp"
	default:
		return k
	}
}

// routerTargetKey returns the canonical comparison key ("canonKind|model") for
// a router engine + model pair so aliases (e.g. antigravity vs agy) never bypass
// same-target or anti-loop checks.
func routerTargetKey(kind, model string) string {
	wk := normalizeRouterWebKind(kind)
	canon := kinds[wk]
	if canon == "" {
		canon = wk
	}
	return strings.ToLower(strings.TrimSpace(canon)) + "|" + strings.ToLower(strings.TrimSpace(model))
}

func sameRouterTarget(kindA, modelA, kindB, modelB string) bool {
	return routerTargetKey(kindA, modelA) == routerTargetKey(kindB, modelB)
}

func (sp *Super) routerFallbackLocked() *routerFallbackState {
	if !sp.routerFallbackLoaded && sp.db != nil {
		sp.routerFallbackLoaded = true
		var raw string
		var st routerFallbackState
		if sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, kvRouterFallbackKey).Scan(&raw) == nil &&
			json.Unmarshal([]byte(raw), &st) == nil &&
			(st.Active || st.AutoSwitchUsed || len(st.ExhaustedKeys) > 0) {
			st.FromKind = normalizeRouterWebKind(st.FromKind)
			st.ToKind = normalizeRouterWebKind(st.ToKind)
			sp.routerFallback = &st
		}
	}
	return sp.routerFallback
}

func (sp *Super) setRouterFallbackLocked(st *routerFallbackState) {
	sp.routerFallbackLoaded = true
	if st == nil || (!st.Active && !st.AutoSwitchUsed && len(st.ExhaustedKeys) == 0) {
		sp.routerFallback = nil
		if sp.db != nil {
			sp.db.Exec(`DELETE FROM kv WHERE k=?`, kvRouterFallbackKey)
		}
		return
	}
	cp := st.clone()
	cp.FromKind = normalizeRouterWebKind(cp.FromKind)
	cp.ToKind = normalizeRouterWebKind(cp.ToKind)
	sp.routerFallback = cp
	if sp.db != nil {
		if b, err := json.Marshal(cp); err == nil {
			sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, kvRouterFallbackKey, string(b))
		}
	}
}

func (sp *Super) clearRouterFallbackLocked() bool {
	prev := sp.routerFallbackLocked()
	wasActive := prev != nil && prev.Active
	sp.setRouterFallbackLocked(nil)
	return wasActive
}

// effectiveRouterSettingsLocked returns the router launch settings currently in
// effect: when an automatic quota fallback is active, its runtime kind/model
// override is applied without mutating the user's persisted primary Settings.
func (sp *Super) effectiveRouterSettingsLocked() Settings {
	st := sp.st.Settings
	if fb := sp.routerFallbackLocked(); fb != nil && fb.Active && strings.TrimSpace(fb.ToKind) != "" {
		st.RouterKind = fb.ToKind
		st.RouterModel = fb.ToModel
		st.RouterEffort = fallbackRouterEffort(fb.ToKind, fb.ToModel, st.RouterEffort)
	}
	return st
}

func (sp *Super) routerBlockedTriggersLocked() []string {
	if !sp.routerBlockedLoaded && sp.db != nil {
		sp.routerBlockedLoaded = true
		var raw string
		var ids []string
		if sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, kvRouterBlockedTriggersKey).Scan(&raw) == nil &&
			json.Unmarshal([]byte(raw), &ids) == nil {
			sp.routerBlockedTriggers = ids
		}
	}
	return sp.routerBlockedTriggers
}

func (sp *Super) setRouterBlockedTriggersLocked(ids []string) {
	sp.routerBlockedLoaded = true
	if len(ids) == 0 {
		sp.routerBlockedTriggers = nil
		if sp.db != nil {
			sp.db.Exec(`DELETE FROM kv WHERE k=?`, kvRouterBlockedTriggersKey)
		}
		return
	}
	dedup := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(dedup, id) {
			dedup = append(dedup, id)
		}
	}
	if len(dedup) > 40 {
		dedup = dedup[len(dedup)-40:]
	}
	sp.routerBlockedTriggers = dedup
	if sp.db != nil {
		if b, err := json.Marshal(dedup); err == nil {
			sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, kvRouterBlockedTriggersKey, string(b))
		}
	}
}

func (sp *Super) recordBlockedTriggersLocked(ids []string) {
	if len(ids) == 0 {
		return
	}
	cur := append([]string(nil), sp.routerBlockedTriggersLocked()...)
	cur = append(cur, ids...)
	sp.setRouterBlockedTriggersLocked(cur)
}

func (sp *Super) clearBlockedTriggersLocked() {
	sp.setRouterBlockedTriggersLocked(nil)
}

const routerHandledTriggersMax = 512

// markRouterTriggersHandledLocked records trigger IDs that a router session has
// already processed (replied to, settled cleanly, or carried into a handover)
// and prunes them from routerBlockedTriggers so an engine switch or handover
// race never re-queues them into the replacement session. Caller holds sp.mu.
func (sp *Super) markRouterTriggersHandledLocked(ids []string, now time.Time) {
	if sp == nil || len(ids) == 0 {
		return
	}
	if now.IsZero() {
		now = sp.now()
	}
	if sp.routerHandledTriggers == nil {
		sp.routerHandledTriggers = map[string]time.Time{}
	}
	handledSet := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimPrefix(strings.TrimSpace(id), "#")
		if id == "" {
			continue
		}
		sp.routerHandledTriggers[id] = now
		handledSet[id] = true
	}
	if len(handledSet) == 0 {
		return
	}
	if cur := sp.routerBlockedTriggersLocked(); len(cur) > 0 {
		kept := make([]string, 0, len(cur))
		for _, bid := range cur {
			if !handledSet[bid] {
				kept = append(kept, bid)
			}
		}
		if len(kept) != len(cur) {
			sp.setRouterBlockedTriggersLocked(kept)
		}
	}
	if len(sp.routerHandledTriggers) > routerHandledTriggersMax {
		type kv struct {
			id string
			at time.Time
		}
		all := make([]kv, 0, len(sp.routerHandledTriggers))
		for id, at := range sp.routerHandledTriggers {
			all = append(all, kv{id: id, at: at})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
		drop := len(all) - routerHandledTriggersMax/2
		for i := 0; i < drop; i++ {
			delete(sp.routerHandledTriggers, all[i].id)
		}
	}
}

func (sp *Super) isRouterTriggerHandledLocked(tid string) bool {
	if sp == nil {
		return false
	}
	tid = strings.TrimPrefix(strings.TrimSpace(tid), "#")
	if tid == "" {
		return false
	}
	_, ok := sp.routerHandledTriggers[tid]
	return ok
}

func (sp *Super) isRouterTriggerAlreadyRepliedLocked(t *Trigger) bool {
	if sp == nil || sp.st == nil || t == nil || strings.TrimSpace(t.Entry) == "" {
		return false
	}
	wantEntry := strings.TrimSpace(t.Entry)
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || e.Role != "collie" || e.Re == nil {
			continue
		}
		if strings.TrimSpace(e.Re.Entry) == wantEntry {
			return true
		}
	}
	return false
}

// requeueTriggersForRouterLocked restores delivered triggers from a blocked
// router turn back to "queued" targeted at routerName so the freshly launched
// replacement model automatically continues handling them without dropping a
// single message or worker report. Already-handled, already-replied, or
// currently delivering triggers are skipped to prevent duplicate delivery
// across engine switches and handovers.
func (sp *Super) requeueTriggersForRouterLocked(ids []string) int {
	if len(ids) == 0 {
		return 0
	}
	n := 0
	seen := map[string]bool{}
	for _, tid := range ids {
		tid = strings.TrimSpace(tid)
		if tid == "" || seen[tid] {
			continue
		}
		seen[tid] = true
		if sp.isRouterTriggerHandledLocked(tid) || sp.routerDelivering[tid] {
			continue
		}
		t := sp.st.trigger(tid)
		if t == nil {
			continue
		}
		// Skip ephemeral ROUTER.md re-read prompts: a fresh router reads it on start.
		if sp.rereadTrig != nil && t.ID == sp.rereadTrig.ID {
			continue
		}
		if t.Source == "system" && strings.HasPrefix(t.Text, "ROUTER.md changed") {
			continue
		}
		if t.Status == "ignored" {
			continue
		}
		if sp.isRouterTriggerAlreadyRepliedLocked(t) {
			continue
		}
		t.Status = "queued"
		if !slices.Contains(t.Targets, routerName) {
			t.Targets = append(t.Targets, routerName)
		}
		if t.Source == "chat" {
			if eid := chatTriggerEntryID(t); eid != "" {
				sp.clearMissedEntryLocked(eid)
			}
		}
		n++
	}
	if n > 0 {
		sp.changedLocked()
	}
	return n
}

// routerEngineDisplayLabel returns the human-readable name for a web or
// canonical router kind (including installed local standalone plugins).
func (sp *Super) routerEngineDisplayLabel(kind string) string {
	wk := normalizeRouterWebKind(kind)
	if canon, ok := kinds[wk]; ok {
		if lbl := agentNames[canon]; lbl != "" {
			return lbl
		}
	}
	if sp != nil && sp.s != nil {
		if p := sp.s.localStandalonePlugin(wk); p != nil {
			if strings.TrimSpace(p.Label) != "" {
				return strings.TrimSpace(p.Label)
			}
			return p.ID
		}
	}
	if wk == "" {
		return "Collie"
	}
	return wk
}

func (sp *Super) formatRouterTargetLabel(kind, model string) string {
	eng := sp.routerEngineDisplayLabel(kind)
	m := strings.TrimSpace(model)
	if m == "" {
		return eng
	}
	return eng + " · " + m
}

func formatResetPhraseZh(reset quotaResetHint) string {
	if strings.TrimSpace(reset.Text) == "" {
		return ""
	}
	if reset.IsClock {
		return "（预计 " + reset.Text + " 重置）"
	}
	return "（预计 " + reset.Text + " 后重置）"
}

// archiveRouterSessionBeforeSwitch snapshots the running router session into
// history (just like finishHandover) and flushes memory/messages.md so switching
// away from a quota-exhausted model preserves full conversation context with
// zero LLM calls.
func (sp *Super) archiveRouterSessionBeforeSwitch(ctx context.Context, title string) string {
	if sp == nil || sp.s == nil {
		return ""
	}
	sp.writeMessages()
	if sp.s.herdr == nil {
		return ""
	}
	live, ok := sp.liveAgents(ctx)
	if !ok {
		return ""
	}
	a, alive := live[routerName]
	if !alive {
		return ""
	}
	win := sp.resolveRouterWindow(ctx, a, sp.now())
	_, sess := sp.routerContextUsageWithSpec(a, win)
	if sess == "" {
		return ""
	}
	kind := normalizeRouterLiveKind(a.Kind)
	e := &Ended{
		Kind:    kind,
		Cwd:     sp.routerDir(),
		Name:    routerName,
		Session: sess,
		Ended:   time.Now(),
		Title:   title,
	}
	sp.s.remember(e)
	if e.ID == "" {
		return ""
	}
	return "h:" + e.ID
}

// activeRouterTargetLocked returns the live running router (kind, model) when
// available (via routerLaunchLocked or legacy routerRunLocked), falling back to
// effectiveRouterSettingsLocked when no launch/run state has been recorded yet.
// Preferring the live running target prevents pending settings edits from
// mislabeling a healthy not-yet-launched model as quota-exhausted.
func (sp *Super) activeRouterTargetLocked() (kind, model string) {
	eff := sp.effectiveRouterSettingsLocked()
	kind = normalizeRouterWebKind(eff.RouterKind)
	model = strings.TrimSpace(eff.RouterModel)
	if launch := sp.routerLaunchLocked(); launch != nil && strings.TrimSpace(launch.Kind) != "" {
		kind = normalizeRouterWebKind(launch.Kind)
		model = strings.TrimSpace(launch.Model)
	} else if run := sp.routerRunLocked(); run != nil {
		model = strings.TrimSpace(run[0])
	}
	return kind, model
}

// handleRouterQuotaExhausted runs immediately (skipping all 3 backoff retries)
// when routerSettled detects deterministic quota/usage/credit exhaustion.
//   - If a valid, installed, non-looping fallback engine/model is configured, it
//     activates the temporary runtime fallback override, re-queues the blocked
//     turn triggers, archives context, notifies chat:main + channels, and
//     restarts the router into the fallback model.
//   - Otherwise (unconfigured, invalid/uninstalled, same as current, or the
//     fallback itself exhausted), it persists the blocked triggers and posts an
//     actionable recovery card with 2–3 one-click switch options (synced across
//     Web UI and Feishu).
func (sp *Super) handleRouterQuotaExhausted(ctx context.Context, pane, rawErr string, reset quotaResetHint) {
	now := sp.now()
	sp.mu.Lock()
	curKind, curModel := sp.activeRouterTargetLocked()
	curKey := routerTargetKey(curKind, curModel)

	primaryKind := normalizeRouterWebKind(sp.st.Settings.RouterKind)
	primaryModel := strings.TrimSpace(sp.st.Settings.RouterModel)
	fbKind := normalizeRouterWebKind(sp.st.Settings.RouterFallbackKind)
	fbModel := strings.TrimSpace(sp.st.Settings.RouterFallbackModel)

	prevFB := sp.routerFallbackLocked().clone()
	wasFallbackActive := prevFB != nil && prevFB.Active
	autoAlreadyUsed := prevFB != nil && prevFB.AutoSwitchUsed

	blocked := slices.Clone(sp.routerTurnTriggers)
	if len(sp.routerBlockedTriggersLocked()) > 0 {
		blocked = append(slices.Clone(sp.routerBlockedTriggersLocked()), blocked...)
	}
	sp.routerRetries = 0
	sp.cancelRouterRetryLocked()
	sp.mu.Unlock()

	log.Printf("router quota exhausted (%s/%s, reset=%q): rawErr=%q", curKind, curModel, reset.Text, clip(oneLine(rawErr), 240))

	var qSnap QuotaSnapshot
	hasQuota := false
	if sp != nil && sp.s != nil && sp.s.quota != nil {
		qSnap, hasQuota = sp.s.quota.CachedSnapshot()
	}

	exhaustedSet := map[string]bool{curKey: true}
	if prevFB != nil {
		for _, k := range prevFB.ExhaustedKeys {
			exhaustedSet[k] = true
		}
	}
	defaultModelHint := func(canonKind string) string {
		m, _ := sp.cachedDefaultModelForKind(ctx, canonKind)
		if m == "" && canonKind == "agy" {
			return defaultAgyRouterModel
		}
		return m
	}
	exhaustedPools, exhaustedBases := deriveExhaustedQuotaSets(exhaustedSet, qSnap, hasQuota, defaultModelHint, now)

	canAutoSwitch := false
	resolvedFBKind := ""
	if fbKind != "" && !autoAlreadyUsed && !wasFallbackActive {
		fbKey := routerTargetKey(fbKind, fbModel)
		curCanon := canonicalQuotaPoolKind(curKind)
		fbCanon := canonicalQuotaPoolKind(fbKind)
		fbEffModel := fbModel
		fbEffLabel := ""
		if fbEffModel == "" {
			fbEffModel, fbEffLabel = sp.cachedDefaultModelForKind(ctx, fbKind)
			if fbEffModel == "" && fbCanon == "agy" {
				fbEffModel = defaultAgyRouterModel
			}
		}
		fbBase := normalizeModelBaseKey(firstNonEmpty(fbEffModel, fbEffLabel))
		fbPoolKey, fbPct, _ := resolveModelQuotaPool(qSnap, hasQuota, fbCanon, fbEffModel, fbEffLabel, now)
		samePoolBlocked := (fbBase != "" && exhaustedBases[fbCanon+"|"+fbBase]) ||
			(fbPoolKey != "" && exhaustedPools[fbPoolKey]) ||
			(fbCanon == curCanon && sameQuotaPool(qSnap, hasQuota, curCanon, curModel, "", fbEffModel, fbEffLabel, now)) ||
			fbPct == 0
		if !sameRouterTarget(curKind, curModel, fbKind, fbModel) && !exhaustedSet[fbKey] && !samePoolBlocked {
			if sp.s == nil {
				resolvedFBKind = fbKind
				canAutoSwitch = true
			} else if _, rwk, installed := sp.s.isRouterEngineInstalled(fbKind); installed {
				resolvedFBKind = rwk
				canAutoSwitch = true
			}
		}
	}

	if canAutoSwitch {
		sp.executeAutoQuotaFallback(ctx, curKind, curModel, curKey, resolvedFBKind, fbModel, reset, prevFB, blocked, now)
		return
	}

	sp.postQuotaSwitchRecoveryCard(ctx, curKind, curModel, curKey, primaryKind, primaryModel, wasFallbackActive, rawErr, reset, prevFB, exhaustedSet, blocked, now)
}

func (sp *Super) executeAutoQuotaFallback(
	ctx context.Context,
	fromKind, fromModel, fromKey, toKind, toModel string,
	reset quotaResetHint,
	prevFB *routerFallbackState,
	blocked []string,
	now time.Time,
) {
	histRef := sp.archiveRouterSessionBeforeSwitch(ctx, "Collie · 切至备用前的会话（"+now.Format("01-02 15:04")+"）")

	nextFB := prevFB.clone()
	if nextFB == nil {
		nextFB = &routerFallbackState{}
	}
	nextFB.Active = true
	nextFB.FromKind = fromKind
	nextFB.FromModel = fromModel
	nextFB.ToKind = toKind
	nextFB.ToModel = toModel
	nextFB.ActivatedAt = now
	nextFB.ResetHint = reset.Text
	nextFB.AutoSwitchUsed = true
	nextFB.markExhausted(fromKey)

	fromLabel := sp.formatRouterTargetLabel(fromKind, fromModel)
	toLabel := sp.formatRouterTargetLabel(toKind, toModel)
	resetPart := formatResetPhraseZh(reset)
	noticeText := fmt.Sprintf(
		"原模型（%s）额度已满%s，已自动切至备用 %s 并继续处理刚才的消息（原主模型偏好未改，随时可在顶栏切回）",
		fromLabel, resetPart, toLabel,
	)

	sp.mu.Lock()
	sp.setRouterFallbackLocked(nextFB)
	sp.routerErr = nil
	sp.requeueTriggersForRouterLocked(blocked)
	sp.clearBlockedTriggersLocked()
	superseded := sp.resolveOpenSwitchCardsLocked("已自动切至备用 "+toLabel, now)

	// Record a visible light notification event (ref != routerName so it is
	// never filtered out as wakeup chatter) and mirror to configured channels.
	e := sp.addEntryLocked("event", mainThread, noticeText, histRef, "info")
	sp.queueNotifyLocked("event", noticeText, "info", nil, false)
	if n := len(sp.notifyBuf); n > 0 {
		sp.notifyBuf[n-1].entryID = e.ID
		sp.notifyBuf[n-1].suppressMention = true
	}
	instant := sp.integrations != nil && sp.feishu != nil && sp.feishu.CanSendFallback()
	if instant && len(sp.notifyBuf) > 0 && sp.notifyBuf[len(sp.notifyBuf)-1].entryID == e.ID {
		sp.notifyBuf[len(sp.notifyBuf)-1].instantSent = true
	}
	seenURL := sp.seenURL
	eCopy := *e
	eCopy.suppressFeishuMention = true
	mgr := sp.integrations
	sp.mu.Unlock()

	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router fallback writeRouterFiles: %v", err)
	}
	if err := sp.RestartRouter(ctx); err != nil {
		log.Printf("router fallback restart: %v", err)
	}
	if instant && mgr != nil {
		link := sp.resolveJumpLink(seenURL, "")
		go mgr.SendReply(context.Background(), &eCopy, link)
	}
	if mgr != nil && len(superseded) > 0 {
		for _, sid := range superseded {
			sid := sid
			go mgr.SyncResolved(context.Background(), sid, "已自动切至备用 "+toLabel, "")
		}
	}
}

func (sp *Super) postQuotaSwitchRecoveryCard(
	ctx context.Context,
	curKind, curModel, curKey, primaryKind, primaryModel string,
	wasFallbackActive bool,
	rawErr string,
	reset quotaResetHint,
	prevFB *routerFallbackState,
	exhaustedSet map[string]bool,
	blocked []string,
	now time.Time,
) {
	switchOpts := sp.buildQuotaSwitchOptions(ctx, curKind, curModel, exhaustedSet, rawErr)
	optLabels := make([]string, len(switchOpts))
	for i, o := range switchOpts {
		optLabels[i] = o.Label
	}

	curLabel := sp.formatRouterTargetLabel(curKind, curModel)
	resetPart := formatResetPhraseZh(reset)

	var text string
	switch {
	case wasFallbackActive && len(switchOpts) > 0:
		text = fmt.Sprintf("备用模型（%s）额度也已满%s，已停止自动切换。点下方按钮换一个模型并继续处理刚才的消息：", curLabel, resetPart)
	case wasFallbackActive:
		text = fmt.Sprintf("备用模型（%s）额度也已满%s，已停止自动切换；本机暂未检测到其他可用模型，请等待重置或在 自动化 → 设置 中更换引擎。", curLabel, resetPart)
	case len(switchOpts) > 0:
		text = fmt.Sprintf("当前模型（%s）额度已满%s，已跳过重试以免空等。点下方按钮直接切换并继续处理刚才的消息：", curLabel, resetPart)
	default:
		text = fmt.Sprintf("当前模型（%s）额度已满%s，已跳过重试；本机暂未检测到其他可用模型，请等待重置或在 自动化 → 设置 中更换引擎。", curLabel, resetPart)
	}

	nextFB := prevFB.clone()
	if nextFB == nil {
		nextFB = &routerFallbackState{}
	}
	nextFB.markExhausted(curKey)
	if wasFallbackActive {
		nextFB.AutoSwitchUsed = true
	}

	sp.mu.Lock()
	sp.setRouterFallbackLocked(nextFB)
	sp.recordBlockedTriggersLocked(blocked)
	sp.markMissedChatTriggersLocked(blocked, time.Time{}, cloneDeliverAfter(sp.routerTurnDeliverAfter), "quota", now)
	sp.settleRunningTimerTriggersLocked(blocked, timerRunStatusFailed, firstLine(rawErr), now)
	sp.routerTurnTriggers = nil
	sp.routerTurnDeliverAfter = nil
	sp.clearActiveTurnCheckpointLocked()
	sp.routerErr = classifyRouterError(curKind, rawErr, 0)

	// Avoid flooding if an identical unresolved recovery card was just posted
	// for the exact same exhausted target with the exact same options.
	var reuseID string
	for i := len(sp.st.Entries) - 1; i >= 0 && i >= len(sp.st.Entries)-6; i-- {
		prev := sp.st.Entries[i]
		if prev == nil || prev.Role != "collie" || prev.Tone != "quota-switch" {
			continue
		}
		if prev.Pick != nil || sp.st.Dismissed[prev.ID] {
			continue
		}
		if prev.Text == text && slices.Equal(prev.Options, optLabels) && now.Sub(prev.At) < 2*time.Minute {
			reuseID = prev.ID
			break
		}
	}
	if reuseID != "" {
		sp.mu.Unlock()
		return
	}

	var superseded []string
	var e *Entry
	if len(switchOpts) > 0 {
		e = sp.addEntryReplyLocked("collie", mainThread, text, routerName, "quota-switch", nil, optLabels, false)
		e.SwitchOptions = switchOpts
		superseded = sp.supersedeOpenSwitchCardsLocked(e.ID, now)
	} else {
		e = sp.addEntryLocked("event", mainThread, text, routerName, "error")
	}

	instant := sp.integrations != nil && sp.feishu != nil && sp.feishu.CanSendFallback()
	if instant && len(sp.notifyBuf) > 0 && sp.notifyBuf[len(sp.notifyBuf)-1].entryID == e.ID {
		sp.notifyBuf[len(sp.notifyBuf)-1].instantSent = true
	}
	seenURL := sp.seenURL
	eCopy := *e
	eCopy.Options = slices.Clone(e.Options)
	eCopy.SwitchOptions = slices.Clone(e.SwitchOptions)
	mgr := sp.integrations
	sp.mu.Unlock()

	if instant && mgr != nil {
		link := sp.resolveJumpLink(seenURL, "")
		go mgr.SendReply(context.Background(), &eCopy, link)
	}
	if mgr != nil && len(superseded) > 0 {
		for _, sid := range superseded {
			sid := sid
			go mgr.SyncResolved(context.Background(), sid, "已被更新的切换选项顶替", "")
		}
	}
	_ = primaryKind
	_ = primaryModel
}

// supersedeOpenSwitchCardsLocked marks older unresolved quota-switch cards as
// superseded by newEntryID so the chat stays tidy. Caller holds sp.mu.
func (sp *Super) supersedeOpenSwitchCardsLocked(newEntryID string, now time.Time) []string {
	var ids []string
	for _, prev := range sp.st.Entries {
		if prev == nil || prev.ID == newEntryID || prev.Role != "collie" || len(prev.SwitchOptions) == 0 {
			continue
		}
		if prev.Pick != nil && prev.Pick.State != PickStateReceded {
			continue
		}
		if sp.st.Dismissed[prev.ID] {
			continue
		}
		prev.Pick = &DecisionPick{State: PickStateSuperseded, By: newEntryID, At: now}
		sp.untrackPendingLocked(prev.ID)
		sp.persistEntryMutationLocked(prev)
		ids = append(ids, prev.ID)
	}
	if len(ids) > 0 {
		sp.changedLocked()
	}
	return ids
}

// resolveOpenSwitchCardsLocked collapses any open quota-switch cards when the
// user resolves the outage (via topbar, settings, auto-fallback, or recovery).
// Caller holds sp.mu.
func (sp *Super) resolveOpenSwitchCardsLocked(summary string, now time.Time) []string {
	var ids []string
	for _, prev := range sp.st.Entries {
		if prev == nil || prev.Role != "collie" || len(prev.SwitchOptions) == 0 {
			continue
		}
		if prev.Pick != nil && prev.Pick.State != PickStateReceded {
			continue
		}
		if sp.st.Dismissed[prev.ID] {
			continue
		}
		prev.Pick = &DecisionPick{State: "picked", Text: summary, At: now}
		sp.untrackPendingLocked(prev.ID)
		sp.persistEntryMutationLocked(prev)
		ids = append(ids, prev.ID)
	}
	if len(ids) > 0 {
		sp.changedLocked()
	}
	return ids
}

// ApplyQuotaSwitchRecovery executes one-click recovery from a quota-switch
// entry (invoked by POST /api/super/router/recover, Feishu card callback
// pick_opt, or legacy pick). It switches the router to the chosen option,
// re-queues any blocked turn triggers, marks the card resolved, and restarts
// the router immediately.
func (sp *Super) ApplyQuotaSwitchRecovery(ctx context.Context, entryID string, optIdx int) (*RouterSwitchOption, int, error) {
	if sp == nil {
		return nil, 0, errors.New("super not initialized")
	}
	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		return nil, 0, errors.New("entry_id is required")
	}

	sp.mu.Lock()
	entry := sp.findEntryLocked(entryID)
	if entry == nil || len(entry.SwitchOptions) == 0 {
		sp.mu.Unlock()
		return nil, 0, errors.New("quota switch options not found")
	}
	if optIdx < 0 || optIdx >= len(entry.SwitchOptions) {
		sp.mu.Unlock()
		return nil, 0, errors.New("invalid switch option index")
	}
	opt := entry.SwitchOptions[optIdx]
	alreadyResolved := entry.Pick != nil && entry.Pick.State != PickStateReceded
	sp.mu.Unlock()

	if alreadyResolved {
		return &opt, 0, nil
	}

	webKind := normalizeRouterWebKind(opt.Kind)
	if sp.s != nil {
		_, rwk, installed := sp.s.isRouterEngineInstalled(webKind)
		if !installed {
			return nil, 0, fmt.Errorf("engine %s is not installed on this machine", webKind)
		}
		webKind = rwk
	}

	now := time.Now()
	histRef := sp.archiveRouterSessionBeforeSwitch(ctx, "Collie · 切换模型前的会话（"+now.Format("01-02 15:04")+"）")
	_ = histRef

	sp.mu.Lock()
	// Re-check idempotency under lock against concurrent double-clicks.
	entry = sp.findEntryLocked(entryID)
	if entry == nil || len(entry.SwitchOptions) == 0 || optIdx >= len(entry.SwitchOptions) {
		sp.mu.Unlock()
		return nil, 0, errors.New("quota switch options not found")
	}
	if entry.Pick != nil && entry.Pick.State != PickStateReceded {
		sp.mu.Unlock()
		return &opt, 0, nil
	}

	prev := sp.st.Settings
	ns := prev
	ns.RouterKind = webKind
	model := strings.TrimSpace(opt.Model)
	if !modelNameRe.MatchString(model) {
		model = ""
	}
	effort := strings.TrimSpace(opt.Effort)
	if !modelNameRe.MatchString(effort) {
		effort = ""
	}
	ns.RouterModel = model
	if effort == "" {
		ns.RouterEffort = fallbackRouterEffort(webKind, model, prev.RouterEffort)
	} else {
		ns.RouterEffort = effectiveEffort(webKind, model, effort)
	}
	sp.st.Settings = ns
	sp.clearRouterFallbackLocked()
	sp.routerErr = nil
	sp.routerRetries = 0
	sp.cancelRouterRetryLocked()

	entry.Pick = &DecisionPick{State: "picked", Text: opt.Label, At: now}
	sp.untrackPendingLocked(entry.ID)
	sp.persistEntryMutationLocked(entry)
	otherResolved := sp.resolveOpenSwitchCardsLocked(opt.Label, now)
	allResolved := append([]string{entry.ID}, otherResolved...)

	blocked := slices.Clone(sp.routerBlockedTriggersLocked())
	if len(sp.routerTurnTriggers) > 0 {
		blocked = append(blocked, sp.routerTurnTriggers...)
	}
	requeued := sp.requeueTriggersForRouterLocked(blocked)
	sp.clearBlockedTriggersLocked()
	sp.changedLocked()
	mgr := sp.integrations
	sp.mu.Unlock()

	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("quota recovery writeRouterFiles: %v", err)
	}
	if err := sp.RestartRouter(ctx); err != nil {
		log.Printf("quota recovery restart: %v", err)
	}
	if mgr != nil {
		summary := "已切换：" + opt.Label
		for _, rid := range allResolved {
			rid := rid
			go mgr.SyncResolved(context.Background(), rid, summary, "")
		}
	}
	opt.Kind = webKind
	opt.Model = model
	opt.Effort = ns.RouterEffort
	return &opt, requeued, nil
}

// RestorePrimaryRouter clears any active temporary fallback override and
// switches the router back to the user's persisted primary engine & model.
func (sp *Super) RestorePrimaryRouter(ctx context.Context) (kind, model string, mode string, err error) {
	if sp == nil {
		return "", "", "", errors.New("super not initialized")
	}
	sp.mu.Lock()
	primaryKind := normalizeRouterWebKind(sp.st.Settings.RouterKind)
	primaryModel := strings.TrimSpace(sp.st.Settings.RouterModel)
	fb := sp.routerFallbackLocked()
	wasActive := fb != nil && fb.Active
	sp.mu.Unlock()

	if sp.s != nil {
		_, rwk, installed := sp.s.isRouterEngineInstalled(primaryKind)
		if !installed {
			return "", "", "", fmt.Errorf("primary engine %s is not installed on this machine", primaryKind)
		}
		primaryKind = rwk
	}

	if !wasActive {
		return primaryKind, primaryModel, "noop", nil
	}

	preflightErr := sp.handoverPreflight(ctx)
	switch {
	case errors.Is(preflightErr, ErrHandoverInProgress),
		errors.Is(preflightErr, ErrHandoverRouterBusy),
		errors.Is(preflightErr, ErrHandoverHubUpdating):
		return "", "", "", preflightErr
	}

	now := time.Now()
	sp.mu.Lock()
	sp.clearRouterFallbackLocked()
	sp.routerErr = nil
	sp.routerRetries = 0
	sp.cancelRouterRetryLocked()
	resolved := sp.resolveOpenSwitchCardsLocked("已切回主模型 "+sp.formatRouterTargetLabel(primaryKind, primaryModel), now)
	blocked := slices.Clone(sp.routerBlockedTriggersLocked())
	sp.requeueTriggersForRouterLocked(blocked)
	sp.clearBlockedTriggersLocked()
	sp.changedLocked()
	mgr := sp.integrations
	sp.mu.Unlock()

	go func() {
		if err := sp.writeRouterFiles(); err != nil {
			log.Printf("restore primary writeRouterFiles: %v", err)
		}
	}()
	if mgr != nil && len(resolved) > 0 {
		sum := "已切回主模型 " + sp.formatRouterTargetLabel(primaryKind, primaryModel)
		for _, rid := range resolved {
			rid := rid
			go mgr.SyncResolved(context.Background(), rid, sum, "")
		}
	}

	if errors.Is(preflightErr, ErrHandoverRouterDown) {
		if err := sp.RestartRouter(ctx); err != nil {
			log.Printf("restore primary restart: %v", err)
		}
		return primaryKind, primaryModel, "restart", nil
	}
	if _, err := sp.RequestHandover(ctx); err != nil {
		if errors.Is(err, ErrHandoverRouterDown) {
			_ = sp.RestartRouter(ctx)
			return primaryKind, primaryModel, "restart", nil
		}
		return primaryKind, primaryModel, "", err
	}
	return primaryKind, primaryModel, "handover", nil
}

// ------------------------------------------------ one-click candidate ranking

type rankedSwitchCandidate struct {
	opt          RouterSwitchOption
	sameEngine   bool
	baseKey      string
	remainingPct int // -1 = unknown, 0..100 = cached quota remaining
	score        int
	order        int
}

// buildQuotaSwitchOptions builds 2–3 ranked one-click switch choices from the
// local machine's available models and installed router engines:
//  1. Prefer same-engine models from a healthy, distinct quota pool (excluding
//     any exhausted model, same-base thinking variant, or shared exhausted pool).
//  2. Follow with other installed router-capable engines (skipping any already
//     exhausted target/pool, and evaluating multi-pool engines via their default
//     model sub-pool or max valid sub-pool remaining quota).
func (sp *Super) buildQuotaSwitchOptions(ctx context.Context, curKind, curModel string, exhaustedSet map[string]bool, rawErr string) []RouterSwitchOption {
	curKind = normalizeRouterWebKind(curKind)
	curModel = strings.TrimSpace(curModel)
	curCanon := canonicalQuotaPoolKind(curKind)
	now := time.Now()
	if sp != nil {
		now = sp.now()
	}

	var qSnap QuotaSnapshot
	hasQuota := false
	if sp != nil && sp.s != nil && sp.s.quota != nil {
		qSnap, hasQuota = sp.s.quota.CachedSnapshot()
	}

	defaultModelHint := func(canonKind string) string {
		m, _ := sp.cachedDefaultModelForKind(ctx, canonKind)
		if m == "" && canonKind == "agy" {
			return defaultAgyRouterModel
		}
		return m
	}
	exhaustedPools, exhaustedBases := deriveExhaustedQuotaSets(exhaustedSet, qSnap, hasQuota, defaultModelHint, now)

	// 1) Same-engine alternative models.
	sameCands := sp.rankSameEngineCandidates(ctx, curKind, curCanon, curModel, exhaustedSet, exhaustedPools, exhaustedBases, rawErr, qSnap, hasQuota, now)

	// 2) Other installed router engines.
	var otherCands []rankedSwitchCandidate
	if sp != nil && sp.s != nil {
		for idx, eng := range sp.s.installedRouterEngines() {
			ek := normalizeRouterWebKind(eng.Kind)
			if ek == "" || ek == curKind {
				continue
			}
			eCanon := canonicalQuotaPoolKind(ek)
			// Skip if default target for this engine was already exhausted.
			if exhaustedSet[routerTargetKey(ek, "")] {
				continue
			}
			defModel, defLabel := sp.cachedDefaultModelForKind(ctx, ek)
			if defModel != "" && exhaustedSet[routerTargetKey(ek, defModel)] {
				continue
			}
			if defBase := normalizeModelBaseKey(firstNonEmpty(defModel, defLabel)); defBase != "" && exhaustedBases[eCanon+"|"+defBase] {
				continue
			}
			poolKey, pct, _ := resolveModelQuotaPool(qSnap, hasQuota, eCanon, defModel, defLabel, now)
			if poolKey != "" && exhaustedPools[poolKey] {
				continue
			}
			if hasQuota && pct < 0 {
				// Multi-pool engine without a matched default sub-pool: use the
				// maximum valid remaining percentage across its sub-pools so an
				// unrelated 0% sub-pool does not hide an otherwise healthy engine.
				pct = maxActivePoolRemainingPct(qSnap, eCanon, now)
			}
			if pct == 0 {
				continue
			}
			lbl := strings.TrimSpace(eng.Label)
			if lbl == "" {
				lbl = sp.routerEngineDisplayLabel(ek)
			}
			score := 100 - idx*5
			if pct > 0 {
				score += 50 + pct/2
			}
			otherCands = append(otherCands, rankedSwitchCandidate{
				opt: RouterSwitchOption{
					Label: "切到 " + lbl,
					Kind:  ek,
					Model: "",
				},
				sameEngine:   false,
				remainingPct: pct,
				score:        score,
				order:        idx,
			})
		}
	}
	sort.SliceStable(otherCands, func(i, j int) bool {
		if otherCands[i].score != otherCands[j].score {
			return otherCands[i].score > otherCands[j].score
		}
		return otherCands[i].order < otherCands[j].order
	})

	// Assemble 2–3 balanced choices:
	// - Always put the best same-engine option first (if any).
	// - If other installed engines exist, include at least 1–2 of them for true
	//   provider diversity; fill remaining slots up to 3 from same-engine options.
	var picked []RouterSwitchOption
	seenKey := map[string]bool{}
	add := func(opt RouterSwitchOption) bool {
		k := routerTargetKey(opt.Kind, opt.Model)
		if seenKey[k] || exhaustedSet[k] {
			return false
		}
		seenKey[k] = true
		picked = append(picked, opt)
		return len(picked) >= quotaSwitchMaxOptions
	}

	if len(sameCands) > 0 && len(otherCands) > 0 {
		// Slot 1: best same-engine alternative.
		add(sameCands[0].opt)
		// If only 1 other engine exists and ≥2 same-engine options exist, put
		// the 2nd same-engine option before or alongside the other engine.
		if len(otherCands) >= 2 {
			// Best balance: 1 same-engine + 2 other installed engines (or if
			// same-engine #1 has strong remaining quota and #2 does too, still
			// give 1 same-engine + 2 other engines for max resilience).
			for _, oc := range otherCands {
				if add(oc.opt) {
					break
				}
			}
			for _, sc := range sameCands[1:] {
				if len(picked) >= quotaSwitchMaxOptions {
					break
				}
				add(sc.opt)
			}
		} else {
			// 1 other engine: pick up to 2 same-engine + 1 other engine.
			if len(sameCands) > 1 {
				add(sameCands[1].opt)
			}
			add(otherCands[0].opt)
		}
	} else if len(sameCands) > 0 {
		for _, sc := range sameCands {
			if add(sc.opt) {
				break
			}
		}
	} else {
		for _, oc := range otherCands {
			if add(oc.opt) {
				break
			}
		}
	}
	return picked
}

func (sp *Super) rankSameEngineCandidates(
	ctx context.Context,
	curKind, curCanon, curModel string,
	exhaustedSet, exhaustedPools, exhaustedBases map[string]bool,
	rawErr string,
	qSnap QuotaSnapshot,
	hasQuota bool,
	now time.Time,
) []rankedSwitchCandidate {
	info := sp.quickModelsForKind(ctx, curKind)
	errLow := strings.ToLower(rawErr)
	hintGemini := (strings.Contains(errLow, "gemini") && strings.Contains(errLow, "switch to")) || (curCanon == "agy" && strings.Contains(errLow, "third-party"))
	hintClaude := strings.Contains(errLow, "claude") && strings.Contains(errLow, "switch to")

	localPools := map[string]bool{}
	for k, v := range exhaustedPools {
		if v {
			localPools[k] = true
		}
	}
	localBases := map[string]bool{}
	for k, v := range exhaustedBases {
		if v {
			localBases[k] = true
		}
	}
	if curBase := normalizeModelBaseKey(curModel); curBase != "" {
		localBases[curCanon+"|"+curBase] = true
	}
	if curPool, _, _ := resolveModelQuotaPool(qSnap, hasQuota, curCanon, curModel, "", now); curPool != "" {
		localPools[curPool] = true
	}
	if exhaustedSet[routerTargetKey(curKind, "")] && info != nil && strings.TrimSpace(info.Default) != "" {
		if db := normalizeModelBaseKey(info.Default); db != "" {
			localBases[curCanon+"|"+db] = true
		}
		if dp, _, _ := resolveModelQuotaPool(qSnap, hasQuota, curCanon, info.Default, "", now); dp != "" {
			localPools[dp] = true
		}
	}

	var rawOut []rankedSwitchCandidate
	seen := map[string]bool{}
	consider := func(m ModelOpt, idx int) {
		id := strings.TrimSpace(m.ID)
		if id == "" || strings.EqualFold(id, curModel) {
			return
		}
		k := routerTargetKey(curKind, id)
		if seen[k] || exhaustedSet[k] {
			return
		}
		seen[k] = true

		baseKey := normalizeModelBaseKey(firstNonEmpty(id, m.Label))
		if baseKey != "" && localBases[curCanon+"|"+baseKey] {
			return
		}
		poolKey, pct, _ := resolveModelQuotaPool(qSnap, hasQuota, curCanon, id, m.Label, now)
		if poolKey != "" && localPools[poolKey] {
			return
		}
		if pct == 0 {
			return
		}
		score := 100 - idx*2
		if pct > 0 {
			score += 120 + pct
		}
		idLow := strings.ToLower(id + " " + m.Label)
		if hintGemini {
			if strings.Contains(idLow, "gemini") {
				score += 150
			} else if strings.Contains(idLow, "claude") || strings.Contains(idLow, "gpt") || strings.Contains(idLow, "opus") || strings.Contains(idLow, "sonnet") {
				score -= 80
			}
		}
		if hintClaude && strings.Contains(idLow, "claude") {
			score += 100
		}
		if info != nil && info.Default != "" && strings.EqualFold(id, info.Default) {
			score += 60
		}
		if curCanon == "agy" && strings.EqualFold(id, defaultAgyRouterModel) {
			score += 45
		}
		if curCanon == "claude" && (strings.Contains(idLow, "sonnet") || strings.Contains(idLow, "haiku")) {
			score += 35
		}
		if strings.Contains(idLow, "flash") || strings.Contains(idLow, "medium") || strings.Contains(idLow, "mini") {
			score += 15
		}
		disp := strings.TrimSpace(m.Label)
		if disp == "" {
			disp = id
		}
		rawOut = append(rawOut, rankedSwitchCandidate{
			opt: RouterSwitchOption{
				Label: "切到 " + disp,
				Kind:  curKind,
				Model: id,
			},
			sameEngine:   true,
			baseKey:      baseKey,
			remainingPct: pct,
			score:        score,
			order:        idx,
		})
	}

	if info != nil {
		for i, m := range info.Models {
			consider(m, i)
		}
		if info.Default != "" {
			consider(ModelOpt{ID: info.Default}, len(info.Models))
		}
	}

	// Sort before deduplicating by baseModel so the highest-ranked representative
	// (e.g. default/medium over high/xhigh) is always kept for each base model.
	sort.SliceStable(rawOut, func(i, j int) bool {
		if rawOut[i].score != rawOut[j].score {
			return rawOut[i].score > rawOut[j].score
		}
		return rawOut[i].order < rawOut[j].order
	})
	out := make([]rankedSwitchCandidate, 0, len(rawOut))
	seenBase := map[string]bool{}
	for _, cand := range rawOut {
		if cand.baseKey != "" {
			if seenBase[cand.baseKey] {
				continue
			}
			seenBase[cand.baseKey] = true
		}
		out = append(out, cand)
	}

	// If the router was pinned to a non-default model and the catalog yielded no
	// alternative, only offer switching to the engine's default model ("") when
	// that default model does not share an exhausted pool/base and is not 0%.
	if len(out) == 0 && curModel != "" && !exhaustedSet[routerTargetKey(curKind, "")] {
		defModel := ""
		defLabel := ""
		if info != nil && strings.TrimSpace(info.Default) != "" {
			defModel = strings.TrimSpace(info.Default)
			for _, m := range info.Models {
				if strings.EqualFold(strings.TrimSpace(m.ID), defModel) {
					defLabel = m.Label
					break
				}
			}
		} else if curCanon == "agy" {
			defModel = defaultAgyRouterModel
		}
		defBase := normalizeModelBaseKey(firstNonEmpty(defModel, defLabel))
		defPool, defPct, _ := resolveModelQuotaPool(qSnap, hasQuota, curCanon, defModel, defLabel, now)
		defExhausted := (defModel != "" && (strings.EqualFold(defModel, curModel) || exhaustedSet[routerTargetKey(curKind, defModel)])) ||
			(defBase != "" && localBases[curCanon+"|"+defBase]) ||
			(defPool != "" && localPools[defPool]) ||
			defPct == 0
		if !defExhausted {
			eng := sp.routerEngineDisplayLabel(curKind)
			out = append(out, rankedSwitchCandidate{
				opt: RouterSwitchOption{
					Label: "切到 " + eng + " 默认模型",
					Kind:  curKind,
					Model: "",
				},
				sameEngine:   true,
				baseKey:      defBase,
				remainingPct: defPct,
				score:        50,
				order:        0,
			})
		}
	}

	return out
}

func (sp *Super) cachedDefaultModelForKind(ctx context.Context, webKind string) (modelID, modelLabel string) {
	wk := normalizeRouterWebKind(webKind)
	canon := kinds[wk]
	var plugin *AgentPluginSpec
	if canon == "" {
		if sp != nil && sp.s != nil {
			plugin = sp.s.localStandalonePlugin(wk)
		}
		if plugin != nil {
			canon = plugin.ID
		} else {
			canon = wk
		}
	}
	var info *ModelInfo
	if sp != nil && sp.quotaModelProbe != nil {
		info = sp.quotaModelProbe(ctx, canon)
	} else if canon != "" {
		cacheKey := canon
		if plugin != nil {
			cacheKey = "plugin:" + plugin.fingerprint()
		}
		modelCache.Lock()
		info = modelCache.m[cacheKey].info
		modelCache.Unlock()
	}
	if info == nil {
		return "", ""
	}
	def := strings.TrimSpace(info.Default)
	if def == "" {
		return "", ""
	}
	for _, m := range info.Models {
		if strings.EqualFold(strings.TrimSpace(m.ID), def) {
			return def, strings.TrimSpace(m.Label)
		}
	}
	return def, ""
}

func (sp *Super) quickModelsForKind(ctx context.Context, webKind string) *ModelInfo {
	wk := normalizeRouterWebKind(webKind)
	canon := kinds[wk]
	var plugin *AgentPluginSpec
	if canon == "" {
		if sp != nil && sp.s != nil {
			plugin = sp.s.localStandalonePlugin(wk)
		}
		if plugin != nil {
			canon = plugin.ID
		} else {
			canon = wk
		}
	}
	if sp != nil && sp.quotaModelProbe != nil {
		return sp.quotaModelProbe(ctx, canon)
	}
	if sp == nil || sp.s == nil || canon == "" {
		return nil
	}
	cacheKey := canon
	if plugin != nil {
		cacheKey = "plugin:" + plugin.fingerprint()
	}
	modelCache.Lock()
	mk := modelCache.m[cacheKey]
	modelCache.Unlock()
	// Fork: a claude-sg static fallback list is only trusted within its short
	// TTL so a later real probe can replace it.
	if mk.info != nil && len(mk.info.Models) > 0 && (!mk.fallback || mk.fresh()) {
		return mk.info
	}
	pctx, cancel := context.WithTimeout(ctx, quotaModelProbeTimeout)
	defer cancel()
	info, fallback := sp.s.probeModels(pctx, canon, plugin)
	if info != nil && len(info.Models) > 0 {
		modelCache.Lock()
		modelCache.m[cacheKey] = modelMark{at: time.Now(), info: info, fallback: fallback}
		modelCache.Unlock()
	}
	return info
}
