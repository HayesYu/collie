package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestUnifiedPendingBarA1A2A3ContractsAndBehaviorJS verifies the streamlined unified
// pending queue (06a-pending-queue.js):
//  1. Extracted high-cohesion module web/js/06a-pending-queue.js (<800 lines,
//     hoisted functions / var state, zero TDZ, cache.js reversible preservation,
//     dvh max-height instead of non-inherited @property --vh, contain: layout style).
//  2. Unified single number: blocked terminal approvals join #pending-bar
//     at rank 0 (ahead of irreversible opt > reversible opt > check; pinned stays
//     independent), stream-tail .needs cards are gone, sidebar #live-count drops "N 等你",
//     and document.title / PWA badge / #nav-pending / #pending-bar / Notebook
//     all reflect the exact same count.
//  3. Focused context-jump UX: batch apply-recommended bar & inline opt/note clutter
//     are removed so users click a pending row to jump cleanly to original context
//     (and auto-close the list), while terminal approval choices remain actionable
//     in-place and "全部不处理 / Dismiss all" lives inside #pending-more-menu[popover="auto"].
func TestUnifiedPendingBarA1A2A3ContractsAndBehaviorJS(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const cacheSrc = fs.readFileSync("web/cache.js", "utf8");
const pqModSrc = fs.readFileSync("web/js/06a-pending-queue.js", "utf8");
const webAppSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");
const webCssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");

// 1) Module extraction, layout containment, dvh ghost-bar fix & cache.js contracts
const pqLines = pqModSrc.split("\n").length;
assert.ok(pqLines <= 800, "06a-pending-queue.js must stay <= 800 lines, got " + pqLines);
assert.ok(!/^  (?:const|let)\s+/m.test(pqModSrc), "06a-pending-queue.js must avoid top-level const/let to prevent TDZ");
assert.ok(cacheSrc.includes("if (e.reversible) out.reversible = true;"), "cache.js must preserve entry.reversible");
assert.ok(cacheSrc.includes("if (p.reversible) item.reversible = true;"), "cache.js must preserve pending.reversible");
assert.ok(webCssSrc.includes("@supports (position-area: block-end)") && demoCssSrc.includes("@supports (position-area: block-end)"), "popover anchor positioning gated behind @supports in web & demo CSS");
assert.ok(!webCssSrc.includes("calc(var(--vh, 100dvh) * .46)"), ".pending-list must NOT use non-inherited @property var(--vh) which collapses to a ghost empty bar");
assert.ok(webCssSrc.includes("contain: layout style;") && demoCssSrc.includes("contain: layout style;"), ".pending-list must isolate layout/style containment");
assert.ok(!webAppSrc.includes("data-apply-recommended") && !webAppSrc.includes("data-pq-note-toggle"), "batch apply-recommended and inline note clutter must be removed");

async function runSuite(label, appSrc) {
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
    const attrs = new Map();
    const listeners = new Map();
    const el = {
      id, tagName: "DIV", hidden: false, disabled: false, open: false,
      value: "", textContent: "", _innerHTML: "", className: "", title: "",
      style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => "" }, dataset: {},
      classList: makeClassList(), children: [], selectedOptions: [], options: [],
      parentElement: null, parentNode: null,
      scrollTop: 180, scrollLeft: 0, scrollHeight: 1600, clientHeight: 500,
      offsetWidth: 400, offsetHeight: 40, offsetParent: {}, isConnected: true,
      get firstElementChild() { return el.children[0] || null; },
      get lastElementChild() { return el.children[el.children.length - 1] || null; },
      focused: false, selectionStart: 0, selectionEnd: 0,
      get innerHTML() { return el._innerHTML; },
      set innerHTML(v) { el._innerHTML = String(v ?? ""); },
      setAttribute(k, v) { attrs.set(k, String(v)); if (k === "title") el.title = String(v); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
      removeEventListener() {},
      append(...ns) { for (const n of ns) if (n && typeof n === "object") { n.parentNode = n.parentElement = el; el.children.push(n); } },
      appendChild(n) { el.append(n); return n; },
      prepend(...ns) { for (const n of ns) if (n && typeof n === "object") { n.parentNode = n.parentElement = el; el.children.unshift(n); } },
      insertBefore(n) { el.append(n); return n; },
      removeChild(n) { const i = el.children.indexOf(n); if (i >= 0) el.children.splice(i, 1); return n; },
      remove() {},
      replaceChildren(...ns) { el.children = []; el.append(...ns); },
      dispatch(t, ev = {}) {
        let def = false, stop = false;
        const e = Object.assign({
          type: t, target: el,
          preventDefault() { def = true; },
          stopPropagation() { stop = true; },
          composedPath: () => [el],
          get defaultPrevented() { return def; },
          get stopped() { return stop; },
        }, ev);
        for (const fn of listeners.get(t) || []) fn(e);
        return e;
      },
      focus() { el.focused = true; sandbox.document.activeElement = el; },
      blur() { el.focused = false; },
      setSelectionRange(a, b) { el.selectionStart = a; el.selectionEnd = b; },
      closest() { return null; },
      matches() { return false; },
      contains(x) { return x === el; },
      _qs: Object.create(null),
      querySelector(sel) {
        if (!sel || sel === "dialog[open]") return null;
        if (sel.includes("data-pq-note-input")) return getEl("__pq_note_input__");
        if (sel.includes("data-pq-note-toggle")) return getEl("__pq_note_toggle__");
        if (sel.startsWith("#")) return getEl(sel);
        if (!el._qs[sel]) el._qs[sel] = makeEl();
        return el._qs[sel];
      },
      querySelectorAll() { return []; },
      getBoundingClientRect: () => ({ top: 600, bottom: 640, left: 0, right: 400, width: 400, height: 40 }),
      scrollTo(o) { if (o && typeof o.top === "number") el.scrollTop = o.top; },
    };
    for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
    Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
    return el;
  }
  const els = new Map();
  const getEl = (sel) => {
    if (!els.has(sel)) {
      const e = makeEl(sel.replace(/^#/, ""));
      e.parentElement = makeEl("parent");
      els.set(sel, e);
    }
    return els.get(sel);
  };
  for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"]]) {
    const f = getEl(formSel);
    const origQs = f.querySelector;
    f.querySelector = (s) => {
      if (s === "textarea") return getEl(inputSel);
      if (s === ".send" || s === ".files" || s === ".attach" || s === 'input[type="file"]') return getEl(formSel + " " + s);
      return origQs(s);
    };
  }
  const threadEl = getEl("#super-thread");
  const scroller = makeEl("scroller");
  scroller.scrollTop = 180;
  scroller.scrollHeight = 1600;
  scroller.clientHeight = 500;
  threadEl.parentElement = scroller;
  getEl("#thread-drawer").hidden = true;
  getEl("#thread-scrim").hidden = true;
  getEl("#file-view").hidden = true;

  const badgeCalls = [];
  const fetchCalls = [];
  const storage = new Map();
  const localStorage = {
    getItem: (k) => (storage.has(k) ? storage.get(k) : null),
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k),
  };
  const sandbox = {
    console,
    setTimeout: (fn, ms = 0) => (ms <= 500 ? setTimeout(fn, 1) : 1), clearTimeout, setInterval: () => 1, clearInterval() {},
    requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame() {},
    Promise, Map, Set, WeakMap, Array, Object, Number, String, Boolean, JSON, Math, Date, RegExp, Error, TypeError, Uint8Array, Intl, URLSearchParams, URL,
    TextEncoder, TextDecoder, AbortController, encodeURIComponent, decodeURIComponent,
    Event: typeof Event !== "undefined" ? Event : class { constructor(t) { this.type = t; } },
    CustomEvent: typeof CustomEvent !== "undefined" ? CustomEvent : class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    HTMLDialogElement: { prototype: {} },
    performance: { now: () => Date.now() },
    CSS: { escape: (s) => String(s || ""), supports: () => true },
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "", protocol: "http:", host: "127.0.0.1:7788" },
    history: { state: { collieIdx: 0 }, replaceState() {}, pushState() {} },
    navigator: {
      language: "zh-CN",
      userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_3 like Mac OS X) AppleWebKit/605.1.15",
      clipboard: { writeText: async () => {} },
      setAppBadge: (n) => { badgeCalls.push(["set", n]); return Promise.resolve(); },
      clearAppBadge: () => { badgeCalls.push(["clear"]); return Promise.resolve(); },
    },
    localStorage,
    sessionStorage: localStorage,
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    fetch: async (url, init = {}) => {
      const body = init.body ? JSON.parse(init.body) : null;
      fetchCalls.push({ url, method: init.method || "GET", body });
      const mk = (d, status = 200) => ({ ok: status >= 200 && status < 300, status, headers: { get: () => "application/json" }, json: async () => d, text: async () => JSON.stringify(d) });
      if (url.includes("/ask")) {
        return mk({
          asking: true,
          approval: {
            question: "Allow running git push origin main?",
            choices: [
              { text: "1", label: "Allow once", current: true, keys: ["1", "enter"] },
              { text: "2", label: "Deny", keys: ["2", "enter"] },
            ],
          },
        });
      }
      if (url.includes("/keys") || url.includes("/text")) return mk({ ok: true });
      if (url === "/api/super/apply-recommended") {
        return mk({ ok: true, applied: (body?.ids || []).map((id) => ({ id, option: "0.85" })), count: (body?.ids || []).length });
      }
      if (url === "/api/super/say") return mk({ entry: "e999", trigger: "t999", picked: !!body?.pick, in_place: !!body?.in_place });
      if (url === "/api/super/dismiss" || url === "/api/super/dismiss-all") return mk({ ok: true, count: 1 });
      return mk({}, 401);
    },
    EventSource: function () { return { addEventListener() {}, close() {} }; },
    document: {
      documentElement: makeEl("html"),
      body: makeEl("body"),
      hidden: false,
      title: "Collie",
      activeElement: null,
      head: makeEl("head"),
      hasFocus: () => true,
      querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
      querySelectorAll: () => [],
      getElementById: (id) => getEl("#" + id),
      createElement: (tag) => { const e = makeEl(); e.tagName = tag.toUpperCase(); return e; },
      createDocumentFragment: () => makeEl("frag"),
      addEventListener() {},
      removeEventListener() {},
    },
    addEventListener() {}, removeEventListener() {}, dispatchEvent() { return true; },
    innerWidth: 1280, innerHeight: 860,
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  const hook = [
    "globalThis.__pqTest = {",
    "  setSup: (s) => { sup = normSup(s); },",
    "  setState: (st) => { localState = st; state = mergedState(); },",
    "  setView: (v) => { view = v; },",
    "  setDrawers: (th, wk) => { activeThreadRoot = th; activeWorkerKey = wk; },",
    "  getDrawers: () => ({ activeThreadRoot, activeWorkerKey }),",
    "  setPendingOpen: (v) => { pendingOpen = !!v; renderPendingBar(); },",
    "  getPendingOpen: () => pendingOpen,",
    "  setAsk: (pane, a) => { superAsks.set(pane, { at: Date.now(), a }); superAsksGen++; },",
    "  unifiedPendingQueue, unifiedPendingCount,",
    "  renderSuper, renderSide, renderPendingBar, syncNavPendingBadge,",
    "  answerPendingAsk,",
    "};",
  ].join("\n");
  const idx = appSrc.lastIndexOf("})();");
  assert.ok(idx > 0);
  const ctx = vm.createContext(sandbox);
  vm.runInContext(i18nSrc, ctx);
  vm.runInContext(appSrc.slice(0, idx) + hook + appSrc.slice(idx), ctx, { filename: label });
  const T = sandbox.__pqTest;
  sandbox.CollieI18n.setLang("zh");
  T.setView("collie");

  const now = Date.now();
  const ts = (m) => new Date(now - m * 60000).toISOString();

  // Seed: 1 blocked worker (ask) + 1 irreversible opt + 2 reversible opts + 1 check = 5 active pending (plus 1 separate pinned item).
  T.setState({
    ok: true,
    agents: [
      { pane_id: "w8:p1", name: "deploy-wk", label: "部署检查", kind: "codex", status: "blocked", is_agent: true, cwd: "/repo", created_at: ts(2) },
      { pane_id: "w9:p1", name: "bench-wk", label: "压测中", kind: "claude", status: "working", is_agent: true, cwd: "/repo", created_at: ts(5) },
    ],
    shells: [],
    machines: [],
  });
  T.setAsk("w8:p1", {
    question: "Run deployment dry-run command?",
    choices: [
      { text: "1", label: "Allow once", current: true, keys: ["1", "enter"] },
      { text: "2", label: "Deny", keys: ["2", "enter"] },
    ],
  });
  T.setSup({
    router: { alive: true, status: "idle" },
    entries: [
      { id: "e1", role: "collie", text: "是否合并上线 v1.5？", topic: "正式发版", at: ts(10), options: ["上线", "再等等"] },
      { id: "e2", role: "collie", text: "去重阈值定 0.85？", topic: "语料去重", at: ts(6), options: ["0.85", "0.9"], reversible: true },
      { id: "e3", role: "collie", text: "清理旧分支？", topic: "分支维护", at: ts(4), options: ["清理", "保留"], reversible: true },
      { id: "e4", role: "collie", text: "控制台手动续签证书", topic: "证书", at: ts(3), check: true },
      { id: "e5", role: "collie", text: "架构备忘文档", topic: "架构", at: ts(1) },
    ],
    pending: [
      { id: "e1", at: ts(10), summary: "是否合并上线 v1.5？", topic: "正式发版", options: ["上线", "再等等"], kind: "opt" },
      { id: "e2", at: ts(6), summary: "去重阈值定 0.85？", topic: "语料去重", options: ["0.85", "0.9"], kind: "opt", reversible: true },
      { id: "e3", at: ts(4), summary: "清理旧分支？", topic: "分支维护", options: ["清理", "保留"], kind: "opt", reversible: true },
      { id: "e4", at: ts(3), summary: "控制台手动续签证书", topic: "证书", check: true, kind: "check" },
    ],
    pinned: [
      { id: "e5", at: ts(1), summary: "架构备忘文档", topic: "架构", role: "collie" },
    ],
    workers: [
      { name: "deploy-wk", label: "部署检查", kind: "codex", pane_id: "w8:p1", status: "blocked", topic: "正式发版", created_at: ts(2) },
      { name: "bench-wk", label: "压测中", kind: "claude", pane_id: "w9:p1", status: "working", created_at: ts(5) },
    ],
  });

  T.renderSide();
  T.renderSuper({ force: true });

  // ── A1: Single unified count (5, excluding pinned e5) & cost order & zero duplicate stream/sidebar reminders ──
  const q = T.unifiedPendingQueue();
  assert.deepEqual(q.map((x) => x.id), ["ask:w8:p1", "e1", "e3", "e2", "e4"], label + ": cost priority order ask > irrev opt > rev opt > check");
  assert.equal(T.unifiedPendingCount(), 5, label + ": unified count is 5 (pinned excluded)");
  assert.equal(sandbox.document.title, "(5) Collie", label + ": title shows unified 5");
  assert.deepEqual(badgeCalls[badgeCalls.length - 1], ["set", 5], label + ": PWA app badge shows unified 5");
  assert.equal(getEl("#nav-pending").textContent, "5", label + ": sidebar Collie capsule shows unified 5");
  assert.ok(!getEl("#live-count").textContent.includes("等你"), label + ": sidebar working count removes duplicate 等你 suffix");
  assert.ok(!threadEl.innerHTML.includes('class="needs"'), label + ": main stream no longer pins duplicate .needs approval cards");
  assert.ok(getEl("#pending-bar").innerHTML.includes('class="pending-count">5<'), label + ": bottom pending bar shows unified 5");
  assert.equal(getEl("#open-notes-dot").hidden, false, label + ": Notebook dot reflects unified pending");
  assert.equal(getEl("#open-notes-btn").dataset.pendingCount, "5", label + ": Notebook button tracks unified count 5");

  // ── Streamlined expanded list: NO batch apply-recommended / inline opt / inline note clutter ──
  T.setPendingOpen(true);
  const listHtml = getEl("#pending-list").innerHTML;
  assert.ok(!listHtml.includes("data-apply-recommended"), label + ": batch apply-recommended bar removed");
  assert.ok(!listHtml.includes("data-pq-opt-entry"), label + ": inline opt pills removed from pending list (jump to context instead)");
  assert.ok(!listHtml.includes("data-pq-note-toggle"), label + ": inline note toggle removed from pending list");
  assert.ok(listHtml.includes('id="pending-more-btn"') && listHtml.includes('id="pending-more-menu" popover="auto"') && listHtml.includes(">全部不处理<"), label + ": 全部不处理 tucked inside native popover menu");
  assert.ok(listHtml.includes('data-pq-ask-pane="w8:p1" data-pq-ask-choice="0"') && listHtml.includes("Allow once"), label + ": blocked terminal approval exposes inline choice buttons");
  assert.ok(listHtml.includes('data-goto-pending="e1"') && listHtml.includes('data-dismiss="e1"'), label + ": Collie opt row exposes direct context jump & done control");

  // Terminal approval choice click posts /keys in-place without closing drawers or jumping!
  T.setDrawers("e1", "bench-wk");
  scroller.scrollTop = 180;
  fetchCalls.length = 0;
  await T.answerPendingAsk("w8:p1", 0, "");
  const askCall = fetchCalls.find((c) => c.url.includes("/keys"));
  assert.ok(askCall && Array.isArray(askCall.body?.keys) && askCall.body.keys[0] === "1", label + ": terminal approval choice sends keys directly");
  assert.equal(scroller.scrollTop, 180, label + ": terminal approval answer must NOT jump #super-thread");
  assert.deepEqual(T.getDrawers(), { activeThreadRoot: "e1", activeWorkerKey: "bench-wk" }, label + ": terminal approval answer must NOT close drawers");

  // Clicking a pending row closes the list and jumps to original message
  const gotoBtn = makeEl("goto-e1");
  gotoBtn.dataset.gotoPending = "e1";
  gotoBtn.closest = (sel) => (sel === "[data-goto-pending]" ? gotoBtn : null);
  getEl("#pending-wrap").dispatch("click", { target: gotoBtn });
  assert.equal(T.getPendingOpen(), false, label + ": clicking a pending row auto-closes pending list");

  // EN copy parity (2 items so expanded list stays open)
  sandbox.CollieI18n.setLang("en");
  T.setSup({
    router: { alive: true, status: "idle" },
    entries: [
      { id: "e20", role: "collie", text: "Use 0.85 threshold?", at: ts(2), options: ["0.85", "0.9"] },
      { id: "e21", role: "collie", text: "Confirm cert renewal", at: ts(1), check: true },
    ],
    pending: [
      { id: "e20", at: ts(2), summary: "Use 0.85 threshold?", options: ["0.85", "0.9"], kind: "opt" },
      { id: "e21", at: ts(1), summary: "Confirm cert renewal", check: true, kind: "check" },
    ],
    pinned: [],
    workers: [],
  });
  T.setState({ ok: true, agents: [], shells: [], machines: [] });
  T.setPendingOpen(true);
  const enList = getEl("#pending-list").innerHTML;
  assert.ok(enList.includes("Dismiss all") && !enList.includes("Apply ") && !enList.includes("Add note"), label + ": EN streamlined pending list copy parity: " + enList);
}

(async () => {
  await runSuite("web/app.js", webAppSrc);
  await runSuite("docs/demo/app.js", demoAppSrc);
  console.log("ALL UNIFIED PENDING BAR A1-A3 TESTS PASSED");
})().catch((err) => { console.error(err); process.exit(1); });
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("unified pending bar A1-A3 test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL UNIFIED PENDING BAR A1-A3 TESTS PASSED") {
		t.Fatalf("unified pending bar A1-A3 test exited without completion marker:\n%s", string(out))
	}
	t.Logf("%s", string(out))
}
