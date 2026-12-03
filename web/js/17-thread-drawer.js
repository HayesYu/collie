  // ───────────────────────────── natural reply-chain thread drawer
  let thPopSig = "";

  function openThreadFromAnywhere(rootId, focusId = "") {
    if (!rootId) return;
    if (view === "collie") {
      openThreadDrawer(rootId, focusId, focusId);
      return;
    }
    pendingOpenThread = { rootId, focusId };
    if (location.hash === "#/collie") {
      route();
    } else {
      location.hash = "#/collie";
      if (view !== "collie") route();
    }
  }

  let _lastMarkedGen = -1, _lastMarkedRoot = null, _lastSideMarkedKey = "";
  function syncActiveThreadMarks(threadInfo, opts = {}) {
    const curRoot = activeThreadRoot || "";
    const box = $("#super-thread");
    if (box && (_lastMarkedGen !== superDomGen || _lastMarkedRoot !== curRoot)) {
      const hadPrevRoot = !!_lastMarkedRoot;
      _lastMarkedGen = superDomGen;
      _lastMarkedRoot = curRoot;
      if (hadPrevRoot) {
        for (const el of box.querySelectorAll(".in-active-thread")) {
          if (!curRoot || el.dataset.threadRoot !== curRoot) el.classList.remove("in-active-thread");
        }
        for (const btn of box.querySelectorAll(".thread-entry.active, .focus-btn.active")) {
          if (!curRoot || btn.dataset.openThread !== curRoot) {
            btn.classList.remove("active");
            btn.setAttribute("aria-expanded", "false");
          }
        }
      }
      if (curRoot) {
        const escRoot = CSS.escape(curRoot);
        for (const el of box.querySelectorAll(`.say[data-thread-root="${escRoot}"], .mine[data-thread-root="${escRoot}"]`)) {
          el.classList.add("in-active-thread");
        }
        for (const btn of box.querySelectorAll(`.thread-entry[data-open-thread="${escRoot}"], .focus-btn[data-open-thread="${escRoot}"]`)) {
          btn.classList.add("active");
          btn.setAttribute("aria-expanded", "true");
        }
      }
    }
    const sideKey = view === "collie" ? curRoot : "";
    if (_lastSideMarkedKey !== sideKey) {
      _lastSideMarkedKey = sideKey;
      for (const btn of document.querySelectorAll(".item-th-btn.active")) {
        if (!sideKey || btn.dataset.agentThread !== sideKey) {
          btn.classList.remove("active");
          btn.setAttribute("aria-expanded", "false");
        }
      }
      if (sideKey) {
        const escSide = CSS.escape(sideKey);
        for (const btn of document.querySelectorAll(`.item-th-btn[data-agent-thread="${escSide}"]`)) {
          btn.classList.add("active");
          btn.setAttribute("aria-expanded", "true");
        }
      }
    }
    if (thPopList && !opts.skipMenu) {
      const entries = chatEntries();
      renderCollieThreadsMenu(threadInfo || computeReplyThreads(entries), entries);
    }
  }
  function closeCollieThreadsPop() {
    // Threads now live inside #notes-pane's in-card 话题 tab; no standalone dropdown popover exists.
  }
  let _thMenuRowsCache = { key: "", allRows: [], activeRows: [] };
  let _thPopInputSig = "";
  function renderCollieThreadsMenu(threadInfo, allEntries) {
    if (!thPopList) return;
    const entries = allEntries || chatEntries();
    ensureTopicReadSeeded(entries);
    const info = threadInfo || computeReplyThreads(entries);
    const pendList = activePending();
    const pendKey = `${sup.hasPending ? 1 : 0}:${pendList.map((p) => p.id).join(",")}:${dismissedLocal.size ? [...dismissedLocal].join(",") : ""}`;
    const decayBucket = _hasAnyTopicCursorUnread ? Math.floor(Date.now() / 60000) : 0;
    const rowsKey = `${entriesFingerprint(entries)}|${workerStateFingerprint()}|${pendKey}|tr:${_topicReadGen}|rc:${readCursorId || ""}|db:${decayBucket}`;
    const fullInputSig = `${curLang()}|${rowsKey}|${activeThreadRoot || ""}|${sidePanePref}|${sidePaneOverlay}|${dayBounds()}`;
    if (fullInputSig === _thPopInputSig) return;
    _thPopInputSig = fullInputSig;

    let allRows, activeRows;
    if (_thMenuRowsCache.key === rowsKey) {
      allRows = _thMenuRowsCache.allRows;
      activeRows = _thMenuRowsCache.activeRows;
    } else {
      const pendIds = new Set(pendList.map((p) => p.id));
      const pendById = new Map(pendList.map((p) => [p.id, p]));
      const idxByEntry = new Map();
      const byId = new Map();
      for (let i = 0; i < entries.length; i++) {
        idxByEntry.set(entries[i], i);
        if (entries[i]?.id) byId.set(entries[i].id, entries[i]);
      }
      const wCtx = makeWorkerExtractCtx(entries);
      allRows = [];
      let anyCursorUnread = false;
      for (const th of (info?.allThreads || info?.threads)?.values() || []) {
        const workers = extractThreadWorkers(th, info, entries, wCtx);
        const activeWorkers = workers.filter(isWorkerActiveStatus);
        const pendingKind = threadPendingKind(th, entries, pendIds, idxByEntry, byId, pendById);
        const pending = !!pendingKind;
        const hasActiveWorker = activeWorkers.length > 0;
        const inProgress = hasActiveWorker || pending;
        const cursorUnread = isTopicCursorUnread(th);
        if (cursorUnread) anyCursorUnread = true;
        const unread = cursorUnread && isTopicVisuallyUnread(th);
        const isStub = th.totalCount < 3 && !inProgress;
        if (th.totalCount < 3 && !inProgress && !unread && !th.topic) continue;
        // 5-tier priority:
        // 0 = unclosed pending (--opt / --check)
        // 1 = unread Collie reply/report on substantial (>=3 msg) topic
        // 2 = running workers
        // 3 = settled substantial (>=3 msg) history
        // 4 = finished 1-2 msg one-offs & truncated 1-msg remnants (parked in history)
        const tier = pending ? 0 : (unread && !isStub ? 1 : (hasActiveWorker ? 2 : (!isStub ? 3 : 4)));
        allRows.push({
          th,
          tier,
          isStub,
          pending,
          pendingKind,
          unread,
          activeWorkers,
          hasActiveWorker,
          hasBlockedWorker: activeWorkers.some((w) => w.status === "blocked"),
          inProgress,
        });
      }
      _hasAnyTopicCursorUnread = anyCursorUnread;
      allRows.sort((a, b) => {
        if (a.tier !== b.tier) return a.tier - b.tier;
        if (a.tier === 4 && a.unread !== b.unread) return a.unread ? -1 : 1;
        const ta = +new Date(a.th.latest?.at || 0) || 0;
        const tb = +new Date(b.th.latest?.at || 0) || 0;
        if (tb !== ta) return tb - ta;
        return String(b.th.latest?.id || "").localeCompare(String(a.th.latest?.id || ""));
      });
      activeRows = allRows.filter((r) => r.inProgress || (r.unread && !r.isStub));
      _thMenuRowsCache = { key: rowsKey, allRows, activeRows };
    }
    const inactiveRows = allRows.filter((r) => !r.inProgress && (!r.unread || r.isStub));
    const pendingRowsCount = allRows.filter((r) => r.pending).length;
    const unreadRowsCount = allRows.filter((r) => r.unread).length;
    const hasAttention = pendingRowsCount > 0 || unreadRowsCount > 0;
    const unreadOnly = pendingRowsCount === 0 && unreadRowsCount > 0;
    if (thHeadDot) {
      thHeadDot.hidden = !hasAttention;
      thHeadDot.classList?.toggle("is-unread-only", unreadOnly);
    }
    if (notesBtnDot) {
      notesBtnDot.hidden = !hasAttention;
      notesBtnDot.classList?.toggle("is-unread-only", unreadOnly);
    }
    if (npThreadsBarEl) {
      npThreadsBarEl.hidden = unreadRowsCount === 0;
    }
    if (npThreadsReadAllEl) {
      const readAllLabel = tx("notes.markAllRead", "全部已读");
      if (npThreadsReadAllEl.textContent !== readAllLabel) npThreadsReadAllEl.textContent = readAllLabel;
    }
    if (notesBtn) {
      notesBtn.classList.toggle("has-pending", pendingRowsCount > 0);
      notesBtn.classList.toggle("has-unread", unreadRowsCount > 0);
      const baseLabel = tx("collie.notes", "小本本");
      const nextAria = pendingRowsCount > 0
        ? tx("notes.btnPendingAria", "{label}（有待处理话题）", { label: baseLabel })
        : unreadRowsCount > 0
          ? tx("notes.btnUnreadAria", "{label}（有未读话题）", { label: baseLabel })
          : baseLabel;
      if (notesBtn.getAttribute("aria-label") !== nextAria) {
        notesBtn.setAttribute("aria-label", nextAria);
      }
    }
    const shownActive = activeRows.slice(0, 20);
    const shownInactive = inactiveRows.slice(0, Math.max(0, 30 - shownActive.length));
    const rowSigOf = ({ th, tier, isStub, pending, pendingKind, unread, activeWorkers, hasBlockedWorker, inProgress }) => [
      th.rootId,
      tier,
      isStub ? 1 : 0,
      th.replyCount,
      th.branchCount,
      th.latest?.id || "",
      th.latest?.at || "",
      th.title,
      th.preview || "",
      pending ? 1 : 0,
      pendingKind || "",
      unread ? 1 : 0,
      activeWorkers.length,
      hasBlockedWorker ? 1 : 0,
      inProgress ? 1 : 0,
    ];
    // Stable DOM signature: intentionally excludes notesExpanded so CSS 0fr -> 1fr runs without DOM rebuild.
    const sig = JSON.stringify([
      curLang(),
      activeThreadRoot || "",
      allRows.length,
      activeRows.length,
      shownActive.map(rowSigOf),
      shownInactive.map(rowSigOf),
    ]);
    if (sig === thPopSig) {
      syncNotebookExpanded();
      return;
    }
    thPopSig = sig;
    if (!allRows.length) {
      _npHasExtraThreads = false;
      thPopList.innerHTML = `<div class="np-empty" role="status">${esc(tx("notes.emptyThreads", "暂无多轮话题线"))}</div>`;
      syncNotebookExpanded();
      return;
    }
    const renderRow = ({ th, isStub, pending, pendingKind, unread, activeWorkers, hasBlockedWorker, inProgress }, foldMeta) => {
      const isAct = activeThreadRoot === th.rootId;
      const lastAt = th.latest?.at ? sepTime(+new Date(th.latest.at)) : "";
      const metaParts = [];
      if (activeWorkers.length > 0) {
        metaParts.push(hasBlockedWorker ? tx("notes.agentBlocked", "Agent 等确认") : tx("side.liveAllRunning", "{n} 个在跑", { n: activeWorkers.length }));
      }
      if (th.replyCount > 0) metaParts.push(tx("collie.repliesCount", "{n} 条回复", { n: th.replyCount }));
      const dotCls = pending ? "is-attn" : unread ? "is-unread" : inProgress ? "" : "is-idle";
      const srPrefix = pending
        ? (pendingKind === "opt" ? tx("notes.decisionPrefix", "待拍板，") : tx("notes.pendingPrefix", "待处理，"))
        : unread
          ? tx("notes.unreadPrefix", "未读，")
          : "";
      const dotHtml = `<span class="th-pop-dot${dotCls ? " " + dotCls : ""}" aria-hidden="true"></span>${srPrefix ? `<span class="visually-hidden">${esc(srPrefix)}</span>` : ""}`;
      const cueLabel = pendingKind === "opt"
        ? tx("collie.needsDecision", "待拍板")
        : pendingKind === "check"
          ? tx("collie.todoCue", "待处理")
          : "";
      const cueHtml = cueLabel
        ? `<span class="th-pop-cue is-${pendingKind}" aria-hidden="true">${esc(cueLabel)}</span>`
        : "";
      const previewHtml = th.preview
        ? `<div class="th-pop-preview" title="${esc(th.preview)}">${esc(th.preview)}</div>`
        : "";
      const metaText = metaParts.join(" · ");
      const metaInner = (metaText || lastAt)
        ? `<div class="th-pop-meta${metaText ? "" : " is-time-only"}">${metaText ? `<span class="th-pop-meta-info">${esc(metaText)}</span>` : ""}${lastAt ? `<span class="th-pop-meta-time">${esc(lastAt)}</span>` : ""}</div>`
        : "";
      const metaHtml = metaInner
        ? (foldMeta ? `<div class="np-fold" style="--stagger: 35ms"><div class="np-fold-inner">${metaInner}</div></div>` : metaInner)
        : "";
      const pendCls = pending ? ` is-pending is-pending-${pendingKind}` : "";
      const unreadCls = unread && !pending ? " is-unread" : "";
      const surfaced = inProgress || (unread && !isStub);
      return `<button type="button" class="th-pop-item${isAct ? " active" : ""}${pendCls}${unreadCls}${surfaced ? " is-active" : " is-inactive"}" role="listitem" data-th-pick="${esc(th.rootId)}" data-th-latest="${esc(entryKey(th.latest))}"${pending ? ` data-th-pending="1" data-th-pending-kind="${pendingKind}"` : ""}${unread ? ' data-th-unread="1"' : ""}${inProgress ? ' data-th-active="1"' : ""}${isStub ? ' data-th-stub="1"' : ""}>
        <div class="th-pop-main${cueHtml ? " has-cue" : ""}">${dotHtml}<div class="th-pop-title" title="${esc(th.fullTitle || th.title)}">${esc(th.title)}</div>${cueHtml}</div>
        ${previewHtml}
        ${metaHtml}
      </button>`;
    };
    const primaryActive = shownActive.slice(0, THREADS_COMPACT_ACTIVE);
    const extraActive = shownActive.slice(THREADS_COMPACT_ACTIVE);
    const hiddenTotal = extraActive.length + shownInactive.length;
    const moreLabel = extraActive.length > 0 && shownInactive.length > 0
      ? `+${hiddenTotal}`
      : extraActive.length > 0
        ? `+${extraActive.length}`
        : shownInactive.length > 0
          ? tx("notes.moreHistory", "+{n} 历史", { n: shownInactive.length })
          : "";
    const moreTitle = shownInactive.length > 0
      ? tx("notes.moreThreadsAllTitle", "展开查看全部 {all} 条话题（含 {hist} 条历史）", { all: allRows.length, hist: inactiveRows.length })
          : tx("notes.moreThreadsActiveTitle", "展开查看全部 {n} 条活跃话题", { n: activeRows.length });
    _npHasExtraThreads = hiddenTotal > 0;
    if (npThreadsMoreEl && moreLabel) {
      npThreadsMoreEl.textContent = moreLabel;
      npThreadsMoreEl.title = moreTitle;
    }
    const activeRowsHtml = shownActive.length
      ? primaryActive.map((r) => renderRow(r, true)).join("") +
        (extraActive.length
          ? `<div class="np-fold np-fold-more" style="--stagger: 55ms"><div class="np-fold-inner"><div class="np-th-sublist">${extraActive.map((r) => renderRow(r, true)).join("")}</div></div></div>`
          : "")
      : `<div class="np-empty" role="status">${esc(tx("notes.emptyActiveThreads", "暂无活跃话题"))}</div>`;
    const inactiveSecHtml = shownInactive.length
      ? `<div class="np-fold np-fold-more np-th-inactive-fold" style="--stagger: 65ms"><div class="np-fold-inner"><div class="np-th-sec-inactive${shownActive.length === 0 ? " is-solo" : ""}"><div class="np-th-subhead">${curLang() === "zh" ? `<h3 class="np-sec-title" id="np-h-th-inactive">历史话题</h3>` : `<h3 class="np-sec-title" id="np-h-th-inactive">${esc(tx("notes.historyThreads", "历史话题"))}</h3>`}<span class="np-sub">${inactiveRows.length}</span></div><div class="np-th-sublist">${shownInactive.map((r) => renderRow(r, false)).join("")}</div></div></div></div>`
      : "";
    thPopList.innerHTML = activeRowsHtml + inactiveSecHtml;
    syncNotebookExpanded();
  }
  npThreadsReadAllEl?.addEventListener("click", (ev) => {
    ev.preventDefault();
    ev.stopPropagation();
    markAllTopicsRead();
  });
  thPopList?.addEventListener("click", (e) => {
    const item = e.target.closest("[data-th-pick]");
    if (!item) return;
    e.stopPropagation();
    const rootId = item.dataset.thPick;
    const latestId = item.dataset.thLatest || "";
    const ret = rootId ? captureNotesReturnTo() : null;
    if (!isWideNotesViewport()) sidePaneOverlay = "";
    if (rootId) openThreadDrawer(rootId, latestId, latestId, ret ? { returnTo: ret } : undefined);
  });

  const tdDrawer = $("#thread-drawer");
  const tdScrim = $("#thread-scrim");
  const tdTitleEl = $("#td-title");
  const tdMetaEl = $("#td-meta");
  const tdWorkersEl = $("#td-workers");
  const tdBodyEl = $("#td-body");
  const tdListEl = $("#td-list");
  const tdComposer = $("#td-composer");
  const tdInput = $("#td-input");
  const tdSendBtn = $("#td-send");
  const tdTargetText = $("#td-target-text");
  const tdTargetReset = $("#td-target-reset");
  const tdHintEl = $("#td-hint");
  const tdLocateRootBtn = $("#td-locate-root");
  const tdWidenBtn = $("#td-widen");
  const tdCloseBtn = $("#td-close");
  const tdGripEl = $("#td-grip");
  let _lastThreadW = 0;
  const setThreadW = (w) => {
    const px = Math.round(w);
    _lastThreadW = px;
    if (tdDrawer) {
      tdDrawer.style.setProperty("--thread-w", px + "px");
      tdDrawer.style.setProperty("--drawer-w", px + "px");
    }
    setAppDrawerW(px);
  };
  const threadAvail = () => drawerAvail();
  const threadWideW = () => drawerWideW();
  const threadMax = () => drawerMaxW();
  const threadDragMax = () => drawerDragMaxW();
  let threadWide = drawerWide;
  function syncThreadWideUI() {
    const activeWide = !!(activeThreadRoot && drawerWide && isDesktopDrawerViewport());
    $("#app")?.classList?.toggle("thread-wide", activeWide);
    syncAppDrawerClasses();
    if (tdWidenBtn) {
      tdWidenBtn.setAttribute("aria-pressed", activeWide ? "true" : "false");
      const lbl = activeWide ? tx("drawer.restoreWidth", "还原宽度") : tx("drawer.widen", "拓宽抽屉");
      tdWidenBtn.title = lbl;
      tdWidenBtn.setAttribute("aria-label", lbl);
    }
  }
  function applyThreadWidth(overrideSideW) {
    if (!isDesktopDrawerViewport()) {
      if (tdDrawer?.style) tdDrawer.style.width = "";
      syncThreadWideUI();
      return;
    }
    setThreadW(unifiedDrawerW(overrideSideW));
    syncThreadWideUI();
  }
  function setThreadWide(next, opts = {}) {
    const wide = !!next;
    if (drawerWide === wide && !opts.force) {
      syncThreadWideUI();
      return;
    }
    finishDrawerGlide(true);
    const prevW = _lastThreadW || _lastDrawerW || drawerDefaultW();
    const canResize = !opts.immediate && activeThreadRoot && isDesktopDrawerViewport();
    const resizeSnap = canResize ? captureDrawerResizeSnapshot(tdDrawer) : null;
    const lockSnap = resizeSnap ? resizeSnap.lockSnap : null;
    const appEl = $("#app");
    setUnifiedDrawerWide(wide, { fromToggle: opts.fromToggle !== false });
    const targetW = isDesktopDrawerViewport() ? unifiedDrawerW(resizeSnap?.sideW) : prevW;
    const stageKind = canResize
      ? (targetW > prevW + 1 ? "widen" : (targetW < prevW - 1 ? "narrow" : ""))
      : "";
    const preStaged = stageKind ? preStageDesktopDrawer(appEl, stageKind, prevW, targetW) : "";
    applyThreadWidth(resizeSnap?.sideW);
    const nextW = _lastThreadW || _lastDrawerW || drawerDefaultW(resizeSnap?.sideW);
    let glided = false;
    if (canResize) {
      if (nextW > prevW + 1) glided = runDesktopDrawerGlide({ kind: "widen", drawerEl: tdDrawer, fromW: prevW, toW: nextW, lockSnap, resizeSnap });
      else if (nextW < prevW - 1) glided = runDesktopDrawerGlide({ kind: "narrow", drawerEl: tdDrawer, fromW: prevW, toW: nextW, lockSnap, resizeSnap });
    }
    if (!glided && preStaged) clearPreStagedDesktopDrawer(appEl, preStaged);
    if (lockSnap && view === "collie") beginCollieLayoutLock(lockSnap, { trackTransition: false, duration: 240, skipInitialApply: glided });
  }
  let tdHideTimer = 0, tdFocusTimer = 0, tdLoadingRoot = false, tdWorkersSig = "";
  let tdComposerCtrl = null, tdAutoStickUntil = 0, tdDraftRoot = null;

  const escRegex = (s) => String(s).replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const THREAD_IGNORED_WORKERS = new Set(["", ROUTER, "you", "You", "你", "Collie", "collie", "定时", "Timer", "system", "router"]);
  function threadWorkerRank(status, ended) {
    if (ended || status === "gone" || status === "failed") return 4;
    if (status === "blocked" || status === "error") return 0;
    if (status === "working" || status === "starting" || status === "retrying") return 1;
    if (status === "waiting") return 2;
    return 3;
  }
  const _cleanTextCache = new Map();
  function cleanTextForWorkerMatch(raw, role) {
    let t = String(raw || "");
    if (!t) return "";
    const ck = `${role || ""}\0${t}`;
    const hit = _cleanTextCache.get(ck);
    if (hit !== undefined) return hit;
    if (role === "user") {
      t = splitUserAttachmentBlock(t).body;
    }
    const out = t
      .replace(/```[\s\S]*?```/g, " ")
      .replace(/\]\([^)\n]+\)/g, "]")
      .replace(/https?:\/\/\S+/gi, " ");
    if (_cleanTextCache.size > 4000) _cleanTextCache.clear();
    _cleanTextCache.set(ck, out);
    return out;
  }
  let _workerExtractCtxCache = { key: "", ctx: null };
  let _workerThreadMapCache = { key: "", val: null };
  function makeWorkerExtractCtx(allEntries) {
    const entries = allEntries || chatEntries();
    const key = `${entriesFingerprint(entries)}|${workerStateFingerprint()}`;
    if (_workerExtractCtxCache.ctx && _workerExtractCtxCache.key === key) {
      return _workerExtractCtxCache.ctx;
    }
    // Deduplicate sup.workers by name: prefer active (!ended), then newest created_at.
    const workerByName = new Map();
    const workersByThread = new Map();
    const workersByTopic = new Map();
    const workersByOriginEntry = new Map();
    for (const w of sup.workers || []) {
      const name = typeof w?.name === "string" ? w.name.trim() : "";
      if (!name || name === ROUTER) continue;
      const prev = workerByName.get(name);
      if (!prev) {
        workerByName.set(name, w);
      } else {
        const prevEnded = !!prev.ended, curEnded = !!w.ended;
        if ((prevEnded && !curEnded) || (prevEnded === curEnded && (+new Date(w.created_at) || 0) >= (+new Date(prev.created_at) || 0))) {
          workerByName.set(name, w);
        }
      }
    }
    for (const [name, w] of workerByName.entries()) {
      if (w.thread) {
        let list = workersByThread.get(w.thread);
        if (!list) { list = []; workersByThread.set(w.thread, list); }
        list.push([name, w]);
      }
      const tk = normalizeTopicKey(w.topic);
      if (tk) {
        let list = workersByTopic.get(tk);
        if (!list) { list = []; workersByTopic.set(tk, list); }
        list.push([name, w]);
      }
      const orig = typeof w.origin_entry === "string" ? w.origin_entry.trim() : "";
      if (orig) {
        let list = workersByOriginEntry.get(orig);
        if (!list) { list = []; workersByOriginEntry.set(orig, list); }
        list.push([name, w]);
      }
    }
    const liveAgentByName = new Map();
    for (const a of state.agents || []) {
      if (a?.name && a.name !== ROUTER && !liveAgentByName.has(a.name)) liveAgentByName.set(a.name, a);
    }
    const histIdx = getHistIndex();
    const histNames = new Set(histIdx.byName.keys());
    const latestEventAtByName = new Map();
    const eventsByReEntry = new Map();
    const eventsByThread = new Map();
    for (const ev of entries) {
      if (!ev || ev.role !== "event") continue;
      if (ev.ref && ev.ref !== ROUTER && !ev.ref.startsWith("h:") && !isPeerRef(ev.ref)) {
        const t = +new Date(ev.at) || 0;
        if (t > (latestEventAtByName.get(ev.ref) || 0)) latestEventAtByName.set(ev.ref, t);
      }
      if (ev.re?.entry) {
        let list = eventsByReEntry.get(ev.re.entry);
        if (!list) { list = []; eventsByReEntry.set(ev.re.entry, list); }
        list.push(ev);
      }
      if (ev.thread) {
        let list = eventsByThread.get(ev.thread);
        if (!list) { list = []; eventsByThread.set(ev.thread, list); }
        list.push(ev);
      }
    }
    const workerNames = [...workerByName.keys()];
    const workerNamesKey = workerNames.join("\0");
    const ctx = {
      entries, workerByName, workersByThread, workersByTopic, workersByOriginEntry, liveAgentByName, histNames, histByName: histIdx.byName,
      latestEventAtByName, eventsByReEntry, eventsByThread, workerNames, workerNamesKey,
      threadWorkersWeak: new WeakMap(),
    };
    _workerExtractCtxCache = { key, ctx };
    return ctx;
  }
  function extractThreadWorkers(th, info, allEntries, ctx = null) {
    if (!th) return [];
    const c = ctx || makeWorkerExtractCtx(allEntries);
    const cachedList = c.threadWorkersWeak.get(th);
    if (cachedList) return cachedList;
    const {
      entries, workerByName, workersByThread, workersByTopic, workersByOriginEntry, liveAgentByName, histNames, histByName,
      latestEventAtByName, eventsByReEntry, eventsByThread, workerNames, workerNamesKey,
    } = c;
    const byId = info?.byId || new Map(entries.map((e) => [entryKey(e), e]).filter(([k]) => !!k));

    const found = new Map(); // name -> { lastMentionAt, structured }
    const record = (rawName, atMs, viaStructured) => {
      const name = typeof rawName === "string" ? rawName.trim() : "";
      if (!name || THREAD_IGNORED_WORKERS.has(name) || name.startsWith("h:") || isPeerRef(name)) return;
      if (viaStructured) {
        const known = workerByName.has(name) || liveAgentByName.has(name) || histNames.has(name);
        if (!known) return;
      }
      const prev = found.get(name);
      const at = atMs || 0;
      if (!prev) found.set(name, { lastMentionAt: at, structured: !!viaStructured });
      else {
        if (at > prev.lastMentionAt) prev.lastMentionAt = at;
        if (viaStructured) prev.structured = true;
      }
    };
    const recordAction = (act, at) => {
      if (!act || typeof act !== "object") return;
      if (Array.isArray(act)) { for (const x of act) recordAction(x, at); return; }
      record(act.worker, at, true);
      record(act.ref, at, true);
      record(act.target, at, true);
      if (act.name && (!act.type || /spawn|worker|send|agent|report/i.test(String(act.type)))) {
        record(act.name, at, true);
      }
    };

    const nodeIds = new Set();
    if (th.rootId) nodeIds.add(th.rootId);
    const textParts = [];
    for (let i = 0; i < (th.list || []).length; i++) {
      const m = th.list[i];
      if (!m) continue;
      const k = entryKey(m);
      if (k) nodeIds.add(k);
      const at = +new Date(m.at) || 0;
      record(m.worker, at, true);
      record(m.from, at, true);
      record(m.ref, at, true);
      record(m.re?.worker, at, true);
      recordAction(m.action, at);
      recordAction(m.actions, at);
      if (m.re?.entry) {
        const target = byId.get(m.re.entry);
        if (target && target.role === "event") {
          const tat = +new Date(target.at) || at;
          record(target.ref, tat, true);
          record(target.worker, tat, true);
          record(target.from, tat, true);
        }
      }
      const cleaned = cleanTextForWorkerMatch(m.text, m.role);
      if (cleaned) textParts.push({ text: cleaned, at });
      if (i === 0 && !th.missingRoot && m.re?.text) {
        const rq = cleanTextForWorkerMatch(m.re.text, "");
        if (rq) textParts.push({ text: rq, at });
      }
    }
    if (th.missingRoot?.text) {
      const mq = cleanTextForWorkerMatch(th.missingRoot.text, "");
      if (mq) textParts.push({ text: mq, at: 0 });
    }
    const recordEv = (ev) => {
      const at = +new Date(ev.at) || 0;
      record(ev.ref, at, true);
      record(ev.worker, at, true);
      record(ev.from, at, true);
    };
    const thTopicKey = th.topicKey || normalizeTopicKey(th.topic);
    if (thTopicKey) {
      const topicWs = workersByTopic.get(thTopicKey);
      if (topicWs) {
        for (let i = 0; i < topicWs.length; i++) {
          const [name, w] = topicWs[i];
          record(name, +new Date(w.report_at || w.created_at) || 0, true);
        }
      }
    }
    for (const nid of nodeIds) {
      const evs = eventsByReEntry.get(nid);
      if (evs) for (let i = 0; i < evs.length; i++) recordEv(evs[i]);
      const ows = workersByOriginEntry.get(nid);
      if (ows) {
        for (let i = 0; i < ows.length; i++) {
          const [name, w] = ows[i];
          const wTk = normalizeTopicKey(w.topic);
          if (wTk && thTopicKey && wTk !== thTopicKey) continue;
          record(name, +new Date(w.report_at || w.created_at) || 0, true);
        }
      }
    }
    if (th.rootId) {
      const tevs = eventsByThread.get(th.rootId);
      if (tevs) for (let i = 0; i < tevs.length; i++) recordEv(tevs[i]);
      const tws = workersByThread.get(th.rootId);
      if (tws) {
        for (let i = 0; i < tws.length; i++) {
          const [name, w] = tws[i];
          record(name, +new Date(w.report_at || w.created_at) || 0, true);
        }
      }
    }
    if (textParts.length && workerNames.length) {
      for (let pi = 0; pi < textParts.length; pi++) {
        const part = textParts[pi];
        const hits = matchWorkerNamesInText(part.text, workerNames, workerNamesKey);
        for (let hi = 0; hi < hits.length; hi++) record(hits[hi], part.at, false);
      }
    }

    const out = [];
    for (const [name, meta] of found.entries()) {
      const w = workerByName.get(name) || null;
      const live = liveAgentByName.get(name) || null;
      const ended = w ? !!w.ended : !live;
      const status = ended
        ? ((w?.status === "failed" || w?.status === "error") ? w.status : "gone")
        : resolveEffectiveWorkerStatus(w, live);
      const lastError = (status === "error" || status === "retrying") ? effectiveAgentLastError(live, w) : "";
      const pane = !ended ? (live?.pane_id || w?.pane_id || "") : "";
      const past = !pane ? (workerHist(name, w?.created_at || 0) || histByName.get(name)?.[0]?.h || null) : null;
      const href = pane ? `#/p/${encodeURIComponent(pane)}` : past ? `#/h/${encodeURIComponent(past.id)}` : "";
      const kind = live?.kind || w?.kind || past?.kind || "";
      const lastActive = Math.max(
        meta.lastMentionAt || 0,
        +new Date(w?.report_at || 0) || 0,
        +new Date(w?.created_at || 0) || 0,
        latestEventAtByName.get(name) || 0,
        +new Date(past?.ended || 0) || 0,
      );
      out.push({
        name,
        label: cleanLabel(w?.label || live?.label || ""),
        task: w?.task || "",
        status,
        last_error: lastError,
        ended,
        kind,
        pane,
        href,
        isHist: !pane && !!past,
        rank: threadWorkerRank(status, ended),
        lastActive,
        lastMentionAt: meta.lastMentionAt || 0,
        structured: !!meta.structured,
      });
    }
    out.sort((a, b) => {
      if (a.rank !== b.rank) return a.rank - b.rank;
      if (b.lastActive !== a.lastActive) return b.lastActive - a.lastActive;
      return a.name.localeCompare(b.name);
    });
    c.threadWorkersWeak.set(th, out);
    return out;
  }
  function computeWorkerThreadMap(threadInfo = null, allEntries = null) {
    const entries = allEntries || chatEntries();
    if (!entries.length) return new Map();
    const cacheKey = `${entriesFingerprint(entries)}|${workerStateFingerprint()}`;
    if (!threadInfo && _workerThreadMapCache.val && _workerThreadMapCache.key === cacheKey) {
      return _workerThreadMapCache.val;
    }
    const out = new Map();
    const info = threadInfo || computeReplyThreads(entries);
    const wCtx = makeWorkerExtractCtx(entries);
    if (!wCtx.workerByName.size && !wCtx.liveAgentByName.size) {
      if (!threadInfo) _workerThreadMapCache = { key: cacheKey, val: out };
      return out;
    }
    for (const th of (info.allThreads || info.threads).values()) {
      const workers = extractThreadWorkers(th, info, entries, wCtx);
      if (!workers.length) continue;
      const latestAt = +new Date(th.latest?.at || 0) || 0;
      const focusId = entryKey(th.latest) || th.rootId;
      for (const w of workers) {
        const wRec = wCtx.workerByName.get(w.name);
        const wTopicKey = normalizeTopicKey(wRec?.topic);
        const topicMatch = !!(wTopicKey && (th.topicKey || normalizeTopicKey(th.topic)) === wTopicKey);
        const cand = {
          rootId: th.rootId,
          focusId,
          title: th.title,
          list: th.list,
          lastMentionAt: w.lastMentionAt || latestAt,
          structured: !!w.structured,
          topicMatch,
          totalCount: th.totalCount,
          latestAt,
        };
        const prev = out.get(w.name);
        if (!prev) {
          out.set(w.name, cand);
          continue;
        }
        const better =
          cand.topicMatch !== prev.topicMatch ? cand.topicMatch
          : cand.lastMentionAt !== prev.lastMentionAt ? cand.lastMentionAt > prev.lastMentionAt
          : cand.structured !== prev.structured ? cand.structured
          : (cand.totalCount >= 3) !== (prev.totalCount >= 3) ? cand.totalCount >= 3
          : cand.latestAt > prev.latestAt;
        if (better) out.set(w.name, cand);
      }
    }
    if (!threadInfo) _workerThreadMapCache = { key: cacheKey, val: out };
    return out;
  }
  function renderThreadWorkers(th, info, allEntries, force = false) {
    if (!tdWorkersEl) return;
    const tdHeadEl = tdDrawer?.querySelector?.(".td-head");
    const list = extractThreadWorkers(th, info, allEntries);
    if (!list.length) {
      if (!tdWorkersEl.hidden || tdWorkersSig !== "") {
        tdWorkersEl.hidden = true;
        tdWorkersEl.innerHTML = "";
        tdWorkersSig = "";
      }
      tdHeadEl?.classList?.toggle("has-workers", false);
      return;
    }
    const sig = JSON.stringify(list.map((w) => [w.name, w.label || "", w.status, w.last_error || "", w.ended ? 1 : 0, w.href, w.kind]));
    if (!force && sig === tdWorkersSig && !tdWorkersEl.hidden) {
      tdHeadEl?.classList?.toggle("has-workers", true);
      return;
    }
    tdWorkersSig = sig;
    tdWorkersEl.hidden = false;
    tdHeadEl?.classList?.toggle("has-workers", true);
    tdWorkersEl.innerHTML = list.map((w) => {
      const disp = w.label || w.name;
      const stLabel = STATUS_LABEL[w.status] || (w.ended ? tx("st.stopped", "已停止") : w.status);
      const kindLabel = KIND_LABEL[w.kind] || w.kind || "";
      const metaTip = [w.name, kindLabel, stLabel].filter(Boolean).join(" · ");
      const goal = w.task ? extractGoalFromTask(w.task).goal : "";
      const tip = w.last_error ? `${metaTip} — ${w.last_error}` : (goal && goal !== disp && goal !== w.name ? `${metaTip} — ${goal}` : metaTip);
      const cls = `td-worker${w.ended ? " is-ended" : ""}${w.href ? "" : " is-static"}${w.status === "error" ? " is-error" : w.status === "retrying" ? " is-retrying" : ""}`;
      const inner = `<span class="dot ${esc(w.status)}" aria-hidden="true"></span><span class="td-worker-name">${esc(disp)}</span>`;
      if (w.href) {
        const act = w.isHist ? tx("drawer.workerViewRecord", "查看记录") : tx("drawer.workerOpenTerm", "打开终端");
        const aria = disp !== w.name ? `${disp}（${w.name}），${stLabel}，${act}` : `${w.name}，${stLabel}，${act}`;
        return `<a class="${cls}" href="${esc(w.href)}" data-td-worker="${esc(w.name)}" data-td-status="${esc(w.status)}" title="${esc(tip)}" aria-label="${esc(aria)}">${inner}</a>`;
      }
      return `<span class="${cls}" data-td-worker="${esc(w.name)}" data-td-status="${esc(w.status)}" title="${esc(tip)}">${inner}</span>`;
    }).join("");
    tdWorkersEl._syncScrollFade?.();
  }

  function syncThreadComposerHint() {
    if (!tdHintEl) return;
    const isMac = /Mac|iPhone|iPad/.test(navigator.platform || "");
    const keyLabel = prefs.sendKey() === "mod" ? (isMac ? "⌘Enter" : "Ctrl+Enter") : "Enter";
    tdHintEl.textContent = tx("drawer.threadHint", "{key} 发送 · 同步写入主聊天流", { key: keyLabel });
    if (tdSendBtn) tdSendBtn.title = tx("drawer.threadSendTitle", "发送回复 ({key})", { key: keyLabel });
  }
  function syncThreadSendBtn(sending = tdComposerCtrl?.isSending?.() || false) {
    if (!tdSendBtn || !tdInput) return;
    const hasText = !!String(tdInput.value || "").trim();
    const hasFiles = !!(tdComposer?._files?.length);
    tdSendBtn.disabled = !!sending || (!hasText && !hasFiles);
  }
  function growThreadInput() {
    if (!tdInput) return;
    if (window.CSS?.supports?.("field-sizing", "content")) {
      if (tdInput.style.height) tdInput.style.height = "";
      return;
    }
    if (!tdInput.value) {
      if (tdInput.style.height) tdInput.style.height = "";
      return;
    }
    applyNoCollapseTextareaHeight(tdInput, 160);
  }
  function updateThreadTargetBanner(th, byId) {
    if (!tdTargetText || !tdTargetReset) return;
    const latest = th.latest;
    const explicit = drawerReplyTarget && drawerReplyTarget !== entryKey(latest) && byId.has(drawerReplyTarget)
      ? byId.get(drawerReplyTarget)
      : null;
    if (explicit) {
      const at = +new Date(explicit.at) || 0;
      tdTargetText.innerHTML = tx("drawer.threadFork", "分叉回复 <b>{at}{who}</b> · {snip}", { at: esc(at ? sepTime(at) + " " : ""), who: esc(threadWhoLabel(explicit)), snip: esc(threadSnippet(threadCleanText(explicit), 18)) });
      tdTargetReset.hidden = false;
    } else {
      drawerReplyTarget = null;
      const at = +new Date(latest.at) || 0;
      const prefix = th.totalCount <= 1 ? tx("drawer.threadAutoQuote", "自动引用此消息") : tx("drawer.threadAutoFollow", "自动接续最新");
      tdTargetText.innerHTML = `${prefix} · <b>${esc(at ? sepTime(at) + " " : "")}${esc(threadWhoLabel(latest))}</b>`;
      tdTargetReset.hidden = true;
    }
  }
  function focusNodeInDrawer(msgId, opts = {}) {
    if (!tdListEl || !msgId) return;
    const node = tdListEl.querySelector(`.td-node[data-td-id="${CSS.escape(msgId)}"]`);
    if (!node) return;
    if (tdBodyEl) {
      const br = tdBodyEl.getBoundingClientRect();
      const nr = node.getBoundingClientRect();
      const maxTop = Math.max(0, tdBodyEl.scrollHeight - tdBodyEl.clientHeight);
      const want = Math.max(0, Math.min(
        maxTop,
        tdBodyEl.scrollTop + (nr.top - br.top) - Math.max(16, (tdBodyEl.clientHeight - nr.height) / 2),
      ));
      if (opts.instant) {
        markProgrammaticScroll(120);
        tdBodyEl.scrollTop = want;
      } else {
        smartScrollCollie(tdBodyEl, want, { markMs: 220 });
      }
    }
    clearTimeout(tdFocusTimer);
    const wasAlreadyFocused = node.classList.contains("is-focused");
    tdListEl.querySelectorAll(".td-node.is-focused").forEach((n) => n.classList.remove("is-focused"));
    if (wasAlreadyFocused) void node.offsetWidth;
    node.classList.add("is-focused");
    tdFocusTimer = setTimeout(() => node.classList.remove("is-focused"), 1450);
  }
  async function ensureThreadRootLoaded(rootId, manual = false) {
    if (!rootId || tdLoadingRoot || !canLoadOlder()) return;
    if (!manual && tdRootFetchTried.has(rootId)) return;
    tdRootFetchTried.add(rootId);
    tdLoadingRoot = true;
    syncThreadDrawer();
    try {
      let guards = 0;
      while (activeThreadRoot && canLoadOlder() && guards++ < 10) {
        const info = computeReplyThreads(chatEntries());
        const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
        if (!th || !th.missingRoot) break;
        const targetId = th.missingRoot.id;
        while (olderBusy) await new Promise((r) => setTimeout(r, 35));
        const ok = await loadOlder(true, targetId);
        if (!ok) break;
      }
    } finally {
      tdLoadingRoot = false;
      if (activeThreadRoot) syncThreadDrawer();
    }
  }
  function promoteThreadDrawerNodeInPlace(el, item) {
    if (!el || !item.canPromoteInPlace) return false;
    el.dataset.tdId = item.key;
    el.dataset.entryId = item.entryId || "";
    const top = el.querySelector?.(".td-node-top");
    if (!top) return false;
    if (item.at) {
      const when = top.querySelector?.(".td-when");
      const wt = sepTime(item.at), ft = fullTime(item.at);
      if (when) {
        if (when.textContent !== wt) when.textContent = wt;
        if (when.getAttribute?.("title") !== ft) when.setAttribute?.("title", ft);
      } else {
        const wEl = parseSuperNode(`<span class="td-when" title="${esc(ft)}">${esc(wt)}</span>`);
        const whoEl = top.querySelector?.(".td-who");
        if (wEl && whoEl && whoEl.parentNode === top) top.insertBefore(wEl, whoEl.nextSibling);
      }
    }
    const oldActs = top.querySelector?.(".td-node-acts");
    const actsHtml = item.renderActs ? item.renderActs() : "";
    if (actsHtml) {
      const newActs = parseSuperNode(actsHtml);
      if (newActs) {
        if (oldActs && oldActs.parentNode === top) top.replaceChild(newActs, oldActs);
        else top.appendChild(newActs);
      }
    } else if (oldActs && oldActs.parentNode === top) {
      top.removeChild(oldActs);
    }
    el._tdKey = item.key;
    el._tdSig = item.sig;
    return true;
  }
  function updateTdClapInPlace(el, item) {
    const btn = el.querySelector?.(".clap-btn[data-clap]");
    if (!btn) return false;
    applyClapBtnState(btn, item.claps);
    el._tdKey = item.key;
    el._tdSig = item.sig;
    return true;
  }
  function patchThreadDrawerCollieInPlace(el, it) {
    if (!el || !it?.canPatchCollieInPlace) return false;
    const textEl = el.querySelector?.(".td-text");
    if (!textEl) return false;
    const optsChanged = it.optsSig !== undefined
      ? el._tdOptsSig !== it.optsSig
      : (it.optsHtml !== undefined && el._tdOptsHtml !== it.optsHtml);
    if (optsChanged) {
      const nextOptsHtml = typeof it.renderOpts === "function" ? it.renderOpts() : it.optsHtml;
      const oldOpts = textEl.querySelector?.(":scope > .decision-wrap, :scope > .reply-opts, :scope > .reply-receipt")
        || textEl.querySelector?.(".decision-wrap, .reply-opts, .reply-receipt");
      if (nextOptsHtml) {
        const newOpts = parseSuperNode(nextOptsHtml);
        if (!newOpts) return false;
        const patched = patchDecisionWrapInPlace(oldOpts, newOpts);
        if (!patched) {
          if (oldOpts && oldOpts.parentNode === textEl) textEl.replaceChild(newOpts, oldOpts);
          else textEl.appendChild(newOpts);
        }
      } else if (oldOpts && oldOpts.parentNode === textEl) {
        textEl.removeChild(oldOpts);
      }
      if (it.optsSig !== undefined) el._tdOptsSig = it.optsSig;
      if (nextOptsHtml !== undefined) el._tdOptsHtml = nextOptsHtml;
    }
    const coBtn = el.querySelector?.(".td-copy-open") || textEl.querySelector?.(".reply-check-co .copy-open-btn");
    if (coBtn && it.copyOpenTarget) {
      applyCopyOpenBtnState(coBtn, !!it.copyOpenUsed, it.copyOpenTarget);
    }
    const whenEl = el.querySelector?.(".td-when");
    if (whenEl && it.at) {
      const nextWhen = sepTime(it.at);
      if (whenEl.textContent !== nextWhen) whenEl.textContent = nextWhen;
    }
    el._tdSig = it.sig;
    el._tdKey = it.key;
    return true;
  }
  function patchThreadDrawerList(box, rootId, items) {
    const t0 = performance.now();
    const stats = box._tdPatchStats || (box._tdPatchStats = {
      renders: 0, fullRebuilds: 0, lastAdded: 0, lastUpdated: 0, lastRemoved: 0, lastReused: 0, lastMs: 0,
    });
    stats.renders++;
    let nodeMap = box._tdNodes;
    const prevRoot = box._tdRoot || "";
    const switchedRoot = !!(prevRoot && prevRoot !== rootId);
    const isSameAnchorUpgrade = switchedRoot && !!nodeMap && nodeMap.has(prevRoot) && items.some((it) => it.key === prevRoot);
    const isInitial = (switchedRoot && !isSameAnchorUpgrade) || !nodeMap || !nodeMap.size || !box.firstElementChild || items.length === 0;
    box._tdRoot = rootId || "";
    if (isInitial) {
      nodeMap = new Map();
      box._tdNodes = nodeMap;
      if (!items.length) {
        while (box.firstChild) box.removeChild(box.firstChild);
        stats.fullRebuilds++;
        stats.lastAdded = stats.lastUpdated = stats.lastRemoved = stats.lastReused = 0;
        stats.lastMs = performance.now() - t0;
        return { mutated: true, added: 0, updated: 0, removed: 0, reused: 0, fullRebuild: true };
      }
      const frag = document.createDocumentFragment();
      if (items.length > 16) {
        _superPatchTpl.innerHTML = items.map((it) => it.render()).join("");
        const parsed = [..._superPatchTpl.content.children];
        if (parsed.length === items.length) {
          for (let i = 0; i < items.length; i++) {
            const el = parsed[i], it = items[i];
            el._tdKey = it.key;
            el._tdSig = it.sig;
            if (it.msgSig !== undefined) el._tdMsgSig = it.msgSig;
            if (it.optsHtml !== undefined) el._tdOptsHtml = it.optsHtml;
            if (it.optsSig !== undefined) el._tdOptsSig = it.optsSig;
            nodeMap.set(it.key, el);
            frag.appendChild(el);
          }
        } else {
          _superPatchTpl.innerHTML = "";
          for (let i = 0; i < items.length; i++) {
            const it = items[i], el = parseSuperNode(it.render());
            if (!el) continue;
            el._tdKey = it.key;
            el._tdSig = it.sig;
            if (it.msgSig !== undefined) el._tdMsgSig = it.msgSig;
            if (it.optsHtml !== undefined) el._tdOptsHtml = it.optsHtml;
            if (it.optsSig !== undefined) el._tdOptsSig = it.optsSig;
            nodeMap.set(it.key, el);
            frag.appendChild(el);
          }
        }
      } else {
        for (let i = 0; i < items.length; i++) {
          const it = items[i], el = parseSuperNode(it.render());
          if (!el) continue;
          el._tdKey = it.key;
          el._tdSig = it.sig;
          if (it.msgSig !== undefined) el._tdMsgSig = it.msgSig;
          if (it.optsHtml !== undefined) el._tdOptsHtml = it.optsHtml;
          if (it.optsSig !== undefined) el._tdOptsSig = it.optsSig;
          nodeMap.set(it.key, el);
          frag.appendChild(el);
        }
      }
      while (box.firstChild) box.removeChild(box.firstChild);
      box.appendChild(frag);
      stats.fullRebuilds++;
      stats.lastAdded = items.length;
      stats.lastUpdated = stats.lastRemoved = stats.lastReused = 0;
      stats.lastMs = performance.now() - t0;
      return { mutated: true, added: items.length, updated: 0, removed: 0, reused: 0, fullRebuild: true };
    }

    let added = 0, updated = 0, removed = 0, reused = 0, moved = 0;
    const nextKeys = new Set();
    for (let i = 0; i < items.length; i++) {
      const k = items[i].key;
      nextKeys.add(k);
      if (!nodeMap.has(k) && promotedPendingKeys.has(k)) {
        const alias = promotedPendingKeys.get(k);
        if (alias && nodeMap.has(alias)) {
          const existing = nodeMap.get(alias);
          nodeMap.delete(alias);
          existing._tdKey = k;
          nodeMap.set(k, existing);
        }
      }
    }
    for (const [k, el] of nodeMap) {
      if (!nextKeys.has(k)) {
        if (el.parentNode === box) box.removeChild(el);
        nodeMap.delete(k);
        removed++;
      }
    }

    let cursor = box.firstElementChild;
    let pendingFrag = null;
    const flushFrag = () => {
      if (!pendingFrag) return;
      if (cursor) box.insertBefore(pendingFrag, cursor);
      else box.appendChild(pendingFrag);
      pendingFrag = null;
    };

    for (let i = 0; i < items.length; i++) {
      const it = items[i];
      let el = nodeMap.get(it.key);
      if (!el) {
        el = parseSuperNode(it.render());
        if (!el) continue;
        el._tdKey = it.key;
        el._tdSig = it.sig;
        if (it.msgSig !== undefined) el._tdMsgSig = it.msgSig;
        if (it.optsHtml !== undefined) el._tdOptsHtml = it.optsHtml;
        if (it.optsSig !== undefined) el._tdOptsSig = it.optsSig;
        nodeMap.set(it.key, el);
        if (!pendingFrag) pendingFrag = document.createDocumentFragment();
        pendingFrag.appendChild(el);
        added++;
        continue;
      }
      flushFrag();
      if (el._tdSig !== it.sig) {
        if (it.canPromoteInPlace && el._tdMsgSig && el._tdMsgSig === it.msgSig && promoteThreadDrawerNodeInPlace(el, it)) {
          updated++;
          reused++;
        } else if (it.canPatchClapInPlace && el._tdMsgSig && el._tdMsgSig === it.msgSig && updateTdClapInPlace(el, it)) {
          updated++;
          reused++;
        } else if (it.canPatchCollieInPlace && el._tdMsgSig && el._tdMsgSig === it.msgSig && patchThreadDrawerCollieInPlace(el, it)) {
          updated++;
          reused++;
        } else {
          const fresh = parseSuperNode(it.render());
          if (fresh) {
            fresh._tdKey = it.key;
            fresh._tdSig = it.sig;
            if (it.msgSig !== undefined) fresh._tdMsgSig = it.msgSig;
            if (it.optsHtml !== undefined) fresh._tdOptsHtml = it.optsHtml;
            if (it.optsSig !== undefined) fresh._tdOptsSig = it.optsSig;
            carryRichVisualState(el, fresh);
            const wasCursor = el === cursor;
            if (el.parentNode === box) box.replaceChild(fresh, el);
            el = fresh;
            nodeMap.set(it.key, el);
            if (wasCursor) cursor = el;
            updated++;
          }
        }
      } else {
        reused++;
      }
      if (el === cursor) {
        cursor = el.nextElementSibling;
      } else {
        if (cursor) box.insertBefore(el, cursor);
        else box.appendChild(el);
        moved++;
      }
    }
    flushFrag();
    while (cursor) {
      const next = cursor.nextElementSibling;
      box.removeChild(cursor);
      cursor = next;
      removed++;
    }
    stats.lastAdded = added;
    stats.lastUpdated = updated;
    stats.lastRemoved = removed;
    stats.lastReused = reused;
    stats.lastMs = performance.now() - t0;
    return { mutated: added + updated + removed + moved > 0, added, updated, removed, reused, fullRebuild: false };
  }

  function renderThreadDrawer(opts = {}) {
    if (!tdDrawer || !tdListEl) return;
    const allEntries = opts.allEntries || chatEntries();
    const info = opts.info || computeReplyThreads(allEntries);
    const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
    if (th && th.rootId !== activeThreadRoot) {
      if (tdDraftRoot === activeThreadRoot) tdDraftRoot = th.rootId;
      activeThreadRoot = th.rootId;
    }
    if (!th) {
      closeThreadDrawer({ rerender: false });
      return;
    }
    const prevCount = tdLastCount;
    const sliceStart = Math.max(0, Math.min(th.list.length, Number(opts.sliceStart) || 0));
    const renderedCount = th.list.length - sliceStart;
    const activeInlineDrawer = (() => {
      const f = getActiveInlineFocus();
      return f && f.inDrawer ? f : null;
    })();
    const scrollBottom = !!opts.scrollBottom || tdForceScroll || (!activeInlineDrawer && prevCount > 0 && renderedCount > prevCount && !opts.preserveAnchor && (tdBodyEl ? (tdBodyEl.scrollHeight - tdBodyEl.scrollTop - tdBodyEl.clientHeight <= AT_BOTTOM_PX + 20) : true));
    tdForceScroll = false;

    if (!opts.skipMeta) {
      if (tdTitleEl) {
        if (tdTitleEl.textContent !== th.title) tdTitleEl.textContent = th.title;
        const nextFull = th.fullTitle || th.title;
        if (tdTitleEl.title !== nextFull) tdTitleEl.title = nextFull;
      }
      if (tdMetaEl) {
        const parts = th.missingRoot
          ? [tx("drawer.threadLoadedCount", "已加载 {n} 条", { n: th.list.length }), tx("drawer.threadHasEarlierRoot", "含更早起点")]
        : [tx("drawer.threadTotalCount", "共 {n} 条消息", { n: th.totalCount })];
      if (th.branchCount > 0) parts.push(tx("drawer.threadBranches", "含 {n} 处分支", { n: th.branchCount }));
        tdMetaEl.textContent = parts.join(" · ");
      }
      if (tdLocateRootBtn) {
        tdLocateRootBtn.hidden = !th.root?.id && !th.list[0]?.id;
      }
      renderThreadWorkers(th, info, allEntries, !!opts.force);
    }

    const pendIds = new Set(activePending().map((p) => p.id));
    const idxByKey = new Map();
    for (let i = 0; i < allEntries.length; i++) {
      const ek = entryKey(allEntries[i]);
      if (ek) idxByKey.set(ek, i);
    }
    const curDayStamp = dayBounds();
    const sig = JSON.stringify([
      th.rootId,
      sliceStart,
      curDayStamp,
      th.missingRoot?.id || "",
      tdLoadingRoot ? 1 : 0,
      canLoadOlder() ? 1 : 0,
      th.list.slice(sliceStart).map((m) => {
        const k = entryKey(m);
        const idx = idxByKey.get(k) ?? -1;
        const hasOpts = Array.isArray(m.options) && m.options.some((o) => typeof o === "string" && o.trim());
        const hasPendingOpts = m.role === "collie" && !!m.id && (hasOpts || !!m.check) && idx >= 0 && entryPendingNow(allEntries, idx, m.id, pendIds, hasOpts);
        const picked = m.id ? pickedReplyOpts.get(m.id) : null;
        const srvPick = m.pick ? `${m.pick.state || ""}:${m.pick.text || ""}` : "";
        const filesSig = Array.isArray(m.files) && m.files.length ? m.files.join(",") : "";
        const coTarget = m.role === "collie" ? resolveCopyOpenTarget(m, info.byId) : null;
        const coUsed = !!(coTarget && isCopyOpenUsed(m.id));
        const hasCoCheck = !!(coTarget && isPureCheckEntry(m));
        return [k, m.id || "", m.role, m.text, m.source_label || "", m.source_url || "", m.source_handoff ? 1 : 0, m.no_copy_open ? 1 : 0, coTarget ? `${coTarget.url}:${coTarget.handoff ? 1 : 0}:${coUsed ? 1 : 0}:${hasCoCheck ? 1 : 0}` : "", m.re?.entry || "", m.at || "", hasPendingOpts ? 1 : 0, picked ? `${picked.sending ? 1 : 0}:${picked.state || "picked"}:${picked.text}` : "", srvPick, m.id && m.id === openInlineDecisionId ? 1 : 0, filesSig, m.role === "collie" && m.id ? effectiveClaps(m.id, m) : 0];
      }),
    ]);
    if (sig !== tdLastSig || opts.force) {
      tdLastSig = sig;
      tdLastCount = renderedCount;
      const items = [];
      if (sliceStart === 0 && th.missingRoot) {
        const statusText = tdLoadingRoot
          ? tx("drawer.threadLoadingOlder", "正在拉取更早的话题起点…")
        : canLoadOlder()
          ? tx("drawer.threadOlderInHist", "起点消息在更早的历史记录中")
          : tx("drawer.threadOlderOutWindow", "起点消息已超出当前历史窗口");
        const canLoad = !tdLoadingRoot && canLoadOlder();
        const mrId = th.missingRoot.id || "";
        const mrWho = th.missingRoot.who || "";
        const mrText = th.missingRoot.text || "";
        items.push({
          key: "__td_older__",
          sig: `${mrId}|${mrWho}|${mrText}|${tdLoadingRoot ? 1 : 0}|${canLoad ? 1 : 0}`,
          render: () => {
            const loadBtn = canLoad
              ? `<button type="button" class="btn small td-older-btn" data-td-load-older>${esc(tx("drawer.threadLoadOlder", "加载更早起点"))}</button>`
              : "";
            const qPreview = mrText
              ? `<div class="td-older-quote"><b>${esc(mrWho || tx("collie.historyMsg", "历史消息"))}</b>${esc(plainLine(mrText))}</div>`
              : "";
            return `<div class="td-older"><div class="td-older-top"><span>${esc(statusText)}</span></div>${qPreview}${loadBtn}</div>`;
          },
        });
      }
      for (let i = sliceStart; i < th.list.length; i++) {
        const m = th.list[i];
        const k = entryKey(m);
        const isRoot = !th.missingRoot && i === 0;
        const prevInThread = i > 0 ? th.list[i - 1] : null;
        const pid = info.parentOf(m);
        const isBranch = !isRoot && !!pid && !!prevInThread && pid !== entryKey(prevInThread);
        const parent = pid ? info.byId.get(pid) : null;
        const at = +new Date(m.at) || 0;
        const who = threadWhoLabel(m);
        const isWorkerReport = !!info.workerReportOf?.has(k);
        const hasRootQuote = !!(isRoot || isWorkerReport) && !!(m.re && m.re.text);
        const entryIdx = idxByKey.get(k) ?? -1;
        const hasOpts = Array.isArray(m.options) && m.options.some((o) => typeof o === "string" && o.trim());
        const hasPendingOpts = m.role === "collie" && !!m.id && (hasOpts || !!m.check) && entryIdx >= 0 && entryPendingNow(allEntries, entryIdx, m.id, pendIds, hasOpts);
        const picked = m.id ? pickedReplyOpts.get(m.id) : null;
        const pickedSig = picked ? `${picked.sending ? 1 : 0}:${picked.state || "picked"}:${picked.text}` : "";
        const srvPickSig = m.pick ? `${m.pick.state || ""}:${m.pick.text || ""}` : "";
        const filesSig = Array.isArray(m.files) && m.files.length ? m.files.join(",") : "";
        const branchSig = isBranch && parent ? `${entryKey(parent)}|${parent.at || ""}|${threadWhoLabel(parent)}|${parent.text || ""}` : "";
        const rootQuoteSig = hasRootQuote ? `${m.re.who || ""}|${m.re.text}` : "";
        const copyOpenTarget = m.role === "collie" ? resolveCopyOpenTarget(m, info.byId) : null;
        const copyOpenUsed = !!(copyOpenTarget && isCopyOpenUsed(m.id));
        const hasCoCheck = !!(copyOpenTarget && isPureCheckEntry(m));
        const copyOpenBaseSig = copyOpenTarget ? `${copyOpenTarget.url}|${copyOpenTarget.handoff ? 1 : 0}|${copyOpenTarget.label || ""}|${hasCoCheck ? 1 : 0}` : "";
        const avatarSig = m.role === "collie" ? `av:${identityProfile.rev}:${peerAvatarVersion}` : "";
        const msgSig = [
          m.role, who, m.text || "", m.source_label || "", m.source_url || "", m.source_handoff ? 1 : 0, copyOpenBaseSig, isRoot ? 1 : 0, isBranch ? 1 : 0,
          branchSig, rootQuoteSig, filesSig, avatarSig,
        ].join("\x1f");
        const optsSig = entryIdx >= 0 ? replyOptsSig(m, entryIdx, allEntries, pendIds, hasCoCheck ? { inDrawer: true, copyOpenTarget } : { inDrawer: true }) : "";
        const renderOpts = () => (entryIdx >= 0 ? replyOptsMarkup(m, entryIdx, allEntries, pendIds, hasCoCheck ? { inDrawer: true, copyOpenTarget } : { inDrawer: true }) : "");
        const itemSig = [
          k, m.id || "", at ? sepTime(at) : "", msgSig,
          hasPendingOpts ? 1 : 0, pickedSig, srvPickSig, m.id && m.id === openInlineDecisionId ? 1 : 0,
          copyOpenUsed ? 1 : 0, optsSig,
        ].join("\x1f");
        const renderActs = () => m.id
          ? `<div class="td-node-acts">
              ${copyOpenTarget && !hasCoCheck ? renderCopyOpenBtnHtml(m.id, copyOpenTarget, "drawer") : ""}
              <button type="button" class="td-act" data-td-reply="${esc(m.id)}" title="${esc(tx("drawer.threadReplyTitle", "回复这条（新建分支）"))}" aria-label="${esc(tx("drawer.threadReplyAria", "回复这条"))}">${ICON_TD_REPLY}<span>${esc(tx("drawer.threadReplyBtn", "回复"))}</span></button>
          <button type="button" class="td-act" data-td-locate="${esc(m.id)}" title="${esc(tx("drawer.threadLocateTitle", "在主聊天流中定位"))}" aria-label="${esc(tx("drawer.threadLocateTitle", "在主聊天流中定位"))}">${ICON_TD_LOCATE}<span>${esc(tx("drawer.threadLocateBtn", "定位"))}</span></button>
            </div>`
          : "";
        items.push({
          key: k,
          sig: itemSig,
          msgSig,
          entryId: m.id || "",
          at,
          optsSig,
          renderOpts,
          copyOpenTarget,
          copyOpenUsed,
          canPromoteInPlace: m.role === "user",
          canPatchCollieInPlace: m.role === "collie",
          renderActs,
          render: () => {
            const avHtml = m.role === "user"
              ? `<span class="td-av user" aria-hidden="true">${ICON_TD_USER}</span>`
              : `<span class="td-av collie" aria-hidden="true">${collieRowAvatarHTML(m)}</span>`;
            const tagHtml = isRoot
              ? `<span class="td-tag">${esc(tx("drawer.threadStartTag", "起点"))}</span>`
              : isBranch
                ? `<span class="td-tag is-branch">${esc(tx("drawer.threadBranchTag", "分支"))}</span>`
                : "";
            const branchBreakHtml = isBranch
              ? `<div class="td-branch-break" aria-hidden="true"><span class="td-branch-node"></span><span class="td-branch-rule"></span></div>`
              : "";
            const branchRefHtml = isBranch && parent
              ? `<button type="button" class="td-branch-ref" data-jump-drawer="${esc(entryKey(parent))}" title="${esc(tx("drawer.threadBranchJumpTitle", "跳到分支来源消息"))}">` +
          `<span>${esc(tx("drawer.threadBranchRef", "↳ 回复 {at}{who}「{snip}」", { at: +new Date(parent.at) ? sepTime(+new Date(parent.at)) + " " : "", who: threadWhoLabel(parent), snip: threadSnippet(threadCleanText(parent), 24) }))}</span></button>`
              : "";
            const rootQuoteHtml = hasRootQuote
              ? `<div class="re" title="${esc(m.re.text)}"><span class="re-who">${esc(m.re.who || "")}</span>${esc(plainLine(m.re.text))}</div>`
              : "";
            const artifactsHtml = renderEntryArtifacts(m);
            const srcBadgeHtml = renderSourceBadgeHtml(m, "td-src-badge");
            const optsHtml = m.role === "collie" ? renderOpts() : "";
            const bodyHtml = m.role === "user"
              ? `<div class="td-text td-user-text">${rootQuoteHtml}${userText(m.text)}</div>`
              : `<div class="td-text msg assistant">${rootQuoteHtml}${renderCollieBody(m.text, m.files, m.tone === "peer-note")}${artifactsHtml}${optsHtml}</div>`;
            return `<article class="td-node${isBranch ? " is-branch" : ""}" data-td-id="${esc(k)}" data-entry-id="${esc(m.id || "")}">
          ${branchBreakHtml}
          <div class="td-rail">${avHtml}</div>
          <div class="td-content">
            <div class="td-node-top">
              <span class="td-who">${esc(who)}</span>
              ${at ? `<span class="td-when" title="${esc(fullTime(at))}">${esc(sepTime(at))}</span>` : ""}
              ${tagHtml}
              ${renderActs()}
            </div>
            ${srcBadgeHtml}
            ${branchRefHtml}
            ${bodyHtml}
          </div>
        </article>`;
          },
        });
      }
      const savedDrawerInlineFocus = captureInlineInputFocus(tdListEl);
      if (canPatchSuperDom(tdListEl)) {
        // Preserve reading scroll position if older messages were prepended while scrolled up.
        let prepAnchor = null, prepTop = 0;
        const prevTdRoot = tdListEl._tdRoot || "";
        const sameOrUpgradedRoot = prevTdRoot === th.rootId || (!!prevTdRoot && !!tdListEl._tdNodes?.has(prevTdRoot) && items.some((it) => it.key === prevTdRoot));
        if (activeInlineDrawer?.entryId && tdBodyEl && sameOrUpgradedRoot) {
          const inlineNode = tdListEl.querySelector?.(`.td-node[data-entry-id="${CSS.escape(activeInlineDrawer.entryId)}"]`);
          if (inlineNode && typeof inlineNode.getBoundingClientRect === "function") {
            prepAnchor = inlineNode;
            prepTop = inlineNode.getBoundingClientRect().top;
          }
        }
        if (!prepAnchor && !scrollBottom && !opts.focusMsgId && typeof opts.restoreScrollTop !== "number"
          && tdBodyEl && sameOrUpgradedRoot && prevCount > 0 && renderedCount > prevCount) {
          const curFirst = tdListEl.querySelector?.(".td-node[data-td-id]");
          const firstKey = curFirst?.dataset?.tdId || "";
          const nextFirstNodeItem = items.find((it) => it.key !== "__td_older__");
          if (curFirst && firstKey && nextFirstNodeItem && nextFirstNodeItem.key !== firstKey
            && typeof curFirst.getBoundingClientRect === "function") {
            prepAnchor = curFirst;
            prepTop = curFirst.getBoundingClientRect().top;
          }
        }
        patchThreadDrawerList(tdListEl, th.rootId, items);
        observeRichVisuals(tdListEl);
        if (prepAnchor && prepAnchor.isConnected && typeof prepAnchor.getBoundingClientRect === "function") {
          const delta = prepAnchor.getBoundingClientRect().top - prepTop;
          if (Math.abs(delta) > 0.5) tdBodyEl.scrollTop += delta;
        }
      } else {
        tdListEl.innerHTML = items.map((it) => it.render()).join("");
        observeRichVisuals(tdListEl);
      }
      if (savedDrawerInlineFocus) {
        restoreInlineInputFocus(tdListEl, savedDrawerInlineFocus);
      }
      hydrateRichContent(tdListEl);
    }
    updateThreadTargetBanner(th, info.byId);
    syncThreadComposerHint();
    syncThreadSendBtn();
    if (activeThreadRoot === th.rootId && !tdDrawer?.hidden && !document.hidden && isTopicCursorUnread(th)) {
      const tdAtBottom = scrollBottom || !tdBodyEl || tdBodyEl.clientHeight <= 0 || (tdBodyEl.scrollHeight - tdBodyEl.scrollTop - tdBodyEl.clientHeight <= AT_BOTTOM_PX + 24);
      if (tdAtBottom) markTopicRead(th, null, { entries: allEntries, threadInfo: info });
    }

    if (opts.focusMsgId) {
      requestAnimationFrame(() => focusNodeInDrawer(opts.focusMsgId, { instant: !!opts.instantFocus }));
    } else if (typeof opts.restoreScrollTop === "number" && tdBodyEl) {
      requestAnimationFrame(() => { tdBodyEl.scrollTop = opts.restoreScrollTop; });
    } else if (scrollBottom && tdBodyEl) {
      requestAnimationFrame(() => { tdBodyEl.scrollTop = tdBodyEl.scrollHeight; });
    }
  }
  function syncThreadDrawer(opts = {}) {
    if (!activeThreadRoot) return;
    renderThreadDrawer(opts);
  }
  function openThreadDrawer(rootId, focusMsgId = "", anchorId = "", opts = {}) {
    if (!tdDrawer || !rootId) return;
    if (replyTo && isSuperComposerEmpty()) setReply(null);
    cancelInitialAnchor();
    const allEntries = chatEntries();
    const info = computeReplyThreads(allEntries);
    const resolved = resolveThread(info, rootId, anchorId || focusMsgId || rootId);
    if (!resolved) return;
    const realRoot = resolved.rootId;
    const clearedTopicUnread = markTopicRead(resolved, null, { entries: allEntries, threadInfo: info, skipRender: true });
    const appEl = $("#app");
    const hadThread = !!appEl.classList.contains("has-thread");
    const wasAnyDrawer = isAnyRightDrawerOpen();
    const desktopMode = isDesktopDrawerViewport();
    const closingNotesOverlay = !isWideNotesViewport() && notesOpen;
    const prevOpenW = wasAnyDrawer ? (_drawerGlideState ? _drawerGlideState.targetW : _lastDrawerW) : 0;
    const prevVisualShift = desktopMode ? captureCollieVisualShift(wasAnyDrawer, prevOpenW) : 0;
    const sc = desktopMode && view === "collie" ? viewScroller("collie") : null;
    const lockSnap = sc && !hadThread ? (collieLayoutLock?.snap || captureColliePos(sc)) : null;
    applyDrawerReturnOnOpen(opts);
    if (appEl.classList.contains("has-file")) closeFilePane({ immediate: true, switching: true });
    if (activeWorkerKey) closeWorkerDrawer({ immediate: true, switching: true });
    if (closingNotesOverlay) {
      sidePaneOverlay = "";
      syncNotebookVisibility({ immediate: true });
    }
    const closingSideOverlay = !desktopMode && sideOverlayOpen && isOverlaySidebarViewport();
    if (closingSideOverlay) setSideOverlayOpen(false);
    clearTimeout(tdHideTimer);
    tdHideTimer = 0;
    if (tdDrawer) tdDrawer._sdHideTimer = 0;
    const wasClosingOverlay = !desktopMode && !hadThread && !!tdDrawer && !tdDrawer.hidden;
    resetDrawerMotion(tdDrawer, { keepWillChange: wasClosingOverlay });
    const switched = activeThreadRoot !== realRoot;
    if (tdDraftRoot && tdDraftRoot !== realRoot) tdComposer?._clearFiles?.();
    tdDraftRoot = realRoot;
    activeThreadRoot = realRoot;
    activeThreadAnchor = anchorId || focusMsgId || realRoot;
    if (switched) {
      drawerReplyTarget = null;
      tdLastSig = "";
      tdWorkersSig = "";
      tdLastCount = 0;
    }
    applyThreadWidth();
    const nextW = _lastThreadW || _lastDrawerW || 432;
    const mobileSwap = !isDesktopDrawerViewport() && (!!opts.returnTo || !!opts.restoring || closingNotesOverlay || wasAnyDrawer);
    clearTimeout(tdDrawer._fullRenderTimer);
    tdDrawer._fullRenderTimer = 0;
    if (tdDrawer._fullRenderRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(tdDrawer._fullRenderRAF);
    }
    tdDrawer._fullRenderRAF = 0;
    if (!desktopMode && rootVHSyncTimer) syncRootVHNow();
    else if (!desktopMode && rootVHSyncPending) syncRootVHNow(true);
    const wasHidden = !!tdDrawer.hidden;
    if (wasHidden) tdDrawer.hidden = false;
    if ("inert" in tdDrawer) tdDrawer.inert = false;
    if (tdScrim) {
      clearMobileSheetOpen(tdScrim);
      tdScrim.classList.remove("is-dragging", "is-scrim-closing");
      tdScrim.style.opacity = "";
      if (desktopMode) {
        tdScrim.hidden = true;
      } else {
        if (mobileSwap || closingSideOverlay) holdScrimImmediate(tdScrim);
        tdScrim.hidden = false;
      }
    }
    if (!desktopMode && !hadThread && !opts.immediate) {
      if (wasHidden && !mobileSwap) {
        playMobileSheetOpen(tdDrawer, closingSideOverlay ? null : tdScrim);
      } else if (!wasHidden && !mobileSwap) {
        playMobileSheetOpen(tdDrawer, closingSideOverlay ? null : tdScrim, { resume: true });
      } else {
        promoteSheetWillChange(tdDrawer, "transform", 340);
        if (tdScrim) promoteSheetWillChange(tdScrim, "opacity", 340);
      }
    }
    let preStaged = "";
    const threadStageKind = (!hadThread && !opts.immediate && desktopMode)
      ? (!wasAnyDrawer ? "open" : (nextW > prevOpenW + 1 ? "widen" : (nextW < prevOpenW - 1 ? "narrow" : "")))
      : "";
    if (threadStageKind) {
      preStaged = preStageDesktopDrawer(appEl, threadStageKind, wasAnyDrawer ? prevOpenW : 0, nextW);
    }
    tdDrawer.setAttribute("aria-hidden", "false");
    $("#v-collie")?.classList?.remove("is-main-focused");
    appEl.classList.add("has-thread");
    syncThreadWideUI();
    syncDrawerBackButtons();
    if (!closingNotesOverlay) {
      syncNotebookVisibility({ immediate: wasAnyDrawer || !!opts.immediate, deferShift: !hadThread && !opts.immediate && desktopMode });
    }
    let glided = false;
    if (mobileSwap && !hadThread && !opts.immediate) {
      playMobileSheetSwap(tdDrawer, opts.restoring ? "return" : "drill");
    } else if (!hadThread && !opts.immediate) {
      if (!wasAnyDrawer) {
        glided = runDesktopDrawerGlide({ kind: "open", drawerEl: tdDrawer, fromW: 0, toW: nextW, startOffset: prevVisualShift, lockSnap });
        if (!glided) playDrawerTransition(tdDrawer, false);
      } else {
        if (nextW > prevOpenW + 1) glided = runDesktopDrawerGlide({ kind: "widen", drawerEl: tdDrawer, fromW: prevOpenW, toW: nextW, lockSnap });
        else if (nextW < prevOpenW - 1) glided = runDesktopDrawerGlide({ kind: "narrow", drawerEl: tdDrawer, fromW: prevOpenW, toW: nextW, lockSnap });
        playDrawerTransition(tdDrawer, true);
      }
    }
    if (!glided && preStaged) clearPreStagedDesktopDrawer(appEl, preStaged);
    if (desktopMode) {
      // Quietly hide the main-stream thinking row and clear left focus while side-by-side drawer takes focus.
      const wk = $("#super-working"), st = $("#router-status");
      if (wk) wk.hidden = true;
      if (st) st.hidden = false;
      const ae = document.activeElement;
      if (ae && $("#v-collie")?.contains?.(ae) && typeof ae.blur === "function") ae.blur();
    }
    clearTimeout(tdDrawer._markTimer);
    tdDrawer._markTimer = 0;
    if (desktopMode) {
      syncActiveThreadMarks(info);
    } else {
      if ($("#super-thread")?.querySelector?.(".in-active-thread")) {
        // Mobile bottom sheet covers #super-thread completely; only clear stale marks if resized from desktop.
        for (const n of $$("#super-thread .in-active-thread")) n.classList.remove("in-active-thread");
      }
      if (clearedTopicUnread) renderCollieThreadsMenu(info, allEntries);
    }
    if (desktopMode && lockSnap && view === "collie") {
      beginCollieLayoutLock(lockSnap, { trackTransition: false, duration: 240, skipInitialApply: glided });
    }
    const hasRestore = typeof opts.restoreScrollTop === "number";
    const alreadyWarm = tdListEl?._tdRoot === realRoot && (tdListEl?.childElementCount || 0) >= resolved.list.length;
    const mobileColdSlice = !desktopMode && !hadThread && !opts.immediate && !hasRestore && !alreadyWarm && resolved.list.length > 6;
    let initialSliceStart = 0;
    if (mobileColdSlice) {
      const fIdx = focusMsgId ? resolved.list.findIndex((m) => entryKey(m) === focusMsgId || m.id === focusMsgId) : -1;
      initialSliceStart = fIdx >= 0
        ? Math.max(0, Math.min(resolved.list.length - 6, fIdx - 2))
        : Math.max(0, resolved.list.length - 6);
    }
    renderThreadDrawer({
      allEntries,
      info,
      focusMsgId,
      instantFocus: !desktopMode && !hadThread && !opts.immediate,
      scrollBottom: !focusMsgId && !hasRestore,
      restoreScrollTop: hasRestore ? opts.restoreScrollTop : undefined,
      sliceStart: initialSliceStart,
      force: !alreadyWarm,
    });
    if (initialSliceStart > 0) {
      let remStart = initialSliceStart;
      const mountNextChunk = () => {
        tdDrawer._fullRenderTimer = 0;
        if (activeThreadRoot !== realRoot || tdDrawer.hidden) return;
        remStart = Math.max(0, remStart - 4);
        renderThreadDrawer({ sliceStart: remStart, preserveAnchor: true, skipMeta: true });
        if (remStart > 0) {
          tdDrawer._fullRenderTimer = setTimeout(mountNextChunk, 40);
        }
      };
      tdDrawer._fullRenderTimer = setTimeout(mountNextChunk, 290);
    }
    if (resolved.missingRoot && canLoadOlder()) {
      ensureThreadRootLoaded(activeThreadRoot, false);
    }
  }
  function closeThreadDrawer(opts = {}) {
    if (!tdDrawer) return;
    const appEl = $("#app");
    const wasOpen = !!activeThreadRoot || !tdDrawer.hidden;
    const hadThread = appEl.classList.contains("has-thread");
    const switching = !!opts.switching;
    const desktopMode = isDesktopDrawerViewport();
    const dismissAll = !!opts.dismissAll;
    if (!opts.immediate && !switching && !activeThreadRoot && !hadThread && !tdDrawer.hidden && (tdDrawer.classList?.contains("is-closing") || tdDrawer.classList?.contains("is-sheet-closing"))) {
      return;
    }
    if (!switching && !opts.immediate && !dismissAll && !opts.skipReturnPop && activeThreadRoot && drawerReturnStack.length > 0) {
      if (popDrawerReturnStack()) return;
    }
    if (!switching && (dismissAll || opts.immediate)) {
      clearDrawerReturnStack({ syncHistory: dismissAll });
    }
    const ae = document.activeElement;
    if (ae && tdDrawer.contains?.(ae) && typeof ae.blur === "function") ae.blur();
    const sc = desktopMode && wasOpen && !switching && view === "collie" ? viewScroller("collie") : null;
    const lockSnap = sc ? (collieLayoutLock?.snap || captureColliePos(sc)) : null;
    const closingW = _lastThreadW || _lastDrawerW || 432;
    const startOffset = desktopMode && !switching && hadThread ? captureCollieVisualShift(true, closingW) : 0;
    if (switching) finishDrawerGlide(true);
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const desktopCloseAnim = !opts.immediate && !switching && !reduced && hadThread && desktopMode && !tdDrawer.hidden;
    const overlayCloseAnim = !opts.immediate && !switching && !reduced && !desktopMode && wasOpen && !tdDrawer.hidden;
    clearTimeout(tdDrawer._markTimer);
    tdDrawer._markTimer = 0;
    clearTimeout(tdDrawer._fullRenderTimer);
    tdDrawer._fullRenderTimer = 0;
    if (tdDrawer._fullRenderRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(tdDrawer._fullRenderRAF);
    }
    tdDrawer._fullRenderRAF = 0;
    activeThreadRoot = null;
    activeThreadAnchor = "";
    drawerReplyTarget = null;
    tdLastSig = "";
    tdWorkersSig = "";
    tdLastCount = 0;
    if (!overlayCloseAnim && tdWorkersEl) { tdWorkersEl.hidden = true; tdWorkersEl.innerHTML = ""; }
    if (desktopCloseAnim) {
      resetDrawerMotion(tdDrawer);
      tdDrawer.style.setProperty("--drawer-close-w", closingW + "px");
      tdDrawer.classList.add("is-closing");
    } else if (overlayCloseAnim) {
      resetDrawerMotion(tdDrawer, { keepWillChange: true });
      tdDrawer.classList.add("is-sheet-closing");
      promoteSheetWillChange(tdDrawer, "transform", 0);
    } else {
      resetDrawerMotion(tdDrawer);
    }
    if (tdScrim) {
      clearMobileSheetOpen(tdScrim);
      tdScrim.classList.remove("is-dragging", "is-scrim-closing");
      tdScrim.style.opacity = "";
      if (overlayCloseAnim) {
        tdScrim.classList.add("is-scrim-closing");
        promoteSheetWillChange(tdScrim, "opacity", 0);
      } else clearSheetWillChange(tdScrim);
      if (desktopMode) tdScrim.hidden = true;
    }
    appEl.classList.remove("has-thread");
    appEl.classList.remove("thread-wide");
    if (!switching) syncAppDrawerClasses();
    $("#v-collie")?.classList?.remove("is-main-focused");
    syncThreadWideUI();
    if (!switching) syncDrawerBackButtons();
    if (!switching) ensureDockedSidebarInteractive();
    if (!switching) syncNotebookVisibility({ immediate: !!opts.immediate, deferShift: desktopCloseAnim, fromDrawerClose: desktopCloseAnim });
    tdDrawer.setAttribute("aria-hidden", "true");
    clearTimeout(tdHideTimer);
    tdHideTimer = 0;
    if (tdDrawer) tdDrawer._sdHideTimer = 0;
    const hideNow = () => {
      tdHideTimer = 0;
      if (tdDrawer) tdDrawer._sdHideTimer = 0;
      if (activeThreadRoot || appEl.classList.contains("has-thread")) return;
      resetDrawerMotion(tdDrawer);
      if (tdWorkersEl) { tdWorkersEl.hidden = true; tdWorkersEl.innerHTML = ""; }
      tdDrawer.hidden = true;
      if ("inert" in tdDrawer) tdDrawer.inert = true;
      if (tdScrim) {
        tdScrim.classList.remove("is-dragging", "is-scrim-prep", "is-scrim-opening", "is-scrim-closing", "is-scrim-hold");
        clearSheetWillChange(tdScrim);
        tdScrim.style.opacity = "";
        tdScrim.hidden = true;
      }
      if (!desktopMode && !switching) reconcileMobileViewportAfterReturn();
    };
    let glided = false;
    if (opts.immediate || switching || reduced) {
      hideNow();
    } else if (desktopCloseAnim) {
      const targetShift = view === "collie" && $("#v-collie")?.classList?.contains("has-notes") && isWideNotesViewport()
        ? computeCollieShiftPx(280) : 0;
      glided = runDesktopDrawerGlide({ kind: "close", drawerEl: tdDrawer, fromW: closingW, toW: 0, startOffset, targetShift, lockSnap, onDone: hideNow });
      if (!glided) { tdHideTimer = setTimeout(hideNow, 170); if (tdDrawer) tdDrawer._sdHideTimer = tdHideTimer; }
    } else if (overlayCloseAnim) {
      tdHideTimer = playOverlaySheetClose(tdDrawer, tdScrim, hideNow);
    } else {
      hideNow();
    }
    if (!desktopMode && !switching) {
      if (isKbFlipActive()) clearKbFlip({ flushVH: true });
      reconcileMobileViewportAfterReturn();
    }
    if (desktopMode && lockSnap && view === "collie") {
      beginCollieLayoutLock(lockSnap, { trackTransition: false, duration: 240, skipInitialApply: glided });
    }
    if (wasOpen && !switching && opts.rerender !== false && view === "collie") {
      if (desktopMode || $("#super-thread")?.querySelector?.(".in-active-thread")) {
        syncActiveThreadMarks();
      }
      if (hadThread && desktopMode) {
        renderSuper();
      }
    }
  }
  function locateFromDrawer(msgId) {
    if (!msgId) return;
    if (!isDesktopDrawerViewport() && activeThreadRoot) closeThreadDrawer({ dismissAll: true });
    requestAnimationFrame(() => jumpToEntry(msgId));
  }

  if (tdDrawer) {
    const tdHandleBtn = $("#td-handle");
    const tdHeadEl = tdDrawer.querySelector(".td-head");
    tdWidenBtn?.addEventListener("click", (e) => {
      if (!isDesktopDrawerViewport() || !activeThreadRoot) return;
      if (e?.detail > 0 && typeof tdWidenBtn.blur === "function") tdWidenBtn.blur();
      setThreadWide(!threadWide, { fromToggle: true });
    });
    $("#v-collie")?.addEventListener("pointerdown", () => {
      if (isDesktopThreadSideBySide()) $("#v-collie")?.classList?.add("is-main-focused");
    });
    tdDrawer.addEventListener("pointerdown", () => {
      $("#v-collie")?.classList?.remove("is-main-focused");
    });
    $("#v-collie")?.addEventListener("click", (e) => {
      if (!activeThreadRoot || !threadWide || !isDesktopDrawerViewport()) return;
      if (window.getSelection?.()?.toString()) return;
      if (e.target.closest?.("a, button, input, textarea, select, label, .composer, .d-head, .crew, .super-search, .pending-wrap, .msg, .event, .ask, .thumb")) return;
      setThreadWide(false);
    });
    let lastThreadResizeW = innerWidth;
    addEventListener("resize", () => {
      const wChanged = innerWidth !== lastThreadResizeW;
      lastThreadResizeW = innerWidth;
      if (!wChanged) return;
      finishDrawerGlide(true);
      if (activeThreadRoot) applyThreadWidth();
      else syncThreadWideUI();
    }, { passive: true });
    tdCloseBtn?.addEventListener("click", () => closeThreadDrawer());
    tdScrim?.addEventListener("click", () => closeThreadDrawer({ dismissAll: true }));
    bindDrawerSheetDrag(
      tdDrawer,
      tdScrim,
      [tdHandleBtn, tdHeadEl],
      () => !!activeThreadRoot,
      () => {
        if (!isWideNotesViewport()) sidePaneOverlay = "";
        closeThreadDrawer({ dismissAll: true });
      },
      { scrollAreas: [tdBodyEl] },
    );
    tdWorkersEl?.addEventListener("click", (e) => {
      const a = e.target.closest("a.td-worker[data-td-worker]");
      if (!a || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
      if (view !== "collie") return;
      e.preventDefault();
      const href = a.getAttribute?.("href") || "";
      const paneId = href.startsWith("#/p/") ? decodeURIComponent(href.slice(4)).trim() : "";
      const histId = href.startsWith("#/h/") ? decodeURIComponent(href.slice(4)).trim() : "";
      const ret = captureThreadReturnTo();
      openWorkerDrawer({ worker: a.dataset.tdWorker, paneId, histId, fromThreadRoot: activeThreadRoot || "", ...(ret ? { returnTo: ret } : {}) });
    });
    tdLocateRootBtn?.addEventListener("click", () => {
      const info = computeReplyThreads(chatEntries());
      const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
      const target = th?.root?.id || th?.list?.[0]?.id || "";
      if (target) locateFromDrawer(target);
    });
    tdTargetReset?.addEventListener("click", () => {
      drawerReplyTarget = null;
      const info = computeReplyThreads(chatEntries());
      const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
      if (th) updateThreadTargetBanner(th, info.byId);
      tdInput?.focus({ preventScroll: true });
    });
    tdListEl?.addEventListener("click", (e) => {
      if (e.target.closest(".reply-ack[data-ack], .reply-ack-inline[data-ack], .reply-opt[data-opt], [data-toggle-inline], [data-inline-send], [data-inline-cancel], [data-open-file]")) {
        handleQuickOptionClick(e, { scrollBottom: false, inDrawer: true });
        return;
      }
      const wkLink = e.target.closest('a[data-open-worker], a[href^="#/w/"], a[href^="#/p/"], a[href^="#/h/"]');
      if (wkLink && openWorkerFromLink(wkLink, e, activeThreadRoot || "")) return;
      const loadBtn = e.target.closest("[data-td-load-older]");
      if (loadBtn) {
        e.preventDefault();
        ensureThreadRootLoaded(activeThreadRoot, true);
        return;
      }
      const replyBtn = e.target.closest("[data-td-reply]");
      if (replyBtn) {
        e.preventDefault();
        const info = computeReplyThreads(chatEntries());
        const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
        if (!th) return;
        drawerReplyTarget = replyBtn.dataset.tdReply;
        updateThreadTargetBanner(th, info.byId);
        tdInput?.focus({ preventScroll: true });
        return;
      }
      const locBtn = e.target.closest("[data-td-locate]");
      if (locBtn) {
        e.preventDefault();
        locateFromDrawer(locBtn.dataset.tdLocate);
        return;
      }
      const jumpBtn = e.target.closest("[data-jump-drawer]");
      if (jumpBtn) {
        e.preventDefault();
        focusNodeInDrawer(jumpBtn.dataset.jumpDrawer);
        return;
      }
      if (e.target.closest("a, button, input, textarea, select, label, form, .src-badge, .reply-inline, .decision-wrap, details, summary, .thumb, img, pre, code")) return;
      if (window.getSelection?.()?.toString()) return;
      const node = e.target.closest(".td-node[data-entry-id]");
      const eid = node?.dataset.entryId || "";
      if (eid) locateFromDrawer(eid);
    });
    tdListEl?.addEventListener("load", (e) => {
      if (e.target?.tagName !== "IMG" || !tdBodyEl) return;
      if (performance.now() < tdAutoStickUntil) tdBodyEl.scrollTop = tdBodyEl.scrollHeight;
    }, true);
    if (tdBodyEl) {
      let tdWasAtBottom = true, tdPrevW = 0, tdPrevH = 0, tdGraceUntil = 0;
      tdBodyEl.addEventListener("scroll", () => {
        if (performance.now() < tdGraceUntil) return;
        tdWasAtBottom = (tdBodyEl.scrollHeight - tdBodyEl.scrollTop - tdBodyEl.clientHeight) <= 36;
        if (tdWasAtBottom && activeThreadRoot && _hasAnyTopicCursorUnread && !document.hidden) {
          const curEntries = chatEntries();
          const curInfo = computeReplyThreads(curEntries);
          const curTh = curInfo.allThreads?.get(activeThreadRoot);
          if (curTh && isTopicCursorUnread(curTh)) markTopicRead(curTh, null, { entries: curEntries, threadInfo: curInfo });
        }
      }, { passive: true });
      if (typeof ResizeObserver === "function") {
        new ResizeObserver(() => {
          if (isLayoutGliding() || !activeThreadRoot || tdDrawer.hidden || tdBodyEl.clientHeight <= 0) return;
          const w = tdBodyEl.clientWidth, h = tdBodyEl.clientHeight;
          if (tdPrevW === 0 && tdPrevH === 0) { tdPrevW = w; tdPrevH = h; return; }
          if (w === tdPrevW && h === tdPrevH) return;
          tdPrevW = w; tdPrevH = h;
          const inlineFocus = getActiveInlineFocus();
          if (inlineFocus && inlineFocus.inDrawer && inlineFocus.scroller === tdBodyEl) {
            tdGraceUntil = performance.now() + 180;
            ensureInlineCardVisible(tdBodyEl, inlineFocus.entryId, { inDrawer: true, instant: true });
            return;
          }
          if (tdWasAtBottom) {
            tdGraceUntil = performance.now() + 180;
            tdBodyEl.scrollTop = tdBodyEl.scrollHeight;
          }
        }).observe(tdBodyEl);
      }
    }
    if (tdComposer && tdInput) {
      tdComposerCtrl = bindComposer(tdComposer, tdInput, async (text, ctx) => {
        tdForceScroll = true;
        tdAutoStickUntil = performance.now() + 1200;
        const mainSc = view === "collie" ? viewScroller("collie") : null;
        const commitRead = isCollieNearBottom(mainSc) || computeUnreadInfo().count === 0;
        await sendSuper(text, ctx.targetRe, false, undefined, { scrollBottom: false, commitRead });
        if (tdBodyEl) requestAnimationFrame(() => { tdBodyEl.scrollTop = tdBodyEl.scrollHeight; });
      }, () => targetNow().machine, {
        fallbackToHubOnOffline: true,
        sendBtn: tdSendBtn,
        grow: growThreadInput,
        trim: true,
        syncSendBtn: syncThreadSendBtn,
        onFilesChange: () => {
          if (tdBodyEl && tdBodyEl.scrollHeight - tdBodyEl.scrollTop - tdBodyEl.clientHeight <= AT_BOTTOM_PX + 24) {
            requestAnimationFrame(() => { tdBodyEl.scrollTop = tdBodyEl.scrollHeight; });
          }
        },
        beforeSend: () => {
          if (!activeThreadRoot) return false;
          const info = computeReplyThreads(chatEntries());
          const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
          if (!th) return false;
          const fallbackLatest = [...th.list].reverse().find((x) => x.id) || th.latest;
          const targetMsg = (drawerReplyTarget && info.byId.get(drawerReplyTarget)?.id)
            ? info.byId.get(drawerReplyTarget)
            : fallbackLatest;
          if (!targetMsg?.id) return false;
          if (replyTo && (replyTo.entry === targetMsg.id || isSuperComposerEmpty())) setReply(null);
          const ctx = {
            targetRe: { entry: targetMsg.id, who: threadWhoLabel(targetMsg), text: targetMsg.text },
            prevBranch: drawerReplyTarget,
          };
          drawerReplyTarget = null;
          return ctx;
        },
        onError: (ctx) => {
          if (ctx) drawerReplyTarget = ctx.prevBranch;
          if (activeThreadRoot) syncThreadDrawer();
        },
      });
    }
    tdGripEl?.addEventListener("pointerdown", (e) => {
      if (!isDesktopDrawerViewport()) return;
      e.preventDefault();
      finishDrawerGlide(true);
      const grip = e.currentTarget;
      grip.setPointerCapture(e.pointerId);
      document.body.classList.add("dragging");
      const sc = view === "collie" ? viewScroller("collie") : null;
      const dragSnap = sc ? captureColliePos(sc) : null;
      const max = threadDragMax();
      const startX = e.clientX;
      let moved = false;
      const move = (ev) => {
        if (!moved && Math.abs(ev.clientX - startX) < 2) return;
        moved = true;
        const nextW = Math.max(360, Math.min(Math.round(innerWidth - ev.clientX), max));
        setThreadW(nextW);
        if (dragSnap && sc && view === "collie") applyColliePos(sc, dragSnap);
      };
      const up = () => {
        grip.removeEventListener("pointermove", move);
        grip.removeEventListener("pointerup", up);
        grip.removeEventListener("pointercancel", up);
        document.body.classList.remove("dragging");
        if (moved) {
          const finalW = _lastThreadW || parseInt(getComputedStyle(tdDrawer).getPropertyValue("--thread-w")) || drawerDefaultW();
          if (finalW >= drawerGripWideCut()) {
            setUnifiedDrawerWide(true);
          } else {
            setUnifiedDrawerWide(false);
            store.set("drawerW", finalW);
          }
          syncThreadWideUI();
        }
        if (dragSnap && sc && view === "collie") applyColliePos(sc, dragSnap);
      };
      grip.addEventListener("pointermove", move);
      grip.addEventListener("pointerup", up, { once: true });
      grip.addEventListener("pointercancel", up, { once: true });
    });
    document.addEventListener("keydown", (e) => {
      if (e.key !== "Escape" || !activeThreadRoot || tdDrawer.hidden) return;
      if (e.isComposing || e.keyCode === 229) return;
      if (superSearchOpen || document.querySelector("dialog[open]") || pickOpen || dirCtx) return;
      e.preventDefault();
      closeThreadDrawer();
    });
    syncThreadComposerHint();
    syncThreadSendBtn();
  }

