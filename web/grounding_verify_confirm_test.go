package web

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGroundingVerifyDoubleTapConfirm(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	appCSSPath := filepath.Join(tmpDir, "app.css")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.WriteFile(appCSSPath, AppCSS(), 0o600); err != nil {
		t.Fatalf("write app.css: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const cssSrc = fs.readFileSync(process.argv[2], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const demoJSSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.js"), "utf8");
const demoCSSSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.css"), "utf8");
const demoI18nSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "i18n.js"), "utf8");

function makeClassList(el) {
  const set = new Set();
  const sync = () => { el._className = [...set].join(" "); };
  return {
    _setFromString(s) {
      set.clear();
      for (const c of String(s || "").trim().split(/\s+/)) if (c) set.add(c);
      sync();
    },
    add: (...cs) => { for (const c of cs) if (c) set.add(c); sync(); },
    remove: (...cs) => { for (const c of cs) if (c) set.delete(c); sync(); },
    toggle: (c, f) => {
      const on = f === undefined ? !set.has(c) : !!f;
      if (on) set.add(c); else set.delete(c);
      sync();
      return on;
    },
    contains: (c) => set.has(c),
    toString: () => [...set].join(" "),
  };
}

function makeEl(id = "", tag = "DIV") {
  const subBySel = new Map();
  const el = {
    id,
    tagName: tag,
    hidden: false,
    _className: "",
    _html: "",
    textContent: "",
    title: "",
    value: "",
    checked: false,
    disabled: false,
    open: false,
    dataset: {},
    style: { setProperty() {}, removeProperty() {}, getPropertyValue() { return ""; } },
    attrs: {},
    children: [],
    parentNode: null,
    parentElement: null,
    scrollTop: 0,
    scrollHeight: 400,
    clientHeight: 400,
    offsetHeight: 20,
    setAttribute(k, v) {
      this.attrs[k] = String(v);
      if (k === "class") this.classList._setFromString(v);
      if (k === "title") this.title = String(v);
      if (k === "disabled") this.disabled = true;
      if (k.startsWith("data-")) {
        const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        this.dataset[dk] = String(v);
      }
    },
    getAttribute(k) {
      return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null;
    },
    removeAttribute(k) {
      delete this.attrs[k];
      if (k === "disabled") this.disabled = false;
      if (k.startsWith("data-")) {
        const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        delete this.dataset[dk];
      }
    },
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {},
    append() {},
    prepend() {},
    appendChild(c) { if (c) c.parentNode = this; this.children.push(c); return c; },
    removeChild(c) {
      const i = this.children.indexOf(c);
      if (i >= 0) this.children.splice(i, 1);
      if (c) c.parentNode = null;
      return c;
    },
    insertBefore(c) { return this.appendChild(c); },
    remove() {},
    replaceWith() {},
    focus() {},
    blur() {},
    scrollTo() {},
    scrollIntoView() {},
    querySelector(sel) {
      if (subBySel.has(sel)) return subBySel.get(sel);
      for (const ch of this.children) {
        if (sel.startsWith(".") && ch.classList?.contains(sel.slice(1))) return ch;
      }
      const created = makeEl("", "DIV");
      subBySel.set(sel, created);
      return created;
    },
    querySelectorAll() { return []; },
    closest(sel) {
      if (sel === "[data-grounding-verify]" && this.dataset?.groundingVerify) return this;
      if (sel === "#thread-drawer" && this._inDrawer) return { id: "thread-drawer" };
      return null;
    },
    contains() { return false; },
    matches() { return false; },
    getBoundingClientRect() { return { top: 0, bottom: 0, left: 0, right: 0, width: 100, height: 20 }; },
    get className() { return this._className; },
    set className(v) { this.classList._setFromString(v); },
    get innerHTML() { return this._html; },
    set innerHTML(v) { this._html = String(v || ""); },
  };
  el.classList = makeClassList(el);
  return el;
}

function makeGroundingBtnFromHtml(html, opts = {}) {
  const btn = makeEl("", "BUTTON");
  btn._inDrawer = !!opts.inDrawer;
  const clsM = html.match(/\bclass="([^"]*)"/);
  if (clsM) btn.setAttribute("class", clsM[1]);
  const idM = html.match(/\bdata-grounding-verify="([^"]*)"/);
  if (idM) btn.setAttribute("data-grounding-verify", idM[1]);
  const sigM = html.match(/\bdata-grounding-sig="([^"]*)"/);
  if (sigM) btn.setAttribute("data-grounding-sig", sigM[1]);
  const ttlM = html.match(/\btitle="([^"]*)"/);
  if (ttlM) btn.setAttribute("title", ttlM[1]);
  const ariaM = html.match(/\baria-label="([^"]*)"/);
  if (ariaM) btn.setAttribute("aria-label", ariaM[1]);
  const ico = makeEl("", "SPAN");
  ico.setAttribute("class", "gr-ico");
  const icoM = html.match(/<span class="gr-ico"[^>]*>([\s\S]*?)<\/span>/);
  ico.innerHTML = icoM ? icoM[1] : "";
  const lbl = makeEl("", "SPAN");
  lbl.setAttribute("class", "gr-lbl");
  const lblM = html.match(/<span class="gr-lbl">([\s\S]*?)<\/span>/);
  lbl.textContent = lblM ? lblM[1] : "";
  btn.appendChild(ico);
  btn.appendChild(lbl);
  btn.querySelector = (sel) => {
    if (sel === ".gr-ico") return ico;
    if (sel === ".gr-lbl") return lbl;
    return null;
  };
  return btn;
}

// Controlled fake clock so 3000ms confirmation timeout is deterministic and instant.
let nowMs = 10_000;
let nextTimerId = 1;
const timers = new Map();
const clearedTimerIds = [];
function fakeSetTimeout(fn, delay = 0) {
  const id = nextTimerId++;
  timers.set(id, { id, fn, due: nowMs + Math.max(0, Number(delay) || 0), delay: Number(delay) || 0 });
  return id;
}
function fakeClearTimeout(id) {
  if (timers.has(id)) {
    timers.delete(id);
    clearedTimerIds.push(id);
  }
}
function advanceMs(ms) {
  nowMs += ms;
  while (true) {
    let earliest = null;
    for (const t of timers.values()) {
      if (t.due <= nowMs && (!earliest || t.due < earliest.due || (t.due === earliest.due && t.id < earliest.id))) {
        earliest = t;
      }
    }
    if (!earliest) break;
    timers.delete(earliest.id);
    earliest.fn();
  }
}

const byId = new Map();
const getEl = (id, tag = "DIV") => {
  if (!byId.has(id)) byId.set(id, makeEl(id, tag));
  return byId.get(id);
};
getEl("super-thread").parentElement = getEl("super-scroller");
getEl("super-thread").parentNode = getEl("super-scroller");
const docListeners = new Map();
const renderedButtons = [];

const doc = {
  documentElement: makeEl("html", "HTML"),
  body: makeEl("body", "BODY"),
  hidden: false,
  visibilityState: "visible",
  title: "Collie",
  hasFocus: () => true,
  getElementById: (id) => getEl(id),
  querySelector: (sel) => (sel && sel.startsWith("#") ? getEl(sel.slice(1)) : null),
  querySelectorAll: (sel) => {
    const m = String(sel || "").match(/^\[data-grounding-verify="(.+)"\]$/);
    if (!m) return [];
    const targetId = m[1].replace(/\\(.)/g, "$1");
    return renderedButtons.filter((b) => b.dataset?.groundingVerify === targetId);
  },
  addEventListener(type, fn) {
    if (!docListeners.has(type)) docListeners.set(type, []);
    docListeners.get(type).push(fn);
  },
  removeEventListener() {},
  dispatchEvent() {},
  createElement: (tag) => makeEl("", String(tag || "DIV").toUpperCase()),
  createDocumentFragment: () => makeEl("", "#FRAG"),
};

const fetchCalls = [];
let nextSayMode = "resolve";
let pendingSayResolve = null;
let confirmDialogCalled = 0;
let alertDialogCalled = 0;

const store = new Map();
const win = {
  document: doc,
  location: { hash: "#/collie", href: "http://127.0.0.1/#/collie", origin: "http://127.0.0.1", pathname: "/", search: "" },
  history: { replaceState() {}, pushState() {} },
  navigator: { userAgent: "node", language: "zh-CN", languages: ["zh-CN"] },
  localStorage: {
    getItem: (k) => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => { store.set(k, String(v)); },
    removeItem: (k) => { store.delete(k); },
  },
  sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
  addEventListener() {},
  removeEventListener() {},
  dispatchEvent() {},
  Event: class { constructor(t) { this.type = t; } },
  CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
  setTimeout: fakeSetTimeout,
  clearTimeout: fakeClearTimeout,
  setInterval: () => 1,
  clearInterval() {},
  requestAnimationFrame: () => 1,
  cancelAnimationFrame() {},
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  HTMLDialogElement: class {},
  EventSource: class { close() {} addEventListener() {} },
  CSS: { escape: (s) => String(s) },
  confirm: () => { confirmDialogCalled++; return true; },
  alert: () => { alertDialogCalled++; },
  fetch: (url, init = {}) => {
    const u = String(url || "");
    if (u.includes("/api/super/say")) {
      const parsedBody = init.body ? JSON.parse(String(init.body)) : {};
      fetchCalls.push({ url: u, method: init.method || "GET", body: parsedBody });
      if (nextSayMode === "reject") {
        nextSayMode = "resolve";
        return Promise.resolve({
          ok: false,
          status: 500,
          headers: { get: () => "application/json" },
          text: async () => JSON.stringify({ error: "boom" }),
          json: async () => ({ error: "boom" }),
        });
      }
      if (nextSayMode === "manual") {
        nextSayMode = "resolve";
        return new Promise((resolve) => {
          pendingSayResolve = () => resolve({
            ok: true,
            status: 200,
            headers: { get: () => "application/json" },
            text: async () => JSON.stringify({ ok: true, entry: "e-new", trigger: "t-new" }),
            json: async () => ({ ok: true, entry: "e-new", trigger: "t-new" }),
          });
        });
      }
      return Promise.resolve({
        ok: true,
        status: 200,
        headers: { get: () => "application/json" },
        text: async () => JSON.stringify({ ok: true, entry: "e-new", trigger: "t-new" }),
        json: async () => ({ ok: true, entry: "e-new", trigger: "t-new" }),
      });
    }
    return new Promise(() => {});
  },
  AbortController,
  Date,
  URL,
  URLSearchParams,
  Map,
  Set,
  WeakMap,
  WeakSet,
  Promise,
  Error,
  RegExp,
  JSON,
  Math,
  Number,
  String,
  Boolean,
  Array,
  Object,
  Symbol,
  Intl,
  console,
  innerWidth: 1280,
  innerHeight: 800,
  devicePixelRatio: 1,
  performance: { now: () => nowMs },
};
win.window = win;
win.self = win;
win.globalThis = win;

const ctx = vm.createContext(win);
vm.runInContext(i18nSrc, ctx);
win.CollieI18n.setLang("zh", { persist: false, notify: false });

const hookCode = "\n  window.__verifyHook = {\n" +
  "    setSup(v) { sup = v; },\n" +
  "    setState(v) { state = v; },\n" +
  "    setView(v) { view = v; },\n" +
  "    renderBtn: (e, variant) => renderGroundingHintBtnHtml(e, variant),\n" +
  "    requestVerify: (el) => requestGroundingVerify(el),\n" +
  "    clearConfirm: (id) => clearGroundingVerifyConfirm(id),\n" +
  "    getState: (id) => groundingVerifyState.get(id) || \"\",\n" +
  "    getConfirmId: () => groundingVerifyConfirmId,\n" +
  "    hasTimer: () => !!groundingVerifyConfirmTimer,\n" +
  "    confirmMs: () => GROUNDING_VERIFY_CONFIRM_MS,\n" +
  "  };\n})();";
const patched = appSrc.replace(/\}\)\(\);\s*$/, hookCode);
assert.ok(patched.includes("__verifyHook"), "failed to inject __verifyHook");
vm.runInContext(patched, ctx);

const hook = win.__verifyHook;
assert.equal(hook.confirmMs(), 3000, "confirmation window must be 3000ms");

const entry1 = {
  id: "e1",
  role: "collie",
  thread: "chat:main",
  topic: "核查主题",
  text: "线上服务目前版本是 v0.4.8。",
  at: "2026-12-10T09:00:00Z",
  grounding: { mode: "memory" },
};
const entry2 = {
  id: "e2",
  role: "collie",
  thread: "chat:main",
  topic: "核查主题B",
  text: "当前队列积压大约 30 条。",
  at: "2026-12-10T09:01:00Z",
  grounding: { mode: "no_check" },
};
const entry3 = {
  id: "e3",
  role: "collie",
  thread: "chat:main",
  topic: "核查主题C",
  text: "今天发布窗口是 18:00。",
  at: "2026-12-10T09:02:00Z",
  grounding: { mode: "memory" },
};

hook.setState({ machines: [], agents: [] });
hook.setView("collie");
hook.setSup({
  router: { alive: true, status: "idle" },
  pending: [],
  pinned: [],
  workers: [],
  entries: [entry1, entry2, entry3],
});

// Clear any boot timers scheduled during app.js initialization.
timers.clear();
clearedTimerIds.length = 0;

function fireDocClick(btn) {
  let prevented = false;
  const ev = {
    target: btn,
    preventDefault() { prevented = true; },
    stopPropagation() {},
  };
  for (const fn of (docListeners.get("click") || [])) {
    fn(ev);
  }
  return prevented;
}

function fireDocEscape(btn) {
  let prevented = false;
  let stopped = false;
  const ev = {
    key: "Escape",
    target: btn,
    preventDefault() { prevented = true; },
    stopPropagation() { stopped = true; },
  };
  for (const fn of (docListeners.get("keydown") || [])) {
    fn(ev);
  }
  return { prevented, stopped };
}

(async () => {
  // Render entry1 in both main chat and thread drawer, plus entry2 and entry3.
  const btn1Main = makeGroundingBtnFromHtml(hook.renderBtn(entry1, "main"));
  const btn1Drawer = makeGroundingBtnFromHtml(hook.renderBtn(entry1, "drawer"), { inDrawer: true });
  const btn2Main = makeGroundingBtnFromHtml(hook.renderBtn(entry2, "main"));
  const btn3Main = makeGroundingBtnFromHtml(hook.renderBtn(entry3, "main"));
  renderedButtons.push(btn1Main, btn1Drawer, btn2Main, btn3Main);

  // Initial state sanity checks.
  assert.equal(btn1Main.querySelector(".gr-lbl").textContent, "仅凭记忆");
  assert.equal(btn1Main.classList.contains("is-warn"), true);
  assert.equal(btn1Main.classList.contains("is-confirming"), false);
  assert.equal(btn2Main.querySelector(".gr-lbl").textContent, "未查实况");

  // 1) First click: enters confirming state in-place (both main & drawer), does NOT send or open native dialogs.
  const prev1 = fireDocClick(btn1Main);
  assert.equal(prev1, true, "click on verify button should preventDefault");
  assert.equal(fetchCalls.length, 0, "first click must NOT trigger send");
  assert.equal(confirmDialogCalled, 0, "must never call window.confirm");
  assert.equal(alertDialogCalled, 0, "must never call window.alert");
  assert.equal(hook.getState("e1"), "confirming");
  assert.equal(hook.getConfirmId(), "e1");
  assert.equal(hook.hasTimer(), true);
  for (const b of [btn1Main, btn1Drawer]) {
    assert.equal(b.classList.contains("is-confirming"), true, "button must have .is-confirming");
    assert.equal(b.classList.contains("is-warn"), false, "button must leave .is-warn while confirming");
    assert.equal(b.getAttribute("data-grounding-confirm"), "1");
    assert.equal(b.disabled, false, "confirming button must remain enabled for second click");
    assert.equal(b.querySelector(".gr-lbl").textContent, "确认核查？");
    assert.equal(b.getAttribute("title"), "再次点击发送实时核查请求（3 秒后自动取消）");
    assert.ok(b.getAttribute("aria-label").startsWith("确认核查？"), "aria-label must include visible label (WCAG 2.5.3)");
    assert.equal(b.getAttribute("aria-pressed"), null, "label-changing button must not set aria-pressed");
    assert.equal(b.dataset.groundingSig, "zh|memory|confirming");
  }

  // 2) Auto-revert after 3000ms without second click.
  advanceMs(2999);
  assert.equal(hook.getState("e1"), "confirming", "must still be confirming at 2999ms");
  assert.equal(btn1Main.classList.contains("is-confirming"), true);
  advanceMs(1);
  assert.equal(hook.getState("e1"), "", "must auto-revert at 3000ms");
  assert.equal(hook.getConfirmId(), "");
  assert.equal(hook.hasTimer(), false);
  assert.equal(fetchCalls.length, 0, "timeout revert must never send");
  for (const b of [btn1Main, btn1Drawer]) {
    assert.equal(b.classList.contains("is-confirming"), false);
    assert.equal(b.classList.contains("is-warn"), true);
    assert.equal(b.getAttribute("data-grounding-confirm"), null);
    assert.equal(b.querySelector(".gr-lbl").textContent, "仅凭记忆");
    assert.equal(b.getAttribute("title"), "本条仅凭记忆回复，点击让 Collie 现场核查");
    assert.equal(b.getAttribute("aria-label"), "仅凭记忆，点击让 Collie 现场核查");
    assert.equal(b.dataset.groundingSig, "zh|memory|");
  }

  // 3) Second click within 3000ms clears timer, enters verifying, sends once, then switches to requested state.
  fireDocClick(btn1Main);
  assert.equal(hook.getState("e1"), "confirming");
  assert.equal(fetchCalls.length, 0);
  advanceMs(1500);
  const clearedBeforeSecond = clearedTimerIds.length;
  nextSayMode = "manual";
  const reqPromise = hook.requestVerify(btn1Main);
  assert.equal(clearedTimerIds.length, clearedBeforeSecond + 1, "second click must clear confirm timer immediately");
  assert.equal(hook.getConfirmId(), "");
  assert.equal(hook.hasTimer(), false);
  assert.equal(hook.getState("e1"), "sending");
  assert.equal(btn1Main.classList.contains("is-verifying"), true);
  assert.equal(btn1Main.disabled, true);
  assert.equal(btn1Main.getAttribute("aria-busy"), "true");
  assert.equal(btn1Main.querySelector(".gr-lbl").textContent, "核查中…");
  assert.equal(fetchCalls.length, 1, "second click must trigger exactly one /api/super/say request");
  assert.equal(fetchCalls[0].body.reply_to, "e1");
  assert.equal(fetchCalls[0].body.topic, "核查主题");
  assert.equal(fetchCalls[0].body.text, "请实时核查上面这条回复里的关键信息，有出入直接纠正");

  // Resolve in-flight request -> switches to checkmark "已请求核查" state.
  pendingSayResolve();
  await reqPromise;
  assert.equal(hook.getState("e1"), "sent");
  for (const b of [btn1Main, btn1Drawer]) {
    assert.equal(b.classList.contains("is-verified-req"), true);
    assert.equal(b.classList.contains("is-confirming"), false);
    assert.equal(b.disabled, true);
    assert.equal(b.getAttribute("aria-busy"), null);
    assert.equal(b.getAttribute("data-grounding-confirm"), null);
    assert.equal(b.querySelector(".gr-lbl").textContent, "已请求核查");
    assert.ok(b.querySelector(".gr-ico").innerHTML.includes("M3.4 8.4l2.9 3 6.3-6.5"), "sent state must render checkmark icon");
  }
  advanceMs(5000);
  assert.equal(hook.getState("e1"), "sent", "sent state must persist after timer window");

  // 4) Clicking another message's verify button automatically cancels the previous confirming button.
  fireDocClick(btn2Main);
  assert.equal(hook.getState("e2"), "confirming");
  assert.equal(hook.getConfirmId(), "e2");
  assert.equal(btn2Main.classList.contains("is-confirming"), true);
  assert.equal(btn2Main.querySelector(".gr-lbl").textContent, "确认核查？");

  const clearedBeforeSwitch = clearedTimerIds.length;
  fireDocClick(btn3Main);
  assert.equal(clearedTimerIds.length, clearedBeforeSwitch + 1, "switching to another bubble must clear prior confirm timer");
  assert.equal(hook.getState("e2"), "", "prior bubble confirming state must be canceled");
  assert.equal(btn2Main.classList.contains("is-confirming"), false);
  assert.equal(btn2Main.classList.contains("is-warn"), true);
  assert.equal(btn2Main.querySelector(".gr-lbl").textContent, "未查实况");
  assert.equal(hook.getState("e3"), "confirming");
  assert.equal(hook.getConfirmId(), "e3");
  assert.equal(btn3Main.classList.contains("is-confirming"), true);
  assert.equal(btn3Main.querySelector(".gr-lbl").textContent, "确认核查？");
  assert.equal(fetchCalls.length, 1, "clicking another verify button must not send for either bubble");

  // Confirming entry3 sends only for entry3; entry2 stays untouched.
  await hook.requestVerify(btn3Main);
  assert.equal(fetchCalls.length, 2);
  assert.equal(fetchCalls[1].body.reply_to, "e3");
  assert.equal(hook.getState("e3"), "sent");
  assert.equal(hook.getState("e2"), "");

  // 5) English i18n + Escape cancel + send error recovery.
  win.CollieI18n.setLang("en", { persist: false, notify: false });
  fireDocClick(btn2Main);
  assert.equal(hook.getState("e2"), "confirming");
  assert.equal(btn2Main.querySelector(".gr-lbl").textContent, "Confirm verify?");
  assert.equal(btn2Main.getAttribute("title"), "Click again to send live verification request (cancels in 3s)");
  assert.ok(btn2Main.getAttribute("aria-label").startsWith("Confirm verify?"), "English aria-label must start with visible label");

  // Pressing Escape while focused on the confirming button cancels cleanly.
  const escRes = fireDocEscape(btn2Main);
  assert.equal(escRes.prevented, true);
  assert.equal(hook.getState("e2"), "");
  assert.equal(hook.hasTimer(), false);
  assert.equal(btn2Main.classList.contains("is-warn"), true);
  assert.equal(btn2Main.querySelector(".gr-lbl").textContent, "Unverified");

  // Failed send resets back to .is-warn cleanly so user can retry.
  fireDocClick(btn2Main);
  nextSayMode = "reject";
  await hook.requestVerify(btn2Main);
  assert.equal(fetchCalls.length, 3);
  assert.equal(hook.getState("e2"), "", "failed send must clear verifying state");
  assert.equal(btn2Main.classList.contains("is-warn"), true);
  assert.equal(btn2Main.disabled, false);
  assert.equal(btn2Main.querySelector(".gr-lbl").textContent, "Unverified");

  // 6) Static CSS / JS / i18n / docs/demo parity checks.
  for (const [name, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoJSSrc]]) {
    assert.ok(src.includes("var GROUNDING_VERIFY_CONFIRM_MS = 3000;"), name + " missing 3000ms confirm constant");
    assert.ok(src.includes("function armGroundingVerifyConfirm("), name + " missing armGroundingVerifyConfirm");
    assert.ok(src.includes("function clearGroundingVerifyConfirm("), name + " missing clearGroundingVerifyConfirm");
    assert.ok(src.includes("function applyGroundingHintBtnState("), name + " missing applyGroundingHintBtnState");
    assert.ok(!src.includes("window.confirm(") && !src.includes("window.alert("), name + " must not use native confirm/alert popups");
  }
  for (const [name, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCSSSrc]]) {
    assert.ok(src.includes(".grounding-btn.is-confirming"), name + " missing .is-confirming styles");
    assert.ok(src.includes("var(--collie-attn, var(--attn))"), name + " must use theme token for confirming color");
    assert.ok(src.includes("background: var(--attn-soft);"), name + " must use --attn-soft for confirming highlight");
    assert.ok(src.includes("box-shadow: inset 0 0 0 1px var(--attn-line);"), name + " must use inset shadow without border reflow");
    assert.ok(src.includes("transition: opacity 150ms ease;"), name + " must preserve base opacity transition");
    assert.ok(src.includes("#v-collie .say.has-grounding .msg:not(.show-time) .msg-acts > .grounding-btn.is-confirming"), name + " missing touch visibility rule for .is-confirming");
    assert.ok(src.includes(".msg-acts button.grounding-btn:not(.is-confirming):is(:hover, :active, :focus-visible)"), name + " touch hover/active rule must not strip .is-confirming highlight");
    assert.ok(src.includes(".grounding-btn.is-confirming:not(:focus-visible)"), name + " missing forced-colors fallback for .is-confirming");
  }
  for (const [name, src] of [["web/i18n.js", i18nSrc], ["docs/demo/i18n.js", demoI18nSrc]]) {
    for (const req of [
      '"grounding.confirm": "确认核查？"',
      '"grounding.confirmTitle": "再次点击发送实时核查请求（3 秒后自动取消）"',
      '"grounding.confirmAria": "确认核查？再次点击发送实时核查请求，3 秒后自动取消"',
      '"grounding.confirm": "Confirm verify?"',
      '"grounding.confirmTitle": "Click again to send live verification request (cancels in 3s)"',
      '"grounding.confirmAria": "Confirm verify? Click again to send live verification request, cancels in 3s"',
    ]) {
      assert.ok(src.includes(req), name + " missing i18n key " + req);
    }
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	if out, err := runNodeScript(t, ".", script, appJSPath, appCSSPath); err != nil {
		t.Fatalf("node grounding verify double-tap confirm test failed: %v\n%s", err, out)
	}
}
