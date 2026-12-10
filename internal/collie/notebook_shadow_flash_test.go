package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestWebNotebookShadowAndSilentRefreshContracts verifies both desktop notebook UX fixes:
//  1. Continuous floating shadow during expand/collapse/fold morph:
//     - Outer #notes-pane NEVER receives WAAPI clip-path (so box-shadow is never clipped flat)
//     - WAAPI clip-path: inset(0px 0px ... round 14px) runs strictly on inner .np-inner
//     - 3-slice .np-morph-shadow (.np-ms-top / .np-ms-mid / .np-ms-btm) tracks exact
//     animated height h(t) with zero gap/overlap, continuous light/dark shadow tokens,
//     smooth elevation opacity transitions on expand/collapse & mid-flight reversal,
//     and clean teardown on finish/abort/reduced-motion/mobile
//  2. Calm silent background refresh (zero 0.5 opacity list flash & zero unsolicited morph):
//     - Background loadNotebook() updates (tasks, plans/OKR, artifacts, timers) and
//     renderCollieThreadsMenu() live SSE/unread updates NEVER attach .is-gm-swap to
//     #collie-threads-list, #np-plans-list, #np-plans-groups, #np-files-list, or
//     #np-timers-list, and NEVER launch unsolicited runNotebookMorph() whole-card morphs
//     - Background updates arriving mid-morph never cancel or disrupt an active user morph
//     - First cold-load reveal (isColdReveal) preserves pure-opacity .is-np-reveal, and
//     explicit user actions (tab switch, expand/collapse, ref fold, task accordion) keep
//     their smooth compositor transitions
func TestWebNotebookShadowAndSilentRefreshContracts(t *testing.T) {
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
const htmlSrc = fs.readFileSync(path.join(rootDir, "web", "index.html"), "utf8");
const cssSrc = bundle.readWebAppCSS(rootDir);
const appSrc = bundle.readWebAppJS(rootDir);
const i18nSrc = fs.readFileSync(path.join(rootDir, "web", "i18n.js"), "utf8");
const nbCssSrc = fs.readFileSync(path.join(rootDir, "web", "css", "05-notebook-sidecard.css"), "utf8");
const nbJsSrc = fs.readFileSync(path.join(rootDir, "web", "js", "16-notebook.js"), "utf8");
const morphJsSrc = fs.readFileSync(path.join(rootDir, "web", "js", "16b-notebook-morph.js"), "utf8");
const tdJsSrc = fs.readFileSync(path.join(rootDir, "web", "js", "17-thread-drawer.js"), "utf8");

// ─── 1. Static HTML / CSS / JS Contracts ───
assert.ok(
  htmlSrc.includes('<div class="np-morph-shadow" id="np-morph-shadow" aria-hidden="true" hidden><div class="np-ms-top"></div><div class="np-ms-mid"><div class="np-ms-mid-box"></div></div><div class="np-ms-btm"></div></div>'),
  "web/index.html: mounts hidden 3-slice .np-morph-shadow inside #notes-pane before .np-inner",
);
assert.ok(
  htmlSrc.indexOf('id="np-morph-shadow"') < htmlSrc.indexOf('class="np-inner"'),
  "web/index.html: .np-morph-shadow precedes .np-inner in DOM order",
);

// Resting .notepane keeps 14px radius, 1px hairline border, light/dark shadows & dark top inset highlight tokens
assert.ok(nbCssSrc.includes("--np-inset-hl: none;") && nbCssSrc.includes("--np-inset-hl-exp: none;"), "light theme defines --np-inset-hl tokens");
assert.ok(
  nbCssSrc.includes("--np-inset-hl: inset 0 1px 0 rgba(255, 255, 255, .045);")
    && nbCssSrc.includes("--np-inset-hl-exp: inset 0 1px 0 rgba(255, 255, 255, .055);"),
  "dark theme defines --np-inset-hl specular highlight tokens",
);

// Active morph moves clip-path strictly to .np-inner while outer .notepane stays unclipped
const morphOuterRule = (nbCssSrc.match(/\.notepane\.is-np-morph\s*\{[^}]*\}/) || [""])[0];
assert.ok(
  morphOuterRule.includes("overflow: visible;")
    && morphOuterRule.includes("background: transparent;")
    && morphOuterRule.includes("border-color: transparent;")
    && morphOuterRule.includes("box-shadow: none;")
    && !morphOuterRule.includes("clip-path"),
  ".notepane.is-np-morph must stay unclipped without will-change: clip-path on outer shell",
);
const morphInnerRule = (nbCssSrc.match(/\.notepane\.is-np-morph\s*>\s*\.np-inner\s*\{[^}]*\}/) || [""])[0];
assert.ok(
  morphInnerRule.includes("margin: -1px;")
    && morphInnerRule.includes("width: calc(100% + 2px);")
    && morphInnerRule.includes("border-radius: 14px;")
    && morphInnerRule.includes("border: 1px solid var(--np-border);")
    && morphInnerRule.includes("background: var(--np-bg);")
    && morphInnerRule.includes("box-shadow: var(--np-inset-hl, none);")
    && morphInnerRule.includes("will-change: clip-path, transform;"),
  ".notepane.is-np-morph > .np-inner owns exact border, background, radius, inset highlight, and clip-path",
);
assert.ok(
  nbCssSrc.includes(".notepane.is-np-morph > .np-morph-shadow:not([hidden])")
    && nbCssSrc.includes(".notepane.is-np-morph.is-np-shadow-exp > .np-morph-shadow :is(.np-ms-top, .np-ms-mid-box, .np-ms-btm)")
    && nbCssSrc.includes(".np-morph-shadow { display: none !important; }"),
  "05-notebook-sidecard.css styles 3-slice shadow shell and disables it under prefers-reduced-motion",
);
assert.ok(!/transition:[^;]*(?:max-height|grid-template-rows|box-shadow)/.test(nbCssSrc), "05-notebook-sidecard.css keeps zero layout or box-shadow transitions");

// JS static guards for Defect 2: gmNotes & renderNotebook never trigger is-gm-swap on background refresh
const gmNotesBlock = nbJsSrc.slice(nbJsSrc.indexOf("const gmNotes ="), nbJsSrc.indexOf("function syncNotebookRefSections("));
assert.ok(!gmNotesBlock.includes("is-gm-swap"), "gmNotes must never attach is-gm-swap opacity-0.5 flash");
assert.ok(gmNotesBlock.includes("_npMorph"), "gmNotes must yield while an interactive user morph is active");
const renderNbBlock = nbJsSrc.slice(nbJsSrc.indexOf("function renderNotebook("), nbJsSrc.indexOf("let _noNotesAnimRAF"));
assert.ok(!renderNbBlock.includes("is-gm-swap"), "renderNotebook must never attach is-gm-swap on background refresh");
assert.ok(!renderNbBlock.includes("runNotebookMorph("), "renderNotebook must not trigger unsolicited whole-card runNotebookMorph on background refresh");
assert.ok(!tdJsSrc.includes('gmNotes("#collie-threads-list")'), "17-thread-drawer.js must not pass #collie-threads-list to gmNotes for opacity-0.5 swap");
assert.ok(morphJsSrc.includes('notesPane.querySelector?.(".np-inner")'), "16b-notebook-morph.js routes clip-path to .np-inner");

// ─── 2. Behavioral Node VM Verification ───
let nowMs = 5000;
let rafSeq = 0;
let rafs = [];
let timerSeq = 0;
let timers = [];
let animLog = [];
let fetchHandler = async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) });
const storage = new Map();

function makeClassList() {
  const set = new Set();
  const history = [];
  return {
    add: (...cs) => cs.forEach((c) => { if (c) { set.add(c); history.push(["add", c]); } }),
    remove: (...cs) => cs.forEach((c) => { set.delete(c); history.push(["remove", c]); }),
    toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); history.push(["toggle", c, on]); return on; },
    contains: (c) => set.has(c),
    _history: history,
    toString: () => [...set].join(" "),
  };
}

function makeEl(id = "", tagName = "DIV") {
  const listeners = new Map(), attrs = new Map(), props = new Map();
  let html = "";
  const activeAnims = [];
  const el = {
    id, tagName, value: "", textContent: "",
    get innerHTML() { return html; },
    set innerHTML(v) { html = String(v ?? ""); },
    hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
    className: "", title: "", isConnected: true, offsetParent: {},
    scrollTop: 0, scrollHeight: 400, clientHeight: 400, offsetWidth: 256, offsetHeight: 40,
    dataset: {}, classList: makeClassList(), children: [], selectedOptions: [], options: [],
    _qs: {}, _qsa: {}, _rectFn: null, _anims: activeAnims,
    style: {
      transform: "", opacity: "", transition: "", height: "", maxHeight: "", clipPath: "", width: "", top: "",
      setProperty(k, v) { props.set(k, String(v)); },
      getPropertyValue(k) { return props.get(k) || ""; },
      removeProperty(k) { props.delete(k); },
    },
    animate(keyframes, timing = {}) {
      const startMs = nowMs;
      const dur = Number(timing.duration) || 0;
      const anim = {
        el, keyframes, timing, startMs, cancelled: false, finished: false, onfinish: null, oncancel: null,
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
    removeEventListener(t, fn) { const l = listeners.get(t); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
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
      const base = el._rectFn ? el._rectFn() : { top: 0, left: 0, width: 256, height: 40 };
      return { top: base.top, bottom: base.top + base.height, left: base.left, right: base.left + base.width, width: base.width, height: base.height };
    },
  };
  for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, { value: null, writable: true, enumerable: false, configurable: true });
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
const npPlansList = getEl("#np-plans-list");
const npPlansGroups = getEl("#np-plans-groups");
const npFiles = getEl("#np-sec-files");
const npFilesList = getEl("#np-files-list");
const npTimers = getEl("#np-sec-timers");
const npTimersList = getEl("#np-timers-list");
const thPopList = getEl("#collie-threads-list");
const notesBtn = getEl("#open-notes-btn");
notesPane.classList.add("is-hidden");

let plansTop = 260;
let cardExtraH = 0;
notesPane._rectFn = () => {
  if (notesPane.style.height) return { top: 66, left: 1160, width: 256, height: parseFloat(notesPane.style.height) };
  const base = notesPane.classList.contains("is-expanded") ? 720 : 360;
  return { top: 66, left: 1160, width: 256, height: base + cardExtraH };
};
npBody._rectFn = () => ({ top: 102, left: 1160, width: 256, height: notesPane.classList.contains("is-expanded") ? 680 : 320 });
npRef._rectFn = () => ({ top: plansTop - 8, left: 1173, width: 230, height: 200 });
npPlans._rectFn = () => ({ top: plansTop, left: 1173, width: 230, height: 70 });
npFiles._rectFn = () => ({ top: plansTop + 78, left: 1173, width: 230, height: 54 });
npTimers._rectFn = () => ({ top: plansTop + 140, left: 1173, width: 230, height: 48 });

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
  location: { hash: "#/collie", origin: "http://127.0.0.1:17788", href: "http://127.0.0.1:17788/#/collie", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { language: "zh-CN", languages: ["zh-CN"], platform: "MacIntel", clipboard: { writeText: async () => {} } },
  isSecureContext: true, innerWidth: 1440, innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: {} }, HTMLElement: Object, Element: Object, Node: Object,
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "nb-shadow-flash-uuid" },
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
    matches: (q.includes("min-width: 1px") || q.includes("hover: hover") || q.includes("pointer: fine")),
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
  "    setSidePanePref: (v) => { sidePanePref = v; },",
  "    syncNotebookVisibility, setNotesExpanded, switchNotebookTab, loadNotebook, renderNotebook, renderCollieThreadsMenu,",
  "    resetColdState: () => { notebookData = null; notebookFetching = false; _nbLoadSettled = false; _nbInitialLoadArmed = false; _nbFetchPromise = null; _lastNotebookRenderKey = ''; _lastNbDateSig = ''; _lastNbTasksKey = ''; _lastNbPlansSig = ''; _lastNbFilesSig = ''; _lastNbTimersSig = ''; _lastNbColdLoading = false; },",
  "    getMorph: () => _npMorph,",
  "  };",
  "})();",
].join("\n");
vm.runInContext(appSrc.replace(marker, hook), ctx, { filename: "web/app.js" });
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

(async () => {
  T.setBooted(true);
  T.setView("collie");
  T.setSup({
    router: { status: "idle", alive: true },
    entries: [
      { id: "e1", role: "user", text: "部署新版本", at: "2026-12-10T09:00:00Z", topic: "发版跟踪" },
      { id: "e2", role: "collie", text: "正在构建镜像", at: "2026-12-10T09:01:00Z", re: { entry: "e1" }, topic: "发版跟踪" },
    ],
    workers: [{ name: "w-build", label: "构建检查", status: "working", topic: "发版跟踪" }],
    pending: [],
    pinned: [],
  });
  T.setNotebookData({
    date: "2026-12-10",
    tasks: [{ id: "t1", title: "发版跟踪", note: "1/3 已完成", tone: "active", progress_done: 1, progress_total: 3, workers: [{ name: "w-build", status: "working" }] }],
    plans: [{ id: "p1", title: "完成验收 1/3", status: "doing", state: "doing" }],
    artifacts: [{ path: "~/build.log", name: "build.log", title: "构建日志", ext: "log", at: "2026-12-10T09:02:00Z" }],
    timers: [{ id: "tm1", spec: "daily 18:00", text: "晚间巡检", next_run: "2026-12-10T18:00:00Z" }],
  });
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);

  // ── Check A: Expand mid-frame geometry & shadow continuity ──
  animLog = [];
  T.setNotesExpanded(true);
  assert.equal(notesPane.classList.contains("is-np-morph"), true);
  assert.equal(npMorphShadow.hidden, false, "3-slice shadow shell must be visible during expand");
  assert.equal(
    animLog.some((a) => a.el === notesPane && a.keyframes.some((k) => "clipPath" in k)),
    false,
    "outer #notes-pane must NEVER be clipped by clipPath",
  );
  const innerAnim = animLog.find((a) => a.el === npInner);
  const midAnim = animLog.find((a) => a.el === npMsMid);
  const btmAnim = animLog.find((a) => a.el === npMsBtm);
  const opAnim = animLog.find((a) => a.el === npMorphShadow);
  assert.ok(innerAnim && midAnim && btmAnim && opAnim, "inner clipPath + mid scaleY + btm translate3d + shadow elevation opacity all start together");

  // Verify exact mathematical seam continuity at t=0, t=0.5, t=1 (fromH=360, toH=720, topKeep=72, btmKeep=48, capH=160, refMidH=600)
  const parseScaleY = (s) => parseFloat(String(s).match(/scaleY\(([\d.]+)\)/)[1]);
  const parseTrY = (s) => parseFloat(String(s).match(/translate3d\(0px,\s*([-\d.]+)px/)[1]);
  const parseClipB = (s) => parseFloat(String(s).match(/inset\(0px 0px ([\d.]+)px 0px round 14px\)/)[1]);
  const s0 = parseScaleY(midAnim.keyframes[0].transform), s1 = parseScaleY(midAnim.keyframes[1].transform);
  const b0 = parseTrY(btmAnim.keyframes[0].transform), b1 = parseTrY(btmAnim.keyframes[1].transform);
  const c0 = parseClipB(innerAnim.keyframes[0].clipPath), c1 = parseClipB(innerAnim.keyframes[1].clipPath);
  const refMidH = parseFloat(npMsMid.style.height);
  const capH = parseFloat(npMsBtm.style.height);
  const topKeep = parseFloat(npMsMid.style.top);
  const btmKeep = capH - parseFloat(npMsBtm.style.clipPath.match(/inset\(([\d.]+)px/)[1]);
  assert.ok(s0 <= 1 && s1 <= 1, "middle shadow slice never upscales (>1.0) so bilinear seam bleed stays zero");
  for (const p of [0, 0.25, 0.5, 0.75, 1]) {
    const h = 360 + (720 - 360) * p;
    const innerVisibleH = 720 - (c0 + (c1 - c0) * p);
    const midEnd = topKeep + refMidH * (s0 + (s1 - s0) * p);
    const btmStart = (b0 + (b1 - b0) * p) + (capH - btmKeep);
    const btmEdge = (b0 + (b1 - b0) * p) + capH;
    assert.ok(Math.abs(innerVisibleH - h) < 0.05, "inner clipped height matches h(p) at p=" + p);
    assert.ok(Math.abs(midEnd - btmStart) < 0.05, "middle/bottom shadow slices meet with 0px gap/overlap at p=" + p);
    assert.ok(Math.abs(btmEdge - h) < 0.05, "bottom shadow edge aligns with card bottom h(p) at p=" + p);
  }
  // Background refresh arriving MID-MORPH must NOT abort active morph or flash lists
  nowMs += 100;
  fetchHandler = () => Promise.resolve({
    ok: true, status: 200,
    json: async () => ({
      date: "2026-12-10",
      tasks: [{ id: "t1", title: "发版跟踪", note: "2/3 已完成", tone: "active", progress_done: 2, progress_total: 3, workers: [{ name: "w-build", status: "working" }] }],
      plans: [{ id: "p1", title: "完成验收 2/3", status: "doing", state: "doing" }],
      artifacts: [{ path: "~/build.log", name: "build.log", title: "构建日志", ext: "log", at: "2026-12-10T09:05:00Z" }],
      timers: [{ id: "tm1", spec: "daily 18:00", text: "晚间巡检", next_run: "2026-12-10T18:05:00Z" }],
    }),
  });
  await T.loadNotebook(true);
  await flushMicrotasks();
  assert.ok(T.getMorph() !== null, "background refresh arriving mid-morph must NOT abort active user expand morph");
  assert.equal(innerAnim.cancelled, false, "active .np-inner WAAPI handle continues uninterrupted");
  innerAnim.finish();
  assert.equal(npMorphShadow.hidden, true, "onfinish hides shadow shell cleanly");
  assert.equal(npMsTop.style.height, "", "onfinish clears inline shadow slice styles");
  assert.equal(npMsMid.style.top, "");
  assert.equal(npMsBtm.style.clipPath, "");

  // ── Check B: Silent background updates across ALL lists NEVER trigger is-gm-swap or unsolicited morph ──
  const listEls = [thPopList, npPlansList, npPlansGroups, npFilesList, npTimersList];
  for (const el of listEls) el.classList._history.length = 0;
  animLog = [];
  cardExtraH = 24; // simulate slight background height drift
  plansTop = 284;
  fetchHandler = () => Promise.resolve({
    ok: true, status: 200,
    json: async () => ({
      date: "2026-12-10",
      tasks: [{ id: "t1", title: "发版跟踪", note: "3/3 验收中", tone: "active", progress_done: 3, progress_total: 3, workers: [{ name: "w-build", status: "working" }] }],
      plans: [{ id: "p1", title: "完成验收 3/3", status: "doing", state: "doing" }],
      artifacts: [
        { path: "~/build.log", name: "build.log", title: "构建日志", ext: "log", at: "2026-12-10T09:05:00Z" },
        { path: "~/report.html", name: "report.html", title: "验收报告", ext: "html", at: "2026-12-10T09:08:00Z" },
      ],
      timers: [{ id: "tm1", spec: "daily 18:00", text: "晚间巡检", next_run: "2026-12-10T18:10:00Z" }],
    }),
  });
  await T.loadNotebook(true);
  await flushMicrotasks();
  assert.equal(animLog.length, 0, "silent background loadNotebook update must schedule 0 WAAPI card morphs");
  assert.equal(notesPane.classList.contains("is-np-morph"), false, "silent background update must not enter .is-np-morph");
  for (const el of listEls) {
    assert.equal(el.classList.contains("is-gm-swap"), false, el.id + " must not have .is-gm-swap after background refresh");
    assert.equal(
      el.classList._history.some((h) => h[0] === "add" && h[1] === "is-gm-swap"),
      false,
      el.id + " must NEVER have had .is-gm-swap added during background refresh",
    );
  }
  assert.equal(npFilesList.innerHTML.includes("验收报告"), true, "background update still renders new artifact in-place");
  assert.equal(npPlansGroups.innerHTML.includes("完成验收 3/3"), true, "background update still renders updated goal in-place");
  assert.equal(npTimersList.innerHTML.includes("晚间巡检"), true, "background update still renders updated timer in-place");

  // Direct SSE renderCollieThreadsMenu update (unread/new message/worker progress) -> ZERO is-gm-swap on #collie-threads-list
  thPopList.classList._history.length = 0;
  animLog = [];
  T.setSup({
    router: { status: "working", alive: true },
    entries: [
      { id: "e1", role: "user", text: "部署新版本", at: "2026-12-10T09:00:00Z", topic: "发版跟踪" },
      { id: "e2", role: "collie", text: "正在构建镜像", at: "2026-12-10T09:01:00Z", re: { entry: "e1" }, topic: "发版跟踪" },
      { id: "e3", role: "collie", text: "镜像构建完成", at: "2026-12-10T09:09:00Z", re: { entry: "e2" }, topic: "发版跟踪" },
    ],
    workers: [{ name: "w-build", label: "构建检查", status: "working", topic: "发版跟踪" }],
    pending: [],
    pinned: [],
  });
  T.renderCollieThreadsMenu();
  assert.equal(thPopList.classList.contains("is-gm-swap"), false, "SSE thread list update must not attach .is-gm-swap");
  assert.equal(
    thPopList.classList._history.some((h) => h[0] === "add" && h[1] === "is-gm-swap"),
    false,
    "SSE thread list update must NEVER trigger is-gm-swap flash",
  );
  assert.equal(animLog.length, 0, "SSE thread list update must not trigger whole-card WAAPI morph");

  // ── Check C: Cold-load reveal (isColdReveal) STILL preserves pure-opacity .is-np-reveal ──
  T.setSidePanePref("none");
  T.syncNotebookVisibility({ immediate: true });
  stepRAF(16); stepRAF(16);
  T.resetColdState();
  let resolveCold = null;
  fetchHandler = () => new Promise((res) => { resolveCold = res; });
  notesBtn.dispatch("click");
  advanceTimers(400);
  resolveCold({
    ok: true, status: 200,
    json: async () => ({
      date: "2026-12-10",
      tasks: [{ id: "tc", title: "冷启动任务", tone: "active" }],
      plans: [{ id: "pc", title: "冷启动目标", status: "doing" }],
      artifacts: [{ path: "~/cold.md", name: "cold.md", title: "冷启动产物", ext: "md" }],
      timers: [{ id: "tmc", spec: "daily 09:00", text: "冷启动定时", next_run: "2026-12-11T09:00:00Z" }],
    }),
  });
  await flushMicrotasks();
  assert.equal(npFilesList.classList.contains("is-np-reveal"), true, "cold reveal keeps pure-opacity .is-np-reveal on files");
  assert.equal(npTimersList.classList.contains("is-np-reveal"), true, "cold reveal keeps pure-opacity .is-np-reveal on timers");
  assert.equal(npFilesList.classList.contains("is-gm-swap"), false, "cold reveal never uses .is-gm-swap");

  console.log("OK_NOTEBOOK_SHADOW_AND_FLASH");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, script, rootDir)
	if err != nil {
		t.Fatalf("notebook shadow & silent refresh contracts failed:\n%s\n%v", strings.TrimSpace(string(out)), err)
	}
	if !strings.Contains(string(out), "OK_NOTEBOOK_SHADOW_AND_FLASH") {
		t.Fatalf("unexpected output: %s", string(out))
	}
}
