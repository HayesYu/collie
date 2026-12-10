  // ───────────────────────────── one agent: conversation
  let showRaw = false;
  function clearDetailLive() {
    lastLive = null;
    const box = $("#live");
    if (box) { box.hidden = true; box.innerHTML = ""; box._html = ""; }
    $("#thread")?.classList?.remove("asking");
  }
  function resetChat(opts = null) {
    cancelChatPatchDraw();
    const th = $("#thread");
    clearStartupFallback(th);
    stopTlLiveTicker(th);
    if (!opts?.preserveBriefPref) {
      cancelBriefAutoCollapse(th);
      th._taskBriefManualState = null;
      th._startupBriefAutoExpanded = false;
      th._hadRealProgress = false;
    } else if (th._hadRealProgress) {
      cancelBriefAutoCollapse(th);
      th._startupBriefAutoExpanded = false;
    }
    th.innerHTML = "";
    clearDetailLive();
    cancelThreadStreamPacer(th);
    th._streamSeenSegs = null;
    stopStreamBottomFollow(th);
    cancelThreadScrollPin(th);
    clearEarlierLoadTimers(th);
    th._hasInitialTaskAtTop = false;
    th._earlierIdentity = "";
    th._pendingReconnectAnchor = null;
    const keepTl = opts?.preserveTlState ? th._tlState : null;
    clearTimeout(th._chunkTimer);
    th._chunkTimer = 0;
    th._chunking = false;
    th._backfilling = false;
    th._startBackfill = null;
    th._fillViewportTail = null;
    th._chunkState = null;
    th._renderedCacheKey = "";
    th._rawMsgsSig = "";
    th._tailCacheKey = "";
    th._tailRawSig = "";
    th._sig = ""; th._dataSigAll = ""; th._msgs = null; th._blocks = null; th._turnIds = null; th._turnDataSigs = null; th._turnRunFlags = null; th._turnContentKeys = null; th._tlState = keepTl; th._hasRunningStep = false; th._isEnded = false; th._lastLiveWorking = undefined; th._lastLiveWaiting = undefined; th._older = null; th._restore = null; th._expandedPromptKeys = null; th._openCompactKeys = null; showRaw = false;
  }
  function openChat(id, restore = null) {
    cancelChatPatchDraw();
    chatPatchDrawFlush = null;
    if (streamRetryTimer) { clearTimeout(streamRetryTimer); streamRetryTimer = 0; }
    if (stream) { try { stream.close(); } catch {} stream = null; }
    const cacheKey = "p:" + id;
    const es = openES(paneURL(id, "chat"));
    stream = es;
    attachPaneStreamRecovery(es, id, "chat");
    const alive = () => id === current && curMode() === "chat" && stream === es;
    const th = $("#thread");
    let receivedPatch = false;
    es.addEventListener("reset", () => {
      if (!alive()) return;
      cancelChatPatchDraw();
      if (!receivedPatch && ((th._renderedCacheKey === cacheKey && !!(th._blocks || th._sig)) || (th._tailCacheKey === cacheKey && !!th._chunking))) {
        th._msgs = null;
        th._base = undefined;
        th._older = null;
        th._olderEarlier = 0;
        return;
      }
      if (receivedPatch) clearThreadEarlierCache(cacheKey);
      resetChat({ preserveBriefPref: true, preserveTlState: true });
    });
    clearStartupFallback(th);
    resetEarlier(th, (c) => paneURL(id, "earlier") + "?before=" + c, cacheKey);
    th._restore = restore && !restore.atBottom ? restore : null;
    th._redraw = () => alive() && drawThread(threadMsgs(th), th, undefined, { cacheKey });
    if (!th._msgs && !(th._renderedCacheKey === cacheKey && th._sig)) primeThread(th, cacheKey);
    const showPane = (msgs) => {
      keepThread(cacheKey, msgs);
      keepThreadPlan(cacheKey, th._serverPlan || null);
      if (th._older && th._older.length) keepThreadEarlier(cacheKey, msgs, earlierCursor(th));
      drawThread(msgs, th, undefined, { cacheKey });
      if (!th._chunking) th._renderedCacheKey = cacheKey;
    };
    chatPatchDrawFlush = (explicitMsgs) => {
      if (!alive()) return;
      showPane(explicitMsgs !== null ? explicitMsgs : threadMsgs(th));
    };
    const scheduleShowPane = (explicitMsgs = null) => {
      chatPatchDrawPending = true;
      chatPatchDrawMsgs = explicitMsgs;
      if (typeof requestAnimationFrame !== "function" || (typeof document !== "undefined" && document.hidden)) {
        flushChatPatchDraw();
        return;
      }
      if (chatPatchDrawRAF) return;
      let ranSync = false;
      const rafId = requestAnimationFrame(() => {
        ranSync = true;
        chatPatchDrawRAF = 0;
        flushChatPatchDraw();
      });
      if (ranSync) return;
      if (!rafId) {
        flushChatPatchDraw();
        return;
      }
      chatPatchDrawRAF = rafId;
    };
    let metaAgent = false;
    let metaStatus = "";
    es.addEventListener("meta", (e) => {
      if (!alive()) return;
      const meta = JSON.parse(e.data);
      const v = find(id);
      const w = findWorkerForPane(id, v);
      metaAgent = !!(meta && meta.kind && meta.status !== "shell");
      metaStatus = meta?.status || "";
      if (meta && meta.structured === true) {
        syncStartupStatus(th, meta.status || "", { structured: true });
        return;
      }
      if (meta && meta.status && !th._msgs?.length) {
        syncStartupStatus(th, meta.status);
      }
      if (meta && meta.structured === false && !th._msgs?.length && (isKnownAgentPane(id, v, w) || metaAgent || isMetaPending(v))) {
        scheduleStartupFallback(th, {
          task: w?.task || "",
          paneId: id,
          scope: "detail",
          isAlive: alive,
          liveAgent: (v && v.is_agent) ? v : { status: w?.status || (meta?.status && meta.status !== "shell" ? meta.status : "starting"), created_at: w?.created_at },
          supW: w,
          status: metaStatus,
        });
        renderStartupPlaceholder(th, w?.task || "");
      }
    });
    es.addEventListener("patch", (e) => {
      if (!alive()) return;
      receivedPatch = true;
      applyPatch(th, JSON.parse(e.data));
      if (th._msgs?.length) clearStartupFallback(th);
      scheduleShowPane(null);
    });
    es.addEventListener("messages", (e) => {
      if (!alive()) return;
      receivedPatch = true;
      const incoming = JSON.parse(e.data);
      if (Array.isArray(incoming) && incoming.length) {
        th._msgs = incoming;
        clearStartupFallback(th);
      }
      scheduleShowPane(incoming);
    }); // an older computer
    es.addEventListener("log", (e) => {
      if (!alive()) return;
      const d = JSON.parse(e.data);
      drawFallback(d.text, {
        isAlive: alive,
        paneId: id,
        metaAgent,
        status: metaStatus,
        alert: d.alert,
        bootOnly: d.boot_only,
        ready: d.ready,
        detail: d.detail,
      });
    });
    es.addEventListener("live", (e) => {
      if (!alive()) return;
      const lv = JSON.parse(e.data);
      if (lv && lv.status !== "working" && chatPatchDrawPending) flushChatPatchDraw();
      if (lv && lv.status) {
        metaStatus = lv.status;
        if (!th._msgs?.length) syncStartupStatus(th, lv.status, lv);
      }
      drawLive(lv);
    });
    es.addEventListener("gone", () => { if (!alive()) return; flushChatPatchDraw(); flushThreadStreamPacer(th); clearStartupFallback(th); clearDetailLive(); $("#gone").hidden = false; closeStream(); });
  }
  // Threads on a .viewer.chatbg scroll the viewer around them.
  const scroller = (el) => el.closest(".viewer.chatbg") || el;
  const nearBottom = (el) => { const s = scroller(el); return s.scrollHeight - s.scrollTop - s.clientHeight < 80; };

  const THREAD_PIN_DELAYS = [120, 240, 360, 600, 1000];
  const activeThreadScrollPins = new Set();

  function bindThreadScrollPinAbort(sc) {
    if (!sc || sc._pinAbortBound || typeof sc.addEventListener !== "function") return;
    sc._pinAbortBound = true;
    const abortByGesture = (ev) => {
      const el = sc._activePinEl;
      if (el && el._scrollPin) {
        cancelThreadScrollPin(el, { userAction: true });
      }
      const streamEl = sc._activeStreamEl || el;
      if (streamEl && streamEl._streamFollowBottom) {
        stopStreamBottomFollow(streamEl, { userAction: true });
      }
      if (el && typeof el._onUserScrollAbort === "function") {
        el._onUserScrollAbort(ev);
      } else if (typeof sc._onUserScrollAbort === "function") {
        sc._onUserScrollAbort(ev);
      }
    };
    sc.addEventListener("wheel", abortByGesture, { passive: true });
    sc.addEventListener("touchstart", abortByGesture, { passive: true });
    sc.addEventListener("touchmove", abortByGesture, { passive: true });
    sc.addEventListener("pointerdown", abortByGesture, { passive: true });
    sc.addEventListener("keydown", (ev) => {
      const k = ev?.key;
      if (k === "ArrowUp" || k === "ArrowDown" || k === "PageUp" || k === "PageDown" || k === "Home" || k === "End" || k === " ") {
        abortByGesture(ev);
      }
    }, { passive: true });
    sc.addEventListener("scroll", () => {
      const streamEl = sc._activeStreamEl;
      if (streamEl && streamEl._streamFollowBottom && !streamEl._streamScrollApplying) {
        const st0 = sc.scrollTop;
        const sh0 = sc.scrollHeight;
        const ch0 = sc.clientHeight;
        const dist0 = sh0 - st0 - ch0;
        if (streamEl._streamHasWrittenST && st0 < streamEl._streamLastWrittenST - 4 && dist0 > 8) {
          stopStreamBottomFollow(streamEl, { userAction: true });
        } else if (streamEl._streamHasWrittenST && st0 > streamEl._streamLastWrittenST + 4) {
          streamEl._streamLastWrittenST = Math.min(st0, Math.max(0, sh0 - ch0));
        }
      }
      const el = sc._activePinEl;
      const pin = el?._scrollPin;
      if (!pin || pin.sc !== sc || pin.applying) return;
      const st = sc.scrollTop;
      const sh = sc.scrollHeight;
      const ch = sc.clientHeight;
      if (pin.mode === "bottom") {
        const distBottom = sh - st - ch;
        if (pin.hasWritten && st < pin.lastWrittenST - 4 && distBottom > 8) {
          cancelThreadScrollPin(el, { userAction: true });
          if (el.id === "wd-thread") el._trackedAtBottom = false;
          return;
        }
        if (pin.hasWritten && st > pin.lastWrittenST + 4) {
          pin.lastWrittenST = Math.min(st, Math.max(0, sh - ch));
        }
        return;
      }
      if (pin.mode === "anchor") {
        if (Math.abs(st - pin.lastWrittenST) <= 4) return;
        const resolved = resolvePrependAnchor(el, sc, pin.anchors);
        if (resolved && typeof resolved.node.getBoundingClientRect === "function" && typeof sc.getBoundingClientRect === "function") {
          const curRelTop = resolved.node.getBoundingClientRect().top - sc.getBoundingClientRect().top;
          if (Math.abs(curRelTop - resolved.anchor.relTop) <= 4) {
            pin.lastWrittenST = st;
            pin.baseSH = sh;
            pin.baseST = st;
            return;
          }
        }
        cancelThreadScrollPin(el, { userAction: true });
      }
    }, { passive: true });
    sc.addEventListener("load", () => {
      const el = sc._activePinEl;
      if (el && el._scrollPin) reconcileThreadScrollPin(el);
    }, { capture: true, passive: true });
  }

  function setDetailsOpenProgrammatic(det, wantOpen) {
    if (!det) return false;
    const next = !!wantOpen;
    if (!!det.open === next) return false;
    if (det._progToggleTimer) {
      clearTimeout(det._progToggleTimer);
      det._progToggleTimer = 0;
    }
    det._programmaticToggle = true;
    det.open = next;
    if (det._programmaticToggle && typeof setTimeout === "function") {
      det._progToggleTimer = setTimeout(() => {
        det._progToggleTimer = 0;
        det._programmaticToggle = false;
      }, 0);
    }
    return true;
  }
  function consumeProgrammaticToggle(det) {
    if (!det || !det._programmaticToggle) return false;
    det._programmaticToggle = false;
    if (det._progToggleTimer) {
      clearTimeout(det._progToggleTimer);
      det._progToggleTimer = 0;
    }
    return true;
  }

  function cancelFoldRevealScroll(sc) {
    if (!sc || typeof sc._foldRevealCancel !== "function") return;
    const fn = sc._foldRevealCancel;
    sc._foldRevealCancel = null;
    try { fn(); } catch {}
  }

  function estimateFoldExpandedBottom(foldEl, foldRect) {
    if (!foldEl || !foldRect) return 0;
    let extra = 0;
    let shell = null;
    try {
      shell = foldEl.querySelector?.(":scope > .tl-rail-shell, :scope > .wd-task-fold-shell, :scope > .tl-det-shell") || null;
    } catch {}
    if (!shell && foldEl.children) {
      for (const ch of foldEl.children) {
        const cl = ch?.classList;
        if (cl && (cl.contains("tl-rail-shell") || cl.contains("wd-task-fold-shell") || cl.contains("tl-det-shell"))) {
          shell = ch;
          break;
        }
      }
    }
    if (shell && typeof shell.getBoundingClientRect === "function") {
      const shellH = shell.getBoundingClientRect().height || 0;
      const inner = shell.querySelector?.(".tl-rail-inner, .wd-task-fold-body, .tl-detail") || shell.firstElementChild;
      let targetH = 0;
      if (inner) {
        let mt = 0, mb = 0;
        if (typeof getComputedStyle === "function") {
          try {
            const cs = getComputedStyle(inner);
            mt = parseFloat(cs.marginTop) || 0;
            mb = parseFloat(cs.marginBottom) || 0;
          } catch {}
        }
        targetH = Math.max(inner.scrollHeight || 0, inner.offsetHeight || 0) + mt + mb;
      }
      const clip = shell.firstElementChild;
      if (clip) targetH = Math.max(targetH, clip.scrollHeight || 0);
      extra = Math.max(0, targetH - shellH);
    }
    return foldRect.bottom + extra;
  }

  function scrollExpandedFoldIntoView(threadEl, foldEl, headEl = null) {
    if (!threadEl || !foldEl) return false;
    const sc = scroller(threadEl);
    if (!sc || typeof foldEl.getBoundingClientRect !== "function" || typeof sc.getBoundingClientRect !== "function") return false;
    cancelFoldRevealScroll(sc);
    const schedFrame = typeof requestAnimationFrame === "function"
      ? requestAnimationFrame
      : (cb) => setTimeout(() => cb(typeof performance !== "undefined" ? performance.now() : Date.now()), 0);
    const cancelFrame = typeof cancelAnimationFrame === "function" ? cancelAnimationFrame : clearTimeout;

    let cancelled = false;
    let rafId = 0;
    const onUserInterrupt = () => cancel();
    const onKeyInterrupt = (ev) => {
      const k = ev?.key || "";
      if (k === "ArrowUp" || k === "ArrowDown" || k === "PageUp" || k === "PageDown" || k === "Home" || k === "End" || k === " ") {
        cancel();
      }
    };
    const cleanup = () => {
      if (rafId) { cancelFrame(rafId); rafId = 0; }
      sc.removeEventListener?.("wheel", onUserInterrupt);
      sc.removeEventListener?.("touchstart", onUserInterrupt);
      sc.removeEventListener?.("touchmove", onUserInterrupt);
      sc.removeEventListener?.("pointerdown", onUserInterrupt);
      if (typeof window !== "undefined") window.removeEventListener?.("keydown", onKeyInterrupt);
      if (sc._foldRevealCancel === cancel) {
        sc._foldRevealCancel = null;
        sc._foldRevealDriving = false;
      }
    };
    const cancel = () => {
      if (cancelled) return;
      cancelled = true;
      cleanup();
    };
    sc._foldRevealCancel = cancel;
    sc.addEventListener?.("wheel", onUserInterrupt, { passive: true });
    sc.addEventListener?.("touchstart", onUserInterrupt, { passive: true });
    sc.addEventListener?.("touchmove", onUserInterrupt, { passive: true });
    sc.addEventListener?.("pointerdown", onUserInterrupt, { passive: true });
    if (typeof window !== "undefined") window.addEventListener?.("keydown", onKeyInterrupt, { passive: true });

    const measureAndDrive = () => {
      rafId = 0;
      if (cancelled || foldEl.isConnected === false || sc.isConnected === false) { cleanup(); return; }
      const scRect = sc.getBoundingClientRect();
      if (!scRect || scRect.height <= 0) { cleanup(); return; }
      const foldRect = foldEl.getBoundingClientRect();
      const headRect = (headEl && typeof headEl.getBoundingClientRect === "function")
        ? headEl.getBoundingClientRect()
        : foldRect;
      const targetBottom = estimateFoldExpandedBottom(foldEl, foldRect);
      const padBottom = 16;
      const padTop = 16;
      if (targetBottom <= scRect.bottom - 6) { cleanup(); return; }
      const needDelta = (targetBottom - scRect.bottom) + padBottom;
      const headRelTop = headRect.top - scRect.top;
    const maxDelta = Math.max(0, headRelTop - padTop);
      const delta = Math.min(needDelta, maxDelta);
      if (delta <= 2) { cleanup(); return; }

      if (sc._foldRevealCancel === cancel) sc._foldRevealCancel = null;
      cancelThreadScrollPin(threadEl);
      sc._foldRevealCancel = cancel;
      sc._foldRevealDriving = true;
      const startST = sc.scrollTop;
      const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
      if (reduced) {
        const maxNow = Math.max(0, (sc.scrollHeight || 0) - (sc.clientHeight || 0));
        const nextST = Math.min(startST + delta, maxNow > 0 ? maxNow : startST + delta);
        markProgrammaticScroll(80);
        sc.scrollTop = nextST;
        if (threadEl.id === "wd-thread") threadEl._trackedAtBottom = nearBottom(threadEl);
        if (threadEl.id === "super-thread") syncCollieResizeBaseline();
        cleanup();
        return;
      }

      const durMs = 260;
      const t0 = typeof performance !== "undefined" ? performance.now() : Date.now();
      let lastWrittenST = startST;
      const step = (now) => {
        rafId = 0;
        if (cancelled || foldEl.isConnected === false || sc.isConnected === false) { cleanup(); return; }
        if (Math.abs(sc.scrollTop - lastWrittenST) > 4) { cancel(); return; }
        const curNow = typeof now === "number" ? now : (typeof performance !== "undefined" ? performance.now() : Date.now());
        const p = Math.min(1, Math.max(0, (curNow - t0) / durMs));
        const eased = 1 - Math.pow(1 - p, 3);
        const maxNow = Math.max(0, (sc.scrollHeight || 0) - (sc.clientHeight || 0));
        const desired = startST + delta * eased;
        const clamped = maxNow > 0 ? Math.min(desired, maxNow) : desired;
        markProgrammaticScroll(60);
        sc.scrollTop = clamped;
        lastWrittenST = sc.scrollTop;
        if (p < 1) {
          rafId = schedFrame(step);
        } else {
          if (threadEl.id === "wd-thread") threadEl._trackedAtBottom = nearBottom(threadEl);
          if (threadEl.id === "super-thread") syncCollieResizeBaseline();
          cleanup();
        }
      };
      rafId = schedFrame(step);
    };

    rafId = schedFrame(measureAndDrive);
    return true;
  }

  function cancelThreadScrollPin(el) {
    if (!el) return;
    cancelFoldRevealScroll(scroller(el));
    el._scrollPinGen = (el._scrollPinGen || 0) + 1;
    const pin = el._scrollPin;
    el._scrollPin = null;
    activeThreadScrollPins.delete(el);
    if (!pin) return;
    if (pin.raf1 && typeof cancelAnimationFrame === "function") cancelAnimationFrame(pin.raf1);
    if (pin.raf2 && typeof cancelAnimationFrame === "function") cancelAnimationFrame(pin.raf2);
    if (pin.timer) clearTimeout(pin.timer);
    pin.raf1 = 0;
    pin.raf2 = 0;
    pin.timer = 0;
    if (pin.sc && pin.sc._activePinEl === el) pin.sc._activePinEl = null;
  }

  function reconcileThreadScrollPin(el) {
    const pin = el?._scrollPin;
    if (!pin) return false;
    const sc = pin.sc;
    if (!sc || el.isConnected === false || sc.isConnected === false) {
      cancelThreadScrollPin(el);
      return false;
    }
    if (pin.mode === "bottom") {
      if (el.id === "wd-thread" && (el._trackedAtBottom === false || el._restore)) {
        cancelThreadScrollPin(el);
        return false;
      }
      const sh = sc.scrollHeight;
      const ch = sc.clientHeight;
      const st = sc.scrollTop;
      if (ch <= 0 || sh <= ch) return false;
      const distBottom = sh - st - ch;
      if (pin.hasWritten && st < pin.lastWrittenST - 4 && distBottom > 8) {
        cancelThreadScrollPin(el);
        if (el.id === "wd-thread") el._trackedAtBottom = false;
        return false;
      }
      if (distBottom > 1) {
        pin.applying = true;
        markProgrammaticScroll(120);
        try {
          sc.scrollTop = sh;
        } finally {
          pin.applying = false;
        }
      }
      pin.lastWrittenST = Math.min(sc.scrollTop, Math.max(0, sc.scrollHeight - sc.clientHeight));
      pin.hasWritten = true;
      if (el.id === "wd-thread") el._trackedAtBottom = true;
      return true;
    }
    if (pin.mode === "anchor") {
      const sh = sc.scrollHeight;
      const ch = sc.clientHeight;
      const st = sc.scrollTop;
      if (ch <= 0) return false;
      const resolved = resolvePrependAnchor(el, sc, pin.anchors, pin);
      if (Math.abs(st - pin.lastWrittenST) > 4) {
        if (resolved && typeof resolved.node.getBoundingClientRect === "function" && typeof sc.getBoundingClientRect === "function") {
          const curRelTop = resolved.node.getBoundingClientRect().top - sc.getBoundingClientRect().top;
          if (Math.abs(curRelTop - resolved.anchor.relTop) <= 4) {
            pin.lastWrittenST = st;
            pin.baseSH = sh;
            pin.baseST = st;
            return true;
          }
        }
        cancelThreadScrollPin(el);
        return false;
      }
      if (resolved && typeof resolved.node.getBoundingClientRect === "function" && typeof sc.getBoundingClientRect === "function") {
        const curRelTop = resolved.node.getBoundingClientRect().top - sc.getBoundingClientRect().top;
        const delta = curRelTop - resolved.anchor.relTop;
        if (Math.abs(delta) > 0.5) {
          const prevOA = sc.style ? sc.style.overflowAnchor : "";
          if (sc.style) sc.style.overflowAnchor = "none";
          pin.applying = true;
          markProgrammaticScroll(120);
          try {
            sc.scrollTop = Math.max(0, st + delta);
          } finally {
            pin.applying = false;
            if (sc.style) sc.style.overflowAnchor = prevOA;
          }
        }
        pin.lastWrittenST = sc.scrollTop;
        pin.baseSH = sc.scrollHeight;
        pin.baseST = sc.scrollTop;
        return true;
      }
      if (pin.allowSHFallback && getThreadTurnNodes(el).length === pin.commitTurnCount) {
        const shDelta = sh - pin.baseSH;
        if (Math.abs(shDelta) > 0.5) {
          const prevOA = sc.style ? sc.style.overflowAnchor : "";
          if (sc.style) sc.style.overflowAnchor = "none";
          pin.applying = true;
          markProgrammaticScroll(120);
          try {
            sc.scrollTop = Math.max(0, pin.baseST + shDelta);
          } finally {
            pin.applying = false;
            if (sc.style) sc.style.overflowAnchor = prevOA;
          }
          pin.lastWrittenST = sc.scrollTop;
          pin.baseSH = sc.scrollHeight;
          pin.baseST = sc.scrollTop;
          return true;
        }
      }
    }
    return false;
  }

  function armThreadScrollPin(el, mode, opts = null) {
    if (!el) return;
    const sc = scroller(el);
    if (!sc) return;
    if (sc._stickRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(sc._stickRAF);
      sc._stickRAF = 0;
    }
    cancelThreadScrollPin(el);
    bindThreadScrollPinAbort(sc);
    const gen = (el._scrollPinGen || 0) + 1;
    el._scrollPinGen = gen;
    const delays = opts?.delays || THREAD_PIN_DELAYS;
    const pin = {
      mode,
      gen,
      el,
      sc,
      raf1: 0,
      raf2: 0,
      timer: 0,
      applying: false,
      hasWritten: mode === "anchor" ? true : !!opts?.hasWritten,
      lastWrittenST: typeof opts?.lastWrittenST === "number" ? opts.lastWrittenST : (sc.scrollTop || 0),
      anchors: opts?.anchors || null,
      baseSH: typeof opts?.baseSH === "number" ? opts.baseSH : 0,
      baseST: typeof opts?.baseST === "number" ? opts.baseST : 0,
      allowSHFallback: !!opts?.allowSHFallback,
      commitTurnCount: typeof opts?.commitTurnCount === "number" ? opts.commitTurnCount : 0,
      mutatedNodes: opts?.mutatedNodes || null,
      mutatedTurnIds: opts?.mutatedTurnIds || null,
    };
    el._scrollPin = pin;
    sc._activePinEl = el;
    activeThreadScrollPins.add(el);

    if (mode === "bottom" && !opts?.deferImmediate && !opts?.skipInitialWrite) {
      reconcileThreadScrollPin(el);
    }

    const stillActive = () => el._scrollPin === pin && el._scrollPinGen === gen;
    if (typeof requestAnimationFrame === "function") {
      pin.raf1 = requestAnimationFrame(() => {
        pin.raf1 = 0;
        if (!stillActive()) return;
        reconcileThreadScrollPin(el);
        if (!stillActive()) return;
        pin.raf2 = requestAnimationFrame(() => {
          pin.raf2 = 0;
          if (!stillActive()) return;
          reconcileThreadScrollPin(el);
        });
      });
    }
    let idx = 0;
    let prevAt = 0;
    const scheduleNext = () => {
      if (!stillActive()) return;
      if (idx >= delays.length) {
        cancelThreadScrollPin(el);
        return;
      }
      const nextAt = delays[idx++];
      const wait = Math.max(0, nextAt - prevAt);
      prevAt = nextAt;
      pin.timer = setTimeout(() => {
        pin.timer = 0;
        if (!stillActive()) return;
        reconcileThreadScrollPin(el);
        if (!stillActive()) return;
        if (idx >= delays.length) {
          cancelThreadScrollPin(el);
        } else {
          scheduleNext();
        }
      }, wait);
    };
    scheduleNext();
  }

  function armThreadBottomPin(el, opts = null) {
    armThreadScrollPin(el, "bottom", opts);
  }
  function armThreadAnchorPin(el, opts = null) {
    armThreadScrollPin(el, "anchor", opts);
  }
  function reconcileActiveThreadScrollPins() {
    if (!activeThreadScrollPins.size) return;
    for (const el of [...activeThreadScrollPins]) reconcileThreadScrollPin(el);
  }
  function reconcileThreadScrollPinFor(root) {
    if (!activeThreadScrollPins.size || !root) return;
    if (root._scrollPin) {
      reconcileThreadScrollPin(root);
      return;
    }
    const th = typeof root.closest === "function" ? root.closest(".thread") : null;
    if (th && th._scrollPin) {
      reconcileThreadScrollPin(th);
      return;
    }
    for (const el of [...activeThreadScrollPins]) {
      if (el === root || (typeof root.contains === "function" && root.contains(el)) || (typeof el.contains === "function" && el.contains(root))) {
        reconcileThreadScrollPin(el);
      }
    }
  }
  function scheduleAutoLoadEarlier(el) {
    if (!el || el._autoLoadEarlierTimer || el._hasInitialTaskAtTop || !el._earlierURL || el._loadingEarlier || el._earlierFailed || earlierCursor(el) <= 0) return;
    const s = scroller(el);
    if (!s || s.scrollHeight > s.clientHeight + 100) return;
    const gen = el._earlierGen || 0;
    el._autoLoadEarlierTimer = setTimeout(() => {
      el._autoLoadEarlierTimer = 0;
      if ((el._earlierGen || 0) !== gen) return;
      if (!el._hasInitialTaskAtTop && !el._loadingEarlier && !el._earlierFailed && earlierCursor(el) > 0) loadEarlier(el, { auto: true });
    });
  }

  const stick = (el, was, opts = null) => {
    if (!was) return;
    const s = scroller(el);
    if (!s) return;
    if (s._stickRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(s._stickRAF);
      s._stickRAF = 0;
    }
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    const gap = s.scrollHeight - s.scrollTop - s.clientHeight;
    const isStreaming = !!(opts?.streaming || el._streamPacer?.active);
    if (!reduced && (isStreaming || (opts?.smooth && gap > 2 && gap <= 360))) {
      startStreamBottomFollow(el);
      return;
    }
    stopStreamBottomFollow(el);
    armThreadBottomPin(el);
  };

  function samePatchStepId(aId, bId) {
    if (!aId || !bId || aId === bId) return true;
    const ma = /^(thought|tool):(\d+):\d+$/.exec(aId);
    const mb = /^(thought|tool):(\d+):\d+$/.exec(bId);
    return !!(ma && mb && ma[1] === mb[1] && ma[2] === mb[2]);
  }
  function samePatchMsg(a, b) {
    if (!a || !b) return false;
    if (a.kind !== b.kind) return false;
    if (a.turn_id && b.turn_id && a.turn_id !== b.turn_id && a.turn_id !== "turn-0" && b.turn_id !== "turn-0") return false;
    if (a.step_id && b.step_id && !samePatchStepId(a.step_id, b.step_id)) return false;
    if (a.started_at && b.started_at && a.started_at !== b.started_at) return false;
    if ((a.name || "") !== (b.name || "")) return false;
    const at = String(a.text || "");
    const bt = String(b.text || "");
    const nt = Math.min(at.length, bt.length, 64);
    if (nt > 0 && at.slice(0, nt) !== bt.slice(0, nt)) return false;
    const ai = String(a.input || "");
    const bi = String(b.input || "");
    const ni = Math.min(ai.length, bi.length, 64);
    if (ni > 0 && ai.slice(0, ni) !== bi.slice(0, ni)) return false;
    return true;
  }
  function findCachedPrefixOverlap(cachedMsgs, incoming) {
    if (!Array.isArray(cachedMsgs) || !cachedMsgs.length || !Array.isArray(incoming) || !incoming.length) return -1;
    for (let i = 0; i < cachedMsgs.length; i++) {
      const overlapLen = Math.min(cachedMsgs.length - i, incoming.length);
      const headCheck = Math.min(overlapLen, 6);
      let ok = true;
      for (let k = 0; k < headCheck; k++) {
        if (!samePatchMsg(cachedMsgs[i + k], incoming[k])) {
          ok = false;
          break;
        }
      }
      if (ok && overlapLen > headCheck) {
        const mid = Math.floor(overlapLen / 2);
        if (!samePatchMsg(cachedMsgs[i + mid], incoming[mid])) ok = false;
      }
      if (ok) return i;
    }
    return -1;
  }

  function applyPatch(el, p) {
    if (p && typeof p.pos === "number" && typeof p.append_text === "string" && p.append_text.length > 0) {
      const curList = el._msgs, curBase = el._base;
      if (Array.isArray(curList) && typeof curBase === "number" && p.base === curBase) {
        const idx = p.pos - curBase;
        if (idx >= 0 && idx < curList.length && curList[idx]) {
          const prev = curList[idx];
          const next = { ...prev, text: (prev.text || "") + p.append_text };
          extendDeltaTextHash(prev, next, p.append_text);
          curList[idx] = next;
          if (p.plan !== undefined) el._serverPlan = p.plan || null;
          if (p.earlier !== undefined) el._liveEarlier = p.earlier || 0;
          return threadMsgs(el);
        }
      }
    }
    const incoming = Array.isArray(p?.msgs) ? p.msgs : [];
    let list = el._msgs, base = el._base;
    if (!list || p.from === p.base || p.from < base || p.from > base + list.length) {
      let preservedOlder = false;
      if (list && list.length > 0 && el._older && p.from === p.base && typeof base === "number" && p.base >= base) {
        const shift = p.base - base;
        if (shift < list.length && incoming.length > 0 && samePatchMsg(list[shift], incoming[0])) {
          if (shift > 0) el._older = el._older.concat(list.slice(0, shift));
          preservedOlder = true;
          const sc = scroller(el);
          if (sc && !nearBottom(el) && sc.clientHeight > 0) {
            el._pendingReconnectAnchor = {
              anchors: capturePrependAnchors(el, sc),
              prevST: sc.scrollTop,
              prevSH: sc.scrollHeight,
            };
          }
        }
      }
      if (!preservedOlder && p.from === p.base && incoming.length > 0 && el._earlierIdentity) {
        const ec = getThreadEarlierCache(el._earlierIdentity);
        if (ec && ec.msgs.length) {
          const overlapIdx = findCachedPrefixOverlap(ec.msgs, incoming);
          if (overlapIdx > 0) {
            el._older = ec.msgs.slice(0, overlapIdx);
            el._olderEarlier = ec.earlier;
            preservedOlder = true;
            const sc = scroller(el);
            if (sc && !nearBottom(el) && sc.clientHeight > 0) {
              el._pendingReconnectAnchor = {
                anchors: capturePrependAnchors(el, sc),
                prevST: sc.scrollTop,
                prevSH: sc.scrollHeight,
              };
            }
          } else if (overlapIdx < 0) {
            clearThreadEarlierCache(el._earlierIdentity);
          }
        }
      }
      list = []; base = p.from;
      if (!preservedOlder) {
        el._older = null; // a fresh view: what was loaded before may not join it
        el._olderEarlier = 0;
        el._serverPlan = null;
      }
    }
    list = list.slice(0, p.from - base).concat(incoming);
    if (p.base > base) {
      const dropped = list.slice(0, p.base - base);
      if (el._older) el._older = el._older.concat(dropped);
      else if (p.plan === undefined) {
        for (let i = dropped.length - 1; i >= 0; i--) {
          const dm = dropped[i];
          if (dm && dm.kind === "tool" && tlIsPlanToolName(dm.name) && (dm.detail || dm.input)) {
            el._serverPlan = dm;
            break;
          }
        }
      }
      list = list.slice(p.base - base); base = p.base;
    }
    if (p.plan !== undefined) {
      el._serverPlan = p.plan || null;
    }
    el._msgs = list; el._base = base; el._liveEarlier = p.earlier || 0;
    return threadMsgs(el);
  }
  // A thread's messages: the older ones loaded on request, then the live view.
  const threadMsgs = (el) => (el._older || []).concat(el._msgs || []);
  const earlierCursor = (el) => (el._older ? el._olderEarlier : el._liveEarlier) || 0;
  const WD_EARLIER_AUTO_DELAY_MS = 200;
  const WD_EARLIER_MANUAL_DELAY_MS = 190;
  const WD_EARLIER_MIN_VISIBLE_MS = 420;
  const WD_EARLIER_LEAVE_MS = 300;
  const WD_EARLIER_ENTER_MS = 440;
  const WD_EARLIER_STAGGER_STEP_MS = 40;
  const WD_EARLIER_STAGGER_MAX_MS = 160;
  const WD_EARLIER_ANIM_CAP = 8;
  function clearEarlierLoadTimers(el) {
    if (!el) return;
    clearTimeout(el._earlierLeaveTimer); el._earlierLeaveTimer = 0;
    clearTimeout(el._earlierLoadingDelayTimer); el._earlierLoadingDelayTimer = 0;
    clearTimeout(el._autoLoadEarlierTimer); el._autoLoadEarlierTimer = 0;
    if (el._earlierDwellCancel) { const fn = el._earlierDwellCancel; el._earlierDwellCancel = null; fn(); }
    el._earlierLoadingVisual = false;
    el._earlierLoadingShownAt = 0;
  }
  function earlierRowHTML(state = "loading", opts = null) {
    const cls = state === "idle"
      ? " is-idle"
      : state === "leaving"
        ? " is-leaving"
        : (" is-loading" + (opts?.ready ? " is-ready" : ""));
    const aria = state === "loading" ? ' aria-busy="true"' : ' aria-hidden="true"';
    return `<div class="earlier-row${cls}" role="status" aria-live="polite"${aria}><span class="earlier-dot" aria-hidden="true"><span class="earlier-dot-core"></span></span><span class="earlier-label">${esc(tx("common.loading", "加载中…"))}</span></div>`;
  }
  function findEarlierRow(el) {
    const first = el?.firstElementChild;
    if (first && first.classList?.contains?.("earlier-row")) return first;
    return el?.querySelector?.(":scope > .earlier-row") || null;
  }
  function getThreadTurnNodes(el) {
    const kids = el?.children;
    if (!kids || !kids.length) return [];
    const out = [];
    for (let i = 0; i < kids.length; i++) {
      if (!kids[i].classList?.contains?.("earlier-row")) out.push(kids[i]);
    }
    return out;
  }
  function parseHtmlNodes(html) {
    if (!html || typeof document?.createElement !== "function") return null;
    const tpl = document.createElement("template");
    tpl.innerHTML = html;
    if (!tpl.content || !tpl.content.children) return null;
    const list = Array.from(tpl.content.children);
    return list.length ? list : null;
  }
  function desiredEarlierRowState(el) {
    if (!el) return "none";
    if (el._loadingEarlier) {
      if (el._earlierLoadingDelayTimer && !el._earlierLoadingVisual) {
        return (!el._hasInitialTaskAtTop && el._earlierURL && earlierCursor(el) > 0) ? "idle" : "none";
      }
      return "loading";
    }
    if (el._earlierLeaving) return "leaving";
    if (el._keepEmptyEarlierSlot) {
      const s = scroller(el);
      if (!s || s.scrollTop <= 80) return "leaving";
      el._keepEmptyEarlierSlot = false;
    }
    if (el._hasInitialTaskAtTop) return "none";
    if (el._earlierURL && earlierCursor(el) > 0) return "idle";
    return "none";
  }
  function applyEarlierRowState(row, state, opts = null) {
    if (!row) return;
    const isLoading = state === "loading";
    row.classList?.toggle?.("is-loading", isLoading);
    row.classList?.toggle?.("is-ready", isLoading && !!opts?.ready);
    row.classList?.toggle?.("is-idle", state === "idle");
    row.classList?.toggle?.("is-leaving", state === "leaving");
    if (isLoading) {
      row.setAttribute?.("aria-busy", "true");
      row.removeAttribute?.("aria-hidden");
    } else {
      row.removeAttribute?.("aria-busy");
      row.setAttribute?.("aria-hidden", "true");
    }
    const lbl = row.querySelector?.(".earlier-label");
    const text = tx("common.loading", "加载中…");
    if (lbl && lbl.textContent !== text) lbl.textContent = text;
  }
  function syncEarlierRow(el, state = desiredEarlierRowState(el), opts = null) {
    if (!el) return null;
    const rowOpts = opts || (state === "loading" && el._earlierLoadingVisual ? { ready: true } : null);
    const existing = findEarlierRow(el);
    if (state === "none") {
      if (existing) existing.remove?.();
      return null;
    }
    if (existing) {
      if (existing !== el.firstElementChild && typeof el.insertBefore === "function") {
        el.insertBefore(existing, el.firstElementChild);
      }
      applyEarlierRowState(existing, state, rowOpts);
      return existing;
    }
    const nodes = parseHtmlNodes(earlierRowHTML(state, rowOpts));
    if (nodes && nodes[0] && typeof el.insertBefore === "function") {
      el.insertBefore(nodes[0], el.firstElementChild || null);
      return nodes[0];
    }
    if (typeof el.insertAdjacentHTML === "function") {
      el.insertAdjacentHTML("afterbegin", earlierRowHTML(state, rowOpts));
      return findEarlierRow(el);
    }
    return null;
  }
  function syncEarlierRowPreservingScroll(el, state = desiredEarlierRowState(el), opts = null) {
    if (!el) return null;
    const existing = findEarlierRow(el);
    const willInsert = !existing && state !== "none";
    const willRemove = !!existing && state === "none";
    if (opts?.skipSyncScroll || (!willInsert && !willRemove)) {
      return syncEarlierRow(el, state, opts);
    }
    const scEl = scroller(el);
    if (!scEl) return syncEarlierRow(el, state, opts);
    const prevSH = scEl.scrollHeight;
    const prevST = scEl.scrollTop;
    const prevOA = scEl.style ? scEl.style.overflowAnchor : "";
    if (scEl.style) scEl.style.overflowAnchor = "none";
    const row = syncEarlierRow(el, state, opts);
    const dh = scEl.scrollHeight - prevSH;
    if (Math.abs(dh) > 0.5 && (prevST > 0 || (willInsert && dh > 0 && scEl.scrollHeight > scEl.clientHeight))) {
      markProgrammaticScroll(80);
      scEl.scrollTop = Math.max(0, prevST + dh);
    }
    if (scEl.style) scEl.style.overflowAnchor = prevOA;
    return row;
  }
  function findNodeByAnchorKey(el, key) {
    if (!el || !key) return null;
    const turns = getThreadTurnNodes(el);
    for (let i = 0; i < turns.length; i++) {
      const kids = turns[i]?.children;
      if (!kids || !kids.length) continue;
      for (let j = 0; j < kids.length; j++) {
        if (kids[j]?.dataset?.anchorKey === key) return kids[j];
      }
    }
    return null;
  }
  function findNodeByTurnId(el, turnId) {
    if (!el || !turnId) return null;
    const turns = getThreadTurnNodes(el);
    for (let i = 0; i < turns.length; i++) {
      if (turns[i]?.dataset?.turnId === turnId) return turns[i];
    }
    return null;
  }
  function findNodeByStepAnchor(el, stepId, groupId) {
    if (!el || (!stepId && !groupId) || typeof el.querySelector !== "function") return null;
    const escAttr = (v) => String(v).replace(/["\\]/g, "\\$&");
    const sel = stepId
      ? `.tl-capsule.is-expanded .tl-step[data-step-id="${escAttr(stepId)}"]`
      : `.tl-capsule.is-expanded .tl-step[data-group-id="${escAttr(groupId)}"]`;
    try {
      return el.querySelector(sel) || null;
    } catch {
      return null;
    }
  }
  function capturePrependAnchors(el, scEl) {
    const out = [];
    if (!el || !scEl) return out;
    const turnNodes = getThreadTurnNodes(el);
    if (!turnNodes.length) return out;
    const hasRect = typeof scEl.getBoundingClientRect === "function";
    const scTop = hasRect ? scEl.getBoundingClientRect().top : 0;
    const primaryOut = [];
    const expCapOut = [];
    const turnOut = [];
    for (let i = 0; i < turnNodes.length; i++) {
      const node = turnNodes[i];
      if (typeof node.getBoundingClientRect !== "function") continue;
      const r = node.getBoundingClientRect();
      if (turnOut.length === 0 && r.bottom <= scTop + 0.5 && i < turnNodes.length - 1) continue;
      const turnId = node.dataset?.turnId || "";
      turnOut.push({ node, turnId, anchorKey: "", isTurn: true, top: r.top, relTop: r.top - scTop });
      if (primaryOut.length < 6 && node.children && node.children.length) {
        const kids = node.children;
        for (let j = 0; j < kids.length; j++) {
          const ch = kids[j];
          const ak = ch?.dataset?.anchorKey || "";
          if (!ak || typeof ch.getBoundingClientRect !== "function") continue;
          const cr = ch.getBoundingClientRect();
          if (primaryOut.length === 0 && expCapOut.length === 0 && cr.bottom <= scTop + 0.5 && j < kids.length - 1) continue;
          const isExpCap = !!(ch.classList?.contains?.("tl-capsule") && ch.classList?.contains?.("is-expanded"));
          if (isExpCap) {
            const railKids = ch.querySelector?.(".tl-rail-inner")?.children;
            if (railKids && railKids.length) {
              let capturedSteps = 0;
              for (let si = 0; si < railKids.length && capturedSteps < 4 && primaryOut.length < 6; si++) {
                const stEl = railKids[si];
                const stepId = stEl?.dataset?.stepId || "";
                const groupId = stEl?.dataset?.groupId || "";
                if ((!stepId && !groupId) || typeof stEl.getBoundingClientRect !== "function") continue;
                const sr = stEl.getBoundingClientRect();
                if (capturedSteps === 0 && sr.bottom <= scTop + 0.5 && si < railKids.length - 1) continue;
                primaryOut.push({ node: stEl, turnId, anchorKey: "", stepId, groupId, isStep: true, isTurn: false, isExpCap: false, top: sr.top, relTop: sr.top - scTop });
                capturedSteps++;
              }
            }
            if (expCapOut.length < 3) {
              expCapOut.push({ node: ch, turnId, anchorKey: ak, isStep: false, isTurn: false, isExpCap: true, top: cr.top, relTop: cr.top - scTop });
            }
          } else {
            primaryOut.push({ node: ch, turnId, anchorKey: ak, isStep: false, isTurn: false, isExpCap: false, top: cr.top, relTop: cr.top - scTop });
          }
          if (primaryOut.length >= 6) break;
        }
      }
      if (turnOut.length >= 4) break;
    }
    for (const a of primaryOut) out.push(a);
    for (const a of expCapOut) out.push(a);
    for (const a of turnOut) out.push(a);
    if (!out.length && typeof turnNodes[0].getBoundingClientRect === "function") {
      const r0 = turnNodes[0].getBoundingClientRect();
      out.push({ node: turnNodes[0], turnId: turnNodes[0].dataset?.turnId || "", anchorKey: "", isTurn: true, top: r0.top, relTop: r0.top - scTop });
    }
    return out;
  }
  function resolvePrependAnchor(el, scEl, anchors, opts = null) {
    if (!el || !scEl || !anchors || !anchors.length) return null;
    const mutNodes = opts?.mutatedNodes || el._mutatedPrependNodes || null;
    const mutTurnIds = opts?.mutatedTurnIds || el._mutatedPrependTurnIds || null;
    const isStepVisible = (n) => {
      if (!n || !n.isConnected) return false;
      const cap = n.closest?.(".tl-capsule");
      return !cap || !!cap.classList?.contains?.("is-expanded");
    };
    for (const a of anchors) {
      if (a.isTurn) continue;
      if (a.isStep) {
        if (a.node && isStepVisible(a.node)) {
          const sidOk = !a.stepId || a.node.dataset?.stepId === a.stepId;
          const gidOk = !a.groupId || a.node.dataset?.groupId === a.groupId;
          if (sidOk && gidOk) return { node: a.node, anchor: a };
        }
        continue;
      }
      if (a.node && a.node.isConnected && (!mutNodes || !mutNodes.has(a.node))) {
        if (!a.anchorKey || a.node.dataset?.anchorKey === a.anchorKey) {
          return { node: a.node, anchor: a };
        }
      }
    }
    for (const a of anchors) {
      if (a.isTurn) continue;
      if (a.isStep && (a.stepId || a.groupId)) {
        const found = findNodeByStepAnchor(el, a.stepId, a.groupId);
        if (found && isStepVisible(found)) { a.node = found; return { node: found, anchor: a }; }
        continue;
      }
      if (a.anchorKey) {
        const found = findNodeByAnchorKey(el, a.anchorKey);
        if (found && found.isConnected && (!mutNodes || !mutNodes.has(found))) {
          a.node = found;
          return { node: found, anchor: a };
        }
      }
    }
    for (const a of anchors) {
      if (!a.isTurn) continue;
      if (mutNodes && a.node && mutNodes.has(a.node)) continue;
      if (mutTurnIds && a.turnId && mutTurnIds.has(a.turnId)) continue;
      if (a.node && a.node.isConnected) return { node: a.node, anchor: a };
    }
    for (const a of anchors) {
      if (!a.isTurn || !a.turnId) continue;
      if (mutTurnIds && mutTurnIds.has(a.turnId)) continue;
      const found = findNodeByTurnId(el, a.turnId);
      if (found && found.isConnected && (!mutNodes || !mutNodes.has(found))) {
        a.node = found;
        return { node: found, anchor: a };
      }
    }
    return null;
  }
  const earlierScrollTargets = new WeakMap();
  function unregisterEarlierScroller(el) {
    if (!el || !el._earlierScrollers) return;
    for (const sc of el._earlierScrollers) {
      if (sc && earlierScrollTargets.get(sc) === el) {
        earlierScrollTargets.delete(sc);
      }
    }
    el._earlierScrollers = null;
  }
  function registerEarlierScroller(el) {
    if (!el) return;
    unregisterEarlierScroller(el);
    const targets = [];
    const addTarget = (node) => {
      if (!node || typeof node !== "object" || targets.includes(node)) return;
      targets.push(node);
      earlierScrollTargets.set(node, el);
    };
    addTarget(el);
    if (typeof el.closest === "function") addTarget(scroller(el));
    const parent = el.parentElement;
    if (parent && parent !== document.body && parent !== document.documentElement) {
      addTarget(parent);
    }
    el._earlierScrollers = targets;
  }
  function resetEarlier(el, url, identityKey = null) {
    if (!el) return;
    const sameIdentity = !!(identityKey && el._earlierIdentity && el._earlierIdentity === identityKey && url);
    if (sameIdentity) {
      el._earlierURL = url;
      el._earlierFailed = false;
      el._loadMore = () => { if (el._earlierTerminal) return; el._earlierFailed = false; if (earlierCursor(el) > 0) loadEarlier(el); };
      registerEarlierScroller(el);
      return;
    }
    el._earlierGen = (el._earlierGen || 0) + 1;
    el._earlierIdentity = identityKey || "";
    el._older = null; el._olderEarlier = 0; el._liveEarlier = 0; el._earlierURL = url;
    el._loadingEarlier = false; el._earlierFailed = false; el._earlierTerminal = false; el._earlierLeaving = false;
    el._earlierLoadingVisual = false; el._hasInitialTaskAtTop = false;
    el._keepEmptyEarlierSlot = false; el._animateEarlierPrepend = false; el._deferEarlierRowSync = false;
    el._pendingReconnectAnchor = null;
    el._mutatedPrependNodes = null;
    el._mutatedPrependTurnIds = null;
    clearEarlierLoadTimers(el);
    cancelThreadScrollPin(el);
    el._loadMore = url && (() => { if (el._earlierTerminal) return; el._earlierFailed = false; if (earlierCursor(el) > 0) loadEarlier(el); });
    if (url) registerEarlierScroller(el);
    else unregisterEarlierScroller(el);
  }

  async function loadEarlier(el, opts = null) {
    if (!el || el._loadingEarlier || el._earlierTerminal || !el._earlierURL) return;
    const cursor = earlierCursor(el);
    if (!cursor) return;
    const gen = el._earlierGen || 0;
    const isAuto = !!opts?.auto;
    const nowMs = () => (typeof performance !== "undefined" && typeof performance.now === "function" ? performance.now() : Date.now());
    const loadStartMs = nowMs();
    el._loadingEarlier = true;
    el._earlierLeaving = false;
    el._keepEmptyEarlierSlot = false;
    clearEarlierLoadTimers(el);

    if (isAuto) {
      el._earlierLoadingDelayTimer = setTimeout(() => {
        el._earlierLoadingDelayTimer = 0;
        if ((el._earlierGen || 0) !== gen || !el._loadingEarlier) return;
        el._earlierLoadingVisual = true;
        el._earlierLoadingShownAt = nowMs();
        syncEarlierRowPreservingScroll(el, "loading", { ready: true });
      }, WD_EARLIER_AUTO_DELAY_MS);
    } else {
      const scStart = scroller(el);
      const hadRowBefore = !!findEarlierRow(el);
      const startSH = scStart ? scStart.scrollHeight : 0;
      const startST = scStart ? scStart.scrollTop : 0;
      const startOA = scStart?.style ? scStart.style.overflowAnchor : "";
      if (!hadRowBefore && scStart?.style) scStart.style.overflowAnchor = "none";
      const rowNode = syncEarlierRow(el, "loading");
      if (!hadRowBefore && scStart) {
        const dh = scStart.scrollHeight - startSH;
        if (dh > 0.5) {
          markProgrammaticScroll(80);
          scStart.scrollTop = startST + dh;
        }
        if (scStart.style) scStart.style.overflowAnchor = startOA;
      }
      if (!rowNode && !el.childElementCount) {
        el._redraw?.();
      }
    }

    let incoming = null;
    let nextCursor = 0;
    let failed = false;
    try {
      const r = await api(el._earlierURL(cursor));
      if ((el._earlierGen || 0) !== gen) return;
      incoming = Array.isArray(r?.messages) ? r.messages : [];
      nextCursor = r?.earlier || 0;
    } catch (err) {
      if ((el._earlierGen || 0) !== gen) return;
      failed = true;
      el._earlierFailed = true; // scrolling up tries again; nothing loops on its own
      if (err?.status === 404 || err?.code === "pane_agent_gone") {
        el._earlierTerminal = true;
        el._liveEarlier = 0;
        el._olderEarlier = 0;
        el._keepEmptyEarlierSlot = false;
      } else {
        toast(err.message, "attn", { key: "earlier-load:" + (el._earlierIdentity || el._earlierURL || "") });
      }
    }
    if ((el._earlierGen || 0) !== gen) return;
    clearTimeout(el._earlierLoadingDelayTimer);
    el._earlierLoadingDelayTimer = 0;
    const shownAt = isAuto
      ? (el._earlierLoadingShownAt || 0)
      : ((nowMs() - loadStartMs) >= WD_EARLIER_MANUAL_DELAY_MS ? (loadStartMs + WD_EARLIER_MANUAL_DELAY_MS) : 0);
    const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (!reduced && !failed && shownAt > 0) {
      const remainMs = Math.ceil(WD_EARLIER_MIN_VISIBLE_MS - Math.max(0, nowMs() - shownAt));
      if (remainMs > 0) {
        const dwellAborted = await new Promise((res) => {
          let settled = false;
          const finish = (aborted) => {
            if (settled) return;
            settled = true;
            clearTimeout(el._earlierDwellTimer);
            el._earlierDwellTimer = 0;
            if (el._earlierDwellCancel === cancelDwell) el._earlierDwellCancel = null;
            res(aborted);
          };
          const cancelDwell = () => finish(true);
          el._earlierDwellCancel = cancelDwell;
          el._earlierDwellTimer = setTimeout(() => finish(false), remainMs);
        });
        if (dwellAborted || (el._earlierGen || 0) !== gen) {
          if ((el._earlierGen || 0) === gen) el._loadingEarlier = false;
          return;
        }
      }
    }
    let addedCount = 0;
    if (!failed && el._earlierURL && earlierCursor(el) === cursor) {
      addedCount = incoming ? incoming.length : 0;
      if (addedCount) {
        el._older = incoming.concat(el._older || []);
      } else if (!el._older) {
        el._older = [];
      }
      el._olderEarlier = nextCursor;
      if (el._earlierIdentity && (addedCount > 0 || el._older.length > 0)) {
        const merged = threadMsgs(el);
        const curCursor = earlierCursor(el);
        keepThread(el._earlierIdentity, merged);
        keepThreadEarlier(el._earlierIdentity, merged, curCursor);
        if (typeof keepWdEarlier === "function") {
          keepWdEarlier(el._earlierIdentity, merged.length <= 240 ? curCursor : 0);
        }
      }
    }
    const showedLoading = !isAuto || !!el._earlierLoadingVisual;
    el._earlierLoadingVisual = false;
    el._earlierLoadingShownAt = 0;
    el._loadingEarlier = false;

    const s = scroller(el);
    if (addedCount === 0) {
      if (!showedLoading && !findEarlierRow(el)) return;
      el._earlierLeaving = true;
      const hasMoreAfter = !el._earlierTerminal && !!(el._earlierURL && earlierCursor(el) > 0);
      if (!hasMoreAfter && !el._earlierTerminal) el._keepEmptyEarlierSlot = true;
      syncEarlierRow(el, "leaving");
      el._earlierLeaveTimer = setTimeout(() => {
        el._earlierLeaveTimer = 0;
        if ((el._earlierGen || 0) !== gen || el._loadingEarlier) return;
        el._earlierLeaving = false;
        if (el._earlierTerminal) {
          el._keepEmptyEarlierSlot = false;
          syncEarlierRow(el, "none");
        } else if (hasMoreAfter) {
          syncEarlierRow(el, "idle");
        } else if (s && s.scrollTop > 80) {
          el._keepEmptyEarlierSlot = false;
          syncEarlierRow(el, "none");
        }
      }, WD_EARLIER_LEAVE_MS);
      return;
    }

    if (s?._stickRAF && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(s._stickRAF);
      s._stickRAF = 0;
    }
    cancelThreadScrollPin(el);
    el._restore = null;
    const prevST = s ? s.scrollTop : 0;
    const prevSH = s ? s.scrollHeight : 0;
    const prevTurnCount = getThreadTurnNodes(el).length;
    const prevRow = findEarlierRow(el);
    let prevRowFootprint = 0;
    if (prevRow) {
      prevRowFootprint = (prevRow.offsetHeight || 28) + 6;
      const nextSib = prevRow.nextElementSibling;
      if (nextSib && typeof prevRow.getBoundingClientRect === "function" && typeof nextSib.getBoundingClientRect === "function") {
        const span = nextSib.getBoundingClientRect().top - prevRow.getBoundingClientRect().top;
        if (span > 0) prevRowFootprint = span;
      }
    }
    const anchors = capturePrependAnchors(el, s);
    const prevOA = s?.style ? s.style.overflowAnchor : "";
    if (s?.style) s.style.overflowAnchor = "none";

    const mutatedNodes = new Set();
    const mutatedTurnIds = new Set();
    el._mutatedPrependNodes = mutatedNodes;
    el._mutatedPrependTurnIds = mutatedTurnIds;
    el._animateEarlierPrepend = true;
    el._skipAutoStick = true;
    el._deferEarlierRowSync = true;
    try {
      el._redraw?.();
    } finally {
      el._animateEarlierPrepend = false;
      el._skipAutoStick = false;
      el._deferEarlierRowSync = false;
      el._mutatedPrependNodes = null;
      el._mutatedPrependTurnIds = null;
    }

    const nextRowState = desiredEarlierRowState(el);
    let deferRowCheckToRead = false;
    if (nextRowState === "none") {
      const existingRow = findEarlierRow(el);
      if (existingRow) {
        const addedTurns = getThreadTurnNodes(el).length - prevTurnCount;
        if (addedTurns >= 1) {
          syncEarlierRow(el, "none");
        } else {
          deferRowCheckToRead = true;
        }
      }
    } else {
      syncEarlierRow(el, nextRowState);
    }

    if (s) {
      markProgrammaticScroll(120);
      const pinMutOpts = (mutatedNodes.size || mutatedTurnIds.size) ? { mutatedNodes, mutatedTurnIds } : null;
      const resolved = resolvePrependAnchor(el, s, anchors, pinMutOpts);
      let compensatedByAnchor = false;
      let compensated = false;
      let measuredDelta = 0;
      if (resolved && typeof resolved.node.getBoundingClientRect === "function") {
        const scTopNow = typeof s.getBoundingClientRect === "function" ? s.getBoundingClientRect().top : 0;
        const nextRelTop = resolved.node.getBoundingClientRect().top - scTopNow;
        measuredDelta = nextRelTop - resolved.anchor.relTop;
        if (deferRowCheckToRead) {
          if (prevST + measuredDelta < prevRowFootprint) {
            el._earlierLeaving = true;
            el._keepEmptyEarlierSlot = true;
            syncEarlierRow(el, "leaving");
            el._earlierLeaveTimer = setTimeout(() => {
              el._earlierLeaveTimer = 0;
              if ((el._earlierGen || 0) !== gen || el._loadingEarlier) return;
              el._earlierLeaving = false;
            }, WD_EARLIER_LEAVE_MS);
          } else {
            syncEarlierRow(el, "none");
            measuredDelta = (resolved.node.getBoundingClientRect().top - scTopNow) - resolved.anchor.relTop;
          }
        }
        compensatedByAnchor = true;
        if (Math.abs(measuredDelta) > 0.5) {
          s.scrollTop = Math.max(0, prevST + measuredDelta);
          compensated = true;
        }
      }
      if (!compensated && !compensatedByAnchor) {
        const nextSH = s.scrollHeight;
        let shDelta = nextSH - prevSH;
        if (deferRowCheckToRead) {
          if (prevST + shDelta < prevRowFootprint) {
            el._earlierLeaving = true;
            el._keepEmptyEarlierSlot = true;
            syncEarlierRow(el, "leaving");
            el._earlierLeaveTimer = setTimeout(() => {
              el._earlierLeaveTimer = 0;
              if ((el._earlierGen || 0) !== gen || el._loadingEarlier) return;
              el._earlierLeaving = false;
            }, WD_EARLIER_LEAVE_MS);
          } else {
            shDelta -= prevRowFootprint;
            syncEarlierRow(el, "none");
          }
        }
        if (Math.abs(shDelta) > 0.5) {
          s.scrollTop = Math.max(0, prevST + shDelta);
        }
      }
      if (s.style) s.style.overflowAnchor = prevOA;
      armThreadAnchorPin(el, {
        anchors,
        lastWrittenST: s.scrollTop,
        baseSH: s.scrollHeight,
        baseST: s.scrollTop,
        allowSHFallback: !compensatedByAnchor,
        commitTurnCount: getThreadTurnNodes(el).length,
        mutatedNodes: pinMutOpts?.mutatedNodes || null,
        mutatedTurnIds: pinMutOpts?.mutatedTurnIds || null,
      });
    }
  }
  document.addEventListener("scroll", (ev) => {
    const s = ev.target;
    if (!s || typeof s !== "object") return;
    const el = earlierScrollTargets.get(s);
    if (!el || !el._loadMore) return;
    if (performance.now() < programmaticScrollUntil) return;
    if (s.scrollTop >= 40 || s.scrollHeight <= s.clientHeight + 100) return;
    el._loadMore();
  }, { capture: true, passive: true });

  const threadCache = new Map();
  const threadPlanCache = new Map();
  const threadEarlierCache = new Map();
  const THREAD_EARLIER_CACHE_MAX_MSGS = 600;
  function getThreadEarlierCache(key) {
    return (key && threadEarlierCache.get(key)) || null;
  }
  function keepThreadEarlier(key, msgs, earlier) {
    if (!key || !Array.isArray(msgs) || !msgs.length) return;
    threadEarlierCache.delete(key);
    if (msgs.length > THREAD_EARLIER_CACHE_MAX_MSGS) return;
    threadEarlierCache.set(key, { msgs: msgs.slice(), earlier: Number(earlier) || 0 });
    while (threadEarlierCache.size > 12) threadEarlierCache.delete(threadEarlierCache.keys().next().value);
  }
  function clearThreadEarlierCache(key) {
    if (key) threadEarlierCache.delete(key);
  }
  function keepThreadPlan(key, plan) {
    if (!key) return;
    threadPlanCache.delete(key);
    if (plan) {
      threadPlanCache.set(key, plan);
      while (threadPlanCache.size > 24) threadPlanCache.delete(threadPlanCache.keys().next().value);
    }
  }
  const SKELETON = `<div class="thread-skel" aria-label="Loading">${["user", "a", "a short", "tools", "user short", "a", "a short"].map((c) => `<div class="sk ${c}"></div>`).join("")}</div>`;
  function primeThread(el, key) {
    el._sig = ""; el._dataSigAll = ""; el._blocks = null; el._turnIds = null; el._turnDataSigs = null; el._turnRunFlags = null; el._turnContentKeys = null; el._renderedCacheKey = ""; el._fresh = true;
    const ec = getThreadEarlierCache(key);
    const got = (ec?.msgs?.length ? ec.msgs : null) || (key && threadCache.get(key));
    if (got) {
      if (ec?.msgs?.length) el._liveEarlier = ec.earlier;
      el._serverPlan = threadPlanCache.get(key) || null;
      drawThread(got, el, undefined, { cacheKey: key, noBirthPace: true });
      if (!el._chunking) el._renderedCacheKey = key;
      el._fresh = true;
    } else el.innerHTML = SKELETON;
  }
  function keepThread(key, msgs) {
    if (!key || !msgs || !msgs.length) return;
    threadCache.delete(key);
    threadCache.set(key, msgs.slice(-240));
    while (threadCache.size > 20) threadCache.delete(threadCache.keys().next().value);
  }

  document.addEventListener("click", async (ev) => {
    const b = ev.target.closest("[data-act=ask-reveal]");
    if (!b || !extCur) return;
    b.disabled = true;
    try { await api(`/api/external/${encodeURIComponent(extCur)}/reveal`, { body: {} }); toast(tx("ext.revealedClaude", "已在电脑上的 Claude 桌面版打开这个会话")); }
    catch (err) { toast(err.message, "attn"); }
    finally { b.disabled = false; }
  });
  // An end-of-turn button answers by sending its label from this view's composer.
  document.addEventListener("click", (ev) => {
    const startupTermBtn = ev.target.closest?.('[data-act="startup-term"]');
    if (startupTermBtn) {
      const scope = startupTermBtn.dataset?.scope || (startupTermBtn.closest?.("#worker-drawer") ? "wd" : "detail");
      if (scope === "wd") {
        if (!drawerShell().hasLiveWorkerPane() || isWdShell()) return;
        drawerShell().switchWorkerMode("screen");
      } else if (current && !isShell()) {
        if (prefs.devMode()) {
          setMode("screen");
        } else {
          detailPeekMode = "screen";
          applyMode();
          closeStream();
          resetChat();
          resetScreen();
          openStream();
        }
      }
      return;
    }
    const foldHead = ev.target.closest?.(".wd-task-fold-head");
    if (foldHead) {
      const msg = foldHead.closest?.(".msg.user.is-task-fold");
      const threadEl = foldHead.closest?.(".thread");
      if (!msg) return;
      if (threadEl) cancelBriefAutoCollapse(threadEl);
      const expanded = msg.classList.toggle("is-expanded");
      if (expanded) {
        msg.classList.remove("is-startup-open");
      } else {
        clearStartupCapAfterCollapse(threadEl, msg);
      }
      foldHead.setAttribute("aria-expanded", expanded ? "true" : "false");
      const key = msg.dataset?.promptKey;
      if (threadEl) {
        if (msg.dataset?.initialTask === "1") {
          threadEl._taskBriefManualState = expanded ? "expanded" : "collapsed";
          threadEl._startupBriefAutoExpanded = false;
        }
        if (key) {
          if (!threadEl._expandedPromptKeys) threadEl._expandedPromptKeys = new Set();
          if (expanded) threadEl._expandedPromptKeys.add(key);
          else threadEl._expandedPromptKeys.delete(key);
        }
        if (expanded) scrollExpandedFoldIntoView(threadEl, msg, foldHead);
      }
      return;
    }
    const btn = ev.target.closest?.(".wd-prompt-toggle");
    if (btn) {
      const msg = btn.closest?.(".msg.user.is-collapsible");
      const threadEl = btn.closest?.(".thread");
      if (!msg) return;
      const expanded = msg.classList.toggle("is-expanded");
      btn.setAttribute("aria-expanded", expanded ? "true" : "false");
      clearTimeout(msg._ptAnimTimer);
      msg._ptAnimTimer = 0;
      if (expanded) {
        const reduced = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
        if (!reduced) {
          msg.classList.add("is-just-expanded");
          msg._ptAnimTimer = setTimeout(() => {
            msg._ptAnimTimer = 0;
            msg.classList.remove("is-just-expanded");
          }, 200);
        }
      } else {
        msg.classList.remove("is-just-expanded");
      }
      const key = msg.dataset?.promptKey;
      if (threadEl && key) {
        if (!threadEl._expandedPromptKeys) threadEl._expandedPromptKeys = new Set();
        if (expanded) threadEl._expandedPromptKeys.add(key);
        else threadEl._expandedPromptKeys.delete(key);
      }
      if (expanded && threadEl) scrollExpandedFoldIntoView(threadEl, msg, msg);
      return;
    }
    const b = ev.target.closest("[data-act=ask-reply]");
    if (!b) return;
    if (b.closest("#worker-drawer") && wdPaneId) {
      sendMessageToPane(wdPaneId, b.dataset.text || "").catch((err) => toast(err.message, "attn"));
      return;
    }
    const form = b.closest("section.view")?.querySelector("form.composer:not([hidden])");
    const input = form?.querySelector("textarea");
    if (!form || !input) { toast(tx("ext.cantSendHere", "这里没法发消息，去电脑上回答"), "attn"); return; }
    input.value = b.dataset.text;
    form.requestSubmit();
  });
