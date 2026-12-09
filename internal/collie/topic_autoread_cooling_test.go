package collie

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebTopicAutoreadPresenceGateAndCoolingBuffer(t *testing.T) {
	t.Parallel()
	requireNode(t)

	rootDir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}

	// Ensure docs/demo/app.js stays in sync with web/app.js.
	webApp, err := readWebBundleFile(filepath.Join(rootDir, "web", "app.js"))
	if err != nil {
		t.Fatalf("read web/app.js: %v", err)
	}
	demoApp, err := os.ReadFile(filepath.Join(rootDir, "docs", "demo", "app.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app.js: %v", err)
	}
	wantDemo := strings.NewReplacer(
		`src="/icon.svg"`, `src="icon.svg"`,
		`"/icon.svg"`, `"icon.svg"`,
		`"/avatars/`, `"avatars/`,
		`"/vendor/`, `"vendor/`,
		`"/api/qr?text=`, `"demo-qr.png?text=`,
		"`/api/qr?text=", "`demo-qr.png?text=",
	).Replace(string(webApp))
	if string(demoApp) != wantDemo {
		t.Fatalf("docs/demo/app.js is out of sync with web/app.js; run `sh scripts/demo.sh`")
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const rootDir = process.argv[1];
const i18nSrc = fs.readFileSync(path.join(rootDir, "web", "i18n.js"), "utf8");
const appTargets = [
  { label: "web/app.js", file: path.join(rootDir, "web", "app.js") },
  { label: "docs/demo/app.js", file: path.join(rootDir, "docs", "demo", "app.js") },
];

function createHarness(label, appSrc, opts = {}) {
  let fakeNow = Date.parse("2026-12-09T10:00:00.000Z");
  let timerSeq = 0;
  const timers = new Map();
  let layoutNodes = [];
  let defaultRowHeight = opts.rowHeight || 110;
  let docHidden = !!opts.hidden;
  let winFocused = opts.focused !== undefined ? !!opts.focused : true;
  const sharedStorage = opts.storage || new Map();
  const readCalls = [];

  class FakeDate extends Date {
    constructor(...args) {
      if (args.length === 0) super(fakeNow);
      else super(...args);
    }
    static now() { return fakeNow; }
  }

  function makeClassList() {
    const set = new Set();
    return {
      add: (...cs) => { for (const c of cs) if (c) set.add(c); },
      remove: (...cs) => { for (const c of cs) set.delete(c); },
      toggle: (c, f) => {
        const on = f === undefined ? !set.has(c) : !!f;
        if (on) set.add(c); else set.delete(c);
        return on;
      },
      contains: (c) => set.has(c),
      toString: () => [...set].join(" "),
    };
  }

  function makeEl(tag = "DIV", id = "") {
    const attrs = new Map();
    const listeners = new Map();
    if (id) attrs.set("id", id);
    const el = {
      nodeType: 1,
      tagName: String(tag).toUpperCase(),
      id,
      hidden: false,
      disabled: false,
      open: false,
      value: "",
      textContent: "",
      _innerHTML: "",
      className: "",
      title: "",
      dataset: {},
      classList: makeClassList(),
      children: [],
      scrollTop: 0,
      scrollHeight: 600,
      clientHeight: 600,
      clientWidth: 900,
      offsetWidth: 300,
      offsetHeight: 600,
      offsetParent: {},
      isConnected: true,
      style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => "" },
      _qs: {},
      get innerHTML() { return el._innerHTML; },
      set innerHTML(v) { el._innerHTML = String(v ?? ""); },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      addEventListener(type, fn) {
        if (!listeners.has(type)) listeners.set(type, []);
        listeners.get(type).push(fn);
      },
      removeEventListener(type, fn) {
        const list = listeners.get(type);
        if (!list) return;
        const i = list.indexOf(fn);
        if (i >= 0) list.splice(i, 1);
      },
      dispatch(type, ev = {}) {
        const e = {
          type, target: el, currentTarget: el, defaultPrevented: false,
          preventDefault() { this.defaultPrevented = true; },
          stopPropagation() {},
          composedPath: () => [el],
          ...ev,
        };
        for (const fn of [...(listeners.get(type) || [])]) fn(e);
        return e;
      },
      querySelector(sel) {
        if (sel === "dialog[open]") return null;
        if (!el._qs[sel]) el._qs[sel] = makeEl("DIV");
        return el._qs[sel];
      },
      querySelectorAll() { return []; },
      closest() { return null; },
      contains() { return false; },
      appendChild(c) { el.children.push(c); return c; },
      append(...cs) { for (const c of cs) el.appendChild(c); },
      insertBefore(c) { return el.appendChild(c); },
      removeChild(c) { return c; },
      replaceChildren(...cs) { el.children = [...cs]; },
      remove() {},
      focus() {},
      blur() {},
      scrollTo(o) { if (o && typeof o.top === "number") el.scrollTop = o.top; return Promise.resolve(); },
      getBoundingClientRect() {
        return { top: 0, left: 0, right: el.clientWidth || 900, bottom: el.clientHeight || 600, width: el.clientWidth || 900, height: el.clientHeight || 600 };
      },
    };
    for (const k of ["parentNode", "parentElement"]) {
      Object.defineProperty(el, k, { value: null, writable: true, enumerable: false, configurable: true });
    }
    Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), {
      value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">",
      enumerable: false,
      configurable: true,
    });
    return el;
  }

  const bySel = new Map();
  function getEl(sel) {
    if (!bySel.has(sel)) {
      const el = makeEl(sel.includes("input") ? "TEXTAREA" : "DIV", sel.startsWith("#") ? sel.slice(1) : "");
      el.parentElement = makeEl("DIV", sel + ":parent");
      bySel.set(sel, el);
    }
    return bySel.get(sel);
  }
  for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"]]) {
    const f = getEl(formSel);
    f._qs["textarea"] = getEl(inputSel);
    f._qs[".send"] = makeEl("BUTTON");
    f._qs[".files"] = makeEl("DIV");
    f._qs[".attach"] = makeEl("BUTTON");
    f._qs['input[type="file"]'] = makeEl("INPUT");
  }
  getEl("#thread-drawer").hidden = true;
  getEl("#thread-scrim").hidden = true;
  getEl("#file-view").hidden = true;
  getEl("#worker-drawer").hidden = true;
  getEl("#notes-pane").classList.add("is-hidden");

  const threadBox = getEl("#super-thread");
  const scroller = threadBox.parentElement;
  scroller.clientHeight = 600;
  scroller.clientWidth = 900;
  let scrollerTop = 0;
  Object.defineProperty(scroller, "scrollTop", {
    get() { return scrollerTop; },
    set(v) {
      const maxTop = Math.max(0, (scroller.scrollHeight || 0) - (scroller.clientHeight || 0));
      scrollerTop = Math.max(0, Math.min(maxTop, Number(v) || 0));
    },
  });
  scroller.getBoundingClientRect = () => ({
    top: 0, left: 0, right: scroller.clientWidth, bottom: scroller.clientHeight,
    width: scroller.clientWidth, height: scroller.clientHeight,
  });

  let unreadSepNode = null;
  function rebuildLayout(html) {
    layoutNodes = [];
    unreadSepNode = null;
    let y = 20;
    const re = /id="unread-sep"(?:\s+data-first-unread="([^"]+)")?|data-id="(e\d+|_p\d+|[a-z]+\d+)"/g;
    let m;
    while ((m = re.exec(html)) !== null) {
      if (m[0].startsWith('id="unread-sep"')) {
        const sepY = y;
        const sep = makeEl("DIV", "unread-sep");
        if (m[1]) sep.dataset.firstUnread = m[1];
        sep.getBoundingClientRect = () => ({
          top: sepY - scroller.scrollTop,
          bottom: sepY + 24 - scroller.scrollTop,
          left: 0, right: 760, width: 760, height: 24,
        });
        unreadSepNode = sep;
        y += 32;
        continue;
      }
      const id = m[2];
      const h = defaultRowHeight;
      const node = makeEl("DIV", "msg:" + id);
      node.dataset.id = id;
      node.y = y;
      node.h = h;
      node.getBoundingClientRect = () => ({
        top: node.y - scroller.scrollTop,
        bottom: node.y + node.h - scroller.scrollTop,
        left: 0, right: 760, width: 760, height: node.h,
      });
      node.closest = () => node;
      layoutNodes.push(node);
      y += h + 16;
    }
    scroller.scrollHeight = Math.max(scroller.clientHeight, y + 24);
  }
  Object.defineProperty(threadBox, "innerHTML", {
    get() { return threadBox._innerHTML; },
    set(v) { threadBox._innerHTML = String(v ?? ""); rebuildLayout(threadBox._innerHTML); },
  });
  threadBox.querySelector = (sel) => {
    if (sel === "#unread-sep") return unreadSepNode;
    const dm = sel.match(/data-id="([^"]+)"/);
    if (dm) return layoutNodes.find((n) => n.dataset.id === dm[1]) || null;
    return null;
  };
  threadBox.querySelectorAll = (sel) => {
    if (sel.includes(".msg[data-id]")) return layoutNodes;
    return [];
  };

  const docListeners = new Map();
  const winListeners = new Map();
  const doc = {
    documentElement: makeEl("HTML"),
    body: makeEl("BODY"),
    get hidden() { return docHidden; },
    set hidden(v) { docHidden = !!v; },
    hasFocus: () => winFocused && !docHidden,
    createElement: (tag) => makeEl(tag),
    createDocumentFragment: () => makeEl("DIV"),
    getElementById: (id) => getEl("#" + id),
    querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
    querySelectorAll: () => [],
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = docListeners.get(type);
      if (!list) return;
      const i = list.indexOf(fn);
      if (i >= 0) list.splice(i, 1);
    },
    dispatch(type, ev = {}) {
      for (const fn of [...(docListeners.get(type) || [])]) fn({ type, ...ev });
    },
  };

  const ctx = {
    console: { log() {}, info() {}, warn() {}, error() {} },
    document: doc,
    window: null,
    location: { hash: "#/collie", search: "", pathname: "/", origin: "http://127.0.0.1:7788", hostname: "127.0.0.1" },
    history: { state: {}, replaceState() {}, back() {} },
    navigator: { language: "zh-CN", languages: ["zh-CN"], userAgent: "NodeTest", platform: "Linux" },
    localStorage: {
      getItem: (k) => (sharedStorage.has(k) ? sharedStorage.get(k) : null),
      setItem: (k, v) => sharedStorage.set(k, String(v)),
      removeItem: (k) => sharedStorage.delete(k),
    },
    innerWidth: 1440,
    innerHeight: 900,
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    requestAnimationFrame: (fn) => { fn(fakeNow); return 0; },
    cancelAnimationFrame() {},
    setTimeout: (fn, ms = 0) => {
      const id = ++timerSeq;
      timers.set(id, { fn, at: fakeNow + Math.max(0, Number(ms) || 0) });
      return id;
    },
    clearTimeout: (id) => { timers.delete(id); },
    setInterval: () => 0,
    clearInterval() {},
    addEventListener(type, fn) {
      if (!winListeners.has(type)) winListeners.set(type, []);
      winListeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = winListeners.get(type);
      if (!list) return;
      const i = list.indexOf(fn);
      if (i >= 0) list.splice(i, 1);
    },
    dispatchEvent(ev) {
      for (const fn of [...(winListeners.get(ev?.type) || [])]) fn(ev);
      return true;
    },
    Event: typeof Event !== "undefined" ? Event : class { constructor(t) { this.type = t; } },
    CustomEvent: typeof CustomEvent !== "undefined" ? CustomEvent : class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    TextEncoder, TextDecoder, AbortController,
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    fetch: async (url, init = {}) => {
      const u = String(url || "");
      if (u.startsWith("/api/chat/read")) {
        const body = init.body ? JSON.parse(init.body) : {};
        readCalls.push(String(body.entry_id || ""));
        return {
          ok: true, status: 200,
          headers: { get: () => "application/json" },
          json: async () => ({ ok: true, last_read_entry_id: body.entry_id || "" }),
          text: async () => JSON.stringify({ ok: true, last_read_entry_id: body.entry_id || "" }),
        };
      }
      return { ok: false, status: 401, headers: { get: () => "application/json" }, json: async () => ({}), text: async () => "{}" };
    },
    Date: FakeDate,
    URL, URLSearchParams, Math, Map, Set, WeakMap, Array, Object, String, Number, Boolean, RegExp, JSON, Promise, Error,
    TypeError, Uint8Array, Intl,
    performance: { now: () => fakeNow },
    encodeURIComponent, decodeURIComponent,
    CSS: { escape: (s) => String(s).replace(/([^\w-])/g, "\\$1"), supports: () => true },
    HTMLDialogElement: { prototype: {} },
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;
  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx, { filename: "i18n.js" });

  const hook = [
    "window.__coolTest = {",
    "  setView: (v) => { view = v; },",
    "  setBooted: (b) => { booted = !!b; liveSuperSynced = !!b; },",
    "  setState: (st) => { localState = Object.assign({ agents: [], shells: [], workspaces: [], panes: [], ok: true }, st); state = mergedState(); },",
    "  setSup: (s) => { sup = normSup(s); },",
    "  renderSuper: (o) => renderSuper(o),",
    "  renderCollieThreadsMenu: (info, es) => renderCollieThreadsMenu(info, es),",
    "  syncNotebookVisibility: (o) => syncNotebookVisibility(o),",
    "  persistSidePanePref: (p) => persistSidePanePref(p),",
    "  setReadCursorId: (id) => { readCursorId = id || ''; serverReadCursorId = id || ''; },",
    "  setLiveSSEHealthy: () => { liveEv = { readyState: 1, close() {} }; lastSSEActivityAt = Date.now(); },",
    "  isUserRecentlyActive: () => isUserRecentlyActive(),",
    "  getState: () => ({ readCursorId, serverReadCursorId, sessionUnreadMarkerId, lastUserActiveAt, topicDwellCount: _topicDwellTimers.size }),",
    "  isTopicUnread: (rootId) => {",
    "    const info = computeReplyThreads(allKnownEntries());",
    "    const th = info.allThreads.get(rootId);",
    "    return th ? { cursor: isTopicCursorUnread(th), visual: isTopicVisuallyUnread(th) } : null;",
    "  },",
    "};",
  ].join("\n");
  const idx = appSrc.lastIndexOf("})();");
  assert.ok(idx > 0, label + ": expected IIFE closing");
  vm.runInContext(appSrc.slice(0, idx) + hook + appSrc.slice(idx), ctx, { filename: label });
  ctx.window.CollieI18n.setLang("zh");

  const advanceTime = (ms) => {
    const target = fakeNow + ms;
    while (true) {
      let nextId = null, nextAt = Infinity;
      for (const [id, t] of timers.entries()) {
        if (t.at <= target && t.at < nextAt) { nextAt = t.at; nextId = id; }
      }
      if (nextId == null) break;
      const item = timers.get(nextId);
      timers.delete(nextId);
      fakeNow = item.at;
      item.fn();
    }
    fakeNow = target;
  };
  const splitSections = () => {
    const html = getEl("#collie-threads-list").innerHTML;
    const parts = html.split("np-th-sec-inactive");
    return { activeHtml: parts[0] || "", historyHtml: parts[1] || "", fullHtml: html };
  };
  const parseRows = (html = getEl("#collie-threads-list").innerHTML) => html.match(/<button[^>]*class="th-pop-item[\s\S]*?<\/button>/g) || [];
  const rowOf = (rootId) => parseRows().find((h) => h.includes('data-th-pick="' + rootId + '"')) || "";
  const rowOrder = () => parseRows().map((h) => (h.match(/data-th-pick="([^"]+)"/) || [])[1]);

  return {
    T: ctx.window.__coolTest,
    ctx, doc, getEl, scroller, storage: sharedStorage, readCalls,
    now: () => fakeNow,
    setHidden: (v) => { docHidden = !!v; },
    setFocused: (v) => { winFocused = !!v; },
    dispatchDoc: (type, ev = {}) => doc.dispatch(type, ev),
    dispatchWin: (type, ev = {}) => ctx.dispatchEvent({ type, ...ev }),
    advanceTime, splitSections, parseRows, rowOf, rowOrder,
    hasUnreadSep: () => !!unreadSepNode,
    unreadSepId: () => unreadSepNode?.dataset?.firstUnread || "",
  };
}

async function runSuite(label, appSrc) {
  // ── 1) Idle at bottom (>45s): new message must NOT advance read cursor, must NOT suppress unread at 0ms, and must stay in active section ──
  {
    const H = createHarness(label + " [afk-bottom]", appSrc);
    const tsMinAgo = (m) => new Date(H.now() - m * 60000).toISOString();
    const baseEntries = [
      { id: "e1", role: "user", text: "排查同步任务", at: tsMinAgo(6), topic: "同步任务排查" },
      { id: "e2", role: "collie", text: "收到，我开始查日志。", at: tsMinAgo(5), re: { entry: "e1" }, topic: "同步任务排查" },
      { id: "e3", role: "user", text: "好的，出结果告诉我。", at: tsMinAgo(4), re: { entry: "e2" }, topic: "同步任务排查" },
    ];
    H.T.setView("collie");
    H.T.setBooted(true);
    H.T.setState({ agents: [] });
    H.T.setReadCursorId("e3");
    H.T.setSup({ router: { status: "idle", alive: true }, last_read_entry_id: "e3", entries: baseEntries, workers: [], pending: [] });
    H.T.persistSidePanePref("none");
    H.T.syncNotebookVisibility({ immediate: true });
    H.T.renderSuper({ force: true, unreadAnchor: true });
    assert.equal(H.T.isUserRecentlyActive(), true, label + " [1]: initially active right after load");

    // User leaves desk for 50s (> USER_ACTIVE_WINDOW_MS = 45000ms) while staying at bottom in focused foreground tab.
    H.advanceTime(50000);
    assert.equal(H.T.isUserRecentlyActive(), false, label + " [1]: user becomes inactive after >45s without interaction");

    const nextEntries = [
      ...baseEntries,
      { id: "e4", role: "collie", text: "定位到了：重试退避参数偏小，已整理修复建议。", at: new Date(H.now()).toISOString(), re: { entry: "e3" }, topic: "同步任务排查" },
    ];
    H.T.setSup({ router: { status: "idle", alive: true }, last_read_entry_id: "e3", entries: nextEntries, workers: [], pending: [] });
    H.T.renderSuper();
    H.advanceTime(5000); // well past 450ms main debounce and 1400ms topic dwell

    assert.equal(H.T.getState().readCursorId, "e3", label + " [1]: idle bottom tab must NOT advance main readCursorId");
    assert.equal(H.readCalls.length, 0, label + " [1]: idle bottom tab must send 0 /api/chat/read requests");
    assert.equal(H.hasUnreadSep(), true, label + " [1]: #unread-sep divider must render for AFK unread");
    assert.equal(H.unreadSepId(), "e4", label + " [1]: #unread-sep must mark first AFK unread e4");
    assert.equal(H.T.getState().topicDwellCount, 0, label + " [1]: idle bottom tab must NOT arm topic dwell timer");
    assert.equal(H.T.isTopicUnread("e1")?.cursor, true, label + " [1]: topic stays cursor-unread while idle");
    assert.equal(H.T.isTopicUnread("e1")?.visual, true, label + " [1]: topic stays visually-unread while idle");
    const { activeHtml, historyHtml } = H.splitSections();
    assert.ok(activeHtml.includes('data-th-pick="e1"'), label + " [1]: unread topic stays in active section (does not sink to history)");
    assert.ok(!historyHtml.includes('data-th-pick="e1"'), label + " [1]: unread topic must NOT sink into history section");
    assert.ok(H.rowOf("e1").includes('data-th-unread="1"') && H.rowOf("e1").includes('class="th-pop-dot is-unread"'), label + " [1]: topic row shows unread dot");
    assert.equal(H.getEl("#open-notes-dot").hidden, false, label + " [1]: collapsed notebook dot lights up");
    assert.equal(H.getEl("#collie-threads-dot").hidden, false, label + " [1]: threads tab dot lights up");

    // Upward wheel after AFK must NOT immediately swallow bottom unread.
    H.dispatchDoc("wheel", { deltaY: -120 });
    H.advanceTime(2000);
    assert.equal(H.T.getState().readCursorId, "e3", label + " [1]: wheel up must NOT schedule bottom read");
    assert.equal(H.readCalls.length, 0, label + " [1]: wheel up must NOT POST /api/chat/read");

    // Go idle again (>45s), then real pointerdown resumes passive read: 450ms main cursor, 1.4s topic dwell -> stays in active cooling area!
    H.advanceTime(46000);
    H.dispatchDoc("pointerdown");
    H.advanceTime(500);
    assert.equal(H.T.getState().readCursorId, "e4", label + " [1]: pointerdown resumes 450ms main cursor advancement");
    assert.equal(H.readCalls.length, 1, label + " [1]: pointerdown triggers /api/chat/read after 450ms");
    assert.equal(H.T.isTopicUnread("e1").visual, true, label + " [1]: topic stays visually unread until 1.4s dwell completes");

    H.advanceTime(1000);
    assert.equal(H.T.isTopicUnread("e1")?.cursor, false, label + " [1]: topic clears cursor-unread after 1.4s dwell");
    assert.equal(H.T.isTopicUnread("e1")?.visual, false, label + " [1]: topic clears visually-unread after 1.4s dwell");
    const afterRead = H.splitSections();
    assert.ok(afterRead.activeHtml.includes('data-th-pick="e1"'), label + " [1]: freshly read formed topic stays in active section during 30m cooling buffer");
    assert.ok(H.rowOf("e1").includes('class="th-pop-dot is-idle"') && !H.rowOf("e1").includes('data-th-unread="1"'), label + " [1]: cooled topic renders quiet idle dot");
  }

  // ── 2) Active user chatting: no 0ms visual suppression; 1.4s dwell clears unread and keeps topic in active zone ──
  {
    const H = createHarness(label + " [active-chat-dwell]", appSrc);
    const tsMinAgo = (m) => new Date(H.now() - m * 60000).toISOString();
    const baseEntries = [
      { id: "e10", role: "user", text: "检查构建脚本", at: tsMinAgo(3), topic: "构建脚本检查" },
      { id: "e11", role: "collie", text: "正在查看脚本。", at: tsMinAgo(2), re: { entry: "e10" }, topic: "构建脚本检查" },
      { id: "e12", role: "user", text: "顺便看下缓存目录。", at: tsMinAgo(1), re: { entry: "e11" }, topic: "构建脚本检查" },
    ];
    H.T.setView("collie");
    H.T.setBooted(true);
    H.T.setState({ agents: [] });
    H.T.setReadCursorId("e12");
    H.T.setSup({ router: { status: "idle", alive: true }, last_read_entry_id: "e12", entries: baseEntries, workers: [], pending: [] });
    H.T.renderSuper({ force: true, unreadAnchor: true });

    // User interacts via keydown, then reply arrives 10s later (< 45s).
    H.dispatchDoc("keydown", { key: "a" });
    H.advanceTime(10000);
    assert.equal(H.T.isUserRecentlyActive(), true, label + " [2]: user is active 10s after keydown");

    const withReply = [
      ...baseEntries,
      { id: "e13", role: "collie", text: "构建脚本和缓存目录都核对完了，没有异常。", at: new Date(H.now()).toISOString(), re: { entry: "e12" }, topic: "构建脚本检查" },
    ];
    H.T.setSup({ router: { status: "idle", alive: true }, last_read_entry_id: "e12", entries: withReply, workers: [], pending: [] });
    H.T.renderSuper();

    // At 0ms (same frame): NO 0ms suppression! Topic must be visibly unread while 1.4s dwell is armed.
    assert.equal(H.T.getState().topicDwellCount, 1, label + " [2]: active user arms 1.4s topic dwell timer");
    assert.equal(H.T.isTopicUnread("e10")?.cursor, true, label + " [2]: topic is cursor-unread at 0ms");
    assert.equal(H.T.isTopicUnread("e10")?.visual, true, label + " [2]: topic is NOT visually suppressed at 0ms");
    assert.ok(H.rowOf("e10").includes('data-th-unread="1"') && H.rowOf("e10").includes('class="th-pop-cue is-unread"'), label + " [2]: topic shows unread dot and cue before 1.4s dwell");

    // At 600ms (> 450ms main debounce, < 1400ms topic dwell): main cursor advances, topic still waits for dwell.
    H.advanceTime(600);
    assert.equal(H.T.getState().readCursorId, "e13", label + " [2]: main readCursorId advances after 450ms while user is active");
    assert.equal(H.readCalls.length, 1, label + " [2]: /api/chat/read called once after 450ms");
    assert.equal(H.T.isTopicUnread("e10").visual, true, label + " [2]: topic stays unread at 600ms (< 1400ms)");

    // At 1500ms (> 1400ms): topic clears unread, persists cursor, switches to quiet is-idle dot, and stays in active section!
    H.advanceTime(900);
    assert.equal(H.T.isTopicUnread("e10")?.cursor, false, label + " [2]: topic clears cursor-unread after 1.4s dwell");
    assert.equal(H.T.isTopicUnread("e10")?.visual, false, label + " [2]: topic clears visually-unread after 1.4s dwell");
    const persisted = JSON.parse(H.storage.get("collie.topicRead") || "null");
    assert.equal(persisted?.topics?.["t:构建脚本检查"]?.id, "e13", label + " [2]: topic read cursor e13 persisted after 1.4s dwell");
    const sec = H.splitSections();
    assert.ok(sec.activeHtml.includes('data-th-pick="e10"'), label + " [2]: formed topic stays in active section after dwell clears unread");
    assert.ok(!sec.historyHtml.includes('data-th-pick="e10"'), label + " [2]: formed topic must NOT immediately drop into history");
    assert.ok(H.rowOf("e10").includes('class="th-pop-dot is-idle"') && !H.rowOf("e10").includes("th-pop-cue"), label + " [2]: cooled active topic uses quiet is-idle dot without cue");
    assert.equal(H.getEl("#open-notes-dot").hidden, true, label + " [2]: cooled active topic does NOT light collapsed notebook dot");
    assert.equal(H.getEl("#collie-threads-dot").hidden, true, label + " [2]: cooled active topic does NOT light threads tab dot");
  }

  // ── 3) Returning to visible/focus without real interaction must NOT swallow unread (even if away <45s) ──
  for (const interactEv of ["pointerdown", "keydown", "touchstart", "wheel"]) {
    const H = createHarness(label + " [visible-focus-" + interactEv + "]", appSrc);
    const tsMinAgo = (m) => new Date(H.now() - m * 60000).toISOString();
    const baseEntries = [
      { id: "e20", role: "user", text: "验证切屏恢复", at: tsMinAgo(4), topic: "切屏恢复话题" },
      { id: "e21", role: "collie", text: "准备好了。", at: tsMinAgo(3), re: { entry: "e20" }, topic: "切屏恢复话题" },
      { id: "e22", role: "user", text: "我切出去看一下文档。", at: tsMinAgo(2), re: { entry: "e21" }, topic: "切屏恢复话题" },
    ];
    H.T.setView("collie");
    H.T.setBooted(true);
    H.T.setLiveSSEHealthy();
    H.T.setState({ agents: [] });
    H.T.setReadCursorId("e22");
    H.T.setSup({ router: { status: "idle", alive: true }, last_read_entry_id: "e22", entries: baseEntries, workers: [], pending: [] });
    H.T.renderSuper({ force: true, unreadAnchor: true });

    // User interacts, then hides tab and blurs only 5s later (still well within 45s of prior interaction!).
    H.dispatchDoc("pointerdown");
    H.advanceTime(5000);
    H.setHidden(true);
    H.dispatchDoc("visibilitychange");
    H.setFocused(false);
    H.dispatchWin("blur");

    // New short reply arrives while hidden.
    H.advanceTime(3000);
    const withUnread = [
      ...baseEntries,
      { id: "e23", role: "collie", text: "切屏期间的新回复，不应在切回瞬间被吞。", at: new Date(H.now()).toISOString(), re: { entry: "e22" }, topic: "切屏恢复话题" },
    ];
    H.T.setSup({ router: { status: "idle", alive: true }, last_read_entry_id: "e22", entries: withUnread, workers: [], pending: [] });
    H.T.renderSuper();

    // Return to visible + focus WITHOUT any pointerdown/keydown/wheel/touchstart.
    H.setHidden(false);
    H.setFocused(true);
    H.dispatchDoc("visibilitychange");
    H.dispatchWin("focus");
    // Even an extra SSE re-render while visible before real interaction must NOT swallow!
    H.T.renderSuper();
    H.advanceTime(5000);

    assert.equal(H.T.isUserRecentlyActive(), false, label + " [3/" + interactEv + "]: returning to visible+focus without interaction stays inactive");
    assert.equal(H.T.getState().readCursorId, "e22", label + " [3/" + interactEv + "]: visible+focus alone must NOT advance main readCursorId");
    assert.equal(H.readCalls.length, 0, label + " [3/" + interactEv + "]: visible+focus alone must NOT POST /api/chat/read");
    assert.equal(H.T.getState().topicDwellCount, 0, label + " [3/" + interactEv + "]: visible+focus alone must NOT arm topic dwell");
    assert.equal(H.T.isTopicUnread("e20")?.cursor, true, label + " [3/" + interactEv + "]: topic remains cursor-unread until first real interaction");
    assert.equal(H.T.isTopicUnread("e20")?.visual, true, label + " [3/" + interactEv + "]: topic remains visually-unread until first real interaction");

    // First real interaction resumes passive read cleanly.
    H.dispatchDoc(interactEv, interactEv === "wheel" ? { deltaY: 60 } : { key: "ArrowDown" });
    assert.equal(H.T.isUserRecentlyActive(), true, label + " [3/" + interactEv + "]: " + interactEv + " marks user active");
    H.advanceTime(500);
    assert.equal(H.T.getState().readCursorId, "e23", label + " [3/" + interactEv + "]: main readCursorId advances 450ms after " + interactEv);
    assert.equal(H.readCalls.length, 1, label + " [3/" + interactEv + "]: /api/chat/read fires once after " + interactEv);
    H.advanceTime(1000);
    assert.equal(H.T.isTopicUnread("e20")?.cursor, false, label + " [3/" + interactEv + "]: topic clears cursor-unread 1.4s after " + interactEv);
    assert.equal(H.T.isTopicUnread("e20")?.visual, false, label + " [3/" + interactEv + "]: topic clears visually-unread 1.4s after " + interactEv);
    assert.ok(H.splitSections().activeHtml.includes('data-th-pick="e20"'), label + " [3/" + interactEv + "]: read topic stays in active section during cooling buffer");
  }

  // ── 4) 30m cooling buffer: 5m formed stays active (quiet is-idle), 35m formed sinks to history, 2m stub sinks to history, priority order preserved ──
  {
    const baseNow = Date.parse("2026-12-09T10:00:00.000Z");
    const coolingStorage = new Map();
    // Seed topicRead base at e69 so ONLY e72 (未读话题) is unread.
    coolingStorage.set("collie.topicRead", JSON.stringify({ v: 1, base: { id: "e69", n: 69, at: baseNow - 25 * 60000 }, topics: {} }));
    const H = createHarness(label + " [cooling-30m]", appSrc, { storage: coolingStorage });
    const tsMinAgo = (m) => new Date(H.now() - m * 60000).toISOString();
    const coolingEntries = [
      // Tier 0: stuck worker (-40m)
      { id: "e1", role: "user", text: "部署检查", at: tsMinAgo(42), topic: "卡住话题" },
      { id: "e2", role: "collie", text: "wk-stuck 等审批。", at: tsMinAgo(41), re: { entry: "e1" }, topic: "卡住话题", worker: "wk-stuck" },
      { id: "e3", role: "user", text: "知道了。", at: tsMinAgo(40), re: { entry: "e2" }, topic: "卡住话题" },
      // Tier 1: pending --opt (-38m)
      { id: "e10", role: "user", text: "选配置", at: tsMinAgo(39), topic: "待确认话题" },
      { id: "e11", role: "collie", text: "用方案一还是二？", at: tsMinAgo(38), re: { entry: "e10" }, topic: "待确认话题", options: ["方案一", "方案二"] },
      // Tier 3: running worker (-36m)
      { id: "e20", role: "user", text: "跑基准", at: tsMinAgo(37), topic: "进行中话题" },
      { id: "e21", role: "collie", text: "wk-run 正在跑。", at: tsMinAgo(36), re: { entry: "e20" }, topic: "进行中话题" },
      { id: "e22", role: "user", text: "好。", at: tsMinAgo(36), re: { entry: "e21" }, topic: "进行中话题" },
      // Tier 4: waiting timer (-50m)
      { id: "e30", role: "user", text: "半小时后巡检", at: tsMinAgo(52), topic: "等待定时话题" },
      { id: "e31", role: "collie", text: "已设置定时巡检。", at: tsMinAgo(51), re: { entry: "e30" }, topic: "等待定时话题" },
      { id: "e32", role: "user", text: "谢谢。", at: tsMinAgo(50), re: { entry: "e31" }, topic: "等待定时话题" },
      // Tier 5: formed read topic 5m ago (3 msgs) -> MUST stay in active section with quiet is-idle dot!
      { id: "e40", role: "user", text: "梳理文档结构", at: tsMinAgo(8), topic: "五分钟近期话题" },
      { id: "e41", role: "collie", text: "已整理好目录。", at: tsMinAgo(6), re: { entry: "e40" }, topic: "五分钟近期话题" },
      { id: "e42", role: "user", text: "收到，清晰多了。", at: tsMinAgo(5), re: { entry: "e41" }, topic: "五分钟近期话题" },
      // Tier 6: formed read topic 35m ago (3 msgs) -> MUST sink to history!
      { id: "e50", role: "user", text: "核对旧日志", at: tsMinAgo(39), topic: "三十五分钟历史话题" },
      { id: "e51", role: "collie", text: "已确认无报错。", at: tsMinAgo(37), re: { entry: "e50" }, topic: "三十五分钟历史话题" },
      { id: "e52", role: "user", text: "好。", at: tsMinAgo(35), re: { entry: "e51" }, topic: "三十五分钟历史话题" },
      // Tier 7: stub read topic 2m ago (2 msgs < 3) -> MUST NOT stay in active section!
      { id: "e60", role: "user", text: "快速问一句", at: tsMinAgo(3), topic: "两分钟短碎话题" },
      { id: "e61", role: "user", text: "算了没事了", at: tsMinAgo(2), re: { entry: "e60" }, topic: "两分钟短碎话题" },
      // Tier 2: unread formed topic (-20m, latest e72 > base e69)
      { id: "e70", role: "user", text: "夜间回归结果", at: tsMinAgo(22), topic: "未读话题" },
      { id: "e71", role: "collie", text: "回归跑完第一轮。", at: tsMinAgo(21), re: { entry: "e70" }, topic: "未读话题" },
      { id: "e72", role: "collie", text: "全部通过，附明细。", at: tsMinAgo(20), re: { entry: "e71" }, topic: "未读话题" },
    ];
    H.T.setView("collie");
    H.T.setBooted(true);
    H.T.setReadCursorId("e69");
    H.T.setState({
      agents: [
        { pane_id: "p1", name: "wk-stuck", kind: "codex", status: "blocked", is_agent: true },
        { pane_id: "p2", name: "wk-run", kind: "codex", status: "working", is_agent: true },
      ],
    });
    H.T.setSup({
      router: { status: "idle", alive: true },
      last_read_entry_id: "e69",
      entries: coolingEntries,
      workers: [
        { name: "wk-stuck", kind: "codex", status: "blocked", pane_id: "p1", topic: "卡住话题", created_at: tsMinAgo(42) },
        { name: "wk-run", kind: "codex", status: "working", pane_id: "p2", topic: "进行中话题", created_at: tsMinAgo(37) },
      ],
      pending: [{ id: "e11", at: tsMinAgo(38), summary: "用方案一还是二？", options: ["方案一", "方案二"] }],
      waiting_timers: [{ topic: "等待定时话题", next_run: new Date(H.now() + 20 * 60000).toISOString() }],
    });
    H.T.renderCollieThreadsMenu();

    assert.deepEqual(
      H.rowOrder(),
      ["e1", "e10", "e70", "e20", "e30", "e40", "e50", "e60"],
      label + " [4]: priority order must be stuck(e1) > pending(e10) > unread(e70) > running(e20) > waiting(e30) > recent-5m(e40) > history-35m(e50) > stub-2m(e60); got " + JSON.stringify(H.rowOrder())
    );
    const sec = H.splitSections();
    assert.ok(sec.activeHtml.includes('data-th-pick="e40"'), label + " [4]: 5m formed topic stays in active section");
    assert.ok(!sec.historyHtml.includes('data-th-pick="e40"'), label + " [4]: 5m formed topic is not in history section");
    assert.ok(
      H.rowOf("e40").includes('class="th-pop-dot is-idle"') &&
      !H.rowOf("e40").includes("th-pop-cue") &&
      !H.rowOf("e40").includes('data-th-unread="1"') &&
      !H.rowOf("e40").includes('data-th-active="1"'),
      label + " [4]: 5m recent-active topic keeps quiet is-idle dot and no cue: " + H.rowOf("e40")
    );
    assert.ok(!sec.activeHtml.includes('data-th-pick="e50"') && sec.historyHtml.includes('data-th-pick="e50"'), label + " [4]: 35m formed topic sinks into history");
    assert.ok(!sec.activeHtml.includes('data-th-pick="e60"') && sec.historyHtml.includes('data-th-pick="e60"') && H.rowOf("e60").includes('data-th-stub="1"'), label + " [4]: 2m <3-msg stub does NOT stay in active section");
  }

  // ── 4b) Standalone cooling lifecycle: 5m stays in active with zero attention dots; advancing +26m (now 31m > 30m) sinks naturally without entry changes ──
  {
    const baseNow = Date.parse("2026-12-09T10:00:00.000Z");
    const soloStorage = new Map();
    soloStorage.set("collie.topicRead", JSON.stringify({ v: 1, base: { id: "e99", n: 99, at: baseNow }, topics: {} }));
    const H = createHarness(label + " [cooling-life]", appSrc, { storage: soloStorage });
    const tsMinAgo = (m) => new Date(H.now() - m * 60000).toISOString();
    const soloEntries = [
      { id: "e80", role: "user", text: "收尾核对", at: tsMinAgo(8), topic: "冷却生命周期话题" },
      { id: "e81", role: "collie", text: "核对完毕。", at: tsMinAgo(6), re: { entry: "e80" }, topic: "冷却生命周期话题" },
      { id: "e82", role: "user", text: "收到辛苦。", at: tsMinAgo(5), re: { entry: "e81" }, topic: "冷却生命周期话题" },
      { id: "e85", role: "user", text: "两句闲聊", at: tsMinAgo(2), topic: "两句碎壳" },
      { id: "e86", role: "user", text: "好的", at: tsMinAgo(1), re: { entry: "e85" }, topic: "两句碎壳" },
    ];
    H.T.setView("collie");
    H.T.setBooted(true);
    H.T.setState({ agents: [] });
    H.T.setReadCursorId("e99");
    H.T.setSup({ router: { status: "idle", alive: true }, last_read_entry_id: "e99", entries: soloEntries, workers: [], pending: [], waiting_timers: [] });
    H.T.renderCollieThreadsMenu();

    const beforeExpire = H.splitSections();
    assert.ok(beforeExpire.activeHtml.includes('data-th-pick="e80"'), label + " [4-life]: 5m formed topic stays in active section");
    assert.ok(!beforeExpire.activeHtml.includes('data-th-pick="e85"') && beforeExpire.historyHtml.includes('data-th-pick="e85"'), label + " [4-life]: 1m stub stays in history section");
    assert.equal(H.getEl("#np-threads-cnt").textContent, "1", label + " [4-life]: active tab count is 1 while recent-active");
    assert.equal(H.getEl("#open-notes-dot").hidden, true, label + " [4-life]: quiet recent-active topic does NOT light #open-notes-dot");
    assert.equal(H.getEl("#collie-threads-dot").hidden, true, label + " [4-life]: quiet recent-active topic does NOT light #collie-threads-dot");

    // Advance 26 minutes (now 31m old > 30m) with identical entries -> cache must expire and sink e80 into history!
    H.advanceTime(26 * 60 * 1000);
    H.T.renderCollieThreadsMenu();
    const afterExpire = H.splitSections();
    assert.ok(!afterExpire.activeHtml.includes('data-th-pick="e80"'), label + " [4-life]: >30m formed topic leaves active section automatically");
    assert.ok(afterExpire.historyHtml.includes('data-th-pick="e80"'), label + " [4-life]: >30m formed topic sinks into history section");
    assert.equal(H.getEl("#np-threads-cnt").textContent, "", label + " [4-life]: active count clears once cooled topic sinks");
    assert.ok(afterExpire.activeHtml.includes("暂无活跃话题"), label + " [4-life]: active area shows calm empty state after cooling expires");
  }
}

(async () => {
  for (const tgt of appTargets) {
    await runSuite(tgt.label, require(path.resolve(rootDir, "scripts/web-bundle.cjs")).readWebAsset(tgt.file));
  }
  console.log("OK");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, script, rootDir)
	if err != nil {
		t.Fatalf("topic autoread & cooling regression test failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	if !strings.Contains(string(out), "OK") {
		t.Fatalf("unexpected node test output: %s", string(out))
	}
}
