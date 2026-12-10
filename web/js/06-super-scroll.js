  $("#super-thread")._loadMore = () => canLoadOlder() && loadOlder();
  {
    const box = $("#super-thread");
    const sc = box?.parentElement;
    let collieResizeW = sc?.clientWidth || 0;
    let collieResizeH = sc?.clientHeight || 0;
    let collieResizeTop = typeof sc?.getBoundingClientRect === "function" ? sc.getBoundingClientRect().top : 0;
    let collieContentH = box?.offsetHeight || 0;
    let collieResizeAnchor = null;
    let collieResizeGraceUntil = 0;
    let collieWidthResizeUntil = 0;
    let collieResizeAnchorTimer = 0;
    let collieResizeRestoreRAF = 0;
    let collieResizeSettleTimer = 0;
    const measureCollieContentH = () => (box ? (box.offsetHeight || 0) : 0);
    const captureCollieResizeMidAnchor = () => {
      collieResizeAnchorTimer = 0;
      if (view !== "collie" || !sc || sc.clientHeight <= 0 || sc.scrollTop < 0) return;
      if (!anchorWin && isCollieNearBottom(sc)) {
        collieResizeWasBottom = true;
        collieResizeAnchor = null;
        return;
      }
      collieResizeWasBottom = false;
      collieResizeAnchor = captureCollieAnchor(sc);
    };
    onCollieUserScrollSettled = () => {
      if (!sc || view !== "collie" || sc.clientHeight <= 0 || sc.scrollTop < 0) return;
      const now = performance.now();
      if (now < programmaticScrollUntil || now < collieResizeGraceUntil || now < collieWidthResizeUntil) return;
      if (collieResizeAnchorTimer) { clearTimeout(collieResizeAnchorTimer); collieResizeAnchorTimer = 0; }
      captureCollieResizeMidAnchor();
    };
    syncCollieContentAnchor = (scrollerEl = sc, snap = null, preRead = null) => {
      if (!sc || (scrollerEl && scrollerEl !== sc)) return;
      const cw = preRead ? preRead.clientWidth : sc.clientWidth;
      const ch = preRead ? preRead.clientHeight : sc.clientHeight;
      if (collieResizeW === 0 && collieResizeH === 0 && cw > 0 && ch > 0) {
        collieResizeW = cw;
        collieResizeH = ch;
        if (preRead?.scRect) collieResizeTop = preRead.scRect.top;
        else if (typeof sc.getBoundingClientRect === "function") collieResizeTop = sc.getBoundingClientRect().top;
      }
      const h = preRead ? preRead.contentH : measureCollieContentH();
      if (h > 0) collieContentH = h;
      if (view !== "collie" || ch <= 0) return;
      const nearBot = preRead && typeof preRead.atBottom === "boolean" ? preRead.atBottom : isCollieNearBottom(sc);
      if (snap === null && !anchorWin && nearBot && collieStickBottom) {
        collieResizeWasBottom = true;
        collieResizeAnchor = null;
      } else if (snap && !snap.atBottom && snap.anchorId) {
        collieResizeWasBottom = false;
        collieResizeAnchor = { ...snap, scrollTop: preRead ? preRead.scrollTop : sc.scrollTop };
      } else if (!collieStickBottom && !collieScrolling && !collieTouchActive) {
        collieResizeWasBottom = false;
        collieResizeAnchor = captureCollieAnchor(sc);
      }
    };
    compensateCollieAsyncAnchor = (targetEl = null, opts = null) => {
      if (!sc || !box || view !== "collie" || sc.clientHeight <= 0) return false;
      if (targetEl && targetEl !== box && targetEl !== sc
        && !(box.contains?.(targetEl) || targetEl.closest?.("#super-thread"))) {
        return false;
      }
      if (_inRenderSuper || _collieStreamAnchorDepth > 0) return false;
      if (isLayoutGliding() || isKbFlipActive() || vvTransitioning) return false;
      if (collieInitialAnchor || activeJump || collieLayoutLock || olderBusy || newerBusy || collieRevealScrollActive) return false;
      if (collieScrolling || collieTouchActive || sc._foldRevealDriving) return false;
      if (collieResizeW > 0 && collieResizeH > 0 && (sc.clientWidth !== collieResizeW || sc.clientHeight !== collieResizeH)) return false;
      const h = opts?.contentH || measureCollieContentH();
      if (h > 0) collieContentH = h;
      if (activeCollieRestore && !activeCollieRestore.atBottom && performance.now() < activeCollieRestore.until) {
        const prevST = sc.scrollTop;
        const ok = applyCollieAnchor(sc, activeCollieRestore);
        if (Math.abs(sc.scrollTop - prevST) > 0.5) updateSuperJump();
        return ok;
      }
      if (collieStickBottom || performance.now() < collieForceBottomUntil) {
        if (!isMainOverlayBlocked() && sc.scrollHeight - sc.scrollTop - sc.clientHeight > 1) {
          snapCollieStickBottom(sc);
          return true;
        }
        return false;
      }
      if (!collieResizeAnchor) {
        captureCollieResizeMidAnchor();
        return false;
      }
      const prevST = sc.scrollTop;
      const ok = applyCollieAnchor(sc, collieResizeAnchor);
      if (ok) collieResizeAnchor.scrollTop = sc.scrollTop;
      if (Math.abs(sc.scrollTop - prevST) > 0.5) updateSuperJump();
      return ok;
    };
    const handleCollieContentResize = (entries) => {
      if (!box || !sc || view !== "collie") return;
      const cr = Array.isArray(entries) && entries[0]?.contentRect ? entries[0].contentRect : null;
      const h = cr ? cr.height : measureCollieContentH();
      if (h <= 0) return;
      if (collieContentH <= 0) {
        collieContentH = h;
        if (!collieResizeAnchor && !collieStickBottom && sc.clientHeight > 0 && !isCollieNearBottom(sc)) {
          captureCollieResizeMidAnchor();
        }
        return;
      }
      if (Math.abs(h - collieContentH) <= 0.5) return;
      collieContentH = h;
      compensateCollieAsyncAnchor(box, { contentH: h });
    };
    box?.addEventListener("load", (e) => {
      if (e.target?.tagName !== "IMG") return;
      const p = e.target.parentElement?.dataset?.img;
      const inFixedGrid = !!e.target.closest?.(".file-gallery:not(.is-1), .md-gallery:not(.is-1)");
      if (p && e.target.naturalWidth > 0 && e.target.naturalHeight > 0 && !thumbDims.has(p)) {
        const w = e.target.naturalWidth, h = e.target.naturalHeight;
        thumbDims.set(p, { w, h });
        invalidateMdCacheForImage(p);
        const stampDims = () => {
          for (const el of document.querySelectorAll(".thumb[data-img] img")) {
            if (el.parentElement?.dataset?.img === p && !el.getAttribute("width")
              && !el.closest?.(".file-gallery:not(.is-1), .md-gallery:not(.is-1)")) {
              el.width = w;
              el.height = h;
            }
          }
        };
        if (!collieInitialAnchor && !inFixedGrid && !collieStickBottom && collieResizeAnchor) {
          stampDims();
        } else {
          withCollieStreamScrollAnchor(box, stampDims);
        }
      }
      if (collieInitialAnchor) applyInitialAnchor();
      else if (!inFixedGrid && sc && sc.clientHeight > 0) {
        if (collieStickBottom || performance.now() < collieForceBottomUntil) {
          snapCollieStickBottom(sc);
        } else {
          compensateCollieAsyncAnchor(e.target);
        }
      }
    }, true);
    box?.addEventListener("error", (e) => {
      if (e.target?.tagName === "IMG") {
        if (collieInitialAnchor) applyInitialAnchor();
        else if (sc && sc.clientHeight > 0) {
          if (collieStickBottom || performance.now() < collieForceBottomUntil) {
            snapCollieStickBottom(sc);
          } else {
            compensateCollieAsyncAnchor(e.target);
          }
        }
      }
    }, true);
    const handleCollieScrollResize = (entries, forceWidth = false) => {
      if (isLayoutGliding()) return;
      if (!sc || view !== "collie") return;
      const cr = Array.isArray(entries) && entries[0]?.contentRect ? entries[0].contentRect : null;
      const w = cr ? Math.round(cr.width) : sc.clientWidth;
      const h = cr ? Math.round(cr.height) : sc.clientHeight;
      if (w <= 0 || h <= 0) return;
      if (isKbFlipActive()) {
        collieResizeW = w;
        collieResizeH = h;
        return;
      }
      if (collieResizeW === 0 && collieResizeH === 0) {
        collieResizeW = w;
        collieResizeH = h;
        collieResizeTop = typeof sc.getBoundingClientRect === "function" ? sc.getBoundingClientRect().top : 0;
        if (!unreadAnchorApplied && view === "collie" && chatEntries().length > 0 && !activeThreadRoot && !activeJump) {
          renderSuper({ unreadAnchor: true });
          return;
        }
        collieResizeWasBottom = isCollieNearBottom(sc) && collieStickBottom;
        if (!collieResizeWasBottom) collieResizeAnchor = captureCollieAnchor(sc);
        return;
      }
      if (!forceWidth && w === collieResizeW && h === collieResizeH) return;
      const widthChanged = forceWidth || w !== collieResizeW;
      const now = performance.now();
      const inWidthSession = widthChanged || now < collieWidthResizeUntil;
      const heightGrew = !inWidthSession && h > collieResizeH;
      const curTop = typeof sc.getBoundingClientRect === "function" ? sc.getBoundingClientRect().top : collieResizeTop;
      const topShifted = Math.abs(curTop - collieResizeTop) > 0.5;
      collieResizeW = w;
      collieResizeH = h;
      collieResizeTop = curTop;
      if (collieInitialAnchor || collieLayoutLock || activeJump || (activeCollieRestore && !activeCollieRestore.atBottom && now < activeCollieRestore.until)) return;
      if (widthChanged) {
        collieWidthResizeUntil = now + 280;
        collieResizeGraceUntil = Math.max(collieResizeGraceUntil, now + 120);
        markProgrammaticScroll(120);
      } else {
        collieResizeGraceUntil = Math.max(collieResizeGraceUntil, now + 120);
        markProgrammaticScroll(120);
      }
      const restoreNow = () => {
        if (isLayoutGliding() || view !== "collie" || !sc || sc.clientHeight <= 0 || collieInitialAnchor || collieLayoutLock || activeJump) return;
        if (activeCollieRestore && !activeCollieRestore.atBottom && performance.now() < activeCollieRestore.until) return;
        const inlineFocus = getActiveInlineFocus();
        if (inlineFocus && !inlineFocus.inDrawer && inlineFocus.scroller === sc) {
          ensureInlineCardVisible(sc, inlineFocus.entryId, { instant: true });
          updateSuperJump();
          return;
        }
        if (collieResizeWasBottom || collieStickBottom) {
          setCollieBottomStick(true);
          collieResizeWasBottom = true;
          collieResizeAnchor = null;
          const sh = sc.scrollHeight;
          const dist = sh - sc.scrollTop - sc.clientHeight;
          if (dist > 1) {
            markProgrammaticScroll(48);
            collieResizeGraceUntil = Math.max(collieResizeGraceUntil, performance.now() + 48);
            sc.scrollTop = sh;
            noteCollieProgScrollPos(sc, true);
          }
          if (!$("#super-jump")?.hidden || dist > 1) updateSuperJump({ dist: dist > 1 ? 0 : dist });
        } else if ((inWidthSession || topShifted) && collieResizeAnchor) {
          applyCollieAnchor(sc, topShifted ? { ...collieResizeAnchor, pinScreen: true } : collieResizeAnchor);
          updateSuperJump();
        } else {
          updateSuperJump();
        }
      };
      if (heightGrew && (collieResizeWasBottom || collieStickBottom)) {
        const sh = sc.scrollHeight;
        const dist = sh - sc.scrollTop - sc.clientHeight;
        if (dist <= 1) {
          if (!$("#super-jump")?.hidden) updateSuperJump({ dist: 0 });
          return;
        }
      }
      restoreNow();
      if (typeof requestAnimationFrame === "function" && (inWidthSession || (!heightGrew && !collieResizeWasBottom && !collieStickBottom))) {
        if (collieResizeRestoreRAF) cancelAnimationFrame(collieResizeRestoreRAF);
        collieResizeRestoreRAF = requestAnimationFrame(() => {
          collieResizeRestoreRAF = 0;
          restoreNow();
        });
      }
      if (widthChanged) {
        if (collieResizeSettleTimer) clearTimeout(collieResizeSettleTimer);
        collieResizeSettleTimer = setTimeout(() => {
          collieResizeSettleTimer = 0;
          restoreNow();
          syncCollieResizeBaseline();
        }, 180);
      }
    };
    reanchorCollieOnViewportChange = (forceWidth = false) => {
      handleCollieScrollResize(null, forceWidth);
    };
    syncCollieResizeBaseline = () => {
      if (!sc) return;
      if (collieResizeRestoreRAF && typeof cancelAnimationFrame === "function") {
        cancelAnimationFrame(collieResizeRestoreRAF);
        collieResizeRestoreRAF = 0;
      }
      if (collieResizeSettleTimer) {
        clearTimeout(collieResizeSettleTimer);
        collieResizeSettleTimer = 0;
      }
      collieWidthResizeUntil = 0;
      collieResizeGraceUntil = Math.min(collieResizeGraceUntil, performance.now() + 48);
      const w = sc.clientWidth || 0;
      const h = sc.clientHeight || 0;
      if (w > 0 && h > 0) {
        collieResizeW = w;
        collieResizeH = h;
        if (typeof sc.getBoundingClientRect === "function") collieResizeTop = sc.getBoundingClientRect().top;
      }
      const chNow = measureCollieContentH();
      if (chNow > 0) collieContentH = chNow;
      if (view === "collie" && h > 0) {
        if (!anchorWin && isCollieNearBottom(sc) && collieStickBottom) {
          collieResizeWasBottom = true;
          collieResizeAnchor = null;
        } else {
          collieResizeWasBottom = false;
          collieResizeAnchor = captureCollieAnchor(sc);
        }
      }
    };
    if (sc && typeof ResizeObserver === "function") {
      new ResizeObserver(handleCollieScrollResize).observe(sc);
    } else {
      addEventListener("resize", () => handleCollieScrollResize(), { passive: true });
    }
    if (box && typeof ResizeObserver === "function") {
      new ResizeObserver(handleCollieContentResize).observe(box);
    }
    const unstickOnUp = () => {
      cancelOlderTrimTimer();
      ScrollController.releaseBottomStick({ cancelRAF: true });
      collieWidthResizeUntil = 0;
      collieResizeGraceUntil = Math.min(collieResizeGraceUntil, performance.now() + 48);
      if (collieResizeSettleTimer) { clearTimeout(collieResizeSettleTimer); collieResizeSettleTimer = 0; }
    };
    sc?.addEventListener("wheel", (e) => {
      collieTouchMomentum = false;
      if (e.deltaY < 0) unstickOnUp();
    }, { passive: true });
    let touchStartY = 0;
    sc?.addEventListener("touchstart", (e) => {
      collieTouchActive = true;
      collieTouchMomentum = true;
      touchStartY = e.touches?.[0]?.clientY || 0;
    }, { passive: true });
    sc?.addEventListener("touchmove", (e) => {
      const y = e.touches?.[0]?.clientY || 0;
      if (touchStartY && y > touchStartY + 6) unstickOnUp();
    }, { passive: true });
    sc?.addEventListener("touchend", () => {
      collieTouchActive = false;
      if (!collieScrolling && (!sc || sc.scrollTop >= 0)) collieTouchMomentum = false;
      const now = performance.now();
      if (now >= programmaticScrollUntil && now >= collieResizeGraceUntil && now >= collieWidthResizeUntil) {
        if (collieResizeAnchorTimer) { clearTimeout(collieResizeAnchorTimer); collieResizeAnchorTimer = 0; }
        if (!sc || sc.scrollTop >= 0) captureCollieResizeMidAnchor();
      }
      if (pendingOlderCommit && !collieScrolling) {
        flushPendingOlderBatch();
      }
      if (!collieScrolling && deferredScrollMask && view === "collie") {
        const pending = deferredScrollMask;
        deferredScrollMask = 0;
        scheduleLiveUpdates(pending);
      }
    }, { passive: true });
    sc?.addEventListener("touchcancel", () => {
      collieTouchActive = false;
      if (!sc || sc.scrollTop >= 0) collieTouchMomentum = false;
      if (pendingOlderCommit && !collieScrolling) flushPendingOlderBatch();
      if (!collieScrolling && deferredScrollMask && view === "collie") {
        const pending = deferredScrollMask;
        deferredScrollMask = 0;
        scheduleLiveUpdates(pending);
      }
    }, { passive: true });
    let superJumpScrollRAF = 0;
    let superJumpScrollSawUser = false;
    const prefetchEdgePx = (maxRange) => Math.min(
      Math.max(480, Math.round(sc.clientHeight * 1.1)),
      Math.max(40, Math.floor(maxRange * 0.45)),
    );
    const maybePrefetchOlder = (opts = null) => {
      if (view !== "collie" || activeJump || !sc || sc.scrollTop < 0 || performance.now() < programmaticScrollUntil) return;
      if (pendingOlderCommit) return;
      if (olderBusy) {
        if (!olderShowRow && !olderBgFetch && !collieTouchActive && !(collieTouchMomentum && collieScrolling) && sc.scrollTop <= 60) {
          showOlderRowIfAtTop(true);
        }
        return;
      }
      if (!canLoadOlder()) return;
      const maxRange = sc.scrollHeight - sc.clientHeight;
      const edgePx = prefetchEdgePx(maxRange);
      if (olderCommitChainLatch) {
        if (opts?.fromUserScroll && maxRange > 100 && sc.scrollTop >= edgePx && Math.abs(sc.scrollTop - olderCommitTop) > 16) {
          olderCommitChainLatch = false;
        }
        return;
      }
      if (maxRange > 100 && sc.scrollTop < edgePx) loadOlder();
    };
    const maybePrefetchNewer = () => {
      if (view !== "collie" || activeJump || !sc || !anchorWin || performance.now() < programmaticScrollUntil) return;
      const maxRange = sc.scrollHeight - sc.clientHeight;
      const dist = Math.max(0, maxRange - sc.scrollTop);
      if (newerBusy) {
        if (!newerShowRow && dist <= 60) showNewerRowIfAtBottom(true);
        return;
      }
      if (!canLoadNewer()) return;
      if (maxRange > 100 && dist < prefetchEdgePx(maxRange)) loadNewer();
    };
    sc?.addEventListener("scroll", () => {
      const isProg = consumeCollieProgrammaticScroll(sc);
      if (!isProg && noteCollieUserScroll(sc, { checkedProg: true })) {
        superJumpScrollSawUser = true;
      }
      const now = performance.now();
      if (isProg || now < programmaticScrollUntil) {
        collieLastST = sc.scrollTop;
      } else {
        const curST = sc.scrollTop;
        if (curST < collieLastST - 2) collieScrollDir = -1;
        else if (curST > collieLastST + 2) collieScrollDir = 1;
        collieLastST = curST;
      }
      if (!isProg && now >= programmaticScrollUntil && now >= collieResizeGraceUntil && now >= collieWidthResizeUntil
        && sc.clientWidth === collieResizeW && sc.clientHeight === collieResizeH) {
        const nearB = !anchorWin && isCollieNearBottom(sc);
        ScrollController.setBottomStick(nearB);
        if (nearB) {
          collieResizeAnchor = null;
          if (collieResizeAnchorTimer) { clearTimeout(collieResizeAnchorTimer); collieResizeAnchorTimer = 0; }
        } else {
          ScrollController.clearForceBottom();
          if (collieResizeAnchorTimer) clearTimeout(collieResizeAnchorTimer);
          collieResizeAnchorTimer = setTimeout(captureCollieResizeMidAnchor, 60);
        }
      }
      if (superJumpScrollRAF) return;
      if (now < collieResizeGraceUntil && collieStickBottom && $("#super-jump")?.hidden) return;
      const run = () => {
        const sawUser = superJumpScrollSawUser;
        superJumpScrollSawUser = false;
        superJumpScrollRAF = 0;
        if (sawUser && skippedUnreadReturn && !skippedUnreadReturn.returning && !anchorWin
          && performance.now() >= programmaticScrollUntil
          && hasReachedSkippedUnreadAnchor(sc, $("#super-thread"))) {
          skippedUnreadReturn = null;
        }
        updateSuperJump();
        if (sawUser && performance.now() >= programmaticScrollUntil) {
          noteUserActive();
          if (_hasAnyTopicCursorUnread) syncTopicReadFromMainViewport({ fromUserScroll: true });
          maybeScheduleReadAtBottom({ fromUserAction: true });
          scheduleScrollReadCheck(260);
          maybePrefetchOlder({ fromUserScroll: true });
          maybePrefetchNewer();
          if (!anchorWin && older.length) {
            if (!isCollieNearBottom(sc)) cancelOlderTrimTimer();
            else if ("onscrollend" in window) cancelOlderTrimTimer();
            else scheduleOlderTrimAtBottom(sc, 450);
          }
        }
      };
      if (typeof requestAnimationFrame === "function") {
        let ranSync = false;
        const id = requestAnimationFrame(() => { ranSync = true; run(); });
        if (!ranSync) superJumpScrollRAF = id;
      } else run();
    }, { passive: true });
    if ("onscrollend" in window) {
      sc?.addEventListener("scrollend", () => {
        if (collieScrolling) {
          if (collieScrollEndTimer) clearTimeout(collieScrollEndTimer);
          collieScrollEndTimer = setTimeout(() => {
            collieScrollEndTimer = 0;
            endCollieUserScroll(false);
          }, 80);
        }
        if (performance.now() >= programmaticScrollUntil && performance.now() >= collieResizeGraceUntil) {
          scheduleScrollReadCheck(120);
          captureCollieResizeMidAnchor();
        }
        if (!anchorWin && older.length && !activeJump && !collieLayoutLock && isCollieNearBottom(sc)) {
          scheduleOlderTrimAtBottom(sc, 320);
        }
        maybePrefetchOlder();
        maybePrefetchNewer();
      }, { passive: true });
    }
    const clearCollieAuto = (markHydrate, clearKb) => {
      cancelOlderRecheckRAF();
      olderCommitChainLatch = false;
      if (clearKb && isKbFlipActive()) clearKbFlip({ flushVH: true });
      if (markHydrate && hydratedFromCache && !liveSuperSynced) collieUserGestureSinceHydrate = true;
      ScrollController.clearAutoOnUserGesture();
    };
    sc?.addEventListener("wheel", (e) => {
      clearCollieAuto(true, true);
      if (activeJump || performance.now() < programmaticScrollUntil || superJumpHiding || skippedUnreadReturn?.returning) {
        abortJumpOnUserScroll();
        if (e.deltaY < 0 && superJumpHiding) { superJumpHiding = false; updateSuperJump(); }
      }
    }, { passive: true });
    sc?.addEventListener("touchstart", () => {
      cancelOlderTrimTimer();
      clearCollieAuto(false, true);
      if (activeJump || performance.now() < programmaticScrollUntil || superJumpHiding || skippedUnreadReturn?.returning) abortJumpOnUserScroll();
    }, { passive: true });
    sc?.addEventListener("touchmove", () => {
      clearCollieAuto(true, false);
      if (activeJump || superJumpHiding || skippedUnreadReturn?.returning) abortJumpOnUserScroll();
    }, { passive: true });
    sc?.addEventListener("pointerdown", () => {
      cancelOlderTrimTimer();
      clearCollieAuto(false, false);
      if (activeJump || superJumpHiding || skippedUnreadReturn?.returning) abortJumpOnUserScroll();
    }, { passive: true });
    const onScrollKey = (e) => {
      if (!collieRevealScrollActive && !collieInitialAnchor && !activeCollieRestore && !activeJump && !superJumpHiding && !skippedUnreadReturn?.returning && !(hydratedFromCache && !liveSuperSynced) && !olderRecheckRAF && !olderCommitChainLatch) return;
      if (!["ArrowUp", "ArrowDown", "PageUp", "PageDown", "Home", "End", " "].includes(e.key)) return;
      const tag = e.target?.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || e.target?.isContentEditable) return;
      clearCollieAuto(true, false);
      if (activeJump || superJumpHiding || skippedUnreadReturn?.returning) abortJumpOnUserScroll();
    };
    sc?.addEventListener("keydown", onScrollKey);
    document.addEventListener("keydown", onScrollKey);
    if (typeof ResizeObserver !== "function") {
      addEventListener("resize", () => updateSuperJump(), { passive: true });
    }

    const supportsScrollFade = typeof CSS !== "undefined"
      && CSS.supports?.("animation-timeline", "scroll(self inline)")
      && CSS.supports?.("mask-composite", "subtract")
      && CSS.supports?.("mask-clip", "no-clip");
    const bindHorizontalStrip = (el) => {
      if (!el || el._hStripBound) return;
      el._hStripBound = true;
      el.addEventListener("wheel", (e) => {
        if (e.ctrlKey) return;
        const maxScroll = el.scrollWidth - el.clientWidth;
        if (maxScroll <= 1) return;
        if (!e.deltaY || Math.abs(e.deltaX) >= Math.abs(e.deltaY)) return;
        let delta = e.deltaY;
        if (e.deltaMode === 1) delta *= 24;
        else if (e.deltaMode === 2) delta *= Math.max(120, el.clientWidth * 0.8);
        e.preventDefault();
        el.scrollLeft += delta;
      }, { passive: false });
      const syncFade = () => {
        const maxScroll = (el.scrollWidth || 0) - (el.clientWidth || 0);
        const overflow = maxScroll > 1;
        el.classList.toggle("is-overflow", overflow);
        if (supportsScrollFade) return;
        el.classList.toggle("more-start", overflow && el.scrollLeft > 1);
        el.classList.toggle("more-end", overflow && el.scrollLeft < maxScroll - 1);
      };
      el._syncScrollFade = syncFade;
      {
        let raf = 0;
        const schedule = () => {
          if (raf) return;
          raf = requestAnimationFrame(() => { raf = 0; syncFade(); });
        };
        if (!supportsScrollFade) el.addEventListener("scroll", schedule, { passive: true });
        if (typeof ResizeObserver === "function") new ResizeObserver(schedule).observe(el);
        else addEventListener("resize", schedule, { passive: true });
        syncFade();
      }
    };
    bindHorizontalStrip($("#td-workers"));
    const resumePassiveReadOnUserInteract = () => {
      if (document.hidden || cachePreAuth || isLoginVisible() || isMainChatObscuredForRead(true)) return;
      if (flushPendingUnreadAnchor()) return;
      if (!pendingResumeAnchor) maybeScheduleReadAtBottom({ deferCursor: true });
      if (view === "collie" && _hasAnyTopicCursorUnread) {
        syncTopicReadFromMainViewport({ allowDwellArm: true });
      }
    };
    const USER_ACTIVE_INTERACT_EVENTS = ["pointerdown", "keydown", "wheel", "touchstart"];
    const onUserActivity = (e) => {
      const wasActive = isUserRecentlyActive();
      const wasPaused = updateReloadPassiveReadPaused;
      noteUserActive();
      if (wasPaused) clearUpdateReloadPassiveReadPause();
      if (wasPaused || !wasActive) {
        if (e?.type === "wheel" && Number(e.deltaY) < 0) return;
        resumePassiveReadOnUserInteract();
      }
    };
    for (const evName of USER_ACTIVE_INTERACT_EVENTS) {
      document.addEventListener?.(evName, onUserActivity, { capture: true, passive: true });
    }
    document.addEventListener("visibilitychange", () => {
      if (document.hidden) {
        clearUserActive();
        if (clearAllTopicDwellTimers(true) && thPopList) renderCollieThreadsMenu();
        if (pendingReadDeferCursor) cancelPendingChatRead();
        else flushPendingChatRead(true);
        flushAllPendingClaps(true);
        flushAllPendingDownvotes(true);
      } else {
        flushPendingUnreadAnchor();
      }
    });
    addEventListener("focus", () => {
      if (document.hidden || cachePreAuth || isLoginVisible() || isMainChatObscuredForRead(true)) return;
      flushPendingUnreadAnchor();
    });
    addEventListener("blur", () => {
      clearUserActive();
      if (clearAllTopicDwellTimers(true) && thPopList) renderCollieThreadsMenu();
      if (pendingReadDeferCursor) cancelPendingChatRead();
    });
    addEventListener("pagehide", () => {
      clearUserActive();
      flushSnapCacheWrite();
      if (clearAllTopicDwellTimers(true) && thPopList) renderCollieThreadsMenu();
      if (pendingReadDeferCursor) cancelPendingChatRead();
      else flushPendingChatRead(true);
      flushAllPendingClaps(true);
      flushAllPendingDownvotes(true);
    });
    $("#super-jump")?.addEventListener("click", async () => {
      if (!sc) return;
      const seq = ++jumpSeq;
      ScrollController.cancelRevealScroll();
      cancelActiveJump();
      clearScrollReadTimer();
      pendingUnreadAnchorOnVisible = false;
      ScrollController.cancelLayoutLock();
      ScrollController.cancelInitialAnchor();
      ScrollController.clearRestore();
      ScrollController.cancelSuperRAF();

      if (anchorWin) {
        ScrollController.armBottomStick();
        superJumpHiding = true;
        updateSuperJump();
        try {
          exitAnchorWindowToTail();
          renderSuper({ noEnterAnim: true, scrollBottom: true });
          if (seq !== jumpSeq || view !== "collie") return;
          markProgrammaticScroll();
          sc.scrollTop = sc.scrollHeight;
          captureViewScroll("collie", null, navCur);
          syncCollieResizeBaseline();
          const afterId = latestPersistedEntryId();
          if (afterId) commitChatRead(afterId, { immediate: true });
        } finally {
          if (seq === jumpSeq) {
            superJumpHiding = false;
            updateSuperJump({ dist: 0 });
          }
        }
        return;
      }

      if (skippedUnreadReturn && !anchorWin) {
        const ret = skippedUnreadReturn;
        const unreadNow = computeUnreadInfo();
        if (unreadNow.count <= 0) {
          skippedUnreadReturn = null;
          updateSuperJump();
          return;
        }
        let targetId = ret.anchorId || unreadNow.firstUnreadId;
        const firstNowId = unreadNow.firstUnreadId;
        const curReadN = entryIdNum(readCursorId);
        const targetN = entryIdNum(targetId);
        const firstNowN = entryIdNum(firstNowId);
        const firstLiveN = entryIdNum(liveChatEntries()[0]?.id);
        let clampedToFirst = false;
        if (firstNowId && firstNowN > 0) {
          if (targetN <= 0 || (curReadN > 0 && targetN <= curReadN)) {
            targetId = firstNowId;
            clampedToFirst = true;
          } else if (targetN < firstNowN && !ret.fromAnchorWin && (firstLiveN <= 0 || targetN >= firstLiveN)) {
            targetId = firstNowId;
            clampedToFirst = true;
          }
        }
        const box = $("#super-thread");
        const wantOffset = clampedToFirst ? UNREAD_TOP_PAD
          : (typeof ret.anchorOffset === "number" && Number.isFinite(ret.anchorOffset) ? ret.anchorOffset : UNREAD_TOP_PAD);
        const resolveReturnTarget = () => {
          if (!box || !targetId) return null;
          let el = null;
          if (sessionUnreadMarkerId && targetId === sessionUnreadMarkerId && (clampedToFirst || wantOffset === UNREAD_TOP_PAD)) {
            el = $("#unread-sep", box);
          }
          if (!el) el = findUnreadRowEl(box, targetId);
          if (!el && sessionUnreadMarkerId && targetId === sessionUnreadMarkerId) el = $("#unread-sep", box);
          if (!el || typeof sc.getBoundingClientRect !== "function" || typeof el.getBoundingClientRect !== "function") return null;
          const sr = sc.getBoundingClientRect();
          const er = el.getBoundingClientRect();
          const rawTop = sc.scrollTop + (er.top - sr.top);
          const maxTop = Math.max(0, sc.scrollHeight - sc.clientHeight);
          const wantTop = Math.max(0, Math.min(maxTop, rawTop - wantOffset));
          return { el, wantTop };
        };
        const resolved = resolveReturnTarget();
        if (!resolved) {
          skippedUnreadReturn = null;
          updateSuperJump();
          if (targetId) await jumpToEntry(targetId);
          return;
        }
        ret.returning = true;
        ScrollController.releaseBottomStick();
        superJumpHiding = false;
        updateSuperJump();
        let res = "canceled";
        try {
          res = await smartScrollCollie(sc, resolved.wantTop, {
            isCanceled: () => seq !== jumpSeq || view !== "collie" || skippedUnreadReturn !== ret,
            markMs: 420,
            remeasureTarget: () => resolveReturnTarget()?.wantTop,
          });
        } catch {
          res = "canceled";
        }
        const interrupted = res === "canceled" || seq !== jumpSeq || view !== "collie";
        if (interrupted) {
          if (skippedUnreadReturn === ret) {
            if (view === "collie" && !anchorWin && hasReachedSkippedUnreadAnchor(sc, box)) {
              skippedUnreadReturn = null;
            } else {
              ret.returning = false;
            }
            if (view === "collie") updateSuperJump();
          }
          return;
        }
        if (skippedUnreadReturn === ret) skippedUnreadReturn = null;
        captureViewScroll("collie", null, navCur);
        updateSuperJump();
        const landed = resolveReturnTarget()?.el || resolved.el;
        if (landed?.classList) {
          const isSep = landed.id === "unread-sep";
          const pulseEl = isSep ? landed : (landed.matches?.(".say, .mine") ? (landed.querySelector?.(":scope > .msg") || landed) : landed);
          const resolvedPulseEl = !isSep && pulseEl === landed && landed.matches?.(".mine") ? (landed.querySelector?.(".msg") || pulseEl) : pulseEl;
          const pulseCls = isSep ? "is-pulse" : "flash";
          if (resolvedPulseEl?.classList) {
            resolvedPulseEl.classList.remove(pulseCls);
            void resolvedPulseEl.offsetWidth;
            resolvedPulseEl.classList.add(pulseCls);
            setTimeout(() => { resolvedPulseEl.classList?.remove(pulseCls); }, 1250);
          }
        }
        return;
      }

      const box = $("#super-thread");
      const target = computeUnreadJumpTarget(sc, box);
      if (target?.isStage1) {
        ScrollController.releaseBottomStick();
        superJumpHiding = false;
        await smartScrollCollie(sc, target.wantTop, {
          isCanceled: () => seq !== jumpSeq,
          markMs: 420,
          remeasureTarget: () => computeUnreadJumpTarget(sc, box)?.wantTop,
        });
        if (seq !== jumpSeq) return;
        captureViewScroll("collie", null, navCur);
        updateSuperJump();
        const landed = computeUnreadJumpTarget(sc, box)?.anchorEl || target.anchorEl;
        if (landed?.classList) {
          const isSep = landed.id === "unread-sep";
          const pulseEl = isSep ? landed : (landed.matches?.(".say, .mine") ? (landed.querySelector?.(":scope > .msg") || landed) : landed);
          const resolvedPulseEl = !isSep && pulseEl === landed && landed.matches?.(".mine") ? (landed.querySelector?.(".msg") || pulseEl) : pulseEl;
          const pulseCls = isSep ? "is-pulse" : "flash";
          if (resolvedPulseEl?.classList) {
            resolvedPulseEl.classList.remove(pulseCls);
            void resolvedPulseEl.offsetWidth;
            resolvedPulseEl.classList.add(pulseCls);
            setTimeout(() => { resolvedPulseEl.classList?.remove(pulseCls); }, 1250);
          }
        }
        return;
      }

      cancelOlderRecheckRAF();
      olderCommitChainLatch = false;
      ScrollController.armBottomStick();
      superJumpHiding = true;
      updateSuperJump();
      try {
        const bottomTarget = Math.max(0, sc.scrollHeight - sc.clientHeight);
        await smartScrollCollie(sc, bottomTarget, {
          isCanceled: () => seq !== jumpSeq || view !== "collie",
          remeasureTarget: () => Math.max(0, sc.scrollHeight - sc.clientHeight),
        });
        if (seq !== jumpSeq || view !== "collie") return;
        markProgrammaticScroll();
        sc.scrollTop = sc.scrollHeight;
        captureViewScroll("collie", null, navCur);
        const afterId = latestPersistedEntryId();
        if (afterId) commitChatRead(afterId, { immediate: true });
        maybeTrimOlderAtBottom(sc);
      } finally {
        if (seq === jumpSeq) {
          superJumpHiding = false;
          updateSuperJump();
        }
      }
    });
  }

