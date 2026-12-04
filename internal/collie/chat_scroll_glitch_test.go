package collie

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWebMainChatUpwardScrollGlitchRegression guards against GPU compositing & repaint
// defects that caused bottom-of-text visual corruption during upward scrolling in #v-collie:
//  1. Per-message resting will-change on .clap-ico / .dv-ico / .clap-burst / .clap-float /
//     details.md-fold > summary::before (caused 70-160+ composited layers & Overlap layer
//     tearing right under message text on both desktop and mobile).
//  2. Giant transparent 3D composited layer on resting #v-collie .thread and double-promoted
//     #v-collie .viewer.chatbg on >= 1001px viewports (now transient via .is-collie-gliding
//     and 2D integer-snapped translateX at rest when Notes is open).
//  3. Main-thread scrollbar-color CSS transition repaint storm on long scrollers (.viewer.chatbg,
//     .wd-thread, .td-body, .fv-body) when .is-scrolling toggles mid-scroll.
//  4. Transparent desktop #v-collie .composer seam below .viewer.chatbg.
func TestWebMainChatUpwardScrollGlitchRegression(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	root := filepath.Join("..", "..")
	jsTest := `
const fs = require("fs");
const path = require("path");
const vm = require("vm");
const assert = require("assert/strict");

const rootDir = process.argv[1];
const cssSrc = require(path.resolve(rootDir, "scripts/web-bundle.cjs")).readWebAppCSS(rootDir);
const appSrc = require(path.resolve(rootDir, "scripts/web-bundle.cjs")).readWebAppJS(rootDir);
const demoCssSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.css"), "utf8");
const demoAppSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.js"), "utf8");

// ─── 1. Static CSS & docs/demo Zero-Drift Contracts ───
for (const [name, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(
    !/\.clap-ico\s*\{[^}]*will-change:/m.test(src),
    name + ": .clap-ico must not declare resting will-change",
  );
  assert.ok(
    !/\.dv-ico\s*\{[^}]*will-change:/m.test(src),
    name + ": .dv-ico must not declare resting will-change",
  );
  assert.ok(
    !/\.clap-burst\s+i\s*\{[^}]*will-change:/m.test(src),
    name + ": .clap-burst i must not declare resting will-change",
  );
  assert.ok(
    !/\.clap-float\s*\{[^}]*will-change:/m.test(src),
    name + ": .clap-float must not declare resting will-change",
  );
  assert.ok(
    !/details\.md-fold\s*>\s*summary::before\s*\{[^}]*will-change:/m.test(src),
    name + ": details.md-fold > summary::before must not declare resting will-change",
  );
  assert.ok(
    !/#v-collie\s+\.say:is\(\.has-claps,\s*\.has-downvote,\s*\.has-copy-open\)\s+\.msg-acts\s*>\s*:not\(\.dv-note-btn\)\s*\{[^}]*transition:\s*opacity/m.test(src),
    name + ": .msg-acts siblings must not run opacity transitions on scroll hover",
  );

  // Desktop >=1001px scroller stays on a single opaque OverflowScrolling layer at rest.
  const dockedIdx = src.indexOf("@media (min-width: 1001px) {\n  #v-collie .viewer.chatbg {");
  assert.ok(dockedIdx > 0, name + ": must keep @media (min-width: 1001px) #v-collie .viewer.chatbg block");
  const dockedBlock = src.slice(dockedIdx, dockedIdx + 700);
  assert.ok(
    dockedBlock.includes("will-change: scroll-position;")
      && !dockedBlock.includes("will-change: scroll-position, transform;")
      && !dockedBlock.includes("transform: translate3d(0, 0, 0);"),
    name + ": resting >=1001px #v-collie scroller/thread must not permanently promote 3D transform layers",
  );
  assert.ok(
    dockedBlock.includes("#v-collie.is-collie-gliding .thread"),
    name + ": #v-collie .thread transform promotion must be scoped transiently to .is-collie-gliding",
  );

  // Wide desktop Notes keeps integer-snapped --notes-shift and 2D translateX at rest.
  assert.ok(
    src.includes("@supports (width: round(nearest, 1px, 1px))")
      && src.includes("--notes-shift: round(nearest, calc(-1 * var(--notes-shift-abs)), 1px);"),
    name + ": --notes-shift must snap to integer CSS pixels when round() is supported",
  );
  assert.ok(
    src.includes("#v-collie.has-notes:not(.is-collie-gliding) .thread {\n    transform: translateX(var(--notes-shift));\n  }"),
    name + ": resting wide-notes #super-thread must use 2D translateX to stay inside .viewer.chatbg's opaque scroll layer",
  );

  // Main-thread scrollbar-color transition must never run on long scrollers.
  const noComments = src.replace(/\/\*[\s\S]*?\*\//g, "");
  const sbTransMatch = noComments.match(/([^{}]+)\{\s*transition:\s*scrollbar-color[^}]*\}/);
  assert.ok(sbTransMatch, name + ": compact scrollbar-color transition block exists");
  for (const longSel of [".viewer.chatbg", ".wd-thread", ".td-body", ".fv-body"]) {
    assert.ok(
      !sbTransMatch[1].includes(longSel),
      name + ": " + longSel + " must NOT animate non-composited scrollbar-color mid-scroll",
    );
  }

  // Global opaque composer mask across desktop and mobile.
  assert.ok(
    src.includes("#v-collie .composer { background: var(--bg); z-index: 4; }"),
    name + ": #v-collie .composer must stay opaque (background: var(--bg); z-index: 4) on all viewports",
  );
}

for (const [name, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  assert.ok(
    src.includes('classList?.add("is-collie-gliding")')
      && src.includes('classList?.remove("is-collie-gliding")'),
    name + ": must manage transient .is-collie-gliding promotion during rAF glides and clean up on settle",
  );
}

// ─── 2. Runtime VM Verification: transient .is-collie-gliding lifecycle ───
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

let nowMs = 1000;
let seq = 1;
const rafs = [];
const timers = new Map();

function makeEl(id = "", tagName = "DIV") {
  const styles = new Map(), attrs = new Map();
  return {
    id, tagName, localName: tagName.toLowerCase(), nodeType: 1,
    hidden: false, inert: false, disabled: false, value: "", textContent: "", innerHTML: "",
    scrollTop: 0, scrollHeight: 4000, clientHeight: 700, scrollWidth: 1140, clientWidth: 1140,
    offsetWidth: 1140, offsetHeight: 700, offsetParent: {}, isConnected: true, children: [], dataset: {},
    classList: makeClassList(),
    style: {
      transform: "", opacity: "", transition: "", width: "", transformOrigin: "",
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    addEventListener() {}, removeEventListener() {},
    querySelector(s) { return getEl(s); },
    querySelectorAll() { return []; },
    closest() { return null; }, contains() { return false; },
    append() {}, appendChild(c) { return c; }, removeChild() {},
    getBoundingClientRect() { return { top: 0, left: 0, right: 1140, bottom: 700, width: 1140, height: 700 }; },
  };
}

const bySel = new Map();
function getEl(sel) {
  if (!bySel.has(sel)) {
    const id = sel.startsWith("#") ? sel.slice(1) : sel;
    const el = makeEl(id);
    el.parentElement = makeEl(id + ":parent");
    bySel.set(sel, el);
  }
  return bySel.get(sel);
}

for (const s of ["#app", ".side", ".main", "#v-collie", "#super-thread", "#super-working", "#super-composer", "#notes-pane", "#file-view", "#thread-drawer", "#worker-drawer"]) {
  getEl(s);
}
getEl(".side").offsetWidth = 300;
getEl(".side").clientWidth = 300;
const colEl = getEl("#v-collie");
const doc = {
  documentElement: makeEl("html", "HTML"),
  body: makeEl("body", "BODY"),
  hidden: false, visibilityState: "visible", hasFocus: () => true,
  querySelector: (s) => (s === "dialog[open]" ? null : getEl(s)),
  querySelectorAll: () => [],
  getElementById: (id) => getEl("#" + id),
  createElement: (t) => makeEl("", t.toUpperCase()),
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
};
const ctx = {
  console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, Array, Object, String, Number, Boolean, RegExp, Error, Promise, URL, URLSearchParams,
  document: doc,
  innerWidth: 1440, innerHeight: 900, devicePixelRatio: 2,
  navigator: { userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36 Chrome/126.0.0.0", language: "zh-CN", languages: ["zh-CN"] },
  location: { hash: "#/collie", origin: "http://127.0.0.1:7788", pathname: "/", search: "", href: "http://127.0.0.1:7788/#/collie" },
  history: { state: {}, replaceState() {}, pushState() {} },
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: (q) => ({
    matches: q.includes("min-width: 1px") || q.includes("min-width: 1360px") || q.includes("min-width: 1281px") || q.includes("hover: hover") || q.includes("pointer: fine"),
    addEventListener() {}, removeEventListener() {},
  }),
  getComputedStyle: () => ({ getPropertyValue: () => "0px" }),
  performance: { now: () => nowMs },
  requestAnimationFrame: (fn) => { const id = seq++; rafs.push({ id, fn }); return id; },
  cancelAnimationFrame: (id) => { const i = rafs.findIndex((r) => r.id === id); if (i >= 0) rafs.splice(i, 1); },
  setTimeout: (fn, ms = 0) => { const id = seq++; timers.set(id, { fn, due: nowMs + ms }); return id; },
  clearTimeout: (id) => timers.delete(id),
  setInterval: () => seq++, clearInterval() {},
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  fetch: () => new Promise(() => {}),
  EventSource: class { addEventListener() {} close() {} },
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  Event: class { constructor(t) { this.type = t; } },
  HTMLElement: { prototype: {} },
  HTMLDialogElement: { prototype: {} },
};
ctx.window = ctx; ctx.self = ctx; ctx.globalThis = ctx;

const probe = "\nwindow.__SG = { syncCollieLeftShift, clearCollieShiftInline, runDesktopDrawerGlide, finishDrawerGlide, setView: (v) => { view = v; } };\n";
vm.runInNewContext(appSrc.replace(/\}\)\(\);\s*$/, probe + "})();\n"), ctx, { filename: "web/app.js" });
const T = ctx.__SG;

function stepRAF(dt) {
  nowMs += dt;
  const batch = rafs.splice(0);
  for (const r of batch) r.fn(nowMs);
}

T.setView("collie");
// First call initializes steady state immediately: must NOT leave .is-collie-gliding set
T.syncCollieLeftShift("none", { immediate: true });
assert.equal(colEl.classList.contains("is-collie-gliding"), false, "resting state has no .is-collie-gliding");

// Transition none -> notes activates .is-collie-gliding during 240ms glide and clears on settle
T.syncCollieLeftShift("notes");
assert.equal(colEl.classList.contains("is-collie-gliding"), true, "wide notes glide adds transient .is-collie-gliding");
stepRAF(120);
assert.equal(colEl.classList.contains("is-collie-gliding"), true, ".is-collie-gliding stays active mid-glide");
stepRAF(140);
assert.equal(colEl.classList.contains("is-collie-gliding"), false, ".is-collie-gliding clears immediately on settle");

// Interruption via clearCollieShiftInline clears .is-collie-gliding immediately
T.syncCollieLeftShift("none");
assert.equal(colEl.classList.contains("is-collie-gliding"), true);
T.clearCollieShiftInline();
assert.equal(colEl.classList.contains("is-collie-gliding"), false, "clearCollieShiftInline removes .is-collie-gliding");

// Desktop drawer open glide promotes transiently and clears on finishDrawerGlide
const drawer = getEl("#worker-drawer");
T.runDesktopDrawerGlide({ kind: "open", drawerEl: drawer, fromW: 0, toW: 480 });
assert.equal(colEl.classList.contains("is-collie-gliding"), true, "drawer open glide adds .is-collie-gliding");
T.finishDrawerGlide(true);
assert.equal(colEl.classList.contains("is-collie-gliding"), false, "finishDrawerGlide clears .is-collie-gliding");

console.log("OK: main chat upward-scroll glitch regression verified");
`
	cmd := exec.Command(nodeBin, "-e", jsTest, root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("main chat upward scroll glitch test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "OK: main chat upward-scroll glitch regression verified") {
		t.Fatalf("unexpected output:\n%s", out)
	}
}
