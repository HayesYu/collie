package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestWebNotebookExpandAnimContracts verifies the Plan-A zero-reflow,
// pure-opacity notebook disclosure & CSS-compositor open/close system across
// web/ and docs/demo/:
//   - Zero per-frame rAF clip-path / --np-cap-y / vertical FLIP morph loops;
//     #notes-pane permanently preserves contain: layout style paint and overflow: hidden
//   - All in-card expand/collapse/fold/history/tab transitions apply final state
//     in one clean pass with pure-opacity reveal (np-reveal / .np-fold-inner,
//     zero translateY / is-gm-item-in / .is-np-folding collapse hold)
//   - Dead .np-sec-acts > .np-more-pill max-inline-size/padding-inline rules removed
//   - Constant safe right clearance on 1280px-1399px so toggling #v-collie.has-notes
//     causes zero main-chat padding reflow; syncCollieLeftShift runs via pure CSS
//     compositor transition (zero per-frame JS rAF transform writes)
//   - Opening the notebook defers loadNotebook(true) DOM refresh (including
//     pinned-topic reconciliation) until after _slideSettleAt settles
//   - Strict prefers-reduced-motion: reduce compliance and mobile/desktop parity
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
const nbJsSrc = fs.readFileSync(path.join(rootDir, "web", "js", "16-notebook.js"), "utf8");
const morphJsSrc = fs.readFileSync(path.join(rootDir, "web", "js", "16b-notebook-morph.js"), "utf8");

// ─── 1. Static CSS / JS / docs/demo Parity Contracts ───
assert.ok(!/transition:[^;]*max-height/.test(nbCssSrc), "05-notebook-sidecard.css must keep zero max-height transitions");
assert.ok(!/transition:[^;]*grid-template-rows/.test(nbCssSrc), "05-notebook-sidecard.css must keep zero grid-template-rows transitions");
assert.ok(demoCssSrc.startsWith(cssSrc), "docs/demo/app.css must stay strictly synced with web/app.css");

for (const [label, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(src.includes("--np-ease: cubic-bezier(.24, .82, .30, 1);"), label + ": defines soft deceleration --np-ease");
  assert.ok(src.includes("--np-ease-close: cubic-bezier(.28, .76, .28, 1);"), label + ": defines weighted close --np-ease-close");
  assert.ok(!src.includes("is-np-morph"), label + ": removes legacy .is-np-morph rules");
  assert.ok(!src.includes("is-np-folding"), label + ": removes legacy .is-np-folding collapse-hold rules");
  assert.ok(!src.includes("--np-cap-y"), label + ": removes legacy inherited --np-cap-y variable");
  assert.ok(!src.includes(".np-sec-acts > .np-more-pill"), label + ": removes dead max-inline-size/padding-inline rules on .np-sec-acts > .np-more-pill");
  assert.ok(
    /^\.notepane\s*\{[^}]*contain:\s*layout style paint;[^}]*overflow:\s*hidden;/m.test(src),
    label + ": .notepane preserves contain: layout style paint and overflow: hidden",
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
    /@media\s*\(min-width:\s*1280px\)\s*and\s*\(hover:\s*hover\)\s*and\s*\(pointer:\s*fine\)\s*and\s*\(prefers-reduced-motion:\s*no-preference\)\s*\{[^}]*#v-collie\.is-notes-shifting:not\(\.no-notes-anim\)\s*\.thread[^}]*transition:\s*transform 240ms var\(--np-ease\);/m.test(src),
    label + ": drives main-chat notebook shift via pure CSS compositor transition",
  );
  const revealKf = src.match(/@keyframes\s+np-reveal\s*\{([\s\S]*?)\n\}/);
  assert.ok(revealKf && revealKf[1].includes("opacity: 0") && revealKf[1].includes("opacity: 1") && !/transform|translate/i.test(revealKf[1]), label + ": @keyframes np-reveal must be pure opacity with zero transform");
  assert.ok(src.includes(".is-np-reveal { animation: np-reveal 180ms var(--np-ease)"), label + ": uses 180ms pure-opacity .is-np-reveal");
  assert.ok(src.includes(".np-more-pill:not([hidden])") && src.includes("@starting-style"), label + ": keeps @starting-style soft opacity entrance on reappearing +N pill");
  assert.ok(src.includes(".is-np-reveal") && src.includes(".np-th-chev, .np-th-inactive-body-inner { transition: none; }"), label + ": disables motion under prefers-reduced-motion: reduce");
}

for (const forbidden of ["requestAnimationFrame", "clipPath", "--np-cap-y", "is-np-morph", "is-np-folding", "getBoundingClientRect", "translate3d"]) {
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

for (const [label, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  for (const sym of ["function runNotebookMorph(", "function stopNotebookMorph(", "function stopCollieShiftTransition("]) {
    assert.ok(src.includes(sym), label + ": contains " + sym);
  }
  for (const dead of ["is-np-morph", "is-np-folding", "--np-cap-y", "_collieShiftRAF"]) {
    assert.ok(!src.includes(dead), label + ": must not contain legacy token " + dead);
  }
}

// ─── 2. Runtime VM Verification (Desktop, Ref Fold, Pins Cache, Shift Transition, Deferred Load, Reduced Motion, Mobile) ───
async function runSuite(label, src) {
  let nowMs = 2000;
  let reducedMotion = false;
  let rafSeq = 0;
  let rafs = [];
  let timerSeq = 0;
  let timers = [];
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
    const el = {
      id, tagName, value: "", textContent: "",
      get innerHTML() { return html; },
      set innerHTML(v) { html = String(v ?? ""); htmlSets++; },
      get _htmlSets() { return htmlSets; },
      hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
      className: "", title: "", isConnected: true, offsetParent: {},
      scrollTop: 0, scrollHeight: 400, clientHeight: 400, offsetWidth: 248, offsetHeight: 40,
      dataset: {}, classList: makeClassList(), children: [], selectedOptions: [], options: [],
      _qs: {}, _qsa: {},
      style: {
        transform: "", opacity: "", transition: "", height: "", maxHeight: "", clipPath: "", width: "",
        setProperty(k, v) { props.set(k, String(v)); },
        getPropertyValue(k) { return props.get(k) || ""; },
        removeProperty(k) { props.delete(k); },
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
      getBoundingClientRect() { return { top: 0, bottom: 40, left: 0, right: 248, width: 248, height: 40 }; },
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
  const notesPane = getEl("#notes-pane");
  const npBody = getEl("#np-body");
  const npRef = getEl("#np-ref");
  const npPlans = getEl("#np-sec-plans");
  const npPlansTree = getEl("#np-plans-tree");
  const npPlansList = getEl("#np-plans-list");
  const npBodyPlans = getEl("#np-body-plans");
  const npFiles = getEl("#np-sec-files");
  const npPinsList = getEl("#np-pins-list");
  const notesBtn = getEl("#open-notes-btn");
  notesPane.classList.add("is-hidden");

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
    "    syncNotebookVisibility, setNotesExpanded, toggleNotebookRefFold, switchNotebookTab, computeCollieShiftPx, stopNotebookMorph,",
    "    syncCollieLeftShift, clearCollieShiftInline, renderNotebookPins, jumpToPinnedMessage, loadNotebook,",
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

  // 2b) Wide desktop Expand: clean one-shot state switch + pure-opacity reveal, 0 rAFs, 0 clipPath, 0 FLIP
  const rafsBeforeExpand = rafSeq;
  npBody.scrollTop = 96;
  T.setNotesExpanded(true);
  assert.equal(notesPane.classList.contains("is-expanded"), true);
  assert.equal(npBody.scrollTop, 0, label + ": expand resets #np-body scrollTop cleanly");
  assert.equal(rafSeq, rafsBeforeExpand, label + ": expand must schedule 0 rAF frames");
  assert.equal(T.getMorph(), null, label + ": _npMorph stays null");
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(notesPane.classList.contains("is-np-folding"), false);
  assert.equal(notesPane.style.height, "");
  assert.equal(notesPane.style.clipPath, "");
  assert.equal(notesPane.style.getPropertyValue("--np-cap-y"), "");
  assert.equal(npRef.style.transform, "");
  assert.equal(npPlansTree.classList.contains("is-np-reveal"), true, label + ": newly shown plans tree uses pure-opacity is-np-reveal");
  advanceTimers(260);
  assert.equal(npPlansTree.classList.contains("is-np-reveal"), false, label + ": is-np-reveal cleans up cleanly after reveal window");

  // 2c) Wide desktop Collapse: clean one-shot state switch, 0 collapse hold, 0 rAFs
  const rafsBeforeCollapse = rafSeq;
  T.setNotesExpanded(false);
  assert.equal(notesPane.classList.contains("is-expanded"), false);
  assert.equal(rafSeq, rafsBeforeCollapse, label + ": collapse must schedule 0 rAF frames");
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(notesPane.classList.contains("is-np-folding"), false);
  assert.equal(notesPane.style.clipPath, "");
  assert.equal(npRef.style.transform, "");
  assert.equal(npPlansList.classList.contains("is-gm-swap"), true, label + ": compact plans list uses pure-opacity is-gm-swap");
  advanceTimers(260);

  // 2d) Lower section fold/unfold: zero rAFs, zero FLIP, unfold uses pure-opacity is-np-reveal (never is-gm-item-in)
  const rafsBeforeFold = rafSeq;
  T.toggleNotebookRefFold("plans");
  assert.equal(npPlans.classList.contains("is-folded"), true);
  assert.equal(rafSeq, rafsBeforeFold, label + ": ref fold must schedule 0 rAF frames");
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(npFiles.style.transform, "");
  T.toggleNotebookRefFold("plans");
  assert.equal(npPlans.classList.contains("is-folded"), false);
  assert.equal(rafSeq, rafsBeforeFold, label + ": ref unfold must schedule 0 rAF frames");
  assert.equal(npBodyPlans.classList.contains("is-np-reveal"), true, label + ": ref unfold uses pure-opacity is-np-reveal");
  assert.equal(npBodyPlans.classList.contains("is-gm-item-in"), false, label + ": ref unfold must not use vertical-slide is-gm-item-in");
  advanceTimers(260);

  // 2e) Tab switch & Bookmarks cache optimization (no rebuild on pin selection change or empty-state toggle)
  const rafsBeforeTab = rafSeq;
  npBody.scrollTop = 44;
  T.switchNotebookTab("pins");
  assert.equal(rafSeq, rafsBeforeTab, label + ": tab switch must schedule 0 rAF frames");
  assert.equal(npBody.scrollTop, 0, label + ": tab switch resets scrollTop");
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(notesPane.style.clipPath, "");
  assert.equal(npRef.style.transform, "");
  const emptySetsBefore = npPinsList._htmlSets;
  T.setNotesExpanded(true);
  T.setNotesExpanded(false);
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
  // Mid-flight reversal back to none stays smoothly shifting until settle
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
  // Simulate backend responding at 50ms mid-slide with new goals & pinned_topics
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
  advanceTimers(260);
  assert.equal(npPlansList.innerHTML.includes("Fresh Goal"), true, label + ": deferred loadNotebook renders fresh notebook data once opening slide settles");

  // 2h) Reduced motion: skips reveal classes and CSS shift transition cleanly
  reducedMotion = true;
  T.setNotesExpanded(true);
  assert.equal(notesPane.classList.contains("is-expanded"), true);
  assert.equal(npPlansTree.classList.contains("is-np-reveal"), false, label + ": reduced motion must skip is-np-reveal");
  T.setNotesExpanded(false);
  T.syncCollieLeftShift("none");
  assert.equal(colEl.classList.contains("is-notes-shifting"), false, label + ": reduced motion must skip .is-notes-shifting");
  reducedMotion = false;

  // 2i) Mobile (390px) drawer opens expanded, tab switch & ref fold schedule 0 rAFs and never touch clipPath/transform
  ctx.innerWidth = 390;
  T.setSidePaneOverlay("threads");
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);
  assert.equal(notesPane.classList.contains("is-expanded"), true, label + ": mobile drawer defaults to expanded");
  assert.equal(T.getNotesExpanded(), false, label + ": mobile drawer does not mutate desktop notesExpanded pref");
  const rafsBeforeMobile = rafSeq;
  T.switchNotebookTab("pins");
  T.toggleNotebookRefFold("plans");
  T.toggleNotebookRefFold("plans");
  assert.equal(rafSeq, rafsBeforeMobile, label + ": mobile tab switch & ref fold must schedule 0 rAF frames");
  assert.equal(notesPane.classList.contains("is-np-morph"), false);
  assert.equal(notesPane.style.clipPath, "");
  assert.equal(npRef.style.transform, "");
  assert.equal(npFiles.style.transform, "");
  // Returning to wide desktop restores desktop compact pref cleanly
  ctx.innerWidth = 1440;
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);
  assert.equal(notesPane.classList.contains("is-expanded"), false, label + ": resizing back to wide desktop restores compact pref");
  assert.equal(T.getMorph(), null, label + ": no morph residue after resizing back to desktop");
}

(async () => {
  for (const [label, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
    await runSuite(label, src);
  }
  console.log("OK_NOTEBOOK_EXPAND_ANIM");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	out, err := runNodeScript(t, script, rootDir)
	if err != nil {
		t.Fatalf("notebook expand anim test failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	if !strings.Contains(string(out), "OK_NOTEBOOK_EXPAND_ANIM") {
		t.Fatalf("unexpected output: %s", string(out))
	}
}
