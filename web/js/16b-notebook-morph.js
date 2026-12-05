  // ───────────────────────────── Notebook Pure-GPU Morph & FLIP Controller
  var _npMorph = null;
  function easeOutNote(t) { return cubicBezierY(t, 0.24, 0.82, 0.30, 1); }
  function easeOutNoteClose(t) { return cubicBezierY(t, 0.28, 0.76, 0.28, 1); }
  function stopNotebookMorph() {
    const m = _npMorph;
    if (!m) return;
    _npMorph = null;
    if (m.raf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(m.raf);
    m.holdEl?.classList?.remove("is-np-folding");
    if (notesPane) {
      notesPane.classList?.remove("is-np-morph");
      const st = notesPane.style;
      if (st) { st.height = st.maxHeight = st.clipPath = ""; st.removeProperty("--np-cap-y"); }
    }
    for (const it of m.items) if (it.el?.style) it.el.style.transform = "";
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
  function runNotebookMorph(mutateFn, opts = {}) {
    if (!(notesPane && notesOpen && gmLive() && typeof requestAnimationFrame === "function"
      && !notesPane.classList.contains("is-hidden") && !$("#v-collie")?.classList?.contains("no-notes-anim"))) {
      stopNotebookMorph(); mutateFn();
      if (opts.resetScrollTop && npBodyEl) npBodyEl.scrollTop = 0;
      return;
    }
    const wide = isWideNotesViewport(), fromH = (_npMorph?.curH || 0) || (notesPane.getBoundingClientRect?.()?.height || 0);
    const wasScrolled = (npBodyEl?.scrollTop || 0) > 2;
    const snapY = (el) => { const r = el && !el.hidden && el.isConnected && el.getBoundingClientRect?.(); return (r && r.top != null && r.height > 0) ? r.top : null; };
    const clamp = (v, lim) => Math.max(-lim, Math.min(lim, v));
    const refSecs = [npSecPlansEl, $("#np-sec-files"), $("#np-sec-timers")].filter(Boolean);
    const refBefore = snapY(npRefEl), refSecBefore = new Map(), rowBefore = new Map(), pinBefore = new Map();
    for (const s of refSecs) { const y = snapY(s); if (y !== null) refSecBefore.set(s, y); }
    if (!opts.skipRowFlip) {
      if (sidePaneActiveMode === "threads" && thPopList) {
        for (const r of thPopList.children || []) if (r.classList?.contains("th-pop-item")) { const y = snapY(r); if (y !== null) rowBefore.set(r, y); }
      } else if (sidePaneActiveMode === "notes") {
        for (const r of $("#np-tasks-list")?.children || []) if (!r.classList?.contains("np-fold-more")) { const y = snapY(r); if (y !== null) rowBefore.set(r, y); }
      } else if (sidePaneActiveMode === "pins") {
        for (const r of $("#np-pins-list")?.querySelectorAll?.(".np-pin-row") || []) { const p = r.dataset?.gotoPin, y = p ? snapY(r) : null; if (y !== null) pinBefore.set(p, y); }
      }
    }
    stopNotebookMorph();
    mutateFn();
    if (opts.resetScrollTop && npBodyEl) npBodyEl.scrollTop = 0;

    const toH = notesPane.getBoundingClientRect?.()?.height || 0;
    const deltaH = (wide && fromH > 0 && toH > 0) ? (toH - fromH) : 0;
    const refAfter = snapY(npRefEl), refSecAfter = new Map(), rowAfter = new Map(), pinAfter = new Map(), newPins = [];
    for (const s of refSecs) { const y = snapY(s); if (y !== null) refSecAfter.set(s, y); }
    for (const [el] of rowBefore) { const y = snapY(el); if (y !== null) rowAfter.set(el, y); }
    if (!opts.skipRowFlip && sidePaneActiveMode === "pins") {
      for (const el of $("#np-pins-list")?.children || []) {
        const p = el.dataset?.gotoPin;
        if (p && pinBefore.has(p)) { const y = snapY(el); if (y !== null) pinAfter.set(p, [el, y]); }
        else if (opts.revealNewPins) newPins.push(el);
      }
    }
    const holdEl = (wide && !wasScrolled && opts.collapseHold) ? opts.collapseHold : null;
    holdEl?.classList?.add("is-np-folding");
    const morphCard = wide && Math.abs(deltaH) >= 1, boxH = morphCard ? Math.max(fromH, toH) : 0;
    if (morphCard) {
      notesPane.classList.add("is-np-morph");
      notesPane.style.height = boxH.toFixed(2) + "px";
      notesPane.style.maxHeight = "none";
    }

    const items = [];
    const pushY = (el, b, a, lim, pSt = 0, pEn = 0) => {
      if (b == null || a == null) return [0, 0];
      const base = holdEl ? (snapY(el) ?? a) : a;
      const st = clamp((b - base) - pSt, lim), en = clamp((a - base) - pEn, lim);
      if (Math.abs(en - st) >= 1 || Math.abs(st) >= 1) items.push({ el, st, en });
      return [st, en];
    };
    const [refSt, refEn] = pushY(npRefEl, refBefore, refAfter, 360);
    for (const s of refSecs) pushY(s, refSecBefore.get(s), refSecAfter.get(s), 360, refSt, refEn);
    for (const [el, b] of rowBefore) pushY(el, b, rowAfter.get(el), 240);
    for (const [p, [el, a]] of pinAfter) { const st = clamp(pinBefore.get(p) - a, 240); if (Math.abs(st) >= 1) items.push({ el, st, en: 0 }); }

    if (newPins.length) markNotebookReveal(newPins);
    if (opts.revealEl) gmIn(opts.revealEl, opts.revealCls || "is-np-reveal");
    if (!morphCard && !items.length) { holdEl?.classList?.remove("is-np-folding"); return; }

    let maxD = Math.abs(deltaH);
    for (const it of items) maxD = Math.max(maxD, Math.abs(it.en - it.st));
    const closing = opts.isCollapse != null ? !!opts.isCollapse : deltaH < -0.5;
    const dur = closing ? Math.round(Math.min(275, Math.max(220, 205 + maxD * 0.22))) : Math.round(Math.min(315, Math.max(250, 230 + maxD * 0.26)));
    const easeFn = closing ? easeOutNoteClose : easeOutNote, t0 = performance.now();
    const stObj = { raf: 0, curH: fromH, holdEl, items };
    _npMorph = stObj;
    const apply = (e) => {
      if (morphCard) {
        const curH = fromH + deltaH * e;
        stObj.curH = curH;
        notesPane.style.clipPath = `inset(0 0 ${Math.max(0, boxH - curH).toFixed(2)}px 0 round 14px)`;
        notesPane.style.setProperty("--np-cap-y", `${Math.max(0, curH - 16).toFixed(2)}px`);
      }
      for (const it of items) {
        const v = (it.st + (it.en - it.st) * e).toFixed(2);
        if (it.el?.style) it.el.style.transform = `translate3d(0, ${v}px, 0)`;
      }
    };
    apply(0);
    let sync = true;
    const step = (now) => {
      if (_npMorph !== stObj) return;
      if (sync) { stopNotebookMorph(); return; }
      const p = Math.min(1, Math.max(0, (now - t0) / dur));
      if (p >= 1) { stopNotebookMorph(); return; }
      apply(easeFn(p));
      stObj.raf = requestAnimationFrame(step);
    };
    stObj.raf = requestAnimationFrame(step);
    sync = false;
  }
