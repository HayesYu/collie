package collie

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebTopicUnreadDotAndCollapsedIndicatorContracts(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}

	rootDir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}

	// Verify docs/demo stays in sync with web/ sources.
	webCss, err := os.ReadFile(filepath.Join(rootDir, "web", "app.css"))
	if err != nil {
		t.Fatalf("read web/app.css: %v", err)
	}
	demoCss, err := os.ReadFile(filepath.Join(rootDir, "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	if !bytes.HasPrefix(demoCss, webCss) {
		t.Fatalf("docs/demo/app.css is out of sync with web/app.css; run `sh scripts/demo.sh`")
	}
	webI18n, err := os.ReadFile(filepath.Join(rootDir, "web", "i18n.js"))
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	demoI18n, err := os.ReadFile(filepath.Join(rootDir, "docs", "demo", "i18n.js"))
	if err != nil {
		t.Fatalf("read docs/demo/i18n.js: %v", err)
	}
	if !bytes.Equal(webI18n, demoI18n) {
		t.Fatalf("docs/demo/i18n.js is out of sync with web/i18n.js; run `sh scripts/demo.sh`")
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const rootDir = process.argv[1];
const i18nSrc = fs.readFileSync(path.join(rootDir, "web", "i18n.js"), "utf8");
const cssSrc = fs.readFileSync(path.join(rootDir, "web", "app.css"), "utf8");
const htmlSrc = fs.readFileSync(path.join(rootDir, "web", "index.html"), "utf8");
const appTargets = [
  { label: "web/app.js", file: path.join(rootDir, "web", "app.js") },
  { label: "docs/demo/app.js", file: path.join(rootDir, "docs", "demo", "app.js") },
];

// ── 1) Minimalist CSS & HTML contracts ──
for (const sel of [
  ".th-pop-dot.is-unread",
  ".th-head-dot.is-unread-only",
  ".np-tab-dot.is-unread-only",
  ".th-pop-item.is-unread .th-pop-title",
]) {
  assert.ok(cssSrc.includes(sel), "CSS must define " + sel);
}
assert.ok(
  /\.th-pop-dot\.is-unread\s*\{[^}]*var\(--attn\)/.test(cssSrc),
  ".th-pop-dot.is-unread must follow Collie single accent token var(--attn)"
);
assert.ok(
  /@media\s*\(forced-colors:\s*active\)\s*\{[^}]*\.th-pop-dot\.is-unread/.test(cssSrc),
  "forced-colors must include .th-pop-dot.is-unread"
);
assert.ok(
  htmlSrc.includes('id="open-notes-btn"') && htmlSrc.includes('id="open-notes-dot"') && htmlSrc.includes('id="collie-threads-dot"'),
  "index.html reuses existing #open-notes-dot and #collie-threads-dot without adding extra panels or counters"
);

function createHarness(label, appSrc, sharedStorage = new Map()) {
  let nowMs = 100000;
  let timerSeq = 0;
  const timers = new Map();
  let layoutNodes = [];
  let rowHeights = new Map();
  let defaultRowHeight = 380;
  let docHidden = false;
  let rectReadCount = 0;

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
  let _scrollerTop = 0;
  Object.defineProperty(scroller, "scrollTop", {
    get() { return _scrollerTop; },
    set(v) {
      const maxTop = Math.max(0, (scroller.scrollHeight || 0) - (scroller.clientHeight || 0));
      _scrollerTop = Math.max(0, Math.min(maxTop, Number(v) || 0));
    },
  });
  scroller.getBoundingClientRect = () => {
    rectReadCount++;
    return { top: 0, left: 0, right: scroller.clientWidth, bottom: scroller.clientHeight, width: scroller.clientWidth, height: scroller.clientHeight };
  };

  function rebuildLayout(html) {
    layoutNodes = [];
    let y = 20;
    const re = /data-id="(e\d+|_p\d+|[a-z]+\d+)"/g;
    let m;
    while ((m = re.exec(html)) !== null) {
      const id = m[1];
      const h = rowHeights.get(id) ?? defaultRowHeight;
      const node = makeEl("DIV", "msg:" + id);
      node.dataset.id = id;
      node.y = y;
      node.h = h;
      node.getBoundingClientRect = () => {
        rectReadCount++;
        return {
          top: node.y - scroller.scrollTop,
          bottom: node.y + node.h - scroller.scrollTop,
          left: 0,
          right: 760,
          width: 760,
          height: node.h,
        };
      };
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
    const dm = sel.match(/data-id="([^"]+)"/);
    if (dm) return layoutNodes.find((n) => n.dataset.id === dm[1]) || null;
    return null;
  };
  threadBox.querySelectorAll = (sel) => {
    if (sel.includes(".msg[data-id]")) return layoutNodes;
    return [];
  };

  const docListeners = new Map();
  const doc = {
    documentElement: makeEl("HTML"),
    body: makeEl("BODY"),
    get hidden() { return docHidden; },
    set hidden(v) { docHidden = !!v; },
    hasFocus: () => !docHidden,
    createElement: (tag) => makeEl(tag),
    createDocumentFragment: () => makeEl("DIV"),
    getElementById: (id) => getEl("#" + id),
    querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
    querySelectorAll: () => [],
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener() {},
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
    requestAnimationFrame: (fn) => { fn(nowMs); return 0; },
    cancelAnimationFrame() {},
    setTimeout: (fn, ms = 0) => {
      const id = ++timerSeq;
      timers.set(id, { fn, at: nowMs + Math.max(0, Number(ms) || 0) });
      return id;
    },
    clearTimeout: (id) => { timers.delete(id); },
    setInterval: () => 0,
    clearInterval() {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() { return true; },
    Event: typeof Event !== "undefined" ? Event : class { constructor(t) { this.type = t; } },
    CustomEvent: typeof CustomEvent !== "undefined" ? CustomEvent : class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    TextEncoder, TextDecoder, AbortController,
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    fetch: async () => ({ ok: false, status: 401, headers: { get: () => "application/json" }, json: async () => ({}), text: async () => "{}" }),
    URL, URLSearchParams, Date, Math, Map, Set, WeakMap, Array, Object, String, Number, Boolean, RegExp, JSON, Promise, Error,
    TypeError, Uint8Array, Intl,
    performance: { now: () => nowMs },
    encodeURIComponent, decodeURIComponent,
    CSS: { escape: (s) => String(s).replace(/([^\w-])/g, "\\$1"), supports: () => true },
    HTMLDialogElement: { prototype: {} },
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;
  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx, { filename: "i18n.js" });

  const hook = [
    "window.__unreadTest = {",
    "  setView: (v) => { view = v; },",
    "  setState: (st) => { localState = Object.assign({ agents: [], shells: [], workspaces: [], panes: [], ok: true }, st); state = mergedState(); },",
    "  setSup: (s) => { sup = normSup(s); },",
    "  renderSuper: (o) => renderSuper(o),",
    "  renderCollieThreadsMenu: (info, es) => renderCollieThreadsMenu(info, es),",
    "  openThreadDrawer: (r, f, a, o) => openThreadDrawer(r, f, a, o),",
    "  closeThreadDrawer: (o) => closeThreadDrawer(o),",
    "  syncNotebookVisibility: (o) => syncNotebookVisibility(o),",
    "  persistSidePanePref: (p) => persistSidePanePref(p),",
    "  maybeAdvanceReadByScroll: () => maybeAdvanceReadByScroll(viewScroller('collie')),",
    "  getNotesOpen: () => notesOpen,",
    "  getTopicReadState: () => _topicReadState,",
    "};",
  ].join("\n");
  const idx = appSrc.lastIndexOf("})();");
  assert.ok(idx > 0, label + ": expected IIFE closing");
  vm.runInContext(appSrc.slice(0, idx) + hook + appSrc.slice(idx), ctx, { filename: label });

  const advanceTime = (ms) => {
    const target = nowMs + ms;
    while (true) {
      let nextId = null, nextAt = Infinity;
      for (const [id, t] of timers.entries()) {
        if (t.at <= target && t.at < nextAt) { nextAt = t.at; nextId = id; }
      }
      if (nextId == null) break;
      const item = timers.get(nextId);
      timers.delete(nextId);
      nowMs = item.at;
      item.fn();
    }
    nowMs = target;
  };
  const parseRows = () => {
    const html = getEl("#collie-threads-list").innerHTML;
    return html.match(/<button[^>]*class="th-pop-item[\s\S]*?<\/button>/g) || [];
  };
  const rowOf = (rootId) => parseRows().find((h) => h.includes('data-th-pick="' + rootId + '"')) || "";
  const rowOrder = () => parseRows().map((h) => (h.match(/data-th-pick="([^"]+)"/) || [])[1]);
  const nodeOf = (id) => layoutNodes.find((n) => n.dataset.id === id) || null;

  return {
    T: ctx.window.__unreadTest,
    ctx, doc, getEl, scroller, storage: sharedStorage,
    advanceTime, parseRows, rowOf, rowOrder, nodeOf,
    getRectReadCount: () => rectReadCount,
    resetRectReadCount: () => { rectReadCount = 0; },
    setDefaultRowHeight: (h) => { defaultRowHeight = h; },
  };
}

function runSuite(label, appSrc) {
  const storage = new Map();
  const H = createHarness(label, appSrc, storage);
  const { T, ctx, getEl, scroller, advanceTime, rowOf, rowOrder, nodeOf } = H;
  const baseAt = Date.now() - 600000;
  const atSec = (s) => new Date(baseAt + s * 1000).toISOString();

  // ── 2) First load initializes baseline to latest entry: old history never lights up ──
  const initialEntries = [
    { id: "e1", role: "user", text: "排查话题A", at: atSec(10), topic: "话题A" },
    { id: "e2", role: "collie", text: "话题A 历史结论。", at: atSec(20), re: { entry: "e1" }, topic: "话题A" },
    { id: "e3", role: "user", text: "排查话题B", at: atSec(30), topic: "话题B" },
    { id: "e4", role: "collie", text: "话题B 历史结论。", at: atSec(40), re: { entry: "e3" }, topic: "话题B" },
    { id: "e5", role: "user", text: "排查话题C", at: atSec(50), topic: "话题C" },
    { id: "e6", role: "collie", text: "话题C 历史结论。", at: atSec(60), re: { entry: "e5" }, topic: "话题C" },
  ];
  T.setView("collie");
  T.setState({ agents: [] });
  T.setSup({ router: { status: "idle", alive: true }, entries: initialEntries, workers: [], pending: [] });
  ctx.window.CollieI18n.setLang("zh");
  T.syncNotebookVisibility({ immediate: true });
  T.renderSuper({ force: true });

  const persistedSeed = JSON.parse(storage.get("collie.topicRead") || "null");
  assert.equal(persistedSeed?.base?.id, "e6", label + ": initial load seeds base watermark to latest entry e6");
  assert.equal(getEl("#open-notes-dot").hidden, true, label + ": old history must NOT light collapsed notebook dot");
  assert.equal(getEl("#collie-threads-dot").hidden, true, label + ": old history must NOT light 话题 tab dot");
  for (const rid of ["e1", "e3", "e5"]) {
    assert.ok(!rowOf(rid).includes('data-th-unread="1"'), label + ": old history " + rid + " must not be unread");
  }

  // Steady-state renderSuper fast path: 0 geometry reads when nothing is unread
  H.resetRectReadCount();
  T.renderSuper();
  assert.equal(H.getRectReadCount(), 0, label + ": steady-state renderSuper performs zero viewport geometry reads when 0 unread");

  // ── 3) Multi-topic concurrent completion burst (no --opt/--check) ──
  // 3 tall reports arrive together while at bottom; viewport is 600px, each row 360px:
  // e9 (Topic C) stays visible at bottom; e7 (Topic A) & e8 (Topic B) are pushed above viewport!
  // Also add an older Tier 0 pending topic (e10/e11) and an active worker topic (e12/e13) to test 4-tier sort.
  const burstEntries = [
    ...initialEntries,
    { id: "e7", role: "collie", text: "话题A 完工交付：索引优化完成，P99 下降 42%。", at: atSec(110), re: { entry: "e2" }, topic: "话题A" },
    { id: "e8", role: "collie", text: "话题B 完工交付：导出任务已跑通并归档。", at: atSec(120), re: { entry: "e4" }, topic: "话题B" },
    { id: "e9", role: "collie", text: "话题C 完工交付：前端暗色对比度已校准。", at: atSec(130), re: { entry: "e6" }, topic: "话题C" },
  ];
  T.setSup({ router: { status: "idle", alive: true }, entries: burstEntries, workers: [], pending: [] });
  T.renderSuper({ force: true });

  // Pending bar stays strictly hidden (ordinary reports never pollute todo bar above input!)
  assert.equal(getEl("#pending-wrap").hidden, true, label + ": plain completion reports must NOT enter pending todo bar");

  // e7 (Topic A) and e8 (Topic B) were pushed off top -> unread dot lit & floated above settled history!
  // e9 (Topic C) is visible right at bottom -> suppressed from flickering unread!
  assert.ok(
    rowOf("e1").includes('data-th-unread="1"') &&
    rowOf("e1").includes('class="th-pop-dot is-unread"') &&
    !rowOf("e1").includes("th-pop-cue"),
    label + ": pushed-off Topic A lights subtle unread dot without pill noise: " + rowOf("e1")
  );
  assert.ok(
    rowOf("e3").includes('data-th-unread="1"') &&
    rowOf("e3").includes('class="th-pop-dot is-unread"'),
    label + ": pushed-off middle Topic B lights subtle unread dot: " + rowOf("e3")
  );
  assert.ok(
    !rowOf("e5").includes('data-th-unread="1"') && rowOf("e5").includes("is-inactive"),
    label + ": bottom-visible Topic C does not flash unread: " + rowOf("e5")
  );
  assert.deepEqual(
    rowOrder(),
    ["e3", "e1", "e5"],
    label + ": unread topics float above settled history (newest unread first)"
  );

  // Collapsed notebook expand button passes through tiny dot (zero numbers/text noise)
  T.persistSidePanePref("none");
  T.syncNotebookVisibility({ immediate: true });
  assert.equal(T.getNotesOpen(), false, label + ": notebook is collapsed");
  assert.equal(getEl("#open-notes-dot").hidden, false, label + ": collapsed 小本本 button shows tiny dot when unread exists");
  assert.equal(getEl("#open-notes-dot").classList.contains("is-unread-only"), true, label + ": unread-only collapsed dot uses softer is-unread-only class");
  assert.equal(getEl("#collie-threads-dot").hidden, false, label + ": 话题 tab dot shows when unread exists");
  assert.ok(
    getEl("#open-notes-btn").getAttribute("aria-label").includes("小本本") &&
    getEl("#open-notes-btn").getAttribute("aria-label").includes("未读"),
    label + ": collapsed button aria-label preserves visible name + unread cue"
  );

  // Dwell timer commits bottom-visible Topic C after TOPIC_READ_DWELL_MS (1400ms)
  advanceTime(1500);
  const afterDwell = JSON.parse(storage.get("collie.topicRead") || "null");
  assert.equal(afterDwell?.topics?.["t:话题c"]?.id, "e9", label + ": bottom-visible Topic C persists read cursor after dwell");
  assert.equal(afterDwell?.topics?.["t:话题a"], undefined, label + ": off-screen Topic A remains unread in storage");
  assert.equal(afterDwell?.topics?.["t:话题b"], undefined, label + ": off-screen Topic B remains unread in storage");

  // ── 4) 4-tier sort: Tier 0 pending > Tier 1 unread > Tier 2 running worker > Tier 3 history ──
  const tierEntries = [
    ...burstEntries,
    // Older Tier 0 pending (--opt)
    { id: "e10", role: "user", text: "准备灰度", at: atSec(70), topic: "灰度拍板" },
    { id: "e11", role: "collie", text: "选方案 1 还是方案 2？", at: atSec(75), re: { entry: "e10" }, topic: "灰度拍板", options: ["方案 1", "方案 2"] },
    // Running worker topic (user spoke last -> read, Tier 2)
    { id: "e12", role: "user", text: "跑压测回归", at: atSec(140), topic: "在跑压测" },
  ];
  const tierWorkers = [
    { name: "wk-bench", kind: "codex", status: "working", pane_id: "w1:p1", topic: "在跑压测", created_at: atSec(140) },
  ];
  const tierAgents = [
    { pane_id: "w1:p1", name: "wk-bench", kind: "codex", status: "working", is_agent: true },
  ];
  const tierPending = [
    { id: "e11", at: atSec(75), summary: "选方案 1 还是方案 2？", options: ["方案 1", "方案 2"] },
  ];
  T.setState({ agents: tierAgents });
  T.setSup({ router: { status: "idle", alive: true }, entries: tierEntries, workers: tierWorkers, pending: tierPending });
  T.renderSuper({ force: true });
  assert.deepEqual(
    rowOrder(),
    ["e10", "e3", "e1", "e12", "e5"],
    label + ": 4-tier sort must place Tier 0 pending (e10) > Tier 1 unread (e3, e1) > Tier 2 running (e12) > Tier 3 history (e5); got " + JSON.stringify(rowOrder())
  );
  assert.equal(getEl("#open-notes-dot").classList.contains("is-unread-only"), false, label + ": pending dot overrides is-unread-only when pending > 0");

  // Clear pending & worker to continue unread clearing tests cleanly
  T.setState({ agents: [] });
  T.setSup({ router: { status: "idle", alive: true }, entries: burstEntries, workers: [], pending: [] });
  T.renderSuper({ force: true });
  assert.equal(getEl("#open-notes-dot").hidden, false);
  assert.equal(getEl("#open-notes-dot").classList.contains("is-unread-only"), true);

  // ── 5) Opening Topic A drawer automatically clears Topic A unread dot (zero extra clicks) ──
  T.openThreadDrawer("e1", "e7", "e7", { immediate: true });
  assert.ok(!rowOf("e1").includes('data-th-unread="1"'), label + ": opening Topic A drawer clears its unread dot immediately");
  assert.ok(rowOf("e3").includes('data-th-unread="1"'), label + ": Topic B remains unread after opening Topic A");
  assert.equal(getEl("#open-notes-dot").hidden, false, label + ": collapsed button dot stays lit while Topic B is still unread");
  const afterOpenA = JSON.parse(storage.get("collie.topicRead") || "null");
  assert.equal(afterOpenA?.topics?.["t:话题a"]?.id, "e7", label + ": opening Topic A persists its read cursor e7");
  T.closeThreadDrawer({ immediate: true });

  // ── 6) Reload persistence with same localStorage keeps Topic A read & Topic B unread ──
  const H2 = createHarness(label + " (reloaded)", appSrc, storage);
  H2.T.setView("collie");
  H2.T.setState({ agents: [] });
  H2.T.setSup({ router: { status: "idle", alive: true }, entries: burstEntries, workers: [], pending: [] });
  H2.ctx.window.CollieI18n.setLang("zh");
  H2.T.persistSidePanePref("none");
  H2.T.syncNotebookVisibility({ immediate: true });
  H2.T.renderSuper({ force: true });
  assert.ok(!H2.rowOf("e1").includes('data-th-unread="1"'), label + ": reloaded session keeps Topic A read");
  assert.ok(H2.rowOf("e3").includes('data-th-unread="1"'), label + ": reloaded session preserves Topic B unread dot");
  assert.ok(!H2.rowOf("e5").includes('data-th-unread="1"'), label + ": reloaded session keeps Topic C read");
  assert.equal(H2.getEl("#open-notes-dot").hidden, false, label + ": reloaded collapsed button dot stays lit for Topic B");

  // ── 7) Scrolling main conversation to view Topic B's entry e8 clears its unread dot automatically ──
  const e8Node = H2.nodeOf("e8");
  assert.ok(e8Node, label + ": e8 node exists in layout");
  H2.advanceTime(600); // past programmaticScrollUntil
  // Only exposing a 40px bottom sliver of a 380px report must NOT falsely mark it read:
  H2.scroller.scrollTop = Math.max(0, e8Node.y + e8Node.h - 40);
  H2.scroller.dispatch("scroll");
  assert.ok(H2.rowOf("e3").includes('data-th-unread="1"'), label + ": 40px peeking tail sliver must NOT falsely clear unread dot");
  // Scrolling so Topic B's report is genuinely in view immediately clears its unread dot:
  H2.scroller.scrollTop = Math.max(0, e8Node.y - 40);
  H2.scroller.dispatch("scroll");
  assert.ok(!H2.rowOf("e3").includes('data-th-unread="1"'), label + ": scrolling to see e8 automatically clears Topic B unread dot");
  assert.equal(H2.getEl("#open-notes-dot").hidden, true, label + ": collapsed notebook dot turns off once all unread & pending clear");
  assert.equal(H2.getEl("#collie-threads-dot").hidden, true, label + ": 话题 tab dot turns off once all unread & pending clear");
  assert.equal(H2.getEl("#open-notes-btn").classList.contains("has-unread"), false);
  assert.equal(H2.getEl("#open-notes-btn").getAttribute("aria-label"), "小本本");

  // ── 8) Rapid staggered burst (< dwell): Topic D pushed off-screen within 400ms lights unread ──
  const dEntry = { id: "e14", role: "collie", text: "话题D 刚完工汇报。", at: atSec(200), topic: "话题D" };
  H2.T.setSup({ router: { status: "idle", alive: true }, entries: [...burstEntries, dEntry], workers: [], pending: [] });
  H2.T.renderSuper({ force: true, scrollBottom: true });
  assert.ok(!H2.rowOf("e14").includes('data-th-unread="1"'), label + ": single reply visible at bottom does not flicker unread");

  H2.advanceTime(400); // < 1400ms dwell!
  const e15 = { id: "e15", role: "collie", text: "话题E 紧随其后汇报。", at: atSec(201), topic: "话题E" };
  const e16 = { id: "e16", role: "collie", text: "话题F 把前两条顶走。", at: atSec(202), topic: "话题F" };
  H2.T.setSup({ router: { status: "idle", alive: true }, entries: [...burstEntries, dEntry, e15, e16], workers: [], pending: [] });
  H2.T.renderSuper({ force: true, scrollBottom: true });
  assert.ok(H2.rowOf("e14").includes('data-th-unread="1"'), label + ": Topic D pushed off within 400ms (< dwell) lights up unread dot");
  assert.ok(H2.rowOf("e15").includes('data-th-unread="1"'), label + ": Topic E pushed off lights up unread dot");
  assert.ok(!H2.rowOf("e16").includes('data-th-unread="1"'), label + ": Topic F visible at bottom stays calm");

  // ── 9) User replying in an unread topic clears its unread state naturally ──
  const userFollowE14 = { id: "e17", role: "user", text: "收到，话题D 辛苦！", at: atSec(210), re: { entry: "e14" }, topic: "话题D" };
  H2.T.setSup({ router: { status: "idle", alive: true }, entries: [...burstEntries, dEntry, e15, e16, userFollowE14], workers: [], pending: [] });
  H2.T.renderSuper({ force: true });
  assert.ok(!H2.rowOf("e14").includes('data-th-unread="1"'), label + ": user follow-up in Topic D clears Topic D unread state");
  assert.ok(H2.rowOf("e15").includes('data-th-unread="1"'), label + ": untouched Topic E remains unread");

  // English aria-label check
  H2.ctx.window.CollieI18n.setLang("en");
  H2.T.renderCollieThreadsMenu();
  assert.ok(
    H2.getEl("#open-notes-btn").getAttribute("aria-label").includes("Notes") &&
    H2.getEl("#open-notes-btn").getAttribute("aria-label").includes("unread"),
    label + ": English aria-label preserves visible name Notes + unread cue"
  );
}

for (const tgt of appTargets) {
  runSuite(tgt.label, fs.readFileSync(tgt.file, "utf8"));
}
console.log("OK");
`

	cmd := exec.Command(nodeBin, "-e", script, rootDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("topic unread dot contract test failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	if !strings.Contains(string(out), "OK") {
		t.Fatalf("unexpected node test output: %s", string(out))
	}
}
