package web

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSidebarRenderSessionsPerfAndRegression verifies the three sidebar
// renderSessions() performance optimizations and guards against behavioral
// regressions:
//  1. planAHerdSeen in-memory cache avoids repeated JSON.parse on 1s SSE ticks
//     and immediately honors direct localStorage writes/removals (including
//     unit tests mutating localStorage directly).
//  2. renderSessions() sorts lightweight recent records before slicing to
//     RECENT_PLAN_A_N (3) and only calls histRow/extRow on the displayed rows
//     (preserving active extCur pinning, extAll expand/collapse, and search).
//  3. renderSessions() computes list signatures before DOM writes, skips gmSnap
//     when #live-list (and recent group layout) did not change, and always
//     performs layout reads strictly before DOM writes when #live-list changes.
func TestSidebarRenderSessionsPerfAndRegression(t *testing.T) {
	t.Parallel()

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
const marker = "  boot();\n})();";
assert.ok(appSrc.includes(marker), "app.js keeps the boot tail marker");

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

function buildEnv() {
  const storage = new Map();
  const bySel = new Map();
  const ops = [];
  const stats = {
    herdGetItem: 0,
    herdSetItem: 0,
    jsonParseTotal: 0,
    jsonParseHerd: 0,
    rectReads: [],
  };

  function makeEl(id) {
    const listeners = new Map();
    const attrs = new Map();
    let textContentVal = "";
    let innerHTMLVal = "";
    let hiddenVal = false;
    const el = {
      id, tagName: "DIV", value: "",
      disabled: false, checked: false, open: true, className: "", title: "",
      style: { setProperty() {}, removeProperty() {} },
      dataset: {}, classList: makeClassList(), children: [],
      scrollTop: 0, scrollHeight: 200, clientHeight: 200, clientWidth: 400,
      offsetWidth: 400, offsetHeight: 40, offsetParent: {}, isConnected: true,
      _qs: {}, _qsa: {},
      get textContent() { return textContentVal; },
      set textContent(v) {
        const s = String(v ?? "");
        textContentVal = s;
        ops.push("write:text:" + id);
      },
      get innerHTML() { return innerHTMLVal; },
      set innerHTML(v) {
        innerHTMLVal = String(v ?? "");
        ops.push("write:html:" + id);
      },
      get hidden() { return hiddenVal; },
      set hidden(v) {
        hiddenVal = !!v;
        ops.push("write:hidden:" + id);
      },
      addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
      removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
      dispatch(type, ev) {
        ev = ev || {};
        const e = {
          type, target: el, currentTarget: el, defaultPrevented: false,
          preventDefault() { this.defaultPrevented = true; },
          stopPropagation() {}, composedPath() { return [el]; },
        };
        for (const k of Object.keys(ev)) e[k] = ev[k];
        for (const fn of (listeners.get(type) || []).slice()) fn(e);
        return e;
      },
      querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
      querySelectorAll(sel) { return el._qsa[sel] || []; },
      setAttribute(k, v) {
        attrs.set(k, String(v));
        ops.push("write:attr:" + id + ":" + k);
      },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : ""; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      closest() { return null; },
      contains() { return false; },
      append() {}, remove() {}, after() {}, focus() {}, click() {}, scrollIntoView() {},
      getBoundingClientRect() {
        stats.rectReads.push(id);
        ops.push("read:rect:" + id);
        return { top: 40, bottom: 80, left: 0, right: 300, width: 300, height: 40 };
      },
    };
    for (const k of ["parentNode", "parentElement"]) {
      Object.defineProperty(el, k, { value: null, writable: true, enumerable: false, configurable: true });
    }
    return el;
  }

  function getEl(sel) {
    if (!bySel.has(sel)) {
      const el = makeEl(sel);
      el.parentElement = makeEl(sel + ":parent");
      bySel.set(sel, el);
    }
    return bySel.get(sel);
  }

  const doc = {
    documentElement: makeEl("html"),
    body: makeEl("body"),
    hidden: false,
    title: "Collie",
    hasFocus() { return true; },
    createElement(tag) { return makeEl(tag); },
    getElementById(id) { return getEl("#" + id); },
    querySelector(sel) { return sel === "dialog[open]" ? null : getEl(sel); },
    querySelectorAll() { return []; },
    addEventListener() {},
    removeEventListener() {},
  };

  const nativeJSON = JSON;
  const trackedJSON = {
    stringify: (...args) => nativeJSON.stringify(...args),
    parse(text, reviver) {
      stats.jsonParseTotal++;
      if (typeof text === "string" && text.includes("done@")) {
        stats.jsonParseHerd++;
      }
      return nativeJSON.parse(text, reviver);
    },
  };

  const localStorageObj = {
    getItem(k) {
      if (k === "collie.planAHerdSeen") stats.herdGetItem++;
      return storage.has(k) ? storage.get(k) : null;
    },
    setItem(k, v) {
      if (k === "collie.planAHerdSeen") stats.herdSetItem++;
      storage.set(k, String(v));
    },
    removeItem(k) {
      storage.delete(k);
    },
  };

  const ctx = {
    console: { log() {}, info() {}, warn() {}, error(...a) { console.error(...a); } },
    JSON: trackedJSON,
    document: doc, window: null, globalThis: null,
    location: { hash: "#/collie", search: "", pathname: "/", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie" },
    history: { state: {}, replaceState() {}, pushState() {}, back() {} },
    navigator: { userAgent: "NodeTest", platform: "Linux", language: "zh-CN", languages: ["zh-CN", "zh"] },
    localStorage: localStorageObj,
    matchMedia() { return { matches: false, addEventListener() {}, addListener() {}, removeEventListener() {} }; },
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
    isSecureContext: true, innerWidth: 1440, innerHeight: 900,
    CSS: { escape(s) { return String(s); }, supports() { return true; } },
    URL, URLSearchParams, Blob, Uint8Array, TextEncoder, atob, AbortController,
    crypto: { randomUUID() { return "perf-uuid-" + storage.size; } },
    performance: { now() { return 1000; } },
    requestAnimationFrame(fn) { try { fn(1000); } catch {} return 0; },
    cancelAnimationFrame() {},
    setTimeout() { return 0; }, clearTimeout() {},
    setInterval() { return 0; }, clearInterval() {},
    queueMicrotask,
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    Event, CustomEvent,
    HTMLDialogElement: { prototype: {} },
    getComputedStyle() { return { getPropertyValue() { return ""; } }; },
    getSelection() { return { isCollapsed: true, toString() { return ""; } }; },
    fetch: async () => ({ ok: true, status: 200, headers: { get() { return ""; } }, json: async () => ({ ok: true }) }),
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;

  vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
  const expose =
    "  booted = true; cachePreAuth = false;\n" +
    "  globalThis.__S = {\n" +
    "    setState: (s) => { state = s; },\n" +
    "    setSup: (s) => { sup = normSup(s); },\n" +
    "    setExt: (e) => { ext = e || []; },\n" +
    "    setHist: (h) => { hist = h || []; },\n" +
    "    setView: (v, cur, ec) => { view = v; if (cur !== undefined) current = cur; if (ec !== undefined) extCur = ec; },\n" +
    "    setExtAll: (v) => { extAll = !!v; },\n" +
    "    setRecentFind: (open, q) => { recentFindOpen = !!open; recentFindQuery = String(q || ''); },\n" +
    "    renderSessions, renderSide, herdSeenMap, herdStateOf, herdSigOf, markHerdSeen, gmLive,\n" +
    "    addTopicTakeoverCandidate,\n" +
    "    makeMap: (entries) => new Map(entries),\n" +
    "  };\n})();";
  vm.runInNewContext(appSrc.replace(marker, expose), ctx, { filename: "web/app.js" });

  function resetTrackers() {
    ops.length = 0;
    stats.herdGetItem = 0;
    stats.herdSetItem = 0;
    stats.jsonParseTotal = 0;
    stats.jsonParseHerd = 0;
    stats.rectReads.length = 0;
  }

  return { ctx, getEl, storage, ops, stats, resetTrackers, T: ctx.__S };
}

const base = Date.parse("2026-12-06T09:00:00Z");
const ts = (min) => new Date(base - min * 60000).toISOString();
const oneMachine = [{ id: "", name: "devbox", local: true, online: true }];
const hrefIds = (html) => Array.from(String(html || "").matchAll(/href="#\/[pxh]\/([^"]+)"/g)).map((m) => decodeURIComponent(m[1]));

// ── 1. planAHerdSeen in-memory cache + direct localStorage invalidation ──
{
  const E = buildEnv();
  const { T, storage, stats } = E;
  assert.equal(T.gmLive(), true, "gmLive must be active in test VM");

  const doneAgents = Array.from({ length: 12 }, (_, i) => ({
    pane_id: "w" + (i + 1) + ":p1",
    name: "worker-" + (i + 1),
    kind: "claude",
    status: "done",
    is_agent: true,
    cwd: "/tmp/w" + i,
    created_at: ts(i + 1),
  }));
  const workers = doneAgents.map((a) => ({
    name: a.name, kind: a.kind, pane_id: a.pane_id, status: "done", created_at: a.created_at, ended: true,
  }));
  // Seed half of the done agents as already seen directly via localStorage.
  const initialSeen = {};
  for (let i = 0; i < 6; i++) {
    initialSeen["p:" + doneAgents[i].pane_id] = T.herdSigOf(doneAgents[i]);
  }
  storage.set("collie.planAHerdSeen", JSON.stringify(initialSeen));

  T.setState({ ok: true, agents: doneAgents, shells: [], machines: oneMachine });
  T.setSup({ router: { status: "idle", alive: true }, entries: [], workers });
  T.setExt([]);
  T.setHist([]);

  E.resetTrackers();
  T.renderSessions();
  assert.equal(stats.jsonParseHerd, 1, "initial renderSessions parses planAHerdSeen exactly once across 12 done agents");
  assert.equal(stats.herdGetItem, 1, "initial renderSessions reads localStorage once per render via shared seenMap");

  // 10 consecutive unchanged 1s SSE ticks: zero JSON.parse calls.
  E.resetTrackers();
  for (let i = 0; i < 10; i++) T.renderSessions();
  assert.equal(stats.jsonParseHerd, 0, "10 steady-state SSE ticks perform 0 JSON.parse on planAHerdSeen");
  assert.equal(stats.herdGetItem, 10, "each tick checks raw string at most once across all 12 done agents");

  // Direct herdStateOf reads also hit memory cache with 0 JSON.parse.
  E.resetTrackers();
  for (let i = 0; i < 12; i++) {
    assert.equal(T.herdStateOf(doneAgents[i]), i < 6 ? "read-done" : "unread");
  }
  assert.equal(stats.jsonParseHerd, 0, "12 direct herdStateOf calls perform 0 JSON.parse on warm cache");

  // Unit tests mutating localStorage directly must take effect immediately.
  const updatedSeen = { ...initialSeen, ["p:" + doneAgents[6].pane_id]: T.herdSigOf(doneAgents[6]) };
  E.ctx.localStorage.setItem("collie.planAHerdSeen", JSON.stringify(updatedSeen));
  E.resetTrackers();
  assert.equal(T.herdStateOf(doneAgents[6]), "read-done", "direct localStorage.setItem immediately invalidates cache");
  assert.equal(stats.jsonParseHerd, 1, "raw string change triggers exactly 1 fresh JSON.parse");
  assert.equal(T.herdStateOf(doneAgents[6]), "read-done", "second read reuses refreshed cache");
  assert.equal(stats.jsonParseHerd, 1, "no duplicate JSON.parse after cache refresh");

  // Direct localStorage.removeItem immediately resets to unread.
  E.ctx.localStorage.removeItem("collie.planAHerdSeen");
  E.resetTrackers();
  assert.equal(T.herdStateOf(doneAgents[0]), "unread", "direct localStorage.removeItem immediately clears seen state");
  assert.equal(stats.jsonParseHerd, 0, "null raw storage skips JSON.parse");

  // markHerdSeen updates both localStorage and memory cache without forcing re-parse.
  E.resetTrackers();
  T.markHerdSeen(doneAgents[0].pane_id, T.herdSigOf(doneAgents[0]));
  assert.equal(stats.herdSetItem, 1, "markHerdSeen writes localStorage once");
  assert.equal(T.herdStateOf(doneAgents[0]), "read-done", "markHerdSeen reflected immediately");
  assert.equal(stats.jsonParseHerd, 0, "markHerdSeen warms cache so subsequent read needs 0 JSON.parse");

  // Mutating the object returned by herdSeenMap() must NOT corrupt internal cache.
  const leaked = T.herdSeenMap();
  delete leaked["p:" + doneAgents[0].pane_id];
  assert.equal(T.herdStateOf(doneAgents[0]), "read-done", "mutating herdSeenMap() return value does not poison cache");

  // Corrupt/non-object JSON in localStorage falls back safely and caches.
  E.ctx.localStorage.setItem("collie.planAHerdSeen", "{not-json");
  assert.equal(T.herdStateOf(doneAgents[0]), "unread", "corrupt JSON falls back safely to empty map");
  E.ctx.localStorage.setItem("collie.planAHerdSeen", "[1,2,3]");
  assert.equal(T.herdStateOf(doneAgents[0]), "unread", "array JSON falls back safely to empty map");

  // When there are zero done agents, renderSessions does not even touch localStorage.
  T.setState({
    ok: true,
    agents: [{ pane_id: "w99:p1", name: "run-1", kind: "codex", status: "working", is_agent: true, created_at: ts(1) }],
    shells: [],
    machines: oneMachine,
  });
  T.setSup({ router: { status: "idle", alive: true }, entries: [], workers: [] });
  E.resetTrackers();
  T.renderSessions();
  assert.equal(stats.herdGetItem, 0, "0 done agents => 0 localStorage.getItem calls for planAHerdSeen");
  assert.equal(stats.jsonParseHerd, 0, "0 done agents => 0 JSON.parse calls for planAHerdSeen");
}

// ── 2. Lazy recent HTML materialization (sort lightweight -> slice -> render) ──
{
  const E = buildEnv();
  const { T, getEl } = E;
  const histRendered = new Set();
  const extRendered = new Set();

  // Build 200 unsorted history entries + 50 unsorted idle external sessions.
  const histList = Array.from({ length: 200 }, (_, i) => {
    // Interleave timestamps so the 3 newest are scattered across the array.
    const ageMin = (i === 137) ? 1 : (i === 42) ? 3 : (i === 188) ? 5 : (10 + ((i * 37) % 200));
    const item = {
      id: "h" + i,
      name: "History " + i,
      kind: "claude",
      cwd: "/tmp/h" + i,
      ended: ts(ageMin),
    };
    Object.defineProperty(item, "model", {
      enumerable: true,
      get() {
        histRendered.add(item.id);
        return "claude-sonnet";
      },
    });
    return item;
  });

  const extList = Array.from({ length: 50 }, (_, i) => {
    const ageMin = (i === 23) ? 2 : (20 + ((i * 19) % 150));
    const item = {
      id: "x" + i,
      title: "External " + i,
      app: "Cursor",
      live: false,
      status: "idle",
      cwd: "/tmp/x" + i,
      updated: ts(ageMin),
    };
    Object.defineProperty(item, "kind", {
      enumerable: true,
      get() {
        extRendered.add(item.id);
        return "cursor";
      },
    });
    return item;
  });

  T.setState({ ok: true, agents: [], shells: [], machines: oneMachine });
  T.setSup({ router: { status: "idle", alive: true }, entries: [], workers: [] });
  T.setHist(histList);
  T.setExt(extList);
  T.setExtAll(false);

  // Default collapsed Recent: only top 3 newest items (h137 @1m, x23 @2m, h42 @3m) are rendered.
  T.renderSessions();
  const collapsedHtml = getEl("#recent-list").innerHTML;
  assert.deepEqual(hrefIds(collapsedHtml), ["h137", "x23", "h42"],
    "collapsed Recent renders exact 3 newest items across hist+ext in DESC order");
  assert.equal(histRendered.size, 2, "histRow only invoked for the 2 displayed hist rows (not 200)");
  assert.equal(extRendered.size, 1, "extRow only invoked for the 1 displayed ext row (not 50)");
  assert.ok(collapsedHtml.includes("展开更多（247）"), "remaining count reflects full 250 - 3 = 247");

  // Active extCur outside top 3 is pinned as 4th row; still only 4 rows rendered.
  histRendered.clear();
  extRendered.clear();
  T.setView("ext", "", "h:h99");
  T.renderSessions();
  const pinnedHtml = getEl("#recent-list").innerHTML;
  assert.deepEqual(hrefIds(pinnedHtml), ["h137", "x23", "h42", "h99"],
    "active history outside top 3 is appended while collapsed");
  assert.equal(histRendered.size, 3, "histRow invoked for 3 rows (2 top + 1 pinned extCur)");
  assert.equal(extRendered.size, 1, "extRow invoked for 1 row");

  // Active recent search skips unused non-search recent row HTML generation.
  histRendered.clear();
  extRendered.clear();
  T.setView("collie", "", "");
  T.setRecentFind(true, "History 137");
  T.renderSessions();
  const searchHtml = getEl("#recent-list").innerHTML;
  assert.ok(searchHtml.includes("h137"), "recent search still finds matching history row");
  assert.equal(getEl("#recent-inline-cnt").textContent, "1", "recent search count badge updated");

  // Expanded extAll=true renders all 250 rows in newest-first order.
  T.setRecentFind(false, "");
  T.setExtAll(true);
  histRendered.clear();
  extRendered.clear();
  T.renderSessions();
  const expandedHtml = getEl("#recent-list").innerHTML;
  assert.equal(hrefIds(expandedHtml).length, 250, "expanded Recent renders all 250 rows");
  assert.deepEqual(hrefIds(expandedHtml).slice(0, 4), ["h137", "x23", "h42", "h188"],
    "expanded order stays strictly newest-first");
  assert.equal(histRendered.size, 200, "expanded mode builds all 200 hist rows");
  assert.equal(extRendered.size, 50, "expanded mode builds all 50 ext rows");
}

// ── 3. Zero forced synchronous reflow & conditional gmSnap ──
{
  const E = buildEnv();
  const { T, getEl, ops, stats } = E;

  const makeWorkingAgents = (n) => Array.from({ length: n }, (_, i) => ({
    pane_id: "live" + (i + 1) + ":p1",
    name: "agent-" + (i + 1),
    kind: "codex",
    status: "working",
    is_agent: true,
    cwd: "/tmp/live" + i,
    created_at: ts(i + 1),
  }));

  const agents10 = makeWorkingAgents(10);
  T.setState({ ok: true, agents: agents10, shells: [], machines: oneMachine });
  T.setSup({ router: { status: "idle", alive: true }, entries: [], workers: [] });
  T.setExt([]);
  T.setHist([{ id: "h1", name: "Older", kind: "claude", cwd: "/tmp/o", ended: ts(30) }]);

  // Render 1 (cold initial render): hydrates lists and sets _kR=1 without wasted gmSnap.
  E.resetTrackers();
  T.renderSessions();
  assert.equal(stats.rectReads.length, 0, "cold initial render skips unneeded gmSnap");
  assert.equal(getEl("#live-count").textContent, "10 个在跑", "initial live-count set");

  // Renders 2..11 (10 identical 1s SSE ticks): ZERO layout reads and ZERO DOM writes.
  E.resetTrackers();
  for (let i = 0; i < 10; i++) T.renderSessions();
  assert.equal(stats.rectReads.length, 0, "steady-state SSE ticks perform 0 getBoundingClientRect calls");
  const domWritesOnSteady = ops.filter((o) => o.startsWith("write:"));
  assert.deepEqual(domWritesOnSteady, [], "steady-state SSE ticks perform 0 redundant DOM writes: " + JSON.stringify(domWritesOnSteady));

  // Render 12: off-screen agent #10 (beyond LIVE_N=8 cap) flips working -> done.
  // #live-count changes (10 个在跑 -> 9/10 在跑), #live-list HTML does NOT change -> ZERO gmSnap.
  const agents10OneDone = agents10.map((a, idx) => (idx === 9 ? { ...a, status: "done" } : a));
  T.setState({ ok: true, agents: agents10OneDone, shells: [], machines: oneMachine });
  E.resetTrackers();
  T.renderSessions();
  assert.equal(getEl("#live-count").textContent, "9/10 在跑", "off-screen status updates #live-count");
  assert.equal(stats.rectReads.length, 0, "live-count-only change with unchanged #live-list triggers 0 gmSnap calls");

  // Render 13: actual #live-list change (new top agent arrives, changing BOTH #live-list and #live-count).
  // gmSnap MUST run for [#recent-group, #shell-group], and STRICTLY BEFORE any DOM write!
  const agents11 = [
    { pane_id: "live0:p1", name: "agent-0", kind: "claude", status: "working", is_agent: true, cwd: "/tmp/live0", created_at: ts(0) },
    ...agents10OneDone,
  ];
  T.setState({ ok: true, agents: agents11, shells: [], machines: oneMachine });
  E.resetTrackers();
  T.renderSessions();
  assert.equal(getEl("#live-count").textContent, "10/11 在跑", "#live-count updated on live-list change");
  assert.deepEqual(stats.rectReads, ["#recent-group", "#shell-group"],
    "actual #live-list change snaps [#recent-group, #shell-group] for FLIP");
  const lastReadIdx = Math.max(...ops.map((o, idx) => (o.startsWith("read:rect:") ? idx : -1)));
  const firstWriteIdx = ops.findIndex((o) => o.startsWith("write:"));
  assert.ok(lastReadIdx >= 0 && firstWriteIdx > lastReadIdx,
    "all gmSnap layout reads occur strictly before first DOM write (zero forced synchronous reflow): " + JSON.stringify(ops));

  // Render 14: #recent-group hidden -> visible transition still snaps #shell-group before unhiding.
  getEl("#recent-group").hidden = true;
  E.resetTrackers();
  T.renderSessions();
  assert.equal(getEl("#recent-group").hidden, false, "#recent-group unhidden cleanly");
  assert.ok(stats.rectReads.includes("#shell-group"), "unhiding #recent-group snaps #shell-group before write");
  const unhideReadIdx = ops.indexOf("read:rect:#shell-group");
  const unhideWriteIdx = ops.indexOf("write:hidden:#recent-group");
  assert.ok(unhideReadIdx >= 0 && unhideWriteIdx > unhideReadIdx,
    "#shell-group snapped before #recent-group.hidden write: " + JSON.stringify(ops));

  // Render 15: Recent expand (extAll=false -> true) with keyed DOM snaps only #shell-group before writes.
  T.setHist(Array.from({ length: 6 }, (_, i) => ({ id: "rh" + i, name: "R" + i, kind: "claude", cwd: "/tmp/r" + i, ended: ts(i + 1) })));
  T.setExtAll(false);
  T.renderSessions();
  // Simulate keyed DOM map populated by patchKeyedList in browser.
  const recentBox = getEl("#recent-list");
  const dRecent = new Date(ts(1));
  const recentDayKey = "__rday:" + dRecent.getFullYear() + "-" + String(dRecent.getMonth() + 1).padStart(2, "0") + "-" + String(dRecent.getDate()).padStart(2, "0");
  recentBox._keyedMap = T.makeMap([[recentDayKey, {}], ["rc:h:rh0", {}], ["rc:h:rh1", {}], ["rc:h:rh2", {}], ["__recent_more__", {}]]);
  T.setExtAll(true);
  E.resetTrackers();
  T.renderSessions();
  assert.deepEqual(stats.rectReads, ["#shell-group"],
    "recent structural expand snaps #shell-group for FLIP without snapping #recent-group");
  const expReadIdx = ops.indexOf("read:rect:#shell-group");
  const expWriteIdx = ops.findIndex((o) => o.startsWith("write:"));
  assert.ok(expReadIdx >= 0 && expWriteIdx > expReadIdx,
    "recent expand snaps #shell-group strictly before DOM writes: " + JSON.stringify(ops));

  // Render 16: text-only update inside Recent (same keys) skips group gmSnap.
  recentBox._keyedMap = T.makeMap([
    [recentDayKey, {}],
    ["rc:h:rh0", {}], ["rc:h:rh1", {}], ["rc:h:rh2", {}],
    ["rc:h:rh3", {}], ["rc:h:rh4", {}], ["rc:h:rh5", {}], ["__recent_more__", {}],
  ]);
  T.setHist(Array.from({ length: 6 }, (_, i) => ({ id: "rh" + i, name: "R-updated-" + i, kind: "claude", cwd: "/tmp/r" + i, ended: ts(i + 1) })));
  E.resetTrackers();
  T.renderSessions();
  assert.equal(stats.rectReads.length, 0, "same-key recent text update skips group gmSnap");
}

// ── 4. O(W+A) same-topic takeover index preserves all 4 invariants & avoids O(A*W) scans ──
{
  const E = buildEnv();
  const { T, getEl } = E;

  // 4a) Exact invariant checks: exclude self (name / pane_id), non-ended & non-router only,
  //     exact ERR_TAKEOVER_STATUS set, and strictly newer created_at (> not >=).
  const errA = { pane_id: "e1:p1", name: "wk-e1", kind: "codex", status: "idle", is_agent: true, cwd: "/tmp/e1", created_at: ts(10), topic: "Deploy API" };
  const errW = { name: "wk-e1", kind: "codex", pane_id: "e1:p1", status: "error", ended: false, created_at: ts(10), topic: "Deploy API" };
  const runCase = (extraWorkers, extraAgents = []) => {
    T.setState({ ok: true, agents: [errA, ...extraAgents], shells: [], machines: oneMachine });
    T.setSup({ router: { status: "idle", alive: true }, entries: [], workers: [errW, ...extraWorkers] });
    T.setExt([]);
    T.setHist([]);
    T.renderSessions();
    return {
      live: hrefIds(getEl("#live-list").innerHTML),
      recent: hrefIds(getEl("#recent-list").innerHTML),
    };
  };

  // Equal timestamp (ts(10) === ts(10)): NOT strictly newer -> must stay in 工作中
  let res = runCase([{ name: "wk-same-ts", kind: "claude", pane_id: "e2:p1", status: "working", ended: false, created_at: ts(10), topic: "deploy api" }]);
  assert.ok(res.live.includes("e1:p1"), "equal created_at must NOT retire error worker");

  // Older timestamp (ts(20) < ts(10)): NOT newer -> must stay in 工作中
  res = runCase([{ name: "wk-older", kind: "claude", pane_id: "e2:p1", status: "working", ended: false, created_at: ts(20), topic: "deploy api" }]);
  assert.ok(res.live.includes("e1:p1"), "older same-topic worker must NOT retire error worker");

  // Ended newer worker: ignored -> must stay in 工作中
  res = runCase([{ name: "wk-ended", kind: "claude", pane_id: "e2:p1", status: "done", ended: true, created_at: ts(2), topic: "deploy api" }]);
  assert.ok(res.live.includes("e1:p1"), "ended newer worker must NOT retire error worker");

  // Router newer worker: ignored -> must stay in 工作中
  res = runCase([{ name: "collie", kind: "claude", pane_id: "e2:p1", status: "working", ended: false, created_at: ts(2), topic: "deploy api" }]);
  assert.ok(res.live.includes("e1:p1"), "router worker must NOT retire error worker");

  // Self excluded by matching name (even with newer duplicate record & different pane_id)
  res = runCase([{ name: "wk-e1", kind: "claude", pane_id: "other:p9", status: "working", ended: false, created_at: ts(2), topic: "deploy api" }]);
  assert.ok(res.live.includes("e1:p1"), "same-name worker must be excluded as self");

  // Self excluded by matching pane_id (even with newer duplicate record & different name)
  res = runCase([{ name: "wk-alias", kind: "claude", pane_id: "e1:p1", status: "working", ended: false, created_at: ts(2), topic: "deploy api" }]);
  assert.ok(res.live.includes("e1:p1"), "same-pane_id worker must be excluded as self");

  // Non-takeover statuses (error, idle, unknown, failed) must NOT retire error worker
  for (const badSt of ["error", "idle", "unknown", "failed"]) {
    res = runCase([{ name: "wk-bad-" + badSt, kind: "claude", pane_id: "e2:p1", status: badSt, ended: false, created_at: ts(2), topic: "deploy api" }]);
    assert.ok(res.live.includes("e1:p1"), "disallowed takeover status " + badSt + " must NOT retire error worker");
  }

  // All 6 allowed takeover statuses must retire error worker when strictly newer + same normalized topic
  for (const okSt of ["working", "starting", "waiting", "retrying", "blocked", "done"]) {
    res = runCase([{ name: "wk-ok-" + okSt, kind: "claude", pane_id: "e2:p1", status: okSt, ended: false, created_at: ts(2), topic: "  DEPLOY   API " }]);
    assert.ok(!res.live.includes("e1:p1") && res.recent.includes("e1:p1"), "allowed takeover status " + okSt + " must retire error worker to 散养的");
  }

  // Cross-collision: newest worker shares name with a, second-newest shares pane_id with a,
  // third-newest has distinct name & pane_id -> must STILL find third-newest in O(1)!
  res = runCase([
    { name: "wk-e1", kind: "claude", pane_id: "x1:p1", status: "working", ended: false, created_at: ts(1), topic: "deploy api" },
    { name: "wk-other", kind: "claude", pane_id: "e1:p1", status: "working", ended: false, created_at: ts(2), topic: "deploy api" },
    { name: "wk-real-relay", kind: "claude", pane_id: "x3:p1", status: "working", ended: false, created_at: ts(3), topic: "deploy api" },
  ]);
  assert.ok(!res.live.includes("e1:p1") && res.recent.includes("e1:p1"), "cross-collision (same name + same pane_id ahead of real relay) still finds valid newer relay");

  // 4b) Randomized oracle equivalence test for addTopicTakeoverCandidate:
  //     verify bucket.length <= 5 always AND 100% agreement with brute-force scan across 200 trials.
  let seed = 0x51a7c3;
  const rnd = () => { seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0; return seed / 4294967296; };
  const namePool = ["", "n1", "n2", "n3", "n4"];
  const panePool = ["", "p1", "p2", "p3", "p4"];
  for (let trial = 0; trial < 200; trial++) {
    const count = 1 + Math.floor(rnd() * 14);
    const items = [];
    const bucket = [];
    for (let i = 0; i < count; i++) {
      const c = {
        created: Math.floor(rnd() * 8) * 100,
        name: namePool[Math.floor(rnd() * namePool.length)],
        paneId: panePool[Math.floor(rnd() * panePool.length)],
      };
      items.push(c);
      T.addTopicTakeoverCandidate(bucket, c);
      assert.ok(bucket.length <= 5, "dominating takeover bucket must stay bounded to <= 5 entries, got " + bucket.length);
    }
    for (const qName of namePool) {
      for (const qPane of panePool) {
        for (const mine of [-1, 0, 100, 300, 500, 700]) {
          const oracle = items.some((w) => w.created > mine && !(w.name && w.name === qName) && !(w.paneId && w.paneId === qPane));
          let fast = false;
          for (let i = 0; i < bucket.length; i++) {
            const w = bucket[i];
            if (w.created <= mine) break;
            if ((w.name && w.name === qName) || (w.paneId && w.paneId === qPane)) continue;
            fast = true;
            break;
          }
          assert.equal(fast, oracle, "oracle mismatch on trial " + trial + " q=(" + qName + "," + qPane + "," + mine + ")");
        }
      }
    }
  }

  // 4c) Linear O(W+A) scaling check: 120 unread error agents + 120 workers on the SAME topic
  //     retires all 119 older errors and keeps only the newest error in 工作中 cleanly.
  const manyAgents = [];
  const manyWorkers = [];
  for (let i = 0; i < 120; i++) {
    const t = new Date(base + i * 1000).toISOString();
    const isNewest = i === 119;
    manyAgents.push({ pane_id: "m" + i + ":p1", name: "wk-m-" + i, kind: "codex", status: isNewest ? "working" : "idle", is_agent: true, cwd: "/tmp/m", created_at: t, topic: "hot topic" });
    manyWorkers.push({ name: "wk-m-" + i, kind: "codex", pane_id: "m" + i + ":p1", status: isNewest ? "working" : "error", ended: false, created_at: t, topic: "hot topic" });
  }
  T.setState({ ok: true, agents: manyAgents, shells: [], machines: oneMachine });
  T.setSup({ router: { status: "idle", alive: true }, entries: [], workers: manyWorkers });
  T.setExt([]);
  T.setHist([]);
  const t0 = Date.now();
  T.renderSessions();
  const elapsedMs = Date.now() - t0;
  const liveIds = hrefIds(getEl("#live-list").innerHTML);
  assert.deepEqual(liveIds, ["m119:p1"], "119 superseded same-topic error workers retire cleanly leaving only newest relay");
  assert.ok(elapsedMs < 2000, "120x120 same-topic renderSessions should finish well under 2s, took " + elapsedMs + "ms");
}

console.log("ALL_SIDEBAR_RENDER_PERF_TESTS_OK");
`

	out, err := runNodeScript(t, "", script, appJSPath)
	if err != nil {
		t.Fatalf("sidebar render perf regression test failed: %v\n%s", err, string(out))
	}
	t.Log(string(out))
}
