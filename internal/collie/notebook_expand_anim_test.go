package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestWebNotebookExpandAnimContracts verifies the pure-WAAPI compositor notebook
// height-morph & non-flashing reveal system alongside floating elevation polish:
//   - Desktop floating card restores subtle light/dark shadows without 0ms hard-cut
//     hover or expanded border color jumps (consistent --np-border: var(--line))
//   - Crisp easing & pacing (--np-ease: cubic-bezier(.24, .82, .30, 1),
//     --np-ease-close: cubic-bezier(.28, .76, .28, 1); desktop open 240/270ms &
//     close 180/220ms with 0ms .np-body delay; main-chat shift 240ms; tablet
//     drawer 270ms; mobile sheet 270ms; WAAPI morph 240-290ms open / 210-255ms close)
//   - Whole-card expand keeps already-visible top rows and visible #np-ref rock-solid at
//     opacity: 1 (ZERO blank flash), fading ONLY newly revealed folded slots
//     (36ms lead-in delay, 210ms pure opacity with cubic-bezier(0.22, 0.61, 0.36, 1),
//     12ms stagger capped at 44ms, zero 10-item cap, container-level .np-fold-more fade,
//     and direct .th-pop-item > .np-fold > .np-fold-inner coverage) while #np-ref glides smoothly
//   - Whole-card collapse keeps visible rows and #np-ref at opacity: 1 (ZERO
//     opacity 0->1 flash) while shrinking height via WAAPI clipPath + .np-morph-cap
//   - Single-section fold / single-task accordion uses rigid downstream opaque-curtain
//     WAAPI FLIP strictly below the target, freely interruptible mid-flight with 0 rAFs
func TestWebNotebookExpandAnimContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	rootDir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	buildScript := func(checkDemo bool) string {
		mode := "web"
		if checkDemo {
			mode = "demo"
		}
		return `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const rootDir = process.argv[1];
const testMode = "` + mode + `";
const bundle = require(path.resolve(rootDir, "scripts/web-bundle.cjs"));
const cssSrc = bundle.readWebAppCSS(rootDir);
const demoCssSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.css"), "utf8");
const appSrc = bundle.readWebAppJS(rootDir);
const demoAppSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.js"), "utf8");
const indexHtmlSrc = fs.readFileSync(path.join(rootDir, "web", "index.html"), "utf8");
const demoHtmlSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "index.html"), "utf8");
const i18nSrc = fs.readFileSync(path.join(rootDir, "web", "i18n.js"), "utf8");
const nbCssSrc = fs.readFileSync(path.join(rootDir, "web", "css", "05-notebook-sidecard.css"), "utf8");
const nbJsSrc = fs.readFileSync(path.join(rootDir, "web", "js", "16-notebook.js"), "utf8");
const morphJsSrc = fs.readFileSync(path.join(rootDir, "web", "js", "16b-notebook-morph.js"), "utf8");

// ─── 1. Static HTML / CSS / JS / docs/demo Parity Contracts ───
const htmlTargets = testMode === "demo" ? [["docs/demo/index.html", demoHtmlSrc]] : [["web/index.html", indexHtmlSrc]];
for (const [label, html] of htmlTargets) {
  assert.ok(
    html.includes('<div class="np-morph-cap" id="np-morph-cap" aria-hidden="true" hidden></div>'),
    label + ": includes lightweight hidden .np-morph-cap child inside #notes-pane",
  );
  assert.ok(
    html.includes('<div class="np-morph-shadow" id="np-morph-shadow" aria-hidden="true" hidden>'),
    label + ": includes lightweight hidden .np-morph-shadow 3-slice shadow shell inside #notes-pane",
  );
}
if (testMode === "web") {
  assert.ok(!/transition:[^;]*max-height/.test(nbCssSrc), "05-notebook-sidecard.css must keep zero max-height transitions");
  assert.ok(!/transition:[^;]*grid-template-rows/.test(nbCssSrc), "05-notebook-sidecard.css must keep zero grid-template-rows transitions");
} else {
  assert.ok(demoCssSrc.startsWith(cssSrc), "docs/demo/app.css must stay strictly synced with web/app.css");
}

const cssTargets = testMode === "demo" ? [["docs/demo/app.css", demoCssSrc]] : [["web/app.css", cssSrc]];
for (const [label, src] of cssTargets) {
  assert.ok(src.includes("--np-ease: cubic-bezier(.24, .82, .30, 1);"), label + ": defines crisp --np-ease");
  assert.ok(src.includes("--np-ease-close: cubic-bezier(.28, .76, .28, 1);"), label + ": defines crisp --np-ease-close");
  assert.ok(src.includes("--np-ease-fade: cubic-bezier(.22, .61, .36, 1);"), label + ": defines soft --np-ease-fade for pure-opacity reveals");
  assert.ok(src.includes("--np-shadow: 0 1px 2px rgba(0, 0, 0, .03), 0 8px 24px rgba(0, 0, 0, .06);"), label + ": restores light subtle floating shadow");
  assert.ok(src.includes("--np-shadow-exp: 0 2px 6px rgba(0, 0, 0, .04), 0 12px 32px rgba(0, 0, 0, .085);"), label + ": restores light subtle expanded shadow");
  assert.ok(src.includes("inset 0 1px 0 rgba(255, 255, 255, .045), 0 2px 6px rgba(0, 0, 0, .28), 0 12px 28px rgba(0, 0, 0, .36)"), label + ": restores dark subtle floating shadow");
  assert.ok(src.includes("box-shadow: var(--np-shadow);") && src.includes("box-shadow: var(--np-shadow-exp);"), label + ": applies shadow hierarchy on .notepane and .notepane.is-expanded");
  assert.ok(!src.includes(".notepane:not(.is-hidden):not(.is-expanded):hover { border-color: var(--line-2); }"), label + ": forbids 0ms hard-cut hover border darkening");
  assert.ok(!/^\.notepane\.is-expanded\s*\{[^}]*(?:--np-border:\s*var\(--line-2\)|border-color:\s*var\(--line-2\))/m.test(src), label + ": forbids 0ms hard-cut expanded border darkening");
  assert.ok(src.includes("opacity 240ms var(--np-ease)") && src.includes("transform 270ms var(--np-ease)"), label + ": desktop floating card uses crisp 240/270ms open");
  assert.ok(src.includes("opacity 180ms var(--np-ease-close)") && src.includes("transform 220ms var(--np-ease-close)"), label + ": desktop floating card uses crisp 180/220ms close");
  assert.ok(src.includes("transition: opacity 210ms var(--np-ease);") && !src.includes("opacity 280ms var(--np-ease) 40ms"), label + ": desktop .np-body opens cleanly with 0ms blank lag");
  assert.ok(src.includes("transform 270ms var(--np-ease), visibility 0ms;"), label + ": tablet drawer and mobile sheet use crisp 270ms open");
  assert.ok(!src.includes("opacity 260ms var(--np-ease) 55ms") && !src.includes("opacity 270ms var(--np-ease) 60ms"), label + ": drawer/sheet remove 55-60ms .np-body lag");
  assert.ok(src.includes(".notepane.is-dragging .np-body { opacity: 1; transition: none !important; }"), label + ": dragging sheet keeps body crisp at opacity 1 without transition lag");
  assert.ok(src.includes(".np-skel-bar {") && src.includes("@keyframes np-skel-pulse"), label + ": defines quiet pure-opacity cold-load skeleton bar");
  assert.ok(!src.includes("--np-cap-y"), label + ": forbids legacy per-frame --np-cap-y CSS variable");
  assert.ok(!src.includes(".notepane.is-np-morph::after"), label + ": replaces ::after pseudo cap with real .np-morph-cap child");
  assert.ok(!src.includes(".np-sec-acts > .np-more-pill"), label + ": removes dead max-inline-size/padding-inline rules on .np-sec-acts > .np-more-pill");
  assert.ok(
    /^\.notepane\s*\{[^}]*contain:\s*layout style paint;[^}]*overflow:\s*hidden;/m.test(src),
    label + ": resting .notepane preserves contain: layout style paint and overflow: hidden",
  );
  assert.ok(
    /\.notepane\.is-np-morph\s*\{[^}]*contain:\s*layout style;[^}]*overflow:\s*visible;/m.test(src),
    label + ": active .notepane.is-np-morph keeps contain: layout style during WAAPI clip-path morph",
  );
  assert.ok(
    src.includes(".np-morph-cap {") && src.includes(".notepane.is-np-morph > .np-morph-cap:not([hidden])")
      && src.includes(".np-morph-shadow {") && src.includes(".notepane.is-np-morph > .np-morph-shadow:not([hidden])")
      && src.includes(".notepane.is-np-morph > .np-inner {"),
    label + ": styles .np-morph-cap/.np-morph-shadow hidden at rest and moves clip-path surface to .np-inner during morph",
  );
  assert.ok(
    !src.includes(".notepane.is-np-folding .np-sec-primary .np-fold")
      && src.includes(".notepane.is-np-swap :is(.np-fold > .np-fold-inner")
      && src.includes(".np-ref-sec:not(.is-folded).is-np-folding .np-fold")
      && src.includes(".np-task-card.is-np-folding > .np-task-exp")
      && src.includes(".th-card.is-np-folding > .np-task-exp")
      && src.includes(".np-th-sec-inactive.is-np-folding .np-th-inactive-body")
      && src.includes(".np-ref-sec.is-folded.is-np-folding .np-sec-body")
      && src.includes(".np-ref-sec + .np-ref-sec::before"),
    label + ": forbids whole-card .is-np-folding while keeping .is-np-swap and single-section/card curtains",
  );
  assert.ok(
    !src.includes("#v-collie.has-notes #super-thread") && !src.includes("#v-collie.has-notes #super-composer"),
    label + ": toggling #v-collie.has-notes must never alter #super-thread/#super-composer padding",
  );
  assert.ok(
    src.includes(".app:not(.has-drawer) #v-collie #super-thread,\n  .app:not(.has-drawer) #v-collie #super-working")
      && src.includes(".app:not(.has-drawer) #v-collie #super-composer"),
    label + ": reserves constant safe right clearance without tying padding to .has-notes",
  );
  assert.ok(
    src.includes("#v-collie > .viewer:has(~ #super-composer > .super-jump:not([hidden]):not([data-closing])) > #super-thread:has("),
    label + ": preserves sibling-scoped .super-jump clearance :has()",
  );
  assert.ok(
    !src.includes("#v-collie:has("),
    label + ": strictly forbids root-level #v-collie:has( invalidation selector",
  );
  assert.ok(
    /@media\s*\(min-width:\s*1280px\)\s*and\s*\(hover:\s*hover\)\s*and\s*\(pointer:\s*fine\)\s*and\s*\(prefers-reduced-motion:\s*no-preference\)\s*\{[^}]*#v-collie\.is-notes-shifting:not\(\.no-notes-anim\)\s*\.thread[^}]*transition:\s*transform 240ms var\(--np-ease\);/m.test(src),
    label + ": drives main-chat notebook shift via pure CSS compositor transition (240ms)",
  );
  const revealKf = src.match(/@keyframes\s+np-reveal\s*\{([\s\S]*?)\n\}/);
  assert.ok(revealKf && revealKf[1].includes("opacity: 0") && revealKf[1].includes("opacity: 1") && !/transform|translate/i.test(revealKf[1]), label + ": @keyframes np-reveal must be pure opacity with zero transform");
  const skelKf = src.match(/@keyframes\s+np-skel-pulse\s*\{([\s\S]*?)\n\}/);
  assert.ok(skelKf && !/transform|translate|background-position/i.test(skelKf[1]), label + ": @keyframes np-skel-pulse must be pure opacity with zero transform/reflow");
  assert.ok(src.includes(".is-np-reveal { animation: np-reveal 210ms var(--np-ease-fade)"), label + ": uses soft pure-opacity .is-np-reveal");
  assert.ok(src.includes(".np-more-pill:not([hidden])") && src.includes("@starting-style"), label + ": keeps @starting-style soft opacity entrance on reappearing +N pill");
  assert.ok(src.includes(".np-morph-cap { display: none !important; }") && src.includes(".np-morph-shadow { display: none !important; }") && src.includes(".np-th-chev, .np-th-inactive-body-inner { transition: none; }"), label + ": disables motion and hides .np-morph-cap/.np-morph-shadow under prefers-reduced-motion: reduce");
}

// Guard 16b-notebook-morph.js: MUST use WAAPI clipPath + transform, MUST NOT use per-frame rAF or --np-cap-y
assert.ok(morphJsSrc.includes(".animate("), "16b-notebook-morph.js must drive animations via WAAPI Element.animate()");
assert.ok(morphJsSrc.includes("clipPath:") && morphJsSrc.includes("inset(0px 0px "), "16b-notebook-morph.js must animate card height via WAAPI clipPath inset(...px ... round 14px)");
assert.ok(morphJsSrc.includes("translate3d(0px, "), "16b-notebook-morph.js must animate .np-morph-cap and FLIP sections via WAAPI translate3d");
assert.ok(
  morphJsSrc.includes('NP_MORPH_EASE_OPEN = "cubic-bezier(0.24, 0.82, 0.30, 1)"')
    && morphJsSrc.includes('NP_MORPH_EASE_CLOSE = "cubic-bezier(0.28, 0.76, 0.28, 1)"')
    && morphJsSrc.includes('NP_FADE_EASE_OPEN = "cubic-bezier(0.22, 0.61, 0.36, 1)"')
    && morphJsSrc.includes('NP_FADE_EASE_CLOSE = "cubic-bezier(0.32, 0.72, 0.36, 1)"')
    && morphJsSrc.includes("NP_SWAP_FADE_OPEN_DELAY = 36")
    && morphJsSrc.includes("NP_SWAP_FADE_OPEN_DUR = 210")
    && morphJsSrc.includes("NP_SWAP_FADE_CLOSE_DUR = 160")
    && morphJsSrc.includes("NP_SWAP_STAGGER_STEP = 12")
    && morphJsSrc.includes("NP_SWAP_STAGGER_MAX = 44")
    && morphJsSrc.includes("NP_FOLD_FADE_DUR = 140"),
  "16b-notebook-morph.js must use crisp morph curves and soft delayed pure-opacity reveal pacing",
);
assert.ok(!morphJsSrc.includes("out.length >= 10"), "16b-notebook-morph.js must not hard-cap expand reveals at 10 items");
assert.ok(!morphJsSrc.includes('".th-pop-item > .np-fold > .np-fold-inner"'), "16b-notebook-morph.js must match direct .th-pop-item > .np-fold > .np-fold-inner without self-selector miss");
for (const forbidden of ["requestAnimationFrame", "cancelAnimationFrame", "--np-cap-y"]) {
  assert.ok(!morphJsSrc.includes(forbidden), "16b-notebook-morph.js must not contain " + forbidden);
}

assert.ok(!nbJsSrc.includes("is-gm-item-in"), "16-notebook.js must not use vertical-slide is-gm-item-in");
assert.ok(!nbJsSrc.includes("_collieShiftRAF"), "16-notebook.js must not retain rAF shift loop state");
const syncShiftBlock = nbJsSrc.slice(nbJsSrc.indexOf("function syncCollieLeftShift("), nbJsSrc.indexOf("function persistSidePanePref("));
assert.ok(!syncShiftBlock.includes("requestAnimationFrame"), "syncCollieLeftShift must not run a JS rAF loop");
const notesBtnBlock = nbJsSrc.slice(nbJsSrc.indexOf('notesBtn?.addEventListener("click"'), nbJsSrc.indexOf("const hideNotebookFromCard"));
assert.ok(
  notesBtnBlock.indexOf("syncNotebookVisibility();") < notesBtnBlock.indexOf("loadNotebook(true);"),
  "notesBtn click must arm visibility/_slideSettleAt before triggering loadNotebook(true)",
);

const jsTargets = testMode === "demo" ? [["docs/demo/app.js", demoAppSrc]] : [["web/app.js", appSrc]];
for (const [label, src] of jsTargets) {
  for (const sym of ["function runNotebookMorph(", "function stopNotebookMorph(", "function stopCollieShiftTransition(", "function startNotebookWAAPI("]) {
    assert.ok(src.includes(sym), label + ": contains " + sym);
  }
  for (const dead of ["--np-cap-y", "_collieShiftRAF"]) {
    assert.ok(!src.includes(dead), label + ": must not contain legacy token " + dead);
  }
}

// ─── 2. Runtime VM Verification (WAAPI Expand/Collapse, Interruption, Ref Fold, Task Fold, Shift Transition, Deferred Load, Reduced Motion, Mobile) ───
async function runSuite(label, src) {
  let nowMs = 2000;
  let reducedMotion = false;
  let rafSeq = 0;
  let rafs = [];
  let timerSeq = 0;
  let timers = [];
  let animLog = [];
  let fetchHandler = async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) });
  const storage = new Map();

  function makeClassList() {
    const set = new Set();
    return {
      add: (...cs) => cs.forEach((c) => c && set.add(c)),
      remove: (...cs) => cs.forEach((c) => set.delete(c)),
      toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
      contains: (c) => set.has(c),
      toString: () => [...set].join(" "),
    };
  }

  function makeEl(id = "", tagName = "DIV") {
    const listeners = new Map(), attrs = new Map(), props = new Map();
    let html = "";
    let htmlSets = 0;
    const activeAnims = [];
    const el = {
      id, tagName, value: "", textContent: "",
      get innerHTML() { return html; },
      set innerHTML(v) { html = String(v ?? ""); htmlSets++; },
      get _htmlSets() { return htmlSets; },
      hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
      className: "", title: "", isConnected: true, offsetParent: {},
      scrollTop: 0, scrollHeight: 400, clientHeight: 400, offsetWidth: 248, offsetHeight: 40,
      dataset: {}, classList: makeClassList(), children: [], selectedOptions: [], options: [],
      _qs: {}, _qsa: {}, _rectFn: null, _anims: activeAnims,
      style: {
        transform: "", opacity: "", transition: "", height: "", maxHeight: "", clipPath: "", width: "",
        setProperty(k, v) { props.set(k, String(v)); },
        getPropertyValue(k) { return props.get(k) || ""; },
        removeProperty(k) { props.delete(k); },
      },
      animate(keyframes, timing = {}) {
        const startMs = nowMs;
        const dur = Number(timing.duration) || 0;
        const anim = {
          el,
          keyframes,
          timing,
          startMs,
          cancelled: false,
          finished: false,
          onfinish: null,
          oncancel: null,
          effect: {
            getComputedTiming() {
              if (anim.cancelled) return { progress: null };
              const p = dur > 0 ? Math.min(1, Math.max(0, (nowMs - startMs) / dur)) : 1;
              return { progress: p };
            },
          },
          cancel() {
            if (anim.cancelled) return;
            anim.cancelled = true;
            const i = activeAnims.indexOf(anim);
            if (i >= 0) activeAnims.splice(i, 1);
            if (typeof anim.oncancel === "function") anim.oncancel();
          },
          finish() {
            if (anim.cancelled || anim.finished) return;
            anim.finished = true;
            if (typeof anim.onfinish === "function") anim.onfinish();
          },
        };
        activeAnims.push(anim);
        animLog.push(anim);
        return anim;
      },
      addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
      removeEventListener(t, fn) {
        const list = listeners.get(t);
        if (!list) return;
        const i = list.indexOf(fn);
        if (i >= 0) list.splice(i, 1);
      },
      dispatch(t, ev = {}) {
        const e = { type: t, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath: () => [el], ...ev };
        for (const fn of [...(listeners.get(t) || [])]) fn(e);
        return e;
      },
      querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
      querySelectorAll(sel) { return el._qsa[sel] || []; },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.get(k) ?? ""; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      closest() { return null; }, contains: (n) => n === el, matches: () => false,
      append() {}, appendChild(c) { el.children.push(c); return c; }, remove() {}, after() {},
      focus() {}, blur() {}, click() {}, scrollTo() {}, scrollIntoView() {},
      showModal() { el.open = true; }, close() { el.open = false; },
      getBoundingClientRect() {
        const base = el._rectFn ? el._rectFn() : { top: 0, left: 0, width: 248, height: 40 };
        let dy = 0;
        for (const a of activeAnims) {
          if (a.cancelled || !Array.isArray(a.keyframes) || a.keyframes.length < 2) continue;
          const t0 = String(a.keyframes[0]?.transform || "");
          const t1 = String(a.keyframes[1]?.transform || "");
          const m0 = t0.match(/translate3d\([^,]+,\s*([-\d.]+)px/);
          const m1 = t1.match(/translate3d\([^,]+,\s*([-\d.]+)px/);
          if (m0 && m1) {
            const p = a.effect.getComputedTiming().progress ?? 0;
            dy += parseFloat(m0[1]) + (parseFloat(m1[1]) - parseFloat(m0[1])) * p;
          }
        }
        return { top: base.top + dy, bottom: base.top + dy + base.height, left: base.left, right: base.left + base.width, width: base.width, height: base.height };
      },
    };
    for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
    Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
    return el;
  }

  const bySel = new Map();
  const getEl = (sel) => {
    if (!bySel.has(sel)) {
      const el = makeEl(sel.startsWith("#") ? sel.slice(1) : sel);
      el.parentElement = makeEl(sel + ":parent");
      bySel.set(sel, el);
    }
    return bySel.get(sel);
  };
  for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"], ["#wd-composer", "#wd-input"]]) {
    const f = getEl(formSel);
    f._qs["textarea"] = getEl(inputSel);
    f._qs[".send"] = makeEl(formSel + " .send");
    f._qs[".files"] = makeEl(formSel + " .files");
    f._qs[".attach"] = makeEl(formSel + " .attach");
    f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
  }
  getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
  getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");
  getEl("#file-view").hidden = true;
  getEl("#thread-drawer").hidden = true;
  getEl("#worker-drawer").hidden = true;
  getEl("#super-search").hidden = true;
  getEl("#collie-menu").hidden = true;

  const colEl = getEl("#v-collie");
  const superThread = getEl("#super-thread");
  const notesPane = getEl("#notes-pane");
  const npInner = makeEl("np-inner");
  notesPane._qs[".np-inner"] = npInner;
  const npMorphShadow = getEl("#np-morph-shadow");
  const npMsTop = makeEl("np-ms-top");
  const npMsMid = makeEl("np-ms-mid");
  const npMsMidBox = makeEl("np-ms-mid-box");
  const npMsBtm = makeEl("np-ms-btm");
  npMorphShadow.hidden = true;
  npMorphShadow._qs[".np-ms-top"] = npMsTop;
  npMorphShadow._qs[".np-ms-mid"] = npMsMid;
  npMorphShadow._qs[".np-ms-mid-box"] = npMsMidBox;
  npMorphShadow._qs[".np-ms-btm"] = npMsBtm;
  notesPane._qs[".np-morph-shadow"] = npMorphShadow;
  const npMorphCap = getEl("#np-morph-cap");
  npMorphCap.hidden = true;
  notesPane._qs[".np-morph-cap"] = npMorphCap;
  const npBody = getEl("#np-body");
  const npRef = getEl("#np-ref");
  const npPlans = getEl("#np-sec-plans");
  const npPlansTree = getEl("#np-plans-tree");
  const npPlansList = getEl("#np-plans-list");
  const npBodyPlans = getEl("#np-body-plans");
  const npFiles = getEl("#np-sec-files");
  const npTimers = getEl("#np-sec-timers");
  const npPinsList = getEl("#np-pins-list");
  const thPopList = getEl("#collie-threads-list");
  const notesBtn = getEl("#open-notes-btn");
  notesPane.classList.add("is-hidden");

  const npPanelThreads = getEl("#np-panel-threads");
  const npPanelPins = getEl("#np-panel-pins");
  npPanelPins.hidden = true;
  // Realistic dynamic geometry simulating CSS grid 0fr/1fr + single-section .is-np-folding hold
  const isCardExpandedLayout = () => notesPane.classList.contains("is-expanded");
  const isPlansBodyShown = () => !npPlans.classList.contains("is-folded") || npPlans.classList.contains("is-np-folding");
  const taskCard = makeEl("task-card-1");
  taskCard.classList.add("th-card");
  taskCard.dataset.npTaskCard = "t1";
  taskCard.dataset.npHasExp = "1";
  const taskExp = makeEl("task-exp-1");
  const taskExpInner = makeEl("task-exp-inner-1");
  taskCard._qs[".np-task-exp"] = taskExp;
  taskCard._qs[".np-task-exp-inner"] = taskExpInner;
  taskCard._qs["[data-np-task-toggle]"] = makeEl("task-toggle-1");
  const taskCard2 = makeEl("task-card-2");
  taskCard2.classList.add("th-card");
  const foldMore = makeEl("fold-more-1");
  foldMore.classList.add("np-fold", "np-fold-more");
  const foldMoreInner = makeEl("fold-more-inner-1");
  foldMoreInner.classList.add("np-fold-inner");
  foldMoreInner.parentElement = foldMore;
  const foldSub = makeEl("fold-sub-1");
  foldSub.classList.add("np-th-sublist");
  foldSub.parentElement = foldMoreInner;
  const extraCard = makeEl("extra-card-3");
  extraCard.classList.add("th-card");
  extraCard.parentElement = foldSub;
  foldSub.children = [extraCard];
  foldMoreInner.children = [foldSub];
  foldMore.children = [foldMoreInner];
  foldMore._qs[".np-th-sublist"] = foldSub;
  taskCard.parentElement = thPopList;
  taskCard2.parentElement = thPopList;
  foldMore.parentElement = thPopList;
  thPopList.children = [taskCard, taskCard2, foldMore];
  thPopList._qs['[data-np-task-card="t1"]'] = taskCard;
  thPopList._qsa["[data-np-task-card]"] = [taskCard];
  const isTask1OpenLayout = () => taskCard.classList.contains("is-open") || taskCard.classList.contains("is-np-folding");

  notesPane._rectFn = () => {
    if (ctx.innerWidth < 1280) return { top: 0, left: 0, width: 390, height: 800 };
    if (notesPane.style.height) return { top: 66, left: 1160, width: 256, height: parseFloat(notesPane.style.height) };
    let h = isCardExpandedLayout() ? 760 : 376;
    if (!isPlansBodyShown()) h -= 90;
    if (!isCardExpandedLayout() && isTask1OpenLayout()) h += 72;
    return { top: 66, left: 1160, width: 256, height: h };
  };
  npBody._rectFn = () => ({ top: 102, left: 1160, width: 256, height: isCardExpandedLayout() ? 720 : 336 });
  taskCard._rectFn = () => ({ top: 120, left: 1173, width: 230, height: isTask1OpenLayout() ? 104 : 32 });
  taskCard2._rectFn = () => ({ top: isTask1OpenLayout() ? 226 : 154, left: 1173, width: 230, height: 32 });
  foldMore._rectFn = () => ({ top: 260, left: 1173, width: 230, height: isCardExpandedLayout() ? 64 : 0 });
  npRef._rectFn = () => {
    let top = isCardExpandedLayout() ? 430 : 210;
    if (!isCardExpandedLayout() && isTask1OpenLayout()) top += 72;
    return { top, left: 1173, width: 230, height: isPlansBodyShown() ? 220 : 130 };
  };
  npPlans._rectFn = () => ({ top: npRef._rectFn().top + 8, left: 1173, width: 230, height: isPlansBodyShown() ? 110 : 20 });
  npFiles._rectFn = () => ({ top: npPlans._rectFn().top + (isPlansBodyShown() ? 116 : 26), left: 1173, width: 230, height: 50 });
  npTimers._rectFn = () => ({ top: npFiles._rectFn().top + 56, left: 1173, width: 230, height: 40 });

  const doc = {
    documentElement: makeEl("html"),
    body: makeEl("body"),
    hidden: false, activeElement: null, hasFocus: () => true,
    createElement: (tag) => makeEl(tag, tag.toUpperCase()),
    createDocumentFragment: () => makeEl("frag"),
    getElementById: (id) => getEl("#" + id),
    querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
    querySelectorAll: () => [],
    addEventListener() {}, removeEventListener() {},
  };

  const ctx = {
    console, Math, Date, JSON, Set, Map, WeakMap, RegExp, Error, TypeError, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean, Intl,
    setTimeout: (fn, ms = 0) => { const id = ++timerSeq; timers.push({ id, fn, at: nowMs + ms, cancelled: false }); return id; },
    clearTimeout: (id) => { const t = timers.find((x) => x.id === id); if (t) t.cancelled = true; },
    setInterval: () => 1, clearInterval() {}, queueMicrotask,
    requestAnimationFrame: (fn) => { const id = ++rafSeq; rafs.push({ id, fn, cancelled: false }); return id; },
    cancelAnimationFrame: (id) => { const r = rafs.find((x) => x.id === id); if (r) r.cancelled = true; },
    document: doc,
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
    history: { state: null, pushState() {}, replaceState() {}, back() {} },
    navigator: { language: "zh-CN", languages: ["zh-CN"], platform: "MacIntel", clipboard: { writeText: async () => {} } },
    isSecureContext: true, innerWidth: 1440, innerHeight: 900,
    visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
    CSS: { escape: (s) => String(s), supports: () => true },
    HTMLDialogElement: { prototype: {} }, HTMLElement: Object, Element: Object, Node: Object,
    Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
    crypto: { randomUUID: () => "nb-anim-uuid" },
    performance: { now: () => nowMs },
    Event: class Event { constructor(t) { this.type = t; } },
    CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
    localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
    matchMedia: (q) => ({
      matches: q.includes("prefers-reduced-motion: reduce") ? reducedMotion
        : (q.includes("min-width: 1px") || q.includes("hover: hover") || q.includes("pointer: fine")) ? ctx.innerWidth >= 1360
        : (q.includes("hover: none") || q.includes("pointer: coarse")) ? ctx.innerWidth <= 760
        : false,
      addEventListener() {},
    }),
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    getSelection: () => ({ isCollapsed: true, toString: () => "" }),
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    fetch: (url, init) => fetchHandler(url, init),
  };
  ctx.window = ctx; ctx.globalThis = ctx;
  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx, { filename: "web/i18n.js" });

  const marker = "  boot();\n})();";
  const hook = [
    "  globalThis.__T = {",
    "    setView: (v) => { view = v; },",
    "    setBooted: (v) => { booted = !!v; },",
    "    setSup: (s) => { sup = normSup(s); pinnedLocal.clear(); },",
    "    setNotebookData: (d) => { notebookData = d; },",
    "    setSidePaneOverlay: (v) => { sidePaneOverlay = v; },",
    "    setSidePanePref: (v) => { sidePanePref = v; },",
    "    syncNotebookVisibility, setNotesExpanded, toggleNotebookRefFold, toggleNotebookTaskExpand, switchNotebookTab, computeCollieShiftPx, stopNotebookMorph,",
    "    syncCollieLeftShift, clearCollieShiftInline, renderNotebookPins, jumpToPinnedMessage, loadNotebook, renderNotebook, isNotebookColdLoading,",
    "    resetColdState: () => { notebookData = null; notebookFetching = false; _nbLoadSettled = false; _nbInitialLoadArmed = false; _nbFetchPromise = null; _lastNotebookRenderKey = ''; _lastNbDateSig = ''; _lastNbTasksKey = ''; _lastNbPlansSig = ''; _lastNbFilesSig = ''; _lastNbTimersSig = ''; _lastNbColdLoading = false; },",
    "    getMorph: () => _npMorph,",
    "    getNotesExpanded: () => notesExpanded,",
    "  };",
    "})();",
  ].join("\n");
  vm.runInContext(src.replace(marker, hook), ctx, { filename: label });
  const T = ctx.__T;

  function stepRAF(dt = 16) {
    nowMs += dt;
    const batch = rafs.splice(0, rafs.length);
    for (const r of batch) if (!r.cancelled) r.fn(nowMs);
  }
  function advanceTimers(dt) {
    nowMs += dt;
    let progressed = true;
    while (progressed) {
      progressed = false;
      for (const t of [...timers]) {
        if (!t.cancelled && t.at <= nowMs) {
          t.cancelled = true;
          progressed = true;
          t.fn();
        }
      }
    }
  }
  async function flushMicrotasks(n = 6) {
    for (let i = 0; i < n; i++) await Promise.resolve();
  }

  T.setBooted(true);
  T.setView("collie");
  T.setNotebookData({
    date: "2026-12-04",
    tasks: [{ id: "t1", title: "Task 1", note: "Note 1", tone: "active" }],
    plans: [{ id: "p1", title: "Goal 1", status: "doing", state: "doing" }],
    artifacts: [{ path: "~/a.md", name: "a.md", title: "Doc A", ext: "md" }],
    timers: [{ id: "tm1", spec: "daily 09:00", text: "Standup", next_run: "2026-12-05T09:00:00Z" }],
  });
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);

  // 2a) computeCollieShiftPx returns exact integer CSS pixel
  const sh = T.computeCollieShiftPx(280, 299);
  assert.equal(sh, Math.round(sh), label + ": computeCollieShiftPx must be integer-snapped");

  // 2b) Wide desktop Expand: WAAPI clipPath + .np-morph-cap + non-flashing reveal (top rows stay opacity:1, ONLY newly revealed folded rows fade 0->1, #np-ref FLIP-glides at opacity:1), ZERO whole-card .is-np-folding, 0 rAFs
  animLog = [];
  const rafsBeforeExpand = rafSeq;
  T.setNotesExpanded(true);
  assert.equal(notesPane.classList.contains("is-expanded"), true);
  assert.equal(rafSeq, rafsBeforeExpand, label + ": WAAPI expand must schedule 0 rAF frames");
  assert.equal(notesPane.classList.contains("is-np-morph"), true, label + ": wide expand activates .is-np-morph during WAAPI animation");
  assert.equal(notesPane.classList.contains("is-np-swap"), true, label + ": wide expand activates .is-np-swap to suppress double opacity transitions");
  assert.equal(notesPane.classList.contains("is-np-flip"), true, label + ": wide expand smoothly FLIP-glides #np-ref with card height");
  assert.equal(notesPane.classList.contains("is-np-folding"), false, label + ": expand does not set .is-np-folding");
  assert.equal(notesPane.style.height, "760.00px", label + ": locks card box height to max(fromH, toH) during clipPath morph");
  assert.equal(notesPane.style.clipPath, "", label + ": WAAPI drives clipPath without inline style writes");
  assert.equal(notesPane.style.getPropertyValue("--np-cap-y"), "", label + ": never writes --np-cap-y");
  assert.equal(npMorphCap.hidden, false, label + ": reveals .np-morph-cap during active height morph");
  assert.equal(npMorphShadow.hidden, false, label + ": reveals 3-slice .np-morph-shadow during active height morph");
  assert.equal(animLog.some((a) => a.el === notesPane && a.keyframes.some((k) => "clipPath" in k)), false, label + ": outer #notes-pane must NEVER receive clipPath so floating shadow is never clipped");
  const expandCardAnim = animLog.find((a) => a.el === npInner);
  const expandMidShadowAnim = animLog.find((a) => a.el === npMsMid);
  const expandBtmShadowAnim = animLog.find((a) => a.el === npMsBtm);
  const expandShadowOpAnim = animLog.find((a) => a.el === npMorphShadow);
  const expandCapAnim = animLog.find((a) => a.el === npMorphCap);
  const expandRow1Anim = animLog.find((a) => a.el === taskCard);
  const expandRow2Anim = animLog.find((a) => a.el === taskCard2);
  const expandTaskInnerAnim = animLog.find((a) => a.el === taskExpInner);
  const expandExtraAnim = animLog.find((a) => a.el === foldMoreInner);
  const expandPlansTreeAnim = animLog.find((a) => a.el === npPlansTree);
  const expandRefAnim = animLog.find((a) => a.el === npRef);
  const eqKF = (actual, expected, msg) => assert.deepEqual(JSON.parse(JSON.stringify(actual)), expected, msg);
  assert.ok(expandCardAnim, label + ": .np-inner starts WAAPI clipPath animation");
  eqKF(expandCardAnim.keyframes, [
    { clipPath: "inset(0px 0px 384.00px 0px round 14px)" },
    { clipPath: "inset(0px 0px 0.00px 0px round 14px)" },
  ], label + ": .np-inner clipPath keyframes use uniform px units");
  assert.equal(expandCardAnim.timing.duration, 290);
  assert.equal(expandCardAnim.timing.easing, "cubic-bezier(0.24, 0.82, 0.30, 1)");
  assert.ok(expandMidShadowAnim && expandBtmShadowAnim && expandShadowOpAnim, label + ": 3-slice shadow shell animates middle scaleY, bottom translate3d, and smooth elevation opacity");
  eqKF(expandMidShadowAnim.keyframes, [
    { transform: "translate3d(0px, 0px, 0px) scaleY(0.40000)" },
    { transform: "translate3d(0px, 0px, 0px) scaleY(1.00000)" },
  ]);
  eqKF(expandBtmShadowAnim.keyframes, [
    { transform: "translate3d(0px, 216.00px, 0px)" },
    { transform: "translate3d(0px, 600.00px, 0px)" },
  ]);
  eqKF(expandShadowOpAnim.keyframes, [{ opacity: 0.76 }, { opacity: 1 }]);
  assert.ok(expandCapAnim, label + ": .np-morph-cap starts synchronized WAAPI translate3d animation");
  eqKF(expandCapAnim.keyframes, [
    { transform: "translate3d(0px, 360.00px, 0px)" },
    { transform: "translate3d(0px, 744.00px, 0px)" },
  ]);
  assert.equal(expandCapAnim.timing.duration, 290);
  assert.equal(expandCapAnim.timing.easing, "cubic-bezier(0.24, 0.82, 0.30, 1)");
  assert.equal(expandRow1Anim, undefined, label + ": already-visible top row 1 must stay opacity:1 with ZERO blank flash on expand");
  assert.equal(expandRow2Anim, undefined, label + ": already-visible top row 2 must stay opacity:1 with ZERO blank flash on expand");
  assert.ok(expandTaskInnerAnim && expandExtraAnim && expandPlansTreeAnim, label + ": ONLY newly revealed folded items fade 0->1 on expand");
  eqKF(expandTaskInnerAnim.keyframes, [{ opacity: 0 }, { opacity: 1 }]);
  eqKF(expandExtraAnim.keyframes, [{ opacity: 0 }, { opacity: 1 }]);
  eqKF(expandPlansTreeAnim.keyframes, [{ opacity: 0 }, { opacity: 1 }]);
  assert.equal(expandTaskInnerAnim.timing.duration, 210);
  assert.equal(expandTaskInnerAnim.timing.delay, 36);
  assert.equal(expandExtraAnim.timing.delay, 48);
  assert.equal(expandPlansTreeAnim.timing.delay, 60);
  assert.equal(expandTaskInnerAnim.timing.easing, "cubic-bezier(0.22, 0.61, 0.36, 1)");
  assert.equal(expandExtraAnim.timing.easing, "cubic-bezier(0.22, 0.61, 0.36, 1)");
  assert.equal(expandTaskInnerAnim.timing.fill, "both");
  assert.equal(expandExtraAnim.timing.fill, "both");
  assert.ok(expandRefAnim, label + ": #np-ref glides smoothly via transform FLIP during expand");
  eqKF(expandRefAnim.keyframes, [
    { transform: "translate3d(0px, -220.00px, 0px)" },
    { transform: "translate3d(0px, 0.00px, 0px)" },
  ], label + ": #np-ref translates smoothly without opacity flash");
  assert.equal(animLog.some((a) => a.el === npRef && a.keyframes.some((k) => "opacity" in k)), false, label + ": #np-ref must NOT flash opacity 0->1 on expand");
  assert.equal(animLog.some((a) => (a.el === taskCard || a.el === taskCard2) && a.keyframes.some((k) => "transform" in k)), false, label + ": whole-card expand must NEVER FLIP-translate top visible rows");
  assert.equal(animLog.some((a) => a.el === superThread || a.el === colEl), false, label + ": morph never touches #super-thread or #v-collie");
  // Finish WAAPI animation -> cleans up immediately
  expandCardAnim.finish();
  assert.equal(T.getMorph(), null, label + ": onfinish clears _npMorph immediately");
  assert.equal(notesPane.classList.contains("is-np-morph"), false, label + ": onfinish restores resting contain/overflow");
  assert.equal(notesPane.classList.contains("is-np-swap"), false, label + ": onfinish clears .is-np-swap");
  assert.equal(notesPane.classList.contains("is-np-flip"), false);
  assert.equal(notesPane.style.height, "");
  assert.equal(notesPane.style.maxHeight, "");
  assert.equal(npMorphCap.hidden, true, label + ": onfinish re-hides .np-morph-cap");
  assert.equal(npMorphShadow.hidden, true, label + ": onfinish re-hides .np-morph-shadow");
  assert.equal(notesPane.classList.contains("is-np-shadow-exp"), false, label + ": onfinish clears .is-np-shadow-exp");
  assert.equal(expandCardAnim.cancelled, true, label + ": onfinish cancels WAAPI handles cleanly");
  assert.equal(expandCapAnim.cancelled, true);
  assert.equal(expandTaskInnerAnim.cancelled, true);
  assert.equal(expandExtraAnim.cancelled, true);
  assert.equal(expandPlansTreeAnim.cancelled, true);
  assert.equal(expandRefAnim.cancelled, true);
  advanceTimers(260);

  // 2b-2) Comprehensive expand fade coverage: direct .th-pop-item preview, >10 folded items,
  //       inactive fold, bottom #np-ref folds with nested .np-fold-more dedupe, top-row stability, and >10 pins
  T.setNotesExpanded(false);
  T.stopNotebookMorph();
  const savedThChildren = thPopList.children;
  const savedFilesQsa = npFiles._qsa[".np-fold > .np-fold-inner"];
  const savedTimersQsa = npTimers._qsa[".np-fold > .np-fold-inner"];

  // Build 12 top-level visible rows: mix of direct .th-pop-item and .th-card wrappers
  const directTopRows = [];
  const directTopPreviews = [];
  for (let idx = 0; idx < 12; idx++) {
    const isDirectPopItem = idx % 2 === 0;
    const row = makeEl("top-row-" + idx, isDirectPopItem ? "BUTTON" : "DIV");
    row.classList.add(isDirectPopItem ? "th-pop-item" : "th-card");
    row.parentElement = thPopList;
    const fold = makeEl("top-fold-" + idx);
    fold.classList.add("np-fold");
    const inner = makeEl("top-preview-inner-" + idx);
    inner.classList.add("np-fold-inner");
    inner.parentElement = fold;
    fold.children = [inner];
    if (isDirectPopItem) {
      fold.parentElement = row;
      row.children = [fold];
      row._qsa[".np-fold > .np-fold-inner"] = [inner];
    } else {
      const pop = makeEl("inner-pop-" + idx, "BUTTON");
      pop.classList.add("th-pop-item");
      pop.parentElement = row;
      fold.parentElement = pop;
      pop.children = [fold];
      row.children = [pop];
      row._qsa[".np-fold > .np-fold-inner"] = [inner];
    }
    directTopRows.push(row);
    directTopPreviews.push(inner);
  }
  const bigFoldMore = makeEl("big-fold-more");
  bigFoldMore.classList.add("np-fold", "np-fold-more");
  bigFoldMore.parentElement = thPopList;
  const bigFoldMoreInner = makeEl("big-fold-more-inner");
  bigFoldMoreInner.classList.add("np-fold-inner");
  bigFoldMoreInner.parentElement = bigFoldMore;
  bigFoldMore.children = [bigFoldMoreInner];

  const inactiveFold = makeEl("inactive-fold");
  inactiveFold.classList.add("np-fold", "np-fold-more", "np-th-inactive-fold");
  inactiveFold.parentElement = thPopList;
  const inactiveFoldInner = makeEl("inactive-fold-inner");
  inactiveFoldInner.classList.add("np-fold-inner");
  inactiveFoldInner.parentElement = inactiveFold;
  inactiveFold.children = [inactiveFoldInner];

  thPopList.children = [...directTopRows, bigFoldMore, inactiveFold];

  // Build #np-sec-files folds: 2 compact sublines + 1 .np-fold-more (plus 1 nested subline inside .np-fold-more that must be skipped)
  const fileSub1Fold = makeEl("file-sub-fold-1"); fileSub1Fold.classList.add("np-fold"); fileSub1Fold.parentElement = npFiles;
  const fileSub1Inner = makeEl("file-sub-inner-1"); fileSub1Inner.classList.add("np-fold-inner"); fileSub1Inner.parentElement = fileSub1Fold;
  const fileSub2Fold = makeEl("file-sub-fold-2"); fileSub2Fold.classList.add("np-fold"); fileSub2Fold.parentElement = npFiles;
  const fileSub2Inner = makeEl("file-sub-inner-2"); fileSub2Inner.classList.add("np-fold-inner"); fileSub2Inner.parentElement = fileSub2Fold;
  const filesMoreLi = makeEl("files-more-li", "LI"); filesMoreLi.classList.add("np-fold", "np-fold-more"); filesMoreLi.parentElement = npFiles;
  const filesMoreInner = makeEl("files-more-inner"); filesMoreInner.classList.add("np-fold-inner"); filesMoreInner.parentElement = filesMoreLi;
  const nestedExtraFileBtn = makeEl("files-extra-btn", "BUTTON"); nestedExtraFileBtn.parentElement = filesMoreInner;
  const nestedExtraSubFold = makeEl("files-extra-sub-fold"); nestedExtraSubFold.classList.add("np-fold"); nestedExtraSubFold.parentElement = nestedExtraFileBtn;
  const nestedExtraSubInner = makeEl("files-extra-sub-inner"); nestedExtraSubInner.classList.add("np-fold-inner"); nestedExtraSubInner.parentElement = nestedExtraSubFold;
  npFiles._qsa[".np-fold > .np-fold-inner"] = [fileSub1Inner, fileSub2Inner, filesMoreInner, nestedExtraSubInner];

  const timersMoreLi = makeEl("timers-more-li", "LI"); timersMoreLi.classList.add("np-fold", "np-fold-more"); timersMoreLi.parentElement = npTimers;
  const timersMoreInner = makeEl("timers-more-inner"); timersMoreInner.classList.add("np-fold-inner"); timersMoreInner.parentElement = timersMoreLi;
  npTimers._qsa[".np-fold > .np-fold-inner"] = [timersMoreInner];

  animLog = [];
  T.setNotesExpanded(true);
  // 1) Every top-level row stays rock-solid at opacity: 1 (zero opacity/transform animation on visible row shells)
  for (const row of directTopRows) {
    assert.equal(animLog.some((a) => a.el === row), false, label + ": top row " + row.id + " must stay opacity:1 with zero flash");
  }
  // 2) ALL 12 top preview inners (both direct .th-pop-item and .th-card) fade 0->1 with pure opacity & capped delay
  for (let idx = 0; idx < directTopPreviews.length; idx++) {
    const pv = directTopPreviews[idx];
    const a = animLog.find((x) => x.el === pv);
    assert.ok(a, label + ": top preview #" + idx + " (" + pv.id + ") must receive WAAPI opacity fade-in");
    eqKF(a.keyframes, [{ opacity: 0 }, { opacity: 1 }]);
    assert.equal(a.timing.duration, 210);
    assert.equal(a.timing.easing, "cubic-bezier(0.22, 0.61, 0.36, 1)");
    assert.equal(a.timing.delay, 36 + Math.min(44, idx * 12));
    assert.ok(a.timing.delay + a.timing.duration <= 290, label + ": fade end stays synced with 290ms card expansion");
  }
  // 3) Items beyond index 10 (.np-fold-more, .np-th-inactive-fold, #np-plans-tree, #np-sec-files, #np-sec-timers) ALL fade without cap drop!
  for (const [desc, el] of [
    ["extra active fold-more inner", bigFoldMoreInner],
    ["inactive history fold inner", inactiveFoldInner],
    ["#np-plans-tree", npPlansTree],
    ["compact file 1 subline", fileSub1Inner],
    ["compact file 2 subline", fileSub2Inner],
    ["extra files fold-more inner", filesMoreInner],
    ["extra timers fold-more inner", timersMoreInner],
  ]) {
    const a = animLog.find((x) => x.el === el);
    assert.ok(a, label + ": >10 items expand must still fade " + desc);
    eqKF(a.keyframes, [{ opacity: 0 }, { opacity: 1 }]);
    assert.equal(a.timing.duration, 210);
    assert.equal(a.timing.delay, 80);
    assert.equal(a.timing.easing, "cubic-bezier(0.22, 0.61, 0.36, 1)");
  }
  // 4) Nested .np-file-sub inside .np-fold-more is NOT double-animated
  assert.equal(
    animLog.some((x) => x.el === nestedExtraSubInner),
    false,
    label + ": nested .np-fold-inner inside .np-fold-more must not double-fade",
  );
  T.stopNotebookMorph();

  // 5) Offscreen #np-ref below compact card bottom before expand fades smoothly 0->1 instead of hard-cutting
  T.setNotesExpanded(false);
  T.stopNotebookMorph();
  const savedNpRefRectFn = npRef._rectFn;
  npRef._rectFn = () => ({ top: isCardExpandedLayout() ? 450 : 460, left: 1173, width: 230, height: 220 });
  animLog = [];
  T.setNotesExpanded(true);
  const offscreenRefFade = animLog.find((a) => a.el === npRef && a.keyframes.some((k) => "opacity" in k));
  assert.ok(offscreenRefFade, label + ": #np-ref hidden below compact fold before expand must gently fade 0->1");
  eqKF(offscreenRefFade.keyframes, [{ opacity: 0 }, { opacity: 1 }]);
  assert.equal(offscreenRefFade.timing.duration, 210);
  assert.equal(offscreenRefFade.timing.easing, "cubic-bezier(0.22, 0.61, 0.36, 1)");
  assert.equal(animLog.some((a) => a.el === npRef && a.keyframes.some((k) => "transform" in k)), false, label + ": offscreen #np-ref does not FLIP-jump from offscreen");
  T.stopNotebookMorph();
  npRef._rectFn = savedNpRefRectFn;

  // 6) Bookmarks (pins) tab expand with >10 newly revealed pins & group headers: zero cap, pre-visible 3 pins stay opacity:1
  T.setNotesExpanded(false);
  T.stopNotebookMorph();
  const savedPinsChildren = npPinsList.children;
  const pinsNowIso = new Date().toISOString();
  const manyPins = Array.from({ length: 15 }, (_, idx) => ({ id: "bm-" + idx, at: pinsNowIso, summary: "Bookmark " + idx }));
  T.setSup({ router: { status: "idle", alive: true }, entries: [], workers: [], pending: [], pinned: manyPins });
  T.switchNotebookTab("pins");
  T.stopNotebookMorph();
  const makePinRow = (id) => {
    const r = makeEl("pin-row-" + id);
    r.classList.add("np-pin-row");
    r.dataset.gotoPin = id;
    return r;
  };
  const compactPinRows = [makePinRow("bm-0"), makePinRow("bm-1"), makePinRow("bm-2")];
  const expandedPinGrp = makeEl("pin-grp-today");
  expandedPinGrp.classList.add("np-pin-grp");
  const expandedPinRows = manyPins.map((p) => makePinRow(p.id));
  npPinsList.children = compactPinRows;
  const origPinsDesc = Object.getOwnPropertyDescriptor(npPinsList, "innerHTML");
  Object.defineProperty(npPinsList, "innerHTML", {
    configurable: true,
    get() { return origPinsDesc.get.call(npPinsList); },
    set(v) {
      origPinsDesc.set.call(npPinsList, v);
      npPinsList.children = notesPane.classList.contains("is-expanded") ? [expandedPinGrp, ...expandedPinRows] : compactPinRows;
    },
  });
  animLog = [];
  T.setNotesExpanded(true);
  for (let idx = 0; idx < 3; idx++) {
    assert.equal(animLog.some((a) => a.el === expandedPinRows[idx]), false, label + ": pre-visible pin #" + idx + " must stay opacity:1");
  }
  assert.ok(animLog.some((a) => a.el === expandedPinGrp && a.keyframes[0].opacity === 0 && a.keyframes[1].opacity === 1), label + ": newly revealed pin group header fades 0->1");
  for (let idx = 3; idx < expandedPinRows.length; idx++) {
    const a = animLog.find((x) => x.el === expandedPinRows[idx]);
    assert.ok(a, label + ": newly revealed pin #" + idx + " (>10 items) must fade 0->1 without cap");
    eqKF(a.keyframes, [{ opacity: 0 }, { opacity: 1 }]);
    assert.equal(a.timing.duration, 210);
    assert.equal(a.timing.easing, "cubic-bezier(0.22, 0.61, 0.36, 1)");
  }
  T.stopNotebookMorph();
  Object.defineProperty(npPinsList, "innerHTML", origPinsDesc);
  npPinsList.children = savedPinsChildren;
  T.setNotesExpanded(false);
  T.stopNotebookMorph();
  T.setSup({ router: { status: "idle", alive: true }, entries: [], workers: [], pending: [], pinned: [] });
  T.switchNotebookTab("threads");
  T.stopNotebookMorph();

  // Restore original harness children/qsa before 2c collapse test
  thPopList.children = savedThChildren;
  if (savedFilesQsa) npFiles._qsa[".np-fold > .np-fold-inner"] = savedFilesQsa;
  else delete npFiles._qsa[".np-fold > .np-fold-inner"];
  if (savedTimersQsa) npTimers._qsa[".np-fold > .np-fold-inner"] = savedTimersQsa;
  else delete npTimers._qsa[".np-fold > .np-fold-inner"];
  // Re-establish clean expanded state for 2c collapse verification
  T.setNotesExpanded(false);
  T.stopNotebookMorph();
  T.setNotesExpanded(true);
  T.stopNotebookMorph();
  advanceTimers(260);

  // 2c) Wide desktop Collapse: ZERO whole-card .is-np-folding, ZERO opacity 0->1 flash anywhere, crisp WAAPI clipPath shrink + cap sync + #np-ref smooth upward glide
  animLog = [];
  const rafsBeforeCollapse = rafSeq;
  T.setNotesExpanded(false);
  assert.equal(notesPane.classList.contains("is-expanded"), false);
  assert.equal(rafSeq, rafsBeforeCollapse, label + ": WAAPI collapse must schedule 0 rAF frames");
  assert.equal(notesPane.classList.contains("is-np-folding"), false, label + ": whole-card collapse must NOT hold .is-np-folding");
  assert.equal(notesPane.classList.contains("is-np-flip"), true, label + ": whole-card collapse smoothly glides #np-ref upward");
  assert.equal(notesPane.classList.contains("is-np-swap"), true, label + ": whole-card collapse keeps .is-np-swap");
  assert.equal(notesPane.classList.contains("is-np-morph"), true);
  assert.equal(npMorphCap.hidden, false);
  assert.equal(npMorphShadow.hidden, false);
  assert.equal(notesPane.classList.contains("is-np-shadow-exp"), true, label + ": collapse retains expanded shadow token for continuous fade down");
  const collapseCardAnim = animLog.find((a) => a.el === npInner);
  const collapseCapAnim = animLog.find((a) => a.el === npMorphCap);
  const collapseRefAnim = animLog.find((a) => a.el === npRef);
  const collapseShadowOpAnim = animLog.find((a) => a.el === npMorphShadow);
  assert.ok(collapseCardAnim && collapseCapAnim && collapseRefAnim && collapseShadowOpAnim, label + ": collapse launches WAAPI on .np-inner, cap, shadow shell, and #np-ref");
  eqKF(collapseCardAnim.keyframes, [
    { clipPath: "inset(0px 0px 0.00px 0px round 14px)" },
    { clipPath: "inset(0px 0px 384.00px 0px round 14px)" },
  ]);
  assert.equal(collapseCardAnim.timing.duration, 255);
  assert.equal(collapseCardAnim.timing.easing, "cubic-bezier(0.28, 0.76, 0.28, 1)");
  eqKF(collapseCapAnim.keyframes, [
    { transform: "translate3d(0px, 744.00px, 0px)" },
    { transform: "translate3d(0px, 360.00px, 0px)" },
  ]);
  eqKF(collapseRefAnim.keyframes, [
    { transform: "translate3d(0px, 220.00px, 0px)" },
    { transform: "translate3d(0px, 0.00px, 0px)" },
  ]);
  eqKF(collapseShadowOpAnim.keyframes, [{ opacity: 1 }, { opacity: 0.76 }]);
  assert.equal(animLog.some((a) => a.el !== npMorphShadow && a.keyframes.some((k) => "opacity" in k)), false, label + ": whole-card collapse must NEVER flash any content element opacity 0->1");
  assert.equal(animLog.some((a) => a.el === taskCard || a.el === taskCard2 || a.el === npPanelThreads), false, label + ": whole-card collapse keeps visible top rows & active panel rock-solid");
  collapseCardAnim.finish();
  assert.equal(notesPane.classList.contains("is-np-swap"), false);
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(notesPane.classList.contains("is-np-shadow-exp"), false);
  assert.equal(npMorphCap.hidden, true);
  assert.equal(npMorphShadow.hidden, true);
  assert.equal(T.getMorph(), null);
  advanceTimers(260);

  // 2c-2) Rapid mid-flight interruption & reversal recalculates live visual start height & never gets stuck
  animLog = [];
  T.setNotesExpanded(true);
  const firstAnims = [...animLog];
  assert.ok(firstAnims.length >= 2);
  nowMs += 145; // halfway through 290ms (progress = 0.5 -> visual height = 376 + 384 * 0.5 = 568px)
  animLog = [];
  T.setNotesExpanded(false);
  for (const a of firstAnims) assert.equal(a.cancelled, true, label + ": mid-flight reversal cancels prior WAAPI handles");
  const revCardAnim = animLog.find((a) => a.el === npInner);
  const revCapAnim = animLog.find((a) => a.el === npMorphCap);
  const revShadowOpAnim = animLog.find((a) => a.el === npMorphShadow);
  assert.ok(revCardAnim && revCapAnim && revShadowOpAnim, label + ": reversal launches smooth collapse from live mid-flight height and shadow opacity");
  assert.equal(notesPane.style.height, "568.00px", label + ": reversal boxH matches live mid-flight height");
  eqKF(revCardAnim.keyframes, [
    { clipPath: "inset(0px 0px 0.00px 0px round 14px)" },
    { clipPath: "inset(0px 0px 192.00px 0px round 14px)" },
  ]);
  eqKF(revCapAnim.keyframes, [
    { transform: "translate3d(0px, 552.00px, 0px)" },
    { transform: "translate3d(0px, 360.00px, 0px)" },
  ]);
  assert.ok(Math.abs(revShadowOpAnim.keyframes[0].opacity - 0.88) < 0.01 && revShadowOpAnim.keyframes[1].opacity === 0.76, label + ": reversal continues shadow opacity seamlessly from mid-flight value");
  // Safety timeout cleans up even if onfinish doesn't fire
  advanceTimers(420);
  assert.equal(T.getMorph(), null, label + ": safety timer prevents stuck intermediate morph state");
  assert.equal(notesPane.classList.contains("is-np-swap"), false);
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(npMorphCap.hidden, true);
  assert.equal(npMorphShadow.hidden, true);

  // 2d) Lower section fold/unfold & task expand/collapse: WAAPI clipPath on .np-inner + synced shadow + FLIP + .is-np-folding, 0 rAFs, pure-opacity reveal
  animLog = [];
  const rafsBeforeFold = rafSeq;
  T.toggleNotebookRefFold("plans");
  assert.equal(npPlans.classList.contains("is-folded"), true);
  assert.equal(npPlans.classList.contains("is-np-folding"), true, label + ": ref fold holds .is-np-folding while shrinking");
  assert.equal(rafSeq, rafsBeforeFold, label + ": ref fold must schedule 0 rAF frames");
  assert.ok(animLog.some((a) => a.el === npInner && a.keyframes[1].clipPath === "inset(0px 0px 90.00px 0px round 14px)"), label + ": ref fold smoothly shrinks card height via .np-inner clipPath");
  assert.equal(animLog.some((a) => a.el === npMorphShadow), false, label + ": ref fold within same expand tier keeps shadow opacity steady at 1");
  assert.ok(animLog.some((a) => a.el === npFiles && a.keyframes[1].transform === "translate3d(0px, -90.00px, 0px)"), label + ": ref fold FLIPs #np-sec-files upward");
  assert.ok(animLog.some((a) => a.el === npBodyPlans && a.keyframes[0].opacity === 1 && a.keyframes[1].opacity === 0), label + ": ref fold fades out #np-body-plans");
  animLog.find((a) => a.el === npInner).finish();
  assert.equal(npPlans.classList.contains("is-np-folding"), false);

  animLog = [];
  T.toggleNotebookRefFold("plans");
  assert.equal(npPlans.classList.contains("is-folded"), false);
  assert.equal(rafSeq, rafsBeforeFold, label + ": ref unfold must schedule 0 rAF frames");
  assert.ok(animLog.some((a) => a.el === npInner && a.keyframes[0].clipPath === "inset(0px 0px 90.00px 0px round 14px)"), label + ": ref unfold smoothly expands card height via .np-inner clipPath");
  assert.ok(animLog.some((a) => a.el === npFiles && a.keyframes[0].transform === "translate3d(0px, -90.00px, 0px)"), label + ": ref unfold FLIPs #np-sec-files downward");
  assert.equal(npBodyPlans.classList.contains("is-np-reveal"), true, label + ": ref unfold uses pure-opacity is-np-reveal");
  assert.equal(npBodyPlans.classList.contains("is-gm-item-in"), false, label + ": ref unfold must not use vertical-slide is-gm-item-in");
  animLog.find((a) => a.el === npInner).finish();
  advanceTimers(260);

  // Task card expand/collapse
  animLog = [];
  const rafsBeforeTask = rafSeq;
  T.toggleNotebookTaskExpand("t1");
  assert.equal(taskCard.classList.contains("is-open"), true);
  assert.equal(taskCard.classList.contains("is-np-target"), true, label + ": toggling card marks .is-np-target (z-index:0)");
  assert.equal(rafSeq, rafsBeforeTask, label + ": task expand schedules 0 rAFs");
  assert.ok(animLog.some((a) => a.el === npInner), label + ": task expand animates .np-inner clipPath");
  assert.ok(animLog.some((a) => a.el === taskCard2 && a.keyframes[0].transform === "translate3d(0px, -72.00px, 0px)"), label + ": task expand FLIPs sibling card strictly below target downward");
  assert.equal(animLog.some((a) => a.el === taskCard), false, label + ": task expand never FLIPs the target card itself");
  assert.equal(taskExpInner.classList.contains("is-np-reveal"), true);
  animLog.find((a) => a.el === npInner).finish();
  assert.equal(taskCard.classList.contains("is-np-target"), false);
  animLog = [];
  T.toggleNotebookTaskExpand("t1");
  assert.equal(taskCard.classList.contains("is-open"), false);
  assert.equal(taskCard.classList.contains("is-np-folding"), true, label + ": task collapse holds .is-np-folding during shrink");
  assert.equal(taskCard.classList.contains("is-np-target"), true);
  assert.ok(animLog.some((a) => a.el === taskCard2 && a.keyframes[1].transform === "translate3d(0px, -72.00px, 0px)"), label + ": task collapse FLIPs sibling card upward");
  assert.ok(animLog.some((a) => a.el === taskExpInner && a.keyframes[0].opacity === 1 && a.keyframes[1].opacity === 0 && a.timing.duration === 140 && a.timing.easing === "cubic-bezier(0.32, 0.72, 0.36, 1)"), label + ": task collapse fades inner out softly (140ms)");
  animLog.find((a) => a.el === npInner).finish();
  assert.equal(taskCard.classList.contains("is-np-folding"), false);
  assert.equal(taskCard.classList.contains("is-np-target"), false);
  advanceTimers(260);

  // 2e) Tab switch & Bookmarks cache optimization (no rebuild on pin selection change or empty-state toggle)
  const rafsBeforeTab = rafSeq;
  npBody.scrollTop = 44;
  T.switchNotebookTab("pins");
  assert.equal(rafSeq, rafsBeforeTab, label + ": tab switch must schedule 0 rAF frames");
  assert.equal(npBody.scrollTop, 0, label + ": tab switch resets scrollTop");
  T.stopNotebookMorph();
  const emptySetsBefore = npPinsList._htmlSets;
  T.setNotesExpanded(true);
  T.stopNotebookMorph();
  T.setNotesExpanded(false);
  T.stopNotebookMorph();
  assert.equal(npPinsList._htmlSets, emptySetsBefore, label + ": empty bookmarks list skips innerHTML rebuild on expand/collapse");

  const nowIso = new Date().toISOString();
  T.setSup({ router: { status: "idle", alive: true }, entries: [], workers: [], pending: [], pinned: [{ id: "p1", at: nowIso, summary: "Pin 1" }, { id: "p2", at: nowIso, summary: "Pin 2" }] });
  T.renderNotebookPins();
  const setsWithPins = npPinsList._htmlSets;
  T.jumpToPinnedMessage("p2");
  T.renderNotebookPins();
  assert.equal(npPinsList._htmlSets, setsWithPins, label + ": changing active bookmark syncs .is-cur without rebuilding innerHTML");

  // 2f) syncCollieLeftShift: pure CSS compositor transition (0 rAFs, 0 inline transforms, clean mid-flight reversal & transitionend settle)
  const rafsBeforeShift = rafSeq;
  T.syncCollieLeftShift("none", { immediate: true });
  assert.equal(colEl.classList.contains("is-notes-shifting"), false);
  T.syncCollieLeftShift("notes");
  assert.equal(rafSeq, rafsBeforeShift, label + ": syncCollieLeftShift must schedule 0 rAF frames");
  assert.equal(colEl.classList.contains("is-collie-gliding"), true);
  assert.equal(colEl.classList.contains("is-notes-shifting"), true);
  assert.equal(getEl("#super-thread").style.transform, "", label + ": syncCollieLeftShift must not write inline JS transform");
  assert.equal(getEl("#super-composer").style.transform, "", label + ": syncCollieLeftShift must not write inline JS transform on composer");
  advanceTimers(80);
  T.syncCollieLeftShift("none");
  assert.equal(colEl.classList.contains("is-notes-shifting"), true, label + ": mid-flight reversal keeps .is-notes-shifting active");
  getEl("#super-composer").dispatch("transitionend", { propertyName: "transform" });
  assert.equal(colEl.classList.contains("is-collie-gliding"), false, label + ": transitionend clears .is-collie-gliding");
  assert.equal(colEl.classList.contains("is-notes-shifting"), false, label + ": transitionend clears .is-notes-shifting");

  // 2g) Opening via #open-notes-btn defers loadNotebook(true) DOM refresh until after _slideSettleAt
  T.setSidePanePref("none");
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);
  let resolveNbFetch = null;
  fetchHandler = (url) => {
    if (String(url).includes("/api/super/notebook")) {
      return new Promise((res) => { resolveNbFetch = res; });
    }
    return Promise.resolve({ ok: true, status: 200, json: async () => ({ ok: true }) });
  };
  T.switchNotebookTab("threads");
  T.setSidePanePref("none");
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);
  notesBtn.dispatch("click");
  assert.equal(notesPane._slideSettleAt > nowMs, true, label + ": opening notebook arms _slideSettleAt");
  const plansSetsMidOpen = npPlansList._htmlSets;
  const threadsSetsMidOpen = getEl("#collie-threads-list")._htmlSets;
  nowMs += 50;
  assert.equal(typeof resolveNbFetch, "function", label + ": open click triggers /api/super/notebook fetch");
  resolveNbFetch({
    ok: true,
    status: 200,
    json: async () => ({
      date: "2026-12-09",
      tasks: [{ id: "t2", title: "Fresh Task", note: "Updated", tone: "active" }],
      plans: [{ id: "p2", title: "Fresh Goal", status: "doing", state: "doing" }],
      pinned_topics: ["Topic Alpha"],
      artifacts: [],
      timers: [],
    }),
  });
  await flushMicrotasks();
  assert.equal(npPlansList._htmlSets, plansSetsMidOpen, label + ": mid-slide loadNotebook must defer #np-plans-list DOM refresh until _slideSettleAt");
  assert.equal(getEl("#collie-threads-list")._htmlSets, threadsSetsMidOpen, label + ": mid-slide loadNotebook must defer pinned_topics thread-list DOM rebuild until _slideSettleAt");
  advanceTimers(320);
  assert.equal(npPlansList.innerHTML.includes("Fresh Goal"), true, label + ": deferred loadNotebook renders fresh notebook data once opening slide settles");

  // 2g-2) Identical loadNotebook response after open MUST trigger 0 DOM rebuilds across every section (strict 0 jump / 0 flicker)
  const samePayload = {
    date: "2026-12-09",
    tasks: [{ id: "t2", title: "Fresh Task", note: "Updated", tone: "active" }],
    plans: [{ id: "p2", title: "Fresh Goal", status: "doing", state: "doing" }],
    pinned_topics: ["Topic Alpha"],
    artifacts: [],
    timers: [],
  };
  const npFilesList = getEl("#np-files-list");
  const npTimersList = getEl("#np-timers-list");
  const npPlansGroups = getEl("#np-plans-groups");
  const countsBeforeSame = {
    threads: thPopList._htmlSets,
    plans: npPlansList._htmlSets,
    groups: npPlansGroups._htmlSets,
    files: npFilesList._htmlSets,
    timers: npTimersList._htmlSets,
    pins: npPinsList._htmlSets,
  };
  animLog = [];
  fetchHandler = (url) => {
    if (String(url).includes("/api/super/notebook")) {
      return Promise.resolve({ ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(samePayload)) });
    }
    return Promise.resolve({ ok: true, status: 200, json: async () => ({ ok: true }) });
  };
  await T.loadNotebook(true);
  await flushMicrotasks();
  advanceTimers(450);
  assert.equal(thPopList._htmlSets, countsBeforeSame.threads, label + ": identical loadNotebook must NOT rebuild #collie-threads-list");
  assert.equal(npPlansList._htmlSets, countsBeforeSame.plans, label + ": identical loadNotebook must NOT rebuild #np-plans-list");
  assert.equal(npPlansGroups._htmlSets, countsBeforeSame.groups, label + ": identical loadNotebook must NOT rebuild #np-plans-groups");
  assert.equal(npFilesList._htmlSets, countsBeforeSame.files, label + ": identical loadNotebook must NOT rebuild #np-files-list");
  assert.equal(npTimersList._htmlSets, countsBeforeSame.timers, label + ": identical loadNotebook must NOT rebuild #np-timers-list");
  assert.equal(npPinsList._htmlSets, countsBeforeSame.pins, label + ": identical loadNotebook must NOT rebuild #np-pins-list");
  assert.equal(animLog.length, 0, label + ": identical loadNotebook must schedule 0 WAAPI animations");

  // 2g-3) Partial section update: changing ONLY artifacts updates ONLY #np-files-list (0 rebuilds on plans/timers/threads)
  const countsBeforePartial = {
    threads: thPopList._htmlSets,
    plans: npPlansList._htmlSets,
    groups: npPlansGroups._htmlSets,
    files: npFilesList._htmlSets,
    timers: npTimersList._htmlSets,
  };
  const partialPayload = {
    ...samePayload,
    artifacts: [{ path: "~/report.md", name: "report.md", title: "Weekly Report", ext: "md", at: "2026-12-09T10:00:00Z" }],
  };
  fetchHandler = (url) => {
    if (String(url).includes("/api/super/notebook")) {
      return Promise.resolve({ ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(partialPayload)) });
    }
    return Promise.resolve({ ok: true, status: 200, json: async () => ({ ok: true }) });
  };
  animLog = [];
  await T.loadNotebook(true);
  await flushMicrotasks();
  assert.equal(npFilesList._htmlSets, countsBeforePartial.files + 1, label + ": changed artifacts updates #np-files-list once");
  assert.equal(npFilesList.innerHTML.includes("Weekly Report"), true, label + ": #np-files-list shows newly arrived artifact");
  assert.equal(npPlansList._htmlSets, countsBeforePartial.plans, label + ": unchanged plans section skipped during partial update");
  assert.equal(npPlansGroups._htmlSets, countsBeforePartial.groups, label + ": unchanged plans groups skipped during partial update");
  assert.equal(npTimersList._htmlSets, countsBeforePartial.timers, label + ": unchanged timers section skipped during partial update");
  assert.equal(thPopList._htmlSets, countsBeforePartial.threads, label + ": unchanged threads section skipped during partial update");
  assert.equal(npFilesList.classList.contains("is-gm-swap"), false, label + ": silent live update updates in-place with zero opacity 0.5 is-gm-swap flash");
  assert.equal(animLog.length, 0, label + ": silent live update never triggers unsolicited whole-card WAAPI morph");
  advanceTimers(450);

  // 2g-4) Cold open (notebookData === null): NEVER flashes fake empty copy while fetching; reveals cleanly with pure opacity once loaded
  T.setSidePanePref("none");
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);
  T.resetColdState();
  let resolveColdFetch = null;
  let coldFetchCount = 0;
  fetchHandler = (url) => {
    if (String(url).includes("/api/super/notebook")) {
      coldFetchCount++;
      return new Promise((res) => { resolveColdFetch = res; });
    }
    return Promise.resolve({ ok: true, status: 200, json: async () => ({ ok: true }) });
  };
  notesBtn.dispatch("click");
  assert.equal(coldFetchCount, 1, label + ": cold open starts single /api/super/notebook request");
  assert.equal(T.isNotebookColdLoading(), true, label + ": cold open marks notebook as cold-loading while request is in flight");
  assert.equal(notesPane.classList.contains("is-np-loading"), true, label + ": cold open sets .is-np-loading on #notes-pane");
  assert.equal(npRef.getAttribute("aria-busy"), "true", label + ": cold open sets aria-busy=true on #np-ref");
  assert.equal(npPlans.hidden, true, label + ": cold open keeps #np-sec-plans hidden instead of flashing empty goals");
  assert.equal(npFilesList.innerHTML.includes("今日暂无新产物"), false, label + ": cold open must NEVER flash 今日暂无新产物");
  assert.equal(npTimersList.innerHTML.includes("暂无待跑定时"), false, label + ": cold open must NEVER flash 暂无待跑定时");
  assert.equal(npFilesList.innerHTML.includes("np-skel-bar"), true, label + ": cold open renders quiet skeleton placeholder for files");
  assert.equal(npTimersList.innerHTML.includes("np-skel-bar"), true, label + ": cold open renders quiet skeleton placeholder for timers");
  // Duplicate loadNotebook(false) while cold fetch is in flight is deduplicated
  T.loadNotebook(false);
  assert.equal(coldFetchCount, 1, label + ": concurrent loadNotebook(false) deduplicates in-flight fetch");
  // Resolve delayed cold fetch after opening slide has already settled -> smooth pure-opacity reveal
  advanceTimers(420);
  resolveColdFetch({
    ok: true,
    status: 200,
    json: async () => ({
      date: "2026-12-09",
      tasks: [{ id: "t-cold", title: "Cold Loaded Task", note: "Ready", tone: "active" }],
      plans: [{ id: "p-cold", title: "Cold Loaded Goal", status: "doing", state: "doing" }],
      pinned_topics: [],
      artifacts: [{ path: "~/cold.md", name: "cold.md", title: "Cold File", ext: "md" }],
      timers: [{ id: "tm-cold", spec: "daily 09:00", text: "Cold Timer", next_run: "2026-12-10T09:00:00Z" }],
    }),
  });
  await flushMicrotasks();
  assert.equal(T.isNotebookColdLoading(), false, label + ": resolving cold fetch clears cold-loading state");
  assert.equal(notesPane.classList.contains("is-np-loading"), false, label + ": resolving cold fetch removes .is-np-loading");
  assert.equal(npRef.getAttribute("aria-busy"), "false", label + ": resolving cold fetch sets aria-busy=false");
  assert.equal(npPlans.hidden, false, label + ": resolving cold fetch shows #np-sec-plans");
  assert.equal(npPlansList.innerHTML.includes("Cold Loaded Goal"), true, label + ": cold fetch populates goals");
  assert.equal(npFilesList.innerHTML.includes("Cold File"), true, label + ": cold fetch populates files");
  assert.equal(npTimersList.innerHTML.includes("Cold Timer"), true, label + ": cold fetch populates timers");
  assert.equal(npFilesList.classList.contains("is-np-reveal"), true, label + ": cold-load resolution uses pure-opacity is-np-reveal");
  assert.equal(npTimersList.classList.contains("is-np-reveal"), true, label + ": cold-load resolution reveals timers with pure-opacity is-np-reveal");
  advanceTimers(450);

  // 2g-5) Background idle pre-load while closed -> opening click performs 0 synchronous innerHTML writes
  T.setSidePanePref("none");
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);
  T.resetColdState();
  const warmPayload = {
    date: "2026-12-09",
    tasks: [{ id: "t-warm", title: "Warmed Task", note: "Ready", tone: "active" }],
    plans: [{ id: "p-warm", title: "Warmed Goal", status: "doing", state: "doing" }],
    pinned_topics: [],
    artifacts: [{ path: "~/warm.md", name: "warm.md", title: "Warmed File", ext: "md" }],
    timers: [{ id: "tm-warm", spec: "daily 09:00", text: "Warmed Timer", next_run: "2026-12-10T09:00:00Z" }],
  };
  fetchHandler = (url) => {
    if (String(url).includes("/api/super/notebook")) {
      return Promise.resolve({ ok: true, status: 200, json: async () => JSON.parse(JSON.stringify(warmPayload)) });
    }
    return Promise.resolve({ ok: true, status: 200, json: async () => ({ ok: true }) });
  };
  await T.loadNotebook(false);
  await flushMicrotasks();
  advanceTimers(200); // fires idle pre-render while notebook is closed
  const countsAfterWarm = {
    threads: thPopList._htmlSets,
    plans: npPlansList._htmlSets,
    files: npFilesList._htmlSets,
    timers: npTimersList._htmlSets,
    pins: npPinsList._htmlSets,
  };
  notesBtn.dispatch("click");
  assert.equal(thPopList._htmlSets, countsAfterWarm.threads, label + ": opening pre-warmed notebook performs 0 #collie-threads-list innerHTML writes on click frame");
  assert.equal(npPlansList._htmlSets, countsAfterWarm.plans, label + ": opening pre-warmed notebook performs 0 #np-plans-list innerHTML writes on click frame");
  assert.equal(npFilesList._htmlSets, countsAfterWarm.files, label + ": opening pre-warmed notebook performs 0 #np-files-list innerHTML writes on click frame");
  assert.equal(npTimersList._htmlSets, countsAfterWarm.timers, label + ": opening pre-warmed notebook performs 0 #np-timers-list innerHTML writes on click frame");
  assert.equal(npPinsList._htmlSets, countsAfterWarm.pins, label + ": opening pre-warmed notebook performs 0 #np-pins-list innerHTML writes on click frame");
  await flushMicrotasks();
  advanceTimers(450);
  assert.equal(thPopList._htmlSets, countsAfterWarm.threads, label + ": post-open identical fetch still causes 0 #collie-threads-list rebuilds");
  assert.equal(npPlansList._htmlSets, countsAfterWarm.plans, label + ": post-open identical fetch still causes 0 #np-plans-list rebuilds");
  assert.equal(npFilesList._htmlSets, countsAfterWarm.files, label + ": post-open identical fetch still causes 0 #np-files-list rebuilds");
  assert.equal(npTimersList._htmlSets, countsAfterWarm.timers, label + ": post-open identical fetch still causes 0 #np-timers-list rebuilds");

  // 2g-6) Cold fetch failure exits skeleton gracefully to empty state instead of hanging
  T.setSidePanePref("none");
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);
  T.resetColdState();
  fetchHandler = (url) => {
    if (String(url).includes("/api/super/notebook")) return Promise.reject(new Error("offline"));
    return Promise.resolve({ ok: true, status: 200, json: async () => ({ ok: true }) });
  };
  notesBtn.dispatch("click");
  await flushMicrotasks();
  advanceTimers(420);
  assert.equal(T.isNotebookColdLoading(), false, label + ": failed cold fetch exits cold-loading state");
  assert.equal(notesPane.classList.contains("is-np-loading"), false, label + ": failed cold fetch clears .is-np-loading");
  assert.equal(npFilesList.innerHTML.includes("今日暂无新产物"), true, label + ": failed cold fetch gracefully falls back to empty state");
  fetchHandler = async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) });

  // 2h) Reduced motion & #v-collie.no-notes-anim: skips WAAPI, reveal classes, and CSS shift transition cleanly
  animLog = [];
  reducedMotion = true;
  T.setNotesExpanded(true);
  assert.equal(notesPane.classList.contains("is-expanded"), true);
  assert.equal(animLog.length, 0, label + ": reduced motion must schedule 0 WAAPI animations");
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(npPlansTree.classList.contains("is-np-reveal"), false, label + ": reduced motion must skip is-np-reveal");
  T.setNotesExpanded(false);
  T.syncCollieLeftShift("none");
  assert.equal(colEl.classList.contains("is-notes-shifting"), false, label + ": reduced motion must skip .is-notes-shifting");
  reducedMotion = false;

  animLog = [];
  colEl.classList.add("no-notes-anim");
  T.setNotesExpanded(true);
  assert.equal(animLog.length, 0, label + ": #v-collie.no-notes-anim must skip WAAPI morph");
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  T.setNotesExpanded(false);
  colEl.classList.remove("no-notes-anim");

  // 2i) Mobile (390px) drawer opens expanded, never activates card clipPath/.is-np-morph/.np-morph-cap, schedules 0 rAFs
  ctx.innerWidth = 390;
  T.setSidePaneOverlay("threads");
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);
  assert.equal(notesPane.classList.contains("is-expanded"), true, label + ": mobile drawer defaults to expanded");
  assert.equal(T.getNotesExpanded(), false, label + ": mobile drawer does not mutate desktop notesExpanded pref");
  animLog = [];
  const rafsBeforeMobile = rafSeq;
  T.switchNotebookTab("pins");
  T.toggleNotebookRefFold("plans");
  T.toggleNotebookRefFold("plans");
  T.stopNotebookMorph();
  assert.equal(rafSeq, rafsBeforeMobile, label + ": mobile tab switch & ref fold must schedule 0 rAF frames");
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(npMorphCap.hidden, true);
  assert.equal(npMorphShadow.hidden, true);
  assert.equal(animLog.some((a) => a.el === notesPane || a.el === npInner || a.el === npMorphCap || a.el === npMorphShadow), false, label + ": mobile drawer never animates card clipPath, shadow shell, or .np-morph-cap");
  // Returning to wide desktop restores desktop compact pref cleanly
  ctx.innerWidth = 1440;
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);
  assert.equal(notesPane.classList.contains("is-expanded"), false, label + ": resizing back to wide desktop restores compact pref");
  assert.equal(T.getMorph(), null, label + ": no morph residue after resizing back to desktop");
}

(async () => {
  for (const [label, src] of jsTargets) {
    await runSuite(label, src);
  }
  console.log("OK_NOTEBOOK_EXPAND_ANIM");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	}

	t.Run("web", func(t *testing.T) {
		out, err := runNodeScript(t, buildScript(false), rootDir)
		if err != nil {
			t.Fatalf("notebook expand anim web test failed: %v\n%s", err, strings.TrimSpace(string(out)))
		}
		if !strings.Contains(string(out), "OK_NOTEBOOK_EXPAND_ANIM") {
			t.Fatalf("unexpected output: %s", string(out))
		}
	})
	t.Run("docs_demo_sync", func(t *testing.T) {
		out, err := runNodeScript(t, buildScript(true), rootDir)
		if err != nil {
			t.Fatalf("notebook expand anim docs/demo test failed: %v\n%s", err, strings.TrimSpace(string(out)))
		}
		if !strings.Contains(string(out), "OK_NOTEBOOK_EXPAND_ANIM") {
			t.Fatalf("unexpected output: %s", string(out))
		}
	})
}
