package collie

import (
	"path/filepath"
	"testing"
)

// TestMainChatJitterRegressionContracts locks all main-chat (#v-collie / #super-thread)
// zero-jitter regression contracts verified frame-by-frame across Desktop, iPad, and Phone:
//  1. #super-working entrance animates inner > .avatar and > .wk-wrap with 0-displacement
//     ink-feather wash (never translating #super-working itself past .viewer.chatbg's overflow
//     box and bouncing messages, and keeping mask-image decoupled from .wk-t shimmer).
//  2. #v-collie .router-pending-bar .rp-text stays single-line with ellipsis so busy/idle
//     copy updates never resize .collie-top and jolt #super-thread.
//  3. Left sidebar collapse (stageCollieClose) pins screenTop at Frame 0 and syncs
//     collieResizeBaseline at T=240ms cleanup so ResizeObserver never reverts scrollTop.
//  4. Top chrome mutations (renderRouterPendingBars, patchCrewStrip finishExit,
//     handleCollieScrollResize width+top shift) preserve visible reading position with
//     pinScreen anchoring and synchronized resize baselines.
//  5. Async rich content (applyMermaidSvg, applyHtmlCardHeight, hydratePendingMath, img load)
//     keeps at-bottom chats pinned synchronously and preserves scrolled-up WebKit anchors
//     (overflow-anchor: none), while upward user scrolls immediately cancel superScrollRAF
//     and escape consumeCollieProgrammaticScroll.
func TestMainChatJitterRegressionContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");

// ─── 1. Static CSS, iPadOS WebKit red-line, & docs/demo parity contracts ───
for (const [name, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(
    src.includes(".working-row.say[data-entering=\"1\"] > .avatar {\n    animation: cm-fade-in 480ms var(--ease-ink) both;\n  }") &&
      src.includes(".working-row.say[data-entering=\"1\"] > .wk-wrap {\n    animation: cm-wk-in 500ms var(--ease-ink) both;\n  }"),
    name + ": #super-working entrance must animate inner .avatar and .wk-wrap with 0-displacement Ink Feather (no scrollHeight inflation)"
  );
  assert.ok(
    src.includes(".working-row.say.working .wk-t {") && src.includes("animation: cm-wk-shimmer 2100ms linear infinite;"),
    name + ": #super-working label must keep cm-wk-shimmer on inner .wk-t separate from .wk-wrap mask"
  );
  assert.ok(
    !src.includes(".working-row.say[data-entering=\"1\"],\n  .working-row.say.working[data-entering=\"1\"] {"),
    name + ": must not apply translate3d entrance animation directly to #super-working container"
  );
  assert.ok(
    src.includes("#v-collie .router-pending-bar .rp-text { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }"),
    name + ": #v-collie pending strip copy must stay single-line to prevent busy/idle height jumps"
  );
  // Preserve iPadOS WebKit red lines.
  assert.ok(
    /#app,\s*\.app\s*\{[^}]*height:\s*100%[^}]*overflow:\s*clip/s.test(src) || /height:\s*100%;[^}]*overflow:\s*clip/.test(src),
    name + ": must preserve #app height:100% + overflow:clip invariant"
  );
  assert.ok(
    !/#v-collie:not\(\.is-parked\)[^{]*\{[^}]*contain:\s*strict/.test(src) && !/#v-collie\s*\{[^}]*contain:\s*strict/.test(src),
    name + ": active #v-collie must never enable contain: strict"
  );
}
for (const [name, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  assert.ok(src.includes("function preserveCollieChromeAnchor("), name + ": has preserveCollieChromeAnchor");
  assert.ok(src.includes("function withCollieStreamScrollAnchor("), name + ": has withCollieStreamScrollAnchor");
  assert.ok(src.includes("syncCollieResizeBaseline();"), name + ": syncs collie resize baseline");
  assert.ok(!src.includes('$("#v-collie .scroller")'), name + ": hydratePendingMath must not query dead #v-collie .scroller selector");
}

// ─── 2. Runtime Node VM behavioral regression suite ───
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
  const listeners = new Map(), attrs = new Map(), styles = new Map();
  const el = {
    id, tagName, value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
    className: "", title: "", href: "",
    style: {
      transform: "", opacity: "", transition: "", width: "", height: "", minHeight: "",
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    dataset: {}, classList: makeClassList(), children: [], selectedOptions: [], options: [],
    scrollTop: 0, scrollHeight: 4000, clientHeight: 600, scrollWidth: 400, clientWidth: 1140,
    offsetWidth: 1140, offsetHeight: 40, isConnected: true,
    _qs: {}, _qsa: {}, _rect: null,
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath: () => [el], ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    querySelector(sel) {
      if (el._qs[sel]) return el._qs[sel];
      if (el._customQS) {
        const hit = el._customQS(sel);
        if (hit !== undefined) return hit;
      }
      const c = makeEl(id + ":" + sel);
      el._qs[sel] = c;
      return c;
    },
    querySelectorAll(sel) {
      if (el._customQSA) {
        const hit = el._customQSA(sel);
        if (hit !== undefined) return hit;
      }
      return el._qsa[sel] || [];
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest(sel) {
      if (el._closest && el._closest[sel] !== undefined) return el._closest[sel];
      return null;
    },
    contains(other) {
      if (el._contains) return el._contains(other);
      return other === el || el.children.includes(other);
    },
    append(...nodes) { for (const n of nodes) el.appendChild(n); },
    appendChild(c) { c.parentElement = el; el.children.push(c); return c; },
    removeChild(c) { const i = el.children.indexOf(c); if (i >= 0) el.children.splice(i, 1); },
    remove() { if (el.parentElement) el.parentElement.removeChild(el); },
    after() {},
    focus() {}, blur() {}, click() {}, scrollIntoView() {}, showModal() {}, close() {},
    getBoundingClientRect() {
      if (typeof el._rect === "function") return el._rect();
      if (el._rect) return el._rect;
      return { top: 0, bottom: el.clientHeight, left: 0, right: el.offsetWidth, width: el.offsetWidth, height: el.clientHeight };
    },
  };
  for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
  return el;
}

const bySel = new Map();
function getEl(sel) {
  if (!bySel.has(sel)) {
    const el = makeEl(sel);
    el.parentElement = makeEl(sel + ":parent");
    bySel.set(sel, el);
  }
  return bySel.get(sel);
}

const appEl = getEl("#app");
const sideEl = getEl(".side");
sideEl.offsetWidth = 300;
sideEl._qs[".side-full"] = getEl(".side-full");
sideEl._qs[".side-rail"] = getEl("#side-rail");
const vCollie = getEl("#v-collie");
const scroller = getEl("#v-collie .viewer.chatbg");
const superThread = getEl("#super-thread");
superThread.parentElement = scroller;
const dTitle = getEl("#v-collie .d-head .d-title");
vCollie._qs[".d-head .d-title"] = dTitle;
const crewEl = getEl("#crew");
const pendingBar = getEl("#collie-pending-bar");
const setPendingBar = getEl("#set-pending-bar");
const compEl = getEl("#super-composer");
getEl("#worker-drawer").hidden = true;
getEl("#file-view").hidden = true;
getEl("#thread-drawer").hidden = true;

// Virtual viewport + message layout model for WebKit (overflow-anchor: none):
// msg.getBoundingClientRect().top = scTop + (msg.docY - scroller.scrollTop)
let scTop = 101;
let scW = 1140;
let scH = 711;
scroller.clientWidth = scW;
scroller.clientHeight = scH;
scroller.scrollHeight = 4000;
scroller.scrollTop = 1800;
scroller._rect = () => ({ top: scTop, bottom: scTop + scroller.clientHeight, left: 300, right: 300 + scroller.clientWidth, width: scroller.clientWidth, height: scroller.clientHeight });

const msgA = makeEl("msg-e150");
msgA.dataset.id = "e150";
msgA.docY = 1860;
msgA.docH = 64;
msgA._rect = () => {
  const top = scTop + (msgA.docY - scroller.scrollTop);
  return { top, bottom: top + msgA.docH, left: 360, right: 1040, width: 680, height: msgA.docH };
};
const msgB = makeEl("msg-e151");
msgB.dataset.id = "e151";
msgB.docY = 1940;
msgB.docH = 64;
msgB._rect = () => {
  const top = scTop + (msgB.docY - scroller.scrollTop);
  return { top, bottom: top + msgB.docH, left: 360, right: 1040, width: 680, height: msgB.docH };
};
superThread._customQSA = (sel) => {
  if (sel.includes(".msg[data-id]")) return [msgA, msgB];
  return undefined;
};
superThread._customQS = (sel) => {
  if (sel.includes("e150")) return msgA;
  if (sel.includes("e151")) return msgB;
  return undefined;
};

let rafQueue = [];
let timerQueue = [];
let resizeCallbacks = [];
let nowMs = 1000;
const storage = new Map();

const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => makeEl(tag, tag.toUpperCase()),
  createDocumentFragment: () => makeEl("frag", "FRAGMENT"),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => {
    if (sel === "dialog[open]") return null;
    if (sel === ".view:not([hidden]):not(.is-parked)") return vCollie;
    return getEl(sel);
  },
  querySelectorAll: () => [],
  addEventListener() {}, removeEventListener() {},
};

const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
  setTimeout: (fn, ms = 0) => { const id = timerQueue.length + 1; timerQueue.push({ id, fn, at: nowMs + ms, cancelled: false }); return id; },
  clearTimeout: (id) => { const t = timerQueue.find((x) => x.id === id); if (t) t.cancelled = true; },
  setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { const id = rafQueue.length + 1; rafQueue.push({ id, fn, cancelled: false }); return id; },
  cancelAnimationFrame: (id) => { const r = rafQueue.find((x) => x.id === id); if (r) r.cancelled = true; },
  document: doc,
  location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { platform: "MacIntel", userAgent: "Chrome" },
  isSecureContext: true, innerWidth: 1440, innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "jitter-test-uuid" },
  performance: { now: () => nowMs },
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  ResizeObserver: class {
    constructor(cb) { this.cb = cb; }
    observe(target) { resizeCallbacks.push({ target, cb: this.cb }); }
    disconnect() {}
  },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
  matchMedia: (q) => {
    const w = ctx.innerWidth;
    if (q.includes("prefers-reduced-motion: reduce")) return { matches: false, addEventListener() {} };
    if (q.includes("hover: none") || q.includes("pointer: coarse")) return { matches: false, addEventListener() {} };
    if (q.includes("max-width: 1000px")) return { matches: w <= 1000, addEventListener() {} };
    if (q.includes("max-width: 760px")) return { matches: w <= 760, addEventListener() {} };
    return { matches: true, addEventListener() {} };
  },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  fetch: async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) }),
};
ctx.window = ctx;
ctx.globalThis = ctx;

function stepRaf(dtMs) {
  nowMs += dtMs;
  const batch = rafQueue.splice(0, rafQueue.length);
  for (const r of batch) if (!r.cancelled) r.fn(nowMs);
}
function fireResizeOn(el) {
  for (const item of resizeCallbacks) {
    if (item.target === el) {
      item.cb([{ target: el, contentRect: { width: el.clientWidth, height: el.clientHeight } }]);
    }
  }
}

const marker = "  boot();\n})();";
const hook = [
  "  globalThis.__test = {",
  "    setView: (v) => { view = v; },",
  "    setSideCollapsed,",
  "    syncCollieResizeBaseline: () => syncCollieResizeBaseline(),",
  "    preserveCollieChromeAnchor,",
  "    withCollieStreamScrollAnchor,",
  "    applyMermaidSvg,",
  "    applyHtmlCardHeight,",
  "    renderRouterPendingBars,",
  "    setRouterPending: (r) => { sup.router = r; },",
  "    setPeersSummary: (p) => { sup.peers_summary = p; },",
  "    setStickBottom: (v) => { setCollieBottomStick(!!v); },",
  "    getStickBottom: () => collieStickBottom,",
  "    markProgBottom: () => { markProgrammaticScroll(90); noteCollieProgScrollPos(viewScroller('collie'), true); },",
  "    consumeProg: () => consumeCollieProgrammaticScroll(viewScroller('collie')),",
  "    setSuperScrollRAF: (id) => { superScrollRAF = id; },",
  "    getSuperScrollRAF: () => superScrollRAF,",
  "    rvHeightCache,",
  "  };",
  "})();",
].join("\n");

vm.runInNewContext(appSrc.replace(marker, hook), ctx, { filename: "web/app.js" });
const T = ctx.__test;
T.setView("collie");

// ─── Case 1: Scrolled-up sidebar collapse (stageCollieClose) zero Frame-0 & T=240ms jump ───
ctx.innerWidth = 1440;
appEl.offsetWidth = 1440;
scTop = 101;
scroller.clientWidth = 1140;
scroller.clientHeight = 711;
scroller.scrollHeight = 4000;
scroller.scrollTop = 1800; // scrolled up, dist = 1489
T.setStickBottom(false);
T.syncCollieResizeBaseline();

const screenYBefore = msgA.getBoundingClientRect().top; // 101 + (1860 - 1800) = 161
assert.equal(screenYBefore, 161);

// Simulate Frame-0 #crew (+38px) appearing on side-collapsed=true, and T=240ms widening on remove(is-side-closing)
const origToggle = appEl.classList.toggle;
appEl.classList.toggle = function(cls, f) {
  const r = origToggle.call(this, cls, f);
  if (cls === "side-collapsed" && f === true) {
    scTop = 139;
    scroller.clientHeight = 673;
  } else if (cls === "side-collapsed" && f === false) {
    scTop = 101;
    scroller.clientHeight = 711;
    scroller.clientWidth = 1140;
  }
  return r;
};
const origRemove = appEl.classList.remove;
appEl.classList.remove = function(...cs) {
  const r = origRemove.call(this, ...cs);
  if (cs.includes("is-side-closing")) {
    scroller.clientWidth = 1386; // widens after collapse glide ends
  }
  return r;
};

T.setSideCollapsed(true);
assert.equal(appEl.classList.contains("is-side-closing"), true, "Case 1: enters stageCollieClose");
assert.equal(scroller.scrollTop, 1838, "Case 1: Frame 0 pins screenTop (+38px scrollTop absorbs #crew)");
assert.equal(msgA.getBoundingClientRect().top, screenYBefore, "Case 1: Frame 0 visible message screenY unchanged (0px)");

// Advance past 240ms glide cleanup
stepRaf(16);
stepRaf(260);
assert.equal(appEl.classList.contains("is-side-closing"), false, "Case 1: T=240ms cleanup completed");
assert.equal(scroller.clientWidth, 1386, "Case 1: scroller widened at T=240ms");
assert.equal(scroller.scrollTop, 1838, "Case 1: T=240ms keeps exact scrollTop");
assert.equal(msgA.getBoundingClientRect().top, screenYBefore, "Case 1: T=240ms screenY still 161 (0px)");

// CRITICAL REGRESSION: ResizeObserver fires on the very next frame BEFORE runDeferredTail!
fireResizeOn(scroller);
assert.equal(scroller.scrollTop, 1838, "Case 1: next-frame ResizeObserver MUST NOT revert scrollTop by -38px");
assert.equal(msgA.getBoundingClientRect().top, screenYBefore, "Case 1: visible message stays locked at 161px (0px drift)");

appEl.classList.toggle = origToggle;
appEl.classList.remove = origRemove;

// ─── Case 2: Top chrome mutations (preserveCollieChromeAnchor + renderRouterPendingBars) ───
scTop = 139;
scroller.clientHeight = 673;
scroller.scrollTop = 1838;
T.setStickBottom(false);
T.syncCollieResizeBaseline();
const screenY2 = msgA.getBoundingClientRect().top; // 161

// Simulate async #crew finishExit() collapsing top chrome by -36px
T.preserveCollieChromeAnchor(() => {
  scTop = 103;
  scroller.clientHeight = 709;
});
assert.equal(scroller.scrollTop, 1802, "Case 2a: preserveCollieChromeAnchor compensates -36px chrome collapse");
assert.equal(msgA.getBoundingClientRect().top, screenY2, "Case 2a: visible message stays at exact screenY (0px)");
// Subsequent ResizeObserver firing must not disturb scrollTop
fireResizeOn(scroller);
assert.equal(scroller.scrollTop, 1802, "Case 2a: ResizeObserver after preserveCollieChromeAnchor is a no-op");

// Verify renderRouterPendingBars keeps #collie-pending-bar hidden (seamless handover) and preserves reading position when #peer-req-bar appears/disappears
pendingBar.hidden = true;
const peerReqBar = getEl("#peer-req-bar");
peerReqBar.hidden = true;
Object.defineProperty(peerReqBar, "hidden", {
  configurable: true,
  get() { return this._hid; },
  set(v) {
    const next = !!v;
    if (next !== this._hid) {
      this._hid = next;
      scTop += next ? -49 : 49;
      scroller.clientHeight += next ? 49 : -49;
    }
  },
});
peerReqBar._hid = true;
T.syncCollieResizeBaseline();
const screenY2b = msgA.getBoundingClientRect().top;
T.setRouterPending({ alive: true, pending: true, status: "working" });
T.renderRouterPendingBars();
assert.equal(pendingBar.hidden, true, "Case 2b: #collie-pending-bar stays hidden during seamless handover");
assert.equal(msgA.getBoundingClientRect().top, screenY2b, "Case 2b: router.pending toggle causes 0px shift");
T.setPeersSummary({ pending_incoming: 2 });
T.renderRouterPendingBars();
assert.equal(peerReqBar.hidden, false, "Case 2b: #peer-req-bar visible when pending_incoming > 0");
assert.ok(peerReqBar.innerHTML.includes('class="rp-text" title="'), "Case 2b: .rp-text carries title tooltip for truncated text");
assert.equal(msgA.getBoundingClientRect().top, screenY2b, "Case 2b: peer bar appearing (+49px) preserves exact visible screenY (0px)");
T.setPeersSummary({ pending_incoming: 0 });
T.renderRouterPendingBars();
assert.equal(peerReqBar.hidden, true, "Case 2b: #peer-req-bar hidden when pending_incoming clears");
assert.equal(msgA.getBoundingClientRect().top, screenY2b, "Case 2b: peer bar hiding (-49px) preserves exact visible screenY (0px)");

// ─── Case 3: Async rich content anchoring (applyMermaidSvg & applyHtmlCardHeight) ───
// 3a. At bottom: tall Mermaid render pins bottom synchronously (0 stranded frames) and caches height
scroller.scrollHeight = 4000;
scroller.clientHeight = 709;
scroller.scrollTop = 3291; // exact bottom
T.setStickBottom(true);

const mCard = makeEl("m-card");
mCard.dataset.rvKind = "mermaid";
mCard.dataset.rvHash = "hash-m1";
mCard._closest = { "#super-thread": superThread };
const mStage = makeEl("m-stage");
mStage.offsetHeight = 520;
mCard._qs[".rv-mermaid-stage"] = mStage;
Object.defineProperty(mStage, "innerHTML", {
  configurable: true,
  get() { return this._html || ""; },
  set(v) {
    this._html = v;
    scroller.scrollHeight += 520; // tall SVG rendered inside stage
  },
});

T.applyMermaidSvg(mCard, "<svg></svg>", "light", "classic", "hash-m1");
assert.equal(scroller.scrollTop, scroller.scrollHeight, "Case 3a: applyMermaidSvg pins bottom synchronously when sticking to bottom");
assert.equal(T.rvHeightCache.get("w:hash-m1"), 520, "Case 3a: Mermaid stage height cached in rvHeightCache");

// 3b. Scrolled up (WebKit overflow-anchor: none): above-viewport HTML card growing +300px shifts docY by +300px
scroller.scrollHeight = 4520;
scroller.scrollTop = 1800; // scrolled up
scTop = 103;
msgA.docY = 1860;
T.setStickBottom(false);
T.syncCollieResizeBaseline();
const screenY3 = msgA.getBoundingClientRect().top; // 163

const hCard = makeEl("h-card");
hCard.dataset.rvKind = "html-code";
hCard.dataset.rvHash = "hash-h1";
hCard._closest = { "#super-thread": superThread };
const hStage = makeEl("h-stage");
const hIframe = makeEl("h-iframe");
hIframe.isConnected = true;
Object.defineProperty(hStage.style, "height", {
  configurable: true,
  get() { return this._h || ""; },
  set(v) {
    this._h = v;
    // Simulate card strictly above msgA growing by +300px under overflow-anchor: none
    scroller.scrollHeight += 300;
    msgA.docY += 300;
    msgB.docY += 300;
  },
});

T.applyHtmlCardHeight({ card: hCard, stage: hStage, iframe: hIframe, lastH: 140 }, 440);
assert.equal(scroller.scrollTop, 2100, "Case 3b: above-viewport HTML card growth (+300px) advances scrollTop +300px on WebKit");
assert.equal(msgA.getBoundingClientRect().top, screenY3, "Case 3b: visible message stays at exact screenY (0px drift)");

// ─── Case 4: consumeCollieProgrammaticScroll upward escape & wheel canceling superScrollRAF ───
scroller.scrollHeight = 4820;
scroller.clientHeight = 709;
scroller.scrollTop = 4111; // at bottom
T.setStickBottom(true);
T.markProgBottom(); // sets programmaticScrollUntil = now + 90 and collieProgScrollExpect = { atBottom: true, top: 4111 }
// User drags scrollbar / swipes upward 300px within the 90ms guard window
scroller.scrollTop = 3811;
assert.equal(T.consumeProg(), false, "Case 4a: large upward user scroll escapes programmatic scroll guard");

// Upward wheel cancels pending superScrollRAF
const fakeRafId = ctx.requestAnimationFrame(() => {});
T.setSuperScrollRAF(fakeRafId);
scroller.dispatch("wheel", { deltaY: -40 });
assert.equal(T.getSuperScrollRAF(), 0, "Case 4b: upward wheel cancels pending superScrollRAF");
assert.equal(T.getStickBottom(), false, "Case 4b: upward wheel releases collieStickBottom");

// ─── Case 5: handleCollieScrollResize simultaneous width + scTop change keeps pinScreen ───
scTop = 101;
scroller.clientWidth = 1140;
scroller.clientHeight = 711;
scroller.scrollHeight = 4820;
msgA.docY = 2160;
scroller.scrollTop = 2100;
T.setStickBottom(false);
T.syncCollieResizeBaseline();
const screenY5 = msgA.getBoundingClientRect().top; // 161

// Both width AND scTop change at once (e.g. breakpoint crossing showing #crew)
scroller.clientWidth = 980;
scTop = 139;
scroller.clientHeight = 673;
fireResizeOn(scroller);
assert.equal(scroller.scrollTop, 2138, "Case 5: simultaneous width + top shift preserves screenTop (+38px)");
assert.equal(msgA.getBoundingClientRect().top, screenY5, "Case 5: visible message screenY stays 161 (0px drift)");

console.log("OK: all main-chat jitter regression contracts passed");
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("main-chat jitter regression contracts failed: %v\n%s", err, string(out))
	}
	t.Logf("%s", string(out))
}
