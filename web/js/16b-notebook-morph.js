  // ───────────────────────────── Notebook Pure-Opacity Disclosure Controller
  var _npMorph = null;
  function stopNotebookMorph() {
    _npMorph = null;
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
  function runNotebookMorph(mutateFn, opts = {}) {
    const canAnim = !!(notesPane && notesOpen && gmLive()
      && !notesPane.classList.contains("is-hidden")
      && !$("#v-collie")?.classList?.contains("no-notes-anim"));
    const prevPins = (canAnim && opts.revealNewPins && sidePaneActiveMode === "pins")
      ? new Set([...($("#np-pins-list")?.querySelectorAll?.(".np-pin-row") || [])].map((r) => r.dataset?.gotoPin).filter(Boolean))
      : null;
    mutateFn();
    if (opts.resetScrollTop && npBodyEl) npBodyEl.scrollTop = 0;
    if (!canAnim) return;
    if (prevPins) {
      const newPins = [];
      for (const el of $("#np-pins-list")?.children || []) {
        if (el.hidden) continue;
        const p = el.dataset?.gotoPin;
        if (!p || !prevPins.has(p)) newPins.push(el);
      }
      if (newPins.length) markNotebookReveal(newPins);
    }
    if (opts.revealEl) {
      const cls = opts.revealCls === "is-gm-swap" ? "is-gm-swap" : "is-np-reveal";
      gmIn(opts.revealEl, cls);
    }
  }
