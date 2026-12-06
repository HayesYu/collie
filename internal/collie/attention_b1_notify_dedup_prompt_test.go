package collie

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAttentionB1RouterPromptContract(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	sp.bin = "collie"
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatalf("read ROUTER.md: %v", err)
	}
	if len(b) > 12700 {
		t.Fatalf("ROUTER.md exceeded 12700 byte budget: %d", len(b))
	}
	doc := string(b)
	for _, want := range []string{
		"Ending with a question/confirmation",
		"(one tap, no typing)",
		"gather facts via a read-only worker for a clear pick",
		"include key facts/evidence",
		"put your recommended pick first",
		"Handle reversible, high-confidence calls yourself and brief the outcome.",
		"once you have a recommended pick and key facts.",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("ROUTER.md missing A6 guidance %q:\n%s", want, doc)
		}
	}
	driveStart := strings.Index(doc, "## Drive it forward\n")
	if driveStart < 0 {
		t.Fatalf("ROUTER.md missing ## Drive it forward section")
	}
	driveLower := strings.ToLower(doc[driveStart:])
	for _, neg := range []string{"never", "don't", "do not", "avoid"} {
		if strings.Contains(driveLower, neg) {
			t.Fatalf("ROUTER.md ## Drive it forward must stay strictly positive (found %q)", neg)
		}
	}
	activeMirror := routerInstructionFile(sp.st.Settings.RouterKind)
	mb, err := os.ReadFile(filepath.Join(sp.routerDir(), activeMirror))
	if err != nil {
		t.Fatalf("read %s: %v", activeMirror, err)
	}
	if string(mb) != doc {
		t.Fatalf("%s diverged from ROUTER.md", activeMirror)
	}
}

func TestAttentionB1NotifyTriageAndReportDedupJS(t *testing.T) {
	t.Parallel()
	requireNode(t)
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	script := `
"use strict";
const fs = require("fs");
const path = require("path");
const vm = require("vm");
const assert = require("assert/strict");

const root = process.argv[1];
const bundle = require(path.join(root, "scripts", "web-bundle.cjs"));
const appSrc = bundle.readWebAppJS(root);
const cssSrc = bundle.readWebAppCSS(root);
const i18nSrc = fs.readFileSync(path.join(root, "web", "i18n.js"), "utf8");

// ─── 1. Standalone pure module checks (01b-notify-triage.js; 04b-report-dedup.js removed) ───
{
  const notifyModSrc = fs.readFileSync(path.join(root, "web", "js", "01b-notify-triage.js"), "utf8");
  assert.equal(fs.existsSync(path.join(root, "web", "js", "04b-report-dedup.js")), false, "04b-report-dedup.js must be removed");
  assert.ok(!appSrc.includes("computeFoldedWorkerReports"), "app.js must not embed folded worker report-fold clutter");
  assert.ok(!cssSrc.includes(".report-fold {"), "app.css must not include removed .report-fold CSS");
  const modCtx = vm.createContext({});
  vm.runInContext(
    notifyModSrc + "\n" +
    "globalThis.__M = { classifyBrowserNotifyEntry, createEntryNotifyTracker, classifyAgentTransition };",
    modCtx
  );
  const M = modCtx.__M;

  // 1a) Entry classification rules (A4)
  assert.equal(M.classifyBrowserNotifyEntry({ id: "e1", role: "collie", text: "普通回复" }), null, "plain Collie reply stays silent");
  assert.equal(M.classifyBrowserNotifyEntry({ id: "e2", role: "event", tone: "done", ref: "wk-1", text: "wk-1 回报：进度 50%" }), null, "routine worker report stays silent");
  assert.equal(M.classifyBrowserNotifyEntry({ id: "e3", role: "collie", text: "已处理", options: ["A"], pick: { state: "picked", text: "A" } }), null, "already settled decision stays silent");
  const plain = (x) => (x == null ? x : JSON.parse(JSON.stringify(x)));
  assert.deepEqual(
    plain(M.classifyBrowserNotifyEntry({ id: "e4", role: "collie", text: "选哪个？", options: ["方案 A", "方案 B"] })),
    { level: "decision", priority: 2, eventKey: "entry:e4", tag: "collie-entry-e4" }
  );
  assert.deepEqual(
    plain(M.classifyBrowserNotifyEntry({ id: "e5", role: "collie", text: "待确认草稿", check: true })),
    { level: "check", priority: 1, eventKey: "entry:e5", tag: "collie-entry-e5" }
  );
  assert.deepEqual(
    plain(M.classifyBrowserNotifyEntry({ id: "e6", role: "event", tone: "error", ref: "collie", text: "Collie 出错了" })),
    { level: "error", priority: 3, eventKey: "entry:e6", tag: "collie-entry-e6" }
  );
  assert.equal(
    M.classifyBrowserNotifyEntry({ id: "e7", role: "event", tone: "error", ref: "wk-1", text: "wk-1 出错了（已自动重试 1 次）：timeout" }, () => true),
    null,
    "hidden worker error chatter stays silent"
  );

  // 1b) Tracker watermark, priority, and strict dedup
  const idNum = (id) => parseInt(String(id || "").replace(/^[a-z]+/i, ""), 10) || 0;
  const tr = M.createEntryNotifyTracker();
  assert.equal(tr.collect([{ id: "e10", role: "collie", text: "历史决策", options: ["好"] }], { allowNotify: false, idNum }), null, "priming never notifies");
  assert.equal(tr.collect([
    { id: "e10", role: "collie", text: "历史决策", options: ["好"] },
    { id: "e11", role: "collie", text: "普通进展汇报" },
    { id: "e12", role: "event", tone: "done", ref: "wk-1", text: "wk-1 回报：跑完了" },
  ], { allowNotify: true, idNum }), null, "plain reply + worker report stay silent");
  const batchHit = tr.collect([
    { id: "e13", role: "collie", text: "需要拍板", options: ["按推荐做", "再看看"] },
    { id: "e14", role: "collie", text: "附带一句普通说明" },
  ], { allowNotify: true, idNum });
  assert.equal(batchHit?.entry?.id, "e13", "decision card in mixed batch still notifies");
  assert.equal(tr.collect([
    { id: "e13", role: "collie", text: "需要拍板", options: ["按推荐做", "再看看"] },
  ], { allowNotify: true, idNum }), null, "same entry never notifies twice");
  const errWin = tr.collect([
    { id: "e15", role: "collie", text: "待办确认", check: true },
    { id: "e16", role: "event", tone: "error", ref: "collie", text: "服务连接失败" },
  ], { allowNotify: true, idNum });
  assert.equal(errWin?.meta?.level, "error", "error beats lower-priority check in same batch");
  assert.equal(errWin?.entry?.id, "e16");

  // 1c) Agent transition triage & episode dedup
  const doneRes = M.classifyAgentTransition(
    { pane_id: "p1", status: "done" },
    { status: "working", askVisible: false, notifiedKind: "" },
    { managed: false }
  );
  assert.equal(doneRes.toastKind, "done", "standalone done still keeps in-app toast");
  assert.equal(doneRes.browserNotify, null, "standalone done does NOT fire OS Notification");

  const blk1 = M.classifyAgentTransition(
    { pane_id: "p2", status: "blocked", ask_silenced: false },
    { status: "working", askVisible: false, notifiedKind: "" },
    { managed: true }
  );
  assert.equal(blk1.toastKind, "blocked");
  assert.equal(blk1.browserNotify?.tag, "collie-blocked-p2");
  assert.equal(blk1.nextNotifiedKind, "blocked");

  // Flicker ask_silenced while still blocked must NOT fire duplicate OS Notification
  const blkFlicker = M.classifyAgentTransition(
    { pane_id: "p2", status: "blocked", ask_silenced: false },
    { status: "blocked", askVisible: false, notifiedKind: "blocked" },
    { managed: true }
  );
  assert.equal(blkFlicker.browserNotify, null, "duplicate blocked notification suppressed within same episode");

  // Recover to working -> clears episode lock -> subsequent blocked notifies again
  const rec = M.classifyAgentTransition(
    { pane_id: "p2", status: "working" },
    { status: "blocked", askVisible: true, notifiedKind: "blocked" },
    { managed: true }
  );
  assert.equal(rec.nextNotifiedKind, "");
  const blk2 = M.classifyAgentTransition(
    { pane_id: "p2", status: "blocked", ask_silenced: false },
    { status: "working", askVisible: false, notifiedKind: "" },
    { managed: true }
  );
  assert.equal(blk2.browserNotify?.tag, "collie-blocked-p2", "new blocked episode notifies cleanly");
}

// ─── 2. Integrated DOM + renderSuper + i18n + background notification contracts ───
{
  const i18nCtx = vm.createContext({ window: {}, navigator: { language: "zh-CN" } });
  vm.runInContext(i18nSrc, i18nCtx);
  const I = i18nCtx.window.CollieI18n;
  for (const key of ["notify.enabled", "notify.disabled", "notify.default", "notify.testBody", "notify.agentError"]) {
    assert.ok(I.D.zh[key], "zh i18n missing " + key);
    assert.ok(I.D.en[key], "en i18n missing " + key);
  }
  assert.ok(!I.D.zh["notify.enabled"].includes("agent 完成"), "zh notify.enabled must reflect quiet tiered rules");
  assert.ok(!I.D.en["notify.enabled"].includes("finishes"), "en notify.enabled must reflect quiet tiered rules");

  // Lightweight DOM harness to exercise real renderSuper + resolveVisibleEntryId + triggerJumpFlash + notifyTransitions
  const storage = new Map();
  let docHidden = true, docFocused = false;
  const notified = [];
  const toasts = [];
  class FakeNotification {
    constructor(title, opts) {
      this.title = title;
      this.opts = opts || {};
      this.onclick = null;
      notified.push(this);
    }
  }
  FakeNotification.permission = "granted";
  FakeNotification.requestPermission = async () => "granted";

  function makeClassList(el) {
    const set = new Set();
    return {
      add(...xs) { for (const x of xs) if (x) set.add(x); el._cls = [...set].join(" "); },
      remove(...xs) { for (const x of xs) set.delete(x); el._cls = [...set].join(" "); },
      toggle(x, force) {
        const on = force === undefined ? !set.has(x) : !!force;
        if (on) set.add(x); else set.delete(x);
        el._cls = [...set].join(" ");
        return on;
      },
      contains(x) { return set.has(x); },
      _sync(s) { set.clear(); for (const t of String(s || "").split(/\s+/)) if (t) set.add(t); },
    };
  }
  function makeEl(id, tag = "DIV") {
    const attrs = new Map();
    const el = {
      id: id || "",
      tagName: tag.toUpperCase(),
      nodeType: 1,
      hidden: false,
      disabled: false,
      value: "",
      style: { setProperty() {}, removeProperty() {} },
      dataset: {},
      children: [],
      parentElement: null,
      parentNode: null,
      _html: "",
      _text: "",
      _cls: "",
      scrollTop: 0,
      scrollHeight: 800,
      clientHeight: 600,
      clientWidth: 960,
      addEventListener() {},
      removeEventListener() {},
      append(...nodes) { for (const n of nodes) if (n && typeof n === "object") { n.parentNode = this; n.parentElement = this; this.children.push(n); } },
      appendChild(n) { if (n && typeof n === "object") { n.parentNode = this; n.parentElement = this; this.children.push(n); } return n; },
      remove() { if (this.parentNode?.children) { const i = this.parentNode.children.indexOf(this); if (i >= 0) this.parentNode.children.splice(i, 1); } this.parentNode = null; this.parentElement = null; },
      contains(n) { return n === this || this.children.includes(n); },
      replaceChildren(...nodes) { this.children = []; this.append(...nodes); },
      setAttribute(k, v) { attrs.set(k, String(v)); if (k === "class") { this._cls = String(v); this.classList._sync(v); } },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      hasAttribute(k) { return attrs.has(k); },
      removeAttribute(k) { attrs.delete(k); },
      focus() {},
      blur() {},
      closest() { return null; },
      matches() { return false; },
      querySelector(sel) { return sel && sel.includes("dp-sheet") ? makeEl("", "DIV") : null; },
      querySelectorAll() { return []; },
      getBoundingClientRect() { return { top: 0, bottom: 100, left: 0, right: 600, width: 600, height: 100 }; },
      get className() { return this._cls; },
      set className(v) { this._cls = String(v || ""); this.classList._sync(this._cls); },
      get innerHTML() { return this._html; },
      set innerHTML(v) { this._html = String(v || ""); },
      get textContent() { return this._text; },
      set textContent(v) { this._text = String(v || ""); },
    };
    el.classList = makeClassList(el);
    for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
    Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
    return el;
  }

  const els = new Map();
  const getEl = (sel) => {
    if (!els.has(sel)) {
      const el = makeEl(sel.replace(/^#/, ""));
      if (sel === "#super-thread") el.parentElement = getEl("#super-scroller");
      els.set(sel, el);
    }
    return els.get(sel);
  };
  const doc = {
    documentElement: makeEl("html", "HTML"),
    body: makeEl("body", "BODY"),
    title: "Collie",
    get hidden() { return docHidden; },
    hasFocus() { return docFocused; },
    activeElement: null,
    querySelector(sel) {
      if (sel === "dialog[open]") return null;
      return getEl(sel);
    },
    querySelectorAll() { return []; },
    getElementById(id) { return getEl("#" + id); },
    createElement(tag) { return makeEl("", tag); },
    createTextNode(t) { return { nodeType: 3, textContent: String(t || "") }; },
    createDocumentFragment() { return makeEl("", "FRAGMENT"); },
    addEventListener() {},
    removeEventListener() {},
  };
  const ctx = vm.createContext({
    window: null,
    document: doc,
    innerWidth: 1280,
    innerHeight: 800,
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", hostname: "127.0.0.1", pathname: "/", search: "" },
    history: { replaceState() {}, pushState() {} },
    navigator: { language: "zh-CN", userAgent: "Mozilla/5.0", platform: "MacIntel", clipboard: { writeText: async () => {} } },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    isSecureContext: true,
    Notification: FakeNotification,
    CSS: { escape: (s) => String(s), supports: () => false },
    EventSource: class { constructor() {} addEventListener() {} close() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    HTMLElement: class {},
    HTMLDialogElement: class {},
    HTMLButtonElement: class {},
    HTMLDetailsElement: class {},
    AbortController, Blob, TextEncoder, Uint8Array, atob,
    crypto: { randomUUID: () => "b1-uuid-1" },
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    fetch: async () => ({ ok: true, status: 200, headers: { get: () => "" }, json: async () => ({ ok: true, agents: [], shells: [], machines: [], hubs: [], entries: [], workers: [] }), text: async () => "" }),
    performance: { now: () => Date.now() },
    setTimeout: (fn, ms) => { const t = setTimeout(fn, ms); t.unref?.(); return t; },
    clearTimeout, setInterval: () => 0, clearInterval() {},
    requestAnimationFrame: (fn) => { fn(); return 1; },
    cancelAnimationFrame() {},
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    focus() {},
    URL, URLSearchParams, Map, Set, WeakMap, WeakSet, Date, Math, JSON, RegExp, Error, Promise, Proxy,
    encodeURIComponent, decodeURIComponent, console,
  });
  ctx.window = ctx;
  ctx.globalThis = ctx;
  vm.runInContext(i18nSrc, ctx);
  storage.set("collie.notify", "true");
  storage.set("collie.lang", "zh");

  const hook =
    "  globalThis.__T = { setSup: (s) => { sup = normSup(s); }, setState: (st) => { localState = st; state = mergedState(); }, setView: (v) => { view = v; }, renderSuper, syncCollieNotifyWatermark, notifyTransitions, resolveVisibleEntryId, triggerJumpFlash, toast: (m, k) => toasts.push({ m, k }) };\n})();";
  const instrumented = appSrc
    .replace("function toast(", "function __origToast(")
    .replace(/\n\s*boot\(\);\s*\n\s*\}\)\(\);\s*$/, "\n  function toast(m, k) { globalThis.__toasts.push({ m, k }); }\n" + hook);
  ctx.__toasts = toasts;
  vm.runInContext(instrumented, ctx);
  const T = ctx.__T;
  T.setView("collie");

  // 2a) Render unreplied report vs replied report in #super-thread
  const baseMs = Date.parse("2026-12-03T10:00:00Z");
  const iso = (s) => new Date(baseMs + s * 1000).toISOString();
  T.setState({
    agents: [
      { pane_id: "w1:p1", name: "wk-auth", kind: "claude", status: "done", is_agent: true },
    ],
    shells: [],
    machines: [],
  });
  T.setSup({
    router: { status: "idle", alive: true },
    workers: [
      { name: "wk-auth", label: "鉴权排查", pane_id: "w1:p1", status: "done", ended: false },
      { name: "wk-open", label: "指标核对", pane_id: "w1:p2", status: "done", ended: false },
    ],
    entries: [
      { id: "e1", role: "event", tone: "done", ref: "wk-auth", text: "wk-auth 回报：定位到 token 过期刷新逻辑缺失，已补单测全绿", at: iso(0) },
      { id: "e2", role: "collie", text: "鉴权问题已定位并修完，单测全绿。", at: iso(18), re: { entry: "e1", worker: "wk-auth", who: "wk-auth", text: "定位到 token 过期刷新逻辑缺失" } },
      { id: "e3", role: "event", tone: "done", ref: "wk-open", text: "wk-open 回报：指标核对完毕，等待汇报", at: iso(60) },
    ],
  });
  T.renderSuper({ force: true });
  const html = getEl("#super-thread").innerHTML;

  // 2a) Raw worker report event rows (e1, e3) are hidden from main chat by default while Collie reply e2 renders cleanly
  assert.ok(!html.includes('class="report-fold"'), "Collie reply must NOT render noisy > 原汇报 report-fold");
  assert.ok(html.includes('data-id="e2"') && html.includes("鉴权问题已定位并修完"), "Collie reply e2 renders normally");
  assert.ok(!html.includes('data-id="e1"') && !html.includes('data-id="e3"'), "raw worker report events stay hidden from main chat by default");
  assert.equal(T.resolveVisibleEntryId("e1"), "e1", "e1 resolves directly without report folding");
  assert.equal(T.resolveVisibleEntryId("e3"), "e3", "e3 resolves directly");

  // 2b) Integrated A4 background notification check
  T.syncCollieNotifyWatermark([
    { id: "e1", role: "event", tone: "done", ref: "wk-auth", text: "wk-auth 回报：done" },
    { id: "e2", role: "collie", text: "普通结论" },
  ], false);
  notified.length = 0;

  // Ordinary Collie reply & worker report -> 0 browser notifications
  T.syncCollieNotifyWatermark([
    { id: "e3", role: "event", tone: "done", ref: "wk-open", text: "wk-open 回报：进度更新" },
    { id: "e4", role: "collie", text: "收到，继续推进。" },
  ], true);
  assert.equal(notified.length, 0, "plain reply + worker report stay silent in background");

  // --check todo confirmation -> 1 browser notification
  T.syncCollieNotifyWatermark([
    { id: "e5", role: "collie", text: "已起草回复，请确认发送", check: true },
  ], true);
  assert.equal(notified.length, 1, "--check fires background notification");
  assert.equal(notified[0].opts.tag, "collie-entry-e5");

  // Re-sending same e5 -> deduplicated (still 1)
  T.syncCollieNotifyWatermark([
    { id: "e5", role: "collie", text: "已起草回复，请确认发送", check: true },
  ], true);
  assert.equal(notified.length, 1, "same --check entry never double-notifies");

  // Visible error event -> fires browser notification
  T.syncCollieNotifyWatermark([
    { id: "e6", role: "event", tone: "error", ref: "collie", text: "Collie 卡住了，请检查" },
  ], true);
  assert.equal(notified.length, 2, "visible error event fires background notification");
  assert.equal(notified[1].opts.tag, "collie-entry-e6");

  // notifyTransitions: standalone agent done -> toast YES, browser Notification NO; BLOCKED -> both YES, deduped
  notified.length = 0;
  toasts.length = 0;
  T.notifyTransitions({
    agents: [
      { pane_id: "p-solo", name: "claude-1", kind: "claude", status: "working", is_agent: true, cwd: "/tmp/demo" },
      { pane_id: "p-blk", name: "wk-auth", kind: "claude", status: "working", is_agent: true, cwd: "/tmp/demo" },
    ],
  });
  T.notifyTransitions({
    agents: [
      { pane_id: "p-solo", name: "claude-1", kind: "claude", status: "done", is_agent: true, cwd: "/tmp/demo" },
      { pane_id: "p-blk", name: "wk-auth", kind: "claude", status: "blocked", ask_silenced: false, is_agent: true, cwd: "/tmp/demo" },
    ],
  });
  assert.equal(toasts.length, 2, "both standalone done and blocked emit in-app toast");
  assert.equal(notified.length, 1, "only BLOCKED fires OS Notification, not standalone done");
  assert.equal(notified[0].opts.tag, "collie-blocked-p-blk");

  // Repeated blocked frame -> 0 extra OS Notification
  T.notifyTransitions({
    agents: [
      { pane_id: "p-solo", name: "claude-1", kind: "claude", status: "done", is_agent: true, cwd: "/tmp/demo" },
      { pane_id: "p-blk", name: "wk-auth", kind: "claude", status: "blocked", ask_silenced: false, is_agent: true, cwd: "/tmp/demo" },
    ],
  });
  assert.equal(notified.length, 1, "steady blocked state does not re-notify");
}
`

	out, err := runNodeScript(t, script, repoRoot)
	if err != nil {
		t.Fatalf("attention B1 JS test failed: %v\n%s", err, string(out))
	}
}
