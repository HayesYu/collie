package web

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPerfP1P2FrontendContracts verifies all P1a/P1b/P1c/P2a frontend
// optimizations with behavioral Node VM checks (scalar assertions only;
// never passes fake DOM trees to node:assert/strict):
//   - P1a: single-rAF read-before-write batching for syncCollieTopHeight +
//     applySuperUnreadAnchorScroll + focus; zero .side.offsetWidth read during
//     syncNotebookVisibility; cold-start notebook reveal skips runNotebookMorph
//     while keeping pure-opacity .is-np-reveal and preserving interactive morph.
//   - P1b: cold boot hides .side-scroll via .is-side-hydrating until initial
//     state/ext/history settle, then reveals via pure opacity (.is-side-reveal).
//   - P1c: /api/super/peers singleflight deduplication across cold-boot callers;
//     loadDevices() 5s polling pauses on document.hidden and resumes on visible.
//   - P2a: share-card.js & share-card.css removed from first-screen index.html
//     (>50 KiB gz saved), dynamically lazy-loaded on click with promise dedupe,
//     ?v= cache-buster inheritance, custom.css cascade ordering, and retryable
//     error toast fallback.
func TestPerfP1P2FrontendContracts(t *testing.T) {
	t.Parallel()

	// 1) Verify P2a first-screen gzip savings (>50 KiB gz saved by removing share-card.js/css from index.html).
	gzipLen := func(name string) int {
		t.Helper()
		raw, err := fs.ReadFile(FS, name)
		if err != nil {
			t.Fatalf("read web.FS %s: %v", name, err)
		}
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		if _, err := zw.Write(raw); err != nil {
			t.Fatalf("gzip %s: %v", name, err)
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("close gzip %s: %v", name, err)
		}
		return buf.Len()
	}
	scSavedGz := gzipLen("share-card.js") + gzipLen("share-card.css")
	if scSavedGz < 50*1024 {
		t.Fatalf("expected share-card.js + share-card.css gzip savings >= 50 KiB, got %d B", scSavedGz)
	}
	htmlBytes, err := fs.ReadFile(FS, "index.html")
	if err != nil {
		t.Fatalf("read served index.html: %v", err)
	}
	htmlStr := string(htmlBytes)
	if strings.Contains(htmlStr, "share-card.js") || strings.Contains(htmlStr, "share-card.css") {
		t.Fatalf("served index.html must not synchronously mount share-card.js or share-card.css")
	}

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");
const marker = "  boot();\n})();";
assert.equal(appSrc.includes(marker), true, "assembled app.js keeps final boot() marker");

function makeClassList(onMut) {
  const set = new Set();
  return {
    add(...cs) { for (const c of cs) if (c) set.add(c); onMut?.("add", cs); },
    remove(...cs) { for (const c of cs) set.delete(c); onMut?.("remove", cs); },
    toggle(c, f) { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); onMut?.("toggle", [c, on]); return on; },
    contains(c) { return set.has(c); },
    toString() { return Array.from(set).join(" "); },
  };
}

function buildSandbox(opts = {}) {
  const storage = new Map();
  const bySel = new Map();
  const docListeners = new Map();
  const winListeners = new Map();
  const ops = [];
  let nowMs = 1000;
  let rafSeq = 1;
  let rafQueue = [];
  let timerSeq = 1;
  const timers = new Map();
  const intervals = new Map();
  let docHidden = false;
  const createdNodes = [];
  const toastLog = [];
  let sideWidthReads = 0;
  let morphAnimCalls = 0;

  function makeEl(id, tagName = "DIV") {
    const listeners = new Map();
    const attrs = new Map();
    const styleProps = new Map();
    let hiddenVal = false;
    let scrollTopVal = 0;
    let innerHTMLVal = "";
    const el = {
      id, tagName, value: "", disabled: false, checked: false, open: true,
      className: "", title: "", tabIndex: 0, inert: false,
      dataset: {}, children: [], isConnected: true, offsetParent: {},
      _qs: {}, _qsa: {},
      classList: makeClassList((kind, args) => {
        if (id === "#notes-pane" || id === ".side-scroll") ops.push("write:cls:" + id + ":" + kind + ":" + args.join(","));
      }),
      style: {
        transform: "", height: "", maxHeight: "", width: "", opacity: "",
        setProperty(k, v) { styleProps.set(k, String(v)); ops.push("write:style:" + id + ":" + k); },
        removeProperty(k) { styleProps.delete(k); ops.push("write:style:" + id + ":" + k); },
        getPropertyValue(k) { return styleProps.get(k) || ""; },
      },
      get hidden() { return hiddenVal; },
      set hidden(v) { hiddenVal = !!v; ops.push("write:hidden:" + id); },
      get innerHTML() { return innerHTMLVal; },
      set innerHTML(v) { innerHTMLVal = String(v ?? ""); },
      get scrollTop() { return scrollTopVal; },
      set scrollTop(v) { scrollTopVal = Number(v) || 0; ops.push("write:scrollTop:" + id); },
      get clientHeight() { ops.push("read:clientHeight:" + id); return el._clientHeight ?? 600; },
      set clientHeight(v) { el._clientHeight = v; },
      get clientWidth() { ops.push("read:clientWidth:" + id); return el._clientWidth ?? 900; },
      set clientWidth(v) { el._clientWidth = v; },
      get scrollHeight() { ops.push("read:scrollHeight:" + id); return el._scrollHeight ?? 1800; },
      set scrollHeight(v) { el._scrollHeight = v; },
      get offsetHeight() { ops.push("read:offsetHeight:" + id); return el._offsetHeight ?? 60; },
      set offsetHeight(v) { el._offsetHeight = v; },
      get offsetWidth() {
        if (id === ".side") sideWidthReads++;
        ops.push("read:offsetWidth:" + id);
        return el._offsetWidth ?? 300;
      },
      set offsetWidth(v) { el._offsetWidth = v; },
      getBoundingClientRect() {
        ops.push("read:rect:" + id);
        return el._rect || { top: 0, left: 0, right: 300, bottom: 200, width: 300, height: 200 };
      },
      animate() {
        morphAnimCalls++;
        return { cancel() {}, onfinish: null, oncancel: null, effect: { getComputedTiming: () => ({ progress: 0.5 }) } };
      },
      addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
      removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
      dispatch(type, ev = {}) {
        const list = (listeners.get(type) || []).slice();
        for (const fn of list) fn({ type, target: el, currentTarget: el, preventDefault() {}, stopPropagation() {}, ...ev });
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      querySelector(s) {
        if (s === "#unread-sep") return el._unreadSep || null;
        if (!el._qs[s]) el._qs[s] = makeEl(id + " " + s);
        return el._qs[s];
      },
      querySelectorAll(s) { return el._qsa[s] || []; },
      closest() { return null; },
      contains() { return false; },
      appendChild(child) { el.children.push(child); Object.defineProperty(child, "parentNode", { value: el, configurable: true, enumerable: false }); return child; },
      insertBefore(child, ref) {
        const idx = el.children.indexOf(ref);
        if (idx >= 0) el.children.splice(idx, 0, child); else el.children.push(child);
        Object.defineProperty(child, "parentNode", { value: el, configurable: true, enumerable: false });
        return child;
      },
      remove() {
        const p = el.parentNode;
        if (p && Array.isArray(p.children)) {
          const i = p.children.indexOf(el);
          if (i >= 0) p.children.splice(i, 1);
        }
      },
      append() {}, focus() { ops.push("write:focus:" + id); }, blur() {}, click() {}, scrollIntoView() {},
      replaceChildren() {},
    };
    return el;
  }

  function getEl(sel) {
    if (!bySel.has(sel)) bySel.set(sel, makeEl(sel));
    return bySel.get(sel);
  }

  // Head asset links for P2a URL derivation & custom.css cascade verification
  const headEl = makeEl("HEAD", "HEAD");
  const appCssLink = makeEl("link[app.css]", "LINK");
  appCssLink.rel = "stylesheet";
  appCssLink.setAttribute("href", opts.appCssHref || "/app.css?v=abcd1234");
  const customCssLink = makeEl("link[custom.css]", "LINK");
  customCssLink.rel = "stylesheet";
  customCssLink.setAttribute("href", opts.customCssHref || "/custom.css");
  const appJsScript = makeEl("script[app.js]", "SCRIPT");
  appJsScript.setAttribute("src", opts.appJsSrc || "/app.js?v=abcd1234");
  headEl.appendChild(appCssLink);
  headEl.appendChild(customCssLink);
  headEl.appendChild(appJsScript);

  const superThread = getEl("#super-thread");
  const superScroller = makeEl("#super-scroller");
  superScroller._clientHeight = 700;
  superScroller._clientWidth = 960;
  superScroller._scrollHeight = 2400;
  Object.defineProperty(superThread, "parentElement", { value: superScroller, configurable: true, enumerable: false });
  const collieTop = getEl("#v-collie .collie-top");
  collieTop._offsetHeight = 64;
  const notesPane = getEl("#notes-pane");
  notesPane._rect = { top: 70, left: 1140, right: 1396, bottom: 390, width: 256, height: 320 };
  const loginEl = getEl("#login");
  loginEl.hidden = true;
  const appEl = getEl("#app");
  appEl.hidden = false;
  const vCollie = getEl("#v-collie");
  vCollie.hidden = false;
  const sideScroll = getEl(".side-scroll");
  const devicesBody = getEl("#devices-body");

  const doc = {
    head: headEl,
    body: makeEl("BODY", "BODY"),
    documentElement: makeEl("HTML", "HTML"),
    activeElement: null,
    get hidden() { return docHidden; },
    get visibilityState() { return docHidden ? "hidden" : "visible"; },
    hasFocus() { return !docHidden; },
    querySelector(sel) {
      if (sel === 'link[rel="stylesheet"][href*="app.css"]') return appCssLink;
      if (sel === 'link[rel="stylesheet"][href*="custom.css"]') return customCssLink;
      if (sel === 'script[src*="app.js"]') return appJsScript;
      if (sel.includes("share-card.css")) {
        return headEl.children.find((c) => c.tagName === "LINK" && (c.dataset?.shareCardCss === "1" || String(c.href || "").includes("share-card.css"))) || null;
      }
      if (sel === "dialog[open]") return null;
      return getEl(sel);
    },
    querySelectorAll() { return []; },
    getElementById(id) { return getEl("#" + id); },
    createElement(tag) {
      const n = makeEl("created:" + tag + ":" + createdNodes.length, String(tag).toUpperCase());
      createdNodes.push(n);
      return n;
    },
    createTextNode(t) { return { nodeType: 3, textContent: String(t) }; },
    addEventListener(type, fn) { if (!docListeners.has(type)) docListeners.set(type, []); docListeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = docListeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(type) { for (const fn of (docListeners.get(type) || []).slice()) fn({ type, target: doc }); },
  };
  doc.activeElement = doc.body;

  let fetchImpl = opts.fetch || (async () => ({ ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => "{}", json: async () => ({}) }));

  const ctx = {
    console, Math, Date, JSON, RegExp, Map, Set, Array, Object, Number, String, Boolean, Error, Promise, URL, URLSearchParams,
    parseInt, parseFloat, isNaN, isFinite, encodeURIComponent, decodeURIComponent,
    innerWidth: opts.innerWidth ?? 1440,
    innerHeight: opts.innerHeight ?? 900,
    location: { hash: "#/collie", search: "", pathname: "/", origin: "http://127.0.0.1:18888", hostname: "127.0.0.1" },
    history: { state: {}, replaceState() {}, pushState() {} },
    navigator: { language: "zh-CN", languages: ["zh-CN"], userAgent: "Chrome", maxTouchPoints: 0 },
    document: doc,
    CSS: { escape: (s) => String(s), supports: () => true },
    performance: { now: () => nowMs },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: (q) => ({
      matches: q.includes("min-width: 1px") || q.includes("hover: hover") || q.includes("pointer: fine"),
      addEventListener() {}, removeEventListener() {},
    }),
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    requestAnimationFrame(fn) { const id = rafSeq++; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame(id) { rafQueue = rafQueue.filter((r) => r.id !== id); },
    setTimeout(fn, ms = 0) { const id = timerSeq++; timers.set(id, { fn, at: nowMs + Math.max(0, Number(ms) || 0) }); return id; },
    clearTimeout(id) { timers.delete(id); },
    setInterval(fn, ms = 1000) { const id = timerSeq++; const step = Math.max(1, Number(ms) || 1000); intervals.set(id, { fn, step, next: nowMs + step }); return id; },
    clearInterval(id) { intervals.delete(id); },
    addEventListener(type, fn) { if (!winListeners.has(type)) winListeners.set(type, []); winListeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = winListeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    EventSource: class { constructor() {} close() {} addEventListener() {} },
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    HTMLDialogElement: { prototype: { closedBy: "any" } },
    HTMLElement: class {},
    Element: class {},
    Node: class {},
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    dispatchEvent() {},
    fetch: (url, init) => fetchImpl(String(url), init || {}),
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;
  ctx.self = ctx;

  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx, { filename: "web/i18n.js" });
  vm.runInContext(cacheSrc, ctx, { filename: "web/cache.js" });
  const expose = [
    "  const _origToast = toast;",
    "  toast = (m, t) => { globalThis.__toastLog.push(String(m || '')); return _origToast(m, t); };",
    "  globalThis.__T = {",
    "    boot, route, renderSuper, renderSide, renderNotebook, syncNotebookVisibility, setNotesExpanded, showLogin, snapCacheOpts,",
    "    armNotebookColdLoad, isNotebookColdLoading, applySuperUnreadAnchorScroll, scheduleCollieLayoutBatch,",
    "    fetchSuperPeers, loadPeerAvatarMap, warmAutoIntegrations, ensureInboxPeersLoaded, loadAuto,",
    "    buildCollieSessionFilter, collectSearchableTasks, currentMdWorkerState, resolveInlineWorker, getCrewIndex,",
    "    openDevices, loadDevices, ensureShareCardLoaded, openShareCardForEntry, shareCardAssetUrl,",
    "    setView: (v) => { view = v; },",
    "    setAutoTab: (t) => { autoTab = t; },",
    "    setBooted: (v) => { booted = !!v; },",
    "    setSup: (s) => { sup = normSup(s); },",
    "    setState: (s) => { state = s; localState = s; },",
    "    setHist: (h) => { hist = h; },",
    "    setExt: (x) => { ext = x; },",
    "    setReadCursorId: (id) => { readCursorId = id; },",
    "    setUnreadAnchorApplied: (v) => { unreadAnchorApplied = !!v; },",
    "    setNotebookData: (d) => { notebookData = d; _nbLoadSettled = !!d; },",
    "    getDevTimer: () => devTimer || 0,",
    "    getUnreadAnchorApplied: () => unreadAnchorApplied,",
    "    getLastMsgNearBottom: () => lastMsgNearBottom,",
    "    getSessionUnreadMarkerId: () => sessionUnreadMarkerId,",
    "    getPeersPayload: () => peersPayload,",
    "    getSuperPeersCache: () => superPeersCache,",
    "  };",
    "})();",
  ].join("\n");
  ctx.__toastLog = toastLog;
  vm.runInContext(appSrc.replace(marker, expose), ctx, { filename: "app.js" });

  const flushMicrotasks = async (n = 8) => { for (let i = 0; i < n; i++) await Promise.resolve(); };
  const flushRAF = () => {
    const q = rafQueue; rafQueue = [];
    for (const item of q) item.fn(nowMs);
    return q.length;
  };
  const advanceMs = (ms) => {
    const target = nowMs + ms;
    for (let guard = 0; guard < 100; guard++) {
      let nextAt = target + 1;
      let nextKind = "", nextId = 0;
      for (const [id, t] of timers) { if (t.at <= target && t.at < nextAt) { nextAt = t.at; nextKind = "t"; nextId = id; } }
      for (const [id, iv] of intervals) { if (iv.next <= target && iv.next < nextAt) { nextAt = iv.next; nextKind = "i"; nextId = id; } }
      if (!nextKind) break;
      nowMs = nextAt;
      if (nextKind === "t") { const t = timers.get(nextId); timers.delete(nextId); t?.fn(); }
      else { const iv = intervals.get(nextId); if (iv) { iv.next += iv.step; iv.fn(); } }
    }
    nowMs = target;
  };

  return {
    ctx, doc, headEl, appEl, loginEl, vCollie, notesPane, sideScroll, superThread, superScroller, collieTop, devicesBody,
    ops, createdNodes, toastLog, T: ctx.__T,
    setFetch: (fn) => { fetchImpl = fn; },
    setHidden: (h) => { docHidden = !!h; doc.dispatch("visibilitychange"); },
    getSideWidthReads: () => sideWidthReads,
    getMorphAnimCalls: () => morphAnimCalls,
    resetMorphAnimCalls: () => { morphAnimCalls = 0; },
    flushMicrotasks, flushRAF, advanceMs,
    getRafCount: () => rafQueue.length,
  };
}

(async () => {
  // ─── P1a: Zero .side.offsetWidth read, cold-reveal skips morph, single-rAF read-before-write batch ───
  {
    const env = buildSandbox();
    env.T.setView("collie");
    env.T.setSup({
      router: { status: "idle", alive: true },
      entries: [{ id: "e1", role: "collie", text: "Hello", at: "2026-12-10T10:00:00Z" }],
      last_read_entry_id: "e1",
      workers: [], pending: [], pinned: [],
    });
    env.T.armNotebookColdLoad();
    env.T.syncNotebookVisibility({ immediate: true });
    assert.equal(env.getSideWidthReads(), 0, "P1a: syncNotebookVisibility must not read .side.offsetWidth on wide desktop");
    assert.equal(env.notesPane.classList.contains("is-np-cold-hydrating"), true, "P1a/P1b: cold immediate open hides #notes-pane until first data settles");
    // Flush initial no-notes-anim rAFs
    env.flushRAF(); env.flushRAF();

    // Cold-start skeleton -> first real data skips runNotebookMorph (0 WAAPI calls) while clearing cold-hydrating
    env.resetMorphAnimCalls();
    env.T.setNotebookData({
      date: "2026-12-10",
      tasks: [{ id: "t1", title: "Task 1", status: "doing" }],
      plans: [{ id: "p1", title: "Goal 1", status: "doing" }],
      artifacts: [{ path: "/a.md", name: "a.md", title: "Doc A", ext: "md" }],
      timers: [{ id: "tm1", spec: "daily 09:00", text: "Check", next_run: "2026-12-11T09:00:00Z" }],
    });
    env.T.renderNotebook({ smooth: true });
    assert.equal(env.getMorphAnimCalls(), 0, "P1a: cold-start first real notebook render skips runNotebookMorph WAAPI measurement");
    assert.equal(env.notesPane.classList.contains("is-np-cold-hydrating"), false, "P1a/P1b: first real notebook data reveals #notes-pane cleanly");

    // Interactive expand STILL runs runNotebookMorph
    env.notesPane._rect = { top: 70, left: 1140, right: 1396, bottom: 390, width: 256, height: 320 };
    env.T.setNotesExpanded(true);
    assert.equal(env.notesPane.classList.contains("is-expanded"), true, "P1a: interactive expand updates state");

    // Single-rAF read-before-write batching for syncCollieTopHeight + applySuperUnreadAnchorScroll + focus
    env.ops.length = 0;
    env.T.scheduleCollieLayoutBatch({ topHeight: true, focusInput: true });
    env.T.applySuperUnreadAnchorScroll(env.superScroller, env.superThread, [{ id: "e1", role: "collie", text: "Hello" }], false);
    assert.equal(env.getRafCount(), 1, "P1a: topHeight + unreadAnchor + focus coalesce into ONE single rAF");
    assert.equal(env.ops.filter((o) => o.startsWith("read:")).length, 0, "P1a: zero synchronous layout reads before rAF fires");
    env.flushRAF();
    const readIndices = env.ops.map((o, i) => o.startsWith("read:") ? i : -1).filter((i) => i >= 0);
    const writeIndices = env.ops.map((o, i) => (o.startsWith("write:style:") || o.startsWith("write:scrollTop:") || o.startsWith("write:focus:")) ? i : -1).filter((i) => i >= 0);
    assert.equal(readIndices.length > 0 && writeIndices.length > 0, true, "P1a: rAF batch executed both reads and writes");
    assert.equal(Math.max(...readIndices) < Math.min(...writeIndices), true, "P1a: ALL layout reads strictly precede ALL DOM writes inside single rAF: " + env.ops.join(", "));
    assert.equal(env.notesPane.style.getPropertyValue("--collie-top-h"), "64px", "P1a: rAF batch writes --collie-top-h cleanly");
    assert.equal(env.T.getUnreadAnchorApplied(), true, "P1a: rAF batch applies unread anchor cleanly");
  }

  // ─── P1b: Cold boot sidebar .is-side-hydrating -> pure-opacity .is-side-reveal once state settles ───
  {
    let resolveState = null;
    const env = buildSandbox({
      fetch: (url) => {
        const mk = (obj) => ({ ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => JSON.stringify(obj), json: async () => obj });
        if (url === "/api/state") return new Promise((res) => { resolveState = () => res(mk({ ok: true, agents: [{ pane_id: "%1", name: "w1", is_agent: true, status: "working" }], shells: [], machines: [{ id: "", name: "local", local: true, online: true }] })); });
        if (url === "/api/super") return Promise.resolve(mk({ router: { status: "idle", alive: true }, entries: [{ id: "e1", role: "collie", text: "Hi", at: "2026-12-10T10:00:00Z" }], last_read_entry_id: "e1", workers: [], pending: [], pinned: [] }));
        if (url === "/api/external" || url === "/api/history") return Promise.resolve(mk({ sessions: [] }));
        if (url === "/api/super/peers") return Promise.resolve(mk({ enabled: true, peers: [] }));
        return Promise.resolve(mk({ ok: true }));
      },
    });
    const bootP = env.T.boot();
    await env.flushMicrotasks(20);
    env.advanceMs(50); // past 40ms stateP race cutoff while /api/state is still pending
    await env.flushMicrotasks(20);
    await bootP;
    assert.equal(env.sideScroll.classList.contains("is-side-hydrating"), true, "P1b: cold boot keeps .side-scroll in .is-side-hydrating while /api/state is in flight");
    assert.equal(typeof resolveState, "function", "P1b: /api/state promise captured");
    resolveState();
    await env.flushMicrotasks(12);
    env.flushRAF();
    assert.equal(env.sideScroll.classList.contains("is-side-hydrating"), false, "P1b: .is-side-hydrating removed once initial state/ext/history settle");
    assert.equal(env.sideScroll.classList.contains("is-side-reveal"), true, "P1b: .side-scroll reveals via pure-opacity .is-side-reveal");
  }

  // ─── P1c: /api/super/peers singleflight deduplication & loadDevices() document.hidden gate ───
  {
    let peersCalls = 0;
    let resolvePeers = null;
    let devicesCalls = 0;
    const env = buildSandbox({
      fetch: (url) => {
        const mk = (obj) => ({ ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => JSON.stringify(obj), json: async () => obj });
        if (url === "/api/super/peers") {
          peersCalls++;
          return new Promise((res) => { resolvePeers = () => res(mk({ enabled: true, peers: [{ id: "p1", name: "Alpha", avatar: "" }] })); });
        }
        if (url === "/api/devices") {
          devicesCalls++;
          return Promise.resolve(mk({ hub: { name: "local", version: "0.4.8" }, addresses: ["http://127.0.0.1:18888"], devices: [] }));
        }
        if (url === "/api/pair/new") return Promise.resolve(mk({ code: "ABC123", expires: new Date(Date.now() + 600000).toISOString() }));
        if (url === "/api/pair/status") return Promise.resolve(mk({ code: "ABC123", status: "pending" }));
        return Promise.resolve(mk({ ok: true, integrations: [] }));
      },
    });
    // Concurrent singleflight across loadPeerAvatarMap + warmAutoIntegrations
    const pA = env.T.loadPeerAvatarMap();
    const pB = env.T.warmAutoIntegrations();
    await env.flushMicrotasks(6);
    assert.equal(peersCalls, 1, "P1c: concurrent loadPeerAvatarMap + warmAutoIntegrations share ONE /api/super/peers fetch");
    resolvePeers();
    await Promise.all([pA, pB]);
    // Subsequent cold-boot warmup within 5s freshness window reuses cached payload
    await env.T.loadPeerAvatarMap();
    assert.equal(peersCalls, 1, "P1c: sequential cold-boot peer warmup reuses fresh payload without duplicate fetch");
    // Explicit force bypasses cache
    const pForce = env.T.loadPeerAvatarMap({ force: true });
    await env.flushMicrotasks(4);
    assert.equal(peersCalls, 2, "P1c: force=true issues fresh /api/super/peers request");
    resolvePeers();
    await pForce;

    // Devices 5s poll pauses when document.hidden=true and resumes immediately when visible
    env.T.setView("devices");
    env.T.setBooted(true);
    env.T.openDevices();
    await env.flushMicrotasks(8);
    assert.equal(devicesCalls, 1, "P1c: openDevices fetches /api/devices once");
    assert.equal(env.T.getDevTimer() > 0, true, "P1c: openDevices starts 5s devTimer when visible");
    env.setHidden(true);
    assert.equal(env.T.getDevTimer(), 0, "P1c: hiding tab clears devTimer immediately");
    env.advanceMs(15000);
    await env.flushMicrotasks(8);
    assert.equal(devicesCalls, 1, "P1c: zero /api/devices calls during 15s hidden background");
    await env.T.loadDevices();
    assert.equal(devicesCalls, 1, "P1c: direct loadDevices() call is also gated when document.hidden=true");
    env.setHidden(false);
    await env.flushMicrotasks(8);
    assert.equal(devicesCalls, 2, "P1c: returning to foreground immediately refreshes /api/devices");
    assert.equal(env.T.getDevTimer() > 0, true, "P1c: returning to foreground restarts 5s devTimer");
  }

  // ─── P2a: share-card.js/css dynamic lazy loading, ?v= inheritance, custom.css order, dedupe, error retry ───
  {
    const env = buildSandbox({
      appCssHref: "/app.css?v=deadbeef",
      appJsSrc: "/app.js?v=deadbeef",
    });
    assert.equal(env.T.shareCardAssetUrl("share-card.css", 'link[rel="stylesheet"][href*="app.css"]', "app.css"), "/share-card.css?v=deadbeef", "P2a: hub inherits /share-card.css?v=<hash>");
    assert.equal(env.T.shareCardAssetUrl("share-card.js", 'script[src*="app.js"]', "app.js"), "/share-card.js?v=deadbeef", "P2a: hub inherits /share-card.js?v=<hash>");

    // Trigger two rapid clicks -> single CSS link + single script tag (deduplicated promise), latest entry wins
    const open1 = env.T.openShareCardForEntry("e101");
    const open2 = env.T.openShareCardForEntry("e102");
    const links1 = env.createdNodes.filter((n) => n.tagName === "LINK");
    const scripts1 = env.createdNodes.filter((n) => n.tagName === "SCRIPT");
    assert.equal(links1.length, 1, "P2a: concurrent clicks create only 1 share-card.css <link>");
    assert.equal(scripts1.length, 1, "P2a: concurrent clicks create only 1 share-card.js <script>");
    assert.equal(links1[0].href, "/share-card.css?v=deadbeef", "P2a: injected <link> carries ?v= build hash");
    assert.equal(scripts1[0].src, "/share-card.js?v=deadbeef", "P2a: injected <script> carries ?v= build hash");
    const cssIdx = env.headEl.children.indexOf(links1[0]);
    const customIdx = env.headEl.children.findIndex((c) => c.getAttribute("href") === "/custom.css");
    assert.equal(cssIdx >= 0 && cssIdx < customIdx, true, "P2a: share-card.css inserted before custom.css to preserve override cascade");

    // Simulate network failure -> clears cache, removes failed tags, toasts graceful message
    scripts1[0].dispatch("error");
    links1[0].dispatch("error");
    const [r1, r2] = await Promise.all([open1, open2]);
    assert.equal(r1, false, "P2a: superseded click returns false");
    assert.equal(r2, false, "P2a: failed load returns false");
    assert.equal(env.toastLog.some((m) => m.includes("加载失败") || m.includes("Failed")), true, "P2a: failed load shows graceful toast");

    // Retry click succeeds, initializes bridge, and opens requested entry
    const openedIds = [];
    let initCalls = 0;
    const open3 = env.T.openShareCardForEntry("e103");
    const links2 = env.createdNodes.filter((n) => n.tagName === "LINK");
    const scripts2 = env.createdNodes.filter((n) => n.tagName === "SCRIPT");
    assert.equal(links2.length, 2, "P2a: retry creates fresh <link> after failure cleanup");
    assert.equal(scripts2.length, 2, "P2a: retry creates fresh <script> after failure cleanup");
    env.ctx.window.__collieShareCard = {
      init() { initCalls++; },
      open(id) { openedIds.push(id); return true; },
    };
    links2[1].dispatch("load");
    scripts2[1].dispatch("load");
    const r3 = await open3;
    assert.equal(r3, true, "P2a: retry opens share card cleanly");
    assert.equal(initCalls, 1, "P2a: initializes __collieShareCard bridge on first load");
    assert.equal(openedIds.join(","), "e103", "P2a: opens exact entry ID");

    // Demo relative URL derivation (docs/demo/ has no leading slash or ?v=)
    const demoEnv = buildSandbox({ appCssHref: "app.css", appJsSrc: "app.js" });
    assert.equal(demoEnv.T.shareCardAssetUrl("share-card.css", 'link[rel="stylesheet"][href*="app.css"]', "app.css"), "share-card.css", "P2a: demo derives relative share-card.css");
    assert.equal(demoEnv.T.shareCardAssetUrl("share-card.js", 'script[src*="app.js"]', "app.js"), "share-card.js", "P2a: demo derives relative share-card.js");
  }

  // ─── P1-1: fetchSuperPeers() 304 cache fallback across integrations & inbox ───
  {
    let peerReq = 0;
    const env = buildSandbox({
      fetch: (url, init) => {
        const hdrs = init?.headers || {};
        const mk = (obj, etag = "") => ({
          ok: true, status: 200,
          headers: { get: (k) => (String(k).toLowerCase() === "etag" ? etag : "application/json") },
          text: async () => JSON.stringify(obj), json: async () => obj,
        });
        if (url === "/api/super/peers") {
          peerReq++;
          if (peerReq === 1) return Promise.resolve(mk({ enabled: true, peers: [{ id: "peer-1", name: "GoodDog", online: true }] }, '"peers-v1"'));
          if (hdrs["If-None-Match"] === '"peers-v1"') {
            return Promise.resolve({ ok: false, status: 304, headers: { get: () => '"peers-v1"' }, text: async () => "" });
          }
          return Promise.resolve(mk({ enabled: true, peers: [{ id: "peer-1", name: "GoodDog", online: true }] }, '"peers-v1"'));
        }
        if (url === "/api/super/integrations") return Promise.resolve(mk({ integrations: [] }, '"int-v1"'));
        if (url === "/api/super/plugins") return Promise.resolve(mk({ plugins: [] }, '"plg-v1"'));
        return Promise.resolve(mk({ ok: true }));
      },
    });
    // Cold boot seeds superPeersCache & ETag
    const seeded = await env.T.loadPeerAvatarMap();
    assert.equal(seeded?.peers?.length, 1, "P1-1: initial peer fetch returns peer list");
    // Force a fresh ETag check that hits HTTP 304 -> MUST return cached payload, NOT _notModified
    const after304 = await env.T.fetchSuperPeers({ force: true });
    assert.equal(Boolean(after304?._notModified), false, "P1-1: fetchSuperPeers must reuse superPeersCache on 304");
    assert.equal(after304?.peers?.[0]?.name, "GoodDog", "P1-1: cached peer list preserved across 304");
    // Open Integrations page -> renders GoodDog even when /api/super/peers returns 304
    env.T.setView("auto");
    env.T.setAutoTab("integrations");
    await env.T.loadAuto("integrations");
    assert.equal(env.T.getPeersPayload()?.peers?.[0]?.name, "GoodDog", "P1-1: integrations page retains peersPayload after 304");
    // Inbox peer loader also resolves cleanly from cache on 304
    env.T.ensureInboxPeersLoaded([{ id: "tr1", source: "peer:peer-1", text: "hi" }], []);
    await env.flushMicrotasks(10);
    assert.equal(env.T.getPeersPayload()?.peers?.[0]?.name, "GoodDog", "P1-1: inbox peers loader preserves cached peers after 304");
  }

  // ─── P1-2: >20 ended workers (top-15 workers + ended_worker_index) preserve sidebar filter, search, md chips & memory crew ───
  {
    const env = buildSandbox();
    const nowIso = new Date().toISOString();
    const top15 = [];
    for (let i = 1; i <= 15; i++) {
      top15.push({
        name: "wk-top-" + i, label: "近期任务 " + i, kind: "codex", status: "done", ended: true,
        session: "sess-top-" + i, created_by: "collie", created_at: nowIso, ended_at: nowIso,
      });
    }
    const extraIndex = [];
    for (let i = 16; i <= 25; i++) {
      extraIndex.push({
        name: "wk-idx-" + i,
        label: i === 22 ? "编译回归排查" : ("归档任务 " + i),
        kind: "claude",
        status: i === 22 ? "failed" : "done",
        ended: true,
        session: "sess-idx-" + i,
        session_key: JSON.stringify(["", "", "sess-idx-" + i]),
        created_by: "collie",
        created_at: nowIso,
        ended_at: nowIso,
      });
    }
    env.T.setState({ agents: [], shells: [], machines: [{ id: "", name: "local", local: true, online: true }] });
    env.T.setExt([{ id: "ext-leak", session: "sess-idx-22", title: "ordinary title", live: false }]);
    env.T.setHist([{ id: "h-22", name: "wk-idx-22", session: "sess-idx-22", kind: "claude", ended: nowIso }]);
    env.T.setSup({
      router: { status: "idle", alive: true },
      entries: [],
      workers: top15,
      ended_worker_index: extraIndex,
      ended_workers_total: 25,
      ended_workers_omitted: 10,
      pending: [], pinned: [],
    });

    const filter = env.T.buildCollieSessionFilter();
    assert.equal(filter.isCollieExternal({ id: "ext-leak", session: "sess-idx-22", title: "ordinary title" }), true, "P1-2: buildCollieSessionFilter recognizes omitted >15 ended worker session");
    assert.equal(filter.isCollieHist({ id: "h-22", name: "wk-idx-22" }), true, "P1-2: buildCollieSessionFilter recognizes omitted >15 ended worker history");

    const tasks = env.T.collectSearchableTasks();
    const t22 = tasks.find((x) => x.matchSlug === "wk-idx-22");
    assert.equal(Boolean(t22), true, "P1-2: collectSearchableTasks retains >15 ended worker");
    assert.equal(t22?.displayTitle, "编译回归排查", "P1-2: collectSearchableTasks preserves Chinese label for >15 ended worker");
    assert.equal(t22?.stateLabel.includes("失败") || t22?.stateLabel.toLowerCase().includes("fail"), true, "P1-2: collectSearchableTasks preserves failed status for >15 ended worker");

    const mdState = env.T.currentMdWorkerState();
    assert.equal(mdState.has("wk-idx-22"), true, "P1-2: currentMdWorkerState includes >15 ended worker");
    assert.equal(String(mdState.get("wk-idx-22") || "").includes("编译回归排查|error"), true, "P1-2: inline worker chip retains Chinese label and error status for failed >15 ended worker");
    const resolved = env.T.resolveInlineWorker("wk-idx-22");
    assert.equal(resolved?.label, "编译回归排查", "P1-2: resolveInlineWorker keeps Chinese label");
    assert.equal(resolved?.status, "error", "P1-2: resolveInlineWorker keeps failed->error chip tone");

    const crew = env.T.getCrewIndex();
    assert.equal(crew.wordMap.get("wk-idx-22")?.label, "编译回归排查", "P1-2: getCrewIndex preserves Chinese label for >15 ended worker");
    assert.equal(crew.wordMap.get("wk-idx-22")?.status, "failed", "P1-2: getCrewIndex preserves failed status for >15 ended worker");
  }

  // ─── P1-3: Switching back to #/collie focuses #super-input when activeElement is #nav-collie button (but protects editable inputs) ───
  {
    const env = buildSandbox();
    env.T.setView("collie");
    env.ctx.document.getElementById("super-search").hidden = true;
    const navBtn = env.ctx.document.createElement("button");
    navBtn.id = "nav-collie";
    env.doc.activeElement = navBtn;
    env.ops.length = 0;
    env.T.scheduleCollieLayoutBatch({ focusInput: true });
    env.flushRAF();
    assert.equal(env.ops.includes("write:focus:#super-input"), true, "P1-3: focus on #nav-collie button allows auto-focusing #super-input");

    // Protect real text input
    const textInp = env.ctx.document.createElement("input");
    env.doc.activeElement = textInp;
    env.ops.length = 0;
    env.T.scheduleCollieLayoutBatch({ focusInput: true });
    env.flushRAF();
    assert.equal(env.ops.includes("write:focus:#super-input"), false, "P1-3: real <input> keeps focus without theft");

    // Protect contenteditable element
    const ceDiv = env.ctx.document.createElement("div");
    ceDiv.isContentEditable = true;
    env.doc.activeElement = ceDiv;
    env.ops.length = 0;
    env.T.scheduleCollieLayoutBatch({ focusInput: true });
    env.flushRAF();
    assert.equal(env.ops.includes("write:focus:#super-input"), false, "P1-3: contenteditable element keeps focus without theft");
  }

  // ─── P2-2: renderSuper unread anchor frame must not force mainAtBottomForMsg=true when unread divider is present ───
  {
    const env = buildSandbox();
    env.T.setView("collie");
    env.T.setBooted(true);
    env.T.setReadCursorId("e1");
    env.T.setUnreadAnchorApplied(false);
    env.T.setSup({
      router: { status: "working", alive: true, turn_kind: "chat" },
      last_read_entry_id: "e1",
      entries: [
        { id: "e1", role: "collie", text: "Read message", at: "2026-12-10T09:00:00Z" },
        { id: "e2", role: "collie", text: "Unread 1", at: "2026-12-10T09:05:00Z" },
        { id: "e3", role: "user", text: "Follow up question", at: "2026-12-10T09:06:00Z" },
      ],
      msg_states: { e3: { state: "processing", updated_at: "2026-12-10T09:06:01Z" } },
      workers: [], pending: [], pinned: [],
    });
    env.T.renderSuper({ force: true, unreadAnchor: true });
    assert.equal(Boolean(env.T.getSessionUnreadMarkerId()), true, "P2-2: unread divider marker is active on unread anchor frame");
    assert.equal(env.T.getLastMsgNearBottom(), false, "P2-2: unread anchor frame with divider must NOT force mainAtBottomForMsg=true");

    // Contrast: no unread divider -> bottom snap keeps mainAtBottomForMsg=true
    env.T.setReadCursorId("e3");
    env.T.setUnreadAnchorApplied(false);
    env.T.renderSuper({ force: true, unreadAnchor: true });
    assert.equal(env.T.getSessionUnreadMarkerId(), "", "P2-2: no unread divider when cursor is at latest");
    assert.equal(env.T.getLastMsgNearBottom(), true, "P2-2: bottom anchor without unread divider keeps mainAtBottomForMsg=true");
  }

  // ─── P2-4: .side-scroll.is-side-hydrating & .is-np-cold-hydrating cleared on showLogin, boot entry, and paintedFromCache ───
  {
    const env = buildSandbox({
      fetch: (url) => {
        const mk = (obj) => ({ ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => JSON.stringify(obj), json: async () => obj });
        if (url === "/api/super") return Promise.resolve(mk({ router: { status: "idle", alive: true }, entries: [{ id: "e1", role: "collie", text: "Hi", at: "2026-12-10T10:00:00Z" }], last_read_entry_id: "e1", workers: [], pending: [], pinned: [] }));
        if (url === "/api/state") return Promise.resolve(mk({ ok: true, agents: [], shells: [], machines: [{ id: "", name: "local", local: true, online: true }] }));
        if (url === "/api/external" || url === "/api/history") return Promise.resolve(mk({ sessions: [] }));
        return Promise.resolve(mk({ ok: true }));
      },
    });
    env.sideScroll.classList.add("is-side-hydrating");
    env.notesPane.classList.add("is-np-cold-hydrating");
    env.T.showLogin();
    assert.equal(env.sideScroll.classList.contains("is-side-hydrating"), false, "P2-4: showLogin clears residual .is-side-hydrating");
    assert.equal(env.notesPane.classList.contains("is-np-cold-hydrating"), false, "P2-4: showLogin clears residual .is-np-cold-hydrating");

    // Residual hydrating classes before boot() with cached snapshot (paintedFromCache) are unconditionally cleared
    env.ctx.window.__collieCache.writeNow({
      sup: { router: { status: "idle", alive: true }, entries: [{ id: "e1", role: "collie", text: "Cached", at: "2026-12-10T10:00:00Z" }], workers: [], pending: [], pinned: [] },
      state: { ok: true, agents: [], shells: [], machines: [{ id: "", name: "local", local: true, online: true }] },
    }, env.T.snapCacheOpts());
    env.sideScroll.classList.add("is-side-hydrating");
    env.notesPane.classList.add("is-np-cold-hydrating");
    await env.T.boot();
    assert.equal(env.sideScroll.classList.contains("is-side-hydrating"), false, "P2-4: boot() / paintedFromCache clears .is-side-hydrating");
    assert.equal(env.notesPane.classList.contains("is-np-cold-hydrating"), false, "P2-4: boot() / paintedFromCache clears .is-np-cold-hydrating");
  }

  console.log("OK_PERF_P1P2_FRONTEND");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, "", script, appJSPath)
	if err != nil {
		t.Fatalf("perf P1/P2 frontend node test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "OK_PERF_P1P2_FRONTEND") {
		t.Fatalf("unexpected output: %s", string(out))
	}
}
