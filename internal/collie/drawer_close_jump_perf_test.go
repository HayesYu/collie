package collie

import (
	"path/filepath"
	"testing"
)

func TestWebDrawerCloseJumpAnd60FPSPerfContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");

// ─── 1. Static CSS + JS + docs/demo Parity Contracts ───
for (const [name, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  for (const prop of ["--drawer-stage-w", "--drawer-close-w", "--drawer-col-cap", "--drawer-comp-w", "--thread-top-pr"]) {
    const re = new RegExp("@property\\s+" + prop.replace(/[-]/g, "\\-") + "\\s*\\{[^}]*inherits:\\s*false;", "m");
    assert.ok(re.test(src), name + " must register non-inheriting @property " + prop);
  }
  assert.ok(
    src.includes("#v-collie.has-drawer-col-cap .thread")
      && src.includes("var(--drawer-col-cap, var(--col))")
      && src.includes("#v-collie.has-drawer-col-cap .composer"),
    name + " must scope drawer column cap to container padding-inline via non-inheriting vars",
  );
  assert.ok(
    !/#v-collie\.has-drawer-col-cap\s*\{[^}]*--col\s*:/.test(src),
    name + " must NOT mutate inherited --col on #v-collie.has-drawer-col-cap (prevents full-tree recalc)",
  );
  assert.ok(
    !src.includes(".app.has-thread #super-thread > .say")
      && !src.includes(".app.has-thread #super-thread .reply-picked-tag"),
    name + " must not include broad descendant invalidation selectors on .app.has-thread #super-thread",
  );
  assert.ok(
    src.includes("#super-thread > .is-layout-parked") && src.includes("content-visibility: hidden;"),
    name + " must define transient offscreen row parking rule #super-thread > .is-layout-parked",
  );
  assert.ok(
    src.includes("#td-list > .td-node:nth-last-child(n+9)")
      && src.includes("#td-list > .td-node:nth-last-child(n+31)"),
    name + " must keep content-visibility: auto for offscreen thread drawer nodes (n+9 & n+31)",
  );
  assert.ok(
    src.includes(".threadpane.is-closing.is-closing-wide .td-body")
      && src.includes(".workerpane.is-closing.is-closing-wide .wd-thread")
      && src.includes(".filepane.is-closing.is-closing-wide .fv-body"),
    name + " must preserve wide drawer padding during .is-closing fade-out to avoid close-frame reflow",
  );
}

for (const [name, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  assert.ok(src.includes("function parkOffscreenSuperRows("), name + " must define parkOffscreenSuperRows");
  assert.ok(src.includes("function flushParkedSuperRows("), name + " must define flushParkedSuperRows");
  assert.ok(src.includes("function captureDesktopDrawerMetrics("), name + " must define captureDesktopDrawerMetrics");
  assert.ok(!src.includes("isProgrammaticScroll("), name + " must not call undefined isProgrammaticScroll()");
  assert.ok(src.includes("programmaticScrollUntil"), name + " must guard parked scroll listener with programmaticScrollUntil");
}

// ─── 2. Runtime VM Contracts (1916x984 wide desktop) ───
function createEnv(width = 1916, height = 984) {
  let mockNow = 5000;
  let rafSeq = 0;
  let rafQueue = [];
  let timerSeq = 0;
  let timerQueue = [];
  let idleSeq = 0;
  let idleQueue = [];

  function makeClassList() {
    const set = new Set();
    return {
      add: (...cs) => cs.forEach((c) => c && set.add(c)),
      remove: (...cs) => cs.forEach((c) => set.delete(c)),
      toggle: (c, f) => {
        const on = f === undefined ? !set.has(c) : !!f;
        if (on) set.add(c);
        else set.delete(c);
        return on;
      },
      contains: (c) => set.has(c),
      toString: () => [...set].join(" "),
    };
  }

  function makeEl(id = "", tagName = "DIV") {
    const listeners = new Map(), attrs = new Map(), styles = new Map();
    let _html = "", _text = "";
    const el = {
      id, tagName, localName: tagName.toLowerCase(), nodeType: 1,
      hidden: false, inert: false, disabled: false, value: "", tabIndex: 0,
      title: "", href: "", className: "",
      scrollTop: 0, scrollLeft: 0, clientWidth: Math.min(480, width), clientHeight: height - 80,
      scrollWidth: Math.min(480, width), scrollHeight: height,
      offsetWidth: Math.min(480, width), offsetHeight: 100, offsetLeft: 0, offsetParent: {}, isConnected: true,
      dataset: {}, children: [], parentElement: null,
      classList: makeClassList(),
      _qs: {}, _qsa: {},
      style: {
        transform: "", transformOrigin: "", opacity: "", transition: "", width: "", height: "",
        willChange: "", overflowAnchor: "", containIntrinsicBlockSize: "",
        setProperty: (k, v) => styles.set(k, String(v)),
        removeProperty: (k) => styles.delete(k),
        getPropertyValue: (k) => styles.get(k) || "",
      },
      get innerHTML() { return _html; },
      set innerHTML(v) { _html = String(v); },
      get textContent() { return _text; },
      set textContent(v) { _text = String(v); },
      get childElementCount() { return el.children.length || (_html ? 1 : 0); },
      get lastElementChild() { return el.children[el.children.length - 1] || null; },
      setAttribute: (k, v) => { attrs.set(k, String(v)); if (k === "title") el.title = String(v); },
      getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : ""),
      removeAttribute: (k) => attrs.delete(k),
      hasAttribute: (k) => attrs.has(k),
      addEventListener: (t, fn) => { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
      removeEventListener: (t, fn) => { const a = listeners.get(t); if (a) listeners.set(t, a.filter((f) => f !== fn)); },
      dispatch: (type, ev = {}) => {
        const e = { type, target: el, currentTarget: el, preventDefault() {}, stopPropagation() {}, ...ev };
        for (const fn of [...(listeners.get(type) || [])]) fn(e);
        return e;
      },
      querySelector: (sel) => {
        if (el._qs[sel]) return el._qs[sel];
        const c = makeEl(id + ":" + sel);
        el._qs[sel] = c;
        return c;
      },
      querySelectorAll: (sel) => el._qsa[sel] || [],
      closest: () => null,
      contains: (n) => n === el || el.children.includes(n),
      focus: () => {},
      blur: () => {},
      setPointerCapture: () => {},
      append: (...xs) => xs.forEach((x) => { if (x && typeof x === "object") { x.parentElement = el; el.children.push(x); } }),
      appendChild: (c) => { c.parentElement = el; el.children.push(c); return c; },
      remove: () => {},
      matches: () => false,
      getBoundingClientRect: () => ({ top: 0, bottom: el.offsetHeight || 100, left: 0, right: el.clientWidth, width: el.clientWidth, height: el.offsetHeight || 100 }),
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

  for (const [formSel, inputSel] of [
    ["#super-composer", "#super-input"],
    ["#composer", "#input"],
    ["#x-composer", "#x-input"],
    ["#td-composer", "#td-input"],
    ["#wd-composer", "#wd-input"],
  ]) {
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
  getEl("#file-scrim").hidden = true;
  getEl("#thread-drawer").hidden = true;
  getEl("#thread-scrim").hidden = true;
  getEl("#worker-drawer").hidden = true;
  getEl("#worker-scrim").hidden = true;
  getEl("#wd-live").hidden = true;
  getEl("#wd-gone").hidden = true;
  getEl(".side").offsetWidth = 300;

  const collieViewer = getEl("#v-collie .viewer");
  collieViewer.clientWidth = width - 300;
  collieViewer.offsetWidth = width - 300;
  collieViewer.clientHeight = height - 120;
  collieViewer.scrollHeight = 8000;
  collieViewer.scrollTop = 7100;
  collieViewer.getBoundingClientRect = () => ({ top: 56, bottom: height - 64, left: 300, right: width, width: width - 300, height: height - 120 });
  getEl("#v-collie")._qs[".viewer"] = collieViewer;
  getEl("#v-collie")._qs[".collie-top"] = getEl("#v-collie .collie-top");
  getEl("#v-collie")._qs[".d-head-acts"] = getEl("#v-collie .d-head-acts");
  const superThread = getEl("#super-thread");
  superThread.parentElement = collieViewer;

  // Populate 40 realistic rows in #super-thread (32 far offscreen above + 8 visible near bottom, including visible .mine bubbles)
  for (let i = 0; i < 40; i++) {
    const row = makeEl("row-" + i);
    const isMine = i % 3 === 1;
    row.classList.add("msg", isMine ? "mine" : "say");
    row.dataset.id = "e" + i;
    row.offsetHeight = 180;
    const top = (i - 35) * 180;
    row.getBoundingClientRect = () => ({ top, bottom: top + 180, left: 360, right: 1200, width: 840, height: 180 });
    superThread.appendChild(row);
  }

  const storage = new Map([["collie.drawerWide", "true"], ["collie.threadWide", "true"]]);
  const ctx = {
    console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
    setTimeout: (fn, ms) => { const id = ++timerSeq; timerQueue.push({ id, fn, at: mockNow + Math.max(0, Number(ms) || 0) }); return id; },
    clearTimeout: (id) => { timerQueue = timerQueue.filter((t) => t.id !== id); },
    setInterval: () => 1, clearInterval() {}, queueMicrotask,
    requestAnimationFrame: (fn) => { const id = ++rafSeq; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame: (id) => { rafQueue = rafQueue.filter((r) => r.id !== id); },
    requestIdleCallback: (fn) => { const id = ++idleSeq; idleQueue.push({ id, fn }); return id; },
    cancelIdleCallback: (id) => { idleQueue = idleQueue.filter((i) => i.id !== id); },
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
    history: { state: null, pushState(s) { this.state = s; }, replaceState(s) { this.state = s; }, back() {} },
    navigator: { platform: "MacIntel", language: "zh-CN", languages: ["zh-CN"], clipboard: { writeText: async () => {} } },
    isSecureContext: true, innerWidth: width, innerHeight: height,
    visualViewport: { height, offsetTop: 0, addEventListener() {} },
    CSS: { escape: (s) => String(s), supports: () => true },
    HTMLDialogElement: { prototype: {} },
    Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController, DOMException,
    crypto: { randomUUID: () => "drawer-perf-uuid" },
    performance: { now: () => mockNow },
    Event: class Event { constructor(t) { this.type = t; } },
    CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    EventSource: class { constructor() {} addEventListener() {} close() {} },
    fetch: async () => ({ ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({ ok: true, agents: [], shells: [], machines: [], messages: [], tasks: [], artifacts: [], timers: [], hubs: [] }), text: async () => "" }),
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    matchMedia: (q) => ({
      matches: (() => {
        if (q.includes("prefers-reduced-motion")) return false;
        if (q.includes("min-width: 1281px")) return width >= 1281;
        if (q.includes("min-width: 1360px")) return width >= 1360;
        if (q.includes("hover: hover") || q.includes("pointer: fine")) return true;
        return false;
      })(),
      addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    }),
    getComputedStyle: (el) => ({
      getPropertyValue: (k) => {
        if (k === "--col") return "840px";
        return el?.style?.getPropertyValue?.(k) || "";
      },
      opacity: el?.style?.opacity || "1",
      paddingLeft: "0px", paddingRight: "0px",
    }),
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    document: {
      documentElement: makeEl("html", "HTML"),
      body: makeEl("body", "BODY"),
      head: makeEl("head", "HEAD"),
      title: "Collie", hidden: false, activeElement: null,
      querySelector: (sel) => getEl(sel),
      querySelectorAll: (sel) => (sel === "#super-thread .in-active-thread" ? [] : []),
      getElementById: (id) => getEl("#" + id),
      createElement: (tag) => makeEl("", String(tag || "div").toUpperCase()),
      createDocumentFragment: () => makeEl("frag", "FRAG"),
      addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    },
  };
  ctx.window = ctx;
  ctx.self = ctx;
  ctx.globalThis = ctx;

  const hook =
    "\n;window.__T = { setView: (v) => { view = v; }, setState: (s) => { state = Object.assign(state, s); }, " +
    "setSup: (s) => { sup = Object.assign(sup, s); }, " +
    "openThreadDrawer, closeThreadDrawer, openWorkerDrawer, closeWorkerDrawer, showFilePane, closeFilePane, " +
    "syncNotebookVisibility, setUnifiedDrawerWide, isLayoutGliding, finishDrawerGlide, " +
    "parkOffscreenSuperRows, flushParkedSuperRows, getParkedCount: () => _parkedSuperRows.length, " +
    "getTdLastCount: () => tdLastCount };\n";
  const patched = appSrc.replace(/boot\(\);\s*\n\}\)\(\);\s*$/, hook + "})();\n");
  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx);
  vm.runInContext(patched, ctx);
  ctx.__T.setState({ agents: [], shells: [], machines: [] });

  const flushRAF = (dt = 16.67) => {
    mockNow += dt;
    const batch = rafQueue.splice(0);
    for (const item of batch) item.fn(mockNow);
  };
  const drainGlide = () => {
    let n = 0;
    while (ctx.__T.isLayoutGliding() && n++ < 40) flushRAF(16.67);
    assert.equal(ctx.__T.isLayoutGliding(), false, "glide must settle cleanly");
  };
  const drainPostIdle = () => {
    flushRAF(16.67);
    let guard = 0;
    while (idleQueue.length && guard++ < 40) {
      const item = idleQueue.shift();
      item.fn({ didTimeout: false, timeRemaining: () => 12 });
    }
    while (timerQueue.length && guard++ < 80) {
      timerQueue.sort((a, b) => a.at - b.at);
      const next = timerQueue.shift();
      if (next.at > mockNow) mockNow = next.at;
      next.fn();
    }
  };
  return { ctx, T: ctx.__T, getEl, superThread, collieViewer, flushRAF, drainGlide, drainPostIdle, setNow: (t) => { mockNow = t; } };
}

// ─── Test A: Wide Thread Open (Cold Slice + Row Park) & Close (Zero col-cap + Zero hard-jump + Safe Scroll Flush) ───
{
  const env = createEnv(1916, 984);
  const { T, getEl, superThread, collieViewer, drainGlide, drainPostIdle } = env;
  T.setView("collie");
  T.setUnifiedDrawerWide(true);

  const entries = [];
  const rootId = "th_r1";
  entries.push({ id: rootId, role: "collie", text: "Root rich summary ".repeat(20), at: "2026-12-03T10:00:00Z" });
  for (let i = 1; i <= 23; i++) {
    entries.push({
      id: "th_m" + i,
      role: i % 2 ? "user" : "collie",
      text: ("Detailed analysis message #" + i + " ").repeat(12),
      at: "2026-12-03T10:0" + (i % 9) + ":00Z",
      re: { entry: i === 1 ? rootId : ("th_m" + (i - 1)), who: "Collie", text: "prev" },
    });
  }
  T.setSup({ entries, workers: [] });
  T.syncNotebookVisibility({ immediate: true });

  // Open wide thread drawer -> parks offscreen rows, cold-slices 24 msgs to <= 8 on Frame 0, glides cleanly
  T.openThreadDrawer(rootId);
  assert.equal(T.isLayoutGliding(), true, "desktop wide thread open must run GPU glide");
  assert.ok(T.getParkedCount() > 15, "openThreadDrawer on 40-row main stream must park far-offscreen rows, got " + T.getParkedCount());
  assert.ok(T.getTdLastCount() <= 8, "desktop cold open of 24-msg rich thread must cold-slice Frame 0 (got " + T.getTdLastCount() + ")");
  assert.equal(getEl("#v-collie").classList.contains("has-drawer-col-cap"), true, "wide open keeps has-drawer-col-cap during open glide");

  drainGlide();
  assert.equal(getEl("#v-collie").classList.contains("has-drawer-col-cap"), false, "open glide settle clears has-drawer-col-cap");

  // Trigger user scroll while rows are still parked -> must flush cleanly with ZERO ReferenceError
  env.setNow(99999);
  collieViewer.dispatch("scroll");
  assert.equal(T.getParkedCount(), 0, "user scroll must immediately flush all parked rows without throwing");
  drainPostIdle();
  assert.equal(T.getTdLastCount(), 24, "post-glide chunked backfill must mount all 24 thread messages");

  // Close wide thread drawer -> NEVER activates has-drawer-col-cap, preserves .is-closing-wide, FLIP-glides .mine + #super-composer
  T.closeThreadDrawer();
  assert.equal(T.isLayoutGliding(), true, "desktop wide thread close must run GPU glide");
  assert.equal(
    getEl("#v-collie").classList.contains("has-drawer-col-cap"),
    false,
    "desktop wide close must NEVER lock main chat narrow with has-drawer-col-cap (eliminates 200ms close-jump)",
  );
  assert.equal(getEl("#thread-drawer").classList.contains("is-closing"), true, "closing thread drawer gains .is-closing");
  assert.equal(getEl("#thread-drawer").classList.contains("is-closing-wide"), true, "closing wide thread drawer preserves wide padding via .is-closing-wide");
  assert.ok(getEl("#super-composer").style.transform.includes("scaleX("), "closing wide drawer FLIP-scales #super-composer smoothly");
  assert.equal(getEl("#super-composer").style.transformOrigin, "50% 50%", "#super-composer scales from horizontal center");
  const visibleMines = superThread.children.filter((el) => el.classList.contains("mine") && el.style.transform.includes("translate3d("));
  assert.ok(visibleMines.length >= 1, "closing wide drawer FLIP-glides visible .mine bubbles in lockstep");
  assert.ok(T.getParkedCount() > 15, "closing wide drawer parks far-offscreen rows during Frame-0 width commit");

  drainGlide();
  assert.equal(getEl("#thread-drawer").classList.contains("is-closing-wide"), false, "close settle clears .is-closing-wide");
  assert.equal(getEl("#super-composer").style.transform, "", "close settle clears #super-composer transform");
  assert.equal(getEl("#super-composer").style.transformOrigin, "", "close settle clears #super-composer transformOrigin");
  for (const m of visibleMines) assert.equal(m.style.transform, "", "close settle clears visible .mine transforms");
  drainPostIdle();
  assert.equal(T.getParkedCount(), 0, "post-glide idle pass unparks all rows");
}

// ─── Test B: Wide File Drawer Close Zero-Jump & Wide Worker Drawer Close Zero-Jump ───
{
  const env = createEnv(1916, 984);
  const { T, getEl, drainGlide, drainPostIdle } = env;
  T.setView("collie");
  T.setUnifiedDrawerWide(true);
  T.setSup({
    entries: [],
    workers: [{ name: "wk-1", kind: "claude", status: "working", pane_id: "w1:p1", task: "Bench" }],
  });
  T.setState({
    agents: [{ pane_id: "w1:p1", name: "wk-1", kind: "claude", status: "working", is_agent: true, cwd: "/tmp" }],
    shells: [], machines: [],
  });

  // File drawer open -> close
  T.showFilePane();
  drainGlide();
  drainPostIdle();
  T.closeFilePane();
  assert.equal(getEl("#v-collie").classList.contains("has-drawer-col-cap"), false, "wide file close must NEVER apply has-drawer-col-cap");
  assert.equal(getEl("#file-view").classList.contains("is-closing-wide"), true, "wide file close preserves wide padding");
  drainGlide();
  assert.equal(getEl("#file-view").classList.contains("is-closing-wide"), false, "file close settle clears .is-closing-wide");
  drainPostIdle();

  // Worker drawer open -> close
  T.openWorkerDrawer({ worker: "wk-1", paneId: "w1:p1" });
  drainGlide();
  drainPostIdle();
  T.closeWorkerDrawer();
  assert.equal(getEl("#v-collie").classList.contains("has-drawer-col-cap"), false, "wide worker close must NEVER apply has-drawer-col-cap");
  assert.equal(getEl("#worker-drawer").classList.contains("is-closing-wide"), true, "wide worker close preserves wide padding");
  drainGlide();
  assert.equal(getEl("#worker-drawer").classList.contains("is-closing-wide"), false, "worker close settle clears .is-closing-wide");
  drainPostIdle();
}

console.log("ALL_DRAWER_CLOSE_JUMP_AND_60FPS_PERF_CONTRACTS_OK");
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("drawer close-jump & 60fps perf test failed: %v\n%s", err, string(out))
	}
	t.Log(string(out))
}
