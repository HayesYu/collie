  // ───────────────────────────── automation view
  function parseAutoHashTab(h) {
    const s = String(h || "");
    if (!s.startsWith("#/auto?")) return "";
    try {
      const raw = (new URLSearchParams(s.slice(7)).get("tab") || "").trim().toLowerCase();
      return ["memory", "timers", "inbox", "integrations", "settings", "hooks", "threads"].includes(raw) ? normalizeAutoTab(raw) : "";
    } catch { return ""; }
  }
  function normalizeAutoTab(t) {
    if (t === "hooks") return "integrations";
    if (t === "threads") return "inbox";
    return ["memory", "timers", "inbox", "integrations", "settings"].includes(t) ? t : "memory";
  }
  let autoTab = normalizeAutoTab(store.get("autoTab", "memory"));
  var pendingFocusTimerId = "";
  function focusPendingTimerRow(body) {
    const id = String(pendingFocusTimerId || "").trim();
    if (!id || !body) return false;
    const escId = typeof CSS !== "undefined" && CSS.escape ? CSS.escape(id) : id.replace(/["\\]/g, "\\$&");
    const row = body.querySelector?.(`.tm-row[data-timer-id="${escId}"]`)
      || body.querySelector?.(`[data-del-timer="${escId}"]`)?.closest?.(".tm-row");
    if (!row) return false;
    pendingFocusTimerId = "";
    const reduced = typeof prefersReducedMotion === "function" && prefersReducedMotion();
    row.scrollIntoView?.({ behavior: reduced ? "auto" : "smooth", block: "center" });
    row.classList?.remove("is-timer-focus");
    void row.offsetWidth;
    row.classList?.add("is-timer-focus");
    setTimeout(() => row.classList?.remove("is-timer-focus"), 1550);
    return true;
  }
  let inboxThread = "";
  let inboxRoutesOpen = false;
  const inboxExpanded = new Set();
  const timerRunsOpen = new Set();
  let inboxLoadSeq = 0;
  let inboxPeerNames = {};
  let inboxPeersPromise = null;
  let autoTimer;
  let intPayload = null;
  let peersPayload = null;
  const PEER_OV_DEFAULT_MAX = 5;
  let peerOvExpanded = false;
  let pluginsPayload = null;
  let plgBatchChecking = false;
  let plgBatchPreviewCache = null; // { resp, at }
  let intModalKind = null;
  let intModalDraft = null;
  let intPairTimer = null;
  let intOnboardPollTimer = null;
  let intOnboardTickTimer = null;
  let peerScanStream = null;
  let peerScanRAF = 0;
  const PEER_JOIN_BASE = "https://lihuanyu0w0.github.io/collie/join/#";
  const PEER_MODES_ZH = [
    {
      id: "advise",
      label: "只读协查与知会",
      short: "只读协查",
      rec: "推荐",
      desc: "查清并拟回复、建议记笔记，不提议本机改动",
    },
    {
      id: "notify",
      label: "只留便签，不唤醒 Collie",
      short: "只留便签",
      rec: "",
      desc: "把来信原文留在聊天里，不自动查证、不耗额度",
    },
    {
      id: "propose",
      label: "协查并可提议执行",
      short: "查完给方案",
      rec: "",
      desc: "协查、记笔记，协助/接力时先核条件并给方案，批准再干活",
    },
  ];
  const getPeerModes = () => PEER_MODES_ZH.map((m) => ({
    id: m.id,
    label: tx(`peer.mode.${m.id}.label`, m.label),
    short: tx(`peer.mode.${m.id}.short`, m.short),
    rec: m.rec ? tx("common.recommended", m.rec) : "",
    desc: tx(`peer.mode.${m.id}.desc`, m.desc),
  }));
  const peerModeInfo = (id) => {
    const list = getPeerModes();
    return list.find((m) => m.id === id) || list[0];
  };
  const PEER_MODE_TEXT = new Proxy({}, { get(_t, p) { return typeof p === "string" ? peerModeInfo(p).label : undefined; } });
  const INT_STATUS_ZH = {
    connected: "已连通",
    connecting: "连接中",
    error: "连接异常",
    unconfigured: "未配置",
    disabled: "已暂停",
  };
  const INT_STATUS_TEXT = new Proxy(INT_STATUS_ZH, { get(t, p) { return typeof p === "string" && Object.prototype.hasOwnProperty.call(t, p) ? tx("int.st." + p, t[p]) : t[p]; } });
  const INT_ICONS = {
    feishu: `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 17.5V6.8l7.2 4.2L19 5.5v10.2c0 1.4-.9 2.6-2.3 2.9L9.8 20c-2.6.5-4.8-1-4.8-2.5Z"/><path d="M12.2 11 19 15.2"/></svg>`,
    github: `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 19c-4.5 1.4-4.5-2.3-6.2-2.8m12.4 5.6v-3.5a3 3 0 0 0-.8-2.3c2.8-.3 5.8-1.4 5.8-6.3a4.9 4.9 0 0 0-1.3-3.4 4.6 4.6 0 0 0-.1-3.4s-1.1-.3-3.5 1.3a12.1 12.1 0 0 0-6.4 0C6.5 2.6 5.4 2.9 5.4 2.9a4.6 4.6 0 0 0-.1 3.4A4.9 4.9 0 0 0 4 9.7c0 4.9 3 6 5.8 6.3a3 3 0 0 0-.8 2.3v3.5"/></svg>`,
    gitforge: `<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="6.5" cy="6.5" r="2.2"/><circle cx="6.5" cy="17.5" r="2.2"/><circle cx="17.5" cy="9.5" r="2.2"/><path d="M6.5 8.7v6.6M17.5 11.7c0 3.2-2.2 5.8-8.8 5.8"/></svg>`,
    peers: `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 19.5V10.5L6.8 5.2L10.2 8.8H12.2L16.2 10.6C17 11 17 12.2 16.2 12.8L13.8 14.3C12.4 15.1 11.4 16.5 11.4 18.2V19.5"/><circle cx="10.4" cy="11.2" r="0.85" fill="currentColor" stroke="none"/><path d="M10.5 7.2L12.5 3.8L15.4 7H17.2L20.8 8.7C21.5 9.1 21.5 10.2 20.8 10.7L18.5 12.1"/></svg>`,
    plug: `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 22v-5M9 8V2M15 8V2M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z"/></svg>`,
    chat: `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2zM8 9h8M8 13h5"/></svg>`,
    cpu: `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="4" y="4" width="16" height="16" rx="2"/><rect x="9" y="9" width="6" height="6"/><path d="M9 1v3M15 1v3M9 20v3M15 20v3M20 9h3M20 14h3M1 9h3M1 14h3"/></svg>`,
    terminal: `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m4 17 6-6-6-6M12 19h8"/></svg>`,
    plus: `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M5 12h14"/></svg>`,
    download: `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3v12m0 0-4-4m4 4 4-4M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2"/></svg>`,
    refresh: `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>`,
    arrowUp: `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5m0 0-5 5m5-5 5 5"/></svg>`,
  };
  const getIntCliHintCard = () => ({
    kind: "gitforge-cli-hint",
    name: tx("int.customCliName", "自定义代码托管 CLI"),
    subtitle: tx("int.customCliSub", "可插拔本机 CLI 适配器 · 零公网门槛"),
    description: tx("int.customCliDesc", "在 ~/.collie/providers/ 放入声明式 JSON 插件，即可免公网追踪任意自建或企业 Git 平台的 MR 评审、评论 @我 与流水线失败。"),
  });
  function syncAutoTabsUI(activeTab) {
    const btns = $$("#auto-tabs button");
    for (const b of btns) {
      const on = b.dataset.tab === activeTab;
      b.classList.toggle("on", on);
      b.setAttribute?.("aria-selected", on ? "true" : "false");
      b.tabIndex = on ? 0 : -1;
    }
  }
  const autoTabsEl = $("#auto-tabs");
  if (autoTabsEl) {
    autoTabsEl.setAttribute?.("role", "tablist");
    autoTabsEl.setAttribute?.("aria-label", tx("auto.title", "自动化"));
    syncAutoTabsUI(autoTab);
    autoTabsEl.addEventListener("click", (e) => {
      const btn = e.target.closest("button");
      const t = btn?.dataset.tab;
      if (!t) return;
      if (view === "auto") captureViewScroll("auto", null, navCur);
      autoTab = normalizeAutoTab(t); store.set("autoTab", autoTab);
      if (location.hash.startsWith("#/auto?")) replaceHash("#/auto");
      btn.scrollIntoView?.({ block: "nearest", inline: "nearest" });
      const saved = scrollByRoute.get("auto:" + autoTab) || null;
      if ((!saved || !(saved.scrollTop > 0)) && $("#auto-body").scrollTop) {
        markProgrammaticScroll();
        $("#auto-body").scrollTop = 0;
      }
      openAuto(saved);
    });
    autoTabsEl.addEventListener("keydown", (e) => {
      const btns = $$("#auto-tabs button");
      if (!btns.length) return;
      const cur = btns.indexOf(document.activeElement);
      if (cur < 0) return;
      let next = -1;
      if (e.key === "ArrowRight") next = (cur + 1) % btns.length;
      else if (e.key === "ArrowLeft") next = (cur - 1 + btns.length) % btns.length;
      else if (e.key === "Home") next = 0;
      else if (e.key === "End") next = btns.length - 1;
      if (next < 0) return;
      e.preventDefault();
      btns[next].focus?.({ preventScroll: true });
      btns[next].scrollIntoView?.({ block: "nearest", inline: "nearest" });
      btns[next].click?.();
    });
  }

  // Clicking 自动化 while integrations or local plugins have errors jumps straight to 接入,
  // and resets migrated/removed tabs (such as legacy "settings") back to memory.
  const jumpAutoIntegrationsOnErr = () => {
    if (((sup.integrations_summary?.error || 0) + (sup.plugins_summary?.error || 0)) > 0) {
      autoTab = "integrations"; store.set("autoTab", autoTab);
      scrollByRoute.delete("auto:integrations");
      if (view === "auto") { markProgrammaticScroll(); $("#auto-body").scrollTop = 0; openAuto(); }
    } else if (!["memory", "timers", "inbox", "integrations"].includes(autoTab)) {
      autoTab = "memory"; store.set("autoTab", autoTab);
    }
  };
  $("#nav-auto-sub")?.addEventListener("click", jumpAutoIntegrationsOnErr);
  $("#nav-auto")?.addEventListener("click", jumpAutoIntegrationsOnErr);
  $("#rail-auto")?.addEventListener("click", jumpAutoIntegrationsOnErr);

  let autoOpenRAF = 0;
  let autoLoadSeq = 0;
  const INBOX_PAGE_SIZE = 40;
  let inboxRenderLimit = INBOX_PAGE_SIZE;
  let inboxObserver = null;
  let inboxObserverGen = 0;
  let inboxLoadingMore = false;
  let inboxLoadMoreRAF = 0;
  let inboxScrollFallbackCleanup = null;
  const autoCache = {
    memory: null,
    timers: null,       // { timers, activeCount, endedCount, endedHasMore, endedList, endedLoaded }
    inbox: null,        // { triggers, threads }
    integrations: null, // { intData, peersData }
    settings: null,     // { data }
  };
  let intWarmPromise = null;
  let settingsWarmPromise = null;
  let settingsCacheGen = 0;
  let pluginsFetchPromise = null;
  let pluginsFetchGen = 0;
  let larkCache = { at: 0, data: null, promise: null };

  function applyAutoBodyMode(body, tab) {
    if (!body) return;
    body.classList.toggle("is-integrations", tab === "integrations");
    if (body._renderedTab && body._renderedTab !== tab) gmIn(body, "is-gm-panel-in", 1);
    else if (body._renderedTab === tab) gmIn(body, "");
  }

  function plgSig(plg, loading) {
    return loading && !plg ? "L" : JSON.stringify(plg || null);
  }

  function fetchAutoPlugins() {
    if (pluginsFetchPromise) return pluginsFetchPromise;
    const gen = ++pluginsFetchGen;
    const p = api("/api/super/plugins", { etagKey: "plugins" }).then((plg) => {
      if (gen !== pluginsFetchGen) return pluginsPayload;
      if (plg && !plg._notModified) {
        pluginsPayload = plg;
        if (autoCache.integrations) autoCache.integrations.pluginsData = plg;
      }
      return pluginsPayload;
    }).catch(() => pluginsPayload).finally(() => {
      if (pluginsFetchPromise === p) pluginsFetchPromise = null;
      if (gen !== pluginsFetchGen || view !== "auto" || autoTab !== "integrations" || !intPayload) return;
      if (!pluginsPayload && (intPayload.integrations || []).some((x) => x.extra?.provider_type === "cli")) repaintIntegrationsGrid(true);
      else patchLocalPluginsSection($("#auto-body"), pluginsPayload, false);
    });
    return (pluginsFetchPromise = p);
  }

  function warmAutoIntegrations() {
    if (!pluginsPayload && !pluginsFetchPromise) fetchAutoPlugins();
    if (autoCache.integrations) return Promise.resolve(autoCache.integrations);
    if (intWarmPromise) return intWarmPromise;
    intWarmPromise = Promise.all([
      api("/api/super/integrations", { etagKey: "integrations" }).catch(() => null),
      fetchSuperPeers({ maxAgeMs: 5000 }).catch(() => null),
    ]).then(([r, pr]) => {
      const nextInt = r && !r._notModified ? r : intPayload;
      const nextPeers = pr && !pr._notModified ? pr : (peersPayload || superPeersCache);
      if (nextInt) {
        intPayload = nextInt;
        if (nextPeers) peersPayload = nextPeers;
        autoCache.integrations = { intData: nextInt, peersData: peersPayload, pluginsData: pluginsPayload };
      } else if (nextPeers) {
        peersPayload = nextPeers;
      }
      if (nextPeers) refreshInboxIfStale();
      return autoCache.integrations;
    }).finally(() => {
      intWarmPromise = null;
    });
    return intWarmPromise;
  }

  function cacheSettingsData(resp, fromWrite = false) {
    if (!resp || typeof resp !== "object" || !resp.settings || typeof resp.settings !== "object") {
      return autoCache.settings?.data || null;
    }
    if (fromWrite) {
      settingsCacheGen++;
      settingsWarmPromise = null;
    }
    const prev = autoCache.settings?.data;
    const merged = prev && typeof prev === "object"
      ? { ...prev, ...resp, settings: { ...resp.settings } }
      : { ...resp, settings: { ...resp.settings } };
    autoCache.settings = { data: merged };
    return merged;
  }

  function fetchSettingsCached() {
    if (settingsWarmPromise) return settingsWarmPromise;
    if (!autoCache.settings?.data) apiEtags.delete("settings");
    const gen = settingsCacheGen;
    const p = api("/api/super/settings", { etagKey: "settings" }).then((r) => {
      if (r?._notModified || gen !== settingsCacheGen) return autoCache.settings?.data || null;
      const merged = cacheSettingsData(r);
      if (merged?.settings) recommendedBase = { ...(recommendedBase || {}), ...merged.settings };
      return merged;
    }).finally(() => {
      if (settingsWarmPromise === p) settingsWarmPromise = null;
    });
    return (settingsWarmPromise = p);
  }

  function scheduleAutoWarmup() {
    const nbNeedsWarm = typeof needsNotebookWarmup === "function" && needsNotebookWarmup();
    if (!nbNeedsWarm && (autoCache.integrations || intWarmPromise) && (autoCache.settings || settingsWarmPromise)) return;
    const run = () => {
      if (document.hidden || isLoginVisible()) return;
      if (typeof warmNotebook === "function") warmNotebook();
      if (!autoCache.integrations) warmAutoIntegrations();
      if (!autoCache.settings) fetchSettingsCached().catch(() => null);
    };
    if (typeof requestIdleCallback === "function") requestIdleCallback(run, { timeout: 1200 });
    else setTimeout(run, 350);
  }

  function formatLarkStatusText(l, mode) {
    if (!l) return "";
    if (mode === "integrations") {
      return l.ready ? tx("int.larkReadyInt", "已就绪：发给 {who}（以机器人身份）", { who: l.who || tx("int.larkLocalUser", "本机登录用户") }) : tx("int.larkProblemInt", "{problem}，当前不可用", { problem: l.problem });
    }
    return l.ready ? tx("int.larkReadySet", "发给 {who}（以机器人身份）", { who: l.who || tx("int.larkCliUser", "lark-cli 登录的人") }) : tx("int.larkProblemSet", "{problem}，所以不会发", { problem: l.problem });
  }

  function loadLarkStatus(sel, mode, fresh = false) {
    const apply = (l) => {
      const el = $(sel);
      if (el && l) el.textContent = formatLarkStatusText(l, mode);
    };
    if (!fresh && larkCache.data && Date.now() - larkCache.at < 60000) {
      apply(larkCache.data);
      return;
    }
    if (!fresh && larkCache.promise) {
      larkCache.promise.then(apply).catch(() => {});
      return;
    }
    const p = api(fresh ? "/api/super/lark?fresh" : "/api/super/lark").then((l) => {
      larkCache = { at: Date.now(), data: l, promise: null };
      apply(l);
      return l;
    }).catch(() => {
      larkCache.promise = null;
      return null;
    });
    if (!fresh) larkCache.promise = p;
  }

  let autoScrollRAF = 0;
  function cancelAutoScrollRestore() {
    if (autoScrollRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(autoScrollRAF);
      autoScrollRAF = 0;
    }
  }
  function prepAutoScrollBeforeRender(body, restore) {
    cancelAutoScrollRestore();
    if (!body) return;
    if ((!restore || !(restore.scrollTop > 0)) && body.scrollTop) {
      markProgrammaticScroll();
      body.scrollTop = 0;
    }
  }
  function restoreAutoScroll(body, restore) {
    if (!body || !restore || !(restore.scrollTop > 0)) return;
    cancelAutoScrollRestore();
    const targetTop = restore.scrollTop;
    const apply = () => {
      autoScrollRAF = 0;
      if (view !== "auto" || !body.isConnected) return;
      markProgrammaticScroll();
      body.scrollTop = targetTop;
    };
    if (typeof requestAnimationFrame === "function") {
      autoScrollRAF = requestAnimationFrame(apply);
    } else {
      apply();
    }
  }

  function renderAutoTabFromCache(body, tab, restore = null) {
    if (!body) return false;
    if (tab === "memory" && autoCache.memory) {
      const r = autoCache.memory;
      memData = r;
      applyAutoBodyMode(body, "memory");
      body._memSig = computeMemorySig(r);
      body._renderedTab = "memory";
      body._tabRendered = true;
      renderMemoryView(body, r, { preserveOpen: false, restore });
      restoreAutoScroll(body, restore);
      return true;
    }
    if (tab === "timers" && autoCache.timers) {
      const c = autoCache.timers;
      applyAutoBodyMode(body, "timers");
      body._timersSig = computeTimersSig(c);
      body._renderedTab = "timers";
      body._tabRendered = true;
      body.innerHTML = timersHTML(c.timers, c);
      restoreAutoScroll(body, restore);
      return true;
    }
    if (tab === "inbox" && autoCache.inbox) {
      const c = autoCache.inbox;
      applyAutoBodyMode(body, "inbox");
      body._inboxSig = computeInboxSig(c.triggers, c.threads);
      body._inboxRendered = true;
      body._renderedTab = "inbox";
      body._tabRendered = true;
      body.innerHTML = inboxHTML(c.triggers, c.threads);
      scheduleInboxOverflowSync(body);
      restoreAutoScroll(body, restore);
      setupInboxInfiniteScroll(body);
      return true;
    }
    if (tab === "integrations" && autoCache.integrations) {
      const c = autoCache.integrations;
      intPayload = c.intData;
      if (c.peersData) peersPayload = c.peersData;
      if (c.pluginsData) pluginsPayload = c.pluginsData;
      const plgLoading = !pluginsPayload && !!pluginsFetchPromise;
      applyAutoBodyMode(body, "integrations");
      body._intSig = JSON.stringify({ r: c.intData, p: peersPayload });
      body._pluginsSig = plgSig(pluginsPayload, plgLoading);
      body._renderedTab = "integrations";
      body._tabRendered = true;
      body.innerHTML = integrationsHTML(c.intData, peersPayload, pluginsPayload, plgLoading);
      restoreAutoScroll(body, restore);
      return true;
    }
    if (tab === "settings" && autoCache.settings) {
      mountSettingsView(body, autoCache.settings.data);
      restoreAutoScroll(body, restore);
      return true;
    }
    return false;
  }

  function openAuto(restore = null) {
    autoTab = normalizeAutoTab(autoTab);
    store.set("autoTab", autoTab);
    memEditing = false;
    if (autoTab !== "memory") {
      cancelMemoryDeferredRender();
      clearMemoryHighlights();
      cancelMemorySearch();
      memQuery = "";
      memPreSearchOpen = null;
      memSearchRemote = null;
      clearMemInsUndo();
    }
    if (autoTab !== "inbox") {
      disconnectInboxObserver();
    }
    const body = $("#auto-body");
    const sameTabCached = body._renderedTab === autoTab && !!body._tabRendered
      && !(autoTab === "settings" && autoCache.settings && body._settingsSig !== computeSettingsSig(autoCache.settings.data));
    prepAutoScrollBeforeRender(body, restore);
    syncAutoTabsUI(autoTab);
    clearInterval(autoTimer);
    if (autoOpenRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(autoOpenRAF);
      autoOpenRAF = 0;
    }
    if (sameTabCached) {
      applyAutoBodyMode(body, autoTab);
      restoreAutoScroll(body, restore);
      if (autoTab === "inbox") setupInboxInfiniteScroll(body);
      if (autoTab === "timers") focusPendingTimerRow(body);
      if (typeof requestAnimationFrame === "function") {
        autoOpenRAF = requestAnimationFrame(() => {
          autoOpenRAF = 0;
          if (view === "auto") loadAuto(null);
        });
      } else {
        loadAuto(null);
      }
    } else if (renderAutoTabFromCache(body, autoTab, restore)) {
      if (autoTab === "timers") focusPendingTimerRow(body);
      if (typeof requestAnimationFrame === "function") {
        autoOpenRAF = requestAnimationFrame(() => {
          autoOpenRAF = 0;
          if (view === "auto") loadAuto(null);
        });
      } else {
        loadAuto(null);
      }
    } else {
      // Cold first load: keep existing layout width steady (do NOT toggle .is-integrations
      // before the new tab's DOM mounts) to guarantee zero cross-tab width jolt/flash.
      body._memSig = "";
      body._inboxSig = "";
      body._inboxRendered = false;
      body._timersSig = "";
      body._pluginsSig = "";
      body._intSig = "";
      body._settingsSig = "";
      body._settingsPlgSig = "";
      body._tabRendered = false;
      loadAuto(restore);
    }
    if ((autoTab !== "integrations" && !autoCache.integrations) || (autoTab !== "settings" && !autoCache.settings)) {
      scheduleAutoWarmup();
    }
    if (autoTab === "inbox") autoTimer = setInterval(() => { if (!document.hidden && !isLoginVisible()) loadAuto(); }, 4000);
    if (autoTab === "memory") autoTimer = setInterval(() => { if (!document.hidden && !memEditing && !isLoginVisible()) loadAuto(); }, 5000);
    if (autoTab === "integrations") autoTimer = setInterval(() => { if (!document.hidden && !$("#int-modal")?.open && !isLoginVisible()) loadAuto(); }, 25000);
  }

  function inboxTextId(id) {
    return "inbox-text-" + String(id ?? "").replace(/[^A-Za-z0-9_-]/g, "_");
  }
  function hasSelectionInside(root) {
    try {
      const sel = window.getSelection?.();
      if (!sel || !sel.toString()) return false;
      return !!(
        (sel.anchorNode && root.contains(sel.anchorNode))
        || (sel.focusNode && root.contains(sel.focusNode))
      );
    } catch { return false; }
  }
  function captureInboxScrollAnchor(body) {
    if (!body || body.clientHeight <= 0) return null;
    const scrollTop = body.scrollTop;
    if (scrollTop <= 0) return { scrollTop: 0, id: "", offset: 0 };
    const bodyTop = body.getBoundingClientRect().top;
    for (const row of body.querySelectorAll(".inbox-row")) {
      const rect = row.getBoundingClientRect();
      if (rect.bottom > bodyTop + 1) {
        return { scrollTop, id: row.dataset.inboxId || "", offset: rect.top - bodyTop };
      }
    }
    return { scrollTop, id: "", offset: 0 };
  }
  function restoreInboxScrollAnchor(body, anchor) {
    if (!body || !anchor || body.clientHeight <= 0) return;
    if (anchor.id) {
      const row = [...body.querySelectorAll(".inbox-row")].find((el) => el.dataset.inboxId === anchor.id);
      if (row) {
        const bodyTop = body.getBoundingClientRect().top;
        const rowTop = row.getBoundingClientRect().top;
        const target = Math.max(0, body.scrollTop + (rowTop - bodyTop) - anchor.offset);
        markProgrammaticScroll();
        body.scrollTop = target;
        return;
      }
    }
    if (anchor.scrollTop > 0) {
      markProgrammaticScroll();
      body.scrollTop = anchor.scrollTop;
    }
  }
  function syncInboxRow(row) {
    if (!row) return false;
    const id = String(row.dataset?.inboxId || "");
    const textEl = row.querySelector(".inbox-text");
    const btn = row.querySelector(".inbox-toggle");
    if (!id || !textEl || !btn) return false;
    const expanded = inboxExpanded.has(id);
    row.classList.toggle("is-expanded", expanded);
    const truncated = !expanded && textEl.clientHeight > 0 && textEl.scrollHeight > textEl.clientHeight + 1;
    const expandable = expanded || truncated;
    row.classList.toggle("is-expandable", expandable);
    btn.hidden = !expandable;
    btn.setAttribute("aria-expanded", expanded ? "true" : "false");
    const togTxt = expanded ? tx("common.collapse", "收起") : tx("common.expand", "展开");
    btn.setAttribute("aria-label", `${togTxt} #${id}`);
    const lbl = btn.querySelector(".inbox-toggle-lbl");
    if (lbl) lbl.textContent = togTxt;
    return expandable;
  }
  function syncInboxRows(rows) {
    if (!rows || !rows.length) return;
    // Two-phase read-then-write batching prevents O(N) forced synchronous layout thrashing.
    const measured = [];
    for (const row of rows) {
      const id = String(row.dataset?.inboxId || "");
      const textEl = row.querySelector(".inbox-text");
      const btn = row.querySelector(".inbox-toggle");
      if (!id || !textEl || !btn) continue;
      const expanded = inboxExpanded.has(id);
      const truncated = !expanded && textEl.clientHeight > 0 && textEl.scrollHeight > textEl.clientHeight + 1;
      measured.push({ row, id, btn, expanded, expandable: expanded || truncated });
    }
    for (const m of measured) {
      m.row.classList.toggle("is-expanded", m.expanded);
      m.row.classList.toggle("is-expandable", m.expandable);
      m.btn.hidden = !m.expandable;
      m.btn.setAttribute("aria-expanded", m.expanded ? "true" : "false");
      const togTxt = m.expanded ? tx("common.collapse", "收起") : tx("common.expand", "展开");
      m.btn.setAttribute("aria-label", `${togTxt} #${m.id}`);
      const lbl = m.btn.querySelector(".inbox-toggle-lbl");
      if (lbl) lbl.textContent = togTxt;
    }
  }
  function syncInboxOverflow(root = $("#auto-body")) {
    if (!root) return;
    syncInboxRows([...root.querySelectorAll(".inbox-row")]);
  }
  let inboxOverflowRAF = 0;
  function cancelInboxOverflowSync() {
    if (inboxOverflowRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(inboxOverflowRAF);
      inboxOverflowRAF = 0;
    }
  }
  function scheduleInboxOverflowSync(root = $("#auto-body")) {
    if (!root) return;
    cancelInboxOverflowSync();
    const run = () => {
      inboxOverflowRAF = 0;
      if (view === "auto" && autoTab === "inbox") syncInboxOverflow(root);
    };
    if (typeof requestAnimationFrame === "function") {
      inboxOverflowRAF = requestAnimationFrame(run);
    } else {
      run();
    }
  }
  function filteredInboxTriggers(ts) {
    const list = Array.isArray(ts) ? ts : [];
    return inboxThread ? list.filter((t) => t.thread === inboxThread) : list;
  }
  function disconnectInboxObserver() {
    inboxObserverGen++;
    inboxLoadingMore = false;
    cancelInboxOverflowSync();
    if (inboxLoadMoreRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(inboxLoadMoreRAF);
      inboxLoadMoreRAF = 0;
    }
    if (inboxObserver) {
      try { inboxObserver.disconnect(); } catch {}
      inboxObserver = null;
    }
    if (inboxScrollFallbackCleanup) {
      try { inboxScrollFallbackCleanup(); } catch {}
      inboxScrollFallbackCleanup = null;
    }
  }
  function loadMoreInboxRows(body = $("#auto-body")) {
    if (inboxLoadingMore) return false;
    if (!body || view !== "auto" || autoTab !== "inbox" || !autoCache.inbox) return false;
    const shown = filteredInboxTriggers(autoCache.inbox.triggers);
    if (inboxRenderLimit >= shown.length) {
      disconnectInboxObserver();
      return false;
    }
    const gen = inboxObserverGen;
    inboxLoadingMore = true;
    const foot = body.querySelector?.("#inbox-feed-foot");
    if (inboxObserver && foot && typeof inboxObserver.unobserve === "function") {
      try { inboxObserver.unobserve(foot); } catch {}
    }
    const commit = () => {
      inboxLoadMoreRAF = 0;
      if (gen !== inboxObserverGen || view !== "auto" || autoTab !== "inbox" || !autoCache.inbox) {
        inboxLoadingMore = false;
        return;
      }
      const curShown = filteredInboxTriggers(autoCache.inbox.triggers);
      const prevLimit = Math.min(inboxRenderLimit, curShown.length);
      const nextLimit = Math.min(curShown.length, prevLimit + INBOX_PAGE_SIZE);
      if (nextLimit <= prevLimit) {
        inboxLoadingMore = false;
        disconnectInboxObserver();
        return;
      }
      inboxRenderLimit = nextLimit;
      const batch = curShown.slice(prevLimit, nextLimit);
      const ul = body.querySelector?.("#inbox-list");
      if (ul && typeof ul.insertAdjacentHTML === "function" && batch.length) {
        const beforeCount = ul.children ? ul.children.length : 0;
        const fmtCtx = buildInboxThreadFormatCtx(autoCache.inbox.triggers, autoCache.inbox.threads);
        ul.insertAdjacentHTML("beforeend", batch.map((t) => inboxRowHTML(t, fmtCtx)).join(""));
        const added = ul.children ? [...ul.children].slice(beforeCount) : [];
        if (added.length) syncInboxRows(added);
        else syncInboxOverflow(body);
      } else {
        const prevTop = body.scrollTop;
        body.innerHTML = inboxHTML(autoCache.inbox.triggers, autoCache.inbox.threads);
        syncInboxOverflow(body);
        markProgrammaticScroll();
        body.scrollTop = prevTop;
      }
      body._inboxSig = computeInboxSig(autoCache.inbox.triggers, autoCache.inbox.threads);
      const curFoot = body.querySelector?.("#inbox-feed-foot");
      const remaining = Math.max(0, curShown.length - inboxRenderLimit);
      if (curFoot) {
        if (remaining > 0) {
          curFoot.setAttribute?.("data-inbox-sentinel", "more");
          curFoot.dataset.inboxSentinel = "more";
          curFoot.classList.remove("is-done");
          const st = curFoot.querySelector?.(".inbox-feed-status");
          if (st) st.textContent = tx("inbox.loadingMore", "正在加载更多…");
        } else {
          curFoot.removeAttribute?.("data-inbox-sentinel");
          delete curFoot.dataset.inboxSentinel;
          curFoot.classList.add("is-done");
          const st = curFoot.querySelector?.(".inbox-feed-status");
          if (st) st.textContent = tx("inbox.allShown", "已显示全部 {n} 条", { n: curShown.length });
        }
      }
      inboxLoadingMore = false;
      if (remaining > 0) {
        if (inboxObserver && curFoot && typeof inboxObserver.observe === "function") {
          try { inboxObserver.observe(curFoot); } catch {}
        } else {
          setupInboxInfiniteScroll(body);
        }
      } else {
        disconnectInboxObserver();
      }
    };
    if (typeof requestAnimationFrame === "function") {
      inboxLoadMoreRAF = requestAnimationFrame(commit);
    } else {
      commit();
    }
    return true;
  }
  function setupInboxInfiniteScroll(body = $("#auto-body")) {
    disconnectInboxObserver();
    if (!body || view !== "auto" || autoTab !== "inbox") return;
    const sentinel = body.querySelector?.('[data-inbox-sentinel="more"]');
    if (!sentinel) return;
    const gen = inboxObserverGen;
    if (typeof IntersectionObserver === "function") {
      inboxObserver = new IntersectionObserver((entries) => {
        if (gen !== inboxObserverGen) return;
        if (entries.some((e) => e.isIntersecting)) {
          loadMoreInboxRows(body);
        }
      }, {
        root: body,
        rootMargin: "0px 0px 240px 0px",
        threshold: 0,
      });
      inboxObserver.observe(sentinel);
    } else if (typeof body.addEventListener === "function") {
      const onScroll = () => {
        if (gen !== inboxObserverGen || inboxLoadingMore) return;
        if (body.scrollHeight - body.scrollTop - body.clientHeight <= 240) {
          loadMoreInboxRows(body);
        }
      };
      body.addEventListener("scroll", onScroll, { passive: true });
      inboxScrollFallbackCleanup = () => body.removeEventListener("scroll", onScroll);
      onScroll();
    }
  }
  function selectInboxThread(nextThread) {
    inboxThread = String(nextThread || "");
    inboxRenderLimit = INBOX_PAGE_SIZE;
    if (inboxThread) inboxRoutesOpen = false;
    const body = $("#auto-body");
    if (!body) return;
    disconnectInboxObserver();
    body._inboxRendered = false;
    if (autoCache.inbox) {
      if (body.scrollTop) {
        markProgrammaticScroll();
        body.scrollTop = 0;
      }
      body._inboxSig = computeInboxSig(autoCache.inbox.triggers, autoCache.inbox.threads);
      body._inboxRendered = true;
      body._renderedTab = "inbox";
      body._tabRendered = true;
      body.innerHTML = inboxHTML(autoCache.inbox.triggers, autoCache.inbox.threads);
      scheduleInboxOverflowSync(body);
      setupInboxInfiniteScroll(body);
    } else {
      loadAuto();
    }
  }
  function toggleInboxRow(row, id, { animate = true } = {}) {
    const key = String(id ?? row?.dataset?.inboxId ?? "");
    if (!row || !key) return false;
    const textEl = row.querySelector(".inbox-text");
    const wasExpanded = inboxExpanded.has(key);
    if (textEl?._inboxAnim) {
      try { textEl._inboxAnim.cancel(); } catch {}
      textEl._inboxAnim = null;
      textEl.style.overflow = "";
    }
    row.classList.remove("is-collapsing");
    const reduceMotion = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const canAnim = animate && !reduceMotion && textEl && typeof textEl.animate === "function";
    const startH = canAnim ? textEl.getBoundingClientRect().height : 0;
    if (wasExpanded) {
      inboxExpanded.delete(key);
    } else {
      inboxExpanded.add(key);
      if (inboxExpanded.size > 200) inboxExpanded.delete(inboxExpanded.values().next().value);
    }
    syncInboxRow(row);
    if (canAnim && startH > 0) {
      const endH = textEl.getBoundingClientRect().height;
      if (Math.abs(endH - startH) > 1) {
        if (wasExpanded) row.classList.add("is-collapsing");
        else textEl.style.overflow = "hidden";
        const anim = textEl.animate(
          [{ height: startH + "px" }, { height: endH + "px" }],
          { duration: wasExpanded ? 160 : 190, easing: "cubic-bezier(.22, 1, .36, 1)" },
        );
        textEl._inboxAnim = anim;
        const done = () => {
          if (textEl._inboxAnim !== anim) return;
          textEl._inboxAnim = null;
          textEl.style.overflow = "";
          row.classList.remove("is-collapsing");
        };
        anim.finished.then(done, done);
      }
    }
    return !wasExpanded;
  }
  if (typeof ResizeObserver === "function" && $("#auto-body")) {
    let lastAutoW = 0, autoResizeRAF = 0;
    new ResizeObserver(() => {
      const body = $("#auto-body");
      if (!body || view !== "auto" || autoTab !== "inbox") return;
      const w = Math.round(body.clientWidth);
      if (w <= 0 || w === lastAutoW) return;
      lastAutoW = w;
      if (autoResizeRAF) return;
      autoResizeRAF = requestAnimationFrame(() => {
        autoResizeRAF = 0;
        if (view === "auto" && autoTab === "inbox") syncInboxOverflow(body);
      });
    }).observe($("#auto-body"));
  }

  function hasPeerInboxRef(triggers, threads) {
    const ts = Array.isArray(triggers) ? triggers : [];
    const ths = Array.isArray(threads) ? threads : [];
    return ths.some((th) => isPeerThreadId(th?.id))
      || ts.some((t) => isPeerThreadId(t?.thread) || isPeerThreadId(t?.source));
  }
  function inboxPeerNameSignature(triggers, threads) {
    const ids = new Set();
    for (const th of Array.isArray(threads) ? threads : []) {
      const p = parsePeerThreadId(th?.id);
      if (p?.peerId) ids.add(p.peerId);
    }
    for (const t of Array.isArray(triggers) ? triggers : []) {
      const pt = parsePeerThreadId(t?.thread);
      if (pt?.peerId) ids.add(pt.peerId);
      const ps = parsePeerThreadId(t?.source);
      if (ps?.peerId) ids.add(ps.peerId);
    }
    if (!ids.size) return "";
    const parts = [];
    for (const id of [...ids].sort()) {
      parts.push(id + "=" + resolvePeerDisplayName(id, { triggers }));
    }
    return parts.join("|");
  }
  function refreshInboxIfStale() {
    const body = $("#auto-body");
    if (!body || view !== "auto" || autoTab !== "inbox" || !autoCache.inbox) return;
    if (pickOpen && body.contains(pickOpen)) return;
    const { triggers, threads } = autoCache.inbox;
    const sig = computeInboxSig(triggers, threads);
    if (sig === body._inboxSig && body._inboxRendered && body._renderedTab === "inbox") return;
    if (hasSelectionInside(body)) return;
    const anchor = body._inboxRendered ? captureInboxScrollAnchor(body) : null;
    disconnectInboxObserver();
    applyAutoBodyMode(body, "inbox");
    body._inboxSig = sig;
    body._inboxRendered = true;
    body._renderedTab = "inbox";
    body._tabRendered = true;
    body.innerHTML = inboxHTML(triggers, threads);
    scheduleInboxOverflowSync(body);
    restoreInboxScrollAnchor(body, anchor);
    setupInboxInfiniteScroll(body);
  }
  function ensureInboxPeersLoaded(triggers, threads) {
    if (peersPayload || autoCache.integrations?.peersData || inboxPeersPromise) return;
    if (!hasPeerInboxRef(triggers, threads)) return;
    inboxPeersPromise = fetchSuperPeers({ maxAgeMs: 5000 }).then((pr) => {
      const resolved = pr && !pr._notModified ? pr : superPeersCache;
      if (resolved) {
        peersPayload = resolved;
        if (autoCache.integrations) autoCache.integrations.peersData = resolved;
        refreshInboxIfStale();
      }
      return resolved || pr;
    }).catch(() => null).finally(() => {
      inboxPeersPromise = null;
    });
  }
  function computeInboxSig(triggers, threads) {
    const activeWorkers = (sup.workers || []).filter((w) => !w.ended).map((w) => w.name);
    return JSON.stringify({
      t: triggers,
      th: threads,
      f: inboxThread,
      lim: inboxRenderLimit,
      w: activeWorkers,
      tm: triggers.map((x) => when(x.at)),
      thm: threads.map((x) => when(x.last_at)),
      lang: curLang(),
      pn: inboxPeerNameSignature(triggers, threads),
    });
  }
  function computeMemoryWorkerSig() {
    const ws = typeof allKnownWorkers === "function" ? allKnownWorkers() : (sup.workers || []);
    return ws.map((w) => w.name + ":" + (w.label || "") + ":" + workerStatus(w)).join("|");
  }
  function computeMemorySig(r) {
    const base = r?.version ? `${r.version}|dc=${r.done_count || 0}` : JSON.stringify(r);
    return base + "|" + curLang() + "|" + computeMemoryWorkerSig();
  }
  function computeTimersSig(c) {
    return JSON.stringify({
      t: c?.timers || [],
      rr: c?.routineRuns || null,
      ec: c?.endedCount || 0,
      el: c?.endedList || [],
      em: !!c?.endedHasMore,
    });
  }
  function computeSettingsSig(r) {
    const s = r?.settings || null;
    const ms = (state.machines || []).filter((m) => !m.hub)
      .map((m) => `${m.id}:${m.alias || ""}:${m.name || ""}:${m.local ? 1 : 0}:${m.online ? 1 : 0}:${m.home || ""}`);
    return JSON.stringify({ s, rd: r?.router_dir || "", m: ms, lang: curLang() });
  }
  function computeSettingsPlgSig(r) {
    const wm = r?.settings?.worker_machine || "";
    const pRec = pluginCatalogByMachine.get("") || { dir: "~/.collie/agents", plugins: [], errors: [] };
    const wRec = wm ? (pluginCatalogByMachine.get(wm) || { plugins: [] }) : pRec;
    return JSON.stringify({ pd: pRec.dir || "~/.collie/agents", p: pRec.plugins, e: pRec.errors, wp: wRec.plugins });
  }
  function mountSettingsView(body, r, sig = computeSettingsSig(r)) {
    applyAutoBodyMode(body, "settings");
    body._settingsSig = sig;
    body._settingsPlgSig = computeSettingsPlgSig(r);
    body._renderedTab = "settings";
    body._tabRendered = true;
    body.innerHTML = settingsHTML(r);
    bindSettings($("#settings-form"));
  }
  function patchSettingsPluginsInPlace(body, nextSet) {
    const isPrefs = view === "prefs";
    const form = isPrefs ? $("#prefs-settings-form") : $("#settings-form");
    if (!body || !form || !form.isConnected) return false;
    if (!isPrefs && (view !== "auto" || autoTab !== "settings" || body._renderedTab !== "settings")) return false;
    const pRec = pluginCatalogByMachine.get("") || { dir: "~/.collie/agents", plugins: [], errors: [] };
    const box = form.querySelector?.("#eng-plugins-box");
    if (box) box.innerHTML = localPluginsListHTML();
    const dirPill = form.querySelector?.("[data-engine-plugins-sec] .eng-dir-pill");
    if (dirPill) dirPill.textContent = pRec.dir || "~/.collie/agents";
    const syncKind = (sel, html) => {
      if (!sel || pickOpen === sel || sel._html === html) return;
      const cur = sel.value;
      sel._html = html;
      sel.innerHTML = html;
      sel.value = cur;
      syncPick(sel);
    };
    if (form.router_kind) syncKind(form.router_kind, settingsRouterKindOptsHTML(form.router_kind.value));
    if (form.worker_kind) {
      const wm = form.worker_machine?.value ?? (nextSet?.settings?.worker_machine || "");
      syncKind(form.worker_kind, settingsWorkerKindOptsHTML(form.worker_kind.value, wm));
    }
    const ovMap = (nextSet?.settings?.engine_overrides && typeof nextSet.settings.engine_overrides === "object") ? nextSet.settings.engine_overrides : {};
    for (const [k, , defaultCmd] of ENGINE_OVERRIDE_ROWS) {
      const cmdEl = form["engine_override_cmd_" + k];
      if (!cmdEl) continue;
      const fileOv = builtinFileOverrideFor(k, "");
      const cmdVal = String(cmdEl.value || ovMap[k]?.command || "").trim();
      cmdEl.placeholder = fileOv
        ? tx("set.engineOverrideFilePh", "当前由文件覆盖：{cmd}（输入可在此接管）", { cmd: fileOv.command })
        : defaultCmd;
      const badge = cmdEl.closest?.(".eng-ov-main")?.querySelector?.(".eng-ov-badge");
      if (badge && !cmdVal) {
        badge.textContent = fileOv
          ? tx("set.engineOverrideFileTag", "文件：{file}", { file: fileOv.source_file || (k + ".json") })
          : tx("common.default", "默认");
      }
    }
    body._settingsPlgSig = computeSettingsPlgSig(autoCache.settings?.data || nextSet);
    return true;
  }

  async function loadAuto(restore = null) {
    const body = $("#auto-body");
    const targetTab = autoTab;
    const seq = ++autoLoadSeq;
    const captureKeepTop = (sameTab) => {
      if (restore || !sameTab) return null;
      const st = body.scrollTop;
      if (st <= 0 || body.clientHeight <= 0) return null;
      return { scrollTop: st, atBottom: body.scrollHeight - st - body.clientHeight <= AT_BOTTOM_PX };
    };
    const applyAfter = (keepTop) => {
      if (restore) restoreAutoScroll(body, restore);
      else if (keepTop && !keepTop.atBottom) { markProgrammaticScroll(); body.scrollTop = keepTop.scrollTop; }
    };
    try {
      if (targetTab === "inbox") {
        // Avoid tearing down the inbox DOM while the user is interacting with its dropdown.
        if (pickOpen && body.contains(pickOpen)) return;
        const iSeq = ++inboxLoadSeq;
        const r = await api("/api/super/triggers", { etagKey: "inbox" });
        if (seq !== autoLoadSeq || iSeq !== inboxLoadSeq || view !== "auto" || autoTab !== "inbox") return;
        if (pickOpen && body.contains(pickOpen)) return;
        let triggers, threads;
        if (r?._notModified && autoCache.inbox) {
          triggers = autoCache.inbox.triggers;
          threads = autoCache.inbox.threads;
        } else if (!r || r._notModified) {
          return;
        } else {
          triggers = r.triggers || [];
          threads = r.threads || [];
          if (r.peer_names && typeof r.peer_names === "object") {
            inboxPeerNames = { ...r.peer_names };
          }
          autoCache.inbox = { triggers, threads, peerNames: inboxPeerNames };
        }
        ensureInboxPeersLoaded(triggers, threads);
        const sameInbox = !!body._inboxRendered && (!body._renderedTab || body._renderedTab === "inbox");
        const sig = computeInboxSig(triggers, threads);
        if (sig === body._inboxSig && sameInbox) {
          restoreAutoScroll(body, restore);
          return;
        }
        // Preserve active user text selection during background refreshes.
        if (!restore && sameInbox && hasSelectionInside(body)) return;
        const focusToggleId = sameInbox && document.activeElement && body.contains(document.activeElement)
          ? document.activeElement.closest?.("[data-inbox-toggle]")?.dataset?.inboxToggle || ""
          : "";
        const focusRoutesBtn = sameInbox && document.activeElement && body.contains(document.activeElement)
          && !!document.activeElement.closest?.('[data-act="inbox-routes-toggle"]');
        const anchor = !restore && sameInbox ? captureInboxScrollAnchor(body) : null;
        disconnectInboxObserver();
        applyAutoBodyMode(body, "inbox");
        body._inboxSig = sig;
        body._inboxRendered = true;
        body._renderedTab = "inbox";
        body._tabRendered = true;
        gmKeyed(body, ".inbox-row", () => { body.innerHTML = inboxHTML(triggers, threads); }, sameInbox);
        scheduleInboxOverflowSync(body);
        if (restore) restoreAutoScroll(body, restore);
        else restoreInboxScrollAnchor(body, anchor);
        setupInboxInfiniteScroll(body);
        if (focusToggleId) {
          const btn = [...body.querySelectorAll("[data-inbox-toggle]")].find((el) => el.dataset.inboxToggle === focusToggleId);
          if (btn && !btn.hidden) btn.focus?.({ preventScroll: true });
        } else if (focusRoutesBtn) {
          body.querySelector?.('[data-act="inbox-routes-toggle"]')?.focus?.({ preventScroll: true });
        }
        return;
      } else if (targetTab === "memory") {
        const r = await api("/api/super/memory?summary=1&include_done=0", { etagKey: "memory" });
        if (seq !== autoLoadSeq || view !== "auto" || autoTab !== "memory" || memEditing) return;
        let nextData = r;
        if (r?._notModified) {
          if (!autoCache.memory) return;
          nextData = autoCache.memory;
        } else {
          // If server version changed, refresh cached files/done list cleanly.
          if (autoCache.memory?.version && nextData.version && autoCache.memory.version !== nextData.version) {
            memFileCache.clear();
            if (memDoneState.loaded) {
              memDoneState.version = "";
            }
          }
          autoCache.memory = nextData;
        }
        const sig = computeMemorySig(nextData);
        memData = nextData;
        if (sig !== body._memSig || body._renderedTab !== "memory" || !body.querySelector("#mem-content")) {
          const first = !body._memSig || body._renderedTab !== "memory";
          const keepTop = captureKeepTop(!first && !!body._tabRendered);
          applyAutoBodyMode(body, "memory");
          body._memSig = sig;
          body._renderedTab = "memory";
          body._tabRendered = true;
          renderMemoryView(body, memQuery.trim() && memSearchRemote ? buildRemoteSearchMemoryView(nextData, memSearchRemote) : nextData, {
            preserveOpen: !first && !memQuery.trim(),
            restore,
          });
          if (!memQuery.trim() && memDoneState.loaded && nextData.version && memDoneState.version !== nextData.version) {
            const doneFold = body.querySelector?.("details.mem-done[open]");
            if (doneFold) loadMoreDoneMemory(doneFold, { reset: true });
          }
          applyAfter(keepTop);
        } else if (restore) {
          restoreAutoScroll(body, restore);
        }
        return;
      } else if (targetTab === "timers") {
        const [r, routines] = await Promise.all([
          api("/api/super/timers?ended_limit=0", { etagKey: "timers" }),
          loadRecommendedRoutines().catch(() => null),
        ]);
        if (seq !== autoLoadSeq || view !== "auto" || autoTab !== "timers") return;
        let cacheObj = autoCache.timers;
        if (r?._notModified) {
          if (!cacheObj) return;
        } else {
          const prevEndedLoaded = !!cacheObj?.endedLoaded;
          const prevEndedList = prevEndedLoaded && cacheObj.endedCount === (r.ended_count ?? 0) ? (cacheObj.endedList || []) : [];
          const hasEndedMeta = typeof r.ended_count === "number";
          cacheObj = {
            timers: r.timers || [],
            routineRuns: (r.routine_runs && typeof r.routine_runs === "object") ? r.routine_runs : {},
            activeCount: typeof r.active_count === "number" ? r.active_count : null,
            endedCount: hasEndedMeta ? r.ended_count : null,
            endedHasMore: hasEndedMeta ? (prevEndedList.length > 0 ? prevEndedList.length < r.ended_count : !!r.ended_has_more) : false,
            endedList: prevEndedList,
            endedLoaded: prevEndedList.length > 0,
          };
          autoCache.timers = cacheObj;
        }
        cacheObj.routines = routines || recommendedRoutinesFrom(recommendedBaseSnapshot());
        const sig = computeTimersSig(cacheObj);
        if (sig === body._timersSig && body._renderedTab === "timers" && body._tabRendered) {
          restoreAutoScroll(body, restore);
          focusPendingTimerRow(body);
          return;
        }
        const sameTimers = body._renderedTab === "timers" && !!body._tabRendered;
        const keepTop = captureKeepTop(sameTimers);
        const endedOpen = body._renderedTab === "timers" && !!body.querySelector("details[data-ended-timers][open]");
        const liveRecFold = body._renderedTab === "timers" ? body.querySelector("#tm-rec-fold") : null;
        if (liveRecFold) recommendedFoldOpen = !!liveRecFold.open;
        if (body._renderedTab === "timers") {
          body.querySelectorAll?.("details[data-tm-runs-key]").forEach((d) => {
            const rk = d.dataset?.tmRunsKey;
            if (!rk) return;
            if (d.open) timerRunsOpen.add(rk);
            else timerRunsOpen.delete(rk);
          });
        }
        applyAutoBodyMode(body, "timers");
        body._timersSig = sig;
        body._renderedTab = "timers";
        body._tabRendered = true;
        gmKeyed(body, ".tm-row,#tm-recommended", () => {
          body.innerHTML = timersHTML(cacheObj.timers, cacheObj);
          if (endedOpen) { const d = body.querySelector("details[data-ended-timers]"); if (d) d.open = true; }
        }, sameTimers, ".tm-row-meta");
        applyAfter(keepTop);
        focusPendingTimerRow(body);
      } else if (targetTab === "integrations") {
        fetchAutoPlugins();
        const [r, pr] = intWarmPromise
          ? await intWarmPromise.then((c) => [c?.intData || API_NOT_MODIFIED, c?.peersData || superPeersCache || API_NOT_MODIFIED])
          : await Promise.all([
              api("/api/super/integrations", { etagKey: "integrations" }),
              fetchSuperPeers().catch(() => null),
            ]);
        if (seq !== autoLoadSeq || view !== "auto" || autoTab !== "integrations") return;
        const nextInt = r?._notModified ? (autoCache.integrations?.intData || intPayload) : r;
        const nextPeers = pr?._notModified
          ? (autoCache.integrations?.peersData || peersPayload || superPeersCache)
          : (pr || peersPayload || superPeersCache);
        if (!nextInt) return;
        const advOpen = body._renderedTab === "integrations" && !!body.querySelector("#int-adv-fold[open]");
        const focusedWebhook = document.activeElement?.id === "int-adv-webhook";
        const draftWebhook = focusedWebhook ? document.activeElement.value : null;
        intPayload = nextInt;
        if (nextPeers) peersPayload = nextPeers;
        autoCache.integrations = { intData: nextInt, peersData: peersPayload, pluginsData: pluginsPayload };
        const plgLoading = !pluginsPayload && !!pluginsFetchPromise;
        const sig = JSON.stringify({ r: nextInt, p: peersPayload });
        const pSig = plgSig(pluginsPayload, plgLoading);
        if (!focusedWebhook) {
          if (sig !== body._intSig || body._renderedTab !== "integrations" || !body._tabRendered) {
            const sameInt = body._renderedTab === "integrations" && !!body._tabRendered;
            const keepTop = captureKeepTop(sameInt);
            applyAutoBodyMode(body, "integrations");
            body._intSig = sig;
            body._pluginsSig = pSig;
            body._renderedTab = "integrations";
            body._tabRendered = true;
            gmKeyed(body, ".int-card", () => {
              body.innerHTML = integrationsHTML(nextInt, peersPayload, pluginsPayload, plgLoading);
              if (advOpen) {
                const d = body.querySelector("#int-adv-fold");
                if (d) d.open = true;
                loadLarkStatus("#int-adv-lark-who", "integrations", false);
              }
            }, sameInt, ".int-foot");
            applyAfter(keepTop);
          } else {
            if (pSig !== body._pluginsSig) patchLocalPluginsSection(body, pluginsPayload, plgLoading);
            if (restore) restoreAutoScroll(body, restore);
          }
        } else if (draftWebhook !== null && $("#int-adv-webhook")) {
          $("#int-adv-webhook").value = draftWebhook;
        }
      } else {
        const localPlgP = loadAgentPlugins("", false);
        const nextSet = await fetchSettingsCached();
        if (seq !== autoLoadSeq || view !== "auto" || autoTab !== "settings") return;
        if (!nextSet) return;
        const wm = nextSet.settings?.worker_machine || "";
        const sig = computeSettingsSig(nextSet);
        const sameSettings = body._renderedTab === "settings" && !!body._tabRendered;
        if (sig !== body._settingsSig || !sameSettings) {
          if (!sameSettings || !(pickOpen && body.contains(pickOpen))) {
            const keepTop = captureKeepTop(sameSettings);
            mountSettingsView(body, nextSet, sig);
            applyAfter(keepTop);
          }
        } else {
          if (computeSettingsPlgSig(nextSet) !== body._settingsPlgSig) patchSettingsPluginsInPlace(body, nextSet);
          if (restore) restoreAutoScroll(body, restore);
        }
        const plgTasks = [localPlgP];
        if (wm) plgTasks.push(loadAgentPlugins(wm, false));
        Promise.all(plgTasks).then(() => {
          if (seq !== autoLoadSeq || view !== "auto" || autoTab !== "settings") return;
          const curData = autoCache.settings?.data || nextSet;
          if (computeSettingsPlgSig(curData) !== body._settingsPlgSig) patchSettingsPluginsInPlace(body, curData);
        }).catch(() => {});
      }
    } catch (err) {
      if (err?.aborted) return;
      body._inboxSig = ""; body._inboxRendered = false; body._tabRendered = false;
      body.innerHTML = `<p class="panel-intro">${esc(err.message)}</p>`;
    }
  }

  // ───────────────────────────── integrations store & centered modal
  function intEffectiveState(item) {
    const raw = item?.health?.state;
    if (raw && INT_STATUS_TEXT[raw]) return raw;
    if (!item?.configured) return "unconfigured";
    return item.enabled ? "connecting" : "disabled";
  }
  function intTimeHint(item, st) {
    if (st === "unconfigured") {
      if (item.extra?.provider_type === "cli") return tx("int.cliPluginReady", "本机 CLI 插件就绪");
      return tx("int.notConnected", "尚未连接");
    }
    if (st === "disabled") return tx("int.closed", "已关闭接入");
    if (st === "connecting") return item.health?.detail ? locInt(item.health.detail) : tx("int.connectingHint", "正在连接…");
    if (st === "error") return item.health?.last_error ? item.health.last_error.slice(0, 32) : tx("int.checkConfig", "需要检查配置");
    if (item.health?.last_active_at) return tx("int.activeAgo", "{ago}活跃", { ago: ago(item.health.last_active_at) });
    if (item.health?.last_ok_at) return tx("int.okAgo", "{ago}连通", { ago: ago(item.health.last_ok_at) });
    if (item.extra?.engine === "gitforge") return item.health?.detail ? locInt(item.health.detail) : tx("int.pollingReady", "轮询就绪");
    return tx("int.wsOnline", "长连接在线");
  }
  function peerCardSummary(pr) {
    const enabled = pr ? pr.enabled !== false : (sup.peers_summary ? sup.peers_summary.enabled !== false : true);
    const list = Array.isArray(pr?.peers) ? pr.peers : [];
    const total = pr ? list.length : (sup.peers_summary?.total || 0);
    const active = pr ? list.filter((x) => x.status === "active").length : (sup.peers_summary?.active || 0);
    const paused = pr ? list.filter((x) => x.status === "paused").length : (sup.peers_summary?.paused || 0);
    const revoked = pr ? list.filter((x) => x.status === "revoked_by_peer").length : (sup.peers_summary?.revoked || 0);
    const pendingIn = pr ? list.filter((x) => x.status === "pending_incoming").length : (sup.peers_summary?.pending_incoming || 0);
    const pendingOut = pr ? list.filter((x) => x.status === "pending_outgoing").length : (sup.peers_summary?.pending_outgoing || 0);
    if (pendingIn > 0) {
      return {
        enabled, total, active, paused, revoked, pendingIn, pendingOut,
        state: "paused", stateLbl: tx("peer.sum.pendingState", "{n} 条待审批", { n: pendingIn }),
        hint: active > 0 ? tx("peer.sum.pendingHintWithActive", "{n} 位狗友直连 · 有新申请", { n: active }) : tx("peer.sum.pendingHint", "有狗友申请待你通过"),
        act: tx("common.reviewChev", "去审批 ›"),
      };
    }
    if (!enabled) {
      return { enabled, total, active, paused, revoked, pendingIn, pendingOut, state: "disabled", stateLbl: tx("int.st.disabled", "已暂停"), hint: tx("peer.sum.pausedHint", "收件箱暂停接收"), act: tx("common.manage", "管理 ›") };
    }
    if (total === 0) {
      return { enabled, total, active, paused, revoked, pendingIn, pendingOut, state: "unconfigured", stateLbl: tx("peer.sum.unpairedState", "未配对"), hint: tx("peer.sum.unpairedHint", "分享名片链接或扫码加狗友"), act: tx("common.addChev", "去添加 ›") };
    }
    if (active === 0 && pendingOut > 0) {
      return { enabled, total, active, paused, revoked, pendingIn, pendingOut, state: "connecting", stateLbl: tx("peer.sum.waitingState", "等待通过"), hint: tx("peer.sum.waitingHint", "{n} 条申请待对方通过", { n: pendingOut }), act: tx("common.viewChev", "查看 ›") };
    }
    if (active === 0) {
      if (paused === 0 && revoked > 0) {
        return { enabled, total, active, paused, revoked, pendingIn, pendingOut, state: "paused", stateLbl: tx("peer.sum.revokedState", "需重配"), hint: tx("peer.sum.revokedHint", "{n} 位狗友令牌已失效，需重新配对", { n: revoked }), act: tx("common.manage", "管理 ›") };
      }
      return { enabled, total, active, paused, revoked, pendingIn, pendingOut, state: "disabled", stateLbl: tx("int.st.disabled", "已暂停"), hint: tx("peer.sum.pausedPeersHint", "{n} 位狗友已暂停", { n: paused }), act: tx("common.manage", "管理 ›") };
    }
    const extra = [];
    if (paused > 0) extra.push(tx("peer.sum.extraPaused", "{n} 位暂停", { n: paused }));
    if (revoked > 0) extra.push(tx("peer.sum.extraRevoked", "{n} 位需重配", { n: revoked }));
    if (pendingOut > 0) extra.push(tx("peer.sum.extraOut", "{n} 条待通过", { n: pendingOut }));
    return {
      enabled, total, active, paused, revoked, pendingIn, pendingOut, state: "connected", stateLbl: tx("int.st.connected", "已连通"),
      hint: extra.length ? tx("peer.sum.activeExtraHint", "{n} 位活跃 · {extra}", { n: active, extra: extra.join(" · ") }) : tx("peer.sum.activeHint", "{n} 位狗友直连", { n: active }),
      act: tx("common.manage", "管理 ›"),
    };
  }
  function pluginKindLabel(k) { return tx("plg.kind." + (k === "provider" || k === "bridge" ? k : "service")); }
  function pluginStateLabel(p) {
    const k = p?.kind === "provider" || p?.kind === "bridge" ? p.kind : "service", st = p?.state || "unconfigured";
    return st === "connected" ? tx(`plg.st.${k}.ok`) : (st === "connecting" || st === "error" || st === "unconfigured" ? tx("plg.st." + st) : tx(`plg.st.${k}.stop`));
  }
  function pluginCleanSummary(label, rawSummary) {
    let s = String(rawSummary || "").trim();
    const lbl = String(label || "").trim();
    if (!s || !lbl) return s;
    const lowS = s.toLowerCase(), lowL = lbl.toLowerCase();
    if (lowS === lowL) return "";
    if (lowS.startsWith(lowL)) {
      const rest = s.slice(lbl.length);
      if (/^\s*(?:[·•:：\-–—|,/]|\s)/.test(rest)) {
        s = rest.replace(/^\s*(?:[·•:：\-–—|,/]\s*)+/, "").trim();
      }
    }
    return s;
  }
  function pluginIconSVG(p) {
    return (p?.icon && INT_ICONS[p.icon]) || (p?.kind === "provider" ? INT_ICONS.gitforge : p?.kind === "bridge" ? INT_ICONS.cpu : INT_ICONS.plug);
  }
  function pluginCanOpenWeb(p) {
    if (!p || !pluginOpenWebHref(p)) return false;
    if (p.kind === "service" || p.capabilities?.start) return p.state === "connected";
    if (!p.readonly && p.capabilities?.toggle) return p.enabled === true && p.state !== "disabled";
    return p.state !== "disabled";
  }
  function pluginSourceTypeLabel(t) { return tx("plg.srcType." + (t === "git_https" || t === "git_ssh" ? t : "local")); }
  function parseSafePluginProxyUrl(rawUrl) {
    const raw = String(rawUrl || "").trim();
    if (!/^\/plugins\/[a-z0-9][a-z0-9_-]{0,31}\/$/.test(raw)) return "";
    return raw;
  }
  function pluginOpenWebHref(p) {
    if (!p) return "";
    return parseSafePluginProxyUrl(p.web_proxy_url) || parseSafeExternalUrl(p.web_url)?.href || "";
  }
  function peerOverviewState(peerList) {
    const sorted = peerList.slice().sort((a, b) => (a.status === "pending_incoming" ? -1 : 0) - (b.status === "pending_incoming" ? -1 : 0));
    let pendingCount = 0;
    for (let i = 0; i < sorted.length; i++) {
      if (sorted[i].status === "pending_incoming") pendingCount++;
      else break;
    }
    const defaultLimit = Math.max(PEER_OV_DEFAULT_MAX, pendingCount);
    const hiddenCount = Math.max(0, sorted.length - defaultLimit);
    const canCollapse = hiddenCount > 0;
    const expanded = canCollapse && peerOvExpanded;
    const shown = expanded ? sorted : sorted.slice(0, defaultLimit);
    return { sorted, pendingCount, defaultLimit, hiddenCount, canCollapse, expanded, shown };
  }
  function peerOverviewRowsHTML(peers, peerInfo) {
    return peers.map((p) => {
      const isIn = p.status === "pending_incoming";
      const isOut = p.status === "pending_outgoing";
      const isRevoked = p.status === "revoked_by_peer";
      const isPullOffline = p.link_mode === "pull_server" && p.status === "active" && peerInfo.enabled && !p.pull_online;
      const outboxPending = Number(p.outbox_pending) || 0;
      const stDot = isIn || isRevoked ? "paused" : isOut ? "connecting" : p.status === "active" ? (peerInfo.enabled ? (isPullOffline ? "disabled" : "connected") : "disabled") : p.status === "paused" ? "paused" : "disabled";
      const stLbl = isIn ? tx("peer.row.pendingIn", "待你审批") : isOut ? tx("peer.row.pendingOut", "等待对方通过") : p.status === "active" ? (peerInfo.enabled ? (isPullOffline ? tx("peer.row.offline", "离线") : tx("int.st.connected", "已连通")) : tx("peer.row.globalPaused", "总开关已暂停")) : p.status === "paused" ? tx("int.st.disabled", "已暂停") : tx("peer.row.revoked", "已失效 · 需重配");
      const note = String(p.note || "").trim();
      return `<li class="peer-ov-row">
            <div class="peer-ov-main">
              <div class="peer-ov-name"><span class="sdot ${stDot}" aria-hidden="true"></span><span>${esc(p.name)}</span>${note ? `<span class="peer-ov-note" title="${esc(note)}">${esc(note)}</span>` : ""}<span class="mono">@${esc(p.id)}</span></div>
              <div class="peer-ov-meta">
                <span class="peer-ov-mode">${esc(PEER_MODE_TEXT[p.mode] || p.mode)}</span>
                <span>${esc(stLbl)}</span>
                ${!isIn && !isOut && !isRevoked ? `<span>${esc(tx("peer.row.todayCount", "今日 {n} 条", { n: Number(p.today_count) || 0 }))}</span>` : ""}
                ${!isIn && !isOut && !isRevoked && outboxPending > 0 ? `<span>${esc(tx("peer.outboxPending", "暂存 {n} 条", { n: outboxPending }))}</span>` : ""}
              </div>
            </div>
            ${isRevoked
              ? `<div class="peer-ov-acts"><button type="button" class="btn ghost small" data-peer-open-history="${esc(p.id)}" title="${esc(tx("peer.historyBtnTitle", "查看与 {name} 的往来记录", { name: p.name }))}">${esc(tx("peer.historyBtn", "往来"))}</button><button type="button" class="btn ghost small" data-peer-ov-repair-cmd="${esc(p.id)}" data-peer-name="${esc(p.name)}" title="${esc(tx("peer.repairCopyCmdTitle", "复制给对方 Collie 的自然语言重配口令"))}">${esc(tx("peer.copyCmdBtn", "复制口令"))}</button><button type="button" class="btn small pm-repair-btn" data-peer-ov-repair="${esc(p.id)}" data-peer-name="${esc(p.name)}" title="${esc(tx("peer.repairCopyTitle", "复制我的邀请链接发给对方重新配对"))}">${esc(tx("peer.repairCopyBtn", "复制邀请链接重配"))}</button></div>`
              : (!isIn && !isOut)
                ? `<div class="peer-ov-acts"><button type="button" class="btn ghost small" data-peer-open-history="${esc(p.id)}" title="${esc(tx("peer.historyBtnTitle", "查看与 {name} 的往来记录", { name: p.name }))}">${esc(tx("peer.historyBtn", "往来"))}</button><button type="button" class="btn ghost small" data-peer-open="list">${esc(tx("common.manage", "管理 ›"))}</button></div>`
                : `<button type="button" class="btn ${isIn ? "primary" : "ghost"} small" data-peer-open="list">${esc(isIn ? tx("common.review", "去审批") : tx("common.manage", "管理 ›"))}</button>`}
          </li>`;
    }).join("");
  }
  function peerOverviewToggleLabel(expanded, hiddenCount) {
    return expanded
      ? tx("common.collapse", "收起")
      : tx("peer.overviewMore", "展开其余 {n} 位", { n: hiddenCount });
  }
  function isLoopbackOrigin(raw) {
    const s = String(raw || "").trim();
    if (!s || s === "null") return false;
    try {
      const h = new URL(s).hostname.replace(/^\[|\]$/g, "").toLowerCase();
      return h === "localhost" || h === "::1" || h === "0:0:0:0:0:0:0:1" || /^127\./.test(h);
    } catch {
      return false;
    }
  }
  function resolveHookOrigin(r, curOrigin = location.origin) {
    const base = String(curOrigin || "").trim().replace(/\/+$/, "");
    const hub = String(r?.hook_base_url || "").trim().replace(/\/+$/, "");
    if (hub && isLoopbackOrigin(base)) {
      try {
        const u = new URL(hub);
        if ((u.protocol === "http:" || u.protocol === "https:") && !u.username && !u.password && !isLoopbackOrigin(u.origin)) {
          return u.origin;
        }
      } catch {}
    }
    return base;
  }
  function integrationsSummaryText(r, pr = peersPayload, plg = pluginsPayload, plgLoading = false) {
    const live = Array.isArray(r?.integrations) ? r.integrations : [];
    const builtin = (plg || plgLoading) ? live.filter((x) => x.extra?.provider_type !== "cli") : live;
    const list = Array.isArray(plg?.plugins) ? plg.plugins : [];
    const errs = Array.isArray(plg?.errors) ? plg.errors : [];
    const ok = builtin.filter((x) => intEffectiveState(x) === "connected").length
      + (String(r?.notify?.notify_webhook || "").trim() ? 1 : 0)
      + (peerCardSummary(pr).state === "connected" ? 1 : 0)
      + (plg ? list.filter((x) => x.state === "connected").length : (sup.plugins_summary?.running || 0));
    const err = builtin.filter((x) => intEffectiveState(x) === "error").length
      + (plg ? list.filter((x) => x.state === "error").length + errs.length : (sup.plugins_summary?.error || 0));
    return err > 0 ? tx("int.summaryErr", "已连通 {ok} 项 · {err} 项需处理", { ok, err }) : tx("int.summaryOk", "已连通 {ok} 项 · 运行正常", { ok });
  }
  function pluginUpdateBadgeInfo(p) {
    if (!p || p.readonly || !p.update_available) return null;
    const curVer = plgVer(p.version);
    const latVer = p.latest_version ? plgVer(p.latest_version) : "";
    if (latVer && latVer !== curVer) {
      return {
        text: tx("plg.updateBadgeVer", "{ver} 可更新", { ver: latVer }),
        title: tx("plg.updateBadgeTitle", "发现新版本 {latest}（当前 {cur}）", { latest: latVer, cur: curVer || "-" }),
      };
    }
    return {
      text: tx("plg.updateBadgeShort", "可更新"),
      title: tx("plg.updateBadgeCommitTitle", "上游来源有新提交可更新"),
    };
  }
  function pluginUpdateCounts(plg = pluginsPayload) {
    const list = Array.isArray(plg?.plugins) ? plg.plugins : [];
    const total = plg ? list.length : (Number(sup.plugins_summary?.total) || 0);
    const updatable = list.filter((x) => x && !x.readonly && x.capabilities?.update).length;
    const available = plg
      ? list.filter((x) => x && !x.readonly && x.update_available).length
      : (Number(sup.plugins_summary?.update_available) || 0);
    return { total, updatable, available };
  }
  function pluginTopBarActionsHTML(plg = pluginsPayload, loading = false) {
    const counts = pluginUpdateCounts(plg);
    const hasPlugins = counts.total > 0;
    const chkDisabled = plgBatchChecking || !hasPlugins || (loading && !plg);
    const hasUpdates = counts.available > 0;
    const updReady = hasUpdates && !plgBatchChecking;
    const checkBtn = hasPlugins
      ? `<button type="button" class="btn ghost small" id="btn-plugin-check-updates" data-plugin-check-updates ${chkDisabled ? "disabled" : ""}>${INT_ICONS.refresh}<span>${esc(tx(plgBatchChecking ? "plg.checkingUpdate" : "plg.checkUpdatesBtn", plgBatchChecking ? "检查中…" : "检查更新"))}</span></button>`
      : "";
    const updateAllBtn = hasPlugins
      ? `<button type="button" class="btn ${updReady ? "primary" : "ghost"} small plg-batch-upd-btn${updReady ? " is-ready" : ""}" id="btn-plugin-update-all" data-plugin-update-all ${updReady ? "" : `aria-disabled="true" title="${esc(tx("plg.updateAllNoneHint", "暂无可更新插件，可先点击检查更新"))}"`}>${INT_ICONS.arrowUp}<span>${esc(hasUpdates ? tx("plg.updateAllBtnN", "一键更新 ({n})", { n: counts.available }) : tx("plg.updateAllBtn", "一键更新"))}</span></button>`
      : "";
    return `${checkBtn}${updateAllBtn}<button type="button" class="btn small" id="btn-open-plugin-install" data-plugin-install-open>${INT_ICONS.plus}${esc(tx("plg.installBtn"))}</button>`;
  }
  function formatPluginVersionDelta(curVer, latestVer, curCommit, latestCommit) {
    const cv = plgVer(curVer) || "-";
    const lv = plgVer(latestVer) || cv;
    let out = cv === lv ? cv : `${cv} → ${lv}`;
    const cc = String(curCommit || "").trim();
    const lc = String(latestCommit || "").trim();
    if (lc && cc && cc !== lc && lc !== "local directory") {
      out += ` (${cc} → ${lc})`;
    }
    return out;
  }
  function pluginDiffListHTML(diff) {
    const changes = Array.isArray(diff?.changes) ? diff.changes : [];
    if (!diff?.has_changes || !changes.length) return "";
    const rows = changes.map((ch) => {
      const sev = ch.severity === "high" ? "high" : ch.severity === "medium" ? "medium" : "info";
      const sevLbl = tx("plg.diffSev." + sev, sev === "high" ? "高风险" : sev === "medium" ? "中风险" : "变更");
      const beforeArr = Array.isArray(ch.before) ? ch.before.filter(Boolean) : [];
      const afterArr = Array.isArray(ch.after) ? ch.after.filter(Boolean) : [];
      const vals = (beforeArr.length || afterArr.length)
        ? `<div class="plg-diff-vals">${beforeArr.length ? `<div class="plg-diff-val is-del"><span class="plg-diff-val-lbl">${esc(tx("plg.diffBefore", "变更前"))}</span><code>${esc(beforeArr.join(" "))}</code></div>` : ""}${afterArr.length ? `<div class="plg-diff-val is-add"><span class="plg-diff-val-lbl">${esc(tx("plg.diffAfter", "变更后"))}</span><code>${esc(afterArr.join(" "))}</code></div>` : ""}</div>`
        : "";
      return `<div class="plg-diff-row"><div class="plg-diff-head"><span class="plg-diff-sev is-${esc(sev)}">${esc(sevLbl)}</span><code class="plg-diff-field">${esc(ch.field || ch.category || "")}</code></div>${ch.summary ? `<div class="plg-diff-summary">${esc(ch.summary)}</div>` : ""}${vals}</div>`;
    }).join("");
    return `<div class="plg-diff-list" aria-label="${esc(tx("plg.diffAria", "清单安全差异"))}">${rows}</div>`;
  }
  function localPluginsSectionHTML(plg = pluginsPayload, loading = false) {
    const pluginList = Array.isArray(plg?.plugins) ? plg.plugins : [];
    const pluginErrors = Array.isArray(plg?.errors) ? plg.errors : [];
    const countLabel = plg ? pluginList.length : (loading ? (sup.plugins_summary?.total ?? "…") : 0);
    const pluginCards = pluginList.length ? pluginList.map((p) => {
      const st = p.state || "unconfigured", ver = p.readonly ? "" : plgVer(p.version);
      const updBadgeInfo = pluginUpdateBadgeInfo(p);
      const updBadge = updBadgeInfo
        ? `<span class="plg-upd-pill" title="${esc(updBadgeInfo.title)}"><span class="plg-upd-arrow" aria-hidden="true">↑</span><span>${esc(updBadgeInfo.text)}</span></span>`
        : "";
      const stateLbl = pluginStateLabel(p);
      const sum = pluginCleanSummary(stateLbl, p.summary || p.legacy_source || "");
      const webHref = pluginOpenWebHref(p);
      const canOpenWeb = !!webHref && pluginCanOpenWeb(p);
      const rightCtrl = (p.readonly || !p.capabilities?.toggle)
        ? `<span class="int-coming-pill">${esc(tx("plg.readonlyPill"))}</span>`
        : `<div class="int-switch-wrap"><button type="button" class="switch" role="switch" aria-checked="${p.enabled ? "true" : "false"}" ${st === "connecting" ? "disabled" : ""} aria-label="${esc(tx(p.kind === "service" ? "plg.cardToggleServiceAria" : "plg.cardToggleAria", "", { name: p.name }))}" data-plugin-toggle="${esc(p.id)}"></button></div>`;
      const manageAct = `<span class="int-act" aria-hidden="true">${esc(tx(st === "error" ? "common.fixChev" : "common.manage"))}</span>`;
      const footAct = canOpenWeb
        ? `<span class="int-foot-acts"><a class="int-web-link" href="${esc(webHref)}" target="_blank" rel="noopener noreferrer" title="${esc(webHref)}" aria-label="${esc(tx("plg.openWebAria", "打开 {name} 页面", { name: p.name }))}">${esc(tx("plg.openWeb", "打开 ↗"))}</a>${manageAct}</span>`
        : manageAct;
      return `<article class="int-card${st === "error" ? " is-error" : ""}" data-plugin-card="${esc(p.id)}"><div class="int-card-top"><span class="int-logo" aria-hidden="true">${pluginIconSVG(p)}</span><div class="int-head"><h3 class="int-title"><button type="button" class="int-card-hit" data-plugin-open="${esc(p.id)}" aria-label="${esc(tx("plg.cardOpenAria", "", { name: p.name }))}">${esc(p.name)}</button></h3><p class="int-sub is-plugin-sub"><span class="int-kind-tag">${esc(pluginKindLabel(p.kind))}</span>${ver ? `<span class="int-sub-txt mono">${esc(ver)}</span>` : ""}${updBadge}</p></div>${rightCtrl}</div><p class="int-desc is-clamp-2">${esc(p.description || "")}</p><div class="int-foot"><span class="int-status is-${esc(st)}"><span class="sdot ${esc(st)}" aria-hidden="true"></span><span class="int-status-txt"><span class="int-state-lbl">${esc(stateLbl)}</span>${sum ? ` · ${esc(sum)}` : ""}</span></span>${footAct}</div></article>`;
    }).join("") : (loading && !plg
      ? `<article class="int-card is-empty-install" data-plugins-loading aria-busy="true"><span class="int-status is-connecting"><span class="sdot connecting" aria-hidden="true"></span>${esc(tx("common.loading", "加载中…"))}</span></article>`
      : `<article class="int-card is-empty-install"><div><h3 class="int-title" style="margin-bottom:4px">${esc(tx("plg.emptyTitle"))}</h3><p class="int-desc" style="margin:0">${esc(tx("plg.emptyDesc"))}</p></div><button type="button" class="btn small" data-plugin-install-open>${INT_ICONS.plus}${esc(tx("plg.installFirstBtn"))}</button></article>`);
    const loadErrHTML = pluginErrors.length ? `<div class="int-modal-alert plg-load-errs" role="alert"><span class="sdot error" aria-hidden="true"></span><div><strong>${esc(tx("plg.loadErrTitle"))}</strong><ul>${pluginErrors.map((e) => `<li><code class="mono">${esc(e.path || e.id || "")}</code> — ${esc(e.error || "")}</li>`).join("")}</ul></div></div>` : "";
    return `<div class="int-sec-bar">
        <h2 class="int-sec-heading">${esc(tx("plg.secLocal"))} <span class="int-sec-count">${esc(String(countLabel))}</span></h2>
        <span class="int-sec-path">~/.collie/plugins/</span>
      </div>
      ${loadErrHTML}
      <section class="int-grid" aria-label="${esc(tx("plg.secLocalAria"))}">${pluginCards}</section>`;
  }
  function patchLocalPluginsSection(body, plg, loading = false) {
    if (!body || view !== "auto" || autoTab !== "integrations" || body._renderedTab !== "integrations" || !body._tabRendered) return false;
    const pSig = plgSig(plg, loading);
    if (pSig === body._pluginsSig) return false;
    const sec = body.querySelector?.("#int-plugins-sec");
    if (!sec) {
      if (intPayload) repaintIntegrationsGrid(true);
      return true;
    }
    sec.innerHTML = localPluginsSectionHTML(plg, loading);
    const acts = body.querySelector?.("#int-intro-acts");
    if (acts) acts.innerHTML = pluginTopBarActionsHTML(plg, loading);
    const stat = body.querySelector?.(".int-summary-stat");
    if (stat && intPayload) stat.textContent = integrationsSummaryText(intPayload, peersPayload, plg, loading);
    body._pluginsSig = pSig;
    return true;
  }
  function integrationsHTML(r, pr = peersPayload, plg = pluginsPayload, plgLoading = false) {
    const live = Array.isArray(r?.integrations) ? r.integrations : [];
    const builtinLive = (plg || plgLoading) ? live.filter((x) => x.extra?.provider_type !== "cli") : live;
    const notify = r?.notify || {};
    const hasWebhook = !!String(notify.notify_webhook || "").trim();
    const feishuManaged = live.some((x) => x.kind === "feishu" && intEffectiveState(x) === "connected");
    const peerInfo = peerCardSummary(pr);
    const peerList = Array.isArray(pr?.peers) ? pr.peers : [];
    const summaryText = integrationsSummaryText(r, pr, plg, plgLoading);
    const hookOrigin = resolveHookOrigin(r);
    const hookURL = `${hookOrigin}/hooks/ci?key=${encodeURIComponent(r?.hook_key || "")}`;
    const advPill = hasWebhook
      ? `<span class="sdot connected" aria-hidden="true"></span><span style="color:var(--fg);font-weight:500">${esc(tx("int.advConfigured", "已配置推送"))}</span>`
      : notify.notify_lark
        ? `<span class="sdot disabled" aria-hidden="true"></span><span>${esc(tx("int.advFallback", "仅兜底开启"))}</span>`
        : `<span class="sdot unconfigured" aria-hidden="true"></span><span>${esc(tx("int.advNone", "未配置"))}</span>`;

    const peerCard = `<article class="int-card is-peer-featured" id="peer-int-card">
        <div class="int-card-top">
          <span class="int-logo">${INT_ICONS.peers}</span>
          <div class="int-head">
            <h3 class="int-title"><button type="button" class="int-card-hit" data-peer-open="auto" aria-label="${esc(tx("peer.cardConfigAria", "配置 Collie 的好狗友"))}">${esc(tx("peer.title", "Collie 的好狗友"))}</button></h3>
            <p class="int-sub">${esc(tx("peer.cardSub", "点对点收件箱 · 扫码加狗友"))}</p>
          </div>
          <div class="int-switch-wrap">
            <button type="button" class="switch" role="switch" aria-checked="${peerInfo.enabled ? "true" : "false"}" aria-label="${esc(tx("peer.cardToggleAria", "开关 狗友收件箱"))}" data-peer-global-toggle></button>
          </div>
        </div>
        <p class="int-desc">${esc(tx("peer.cardDesc", "各自保留本机工作区与记忆，用于跨人协查、变更知会与上游接力；所有回复、记笔记与动手均需你确认。"))}</p>
        <div class="int-foot">
          <span class="int-status is-${esc(peerInfo.state)}">
            <span class="sdot ${esc(peerInfo.state)}" aria-hidden="true"></span>
            <span class="int-status-txt"><span class="int-state-lbl">${esc(peerInfo.stateLbl)}</span> · ${esc(peerInfo.hint)}</span>
          </span>
          <span class="int-act" aria-hidden="true">${esc(peerInfo.act)}</span>
        </div>
      </article>`;

    const peerOv = peerList.length ? peerOverviewState(peerList) : null;
    const peerOverview = peerOv ? `
      <section class="peer-ov-card" aria-label="${esc(tx("peer.overviewAria", "已配对狗友速览"))}">
        <div class="peer-ov-head">
          <div class="peer-ov-title">
            <span>${esc(tx("peer.overviewTitle", "已配对的狗友"))}</span>
            <span class="peer-ov-sub">${esc(tx("peer.overviewSub", "{n} 位 · 内网 / Tailscale 直连", { n: peerList.length }))}</span>
          </div>
          <div style="display:flex;gap:8px;flex-wrap:wrap">
            <button type="button" class="btn small" data-peer-open="friends">${esc(tx("peer.managePerms", "管理权限"))}</button>
            <button type="button" class="btn primary small" data-peer-open="card">${esc(tx("peer.myCard", "Collie 名片"))}</button>
          </div>
        </div>
        <ul class="peer-ov-list" id="peer-ov-list">${peerOverviewRowsHTML(peerOv.shown, peerInfo)}</ul>${peerOv.canCollapse ? `
        <button type="button" class="peer-ov-toggle" data-peer-ov-toggle aria-expanded="${peerOv.expanded ? "true" : "false"}" aria-controls="peer-ov-list">
          <span class="peer-ov-toggle-txt">${esc(peerOverviewToggleLabel(peerOv.expanded, peerOv.hiddenCount))}</span>
          <svg class="peer-ov-toggle-chev" viewBox="0 0 16 16" aria-hidden="true"><path d="M4 6l4 4 4-4"/></svg>
        </button>` : ""}
      </section>` : "";

    const cards = peerCard + builtinLive.map((item) => {
      const st = intEffectiveState(item);
      const actLabel = st === "error" ? tx("common.fixChev", "去修复 ›") : st === "unconfigured" ? tx("common.setupChev", "去配置 ›") : tx("common.configChev", "配置 ›");
      const iName = locInt(item.name);
      return `<article class="int-card${st === "error" ? " is-error" : ""}">
        <div class="int-card-top">
          <span class="int-logo">${INT_ICONS[item.kind] || INT_ICONS.gitforge}</span>
          <div class="int-head">
            <h3 class="int-title"><button type="button" class="int-card-hit" data-int-open="${esc(item.kind)}" aria-label="${esc(tx("int.cardConfigAria", "配置 {name}", { name: iName }))}">${esc(iName)}</button></h3>
            <p class="int-sub">${esc(locInt(item.subtitle || ""))}</p>
          </div>
          <div class="int-switch-wrap">
            <button type="button" class="switch" role="switch" aria-checked="${item.enabled ? "true" : "false"}" aria-label="${esc(tx("int.cardToggleAria", "开关 {name}", { name: iName }))}" data-int-toggle="${esc(item.kind)}"></button>
          </div>
        </div>
        <p class="int-desc">${esc(locInt(item.description || ""))}</p>
        <div class="int-foot">
          <span class="int-status is-${esc(st)}">
            <span class="sdot ${esc(st)}" aria-hidden="true"></span>
            <span class="int-status-txt"><span class="int-state-lbl">${esc(INT_STATUS_TEXT[st] || st)}</span> · ${esc(intTimeHint(item, st))}</span>
          </span>
          <span class="int-act" aria-hidden="true">${esc(actLabel)}</span>
        </div>
      </article>`;
    }).join("");

    return `<div class="int-intro-row">
        <span class="int-summary-stat">${esc(summaryText)}</span>
        <div class="int-intro-acts" id="int-intro-acts">
          ${pluginTopBarActionsHTML(plg, plgLoading)}
        </div>
      </div>
      <div class="int-sec-bar is-first">
        <h2 class="int-sec-heading">${esc(tx("plg.secBuiltin"))} <span class="int-sec-count">${builtinLive.length + 1}</span></h2>
      </div>
      <section class="int-grid" aria-label="${esc(tx("int.gridAria", "可用接入"))}">${cards}</section>
      ${peerOverview}
      <div id="int-plugins-sec">${localPluginsSectionHTML(plg, plgLoading)}</div>
      <details class="adv-fold" id="int-adv-fold">
        <summary>
          <span class="adv-sum-title">${esc(tx("int.advTitle", "自定义通知与本地脚本（高级）"))}</span>
          <span class="adv-sum-desc">${esc(tx("int.advDesc", "单向群机器人推送 · 本地脚本触发入口 · 旧版 lark-cli 兜底"))}</span>
          <span class="adv-sum-right">${advPill}</span>
        </summary>
        <div class="adv-inner">
          <div class="adv-block">
            <div class="adv-block-head">
              <span class="adv-block-title">${esc(tx("int.advWebhookTitle", "通用单向推送地址"))}</span>
              <button type="button" class="btn small" data-int-adv-save>${esc(tx("int.advWebhookSave", "保存地址"))}</button>
            </div>
            <p class="adv-block-hint">${esc(tx("int.advWebhookHint", "把 Collie 的提醒推送到任意群机器人或通知地址；你正在浏览 Collie 网页时自动静默。"))}</p>
            <div class="adv-url-row">
              <input id="int-adv-webhook" type="url" value="${esc(notify.notify_webhook || "")}" placeholder="https://open.feishu.cn/open-apis/bot/v2/hook/…" autocomplete="off" spellcheck="false">
              <button type="button" class="btn small" data-int-adv-test>${esc(tx("int.advWebhookTest", "发送测试提醒"))}</button>
            </div>
          </div>
          <div class="adv-block">
            <span class="adv-block-title">${esc(tx("int.advScriptTitle", "本地脚本事件入口"))}</span>
            <p class="adv-block-hint">${esc(tx("int.advScriptHint", "给本地 CI、定时脚本或监控工具向 Collie 推送事件，带上密钥直接 POST JSON 即可。"))}</p>
            <div class="int-code-line">
              <span id="int-local-hook-url">${esc(hookURL)}</span>
              <div class="int-code-acts">
                <button type="button" class="btn ghost small" data-copy="${esc(hookURL)}">${esc(tx("common.copy", "复制"))}</button>
                <button type="button" class="btn ghost small" data-copy-hook-ai>${esc(tx("int.advScriptCopyAi", "复制 AI 提示词"))}</button>
              </div>
            </div>
          </div>
          <div class="adv-block">
            <div class="int-toggle-row">
              <div class="tl">
                <b>${esc(tx("int.advLarkTitle", "保留本机 lark-cli 单向提醒作为兜底"))}</b>
                <small>${esc(tx("int.advLarkHint", "仅在未启用上方「飞书机器人」长连接时生效，启用长连接后会自动接管双向卡片推送。"))}<span id="int-adv-lark-who"></span></small>
                ${feishuManaged ? `<small class="adv-lark-managed"><span class="adv-lark-managed-dot" aria-hidden="true"></span>${esc(tx("int.advLarkManagedNote", "已由飞书机器人推送，此处仅作断连兜底"))}</small>` : ""}
              </div>
              <button type="button" class="switch" role="switch" aria-checked="${notify.notify_lark ? "true" : "false"}" aria-label="${esc(tx("int.advLarkAria", "保留本机 lark-cli 兜底"))}" data-int-adv-lark></button>
            </div>
          </div>
          <div class="adv-block">
            <div class="int-toggle-row">
              <div class="tl">
                <b>${esc(tx("int.advAlwaysTitle", "始终推送"))}</b>
                <small>${esc(tx("int.advAlwaysHint", "Web 在线时也推送"))}</small>
              </div>
              <button type="button" class="switch" role="switch" aria-checked="${notify.always_notify ? "true" : "false"}" aria-label="${esc(tx("int.advAlwaysAria", "始终推送"))}" data-int-adv-always></button>
            </div>
          </div>
        </div>
      </details>`;
  }

  function stopOnboardTimers() {
    clearInterval(intOnboardPollTimer);
    intOnboardPollTimer = null;
    clearInterval(intOnboardTickTimer);
    intOnboardTickTimer = null;
  }

  function formatOnboardRemaining(sec) {
    const s = Math.max(0, Math.floor(Number(sec) || 0));
    const m = Math.floor(s / 60), r = s % 60;
    return m > 0 ? tx("common.minSec", "{m} 分 {s} 秒", { m, s: String(r).padStart(2, "0") }) : tx("common.sec", "{n} 秒", { n: r });
  }

  function onboardRemainingSec(d) {
    if (!d) return 0;
    if (d.onboardDeadlineMs > 0) return Math.max(0, Math.ceil((d.onboardDeadlineMs - Date.now()) / 1000));
    return Math.max(0, Number(d.onboard?.remaining_sec) || 0);
  }

  async function refreshFeishuModalHealth() {
    if (!intModal?.open || intModalKind !== "feishu" || !intModalDraft) return;
    try {
      const r = await api("/api/super/integrations");
      if (!intModal?.open || intModalKind !== "feishu" || !intModalDraft) return;
      intPayload = r;
      const item = (r.integrations || []).find((x) => x.kind === "feishu");
      if (!item) return;
      intModalDraft.health = item.health || intModalDraft.health;
      const st = intEffectiveState({
        configured: !!intModalDraft.app_id && (intModalDraft.secret_set || !!intModalDraft.app_secret),
        enabled: intModalDraft.enabled,
        health: intModalDraft.health,
      });
      const stEl = $("#int-modal-state");
      if (stEl) stEl.innerHTML = `<span class="sdot ${esc(st)}" aria-hidden="true"></span><span>${esc(INT_STATUS_TEXT[st] || st)}</span>`;
    } catch {}
  }

  function stopPeerCameraScan() {
    if (peerScanRAF) {
      cancelAnimationFrame(peerScanRAF);
      peerScanRAF = 0;
    }
    if (peerScanStream) {
      try { peerScanStream.getTracks().forEach((tr) => tr.stop()); } catch {}
      peerScanStream = null;
    }
    if (intModalKind === "peers" && intModalDraft) {
      intModalDraft.scanning = false;
    }
  }
  let peerCopyBtnTimer = 0;
  let peerPopAnchorEl = null;
  let peerPopOpenMeta = { pop: null, trigger: null, fromPointer: false };
  const isPeerPopOpen = (pop) => isPopoverOpen(pop);
  const anyPeerPopOpen = () => isPeerPopOpen($("#peer-mode-popover")) || isPeerPopOpen($("#peer-action-popover"));

  function clearPeerPopAnchor() {
    if (peerPopAnchorEl) {
      try { peerPopAnchorEl.style.removeProperty("anchor-name"); } catch {}
      peerPopAnchorEl.setAttribute?.("aria-expanded", "false");
      peerPopAnchorEl = null;
    }
  }
  function hidePeerPopovers({ instant = false } = {}) {
    for (const id of ["#peer-mode-popover", "#peer-action-popover"]) {
      const pop = $(id);
      if (!pop) continue;
      if (instant) {
        const wasOpen = isPeerPopOpen(pop);
        const hadPin = !!pop._closePin || !!pop._lastOpenRect;
        if (wasOpen || hadPin) {
          pop.classList?.add("is-instant-hide");
          if (wasOpen) {
            pop._skipClosePin = true;
            try { pop.hidePopover(); } catch {}
            pop._skipClosePin = false;
          }
          try {
            if (typeof pop.getAnimations === "function") {
              pop.getAnimations().forEach((a) => { try { a.cancel(); } catch {} });
            }
          } catch {}
          releasePopoverClosePin(pop);
          pop._lastOpenRect = null;
        }
      } else if (isPeerPopOpen(pop)) {
        // Pin menu before modal close tears down anchor.
        pinPopoverForClose(pop);
        try { pop.hidePopover(); } catch {}
      }
    }
    clearPeerPopAnchor();
    peerPopOpenMeta = { pop: null, trigger: null, fromPointer: false };
  }
  guardPopoverClosePin($("#peer-mode-popover"));
  guardPopoverClosePin($("#peer-action-popover"));
  guardPopoverClosePin($("#wd-more-menu"));
  guardPopoverClosePin($("#wd-topic-menu"));
  let peerPanelAnim = null;
  let peerTabResizeObserver = null;
  let peerHistoryHighlightTimer = 0;
  let peerHistoryScrollRAF = 0;
  let peerTabInkRAF = 0;
  function clearPeerHistoryChrome() {
    intModal?.removeAttribute?.("data-peer-view");
    const backBtn = $("#peer-hist-back");
    if (backBtn) backBtn.hidden = true;
  }
  function stopPeerModalResources() {
    stopPeerCameraScan();
    hidePeerPopovers({ instant: true });
    if (peerPanelAnim) {
      try { peerPanelAnim.cancel(); } catch {}
      peerPanelAnim = null;
    }
    if (peerTabResizeObserver) {
      try { peerTabResizeObserver.disconnect(); } catch {}
      peerTabResizeObserver = null;
    }
    clearTimeout(peerCopyBtnTimer);
    peerCopyBtnTimer = 0;
    clearTimeout(peerHistoryHighlightTimer);
    peerHistoryHighlightTimer = 0;
    if (peerHistoryScrollRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(peerHistoryScrollRAF);
      peerHistoryScrollRAF = 0;
    }
    if (peerTabInkRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(peerTabInkRAF);
      peerTabInkRAF = 0;
    }
  }

  const intModal = $("#int-modal");
  let intModalCloseTabsTimer = 0;
  let plgPanelAnim = null;
  let plgTabResizeObserver = null;
  let plgTabInkRAF = 0;
  function stopPluginModalResources() {
    if (plgPanelAnim) {
      try { plgPanelAnim.cancel(); } catch {}
      plgPanelAnim = null;
    }
    if (plgTabResizeObserver) {
      try { plgTabResizeObserver.disconnect(); } catch {}
      plgTabResizeObserver = null;
    }
    if (plgTabInkRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(plgTabInkRAF);
      plgTabInkRAF = 0;
    }
  }
  function resetIntModalChrome() {
    clearTimeout(intModalCloseTabsTimer);
    intModalCloseTabsTimer = 0;
    stopPluginModalResources();
    const tabsEl = $("#int-modal-tabs");
    if (tabsEl) {
      tabsEl.onclick = null;
      tabsEl.onkeydown = null;
      tabsEl.classList?.remove("has-ink", "is-ink-anim");
    }
    const bodyEl = $("#int-modal-body");
    if (bodyEl) {
      bodyEl.onclick = null;
      bodyEl.onchange = null;
    }
  }
  async function closeIntModal(reason = "cancel") {
    if (!intModal?.open || intModal.hasAttribute("data-closing")) return;
    clearInterval(intPairTimer);
    intPairTimer = null;
    stopOnboardTimers();
    stopPeerModalResources();
    stopPluginModalResources();
    if (pickOpen && intModal.contains(pickOpen)) closePick();
    if (dirCtx && intModal.contains(dirCtx.input)) closeDirPick(false);
    if (!supportsTopLayerExit()) {
      intModal.setAttribute("data-closing", "");
      const anims = intModal.getAnimations({ subtree: true });
      if (anims.length) {
        await Promise.race([
          Promise.allSettled(anims.map((a) => a.finished)),
          new Promise((r) => setTimeout(r, 240)),
        ]);
      }
      if (!intModal.hasAttribute("data-closing")) return;
      intModal.removeAttribute("data-closing");
    }
    if (intModal.open) intModal.close(reason);
  }
  if (intModal) {
    $("#int-modal-close")?.addEventListener("click", () => closeIntModal("cancel"));
    $("#peer-hist-back")?.addEventListener("click", () => exitPeerHistory());
    bindDrawerSheetDrag(
      intModal,
      null,
      [intModal.querySelector(".int-sheet-head")],
      () => !!intModal.open && !intModal.hasAttribute("data-closing") && !anyPeerPopOpen() && !pickOpen && !dirCtx,
      () => closeIntModal("cancel"),
      {
        scrollAreas: [$("#int-modal-body")],
        isDialog: true,
        handleClickCloses: false,
        slideOutOnDismiss: true,
        fadeRatio: 0.65,
        fadeMin: 200,
      },
    );
    if (!("closedBy" in HTMLDialogElement.prototype)) {
      let pressedOutside = false;
      const outside = (ev) => {
        const r = intModal.getBoundingClientRect();
        return ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom;
      };
      intModal.addEventListener("pointerdown", (ev) => { pressedOutside = !anyPeerPopOpen() && !pickOpen && !dirCtx && ev.target === intModal && outside(ev); });
      intModal.addEventListener("pointerup", (ev) => { if (pressedOutside && !anyPeerPopOpen() && !pickOpen && !dirCtx && outside(ev)) closeIntModal("cancel"); pressedOutside = false; });
    }
    intModal.addEventListener("cancel", (ev) => {
      if (dirCtx && intModal.contains(dirCtx.input)) {
        ev.preventDefault();
        closeDirPick(!narrow());
        return;
      }
      if (pickOpen && intModal.contains(pickOpen)) {
        ev.preventDefault();
        closePick(true);
        return;
      }
      if (anyPeerPopOpen()) {
        ev.preventDefault();
        hidePeerPopovers();
        return;
      }
      if (!supportsTopLayerExit()) {
        ev.preventDefault();
        closeIntModal("cancel");
      }
    });
    intModal.addEventListener("close", () => {
      clearInterval(intPairTimer);
      intPairTimer = null;
      stopOnboardTimers();
      stopPeerModalResources();
      stopPluginModalResources();
      if (pickOpen && intModal.contains(pickOpen)) closePick();
      if (dirCtx && intModal.contains(dirCtx.input)) closeDirPick(false);
      const clearTabs = () => {
        intModalCloseTabsTimer = 0;
        if (intModal.open) return;
        clearPeerHistoryChrome();
        intModal.removeAttribute("data-modal-kind");
        const tabsEl = $("#int-modal-tabs");
        if (tabsEl) {
          tabsEl.hidden = true;
          tabsEl.onclick = null;
          tabsEl.onkeydown = null;
          tabsEl.classList?.remove("has-ink", "is-ink-anim");
          tabsEl.innerHTML = "";
        }
        const bodyEl = $("#int-modal-body");
        if (bodyEl) {
          bodyEl.onclick = null;
          bodyEl.onchange = null;
        }
      };
      clearTimeout(intModalCloseTabsTimer);
      if (supportsTopLayerExit()) {
        // Keep tabs mounted during top-layer exit fade.
        intModalCloseTabsTimer = setTimeout(clearTabs, 220);
      } else {
        clearTabs();
      }
      intModal.returnValue = "";
      intModal.removeAttribute("data-closing");
      intModalKind = null;
      intModalDraft = null;
      refreshInboxIfStale();
    });
  }

  const FEISHU_ONBOARD_FALLBACK_PRESETS = {
    owner_name: "",
    default_name: "我的边牧 · Collie",
    name_template: "{user}的边牧 · Collie",
    fallback_name: "我的边牧 · Collie",
    default_desc: "帮你放牧一群 Agent 的边牧｜盯进度、收结论、只把关键决策端给你 · https://lihuanyu0w0.github.io/collie/",
    homepage_url: "https://lihuanyu0w0.github.io/collie/",
    default_avatar: "cobalt",
    limits: {
      cn: { name_min: 2, name_max: 32, desc_max: 120 },
      intl: { name_min: 2, name_max: 64, desc_max: 240 },
    },
    avatars: [
      { id: "cobalt", label: "钴蓝领巾", color: "#1d4ed8", preview: "/avatars/cobalt.png", url: "https://lihuanyu0w0.github.io/collie/avatars/cobalt.png" },
      { id: "terracotta", label: "赤陶领巾", color: "#c2410c", preview: "/avatars/terracotta.png", url: "https://lihuanyu0w0.github.io/collie/avatars/terracotta.png" },
      { id: "pine", label: "松绿领巾", color: "#15803d", preview: "/avatars/pine.png", url: "https://lihuanyu0w0.github.io/collie/avatars/pine.png" },
      { id: "plum", label: "梅紫领巾", color: "#7e22ce", preview: "/avatars/plum.png", url: "https://lihuanyu0w0.github.io/collie/avatars/plum.png" },
    ],
  };

  function getFeishuOnboardPresets(item) {
    const raw = item?.extra?.onboard_presets;
    const base = FEISHU_ONBOARD_FALLBACK_PRESETS;
    if (!raw || typeof raw !== "object") return base;
    const avatars = Array.isArray(raw.avatars) && raw.avatars.length ? raw.avatars : base.avatars;
    return {
      ...base,
      ...raw,
      limits: {
        cn: { ...base.limits.cn, ...(raw.limits?.cn || {}) },
        intl: { ...base.limits.intl, ...(raw.limits?.intl || {}) },
      },
      avatars,
    };
  }

  function runeCount(s) {
    return Array.from(String(s || "")).length;
  }

  function openIntModal(kind) {
    const item = (intPayload?.integrations || []).find((x) => x.kind === kind);
    if (!item || !intModal) return;
    resetIntModalChrome();
    intModal.setAttribute("data-modal-kind", kind === "feishu" ? "feishu" : "gitforge");
    clearPeerHistoryChrome();
    const tabsEl = $("#int-modal-tabs");
    if (tabsEl) { tabsEl.hidden = true; tabsEl.innerHTML = ""; }
    intModalKind = kind;
    const cfg = item.config || {};
    if (kind === "feishu") {
      const presets = getFeishuOnboardPresets(item);
      intModalDraft = {
        kind,
        configured: !!item.configured,
        region: cfg.region || "cn",
        app_id: cfg.app_id || "",
        app_secret: "",
        secret_set: !!item.secret_set,
        allow_open_id: cfg.allow_open_id || (Array.isArray(cfg.allow_open_ids) ? cfg.allow_open_ids.join(", ") : ""),
        feedback_chat_ids: cfg.feedback_chat_id || (Array.isArray(cfg.feedback_chat_ids) ? cfg.feedback_chat_ids.join(", ") : ""),
        group_mention_only: cfg.group_mention_only !== false,
        instant_chat_sync: cfg.instant_chat_sync !== false,
        enabled: !!item.enabled,
        health: item.health || { state: "unconfigured" },
        pairing: item.extra?.pairing || { active: false },
        onboardPresets: presets,
        onboardMode: "create",
        onboardClientId: "",
        onboardName: presets.owner_name ? presets.default_name : "",
        onboardDesc: presets.default_desc || FEISHU_ONBOARD_FALLBACK_PRESETS.default_desc,
        onboardAvatar: presets.default_avatar || "cobalt",
        onboardPersonaOpen: false,
        onboardNameErr: "",
        onboardDescErr: "",
        onboardStarting: false,
        onboard: null,
        onboardDeadlineMs: 0,
        onboardDoneTitle: "",
        onboardDoneMsg: "",
        onboardSource: "",
        swapOpen: false,
        swapRegion: cfg.region || "cn",
        manualOpen: false,
        testState: null,
        testMsg: "",
        saving: false,
      };
      renderIntModal(item);
      if (!intModal.open) intModal.showModal();
      $("#int-modal-body").scrollTop = 0;
      if (intModalDraft.pairing?.active) startPairPoll();
      syncFeishuOnboardOnOpen(item);
      return;
    }

    const extra = item.extra || {};
    const termPR = extra.term_pr || (kind === "github" ? "PR" : "MR");
    const defaultEvents = termPR === "MR" ? { mr: true, mention: true, ci: true } : { pr: true, issue: true, ci: true };
    const evs = cfg.events && Object.keys(cfg.events).length ? { ...defaultEvents, ...cfg.events } : defaultEvents;
    const authMode = cfg.auth_mode || (extra.supports_gh ? "gh" : "cli");
    const shouldAutoProbe = authMode !== "pat";
    intModalDraft = {
      kind,
      engine: "gitforge",
      termPR,
      configured: !!item.configured,
      enabled: !!item.enabled,
      secret_set: !!item.secret_set,
      health: item.health || { state: "unconfigured" },
      extra,
      auth_mode: authMode,
      pat: "",
      watch_mentions: cfg.watch_mentions !== false,
      repos: Array.isArray(cfg.repos) ? [...cfg.repos] : [],
      events: evs,
      handle_mode: cfg.handle_mode || "advise",
      probeState: shouldAutoProbe ? "probing" : null,
      probe: null,
      testState: null,
      testMsg: "",
      samples: null,
      saving: false,
    };
    renderIntModal(item);
    if (!intModal.open) intModal.showModal();
    $("#int-modal-body").scrollTop = 0;
    if (shouldAutoProbe) runForgeProbe(item, { skipInitialRender: true });
  }

  function startPairPoll() {
    clearInterval(intPairTimer);
    intPairTimer = setInterval(async () => {
      if (!intModal?.open || intModalKind !== "feishu" || !intModalDraft) {
        clearInterval(intPairTimer);
        intPairTimer = null;
        return;
      }
      try {
        const r = await api("/api/super/integrations");
        intPayload = r;
        const item = (r.integrations || []).find((x) => x.kind === "feishu");
        if (!item) return;
        const pairing = item.extra?.pairing || { active: false };
        intModalDraft.pairing = pairing;
        intModalDraft.health = item.health || intModalDraft.health;
        if (pairing.captured_open_id) {
          intModalDraft.allow_open_id = item.config?.allow_open_id || pairing.captured_open_id;
          clearInterval(intPairTimer);
          intPairTimer = null;
          toast(tx("fs.pairCaptured", "已自动捕获并锁定你的飞书 OpenID"));
          if (view === "auto" && autoTab === "integrations") loadAuto();
        } else if (!pairing.active) {
          clearInterval(intPairTimer);
          intPairTimer = null;
        }
        renderIntModal(item);
      } catch {}
    }, 2000);
  }

  async function runForgeProbe(item, { skipInitialRender = false } = {}) {
    if (!intModalDraft || intModalKind !== item.kind) return;
    const d = intModalDraft;
    d.probeState = "probing";
    if (!skipInitialRender) renderIntModal(item);
    try {
      const body = {
        config: { auth_mode: d.auth_mode, watch_mentions: d.watch_mentions, repos: d.repos, events: d.events, handle_mode: d.handle_mode },
      };
      if (d.pat.trim()) body.secrets = { pat: d.pat.trim() };
      const res = await api(`/api/super/integrations/${encodeURIComponent(item.kind)}/probe`, { body });
      if (!intModal?.open || intModalKind !== item.kind || !intModalDraft) return;
      d.probeState = res.ready ? "ok" : "err";
      d.probe = res;
      renderIntModal(item);
    } catch (err) {
      if (!intModal?.open || intModalKind !== item.kind || !intModalDraft) return;
      d.probeState = "err";
      d.probe = { ready: false, problem: err.message };
      renderIntModal(item);
    }
  }

  function forgeModeActionPreview(mode, sample, termPR) {
    if (sample.action && mode === sample._mode) return sample.action;
    const k = sample.kind || "pr";
    if (mode === "notify") {
      if (k === "ci") return tx("gf.hintNotifyCi", "按当前模式：仅推送失败摘要和直达链接，不唤醒 Collie");
      if (k === "issue" || k === "mention") return tx("gf.hintNotifyMention", "按当前模式：仅把评论/讨论摘要提醒你，不唤醒 Collie");
      return tx("gf.hintNotifyPr", "按当前模式：仅把 {pr} 摘要发给你，不唤醒 Collie", { pr: termPR });
    }
    if (mode === "agent") {
      return tx("gf.hintRoute", "按当前模式：若已有 Agent 订阅该 {pr} 则直接投递继续修；否则自动转交 Collie 先只读调研汇报", { pr: termPR });
    }
    if (k === "ci") return tx("gf.hintAdviseCi", "按当前模式：Collie 自动拉取失败日志定位原因，给修复拍板选项（不擅自修改远端）");
    if (k === "issue" || k === "mention") return tx("gf.hintAdviseMention", "按当前模式：Collie 结合上下文调研并拟好建议选项，严禁擅自评论");
    return tx("gf.hintAdvisePr", "按当前模式：Collie 自动调研 {pr} 改动与评审意见并给拍板选项，严禁擅自评论或合并", { pr: termPR });
  }

  const CLI_PROVIDER_SCHEMA_EXAMPLE = `{
  "kind": "myforge",
  "name": "My Git Forge",
  "cli_label": "mycli",
  "term_pr": "MR",
  "probe": {
    "cmd": ["mycli", "whoami", "--json"],
    "user_path": "username",
    "repos_path": "repos",
    "repo_field": "path"
  },
  "sources": [
    {
      "id": "reviews",
      "scope": "global",
      "event_kind": "mr",
      "tag": "Review",
      "cmd": ["mycli", "mr", "list", "--reviewer", "@me", "--json"],
      "items_path": "items",
      "map": {
        "id": "id",
        "number": "iid",
        "repo": "repo",
        "title": "title",
        "author": "author.username",
        "url": "web_url",
        "at": "updated_at"
      }
    }
  ],
  "comment_cmd": {
    "cmd": ["mycli", "mr", "comment", "{{repo}}", "{{number}}"],
    "stdin_body": true,
    "id_path": "id",
    "url_path": "url"
  }
}`;

  function openCliGuideModal() {
    if (!intModal) return;
    resetIntModalChrome();
    intModal.setAttribute("data-modal-kind", "cli-guide");
    clearPeerHistoryChrome();
    const tabsEl = $("#int-modal-tabs");
    if (tabsEl) { tabsEl.hidden = true; tabsEl.innerHTML = ""; }
    intModalKind = "cli-guide";
    intModalDraft = { kind: "cli-guide", schemaOpen: false };
    renderCliGuideIntModal();
    if (!intModal.open) intModal.showModal();
    $("#int-modal-body").scrollTop = 0;
  }

  function renderCliGuideIntModal() {
    if (!intModal || !intModalDraft || intModalKind !== "cli-guide") return;
    const d = intModalDraft;
    const cliHintCard = getIntCliHintCard();
    $("#int-modal-icon").innerHTML = INT_ICONS.gitforge;
    $("#int-modal-title").textContent = cliHintCard.name;
    $("#int-modal-sub").textContent = cliHintCard.subtitle;
    $("#int-modal-state").innerHTML = `<span class="sdot unconfigured" aria-hidden="true"></span><span>${esc(tx("int.pluggable", "可插拔"))}</span>`;

    $("#int-modal-body").innerHTML = `
      <section class="int-sec">
        <p class="int-cli-guide-lead">${tx("int.cliGuideLeadHtml", "在 <code>~/.collie/providers/&lt;kind&gt;.json</code> 放入声明式 JSON 插件，即可复用本机已登录的代码托管 CLI（零公网、零明文令牌）。无需手写配置，复制下方提示词发给本机 AI 自动探测字段、落盘并先在本地自测。")}</p>
        <details class="adv-fold int-cli-schema-fold" id="cli-schema-fold"${d.schemaOpen ? " open" : ""}>
          <summary><span class="adv-sum-title">${esc(tx("int.cliGuideSchemaSummary", "查看精简插件 Schema 骨架"))}</span></summary>
          <div class="int-cli-schema-body">
            <pre class="int-schema-pre" tabindex="0"><code>${esc(CLI_PROVIDER_SCHEMA_EXAMPLE)}</code></pre>
            <p class="int-field-help">${esc(tx("int.cliGuideSchemaNote", "拉取方式支持声明式 sources[]，或自定义 poll_cmd / sample_cmd；comment_cmd 可选。"))}</p>
          </div>
        </details>
      </section>
    `;

    $("#int-modal-foot").innerHTML = `
      <span class="int-test-status" id="cli-guide-copy-status" role="status"></span>
      <div class="int-sheet-foot-right">
        <button type="button" class="btn" id="cli-guide-close">${esc(tx("common.close", "关闭"))}</button>
        <button type="button" class="btn primary" id="cli-guide-copy-ai">${esc(tx("int.cliGuideCopyBtn", "复制给 AI 自动生成并自测"))}</button>
      </div>
    `;

    $("#cli-schema-fold")?.addEventListener("toggle", (ev) => {
      d.schemaOpen = !!ev.target.open;
    });
    $("#cli-guide-close")?.addEventListener("click", () => closeIntModal("cancel"));
    let copyResetTimer = 0;
    let lastStatusMsg = "";
    $("#cli-guide-copy-ai")?.addEventListener("click", async () => {
      const prompt = tx("int.cliGuidePrompt", "请帮我为 Collie 生成一个本机自定义代码托管 CLI 接入插件并先在本地自测。");
      const ok = await copyText(prompt);
      const stEl = $("#cli-guide-copy-status");
      clearTimeout(copyResetTimer);
      if (stEl) {
        let msg = ok ? tx("common.copied", "已复制") : tx("common.copyFailed", "复制失败");
        if (msg === lastStatusMsg) msg += "\u00A0";
        lastStatusMsg = msg;
        stEl.className = "int-test-status " + (ok ? "ok" : "err");
        stEl.textContent = "";
        requestAnimationFrame(() => { if (stEl.isConnected) stEl.textContent = msg; });
        copyResetTimer = setTimeout(() => {
          if (!stEl.isConnected) return;
          stEl.textContent = "";
          stEl.className = "int-test-status";
        }, 2000);
      }
      toast(ok ? tx("int.cliGuideCopiedToast", "已复制 AI 配置与自测提示词，可直接粘贴给本机 AI") : tx("common.copyFailed", "复制失败"), ok ? "" : "attn");
    });
  }

  // local plugins modals
  function findLocalPlugin(id) { return (pluginsPayload?.plugins || []).find((x) => x.id === id) || null; }
  function plgVer(v) { return v ? `v${String(v).replace(/^v/i, "")}` : ""; }
  function plgPath(p) { return p.readonly ? (p.legacy_source || p.install_dir) : p.install_dir; }
  function isPlgModal(k, d) { return !!(intModal?.open && intModalKind === k && intModalDraft === d); }
  function plgAlert(msg, prefix = "", role = "alert") {
    return msg ? `<div class="int-modal-alert" role="${role}"><span class="sdot error" aria-hidden="true"></span><div>${prefix ? `<strong>${esc(prefix)}</strong>` : ""}${esc(msg)}</div></div>` : "";
  }
  function repaintIntegrationsGrid(sig = false) {
    if (view !== "auto" || autoTab !== "integrations" || !intPayload) return;
    const body = $("#auto-body");
    if (!body) return;
    const advOpen = (!sig || body._renderedTab === "integrations") && !!body.querySelector("#int-adv-fold[open]");
    if (sig) {
      body._intSig = JSON.stringify({ r: intPayload, p: peersPayload });
      body._pluginsSig = plgSig(pluginsPayload, false);
    }
    gmKeyed(body, ".int-card", () => {
      body.innerHTML = integrationsHTML(intPayload, peersPayload, pluginsPayload);
      if (advOpen) { const f = body.querySelector("#int-adv-fold"); if (f) f.open = true; }
    }, body._renderedTab === "integrations" && !!body._tabRendered, ".int-foot");
  }
  async function refreshPluginsData(force = true) {
    const gen = ++pluginsFetchGen;
    const r = await api(force ? "/api/super/plugins?refresh=1" : "/api/super/plugins");
    if (gen !== pluginsFetchGen) return pluginsPayload || r;
    pluginsPayload = r;
    if (autoCache.integrations) autoCache.integrations = { ...autoCache.integrations, pluginsData: r };
    repaintIntegrationsGrid(true);
    return r;
  }
  async function togglePluginCard(id, btn) {
    const p = findLocalPlugin(id);
    if (!p || p.readonly || p.state === "connecting") return;
    const on = !p.enabled, act = on ? "start" : "stop", s = p.kind === "service";
    const card = btn?.closest?.(".int-card");
    gmSw(btn, on, 1);
    const prev = [p.state, p.summary, p.enabled];
    p.state = "connecting"; p.enabled = on;
    p.summary = tx(on ? (s ? "plg.togglingStart" : "plg.togglingEnable") : (s ? "plg.togglingStop" : "plg.togglingDisable"));
    if (card) {
      const sd = card.querySelector?.(".sdot"), st = card.querySelector?.(".int-status-txt");
      if (sd) sd.className = "sdot connecting";
      if (st) st.textContent = p.summary;
    } else repaintIntegrationsGrid(false);
    try {
      const res = await api(`/api/super/plugins/${encodeURIComponent(id)}/action`, { body: { action: act } });
      if (res?.plugin && pluginsPayload?.plugins) {
        const i = pluginsPayload.plugins.findIndex((x) => x.id === id);
        if (i >= 0) pluginsPayload.plugins[i] = res.plugin;
      }
      toast(tx(on ? (s ? "plg.startedToast" : "plg.enabledToast") : (s ? "plg.stoppedToast" : "plg.disabledToast"), "", { name: p.name }));
      await refreshPluginsData(false);
    } catch (err) {
      [p.state, p.summary, p.enabled] = prev;
      toast(err.message || tx("common.loadFailed"), "attn");
      await refreshPluginsData(false).catch(() => {});
    }
  }

  const PLG_TAB_ORDER = ["overview", "config", "logs"];
  function syncPluginTabInk({ animate = false } = {}) {
    const d = intModalDraft;
    if (!d || intModalKind !== "plugin" || !intModal || !intModal.open) return;
    const tabsEl = $("#int-modal-tabs");
    const inkEl = $("#plg-tab-ink");
    const activeBtn = $(`#plg-tab-${d.tab}`);
    if (!tabsEl || tabsEl.hidden || !inkEl || !activeBtn) return;
    const x = activeBtn.offsetLeft || 0;
    const w = activeBtn.offsetWidth || 0;
    if (!w) return;
    d._tabInkSyncedSeq = d._tabInkReqSeq || 0;
    if (!animate || prefersPeerReducedMotion()) {
      tabsEl.classList?.remove("is-ink-anim");
      inkEl.style.transform = `translate3d(${x}px, 0, 0) scaleX(${w})`;
      tabsEl.classList?.add("has-ink");
      requestAnimationFrame(() => requestAnimationFrame(() => {
        if (tabsEl.classList?.contains("has-ink")) {
          tabsEl.classList.add("is-ink-anim");
        }
      }));
      return;
    }
    tabsEl.classList?.add("has-ink", "is-ink-anim");
    inkEl.style.transform = `translate3d(${x}px, 0, 0) scaleX(${w})`;
  }
  function schedulePluginTabInk({ animate = false, preferObserver = false } = {}) {
    const d = intModalDraft;
    if (!d || intModalKind !== "plugin" || !intModal || !intModal.open) return;
    const req = (d._tabInkReqSeq = (d._tabInkReqSeq || 0) + 1);
    if (plgTabInkRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(plgTabInkRAF);
      plgTabInkRAF = 0;
    }
    const commit = () => {
      plgTabInkRAF = 0;
      if (!intModal?.open || intModalKind !== "plugin" || intModalDraft !== d) return;
      if (d._tabInkSyncedSeq === req) return;
      syncPluginTabInk({ animate });
    };
    if (typeof requestAnimationFrame !== "function") {
      commit();
      return;
    }
    if (preferObserver) {
      plgTabInkRAF = requestAnimationFrame(() => {
        plgTabInkRAF = 0;
        if (!intModal?.open || intModalKind !== "plugin" || intModalDraft !== d) return;
        if (d._tabInkSyncedSeq === req) return;
        syncPluginTabInk({ animate });
      });
      return;
    }
    plgTabInkRAF = requestAnimationFrame(commit);
  }
  function switchPluginTab(next, { focusTab = false } = {}) {
    const d = intModalDraft;
    if (!d || intModalKind !== "plugin" || !next || d.tab === next) return;
    const prevIdx = PLG_TAB_ORDER.indexOf(d.tab);
    const nextIdx = PLG_TAB_ORDER.indexOf(next);
    const dir = nextIdx >= prevIdx ? 1 : -1;
    if (plgPanelAnim) {
      try { plgPanelAnim.cancel(); } catch {}
      plgPanelAnim = null;
    }
    d.tab = next;
    const bodyEl = $("#int-modal-body");
    if (bodyEl) bodyEl.scrollTop = 0;
    if (next === "config" && !d.cfgDone && !d.cfgLoad) {
      loadPluginConfig(d, { tabSwitched: true, dir });
    } else if (next === "logs" && !d.logDone && !d.logLoad) {
      loadPluginLogs(d, false, { tabSwitched: true, dir });
    } else {
      renderPluginModal({ tabSwitched: true, dir });
    }
    syncPluginTabInk({ animate: true });
    if (focusTab) {
      try { $(`#plg-tab-${next}`)?.focus?.({ preventScroll: true }); } catch {}
    }
  }
  function openPluginModal(id, tab = "overview") {
    const p = findLocalPlugin(id);
    if (!p || !intModal) return;
    resetIntModalChrome();
    intModal.setAttribute("data-modal-kind", "plugin");
    clearPeerHistoryChrome();
    intModalKind = "plugin";
    intModalDraft = {
      id: p.id, p, tab,
      _tabsSig: "",
      cfgLoad: tab === "config",
      logLoad: tab === "logs",
      schema: Array.isArray(p.config_schema) ? p.config_schema : [],
      val: {}, secSet: {}, sec: {}, clr: new Set(), rev: new Set(), ferr: {},
      cfgPath: p.config_path || "", lines: [], src: p.log_source || "", limit: 120, wrap: true, keep: true,
    };
    renderPluginModal();
    if (!intModal.open) intModal.showModal();
    $("#int-modal-body").scrollTop = 0;
    schedulePluginTabInk({ animate: false, preferObserver: true });
    if (tab === "config") loadPluginConfig(intModalDraft, { skipInitialRender: true });
    if (tab === "logs") loadPluginLogs(intModalDraft, false, { skipInitialRender: true });
  }

  async function loadPluginConfig(d, { skipInitialRender = false, tabSwitched = false, dir = 1 } = {}) {
    if (!d || (d.cfgLoad && !skipInitialRender)) return;
    d.cfgLoad = true; d.cfgErr = "";
    if (!skipInitialRender) renderPluginModal({ tabSwitched, dir });
    try {
      const r = await api(`/api/super/plugins/${encodeURIComponent(d.id)}/config`);
      if (!isPlgModal("plugin", d)) return;
      d.schema = Array.isArray(r.schema) ? r.schema : [];
      d.val = r.values && typeof r.values === "object" ? JSON.parse(JSON.stringify(r.values)) : {};
      d.secSet = r.secret_set && typeof r.secret_set === "object" ? { ...r.secret_set } : {};
      d.cfgPath = r.config_path || d.cfgPath;
      d.cfgDone = true;
    } catch (err) { if (isPlgModal("plugin", d)) d.cfgErr = err.message || tx("common.loadFailed"); }
    finally { d.cfgLoad = false; if (isPlgModal("plugin", d)) renderPluginModal(); }
  }

  async function loadPluginLogs(d, silent = false, { skipInitialRender = false, tabSwitched = false, dir = 1 } = {}) {
    if (!d || (d.logLoad && !skipInitialRender)) return;
    d.logLoad = true; d.logErr = "";
    if (!silent && !skipInitialRender) renderPluginModal({ tabSwitched, dir });
    try {
      const r = await api(`/api/super/plugins/${encodeURIComponent(d.id)}/logs?lines=${encodeURIComponent(d.limit)}`);
      if (!isPlgModal("plugin", d)) return;
      d.lines = Array.isArray(r.lines) ? r.lines : [];
      d.src = r.source || d.src;
      d.trunc = !!r.truncated;
      d.logDone = true;
    } catch (err) { if (isPlgModal("plugin", d)) d.logErr = err.message || tx("common.loadFailed"); }
    finally { d.logLoad = false; if (isPlgModal("plugin", d)) renderPluginModal(); }
  }

  function normalizePluginStringListItem(raw, preserveTrailingSpace) {
    const s = String(raw ?? "");
    if (preserveTrailingSpace) {
      return s.replace(/^\s+/, "").replace(/[^\S ]+$/, "");
    }
    return s.trim();
  }

  function normalizePluginStringListValue(raw, preserveTrailingSpace) {
    const src = Array.isArray(raw)
      ? raw
      : (typeof raw === "string" ? raw.replace(/\r\n/g, "\n").split(/[\n,]/) : []);
    const out = [];
    for (const item of src) {
      const v = normalizePluginStringListItem(item, preserveTrailingSpace);
      if (v && !out.includes(v)) out.push(v);
    }
    return out;
  }

  function validatePluginField(f, d) {
    if (!f || f.type === "secret" || f.type === "boolean") return "";
    const raw = d.val[f.key], v = { label: f.label };
    if (f.type === "number") {
      const s = String(raw ?? "").trim();
      if (!s) return f.required ? tx("plg.cfgRequiredErr", "", v) : "";
      const n = Number(s);
      if (!Number.isFinite(n)) return tx("plg.cfgNumErr", "", v);
      if (f.min != null && n < f.min) return tx("plg.cfgMinErr", "", { ...v, min: f.min });
      if (f.max != null && n > f.max) return tx("plg.cfgMaxErr", "", { ...v, max: f.max });
      return "";
    }
    if (f.type === "string_list") {
      const arr = normalizePluginStringListValue(raw, Boolean(f.preserve_trailing_space));
      return f.required && !arr.length ? tx("plg.cfgRequiredErr", "", v) : "";
    }
    return f.required && !String(raw ?? "").trim() ? tx("plg.cfgRequiredErr", "", v) : "";
  }

  function renderPluginModal({ tabSwitched = false, dir = 1 } = {}) {
    if (!intModal || !intModalDraft || intModalKind !== "plugin") return;
    const d = intModalDraft, p = findLocalPlugin(d.id) || d.p;
    if (!p) return;
    d.p = p;
    const st = d.busy ? "connecting" : (p.state || "unconfigured");
    $("#int-modal-icon").innerHTML = pluginIconSVG(p);
    $("#int-modal-title").textContent = p.name;
    $("#int-modal-state").innerHTML = `<span class="sdot ${esc(st)}" aria-hidden="true"></span><span>${esc(d.busy ? tx("plg.st.connecting") : pluginStateLabel(p))}</span>`;
    $("#int-modal-sub").textContent = `${pluginKindLabel(p.kind)} · ${p.readonly ? tx("plg.readonlyPill") : plgVer(p.version)} · ${plgPath(p)}`;

    const tabs = [["overview", "plg.tabOverview"]];
    if (!p.readonly) tabs.push(["config", "plg.tabConfig"]);
    if (p.capabilities?.logs) tabs.push(["logs", "plg.tabLogs"]);
    if (!tabs.some(([id]) => id === d.tab)) d.tab = "overview";
    const tabsEl = $("#int-modal-tabs");
    if (tabsEl) {
      tabsEl.hidden = tabs.length <= 1;
      tabsEl.setAttribute("role", "tablist");
      tabsEl.setAttribute("aria-label", tx("plg.tabsAria"));
      const tabSig = `${curLang()}|${tabs.map(([id]) => id).join(",")}`;
      if (d._tabsSig !== tabSig) {
        d._tabsSig = tabSig;
        tabsEl.classList?.remove("has-ink", "is-ink-anim");
        tabsEl.innerHTML = tabs.map(([id, k]) => `<button type="button" role="tab" id="plg-tab-${id}" tabindex="${d.tab === id ? "0" : "-1"}" aria-selected="${d.tab === id ? "true" : "false"}" data-plg-tab="${id}">${esc(tx(k))}</button>`).join("")
          + `<span class="pm-tab-ink" id="plg-tab-ink" aria-hidden="true"></span>`;
        if (plgTabResizeObserver) {
          try { plgTabResizeObserver.disconnect(); } catch {}
          plgTabResizeObserver = null;
        }
        if (typeof ResizeObserver === "function" && tabs.length > 1) {
          plgTabResizeObserver = new ResizeObserver(() => syncPluginTabInk({ animate: false }));
          try { plgTabResizeObserver.observe(tabsEl); } catch {}
        }
        tabsEl.onclick = (ev) => {
          const next = ev.target.closest("[data-plg-tab]")?.dataset.plgTab;
          if (!next || d.tab === next) return;
          switchPluginTab(next);
        };
        tabsEl.onkeydown = (ev) => {
          const keys = ["ArrowLeft", "ArrowRight", "Home", "End"];
          if (!keys.includes(ev.key) || tabs.length <= 1) return;
          const ids = tabs.map(([id]) => id);
          const idx = Math.max(0, ids.indexOf(d.tab));
          let nextIdx = idx;
          if (ev.key === "ArrowLeft") nextIdx = (idx - 1 + ids.length) % ids.length;
          else if (ev.key === "ArrowRight") nextIdx = (idx + 1) % ids.length;
          else if (ev.key === "Home") nextIdx = 0;
          else if (ev.key === "End") nextIdx = ids.length - 1;
          ev.preventDefault();
          switchPluginTab(ids[nextIdx], { focusTab: true });
        };
      } else {
        for (const [id] of tabs) {
          const btn = $(`#plg-tab-${id}`);
          if (!btn) continue;
          const on = d.tab === id;
          btn.setAttribute("aria-selected", on ? "true" : "false");
          btn.tabIndex = on ? 0 : -1;
        }
      }
    }
    const body = $("#int-modal-body");
    const keepScroll = !tabSwitched && intModal.open ? body.scrollTop : 0;
    if (d.tab === "overview") renderPluginOverviewTab(d, p);
    else if (d.tab === "config") renderPluginConfigTab(d, p);
    else renderPluginLogsTab(d, p);
    body.scrollTop = keepScroll;
    const panelEl = body?.querySelector?.(".plg-panel");
    if (tabSwitched && panelEl && !prefersPeerReducedMotion() && typeof panelEl.animate === "function") {
      if (plgPanelAnim) {
        try { plgPanelAnim.cancel(); } catch {}
      }
      plgPanelAnim = panelEl.animate(
        [
          { opacity: 0, transform: `translate3d(${dir * 4}px, 0, 0)` },
          { opacity: 1, transform: "translate3d(0, 0, 0)" },
        ],
        { duration: 145, easing: "cubic-bezier(0.22, 1, 0.36, 1)" }
      );
      plgPanelAnim.onfinish = () => { plgPanelAnim = null; };
      plgPanelAnim.oncancel = () => { plgPanelAnim = null; };
    }
  }

  function renderPluginOverviewTab(d, p) {
    const run = p.state === "connected", dis = (d.busy || p.state === "connecting") ? "disabled" : "", caps = p.capabilities || {};
    const btns = [];
    if (!p.readonly) {
      if (caps.start && !run) btns.push(`<button type="button" class="btn primary small" data-plg-act="start" ${dis}>${esc(tx("plg.actStart"))}</button>`);
      else if (!caps.start && p.kind !== "service" && !p.enabled) btns.push(`<button type="button" class="btn primary small" data-plg-act="start" ${dis}>${esc(tx("plg.actEnable"))}</button>`);
      if (caps.stop && run) btns.push(`<button type="button" class="btn small" data-plg-act="stop" ${dis}>${esc(tx("plg.actStop"))}</button>`);
      else if (!caps.stop && p.kind !== "service" && p.enabled) btns.push(`<button type="button" class="btn small" data-plg-act="stop" ${dis}>${esc(tx("plg.actDisable"))}</button>`);
      if (caps.restart) btns.push(`<button type="button" class="btn small" data-plg-act="restart" ${dis}>${esc(tx("plg.actRestart"))}</button>`);
    }
    if (caps.check) btns.push(`<button type="button" class="btn small" data-plg-act="check" ${dis}>${esc(tx("plg.actCheck"))}</button>`);
    const webHref = pluginOpenWebHref(p);
    if (webHref && (!d.busy || d.busy === "check") && pluginCanOpenWeb(p)) btns.push(`<a class="btn small plg-web-btn" href="${esc(webHref)}" target="_blank" rel="noopener noreferrer" title="${esc(webHref)}" aria-label="${esc(tx("plg.openWebAria", "打开 {name} 页面", { name: p.name }))}">${esc(tx("plg.openWeb", "打开 ↗"))}</a>`);
    if (p.registered_forge && (intPayload?.integrations || []).some((x) => x.kind === p.id)) btns.push(`<button type="button" class="btn small" data-plg-open-forge>${esc(tx("plg.openForgeConfig"))}</button>`);

    const updDiff = d.upd?.diff || d.upd?.manifest?.diff || null;
    const updDiffHTML = d.upd?.has_update ? pluginDiffListHTML(updDiff) : "";
    const updRisk = !!(d.upd?.has_update && updDiff?.requires_confirmation);
    const upd = d.upd
      ? `<div class="plg-update-box${updDiffHTML || updRisk ? " has-diff" : ""}" role="status"><div class="plg-update-box-head"><div>${esc(d.upd.has_update ? tx("plg.updateFound", "", { latest: d.upd.latest_version, cur: d.upd.current_version }) : tx("plg.updateUpToDate", "", { cur: d.upd.current_version }))}</div>${d.upd.has_update && d.upd.preview_token ? `<button type="button" class="btn primary plg-xs" id="plg-apply-upd" ${d.updApply ? "disabled" : ""}>${esc(tx(d.updApply ? "plg.updating" : (updRisk ? "plg.applyRiskUpdate" : "plg.applyUpdate")))}</button>` : ""}</div>${updRisk ? `<div class="plg-diff-warn-banner"><span class="plg-diff-warn-icon" aria-hidden="true">!</span><span>${esc(tx("plg.diffReviewWarn", "本次更新修改了命令、权限或外部链接，请核对后再确认。"))}</span></div>` : ""}${updDiffHTML}</div>`
      : (p.update_check_error ? `<p class="plg-upd-quiet-note">${esc(tx("plg.updateErrHint", "上次版本检查失败：{err}", { err: p.update_check_error }))}</p>` : "");
    const delDis = d.delBusy ? "disabled" : "";
    const delBox = d.askDel ? `<div class="plg-inline-confirm"><p>${esc(tx("plg.uninstallPrompt", "", { name: p.name, dir: p.install_dir }))}</p><label><input type="checkbox" id="plg-keep-cfg" ${d.keep ? "checked" : ""}> ${esc(tx("plg.keepConfigLabel"))}</label><div class="plg-ctrl-row"><button type="button" class="btn plg-danger-ghost small" id="plg-confirm-del" ${delDis}>${esc(tx(d.delBusy ? "plg.uninstalling" : "plg.confirmUninstall"))}</button><button type="button" class="btn ghost small" id="plg-cancel-del" ${delDis}>${esc(tx("common.cancel"))}</button></div></div>` : "";
    const maint = p.readonly
      ? `<section class="int-sec"><p class="int-field-help">${esc(tx("plg.readonlyNote"))} <code>${esc(plgPath(p))}</code></p></section>`
      : `<section class="int-sec"><h3 class="int-sec-title">${esc(tx("plg.secMaint"))}</h3><div class="plg-ctrl-row">${caps.update ? `<button type="button" class="btn ${p.update_available && !d.upd ? "primary " : ""}small" id="plg-check-upd" ${d.updChk ? "disabled" : ""}>${esc(tx(d.updChk ? "plg.checkingUpdate" : "plg.checkUpdate"))}</button>` : ""}<button type="button" class="btn plg-danger-ghost small" id="plg-ask-del" ${delDis}>${esc(tx("plg.uninstall"))}</button></div>${upd}${delBox}</section>`;
    const metaUpdInfo = pluginUpdateBadgeInfo(p);
    const metaVerHtml = `${esc(p.readonly ? tx("plg.readonlyPill") : plgVer(p.version))}${metaUpdInfo ? ` <span class="plg-upd-pill" title="${esc(metaUpdInfo.title)}"><span class="plg-upd-arrow" aria-hidden="true">↑</span><span>${esc(metaUpdInfo.text)}</span></span>` : ""}`;
    const meta = [
      ["plg.metaKind", `${esc(pluginKindLabel(p.kind))} (<code class="mono">${esc(p.kind)}</code>)`, 0],
      ["plg.metaVersion", metaVerHtml, 1],
      ["plg.metaDir", esc(plgPath(p)), 1],
      ["plg.metaSource", esc(p.source || p.install_dir), 1],
      ["plg.metaManager", esc(p.manager || "-"), 1],
    ].map(([k, v, m]) => `<div class="plg-meta-row"><dt>${esc(tx(k))}</dt><dd${m ? ' class="mono"' : ""}>${v}</dd></div>`).join("");

    const autoStartCtrl = (!p.readonly && p.kind === "service" && caps.start)
      ? `<label class="plg-autostart-toggle"><input type="checkbox" id="plg-autostart-chk" ${p.auto_start ? "checked" : ""} ${d.busy ? "disabled" : ""}> <span>${esc(tx("plg.autoStartLabel", "随 Hub 启动自动拉起服务"))}</span></label>`
      : "";
    const body = $("#int-modal-body"), idEnc = encodeURIComponent(p.id);
    body.innerHTML = `<div class="plg-panel" role="tabpanel" aria-labelledby="plg-tab-overview">${plgAlert(p.state === "error" ? (p.error || p.summary) : "", tx("plg.errBanner"))}${plgAlert(p.duplicate_warning, tx("plg.dupBanner"), "status")}<section class="int-sec"><h3 class="int-sec-title">${esc(tx("plg.secControl"))}</h3><div class="plg-ctrl-row">${btns.join("")}</div>${autoStartCtrl}${p.summary ? `<p class="int-field-help">${esc(tx("plg.curSummary", "", { summary: p.summary }))}</p>` : ""}</section><section class="int-sec"><h3 class="int-sec-title">${esc(tx("plg.secInfo"))}</h3><dl class="plg-meta-list">${meta}</dl></section>${maint}</div>`;
    $("#int-modal-foot").innerHTML = `<span class="int-field-help mono">${esc(p.id)}</span><div class="int-sheet-foot-right"><button type="button" class="btn small" id="plg-done-btn">${esc(tx("plg.done"))}</button></div>`;
    $("#plg-done-btn").onclick = () => closeIntModal("cancel");
    body.onchange = async (ev) => {
      if (ev.target.id === "plg-keep-cfg") {
        d.keep = !!ev.target.checked;
        return;
      }
      if (ev.target.id === "plg-autostart-chk") {
        const nextVal = !!ev.target.checked;
        d.busy = "autostart";
        renderPluginModal();
        try {
          const res = await api(`/api/super/plugins/${idEnc}/autostart`, { body: { auto_start: nextVal } });
          if (res?.plugin) {
            d.p = res.plugin;
            if (pluginsPayload?.plugins) {
              const i = pluginsPayload.plugins.findIndex((x) => x.id === p.id);
              if (i >= 0) pluginsPayload.plugins[i] = res.plugin;
            }
          }
          toast(tx(nextVal ? "plg.autoStartOnToast" : "plg.autoStartOffToast", "", { name: p.name }));
        } catch (err) {
          toast(err.message || tx("common.loadFailed"), "attn");
        } finally {
          d.busy = "";
          if (isPlgModal("plugin", d)) renderPluginModal();
        }
      }
    };
    body.onclick = async (ev) => {
      const b = ev.target.closest("button");
      if (!b || b.disabled) return;
      if (b.dataset.plgAct) {
        const act = b.dataset.plgAct, s = p.kind === "service";
        d.busy = act; renderPluginModal();
        try {
          const res = await api(`/api/super/plugins/${idEnc}/action`, { body: { action: act } });
          if (res?.plugin) {
            d.p = res.plugin;
            if (pluginsPayload?.plugins) {
              const i = pluginsPayload.plugins.findIndex((x) => x.id === p.id);
              if (i >= 0) pluginsPayload.plugins[i] = res.plugin;
            }
          }
          const tk = { start: s ? "plg.startedToast" : "plg.enabledToast", stop: s ? "plg.stoppedToast" : "plg.disabledToast", restart: "plg.restartedToast", check: "plg.checkedToast" }[act];
          toast(tk ? tx(tk, "", { name: p.name }) : tx("plg.done"));
          await refreshPluginsData(false).catch(() => { if (res?.plugin) repaintIntegrationsGrid(false); });
        } catch (err) { toast(err.message || tx("common.loadFailed"), "attn"); }
        finally { d.busy = ""; if (isPlgModal("plugin", d)) renderPluginModal(); }
      } else if (b.hasAttribute("data-plg-open-forge")) openIntModal(p.id);
      else if (b.id === "plg-ask-del") { d.askDel = true; renderPluginModal(); }
      else if (b.id === "plg-cancel-del") { d.askDel = false; renderPluginModal(); }
      else if (b.id === "plg-check-upd") {
        d.updChk = true; d.upd = null; renderPluginModal();
        try { const res = await api(`/api/super/plugins/${idEnc}/update`, { body: { dry_run: true } }); if (isPlgModal("plugin", d)) d.upd = res; }
        catch (err) { toast(err.message || tx("common.loadFailed"), "attn"); }
        finally { d.updChk = false; if (isPlgModal("plugin", d)) renderPluginModal(); }
      } else if (b.id === "plg-apply-upd" && d.upd?.preview_token) {
        d.updApply = true; renderPluginModal();
        try {
          const res = await api(`/api/super/plugins/${idEnc}/update`, { body: { preview_token: d.upd.preview_token } });
          if (!isPlgModal("plugin", d)) return;
          plgBatchPreviewCache = null;
          d.upd = null; if (res?.plugin) d.p = res.plugin;
          toast(tx("plg.updatedToast", "", { name: p.name, ver: res?.plugin?.version || res?.latest_version || p.version }));
          await refreshPluginsData(true);
        } catch (err) { toast(err.message || tx("common.loadFailed"), "attn"); }
        finally { d.updApply = false; if (isPlgModal("plugin", d)) renderPluginModal(); }
      } else if (b.id === "plg-confirm-del") {
        d.delBusy = true; renderPluginModal();
        try {
          await api(`/api/super/plugins/${idEnc}?keep_config=${d.keep ? "1" : "0"}`, { method: "DELETE" });
          toast(tx(d.keep ? "plg.uninstalledKeepToast" : "plg.uninstalledPurgeToast", "", { name: p.name }));
          await closeIntModal("done");
          await refreshPluginsData(true);
        } catch (err) { d.delBusy = false; toast(err.message || tx("common.loadFailed"), "attn"); if (isPlgModal("plugin", d)) renderPluginModal(); }
      }
    };
  }

  function renderPluginConfigTab(d, p) {
    const body = $("#int-modal-body"), noAuto = 'autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false"';
    body.onclick = null; body.onchange = null;
    if (d.cfgLoad && !d.cfgDone) {
      body.innerHTML = `<div class="plg-panel" role="tabpanel" aria-labelledby="plg-tab-config"><div class="int-modal-loading" role="status"><span class="int-spinner" aria-hidden="true"></span><span>${esc(tx("plg.cfgLoading"))}</span></div></div>`;
      $("#int-modal-foot").innerHTML = `<div class="int-sheet-foot-right"><button type="button" class="btn small" id="plg-cfg-cancel">${esc(tx("common.close"))}</button></div>`;
      $("#plg-cfg-cancel").onclick = () => closeIntModal("cancel");
      return;
    }
    const schema = d.schema || [];
    const fields = schema.map((f) => {
      const fid = "plg-cfg-" + String(f.key).replace(/[^A-Za-z0-9_-]/g, "_"), errId = fid + "-err", helpId = fid + "-help";
      const fe = d.ferr[f.key] || "", descBy = [f.help ? helpId : "", fe ? errId : ""].filter(Boolean).join(" ");
      const req = f.required ? ' <span aria-hidden="true">*</span>' : "";
      const eh = `${fe ? `<p class="plg-field-err" id="${esc(errId)}" role="alert">${esc(fe)}</p>` : ""}${f.help ? `<p class="int-field-help" id="${esc(helpId)}">${esc(f.help)}</p>` : ""}`;
      const a11y = `${f.required ? "required" : ""} ${fe ? 'aria-invalid="true"' : ""} ${descBy ? `aria-describedby="${esc(descBy)}"` : ""}`;
      const wrap = (r, c, h = eh) => `<div class="int-field"><label class="int-field-label" for="${esc(fid)}"><span>${esc(f.label)}${req}</span>${r || ""}</label>${c}${h}</div>`;

      if (f.type === "boolean") return `<div class="int-toggle-row"><div class="tl"><b>${esc(f.label)}</b>${f.help ? `<small id="${esc(helpId)}">${esc(f.help)}</small>` : ""}</div><button type="button" class="switch" role="switch" aria-checked="${d.val[f.key] ? "true" : "false"}" aria-label="${esc(f.label)}" data-plg-bool="${esc(f.key)}"></button></div>`;
      if (f.type === "select") {
        const cur = d.val[f.key] ?? "";
        return wrap("", `<select class="plg-sel-in" id="${esc(fid)}" name="${esc(f.key)}" data-plg-val="${esc(f.key)}" ${a11y}>${(f.options || []).map((o) => `<option value="${esc(o.value)}" ${String(cur) === String(o.value) ? "selected" : ""}>${esc(o.label)}</option>`).join("")}</select>`);
      }
      if (f.type === "number") return wrap(f.min != null && f.max != null ? `<span class="opt tnum">${f.min}–${f.max}</span>` : "", `<input class="tnum" id="${esc(fid)}" name="${esc(f.key)}" type="number" inputmode="decimal" ${f.min != null ? `min="${f.min}"` : ""} ${f.max != null ? `max="${f.max}"` : ""} value="${esc(d.val[f.key] ?? "")}" data-plg-val="${esc(f.key)}" ${a11y}>`);
      if (f.type === "string_list") {
        const preserve = Boolean(f.preserve_trailing_space);
        const arr = Array.isArray(d.val[f.key])
          ? d.val[f.key]
          : (typeof d.val[f.key] === "string" ? normalizePluginStringListValue(d.val[f.key], preserve) : []);
        const chipCls = preserve ? "plg-chip-item has-preserve-space" : "plg-chip-item";
        return wrap(`<span class="opt tnum">${esc(tx("plg.cfgItemsCount", "", { n: arr.length }))}</span>`, `${arr.length ? `<div class="plg-chip-list">${arr.map((item, idx) => `<span class="${chipCls}"${preserve ? ' data-preserve-trailing-space="true"' : ""}><span>${esc(item)}</span><button type="button" aria-label="${esc(tx("plg.cfgChipRmAria", "", { item }))}" data-plg-chip-rm="${esc(f.key)}" data-plg-chip-idx="${idx}">×</button></span>`).join("")}</div>` : ""}<div class="int-input-row"><input class="mono" id="${esc(fid)}" type="text" placeholder="${esc(tx("plg.cfgChipPh"))}" data-plg-chip-in="${esc(f.key)}"${preserve ? ' data-preserve-trailing-space="true"' : ""} ${noAuto} enterkeyhint="done" ${fe ? 'aria-invalid="true"' : ""} ${descBy ? `aria-describedby="${esc(descBy)}"` : ""}><button type="button" class="btn small" data-plg-chip-add="${esc(f.key)}">${esc(tx("plg.cfgChipAdd"))}</button></div>`);
      }
      if (f.type === "secret") {
        const isSet = Boolean(d.secSet[f.key]) && !d.clr.has(f.key), nv = d.sec[f.key] || "", rv = d.rev.has(f.key);
        const hl = [f.help || "", f.env ? tx("plg.cfgSecretEnvHint", "", { env: f.env }) : ""].filter(Boolean).join(" · ");
        return wrap(`<span class="plg-secret-pill${isSet ? "" : " is-empty"}">${esc(tx(isSet ? "plg.cfgSecretSet" : "plg.cfgSecretEmpty"))}</span>`, `<div class="int-input-row"><input id="${esc(fid)}" name="${esc(f.key)}" type="${rv ? "text" : "password"}" value="${esc(nv)}" placeholder="${esc(tx(isSet ? "plg.cfgSecretKeepPh" : "plg.cfgSecretNewPh"))}" data-plg-secret="${esc(f.key)}" autocomplete="new-password" autocorrect="off" autocapitalize="none" spellcheck="false" ${hl ? `aria-describedby="${esc(helpId)}"` : ""}>${nv ? `<button type="button" class="btn ghost small" aria-pressed="${rv ? "true" : "false"}" aria-label="${esc(tx(rv ? "plg.cfgSecretHide" : "plg.cfgSecretShow"))}" data-plg-secret-eye="${esc(f.key)}">${esc(tx(rv ? "plg.hide" : "plg.show"))}</button>` : ""}${isSet ? `<button type="button" class="btn ghost small" data-plg-secret-clear="${esc(f.key)}">${esc(tx("plg.cfgSecretClear"))}</button>` : ""}</div>`, hl ? `<p class="int-field-help" id="${esc(helpId)}">${esc(hl)}</p>` : "");
      }
      return wrap("", `<input class="mono" id="${esc(fid)}" name="${esc(f.key)}" type="text" value="${esc(d.val[f.key] ?? "")}" data-plg-val="${esc(f.key)}" ${noAuto} ${a11y}>`);
    }).join("");

    body.innerHTML = `<div class="plg-panel" role="tabpanel" aria-labelledby="plg-tab-config">${plgAlert(d.cfgErr)}<form class="plg-form" id="plg-config-form" novalidate><section class="int-sec">${fields || `<p class="int-field-help">${esc(tx("plg.cfgEmpty"))}</p>`}</section>${schema.length ? `<section class="int-sec"><p class="int-field-help">${tx("plg.cfgFooterNoteHtml", "", { path: esc(d.cfgPath || p.config_path || "config.json") })}</p></section>` : ""}</form></div>`;
    const willRestart = p.kind === "service" && p.state === "connected" && p.capabilities?.restart;
    $("#int-modal-foot").innerHTML = `<button type="button" class="btn ghost small" id="plg-cfg-cancel">${esc(tx("common.cancel"))}</button><div class="int-sheet-foot-right">${schema.length ? `<button type="submit" form="plg-config-form" class="btn primary small" id="plg-cfg-save" ${d.saving ? "disabled" : ""}>${esc(tx(d.saving ? "common.saving" : (willRestart ? "plg.cfgSaveRestart" : "plg.cfgSave")))}</button>` : ""}</div>`;
    $("#plg-cfg-cancel").onclick = () => closeIntModal("cancel");

    const form = $("#plg-config-form");
    const ensureList = (k) => {
      const fld = schema.find((x) => x.key === k);
      if (!Array.isArray(d.val[k])) {
        d.val[k] = typeof d.val[k] === "string" ? normalizePluginStringListValue(d.val[k], Boolean(fld?.preserve_trailing_space)) : [];
      }
      return d.val[k];
    };
    const addChip = (k) => {
      const fld = schema.find((x) => x.key === k);
      const preserve = Boolean(fld?.preserve_trailing_space);
      const inp = form?.querySelector(`[data-plg-chip-in="${CSS.escape(k)}"]`);
      const v = normalizePluginStringListItem(inp?.value || "", preserve);
      if (!v) return;
      const list = ensureList(k);
      if (!list.includes(v)) list.push(v);
      delete d.ferr[k]; renderPluginModal();
      try { $(`[data-plg-chip-in="${CSS.escape(k)}"]`, intModal)?.focus?.({ preventScroll: true }); } catch {}
    };
    form.onclick = (ev) => {
      const b = ev.target.closest("[data-plg-bool],[data-plg-chip-add],[data-plg-chip-rm],[data-plg-secret-eye],[data-plg-secret-clear]");
      if (!b) return;
      if (b.dataset.plgBool) { d.val[b.dataset.plgBool] = !d.val[b.dataset.plgBool]; renderPluginModal(); }
      else if (b.dataset.plgChipAdd) addChip(b.dataset.plgChipAdd);
      else if (b.dataset.plgChipRm) { ensureList(b.dataset.plgChipRm).splice(Number(b.dataset.plgChipIdx), 1); renderPluginModal(); }
      else if (b.dataset.plgSecretEye) { const k = b.dataset.plgSecretEye; d.rev.has(k) ? d.rev.delete(k) : d.rev.add(k); renderPluginModal(); }
      else if (b.dataset.plgSecretClear) { const k = b.dataset.plgSecretClear; d.clr.add(k); delete d.sec[k]; d.rev.delete(k); renderPluginModal(); toast(tx("plg.cfgSecretWillClear")); }
    };
    form.oninput = (ev) => {
      const inp = ev.target;
      if (inp.dataset.plgVal) {
        const k = inp.dataset.plgVal;
        d.val[k] = inp.value;
        if (d.ferr[k] && !validatePluginField(schema.find((x) => x.key === k), d)) { delete d.ferr[k]; inp.removeAttribute("aria-invalid"); $("#" + inp.id + "-err")?.remove(); }
      } else if (inp.dataset.plgSecret) {
        const k = inp.dataset.plgSecret, had = Boolean(d.sec[k]);
        d.sec[k] = inp.value;
        if (inp.value) d.clr.delete(k);
        if (had !== Boolean(inp.value)) {
          const pos = inp.selectionStart; renderPluginModal();
          const ni = $(`[data-plg-secret="${CSS.escape(k)}"]`, intModal);
          if (ni) { try { ni.focus({ preventScroll: true }); ni.setSelectionRange(pos, pos); } catch {} }
        }
      }
    };
    form.onchange = (ev) => { if (ev.target.dataset.plgVal) d.val[ev.target.dataset.plgVal] = ev.target.value; };
    form.addEventListener("focusout", (ev) => {
      const k = ev.target?.dataset?.plgVal;
      if (!k) return;
      const err = validatePluginField(schema.find((x) => x.key === k), d);
      if ((d.ferr[k] || "") !== err) { err ? (d.ferr[k] = err) : delete d.ferr[k]; renderPluginModal(); }
    });
    form.onkeydown = (ev) => {
      if (ev.target.dataset.plgChipIn && ev.key === "Enter" && !ev.isComposing && ev.keyCode !== 229) { ev.preventDefault(); addChip(ev.target.dataset.plgChipIn); }
    };
    form.onsubmit = async (ev) => {
      ev.preventDefault();
      if (d.saving) return;
      let bad = ""; d.ferr = {};
      for (const f of schema) { const err = validatePluginField(f, d); if (err) { d.ferr[f.key] = err; if (!bad) bad = f.key; } }
      if (bad) { renderPluginModal(); $("#plg-cfg-" + String(bad).replace(/[^A-Za-z0-9_-]/g, "_"))?.focus(); return; }
      const values = {}, secrets = {};
      for (const f of schema) {
        if (f.type === "secret") continue;
        if (f.type === "number") { const s = String(d.val[f.key] ?? "").trim(); if (s !== "") values[f.key] = Number(s); }
        else if (f.type === "string_list") values[f.key] = normalizePluginStringListValue(d.val[f.key], Boolean(f.preserve_trailing_space));
        else values[f.key] = d.val[f.key];
      }
      for (const [k, v] of Object.entries(d.sec)) { if (String(v || "").trim()) secrets[k] = String(v).trim(); }
      d.saving = true; d.cfgErr = ""; renderPluginModal();
      try {
        const r = await api(`/api/super/plugins/${encodeURIComponent(p.id)}/config`, { body: { values, secrets, clear_secrets: Array.from(d.clr), apply_restart: willRestart } });
        if (!isPlgModal("plugin", d)) return;
        if (Array.isArray(r.schema)) d.schema = r.schema;
        d.val = r.values || values; d.secSet = r.secret_set || d.secSet;
        d.sec = {}; d.clr = new Set(); d.rev = new Set();
        if (r.plugin) d.p = r.plugin;
        toast(tx(willRestart ? "plg.cfgSavedRestartToast" : "plg.cfgSavedToast"));
        await refreshPluginsData(false);
      } catch (err) { d.cfgErr = err.message || tx("common.loadFailed"); }
      finally { d.saving = false; if (isPlgModal("plugin", d)) renderPluginModal(); }
    };
  }

  function renderPluginLogsTab(d, p) {
    const body = $("#int-modal-body"), content = d.logLoad && !d.logDone ? tx("plg.logsLoading") : (d.lines.length ? d.lines.join("\n") : tx("plg.logsEmpty"));
    body.innerHTML = `<div class="plg-panel" role="tabpanel" aria-labelledby="plg-tab-logs">${plgAlert(d.logErr)}<div class="plg-log-bar"><div class="plg-log-bar-left"><span>${esc(tx("plg.logsRecent"))}</span><select class="plg-sel-in" id="plg-log-limit" aria-label="${esc(tx("plg.logsLinesAria"))}">${[50, 120, 300].map((n) => `<option value="${n}" ${d.limit === n ? "selected" : ""}>${esc(tx("plg.logsLinesOpt", "", { n }))}</option>`).join("")}</select></div><div class="plg-log-bar-right"><button type="button" class="btn plg-xs${d.wrap ? " is-on" : ""}" id="plg-log-wrap" aria-pressed="${d.wrap ? "true" : "false"}">${esc(tx("plg.logsWrap"))}</button><button type="button" class="btn plg-xs" id="plg-log-copy">${esc(tx("common.copy"))}</button><button type="button" class="btn plg-xs" id="plg-log-refresh" ${d.logLoad ? "disabled" : ""}>${esc(tx("plg.logsRefresh"))}</button></div></div><pre class="plg-log-box${d.wrap ? " is-wrap" : ""}" id="plg-log-pre">${esc(content)}</pre><div class="plg-log-foot"><span class="mono" style="overflow-wrap:anywhere">${esc(d.src || p.log_source || "stdout")}</span><span>${esc(tx(d.trunc ? "plg.logsTruncated" : "plg.logsRedacted"))}</span></div></div>`;
    $("#int-modal-foot").innerHTML = `<span class="int-field-help tnum">${esc(tx("plg.logsCount", "", { n: d.lines.length }))}</span><div class="int-sheet-foot-right"><button type="button" class="btn small" id="plg-log-close">${esc(tx("common.close"))}</button></div>`;
    $("#plg-log-close").onclick = () => closeIntModal("cancel");
    body.onchange = (ev) => { if (ev.target.id === "plg-log-limit") { d.limit = Number(ev.target.value) || 120; loadPluginLogs(d); } };
    body.onclick = async (ev) => {
      const id = ev.target.closest("button")?.id;
      if (id === "plg-log-wrap") { d.wrap = !d.wrap; renderPluginModal(); }
      else if (id === "plg-log-copy") { const ok = await copyText($("#plg-log-pre")?.textContent || ""); toast(tx(ok ? "plg.logsCopied" : "common.copyFailed"), ok ? "" : "attn"); }
      else if (id === "plg-log-refresh") { await loadPluginLogs(d); if (!d.logErr) toast(tx("plg.logsRefreshed")); }
    };
  }

  function openPluginInstallModal() {
    if (!intModal) return;
    resetIntModalChrome();
    intModal.setAttribute("data-modal-kind", "plugin-install");
    clearPeerHistoryChrome();
    const tabsEl = $("#int-modal-tabs");
    if (tabsEl) { tabsEl.hidden = true; tabsEl.innerHTML = ""; }
    intModalKind = "plugin-install";
    intModalDraft = { step: 1, source: "", ref: "", sel: new Set() };
    renderPluginInstallModal();
    if (!intModal.open) intModal.showModal();
    $("#int-modal-body").scrollTop = 0;
    try { $("#plg-inst-source")?.focus?.({ preventScroll: true }); } catch {}
  }

  function renderPluginInstallModal(focusHeading = false) {
    if (!intModal || !intModalDraft || intModalKind !== "plugin-install") return;
    const d = intModalDraft, body = $("#int-modal-body"), noAuto = 'autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false"';
    const keepScroll = !focusHeading && intModal.open ? body.scrollTop : 0;
    body.onclick = null; body.onchange = null;
    $("#int-modal-icon").innerHTML = INT_ICONS.download;
    $("#int-modal-state").innerHTML = "";
    if (d.step === 1) {
      $("#int-modal-title").textContent = tx("plg.instTitle1");
      $("#int-modal-sub").textContent = tx("plg.instSub1");
      body.innerHTML = `${plgAlert(d.perr)}<form class="plg-form" id="plg-inst-form" novalidate><div class="int-field"><label class="int-field-label" for="plg-inst-source"><span>${esc(tx("plg.instSourceLabel"))}</span><span class="opt">${esc(tx("plg.instSourceOpt"))}</span></label><input class="mono" id="plg-inst-source" name="source" type="text" required value="${esc(d.source)}" placeholder="${esc(tx("plg.instSourcePh"))}" ${noAuto} enterkeyhint="next" ${d.serr ? 'aria-invalid="true" aria-describedby="plg-inst-source-err"' : ""}>${d.serr ? `<p class="plg-field-err" id="plg-inst-source-err" role="alert">${esc(d.serr)}</p>` : ""}</div><div class="int-field"><label class="int-field-label" for="plg-inst-ref"><span>${esc(tx("plg.instRefLabel"))}</span><span class="opt">${esc(tx("common.optional"))}</span></label><input class="mono" id="plg-inst-ref" name="ref" type="text" value="${esc(d.ref)}" placeholder="${esc(tx("plg.instRefPh"))}" ${noAuto} enterkeyhint="done"></div><div class="plg-trust-banner">${tx("plg.instBoundaryHtml")}</div></form>`;
      $("#int-modal-foot").innerHTML = `<button type="button" class="btn ghost small" id="plg-inst-cancel">${esc(tx("common.cancel"))}</button><div class="int-sheet-foot-right"><button type="submit" form="plg-inst-form" class="btn primary small" id="plg-inst-preview-btn" ${d.pbusy ? "disabled" : ""}>${esc(tx(d.pbusy ? "plg.instPreviewing" : "plg.instPreviewBtn"))}</button></div>`;
      $("#plg-inst-cancel").onclick = () => closeIntModal("cancel");
      const form = $("#plg-inst-form");
      form.oninput = (ev) => {
        if (ev.target.id === "plg-inst-source") { d.source = ev.target.value; if (d.serr) { d.serr = ""; ev.target.removeAttribute("aria-invalid"); $("#plg-inst-source-err")?.remove(); } }
        else if (ev.target.id === "plg-inst-ref") d.ref = ev.target.value;
      };
      form.onsubmit = async (ev) => {
        ev.preventDefault();
        if (d.pbusy) return;
        const src = String(d.source || "").trim();
        if (!src || /^(?:http:\/\/|file:\/\/|ext::|ftp:\/\/|git:\/\/|-)/i.test(src)) {
          d.serr = tx(!src ? "plg.instSourceErr" : "plg.instSourceProtoErr");
          renderPluginInstallModal(); $("#plg-inst-source")?.focus(); return;
        }
        d.pbusy = true; d.perr = ""; d.serr = ""; renderPluginInstallModal();
        try {
          const res = await api("/api/super/plugins/install/preview", { body: { source: src, ref: String(d.ref || "").trim() } });
          if (!isPlgModal("plugin-install", d)) return;
          d.pv = res; d.sel = new Set((res.plugins || []).map((x) => x.id)); d.step = 2; d.pbusy = false;
          renderPluginInstallModal(true); body.scrollTop = 0;
        } catch (err) {
          if (!isPlgModal("plugin-install", d)) return;
          d.pbusy = false; d.perr = err.message || tx("common.loadFailed"); renderPluginInstallModal();
        }
      };
    } else {
      const pv = d.pv || { source_type: "local", commit: "", plugins: [] }, items = Array.isArray(pv.plugins) ? pv.plugins : [], multi = items.length > 1;
      $("#int-modal-title").textContent = tx("plg.instTitle2");
      $("#int-modal-sub").textContent = tx("plg.instSub2", "", {
        type: pluginSourceTypeLabel(pv.source_type),
        commit: pv.resolved_ref && pv.commit ? `${pv.resolved_ref} @ ${pv.commit}` : (pv.commit || pv.resolved_ref || "-"),
      });
      const cards = items.map((item) => {
        const ce = Object.entries(item.commands || {});
        const rows = ce.length ? ce.map(([k, argv]) => `<div class="plg-cmd-row"><span>${esc(k)}</span><code>${esc((Array.isArray(argv) ? argv : []).join(" "))}</code></div>`).join("") : `<p class="int-field-help">${esc(tx("plg.instNoCmds"))}</p>`;
        return `<div class="plg-audit-card"><div class="plg-audit-head">${multi ? `<input type="checkbox" data-plg-inst-pick="${esc(item.id)}" ${d.sel.has(item.id) ? "checked" : ""} aria-label="${esc(tx("plg.instPickAria", "", { name: item.name }))}">` : ""}<div style="min-width:0;flex:1"><div class="plg-audit-title"><span>${esc(item.name)}</span><span class="int-kind-tag">${esc(pluginKindLabel(item.kind))}</span><span class="int-sub-txt mono" style="font-weight:400">${esc(plgVer(item.version))}</span>${item.already_installed ? `<span class="int-kind-tag is-warn">${esc(tx("plg.instUpgradeBadge"))}</span>` : ""}</div><p class="plg-audit-desc">${esc(item.description || "")}</p><p class="int-field-help mono" style="margin-top:4px">${esc(tx("plg.instTargetDir", "", { dir: item.target_dir }))}</p></div></div><div class="plg-cmd-audit" aria-label="${esc(tx("plg.instCmdAuditAria"))}">${rows}</div></div>`;
      }).join("");
      body.innerHTML = `${plgAlert(d.perr)}${cards}<div class="plg-trust-banner">${tx("plg.instTrustHtml")}</div>`;
      const n = d.sel.size;
      const lbl = d.ibusy ? tx("plg.instInstalling") : (multi ? tx("plg.instConfirmBtnN", "", { n }) : tx("plg.instConfirmBtn"));
      $("#int-modal-foot").innerHTML = `<button type="button" class="btn ghost small" id="plg-inst-back" ${d.ibusy ? "disabled" : ""}>${esc(tx("plg.instBackBtn"))}</button><div class="int-sheet-foot-right"><button type="button" class="btn primary small" id="plg-inst-confirm" ${!n || d.ibusy ? "disabled" : ""}>${esc(lbl)}</button></div>`;
      $("#plg-inst-back").onclick = () => { d.step = 1; d.perr = ""; renderPluginInstallModal(true); body.scrollTop = 0; };
      body.onchange = (ev) => { const id = ev.target.dataset.plgInstPick; if (id) { ev.target.checked ? d.sel.add(id) : d.sel.delete(id); renderPluginInstallModal(); } };
      $("#plg-inst-confirm").onclick = async () => {
        if (d.ibusy || !d.sel.size || !pv.preview_token) return;
        d.ibusy = true; d.perr = ""; renderPluginInstallModal();
        try {
          const res = await api("/api/super/plugins/install", { body: { preview_token: pv.preview_token, selected_ids: Array.from(d.sel) } });
          const names = (res?.plugins || []).map((x) => x.name).join(", ") || Array.from(d.sel).join(", ");
          toast(tx("plg.instDoneToast", "", { names }));
          await closeIntModal("done");
          await refreshPluginsData(true);
        } catch (err) {
          if (!isPlgModal("plugin-install", d)) return;
          d.ibusy = false; d.perr = err.message || tx("common.loadFailed"); renderPluginInstallModal();
        }
      };
    }
    body.scrollTop = keepScroll;
    if (focusHeading) { try { $("#int-modal-title")?.focus?.({ preventScroll: true }); } catch {} }
  }

  function syncPluginTopBarActionsDOM() {
    if (view !== "auto" || autoTab !== "integrations") return;
    const acts = $("#auto-body")?.querySelector?.("#int-intro-acts");
    if (acts) acts.innerHTML = pluginTopBarActionsHTML(pluginsPayload, !pluginsPayload && !!pluginsFetchPromise);
  }

  async function checkAllPluginUpdates() {
    if (plgBatchChecking) return;
    plgBatchChecking = true;
    syncPluginTopBarActionsDOM();
    try {
      const res = await api("/api/super/plugins/update", { body: { dry_run: true } });
      plgBatchPreviewCache = { resp: res, at: Date.now() };
      await refreshPluginsData(false).catch(() => {});
      const avail = Number(res?.summary?.update_available) || 0;
      const failed = (Number(res?.summary?.failed) || 0) + (Array.isArray(res?.errors) ? res.errors.length : 0);
      if (avail > 0) {
        toast(tx("plg.checkAllFoundToast", "发现 {n} 个插件可更新", { n: avail }));
      } else if (failed > 0) {
        toast(tx("plg.checkAllPartialErrToast", "检查完成：暂无更新，{failed} 项检查失败", { failed }), "attn");
      } else {
        toast(tx("plg.checkAllUpToDateToast", "所有已托管插件均为最新版本"));
      }
    } catch (err) {
      toast(err.message || tx("common.loadFailed"), "attn");
    } finally {
      plgBatchChecking = false;
      syncPluginTopBarActionsDOM();
    }
  }

  async function fetchBatchUpdatePreview(d, forceFresh = false) {
    if (!d) return;
    const cached = !forceFresh && plgBatchPreviewCache && (Date.now() - plgBatchPreviewCache.at < 150000) ? plgBatchPreviewCache.resp : null;
    if (cached && cached.preview_token && (Number(cached.summary?.update_available) || 0) > 0) {
      d.pv = cached;
      d.sel = new Set((cached.items || []).filter((x) => x.status === "update_available").map((x) => x.id));
      d.loading = false;
      d.err = "";
      renderPluginBatchUpdateModal(true);
      return;
    }
    d.loading = true;
    d.err = "";
    d.result = null;
    renderPluginBatchUpdateModal();
    try {
      const res = await api("/api/super/plugins/update", { body: { dry_run: true } });
      plgBatchPreviewCache = { resp: res, at: Date.now() };
      if (!isPlgModal("plugin-update-all", d)) return;
      d.pv = res;
      d.sel = new Set((res.items || []).filter((x) => x.status === "update_available").map((x) => x.id));
      d.loading = false;
      renderPluginBatchUpdateModal(true);
      refreshPluginsData(false).catch(() => {});
    } catch (err) {
      if (!isPlgModal("plugin-update-all", d)) return;
      d.loading = false;
      d.err = err.message || tx("common.loadFailed");
      renderPluginBatchUpdateModal();
    }
  }

  function openPluginBatchUpdateModal() {
    if (!intModal) return;
    resetIntModalChrome();
    intModal.setAttribute("data-modal-kind", "plugin-update-all");
    clearPeerHistoryChrome();
    const tabsEl = $("#int-modal-tabs");
    if (tabsEl) { tabsEl.hidden = true; tabsEl.innerHTML = ""; }
    intModalKind = "plugin-update-all";
    intModalDraft = { loading: true, applying: false, pv: null, result: null, err: "", sel: new Set() };
    renderPluginBatchUpdateModal();
    if (!intModal.open) intModal.showModal();
    $("#int-modal-body").scrollTop = 0;
    fetchBatchUpdatePreview(intModalDraft, false);
  }

  function renderPluginBatchUpdateModal(focusHeading = false) {
    if (!intModal || !intModalDraft || intModalKind !== "plugin-update-all") return;
    const d = intModalDraft, body = $("#int-modal-body");
    const keepScroll = !focusHeading && intModal.open ? body.scrollTop : 0;
    body.onclick = null; body.onchange = null;
    $("#int-modal-icon").innerHTML = INT_ICONS.arrowUp;
    $("#int-modal-state").innerHTML = "";
    $("#int-modal-title").textContent = tx("plg.batchTitle", "更新本地插件");

    if (d.loading) {
      $("#int-modal-sub").textContent = tx("plg.batchSubLoading", "只读预检上游清单与差异，不执行任何脚本…");
      body.innerHTML = `<div class="int-modal-loading" aria-busy="true"><span class="int-spinner" aria-hidden="true"></span><span>${esc(tx("plg.batchLoading", "正在只读预检各插件更新与权限差异…"))}</span></div>`;
      $("#int-modal-foot").innerHTML = `<button type="button" class="btn ghost small" id="plg-upd-cancel">${esc(tx("common.cancel"))}</button>`;
      $("#plg-upd-cancel").onclick = () => closeIntModal("cancel");
      return;
    }

    if (d.result) {
      const r = d.result;
      const rItems = Array.isArray(r.items) ? r.items : [];
      const updatedItems = rItems.filter((x) => x.status === "updated");
      const failedItems = rItems.filter((x) => x.status === "failed");
      $("#int-modal-sub").textContent = tx("plg.batchSubDone", "已更新 {updated} 项 · {failed} 项失败", { updated: updatedItems.length, failed: failedItems.length });
      const cards = [...updatedItems, ...failedItems].map((it) => {
        const ok = it.status === "updated";
        return `<div class="plg-audit-card"><div class="plg-audit-head"><div style="min-width:0;flex:1"><div class="plg-audit-title"><span>${esc(it.name || it.id)}</span><span class="plg-upd-result-badge ${ok ? "is-ok" : "is-err"}">${esc(tx(ok ? "plg.batchUpdatedBadge" : "plg.batchFailedBadge", ok ? "已更新" : "失败"))}</span><span class="plg-upd-ver-delta">${esc(formatPluginVersionDelta(it.current_version, it.latest_version, it.current_commit, it.latest_commit))}</span></div>${!ok && it.error ? `<p class="plg-field-err" role="alert">${esc(it.error)}</p>` : ""}</div></div></div>`;
      }).join("");
      const warn = failedItems.length
        ? `<div class="int-modal-alert" role="alert"><span class="sdot error" aria-hidden="true"></span><div><strong>${esc(tx("plg.batchResultFailedTitle", "以下插件更新失败（已保留原有版本回滚保护）："))}</strong></div></div>`
        : "";
      body.innerHTML = `${warn}${cards}`;
      $("#int-modal-foot").innerHTML = `<div class="int-sheet-foot-right" style="margin-left:auto"><button type="button" class="btn primary small" id="plg-upd-close">${esc(tx("plg.done"))}</button></div>`;
      $("#plg-upd-close").onclick = () => closeIntModal("done");
      body.scrollTop = keepScroll;
      if (focusHeading) { try { $("#int-modal-title")?.focus?.({ preventScroll: true }); } catch {} }
      return;
    }

    const pv = d.pv || { items: [], errors: [], summary: {} };
    const items = Array.isArray(pv.items) ? pv.items : [];
    const pending = items.filter((x) => x.status === "update_available");
    const failed = items.filter((x) => x.status === "failed");
    const upToDate = items.filter((x) => x.status === "up_to_date").length;
    const skipped = items.filter((x) => x.status === "skipped").length;
    const otherCount = skipped + failed.length;
    $("#int-modal-sub").textContent = otherCount > 0
      ? tx("plg.batchSubSummaryMore", "发现 {avail} 项可更新 · {up} 项已是最新 · {other} 项跳过/失败", { avail: pending.length, up: upToDate, other: otherCount })
      : tx("plg.batchSubSummary", "发现 {avail} 项可更新 · {up} 项已是最新", { avail: pending.length, up: upToDate });

    const selectedPending = pending.filter((x) => d.sel.has(x.id));
    const hasRiskySelected = selectedPending.some((x) => !!(x.diff?.requires_confirmation || x.manifest?.diff?.requires_confirmation));

    const warnBanner = hasRiskySelected
      ? `<div class="plg-diff-warn-banner"><span class="plg-diff-warn-icon" aria-hidden="true">!</span><span>${esc(tx("plg.batchConfirmWarn", "以下更新包含命令、权限或外部链接变更，请逐项核对差异后再手动确认。"))}</span></div>`
      : "";

    const pendingCards = pending.map((it) => {
      const diff = it.diff || it.manifest?.diff || null;
      const diffHTML = pluginDiffListHTML(diff);
      const pickId = "plg-upd-pick-" + String(it.id).replace(/[^A-Za-z0-9_-]/g, "_");
      const srcHint = [it.source || "", it.ref || ""].filter(Boolean).join(" · ");
      const compatWarn = it.manifest?.compat && it.manifest.compat.compatible === false
        ? `<p class="plg-field-err">${esc(tx("plg.batchCompatWarn", "兼容性提示：目标版本可能不满足当前环境前置条件，请谨慎更新。"))}</p>`
        : "";
      return `<div class="plg-audit-card"><div class="plg-audit-head"><input type="checkbox" id="${esc(pickId)}" data-plg-upd-pick="${esc(it.id)}" ${d.sel.has(it.id) ? "checked" : ""} ${d.applying ? "disabled" : ""} aria-label="${esc(tx("plg.batchPickAria", "选择更新 {name}", { name: it.name || it.id }))}"><div style="min-width:0;flex:1"><div class="plg-audit-title"><label class="plg-upd-pick-label" for="${esc(pickId)}"><span>${esc(it.name || it.id)}</span></label>${it.kind ? `<span class="int-kind-tag">${esc(pluginKindLabel(it.kind))}</span>` : ""}<span class="plg-upd-ver-delta">${esc(formatPluginVersionDelta(it.current_version, it.latest_version, it.current_commit, it.latest_commit))}</span></div>${srcHint ? `<p class="int-field-help mono" style="margin-top:3px;overflow-wrap:anywhere">${esc(srcHint)}</p>` : ""}${compatWarn}</div></div>${diffHTML || `<p class="plg-upd-quiet-note">${esc(tx("plg.batchNoRiskyDiff", "仅版本或代码更新，未变更声明命令、权限或外部链接。"))}</p>`}</div>`;
    }).join("");

    const failAlert = failed.length
      ? `<div class="int-modal-alert" role="alert"><span class="sdot error" aria-hidden="true"></span><div><strong>${esc(tx("plg.batchFailedTitle", "以下插件检查失败（其余插件可正常更新）："))}</strong><ul>${failed.map((x) => `<li><code class="mono">${esc(x.id)}</code> — ${esc(x.error || "")}</li>`).join("")}</ul></div></div>`
      : "";
    const emptyNote = !pending.length && !d.err
      ? `<p class="int-field-help">${esc(tx("plg.batchEmpty", "当前所有已托管插件均为最新版本。"))}</p>`
      : "";
    const skipNote = (upToDate > 0 || skipped > 0) && pending.length > 0
      ? `<p class="plg-upd-quiet-note">${esc(tx("plg.batchSkippedNote", "另有 {up} 项已是最新，{skip} 项未记录来源已跳过。", { up: upToDate, skip: skipped }))}</p>`
      : "";

    body.innerHTML = `${plgAlert(d.err)}${warnBanner}${pendingCards}${emptyNote}${failAlert}${skipNote}`;

    const n = selectedPending.length;
    const confirmLbl = d.applying
      ? tx("plg.updating", "更新中…")
      : (hasRiskySelected
        ? tx("plg.batchConfirmRiskBtnN", "接受变更并更新 ({n})", { n })
        : tx("plg.batchConfirmBtnN", "确认更新 ({n})", { n }));
    const rightBtns = pending.length && pv.preview_token
      ? `<button type="button" class="btn ghost small" id="plg-upd-recheck" ${d.applying ? "disabled" : ""}>${esc(tx("plg.batchRecheck", "重新预检"))}</button><button type="button" class="btn primary small" id="plg-upd-confirm" ${!n || d.applying ? "disabled" : ""}>${esc(confirmLbl)}</button>`
      : `<button type="button" class="btn small" id="plg-upd-recheck">${esc(tx("plg.batchRecheck", "重新预检"))}</button>`;
    $("#int-modal-foot").innerHTML = `<button type="button" class="btn ghost small" id="plg-upd-cancel" ${d.applying ? "disabled" : ""}>${esc(tx("common.cancel"))}</button><div class="int-sheet-foot-right">${rightBtns}</div>`;

    $("#plg-upd-cancel").onclick = () => closeIntModal("cancel");
    $("#plg-upd-recheck").onclick = () => fetchBatchUpdatePreview(d, true);
    body.onchange = (ev) => {
      const id = ev.target?.dataset?.plgUpdPick;
      if (!id) return;
      ev.target.checked ? d.sel.add(id) : d.sel.delete(id);
      renderPluginBatchUpdateModal();
    };
    const confirmBtn = $("#plg-upd-confirm");
    if (confirmBtn) {
      confirmBtn.onclick = async () => {
        if (d.applying || !n || !pv.preview_token) return;
        d.applying = true;
        d.err = "";
        renderPluginBatchUpdateModal();
        try {
          const res = await api("/api/super/plugins/update", {
            body: { preview_token: pv.preview_token, selected_ids: Array.from(d.sel) },
          });
          plgBatchPreviewCache = null;
          if (!isPlgModal("plugin-update-all", d)) return;
          d.applying = false;
          const okCount = Number(res?.summary?.updated) || 0;
          const failCount = Number(res?.summary?.failed) || 0;
          if (failCount > 0) {
            d.result = res;
            toast(tx("plg.batchPartialToast", "已更新 {ok} 个插件，{fail} 个失败", { ok: okCount, fail: failCount }), "attn");
            renderPluginBatchUpdateModal(true);
            refreshPluginsData(true).catch(() => {});
          } else {
            toast(tx("plg.batchDoneToast", "已更新 {n} 个本地插件", { n: okCount || n }));
            await closeIntModal("done");
            await refreshPluginsData(true);
          }
        } catch (err) {
          plgBatchPreviewCache = null;
          if (!isPlgModal("plugin-update-all", d)) return;
          d.applying = false;
          d.err = err.message || tx("common.loadFailed");
          renderPluginBatchUpdateModal();
        }
      };
    }
    body.scrollTop = keepScroll;
    if (focusHeading) { try { $("#int-modal-title")?.focus?.({ preventScroll: true }); } catch {} }
  }

  function renderIntModal(item) {
    if (!intModal || !intModalDraft) return;
    if (intModalDraft.kind === "cli-guide") {
      renderCliGuideIntModal();
    } else if (intModalDraft.kind === "feishu") {
      renderFeishuIntModal(item);
    } else {
      renderGitForgeIntModal(item);
    }
  }

  async function syncFeishuOnboardOnOpen(item) {
    try {
      const res = await api("/api/super/integrations/feishu/onboard");
      if (!intModal?.open || intModalKind !== "feishu" || !intModalDraft) return;
      if (res && (res.state === "waiting" || res.state === "domain_switched")) {
        intModalDraft.onboard = res;
        intModalDraft.onboardDeadlineMs = Date.now() + Math.max(0, Number(res.remaining_sec) || 0) * 1000;
        const isRepair = !!(intModalDraft.configured && res.mode === "existing" && res.client_id && res.client_id === intModalDraft.app_id);
        if (intModalDraft.configured) {
          intModalDraft.onboardSource = isRepair ? "repair" : "swap";
          if (!isRepair) {
            intModalDraft.swapOpen = true;
            if (res.region) intModalDraft.swapRegion = res.region;
          }
        } else {
          intModalDraft.onboardSource = "onboard";
          if (res.region) intModalDraft.region = res.region;
        }
        if (res.mode === "existing" || res.mode === "create") intModalDraft.onboardMode = res.mode;
        if (res.avatar) intModalDraft.onboardAvatar = res.avatar;
        if (res.name && res.name !== intModalDraft.onboardPresets?.name_template) intModalDraft.onboardName = res.name;
        if (res.desc) intModalDraft.onboardDesc = res.desc;
        renderIntModal(item);
        startOnboardPoll(item);
      }
    } catch {}
  }

  function startOnboardPoll(item) {
    stopOnboardTimers();
    intOnboardTickTimer = setInterval(() => {
      if (!intModal?.open || intModalKind !== "feishu" || !intModalDraft) {
        stopOnboardTimers();
        return;
      }
      const cd = $("#fs-ob-countdown");
      if (cd) cd.textContent = formatOnboardRemaining(onboardRemainingSec(intModalDraft));
    }, 1000);
    intOnboardPollTimer = setInterval(async () => {
      if (!intModal?.open || intModalKind !== "feishu" || !intModalDraft) {
        stopOnboardTimers();
        return;
      }
      const d = intModalDraft;
      try {
        const res = await api("/api/super/integrations/feishu/onboard");
        if (!intModal?.open || intModalKind !== "feishu" || intModalDraft !== d) return;
        const st = res?.state || "idle";
        if (st === "waiting" || st === "domain_switched") {
          const prevSt = d.onboard?.state;
          const prevRegion = d.onboard?.region;
          d.onboard = res;
          d.onboardDeadlineMs = Date.now() + Math.max(0, Number(res.remaining_sec) || 0) * 1000;
          if (res.region) {
            if (d.onboardSource === "swap") d.swapRegion = res.region;
            else if (!d.configured) d.region = res.region;
          }
          if (st !== prevSt || res.region !== prevRegion) {
            renderIntModal(item);
          } else {
            const cd = $("#fs-ob-countdown");
            if (cd) cd.textContent = formatOnboardRemaining(onboardRemainingSec(d));
          }
          return;
        }
        stopOnboardTimers();
        if (st === "completed") {
          const prevAppID = d.app_id;
          const wasSwap = d.onboardSource === "swap" || (d.configured && (res.mode === "create" || (res.app_id && prevAppID && res.app_id !== prevAppID)));
          const wasExisting = res.mode === "existing";
          d.onboard = null;
          d.onboardDeadlineMs = 0;
          d.swapOpen = false;
          d.onboardSource = "";
          const doneTitle = wasSwap
            ? (wasExisting ? tx("fs.doneSwapExisting", "已更换并绑定新的飞书机器人") : tx("fs.doneSwapCreate", "已新建并切换为新的飞书机器人"))
            : (wasExisting || d.configured ? tx("fs.doneRepair", "已完成已有应用的权限与双长连接补齐") : tx("fs.doneCreate", "已完成飞书机器人创建与长连接接入"));
          const doneMsg = wasSwap
            ? tx("fs.doneSwapNote", "已原子替换应用凭据并重载长连接，原有安全白名单与只读监听群已自动保留；可点下方「测试连通 · 发验证卡片」校验。")
            : tx("fs.doneCreateNote", "凭据已按 0600 权限安全保存并自动拉起长连接，可点下方「测试连通 · 发验证卡片」校验；若企业开启应用发布审批，待管理员通过后即可收发消息。");
          const toastMsg = wasSwap
            ? tx("fs.doneSwapToast", "已更换飞书机器人并重载长连接")
            : (wasExisting || d.configured ? tx("fs.doneRepairToast", "已补齐飞书应用权限并重载长连接") : tx("fs.doneCreateToast", "飞书机器人已自动配置并启动长连接"));
          try {
            const r = await api("/api/super/integrations");
            intPayload = r;
            const fresh = (r.integrations || []).find((x) => x.kind === "feishu") || item;
            const fc = fresh.config || {};
            d.configured = !!fresh.configured;
            d.secret_set = !!fresh.secret_set;
            d.enabled = !!fresh.enabled;
            d.region = fc.region || res.region || d.region;
            d.swapRegion = d.region;
            d.app_id = fc.app_id || res.app_id || d.app_id;
            d.app_secret = "";
            d.allow_open_id = fc.allow_open_id || (Array.isArray(fc.allow_open_ids) ? fc.allow_open_ids.join(", ") : (res.open_id || d.allow_open_id));
            d.feedback_chat_ids = fc.feedback_chat_id || (Array.isArray(fc.feedback_chat_ids) ? fc.feedback_chat_ids.join(", ") : d.feedback_chat_ids);
            d.health = fresh.health || d.health;
            d.onboardDoneTitle = doneTitle;
            d.onboardDoneMsg = doneMsg;
            renderIntModal(fresh);
            $("#int-modal-body").scrollTop = 0;
            toast(toastMsg);
            if (view === "auto" && autoTab === "integrations") loadAuto();
          } catch {
            d.configured = true;
            d.secret_set = true;
            d.enabled = true;
            if (res.app_id) d.app_id = res.app_id;
            if (res.region) { d.region = res.region; d.swapRegion = res.region; }
            if (res.open_id && !d.allow_open_id) d.allow_open_id = res.open_id;
            d.onboardDoneTitle = doneTitle;
            d.onboardDoneMsg = doneMsg;
            renderIntModal(item);
          }
          return;
        }
        d.onboard = st === "idle" ? null : res;
        d.onboardDeadlineMs = 0;
        renderIntModal(item);
      } catch {}
    }, 2000);
  }

  function renderFeishuIntModal(item) {
    const d = intModalDraft;
    const bodyEl = $("#int-modal-body");
    const keepScroll = intModal.open && bodyEl ? bodyEl.scrollTop : 0;
    const isConfigured = !!(d.configured || d.secret_set || item?.configured || item?.secret_set);
    const st = intEffectiveState({ configured: !!d.app_id && (d.secret_set || !!d.app_secret), enabled: d.enabled, health: d.health });
    const ob = d.onboard;
    const isObWaiting = !!(ob && (ob.state === "waiting" || ob.state === "domain_switched"));
    const isObTerminalErr = !!(ob && (ob.state === "denied" || ob.state === "expired" || ob.state === "error"));

    $("#int-modal-icon").innerHTML = INT_ICONS[d.kind] || INT_ICONS.gitforge;
    $("#int-modal-title").textContent = item?.name ? locInt(item.name) : tx("fs.title", "飞书机器人");
    $("#int-modal-sub").textContent = item?.subtitle ? locInt(item.subtitle) : tx("fs.sub", "长连接双向对话 · 零公网门槛");
    $("#int-modal-state").innerHTML = `<span class="sdot ${esc(st)}" aria-hidden="true"></span><span>${esc(INT_STATUS_TEXT[st] || st)}</span>`;

    const testRow = () => {
      if (d.testState === "testing") {
        return `<span class="int-test-status" role="status"><span class="int-spinner" aria-hidden="true"></span><span>${esc(tx("fs.testing", "正在校验应用凭据并尝试发送验证卡片…"))}</span></span>`;
      }
      if (d.testState === "ok") {
        return `<span class="int-test-status ok" role="status"><svg viewBox="0 0 24 24" style="width:15px;height:15px" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg><span>${esc(d.testMsg)}</span></span>`;
      }
      if (d.testState === "err") {
        return `<span class="int-test-status err" role="status">${esc(d.testMsg)}</span>`;
      }
      return `<span class="int-test-status muted">${esc(tx("fs.testHint", "不会写入正式对话或唤醒 Collie"))}</span>`;
    };

    const pairBanner = d.pairing?.active ? `
      <div class="int-pair-box" role="status">
        <span>${esc(tx("fs.pairingWait", "等待私信配对中（剩余约 {sec} 秒）：请用飞书给机器人发任意一条私信，系统将自动锁定你的 OpenID。", { sec: Math.max(1, d.pairing.remaining_sec || 120) }))}</span>
      <button type="button" class="btn ghost small" id="fs-pair-cancel">${esc(tx("common.cancel", "取消"))}</button>
      </div>` : "";

    const presets = d.onboardPresets || getFeishuOnboardPresets(item);
    const avatars = presets.avatars || FEISHU_ONBOARD_FALLBACK_PRESETS.avatars;
    const activeAvatar = avatars.find((a) => a.id === d.onboardAvatar) || avatars[0];
    const wizardRegion = isConfigured ? (d.swapRegion || d.region || "cn") : (d.region || "cn");
    const limits = (wizardRegion === "intl" ? presets.limits?.intl : presets.limits?.cn) || { name_min: 2, name_max: 32, desc_max: 120 };
    const safeAvatarSrc = (av) => {
      const src = String(av?.preview || av?.url || "");
      return /^(?:\/?avatars\/[a-z0-9_-]+\.png|https:\/\/lihuanyu0w0\.github\.io\/collie\/avatars\/[a-z0-9_-]+\.png)$/i.test(src) ? src : "";
    };
    const effectiveDisplayName = () => {
      const custom = String(d.onboardName || "").trim();
      if (custom) return custom;
      return presets.owner_name ? (presets.default_name || presets.fallback_name) : (presets.fallback_name || "我的边牧 · Collie");
    };
    const effectiveDisplayDesc = () => String(d.onboardDesc || "").trim() || presets.default_desc || FEISHU_ONBOARD_FALLBACK_PRESETS.default_desc;
    const isUsingAutoOwnerName = !String(d.onboardName || "").trim() && !presets.owner_name;

    const renderPersonaBox = () => {
      const avSrc = safeAvatarSrc(activeAvatar);
      const nameVal = String(d.onboardName || "");
      const descVal = String(d.onboardDesc ?? "");
      const nameLen = runeCount(nameVal.trim());
      const descLen = runeCount(descVal.trim());
      return `
        <div class="int-persona-box" aria-label="${esc(tx("fs.personaBoxAria", "飞书机器人默认人设"))}">
          <div class="int-persona-head">
            <div class="int-persona-preview">
              ${avSrc ? `<img class="int-persona-av" id="fs-ob-av-preview" src="${esc(avSrc)}" alt="${esc(activeAvatar?.label || tx("fs.avatarAlt", "边牧头像"))}" width="44" height="44">` : ""}
              <div class="int-persona-meta">
                <div class="int-persona-name-row">
                  <strong class="int-persona-name" id="fs-ob-name-preview">${esc(effectiveDisplayName())}</strong>
                  ${!presets.owner_name ? `<span class="int-persona-auto-tag" id="fs-ob-auto-tag"${isUsingAutoOwnerName ? "" : " hidden"}>${esc(tx("fs.scanAutoName", "扫码自动填入姓名"))}</span>` : ""}
                </div>
                <p class="int-persona-desc" id="fs-ob-desc-preview">${esc(effectiveDisplayDesc())}</p>
              </div>
            </div>
            <button type="button" class="btn ghost small int-persona-toggle" id="fs-ob-persona-toggle" aria-expanded="${d.onboardPersonaOpen ? "true" : "false"}" aria-controls="fs-ob-persona-edit">
              ${esc(d.onboardPersonaOpen ? tx("common.collapse", "收起") : tx("fs.tweak", "微调"))}
            </button>
          </div>

          <div class="int-avatar-bar">
            <fieldset class="int-avatar-picker">
              <legend class="sr-only">${esc(tx("fs.avatarLegend", "选择默认边牧头像配色"))}</legend>
              <div class="int-avatar-list">
                ${avatars.map((av) => {
                  const checked = av.id === activeAvatar?.id;
                  const src = safeAvatarSrc(av);
                  const shortLabel = String(av.label || av.id).replace(/领巾$/, "");
                  return `
                    <label class="int-avatar-opt${checked ? " is-selected" : ""}" style="--av-ring:${esc(av.color || "#1d4ed8")}">
                      <input type="radio" class="sr-only" name="fs_ob_avatar" value="${esc(av.id)}" ${checked ? "checked" : ""}>
                      <span class="int-avatar-thumb">
                        ${src ? `<img src="${esc(src)}" alt="" width="30" height="30">` : ""}
                        ${checked ? `<span class="int-avatar-check" aria-hidden="true"><svg viewBox="0 0 16 16"><path d="M3.5 8.5l3 3 6-6.5"/></svg></span>` : ""}
                      </span>
                      <span class="int-avatar-lbl">${esc(shortLabel)}</span>
                    </label>`;
                }).join("")}
              </div>
            </fieldset>
            <button type="button" class="btn ghost small int-avatar-rand" id="fs-ob-avatar-rand" title="${esc(tx("fs.avatarRandTitle", "随机换一款领巾配色"))}">
                  <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M16 3h5v5M4 20L21 3M21 16v5h-5M15 15l6 6M4 4l5 5"/></svg>
                  <span>${esc(tx("fs.avatarRand", "随机"))}</span>
            </button>
          </div>

          ${d.onboardPersonaOpen ? `
            <div class="int-persona-edit" id="fs-ob-persona-edit">
              <div class="int-field">
                <div class="int-field-head">
                  <label class="int-field-label" for="fs-ob-name">${esc(tx("fs.botNameLabel", "机器人名字"))}</label>
                  <span class="int-char-cnt tnum${nameLen > limits.name_max ? " is-over" : ""}" id="fs-ob-name-cnt">${nameLen || runeCount(effectiveDisplayName())} / ${limits.name_max}</span>
                </div>
                <input id="fs-ob-name" name="feishu_bot_name" type="text" value="${esc(nameVal)}" maxlength="${limits.name_max}" placeholder="${esc(tx("fs.botNamePh", "{fallback}（留空则扫码自动填入你的飞书名）", { fallback: presets.fallback_name || tx("fs.defaultName", "我的边牧 · Collie") }))}" aria-describedby="fs-ob-name-help${d.onboardNameErr ? " fs-ob-name-err" : ""}" ${d.onboardNameErr ? `aria-invalid="true"` : ""} autocomplete="off">
                ${d.onboardNameErr ? `<p class="int-field-err" id="fs-ob-name-err" role="alert">${esc(d.onboardNameErr)}</p>` : ""}
                <p class="int-field-help" id="fs-ob-name-help">${tx("fs.botNameHelpHtml", "默认按 <code>{tpl}</code> 随扫码账号自动命名，拿不到姓名时兜底「{fallback}」。", { tpl: esc(presets.name_template || "{user}的边牧 · Collie"), fallback: esc(presets.fallback_name || tx("fs.defaultName", "我的边牧 · Collie")) })}</p>
              </div>
              <div class="int-field">
                <div class="int-field-head">
                  <label class="int-field-label" for="fs-ob-desc">${esc(tx("fs.botDescLabel", "机器人签名 / 简介"))}</label>
                  <span class="int-char-cnt tnum${descLen > limits.desc_max ? " is-over" : ""}" id="fs-ob-desc-cnt">${descLen} / ${limits.desc_max}</span>
                </div>
                <textarea id="fs-ob-desc" name="feishu_bot_desc" rows="2" maxlength="${limits.desc_max}" placeholder="${esc(presets.default_desc)}" aria-describedby="fs-ob-desc-help${d.onboardDescErr ? " fs-ob-desc-err" : ""}" ${d.onboardDescErr ? `aria-invalid="true"` : ""}>${esc(descVal)}</textarea>
                ${d.onboardDescErr ? `<p class="int-field-err" id="fs-ob-desc-err" role="alert">${esc(d.onboardDescErr)}</p>` : ""}
                <div class="int-persona-edit-foot">
                  <p class="int-field-help" id="fs-ob-desc-help">${esc(wizardRegion === "intl" ? tx("fs.botDescHelpIntl", "默认附带 Collie 主页链接，海外 Lark 上限 240 字。") : tx("fs.botDescHelpCn", "默认附带 Collie 主页链接，国内飞书上限 120 字。"))}</p>
                  <button type="button" class="btn ghost small" id="fs-ob-persona-reset">${esc(tx("common.resetDefault", "恢复默认"))}</button>
                </div>
              </div>
            </div>` : ""}
        </div>`;
    };

    const renderOnboardWaiting = () => {
      if (!isObWaiting) return "";
      const safeHref = /^https:\/\//i.test(ob.url || "") ? ob.url : "";
      const safeQR = /^(data:image\/(?:png|svg\+xml);base64,|demo-qr\.png)/i.test(ob.qr_data_url || "") ? ob.qr_data_url : "";
      const isExisting = ob.mode === "existing";
      const waitAv = avatars.find((a) => a.id === (ob.avatar || d.onboardAvatar)) || activeAvatar;
      const waitAvSrc = safeAvatarSrc(waitAv);
      const waitName = (ob.name && ob.name !== presets.name_template) ? ob.name : effectiveDisplayName();
      const targetHint = isExisting
        ? (ob.client_id ? tx("fs.obHintExistingWithIdHtml", "确认页已自动定位应用 <code>{id}</code>，点确认即可一键补齐最小 IM 权限与事件/卡片双长连接。", { id: esc(ob.client_id) }) : esc(tx("fs.obHintExisting", "在确认页选择你的已有飞书应用并确认，将自动补齐最小 IM 权限与事件/卡片双长连接。")))
          : esc(tx("fs.obHintCreate", "用飞书 App 扫码或在浏览器打开确认页，点「创建」即可自动带入默认边牧头像、人设、双长连接与白名单。"));
        const statusText = ob.state === "domain_switched"
          ? (ob.region === "intl"
            ? tx("fs.obWaitIntl", "检测到海外 Lark 账号，已自动切至 Lark 域等待确认（剩余 ")
            : tx("fs.obWaitCn", "检测到国内飞书账号，已自动切至飞书域等待确认（剩余 "))
          : (isExisting ? tx("fs.obWaitExisting", "等待你在飞书中确认补齐（剩余 ") : tx("fs.obWaitCreate", "等待你在飞书中确认创建（剩余 "));
      return `
        <div class="int-onboard-wait">
          ${!isExisting && waitAvSrc ? `
            <div class="int-onboard-persona-pill">
              <img src="${esc(waitAvSrc)}" alt="" width="24" height="24">
              <span>${tx("fs.obPersonaAttachedHtml", "已附带默认人设：<strong>{name}</strong>（{av}）", { name: esc(waitName), av: esc(waitAv?.label || "") })}</span>
            </div>` : ""}
          <div class="int-onboard-qr-row">
            ${safeQR ? `<div class="int-qr-frame"><img src="${esc(safeQR)}" alt="${esc(tx("fs.obQrAlt", "飞书一键确认二维码"))}" width="144" height="144"></div>` : ""}
            <div class="int-onboard-actions">
              <p class="int-onboard-guide">${targetHint}</p>
              <div class="int-onboard-btns">
                ${safeHref ? `<a class="btn primary int-ob-open" href="${esc(safeHref)}" target="_blank" rel="noopener noreferrer">${esc(tx("fs.obOpenBrowser", "在浏览器打开确认页 ↗"))}</a>` : ""}
                ${safeHref ? `
                  <span class="int-copy-wrap">
                    <button type="button" class="btn int-copy-btn" command="--copy" commandfor="fs-ob-url-src">${esc(tx("fs.obCopyUrl", "复制确认链接"))}</button>
                    <span class="int-copy-tip" role="status"></span>
                  </span>
                  <span id="fs-ob-url-src" class="sr-only">${esc(safeHref)}</span>` : ""}
              </div>
              ${ob.user_code ? `<p class="int-onboard-code">${tx("fs.obCodeHtml", "确认码：<code>{code}</code>", { code: esc(ob.user_code) })}</p>` : ""}
            </div>
          </div>
          <div class="int-onboard-status${ob.state === "domain_switched" ? " is-switched" : ""}" role="status">
            <span class="int-spinner" aria-hidden="true"></span>
            <span class="int-onboard-status-txt">${statusText}<span id="fs-ob-countdown" class="tnum">${esc(formatOnboardRemaining(onboardRemainingSec(d)))}</span>）…</span>
            <button type="button" class="btn ghost small" id="fs-ob-cancel-btn">${esc(tx("common.cancel", "取消"))}</button>
          </div>
        </div>`;
    };

    const renderOnboardTerminal = () => {
      if (!isObTerminalErr) return "";
      const fallbackMsg = ob.state === "denied"
        ? tx("fs.obCancelled", "你已取消本次飞书授权确认，可随时重新发起。")
          : ob.state === "expired"
            ? tx("fs.obExpired", "确认二维码已过期，请重新生成。")
            : tx("fs.obFailed", "一键开通未完成，请重试或改用手动填写。");
      return `
        <div class="int-onboard-err" role="status">
          <span class="sdot error" aria-hidden="true"></span>
          <span class="int-onboard-err-txt">${esc(ob.error || fallbackMsg)}</span>
          <button type="button" class="btn ghost small" id="fs-ob-retry-btn">${esc(tx("fs.obRegen", "重新生成"))}</button>
        </div>`;
    };

    const credentialsFieldsHTML = (includeRegion = true) => `
      ${includeRegion ? `
        <div class="int-field">
          <span class="int-field-label">${esc(tx("fs.regionLabel", "平台区域"))}</span>
        <div class="seg" role="group" aria-label="${esc(tx("fs.regionLabel", "平台区域"))}">
          <button type="button" class="${d.region === "cn" ? "on" : ""}" data-fs-region="cn">${esc(tx("fs.regionCn", "国内飞书"))}</button>
          <button type="button" class="${d.region === "intl" ? "on" : ""}" data-fs-region="intl">${esc(tx("fs.regionIntl", "海外 Lark"))}</button>
          </div>
        </div>` : ""}
      <div class="int-field">
        <label class="int-field-label" for="fs-app-id">App ID</label>
        <input id="fs-app-id" value="${esc(d.app_id)}" placeholder="cli_xxxxxxxxxxxx" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false">
      </div>
      <div class="int-field">
        <label class="int-field-label" for="fs-app-secret">App Secret <span class="opt">${esc(d.secret_set ? tx("fs.secretSaved", "已安全保存在本机") : tx("common.required", "必填"))}</span></label>
        <input id="fs-app-secret" type="password" value="${esc(d.app_secret)}" placeholder="${esc(d.secret_set ? tx("fs.secretPhSaved", "已保存在本机 secrets.json（留空则保持不变）") : tx("fs.secretPhNew", "粘贴应用的 App Secret"))}" autocomplete="new-password">
        <p class="int-field-help">${tx("fs.secretHelpHtml", "凭据以 <code>0600</code> 权限单独落盘，界面、接口与日志永不回显明文。")}</p>
      </div>`;

    const allowlistFieldsHTML = `
      <div class="int-field">
        <label class="int-field-label" for="fs-openid">${esc(tx("fs.openIdLabel", "允许对话的本人 OpenID"))} <span class="opt">${esc(tx("fs.strongRec", "强烈建议"))}</span></label>
        <div class="int-input-row has-multi">
          <input id="fs-openid" value="${esc(d.allow_open_id)}" placeholder="${esc(tx("fs.openIdPh", "ou_xxxxxxxxxxxx，多个逗号隔开"))}" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false">
          <button type="button" class="btn small" id="fs-detect-id" title="${esc(tx("fs.detectIdTitle", "从本机 lark-cli 读取当前登录账号"))}">${esc(tx("fs.detectIdBtn", "自动填入"))}</button>
          <button type="button" class="btn small" id="fs-pair-btn" ${d.pairing?.active ? "disabled" : ""} title="${esc(tx("fs.pairBtnTitle", "给机器人发一条私信自动抓拍锁定"))}">${esc(tx("fs.pairBtn", "私信配对"))}</button>
        </div>
        ${pairBanner}
        <p class="int-field-help">${esc(tx("fs.openIdHelp", "仅白名单账号可唤醒 Collie 与点击卡片拍板按钮，防止他人借机器人操作你的电脑。"))}</p>
      </div>
      <div class="int-field">
        <label class="int-field-label" for="fs-feedback-chats">${esc(tx("fs.feedbackLabel", "只读反馈监听群 Chat ID"))} <span class="opt">${esc(tx("common.optional", "可选"))}</span></label>
        <textarea id="fs-feedback-chats" name="feedback_chat_ids" rows="2" placeholder="${esc(tx("fs.feedbackPh", "oc_xxxxxxxxxxxx，多个逗号或换行隔开"))}" aria-describedby="fs-feedback-help" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false">${esc(d.feedback_chat_ids)}</textarea>
        <p class="int-field-help" id="fs-feedback-help">${esc(tx("fs.feedbackHelp", "仅在群内 @Collie 时以只读建议送入主会话，不响应普通闲聊、不授予执行权限。"))}</p>
      </div>
      <div class="int-toggle-row">
        <div class="tl">
          <b>${esc(tx("fs.mentionOnlyTitle", "群聊中仅响应 @Collie"))}</b>
          <small>${tx("fs.mentionOnlyDescHtml", "私信默认直接回复；拉进群后只有 @机器人 才会触发。在群里直接 @机器人 且未引用消息时，若已开通可选权限 <code>im:message.group_msg</code> 会自动附带最近群聊上下文（未开通则自动降级）。")}</small>
        </div>
        <button type="button" class="switch" id="fs-mention-sw" role="switch" aria-checked="${d.group_mention_only ? "true" : "false"}" aria-label="${esc(tx("fs.mentionOnlyTitle", "群聊中仅响应 @Collie"))}"></button>
      </div>
      <div class="int-toggle-row">
        <div class="tl">
          <b>${esc(tx("fs.instantSyncTitle", "飞书对话立即同步卡片"))}</b>
          <small>${esc(tx("fs.instantSyncDesc", "从飞书发出的消息会立刻回传交互卡片，不受「网页在线静默」限制。"))}</small>
        </div>
        <button type="button" class="switch" id="fs-sync-sw" role="switch" aria-checked="${d.instant_chat_sync ? "true" : "false"}" aria-label="${esc(tx("fs.instantSyncTitle", "飞书对话立即同步卡片"))}"></button>
      </div>`;

    const isSwapObActive = isConfigured && d.onboardSource === "swap";
    const isRepairObActive = isConfigured && d.onboardSource === "repair";
    const renderOnboardWizard = (isSwap = false) => {
      const showWait = isObWaiting && (!isSwap || isSwapObActive);
      const showTerm = isObTerminalErr && (!isSwap || isSwapObActive);
      const regAttr = isSwap ? "data-fs-swap-region" : "data-fs-region";
      const curReg = isSwap ? wizardRegion : d.region;
      return `
        <section class="int-onboard-card${isSwap ? " int-swap-card" : ""}" ${isSwap ? `id="fs-swap-panel" ` : ""}aria-label="${esc(isSwap ? tx("fs.swapAria", "更换飞书机器人向导") : tx("fs.obAria", "飞书一键开通向导"))}">
          <div class="int-onboard-head">
            <div class="int-onboard-title-row">
              <span class="int-onboard-title">${esc(isSwap ? tx("fs.swapTitle", "更换飞书机器人") : tx("fs.obTitle", "一键接入飞书机器人"))}</span>
              <span class="int-onboard-badge">${esc(isSwap ? tx("fs.swapBadge", "无缝换绑") : tx("common.recommended", "推荐"))}</span>
            </div>
            <p class="int-onboard-desc">${esc(isSwap
              ? tx("fs.swapDesc", "新机器人扫码确认后才原子替换凭据并重载长连接，自动保留原有安全白名单与只读监听群；中途取消不影响当前机器人。")
              : tx("fs.obDesc", "扫码或在浏览器确认，自动完成创建或绑定应用、开启机器人、配置最小消息权限、启用事件与卡片双长连接，并自动锁定你的安全白名单。"))}</p>
          </div>

          ${showWait ? renderOnboardWaiting() : `
            <div class="int-onboard-opts">
              <div class="int-onboard-row">
                <div class="int-field">
                  <span class="int-field-label">${esc(tx("fs.regionLabel", "平台区域"))}</span>
                  <div class="seg" role="group" aria-label="${esc(tx("fs.regionLabel", "平台区域"))}">
                    <button type="button" class="${curReg === "cn" ? "on" : ""}" ${regAttr}="cn">${esc(tx("fs.regionCn", "国内飞书"))}</button>
                    <button type="button" class="${curReg === "intl" ? "on" : ""}" ${regAttr}="intl">${esc(tx("fs.regionIntl", "海外 Lark"))}</button>
                  </div>
                </div>
                <div class="int-field">
                  <span class="int-field-label">${esc(isSwap ? tx("fs.swapModeLabel", "换绑方式") : tx("fs.obModeLabel", "开通方式"))}</span>
                  <div class="seg" role="group" aria-label="${esc(isSwap ? tx("fs.swapModeAria", "飞书换绑方式") : tx("fs.obModeAria", "飞书开通方式"))}">
                    <button type="button" class="${d.onboardMode === "create" ? "on" : ""}" data-fs-ob-mode="create">${esc(tx("fs.modeCreate", "新建应用"))}</button>
                    <button type="button" class="${d.onboardMode === "existing" ? "on" : ""}" data-fs-ob-mode="existing">${esc(tx("fs.modeExisting", "绑定已有应用"))}</button>
                  </div>
                </div>
              </div>
              ${d.onboardMode === "existing" ? `
                <div class="int-field">
                  <label class="int-field-label" for="fs-ob-client-id">${esc(tx("fs.existingIdLabel", "已有应用 App ID"))} <span class="opt">${esc(tx("common.optional", "可选"))}</span></label>
                  <input id="fs-ob-client-id" value="${esc(d.onboardClientId)}" placeholder="${esc(tx("fs.existingIdPh", "留空可在飞书确认页直接选择已有应用，或填入 cli_…"))}" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false">
                </div>` : renderPersonaBox()}
              <div class="int-onboard-cta">
                <button type="button" class="btn primary" id="fs-ob-start-btn" ${d.onboardStarting || (isSwap && isRepairObActive && isObWaiting) ? "disabled" : ""}>
                  ${esc(d.onboardStarting ? tx("fs.obGenCode", "正在生成确认码…") : (isSwap
                    ? (d.onboardMode === "existing" ? tx("fs.swapGoExisting", "扫码绑定并替换") : tx("fs.swapGoCreate", "扫码新建并替换"))
                    : (d.onboardMode === "existing" ? tx("fs.obGoExisting", "一键绑定并补齐权限") : tx("fs.obGoCreate", "一键开通飞书"))))}
                </button>
                <span class="int-onboard-hint">${esc(isSwap ? tx("fs.swapHint", "确认前原机器人持续在线 · 自动保留白名单与监听群") : tx("fs.obHint", "零公网地址 · 自动配好双长连接与白名单"))}</span>
              </div>
              ${showTerm ? renderOnboardTerminal() : ""}
            </div>`}
        </section>`;
    };

    if (!isConfigured) {
      $("#int-modal-body").innerHTML = `
        ${st === "error" && d.health?.last_error ? `
          <div class="int-modal-alert" role="alert">
            <span class="sdot error" aria-hidden="true"></span>
            <div><strong>${esc(tx("fs.connErrPrefix", "连接异常："))}</strong>${esc(d.health.last_error)}</div>
          </div>` : ""}

        ${renderOnboardWizard(false)}

        <details class="int-manual-fold" id="fs-manual-fold" ${d.manualOpen ? "open" : ""}>
          <summary>
            <span class="int-manual-title">${esc(tx("fs.manualTitle", "手动填写 App ID / App Secret"))}</span>
            <span class="int-manual-hint">${esc(tx("fs.manualHint", "已有凭据或受限租户兜底"))}</span>
          </summary>
          <div class="int-manual-body">
            <div class="int-sec">
              ${credentialsFieldsHTML(false)}
            </div>
            <div class="int-sec">
              <div class="int-sec-title">${esc(tx("fs.secSecurity", "安全白名单与对话方式"))}</div>
              ${allowlistFieldsHTML}
            </div>
            <div class="int-sec">
              <div class="int-sec-title">${esc(tx("fs.secTest", "连通自检"))}</div>
              <div class="int-test-box">
                <div class="int-test-head">
                  <button type="button" class="btn" id="fs-test-btn" ${d.testState === "testing" ? "disabled" : ""}>${esc(tx("fs.testBtn", "测试连通 · 发验证卡片"))}</button>
                  ${testRow()}
                </div>
              </div>
            </div>
          </div>
        </details>
      `;
    } else {
      $("#int-modal-body").innerHTML = `
        ${st === "error" && d.health?.last_error ? `
          <div class="int-modal-alert" role="alert">
            <span class="sdot error" aria-hidden="true"></span>
            <div><strong>${esc(tx("fs.connErrPrefix", "连接异常："))}</strong>${esc(d.health.last_error)}</div>
          </div>` : ""}

        ${d.onboardDoneMsg ? `
          <div class="int-onboard-done" role="status">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>
            <div>
              <strong>${esc(d.onboardDoneTitle || tx("fs.doneDefault", "已完成飞书接入"))}</strong>
              <p>${esc(d.onboardDoneMsg)}</p>
            </div>
          </div>` : ""}

        <section class="int-sec">
          <div class="int-sec-head">
            <h3 class="int-sec-title">${esc(tx("fs.secCreds", "应用凭据（主动出站长连接，无需公网地址）"))}</h3>
            <button type="button" class="btn ghost small int-swap-btn" id="fs-swap-toggle-btn" aria-expanded="${d.swapOpen ? "true" : "false"}" aria-controls="fs-swap-panel" ${d.saving ? "disabled" : ""}>
              ${esc(d.swapOpen ? tx("common.collapse", "收起") : tx("fs.swapBtn", "更换机器人"))}
            </button>
          </div>
          ${d.swapOpen ? renderOnboardWizard(true) : ""}
          ${credentialsFieldsHTML(true)}
        </section>

        <section class="int-sec">
          <h3 class="int-sec-title">${esc(tx("fs.secSecurity", "安全白名单与对话方式"))}</h3>
          ${allowlistFieldsHTML}
        </section>

        <section class="int-sec">
          <h3 class="int-sec-title">${esc(tx("fs.secTestRepair", "连通自检与一键补齐"))}</h3>
          <div class="int-test-box">
            <div class="int-test-head">
              <button type="button" class="btn" id="fs-test-btn" ${d.testState === "testing" ? "disabled" : ""}>${esc(tx("fs.testBtn", "测试连通 · 发验证卡片"))}</button>
              <button type="button" class="btn" id="fs-ob-repair-btn" ${d.onboardStarting || isObWaiting ? "disabled" : ""} title="${esc(tx("fs.repairTitle", "带当前 App ID 唤起飞书确认页，一键补齐最小 IM 权限与事件/卡片双长连接"))}">
              ${esc(d.onboardStarting && isRepairObActive ? tx("fs.obGenCodeShort", "生成确认码…") : tx("fs.repairBtn", "一键补齐权限/回调"))}
              </button>
            </div>
            ${testRow()}
            ${isRepairObActive && (isObWaiting || isObTerminalErr) ? `<div class="int-onboard-inline" id="fs-ob-inline">${isObWaiting ? renderOnboardWaiting() : renderOnboardTerminal()}</div>` : ""}
          </div>
        </section>
      `;
    }

    if (bodyEl && keepScroll > 0) bodyEl.scrollTop = keepScroll;

    const renderFeishuFoot = () => {
      const showSave = isConfigured || d.manualOpen || !!d.app_id.trim() || !!d.app_secret.trim();
      $("#int-modal-foot").innerHTML = `
        ${isConfigured ? `<button type="button" class="btn ghost small" id="fs-reset-btn" ${d.saving ? "disabled" : ""}>${esc(tx("fs.resetConfig", "清空配置"))}</button>` : ""}
        <div class="int-sheet-foot-right">
          <button type="button" class="btn" id="fs-cancel-btn">${esc(showSave ? tx("common.cancel", "取消") : tx("common.close", "关闭"))}</button>
          ${showSave ? `<button type="button" class="btn primary" id="fs-save-btn" ${d.saving ? "disabled" : ""}>${esc(d.saving ? tx("common.saving", "保存中…") : tx("fs.saveApply", "保存并应用"))}</button>` : ""}
        </div>
      `;
      $("#fs-reset-btn")?.addEventListener("click", handleReset);
      $("#fs-cancel-btn")?.addEventListener("click", () => closeIntModal("cancel"));
      $("#fs-save-btn")?.addEventListener("click", handleSave);
    };

    const splitIDList = (raw) => String(raw || "").split(/[\s,，;；]+/).map((s) => s.trim()).filter(Boolean);
    const draftConfigPayload = () => ({
      region: d.region,
      app_id: d.app_id.trim(),
      allow_open_id: d.allow_open_id.trim(),
      feedback_chat_ids: splitIDList(d.feedback_chat_ids),
      group_mention_only: d.group_mention_only,
      instant_chat_sync: d.instant_chat_sync,
    });
    const draftSecretsPayload = () => {
      const s = {};
      if (d.app_id.trim()) s.app_id = d.app_id.trim();
      if (d.app_secret.trim()) s.app_secret = d.app_secret.trim();
      return s;
    };

    const validatePersona = (focusInvalid = false) => {
      const nameTrim = String(d.onboardName || "").trim();
      const descTrim = String(d.onboardDesc || "").trim();
      let nameErr = "";
      let descErr = "";
      if (nameTrim) {
        const n = runeCount(nameTrim);
        if (n < limits.name_min) nameErr = tx("fs.nameTooShort", "机器人名字至少需要 {n} 个字符", { n: limits.name_min });
      else if (n > limits.name_max) nameErr = tx("fs.nameTooLong", "机器人名字不能超过 {n} 个字符", { n: limits.name_max });
      }
      if (descTrim && runeCount(descTrim) > limits.desc_max) {
        descErr = tx("fs.descTooLong", "机器人简介不能超过 {n} 个字符", { n: limits.desc_max });
      }
      d.onboardNameErr = nameErr;
      d.onboardDescErr = descErr;
      if (nameErr || descErr) {
        d.onboardPersonaOpen = true;
        renderIntModal(item);
        if (focusInvalid) {
          (nameErr ? $("#fs-ob-name") : $("#fs-ob-desc"))?.focus();
        }
        return false;
      }
      return true;
    };

    const startOnboardFlow = async (mode, clientID, source = isConfigured ? "swap" : "onboard") => {
      if (mode === "create" && !validatePersona(true)) return;
      d.onboardSource = source;
      d.onboardStarting = true;
      d.onboardDoneMsg = "";
      d.onboardDoneTitle = "";
      d.manualOpen = false;
      renderIntModal(item);
      try {
        const targetRegion = source === "swap" ? (d.swapRegion || d.region || "cn") : (d.region || "cn");
        const payload = { region: targetRegion, mode, client_id: clientID || "" };
        if (mode === "create") {
          const trimmedName = String(d.onboardName || "").trim();
          const trimmedDesc = String(d.onboardDesc || "").trim();
          if (trimmedName) payload.name = trimmedName;
          if (trimmedDesc) payload.desc = trimmedDesc;
          if (d.onboardAvatar) payload.avatar = d.onboardAvatar;
        }
        const res = await api("/api/super/integrations/feishu/onboard", { body: payload });
        if (!intModal?.open || intModalKind !== "feishu" || intModalDraft !== d) return;
        d.onboardStarting = false;
        d.onboard = res;
        d.onboardDeadlineMs = Date.now() + Math.max(0, Number(res.remaining_sec ?? res.expire_in) || 600) * 1000;
        renderIntModal(item);
        startOnboardPoll(item);
        if (source === "repair") {
          $("#fs-ob-inline")?.scrollIntoView({ block: "nearest", behavior: "smooth" });
        } else if (source === "swap") {
          $("#fs-swap-panel")?.scrollIntoView({ block: "nearest", behavior: "smooth" });
        }
      } catch (err) {
        if (!intModal?.open || intModalKind !== "feishu" || intModalDraft !== d) return;
        d.onboardStarting = false;
        d.onboard = { state: "error", mode, client_id: clientID || "", error: err.message || tx("fs.obStartErr", "发起飞书一键开通失败") };
        d.onboardDeadlineMs = 0;
        renderIntModal(item);
      }
    };

    const cancelActiveOnboard = async () => {
      stopOnboardTimers();
      try {
        await api("/api/super/integrations/feishu/onboard", { method: "DELETE" });
      } catch {}
      if (!intModal?.open || intModalKind !== "feishu" || intModalDraft !== d) return;
      d.onboard = null;
      d.onboardDeadlineMs = 0;
      d.onboardSource = "";
    };

    $("#fs-swap-toggle-btn")?.addEventListener("click", async () => {
      if (d.swapOpen) {
        if (d.onboardSource === "swap" && isObWaiting) {
          await cancelActiveOnboard();
          if (!intModal?.open || intModalKind !== "feishu" || intModalDraft !== d) return;
        } else if (d.onboardSource === "swap" && isObTerminalErr) {
          d.onboard = null;
          d.onboardSource = "";
        }
        d.swapOpen = false;
        renderIntModal(item);
      } else {
        d.swapOpen = true;
        d.swapRegion = d.region || "cn";
        d.onboardDoneMsg = "";
        d.onboardDoneTitle = "";
        d.onboardNameErr = "";
        d.onboardDescErr = "";
        renderIntModal(item);
      }
    });

    intModal.querySelectorAll("[data-fs-region]").forEach((b) => {
      b.addEventListener("click", () => {
        if ($("#fs-manual-fold")) d.manualOpen = !!$("#fs-manual-fold").open;
        d.region = b.dataset.fsRegion;
        d.onboardNameErr = "";
        d.onboardDescErr = "";
        renderIntModal(item);
      });
    });
    intModal.querySelectorAll("[data-fs-swap-region]").forEach((b) => {
      b.addEventListener("click", () => {
        d.swapRegion = b.dataset.fsSwapRegion;
        d.onboardNameErr = "";
        d.onboardDescErr = "";
        renderIntModal(item);
      });
    });
    intModal.querySelectorAll("[data-fs-ob-mode]").forEach((b) => {
      b.addEventListener("click", () => {
        if ($("#fs-manual-fold")) d.manualOpen = !!$("#fs-manual-fold").open;
        d.onboardMode = b.dataset.fsObMode;
        if (isObTerminalErr) d.onboard = null;
        renderIntModal(item);
      });
    });
    $("#fs-ob-persona-toggle")?.addEventListener("click", () => {
      d.onboardPersonaOpen = !d.onboardPersonaOpen;
      renderIntModal(item);
      if (d.onboardPersonaOpen) { try { $("#fs-ob-name")?.focus?.({ preventScroll: true }); } catch {} }
    });
    intModal.querySelectorAll('input[name="fs_ob_avatar"]').forEach((inp) => {
      inp.addEventListener("change", () => {
        if (!inp.checked) return;
        d.onboardAvatar = inp.value;
        renderIntModal(item);
      });
    });
    $("#fs-ob-avatar-rand")?.addEventListener("click", () => {
      const others = avatars.filter((a) => a.id !== d.onboardAvatar);
      const pool = others.length ? others : avatars;
      const pick = pool[Math.floor(Math.random() * pool.length)];
      if (pick) {
        d.onboardAvatar = pick.id;
        renderIntModal(item);
      }
    });
    $("#fs-ob-name")?.addEventListener("input", (ev) => {
      d.onboardName = ev.target.value;
      const preview = $("#fs-ob-name-preview");
      if (preview) preview.textContent = effectiveDisplayName();
      const autoTag = $("#fs-ob-auto-tag");
      if (autoTag) autoTag.hidden = !!d.onboardName.trim();
      const cnt = $("#fs-ob-name-cnt");
      const n = runeCount(d.onboardName.trim());
      if (cnt) {
        cnt.textContent = `${n || runeCount(effectiveDisplayName())} / ${limits.name_max}`;
        cnt.classList.toggle("is-over", n > limits.name_max);
      }
      if (d.onboardNameErr && (!n || (n >= limits.name_min && n <= limits.name_max))) {
        d.onboardNameErr = "";
        ev.target.removeAttribute("aria-invalid");
        $("#fs-ob-name-err")?.remove();
      }
    });
    $("#fs-ob-name")?.addEventListener("blur", () => {
      const n = runeCount(String(d.onboardName || "").trim());
      const prevErr = d.onboardNameErr;
      d.onboardNameErr = n > 0 && n < limits.name_min
        ? tx("fs.nameTooShort", "机器人名字至少需要 {n} 个字符", { n: limits.name_min })
              : n > limits.name_max
                ? tx("fs.nameTooLong", "机器人名字不能超过 {n} 个字符", { n: limits.name_max })
          : "";
      if (d.onboardNameErr !== prevErr) renderIntModal(item);
    });
    $("#fs-ob-desc")?.addEventListener("input", (ev) => {
      d.onboardDesc = ev.target.value;
      const preview = $("#fs-ob-desc-preview");
      if (preview) preview.textContent = effectiveDisplayDesc();
      const cnt = $("#fs-ob-desc-cnt");
      const n = runeCount(d.onboardDesc.trim());
      if (cnt) {
        cnt.textContent = `${n} / ${limits.desc_max}`;
        cnt.classList.toggle("is-over", n > limits.desc_max);
      }
      if (d.onboardDescErr && n <= limits.desc_max) {
        d.onboardDescErr = "";
        ev.target.removeAttribute("aria-invalid");
        $("#fs-ob-desc-err")?.remove();
      }
    });
    $("#fs-ob-desc")?.addEventListener("blur", () => {
      const n = runeCount(String(d.onboardDesc || "").trim());
      const prevErr = d.onboardDescErr;
      d.onboardDescErr = n > limits.desc_max ? tx("fs.descTooLong", "机器人简介不能超过 {n} 个字符", { n: limits.desc_max }) : "";
      if (d.onboardDescErr !== prevErr) renderIntModal(item);
    });
    $("#fs-ob-persona-reset")?.addEventListener("click", () => {
      d.onboardName = presets.owner_name ? presets.default_name : "";
      d.onboardDesc = presets.default_desc || FEISHU_ONBOARD_FALLBACK_PRESETS.default_desc;
      d.onboardAvatar = presets.default_avatar || "cobalt";
      d.onboardNameErr = "";
      d.onboardDescErr = "";
      renderIntModal(item);
    });
    $("#fs-ob-client-id")?.addEventListener("input", (ev) => { d.onboardClientId = ev.target.value; });
    $("#fs-ob-start-btn")?.addEventListener("click", () => {
      const cid = d.onboardMode === "existing" ? d.onboardClientId.trim() : "";
      startOnboardFlow(d.onboardMode, cid, isConfigured ? "swap" : "onboard");
    });
    $("#fs-ob-repair-btn")?.addEventListener("click", () => {
      d.swapOpen = false;
      startOnboardFlow("existing", d.app_id.trim(), "repair");
    });
    $("#fs-ob-retry-btn")?.addEventListener("click", () => {
      const src = isConfigured ? (d.onboardSource || (d.swapOpen ? "swap" : "repair")) : "onboard";
      const mode = src === "repair" ? "existing" : (d.onboard?.mode || d.onboardMode || "create");
      const cid = src === "repair" ? d.app_id.trim() : (mode === "existing" ? (d.onboard?.client_id || d.onboardClientId.trim()) : "");
      startOnboardFlow(mode, cid, src);
    });
    $("#fs-ob-cancel-btn")?.addEventListener("click", async () => {
      await cancelActiveOnboard();
      if (!intModal?.open || intModalKind !== "feishu" || intModalDraft !== d) return;
      renderIntModal(item);
    });
    $("#fs-manual-fold")?.addEventListener("toggle", (ev) => {
      d.manualOpen = !!ev.target.open;
      if (!isConfigured) renderFeishuFoot();
    });

    $("#fs-app-id")?.addEventListener("input", (ev) => { d.app_id = ev.target.value; });
    $("#fs-app-secret")?.addEventListener("input", (ev) => { d.app_secret = ev.target.value; });
    $("#fs-openid")?.addEventListener("input", (ev) => { d.allow_open_id = ev.target.value; });
    $("#fs-feedback-chats")?.addEventListener("input", (ev) => { d.feedback_chat_ids = ev.target.value; });
    $("#fs-mention-sw")?.addEventListener("click", () => { d.group_mention_only = !d.group_mention_only; renderIntModal(item); });
    $("#fs-sync-sw")?.addEventListener("click", () => { d.instant_chat_sync = !d.instant_chat_sync; renderIntModal(item); });

    $("#fs-detect-id")?.addEventListener("click", async () => {
      try {
        const res = await api("/api/super/integrations/feishu/probe");
        if (res.ready && res.open_id) {
          d.allow_open_id = res.open_id;
          const inp = $("#fs-openid");
          if (inp) inp.value = d.allow_open_id;
          toast(tx("fs.detectedToast", "已识别本机飞书账号{who}并填入", { who: res.who ? ` (${res.who})` : "" }));
        } else {
          toast(res.problem || tx("fs.detectNoneToast", "未检测到本机 lark-cli 登录账号，可使用「私信配对」"), "attn");
        }
      } catch (err) { toast(err.message, "attn"); }
    });

    $("#fs-pair-btn")?.addEventListener("click", async () => {
      try {
        const res = await api("/api/super/integrations/feishu/pair", { body: {} });
        d.pairing = { active: true, remaining_sec: 120 };
        renderIntModal(item);
        startPairPoll();
        toast(res.message || tx("fs.pairStartedToast", "已开启 2 分钟私信配对"));
      } catch (err) { toast(err.message, "attn"); }
    });
    $("#fs-pair-cancel")?.addEventListener("click", async () => {
      try {
        await api("/api/super/integrations/feishu/pair", { body: { cancel: true } });
        d.pairing = { active: false };
        clearInterval(intPairTimer);
        intPairTimer = null;
        renderIntModal(item);
      } catch (err) { toast(err.message, "attn"); }
    });

    $("#fs-test-btn")?.addEventListener("click", async () => {
      if (!d.app_id.trim() || (!d.secret_set && !d.app_secret.trim())) {
        d.testState = "err";
        d.testMsg = tx("fs.testNeedCreds", "请先填写 App ID 和 App Secret 再测试连通");
        renderIntModal(item);
        return;
      }
      d.testState = "testing";
      d.testMsg = "";
      renderIntModal(item);
      try {
        const res = await api("/api/super/integrations/feishu/test", {
          body: { config: draftConfigPayload(), secrets: draftSecretsPayload() },
        });
        if (!intModal.open || intModalKind !== "feishu") return;
        d.testState = res.ok ? "ok" : "err";
        d.testMsg = res.message || (res.ok ? tx("fs.testOk", "测试连通成功") : tx("fs.testFail", "测试失败"));
        renderIntModal(item);
      } catch (err) {
        if (!intModal.open || intModalKind !== "feishu") return;
        d.testState = "err";
        d.testMsg = err.message;
        renderIntModal(item);
      }
    });

    const handleReset = async () => {
      d.saving = true;
      renderIntModal(item);
      try {
        stopOnboardTimers();
        await api("/api/super/integrations/feishu/onboard", { method: "DELETE" }).catch(() => {});
        await api("/api/super/integrations/feishu", {
          body: {
            enabled: false,
            clear_secret: true,
            config: { region: "cn", app_id: "", allow_open_id: "", feedback_chat_ids: [], group_mention_only: true, instant_chat_sync: true },
          },
        });
        toast(tx("fs.clearedToast", "已清空飞书本地配置与凭据"));
        await closeIntModal("reset");
        if (view === "auto" && autoTab === "integrations") loadAuto();
      } catch (err) {
        d.saving = false;
        renderIntModal(item);
        toast(err.message, "attn");
      }
    };

    const handleSave = async () => {
      const hasCreds = !!d.app_id.trim() && (d.secret_set || !!d.app_secret.trim());
      d.saving = true;
      renderIntModal(item);
      try {
        await api("/api/super/integrations/feishu", {
          body: {
            enabled: hasCreds,
            config: draftConfigPayload(),
            secrets: draftSecretsPayload(),
          },
        });
        toast(hasCreds ? tx("fs.savedReloadToast", "飞书长连接配置已保存并热重载") : tx("fs.savedPendingToast", "配置已保存（补充凭据后自动启用）"));
        await closeIntModal("saved");
        if (view === "auto" && autoTab === "integrations") loadAuto();
      } catch (err) {
        d.saving = false;
        renderIntModal(item);
        toast(err.message, "attn");
      }
    };

    renderFeishuFoot();
  }

  function renderGitForgeIntModal(item) {
    const d = intModalDraft;
    const bodyEl = $("#int-modal-body");
    const keepScroll = intModal.open && bodyEl ? bodyEl.scrollTop : 0;
    const extra = d.extra || {};
    const isGitHub = !!(extra.supports_gh && extra.supports_pat);
    const isConfigured = !!(d.configured || d.secret_set || item?.configured || item?.secret_set);
    const st = intEffectiveState({ configured: isConfigured, enabled: d.enabled, health: d.health });
    const pr = d.termPR || "PR";

    $("#int-modal-icon").innerHTML = INT_ICONS[d.kind] || INT_ICONS.gitforge;
    $("#int-modal-title").textContent = item?.name || d.kind;
    $("#int-modal-sub").textContent = item?.subtitle ? locInt(item.subtitle) : tx("gf.sub", "代码托管主动追踪 · 零公网门槛");
    $("#int-modal-state").innerHTML = `<span class="sdot ${esc(st)}" aria-hidden="true"></span><span>${esc(INT_STATUS_TEXT[st] || st)}</span>`;

    const renderProbeBox = () => {
      if (d.probeState === "probing") {
        return `<div class="int-probe-box" role="status"><span class="int-spinner" aria-hidden="true"></span><span class="int-probe-body">${esc(tx("gf.probing", "正在探测本机登录态…"))}</span></div>`;
      }
      if (d.probeState === "ok" && d.probe?.ready) {
        const who = d.probe.user ? `<strong>@${esc(d.probe.user)}</strong>` : esc(tx("gf.loggedIn", "已登录"));
        const cliTag = extra.cli_label ? `（${esc(extra.cli_label)}）` : "";
        return `<div class="int-probe-box" role="status">
          <span class="sdot connected" aria-hidden="true"></span>
          <span class="int-probe-body">${tx("gf.probeOkHtml", "已检测到本机账号 {who}{cli}，自动复用登录态，Collie 自身不落盘明文令牌。", { who, cli: cliTag })}</span>
          <button type="button" class="btn ghost small" id="gf-reprobe-btn">${esc(tx("gf.reprobe", "重测"))}</button>
        </div>`;
      }
      if (d.probeState === "err") {
        return `<div class="int-probe-box" role="status">
          <span class="sdot error" aria-hidden="true"></span>
          <span class="int-probe-body">${esc(d.probe?.problem || tx("gf.probeNone", "未检测到本机登录态"))}</span>
          <button type="button" class="btn ghost small" id="gf-reprobe-btn">${esc(tx("common.retry", "重试"))}</button>
        </div>`;
      }
      return `<div class="int-probe-box">
        <span class="sdot unconfigured" aria-hidden="true"></span>
        <span class="int-probe-body">${esc(tx("gf.probeIdle", "点击检测本机 CLI 登录态，自动复用现有凭据。"))}</span>
          <button type="button" class="btn ghost small" id="gf-reprobe-btn">${esc(tx("gf.probeBtn", "检测"))}</button>
      </div>`;
    };

    const authSection = isGitHub ? `
      <section class="int-sec">
        <h3 class="int-sec-title">${esc(tx("gf.secAuth", "认证方式（主动条件轮询，无需公网地址）"))}</h3>
        <div class="int-field">
          <span class="int-field-label">${esc(tx("gf.tokenSrc", "令牌来源"))}</span>
          <div class="seg" role="group" aria-label="${esc(tx("gf.authAria", "GitHub 认证方式"))}">
            <button type="button" class="${d.auth_mode === "gh" ? "on" : ""}" data-gf-auth="gh">${esc(tx("gf.authGh", "复用本机 gh 登录"))}</button>
            <button type="button" class="${d.auth_mode === "pat" ? "on" : ""}" data-gf-auth="pat">${esc(tx("gf.authPat", "个人令牌（PAT）"))}</button>
          </div>
        </div>
        ${d.auth_mode === "gh" ? renderProbeBox() : `
          <div class="int-field">
            <label class="int-field-label" for="gf-pat">Fine-grained PAT <span class="opt">${esc(d.secret_set ? tx("fs.secretSaved", "已安全保存在本机") : tx("common.required", "必填"))}</span></label>
            <input id="gf-pat" type="password" value="${esc(d.pat)}" placeholder="${esc(d.secret_set ? tx("fs.secretPhSaved", "已保存在本机 secrets.json（留空则保持不变）") : tx("gf.patPhNew", "粘贴只读 Fine-grained PAT"))}" autocomplete="new-password">
            <p class="int-field-help">${tx("gf.patHelpHtml", "只需勾选 Notifications、Pull requests、Issues、Actions 只读权限，以 <code>0600</code> 权限单独落盘。")}</p>
          </div>`}
      </section>` : `
      <section class="int-sec">
        <h3 class="int-sec-title">${esc(tx("gf.secCli", "本机 CLI 连接（声明式插件加载，无需公网地址）"))}</h3>
        ${renderProbeBox()}
        ${extra.provider_path ? `<p class="int-field-help">${tx("gf.cliPathHtml", "插件声明位置：<code>{path}</code>", { path: esc(extra.provider_path) })}</p>` : ""}
      </section>`;

    const suggested = Array.isArray(d.probe?.repos)
      ? d.probe.repos.filter((r) => r && !d.repos.includes(r)).slice(0, 4)
      : [];

    const eventCheckboxes = pr === "MR" ? `
      <label class="int-check-item"><input type="checkbox" data-gf-ev="mr" ${d.events.mr !== false ? "checked" : ""}> ${esc(tx("gf.evMr", "指派给我的 MR 评审"))}</label>
      <label class="int-check-item"><input type="checkbox" data-gf-ev="mention" ${d.events.mention !== false ? "checked" : ""}> ${esc(tx("gf.evMention", "评论 @我"))}</label>
      <label class="int-check-item"><input type="checkbox" data-gf-ev="ci" ${d.events.ci !== false ? "checked" : ""}> ${esc(tx("gf.evCiMr", "流水线 / CI 失败"))}</label>
    ` : `
      <label class="int-check-item"><input type="checkbox" data-gf-ev="pr" ${d.events.pr !== false ? "checked" : ""}> ${esc(tx("gf.evPr", "PR 变更与评审"))}</label>
      <label class="int-check-item"><input type="checkbox" data-gf-ev="issue" ${d.events.issue !== false ? "checked" : ""}> ${esc(tx("gf.evIssue", "Issue 讨论"))}</label>
      <label class="int-check-item"><input type="checkbox" data-gf-ev="ci" ${d.events.ci !== false ? "checked" : ""}> ${esc(tx("gf.evCiPr", "CI 构建失败"))}</label>
    `;

    const testRow = () => {
      if (d.testState === "testing") {
        return `<span class="int-test-status" role="status"><span class="int-spinner" aria-hidden="true"></span><span>${esc(tx("gf.testing", "正在校验身份并试拉最近 3 条动态…"))}</span></span>`;
      }
      if (d.testState === "ok") {
        return `<span class="int-test-status ok" role="status"><svg viewBox="0 0 24 24" style="width:15px;height:15px" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg><span>${esc(d.testMsg)}</span></span>`;
      }
      if (d.testState === "err") {
        return `<span class="int-test-status err" role="status">${esc(d.testMsg)}</span>`;
      }
      return `<span class="int-test-status muted">${esc(tx("gf.testHint", "仅只读预览，不推进水位线、不写收件箱也不唤醒 Collie"))}</span>`;
    };

    const sampleHTML = d.samples !== null ? `
      <div class="int-preview-shell" id="gf-preview">
        <div class="int-preview-cap"><span>${esc(tx("gf.previewCap", "试拉到的最近 {n} 条命中动态", { n: d.samples.length }))}</span><span>${esc(tx("gf.previewTag", "只读预览"))}</span></div>
        ${d.samples.length ? `<ul class="int-forge-list">${d.samples.map((ev) => {
          const safeHref = /^https?:\/\//i.test(ev.url || "") ? ev.url : "";
          const titleEl = safeHref
            ? `<a class="int-forge-title" href="${esc(safeHref)}" target="_blank" rel="noopener noreferrer">${esc(ev.title || tx("gf.noTitle", "(无标题)"))}</a>`
            : `<div class="int-forge-title">${esc(ev.title || tx("gf.noTitle", "(无标题)"))}</div>`;
          const timeLbl = ev.at && !String(ev.at).startsWith("0001-") ? ago(ev.at) : "";
          const metaLeft = [ev.repo, ev.tag].filter(Boolean).join(" · ");
          return `<li class="int-forge-item">
            <div class="int-forge-top">
              <span class="int-forge-repo">${esc(metaLeft)}</span>
              <span>${esc(timeLbl)}</span>
            </div>
            ${titleEl}
            <div class="int-forge-plan">${esc(forgeModeActionPreview(d.handle_mode, ev, pr))}</div>
          </li>`;
        }).join("")}</ul>` : `<p class="int-preview-empty">${esc(tx("gf.previewEmpty", "连通正常，当前筛选条件和关注仓库下暂无近期命中动态。"))}</p>`}
      </div>` : "";

    $("#int-modal-body").innerHTML = `
      ${st === "error" && d.health?.last_error ? `
        <div class="int-modal-alert" role="alert">
          <span class="sdot error" aria-hidden="true"></span>
          <div><strong>${esc(tx("fs.connErrPrefix", "连接异常："))}</strong>${esc(d.health.last_error)}</div>
        </div>` : ""}

      ${authSection}

      <section class="int-sec">
        <h3 class="int-sec-title">${esc(tx("gf.secScope", "关注范围与过滤"))}</h3>
        <div class="int-toggle-row">
          <div class="tl">
            <b>${esc(tx("gf.watchMentionsTitle", "所有指派给我的 {pr} 评审与评论 @我", { pr }))}</b>
            <small>${esc(tx("gf.watchMentionsSub", "首次开启自动记录水位线不回灌旧积压；自动跳过本人评论与常见机器人。"))}</small>
          </div>
          <button type="button" class="switch" id="gf-mentions-sw" role="switch" aria-checked="${d.watch_mentions ? "true" : "false"}" aria-label="${esc(tx("gf.watchMentionsAria", "关注所有指派给我的评审与评论"))}"></button>
        </div>
        <div class="int-field">
          <label class="int-field-label" for="gf-repo-input">${esc(tx("gf.reposLabel", "重点关注的仓库"))} <span class="opt">${esc(tx("common.optional", "可选"))}</span></label>
          ${d.repos.length ? `<div class="int-repo-tags">${d.repos.map((r) => `<span class="int-repo-tag"><span>${esc(r)}</span><button type="button" data-gf-rm-repo="${esc(r)}" aria-label="${esc(tx("gf.removeRepoAria", "移除 {repo}", { repo: r }))}">×</button></span>`).join("")}</div>` : ""}
          <div class="int-input-row">
            <input id="gf-repo-input" placeholder="${esc(tx("gf.repoPh", "输入 org/repo 回车添加"))}" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false">
            <button type="button" class="btn small" id="gf-add-repo">${esc(tx("common.add", "添加"))}</button>
          </div>
          ${suggested.length ? `<div class="int-repo-suggest"><span class="int-repo-suggest-lbl">${esc(tx("gf.quickAdd", "快捷添加："))}</span>${suggested.map((r) => `<button type="button" class="int-repo-pick" data-gf-pick-repo="${esc(r)}">+ ${esc(r)}</button>`).join("")}</div>` : ""}
        </div>
        <div class="int-field">
          <span class="int-field-label">${esc(tx("gf.evTypes", "关注的动态类型"))}</span>
          <div class="int-check-row">${eventCheckboxes}</div>
        </div>
      </section>

      <section class="int-sec">
        <h3 class="int-sec-title">${esc(tx("gf.secHandle", "收到新动态后如何处理"))}</h3>
        <div class="int-mode-list" role="radiogroup" aria-label="${esc(tx("gf.handleAria", "{name} 事件处理模式", { name: item?.name || d.kind }))}">
          <label class="int-mode-opt">
            <input type="radio" name="gf_mode" value="notify" ${d.handle_mode === "notify" ? "checked" : ""}>
            <span><b>${esc(tx("gf.modeNotifyTitle", "仅汇总提醒我"))}</b><small>${esc(tx("gf.modeNotifyDesc", "写入收件箱并推送精简摘要与直达链接，不唤醒 Collie，零模型消耗。"))}</small></span>
          </label>
          <label class="int-mode-opt">
            <input type="radio" name="gf_mode" value="advise" ${d.handle_mode === "advise" ? "checked" : ""}>
            <span><b>${esc(tx("gf.modeAdviseTitle", "让 Collie 自动调研并出建议（不擅自合并/评论）"))}<span class="rec">${esc(tx("common.recommended", "推荐"))}</span></b><small>${esc(tx("gf.modeAdviseDesc", "只读阅读 diff、评审意见或失败日志并给出拍板按钮，严禁未经确认擅自操作远端。"))}</small></span>
          </label>
          <label class="int-mode-opt">
            <input type="radio" name="gf_mode" value="agent" ${d.handle_mode === "agent" ? "checked" : ""}>
            <span><b>${esc(tx("gf.modeRouteTitle", "交给已订阅该 {pr} 的 Agent 直接处理", { pr }))}</b><small>${esc(tx("gf.modeRouteDesc", "若已有在线 Agent 订阅该 {pr} 来源则直接投递继续修；否则自动转交 Collie 先调研。", { pr }))}</small></span>
          </label>
        </div>
      </section>

      <section class="int-sec">
        <h3 class="int-sec-title">${esc(tx("gf.secTest", "连通自检与试拉"))}</h3>
        <div class="int-test-box">
          <div class="int-test-head">
            <button type="button" class="btn" id="gf-test-btn" ${d.testState === "testing" ? "disabled" : ""}>${esc(tx("gf.testBtn", "立即试拉最近 3 条"))}</button>
            ${testRow()}
          </div>
          ${sampleHTML}
        </div>
      </section>
    `;
    if (bodyEl && keepScroll > 0) bodyEl.scrollTop = keepScroll;

    $("#int-modal-foot").innerHTML = `
      ${isConfigured ? `<button type="button" class="btn ghost small" id="gf-reset-btn" ${d.saving ? "disabled" : ""}>${esc(tx("fs.resetConfig", "清空配置"))}</button>` : ""}
      <div class="int-sheet-foot-right">
        <button type="button" class="btn" id="gf-cancel-btn">${esc(tx("common.cancel", "取消"))}</button>
        <button type="button" class="btn primary" id="gf-save-btn" ${d.saving ? "disabled" : ""}>${esc(d.saving ? tx("common.saving", "保存中…") : tx("fs.saveApply", "保存并应用"))}</button>
      </div>
    `;

    const draftConfigPayload = (configured = true) => ({
      auth_mode: d.auth_mode,
      watch_mentions: d.watch_mentions,
      repos: d.repos,
      events: d.events,
      handle_mode: d.handle_mode,
      configured,
    });
    const draftSecretsPayload = () => {
      const s = {};
      if (d.pat.trim()) s.pat = d.pat.trim();
      return s;
    };

    intModal.querySelectorAll("[data-gf-auth]").forEach((b) => {
      b.addEventListener("click", () => {
        d.auth_mode = b.dataset.gfAuth;
        d.testState = null;
        renderIntModal(item);
        if (d.auth_mode === "gh" && !d.probeState) runForgeProbe(item);
      });
    });
    $("#gf-pat")?.addEventListener("input", (ev) => { d.pat = ev.target.value; });
    $("#gf-reprobe-btn")?.addEventListener("click", () => runForgeProbe(item));
    $("#gf-mentions-sw")?.addEventListener("click", () => { d.watch_mentions = !d.watch_mentions; renderIntModal(item); });

    const addRepo = () => {
      const inp = $("#gf-repo-input");
      if (!inp) return;
      const v = inp.value.trim().replace(/^https?:\/\/[^/]+\//, "").replace(/\.git$/, "").replace(/^\/+|\/+$/g, "");
      if (!v || !v.includes("/")) { toast(tx("gf.repoBadFmt", "请按 org/repo 格式输入"), "attn"); inp.focus(); return; }
      if (!d.repos.includes(v)) d.repos.push(v);
      renderIntModal(item);
      try { $("#gf-repo-input")?.focus?.({ preventScroll: true }); } catch {}
    };
    $("#gf-add-repo")?.addEventListener("click", addRepo);
    const gfRepoInput = $("#gf-repo-input");
    const gfRepoIme = trackIME(gfRepoInput);
    gfRepoInput?.addEventListener("keydown", (ev) => {
      if (ev.key !== "Enter") return;
      if (isIMEComposing(ev, gfRepoIme)) return;
      if (isPostCompositionSafariEnter(ev, gfRepoIme)) { ev.preventDefault(); return; }
      ev.preventDefault();
      addRepo();
    });
    intModal.querySelectorAll("[data-gf-rm-repo]").forEach((b) => {
      b.addEventListener("click", () => {
        d.repos = d.repos.filter((r) => r !== b.dataset.gfRmRepo);
        renderIntModal(item);
      });
    });
    intModal.querySelectorAll("[data-gf-pick-repo]").forEach((b) => {
      b.addEventListener("click", () => {
        const r = b.dataset.gfPickRepo;
        if (r && !d.repos.includes(r)) d.repos.push(r);
        renderIntModal(item);
      });
    });
    intModal.querySelectorAll("[data-gf-ev]").forEach((cb) => {
      cb.addEventListener("change", () => { d.events[cb.dataset.gfEv] = cb.checked; });
    });
    intModal.querySelectorAll('input[name="gf_mode"]').forEach((r) => {
      r.addEventListener("change", () => {
        d.handle_mode = r.value;
        if (d.samples !== null) renderIntModal(item);
      });
    });

    $("#gf-test-btn")?.addEventListener("click", async () => {
      if (isGitHub && d.auth_mode === "pat" && !d.secret_set && !d.pat.trim()) {
        d.testState = "err";
        d.testMsg = tx("gf.testNeedPat", "请先填写 Fine-grained PAT 再试拉");
        renderIntModal(item);
        return;
      }
      d.testState = "testing";
      d.testMsg = "";
      renderIntModal(item);
      try {
        const res = await api(`/api/super/integrations/${encodeURIComponent(item.kind)}/test`, {
          body: { config: draftConfigPayload(true), secrets: draftSecretsPayload() },
        });
        if (!intModal.open || intModalKind !== item.kind) return;
        d.testState = res.ok ? "ok" : "err";
        d.testMsg = res.message || (res.ok ? tx("gf.testOk", "试拉成功") : tx("gf.testFail", "试拉失败"));
        if (res.ok) {
          const list = Array.isArray(res.detail?.samples) ? res.detail.samples : [];
          d.samples = list.map((s) => ({ ...s, _mode: d.handle_mode }));
          if (res.detail?.user && !d.probe?.ready) {
            d.probeState = "ok";
            d.probe = { ready: true, user: res.detail.user, repos: res.detail.repos || [] };
          }
        }
        renderIntModal(item);
        if (res.ok) $("#gf-preview")?.scrollIntoView({ block: "nearest", behavior: "smooth" });
      } catch (err) {
        if (!intModal.open || intModalKind !== item.kind) return;
        d.testState = "err";
        d.testMsg = err.message;
        renderIntModal(item);
      }
    });

    $("#gf-reset-btn")?.addEventListener("click", async () => {
      d.saving = true;
      renderIntModal(item);
      try {
        await api(`/api/super/integrations/${encodeURIComponent(item.kind)}`, {
          body: {
            enabled: false,
            clear_secret: true,
            reset_cursor: true,
            config: { configured: false, auth_mode: isGitHub ? "gh" : "cli", watch_mentions: true, repos: [], handle_mode: "advise" },
          },
        });
        toast(tx("gf.clearedToast", "已清空 {name} 配置", { name: locInt(item.name) }));
        await closeIntModal("reset");
        if (view === "auto" && autoTab === "integrations") loadAuto();
      } catch (err) {
        d.saving = false;
        renderIntModal(item);
        toast(err.message, "attn");
      }
    });

    $("#gf-cancel-btn")?.addEventListener("click", () => closeIntModal("cancel"));

    $("#gf-save-btn")?.addEventListener("click", async () => {
      const hasCreds = !isGitHub || d.auth_mode !== "pat" || d.secret_set || !!d.pat.trim();
      if (!hasCreds) {
        toast(tx("gf.needPatOrGh", "请填写个人令牌（PAT）或切换为复用本机 gh 登录"), "attn");
        $("#gf-pat")?.focus();
        return;
      }
      d.saving = true;
      renderIntModal(item);
      try {
        await api(`/api/super/integrations/${encodeURIComponent(item.kind)}`, {
          body: {
            enabled: true,
            config: draftConfigPayload(true),
            secrets: draftSecretsPayload(),
          },
        });
        toast(tx("gf.savedToast", "{name} 主动追踪配置已保存并热重载", { name: locInt(item.name) }));
        await closeIntModal("saved");
        if (view === "auto" && autoTab === "integrations") loadAuto();
      } catch (err) {
        d.saving = false;
        renderIntModal(item);
        toast(err.message, "attn");
      }
    });
  }

