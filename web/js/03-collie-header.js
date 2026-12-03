  // ───────────────────────────── Collie (super-agent) view
  let superSig = "";
  let chpOptimisticHandover = false, chpOptimisticTimer = 0;
  let chpPendingModelName = "";
  function chpStartOptimisticHandover() {
    chpOptimisticHandover = true;
    if (chpOptimisticTimer) clearTimeout(chpOptimisticTimer);
    // Safety net: never leave the header or pending bar stuck in handover state
    // if the snapshot/SSE transition is missed (the real r.handover clears it sooner).
    chpOptimisticTimer = setTimeout(() => {
      chpOptimisticHandover = false;
      chpOptimisticTimer = 0;
      chpSig = "";
      chpPopSig = "";
      renderCollieHead();
      renderRouterPendingBars();
    }, 15000);
  }
  function chpClearOptimisticHandover() {
    if (chpOptimisticTimer) { clearTimeout(chpOptimisticTimer); chpOptimisticTimer = 0; }
    chpOptimisticHandover = false;
  }
  // Which model Collie itself runs with, next to its status.
  function isRouterBusy(r = sup.router) {
    if (!r) return false;
    return ["working", "starting", "dreaming", "blocked"].includes(r.status) || !!r.handover || !!r.dreaming;
  }
  function renderRouterPendingBars(onBeforeCollieMutate) {
    const r = sup.router || {};
    const show = !!(r.alive && r.pending);
    if (!show) chpPendingModelName = "";
    const handoverActive = !!(r.handover || chpOptimisticHandover);
    const busy = isRouterBusy(r);
    let text = "";
    if (show) {
      if (handoverActive) {
        text = tx("collie.pendingRouterHandover", "正在交接记忆，完成后自动重启应用新设置…");
      } else if (chpPendingModelName) {
        text = busy
          ? tx("collie.pendingRouterModelBusy", "已切换模型为 {name}（当前正在忙碌，回复结束后可交接重启）", { name: chpPendingModelName })
          : tx("collie.pendingRouterModelIdle", "已切换模型为 {name} · 交接记忆并重启后生效", { name: chpPendingModelName });
      } else {
        text = busy
          ? tx("collie.pendingRouterBusy", "Collie 启动设置已更新（当前正在忙碌，回复结束后可交接重启）")
          : tx("collie.pendingRouterIdle", "Collie 启动设置已更新 · 交接记忆并重启后生效");
      }
    }
    const dotCls = handoverActive ? "working" : "blocked";
    const btnHtml = handoverActive
      ? `<button type="button" class="rp-btn" data-act="router-restart-apply" disabled aria-busy="true">${esc(tx("collie.handover", "正在交接记忆…"))}</button>`
      : `<button type="button" class="rp-btn" data-act="router-restart-apply">${esc(tx("collie.pendingRouterApply", "交接并重启生效"))}</button>`;
    const html = show ? `<span class="dot ${dotCls}" aria-hidden="true"></span><span class="rp-text" title="${esc(text)}">${esc(text)}</span>${btnHtml}` : "";
    const colBar = $("#collie-pending-bar");
    const setBar = $("#settings-pending-bar");
    const peerReqBar = $("#peer-req-bar");
    const pin = Number(sup.peers_summary?.pending_incoming) || 0;
    const peerText = pin > 0 ? tx("collie.peerReqBar", "收到 {n} 条狗友申请，通过后即可双向协作", { n: pin }) : "";
    const pHtml = pin > 0
      ? `<span class="dot blocked" aria-hidden="true"></span><span class="rp-text" title="${esc(peerText)}">${esc(peerText)}</span><button type="button" class="rp-btn" data-peer-open="list">${esc(tx("common.review", "去审批"))}</button>`
      : "";
    const colBarChanged = !!(colBar && (colBar.hidden !== !show || colBar._html !== html));
    const peerBarChanged = !!(peerReqBar && (peerReqBar.hidden !== (pin <= 0) || peerReqBar._html !== pHtml));
    const collieChromeChanged = colBarChanged || peerBarChanged;
    const applyCollieBars = () => {
      if (colBar) {
        colBar.hidden = !show;
        colBar.classList?.toggle("is-handover", !!(show && handoverActive));
        if (colBar._html !== html) { colBar._html = html; colBar.innerHTML = html; }
      }
      if (peerReqBar) {
        peerReqBar.hidden = pin <= 0;
        if (peerReqBar._html !== pHtml) { peerReqBar._html = pHtml; peerReqBar.innerHTML = pHtml; }
      }
    };
    if (collieChromeChanged) {
      if (typeof onBeforeCollieMutate === "function") {
        onBeforeCollieMutate();
        applyCollieBars();
      } else {
        preserveCollieChromeAnchor(applyCollieBars);
        syncCollieTopHeight();
      }
    }
    if (setBar) {
      setBar.hidden = !show;
      setBar.classList?.toggle("is-handover", !!(show && handoverActive));
      if (setBar._html !== html) { setBar._html = html; setBar.innerHTML = html; }
    }
    if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
    return collieChromeChanged;
  }
  $("#peer-req-bar")?.addEventListener("click", (e) => {
    const btn = e.target.closest("[data-peer-open]");
    if (btn) openPeerModal(btn.dataset.peerOpen || "list");
  });
  async function renderRouterModel(r) {
    const el = $("#router-model");
    if (!el) return;
    const key = [r.kind, r.model, r.effort].join("|");
    if (el._key === key) return;
    el._key = key;
    let model = r.model;
    if (!model && r.kind) {
      if (cachePreAuth) { el._key = ""; return; }
      const kind = normModelKind(r.kind);
      const cached = modelInfoResolved[kind + "@"];
      if (cached) {
        model = cached.default || "";
      } else {
        el.innerHTML = "";
        el.title = "";
        model = (await modelsFor(kind, "")).default || "";
      }
    }
    if (el._key !== key) return;
    const parts = [];
    if (model) parts.push(esc(model.split("/").pop()) + (r.model ? "" : esc(tx("common.defaultParen", "（默认）"))));
    if (r.effort) parts.push(esc(tx("effort.prefix", "思考 {v}", { v: EFFORT_LABEL[r.effort] || r.effort })));
    el.innerHTML = parts.join(" · ");
    el.title = tx("collie.modelTitle", "Collie 自己用的模型{model}{effort}（自动化 → 设置 → Collie 自己）", { model: model ? tx("collie.modelColon", "：{model}", { model }) : "", effort: r.effort ? tx("collie.effortComma", "，思考强度 {effort}", { effort: r.effort }) : "" });
    syncQuotaContext();
  }

  // ───────────────────────────── 方案 B：极致拟人沉浸顶栏 (Plan B header)
  // The visible top bar keeps only "Collie" + a living dot + one human status
  // line. Model catalog, context meter and manual memory handover live in a
  // native Popover anchored to the title button. At >=75% context a restrained
  // amber nudge appears on the trigger; everything else stays silent.
  const CHP_NUDGE_PCT = 75;
  const CHP_RING_C = 2 * Math.PI * 6;
  const CHP_DONE_WINDOW_MS = 90000;
  let chpSig = "", chpPopSig = "", chpOpen = false, chpInitBound = false;
  let chpModelsInfo = null, chpModelsKind = "";
  let chpModelsLoading = false, chpModelsErr = false, chpModelsSeq = 0;
  let chpSettingsBase = null, chpSettingsLoaded = false, chpSettingsLoading = false;
  let chpSettingsStale = false, chpSettingsDirty = false, chpSettingsSeq = 0, chpSettingsInflight = null;
  let chpSettingsRouterModel = null, chpSettingsRouterKind = null, chpSettingsRouterPending = null;
  let chpSettingsHandledKey = "";
  let chpBusy = false, chpModelSaving = null;
  let chpHandoverDoneAt = 0, chpPrevHandover = false;
  let chpReposRaf = 0;
  // Lightweight engine switcher: installed Router-capable engines from
  // GET /api/super/engines, plus the transient cross-engine preview state.
  let chpEngines = null, chpEnginesLoaded = false;
  let chpEnginePreview = "";        // web kind currently previewed ("" = live engine)
  let chpPreviewInfo = null;        // modelsFor() catalog of the preview kind
  let chpPreviewKind = "";         // canonical kind the preview catalog belongs to
  let chpPreviewModel = "";        // selected preview model id ("" = engine default)
  let chpPreviewLoading = false, chpPreviewErr = false, chpPreviewSeq = 0;
  let chpEngineSaving = false;
  let chpRestoringPrimary = false;
  let chpEngineErr = "";
  // The minimal lightweight dropdown (replacing the old horizontal pills)
  // has its own open state; the vertical list is rendered in-place inside
  // the pop head and overlays the model section (no nested popover).
  let chpEngineMenuOpen = false;

  const CHP_ENGINE_SHORT = { claude: "Claude", codex: "Codex", antigravity: "Antigravity", cursor: "Cursor" };

  const chpPopEl = () => $("#collie-head-pop");
  const chpBtnEl = () => $("#collie-head-btn");
  const chpClampPct = (v) => { const n = Number(v) || 0; return Math.max(0, Math.min(100, Math.round(n))); };
  function chpCompactTokens(n) {
    n = Number(n) || 0;
    if (n >= 1_000_000) { const v = n / 1_000_000; return (v >= 10 ? Math.round(v) : Math.round(v * 10) / 10) + "M"; }
    if (n >= 1000) return Math.round(n / 1000) + "k";
    return String(n);
  }
  function chpCssEsc(v) {
    try { if (typeof CSS !== "undefined" && typeof CSS.escape === "function") return CSS.escape(String(v)); } catch {}
    return String(v).replace(/["\\]/g, "\\$&");
  }
  function chpPopShown(pop) {
    if (!pop) return false;
    if (pop.classList && pop.classList.contains("chp-fallback-open")) return true;
    return isPopoverShown(pop);
  }
  function supportsChpNativeAnchor() {
    // Mirrors the approved prototype gate: anchor positioning (position-area)
    // alone is sufficient; the CSS block gates the anchor geometry and the
    // JS fixed-clamp path remains the fallback for everything else.
    try {
      return typeof CSS !== "undefined" && !!CSS.supports
        && CSS.supports("position-area: block-end");
    } catch { return false; }
  }
  const chpKindKey = (k) => (k === "antigravity" ? "agy" : k === "cursor-agent" ? "cursor" : (k || "claude"));
  const chpRouterKindKey = (k) => (k ? chpKindKey(k) : "");
  const chpHasRouterSnap = (r) => !!(r && (r.kind || r.model || r.status || r.alive || r.pending));
  const chpRouterSyncKey = (r) => {
    r = r || {};
    return [chpRouterKindKey(r.kind || ""), typeof r.model === "string" ? r.model : "", r.pending ? 1 : 0].join("|");
  };
  function chpCancelSettingsRefresh() {
    chpSettingsSeq++;
    chpSettingsLoading = false;
    chpSettingsInflight = null;
  }
  function chpSyncSettingsBase(settings, router = sup.router) {
    if (!settings || typeof settings !== "object") return;
    chpSettingsBase = { ...settings };
    chpSettingsLoaded = true;
    chpSettingsLoading = false;
    chpSettingsInflight = null;
    chpSettingsStale = false;
    chpSettingsDirty = false;
    chpSettingsHandledKey = "";
    const r = router || {};
    if (chpHasRouterSnap(r)) {
      chpSettingsRouterModel = typeof r.model === "string" ? r.model : "";
      chpSettingsRouterKind = chpRouterKindKey(r.kind || "");
      chpSettingsRouterPending = !!r.pending;
    } else {
      chpSettingsRouterModel = null;
      chpSettingsRouterKind = null;
      chpSettingsRouterPending = null;
    }
  }
  function chpInvalidateSettingsCache(opts = {}) {
    chpCancelSettingsRefresh();
    chpSettingsDirty = true;
    if (opts.stale) chpSettingsStale = true;
    if (opts.engines) chpEnginesLoaded = false;
  }
  function chpSettingsDrifted(r = sup.router) {
    if (!chpSettingsLoaded || !chpSettingsBase) return false;
    if (chpSettingsStale) return true;
    r = r || {};
    const settingsModel = typeof chpSettingsBase.router_model === "string" ? chpSettingsBase.router_model : "";
    const settingsKind = chpRouterKindKey(chpSettingsBase.router_kind || "");
    const runningModel = typeof r.model === "string" ? r.model : "";
    const runningKind = chpRouterKindKey(r.kind || "");
    const pending = !!r.pending;
    // Live router moved away from the state observed when chpSettingsBase was
    // synced and still disagrees with cached settings.
    if (chpSettingsRouterModel !== null && runningModel !== chpSettingsRouterModel && runningModel !== settingsModel) {
      return true;
    }
    if (chpSettingsRouterKind && runningKind && runningKind !== chpSettingsRouterKind && runningKind !== settingsKind) {
      return true;
    }
    // A previously pending change cleared externally while cached settings
    // still disagree with the running model.
    if (chpSettingsRouterPending === true && !pending && runningModel !== settingsModel) {
      return true;
    }
    return false;
  }
  function chpUseSettingsBase(r = sup.router) {
    if (r && r.fallback_active) return false;
    return chpSettingsLoaded && !!chpSettingsBase && !chpSettingsDrifted(r);
  }
  function chpResolvedCheckedModel(r = sup.router) {
    r = r || {};
    if (chpUseSettingsBase(r)) {
      return typeof chpSettingsBase.router_model === "string" ? chpSettingsBase.router_model : "";
    }
    return typeof r.model === "string" ? r.model : "";
  }
  function chpCurrentKind() {
    const r = sup.router || {};
    const raw = (chpUseSettingsBase(r) && chpSettingsBase.router_kind) || r.kind || (chpSettingsBase && chpSettingsBase.router_kind) || "claude";
    return chpKindKey(raw);
  }
  // Inverse of chpKindKey for the web-facing Settings.RouterKind vocabulary
  // ("antigravity" is the web name; herdr canonical is "agy").
  const chpWebKindOf = (k) => (k === "agy" ? "antigravity" : k === "cursor-agent" ? "cursor" : (k || "claude"));
  function chpCurrentWebKind() {
    const r = sup.router || {};
    const fromSettings = chpUseSettingsBase(r) && chpSettingsBase.router_kind;
    if (fromSettings) return chpWebKindOf(fromSettings);
    return chpWebKindOf(r.kind || (chpSettingsBase && chpSettingsBase.router_kind) || "claude");
  }
  function chpEngineLabel(webKind) {
    const e = (chpEngines || []).find((x) => x && x.kind === webKind);
    return (e && e.label) || CHP_ENGINE_SHORT[webKind] || webKind;
  }

  // Installed Router-capable engines. Fail closed to an empty list so the
  // slot keeps the exact static「引擎 · …」label if the endpoint is unavailable.
  async function ensureChpEngines(force) {
    if (chpEnginesLoaded && !force) return chpEngines;
    try {
      const data = await api("/api/super/engines");
      chpEngines = Array.isArray(data && data.engines) ? data.engines : [];
      chpEnginesLoaded = true;
    } catch {
      chpEngines = [];
    }
    chpPopSig = "";
    if (chpOpen) renderCollieHeadPop();
    return chpEngines;
  }

  // Single source of truth for the trigger's dot + human-readable status.
  function chpHeadState(r) {
    const pct = chpClampPct(r && r.context);
    const handover = !!(r && r.handover) || chpOptimisticHandover;
    if (handover) {
      return { dot: "working", human: tx("collie.head.handoverBusy", "正在整理记忆…"), active: true, warn: false, pct, handover: true };
    }
    const st = (r && r.status) || "idle";
    if (st === "working" || st === "waiting") {
      return { dot: "working", human: tx("collie.head.thinking", "在想…"), active: true, warn: false, pct, handover: false };
    }
    if (st === "starting" || st === "dreaming") {
      return { dot: collieDot(st), human: collieStatus(st), active: true, warn: false, pct, handover: false };
    }
    if (st === "blocked") {
      return { dot: "blocked", human: collieStatus("blocked"), active: false, warn: false, pct, handover: false };
    }
    if (st === "failed") {
      return { dot: "failed", human: collieStatus("failed"), active: false, warn: false, pct, handover: false };
    }
    const n = (sup.workers || []).filter((w) => workerBusy(w)).length;
    const alive = !!(r && r.alive);
    const warn = alive && pct >= CHP_NUDGE_PCT;
    if (n > 0) {
      return { dot: "running", human: tx("collie.head.tasksRunning", "{n} 个任务在跑", { n }), active: true, warn, pct, handover: false };
    }
    if (sup.paused) {
      return { dot: "idle", human: tx("collie.head.paused", "已暂停"), active: false, warn, pct, handover: false };
    }
    if (!alive) {
      return { dot: "asleep", human: tx("collie.head.asleep", "休眠中"), active: false, warn: false, pct, handover: false };
    }
    return { dot: "online", human: tx("collie.head.online", "在线"), active: false, warn, pct, handover: false };
  }

  // Called from renderSuper on every snapshot/SSE-driven render. Signature-gated
  // so the DOM writes below only happen when the visible state actually changes.
  function renderCollieHead(r) {
    const btn = chpBtnEl(), dot = $("#collie-head-dot"), human = $("#collie-head-human");
    const nudge = $("#collie-head-nudge"), nudgePct = $("#collie-head-nudge-pct");
    const ringFill = $("#collie-head-ring-fill"), ringSvg = $("#collie-head-ring");
    if (!btn || !dot || !human) return;
    r = r || (sup.router || {});
    chpHandleLiveRouter(r);
    if (r.handover) {
      chpClearOptimisticHandover();
      chpPrevHandover = true;
    } else if (chpPrevHandover) {
      chpPrevHandover = false;
      chpHandoverDoneAt = Date.now();
    }
    const st = chpHeadState(r);
    const sig = [curLang(), st.dot, st.human, st.active ? 1 : 0, st.warn ? 1 : 0, st.pct, chpOpen ? 1 : 0].join("|");
    if (sig !== chpSig) {
      chpSig = sig;
      dot.className = "dot sm " + st.dot;
      human.textContent = st.human;
      human.classList.toggle("is-active", !!st.active);
      if (nudge) nudge.hidden = !st.warn;
      if (nudgePct) nudgePct.textContent = st.pct + "%";
      if (ringFill) {
        ringFill.style.setProperty("stroke-dasharray", CHP_RING_C.toFixed(2));
        ringFill.style.setProperty("stroke-dashoffset", (CHP_RING_C * (1 - st.pct / 100)).toFixed(2));
      }
      if (ringSvg) ringSvg.classList.toggle("is-warn", !!st.warn);
    }
    btn.setAttribute("aria-expanded", chpOpen ? "true" : "false");
    if (chpOpen) renderCollieHeadPop();
  }

  function refreshChpSettings(opts = {}) {
    const force = !!opts?.force;
    if (chpSettingsLoading && chpSettingsInflight && !force) return chpSettingsInflight;
    const seq = ++chpSettingsSeq;
    const routerSnap = sup.router ? { ...sup.router } : {};
    chpSettingsLoading = true;
    const task = (async () => {
      try {
        const data = await api("/api/super/settings");
        if (seq !== chpSettingsSeq) return chpSettingsBase;
        if (data && data.settings && typeof data.settings === "object") {
          chpSyncSettingsBase(data.settings, routerSnap);
        }
      } catch {
        // Catalog + live router model still render; the picker falls back to r.model
        // whenever settings have not loaded yet or have drifted from the live router.
      } finally {
        if (seq === chpSettingsSeq) {
          chpSettingsLoading = false;
          chpSettingsInflight = null;
        }
      }
      return chpSettingsBase;
    })();
    chpSettingsInflight = task;
    return task;
  }

  function chpHandleLiveRouter(r = sup.router) {
    if (!chpSettingsLoaded || !chpSettingsBase) return;
    r = r || {};
    if (!chpHasRouterSnap(r)) return;
    const settingsModel = typeof chpSettingsBase.router_model === "string" ? chpSettingsBase.router_model : "";
    const settingsKind = chpRouterKindKey(chpSettingsBase.router_kind || "");
    const runningModel = typeof r.model === "string" ? r.model : "";
    const runningKind = chpRouterKindKey(r.kind || "");
    const pending = !!r.pending;

    // Seed baseline if settings were loaded before the first live router snapshot.
    if (chpSettingsRouterModel === null) {
      chpSettingsRouterModel = runningModel;
      chpSettingsRouterKind = runningKind;
      chpSettingsRouterPending = pending;
      return;
    }

    const modelChanged = runningModel !== chpSettingsRouterModel;
    const kindChanged = !!chpSettingsRouterKind && !!runningKind && runningKind !== chpSettingsRouterKind;
    const pendingChanged = chpSettingsRouterPending !== null && pending !== chpSettingsRouterPending;
    if (!modelChanged && !kindChanged && !pendingChanged) return;

    const modelMatches = runningModel === settingsModel;
    const kindMatches = !runningKind || !settingsKind || runningKind === settingsKind;

    // Live router converged onto the settings we already hold (e.g. a pending
    // model or engine switch finished restarting). Advance baseline cleanly.
    if (modelMatches && kindMatches && !pending) {
      chpSettingsRouterModel = runningModel;
      if (runningKind) chpSettingsRouterKind = runningKind;
      chpSettingsRouterPending = false;
      chpSettingsStale = false;
      chpSettingsHandledKey = "";
      return;
    }

    const liveKey = chpRouterSyncKey(r);
    if (chpSettingsHandledKey === liveKey) return;

    const drifted = (modelChanged && !modelMatches)
      || (kindChanged && !kindMatches)
      || (chpSettingsRouterPending === true && !pending && !modelMatches);
    const pendingFlippedOn = chpSettingsRouterPending === false && pending;

    if (!drifted && !pendingFlippedOn) {
      chpSettingsRouterModel = runningModel;
      if (runningKind) chpSettingsRouterKind = runningKind;
      chpSettingsRouterPending = pending;
      return;
    }

    chpSettingsHandledKey = liveKey;
    if (!drifted && pendingFlippedOn) {
      chpSettingsRouterPending = true;
    }

    const wasStale = chpSettingsStale;
    chpInvalidateSettingsCache({ stale: drifted, engines: kindChanged && !kindMatches });
    if (drifted && !wasStale) chpPopSig = "";

    // When the popover is already open, silently re-fetch settings (and catalog
    // if the engine changed) so the visible checkmark reconciles immediately.
    if (chpOpen && chpModelSaving === null && !chpEngineSaving) {
      if (kindChanged && !kindMatches) {
        ensureChpPopData(runningKind, { refreshSettings: true }).then(() => {
          if (chpOpen) { chpPopSig = ""; renderCollieHeadPop(); }
        }).catch(() => {});
        ensureChpEngines(true).catch(() => {});
      } else {
        refreshChpSettings({ force: true }).then(() => {
          if (chpOpen) { chpPopSig = ""; renderCollieHeadPop(); }
        }).catch(() => {});
      }
    }
  }

  async function ensureChpPopData(kind, opts = {}) {
    const force = !!opts?.refresh;
    const refreshSettings = opts?.refreshSettings !== false;
    const key = chpKindKey(kind);
    if (chpModelsKind !== key) {
      chpModelsKind = key;
      chpModelsInfo = null;
      chpModelsErr = false;
      chpPopSig = "";
    }
    // Load or silently refresh persisted router settings in parallel with the
    // model catalog so slow CLI probes (such as `agy models`) never stall
    // reading router_kind/model and external changes are reconciled on reopen.
    const needSettings = refreshSettings || !chpSettingsLoaded || chpSettingsDirty || chpSettingsDrifted();
    const settingsTask = needSettings ? refreshChpSettings({ force }) : Promise.resolve();

    const needModels = force || !hasModelCatalog(chpModelsInfo);
    const modelsTask = needModels ? (async () => {
      const seq = ++chpModelsSeq;
      chpModelsLoading = true;
      chpModelsErr = false;
      if (chpOpen) { chpPopSig = ""; renderCollieHeadPop(); }
      try {
        const info = await modelsFor(key, "", { refresh: force });
        if (seq !== chpModelsSeq || chpModelsKind !== key) return;
        chpModelsInfo = info || { models: [], efforts: [] };
        chpModelsErr = !hasModelCatalog(chpModelsInfo);
      } catch {
        if (seq !== chpModelsSeq || chpModelsKind !== key) return;
        chpModelsInfo = { models: [], efforts: [] };
        chpModelsErr = true;
      } finally {
        if (seq === chpModelsSeq) chpModelsLoading = false;
      }
    })() : Promise.resolve();

    await Promise.all([settingsTask, modelsTask]);

    // If settings revealed a different router_kind than the initial snapshot
    // fallback, fetch the real engine's catalog before settling.
    const resolvedKey = chpCurrentKind();
    if (resolvedKey && resolvedKey !== chpModelsKind) {
      await ensureChpPopData(resolvedKey, { refresh: force, refreshSettings: false });
    }
  }

  // @@ENGINE_DROPDOWN_START@@
  // Pure renderer for the minimal engine dropdown in the pop head (#t16729,
  // replacing the heavy horizontal black pills). With 0/1 installed engines
  // it returns the static secondary label (no caret, no control); with 2+
  // it returns a low-weight trigger whose label left edge is aligned with
  // the "Collie" wordmark, plus an optional in-place vertical list with a
  // single ✓ on the live engine. The list supports any engine count (rows
  // stack and the panel scrolls); no nested popover is used. The Go contract
  // test extracts this marked block and table-tests it in Node. In production
  // `esc` is the shared HTML escaper; the Node harness stubs it.
  function chpEngineDropdownHtml(st) {
    const engines = Array.isArray(st.engines) ? st.engines : [];
    const cur = st.cur || "";
    const preview = st.preview || "";
    const open = !!st.open;
    const ariaLabel = st.ariaLabel || "Switch Collie engine";
    if (engines.length <= 1) {
      return `<div class="pop-id-engine chp-engine-static">${esc(st.staticText || "")}</div>`;
    }
    const curEng = engines.find((e) => e && e.kind === cur);
    const triggerName = (st.triggerName)
      || (curEng && (curEng.label || curEng.kind))
      || cur;
    const caretSvg = `<svg class="chp-eng-caret" viewBox="0 0 12 12" width="10" height="10" aria-hidden="true" focusable="false"><path d="M2.6 4.6 6 8l3.4-3.4" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
    const checkSvg = `<svg class="chp-eng-check" viewBox="0 0 16 16" width="14" height="14" aria-hidden="true" focusable="false"><path d="M3.2 8.4l3.1 3.1 6.5-6.8" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"/></svg>`;
    const optsHtml = engines.map((e) => {
      if (!e || !e.kind) return "";
      const k = e.kind;
      const isCur = k === cur;
      const isPrev = k === preview;
      const name = e.label || k;
      const cls = ["chp-eng-opt"];
      if (isCur) cls.push("is-current");
      if (isPrev) cls.push("is-preview");
      return `<button type="button" class="${cls.join(" ")}" role="option" aria-selected="${isCur ? "true" : "false"}" tabindex="${isCur ? "0" : "-1"}" data-engine-opt="${esc(k)}">
          <span class="chp-eng-opt-name">${esc(name)}</span>
          ${checkSvg}
        </button>`;
    }).join("");
    const menuHtml = open
      ? `<div class="chp-eng-menu" id="chp-engine-menu" role="listbox" aria-label="${esc(ariaLabel)}">${optsHtml}</div>`
      : "";
    return `<div class="pop-id-engine chp-engine-dd" data-engine-dd>
        <button type="button" class="chp-eng-trigger" data-engine-menu-toggle aria-haspopup="listbox" aria-expanded="${open ? "true" : "false"}" aria-controls="chp-engine-menu" aria-label="${esc(st.triggerAria || triggerName)}">
          <span class="chp-eng-trigger-name">${esc(triggerName)}</span>
          ${caretSvg}
        </button>
        ${menuHtml}
      </div>`;
  }
  // @@ENGINE_DROPDOWN_END@@

  function chpPopHtml(r, ctx) {
    const { pct, warn, doneNow, kindKey } = ctx;
    const handoverActive = !!(r.handover || chpBusy || chpOptimisticHandover);
    const headSt = chpHeadState(r);
    const badgeDot = handoverActive ? "working" : warn ? "warn" : headSt.dot;
    const badgeText = handoverActive
      ? tx("collie.head.handoverBusy", "正在整理记忆…")
      : doneNow
        ? tx("collie.head.handoverDone", "已交接 · 新会话已开启")
        : warn
          ? tx("collie.head.nudge", "临近交接")
          : headSt.human;
    const engine = AGENT_LABEL[kindKey] || AGENT_LABEL[r.kind] || pluginById.get(r.kind)?.label || KIND_LABEL[r.kind] || r.kind || "claude";
    const rotate = Number(r.rotate_at) || 0;

    // Estimate the badge's intrinsic outer width (locale-aware: CJK and
    // full-width glyphs are ~1em, latin ~0.53em). The head row keeps the
    // brand+engine cluster at its natural width (`.pop-id { flex:none }`);
    // only the badge shrinks/ellipsizes. Flip to compact pill+badge metrics
    // early enough that the common tight states (zh 正在整理记忆… / N 个任务
    // 在跑, en tasks/thinking) fit the 336px desktop pop with no clipping;
    // only the longest transient handover/done copy still ellipsizes.
    const chpBadgeEstW = (s) => {
      let w = 0;
      for (const ch of String(s)) {
        const c = ch.codePointAt(0);
        if (ch === "…" || ch === "·") w += 11.5;
        else if ((c >= 0x2e80 && c <= 0x9fff) || (c >= 0x3000 && c <= 0x303f) || (c >= 0xff00 && c <= 0xffef)) w += 11.5;
        else if (ch === " ") w += 3.4;
        else w += 6.1;
      }
      return w;
    };
    const badgeOuterEst = 14 + 6 + 5 + chpBadgeEstW(badgeText); // badge padding 7*2 + dot 6 + gap 5
    const longBadge = badgeOuterEst > 90;

    const preview = !!chpEnginePreview;
    const curWeb = chpCurrentWebKind();
    const info = preview ? (chpPreviewInfo || { models: [], default: "" }) : (chpModelsInfo || { models: [], default: "" });
    const catalog = Array.isArray(info.models) ? info.models : [];
    const useSettings = chpUseSettingsBase(r);
    const settingsModel = useSettings && typeof chpSettingsBase.router_model === "string" ? chpSettingsBase.router_model : "";
    const runningModel = r.model || "";
    const checkedId = useSettings ? settingsModel : runningModel;
    const defaultChecked = useSettings ? !settingsModel : !runningModel;
    const catalogIds = new Set(catalog.map((m) => m && m.id).filter(Boolean));
    const rows = [{
      id: "",
      name: tx("collie.head.modelDefault", "默认模型"),
      sub: defaultModelName(info)
        ? tx("collie.nowModelDefault", "现在是 {name} · 默认", { name: defaultModelName(info) })
        : tx("collie.agentOwnSettingDot", "agent 自己的设置 · 默认"),
      checked: preview ? chpPreviewModel === "" : defaultChecked,
    }];
    for (const m of catalog) {
      if (!m || !m.id) continue;
      const name = m.label || m.id;
      const subParts = [];
      if (m.note) subParts.push(m.note);
      if (m.label && m.label !== m.id) subParts.push(m.id);
      if (m.id === info.default) subParts.push(tx("common.default", "默认"));
      rows.push({
        id: m.id, name, sub: subParts.join(" · "),
        checked: preview ? m.id === chpPreviewModel : m.id === checkedId,
      });
    }
    if (!preview) {
      const extraId = checkedId || runningModel;
      if (extraId && !catalogIds.has(extraId)) {
        rows.push({ id: extraId, name: String(extraId).split("/").pop(), sub: extraId, checked: extraId === checkedId });
      }
    } else if (chpPreviewModel && !catalogIds.has(chpPreviewModel)) {
      rows.push({ id: chpPreviewModel, name: String(chpPreviewModel).split("/").pop(), sub: chpPreviewModel, checked: true });
    }
    const modelRowsHtml = rows.map((row) => {
      const checked = !!row.checked;
      if (preview) {
        return `<button type="button" class="model-opt" role="radio" aria-checked="${checked ? "true" : "false"}" tabindex="${checked ? "0" : "-1"}" data-preview-model="${esc(row.id)}">
          <span class="model-opt-txt">
            <span class="model-opt-name">${esc(row.name)}</span>
            ${row.sub ? `<span class="model-opt-sub">${esc(row.sub)}</span>` : ""}
          </span>
          <svg class="model-check" viewBox="0 0 16 16" width="15" height="15" aria-hidden="true"><path d="M3.2 8.4l3.1 3.1 6.5-6.8" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>
        </button>`;
      }
      const saving = chpModelSaving === row.id;
      return `<button type="button" class="model-opt${saving ? " is-saving" : ""}" role="radio" aria-checked="${checked ? "true" : "false"}" tabindex="${checked ? "0" : "-1"}" data-pick-model="${esc(row.id)}">
        <span class="model-opt-txt">
          <span class="model-opt-name">${esc(row.name)}</span>
          ${row.sub ? `<span class="model-opt-sub">${esc(row.sub)}</span>` : ""}
        </span>
        <svg class="model-check" viewBox="0 0 16 16" width="15" height="15" aria-hidden="true"><path d="M3.2 8.4l3.1 3.1 6.5-6.8" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>
      </button>`;
    }).join("");

    // Engine slot (#t16729): 2+ installed Router-capable engines render the
    // minimal lightweight dropdown — a low-weight trigger aligned with the
    // Collie wordmark plus an in-place vertical list (✓ on the live engine);
    // 0/1 engines (or while loading / API failure) keep the static secondary
    //「引擎 · …」label with no caret and no interaction.
    const engineList = Array.isArray(chpEngines) ? chpEngines : [];
    const engineSlotHtml = chpEngineDropdownHtml({
      engines: engineList,
      cur: curWeb,
      preview: chpEnginePreview,
      open: chpEngineMenuOpen,
      ariaLabel: tx("collie.head.engineSwitchAria", "切换 Collie 引擎"),
      triggerName: chpEngineLabel(curWeb),
      triggerAria: tx("collie.head.engineTriggerAria", "切换引擎（当前：{engine}）", { engine: chpEngineLabel(curWeb) }),
      staticText: tx("collie.head.engine", "引擎 · {engine}", { engine }),
    });

    const confirmBarHtml = preview ? `
        <div class="chp-eng-confirm" role="alertdialog" aria-labelledby="chp-eng-confirm-title">
          <div class="chp-eng-confirm-title" id="chp-eng-confirm-title">${esc(tx("collie.head.enginePreviewTitle", "切换到 {engine}", { engine: chpEngineLabel(chpEnginePreview) }))}</div>
          <div class="chp-eng-confirm-warn">${esc(tx("collie.head.engineSwitchConfirm", "切换引擎将交接并重启新会话（记忆自动保留）"))}</div>
          ${chpEngineErr ? `<div class="chp-eng-confirm-err" role="alert">${esc(chpEngineErr)}</div>` : ""}
          <div class="chp-eng-confirm-acts">
            <button type="button" class="pop-btn chp-eng-confirm-cancel" data-engine-cancel${chpEngineSaving ? " disabled" : ""}>${esc(tx("collie.head.engineCancel", "取消"))}</button>
            <button type="button" class="pop-btn chp-eng-confirm-primary" data-engine-confirm${chpEngineSaving ? " disabled" : ""}>${esc(chpEngineSaving ? tx("collie.head.engineSwitching", "正在切换…") : tx("collie.head.engineConfirm", "确认切换"))}</button>
          </div>
        </div>` : "";

    const modelHint = r.pending
      ? tx("collie.head.modelPending", "重启后生效")
      : tx("collie.head.modelInstant", "即时生效");
    const rotateHint = rotate > 0
      ? tx("collie.head.autoRotate", "自动交接 {pct}%", { pct: rotate })
      : tx("collie.head.autoRotateOff", "自动交接已关");
    let desc;
    if (doneNow) {
      desc = tx("collie.head.ctxDescDone", "记忆已整理写入笔记并开启新会话，当前上下文非常充裕。");
    } else if (warn) {
      desc = tx("collie.head.ctxDescWarn", "接近 {pct}% 自动交接阈值，可现在整理记忆并开启新会话。", { pct: rotate > 0 ? rotate : CHP_NUDGE_PCT });
    } else if (rotate > 0) {
      desc = tx("collie.head.ctxDescNormal", "用到 {pct}% 时自动整理记忆并切换新会话，平时无需刻意关注。", { pct: rotate });
    } else {
      desc = tx("collie.head.ctxDescOff", "自动交接已关闭；需要时可点下方按钮，立即整理记忆并开启新会话。");
    }
    const tokensHtml = (r.context_used > 0 && r.context_window > 0)
      ? `<span class="ctx-tokens">${esc(tx("collie.head.tokens", "{used} / {window} tokens", { used: chpCompactTokens(r.context_used), window: chpCompactTokens(r.context_window) }))}</span>`
      : "";
    const handoverLabel = handoverActive
      ? tx("collie.head.handoverBusy", "正在整理记忆…")
      : doneNow
        ? tx("collie.head.handoverDone", "已交接 · 新会话已开启")
        : tx("collie.head.handoverBtn", "立即手动交接记忆");
    const chpAvatarSrc = collieAvatarSrc();
    const chpAvatarCls = `chp-logo${avatarIsRasterSrc(chpAvatarSrc) ? " av-bitmap" : ""}`;

    const modelsLoadingNow = preview ? chpPreviewLoading : chpModelsLoading;
    const modelsEmptyAfterLoad = !modelsLoadingNow && catalog.length === 0 && (preview ? chpPreviewErr : chpModelsErr);
    const modelStateHtml = modelsLoadingNow
      ? `<div class="model-list-state" aria-busy="true">${esc(tx("collie.head.modelsLoading", "正在读取可选模型…"))}</div>`
      : modelsEmptyAfterLoad
        ? `<div class="model-list-state is-empty" role="status"><span>${esc(tx("collie.head.modelsEmpty", "未读到更多模型"))}</span><button type="button" class="model-retry-btn" data-models-retry>${esc(tx("common.retry", "重试"))}</button></div>`
        : "";

    const fallbackBarHtml = (!preview && r.fallback_active) ? (() => {
      const pKind = chpWebKindOf(r.primary_kind || (chpSettingsBase && chpSettingsBase.router_kind) || "claude");
      const pModel = (typeof r.primary_model === "string" ? r.primary_model : "") || "";
      const primaryName = pModel ? `${chpEngineLabel(pKind)} · ${pModel}` : chpEngineLabel(pKind);
      return `<div class="chp-fallback-bar" role="status">
        <span class="chp-fallback-txt">${esc(tx("collie.head.fallbackActive", "当前运行于备用模型（主模型：{primary}）", { primary: primaryName }))}</span>
        <button type="button" class="chp-restore-btn" data-restore-primary${chpRestoringPrimary ? " disabled" : ""}>${esc(chpRestoringPrimary ? tx("collie.head.fallbackRestoring", "切回中…") : tx("collie.head.fallbackRestore", "切回主模型"))}</button>
      </div>`;
    })() : "";

    return `
      <div class="pop-head${longBadge ? " is-long-badge" : ""}">
        <div class="pop-id">
          <img src="${esc(chpAvatarSrc)}" class="${chpAvatarCls}" alt="">
          <div class="pop-id-text">
            <div class="pop-id-name">${esc(identityDisplayName())}</div>
            ${engineSlotHtml}
          </div>
        </div>
        <span class="pop-state-badge${warn ? " is-warn" : ""}">
          <span class="dot sm ${esc(badgeDot)}" aria-hidden="true"></span><span class="pop-state-badge-txt">${esc(badgeText)}</span>
        </span>
      </div>
      <div class="pop-sec pop-sec-models">
        <div class="pop-sec-label">
          <span>${preview ? esc(tx("collie.head.enginePreviewSection", "预览 {engine} 的模型", { engine: chpEngineLabel(chpEnginePreview) })) : esc(tx("collie.head.modelSection", "切换模型"))}</span>
          <span class="pop-sec-hint">${preview ? "" : esc(modelHint)}</span>
        </div>
        ${fallbackBarHtml}
        ${confirmBarHtml}
        <div class="model-list" role="radiogroup" aria-label="${esc(preview ? tx("collie.head.enginePreviewAria", "预览目标引擎的模型") : tx("collie.head.modelAria", "选择 Collie 模型"))}">
          ${modelRowsHtml}
        </div>
        ${modelStateHtml}
      </div>
      <div class="pop-sec pop-sec-ctx">
        <div class="pop-sec-label">
          <span>${esc(tx("collie.head.ctxSection", "当前会话上下文"))}</span>
          <span class="pop-sec-hint">${esc(rotateHint)}</span>
        </div>
        <div class="ctx-box">
          <div class="ctx-row">
            <span class="ctx-pct-big${warn ? " is-warn" : ""}">${pct}%</span>
            ${tokensHtml}
          </div>
          <div class="ctx-bar" aria-hidden="true">
            <div class="ctx-bar-fill${warn ? " is-warn" : ""}" style="width:${pct}%"></div>
          </div>
          <p class="ctx-desc">${esc(desc)}</p>
          <div class="pop-actions">
            <button type="button" class="pop-btn${warn && !handoverActive ? " is-warn-cta" : ""}" data-handover-btn${handoverActive ? " disabled" : ""}>
              ${esc(handoverLabel)}
            </button>
          </div>
        </div>
      </div>`;
  }

  function renderCollieHeadPop() {
    const pop = chpPopEl();
    if (!pop) return;
    const r = sup.router || {};
    const pct = chpClampPct(r.context);
    const warn = !!r.alive && !r.handover && !chpOptimisticHandover && pct >= CHP_NUDGE_PCT;
    const doneNow = !!(chpHandoverDoneAt && Date.now() - chpHandoverDoneAt < CHP_DONE_WINDOW_MS);
    const kindKey = chpCurrentKind();
    const sig = [
      curLang(), kindKey,
      r.model || "", r.pending ? 1 : 0, r.context || 0, r.context_used || 0, r.context_window || 0,
      r.rotate_at || 0, r.handover ? 1 : 0, r.status || "", r.alive ? 1 : 0,
      r.fallback_active ? 1 : 0, r.primary_kind || "", r.primary_model || "", chpRestoringPrimary ? 1 : 0,
      chpBusy ? 1 : 0, chpModelSaving === null ? "" : chpModelSaving,
      chpOptimisticHandover ? 1 : 0, doneNow ? 1 : 0,
      chpSettingsLoaded ? 1 : 0, (chpSettingsBase && chpSettingsBase.router_model) || "",
      chpUseSettingsBase(r) ? 1 : 0, chpResolvedCheckedModel(r),
      chpModelsLoading ? 1 : 0, chpModelsErr ? 1 : 0,
      (chpModelsInfo && chpModelsInfo.default) || "",
      ((chpModelsInfo && chpModelsInfo.models) || []).map((m) => m.id + ":" + (m.label || "")).join(","),
      chpEnginesLoaded ? 1 : 0,
      (chpEngines || []).map((e) => e.kind + (e.installed ? "1" : "0")).join(","),
      chpEngineMenuOpen ? 1 : 0,
      chpEnginePreview, chpPreviewKind, chpPreviewModel,
      chpPreviewLoading ? 1 : 0, chpPreviewErr ? 1 : 0,
      (chpPreviewInfo && chpPreviewInfo.default) || "",
      ((chpPreviewInfo && chpPreviewInfo.models) || []).map((m) => m.id + ":" + (m.label || "")).join(","),
      chpEngineSaving ? 1 : 0, chpEngineErr,
    ].join("|");
    if (sig === chpPopSig && pop.innerHTML) return;
    chpPopSig = sig;

    // Preserve keyboard focus and scroll position across signature-driven re-renders.
    const activeEl = document.activeElement;
    let activeSel = null;
    if (activeEl && activeEl.closest && pop.contains && pop.contains(activeEl)) {
      if (activeEl.dataset && activeEl.dataset.pickModel !== undefined) {
        activeSel = `[data-pick-model="${chpCssEsc(activeEl.dataset.pickModel)}"]`;
      } else if (activeEl.dataset && activeEl.dataset.previewModel !== undefined) {
        activeSel = `[data-preview-model="${chpCssEsc(activeEl.dataset.previewModel)}"]`;
      } else if (activeEl.dataset && activeEl.dataset.engineMenuToggle !== undefined) {
        activeSel = "[data-engine-menu-toggle]";
      } else if (activeEl.dataset && activeEl.dataset.engineOpt !== undefined) {
        activeSel = `[data-engine-opt="${chpCssEsc(activeEl.dataset.engineOpt)}"]`;
      } else if (activeEl.hasAttribute && activeEl.hasAttribute("data-engine-confirm")) {
        activeSel = "[data-engine-confirm]";
      } else if (activeEl.hasAttribute && activeEl.hasAttribute("data-engine-cancel")) {
        activeSel = "[data-engine-cancel]";
      } else if (activeEl.hasAttribute && activeEl.hasAttribute("data-models-retry")) {
        activeSel = "[data-models-retry]";
      } else if (activeEl.hasAttribute && activeEl.hasAttribute("data-handover-btn")) {
        activeSel = "[data-handover-btn]";
      }
    }
    const scrollTop = pop.scrollTop || 0;
    pop.innerHTML = chpPopHtml(r, { pct, warn, doneNow, kindKey });
    pop.scrollTop = scrollTop;
    if (activeSel) {
      const restored = pop.querySelector(activeSel);
      if (restored && typeof restored.focus === "function" && !restored.disabled) {
        try { restored.focus({ preventScroll: true }); } catch { try { restored.focus(); } catch {} }
      }
    }
  }

  // JS fixed-position clamp for engines without CSS Anchor Positioning (notably
  // older Safari/WebKit) and as a clip-safety net on anchor-capable browsers.
  function positionChpPopJS() {
    const pop = chpPopEl(), btn = chpBtnEl();
    if (!pop || !btn || !btn.getBoundingClientRect) return;
    pop.classList.add("is-js-pos");
    try { pop.style.setProperty("position", "fixed"); } catch {}
    const rect = btn.getBoundingClientRect();
    const vw = window.innerWidth || (document.documentElement && document.documentElement.clientWidth) || 1024;
    const vh = window.innerHeight || (document.documentElement && document.documentElement.clientHeight) || 768;
    const pw = Math.min(pop.offsetWidth || 296, vw - 24);
    const ph = Math.min(pop.offsetHeight || 380, vh - 32);
    let left = Math.round(rect.left);
    if (left + pw > vw - 12) left = Math.round(vw - pw - 12);
    if (left < 12) left = 12;
    let top = Math.round(rect.bottom + 8);
    if (top + ph > vh - 12 && rect.top - ph - 8 >= 12) {
      top = Math.round(rect.top - ph - 8);
      pop.style.setProperty("transform-origin", "bottom left");
    } else {
      pop.style.setProperty("transform-origin", "top left");
    }
    pop.style.setProperty("left", left + "px");
    pop.style.setProperty("top", top + "px");
  }
  function queueChpReposition() {
    if (chpReposRaf) return;
    chpReposRaf = requestAnimationFrame(() => {
      chpReposRaf = 0;
      const pop = chpPopEl();
      if (!chpOpen || !pop) return;
      if (pop.classList.contains("chp-fallback-open") || !supportsChpNativeAnchor() || pop.classList.contains("is-js-pos")) {
        positionChpPopJS();
      }
    });
  }

  function closeCollieHeadPop() {
    chpOpen = false;
    chpEngineMenuOpen = false;
    const btn = chpBtnEl(), pop = chpPopEl();
    if (btn) btn.setAttribute("aria-expanded", "false");
    if (pop) {
      pop.classList.remove("chp-fallback-open");
      if (hasNativePopover && typeof pop.hidePopover === "function") {
        try { if (isPopoverShown(pop)) pop.hidePopover(); } catch {}
      } else {
        pop.hidden = true;
      }
    }
  }

  // Move keyboard focus into the popover's selected radio (or the handover
  // action) once it is painted. Re-renders preserve an existing in-pop focus.
  // `force` is used by the open-time data-settled refresh: the first paint may
  // have focused the snapshot-model row before the async settings arrived and
  // changed which row is aria-checked, and renderCollieHeadPop's focus restore
  // would otherwise pin focus to that stale row via the guard below.
  function chpFocusInsidePop(force) {
    const pop = chpPopEl();
    if (!chpOpen || !pop || !pop.querySelector) return;
    if (!force && document.activeElement && pop.contains && pop.contains(document.activeElement)) return;
    const target = pop.querySelector('.model-opt[aria-checked="true"]') || pop.querySelector("[data-handover-btn]:not([disabled])");
    if (target && typeof target.focus === "function") {
      try { target.focus({ preventScroll: true }); } catch { try { target.focus(); } catch {} }
    }
  }

  async function chpPickModel(id) {
    if (chpModelSaving !== null) return;
    // Radio semantics: activating the already-checked row is a no-op (also
    // covers the roving-arrow handler landing back on the current choice).
    const currentChecked = chpResolvedCheckedModel(sup.router);
    if (id === currentChecked) return;
    chpModelSaving = id;
    chpPopSig = "";
    renderCollieHeadPop();
    try {
      if (!chpSettingsBase || chpSettingsDirty || chpSettingsDrifted(sup.router)) {
        chpCancelSettingsRefresh();
        const data = await api("/api/super/settings");
        if (data && data.settings && typeof data.settings === "object") {
          chpSyncSettingsBase(data.settings, sup.router);
        }
      }
      // Round-trip the full persisted Settings struct with only router_model
      // changed — the same payload the settings form produces via its collect().
      // When temporarily running on an automatic quota fallback, switch via
      // /api/super/router/engine so the fallback override clears and the chosen
      // model takes effect immediately.
      chpCancelSettingsRefresh();
      const wasFallback = !!(sup.router && sup.router.fallback_active);
      let res;
      const payload = { ...(chpSettingsBase || {}), router_model: id };
      if (wasFallback) {
        res = await api("/api/super/router/engine", {
          method: "POST",
          body: { kind: chpCurrentWebKind(), model: id, effort: "", confirm: true },
        });
      } else {
        res = await api("/api/super/settings", { body: { settings: payload } });
      }
      chpCancelSettingsRefresh();
      chpModelSaving = null;
      const opt = ((chpModelsInfo && chpModelsInfo.models) || []).find((m) => m.id === id);
      const name = id === "" ? tx("collie.head.modelDefault", "默认模型") : (opt && opt.label) || String(id).split("/").pop();
      const prevRunningModel = (sup.router && typeof sup.router.model === "string") ? sup.router.model : "";
      if (sup.router) {
        if (wasFallback) {
          sup.router.fallback_active = false;
          if (res && res.mode === "handover") chpStartOptimisticHandover();
          else { sup.router.model = id; sup.router.pending = false; }
        } else if (sup.router.alive) {
          if (id !== prevRunningModel) {
            sup.router.pending = true;
            chpPendingModelName = name;
          } else {
            chpPendingModelName = "";
          }
        } else {
          sup.router.model = id;
          sup.router.pending = false;
          chpPendingModelName = "";
        }
      }
      if (res && res.settings && typeof res.settings === "object") {
        chpSyncSettingsBase(res.settings, sup.router);
      } else {
        chpSyncSettingsBase(payload, sup.router);
      }
      chpPopSig = "";
      renderCollieHead();
      renderCollieHeadPop();
      renderRouterPendingBars();
      const switchedMsg = tx("collie.head.modelSwitched", "已切换模型为 {name}", { name });
      const pendingBar = $("#collie-pending-bar");
      const vCollie = $("#v-collie");
      const pendingBarShown = !!(pendingBar && !pendingBar.hidden && vCollie && !vCollie.hidden);
      if (pendingBarShown) {
        // The top restart bar already surfaces the new model and handover CTA;
        // skip stacking a redundant black toast over the header region.
        if (typeof document.ariaNotify === "function") {
          try { document.ariaNotify(switchedMsg, { priority: "normal" }); } catch {}
        }
      } else {
        toast(switchedMsg);
      }
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } catch (err) {
      chpModelSaving = null;
      chpPopSig = "";
      renderCollieHeadPop();
      toast(tx("collie.head.modelSwitchFailed", "模型切换失败，请稍后重试") + "：" + ((err && err.message) || ""), "attn");
    }
  }

  function chpHandoverErrText(code, err) {
    switch (code) {
      case "handover_in_progress": return tx("collie.head.handoverErrInProgress", "已经在交接中了");
      case "router_busy": return tx("collie.head.handoverErrBusy", "Collie 还在回复，等这一轮结束再交接");
      case "router_down": return tx("collie.head.handoverErrDown", "Collie 终端还没运行，发一条消息唤醒它");
      case "hub_updating": return tx("collie.head.handoverErrUpdating", "Hub 正在更新，稍后再试");
      default: return tx("collie.head.handoverErrFailed", "交接失败，请稍后重试") + ((err && err.message) ? "：" + err.message : "");
    }
  }

  function pendingApplyHandoverErrText(code, err) {
    switch (code) {
      case "router_busy": return tx("collie.pendingApplyErrBusy", "Collie 正在回复这一轮，等回答结束再点即可交接重启");
      case "handover_in_progress": return tx("collie.pendingApplyErrInProgress", "已经在交接记忆中，完成后会自动用新设置开启新会话");
      case "hub_updating": return tx("collie.head.handoverErrUpdating", "Hub 正在更新，稍后再试");
      default: return tx("collie.pendingApplyErrFailed", "交接重启失败，请稍后重试") + ((err && err.message) ? "：" + err.message : "");
    }
  }

  async function chpManualHandover() {
    if (chpBusy || chpOptimisticHandover) return;
    chpBusy = true;
    chpStartOptimisticHandover();
    chpPopSig = "";
    renderCollieHead();
    renderCollieHeadPop();
    renderRouterPendingBars();
    try {
      const res = await api("/api/super/handover", { method: "POST", body: {} });
      // 202 means the flush *started*; stay optimistic until r.handover confirms
      // (renderCollieHead clears the flag on the first snapshot carrying it).
      if (res && typeof res.pct === "number" && sup.router) sup.router.context = res.pct;
      toast(tx("collie.head.handoverOk", "已开始交接：Collie 正在整理记忆，完成后自动开启新会话"));
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } catch (err) {
      chpClearOptimisticHandover();
      chpPopSig = "";
      renderCollieHead();
      renderCollieHeadPop();
      renderRouterPendingBars();
      toast(chpHandoverErrText(err && err.code, err), "attn");
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } finally {
      chpBusy = false;
      chpPopSig = "";
      renderCollieHeadPop();
    }
  }

  // ── Lightweight engine switcher (#t16563) ──────────────────────────────
  // Clicking a non-current engine only enters preview: the target catalog is
  // loaded and an inline confirm bar carries the exact handover/restart
  // warning. Nothing is persisted until the explicit confirm action.
  function chpEngineErrText(code, err) {
    switch (code) {
      case "invalid_engine": return tx("collie.head.engineErrInvalid", "不支持的引擎");
      case "engine_not_installed": return tx("collie.head.engineErrNotInstalled", "这台机器上没有安装该引擎");
      case "confirm_required": return tx("collie.head.engineErrConfirm", "请先确认切换");
      case "handover_in_progress": return tx("collie.head.handoverErrInProgress", "已经在交接中了");
      case "router_busy": return tx("collie.head.handoverErrBusy", "Collie 还在回复，等这一轮结束再切换");
      case "router_down": return tx("collie.head.handoverErrDown", "Collie 终端还没运行，切换后会直接开启新会话");
      case "hub_updating": return tx("collie.head.handoverErrUpdating", "Hub 正在更新，稍后再试");
      default: return tx("collie.head.engineSwitchFailed", "引擎切换失败，请稍后重试") + ((err && err.message) ? "：" + err.message : "");
    }
  }

  // ── Lightweight engine dropdown (#t16729) ─────────────────────────────
  // The dropdown is a plain in-pop vertical list (no nested popover): the
  // trigger toggles chpEngineMenuOpen; choosing a row closes the list and
  // enters the same preview state as the old pills — target catalog loads and
  // the inline confirm bar carries the exact handover/restart warning.
  // Nothing is persisted until the explicit confirm action.
  function chpSetEngineMenuOpen(open) {
    const next = !!open;
    if (chpEngineMenuOpen === next) return;
    chpEngineMenuOpen = next;
    chpPopSig = "";
    if (chpOpen) renderCollieHeadPop();
  }
  function chpToggleEngineMenu() { chpSetEngineMenuOpen(!chpEngineMenuOpen); }

  // Keyboard roving inside the engine list. Returns true when the key was
  // handled so the pop's generic radio-arrow routing does not hijack it.
  function chpEngineMenuKey(e) {
    const pop = chpPopEl();
    const dd = e.target && e.target.closest ? e.target.closest("[data-engine-dd]") : null;
    if (!dd || !pop || !pop.contains(dd)) return false;
    const trigger = dd.querySelector("[data-engine-menu-toggle]");
    const opts = Array.from(dd.querySelectorAll("[data-engine-opt]"));
    const onTrigger = !!(e.target.closest && e.target.closest("[data-engine-menu-toggle]"));
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      chpSetEngineMenuOpen(false);
      if (trigger && typeof trigger.focus === "function") {
        try { trigger.focus({ preventScroll: true }); } catch { try { trigger.focus(); } catch {} }
      }
      return true;
    }
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      if (!chpEngineMenuOpen) {
        chpSetEngineMenuOpen(true);
        // The re-render rebuilds the list; focus the live row (or first)
        // after the paint so roving starts on a real option.
        requestAnimationFrame(() => {
          const menu = chpPopEl() && chpPopEl().querySelector("[data-engine-dd]");
          const rows = menu ? Array.from(menu.querySelectorAll("[data-engine-opt]")) : [];
          const target = rows.find((r) => r.getAttribute("aria-selected") === "true") || rows[0];
          if (target) target.focus({ preventScroll: true });
        });
        return true;
      }
      const idx = opts.indexOf(document.activeElement);
      const next = idx < 0
        ? (e.key === "ArrowDown" ? 0 : opts.length - 1)
        : (idx + (e.key === "ArrowDown" ? 1 : opts.length - 1)) % opts.length;
      if (opts[next]) opts[next].focus({ preventScroll: true });
      return true;
    }
    if ((e.key === "Enter" || e.key === " ") && onTrigger) {
      // Native button activation already toggles via the click delegation;
      // prevent the page scroll for Space and let the click happen.
      if (e.key === " ") e.preventDefault();
      return false;
    }
    if (e.key === "Home" || e.key === "End") {
      e.preventDefault();
      const target = e.key === "Home" ? opts[0] : opts[opts.length - 1];
      if (target) target.focus({ preventScroll: true });
      return true;
    }
    return false;
  }

  async function chpChooseEngine(kind, opts = {}) {
    if (chpEngineSaving || !kind) return;
    const force = !!opts?.refresh;
    const cur = chpCurrentWebKind();
    if (kind === cur) { chpCancelEnginePreview(); return; }
    if (chpEnginePreview === kind && !force) return;
    const seq = ++chpPreviewSeq;
    chpEnginePreview = kind;
    chpPreviewInfo = null;
    chpPreviewKind = "";
    chpPreviewModel = "";
    chpPreviewLoading = true;
    chpPreviewErr = false;
    chpEngineErr = "";
    chpPopSig = "";
    renderCollieHeadPop();
    const key = chpKindKey(kind);
    try {
      const info = await modelsFor(key, "", { refresh: force });
      // A newer option/cancel action may have superseded this catalog load.
      if (chpEnginePreview !== kind) return;
      if (seq !== chpPreviewSeq) return;
      chpPreviewInfo = info || { models: [], default: "" };
      chpPreviewKind = key;
      chpPreviewModel = (info && info.default) || "";
      chpPreviewErr = !hasModelCatalog(chpPreviewInfo);
    } catch {
      if (chpEnginePreview !== kind) return;
      if (seq !== chpPreviewSeq) return;
      chpPreviewInfo = { models: [], efforts: [] };
      chpPreviewKind = key;
      chpPreviewModel = "";
      chpPreviewErr = true;
    } finally {
      if (seq === chpPreviewSeq) chpPreviewLoading = false;
    }
    chpPopSig = "";
    renderCollieHeadPop();
  }

  function chpPickPreviewModel(id) {
    if (chpEngineSaving || !chpEnginePreview) return;
    chpPreviewModel = id || "";
    chpEngineErr = "";
    chpPopSig = "";
    renderCollieHeadPop();
  }

  function chpCancelEnginePreview() {
    if (chpEngineSaving) return;
    chpPreviewSeq++;
    chpEnginePreview = "";
    chpPreviewInfo = null;
    chpPreviewKind = "";
    chpPreviewModel = "";
    chpPreviewLoading = false;
    chpPreviewErr = false;
    chpEngineErr = "";
    chpPopSig = "";
    renderCollieHeadPop();
    const pop = chpPopEl();
    const trigger = pop && pop.querySelector ? pop.querySelector("[data-engine-menu-toggle]") : null;
    if (trigger && typeof trigger.focus === "function") {
      try { trigger.focus({ preventScroll: true }); } catch { try { trigger.focus(); } catch {} }
    }
  }

  async function chpConfirmEngineSwitch() {
    if (chpEngineSaving || !chpEnginePreview) return;
    const kind = chpEnginePreview;
    const model = chpPreviewModel || "";
    chpEngineSaving = true;
    chpEngineErr = "";
    chpPopSig = "";
    renderCollieHeadPop();
    try {
      chpCancelSettingsRefresh();
      const res = await api("/api/super/router/engine", {
        method: "POST",
        body: { kind, model, effort: "", confirm: true },
      });
      chpCancelSettingsRefresh();
      const switchedKind = (res && res.kind) || kind;
      // Leave preview mode and drop the old catalog cache; the pop re-renders
      // with the new engine's live model list.
      chpPreviewSeq++;
      chpEnginePreview = "";
      chpPreviewInfo = null;
      chpPreviewKind = "";
      chpPreviewModel = "";
      chpPreviewLoading = false;
      chpPreviewErr = false;
      chpEngineErr = "";
      chpEngineSaving = false;
      chpEngineMenuOpen = false;
      chpModelsInfo = null;
      chpModelsKind = "";
      chpModelsLoading = false;
      chpModelsErr = false;
      chpPopSig = "";
      ensureChpEngines(true);
      if (res && res.mode === "handover") {
        // Same optimistic handover pattern as the manual CTA: the trigger dot
        // stays in the working state until the snapshot carries r.handover.
        chpStartOptimisticHandover();
        if (typeof res.pct === "number" && sup.router) sup.router.context = res.pct;
      } else if (sup.router) {
        sup.router.kind = chpKindKey(switchedKind);
        sup.router.model = model;
        sup.router.pending = !!sup.router.alive;
      }
      if (res && res.settings && typeof res.settings === "object") {
        chpSyncSettingsBase(res.settings, sup.router);
      }
      renderCollieHead();
      renderCollieHeadPop();
      renderRouterPendingBars();
      ensureChpPopData(chpKindKey(switchedKind), { refreshSettings: false }).then(() => {
        if (chpOpen) { chpPopSig = ""; renderCollieHeadPop(); }
      }).catch(() => {});
      toast(tx("collie.head.engineSwitched", "已切换到 {engine}，记忆自动保留，正在开启新会话", { engine: chpEngineLabel(switchedKind) }));
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } catch (err) {
      chpEngineSaving = false;
      chpEngineErr = chpEngineErrText(err && err.code, err);
      chpPopSig = "";
      renderCollieHeadPop();
      toast(chpEngineErr, "attn");
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    }
  }

  async function chpRestorePrimary() {
    if (chpRestoringPrimary) return;
    chpRestoringPrimary = true;
    chpPopSig = "";
    renderCollieHeadPop();
    try {
      const res = await api("/api/super/router/recover", {
        method: "POST",
        body: { restore_primary: true },
      });
      chpRestoringPrimary = false;
      chpModelsInfo = null;
      chpModelsKind = "";
      chpModelsLoading = false;
      chpModelsErr = false;
      chpEnginesLoaded = false;
      chpPopSig = "";
      if (sup.router) {
        sup.router.fallback_active = false;
        if (res && res.kind) sup.router.kind = chpKindKey(res.kind);
        if (res && typeof res.model === "string") sup.router.model = res.model;
        if (res && res.mode === "handover") chpStartOptimisticHandover();
      }
      if (res && res.settings && typeof res.settings === "object") {
        chpSyncSettingsBase(res.settings, sup.router);
      }
      renderCollieHead();
      renderCollieHeadPop();
      renderRouterPendingBars();
      const lbl = (res && res.label) || chpEngineLabel((res && res.kind) || chpCurrentWebKind());
      toast(tx("collie.head.fallbackRestored", "已切回主模型 {name}，正在开启新会话", { name: lbl }));
      api("/api/super").then((d) => applyLiveSuper(d)).catch(() => {});
    } catch (err) {
      chpRestoringPrimary = false;
      chpPopSig = "";
      renderCollieHeadPop();
      toast(err?.message || tx("collie.quotaSwitchFailed", "切换失败，请稍后重试"), "attn");
    }
  }

  function initCollieHeadPop() {
    if (chpInitBound) return;
    const btn = chpBtnEl(), pop = chpPopEl();
    if (!btn || !pop) return;
    chpInitBound = true;

    const openPop = () => {
      chpOpen = true;
      btn.setAttribute("aria-expanded", "true");
      try { closeCollieMenus(); } catch {}
      try { if (superSearchOpen && typeof closeSuperSearchFn === "function") closeSuperSearchFn(false); } catch {}
      renderCollieHead();
      renderCollieHeadPop();
      requestAnimationFrame(chpFocusInsidePop);
      ensureChpPopData(chpCurrentKind()).then(() => {
        if (chpOpen) { chpPopSig = ""; renderCollieHeadPop(); chpFocusInsidePop(true); }
      }).catch(() => {});
      ensureChpEngines().then(() => {
        if (chpOpen) { chpPopSig = ""; renderCollieHeadPop(); }
      }).catch(() => {});
      // Phones use the full-width pop (calc(100vw - 24px)); the anchor area's
      // inline alignment cannot guarantee symmetric 12px gutters there, so the
      // JS clamp owns placement from the first frame. Older engines without
      // anchor positioning take the same path.
      if (!supportsChpNativeAnchor() || window.innerWidth <= 430) {
        requestAnimationFrame(() => { if (chpOpen) positionChpPopJS(); });
      } else {
        // Anchor positioning + position-try fallbacks normally keep it on-screen;
        // re-check after the top-layer paint and JS-clamp only if clipped.
        const clipClampIfNeeded = () => {
          if (!chpOpen || !pop.getBoundingClientRect || pop.classList.contains("is-js-pos")) return;
          const rc = pop.getBoundingClientRect();
          if (rc.left < 8 || rc.right > window.innerWidth - 8 || rc.top < 8 || rc.bottom > window.innerHeight - 8) {
            positionChpPopJS();
          }
        };
        requestAnimationFrame(clipClampIfNeeded);
        // The 180ms entrance animation starts at scale(.96) with a top-left
        // origin, so the first painted rect is temporarily ~4% narrower and
        // can hide a real right-edge clip. Re-check once it has settled.
        setTimeout(clipClampIfNeeded, 260);
      }
    };

    pop.addEventListener("beforetoggle", (e) => {
      const opening = e && e.newState === "open";
      if (opening) openPop();
      else { chpOpen = false; btn.setAttribute("aria-expanded", "false"); }
    });
    pop.addEventListener("toggle", (e) => {
      const open = !!(e && e.newState === "open");
      chpOpen = open;
      btn.setAttribute("aria-expanded", open ? "true" : "false");
      if (!open) {
        pop.classList.remove("chp-fallback-open");
        chpEngineMenuOpen = false;
      }
    });
    pop.addEventListener("keydown", (e) => {
      // The engine dropdown owns Escape/arrows/Home/End while focus is in
      // its trigger/list so the generic radio roving never hijacks them.
      if (chpEngineMenuKey(e)) return;
      if (e.key === "Escape") {
        e.stopPropagation();
        closeCollieHeadPop();
        try { btn.focus({ preventScroll: true }); } catch { try { btn.focus(); } catch {} }
        return;
      }
      if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
      const rows = $$('[role="radio"]', pop);
      if (!rows.length) return;
      const idx = rows.indexOf(document.activeElement);
      const next = idx < 0 ? 0 : (idx + (e.key === "ArrowDown" ? 1 : rows.length - 1)) % rows.length;
      e.preventDefault();
      try { rows[next].focus({ preventScroll: true }); } catch { try { rows[next].focus(); } catch {} }
      rows[next].click();
    });

    window.addEventListener("resize", queueChpReposition, { passive: true });
    window.addEventListener("scroll", (e) => {
      if (e.target && pop.contains && pop.contains(e.target)) return;
      queueChpReposition();
    }, { passive: true, capture: true });
    window.addEventListener("collie:lang", () => {
      chpSig = "";
      chpPopSig = "";
      renderCollieHead();
      if (chpOpen) renderCollieHeadPop();
    });

    if (!hasNativePopover) {
      // Progressive-enhancement path for engines without the Popover API.
      btn.addEventListener("click", (e) => {
        e.preventDefault();
        e.stopPropagation();
        if (chpPopShown(pop)) { closeCollieHeadPop(); return; }
        pop.hidden = false;
        pop.classList.add("chp-fallback-open");
        openPop();
      });
      document.addEventListener("click", (e) => {
        if (!chpOpen || !e.target || !e.target.closest) return;
        if (e.target.closest("#collie-head-pop") || e.target.closest("#collie-head-btn")) return;
        closeCollieHeadPop();
      });
      document.addEventListener("keydown", (e) => {
        if (e.key === "Escape" && chpOpen) {
          closeCollieHeadPop();
          try { btn.focus(); } catch {}
        }
      });
    }

    // Action delegation: the pop body is replaced wholesale on every signature
    // change, so model/engine/handover clicks are handled at document level.
    document.addEventListener("click", (e) => {
      if (!e.target || !e.target.closest) return;
      // Click outside the engine dropdown closes its list. Defer the
      // re-render to a microtask so the same click can still activate a pop
      // action underneath the overlay (that action's own render picks up
      // the cleared open flag via the signature).
      if (chpEngineMenuOpen && !e.target.closest("[data-engine-dd]")) {
        chpEngineMenuOpen = false;
        chpPopSig = "";
        queueMicrotask(() => { if (chpOpen) renderCollieHeadPop(); });
      }
      const engToggle = e.target.closest("[data-engine-menu-toggle]");
      if (engToggle && pop.contains(engToggle)) { chpToggleEngineMenu(); return; }
      const engOpt = e.target.closest("[data-engine-opt]");
      if (engOpt && pop.contains(engOpt)) {
        chpSetEngineMenuOpen(false);
        chpChooseEngine(engOpt.dataset.engineOpt || "");
        return;
      }
      const previewModel = e.target.closest("[data-preview-model]");
      if (previewModel && pop.contains(previewModel)) { chpPickPreviewModel(previewModel.dataset.previewModel || ""); return; }
      const engCancel = e.target.closest("[data-engine-cancel]");
      if (engCancel && pop.contains(engCancel) && !engCancel.disabled) { chpCancelEnginePreview(); return; }
      const engConfirm = e.target.closest("[data-engine-confirm]");
      if (engConfirm && pop.contains(engConfirm) && !engConfirm.disabled) { chpConfirmEngineSwitch(); return; }
      const retryModels = e.target.closest("[data-models-retry]");
      if (retryModels && pop.contains(retryModels)) {
        if (chpEnginePreview) {
          chpChooseEngine(chpEnginePreview, { refresh: true });
        } else {
          ensureChpPopData(chpCurrentKind(), { refresh: true }).then(() => {
            if (chpOpen) { chpPopSig = ""; renderCollieHeadPop(); chpFocusInsidePop(true); }
          }).catch(() => {});
        }
        return;
      }
      const restoreBtn = e.target.closest("[data-restore-primary]");
      if (restoreBtn && pop.contains(restoreBtn) && !restoreBtn.disabled) { chpRestorePrimary(); return; }
      const pick = e.target.closest("[data-pick-model]");
      if (pick && pop.contains(pick)) { chpPickModel(pick.dataset.pickModel || ""); return; }
      const ho = e.target.closest("[data-handover-btn]");
      if (ho && pop.contains(ho) && !ho.disabled) chpManualHandover();
    });
    // Opening the other top-right surfaces must dismiss the head pop first.
    document.addEventListener("click", (e) => {
      if (e.target && e.target.closest && (e.target.closest("#collie-menu-btn") || e.target.closest("#super-search-btn"))) {
        closeCollieHeadPop();
      }
    }, true);
  }
  initCollieHeadPop();

