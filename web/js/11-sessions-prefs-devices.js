  // ───────────────────────────── agents in other terminals (outside herdr)
  let ext = [], _localExt = [], extTimer, extStream = null, extCur = null, _lastExtSig = "", _lastExtRenderAt = 0;
  function sessionListSig(list) {
    if (!list || !list.length) return "0";
    let out = String(list.length);
    for (let i = 0; i < list.length; i++) {
      const e = list[i];
      if (!e) continue;
      out += `|${e.id || ""}:${e.live ? 1 : 0}:${e.status || ""}:${e.label || ""}:${e.title || ""}:${e.updated || e.ended || e.started || ""}`;
    }
    return out;
  }
  let externalLoad = null, _lastExtOkAt = 0;
  function loadExternal(opts = {}) {
    if (opts?.minIntervalMs > 0 && _lastExtOkAt > 0 && (Date.now() - _lastExtOkAt) < opts.minIntervalMs) {
      return externalLoad || Promise.resolve();
    }
    if (!externalLoad) {
      externalLoad = refreshExternal().finally(() => { externalLoad = null; });
    }
    return externalLoad;
  }
  async function refreshExternal() {
    if (document.hidden && ext.length) return;
    let localChanged = false;
    try {
      const r = await api("/api/external", { etagKey: "external" });
      _lastExtOkAt = Date.now();
      if (r && !r._notModified) {
        _localExt = Array.isArray(r.sessions) ? r.sessions : [];
        localChanged = true;
      }
    } catch { return; }
    if (!localChanged && !hubs.length && _lastExtSig) {
      const now = Date.now();
      if (now - _lastExtRenderAt >= 30000) {
        _lastExtRenderAt = now;
        renderExt();
      }
      return;
    }
    const nextExt = _localExt.concat(...await fromHubs("/api/external", "ext"));
    const sig = sessionListSig(nextExt);
    const now = Date.now();
    ext = nextExt;
    if (sig !== _lastExtSig || now - _lastExtRenderAt >= 30000) {
      _lastExtSig = sig;
      _lastExtRenderAt = now;
      renderExt();
    }
    if (view === "ext") renderExtHead();
  }

  // Merged peer hub lists; offline hubs retain last snapshot.
  async function fromHubs(path, field) {
    return Promise.all(hubs.map(async (h) => {
      const r = remote.get(h.key);
      if (!r) return [];
      if (!r.online) return (r[field] = []);
      try {
        const d = await api(path, { hub: h });
        r[field] = (d.sessions || []).map((e) => ({ ...tagIds(e, h.key), id: tagged(e.id, h.key), hub: h.key }));
      } catch {}
      return r[field] || [];
    }));
  }

  // ───────────────────────────── ended sessions: read them, continue them
  let hist = [], _localHist = [], _lastHistSig = "", _lastHistRenderAt = 0;
  function ensureHistoryLoaded() {
    if (!hist.length && !_lastHistSig && typeof loadHistory === "function") loadHistory();
  }
  let _histIndexCache = { ref: null, len: -1, byName: new Map(), bySession: new Map(), byId: new Map(), routers: [] };
  const transcriptKey = (s) => JSON.stringify([s.hub || "", s.machine || "", normTranscriptKind(s.kind), s.session]);
  function getHistIndex() {
    const arr = hist || [];
    if (_histIndexCache.ref === arr && _histIndexCache.len === arr.length) return _histIndexCache;
    const byName = new Map();
    const bySession = new Map();
    const byId = new Map();
    const routers = [];
    for (let i = 0; i < arr.length; i++) {
      const h = arr[i];
      if (!h) continue;
      const endedMs = +new Date(h.ended) || 0;
      const item = { h, endedMs };
      if (h.id) byId.set(h.id, h);
      if (h.session) {
        const sk = transcriptKey(h);
        const prev = bySession.get(sk);
        if (!prev || endedMs >= (+new Date(prev.ended) || 0)) bySession.set(sk, h);
      }
      if (h.name === ROUTER) routers.push(item);
      if (h.name) {
        let list = byName.get(h.name);
        if (!list) { list = []; byName.set(h.name, list); }
        list.push(item);
      }
    }
    _histIndexCache = { ref: arr, len: arr.length, byName, bySession, byId, routers };
    return _histIndexCache;
  }
  // First ended session named `name` that ended at/after `at`.
  const workerHist = (name, at, scope = null) => {
    if (!name) return null;
    const list = getHistIndex().byName.get(name);
    if (!list || !list.length) return null;
    const t = +new Date(at) || 0;
    let best = null, bestMs = Infinity;
    for (let i = 0; i < list.length; i++) {
      const item = list[i];
      if (scope && ((item.h.hub || "") !== (scope.hub || "") || (item.h.machine || "") !== (scope.machine || ""))) continue;
      if (item.endedMs >= t && item.endedMs < bestMs) { best = item.h; bestMs = item.endedMs; }
    }
    return best;
  };
  function archiveForWorker(w) {
    if (!w) return null;
    return w.session ? (getHistIndex().bySession.get(transcriptKey(w)) || null) : workerHist(w.name, w.created_at, w);
  }
  // Ended Collie session closest to a legacy handover/dream line.
  const routerHist = (at) => {
    const t = +new Date(at);
    if (!t) return null;
    const routers = getHistIndex().routers;
    let best = null, bestDiff = 10 * 60e3;
    for (let i = 0; i < routers.length; i++) {
      const d = Math.abs(routers[i].endedMs - t);
      if (d < bestDiff) { best = routers[i].h; bestDiff = d; }
    }
    return best;
  };
  let _histFetchSeq = 0, historyLoad = null, _lastHistOkAt = 0;
  function loadHistory(opts = {}) {
    if (opts?.minIntervalMs > 0 && _lastHistOkAt > 0 && (Date.now() - _lastHistOkAt) < opts.minIntervalMs) {
      return historyLoad || Promise.resolve();
    }
    if (opts?.force || !historyLoad) {
      const req = refreshHistory().finally(() => {
        if (historyLoad === req) historyLoad = null;
      });
      historyLoad = req;
    }
    return historyLoad;
  }
  async function refreshHistory() {
    if (document.hidden && hist.length) return;
    const mySeq = ++_histFetchSeq;
    let localChanged = false;
    try {
      const r = await api("/api/history", { etagKey: "history" });
      if (r && !r._notModified) {
        if (!Array.isArray(r?.sessions)) return;
        _localHist = r.sessions;
        localChanged = true;
      }
      _lastHistOkAt = Date.now();
    } catch { return; }
    if (!localChanged && !hubs.length && _lastHistSig) {
      if (mySeq !== _histFetchSeq) return;
      const now = Date.now();
      if (now - _lastHistRenderAt >= 30000) {
        _lastHistRenderAt = now;
        renderHist();
      }
      return;
    }
    const nextHist = _localHist.concat(...await fromHubs("/api/history", "hist"));
    if (mySeq !== _histFetchSeq) return;
    const sig = sessionListSig(nextHist);
    const now = Date.now();
    const changed = sig !== _lastHistSig;
    hist = nextHist;
    if (changed || now - _lastHistRenderAt >= 30000) {
      _lastHistSig = sig;
      _lastHistRenderAt = now;
      renderHist();
    }
    if (changed && view === "collie") renderSuper();
    if (changed && superSearchOpen) window.__collieRefreshSearchResults?.();
    if (changed && drawerShell().isWorkerOpen() && !drawerShell().workerPaneId) {
      syncWorkerDrawerMeta();
      const curCtx = resolveWorkerContext();
      const target = curCtx.transcriptTarget || curCtx.past;
      const sameInflight = !!(wdThreadEl?._awaitingLoad && wdThreadEl?._loadingTranscriptSession && target?.session && wdThreadEl._loadingTranscriptSession === target.session);
      if (!wdThreadEl?._msgs && target && !sameInflight) openWorkerDrawerStream({ preserve: true });
    }
    if (view === "ext" && extCur?.startsWith("h:")) renderHistHead(extCur.slice(2));
  }
  const ago = (t) => {
    const s = (Date.now() - new Date(t)) / 1000;
    return s < 90 ? tx("common.justNow", "刚刚") : s < 3600 ? tx("common.minsAgo", "{n} 分钟前", { n: Math.round(s / 60) }) : s < 86400 ? tx("common.hoursAgo", "{n} 小时前", { n: Math.round(s / 3600) }) : tx("common.daysAgo", "{n} 天前", { n: Math.round(s / 86400) });
  };
  function isDirtyHistTitle(t) {
    const s = cleanLabel(t);
    if (!s) return false;
    if (s.includes(" _bridge ") || s.endsWith(" _bridge")) return true;
    const first = (s.split(/\s+/)[0] || "").replace(/…+$/, "");
    if (!first) return false;
    if (/^(?:\/|~\/)/.test(first) && !/\s/.test(s)) return true;
    const low = first.replace(/^\/+/, "").toLowerCase();
    if (first.includes("/") && /(?:^|\/)collie(?:\.exe)?$/.test(low)) return true;
    if (/\/(?:\.local\/bin|usr\/local\/bin|usr\/bin)\//.test("/" + low)) return true;
    if (/^(?:home|users|usr|opt|var|tmp|mnt|volumes|root|data\d+)\/[^/\s]+\//.test(low)) return true;
    return false;
  }
  const histName = (h) => {
    if (!h) return "";
    const lbl = cleanLabel(h.label);
    if (lbl) return lbl;
    const t = cleanLabel(h.title);
    if (t && !isDirtyHistTitle(t)) return t;
    return (h.name && !autoName(h.name) ? h.name : base(tilde(h.cwd)));
  };
  const histOnline = (h) => !h.machine || (state.machines || []).some((m) => m.id === h.machine && m.online);
  const renderHist = () => renderSessions();
  function renderHistHead(hid) {
    const h = hist.find((x) => x.id === hid);
    const on = h && histOnline(h);
    $("#x-name").textContent = h ? histName(h) : tx("ext.endedTitle", "已结束的会话");
    const xKindEl = $("#x-kind");
    if (xKindEl) {
      if (h && h.kind) {
        const hb = renderEngineModelBadge({ kind: h.kind, model: h.model, effort: h.effort, machine: h.machine || "", allowCatalogDefault: false, className: "eng-meta-sm" });
        xKindEl.classList.add("is-eng-badge");
        xKindEl.innerHTML = hb.html;
        xKindEl.title = hb.tip || engineDisplayName(h.kind);
      } else {
        xKindEl.classList.remove("is-eng-badge");
        xKindEl.textContent = "";
        xKindEl.title = "";
      }
    }
    $("#x-tag").textContent = tx("st.ended", "已结束");
    $("#x-status").className = "status ended";
    $("#x-status").textContent = h ? tx("ext.endedAt", "结束于 {ago}", { ago: ago(h.ended) }) : "";
    $("#x-cwd").textContent = h ? (h.machine ? machineName(h.machine) + " · " : "") + tilde(h.cwd) : "";
    $("#x-note").textContent = !h ? tx("ext.goneRecord", "这条记录已经不在了。")
      : on ? tx("ext.continueOnline", "继续会{onMachine}用同一个会话重新打开 {kind}，之前的上下文都还在。", { onMachine: h.machine ? tx("ext.continueOnMachine", "在 {machine} 上", { machine: machineName(h.machine) }) : "", kind: KIND_LABEL[h.kind] || h.kind })
      : tx("ext.continueOffline", "{machine} 现在不在线，连上后才能继续。", { machine: machineName(h.machine) });
    const b = $("#x-takeover");
    b.textContent = tx("ext.continueSession", "继续这个会话");
    b.className = "btn ghost small";
    b.hidden = false;
    b.disabled = !on;
    const xh = $("#x-handoff");
    if (xh) xh.hidden = true;
    $("#x-forget").hidden = !h;
  }
  async function openHist(hid, restore = null) {
    const el = $("#x-thread");
    resetEarlier(el, null); el._msgs = null;
    el._restore = restore && !restore.atBottom ? restore : null;
    primeThread(el, "h:" + hid);
    if (!hist.some((h) => h.id === hid)) await loadHistory();
    renderHistHead(hid);
    const h = hist.find((x) => x.id === hid);
    if (!h) { el.innerHTML = ""; el._restore = null; return; }
    try {
      const q = new URLSearchParams({ kind: h.kind, session: h.session, cwd: h.cwd });
      if (h.machine) q.set("machine", h.machine);
      const r = await api("/api/transcript?" + q);
      if (view === "ext" && extCur === "h:" + hid) {
        resetEarlier(el, (c) => `/api/transcript?${q}&before=${c}`);
        el._msgs = r.messages || []; el._liveEarlier = r.earlier || 0;
        keepThread("h:" + hid, el._msgs);
        el._redraw = () => { if (view === "ext" && extCur === "h:" + hid) drawThread(threadMsgs(el), el, tx("ext.noMsgs", "这个会话没有消息。")); };
        el._redraw();
      }
    } catch (err) {
      el._restore = null;
      if (view === "ext" && extCur === "h:" + hid) el.innerHTML = `<div class="thread-empty">${esc(err.message)}</div>`;
    }
  }
  const RESUME = { claude: (s) => ["--resume", s], codex: (s) => ["resume", s], "windows-codex": (s) => ["--resume", s], agy: (s) => ["--conversation", s], doubao: (s) => ["--resume", s], cursor: (s) => ["--resume", s], pi: (s) => ["--resume", s], omp: (s) => ["--resume", s] };
  const resumeArgsFor = (kind, session) => (RESUME[kind] ? RESUME[kind](session) : ["--resume", session]);
  async function continueHist(hid) {
    const h = hist.find((x) => x.id === hid);
    if (!h || !h.kind || !h.session) return;
    const b = $("#x-takeover");
    b.disabled = true; b.textContent = tx("ext.opening", "正在打开…");
    try {
      const r = await api("/api/agents", { body: {
        kind: h.kind, cwd: h.cwd, machine: h.machine || "", name: "", label: histName(h).slice(0, 40), args: resumeArgsFor(h.kind, h.session),
      } });
      if (r.warning) toast(r.warning);
      apiEtags.delete("history");
      await api(`/api/history/${encodeURIComponent(h.id)}/delete`, { body: {} }).catch(() => {});
      hist = hist.filter((x) => x.id !== h.id);
      renderHist();
      replaceHash("#/p/" + encodeURIComponent(r.pane_id));
      route();
    } catch (err) {
      toast(err.message, "attn");
      renderHistHead(hid);
    }
  }
  $("#x-forget").addEventListener("click", async () => {
    const hid = extCur?.startsWith("h:") && extCur.slice(2);
    if (!hid) return;
    try { apiEtags.delete("history"); await api(`/api/history/${encodeURIComponent(hid)}/delete`, { body: {} }); } catch (err) { toast(err.message, "attn"); return; }
    hist = hist.filter((x) => x.id !== hid);
    renderHist();
    if (store.get("last") === location.hash) store.set("last", "#/collie");
    goBack(true);
  });
  const extName = (e) => e.title || (e.cwd ? e.cwd.split("/").filter(Boolean).pop() : "") || KIND_LABEL[e.kind] || e.kind;
  function splitSearchTerms(q) {
    return [...new Set(String(q || "").trim().split(/\s+/).filter(Boolean))];
  }
  function highlightTermsHTML(text, q) {
    const raw = String(text || "");
    const terms = splitSearchTerms(q).sort((a, b) => b.length - a.length);
    if (!terms.length || !raw) return esc(raw);
    const re = new RegExp("(" + terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")).join("|") + ")", "gi");
    let out = "", pos = 0;
    for (const m of raw.matchAll(re)) {
      if (m.index > pos) out += esc(raw.slice(pos, m.index));
      if (!m[0]) continue;
      out += `<mark>${esc(m[0])}</mark>`;
      pos = m.index + m[0].length;
    }
    if (pos < raw.length) out += esc(raw.slice(pos));
    return out;
  }
  function snippetAroundTerms(text, q, maxLen = 78) {
    const raw = String(text || "").replace(/\s+/g, " ").trim();
    if (!raw) return "";
    if (raw.length <= maxLen) return raw;
    const terms = splitSearchTerms(q).map((t) => t.toLowerCase());
    const low = raw.toLowerCase();
    let hitPos = -1;
    for (const t of terms) {
      const idx = low.indexOf(t);
      if (idx >= 0 && (hitPos < 0 || idx < hitPos)) hitPos = idx;
    }
    if (hitPos <= 16) return raw.slice(0, maxLen - 1).trimEnd() + "…";
    const start = Math.max(0, hitPos - 18);
    const end = Math.min(raw.length, start + maxLen - 2);
    return (start > 0 ? "…" : "") + raw.slice(start, end).trim() + (end < raw.length ? "…" : "");
  }
  const TASK_STATUS_PREFIX_MAP = new Map([
    ["等我", "blocked"], ["等我处理", "blocked"], ["待确认", "blocked"], ["blocked", "blocked"], ["status:blocked", "blocked"],
    ["进行中", "active"], ["在跑", "active"], ["active", "active"], ["running", "active"], ["status:active", "active"],
    ["已结束", "ended"], ["已完成", "ended"], ["ended", "ended"], ["done", "ended"], ["status:ended", "ended"],
    ["已归档", "archived"], ["归档", "archived"], ["archived", "archived"], ["status:archived", "archived"],
  ]);
  function parseTaskStatusPrefix(raw) {
    const trimmed = String(raw || "").trim();
    if (!trimmed) return { statusFilter: "", textQuery: "" };
    const parts = trimmed.split(/\s+/);
    const mapped = TASK_STATUS_PREFIX_MAP.get(parts[0].toLowerCase()) || "";
    if (!mapped) return { statusFilter: "", textQuery: trimmed };
    return { statusFilter: mapped, textQuery: parts.slice(1).join(" ").trim() };
  }
  function buildCollieSessionFilter() {
    const collieWorkerNames = getWorkerLookup().byName;
    const collieRan = (name) => name === ROUTER || collieWorkerNames.has(name);
    const sessionKey = (s) => (s && s.session ? JSON.stringify([s.hub || "", s.machine || "", s.session]) : "");
    const ownedSessions = new Set();
    const addSess = (s) => {
      const k = sessionKey(s);
      if (k) ownedSessions.add(k);
    };
    for (const w of (sup?.workers || [])) addSess(w);
    for (const a of (state?.agents || [])) {
      if (a && isCollieOwned(a)) addSess(a);
    }
    for (const h of (hist || [])) {
      if (h && (collieRan(h.name) || h.created_by)) addSess(h);
    }
    const isCollieExternal = (e) => {
      if (!e) return false;
      const k = sessionKey(e);
      if (k && ownedSessions.has(k)) return true;
      const t = String(e.title || "").trim();
      if (t.startsWith("[collie]") || t.startsWith("You are worker ")) return true;
      return false;
    };
    const isCollieHist = (h) => !!(h && (collieRan(h.name) || h.created_by));
    return { collieWorkerNames, collieRan, sessionKey, ownedSessions, isCollieExternal, isCollieHist };
  }
  function collectSearchableTasks(wtMap = null, allEntries = null) {
    const entries = allEntries || chatEntries();
    const agents = Array.isArray(state?.agents) ? state.agents : [];
    const workers = Array.isArray(sup?.workers) ? sup.workers : [];
    const extList = Array.isArray(ext) ? ext : [];
    const histList = Array.isArray(hist) ? hist : [];
    const many = (state?.machines || []).length > 1;
    const goingFn = (e) => !!(e?.live && e.status !== "idle" && e.status !== "unknown");
    const { sessionKey, isCollieExternal, isCollieHist } = buildCollieSessionFilter();
    const visibleExt = extList.filter((e) => e && e.id && !isCollieExternal(e));
    const agyHistory = new Set(visibleExt.filter((e) => e.app === "Antigravity CLI").map(sessionKey).filter(Boolean));

    const out = [];
    const livePaneIds = new Set();
    const liveWorkerNames = new Set();
    const matchedHistIds = new Set();

    for (const a of agents) {
      if (!a || a.name === ROUTER) continue;
      if (a.pane_id) livePaneIds.add(a.pane_id);
      if (a.name) liveWorkerNames.add(a.name);
      const w = findWorkerForAgent(a);
      const liveArch = w?.session ? archiveForWorker(w) : (a.session ? getHistIndex().bySession.get(transcriptKey(a)) : null);
      if (liveArch?.id) matchedHistIds.add(liveArch.id);
      const isCollie = isCollieOwned(a) || !!(w && !w.ended);
      const effStatus = effectiveAgentStatus(a);
      const displayTitle = a.is_agent ? title(a) : (a.workspace_label || base(tilde(a.cwd)));
      const linked = a.is_agent && wtMap ? (wtMap.get(a.name) || null) : null;
      const sum = a.is_agent ? agentTaskSummary(a, w, linked, entries) : { short: "", full: "" };
      const goal = w?.task ? extractGoalFromTask(w.task) : { goal: "", full: "" };
      const rawBrief = sum.full || sum.short || goal.full || goal.goal || (w?.note ? firstCleanThreadLine(w.note) : "") || (a.topic && a.topic !== a.name ? a.topic : "") || "";
      const aBadge = renderEngineModelBadge({ kind: w?.kind || a.kind || "", run: resolveWorkerRunTuple(a, w, null), machine: a.machine ?? w?.machine ?? "", omitIcon: true });
      const subFallback = [aBadge.text || aBadge.engineName || "", many && a.machine ? machineName(a.machine) : "", a.cwd ? base(tilde(a.cwd)) : ""].filter(Boolean).join(" · ");
      const briefText = rawBrief && rawBrief !== displayTitle ? rawBrief : "";
      const rawSearchBrief = [rawBrief, w?.task || "", w?.note || "", w?.last_report || "", a.topic || "", subFallback].filter(Boolean).join(" ");
      let stateBucket = "active";
      let dotCls = "active";
      let stateLabel = tx("search.taskStatusActive", "进行中");
      let isAttn = false;
      if (effStatus === "blocked") {
        stateBucket = "blocked";
        dotCls = "blocked";
        stateLabel = tx("search.taskStatusBlocked", "等我处理");
        isAttn = true;
      } else if (effStatus === "error") {
        stateBucket = "active";
        dotCls = "blocked";
        stateLabel = STATUS_LABEL[effStatus] || tx("search.taskStatusActive", "进行中");
        isAttn = true;
      } else if (effStatus === "done" || effStatus === "gone" || w?.ended) {
        stateBucket = "ended";
        dotCls = "ended";
        stateLabel = effStatus === "done" ? tx("st.done", "已完成") : tx("search.taskStatusEnded", "已结束");
      }
      const timeMs = parseCreatedMs(a.updated || w?.updated_at || w?.created_at || a.started || a.created_at);
      out.push({
        key: "p:" + (a.pane_id || a.name || ""),
        source: "live-agent",
        isRecentEligible: false,
        displayTitle,
        matchSlug: a.name || w?.name || "",
        briefText: briefText || subFallback,
        subText: briefText || subFallback,
        rawSearchBrief,
        stateBucket,
        dotCls,
        effStatus,
        stateLabel,
        isAttn,
        timeMs,
        kind: a.kind || "agent",
        glyphHtml: glyph(a),
        action: isCollie
          ? { kind: "worker", worker: a.name || w?.name || "", paneId: a.pane_id || "", histId: "" }
          : { kind: "pane", paneId: a.pane_id || "" },
      });
    }

    const seenEndedWorker = new Set();
    for (const w of workers) {
      if (!w || (!w.ended && w.status !== "gone") || w.name === ROUTER) continue;
      if (w.pane_id && livePaneIds.has(w.pane_id)) continue;
      if (w.name && liveWorkerNames.has(w.name)) continue;
      const wKey = `${w.name || ""}|${w.created_at || w.ended_at || ""}`;
      if (seenEndedWorker.has(wKey)) continue;
      seenEndedWorker.add(wKey);
      const h = archiveForWorker(w);
      const histId = h?.id || w.hist_id || "";
      if (histId) matchedHistIds.add(histId);
      const displayTitle = workerLabelOf(w) || (h ? histName(h) : "") || w.name || "";
      const goal = w.task ? extractGoalFromTask(w.task) : { goal: "", full: "" };
      const briefText = goal.full || goal.goal || (w.note ? firstCleanThreadLine(w.note) : "") || (w.last_report ? firstCleanThreadLine(w.last_report) : "") || "";
      const timeMs = parseCreatedMs(w.ended_at) || parseCreatedMs(h?.ended) || Math.max(parseCreatedMs(w.updated_at), parseCreatedMs(w.report_at), parseCreatedMs(w.created_at));
      const kind = w.kind || h?.kind || "agent";
      const machine = w.machine || h?.machine || "";
      const wBadge = renderEngineModelBadge({ kind, run: resolveWorkerRunTuple(null, w, h), machine, omitIcon: true });
      const subFallback = [wBadge.text || wBadge.engineName || "", many && machine ? machineName(machine) : "", timeMs ? ago(timeMs) : ""].filter(Boolean).join(" · ");
      const rawSearchBrief = [briefText, w.task || "", w.note || "", w.last_report || "", h?.title || "", subFallback].filter(Boolean).join(" ");
      const stateLabel = w.status === "failed"
        ? tx("st.execFailed", "执行失败")
        : w.status === "error"
          ? tx("st.error", "出错")
          : tx("search.taskStatusEnded", "已结束");
      out.push({
        key: "w:" + wKey,
        source: "ended-worker",
        isArchivedWorker: false,
        isCollieEnded: true,
        isRecentEligible: true,
        displayTitle,
        matchSlug: w.name || "",
        briefText: briefText || subFallback,
        subText: briefText || subFallback,
        rawSearchBrief,
        stateBucket: "ended",
        dotCls: "ended",
        effStatus: "gone",
        stateLabel,
        isAttn: false,
        timeMs,
        kind,
        glyphHtml: engineGlyph(kind),
        action: { kind: "worker", worker: w.name || "", paneId: "", histId },
      });
    }

    for (const e of visibleExt) {
      if (!e || !e.id) continue;
      const isGoing = goingFn(e);
      const displayTitle = extName(e);
      const timeMs = parseCreatedMs(e.updated || e.started);
      const open = e.live && e.status === "idle";
      const subText = [e.app || KIND_LABEL[e.kind] || e.kind, many && e.machine ? machineName(e.machine) : "", e.live && !open ? "" : (timeMs ? ago(timeMs) : "")].filter(Boolean).join(" · ");
      const rawSearchBrief = [e.app || "", e.cwd || "", e.kind || "", subText].filter(Boolean).join(" ");
      const stateBucket = e.status === "blocked" ? "blocked" : isGoing ? "active" : "ended";
      out.push({
        key: "x:" + e.id,
        source: "ext",
        isRecentEligible: !isGoing,
        displayTitle,
        matchSlug: e.id || "",
        briefText: subText,
        subText,
        rawSearchBrief,
        stateBucket,
        dotCls: stateBucket,
        effStatus: e.live ? (e.status || "unknown") : "gone",
        stateLabel: stateBucket === "blocked"
          ? tx("search.taskStatusBlocked", "等我处理")
          : stateBucket === "active"
            ? tx("search.taskStatusActive", "进行中")
            : tx("search.taskStatusEnded", "已结束"),
        isAttn: stateBucket === "blocked",
        timeMs,
        kind: e.kind || "agent",
        glyphHtml: engineGlyph(e.kind),
        liveExt: !!e.live,
        extStatus: e.status || "unknown",
        action: { kind: "ext", extId: e.id },
      });
    }

    for (const h of histList) {
      if (!h || !h.id || h.name === ROUTER) continue;
      if (matchedHistIds.has(h.id)) continue;
      if (isCollieHist(h)) {
        const displayTitle = histName(h);
        const timeMs = parseCreatedMs(h.ended);
        const kind = h.kind || "agent";
        const subText = [KIND_LABEL[kind] || kind, many && h.machine ? machineName(h.machine) : "", h.cwd ? base(tilde(h.cwd)) : ""].filter(Boolean).join(" · ");
        const topic = cleanLabel(h.topic || "");
        const briefText = topic || subText;
        const rawSearchBrief = [topic, h.label || "", h.title || "", h.name || "", h.cwd || "", kind, KIND_LABEL[kind] || "", h.model || "", subText].filter(Boolean).join(" ");
        out.push({
          key: "aw:" + h.id,
          source: "archived-worker",
          isArchivedWorker: true,
          isCollieEnded: true,
          isRecentEligible: true,
          displayTitle,
          matchSlug: h.name || "",
          briefText,
          subText: topic ? `${topic} · ${subText}` : subText,
          rawSearchBrief,
          stateBucket: "ended",
          dotCls: "archived",
          effStatus: "gone",
          stateLabel: tx("search.taskStatusArchived", "已归档"),
          isAttn: false,
          timeMs,
          kind,
          glyphHtml: engineGlyph(kind),
          action: { kind: "worker", worker: h.name || "", paneId: "", histId: h.id, archiveOnly: true },
        });
        continue;
      }
      if (h.kind === "agy" && agyHistory.has(sessionKey(h))) continue;
      const displayTitle = histName(h);
      const timeMs = parseCreatedMs(h.ended);
      const hBadge = renderEngineModelBadge({ kind: h.kind, model: h.model, effort: h.effort, machine: h.machine || "", omitIcon: true });
      const subText = [hBadge.text || hBadge.engineName || "", many && h.machine ? machineName(h.machine) : "", timeMs ? ago(timeMs) : ""].filter(Boolean).join(" · ");
      const topic = cleanLabel(h.topic || "");
      const briefText = topic || subText;
      const rawSearchBrief = [topic, h.name || "", h.cwd || "", h.kind || "", subText].filter(Boolean).join(" ");
      out.push({
        key: "h:" + h.id,
        source: "hist",
        isRecentEligible: true,
        displayTitle,
        matchSlug: h.name || "",
        briefText,
        subText: topic ? `${topic} · ${subText}` : subText,
        rawSearchBrief,
        stateBucket: "ended",
        dotCls: "ended",
        effStatus: "gone",
        stateLabel: tx("search.taskStatusEnded", "已结束"),
        isAttn: false,
        timeMs,
        kind: h.kind || "agent",
        glyphHtml: engineGlyph(h.kind),
        action: { kind: "hist", histId: h.id },
      });
    }

    return out;
  }
  function scoreAndFilterTasks(pool, rawQuery, opts = {}) {
    const { statusFilter, textQuery } = parseTaskStatusPrefix(rawQuery);
    const terms = splitSearchTerms(textQuery).map((t) => t.toLowerCase());
    if (!statusFilter && !terms.length) return [];
    const recentOnly = !!opts.recentOnly && !statusFilter;
    const matched = [];
    for (const t of pool) {
      if (recentOnly && !t.isRecentEligible) continue;
      if (statusFilter === "archived") {
        if (!t.isCollieEnded) continue;
      } else if (statusFilter && t.stateBucket !== statusFilter) {
        continue;
      }
      const titleL = String(t.displayTitle || "").toLowerCase();
      const slugL = String(t.matchSlug || "").toLowerCase();
      const briefL = String(t.rawSearchBrief || "").toLowerCase();
      let score = 0;
      let ok = true;
      for (const term of terms) {
        const inTitle = titleL.includes(term);
        const inSlug = !inTitle && slugL.includes(term);
        const inBrief = briefL.includes(term);
        if (!inTitle && !inSlug && !inBrief) {
          ok = false;
          break;
        }
        if (inTitle) score += titleL.startsWith(term) ? 130 : 120;
        else if (inSlug) score += 90;
        else if (inBrief) score += 30;
      }
      if (!ok) continue;
      if (t.stateBucket === "blocked") score += 50;
      else if (t.stateBucket === "active") score += 25;
      matched.push({
        ...t,
        score,
        highlightQuery: textQuery,
        briefSnippet: snippetAroundTerms(t.briefText, textQuery, 78),
      });
    }
    matched.sort((a, b) => (b.score - a.score) || ((b.timeMs || 0) - (a.timeMs || 0)));
    return matched;
  }
  function searchTasksLocal(q) {
    return scoreAndFilterTasks(collectSearchableTasks(), q, { recentOnly: false });
  }
  function collectArchivedWorkerTasks() {
    return collectSearchableTasks()
      .filter((t) => t.isCollieEnded)
      .sort((a, b) => (b.timeMs || 0) - (a.timeMs || 0))
      .map((t) => ({
        ...t,
        highlightQuery: "",
        briefSnippet: snippetAroundTerms(t.briefText, "", 78),
      }));
  }
  let recentFindOpen = false;
  let recentFindQuery = "";
  let recentGroupOpen = store.get("recentGroupOpen", true) !== false;
  function syncRecentGroupOpen() {
    const toggleBtn = $("#recent-toggle");
    const listEl = $("#recent-list");
    if (toggleBtn) {
      const wantExp = String(recentGroupOpen);
      if (toggleBtn.getAttribute("aria-expanded") !== wantExp) toggleBtn.setAttribute("aria-expanded", wantExp);
    }
    if (listEl) {
      const wantHid = !(recentGroupOpen || recentFindOpen);
      if (listEl.hidden !== wantHid) listEl.hidden = wantHid;
    }
  }
  function setRecentGroupOpen(next, opts = {}) {
    const open = !!next;
    const changed = open !== recentGroupOpen;
    const snap = opts.animate && changed ? gmSnap([$("#shell-group")]) : null;
    recentGroupOpen = open;
    if (opts.persist) store.set("recentGroupOpen", recentGroupOpen);
    syncRecentGroupOpen();
    if (opts.animate && changed) {
      if (recentGroupOpen || recentFindOpen) gmIn($("#recent-list"), "is-gm-item-in", 1);
      gmFlip(snap, $(".side-scroll"));
    }
  }
  function syncRecentFindUI() {
    syncRecentGroupOpen();
    const titleEl = $("#recent-title");
    const findBtn = $("#recent-find-btn");
    const addBtn = $("#recent-add-btn");
    const inlineEl = $("#recent-inline");
    if (!inlineEl) return;
    if (titleEl && titleEl.hidden !== recentFindOpen) titleEl.hidden = recentFindOpen;
    if (findBtn) {
      const wantFindHid = recentFindOpen || (!recentFindOpen && !!findBtn._emptyHidden);
      if (findBtn.hidden !== wantFindHid) findBtn.hidden = wantFindHid;
      const wantExp = String(recentFindOpen);
      if (findBtn.getAttribute("aria-expanded") !== wantExp) findBtn.setAttribute("aria-expanded", wantExp);
    }
    if (addBtn && addBtn.hidden !== recentFindOpen) addBtn.hidden = recentFindOpen;
    const wantInlineHid = !recentFindOpen;
    if (inlineEl.hidden !== wantInlineHid) inlineEl.hidden = wantInlineHid;
  }
  function openRecentFind() {
    $("#recent-head")?.setAttribute?.("data-find-toggled", "1");
    recentFindOpen = true;
    syncRecentFindUI();
    const inp = $("#recent-find-input");
    if (inp) {
      inp.value = recentFindQuery;
      inp.focus({ preventScroll: true });
      if (recentFindQuery) inp.select?.();
    }
    renderSessions();
  }
  function closeRecentFind(opts = {}) {
    $("#recent-head")?.setAttribute?.("data-find-toggled", "1");
    recentFindOpen = false;
    recentFindQuery = "";
    const inp = $("#recent-find-input");
    if (inp) {
      inp.value = "";
      if (document.activeElement === inp) inp.blur();
    }
    const cntEl = $("#recent-inline-cnt");
    if (cntEl) {
      cntEl.hidden = true;
      cntEl.textContent = "";
    }
    syncRecentFindUI();
    renderSessions();
    if (opts.refocusBtn) $("#recent-find-btn")?.focus({ preventScroll: true });
  }
  {
    const toggleBtn = $("#recent-toggle");
    const findBtn = $("#recent-find-btn");
    const findInput = $("#recent-find-input");
    const findClear = $("#recent-find-clear");
    toggleBtn?.addEventListener("click", (e) => {
      e.preventDefault();
      setRecentGroupOpen(!recentGroupOpen, { persist: true, animate: true });
    });
    syncRecentGroupOpen();
    findBtn?.addEventListener("click", (e) => {
      e.preventDefault();
      openRecentFind();
    });
    findClear?.addEventListener("click", (e) => {
      e.preventDefault();
      closeRecentFind({ refocusBtn: false });
    });
    if (findInput) {
      const recentFindIme = trackIME(findInput);
      findInput.addEventListener("input", () => {
        if (recentFindIme.composing) return;
        recentFindQuery = findInput.value;
        renderSessions();
      });
      findInput.addEventListener("compositionend", () => {
        recentFindQuery = findInput.value;
        renderSessions();
      });
      findInput.addEventListener("keydown", (e) => {
        if (isIMEComposing(e, recentFindIme)) return;
        if (isPostCompositionSafariEnter(e, recentFindIme)) { e.preventDefault(); return; }
        if (e.key === "Escape") {
          e.preventDefault();
          e.stopPropagation();
          closeRecentFind({ refocusBtn: true });
          return;
        }
        if (e.key === "Enter") {
          e.preventDefault();
          const first = $("#recent-list a.item");
          if (first) first.click();
        }
      });
    }
  }
  const LIVE_N = 8;
  let liveAll = store.get("liveAll", false), liveRevealTarget = null;
  const liveGroup = $("#live-group");
  liveGroup.open = store.get("liveGroupOpen", true);
  liveGroup.addEventListener("toggle", () => store.set("liveGroupOpen", liveGroup.open));
  let extAll = store.get("extAll", false);
  const EXT_STATE_ZH = { working: "在干活", waiting: "在等后台任务", idle: "开着，在等你", blocked: "等电脑那边确认" };
  const EXT_STATE = new Proxy(EXT_STATE_ZH, { get(t, p) { return typeof p === "string" && Object.prototype.hasOwnProperty.call(t, p) ? tx("ext.st." + p, t[p]) : t[p]; } });
  const LIVE_BUSY_STATUS = new Set(["working", "waiting", "starting", "retrying"]);
  const ERR_TAKEOVER_STATUS = new Set(["working", "starting", "waiting", "retrying", "blocked", "done"]);
  // Maintain the minimal dominating set (<= 5 entries sorted by created desc) per
  // normalized topic so hasNewerSameTopicTakeover answers any (name, pane_id, created)
  // exclusion query in O(1) while staying equivalent to a full scan of sup.workers.
  function addTopicTakeoverCandidate(bucket, cand) {
    let pos = bucket.length;
    while (pos > 0 && bucket[pos - 1].created < cand.created) pos--;
    bucket.splice(pos, 0, cand);
    const k0 = bucket[0];
    let aAlive = !!k0.name, aName = k0.name, aPane = null;
    let bAlive = !!k0.paneId, bPane = k0.paneId, bName = null;
    let write = 1;
    for (let i = 1; i < bucket.length && (aAlive || bAlive); i++) {
      const c = bucket[i];
      const aReaches = aAlive && c.name !== aName && (aPane === null || c.paneId !== aPane);
      const bReaches = bAlive && c.paneId !== bPane && (bName === null || c.name !== bName);
      if (!aReaches && !bReaches) continue;
      bucket[write++] = c;
      if (aAlive && c.name !== aName) {
        if (!c.paneId) aAlive = false;
        else if (aPane === null) aPane = c.paneId;
        else if (aPane !== c.paneId) aAlive = false;
      }
      if (bAlive && c.paneId !== bPane) {
        if (!c.name) bAlive = false;
        else if (bName === null) bName = c.name;
        else if (bName !== c.name) bAlive = false;
      }
    }
    bucket.length = write;
  }
  const LIVE_KEY_COLLATOR = typeof Intl !== "undefined" && Intl.Collator
    ? new Intl.Collator("en", { numeric: true })
    : null;
  function parseCreatedMs(v) {
    if (typeof v === "number") return Number.isFinite(v) ? v : 0;
    if (!v) return 0;
    const ms = Date.parse(v);
    return Number.isFinite(ms) ? ms : 0;
  }
  function liveCreatedMs(s) {
    if (!s) return 0;
    if (s.pane_id) {
      const direct = parseCreatedMs(s.created_at);
      if (direct) return direct;
      const w = findWorkerForAgent(s);
      return parseCreatedMs(w && !w.ended ? w.created_at : 0) || parseCreatedMs(s.started);
    }
    return parseCreatedMs(s.created_at) || parseCreatedMs(s.started);
  }
  function liveStableKey(s) {
    if (!s) return "";
    return s.pane_id ? "p:" + s.pane_id : "x:" + (s.id || s.name || "");
  }
  function compareLiveSession(a, b) {
    const ta = liveCreatedMs(a), tb = liveCreatedMs(b);
    if (tb !== ta) return tb - ta;
    const ka = liveStableKey(a), kb = liveStableKey(b);
    if (ka === kb) return 0;
    if (LIVE_KEY_COLLATOR) {
      const c = LIVE_KEY_COLLATOR.compare(ka, kb);
      if (c !== 0) return c;
    }
    return ka < kb ? -1 : 1;
  }
  function renderExt() { renderSessions(); }
  function renderSessions(workerThreadMap = null, allEntries = null) {
    const entries = allEntries || chatEntries();
    const wtMap = workerThreadMap || computeWorkerThreadMap(null, entries);
    const many = (state.machines || []).length > 1;
    let herdSeen = null;
    const getHerdSeen = () => (herdSeen || (herdSeen = readHerdSeenCache()));
    const extRow = (e) => {
      const open = e.live && e.status === "idle";
      const name = extName(e);
      const engName = engineDisplayName(e.kind);
      const where = [e.app || engName, many && e.machine ? machineName(e.machine) : "", e.live && !open ? "" : ago(e.updated || e.started)].filter(Boolean).join(" · ");
      const dot = e.live ? `<span class="dot ${esc(e.status || "unknown")}" title="${esc(EXT_STATE[e.status] || tx("ext.st.running", "正在运行"))}"></span>` : "";
      return `<li><a class="item ${e.live ? "" : "ended"}" href="#/x/${encodeURIComponent(e.id)}" title="${esc(name)}">
        <span class="glyph"${engName ? ` title="${esc(engName)}"` : ""}>${engineGlyph(e.kind)}</span>
        <span class="body"><div class="name">${esc(name)}</div><div class="sub">${esc(where)}</div></span>${dot}</a></li>`;
    };
    const histRow = (h) => {
      const name = histName(h);
      const hBadge = renderEngineModelBadge({ kind: h.kind, model: h.model, effort: h.effort, machine: h.machine || "", omitIcon: true, className: "eng-meta-sm" });
      const tailParts = [many ? machineName(h.machine) : "", ago(h.ended)].filter(Boolean);
      const subParts = [hBadge.text, ...tailParts].filter(Boolean);
      const subText = subParts.join(" · ") || hBadge.engineName || "";
      const subHtml = hBadge.html
        ? `${hBadge.html}${tailParts.length ? `<span class="eng-sep" aria-hidden="true"> · </span>${esc(tailParts.join(" · "))}` : ""}`
        : esc(subText);
      const tip = [name, hBadge.tip, ...tailParts].filter(Boolean).join(" · ");
      return `<li><a class="item ended" href="#/h/${encodeURIComponent(h.id)}" title="${esc(tip)}">
        <span class="glyph"${hBadge.engineName ? ` title="${esc(hBadge.engineName)}"` : ""}>${engineGlyph(h.kind)}</span>
        <span class="body"><div class="name">${esc(name)}</div><div class="sub"${hBadge.tip ? ` title="${esc(hBadge.tip)}"` : ""}>${subHtml}</div></span></a></li>`;
    };

    const { sessionKey, isCollieExternal, isCollieHist } = buildCollieSessionFilter();
    const visibleExt = ext.filter((e) => !isCollieExternal(e));
    const going = (e) => e.live && e.status !== "idle" && e.status !== "unknown";
    const shouldRetireReadDoneWorker = (a) => {
      if (!a || a.name === ROUTER) return false;
      if (!(isCollieOwned(a) && a.name !== ROUTER)) return false;
      if (view === "pane" && current && a.pane_id === current) return false;
      if (drawerShell().matchesWorker({ worker: a.name, paneId: a.pane_id })) return false;
      return herdStateOf(a, getHerdSeen) === "read-done";
    };
    // A worker whose retries exhausted or hit a terminal error needs human
    // attention in 工作中 until a human has opened/read it in the drawer (and
    // closed it) or a newer same-topic worker has taken over — after which it
    // retires quietly into 散养的 so it stays reviewable without nagging.
    // "retrying" is handled automatically and keeps a calm running row in 工作中.
    const errTopicKeyOf = (a) => normalizeTopicKey(findWorkerForAgent(a)?.topic || a?.topic || "");
    let takeoverByTopic = null;
    const getTakeoverByTopic = () => {
      if (takeoverByTopic) return takeoverByTopic;
      takeoverByTopic = new Map();
      for (const w of (sup.workers || [])) {
        if (!w || w.ended || w.name === ROUTER) continue;
        const key = normalizeTopicKey(w.topic);
        if (!key) continue;
        if (!ERR_TAKEOVER_STATUS.has(workerStatus(w) || "")) continue;
        const cand = {
          created: parseCreatedMs(w.created_at) || 0,
          name: w.name || "",
          paneId: w.pane_id || "",
        };
        const bucket = takeoverByTopic.get(key);
        if (!bucket) takeoverByTopic.set(key, [cand]);
        else addTopicTakeoverCandidate(bucket, cand);
      }
      return takeoverByTopic;
    };
    const hasNewerSameTopicTakeover = (a) => {
      const key = errTopicKeyOf(a);
      if (!key) return false;
      const bucket = getTakeoverByTopic().get(key);
      if (!bucket) return false;
      const mine = liveCreatedMs(a);
      for (let i = 0; i < bucket.length; i++) {
        const w = bucket[i];
        if (w.created <= mine) return false;
        if ((w.name && w.name === a.name) || (w.paneId && w.paneId === a.pane_id)) continue;
        return true;
      }
      return false;
    };
    const shouldRetireErrorWorker = (a) => {
      if (!a || a.name === ROUTER) return false;
      if (!(isCollieOwned(a) && a.name !== ROUTER)) return false;
      if (effectiveAgentStatus(a) !== "error") return false;
      if (view === "pane" && current && a.pane_id === current) return false;
      if (drawerShell().matchesWorker({ worker: a.name, paneId: a.pane_id })) return false;
      if (getHerdSeen()[herdPaneKey(a)] === herdSigOf(a)) return true;
      return hasNewerSameTopicTakeover(a);
    };
    const blockedPanes = [];
    const activeErrPanes = [];
    const retiredErrPanes = [];
    const panes = [];
    for (const a of (state.agents || [])) {
      if (!a || a.name === ROUTER) continue;
      const st = effectiveAgentStatus(a);
      if (st === "blocked") {
        blockedPanes.push(a);
      } else if (st === "error") {
        if (shouldRetireErrorWorker(a)) retiredErrPanes.push(a);
        else activeErrPanes.push(a);
      } else if (!shouldRetireReadDoneWorker(a)) {
        panes.push(a);
      }
    }
    blockedPanes.sort(compareLiveSession);
    activeErrPanes.sort(compareLiveSession);
    const live = [...panes, ...visibleExt.filter(going)].sort(compareLiveSession);
    const totalLive = live.length + blockedPanes.length + activeErrPanes.length;
    const busy = live.filter((s) => LIVE_BUSY_STATUS.has(s.pane_id ? effectiveAgentStatus(s) : s.status)).length;
    const liveCountText = !totalLive
      ? ""
      : busy === totalLive
        ? tx("side.liveAllRunning", "{n} 个在跑", { n: totalLive })
      : busy > 0
        ? tx("side.liveBusyRatio", "{busy}/{total} 在跑", { busy, total: totalLive })
          : `${totalLive}`;

    const liveId = (s) => (s.pane_id ? s.pane_id : s.id);
    let shouldOpenLiveGroup = false;
    if (liveRevealTarget) {
      const idx = live.findIndex((s) => liveId(s) === liveRevealTarget);
      if (idx >= 0) {
        if (!liveGroup.open) {
          shouldOpenLiveGroup = true;
          store.set("liveGroupOpen", true);
        }
        if (idx >= LIVE_N && !liveAll) {
          liveAll = true;
          store.set("liveAll", true);
        }
        liveRevealTarget = null;
      }
    }
    let liveShown = liveAll ? live : live.slice(0, LIVE_N);
    const activeLiveID = view === "pane" ? current : (view === "ext" && extCur && !extCur.startsWith("h:") ? extCur : "");
    if (activeLiveID && !liveShown.some((s) => liveId(s) === activeLiveID)) {
      const activeItem = live.find((s) => liveId(s) === activeLiveID);
      if (activeItem) liveShown = [...liveShown, activeItem];
    }
    const streamItems = liveShown.map((s) => s.pane_id
      ? itemSpec(s, wtMap, entries, getHerdSeen)
      : (() => { const h = extRow(s); return { key: "x:" + s.id, sig: h, html: h }; })());
    // Blocked & unread terminal-error rows stay pinned in full above the 8-row cap.
    const blockedItems = blockedPanes.map((a) => itemSpec(a, wtMap, entries, getHerdSeen));
    const activeErrItems = activeErrPanes.map((a) => itemSpec(a, wtMap, entries, getHerdSeen));
    const liveItems = [...blockedItems, ...activeErrItems, ...streamItems];
    const liveRest = Math.max(0, live.length - liveShown.length);
    if (live.length > LIVE_N) {
      const moreHtml = `<li><button type="button" class="more-row" data-act="live-more" aria-expanded="${liveAll}">${esc(liveAll ? tx("common.collapse", "收起") : tx("side.liveMore", "展开其余 {n} 个", { n: liveRest }))}</button></li>`;
      liveItems.push({ key: "__live_more__", sig: moreHtml, html: moreHtml });
    }
    if (!liveItems.length) {
      const emptyHtml = `<li class="empty-hint">${esc(tx("side.liveEmpty", "目前没有运行中的任务，直接和 Collie 说就好。"))}</li>`;
      liveItems.push({ key: "__live_empty__", sig: emptyHtml, html: emptyHtml });
    }

    // Recent sessions newest first (excluding Collie's own): sort lightweight
    // items first and only build HTML for the rows actually shown.
    const activeRecentQuery = recentFindOpen ? recentFindQuery.trim() : "";
    let recentSpecs;
    let recentMatchCount = 0;
    let recentTotalCount = 0;
    if (activeRecentQuery) {
      const pool = collectSearchableTasks(wtMap, entries);
      const matches = scoreAndFilterTasks(pool, activeRecentQuery, { recentOnly: true });
      recentMatchCount = matches.length;
      if (!matches.length) {
        const emptyHtml = `<li class="empty-hint">${esc(tx("side.recentFindEmpty", "没有匹配的任务"))}<button type="button" class="recent-empty-clear" data-act="recent-find-clear">${esc(tx("side.recentFindClear", "清空"))}</button></li>`;
        recentSpecs = [{ key: "__recent_find_empty__", sig: emptyHtml, html: emptyHtml }];
      } else {
        recentSpecs = matches.map((t) => {
          const isEnded = t.stateBucket === "ended" && !t.liveExt;
          const itemCls = `item${isEnded ? " ended" : ""}${t.stateBucket === "blocked" ? " is-blocked" : ""}`;
          let href = "#/collie";
          let attrs = "";
          if (t.action.kind === "worker") {
            href = t.action.paneId
              ? `#/p/${encodeURIComponent(t.action.paneId)}`
              : (!t.action.archiveOnly && t.action.histId ? `#/h/${encodeURIComponent(t.action.histId)}` : "#/collie");
            attrs = `${t.action.worker ? ` data-side-worker="${esc(t.action.worker)}"` : ""}${t.action.paneId ? ` data-pane-id="${esc(t.action.paneId)}"` : ""}${t.action.histId ? ` data-hist-id="${esc(t.action.histId)}"` : ""}${t.action.archiveOnly ? ' data-archive-only="1"' : ""}`;
          } else if (t.action.kind === "pane") {
            href = `#/p/${encodeURIComponent(t.action.paneId)}`;
          } else if (t.action.kind === "ext") {
            href = `#/x/${encodeURIComponent(t.action.extId)}`;
          } else if (t.action.kind === "hist") {
            href = `#/h/${encodeURIComponent(t.action.histId)}`;
          }
          const dotHtml = t.stateBucket === "blocked"
            ? `<span class="dot blocked" title="${esc(t.stateLabel)}" aria-hidden="true"></span>`
            : t.stateBucket === "active"
              ? `<span class="dot ${esc(t.effStatus === "retrying" ? "working" : (t.effStatus || "working"))}" title="${esc(t.stateLabel)}" aria-hidden="true"></span>`
              : (t.liveExt ? `<span class="dot ${esc(t.extStatus || "idle")}" title="${esc(EXT_STATE[t.extStatus] || tx("ext.st.running", "正在运行"))}" aria-hidden="true"></span>` : "");
          const subRaw = t.briefSnippet || t.subText || "";
          const html = `<li><a class="${itemCls}" href="${href}"${attrs} title="${esc(t.displayTitle)}">
        <span class="glyph">${t.glyphHtml}</span>
        <span class="body"><div class="name">${highlightTermsHTML(t.displayTitle, t.highlightQuery)}</div><div class="sub">${highlightTermsHTML(subRaw, t.highlightQuery)}</div></span>${dotHtml}</a></li>`;
          return { key: "rf:" + t.key, sig: html, html };
        });
      }
    } else {
      const agyHistory = new Set(visibleExt.filter((e) => e.app === "Antigravity CLI").map(sessionKey).filter(Boolean));
      const recent = [
        // Retired error workers stay quietly reviewable here (neutral row + small red dot + full error in tooltip/drawer).
        ...retiredErrPanes.map((a) => ({ kind: "pane", id: "p:" + a.pane_id, t: liveCreatedMs(a) || 0, raw: a })),
        ...visibleExt.filter((e) => !going(e)).map((e) => ({ kind: "ext", id: e.id, t: +new Date(e.updated || e.started) || 0, raw: e })),
        ...hist.filter((h) => !isCollieHist(h) && !(h.kind === "agy" && agyHistory.has(sessionKey(h)))).map((h) => ({ kind: "hist", id: "h:" + h.id, t: +new Date(h.ended) || 0, raw: h })),
      ].sort((x, y) => y.t - x.t);
      recentTotalCount = recent.length;
      let shown = extAll ? recent : recent.slice(0, RECENT_PLAN_A_N);
      const cur = view === "ext" && extCur && !shown.some((x) => x.id === extCur) && recent.find((x) => x.id === extCur);
      if (cur) shown = [...shown, cur];
      recentSpecs = shown.map((x) => {
        const html = x.kind === "pane"
          ? itemSpec(x.raw, wtMap, entries).html
          : x.kind === "ext"
            ? extRow(x.raw)
            : histRow(x.raw);
        return { key: "rc:" + x.id, sig: html, html };
      });
      const recentRest = Math.max(0, recent.length - RECENT_PLAN_A_N);
      if (recent.length > RECENT_PLAN_A_N) {
        const moreLabel = extAll
          ? tx("side.recentCollapseExtra", "收起多余历史")
          : tx("side.recentExpandMore", "展开更多（{n}）", { n: recentRest });
        const moreHtml = `<li><button type="button" class="more-row" data-act="recent-expand" aria-expanded="${extAll}" title="${esc(moreLabel)}">${esc(moreLabel)}</button></li>`;
        recentSpecs.push({ key: "__recent_more__", sig: moreHtml, html: moreHtml });
      }
    }

    // Compute list signatures before writing DOM; only snapshot group layout
    // when a real list change can produce a FLIP transition (eliminates forced
    // synchronous reflow on unchanged 1s SSE ticks).
    const liveBox = $("#live-list");
    const recentBox = $("#recent-list");
    const liveFullHtml = liveItems.map((it) => it.html).join("");
    const recentFullHtml = recentSpecs.map((it) => it.html).join("");
    const liveChanged = !!liveBox && liveBox._html !== liveFullHtml;
    const recentChanged = !!recentBox && recentBox._html !== recentFullHtml;
    const recGrp = $("#recent-group");
    const wasHid = !!recGrp?.hidden;
    const listKeysChanged = (box, specs) => {
      const m = box?._keyedMap;
      if (!(m instanceof Map)) return false;
      if (m.size !== specs.length) return true;
      for (let i = 0; i < specs.length; i++) if (!m.has(specs[i].key)) return true;
      return false;
    };
    const liveWillFlip = liveChanged && !!liveBox._kR && !liveBox.hidden;
    const recentStructWillFlip = recentChanged && !!recentBox._kR && (recentGroupOpen || recentFindOpen) && listKeysChanged(recentBox, recentSpecs);
    if (shouldOpenLiveGroup) liveGroup.open = true;
    const grpB = (liveWillFlip || wasHid)
      ? gmSnap([recGrp, $("#shell-group")])
      : recentStructWillFlip
        ? gmSnap([$("#shell-group")])
        : new Map();

    // Patch #live-list before writing #live-count so patchKeyedList's internal
    // gmSnap(nodeMap.values()) also runs before any DOM mutation in renderSessions.
    if (liveChanged) {
      patchKeyedList(liveBox, liveItems, 2);
    } else if (liveBox) {
      liveBox._kF = 0;
      if (state.ok) liveBox._kR = 1;
    }
    setText($("#live-count"), liveCountText);
    // Active pane settles straight into read-done on completion.
    markActiveHerdSeen();

    // Collapsed 54px Icon Rail: restrained vertical monogram + status dot strip for active agents (#t12760)
    const railLiveEl = $("#rail-live");
    const railSepEl = $("#rail-live-sep");
    if (railLiveEl) {
      const railItems = [...blockedPanes, ...activeErrPanes, ...live].sort(compareLiveSession).slice(0, 10);
      const wantSepHid = railItems.length === 0;
      if (railSepEl && railSepEl.hidden !== wantSepHid) railSepEl.hidden = wantSepHid;
      const monoOf = (str) => {
        const s = String(str || "").replace(/^[^A-Za-z0-9\u4e00-\u9fff]+/, "").trim();
        const ch = Array.from(s)[0] || "•";
        return /[a-z]/.test(ch) ? ch.toUpperCase() : ch;
      };
      const railSpecs = railItems.map((s) => {
        if (s.pane_id) {
          const lbl = title(s);
          const isW = isCollieOwned(s) && s.name !== ROUTER;
          const st = effectiveAgentStatus(s) || "idle";
          const railSt = st === "retrying" ? "working" : st;
          const stTxt = STATUS_LABEL[railSt] || railSt;
          const lastErr = st === "error" ? effectiveAgentLastError(s) : "";
          const todoTxt = (st === "working" || st === "retrying") ? (formatSidebarTodo(s.todo)?.text || "") : "";
          const tip = `${lbl}${s.name && lbl !== s.name ? ` (${s.name})` : ""} · ${stTxt}${todoTxt ? ` · ${todoTxt}` : ""}${lastErr ? `：${lastErr}` : ""}`;
          const cls = `sr-agent${railSt === "blocked" ? " is-blocked" : railSt === "error" ? " is-error" : ""}`;
          const html = `<a class="${cls}" role="listitem" href="#/p/${encodeURIComponent(s.pane_id)}" data-rail-pane="${esc(s.pane_id)}"${isW ? ` data-rail-worker="${esc(s.name)}"` : ""} title="${esc(tip)}" aria-label="${esc(tip)}"><span class="sr-mono" aria-hidden="true">${esc(monoOf(lbl))}</span><span class="sr-dot ${esc(railSt)}" aria-hidden="true"></span></a>`;
          return { key: "rp:" + s.pane_id, sig: html, html };
        }
        const lbl = extName(s);
        const st = s.status || "unknown";
        const tip = `${lbl} · ${EXT_STATE[st] || tx("ext.st.running", "正在运行")}`;
        const html = `<a class="sr-agent" role="listitem" href="#/x/${encodeURIComponent(s.id)}" title="${esc(tip)}" aria-label="${esc(tip)}"><span class="sr-mono" aria-hidden="true">${esc(monoOf(lbl))}</span><span class="sr-dot ${esc(st)}" aria-hidden="true"></span></a>`;
        return { key: "rx:" + s.id, sig: html, html };
      });
      patchKeyedList(railLiveEl, railSpecs, 1, $(".sr-mid"));
    }

    const recentCntEl = $("#recent-inline-cnt");
    if (activeRecentQuery) {
      syncRecentFindUI();
      if (recentCntEl) {
        if (recentCntEl.hidden) recentCntEl.hidden = false;
        setText(recentCntEl, String(recentMatchCount));
      }
      if (recGrp && recGrp.hidden !== false) recGrp.hidden = false;
    } else {
      const findBtn = $("#recent-find-btn");
      if (findBtn) findBtn._emptyHidden = recentTotalCount === 0;
      syncRecentFindUI();
      if (recentCntEl) {
        if (!recentCntEl.hidden) recentCntEl.hidden = true;
        setText(recentCntEl, "");
      }
      if (findBtn) {
        const wantFindHid = recentFindOpen || recentTotalCount === 0;
        if (findBtn.hidden !== wantFindHid) findBtn.hidden = wantFindHid;
      }
      if (recGrp && recGrp.hidden !== false) recGrp.hidden = false;
    }

    if (recentChanged) {
      patchKeyedList(recentBox, recentSpecs, 3);
    } else if (recentBox) {
      recentBox._kF = 0;
      if (recentSpecs.some((it) => it.key?.[0] !== "_")) recentBox._kR = 1;
    }
    const lf = liveBox?._kF, rf = recentBox?._kF;
    if (lf || rf || (grpB.size && wasHid !== !!recGrp?.hidden)) {
      const fl = [...grpB, ...(lf || [])];
      if (rf) for (const [e, t] of rf) fl.push([e, t, recGrp]);
      gmFlip(fl, $(".side-scroll"));
    }
    syncSideActive({ skipBadge: true });
  }
  // Look up the open session again in a moment (a few times at most).
  let extSoonT = null, extSoonN = 0;
  function extSoon() {
    if (extSoonT || extSoonN >= 15) return;
    extSoonN++;
    extSoonT = setTimeout(() => { extSoonT = null; if (view === "ext") loadExternal(); }, 1500);
  }
  function extWorking(gone) {
    const box = $("#x-working");
    const e = !gone && !extCur?.startsWith("h:") && ext.find((x) => x.id === extCur);
    const st = e && e.live ? e.status : "";
    const text = { working: tx("ext.stillRunningThere", "{app}里还在跑…", { app: (e && e.app) || tx("ext.otherTerm", "另一个终端") }), blocked: tx("ext.st.blocked", "等电脑那边确认") }[st] || "";
    const prev = box.hidden ? "" : box.textContent;
    if (!text) { box.hidden = true; return; }
    if (text === prev) return;
    const was = nearBottom($("#x-thread"));
    box.className = "working-row " + st;
    box.innerHTML = `<span class="dot ${st}"></span>${esc(text)}`;
    box.hidden = false;
    stick($("#x-thread"), was);
  }
  function buildHandoffPrompt(spec) {
    const cleanName = String(spec?.name || "").trim();
    const norm = cleanName.toLowerCase();
    const livePeers = [];
    const manyMachines = (state.machines || []).length > 1;
    for (const a of (state.agents || [])) {
      if (!a || !a.is_agent || a.name === ROUTER || effectiveAgentStatus(a) === "gone") continue;
      const n = String(title(a) || "").trim();
      if (n.toLowerCase() === norm) {
        livePeers.push({
          key: "p:" + a.pane_id,
          engine: KIND_LABEL[a.kind] || a.kind || "",
          cwdBase: a.cwd ? base(tilde(a.cwd)) : "",
          machine: manyMachines && a.machine ? machineName(a.machine) : "",
        });
      }
    }
    for (const e of (ext || [])) {
      if (!e || !e.live) continue;
      const n = String(extName(e) || "").trim();
      if (n.toLowerCase() === norm) {
        livePeers.push({
          key: "x:" + e.id,
          engine: e.app || KIND_LABEL[e.kind] || e.kind || "",
          cwdBase: e.cwd ? base(tilde(e.cwd)) : "",
          machine: manyMachines && e.machine ? machineName(e.machine) : "",
        });
      }
    }
    let extra = "";
    if (livePeers.length > 1) {
      const others = livePeers.filter((p) => p.key !== spec.key);
      const eng = String(spec.engine || "").trim();
      const cwd = String(spec.cwdBase || "").trim();
      const mach = manyMachines ? String(spec.machine || "").trim() : "";
      if (eng && others.every((o) => o.engine !== eng)) {
        extra = eng;
      } else if (cwd && others.every((o) => o.cwdBase !== cwd)) {
        extra = cwd;
      } else if (mach && others.every((o) => o.machine !== mach)) {
        extra = mach;
      } else {
        extra = [eng, cwd, mach].filter(Boolean).join(" · ");
      }
    }
    return extra
      ? tx("handoff.promptDisambig", "帮我盯着「{name}」（{extra}），有进展或需要我确认的时候告诉我。", { name: cleanName, extra })
      : tx("handoff.promptSimple", "帮我盯着「{name}」，有进展或需要我确认的时候告诉我。", { name: cleanName });
  }
  function handoffSessionToCollie(spec) {
    if (!spec?.name) return;
    const promptText = buildHandoffPrompt(spec);
    if (location.hash !== "#/collie") {
      location.hash = "#/collie";
      route();
    } else if (view !== "collie") {
      route();
    }
    sendSuper(promptText);
  }
  function renderExtHead(gone) {
    extWorking(gone);
    syncQuotaContext();
    if (extCur?.startsWith("h:")) return renderHistHead(extCur.slice(2));
    $("#x-tag").textContent = tx("ext.readonly", "只读");
    $("#x-forget").hidden = true;
    $("#x-takeover").textContent = tx("ext.takeover", "一键接管");
    $("#x-takeover").className = "btn ghost small";
    $("#x-composer").hidden = true;
    const xh = $("#x-handoff");
    if (xh) xh.hidden = true;
    const e = ext.find((x) => x.id === extCur);
    if (!e) {
      $("#x-status").textContent = gone ? tx("st.gone", "已退出") : tx("ext.connectingMachine", "正在连接那台电脑…");
      $("#x-status").className = "status " + (gone ? "ended" : "unknown");
      $("#x-takeover").disabled = true;
      if (!gone) extSoon();
      return;
    }
    $("#x-name").textContent = extName(e);
    const xKindEl = $("#x-kind");
    if (xKindEl) {
      const eb = renderEngineModelBadge({ kind: e.kind, model: e.model, effort: e.effort, machine: e.machine || "", allowCatalogDefault: false, className: "eng-meta-sm" });
      xKindEl.classList.add("is-eng-badge");
      xKindEl.innerHTML = eb.html;
      xKindEl.title = eb.tip || engineDisplayName(e.kind);
    }
    $("#x-status").textContent = gone ? tx("st.gone", "已退出") : tx("ext.runningApp", "正在运行 · {app}", { app: e.app || tx("ext.otherTerm", "另一个终端") });
    $("#x-status").className = "status " + (gone ? "ended" : "unknown");
    $("#x-cwd").textContent = (e.machine ? machineName(e.machine) + " · " : "") + tilde(e.cwd);
    const app = e.app || tx("ext.otherTerm", "另一个终端");
    if (!e.live && !gone) {
      // A desktop app's conversation that is not running right now.
      $("#x-tag").textContent = e.can_send ? tx("ext.chatable", "可对话") : tx("ext.readonly", "只读");
      $("#x-status").textContent = tx("ext.lastActive", "上次活动 {ago} · {app}", { ago: ago(e.updated || e.started), app });
      $("#x-status").className = "status ended";
      $("#x-takeover").hidden = !e.can_take_over;
      $("#x-takeover").disabled = false;
      $("#x-takeover").textContent = tx("ext.continueInHerdr", "在 herdr 里继续");
      $("#x-takeover").className = "btn ghost small";
      $("#x-composer").hidden = !e.can_send;
      if (e.can_send) $("#x-hint").textContent = e.kind === "agy" ? tx("ext.viaAgy", "经 Antigravity 送达") : tx("ext.viaCodexApp", "经 Codex App 送达");
      $("#x-note").textContent = e.can_send ? ""
        : (e.read_only || "") + (e.can_take_over ? tx("ext.canContinueHint", "。也可以在 herdr 里用同一个会话继续，之后就能在这里对话。") : "");
      return;
    }
    if (xh) xh.hidden = !!gone || !e.live;
    $("#x-takeover").hidden = !e.can_take_over;
    $("#x-note").textContent = gone ? tx("ext.processExited", "这个进程已经退出了。")
        : !e.session ? tx("ext.noSessionYet", "它跑在 {app} 里，还没有会话记录，所以没法接管。", { app })
        : e.can_take_over
          ? tx("ext.readonlyTakeoverNote", "它跑在 {app} 里，Collie 只能看，不能往里面打字。接管会先结束那边的进程（相当于按 Ctrl-C），再在 herdr 里接着同一个会话继续，之后就能在这里和它对话。", { app })
          : tx("ext.readonlyOnlyNote", "它跑在 {app} 里，Collie 目前只能查看。", { app });
    $("#x-takeover").disabled = !!gone || !e.session;
    if (e.status && !gone) {
      $("#x-status").textContent = `${{ working: tx("ext.st.runningShort", "正在跑"), waiting: tx("ext.st.waiting", "在等后台任务"), idle: tx("ext.st.idlePrompt", "空闲，等你发话"), blocked: tx("ext.st.blocked", "等电脑那边确认") }[e.status] || tx("ext.st.running", "正在运行")} · ${app}`;
      $("#x-status").className = "status " + e.status;
    }
    if (e.can_send && !gone) {
      // It takes messages where it runs: no need to take it over.
      $("#x-tag").textContent = tx("ext.chatable", "可对话");
      $("#x-composer").hidden = false;
      $("#x-takeover").className = "btn ghost small";
      $("#x-hint").textContent = e.kind === "agy" ? tx("ext.viaAgy", "经 Antigravity 送达") : e.app === "Codex 桌面版" ? tx("ext.viaCodexApp", "经 Codex App 送达") : e.kind === "codex" ? tx("ext.viaCodexBg", "经 Codex 后台送达") : tx("ext.viaInbox", "经会话收件箱送达");
      $("#x-note").textContent = "";
    } else if (!gone && e.read_only) {
      $("#x-note").textContent = e.read_only + (e.session && e.can_take_over
        ? tx("ext.takeoverSuffix", "。接管会先结束那边的进程（相当于按 Ctrl-C），再在 herdr 里接着同一个会话继续。")
        : "");
    }
  }
  $("#x-handoff")?.addEventListener("click", () => {
    if (!extCur || extCur.startsWith("h:")) return;
    const e = ext.find((x) => x.id === extCur);
    if (!e || !e.live) return;
    handoffSessionToCollie({
      key: "x:" + e.id,
      name: extName(e),
      engine: e.app || KIND_LABEL[e.kind] || e.kind || "",
      cwdBase: e.cwd ? base(tilde(e.cwd)) : "",
      machine: e.machine ? machineName(e.machine) : "",
    });
  });
  bindComposer($("#x-composer"), $("#x-input"), async (text) => {
    const e = ext.find((x) => x.id === extCur);
    if (!e) throw new Error(tx("ext.sessionEndedErr", "这个会话已经结束了"));
    const r = await api(`/api/external/${encodeURIComponent(e.id)}/send`, { body: { text } });
    if (r.note) toast(r.note, "attn");
  }, () => { // files go to the computer it runs on (through its hub, if another)
    const e = ext.find((x) => x.id === extCur);
    return e?.hub ? tagged(e.machine || "", e.hub) : e?.machine || "";
  });
  function closeExt() { extStream?.close(); extStream = null; }
  const handleSideWorkerClick = (ev) => {
    if (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || ev.button !== 0) return;
    if (ev.target.closest(".item-th-btn, .item-close-btn")) return;
    const item = ev.target.closest("a.item[data-side-worker]") || ev.target.closest("a.item[data-archive-only]");
    if (!item) return;
    ev.preventDefault();
    openWorkerFromAnywhere({
      worker: item.dataset.sideWorker || "",
      paneId: item.dataset.paneId || "",
      histId: item.dataset.histId || "",
      archiveOnly: item.dataset.archiveOnly === "1",
    });
    // Opening the worker drawer counts as viewing the pane: settle its herd cue while keeping it highlighted until closed.
    if (item.dataset.paneId) {
      markHerdSeenForPane(item.dataset.paneId);
      renderSessions();
    }
  };
  $("#live-list").addEventListener("click", (ev) => {
    const closeBtn = ev.target.closest(".item-close-btn");
    if (closeBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      void closeLiveSession({
        paneId: closeBtn.dataset.sideClosePane || "",
        worker: closeBtn.dataset.sideCloseWorker || "",
        workspaceId: closeBtn.dataset.sideCloseWs || "",
      });
      return;
    }
    if (ev.target.closest("[data-act=live-more]")) {
      ev.preventDefault();
      liveRevealTarget = null;
      liveAll = !liveAll;
      store.set("liveAll", liveAll);
      renderSessions();
      return;
    }
    handleSideWorkerClick(ev);
  });
  $("#rail-live")?.addEventListener("click", (ev) => {
    if (ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || ev.button !== 0) return;
    const a = ev.target.closest("a.sr-agent[data-rail-pane]");
    if (!a) return;
    const worker = a.dataset.railWorker || "";
    const paneId = a.dataset.railPane || "";
    if (!worker && !paneId) return;
    ev.preventDefault();
    // Rail click also marks the pane seen.
    if (paneId) markHerdSeenForPane(paneId);
    openWorkerFromAnywhere({ worker, paneId });
  });
  $("#recent-add-btn")?.addEventListener("click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    drawerShell().closeSidebarOverlay();
    openLauncher({ mode: "agent" });
  });
  $("#shell-add-btn")?.addEventListener("click", (e) => {
    e.preventDefault();
    e.stopPropagation();
    drawerShell().closeSidebarOverlay();
    openLauncher({ mode: "shell" });
  });
  $("#rail-peers")?.addEventListener("click", () => openPeerModal("auto"));
  $("#nav-peers")?.addEventListener("click", () => openPeerModal("auto"));
  $("#recent-list").addEventListener("click", (ev) => {
    if (ev.target.closest("[data-act=recent-expand]")) {
      ev.preventDefault();
      extAll = !extAll; store.set("extAll", extAll);
      renderExt();
      return;
    }
    if (ev.target.closest("[data-act=recent-find-clear]")) {
      ev.preventDefault();
      closeRecentFind({ refocusBtn: false });
      return;
    }
    handleSideWorkerClick(ev);
  });
  async function openExt(id, restore = null) {
    closeExt();
    extCur = id;
    if (id.startsWith("h:")) return openHist(id.slice(2), restore);
    const el = $("#x-thread");
    el._msgs = null;
    el._restore = restore && !restore.atBottom ? restore : null;
    primeThread(el, "x:" + id);
    resetEarlier(el, (c) => `/api/external/${encodeURIComponent(id)}/earlier?before=${c}`);
    extSoonN = 0;
    if (!ext.some((e) => e.id === id)) void loadExternal();
    renderExtHead();
    const mine = () => view === "ext" && extCur === id;
    // Reconnect SSE automatically while preserving on-screen content.
    let tries = 0, received = false;
    const connect = () => {
      const es = extStream = openES(`/api/external/${encodeURIComponent(id)}/chat`);
      const here = () => mine() && extStream === es;
      const show = (msgs) => {
        keepThread("x:" + id, msgs);
        drawThread(msgs, el, tx("ext.noMsgsYet", "这个会话还没有消息。"));
        extWorking();
      };
      // Finite snapshot read while remote stream warms up.
      const fallback = setTimeout(async () => {
        if (received || !here()) return;
        if (el.querySelector(".thread-skel")) el.innerHTML = `<div class="thread-empty">${esc(tx("ext.readingRemote", "正在读取远端会话记录…"))}</div>`;
        try {
          const p = await api(`/api/external/${encodeURIComponent(id)}/snapshot`, { timeout: 12000 });
          if (!received && here() && Array.isArray(p.msgs)) show(applyPatch(el, p));
        } catch {
          if (!received && here() && !el._msgs) el.innerHTML = `<div class="thread-empty">${esc(tx("ext.waitingStream", "暂时读不到会话记录，正在等待实时连接…"))}</div>`;
        }
      }, 4000);
      es.addEventListener("meta", (ev) => {
        if (!here()) return;
        tries = 0; extSoonN = 0;
        if (!ext.some((e) => e.id === id)) loadExternal();
        if (!JSON.parse(ev.data).structured) {
          received = true;
          clearTimeout(fallback);
          el.innerHTML = `<div class="thread-empty">${esc(tx("ext.notFoundRec", "还没有找到这个会话的记录。"))}</div>`;
        }
      });
      el._redraw = () => { if (here()) show(threadMsgs(el)); };
      es.addEventListener("patch", (ev) => {
        if (!here()) return;
        received = true;
        clearTimeout(fallback);
        show(applyPatch(el, JSON.parse(ev.data)));
      });
      es.addEventListener("messages", (ev) => { // an older computer
        if (!here()) return;
        received = true;
        clearTimeout(fallback);
        el._msgs = null; el._older = null;
        show(JSON.parse(ev.data));
      });
      es.addEventListener("gone", () => {
        if (!here()) return;
        clearTimeout(fallback);
        if (el.querySelector(".thread-skel")) el.innerHTML = `<div class="thread-empty">${esc(tx("ext.endedEmpty", "这个会话已经结束了。"))}</div>`;
        closeExt();
        renderExtHead(true);
      });
      es.onerror = () => {
        if (!here() || es.readyState !== EventSource.CLOSED) return;
        if (++tries > 20) { renderExtHead(true); return; }
        if (!el._msgs && !el.querySelector(".msg")) el.innerHTML = `<div class="thread-empty">${esc(tx("ext.retryingConn", "连不上那台电脑，正在重试…"))}</div>`;
        setTimeout(() => { if (here()) connect(); }, Math.min(1000 * tries, 5000));
      };
    };
    connect();
  }
  $("#x-takeover").addEventListener("click", async () => {
    if (extCur?.startsWith("h:")) return continueHist(extCur.slice(2));
    const e = ext.find((x) => x.id === extCur);
    if (!e) return;
    const app = e.app || tx("ext.otherTerm", "另一个终端");
    if (e.live && !confirm(tx("ext.takeoverConfirm", "接管「{name}」？\n\n会先结束 {app} 里的这个 {kind} 进程（相当于按 Ctrl-C），然后在 herdr 里用同一个会话继续。{app} 那边会回到命令行。", { name: extName(e), app, kind: KIND_LABEL[e.kind] || e.kind }))) return;
    const b = $("#x-takeover");
    const prevLabel = b.textContent;
    b.disabled = true; b.textContent = e.live ? tx("ext.takingOver", "接管中…") : tx("common.starting", "启动中…");
    try {
      const r = await api(`/api/external/${encodeURIComponent(e.id)}/takeover`, { body: {} });
      toast(e.live ? tx("ext.takenOverToast", "已在 herdr 里接管") : tx("ext.continuedToast", "已在 herdr 里继续"));
      ext = ext.filter((x) => x.id !== e.id);
      renderExt();
      replaceHash("#/p/" + encodeURIComponent(r.pane_id));
      route();
    } catch (err) {
      toast(err.message, "attn");
      b.disabled = false;
    } finally { b.textContent = prevLabel; }
  });

  // ───────────────────────────── preferences (per device, in localStorage)
  const ACCENTS = [
    ["amber", "暖琥珀"],
    ["cobalt", "钴蓝"],
    ["pine", "松绿"],
    ["ink", "纯黑白"],
  ];
  const VALID_ACCENTS = new Set(ACCENTS.map(([v]) => v));
  const prefs = {
    lang: () => (window.CollieI18n ? window.CollieI18n.getPref() : store.get("lang", "auto")),
    theme: () => store.get("theme", "system"),
    accent: () => {
      const v = store.get("accent", "amber");
      return VALID_ACCENTS.has(v) ? v : "amber";
    },
    text: () => store.get("text", "normal"),
    sendKey: () => store.get("sendKey", "enter"),
    notify: () => store.get("notify", true),
    sound: () => store.get("sound", true),
    fold: () => store.get("fold", true),
    devMode: () => !!store.get("devMode", false),
  };
  const darkMQ = matchMedia("(prefers-color-scheme: dark)");
  const THEME_BG_LIGHT = "#ffffff";
  const THEME_BG_DARK = "#111113";
  function syncThemeColor(t, dark) {
    const color = dark ? THEME_BG_DARK : THEME_BG_LIGHT;
    const metas = $$('meta[name="theme-color"]');
    if (!metas.length) return color;
    if (t === "system" && metas.length >= 2) {
      const lightMeta = metas.find((m) => m.dataset?.themeColor === "light") || metas[0];
      const darkMeta = metas.find((m) => m.dataset?.themeColor === "dark") || metas[1];
      lightMeta.setAttribute("media", "(prefers-color-scheme: light)");
      lightMeta.content = THEME_BG_LIGHT;
      darkMeta.setAttribute("media", "(prefers-color-scheme: dark)");
      darkMeta.content = THEME_BG_DARK;
      for (const m of metas) {
        if (m !== lightMeta && m !== darkMeta) {
          m.setAttribute("media", "not all");
          m.content = color;
        }
      }
      return color;
    }
    metas.forEach((m, i) => {
      if (i === 0) {
        m.removeAttribute("media");
        m.content = color;
      } else {
        m.setAttribute("media", "not all");
        m.content = color;
      }
    });
    return color;
  }
  function applyLook() {
    const root = document.documentElement;
    const t = prefs.theme(), a = prefs.accent(), x = prefs.text();
    if (t === "system") delete root.dataset.theme; else root.dataset.theme = t;
    if (a === "amber") delete root.dataset.accent; else root.dataset.accent = a;
    if (x === "normal") delete root.dataset.text; else root.dataset.text = x;
    const cs = $('meta[name="color-scheme"]');
    if (cs) cs.content = t === "light" || t === "dark" ? t : "light dark";
    const dark = t === "dark" || (t === "system" && darkMQ.matches);
    syncThemeColor(t, dark);
    dispatchEvent(new Event("collie:theme"));
  }
  darkMQ.addEventListener("change", applyLook);
  addEventListener("storage", (ev) => {
    if (!ev.key || ev.key === "collie.theme" || ev.key === "collie.accent" || ev.key === "collie.text") {
      applyLook();
      if (view === "prefs") renderPrefs();
    }
    if (!ev.key || ev.key === "collie.devMode") {
      syncDevModeUI();
      if (view === "prefs") renderPrefs();
    }
  });
  applyLook();

  function parsePrefsHashTab(h) {
    const s = String(h || "");
    if (!s.startsWith("#/prefs?")) return "";
    try {
      const raw = (new URLSearchParams(s.slice(8)).get("tab") || "").trim().toLowerCase();
      return ["collie", "notify", "appearance"].includes(raw) ? raw : "";
    } catch { return ""; }
  }
  function normalizePrefsTab(t) {
    return ["collie", "notify", "appearance"].includes(t) ? t : "collie";
  }
  let prefsTab = normalizePrefsTab(store.get("prefsTab", "collie"));
  let prefsSettingsSeq = 0;
  function syncPrefsTabsUI(activeTab = prefsTab) {
    const btns = $$("#prefs-tabs button");
    for (const b of btns) {
      const on = b.dataset.prefsTab === activeTab;
      b.classList.toggle("on", on);
      b.setAttribute?.("aria-selected", on ? "true" : "false");
      b.tabIndex = on ? 0 : -1;
    }
    const body = $("#prefs-body");
    if (body && typeof body.querySelectorAll === "function") {
      body.querySelectorAll(".prefs-panel[data-prefs-panel]").forEach((p) => {
        p.hidden = p.dataset.prefsPanel !== activeTab;
      });
    }
  }
  function setPrefsTab(t) {
    const next = normalizePrefsTab(t);
    if (prefsTab === next && $("#prefs-body")?._prefsRendered) {
      syncPrefsTabsUI(next);
      return;
    }
    prefsTab = next;
    store.set("prefsTab", prefsTab);
    if (location.hash.startsWith("#/prefs?")) replaceHash("#/prefs");
    syncPrefsTabsUI(prefsTab);
    const body = $("#prefs-body");
    if (body && body.scrollTop) {
      markProgrammaticScroll();
      body.scrollTop = 0;
    }
    if (!body?._prefsRendered) renderPrefs();
    if ((prefsTab === "collie" || prefsTab === "notify") && !autoCache.settings?.data) {
      openPrefs();
    }
  }
  const prefsTabsEl = $("#prefs-tabs");
  if (prefsTabsEl) {
    syncPrefsTabsUI(prefsTab);
    prefsTabsEl.addEventListener("click", (e) => {
      const btn = e.target.closest("button[data-prefs-tab]");
      if (!btn) return;
      setPrefsTab(btn.dataset.prefsTab);
      btn.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    });
    prefsTabsEl.addEventListener("keydown", (e) => {
      const btns = $$("#prefs-tabs button");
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
      btns[next].click?.();
    });
  }
  function openPrefs(restore = null) {
    prefsTab = normalizePrefsTab(prefsTab);
    syncPrefsTabsUI(prefsTab);
    renderPrefs(restore);
    const seq = ++prefsSettingsSeq;
    const warm = autoCache.settings?.data;
    const body = $("#prefs-body");
    if (!pluginCatalogByMachine.has("")) {
      loadAgentPlugins("", false).then(() => {
        if (view === "prefs" && autoCache.settings?.data) patchSettingsPluginsInPlace($("#prefs-body"), autoCache.settings.data);
      }).catch(() => {});
    }
    fetchSettingsCached().then((r) => {
      if (seq !== prefsSettingsSeq || view !== "prefs" || !r?.settings) return;
      const wm = r.settings.worker_machine || "";
      if (wm && !pluginCatalogByMachine.has(wm)) {
        loadAgentPlugins(wm, false).then(() => {
          if (view === "prefs" && autoCache.settings?.data) patchSettingsPluginsInPlace($("#prefs-body"), autoCache.settings.data);
        }).catch(() => {});
      }
      const nextSig = computeSettingsSig(r);
      if (!warm || body?._prefsSettingsSig !== nextSig) {
        renderPrefs();
      }
    }).catch(() => {});
  }

  function renderPrefs(restore = null) {
    const body = $("#prefs-body");
    if (!body) return;
    prefsTab = normalizePrefsTab(prefsTab);
    syncPrefsTabsUI(prefsTab);
    const env = notifyEnvState();
    const mac = /Mac|iPhone|iPad/.test(navigator.platform);
    const devOn = prefs.devMode();
    const langPref = prefs.lang();
    const setData = autoCache?.settings?.data || null;
    const setSig = setData ? computeSettingsSig(setData) : "";
    const machines = (state.machines || [{ id: "", name: tx("common.localMachine", "本机"), local: true, online: state.ok }]);
    const machSig = machines.map((m) => `${m.id}:${m.alias || m.name}:${m.online ? 1 : 0}`).join(",");
    const sig = [
      curLang(), prefsTab, langPref, prefs.theme(), prefs.accent(), prefs.text(), mode, prefs.sendKey(), prefs.fold(), devOn ? 1 : 0,
      env.active ? 1 : 0, env.supported ? 1 : 0, env.warn ? 1 : 0, env.text, mac ? 1 : 0,
      prefs.sound() ? 1 : 0,
      `id:${identityProfile.rev}:${identityProfile.loaded ? 1 : 0}`,
      `set:${setSig}`, `m:${machSig}`,
    ].join("|");
    if (body._prefsSig === sig && body._prefsRendered) {
      if (restore) restoreSimpleScroll(body, restore);
      return;
    }
    body._prefsSig = sig;
    body._prefsSettingsSig = setSig;
    body._prefsRendered = true;
    const seg = (key, cur, opts) => `<div class="seg" data-pref="${key}">${opts.map(([v, label]) =>
      `<button type="button" data-v="${v}" class="${v === cur ? "on" : ""}">${label}</button>`).join("")}</div>`;
    const langSeg = (cur) => `<div class="seg" role="radiogroup" aria-label="${esc(tx("prefs.lang", "语言"))}" data-pref="lang">${[
      ["auto", esc(tx("prefs.langAuto", "自动"))],
      ["zh", '<span lang="zh-CN">简体中文</span>'],
      ["en", '<span lang="en">English</span>'],
    ].map(([v, label]) =>
      `<button type="button" role="radio" aria-checked="${v === cur}" tabindex="${v === cur ? "0" : "-1"}" data-v="${v}" class="${v === cur ? "on" : ""}">${label}</button>`).join("")}</div>`;
    const accentPick = (cur) => `<div class="accent-pick" role="radiogroup" aria-label="${esc(tx("prefs.accent", "点睛色"))}" data-pref="accent">${ACCENTS.map(([v, label]) =>
      `<button type="button" class="accent-opt${v === cur ? " on" : ""}" role="radio" aria-checked="${v === cur}" tabindex="${v === cur ? "0" : "-1"}" data-v="${v}"><span class="accent-dot ${v}" aria-hidden="true"></span><span>${esc(tx("prefs.accent." + v, label))}</span></button>`).join("")}</div>`;
    const sw = (key, on, disabled = false) => `<button type="button" class="switch" role="switch" aria-checked="${on}" data-pref="${key}"${disabled ? " disabled" : ""}></button>`;
    const row = (title, sub, ctl, warn = false) => `<div class="pref"><div class="pl"><b>${title}</b>${sub ? `<small${warn ? ' class="pref-hint-warn"' : ""}>${sub}</small>` : ""}</div>${ctl}</div>`;
    const notifyCtl = env.active
      ? `<div class="pref-ctls"><button type="button" class="btn small ghost pref-test-btn" data-act="test-notify">${esc(tx("prefs.testBtn", "测试"))}</button>${sw("notify", true)}</div>`
      : sw("notify", false, !env.supported);
    const s = setData?.settings || null;
    const colliePanelHtml = setData
      ? settingsCollieHTML(setData)
      : `<div class="card set-sec"><p class="panel-intro">${esc(tx("common.loading", "读取中…"))}</p></div>`;
    const notifyLevelVal = s?.notify_level === "normal" ? "normal" : "quiet";
    const notifyChanParts = [];
    if (s?.notify_lark) notifyChanParts.push("lark-cli");
    if (s?.notify_webhook) notifyChanParts.push("Webhook");
    const notifyChanSummary = notifyChanParts.length
      ? tx("prefs.notifyChanActive", "已启用：{list}", { list: notifyChanParts.join(" · ") })
      : tx("prefs.notifyChanNone", "暂未配置外部推送渠道，可在「自动化 → 接入」添加飞书或 Webhook");
    const notifyPanelHtml = `<div class="prefs">
      <div class="card"><div class="card-h">${esc(tx("prefs.notify", "通知"))}</div>
        ${row(esc(tx("prefs.browserNotify", "浏览器通知")), esc(env.text), notifyCtl, env.warn)}
        ${row(esc(tx("prefs.sound", "消息提示音")), esc(tx("prefs.soundSub", "Collie 有新回复、agent 完成或需要你确认时「叮咚」一声；仅对本设备生效")), `<div class="pref-ctls"><button type="button" class="btn small ghost pref-test-btn" data-act="test-sound">${esc(tx("prefs.soundTest", "试听"))}</button>${sw("sound", prefs.sound())}</div>`)}
        ${row(esc(tx("set.notifyWhenLabel", "什么时候推送")), esc(tx("set.notifyWhenHelp", "你正开着 Collie 的网页时不推")),
          `<select id="prefs-notify-level" class="prefs-sel" aria-label="${esc(tx("set.notifyWhenLabel", "什么时候推送"))}">
            <option value="quiet"${notifyLevelVal === "quiet" ? " selected" : ""}>${esc(tx("set.notifyQuiet", "只在需要你时"))}</option>
            <option value="normal"${notifyLevelVal === "normal" ? " selected" : ""}>${esc(tx("set.notifyNormal", "也推送 Collie 的回复"))}</option>
          </select>`)}
      </div>
      <div class="card"><div class="card-h">${esc(tx("prefs.channelsTitle", "外部推送与移动端"))}</div>
        ${row(esc(tx("prefs.channelsLabel", "飞书 / Webhook 通知渠道")), esc(notifyChanSummary),
          `<button type="button" class="btn small" data-go-tab="integrations" data-go-adv="1">${esc(tx("prefs.manageChannels", "前往配置"))}</button>`)}
        ${row(esc(tx("nudge.sheetTitle", "在手机上接着看")), esc(tx("nudge.sheetSub", "合上电脑后，随时用手机查看进展或拍板确认。")),
          `<button type="button" class="btn small ghost" data-act="open-mobile-connect">${esc(tx("prefs.pairPhone", "手机扫码配对"))}</button>`)}
      </div>
    </div>`;
    // #t17083 restrained personalization card: nickname + cropped avatar.
    const idName = identityProfile.assistant_name || "";
    const idMax = identityProfile.max_name_runes || 32;
    const identityCardHtml = `<div class="card" id="prefs-identity-card">
      <div class="card-h">${esc(tx("prefs.identity", "个性化"))}</div>
      <p class="id-card-sub">${esc(tx("identity.cardSub", "昵称与头像会出现在主聊天、思考状态和好狗友名片里；留空即使用默认边牧"))}</p>
      <div class="id-card">
        <div class="id-avatar-col">
          <div class="id-av-preview" id="id-av-preview">${identityPreviewImgHTML()}</div>
          <input type="file" id="id-avatar-file" accept="image/png,image/jpeg,image/webp" hidden>
          <button type="button" class="btn small" id="id-upload-btn" data-identity-act="upload">${esc(tx("identity.upload", "上传头像"))}</button>
          <button type="button" class="btn small ghost" data-identity-act="restore">${esc(tx("identity.restoreDefault", "恢复默认边牧"))}</button>
          <div class="id-field-err" id="id-avatar-err" role="alert"></div>
        </div>
        <div class="id-name-col">
          <label class="id-name-label" for="id-name-input">${esc(tx("identity.nameLabel", "昵称"))}</label>
          <div class="id-name-row">
            <input type="text" id="id-name-input" class="id-name-input" maxlength="64" autocomplete="off"
              placeholder="${esc(tx("identity.namePlaceholder", "Collie"))}" value="${esc(idName)}">
            <span class="id-char-cnt" id="id-name-cnt">${runeCount(idName)}/${idMax}</span>
          </div>
          <small class="id-name-hint">${esc(tx("identity.nameHint", "留空使用默认名 Collie，最多 {max} 个字符", { max: idMax }))}</small>
          <div class="id-field-err" id="id-name-err" role="alert"></div>
          <button type="button" class="btn small primary" data-identity-act="save-name">${esc(tx("identity.saveName", "保存昵称"))}</button>
          <small class="id-avatar-hint">${esc(tx("identity.avatarHint", "选择图片后自动居中裁剪为 128×128；仅接受 PNG / JPEG / WebP，服务端解码后不超过 64KB"))}</small>
        </div>
      </div>
    </div>`;
    const onlineCnt = machines.filter((m) => (m.local ? state.ok : m.online)).length;
    const devSummary = machines.length > 1
      ? tx("side.machinesOnline", "{online}/{total} 台电脑在线", { online: onlineCnt, total: machines.length })
      : (onlineCnt > 0 ? tx("side.localOnline", "本机在线") : tx("side.herdrUnavailable", "herdr 不可用"));
    const appearancePanelHtml = `<div class="prefs">
      ${identityCardHtml}
      <div class="card"><div class="card-h">${esc(tx("prefs.appearance", "外观"))}</div>
        ${row(esc(tx("prefs.lang", "语言")), esc(tx("prefs.langSub", "自动时跟随系统语言，切换后立即生效")), langSeg(langPref))}
        ${row(esc(tx("prefs.theme", "主题")), esc(tx("prefs.themeSub", "跟随系统时，设备切到深色模式这里也跟着变")), seg("theme", prefs.theme(), [["system", `<span class="theme-swatch system"></span>${esc(tx("prefs.themeSystem", "跟随系统"))}`], ["light", `<span class="theme-swatch light"></span>${esc(tx("prefs.themeLight", "浅色"))}`], ["dark", `<span class="theme-swatch dark"></span>${esc(tx("prefs.themeDark", "深色"))}`]]))}
        ${row(esc(tx("prefs.accent", "点睛色")), esc(tx("prefs.accentSub", "仅用于未读、待处理圆点与告警等少数提醒")), accentPick(prefs.accent()))}
        ${row(esc(tx("prefs.text", "对话文字")), "", seg("text", prefs.text(), [["small", esc(tx("prefs.textSmall", "小"))], ["normal", esc(tx("prefs.textNormal", "标准"))], ["large", esc(tx("prefs.textLarge", "大"))]]))}
      </div>
      <div class="card"><div class="card-h">${esc(tx("prefs.chat", "对话"))}</div>
        ${row(esc(tx("prefs.sendKey", "发送消息")), esc(tx("prefs.sendKeySub", "另一种按法用来换行；Shift+Enter 总是换行")), seg("sendKey", prefs.sendKey(), [["enter", "Enter"], ["mod", mac ? "⌘ Enter" : "Ctrl Enter"]]))}
        ${row(esc(tx("prefs.fold", "折叠连续的工具步骤")), esc(tx("prefs.foldSub", "超过 3 步时收成一行，只露出最后一步")), sw("fold", prefs.fold()))}
      </div>
      <div class="card"><div class="card-h">${esc(tx("dev.title", "设备"))}</div>
        ${row(esc(tx("side.devicesConn", "设备与连接")), esc(devSummary), `<a class="btn small" href="#/devices">${esc(tx("prefs.manageDevices", "管理设备与配对"))}</a>`)}
      </div>
      <div class="card"><div class="card-h">${esc(tx("prefs.dev", "开发者"))}</div>
        ${row(esc(tx("prefs.devMode", "开发者模式")), esc(tx("prefs.devModeSub", "在工作会话中显示底层终端屏幕与原始日志视图")), sw("devMode", devOn))}
        ${devOn ? row(esc(tx("prefs.defaultView", "打开 agent 时默认视图")), esc(tx("prefs.defaultViewSub", "对话：从会话记录整理的消息；屏幕：终端原样；日志：自动换行的滚动输出")), seg("mode2", mode, [["chat", esc(tx("worker.modeChat", "对话"))], ["screen", esc(tx("worker.modeScreen", "屏幕"))], ["log", esc(tx("worker.modeLog", "日志"))]])) : ""}
      </div>
      <div class="card"><div class="card-h">${esc(tx("prefs.auth", "登录状态"))}</div>
        ${row(esc(tx("prefs.logout", "退出登录")), esc(tx("prefs.logoutSub", "清除当前浏览器的登录凭证，下次需要重新配对或输入访问令牌")), `<button type="button" class="btn small danger-ghost" data-act="logout">${esc(tx("prefs.logout", "退出登录"))}</button>`)}
      </div>
    </div>`;
    body.innerHTML = `
      <div class="prefs-panel" data-prefs-panel="collie"${prefsTab === "collie" ? "" : " hidden"}>${colliePanelHtml}</div>
      <div class="prefs-panel" data-prefs-panel="notify"${prefsTab === "notify" ? "" : " hidden"}>${notifyPanelHtml}</div>
      <div class="prefs-panel" data-prefs-panel="appearance"${prefsTab === "appearance" ? "" : " hidden"}>${appearancePanelHtml}</div>`;
    if (setData) {
      const form = $("#prefs-settings-form");
      if (form) bindSettings(form);
    }
    if (restore) restoreSimpleScroll(body, restore);
  }
  $("#prefs-body").addEventListener("submit", (e) => {
    if (e.target?.id === "prefs-settings-form") {
      e.preventDefault();
      e.target._autoSave?.flush();
    }
  });
  $("#prefs-body").addEventListener("change", async (e) => {
    if (e.target?.id === "prefs-notify-level") {
      const nextLevel = e.target.value === "normal" ? "normal" : "quiet";
      try {
        const cur = ((await fetchSettingsCached()) || {}).settings || {};
        const res = await api("/api/super/settings", { body: { settings: { ...cur, notify_level: nextLevel } } });
        if (res?.settings) {
          cacheSettingsData(res, true);
          // 通知级别在这里保存，而「Collie 与派活」面板的 autosave 闭包仍握着旧快照；
          // 同步进所有存活的 base，避免下一次 autosave 把这次保存静默回写覆盖。
          noteSettingsSaved(res.settings);
        }
        toast(tx("common.saved", "已保存"));
      } catch (err) {
        toast(err.message, "attn");
      }
    }
  });
  $("#prefs-body").addEventListener("click", async (e) => {
    const goTabBtn = e.target.closest("button[data-go-tab]");
    if (goTabBtn) {
      autoTab = normalizeAutoTab(goTabBtn.dataset.goTab);
      store.set("autoTab", autoTab);
      location.hash = "#/auto";
      if (goTabBtn.dataset.goAdv) {
        const openAdvFold = (tries) => {
          const d = $("#int-adv-fold");
          if (d) {
            d.open = true;
            loadLarkStatus("#int-adv-lark-who", "integrations", false);
          } else if (tries < 25) {
            setTimeout(() => openAdvFold(tries + 1), 100);
          }
        };
        setTimeout(() => openAdvFold(0), 60);
      }
      return;
    }
    const memBtn = e.target.closest('button[data-act="mem-export"], button[data-act="mem-import"]');
    if (memBtn) {
      if (memBtn.dataset.act === "mem-export") exportMemoryZipUI(memBtn);
      else if (memBtn.dataset.act === "mem-import" && memImportFile) { memImportFile.value = ""; memImportFile.click(); }
      return;
    }
    const link = e.target.closest("a[data-auto-tab]");
    if (link) autoTab = link.dataset.autoTab;
    const b = e.target.closest(".seg[data-pref] button, .accent-pick[data-pref] button, button.switch[data-pref]");
    if (!b || b.disabled) return;
    if (b.classList.contains("switch")) {
      const key = b.dataset.pref, on = b.getAttribute("aria-checked") !== "true";
      if (key === "notify" && on) {
        const env = notifyEnvState();
        if (!env.supported) { toast(env.text, "attn"); renderPrefs(); return; }
        if (env.permission === "denied") {
          toast(tx("notify.denied", "已被浏览器拦截，请在地址栏左侧站点设置中重新开启"), "attn");
          renderPrefs();
          return;
        }
        if (env.permission !== "granted") {
          let p = "denied";
          try { p = await Notification.requestPermission(); } catch { p = "denied"; }
          if (p !== "granted") {
            toast(p === "denied" ? tx("notify.denied", "已被浏览器拦截，请在地址栏左侧站点设置中重新开启") : tx("notify.notAllowed", "浏览器没有允许通知"), "attn");
            renderPrefs();
            return;
          }
        }
      }
      store.set(key, on);
      if (key === "devMode") syncDevModeUI();
    } else {
      const key = b.closest("[data-pref]").dataset.pref, v = b.dataset.v;
      if (key === "lang") {
        if (window.CollieI18n) window.CollieI18n.setLang(v);
        else store.set("lang", v);
      } else if (key === "mode2") {
        setMode(v);
      } else {
        store.set(key, v);
      }
      if (key === "theme" || key === "accent" || key === "text") applyLook();
      if (key === "sendKey") syncThreadComposerHint();
    }
    renderPrefs();
  });

  // ── #t17083 identity card: nickname save / avatar crop-upload / reset ──
  $("#prefs-body").addEventListener("click", async (e) => {
    const actEl = e.target.closest?.("[data-identity-act]");
    if (!actEl || !$("#prefs-identity-card")) return;
    const act = actEl.dataset.identityAct;
    const nameErr = $("#id-name-err");
    const avErr = $("#id-avatar-err");
    if (nameErr) nameErr.textContent = "";
    if (avErr) avErr.textContent = "";
    if (act === "upload") {
      $("#id-avatar-file")?.click();
      return;
    }
    if (act === "restore") {
      actEl.disabled = true;
      try {
        await saveIdentityPatch({ reset: true });
        toast(tx("identity.resetToast", "已恢复默认昵称与头像"));
      } catch (err) {
        if (avErr) avErr.textContent = identityErrorText(err);
      } finally {
        actEl.disabled = false;
      }
      return;
    }
    if (act === "save-name") {
      const input = $("#id-name-input");
      const name = (input?.value || "").trim();
      const max = identityProfile.max_name_runes || 32;
      if (runeCount(name) > max) {
        if (nameErr) nameErr.textContent = tx("identity.errNameTooLong", "昵称最多 {max} 个字符", { max });
        return;
      }
      actEl.disabled = true;
      try {
        await saveIdentityPatch({ assistant_name: name });
        toast(tx("identity.nameSavedToast", "昵称已保存"));
      } catch (err) {
        if (nameErr) nameErr.textContent = identityErrorText(err);
      } finally {
        actEl.disabled = false;
      }
    }
  });
  $("#prefs-body").addEventListener("change", async (e) => {
    const fi = e.target;
    if (!fi || fi.id !== "id-avatar-file") return;
    const file = fi.files && fi.files[0];
    fi.value = ""; // allow re-selecting the same file
    if (!file) return;
    const avErr = $("#id-avatar-err");
    if (avErr) avErr.textContent = "";
    const btn = $("#id-upload-btn");
    if (btn) { btn.disabled = true; btn.textContent = tx("identity.uploading", "处理中…"); }
    try {
      const dataUrl = await processAvatarFile(file);
      const prev = $("#id-av-preview");
      if (prev) {
        prev.innerHTML = `<img src="${esc(dataUrl)}" alt="${esc(tx("identity.avatarPreviewAlt", "当前 Collie 头像预览"))}" class="av-bitmap">`;
      }
      await saveIdentityPatch({ assistant_avatar: dataUrl });
      toast(tx("identity.avatarSavedToast", "头像已保存"));
    } catch (err) {
      if (avErr) avErr.textContent = identityErrorText(err);
      const prev = $("#id-av-preview");
      if (prev) prev.innerHTML = identityPreviewImgHTML();
    } finally {
      const b = $("#id-upload-btn");
      if (b) { b.disabled = false; b.textContent = tx("identity.upload", "上传头像"); }
    }
  });
  $("#prefs-body").addEventListener("input", (e) => {
    const input = e.target;
    if (!input || input.id !== "id-name-input") return;
    const cnt = $("#id-name-cnt");
    const n = runeCount(input.value);
    const max = identityProfile.max_name_runes || 32;
    if (cnt) {
      cnt.textContent = `${n}/${max}`;
      cnt.classList.toggle("is-over", n > max);
    }
    const nameErr = $("#id-name-err");
    if (nameErr && n <= max) nameErr.textContent = "";
  });

  $("#prefs-body").addEventListener("keydown", (e) => {
    const group = e.target.closest('.accent-pick[role="radiogroup"], .seg[data-pref="lang"][role="radiogroup"]');
    if (!group) return;
    const opts = [...group.querySelectorAll('button[role="radio"]')];
    const idx = opts.indexOf(e.target.closest('button[role="radio"]'));
    if (idx < 0 || !opts.length) return;
    let next = -1;
    if (e.key === "ArrowRight" || e.key === "ArrowDown") next = (idx + 1) % opts.length;
    else if (e.key === "ArrowLeft" || e.key === "ArrowUp") next = (idx - 1 + opts.length) % opts.length;
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = opts.length - 1;
    if (next < 0) return;
    e.preventDefault();
    const prefKey = group.dataset.pref;
    const v = opts[next].dataset.v;
    if (prefKey === "lang") {
      if (window.CollieI18n) window.CollieI18n.setLang(v);
      else store.set("lang", v);
      renderPrefs();
      $(`.seg[data-pref="lang"] button[data-v="${CSS.escape(v)}"]`, $("#prefs-body"))?.focus();
    } else {
      store.set("accent", v);
      applyLook();
      renderPrefs();
      $(`.accent-pick[data-pref="accent"] button[data-v="${CSS.escape(v)}"]`, $("#prefs-body"))?.focus();
    }
  });

  // ───────────────────────────── devices
  let devTimer;
  let devAddr = store.get("pairAddr", "");
  let pairing = { browser: null, machine: null }; // {code, expires}
  let devPayload = null; // last /api/devices payload, for rename cell defaults

  const devRename = { key: "", draft: "", busy: false, timer: 0 };
  const DEV_RENAME_PENCIL_SVG = `<svg class="dev-rename-pencil" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>`;
  const devRenameKey = (kind, id) => kind + ":" + (id || "");
  function devRenameParseKey(key) {
    const i = String(key).indexOf(":");
    return { kind: key.slice(0, i), id: key.slice(i + 1) };
  }
  // Current {name (raw default), alias} for a rename row from the last payload.
  function devRowInfo(kind, id) {
    const r = devPayload;
    if (!r) return { name: "", alias: "" };
    if (kind === "hub") return { name: r.hub?.name || "", alias: r.hub?.alias || "" };
    const d = (r.devices || []).find((x) => x.id === id);
    return d ? { name: d.name || "", alias: d.alias || "" } : { name: "", alias: "" };
  }
  function devRowDisplay(kind, id) {
    const info = devRowInfo(kind, id);
    return String(info.alias || "").trim() || info.name || "";
  }
  function devNameCellHTML(kind, id, name, alias) {
    const key = devRenameKey(kind, id);
    const raw = String(name || "");
    const al = String(alias || "").trim();
    const display = al || raw;
    if (devRename.key === key) {
      const draft = devRename.draft != null ? devRename.draft : display;
      return `<form class="dev-rename-form" data-dev-rename-form="${esc(key)}">
        <input type="text" class="dev-rename-input" data-dev-rename-input="${esc(key)}" maxlength="40" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false"
          aria-label="${esc(tx("dev.renameInputAria", "自定义显示名，留空恢复默认名"))}"
          placeholder="${esc(tx("dev.renamePlaceholder", "留空使用默认名：{name}", { name: raw }))}"
          value="${esc(draft)}">
      </form>`;
    }
    const title = al
      ? tx("dev.renameRawTitle", "自定义名 · 原始名称：{name}（点击修改）", { name: raw })
      : tx("dev.renameNameTitle", "点击修改显示名");
    return `<button type="button" class="dev-name${al ? " is-aliased" : ""}" data-dev-rename="${esc(key)}"
      title="${esc(title)}" aria-label="${esc(tx("dev.renameAria", "修改显示名：{name}", { name: display }))}">
      <span class="dev-name-text">${esc(display)}</span>${DEV_RENAME_PENCIL_SVG}
    </button>`;
  }
  function devFocusRenameInput() {
    const inp = $("#devices-body")?.querySelector?.(".dev-rename-input");
    if (inp) { inp.focus?.(); if (typeof inp.select === "function") inp.select(); }
    return inp;
  }
  function devFocusRenameTrigger(key) {
    const btn = $("#devices-body")?.querySelector?.(`[data-dev-rename="${key}"]`);
    btn?.focus?.();
  }
  // Flush previous inline editor before opening another.
  async function startDevRename(key) {
    clearTimeout(devRename.timer);
    devRename.timer = 0;
    if (devRename.key && devRename.key !== key) {
      await commitDevRename(devRename.key, true);
      if (devRename.key) return; // previous save failed and kept its editor
    }
    const { kind, id } = devRenameParseKey(key);
    devRename.key = key;
    devRename.draft = devRowDisplay(kind, id);
    devRename.busy = false;
    await loadDevices();
    if (devRename.key === key) devFocusRenameInput();
  }
  function cancelDevRename(key) {
    if (devRename.key !== key) return;
    clearTimeout(devRename.timer);
    devRename.timer = 0;
    devRename.key = "";
    devRename.draft = "";
    devRename.busy = false;
    loadDevices().then(() => devFocusRenameTrigger(key));
  }
  async function commitDevRename(key, save) {
    if (!devRename.key || devRename.key !== key || devRename.busy) return;
    clearTimeout(devRename.timer);
    devRename.timer = 0;
    const body = $("#devices-body");
    const inp = body?.querySelector?.(".dev-rename-input");
    if (inp && inp.dataset.devRenameInput !== key) return;
    const { kind, id } = devRenameParseKey(key);
    const info = devRowInfo(kind, id);
    const hadAlias = !!String(info.alias || "").trim();
    const next = String(inp?.value != null ? inp.value : (devRename.draft || "")).trim();

    // Esc / explicit cancel: revert without a request.
    if (!save) { cancelDevRename(key); return; }
    // Empty input with no existing alias, or unchanged display: just close.
    if (next === "" && !hadAlias) { cancelDevRename(key); return; }
    if (next && next === (hadAlias ? String(info.alias).trim() : info.name)) {
      cancelDevRename(key);
      return;
    }

    devRename.busy = true;
    devRename.draft = next;
    if (inp) inp.disabled = true;
    const url = kind === "device"
      ? `/api/devices/${encodeURIComponent(id)}/rename`
      : "/api/machine/rename";
    const payload = kind === "device" ? { alias: next } : { id, alias: next };
    try {
      await api(url, { body: payload });
      devRename.key = "";
      devRename.draft = "";
      devRename.busy = false;
      toast(next === "" ? tx("dev.renameClearedToast", "已恢复默认名称") : tx("dev.renamedToast", "显示名已更新"));
      // Sync updated alias into shared machine state.
      try { setLocalState(await api("/api/state")); renderSide(); } catch {}
      await loadDevices();
    } catch (err) {
      devRename.busy = false;
      devRename.draft = next; // remember the attempted value for a later repaint
      // Keep draft in mounted editor for retry/Esc.
      if (inp && inp.isConnected) {
        inp.disabled = false;
        inp.focus?.();
        if (typeof inp.select === "function") inp.select();
      } else {
        await loadDevices();
        if (devRename.key === key) devFocusRenameInput();
      }
      toast(err.message || tx("dev.renameFailed", "改名失败，请重试"), "attn");
    }
  }

  let devOpenRAF = 0;
  function openDevices(restore = null) {
    clearInterval(devTimer);
    if (devOpenRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(devOpenRAF);
      devOpenRAF = 0;
    }
    const body = $("#devices-body");
    if (restore) restoreSimpleScroll(body, restore);
    if (body?._devRendered && typeof requestAnimationFrame === "function") {
      devOpenRAF = requestAnimationFrame(() => {
        devOpenRAF = 0;
        if (view === "devices") loadDevices(null);
      });
    } else {
      loadDevices(restore);
    }
    devTimer = setInterval(() => loadDevices(), 5000);
  }

  async function newCode(kind) {
    const r = await api("/api/pair/new", { body: { kind } });
    pairing[kind] = { code: r.code, expires: new Date(r.expires).getTime() };
    return r;
  }

  const pairFlash = { browser: "", machine: "" }; // transient inline status line
  const pairFlashTimer = { browser: 0, machine: 0 };
  const pairRecon = { browser: null, machine: null }; // in-flight dedupe

  function pairFlashSet(kind, msg) {
    pairFlash[kind] = msg || "";
    if (pairFlashTimer[kind]) { clearTimeout(pairFlashTimer[kind]); pairFlashTimer[kind] = 0; }
    if (msg) {
      pairFlashTimer[kind] = setTimeout(() => {
        pairFlash[kind] = "";
        const el = document.querySelector(`[data-pair-status="${kind}"]`);
        if (el) el.textContent = "";
      }, 9000);
    }
  }

  async function reconcilePairKind(kind) {
    const cur = pairing[kind];
    if (!cur || !cur.code) return cur;
    if (pairRecon[kind]) return pairRecon[kind];
    pairRecon[kind] = (async () => {
      try {
        const st = await api(`/api/pair/status?code=${encodeURIComponent(cur.code)}`);
        if (pairing[kind]?.code !== cur.code) return pairing[kind]; // a manual rotate won the race
        if (st.state === "active") return cur;
        const reason = st.state === "expired"
          ? tx("dev.pairAutoExpired", "配对码已过期，已自动生成新码")
          : tx("dev.pairAutoUsed", "上一个配对码已被使用，已自动生成新码");
        await newCode(kind);
        pairFlashSet(kind, reason);
        return pairing[kind];
      } catch {
        return cur;
      } finally {
        pairRecon[kind] = null;
      }
    })();
    return pairRecon[kind];
  }

  // Manual 「换一个」: always mint a fresh code and tell the user inline.
  async function rotatePairKind(kind) {
    await newCode(kind);
    pairFlashSet(kind, tx("dev.pairRegenDone", "已生成新的配对码"));
  }

  const left = (p) => { const s = Math.max(0, Math.round((p.expires - Date.now()) / 1000)); return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`; };

  // Synced upgrade controls across online machines.
  const INSTALL = "curl -fsSL https://lihuanyu0w0.github.io/collie/install.sh | sh -s --";
  const isOld = (have, latest) => {
    const p = (v) => /^v\d+\.\d+\.\d+$/.test(v || "") ? v.slice(1).split(".").map(Number) : null;
    const a = p(have), b = p(latest);
    if (!a || !b) return false;
    for (let i = 0; i < 3; i++) if (a[i] !== b[i]) return a[i] < b[i];
    return false;
  };
  const UPDATE_REQUEST_TIMEOUT_MS = 185_000;
  const getUpdateReqOpts = () => ({
    body: {},
    timeout: UPDATE_REQUEST_TIMEOUT_MS,
    timeoutMessage: tx("upd.timeout", "更新请求超时（可能下载较慢或网络卡顿），请检查网络后重试或刷新查看版本"),
    networkMessage: tx("upd.network", "连接中断，请检查网络或稍候刷新查看是否已更新"),
  });
  const UPDATE_REQ_OPTS = new Proxy({}, { get(_t, p) { return getUpdateReqOpts()[p]; } });
  const cleanUpdateError = (err) => String(err?.message || tx("upd.failed", "更新失败")).replace(/^(?:更新失败[：:]|Update failed:)\s*/i, "").trim() || tx("upd.failed", "更新失败");
  let versionInfo = { version: "", latest: "", outdated: [], machines: [] };
  let versionRetryT = null, versionRetries = 0;
  const updateFlow = {
    busy: false, phase: "idle", scope: "", targetVersion: "",
    total: 0, index: 0, currentId: null, currentName: "", failedId: "", failedMachine: "", error: "",
    errors: new Map(),
  };
  function resetUpdateFlow(keepErrors = false) {
    updateFlow.busy = false; updateFlow.phase = "idle"; updateFlow.scope = "";
    updateFlow.targetVersion = ""; updateFlow.total = 0; updateFlow.index = 0;
    updateFlow.currentId = null; updateFlow.currentName = "";
    updateFlow.failedId = ""; updateFlow.failedMachine = ""; updateFlow.error = "";
    if (!keepErrors) updateFlow.errors.clear();
  }
  function updateNoteState(id) {
    if (updateFlow.busy && updateFlow.currentId === id) {
      if (updateFlow.phase === "restarting") {
        return { cls: "busy", text: tx("upd.restartingNote", "新版本已就绪，正在重启并等待页面自动刷新…"), alert: false };
      }
      if (updateFlow.phase === "reconnecting") {
        return { cls: "busy", text: tx("upd.reconnectingNote", "节点已更新，正在等待重新上线…"), alert: false };
      }
      const ver = updateFlow.targetVersion || versionInfo.latest || tx("upd.newVersion", "新版本");
      return { cls: "busy", text: tx("upd.downloadingNote", "正在下载并校验 {ver}，完成后自动重启（运行中的 agent 不受影响）…", { ver }), alert: false };
    }
    const err = updateFlow.errors.get(id);
    if (err) return { cls: "error", text: tx("upd.failedWith", "更新失败：{err}", { err }), alert: true };
    return null;
  }
  function updateBtnHtml(id, latest) {
    if (updateFlow.busy && updateFlow.currentId === id) {
      const label = updateFlow.phase === "restarting" ? tx("upd.restarting", "重启中…") : updateFlow.phase === "reconnecting" ? tx("upd.reconnecting", "重连中…") : tx("upd.updating", "更新中…");
      return `<span class="up-spin" aria-hidden="true"></span><span>${esc(label)}</span>`;
    }
    if (updateFlow.errors.has(id)) return esc(latest ? tx("upd.retryTo", "重试更新到 {ver}", { ver: latest }) : tx("upd.retry", "重试更新"));
    return esc(latest ? tx("upd.toVer", "更新到 {ver}", { ver: latest }) : tx("upd.btn", "更新"));
  }
  function outdatedOnlineMachines() {
    const latest = versionInfo.latest;
    if (!latest) return [];
    const byId = new Map();
    for (const m of versionInfo.machines || []) {
      const id = m.local ? "" : (m.id || "");
      byId.set(id, { id, name: m.name || (m.local ? "hub" : id), version: m.version || "", local: !!m.local, online: m.local ? true : !!m.online });
    }
    for (const m of localState.machines || []) {
      const id = m.local ? "" : (m.id || "");
      const prev = byId.get(id);
      byId.set(id, {
        id,
        name: m.name || prev?.name || (m.local ? "hub" : id),
        version: m.local ? (m.version || versionInfo.version || prev?.version || "") : (m.version || prev?.version || ""),
        local: !!m.local,
        online: m.local ? true : !!m.online,
      });
    }
    let out = [];
    if (byId.size) {
      for (const m of byId.values()) {
        if ((m.local || m.online) && isOld(m.version, latest)) out.push(m);
      }
    } else if (versionInfo.outdated?.length) {
      // Backwards-compatible fallback when talking to an older hub without `machines`.
      const names = new Set(versionInfo.outdated);
      if (isOld(versionInfo.version, latest)) out.push({ id: "", name: versionInfo.outdated[0] || "hub", version: versionInfo.version, local: true, online: true });
      for (const m of localState.machines || []) {
        if (!m.local && m.online && names.has(m.name)) out.push({ id: m.id, name: m.name, version: m.version || "", local: false, online: true });
      }
    }
    // Always update remote nodes first so restarting the hub never drops node tunnels.
    out.sort((a, b) => (a.local === b.local ? a.name.localeCompare(b.name) : a.local ? 1 : -1));
    return out;
  }
  function updatePillButtons() {
    return [$("#update-all-btn")].filter(Boolean);
  }
  function renderUpdateEntry() {
    const btns = updatePillButtons();
    if (!btns.length) return;
    const list = outdatedOnlineMachines();
    for (const k of [...updateFlow.errors.keys()]) {
      const m = (versionInfo.machines || []).find((x) => (x.local ? "" : (x.id || "")) === k);
      if (m && versionInfo.latest && !isOld(m.version, versionInfo.latest)) updateFlow.errors.delete(k);
    }
    const latest = updateFlow.targetVersion || versionInfo.latest;
    if (!updateFlow.busy && !list.length) {
      if (updateFlow.phase === "failed" && !updateFlow.errors.size) resetUpdateFlow();
      for (const b of btns) {
        b.hidden = true;
        b.removeAttribute("aria-disabled");
        b.classList.remove("busy", "failed");
      }
      if (typeof chpOpen !== "undefined" && chpOpen) renderCollieHeadPop();
      syncDeviceUpdateButtons();
      return;
    }
    let html = "", tip = "", aria = "", cls = "";
    const busy = updateFlow.busy;
    if (updateFlow.phase === "updating") {
      const step = updateFlow.total > 1 ? ` ${updateFlow.index}/${updateFlow.total}` : "";
      const label = tx("upd.updatingStep", "更新中{step}…", { step });
      html = `<span class="up-spin" aria-hidden="true"></span><span>${esc(label)}</span>`;
      tip = tx("upd.updatingTip", "正在更新 {name}{step}…", { name: updateFlow.currentName, step: step ? ` (${updateFlow.index}/${updateFlow.total})` : "" });
      aria = tx("upd.updatingAria", "{label}，正在更新 {name}", { label, name: updateFlow.currentName });
      cls = "busy";
    } else if (updateFlow.phase === "restarting") {
      html = `<span class="up-spin" aria-hidden="true"></span><span>${esc(tx("upd.restarting", "重启中…"))}</span>`;
      tip = tx("upd.restartingTip", "正在重启 {name}，恢复后自动刷新", { name: updateFlow.currentName || "hub" });
      aria = tx("upd.restartingAria", "重启中…，恢复后自动刷新");
      cls = "busy";
    } else if (updateFlow.phase === "reconnecting") {
      html = `<span class="up-spin" aria-hidden="true"></span><span>${esc(tx("upd.reconnecting", "重连中…"))}</span>`;
      tip = tx("upd.reconnectingTip", "节点已更新，正在等待重连…");
      aria = tx("upd.reconnectingAria", "重连中…，等待节点上线");
      cls = "busy";
    } else if (updateFlow.phase === "failed") {
      html = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/></svg><span>${esc(tx("upd.retry", "重试更新"))}</span>`;
      tip = tx("upd.failedTip", "更新 {name} 失败：{err}（点此重试）", { name: updateFlow.failedMachine || tx("common.device", "设备"), err: updateFlow.error });
      aria = tx("upd.failedAria", "重试更新（{name} 失败：{err}）", { name: updateFlow.failedMachine || tx("common.device", "设备"), err: updateFlow.error });
      cls = "failed";
    } else {
      const names = list.map((m) => m.name).join(curLang() === "en" ? ", " : "、");
      const arrow = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5M6 11l6-6 6 6"/></svg>`;
      html = `${arrow}<span>${esc(tx("upd.toVer", "更新到 {ver}", { ver: latest }))}</span>`;
      tip = tx("upd.allTip", "一键更新到 {ver}（待更新：{names}）", { ver: latest, names });
      aria = tip;
    }
    for (const b of btns) {
      b.hidden = false;
      b.classList.toggle("busy", cls === "busy");
      b.classList.toggle("failed", cls === "failed");
      if (busy) b.setAttribute("aria-disabled", "true"); else b.removeAttribute("aria-disabled");
      b.title = tip;
      b.setAttribute("aria-label", aria);
      if (b.innerHTML !== html) b.innerHTML = html;
    }
    if (typeof chpOpen !== "undefined" && chpOpen) renderCollieHeadPop();
    syncDeviceUpdateButtons();
  }
  function syncDeviceUpdateButtons() {
    if (view !== "devices") return;
    const latest = versionInfo.latest;
    for (const b of $$("#devices-body button[data-update]")) {
      const id = b.dataset.update;
      const isMe = updateFlow.busy && updateFlow.currentId === id;
      b.disabled = updateFlow.busy;
      b.setAttribute("aria-busy", isMe ? "true" : "false");
      const nextHtml = updateBtnHtml(id, latest);
      if (b.innerHTML !== nextHtml) b.innerHTML = nextHtml;
    }
    for (const n of $$("#devices-body [data-update-note]")) {
      const st = updateNoteState(n.dataset.updateNote);
      if (!st) {
        n.hidden = true;
        n.className = "update-note";
        n.removeAttribute("role");
        n.textContent = "";
      } else {
        n.hidden = false;
        n.className = `update-note ${st.cls}`;
        if (st.alert) n.setAttribute("role", "alert"); else n.removeAttribute("role");
        n.textContent = st.text;
      }
    }
  }
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  async function waitForHubRestartAndReload(targetVersion) {
    updateFlow.phase = "restarting";
    renderUpdateEntry();
    await sleep(window.__collieDemo ? 300 : 1200);
    let sawDown = false;
    const maxTries = 60;
    for (let i = 0; i < maxTries; i++) {
      const t = timeoutSignal(5000);
      try {
        const res = await authFetch("/api/version", { cache: "no-store", credentials: "same-origin", signal: t.signal });
        if (res.ok) {
          const wb = res.headers.get("X-Collie-Web");
          const data = await res.json().catch(() => ({}));
          if (sawDown || (data.version && !isOld(data.version, targetVersion)) || (wb && webBuild && wb !== webBuild)) {
            location.reload();
            return true;
          }
        } else if (res.status >= 500) {
          sawDown = true;
        }
      } catch {
        sawDown = true;
      } finally {
        t.clear();
      }
      await sleep(1500);
    }
    updateFlow.busy = false;
    updateFlow.phase = "failed";
    updateFlow.failedId = "";
    updateFlow.failedMachine = updateFlow.currentName || "hub";
    updateFlow.error = tx("upd.waitRestartTimeout", "等待重启恢复超时，请刷新页面或重试");
    updateFlow.errors.set("", updateFlow.error);
    toast(tx("upd.waitRestartToast", "等待 hub 重启恢复超时，请手动刷新页面"), "attn");
    renderUpdateEntry();
    return false;
  }
  async function waitForNodesReconnect(targetVersion) {
    updateFlow.phase = "reconnecting";
    renderUpdateEntry();
    for (let i = 0; i < 16; i++) {
      await sleep(window.__collieDemo ? 200 : 1500);
      await checkUpdates();
      if (!outdatedOnlineMachines().length) {
        resetUpdateFlow();
        renderUpdateEntry();
        if (view === "devices") loadDevices();
        toast(tx("upd.allDoneToast", "已全部更新到 {ver}", { ver: targetVersion }));
        return;
      }
    }
    resetUpdateFlow();
    renderUpdateEntry();
    if (view === "devices") loadDevices();
    toast(tx("upd.triggeredToast", "已触发更新，等待节点重连"));
  }
  async function runUpdateAll() {
    if (updateFlow.busy) return;
    const targets = outdatedOnlineMachines();
    if (!targets.length) { await checkUpdates(); return; }
    const targetVersion = versionInfo.latest;
    updateFlow.busy = true;
    updateFlow.phase = "updating";
    updateFlow.scope = "all";
    updateFlow.targetVersion = targetVersion;
    updateFlow.total = targets.length;
    updateFlow.index = 0;
    updateFlow.currentId = null;
    updateFlow.currentName = "";
    updateFlow.failedId = "";
    updateFlow.failedMachine = "";
    updateFlow.error = "";
    renderUpdateEntry();
    let restartedHub = false;
    let updatedAnyRemote = false;
    for (let i = 0; i < targets.length; i++) {
      const m = targets[i];
      updateFlow.index = i + 1;
      updateFlow.currentId = m.id;
      updateFlow.currentName = machineDisplay(m);
      updateFlow.errors.delete(m.id);
      renderUpdateEntry();
      try {
        const qs = m.id ? "?" + new URLSearchParams({ machine: m.id }) : "";
        const r = await api("/api/update" + qs, UPDATE_REQ_OPTS);
        if (m.local) {
          if (!r.latest) {
            restartedHub = true;
            await waitForHubRestartAndReload(r.version || targetVersion);
            return;
          }
        } else {
          updatedAnyRemote = true;
          // Give the remote node's self-exec a moment before touching the hub.
          if (!r.latest && i + 1 < targets.length && targets[i + 1].local) {
            await sleep(window.__collieDemo ? 150 : 1000);
          }
        }
      } catch (err) {
        const msg = cleanUpdateError(err);
        updateFlow.busy = false;
        updateFlow.phase = "failed";
        updateFlow.failedId = m.id;
        updateFlow.failedMachine = machineDisplay(m);
        updateFlow.error = msg;
        updateFlow.errors.set(m.id, msg);
        toast(tx("upd.machineFailed", "更新 {name} 失败：{msg}", { name: machineDisplay(m), msg }), "attn");
        renderUpdateEntry();
        checkUpdates();
        return;
      }
    }
    if (!restartedHub) {
      if (updatedAnyRemote) {
        await waitForNodesReconnect(targetVersion);
      } else {
        resetUpdateFlow();
        await checkUpdates();
        if (view === "devices") loadDevices();
        toast(tx("upd.alreadyLatest", "全端已是最新版本"));
      }
    }
  }
  for (const b of updatePillButtons()) b.addEventListener("click", runUpdateAll);

  async function checkUpdates() {
    clearTimeout(versionRetryT);
    if (isLoginVisible()) return;
    try {
      const r = await api("/api/version");
      versionInfo = {
        version: r.version || "",
        latest: r.latest || "",
        outdated: Array.isArray(r.outdated) ? r.outdated : [],
        machines: Array.isArray(r.machines) ? r.machines : [],
      };
      if (r.latest) {
        versionRetries = 0;
      } else if (versionRetries < 6) {
        versionRetries++;
        versionRetryT = setTimeout(checkUpdates, 5000);
      }
      renderUpdateEntry();
    } catch {}
  }
  setInterval(checkUpdates, 30 * 60 * 1000);
  // Which agents a computer has: nothing when not known (an older node).
  const agentsTag = (list) => !Array.isArray(list) ? ""
    : list.length ? `<span title="${esc(tx("dev.agentsInstalledTitle", "这台电脑上装了的 agent"))}">${list.map((k) => esc(AGENT_LABEL[k] || k)).join(" · ")}</span>`
      : `<span class="tag attn" title="${esc(tx("dev.noAgentsTitle", "找不到 claude、codex、agy、doubao、cursor-agent、pi、omp 命令：装一个，再重连这台电脑"))}">${esc(tx("dev.noAgentsTag", "没装 agent"))}</span>`;
  const HERDR_MIN_VER = "0.9.0";
  const HERDR_UPGRADE_CMD = "curl -fsSL https://herdr.dev/install.sh | sh";
  const parseSemverParts = (v) => {
    const m = String(v || "").trim().match(/^v?(\d+)\.(\d+)(?:\.(\d+))?/i);
    return m ? [Number(m[1]), Number(m[2]), Number(m[3] || 0)] : null;
  };
  const isHerdrOld = (have, minVer = HERDR_MIN_VER) => {
    const a = parseSemverParts(have);
    const b = parseSemverParts(minVer || HERDR_MIN_VER);
    if (!a || !b) return false;
    for (let i = 0; i < 3; i++) {
      if (a[i] !== b[i]) return a[i] < b[i];
    }
    return false;
  };
  const herdrVerTag = (have, minVer = HERDR_MIN_VER) => !have || !isHerdrOld(have, minVer) ? ""
    : `<span class="tag attn" title="${esc(tx("dev.herdrOldTitle", "当前 herdr {have} 低于推荐基线 {min}+，请升级以避免 Codex 启动吞指令", { have, min: minVer }))}">herdr ${esc(have)} → ${esc(minVer)}+</span>`;
  const herdrUpgradeRow = (have, minVer = HERDR_MIN_VER) => {
    if (!have || !isHerdrOld(have, minVer)) return "";
    return `<div class="update-cmd"><p class="pair-hint">${esc(tx("dev.herdrOldRow", "herdr {have} 偏旧（需 {min}+），在这台电脑上运行以升级：", { have, min: minVer }))}</p><div class="code"><span>${esc(HERDR_UPGRADE_CMD)}</span><button class="icon-btn" data-copy="${esc(HERDR_UPGRADE_CMD)}" title="${esc(tx("common.copy", "复制"))}"><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div></div>`;
  };
  const verTag = (have, latest, cmd) => !have ? "" : isOld(have, latest)
    ? `<span class="tag attn" title="${esc(tx("dev.updateCmdTitle", "更新：{cmd}", { cmd }))}">${esc(have)} → ${esc(latest)}</span>` : `<span>${esc(have)}</span>`;
  const updateRow = (have, latest, cmd, note, id, name) => {
    if (!isOld(have, latest)) return "";
    const busy = updateFlow.busy;
    const isMe = busy && updateFlow.currentId === id;
    const st = updateNoteState(id);
    const noteHtml = st
      ? `<div class="update-note ${st.cls}" data-update-note="${esc(id)}"${st.alert ? ' role="alert"' : ""}>${esc(st.text)}</div>`
      : `<div class="update-note" data-update-note="${esc(id)}" hidden></div>`;
    return `<div class="update-cmd"><p class="pair-hint">${esc(tx("upd.newVerRow", "有新版本 {ver}。", { ver: latest }))}<button class="btn small primary" data-update="${esc(id)}" data-name="${esc(name)}" aria-busy="${isMe ? "true" : "false"}"${busy ? " disabled" : ""}>${updateBtnHtml(id, latest)}</button></p>${noteHtml}<p class="pair-hint muted">${esc(tx("upd.manualFallback", "如果自动更新失败或需要手动安装，在这台电脑上运行{note}：", { note: note ? ` (${note})` : "" }))}</p><div class="code"><span>${esc(cmd)}</span><button class="icon-btn" data-copy="${esc(cmd)}" title="${esc(tx("common.copy", "复制"))}"><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div></div>`;
  };

  async function loadDevices(restore = null) {
    if (isLoginVisible()) return;
    const body = $("#devices-body");
    const keepTop = !restore && body.clientHeight > 0 ? { scrollTop: body.scrollTop, atBottom: body.scrollHeight - body.scrollTop - body.clientHeight <= AT_BOTTOM_PX } : null;
    let r;
    try { r = await api("/api/devices"); } catch (err) { body.innerHTML = `<p class="panel-intro">${esc(err.message)}</p>`; return; }
    devPayload = r;
    if (view !== "devices") return;
    if (r.latest && r.latest !== versionInfo.latest) {
      versionInfo.latest = r.latest;
      if (r.hub?.version) versionInfo.version = r.hub.version;
      checkUpdates();
    }
    const addrs = r.addresses || [];
    if (!addrs.includes(devAddr)) devAddr = addrs[0] || location.origin;
    await Promise.all([reconcilePairKind("browser"), reconcilePairKind("machine")]);
    const fresh = (k) => pairing[k] && pairing[k].expires - Date.now() > 15000;
    if (!fresh("browser")) await newCode("browser").catch(() => {});
    const pb = pairing.browser;
    const phoneURL = pb ? `${devAddr}/?pair=${pb.code}` : "";
    const pm = fresh("machine") ? pairing.machine : null;
    const nodeCmd = pm ? `collie node --hub ${devAddr} --code ${pm.code}` : "";
    const installCmd = pm ? `curl -fsSL https://lihuanyu0w0.github.io/collie/install.sh | sh -s -- node --hub ${devAddr} --code ${pm.code}` : "";
    const machines = r.devices.filter((d) => d.kind === "machine");
    const browsers = r.devices.filter((d) => d.kind !== "machine");
    const dispName = (d) => String(d?.alias || "").trim() || d?.name || "";
    const hubDisplay = String(r.hub?.alias || "").trim() || r.hub?.name || "";
    const addrSel = addrs.length > 1 ? `<label class="addr-pick">${esc(tx("dev.addrLabel", "用这个地址"))}<select id="dev-addr" data-pick="compact">${addrs.map((a) => `<option ${a === devAddr ? "selected" : ""}>${esc(a)}</option>`).join("")}</select></label>` : "";
    const keepOpen = (pickOpen && pickOpen.id === "dev-addr") || document.activeElement?.id === "dev-addr" || document.activeElement?.closest?.("#add-hub");
    if (keepOpen) return; // don't redraw under an open select or a half-typed form
    const devSig = JSON.stringify({
      r,
      devAddr,
      pbCode: pb?.code || "",
      pmCode: pm?.code || "",
      pbFlash: pairFlash.browser,
      pmFlash: pairFlash.machine,
      hubs: hubs.map((h) => [h.key, h.name, h.url, !!remote.get(h.key)?.online]),
      upBusy: updateFlow.busy,
      upPhase: updateFlow.phase,
      upCur: updateFlow.currentId,
      upErrs: [...updateFlow.errors.entries()],
      // Exclude live draft from paint signature to preserve composition.
      renameKey: devRename.key,
    });
    if (body._devSig === devSig && body._devRendered) {
      const bLeft = body.querySelector('[data-pair-left="browser"]');
      if (bLeft && pb) setText(bLeft, left(pb));
      const mLeft = body.querySelector('[data-pair-left="machine"]');
      if (mLeft && pm) setText(mLeft, left(pm));
      if (restore) restoreSimpleScroll(body, restore);
      return;
    }
    const typed = [...document.querySelectorAll("#add-hub input")].map((i) => i.value);
    body._devSig = devSig;
    body._devRendered = true;

    $("#devices-body").innerHTML = `
      <p class="panel-intro">${tx("dev.introHtml", "Collie 适合放在一台常开的开发机上当 hub：手机、平板和浏览器只连 hub；你的 Mac 等电脑运行 <code>collie node</code> 主动连上来，hub 就能在上面开 agent、看对话、处理确认。不用开端口，也不需要 SSH。")}</p>

      <div class="pair-grid">
        <div class="card pair-card">
          <div class="card-h">${esc(tx("dev.pairPhoneTitle", "连接手机或平板"))}</div>
          <div class="qr-wrap">${pb ? `<img class="qr" alt="${esc(tx("dev.pairQrAlt", "配对二维码"))}" src="/api/qr?text=${encodeURIComponent(phoneURL)}">` : ""}</div>
          <p class="pair-hint">${tx("dev.pairPhoneHintHtml", '用相机扫一下，在浏览器里打开即可，之后可「添加到主屏幕」。<b data-pair-left="browser">{left}</b> 内有效，只能用一次。', { left: pb ? left(pb) : "" })}</p>
          <div class="code"><span>${esc(phoneURL)}</span><button class="icon-btn" data-copy="${esc(phoneURL)}" title="${esc(tx("common.copy", "复制"))}"><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div>
          <p class="pair-status${pairFlash.browser ? " is-flash" : ""}" data-pair-status="browser" role="status" aria-live="polite">${esc(pairFlash.browser)}</p>
          <button type="button" class="btn ghost small pair-regen" data-pair-regen="browser"><svg viewBox="0 0 24 24" width="13" height="13" aria-hidden="true"><path d="M20 12a8 8 0 1 1-2.34-5.66M20 4v4h-4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>${esc(tx("dev.pairRegen", "换一个"))}</button>
          ${addrSel}
        </div>

        <div class="card pair-card">
          <div class="card-h">${esc(tx("dev.pairMachineTitle", "连接一台电脑"))}</div>
          <p class="pair-hint">${esc(tx("dev.pairMachineIntro", "在那台电脑（macOS / Linux / WSL2）上运行下面命令，自动下载预编译程序、补装 herdr 并注册后台服务常驻："))}</p>
          ${pm ? `<div class="code big"><span>${esc(installCmd)}</span><button class="icon-btn" data-copy="${esc(installCmd)}" title="${esc(tx("common.copy", "复制"))}"><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div>
               <p class="pair-hint">${esc(tx("dev.pairMachineInstalled", "已经装了 collie 的话："))}</p>
               <div class="code"><span>${esc(nodeCmd)}</span><button class="icon-btn" data-copy="${esc(nodeCmd)}" title="${esc(tx("common.copy", "复制"))}"><svg viewBox="0 0 24 24"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg></button></div>
               <p class="pair-hint">${tx("dev.pairMachineValidHtml", '<b data-pair-left="machine">{left}</b> 内有效，只能用一次。之后它会自动重连。', { left: left(pm) })}</p>
               <p class="pair-status${pairFlash.machine ? " is-flash" : ""}" data-pair-status="machine" role="status" aria-live="polite">${esc(pairFlash.machine)}</p>
               <button type="button" class="btn ghost small pair-regen" data-pair-regen="machine"><svg viewBox="0 0 24 24" width="13" height="13" aria-hidden="true"><path d="M20 12a8 8 0 1 1-2.34-5.66M20 4v4h-4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>${esc(tx("dev.pairRegen", "换一个"))}</button>`
             : `<button class="btn primary small" id="new-node-code">${esc(tx("dev.pairMachineGenBtn", "生成连接命令"))}</button>`}
          <p class="pair-hint muted">${esc(tx("dev.pairMachineNetHint", "需要这台电脑能访问上面的地址（同一内网或 VPN）。"))}</p>
        </div>
      </div>

      <div class="card"><div class="card-h">${esc(tx("dev.computersTitle", "电脑"))}</div><ul class="rows">
        <li class="row dev-row">
          <span class="dot ${r.hub.herdr ? "online" : "offline"}"></span>
          <div><div class="meta">${devNameCellHTML("hub", "", r.hub.name, r.hub.alias)}<span class="tag">hub</span>${verTag(r.hub.version, r.latest, INSTALL + " hub")}${r.hub.herdr ? herdrVerTag(r.hub.herdr_version, r.hub.min_herdr_version || HERDR_MIN_VER) : ""}${agentsTag(r.hub.agents)}${r.hub.herdr ? "" : `<span>${esc(tx("dev.hubNoHerdr", "没检测到 herdr，这台只当 hub 用"))}</span>`}</div><div class="text mono">${esc(tilde(r.hub.home))}</div>${updateRow(r.hub.version, r.latest, INSTALL + " hub", tx("dev.hubUpdateNote", "装 hub 时加过 --url 等参数的话照样带上"), "", hubDisplay)}${r.hub.herdr ? herdrUpgradeRow(r.hub.herdr_version, r.hub.min_herdr_version || HERDR_MIN_VER) : ""}</div>
          <span class="right">${r.hub.herdr ? esc(tx("common.online", "在线")) : ""}</span></li>
        ${machines.map((d) => `<li class="row dev-row">
          <span class="dot ${d.online ? "online" : "offline"}"></span>
          <div><div class="meta">${devNameCellHTML("machine", d.id, d.name, d.alias)}<span>${esc(d.os || "")}</span>${verTag(d.version, r.latest, INSTALL + " node")}${d.online ? herdrVerTag(d.herdr_version, r.hub.min_herdr_version || HERDR_MIN_VER) : ""}${d.online ? agentsTag(d.agents) : ""}<span>${esc(d.online ? tx("common.online", "在线") : tx("dev.offlineLastSeen", "离线 · 上次 {time}", { time: when(d.last_seen) }))}</span></div><div class="text mono">${esc(d.home ? tilde(d.home) : "")}</div>${updateRow(d.version, r.latest, INSTALL + " node", "", d.id, dispName(d))}${d.online ? herdrUpgradeRow(d.herdr_version, r.hub.min_herdr_version || HERDR_MIN_VER) : ""}</div>
          <button class="btn ghost small" data-del-dev="${esc(d.id)}" data-name="${esc(dispName(d))}">${esc(tx("common.remove", "移除"))}</button></li>`).join("")}
      </ul></div>

      <div class="card"><div class="card-h">${esc(tx("dev.otherHubsTitle", "其他 hub"))}</div>
        <p class="pair-hint">${esc(tx("dev.otherHubsDesc", "别的网络里的 Collie hub（云电脑、家里的电脑）。和这台 hub 不通也没关系：只要这个浏览器能打开它，它的会话就会出现在侧栏里。"))}</p>
        <ul class="rows">${hubs.map((h) => { const on = remote.get(h.key)?.online; return `<li class="row dev-row">
          <span class="dot ${on ? "online" : "offline"}"></span>
          <div><div class="meta"><b>${esc(h.name)}</b><span>${esc(on ? tx("common.online", "在线") : tx("dev.unreachable", "连不上"))}</span></div><div class="text mono">${esc(h.url)}</div></div>
          <button class="btn ghost small" data-del-hub="${esc(h.key)}" data-name="${esc(h.name)}">${esc(tx("common.remove", "移除"))}</button></li>`; }).join("")}
        </ul>
        <form id="add-hub" class="hub-add">
          <input name="link" required autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false" placeholder="${esc(tx("dev.addHubLinkPh", "粘贴那个 hub「设备 → 连接手机或平板」里的链接"))}">
          <input name="name" autocomplete="off" placeholder="${esc(tx("dev.addHubNamePh", "叫它什么（可选）"))}">
          <button class="btn primary small">${esc(tx("common.add", "添加"))}</button>
        </form>
        <p class="pair-hint muted">${esc(tx("dev.addHubVerHint", "那个 hub 也要是 v0.2.4 以后的版本。"))}</p>
      </div>

      <div class="card"><div class="card-h">${esc(tx("dev.browsersTitle", "手机和浏览器"))}</div><ul class="rows">
        ${browsers.length ? browsers.map((d) => `<li class="row dev-row">
          <span class="dot unknown"></span>
          <div><div class="meta">${devNameCellHTML("device", d.id, d.name, d.alias)}${d.current ? `<span class="tag">${esc(tx("dev.currentTag", "当前"))}</span>` : ""}<span>${esc(tx("dev.recentSeen", "最近 {time}", { time: when(d.last_seen) }))}</span></div></div>
          <button class="btn ghost small" data-del-dev="${esc(d.id)}" data-name="${esc(dispName(d))}">${esc(tx("common.remove", "移除"))}</button></li>`).join("")
        : `<li class="empty-row">${esc(tx("dev.browsersEmpty", "还没有配对过的手机。用访问令牌登录的浏览器不在这里列出。"))}</li>`}
      </ul></div>`;
    document.querySelectorAll("#add-hub input").forEach((i, n) => { i.value = typed[n] || ""; });
    if (restore) restoreSimpleScroll(body, restore);
    else if (keepTop && !keepTop.atBottom) { markProgrammaticScroll(); body.scrollTop = keepTop.scrollTop; }
  }

  $("#devices-body").addEventListener("change", (e) => {
    if (e.target.id === "dev-addr") { devAddr = e.target.value; store.set("pairAddr", devAddr); e.target.blur(); loadDevices(); }
  });
  $("#devices-body").addEventListener("submit", async (e) => {
    if (e.target.id !== "add-hub") return;
    e.preventDefault();
    const f = e.target, btn = f.querySelector("button");
    let u;
    try { u = new URL(f.link.value.trim()); } catch { toast(tx("dev.errBadUrl", "链接不对：要以 http:// 或 https:// 开头"), "attn"); return; }
    const code = u.searchParams.get("pair");
    if (!code) { toast(tx("dev.errNoPair", "链接里没有配对码（?pair=…），在那个 hub 的「设备」页复制「连接手机或平板」下面的链接"), "attn"); return; }
    const url = (u.origin + u.pathname).replace(/\/+$/, "");
    if (url === location.origin) { toast(tx("dev.errSameHub", "这就是当前这个 hub"), "attn"); return; }
    if (location.protocol === "https:" && u.protocol === "http:") { toast(tx("dev.errMixedProto", "这个页面是 https，浏览器不让它连 http 的 hub"), "attn"); return; }
    btn.disabled = true;
    try {
      let res;
      try {
        res = await fetch(url + "/api/pair", { method: "POST", headers: { "Content-Type": "application/json" }, credentials: "omit",
          body: JSON.stringify({ code, kind: "browser", name: "hub " + location.host, want_token: true }) });
      } catch { throw new Error(tx("dev.errCantReach", "这个浏览器连不上 {url}（或者它还是旧版本，不允许跨站访问）", { url })); }
      const d = await res.json().catch(() => ({}));
      if (!res.ok || !d.token) throw new Error(d.error || (res.ok ? tx("dev.errOldHub", "那个 hub 是旧版本，先升级到 v0.2.4") : res.statusText));
      const key = "h" + Math.random().toString(36).slice(2, 8);
      const name = f.name.value.trim().slice(0, 30) || u.hostname.split(".")[0];
      const next = [...hubs, { key, name, url, token: d.token }];
      hubs = (await api("/api/hubs", { body: { hubs: next } })).hubs;
      f.reset();
      toast(tx("dev.addedHub", "已添加 {name}", { name }));
      await loadHubs();
      setTimeout(loadExternal, 1500);
      loadDevices();
    } catch (err) { toast(err.message, "attn"); }
    finally { btn.disabled = false; }
  });
  $("#devices-body").addEventListener("click", async (e) => {
    const b = e.target.closest("button");
    if (!b) return;
    try {
      if (b.dataset.copy) { await copy(b.dataset.copy); toast(tx("common.copied", "已复制")); }
      else if (b.dataset.devRename) { await startDevRename(b.dataset.devRename); }
      else if (b.id === "new-node-code") { await newCode("machine"); loadDevices(); }
      else if (b.dataset.pairRegen) {
        const kind = b.dataset.pairRegen === "machine" ? "machine" : "browser";
        b.disabled = true;
        try {
          await rotatePairKind(kind);
          loadDevices();
        } finally { b.disabled = false; }
      }
      else if (b.dataset.update !== undefined) {
        if (updateFlow.busy) return;
        const id = b.dataset.update, name = b.dataset.name || (id || "hub");
        updateFlow.busy = true;
        updateFlow.phase = "updating";
        updateFlow.scope = "single";
        updateFlow.targetVersion = versionInfo.latest;
        updateFlow.total = 1;
        updateFlow.index = 1;
        updateFlow.currentId = id;
        updateFlow.currentName = name;
        updateFlow.failedId = "";
        updateFlow.failedMachine = "";
        updateFlow.error = "";
        updateFlow.errors.delete(id);
        renderUpdateEntry();
        try {
          const qs = id ? "?" + new URLSearchParams({ machine: id }) : "";
          const r = await api("/api/update" + qs, UPDATE_REQ_OPTS);
          if (!id && !r.latest) {
            toast(tx("upd.updatedRestarting", "已更新到 {ver}，正在重启", { ver: r.version }));
            await waitForHubRestartAndReload(r.version || versionInfo.latest);
            return;
          }
          toast(r.latest ? tx("upd.alreadyLatestOne", "已经是最新版") : tx("upd.updatedRestarting", "已更新到 {ver}，正在重启", { ver: r.version }));
          if (id && !r.latest) {
            await waitForNodesReconnect(r.version || versionInfo.latest);
          } else {
            resetUpdateFlow();
            await checkUpdates();
            loadDevices();
          }
        } catch (err) {
          const msg = cleanUpdateError(err);
          updateFlow.busy = false;
          updateFlow.phase = "failed";
          updateFlow.failedId = id;
          updateFlow.failedMachine = name;
          updateFlow.error = msg;
          updateFlow.errors.set(id, msg);
          renderUpdateEntry();
          toast(tx("upd.machineFailed", "更新 {name} 失败：{msg}", { name, msg }), "attn");
          checkUpdates();
        }
      }
      else if (b.dataset.delHub) {
        if (!confirm(tx("dev.rmHubConfirm", "不再显示「{name}」的会话？那个 hub 本身不受影响。", { name: b.dataset.name }))) return;
        hubs = (await api("/api/hubs", { body: { hubs: hubs.filter((h) => h.key !== b.dataset.delHub) } })).hubs;
        await loadHubs(); loadExternal(); loadHistory(); loadDevices();
      }
      else if (b.dataset.delDev) {
        const rk = devRename.key ? devRenameParseKey(devRename.key) : null;
        if (rk && rk.id === b.dataset.delDev) {
          clearTimeout(devRename.timer);
          devRename.timer = 0;
          devRename.key = "";
          devRename.draft = "";
          devRename.busy = false;
        }
        if (!confirm(tx("dev.rmDevConfirm", "移除「{name}」？它需要重新配对才能再连进来。", { name: b.dataset.name }))) return;
        await api(`/api/devices/${encodeURIComponent(b.dataset.delDev)}/delete`, { body: {} });
        loadDevices();
      }
    } catch (err) { toast(err.message, "attn"); }
  });

  $("#devices-body").addEventListener("submit", async (e) => {
    const form = e.target.closest?.("[data-dev-rename-form]");
    if (!form) return;
    e.preventDefault();
    const key = form.dataset.devRenameForm;
    const inp = form.querySelector(".dev-rename-input");
    const ime = trackIME(inp);
    if (isIMEComposing(e, ime)) return; // let the IME confirm the composition
    await commitDevRename(key, true);
  });
  $("#devices-body").addEventListener("keydown", (e) => {
    const inp = e.target?.closest?.(".dev-rename-input");
    if (!inp) return;
    const key = inp.dataset.devRenameInput;
    const ime = trackIME(inp);
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      cancelDevRename(key);
      return;
    }
    if (e.key === "Enter" && (isIMEComposing(e, ime) || isPostCompositionSafariEnter(e, ime))) {
      e.preventDefault();
    }
  });
  $("#devices-body").addEventListener("focusout", (e) => {
    const inp = e.target?.closest?.(".dev-rename-input");
    if (!inp) return;
    const key = inp.dataset.devRenameInput;
    clearTimeout(devRename.timer);
    devRename.timer = setTimeout(() => { commitDevRename(key, true); }, 80);
  });

  // Clipboard API needs a secure context; plain-http LAN addresses fall back.
  async function copy(text) {
    if (!await copyText(text)) throw new Error(tx("common.copyFailed", "复制失败"));
  }

