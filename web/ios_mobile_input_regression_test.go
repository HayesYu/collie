package web

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestIOSMobileInputRegressions guards against the 3 iPhone mobile composer regressions:
//  1. Portrait soft keyboard (e.g. 390x400 / 390x340 / 430x410 with resizes-content)
//     must not match the ultra-short touch landscape single-row capsule media query.
//  2. .cbox > .re-draft and .cbox > .files in ultra-short touch landscape must clear
//     horizontal margins and stay border-box min-width: 0 so the close button never
//     overflows the right edge; portrait .re-draft keeps clean inset alignment.
//  3. Narrow iOS form accessory bar / small bottom toolbar (24px < fh - visH <= 100px)
//     must keep #app at real visualViewport.height instead of pulling back to fh on
//     blur watchdogs or staleVVUntilNextFocus, while full dismiss and iPadOS contracts hold.
func TestIOSMobileInputRegressions(t *testing.T) {
	t.Parallel()

	jsTest := `
const fs = require("fs");
const path = require("path");
const vm = require("vm");
const assert = require("assert/strict");

const rootDir = process.argv[1];
const bundle = require(path.resolve(rootDir, "scripts/web-bundle.cjs"));
const webCSS = bundle.readWebAppCSS(rootDir);
const demoCSS = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.css"), "utf8");
const webJS = bundle.readWebAppJS(rootDir);
const demoJS = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.js"), "utf8");

function stripComments(src) {
  return src.replace(/\/\*[\s\S]*?\*\//g, "");
}

function extractMediaBlocks(css) {
  const clean = stripComments(css);
  const blocks = [];
  const re = /@media\s*([^{]+)\{/g;
  let m;
  while ((m = re.exec(clean)) !== null) {
    const query = m[1].trim().replace(/\s+/g, " ");
    let depth = 1;
    let i = m.index + m[0].length;
    const start = i;
    while (i < clean.length && depth > 0) {
      if (clean[i] === "{") depth++;
      else if (clean[i] === "}") depth--;
      i++;
    }
    blocks.push({ query, body: clean.slice(start, i - 1) });
  }
  return blocks;
}

function matchesMediaQuery(query, env) {
  return query.split(",").some((branch) => {
    const conds = [...branch.matchAll(/\(([^)]+)\)/g)].map((x) => x[1].trim());
    return conds.every((cond) => {
      const [rawKey, rawVal] = cond.split(":").map((s) => s.trim());
      if (rawKey === "min-width") return env.w >= parseFloat(rawVal);
      if (rawKey === "max-width") return env.w <= parseFloat(rawVal);
      if (rawKey === "min-height") return env.h >= parseFloat(rawVal);
      if (rawKey === "max-height") return env.h <= parseFloat(rawVal);
      if (rawKey === "orientation") return rawVal === (env.w > env.h ? "landscape" : "portrait");
      if (rawKey === "pointer") return rawVal === env.pointer;
      if (rawKey === "any-pointer") return rawVal === env.pointer;
      return true;
    });
  });
}

// ─── 1 & 2. CSS Media Query Isolation + .re-draft / .files Zero-Overflow Contracts ───
for (const [label, css] of [["web/app.css", webCSS], ["docs/demo/app.css", demoCSS]]) {
  const blocks = extractMediaBlocks(css);
  const capsuleBlocks = blocks.filter((b) =>
    b.body.includes(".app.is-kb-open #super-composer .cbox") && b.body.includes("flex-direction: row")
  );
  assert.equal(capsuleBlocks.length, 1, label + ": expected exactly 1 single-row .cbox capsule media block");
  const capsule = capsuleBlocks[0];

  assert.ok(capsule.query.includes("(orientation: landscape)"), label + ": capsule media query must require (orientation: landscape)");
  assert.ok(capsule.query.includes("(max-height: 440px)"), label + ": capsule media query must cap max-height: 440px");
  assert.ok(capsule.query.includes("(pointer: coarse)"), label + ": capsule media query must require pointer: coarse");

  // Portrait iPhone keyboard viewports must NEVER trigger the ultra-short landscape capsule.
  for (const vp of [
    { name: "iPhone 15 portrait + kb (390x400)", w: 390, h: 400, pointer: "coarse" },
    { name: "iPhone 15 portrait + Safari bar + kb (390x340)", w: 390, h: 340, pointer: "coarse" },
    { name: "iPhone Pro Max portrait + kb (430x410)", w: 430, h: 410, pointer: "coarse" },
    { name: "iPhone 16 Pro Max portrait + kb (440x420)", w: 440, h: 420, pointer: "coarse" },
    { name: "Foldable outer portrait + kb (382x280)", w: 382, h: 280, pointer: "coarse" },
    { name: "Desktop short fine-pointer window (667x375)", w: 667, h: 375, pointer: "fine" },
  ]) {
    assert.equal(matchesMediaQuery(capsule.query, vp), false, label + ": must NOT match " + vp.name);
  }

  // True ultra-short touch landscape devices MUST still match.
  for (const vp of [
    { name: "Folded ultra-short landscape (594x368)", w: 594, h: 368, pointer: "coarse" },
    { name: "iPhone SE landscape (667x375)", w: 667, h: 375, pointer: "coarse" },
    { name: "iPhone 15 landscape (844x390)", w: 844, h: 390, pointer: "coarse" },
  ]) {
    assert.equal(matchesMediaQuery(capsule.query, vp), true, label + ": must match " + vp.name);
  }

  // .re-draft and .files inside the ultra-short landscape capsule must have 0px horizontal margin overflow.
  const reDraftRuleRe = /\.app\.is-kb-open\s+#super-composer\s+\.cbox\s*>\s*\.re-draft,\s*\.app\.is-kb-open\s+#super-composer\s+\.cbox\s*>\s*\.files\s*\{([^}]+)\}/;
  const rm = reDraftRuleRe.exec(capsule.body);
  assert.ok(rm, label + ": capsule block must style .cbox > .re-draft and .cbox > .files");
  const decls = rm[1];
  for (const want of ["flex: 1 0 100%;", "order: 0;", "margin: 2px 0 0;", "min-width: 0;", "box-sizing: border-box;"]) {
    assert.ok(decls.includes(want), label + ": landscape .re-draft/.files rule missing " + want);
  }
  const marginMatch = /margin:\s*([^;]+);/.exec(decls);
  assert.ok(marginMatch, label + ": explicit margin override present on landscape .re-draft/.files");
  const mParts = marginMatch[1].trim().split(/\s+/);
  const ml = parseFloat(mParts[3] ?? mParts[1] ?? "0");
  const mr = parseFloat(mParts[1] ?? "0");
  assert.equal(ml, 0, label + ": landscape .re-draft margin-left must be 0px (no right overflow)");
  assert.equal(mr, 0, label + ": landscape .re-draft margin-right must be 0px (no right overflow)");

  // Portrait normal .re-draft retains clean 12px side margin and flex-1 truncated text before 24px close button.
  const clean = stripComments(css);
  assert.ok(
    clean.includes(".re-draft { display: flex; align-items: center; gap: 6px; margin: 10px 12px 0; padding-left: 8px; border-left: 2px solid var(--line-2); font-size: 12px; line-height: 18px; color: var(--fg-3); min-width: 0; }"),
    label + ": base .re-draft retains balanced 12px side margins and min-width: 0",
  );
  assert.ok(
    clean.includes(".re-draft .re-t { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }"),
    label + ": .re-draft .re-t retains flex: 1 ellipsis truncation",
  );
  assert.ok(
    clean.includes(".re-draft button { position: relative; flex: none; border: 0; background: none; color: var(--fg-3); font-size: 15px; line-height: 1; min-block-size: 24px; min-inline-size: 24px;"),
    label + ": .re-draft close button keeps flex: none 24px alignment",
  );
}

// ─── 3. Runtime VM: 24-100px iOS Form Accessory Bar Viewport Respect + Full Dismiss + iPadOS Contract ───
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

for (const [label, appSrc] of [["web/app.js", webJS], ["docs/demo/app.js", demoJS]]) {
  let nowMs = 8000;
  let timerSeq = 1;
  const timers = new Map();
  const rafs = [];
  const docListeners = new Map();
  const winListeners = new Map();

  function makeEl(id = "", tagName = "DIV") {
    const listeners = new Map(), attrs = new Map(), styles = new Map();
    let _height = "";
    const el = {
      id, tagName, localName: tagName.toLowerCase(), nodeType: 1,
      type: tagName === "INPUT" ? "text" : "",
      hidden: false, inert: false, disabled: false, readOnly: false, value: "", open: false, tabIndex: 0,
      textContent: "", innerHTML: "", className: "", title: "", href: "",
      scrollTop: 0, scrollHeight: 1600, clientHeight: 620, scrollWidth: 390, clientWidth: 390,
      offsetParent: {}, isConnected: true, children: [], dataset: {},
      classList: makeClassList(),
      _qs: {}, _qsa: {},
      style: {
        transform: "", opacity: "", transition: "", width: "", marginBottom: "", willChange: "",
        get height() { return _height; },
        set height(v) { _height = String(v); },
        setProperty(k, v) { styles.set(k, String(v)); },
        getPropertyValue(k) { return styles.get(k) || ""; },
        removeProperty(k) { styles.delete(k); },
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
      removeEventListener(t, fn) { const l = listeners.get(t); if (l) listeners.set(t, l.filter((f) => f !== fn)); },
      querySelector(s) { return el._qs[s] || getEl(s); },
      querySelectorAll(s) { return el._qsa[s] || []; },
      closest() { return null; },
      contains(n) { return n === el; },
      matches(s) {
        if (tagName === "TEXTAREA") return /textarea/i.test(s);
        if (tagName === "INPUT") return /input/i.test(s);
        return false;
      },
      focus() { doc.activeElement = el; },
      blur() { if (doc.activeElement === el) doc.activeElement = bodyEl; },
      append() {}, appendChild(c) { el.children.push(c); c.parentElement = el; return c; },
      removeChild(c) { return c; }, replaceChildren() {}, getAnimations() { return []; },
      getBoundingClientRect() { return { top: 0, left: 0, right: el.clientWidth, bottom: el.clientHeight, width: el.clientWidth, height: el.clientHeight }; },
    };
    for (const k of ["parentNode", "parentElement"]) {
      Object.defineProperty(el, k, { value: null, writable: true, enumerable: false, configurable: true });
    }
    return el;
  }

  const bySel = new Map();
  function getEl(sel) {
    if (!bySel.has(sel)) {
      const id = sel.startsWith("#") ? sel.slice(1) : sel;
      const tag = id.endsWith("-input") || id === "input" ? "TEXTAREA" : "DIV";
      const el = makeEl(id, tag);
      el.parentElement = makeEl(id + ":parent");
      bySel.set(sel, el);
    }
    return bySel.get(sel);
  }
  for (const sel of [
    "#app", ".side", "#side-full", "#side-rail", "#side-scrim", ".main", "#v-collie",
    "#super-thread", "#super-composer", "#super-input", "#super-jump", "#super-jump-badge",
    "#pending-wrap", "#pending-bar", "#pending-list", "#file-view", "#thread-drawer",
    "#worker-drawer", "#notes-pane", "#super-search", "#quota-popover", "#login", "#toasts",
  ]) getEl(sel);

  const appEl = getEl("#app");
  const mainEl = getEl(".main");
  const superInput = getEl("#super-input");
  const quotaPop = getEl("#quota-popover");
  getEl("#file-view").hidden = true;
  getEl("#thread-drawer").hidden = true;
  getEl("#worker-drawer").hidden = true;
  getEl("#super-search").hidden = true;

  const fakeVV = {
    width: 390, height: 844, offsetTop: 0, scale: 1,
    _l: new Map(),
    addEventListener(t, fn) { if (!this._l.has(t)) this._l.set(t, []); this._l.get(t).push(fn); },
    dispatch(t) { for (const fn of [...(this._l.get(t) || [])]) fn({ type: t }); },
  };
  const rootEl = makeEl("html", "HTML");
  const bodyEl = makeEl("body", "BODY");
  const doc = {
    documentElement: rootEl, body: bodyEl, hidden: false, activeElement: bodyEl, visibilityState: "visible",
    hasFocus: () => true,
    querySelector: (s) => (s === "dialog[open]" ? null : getEl(s)),
    querySelectorAll: () => [],
    getElementById: (id) => getEl("#" + id),
    createElement: (t) => makeEl("", t.toUpperCase()),
    createTextNode: (t) => ({ nodeType: 3, textContent: String(t) }),
    addEventListener: (t, fn) => { if (!docListeners.has(t)) docListeners.set(t, []); docListeners.get(t).push(fn); },
    removeEventListener: () => {},
    dispatchEvent: () => {},
    dispatch: (t, ev = {}) => { for (const fn of [...(docListeners.get(t) || [])]) fn({ type: t, target: doc.activeElement || bodyEl, ...ev }); },
  };

  const ctx = {
    console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, Array, Object, String, Number, Boolean, RegExp, Error, Promise, URL, URLSearchParams,
    document: doc,
    innerWidth: 390, innerHeight: 844, scrollY: 0, scrollX: 0, pageYOffset: 0, devicePixelRatio: 3,
    visualViewport: fakeVV,
    navigator: { userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1", platform: "iPhone", maxTouchPoints: 5, language: "zh-CN", languages: ["zh-CN"] },
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", pathname: "/", search: "", href: "http://127.0.0.1:7788/#/collie" },
    history: { state: {}, replaceState() {}, pushState() {}, back() {} },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: (q) => ({
      matches: (q.includes("pointer: coarse") || q.includes("hover: none")) ? true
        : q.includes("max-width: 760px") ? ctx.innerWidth <= 760
        : q.includes("max-width: 1000px") ? ctx.innerWidth <= 1000
        : false,
      addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    }),
    getComputedStyle: () => ({ getPropertyValue: () => "0px", paddingLeft: "0", paddingRight: "0" }),
    performance: { now: () => nowMs },
    requestAnimationFrame: (fn) => { const id = timerSeq++; rafs.push({ id, fn }); return id; },
    cancelAnimationFrame: (id) => { const i = rafs.findIndex((r) => r.id === id); if (i >= 0) rafs.splice(i, 1); },
    setTimeout: (fn, ms = 0) => { const id = timerSeq++; timers.set(id, { fn, due: nowMs + Math.max(0, ms) }); return id; },
    clearTimeout: (id) => { timers.delete(id); },
    setInterval: () => timerSeq++, clearInterval: () => {},
    addEventListener: (t, fn) => { if (!winListeners.has(t)) winListeners.set(t, []); winListeners.get(t).push(fn); },
    removeEventListener: () => {},
    dispatchEvent: (ev) => { for (const fn of [...(winListeners.get(ev.type) || [])]) fn(ev); },
    scrollTo: (x, y) => { ctx.scrollX = x; ctx.scrollY = y; },
    fetch: () => new Promise(() => {}),
    EventSource: class { constructor() { this.readyState = 1; } addEventListener() {} close() { this.readyState = 2; } },
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    CSS: { escape: (s) => String(s), supports: () => false },
    Event: class { constructor(t) { this.type = t; } },
    HTMLElement: { prototype: {} },
    HTMLDialogElement: { prototype: {} },
  };
  ctx.window = ctx; ctx.self = ctx; ctx.globalThis = ctx;

  const probe =
    "\nwindow.__IOS_BAR = {\n" +
    "  setVH, forceResetStuckViewport,\n" +
    "  getState: () => ({ lastVHNum, lastFH, lastKbBottom, lastIsKbOpen, staleVV: staleVVUntilNextFocus }),\n" +
    "  setView: (v) => { view = v; },\n" +
    "};\n";
  const patched = appSrc.replace(/\}\)\(\);\s*$/, probe + "})();\n");
  vm.runInNewContext(patched, ctx, { filename: label });
  const T = ctx.__IOS_BAR;
  T.setView("collie");

  const flushRAF = (dt = 16) => { nowMs += dt; const batch = rafs.splice(0); for (const r of batch) r.fn(nowMs); };
  const advanceTimers = (ms) => {
    const end = nowMs + ms;
    while (true) {
      let next = null;
      for (const [id, t] of timers) if (t.due <= end && (!next || t.due < next.due)) next = { id, ...t };
      if (!next) break;
      nowMs = next.due;
      timers.delete(next.id);
      next.fn();
    }
    nowMs = end;
  };

  // 3a) Keyboard dismiss leaving 44px iOS ^ v ✓ form accessory bar (fh=844, vvH=800):
  //     380ms and 750ms blur watchdogs must NOT pull #app back to 844px.
  superInput.focus();
  doc.dispatch("focusin", { target: superInput });
  fakeVV.height = 500;
  fakeVV.dispatch("resize");
  flushRAF();
  assert.equal(appEl.style.height, "500px", label + ": keyboard open sets #app to 500px");
  assert.equal(appEl.classList.contains("is-kb-open"), true);

  superInput.blur();
  doc.dispatch("focusout", { target: superInput });
  fakeVV.height = 800; // 44px accessory bar remains at bottom
  fakeVV.dispatch("resize");
  flushRAF();
  assert.equal(appEl.style.height, "800px", label + ": 44px accessory bar keeps #app at 800px");
  assert.equal(appEl.classList.contains("is-kb-open"), false, label + ": 44px accessory bar is not full is-kb-open");
  assert.equal(quotaPop.style.getPropertyValue("--kb-bottom"), "44px", label + ": overlay --kb-bottom tracks 44px accessory bar");

  // Cross 380ms & 750ms blur watchdogs: #app must stay at 800px and never set staleVVUntilNextFocus.
  advanceTimers(850);
  flushRAF();
  assert.equal(appEl.style.height, "800px", label + ": blur watchdogs must NOT pull 800px accessory-bar viewport back to fh=844px");
  assert.equal(T.getState().staleVV, false, label + ": 44px accessory bar must not mark staleVVUntilNextFocus");
  assert.equal(rootEl.style.getPropertyValue("--vh"), "800px", label + ": settled :root --vh tracks 800px");

  // Dismissing the accessory bar cleanly restores #app and :root --vh back to full 844px.
  fakeVV.height = 844;
  fakeVV.dispatch("resize");
  flushRAF();
  advanceTimers(200);
  assert.equal(appEl.style.height, "844px", label + ": dismissing accessory bar restores #app to 844px");
  assert.equal(quotaPop.style.getPropertyValue("--kb-bottom"), "0px", label + ": dismissing accessory bar clears --kb-bottom");
  assert.equal(rootEl.style.getPropertyValue("--vh"), "844px", label + ": dismissing accessory bar restores :root --vh to 844px");

  // 3b) Even after staleVVUntilNextFocus=true from a stuck full keyboard (vvH=500 -> watchdog heals to 844),
  //     subsequent 24-100px accessory-bar gaps (25px, 44px, 100px) are respected while >100px (101px, 344px) stays clamped.
  superInput.focus();
  doc.dispatch("focusin", { target: superInput });
  fakeVV.height = 500;
  fakeVV.dispatch("resize");
  flushRAF();
  superInput.blur();
  doc.dispatch("focusout", { target: superInput });
  advanceTimers(420); // 380ms watchdog heals stuck 500px -> 844px and sets staleVVUntilNextFocus=true
  flushRAF();
  assert.equal(appEl.style.height, "844px", label + ": stuck 500px full keyboard still heals to 844px");
  assert.equal(T.getState().staleVV, true, label + ": stuck 500px sets staleVVUntilNextFocus");

  // Stale full keyboard glitch (gap=344 > 100) and gap=101 (> 100) stay clamped at 844px.
  fakeVV.height = 500;
  fakeVV.dispatch("resize");
  flushRAF();
  assert.equal(appEl.style.height, "844px", label + ": stale 344px gap remains clamped to fh");
  fakeVV.height = 743; // gap = 101px > 100px
  fakeVV.dispatch("resize");
  flushRAF();
  assert.equal(appEl.style.height, "844px", label + ": stale 101px gap remains clamped to fh");

  // Real accessory bar / toolbar gaps in (24, 100]: 44px, 25px, 100px are all respected!
  for (const [vv, gap] of [[800, 44], [819, 25], [744, 100]]) {
    fakeVV.height = vv;
    fakeVV.dispatch("resize");
    flushRAF();
    assert.equal(appEl.style.height, vv + "px", label + ": staleVV respects " + gap + "px accessory-bar gap (vv=" + vv + ")");
  }

  // Followup 750ms watchdog at vv=800 keeps 800px instead of forcing 844px.
  fakeVV.height = 800;
  fakeVV.dispatch("resize");
  flushRAF();
  advanceTimers(400);
  flushRAF();
  assert.equal(appEl.style.height, "800px", label + ": 750ms followup watchdog keeps 800px accessory-bar height");

  // Returning to full 844px clears staleVVUntilNextFocus and restores full height.
  fakeVV.height = 844;
  fakeVV.dispatch("resize");
  flushRAF();
  advanceTimers(200);
  assert.equal(appEl.style.height, "844px", label + ": full height restore lands cleanly at 844px");
  assert.equal(T.getState().staleVV, false, label + ": full height restore clears staleVVUntilNextFocus");
  assert.equal(rootEl.style.getPropertyValue("--vh"), "844px", label + ": full height restore updates :root --vh");

  // 3c) Silent accessory bar dismissal without vv.resize heals on touchend, while active 800px bar does not snap to 844px.
  fakeVV.height = 800;
  fakeVV.dispatch("resize");
  flushRAF();
  assert.equal(appEl.style.height, "800px");
  doc.dispatch("touchend", {});
  flushRAF();
  assert.equal(appEl.style.height, "800px", label + ": touchend while 44px bar is still present keeps 800px");
  fakeVV.height = 844; // silent restore (no vv.resize)
  doc.dispatch("touchend", {});
  flushRAF();
  assert.equal(appEl.style.height, "844px", label + ": touchend heals silent 44px bar dismissal back to 844px");

  // 3d) iPadOS wide contract (1194x834) remains intact (unlocked #app height, vv-only & layout-shrink insets).
  ctx.innerWidth = 1194; ctx.innerHeight = 834; fakeVV.width = 1194; fakeVV.height = 834; fakeVV.offsetTop = 0;
  appEl.clientHeight = 834;
  T.setVH();
  assert.equal(appEl.style.height, "", label + ": iPad wide keeps #app.style.height unlocked");
  superInput.focus();
  doc.dispatch("focusin", { target: superInput });
  fakeVV.height = 494;
  fakeVV.dispatch("resize");
  flushRAF();
  assert.equal(mainEl.style.getPropertyValue("--kb-inset"), "340px", label + ": iPad vv-only shrink sets 340px inset");
  assert.equal(appEl.classList.contains("is-kb-open"), true);
  ctx.innerHeight = 494; appEl.clientHeight = 494;
  fakeVV.dispatch("resize");
  flushRAF();
  assert.equal(mainEl.style.getPropertyValue("--kb-inset"), "0px", label + ": iPad layout-shrink keeps 0px inset");
  assert.equal(appEl.classList.contains("is-kb-open"), true, label + ": iPad layout-shrink keeps is-kb-open");
  superInput.blur();
  doc.dispatch("focusout", { target: superInput });
  ctx.innerHeight = 834; appEl.clientHeight = 834; fakeVV.height = 834;
  fakeVV.dispatch("resize");
  flushRAF();
  assert.equal(appEl.classList.contains("is-kb-open"), false, label + ": iPad dismiss clears is-kb-open");
  assert.equal(appEl.style.height, "", label + ": iPad dismiss never locks #app.style.height");
}

console.log("OK: iOS mobile input 3 regressions verified");
`

	out, err := runNodeScript(t, filepath.Join(".."), jsTest, ".")
	if err != nil {
		t.Fatalf("iOS mobile input regression test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "OK: iOS mobile input 3 regressions verified") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}
