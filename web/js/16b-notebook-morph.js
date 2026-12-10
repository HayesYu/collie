  // ───────────────────────────── Notebook Pure-WAAPI Compositor Morph & FLIP Controller
  var _npMorph = null;
  var _inNotebookMorph = false;
  var NP_MORPH_EASE_OPEN = "cubic-bezier(0.24, 0.82, 0.30, 1)";
  var NP_MORPH_EASE_CLOSE = "cubic-bezier(0.28, 0.76, 0.28, 1)";
  var NP_FADE_EASE_OPEN = "cubic-bezier(0.22, 0.61, 0.36, 1)";
  var NP_FADE_EASE_CLOSE = "cubic-bezier(0.32, 0.72, 0.36, 1)";
  var NP_SWAP_FADE_OPEN_DELAY = 36;
  var NP_SWAP_FADE_OPEN_DUR = 210;
  var NP_SWAP_FADE_CLOSE_DUR = 160;
  var NP_SWAP_STAGGER_STEP = 12;
  var NP_SWAP_STAGGER_MAX = 44;
  var NP_FOLD_FADE_DUR = 140;
  var NP_SHADOW_COMPACT_OP = 0.76;
  function clearNotebookShadowStyles(msTop, msMid, msMidBox, msBtm) {
    if (msTop?.style) msTop.style.height = msTop.style.clipPath = "";
    if (msMid?.style) msMid.style.top = msMid.style.height = "";
    if (msMidBox?.style) msMidBox.style.top = msMidBox.style.height = msMidBox.style.clipPath = "";
    if (msBtm?.style) msBtm.style.height = msBtm.style.clipPath = "";
  }
  function stopNotebookMorph() {
    const m = _npMorph;
    if (!m) return;
    _npMorph = null;
    if (m.timer) { clearTimeout(m.timer); m.timer = 0; }
    for (const a of m.anims) {
      if (!a) continue;
      a.onfinish = a.oncancel = null;
      try { a.cancel(); } catch {}
    }
    m.holdEl?.classList?.remove("is-np-folding", "is-np-folding-open");
    m.targetEl?.classList?.remove("is-np-target");
    if (m.capEl) m.capEl.hidden = true;
    if (m.shadowEl) m.shadowEl.hidden = true;
    clearNotebookShadowStyles(m.msTop, m.msMid, m.msMidBox, m.msBtm);
    if (notesPane) {
      notesPane.classList?.remove("is-np-morph", "is-np-flip", "is-np-swap", "is-np-shadow-exp");
      if (notesPane.style) notesPane.style.height = notesPane.style.maxHeight = "";
    }
  }
  function markNotebookReveal(els) {
    if (!gmLive()) return;
    let i = 0;
    for (const el of els || []) {
      if (!el?.classList || el.hidden) continue;
      el.style?.setProperty("--stagger", Math.min(48, i++ * 12) + "ms");
      gmIn(el, "is-np-reveal");
    }
  }
  function startNotebookWAAPI(el, kf, opt) {
    if (!el || typeof el.animate !== "function") return null;
    try { return el.animate(kf, opt); } catch { return null; }
  }
  function runNotebookMorph(mutateFn, opts = {}) {
    const canAnim = !!(notesPane && notesOpen && gmLive()
      && !notesPane.classList.contains("is-hidden")
      && !$("#v-collie")?.classList?.contains("no-notes-anim"));
    if (!canAnim) {
      stopNotebookMorph();
      mutateFn();
      if (opts.resetScrollTop && npBodyEl) npBodyEl.scrollTop = 0;
      return;
    }
    const canWAAPI = typeof notesPane.animate === "function";
    const wide = isWideNotesViewport(), stBefore = npBodyEl?.scrollTop || 0, wasScrolled = stBefore > 2;
    const swapBody = !!opts.swapBody, swapTab = !!opts.swapTab;
    const skipFlip = !canWAAPI || (wasScrolled && !!opts.resetScrollTop);
    const snapY = (el) => { const r = el && !el.hidden && el.isConnected && el.getBoundingClientRect?.(); return (r && r.top != null && r.height > 0) ? r.top : null; };
    const clamp = (v, lim) => Math.max(-lim, Math.min(lim, v));
    const liveH = () => {
      const m = _npMorph;
      if (!m || !m.morphCard) return 0;
      const p = m.cardAnim?.effect?.getComputedTiming?.()?.progress;
      const t = (typeof p === "number" && Number.isFinite(p)) ? p : Math.min(1, Math.max(0, (performance.now() - m.t0) / Math.max(1, m.dur)));
      return m.fromH + (m.toH - m.fromH) * t;
    };
    const liveShadowOp = () => {
      const m = _npMorph;
      if (!m || !m.morphCard || !m.shadowExp) return null;
      const p = m.shadowOpAnim?.effect?.getComputedTiming?.()?.progress;
      const t = (typeof p === "number" && Number.isFinite(p)) ? p : Math.min(1, Math.max(0, (performance.now() - m.t0) / Math.max(1, m.dur)));
      return m.fromShadowOp + (m.toShadowOp - m.fromShadowOp) * t;
    };
    const wasExpanded = notesPane.classList.contains("is-expanded");
    const prevShadowOp = liveShadowOp();
    const fromH = (wide && canWAAPI) ? (liveH() || (notesPane.getBoundingClientRect?.()?.height || 0)) : 0;
    const bodyRectBefore = (swapTab || swapBody) ? (npBodyEl?.getBoundingClientRect?.() || null) : null;
    const refSecs = [npSecPlansEl, $("#np-sec-files"), $("#np-sec-timers")].filter(Boolean);
    let refBefore = skipFlip ? null : snapY(npRefEl);
    const refSecBefore = new Map(), rowBefore = new Map();
    const targetEl = opts.targetEl || null;
    const targetTopBefore = targetEl ? snapY(targetEl) : null;

    // Snapshot already-visible items before whole-card expand so existing visible rows
    // stay anchored at opacity: 1 while only newly revealed folded items gently fade in.
    const preOpenTasks = new Set();
    const preOpenRefSecs = new Set();
    const preVisiblePinIds = new Set();
    const prePlansTreeHidden = !!(npPlansTreeEl && npPlansTreeEl.hidden);
    if (swapBody && !opts.isCollapse) {
      if (sidePaneActiveMode === "pins") {
        for (const el of $("#np-pins-list")?.children || []) {
          if (!el.hidden && el.classList?.contains("np-pin-row") && el.dataset?.gotoPin) {
            preVisiblePinIds.add(el.dataset.gotoPin);
          }
        }
      } else if (thPopList) {
        for (const ch of thPopList.children || []) {
          if (!ch.hidden && ch.classList?.contains("is-open")) preOpenTasks.add(ch);
        }
      }
      for (const s of refSecs) {
        if (s && s.classList?.contains("is-ref-open")) preOpenRefSecs.add(s);
      }
    }

    let refOffscreenBefore = false;
    if (!skipFlip) {
      if (swapBody && refBefore !== null && bodyRectBefore && bodyRectBefore.height > 0) {
        if (!opts.isCollapse && refBefore >= bodyRectBefore.bottom - 4) {
          refBefore = null;
          refOffscreenBefore = true;
        } else if (opts.isCollapse && refBefore > bodyRectBefore.bottom) {
          refBefore = bodyRectBefore.bottom;
        }
      }
      if (!swapTab && refBefore !== null) {
        for (const s of refSecs) { const y = snapY(s); if (y !== null) refSecBefore.set(s, y); }
      }
      if (!swapBody && !opts.skipRowFlip && !swapTab && sidePaneActiveMode === "threads" && thPopList) {
        const afterTarget = (el, y) => el !== targetEl && (targetTopBefore === null || y > targetTopBefore + 1);
        for (const r of thPopList.children || []) {
          if (r.classList?.contains("th-card") || r.classList?.contains("th-pop-item") || r.classList?.contains("np-fold-more")) {
            const y = snapY(r);
            if (y !== null && afterTarget(r, y)) rowBefore.set(r, y);
          }
        }
        if (opts.flipParent && opts.flipParent !== thPopList) {
          for (const r of opts.flipParent.children || []) {
            if (!rowBefore.has(r) && (r.classList?.contains("th-card") || r.classList?.contains("th-pop-item"))) {
              const y = snapY(r);
              if (y !== null && afterTarget(r, y)) rowBefore.set(r, y);
            }
          }
        }
      }
    }
    stopNotebookMorph();
    _inNotebookMorph = true;
    try { mutateFn(); } finally { _inNotebookMorph = false; }
    if (opts.resetScrollTop && npBodyEl) npBodyEl.scrollTop = 0;

    const toH = (wide && canWAAPI) ? (notesPane.getBoundingClientRect?.()?.height || 0) : 0;
    const deltaH = (wide && canWAAPI && fromH > 0 && toH > 0) ? (toH - fromH) : 0;
    const scrollClamped = !opts.resetScrollTop && Math.abs((npBodyEl?.scrollTop || 0) - stBefore) > 1;
    const doFlip = !skipFlip && !scrollClamped;
    const bodyRectAfter = swapTab ? (npBodyEl?.getBoundingClientRect?.() || null) : null;
    let refAfter = doFlip ? snapY(npRefEl) : null;
    let fadeRefOnTab = false;
    if (swapTab) {
      if (doFlip && refBefore !== null && refAfter !== null) {
        const visBefore = !bodyRectBefore || bodyRectBefore.height <= 0 || refBefore < bodyRectBefore.bottom - 4;
        const visAfter = !bodyRectAfter || bodyRectAfter.height <= 0 || refAfter < bodyRectAfter.bottom - 4;
        if (!visBefore || !visAfter || Math.abs(refAfter - refBefore) > 220) {
          refAfter = null;
          if (visAfter && npRefEl && !npRefEl.hidden) fadeRefOnTab = true;
        }
      } else if (!doFlip && npRefEl && !npRefEl.hidden) {
        fadeRefOnTab = true;
      }
    }
    const refSecAfter = new Map(), rowAfter = new Map();
    if (doFlip) {
      for (const [s] of refSecBefore) { const y = snapY(s); if (y !== null) refSecAfter.set(s, y); }
      for (const [el] of rowBefore) { const y = snapY(el); if (y !== null) rowAfter.set(el, y); }
    }
    if (opts.revealEl) gmIn(opts.revealEl, opts.revealCls === "is-gm-swap" ? "is-gm-swap" : "is-np-reveal");
    if (!canWAAPI) return;

    const morphCard = wide && Math.abs(deltaH) >= 1, boxH = morphCard ? Math.max(fromH, toH) : 0;
    const holdEl = (!swapBody && !wasScrolled && !scrollClamped && opts.collapseHold) ? opts.collapseHold : null;
    if (holdEl) {
      holdEl.classList?.add("is-np-folding");
      if (opts.collapseHoldOpen) holdEl.classList?.add("is-np-folding-open");
    }
    const items = [];
    const pushY = (el, b, a, lim, pSt = 0, pEn = 0) => {
      if (b == null || a == null) return [0, 0];
      const base = holdEl ? (snapY(el) ?? a) : a;
      const st = clamp((b - base) - pSt, lim), en = clamp((a - base) - pEn, lim);
      if (Math.abs(en - st) >= 1 || Math.abs(st) >= 1) items.push({ el, st, en });
      return [st, en];
    };
    if (doFlip) {
      const [refSt, refEn] = pushY(npRefEl, refBefore, refAfter, 360);
      for (const [s, b] of refSecBefore) pushY(s, b, refSecAfter.get(s), 360, refSt, refEn);
      for (const [el, b] of rowBefore) pushY(el, b, rowAfter.get(el), 240);
    }

    let maxD = Math.abs(deltaH);
    for (const it of items) maxD = Math.max(maxD, Math.abs(it.en - it.st));
    const closing = opts.isCollapse != null ? !!opts.isCollapse : deltaH < -0.5;
    const dur = closing
      ? Math.round(Math.min(255, Math.max(210, 195 + maxD * 0.16)))
      : Math.round(Math.min(290, Math.max(240, 220 + maxD * 0.19)));
    const ease = closing ? NP_MORPH_EASE_CLOSE : NP_MORPH_EASE_OPEN;

    // Collect ONLY newly revealed folded elements on whole-card expand (zero item cap).
    // Already-visible top rows and visible #np-ref stay steady at opacity: 1 (zero blank flash).
    const collectExpandRevealEls = () => {
      const out = [];
      const seen = new Set();
      const push = (el) => {
        if (!el || el.hidden || seen.has(el)) return;
        seen.add(el);
        out.push(el);
      };
      const directFoldInner = (foldEl) => {
        for (const c of foldEl?.children || []) {
          if (c?.classList?.contains("np-fold-inner")) return c;
        }
        return null;
      };
      const isNestedInFoldMore = (inner) => {
        const fold = inner?.parentElement;
        let cur = fold?.parentElement || null;
        while (cur) {
          if (cur.classList?.contains("np-fold-more")) return true;
          cur = cur.parentElement || null;
        }
        return false;
      };
      if (sidePaneActiveMode === "pins") {
        for (const el of $("#np-pins-list")?.children || []) {
          if (el.hidden) continue;
          if (el.classList?.contains("np-pin-row") && el.dataset?.gotoPin && preVisiblePinIds.has(el.dataset.gotoPin)) continue;
          push(el);
        }
      } else if (thPopList) {
        for (const ch of thPopList.children || []) {
          if (ch.hidden) continue;
          if (ch.classList?.contains("np-fold-more")) {
            push(directFoldInner(ch) || ch);
          } else {
            if (ch.classList?.contains("is-open") && !preOpenTasks.has(ch) && ch.dataset?.npHasExp !== "0") {
              const expInner = ch.querySelector?.(".np-task-exp-inner");
              if (expInner) push(expInner);
            }
            const folds = ch.querySelectorAll?.(".np-fold > .np-fold-inner");
            if (folds?.length) {
              for (const inner of folds) {
                if (!isNestedInFoldMore(inner)) push(inner);
              }
            } else {
              for (const c of ch.children || []) {
                if (c?.classList?.contains("np-fold")) push(directFoldInner(c) || c);
              }
            }
          }
        }
      }
      if (npRefEl && !npRefEl.hidden) {
        if (refOffscreenBefore) {
          push(npRefEl);
        } else {
          if (npSecPlansEl && !npSecPlansEl.hidden && !npSecPlansEl.classList?.contains("is-folded")
            && prePlansTreeHidden && npPlansTreeEl && !npPlansTreeEl.hidden) {
            push(npPlansTreeEl);
          }
          for (const sec of [$("#np-sec-files"), $("#np-sec-timers")]) {
            if (!sec || sec.hidden || sec.classList?.contains("is-folded") || preOpenRefSecs.has(sec)) continue;
            for (const inner of sec.querySelectorAll?.(".np-fold > .np-fold-inner") || []) {
              if (!isNestedInFoldMore(inner)) push(inner);
            }
          }
        }
      }
      return out;
    };

    const fadeOutEl = holdEl ? (opts.fadeOutEl || null) : null;
    const fadeInPlans = [];
    if (swapBody && !closing) {
      const els = collectExpandRevealEls();
      for (let i = 0; i < els.length; i++) {
        fadeInPlans.push({
          el: els[i],
          delay: NP_SWAP_FADE_OPEN_DELAY + Math.min(NP_SWAP_STAGGER_MAX, i * NP_SWAP_STAGGER_STEP),
          dur: NP_SWAP_FADE_OPEN_DUR,
          easing: NP_FADE_EASE_OPEN,
        });
      }
    } else if (!swapBody && fadeRefOnTab && npRefEl && !npRefEl.hidden) {
      fadeInPlans.push({
        el: npRefEl,
        delay: 0,
        dur: closing ? NP_SWAP_FADE_CLOSE_DUR : NP_SWAP_FADE_OPEN_DUR,
        easing: closing ? NP_FADE_EASE_CLOSE : NP_FADE_EASE_OPEN,
      });
    }
    if (!morphCard && !items.length && !fadeOutEl && !fadeInPlans.length) {
      holdEl?.classList?.remove("is-np-folding", "is-np-folding-open");
      return;
    }

    const timing = { duration: dur, easing: ease, fill: "both" };
    const clip = (b) => `inset(0px 0px ${Math.max(0, b).toFixed(2)}px 0px round 14px)`;
    const trY = (y) => `translate3d(0px, ${y.toFixed(2)}px, 0px)`;
    const anims = [];
    let cardAnim = null, capEl = null, shadowEl = null, shadowOpAnim = null, msTop = null, msMid = null, msMidBox = null, msBtm = null, lead = null, maxEnd = 0;
    let shadowExp = false, fromShadowOp = 1, toShadowOp = 1;
    const track = (a, endMs) => {
      if (!a) return;
      anims.push(a);
      if (!lead || endMs > maxEnd) { maxEnd = endMs; lead = a; }
    };
    const activeTarget = (items.length || holdEl) ? targetEl : null;
    if (swapBody) notesPane.classList.add("is-np-swap");
    if (items.length || holdEl) {
      notesPane.classList.add("is-np-flip");
      activeTarget?.classList?.add("is-np-target");
    }
    if (morphCard) {
      const innerEl = notesPane.querySelector?.(".np-inner");
      const clipTarget = (innerEl && typeof innerEl.animate === "function") ? innerEl : notesPane;
      const nowExpanded = notesPane.classList.contains("is-expanded");
      notesPane.classList.add("is-np-morph");
      notesPane.style.height = boxH.toFixed(2) + "px";
      notesPane.style.maxHeight = "none";
      cardAnim = startNotebookWAAPI(clipTarget, [{ clipPath: clip(boxH - fromH) }, { clipPath: clip(boxH - toH) }], timing);
      track(cardAnim, dur);
      shadowEl = $("#np-morph-shadow") || notesPane.querySelector?.(".np-morph-shadow") || null;
      if (shadowEl) {
        msTop = shadowEl.querySelector?.(".np-ms-top") || null;
        msMid = shadowEl.querySelector?.(".np-ms-mid") || null;
        msMidBox = shadowEl.querySelector?.(".np-ms-mid-box") || null;
        msBtm = shadowEl.querySelector?.(".np-ms-btm") || null;
        if (msTop && msMid && msMidBox && msBtm) {
          const minH = Math.min(fromH, toH);
          const topKeep = Math.min(72, Math.max(1, Math.floor(minH * 0.45)));
          const btmKeep = Math.min(48, Math.max(1, Math.floor(minH * 0.30)));
          const capH = Math.min(boxH, Math.max(160, topKeep + btmKeep + 40));
          const refMidH = Math.max(1, boxH - topKeep - btmKeep);
          const midFrom = Math.max(0.5, fromH - topKeep - btmKeep);
          const midTo = Math.max(0.5, toH - topKeep - btmKeep);
          shadowExp = wasExpanded !== nowExpanded || prevShadowOp !== null;
          if (shadowExp) {
            notesPane.classList.add("is-np-shadow-exp");
            fromShadowOp = prevShadowOp !== null ? prevShadowOp : (wasExpanded ? 1 : NP_SHADOW_COMPACT_OP);
            toShadowOp = nowExpanded ? 1 : NP_SHADOW_COMPACT_OP;
          }
          if (msTop.style) {
            msTop.style.height = capH.toFixed(2) + "px";
            msTop.style.clipPath = `inset(-64px -64px ${Math.max(0, capH - topKeep).toFixed(2)}px -64px)`;
          }
          if (msMid.style) {
            msMid.style.top = topKeep + "px";
            msMid.style.height = refMidH.toFixed(2) + "px";
          }
          if (msMidBox.style) {
            msMidBox.style.top = (-topKeep) + "px";
            msMidBox.style.height = boxH.toFixed(2) + "px";
            msMidBox.style.clipPath = `inset(${topKeep}px -64px ${btmKeep}px -64px)`;
          }
          if (msBtm.style) {
            msBtm.style.height = capH.toFixed(2) + "px";
            msBtm.style.clipPath = `inset(${Math.max(0, capH - btmKeep).toFixed(2)}px -64px -64px -64px)`;
          }
          shadowEl.hidden = false;
          const midAnim = startNotebookWAAPI(msMid, [
            { transform: `translate3d(0px, 0px, 0px) scaleY(${(midFrom / refMidH).toFixed(5)})` },
            { transform: `translate3d(0px, 0px, 0px) scaleY(${(midTo / refMidH).toFixed(5)})` },
          ], timing);
          const btmAnim = startNotebookWAAPI(msBtm, [
            { transform: trY(fromH - capH) },
            { transform: trY(toH - capH) },
          ], timing);
          if (midAnim) track(midAnim, dur);
          if (btmAnim) track(btmAnim, dur);
          if (shadowExp && Math.abs(toShadowOp - fromShadowOp) >= 0.005) {
            shadowOpAnim = startNotebookWAAPI(shadowEl, [{ opacity: fromShadowOp }, { opacity: toShadowOp }], timing);
            if (shadowOpAnim) track(shadowOpAnim, dur);
          }
          if (!midAnim && !btmAnim) {
            shadowEl.hidden = true;
            clearNotebookShadowStyles(msTop, msMid, msMidBox, msBtm);
          }
        }
      }
      capEl = $("#np-morph-cap") || notesPane.querySelector?.(".np-morph-cap") || null;
      if (capEl) {
        capEl.hidden = false;
        const capAnim = startNotebookWAAPI(capEl, [{ transform: trY(Math.max(0, fromH - 16)) }, { transform: trY(Math.max(0, toH - 16)) }], timing);
        if (capAnim) track(capAnim, dur); else capEl.hidden = true;
      }
    }
    if (fadeOutEl) {
      track(startNotebookWAAPI(fadeOutEl, [{ opacity: 1 }, { opacity: 0 }], { duration: NP_FOLD_FADE_DUR, easing: NP_FADE_EASE_CLOSE, fill: "both" }), NP_FOLD_FADE_DUR);
    }
    for (const f of fadeInPlans) {
      const fOpt = { duration: f.dur, easing: f.easing || NP_FADE_EASE_OPEN, fill: "both" };
      if (f.delay > 0) fOpt.delay = f.delay;
      track(startNotebookWAAPI(f.el, [{ opacity: 0 }, { opacity: 1 }], fOpt), f.delay + f.dur);
    }
    for (const it of items) {
      track(startNotebookWAAPI(it.el, [{ transform: trY(it.st) }, { transform: trY(it.en) }], timing), dur);
    }
    if (!anims.length) {
      holdEl?.classList?.remove("is-np-folding", "is-np-folding-open");
      activeTarget?.classList?.remove("is-np-target");
      if (capEl) capEl.hidden = true;
      if (shadowEl) shadowEl.hidden = true;
      clearNotebookShadowStyles(msTop, msMid, msMidBox, msBtm);
      notesPane.classList.remove("is-np-morph", "is-np-flip", "is-np-swap", "is-np-shadow-exp");
      notesPane.style.height = notesPane.style.maxHeight = "";
      return;
    }
    const stObj = { anims, cardAnim, capEl, shadowEl, shadowOpAnim, shadowExp, fromShadowOp, toShadowOp, msTop, msMid, msMidBox, msBtm, holdEl, targetEl: activeTarget, morphCard, fromH, toH, boxH, dur, t0: performance.now(), timer: 0 };
    _npMorph = stObj;
    const finish = () => { if (_npMorph === stObj) stopNotebookMorph(); };
    if (lead) lead.onfinish = finish;
    stObj.timer = setTimeout(finish, Math.max(dur, maxEnd) + 80);
  }
