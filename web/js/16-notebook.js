  // ───────────────────────────── Unified Minimalist Right Floating Side Card（「小本本」）
  const NOTES_COMPACT_PLANS = 2, NOTES_COMPACT_FILES = 2, NOTES_COMPACT_TIMERS = 1, THREADS_COMPACT_ACTIVE = 3;
  const NOTES_TABS = ["threads", "pins"], NOTES_REF_KEYS = ["plans", "files", "timers"];
  const NP_ICON_EXPAND = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M14 4h6v6M10 20H4v-6M20 4l-6.5 6.5M4 20l6.5-6.5"/></svg>';
  const NP_ICON_SHRINK = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 14h6v6M20 10h-6V4M14 10l6.5-6.5M10 14l-6.5 6.5"/></svg>';
  const notesPane = $("#notes-pane"), notesScrim = $("#notes-scrim"), notesBtn = $("#open-notes-btn");
  const npTabsEl = $("#np-tabs"), npTabThreadsBtn = $("#np-tab-threads"), npTabPinsBtn = $("#np-tab-pins");
  const npSecTasksEl = $("#np-sec-tasks"), npPanelThreadsEl = $("#np-panel-threads"), npPanelPinsEl = $("#np-panel-pins");
  const npThreadsMoreEl = $("#np-threads-more"), npPinsMoreEl = $("#np-pins-more");
  const npExpBtn = $("#np-exp-btn");
  const npSecPlansEl = $("#np-sec-plans"), npPlansCountEl = $("#np-plans-count"), npPlansMoreEl = $("#np-plans-more");
  const npPlansListEl = $("#np-plans-list"), npPlansTreeEl = $("#np-plans-tree"), npPlansGroupsEl = $("#np-plans-groups"), npPlansFootEl = $("#np-plans-foot");
  const npDateEl = $("#np-date"), npHeadEl = $("#np-head"), npBodyEl = $("#np-body"), npRefEl = $("#np-ref");
  const thPopList = $("#collie-threads-list");

  function normalizeNotesTab(v) { return v === "pins" ? "pins" : "threads"; }
  const normalizeSidePanePref = (v) => (v === "pins") ? "pins" : (v === "threads" || v === "notes") ? "threads" : v === "none" ? "none" : "";
  let sidePanePref = normalizeSidePanePref(store.get("sidePane", "")) || (store.get("notesClosed", false) ? "none" : "threads");
  var sidePaneActiveMode = sidePanePref === "pins" ? "pins" : "threads";
  let notebookData = null, notebookFetching = false, notebookRefreshTimer = 0, notebookLastRefreshSig = "";
  let _nbLoadSettled = false, _nbInitialLoadArmed = false, _nbFetchSeq = 0, _nbFetchPromise = null, _nbFetchStartedAt = 0;
  let threadsExpanded = false, _npHasExtraThreads = false, _npHasExtraPlans = false;
  var notesExpanded = false, _npHasExtraPins = false, _lastNotesDrawerMode = null, _nbTaskStuckCount = 0;
  let _npRefExtras = { plans: 0, files: 0, timers: 0 }, _npPlansMoreDoneOnly = false, _lastCollieTopH = 0, _lastNotebookRenderKey = "", _lastNbTasksKey = "";
  let _lastNbDateSig = "", _lastNbPlansSig = "", _lastNbFilesSig = "", _lastNbTimersSig = "", _lastNbColdLoading = false;
  function isNotebookColdLoading() {
    return !notebookData && (notebookFetching || _nbInitialLoadArmed);
  }
  function armNotebookColdLoad() {
    if (!notebookData && !_nbLoadSettled) _nbInitialLoadArmed = true;
  }
  function needsNotebookWarmup() {
    return !notebookData && !notebookFetching && !_nbLoadSettled;
  }
  function warmNotebook() {
    if (!notebookData && !notebookFetching) loadNotebook(false);
  }
  const notesExpandedTasks = new Set();
  const notesCollapsedTasks = new Set();
  function isAdHocNotebookTask(tk) {
    return Boolean(tk && (tk.ad_hoc === true || tk.kind === "ad_hoc" || (!tk.kind && String(tk.id || "").startsWith("w:"))));
  }
  function isTaskOpen(id) {
    const k = String(id || "").trim();
    if (!k) return false;
    return isNotebookExpanded() ? !notesCollapsedTasks.has(k) : notesExpandedTasks.has(k);
  }
  function taskProgressRatio(done, doing, total, state, hasRunning = false) {
    if (total <= 0) return 0;
    if (done >= total) return 1;
    const raw = (done + doing * 0.45) / total;
    const inFlight = doing > 0 || !!hasRunning || state === "active";
    if (done === 0 && (inFlight || state === "stuck")) {
      return Math.max(state === "stuck" ? 0.25 : 0.22, Math.min(0.95, raw));
    }
    if (raw > 0) return Math.max(0.18, Math.min(0.95, raw));
    return state === "stuck" ? 0.25 : 0;
  }
  function taskRingSVG(done, doing, total, state, hasRunning = false) {
    const r = 4.75, c = 2 * Math.PI * r;
    const pct = taskProgressRatio(done, doing, total, state, hasRunning);
    const cls = state === "stuck" ? " is-stuck" : state === "attn" ? " is-attn" : state === "idle" ? " is-idle" : "";
    const arcStyle = pct <= 0 ? ' stroke-opacity="0"' : "";
    return `<svg class="np-ring np-task-ring${cls}" viewBox="0 0 12 12" aria-hidden="true"><circle class="np-ring-tr" cx="6" cy="6" r="${r}"/><circle class="np-ring-fl" cx="6" cy="6" r="${r}" stroke-dasharray="${(c * pct).toFixed(2)} ${c.toFixed(2)}"${arcStyle}/></svg>`;
  }
  function isWorkerStuckStatus(w) {
    if (!w || w.ended) return false;
    const st = typeof workerStatus === "function" ? workerStatus(w) : (w.status || "");
    return st === "blocked" || st === "error";
  }
  function isTopicHasOwningThread(th) {
    return !!th && (!!th.topic || (Number(th.totalCount) || 0) >= 2 || (Array.isArray(th.list) && th.list.length >= 2) || !!th.missingRoot);
  }
  function notebookUrgentCue(stuck, pendingKind) {
    if (stuck) return { kind: "stuck", label: tx("notes.stuckCue", "卡住"), prefix: tx("notes.stuckPrefix", "卡住，") };
    if (pendingKind === "opt") return { kind: "opt", label: tx("collie.needsDecision", "待拍板"), prefix: tx("notes.decisionPrefix", "待拍板，") };
    if (pendingKind === "check") return { kind: "check", label: tx("collie.todoCue", "待处理"), prefix: tx("notes.pendingPrefix", "待处理，") };
    return null;
  }
  function findWorkerMsgInThread(th, names, workerByName = null) {
    if (!th || !names?.length) return "";
    const list = Array.isArray(th.list) ? th.list : [], set = new Set(names);
    for (let i = list.length - 1; i >= 0; i--) {
      const m = list[i], k = m ? entryKey(m) : "";
      if (k && (set.has(m.worker) || set.has(m.ref) || set.has(m.re?.worker) || set.has(m.re?.from) || (m.text && names.some((n) => m.text.includes(n))))) return k;
    }
    if (workerByName) {
      const ids = new Set(list.map((m) => entryKey(m)).filter(Boolean));
      for (const n of names) { const orig = workerByName.get(n)?.origin_entry; if (orig && ids.has(orig)) return orig; }
    }
    return entryKey(th.latest) || th.rootId || "";
  }
  async function jumpToNotebookEntry(entryId, urgentTone = "") {
    if (!entryId) return;
    for (const prev of document.querySelectorAll?.("#v-collie .is-flash-stuck") || []) prev.classList.remove("is-flash-stuck");
    await jumpToEntry(entryId, { focus: true });
    if (urgentTone === "stuck") {
      const hit = document.querySelector?.("#v-collie .flash");
      if (hit) { hit.classList.add("is-flash-stuck"); setTimeout(() => hit.classList.remove("is-flash-stuck"), 1450); }
    }
  }
  function resolveNotebookTasks(rawTasks) {
    if (!Array.isArray(rawTasks) || !rawTasks.length) return [];
    const pendList = typeof activePending === "function" ? activePending() : [], pendById = new Map(pendList.map((p) => [p.id, p]));
    const wl = typeof getWorkerLookup === "function" ? getWorkerLookup() : { byName: new Map() };
    const abn = typeof getAgentByName === "function" ? getAgentByName() : new Map();
    const entries = typeof allKnownEntries === "function" ? allKnownEntries() : [];
    const tInfo = entries.length && typeof computeReplyThreads === "function" ? computeReplyThreads(entries) : null;
    const wThMap = entries.length && typeof computeWorkerThreadMap === "function" ? computeWorkerThreadMap(tInfo, entries) : new Map();
    const srvTopics = Array.isArray(sup?.topics) ? sup.topics : [];
    const items = rawTasks.map((tk, origIdx) => {
      const rawWorkers = Array.isArray(tk?.workers) && tk.workers.length ? tk.workers : (tk?.worker ? [{ name: tk.worker }] : []);
      const seenWk = new Set(), workers = [];
      for (const rw of rawWorkers) {
        const name = String(rw?.name || "").trim();
        if (!name || seenWk.has(name)) continue;
        seenWk.add(name);
        const w = wl.byName.get(name), live = abn.get(name);
        if (w && (w.ended || w.stopped) && !live) continue;
        const st = ((w || live) && !(w && w.ended))
          ? (w ? resolveEffectiveWorkerStatus(w, live) : effectiveAgentStatus(live))
          : String(rw?.status || "").toLowerCase();
        const isStuckWk = st === "blocked" || st === "error";
        const isRunningWk = /^(?:working|starting|waiting|retrying)$/.test(st);
        const label = String(w?.label || rw?.label || "").trim();
        workers.push({ name, label, displayName: label || name, status: st, isStuck: isStuckWk, isRunning: isRunningWk, origIdx: workers.length });
      }
      workers.sort((a, b) => ((a.isStuck ? 0 : a.isRunning ? 1 : 2) - (b.isStuck ? 0 : b.isRunning ? 1 : 2)) || (a.origIdx - b.origIdx));
      const workerNames = workers.map((x) => x.name);
      const wName = workers[0]?.name || String(tk?.worker || "").trim();
      const stuckWorkers = workers.filter((x) => x.isStuck);
      const runningCount = workers.filter((x) => x.isRunning).length;
      const rawEntry = String(tk?.entry_id || "").trim(), titleStr = String(tk?.title || "").trim();
      const pendItem = (rawEntry ? pendById.get(rawEntry) : null)
        || pendList.find((p) => (workerNames.some((n) => p.summary?.includes(n) || p.topic?.includes(n))) || (titleStr.length >= 3 && (p.topic === titleStr || p.summary?.includes(titleStr))))
        || null;
      const rawTone = String(tk?.tone || "").toLowerCase();
      const isStuck = stuckWorkers.length > 0 || /^(?:blocked|stuck|error|danger)$/.test(rawTone);
      const isAttn = !isStuck && (!!pendItem || (rawTone === "attn" && (!rawEntry || !sup?.hasPending)));
      const isActive = !isStuck && !isAttn && (runningCount > 0 || /^(?:active|live|working)$/.test(rawTone));
      const state = isStuck ? "stuck" : isAttn ? "attn" : isActive ? "active" : "idle";
      const tier = isStuck ? 0 : isAttn ? 1 : isActive ? 2 : 3;
      const pendingKind = isAttn ? (pendItem ? pendingKindOf(pendItem) : (tk?.pending_kind === "check" ? "check" : "opt")) : "";
      let threadRootId = "", targetEntryId = pendItem?.id || rawEntry || "";
      if (targetEntryId) {
        const r = (tInfo?.allMsgToRoot || tInfo?.msgToRoot)?.get(targetEntryId) || "";
        const th = r ? resolveThread(tInfo, r, targetEntryId) : null;
        if (isTopicHasOwningThread(th)) threadRootId = th.rootId;
        else {
          const st = srvTopics.find((x) => x?.root_id === targetEntryId || x?.latest_id === targetEntryId || (Array.isArray(x?.pending_ids) && x.pending_ids.includes(targetEntryId)));
          if (st && (st.topic || Number(st.total_count) >= 2)) threadRootId = st.root_id;
        }
      }
      const matchWorkerNames = stuckWorkers.length
        ? [...stuckWorkers.map((x) => x.name), ...workerNames.filter((n) => !stuckWorkers.some((sw) => sw.name === n))]
        : (workerNames.length ? workerNames : (wName ? [wName] : []));
      if (!threadRootId && matchWorkerNames.length) {
        for (const wn of matchWorkerNames) {
          const wm = wThMap.get(wn), th = wm?.rootId && tInfo ? resolveThread(tInfo, wm.rootId, wm.focusId) : null;
          if (isTopicHasOwningThread(th)) {
            threadRootId = th.rootId;
            if (!targetEntryId || isStuck) targetEntryId = findWorkerMsgInThread(th, stuckWorkers.length ? stuckWorkers.map((x) => x.name) : [wn], wl.byName) || wm.focusId || th.rootId;
            break;
          }
          const st = srvTopics.find((x) => Array.isArray(x?.workers) && x.workers.includes(wn));
          if (st && (st.topic || Number(st.total_count) >= 2)) {
            threadRootId = st.root_id;
            if (!targetEntryId || isStuck) targetEntryId = st.latest_id || st.root_id;
            break;
          }
        }
        if (!threadRootId && isStuck && !targetEntryId) {
          const snList = stuckWorkers.length ? stuckWorkers.map((x) => x.name) : matchWorkerNames;
          const snSet = new Set(snList);
          let fallbackId = "";
          for (let i = entries.length - 1; i >= 0; i--) {
            const e = entries[i];
            if (e?.role === "event" && (e.tone === "blocked" || e.tone === "error") && snSet.has(e.ref) && e.id) { targetEntryId = e.id; break; }
            if (!fallbackId && e?.id && (e.role === "collie" || e.role === "user") && (snSet.has(e.worker) || snSet.has(e.re?.worker) || snList.some((n) => e.text?.includes(n)))) fallbackId = e.id;
          }
          if (!targetEntryId) {
            for (const sn of snList) { const orig = wl.byName.get(sn)?.origin_entry; if (orig) { targetEntryId = orig; break; } }
            if (!targetEntryId) targetEntryId = fallbackId;
          }
        }
      }
      const titleKey = titleStr ? normalizeTopicKey(titleStr) : "";
      if (!threadRootId && titleKey) {
        if (tInfo) {
          for (const th of (tInfo.allThreads || tInfo.threads)?.values() || []) {
            const thKey = th.topicKey || normalizeTopicKey(th.topic) || normalizeTopicKey(th.title);
            if (thKey && thKey === titleKey && isTopicHasOwningThread(th)) {
              threadRootId = th.rootId;
              if (!targetEntryId) targetEntryId = entryKey(th.latest) || th.rootId;
              break;
            }
          }
        }
        if (!threadRootId && srvTopics.length) {
          const st = srvTopics.find((x) => {
            const stk = normalizeTopicKey(cleanTopicText(x?.topic) || cleanTopicText(x?.title));
            return stk && stk === titleKey && (x.topic || Number(x.total_count) >= 2);
          });
          if (st) {
            threadRootId = st.root_id;
            if (!targetEntryId) targetEntryId = st.latest_id || st.root_id;
          }
        }
      }
      const progressTotal = Math.max(0, Number(tk?.progress_total) || 0);
      const progressDone = Math.max(0, Math.min(progressTotal, Number(tk?.progress_done) || 0));
      const progressInProgress = Math.max(0, Math.min(progressTotal - progressDone, Number(tk?.progress_in_progress) || 0));
      const rawPhases = Array.isArray(tk?.phases) ? tk.phases : [];
      const phases = [];
      for (const ph of rawPhases) {
        const text = String(ph?.text || "").trim();
        if (!text) continue;
        const stRaw = String(ph?.status || "").toLowerCase();
        const st = (stRaw === "done" || stRaw === "doing") ? stRaw : "todo";
        phases.push({ text, status: st });
        if (phases.length >= 6) break;
      }
      const filePath = tk?.file_path || (/^(?:~\/|\/)/.test(String(tk?.path || "")) ? tk.path : "");
      const adHoc = isAdHocNotebookTask(tk);
      return { tk, origIdx, state, tier, pendingKind, threadRootId, targetEntryId, workers, primaryWorker: wName, runningCount, stuckCount: stuckWorkers.length, phases, progressDone, progressInProgress, progressTotal, filePath, titleKey, adHoc };
    });
    return items.sort((a, b) => (a.tier - b.tier) || (a.origIdx - b.origIdx));
  }
  function notebookTasksFingerprint(data = notebookData) {
    const raw = Array.isArray(data?.tasks) ? data.tasks : [];
    if (!raw.length) return "0";
    return raw.map((tk) => [
      tk?.id || "", tk?.kind || "", tk?.ad_hoc ? 1 : 0, tk?.title || "", tk?.note || "", tk?.tone || "",
      tk?.pending_kind || "", tk?.worker || "", tk?.entry_id || "", tk?.file_path || tk?.path || "",
      Number(tk?.progress_done) || 0, Number(tk?.progress_in_progress) || 0, Number(tk?.progress_total) || 0,
      Array.isArray(tk?.workers) ? tk.workers.map((w) => `${w?.name || ""}:${w?.status || ""}:${w?.label || ""}`).join(",") : "",
      Array.isArray(tk?.phases) ? tk.phases.map((p) => `${p?.status || ""}:${p?.text || ""}`).join(";") : "",
    ].join("|")).join("\x1e");
  }
  function notebookPlanItemSig(p) {
    if (!p || typeof p !== "object") return "";
    return [
      p.id || "", p.title || "", p.status || "", p.state || "",
      typeof p.progress === "number" && Number.isFinite(p.progress) ? p.progress : "",
      p.detail || "", p.trigger || "", p.trigger_detail || "", p.objective || "",
      p.file_path || "", Number(p.line) || 0,
    ].join("|");
  }
  function notebookPlansFingerprint(data = notebookData) {
    const plans = Array.isArray(data?.plans) ? data.plans : [];
    const okr = data?.okr && typeof data.okr === "object" ? data.okr : null;
    const objs = Array.isArray(okr?.objectives)
      ? okr.objectives.filter((o) => o && Array.isArray(o.items) && o.items.length > 0)
      : [];
    const plansPart = plans.length ? plans.map(notebookPlanItemSig).join("\x1e") : "0";
    const okrPart = okr
      ? [
          okr.exists ? 1 : 0, okr.file_path || "", okr.done_exists ? 1 : 0, okr.done_file_path || "",
          objs.map((o) => [o.id || "", o.title || "", Number(o.line) || 0, o.items.map(notebookPlanItemSig).join("\x1d")].join("|")).join("\x1e"),
        ].join("\x1c")
      : "0";
    return `${plansPart}\x1b${okrPart}`;
  }
  function notebookArtifactsFingerprint(data = notebookData) {
    const files = Array.isArray(data?.artifacts) ? data.artifacts : [];
    if (!files.length) return "0";
    return files.map((f) => [f?.path || "", f?.name || "", f?.title || "", f?.ext || "", f?.at || ""].join("|")).join("\x1e");
  }
  function notebookTimersFingerprint(data = notebookData) {
    const timers = Array.isArray(data?.timers) ? data.timers : [];
    const dayKey = typeof dayBounds === "function" ? dayBounds() : "";
    if (!timers.length) return `0|${dayKey}`;
    return `${dayKey}|${timers.map((tm) => [tm?.id || "", tm?.spec || "", tm?.text || "", tm?.next_run || ""].join("|")).join("\x1e")}`;
  }
  function notebookPinnedTopicsSig(list) {
    if (!Array.isArray(list) || !list.length) return "";
    return list.map((x) => (typeof extractPinnedTopicKeys === "function" ? extractPinnedTopicKeys(x).join(",") : String(x ?? "").trim().toLowerCase())).join("|");
  }
  function notebookBodyFingerprint(data = notebookData) {
    if (!data || typeof data !== "object") return "";
    return [
      data.date || "",
      notebookTasksFingerprint(data),
      notebookPlansFingerprint(data),
      notebookArtifactsFingerprint(data),
      notebookTimersFingerprint(data),
    ].join("\x1f");
  }
  const notesFolded = new Set((Array.isArray(store.get("notesFold", [])) ? store.get("notesFold", []) : []).filter((k) => NOTES_REF_KEYS.includes(k)));
  const notesRefExpanded = new Set();
  let _collieShiftMode = null, _collieShiftCur = 0, _collieShiftTarget = 0, _npModeAnimTimer = 0;
  var _collieShiftTimer = 0, _collieShiftEndCleanup = null;

  function isWideNotesViewport() {
    if (innerWidth < NOTES_WIDE_MIN) return false;
    if (typeof matchMedia === "function" && matchMedia("(min-width: 1px)").matches && (matchMedia("(hover: none)").matches || matchMedia("(pointer: coarse)").matches)) return false;
    return true;
  }
  function isNotesDrawerMode() { return !isWideNotesViewport(); }
  function isNotebookExpanded() { return !!notesExpanded || isNotesDrawerMode(); }
  function currentColW() { return Math.max(780, Math.min(880, 480 + innerWidth * (100 / 480))); }
  function computeCollieShiftPx(reservePx = 280, overrideSideW) {
    if (reservePx <= 0) return 0;
    const sideW = (typeof overrideSideW === "number" && overrideSideW >= 0) ? overrideSideW : currentSideW();
    const free = (Math.max(0, innerWidth - sideW) - currentColW()) / 2;
    return Math.round(-Math.min(reservePx / 2, Math.max(0, free - 20))) || 0;
  }
  function syncCollieTopThreadClearance(px) {
    const topEl = $("#v-collie .collie-top");
    if (!topEl?.style) return;
    if (px > 0) topEl.style.setProperty("--thread-top-pr", Math.round(px) + "px");
    else topEl.style.removeProperty("--thread-top-pr");
  }
  function stopCollieShiftTransition() {
    if (_collieShiftTimer) { clearTimeout(_collieShiftTimer); _collieShiftTimer = 0; }
    if (_collieShiftEndCleanup) { const fn = _collieShiftEndCleanup; _collieShiftEndCleanup = null; fn(); }
  }
  function clearCollieShiftInline() {
    stopCollieShiftTransition();
    $("#v-collie")?.classList?.remove("is-collie-gliding", "is-notes-shifting");
    for (const el of [$("#super-thread"), $("#super-working"), $("#super-composer")]) if (el?.style) el.style.transform = "";
  }
  function syncCollieLeftShift(mode, opts = {}) {
    const nextMode = mode === "notes" && isWideNotesViewport() ? "notes" : "none";
    const reserve = nextMode === "notes" ? 280 : 0;
    const targetX = reserve > 0 ? computeCollieShiftPx(reserve, opts.sideW) : 0;
    syncCollieTopThreadClearance(0);
    const prevMode = _collieShiftMode, prevTarget = _collieShiftTarget;
    const wasActive = !!_collieShiftTimer;
    _collieShiftMode = nextMode; _collieShiftTarget = targetX;
    const colEl = $("#v-collie"), els = [$("#super-thread"), $("#super-working"), $("#super-composer")].filter((e) => e?.style);
    const settle = () => {
      stopCollieShiftTransition();
      _collieShiftCur = targetX;
      colEl?.classList?.remove("is-collie-gliding", "is-notes-shifting");
      for (const el of els) el.style.transform = "";
    };
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (!opts.immediate && !reduced && prevMode === nextMode && Math.abs(prevTarget - targetX) < 0.5 && wasActive) return;
    const changed = wasActive ? (prevMode !== nextMode || Math.abs(prevTarget - targetX) >= 0.5) : Math.abs(targetX - _collieShiftCur) >= 0.5;
    if (opts.immediate || prevMode === null || (prevMode === nextMode && Math.abs(prevTarget - targetX) < 0.5) || reduced || !els.length || !changed) {
      settle(); return;
    }
    stopCollieShiftTransition();
    for (const el of els) if (el.style.transform) el.style.transform = "";
    colEl?.classList?.add("is-collie-gliding", "is-notes-shifting");
    const watchEl = $("#super-composer") || els[0];
    if (watchEl?.addEventListener) {
      const onEnd = (ev) => {
        if (ev && ev.target && ev.target !== watchEl) return;
        if (ev && ev.propertyName && ev.propertyName !== "transform") return;
        settle();
      };
      watchEl.addEventListener("transitionend", onEnd);
      watchEl.addEventListener("transitioncancel", onEnd);
      _collieShiftEndCleanup = () => {
        watchEl.removeEventListener?.("transitionend", onEnd);
        watchEl.removeEventListener?.("transitioncancel", onEnd);
      };
    }
    _collieShiftTimer = setTimeout(settle, 270);
  }
  function persistSidePanePref(next) {
    sidePanePref = normalizeSidePanePref(next) || "none";
    store.set("sidePane", sidePanePref);
    store.set("notesClosed", sidePanePref === "none");
  }
  function syncCollieTopHeight(measuredH) {
    if (!notesPane) return;
    let h = typeof measuredH === "number" && measuredH > 0 ? Math.round(measuredH) : Math.round($("#v-collie .collie-top")?.offsetHeight || 0);
    if (!h) return;
    if (h !== _lastCollieTopH) { _lastCollieTopH = h; notesPane.style.setProperty("--collie-top-h", h + "px"); }
    if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
  }
  function syncSection1MorePills() {
    const m = sidePaneActiveMode, exp = isNotebookExpanded();
    if (npThreadsMoreEl) npThreadsMoreEl.hidden = m !== "threads" || exp || !_npHasExtraThreads;
    if (npPinsMoreEl) npPinsMoreEl.hidden = m !== "pins" || exp || !_npHasExtraPins;
  }
  function formatNotebookDate(isoDate) {
    const d = isoDate ? new Date(isoDate + "T00:00:00") : new Date();
    return Number.isNaN(d.getTime()) ? "" : tx("common.monthDay", "{m} 月 {d} 日", { m: d.getMonth() + 1, d: d.getDate() });
  }
  function formatNotebookTimerClock(nextRunIso) {
    const d = new Date(nextRunIso);
    if (Number.isNaN(d.getTime())) return "";
    const now = new Date(), hm = `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
    if (d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) return hm;
    const tmr = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
    if (d.getFullYear() === tmr.getFullYear() && d.getMonth() === tmr.getMonth() && d.getDate() === tmr.getDate()) return tx("common.tomorrowShort", "明 {hm}", { hm });
    return `${d.getMonth() + 1}/${d.getDate()} ${hm}`;
  }
  function formatNotebookTimerFreq(spec) {
    const k = String(spec || "").trim().split(/\s+/)[0];
    return k === "daily" ? tx("timer.modeDaily", "每天") : k === "weekdays" ? tx("timer.modeWeekdays", "工作日") : k === "weekly" ? tx("timer.modeWeekly", "每周") : k === "every" ? tx("timer.badgeEvery", "循环") : (k === "in" || k === "at") ? tx("timer.badgeOnce", "单次") : "";
  }
  var _inNotebookColdReveal = false;
  var _nbColdHydrateTimer = 0;
  function clearNotebookColdHydrating(reveal = true) {
    if (_nbColdHydrateTimer) { clearTimeout(_nbColdHydrateTimer); _nbColdHydrateTimer = 0; }
    if (!notesPane?.classList?.contains("is-np-cold-hydrating")) return;
    notesPane.classList.remove("is-np-cold-hydrating");
    if (reveal && notesOpen && !notesPane.classList.contains("is-hidden") && gmLive()) {
      gmIn(notesPane, "is-np-reveal");
    }
  }
  const gmNotes = (sel) => {
    if ((typeof _inNotebookMorph !== "undefined" && _inNotebookMorph)
      || _inNotebookColdReveal
      || (notesPane?._slideSettleAt && notesPane._slideSettleAt > performance.now() + 16)) return null;
    const b = notesOpen && gmSnap([npSecPlansEl, $("#np-sec-files"), $("#np-sec-timers")]);
    const w = b && sel && [...(npBodyEl?.querySelectorAll?.(sel) || [])].map((e) => [e, e.innerHTML]);
    return () => { if (!b) return; for (const [e, h] of w || []) if (!e.hidden && e.innerHTML !== h) gmIn(e, "is-gm-swap"); gmFlip(b, npBodyEl, 190); };
  };
  function syncNotebookRefSections() {
    const allOpen = isNotebookExpanded();
    for (const [key, sec, moreBtn, total, titleKey, titleDef] of [
      ["plans", npSecPlansEl, npPlansMoreEl, (notebookData?.plans || []).length, "notes.morePlansTitle", "展开查看全部 {n} 项目标"],
      ["files", $("#np-sec-files"), $("#np-files-more"), (notebookData?.artifacts || []).length, "notes.moreFilesTitle", "展开查看全部 {n} 个产物"],
      ["timers", $("#np-sec-timers"), $("#np-timers-more"), (notebookData?.timers || []).length, "notes.moreTimersTitle", "展开查看全部 {n} 条定时"],
    ]) {
      if (!sec) continue;
      const folded = notesFolded.has(key), refOpen = allOpen || notesRefExpanded.has(key);
      sec.classList.toggle("is-folded", folded);
      sec.classList.toggle("is-ref-open", refOpen && !folded);
      sec.querySelector?.(`[data-np-fold="${key}"]`)?.setAttribute("aria-expanded", folded ? "false" : "true");
      if (key === "plans") {
        const showTree = !sec.hidden && refOpen && !folded;
        if (npPlansListEl) npPlansListEl.hidden = showTree;
        if (npPlansTreeEl) npPlansTreeEl.hidden = !showTree;
      }
      const rem = _npRefExtras[key] || 0;
      if (moreBtn) {
        const hideMore = allOpen || folded || rem <= 0;
        moreBtn.hidden = hideMore;
        moreBtn.tabIndex = hideMore ? -1 : 0;
        moreBtn.setAttribute("aria-hidden", hideMore ? "true" : "false");
        moreBtn.setAttribute("aria-expanded", refOpen ? "true" : "false");
        if (!hideMore) {
          moreBtn.textContent = refOpen
            ? tx("notes.shrink", "收起")
            : (key === "plans" && _npPlansMoreDoneOnly ? tx("notes.morePlansDone", "+{n} 已完成", { n: rem }) : `+${rem}`);
          moreBtn.title = refOpen ? tx("notes.shrink", "收起") : tx(titleKey, titleDef, { n: total });
        }
      }
      const inertVal = folded || !refOpen;
      for (const el of sec.querySelectorAll?.(".np-fold-more") || []) {
        if ("inert" in el && el.inert !== inertVal) el.inert = inertVal;
        el.setAttribute?.("aria-hidden", inertVal ? "true" : "false");
      }
    }
  }
  function syncNotebookExpanded() {
    if (!notesPane) return;
    const drawer = isNotesDrawerMode(), exp = drawer || !!notesExpanded;
    notesPane.classList.toggle("is-expanded", exp);
    notesPane.setAttribute("data-expanded", exp ? "true" : "false");
    if (npHeadEl) {
      npHeadEl.title = drawer ? "" : tx("notes.headTitle", "点击空白处切换紧凑或展开");
      if (drawer) npHeadEl.removeAttribute?.("title");
    }
    if (npExpBtn) {
      if (drawer && document.activeElement === npExpBtn && typeof npExpBtn.blur === "function") npExpBtn.blur();
      npExpBtn.hidden = drawer;
      npExpBtn.tabIndex = drawer ? -1 : 0;
      npExpBtn.setAttribute("aria-hidden", drawer ? "true" : "false");
      if (!drawer) {
        const lbl = exp ? tx("notes.shrink", "收起") : tx("notes.expand", "展开");
        npExpBtn.innerHTML = exp ? NP_ICON_SHRINK : NP_ICON_EXPAND;
        npExpBtn.title = lbl;
        npExpBtn.setAttribute("aria-label", lbl);
        npExpBtn.setAttribute("aria-pressed", exp ? "true" : "false");
      }
    }
    for (const el of npSecTasksEl?.querySelectorAll?.(".np-fold-more") || []) {
      if ("inert" in el && el.inert !== !exp) el.inert = !exp;
      if (el.getAttribute?.("aria-hidden") !== (exp ? "false" : "true")) el.setAttribute?.("aria-hidden", exp ? "false" : "true");
    }
    for (const card of thPopList?.querySelectorAll?.("[data-np-task-card]") || []) {
      const id = card.dataset?.npTaskCard || "";
      if (!id) continue;
      const expEl = card.querySelector?.(".np-task-exp");
      const canExpand = card.dataset?.npHasExp ? card.dataset.npHasExp === "1" : !!expEl;
      const open = canExpand && isTaskOpen(id);
      card.classList.toggle("is-open", open);
      const btn = card.querySelector?.("[data-np-task-toggle]");
      if (btn) btn.setAttribute("aria-expanded", open ? "true" : "false");
      if (expEl) {
        expEl.setAttribute("aria-hidden", open ? "false" : "true");
        if ("inert" in expEl) expEl.inert = !open;
      }
    }
    syncSection1MorePills();
    for (const [id, active] of [["#np-threads-more", sidePaneActiveMode === "threads"], ["#np-pins-more", sidePaneActiveMode === "pins"]]) {
      const pill = $(id);
      if (!pill) continue;
      const hiddenState = !active || exp || pill.hidden;
      pill.tabIndex = hiddenState ? -1 : 0;
      pill.setAttribute("aria-hidden", hiddenState ? "true" : "false");
    }
    syncNotebookRefSections();
  }
  function setNotesExpanded(next) {
    if (isNotesDrawerMode()) {
      syncNotebookExpanded();
      if (typeof renderNotebookPins === "function") renderNotebookPins();
      return;
    }
    const want = !!next;
    threadsExpanded = want;
    const changed = want !== notesExpanded;
    notesExpanded = want;
    if (!changed) {
      syncNotebookExpanded();
      if (typeof renderNotebookPins === "function") renderNotebookPins();
      return;
    }
    notesExpandedTasks.clear();
    notesCollapsedTasks.clear();
    if (!want) notesRefExpanded.clear();
    runNotebookMorph(() => {
      syncNotebookExpanded();
      if (typeof renderNotebookPins === "function") renderNotebookPins();
    }, {
      swapBody: true,
      isCollapse: !want,
      resetScrollTop: true,
    });
  }
  function toggleNotebookRefFold(key) {
    if (!NOTES_REF_KEYS.includes(key)) return;
    const sec = key === "plans" ? npSecPlansEl : $(`#np-sec-${key}`);
    const bodyEl = $(`#np-body-${key}`);
    const willFold = !notesFolded.has(key);
    const wasRefOpen = !!(sec && sec.classList?.contains("is-ref-open"));
    const holdBody = willFold && sec && (key !== "plans" || !wasRefOpen);
    runNotebookMorph(() => {
      willFold ? notesFolded.add(key) : notesFolded.delete(key);
      store.set("notesFold", [...notesFolded]);
      syncNotebookRefSections();
    }, {
      isCollapse: willFold,
      skipRowFlip: true,
      targetEl: sec,
      collapseHold: holdBody ? sec : null,
      collapseHoldOpen: holdBody && wasRefOpen,
      fadeOutEl: holdBody ? bodyEl : null,
      revealEl: !willFold ? bodyEl : null,
      revealCls: "is-np-reveal",
    });
  }
  function toggleNotebookRefExpand(key) {
    if (!NOTES_REF_KEYS.includes(key) || isNotebookExpanded()) return;
    const sec = key === "plans" ? npSecPlansEl : $(`#np-sec-${key}`);
    const willOpen = !notesRefExpanded.has(key);
    const holdMore = !willOpen && key !== "plans" ? sec : null;
    runNotebookMorph(() => {
      notesFolded.delete(key);
      willOpen ? notesRefExpanded.add(key) : notesRefExpanded.delete(key);
      syncNotebookRefSections();
    }, {
      isCollapse: !willOpen,
      skipRowFlip: true,
      targetEl: sec,
      collapseHold: holdMore,
      fadeOutEl: holdMore ? sec?.querySelector?.(".np-fold-more > .np-fold-inner") : null,
      revealEl: key === "plans" ? (willOpen ? npPlansTreeEl : npPlansListEl) : null,
      revealCls: key === "plans" ? (willOpen ? "is-np-reveal" : "is-gm-swap") : "is-np-reveal",
    });
  }
  function pickCompactGoals(allPlans, limit = NOTES_COMPACT_PLANS) {
    const doing = [], ready = [], confirm = [], waiting = [];
    for (const p of allPlans) {
      if (!p) continue;
      if (p.status === "doing" || p.state === "doing") doing.push(p);
      else if (p.status !== "done") (p.state === "ready" ? ready : p.state === "confirm" ? confirm : waiting).push(p);
    }
    const active = [...doing, ...ready, ...confirm, ...waiting];
    return (active.length ? active : allPlans).slice(0, limit);
  }
  function planProgress(p) {
    if (!p) return 0;
    if (p.status === "done" || p.state === "done") return 1;
    if (typeof p.progress === "number" && Number.isFinite(p.progress)) return Math.max(0, Math.min(1, p.progress));
    const txt = `${p.title || ""} ${p.detail || ""} ${p.trigger_detail || ""}`;
    const pm = /(\d{1,3})\s*%/.exec(txt);
    if (pm) return Math.max(0.08, Math.min(0.95, Number(pm[1]) / 100));
    const rm = /(?:已完成|完成|已读|达成|进度|done|completed)\D{0,4}(\d{1,3})\s*\/\s*(\d{1,3})/i.exec(txt) || /(\d{1,3})\s*\/\s*(\d{1,3})\s*(?:项|条|个|本|次|步)/.exec(txt);
    if (rm && Number(rm[2]) > 0 && Number(rm[1]) <= Number(rm[2])) return Math.max(0.08, Math.min(0.95, Number(rm[1]) / Number(rm[2])));
    return (p.status === "doing" || p.state === "doing") ? 0.55 : p.state === "ready" ? 0.3 : 0;
  }
  function planRingSVG(p) {
    if (p && (p.status === "done" || p.state === "done")) {
      return '<svg class="np-ring" viewBox="0 0 12 12" aria-hidden="true"><circle cx="6" cy="6" r="5.25" fill="var(--fg-3)" stroke="none"/><path d="M3.8 6.1l1.5 1.5 2.9-3" stroke="var(--bg)" stroke-width="1.4" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>';
    }
    const r = 4.75, c = 2 * Math.PI * r;
    return `<svg class="np-ring" viewBox="0 0 12 12" aria-hidden="true"><circle class="np-ring-tr" cx="6" cy="6" r="${r}"/><circle class="np-ring-fl" cx="6" cy="6" r="${r}" stroke-dasharray="${(c * planProgress(p)).toFixed(2)} ${c.toFixed(2)}"/></svg>`;
  }
  function planCueText(p) {
    if (!p) return "";
    if (p.trigger) return String(p.trigger);
    return p.status === "doing" ? tx("notes.planDoing", "推进中") : p.status === "done" ? tx("notes.planDone", "已完成") : p.state === "ready" ? tx("notes.planReady", "条件已就绪") : p.state === "confirm" ? tx("notes.planConfirm", "待确认") : "";
  }
  function toggleNotebookTaskExpand(taskId) {
    const id = String(taskId || "").trim();
    if (!id) return;
    const escId = typeof CSS !== "undefined" && CSS.escape ? CSS.escape(id) : id.replace(/["\\]/g, "\\$&");
    const card = thPopList?.querySelector?.(`[data-np-task-card="${escId}"]`);
    const isLiveCard = !!(card && card.dataset?.npTaskCard === id);
    if (isLiveCard && card.dataset?.npHasExp === "0") return;
    const globalExp = isNotebookExpanded();
    const willOpen = !isTaskOpen(id);
    const mutate = () => {
      if (globalExp) {
        if (willOpen) notesCollapsedTasks.delete(id);
        else notesCollapsedTasks.add(id);
      } else {
        if (willOpen) notesExpandedTasks.add(id);
        else notesExpandedTasks.delete(id);
      }
      if (isLiveCard) {
        card.classList.toggle("is-open", willOpen);
        const btn = card.querySelector?.("[data-np-task-toggle]");
        if (btn) btn.setAttribute("aria-expanded", willOpen ? "true" : "false");
        const exp = card.querySelector?.(".np-task-exp");
        if (exp) {
          exp.setAttribute("aria-hidden", willOpen ? "false" : "true");
          if ("inert" in exp) exp.inert = !willOpen;
        }
      } else if (typeof invalidateCollieThreadsMenu === "function") {
        invalidateCollieThreadsMenu();
        renderCollieThreadsMenu();
      }
    };
    if (isLiveCard) {
      const expInner = card.querySelector?.(".np-task-exp-inner") || null;
      runNotebookMorph(mutate, {
        isCollapse: !willOpen,
        targetEl: card,
        collapseHold: !willOpen ? card : null,
        fadeOutEl: !willOpen ? expInner : null,
        flipParent: card.parentElement && card.parentElement !== thPopList ? card.parentElement : null,
        revealEl: willOpen ? expInner : null,
        revealCls: "is-np-reveal",
      });
    } else mutate();
  }
  function setThreadsExpanded(next) { setNotesExpanded(next); }
  function renderNotebook(opts = {}) {
    clearNotesIdlePreRender();
    if (!notesPane) return;
    const coldLoading = isNotebookColdLoading();
    const data = notebookData || { date: "", tasks: [], plans: [], okr: null, artifacts: [], timers: [] };
    const rawTasks = Array.isArray(data.tasks) ? data.tasks : [];
    const allTasks = resolveNotebookTasks(rawTasks);
    const mainTasks = allTasks.filter((x) => !x.adHoc);
    const mainIdSet = new Set(mainTasks.map((x) => x.tk?.id || ""));
    for (const id of [...notesExpandedTasks]) if (!mainIdSet.has(id)) notesExpandedTasks.delete(id);
    for (const id of [...notesCollapsedTasks]) if (!mainIdSet.has(id)) notesCollapsedTasks.delete(id);
    const nextTaskStuck = allTasks.filter((x) => x.state === "stuck").length;
    if (nextTaskStuck !== _nbTaskStuckCount) {
      _nbTaskStuckCount = nextTaskStuck;
      if (typeof syncNotebookPendingIndicators === "function") syncNotebookPendingIndicators();
    }
    const lang = curLang();
    const loadTag = coldLoading ? "L" : "R";
    const dateSig = `${lang}|${loadTag}|${data.date || ""}`;
    const tasksSig = `${loadTag}|${notebookTasksFingerprint(data)}`;
    const plansSig = `${lang}|${loadTag}|${notebookPlansFingerprint(data)}`;
    const filesSig = `${lang}|${loadTag}|${notebookArtifactsFingerprint(data)}`;
    const timersSig = `${lang}|${loadTag}|${notebookTimersFingerprint(data)}`;
    const renderKey = `${dateSig}\x1f${tasksSig}\x1f${plansSig}\x1f${filesSig}\x1f${timersSig}`;
    const forceAll = !_lastNotebookRenderKey;
    const tasksChanged = forceAll || tasksSig !== _lastNbTasksKey || !!opts.forceTasksRender;
    if (!forceAll && renderKey === _lastNotebookRenderKey && !opts.forceTasksRender) {
      notesPane.classList.toggle("is-np-loading", coldLoading);
      if (npRefEl) npRefEl.setAttribute("aria-busy", coldLoading ? "true" : "false");
      if (!coldLoading) clearNotebookColdHydrating(true);
      if (!opts.skipSyncExpanded) syncNotebookExpanded();
      return;
    }

    const prevColdLoading = _lastNbColdLoading;
    const dateChanged = forceAll || dateSig !== _lastNbDateSig;
    const plansChanged = forceAll || plansSig !== _lastNbPlansSig;
    const filesChanged = forceAll || filesSig !== _lastNbFilesSig;
    const timersChanged = forceAll || timersSig !== _lastNbTimersSig;

    _lastNotebookRenderKey = renderKey;
    _lastNbColdLoading = coldLoading;
    _lastNbDateSig = dateSig;
    _lastNbTasksKey = tasksSig;
    _lastNbPlansSig = plansSig;
    _lastNbFilesSig = filesSig;
    _lastNbTimersSig = timersSig;

    const allPlans = Array.isArray(data.plans) ? data.plans : [];
    const okr = data.okr && typeof data.okr === "object" ? data.okr : null;
    const allFiles = Array.isArray(data.artifacts) ? data.artifacts : [];
    const allTimers = Array.isArray(data.timers) ? data.timers : [];

    const slideSettled = !notesPane._slideSettleAt || performance.now() >= notesPane._slideSettleAt - 16;
    const wantSmooth = !!opts.smooth && !opts.noMorph && !forceAll && notesOpen
      && !notesPane.classList.contains("is-hidden") && slideSettled && gmLive();
    const isColdReveal = prevColdLoading && !coldLoading;
    const wantMorph = wantSmooth && !isColdReveal;
    const fadeCls = isColdReveal ? "is-np-reveal" : "is-gm-swap";
    const changedEls = [];
    const skelRowHTML = (wPct) => `<li class="np-skel-row" aria-hidden="true"><span class="np-skel-bar" style="--skel-w:${wPct}%"></span></li>`;

    const applyDom = () => {
      notesPane.classList.toggle("is-np-loading", coldLoading);
      if (npRefEl) npRefEl.setAttribute("aria-busy", coldLoading ? "true" : "false");
      if (dateChanged && npDateEl) {
        npDateEl.textContent = coldLoading && !data.date ? "" : formatNotebookDate(data.date);
      }
      if (tasksChanged && thPopList && typeof renderCollieThreadsMenu === "function") {
        const prevThHtml = wantSmooth ? thPopList.innerHTML : "";
        renderCollieThreadsMenu();
        if (wantSmooth && !coldLoading && sidePaneActiveMode === "threads" && thPopList.innerHTML !== prevThHtml) {
          changedEls.push(thPopList);
        }
      }

      if (plansChanged) {
        const wasPlansHidden = !!npSecPlansEl?.hidden;
        if (coldLoading) {
          if (npSecPlansEl) npSecPlansEl.hidden = true;
          _npPlansMoreDoneOnly = false;
          _npRefExtras.plans = 0;
          _npHasExtraPlans = false;
          if (npPlansCountEl) npPlansCountEl.textContent = "";
          if (npPlansListEl) npPlansListEl.innerHTML = "";
          if (npPlansGroupsEl) npPlansGroupsEl.innerHTML = "";
          if (npPlansFootEl) { npPlansFootEl.innerHTML = ""; npPlansFootEl.hidden = true; }
        } else {
          const rawObjs = Array.isArray(okr?.objectives) ? okr.objectives.filter((o) => o && Array.isArray(o.items) && o.items.length > 0) : [];
          const planGroups = rawObjs.length ? rawObjs : (allPlans.length ? [{ id: "obj-all", title: "", line: 0, items: allPlans }] : []);
          const hasGoals = allPlans.length > 0;
          if (npSecPlansEl) npSecPlansEl.hidden = !hasGoals;
          const topPlans = hasGoals ? pickCompactGoals(allPlans, NOTES_COMPACT_PLANS) : [];
          const activePlansCnt = hasGoals ? allPlans.filter((p) => p && p.status !== "done" && p.state !== "done").length : 0;
          const donePlansCnt = hasGoals ? Math.max(0, allPlans.length - activePlansCnt) : 0;
          const extraActivePlans = activePlansCnt > 0 ? Math.max(0, activePlansCnt - topPlans.length) : 0;
          _npPlansMoreDoneOnly = hasGoals && activePlansCnt > 0 && extraActivePlans === 0 && donePlansCnt > 0;
          _npRefExtras.plans = !hasGoals ? 0 : (activePlansCnt > 0 ? (extraActivePlans || donePlansCnt) : Math.max(0, allPlans.length - topPlans.length));
          _npHasExtraPlans = _npRefExtras.plans > 0;
          const okrFilePath = okr?.file_path || "", okrDoneFilePath = okr?.done_file_path || "";
          if (npPlansCountEl) {
            const cnt = activePlansCnt || allPlans.length;
            npPlansCountEl.textContent = hasGoals && cnt > 0 ? String(cnt) : "";
          }
          const planRowHTML = (p) => {
            const st = p.state || (p.status === "done" ? "done" : p.status === "doing" ? "doing" : "waiting");
            const rowCls = st === "ready" ? " is-ready" : st === "confirm" ? " is-confirm" : st === "done" ? " is-done" : st === "doing" ? " is-doing" : "";
            const cue = planCueText(p);
            const fp = p.file_path || okrFilePath, lineNum = Number(p.line) > 0 ? String(Number(p.line)) : "";
            const aria = [p.title, cue].filter(Boolean).join(" · "), tip = [p.objective, p.title, p.trigger_detail || p.detail || cue].filter(Boolean).join(" · ");
            return `<li><button type="button" class="np-plan-row${rowCls}" data-np-plan="${esc(p.id || "")}" data-np-file-path="${esc(fp)}" data-np-anchor-kind="item" data-np-anchor-title="${esc(p.title || "")}" data-np-anchor-obj="${esc(p.objective || "")}" data-np-anchor-line="${esc(lineNum)}" aria-label="${esc(aria)}" title="${esc(tip)}"><div class="np-plan-main">${planRingSVG(p)}<span class="np-plan-title">${esc(p.title)}</span>${cue ? `<span class="np-plan-cue">${esc(cue)}</span>` : "<span></span>"}</div></button></li>`;
          };
          if (npPlansListEl) npPlansListEl.innerHTML = topPlans.length ? topPlans.map(planRowHTML).join("") : `<li class="np-empty">${esc(tx("notes.emptyPlans", "暂无目标"))}</li>`;
          if (npPlansGroupsEl) {
            npPlansGroupsEl.innerHTML = planGroups.map((g) => {
              const objLine = Number(g.line) > 0 ? String(Number(g.line)) : "", objFp = okrFilePath || g.items?.[0]?.file_path || "";
              const cntSpan = `<span class="np-okr-obj-cnt">${g.items.filter((it) => it && (it.status === "done" || it.state === "done")).length}/${g.items.length}</span>`;
              const headHtml = g.title
                ? (objFp
                  ? `<h4 class="np-okr-obj"><button type="button" class="np-okr-obj-btn" data-np-okr-obj="${esc(g.id || "")}" data-np-file-path="${esc(objFp)}" data-np-anchor-kind="heading" data-np-anchor-title="${esc(g.title)}" data-np-anchor-line="${esc(objLine)}" title="${esc(g.title)}"><span class="np-okr-obj-txt">${esc(g.title)}</span>${cntSpan}</button></h4>`
                  : `<h4 class="np-okr-obj" title="${esc(g.title)}"><span class="np-okr-obj-txt">${esc(g.title)}</span>${cntSpan}</h4>`)
                : "";
              return `<div class="np-okr-group">${headHtml}<ul class="np-list" role="list">${g.items.map(planRowHTML).join("")}</ul></div>`;
            }).join("");
          }
          if (npPlansFootEl) {
            if (okr?.exists && okrFilePath) {
              const parts = [`<button type="button" class="np-plan-src-link" data-np-okr-open data-np-file-path="${esc(okrFilePath)}" title="${esc(okrFilePath)}">${esc(tx("notes.plansFile", "okr.md"))}</button>`];
              if (okr.done_exists && okrDoneFilePath) parts.push(`<span class="np-plan-foot-sep" aria-hidden="true">·</span><button type="button" class="np-plan-src-link" data-np-okr-open data-np-file-path="${esc(okrDoneFilePath)}" title="${esc(okrDoneFilePath)}">${esc(tx("notes.plansArchive", "已归档"))} okr-done.md</button>`);
              npPlansFootEl.innerHTML = parts.join(""); npPlansFootEl.hidden = false;
            } else { npPlansFootEl.innerHTML = ""; npPlansFootEl.hidden = true; }
          }
          if (wantSmooth && hasGoals && npSecPlansEl && !notesFolded.has("plans")) {
            if (wasPlansHidden) changedEls.push(npSecPlansEl);
            else {
              const showTree = isNotebookExpanded() || notesRefExpanded.has("plans");
              changedEls.push(showTree ? npPlansGroupsEl : npPlansListEl);
            }
          }
        }
      }

      if (filesChanged) {
        const filesCntEl = $("#np-files-count");
        const filesListEl = $("#np-files-list");
        if (coldLoading) {
          _npRefExtras.files = 0;
          if (filesCntEl) filesCntEl.textContent = "";
          if (filesListEl) filesListEl.innerHTML = skelRowHTML(66);
        } else {
          const extraFiles = allFiles.slice(NOTES_COMPACT_FILES);
          _npRefExtras.files = extraFiles.length;
          if (filesCntEl) filesCntEl.textContent = allFiles.length > 0 ? String(allFiles.length) : "";
          const fileRowHTML = (f) => {
            const ext = String(f.ext || "").toLowerCase(), sub = [f.name, f.at ? hhmm(f.at) : ""].filter(Boolean).join(" · ");
            const subHtml = sub ? `<div class="np-fold" style="--stagger: 25ms"><div class="np-fold-inner"><div class="np-file-sub">${esc(sub)}</div></div></div>` : "";
            return `<li><button type="button" class="np-file" data-np-file="${esc(f.path)}" title="${esc(f.path)}"><div class="np-file-main"><svg class="np-file-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg><span class="np-file-title">${esc(f.title || f.name)}</span><span class="np-file-ext${ext === "html" || ext === "htm" ? " is-html" : ""}">${esc(ext.toUpperCase())}</span></div>${subHtml}</button></li>`;
          };
          if (filesListEl) {
            filesListEl.innerHTML = allFiles.length
              ? allFiles.slice(0, NOTES_COMPACT_FILES).map(fileRowHTML).join("") + (extraFiles.length ? `<li class="np-fold np-fold-more" style="--stagger: 45ms"><div class="np-fold-inner"><ul class="np-list">${extraFiles.map(fileRowHTML).join("")}</ul></div></li>` : "")
              : `<li class="np-empty">${esc(tx("notes.emptyFiles", "今日暂无新产物"))}</li>`;
          }
          if (wantSmooth && filesListEl && !notesFolded.has("files")) changedEls.push(filesListEl);
        }
      }

      if (timersChanged) {
        const timersCntEl = $("#np-timers-count");
        const timersListEl = $("#np-timers-list");
        if (coldLoading) {
          _npRefExtras.timers = 0;
          if (timersCntEl) timersCntEl.textContent = "";
          if (timersListEl) timersListEl.innerHTML = skelRowHTML(54);
        } else {
          const extraTimers = allTimers.slice(NOTES_COMPACT_TIMERS);
          _npRefExtras.timers = extraTimers.length;
          if (timersCntEl) timersCntEl.textContent = allTimers.length > 0 ? String(allTimers.length) : "";
          const timerRowHTML = (tm) => {
            const clk = formatNotebookTimerClock(tm.next_run), freq = formatNotebookTimerFreq(tm.spec);
            const tip = tx("notes.timerOpenTitle", "查看定时详情：{text}", { text: tm.text || "" });
            return `<li><button type="button" class="np-timer np-timer-btn" data-np-timer="${esc(tm.id || "")}" data-np-timer-spec="${esc(tm.spec || "")}" data-np-timer-text="${esc(tm.text || "")}" data-np-timer-next="${esc(tm.next_run || "")}" title="${esc(tip)}"><span class="np-timer-at">${esc(clk)}</span><span class="np-timer-txt">${esc(tm.text)}</span>${freq ? `<span class="np-timer-freq">${esc(freq)}</span>` : "<span></span>"}</button></li>`;
          };
          if (timersListEl) {
            timersListEl.innerHTML = allTimers.length
              ? allTimers.slice(0, NOTES_COMPACT_TIMERS).map(timerRowHTML).join("") + (extraTimers.length ? `<li class="np-fold np-fold-more" style="--stagger: 45ms"><div class="np-fold-inner"><ul class="np-list">${extraTimers.map(timerRowHTML).join("")}</ul></div></li>` : "")
              : `<li class="np-empty">${esc(tx("notes.emptyTimers", "暂无待跑定时"))}</li>`;
          }
          if (wantSmooth && timersListEl && !notesFolded.has("timers")) changedEls.push(timersListEl);
        }
      }

      if (!opts.skipSyncExpanded) syncNotebookExpanded();
      else syncNotebookRefSections();
    };

    if (wantMorph && typeof runNotebookMorph === "function") {
      runNotebookMorph(applyDom, { skipRowFlip: true });
      for (const el of changedEls) if (el && !el.hidden) gmIn(el, fadeCls);
    } else {
      _inNotebookColdReveal = isColdReveal;
      try { applyDom(); } finally { _inNotebookColdReveal = false; }
      if (!coldLoading) clearNotebookColdHydrating(true);
      if (wantSmooth) for (const el of changedEls) if (el && !el.hidden) gmIn(el, fadeCls);
    }
  }

  let _noNotesAnimRAF = 0, _notesClosingTimer = 0, _notesCloseOnEnd = null;
  function clearNotesPendingTimers() {
    clearTimeout(_notesReturnAnimTimer); _notesReturnAnimTimer = 0;
    clearTimeout(_notesDeferredRenderTimer); _notesDeferredRenderTimer = 0;
  }
  function clearNotesDismissMotion(col = $("#v-collie")) {
    if (_notesClosingTimer) { clearTimeout(_notesClosingTimer); _notesClosingTimer = 0; }
    if (_notesCloseOnEnd && notesPane) {
      notesPane.removeEventListener?.("transitionend", _notesCloseOnEnd);
      notesPane.removeEventListener?.("transitioncancel", _notesCloseOnEnd);
      _notesCloseOnEnd = null;
    }
    col?.classList?.remove("is-notes-closing");
    if (notesPane) {
      notesPane.classList?.remove("is-drag-dismissing");
      clearSheetDismissMotion(notesPane);
    }
    if (notesScrim) {
      notesScrim.classList?.remove("is-drag-dismissing");
      clearSheetDismissMotion(notesScrim);
    }
  }
  function syncNotebookVisibility(opts = {}) {
    const col = $("#v-collie");
    if (!col || !notesPane) return;
    const immediate = !!opts.immediate, appEl = $("#app");
    const blockedByDrawer = !!(activeThreadRoot || activeWorkerKey || appEl?.classList?.contains("has-drawer") || appEl?.classList?.contains("has-file") || appEl?.classList?.contains("has-thread") || appEl?.classList?.contains("has-worker"));
    const blockedByPopover = hasTopRightOverlay();
    if (view !== "collie" && isWideNotesViewport()) {
      sidePaneOverlay = ""; notesOpen = false;
      document.body?.classList?.toggle("collie-has-notes", false);
      return;
    }
    const prevMode = notesPane.getAttribute("data-side-mode") || sidePaneActiveMode;
    const wideNotes = isWideNotesViewport(), drawerMode = !wideNotes;
    const drawerChanged = _lastNotesDrawerMode !== null && _lastNotesDrawerMode !== drawerMode;
    let wantOpen = false, keepSlot = false;
    if (view === "collie" && !blockedByDrawer) {
      if (wideNotes) {
        sidePaneOverlay = ""; keepSlot = sidePanePref !== "none"; wantOpen = keepSlot && !blockedByPopover;
        if (sidePanePref !== "none") sidePaneActiveMode = normalizeNotesTab(sidePanePref);
      } else {
        if (blockedByPopover) sidePaneOverlay = "";
        wantOpen = keepSlot = !!sidePaneOverlay;
        if (sidePaneOverlay) sidePaneActiveMode = normalizeNotesTab(sidePaneOverlay);
      }
    } else sidePaneOverlay = "";
    const wasHidden = notesPane.classList.contains("is-hidden"), hadNotes = col.classList.contains("has-notes");
    const stateUnchanged = (wasHidden === !wantOpen) && (hadNotes === keepSlot), modeChanged = prevMode !== sidePaneActiveMode;
    if (stateUnchanged && !modeChanged && !drawerChanged && !wantOpen && !opts.force) {
      if (_lastNotesDrawerMode === null) _lastNotesDrawerMode = drawerMode;
      notesOpen = false;
      return;
    }
    _lastNotesDrawerMode = drawerMode;
    if (!wantOpen || immediate || drawerChanged) stopNotebookMorph();
    const suppressAnim = immediate && (!stateUnchanged || drawerChanged);
    if (suppressAnim) {
      col.classList.add("no-notes-anim");
      if (_noNotesAnimRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(_noNotesAnimRAF); _noNotesAnimRAF = 0; }
    }
    if (drawerChanged) {
      clearNotesPendingTimers();
      clearNotesDismissMotion(col);
      notesPane._pendingDismissMotion = null;
      notesPane.classList.remove("is-handoff-in", "is-return-in", "is-dragging", "is-sheet-spring");
      if (notesPane.style) notesPane.style.transform = "";
      if (notesScrim?.style) notesScrim.style.opacity = "";
      if (npBodyEl && !drawerMode && !notesExpanded) npBodyEl.scrollTop = 0;
    }
    const mode = normalizeNotesTab(sidePaneActiveMode);
    sidePaneActiveMode = mode;
    const preSideW = (typeof opts.sideW === "number" && opts.sideW >= 0)
      ? opts.sideW
      : (view === "collie" && !blockedByDrawer && keepSlot && wideNotes
          ? (immediate ? (appEl?.classList?.contains("side-collapsed") ? SIDE_RAIL_W : expandedSideW()) : currentSideW())
          : -1);
    const dragMotion = notesPane._pendingDismissMotion || null;
    notesPane._pendingDismissMotion = null;
    const reducedMotion = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    notesOpen = wantOpen;
    if (hadNotes !== keepSlot) col.classList.toggle("has-notes", keepSlot);
    if (keepSlot || wideNotes || immediate || reducedMotion) {
      clearNotesDismissMotion(col);
    } else if ((hadNotes || !wasHidden) && !keepSlot && !wideNotes) {
      clearNotesDismissMotion(col);
      col.classList.add("is-notes-closing");
      if (dragMotion) {
        notesPane.classList.add("is-drag-dismissing");
        if (notesScrim) notesScrim.classList.add("is-drag-dismissing");
        applySheetDismissMotion(notesPane, notesScrim, dragMotion);
      }
      const closeMs = dragMotion ? dragMotion.durationMs : (innerWidth <= 760 ? 200 : 195);
      const settleClose = (ev) => {
        if (ev && ev.target !== notesPane) return;
        if (ev && ev.propertyName && ev.propertyName !== "transform") return;
        clearNotesDismissMotion(col);
        clearSheetWillChange(notesPane);
        if (notesScrim) clearSheetWillChange(notesScrim);
      };
      _notesCloseOnEnd = settleClose;
      notesPane.addEventListener?.("transitionend", settleClose);
      _notesClosingTimer = setTimeout(settleClose, closeMs + 60);
    }
    const wantBodyNotes = keepSlot && wideNotes;
    if (document.body?.classList?.contains("collie-has-notes") !== wantBodyNotes) {
      document.body?.classList?.toggle("collie-has-notes", wantBodyNotes);
      if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
    }
    const shiftMode = view === "collie" && !blockedByDrawer && keepSlot ? "notes" : "none";
    if (opts.deferShift) {
      _collieShiftMode = shiftMode;
      _collieShiftTarget = shiftMode === "notes" && wideNotes ? computeCollieShiftPx(280, preSideW) : 0;
    } else syncCollieLeftShift(shiftMode, { immediate: immediate || view !== "collie" || blockedByDrawer, sideW: preSideW });
    if (wasHidden !== !wantOpen) {
      const openSettleMs = opts.fromDrawerClose ? 330 : (wideNotes ? 280 : 290);
      notesPane._slideSettleAt = (!immediate && wantOpen) ? performance.now() + openSettleMs : 0;
      if (innerWidth <= 760 || (!wantOpen && !wideNotes)) {
        if (immediate || reducedMotion) { clearSheetWillChange(notesPane); if (notesScrim) clearSheetWillChange(notesScrim); }
        else {
          const wcMs = !wantOpen ? ((dragMotion ? dragMotion.durationMs : (innerWidth <= 760 ? 200 : 195)) + 60) : 300;
          promoteSheetWillChange(notesPane, "transform", wcMs);
          if (notesScrim) promoteSheetWillChange(notesScrim, "opacity", wcMs);
        }
      }
      notesPane.classList.toggle("is-handoff-in", !!(wantOpen && opts.fromDrawerClose && !immediate));
      notesPane.classList.toggle("is-hidden", !wantOpen);
      if (!wantOpen) { clearNotesPendingTimers(); clearNotebookColdHydrating(false); notesPane.classList.remove("is-return-in"); }
    } else if (!wantOpen) {
      notesPane._slideSettleAt = 0; clearNotesPendingTimers(); clearNotebookColdHydrating(false); notesPane.classList.remove("is-handoff-in", "is-return-in");
    }
    notesPane.setAttribute("data-side-mode", mode);
    notesPane.setAttribute("aria-label", mode === "pins" ? tx("notes.titlePins", "小本本 · 书签") : tx("notes.titleThreads", "小本本 · 话题"));
    if (!wantOpen) {
      const ae = document.activeElement;
      if (ae && notesPane.contains?.(ae) && typeof ae.blur === "function") ae.blur();
    }
    notesPane.setAttribute("aria-hidden", wantOpen ? "false" : "true");
    if ("inert" in notesPane) notesPane.inert = !wantOpen;
    if (drawerMode && wantOpen) {
      notesPane.setAttribute("role", "dialog");
      notesPane.setAttribute("aria-modal", "true");
    } else {
      notesPane.removeAttribute?.("role");
      notesPane.removeAttribute?.("aria-modal");
    }
    const tabMap = { threads: ["np-tab-threads", npTabThreadsBtn, npPanelThreadsEl], pins: ["np-tab-pins", npTabPinsBtn, npPanelPinsEl] };
    npSecTasksEl?.setAttribute("aria-labelledby", tabMap[mode][0]);
    for (const k of NOTES_TABS) {
      const [, btn, panel] = tabMap[k];
      const on = k === mode;
      if (btn) { btn.classList.toggle("on", on); btn.setAttribute("aria-selected", on ? "true" : "false"); btn.tabIndex = on ? 0 : -1; }
      if (panel) panel.hidden = !on;
    }
    const swapDone = opts.animateModeSwap && !opts.skipSwapFlip && modeChanged && !wasHidden && !immediate && wantOpen && gmNotes();
    if (notesBtn) {
      notesBtn.classList.toggle("on", wantOpen);
      notesBtn.classList.toggle("is-card-open", wantOpen);
      notesBtn.setAttribute("aria-pressed", wantOpen ? "true" : "false");
      notesBtn.setAttribute("aria-hidden", wantOpen ? "true" : "false");
      notesBtn.tabIndex = wantOpen ? -1 : 0;
      if (wantOpen && document.activeElement === notesBtn && typeof notesBtn.blur === "function") notesBtn.blur();
    }
    if (wantOpen) {
      if (immediate && wideNotes && isNotebookColdLoading()) {
        notesPane.classList.add("is-np-cold-hydrating");
        if (_nbColdHydrateTimer) clearTimeout(_nbColdHydrateTimer);
        _nbColdHydrateTimer = setTimeout(() => clearNotebookColdHydrating(true), 450);
      } else if (!immediate) {
        clearNotebookColdHydrating(false);
      }
      if (wideNotes && !col.hidden && !col.classList.contains("is-parked") && (_lastCollieTopH <= 0 || drawerChanged)) scheduleCollieLayoutBatch({ topHeight: true });
      renderNotebook({ noMorph: true, skipSyncExpanded: true });
      if (mode === "threads") renderCollieThreadsMenu();
      if (typeof renderNotebookPins === "function") renderNotebookPins();
      if (opts.animateModeSwap && modeChanged && !wasHidden && !immediate) {
        const incoming = tabMap[mode][2];
        for (const k of NOTES_TABS) if (k !== mode) tabMap[k][2]?.classList?.remove("is-mode-entering");
        if (incoming) {
          clearTimeout(_npModeAnimTimer);
          incoming.classList.remove("is-mode-entering"); void incoming.offsetWidth; incoming.classList.add("is-mode-entering");
          _npModeAnimTimer = setTimeout(() => { _npModeAnimTimer = 0; incoming.classList.remove("is-mode-entering"); }, 200);
        }
        if (swapDone) swapDone();
      }
    } else if (drawerChanged && typeof renderNotebookPins === "function") renderNotebookPins();
    syncNotebookExpanded();
    if (!wantOpen && !wasHidden) flushPendingUnreadAnchor();
    if (suppressAnim) {
      if (typeof requestAnimationFrame === "function") {
        _noNotesAnimRAF = requestAnimationFrame(() => { _noNotesAnimRAF = requestAnimationFrame(() => { _noNotesAnimRAF = 0; col.classList.remove("no-notes-anim"); }); });
      } else col.classList.remove("no-notes-anim");
    }
  }
  function switchNotebookTab(nextTab) {
    const mode = normalizeNotesTab(nextTab);
    if (sidePaneActiveMode === mode && notesOpen) return;
    const shouldMorph = notesOpen && !notesPane?.classList?.contains("is-hidden");
    const run = () => {
      sidePaneActiveMode = mode;
      if (isWideNotesViewport()) persistSidePanePref(mode);
      else sidePaneOverlay = mode;
      if (mode === "threads") {
        if (!notebookData) loadNotebook(false);
        const entries = allKnownEntries();
        renderCollieThreadsMenu(computeReplyThreads(entries), entries);
      }
      syncNotebookVisibility({ animateModeSwap: true, skipSwapFlip: shouldMorph });
    };
    if (shouldMorph) runNotebookMorph(run, { swapTab: true, skipRowFlip: true, resetScrollTop: true });
    else { run(); if (npBodyEl) npBodyEl.scrollTop = 0; }
  }
  let _notesDeferredRenderTimer = 0, _notesIdlePreRenderTimer = 0, _notesIdlePreRenderIdle = 0;
  function clearNotesIdlePreRender() {
    if (_notesIdlePreRenderTimer) { clearTimeout(_notesIdlePreRenderTimer); _notesIdlePreRenderTimer = 0; }
    if (_notesIdlePreRenderIdle && typeof cancelIdleCallback === "function") { cancelIdleCallback(_notesIdlePreRenderIdle); _notesIdlePreRenderIdle = 0; }
  }
  function scheduleNotesIdlePreRender() {
    clearNotesIdlePreRender();
    if (!notesPane || notesOpen || !notebookData || view !== "collie") return;
    const run = () => {
      clearNotesIdlePreRender();
      if (!notesOpen && notebookData && view === "collie") {
        renderNotebook({ noMorph: true });
        if (typeof renderCollieThreadsMenu === "function") renderCollieThreadsMenu();
        if (typeof renderNotebookPins === "function") renderNotebookPins();
      }
    };
    if (typeof requestIdleCallback === "function") _notesIdlePreRenderIdle = requestIdleCallback(run, { timeout: 220 });
    else _notesIdlePreRenderTimer = setTimeout(run, 120);
  }
  function loadNotebook(force = false) {
    if (_nbFetchPromise) {
      if (!force || (performance.now() - _nbFetchStartedAt) < 1200) return _nbFetchPromise;
    } else if (notebookFetching && !force) {
      return Promise.resolve();
    }
    const mySeq = ++_nbFetchSeq;
    const wasColdLoading = isNotebookColdLoading();
    notebookFetching = true;
    _nbInitialLoadArmed = false;
    _nbFetchStartedAt = performance.now();
    const pinSeqBefore = _topicPinSeq;
    const p = (async () => {
      try {
        const r = await api("/api/super/notebook");
        if (mySeq !== _nbFetchSeq) return;
        if (r && typeof r === "object") {
          const prevData = notebookData;
          const prevBodySig = prevData ? notebookBodyFingerprint(prevData) : "";
          const nextBodySig = notebookBodyFingerprint(r);
          notebookData = r;
          _nbLoadSettled = true;
          const bodyUnchanged = !!prevData && !wasColdLoading && !_lastNbColdLoading && nextBodySig === prevBodySig && !!_lastNotebookRenderKey;
          const canCheckPins = hasExplicitPinnedTopics(r) && _topicPinSeq === pinSeqBefore && !pinnedTopicsLocal.size && !_pinnedTopicsMigrating;
          const pinsUnchanged = !canCheckPins || (serverHasPinnedTopics && notebookPinnedTopicsSig(r.pinned_topics) === notebookPinnedTopicsSig(sup?.pinned_topics));
          if (bodyUnchanged && pinsUnchanged) return;
          const applyLoaded = () => {
            let pinsChanged = false;
            if (hasExplicitPinnedTopics(r) && _topicPinSeq === pinSeqBefore && !pinnedTopicsLocal.size && !_pinnedTopicsMigrating) {
              pinsChanged = reconcileNotebookPinnedTopics(r.pinned_topics, { skipRender: notesOpen }) === true;
            }
            if (notesOpen) {
              renderNotebook({ smooth: true, forceTasksRender: pinsChanged });
            }
          };
          if (notesOpen) {
            const remain = notesPane?._slideSettleAt ? (notesPane._slideSettleAt - performance.now()) : 0;
            if (remain > 16) {
              clearTimeout(_notesDeferredRenderTimer);
              _notesDeferredRenderTimer = setTimeout(() => { _notesDeferredRenderTimer = 0; if (notesOpen) applyLoaded(); }, Math.min(420, Math.ceil(remain)));
            } else applyLoaded();
          } else if (typeof isLayoutGliding === "function" && isLayoutGliding()) {
            clearTimeout(_notesDeferredRenderTimer);
            _notesDeferredRenderTimer = setTimeout(() => {
              _notesDeferredRenderTimer = 0;
              if (notesOpen) {
                const rem = notesPane?._slideSettleAt ? (notesPane._slideSettleAt - performance.now()) : 0;
                if (rem > 16) {
                  _notesDeferredRenderTimer = setTimeout(() => { _notesDeferredRenderTimer = 0; if (notesOpen) applyLoaded(); }, Math.min(420, Math.ceil(rem)));
                } else applyLoaded();
              } else {
                if (hasExplicitPinnedTopics(r) && _topicPinSeq === pinSeqBefore && !pinnedTopicsLocal.size && !_pinnedTopicsMigrating) {
                  reconcileNotebookPinnedTopics(r.pinned_topics);
                }
                scheduleNotesIdlePreRender();
              }
            }, 340);
          } else {
            if (hasExplicitPinnedTopics(r) && _topicPinSeq === pinSeqBefore && !pinnedTopicsLocal.size && !_pinnedTopicsMigrating) {
              reconcileNotebookPinnedTopics(r.pinned_topics);
            }
            scheduleNotesIdlePreRender();
          }
        }
      } catch {
        if (mySeq === _nbFetchSeq) {
          _nbLoadSettled = true;
          notebookFetching = false;
          _nbInitialLoadArmed = false;
          if (!notebookData && notesOpen && _lastNbColdLoading) {
            const remain = notesPane?._slideSettleAt ? (notesPane._slideSettleAt - performance.now()) : 0;
            if (remain > 16) {
              clearTimeout(_notesDeferredRenderTimer);
              _notesDeferredRenderTimer = setTimeout(() => { _notesDeferredRenderTimer = 0; if (notesOpen && !notebookData) renderNotebook({ smooth: true }); }, Math.min(420, Math.ceil(remain)));
            } else renderNotebook({ smooth: true });
          }
        }
      } finally {
        if (mySeq === _nbFetchSeq) {
          notebookFetching = false;
          _nbInitialLoadArmed = false;
          _nbFetchPromise = null;
        }
      }
    })();
    _nbFetchPromise = p;
    return p;
  }
  function scheduleNotebookRefresh(sig = "") {
    if (!notesOpen) return;
    if (sig && sig === notebookLastRefreshSig && notebookData) return;
    if (sig) notebookLastRefreshSig = sig;
    if (notebookRefreshTimer) return;
    notebookRefreshTimer = setTimeout(() => { notebookRefreshTimer = 0; if (view === "collie" && notesOpen) loadNotebook(false); }, 2500);
  }
  function openFromNotebook(fn) {
    const ret = captureNotesReturnTo();
    if (!isWideNotesViewport()) sidePaneOverlay = "";
    fn(ret);
  }
  notesBtn?.addEventListener("click", () => {
    if (view !== "collie") return;
    clearDrawerReturnStack({ syncHistory: true });
    if (notesOpen) {
      if (isWideNotesViewport()) persistSidePanePref("none");
      else sidePaneOverlay = "";
      syncNotebookVisibility();
      return;
    }
    closeAllColliePopovers();
    const targetMode = normalizeNotesTab(sidePaneActiveMode);
    if (isWideNotesViewport()) persistSidePanePref(targetMode);
    else sidePaneOverlay = targetMode;
    if (!notebookData) _nbInitialLoadArmed = true;
    const hadThread = !!activeThreadRoot, hadWorker = !!activeWorkerKey, hadFile = !!$("#app")?.classList?.contains("has-file");
    if (hadThread || hadWorker || hadFile) {
      if (targetMode === "threads") { const entries = allKnownEntries(); renderCollieThreadsMenu(computeReplyThreads(entries), entries); }
      if (hadThread) closeThreadDrawer({ rerender: true, dismissAll: true });
      if (hadWorker) closeWorkerDrawer({ dismissAll: true });
      if (hadFile) closeFilePane({ dismissAll: true });
    } else syncNotebookVisibility();
    loadNotebook(true);
  });
  const hideNotebookFromCard = (ev) => {
    ev?.stopPropagation?.();
    if (isWideNotesViewport()) persistSidePanePref("none");
    else sidePaneOverlay = "";
    syncNotebookVisibility();
  };
  $("#np-close")?.addEventListener("click", hideNotebookFromCard);
  npExpBtn?.addEventListener("click", (ev) => { ev.preventDefault(); ev.stopPropagation(); setNotesExpanded(!notesExpanded); });
  notesScrim?.addEventListener("click", hideNotebookFromCard);
  bindDrawerSheetDrag(
    notesPane,
    notesScrim,
    [$("#np-handle"), npHeadEl],
    () => notesOpen && !isWideNotesViewport(),
    () => { fileNavStack = []; clearDrawerReturnStack({ syncHistory: true }); hideNotebookFromCard(); },
    { scrollAreas: [$("#np-body")] },
  );
  for (const [k, btn] of [["threads", npTabThreadsBtn], ["pins", npTabPinsBtn]]) {
    btn?.addEventListener("click", (ev) => { ev.preventDefault(); ev.stopPropagation(); switchNotebookTab(k); });
  }
  npTabsEl?.addEventListener("keydown", (ev) => {
    if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(ev.key)) return;
    ev.preventDefault();
    const cur = NOTES_TABS.indexOf(normalizeNotesTab(sidePaneActiveMode));
    const nextTab = NOTES_TABS[ev.key === "Home" ? 0 : ev.key === "End" ? NOTES_TABS.length - 1 : (cur + (ev.key === "ArrowRight" ? 1 : -1) + NOTES_TABS.length) % NOTES_TABS.length];
    switchNotebookTab(nextTab);
    ({ threads: npTabThreadsBtn, pins: npTabPinsBtn })[nextTab]?.focus?.();
  });
  notesPane?.addEventListener("keydown", (ev) => {
    if ((ev.key !== "ArrowDown" && ev.key !== "ArrowUp") || ev.target?.matches?.("[role=tab], input, textarea")) return;
    const rowSel = ".th-pop-item, .th-wk-sub, .np-pin-row, .np-plan-row, .np-file, .np-timer-btn";
    const rows = [...(notesPane.querySelectorAll?.(rowSel) || [])].filter((el) => el.offsetParent !== null);
    if (!rows.length) return;
    const i = rows.indexOf(ev.target?.closest?.(rowSel));
    const next = rows[ev.key === "ArrowDown" ? Math.min(rows.length - 1, i + 1) : Math.max(0, i < 0 ? 0 : i - 1)];
    if (next) { ev.preventDefault(); next.focus?.(); }
  });
  notesPane?.addEventListener("click", (ev) => {
    if (ev.target.closest("#np-close, #np-handle, #np-exp-btn, .np-pin-grp, [data-unpin], [data-goto-pin]")) return;
    const tabBtn = ev.target.closest("[data-np-tab]");
    if (tabBtn) { ev.preventDefault(); ev.stopPropagation(); switchNotebookTab(tabBtn.dataset.npTab); return; }
    if (ev.target.closest("#np-tabs, [data-th-pick], [data-th-pin], [data-th-continue], [data-th-worker], [data-th-standalone-worker], [data-th-inactive-toggle]")) return;
    const foldBtn = ev.target.closest("[data-np-fold]");
    if (foldBtn) { ev.preventDefault(); ev.stopPropagation(); toggleNotebookRefFold(foldBtn.dataset.npFold); return; }
    const refMoreBtn = ev.target.closest("[data-np-ref-more]");
    if (refMoreBtn) { ev.preventDefault(); ev.stopPropagation(); toggleNotebookRefExpand(refMoreBtn.dataset.npRefMore); return; }
    const planBtn = ev.target.closest("[data-np-plan], [data-np-okr-obj], [data-np-okr-open]");
    if (planBtn) {
      ev.preventDefault(); ev.stopPropagation();
      const fp = planBtn.dataset.npFilePath || notebookData?.okr?.file_path || "";
      if (fp) {
        openFromNotebook((ret) => {
          const anchorTitle = String(planBtn.dataset.npAnchorTitle || "").trim(), anchorLine = Number(planBtn.dataset.npAnchorLine) || 0;
          const anchor = (anchorTitle || anchorLine > 0) ? { kind: String(planBtn.dataset.npAnchorKind || "").trim() || "item", title: anchorTitle, objective: String(planBtn.dataset.npAnchorObj || "").trim(), line: anchorLine } : null;
          const openOpts = {};
          if (ret) openOpts.returnTo = ret;
          if (anchor) openOpts.anchor = anchor;
          openFile(fp, Object.keys(openOpts).length ? openOpts : undefined);
        });
      }
      return;
    }
    const fBtn = ev.target.closest("[data-np-file]");
    if (fBtn) {
      ev.preventDefault();
      const fp = fBtn.dataset.npFile;
      if (fp) {
        if (IMG_EXT.test(fp)) {
          const { items, index } = collectNotebookImageGallery(fp, fBtn.closest?.("#np-files-list") || $("#np-files-list"));
          if (items.length) openLightbox(items, index);
          return;
        }
        openFromNotebook((ret) => openFile(fp, ret ? { returnTo: ret } : undefined));
      }
      return;
    }
    const tmBtn = ev.target.closest("[data-np-timer]");
    if (tmBtn) {
      ev.preventDefault(); ev.stopPropagation();
      const tmId = String(tmBtn.dataset.npTimer || "").trim();
      if (!isWideNotesViewport()) {
        sidePaneOverlay = "";
        syncNotebookVisibility();
      }
      clearDrawerReturnStack({ syncHistory: false });
      pendingFocusTimerId = tmId;
      autoTab = "timers";
      store.set("autoTab", "timers");
      if (location.hash === "#/auto") openAuto();
      else {
        location.hash = "#/auto";
        if (view !== "auto") route();
      }
      return;
    }
    const taskWkBtn = ev.target.closest("[data-np-task-worker]");
    if (taskWkBtn) {
      ev.preventDefault(); ev.stopPropagation();
      const worker = taskWkBtn.dataset.npTaskWorker || taskWkBtn.dataset.npWorker || "";
      if (worker) {
        const { npTitle: taskTitle = "", npNote: taskNote = "", npEntry: entryId = "", npPath: taskPath = "" } = taskWkBtn.dataset;
        openFromNotebook((ret) => openWorkerDrawer({ worker, title: taskTitle, note: taskNote, entryId, taskPath, ...(ret ? { returnTo: ret } : {}) }));
      }
      return;
    }
    const taskDocBtn = ev.target.closest("[data-np-task-doc]");
    if (taskDocBtn) {
      ev.preventDefault(); ev.stopPropagation();
      const fp = taskDocBtn.dataset.npTaskDoc || taskDocBtn.dataset.npFilePath || "";
      if (fp) openFromNotebook((ret) => openFile(fp, ret ? { returnTo: ret } : undefined));
      return;
    }
    const taskJumpBtn = ev.target.closest("[data-np-task-jump]");
    if (taskJumpBtn) {
      ev.preventDefault(); ev.stopPropagation();
      const { npUrgency: urgency = "", npThreadRoot: threadRoot = "", npTargetEntry: targetEntry = "", npEntry: entryId = "" } = taskJumpBtn.dataset;
      const focusId = targetEntry || entryId || threadRoot;
      if (threadRoot) {
        openFromNotebook((ret) => openThreadDrawer(threadRoot, focusId, focusId, { urgentTone: urgency, ...(ret ? { returnTo: ret } : {}) }));
        return;
      }
      if (focusId) {
        if (!isWideNotesViewport()) sidePaneOverlay = "";
        clearDrawerReturnStack({ syncHistory: false });
        if (!isWideNotesViewport()) syncNotebookVisibility();
        jumpToNotebookEntry(focusId, urgency);
      }
      return;
    }
    const taskToggleBtn = ev.target.closest("[data-np-task-toggle]");
    if (taskToggleBtn) {
      ev.preventDefault(); ev.stopPropagation();
      toggleNotebookTaskExpand(taskToggleBtn.dataset.npTaskToggle || taskToggleBtn.dataset.npTask || "");
      return;
    }
    const taskBtn = ev.target.closest("[data-np-task]");
    if (taskBtn && !taskBtn.dataset.npTaskToggle) {
      ev.preventDefault(); ev.stopPropagation();
      const { npWorker: worker = "", npEntry: entryId = "", npTitle: taskTitle = "", npNote: taskNote = "", npPath: taskPath = "", npFilePath: filePath = "" } = taskBtn.dataset;
      if (worker) {
        openFromNotebook((ret) => openWorkerDrawer({ worker, title: taskTitle, note: taskNote, entryId, taskPath, ...(ret ? { returnTo: ret } : {}) }));
      } else if (filePath) {
        openFromNotebook((ret) => openFile(filePath, ret ? { returnTo: ret } : undefined));
      } else if (entryId) {
        if (!isWideNotesViewport()) sidePaneOverlay = "";
        clearDrawerReturnStack({ syncHistory: false });
        if (!isWideNotesViewport()) syncNotebookVisibility();
        jumpToNotebookEntry(entryId);
      } else {
        if (!isWideNotesViewport()) {
          sidePaneOverlay = "";
          syncNotebookVisibility();
        }
        clearDrawerReturnStack({ syncHistory: false });
        autoTab = "memory";
        store.set("autoTab", "memory");
        location.hash = "#/auto";
      }
      return;
    }
    if (ev.target.closest(".np-task-exp")) { ev.stopPropagation(); return; }
    if (ev.target.closest("[data-np-expand]")) { ev.preventDefault(); ev.stopPropagation(); setNotesExpanded(true); return; }
    if (!isWideNotesViewport()) return;
    if (ev.target.closest("button, a, input, textarea, select, [role='button'], [role='tab'], .th-row-wrap, .np-pin-row")) return;
    const sel = window.getSelection?.();
    if (sel && !sel.isCollapsed && typeof notesPane.contains === "function" && notesPane.contains(sel.anchorNode)) return;
    ev.preventDefault();
    setNotesExpanded(!notesExpanded);
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key !== "Escape" || ev.defaultPrevented || !notesOpen || superSearchOpen || document.querySelector("dialog[open]")) return;
    if (!isWideNotesViewport()) { sidePaneOverlay = ""; syncNotebookVisibility(); }
    else if (notesExpanded) setNotesExpanded(false);
  });
  if (typeof ResizeObserver === "function") {
    const collieTopEl = $("#v-collie .collie-top");
    if (collieTopEl) new ResizeObserver((entries) => {
      if (isLayoutGliding()) return;
      syncCollieTopHeight(entries?.[0]?.borderBoxSize?.[0]?.blockSize || entries?.[0]?.contentRect?.height || 0);
    }).observe(collieTopEl);
  }
  let lastLayoutResizeW = innerWidth;
  window.addEventListener("resize", () => {
    const wChanged = innerWidth !== lastLayoutResizeW;
    const nbModeChanged = _lastNotesDrawerMode !== null && _lastNotesDrawerMode !== isNotesDrawerMode();
    lastLayoutResizeW = innerWidth;
    if (!wChanged && !nbModeChanged && !activeWorkerKey && (!pane || pane.hidden)) return;
    finishDrawerGlide(true); finishSideGlide(true);
    if (view === "collie" && (wChanged || nbModeChanged)) { stopNotebookMorph(); clearCollieShiftInline(); syncCollieTopHeight(); syncNotebookVisibility({ immediate: true }); }
    if (wChanged) {
      const histSyncNow = isDrawerHistorySyncEnabled();
      if (histSyncNow !== drawerHistorySyncActive) { drawerHistorySyncActive = histSyncNow; if (!histSyncNow) drawerHistoryGen++; }
      syncDrawerBackButtons();
    }
    const desktopMode = isDesktopDrawerViewport();
    if (!desktopMode) for (const el of [pane, tdDrawer, wdDrawer]) if (el?.style) el.style.width = "";
    if (pane && !pane.hidden) { if (desktopMode) setFileW(unifiedDrawerW()); syncFileWidenUI(); }
    if (activeWorkerKey) { if (wChanged) applyWorkerWidth(); if (curWdMode() === "screen") fitWdTerm(); }
  }, { passive: true });
