  const dismissedLocal = new Set();
  const pickedReplyOpts = new Map();
  const ICON_X = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M7 7l10 10M17 7L7 17"/></svg>`;
  const ICON_BOOKMARK = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path class="pin-body" d="M6 4h9l3 3v13l-6-4-6 4V4z"/><path d="M15 4v3h3"/></svg>`;
  const ICON_BOOKMARK_SM = `<svg class="np-bm-ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M6 4h9l3 3v13l-6-4-6 4V4z"/><path d="M15 4v3h3"/></svg>`;
  const ICON_PIN = ICON_BOOKMARK;
  const ICON_TOPIC_PIN = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9 4h6l-1 5.5 3 2.5v1.5H7V12l3-2.5L9 4z"/><path d="M12 13.5V20"/></svg>`;
  const ICON_TOPIC_PIN_FILLED = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M9 4h6l-1 5.5 3 2.5v1.5H7V12l3-2.5L9 4z" fill="currentColor" fill-opacity=".22"/><path d="M12 13.5V20"/></svg>`;
  let flashEntry = { id: "", until: 0 }, jumpSeq = 0, superJumpHiding = false;
  const SUPER_JUMP_DIST = 120;
  const SUPER_JUMP_DIST_MOBILE = 180;

  const SMART_SCROLL_GLIDE_PX = 180;
  const SMART_SCROLL_MAX_SMOOTH_PX = 1400;
  const SMART_SCROLL_VIEWPORT_MULT = 1.5;

  function scrollToAsync(sc, top, behavior = "smooth", opts = {}) {
    const res = typeof sc.scrollTo === "function" ? sc.scrollTo({ top, behavior }) : (sc.scrollTop = top, undefined);
    const keepProg = !!opts.keepProgrammatic;
    if (res instanceof Promise) {
      if (!keepProg && typeof opts.isCanceled !== "function") return res;
      let onScroll = null;
      if (keepProg && typeof sc.addEventListener === "function") {
        onScroll = () => {
          if (opts.isCanceled?.()) return;
          markProgrammaticScroll(180);
        };
        sc.addEventListener("scroll", onScroll, { passive: true });
      }
      return res.finally(() => {
        if (onScroll && typeof sc.removeEventListener === "function") {
          sc.removeEventListener("scroll", onScroll);
        }
      });
    }
    if (behavior !== "smooth" || Math.abs(sc.scrollTop - top) < 2) return Promise.resolve();
    return new Promise((resolve) => {
      let tid = 0, settled = false;
      const done = () => {
        if (settled) return;
        settled = true;
        clearTimeout(tid);
        sc.removeEventListener("scrollend", done);
        sc.removeEventListener("scroll", onScroll);
        resolve();
      };
      const onScroll = () => {
        if (opts.isCanceled?.()) { done(); return; }
        if (keepProg) markProgrammaticScroll(180);
        clearTimeout(tid);
        tid = setTimeout(done, 110);
      };
      sc.addEventListener("scrollend", done, { once: true });
      sc.addEventListener("scroll", onScroll, { passive: true });
      tid = setTimeout(done, 120);
    });
  }
  async function smartScrollCollie(sc, targetTop, opts = {}) {
    if (!sc) return "noop";
    const maxTop = Math.max(0, sc.scrollHeight - sc.clientHeight);
    const want = Math.max(0, Math.min(maxTop, targetTop));
    const diff = want - sc.scrollTop;
    const delta = Math.abs(diff);
    if (delta < 2) return "noop";
    const reduceMotion = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const markMs = opts.markMs ?? 260;
    const scrollOpts = { isCanceled: opts.isCanceled, keepProgrammatic: opts.keepProgrammatic !== false };
    if (reduceMotion) {
      markProgrammaticScroll(markMs);
      if (typeof sc.scrollTo === "function") sc.scrollTo({ top: want, behavior: "auto" });
      else sc.scrollTop = want;
      return "instant";
    }
    const nearLimit = Math.min(SMART_SCROLL_MAX_SMOOTH_PX, Math.max(400, (sc.clientHeight || 800) * SMART_SCROLL_VIEWPORT_MULT));
    if (delta <= nearLimit) {
      markProgrammaticScroll(markMs);
      await scrollToAsync(sc, want, "smooth", scrollOpts);
      return opts.isCanceled?.() ? "canceled" : "smooth";
    }
    const glidePx = opts.glidePx ?? SMART_SCROLL_GLIDE_PX;
    const preTop = Math.max(0, Math.min(maxTop, want - Math.sign(diff) * glidePx));
    markProgrammaticScroll(markMs);
    if (typeof sc.scrollTo === "function") sc.scrollTo({ top: preTop, behavior: "auto" });
    else sc.scrollTop = preTop;
    if (typeof requestAnimationFrame === "function") {
      await new Promise((resolve) => requestAnimationFrame(() => resolve()));
    }
    if (opts.isCanceled?.()) return "canceled";
    let finalWant = want;
    if (typeof opts.remeasureTarget === "function") {
      const re = opts.remeasureTarget();
      if (typeof re === "number" && Number.isFinite(re)) {
        const curMax = Math.max(0, sc.scrollHeight - sc.clientHeight);
        finalWant = Math.max(0, Math.min(curMax, re));
      }
    }
    markProgrammaticScroll(markMs);
    await scrollToAsync(sc, finalWant, "smooth", scrollOpts);
    return opts.isCanceled?.() ? "canceled" : "teleport-glide";
  }
  let _lastJumpUiKey = "", _prevJumpUnread = 0, _prevJumpShow = false, _jumpNudgeAlt = false;
  function setSuperJumpVisible(btn, show, sc, opts = {}) {
    if (btn._jumpHideTimer) { clearTimeout(btn._jumpHideTimer); btn._jumpHideTimer = 0; }
    if (show) {
      btn.removeAttribute?.("data-closing");
      btn.hidden = false;
      return;
    }
    const hadFocus = document.activeElement === btn;
    if (btn.hidden && !btn.hasAttribute?.("data-closing")) return;
    if (opts.immediate || prefersReducedMotion() || document.hidden || canTransitionDisplay() || typeof btn.getAnimations !== "function") {
      btn.removeAttribute?.("data-closing");
      btn.hidden = true;
      if (hadFocus) sc?.focus?.({ preventScroll: true });
      return;
    }
    btn.setAttribute("data-closing", "");
    if (hadFocus) sc?.focus?.({ preventScroll: true });
    const anims = btn.getAnimations();
    if (!anims.length) {
      btn.removeAttribute("data-closing");
      btn.hidden = true;
      return;
    }
    let done = false;
    const finish = () => {
      if (done) return;
      done = true;
      if (btn._jumpHideTimer) { clearTimeout(btn._jumpHideTimer); btn._jumpHideTimer = 0; }
      if (btn.hasAttribute("data-closing")) {
        btn.removeAttribute("data-closing");
        btn.hidden = true;
      }
    };
    btn._jumpHideTimer = setTimeout(finish, 220);
    Promise.allSettled(anims.map((a) => a.finished)).then(finish);
  }
  const UNREAD_STAGE1_TOLERANCE_PX = 42;
  function computeUnreadJumpTarget(sc = $("#super-thread")?.parentElement, box = $("#super-thread")) {
    const { firstUnreadId, count } = computeUnreadInfo();
    if (!sc || !box || count <= 0 || !firstUnreadId) return null;
    let anchorEl = null;
    let isSep = false;
    if (sessionUnreadMarkerId && firstUnreadId === sessionUnreadMarkerId) {
      const sep = $("#unread-sep", box);
      if (sep) { anchorEl = sep; isSep = true; }
    }
    if (!anchorEl) {
      anchorEl = findUnreadRowEl(box, firstUnreadId);
    }
    if (!anchorEl) {
      const sep = $("#unread-sep", box);
      if (sep) { anchorEl = sep; isSep = true; }
    }
    if (!anchorEl || typeof sc.getBoundingClientRect !== "function" || typeof anchorEl.getBoundingClientRect !== "function") {
      return { anchorEl: null, isSep: false, firstUnreadId, count, rawTop: 0, wantTop: 0, fitsAtBottom: true, isStage1: false };
    }
    const sr = sc.getBoundingClientRect();
    const er = anchorEl.getBoundingClientRect();
    const rawTop = sc.scrollTop + (er.top - sr.top);
    const maxTop = Math.max(0, sc.scrollHeight - sc.clientHeight);
    const wantTop = Math.max(0, Math.min(maxTop, rawTop - UNREAD_TOP_PAD));
    const fitsAtBottom = maxTop <= 0 || (rawTop - UNREAD_TOP_PAD >= maxTop - 24);
    const isStage1 = !fitsAtBottom && (wantTop > sc.scrollTop + UNREAD_STAGE1_TOLERANCE_PX);
    return { anchorEl, isSep, firstUnreadId, count, rawTop, wantTop, fitsAtBottom, isStage1 };
  }
  function updateSuperJump(opts = {}) {
    const btn = $("#super-jump"), sc = $("#super-thread")?.parentElement;
    if (!btn || !sc) return;
    const dist = typeof opts.dist === "number" ? opts.dist : (sc.scrollHeight - sc.scrollTop - sc.clientHeight);
    if (dist <= 24) superJumpHiding = false;
    const unreadCount = view === "collie" ? computeUnreadInfo().count : 0;
    if (skippedUnreadReturn && unreadCount <= 0) skippedUnreadReturn = null;
    const isUnreadReturn = view === "collie" && !pendingOpen && !superJumpHiding && !anchorWin
      && !!skippedUnreadReturn && !skippedUnreadReturn.returning && unreadCount > 0;
    const baseThreshold = narrow() ? SUPER_JUMP_DIST_MOBILE : SUPER_JUMP_DIST;
    let target = null;
    let threshold = baseThreshold;
    let unreadBelowFold = false;
    if (!isUnreadReturn && view === "collie" && !pendingOpen && !superJumpHiding && !anchorWin && unreadCount > 0 && dist > AT_BOTTOM_PX) {
      target = computeUnreadJumpTarget(sc, $("#super-thread"));
      unreadBelowFold = !!(target?.anchorEl && target.rawTop > sc.scrollTop + sc.clientHeight - 24);
      if (target && (!target.fitsAtBottom || unreadBelowFold)) threshold = AT_BOTTOM_PX;
    }
    const show = isUnreadReturn || (view === "collie" && !pendingOpen && !superJumpHiding && (!!anchorWin || dist > threshold));
    const stage = isUnreadReturn ? "unread-return" : (show && !anchorWin && target?.isStage1 ? "unread-start" : "latest");
    const isStage1 = stage === "unread-start";
    const isPill = isUnreadReturn || isStage1;
    const compactCount = unreadCount > 99 ? "99+" : unreadCount > 0 ? String(unreadCount) : "";
    const badgeMode = isUnreadReturn && compactCount ? 3
      : isStage1 && compactCount ? 2
      : (show && !isPill && unreadCount > 0 && (!!anchorWin || unreadBelowFold) && compactCount) ? 1 : 0;
    const visibleNow = !btn.hidden && !btn.hasAttribute?.("data-closing");
    const uiKey = `${show ? 1 : 0}|${stage}|${badgeMode}|${unreadCount}|${anchorWin ? 1 : 0}|${curLang()}`;
    if (uiKey === _lastJumpUiKey && visibleNow === show) return;
    const unreadIncreased = show && unreadCount > _prevJumpUnread && (_prevJumpShow || _prevJumpUnread > 0);
    _lastJumpUiKey = uiKey;
    _prevJumpShow = show;
    _prevJumpUnread = show ? unreadCount : 0;
    btn.dataset.stage = stage;
    const ariaText = isUnreadReturn
      ? tx("collie.jumpBackUnread", "回到未读（{n} 条）", { n: unreadCount })
      : isStage1
        ? tx("collie.jumpUnreadStart", "跳到未读开头，{n} 条未读", { n: unreadCount })
        : unreadCount > 0
          ? tx("collie.jumpLatestUnread", "跳到最新，余 {n} 条未读", { n: unreadCount })
          : tx("collie.jumpLatest", "跳到最新");
    const badgeEl = $("#super-jump-badge", btn);
    if (badgeEl) {
      if (badgeMode === 3) {
        const tpl = tx("collie.jumpBackUnread", "回到未读（{n} 条）");
        const parts = tpl.split("{n}");
        const prefix = parts[0] || "";
        const suffix = parts.slice(1).join("{n}");
        const wantKey = "3:" + curLang();
        if (typeof document?.createElement === "function" && typeof document?.createTextNode === "function" && typeof badgeEl.replaceChildren === "function") {
          let numEl = badgeEl.dataset?.badgeKey === wantKey ? badgeEl.querySelector?.(".sj-n") : null;
          if (!numEl) {
            rollCounterSlot(badgeEl, "", false);
            numEl = document.createElement("span");
            numEl.className = "sj-n";
            const nodes = [];
            if (prefix) nodes.push(document.createTextNode(prefix));
            nodes.push(numEl);
            if (suffix) nodes.push(document.createTextNode(suffix));
            badgeEl.replaceChildren(...nodes);
            if (badgeEl.dataset) badgeEl.dataset.badgeKey = wantKey;
          }
          rollCounterSlot(numEl, compactCount, unreadIncreased);
        } else {
          const nextText = `${prefix}${compactCount}${suffix}`;
          const nextHtml = `${esc(prefix)}<span class="sj-n">${compactCount}</span>${esc(suffix)}`;
          if (badgeEl.textContent !== nextText || badgeEl.innerHTML !== nextHtml) {
            badgeEl.textContent = nextText;
            badgeEl.innerHTML = nextHtml;
          }
          if (badgeEl.dataset) badgeEl.dataset.badgeKey = wantKey;
        }
        badgeEl.hidden = false;
      } else if (badgeMode === 2) {
        const wantKey = "2:" + curLang();
        if (typeof document?.createElement === "function" && typeof document?.createTextNode === "function" && typeof badgeEl.replaceChildren === "function") {
          let numEl = badgeEl.dataset?.badgeKey === wantKey ? badgeEl.querySelector?.(".sj-n") : null;
          if (!numEl) {
            rollCounterSlot(badgeEl, "", false);
            numEl = document.createElement("span");
            numEl.className = "sj-n";
            badgeEl.replaceChildren(numEl, document.createTextNode(tx("collie.unreadPillSuffix", " 未读")));
            if (badgeEl.dataset) badgeEl.dataset.badgeKey = wantKey;
          }
          rollCounterSlot(numEl, compactCount, unreadIncreased);
        } else {
          const unreadSuf = tx("collie.unreadPillSuffix", " 未读");
          const nextText = `${compactCount}${unreadSuf}`;
          const nextHtml = `<span class="sj-n">${compactCount}</span>${esc(unreadSuf)}`;
          if (badgeEl.textContent !== nextText || badgeEl.innerHTML !== nextHtml) {
            badgeEl.textContent = nextText;
            badgeEl.innerHTML = nextHtml;
          }
          if (badgeEl.dataset) badgeEl.dataset.badgeKey = wantKey;
        }
        badgeEl.hidden = false;
      } else {
        const oldNum = badgeEl.querySelector?.(".sj-n");
        if (oldNum) rollCounterSlot(oldNum, "", false);
        if (badgeEl.dataset) delete badgeEl.dataset.badgeKey;
        if (badgeMode === 1) {
          if (oldNum) { badgeEl.textContent = ""; badgeEl.innerHTML = ""; }
          rollCounterSlot(badgeEl, compactCount, unreadIncreased);
          if (typeof badgeEl.replaceChildren !== "function" && badgeEl.innerHTML !== compactCount) badgeEl.innerHTML = compactCount;
          badgeEl.hidden = false;
        } else {
          rollCounterSlot(badgeEl, "", false);
          if (badgeEl.textContent !== "") badgeEl.textContent = "";
          if (badgeEl.innerHTML !== "") badgeEl.innerHTML = "";
          badgeEl.hidden = true;
        }
      }
    }
    btn.classList.toggle("stage-unread", isPill);
    btn.classList.toggle("stage-unread-up", isUnreadReturn);
    btn.classList.toggle("has-unread", unreadCount > 0);
    if (btn.title !== ariaText) {
      btn.title = ariaText;
      btn.setAttribute("aria-label", ariaText);
    }
    if (visibleNow !== show) {
      setSuperJumpVisible(btn, show, sc, { immediate: !show && pendingOpen });
    }
    if (!show) {
      if (btn._jumpNudgeTimer) { clearTimeout(btn._jumpNudgeTimer); btn._jumpNudgeTimer = 0; }
      btn.classList.remove("nudge-a", "nudge-b");
    } else if (unreadIncreased && !prefersReducedMotion() && !document.hidden) {
      _jumpNudgeAlt = !_jumpNudgeAlt;
      btn.classList.remove("nudge-a", "nudge-b");
      btn.classList.add(_jumpNudgeAlt ? "nudge-a" : "nudge-b");
      if (btn._jumpNudgeTimer) clearTimeout(btn._jumpNudgeTimer);
      btn._jumpNudgeTimer = setTimeout(() => {
        btn._jumpNudgeTimer = 0;
        btn.classList.remove("nudge-a", "nudge-b");
      }, 280);
    }
  }
  function hasReachedSkippedUnreadAnchor(sc = viewScroller("collie"), box = $("#super-thread")) {
    if (!skippedUnreadReturn || !sc || !box || sc.clientHeight <= 0) return false;
    if (typeof sc.getBoundingClientRect !== "function") return false;
    const ret = skippedUnreadReturn;
    let el = ret.anchorId ? findUnreadRowEl(box, ret.anchorId) : null;
    if (!el) {
      const firstLiveN = entryIdNum(liveChatEntries()[0]?.id);
      if (ret.anchorId && firstLiveN > 0 && entryIdNum(ret.anchorId) < firstLiveN) return false;
      if (ret.unreadFirstId && ret.unreadFirstId !== ret.anchorId) {
        el = findUnreadRowEl(box, ret.unreadFirstId);
      }
      if (!el) el = $("#unread-sep", box);
    }
    if (!el || typeof el.getBoundingClientRect !== "function") return false;
    const sr = sc.getBoundingClientRect();
    const er = el.getBoundingClientRect();
    const maxTop = Math.max(0, sc.scrollHeight - sc.clientHeight);
    const effST = Math.min(sc.scrollTop, maxTop);
    const visTop = sc.scrollTop + (er.top - sr.top) - effST;
    return visTop >= -48;
  }
  function maybeScheduleReadAtBottom(opts = {}) {
    if (anchorWin || isMainChatObscuredForRead(true) || updateReloadPassiveReadPaused || skippedUnreadReturn) return;
    if (!opts?.fromUserAction && !isUserRecentlyActive()) return;
    if ((!unreadAnchorApplied && computeUnreadInfo().count > 0) || collieInitialAnchor?.mode === "unread") return;
    const latestId = latestPersistedEntryId();
    if (!latestId) return;
    if (entryIdNum(latestId) <= entryIdNum(readCursorId) && entryIdNum(latestId) <= entryIdNum(serverReadCursorId)) return;
    const sc = $("#super-thread")?.parentElement;
    if (!sc || sc.clientHeight <= 0) return;
    const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight;
    if (dist > AT_BOTTOM_PX) return;
    commitChatRead(latestId, opts);
    updateSuperJump();
  }
  let olderGuardUntil = 0, collieScrollDir = 0, collieLastST = 0;
  function maybeAdvanceReadByScroll(sc = viewScroller("collie")) {
    if (anchorWin || isMainChatObscuredForRead(true) || updateReloadPassiveReadPaused || collieInitialAnchor) return;
    if (!sc || sc.clientHeight <= 0 || performance.now() < programmaticScrollUntil || performance.now() < olderGuardUntil) return;
    if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ fromUserScroll: true });
    if (activeThreadRoot) return;
    if (skippedUnreadReturn) {
      if (!skippedUnreadReturn.returning && hasReachedSkippedUnreadAnchor(sc, $("#super-thread"))) {
        skippedUnreadReturn = null;
        updateSuperJump();
      }
      return;
    }
    const curN = entryIdNum(readCursorId);
    if (curN <= 0) return;
    const dist = sc.scrollHeight - sc.scrollTop - sc.clientHeight;
    if (dist <= AT_BOTTOM_PX) {
      maybeScheduleReadAtBottom({ fromUserAction: true });
      return;
    }
    if (collieScrollDir < 0) return;
    const unreadNow = computeUnreadInfo();
    if (!unreadNow.count) return;
    const box = $("#super-thread");
    if (!box) return;
    const msgs = box.querySelectorAll(".msg[data-id], .event[data-id]");
    if (!msgs || !msgs.length) return;
    const sr = sc.getBoundingClientRect();
    const cutoff = sr.top + 24;
    let lo = 0, hi = msgs.length - 1, passedIdx = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const mr = msgs[mid].getBoundingClientRect();
      if (mr.bottom <= cutoff) {
        passedIdx = mid;
        lo = mid + 1;
      } else {
        hi = mid - 1;
      }
    }
    if (passedIdx < 0) return;
    const all = chatEntries();
    const byId = new Map();
    for (let i = 0; i < all.length; i++) {
      if (all[i]?.id) byId.set(all[i].id, all[i]);
    }
    let advanceId = "";
    for (let i = passedIdx; i >= 0; i--) {
      const id = msgs[i]?.dataset?.id || "";
      const n = entryIdNum(id);
      if (n <= curN) break;
      const ent = byId.get(id);
      if (ent && isSubstantiveUnread(ent)) {
        advanceId = id;
        break;
      }
    }
    if (!advanceId) return;
    commitChatRead(advanceId);
    updateSuperJump();
    renderSide();
  }
  function scheduleScrollReadCheck(delayMs = 260) {
    clearScrollReadTimer();
    scrollReadTimer = setTimeout(() => {
      scrollReadTimer = 0;
      maybeAdvanceReadByScroll();
    }, delayMs);
  }

  const ADJACENT_RECEDE_MAX_MS = 5 * 60 * 1000;
  function findAdjacentRecedeTarget(list, userMsgIdx) {
    if (!Array.isArray(list) || userMsgIdx <= 0) return null;
    const u = list[userMsgIdx];
    if (!u || u.role !== "user" || u.re?.entry) return null;
    const byId = new Map();
    for (let i = 0; i < list.length; i++) {
      if (list[i]?.id) byId.set(list[i].id, list[i]);
    }
    const uTopic = effectiveEntryTopic(u, list, byId);
    for (let j = userMsgIdx - 1; j >= 0; j--) {
      const prev = list[j];
      if (!prev || prev.role === "event") continue;
      const prevTopic = effectiveEntryTopic(prev, list, byId);
      if (uTopic && topicsConflict(prevTopic, uTopic)) continue;
      if (prev.role !== "collie" || !prev.id) return null;
      if (prevTopic !== uTopic) return null;
      const hasOpts = Array.isArray(prev.options) && prev.options.some((o) => typeof o === "string" && o.trim());
      if (!hasOpts) return null;
      if (prev.pick && prev.pick.state) return null;
      if (dismissedLocal.has(prev.id) || pickedReplyOpts.has(prev.id)) return null;
      const prevAt = +new Date(prev.at) || 0;
      const uAt = +new Date(u.at) || Date.now();
      if (!prevAt) return null;
      const age = Math.max(0, uAt - prevAt);
      return age <= ADJACENT_RECEDE_MAX_MS ? prev : null;
    }
    return null;
  }
  function optimisticallyReceded(id, list = chatEntries()) {
    if (!id || !pendingSays.length || !Array.isArray(list) || !list.length) return false;
    for (let i = list.length - 1; i >= 0; i--) {
      const m = list[i];
      if (!m || !m._localId) continue;
      if (m.role !== "user" || m.re?.entry) continue;
      const hit = findAdjacentRecedeTarget(list, i);
      if (hit && hit.id === id) return true;
    }
    return false;
  }

  let older = [], olderMore = null, olderBusy = false, olderBgFetch = false, olderShowRow = false, olderRowTimer = 0;
  let anchorWin = null; // { entries, hasOlder, hasNewer, anchorId }
  let newerBusy = false, newerShowRow = false, newerRowTimer = 0;
  let tdEntries = [];
  const OLDER_TRIM_THRESHOLD = 250;
  const OLDER_TRIM_KEEP = 60;
  const ANCHOR_WIN_HALF = 120;
  const ANCHOR_WIN_PAGE = 80;
  const ANCHOR_WIN_MAX = 360;
  const ANCHOR_WIN_TRIM_TARGET = 320;
  const TD_CACHE_MAX = 480;
  let olderTrimTimer = 0;
  function cancelOlderTrimTimer() {
    if (olderTrimTimer) { clearTimeout(olderTrimTimer); olderTrimTimer = 0; }
  }
  function canTrimOlderAtBottom(sc = $("#super-thread")?.parentElement) {
    if (anchorWin || !older.length || view !== "collie" || !sc || !sc.isConnected || sc.clientHeight <= 0) return false;
    if (skippedUnreadReturn) return false;
    if (olderBusy || activeJump || flashEntry.until > Date.now() || collieLayoutLock || collieInitialAnchor) return false;
    if (activeCollieRestore && performance.now() < activeCollieRestore.until) return false;
    if (collieScrolling || collieRevealScrollActive || activeThreadRoot || openInlineDecisionId || superSearchOpen) return false;
    if (vvTransitioning || isKbFlipActive() || superComposing) return false;
    if (!isCollieNearBottom(sc)) return false;
    if (sessionUnreadMarkerId && older.some((e) => e?.id === sessionUnreadMarkerId) && computeUnreadInfo().count > 0) return false;
    return true;
  }
  function maybeTrimOlderAtBottom(sc = $("#super-thread")?.parentElement) {
    cancelOlderTrimTimer();
    if (!canTrimOlderAtBottom(sc)) return false;
    const supArr = sup.entries || [];
    const have = new Set();
    for (let i = 0; i < supArr.length; i++) if (supArr[i]?.id) have.add(supArr[i].id);
    const oldUnique = older.filter((e) => e?.id && !have.has(e.id));
    if (oldUnique.length + supArr.length <= OLDER_TRIM_THRESHOLD) return false;
    const keepOlder = Math.max(0, OLDER_TRIM_KEEP - supArr.length);
    if (oldUnique.length - keepOlder <= 0) return false;
    const distBefore = Math.max(0, sc.scrollHeight - sc.scrollTop - sc.clientHeight);
    const fromBottomBefore = sc.scrollHeight - sc.scrollTop;
    const wasStick = collieStickBottom;
    older = keepOlder > 0 ? oldUnique.slice(oldUnique.length - keepOlder) : [];
    olderMore = true;
    olderCommitChainLatch = false;
    cancelOlderRecheckRAF();
    tdEntries = [];
    _chatEntriesCache = null;
    _knownEntriesCache = null;
    _lastRenderedSuperEntries = null;
    tdRootFetchTried.clear();
    if (distBefore <= 1) {
      renderSuper({ noEnterAnim: true });
    } else {
      renderSuper({
        noEnterAnim: true,
        once: true,
        restore: { atBottom: false, useFromBottom: true, fromBottom: fromBottomBefore, scrollTop: sc.scrollTop },
      });
      if (wasStick) setCollieBottomStick(true);
    }
    captureViewScroll("collie", null, navCur);
    syncCollieResizeBaseline();
    return true;
  }
  function scheduleOlderTrimAtBottom(sc = $("#super-thread")?.parentElement, delayMs = 320) {
    cancelOlderTrimTimer();
    if (anchorWin || !older.length) return;
    const flashRemain = flashEntry.until > Date.now() ? (flashEntry.until - Date.now() + 40) : 0;
    olderTrimTimer = setTimeout(() => {
      olderTrimTimer = 0;
      maybeTrimOlderAtBottom(sc);
    }, Math.max(delayMs, flashRemain));
  }
  let _chatEntriesCache = null;
  let _knownEntriesCache = null;
  let _lastRenderedSuperEntries = null;
  function invalidateEntryCaches() {
    _chatEntriesCache = null;
    _knownEntriesCache = null;
  }
  function patchHistoryEntryField(id, patch) {
    if (!id) return;
    let changed = false;
    const patchArr = (arr) => {
      if (!arr || !arr.length) return arr;
      const idx = arr.findIndex((x) => x?.id === id);
      if (idx < 0) return arr;
      const next = arr.slice();
      next[idx] = { ...arr[idx], ...patch };
      changed = true;
      return next;
    };
    older = patchArr(older);
    if (anchorWin) anchorWin.entries = patchArr(anchorWin.entries);
    tdEntries = patchArr(tdEntries);
    if (changed) invalidateEntryCaches();
  }
  function mergeTdEntries(batch) {
    if (!Array.isArray(batch) || !batch.length) return false;
    const byId = new Map();
    for (let i = 0; i < tdEntries.length; i++) if (tdEntries[i]?.id) byId.set(tdEntries[i].id, tdEntries[i]);
    const prevSize = byId.size;
    for (let i = 0; i < batch.length; i++) if (batch[i]?.id) byId.set(batch[i].id, batch[i]);
    if (byId.size === prevSize) return false;
    const merged = [...byId.values()].sort((a, b) => entryIdNum(a.id) - entryIdNum(b.id));
    if (merged.length > TD_CACHE_MAX) {
      const keepIds = new Set(batch.map((e) => e?.id).filter(Boolean));
      const trimmed = [];
      let drop = merged.length - TD_CACHE_MAX;
      for (let i = 0; i < merged.length; i++) {
        if (drop > 0 && !keepIds.has(merged[i].id)) { drop--; continue; }
        trimmed.push(merged[i]);
      }
      tdEntries = trimmed.length > TD_CACHE_MAX ? trimmed.slice(trimmed.length - TD_CACHE_MAX) : trimmed;
    } else {
      tdEntries = merged;
    }
    _knownEntriesCache = null;
    return true;
  }
  function exitAnchorWindowToTail() {
    clearTimeout(newerRowTimer); newerRowTimer = 0; newerShowRow = false;
    clearTimeout(olderRowTimer); olderRowTimer = 0; olderShowRow = false;
    const hadHist = !!(anchorWin || older.length || sup.earlier);
    anchorWin = null;
    older = [];
    olderMore = hadHist ? true : (sup.earlier ? true : null);
    tdEntries = [];
    tdRootFetchTried.clear();
    invalidateEntryCaches();
    _lastRenderedSuperEntries = null;
  }
  function findChatEntryById(id) {
    if (!id) return null;
    const cur = chatEntries();
    for (let i = cur.length - 1; i >= 0; i--) {
      if (cur[i]?.id === id) return cur[i];
    }
    const known = allKnownEntries();
    if (known !== cur) {
      for (let i = known.length - 1; i >= 0; i--) {
        if (known[i]?.id === id) return known[i];
      }
    }
    if (_lastRenderedSuperEntries) {
      for (let i = _lastRenderedSuperEntries.length - 1; i >= 0; i--) {
        if (_lastRenderedSuperEntries[i]?.id === id) return _lastRenderedSuperEntries[i];
      }
    }
    return null;
  }
  function liveChatEntries() {
    const supArr = sup.entries || [];
    const delSig = pendingChatDeleteSig();
    if (!older.length && !pendingSays.length && !delSig) return supArr;
    if (pendingSays.length) {
      const have = new Set();
      const byClientId = new Map();
      for (let i = 0; i < supArr.length; i++) {
        const e = supArr[i];
        if (!e?.id) continue;
        have.add(e.id);
        if (e.client_msg_id) byClientId.set(e.client_msg_id, e.id);
      }
      const claimed = new Set();
      for (let i = pendingSays.length - 1; i >= 0; i--) {
        const m = pendingSays[i];
        if (m.id && have.has(m.id)) {
          claimed.add(m.id);
          rememberPromotedPending(m.id, m._localId);
          pendingSays.splice(i, 1);
          continue;
        }
        if (m.client_msg_id && byClientId.has(m.client_msg_id)) {
          const realId = byClientId.get(m.client_msg_id);
          m.id = realId;
          claimed.add(realId);
          rememberPromotedPending(realId, m._localId);
          pendingSays.splice(i, 1);
          continue;
        }
      }
      if (pendingSays.length) {
        for (let i = 0; i < pendingSays.length; i++) {
          const m = pendingSays[i];
          if (m.id) continue;
          const afterNum = m._afterNum || 0;
          const mRe = m.re?.entry || "";
          let hitId = "";
          for (let j = supArr.length - 1; j >= 0; j--) {
            const e = supArr[j];
            if (!e?.id) continue;
            if (afterNum > 0 && entryIdNum(e.id) <= afterNum) break;
            if (e.role !== "user" || e.client_msg_id || claimed.has(e.id)) continue;
            if (e.text === m.text && (e.re?.entry || "") === mRe) {
              hitId = e.id;
              break;
            }
          }
          if (hitId) {
            m.id = hitId;
            claimed.add(hitId);
            rememberPromotedPending(hitId, m._localId);
            pendingSays.splice(i, 1);
            i--;
          }
        }
      }
      if (!older.length && !pendingSays.length && !delSig) return supArr;
    }
    const oldArr = older;
    const pLen = pendingSays.length;
    const pKey = pLen ? pendingSays.map((m) => `${m._localId || ""}:${m.id || ""}:${m.client_msg_id || ""}:${m.text?.length || 0}`).join("|") : "";
    if (_chatEntriesCache &&
      _chatEntriesCache.supArr === supArr && _chatEntriesCache.supLen === supArr.length &&
      _chatEntriesCache.oldArr === oldArr && _chatEntriesCache.oldLen === oldArr.length &&
      _chatEntriesCache.pKey === pKey && _chatEntriesCache.delSig === delSig) {
      return _chatEntriesCache.out;
    }
    const have = new Set(supArr.map((e) => e.id));
    const old = oldArr.length ? oldArr.filter((e) => !have.has(e.id)) : [];
    const merged = old.length || pLen ? [...old, ...supArr, ...pendingSays] : supArr;
    const out = delSig ? merged.filter((e) => !e?.id || !isPendingChatDelete(e.id)) : merged;
    _chatEntriesCache = { supArr, supLen: supArr.length, oldArr, oldLen: oldArr.length, pKey, delSig, out };
    return out;
  }
  function chatEntries() {
    if (!anchorWin) return liveChatEntries();
    const delSig = pendingChatDeleteSig();
    if (!delSig) return anchorWin.entries;
    return (anchorWin.entries || []).filter((e) => !e?.id || !isPendingChatDelete(e.id));
  }
  function allKnownEntries() {
    const live = liveChatEntries();
    if (!anchorWin && !tdEntries.length) return live;
    const winArr = anchorWin?.entries || null;
    const tdArr = tdEntries;
    const delSig = pendingChatDeleteSig();
    if (_knownEntriesCache &&
      _knownEntriesCache.live === live && _knownEntriesCache.liveLen === live.length &&
      _knownEntriesCache.winArr === winArr && _knownEntriesCache.winLen === (winArr?.length || 0) &&
      _knownEntriesCache.tdArr === tdArr && _knownEntriesCache.tdLen === tdArr.length &&
      _knownEntriesCache.delSig === delSig) {
      return _knownEntriesCache.out;
    }
    const byId = new Map();
    const unsynced = [];
    const addList = (arr) => {
      if (!arr) return;
      for (let i = 0; i < arr.length; i++) {
        const e = arr[i];
        if (!e) continue;
        if (e.id && delSig && isPendingChatDelete(e.id)) continue;
        if (e.id) byId.set(e.id, e);
        else unsynced.push(e);
      }
    };
    addList(tdArr);
    addList(winArr);
    addList(live);
    const out = [...byId.values()].sort((a, b) => entryIdNum(a.id) - entryIdNum(b.id));
    if (unsynced.length) out.push(...unsynced);
    _knownEntriesCache = { live, liveLen: live.length, winArr, winLen: winArr?.length || 0, tdArr, tdLen: tdArr.length, delSig, out };
    return out;
  }
  const canLoadOlder = () => (anchorWin ? !!anchorWin.hasOlder : (olderMore ?? !!sup.earlier));
  const canLoadNewer = () => !!(anchorWin && anchorWin.hasNewer);
  function collectAnchorKeepIds(snap) {
    const out = [];
    const seen = new Set();
    const push = (id) => {
      if (typeof id !== "string" || !id || seen.has(id)) return;
      seen.add(id);
      out.push(id);
    };
    if (snap) {
      push(snap.anchorId);
      if (Array.isArray(snap.fallbackIds)) {
        for (let i = 0; i < snap.fallbackIds.length; i++) push(snap.fallbackIds[i]);
      }
      if (Array.isArray(snap.fallbacks)) {
        for (let i = 0; i < snap.fallbacks.length; i++) push(snap.fallbacks[i]?.id);
      }
    }
    return out;
  }
  function sliceWindowKeepingAnchor(entries, targetLen, keepIds, preferEnd = "head") {
    const n = entries.length;
    if (n <= targetLen) return { entries, trimmedHead: false, trimmedTail: false };
    let start = preferEnd === "tail" ? (n - targetLen) : 0;
    let end = start + targetLen;
    const ids = Array.isArray(keepIds) ? keepIds : (keepIds ? [keepIds] : []);
    let anchorIdx = -1;
    for (let k = 0; k < ids.length && anchorIdx < 0; k++) {
      const want = ids[k];
      if (!want) continue;
      for (let i = 0; i < n; i++) {
        if (entries[i]?.id === want) { anchorIdx = i; break; }
      }
    }
    if (anchorIdx >= 0) {
      const pad = Math.min(20, Math.floor(targetLen / 8));
      if (anchorIdx + pad >= end) {
        end = Math.min(n, Math.max(targetLen, anchorIdx + pad + 1));
        start = Math.max(0, end - targetLen);
      } else if (anchorIdx - pad < start) {
        start = Math.max(0, Math.min(n - targetLen, anchorIdx - pad));
        end = Math.min(n, start + targetLen);
      }
    }
    return {
      entries: entries.slice(start, end),
      trimmedHead: start > 0,
      trimmedTail: end < n,
    };
  }
  function tryReattachAnchorEntries(entries, hasOlder, hasNewer, mustKeep = "") {
    const supArr = sup.entries || [];
    const firstSupN = supArr.length ? entryIdNum(supArr[0]?.id) : 0;
    const lastWinN = entries.length ? entryIdNum(entries[entries.length - 1]?.id) : 0;
    const touchesLive = !hasNewer || (firstSupN > 0 && lastWinN >= firstSupN - 1);
    if (!touchesLive) return false;
    const supIds = new Set(supArr.map((e) => e?.id).filter(Boolean));
    let oldTail = entries.filter((e) => e?.id && !supIds.has(e.id));
    let nextMore = !!hasOlder;
    if (oldTail.length + supArr.length > ANCHOR_WIN_MAX) {
      const keepOld = Math.max(0, ANCHOR_WIN_TRIM_TARGET - supArr.length);
      const sliced = keepOld > 0 ? oldTail.slice(oldTail.length - keepOld) : [];
      const keepList = Array.isArray(mustKeep) ? mustKeep : (mustKeep ? [mustKeep] : []);
      let primaryKeep = "";
      for (let i = 0; i < keepList.length; i++) {
        const kid = keepList[i];
        if (kid && (supIds.has(kid) || entries.some((e) => e?.id === kid))) {
          primaryKeep = kid;
          break;
        }
      }
      if (primaryKeep && !supIds.has(primaryKeep) && !sliced.some((e) => e?.id === primaryKeep)) {
        return false;
      }
      oldTail = sliced;
      nextMore = true;
    }
    older = oldTail;
    olderMore = nextMore;
    anchorWin = null;
    invalidateEntryCaches();
    return true;
  }
  function showOlderRowIfAtTop(keepPos = true) {
    if (!olderBusy || olderShowRow || olderBgFetch || collieTouchActive || (collieTouchMomentum && collieScrolling)) return;
    const scroller = $("#super-thread")?.parentElement || null;
    if (scroller && (scroller.scrollTop < 0 || scroller.scrollTop > 80)) return;
    olderShowRow = true;
    const snap = keepPos && scroller
      ? (collieLayoutLock?.snap || { ...captureColliePos(scroller), useFromBottom: true })
      : null;
    renderSuper(snap ? { restore: snap, once: true } : undefined);
  }
  function commitOlderBatch(p) {
    if (!p) return false;
    const { batch, hasMoreOlder: initHasMore, inAnchor, keepPos, bgFetch, untilId, hadRow } = p;
    const scroller = $("#super-thread")?.parentElement || null;
    let added = false, trimmedBottom = false;
    let finalSnap = null;
    if (!(inAnchor && !anchorWin)) {
      let hasMoreOlder = !!initHasMore;
      if (keepPos && scroller) {
        const pos = captureColliePos(scroller);
        const anc = pos?.anchorId ? null : captureCollieAnchor(scroller);
        finalSnap = collieLayoutLock?.snap || {
          ...pos,
          atBottom: false,
          ...(anc || null),
          useFromBottom: true,
        };
      }
      const keepIds = collectAnchorKeepIds(finalSnap);
      if (anchorWin) {
        if (batch.length) {
          const seen = new Set(anchorWin.entries.map((x) => x?.id));
          const fresh = batch.filter((x) => x?.id && !seen.has(x.id));
          if (fresh.length) {
            let next = [...fresh, ...anchorWin.entries];
            if (next.length > ANCHOR_WIN_MAX) {
              const sliced = sliceWindowKeepingAnchor(next, ANCHOR_WIN_TRIM_TARGET, keepIds, "head");
              next = sliced.entries;
              if (sliced.trimmedTail) {
                anchorWin.hasNewer = true;
                trimmedBottom = true;
              }
              if (sliced.trimmedHead) hasMoreOlder = true;
            }
            anchorWin.entries = next;
            added = true;
          }
        }
        anchorWin.hasOlder = hasMoreOlder;
        olderMore = hasMoreOlder;
        invalidateEntryCaches();
      } else {
        if (batch.length) {
          const seen = new Set(older.map((x) => x?.id));
          const fresh = batch.filter((x) => x?.id && !seen.has(x.id));
          if (fresh.length) {
            older = [...fresh, ...older];
            added = true;
          }
        }
        olderMore = hasMoreOlder;
        if (!untilId && added && (older.length + (sup.entries?.length || 0)) > ANCHOR_WIN_MAX) {
          const combined = liveChatEntries().filter((e) => e?.id);
          const sliced = sliceWindowKeepingAnchor(combined, ANCHOR_WIN_TRIM_TARGET, keepIds, "head");
          if (sliced.trimmedTail) {
            anchorWin = {
              entries: sliced.entries,
              hasOlder: !!olderMore || sliced.trimmedHead,
              hasNewer: true,
              anchorId: keepIds[0] || "",
            };
            older = [];
            olderMore = anchorWin.hasOlder;
            trimmedBottom = true;
          } else if (sliced.trimmedHead) {
            const supIds = new Set((sup.entries || []).map((e) => e?.id).filter(Boolean));
            older = sliced.entries.filter((e) => e?.id && !supIds.has(e.id));
            olderMore = true;
          }
        }
        invalidateEntryCaches();
      }
    }
    if (!added && !hadRow) {
      return false;
    }
    if (finalSnap && trimmedBottom) finalSnap.useFromBottom = false;
    if (!finalSnap && keepPos && scroller) {
      finalSnap = collieLayoutLock?.snap || { ...captureColliePos(scroller), useFromBottom: !trimmedBottom };
    }
    const preST = scroller ? scroller.scrollTop : 0;
    if (added) {
      clearScrollReadTimer();
      olderGuardUntil = performance.now() + 800;
      collieScrollDir = -1;
      olderCommitChainLatch = true;
    }
    if (!bgFetch || added) {
      // Only play the top-edge entrance reveal when the user paused at the top
      // and actually saw the loading row; silent scroll prefetch must not fade
      // messages just above the viewport from opacity: 0.
      const earlierPrepend = added && !bgFetch && !!hadRow;
      renderSuper(finalSnap ? { restore: finalSnap, once: true, earlierPrepend } : { noEnterAnim: true, earlierPrepend });
    }
    if (scroller) {
      collieLastST = scroller.scrollTop;
      if (added) {
        olderCommitTop = scroller.scrollTop;
        if (finalSnap && (p.fromTouch || preST <= 80) && typeof requestAnimationFrame === "function") {
          cancelOlderRecheckRAF();
          const recheckSnap = finalSnap;
          olderRecheckRAF = requestAnimationFrame(() => {
            olderRecheckRAF = 0;
            if (view !== "collie" || collieTouchActive || activeJump || collieStickBottom || !scroller || scroller.clientHeight <= 0) return;
            applyCollieAnchor(scroller, recheckSnap);
            syncCollieContentAnchor(scroller, recheckSnap);
            collieLastST = scroller.scrollTop;
            olderCommitTop = scroller.scrollTop;
            updateSuperJump();
          });
        }
      }
    }
    return added;
  }
  function flushPendingOlderBatch(opts = null) {
    clearPendingOlderRetry();
    if (!pendingOlderCommit || view !== "collie") return false;
    const force = !!opts?.force;
    const sc = $("#super-thread")?.parentElement || null;
    if (!force) {
      if (collieTouchActive || (collieTouchMomentum && collieScrolling)) return false;
      if (sc && sc.scrollTop < 0) {
        schedulePendingOlderRetry(80);
        return false;
      }
      collieTouchMomentum = false;
    }
    const p = pendingOlderCommit;
    pendingOlderCommit = null;
    return commitOlderBatch(p);
  }
  function showNewerRowIfAtBottom(keepPos = true) {
    if (!newerBusy || newerShowRow || !anchorWin) return;
    const scroller = $("#super-thread")?.parentElement || null;
    if (scroller && scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight > 80) return;
    newerShowRow = true;
    const anc = keepPos && scroller ? captureCollieAnchor(scroller) : null;
    const snap = keepPos && scroller
      ? (collieLayoutLock?.snap || { atBottom: false, scrollTop: scroller.scrollTop, ...(anc || { anchorId: "", anchorOffset: 0 }) })
      : null;
    renderSuper(snap ? { restore: snap, once: true, noEnterAnim: true } : { noEnterAnim: true });
  }
  async function loadOlder(keepPos = true, untilId = "") {
    cancelOlderTrimTimer();
    if (pendingOlderCommit) {
      if (!untilId && keepPos) return false;
      flushPendingOlderBatch({ force: true });
    }
    const curList = chatEntries();
    const first = curList.find((e) => e?.id);
    if (olderBusy || newerBusy || !first) return false;
    const scroller = $("#super-thread")?.parentElement || null;
    const fromTouchStart = !!(collieTouchActive || collieTouchMomentum);
    const bgFetch = !!(keepPos && untilId);
    const inAnchor = !!anchorWin;
    olderBusy = true;
    olderBgFetch = bgFetch;
    olderShowRow = false;
    clearTimeout(olderRowTimer);
    olderRowTimer = 0;
    if (!bgFetch) {
      olderRowTimer = setTimeout(() => {
        olderRowTimer = 0;
        showOlderRowIfAtTop(keepPos);
      }, !scroller || scroller.scrollTop <= 40 ? 90 : 160);
    }
    let batch = null;
    let hasMoreOlder = false;
    let fetched = false;
    try {
      let url = `/api/super/earlier?before=${encodeURIComponent(first.id)}`;
      if (untilId) url += `&until=${encodeURIComponent(untilId)}`;
      const revision = sup.chat_revision;
      const r = await api(url);
      batch = r.entries || [];
      hasMoreOlder = batch.length ? !!(r.has_older ?? r.more) : false;
      fetched = revision === sup.chat_revision;
    } catch (e) { toast(e.message, "attn"); }
    clearTimeout(olderRowTimer);
    olderRowTimer = 0;
    const hadRow = olderShowRow;
    olderShowRow = false;
    olderBusy = false;
    olderBgFetch = false;
    if (!fetched) {
      if (hadRow) renderSuper({ noEnterAnim: true });
      return false;
    }
    const liveScroller = $("#super-thread")?.parentElement || scroller;
    const fromTouch = fromTouchStart || !!(collieTouchActive || collieTouchMomentum);
    const payload = { batch, hasMoreOlder, inAnchor, keepPos, bgFetch, untilId, hadRow, fromTouch };
    // Never prepend DOM nodes mid-rubber-band (scrollTop < 0), mid-touch-drag,
    // or mid-touch-momentum; stash and commit cleanly once settled at scrollTop >= 0.
    if (!untilId && keepPos && liveScroller
      && (liveScroller.scrollTop < 0 || collieTouchActive || (collieTouchMomentum && collieScrolling))) {
      pendingOlderCommit = payload;
      if (!collieTouchActive && !collieScrolling && liveScroller.scrollTop < 0) {
        schedulePendingOlderRetry(80);
      }
      return false;
    }
    return commitOlderBatch(payload);
  }
  async function loadNewer(keepPos = true) {
    if (!anchorWin || !anchorWin.hasNewer || newerBusy || olderBusy) return false;
    if (activeJump?.phase === "settling") cancelActiveJump();
    let last = null;
    for (let i = anchorWin.entries.length - 1; i >= 0; i--) {
      if (anchorWin.entries[i]?.id) { last = anchorWin.entries[i]; break; }
    }
    if (!last) return false;
    const scroller = $("#super-thread")?.parentElement || null;
    newerBusy = true;
    newerShowRow = false;
    clearTimeout(newerRowTimer);
    newerRowTimer = setTimeout(() => {
      newerRowTimer = 0;
      showNewerRowIfAtBottom(keepPos);
    }, !scroller || scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight <= 40 ? 90 : 160);
    let added = false, reattached = false;
    let finalSnap = null;
    try {
      const revision = sup.chat_revision;
      const r = await api(`/api/super/earlier?after=${encodeURIComponent(last.id)}&limit=${ANCHOR_WIN_PAGE}`);
      if (revision === sup.chat_revision && anchorWin) {
        const batch = r.entries || [];
        const hasMoreNewer = batch.length ? !!(r.has_newer ?? r.more) : false;
        if (keepPos && scroller) {
          const anc = captureCollieAnchor(scroller);
          finalSnap = collieLayoutLock?.snap || {
            atBottom: false,
            scrollTop: scroller.scrollTop,
            ...(anc || { anchorId: "", anchorOffset: 0 }),
          };
        }
        const keepIds = collectAnchorKeepIds(finalSnap);
        const seen = new Set(anchorWin.entries.map((x) => x?.id));
        const fresh = batch.filter((x) => x?.id && !seen.has(x.id));
        let next = fresh.length ? [...anchorWin.entries, ...fresh] : anchorWin.entries;
        if (fresh.length) added = true;
        if (tryReattachAnchorEntries(next, !!anchorWin.hasOlder, hasMoreNewer, keepIds)) {
          reattached = true;
          added = true;
        } else {
          let nextHasNewer = hasMoreNewer;
          if (next.length > ANCHOR_WIN_MAX) {
            const sliced = sliceWindowKeepingAnchor(next, ANCHOR_WIN_TRIM_TARGET, keepIds, "tail");
            next = sliced.entries;
            if (sliced.trimmedHead) anchorWin.hasOlder = true;
            if (sliced.trimmedTail) nextHasNewer = true;
          }
          anchorWin.entries = next;
          anchorWin.hasNewer = nextHasNewer;
          invalidateEntryCaches();
        }
      }
    } catch (e) { toast(e.message, "attn"); }
    clearTimeout(newerRowTimer);
    newerRowTimer = 0;
    const hadRow = newerShowRow;
    newerShowRow = false;
    newerBusy = false;
    if (!added && !hadRow) return false;
    renderSuper(finalSnap ? { restore: finalSnap, once: true, noEnterAnim: true } : { noEnterAnim: true });
    if (scroller) {
      collieLastST = scroller.scrollTop;
      if (reattached && isCollieNearBottom(scroller)) scheduleOlderTrimAtBottom(scroller, 320);
    }
    return added;
  }
  async function loadAnchorWindow(targetId, isCanceled) {
    if (!targetId || entryIdNum(targetId) <= 0) return false;
    while (olderBusy || newerBusy) {
      await new Promise((r) => setTimeout(r, 35));
      if (isCanceled?.()) return false;
    }
    if (isCanceled?.()) return false;
    clearPendingOlderRetry();
    cancelOlderRecheckRAF();
    pendingOlderCommit = null;
    olderCommitChainLatch = false;
    olderBusy = true;
    olderBgFetch = true;
    let ok = false;
    try {
      const revision = sup.chat_revision;
      const r = await api(`/api/super/earlier?anchor=${encodeURIComponent(targetId)}&win=${ANCHOR_WIN_HALF}`);
      if (revision !== sup.chat_revision || isCanceled?.()) return false;
      const batch = r.entries || [];
      const inPlaceEntries = Array.isArray(r.inplace_entries) ? r.inplace_entries : [];
      if (batch.length && batch.some((x) => x?.id === targetId)) {
        const hasOlder = !!(r.has_older ?? r.more);
        const hasNewer = !!r.has_newer;
        if (!tryReattachAnchorEntries(batch, hasOlder, hasNewer, targetId)) {
          anchorWin = { entries: batch, inPlaceEntries, hasOlder, hasNewer, anchorId: targetId };
          older = [];
          olderMore = hasOlder;
          invalidateEntryCaches();
        }
        ok = true;
      }
    } catch (e) { toast(e.message, "attn"); }
    finally {
      olderBusy = false;
      olderBgFetch = false;
    }
    if (ok && !isCanceled?.()) {
      clearScrollReadTimer();
      renderSuper({ noEnterAnim: true });
    }
    return ok;
  }
  const entrySelector = (id) => {
    const eid = CSS.escape(id);
    return `#v-collie .msg[data-id="${eid}"], #v-collie .event[data-id="${eid}"], #v-collie .msg-worker-row[data-id="${eid}"]`;
  };
  let flashClearTimer = 0;
  function clearJumpFlashes() {
    if (flashClearTimer) { clearTimeout(flashClearTimer); flashClearTimer = 0; }
    if (typeof document?.querySelectorAll !== "function") return;
    for (const el of document.querySelectorAll("#v-collie .msg.flash, #v-collie .event.flash, #v-collie .msg-worker-row.flash, #v-collie .inplace-receipt.flash, #v-collie .reply-receipt.flash, #v-collie .rf-row.flash")) {
      el.classList.remove("flash");
    }
  }
  function findJumpSubReceipt(hit, sourceId, targetId) {
    if (!hit || !sourceId || sourceId === targetId) return null;
    const subSel = `.inplace-receipt[data-focus-msg="${CSS.escape(sourceId)}"]`;
    const inHit = typeof hit.querySelector === "function" ? hit.querySelector(subSel) : null;
    if (inHit) return inHit;
    const row = typeof hit.closest === "function" ? hit.closest(".mine") : null;
    return row && typeof row.querySelector === "function" ? row.querySelector(subSel) : null;
  }
  function triggerJumpFlash(targetId, sourceId = "", opts = {}) {
    if (!targetId) return;
    const sel = entrySelector(targetId);
    const hit = document.querySelector(sel);
    if (!hit) return;
    const sameAlready = hit.classList.contains("flash");
    clearJumpFlashes();
    flashEntry = { id: targetId, sourceId: sourceId || "", until: Date.now() + 1400 };
    if (sameAlready) void hit.offsetWidth;
    hit.classList.add("flash");
    if (sourceId && sourceId !== targetId && typeof hit.querySelector === "function") {
      const sub = findJumpSubReceipt(hit, sourceId, targetId)
        || hit.querySelector(".reply-receipt");
      if (sub) sub.classList.add("flash");
    }
    if (opts?.focus) {
      if (hit.tagName !== "A" && !hit.hasAttribute("tabindex")) hit.setAttribute("tabindex", "-1");
      hit.focus({ preventScroll: true });
    }
    flashClearTimer = setTimeout(() => {
      flashClearTimer = 0;
      if (flashEntry.id === targetId && Date.now() >= flashEntry.until) {
        clearJumpFlashes();
      }
    }, 1450);
  }
  function cancelActiveJump() {
    superJumpHiding = false;
    const j = activeJump;
    if (!j) return;
    activeJump = null;
    if (j.raf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(j.raf);
    if (j.timer) clearTimeout(j.timer);
    if (j.quietTimer) clearTimeout(j.quietTimer);
    if (j.ro) try { j.ro.disconnect(); } catch {}
    if (j.vv && j.onVV) {
      try {
        j.vv.removeEventListener("resize", j.onVV);
        j.vv.removeEventListener("scroll", j.onVV);
      } catch {}
    }
    if (j.box && j.onMedia) {
      try {
        j.box.removeEventListener("load", j.onMedia, true);
        j.box.removeEventListener("error", j.onMedia, true);
      } catch {}
    }
    if (j.onWinResize) {
      try { removeEventListener("resize", j.onWinResize); } catch {}
    }
  }
  function abortJumpOnUserScroll() {
    const wasReturning = !!skippedUnreadReturn?.returning;
    if (activeJump || performance.now() < programmaticScrollUntil || superJumpHiding || wasReturning) {
      const wasHiding = superJumpHiding;
      cancelActiveJump();
      jumpSeq++;
      programmaticScrollUntil = 0;
      if (wasReturning && skippedUnreadReturn) {
        const sc = viewScroller("collie");
        if (view === "collie" && !anchorWin && sc && hasReachedSkippedUnreadAnchor(sc, $("#super-thread"))) {
          skippedUnreadReturn = null;
        } else {
          skippedUnreadReturn.returning = false;
        }
      }
      if (wasHiding || wasReturning) updateSuperJump();
    }
  }
  function computeCenteredJumpTop(sc, rect, sr, ch, maxTop) {
    const rawTop = sc.scrollTop + (rect.top - sr.top);
    const topPad = 24;
    const bottomReserve = ch >= 260 ? 48 : 16;
    const availH = Math.max(40, ch - topPad - bottomReserve);
    let topOffset;
    if (rect.height >= availH) {
      topOffset = topPad;
    } else {
      const centerOffset = (ch - rect.height) / 2;
      const maxUnobstructedTop = ch - bottomReserve - rect.height;
      topOffset = Math.max(topPad, Math.min(centerOffset, maxUnobstructedTop));
    }
    return Math.max(0, Math.min(maxTop, rawTop - topOffset));
  }
  function measureJumpTargetTop(sc, el, sourceId = "", targetId = "") {
    const sr = sc.getBoundingClientRect();
    const mr = el.getBoundingClientRect();
    const ch = sc.clientHeight || sr.height || 0;
    const maxTop = Math.max(0, sc.scrollHeight - ch);
    const topPad = 24;
    const bottomReserve = ch >= 260 ? 48 : 16;
    const availH = Math.max(40, ch - topPad - bottomReserve);
    const parentWant = computeCenteredJumpTop(sc, mr, sr, ch, maxTop);
    const sub = findJumpSubReceipt(el, sourceId, targetId);
    if (sub && typeof sub.getBoundingClientRect === "function") {
      const subR = sub.getBoundingClientRect();
      const inHit = typeof el.contains === "function" ? el.contains(sub) : true;
      const host = inHit ? el : (typeof el.closest === "function" ? el.closest(".mine") : null) || el;
      const hostR = host === el ? mr : host.getBoundingClientRect();
      const hostBottom = Math.max(mr.bottom, hostR?.bottom ?? mr.bottom);
      const validSubRect = !!(subR && subR.height > 0 && subR.top >= mr.top - 1 && subR.bottom <= hostBottom + 4);
      if (validSubRect) {
        const subRawTop = sc.scrollTop + (subR.top - sr.top);
        const subScreenTop = subRawTop - parentWant;
        const subScreenBottom = subScreenTop + subR.height;
        if (mr.height >= availH || subScreenBottom > ch - bottomReserve || subScreenTop < topPad) {
          return computeCenteredJumpTop(sc, subR, sr, ch, maxTop);
        }
      }
    }
    return parentWant;
  }
  function hasPendingJumpRichNear(el) {
    if (!el || typeof el.closest !== "function") return false;
    let row = el.closest(".say, .mine") || el;
    const pendingSel = ".rv-mermaid.is-pending, .rv-svg.is-pending, .md-math-pending, .rv-html-card.is-pending, .att-video-card:not(.is-ready), img.is-img-loading, .thumb:not(.broken) img:not([src])";
    const MIN_STEPS = 24;
    const MIN_ABOVE_PX = 1200;
    const MAX_STEPS = 120;
    let coveredAbove = 0;
    let measuredAnyAbove = false;
    for (let steps = 0; row && steps < MAX_STEPS; steps++) {
      if (steps > MIN_STEPS && (!measuredAnyAbove || coveredAbove >= MIN_ABOVE_PX)) break;
      if (typeof row.querySelector === "function") {
        if (row.querySelector(pendingSel)) return true;
        if (typeof row.querySelectorAll === "function") {
          const imgs = row.querySelectorAll("img[src]");
          for (let i = 0; i < imgs.length; i++) {
            if (imgs[i]?.complete === false) return true;
          }
        }
      }
      if (steps > 0) {
        const rectH = typeof row.getBoundingClientRect === "function" ? row.getBoundingClientRect().height : 0;
        const h = rectH > 0 ? rectH : (typeof row.offsetHeight === "number" ? row.offsetHeight : 0);
        if (h > 0) {
          coveredAbove += h;
          measuredAnyAbove = true;
        }
      }
      row = row.previousElementSibling;
    }
    return false;
  }
  function beginJumpSettle(sc, box, targetId, sourceId, seq, opts = {}) {
    const expectKbDismiss = !!opts.expectKbDismiss;
    const minQuietMs = expectKbDismiss ? 520 : 280;
    const baseMaxMs = expectKbDismiss ? 1800 : 1600;
    const sel = entrySelector(targetId);
    const j = activeJump && activeJump.seq === seq ? activeJump : null;
    if (!j || !sc || !box) return;
    j.phase = "settling";
    j.targetId = targetId;
    j.sourceId = sourceId;
    j.box = box;
    j.lastSH = sc.scrollHeight;
    j.lastCH = sc.clientHeight;
    j.lastSRTop = typeof sc.getBoundingClientRect === "function" ? sc.getBoundingClientRect().top : 0;
    j.rearmedFlash = false;
    j.corrCount = 0;
    j.consecCorrSign = 0;
    j.lastCorrSign = 0;
    j.reversals = 0;
    const MAX_SETTLE_CORRECTIONS = 6;
    const maxCapMs = Math.max(baseMaxMs, expectKbDismiss ? 2600 : 2200);
    const startAt = performance.now();
    const hardCapAt = startAt + maxCapMs;

    const isKbStillDismissing = () => {
      if (!expectKbDismiss) return false;
      const curVV = window.visualViewport;
      const winH = typeof innerHeight === "number" ? innerHeight : 0;
      const vvH = (curVV && typeof curVV.height === "number" && curVV.height > 0) ? curVV.height : winH;
      const vvShrunk = !staleVVUntilNextFocus && winH > 0 && (winH - vvH > 80);
      const vhShrunk = lastFH > 0 && lastVHNum > 0 && (lastFH - lastVHNum > 80);
      return !!(vvTransitioning || kbBlurResetTimer || kbBlurFollowupTimer || vvShrunk || vhShrunk || lastKI > 0);
    };

    const finish = (skipAdjust = false) => {
      if (activeJump !== j) return;
      if (seq === jumpSeq && view === "collie" && sc.isConnected) {
        if (isKbFlipActive()) clearKbFlip();
        if (!skipAdjust) {
          const hit = document.querySelector(sel);
          if (hit) {
            const want = measureJumpTargetTop(sc, hit, sourceId, targetId);
            const drift = Math.abs(want - sc.scrollTop);
            if (drift > 2) {
              markProgrammaticScroll(180);
              sc.scrollTop = want;
              noteCollieProgScrollPos(sc, false);
              if (drift > 32 && !j.rearmedFlash) {
                j.rearmedFlash = true;
                triggerJumpFlash(targetId, sourceId, { focus: false });
              }
            }
          }
        }
        captureViewScroll("collie", null, navCur);
        updateSuperJump();
      }
      cancelActiveJump();
      if (seq === jumpSeq && view === "collie") syncCollieResizeBaseline();
    };

    const armQuiet = (delay = minQuietMs) => {
      if (activeJump !== j) return;
      if (j.quietTimer) clearTimeout(j.quietTimer);
      j.quietTimer = setTimeout(() => {
        j.quietTimer = 0;
        if (activeJump !== j) return;
        const now = performance.now();
        const hit = document.querySelector(sel);
        const stillBusy = vvTransitioning || isKbStillDismissing() || (hit && hasPendingJumpRichNear(hit));
        if (stillBusy && now < hardCapAt - 80) {
          armQuiet(240);
          return;
        }
        finish();
      }, delay);
    };

    const runCheck = () => {
      j.raf = 0;
      if (activeJump !== j || seq !== jumpSeq || view !== "collie" || !sc.isConnected) {
        cancelActiveJump();
        return;
      }
      if (isKbFlipActive()) clearKbFlip();
      const hit = document.querySelector(sel);
      if (!hit) return;
      const sh = sc.scrollHeight;
      const ch = sc.clientHeight;
      const srTop = typeof sc.getBoundingClientRect === "function" ? sc.getBoundingClientRect().top : 0;
      const st = sc.scrollTop;
      const want = measureJumpTargetTop(sc, hit, sourceId, targetId);
      const delta = want - st;
      const drift = Math.abs(delta);
      const viewportChanged = ch !== j.lastCH || Math.abs(srTop - j.lastSRTop) > 1;
      const geomChanged = sh !== j.lastSH || viewportChanged;
      j.lastSH = sh;
      j.lastCH = ch;
      j.lastSRTop = srTop;
      if (viewportChanged) {
        j.consecCorrSign = 0;
        j.lastCorrSign = 0;
        j.reversals = 0;
      }
      if (drift > 2) {
        const sign = delta > 0 ? 1 : -1;
        const kbDismissing = isKbStillDismissing();
        const consecReversed = !viewportChanged && !kbDismissing && j.consecCorrSign !== 0 && sign !== j.consecCorrSign;
        if (!viewportChanged && !kbDismissing && j.lastCorrSign !== 0 && sign !== j.lastCorrSign) j.reversals++;
        if (consecReversed || (!kbDismissing && j.reversals >= 2) || (!viewportChanged && j.corrCount >= MAX_SETTLE_CORRECTIONS)) {
          finish(true);
          return;
        }
        if (!viewportChanged) {
          j.corrCount++;
          j.consecCorrSign = sign;
          j.lastCorrSign = sign;
        }
        markProgrammaticScroll(200);
        sc.scrollTop = want;
        noteCollieProgScrollPos(sc, false);
        captureViewScroll("collie", null, navCur);
        updateSuperJump();
        if (drift > 32 && !j.rearmedFlash) {
          j.rearmedFlash = true;
          triggerJumpFlash(targetId, sourceId, { focus: false });
        }
        armQuiet(minQuietMs);
        if (typeof requestAnimationFrame === "function" && performance.now() < hardCapAt) {
          j.raf = requestAnimationFrame(runCheck);
        }
      } else {
        j.consecCorrSign = 0;
        if (geomChanged) {
          captureViewScroll("collie", null, navCur);
          updateSuperJump();
          armQuiet(minQuietMs);
        }
      }
    };

    const scheduleRecheck = () => {
      if (activeJump !== j || seq !== jumpSeq) return;
      armQuiet(minQuietMs);
      if (typeof requestAnimationFrame === "function") {
        if (!j.raf) j.raf = requestAnimationFrame(runCheck);
      } else {
        runCheck();
      }
    };
    j.scheduleRecheck = scheduleRecheck;

    if (typeof ResizeObserver === "function") {
      j.ro = new ResizeObserver(scheduleRecheck);
      try { j.ro.observe(box); } catch {}
      try { j.ro.observe(sc); } catch {}
    }
    const vv = window.visualViewport;
    if (vv && typeof vv.addEventListener === "function") {
      j.vv = vv;
      j.onVV = scheduleRecheck;
      vv.addEventListener("resize", j.onVV);
      vv.addEventListener("scroll", j.onVV);
    }
    j.onWinResize = scheduleRecheck;
    if (typeof addEventListener === "function") {
      addEventListener("resize", j.onWinResize, { passive: true });
    }
    j.onMedia = (ev) => {
      if (ev?.target?.tagName === "IMG") scheduleRecheck();
    };
    box.addEventListener?.("load", j.onMedia, true);
    box.addEventListener?.("error", j.onMedia, true);

    const initTimerMs = expectKbDismiss
      ? maxCapMs
      : (baseMaxMs + (hasPendingJumpRichNear(document.querySelector(sel)) ? 600 : 0));
    j.timer = setTimeout(finish, initTimerMs);
    armQuiet(minQuietMs);
    if (typeof requestAnimationFrame === "function") {
      j.raf = requestAnimationFrame(() => {
        j.raf = 0;
        runCheck();
        if (activeJump === j && !j.raf) j.raf = requestAnimationFrame(runCheck);
      });
    } else {
      runCheck();
    }
  }
  function resolveVisibleEntryId(id, allEntries = chatEntries()) {
    if (!id) return "";
    const byId = new Map();
    for (let i = 0; i < (allEntries?.length || 0); i++) {
      const x = allEntries[i];
      if (x?.id) byId.set(x.id, x);
    }
    let cur = id;
    const seen = new Set();
    while (cur && !seen.has(cur)) {
      seen.add(cur);
      const ent = byId.get(cur);
      if (!ent) return cur;
      if (ent.in_place && ent.re?.entry) {
        cur = ent.re.entry;
        continue;
      }
      return cur;
    }
    return id;
  }
  async function jumpToEntry(id, opts) {
    const rawId = id || "";
    const sourceId = opts?.sourceId || rawId;
    let targetId = resolveVisibleEntryId(opts?.targetId || rawId, allKnownEntries());
    if (!targetId) return;
    const seq = ++jumpSeq;
    ScrollController.prepareForJump({ flushParked: true });
    pendingOpen = false;
    renderPendingBar();
    drawerShell().dismissOverlaysForJump();
    activeJump = {
      seq,
      sourceId,
      targetId,
      phase: "loading",
      raf: 0,
      timer: 0,
      quietTimer: 0,
      ro: null,
      vv: null,
      onVV: null,
      box: null,
      onMedia: null,
      onWinResize: null,
      scheduleRecheck: null,
    };

    const resolveAndFind = () => {
      const entries = chatEntries();
      const known = allKnownEntries();
      let nextId = resolveVisibleEntryId(targetId, known);
      if (nextId === targetId && sourceId && sourceId !== targetId) {
        const fromSrc = resolveVisibleEntryId(sourceId, known);
        if (fromSrc && fromSrc !== sourceId) nextId = fromSrc;
      }
      if (nextId && nextId !== targetId) {
        targetId = nextId;
        if (activeJump?.seq === seq) activeJump.targetId = targetId;
      }
      const curSel = entrySelector(targetId);
      return { el: document.querySelector(curSel), entries, sel: curSel };
    };

    let found = resolveAndFind();
    let m = found.el;
    let sel = found.sel;
    let switchedWindow = false;
    if (!m && anchorWin && (sup.entries || []).some((x) => x?.id === targetId)) {
      exitAnchorWindowToTail();
      renderSuper({ noEnterAnim: true });
      switchedWindow = true;
      found = resolveAndFind();
      m = found.el;
      sel = found.sel;
    }
    let guards = 0;
    while (!m && entryIdNum(targetId) > 0 && (anchorWin ? (anchorWin.hasOlder || anchorWin.hasNewer) : canLoadOlder()) && guards++ < 4) {
      if (seq !== jumpSeq) return;
      found = resolveAndFind();
      m = found.el;
      sel = found.sel;
      if (m) break;
      if (found.entries.some((x) => x?.id === targetId)) break;
      const prevTargetId = targetId;
      const ok = await loadAnchorWindow(targetId, () => seq !== jumpSeq);
      if (seq !== jumpSeq) return;
      if (ok) switchedWindow = true;
      found = resolveAndFind();
      m = found.el;
      sel = found.sel;
      if (m) break;
      if (!ok && targetId === prevTargetId) break;
    }
    if (seq !== jumpSeq) return;
    if (!m) {
      cancelActiveJump();
      toast(tx("collie.msgTooOld", "这条消息太早了，已经不在这里"));
      return;
    }
    ScrollController.releaseBottomStick({ cancelRAF: true });
    const box = $("#super-thread");
    const sc = box?.parentElement;
    if (!sc) { cancelActiveJump(); return; }
    if (isKbFlipActive()) clearKbFlip();
    if (activeJump?.seq === seq) activeJump.phase = "scrolling";
    if (switchedWindow || opts?.expectKbDismiss) {
      const want0 = measureJumpTargetTop(sc, m, sourceId, targetId);
      markProgrammaticScroll(240);
      if (typeof sc.scrollTo === "function") sc.scrollTo({ top: want0, behavior: "auto" });
      else sc.scrollTop = want0;
      noteCollieProgScrollPos(sc, false);
      if (!prefersReducedMotion() && typeof requestAnimationFrame === "function") {
        await new Promise((resolve) => requestAnimationFrame(() => resolve()));
        if (seq !== jumpSeq) return;
        if (isKbFlipActive()) clearKbFlip();
        const landed = document.querySelector(sel) || m;
        if (landed) {
          const want1 = measureJumpTargetTop(sc, landed, sourceId, targetId);
          if (Math.abs(want1 - sc.scrollTop) > 2) {
            markProgrammaticScroll(200);
            if (typeof sc.scrollTo === "function") sc.scrollTo({ top: want1, behavior: "auto" });
            else sc.scrollTop = want1;
            noteCollieProgScrollPos(sc, false);
          }
        }
      }
    } else {
      const want = measureJumpTargetTop(sc, m, sourceId, targetId);
      await smartScrollCollie(sc, want, {
        isCanceled: () => seq !== jumpSeq,
        remeasureTarget: () => {
          if (isKbFlipActive()) clearKbFlip();
          const cur = document.querySelector(sel);
          return cur ? measureJumpTargetTop(sc, cur, sourceId, targetId) : null;
        },
      });
      if (seq !== jumpSeq) return;
      if (isKbFlipActive()) clearKbFlip();
      const settledHit = document.querySelector(sel);
      if (settledHit) {
        const want2 = measureJumpTargetTop(sc, settledHit, sourceId, targetId);
        if (Math.abs(want2 - sc.scrollTop) > 2) {
          markProgrammaticScroll(200);
          sc.scrollTop = want2;
          noteCollieProgScrollPos(sc, false);
        }
      }
    }
    captureViewScroll("collie", null, navCur);
    updateSuperJump();
    if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ fromUserScroll: true });
    if (seq !== jumpSeq) return;
    triggerJumpFlash(targetId, sourceId, opts);
    beginJumpSettle(sc, box, targetId, sourceId, seq, opts);
  }
  async function jumpToWorkerEvent(worker, beforeId, opts) {
    if (!worker) return;
    const seq = ++jumpSeq;
    ScrollController.prepareForJump();
    pendingOpen = false;
    renderPendingBar();
    activeJump = { seq, sourceId: "", targetId: "", phase: "loading" };
    const findTarget = () => {
      const all = chatEntries();
      const stop = beforeId ? all.findIndex((x) => x.id === beforeId) : all.length;
      const end = stop >= 0 ? stop - 1 : all.length - 1;
      for (let i = end; i >= 0; i--) {
        const x = all[i];
        if (x.role !== "event" || x.ref !== worker || !x.id) continue;
        if (isHiddenSuperEntry(x)) continue;
        return x.id;
      }
      return "";
    };
    let id = findTarget();
    let guards = 0;
    while (!id && canLoadOlder() && guards++ < 40) {
      while (olderBusy) await new Promise((r) => setTimeout(r, 35));
      if (seq !== jumpSeq) return;
      id = findTarget();
      if (id) break;
      const ok = await loadOlder(false);
      if (seq !== jumpSeq) return;
      id = findTarget();
      if (!ok) break;
    }
    if (seq !== jumpSeq) return;
    if (!id) {
      cancelActiveJump();
      if (typeof openWorkerDrawer === "function") {
        openWorkerDrawer({ worker });
        return;
      }
      toast(tx("collie.recTooOld", "这条记录太早了，已经不在这里"));
      return;
    }
    await jumpToEntry(id, opts);
  }

  const USER_FOLD_MIN_LINES = 14;
  const USER_FOLD_MIN_CHARS = 900;
  const USER_FOLD_COLS = 72;
  const USER_FOLD_EXPANDED_MAX = 200;
  const expandedUserFoldKeys = new Set();
  function userMsgDisplayText(raw) {
    const s = String(raw || "");
    if (!s.includes("](")) return s;
    let out = "";
    const n = s.length;
    for (let i = 0; i < n; ) {
      if (s[i] === "[") {
        let j = i + 1;
        let closeBracket = -1;
        while (j < n) {
          const ch = s[j];
          if (ch === "\n" || ch === "\r") break;
          if (ch === "\\" && j + 1 < n && (s[j + 1] === "[" || s[j + 1] === "]")) {
            j += 2;
            continue;
          }
          if (ch === "[") break;
          if (ch === "]") {
            closeBracket = j;
            break;
          }
          j++;
        }
        if (closeBracket > i + 1 && closeBracket + 1 < n && s[closeBracket + 1] === "(") {
          let k = closeBracket + 2;
          let depth = 1;
          let closeParen = -1;
          while (k < n) {
            const ch = s[k];
            if (ch === "\n" || ch === "\r" || ch === " " || ch === "\t") break;
            if (ch === "(") depth++;
            else if (ch === ")") {
              depth--;
              if (depth === 0) {
                closeParen = k;
                break;
              }
            }
            k++;
          }
          if (closeParen > closeBracket + 2) {
            const rawUrl = s.slice(closeBracket + 2, closeParen).replace(/[\u0000-\u001f\u007f]+/g, "").trim();
            if (/^https?:\/\/[^\/\s]/i.test(rawUrl) && !/[\s<>"]/.test(rawUrl)) {
              let valid = false;
              try {
                const u = new URL(rawUrl);
                valid = (u.protocol === "http:" || u.protocol === "https:") && !!u.hostname;
              } catch {}
              if (valid) {
                const label = s.slice(i + 1, closeBracket).replace(/\\([\[\]])/g, "$1");
                if (label.trim()) {
                  out += label;
                  i = closeParen + 1;
                  continue;
                }
              }
            }
          }
        }
      }
      out += s[i];
      i++;
    }
    return out;
  }
  function estimateUserMsgLinesFromDisplay(display) {
    const s = String(display || "").replace(/\r\n?/g, "\n");
    if (!s) return 0;
    const lines = s.split("\n");
    let total = 0;
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      if (!line.length) { total += 1; continue; }
      let cols = 0;
      for (let j = 0; j < line.length; j++) cols += line.charCodeAt(j) > 0x7f ? 1.9 : 1;
      total += Math.max(1, Math.ceil(cols / USER_FOLD_COLS));
      if (total >= USER_FOLD_MIN_LINES) return total;
    }
    return total;
  }
  function estimateUserMsgLines(raw) {
    return estimateUserMsgLinesFromDisplay(userMsgDisplayText(raw));
  }
  function shouldFoldUserMessage(raw) {
    const s = userMsgDisplayText(raw);
    if (!s) return false;
    return s.length >= USER_FOLD_MIN_CHARS || estimateUserMsgLinesFromDisplay(s) >= USER_FOLD_MIN_LINES;
  }
  function renderUserMsgBubbleHtml(parts, idTitleAttrs, foldKey) {
    if (!shouldFoldUserMessage(parts?.bodyRaw)) {
      return `<div class="msg user" ${idTitleAttrs}>${parts.textHtml}</div>`;
    }
    const fk = String(foldKey || "");
    const expanded = !!(fk && expandedUserFoldKeys.has(fk));
    const bodyId = "uf-" + richVisualHash(fk || parts.bodyRaw);
    return `<div class="msg user is-user-fold${expanded ? " is-expanded" : ""}" ${idTitleAttrs} data-fold-key="${esc(fk)}"><div class="uf-body" id="${esc(bodyId)}">${parts.textHtml}</div><button type="button" class="uf-toggle" data-user-fold aria-expanded="${expanded ? "true" : "false"}" aria-controls="${esc(bodyId)}"><span class="uf-more">${esc(tx("collie.userMsgExpand", "展开全文"))}</span><span class="uf-less">${esc(tx("collie.userMsgCollapse", "收起"))}</span><svg viewBox="0 0 16 16" aria-hidden="true"><path d="M4.25 6.25L8 10l3.75-3.75"/></svg></button></div>`;
  }
  function setUserMsgFoldExpanded(msg, expanded, opts = {}) {
    if (!msg || !msg.classList?.contains("is-user-fold")) return false;
    const want = !!expanded;
    const was = msg.classList.contains("is-expanded");
    const btn = msg.querySelector?.("[data-user-fold]") || null;
    if (want === was) {
      btn?.setAttribute?.("aria-expanded", want ? "true" : "false");
      return false;
    }
    const sc = msg.closest?.(".viewer.chatbg") || (view === "collie" ? viewScroller("collie") : null);
    const canAnchor = !opts.skipScrollAnchor && sc && sc.clientHeight > 0
      && typeof sc.getBoundingClientRect === "function"
      && typeof msg.getBoundingClientRect === "function";
    const sr = canAnchor ? sc.getBoundingClientRect() : null;
    const msgTop0 = canAnchor ? msg.getBoundingClientRect().top : 0;
    const btnTop0 = canAnchor && typeof btn?.getBoundingClientRect === "function" ? btn.getBoundingClientRect().top : null;
    const topVisible = canAnchor && sr && msgTop0 >= sr.top + 8;

    msg.classList.toggle("is-expanded", want);
    btn?.setAttribute?.("aria-expanded", want ? "true" : "false");
    const fk = msg.dataset?.foldKey || msg.dataset?.id || "";
    if (fk) {
      if (want) {
        if (expandedUserFoldKeys.size >= USER_FOLD_EXPANDED_MAX) {
          const oldest = expandedUserFoldKeys.values().next().value;
          if (oldest !== undefined) expandedUserFoldKeys.delete(oldest);
        }
        expandedUserFoldKeys.add(fk);
      } else {
        expandedUserFoldKeys.delete(fk);
      }
    }
    clearTimeout(msg._ufAnimTimer);
    msg._ufAnimTimer = 0;
    msg.classList.remove("is-just-expanded", "is-just-collapsed");
    if (!opts.noAnim && !prefersReducedMotion()) {
      const cls = want ? "is-just-expanded" : "is-just-collapsed";
      msg.classList.add(cls);
      msg._ufAnimTimer = setTimeout(() => {
        msg._ufAnimTimer = 0;
        msg.classList.remove(cls);
      }, want ? 190 : 150);
    }
    if (canAnchor && sr && sr.height > 0) {
      const msgAfter = msg.getBoundingClientRect();
      let dy = 0;
      if (want || topVisible) {
        dy = msgAfter.top - msgTop0;
      } else {
        const btnAfter = typeof btn?.getBoundingClientRect === "function" ? btn.getBoundingClientRect() : null;
        const btnOff = btnAfter ? (btnAfter.top - msgAfter.top) : 0;
        const desiredTop = typeof btnTop0 === "number" ? (btnTop0 - btnOff) : (sr.top + 16);
        const maxTop = Math.max(sr.top + 16, sr.bottom - (msgAfter.height || 0) - 12);
        const targetTop = Math.max(sr.top + 16, Math.min(maxTop, desiredTop));
        dy = msgAfter.top - targetTop;
      }
      if (Math.abs(dy) > 0.5) {
        markProgrammaticScroll(120);
        sc.scrollTop += dy;
      }
      const nearBot = isCollieNearBottom(sc);
      noteCollieProgScrollPos(sc, nearBot);
      updateSuperJump();
      captureViewScroll("collie", null, navCur);
      syncCollieResizeBaseline();
    }
    return true;
  }
  if (typeof document !== "undefined" && typeof document.addEventListener === "function") {
    document.addEventListener("click", (ev) => {
      const btn = ev.target?.closest?.("[data-user-fold]");
      if (!btn) return;
      const msg = btn.closest?.(".msg.user.is-user-fold");
      if (!msg) return;
      ev.preventDefault();
      setUserMsgFoldExpanded(msg, !msg.classList.contains("is-expanded"));
    });
    document.addEventListener("focusin", (ev) => {
      const body = ev.target?.closest?.(".msg.user.is-user-fold:not(.is-expanded) .uf-body");
      if (!body) return;
      const msg = body.closest?.(".msg.user.is-user-fold");
      if (msg) setUserMsgFoldExpanded(msg, true);
    });
  }


