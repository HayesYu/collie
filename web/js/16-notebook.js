  // ───────────────────────────── Unified Minimalist Right Floating Side Card（「小本本」第一组内联斜杠切换：进行中 / 话题）
  // NOTES_WIDE_MIN is declared up with the early layout constants so the
  // hoisted isWideNotesViewport()/currentColW() boot path is TDZ-safe (#t16694).
  const NOTES_COMPACT_TASKS = 3;
  const NOTES_COMPACT_PLANS = 3;
  const NOTES_COMPACT_FILES = 2;
  const NOTES_COMPACT_TIMERS = 1;
  const THREADS_COMPACT_ACTIVE = 3;
  const notesPane = $("#notes-pane");
  const notesScrim = $("#notes-scrim");
  const notesBtn = $("#open-notes-btn");
  const notesBtnDot = $("#open-notes-dot");
  const npTabsEl = $("#np-tabs");
  const npTabNotesBtn = $("#np-tab-notes");
  const npTabThreadsBtn = $("#np-tab-threads");
  const npSecTasksEl = $("#np-sec-tasks");
  const npPanelTasksEl = $("#np-panel-tasks");
  const npPanelThreadsEl = $("#np-panel-threads");
  const npTasksMoreEl = $("#np-tasks-more");
  const npThreadsMoreEl = $("#np-threads-more");
  const npPlansCountEl = $("#np-plans-count");
  const npPlansOpenEl = $("#np-plans-open");
  const npPlansMoreEl = $("#np-plans-more");
  const npPlansListEl = $("#np-plans-list");
  const npPlansTreeEl = $("#np-plans-tree");
  const npPlansGroupsEl = $("#np-plans-groups");
  const npPlansFootEl = $("#np-plans-foot");
  const npDateEl = $("#np-date");
  const npHeadEl = $("#np-head");
  const npBodyEl = $("#np-body");
  const thHeadDot = $("#collie-threads-dot");
  const npThreadsBarEl = $("#np-threads-bar");
  const npThreadsReadAllEl = $("#np-threads-read-all");
  const thPopList = $("#collie-threads-list");
  const normalizeSidePanePref = (v) => (v === "notes" || v === "threads" || v === "none") ? v : "";
  let sidePanePref = (() => {
    const saved = normalizeSidePanePref(store.get("sidePane", ""));
    if (saved) return saved;
    return store.get("notesClosed", false) ? "none" : "threads";
  })();
  let sidePaneOverlay = ""; // "" | "notes" | "threads" on < 1360px
  let sidePaneActiveMode = sidePanePref === "notes" ? "notes" : "threads";
  let notebookData = null;
  let notebookFetching = false;
  let notebookRefreshTimer = 0;
  let notebookLastRefreshSig = "";
  let notesOpen = false;
  let notesExpanded = false;
  let threadsExpanded = false;
  let plansExpanded = false;
  let _npPlansCanExpand = false;
  let _npPlansAnimTimer = 0;
  let _npHasExtraTasks = false;
  let _npHasExtraThreads = false;
  let _lastCollieTopH = 0;
  let _lastNotebookRenderKey = "";
  let _collieShiftMode = null; // null | "none" | "notes"
  let _collieShiftCur = 0;
  let _collieShiftTarget = 0;
  let _collieShiftRAF = 0;
  let _npModeAnimTimer = 0;

  // Hoisted function declarations rather than late const arrows: the
  // synchronous side-collapsed restore (if (sideCollapsed) setSideCollapsed(...)
  // in the sidebar setup block) runs during the IIFE's initial evaluation,
  // before this source position is reached. A const arrow would still be in
  // the TDZ there and throw "Cannot access 'currentColW' before
  // initialization", aborting app.js before boot() and leaving #app/#login
  // hidden — the Mac PWA permanent white screen (#t16694). Their free
  // variable NOTES_WIDE_MIN is initialized with the early layout constants.
  function isWideNotesViewport() {
    if (innerWidth < NOTES_WIDE_MIN) return false;
    if (typeof matchMedia === "function" && matchMedia("(min-width: 1px)").matches) {
      if (matchMedia("(hover: none)").matches || matchMedia("(pointer: coarse)").matches) return false;
    }
    return true;
  }
  function currentColW() { return Math.max(780, Math.min(880, 480 + innerWidth * (100 / 480))); }
  function computeCollieShiftPx(reservePx = 280, overrideSideW) {
    if (reservePx <= 0) return 0;
    const sideW = (typeof overrideSideW === "number" && overrideSideW >= 0) ? overrideSideW : currentSideW();
    const canvas = Math.max(0, innerWidth - sideW);
    const free = (canvas - currentColW()) / 2;
    return -Math.min(reservePx / 2, Math.max(0, free - 20));
  }
  function syncCollieTopThreadClearance(px) {
    const topEl = $("#v-collie .collie-top");
    if (!topEl?.style) return;
    if (px > 0) topEl.style.setProperty("--thread-top-pr", Math.round(px) + "px");
    else topEl.style.removeProperty("--thread-top-pr");
  }
  function clearCollieShiftInline() {
    if (_collieShiftRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(_collieShiftRAF);
      _collieShiftRAF = 0;
    }
    for (const el of [$("#super-thread"), $("#super-working"), $("#super-composer")]) {
      if (el?.style) el.style.transform = "";
    }
  }
  // Smooth 60 FPS rAF matrix glide for the floating white-paper side card on wide desktop.
  // When any right three-in-one drawer is docked in Grid Column 3, .main itself narrows to
  // (canvas - drawerW) so no translate3d offset is needed (zero double-shift, zero clipping).
  function syncCollieLeftShift(mode, opts = {}) {
    const nextMode = mode === "notes" && isWideNotesViewport() ? "notes" : "none";
    const reserve = nextMode === "notes" ? 280 : 0;
    const targetX = reserve > 0 ? computeCollieShiftPx(reserve) : 0;
    syncCollieTopThreadClearance(0);
    const prevMode = _collieShiftMode;
    const prevTarget = _collieShiftTarget;
    _collieShiftMode = nextMode;
    _collieShiftTarget = targetX;
    const els = [$("#super-thread"), $("#super-working"), $("#super-composer")].filter((e) => e?.style);
    const settle = () => {
      _collieShiftCur = targetX;
      for (const el of els) el.style.transform = "";
    };
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (!opts.immediate && !reduced && prevMode === nextMode && Math.abs(prevTarget - targetX) < 0.5 && _collieShiftRAF) {
      return;
    }
    if (opts.immediate || prevMode === null || (prevMode === nextMode && Math.abs(prevTarget - targetX) < 0.5) || reduced || typeof requestAnimationFrame !== "function" || !els.length) {
      if (_collieShiftRAF && typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(_collieShiftRAF);
        _collieShiftRAF = 0;
      }
      settle();
      return;
    }
    const fromX = _collieShiftCur;
    const delta = targetX - fromX;
    if (Math.abs(delta) < 0.5) {
      if (_collieShiftRAF && typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(_collieShiftRAF);
        _collieShiftRAF = 0;
      }
      settle();
      return;
    }
    if (_collieShiftRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(_collieShiftRAF);
      _collieShiftRAF = 0;
    }
    const dur = 240;
    const t0 = performance.now();
    const startTr = `translate3d(${fromX.toFixed(2)}px, 0, 0)`;
    for (const el of els) el.style.transform = startTr;
    let sync = true;
    const step = (now) => {
      if (sync) {
        _collieShiftRAF = 0;
        settle();
        return;
      }
      const p = Math.min(1, Math.max(0, (now - t0) / dur));
      const ease = easeOutSilk(p);
      const x = fromX + delta * ease;
      _collieShiftCur = x;
      if (p >= 1) {
        _collieShiftRAF = 0;
        settle();
        return;
      }
      const tr = `translate3d(${x.toFixed(2)}px, 0, 0)`;
      for (const el of els) el.style.transform = tr;
      _collieShiftRAF = requestAnimationFrame(step);
    };
    _collieShiftRAF = requestAnimationFrame(step);
    sync = false;
  }
  function persistSidePanePref(next) {
    sidePanePref = normalizeSidePanePref(next) || "none";
    store.set("sidePane", sidePanePref);
    store.set("notesClosed", sidePanePref === "none");
  }
  function syncCollieTopHeight(measuredH) {
    if (!notesPane) return;
    let h = typeof measuredH === "number" && measuredH > 0 ? Math.round(measuredH) : 0;
    if (!h) {
      const topEl = $("#v-collie .collie-top");
      if (!topEl) return;
      h = Math.round(topEl.offsetHeight || 60);
    }
    // Wide desktop (>= 1360px): #crew is bounded to the left of #notes-pane, so excluding
    // #crew's height from --collie-top-h ensures toggling the left sidebar never shifts
    // #notes-pane vertically when #crew appears or disappears (dy = 0).
    if (isWideNotesViewport()) {
      const crewEl = $("#crew");
      const crewH = crewEl && typeof crewEl.offsetHeight === "number" ? Math.round(crewEl.offsetHeight) : 0;
      if (crewH > 0 && h > crewH) h -= crewH;
    }
    if (h === _lastCollieTopH) {
      if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
      return;
    }
    _lastCollieTopH = h;
    notesPane.style.setProperty("--collie-top-h", h + "px");
    if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
  }
  function syncSection1MorePills() {
    const isThreads = sidePaneActiveMode === "threads";
    if (npTasksMoreEl) npTasksMoreEl.hidden = isThreads || !_npHasExtraTasks;
    if (npThreadsMoreEl) npThreadsMoreEl.hidden = !isThreads || !_npHasExtraThreads;
  }
  function formatNotebookDate(isoDate) {
    const d = isoDate ? new Date(isoDate + "T00:00:00") : new Date();
    if (Number.isNaN(d.getTime())) return "";
    return tx("common.monthDay", "{m} 月 {d} 日", { m: d.getMonth() + 1, d: d.getDate() });
  }
  function formatNotebookTimerClock(nextRunIso) {
    const d = new Date(nextRunIso);
    if (Number.isNaN(d.getTime())) return "";
    const now = new Date();
    const hm = `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
    if (d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate()) {
      return hm;
    }
    const tmr = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
    if (d.getFullYear() === tmr.getFullYear() && d.getMonth() === tmr.getMonth() && d.getDate() === tmr.getDate()) {
      return tx("common.tomorrowShort", "明 {hm}", { hm });
    }
    return `${d.getMonth() + 1}/${d.getDate()} ${hm}`;
  }
  function formatNotebookTimerFreq(spec) {
    const f = String(spec || "").trim().split(/\s+/);
    switch (f[0]) {
      case "daily": return tx("timer.modeDaily", "每天");
      case "weekdays": return tx("timer.modeWeekdays", "工作日");
      case "weekly": return tx("timer.modeWeekly", "每周");
      case "every": return tx("timer.badgeEvery", "循环");
      case "in":
      case "at": return tx("timer.badgeOnce", "单次");
      default: return "";
    }
  }
  function syncNotebookExpanded() {
    if (!notesPane) return;
    const isThreads = sidePaneActiveMode === "threads";
    const showFull = !isWideNotesViewport() || notesExpanded;
    notesPane.classList.toggle("is-expanded", showFull);
    notesPane.setAttribute("data-expanded", showFull ? "true" : "false");
    const moreFolds = notesPane.querySelectorAll?.(".np-fold-more") || [];
    for (const el of moreFolds) {
      if ("inert" in el) el.inert = !showFull;
      el.setAttribute?.("aria-hidden", showFull ? "false" : "true");
    }
    syncSection1MorePills();
    for (const [id, active] of [
      ["#np-tasks-more", !isThreads],
      ["#np-threads-more", isThreads],
      ["#np-files-more", true],
      ["#np-timers-more", true],
    ]) {
      const pill = $(id);
      if (!pill) continue;
      const hiddenState = !active || showFull || pill.hidden;
      pill.tabIndex = hiddenState ? -1 : 0;
      pill.setAttribute("aria-hidden", hiddenState ? "true" : "false");
    }
  }
  function setNotesExpanded(next) {
    const want = !!next;
    threadsExpanded = want;
    if (want === notesExpanded) {
      syncNotebookExpanded();
      return;
    }
    notesExpanded = want;
    syncNotebookExpanded();
  }
  function planMarkSVG(state) {
    if (state === "ready" || state === "doing") {
      return '<svg viewBox="0 0 8 8" aria-hidden="true"><circle class="mark-ring" cx="4" cy="4" r="3.1"/><circle class="mark-core" cx="4" cy="4" r="1.35"/></svg>';
    }
    if (state === "done") {
      return '<svg viewBox="0 0 8 8" aria-hidden="true"><path class="mark-check" d="M1.6 4.2L3.3 5.9L6.5 2.4"/></svg>';
    }
    return '<svg viewBox="0 0 8 8" aria-hidden="true"><circle class="mark-ring" cx="4" cy="4" r="3.1"/></svg>';
  }
  function planCueText(p) {
    if (!p) return "";
    if (p.trigger) return String(p.trigger);
    if (p.status === "doing") return tx("notes.planDoing", "推进中");
    if (p.status === "done") return tx("notes.planDone", "已完成");
    if (p.state === "ready") return tx("notes.planReady", "条件已就绪");
    if (p.state === "confirm") return tx("notes.planConfirm", "待确认");
    return "";
  }
  function syncPlansExpanded(opts = {}) {
    const open = !!plansExpanded && _npPlansCanExpand;
    if (npPlansListEl) npPlansListEl.hidden = open;
    if (npPlansTreeEl) {
      const wasHidden = npPlansTreeEl.hidden;
      npPlansTreeEl.hidden = !open;
      if (opts.animate && open && wasHidden) {
        clearTimeout(_npPlansAnimTimer);
        npPlansTreeEl.classList.add("is-entering");
        _npPlansAnimTimer = setTimeout(() => {
          _npPlansAnimTimer = 0;
          npPlansTreeEl.classList.remove("is-entering");
        }, 170);
      } else if (!open) {
        clearTimeout(_npPlansAnimTimer);
        _npPlansAnimTimer = 0;
        npPlansTreeEl.classList.remove("is-entering");
      }
    }
    if (npPlansMoreEl) {
      npPlansMoreEl.hidden = !_npPlansCanExpand;
      npPlansMoreEl.textContent = open ? tx("notes.plansCollapse", "收起") : tx("notes.plansExpand", "展开全部");
      npPlansMoreEl.setAttribute("aria-expanded", open ? "true" : "false");
    }
  }
  function setThreadsExpanded(next) {
    setNotesExpanded(next);
  }
  function renderNotebook() {
    clearTimeout(_notesIdlePreRenderTimer);
    _notesIdlePreRenderTimer = 0;
    if (!notesPane) return;
    const data = notebookData || { date: "", tasks: [], plans: [], okr: null, artifacts: [], timers: [] };
    const allTasks = Array.isArray(data.tasks) ? data.tasks : [];
    const allPlans = Array.isArray(data.plans) ? data.plans : [];
    const okr = data.okr && typeof data.okr === "object" ? data.okr : null;
    const allFiles = Array.isArray(data.artifacts) ? data.artifacts : [];
    const allTimers = Array.isArray(data.timers) ? data.timers : [];
    // Stable DOM key: intentionally excludes notesExpanded and plansExpanded so fold/toggle transitions never rebuild nodes.
    const renderKey = `${curLang()}|${data.date || ""}|${JSON.stringify(allTasks)}|${JSON.stringify(allPlans)}|${JSON.stringify(okr)}|${JSON.stringify(allFiles)}|${JSON.stringify(allTimers)}`;
    if (renderKey === _lastNotebookRenderKey) {
      syncPlansExpanded();
      syncNotebookExpanded();
      return;
    }
    _lastNotebookRenderKey = renderKey;
    const dateEl = $("#np-date");
    if (dateEl) dateEl.textContent = formatNotebookDate(data.date);

    // 1. 进行中 (primary rows + isolated 0fr->1fr fold for overflow rows and per-item notes)
    const primaryTasks = allTasks.slice(0, NOTES_COMPACT_TASKS);
    const extraTasks = allTasks.slice(NOTES_COMPACT_TASKS);
    _npHasExtraTasks = extraTasks.length > 0;
    if (npTasksMoreEl) {
      const rem = extraTasks.length;
      if (rem > 0) {
        npTasksMoreEl.textContent = `+${rem}`;
        npTasksMoreEl.title = tx("notes.moreTasksTitle", "展开查看全部 {n} 项", { n: allTasks.length });
      }
    }
    const taskRowHTML = (tk) => {
      const dotCls = tk.tone === "attn" ? "is-attn" : tk.tone === "idle" ? "is-idle" : "";
      const noteHtml = tk.note
        ? `<div class="np-fold" style="--stagger: 35ms"><div class="np-fold-inner"><div class="np-item-note">${esc(tk.note)}</div></div></div>`
        : "";
      return `<li><button type="button" class="np-item" data-np-task="${esc(tk.id)}" data-np-entry="${esc(tk.entry_id || "")}" data-np-worker="${esc(tk.worker || "")}" data-np-title="${esc(tk.title || "")}" data-np-note="${esc(tk.note || "")}" data-np-path="${esc(tk.path || "")}" data-np-file-path="${esc(tk.file_path || "")}" title="${esc(tk.note ? tk.title + " · " + tk.note : tk.title)}"><div class="np-item-main"><span class="np-dot ${dotCls}" aria-hidden="true"></span><span class="np-item-title">${esc(tk.title)}</span></div>${noteHtml}</button></li>`;
    };
    const tasksListEl = $("#np-tasks-list");
    if (tasksListEl) {
      tasksListEl.innerHTML = allTasks.length
        ? primaryTasks.map(taskRowHTML).join("") +
          (extraTasks.length
            ? `<li class="np-fold np-fold-more" style="--stagger: 65ms"><div class="np-fold-inner"><ul class="np-list">${extraTasks.map(taskRowHTML).join("")}</ul></div></li>`
            : "")
        : `<li class="np-empty">${esc(tx("notes.emptyTasks", "暂无进行中事项"))}</li>`;
    }

    // 1b. 规划中 (Scheme A inline light sub-section: top 3 compact by default, two-tier OKR O1/O2 grouping when expanded)
    const rawObjs = Array.isArray(okr?.objectives)
      ? okr.objectives.filter((o) => o && Array.isArray(o.items) && o.items.length > 0)
      : [];
    const planGroups = rawObjs.length ? rawObjs : (allPlans.length ? [{ id: "obj-all", title: "", items: allPlans }] : []);
    const hasObjectiveTitles = rawObjs.some((o) => String(o.title || "").trim() !== "");
    _npPlansCanExpand = allPlans.length > NOTES_COMPACT_PLANS || (allPlans.length > 0 && hasObjectiveTitles) || !!(allPlans.length > 0 && okr?.done_exists);
    if (!_npPlansCanExpand) plansExpanded = false;

    const okrFilePath = okr?.file_path || "";
    const okrDoneFilePath = okr?.done_file_path || "";
    if (npPlansCountEl) {
      const cnt = okr?.counts
        ? (okr.counts.todo > 0 ? okr.counts.todo : okr.counts.doing > 0 ? okr.counts.doing : okr.counts.total)
        : allPlans.length;
      npPlansCountEl.textContent = cnt > 0 ? String(cnt) : "";
    }
    if (npPlansOpenEl) {
      const showHeaderFile = !!(okr?.exists && okrFilePath && !_npPlansCanExpand);
      npPlansOpenEl.hidden = !showHeaderFile;
      if (showHeaderFile) {
        npPlansOpenEl.dataset.npFilePath = okrFilePath;
        npPlansOpenEl.title = okrFilePath;
        npPlansOpenEl.setAttribute("aria-label", tx("notes.plansOpenFile", "查看 {name}", { name: tx("notes.plansFile", "okr.md") }));
      }
    }
    const planRowHTML = (p, inGroup) => {
      const st = p.state || (p.status === "done" ? "done" : p.status === "doing" ? "doing" : "waiting");
      const rowCls = st === "ready" ? " is-ready" : st === "done" ? " is-done" : st === "doing" ? " is-doing" : "";
      const markCls = st === "ready" ? "is-ready" : st === "confirm" ? "is-confirm" : st === "doing" ? "is-doing" : st === "done" ? "is-done" : "is-waiting";
      const cue = planCueText(p);
      const cueHtml = cue ? `<span class="np-plan-sep" aria-hidden="true">·</span><span class="np-plan-trigger">${esc(cue)}</span>` : "";
      const rawNote = inGroup ? (p.trigger_detail || p.detail || "") : (p.trigger_detail || p.detail || p.objective || "");
      const noteText = rawNote && rawNote !== cue ? rawNote : "";
      const noteHtml = noteText
        ? `<div class="np-fold" style="--stagger: 40ms"><div class="np-fold-inner"><div class="np-plan-note">${esc(noteText)}</div></div></div>`
        : "";
      const fp = p.file_path || okrFilePath;
      const aria = [p.title, cue].filter(Boolean).join(" · ");
      const tip = [p.objective, p.title, p.trigger_detail || p.detail || cue].filter(Boolean).join(" · ");
      return `<li><button type="button" class="np-plan-row${rowCls}" data-np-plan="${esc(p.id || "")}" data-np-file-path="${esc(fp)}" aria-label="${esc(aria)}" title="${esc(tip)}"><div class="np-plan-main"><span class="np-plan-mark ${markCls}" aria-hidden="true">${planMarkSVG(st)}</span><span class="np-plan-line"><span class="np-plan-title">${esc(p.title)}</span>${cueHtml}</span></div>${noteHtml}</button></li>`;
    };
    const topPlans = allPlans.slice(0, NOTES_COMPACT_PLANS);
    if (npPlansListEl) {
      npPlansListEl.innerHTML = topPlans.length
        ? topPlans.map((p) => planRowHTML(p, false)).join("")
        : `<li class="np-empty">${esc(tx("notes.emptyPlans", "暂无规划中事项"))}</li>`;
    }
    if (npPlansGroupsEl) {
      npPlansGroupsEl.innerHTML = planGroups.length
        ? planGroups.map((g) => {
            const headHtml = g.title ? `<h4 class="np-okr-obj" title="${esc(g.title)}">${esc(g.title)}</h4>` : "";
            return `<div class="np-okr-group">${headHtml}<ul class="np-list" role="list">${g.items.map((p) => planRowHTML(p, true)).join("")}</ul></div>`;
          }).join("")
        : "";
    }
    if (npPlansFootEl) {
      if (okr?.exists && okrFilePath) {
        const parts = [`<button type="button" class="np-plan-src-link" data-np-okr-open data-np-file-path="${esc(okrFilePath)}" title="${esc(okrFilePath)}">${esc(tx("notes.plansFile", "okr.md"))}</button>`];
        if (okr.done_exists && okrDoneFilePath) {
          parts.push(`<span class="np-plan-foot-sep" aria-hidden="true">·</span><button type="button" class="np-plan-src-link" data-np-okr-open data-np-file-path="${esc(okrDoneFilePath)}" title="${esc(okrDoneFilePath)}">${esc(tx("notes.plansArchive", "已归档"))} okr-done.md</button>`);
        }
        npPlansFootEl.innerHTML = parts.join("");
        npPlansFootEl.hidden = false;
      } else {
        npPlansFootEl.innerHTML = "";
        npPlansFootEl.hidden = true;
      }
    }
    syncPlansExpanded();

    // 2. 今日产物
    const primaryFiles = allFiles.slice(0, NOTES_COMPACT_FILES);
    const extraFiles = allFiles.slice(NOTES_COMPACT_FILES);
    const filesMoreEl = $("#np-files-more");
    if (filesMoreEl) {
      const rem = extraFiles.length;
      filesMoreEl.hidden = rem <= 0;
      if (rem > 0) {
        filesMoreEl.textContent = `+${rem}`;
        filesMoreEl.title = tx("notes.moreFilesTitle", "展开查看全部 {n} 个产物", { n: allFiles.length });
      }
    }
    const fileRowHTML = (f) => {
      const ext = String(f.ext || "").toLowerCase();
      const isHtml = ext === "html" || ext === "htm";
      const atStr = f.at ? hhmm(f.at) : "";
      const sub = [f.name, atStr].filter(Boolean).join(" · ");
      const subHtml = sub
        ? `<div class="np-fold" style="--stagger: 50ms"><div class="np-fold-inner"><div class="np-file-sub">${esc(sub)}</div></div></div>`
        : "";
      return `<li><button type="button" class="np-file" data-np-file="${esc(f.path)}" title="${esc(f.path)}"><div class="np-file-main"><svg class="np-file-ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/></svg><span class="np-file-title">${esc(f.title || f.name)}</span><span class="np-file-ext${isHtml ? " is-html" : ""}">${esc(ext.toUpperCase())}</span></div>${subHtml}</button></li>`;
    };
    const filesListEl = $("#np-files-list");
    if (filesListEl) {
      filesListEl.innerHTML = allFiles.length
        ? primaryFiles.map(fileRowHTML).join("") +
          (extraFiles.length
            ? `<li class="np-fold np-fold-more" style="--stagger: 85ms"><div class="np-fold-inner"><ul class="np-list">${extraFiles.map(fileRowHTML).join("")}</ul></div></li>`
            : "")
        : `<li class="np-empty">${esc(tx("notes.emptyFiles", "今日暂无新产物"))}</li>`;
    }

    // 3. 下一条定时
    const primaryTimers = allTimers.slice(0, NOTES_COMPACT_TIMERS);
    const extraTimers = allTimers.slice(NOTES_COMPACT_TIMERS);
    const timersMoreEl = $("#np-timers-more");
    if (timersMoreEl) {
      const rem = extraTimers.length;
      timersMoreEl.hidden = rem <= 0;
      if (rem > 0) {
        timersMoreEl.textContent = `+${rem}`;
        timersMoreEl.title = tx("notes.moreTimersTitle", "展开查看全部 {n} 条定时", { n: allTimers.length });
      }
    }
    const timerRowHTML = (tm) => {
      const clk = formatNotebookTimerClock(tm.next_run);
      const freq = formatNotebookTimerFreq(tm.spec);
      return `<li class="np-timer" title="${esc((clk ? clk + " " : "") + tm.text)}"><span class="np-timer-at">${esc(clk)}</span><span class="np-timer-txt">${esc(tm.text)}${freq ? `<span class="np-timer-freq">${esc(freq)}</span>` : ""}</span></li>`;
    };
    const timersListEl = $("#np-timers-list");
    if (timersListEl) {
      timersListEl.innerHTML = allTimers.length
        ? primaryTimers.map(timerRowHTML).join("") +
          (extraTimers.length
            ? `<li class="np-fold np-fold-more" style="--stagger: 105ms"><div class="np-fold-inner"><ul class="np-list">${extraTimers.map(timerRowHTML).join("")}</ul></div></li>`
            : "")
        : `<li class="np-empty">${esc(tx("notes.emptyTimers", "暂无待跑定时"))}</li>`;
    }

    syncNotebookExpanded();
  }
  let _noNotesAnimRAF = 0;
  let _notesClosingTimer = 0;
  function syncNotebookVisibility(opts = {}) {
    const col = $("#v-collie");
    if (!col || !notesPane) return;
    const immediate = !!opts.immediate;
    const appEl = $("#app");
    const blockedByDrawer = !!(
      activeThreadRoot || activeWorkerKey ||
      appEl?.classList?.contains("has-drawer") ||
      appEl?.classList?.contains("has-file") ||
      appEl?.classList?.contains("has-thread") ||
      appEl?.classList?.contains("has-worker")
    );
    const blockedByPopover = hasTopRightOverlay();
    // On wide desktop, #notes-pane lives inside parked #v-collie (content-visibility: hidden).
    // Leaving #/collie freezes its open/slot state untouched so returning reveals it in-place
    // on frame 0 with zero transition replay, zero opacity blink, and zero layout jitter.
    if (view !== "collie" && isWideNotesViewport()) {
      sidePaneOverlay = "";
      notesOpen = false;
      document.body?.classList?.toggle("collie-has-notes", false);
      return;
    }
    const prevMode = notesPane.getAttribute("data-side-mode") || sidePaneActiveMode;
    let wantOpen = false;
    let keepSlot = false;
    if (view === "collie" && !blockedByDrawer) {
      if (isWideNotesViewport()) {
        sidePaneOverlay = "";
        keepSlot = sidePanePref !== "none";
        wantOpen = keepSlot && !blockedByPopover;
        if (sidePanePref !== "none") sidePaneActiveMode = sidePanePref;
      } else {
        if (blockedByPopover) sidePaneOverlay = "";
        wantOpen = !!sidePaneOverlay;
        keepSlot = wantOpen;
        if (sidePaneOverlay) sidePaneActiveMode = sidePaneOverlay;
      }
    } else {
      sidePaneOverlay = "";
    }
    const wasHidden = notesPane.classList.contains("is-hidden");
    const hadNotes = col.classList.contains("has-notes");
    const stateUnchanged = (wasHidden === !wantOpen) && (hadNotes === keepSlot);
    const modeChanged = prevMode !== sidePaneActiveMode;
    if (stateUnchanged && !modeChanged && !wantOpen && !opts.force) {
      notesOpen = false;
      return;
    }
    if (immediate && !stateUnchanged) {
      col.classList.add("no-notes-anim");
      if (_noNotesAnimRAF && typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(_noNotesAnimRAF);
        _noNotesAnimRAF = 0;
      }
    }
    const isThreads = sidePaneActiveMode === "threads";
    const wideNotes = isWideNotesViewport();
    notesOpen = wantOpen;
    if (hadNotes !== keepSlot) col.classList.toggle("has-notes", keepSlot);
    if (keepSlot || wideNotes || immediate) {
      if (_notesClosingTimer) { clearTimeout(_notesClosingTimer); _notesClosingTimer = 0; }
      col.classList.remove("is-notes-closing");
    } else if (hadNotes && !keepSlot && !wideNotes) {
      if (_notesClosingTimer) clearTimeout(_notesClosingTimer);
      col.classList.add("is-notes-closing");
      _notesClosingTimer = setTimeout(() => {
        _notesClosingTimer = 0;
        col.classList.remove("is-notes-closing");
      }, 280);
    }
    const wantBodyNotes = keepSlot && wideNotes;
    if (document.body?.classList?.contains("collie-has-notes") !== wantBodyNotes) {
      document.body?.classList?.toggle("collie-has-notes", wantBodyNotes);
      if (toastHost?.children?.length > 0) syncToastTopOffset(toastHost);
    }
    const shiftMode = view === "collie" && !blockedByDrawer && keepSlot ? "notes" : "none";
    if (opts.deferShift) {
      _collieShiftMode = shiftMode;
      _collieShiftTarget = shiftMode === "notes" && isWideNotesViewport() ? computeCollieShiftPx(280) : 0;
    } else {
      syncCollieLeftShift(shiftMode, { immediate: immediate || view !== "collie" || blockedByDrawer });
    }
    if (wasHidden !== !wantOpen) {
      if (innerWidth <= 760) {
        if (immediate) {
          notesPane._slideSettleAt = 0;
          clearSheetWillChange(notesPane);
          if (notesScrim) clearSheetWillChange(notesScrim);
        } else {
          notesPane._slideSettleAt = wantOpen ? performance.now() + 280 : 0;
          promoteSheetWillChange(notesPane, "transform", 320);
          if (notesScrim) promoteSheetWillChange(notesScrim, "opacity", 320);
        }
      } else {
        notesPane._slideSettleAt = 0;
      }
      notesPane.classList.toggle("is-handoff-in", !!(wantOpen && opts.fromDrawerClose && !immediate));
      notesPane.classList.toggle("is-hidden", !wantOpen);
      if (!wantOpen) {
        clearTimeout(_notesReturnAnimTimer);
        _notesReturnAnimTimer = 0;
        clearTimeout(_notesDeferredRenderTimer);
        _notesDeferredRenderTimer = 0;
        notesPane.classList.remove("is-return-in");
      }
    } else if (!wantOpen) {
      notesPane._slideSettleAt = 0;
      clearTimeout(_notesReturnAnimTimer);
      _notesReturnAnimTimer = 0;
      clearTimeout(_notesDeferredRenderTimer);
      _notesDeferredRenderTimer = 0;
      notesPane.classList.remove("is-handoff-in", "is-return-in");
    }
    notesPane.setAttribute("data-side-mode", sidePaneActiveMode);
    notesPane.setAttribute("aria-label", isThreads ? tx("notes.titleThreads", "小本本 · 话题") : tx("notes.title", "小本本"));
    if (!wantOpen) {
      const ae = document.activeElement;
      if (ae && notesPane.contains?.(ae) && typeof ae.blur === "function") ae.blur();
    }
    notesPane.setAttribute("aria-hidden", wantOpen ? "false" : "true");
    if ("inert" in notesPane) notesPane.inert = !wantOpen;
    npSecTasksEl?.setAttribute("aria-labelledby", isThreads ? "np-tab-threads" : "np-tab-notes");
    if (npTabNotesBtn) {
      npTabNotesBtn.classList.toggle("on", !isThreads);
      npTabNotesBtn.setAttribute("aria-selected", !isThreads ? "true" : "false");
      npTabNotesBtn.tabIndex = !isThreads ? 0 : -1;
    }
    if (npTabThreadsBtn) {
      npTabThreadsBtn.classList.toggle("on", isThreads);
      npTabThreadsBtn.setAttribute("aria-selected", isThreads ? "true" : "false");
      npTabThreadsBtn.tabIndex = isThreads ? 0 : -1;
    }
    if (npPanelTasksEl) npPanelTasksEl.hidden = isThreads;
    if (npPanelThreadsEl) npPanelThreadsEl.hidden = !isThreads;
    if (npHeadEl) npHeadEl.title = tx("notes.headTitle", "点击空白处切换紧凑或展开");
    if (notesBtn) {
      notesBtn.classList.toggle("on", wantOpen);
      notesBtn.classList.toggle("is-card-open", wantOpen);
      notesBtn.setAttribute("aria-pressed", wantOpen ? "true" : "false");
      notesBtn.setAttribute("aria-hidden", wantOpen ? "true" : "false");
      notesBtn.tabIndex = wantOpen ? -1 : 0;
      if (wantOpen && document.activeElement === notesBtn && typeof notesBtn.blur === "function") {
        notesBtn.blur();
      }
    }
    if (wantOpen) {
      if (wideNotes && !col.hidden && !col.classList.contains("is-parked") && _lastCollieTopH <= 0) syncCollieTopHeight();
      renderNotebook();
      if (isThreads) renderCollieThreadsMenu();
      // Smooth 130ms restrained fade-in ONLY on the first-group panel when switching 进行中 <-> 话题.
      // 下方的「今日产物」与「下一条定时」保持原位纹丝不动。
      if (opts.animateModeSwap && modeChanged && !wasHidden && !immediate) {
        const incoming = isThreads ? npPanelThreadsEl : npPanelTasksEl;
        const outgoing = isThreads ? npPanelTasksEl : npPanelThreadsEl;
        outgoing?.classList?.remove("is-mode-entering");
        if (incoming) {
          clearTimeout(_npModeAnimTimer);
          incoming.classList.remove("is-mode-entering");
          void incoming.offsetWidth;
          incoming.classList.add("is-mode-entering");
          _npModeAnimTimer = setTimeout(() => {
            _npModeAnimTimer = 0;
            incoming.classList.remove("is-mode-entering");
          }, 170);
        }
      }
    }
    syncNotebookExpanded();
    if (immediate && !stateUnchanged) {
      if (typeof requestAnimationFrame === "function") {
        _noNotesAnimRAF = requestAnimationFrame(() => {
          _noNotesAnimRAF = requestAnimationFrame(() => {
            _noNotesAnimRAF = 0;
            col.classList.remove("no-notes-anim");
          });
        });
      } else {
        col.classList.remove("no-notes-anim");
      }
    }
  }
  function switchNotebookTab(nextTab) {
    const mode = nextTab === "threads" ? "threads" : "notes";
    if (sidePaneActiveMode === mode && notesOpen) return;
    sidePaneActiveMode = mode;
    if (isWideNotesViewport()) persistSidePanePref(mode);
    else sidePaneOverlay = mode;
    if (mode === "notes") loadNotebook(false);
    else {
      const entries = chatEntries();
      renderCollieThreadsMenu(computeReplyThreads(entries), entries);
    }
    syncNotebookVisibility({ animateModeSwap: true });
  }
  let _notesDeferredRenderTimer = 0;
  let _notesIdlePreRenderTimer = 0;
  async function loadNotebook(force = false) {
    if (notebookFetching && !force) return;
    notebookFetching = true;
    try {
      const r = await api("/api/super/notebook");
      if (r && typeof r === "object") {
        notebookData = r;
        if (notesOpen) {
          const remain = notesPane?._slideSettleAt ? (notesPane._slideSettleAt - performance.now()) : 0;
          if (!isWideNotesViewport() && remain > 16 && _lastNotebookRenderKey) {
            clearTimeout(_notesDeferredRenderTimer);
            _notesDeferredRenderTimer = setTimeout(() => {
              _notesDeferredRenderTimer = 0;
              if (notesOpen) renderNotebook();
            }, Math.min(300, Math.ceil(remain)));
          } else {
            renderNotebook();
          }
        } else if (notesPane && !isWideNotesViewport()) {
          // Pre-hydrate hidden mobile notebook sheet during idle so tapping 小本本 opens with zero DOM rebuild or layout.
          clearTimeout(_notesIdlePreRenderTimer);
          _notesIdlePreRenderTimer = setTimeout(() => {
            _notesIdlePreRenderTimer = 0;
            if (!notesOpen && notebookData && view === "collie") renderNotebook();
          }, 120);
        }
      }
    } catch {
      // Quiet read-only failure: never disrupt main chat.
    } finally {
      notebookFetching = false;
    }
  }
  function scheduleNotebookRefresh(sig = "") {
    if (!notesOpen) return;
    if (sig && sig === notebookLastRefreshSig && notebookData) return;
    if (sig) notebookLastRefreshSig = sig;
    if (notebookRefreshTimer) return;
    notebookRefreshTimer = setTimeout(() => {
      notebookRefreshTimer = 0;
      if (view === "collie" && notesOpen) loadNotebook(false);
    }, 2500);
  }

  notesBtn?.addEventListener("click", () => {
    if (view !== "collie") return;
    if (notesOpen) {
      clearDrawerReturnStack({ syncHistory: true });
      if (isWideNotesViewport()) persistSidePanePref("none");
      else sidePaneOverlay = "";
      syncNotebookVisibility();
    } else {
      clearDrawerReturnStack({ syncHistory: true });
      closeAllColliePopovers();
      const targetMode = sidePaneActiveMode === "threads" ? "threads" : "notes";
      if (isWideNotesViewport()) persistSidePanePref(targetMode);
      else sidePaneOverlay = targetMode;
      loadNotebook(true);
      if (targetMode === "threads") {
        const entries = chatEntries();
        renderCollieThreadsMenu(computeReplyThreads(entries), entries);
      }
      // Smooth 240ms lockstep handoff when switching from an open right 3-in-1 drawer to 小本本 (#t12807):
      // never pass immediate:true (which caused a 1-frame hard snap); let close*Drawer glide out and
      // invoke syncNotebookVisibility({ deferShift: desktopCloseAnim }) on the exact same curve.
      const hadThread = !!activeThreadRoot;
      const hadWorker = !!activeWorkerKey;
      const hadFile = !!$("#app")?.classList?.contains("has-file");
      if (hadThread || hadWorker || hadFile) {
        if (hadThread) closeThreadDrawer({ rerender: true, dismissAll: true });
        if (hadWorker) closeWorkerDrawer({ dismissAll: true });
        if (hadFile) closeFilePane({ dismissAll: true });
      } else {
        syncNotebookVisibility();
      }
    }
  });
  const hideNotebookFromCard = (ev) => {
    ev?.stopPropagation?.();
    if (isWideNotesViewport()) persistSidePanePref("none");
    else sidePaneOverlay = "";
    syncNotebookVisibility();
  };
  $("#np-close")?.addEventListener("click", hideNotebookFromCard);
  notesScrim?.addEventListener("click", hideNotebookFromCard);
  bindDrawerSheetDrag(
    notesPane,
    notesScrim,
    [$("#np-handle"), npHeadEl],
    () => notesOpen && !isWideNotesViewport(),
    () => {
      fileNavStack = [];
      clearDrawerReturnStack({ syncHistory: true });
      hideNotebookFromCard();
    },
    { scrollAreas: [$("#np-body")] },
  );
  npTabNotesBtn?.addEventListener("click", (ev) => {
    ev.preventDefault();
    ev.stopPropagation();
    switchNotebookTab("notes");
  });
  npTabThreadsBtn?.addEventListener("click", (ev) => {
    ev.preventDefault();
    ev.stopPropagation();
    switchNotebookTab("threads");
  });
  npTabsEl?.addEventListener("keydown", (ev) => {
    if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(ev.key)) return;
    ev.preventDefault();
    const nextTab = ev.key === "Home" ? "threads"
      : ev.key === "End" ? "notes"
      : sidePaneActiveMode === "threads" ? "notes" : "threads";
    switchNotebookTab(nextTab);
    (nextTab === "threads" ? npTabThreadsBtn : npTabNotesBtn)?.focus?.();
  });
  notesPane?.addEventListener("click", (ev) => {
    if (ev.target.closest("#np-close, #np-handle")) return;
    const tabBtn = ev.target.closest("[data-np-tab]");
    if (tabBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      switchNotebookTab(tabBtn.dataset.npTab);
      return;
    }
    if (ev.target.closest("#np-tabs")) return;
    if (ev.target.closest("[data-th-pick], [data-th-read-all]")) return;
    const planExpandBtn = ev.target.closest("[data-np-plans-expand]");
    if (planExpandBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      plansExpanded = !plansExpanded;
      syncPlansExpanded({ animate: true });
      return;
    }
    const planBtn = ev.target.closest("[data-np-plan], [data-np-okr-open]");
    if (planBtn) {
      ev.preventDefault();
      ev.stopPropagation();
      const fp = planBtn.dataset.npFilePath || notebookData?.okr?.file_path || "";
      if (fp) {
        const ret = captureNotesReturnTo();
        if (!isWideNotesViewport()) sidePaneOverlay = "";
        openFile(fp, ret ? { returnTo: ret } : undefined);
      }
      return;
    }
    const fBtn = ev.target.closest("[data-np-file]");
    if (fBtn) {
      ev.preventDefault();
      const fp = fBtn.dataset.npFile;
      if (fp) {
        const isImg = IMG_EXT.test(fp);
        if (isImg) {
          const { items, index } = collectNotebookImageGallery(fp, fBtn.closest?.("#np-files-list") || $("#np-files-list"));
          if (items.length) openLightbox(items, index);
          return;
        }
        const ret = captureNotesReturnTo();
        if (!isWideNotesViewport()) sidePaneOverlay = "";
        openFile(fp, ret ? { returnTo: ret } : undefined);
      }
      return;
    }
    const tBtn = ev.target.closest("[data-np-task]");
    if (tBtn) {
      ev.preventDefault();
      const entryId = tBtn.dataset.npEntry || "";
      const worker = tBtn.dataset.npWorker || "";
      const taskTitle = tBtn.dataset.npTitle || "";
      const taskNote = tBtn.dataset.npNote || "";
      const taskPath = tBtn.dataset.npPath || "";
      const taskFilePath = tBtn.dataset.npFilePath || (/^(?:~\/|\/)/.test(taskPath) ? taskPath : "");
      if (worker) {
        const ret = captureNotesReturnTo();
        if (!isWideNotesViewport()) sidePaneOverlay = "";
        openWorkerDrawer({ worker, title: taskTitle, note: taskNote, entryId, taskPath, ...(ret ? { returnTo: ret } : {}) });
        return;
      }
      if (taskFilePath) {
        const ret = captureNotesReturnTo();
        if (!isWideNotesViewport()) sidePaneOverlay = "";
        openFile(taskFilePath, ret ? { returnTo: ret } : undefined);
        return;
      }
      if (!isWideNotesViewport()) sidePaneOverlay = "";
      clearDrawerReturnStack({ syncHistory: false });
      if (!isWideNotesViewport()) syncNotebookVisibility();
      if (entryId) {
        jumpToEntry(entryId);
      } else {
        autoTab = "memory";
        store.set("autoTab", "memory");
        location.hash = "#/auto";
      }
      return;
    }
    if (!isWideNotesViewport()) return;
    if (ev.target.closest("[data-np-expand]")) {
      ev.preventDefault();
      setNotesExpanded(true);
      return;
    }
    const sel = window.getSelection?.();
    if (sel && !sel.isCollapsed && typeof notesPane.contains === "function" && notesPane.contains(sel.anchorNode)) return;
    ev.preventDefault();
    setNotesExpanded(!notesExpanded);
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape" && notesOpen && !superSearchOpen && !document.querySelector("dialog[open]")) {
      if (!isWideNotesViewport()) {
        sidePaneOverlay = "";
        syncNotebookVisibility();
      } else if (notesExpanded) {
        setNotesExpanded(false);
      }
    }
  });
  if (typeof ResizeObserver === "function") {
    const collieTopEl = $("#v-collie .collie-top");
    if (collieTopEl) new ResizeObserver((entries) => {
      if (isLayoutGliding()) return;
      const bs = entries?.[0]?.borderBoxSize?.[0]?.blockSize || entries?.[0]?.contentRect?.height || 0;
      syncCollieTopHeight(bs);
    }).observe(collieTopEl);
  }
  let lastLayoutResizeW = innerWidth;
  window.addEventListener("resize", () => {
    const wChanged = innerWidth !== lastLayoutResizeW;
    lastLayoutResizeW = innerWidth;
    if (!wChanged && !activeWorkerKey && (!pane || pane.hidden)) return;
    finishDrawerGlide(true);
    finishSideGlide(true);
    if (view === "collie" && wChanged) {
      clearCollieShiftInline();
      syncCollieTopHeight();
      syncNotebookVisibility({ immediate: true });
    }
    if (wChanged) {
      // The memory return stack and ← survive every width change (rotation /
      // window resize) — the drawer slot is mutually exclusive at all widths.
      // Only the synthetic history lineage is detached when crossing the
      // narrow/desktop sync boundary, so wide browser Back stays on routing.
      const histSyncNow = isDrawerHistorySyncEnabled();
      if (histSyncNow !== drawerHistorySyncActive) {
        drawerHistorySyncActive = histSyncNow;
        if (!histSyncNow) drawerHistoryGen++;
      }
      syncDrawerBackButtons();
    }
    const desktopMode = isDesktopDrawerViewport();
    if (!desktopMode) {
      if (pane?.style) pane.style.width = "";
      if (tdDrawer?.style) tdDrawer.style.width = "";
      if (wdDrawer?.style) wdDrawer.style.width = "";
    }
    if (pane && !pane.hidden && desktopMode) {
      setFileW(unifiedDrawerW());
      syncFileWidenUI();
    } else if (pane && !pane.hidden) {
      syncFileWidenUI();
    }
    if (activeWorkerKey) {
      if (wChanged) applyWorkerWidth();
      if (curWdMode() === "screen") fitWdTerm();
    }
  }, { passive: true });

