  // ───────────────────────────── Notebook Pure-WAAPI Compositor Morph & FLIP Controller
  var _npMorph = null;
  var _inNotebookMorph = false;
  var NP_MORPH_EASE_OPEN = "cubic-bezier(0.20, 0.88, 0.28, 1)";
  var NP_MORPH_EASE_CLOSE = "cubic-bezier(0.26, 0.82, 0.32, 1)";
  var NP_SWAP_FADE_OPEN_DUR = 260;
  var NP_SWAP_FADE_CLOSE_DUR = 230;
  var NP_SWAP_STAGGER_STEP = 16;
  var NP_SWAP_STAGGER_MAX = 80;
  var NP_FOLD_FADE_DUR = 160;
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
      el.style?.setProperty("--stagger", Math.min(55, i++ * 14) + "ms");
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
      ? Math.round(Math.min(325, Math.max(280, 260 + maxD * 0.17)))
      : Math.round(Math.min(360, Math.max(305, 280 + maxD * 0.22)));
    const ease = closing ? NP_MORPH_EASE_CLOSE : NP_MORPH_EASE_OPEN;

    const collectSwapOpenEls = () => {
      const out = [];
      if (sidePaneActiveMode === "pins") {
        for (const el of $("#np-pins-list")?.children || []) {
          if (!el.hidden) out.push(el);
          if (out.length >= 12) break;
        }
      } else if (thPopList) {
        for (const ch of thPopList.children || []) {
          if (ch.hidden) continue;
          if (ch.classList?.contains("np-fold-more")) {
            if (ch.classList.contains("np-th-inactive-fold")) {
              out.push(ch);
            } else {
              const sub = ch.querySelector?.(".np-th-sublist");
              if (sub?.children?.length) {
                for (const sc of sub.children) {
                  if (!sc.hidden) out.push(sc);
                  if (out.length >= 12) break;
                }
              } else out.push(ch);
            }
          } else {
            out.push(ch);
          }
          if (out.length >= 12) break;
        }
      }
      if (!out.length) {
        const activePanel = sidePaneActiveMode === "pins" ? npPanelPinsEl : npPanelThreadsEl;
        if (activePanel && !activePanel.hidden) out.push(activePanel);
      }
      if (npRefEl && !npRefEl.hidden) out.push(npRefEl);
      return out;
    };

    const fadeOutEl = holdEl ? (opts.fadeOutEl || null) : null;
    const fadeInPlans = [];
    if (swapBody && !closing) {
      const els = collectSwapOpenEls();
      for (let i = 0; i < els.length; i++) {
        fadeInPlans.push({
          el: els[i],
          delay: Math.min(NP_SWAP_STAGGER_MAX, i * NP_SWAP_STAGGER_STEP),
          dur: NP_SWAP_FADE_OPEN_DUR,
        });
      }
    } else if (swapBody) {
      const activePanel = sidePaneActiveMode === "pins" ? npPanelPinsEl : npPanelThreadsEl;
      if (activePanel && !activePanel.hidden) fadeInPlans.push({ el: activePanel, delay: 0, dur: NP_SWAP_FADE_CLOSE_DUR });
      if (npRefEl && !npRefEl.hidden) fadeInPlans.push({ el: npRefEl, delay: 0, dur: NP_SWAP_FADE_CLOSE_DUR });
    } else if (fadeRefOnTab && npRefEl && !npRefEl.hidden) {
      fadeInPlans.push({ el: npRefEl, delay: 0, dur: closing ? NP_SWAP_FADE_CLOSE_DUR : NP_SWAP_FADE_OPEN_DUR });
    }
    if (!morphCard && !items.length && !fadeOutEl && !fadeInPlans.length) {
      holdEl?.classList?.remove("is-np-folding", "is-np-folding-open");
      return;
    }

    const timing = { duration: dur, easing: ease, fill: "both" };
    const clip = (b) => `inset(0px 0px ${Math.max(0, b).toFixed(2)}px 0px round 14px)`;
    const trY = (y) => `translate3d(0px, ${y.toFixed(2)}px, 0px)`;
    const anims = [];
    let cardAnim = null, capEl = null, lead = null, maxEnd = 0;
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
      notesPane.classList.add("is-np-morph");
      notesPane.style.height = boxH.toFixed(2) + "px";
      notesPane.style.maxHeight = "none";
      cardAnim = startNotebookWAAPI(notesPane, [{ clipPath: clip(boxH - fromH) }, { clipPath: clip(boxH - toH) }], timing);
      track(cardAnim, dur);
      capEl = $("#np-morph-cap") || notesPane.querySelector?.(".np-morph-cap") || null;
      if (capEl) {
        capEl.hidden = false;
        const capAnim = startNotebookWAAPI(capEl, [{ transform: trY(Math.max(0, fromH - 16)) }, { transform: trY(Math.max(0, toH - 16)) }], timing);
        if (capAnim) track(capAnim, dur); else capEl.hidden = true;
      }
    }
    if (fadeOutEl) {
      track(startNotebookWAAPI(fadeOutEl, [{ opacity: 1 }, { opacity: 0 }], { duration: NP_FOLD_FADE_DUR, easing: NP_MORPH_EASE_CLOSE, fill: "both" }), NP_FOLD_FADE_DUR);
    }
    for (const f of fadeInPlans) {
      const fOpt = { duration: f.dur, easing: ease, fill: "both" };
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
      notesPane.classList.remove("is-np-morph", "is-np-flip", "is-np-swap");
      notesPane.style.height = notesPane.style.maxHeight = "";
      return;
    }
    const stObj = { anims, cardAnim, capEl, holdEl, targetEl: activeTarget, morphCard, fromH, toH, boxH, dur, t0: performance.now(), timer: 0 };
    _npMorph = stObj;
    const finish = () => { if (_npMorph === stObj) stopNotebookMorph(); };
    if (lead) lead.onfinish = finish;
    stObj.timer = setTimeout(finish, Math.max(dur, maxEnd) + 90);
  }
