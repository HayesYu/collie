  // ───────────────────────────── Super-Chat Render Sub-Renderers (hoisted functions, zero TDZ)
  function syncSuperWorkingRow(wk, st, r, allEntries, opts, ctx) {
    const rawBusyInfo = resolveSuperBusy(r, allEntries, opts || {});
    const busyInfo = (ctx.drawerSideBySide || anchorWin) ? null : rawBusyInfo;
    const busy = busyInfo?.text || null;
    const busyChanged = (busy || "") !== ctx.prevBusy;
    if (busyChanged) ctx.ensureLiveAnchor();
    st.hidden = !!busy;
    let keepWkLeaving = false;
    if (busy) {
      if (superSilentAckLeaveTimer) { clearTimeout(superSilentAckLeaveTimer); superSilentAckLeaveTimer = 0; }
      cancelSuperSilentAckCollapse(wk);
      const isSilentAckFlash = busyInfo.phase === "silent-ack";
      if (wk.className !== busyInfo.cls) wk.className = busyInfo.cls;
      if (wk.getAttribute?.("role") !== "status") {
        wk.setAttribute?.("role", "status");
        wk.setAttribute?.("aria-live", "polite");
        wk.setAttribute?.("aria-atomic", "true");
      }
      const syncSilentAckPaw = (wrapEl) => {
        if (!wrapEl) return;
        const curPaw = wrapEl.querySelector?.(".ack-paw, .react-svg");
        if (isSilentAckFlash) {
          const wantIconHtml = busyInfo.iconHtml || ICON_SILENT_PAW;
          const wantKind = busyInfo.reactKind || "ack";
          if (!curPaw || curPaw.dataset?.wkReact !== wantKind) {
            if (curPaw && curPaw.parentNode === wrapEl) wrapEl.removeChild(curPaw);
            const pawNode = parseSuperNode(wantIconHtml);
            const textNode = wrapEl.querySelector?.(".wk-t");
            if (pawNode) {
              if (pawNode.dataset) pawNode.dataset.wkReact = wantKind;
              if (textNode && textNode.parentNode === wrapEl) wrapEl.insertBefore(pawNode, textNode);
              else wrapEl.insertBefore(pawNode, wrapEl.firstElementChild || null);
            }
          }
        } else if (curPaw && curPaw.parentNode === wrapEl) {
          wrapEl.removeChild(curPaw);
        }
      };
      const effectivePrev = wk._swapTargetText || ctx.prevBusy;
      const curTextEl = ctx.wasWorking ? wk.querySelector?.(".wk-t") : null;
      if (curTextEl) {
        const swapTarget = curTextEl.parentElement?.classList?.contains?.("wk-wrap") ? curTextEl.parentElement : curTextEl;
        syncSilentAckPaw(swapTarget);
      }
      if (busy !== effectivePrev) {
        if (curTextEl) {
          const swapTarget = curTextEl.parentElement?.classList?.contains?.("wk-wrap") ? curTextEl.parentElement : curTextEl;
          if (wk._swapRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(wk._swapRAF); wk._swapRAF = 0; }
          if (wk._swapTimer) { clearTimeout(wk._swapTimer); wk._swapTimer = 0; }
          if (wk._swapOutTimer) { clearTimeout(wk._swapOutTimer); wk._swapOutTimer = 0; }
          wk._swapTargetText = "";
          if (opts?.wkRotate && !opts?.immediate && view === "collie" && !document.hidden && !prefersReducedMotion()) {
            wk._swapTargetText = busy;
            swapTarget.classList?.remove("is-swap");
            swapTarget.classList?.add("is-swap-out");
            wk._swapOutTimer = setTimeout(() => {
              wk._swapOutTimer = 0;
              const nextText = wk._swapTargetText;
              wk._swapTargetText = "";
              if (!nextText || wk.hidden) {
                swapTarget.classList?.remove("is-swap-out");
                return;
              }
              curTextEl.textContent = nextText;
              swapTarget.classList?.remove("is-swap-out");
            }, SUPER_WK_FADE_MS);
          } else {
            swapTarget.classList?.remove("is-swap-out");
            curTextEl.textContent = busy;
            const inEnterDelay = !!(wk._enterDelayUntil && performance.now() < wk._enterDelayUntil);
            if (!inEnterDelay && view === "collie" && !document.hidden && !prefersReducedMotion()) {
              swapTarget.classList?.remove("is-swap");
              const armSwap = () => {
                wk._swapRAF = 0;
                swapTarget.classList?.add("is-swap");
                wk._swapTimer = setTimeout(() => {
                  wk._swapTimer = 0;
                  swapTarget.classList?.remove("is-swap");
                }, 280);
              };
              if (typeof requestAnimationFrame === "function") {
                wk._swapRAF = requestAnimationFrame(armSwap);
              } else {
                armSwap();
              }
            }
          }
        } else {
          wk._swapTargetText = "";
          const flashIconHtml = isSilentAckFlash ? (busyInfo.iconHtml || ICON_SILENT_PAW) : "";
          wk.innerHTML = `<span class="avatar">${collieAvatarImgHTML()}</span><span class="wk-wrap">${flashIconHtml}<span class="wk-t">${esc(busy)}</span></span>`;
        }
      }
      if (!ctx.wasWorking) {
        if (view === "collie" && !document.hidden && !prefersReducedMotion()) {
          const enterDelay = busyInfo.enterDelay || "";
          wk._enterDelayUntil = enterDelay === "pick" ? performance.now() + 140 : 0;
          if (wk.dataset) {
            wk.dataset.entering = "1";
            if (enterDelay) wk.dataset.enterDelay = enterDelay;
            else delete wk.dataset.enterDelay;
          }
          if (wk._enterTimer) clearTimeout(wk._enterTimer);
          wk._enterTimer = setTimeout(() => {
            wk._enterTimer = 0;
            wk._enterDelayUntil = 0;
            if (wk.dataset) {
              delete wk.dataset.entering;
              delete wk.dataset.enterDelay;
            }
          }, enterDelay === "pick" ? 680 : 540);
        } else {
          wk._enterDelayUntil = 0;
          if (wk.dataset) {
            delete wk.dataset.entering;
            delete wk.dataset.enterDelay;
          }
        }
      }
      if (busyInfo.rotating) scheduleSuperWorkingRotate();
      else stopSuperWorkingRotate();
    } else {
      stopSuperWorkingRotate();
      if (wk._enterTimer) { clearTimeout(wk._enterTimer); wk._enterTimer = 0; }
      wk._enterDelayUntil = 0;
      if (wk._swapTimer) { clearTimeout(wk._swapTimer); wk._swapTimer = 0; }
      if (wk._swapOutTimer) { clearTimeout(wk._swapOutTimer); wk._swapOutTimer = 0; }
      if (wk._swapRAF && typeof cancelAnimationFrame === "function") { cancelAnimationFrame(wk._swapRAF); wk._swapRAF = 0; }
      wk._swapTargetText = "";
      if (wk.dataset) {
        delete wk.dataset.entering;
        delete wk.dataset.enterDelay;
      }
      wk.querySelector?.(".wk-wrap.is-swap")?.classList?.remove("is-swap");
      wk.querySelector?.(".wk-wrap.is-swap-out")?.classList?.remove("is-swap-out");
      if (superSilentAckCollapsing) {
        // A smooth row collapse is already running: keep the row mounted until it lands.
        keepWkLeaving = true;
      } else if (opts?.silentAckDone && ctx.wasSilentAck && view === "collie" && !document.hidden && !prefersReducedMotion()) {
        keepWkLeaving = true;
        wk.classList?.add("is-ack-leaving");
        if (superSilentAckLeaveTimer) clearTimeout(superSilentAckLeaveTimer);
        superSilentAckLeaveTimer = setTimeout(() => {
          superSilentAckLeaveTimer = 0;
          // Collapse the row box smoothly instead of hard-hiding it: a single-frame
          // hidden=true drops the whole row height (and shifts the pinned transcript).
          superSilentAckCollapsing = true;
          wk.style?.setProperty?.("--ack-collapse-h", Math.max(0, Number(wk.offsetHeight) || 0) + "px");
          wk.classList?.add("is-ack-collapsing");
          void wk.offsetHeight; // flush the starting height so the transition has a from-value
          wk.classList?.add("is-ack-collapsed");
          if (superSilentAckCollapseTimer) clearTimeout(superSilentAckCollapseTimer);
          superSilentAckCollapseTimer = setTimeout(() => {
            superSilentAckCollapseTimer = 0;
            superSilentAckCollapsing = false;
            wk.classList?.remove("is-ack-leaving", "is-ack-flash", "is-ack-collapsing", "is-ack-collapsed");
            wk.style?.removeProperty?.("--ack-collapse-h");
            wk.querySelector?.(".ack-paw, .react-svg")?.remove?.();
            wk.hidden = true;
          }, SUPER_SILENT_ACK_COLLAPSE_MS + 20);
        }, SUPER_SILENT_ACK_LEAVE_MS);
      } else {
        if (superSilentAckLeaveTimer) { clearTimeout(superSilentAckLeaveTimer); superSilentAckLeaveTimer = 0; }
        wk.classList?.remove("is-ack-leaving", "is-ack-flash");
      }
    }
    const willShowWk = !!busy || keepWkLeaving;
    if (wk.hidden && willShowWk && typeof ctx.onBeforeWorkingShow === "function") {
      ctx.onBeforeWorkingShow();
    }
    wk.hidden = !willShowWk;
    return { busy, busyChanged };
  }

  function syncSuperChrome(r, allEntries, wk, opts, ctx) {
    setText($("#router-kind"), KIND_LABEL[r.kind] || r.kind || "");
    const st = $("#router-status");
    const stCls = "status " + collieDot(r.status);
    if (st.className !== stCls) st.className = stCls;
    const stText = r.replied
      ? tx("collie.st.wrapping", "在收尾")
      : (r.turn_kind === "background" && (r.status === "working" || r.status === "waiting" || r.status === "starting")
        ? tx("collie.head.background", "后台处理中")
        : collieStatus(r.status));
    setHTML(st, `<span class="dot ${esc(collieDot(r.status))}"></span>${esc(stText)}`);
    const { busy, busyChanged } = syncSuperWorkingRow(wk, st, r, allEntries, opts, ctx);
    setText($("#router-queue"), sup.paused ? tx("collie.paused", "已暂停投递") : routerQueued() ? tx("collie.queued", "{n} 条排队中", { n: routerQueued() }) : "");
    const cx = $("#router-ctx");
    setText(cx, r.handover ? tx("collie.handover", "正在交接记忆…") : r.alive && r.context ? tx("collie.ctx", "上下文 {pct}%", { pct: r.context }) : "");
    cx.classList.toggle("warn", !!r.handover || (!!r.alive && Number(r.context) >= 75));
    const cxTitle = r.rotate_at > 0 ? tx("collie.ctxTitleAuto", "用到 {pct}% 时，Collie 会把要记住的事写进 memory/，然后换一个新会话", { pct: r.rotate_at }) : tx("collie.ctxTitleOff", "自动换会话已关闭（自动化 → 设置）");
    if (cx.title !== cxTitle) cx.title = cxTitle;
    renderRouterModel(r);
    renderCollieHead(r);
    const topBarChanged = renderRouterPendingBars(ctx.ensureLiveAnchor);
    if (topBarChanged) scheduleCollieLayoutBatch({ topHeight: true });
    const pauseLabel = sup.paused ? tx("collie.menuResume", "恢复投递") : tx("collie.menuPause", "暂停投递");
    $$('[data-act="pause"]').forEach((b) => setText(b, pauseLabel));
    if (view === "collie" && !cachePreAuth) renderTarget();
    return { busy, busyChanged, topBarChanged };
  }

  function syncSuperUnreadAndThreads(allEntries, knownEntries, isEmptyChat, { shouldApplyUnreadAnchor, atBottom }) {
    let curThreadInfo = { threads: new Map(), allThreads: new Map(), msgToRoot: new Map(), allMsgToRoot: new Map() };
    let knownThreadInfo = curThreadInfo;
    if (!isEmptyChat) {
      const unreadNow = computeUnreadInfo(liveChatEntries(), readCursorId);
      const curN = entryIdNum(readCursorId), markN = entryIdNum(sessionUnreadMarkerId);
      const markerStale = !sessionUnreadMarkerId || (curN > 0 && markN <= curN);
      if (shouldApplyUnreadAnchor) {
        sessionUnreadMarkerId = resolveInitialUnreadMarker(unreadNow.firstUnreadId, liveChatEntries());
      } else if (!sessionUnreadMarkerId && preservedUpdateUnreadMarkerId && liveChatEntries().some((e) => e?.id === preservedUpdateUnreadMarkerId)) {
        sessionUnreadMarkerId = resolveInitialUnreadMarker(unreadNow.firstUnreadId, liveChatEntries());
      } else if (unreadNow.firstUnreadId && markN > 0 && entryIdNum(unreadNow.firstUnreadId) < markN) {
        sessionUnreadMarkerId = unreadNow.firstUnreadId;
      } else if (markerStale && (!atBottom || isMainOverlayBlocked() || isWindowUnfocused() || updateReloadPassiveReadPaused || !isUserRecentlyActive() || !!skippedUnreadReturn) && unreadNow.firstUnreadId) {
        sessionUnreadMarkerId = unreadNow.firstUnreadId;
      }
      curThreadInfo = computeReplyThreads(allEntries);
      knownThreadInfo = knownEntries === allEntries ? curThreadInfo : computeReplyThreads(knownEntries);
      if (activeThreadRoot && !knownThreadInfo.allThreads.has(activeThreadRoot) && activeThreadAnchor) {
        const migrated = knownThreadInfo.allMsgToRoot.get(activeThreadAnchor);
        if (migrated && knownThreadInfo.allThreads.has(migrated)) {
          if (tdDraftRoot === activeThreadRoot) tdDraftRoot = migrated;
          activeThreadRoot = migrated;
        }
      }
    }
    return { curThreadInfo, knownThreadInfo };
  }

  function computeSuperBodyKey({ isEmptyChat, allEntries, msgCtx, curDayStamp, pendList, pinList, onbActiveNow, routerAuthErr, routerRegionErr }) {
    return [
      curLang(),
      isEmptyChat ? "E" : "L",
      entriesFingerprint(allEntries),
      msgCtx.sig,
      sessionUnreadMarkerId || "",
      olderShowRow ? 1 : 0,
      anchorWin ? 1 : 0,
      newerShowRow ? 1 : 0,
      curDayStamp,
      sup.hasPending ? 1 : 0,
      pendList.map((p) => `${p.id}:${pendingKindOf(p)}`).join(","),
      pinList.map((p) => p.id).join(","),
      dismissedLocal.size ? [...dismissedLocal].join(",") : "",
      pickedReplyOpts.size ? [...pickedReplyOpts.entries()].map(([k, v]) => `${k}:${v.sending ? 1 : 0}:${v.state || "picked"}:${v.inPlace ? 1 : 0}:${v.text}`).join(",") : "",
      openInlineDecisionId || "",
      replyTo?.mode === "supplement" ? (replyTo.entry || "") : "",
      inlineDraftDotsFingerprint(),
      clapLocalFingerprint(),
      downvoteLocalFingerprint(),
      pendingChatDeleteSig(),
      delegateDecisionPrefSig(),
      superThreadWorkerFingerprint(),
      superAsksGen,
      onbActiveNow ? onbBodyPart() : "onb-off",
      routerAuthErr ? `${routerAuthErr.code}:${routerAuthErr.reason || ""}:${routerAuthErr.kind || ""}:${routerAuthErr.login_cmd || ""}:${routerAuthErr.at || ""}` : "",
      routerRegionErr ? `${routerRegionErr.code}:${routerRegionErr.kind || ""}:${routerRegionErr.at || ""}` : "",
      shouldShowMobileNudge() ? 1 : 0,
      morningNudge.status || "",
    ].join("|");
  }

  function indexSuperInPlaceReceipts(allEntries, ...extraLists) {
    const map = new Map();
    const seen = new Set();
    const scan = (list) => {
      if (!Array.isArray(list)) return;
      for (let ii = 0; ii < list.length; ii++) {
        const x = list[ii];
        if (!x || x.role !== "user" || !x.in_place || !x.re?.entry) continue;
        const dedupKey = x.id || x._localId || "";
        if (dedupKey) {
          if (seen.has(dedupKey)) continue;
          seen.add(dedupKey);
        }
        let arr = map.get(x.re.entry);
        if (!arr) { arr = []; map.set(x.re.entry, arr); }
        arr.push(x);
      }
    };
    scan(allEntries);
    for (let i = 0; i < extraLists.length; i++) scan(extraLists[i]);
    for (const arr of map.values()) {
      if (arr.length > 1) {
        arr.sort((a, b) => (entryIdNum(a?.id) || Number.MAX_SAFE_INTEGER) - (entryIdNum(b?.id) || Number.MAX_SAFE_INTEGER));
      }
    }
    return map;
  }

  function renderSuperInPlaceReceipts(e, eKey, inPlaceByTarget, threadInfo, knownThreadInfo = threadInfo) {
    const list = e?.id ? inPlaceByTarget.get(e.id) : null;
    if (!list || !list.length) return "";
    let shown = list;
    if (e.role === "collie" && Array.isArray(e.options) && e.options.length > 0) {
      const localPick = pickedReplyOpts.get(e.id);
      const pickText = (localPick?.inPlace ? localPick.text : e.pick?.in_place ? e.pick.text : "").trim();
      const pickNorm = receiptSummaryText(pickText);
      let skipped = false;
      shown = list.filter((r) => {
        if (!skipped && pickNorm && receiptSummaryText(r.text) === pickNorm) {
          skipped = true;
          return false;
        }
        return true;
      });
    }
    if (!shown.length) return "";
    const lbl = tx("collie.receiptInPlace", "已回复：");
    return `<div class="inplace-receipts">${shown.map((r) => {
      const rk = entryKey(r);
      const replyRoot = (rk && (knownThreadInfo?.allMsgToRoot?.get(rk) || threadInfo.allMsgToRoot.get(rk)))
        || knownThreadInfo?.allMsgToRoot?.get(eKey)
        || threadInfo.allMsgToRoot.get(eKey)
        || r.id
        || e.id;
      const full = threadEntryPlainText(r).trim() || plainLine(r.text || "");
      const sum = plainLine(full);
      const atStr = r.at ? hhmm(r.at) : "";
      const rMs = r.id ? (sup.msg_states?.[r.id] || null) : null;
      const rState = rMs?.state || "";
      const rReason = rMs?.reason || "";
      const rProcCls = rState === "processing"
        ? (rReason === "retrying" ? " is-processing is-retrying" : " is-processing")
        : rState === "queued" ? " is-queued" : "";
      const rStateAttr = (rState === "processing" || rState === "queued")
        ? ` data-msg-state="${esc(rState)}"${rReason ? ` data-msg-reason="${esc(rReason)}"` : ""}`
        : "";
      const btnHtml = `<button type="button" class="inplace-receipt${r.pending ? " is-sending" : ""}${rProcCls}"${rStateAttr} data-open-thread="${esc(replyRoot)}" data-focus-msg="${esc(rk)}" title="${esc(full)}">${ICON_RECEIPT_PAW}<span class="ir-lbl">${esc(lbl)}</span><span class="ir-val">${esc(sum)}</span>${atStr ? `<span class="ir-time">· ${esc(atStr)}</span>` : ""}<span class="ir-chev" aria-hidden="true">${ICON_RE_CHEV}</span></button>`;
      const rxList = normalizeEntryReactions(r);
      if (rxList.length > 0) {
        const rxHtml = renderReceiptReactionSlotHtml(r.id || rk, rxList, { silentAck: !!r.silent_ack, busy: msgActionInFlight.has("ask:" + (r.id || "")) });
        return `<div class="inplace-receipt-row has-reaction" data-focus-msg="${esc(rk)}">${btnHtml}${rxHtml}</div>`;
      }
      return btnHtml;
    }).join("")}</div>`;
  }

  function findWorkerEventBeforeEntry(allEntries, worker, idx) {
    if (!worker) return "";
    for (let j = idx - 1; j >= 0; j--) {
      const p = allEntries[j];
      if (p.role !== "event" || p.ref !== worker || !p.id) continue;
      if (isHiddenSuperEntry(p)) continue;
      return p.id;
    }
    return "";
  }

  function quoteWorkerLabel(q, workerByNameMap) {
    const wn = typeof q?.worker === "string" ? q.worker.trim() : "";
    const who = typeof q?.who === "string" ? q.who.trim() : "";
    if (!wn) return who;
    if (who && who !== wn) return who;
    const w = workerByNameMap?.get?.(wn) || null;
    const wLbl = typeof w?.label === "string" ? w.label.trim() : "";
    return wLbl || who || wn;
  }

  function buildSuperQuoteInfo(q, k, idx, tr, trTh, allEntries, threadInfo, knownThreadInfo, opts = null) {
    const synthesizedTopic = !!opts?.synthesizedTopic;
    const workerByNameMap = opts?.workerByNameMap || null;
    const targetId = q.entry || (q.worker ? findWorkerEventBeforeEntry(allEntries, q.worker, idx) : "");
    const isWorkerQuote = !synthesizedTopic && !!(q.worker || threadInfo.workerReportOf?.has(k) || knownThreadInfo.workerReportOf?.has(k)
      || (targetId && (threadInfo.byId.get(targetId)?.role === "event" || knownThreadInfo.byId.get(targetId)?.role === "event")));
    const hasNamedTopic = !!(trTh && trTh.topic);
    const openRoot = trTh && (
      (trTh.totalCount >= 2 && (!isWorkerQuote || hasNamedTopic))
      || (!isWorkerQuote && synthesizedTopic && hasNamedTopic)
    ) ? tr : "";
    const effectiveTargetId = (openRoot && isWorkerQuote && !q.entry) ? "" : targetId;
    const topicTitle = openRoot
      ? (trTh.title || trTh.topic || "").trim()
      : (hasNamedTopic ? (trTh.topic || "").trim() : "");
    const totalCount = openRoot ? trTh.totalCount : 0;
    const hasExplicitTopic = !!(hasNamedTopic && topicTitle);
    const workerLabel = isWorkerQuote ? quoteWorkerLabel(q, workerByNameMap) : "";
    const isExcerpt = !!q.excerpt;
    return {
      q,
      targetId: effectiveTargetId,
      isWorkerQuote,
      isExcerpt,
      synthesizedTopic,
      openRoot,
      topicTitle,
      totalCount,
      hasExplicitTopic,
      workerLabel,
      fullTitle: openRoot ? (trTh.fullTitle || "") : "",
      sig: `${effectiveTargetId}|${openRoot}|${topicTitle}|${totalCount}|${hasExplicitTopic ? 1 : 0}|${isExcerpt ? 1 : 0}|${workerLabel}|${q.who || ""}|${q.worker || ""}|${q.text || ""}`,
    };
  }

  function analyzeSuperQuote(e, idx, afterTimeSep, st) {
    const {
      allEntries, threadInfo, knownThreadInfo, entryById, renderedVisibleKeys, workerByNameMap,
      prev, prevCollieInfo, lastUser, sinceUser, lastEvent, lastEventId, lastCollie, sinceCollie, lastTalkRoot,
    } = st;
    const k = entryKey(e);
    const tr = k ? (threadInfo.allMsgToRoot.get(k) || "") : "";
    const trTh = tr ? threadInfo.allThreads.get(tr) : null;
    const knownTr = k && knownThreadInfo !== threadInfo ? (knownThreadInfo.allMsgToRoot.get(k) || "") : "";
    const knownTh = knownTr ? knownThreadInfo.allThreads.get(knownTr) : null;
    const useKnown = !!(knownTh && knownTh.totalCount > (trTh?.totalCount || 0));
    const effectiveTr = useKnown ? knownTr : tr;
    const effectiveTh = useKnown ? knownTh : trTh;
    const quoteEntrySig = `${e.role || ""}|${e.at || ""}|${e.re?.entry || ""}|${e.re?.worker || ""}|${e.re?.who || ""}|${e.re?.excerpt ? 1 : 0}|${e.re?.text || ""}|${e.topic || ""}`;
    const retainSticky = () => {
      const sticky = k ? stickyRenderedQuotes.get(k) : null;
      if (!sticky || sticky.entrySig !== quoteEntrySig || !sticky.qi) return null;
      const prevQi = sticky.qi;
      if ((!prevQi.isWorkerQuote || effectiveTh?.topic) && effectiveTh && (effectiveTh.totalCount >= 2 || (!prevQi.isWorkerQuote && prevQi.synthesizedTopic && effectiveTh.topic))) {
        const nextQi = buildSuperQuoteInfo(prevQi.q, k, idx, effectiveTr, effectiveTh, allEntries, threadInfo, knownThreadInfo, {
          synthesizedTopic: !!prevQi.synthesizedTopic,
          workerByNameMap,
        });
        recordStickyQuote(k, quoteEntrySig, nextQi);
        return nextQi;
      }
      return prevQi;
    };
    const synthesizeTopicQuote = ({ allowUntaggedMulti = false } = {}) => {
      const eligible = (th) => !!(th && (th.topic || (allowUntaggedMulti && th.totalCount >= 2)));
      const synTh = eligible(effectiveTh) ? effectiveTh
        : eligible(trTh) ? trTh
        : eligible(knownTh) ? knownTh : null;
      const synTr = synTh === knownTh ? knownTr : tr;
      if (!synTh) return null;
      const allowSep = afterTimeSep && e.role !== "user";
      const sameTopic = !!(lastTalkRoot && (lastTalkRoot === tr || (synTr && lastTalkRoot === synTr)));
      if (!allowSep && sameTopic) return null;
      let pos = synTh.list.indexOf(e);
      if (pos < 0 && k) pos = synTh.list.findIndex((x) => entryKey(x) === k);
      const hasPriorInTh = pos > 0 || (pos === 0 && !!synTh.missingRoot);
      if (!hasPriorInTh) {
        if (e.role !== "collie" || !synTh.topic || !lastTalkRoot || sameTopic) return null;
      }
      return { q: { entry: "", who: "", text: "" }, synTr, synTh };
    };
    let q = e.re;
    let synthesizedTopic = false;
    let quoteTr = effectiveTr || tr;
    let quoteTh = effectiveTh || trTh;
    if (!q) {
      const syn = synthesizeTopicQuote();
      if (!syn) return retainSticky();
      q = syn.q;
      quoteTr = syn.synTr || quoteTr;
      quoteTh = syn.synTh || quoteTh;
      synthesizedTopic = true;
    } else {
      const qEnt = q.entry ? (entryById.get(q.entry) || threadInfo.byId.get(q.entry) || knownThreadInfo.byId.get(q.entry)) : null;
      // Suppress redundant raw worker-report top quote bars now that worker reports are hidden from main chat,
      // while falling back to a normal topic header when switching topics or after a time separator.
      if (e.role === "collie" && qEnt && workerReportEvent(qEnt)) {
        const syn = synthesizeTopicQuote({ allowUntaggedMulti: true });
        if (!syn) return retainSticky();
        q = syn.q;
        quoteTr = syn.synTr || quoteTr;
        quoteTh = syn.synTh || quoteTh;
        synthesizedTopic = true;
      } else {
        const targetVisible = !!(q.entry && renderedVisibleKeys.has(q.entry));
        const workerTargetVisible = !!(!q.entry && q.worker && q.worker === lastEvent && lastEventId && renderedVisibleKeys.has(lastEventId));
        if (!q.excerpt) {
          if (targetVisible && e.role === "user" && q.entry && ((q.entry === lastCollie && !sinceCollie) || (q.entry === lastUser && !sinceUser))) return retainSticky();
          if (!afterTimeSep) {
            if (targetVisible && q.entry && q.entry === lastUser && !sinceUser) return retainSticky();
            if (targetVisible && e.role === "collie" && q.entry && q.entry === lastUser && prev === "collie" && prevCollieInfo?.re?.entry === q.entry) return retainSticky();
            if (targetVisible && q.entry && q.entry === lastCollie && !sinceCollie) return retainSticky();
            if (targetVisible && q.entry && q.entry === lastEventId) return retainSticky();
            if (workerTargetVisible) return retainSticky();
          }
        }
      }
    }
    const qi = buildSuperQuoteInfo(q, k, idx, quoteTr, quoteTh, allEntries, threadInfo, knownThreadInfo, {
      synthesizedTopic,
      workerByNameMap,
    });
    if (!qi.openRoot && !qi.targetId && !qi.q?.worker && !qi.hasExplicitTopic && !(qi.q?.who || "").trim() && !plainLine(qi.q?.text || "")) {
      return null;
    }
    if (k) recordStickyQuote(k, quoteEntrySig, qi);
    return qi;
  }

  function quoteAttachmentIconSvg(kind, trailing = false) {
    const body = kind === "image"
      ? '<rect x="2" y="3" width="12" height="10" rx="2"/><circle cx="5.5" cy="6" r="1"/><path d="M2.5 11 6 8l2.5 2.5L10.5 9l3 3"/>'
      : kind === "video"
        ? '<rect x="2" y="3" width="12" height="10" rx="2"/><path d="M6.5 6 10.5 8l-4 2z"/>'
        : '<path d="M10.5 4.5 6 9a1.5 1.5 0 0 0 2 2l5-5a2.8 2.8 0 1 0-4-4L4 7a4 4 0 0 0 5.7 5.7L14 8.5"/>';
    return `<svg class="re-att-ico${trailing ? " is-trailing" : ""}" viewBox="0 0 16 16" aria-hidden="true">${body}</svg>`;
  }
  function formatQuoteSnippet(rawText, targetEnt = null) {
    const raw = plainLine(rawText || "");
    const hadClip = raw.includes("📎");
    let text = raw.replace(/\s*📎\s*/g, " ").replace(/[ \t]{2,}/g, " ").trim();
    let kind = "", label = "";
    if (targetEnt?.role === "user" && typeof parseUserParts === "function") {
      const p = parseUserParts(targetEnt.text || "");
      const imgN = p.imgs.length, vidN = p.videos.length, fileN = p.files.length, total = imgN + vidN + fileN;
      if (total > 0) {
        if (p.bodyRaw && (!text || (text === raw && raw.includes("/")))) text = plainLine(p.bodyRaw);
        else if (!p.bodyRaw && raw.includes("附件")) text = "";
        if (imgN && !vidN && !fileN) { kind = "image"; label = imgN > 1 ? tx("quote.imagesN", "{n} 张图片", { n: imgN }) : tx("quote.image", "图片"); }
        else if (vidN && !imgN && !fileN) { kind = "video"; label = vidN > 1 ? tx("quote.videosN", "{n} 个视频", { n: vidN }) : tx("quote.video", "视频"); }
        else if (fileN === 1 && !imgN && !vidN) {
          kind = "file";
          const b = String(p.files[0] || "").split(/[\\/]/).pop() || "";
          label = b.replace(/^[0-9a-f]{6}-/i, "").trim() || b || tx("quote.attachment", "附件");
        } else { kind = "file"; label = tx("quote.attachmentsN", "{n} 个附件", { n: total }); }
      }
    }
    if (!kind && hadClip) { kind = "file"; label = tx("quote.attachment", "附件"); }
    if (text && kind) {
      const brk = kind === "image" ? tx("quote.imageBracket", "[图片]") : kind === "video" ? tx("quote.videoBracket", "[视频]") : tx("quote.attachBracket", "[附件]");
      return { html: `${esc(text)}${quoteAttachmentIconSvg(kind, true)}`, plain: `${text} ${brk}` };
    }
    if (!text && kind) return { html: `${quoteAttachmentIconSvg(kind)}<span class="re-att-lbl">${esc(label)}</span>`, plain: label };
    return { html: esc(text), plain: text };
  }

  function renderSuperQuoteHtml(qi, e, entryById, threadInfo, knownThreadInfo) {
    if (!qi) return "";
    const { q, targetId, isWorkerQuote, isExcerpt, openRoot, topicTitle, totalCount, hasExplicitTopic, workerLabel, fullTitle } = qi;
    const eKey = entryKey(e);
    const targetEnt = targetId
      ? (entryById.get(targetId) || threadInfo.byId.get(targetId) || knownThreadInfo.byId.get(targetId) || null)
      : null;
    const fmtSnip = isExcerpt
      ? { plain: cleanSelectionQuoteText(q.text || ""), html: esc(cleanSelectionQuoteText(q.text || "")) }
      : formatQuoteSnippet(q.text || "", targetEnt);
    const rawSnip = isExcerpt && fmtSnip.plain ? formatExcerptQuotes(fmtSnip.plain) : fmtSnip.plain;
    const rawSnipHtml = isExcerpt && fmtSnip.plain ? esc(formatExcerptQuotes(fmtSnip.plain)) : fmtSnip.html;
    const snip = rawSnip || (isWorkerQuote ? (workerLabel || "") : "");
    const snipHtml = rawSnipHtml || (isWorkerQuote ? esc(workerLabel || "") : "");
    const reCls = isExcerpt ? "re is-excerpt" : "re";
    if (isExcerpt && targetId) {
      const who = isWorkerQuote ? (workerLabel || (q.who || "").trim()) : (q.who || "").trim();
      const hasTopicBar = !!(hasExplicitTopic && topicTitle);
      if (!hasTopicBar && !who && !rawSnip) return "";
      const body = hasTopicBar && rawSnip
        ? `<span class="re-topic">${esc(topicTitle)}</span><span class="re-snip">${rawSnipHtml}</span>`
        : (who && rawSnip
          ? `<span class="re-who">${esc(who)}</span><span class="re-snip">${rawSnipHtml}</span>`
          : (rawSnip
            ? `<span class="re-snip">${rawSnipHtml}</span>`
            : `<span class="re-who">${esc(who || topicTitle)}</span>`));
      const tip = hasTopicBar && rawSnip ? `${topicTitle} · ${rawSnip}` : (rawSnip || who || topicTitle);
      return `<a class="${reCls}" href="#" data-goto="${esc(targetId)}" title="${esc(tip)}">${body}</a>`;
    }
    if (openRoot) {
      const title = topicTitle || (q.who || "").trim();
      if (!title && !snip) return "";
      const redundant = !isExcerpt && !!(title && snip && (
        isThreadPreviewRedundant(snip, title, fullTitle) ||
        (!hasExplicitTopic && normalizeThreadCompareText(snip).startsWith(normalizeThreadCompareText(title)))
      ));
      const showBoth = !!(title && snip && !redundant);
      const body = showBoth
        ? `<span class="re-topic">${esc(title)}</span><span class="re-snip">${snipHtml}</span>`
        : `<span class="re-topic">${snip ? snipHtml : esc(title)}</span>`;
      const tail = totalCount >= 2 ? `<span class="re-tail" aria-hidden="true">${totalCount}${ICON_RE_CHEV}</span>` : "";
      const tip = showBoth ? `${title} · ${snip}` : (snip || title);
      const gotoAttr = targetId ? ` data-goto="${esc(targetId)}"` : "";
      return `<button type="button" class="${reCls}" data-open-thread="${esc(openRoot)}" data-focus-msg="${esc(eKey)}"${gotoAttr} aria-expanded="false" title="${esc(tip)}">${body}${tail}</button>`;
    }
    const who = isWorkerQuote ? (workerLabel || (q.who || "").trim()) : (q.who || "").trim();
    const hasTopicBar = !!(hasExplicitTopic && topicTitle);
    if (!hasTopicBar && !who && !rawSnip) return "";
    const topicRedundant = !isExcerpt && !!(hasTopicBar && snip && isThreadPreviewRedundant(snip, topicTitle, fullTitle));
    const showTopicBoth = !!(hasTopicBar && snip && !topicRedundant);
    const body = showTopicBoth
      ? `<span class="re-topic">${esc(topicTitle)}</span><span class="re-snip">${snipHtml}</span>`
      : hasTopicBar
        ? `<span class="re-topic">${esc(topicTitle)}</span>`
        : (who && rawSnip
          ? `<span class="re-who">${esc(who)}</span><span class="re-snip">${rawSnipHtml}</span>`
          : (who
            ? `<span class="re-who">${esc(who)}</span>`
            : `<span class="re-snip">${rawSnipHtml}</span>`));
    const tip = showTopicBoth ? `${topicTitle} · ${snip}` : (hasTopicBar ? topicTitle : (rawSnip || who));
    if (targetId) {
      if (targetEnt && isHiddenSuperEntry(targetEnt)) {
        const wName = q.worker || (targetEnt.ref && targetEnt.ref !== ROUTER && !isPeerEventRef(targetEnt.ref) ? targetEnt.ref : "");
        if (wName) {
          return `<a class="${reCls}" href="#/w/${encodeURIComponent(wName)}" data-open-worker="${esc(wName)}" title="${esc(tip)}">${body}</a>`;
        }
      }
      return `<a class="${reCls}" href="#" data-goto="${esc(targetId)}" title="${esc(tip)}">${body}</a>`;
    }
    if (q.worker) {
      return `<a class="${reCls}" href="#/w/${encodeURIComponent(q.worker)}" data-open-worker="${esc(q.worker)}" data-goto-worker="${esc(q.worker)}" data-before="${esc(e.id || "")}" title="${esc(tip)}">${body}</a>`;
    }
    return `<div class="${reCls}" title="${esc(tip)}">${body}</div>`;
  }

  function buildSuperUserItem(e, eKey, at, eRoot, qi, st) {
    const qSig = qi ? qi.sig : "";
    const srcSig = `${e.source_label || ""}\x1f${e.source_url || ""}\x1f${e.source_handoff ? 1 : 0}`;
    const inPlaceHtml = renderSuperInPlaceReceipts(e, eKey, st.inPlaceByTarget, st.threadInfo, st.knownThreadInfo);
    const vidVerSig = VIDEO_EXT.test(e.text || "") ? `|vf:${failedMediaVideosVer}` : "";
    const isPinned = !!(e.id && st.pinIds.has(e.id));
    const ms = resolveEntryMicroState(e, st.msgCtx);
    const msSig = msgStateSlotSig(ms);
    const isSilentAck = ms?.kind === "silent_ack";
    const hasReaction = !!(ms && (ms.kind === "reaction" || (ms.kind === "silent_ack" && Array.isArray(ms.reactions) && ms.reactions.some((r) => !r.implicitSilentAck))));
    const isMsgState = !!ms && ms.kind !== "silent_ack" && ms.kind !== "reaction";
    const replyJump = (!ms || ms.kind === "reaction") && e.id && st.crossFloorReplies ? (st.crossFloorReplies.get(e.id) || null) : null;
    const rjSig = replyJumpSig(replyJump);
    const msgSig = `u:${curLang()}:${srcSig}|${inPlaceHtml}${vidVerSig}|${e.text || ""}`;
    const sig = `u|${e.id || ""}|${at}|${isPinned ? 1 : 0}|ms:${msSig}|rj:${rjSig}|${eRoot}|${st.curDayStamp}|q:${qSig}|${msgSig}`;
    const renderQuote = () => renderSuperQuoteHtml(qi, e, st.entryById, st.threadInfo, st.knownThreadInfo);
    const renderFoot = () => mineActs(e, at, isPinned, eRoot);
    return {
      key: eKey,
      role: "user",
      sig,
      msgSig,
      quoteSig: qSig,
      hasQuote: !!qi,
      renderQuote,
      canPromoteInPlace: true,
      entryId: e.id || "",
      pinned: isPinned,
      silentAck: isSilentAck,
      hasReaction,
      msgState: ms,
      replyJump,
      rootId: eRoot,
      at,
      renderFoot,
      render: () => {
        const pinBadge = isPinned ? renderPinEyebrowHtml(true) : "";
        const srcBadgeHtml = renderSourceBadgeHtml(e);
        const rootAttr = eRoot ? ` data-thread-root="${esc(eRoot)}"` : "";
        const parts = parseUserParts(e.text);
        const quoteHtml = renderQuote();
        const mediaHtml = renderUserAttachments(parts);
        const idTitleAttrs = `data-id="${esc(e.id)}"${at ? ` title="${esc(fullTime(at))}"` : ""}`;
        const quoteCls = quoteHtml ? " has-quote" : "";
        const pinCls = isPinned ? " is-pinned" : "";
        const ackCls = isSilentAck ? " has-silent-ack" : "";
        const reactCls = hasReaction ? " has-reaction" : "";
        const msCls = isMsgState ? " has-msg-state" : "";
        const hasReplyJump = !!(replyJump && replyJump.replyId);
        const cornerMs = hasReplyJump ? null : ms;
        const cornerPawHtml = cornerMs ? renderUserLeftPawSlotHtml(cornerMs, { entering: (isSilentAck || hasReaction) && isSilentAckEntering(e.id || "") }) : "";
        const belowBarHtml = ms ? renderUserBelowStateBarHtml(ms) : "";
        const replyRowHtml = hasReplyJump ? renderUserReplyRowHtml(replyJump, ms, { entering: hasReaction && isSilentAckEntering(e.id || "") }) : "";
        if (mediaHtml && !parts.hasBubbleContent) {
          return `<div class="mine is-media-only${quoteCls}${pinCls}${ackCls}${reactCls}${msCls}"${rootAttr}>${pinBadge}${srcBadgeHtml}${quoteHtml}<div class="mine-bubble-row"><div class="msg user is-media-only" ${idTitleAttrs}>${mediaHtml}</div>${cornerPawHtml}</div>${belowBarHtml}${replyRowHtml}${inPlaceHtml}${renderFoot()}</div>`;
        }
        return `<div class="mine${mediaHtml ? " has-media" : ""}${quoteCls}${pinCls}${ackCls}${reactCls}${msCls}"${rootAttr}>${pinBadge}${srcBadgeHtml}${quoteHtml}${mediaHtml}<div class="mine-bubble-row">${renderUserMsgBubbleHtml(parts, idTitleAttrs, e.id || eKey)}${cornerPawHtml}</div>${belowBarHtml}${replyRowHtml}${inPlaceHtml}${renderFoot()}</div>`;
      },
    };
  }

  function resolveSuperSpawnDispatchInfo(e, at, workerByNameMap) {
    const isWorkerCandidate = !!e?.ref && e.ref !== ROUTER && !String(e.ref).startsWith("h:") && !isPeerRef(e.ref) && !String(e.ref).includes(":") && !String(e.ref).includes("/");
    const past = isWorkerCandidate ? workerHist(e.ref, e.at) : null;
    const pane = isWorkerCandidate && !past ? paneOf(e.ref) : null;
    const fallbackPast = isWorkerCandidate && !past && !pane ? (getHistIndex().byName.get(e.ref)?.[0]?.h || null) : null;
    const resolvedPast = past || fallbackPast;
    const knownWorker = isWorkerCandidate ? (workerByNameMap?.get(e.ref) || null) : null;
    const canOpenWorker = !!isWorkerCandidate;
    const evHref = resolvedPast ? `#/h/${encodeURIComponent(resolvedPast.id)}`
      : pane ? `#/p/${encodeURIComponent(pane)}`
      : canOpenWorker ? `#/w/${encodeURIComponent(e.ref)}` : "";
    const evTitle = (resolvedPast || canOpenWorker) ? tx("collie.evFullRecord", "看它的完整记录") : "";
    const evTagName = evHref ? "a" : "div";
    const whenStr = hhmm(at || e.at);
    const w = knownWorker;
    const wSt = w ? workerStatus(w) : "";
    const busyW = w && workerBusy(w);
    const stuck = w && !w.ended && wSt === "blocked";
    const erroredW = w && !w.ended && wSt === "error";
    const retryingW = w && !w.ended && wSt === "retrying";
    const endedErr = !!(w && w.ended && (w.status === "error" || w.status === "failed"));
    const spawnAgeMs = e.at ? (Date.now() - (+new Date(e.at) || 0)) : Infinity;
    const justSpawned = Number.isFinite(spawnAgeMs) && spawnAgeMs >= -5000 && spawnAgeMs < 15000;
    const liveStarting = !!(
      (!w && justSpawned && !past) ||
      (w && !w.ended && (wSt === "unknown" || wSt === "shell" || wSt === "" || (justSpawned && wSt !== "done" && wSt !== "gone")))
    );
    const dState = retryingW ? "retrying" : busyW ? "running" : stuck ? "blocked" : (erroredW || endedErr) ? "error" : liveStarting ? "running" : "done";
    const dlIndHtml = (dState === "running" || dState === "retrying")
      ? `<span class="dl-spin${dState === "retrying" ? " is-attn" : ""}" aria-hidden="true"></span>`
      : `<span class="dl-dot${dState === "blocked" ? " is-attn" : dState === "error" ? " is-danger" : " is-done"}" aria-hidden="true"></span>`;
    const dlStateText = dState === "running" ? tx("dispatch.running", "进行中")
      : dState === "retrying" ? tx("dispatch.retrying", "重试中")
      : dState === "blocked" ? tx("dispatch.blocked", "等你确认")
      : dState === "error" ? tx("dispatch.error", "出错")
      : tx("dispatch.done", "已完成");
    const dlStateCls = dState === "running" ? " is-running"
      : (dState === "blocked" || dState === "retrying") ? " is-attn"
      : dState === "error" ? " is-danger"
      : "";
    const liveA = pane ? find(pane) : null;
    const rawLbl = (w?.label || "").trim()
      || (past?.label || "").trim()
      || (liveA ? agentLabelOf(liveA) : "")
      || (e.ref || "").trim();
    let dlLabel = rawLbl;
    if (!dlLabel) {
      const mSp = /^(?:派出|续上)\s+([^\s（(：:]+)/.exec(String(e.text || "").trim());
      dlLabel = mSp ? mSp[1] : locEv(e.text);
    }
    const intentTip = w?.task ? extractCleanIntent(w.task, dlLabel) : "";
    const dispBadge = renderEngineModelBadge({
      kind: w?.kind || liveA?.kind || past?.kind || "",
      run: resolveWorkerRunTuple(liveA, w, past),
      machine: liveA?.machine ?? w?.machine ?? past?.machine ?? "",
    });
    const tipParts = [
      e.ref && dlLabel !== e.ref ? `${dlLabel} (${e.ref})` : dlLabel,
      dispBadge.tip || (w?.kind ? engineDisplayName(w.kind) : ""),
      intentTip,
      whenStr,
    ].filter(Boolean);
    const dlTitle = tipParts.join(" · ") || evTitle;
    const msgSig = `sp|${curLang()}|${e.id || ""}|${e.ref || ""}|${evTagName}|${dlLabel}`;
    const sig = `${msgSig}|${evHref}|${dlTitle}|${dState}|${dlStateText}`;
    return {
      id: e.id || "",
      ref: e.ref || "",
      evHref,
      evTagName,
      dState,
      dlIndHtml,
      dlLabel,
      dlStateText,
      dlStateCls,
      dlTitle,
      msgSig,
      sig,
    };
  }

  function resolveAttachedWorkerInfos(spawnEntries, workerByNameMap) {
    if (!Array.isArray(spawnEntries) || !spawnEntries.length) return [];
    const out = [];
    for (let i = 0; i < spawnEntries.length; i++) {
      const sp = spawnEntries[i];
      if (!sp) continue;
      out.push(resolveSuperSpawnDispatchInfo(sp, +new Date(sp.at) || 0, workerByNameMap));
    }
    return out;
  }

  function renderAttachedWorkersHtml(workers) {
    if (!Array.isArray(workers) || !workers.length) return "";
    const groupLbl = tx("dispatch.attachedGroup", "关联任务");
    const rows = workers.map((w) => {
      const cls = `msg-worker-row state-${w.dState}`;
      const idAttr = w.id ? ` data-id="${esc(w.id)}"` : "";
      const refAttr = w.ref ? ` data-ref="${esc(w.ref)}"` : "";
      const openAttr = w.ref && w.evTagName === "a" ? ` data-open-worker="${esc(w.ref)}"` : "";
      const titleAttr = w.dlTitle ? ` title="${esc(w.dlTitle)}"` : "";
      const openTag = w.evTagName === "a"
        ? `a href="${w.evHref}"${titleAttr}`
        : `div${titleAttr}`;
      const chev = w.evHref
        ? `<svg class="dl-chev" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 3.75L10.25 8 6 12.25"/></svg>`
        : "";
      return `<${openTag} class="${cls}"${idAttr}${refAttr}${openAttr}><span class="wk-ind" aria-hidden="true">${w.dlIndHtml}</span><span class="dl-label">${esc(w.dlLabel)}</span><span class="dl-sep" aria-hidden="true">·</span><span class="dl-state${w.dlStateCls}">${esc(w.dlStateText)}</span>${chev}</${w.evTagName}>`;
    }).join("");
    return `<div class="msg-workers" role="group" aria-label="${esc(groupLbl)}">${rows}</div>`;
  }

  function computeSuperAttachedSpawns(allEntries, threadInfo, workerByNameMap) {
    const byCollieKey = new Map();
    const attachedSpawnKeys = new Set();
    if (!Array.isArray(allEntries) || !allEntries.length) {
      return { byCollieKey, attachedSpawnKeys };
    }
    const ATTACH_MAX_GAP_MS = 60 * 1000;
    const entryById = new Map();
    if (threadInfo?.byId) {
      for (const [k, v] of threadInfo.byId.entries()) entryById.set(k, v);
    }
    for (let i = 0; i < allEntries.length; i++) {
      const x = allEntries[i];
      if (x?.id && !entryById.has(x.id)) entryById.set(x.id, x);
    }
    const spawnTopicKey = (sp, wRec) => {
      const direct = normalizeTopicKey(sp?.topic);
      if (direct) return direct;
      const wt = normalizeTopicKey(wRec?.topic);
      if (wt) return wt;
      const origId = typeof wRec?.origin_entry === "string" ? wRec.origin_entry.trim() : "";
      if (origId) {
        const origEnt = entryById.get(origId);
        if (origEnt) {
          const ot = effectiveEntryTopic(origEnt, allEntries, entryById);
          if (ot) return ot;
        }
      }
      return "";
    };
    const collieTopicKey = (c, cKey) => {
      const direct = effectiveEntryTopic(c, allEntries, entryById);
      if (direct) return direct;
      if (cKey && threadInfo?.allMsgToRoot && threadInfo?.allThreads) {
        const root = threadInfo.allMsgToRoot.get(cKey);
        const th = root ? threadInfo.allThreads.get(root) : null;
        if (th?.topicKey) return th.topicKey;
      }
      return "";
    };
    const isEligibleCollieHost = (c) => !!(
      c && c.role === "collie" && !isHiddenSuperEntry(c)
      && c.tone !== "quota-switch" && c.tone !== "peer-note"
    );
    const isWorkerReportOrDoneFor = (ej, wName) => !!(
      ej && ej.role === "event" && wName && ej.ref === wName && ej.tone !== "spawn"
      && (workerReportEvent(ej) || ej.tone === "done")
    );
    const isCollieQuotingWorkerReport = (c, cKey, wName) => {
      if (!c || !wName) return false;
      if (c.re?.worker === wName) return true;
      if (cKey && threadInfo?.workerReportOf?.get(cKey) === wName) return true;
      if (c.re?.entry) {
        const qEnt = entryById.get(c.re.entry);
        if (qEnt && isWorkerReportOrDoneFor(qEnt, wName)) return true;
      }
      return false;
    };

    for (let i = 0; i < allEntries.length; i++) {
      const sp = allEntries[i];
      if (!sp || sp.role !== "event" || sp.tone !== "spawn" || isHiddenSuperEntry(sp)) continue;
      const spKey = entryKey(sp) || ("__idx:" + i);
      const spAt = +new Date(sp.at) || 0;
      const spRef = String(sp.ref || "").trim();
      const wRec = spRef ? (workerByNameMap?.get(spRef) || null) : null;
      const wOrigin = typeof wRec?.origin_entry === "string" ? wRec.origin_entry.trim() : "";
      const wOriginRoot = wOrigin && threadInfo?.allMsgToRoot ? (threadInfo.allMsgToRoot.get(wOrigin) || "") : "";
      const spTopic = spawnTopicKey(sp, wRec);
      const spThread = String(sp.thread || "").trim();

      const checkCandidate = (c, dir) => {
        if (!isEligibleCollieHost(c)) return null;
        const cThread = String(c.thread || "").trim();
        if (spThread && cThread && spThread !== cThread) return null;
        const cAt = +new Date(c.at) || 0;
        if (spAt && cAt && Math.abs(cAt - spAt) > ATTACH_MAX_GAP_MS) return null;
        const cKey = entryKey(c);
        if (!cKey) return null;
        const cRoot = threadInfo?.allMsgToRoot ? (threadInfo.allMsgToRoot.get(cKey) || "") : "";
        const sameOriginDirect = !!(wOrigin && (c.id === wOrigin || c.re?.entry === wOrigin));
        const sameOriginRoot = !!(wOriginRoot && cRoot && wOriginRoot === cRoot);
        const conflictOriginRoot = !!(wOriginRoot && cRoot && wOriginRoot !== cRoot);
        if (conflictOriginRoot) return null;
        const cTopic = collieTopicKey(c, cKey);
        if (spTopic && cTopic) {
          if (spTopic !== cTopic) return null;
        } else if (spTopic || cTopic) {
          if (!sameOriginDirect && !sameOriginRoot) return null;
        }
        if (dir < 0) {
          if (c.pick) {
            const pkAt = +new Date(c.pick.at) || 0;
            if ((pkAt && spAt && pkAt <= spAt) || (wOrigin && c.id && c.id === wOrigin)) return null;
          }
        } else {
          if (spRef && isCollieQuotingWorkerReport(c, cKey, spRef)) return null;
        }
        return {
          key: cKey,
          dt: (spAt && cAt) ? Math.abs(cAt - spAt) : 0,
          hasTime: !!(spAt && cAt),
          origHit: sameOriginDirect || sameOriginRoot,
        };
      };

      const scan = (dir) => {
        for (let j = i + dir; j >= 0 && j < allEntries.length; j += dir) {
          const ej = allEntries[j];
          if (!ej) continue;
          const ejAt = +new Date(ej.at) || 0;
          if (spAt && ejAt && Math.abs(ejAt - spAt) > ATTACH_MAX_GAP_MS) break;
          if (ej.role === "user") break;
          if (ej.role === "event") {
            if (dir > 0 && spRef && isWorkerReportOrDoneFor(ej, spRef)) break;
            if (isHiddenSuperEntry(ej)) continue;
            if (ej.tone === "spawn") continue;
            break;
          }
          if (ej.role === "collie") {
            if (isHiddenSuperEntry(ej)) continue;
            return checkCandidate(ej, dir);
          }
        }
        return null;
      };

      const prevCand = scan(-1);
      const nextCand = scan(1);
      let chosen = null;
      if (prevCand && nextCand) {
        if (prevCand.origHit !== nextCand.origHit) {
          chosen = prevCand.origHit ? prevCand : nextCand;
        } else if (prevCand.hasTime && nextCand.hasTime) {
          chosen = nextCand.dt <= prevCand.dt ? nextCand : prevCand;
        } else {
          chosen = nextCand;
        }
      } else {
        chosen = nextCand || prevCand;
      }
      if (chosen && chosen.key) {
        let list = byCollieKey.get(chosen.key);
        if (!list) { list = []; byCollieKey.set(chosen.key, list); }
        list.push(sp);
        attachedSpawnKeys.add(spKey);
        if (sp.id) attachedSpawnKeys.add(sp.id);
      }
    }
    return { byCollieKey, attachedSpawnKeys };
  }

  function buildSuperCollieItem(e, ei, eKey, at, eRoot, cont, hasDecisionCard, qi, st) {
    const { entryById, allEntries, actionPendIds, pinIds, inPlaceByTarget, threadInfo, knownThreadInfo, curDayStamp, msgCtx, attachedSpawnsByCollie, workerByNameMap } = st;
    const qSig = qi ? qi.sig : "";
    const srcSig = `${e.source_label || ""}\x1f${e.source_url || ""}\x1f${e.source_handoff ? 1 : 0}`;
    const copyOpenTarget = resolveCopyOpenTarget(e, entryById);
    const copyOpenUrl = copyOpenTarget ? copyOpenTarget.url : "";
    const copyOpenHandoff = !!(copyOpenTarget && copyOpenTarget.handoff);
    const copyOpenUsed = !!(copyOpenTarget && isCopyOpenUsed(e.id));
    const hasCoCheck = !!(copyOpenTarget && isPureCheckEntry(e));
    const actsCopyOpenTarget = hasCoCheck ? null : copyOpenTarget;
    const inPlaceReplies = e?.id ? (inPlaceByTarget.get(e.id) || null) : null;
    const optsArg = hasCoCheck ? { copyOpenTarget, msgCtx, inPlaceReplies } : { msgCtx, inPlaceReplies };
    const optsSig = hasDecisionCard ? replyOptsSig(e, ei, allEntries, actionPendIds, optsArg) : "";
    const renderOpts = () => (hasDecisionCard ? replyOptsMarkup(e, ei, allEntries, actionPendIds, optsArg) : "");
    const attachedWorkers = resolveAttachedWorkerInfos(attachedSpawnsByCollie?.get(eKey), workerByNameMap);
    const workersSig = attachedWorkers.length ? attachedWorkers.map((w) => w.sig).join("\x1f") : "";
    const inPlaceHtml = renderSuperInPlaceReceipts(e, eKey, inPlaceByTarget, threadInfo, knownThreadInfo);
    const artifactsSig = entryArtifactsSig(e);
    const claps = effectiveClaps(e.id, e);
    const downvoted = effectiveDownvoted(e.id, e);
    const dvNote = downvoted && isDownvoteNoteActive(e.id);
    const isPinned = !!(e.id && pinIds.has(e.id));
    const groundingSig = entryGroundingSig(e);
    const hasGrounding = !!groundingSig;
    const groundingInMeta = hasGrounding && !!optsSig;
    const hasGroundingInActs = hasGrounding && !groundingInMeta;
    const groundingMetaSig = groundingInMeta ? groundingSig : "";
    const msgSig = `c|${curLang()}|${e.id || ""}|${at}|${srcSig}|${artifactsSig}|${e.text || ""}`;
    const sig = `${msgSig}|q:${qSig}|${curDayStamp}|${cont ? 1 : 0}|wk:${workersSig}|${optsSig}|${inPlaceHtml}|p:${isPinned ? 1 : 0}|${eRoot}|cl:${claps}|dv:${downvoted ? 1 : 0}:${dvNote ? 1 : 0}|co:${copyOpenUrl}:${copyOpenHandoff ? 1 : 0}:${copyOpenUsed ? 1 : 0}:${hasCoCheck ? 1 : 0}|gr:${groundingSig}:${groundingInMeta ? 1 : 0}|av:${identityProfile.rev}:${peerAvatarVersion}`;
    const renderQuote = () => renderSuperQuoteHtml(qi, e, entryById, threadInfo, knownThreadInfo);
    const renderFoot = () => msgActs(e, at, isPinned, eRoot, claps, actsCopyOpenTarget, downvoted, dvNote, hasGroundingInActs);
    return {
      key: eKey,
      role: "collie",
      entry: e,
      sig,
      msgSig,
      quoteSig: qSig,
      renderQuote,
      attachedWorkers,
      workersSig,
      optsSig,
      renderOpts,
      inPlaceHtml,
      canPromoteCollieInPlace: true,
      entryId: e.id || "",
      at,
      cont,
      hasQuote: !!qi,
      pinned: isPinned,
      claps,
      downvoted,
      dvNote,
      copyOpenTarget,
      copyOpenUrl,
      copyOpenHandoff,
      copyOpenUsed,
      hasCoCheck,
      hasGrounding: hasGroundingInActs,
      groundingInMeta,
      groundingMetaSig,
      groundingSig,
      rootId: eRoot,
      renderFoot,
      render: () => {
        const pinBadge = isPinned ? renderPinEyebrowHtml(true) : "";
        const srcBadgeHtml = renderSourceBadgeHtml(e);
        const rootAttr = eRoot ? ` data-thread-root="${esc(eRoot)}"` : "";
        const quoteHtml = renderQuote();
        const artifactsHtml = renderEntryArtifacts(e, "");
        const attachedWorkersHtml = renderAttachedWorkersHtml(attachedWorkers);
        const groundingMetaHtml = groundingInMeta ? renderGroundingMetaHtml(e) : "";
        const optsHtml = renderOpts();
        const bodyText = e.tone === "quota-switch" && curLang() === "en" ? locEv(e.text) : e.text;
        return `<div class="say${cont ? " cont" : ""}${quoteHtml ? " has-quote" : ""}${isPinned ? " is-pinned" : ""}${claps > 0 ? " has-claps" : ""}${downvoted ? " has-downvote" : ""}${copyOpenTarget ? " has-copy-open" : ""}${hasCoCheck ? " has-co-check" : ""}${hasGroundingInActs ? " has-grounding" : ""}"${rootAttr}>${pinBadge}<span class="avatar">${cont ? "" : collieRowAvatarHTML(e)}</span><div class="msg assistant${e.tone === "quota-switch" ? " is-quota-switch" : ""}" data-id="${esc(e.id)}"${at ? ` title="${esc(fullTime(at))}"` : ""}>${srcBadgeHtml}${quoteHtml}${renderCollieBody(bodyText, e.files, e.tone === "peer-note")}${artifactsHtml}${attachedWorkersHtml}${groundingMetaHtml}${optsHtml}${inPlaceHtml}${renderFoot()}</div></div>`;
      },
    };
  }

  function buildSuperEventItem(e, eKey, at, workerByNameMap) {
    if (e.tone === "spawn") {
      const info = resolveSuperSpawnDispatchInfo(e, at, workerByNameMap);
      const cls = `event is-dispatch state-${info.dState}`;
      const dlTag = info.evTagName === "a" ? `a href="${info.evHref}"${info.dlTitle ? ` title="${esc(info.dlTitle)}"` : ""}`
        : `div${info.dlTitle ? ` title="${esc(info.dlTitle)}"` : ""}`;
      return {
        key: eKey,
        sig: info.sig,
        msgSig: info.msgSig,
        canPromoteEventInPlace: true,
        isDispatch: true,
        tagName: info.evTagName,
        href: info.evHref,
        title: info.dlTitle,
        cls,
        dlIndHtml: info.dlIndHtml,
        dlLabel: info.dlLabel,
        dlStateText: info.dlStateText,
        dlStateCls: info.dlStateCls,
        render: () => {
          const idAttr = e.id ? ` data-id="${esc(e.id)}"` : "";
          const refAttr = e.ref ? ` data-ref="${esc(e.ref)}"` : "";
          const chev = info.evHref ? `<svg class="dl-chev" viewBox="0 0 16 16" aria-hidden="true"><path d="M6 3.75L10.25 8 6 12.25"/></svg>` : "";
          return `<${dlTag} class="${cls}"${idAttr}${refAttr}><span class="dl-spine" aria-hidden="true">${info.dlIndHtml}</span><span class="dl-inline"><span class="dl-label">${esc(info.dlLabel)}</span><span class="dl-sep" aria-hidden="true">·</span><span class="dl-state${info.dlStateCls}">${esc(info.dlStateText)}</span>${chev}</span></${info.evTagName}>`;
        },
      };
    }

    const hid = e.ref?.startsWith("h:") ? e.ref.slice(2)
      : (!e.ref && (e.text?.includes("换了一个新会话") || (e.text?.includes("睡一会儿") && e.text?.includes("做梦"))) ? routerHist(e.at)?.id : "");
    const isPeerReq = typeof e.ref === "string" && e.ref.startsWith("peer-req:");
    const isPeerEv = isPeerRef(e.ref);
    const peerEvInfo = !isPeerReq ? parsePeerRef(e.ref) : null;
    const isPeerChatEv = !!peerEvInfo;
    const isWorkerCandidate = !hid && !isPeerReq && !isPeerEv && !!e.ref && e.ref !== ROUTER && !String(e.ref).includes(":") && !String(e.ref).includes("/");
    const isWorkerReportEv = isWorkerCandidate && (String(e.text || "").includes(" 回报：") || String(e.text || "").includes(" reported:"));
    const past = isWorkerCandidate ? workerHist(e.ref, e.at) : null;
    const pane = isWorkerCandidate && !past ? paneOf(e.ref) : null;
    const fallbackPast = isWorkerCandidate && !past && !pane ? (getHistIndex().byName.get(e.ref)?.[0]?.h || null) : null;
    const resolvedPast = past || fallbackPast;
    const knownWorker = isWorkerCandidate ? (workerByNameMap.get(e.ref) || null) : null;
    const canOpenWorker = !!(isWorkerCandidate && (pane || resolvedPast || knownWorker || isWorkerReportEv));
    const hTitle = e.text?.includes("做梦") ? tx("collie.evDreamHist", "翻看做梦前的对话") : tx("collie.evHandoverHist", "翻看交接前的对话");
    const evHref = hid ? `#/h/${encodeURIComponent(hid)}`
      : resolvedPast ? `#/h/${encodeURIComponent(resolvedPast.id)}`
      : (!isPeerReq && !isPeerChatEv && pane) ? `#/p/${encodeURIComponent(pane)}`
      : canOpenWorker ? `#/w/${encodeURIComponent(e.ref)}` : "";
    const evTitle = hid ? hTitle
      : (resolvedPast || canOpenWorker) ? tx("collie.evFullRecord", "看它的完整记录")
      : isPeerReq ? tx("collie.evPeerReq", "点击打开狗友审批")
      : isPeerChatEv ? tx("collie.evPeerHistory", "查看与该狗友的往来记录") : "";
    const evTagName = evHref ? "a" : (isPeerReq || isPeerChatEv) ? "button" : "div";
    const tag = evTagName === "a" ? `a href="${evHref}"${evTitle ? ` title="${esc(evTitle)}"` : ""}`
      : evTagName === "button" ? `button type="button"${evTitle ? ` title="${esc(evTitle)}"` : ""}` : "div";
    const whenStr = hhmm(at || e.at);

    const tone = e.tone === "blocked" ? "blocked" : e.tone === "done" ? "done" : e.tone === "error" ? "error" : "unknown";
    const wstate = "";
    const hasEvChev = (evTagName === "a" && (canOpenWorker || isWorkerReportEv)) || isPeerChatEv;
    const cls = `event${e.tone === "error" ? " error" : ""}${isPeerReq ? " is-peer-req" : ""}${isPeerChatEv ? " is-peer-chat" : ""}${isWorkerReportEv ? " is-report" : ""}${hasEvChev ? " has-chev" : ""}`;
    const evDisplayText = locEv(e.text);
    const msgSig = `ev|${curLang()}|${e.id || ""}|${e.ref || ""}|${e.tone || ""}|${evTagName}|${whenStr}|${evDisplayText}`;
    const sig = `${msgSig}|${evHref}|${evTitle}|${tone}|${wstate}|${hasEvChev ? 1 : 0}`;
    return {
      key: eKey,
      sig,
      msgSig,
      canPromoteEventInPlace: true,
      tagName: evTagName,
      href: evHref,
      title: evTitle,
      cls,
      tone,
      wstate,
      hasEvChev,
      render: () => {
        const idAttr = e.id ? ` data-id="${esc(e.id)}"` : "";
        const refAttr = e.ref ? ` data-ref="${esc(e.ref)}"` : "";
        return `<${tag} class="${cls}"${idAttr}${refAttr}><span class="dot ${tone}"></span><span class="when">${whenStr}</span><span class="ev-text">${esc(evDisplayText)}</span>${wstate ? `<span class="wstate">${esc(wstate)}</span>` : ""}${hasEvChev ? `<span class="ev-chev" aria-hidden="true">›</span>` : ""}</${evTagName}>`;
      },
    };
  }

  function appendSuperTailItems(items, { r, allEntries, onbActiveNow, isEmptyChat, routerAuthErr, routerRegionErr }) {
    if (!anchorWin && !onbActiveNow && !isEmptyChat && shouldShowMobileNudge()) {
      let userTurns = 0, collieReplies = 0, lastRole = "";
      for (let i = 0; i < allEntries.length; i++) {
        const e = allEntries[i];
        if (!e || isHiddenSuperEntry(e)) continue;
        if (e.role === "user") { userTurns++; lastRole = "user"; }
        else if (e.role === "collie") { collieReplies++; lastRole = "collie"; }
      }
      const routerChatBusy = ((sup.router?.status === "working" || sup.router?.status === "starting") && !sup.router?.replied) || (!!sup.router?.queued_chat && !sup.paused);
      if (!sup.earlier && userTurns === 1 && collieReplies >= 1 && lastRole === "collie" && !routerChatBusy) {
        const mnHtml = renderMobileNudgeHtml("turn1");
        if (mnHtml) {
          items.push({ key: "__mobile_nudge__", sig: `mn1|${curLang()}`, render: () => mnHtml });
        }
      }
    }
    if (!anchorWin) {
      const morningItem = renderMorningNudgeItem();
      if (morningItem) items.push(morningItem);
      if (routerAuthErr) {
        const authSig = `ra|${curLang()}|${routerAuthErr.code}|${routerAuthErr.reason || ""}|${routerAuthErr.kind || ""}|${routerAuthErr.login_cmd || ""}`;
        items.push({ key: "__router_auth__", sig: authSig, render: () => renderRouterAuthNotice(r) });
      } else if (routerRegionErr) {
        const regionSig = `rr|${curLang()}|${routerRegionErr.code}|${routerRegionErr.kind || ""}`;
        items.push({ key: "__router_region__", sig: regionSig, render: () => renderRouterRegionNotice(r) });
      }
    } else if (newerShowRow) {
      items.push({ key: "__newer__", sig: "newer|" + curLang(), render: () => earlierRowHTML("loading") });
    }
  }

  function buildSuperThreadItems(ctx) {
    const { r, allEntries, knownEntries, onbActiveNow, isEmptyChat, curThreadInfo, knownThreadInfo, pendList, pinList, curDayStamp, msgCtx, routerAuthErr, routerRegionErr } = ctx;
    const items = [];
    if (olderShowRow) {
      items.push({ key: "__earlier__", sig: "earlier|" + curLang(), render: () => earlierRowHTML("loading") });
    }
    if (isEmptyChat) stickyRenderedQuotes.clear();
    if (onbActiveNow || isEmptyChat) {
      if (onbActiveNow) {
        items.push({
          key: "__onboarding__",
          sig: onbItemSig(),
          render: renderOnboardingItem,
        });
      } else if (isEmptyChat) {
        items.push({
          key: "__hello__",
          sig: "hello|" + curLang() + "|av:" + identityProfile.rev + "|mn:" + (shouldShowMobileNudge() ? 1 : 0),
          render: () => `<div class="hello">${collieAvatarImgHTML()}
          <h3>${esc(tx("collie.welcomeTitle", "一个入口，管一群 agent"))}</h3>
          <p>${esc(tx("collie.welcomeDesc", "把事情告诉 Collie。它会理解上下文、拆好活，交给 Claude、Codex、Antigravity 或 Cursor 在你的机器上并行去做，只在需要你决定或验收时出声。"))}</p>
          <div class="ideas">${ONB_IDEAS.map((idea, i) => `<button data-idea="${esc(tx(`collie.idea${i + 1}Text`, idea.promptZh))}">${esc(tx(`collie.idea${i + 1}Label`, idea.labelZh))}</button>`).join("")}</div>${renderMobileNudgeHtml("onb")}</div>`,
        });
      }
    } else {
      const entryById = new Map();
      for (let i = 0; i < allEntries.length; i++) {
        if (allEntries[i]?.id) entryById.set(allEntries[i].id, allEntries[i]);
      }
      const st = {
        allEntries,
        threadInfo: curThreadInfo,
        knownThreadInfo,
        entryById,
        inPlaceByTarget: indexSuperInPlaceReceipts(allEntries, knownEntries, anchorWin?.inPlaceEntries),
        crossFloorReplies: computeCrossFloorReplyMap(allEntries, knownEntries || allEntries),
        actionPendIds: new Set(pendList.map((p) => p.id)),
        pinIds: new Set(pinList.map((p) => p.id)),
        renderedVisibleKeys: new Set(),
        curDayStamp,
        msgCtx,
        prev: "",
        prevCollieInfo: null,
        lastUser: "",
        sinceUser: 0,
        lastEvent: "",
        lastEventId: "",
        lastCollie: "",
        sinceCollie: 0,
        lastTalkRoot: "",
      };
      const workerByNameMap = getWorkerLookup().byName;
      const attachedSpawns = computeSuperAttachedSpawns(allEntries, curThreadInfo, workerByNameMap);
      st.workerByNameMap = workerByNameMap;
      st.attachedSpawnsByCollie = attachedSpawns.byCollieKey;
      const seenDayKeys = new Set();
      let lastAt = 0;
      let unreadSepBefore = false;
      let sepSinceTalk = false;

      for (let ei = 0; ei < allEntries.length; ei++) {
        const e = allEntries[ei];
        if (isHiddenSuperEntry(e)) continue;
        const eKey = entryKey(e) || ("__idx:" + ei);
        if (e.role === "event" && e.tone === "spawn" && attachedSpawns.attachedSpawnKeys.has(eKey)) continue;
        if (sessionUnreadMarkerId && e.id === sessionUnreadMarkerId) {
          const uId = e.id;
          items.push({
            key: "__unread__",
            sig: `unread:${curLang()}:${uId}`,
            render: () => `<div class="unread-sep" id="unread-sep" data-first-unread="${esc(uId)}" role="separator" aria-label="${esc(tx("collie.unreadSep", "以下为未读消息"))}"><span>${esc(tx("collie.unreadSep", "以下为未读消息"))}</span></div>`,
          });
          unreadSepBefore = true;
        }
        const at = +new Date(e.at) || 0;
        const talk = e.role === "user" || e.role === "collie";
        const curDayKey = at ? localDayKey(at) : "";
        const newDay = !!(at && lastAt && curDayKey !== localDayKey(lastAt));
        if (newDay) {
          const dLabel = daySepLabel(at);
          const dKey = seenDayKeys.has(curDayKey) ? `__day:${curDayKey}:${eKey}` : `__day:${curDayKey}`;
          seenDayKeys.add(curDayKey);
          items.push({
            key: dKey,
            sig: `day:${curLang()}:${dLabel}`,
            render: () => `<div class="day-sep" data-day="${esc(curDayKey)}" role="separator" aria-label="${esc(dLabel)}"><span>${esc(dLabel)}</span></div>`,
          });
          st.prev = "";
          st.prevCollieInfo = null;
          sepSinceTalk = true;
        } else if (at && talk && (!lastAt || at - lastAt > 10 * 60e3)) {
          const hadLastAt = !!lastAt;
          const tLabel = sepTime(at);
          items.push({
            key: "__tsep:" + eKey,
            sig: `tsep:${tLabel}`,
            render: () => `<div class="time-sep">${esc(tLabel)}</div>`,
          });
          st.prev = "";
          st.prevCollieInfo = null;
          if (hadLastAt) sepSinceTalk = true;
        }
        if (at) lastAt = at;
        const eRoot = eKey ? (curThreadInfo.allMsgToRoot.get(eKey) || "") : "";
        const eThreadRoot = eKey ? (curThreadInfo.msgToRoot.get(eKey) || "") : "";
        const qi = talk ? analyzeSuperQuote(e, ei, sepSinceTalk, st) : null;
        const hasDecisionCard = e.role === "collie" && ((Array.isArray(e.options) && e.options.length > 0) || !!e.check);
        const hasSourceBadge = !!cleanSourceBadgeLabel(e.source_label);
        const curSenderKey = e.role === "collie" ? collieSenderKey(e) : "";
        const curCollieInfo = e.role === "collie" ? {
          role: "collie", key: eKey, at, re: e.re || null, senderKey: curSenderKey,
          hasDecisionCard, hasSourceBadge, quoteVisible: !!qi, threadRoot: eThreadRoot,
        } : null;
        const prevCollieInfo = st.prevCollieInfo;
        const boundary = e.role === "collie"
          ? collieGroupBoundary(prevCollieInfo, curCollieInfo)
          : { join: false, reason: "not-collie" };
        const cont = !unreadSepBefore && e.role === "collie" && st.prev === "collie" && boundary.join;
        unreadSepBefore = false;
        st.prev = e.role;
        st.prevCollieInfo = e.role === "collie"
          ? { role: "collie", key: eKey, at, re: e.re || null, senderKey: curSenderKey, hasDecisionCard, threadRoot: eThreadRoot }
          : null;

        if (e.role === "user") {
          items.push(buildSuperUserItem(e, eKey, at, eRoot, qi, st));
          st.renderedVisibleKeys.add(eKey);
          if (e.id) st.renderedVisibleKeys.add(e.id);
          st.lastUser = eKey; st.sinceUser = 0; st.lastEvent = ""; st.lastEventId = ""; st.sinceCollie++; st.lastTalkRoot = eRoot; sepSinceTalk = false;
        } else if (e.role === "collie") {
          items.push(buildSuperCollieItem(e, ei, eKey, at, eRoot, cont, hasDecisionCard, qi, st));
          st.renderedVisibleKeys.add(eKey);
          if (e.id) st.renderedVisibleKeys.add(e.id);
          st.sinceUser++; st.lastEvent = ""; st.lastEventId = ""; st.lastCollie = eKey; st.sinceCollie = 0; st.lastTalkRoot = eRoot; sepSinceTalk = false;
        } else {
          st.renderedVisibleKeys.add(eKey);
          if (e.id) st.renderedVisibleKeys.add(e.id);
          st.lastEvent = e.ref || "";
          st.lastEventId = e.id || "";
          items.push(buildSuperEventItem(e, eKey, at, workerByNameMap));
        }
      }
    }
    appendSuperTailItems(items, { r, allEntries, onbActiveNow, isEmptyChat, routerAuthErr, routerRegionErr });
    return items;
  }

  function applySuperThreadDomPatch(box, scroller, items, ctx) {
    let domMutated = false;
    let domLayoutChanged = false;
    let patchFullRebuild = true;
    let patchAdded = 0;
    let newTailCollieEl = null;
    let pendingOptFlips = null;
    const savedInlineFocus = captureInlineInputFocus(box);
    if (canPatchSuperDom(box)) {
      const collieEl = $("#v-collie");
      const collieVisible = view === "collie" && !document.hidden && !collieEl?.classList?.contains("is-parked");
      const allowEnterAnim = !ctx.force && !ctx.wantUnreadAnchor && !ctx.restore && !olderBusy && !ctx.suppressAutoBottom && !ctx.opts?.noEnterAnim
        && !ctx.shouldApplyUnreadAnchor && !ctx.drawerFreezeMain && collieVisible && ctx.atBottom
        && !(collieInitialAnchor?.mode === "unread")
        && !(collieInitialAnchor?.mode === "unread-auto" && !collieInitialAnchor.atBottom);
      const earlierPrepend = !ctx.force && !!ctx.opts?.earlierPrepend && collieVisible && !ctx.drawerFreezeMain;
      const allowOptFlip = collieVisible && !ctx.drawerFreezeMain && !prefersReducedMotion();
      const res = patchSuperThread(box, items, { onBeforeLayoutMutate: ctx.ensureLiveAnchor, allowEnterAnim, earlierPrepend, allowOptFlip, scroller });
      domMutated = res.mutated;
      domLayoutChanged = res.layoutChanged;
      patchFullRebuild = !!res.fullRebuild;
      patchAdded = res.added || 0;
      if (res.tailCollieEl) newTailCollieEl = res.tailCollieEl;
      if (res.optCollapseFlips?.length) pendingOptFlips = res.optCollapseFlips;
      if (domMutated) superDomGen++;
    } else {
      const html = items.map((it) => it.render()).join("");
      if (html !== superSig || ctx.force) {
        ctx.ensureLiveAnchor();
        superSig = html;
        superDomGen++;
        box.innerHTML = html;
        domMutated = true;
        domLayoutChanged = true;
      }
    }
    if (domMutated && savedInlineFocus) {
      restoreInlineInputFocus(box, savedInlineFocus);
    }
    const needScrollWork = ctx.busyChanged || ctx.topBarChanged || ctx.shouldApplyUnreadAnchor || ctx.holdRestore || ctx.forceBottom;
    if (domMutated) {
      if (!patchFullRebuild && box._collieNodes instanceof Map) {
        const changedNodes = [];
        for (const el of box._collieNodes.values()) {
          if (!el || el.nodeType !== 1 || el.isConnected === false) continue;
          if (!el._collieRichHydrated || el._collieRichHydratedSig !== el._collieSig) {
            el._collieRichHydrated = true;
            el._collieRichHydratedSig = el._collieSig;
            changedNodes.push(el);
          }
        }
        hydrateRichNodes(box, changedNodes);
      } else {
        hydrateRichContent(box);
        if (box._collieNodes instanceof Map) {
          for (const el of box._collieNodes.values()) {
            if (!el || el.nodeType !== 1 || el.isConnected === false) continue;
            el._collieRichHydrated = true;
            el._collieRichHydratedSig = el._collieSig;
          }
        }
      }
      renderPendingBar({ skipJump: true, entries: ctx.knownEntries, threadInfo: ctx.knownThreadInfo });
      syncActiveFileMarks(box, ctx.openFilePathNow);
      syncActiveThreadMarks(ctx.knownThreadInfo, { skipMenu: true });
      if (flashEntry.until > Date.now() && flashEntry.id) {
        const fid = CSS.escape(flashEntry.id);
        const fEl = box.querySelector(`.msg[data-id="${fid}"], .event[data-id="${fid}"], .msg-worker-row[data-id="${fid}"]`);
        if (fEl && !fEl.classList.contains("flash")) fEl.classList.add("flash");
        if (fEl && flashEntry.sourceId && flashEntry.sourceId !== flashEntry.id && typeof fEl.querySelector === "function") {
          const sub = findJumpSubReceipt(fEl, flashEntry.sourceId, flashEntry.id)
            || fEl.querySelector(".reply-receipt");
          if (sub && !sub.classList.contains("flash")) sub.classList.add("flash");
        }
      }
      if (activeThreadRoot) syncThreadDrawer();
      if (!domLayoutChanged && !needScrollWork) {
        updateSuperJump();
        return { newTailCollieEl, pendingOptFlips, patchFullRebuild, added: patchAdded, earlyReturn: true };
      }
    } else {
      renderPendingBar({ skipJump: true, entries: ctx.knownEntries, threadInfo: ctx.knownThreadInfo });
      syncActiveFileMarks(box, ctx.openFilePathNow);
      syncActiveThreadMarks(ctx.knownThreadInfo, { skipMenu: true });
      if (activeThreadRoot) syncThreadDrawer();
      if (!needScrollWork) {
        updateSuperJump();
        return { newTailCollieEl, pendingOptFlips, patchFullRebuild, added: patchAdded, earlyReturn: true };
      }
    }
    return { newTailCollieEl, pendingOptFlips, patchFullRebuild, added: patchAdded, earlyReturn: false };
  }

  function applySuperUnreadAnchorScrollNow(scroller, box, allEntries, forceBottom, preRead = null) {
    const ch = preRead ? preRead.clientHeight : scroller.clientHeight;
    if (ch <= 0) {
      updateSuperJump();
      return;
    }
    clearScrollReadTimer();
    const hasEntries = chatEntries().length > 0;
    if (hasEntries) unreadAnchorApplied = true;
    const sepEl = preRead ? preRead.sepEl : (sessionUnreadMarkerId ? $("#unread-sep", box) : null);
    const firstEl = preRead ? preRead.firstEl : (sessionUnreadMarkerId ? findUnreadRowEl(box, sessionUnreadMarkerId) : null);
    if (isMainOverlayBlocked() && !forceBottom && (sessionUnreadMarkerId || computeUnreadInfo(allEntries, readCursorId).count > 0)) {
      pendingUnreadAnchorOnVisible = true;
      if (sepEl && firstEl) placeUnreadAnchor(scroller, sepEl, preRead);
      updateSuperJump();
      return;
    }
    pendingUnreadAnchorOnVisible = false;
    if (sepEl && firstEl) {
      const placed = placeUnreadAnchor(scroller, sepEl, preRead);
      const dist = preRead ? Math.max(0, preRead.scrollHeight - placed.wantTop - ch) : undefined;
      if (placed.fitsAtBottom) {
        beginInitialAnchor("unread-auto", { atBottom: true });
        ScrollController.cancelPendingRAFs();
        if (!ScrollController.scheduleSuperRAF(() => {
          if (view !== "collie" || !ScrollController.initialAnchor) return;
          applyInitialAnchor();
          if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ allowDwellArm: true });
        })) {
          captureViewScroll("collie", null, navCur);
          if (!hasPendingUnreadImages(box, sepEl)) maybeScheduleReadAtBottom({ deferCursor: true });
          if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ allowDwellArm: true });
        }
      } else {
        beginInitialAnchor("unread", { atBottom: false });
        if (pendingReadDeferCursor || readSyncTimer) cancelPendingChatRead();
        ScrollController.setRestore({
          unreadSep: true,
          anchorId: sessionUnreadMarkerId,
          anchorOffset: UNREAD_TOP_PAD,
          atBottom: false,
          scrollTop: placed.wantTop,
          until: performance.now() + INITIAL_ANCHOR_MS,
        });
        ScrollController.cancelPendingRAFs();
        if (!ScrollController.scheduleRestoreRAF(() => {
          if (view !== "collie" || !ScrollController.restore?.unreadSep) return;
          applyInitialAnchor();
          if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ allowDwellArm: true });
        })) {
          captureViewScroll("collie", null, navCur);
          if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ allowDwellArm: true });
        }
      }
      updateSuperJump(placed.fitsAtBottom ? { dist: 0 } : (dist !== undefined ? { dist } : undefined));
      return;
    }
    ScrollController.clearRestore();
    ScrollController.setBottomStick(true);
    beginInitialAnchor("bottom");
    const sh = preRead ? preRead.scrollHeight : scroller.scrollHeight;
    const expectedTop = Math.max(0, sh - ch);
    ScrollController.snapToBottom(scroller, 90, preRead ? sh : -1, preRead ? ch : -1);
    syncCollieContentAnchor(scroller, null, preRead ? { ...preRead, scrollTop: expectedTop, atBottom: true } : null);
    const set = preRead ? expectedTop : scroller.scrollTop;
    if (!ScrollController.scheduleSuperRAF(() => {
      if (ScrollController.initialAnchor?.mode === "bottom" || scroller.scrollTop === set) {
        ScrollController.snapToBottom(scroller);
      }
      captureViewScroll("collie", null, navCur);
      updateSuperJump();
      maybeScheduleReadAtBottom();
      if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ allowDwellArm: true });
    })) {
      captureViewScroll("collie", null, navCur);
      maybeScheduleReadAtBottom();
    }
    updateSuperJump({ dist: 0 });
  }
  function applySuperUnreadAnchorScroll(scroller, box, allEntries, forceBottom) {
    scheduleCollieLayoutBatch({ unreadAnchor: { scroller, box, allEntries, forceBottom } });
  }

  function applySuperHoldRestoreScroll(scroller, holdRestore, opts) {
    clearScrollReadTimer();
    ScrollController.cancelPendingRAFs();
    if (opts?.once) {
      ScrollController.clearRestore();
      applyCollieAnchor(scroller, holdRestore);
      syncCollieContentAnchor(scroller, holdRestore);
      updateSuperJump();
      return;
    }
    ScrollController.setRestore(holdRestore, 340);
    if (holdRestore.unreadSep && ScrollController.isUnreadInitialAnchor()) {
      applyInitialAnchor();
      return;
    }
    applyCollieAnchor(scroller, holdRestore);
    syncCollieContentAnchor(scroller, holdRestore);
    updateSuperJump();
    ScrollController.scheduleRestoreRAF(() => {
      const curRestore = ScrollController.restore;
      if (view !== "collie" || !curRestore) return;
      applyCollieAnchor(scroller, curRestore);
      syncCollieContentAnchor(scroller, curRestore);
      captureViewScroll("collie", null, navCur);
      updateSuperJump();
    });
  }

  function applySuperBottomOrRevealScroll(scroller, allEntries, forceBottom, newTailCollieEl) {
    if (isMainOverlayBlocked() && !forceBottom && (sessionUnreadMarkerId || computeUnreadInfo(allEntries, readCursorId).count > 0)) {
      pendingUnreadAnchorOnVisible = true;
      ScrollController.cancelInitialAnchor();
      ScrollController.cancelSuperRAF();
      updateSuperJump();
      return;
    }
    if (forceBottom) {
      ScrollController.cancelRevealScroll();
      pendingUnreadAnchorOnVisible = false;
      clearScrollReadTimer();
    }
    if (!forceBottom && !document.hidden && newTailCollieEl && scroller.clientHeight > 0
      && typeof newTailCollieEl.getBoundingClientRect === "function"
      && typeof scroller.getBoundingClientRect === "function") {
      const ch = scroller.clientHeight;
      const sh = scroller.scrollHeight;
      const curTop = scroller.scrollTop;
      const sr = scroller.getBoundingClientRect();
      const er = newTailCollieEl.getBoundingClientRect();
      const topPad = 20;
      const maxTop = Math.max(0, sh - ch);
      const msgTop = curTop + (er.top - sr.top);
      const wantTop = Math.max(0, Math.min(maxTop, Math.round(msgTop - topPad)));
      const spanToBottom = sh - msgTop;
      const overflowsViewport = er.height > 0 && msgTop >= curTop - 4 && (
        er.height > ch - topPad - 16 ||
        (maxTop - wantTop > 24 && spanToBottom > ch - topPad + 16)
      );
      if (overflowsViewport && maxTop > wantTop + 16) {
        ScrollController.cancelRevealScroll();
        ScrollController.cancelInitialAnchor();
        ScrollController.releaseBottomStick({ clearRestore: true, cancelRAF: true });
        const seq = ScrollController.nextRevealSeq();
        ScrollController.revealActive = true;
        const finishSmartScroll = () => {
          if (seq !== ScrollController.revealSeq) return;
          ScrollController.revealActive = false;
          if (view === "collie") {
            captureViewScroll("collie", null, navCur);
            updateSuperJump();
            syncCollieResizeBaseline();
          }
        };
        if (prefersReducedMotion()) {
          ScrollController.markProgrammatic(180);
          if (typeof scroller.scrollTo === "function") scroller.scrollTo({ top: wantTop, behavior: "auto" });
          else scroller.scrollTop = wantTop;
          ScrollController.setProgExpect(wantTop, false);
          finishSmartScroll();
        } else {
          ScrollController.markProgrammatic(380);
          ScrollController.setProgExpect(wantTop, false);
          smartScrollCollie(scroller, wantTop, {
            isCanceled: () => seq !== ScrollController.revealSeq || view !== "collie",
            markMs: 360,
          }).then(finishSmartScroll);
        }
        updateSuperJump();
        return;
      }
    }
    ScrollController.cancelRevealScroll();
    cancelOlderRecheckRAF();
    olderCommitChainLatch = false;
    ScrollController.setBottomStick(true);
    ScrollController.clearRestore();
    updateSuperJump({ dist: 0 });
    ScrollController.snapToBottom(scroller);
    syncCollieContentAnchor(scroller, null);
    const set = scroller.scrollTop;
    if (!ScrollController.scheduleSuperRAF(() => {
      superScrollRAF = 0;
      const sh = scroller.scrollHeight;
      const dist = sh - scroller.scrollTop - scroller.clientHeight;
      let finalDist = dist;
      if (dist > 1 && ScrollController.stickBottom && (ScrollController.initialAnchor?.mode === "bottom" || ScrollController.isForceBottomActive() || scroller.scrollTop === set)) {
        ScrollController.snapToBottom(scroller);
        finalDist = 0;
      }
      captureViewScroll("collie", null, navCur);
      updateSuperJump({ dist: finalDist });
      maybeScheduleReadAtBottom();
      if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ allowDwellArm: true });
      if (!anchorWin && older.length && isCollieNearBottom(scroller) && (older.length + (sup.entries?.length || 0) > OLDER_TRIM_THRESHOLD)) {
        scheduleOlderTrimAtBottom(scroller, 600);
      }
    })) {
      maybeScheduleReadAtBottom();
      if (!anchorWin && older.length && isCollieNearBottom(scroller) && (older.length + (sup.entries?.length || 0) > OLDER_TRIM_THRESHOLD)) {
        scheduleOlderTrimAtBottom(scroller, 600);
      }
    }
  }

  function reconcileSuperScroll(scroller, box, ctx) {
    if (ctx.shouldApplyUnreadAnchor) {
      applySuperUnreadAnchorScroll(scroller, box, ctx.allEntries, ctx.forceBottom);
      return;
    }
    if (!ctx.forceBottom && !ctx.holdRestore && !ctx.activeJumping && !olderBusy
      && ScrollController.isUnreadInitialAnchor()
      && performance.now() <= ScrollController.initialAnchor.until) {
      applyInitialAnchor();
      return;
    }
    if (ctx.holdRestore && !ctx.holdRestore.atBottom) {
      applySuperHoldRestoreScroll(scroller, ctx.holdRestore, ctx.opts);
      return;
    }
    if ((ctx.atBottom && !ctx.suppressAutoBottom) || ctx.forceBottom) {
      applySuperBottomOrRevealScroll(scroller, ctx.allEntries, ctx.forceBottom, ctx.newTailCollieEl);
      return;
    }
    ScrollController.releaseBottomStick({ cancelRAF: true });
    if (activeJump?.phase === "settling") {
      activeJump.scheduleRecheck?.();
    } else if (!ctx.activeJumping && ctx.liveAnchor) {
      const anchorSnap = ctx.topBarChanged
        ? { ...ctx.liveAnchor, pinScreen: true, scrollTop: ctx.prevScrollTop }
        : { ...ctx.liveAnchor, scrollTop: ctx.prevScrollTop };
      applyCollieAnchor(scroller, anchorSnap);
      if (ctx.topBarChanged) syncCollieResizeBaseline();
      else syncCollieContentAnchor(scroller, anchorSnap);
    } else if (!ctx.activeJumping) {
      syncCollieContentAnchor(scroller);
    }
    updateSuperJump();
  }

  function renderSuper(opts) {
    const force = opts === true || !!opts?.force;
    const forceBottom = !!opts?.scrollBottom;
    if (forceBottom && anchorWin) exitAnchorWindowToTail();
    const wantUnreadAnchor = !!opts?.unreadAnchor;
    const restore = opts?.restore || null;
    const box = $("#super-thread"), wk = $("#super-working");
    const scroller = box.parentElement;
    const drawerSideBySide = isDesktopThreadSideBySide();
    const activeInlineMain = (() => {
      const f = getActiveInlineFocus();
      return f && !f.inDrawer ? f : null;
    })();
    const drawerFreezeMain = !forceBottom && (drawerSideBySide || (!restore && !!activeInlineMain));
    const holdRestore = !forceBottom && (restore || ScrollController.layoutLock?.snap || ScrollController.activeRestore());
    const initialBottomLock = !forceBottom && !holdRestore && !activeThreadRoot && !anchorWin
      && ScrollController.isBottomInitialAnchor();
    const stickBottomLock = !forceBottom && !holdRestore && !activeThreadRoot && !anchorWin
      && ScrollController.isForceBottomActive();
    const activeJumping = !!activeJump;
    const shouldApplyUnreadAnchor = (wantUnreadAnchor || !unreadAnchorApplied) && !forceBottom && !holdRestore && !activeThreadRoot && !activeJumping && !anchorWin && view === "collie";
    const needDistRead = !forceBottom && !drawerFreezeMain && !anchorWin && !holdRestore && !initialBottomLock && !stickBottomLock && !shouldApplyUnreadAnchor;
    const distBefore = needDistRead ? (scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight) : 0;
    const atBottom = forceBottom ? true : (drawerFreezeMain || anchorWin) ? false : holdRestore ? !!holdRestore.atBottom : (initialBottomLock || stickBottomLock || shouldApplyUnreadAnchor || distBefore <= AT_BOTTOM_PX);
    if (forceBottom) {
      ScrollController.armBottomStick({ forceMs: 4000 });
    } else if (drawerFreezeMain || anchorWin) {
      ScrollController.clearForceBottom();
    } else if (holdRestore && !holdRestore.atBottom) {
      ScrollController.releaseBottomStick();
    }
    const flashHighlighting = flashEntry.until > Date.now();
    const suppressAutoBottom = activeJumping || flashHighlighting;
    const needLiveAnchor = (!atBottom || flashHighlighting) && !forceBottom && !holdRestore && !activeJumping && !shouldApplyUnreadAnchor && !ScrollController.isUnreadInitialAnchor();
    let liveAnchor = null;
    let liveAnchorCaptured = false;
    const ensureLiveAnchor = () => {
      if (!needLiveAnchor || liveAnchorCaptured) return liveAnchor;
      liveAnchorCaptured = true;
      liveAnchor = (activeInlineMain?.entryId ? captureEntryAnchor(scroller, activeInlineMain.entryId, { pinScreen: true }) : null)
        || captureCollieAnchor(scroller);
      return liveAnchor;
    };
    const prevScrollTop = needLiveAnchor ? scroller.scrollTop : 0;
    const wasWorking = !wk.hidden && !wk.classList?.contains?.("is-ack-leaving");
    const wasSilentAck = !wk.hidden && !!wk.classList?.contains?.("is-ack-flash");
    const prevBusy = wasWorking ? wk.textContent : "";
    const r = sup.router || {};
    const allEntries = chatEntries();
    reconcileStaleReplyTo(allEntries);
    for (const e of allEntries) {
      if (e.id && e.pick && pickedReplyOpts.has(e.id) && !pickedReplyOpts.get(e.id)?.sending) {
        pickedReplyOpts.delete(e.id);
      }
    }

    const wasWkHidden = !!wk.hidden;
    const collieEl = $("#v-collie");
    const collieVisible = view === "collie" && !document.hidden && !collieEl?.classList?.contains("is-parked");
    const canWkEnterFlip = wasWkHidden && !force && !wantUnreadAnchor && !shouldApplyUnreadAnchor
      && !holdRestore && !suppressAutoBottom && !drawerFreezeMain && !anchorWin && !olderBusy
      && !opts?.noEnterAnim && collieVisible && !prefersReducedMotion()
      && !(collieInitialAnchor?.mode === "unread")
      && !(collieInitialAnchor?.mode === "unread-auto" && !collieInitialAnchor.atBottom)
      && (forceBottom ? isCollieNearBottom(scroller) : atBottom);
    let wkEnterSnap = null;
    const onBeforeWorkingShow = canWkEnterFlip
      ? () => { wkEnterSnap = captureWorkingEnterFlip(box, scroller, wk); }
      : null;

    const { busy, busyChanged, topBarChanged } = syncSuperChrome(r, allEntries, wk, opts, {
      drawerSideBySide, wasWorking, wasSilentAck, prevBusy, ensureLiveAnchor, onBeforeWorkingShow,
    });
    const wkMountedNow = wasWkHidden && !wk.hidden;
    const isEmptyChat = !allEntries.length && !pendingSays.length && !sup.entries.some((e) => e && !isPendingChatDelete(e.id));
    const knownEntries = allKnownEntries();
    const onbHistoryFreeNow = onbHistoryFree(allEntries);
    const onbActiveNow = view === "collie" && !cachePreAuth && onbActive(onbHistoryFreeNow);
    if (onbActiveNow && onb.loadState === "") loadOnboarding();
    applyOnbComposer(onbActiveNow ? onbPhase() : "inactive");
    const pendList = activePending();
    const pinList = activePinned();
    ensureSuperAsksFresh();
    const { curThreadInfo, knownThreadInfo } = syncSuperUnreadAndThreads(allEntries, knownEntries, isEmptyChat, {
      shouldApplyUnreadAnchor, atBottom,
    });

    const curDayStamp = dayBounds();
    unreadSepDirty = false;
    const openFilePathNow = !$("#file-view")?.hidden ? (fvCur?.reqPath || "") : "";
    const routerAuthErr = !onbActiveNow ? routerAuthNoticeError(r) : null;
    const routerRegionErr = !onbActiveNow && !routerAuthErr ? routerRegionNoticeError(r) : null;
    const willAnchorAtUnread = shouldApplyUnreadAnchor && !!sessionUnreadMarkerId;
    const mainAtBottomForMsg = !anchorWin && !willAnchorAtUnread && (forceBottom || shouldApplyUnreadAnchor || initialBottomLock || stickBottomLock || (scroller ? isCollieNearBottom(scroller) : true));
    lastMsgNearBottom = mainAtBottomForMsg;
    const retryingInBanner = !!(busy && isSuperWorkingRetrying(r) && !drawerSideBySide && !anchorWin);
    const msgCtx = computeMsgStateContext(allEntries, {
      inDrawer: false,
      atBottom: mainAtBottomForMsg,
      retryingInBanner,
    });
    const nextBodyKey = computeSuperBodyKey({
      isEmptyChat, allEntries, msgCtx, curDayStamp, pendList, pinList, onbActiveNow, routerAuthErr, routerRegionErr,
    });

    lastSuperFastSig = computeSuperFastSig(allEntries);
    if (view === "collie" && !cachePreAuth) {
      const nbSig = [
        sup.entries.length,
        sup.entries[sup.entries.length - 1]?.id || "",
        workerStateFingerprint(),
        pendList.map((p) => p.id).join(","),
        sup.tasks_sig || "",
      ].join("|");
      scheduleNotebookRefresh(nbSig);
    }

    const progSeqBefore = programmaticScrollSeq;
    const prevInRenderSuper = _inRenderSuper;
    _inRenderSuper = true;
    let newTailCollieEl = null;
    let pendingOptFlips = null;
    let wkEnterSkipped = false;
    try {
      if (!force && nextBodyKey === superBodyKey && (!canPatchSuperDom(box) || box.firstElementChild)) {
        renderPendingBar({ skipJump: true, entries: knownEntries, threadInfo: knownThreadInfo });
        syncActiveFileMarks(box, openFilePathNow);
        if (!busyChanged && !topBarChanged && !shouldApplyUnreadAnchor && !holdRestore && !forceBottom) {
          syncActiveThreadMarks(knownThreadInfo, { skipMenu: true });
          if (activeThreadRoot) syncThreadDrawer();
          updateSuperJump();
          return;
        }
        syncActiveThreadMarks(knownThreadInfo, { skipMenu: true });
        if (activeThreadRoot) syncThreadDrawer();
      } else {
        const items = buildSuperThreadItems({
          r, allEntries, knownEntries, onbActiveNow, isEmptyChat, curThreadInfo, knownThreadInfo,
          pendList, pinList, curDayStamp, msgCtx, routerAuthErr, routerRegionErr,
        });
        superBodyKey = nextBodyKey;
        _lastRenderedSuperEntries = allEntries.slice();
        const patched = applySuperThreadDomPatch(box, scroller, items, {
          opts, force, wantUnreadAnchor, restore, suppressAutoBottom, shouldApplyUnreadAnchor,
          drawerFreezeMain, atBottom, ensureLiveAnchor, busyChanged, topBarChanged,
          holdRestore, forceBottom, knownEntries, knownThreadInfo, openFilePathNow,
        });
        newTailCollieEl = patched.newTailCollieEl;
        pendingOptFlips = patched.pendingOptFlips;
        if (patched.patchFullRebuild || patched.added > 0) wkEnterSkipped = true;
        if (patched.earlyReturn) return;
      }
      reconcileSuperScroll(scroller, box, {
        opts, allEntries, forceBottom, holdRestore, atBottom, suppressAutoBottom,
        shouldApplyUnreadAnchor, activeJumping, topBarChanged,
        liveAnchor, prevScrollTop, newTailCollieEl,
      });
    } finally {
      if (pendingOptFlips && pendingOptFlips.length) {
        playOptCollapseFlips(box, scroller, pendingOptFlips, { wk, wkMountedNow });
      } else if (wkEnterSnap && wkMountedNow && !wkEnterSkipped && !topBarChanged) {
        playWorkingEnterFlip(box, scroller, wk, wkEnterSnap);
      }
      _inRenderSuper = prevInRenderSuper;
      if (!isEmptyChat) {
        if (shouldApplyUnreadAnchor && !unreadAnchorApplied) {
          ensureTopicReadSeeded(knownEntries);
        } else {
          syncTopicReadFromMainViewport({ threadInfo: knownThreadInfo, entries: knownEntries, allowDwellArm: true, skipRender: true });
        }
      } else {
        ensureTopicReadSeeded(knownEntries);
      }
      renderCollieThreadsMenu(knownThreadInfo, knownEntries);
      if (programmaticScrollSeq !== progSeqBefore) {
        markProgrammaticScroll();
      }
    }
  }
