package collie

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebTermUXIssue10JS(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	root := filepath.Join("..", "..")
	jsTest := `
const fs = require("fs");
const path = require("path");
const vm = require("vm");
const assert = require("assert/strict");

const appSrc = require(path.resolve(process.argv[1], "scripts/web-bundle.cjs")).readWebAppJS(process.argv[1]);

class DomNode {
  constructor(tag = "DIV", id = "") {
    this.nodeType = 1;
    this.tagName = String(tag).toUpperCase();
    this.id = id;
    this.childNodes = [];
    Object.defineProperties(this, {
      parentNode: { value: null, writable: true, configurable: true, enumerable: false },
      _collieNodes: { value: null, writable: true, configurable: true, enumerable: false },
    });
    this[Symbol.for("nodejs.util.inspect.custom")] = () => "<DomNode " + (this.tagName || "") + "#" + (this.id || "") + ">";
    this._attrs = new Map();
    this._listeners = new Map();
    this._classes = new Set();
    this.dataset = {};
    this.hidden = false;
    this.value = "";
    this.textContent = "";
    this.innerHTML = "";
    this.clientWidth = 960;
    this.clientHeight = 640;
    this.scrollTop = 0;
    this.scrollLeft = 0;
    this.scrollHeight = 640;
    this.scrollWidth = 960;
    this.style = {
      _map: new Map(),
      cssText: "",
      setProperty(k, v) { this._map.set(k, String(v)); },
      getPropertyValue(k) { return this._map.get(k) || ""; },
      removeProperty(k) { this._map.delete(k); },
    };
    const self = this;
    this.classList = {
      add(...cs) { cs.forEach((c) => self._classes.add(c)); },
      remove(...cs) { cs.forEach((c) => self._classes.delete(c)); },
      toggle(c, f) {
        if (f === undefined) { if (self._classes.has(c)) { self._classes.delete(c); return false; } self._classes.add(c); return true; }
        if (f) self._classes.add(c); else self._classes.delete(c);
        return !!f;
      },
      contains(c) { return self._classes.has(c); },
    };
  }
  get children() { return this.childNodes; }
  get firstElementChild() { return this.childNodes[0] || null; }
  get parentElement() { return this.parentNode; }
  appendChild(c) { c.parentNode = this; this.childNodes.push(c); return c; }
  append(...cs) { cs.forEach((c) => { if (c && typeof c === "object") this.appendChild(c); }); }
  remove() {
    if (!this.parentNode) return;
    const i = this.parentNode.childNodes.indexOf(this);
    if (i >= 0) this.parentNode.childNodes.splice(i, 1);
    this.parentNode = null;
  }
  setAttribute(k, v) { this._attrs.set(k, String(v)); if (k === "id") this.id = String(v); }
  getAttribute(k) { return this._attrs.has(k) ? this._attrs.get(k) : null; }
  hasAttribute(k) { return this._attrs.has(k); }
  removeAttribute(k) { this._attrs.delete(k); }
  addEventListener(type, fn) {
    if (!this._listeners.has(type)) this._listeners.set(type, []);
    this._listeners.get(type).push(fn);
  }
  removeEventListener(type, fn) {
    const arr = this._listeners.get(type);
    if (!arr) return;
    const i = arr.indexOf(fn);
    if (i >= 0) arr.splice(i, 1);
  }
  dispatch(type, ev = {}) {
    const e = { type, target: this, currentTarget: this, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this._stopped = true; }, ...ev };
    for (const fn of (this._listeners.get(type) || [])) fn(e);
    return e;
  }
  querySelector(sel) {
    if (sel === ".xterm-viewport") return this._vp || null;
    if (!this._qs) this._qs = {};
    if (!this._qs[sel]) this._qs[sel] = new DomNode(sel.includes("input") ? "INPUT" : "DIV");
    return this._qs[sel];
  }
  querySelectorAll() { return []; }
  closest(sel) {
    if (sel === ".xterm" && this._classes.has("xterm")) return this;
    return this.parentNode ? this.parentNode.closest?.(sel) || null : null;
  }
  focus() { doc.activeElement = this; }
  blur() { if (doc.activeElement === this) doc.activeElement = null; }
  select() { this._selected = true; }
  setSelectionRange() {}
  getBoundingClientRect() { return { top: 0, left: 0, bottom: this.clientHeight, right: this.clientWidth, width: this.clientWidth, height: this.clientHeight }; }
}

const els = new Map();
function getEl(sel) {
  const key = sel.startsWith("#") ? sel.slice(1) : sel;
  if (!els.has(key)) {
    const tag = key.includes("input") ? "TEXTAREA" : "DIV";
    els.set(key, new DomNode(tag, key));
  }
  return els.get(key);
}
getEl("#v-collie").appendChild(getEl("#super-thread"));
getEl("#viewer").appendChild(getEl("#screen"));
getEl("#worker-drawer").appendChild(getEl("#wd-screen"));

const body = new DomNode("BODY");
const head = new DomNode("HEAD");
const docEl = new DomNode("HTML");
const docListeners = new Map();
const winListeners = new Map();
let execCopiedText = "";
let execCopyEnabled = true;

const doc = {
  documentElement: docEl,
  head,
  body,
  activeElement: null,
  visibilityState: "visible",
  hidden: false,
  title: "Collie",
  createElement: (tag) => new DomNode(tag),
  createTextNode: (t) => ({ nodeType: 3, textContent: String(t ?? "") }),
  createDocumentFragment: () => new DomNode("#fragment"),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener: (type, fn) => {
    if (!docListeners.has(type)) docListeners.set(type, []);
    docListeners.get(type).push(fn);
  },
  removeEventListener: () => {},
  execCommand: (cmd) => {
    if (cmd !== "copy" || !execCopyEnabled) return false;
    const ta = body.childNodes.find((n) => n.tagName === "TEXTAREA");
    if (!ta) return false;
    execCopiedText = ta.value;
    return true;
  },
  dispatchDoc(type, ev = {}) {
    const e = { type, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this._stopped = true; }, ...ev };
    for (const fn of (docListeners.get(type) || [])) fn(e);
    return e;
  },
};

function makeBufferLine(text, cols = 120) {
  const cells = [];
  for (const ch of text) {
    const cp = ch.codePointAt(0);
    const wide = cp >= 0x1100 && (
      (cp >= 0x2e80 && cp <= 0xa4cf) ||
      (cp >= 0xac00 && cp <= 0xd7a3) ||
      (cp >= 0xff00 && cp <= 0xff60) ||
      (cp >= 0x1f300 && cp <= 0x1faff)
    );
    cells.push({ getChars: () => ch, getWidth: () => (wide ? 2 : 1) });
    if (wide) cells.push({ getChars: () => "", getWidth: () => 0 });
  }
  while (cells.length < cols) cells.push({ getChars: () => "", getWidth: () => 1 });
  return {
    length: cells.length,
    getCell: (i) => cells[i] || null,
    translateToString: () => text,
  };
}

const createdTerms = [];
class MockTerminal {
  constructor(opts) {
    this.opts = opts;
    this.options = { ...opts };
    this.cols = opts.cols;
    this.rows = opts.rows;
    this.scrollback = opts.scrollback || 0;
    this.writes = [];
    this.resets = 0;
    this._selectionText = "";
    this._keyHandler = null;
    this._linkProviders = [];
    this._onSelCbs = [];
    this._onDataCbs = [];
    this._lines = [];
    this.textarea = new DomNode("TEXTAREA");
    this.buffer = {
      active: {
        baseY: 0,
        viewportY: 0,
        getLine: (idx) => this._lines[idx] || null,
      },
    };
    this._core = {
      _renderService: { dimensions: { css: { cell: { height: 18 } } } },
      _charSizeService: { measure() {} },
    };
    createdTerms.push(this);
  }
  attachCustomWheelEventHandler(fn) { this._wheelHandler = fn; }
  attachCustomKeyEventHandler(fn) { this._keyHandler = fn; }
  registerLinkProvider(p) { this._linkProviders.push(p); return { dispose() {} }; }
  open(el) {
    const vp = new DomNode("DIV");
    el._vp = vp;
    el.appendChild(vp);
  }
  onData(cb) { this._onDataCbs.push(cb); }
  onScroll() {}
  onSelectionChange(cb) { this._onSelCbs.push(cb); }
  hasSelection() { return this._selectionText.length > 0; }
  getSelection() { return this._selectionText; }
  setSelectionText(txt) {
    this._selectionText = String(txt || "");
    for (const cb of this._onSelCbs) cb();
  }
  setBufferLines(arr) {
    this._lines = arr.map((s) => makeBufferLine(s, this.cols));
  }
  reset() { this.resets++; this.buffer.active.baseY = 0; this.buffer.active.viewportY = 0; }
  resize(c, r) { this.cols = c; this.rows = r; }
  write(out, cb) { this.writes.push(out); if (cb) cb(); }
  scrollToBottom() { this.buffer.active.viewportY = this.buffer.active.baseY; }
  scrollToLine(l) { this.buffer.active.viewportY = l; }
  focus() { this.textarea.focus(); }
  blur() { this.textarea.blur(); }
}

let reducedMotion = false;
const rmListeners = [];
let clipboardWritten = "";
let clipboardShouldFail = false;
const openedWins = [];
let openReturnsNull = false;

const storage = new Map();
const ctx = vm.createContext({
  console, setTimeout, clearTimeout, setInterval: () => 0, clearInterval() {}, queueMicrotask,
  URL, URLSearchParams, Blob, Uint8Array, TextEncoder, atob, AbortController, Event,
  Map, Set, Date, Math, JSON, RegExp, Array, Object, Promise, Error, Number, String, Boolean,
  Element: DomNode,
  HTMLDialogElement: { prototype: {} },
  MutationObserver: class { observe() {} disconnect() {} },
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  Terminal: MockTerminal,
  isSecureContext: true,
  innerWidth: 1440,
  innerHeight: 900,
  performance: { now: () => Date.now() },
  requestAnimationFrame: (fn) => { fn(); return 1; },
  cancelAnimationFrame: () => {},
  getComputedStyle: () => ({
    paddingTop: "14px", paddingBottom: "14px", paddingLeft: "16px", paddingRight: "16px",
    getPropertyValue: (k) => (k === "--mono" ? "monospace" : k === "--term-fg" ? "#1b1b1b" : k === "--term-bg" ? "#fbfbfa" : ""),
  }),
  crypto: { randomUUID: () => "u1" },
  navigator: {
    userAgent: "Linux Chrome",
    platform: "Linux",
    standalone: false,
    clipboard: {
      writeText: async (txt) => {
        if (clipboardShouldFail) throw new Error("NotAllowedError");
        clipboardWritten = txt;
      },
    },
  },
  location: { href: "http://127.0.0.1:7788/#/collie", origin: "http://127.0.0.1:7788", pathname: "/", search: "", hash: "#/collie", hostname: "127.0.0.1" },
  history: { state: {}, replaceState() {}, pushState() {}, back() {} },
  localStorage: {
    getItem: (k) => (storage.has(k) ? storage.get(k) : null),
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k),
  },
  document: doc,
  EventSource: class { addEventListener() {} close() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  matchMedia: (q) => {
    if (q.includes("prefers-reduced-motion: reduce")) {
      return {
        get matches() { return reducedMotion; },
        addEventListener(type, fn) { if (type === "change") rmListeners.push(fn); },
      };
    }
    return { matches: false, addEventListener() {} };
  },
  addEventListener(type, fn) {
    if (!winListeners.has(type)) winListeners.set(type, []);
    winListeners.get(type).push(fn);
  },
  removeEventListener() {},
  dispatchEvent() {},
  dispatchWin(type, ev = {}) {
    for (const fn of (winListeners.get(type) || [])) fn({ type, ...ev });
  },
  focus() {},
  getSelection: () => ({ toString: () => "" }),
  open(url, target, features) {
    const win = openReturnsNull ? null : { url, target, features, opener: "self", focused: false, focus() { this.focused = true; } };
    openedWins.push({ url, target, features, win });
    return win;
  },
  fetch: async (url) => {
    const u = String(url);
    const ok = (d) => ({ ok: true, status: 200, headers: { get: () => null }, json: async () => d, text: async () => JSON.stringify(d) });
    if (u === "/api/session") return ok({ ok: true });
    if (u === "/api/super") return ok({ router: { status: "idle", alive: true }, entries: [], workers: [], pending: [], pinned: [] });
    if (u === "/api/state") return ok({ ok: true, agents: [], shells: [{ pane_id: "pane-wd-1", title: "shell" }], machines: [{ id: "", name: "hub", local: true, online: true }] });
    if (u === "/api/hubs") return ok({ hubs: [] });
    if (u === "/api/external") return ok({ external: [] });
    if (u === "/api/history") return ok({ history: [] });
    if (u === "/api/super/settings") return ok({ settings: { worker_kind: "claude" } });
    if (u.startsWith("/api/models")) return ok({ models: [], efforts: [] });
    return ok({});
  },
});
ctx.window = ctx;
ctx.globalThis = ctx;

const hook = [
  "  window.__T = {",
  "    setView: (v) => { view = v; },",
  "    setMode: (m) => { mode = m; },",
  "    setWdActive: (k, m) => { activeWorkerKey = k; wdPaneId = k ? 'pane-wd-1' : ''; wdMode = m; },",
  "    ensureTerm: () => ensureTerm(),",
  "    ensureWdTerm: (c, r) => ensureWdTerm(c, r),",
  "    drawScreen: (f, r) => drawScreen(f, r),",
  "    drawWdScreen: (f, r) => drawWdScreen(f, r),",
  "    computeScreenDelta: (...a) => computeScreenDelta(...a),",
  "    trimTermUrlTail: (u) => trimTermUrlTail(u),",
  "    openSafeExternalUrl: (u) => openSafeExternalUrl(u),",
  "    termTheme: () => termTheme(),",
  "  };",
].join("\n");
const marker = "  boot();\n})();";
assert.ok(appSrc.includes(marker), "boot marker present");
vm.runInContext(appSrc.replace(marker, hook + "\n" + marker), ctx);

(async () => {
  await new Promise((r) => setTimeout(r, 20));
  const T = ctx.__T;
  ctx.localStorage.setItem("collie.devMode", "true");
  T.setView("pane");
  T.setMode("screen");

  // ── 1) Cursor blink, theme contrast, and \x1b[?25h restoration ──
  T.ensureTerm();
  T.ensureWdTerm(120, 32);
  assert.equal(createdTerms.length, 2, "both main #screen and drawer #wd-screen terminals created");
  const [mainTerm, wdTerm] = createdTerms;
  assert.equal(mainTerm.options.cursorBlink, true, "main term enables cursorBlink by default");
  assert.equal(wdTerm.options.cursorBlink, true, "drawer term enables cursorBlink by default");
  assert.equal(T.termTheme().cursor, "#1b1b1b");
  assert.equal(T.termTheme().cursorAccent, "#fbfbfa");

  // prefers-reduced-motion dynamically toggles cursorBlink
  reducedMotion = true;
  rmListeners.forEach((fn) => fn());
  assert.equal(mainTerm.options.cursorBlink, false, "main term respects prefers-reduced-motion: reduce");
  assert.equal(wdTerm.options.cursorBlink, false, "drawer term respects prefers-reduced-motion: reduce");
  reducedMotion = false;
  rmListeners.forEach((fn) => fn());
  assert.equal(mainTerm.options.cursorBlink, true, "main term restores cursorBlink when reduced motion off");
  assert.equal(wdTerm.options.cursorBlink, true, "drawer term restores cursorBlink when reduced motion off");

  // Frame 1 (full): hides during paint (\x1b[?25l) and restores visibility (\x1b[?25h)
  const sample3 = "第一行示例文本\n第二行示例文本\nhttps://example.com";
  T.drawScreen({ text: sample3, cols: 120, rows: 40 });
  const wFull = mainTerm.writes[mainTerm.writes.length - 1];
  assert.ok(wFull.startsWith("\x1b[?25l\x1b[?7l"), "full frame hides cursor at frame start");
  assert.ok(wFull.endsWith("\x1b[?25h"), "full frame restores cursor visibility with \\x1b[?25h");

  // Drawer frame 1 (full): also restores cursor visibility
  T.setWdActive("worker-1", "screen");
  T.drawWdScreen({ text: sample3, cols: 120, rows: 32 });
  const wdFull = wdTerm.writes[wdTerm.writes.length - 1];
  assert.ok(wdFull.startsWith("\x1b[?25l\x1b[?7l") && wdFull.endsWith("\x1b[?25h"), "drawer full frame restores cursor visibility");

  // Patch frame where an earlier line changes while bottom CJK line stays unchanged:
  // places cursor at bottom line's exact display width + 1 (7 CJK chars = 14 cols -> col 15) + \x1b[?25h
  const dPatchCjk = T.computeScreenDelta(
    ["line A", "第一行示例文本"],
    ["line A updated", "第一行示例文本"],
    20,
    120
  );
  assert.equal(dPatchCjk.kind, "patch");
  assert.ok(dPatchCjk.out.endsWith("\x1b[2;15H\x1b[?25h"), "patch positions cursor after wide CJK bottom line (col 15), got: " + JSON.stringify(dPatchCjk.out));

  // Patch frame where the bottom line itself changes: does not yank cursor back to col 1
  const dPatchBottom = T.computeScreenDelta(
    ["line A", "$ "],
    ["line A", "$ echo hi"],
    20,
    120
  );
  assert.ok(dPatchBottom.out.endsWith("\x1b[?25h"), "bottom line update restores cursor visibility");
  assert.ok(!dPatchBottom.out.includes(";1H\x1b[?25h"), "bottom line update keeps cursor at typed text end, not col 1");

  // Append frame: ends with \x1b[?25h
  const dAppend = T.computeScreenDelta(["line 1", "line 2"], ["line 1", "line 2", "line 3"], 20, 120);
  assert.equal(dAppend.kind, "append");
  assert.ok(dAppend.out.endsWith("\x1b[?25h"), "append frame restores cursor visibility");

  // Explicit backend cursor support + off-bottom re-anchor safety
  const dExplicit = T.computeScreenDelta(["a", "b", "c"], ["a", "b", "c"], 20, 120, { row: 2, col: 4, visible: true });
  assert.ok(dExplicit.out.endsWith("\x1b[2;4H\x1b[?25h"), "explicit cursor coordinate respected");
  assert.equal(dExplicit.cursorOffBottom, true);
  const dAfterOffBottom = T.computeScreenDelta(["a", "b", "c"], ["a", "b", "c", "d"], 20, 120, null, true);
  assert.ok(dAfterOffBottom.out.includes("\x1b[3;1H") && dAfterOffBottom.out.endsWith("\x1b[?25h"), "append re-anchors to previous bottom line after off-bottom cursor");

  const dHiddenCur = T.computeScreenDelta(null, ["a", "b"], 20, 120, { visible: false });
  assert.ok(!dHiddenCur.out.includes("\x1b[?25h"), "explicit cursor.visible=false keeps cursor hidden");

  // ── 2) Multi-line selection copy & refresh stability on BOTH terminals ──
  const multiLine = "第一行示例文本\n第二行示例文本";
  for (const [label, tObj] of [["main #screen", mainTerm], ["drawer #wd-screen", wdTerm]]) {
    assert.equal(typeof tObj._keyHandler, "function", label + " attaches custom key event handler");

    // Without selection: Ctrl+C passes through to xterm (returns true -> SIGINT)
    tObj.setSelectionText("");
    const evSigint = { type: "keydown", key: "c", ctrlKey: true, shiftKey: false, metaKey: false, altKey: false, preventDefault() { this.dp = true; }, stopPropagation() {} };
    assert.equal(tObj._keyHandler(evSigint), true, label + " allows Ctrl+C SIGINT when no selection");

    // Without selection: Ctrl+Shift+C never sends SIGINT
    const evCtrlShiftEmpty = { type: "keydown", key: "C", ctrlKey: true, shiftKey: true, metaKey: false, altKey: false, preventDefault() {}, stopPropagation() {} };
    assert.equal(tObj._keyHandler(evCtrlShiftEmpty), false, label + " swallows Ctrl+Shift+C when no selection");

    // With multi-line selection: Ctrl+C copies preserving newline and blocks SIGINT
    tObj.setSelectionText(multiLine);
    clipboardWritten = "";
    const evCtrlC = { type: "keydown", key: "c", ctrlKey: true, shiftKey: false, metaKey: false, altKey: false, preventDefault() { this.dp = true; }, stopPropagation() { this.sp = true; } };
    assert.equal(tObj._keyHandler(evCtrlC), false, label + " intercepts Ctrl+C with selection");
    assert.equal(evCtrlC.dp, true);
    await new Promise((r) => queueMicrotask(r));
    assert.equal(clipboardWritten, multiLine, label + " Ctrl+C preserves multiline newline");

    // With multi-line selection: macOS Cmd+C copies preserving newline
    clipboardWritten = "";
    const evCmdC = { type: "keydown", key: "c", ctrlKey: false, shiftKey: false, metaKey: true, altKey: false, preventDefault() { this.dp = true; }, stopPropagation() { this.sp = true; } };
    assert.equal(tObj._keyHandler(evCmdC), false, label + " intercepts Cmd+C with selection");
    await new Promise((r) => queueMicrotask(r));
    assert.equal(clipboardWritten, multiLine, label + " Cmd+C preserves multiline newline");

    // With multi-line selection: Ctrl+Shift+C copies preserving newline
    clipboardWritten = "";
    const evCtrlShiftC = { type: "keydown", key: "C", ctrlKey: true, shiftKey: true, metaKey: false, altKey: false, preventDefault() { this.dp = true; }, stopPropagation() { this.sp = true; } };
    assert.equal(tObj._keyHandler(evCtrlShiftC), false, label + " intercepts Ctrl+Shift+C with selection");
    await new Promise((r) => queueMicrotask(r));
    assert.equal(clipboardWritten, multiLine, label + " Ctrl+Shift+C preserves multiline newline");
    tObj.setSelectionText("");
  }

  // Fallback to execCommand("copy") when navigator.clipboard.writeText rejects (preserves newline)
  clipboardShouldFail = true;
  execCopiedText = "";
  mainTerm.setSelectionText(multiLine);
  mainTerm._keyHandler({ type: "keydown", key: "c", ctrlKey: true, shiftKey: false, metaKey: false, altKey: false, preventDefault() {}, stopPropagation() {} });
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(execCopiedText, multiLine, "execCommand fallback preserves multiline newline");
  clipboardShouldFail = false;

  // Unfocused drag-select + document keydown Cmd+C copies from active visible terminal
  doc.activeElement = null;
  clipboardWritten = "";
  wdTerm.setSelectionText("");
  mainTerm.setSelectionText(multiLine);
  T.setWdActive(null, "chat");
  T.setView("pane");
  T.setMode("screen");
  const docCopyEv = doc.dispatchDoc("keydown", { key: "c", metaKey: true, ctrlKey: false, shiftKey: false, altKey: false });
  assert.equal(docCopyEv.defaultPrevented, true, "document keydown fallback copies unfocused terminal selection");
  await new Promise((r) => queueMicrotask(r));
  assert.equal(clipboardWritten, multiLine);
  mainTerm.setSelectionText("");

  // Active mouse drag (mousedown..mouseup) defers periodic frames BEFORE hasSelection() is true on BOTH terminals
  const mainWritesBeforeDrag = mainTerm.writes.length;
  getEl("#screen").dispatch("mousedown", { button: 0 });
  T.drawScreen({ text: sample3 + "\nduring-drag", cols: 120, rows: 40 });
  assert.equal(mainTerm.writes.length, mainWritesBeforeDrag, "#screen defers frame during active drag before selection exists");
  ctx.dispatchWin("mouseup");
  await new Promise((r) => queueMicrotask(r));
  assert.equal(mainTerm.writes.length, mainWritesBeforeDrag + 1, "#screen flushes deferred frame after mouseup with no selection");

  // Drawer terminal selection pause AND flush on clear (previously missing onSelectionChange!)
  T.setWdActive("worker-1", "screen");
  const wdWritesBeforeSel = wdTerm.writes.length;
  wdTerm.setSelectionText(multiLine);
  T.drawWdScreen({ text: sample3 + "\nwd-deferred", cols: 120, rows: 32 });
  assert.equal(wdTerm.writes.length, wdWritesBeforeSel, "#wd-screen defers frame while text selected");
  wdTerm.setSelectionText("");
  assert.equal(wdTerm.writes.length, wdWritesBeforeSel + 1, "#wd-screen flushes deferred frame when selection clears");

  // ── 3) Zero-dep native registerLinkProvider + safe external open on BOTH terminals ──
  for (const [label, tObj] of [["main #screen", mainTerm], ["drawer #wd-screen", wdTerm]]) {
    assert.equal(tObj._linkProviders.length, 1, label + " registers native xterm link provider");
    const provider = tObj._linkProviders[0];
    tObj.setBufferLines([
      "https://example.com",
      "访问 (https://example.com/a), [https://en.wikipedia.org/wiki/Terminal_(electronics)].",
      "javascript:alert(1) data:text/html,hi file:///etc/passwd",
    ]);

    let links1 = null;
    provider.provideLinks(1, (res) => { links1 = res; });
    assert.equal(links1.length, 1, label + " detects plain https URL");
    assert.equal(links1[0].text, "https://example.com");
    assert.deepEqual(JSON.parse(JSON.stringify(links1[0].range)), { start: { x: 1, y: 1 }, end: { x: 19, y: 1 } });
    assert.deepEqual(JSON.parse(JSON.stringify(links1[0].decorations)), { pointerCursor: true, underline: true });

    // CJK prefix + trailing punctuation trimming + balanced parentheses preservation
    let links2 = null;
    provider.provideLinks(2, (res) => { links2 = res; });
    assert.equal(links2.length, 2, label + " detects two URLs on CJK line");
    assert.equal(links2[0].text, "https://example.com/a");
    // "访问 (" = 2+2+1+1 = 6 cells -> 'h' at 1-based col 7, len 21 -> end col 27
    assert.deepEqual(JSON.parse(JSON.stringify(links2[0].range)), { start: { x: 7, y: 2 }, end: { x: 27, y: 2 } }, label + " CJK-adjusted cell range exact");
    assert.equal(links2[1].text, "https://en.wikipedia.org/wiki/Terminal_(electronics)", label + " preserves balanced parens while trimming ].");

    // Dangerous protocols NEVER matched
    let links3 = "unset";
    provider.provideLinks(3, (res) => { links3 = res; });
    assert.equal(links3, undefined, label + " ignores javascript:/data:/file: URLs");

    // Click activates safe window.open(..., "_blank", "noopener,noreferrer")
    const beforeOpen = openedWins.length;
    links1[0].activate({ button: 0 }, links1[0].text);
    assert.equal(openedWins.length, beforeOpen + 1, label + " opens clicked URL");
    assert.equal(openedWins[beforeOpen].url, "https://example.com/");
    assert.equal(openedWins[beforeOpen].target, "_blank");
    assert.equal(openedWins[beforeOpen].features, "noopener,noreferrer");
    assert.equal(openedWins[beforeOpen].win.opener, null);

    // Click during active selection or right-click does NOT open link
    tObj.setSelectionText("https://example.com");
    links1[0].activate({ button: 0 }, links1[0].text);
    assert.equal(openedWins.length, beforeOpen + 1, label + " suppresses link open when selection active");
    tObj.setSelectionText("");
    links1[0].activate({ button: 2 }, links1[0].text);
    assert.equal(openedWins.length, beforeOpen + 1, label + " ignores non-left button link click");
  }

  // Direct defense-in-depth check on openSafeExternalUrl
  const beforeDanger = openedWins.length;
  assert.equal(T.openSafeExternalUrl("javascript:alert(1)"), false);
  assert.equal(T.openSafeExternalUrl("data:text/html,<script>alert(1)</script>"), false);
  assert.equal(T.openSafeExternalUrl("vbscript:msgbox(1)"), false);
  assert.equal(T.openSafeExternalUrl("file:///etc/passwd"), false);
  assert.equal(openedWins.length, beforeDanger, "dangerous schemes never reach window.open");

  // Standalone PWA mode fallback copies URL if popup blocked
  ctx.navigator.standalone = true;
  openReturnsNull = true;
  clipboardWritten = "";
  assert.equal(T.openSafeExternalUrl("https://example.com/pwa"), true);
  await new Promise((r) => queueMicrotask(r));
  assert.equal(clipboardWritten, "https://example.com/pwa", "standalone blocked popup falls back to copying URL");
  ctx.navigator.standalone = false;
  openReturnsNull = false;

  console.log("WEB_TERM_UX_ISSUE10_OK");
  process.exit(0);
})().catch((err) => { console.error(err); process.exit(1); });
`

	cmd := exec.Command(nodeBin, "-e", jsTest, root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "WEB_TERM_UX_ISSUE10_OK") {
		t.Fatalf("unexpected output: %s", string(out))
	}
}
