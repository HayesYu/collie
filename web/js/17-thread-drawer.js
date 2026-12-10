  // ───────────────────────────── natural reply-chain thread drawer
  var thPopSig = "";
  var ICON_NP_CONTINUE = '<svg class="np-task-foot-ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M6.5 4.5L3 8l3.5 3.5M3.5 8h6.2a3.3 3.3 0 0 1 3.3 3.3v.7"/></svg>';
  var ICON_NP_DETAILS = '<svg class="np-task-foot-ico" viewBox="0 0 16 16" aria-hidden="true"><rect x="2.2" y="3" width="11.6" height="10" rx="2"/><path d="M5.2 6.8l1.8 1.5-1.8 1.5M8.4 9.8h2.4"/></svg>';
  var ICON_NP_FILE = '<svg class="np-task-foot-ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M4.2 2.2h5.1L12.3 5.2v8.6a.9.9 0 0 1-.9.9H4.2a.9.9 0 0 1-.9-.9V3.1a.9.9 0 0 1 .9-.9z"/><path d="M9.1 2.3v3.1h3.1"/></svg>';
  let inactiveThreadsOpen = false;
  function invalidateCollieThreadsMenu(opts) {
    if (!opts?.keepDomSig) thPopSig = "";
    _thPopInputSig = "";
    _thMenuRowsCache = { key: "", allRows: [], activeRows: [] };
  }
  async function toggleTopicPin(pinKey, rootId = "", topic = "", title = "") {
    const cleanTopic = cleanTopicText(typeof extractPinnedTopicDisplay === "function" ? extractPinnedTopicDisplay(topic) : topic);
    if (!cleanTopic) return;
    const canonKey = normalizePinnedTopicKey(cleanTopic);
    if (!canonKey) return;
    const cleanRootId = String(rootId || "").trim();
    const fakeTh = {
      rootId: cleanRootId,
      topic: cleanTopic,
      topicKey: normalizeTopicKey(cleanTopic),
      _pinKey: String(pinKey || "").trim() || canonKey,
    };
    const cands = topicCandidatePinKeys(fakeTh);
    const curPinned = isTopicRowPinned(fakeTh);
    const nextPinned = !curPinned;
    const opSeq = ++_topicPinSeq;
    for (const [lk, lv] of [...pinnedTopicsLocal.entries()]) {
      if (lk === canonKey || cands.some((ck) => lv.keys.includes(ck))) pinnedTopicsLocal.delete(lk);
    }
    const locRec = {
      canonKey,
      pinned: nextPinned,
      seq: opSeq,
      inflight: true,
      keys: cands.length ? cands : [canonKey],
      rootId: cleanRootId,
      topic: cleanTopic,
    };
    pinnedTopicsLocal.set(canonKey, locRec);
    syncPinnedTopicsFallbackFromState();
    invalidateCollieThreadsMenu();
    renderCollieThreadsMenu();
    const dispTitle = cleanTopicText(title) || cleanTopic;
    if (typeof toast === "function") {
      toast(nextPinned
        ? tx("notes.topicPinnedToast", "已置顶「{title}」", { title: dispTitle })
        : tx("notes.topicUnpinnedToast", "已取消置顶「{title}」", { title: dispTitle }));
    }
    const prevChain = _topicPinChainByKey.get(canonKey) || Promise.resolve();
    const runOp = async () => {
      const curLoc = pinnedTopicsLocal.get(canonKey);
      if (!curLoc || curLoc.seq !== opSeq) return;
      try {
        const res = await api("/api/super/topics/pin", {
          body: { key: canonKey, root_id: cleanRootId, topic: cleanTopic, pinned: nextPinned },
        });
        const hasResList = !!(res && Array.isArray(res.pinned_topics));
        const lastForTopic = _topicPinSettledSeq.get(canonKey) || 0;
        const isLatestForTopic = opSeq >= lastForTopic;
        if (isLatestForTopic) _topicPinSettledSeq.set(canonKey, opSeq);
        if (hasResList) {
          serverHasPinnedTopics = true;
          markPinnedTopicsMigrated();
          if (opSeq >= _topicPinAppliedSeq) {
            _topicPinAppliedSeq = opSeq;
            sup.pinned_topics = res.pinned_topics.slice();
          } else if (isLatestForTopic) {
            // Out-of-order late response: never overwrite sup.pinned_topics with an older snapshot;
            // only reconcile this topic's committed state onto the latest server list.
            applySingleTopicPinToServerList(locRec.keys, cleanTopic, nextPinned);
          }
        } else if (isLatestForTopic) {
          if (serverHasPinnedTopics) {
            applySingleTopicPinToServerList(locRec.keys, cleanTopic, nextPinned);
          } else {
            applySingleTopicPinToCommittedFallback(locRec.keys, { key: canonKey, root_id: cleanRootId, topic: cleanTopic }, nextPinned);
          }
        }
        if (pinnedTopicsLocal.get(canonKey)?.seq === opSeq) {
          pinnedTopicsLocal.delete(canonKey);
        }
        syncPinnedTopicsFallbackFromState();
        invalidateCollieThreadsMenu();
        renderCollieThreadsMenu();
      } catch (err) {
        // Keep local optimistic + localStorage fallback smoothly if backend endpoint is not yet deployed.
        if (err && (err.status === 404 || err.status === 405 || err.status === 501)) {
          const lastForTopic = _topicPinSettledSeq.get(canonKey) || 0;
          if (opSeq >= lastForTopic) {
            _topicPinSettledSeq.set(canonKey, opSeq);
            applySingleTopicPinToCommittedFallback(locRec.keys, { key: canonKey, root_id: cleanRootId, topic: cleanTopic }, nextPinned);
          }
          if (pinnedTopicsLocal.get(canonKey)?.seq === opSeq) {
            pinnedTopicsLocal.delete(canonKey);
          }
          syncPinnedTopicsFallbackFromState();
          return;
        }
        // Roll back only this topic; preserve all other committed or in-flight topic pins.
        if (pinnedTopicsLocal.get(canonKey)?.seq === opSeq) {
          pinnedTopicsLocal.delete(canonKey);
        }
        syncPinnedTopicsFallbackFromState();
        invalidateCollieThreadsMenu();
        renderCollieThreadsMenu();
        if (typeof toast === "function" && err?.message) toast(err.message, "attn");
      }
    };
    const nextChain = prevChain.catch(() => {}).then(runOp);
    _topicPinChainByKey.set(canonKey, nextChain);
    try {
      await nextChain;
    } finally {
      if (_topicPinChainByKey.get(canonKey) === nextChain) {
        _topicPinChainByKey.delete(canonKey);
      }
    }
  }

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
        for (const btn of box.querySelectorAll(".re[data-open-thread].active, .focus-btn.active")) {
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
        for (const btn of box.querySelectorAll(`.re[data-open-thread="${escRoot}"], .focus-btn[data-open-thread="${escRoot}"]`)) {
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
      const entries = allKnownEntries();
      renderCollieThreadsMenu(threadInfo || computeReplyThreads(entries), entries);
    }
  }
  function closeCollieThreadsPop() {
    // Threads now live inside #notes-pane's in-card 话题 tab; no standalone dropdown popover exists.
  }
  let _thMenuRowsCache = { key: "", allRows: [], activeRows: [] };
  var _thPopInputSig = "";
  let _nextTopicRecentExpireAt = 0;
  function validWaitingTimerTime(raw) {
    if (typeof raw !== "string") return "";
    const s = raw.trim();
    if (!s) return "";
    const ms = Date.parse(s);
    return Number.isFinite(ms) && ms > 0 ? s : "";
  }
  function supTopicsFingerprint(topics) {
    if (!Array.isArray(topics) || !topics.length) return "0";
    let h = 2166136261;
    for (let i = 0; i < topics.length; i++) {
      const t = topics[i];
      if (!t) continue;
      h = fnvHashStr(h, t.root_id || "");
      h = fnvHashStr(h, t.latest_id || "");
      h = fnvHashStr(h, t.latest_at || "");
      h = fnvHashStr(h, t.latest_role || "");
      h = fnvHashStr(h, t.topic || "");
      h = fnvHashStr(h, t.title || "");
      h = fnvHashStr(h, t.preview || "");
      h = Math.imul(h ^ (Number(t.total_count) || 0), 16777619);
      if (Array.isArray(t.pending_ids) && t.pending_ids.length) h = fnvHashStr(h, t.pending_ids.join(","));
      if (t.pending_kind) h = fnvHashStr(h, t.pending_kind);
      if (t.router_busy) h = Math.imul(h ^ 1, 16777619);
      if (t.has_waiting_timer) h = Math.imul(h ^ 2, 16777619);
      if (t.pinned) h = Math.imul(h ^ 4, 16777619);
      const wtNext = validWaitingTimerTime(t.waiting_timer_next_run);
      if (wtNext) h = fnvHashStr(h, wtNext);
      if (Array.isArray(t.workers) && t.workers.length) h = fnvHashStr(h, t.workers.join(","));
    }
    return `${topics.length}:${h >>> 0}`;
  }
  function waitingTimersFingerprint(timers) {
    if (!Array.isArray(timers) || !timers.length) return "0";
    let h = 2166136261;
    for (let i = 0; i < timers.length; i++) {
      const t = timers[i];
      if (!t) continue;
      h = fnvHashStr(h, t.topic || "");
      h = fnvHashStr(h, validWaitingTimerTime(t.next_run));
    }
    return `${timers.length}:${h >>> 0}`;
  }
  var _nbTopicStuckRows = 0, _nbTopicPendingRows = 0, _nbTopicUnreadRows = 0, tdFocusSeq = 0;
  function findThreadPendingTarget(th, allEntries, pendIds, idxByEntry, byId, pendById) {
    const list = Array.isArray(th?.list) && th.list.length ? th.list : (th?.latest ? [th.latest] : []);
    let kind = "", id = "";
    for (let i = list.length - 1; i >= 0; i--) {
      const k = entryPendingKind(list[i], allEntries, pendIds, idxByEntry, byId, pendById);
      if (k === "opt") return { kind: "opt", id: entryKey(list[i]) };
      if (k === "check" && !kind) { kind = "check"; id = entryKey(list[i]); }
    }
    return { kind, id };
  }
  function syncNotebookPendingIndicators(unifiedTotalOverride = null, blockedCountOverride = null) {
    const total = unifiedTotalOverride === null ? unifiedPendingCount() : Math.max(0, Number(unifiedTotalOverride) || 0);
    const stuckAgents = blockedCountOverride === null
      ? (state.agents || []).filter((a) => isAgentPendingAskVisible(a) || (!a.ended && a.status === "error")).length
      : Math.max(0, Number(blockedCountOverride) || 0);
    const action = blockedCountOverride === null
      ? unifiedActionPendingCount()
      : Math.max(0, Number(blockedCountOverride) || 0) + activePending().length;
    const stuckCount = Math.max(_nbTopicStuckRows, _nbTaskStuckCount || 0, stuckAgents);
    const hasStuck = stuckCount > 0;
    const hasPending = _nbTopicPendingRows > 0 || action > 0;
    const hasAttention = hasStuck || hasPending || _nbTopicUnreadRows > 0;
    const unreadOnly = !hasStuck && !hasPending && _nbTopicUnreadRows > 0;
    const tdDot = $("#collie-threads-dot");
    const nbDot = $("#open-notes-dot");
    const nbBtn = $("#open-notes-btn");
    if (tdDot) {
      tdDot.hidden = !hasAttention;
      tdDot.classList?.toggle("is-stuck", hasStuck);
      tdDot.classList?.toggle("is-unread-only", unreadOnly);
    }
    if (nbDot) {
      nbDot.hidden = !hasAttention;
      nbDot.classList?.toggle("is-stuck", hasStuck);
      nbDot.classList?.toggle("is-unread-only", unreadOnly);
    }
    if (nbBtn) {
      nbBtn.classList.toggle("has-stuck", hasStuck);
      nbBtn.classList.toggle("has-pending", hasPending || hasStuck);
      nbBtn.classList.toggle("has-unread", _nbTopicUnreadRows > 0);
      if (total > 0) nbBtn.dataset.pendingCount = String(total);
      else delete nbBtn.dataset.pendingCount;
      const baseLabel = tx("collie.notes", "小本本");
      const nextAria = hasStuck
        ? tx("notes.btnStuckCountAria", "{label}（{n} 项卡住）", { label: baseLabel, n: stuckCount })
        : hasPending
          ? tx("notes.btnPendingCountAria", "{label}（{n} 条待拍板）", { label: baseLabel, n: Math.max(total, _nbTopicPendingRows) })
          : _nbTopicUnreadRows > 0
            ? tx("notes.btnUnreadAria", "{label}（有未读话题）", { label: baseLabel })
            : baseLabel;
      if (nbBtn.getAttribute("aria-label") !== nextAria) {
        nbBtn.setAttribute("aria-label", nextAria);
      }
    }
  }
  function renderCollieThreadsMenu(threadInfo, allEntries) {
    if (!thPopList) return;
    const TOPIC_RECENT_ACTIVE_MS = 30 * 60 * 1000;
    const entries = allEntries || allKnownEntries();
    ensureTopicReadSeeded(entries);
    const now = Date.now();
    if (_nextTopicRecentExpireAt > 0 && now > _nextTopicRecentExpireAt) {
      _thPopInputSig = "";
      _thMenuRowsCache = { key: "", allRows: [], activeRows: [] };
    }
    const pendList = activePending();
    const pendKey = `${sup.hasPending ? 1 : 0}:${pendList.map((p) => `${p.id}:${pendingKindOf(p)}`).join(",")}:${dismissedLocal.size ? [...dismissedLocal].join(",") : ""}`;
    const decayBucket = _hasAnyTopicCursorUnread ? Math.floor(now / 60000) : 0;
    const srvTopics = Array.isArray(sup.topics) ? sup.topics : [];
    const srvWaitingTimers = Array.isArray(sup.waiting_timers) ? sup.waiting_timers : [];
    const nbTasksFp = typeof notebookTasksFingerprint === "function" ? notebookTasksFingerprint() : "0";
    const pinTopicsFp = typeof pinnedTopicsFingerprint === "function" ? pinnedTopicsFingerprint() : "";
    const rowsKey = `${entriesFingerprint(entries)}|${workerStateFingerprint()}|${pendKey}|ms:${msgStatesFingerprint(sup.msg_states)}|tp:${supTopicsFingerprint(srvTopics)}|wt:${waitingTimersFingerprint(srvWaitingTimers)}|tr:${_topicReadGen}|rc:${readCursorId || ""}|db:${decayBucket}|nt:${nbTasksFp}|pt:${pinTopicsFp}`;
    const nbColdLoading = typeof isNotebookColdLoading === "function" && isNotebookColdLoading();
    const fullInputSig = `${curLang()}|${rowsKey}|${activeThreadRoot || ""}|${dayBounds()}|${nbColdLoading ? 1 : 0}`;
    if (fullInputSig === _thPopInputSig) return;
    _thPopInputSig = fullInputSig;

    let allRows, activeRows;
    if (_thMenuRowsCache.key === rowsKey) {
      allRows = _thMenuRowsCache.allRows;
      activeRows = _thMenuRowsCache.activeRows;
    } else {
      const info = threadInfo || computeReplyThreads(entries);
      const pendIds = new Set(pendList.map((p) => p.id));
      const pendById = new Map(pendList.map((p) => [p.id, p]));
      const idxByEntry = new Map();
      const byId = new Map();
      for (let i = 0; i < entries.length; i++) {
        idxByEntry.set(entries[i], i);
        if (entries[i]?.id) byId.set(entries[i].id, entries[i]);
      }
      const wCtx = makeWorkerExtractCtx(entries);
      const srvPinSet = typeof serverPinnedTopicKeySet === "function" ? serverPinnedTopicKeySet(sup.pinned_topics) : new Set();
      const waitingByTopicKey = new Map();
      const pickEarlierTime = (a, b) => {
        if (!a) return b || "";
        if (!b) return a;
        const ta = +new Date(a), tb = +new Date(b);
        if (Number.isFinite(ta) && Number.isFinite(tb)) return tb < ta ? b : a;
        return a;
      };
      for (let i = 0; i < srvWaitingTimers.length; i++) {
        const wt = srvWaitingTimers[i];
        if (!wt) continue;
        const tk = normalizeTopicKey(cleanTopicText(wt.topic));
        const nr = validWaitingTimerTime(wt.next_run);
        if (!tk || !nr) continue;
        waitingByTopicKey.set(tk, pickEarlierTime(waitingByTopicKey.get(tk), nr));
      }
      const rowTierOf = (hasBlockedWorker, pending, unread, isStub, hasActiveWorker, hasCollieBusy, hasWaitingTimer, isRecentlyActive, hasActiveTask = false, standaloneWorker = false, hasIdleTask = false) => (
        hasBlockedWorker ? 0
          : pending ? 1
            : (unread && !isStub) ? 2
              : (hasActiveWorker || hasCollieBusy || hasActiveTask) ? 3
                : hasWaitingTimer ? 4
                  : standaloneWorker ? 5
                    : hasIdleTask ? 5.5
                      : isRecentlyActive ? 6
                        : !isStub ? 7 : 8
      );
      allRows = [];
      let anyCursorUnread = false;
      for (const th of (info?.allThreads || info?.threads)?.values() || []) {
        const workers = extractThreadWorkers(th, info, entries, wCtx);
        const stuckWorkers = workers.filter(isWorkerStuckStatus);
        const activeWorkers = workers.filter((w) => isWorkerActiveStatus(w) || isWorkerStuckStatus(w));
        const pendInfo = findThreadPendingTarget(th, entries, pendIds, idxByEntry, byId, pendById);
        const pendingKind = pendInfo.kind;
        const pending = !!pendingKind;
        const hasBlockedWorker = stuckWorkers.length > 0;
        const hasActiveWorker = activeWorkers.length > 0;
        const hasCollieBusy = !!(th.list && th.list.some((m) => m?.id && isEntryCollieProcessing(m.id))) || !!(th.rootId && isEntryCollieProcessing(th.rootId));
        const waitingTimerNextRun = (th.topicKey && waitingByTopicKey.get(th.topicKey)) || "";
        const hasWaitingTimer = !!waitingTimerNextRun;
        const hasTopicLike = th.totalCount >= 2 || !!th.topic;
        const inProgress = hasActiveWorker || pending || (hasCollieBusy && hasTopicLike) || hasWaitingTimer;
        const cursorUnread = isTopicCursorUnread(th);
        if (cursorUnread) anyCursorUnread = true;
        const unread = cursorUnread && isTopicVisuallyUnread(th);
        const isPinned = isTopicRowPinned(th, null, srvPinSet);
        const isStub = th.totalCount < 3 && !inProgress;
        if (th.totalCount < 3 && !inProgress && !unread && !th.topic && !isPinned) continue;
        const latestAt = toValidTs(th.latest?.at);
        const isRecentlyActive = !isStub && latestAt > 0 && (now - latestAt) <= TOPIC_RECENT_ACTIVE_MS;
        const tier = rowTierOf(hasBlockedWorker, pending, unread, isStub, hasActiveWorker, hasCollieBusy, hasWaitingTimer, isRecentlyActive);
        const urgentTargetId = hasBlockedWorker
          ? (findWorkerMsgInThread(th, stuckWorkers.map((w) => w.name), wCtx.workerByName) || pendInfo.id || entryKey(th.latest) || th.rootId)
          : (pendInfo.id || entryKey(th.latest) || th.rootId);
        allRows.push({
          th,
          tier,
          isPinned,
          isStub,
          hasTopic: isTopicHasOwningThread(th),
          pending,
          pendingKind,
          pendingTargetId: pendInfo.id || "",
          urgentTargetId,
          unread,
          activeWorkers,
          hasActiveWorker,
          hasBlockedWorker,
          hasCollieBusy,
          hasWaitingTimer,
          waitingTimerNextRun,
          latestAt,
          isRecentlyActive,
          inProgress,
          task: null,
          tasks: [],
          hasTask: false,
          standaloneTask: false,
          standaloneWorker: false,
          pinnedFallback: false,
        });
      }
      const rowByRoot = new Map();
      const rowByTopicKey = new Map();
      const rowByNormTitle = new Map();
      const indexRow = (r) => {
        if (r.th.rootId && !rowByRoot.has(r.th.rootId)) rowByRoot.set(r.th.rootId, r);
        if (r.th.topicKey && !rowByTopicKey.has(r.th.topicKey)) rowByTopicKey.set(r.th.topicKey, r);
        const nt = normalizeTopicKey(r.th.title);
        if (nt && !rowByNormTitle.has(nt)) rowByNormTitle.set(nt, r);
      };
      for (let i = 0; i < allRows.length; i++) indexRow(allRows[i]);
      if (srvTopics.length) {
        const collectActiveTopicWorkers = (st, tk) => {
          const seen = new Set();
          const out = [];
          const checkName = (rawName) => {
            const name = typeof rawName === "string" ? rawName.trim() : "";
            if (!name || seen.has(name)) return;
            seen.add(name);
            const w = wCtx.workerByName.get(name) || null;
            const live = wCtx.liveAgentByName.get(name) || null;
            if (!w && !live) return;
            const ended = w ? !!w.ended : !live;
            if (ended) return;
            const status = resolveEffectiveWorkerStatus(w, live);
            const obj = { name, label: String(w?.label || live?.label || "").trim(), ended, status };
            if (isWorkerActiveStatus(obj) || status === "error") out.push(obj);
          };
          if (Array.isArray(st.workers)) for (const wn of st.workers) checkName(wn);
          if (tk) for (const [wn] of (wCtx.workersByTopic.get(tk) || [])) checkName(wn);
          if (st.root_id) for (const [wn] of (wCtx.workersByOriginEntry.get(st.root_id) || [])) checkName(wn);
          return out;
        };
        for (let i = 0; i < srvTopics.length; i++) {
          const st = srvTopics[i];
          if (!st || !st.root_id) continue;
          const topicStr = cleanTopicText(st.topic);
          const stTk = normalizeTopicKey(topicStr);
          let existing = (stTk && rowByTopicKey.get(stTk)) || rowByRoot.get(st.root_id) || null;
          if (!existing) {
            const mapped = (st.latest_id && info?.allMsgToRoot?.get(st.latest_id)) || info?.allMsgToRoot?.get(st.root_id) || "";
            if (mapped) existing = rowByRoot.get(mapped) || null;
          }
          let stRawKind = "", stPendingId = "";
          if (Array.isArray(st.pending_ids)) {
            for (let pi = st.pending_ids.length - 1; pi >= 0; pi--) {
              const pid = st.pending_ids[pi];
              if (!pid || !pendIds.has(pid)) continue;
              const pItem = pendById.get(pid);
              const pk = pItem ? pendingKindOf(pItem) : (st.pending_kind || "check");
              if (pk === "opt") { stRawKind = "opt"; stPendingId = pid; break; }
              if (pk === "check" && !stRawKind) { stRawKind = "check"; stPendingId = pid; }
            }
          }
          const stPendingKind = (stRawKind === "opt" || stRawKind === "check") ? stRawKind : "";
          const stActiveWorkers = collectActiveTopicWorkers(st, stTk);
          const stCollieBusy = !!st.router_busy || !!(st.root_id && isEntryCollieProcessing(st.root_id)) || !!(st.latest_id && isEntryCollieProcessing(st.latest_id));
          const stWaitingNextRun = pickEarlierTime(
            validWaitingTimerTime(st.waiting_timer_next_run),
            (stTk && waitingByTopicKey.get(stTk)) || "",
          );
          const stHasWaitingTimer = !!st.has_waiting_timer || !!stWaitingNextRun;
          if (existing) {
            existing.isPinned = isTopicRowPinned(existing.th, st, srvPinSet);
            if (stPendingKind && (!existing.pending || (stPendingKind === "opt" && existing.pendingKind !== "opt"))) {
              existing.pending = true;
              existing.pendingKind = stPendingKind;
              if (stPendingId) existing.pendingTargetId = stPendingId;
            } else if (stPendingId && !existing.pendingTargetId) {
              existing.pendingTargetId = stPendingId;
            }
            if (stActiveWorkers.length) {
              const haveW = new Set(existing.activeWorkers.map((w) => w.name));
              for (const w of stActiveWorkers) if (!haveW.has(w.name)) existing.activeWorkers.push(w);
              existing.hasActiveWorker = existing.activeWorkers.length > 0;
              existing.hasBlockedWorker = existing.activeWorkers.some(isWorkerStuckStatus);
            }
            if (stCollieBusy) existing.hasCollieBusy = true;
            if (stHasWaitingTimer) {
              existing.hasWaitingTimer = true;
              existing.waitingTimerNextRun = pickEarlierTime(existing.waitingTimerNextRun, stWaitingNextRun);
            }
            existing.inProgress = existing.hasActiveWorker || existing.pending || !!existing.hasCollieBusy || !!existing.hasWaitingTimer;
            const effTotal = Math.max(existing.th.totalCount || 0, Number(st.total_count) || 0);
            existing.hasTopic = existing.hasTopic || !!topicStr || effTotal >= 2;
            existing.isStub = effTotal < 3 && !existing.inProgress;
            const stLatestAt = toValidTs(st.latest_at);
            if (stLatestAt > (existing.latestAt || 0)) existing.latestAt = stLatestAt;
            existing.isRecentlyActive = !existing.isStub && existing.latestAt > 0 && (now - existing.latestAt) <= TOPIC_RECENT_ACTIVE_MS;
            existing.tier = rowTierOf(existing.hasBlockedWorker, existing.pending, existing.unread, existing.isStub, existing.hasActiveWorker, existing.hasCollieBusy, existing.hasWaitingTimer, existing.isRecentlyActive);
            if (existing.hasBlockedWorker) {
              const stNames = existing.activeWorkers.filter(isWorkerStuckStatus).map((w) => w.name);
              existing.urgentTargetId = findWorkerMsgInThread(existing.th, stNames, wCtx.workerByName) || existing.pendingTargetId || entryKey(existing.th.latest) || existing.th.rootId;
            } else if (existing.pendingTargetId) {
              existing.urgentTargetId = existing.pendingTargetId;
            }
            continue;
          }
          const latestEnt = { id: st.latest_id || st.root_id, role: st.latest_role || "collie", at: st.latest_at || "" };
          const totalCount = Math.max(1, Number(st.total_count) || 1);
          const title = topicStr || cleanTopicText(st.title) || tx("drawer.threadTitle", "话题线");
          const rawPrev = cleanTopicText(st.preview);
          const preview = rawPrev && !isThreadPreviewRedundant(rawPrev, title, title)
            ? `${threadWhoLabel(latestEnt)}：${rawPrev}`
            : "";
          const th = {
            rootId: st.root_id,
            root: null,
            missingRoot: null,
            list: [latestEnt],
            latest: latestEnt,
            replyCount: Number(st.reply_count) || Math.max(0, totalCount - 1),
            totalCount,
            branchCount: 0,
            hasInPlace: !!st.has_in_place,
            topic: topicStr,
            topicKey: stTk,
            title,
            fullTitle: title,
            preview,
            _fromServer: true,
          };
          const pending = !!stPendingKind;
          const hasBlockedWorker = stActiveWorkers.some(isWorkerStuckStatus);
          const hasActiveWorker = stActiveWorkers.length > 0;
          const hasCollieBusy = stCollieBusy;
          const hasWaitingTimer = stHasWaitingTimer;
          const waitingTimerNextRun = stWaitingNextRun;
          const inProgress = hasActiveWorker || pending || hasCollieBusy || hasWaitingTimer;
          const cursorUnread = isTopicCursorUnread(th);
          if (cursorUnread) anyCursorUnread = true;
          const unread = cursorUnread && isTopicVisuallyUnread(th);
          const isPinned = isTopicRowPinned(th, st, srvPinSet);
          const isStub = totalCount < 3 && !inProgress;
          if (totalCount < 3 && !inProgress && !unread && !topicStr && !isPinned) continue;
          const latestAt = toValidTs(latestEnt.at);
          const isRecentlyActive = !isStub && latestAt > 0 && (now - latestAt) <= TOPIC_RECENT_ACTIVE_MS;
          const tier = rowTierOf(hasBlockedWorker, pending, unread, isStub, hasActiveWorker, hasCollieBusy, hasWaitingTimer, isRecentlyActive);
          const row = {
            th,
            tier,
            isPinned,
            isStub,
            hasTopic: !!topicStr || totalCount >= 2,
            pending,
            pendingKind: stPendingKind,
            pendingTargetId: stPendingId,
            urgentTargetId: stPendingId || entryKey(latestEnt) || th.rootId,
            unread,
            activeWorkers: stActiveWorkers,
            hasActiveWorker,
            hasBlockedWorker,
            hasCollieBusy,
            hasWaitingTimer,
            waitingTimerNextRun,
            latestAt,
            isRecentlyActive,
            inProgress,
            task: null,
            tasks: [],
            hasTask: false,
            standaloneTask: false,
            standaloneWorker: false,
            pinnedFallback: false,
          };
          allRows.push(row);
          indexRow(row);
        }
      }
      // Fuse cross-day task cards (memory/tasks/*.md) into matching topic rows, and surface
      // unmatched tasks & unowned ad-hoc running workers alongside active topics without dropping work.
      const resolvedNbTasks = (notebookData && Array.isArray(notebookData.tasks) && notebookData.tasks.length && typeof resolveNotebookTasks === "function")
        ? resolveNotebookTasks(notebookData.tasks)
        : [];
      if (resolvedNbTasks.length) {
        const rowByWorker = new Map();
        for (let i = 0; i < allRows.length; i++) {
          const r = allRows[i];
          for (const w of r.activeWorkers || []) {
            if (w?.name && !rowByWorker.has(w.name)) rowByWorker.set(w.name, r);
          }
          if (r.th.rootId) {
            for (const [wn] of (wCtx.workersByOriginEntry.get(r.th.rootId) || [])) {
              if (wn && !rowByWorker.has(wn)) rowByWorker.set(wn, r);
            }
          }
          if (r.th.topicKey) {
            for (const [wn] of (wCtx.workersByTopic.get(r.th.topicKey) || [])) {
              if (wn && !rowByWorker.has(wn)) rowByWorker.set(wn, r);
            }
          }
        }
        const findMatchingTopicRow = (nt) => {
          if (nt.threadRootId) {
            const hit = rowByRoot.get(nt.threadRootId);
            if (hit) return hit;
          }
          for (const w of nt.workers || []) {
            if (w?.name && rowByWorker.has(w.name)) return rowByWorker.get(w.name);
          }
          if (nt.titleKey) {
            const byTk = rowByTopicKey.get(nt.titleKey) || rowByNormTitle.get(nt.titleKey);
            if (byTk) return byTk;
          }
          return null;
        };
        const taskIdentity = (nt) => {
          const id = String(nt?.tk?.id || "").trim().toLowerCase();
          const fp = String(nt?.filePath || nt?.tk?.path || "").trim().toLowerCase();
          return { id, fp };
        };
        const attachTaskToRow = (row, nt) => {
          if (!Array.isArray(row.tasks)) row.tasks = row.task ? [row.task] : [];
          const { id, fp } = taskIdentity(nt);
          const dup = row.tasks.some((ex) => {
            const exId = taskIdentity(ex);
            return (id && exId.id && id === exId.id) || (fp && exId.fp && fp === exId.fp);
          });
          if (dup) return;
          row.tasks.push(nt);
          row.task = row.tasks[0];
          row.hasTask = true;
          if (nt.state === "stuck") {
            row.hasBlockedWorker = true;
            if (nt.targetEntryId && (!row.urgentTargetId || row.urgentTargetId === row.th.rootId)) row.urgentTargetId = nt.targetEntryId;
          }
          if (nt.state === "attn" && (!row.pending || (nt.pendingKind === "opt" && row.pendingKind !== "opt"))) {
            row.pending = true;
            row.pendingKind = nt.pendingKind || "opt";
            if (nt.targetEntryId && !row.pendingTargetId) {
              row.pendingTargetId = nt.targetEntryId;
              if (!row.hasBlockedWorker) row.urgentTargetId = nt.targetEntryId;
            }
          }
          if (nt.workers?.length) {
            const haveW = new Set(row.activeWorkers.map((w) => w.name));
            for (const w of nt.workers) {
              if (w?.name && !haveW.has(w.name)) {
                haveW.add(w.name);
                row.activeWorkers.push({ name: w.name, label: w.label || "", ended: false, status: w.status || "" });
              }
              if (w?.name && !rowByWorker.has(w.name)) rowByWorker.set(w.name, row);
            }
            if (nt.runningCount > 0 || nt.stuckCount > 0) row.hasActiveWorker = true;
          }
          const anyTaskActive = row.tasks.some((t) => t.state === "active" || t.state === "stuck" || t.state === "attn" || (t.runningCount || 0) > 0);
          if (anyTaskActive) row.inProgress = true;
          row.isStub = false;
          const tkAt = toValidTs(nt.tk.updated_at);
          if (tkAt > (row.latestAt || 0)) row.latestAt = tkAt;
          row.tier = rowTierOf(row.hasBlockedWorker, row.pending, row.unread, row.isStub, row.hasActiveWorker, row.hasCollieBusy, row.hasWaitingTimer, row.isRecentlyActive, anyTaskActive, false, !anyTaskActive);
        };
        for (const nt of resolvedNbTasks) {
          if (!nt || !nt.tk) continue;
          if (!nt.adHoc) {
            const matched = findMatchingTopicRow(nt);
            if (matched) {
              attachTaskToRow(matched, nt);
            } else {
              const taskTopic = cleanTopicText(nt.tk.title) || cleanTopicText(nt.tk.id);
              const title = taskTopic || tx("notes.tabActive", "进行中");
              const tkKey = normalizeTopicKey(taskTopic);
              const pinKey = `task:${nt.tk.id || tkKey}`;
              const th = {
                rootId: nt.threadRootId || "",
                root: null,
                missingRoot: null,
                list: [],
                latest: { id: nt.targetEntryId || nt.tk.entry_id || "", at: nt.tk.updated_at || "" },
                replyCount: 0,
                totalCount: 0,
                branchCount: 0,
                hasInPlace: false,
                topic: taskTopic,
                topicKey: tkKey,
                title,
                fullTitle: title,
                preview: nt.tk.note || "",
                _pinKey: pinKey,
              };
              const isStuck = nt.state === "stuck";
              const isPending = nt.state === "attn";
              const taskActive = isStuck || isPending || nt.state === "active" || (nt.runningCount || 0) > 0;
              const isPinned = isTopicRowPinned(th, null, srvPinSet);
              const row = {
                th,
                tier: rowTierOf(isStuck, isPending, false, false, nt.runningCount > 0 || isStuck, false, false, false, taskActive, false, !taskActive),
                isPinned,
                isStub: false,
                hasTopic: !!nt.threadRootId,
                pending: isPending,
                pendingKind: isPending ? (nt.pendingKind || "opt") : "",
                pendingTargetId: nt.targetEntryId || "",
                urgentTargetId: nt.targetEntryId || nt.tk.entry_id || "",
                unread: false,
                activeWorkers: (nt.workers || []).map((w) => ({ name: w.name, label: w.label || "", ended: false, status: w.status || "" })),
                hasActiveWorker: nt.runningCount > 0 || isStuck,
                hasBlockedWorker: isStuck,
                hasCollieBusy: false,
                hasWaitingTimer: false,
                waitingTimerNextRun: "",
                latestAt: toValidTs(nt.tk.updated_at),
                isRecentlyActive: false,
                inProgress: taskActive,
                task: nt,
                tasks: [nt],
                hasTask: true,
                standaloneTask: true,
                standaloneWorker: false,
                pinnedFallback: false,
              };
              allRows.push(row);
              indexRow(row);
              for (const w of nt.workers || []) if (w?.name && !rowByWorker.has(w.name)) rowByWorker.set(w.name, row);
            }
          } else {
            // Standalone ad-hoc worker: only surface if not already owned by a topic or task row.
            const owned = findMatchingTopicRow(nt);
            if (owned) continue;
            const wName = nt.primaryWorker || nt.workers?.[0]?.name || "";
            if (!wName) continue;
            const dispTitle = cleanTopicText(nt.tk.title || nt.workers?.[0]?.displayName || wName) || wName;
            const isStuck = nt.state === "stuck";
            const adHocW = wCtx.workerByName.get(wName);
            const adHocAt = Math.max(toValidTs(nt.tk.updated_at), toValidTs(adHocW?.report_at), toValidTs(adHocW?.created_at));
            const th = {
              rootId: "",
              root: null,
              missingRoot: null,
              list: [],
              latest: { id: nt.targetEntryId || nt.tk.entry_id || "", at: nt.tk.updated_at || adHocW?.report_at || adHocW?.created_at || "" },
              replyCount: 0,
              totalCount: 0,
              branchCount: 0,
              hasInPlace: false,
              topic: "",
              topicKey: "",
              title: dispTitle,
              fullTitle: dispTitle,
              preview: nt.tk.note || "",
              _pinKey: `worker:${wName}`,
            };
            const row = {
              th,
              tier: rowTierOf(isStuck, false, false, false, false, false, false, false, false, true),
              isPinned: false,
              isStub: false,
              hasTopic: false,
              pending: false,
              pendingKind: "",
              pendingTargetId: "",
              urgentTargetId: nt.targetEntryId || nt.tk.entry_id || "",
              unread: false,
              activeWorkers: [{ name: wName, label: nt.workers?.[0]?.label || "", ended: false, status: nt.workers?.[0]?.status || (isStuck ? "blocked" : "working") }],
              hasActiveWorker: true,
              hasBlockedWorker: isStuck,
              hasCollieBusy: false,
              hasWaitingTimer: false,
              waitingTimerNextRun: "",
              latestAt: adHocAt,
              isRecentlyActive: false,
              inProgress: true,
              task: nt,
              tasks: [],
              hasTask: false,
              standaloneTask: false,
              standaloneWorker: true,
              pinnedFallback: false,
            };
            allRows.push(row);
            rowByWorker.set(wName, row);
          }
        }
      }
      // Guarantee visibility for every pinned topic even after it scrolls out of current messages & server topic summaries.
      if (typeof computeEffectivePinnedTopicsRecords === "function") {
        const coveredPinKeys = new Set();
        for (let i = 0; i < allRows.length; i++) {
          for (const k of topicCandidatePinKeys(allRows[i].th)) coveredPinKeys.add(k);
        }
        const effectivePins = computeEffectivePinnedTopicsRecords();
        for (let i = 0; i < effectivePins.length; i++) {
          const pe = effectivePins[i];
          const peKeys = extractPinnedTopicKeys(pe);
          if (!peKeys.length || peKeys.some((k) => coveredPinKeys.has(k))) continue;
          const displayTopic = cleanTopicText(extractPinnedTopicDisplay(pe));
          if (!displayTopic) continue;
          const tk = normalizeTopicKey(displayTopic);
          const th = {
            rootId: String(pe.root_id || "").trim(),
            root: null,
            missingRoot: null,
            list: [],
            latest: { id: String(pe.root_id || "").trim(), at: "" },
            replyCount: 0,
            totalCount: 0,
            branchCount: 0,
            hasInPlace: false,
            topic: displayTopic,
            topicKey: tk,
            title: displayTopic,
            fullTitle: displayTopic,
            preview: "",
            _pinKey: tk || normalizePinnedTopicKey(pe.key),
            _pinnedFallback: true,
          };
          const row = {
            th,
            tier: 7,
            isPinned: true,
            isStub: false,
            hasTopic: true,
            pending: false,
            pendingKind: "",
            pendingTargetId: "",
            urgentTargetId: th.rootId,
            unread: false,
            activeWorkers: [],
            hasActiveWorker: false,
            hasBlockedWorker: false,
            hasCollieBusy: false,
            hasWaitingTimer: false,
            waitingTimerNextRun: "",
            latestAt: 0,
            isRecentlyActive: false,
            inProgress: false,
            task: null,
            tasks: [],
            hasTask: false,
            standaloneTask: false,
            standaloneWorker: false,
            pinnedFallback: true,
          };
          allRows.push(row);
          for (const k of topicCandidatePinKeys(th)) coveredPinKeys.add(k);
        }
      }
      _hasAnyTopicCursorUnread = anyCursorUnread;
      let nextRecentExpireAt = 0;
      for (let i = 0; i < allRows.length; i++) {
        const r = allRows[i];
        if (!r.isRecentlyActive || !(r.latestAt > 0)) continue;
        const exp = r.latestAt + TOPIC_RECENT_ACTIVE_MS;
        if (nextRecentExpireAt === 0 || exp < nextRecentExpireAt) nextRecentExpireAt = exp;
      }
      _nextTopicRecentExpireAt = nextRecentExpireAt;
      allRows.sort((a, b) => {
        if (a.isPinned !== b.isPinned) return a.isPinned ? -1 : 1;
        if (a.tier !== b.tier) return a.tier - b.tier;
        if (a.isStub && b.isStub && a.unread !== b.unread) return a.unread ? -1 : 1;
        const ta = a.latestAt || (+new Date(a.th.latest?.at || 0) || 0);
        const tb = b.latestAt || (+new Date(b.th.latest?.at || 0) || 0);
        if (tb !== ta) return tb - ta;
        return String(b.th.latest?.id || "").localeCompare(String(a.th.latest?.id || ""));
      });
      activeRows = allRows.filter((r) => r.isPinned || r.inProgress || r.hasTask || r.standaloneWorker || (r.unread && !r.isStub) || r.isRecentlyActive);
      _thMenuRowsCache = { key: rowsKey, allRows, activeRows };
    }
    const thCntEl = $("#np-threads-cnt");
    if (thCntEl) thCntEl.textContent = activeRows.length > 0 ? String(activeRows.length) : "";
    const inactiveRows = allRows.filter((r) => !r.isPinned && !r.inProgress && !r.hasTask && !r.standaloneWorker && (!r.unread || r.isStub) && !r.isRecentlyActive);
    const stuckRowsCount = allRows.filter((r) => r.hasBlockedWorker).length;
    const pendingRowsCount = allRows.filter((r) => r.pending).length;
    const unreadRowsCount = allRows.filter((r) => r.unread).length;
    _nbTopicStuckRows = stuckRowsCount;
    _nbTopicPendingRows = pendingRowsCount;
    _nbTopicUnreadRows = unreadRowsCount;
    syncNotebookPendingIndicators();
    const pinnedActive = activeRows.filter((r) => r.isPinned);
    const unpinnedActive = activeRows.filter((r) => !r.isPinned);
    const shownActive = [...pinnedActive, ...unpinnedActive.slice(0, 20)];
    const shownInactive = inactiveRows.slice(0, Math.max(0, 30 - Math.min(20, shownActive.length)));
    const rowSigOf = ({ th, tier, isPinned, isStub, hasTopic, pending, pendingKind, urgentTargetId, unread, activeWorkers, hasBlockedWorker, hasCollieBusy, hasWaitingTimer, waitingTimerNextRun, latestAt, isRecentlyActive, inProgress, hasTask, standaloneTask, standaloneWorker, pinnedFallback, task, tasks }) => {
      const rowTasks = Array.isArray(tasks) && tasks.length ? tasks : (hasTask && task ? [task] : []);
      return [
        th.rootId || th._pinKey || "",
        tier,
        isPinned ? 1 : 0,
        isStub ? 1 : 0,
        hasTopic ? 1 : 0,
        th.replyCount,
        th.branchCount,
        th.latest?.id || "",
        th.latest?.at || "",
        latestAt || 0,
        th.title,
        th.preview || "",
        pending ? 1 : 0,
        pendingKind || "",
        urgentTargetId || "",
        unread ? 1 : 0,
        activeWorkers.map((w) => `${w.name}:${w.status || ""}:${w.label || ""}`).join(","),
        hasBlockedWorker ? 1 : 0,
        hasCollieBusy ? 1 : 0,
        hasWaitingTimer ? 1 : 0,
        waitingTimerNextRun || "",
        isRecentlyActive ? 1 : 0,
        inProgress ? 1 : 0,
        hasTask ? 1 : 0,
        standaloneTask ? 1 : 0,
        standaloneWorker ? 1 : 0,
        pinnedFallback ? 1 : 0,
        rowTasks.map((t) => `${t.tk?.id || ""}:${t.tk?.title || ""}:${t.progressDone}/${t.progressInProgress}/${t.progressTotal}:${t.phases?.map((p) => `${p.status}:${p.text}`).join(";") || ""}:${t.filePath || ""}`).join("|"),
      ];
    };
    // Stable DOM signature: intentionally excludes notesExpanded so CSS 0fr -> 1fr runs without DOM rebuild.
    const sig = JSON.stringify([
      curLang(),
      dayBounds(),
      activeThreadRoot || "",
      allRows.length,
      activeRows.length,
      nbColdLoading ? 1 : 0,
      shownActive.map(rowSigOf),
      shownInactive.map(rowSigOf),
    ]);
    if (sig === thPopSig) {
      syncNotebookExpanded();
      return;
    }
    const done = thPopSig && sidePaneActiveMode === "threads" && gmNotes();
    thPopSig = sig;
    if (!allRows.length) {
      _npHasExtraThreads = false;
      thPopList.innerHTML = nbColdLoading
        ? '<div class="np-skel-row" aria-hidden="true"><span class="np-skel-bar" style="--skel-w:74%"></span></div>'
        : `<div class="np-empty" role="status">${esc(tx("notes.emptyThreads", "暂无多轮话题线"))}</div>`;
      syncNotebookExpanded();
      if (done) done();
      return;
    }
    const phaseMarkSVG = (st) => {
      if (st === "done") {
        return '<svg class="np-phase-ico" viewBox="0 0 10 10" aria-hidden="true"><path d="M2.2 5.2l1.9 1.9 3.7-4"/></svg>';
      }
      return `<span class="np-phase-dot is-${st}" aria-hidden="true"></span>`;
    };
    const renderRow = (r, foldPreview) => {
      const { th, isPinned, isStub, hasTopic, pending, pendingKind, urgentTargetId, unread, activeWorkers, hasActiveWorker, hasBlockedWorker, hasCollieBusy, hasWaitingTimer, waitingTimerNextRun, inProgress, hasTask, standaloneTask, standaloneWorker, pinnedFallback, task, tasks } = r;
      const rowTasks = Array.isArray(tasks) && tasks.length ? tasks : (hasTask && task ? [task] : []);
      const primaryTask = rowTasks[0] || task || null;
      const isAct = !!th.rootId && activeThreadRoot === th.rootId, stuck = !!hasBlockedWorker;
      const waitingNextText = hasWaitingTimer && waitingTimerNextRun ? when(waitingTimerNextRun) : "";
      const waitingCueActive = !!hasWaitingTimer && !stuck && !pending && !hasCollieBusy && !hasActiveWorker;
      const dotCls = stuck ? "is-stuck" : pending ? "is-attn" : hasCollieBusy ? "is-collie-busy" : unread ? "is-unread" : hasActiveWorker ? "" : hasWaitingTimer ? "is-waiting" : inProgress ? "" : "is-idle";
      const urgentCue = notebookUrgentCue(stuck, pendingKind);
      const cue = urgentCue || (unread && !inProgress && !pending && !stuck && !hasCollieBusy
        ? { kind: "unread", label: tx("notes.unreadCue", "未读") }
        : (waitingCueActive
          ? {
              kind: "waiting",
              label: waitingNextText
                ? tx("notes.waitingAtCue", "等待 {time}", { time: waitingNextText })
                : tx("notes.waitingCue", "等待中"),
            }
          : (standaloneWorker ? { kind: "check", label: tx("notes.standaloneRunning", "在跑") } : null)));
      const srPrefix = urgentCue
        ? urgentCue.prefix
        : hasCollieBusy
          ? tx("notes.collieBusyPrefix", "Collie 处理中，")
          : unread
            ? tx("notes.unreadPrefix", "未读，")
            : waitingCueActive
              ? (waitingNextText
                ? tx("notes.waitingAtPrefix", "等待定时 {time}，", { time: waitingNextText })
                : tx("notes.waitingPrefix", "等待定时，"))
              : "";
      let aggTotal = 0, aggDone = 0, aggDoing = 0, aggRunning = 0;
      for (let ti = 0; ti < rowTasks.length; ti++) {
        const t = rowTasks[ti];
        aggTotal += t.progressTotal || 0;
        aggDone += t.progressDone || 0;
        aggDoing += t.progressInProgress || 0;
        aggRunning += t.runningCount || 0;
      }
      const hasProgress = !!(hasTask && rowTasks.length && aggTotal > 0);
      const anyRowTaskActive = rowTasks.some((t) => (t.runningCount || 0) > 0 || t.state === "active");
      const taskRingState = stuck ? "stuck" : pending ? "attn" : (hasActiveWorker || hasCollieBusy || anyRowTaskActive) ? "active" : "idle";
      const leadHtml = hasProgress
        ? `${taskRingSVG(aggDone, aggDoing, aggTotal, taskRingState, aggRunning > 0 || hasActiveWorker)}${srPrefix ? `<span class="visually-hidden">${esc(srPrefix)}</span>` : ""}`
        : standaloneWorker
          ? `<span class="th-pop-dot is-worker${stuck ? " is-stuck" : ""}" aria-hidden="true"></span>${srPrefix ? `<span class="visually-hidden">${esc(srPrefix)}</span>` : ""}`
          : `<span class="th-pop-dot${dotCls ? " " + dotCls : ""}" aria-hidden="true"></span>${srPrefix ? `<span class="visually-hidden">${esc(srPrefix)}</span>` : ""}`;
      const rowAt = toValidTs(r.latestAt) || toValidTs(th.latest?.at);
      const crossDayDate = formatSubtleDayLabel(rowAt, { hideToday: true });
      const fullDateTip = rowAt ? fullTime(rowAt) : "";
      const dateHtml = crossDayDate
        ? `<time class="th-pop-date" datetime="${esc(new Date(rowAt).toISOString())}" title="${esc(fullDateTip)}">${esc(crossDayDate)}</time>`
        : "";
      let cueHtml = "";
      if (hasTask && rowTasks.length) {
        const tailParts = [];
        if (cue) tailParts.push(`<span class="th-pop-cue is-${cue.kind}" aria-hidden="true">${esc(cue.label)}</span>`);
        if (hasProgress) {
          tailParts.push(`<span class="th-pop-cue is-stat" aria-hidden="true">${aggDone}/${aggTotal}</span>`);
        } else if (!cue && aggRunning > 1) {
          tailParts.push(`<span class="th-pop-cue is-stat" aria-hidden="true">${esc(tx("notes.runningCount", "{n} 在跑", { n: aggRunning }))}</span>`);
        }
        const concise = tailParts.slice(0, 2);
        if (dateHtml) concise.push(dateHtml);
        if (concise.length) cueHtml = `<span class="th-tail">${concise.join("")}</span>`;
      } else if (cue && dateHtml) {
        cueHtml = `<span class="th-tail"><span class="th-pop-cue is-${cue.kind}" aria-hidden="true">${esc(cue.label)}</span>${dateHtml}</span>`;
      } else if (cue) {
        cueHtml = `<span class="th-pop-cue is-${cue.kind}" aria-hidden="true">${esc(cue.label)}</span>`;
      } else if (dateHtml) {
        cueHtml = dateHtml;
      }

      // Task card accordion details (phases + Continue / Run details / Task file footer; supports 1..N tasks on one topic row)
      let taskExpHtml = "";
      let taskHasExp = false;
      let taskIsOpen = false;
      const taskId = hasTask && primaryTask?.tk?.id ? String(primaryTask.tk.id) : "";
      if (hasTask && rowTasks.length) {
        const renderSingleTaskBody = (t, idx, isMulti) => {
          const subTaskId = t?.tk?.id ? String(t.tk.id) : "";
          const phasesHtml = t.phases?.length
            ? `<ul class="np-task-phases" role="list">${t.phases.map((ph) => `<li class="np-phase is-${ph.status}" title="${esc(ph.text)}">${phaseMarkSVG(ph.status)}<span class="np-phase-txt">${esc(ph.text)}</span></li>`).join("")}</ul>`
            : "";
          const stageHtml = (!phasesHtml && t.tk?.note) ? `<div class="np-item-note np-task-stage">${esc(t.tk.note)}</div>` : "";
          const footLeft = [];
          if (idx === 0 && th.rootId) {
            const contTitle = tx("notes.taskContinueTitle", "在右侧话题抽屉继续对话");
            const focusId = urgentTargetId || entryKey(th.latest) || th.rootId;
            const urgencyAttr = stuck ? "stuck" : (pending ? "attn" : "");
            footLeft.push(`<button type="button" class="np-task-foot-btn np-task-jump" data-th-continue="${esc(th.rootId)}" data-th-focus="${esc(focusId)}" data-np-urgency="${esc(urgencyAttr)}" title="${esc(contTitle)}">${ICON_NP_CONTINUE}<span>${esc(tx("notes.taskContinue", "续聊"))}</span></button>`);
          } else if (!th.rootId && (t.targetEntryId || t.tk?.entry_id)) {
            const eid = t.targetEntryId || t.tk.entry_id;
            const tStuck = t.state === "stuck";
            const tPending = t.state === "attn";
            const jumpLabel = tStuck ? tx("notes.locateStuck", "定位") : tPending ? tx("notes.handlePending", "去处理") : tx("notes.taskContinue", "续聊");
            footLeft.push(`<button type="button" class="np-task-foot-btn np-task-jump${tStuck ? " is-stuck" : ""}" data-np-task-jump="${esc(subTaskId)}" data-np-urgency="${esc(t.state)}" data-np-thread-root="" data-np-target-entry="${esc(eid)}" data-np-entry="${esc(t.tk?.entry_id || "")}">${ICON_NP_CONTINUE}<span>${esc(jumpLabel)}</span></button>`);
          }
          const taskWorkers = t.workers?.length ? t.workers : (idx === 0 ? activeWorkers : []);
          if (taskWorkers && taskWorkers.length > 0) {
            const primaryW = taskWorkers[0];
            const wkTip = taskWorkers.map((w) => (w.label && w.label !== w.name ? `${w.label} (${w.name})` : w.name)).join(" · ");
            footLeft.push(`<button type="button" class="np-task-foot-btn${t.state === "stuck" || t.stuckCount > 0 || (idx === 0 && stuck) ? " is-stuck" : ""}" data-np-task-worker="${esc(primaryW.name)}" data-np-worker="${esc(primaryW.name)}" data-np-title="${esc(t.tk?.title || th.title)}" data-np-note="${esc(t.tk?.note || "")}" data-np-entry="${esc(t.tk?.entry_id || "")}" data-np-path="${esc(t.tk?.path || "")}" title="${esc(wkTip)}">${ICON_NP_DETAILS}<span>${esc(tx("notes.taskWorkerView", "详情"))}</span></button>`);
          }
          const footDocHtml = t.filePath
            ? `<button type="button" class="np-task-foot-btn np-task-doc" data-np-task-doc="${esc(t.filePath)}" title="${esc(t.filePath)}">${ICON_NP_FILE}<span>${esc(tx("notes.taskFile", "任务"))}</span></button>`
            : "";
          const footParts = [];
          if (footLeft.length) footParts.push(footLeft.join(""));
          if (footDocHtml) footParts.push(footDocHtml);
          const footHtml = footParts.length ? `<div class="np-task-foot">${footParts.join("")}</div>` : "";
          const bodyHtml = `${phasesHtml}${stageHtml}${footHtml}`;
          if (!isMulti) return bodyHtml;
          const subTitle = cleanTopicText(t.tk?.title) || subTaskId || (t.filePath ? String(t.filePath).split("/").pop() : "");
          const subStat = t.progressTotal > 0 ? `<span class="np-task-sub-stat" aria-hidden="true">${t.progressDone}/${t.progressTotal}</span>` : "";
          const headHtml = subTitle ? `<div class="np-task-sub-head"><span class="np-task-sub-title" title="${esc(subTitle)}">${esc(subTitle)}</span>${subStat}</div>` : "";
          if (!headHtml && !bodyHtml) return "";
          return `<div class="np-task-sub" data-np-task-item="${esc(subTaskId)}">${headHtml}${bodyHtml}</div>`;
        };
        const isMulti = rowTasks.length > 1;
        const detailInner = rowTasks.map((t, idx) => renderSingleTaskBody(t, idx, isMulti)).filter(Boolean).join("");
        taskHasExp = !!detailInner;
        taskIsOpen = taskHasExp && isTaskOpen(taskId);
        if (taskHasExp) {
          taskExpHtml = `<div class="np-task-exp" aria-hidden="${taskIsOpen ? "false" : "true"}"${taskIsOpen ? "" : " inert"}><div class="np-task-exp-inner"><div class="np-task-detail">${detailInner}</div></div></div>`;
        }
      }

      // Non-task topic live worker quick sub-row (1-click read-only worker peek)
      let workerSubHtml = "";
      if (!hasTask && !standaloneWorker && activeWorkers && activeWorkers.length > 0) {
        const pw = activeWorkers.find(isWorkerStuckStatus) || activeWorkers[0];
        if (pw?.name) {
          const wkDisp = pw.label && pw.label !== pw.name ? `${pw.name} · ${pw.label}` : pw.name;
          workerSubHtml = `<button type="button" class="th-wk-sub" data-th-worker="${esc(pw.name)}" data-np-title="${esc(th.title)}" title="${esc(tx("notes.workerRunDetailsTitle", "点击查看后台任务只读运行详情"))}"><span class="th-pop-dot is-worker${isWorkerStuckStatus(pw) ? " is-stuck" : ""}" aria-hidden="true"></span><span class="th-wk-sub-txt">${esc(wkDisp)}</span></button>`;
        }
      }

      const previewInner = (!hasTask && !standaloneWorker && th.preview) ? `<div class="th-pop-preview" title="${esc(th.preview)}">${esc(th.preview)}</div>` : "";
      const previewHtml = previewInner ? (foldPreview ? `<div class="np-fold" style="--stagger: 35ms"><div class="np-fold-inner">${previewInner}</div></div>` : previewInner) : "";

      const cleanRowTopic = cleanTopicText(th.topic);
      const cleanRowTitle = cleanTopicText(th.title);
      const canPin = !standaloneWorker && !!cleanRowTopic && !!cleanRowTitle;
      const pinKey = canPin ? normalizePinnedTopicKey(cleanRowTopic) : "";
      const pinTip = isPinned ? tx("notes.unpinTopicTitle", "取消置顶话题") : tx("notes.pinTopicTitle", "置顶此话题防沉底");
      const pinAria = isPinned ? tx("notes.unpinTopic", "取消置顶话题") : tx("notes.pinTopic", "置顶话题");
      const pinBtnHtml = canPin
        ? `<button type="button" class="th-pin-btn${isPinned ? " is-pinned" : ""}" data-th-pin="${esc(pinKey)}" data-th-pin-root="${esc(th.rootId || "")}" data-th-pin-topic="${esc(cleanRowTopic)}" data-th-pin-title="${esc(th.title)}" aria-pressed="${isPinned ? "true" : "false"}" title="${esc(pinTip)}" aria-label="${esc(pinAria)}">${isPinned ? ICON_TOPIC_PIN_FILLED : ICON_TOPIC_PIN}</button>`
        : "";
      // Alignment polish: place subtle pinned thumbtack AFTER the title so ALL topic titles align on the exact same left edge.
      const pinMarkHtml = isPinned ? `<span class="th-pin-mark" aria-hidden="true">${ICON_TOPIC_PIN_FILLED}</span>` : "";

      const cls = `th-pop-item${isAct ? " active" : ""}${stuck ? " is-stuck" : ""}${pending ? ` is-pending is-pending-${pendingKind}` : ""}${hasCollieBusy && !pending && !stuck ? " is-collie-busy" : ""}${unread && !pending && !stuck ? " is-unread" : ""}${waitingCueActive && !unread ? " is-waiting" : ""}${(isPinned || inProgress || hasTask || standaloneWorker || (unread && !isStub)) ? " is-active" : " is-inactive"}${hasTask ? " has-task" : ""}`;
      const rowAttrs = standaloneWorker && activeWorkers[0]?.name
        ? `data-th-standalone-worker="${esc(activeWorkers[0].name)}" data-np-title="${esc(th.title)}" data-np-note="${esc(primaryTask?.tk?.note || "")}" data-np-entry="${esc(primaryTask?.tk?.entry_id || "")}"`
        : (hasTask && taskHasExp)
          ? `${th.rootId ? `data-th-pick="${esc(th.rootId)}" ` : ""}data-np-task-toggle="${esc(taskId)}" data-np-task="${esc(taskId)}" aria-expanded="${taskIsOpen ? "true" : "false"}"`
          : `data-th-pick="${esc(th.rootId)}"`;
      const rowMetaAttrs = `${th.rootId ? ` data-th-latest="${esc(entryKey(th.latest))}" data-th-focus="${esc(urgentTargetId || entryKey(th.latest))}"` : ""}${hasTopic ? ' data-th-has-topic="1"' : ""}${stuck ? ' data-th-stuck="1"' : ""}${pending ? ` data-th-pending="1" data-th-pending-kind="${pendingKind}"` : ""}${hasCollieBusy ? ' data-th-collie-busy="1"' : ""}${hasWaitingTimer ? ' data-th-waiting="1"' : ""}${waitingTimerNextRun ? ` data-th-waiting-next="${esc(waitingTimerNextRun)}"` : ""}${unread ? ' data-th-unread="1"' : ""}${inProgress ? ' data-th-active="1"' : ""}${isStub ? ' data-th-stub="1"' : ""}${isPinned ? ' data-th-pinned="1"' : ""}${pinnedFallback ? ' data-th-pinned-fallback="1"' : ""}${cleanRowTopic ? ` data-th-topic="${esc(cleanRowTopic)}"` : ""}`;
      const baseRowTitleTip = (hasTask && taskHasExp)
        ? (taskIsOpen ? tx("notes.taskToggleCollapse", "{title} · 点击收起任务步骤", { title: th.title }) : tx("notes.taskToggleExpand", "{title} · 点击展开任务步骤", { title: th.title }))
        : (pinnedFallback && !th.rootId)
          ? tx("notes.pinnedFallbackTip", "{title} · 点击查找历史对话", { title: th.title })
          : (th.fullTitle || th.title);
      const rowTitleTip = crossDayDate && fullDateTip ? `${baseRowTitleTip} · ${fullDateTip}` : baseRowTitleTip;
      const cardAttr = hasTask ? ` data-np-task-card="${esc(taskId)}" data-np-has-exp="${taskHasExp ? "1" : "0"}"` : "";

      return `<div class="th-card${hasTask ? " has-task" : ""}${taskIsOpen ? " is-open" : ""}${isPinned ? " is-pinned" : ""}${standaloneTask ? " is-standalone-task" : ""}${standaloneWorker ? " is-standalone-worker" : ""}" role="listitem"${cardAttr}>
        <div class="th-row-wrap${isAct ? " is-active" : ""}${isPinned ? " is-pinned" : ""}${!canPin ? " no-pin" : ""}">
          <button type="button" class="${cls}" ${rowAttrs}${rowMetaAttrs} title="${esc(rowTitleTip)}">
            <div class="th-pop-main${cueHtml ? " has-cue" : ""}">${leadHtml}<div class="th-title-box"><div class="th-pop-title">${esc(th.title)}</div>${pinMarkHtml}</div>${cueHtml}</div>
            ${previewHtml}
          </button>
          ${pinBtnHtml}
        </div>
        ${workerSubHtml}
        ${taskExpHtml}
      </div>`;
    };
    const primaryActive = shownActive.slice(0, THREADS_COMPACT_ACTIVE);
    const extraActive = shownActive.slice(THREADS_COMPACT_ACTIVE);
    const hiddenTotal = extraActive.length + shownInactive.length;
    const moreLabel = extraActive.length > 0
      ? `+${extraActive.length}`
      : shownInactive.length > 0
        ? tx("notes.moreHistory", "+{n} 历史", { n: shownInactive.length })
        : "";
    const moreTitle = extraActive.length > 0
      ? (inactiveRows.length > 0
        ? tx("notes.moreThreadsActiveWithHistTitle", "展开查看全部 {active} 条活跃话题（另有 {hist} 条历史）", { active: activeRows.length, hist: inactiveRows.length })
        : tx("notes.moreThreadsActiveTitle", "展开查看全部 {n} 条活跃话题", { n: activeRows.length }))
      : shownInactive.length > 0
        ? tx("notes.moreThreadsAllTitle", "展开查看全部 {all} 条话题（含 {hist} 条历史）", { all: allRows.length, hist: inactiveRows.length })
        : "";
    _npHasExtraThreads = hiddenTotal > 0;
    if (npThreadsMoreEl && moreLabel) {
      npThreadsMoreEl.textContent = moreLabel;
      npThreadsMoreEl.title = moreTitle;
    }
    const activeRowsHtml = shownActive.length
      ? primaryActive.map((r) => renderRow(r, true)).join("") +
        (extraActive.length
          ? `<div class="np-fold np-fold-more" style="--stagger: 40ms"><div class="np-fold-inner"><div class="np-th-sublist">${extraActive.map((r) => renderRow(r, true)).join("")}</div></div></div>`
          : "")
      : `<div class="np-empty" role="status">${esc(tx("notes.emptyActiveThreads", "暂无活跃话题"))}</div>`;
    const histLabel = curLang() === "zh" ? "历史话题" : tx("notes.historyThreads", "历史话题");
    const inactiveSecHtml = shownInactive.length
      ? `<div class="np-fold np-fold-more np-th-inactive-fold" style="--stagger: 50ms"><div class="np-fold-inner"><div class="np-th-sec-inactive${shownActive.length === 0 ? " is-solo" : ""}${inactiveThreadsOpen ? " is-open" : ""}"><button type="button" class="np-th-subhead np-th-inactive-toggle" data-th-inactive-toggle aria-expanded="${inactiveThreadsOpen ? "true" : "false"}" aria-controls="np-th-inactive-list"><span class="np-th-inactive-label"><svg class="np-th-chev" viewBox="0 0 12 12" aria-hidden="true"><path d="M4.5 2.5L8 6l-3.5 3.5"/></svg><span class="np-sec-title" id="np-h-th-inactive">${esc(histLabel)}</span></span><span class="np-sub">${inactiveRows.length}</span></button><div class="np-th-inactive-body" id="np-th-inactive-list"${inactiveThreadsOpen ? "" : ' aria-hidden="true" inert'}><div class="np-th-inactive-body-inner"><div class="np-th-sublist">${shownInactive.map((r) => renderRow(r, false)).join("")}</div></div></div></div></div></div>`
      : "";
    thPopList.innerHTML = activeRowsHtml + inactiveSecHtml;
    syncNotebookExpanded();
    if (done) done();
  }
  function rerenderSuperKeepPos() {
    const sc = viewScroller("collie");
    if (!sc) return;
    const keep = !isCollieNearBottom(sc) ? captureCollieAnchor(sc) : null;
    renderSuper(keep ? { restore: { ...keep, atBottom: false }, once: true, noEnterAnim: true } : { noEnterAnim: true });
  }
  let _pinnedFallbackOpenSeq = 0;
  async function openPinnedFallbackTopic(rawTopic) {
    const cleanRaw = typeof extractPinnedTopicDisplay === "function" ? extractPinnedTopicDisplay(rawTopic) : rawTopic;
    const topic = cleanTopicText(cleanRaw);
    if (!topic) return;
    const mySeq = ++_pinnedFallbackOpenSeq;
    const targetKey = normalizeTopicKey(topic);
    const ret = captureNotesReturnTo();
    // 1) Check local loaded entries (including short stubs or cached windows)
    const localEntries = allKnownEntries();
    const localInfo = computeReplyThreads(localEntries);
    let localRoot = "", localFocus = "";
    for (const th of (localInfo?.allThreads || localInfo?.threads)?.values() || []) {
      const tk = th.topicKey || normalizeTopicKey(th.topic) || normalizeTopicKey(th.title);
      if (tk && tk === targetKey && th.rootId) {
        localRoot = th.rootId;
        localFocus = entryKey(th.latest) || th.rootId;
        break;
      }
    }
    if (!localRoot) {
      for (let i = localEntries.length - 1; i >= 0; i--) {
        const e = localEntries[i];
        if (!e?.id) continue;
        if (normalizeTopicKey(cleanTopicText(e.topic)) === targetKey) {
          localFocus = e.id;
          localRoot = localInfo?.allMsgToRoot?.get(e.id) || e.id;
          break;
        }
      }
    }
    if (localRoot) {
      if (superSearchOpen && typeof closeSuperSearchFn === "function") closeSuperSearchFn(false);
      DrawerShell.clearNotesOverlay();
      openThreadDrawer(localRoot, localFocus || localRoot, localFocus || localRoot, { ...(ret ? { returnTo: ret } : {}), _fromFallback: true });
      return;
    }
    // 2) Check matching notebook task file (e.g. standalone/finished task)
    const nbTasks = Array.isArray(notebookData?.tasks) ? notebookData.tasks : [];
    const matchedTask = nbTasks.find((tk) => tk && normalizeTopicKey(cleanTopicText(tk.title)) === targetKey);
    if (matchedTask) {
      const fp = matchedTask.file_path || (/^(?:~\/|\/)/.test(String(matchedTask.path || "")) ? matchedTask.path : "");
      if (fp) {
        if (superSearchOpen && typeof closeSuperSearchFn === "function") closeSuperSearchFn(false);
        openFromNotebook((r) => openFile(fp, r ? { returnTo: r } : undefined));
        return;
      }
    }
    // 3) Query backend search by topic to locate out-of-window historical entries/thread
    let searchData = null;
    try {
      const res = await authFetch(`/api/super/search?q=${encodeURIComponent(topic)}&limit=20`, {
        credentials: "same-origin",
      });
      if (mySeq !== _pinnedFallbackOpenSeq) return;
      if (res?.headers?.get) noteBuild(res.headers.get("X-Collie-Web"));
      if (res && res.status === 401) { showLogin(); return; }
      if (res && res.ok) searchData = await res.json();
    } catch {}
    if (mySeq !== _pinnedFallbackOpenSeq) return;
    const results = Array.isArray(searchData?.results) ? searchData.results : [];
    const exactHit = results.find((h) => {
      if (!h || !h.id) return false;
      const hk = normalizeTopicKey(cleanTopicText(h.topic || h.title));
      return !!hk && hk === targetKey;
    });
    if (exactHit) {
      const hitId = String(exactHit.target_id || exactHit.id || "").trim();
      if (hitId) {
        await fetchThreadWindowIntoCache(hitId);
        if (mySeq !== _pinnedFallbackOpenSeq) return;
        const curEntries = allKnownEntries();
        const curInfo = computeReplyThreads(curEntries);
        let resolvedRoot = curInfo?.allMsgToRoot?.get(hitId) || "";
        if (!resolvedRoot) {
          for (const th of (curInfo?.allThreads || curInfo?.threads)?.values() || []) {
            const tk = th.topicKey || normalizeTopicKey(th.topic) || normalizeTopicKey(th.title);
            if (tk && tk === targetKey && th.rootId) { resolvedRoot = th.rootId; break; }
          }
        }
        if (superSearchOpen && typeof closeSuperSearchFn === "function") closeSuperSearchFn(false);
        if (resolvedRoot && resolveThread(curInfo, resolvedRoot, hitId)) {
          DrawerShell.clearNotesOverlay();
          openThreadDrawer(resolvedRoot, hitId, hitId, { ...(ret ? { returnTo: ret } : {}), _loaded: true, _fromFallback: true });
          return;
        }
        DrawerShell.clearNotesOverlay({ sync: true });
        clearDrawerReturnStack({ syncHistory: false });
        jumpToEntry(hitId, { sourceId: exactHit.id, targetId: exactHit.target_id || "" });
        return;
      }
    }
    // 4) No exact historical conversation found: close any already-open search
    //    overlay (never auto-open global search) and give clear restrained feedback.
    if (superSearchOpen && typeof closeSuperSearchFn === "function") closeSuperSearchFn(false);
    if (typeof toast === "function") {
      toast(tx("notes.pinnedTopicNotFound", "未找到「{topic}」的历史对话，可点击图钉取消置顶", { topic }), "attn");
    }
  }
  thPopList?.addEventListener("click", (e) => {
    const pinBtn = e.target.closest("[data-th-pin]");
    if (pinBtn) {
      e.preventDefault();
      e.stopPropagation();
      toggleTopicPin(pinBtn.dataset.thPin, pinBtn.dataset.thPinRoot || "", pinBtn.dataset.thPinTopic || "", pinBtn.dataset.thPinTitle || "");
      return;
    }
    const toggleBtn = e.target.closest("[data-th-inactive-toggle]");
    if (toggleBtn) {
      e.preventDefault();
      e.stopPropagation();
      const willOpen = !inactiveThreadsOpen;
      const sec = toggleBtn.closest?.(".np-th-sec-inactive");
      const mutate = () => {
        inactiveThreadsOpen = willOpen;
        if (sec) sec.classList?.toggle("is-open", inactiveThreadsOpen);
        toggleBtn.setAttribute?.("aria-expanded", inactiveThreadsOpen ? "true" : "false");
        const body = sec?.querySelector?.(".np-th-inactive-body");
        if (body) {
          if ("inert" in body) body.inert = !inactiveThreadsOpen;
          body.setAttribute?.("aria-hidden", inactiveThreadsOpen ? "false" : "true");
        }
      };
      if (typeof runNotebookMorph === "function") {
        const inner = sec?.querySelector?.(".np-th-inactive-body-inner") || null;
        runNotebookMorph(mutate, {
          isCollapse: !willOpen,
          skipRowFlip: true,
          targetEl: sec,
          collapseHold: !willOpen ? sec : null,
          fadeOutEl: !willOpen ? inner : null,
          revealEl: willOpen ? inner : null,
          revealCls: "is-np-reveal",
        });
      } else mutate();
      return;
    }
    const contBtn = e.target.closest("[data-th-continue]");
    if (contBtn) {
      e.preventDefault();
      e.stopPropagation();
      const rootId = contBtn.dataset.thContinue || "";
      const focusId = contBtn.dataset.thFocus || rootId;
      const urgentTone = contBtn.dataset.npUrgency || "";
      if (rootId) {
        const ret = captureNotesReturnTo();
        DrawerShell.clearNotesOverlay();
        openThreadDrawer(rootId, focusId, focusId, { ...(ret ? { returnTo: ret } : {}), ...(urgentTone ? { urgentTone } : {}) });
      }
      return;
    }
    const wkSubBtn = e.target.closest("[data-th-worker], [data-th-standalone-worker]");
    if (wkSubBtn) {
      e.preventDefault();
      e.stopPropagation();
      const worker = wkSubBtn.dataset.thWorker || wkSubBtn.dataset.thStandaloneWorker || "";
      if (worker) {
        const { npTitle: taskTitle = "", npNote: taskNote = "", npEntry: entryId = "" } = wkSubBtn.dataset;
        openFromNotebook((ret) => openWorkerDrawer({ worker, title: taskTitle, note: taskNote, entryId, ...(ret ? { returnTo: ret } : {}) }));
      }
      return;
    }
    if (e.target.closest("[data-np-task-worker], [data-np-task-doc], [data-np-task-jump]")) return;
    const taskToggleBtn = e.target.closest("[data-np-task-toggle]");
    if (taskToggleBtn) {
      e.preventDefault();
      e.stopPropagation();
      toggleNotebookTaskExpand(taskToggleBtn.dataset.npTaskToggle || taskToggleBtn.dataset.npTask || "");
      return;
    }
    const item = e.target.closest("[data-th-pick]");
    if (!item) return;
    e.stopPropagation();
    const rootId = item.dataset.thPick;
    const rawRowTopic = item.dataset.thTopic || "";
    const rowTopic = cleanTopicText(typeof extractPinnedTopicDisplay === "function" ? extractPinnedTopicDisplay(rawRowTopic) : rawRowTopic);
    if (!rootId) {
      const rawFallback = rawRowTopic || item.querySelector?.(".th-pop-title")?.textContent || "";
      const fallbackTopic = rowTopic || cleanTopicText(typeof extractPinnedTopicDisplay === "function" ? extractPinnedTopicDisplay(rawFallback) : rawFallback);
      if (fallbackTopic) openPinnedFallbackTopic(fallbackTopic);
      return;
    }
    const focusId = item.dataset.thFocus || item.dataset.thLatest || rootId || "";
    const urgentTone = item.dataset.thStuck === "1" ? "stuck" : (item.dataset.thPending === "1" ? "attn" : "");
    const hasTopic = item.dataset.thHasTopic === "1";
    if (urgentTone && !hasTopic && focusId) {
      DrawerShell.clearNotesOverlay({ sync: true });
      clearDrawerReturnStack({ syncHistory: false });
      jumpToNotebookEntry(focusId, urgentTone);
      return;
    }
    const ret = captureNotesReturnTo();
    DrawerShell.clearNotesOverlay();
    openThreadDrawer(rootId, focusId, focusId, { ...(ret ? { returnTo: ret } : {}), ...(urgentTone ? { urgentTone } : {}), ...(rowTopic ? { fallbackTopic: rowTopic } : {}) });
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
  const threadDragMax = () => drawerDragMaxW();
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
    const midW = (_drawerGlideState?.drawerEl === tdDrawer && _drawerGlideState?.curW > 0) ? _drawerGlideState.curW : 0;
    finishDrawerGlide(true);
    const prevW = midW || _lastThreadW || _lastDrawerW || drawerDefaultW();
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
    if (!glided && _parkedSuperRows.length) scheduleUnparkSuperRows(viewScroller("collie"));
    if (lockSnap && view === "collie") beginCollieLayoutLock(lockSnap, { trackTransition: false, duration: 300, skipInitialApply: glided });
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
    const entries = allEntries || allKnownEntries();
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
      const past = !pane ? ((w ? archiveForWorker(w) : workerHist(name, 0)) || (!w?.session ? histByName.get(name)?.[0]?.h : null) || null) : null;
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
  function compareWorkerThreadCand(a, b) {
    if (a.topicMatch !== b.topicMatch) return a.topicMatch ? -1 : 1;
    if (a.lastMentionAt !== b.lastMentionAt) return b.lastMentionAt - a.lastMentionAt;
    if (a.structured !== b.structured) return a.structured ? -1 : 1;
    const aMulti = (a.totalCount || 0) >= 3, bMulti = (b.totalCount || 0) >= 3;
    if (aMulti !== bMulti) return aMulti ? -1 : 1;
    if (a.latestAt !== b.latestAt) return b.latestAt - a.latestAt;
    return String(a.rootId || "").localeCompare(String(b.rootId || ""));
  }
  function computeWorkerThreadMap(threadInfo = null, allEntries = null) {
    const entries = allEntries || allKnownEntries();
    const srvTopics = Array.isArray(sup?.topics) ? sup.topics : [];
    if (!entries.length && !srvTopics.length) return new Map();
    const topicsSig = srvTopics.length ? srvTopics.map((t) => `${t?.root_id || ""}:${t?.total_count || 0}:${t?.latest_id || ""}`).join(",") : "";
    const cacheKey = `${entriesFingerprint(entries)}|${workerStateFingerprint()}|${topicsSig}`;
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
    const byWorker = new Map(); // workerName -> Map<rootId, cand>
    const addCand = (workerName, cand) => {
      if (!workerName || !cand?.rootId) return;
      let m = byWorker.get(workerName);
      if (!m) { m = new Map(); byWorker.set(workerName, m); }
      const prev = m.get(cand.rootId);
      if (!prev || compareWorkerThreadCand(cand, prev) < 0) m.set(cand.rootId, cand);
    };
    const seenTopicKeysByWorker = new Map();
    const noteTopicKey = (workerName, tk) => {
      if (!workerName || !tk) return;
      let s = seenTopicKeysByWorker.get(workerName);
      if (!s) { s = new Set(); seenTopicKeysByWorker.set(workerName, s); }
      s.add(tk);
    };
    for (const th of (info.allThreads || info.threads).values()) {
      const workers = extractThreadWorkers(th, info, entries, wCtx);
      if (!workers.length) continue;
      const latestAt = +new Date(th.latest?.at || 0) || 0;
      const focusId = entryKey(th.latest) || th.rootId;
      const thTopicKey = th.topicKey || normalizeTopicKey(th.topic);
      for (const w of workers) {
        const wRec = wCtx.workerByName.get(w.name);
        const wTopicKey = normalizeTopicKey(wRec?.topic);
        const topicMatch = !!(wTopicKey && thTopicKey === wTopicKey);
        addCand(w.name, {
          rootId: th.rootId,
          focusId,
          title: th.title || cleanTopicText(th.topic) || "",
          topic: th.topic || "",
          list: th.list,
          lastMentionAt: w.lastMentionAt || latestAt,
          structured: !!w.structured,
          topicMatch,
          totalCount: th.totalCount,
          latestAt,
        });
        if (thTopicKey) noteTopicKey(w.name, thTopicKey);
      }
    }
    // Also fold in server-indexed older topics outside the loaded entry window.
    for (let i = 0; i < srvTopics.length; i++) {
      const st = srvTopics[i];
      if (!st || !st.root_id) continue;
      const topicStr = cleanTopicText(st.topic);
      const totalCount = Math.max(1, Number(st.total_count) || 1);
      if (!topicStr && totalCount < 2) continue;
      const stTk = normalizeTopicKey(topicStr);
      const mappedRoot = (st.latest_id && info?.allMsgToRoot?.get(st.latest_id)) || info?.allMsgToRoot?.get(st.root_id) || "";
      const rootId = mappedRoot || st.root_id;
      const latestAt = +new Date(st.latest_at || 0) || 0;
      const title = topicStr || cleanTopicText(st.title) || tx("drawer.threadTitle", "话题线");
      const names = new Set();
      if (Array.isArray(st.workers)) for (const wn of st.workers) if (wn && wn !== ROUTER) names.add(wn);
      if (stTk) for (const [wn] of (wCtx.workersByTopic.get(stTk) || [])) names.add(wn);
      if (st.root_id) for (const [wn] of (wCtx.workersByOriginEntry.get(st.root_id) || [])) names.add(wn);
      for (const wn of names) {
        if (!wCtx.workerByName.has(wn) && !wCtx.liveAgentByName.has(wn)) continue;
        if (byWorker.get(wn)?.has(rootId)) continue;
        if (stTk && seenTopicKeysByWorker.get(wn)?.has(stTk)) continue;
        const wRec = wCtx.workerByName.get(wn);
        const wTopicKey = normalizeTopicKey(wRec?.topic);
        const topicMatch = !!(wTopicKey && stTk === wTopicKey);
        addCand(wn, {
          rootId,
          focusId: st.latest_id || rootId,
          title,
          topic: topicStr,
          list: [],
          lastMentionAt: latestAt,
          structured: true,
          topicMatch,
          totalCount,
          latestAt,
        });
        if (stTk) noteTopicKey(wn, stTk);
      }
    }
    for (const [wName, candByRoot] of byWorker.entries()) {
      const threads = [...candByRoot.values()].sort(compareWorkerThreadCand);
      if (threads.length) out.set(wName, { ...threads[0], threads });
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
      const wRec = getWorkerLookup().byName.get(w.name);
      const liveA = w.pane ? find(w.pane) : null;
      const badge = renderEngineModelBadge({ kind: wRec?.kind || w.kind, run: resolveWorkerRunTuple(liveA, wRec, null), machine: liveA?.machine ?? wRec?.machine ?? "" });
      const metaTip = [w.name, badge.tip || engineDisplayName(w.kind), stLabel].filter(Boolean).join(" · ");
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
    const excerptTarget = drawerReplyExcerpt
      ? ((drawerReplyTarget && byId.get(drawerReplyTarget)) || latest)
      : null;
    if (excerptTarget && drawerReplyExcerpt) {
      const snip = formatExcerptQuotes(threadSnippet(drawerReplyExcerpt, 24));
      tdTargetText.innerHTML = tx("drawer.threadExcerptQuote", "引用 <b>{who}</b> · {snip}", {
        who: esc(threadWhoLabel(excerptTarget)),
        snip: esc(snip),
      });
      tdTargetReset.textContent = tx("drawer.threadExcerptReset", "取消引用");
      tdTargetReset.hidden = false;
      return;
    }
    const explicit = drawerReplyTarget && drawerReplyTarget !== entryKey(latest) && byId.has(drawerReplyTarget)
      ? byId.get(drawerReplyTarget)
      : null;
    tdTargetReset.textContent = tx("drawer.threadTargetReset", "回到最新");
    if (explicit) {
      const at = +new Date(explicit.at) || 0;
      tdTargetText.innerHTML = tx("drawer.threadFork", "分叉回复 <b>{at}{who}</b> · {snip}", { at: esc(at ? sepTime(at) + " " : ""), who: esc(threadWhoLabel(explicit)), snip: esc(threadSnippet(threadCleanText(explicit), 18)) });
      tdTargetReset.hidden = false;
    } else {
      drawerReplyTarget = null;
      drawerReplyExcerpt = "";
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
    const urgentTone = opts.urgentTone || "";
    const applyPulse = (el) => {
      if (!el || !el.isConnected) return;
      clearTimeout(tdFocusTimer);
      const wasAlreadyFocused = el.classList.contains("is-focused");
      tdListEl.querySelectorAll(".td-node.is-focused").forEach((n) => n.classList.remove("is-focused", "is-focus-attn", "is-focus-stuck"));
      if (wasAlreadyFocused) void el.offsetWidth;
      el.classList.add("is-focused");
      if (urgentTone === "stuck") el.classList.add("is-focus-stuck");
      else if (urgentTone === "attn") el.classList.add("is-focus-attn");
      tdFocusTimer = setTimeout(() => el.classList.remove("is-focused", "is-focus-attn", "is-focus-stuck"), urgentTone ? 1400 : 1150);
    };
    if (tdBodyEl && !opts.skipScroll) {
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
        const seq = ++tdFocusSeq;
        const p = smartScrollCollie(tdBodyEl, want, { markMs: 220 });
        if (opts.scrollOnly) return;
        if (p && typeof p.then === "function") {
          p.then((res) => {
            if (seq !== tdFocusSeq || res === "canceled") return;
            applyPulse(tdListEl.querySelector(`.td-node[data-td-id="${CSS.escape(msgId)}"]`) || node);
          });
          return;
        }
      }
    }
    if (opts.scrollOnly) return;
    applyPulse(node);
  }
  async function fetchThreadWindowIntoCache(targetId) {
    if (!targetId || entryIdNum(targetId) <= 0) return { added: false, entries: [] };
    try {
      const revision = sup.chat_revision;
      const r = await api(`/api/super/earlier?anchor=${encodeURIComponent(targetId)}&win=${ANCHOR_WIN_HALF}`);
      if (revision !== sup.chat_revision) return { added: false, entries: [] };
      const batch = r.entries || [];
      if (!batch.length) return { added: false, entries: [] };
      const added = mergeTdEntries(batch);
      return { added, entries: batch };
    } catch (e) {
      toast(e.message, "attn");
      return { added: false, entries: [] };
    }
  }
  async function ensureThreadRootLoaded(rootId, manual = false) {
    if (!rootId || tdLoadingRoot || (!canLoadOlder() && !sup.earlier && !anchorWin)) return;
    if (!manual && tdRootFetchTried.has(rootId)) return;
    tdRootFetchTried.add(rootId);
    tdLoadingRoot = true;
    syncThreadDrawer();
    try {
      let guards = 0;
      const triedIds = new Set();
      while (activeThreadRoot && guards++ < 6) {
        const info = computeReplyThreads(allKnownEntries());
        const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
        if (!th || !th.missingRoot) break;
        const targetId = th.missingRoot.id;
        if (!targetId || triedIds.has(targetId)) break;
        triedIds.add(targetId);
        const res = await fetchThreadWindowIntoCache(targetId);
        if (!res.added) break;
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
    const contentEl = el.querySelector?.(".td-content");
    if (contentEl && item.msgState !== undefined) {
      const actsRef = top.querySelector?.(".td-node-acts") || null;
      const curTopPaw = top.querySelector?.(":scope > .silent-ack-slot");
      patchUserLeftPawSlotInPlace(top, curTopPaw, item.msgState, actsRef, { variant: "drawer" });
      const curBar = contentEl.querySelector?.(":scope > .mine-state-bar");
      patchUserBelowStateBarInPlace(contentEl, curBar, item.msgState, null);
      el.classList?.toggle?.("has-silent-ack", item.msgState?.kind === "silent_ack");
      const tdHasReact = !!(item.msgState && (item.msgState.kind === "reaction" || (item.msgState.kind === "silent_ack" && Array.isArray(item.msgState.reactions) && item.msgState.reactions.some((r) => !r.implicitSilentAck))));
      el.classList?.toggle?.("has-reaction", tdHasReact);
      el.classList?.toggle?.("has-msg-state", !!item.msgState && item.msgState.kind !== "silent_ack" && item.msgState.kind !== "reaction");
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
    const workersChanged = it.workersSig !== undefined && el._tdWorkersSig !== it.workersSig;
    if (workersChanged) {
      const beforeOptsEl = textEl.querySelector?.(":scope > .decision-wrap, :scope > .reply-opts, :scope > .reply-receipt, :scope > .reply-receipt-wrap") || null;
      patchMsgWorkersInPlace(textEl, it.attachedWorkers, beforeOptsEl);
      el._tdWorkersSig = it.workersSig;
    }
    const optsChanged = it.optsSig !== undefined
      ? el._tdOptsSig !== it.optsSig
      : (it.optsHtml !== undefined && el._tdOptsHtml !== it.optsHtml);
    if (optsChanged) {
      const nextOptsHtml = typeof it.renderOpts === "function" ? it.renderOpts() : it.optsHtml;
      const oldOpts = textEl.querySelector?.(":scope > .decision-wrap, :scope > .reply-opts, :scope > .reply-receipt, :scope > .reply-receipt-wrap")
        || textEl.querySelector?.(".decision-wrap, .reply-opts, .reply-receipt, .reply-receipt-wrap");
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
    const topEl = el.querySelector?.(".td-node-top");
    if (topEl && it.groundingSig !== undefined) {
      const oldGrBtn = topEl.querySelector?.(":scope > .td-grounding-btn");
      const wantGrSig = it.groundingSig || "";
      if (!wantGrSig) {
        if (oldGrBtn && oldGrBtn.parentNode === topEl) topEl.removeChild(oldGrBtn);
      } else if (!oldGrBtn || oldGrBtn.parentNode !== topEl || (oldGrBtn.dataset?.groundingSig || "") !== wantGrSig) {
        if (oldGrBtn && oldGrBtn.parentNode === topEl
          && (oldGrBtn.dataset?.groundingVerify || "") === (it.entryId || "")
          && it.groundingEntry && typeof applyGroundingHintBtnState === "function"
          && applyGroundingHintBtnState(oldGrBtn, it.groundingEntry)) {
          // Updated in-place to preserve keyboard focus and CSS transitions.
        } else {
          const grHtml = it.groundingEntry && typeof renderGroundingHintBtnHtml === "function" ? renderGroundingHintBtnHtml(it.groundingEntry, "drawer") : "";
          const nextGr = grHtml ? parseSuperNode(grHtml) : null;
          if (nextGr) {
            if (oldGrBtn && oldGrBtn.parentNode === topEl) topEl.replaceChild(nextGr, oldGrBtn);
            else {
              const actsRef = topEl.querySelector?.(".td-node-acts") || null;
              topEl.insertBefore(nextGr, actsRef);
            }
          } else if (oldGrBtn && oldGrBtn.parentNode === topEl) {
            topEl.removeChild(oldGrBtn);
          }
        }
      }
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
        return { mutated: true, added: 0, updated: 0, removed: 0, reused: 0, fullRebuild: true, changedNodes: null };
      }
      const frag = document.createDocumentFragment();
      let parsed = null;
      if (items.length > 16) {
        _superPatchTpl.innerHTML = items.map((it) => it.render()).join("");
        const kids = [..._superPatchTpl.content.children];
        if (kids.length === items.length) parsed = kids;
        else _superPatchTpl.innerHTML = "";
      }
      for (let i = 0; i < items.length; i++) {
        const it = items[i], el = parsed ? parsed[i] : parseSuperNode(it.render());
        if (!el) continue;
        el._tdKey = it.key;
        el._tdSig = it.sig;
        if (it.msgSig !== undefined) el._tdMsgSig = it.msgSig;
        if (it.workersSig !== undefined) el._tdWorkersSig = it.workersSig;
        if (it.optsHtml !== undefined) el._tdOptsHtml = it.optsHtml;
        if (it.optsSig !== undefined) el._tdOptsSig = it.optsSig;
        nodeMap.set(it.key, el);
        frag.appendChild(el);
      }
      while (box.firstChild) box.removeChild(box.firstChild);
      box.appendChild(frag);
      stats.fullRebuilds++;
      stats.lastAdded = items.length;
      stats.lastUpdated = stats.lastRemoved = stats.lastReused = 0;
      stats.lastMs = performance.now() - t0;
      return { mutated: true, added: items.length, updated: 0, removed: 0, reused: 0, fullRebuild: true, changedNodes: null };
    }

    let added = 0, updated = 0, removed = 0, reused = 0, moved = 0;
    const changedNodes = [];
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
        disposeHtmlCardsIn(el);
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
        if (it.workersSig !== undefined) el._tdWorkersSig = it.workersSig;
        if (it.optsHtml !== undefined) el._tdOptsHtml = it.optsHtml;
        if (it.optsSig !== undefined) el._tdOptsSig = it.optsSig;
        nodeMap.set(it.key, el);
        if (!pendingFrag) pendingFrag = document.createDocumentFragment();
        pendingFrag.appendChild(el);
        changedNodes.push(el);
        added++;
        continue;
      }
      flushFrag();
      if (el._tdSig !== it.sig) {
        if (it.canPromoteInPlace && el._tdMsgSig && el._tdMsgSig === it.msgSig && promoteThreadDrawerNodeInPlace(el, it)) {
          changedNodes.push(el);
          updated++;
          reused++;
        } else if (it.canPatchClapInPlace && el._tdMsgSig && el._tdMsgSig === it.msgSig && updateTdClapInPlace(el, it)) {
          updated++;
          reused++;
        } else if (it.canPatchCollieInPlace && el._tdMsgSig && el._tdMsgSig === it.msgSig && patchThreadDrawerCollieInPlace(el, it)) {
          changedNodes.push(el);
          updated++;
          reused++;
        } else {
          const fresh = parseSuperNode(it.render());
          if (fresh) {
            fresh._tdKey = it.key;
            fresh._tdSig = it.sig;
            if (it.msgSig !== undefined) fresh._tdMsgSig = it.msgSig;
            if (it.workersSig !== undefined) fresh._tdWorkersSig = it.workersSig;
            if (it.optsHtml !== undefined) fresh._tdOptsHtml = it.optsHtml;
            if (it.optsSig !== undefined) fresh._tdOptsSig = it.optsSig;
            carryRichVisualState(el, fresh);
            disposeHtmlCardsIn(el);
            const wasCursor = el === cursor;
            if (el.parentNode === box) box.replaceChild(fresh, el);
            el = fresh;
            nodeMap.set(it.key, el);
            if (wasCursor) cursor = el;
            changedNodes.push(el);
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
    return { mutated: added + updated + removed + moved > 0, added, updated, removed, reused, fullRebuild: false, changedNodes };
  }

  function renderThreadDrawer(opts = {}) {
    if (!tdDrawer || !tdListEl) return;
    const allEntries = opts.allEntries || allKnownEntries();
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
    const sliceEnd = opts.sliceEnd != null
      ? Math.max(sliceStart, Math.min(th.list.length, Number(opts.sliceEnd)))
      : th.list.length;
    const renderedCount = sliceEnd - sliceStart;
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

    const pendListNow = activePending();
    const pendIds = new Set(pendListNow.map((p) => p.id));
    const idxByKey = new Map();
    for (let i = 0; i < allEntries.length; i++) {
      const ek = entryKey(allEntries[i]);
      if (ek) idxByKey.set(ek, i);
    }
    const curDayStamp = dayBounds();
    const tdSlice = th.list.slice(sliceStart, sliceEnd);
    const tdMsgCtx = computeMsgStateContext(tdSlice, { inDrawer: true, atBottom: false });
    const tdWorkerByNameMap = getWorkerLookup().byName;
    const tdAttachedSpawns = computeSuperAttachedSpawns(allEntries, info, tdWorkerByNameMap);
    const tdWorkersByMsgKey = new Map();
    const tdWorkersSigByMsgKey = new Map();
    for (let i = 0; i < tdSlice.length; i++) {
      const m = tdSlice[i];
      if (!m || m.role !== "collie") continue;
      const mk = entryKey(m);
      if (!mk) continue;
      const list = resolveAttachedWorkerInfos(tdAttachedSpawns.byCollieKey.get(mk), tdWorkerByNameMap);
      if (list.length) {
        tdWorkersByMsgKey.set(mk, list);
        tdWorkersSigByMsgKey.set(mk, list.map((w) => w.sig).join("\x1f"));
      }
    }
    const sig = JSON.stringify([
      th.rootId,
      sliceStart,
      sliceEnd,
      curDayStamp,
      curLang(),
      tdMsgCtx.sig,
      th.missingRoot?.id || "",
      tdLoadingRoot ? 1 : 0,
      canLoadOlder() ? 1 : 0,
      tdSlice.map((m) => {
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
        const tdMsSig = msgStateSlotSig(resolveEntryMicroState(m, tdMsgCtx));
        const tdWkSig = m.role === "collie" ? (tdWorkersSigByMsgKey.get(k) || "") : "";
        const tdGrSig = m.role === "collie" ? entryGroundingSig(m) : "";
        return [k, m.id || "", m.role, m.text, m.source_label || "", m.source_url || "", m.source_handoff ? 1 : 0, m.no_copy_open ? 1 : 0, m.approval_action || "", coTarget ? `${coTarget.url}:${coTarget.handoff ? 1 : 0}:${coUsed ? 1 : 0}:${hasCoCheck ? 1 : 0}` : "", m.re?.entry || "", m.re?.excerpt ? `1:${m.re?.text || ""}` : "", m.at || "", hasPendingOpts ? 1 : 0, picked ? `${picked.sending ? 1 : 0}:${picked.state || "picked"}:${picked.text}` : "", srvPick, m.id && m.id === openInlineDecisionId ? 1 : 0, filesSig, m.role === "collie" && m.id ? effectiveClaps(m.id, m) : 0, tdMsSig, tdWkSig, tdGrSig];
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
      for (let i = sliceStart; i < sliceEnd; i++) {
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
        const hasExcerptQuote = !!(m.re && m.re.excerpt && m.re.text);
        const hasRootQuote = !!(isRoot || isWorkerReport || hasExcerptQuote) && !!(m.re && m.re.text);
        const entryIdx = idxByKey.get(k) ?? -1;
        const hasOpts = Array.isArray(m.options) && m.options.some((o) => typeof o === "string" && o.trim());
        const hasPendingOpts = m.role === "collie" && !!m.id && (hasOpts || !!m.check) && entryIdx >= 0 && entryPendingNow(allEntries, entryIdx, m.id, pendIds, hasOpts);
        const picked = m.id ? pickedReplyOpts.get(m.id) : null;
        const pickedSig = picked ? `${picked.sending ? 1 : 0}:${picked.state || "picked"}:${picked.text}` : "";
        const srvPickSig = m.pick ? `${m.pick.state || ""}:${m.pick.text || ""}` : "";
        const filesSig = Array.isArray(m.files) && m.files.length ? m.files.join(",") : "";
        const branchSig = isBranch && parent ? `${entryKey(parent)}|${parent.at || ""}|${threadWhoLabel(parent)}|${parent.text || ""}` : "";
        const rootQuoteSig = hasRootQuote ? `${m.re.excerpt ? 1 : 0}|${m.re.entry || ""}|${m.re.who || ""}|${m.re.text}` : "";
        const copyOpenTarget = m.role === "collie" ? resolveCopyOpenTarget(m, info.byId) : null;
        const copyOpenUsed = !!(copyOpenTarget && isCopyOpenUsed(m.id));
        const hasCoCheck = !!(copyOpenTarget && isPureCheckEntry(m));
        const copyOpenBaseSig = copyOpenTarget ? `${copyOpenTarget.url}|${copyOpenTarget.handoff ? 1 : 0}|${copyOpenTarget.label || ""}|${hasCoCheck ? 1 : 0}` : "";
        const avatarSig = m.role === "collie" ? `av:${identityProfile.rev}:${peerAvatarVersion}` : "";
        const msgSig = [
          m.role, who, m.text || "", m.source_label || "", m.source_url || "", m.source_handoff ? 1 : 0, copyOpenBaseSig, isRoot ? 1 : 0, isBranch ? 1 : 0,
          branchSig, rootQuoteSig, filesSig, avatarSig,
        ].join("\x1f");
        const tdOptsArg = hasCoCheck ? { inDrawer: true, copyOpenTarget, msgCtx: tdMsgCtx } : { inDrawer: true, msgCtx: tdMsgCtx };
        const optsSig = entryIdx >= 0 ? replyOptsSig(m, entryIdx, allEntries, pendIds, tdOptsArg) : "";
        const renderOpts = () => (entryIdx >= 0 ? replyOptsMarkup(m, entryIdx, allEntries, pendIds, tdOptsArg) : "");
        const attachedWorkers = m.role === "collie" ? (tdWorkersByMsgKey.get(k) || []) : [];
        const workersSig = m.role === "collie" ? (tdWorkersSigByMsgKey.get(k) || "") : "";
        const tdUserMs = m.role === "user" ? resolveEntryMicroState(m, tdMsgCtx) : null;
        const tdUserMsSig = msgStateSlotSig(tdUserMs);
        const tdGroundingSig = m.role === "collie" ? entryGroundingSig(m) : "";
        const itemSig = [
          k, m.id || "", at ? sepTime(at) : "", msgSig,
          hasPendingOpts ? 1 : 0, pickedSig, srvPickSig, m.id && m.id === openInlineDecisionId ? 1 : 0,
          copyOpenUsed ? 1 : 0, optsSig, tdUserMsSig, workersSig, tdGroundingSig,
        ].join("\x1f");
        const renderActs = () => m.id
          ? `<div class="td-node-acts">
              ${copyOpenTarget && !hasCoCheck ? renderCopyOpenBtnHtml(m.id, copyOpenTarget, "drawer") : ""}
              <button type="button" class="td-act" data-td-reply="${esc(m.id)}" title="${esc(tx("drawer.threadReplyTitle", "回复这条（新建分支）"))}" aria-label="${esc(tx("drawer.threadReplyAria", "回复这条"))}">${ICON_TD_REPLY}<span>${esc(tx("drawer.threadReplyBtn", "回复"))}</span></button>
          ${m.role === "collie" ? `<button type="button" class="td-act" data-share="${esc(m.id)}" title="${esc(tx("share.btnTitle", "生成分享图"))}" aria-label="${esc(tx("share.btnTitle", "生成分享图"))}">${ICON_SHARE}<span>${esc(tx("share.btn", "分享图"))}</span></button>` : ""}
          <button type="button" class="td-act" data-td-locate="${esc(m.id)}" title="${esc(tx("drawer.threadLocateTitle", "在主聊天流中定位"))}" aria-label="${esc(tx("drawer.threadLocateTitle", "在主聊天流中定位"))}">${ICON_TD_LOCATE}<span>${esc(tx("drawer.threadLocateBtn", "定位"))}</span></button>
            </div>`
          : "";
        items.push({
          key: k,
          sig: itemSig,
          msgSig,
          entryId: m.id || "",
          at,
          attachedWorkers,
          workersSig,
          optsSig,
          renderOpts,
          copyOpenTarget,
          copyOpenUsed,
          groundingSig: tdGroundingSig,
          groundingEntry: m.role === "collie" ? m : null,
          msgState: m.role === "user" ? tdUserMs : undefined,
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
            const rootQuoteFmt = hasRootQuote
              ? (hasExcerptQuote
                ? { plain: formatExcerptQuotes(cleanSelectionQuoteText(m.re.text || "")), html: esc(formatExcerptQuotes(cleanSelectionQuoteText(m.re.text || ""))) }
                : formatQuoteSnippet(m.re.text || "", m.re.entry ? (info.byId.get(m.re.entry) || null) : null))
              : null;
            const rootQuoteInner = hasRootQuote
              ? `<span class="re-who">${esc(m.re.who || "")}</span><span class="re-snip">${rootQuoteFmt.html}</span>`
              : "";
            const rootQuoteHtml = !hasRootQuote
              ? ""
              : (hasExcerptQuote && m.re.entry
                ? (info.byId.has(m.re.entry)
                  ? `<button type="button" class="re is-excerpt" data-jump-drawer="${esc(m.re.entry)}" title="${esc(rootQuoteFmt.plain || m.re.text || "")}">${rootQuoteInner}</button>`
                  : `<a class="re is-excerpt" href="#" data-goto="${esc(m.re.entry)}" title="${esc(rootQuoteFmt.plain || m.re.text || "")}">${rootQuoteInner}</a>`)
                : `<div class="re${hasExcerptQuote ? " is-excerpt" : ""}" title="${esc(rootQuoteFmt.plain || m.re.text || "")}">${rootQuoteInner}</div>`);
            const artifactsHtml = renderEntryArtifacts(m);
            const srcBadgeHtml = renderSourceBadgeHtml(m, "td-src-badge");
            const attachedWorkersHtml = m.role === "collie" ? renderAttachedWorkersHtml(attachedWorkers) : "";
            const optsHtml = m.role === "collie" ? renderOpts() : "";
            const tdUserPawHtml = tdUserMs ? renderUserLeftPawSlotHtml(tdUserMs, { entering: (tdUserMs.kind === "silent_ack" || tdUserMs.kind === "reaction") && isSilentAckEntering(m.id || ""), variant: "drawer" }) : "";
            const tdUserBarHtml = tdUserMs ? renderUserBelowStateBarHtml(tdUserMs) : "";
            const tdAckCls = tdUserMs?.kind === "silent_ack" ? " has-silent-ack" : "";
            const tdReactCls = tdUserMs && (tdUserMs.kind === "reaction" || (tdUserMs.kind === "silent_ack" && Array.isArray(tdUserMs.reactions) && tdUserMs.reactions.some((r) => !r.implicitSilentAck))) ? " has-reaction" : "";
            const tdMsCls = tdUserMs && tdUserMs.kind !== "silent_ack" && tdUserMs.kind !== "reaction" ? " has-msg-state" : "";
            const bodyHtml = m.role === "user"
              ? `<div class="td-text td-user-text">${rootQuoteHtml}${userText(m.text)}</div>`
              : `<div class="td-text msg assistant">${rootQuoteHtml}${renderCollieBody(m.text, m.files, m.tone === "peer-note")}${artifactsHtml}${attachedWorkersHtml}${optsHtml}</div>`;
            return `<article class="td-node${isBranch ? " is-branch" : ""}${tdAckCls}${tdReactCls}${tdMsCls}" data-td-id="${esc(k)}" data-entry-id="${esc(m.id || "")}">
          ${branchBreakHtml}
          <div class="td-rail">${avHtml}</div>
          <div class="td-content">
            <div class="td-node-top">
              <span class="td-who">${esc(who)}</span>
              ${at ? `<span class="td-when" title="${esc(fullTime(at))}">${esc(sepTime(at))}</span>` : ""}
              ${tagHtml}
              ${m.role === "collie" ? renderGroundingHintBtnHtml(m, "drawer") : ""}
              ${tdUserPawHtml}
              ${renderActs()}
            </div>
            ${srcBadgeHtml}
            ${branchRefHtml}
            ${bodyHtml}
            ${tdUserBarHtml}
          </div>
        </article>`;
          },
        });
      }
      const savedDrawerInlineFocus = captureInlineInputFocus(tdListEl);
      let tdChangedNodes = null;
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
        const tdPatch = patchThreadDrawerList(tdListEl, th.rootId, items);
        if (!tdPatch.fullRebuild) {
          tdChangedNodes = tdPatch.changedNodes || [];
          for (const node of tdChangedNodes) observeRichVisuals(node);
        } else {
          observeRichVisuals(tdListEl);
        }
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
      if (tdChangedNodes === null) {
        hydrateRichContent(tdListEl);
      } else {
        hydrateRichNodes(tdListEl, tdChangedNodes);
      }
    }
    updateThreadTargetBanner(th, info.byId);
    syncThreadComposerHint();
    syncThreadSendBtn();
    if (activeThreadRoot === th.rootId && !tdDrawer?.hidden && !document.hidden && !isWindowUnfocused() && !updateReloadPassiveReadPaused && isUserRecentlyActive() && isTopicCursorUnread(th)) {
      const tdAtBottom = scrollBottom || !tdBodyEl || tdBodyEl.clientHeight <= 0 || (tdBodyEl.scrollHeight - tdBodyEl.scrollTop - tdBodyEl.clientHeight <= AT_BOTTOM_PX + 24);
      if (tdAtBottom) markTopicRead(th, null, { entries: allEntries, threadInfo: info });
    }

    if (!opts.deferFocus) {
      if (opts.focusMsgId) {
        requestAnimationFrame(() => focusNodeInDrawer(opts.focusMsgId, { instant: !!opts.instantFocus, urgentTone: opts.urgentTone || "" }));
      } else if (typeof opts.restoreScrollTop === "number" && tdBodyEl) {
        requestAnimationFrame(() => { tdBodyEl.scrollTop = opts.restoreScrollTop; });
      } else if (scrollBottom && tdBodyEl) {
        requestAnimationFrame(() => { tdBodyEl.scrollTop = tdBodyEl.scrollHeight; });
      }
    }
  }
  function syncThreadDrawer(opts = {}) {
    if (!activeThreadRoot) return;
    renderThreadDrawer(opts);
  }
  let tdOpenSeq = 0;
  function openThreadDrawer(rootId, focusMsgId = "", anchorId = "", opts = {}) {
    if (!tdDrawer || !rootId) return;
    const myOpenSeq = ++tdOpenSeq;
    if (replyTo?.mode === "supplement" && isSuperComposerEmpty()) setReply(null);
    cancelInitialAnchor();
    const allEntries = allKnownEntries();
    const info = computeReplyThreads(allEntries);
    let resolved = resolveThread(info, rootId, anchorId || focusMsgId || rootId);
    if (focusMsgId) {
      const hasFocus = !!(resolved && resolved.list.some((m) => entryKey(m) === focusMsgId || m.id === focusMsgId));
      if (!hasFocus) {
        const focusRoot = info.allMsgToRoot?.get(focusMsgId) || "";
        if (focusRoot && info.allThreads?.has(focusRoot)) {
          resolved = info.allThreads.get(focusRoot);
        }
      }
    }
    if (!resolved) {
      if (!opts._loaded && (canLoadOlder() || anchorWin || sup.earlier)) {
        (async () => {
          const targets = [rootId, focusMsgId, anchorId].filter((x, i, a) => x && entryIdNum(x) > 0 && a.indexOf(x) === i);
          const covered = [];
          for (const tid of targets) {
            const tn = entryIdNum(tid);
            if (covered.some(([lo, hi]) => tn >= lo && tn <= hi)) continue;
            if (myOpenSeq !== tdOpenSeq) return;
            const res = await fetchThreadWindowIntoCache(tid);
            if (myOpenSeq !== tdOpenSeq) return;
            if (res.entries.length) {
              covered.push([entryIdNum(res.entries[0]?.id), entryIdNum(res.entries[res.entries.length - 1]?.id)]);
            }
            const curInfo = computeReplyThreads(allKnownEntries());
            if (resolveThread(curInfo, rootId, anchorId || focusMsgId || rootId)) {
              openThreadDrawer(rootId, focusMsgId, anchorId, { ...opts, _loaded: true });
              return;
            }
          }
          if (myOpenSeq === tdOpenSeq && opts.fallbackTopic && !opts._fromFallback) {
            openPinnedFallbackTopic(opts.fallbackTopic);
          }
        })();
      } else if (opts.fallbackTopic && !opts._fromFallback) {
        openPinnedFallbackTopic(opts.fallbackTopic);
      }
      return;
    }
    const realRoot = resolved.rootId;
    const clearedTopicUnread = markTopicRead(resolved, null, { entries: allEntries, threadInfo: info, skipRender: true });
    const appEl = $("#app");
    const hadThread = !!appEl.classList.contains("has-thread");
    const wasAnyDrawer = isAnyRightDrawerOpen();
    const desktopMode = isDesktopDrawerViewport();
    if (desktopMode) {
      const ae = document.activeElement;
      if (ae && $("#v-collie")?.contains?.(ae) && typeof ae.blur === "function") ae.blur();
    }
    const closingNotesOverlay = !isWideNotesViewport() && notesOpen;
    const prevOpenW = wasAnyDrawer ? (_drawerGlideState ? _drawerGlideState.targetW : _lastDrawerW) : 0;
    const sc = desktopMode && view === "collie" ? viewScroller("collie") : null;
    const preM = desktopMode ? captureDesktopDrawerMetrics(sc, { skipLockSnap: hadThread }) : null;
    const preSideW = preM ? preM.sideW : -1;
    const preGutter = preM ? preM.gutter : -1;
    const lockSnap = preM ? preM.lockSnap : null;
    const prevVisualShift = desktopMode ? captureCollieVisualShift(wasAnyDrawer, prevOpenW, preSideW, preGutter) : 0;
    const targetNextW = desktopMode ? unifiedDrawerW(preSideW) : (_lastThreadW || _lastDrawerW || 432);
    if (desktopMode && !hadThread && !wasAnyDrawer && !opts.immediate && sc && mainColWidthChangesForDrawer(targetNextW, preSideW, preGutter)) {
      parkOffscreenSuperRows(sc);
    }
    applyDrawerReturnOnOpen(opts);
    if (appEl.classList.contains("has-file")) closeFilePane({ immediate: true, switching: true });
    if (activeWorkerKey) closeWorkerDrawer({ immediate: true, switching: true });
    if (closingNotesOverlay) {
      DrawerShell.clearNotesOverlay({ force: true, sync: true, immediate: true });
    }
    const closingSideOverlay = !desktopMode && sideOverlayOpen && isOverlaySidebarViewport();
    if (closingSideOverlay) DrawerShell.setSidebarOverlay(false);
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
      drawerReplyExcerpt = "";
      tdLastSig = "";
      tdWorkersSig = "";
      tdLastCount = 0;
    }
    applyThreadWidth(preSideW >= 0 ? preSideW : undefined);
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
      tdScrim.classList.remove("is-dragging", "is-scrim-closing", "is-drag-dismissing");
      clearSheetDismissMotion(tdScrim);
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
    const closingWideNotes = desktopMode && notesOpen && isWideNotesViewport();
    if (!closingNotesOverlay) {
      syncNotebookVisibility({ immediate: wasAnyDrawer || !!opts.immediate || closingWideNotes, deferShift: !hadThread && !opts.immediate && desktopMode, sideW: preSideW });
    }
    const reducedMotion = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const willDesktopGlide = desktopMode && !hadThread && !opts.immediate && !reducedMotion && typeof requestAnimationFrame === "function" && (!wasAnyDrawer || Math.abs(nextW - prevOpenW) > 1);
    const hasRestore = typeof opts.restoreScrollTop === "number";
    const alreadyWarm = tdListEl?._tdRoot === realRoot && (tdListEl?.childElementCount || 0) >= resolved.list.length;
    let coldCap = 6;
    if (desktopMode && resolved.list.length > 4) {
      let sampleChars = 0;
      let hasTable = false;
      const sampleN = Math.min(6, resolved.list.length);
      for (let i = resolved.list.length - sampleN; i < resolved.list.length; i++) {
        const txt = resolved.list[i]?.text || "";
        sampleChars += txt.length;
        if (!hasTable && /(?:^|\n)\s*\|.+\|/.test(txt)) hasTable = true;
      }
      coldCap = (hasTable || (sampleChars / sampleN) >= 180) ? 4 : 6;
    }
    const coldSlice = (desktopMode ? willDesktopGlide : true) && !hadThread && !opts.immediate && !hasRestore && !alreadyWarm && resolved.list.length > coldCap;
    let initialSliceStart = 0;
    let initialSliceEnd = resolved.list.length;
    const focusIdx = focusMsgId ? resolved.list.findIndex((m) => entryKey(m) === focusMsgId || m.id === focusMsgId) : -1;
    if (coldSlice) {
      initialSliceStart = focusIdx >= 0
        ? Math.max(0, Math.min(resolved.list.length - coldCap, focusIdx - (desktopMode ? 1 : 2)))
        : Math.max(0, resolved.list.length - coldCap);
      initialSliceEnd = desktopMode
        ? Math.min(resolved.list.length, initialSliceStart + coldCap)
        : resolved.list.length;
    }
    let desktopPostBackfill = null;
    let pendingPostGlideFocus = (willDesktopGlide && focusMsgId) ? focusMsgId : "";
    let focusAlreadyAligned = false;
    // Render Frame-0 slice before glide so GPU slide avoids mid-glide DOM/layout contention.
    if (willDesktopGlide) {
      if (tdDrawer?.style) tdDrawer.style.width = Math.round(nextW) + "px";
      renderThreadDrawer({
        allEntries,
        info,
        focusMsgId,
        instantFocus: true,
        deferFocus: true,
        scrollBottom: !focusMsgId && !hasRestore,
        restoreScrollTop: hasRestore ? opts.restoreScrollTop : undefined,
        sliceStart: initialSliceStart,
        sliceEnd: initialSliceEnd,
        force: !alreadyWarm,
      });
      if (tdBodyEl) {
        if (hasRestore) {
          markProgrammaticScroll(120);
          tdBodyEl.scrollTop = opts.restoreScrollTop;
        } else if (focusMsgId) {
          if (focusIdx >= 0 && focusIdx === initialSliceStart) {
            markProgrammaticScroll(120);
            tdBodyEl.scrollTop = 0;
            focusAlreadyAligned = true;
          } else {
            focusNodeInDrawer(focusMsgId, { instant: true, scrollOnly: true });
            focusAlreadyAligned = true;
          }
        } else {
          markProgrammaticScroll(120);
          tdBodyEl.scrollTop = tdBodyEl.scrollHeight;
        }
      }
    }
    let glided = false;
    const onOpenPostGlide = () => {
      if (activeThreadRoot === realRoot && !tdDrawer.hidden) {
        if (pendingPostGlideFocus) {
          const fid = pendingPostGlideFocus;
          pendingPostGlideFocus = "";
          focusNodeInDrawer(fid, { instant: true, skipScroll: focusAlreadyAligned, urgentTone: opts.urgentTone || "" });
        }
        if (desktopPostBackfill) {
          const fn = desktopPostBackfill;
          desktopPostBackfill = null;
          fn();
        }
        if (thPopList) {
          const curEntries = allKnownEntries();
          renderCollieThreadsMenu(computeReplyThreads(curEntries), curEntries);
        }
      }
    };
    if (mobileSwap && !hadThread && !opts.immediate) {
      playMobileSheetSwap(tdDrawer, opts.restoring ? "return" : "drill");
    } else if (!hadThread && !opts.immediate) {
      if (!wasAnyDrawer) {
        glided = runDesktopDrawerGlide({
          kind: "open", drawerEl: tdDrawer, fromW: 0, toW: nextW, startOffset: prevVisualShift, lockSnap,
          sideW: preSideW, gutter: preGutter, onPostGlide: onOpenPostGlide,
        });
        if (!glided) playDrawerTransition(tdDrawer, false);
      } else {
        if (nextW > prevOpenW + 1) glided = runDesktopDrawerGlide({ kind: "widen", drawerEl: tdDrawer, fromW: prevOpenW, toW: nextW, lockSnap, sideW: preSideW, gutter: preGutter, onPostGlide: onOpenPostGlide });
        else if (nextW < prevOpenW - 1) glided = runDesktopDrawerGlide({ kind: "narrow", drawerEl: tdDrawer, fromW: prevOpenW, toW: nextW, lockSnap, sideW: preSideW, gutter: preGutter, onPostGlide: onOpenPostGlide });
        playDrawerTransition(tdDrawer, true);
      }
    }
    if (!glided && preStaged) clearPreStagedDesktopDrawer(appEl, preStaged);
    if (!glided && _parkedSuperRows.length) scheduleUnparkSuperRows(sc);
    if (desktopMode) {
      // Quietly hide the main-stream thinking row while side-by-side drawer takes focus.
      stopSuperWorkingRotate();
      const wk = $("#super-working"), st = $("#router-status");
      if (wk) wk.hidden = true;
      if (st) st.hidden = false;
    }
    clearTimeout(tdDrawer._markTimer);
    tdDrawer._markTimer = 0;
    if (desktopMode) {
      syncActiveThreadMarks(info, { skipMenu: glided });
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
    if (!willDesktopGlide) {
      renderThreadDrawer({
        allEntries,
        info,
        focusMsgId,
        urgentTone: opts.urgentTone || "",
        instantFocus: (!desktopMode || glided) && !hadThread && !opts.immediate,
        scrollBottom: !focusMsgId && !hasRestore,
        restoreScrollTop: hasRestore ? opts.restoreScrollTop : undefined,
        sliceStart: initialSliceStart,
        sliceEnd: initialSliceEnd,
        force: !alreadyWarm,
      });
    } else if (!glided) {
      if (initialSliceStart > 0 || initialSliceEnd < resolved.list.length) {
        initialSliceStart = 0;
        initialSliceEnd = resolved.list.length;
        renderThreadDrawer({
          allEntries,
          info,
          focusMsgId,
          urgentTone: opts.urgentTone || "",
          instantFocus: true,
          deferFocus: !!pendingPostGlideFocus,
          scrollBottom: !focusMsgId && !hasRestore,
          restoreScrollTop: hasRestore ? opts.restoreScrollTop : undefined,
          sliceStart: 0,
          sliceEnd: resolved.list.length,
          force: false,
        });
      }
      if (pendingPostGlideFocus) {
        const fid = pendingPostGlideFocus;
        pendingPostGlideFocus = "";
        focusNodeInDrawer(fid, { instant: true, skipScroll: focusAlreadyAligned && initialSliceStart === 0, urgentTone: opts.urgentTone || "" });
      }
    }
    if (initialSliceStart > 0 || initialSliceEnd < resolved.list.length) {
      let remStart = initialSliceStart;
      let remEnd = initialSliceEnd;
      const mountNextChunk = () => {
        tdDrawer._fullRenderTimer = 0;
        if (activeThreadRoot !== realRoot || tdDrawer.hidden) return;
        if (isLayoutGliding()) {
          tdDrawer._fullRenderTimer = setTimeout(mountNextChunk, 48);
          return;
        }
        const stepSz = 4;
        if (remEnd < resolved.list.length) {
          remEnd = Math.min(resolved.list.length, remEnd + stepSz);
        } else if (remStart > 0) {
          remStart = Math.max(0, remStart - stepSz);
        }
        renderThreadDrawer({ sliceStart: remStart, sliceEnd: remEnd, preserveAnchor: true, skipMeta: true });
        if (remStart > 0 || remEnd < resolved.list.length) {
          tdDrawer._fullRenderTimer = setTimeout(mountNextChunk, 48);
        }
      };
      if (desktopMode && glided) {
        desktopPostBackfill = mountNextChunk;
      } else {
        tdDrawer._fullRenderTimer = setTimeout(mountNextChunk, 290);
      }
    }
    if (focusMsgId && focusIdx < 0 && !opts._focusLoaded && entryIdNum(focusMsgId) > 0 && (canLoadOlder() || anchorWin || sup.earlier)) {
      (async () => {
        const res = await fetchThreadWindowIntoCache(focusMsgId);
        if (myOpenSeq !== tdOpenSeq || activeThreadRoot !== realRoot) return;
        const curInfo = computeReplyThreads(allKnownEntries());
        if (res.added) {
          const nextRoot = curInfo.allMsgToRoot?.get(focusMsgId) || "";
          if (nextRoot && nextRoot !== activeThreadRoot && curInfo.allThreads?.has(nextRoot)) {
            openThreadDrawer(nextRoot, focusMsgId, focusMsgId, { ...opts, _focusLoaded: true, immediate: true });
            return;
          }
          renderThreadDrawer({ focusMsgId, instantFocus: true, urgentTone: opts.urgentTone || "", force: true });
        }
        const curTh = resolveThread(curInfo, activeThreadRoot, activeThreadAnchor);
        if (curTh?.missingRoot && canLoadOlder()) ensureThreadRootLoaded(activeThreadRoot, false);
      })();
    } else if (resolved.missingRoot && canLoadOlder()) {
      ensureThreadRootLoaded(activeThreadRoot, false);
    }
  }
  function closeThreadDrawer(opts = {}) {
    if (!tdDrawer) return;
    tdOpenSeq++;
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
      if (dismissAll) DrawerShell.clearNotesOverlay();
      clearDrawerReturnStack({ syncHistory: dismissAll });
    }
    const ae = document.activeElement;
    if (ae && tdDrawer.contains?.(ae) && typeof ae.blur === "function") ae.blur();
    const sc = desktopMode && wasOpen && !switching && view === "collie" ? viewScroller("collie") : null;
    const closingW = _lastThreadW || _lastDrawerW || 432;
    const preM = desktopMode && !switching && hadThread ? captureDesktopDrawerMetrics(sc, { captureMine: true }) : null;
    const preSideW = preM ? preM.sideW : -1;
    const preGutter = preM ? preM.gutter : -1;
    const lockSnap = preM ? preM.lockSnap : (sc ? (collieLayoutLock?.snap || captureColliePos(sc)) : null);
    const startOffset = desktopMode && !switching && hadThread ? captureCollieVisualShift(true, closingW, preSideW, preGutter) : 0;
    if (switching) finishDrawerGlide(true);
    const dragMotion = tdDrawer._pendingDismissMotion || null;
    tdDrawer._pendingDismissMotion = null;
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const desktopCloseAnim = !opts.immediate && !switching && !reduced && hadThread && desktopMode && !tdDrawer.hidden;
    const overlayCloseAnim = !opts.immediate && !switching && !reduced && !desktopMode && wasOpen && !tdDrawer.hidden;
    if (desktopCloseAnim && sc && mainColWidthChangesForDrawer(closingW, preSideW, preGutter)) {
      parkOffscreenSuperRows(sc);
    }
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
    drawerReplyExcerpt = "";
    tdLastSig = "";
    tdWorkersSig = "";
    tdLastCount = 0;
    if (!overlayCloseAnim && !desktopCloseAnim && tdWorkersEl) { tdWorkersEl.hidden = true; tdWorkersEl.innerHTML = ""; }
    if (desktopCloseAnim) {
      resetDrawerMotion(tdDrawer);
      tdDrawer.style.setProperty("--drawer-close-w", closingW + "px");
      tdDrawer.classList.add("is-closing");
      if (appEl.classList.contains("thread-wide") || appEl.classList.contains("drawer-wide")) {
        tdDrawer.classList.add("is-closing-wide");
      }
    } else if (overlayCloseAnim) {
      resetDrawerMotion(tdDrawer, { keepWillChange: true });
      tdDrawer.classList.add("is-sheet-closing");
      promoteSheetWillChange(tdDrawer, "transform", 0);
    } else {
      resetDrawerMotion(tdDrawer);
    }
    if (tdScrim) {
      clearMobileSheetOpen(tdScrim);
      tdScrim.classList.remove("is-dragging", "is-scrim-closing", "is-drag-dismissing");
      clearSheetDismissMotion(tdScrim);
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
    if (!switching) syncNotebookVisibility({ immediate: !!opts.immediate, deferShift: desktopCloseAnim, fromDrawerClose: desktopCloseAnim, sideW: preSideW });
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
        tdScrim.classList.remove("is-dragging", "is-scrim-prep", "is-scrim-opening", "is-scrim-closing", "is-scrim-hold", "is-drag-dismissing");
        clearSheetDismissMotion(tdScrim);
        clearSheetWillChange(tdScrim);
        tdScrim.style.opacity = "";
        tdScrim.hidden = true;
      }
      if (!desktopMode && !switching) {
        reconcileMobileViewportAfterReturn();
        if (opts.rerender !== false && !flushPendingUnreadAnchor() && unreadSepDirty && !sessionUnreadMarkerId) {
          rerenderSuperKeepPos();
        }
      }
    };
    const postCloseSync = () => {
      if (activeThreadRoot || appEl.classList.contains("has-thread")) return;
      if (wasOpen && !switching && opts.rerender !== false && view === "collie") {
        syncActiveThreadMarks();
        if (hadThread && desktopMode) renderSuper();
      }
    };
    let glided = false;
    if (opts.immediate || switching || reduced) {
      hideNow();
    } else if (desktopCloseAnim) {
      const targetShift = view === "collie" && $("#v-collie")?.classList?.contains("has-notes") && isWideNotesViewport()
        ? computeCollieShiftPx(280, preSideW) : 0;
      glided = runDesktopDrawerGlide({
        kind: "close", drawerEl: tdDrawer, fromW: closingW, toW: 0, startOffset, targetShift, lockSnap,
        sideW: preSideW, gutter: preGutter, mineEls: preM?.mineEls || [],
        onDone: hideNow, onPostGlide: postCloseSync,
      });
      if (!glided) { tdHideTimer = setTimeout(hideNow, 170); if (tdDrawer) tdDrawer._sdHideTimer = tdHideTimer; }
    } else if (overlayCloseAnim) {
      tdHideTimer = playOverlaySheetClose(tdDrawer, tdScrim, hideNow, dragMotion);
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
      if (glided) {
        // Clear active thread highlight immediately in place (<0.2ms), while deferring full
        // menu rebuild & renderSuper() to post-glide idle so Frame 0 stays <10ms.
        syncActiveThreadMarks(null, { skipMenu: true });
        if (thPopList) {
          for (const it of thPopList.querySelectorAll?.(".th-pop-item.active") || []) it.classList.remove("active");
        }
      } else {
        if (desktopMode || $("#super-thread")?.querySelector?.(".in-active-thread")) {
          syncActiveThreadMarks();
        }
        if (hadThread && desktopMode) {
          renderSuper();
        }
      }
    }
  }
  function locateFromDrawer(msgId) {
    if (!msgId) return;
    if (typeof flushParkedSuperRows === "function") flushParkedSuperRows();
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
    tdCloseBtn?.addEventListener("click", () => closeThreadDrawer({ dismissAll: true }));
    tdScrim?.addEventListener("click", () => closeThreadDrawer({ dismissAll: true }));
    bindDrawerSheetDrag(
      tdDrawer,
      tdScrim,
      [tdHandleBtn, tdHeadEl],
      () => !!activeThreadRoot,
      () => {
        DrawerShell.clearNotesOverlay();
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
      const info = computeReplyThreads(allKnownEntries());
      const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
      const target = th?.root?.id || th?.list?.[0]?.id || "";
      if (target) locateFromDrawer(target);
    });
    tdTargetReset?.addEventListener("click", () => {
      drawerReplyTarget = null;
      drawerReplyExcerpt = "";
      const info = computeReplyThreads(allKnownEntries());
      const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
      if (th) updateThreadTargetBanner(th, info.byId);
      tdInput?.focus({ preventScroll: true });
    });
    tdListEl?.addEventListener("click", (e) => {
      const tdDis = e.target.closest("[data-dismiss]");
      if (tdDis) { e.preventDefault(); e.stopPropagation(); dismissPending(tdDis.dataset.dismiss); return; }
      if (e.target.closest(".reply-ack[data-ack], .reply-ack-inline[data-ack], .reply-opt[data-opt], [data-toggle-inline], [data-inline-send], [data-inline-cancel], [data-open-file], [data-superseded-goto]")) {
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
        const info = computeReplyThreads(allKnownEntries());
        const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
        if (!th) return;
        drawerReplyTarget = replyBtn.dataset.tdReply;
        drawerReplyExcerpt = "";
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
          const curEntries = allKnownEntries();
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
        const commitRead = (!anchorWin && isCollieNearBottom(mainSc)) || computeUnreadInfo().count === 0;
        await sendSuper(text, ctx.targetRe, false, undefined, { scrollBottom: false, commitRead });
        if (tdBodyEl) requestAnimationFrame(() => { tdBodyEl.scrollTop = tdBodyEl.scrollHeight; });
      }, () => targetNow().machine, {
        fallbackToHubOnOffline: true,
        routerTyping: true,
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
          const info = computeReplyThreads(allKnownEntries());
          const th = resolveThread(info, activeThreadRoot, activeThreadAnchor);
          if (!th) return false;
          const fallbackLatest = [...th.list].reverse().find((x) => x.id) || th.latest;
          const targetMsg = (drawerReplyTarget && info.byId.get(drawerReplyTarget)?.id)
            ? info.byId.get(drawerReplyTarget)
            : fallbackLatest;
          if (!targetMsg?.id) return false;
          if (replyTo?.mode === "supplement" && (replyTo.entry === targetMsg.id || isSuperComposerEmpty())) setReply(null);
          const excerpt = cleanSelectionQuoteText(drawerReplyExcerpt);
          const tdTopic = cleanTopicText(th.topic || resolveQuoteEntryTopic(targetMsg));
          const ctx = {
            targetRe: {
              entry: targetMsg.id,
              who: threadWhoLabel(targetMsg),
              text: excerpt || targetMsg.text,
              ...(excerpt ? { excerpt: true } : {}),
              ...(tdTopic ? { topic: tdTopic } : {}),
            },
            prevBranch: drawerReplyTarget,
            prevExcerpt: drawerReplyExcerpt,
          };
          drawerReplyTarget = null;
          drawerReplyExcerpt = "";
          return ctx;
        },
        onError: (ctx) => {
          if (ctx) {
            drawerReplyTarget = ctx.prevBranch;
            drawerReplyExcerpt = ctx.prevExcerpt || "";
          }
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
      if (e.key !== "Escape" || e.defaultPrevented || !activeThreadRoot || tdDrawer.hidden) return;
      if (e.isComposing || e.keyCode === 229) return;
      if (superSearchOpen || document.querySelector("dialog[open]") || pickOpen || dirCtx) return;
      e.preventDefault();
      closeThreadDrawer({ dismissAll: true });
    });
    syncThreadComposerHint();
    syncThreadSendBtn();
  }

