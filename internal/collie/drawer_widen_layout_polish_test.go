package collie

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestWebDrawerWidenFlipAndWorkerStartupLayout locks the 3 drawer polish contracts:
//   - #t24295: desktop widened drawer splits remaining space after sidebar 50:50 (avail * 0.50, floor 540px, safe minMain).
//   - #t24315/#t24338: pure-GPU zero-reflow FLIP widen/narrow across Worker/Thread/File drawers, right-pinned header chrome,
//     main conversation (.viewer.chatbg + visible .mine bubbles), top actions, and bottom composer (+ reduced-motion).
//   - #t24226: Worker drawer startup optical vertical centering (#wd-thread.is-startup-stage) before first content,
//     plus comfortable top breathing room and centered 680px reading column once transcript flow starts.
func TestWebDrawerWidenFlipAndWorkerStartupLayout(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");

// ─── 1. Static CSS & JS + Demo Sync Contracts ───
for (const [name, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(
    src.includes(".app.has-drawer.is-drawer-widening > .main")
      && src.includes(".app.has-drawer.is-drawer-narrowing > .main")
      && src.includes("overflow: visible;"),
    name + " must keep .main overflow: visible during widen/narrow FLIP glide",
  );
  assert.ok(
    src.includes(".app.has-drawer.is-drawer-widening #v-collie .viewer.chatbg")
      && src.includes("var(--drawer-widen-delta, 0px)"),
    name + " must expand #v-collie .viewer.chatbg padding box by --drawer-widen-delta on widen so translated .mine bubbles never clip",
  );
  assert.ok(
    src.includes(".app.has-drawer.is-drawer-narrowing .side-drawer:not([hidden]):not(.is-closing)")
      && src.includes("var(--drawer-narrow-from"),
    name + " must hold outer drawer width at --drawer-narrow-from during narrow FLIP while locking inner scroll body to final --drawer-w",
  );
  assert.ok(
    src.includes(":is(.sd-head-acts, #wd-interject-btn)")
      && src.includes("backface-visibility: hidden;"),
    name + " must pin right-edge drawer controls cleanly with Safari/WebKit backface-visibility: hidden",
  );
  assert.ok(
    src.includes("--wd-col: 680px;")
      && src.includes("padding: 28px max(20px, calc((100% - var(--wd-col)) / 2)) 28px;")
      && src.includes("padding: 32px max(28px, calc((100% - var(--wd-col, 680px)) / 2)) 32px;")
      && src.includes("padding: 20px 16px 24px;"),
    name + " must give .wd-thread comfortable top breathing room and centered 680px reading column across viewports",
  );
  assert.ok(
    src.includes("#wd-thread.is-startup-stage:not(.asking)::before")
      && src.includes("flex: 0.72 0 0;")
      && src.includes("flex: 1.28 0 0;"),
    name + " must optically center pre-content Worker startup stage via safe flex spacers without affecting .asking",
  );
  assert.ok(
    !/\.side-drawer[^{]*\{[^}]*backdrop-filter/i.test(src),
    name + " must never introduce backdrop-filter on .side-drawer",
  );
}
for (const [name, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  assert.ok(src.includes("Math.round(avail * 0.50)"), name + " drawerWideW must compute 50:50 remaining-space width");
  assert.ok(src.includes("function captureDrawerResizeSnapshot("), name + " must capture pre-write resize snapshot for 0 forced reflows");
  assert.ok(src.includes("function syncWdStartupStage("), name + " must declare syncWdStartupStage");
}

// ─── 2. Runtime VM Harness ───
function createEnv({ width = 1440, height = 900, sideW = 300, reducedMotion = false } = {}) {
  let mockNow = 1000;
  let rafSeq = 0;
  let rafQueue = [];
  let layoutReads = 0;
  const esInstances = [];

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
    let _html = "", _text = "", _offsetW = 300, _clientW = 480;
    const el = {
      id, tagName, localName: tagName.toLowerCase(), nodeType: 1,
      hidden: false, inert: false, disabled: false, value: "", tabIndex: 0,
      title: "", href: "", className: "",
      scrollTop: 0, scrollLeft: 0, clientHeight: height - 100, scrollWidth: 480, scrollHeight: 1600,
      offsetHeight: 48, offsetLeft: 0, offsetParent: {}, isConnected: true,
      dataset: {}, children: [], parentElement: null,
      classList: makeClassList(),
      _qs: {}, _qsa: {}, _rect: null,
      get offsetWidth() { layoutReads++; return _offsetW; },
      set offsetWidth(v) { _offsetW = v; },
      get clientWidth() { layoutReads++; return _clientW; },
      set clientWidth(v) { _clientW = v; },
      style: {
        transform: "", transformOrigin: "", opacity: "", transition: "", width: "", height: "", willChange: "", overflowAnchor: "",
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
        const e = { type, target: el, currentTarget: el, detail: 1, preventDefault() {}, stopPropagation() {}, composedPath: () => [el], ...ev };
        for (const fn of [...(listeners.get(type) || [])]) fn(e);
        return e;
      },
      querySelector: (sel) => {
        if (el._qs[sel]) return el._qs[sel];
        if (sel === ".thread-skel" || sel === ".wd-startup-note" || sel === ".wd-startup-fallback" || sel.includes("is-task-fold") || sel.includes("wd-startup-term")) return null;
        const c = makeEl(id + ":" + sel);
        el._qs[sel] = c;
        return c;
      },
      querySelectorAll: (sel) => el._qsa[sel] || [],
      closest: () => null,
      contains: (n) => n === el,
      focus: () => {},
      blur: () => {},
      setPointerCapture: () => {},
      append: (...xs) => xs.forEach((x) => { if (x && typeof x === "object") { x.parentElement = el; el.children.push(x); } }),
      appendChild: (c) => { c.parentElement = el; el.children.push(c); return c; },
      remove: () => {},
      matches: () => false,
      getBoundingClientRect: () => {
        layoutReads++;
        if (el._rect) return el._rect;
        return { top: 0, bottom: el.clientHeight, left: 0, right: _clientW, width: _clientW, height: el.clientHeight };
      },
    };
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
    f._qs[".td-cbox"] = makeEl(formSel + " .td-cbox");
  }
  getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
  getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");
  for (const hiddenId of ["#file-view", "#file-scrim", "#thread-drawer", "#thread-scrim", "#worker-drawer", "#worker-scrim", "#wd-live", "#wd-gone", "#wd-composer"]) {
    getEl(hiddenId).hidden = true;
  }
  getEl("#wd-peek-foot").hidden = false;
  getEl(".side").offsetWidth = sideW;

  const scroller = getEl("#v-collie .viewer");
  scroller.offsetWidth = width - sideW;
  scroller.clientWidth = width - sideW;
  scroller.clientHeight = height - 100;
  scroller.scrollHeight = 1600;
  scroller.scrollTop = 800;
  scroller._rect = { top: 60, bottom: height - 90, left: sideW, right: width, width: width - sideW, height: height - 150 };
  getEl("#v-collie")._qs[".viewer"] = scroller;
  getEl("#v-collie")._qs[".d-head-acts"] = getEl("#v-collie .d-head-acts");
  getEl("#super-thread").parentElement = scroller;

  // Populate #super-thread with a visible .say and a visible .mine bubble
  const sayNode = makeEl("msg-say");
  sayNode.classList.add("say");
  sayNode._rect = { top: 120, bottom: 260, left: sideW + 20, right: width - 20, width: 400, height: 140 };
  const mineNode = makeEl("msg-mine");
  mineNode.classList.add("mine");
  mineNode._rect = { top: 280, bottom: 340, left: sideW + 200, right: width - 20, width: 220, height: 60 };
  getEl("#super-thread").appendChild(sayNode);
  getEl("#super-thread").appendChild(mineNode);

  const storage = new Map();
  const ctx = {
    console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
    setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
    requestAnimationFrame: (fn) => { const id = ++rafSeq; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame: (id) => { rafQueue = rafQueue.filter((r) => r.id !== id); },
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
    history: { state: null, pushState() {}, replaceState() {}, back() {} },
    navigator: { platform: "MacIntel", language: "zh-CN", languages: ["zh-CN"], clipboard: { writeText: async () => {} } },
    isSecureContext: true, innerWidth: width, innerHeight: height,
    visualViewport: { height, offsetTop: 0, addEventListener() {} },
    CSS: { escape: (s) => String(s), supports: () => true },
    HTMLDialogElement: { prototype: {} },
    Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
    crypto: { randomUUID: () => "widen-flip-uuid" },
    performance: { now: () => mockNow },
    Event: class Event { constructor(t) { this.type = t; } },
    CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    EventSource: class {
      constructor(url) { this.url = String(url); this._ls = new Map(); esInstances.push(this); }
      addEventListener(t, fn) { if (!this._ls.has(t)) this._ls.set(t, []); this._ls.get(t).push(fn); }
      emit(t, payload) {
        const data = typeof payload === "string" ? payload : JSON.stringify(payload);
        for (const fn of [...(this._ls.get(t) || [])]) fn({ type: t, data });
      }
      close() { this.closed = true; }
    },
    Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    matchMedia: (q) => ({
      matches: q.includes("prefers-reduced-motion: reduce")
        ? !!reducedMotion
        : (q.includes("min-width: 1px") || (q.includes("min-width: 1281px") && ctx.innerWidth >= 1281) || q.includes("hover: hover") || q.includes("pointer: fine")),
      addEventListener() {},
    }),
    getComputedStyle: (el) => ({ getPropertyValue: (k) => el?.style?.getPropertyValue?.(k) || "" }),
    getSelection: () => ({ isCollapsed: true, toString: () => "" }),
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    fetch: async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) }),
    document: {
      documentElement: makeEl("html", "HTML"),
      head: makeEl("head", "HEAD"),
      body: makeEl("body", "BODY"),
      hidden: false,
      hasFocus: () => true,
      createElement: (tag) => makeEl("", tag),
      createDocumentFragment: () => makeEl("frag", "FRAGMENT"),
      getElementById: (id) => getEl("#" + id),
      querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
      querySelectorAll: () => [],
      addEventListener() {}, removeEventListener() {},
    },
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;

  vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
  ctx.CollieI18n.setLang("zh", { persist: false, notify: false });
  const marker = "  boot();\n})();";
  const expose = [
    "  globalThis.__t = {",
    "    setView: (v) => { view = v; },",
    "    setState: (s) => { state = s; },",
    "    setSup: (s) => { sup = normSup(s); },",
    "    drawerAvail, drawerDefaultW, drawerWideW, drawerGripWideCut, unifiedDrawerW, setUnifiedDrawerWide,",
    "    openWorkerDrawer, closeWorkerDrawer, showFilePane, closeFilePane, openThreadDrawer, closeThreadDrawer,",
    "    renderStartupPlaceholder, renderPlainShellFallback, drawThread, isLayoutGliding, finishDrawerGlide,",
    "    setThreadWide, store,",
    "  };",
    "})();",
  ].join("\n");
  vm.runInNewContext(appSrc.replace(marker, expose), ctx, { filename: "web/app.js" });

  function stepRaf(dtMs) {
    mockNow += dtMs;
    const batch = rafQueue.splice(0, rafQueue.length);
    for (const r of batch) r.fn(mockNow);
  }
  function drainGlide() {
    let guard = 0;
    while (ctx.__t.isLayoutGliding() && guard++ < 40) stepRaf(16.67);
  }
  function parseTx(tr) {
    const m = String(tr || "").match(/translate3d\(\s*([+-]?\d+(?:\.\d+)?)px/);
    return m ? parseFloat(m[1]) : 0;
  }
  function parseSx(tr) {
    const m = String(tr || "").match(/scaleX\(\s*([+-]?\d+(?:\.\d+)?)\s*\)/);
    return m ? parseFloat(m[1]) : 1;
  }
  return {
    ctx, T: ctx.__t, getEl, scroller, mineNode, esInstances, stepRaf, drainGlide, parseTx, parseSx,
    getLayoutReads: () => layoutReads,
    resetLayoutReads: () => { layoutReads = 0; },
  };
}

// ─── 2a. #t24295: Remaining-space 50:50 split (expanded + collapsed sidebar) ───
{
  const E = createEnv({ width: 1440, sideW: 300 });
  for (const [vw, collapsed, sideW, wantWide] of [
    [1281, false, 300, 540],
    [1360, false, 300, 540],
    [1400, false, 300, 550],
    [1440, false, 300, 570],
    [1512, false, 300, 606],
    [1600, false, 300, 650],
    [1728, false, 300, 714],
    [1920, false, 300, 810],
    [2560, false, 300, 1130],
    [1281, true, 54, 614],
    [1440, true, 54, 693],
    [1600, true, 54, 773],
    [1920, true, 54, 933],
  ]) {
    E.ctx.innerWidth = vw;
    E.getEl("#app").classList.toggle("side-collapsed", collapsed);
    E.getEl(".side").offsetWidth = sideW;
    const avail = vw - sideW;
    const wide = E.T.drawerWideW();
    assert.equal(wide, wantWide, vw + "px (collapsed=" + collapsed + ") drawerWideW");
    assert.ok(avail - wide >= 320, vw + "px preserves safe minMain");
    assert.ok(E.T.drawerGripWideCut() < wide, vw + "px grip wide threshold stays below drawerWideW");
    if (avail * 0.5 >= 540) {
      assert.ok(Math.abs((avail - wide) - wide) <= 1, vw + "px achieves exact 50:50 split");
    }
  }
}

// ─── 2b. #t24315/#t24338: Pure-GPU FLIP widen & narrow at 1440px, 1920px, 2560px ───
for (const [vw, defW, wideW, expectChatFrom, expectMineDelta, expectCompScale] of [
  [1440, 490, 570, 0, 80, true],
  [1920, 540, 810, 80, 110, true],
  [2560, 540, 1130, 295, 0, false],
]) {
  const E = createEnv({ width: vw, sideW: 300 });
  E.T.setView("collie");
  E.T.setState({
    agents: [{ pane_id: "w1:p1", name: "wk-flip", kind: "claude", status: "working", is_agent: true, cwd: "/work/repo" }],
    shells: [],
    machines: [],
  });
  E.T.setSup({
    router: { status: "idle", alive: true },
    workers: [{ name: "wk-flip", pane_id: "w1:p1", kind: "claude", status: "working", task: "Test FLIP glide" }],
    entries: [],
  });
  E.T.openWorkerDrawer({ worker: "wk-flip", immediate: true });
  E.drainGlide();

  const appEl = E.getEl("#app");
  const wdDrawer = E.getEl("#worker-drawer");
  const wdActs = wdDrawer.querySelector(".sd-head-acts");
  const interjectBtn = E.getEl("#wd-interject-btn");
  const headActs = E.getEl("#v-collie .d-head-acts");
  const compEl = E.getEl("#super-composer");
  const wdWiden = E.getEl("#wd-widen");
  const delta = wideW - defW;

  // Widen click -> enters .is-drawer-widening with exact Frame-0 FLIP geometry
  wdWiden.dispatch("click", { detail: 1 });
  assert.equal(appEl.classList.contains("is-drawer-widening"), true, vw + " widen stages is-drawer-widening");
  assert.equal(appEl.style.getPropertyValue("--drawer-w"), wideW + "px", vw + " widen commits final --drawer-w on Frame 0");
  assert.equal(appEl.style.getPropertyValue("--drawer-widen-delta"), delta + "px", vw + " widen sets --drawer-widen-delta");
  assert.equal(E.parseTx(wdDrawer.style.transform), delta, vw + " widen drawer starts at +deltaW");
  assert.equal(E.parseTx(wdActs.style.transform), -delta, vw + " widen drawer .sd-head-acts counter-translates -deltaW (0px viewport drift)");
  assert.equal(E.parseTx(interjectBtn.style.transform), -delta, vw + " widen #wd-interject-btn counter-translates -deltaW");
  assert.equal(E.parseTx(headActs.style.transform), delta, vw + " widen main .d-head-acts starts at +deltaW");
  assert.equal(E.parseTx(compEl.style.transform), delta / 2, vw + " widen #super-composer starts at exact center shift +deltaW/2");
  if (expectCompScale) {
    assert.ok(E.parseSx(compEl.style.transform) > 1.05, vw + " widen #super-composer FLIP scales from wider compW");
  } else {
    assert.equal(E.parseSx(compEl.style.transform), 1, vw + " widen #super-composer stays pure translate3d when compW unchanged");
  }
  if (expectChatFrom > 0) {
    assert.equal(E.parseTx(E.scroller.style.transform), expectChatFrom, vw + " widen .viewer.chatbg starts at exact dLeft");
  }
  if (expectMineDelta > 0) {
    assert.equal(E.parseTx(E.mineNode.style.transform), expectMineDelta, vw + " widen visible .mine starts at exact dRight-dLeft");
  }

  // Mid-glide frames stay strictly monotonic & right-pinned chrome stays locked (dx + actsX === 0)
  let prevDx = E.parseTx(wdDrawer.style.transform);
  let frames = 0;
  while (E.T.isLayoutGliding() && frames < 40) {
    E.stepRaf(16.67);
    if (!E.T.isLayoutGliding()) break;
    frames++;
    const dx = E.parseTx(wdDrawer.style.transform);
    const ax = E.parseTx(wdActs.style.transform);
    assert.ok(dx <= prevDx + 0.01, vw + " widen drawer dx glides monotonically left");
    assert.ok(Math.abs(dx + ax) < 0.05, vw + " widen drawer right-pinned buttons stay frozen at viewport edge");
    prevDx = dx;
  }
  assert.ok(frames >= 8, vw + " widen rendered multiple smooth rAF frames (" + frames + ")");
  assert.equal(appEl.classList.contains("is-drawer-widening"), false, vw + " widen cleanup removes is-drawer-widening");
  assert.equal(wdDrawer.style.transform, "", vw + " widen cleanup clears drawer transform");
  assert.equal(wdActs.style.transform, "", vw + " widen cleanup clears .sd-head-acts transform");
  assert.equal(compEl.style.transform, "", vw + " widen cleanup clears #super-composer transform");
  assert.equal(E.scroller.style.transform, "", vw + " widen cleanup clears .viewer.chatbg transform");
  assert.equal(E.mineNode.style.transform, "", vw + " widen cleanup clears .mine transform");
  assert.equal(E.getEl("#super-thread").style.opacity, "", vw + " widen cleanup clears #super-thread opacity");

  // Narrow click -> enters .is-drawer-narrowing with exact Frame-0 FLIP geometry & zero offscreen jump
  wdWiden.dispatch("click", { detail: 1 });
  assert.equal(appEl.classList.contains("is-drawer-narrowing"), true, vw + " narrow stages is-drawer-narrowing");
  assert.equal(appEl.style.getPropertyValue("--drawer-w"), defW + "px", vw + " narrow commits final --drawer-w on Frame 0");
  assert.equal(appEl.style.getPropertyValue("--drawer-narrow-from"), wideW + "px", vw + " narrow sets --drawer-narrow-from");
  assert.equal(E.parseTx(wdDrawer.style.transform), 0, vw + " narrow drawer starts at 0px");
  assert.equal(E.parseTx(wdActs.style.transform), 0, vw + " narrow .sd-head-acts starts at 0px");
  assert.equal(E.parseTx(headActs.style.transform), -delta, vw + " narrow main .d-head-acts starts at -deltaW");
  assert.equal(E.parseTx(compEl.style.transform), -delta / 2, vw + " narrow #super-composer starts at exact center shift -deltaW/2");
  if (expectCompScale) {
    assert.ok(E.parseSx(compEl.style.transform) < 0.95, vw + " narrow #super-composer FLIP scales from narrower compW");
  } else {
    assert.equal(E.parseSx(compEl.style.transform), 1, vw + " narrow #super-composer stays pure translate3d when compW unchanged");
  }
  if (expectChatFrom > 0) {
    assert.equal(E.parseTx(E.scroller.style.transform), -expectChatFrom, vw + " narrow .viewer.chatbg starts at exact -dLeft");
  }
  if (expectMineDelta > 0) {
    assert.equal(E.parseTx(E.mineNode.style.transform), -expectMineDelta, vw + " narrow visible .mine starts at exact -(dRight-dLeft)");
  }

  let prevNDx = E.parseTx(wdDrawer.style.transform);
  let nFrames = 0;
  while (E.T.isLayoutGliding() && nFrames < 40) {
    E.stepRaf(16.67);
    if (!E.T.isLayoutGliding()) break;
    nFrames++;
    const dx = E.parseTx(wdDrawer.style.transform);
    const ax = E.parseTx(wdActs.style.transform);
    assert.ok(dx >= prevNDx - 0.01, vw + " narrow drawer dx glides monotonically right");
    assert.ok(Math.abs(dx + ax) < 0.05, vw + " narrow drawer right-pinned buttons stay frozen at viewport edge");
    prevNDx = dx;
  }
  assert.ok(nFrames >= 8, vw + " narrow rendered multiple smooth rAF frames (" + nFrames + ")");
  assert.equal(appEl.classList.contains("is-drawer-narrowing"), false, vw + " narrow cleanup removes is-drawer-narrowing");
  assert.equal(wdDrawer.style.transform, "", vw + " narrow cleanup clears drawer transform");
  assert.equal(wdActs.style.transform, "", vw + " narrow cleanup clears .sd-head-acts transform");
  assert.equal(compEl.style.transform, "", vw + " narrow cleanup clears #super-composer transform");
}

// ─── 2c. Rapid mid-flight toggle & prefers-reduced-motion: reduce ───
{
  const E = createEnv({ width: 1440, sideW: 300 });
  E.T.setView("collie");
  E.T.setState({ agents: [{ pane_id: "w1:p1", name: "wk-flip", kind: "claude", status: "working", is_agent: true }], shells: [], machines: [] });
  E.T.setSup({ router: { status: "idle", alive: true }, workers: [{ name: "wk-flip", pane_id: "w1:p1", kind: "claude", status: "working", task: "Rapid" }], entries: [] });
  E.T.openWorkerDrawer({ worker: "wk-flip", immediate: true });
  E.drainGlide();
  const wdWiden = E.getEl("#wd-widen");
  wdWiden.dispatch("click", { detail: 1 });
  E.stepRaf(16.67);
  E.stepRaf(16.67);
  assert.equal(E.getEl("#app").classList.contains("is-drawer-widening"), true);
  // Reverse mid-flight
  wdWiden.dispatch("click", { detail: 1 });
  assert.equal(E.getEl("#app").classList.contains("is-drawer-widening"), false, "mid-flight reverse clears prior widening class");
  assert.equal(E.getEl("#app").classList.contains("is-drawer-narrowing"), true, "mid-flight reverse enters narrowing cleanly");
  E.drainGlide();
  assert.equal(E.getEl("#app").classList.contains("is-drawer-narrowing"), false);
  assert.equal(E.getEl("#app").style.getPropertyValue("--drawer-w"), "490px");

  // File drawer & Thread drawer widen toggles also use FLIP cleanly
  E.T.showFilePane({ immediate: true });
  E.getEl("#fv-widen").dispatch("click", { detail: 1 });
  assert.equal(E.getEl("#app").classList.contains("is-drawer-widening"), true, "file drawer widen uses is-drawer-widening");
  assert.equal(E.getEl("#app").style.getPropertyValue("--drawer-w"), "570px");
  E.drainGlide();
  assert.equal(E.getEl("#app").classList.contains("is-drawer-widening"), false);
}
{
  const E = createEnv({ width: 1440, sideW: 300, reducedMotion: true });
  E.T.setView("collie");
  E.T.setState({ agents: [{ pane_id: "w1:p1", name: "wk-rm", kind: "claude", status: "working", is_agent: true }], shells: [], machines: [] });
  E.T.setSup({ router: { status: "idle", alive: true }, workers: [{ name: "wk-rm", pane_id: "w1:p1", kind: "claude", status: "working", task: "RM" }], entries: [] });
  E.T.openWorkerDrawer({ worker: "wk-rm", immediate: true });
  E.getEl("#wd-widen").dispatch("click", { detail: 1 });
  assert.equal(E.getEl("#app").style.getPropertyValue("--drawer-w"), "570px", "reduced-motion still updates width immediately");
  assert.equal(E.getEl("#app").classList.contains("is-drawer-widening"), false, "reduced-motion never enters widening glide");
  assert.equal(E.T.isLayoutGliding(), false, "reduced-motion runs zero rAF glide");
  assert.equal(E.getEl("#worker-drawer").style.transform, "", "reduced-motion leaves zero inline transform");
}

// ─── 2d. #t24226: Worker startup optical vertical centering lifecycle ───
{
  const E = createEnv({ width: 1440, sideW: 300 });
  E.T.setView("collie");
  E.T.setState({
    agents: [{ pane_id: "w2:p1", name: "wk-boot", kind: "claude", status: "starting", is_agent: true, cwd: "/work/repo" }],
    shells: [],
    machines: [],
  });
  E.T.setSup({
    router: { status: "idle", alive: true },
    workers: [{ name: "wk-boot", pane_id: "w2:p1", kind: "claude", status: "starting", task: "Check drawer startup centering", ended: false }],
    entries: [],
  });
  E.T.openWorkerDrawer({ worker: "wk-boot", immediate: true });
  const wdThread = E.getEl("#wd-thread");
  const es = E.esInstances[E.esInstances.length - 1];

  // 1) Startup placeholder (brief + startup rail) -> centered
  es.emit("meta", { kind: "claude", status: "starting", structured: false });
  assert.equal(wdThread.classList.contains("is-startup-stage"), true, "booting placeholder with task brief enables is-startup-stage");

  // 2) Solo startup placeholder (no brief) -> centered
  E.T.renderStartupPlaceholder(wdThread, "");
  assert.equal(wdThread.classList.contains("is-startup-stage"), true, "solo booting placeholder enables is-startup-stage");

  // 3) User-only transcript [user] awaiting first progress -> still centered
  es.emit("reset", {});
  es.emit("patch", { base: 0, from: 0, msgs: [{ kind: "user", turn_id: "t1", text: "Check drawer startup centering" }] });
  assert.equal(wdThread.classList.contains("is-startup-stage"), true, "user-only transcript before first step keeps is-startup-stage");

  // 4) First real step/reply arrives -> immediately top-aligned (zero drift)
  es.emit("patch", {
    base: 0,
    from: 1,
    msgs: [{ kind: "tool", turn_id: "t1", step_id: "s1", name: "Read", category: "read", input: "web/index.html", status: "running" }],
  });
  assert.equal(wdThread.classList.contains("is-startup-stage"), false, "first real CoT step clears is-startup-stage immediately for top-aligned zero-drift flow");

  // 5) Plain shell fallback & close reset never leave is-startup-stage dangling
  E.T.renderStartupPlaceholder(wdThread, "Check");
  assert.equal(wdThread.classList.contains("is-startup-stage"), true);
  E.T.renderPlainShellFallback(wdThread, "zsh% ls");
  assert.equal(wdThread.classList.contains("is-startup-stage"), false, "plain shell fallback clears is-startup-stage");

  E.T.renderStartupPlaceholder(wdThread, "Check");
  E.T.closeWorkerDrawer({ immediate: true });
  assert.equal(wdThread.classList.contains("is-startup-stage"), false, "closing drawer clears is-startup-stage");
}

console.log("OK: drawer 50:50 widen, GPU FLIP glide, and worker startup centering contracts passed");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("drawer widen FLIP & worker startup layout contract test failed: %v\n%s", err, string(out))
	}
	t.Logf("%s", string(out))
}
