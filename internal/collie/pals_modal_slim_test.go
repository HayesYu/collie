package collie

import (
	"path/filepath"
	"testing"
)

// TestWebPalsModalSlimAndZeroGhostContracts locks the slim paper-flow Pals
// modal redesign, steady desktop/mobile height, GPU tab indicator & panel
// glide, and zero-(0,0)-ghost popover teardown across both web/ and docs/demo/.
func TestWebPalsModalSlimAndZeroGhostContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");
process.on("unhandledRejection", () => {});

const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const demoI18nSrc = fs.readFileSync("docs/demo/i18n.js", "utf8");

// ── 1. Static CSS contracts: steady height, GPU ink, slim 2-line rows, instant-hide anti-ghost ──
const cssMarkers = [
  "height: min(544px, calc(var(--vh, 100dvh) - 40px));",
  "max-height: min(544px, calc(var(--vh, 100dvh) - 40px));",
  "height: min(528px, calc(100dvh - 32px), calc(var(--vh, 100dvh) - 24px));",
  ".pm-tab-ink {",
  "transition: transform 200ms cubic-bezier(0.22, 1, 0.36, 1);",
  ".peer-tabs.has-ink .pm-tab-ink { opacity: 1; }",
  ".peer-tabs.has-ink [role=\"tab\"][aria-selected=\"true\"]::after { opacity: 0; }",
  ".pm-panel {\n  min-height: 100%;\n  display: flex;\n  flex-direction: column;\n  contain: layout style;\n}",
  "grid-template-columns: 6px minmax(0, 1fr);",
  ".pm-line1 {",
  ".pm-paused-tag {",
  ".pm-more-btn {",
  ".pm-link-quiet {",
  ".pm-pop[popover].is-instant-hide {",
  "dialog.int-sheet {\n  margin: auto; padding: 0;\n  flex-direction: column;",
];
for (const [name, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  for (const marker of cssMarkers) {
    assert.ok(src.includes(marker), name + " missing slim CSS marker: " + marker);
  }
  assert.ok(!src.includes("box-shadow: 0 0 0 3px var(--pm-ok-soft)"), name + " must remove floating halo around green status dot");
}

// ── 2. Static JS contracts: GPU tab ink + 155ms 4px panel glide + beforetoggle & instant-hide anti-ghost ──
const jsMarkers = [
  "const PEER_TAB_ORDER = [\"friends\", \"card\", \"add\"];",
  "function syncPeerTabInk(",
  "translate3d(${x}px, 0, 0) scaleX(${w})",
  "translate3d(${dir * 4}px, 0, 0)",
  "duration: 155,",
  'pop.addEventListener("beforetoggle", (ev) => {',
  'pop.classList?.add("is-instant-hide")',
  'pop.classList?.remove("is-instant-hide")',
  "hidePeerPopovers({ instant: true })",
  'data-pm-act="note"',
  'data-pm-act="toggle-pause"',
  'id="peer-tab-ink"',
  "async function togglePeerPause(pid, pause)",
];
for (const [name, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  for (const marker of jsMarkers) {
    assert.ok(src.includes(marker), name + " missing slim JS marker: " + marker);
  }
}

// ── 3. Bilingual i18n parity for new slim modal keys ──
for (const [name, src] of [["web/i18n.js", i18nSrc], ["docs/demo/i18n.js", demoI18nSrc]]) {
  for (const k of ["peer.prefsLink", "peer.noteMenu", "peer.pausedTag", "peer.pauseMenu"]) {
    const n = src.split('"' + k + '":').length - 1;
    assert.equal(n, 2, name + " key " + k + " must appear in both zh and en (got " + n + ")");
  }
}

// ── 4. Node VM runtime: silent heading focus, GPU tab glide, overflow pause/note, and anti-ghost close ──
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
function makeEl(id = "") {
  const listeners = new Map(), attrs = new Map(), styles = new Map();
  let popOpen = false;
  const el = {
    id, tagName: "DIV", value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
    className: "", title: "", dataset: {}, classList: makeClassList(), children: [],
    selectedOptions: [], options: [], scrollTop: 0, scrollHeight: 800, clientHeight: 600,
    scrollWidth: 400, clientWidth: 400, offsetLeft: 22, offsetWidth: 64, offsetHeight: 32, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {}, _anims: [], _focusCount: 0, _rect: null,
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
      set transform(v) { styles.set("transform", String(v)); },
      get transform() { return styles.get("transform") || ""; },
      set left(v) { styles.set("left", String(v)); },
      get left() { return styles.get("left") || ""; },
      set top(v) { styles.set("top", String(v)); },
      get top() { return styles.get("top") || ""; },
      set width(v) { styles.set("width", String(v)); },
      get width() { return styles.get("width") || ""; },
    },
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, stopImmediatePropagation() {}, composedPath: () => [el], ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    querySelector(sel) {
      if (el._qs[sel]) return el._qs[sel];
      if (sel.startsWith("#")) return getEl(sel);
      const c = makeEl(id + ":" + sel);
      el._qs[sel] = c;
      return c;
    },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    toggleAttribute(k, f) { const on = f === undefined ? !attrs.has(k) : !!f; if (on) attrs.set(k, ""); else attrs.delete(k); return on; },
    matches(sel) { return sel === ":popover-open" ? popOpen : false; },
    showPopover() { popOpen = true; el.dispatch("toggle", { newState: "open", oldState: "closed" }); },
    hidePopover() {
      if (!popOpen) return;
      el.dispatch("beforetoggle", { newState: "closed", oldState: "open" });
      popOpen = false;
      el.dispatch("toggle", { newState: "closed", oldState: "open" });
    },
    animate(keyframes, options) {
      const a = { keyframes, options, cancelled: false, cancel() { this.cancelled = true; }, onfinish: null, oncancel: null };
      el._anims.push(a);
      return a;
    },
    getAnimations() { return el._anims.filter((a) => !a.cancelled); },
    closest() { return null; }, contains() { return false; },
    append() {}, remove() {}, after() {},
    focus() { el._focusCount++; doc.activeElement = el; }, select() {}, click() {}, scrollIntoView() {},
    showModal() { el.open = true; }, close() { el.open = false; el.dispatch("close"); },
    getBoundingClientRect() { return el._rect || { top: 220, bottom: 380, left: 620, right: 790, width: 170, height: 160 }; },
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
for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"]]) {
  const f = getEl(formSel);
  f._qs["textarea"] = getEl(inputSel);
  f._qs[".send"] = makeEl(formSel + " .send");
  f._qs[".files"] = makeEl(formSel + " .files");
  f._qs[".attach"] = makeEl(formSel + " .attach");
  f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
}
getEl("#peer-tab-friends").offsetLeft = 22;
getEl("#peer-tab-friends").offsetWidth = 46;
getEl("#peer-tab-card").offsetLeft = 90;
getEl("#peer-tab-card").offsetWidth = 74;
getEl("#peer-tab-add").offsetLeft = 186;
getEl("#peer-tab-add").offsetWidth = 54;

const apiCalls = [];
let reducedMotion = false;
const mockPeers = {
  hub_id: "hub_self",
  hub_name: "测试的 Collie",
  enabled: true,
  default_mode: "advise",
  addrs: ["http://100.64.11.42:7799"],
  peers: [
    { id: "p1", hub_id: "hub_1", name: "甲的 Collie", note: "工程搭档", status: "active", mode: "advise", today_count: 2 },
    { id: "p2", hub_id: "hub_2", name: "乙的 Collie", note: "产品搭档", status: "paused", mode: "notify", today_count: 0 },
  ],
  blocklist: [],
};

const storage = new Map();
const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  activeElement: null,
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => makeEl(tag),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener() {}, removeEventListener() {},
};
const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/collie", origin: "http://127.0.0.1:7799", href: "http://127.0.0.1:7799/#/collie", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { platform: "MacIntel", userAgent: "Mozilla/5.0", maxTouchPoints: 0, clipboard: { writeText: async () => {}, readText: async () => "" } },
  isSecureContext: true, innerWidth: 1280, innerHeight: 800,
  visualViewport: { height: 800, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: { closedBy: "any" } },
  HTMLElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "slim-uuid" },
  performance: { now: () => 1000 },
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
  matchMedia: (q) => ({ matches: q.includes("prefers-reduced-motion") ? reducedMotion : false, addEventListener() {} }),
  getComputedStyle: () => ({ getPropertyValue: () => "", transitionDuration: "0.12s" }),
  getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  fetch: async (url, init = {}) => {
    const u = String(url);
    const method = (init.method || "GET").toUpperCase();
    const body = init.body ? JSON.parse(init.body) : null;
    apiCalls.push({ url: u, method, body });
    const okJson = (obj) => ({ ok: true, status: 200, text: async () => JSON.stringify(obj), json: async () => obj });
    if (u === "/api/super/peers" && method === "GET") return okJson(mockPeers);
    const m = u.match(/^\/api\/super\/peers\/([^/]+)$/);
    if (m && method === "PATCH") {
      const p = mockPeers.peers.find((x) => x.id === decodeURIComponent(m[1]));
      if (p && body?.status) p.status = body.status;
      return okJson({ ok: true, peer: p });
    }
    return okJson({ ok: true });
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__test = { openPeerModal, switchPeerTab, openPeerPopover, populatePeerActionPopover, togglePeerPause, stopPeerModalResources, pinPopoverForClose };\n})();"
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__test;

(async () => {
  await T.openPeerModal("friends", { refresh: true });
  // 1) Initial focus lands silently on #int-modal-title (zero focus box on tabs / close button)
  assert.equal(doc.activeElement, getEl("#int-modal-title"), "opening peers modal must silently focus dialog heading");
  // 2) Initial GPU ink transform placed cleanly on friends tab
  assert.equal(getEl("#peer-tab-ink").style.transform, "translate3d(22px, 0, 0) scaleX(46)");

  // 3) Switching tab slides GPU ink and animates panel with 4px glide
  T.switchPeerTab("card");
  assert.equal(getEl("#peer-tab-ink").style.transform, "translate3d(90px, 0, 0) scaleX(74)");
  const cardAnims = getEl("#peer-panel-card")._anims;
  assert.equal(cardAnims.length, 1, "switching forward animates incoming panel");
  assert.equal(cardAnims[0].keyframes[0].transform, "translate3d(4px, 0, 0)");
  assert.equal(cardAnims[0].options.duration, 155);

  // 4) Switching backward reverses 4px direction; reduced-motion skips WAAPI
  T.switchPeerTab("friends");
  const frAnims = getEl("#peer-panel-friends")._anims;
  assert.equal(frAnims.length, 1);
  assert.equal(frAnims[0].keyframes[0].transform, "translate3d(-4px, 0, 0)");

  reducedMotion = true;
  T.switchPeerTab("add");
  assert.equal(getEl("#peer-panel-add")._anims.length, 0, "prefers-reduced-motion must skip panel glide");
  reducedMotion = false;
  T.switchPeerTab("friends");

  // 5) Overflow menu has 修改备注 + 停用接收/恢复接收 and togglePeerPause persists PATCH
  const actPop = getEl("#peer-action-popover");
  T.populatePeerActionPopover("p1");
  assert.ok(actPop.innerHTML.includes('data-pm-act="note"') && actPop.innerHTML.includes("修改备注"));
  assert.ok(actPop.innerHTML.includes('data-pm-act="toggle-pause"') && actPop.innerHTML.includes("停用接收"));
  await T.togglePeerPause("p1", true);
  assert.equal(mockPeers.peers[0].status, "paused", "togglePeerPause must pause peer via PATCH");
  T.populatePeerActionPopover("p1");
  assert.ok(actPop.innerHTML.includes("恢复接收"), "paused peer overflow menu shows 恢复接收");

  // 6) Popover anti-ghost: light-dismiss beforetoggle pins at true open rect (even if rect collapses to 0,0),
  //    and switching tabs / closing modal applies is-instant-hide immediately so zero ghost paints at (0,0).
  const trig = makeEl("more-btn-p1");
  T.openPeerPopover(actPop, trig, { fromPointer: true });
  assert.equal(actPop.classList.contains("is-instant-hide"), false);
  // Simulate browser collapsing anchor rect to (0,0) right as beforetoggle fires
  actPop._rect = { left: 0, top: 0, width: 170, height: 160 };
  actPop.dispatch("beforetoggle", { newState: "closed", oldState: "open" });
  assert.equal(actPop.style.getPropertyValue("left"), "620px", "beforetoggle fallback must use _lastOpenRect and never pin at (0,0)");
  assert.equal(actPop.style.getPropertyValue("top"), "220px");

  // Tab switch while popover is open must apply is-instant-hide and leave popover closed
  actPop._rect = null;
  T.openPeerPopover(actPop, trig, { fromPointer: true });
  T.switchPeerTab("card");
  assert.equal(actPop.classList.contains("is-instant-hide"), true, "tab switch must immediately suppress closing popover fade");
  assert.equal(actPop.matches(":popover-open"), false);

  // Reopening clears is-instant-hide cleanly; modal teardown suppresses fade immediately
  T.openPeerPopover(actPop, trig, { fromPointer: true });
  assert.equal(actPop.classList.contains("is-instant-hide"), false);
  T.stopPeerModalResources();
  assert.equal(actPop.classList.contains("is-instant-hide"), true, "modal close must immediately suppress closing popover fade");

  console.log("OK: all slim pals modal & anti-ghost contracts passed");
})().catch((e) => { console.error(e); process.exit(1); });
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("pals modal slim contracts failed: %v\n%s", err, string(out))
	}
}
