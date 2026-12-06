package web

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDrawThreadIncrementalSkipAndOpenChatRAFCoalescing(t *testing.T) {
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

function createHarness() {
  const width = 1440;
  const height = 900;
  let nowMs = 10_000;
  let timerSeq = 1;
  let intervalSeq = 1;
  let rafSeq = 1;
  const timers = new Map();
  const intervals = new Map();
  let rafQueue = [];
  const microtasks = [];
  const openedES = [];
  const storeMap = new Map();

  function escAttr(s) {
    return String(s || "").replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  }
  function decodeAttr(s) {
    return String(s || "").replace(/&quot;/g, '"').replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");
  }
  function makeClassList(el) {
    const set = new Set();
    const sync = () => { el._className = [...set].join(" "); };
    return {
      _setFromString(s) { set.clear(); for (const c of String(s || "").trim().split(/\s+/)) if (c) set.add(c); sync(); },
      add: (...cs) => { for (const c of cs) if (c) set.add(c); sync(); },
      remove: (...cs) => { for (const c of cs) if (c) set.delete(c); sync(); },
      toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); sync(); return on; },
      contains: (c) => set.has(c),
      [Symbol.iterator]: () => set.values(),
      toString: () => [...set].join(" "),
    };
  }

  function parseHtmlInto(parent, html) {
    parent.children = [];
    parent._textOnly = "";
    const src = String(html || "");
    const tokRe = /(<\/?[a-zA-Z][a-zA-Z0-9-]*(?:[^>"']|"[^"]*"|'[^']*')*\/?>)|([^<]+)/g;
    const stack = [parent];
    let m;
    while ((m = tokRe.exec(src))) {
      if (m[2] !== undefined) {
        const cur = stack[stack.length - 1];
        if (cur && cur.children.length === 0) cur._textOnly = (cur._textOnly || "") + m[2];
        continue;
      }
      const full = m[1];
      const hm = full.match(/^<(\/?)([a-zA-Z][a-zA-Z0-9-]*)([\s\S]*?)(\/?)>$/);
      if (!hm) continue;
      const isClose = hm[1] === "/";
      const tag = hm[2].toUpperCase();
      const attrStr = hm[3] || "";
      const isSelfClose = hm[4] === "/" || tag === "IMG" || tag === "INPUT" || tag === "BR" || tag === "HR" || tag === "PATH" || tag === "CIRCLE";
      if (isClose) {
        if (stack.length > 1) stack.pop();
        continue;
      }
      const node = makeEl("", tag);
      const attrRe = /([a-zA-Z0-9:-]+)(?:="([^"]*)")?/g;
      let am;
      while ((am = attrRe.exec(attrStr))) {
        node.setAttribute(am[1], am[2] !== undefined ? decodeAttr(am[2]) : "");
      }
      stack[stack.length - 1].appendChild(node);
      if (!isSelfClose) stack.push(node);
    }
  }

  function matchesSimple(node, sel) {
    if (!node || !sel) return false;
    for (const rawPart of sel.split(",")) {
      const part = rawPart.trim();
      if (!part) continue;
      if (part.includes(">")) {
        const parts = part.split(">").map((s) => s.trim()).filter(Boolean);
        if (parts.length === 2) {
          if (matchesSimple(node, parts[1]) && node.parentElement && matchesSimple(node.parentElement, parts[0])) return true;
          continue;
        }
      }
      if (part.includes(" ")) {
        const tokens = part.split(/\s+/).filter(Boolean);
        if (!matchesSimple(node, tokens[tokens.length - 1])) continue;
        let cur = node.parentElement, ti = tokens.length - 2;
        while (cur && ti >= 0) { if (matchesSimple(cur, tokens[ti])) ti--; cur = cur.parentElement; }
        if (ti < 0) return true;
        continue;
      }
      let ok = true, rest = part;
      const attrs = [];
      rest = rest.replace(/\[([^\]]+)\]/g, (_, inner) => { attrs.push(inner); return ""; });
      const idM = rest.match(/#([a-zA-Z0-9_-]+)/);
      if (idM) { if (node.id !== idM[1]) ok = false; rest = rest.replace(idM[0], ""); }
      const clss = rest.match(/\.[a-zA-Z0-9_-]+/g) || [];
      for (const cm of clss) { if (!node.classList?.contains(cm.slice(1))) ok = false; rest = rest.replace(cm, ""); }
      if (rest && rest !== "*" && node.tagName !== rest.toUpperCase()) ok = false;
      for (const am of attrs) {
        const eq = am.indexOf("=");
        if (eq >= 0) {
          const k = am.slice(0, eq).trim();
          const v = am.slice(eq + 1).trim().replace(/^["']|["']$/g, "");
          if (node.getAttribute(k) !== v) ok = false;
        } else if (!node.hasAttribute(am.trim())) ok = false;
      }
      if (ok) return true;
    }
    return false;
  }

  function walk(root, pred) {
    for (const ch of root.children || []) {
      if (pred(ch)) return ch;
      const hit = walk(ch, pred);
      if (hit) return hit;
    }
    return null;
  }
  function collect(root, pred, out = []) {
    for (const ch of root.children || []) {
      if (pred(ch)) out.push(ch);
      collect(ch, pred, out);
    }
    return out;
  }

  function makeEl(id = "", tagName = "DIV") {
    const listeners = new Map(), attrs = new Map(), styles = new Map();
    const el = {
      id, tagName, nodeType: 1, _className: "", _textOnly: "", _innerHTMLWrites: 0,
      value: "", hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
      title: "", href: "",
      dataset: {}, children: [], parentElement: null, parentNode: null,
      scrollTop: 0, clientHeight: 760, scrollWidth: 480, clientWidth: 480, offsetWidth: 480,
      style: {
        transform: "", opacity: "", transition: "", overflowAnchor: "", willChange: "", width: "", height: "",
        setProperty(k, v) { styles.set(k, String(v)); },
        getPropertyValue(k) { return styles.get(k) || ""; },
        removeProperty(k) { styles.delete(k); },
      },
      get childNodes() { return el.children; },
      get offsetHeight() { return el.clientHeight || 40; },
      get scrollHeight() { return Math.max(el.clientHeight, (el.children.length || 1) * 260); },
      get isConnected() {
        let cur = el;
        while (cur) {
          if (cur.id === "wd-thread" || cur.id === "thread" || cur.id === "body" || cur.id === "html") return true;
          cur = cur.parentElement || cur.parentNode;
        }
        return false;
      },
      get firstElementChild() { return el.children[0] || null; },
      get lastElementChild() { return el.children[el.children.length - 1] || null; },
      get childElementCount() { return el.children.length; },
      get nextElementSibling() {
        const p = el.parentElement; if (!p) return null;
        const i = p.children.indexOf(el); return i >= 0 ? (p.children[i + 1] || null) : null;
      },
      get className() { return el._className; },
      set className(v) { el.classList._setFromString(v); },
      get textContent() {
        if (el.children.length) return el.children.map((c) => c.textContent).join("");
        return el._textOnly || "";
      },
      set textContent(v) { el.children = []; el._textOnly = String(v ?? ""); },
      get innerHTML() {
        if (el.children.length) return el.children.map((c) => c.outerHTML).join("");
        return el._textOnly || "";
      },
      set innerHTML(v) {
        el._innerHTMLWrites++;
        parseHtmlInto(el, String(v ?? ""));
      },
      get outerHTML() {
        const tag = el.tagName.toLowerCase();
        const parts = [];
        if (el.id) parts.push('id="' + escAttr(el.id) + '"');
        if (el._className) parts.push('class="' + escAttr(el._className) + '"');
        if (el.open && tag === "details") parts.push("open");
        const seenData = new Set();
        for (const [k, v] of attrs.entries()) {
          if (k === "id" || k === "class" || k === "open") continue;
          if (k.startsWith("data-")) seenData.add(k);
          parts.push(k + '="' + escAttr(v) + '"');
        }
        for (const [dk, dv] of Object.entries(el.dataset)) {
          if (dv === undefined) continue;
          const attrName = "data-" + dk.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          if (!seenData.has(attrName)) parts.push(attrName + '="' + escAttr(dv) + '"');
        }
        const attrOut = parts.length ? " " + parts.join(" ") : "";
        return "<" + tag + attrOut + ">" + el.innerHTML + "</" + tag + ">";
      },
      setAttribute(k, v) {
        attrs.set(k, String(v));
        if (k === "class") el.classList._setFromString(v);
        else if (k === "id") el.id = String(v);
        else if (k === "open") el.open = true;
        else if (k === "inert") el.inert = true;
        else if (k.startsWith("data-")) {
          const ck = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
          el.dataset[ck] = String(v);
        }
      },
      getAttribute(k) {
        if (k === "class") return el._className;
        if (k === "id") return el.id;
        if (k.startsWith("data-")) {
          const ck = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
          if (ck in el.dataset && el.dataset[ck] !== undefined) return String(el.dataset[ck]);
        }
        return attrs.has(k) ? attrs.get(k) : null;
      },
      hasAttribute(k) {
        if (k === "open" && el.open) return true;
        if (attrs.has(k)) return true;
        if (k.startsWith("data-")) {
          const ck = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
          return ck in el.dataset && el.dataset[ck] !== undefined;
        }
        return false;
      },
      removeAttribute(k) {
        attrs.delete(k);
        if (k === "open") el.open = false;
        if (k === "inert") el.inert = false;
        if (k.startsWith("data-")) {
          const ck = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
          delete el.dataset[ck];
        }
      },
      appendChild(child) {
        if (!child) return child;
        if (child.parentElement) child.parentElement.removeChild(child);
        child.parentElement = el; child.parentNode = el;
        el.children.push(child);
        return child;
      },
      insertBefore(child, ref) {
        if (!child) return child;
        if (child.parentElement) child.parentElement.removeChild(child);
        child.parentElement = el; child.parentNode = el;
        const idx = ref ? el.children.indexOf(ref) : -1;
        if (idx >= 0) el.children.splice(idx, 0, child); else el.children.push(child);
        return child;
      },
      insertAdjacentHTML(pos, html) {
        const tmp = makeEl("", "TEMPLATE");
        parseHtmlInto(tmp, html);
        const nodes = [...tmp.children];
        if (pos === "afterbegin") {
          const first = el.children[0] || null;
          for (const n of nodes) el.insertBefore(n, first);
        } else {
          for (const n of nodes) el.appendChild(n);
        }
      },
      removeChild(child) {
        const i = el.children.indexOf(child);
        if (i >= 0) { el.children.splice(i, 1); child.parentElement = null; child.parentNode = null; }
        return child;
      },
      remove() { if (el.parentElement) el.parentElement.removeChild(el); },
      replaceWith(next) {
        const p = el.parentElement; if (!p) return;
        const i = p.children.indexOf(el);
        if (i >= 0) {
          if (next.parentElement) next.parentElement.removeChild(next);
          p.children[i] = next; next.parentElement = p; next.parentNode = p;
          el.parentElement = null; el.parentNode = null;
        }
      },
      addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, new Set()); listeners.get(type).add(fn); },
      removeEventListener(type, fn) { listeners.get(type)?.delete(fn); },
      closest(sel) {
        let cur = el;
        while (cur) { if (matchesSimple(cur, sel)) return cur; cur = cur.parentElement; }
        return null;
      },
      querySelector(sel) {
        if (sel.startsWith(":scope > ")) {
          const sub = sel.slice(9).trim();
          if (sub.includes(" ")) {
            const sp = sub.indexOf(" ");
            const direct = sub.slice(0, sp), rest = sub.slice(sp + 1).trim();
            for (const c of el.children) if (matchesSimple(c, direct)) { const h = c.querySelector(rest); if (h) return h; }
            return null;
          }
          return el.children.find((c) => matchesSimple(c, sub)) || null;
        }
        return walk(el, (n) => matchesSimple(n, sel));
      },
      querySelectorAll(sel) {
        if (sel.startsWith(":scope > ")) {
          const sub = sel.slice(9).trim();
          return el.children.filter((c) => matchesSimple(c, sub));
        }
        return collect(el, (n) => matchesSimple(n, sel));
      },
      getBoundingClientRect() { return { top: 60, bottom: 700, height: 640, left: 0, right: width, width }; },
      append(...ns) { for (const n of ns) if (n && typeof n === "object") el.appendChild(n); },
      after() {}, click() {}, scrollIntoView() {},
      showModal() { el.open = true; }, close() { el.open = false; },
      matches(sel) { return matchesSimple(el, sel); },
      contains(other) { let cur = other; while (cur) { if (cur === el) return true; cur = cur.parentElement; } return false; },
      focus() {}, blur() {}, scrollTo() {},
    };
    el.classList = makeClassList(el);
    if (tagName === "TEMPLATE") {
      el.content = { get children() { return el.children; } };
    }
    return el;
  }

  const els = new Map();
  function getEl(sel) {
    if (!els.has(sel)) {
      const e = makeEl(sel.startsWith("#") ? sel.slice(1) : sel);
      e.parentElement = makeEl(e.id + ":parent");
      els.set(sel, e);
    }
    return els.get(sel);
  }
  const body = getEl("#body"); body.id = "body";
  const htmlEl = getEl("#html"); htmlEl.id = "html";
  const wdEl = getEl("#worker-drawer"); wdEl.hidden = false;
  const wdChat = getEl("#wd-chat");
  const wdThread = getEl("#wd-thread");
  wdChat.appendChild(wdThread);
  wdEl.appendChild(wdChat);
  const viewerEl = getEl("#viewer");
  viewerEl.classList.add("viewer", "chatbg");
  const detailThread = getEl("#thread");
  viewerEl.appendChild(detailThread);
  const detailLive = getEl("#live"); detailLive.hidden = true;
  const wdLive = getEl("#wd-live"); wdLive.hidden = true;

  class FakeES {
    constructor(url) {
      this.url = url;
      this.readyState = 1;
      this.listeners = new Map();
      openedES.push(this);
    }
    addEventListener(type, fn) { if (!this.listeners.has(type)) this.listeners.set(type, new Set()); this.listeners.get(type).add(fn); }
    removeEventListener(type, fn) { this.listeners.get(type)?.delete(fn); }
    emit(type, payload) {
      const ev = { data: typeof payload === "string" ? payload : JSON.stringify(payload) };
      for (const fn of [...(this.listeners.get(type) || [])]) fn(ev);
    }
    close() { this.readyState = 2; }
  }
  FakeES.CLOSED = 2;

  const noop = () => {};
  const ctx = {
    console,
    Date: Object.assign(function (...a) { return new Date(...a); }, { now: () => nowMs }),
    setTimeout: (fn, ms = 0) => { const id = timerSeq++; timers.set(id, { fn, due: nowMs + Math.max(0, Number(ms) || 0) }); return id; },
    clearTimeout: (id) => { timers.delete(id); },
    setInterval: (fn, ms = 0) => { const id = intervalSeq++; intervals.set(id, { fn, ms }); return id; },
    clearInterval: (id) => { intervals.delete(id); },
    requestAnimationFrame: (fn) => { const id = rafSeq++; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame: (id) => { rafQueue = rafQueue.filter((r) => r.id !== id); },
    queueMicrotask: (fn) => microtasks.push(fn),
    performance: { now: () => nowMs },
    innerWidth: width, innerHeight: height, devicePixelRatio: 2,
    visualViewport: { height, width, offsetTop: 0, scale: 1, addEventListener: noop, removeEventListener: noop },
    navigator: { userAgent: "Mozilla/5.0", platform: "MacIntel", language: "zh-CN", languages: ["zh-CN"], clipboard: { writeText: async () => {} } },
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", pathname: "/", search: "" },
    history: { state: {}, replaceState: noop, pushState: noop },
    localStorage: {
      getItem: (k) => (storeMap.has(k) ? storeMap.get(k) : null),
      setItem: (k, v) => { storeMap.set(k, String(v)); },
      removeItem: (k) => { storeMap.delete(k); },
    },
    sessionStorage: { getItem: () => null, setItem: noop, removeItem: noop },
    matchMedia: () => ({ matches: false, addEventListener: noop }),
    CSS: { escape: (s) => String(s), supports: () => true },
    URL, URLSearchParams,
    Event: class { constructor(t) { this.type = t; } },
    HTMLElement: { prototype: {} }, HTMLDialogElement: { prototype: {} },
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    EventSource: FakeES,
    getComputedStyle: () => ({ opacity: "1", marginTop: "0px", marginBottom: "0px", paddingLeft: "12px", paddingRight: "12px", getPropertyValue: () => "" }),
    fetch: async () => ({ ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({ ok: true }), text: async () => "{}" }),
    addEventListener: noop, removeEventListener: noop, dispatchEvent: noop,
    document: {
      documentElement: htmlEl,
      head: makeEl("head", "HEAD"),
      body,
      activeElement: null, hidden: false, visibilityState: "visible",
      querySelector: (sel) => (sel.includes(".in-active-thread") ? null : getEl(sel)),
      querySelectorAll: () => [],
      createElement: (tag) => makeEl("", String(tag || "DIV").toUpperCase()),
      addEventListener: noop, removeEventListener: noop,
    },
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;

  vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });

  // Instrument renderTurnBlock and drawThread inside the app IIFE to assert exact call counts.
  const instrumentedSrc = appSrc
    .replace(
      "  function renderTurnBlock(turn, msgs, el, renderOpts) {",
      "  const __rtbCalls = [];\n  const __drawCalls = [];\n  function renderTurnBlock(turn, msgs, el, renderOpts) {\n    __rtbCalls.push(turn?.id || '');"
    )
    .replace(
      "  function drawThread(msgs, el = $(\"#thread\"), empty = tx(\"detail.emptyThread\", \"还没有对话。发一条消息开始吧。\"), drawOpts = null) {",
      "  function drawThread(msgs, el = $(\"#thread\"), empty = tx(\"detail.emptyThread\", \"还没有对话。发一条消息开始吧。\"), drawOpts = null) {\n    __drawCalls.push({ id: el?.id || '', len: msgs?.length || 0 });"
    );
  const marker = "  boot();\n})();";
  assert.ok(instrumentedSrc.includes("const __rtbCalls = [];"), "renderTurnBlock instrumentation hook must match");
  assert.ok(instrumentedSrc.includes("__drawCalls.push("), "drawThread instrumentation hook must match");
  assert.ok(instrumentedSrc.includes(marker), "boot marker must match");

  const expose = [
    "  globalThis.__perf = {",
    "    drawThread, openChat, closeStream, resetChat, getThreadTurnNodes, prefs, store, threadCache,",
    "    getChatPatchRAF: () => chatPatchDrawRAF,",
    "    getRenderCalls: () => __rtbCalls.slice(),",
    "    resetRenderCalls: () => { __rtbCalls.length = 0; },",
    "    getDrawCalls: () => __drawCalls.slice(),",
    "    resetDrawCalls: () => { __drawCalls.length = 0; },",
    "    setView: (v, cur = null) => { view = v; current = cur; },",
    "    setState: (s) => { state = { ok: true, machines: [], agents: [], shells: [], ...s }; },",
    "    setSup: (s) => { sup = { router: { alive: true, status: 'idle' }, entries: [], workers: [], ...s }; },",
    "    setActiveWorker: (k, paneId = '') => { activeWorkerKey = k; wdPaneId = paneId; },",
    "  };",
    "})();",
  ].join("\n");
  vm.runInNewContext(instrumentedSrc.replace(marker, expose), ctx, { filename: "web/app.js" });

  const flushMicrotasks = () => { while (microtasks.length) microtasks.shift()(); };
  const flushRAF = (n = 1) => {
    for (let i = 0; i < n; i++) {
      nowMs += 16;
      const batch = rafQueue.splice(0);
      for (const r of batch) r.fn(nowMs);
      flushMicrotasks();
    }
  };
  const drainTimers = (maxSteps = 40) => {
    for (let step = 0; step < maxSteps && timers.size > 0; step++) {
      let nextId = null, nextItem = null;
      for (const [id, item] of timers.entries()) {
        if (!nextItem || item.due < nextItem.due) { nextId = id; nextItem = item; }
      }
      if (!nextItem) break;
      nowMs = Math.max(nowMs, nextItem.due);
      timers.delete(nextId);
      nextItem.fn();
      flushMicrotasks();
    }
  };

  return {
    T: ctx.__perf,
    ctx,
    getEl,
    openedES,
    intervals,
    getRAFCount: () => rafQueue.length,
    getRenderCalls: () => Array.from(ctx.__perf.getRenderCalls()),
    getDrawCalls: () => Array.from(ctx.__perf.getDrawCalls()),
    getTurnNodes: (el) => Array.from(ctx.__perf.getThreadTurnNodes(el)),
    flushRAF,
    drainTimers,
    nowMs: () => nowMs,
  };
}

// ─── 1. dataSigAll short-circuit & main-path incremental turn skip ───
{
  const H = createHarness();
  H.T.setView("collie");
  H.T.setActiveWorker("w:p1", "w1:p1");
  H.T.setState({ agents: [{ pane_id: "w1:p1", name: "wk-1", kind: "codex", status: "working", is_agent: true, cwd: "/tmp/proj" }] });
  H.T.setSup({ workers: [{ name: "wk-1", pane_id: "w1:p1", kind: "codex", status: "working", task: "Task 1", cwd: "/tmp/proj", ended: false }] });

  const wd = H.getEl("#wd-thread");
  const makeTurns = (n, lastReply) => {
    const out = [];
    for (let i = 0; i < n; i++) {
      out.push({ kind: "user", turn_id: "t-" + i, text: "Prompt " + i });
      out.push({ kind: "assistant", turn_id: "t-" + i, text: i === n - 1 ? lastReply : ("Reply " + i) });
    }
    return out;
  };

  // Initial render: 6 turns -> 6 renderTurnBlock calls.
  const msgs1 = makeTurns(6, "alpha");
  H.T.resetRenderCalls();
  H.T.drawThread(msgs1, wd, "empty", { noBirthPace: true });
  assert.equal(H.getRenderCalls().length, 6, "initial render must render all 6 turns");
  const initialNodes = H.getTurnNodes(wd);
  assert.equal(initialNodes.length, 6);

  // Identical redraw: hits dataSigAll short-circuit -> ZERO renderTurnBlock calls!
  H.T.resetRenderCalls();
  H.T.drawThread(msgs1, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), [], "identical redraw must short-circuit with 0 renderTurnBlock calls");
  assert.deepEqual(H.getTurnNodes(wd), initialNodes, "short-circuit preserves exact DOM nodes");

  // Streaming tool step update touching ONLY the last turn (t-5): must ONLY render t-5!
  const msgs2 = makeTurns(6, "alpha");
  msgs2.splice(msgs2.length - 1, 1,
    { kind: "tool", turn_id: "t-5", step_id: "st-5", name: "Bash", status: "running", started_at: H.nowMs() - 1000, input: "go test ./web/..." },
  );
  H.T.resetRenderCalls();
  H.T.drawThread(msgs2, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["t-5"], "streaming tool update on last turn must skip unchanged historical turns t-0..t-4");
  const afterNodes2 = H.getTurnNodes(wd);
  for (let i = 0; i < 5; i++) {
    assert.equal(afterNodes2[i], initialNodes[i], "historical turn t-" + i + " keeps exact DOM node");
  }
  assert.ok(afterNodes2[5].textContent.includes("go test ./web/..."));

  // Tool finishes and assistant reply streams via pacer, then settles: historical turns t-0..t-4 STILL skipped!
  const msgs2b = makeTurns(6, "alpha");
  H.T.resetRenderCalls();
  H.T.drawThread(msgs2b, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["t-5"], "switching t-5 from tool to reply only renders t-5");
  const msgs2Paced = makeTurns(6, "alpha stream chunk");
  H.T.resetRenderCalls();
  H.T.drawThread(msgs2Paced, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), [], "prefix streaming reply feeds stream pacer with 0 renderTurnBlock calls");
  // Settle while pacer had invalidated el._sig/el._dataSigAll -> must reconcile t-5 WITHOUT re-rendering t-0..t-4!
  H.T.setState({ agents: [{ pane_id: "w1:p1", name: "wk-1", kind: "codex", status: "idle", is_agent: true, cwd: "/tmp/proj" }] });
  H.T.setSup({ workers: [{ name: "wk-1", pane_id: "w1:p1", kind: "codex", status: "idle", task: "Task 1", cwd: "/tmp/proj", ended: false }] });
  H.T.resetRenderCalls();
  H.T.drawThread(msgs2Paced, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["t-5"], "post-pacer settle reconciles only t-5 while skipping t-0..t-4");
  assert.ok(H.getTurnNodes(wd)[5].textContent.includes("alpha stream chunk"));

  // Same-length content replacement on last turn must NOT falsely short-circuit!
  const msgsSameLen = makeTurns(6, "omega stream chunk");
  assert.equal("alpha stream chunk".length, "omega stream chunk".length);
  H.T.resetRenderCalls();
  H.T.drawThread(msgsSameLen, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["t-5"], "same-length content edit must not falsely short-circuit");
  assert.ok(H.getTurnNodes(wd)[5].textContent.includes("omega stream chunk"));

  // Appending a brand new turn t-6: only t-5 (isLastTurn flip) and t-6 (new) render!
  const msgs3 = msgsSameLen.concat([
    { kind: "user", turn_id: "t-6", text: "Prompt 6" },
    { kind: "assistant", turn_id: "t-6", text: "Reply 6" },
  ]);
  H.T.resetRenderCalls();
  H.T.drawThread(msgs3, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["t-5", "t-6"], "appending new turn must only render previous last turn and new turn");
}

// ─── 2. Chunked path (prevChunkState) incremental skip & backfill consistency ───
{
  const H = createHarness();
  H.T.setView("collie");
  H.T.setActiveWorker("w:chunk", "w2:p1");
  H.T.setState({ agents: [{ pane_id: "w2:p1", name: "wk-chunk", kind: "codex", status: "working", is_agent: true, cwd: "/tmp/c" }] });
  H.T.setSup({ workers: [{ name: "wk-chunk", pane_id: "w2:p1", kind: "codex", status: "working", task: "Chunk Task", cwd: "/tmp/c", ended: false }] });

  const wd = H.getEl("#wd-thread");
  const runStartedAt = H.nowMs() - 2000;
  const makeChunkMsgs = (lastText, running = true) => {
    const out = [];
    for (let i = 0; i < 12; i++) {
      out.push({ kind: "user", turn_id: "c-" + i, text: "Step " + i });
      if (i === 11 && running) {
        out.push({ kind: "tool", turn_id: "c-11", step_id: "run-11", name: "Bash", status: "running", started_at: runStartedAt, input: lastText });
      } else {
        out.push({ kind: "assistant", turn_id: "c-" + i, text: i === 11 ? lastText : ("Ans " + i) });
      }
    }
    return out;
  };

  // Initial progressive tail window of 4 turns (c-8..c-11), backfill deferred.
  H.T.resetRenderCalls();
  H.T.drawThread(makeChunkMsgs("go test ./a", true), wd, "empty", { tailGroups: 4, deferBackfill: true, noBirthPace: true });
  assert.equal(wd._chunking, true, "must enter chunking mode");
  assert.deepEqual(H.getRenderCalls(), ["c-8", "c-9", "c-10", "c-11"], "tail window renders only tail 4 turns");
  assert.equal(wd._hasRunningStep, true, "running step flag set on chunked mount");
  const chunkTickerId = wd._tlTicker;
  assert.ok(chunkTickerId > 0 && H.intervals.has(chunkTickerId), "1s live ticker active on chunked running step");

  // Update ONLY c-11 while chunking: must skip c-8, c-9, c-10!
  H.T.resetRenderCalls();
  H.T.drawThread(makeChunkMsgs("go test ./a ./b", true), wd, "empty", { tailGroups: 4, deferBackfill: true, noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["c-11"], "chunked incremental patch must only re-render dirty tail turn c-11");
  assert.equal(wd._hasRunningStep, true, "running step flag preserved after chunked patch");
  assert.ok(wd._tlTicker > 0 && H.intervals.has(wd._tlTicker), "live ticker preserved after chunked patch");

  // Identical chunked redraw: 0 renderTurnBlock calls AND live ticker STILL alive!
  H.T.resetRenderCalls();
  H.T.drawThread(makeChunkMsgs("go test ./a ./b", true), wd, "empty", { tailGroups: 4, deferBackfill: true, noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), [], "identical chunked redraw must skip all mounted tail turns");
  assert.equal(wd._hasRunningStep, true, "cached per-turn running flag keeps _hasRunningStep true");
  assert.ok(wd._tlTicker > 0 && H.intervals.has(wd._tlTicker), "cached per-turn timed flag keeps live ticker alive");

  // Finish backfill and verify full-thread short-circuit works seamlessly afterwards.
  wd._startBackfill();
  H.drainTimers(50);
  assert.equal(wd._chunking, false, "backfill completes cleanly");
  assert.equal(H.getTurnNodes(wd).length, 12, "all 12 turns mounted after backfill");
  H.T.resetRenderCalls();
  H.T.drawThread(makeChunkMsgs("go test ./a ./b", true), wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), [], "post-backfill identical redraw hits dataSigAll short-circuit with 0 renders");
  assert.equal(wd._hasRunningStep, true, "post-backfill short-circuit preserves _hasRunningStep");
  const activeTickerId = wd._tlTicker;
  assert.ok(activeTickerId > 0 && H.intervals.has(activeTickerId), "post-backfill short-circuit preserves live ticker");

  // Running tool finishes -> ticker stops cleanly.
  H.T.resetRenderCalls();
  H.T.drawThread(makeChunkMsgs("Done running tests", false), wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["c-11"], "completing running step only re-renders c-11");
  assert.equal(wd._hasRunningStep, false, "running step clears once done");
  assert.equal(wd._tlTicker, 0, "live ticker stops once no running timed steps remain");
  assert.equal(H.intervals.has(activeTickerId), false, "live ticker interval cleared cleanly");
}

// ─── 3. Expand/collapse states & context changes NEVER falsely short-circuit ───
{
  const H = createHarness();
  H.T.setView("collie");
  H.T.setActiveWorker("w:exp", "w3:p1");
  H.T.setState({ agents: [{ pane_id: "w3:p1", name: "wk-exp", kind: "codex", status: "idle", is_agent: true, cwd: "/tmp/ws" }] });
  H.T.setSup({ workers: [{ name: "wk-exp", pane_id: "w3:p1", kind: "codex", status: "idle", task: "Initial brief body", cwd: "/tmp/ws", ended: false }] });

  const wd = H.getEl("#wd-thread");
  const msgs = [
    { kind: "user", turn_id: "e-0", text: "Initial brief body" },
    { kind: "assistant", turn_id: "e-0", text: "Ack" },
    { kind: "user", turn_id: "e-1", text: "Inspect files" },
    { kind: "tool", turn_id: "e-1", step_id: "r-1", name: "read_file", status: "done", input: "/tmp/ws/a.js", output: "ok-a" },
    { kind: "tool", turn_id: "e-1", step_id: "r-2", name: "read_file", status: "done", input: "/tmp/ws/b.js", output: "ok-b" },
    { kind: "tool", turn_id: "e-1", step_id: "s-1", name: "Bash", status: "done", input: "go test", output: "PASS" },
    { kind: "compaction", turn_id: "e-1", text: "Compacted summary" },
    { kind: "assistant", turn_id: "e-1", text: "Inspected." },
    { kind: "user", turn_id: "e-2", text: "Another turn" },
    { kind: "tool", turn_id: "e-2", step_id: "s-2", name: "Bash", status: "done", input: "echo hi", output: "hi" },
    { kind: "assistant", turn_id: "e-2", text: "Done." },
  ];

  H.T.resetRenderCalls();
  H.T.drawThread(msgs, wd, "empty", { noBirthPace: true });
  assert.equal(H.getRenderCalls().length, 3);
  const cap1Before = H.getTurnNodes(wd)[1].querySelector('.tl-capsule[data-capsule="e-1"]');
  assert.ok(cap1Before && !cap1Before.classList.contains("is-expanded"), "done capsule e-1 starts collapsed when fold is enabled");

  // 3a. Capsule expand (tlState.openTurnIds) must NOT short-circuit and must ONLY re-render e-1!
  wd._tlState.openTurnIds.add("e-1");
  H.T.resetRenderCalls();
  H.T.drawThread(msgs, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["e-1"], "expanding capsule e-1 must re-render ONLY e-1 (no false short-circuit)");
  const cap1After = H.getTurnNodes(wd)[1].querySelector('.tl-capsule[data-capsule="e-1"]');
  assert.ok(cap1After.classList.contains("is-expanded"), "capsule e-1 DOM updates to expanded");

  // Redraw again without changes -> 0 calls.
  H.T.resetRenderCalls();
  H.T.drawThread(msgs, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), [], "steady expanded state short-circuits");

  // 3b. Step <details> expand (tlState.openStepIds) must NOT short-circuit and must ONLY re-render e-1!
  wd._tlState.openStepIds.add("s-1");
  H.T.resetRenderCalls();
  H.T.drawThread(msgs, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["e-1"], "expanding step s-1 must re-render ONLY e-1");
  const detS1 = H.getTurnNodes(wd)[1].querySelector('details[data-det-step="s-1"]');
  assert.ok(detS1 && detS1.open, "step detail s-1 DOM opens in place");

  // 3c. Read-group expand (tlState.openGroupIds) must NOT short-circuit and must ONLY re-render e-1!
  wd._tlState.openGroupIds.add("grp:r-1:2");
  H.T.resetRenderCalls();
  H.T.drawThread(msgs, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["e-1"], "expanding read-group in e-1 must re-render ONLY e-1");
  const grpEl = H.getTurnNodes(wd)[1].querySelector('.tl-step[data-group-id="grp:r-1:2"]');
  assert.ok(grpEl && grpEl.classList.contains("is-group-open"), "read-group DOM updates to is-group-open");

  // 3d. Compaction separator expand (_openCompactKeys) must NOT short-circuit and must ONLY re-render e-1!
  if (!wd._openCompactKeys) wd._openCompactKeys = new Set();
  wd._openCompactKeys.add("e-1:cmp:0");
  H.T.resetRenderCalls();
  H.T.drawThread(msgs, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["e-1"], "opening compaction separator in e-1 must re-render ONLY e-1");

  // 3e. Initial task brief manual state (_taskBriefManualState) must NOT short-circuit and must ONLY re-render e-0!
  wd._taskBriefManualState = "expanded";
  H.T.resetRenderCalls();
  H.T.drawThread(msgs, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["e-0"], "expanding initial task brief must re-render ONLY e-0");
  const briefNode = H.getTurnNodes(wd)[0].querySelector('.msg.user.is-task-fold[data-initial-task="1"]');
  assert.ok(briefNode && briefNode.classList.contains("is-expanded"), "initial task brief DOM updates to expanded");

  // 3f. Global fold preference toggle (prefs.fold) must NOT short-circuit!
  H.T.store.set("fold", false);
  H.T.resetRenderCalls();
  H.T.drawThread(msgs, wd, "empty", { noBirthPace: true });
  assert.equal(H.getRenderCalls().length, 3, "toggling prefs.fold() must invalidate all turns without false short-circuit");
  const cap2After = H.getTurnNodes(wd)[2].querySelector('.tl-capsule[data-capsule="e-2"]');
  assert.ok(cap2After && cap2After.classList.contains("is-expanded"), "capsule e-2 expands when fold preference is disabled");

  // 3g. Context cwd change must NOT short-circuit!
  H.T.setState({ agents: [{ pane_id: "w3:p1", name: "wk-exp", kind: "codex", status: "idle", is_agent: true, cwd: "/other/dir" }] });
  H.T.setSup({ workers: [{ name: "wk-exp", pane_id: "w3:p1", kind: "codex", status: "idle", task: "Initial brief body", cwd: "/other/dir", ended: false }] });
  H.T.resetRenderCalls();
  H.T.drawThread(msgs, wd, "empty", { noBirthPace: true });
  assert.equal(H.getRenderCalls().length, 3, "changing worker cwd must not falsely short-circuit");

  // 3h. wrap_up ask closed by later user turn must re-render the ask turn!
  const wrapMsgs1 = [
    { kind: "user", turn_id: "w-0", text: "Wrap up?" },
    { kind: "ask", turn_id: "w-0", name: "wrap_up", text: "Proceed?", options: ["Yes", "No"] },
  ];
  H.T.drawThread(wrapMsgs1, wd, "empty", { noBirthPace: true });
  assert.ok(H.getTurnNodes(wd)[0].querySelector(".ask-card.open"), "wrap_up ask starts open");
  const wrapMsgs2 = wrapMsgs1.concat([
    { kind: "user", turn_id: "w-1", text: "Yes" },
    { kind: "assistant", turn_id: "w-1", text: "Continuing" },
  ]);
  H.T.resetRenderCalls();
  H.T.drawThread(wrapMsgs2, wd, "empty", { noBirthPace: true });
  assert.deepEqual(H.getRenderCalls(), ["w-0", "w-1"], "new user turn closes prior wrap_up ask and re-renders both");
  assert.equal(H.getTurnNodes(wd)[0].querySelector(".ask-card.open"), null, "wrap_up ask is no longer open after user reply");
}

// ─── 4. Fullscreen openChat SSE rAF coalescing & cancel on close / session switch ───
{
  const H = createHarness();
  H.T.setView("pane", "p1");
  H.T.setState({
    agents: [
      { pane_id: "p1", name: "wk-fs-1", kind: "codex", status: "working", is_agent: true, cwd: "/tmp/p1" },
      { pane_id: "p2", name: "wk-fs-2", kind: "codex", status: "working", is_agent: true, cwd: "/tmp/p2" },
    ],
  });

  const th = H.getEl("#thread");
  H.T.openChat("p1");
  const es1 = H.openedES[H.openedES.length - 1];
  H.T.resetDrawCalls();
  H.T.resetRenderCalls();

  // Burst of 4 rapid SSE patches in one frame must coalesce into ONE rAF + ONE drawThread!
  es1.emit("patch", {
    base: 0, from: 0,
    msgs: [
      { kind: "user", turn_id: "fs-1", text: "Stream test" },
      { kind: "assistant", turn_id: "fs-1", text: "A" },
    ],
  });
  es1.emit("patch", { base: 0, pos: 1, append_text: "B" });
  es1.emit("patch", { base: 0, pos: 1, append_text: "C" });
  es1.emit("patch", { base: 0, pos: 1, append_text: "D" });

  assert.equal(H.getDrawCalls().length, 0, "openChat patch events must wait for rAF instead of drawing synchronously");
  assert.equal(H.getRAFCount(), 1, "multiple rapid patches must coalesce into a single rAF");

  H.flushRAF(1);
  assert.equal(H.getDrawCalls().length, 1, "flushing 1 rAF executes exactly one coalesced drawThread");
  assert.ok(th.textContent.includes("ABCD"), "coalesced draw renders all 4 accumulated patch deltas");

  // Legacy 'messages' SSE also coalesces into one rAF with latest payload.
  H.T.resetDrawCalls();
  const rafBeforeMsgs = H.getRAFCount();
  es1.emit("messages", [
    { kind: "user", turn_id: "fs-1", text: "Stream test" },
    { kind: "assistant", turn_id: "fs-1", text: "OLD_MSG" },
  ]);
  const msgRafId = H.T.getChatPatchRAF();
  es1.emit("messages", [
    { kind: "user", turn_id: "fs-1", text: "Stream test" },
    { kind: "assistant", turn_id: "fs-1", text: "LATEST_MSG" },
  ]);
  assert.equal(H.getDrawCalls().length, 0, "openChat messages events must coalesce via rAF");
  assert.equal(H.getRAFCount() - rafBeforeMsgs, 1, "rapid messages events share a single rAF");
  assert.equal(H.T.getChatPatchRAF(), msgRafId, "second messages event reuses pending chatPatchDrawRAF");
  H.flushRAF(1);
  assert.equal(H.getDrawCalls().length, 1, "flushing rAF draws once for coalesced messages");
  assert.equal(H.T.getChatPatchRAF(), 0, "chatPatchDrawRAF clears after flush");
  assert.ok(th.textContent.includes("LATEST_MSG") && !th.textContent.includes("OLD_MSG"), "latest coalesced messages payload wins");

  // Non-working live event flushes pending patch immediately so state stays ordered.
  H.T.resetDrawCalls();
  es1.emit("patch", {
    base: 0, from: 0,
    msgs: [
      { kind: "user", turn_id: "fs-1", text: "Stream test" },
      { kind: "assistant", turn_id: "fs-1", text: "BEFORE_WAIT" },
    ],
  });
  assert.equal(H.getDrawCalls().length, 0);
  assert.ok(H.T.getChatPatchRAF() > 0, "patch queues chatPatchDrawRAF");
  es1.emit("live", { status: "waiting" });
  assert.equal(H.getDrawCalls().length, 1, "non-working live event must flush pending patch immediately");
  assert.equal(H.T.getChatPatchRAF(), 0, "flushing on non-working live cancels pending chatPatchDrawRAF");
  assert.ok(th.textContent.includes("BEFORE_WAIT"));

  // Cancel pending rAF on closeStream() -> must NOT draw after close!
  H.T.resetDrawCalls();
  const rafBeforeClose = H.getRAFCount();
  es1.emit("patch", {
    base: 0, from: 0,
    msgs: [
      { kind: "user", turn_id: "fs-1", text: "Stream test" },
      { kind: "assistant", turn_id: "fs-1", text: "SHOULD_NOT_PAINT_AFTER_CLOSE" },
    ],
  });
  assert.equal(H.getRAFCount() - rafBeforeClose, 1, "patch queued before closeStream");
  assert.ok(H.T.getChatPatchRAF() > 0);
  H.T.closeStream();
  assert.equal(H.T.getChatPatchRAF(), 0, "closeStream must clear chatPatchDrawRAF");
  assert.equal(H.getRAFCount(), rafBeforeClose, "closeStream must cancel pending chat patch rAF");
  H.flushRAF(2);
  assert.equal(H.getDrawCalls().length, 0, "no draw occurs after closeStream");
  assert.ok(!th.textContent.includes("SHOULD_NOT_PAINT_AFTER_CLOSE"), "closed session patch never paints");

  // Cancel pending rAF on direct session switch p1 -> p2 -> zero cross-session contamination!
  H.T.openChat("p1");
  const es1b = H.openedES[H.openedES.length - 1];
  H.T.resetDrawCalls();
  const rafBeforeSwitch = H.getRAFCount();
  es1b.emit("patch", {
    base: 0, from: 0,
    msgs: [
      { kind: "user", turn_id: "fs-1b", text: "Old session" },
      { kind: "assistant", turn_id: "fs-1b", text: "SESSION_P1_LEAK" },
    ],
  });
  assert.equal(H.getRAFCount() - rafBeforeSwitch, 1, "p1 patch queued before switch");
  assert.ok(H.T.getChatPatchRAF() > 0);
  H.T.setView("pane", "p2");
  H.T.resetChat();
  H.T.openChat("p2");
  const es2 = H.openedES[H.openedES.length - 1];
  assert.equal(H.T.getChatPatchRAF(), 0, "switching to p2 clears p1 chatPatchDrawRAF");
  assert.equal(H.getRAFCount(), rafBeforeSwitch, "switching to p2 cancels p1 pending rAF");
  H.flushRAF(2);
  assert.ok(!th.textContent.includes("SESSION_P1_LEAK"), "p1 pending patch must never bleed into p2");

  // Verify p2 streams cleanly and flushes final patch on gone.
  es2.emit("patch", {
    base: 0, from: 0,
    msgs: [
      { kind: "user", turn_id: "fs-2", text: "New session" },
      { kind: "assistant", turn_id: "fs-2", text: "SESSION_P2_FINAL" },
    ],
  });
  assert.ok(H.T.getChatPatchRAF() > 0, "p2 patch coalesced in rAF");
  es2.emit("gone", {});
  assert.ok(th.textContent.includes("SESSION_P2_FINAL"), "gone event flushes pending p2 patch before closing stream");
  assert.equal(H.T.getChatPatchRAF(), 0, "gone clears pending rAF cleanly");
}

console.log("ALL_DRAW_THREAD_PERF_AND_RAF_TESTS_OK");
`

	out, err := runNodeScript(t, ".", script, appJSPath)
	if err != nil {
		t.Fatalf("drawThread perf & openChat rAF regression test failed: %v\n%s", err, string(out))
	}
	t.Log(string(out))
}
