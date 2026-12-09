  // ───────────────────────────── Notebook Pure-WAAPI Compositor Morph & FLIP Controller
  var _npMorph = null;
  var NP_MORPH_DUR = 240;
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
    if (m.capEl) m.capEl.hidden = true;
    if (notesPane) {
      notesPane.classList?.remove("is-np-morph", "is-np-flip");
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
    const wide = isWideNotesViewport(), wasScrolled = (npBodyEl?.scrollTop || 0) > 2;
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
    const fromH = (wide && canWAAPI) ? (liveH() || (notesPane.getBoundingClientRect?.()?.height || 0)) : 0;
    const refSecs = [npSecPlansEl, $("#np-sec-files"), $("#np-sec-timers")].filter(Boolean);
    const refBefore = skipFlip ? null : snapY(npRefEl);
    const refSecBefore = new Map(), rowBefore = new Map(), pinBefore = new Map();
    const prevPins = (opts.revealNewPins && sidePaneActiveMode === "pins")
      ? new Set([...($("#np-pins-list")?.querySelectorAll?.(".np-pin-row") || [])].map((r) => r.dataset?.gotoPin).filter(Boolean))
      : null;
    if (!skipFlip) {
      for (const s of refSecs) { const y = snapY(s); if (y !== null) refSecBefore.set(s, y); }
      if (!opts.skipRowFlip) {
        if (sidePaneActiveMode === "threads" && thPopList) {
          for (const r of thPopList.children || []) {
            if (r.classList?.contains("th-card") || r.classList?.contains("th-pop-item") || r.classList?.contains("np-fold-more")) {
              const y = snapY(r); if (y !== null) rowBefore.set(r, y);
            }
          }
          if (opts.flipParent && opts.flipParent !== thPopList) {
            for (const r of opts.flipParent.children || []) {
              if (!rowBefore.has(r) && (r.classList?.contains("th-card") || r.classList?.contains("th-pop-item"))) {
                const y = snapY(r); if (y !== null) rowBefore.set(r, y);
              }
            }
          }
        } else if (sidePaneActiveMode === "pins") {
          for (const r of $("#np-pins-list")?.querySelectorAll?.(".np-pin-row") || []) {
            const p = r.dataset?.gotoPin, y = p ? snapY(r) : null;
            if (y !== null) pinBefore.set(p, y);
          }
        }
      }
    }
    stopNotebookMorph();
    mutateFn();
    if (opts.resetScrollTop && npBodyEl) npBodyEl.scrollTop = 0;

    const toH = (wide && canWAAPI) ? (notesPane.getBoundingClientRect?.()?.height || 0) : 0;
    const deltaH = (wide && canWAAPI && fromH > 0 && toH > 0) ? (toH - fromH) : 0;
    const refAfter = skipFlip ? null : snapY(npRefEl);
    const refSecAfter = new Map(), rowAfter = new Map(), pinAfter = new Map(), newPins = [];
    if (!skipFlip) {
      for (const s of refSecs) { const y = snapY(s); if (y !== null) refSecAfter.set(s, y); }
      for (const [el] of rowBefore) { const y = snapY(el); if (y !== null) rowAfter.set(el, y); }
    }
    if (sidePaneActiveMode === "pins" && (prevPins || (!skipFlip && !opts.skipRowFlip))) {
      for (const el of $("#np-pins-list")?.children || []) {
        if (el.hidden) continue;
        const p = el.dataset?.gotoPin;
        if (!skipFlip && !opts.skipRowFlip && p && pinBefore.has(p)) { const y = snapY(el); if (y !== null) pinAfter.set(p, [el, y]); }
        else if (prevPins && (p ? !prevPins.has(p) : !el.classList?.contains("np-empty"))) newPins.push(el);
      }
    }
    if (newPins.length) markNotebookReveal(newPins);
    if (opts.revealEl) gmIn(opts.revealEl, opts.revealCls === "is-gm-swap" ? "is-gm-swap" : "is-np-reveal");
    if (!canWAAPI) return;

    const morphCard = wide && Math.abs(deltaH) >= 1, boxH = morphCard ? Math.max(fromH, toH) : 0;
    const holdEl = (!wasScrolled && opts.collapseHold) ? opts.collapseHold : null;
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
    if (!skipFlip) {
      const [refSt, refEn] = pushY(npRefEl, refBefore, refAfter, 360);
      for (const s of refSecs) pushY(s, refSecBefore.get(s), refSecAfter.get(s), 360, refSt, refEn);
      for (const [el, b] of rowBefore) pushY(el, b, rowAfter.get(el), 240);
      for (const [p, [el, a]] of pinAfter) { const st = clamp(pinBefore.get(p) - a, 240); if (Math.abs(st) >= 1) items.push({ el, st, en: 0 }); }
    }
    const fadeOutEl = holdEl ? (opts.fadeOutEl || null) : null;
    if (!morphCard && !items.length && !fadeOutEl) { holdEl?.classList?.remove("is-np-folding", "is-np-folding-open"); return; }

    const dur = NP_MORPH_DUR, timing = { duration: dur, easing: NP_MORPH_EASE, fill: "both" };
    const clip = (b) => `inset(0px 0px ${Math.max(0, b).toFixed(2)}px 0px round 14px)`;
    const trY = (y) => `translate3d(0px, ${y.toFixed(2)}px, 0px)`;
    const anims = [];
    let cardAnim = null, capEl = null;
    notesPane.classList.add("is-np-flip");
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
      const fa = startNotebookWAAPI(fadeOutEl, [{ opacity: 1 }, { opacity: 0 }], { duration: 160, easing: NP_MORPH_EASE, fill: "both" });
      if (fa) anims.push(fa);
    }
    for (const it of items) {
      const a = startNotebookWAAPI(it.el, [{ transform: trY(it.st) }, { transform: trY(it.en) }], timing);
      if (a) anims.push(a);
    }
    if (!anims.length) {
      holdEl?.classList?.remove("is-np-folding", "is-np-folding-open");
      if (capEl) capEl.hidden = true;
      notesPane.classList.remove("is-np-morph", "is-np-flip");
      notesPane.style.height = notesPane.style.maxHeight = "";
      return;
    }
    const stObj = { anims, cardAnim, capEl, holdEl, morphCard, fromH, toH, boxH, dur, t0: performance.now(), timer: 0 };
    _npMorph = stObj;
    const finish = () => { if (_npMorph === stObj) stopNotebookMorph(); };
    const lead = cardAnim || anims[0];
    if (lead) lead.onfinish = finish;
    stObj.timer = setTimeout(finish, dur + 80);
  }
