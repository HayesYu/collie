package collie

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWorkerStartupHidesRawTerminal(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const cssSrc = fs.readFileSync("web/app.css", "utf8");
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const appSrc = fs.readFileSync("web/app.js", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const demoI18nSrc = fs.readFileSync("docs/demo/i18n.js", "utf8");
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");

// ─── 1. Static CSS / i18n / Demo Sync Contracts ───
for (const [name, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(src.includes(".wd-startup-note"), name + " must style .wd-startup-note");
  assert.ok(src.includes(".wd-startup-note.is-solo"), name + " must center solo .wd-startup-note");
  assert.ok(
    src.includes("#wd-thread.asking > .wd-startup-note") && src.includes("#thread.asking > .wd-startup-note"),
    name + " must hide .wd-startup-note while a confirmation card (.asking) is visible",
  );
}
for (const [name, src] of [["web/i18n.js", i18nSrc], ["docs/demo/i18n.js", demoI18nSrc]]) {
  assert.ok(src.includes('"worker.startingOutput": "正在启动，等待首条输出…"'), name + " must include ZH worker.startingOutput");
  assert.ok(src.includes('"worker.startingOutput": "Starting up…"'), name + " must include EN worker.startingOutput");
}
for (const [name, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  assert.ok(src.includes("renderStartupPlaceholder"), name + " must define renderStartupPlaceholder");
  assert.ok(!src.includes('wdThreadEl.innerHTML = \x60<div class="fallback-note">'), name + " must not inject raw termcard fallback into #wd-thread");
}

// ─── 2. Runtime VM Contracts ───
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
let timerSeq = 1;
const timers = new Map();
function makeEl(id = "", tagName = "DIV") {
  const listeners = new Map(), attrs = new Map(), styles = new Map();
  let _innerHTML = "", _innerHTMLWrites = 0, _popOpen = false;
  const el = {
    id, tagName, value: "", textContent: "",
    get innerHTML() { return _innerHTML; },
    set innerHTML(v) { _innerHTML = String(v); _innerHTMLWrites++; },
    get _innerHTMLWrites() { return _innerHTMLWrites; },
    set _innerHTMLWrites(n) { _innerHTMLWrites = n; },
    get childElementCount() { return el.children.length || (_innerHTML ? 1 : 0); },
    hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
    className: "", title: "", href: "",
    style: {
      transform: "", opacity: "", transition: "", top: "", right: "", left: "",
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    dataset: {}, classList: makeClassList(), children: [], selectedOptions: [], options: [],
    scrollTop: 0, scrollHeight: 800, clientHeight: 600, scrollWidth: 1440, clientWidth: 1440,
    offsetWidth: 480, offsetHeight: 600, offsetLeft: 0, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {},
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath: () => [el], ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    matches(sel) { return sel === ":popover-open" ? _popOpen : false; },
    showPopover() { if (_popOpen) return; _popOpen = true; el.dispatch("toggle", { newState: "open", oldState: "closed" }); },
    hidePopover() { if (!_popOpen) return; _popOpen = false; el.dispatch("toggle", { newState: "closed", oldState: "open" }); },
    querySelector(sel) {
      if (sel === ".thread-skel") return _innerHTML.includes("thread-skel") ? makeEl("skel") : null;
      if (el._qs[sel]) return el._qs[sel];
      const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c;
    },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === "href") el.href = String(v); if (k === "title") el.title = String(v); if (k === "class") el.className = String(v); },
    getAttribute(k) { if (k === "href" && !attrs.has(k)) return el.href; return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest(sel) { return sel === "#worker-drawer" && id === "wd-thread" ? getEl("#worker-drawer") : null; },
    contains(node) { return node === el || el.children.includes(node); },
    append() {}, appendChild(c) { c.parentNode = el; el.children.push(c); return c; },
    remove() {}, after() {}, focus() {}, blur() {}, click() { el.dispatch("click"); }, scrollIntoView() {},
    showModal() { el.open = true; }, close() { el.open = false; },
    getBoundingClientRect() { return { top: 20, bottom: 56, left: 300, right: 336, width: 36, height: 36 }; },
  };
  return el;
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
getEl("#worker-drawer").hidden = true;
getEl("#worker-scrim").hidden = true;
getEl("#thread-drawer").hidden = true;
getEl("#file-view").hidden = true;
getEl("#super-search").hidden = true;
getEl("#collie-menu").hidden = true;
getEl("#wd-live").hidden = true;
getEl("#live").hidden = true;

// Wire #wd-mode-seg buttons (对话 / 屏幕 / 日志)
const wdModeChatBtn = makeEl("wd-mode-chat", "BUTTON"); wdModeChatBtn.dataset.wdMode = "chat";
const wdModeScreenBtn = makeEl("wd-mode-screen", "BUTTON"); wdModeScreenBtn.dataset.wdMode = "screen";
const wdModeLogBtn = makeEl("wd-mode-log", "BUTTON"); wdModeLogBtn.dataset.wdMode = "log";
for (const b of [wdModeChatBtn, wdModeScreenBtn, wdModeLogBtn]) {
  b.closest = (sel) => (sel === "button[data-wd-mode]" ? b : null);
}
getEl("#wd-mode-seg")._qsa["button"] = [wdModeChatBtn, wdModeScreenBtn, wdModeLogBtn];

const docListeners = new Map();
const storage = new Map();
const fetchCalls = [];
const openedES = [];

class FakeEventSource {
  constructor(url) {
    this.url = String(url);
    this.closed = false;
    this._listeners = new Map();
    openedES.push(this);
  }
  addEventListener(type, fn) {
    if (!this._listeners.has(type)) this._listeners.set(type, []);
    this._listeners.get(type).push(fn);
  }
  emit(type, payload) {
    if (this.closed) return;
    const data = typeof payload === "string" ? payload : JSON.stringify(payload);
    for (const fn of [...(this._listeners.get(type) || [])]) fn({ type, data });
  }
  close() { this.closed = true; }
}

const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  activeElement: null,
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => makeEl(tag, tag.toUpperCase()),
  createDocumentFragment: () => makeEl("frag", "FRAGMENT"),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener(type, fn) { if (!docListeners.has(type)) docListeners.set(type, []); docListeners.get(type).push(fn); },
  removeEventListener() {},
};
doc.activeElement = doc.body;

const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
  setTimeout: (fn, ms = 0) => { const id = timerSeq++; timers.set(id, { id, fn, at: nowMs + (Number(ms) || 0) }); return id; },
  clearTimeout: (id) => { timers.delete(id); },
  setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(nowMs); return 1; }, cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { platform: "MacIntel", language: "zh-CN", clipboard: { writeText: async () => {} } },
  isSecureContext: true, innerWidth: 1440, innerHeight: 900,
  CSS: { escape: (s) => String(s), supports: () => false },
  HTMLDialogElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "startup-test-uuid" },
  performance: { now: () => nowMs },
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: FakeEventSource,
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
  matchMedia: (q) => ({ matches: q.includes("max-width: 760px") && ctx.innerWidth <= 760, addEventListener() {} }),
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  fetch: async (url, opts) => {
    fetchCalls.push({ url: String(url), method: opts?.method || "GET", body: opts?.body || "" });
    return { ok: true, status: 200, json: async () => ({ ok: true, models: [], default: "" }) };
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const marker = "  boot();\n})();";
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__test = { setView: (v) => { view = v; }, setCurrent: (c) => { current = c; }, setSup: (s) => { sup = normSup(s); }, setState: (s) => { state = s; }, openWorkerDrawer, closeWorkerDrawer, curWdMode, drawThread, drawFallback, drawWdLive, prefs, store, syncDevModeUI };\n})();",
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__test;

const taskText = "Refactor the drawer startup flow so raw CLI banners never leak into the chat stream.\n\n- Keep task brief visible\n- Preserve approval cards and terminal toggle";
const rawBootBanner = [
  " ██████╗ ██████╗ ██╗     ██╗     ██╗███████╗",
  "Claude Code v2.4.0 · Opus",
  "Loading MCP servers…",
  "❯ ",
].join("\n");

T.setView("collie");
T.setState({
  agents: [
    { pane_id: "w1:p1", name: "fix-boot-ui", label: "优化启动抽屉", kind: "claude", status: "starting", is_agent: true, cwd: "/tmp/demo" },
    { pane_id: "w2:p1", name: "solo-agent", kind: "codex", status: "starting", is_agent: true, cwd: "/tmp/demo" },
  ],
  shells: [
    { pane_id: "w3:p1", name: "logs", kind: "", status: "shell", is_agent: false, cwd: "/tmp/demo" },
  ],
  machines: [],
});
T.setSup({
  router: { status: "idle", alive: true },
  workers: [
    { name: "fix-boot-ui", label: "优化启动抽屉", pane_id: "w1:p1", kind: "claude", status: "starting", task: taskText, cwd: "/tmp/demo", ended: false },
  ],
  entries: [],
});

// Case 1: Startup meta + raw terminal log frames hide ASCII logo/banner/prompt and show only task brief + subtle status note
T.openWorkerDrawer({ worker: "fix-boot-ui", immediate: true });
const es1 = openedES[openedES.length - 1];
assert.ok(es1.url.endsWith("/api/panes/w1%3Ap1/chat"), "worker drawer opens /chat SSE");

es1.emit("meta", { kind: "claude", status: "starting", structured: false });
const wdThread = getEl("#wd-thread");
assert.ok(wdThread.innerHTML.includes("is-task-brief"), "startup state renders task brief card");
assert.ok(wdThread.innerHTML.includes("任务指令"), "startup task brief shows 任务指令 kicker");
assert.ok(wdThread.innerHTML.includes("Refactor the drawer startup flow"), "startup task brief renders task text");
assert.ok(wdThread.innerHTML.includes("wd-startup-note"), "startup state shows subtle startup note");
assert.ok(wdThread.innerHTML.includes("正在启动，等待首条输出…"), "startup note uses restrained ZH copy");
assert.ok(wdThread.innerHTML.includes('class="dot starting" aria-hidden="true"'), "startup dot is marked aria-hidden");
assert.ok(!wdThread.innerHTML.includes("aria-live"), "interstitial startup note must not use live-region spam");
assert.ok(!wdThread.innerHTML.includes("termcard") && !wdThread.innerHTML.includes("fallback-note"), "must not render termcard or fallback-note");

const writesAfterMeta = wdThread._innerHTMLWrites;
es1.emit("log", { text: rawBootBanner });
es1.emit("log", { text: rawBootBanner + "\n⠋ initializing…" });
assert.equal(wdThread._innerHTMLWrites, writesAfterMeta, "repeated raw terminal log ticks must not churn #wd-thread DOM");
assert.ok(!wdThread.innerHTML.includes("Claude Code v2.4.0") && !wdThread.innerHTML.includes("❯") && !wdThread.innerHTML.includes("██████"), "raw terminal banner/logo/prompt must never leak into chat stream");

// Case 2: Empty structured patch keeps task brief + startup note without flicker
es1.emit("reset", {});
es1.emit("patch", { base: 0, from: 0, msgs: [] });
assert.ok(wdThread.innerHTML.includes("is-task-brief") && wdThread.innerHTML.includes("wd-startup-note"), "empty structured patch preserves task brief + startup note");
assert.ok(!wdThread.innerHTML.includes("termcard"), "empty structured patch never leaks termcard");

// Case 2b: Language switch ZH -> EN while starting updates startup placeholder copy cleanly
ctx.window.CollieI18n.setLang("en");
assert.ok(wdThread.innerHTML.includes("Starting up…"), "EN locale renders Starting up…");
assert.ok(wdThread.innerHTML.includes("Task prompt"), "EN locale renders Task prompt kicker");
ctx.window.CollieI18n.setLang("zh");
assert.ok(wdThread.innerHTML.includes("正在启动，等待首条输出…"), "switching back to ZH restores Chinese startup copy");

// Case 3: Startup BLOCKED confirmation dialog renders cleanly & stays clickable while hiding startup note via .asking
es1.emit("live", {
  status: "blocked",
  approval: {
    question: "Do you trust the files in this folder?",
    choices: [
      { label: "Yes, trust this folder", text: "1", current: true },
      { label: "No, exit", text: "2" },
    ],
    screen: "Do you trust the files in this folder?\n❯ 1. Yes, trust this folder\n  2. No, exit",
  },
});
const wdLive = getEl("#wd-live");
assert.equal(wdLive.hidden, false, "startup BLOCKED confirmation card must stay visible");
assert.equal(wdThread.classList.contains("asking"), true, "#wd-thread gets .asking class so .wd-startup-note hides cleanly while task brief remains");
assert.ok(wdLive.innerHTML.includes("Do you trust the files in this folder?"), "confirmation question renders");
assert.ok(wdLive.innerHTML.includes("Yes, trust this folder"), "confirmation choices render");
assert.ok(!wdThread.innerHTML.includes("termcard"), "no raw termcard above confirmation card");

// Clicking choice 0 sends input to pane; clicking data-raw toggles ask-raw terminal peek
(async () => {
  const askEl = makeEl("ask-box");
  const choiceBtn = makeEl("choice-0", "BUTTON");
  choiceBtn.dataset.choice = "0";
  choiceBtn.closest = (sel) => (sel === "button" ? choiceBtn : sel === ".ask" ? askEl : null);
  fetchCalls.length = 0;
  wdLive.dispatch("click", { target: choiceBtn });
  for (let i = 0; i < 8; i++) await Promise.resolve();
  assert.equal(fetchCalls.filter((c) => c.url.includes("/api/panes/w1%3Ap1/text")).length, 1, "clicking confirmation choice dispatches input to pane");

  const rawBtn = makeEl("raw-toggle", "BUTTON");
  rawBtn.setAttribute("data-raw", "");
  rawBtn.closest = (sel) => (sel === "button" ? rawBtn : null);
  wdLive.dispatch("click", { target: rawBtn });
  assert.ok(wdLive.innerHTML.includes("ask-raw"), "clicking 查看终端 inside confirmation card still expands raw dialog terminal");

  // Clearing BLOCKED status removes .asking and hides #wd-live
  es1.emit("live", { status: "starting" });
  assert.equal(wdThread.classList.contains("asking"), false, "resolving dialog clears .asking");
  assert.equal(wdLive.hidden, true, "resolving dialog hides #wd-live");

  // Case 4: Real structured transcript transitions smoothly out of startup placeholder
  es1.emit("patch", {
    base: 0,
    from: 0,
    msgs: [
      { kind: "user", text: taskText },
      { kind: "assistant", text: "Inspecting the worker drawer now." },
      { kind: "tool", name: "Read", input: "web/app.js", output: "ok" },
    ],
  });
  assert.ok(!wdThread.innerHTML.includes("wd-startup-note"), "real transcript replaces startup note");
  assert.ok(wdThread.innerHTML.includes("Inspecting the worker drawer now."), "assistant message renders");

  // Case 5: Top-bar terminal view toggle remains functional (devMode tabs + mobile overflow menu)
  T.store.set("devMode", true);
  T.syncDevModeUI();
  assert.equal(getEl("#wd-mode-seg").hidden, false, "devMode exposes top-bar mode tabs");
  getEl("#wd-mode-seg").dispatch("click", { target: wdModeScreenBtn });
  assert.equal(T.curWdMode(), "screen", "clicking top-bar 屏幕 tab switches to raw terminal view");
  assert.equal(getEl("#wd-viewer").dataset.mode, "screen", "#wd-viewer enters screen mode");
  assert.ok(openedES[openedES.length - 1].url.includes("/stream?mode=screen"), "switching to screen opens /stream?mode=screen");
  getEl("#wd-mode-seg").dispatch("click", { target: wdModeChatBtn });
  assert.equal(T.curWdMode(), "chat", "clicking 对话 tab returns to chat view");

  // Also verify mobile overflow menu terminal toggle with devMode OFF
  T.store.set("devMode", false);
  T.syncDevModeUI();
  assert.equal(getEl("#wd-mp-screen").hidden, false, "mobile overflow 查看终端屏幕 remains available");
  getEl("#wd-mp-screen").dispatch("click");
  assert.equal(T.curWdMode(), "screen", "mobile overflow toggles into terminal view");
  assert.ok(openedES[openedES.length - 1].url.includes("/stream?mode=screen"), "mobile terminal toggle opens /stream?mode=screen");
  getEl("#wd-mp-screen").dispatch("click");
  assert.equal(T.curWdMode(), "chat", "mobile overflow returns to chat view");
  T.closeWorkerDrawer({ immediate: true });

  // Case 7: Live agent without supW.task renders solo startup note; ended historical worker with [] keeps normal .thread-empty
  T.openWorkerDrawer({ paneId: "w2:p1", immediate: true });
  openedES[openedES.length - 1].emit("log", { text: rawBootBanner });
  assert.ok(wdThread.innerHTML.includes("wd-startup-note is-solo"), "agent without task brief centers solo startup note");
  assert.ok(!wdThread.innerHTML.includes("is-task-brief") && !wdThread.innerHTML.includes("termcard"), "no empty brief card or termcard");
  T.closeWorkerDrawer({ immediate: true });

  T.drawThread([], wdThread, "这个任务会话没有消息记录。");
  assert.ok(wdThread.innerHTML.includes("thread-empty") && !wdThread.innerHTML.includes("wd-startup-note"), "non-live empty thread uses standard .thread-empty");

  // Case 8: Standalone #detail (#thread) hides startup raw terminal for live agents, preserves plain shell fallback
  T.setCurrent("w1:p1");
  T.drawFallback(rawBootBanner);
  assert.ok(getEl("#thread").innerHTML.includes("is-task-brief") && getEl("#thread").innerHTML.includes("wd-startup-note"), "standalone agent detail renders task brief + startup note");
  assert.ok(!getEl("#thread").innerHTML.includes("termcard") && !getEl("#thread").innerHTML.includes("Claude Code v2.4.0"), "standalone agent detail hides raw boot terminal");

  T.setCurrent("w3:p1");
  T.drawFallback("$ tail -f app.log");
  assert.ok(getEl("#thread").innerHTML.includes("termcard") && getEl("#thread").innerHTML.includes("tail -f app.log"), "plain non-agent shell keeps terminal fallback");

  console.log("ALL_WORKER_STARTUP_TERM_TESTS_OK");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("worker startup terminal hiding test failed: %v\n%s", err, out)
	}
}
