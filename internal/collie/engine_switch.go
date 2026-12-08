package collie

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
)

// routerEngineWebKinds are the web-facing RouterKind values that can run as
// the Collie router: the three native Router-capable agents plus Cursor via
// the built-in ACP bridge (`collie _bridge cursor`). Other bridge kinds
// (doubao/pi/omp) remain worker-only and are rejected as RouterKind.
var routerEngineWebKinds = []string{"claude", "codex", "antigravity", "cursor"}

// isRouterKind reports whether a canonical herdr kind is allowed to run as
// the Collie router.
func isRouterKind(canon string) bool {
	for _, webKind := range routerEngineWebKinds {
		if kinds[webKind] == canon {
			return true
		}
	}
	return false
}

// RouterEngineView is one installed, Router-capable engine offered by the
// Plan B header switcher. Kind is the web Settings.RouterKind value
// ("antigravity" maps to the herdr canonical kind "agy").
type RouterEngineView struct {
	Kind            string `json:"kind"`
	Label           string `json:"label"`
	Bin             string `json:"bin,omitempty"`
	Installed       bool   `json:"installed"`
	OverrideCommand string `json:"override_command,omitempty"`
	Custom          bool   `json:"custom,omitempty"`
	Plugin          bool   `json:"plugin,omitempty"`
	Protocol        string `json:"protocol,omitempty"`
}

// routerEngineViews detects the Router-capable engines through `lookup`
// (binary name -> resolved path, "" when missing). Production binds lookup to
// findBin against the server home; tests inject a deterministic map.
func routerEngineViews(lookup func(binName string) string) []RouterEngineView {
	views := make([]RouterEngineView, 0, len(routerEngineWebKinds))
	for _, webKind := range routerEngineWebKinds {
		canon := kinds[webKind]
		bin := ""
		if lookup != nil {
			bin = strings.TrimSpace(lookup(binForKind(canon)))
		}
		views = append(views, RouterEngineView{
			Kind:      webKind,
			Label:     agentNames[canon],
			Bin:       bin,
			Installed: bin != "",
		})
	}
	return views
}

// engineBinLookup returns the configured/test-injected binary lookup.
func (s *Server) engineBinLookup() func(string) string {
	if s.engineLookup != nil {
		return s.engineLookup
	}
	return func(name string) string { return findBin(name, s.home) }
}

// engineCmdLookup resolves a configured override or plugin command using the
// test-injected engineLookup when present, otherwise resolvePluginCommand.
func (s *Server) engineCmdLookup(cmd string) string {
	if s.engineLookup != nil {
		return strings.TrimSpace(s.engineLookup(cmd))
	}
	return resolvePluginCommand(cmd, s.home)
}

// installedRouterEngines returns all Router-capable engines installed on this
// machine (built-in router engines plus installed local standalone plugins),
// in fixed UI order.
func (s *Server) installedRouterEngines() []RouterEngineView {
	views := routerEngineViews(s.engineBinLookup())
	for i := range views {
		canon := kinds[views[i].Kind]
		if isBridgeKind(canon) {
			continue
		}
		if ov, _, ok := s.effectiveEngineOverride(canon); ok && strings.TrimSpace(ov.Command) != "" {
			bin := s.engineCmdLookup(ov.Command)
			views[i].OverrideCommand = ov.Command
			views[i].Custom = true
			views[i].Bin = bin
			views[i].Installed = bin != ""
		}
	}
	for _, p := range s.localAgentPlugins().Plugins {
		if p.BuiltinOverride {
			continue
		}
		bin := s.engineCmdLookup(p.Command)
		if bin == "" {
			continue
		}
		views = append(views, RouterEngineView{
			Kind:      p.ID,
			Label:     p.Label,
			Bin:       bin,
			Installed: true,
			Plugin:    true,
			Protocol:  p.Protocol,
		})
	}
	return slices.DeleteFunc(views, func(v RouterEngineView) bool { return !v.Installed })
}

// isRouterEngineInstalled validates that webKind is a Router-capable engine
// (built-in or local standalone plugin) and is currently installed on this
// machine, returning its canonical kind and normalized web kind.
func (s *Server) isRouterEngineInstalled(webKind string) (canon, resolvedWebKind string, installed bool) {
	wk := normalizeRouterWebKind(webKind)
	c, ok := kinds[wk]
	var plugin *AgentPluginSpec
	if !ok || !slices.Contains(routerEngineWebKinds, wk) {
		plugin = s.localStandalonePlugin(wk)
		if plugin == nil {
			return "", "", false
		}
		wk = plugin.ID
		c = plugin.ID
	}
	var resolvedBin string
	switch {
	case plugin != nil:
		resolvedBin = s.engineCmdLookup(plugin.Command)
	case !isBridgeKind(c):
		if ov, _, hasOv := s.effectiveEngineOverride(c); hasOv && strings.TrimSpace(ov.Command) != "" {
			resolvedBin = s.engineCmdLookup(ov.Command)
		} else {
			resolvedBin = s.engineBinLookup()(binForKind(c))
		}
	default:
		resolvedBin = s.engineBinLookup()(binForKind(c))
	}
	if resolvedBin == "" {
		return c, wk, false
	}
	return c, wk, true
}

// superRouterEngines reports the Router-capable engines actually installed on
// this machine (built-in router engines plus installed local standalone plugins),
// in fixed UI order, plus the currently persisted RouterKind.
func (s *Server) superRouterEngines(w http.ResponseWriter, r *http.Request) {
	current := s.sup.effectiveRouterKind()
	installed := s.installedRouterEngines()
	writeJSON(w, http.StatusOK, map[string]any{
		"engines": installed,
		"current": current,
	})
}

type switchRouterEngineRequest struct {
	Kind           string `json:"kind"`
	Model          string `json:"model"`
	Effort         string `json:"effort"`
	EffortExplicit bool   `json:"effort_explicit,omitempty"`
	Confirm        bool   `json:"confirm"`
	Force          bool   `json:"force,omitempty"`
}

// superSwitchRouterEngine persists a cross-engine router choice and then
// hands memory over to the old session (RequestHandover -> finishHandover ->
// RestartRouter boots the new engine) or restarts directly when no router is
// live (or when force:true explicitly bypasses ErrHandoverRouterBusy). The
// client must preview the target catalog and send confirm:true; busy/in-flight
// guards are preflighted before any settings mutation so a rejected switch
// leaves the persisted configuration untouched. ErrHandoverInProgress and
// ErrHandoverHubUpdating are always enforced even when force:true.
func (s *Server) superSwitchRouterEngine(w http.ResponseWriter, r *http.Request) {
	var body switchRouterEngineRequest
	if !decode(w, r, &body) {
		return
	}
	webKind := strings.TrimSpace(body.Kind)
	canon, ok := kinds[webKind]
	var plugin *AgentPluginSpec
	if !ok || !slices.Contains(routerEngineWebKinds, webKind) {
		plugin = s.localStandalonePlugin(webKind)
		if plugin == nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": "unsupported router engine", "code": "invalid_engine",
			})
			return
		}
		webKind = plugin.ID
		canon = plugin.ID
	}
	if !body.Confirm {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "engine switch requires explicit confirmation", "code": "confirm_required",
		})
		return
	}
	var resolvedBin string
	switch {
	case plugin != nil:
		resolvedBin = s.engineCmdLookup(plugin.Command)
	case !isBridgeKind(canon):
		if ov, _, hasOv := s.effectiveEngineOverride(canon); hasOv && strings.TrimSpace(ov.Command) != "" {
			resolvedBin = s.engineCmdLookup(ov.Command)
		} else {
			resolvedBin = s.engineBinLookup()(binForKind(canon))
		}
	default:
		resolvedBin = s.engineBinLookup()(binForKind(canon))
	}
	if resolvedBin == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "that engine is not installed on this machine", "code": "engine_not_installed",
		})
		return
	}

	sp := s.sup
	ctx := r.Context()
	preflightErr := sp.handoverPreflight(ctx)
	switch {
	case errors.Is(preflightErr, ErrHandoverInProgress), errors.Is(preflightErr, ErrHandoverHubUpdating):
		writeHandoverError(w, preflightErr)
		return
	case errors.Is(preflightErr, ErrHandoverRouterBusy):
		if !body.Force {
			writeHandoverError(w, preflightErr)
			return
		}
		// ErrHandoverRouterDown, nil, and (ErrHandoverRouterBusy with Force)
		// are all switchable: down or forced-busy -> direct restart with the
		// new engine; idle/done -> memory handover first.
	}

	res := sp.applyRouterEngineSwitchWithOptions(webKind, body.Model, body.Effort, body.EffortExplicit, plugin, time.Now())
	if res.integrations != nil && len(res.resolvedSwitchIDs) > 0 {
		sum := "已切至 " + sp.formatRouterTargetLabel(webKind, res.model)
		for _, rid := range res.resolvedSwitchIDs {
			rid := rid
			go res.integrations.SyncResolved(context.Background(), rid, sum, "")
		}
	}

	// ROUTER.md quotes settings; rewrite for the new engine.
	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router files: %v", err)
	}

	resp := map[string]any{
		"ok":       true,
		"settings": res.settings,
		"kind":     webKind,
		"current":  webKind,
	}
	forceBusy := body.Force && errors.Is(preflightErr, ErrHandoverRouterBusy)
	sameKind := res.prevKind == webKind
	if sameKind && !res.wasFallback && !forceBusy {
		resp["switched"] = false
		resp["mode"] = "model"
		writeJSON(w, http.StatusOK, resp)
		return
	}
	resp["switched"] = true
	if errors.Is(preflightErr, ErrHandoverRouterDown) || forceBusy || res.wasQuotaErr || res.wasAuthErr || res.wasRegionErr {
		// No live router to flush memory from (or caller explicitly forced past
		// a busy/stuck router, or current router just hit quota exhaustion, CLI
		// auth failure, or region restriction and cannot run an LLM handover
		// turn): archive/flush deterministically and relaunch directly with the
		// persisted new engine.
		if res.wasQuotaErr {
			sp.archiveRouterSessionBeforeSwitch(ctx, "Collie · 切换模型前的会话（"+time.Now().Format("01-02 15:04")+"）")
		}
		if err := sp.RestartRouter(ctx); err != nil {
			log.Printf("engine switch restart: %v", err)
		}
		resp["mode"] = "restart"
		writeJSON(w, http.StatusAccepted, resp)
		return
	}
	pct, err := sp.RequestHandover(ctx)
	if err != nil {
		if body.Force && errors.Is(err, ErrHandoverRouterBusy) {
			if err := sp.RestartRouter(ctx); err != nil {
				log.Printf("engine switch restart: %v", err)
			}
			resp["mode"] = "restart"
			writeJSON(w, http.StatusAccepted, resp)
			return
		}
		// A race with a turn starting between preflight and prompt delivery:
		// the new settings are persisted; surface the guard so the UI can
		// offer a retry without losing the chosen engine.
		writeHandoverError(w, err)
		return
	}
	resp["mode"] = "handover"
	resp["pct"] = pct
	writeJSON(w, http.StatusAccepted, resp)
}

type routerEngineSwitchResult struct {
	prevKind          string
	model             string
	wasFallback       bool
	wasQuotaErr       bool
	wasAuthErr        bool
	wasRegionErr      bool
	resolvedSwitchIDs []string
	integrations      *IntegrationManager
	settings          Settings
}

func (sp *Super) applyRouterEngineSwitch(webKind, rawModel, rawEffort string, now time.Time) routerEngineSwitchResult {
	return sp.applyRouterEngineSwitchWithOptions(webKind, rawModel, rawEffort, false, nil, now)
}

func (sp *Super) applyRouterEngineSwitchWithOptions(webKind, rawModel, rawEffort string, effortExplicit bool, plugin *AgentPluginSpec, now time.Time) routerEngineSwitchResult {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	prev := sp.st.Settings
	effPrev := sp.effectiveRouterSettingsLocked()
	curKind := effPrev.RouterKind
	wasFallback := sp.clearRouterFallbackLocked()
	ns := prev // scalar-only mutation below; slices/maps are never touched
	ns.RouterKind = webKind
	model := strings.TrimSpace(rawModel)
	if !modelNameRe.MatchString(model) {
		model = ""
	}
	rawEffortTrim := strings.TrimSpace(rawEffort)
	explicitDefault := strings.EqualFold(rawEffortTrim, "default")
	effort := rawEffortTrim
	if explicitDefault || !modelNameRe.MatchString(effort) {
		effort = ""
	}
	ns.RouterModel = model
	switch {
	case plugin != nil && !plugin.supportsEffort():
		ns.RouterEffort = ""
	case effortExplicit && effort == "", explicitDefault:
		ns.RouterEffort = ""
	case effort == "":
		if plugin != nil && len(plugin.Efforts) > 0 {
			ns.RouterEffort = alignEffortToChoices(plugin.Efforts, prev.RouterEffort)
		} else {
			ns.RouterEffort = fallbackRouterEffort(webKind, model, prev.RouterEffort)
		}
	default:
		ns.RouterEffort = effectiveEffort(webKind, model, effort)
	}
	// Keep the launch-snapshot bookkeeping in sync with superSaveSettings so
	// router.pending is accurate for a pre-upgrade running router.
	if sp.routerLaunchLocked() == nil && !routerLaunchEqual(routerLaunchOf(effPrev), routerLaunchOf(ns)) {
		prevLaunch := routerLaunchOf(effPrev)
		if run := sp.routerRunLocked(); run != nil {
			prevLaunch.Model, prevLaunch.Effort = run[0], run[1]
		}
		sp.setRouterLaunch(prevLaunch)
	}
	sp.st.Settings = ns
	// A confirmed engine choice is a recovery action: clear the Style A fail
	// state immediately so the next SSE snapshot carries router.error:null
	// while the new engine launches, resolve any open quota-switch cards, and
	// re-queue any triggers stalled on the exhausted model.
	wasQuotaErr := sp.routerErr != nil && sp.routerErr.Code == "quota"
	wasAuthErr := sp.routerErr != nil && sp.routerErr.Code == "auth"
	wasRegionErr := sp.routerErr != nil && sp.routerErr.Code == "region"
	sp.routerErr = nil
	sp.routerRetries = 0
	sp.cancelRouterRetryLocked()
	resolvedSwitchIDs := sp.resolveOpenSwitchCardsLocked("已切至 "+sp.formatRouterTargetLabel(webKind, model), now)
	if blocked := slices.Clone(sp.routerBlockedTriggersLocked()); len(blocked) > 0 {
		sp.requeueTriggersForRouterLocked(blocked)
		sp.clearBlockedTriggersLocked()
	}
	respSettings := sp.st.Settings
	respSettings.RouterArgs = slices.Clone(respSettings.RouterArgs)
	respSettings.EngineOverrides = cloneEngineOverrides(respSettings.EngineOverrides)
	respSettings.MorningBrief, respSettings.WeeklyReview, respSettings.StaleFollow, respSettings.ProactiveCheckin = respSettings.effectiveRoutines()
	sp.changedLocked()
	return routerEngineSwitchResult{
		prevKind:          curKind,
		model:             model,
		wasFallback:       wasFallback,
		wasQuotaErr:       wasQuotaErr,
		wasAuthErr:        wasAuthErr,
		wasRegionErr:      wasRegionErr,
		resolvedSwitchIDs: resolvedSwitchIDs,
		integrations:      sp.integrations,
		settings:          respSettings,
	}
}

// handoverPreflight runs the same state guards as RequestHandover without
// delivering the memory-flush prompt, so a caller can decide whether a
// handover can start before mutating persisted settings.
func (sp *Super) handoverPreflight(ctx context.Context) error {
	live, _ := sp.liveAgents(ctx)
	a, alive := live[routerName]
	sp.mu.Lock()
	switch {
	case sp.handover != nil, sp.dream != nil:
		sp.mu.Unlock()
		return ErrHandoverInProgress
	case sp.isHubUpdatingLocked():
		sp.mu.Unlock()
		return ErrHandoverHubUpdating
	}
	sp.mu.Unlock()
	if !alive || isRouterDeadStatus(a.Status) {
		return ErrHandoverRouterDown
	}
	if a.Status != "idle" && a.Status != "done" {
		return ErrHandoverRouterBusy
	}
	return nil
}

// writeHandoverError maps RequestHandover sentinel errors to the shared
// 409/503/502 contract used by /api/super/handover and the engine switch.
func writeHandoverError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrHandoverInProgress), errors.Is(err, ErrHandoverRouterBusy):
		code := "handover_in_progress"
		if errors.Is(err, ErrHandoverRouterBusy) {
			code = "router_busy"
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": code})
	case errors.Is(err, ErrHandoverHubUpdating), errors.Is(err, ErrHandoverRouterDown):
		code := "hub_updating"
		if errors.Is(err, ErrHandoverRouterDown) {
			code = "router_down"
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": code})
	default:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "handover_failed"})
	}
}
