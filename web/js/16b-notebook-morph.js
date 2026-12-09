  // ───────────────────────────── Notebook Pure-WAAPI Compositor Morph & FLIP Controller
  var _npMorph = null;
  var NP_MORPH_DUR = 220;
  var NP_SWAP_FADE_DUR = 180;
  var NP_FOLD_FADE_DUR = 120;
  var NP_MORPH_EASE = "cubic-bezier(0.22, 1, 0.36, 1)";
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
    if (notesPane) {
      notesPane.classList?.remove("is-np-morph", "is-np-flip", "is-np-swap");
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
    const skipFlip = !canWAAPI || swapBody || (wasScrolled && !!opts.resetScrollTop);
    const snapY = (el) => { const r = el && !el.hidden && el.isConnected && el.getBoundingClientRect?.(); return (r && r.top != null && r.height > 0) ? r.top : null; };
    const clamp = (v, lim) => Math.max(-lim, Math.min(lim, v));
    const liveH = () => {
      const m = _npMorph;
      if (!m || !m.morphCard) return 0;
      const p = m.cardAnim?.effect?.getComputedTiming?.()?.progress;
      const t = (typeof p === "number" && Number.isFinite(p)) ? p : Math.min(1, Math.max(0, (performance.now() - m.t0) / Math.max(1, m.dur)));
      return m.fromH + (m.toH - m.fromH) * t;
    };
    const fromH = (wide && canWAAPI) ? (liveH() || (notesPane.getBoundingClientRect?.()?.height || 0)) : 0;
    const bodyRectBefore = swapTab ? (npBodyEl?.getBoundingClientRect?.() || null) : null;
    const refSecs = [npSecPlansEl, $("#np-sec-files"), $("#np-sec-timers")].filter(Boolean);
    const refBefore = skipFlip ? null : snapY(npRefEl);
    const refSecBefore = new Map(), rowBefore = new Map();
    const targetEl = opts.targetEl || null;
    const targetTopBefore = targetEl ? snapY(targetEl) : null;
    if (!skipFlip) {
      if (!swapTab) {
        for (const s of refSecs) { const y = snapY(s); if (y !== null) refSecBefore.set(s, y); }
      }
      if (!opts.skipRowFlip && !swapTab && sidePaneActiveMode === "threads" && thPopList) {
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
    mutateFn();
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
    const fadeOutEl = holdEl ? (opts.fadeOutEl || null) : null;
    const fadeInEls = [];
    if (swapBody) {
      const activePanel = sidePaneActiveMode === "pins" ? npPanelPinsEl : npPanelThreadsEl;
      if (activePanel && !activePanel.hidden) fadeInEls.push(activePanel);
      if (npRefEl && !npRefEl.hidden) fadeInEls.push(npRefEl);
    } else if (fadeRefOnTab && npRefEl && !npRefEl.hidden) {
      fadeInEls.push(npRefEl);
    }
    if (!morphCard && !items.length && !fadeOutEl && !fadeInEls.length) {
      holdEl?.classList?.remove("is-np-folding", "is-np-folding-open");
      return;
    }

    const dur = NP_MORPH_DUR, timing = { duration: dur, easing: NP_MORPH_EASE, fill: "both" };
    const clip = (b) => `inset(0px 0px ${Math.max(0, b).toFixed(2)}px 0px round 14px)`;
    const trY = (y) => `translate3d(0px, ${y.toFixed(2)}px, 0px)`;
    const anims = [];
    let cardAnim = null, capEl = null;
    const activeTarget = (items.length || holdEl) ? targetEl : null;
    if (swapBody) notesPane.classList.add("is-np-swap");
    if (items.length || holdEl) {
      notesPane.classList.add("is-np-flip");
      activeTarget?.classList?.add("is-np-target");
    }
    if (morphCard) {
      notesPane.classList.add("is-np-morph");
      notesPane.style.height = boxH.toFixed(2) + "px";
      notesPane.style.maxHeight = "none";
      cardAnim = startNotebookWAAPI(notesPane, [{ clipPath: clip(boxH - fromH) }, { clipPath: clip(boxH - toH) }], timing);
      if (cardAnim) anims.push(cardAnim);
      capEl = $("#np-morph-cap") || notesPane.querySelector?.(".np-morph-cap") || null;
      if (capEl) {
        capEl.hidden = false;
        const capAnim = startNotebookWAAPI(capEl, [{ transform: trY(Math.max(0, fromH - 16)) }, { transform: trY(Math.max(0, toH - 16)) }], timing);
        if (capAnim) anims.push(capAnim); else capEl.hidden = true;
      }
    }
    if (fadeOutEl) {
      const fa = startNotebookWAAPI(fadeOutEl, [{ opacity: 1 }, { opacity: 0 }], { duration: NP_FOLD_FADE_DUR, easing: NP_MORPH_EASE, fill: "both" });
      if (fa) anims.push(fa);
    }
    for (const el of fadeInEls) {
      const fa = startNotebookWAAPI(el, [{ opacity: 0 }, { opacity: 1 }], { duration: NP_SWAP_FADE_DUR, easing: NP_MORPH_EASE, fill: "both" });
      if (fa) anims.push(fa);
    }
    for (const it of items) {
      const a = startNotebookWAAPI(it.el, [{ transform: trY(it.st) }, { transform: trY(it.en) }], timing);
      if (a) anims.push(a);
    }
    if (!anims.length) {
      holdEl?.classList?.remove("is-np-folding", "is-np-folding-open");
      activeTarget?.classList?.remove("is-np-target");
      if (capEl) capEl.hidden = true;
      notesPane.classList.remove("is-np-morph", "is-np-flip", "is-np-swap");
      notesPane.style.height = notesPane.style.maxHeight = "";
      return;
    }
    const stObj = { anims, cardAnim, capEl, holdEl, targetEl: activeTarget, morphCard, fromH, toH, boxH, dur, t0: performance.now(), timer: 0 };
    _npMorph = stObj;
    const finish = () => { if (_npMorph === stObj) stopNotebookMorph(); };
    const lead = cardAnim || anims[0];
    if (lead) lead.onfinish = finish;
    stObj.timer = setTimeout(finish, dur + 80);
  }
