package collie

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestAutoNavQueueInPlaceContract locks the #t17505 sidebar 「自动化」 queued
// state replacement contracts:
//   - static HTML/CSS/i18n/demo anchors (DOM id compatibility for #nav-queue,
//     retired pill box, tabular-nums + compositor-only breathing dot with
//     reduced-motion opt-in & background pause, desktop 34px / mobile 40px
//     zero height drift);
//   - Node VM runtime state transitions for queued=0 -> queued=3 -> queued=0
//     recovery, peer request recovery, intErr=1 highest priority (with queued
//     count surfaced in tooltip), and zh/en runtime parity.
func TestAutoNavQueueInPlaceContract(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	root := filepath.Join("..", "..")
	readRepo := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}
	indexHTML := readRepo(filepath.Join("web", "index.html"))
	appCSS := readRepo(filepath.Join("web", "app.css"))
	i18nJS := readRepo(filepath.Join("web", "i18n.js"))
	demoCSS := readRepo(filepath.Join("docs", "demo", "app.css"))
	demoI18n := readRepo(filepath.Join("docs", "demo", "i18n.js"))

	mustContain := func(haystack, needle, what string) {
		t.Helper()
		if !strings.Contains(haystack, needle) {
			t.Errorf("auto nav queue contract: %s missing %q", what, needle)
		}
	}

	// 1) Static DOM id compatibility & CSS rules
	mustContain(indexHTML, `id="nav-auto"`, "nav-auto anchor kept")
	mustContain(indexHTML, `class="auto-meta" id="nav-auto-sub"`, "nav-auto-sub meta span kept")
	mustContain(indexHTML, `id="nav-int-err"`, "nav-int-err pill id kept")
	mustContain(indexHTML, `id="nav-queue"`, "nav-queue DOM id preserved for compatibility")
	mustContain(indexHTML, `id="rail-auto"`, "rail-auto id kept")
	mustContain(indexHTML, `id="rail-auto-dot"`, "rail-auto-dot id kept")

	mustContain(appCSS, `.side.is-plan-a .nav-auto-slim .auto-meta.is-queued`, "in-place queued meta style")
	mustContain(appCSS, `font-variant-numeric: tabular-nums;`, "tabular-nums on auto-meta")
	mustContain(appCSS, `.side.is-plan-a .nav-auto-slim .auto-meta.is-queued::before`, "lightweight breathing dot")
	mustContain(appCSS, `@keyframes auto-queue-breathe`, "compositor breathing keyframes")
	mustContain(appCSS, `html.is-bg .side.is-plan-a .nav-auto-slim .auto-meta.is-queued::before`, "pause breathing dot in background tab")
	mustContain(appCSS, `.side.is-plan-a .nav-auto-slim .nav-auto-pills:not(:has(> :not([hidden]))) { display: none; }`, "collapse empty pills wrapper so no phantom flex gap remains")
	mustContain(appCSS, `.side.is-plan-a .nav-auto-slim #nav-queue { display: none !important; }`, "retire #nav-queue pill box visually")
	mustContain(appCSS, `min-height: 34px;`, "desktop #nav-auto 34px height preserved")
	mustContain(appCSS, `min-height: 40px; padding: 8px 10px;`, "mobile #nav-auto 40px height preserved")

	// Demo sync guard
	mustContain(demoCSS, `.auto-meta.is-queued`, "docs/demo/app.css synced with web/app.css")
	if i18nJS != demoI18n {
		t.Errorf("docs/demo/i18n.js is out of sync with web/i18n.js (run sh scripts/demo.sh)")
	}

	// 2) Bilingual i18n keys present in BOTH D.zh and D.en
	keys := []string{
		"side.autoQueued",
		"side.autoQueuedTip",
		"side.autoQueuedTipSub",
		"side.autoErrQueuedTip",
	}
	for _, k := range keys {
		if n := strings.Count(i18nJS, `"`+k+`":`); n != 2 {
			t.Errorf("i18n key %s must be defined once in D.zh and once in D.en (found %d)", k, n)
		}
	}

	// 3) Runtime Node VM behavioral contract
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const appSrc = fs.readFileSync("web/app.js", "utf8");
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const marker = "  boot();\n})();";
assert.ok(appSrc.includes(marker), "app.js keeps boot tail marker");

function makeClassList() {
  const set = new Set();
  return {
    add() { for (const c of arguments) if (c) set.add(c); },
    remove() { for (const c of arguments) set.delete(c); },
    toggle(c, f) { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
    contains(c) { return set.has(c); },
    toString() { return Array.from(set).join(" "); },
  };
}

function makeEl(id) {
  const attrs = new Map();
  return {
    id, tagName: "DIV", value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, className: "", title: "",
    style: { setProperty() {}, removeProperty() {} },
    dataset: {}, classList: makeClassList(), children: [],
    scrollTop: 0, scrollHeight: 200, clientHeight: 200, clientWidth: 400,
    offsetWidth: 400, offsetHeight: 40, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {},
    addEventListener() {}, removeEventListener() {},
    querySelector(sel) { if (!this._qs[sel]) this._qs[sel] = makeEl(id + ":" + sel); return this._qs[sel]; },
    querySelectorAll(sel) { return this._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; }, contains() { return false; },
    append() {}, remove() {}, after() {}, focus() {}, click() {}, scrollIntoView() {},
    getBoundingClientRect() { return { top: 0, bottom: 34, left: 0, right: 260, width: 260, height: 34 }; },
  };
}

const storage = new Map();
const bySel = new Map();
function getEl(sel) {
  if (!bySel.has(sel)) { const el = makeEl(sel); el.parentElement = makeEl(sel + ":parent"); bySel.set(sel, el); }
  return bySel.get(sel);
}
const doc = {
  documentElement: makeEl("html"), body: makeEl("body"),
  hidden: false, hasFocus() { return true; },
  createElement(tag) { return makeEl(tag); },
  getElementById(id) { return getEl("#" + id); },
  querySelector(sel) { return sel === "dialog[open]" ? null : getEl(sel); },
  querySelectorAll() { return []; },
  addEventListener() {}, removeEventListener() {},
};
const ctx = {
  console, document: doc, window: null, globalThis: null,
  location: { hash: "#/collie", search: "", pathname: "/", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie" },
  history: { state: {}, replaceState() {}, pushState() {}, back() {} },
  navigator: { userAgent: "NodeTest", platform: "Linux", language: "zh-CN", languages: ["zh-CN", "zh"] },
  localStorage: {
    getItem(k) { return storage.has(k) ? storage.get(k) : null; },
    setItem(k, v) { storage.set(k, String(v)); },
    removeItem(k) { storage.delete(k); },
  },
  matchMedia() { return { matches: false, addEventListener() {}, addListener() {}, removeEventListener() {} }; },
  MutationObserver: class { observe() {} disconnect() {} },
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  isSecureContext: true, innerWidth: 1440, innerHeight: 900,
  CSS: { escape(s) { return String(s); }, supports() { return true; } },
  URL, URLSearchParams, Blob, Uint8Array, TextEncoder, atob, AbortController,
  crypto: { randomUUID() { return "aq-uuid-1"; } },
  performance: { now() { return 1000; } },
  requestAnimationFrame(fn) { try { fn(1000); } catch (e) {} return 0; },
  cancelAnimationFrame() {},
  setTimeout() { return 0; }, clearTimeout() {},
  setInterval() { return 0; }, clearInterval() {},
  queueMicrotask, addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  Event, CustomEvent, HTMLDialogElement: { prototype: {} },
  getComputedStyle() { return { getPropertyValue() { return ""; } }; },
  getSelection() { return { isCollapsed: true, toString() { return ""; } }; },
  fetch: async () => ({ ok: true, status: 200, headers: { get() { return ""; } }, json: async () => ({ ok: true }) }),
};
ctx.window = ctx;
ctx.globalThis = ctx;
vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const expose = "  globalThis.__T = { setState: (s) => { state = s; }, setSup: (s) => { sup = normSup(s); }, setExt: (e) => { ext = e; }, setHist: (h) => { hist = h || []; }, renderSide, formatAutoNavSub };\n})();";
vm.runInNewContext(appSrc.replace(marker, expose), ctx, { filename: "web/app.js" });
const T = ctx.__T;

const baseState = { ok: true, agents: [], shells: [], machines: [{ id: "", name: "hub", local: true, online: true }] };
T.setState(baseState);
T.setExt([]);
T.setHist([]);

const sub = getEl("#nav-auto-sub");
const navAuto = getEl("#nav-auto");
const railAuto = getEl("#rail-auto");
const navQueue = getEl("#nav-queue");
const navIntErr = getEl("#nav-int-err");
const railDot = getEl("#rail-auto-dot");

// 1) Normal idle state (queued=0, intErr=0)
T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 0, timers_count: 4,
  integrations_summary: { connected: 2, error: 0 },
});
T.renderSide();
assert.equal(sub.textContent, "2 接入 · 4 定时");
assert.equal(sub.classList.contains("is-queued"), false);
assert.equal(sub.classList.contains("is-err"), false);
assert.equal(navQueue.hidden, true);
assert.equal(navQueue.textContent, "");
assert.equal(navIntErr.hidden, true);
assert.equal(railDot.hidden, true);
assert.equal(navAuto.title, "自动化 · 2 接入 · 4 定时");

// 2) Queued state (queued=3, intErr=0): replaces #nav-auto-sub in place, #nav-queue stays hidden
T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 3, timers_count: 4,
  integrations_summary: { connected: 2, error: 0 },
});
T.renderSide();
assert.equal(sub.textContent, "排队 3");
assert.equal(sub.classList.contains("is-queued"), true);
assert.equal(sub.classList.contains("is-err"), false);
assert.equal(sub.title, "自动化 · 3 条消息排队中 · 2 接入 · 4 定时");
assert.equal(navAuto.title, "自动化 · 3 条消息排队中 · 2 接入 · 4 定时");
assert.equal(railAuto.title, "自动化 · 3 条消息排队中 · 2 接入 · 4 定时");
assert.equal(navQueue.hidden, true, "#nav-queue pill must remain hidden when queued > 0");
assert.equal(navQueue.textContent, "", "#nav-queue text must remain empty");
assert.equal(navIntErr.hidden, true);
assert.equal(railDot.hidden, false, "collapsed rail dot stays visible while queued > 0");

// 2b) Queued state with empty integrations & timers: clean tooltip without trailing separator
T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 2, timers_count: 0,
  integrations_summary: { connected: 0, error: 0 },
});
T.renderSide();
assert.equal(sub.textContent, "排队 2");
assert.equal(sub.title, "自动化 · 2 条消息排队中");

// 2c) Queued takes precedence over peer request while intErr === 0, and recovers to peer request when queued returns to 0
T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 3, timers_count: 2,
  integrations_summary: { connected: 1, error: 0 },
  peers_summary: { enabled: true, active: 1, pending_incoming: 1 },
});
T.renderSide();
assert.equal(sub.textContent, "排队 3");
assert.equal(sub.classList.contains("is-queued"), true);
assert.equal(sub.title, "自动化 · 3 条消息排队中 · 1 条狗友申请 · 2 定时");

T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 0, timers_count: 2,
  integrations_summary: { connected: 1, error: 0 },
  peers_summary: { enabled: true, active: 1, pending_incoming: 1 },
});
T.renderSide();
assert.equal(sub.textContent, "1 条狗友申请 · 2 定时");
assert.equal(sub.classList.contains("is-queued"), false);
assert.equal(sub.classList.contains("is-err"), false);
assert.equal(railDot.hidden, true);

// 3) Integration error (intErr=1) takes highest priority over queued=3; tooltip includes both
T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 3, timers_count: 4,
  integrations_summary: { connected: 1, error: 1 },
});
T.renderSide();
assert.equal(sub.textContent, "1 接入异常 · 4 定时");
assert.equal(sub.classList.contains("is-err"), true);
assert.equal(sub.classList.contains("is-queued"), false);
assert.equal(sub.title, "1 个外部接入异常 · 3 条消息排队中，点开检查");
assert.equal(navAuto.title, "1 个外部接入异常 · 3 条消息排队中，点开检查");
assert.equal(railAuto.title, "1 个外部接入异常 · 3 条消息排队中，点开检查");
assert.equal(navIntErr.hidden, false);
assert.equal(navIntErr.textContent, "1");
assert.equal(navQueue.hidden, true, "#nav-queue pill stays hidden even during intErr + queued");
assert.equal(navQueue.textContent, "");

// 3b) Integration error without queued keeps standard error tooltip
T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 0, timers_count: 4,
  integrations_summary: { connected: 1, error: 1 },
});
T.renderSide();
assert.equal(sub.textContent, "1 接入异常 · 4 定时");
assert.equal(sub.title, "1 个外部接入异常，点开检查接入状态");

// 4) Negative / missing queued treated as 0
assert.deepEqual(
  Object.assign({}, T.formatAutoNavSub({ queued: -5, integrations_summary: { connected: 1, error: 0 }, timers_count: 1 })),
  { text: "1 接入 · 1 定时", err: false, title: "" },
);

// 5) English runtime parity across all three states
ctx.CollieI18n.setLang("en", { notify: false, persist: false });
T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 3, timers_count: 4,
  integrations_summary: { connected: 2, error: 0 },
});
T.renderSide();
assert.equal(sub.textContent, "Queued 3");
assert.equal(sub.classList.contains("is-queued"), true);
assert.equal(sub.classList.contains("is-err"), false);
assert.equal(sub.title, "Automation · 3 queued · 2 active · 4 timers");
assert.equal(navQueue.hidden, true);

T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 3, timers_count: 0,
  integrations_summary: { connected: 0, error: 0 },
});
T.renderSide();
assert.equal(sub.textContent, "Queued 3");
assert.equal(sub.title, "Automation · 3 queued");

T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 3, timers_count: 4,
  integrations_summary: { connected: 1, error: 1 },
});
T.renderSide();
assert.equal(sub.textContent, "1 err · 4 timers");
assert.equal(sub.classList.contains("is-err"), true);
assert.equal(sub.classList.contains("is-queued"), false);
assert.equal(sub.title, "1 integration error(s) · 3 queued — click to inspect");
assert.equal(navQueue.hidden, true);

T.setSup({
  router: { status: "idle", alive: true }, entries: [], workers: [],
  queued: 0, timers_count: 4,
  integrations_summary: { connected: 2, error: 0 },
});
T.renderSide();
assert.equal(sub.textContent, "2 active · 4 timers");
assert.equal(sub.classList.contains("is-queued"), false);
assert.equal(sub.classList.contains("is-err"), false);

console.log("OK: auto nav queue in-place replacement contract (zh/en, 3 states, #nav-queue hidden) passed");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("auto nav queue VM contract failed: %v\n%s", err, string(out))
	}
	t.Logf("auto nav queue contract output:\n%s", string(out))
}
