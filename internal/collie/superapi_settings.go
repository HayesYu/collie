package collie

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

// Hub settings, routing policies, and Lark CLI readiness endpoints.

func (s *Server) superSettings(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	sp.mu.Lock()
	st := sp.settingsSnapshotLocked()
	pol := clonePolicies(sp.st.Policies)
	sp.mu.Unlock()
	writeJSONETag(w, r, map[string]any{
		"settings": st, "policies": pol,
		"hook_key": s.hookKey(), "router_dir": sp.routerDir(), "bin": sp.bin,
	})
}

// superLark says whom the hub's lark-cli would write to.
func (s *Server) superLark(w http.ResponseWriter, r *http.Request) {
	_, _, who, problem := lark.get(r.URL.Query().Has("fresh"))
	writeJSON(w, 200, map[string]any{"ready": problem == "", "who": who, "problem": problem})
}

func (s *Server) superSaveSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Settings                *Settings `json:"settings"`
		Policies                []Policy  `json:"policies"`
		ClearFallback           bool      `json:"clear_fallback,omitempty"`
		AutoUpdate              *bool     `json:"auto_update,omitempty"`
		DelegateDecisionEnabled *bool     `json:"delegate_decision_enabled,omitempty"`
		DelegateDecisionLabel   *string   `json:"delegate_decision_label,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	var normalizedDelegateLabel *string
	if body.DelegateDecisionLabel != nil {
		lbl, err := NormalizeDelegateDecisionLabel(*body.DelegateDecisionLabel)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "delegate_decision_label_invalid",
				"code":    "delegate_decision_label_invalid",
				"message": err.Error(),
				"max":     MaxDelegateDecisionLabelRunes,
			})
			return
		}
		normalizedDelegateLabel = newString(lbl)
	} else if body.Settings != nil && body.Settings.DelegateDecisionLabel != nil {
		lbl, err := NormalizeDelegateDecisionLabel(*body.Settings.DelegateDecisionLabel)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "delegate_decision_label_invalid",
				"code":    "delegate_decision_label_invalid",
				"message": err.Error(),
				"max":     MaxDelegateDecisionLabelRunes,
			})
			return
		}
		normalizedDelegateLabel = newString(lbl)
	}
	sp := s.sup
	if body.Settings != nil {
		wantDefaultWeb := strings.ToLower(strings.TrimSpace(body.Settings.DefaultWebPlugin))
		body.Settings.DefaultWebPlugin = wantDefaultWeb
		if wantDefaultWeb != "" {
			if err := validateLocalPluginID(wantDefaultWeb); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error": "invalid default_web_plugin: " + err.Error(),
					"code":  "invalid_default_web_plugin",
				})
				return
			}
			if wantDefaultWeb != sp.defaultWebPlugin() && sp.plugins != nil {
				if err := sp.plugins.ValidateDefaultWebPlugin(wantDefaultWeb); err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{
						"error": err.Error(),
						"code":  "invalid_default_web_plugin",
					})
					return
				}
			}
		}
	}
	var resolvedSwitchIDs []string
	var resolvedSwitchSummary string
	var syncMgr *IntegrationManager
	var wakeRouter bool
	var autoUpdateDisabled bool
	var autoUpdateEnabledNow bool
	sp.mu.Lock()
	prevAutoUpdate := sp.st.Settings.autoUpdateEnabled()
	if body.Settings != nil {
		prev := sp.st.Settings
		effPrev := sp.effectiveRouterSettingsLocked()
		ns := *body.Settings
		if body.AutoUpdate != nil {
			ns.AutoUpdate = newBool(*body.AutoUpdate)
		} else if ns.AutoUpdate == nil {
			ns.AutoUpdate = newBool(prev.autoUpdateEnabled())
		} else {
			ns.AutoUpdate = newBool(*ns.AutoUpdate)
		}
		if body.DelegateDecisionEnabled != nil {
			ns.DelegateDecisionEnabled = newBool(*body.DelegateDecisionEnabled)
		} else if ns.DelegateDecisionEnabled == nil {
			ns.DelegateDecisionEnabled = newBool(prev.delegateDecisionEnabled())
		} else {
			ns.DelegateDecisionEnabled = newBool(*ns.DelegateDecisionEnabled)
		}
		if normalizedDelegateLabel != nil {
			ns.DelegateDecisionLabel = newString(*normalizedDelegateLabel)
		} else {
			ns.DelegateDecisionLabel = newString(prev.delegateDecisionLabel())
		}
		ov, ovErr := normalizeAndValidateEngineOverrides(ns.EngineOverrides)
		if ovErr != nil {
			sp.mu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": ovErr.Error(),
				"code":  "invalid_engine_override",
			})
			return
		}
		ns.EngineOverrides = ov
		ns.RouterKind = normalizeRouterWebKind(ns.RouterKind)
		if canon, ok := kinds[ns.RouterKind]; !ok || !isRouterKind(canon) {
			if p := s.localStandalonePlugin(ns.RouterKind); p != nil {
				ns.RouterKind = p.ID
			} else {
				ns.RouterKind = sp.st.Settings.RouterKind
			}
		}
		ns.RouterFallbackKind = normalizeRouterWebKind(ns.RouterFallbackKind)
		if ns.RouterFallbackKind != "" {
			if canon, ok := kinds[ns.RouterFallbackKind]; !ok || !isRouterKind(canon) {
				if p := s.localStandalonePlugin(ns.RouterFallbackKind); p != nil {
					ns.RouterFallbackKind = p.ID
				} else {
					ns.RouterFallbackKind = ""
				}
			}
		}
		if _, ok := kinds[ns.WorkerKind]; !ok {
			wk := strings.ToLower(strings.TrimSpace(ns.WorkerKind))
			if p := s.localStandalonePlugin(wk); p != nil {
				ns.WorkerKind = p.ID
			} else if ns.WorkerMachine != "" && pluginIDRe.MatchString(wk) && !pluginReservedID[wk] {
				ns.WorkerKind = wk
			} else {
				ns.WorkerKind = sp.st.Settings.WorkerKind
			}
		}
		if ns.NotifyLevel != "normal" {
			ns.NotifyLevel = "quiet"
		}
		for _, p := range []*string{&ns.RouterModel, &ns.RouterEffort, &ns.RouterFallbackModel, &ns.WorkerModel, &ns.WorkerEffort} {
			if *p = strings.TrimSpace(*p); !modelNameRe.MatchString(*p) {
				*p = ""
			}
		}
		if ns.RouterFallbackKind == "" {
			ns.RouterFallbackModel = ""
		}
		ns.RouterEffort = effectiveEffort(ns.RouterKind, ns.RouterModel, ns.RouterEffort)
		ns.WorkerEffort = effectiveEffort(ns.WorkerKind, ns.WorkerModel, ns.WorkerEffort)
		ns.migrateReply()
		if ns.DreamAt != "off" {
			var h, m int
			if _, err := fmt.Sscanf(ns.DreamAt, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
				ns.DreamAt = ""
			} else {
				ns.DreamAt = fmt.Sprintf("%02d:%02d", h, m)
			}
		}
		ns.normalizeRoutines(prev)
		if ns.RotatePct > 95 || (ns.RotatePct > 0 && ns.RotatePct < 20) {
			ns.RotatePct = 0
		} else if ns.RotatePct < 0 {
			ns.RotatePct = -1
		}
		if ns.WorkerIdleGCMinutes < 0 {
			ns.WorkerIdleGCMinutes = -1
		}
		if ns.WorkerMaxLivePerMachine < 0 {
			ns.WorkerMaxLivePerMachine = -1
		}
		ns.WorkerMachine = s.machineByName(ns.WorkerMachine)
		if ns.WorkerMachine == "" {
			// Paths on other computers are resolved there, against their home.
			ns.WorkerCwd = s.expand(ns.WorkerCwd)
		} else if ns.WorkerCwd == "" {
			ns.WorkerCwd = "~"
		}
		routerPrimaryChanged := ns.RouterKind != prev.RouterKind || ns.RouterModel != prev.RouterModel || ns.RouterEffort != prev.RouterEffort
		if ns.RouterKind != prev.RouterKind {
			sp.pendingEngineSwitch = nil
		}
		if routerPrimaryChanged || body.ClearFallback {
			sp.clearRouterFallbackLocked()
			sp.routerErr = nil
			sp.routerLaunchAt = time.Time{}
			sp.routerRetries = 0
			sp.cancelRouterRetryLocked()
			resolvedSwitchSummary = "已切至 " + sp.formatRouterTargetLabel(ns.RouterKind, ns.RouterModel)
			resolvedSwitchIDs = sp.resolveOpenSwitchCardsLocked(resolvedSwitchSummary, time.Now())
			syncMgr = sp.integrations
		}
		// If a pre-upgrade router is already running without a saved router_launch
		// snapshot, remember the settings it was running with so changes to
		// router_args or ask_permissions also surface router.pending accurately.
		effNext := ns
		if fb := sp.routerFallbackLocked(); fb != nil && fb.Active && strings.TrimSpace(fb.ToKind) != "" {
			effNext.RouterKind = fb.ToKind
			effNext.RouterModel = fb.ToModel
			effNext.RouterEffort = fallbackRouterEffort(fb.ToKind, fb.ToModel, ns.RouterEffort)
		}
		if !routerLaunchEqual(routerLaunchOf(effPrev), routerLaunchOf(effNext)) {
			sp.pendingHandoverRetryAfter = time.Time{}
			wakeRouter = true
			if sp.routerLaunchLocked() == nil {
				prevLaunch := routerLaunchOf(effPrev)
				if run := sp.routerRunLocked(); run != nil {
					prevLaunch.Model, prevLaunch.Effort = run[0], run[1]
				}
				sp.setRouterLaunch(prevLaunch)
			}
		}
		if prev.Paused && !ns.Paused {
			wakeRouter = true
		}
		sp.st.Settings = ns
	} else {
		if body.AutoUpdate != nil {
			sp.st.Settings.AutoUpdate = newBool(*body.AutoUpdate)
		}
		if body.DelegateDecisionEnabled != nil {
			sp.st.Settings.DelegateDecisionEnabled = newBool(*body.DelegateDecisionEnabled)
		}
		if normalizedDelegateLabel != nil {
			sp.st.Settings.DelegateDecisionLabel = newString(*normalizedDelegateLabel)
		}
	}
	nextAutoUpdate := sp.st.Settings.autoUpdateEnabled()
	if prevAutoUpdate && !nextAutoUpdate {
		autoUpdateDisabled = true
	} else if !prevAutoUpdate && nextAutoUpdate {
		autoUpdateEnabledNow = true
		sp.resetAutoUpdateBackoffLocked()
	}
	if body.Policies != nil {
		valid := []Policy{}
		for _, p := range body.Policies {
			if p.Source != "" && (p.Action == "respond" || p.Action == "candidate" || p.Action == "ignore") {
				valid = append(valid, p)
			}
		}
		sp.st.Policies = valid
	}
	sp.changedLocked()
	respSettings := sp.settingsSnapshotLocked()
	policies := clonePolicies(sp.st.Policies)
	sp.mu.Unlock()
	if body.Settings != nil {
		// ROUTER.md quotes some settings (reply length, where workers go).
		if err := sp.writeRouterFiles(); err != nil {
			log.Printf("router files: %v", err)
		}
	}
	if wakeRouter {
		sp.wakeRouterLoop()
	}
	if autoUpdateDisabled {
		sp.cancelPendingUpdate(true, false)
	} else if autoUpdateEnabledNow {
		sp.wakeAutoUpdate()
	}
	if syncMgr != nil && len(resolvedSwitchIDs) > 0 {
		for _, rid := range resolvedSwitchIDs {
			rid := rid
			go syncMgr.SyncResolved(context.Background(), rid, resolvedSwitchSummary, "")
		}
	}
	writeJSON(w, 200, map[string]any{"settings": respSettings, "policies": policies})
}
