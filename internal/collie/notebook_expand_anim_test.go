package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestWebNotebookExpandAnimContracts verifies the smooth pure-GPU notebook
// expand/collapse/fold/tab-switch morph system across web/ and docs/demo/:
//   - Soft deceleration curves (--np-ease / --np-ease-close), zero max-height
//     or grid-template-rows layout-reflow transitions
//   - Desktop card-height clip-path morph with box-sizing: border-box 1px
//     rounded bottom cap (::after) and opaque curtain masking (zero overlap)
//   - Collapse .is-np-folding hold so collapsing items fade out smoothly while
//     lower sections & card bottom glide up in lockstep
//   - Seamless mid-flight expand <-> collapse reversal, hide/resize abort,
//     integer-snapped main-chat left shift, mobile sheet FLIP without height
//     pinning, and strict prefers-reduced-motion: reduce compliance
func TestWebNotebookExpandAnimContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	rootDir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const rootDir = process.argv[1];
const bundle = require(path.resolve(rootDir, "scripts/web-bundle.cjs"));
const cssSrc = bundle.readWebAppCSS(rootDir);
const demoCssSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.css"), "utf8");
const appSrc = bundle.readWebAppJS(rootDir);
const demoAppSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.js"), "utf8");
const i18nSrc = fs.readFileSync(path.join(rootDir, "web", "i18n.js"), "utf8");
const nbCssSrc = fs.readFileSync(path.join(rootDir, "web", "css", "05-notebook-sidecard.css"), "utf8");

// ─── 1. Static CSS / JS / docs/demo Parity Contracts ───
assert.ok(!/transition:[^;]*max-height/.test(nbCssSrc), "05-notebook-sidecard.css must keep zero max-height transitions");
assert.ok(!/transition:[^;]*grid-template-rows/.test(nbCssSrc), "05-notebook-sidecard.css must keep zero grid-template-rows transitions");
assert.ok(demoCssSrc.startsWith(cssSrc), "docs/demo/app.css must stay strictly synced with web/app.css");

for (const [label, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(src.includes("--np-ease: cubic-bezier(.24, .82, .30, 1);"), label + ": defines soft deceleration --np-ease");
  assert.ok(src.includes("--np-ease-close: cubic-bezier(.28, .76, .28, 1);"), label + ": defines weighted close --np-ease-close");
  assert.ok(src.includes(".notepane.is-np-morph {"), label + ": defines desktop GPU card-morph class");
  assert.ok(
    /\.notepane\.is-np-morph\s*\{[^}]*contain:\s*layout style;[^}]*overflow:\s*visible;/m.test(src),
    label + ": .notepane.is-np-morph drops paint clip while clip-path bounds the card",
  );
  assert.ok(
    /\.notepane\.is-np-morph::after\s*\{[^}]*box-sizing:\s*border-box;[^}]*border-radius:\s*0 0 14px 14px;[^}]*translate3d\(0,\s*var\(--np-cap-y,\s*0px\),\s*0\);/m.test(src),
    label + ": ::after bottom rounded 1px cap uses border-box sizing synced to --np-cap-y",
  );
  assert.ok(src.includes(".notepane.is-np-folding .np-sec-primary .np-fold"), label + ": supports collapse fold hold");
  assert.ok(src.includes(".notepane.is-np-folding .np-ref-sec:not(.is-folded) .np-fold"), label + ": supports lower reference collapse fold hold");
  assert.ok(src.includes(".np-th-sec-inactive.is-np-folding .np-th-inactive-body"), label + ": supports history threads collapse fold hold");
  assert.ok(src.includes(".np-th-inactive-body-inner > .np-th-sublist { padding-top: 3px; }"), label + ": moves history sublist top padding to inner sublist to avoid collapse jump");
  assert.ok(src.includes("@keyframes np-reveal"), label + ": defines pure-GPU np-reveal entrance");
  assert.ok(src.includes(".np-more-pill:not([hidden])") && src.includes("@starting-style"), label + ": uses @starting-style soft entrance on reappearing +N pill");
  assert.ok(src.includes(".is-np-reveal") && src.includes(".np-th-chev, .np-th-inactive-body-inner { transition: none; }"), label + ": disables motion under prefers-reduced-motion: reduce");
}

for (const [label, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  for (const sym of ["function runNotebookMorph(", "function stopNotebookMorph(", "function easeOutNote(", "function easeOutNoteClose("]) {
    assert.ok(src.includes(sym), label + ": contains " + sym);
  }
}

// ─── 2. Runtime VM Verification (Desktop, Mid-Flight Reversal, Reduced Motion, Mobile) ───
function runSuite(label, src) {
  let nowMs = 2000;
  let reducedMotion = false;
  let rafSeq = 0;
  let rafs = [];
  let timerSeq = 0;
  let timers = [];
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
    const el = {
      id, tagName, value: "", textContent: "", innerHTML: "",
      hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
      className: "", title: "", isConnected: true, offsetParent: {},
      scrollTop: 0, scrollHeight: 400, clientHeight: 400, offsetWidth: 248, offsetHeight: 40,
      dataset: {}, classList: makeClassList(), children: [], selectedOptions: [], options: [],
      _qs: {}, _qsa: {},
      _rectFn: null,
      style: {
        transform: "", opacity: "", transition: "", height: "", maxHeight: "", clipPath: "", width: "",
        setProperty(k, v) { props.set(k, String(v)); },
        getPropertyValue(k) { return props.get(k) || ""; },
        removeProperty(k) { props.delete(k); },
      },
      addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
      removeEventListener() {},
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
        let dy = 0, dx = 0;
        const m = String(el.style.transform || "").match(/translate3d\(([-\d.]+)px,\s*([-\d.]+)px/);
        if (m) { dx = parseFloat(m[1]) || 0; dy = parseFloat(m[2]) || 0; }
        return {
          top: base.top + dy,
          bottom: base.top + dy + base.height,
          left: base.left + dx,
          right: base.left + dx + base.width,
          width: base.width,
          height: base.height,
        };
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

  const notesPane = getEl("#notes-pane");
  const npRef = getEl("#np-ref");
  const npPlans = getEl("#np-sec-plans");
  const npFiles = getEl("#np-sec-files");
  const npTimers = getEl("#np-sec-timers");
  notesPane.classList.add("is-hidden");

  // Dynamic geometry simulating real CSS layout for compact vs expanded vs held collapse vs ref fold
  const isExpandedLayout = () => notesPane.classList.contains("is-expanded") || notesPane.classList.contains("is-np-folding");
  const isPlansFolded = () => npPlans.classList.contains("is-folded");
  const tabDelta = () => (notesPane.getAttribute("data-side-mode") === "pins" ? 50 : 0);
  notesPane._rectFn = () => {
    if (ctx.innerWidth <= 760) return { top: 68, left: 0, width: 390, height: 776 };
    const baseH = 400 + (isExpandedLayout() ? 80 : 0) + tabDelta() - (isPlansFolded() ? 56 : 0);
    return { top: 66, left: 1168, width: 248, height: baseH };
  };
  npRef._rectFn = () => {
    const top = 250 + (isExpandedLayout() ? 80 : 0) + tabDelta();
    return { top, left: 1181, width: 222, height: 140 };
  };
  npPlans._rectFn = () => ({ top: npRef._rectFn().top + 9, left: 1181, width: 222, height: isPlansFolded() ? 20 : 76 });
  npFiles._rectFn = () => ({ top: npPlans._rectFn().top + npPlans._rectFn().height + 9, left: 1181, width: 222, height: 48 });
  npTimers._rectFn = () => ({ top: npFiles._rectFn().top + npFiles._rectFn().height + 9, left: 1181, width: 222, height: 34 });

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
    fetch: async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) }),
  };
  ctx.window = ctx; ctx.globalThis = ctx;
  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx, { filename: "web/i18n.js" });

  const marker = "  boot();\n})();";
  const hook = [
    "  globalThis.__T = {",
    "    setView: (v) => { view = v; },",
    "    setBooted: (v) => { booted = !!v; },",
    "    setNotebookData: (d) => { notebookData = d; },",
    "    setSidePaneOverlay: (v) => { sidePaneOverlay = v; },",
    "    syncNotebookVisibility, setNotesExpanded, toggleNotebookRefFold, switchNotebookTab, computeCollieShiftPx, stopNotebookMorph,",
    "    getMorph: () => _npMorph,",
    "    getNotesExpanded: () => notesExpanded,",
    "  };",
    "})();",
  ].join("\n");
  vm.runInContext(src.replace(marker, hook), ctx, { filename: label });
  const T = ctx.__T;

  function stepRAF(dt) {
    nowMs += dt;
    const batch = rafs.splice(0, rafs.length);
    for (const r of batch) if (!r.cancelled) r.fn(nowMs);
  }
  function drainRAF(steps = 25, dt = 20) {
    for (let i = 0; i < steps; i++) stepRAF(dt);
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
  drainRAF(3, 16);

  // 2a) computeCollieShiftPx returns exact integer CSS pixel (matching round(nearest, ..., 1px))
  const sh = T.computeCollieShiftPx(280, 299);
  assert.equal(sh, Math.round(sh), label + ": computeCollieShiftPx must be integer-snapped");

  // 2b) Wide desktop Expand: Frame 0 starts at compact 400px via clipPath + ::after cap + #np-ref -80px
  T.setNotesExpanded(true);
  assert.equal(notesPane.classList.contains("is-expanded"), true);
  assert.equal(notesPane.classList.contains("is-np-morph"), true, label + ": expand activates .is-np-morph");
  assert.equal(notesPane.classList.contains("is-np-folding"), false);
  assert.equal(notesPane.style.height, "480.00px", label + ": pins boxH=480px once at frame 0");
  assert.equal(notesPane.style.clipPath, "inset(0 0 80.00px 0 round 14px)", label + ": frame 0 clips 80px so visual height starts at 400px (0 jump)");
  assert.equal(notesPane.style.getPropertyValue("--np-cap-y"), "384.00px", label + ": ::after bottom cap starts at 400-16=384px");
  assert.equal(npRef.style.transform, "translate3d(0, -80.00px, 0)", label + ": #np-ref starts at compact visual top");

  // Mid-glide advances monotonically and settles cleanly
  stepRAF(80);
  const midH = T.getMorph().curH;
  assert.ok(midH > 420 && midH < 475, label + ": mid-expand curH glides smoothly between 400 and 480 (got " + midH + ")");
  drainRAF();
  assert.equal(T.getMorph(), null, label + ": morph settles cleanly");
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(notesPane.style.height, "");
  assert.equal(notesPane.style.clipPath, "");
  assert.equal(npRef.style.transform, "");

  // 2c) Wide desktop Collapse: synchronously clears .is-expanded while holding .is-np-folding during smooth 480->400 glide
  T.setNotesExpanded(false);
  assert.equal(notesPane.classList.contains("is-expanded"), false, label + ": .is-expanded removed synchronously");
  assert.equal(notesPane.classList.contains("is-np-morph"), true, label + ": collapse activates .is-np-morph");
  assert.equal(notesPane.classList.contains("is-np-folding"), true, label + ": collapse holds .is-np-folding so rows fade out smoothly");
  assert.equal(notesPane.style.clipPath, "inset(0 0 0.00px 0 round 14px)", label + ": collapse frame 0 starts at 480px (0 jump)");
  assert.equal(npRef.style.transform, "translate3d(0, 0.00px, 0)", label + ": #np-ref starts at held 330px");
  stepRAF(80);
  const midCloseH = T.getMorph().curH;
  assert.ok(midCloseH < 465 && midCloseH > 405, label + ": mid-collapse curH glides smoothly between 480 and 400 (got " + midCloseH + ")");
  drainRAF();
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(notesPane.classList.contains("is-np-folding"), false);
  assert.equal(npRef.style.transform, "");

  // 2d) Mid-flight Expand -> Collapse reversal starts from live curH (zero jump)
  T.setNotesExpanded(true);
  stepRAF(70);
  const reverseStartH = T.getMorph().curH;
  T.setNotesExpanded(false);
  assert.ok(Math.abs(T.getMorph().curH - reverseStartH) < 0.2, label + ": mid-flight reversal continues seamlessly from live curH");
  drainRAF();
  assert.equal(T.getMorph(), null);

  // 2e) Lower section fold (Goals) morphs card height + #np-sec-files in lockstep, and hiding card aborts cleanly
  T.toggleNotebookRefFold("plans");
  assert.equal(notesPane.classList.contains("is-np-morph"), true, label + ": folding Goals morphs card height");
  assert.equal(npFiles.style.transform, "translate3d(0, 56.00px, 0)", label + ": #np-sec-files FLIPs smoothly on Goals fold");
  T.stopNotebookMorph();
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(npFiles.style.transform, "");
  T.toggleNotebookRefFold("plans");
  drainRAF();

  // 2f) Tab switch 话题 -> 钉住 morphs card height smoothly (+50px)
  T.switchNotebookTab("pins");
  assert.equal(notesPane.classList.contains("is-np-morph"), true, label + ": tab switch with height delta morphs card height");
  assert.equal(notesPane.style.clipPath, "inset(0 0 50.00px 0 round 14px)");
  drainRAF();
  assert.equal(T.getMorph(), null);

  // 2g) Reduced motion: skips morph/folding completely (instant state settle)
  reducedMotion = true;
  T.setNotesExpanded(true);
  assert.equal(notesPane.classList.contains("is-expanded"), true);
  assert.equal(notesPane.classList.contains("is-np-morph"), false, label + ": reduced motion must not start card morph");
  assert.equal(T.getMorph(), null);
  T.setNotesExpanded(false);
  assert.equal(notesPane.classList.contains("is-np-folding"), false, label + ": reduced motion must not hold collapse fold");
  reducedMotion = false;

  // 2h) Mobile (390px) drawer opens already expanded (no expand morph), while tab switch & section fold FLIP cleanly without desktop card height/clip-path
  ctx.innerWidth = 390;
  T.setSidePaneOverlay("threads");
  T.syncNotebookVisibility({ immediate: true });
  drainRAF(3, 16);
  assert.equal(notesPane.classList.contains("is-expanded"), true, label + ": mobile drawer defaults to expanded");
  assert.equal(T.getNotesExpanded(), false, label + ": mobile drawer does not mutate desktop notesExpanded pref");
  assert.equal(notesPane.classList.contains("is-np-morph"), false, label + ": mobile sheet must never pin desktop height/clip-path");
  assert.equal(notesPane.style.clipPath, "");
  T.switchNotebookTab("pins");
  assert.equal(notesPane.classList.contains("is-np-morph"), false, label + ": mobile tab switch must never pin desktop height/clip-path");
  assert.equal(notesPane.style.clipPath, "");
  assert.equal(npRef.style.transform, "translate3d(0, -50.00px, 0)", label + ": mobile sheet smoothly FLIPs #np-ref on tab switch");
  drainRAF();
  assert.equal(npRef.style.transform, "");
  T.toggleNotebookRefFold("plans");
  assert.equal(notesPane.classList.contains("is-np-morph"), false, label + ": mobile ref fold must never pin desktop height/clip-path");
  assert.equal(npFiles.style.transform, "translate3d(0, 56.00px, 0)", label + ": mobile sheet smoothly FLIPs lower sections on fold");
  drainRAF();
  assert.equal(npFiles.style.transform, "");
  T.toggleNotebookRefFold("plans");
  drainRAF();
  // Returning to wide desktop restores desktop compact state cleanly without morph residue
  ctx.innerWidth = 1440;
  T.syncNotebookVisibility({ immediate: true });
  drainRAF(3, 16);
  assert.equal(notesPane.classList.contains("is-expanded"), false, label + ": resizing back to wide desktop restores compact pref");
  assert.equal(T.getMorph(), null, label + ": no morph residue after resizing back to desktop");
}

for (const [label, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  runSuite(label, src);
}
console.log("OK_NOTEBOOK_EXPAND_ANIM");
`
	out, err := runNodeScript(t, script, rootDir)
	if err != nil {
		t.Fatalf("notebook expand anim test failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	if !strings.Contains(string(out), "OK_NOTEBOOK_EXPAND_ANIM") {
		t.Fatalf("unexpected output: %s", string(out))
	}
}
