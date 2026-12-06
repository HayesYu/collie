package collie

import (
	"path/filepath"
	"testing"
)

// TestWebV0325PeerBioNoteContracts is the Node-VM contract drive for the
// v0.3.25 three-feature web surface (inline rename + note on pending approval
// cards, the optional Collie card bio, and per-peer one-line notes on added
// rows). It mirrors the v0.3.24 harness: the real web/app.js is booted in a
// hand-rolled DOM/fetch VM with the new machine hooks exported, and scenarios
// A-N exercise note save/clear/Esc/unchanged, bio save/clear-with-stale-
// invite regression, staged pending rename+note approve payloads, the
// collectPendingStage race read, Esc cancellation, the blank-name guard, and
// the cross-cell editor-switch flush invariant (M: pending name -> note keeps
// the typed name; N: added-row rename -> note awaits the rename PATCH first).
// The same script also locks static markers in web/ and the regenerated
// docs/demo/ bundle plus the bilingual i18n keys and CSS metric contract.
// The script is self-contained and runs from the repository root via
// cmd.Dir = ../.. (the package test working directory is internal/collie).
func TestWebV0325PeerBioNoteContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
// v0.3.25 web contract drive (standalone iteration copy; embedded into
// internal/collie/v0325_web_peer_bio_note_test.go as a Go raw string).
// Run from the collie worktree root: node /tmp/v0325_web_contract.js
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");
process.on("unhandledRejection", () => {});

const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const demoI18nSrc = fs.readFileSync("docs/demo/i18n.js", "utf8");
const demoMockSrc = fs.readFileSync("scripts/demo/demo.js", "utf8");
const demoBundleMockSrc = fs.readFileSync("docs/demo/demo.js", "utf8");

// ── 1. Static JS contracts: bio editor + note cells + staged approve ──
const jsMarkers = [
  'data-peer-note-form="${pid}"',
  'data-peer-note-input="${pid}"',
  'data-peer-note="${pid}"',
  'data-peer-pending-name-form="${pid}"',
  'data-peer-pending-name-input="${pid}"',
  'data-peer-pending-rename="${pid}"',
  'data-peer-pending-note-form="${pid}"',
  'data-peer-pending-note-input="${pid}"',
  'data-peer-pending-note="${pid}"',
  'id="peer-bio-editor-form"',
  'id="peer-bio-input"',
  'id="peer-bio-text"',
  'id="peer-bio-display-btn"',
  "function startPeerNote(pid)",
  "async function commitPeerNote(pid, save)",
  "function startPendingNameEdit(pid)",
  "function commitPendingNameEdit(pid, save)",
  "function startPendingNoteEdit(pid)",
  "function commitPendingNoteEdit(pid, save)",
  "function collectPendingStage(pid)",
  "function flushPendingStageInputs(pid)",
  "if (d.pendingNoteEditingId === pid) {",
  "if (d.pendingNameEditingId === pid) {",
  "async function startPeerRename(pid)",
  "async function startPeerNote(pid)",
  "if (d.noteEditingId === pid) {",
  "if (d.renamingPeerId === pid) {",
  "async function runPeerApprove(pid)",
  "function startPeerBioEdit()",
  "async function commitPeerBio(save)",
  "function syncPeerBioDisplay(bio)",
  "body: { note: next }",
  "body: { bio: next }",
  'const body = { name: stage.name || p.name || "", note: stage.note || "" };',
  "d.pendingDraft[p.id] = { name: p.name || \"\", note: p.note || \"\" };",
  'maxlength="80"',
  'maxlength="120"',
  "d.noteBlurTimer = setTimeout(() => { commitPeerNote(pid, true); }, 80);",
  "d.pendingNameBlurTimer = setTimeout(() => { commitPendingNameEdit(pid, true); }, 80);",
  "d.pendingNoteBlurTimer = setTimeout(() => { commitPendingNoteEdit(pid, true); }, 80);",
  "d.bioBlurTimer = setTimeout(() => { commitPeerBio(true); }, 80);",
  'btn.addEventListener("click", () => startPeerNote(btn.dataset.peerNote));',
  'btn.addEventListener("click", () => startPendingNameEdit(btn.dataset.peerPendingRename));',
  'btn.addEventListener("click", () => startPendingNoteEdit(btn.dataset.peerPendingNote));',
  'btn.addEventListener("click", () => runPeerApprove(btn.dataset.peerApprove));',
  // Regression lock for the stale-invite bio revert (scenario H): the card
  // bio must resolve data-first with nullish checks so an explicit "" wins
  // over a stale non-empty invite echo.
  "data.hub_bio != null ? data.hub_bio",
];
for (const [name, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  for (const marker of jsMarkers) {
    assert.ok(src.includes(marker), name + " missing JS marker: " + marker);
  }
  assert.ok(!src.includes("inv?.hub_bio || data.hub_bio || d.hubBioInput"), name + " still contains the stale-invite bio || chain that reverts a cleared bio");
}

// ── 2. Bilingual i18n keys: exact copy + zh/en parity (2 occurrences) ──
const i18nExact = [
  ['"peer.bioPlaceholder": "一句话简介（可选，告诉狗友你擅长什么）"', '"peer.bioPlaceholder": "One-line bio (optional — tell pals what you\'re good at)"'],
  ['"peer.bioUpdatedToast": "名片简介已更新，新的狗友申请会看到它"', '"peer.bioUpdatedToast": "Card bio updated — new pal requests will see it"'],
  ['"peer.bioClearedToast": "已清除名片简介"', '"peer.bioClearedToast": "Card bio cleared"'],
  ['"peer.noteAdd": "添加一句备注…"', '"peer.noteAdd": "Add a note…"'],
  ['"peer.noteSavedToast": "已更新「{name}」的备注"', '"peer.noteSavedToast": "Note for \\"{name}\\" updated"'],
  ['"peer.noteClearedToast": "已清除「{name}」的备注"', '"peer.noteClearedToast": "Note for \\"{name}\\" cleared"'],
  ['"peer.pendingRenameTitle": "点击修改申请昵称"', '"peer.pendingRenameTitle": "Click to edit the requester nickname"'],
  ['"peer.pendingRenameAria": "修改申请人昵称 {name}"', '"peer.pendingRenameAria": "Edit requester nickname {name}"'],
];
const newKeys = ["peer.bioPlaceholder", "peer.bioEditTitle", "peer.bioInputAria", "peer.saveBioAria", "peer.saveBioTitle", "peer.bioUpdatedToast", "peer.bioClearedToast", "peer.noteAdd", "peer.noteEditTitle", "peer.noteAria", "peer.noteInputAria", "peer.noteSavedToast", "peer.noteClearedToast", "peer.pendingRenameTitle", "peer.pendingRenameAria", "peer.pendingNameInputAria"];
for (const [name, src] of [["web/i18n.js", i18nSrc], ["docs/demo/i18n.js", demoI18nSrc]]) {
  for (const [zh, en] of i18nExact) {
    assert.ok(src.includes(zh), name + " missing zh i18n: " + zh);
    assert.ok(src.includes(en), name + " missing en i18n: " + en);
  }
  for (const k of newKeys) {
    const n = src.split('"' + k + '":').length - 1;
    assert.equal(n, 2, name + " key " + k + " occurrences=" + n + " want zh+en (2)");
  }
}

// ── 3. Static CSS contracts ──
const cssMarkers = [
  "v0.3.25 card bio + per-peer one-line note",
  "inherit the modal's standard input metrics",
  ".pm-bio-row { width: 100%; min-width: 0; }",
  ".pm-bio-display-btn",
  ".pm-bio-text.is-empty { color: var(--pm-fg-3); }",
  "dialog.int-sheet[data-modal-kind=\"peers\"] .pm-bio-input {",
  ".pm-peer-note {",
  ".pm-peer-note.is-empty { opacity: .9; }",
  ".pm-note-text {",
  ".pm-note-pencil {",
  ".pm-note-form { width: 100%; min-width: 0; margin-top: 1px; }",
  ".pm-note-input {",
  "dialog.int-sheet[data-modal-kind=\"peers\"] .pm-bio-input { height: 34px; font-size: 15px; }",
];
for (const [name, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  for (const marker of cssMarkers) assert.ok(src.includes(marker), name + " missing CSS marker: " + marker);
  // The note input inherits the modal's standard input metrics; its base
  // rule must not hardcode a font-size (shared int-sheet media blocks do).
  assert.ok(!/\.pm-note-input\s*\{[^}]*font-size/.test(src), name + " .pm-note-input base rule must not hardcode font-size");
}

// ── 4. Demo mock enrichment (source script and regenerated bundle copy) ──
const demoMarkers = [
  "let demoPeerHubBio = ",
  "hub_bio: demoPeerHubBio",
  "b: demoPeerHubBio",
  'id: "zhou"',
  'status: "pending_incoming"',
  'note: "线上问题找我，Go / 分布式 / 可观测"',
  'if (typeof body.bio === "string") demoPeerHubBio = body.bio.trim().slice(0, 80);',
  'if (typeof body.note === "string") target.note = body.note.trim().slice(0, 120);',
  'if (typeof body.note === "string") demoPeers[idx].note = body.note.trim().slice(0, 120);',
];
for (const [name, src] of [["scripts/demo/demo.js", demoMockSrc], ["docs/demo/demo.js", demoBundleMockSrc]]) {
  for (const marker of demoMarkers) assert.ok(src.includes(marker), name + " missing demo mock marker: " + marker);
}

// ── 5. Boot the real app in a VM with a minimal DOM/fetch mock ──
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
  const listeners = new Map(), attrs = new Map(), styles = new Map();
  let popOpen = false;
  const el = {
    id, tagName: "DIV", value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
    className: "", title: "", dataset: {}, classList: makeClassList(), children: [],
    selectedOptions: [], options: [], scrollTop: 0, scrollHeight: 800, clientHeight: 600,
    scrollWidth: 400, clientWidth: 400, offsetWidth: 160, offsetHeight: 32, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {},
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
      set width(v) { styles.set("width", String(v)); },
      get width() { return styles.get("width") || ""; },
      set minWidth(v) { styles.set("min-width", String(v)); },
      set maxWidth(v) { styles.set("max-width", String(v)); },
      set left(v) { styles.set("left", String(v)); },
      get left() { return styles.get("left") || ""; },
      set top(v) { styles.set("top", String(v)); },
      get top() { return styles.get("top") || ""; },
    },
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, stopImmediatePropagation() {}, composedPath: () => [el], ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    querySelector(sel) {
      if (el._qs[sel]) return el._qs[sel];
      if (sel.startsWith("#")) return getEl(sel);
      const c = makeEl(id + ":" + sel);
      el._qs[sel] = c;
      return c;
    },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    toggleAttribute(k, f) { const on = f === undefined ? !attrs.has(k) : !!f; if (on) attrs.set(k, ""); else attrs.delete(k); return on; },
    matches(sel) { return sel === ":popover-open" ? popOpen : false; },
    showPopover() { popOpen = true; el.dispatch("toggle", { newState: "open", oldState: "closed" }); },
    hidePopover() { if (!popOpen) return; popOpen = false; el.dispatch("toggle", { newState: "closed", oldState: "open" }); },
    closest() { return null; }, contains() { return false; },
    _focusCount: 0, _clickCount: 0,
    append() {}, remove() {}, after() {},
    focus() { el._focusCount++; }, select() {}, click() { el._clickCount++; }, scrollIntoView() {},
    showModal() { el.open = true; }, close() { el.open = false; el.dispatch("close"); },
    getBoundingClientRect() { return { top: 200, bottom: 236, left: 20, right: 20 + el.offsetWidth, width: el.offsetWidth, height: el.offsetHeight }; },
  };
  for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
  return el;
}
const bySel = new Map();
function getEl(sel) {
  if (!bySel.has(sel)) {
    const el = makeEl(sel);
    el.parentElement = makeEl(sel + ":parent");
    bySel.set(sel, el);
  }
  return bySel.get(sel);
}
for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"]]) {
  const f = getEl(formSel);
  f._qs["textarea"] = getEl(inputSel);
  f._qs[".send"] = makeEl(formSel + " .send");
  f._qs[".files"] = makeEl(formSel + " .files");
  f._qs[".attach"] = makeEl(formSel + " .attach");
  f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
}

const createdEls = [];
const apiCalls = [];
const P_A = "pal-note-active";
const P_E = "pal-note-empty";
const P_P1 = "pal-pending-one";
const P_P2 = "pal-pending-two";
const P_P3 = "pal-pending-three";
const P_P4 = "pal-pending-four";
const mockPeers = [
  { id: P_A, hub_id: "hub_a", name: "阿牧", note: "擅长排查线上问题", status: "active", mode: "advise", protocol_ver: 2, addrs: ["http://127.0.0.1:18080"], primary_addr: "http://127.0.0.1:18080" },
  { id: P_E, hub_id: "hub_e", name: "阿边", note: "", status: "active", mode: "notify", protocol_ver: 2, addrs: ["http://127.0.0.1:18081"], primary_addr: "http://127.0.0.1:18081" },
  { id: P_P1, hub_id: "hub_p1", name: "周远的边牧", note: "线上问题找我，Go / 分布式", status: "pending_incoming", mode: "advise", protocol_ver: 2, addrs: ["http://127.0.0.1:18082"], primary_addr: "http://127.0.0.1:18082" },
  { id: P_P2, hub_id: "hub_p2", name: "陈晨的边牧", note: "", status: "pending_incoming", mode: "advise", protocol_ver: 2, addrs: ["http://127.0.0.1:18083"], primary_addr: "http://127.0.0.1:18083" },
  { id: P_P3, hub_id: "hub_p3", name: "林夏的边牧", note: "初始名片简介", status: "pending_incoming", mode: "notify", protocol_ver: 2, addrs: ["http://127.0.0.1:18084"], primary_addr: "http://127.0.0.1:18084" },
  { id: P_P4, hub_id: "hub_p4", name: "许知的边牧", note: "", status: "pending_incoming", mode: "advise", protocol_ver: 2, addrs: ["http://127.0.0.1:18085"], primary_addr: "http://127.0.0.1:18085" },
];
const mock = {
  peers: {
    hub_id: "hub_self_01", hub_name: "测试灰 hub", hub_bio: "我的名片简介 v0325",
    enabled: true, default_mode: "advise", addrs: ["http://127.0.0.1:18788"],
    peers: mockPeers, blocklist: [],
  },
};

const storage = new Map();
const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  activeElement: null,
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => { const el = makeEl(tag); createdEls.push(el); return el; },
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener() {}, removeEventListener() {},
};
const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/collie", origin: "http://127.0.0.1:18788", href: "http://127.0.0.1:18788/#/collie", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { platform: "Linux", userAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/120 Safari/537.36", maxTouchPoints: 0, clipboard: { writeText: async () => {}, readText: async () => "" } },
  isSecureContext: true, innerWidth: 1280, innerHeight: 860,
  visualViewport: { height: 860, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: { closedBy: "any" } },
  HTMLElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "v0325-uuid" },
  performance: { now: () => 1000 },
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  fetch: async (url, init = {}) => {
    const u = String(url);
    const method = (init.method || "GET").toUpperCase();
    const body = init.body ? JSON.parse(init.body) : null;
    apiCalls.push({ url: u, method, body });
    const respond = (obj, status = 200) => ({
      ok: status >= 200 && status < 300, status, statusText: status === 200 ? "OK" : "ERR",
      headers: { get: () => null },
      text: async () => JSON.stringify(obj), json: async () => obj,
    });
    if (u === "/api/super/peers" && method === "GET") return respond(mock.peers);
    if (u === "/api/super/peers/settings" && method === "POST") {
      if (typeof body.bio === "string") mock.peers.hub_bio = body.bio;
      if (typeof body.hub_name === "string" && body.hub_name.trim()) mock.peers.hub_name = body.hub_name.trim();
      return respond({ ok: true, hub_name: mock.peers.hub_name, hub_bio: mock.peers.hub_bio, enabled: true });
    }
    if (u === "/api/super/peers/invite" && method === "POST") {
      // Mirror PeerInviteResult.HubBio json tag hub_bio,omitempty: an empty
      // cleared bio is absent from the invite payload.
      const invResp = { invite_code: "collie-peer://v2/testinvite", join_url: "http://127.0.0.1:18788/join/#2.x", code: "TESTCARD", hub_id: mock.peers.hub_id, hub_name: mock.peers.hub_name, mode: "advise", addrs: mock.peers.addrs, permanent: true };
      if (mock.peers.hub_bio) invResp.hub_bio = mock.peers.hub_bio;
      return respond(invResp);
    }
    const approveM = /^\/api\/super\/peers\/([^/]+)\/approve$/.exec(u);
    if (approveM && method === "POST") {
      const p = mockPeers.find((x) => x.id === decodeURIComponent(approveM[1]));
      if (!p) return respond({ error: "not found" }, 404);
      if (typeof body.name === "string" && body.name.trim()) p.name = body.name.trim();
      if (typeof body.note === "string") p.note = body.note;
      if (body.mode) p.mode = body.mode;
      p.status = "active";
      return respond({ ok: true, peer: { id: p.id, name: p.name, note: p.note, status: p.status, mode: p.mode } });
    }
    const patchM = /^\/api\/super\/peers\/([^/]+)$/.exec(u);
    if (patchM && method === "PATCH") {
      const p = mockPeers.find((x) => x.id === decodeURIComponent(patchM[1]));
      if (!p) return respond({ error: "not found" }, 404);
      if (typeof body.note === "string") p.note = body.note;
      if (typeof body.name === "string" && body.name.trim()) p.name = body.name.trim();
      if (body.status) p.status = body.status;
      if (body.mode) p.mode = body.mode;
      return respond({ ok: true, peer: { id: p.id, name: p.name, note: p.note, status: p.status, mode: p.mode } });
    }
    return respond({ ok: true });
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

// The list slot's mock querySelector must distinguish mounted editor inputs
// from unmounted ones (the real DOM returns null once the form is replaced by
// the trigger). Attribute selectors are answered from the rendered innerHTML;
// other selectors keep the v0324 cached-element behaviour.
const slot = getEl("#peer-list-slot");
const attrSelRe = /^\[([\w-]+)="([^"]*)"\]$/;
slot.querySelector = function (sel) {
  const m = attrSelRe.exec(String(sel));
  if (m) {
    const marker = m[1] + '="' + m[2] + '"';
    if (String(this.innerHTML || "").indexOf(marker) < 0) return null;
    if (!this._qs[sel]) this._qs[sel] = makeEl("slot-input:" + sel);
    return this._qs[sel];
  }
  if (this._qs[sel]) return this._qs[sel];
  if (String(sel).startsWith("#")) return getEl(sel);
  const c = makeEl(this.id + ":" + sel);
  this._qs[sel] = c;
  return c;
};

const marker = "  boot();\n})();";
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__test = { openPeerModal, patchPeerHeaderAndList, patchPeerQRCard, startPeerNote, commitPeerNote, startPeerRename, commitPeerRename, startPeerBioEdit, commitPeerBio, syncPeerBioDisplay, startPendingNameEdit, commitPendingNameEdit, startPendingNoteEdit, commitPendingNoteEdit, collectPendingStage, flushPendingStageInputs, runPeerApprove, getDraft: () => intModalDraft };\n})();"
);
assert.ok(instrumented !== appSrc, "boot marker must be replaced");
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__test;
assert.ok(T, "app must export the v0325 test hooks");

const tick = (ms = 25) => new Promise((r) => setTimeout(r, ms));
const toastRecordsSince = (mark) => createdEls.slice(mark).filter((e) => e.dataset && typeof e.dataset.msg === "string")
  .map((e) => ({ cls: e.className || "", msg: e.dataset.msg }));
const callsSince = (mark) => apiCalls.slice(mark);
const findCall = (calls, url, method) => calls.find((c) => c.url === url && c.method === method);
const noteInput = (pid) => slot.querySelector('[data-peer-note-input="' + pid + '"]');
const renameInput = (pid) => slot.querySelector('[data-peer-rename-input="' + pid + '"]');
const pendingNameInput = (pid) => slot.querySelector('[data-peer-pending-name-input="' + pid + '"]');
const pendingNoteInput = (pid) => slot.querySelector('[data-peer-pending-note-input="' + pid + '"]');
const bioTextEl = () => getEl("#peer-bio-text");
const bioInputEl = () => getEl("#peer-bio-input");

(async () => {
  // ── Boot + modal render: all three new cells are present with seed data ──
  await T.openPeerModal("friends", { refresh: true });
  await tick(40);
  assert.equal(getEl("#int-modal").open, true, "peer modal opens");
  assert.equal(T.getDraft().tab, "friends", "opens on the friends tab");
  T.patchPeerHeaderAndList();
  T.patchPeerQRCard();

  const bodyHTML = getEl("#int-modal-body").innerHTML;
  assert.ok(bodyHTML.indexOf('id="peer-bio-editor-form"') >= 0, "card template mounts the bio editor form");
  assert.ok(bodyHTML.indexOf('id="peer-bio-display-btn"') >= 0, "card template mounts the bio display button");
  assert.ok(bodyHTML.indexOf("一句话简介（可选，告诉狗友你擅长什么）") >= 0, "bio placeholder fallback in template");

  assert.equal(bioTextEl().textContent, "我的名片简介 v0325", "bio display mirrors hub_bio");
  assert.ok(!bioTextEl().classList.contains("is-empty"), "non-empty bio is not marked empty");

  assert.ok(slot.innerHTML.indexOf('data-peer-note="' + P_A + '"') >= 0, "added row renders the note trigger");
  assert.ok(slot.innerHTML.indexOf("擅长排查线上问题") >= 0, "existing note renders as faint subtext");
  assert.ok(slot.innerHTML.indexOf('class="pm-peer-note" data-peer-note="' + P_A + '"') >= 0, "non-empty note button has no is-empty class");
  assert.ok(slot.innerHTML.indexOf('class="pm-peer-note is-empty" data-peer-note="' + P_E + '"') >= 0, "empty note renders the is-empty affordance");
  assert.ok(slot.innerHTML.indexOf("添加一句备注…") >= 0, "empty note shows the add affordance label");
  assert.ok(slot.innerHTML.indexOf('data-peer-pending-rename="' + P_P1 + '"') >= 0, "pending card renders the staged name trigger");
  assert.ok(slot.innerHTML.indexOf("周远的边牧") >= 0, "pending card shows the requester name");
  assert.ok(slot.innerHTML.indexOf('data-peer-pending-note="' + P_P1 + '"') >= 0, "pending card renders the staged note trigger");
  assert.ok(slot.innerHTML.indexOf("线上问题找我，Go / 分布式") >= 0, "pending card shows the handshake-seeded bio as note");
  assert.ok(slot.innerHTML.indexOf('data-peer-approve="' + P_P1 + '"') >= 0, "pending card renders the approve button");

  // ── Scenario A: added-row note save → PATCH {note}, refresh, toast ──
  const markA = apiCalls.length;
  const toastMarkA = createdEls.length;
  T.startPeerNote(P_A);
  await tick(10);
  assert.equal(T.getDraft().noteEditingId, P_A, "startPeerNote enters note edit mode");
  assert.ok(slot.innerHTML.indexOf('data-peer-note-form="' + P_A + '"') >= 0, "note form rendered");
  assert.ok(slot.innerHTML.indexOf('data-peer-note-input="' + P_A + '"') >= 0, "note input rendered");
  noteInput(P_A).value = "新备注内容 🐶";
  await T.commitPeerNote(P_A, true);
  await tick(30);
  const callsA = callsSince(markA);
  const patchA = findCall(callsA, "/api/super/peers/" + P_A, "PATCH");
  assert.ok(patchA, "note save issues PATCH /api/super/peers/{id}");
  assert.deepEqual(patchA.body, { note: "新备注内容 🐶" }, "PATCH body is exactly {note} trimmed");
  assert.ok(findCall(callsA, "/api/super/peers", "GET"), "list refreshed after note save");
  assert.equal(mockPeers.find((x) => x.id === P_A).note, "新备注内容 🐶", "mock persisted the note");
  assert.equal(T.getDraft().noteEditingId, "", "note editor state clears after success");
  const toastsA = toastRecordsSince(toastMarkA);
  assert.ok(toastsA.some((t) => t.msg === "已更新「阿牧」的备注" && t.cls === "toast"), "note saved toast interpolates peer name: " + JSON.stringify(toastsA));
  assert.ok(slot.innerHTML.indexOf('data-peer-note="' + P_A + '"') >= 0, "note trigger restored after save");
  assert.ok(slot.innerHTML.indexOf("新备注内容 🐶") >= 0, "new note text rendered after refresh");

  // ── Scenario B: whitespace-only note save → PATCH {note:""} clears ──
  const markB = apiCalls.length;
  const toastMarkB = createdEls.length;
  T.startPeerNote(P_A);
  await tick(10);
  noteInput(P_A).value = "   ";
  await T.commitPeerNote(P_A, true);
  await tick(30);
  const callsB = callsSince(markB);
  const patchB = findCall(callsB, "/api/super/peers/" + P_A, "PATCH");
  assert.ok(patchB, "empty note save still PATCHes (clear semantics)");
  assert.deepEqual(patchB.body, { note: "" }, "whitespace trims to explicit empty note");
  assert.equal(mockPeers.find((x) => x.id === P_A).note, "", "mock cleared the note");
  const toastsB = toastRecordsSince(toastMarkB);
  assert.ok(toastsB.some((t) => t.msg === "已清除「阿牧」的备注"), "clear toast: " + JSON.stringify(toastsB));
  assert.ok(slot.innerHTML.indexOf('class="pm-peer-note is-empty" data-peer-note="' + P_A + '"') >= 0, "cleared row returns to the empty affordance");

  // ── Scenario C: Esc cancels note edit → no PATCH, no toast ──
  const markC = apiCalls.length;
  const toastMarkC = createdEls.length;
  T.startPeerNote(P_E);
  await tick(10);
  assert.equal(T.getDraft().noteEditingId, P_E);
  noteInput(P_E).value = "想存但取消";
  await T.commitPeerNote(P_E, false);
  await tick(20);
  assert.equal(T.getDraft().noteEditingId, "", "Esc clears note edit mode");
  assert.ok(!callsSince(markC).some((c) => c.method === "PATCH"), "Esc must not PATCH note");
  assert.equal(toastRecordsSince(toastMarkC).length, 0, "Esc shows no toast");
  assert.ok(slot.innerHTML.indexOf("data-peer-note-form") < 0, "note form unmounted after Esc");
  assert.ok(slot.innerHTML.indexOf('data-peer-note="' + P_E + '"') >= 0, "note trigger restored after Esc");

  // ── Scenario D: unchanged note save → no request ──
  const markD = apiCalls.length;
  T.startPeerNote(P_E);
  await tick(10);
  noteInput(P_E).value = "";
  await T.commitPeerNote(P_E, true);
  await tick(20);
  assert.ok(!callsSince(markD).some((c) => c.method === "PATCH"), "unchanged note must not PATCH");

  // ── Scenario E: card bio save → settings {bio}, refresh, invite regen, toast ──
  const markE = apiCalls.length;
  const toastMarkE = createdEls.length;
  T.startPeerBioEdit();
  assert.equal(T.getDraft().editingHubBio, true, "startPeerBioEdit enters bio edit mode");
  assert.equal(getEl("#peer-bio-editor-form").hidden, false, "bio form unhidden");
  assert.equal(getEl("#peer-bio-display-btn").hidden, true, "bio display button hidden");
  bioInputEl().value = "新的名片简介 🐶";
  await T.commitPeerBio(true);
  await tick(40);
  const callsE = callsSince(markE);
  const setE = findCall(callsE, "/api/super/peers/settings", "POST");
  assert.ok(setE, "bio save POSTs /api/super/peers/settings");
  assert.deepEqual(setE.body, { bio: "新的名片简介 🐶" }, "settings body is exactly {bio}");
  assert.ok(findCall(callsE, "/api/super/peers", "GET"), "peers refreshed after bio save");
  assert.ok(findCall(callsE, "/api/super/peers/invite", "POST"), "invite regenerated so the new bio seeds notes");
  assert.equal(mock.peers.hub_bio, "新的名片简介 🐶", "mock persisted hub bio");
  assert.equal(T.getDraft().editingHubBio, false, "bio edit mode clears");
  assert.equal(T.getDraft().savingHubBio, false, "bio saving flag clears");
  assert.equal(bioTextEl().textContent, "新的名片简介 🐶", "bio display shows saved value");
  assert.ok(!bioTextEl().classList.contains("is-empty"), "saved bio not empty-styled");
  const toastsE = toastRecordsSince(toastMarkE);
  assert.ok(toastsE.some((t) => t.msg === "名片简介已更新，新的狗友申请会看到它"), "bio updated toast: " + JSON.stringify(toastsE));

  // ── Scenario F: unchanged bio save → no settings POST ──
  const markF = apiCalls.length;
  T.startPeerBioEdit();
  await T.commitPeerBio(true);
  await tick(20);
  assert.ok(!callsSince(markF).some((c) => c.url === "/api/super/peers/settings"), "unchanged bio must not POST settings");
  assert.equal(T.getDraft().editingHubBio, false);
  assert.equal(bioTextEl().textContent, "新的名片简介 🐶");

  // ── Scenario G: Esc cancels bio edit → display restored, no POST ──
  const markG = apiCalls.length;
  T.startPeerBioEdit();
  bioInputEl().value = "编辑了但 Esc";
  await T.commitPeerBio(false);
  await tick(20);
  assert.ok(!callsSince(markG).some((c) => c.url === "/api/super/peers/settings"), "Esc bio must not POST settings");
  assert.equal(bioTextEl().textContent, "新的名片简介 🐶", "bio display restored after Esc");
  assert.equal(T.getDraft().hubBioInput, "新的名片简介 🐶", "draft bio unchanged after Esc");

  // ── Scenario H: bio cleared with whitespace → {bio:""} + clear toast ──
  const markH = apiCalls.length;
  const toastMarkH = createdEls.length;
  T.startPeerBioEdit();
  bioInputEl().value = "   ";
  await T.commitPeerBio(true);
  await tick(40);
  const callsH = callsSince(markH);
  const setH = findCall(callsH, "/api/super/peers/settings", "POST");
  assert.ok(setH, "empty bio save still POSTs settings (clear semantics)");
  assert.deepEqual(setH.body, { bio: "" }, "whitespace bio trims to empty");
  assert.ok(findCall(callsH, "/api/super/peers/invite", "POST"), "invite regenerated after bio clear");
  assert.equal(mock.peers.hub_bio, "", "mock hub bio cleared");
  // Regression: the stale pre-refetch invite (scenario E left a non-empty
  // invite in d.invite) must not revert the cleared display via the || chain.
  assert.equal(bioTextEl().textContent, "一句话简介（可选，告诉狗友你擅长什么）", "empty bio shows the placeholder fallback");
  assert.ok(bioTextEl().classList.contains("is-empty"), "empty bio carries is-empty");
  assert.equal(T.getDraft().hubBioInput, "", "draft bio stays cleared after invite refetch");
  const toastsH = toastRecordsSince(toastMarkH);
  assert.ok(toastsH.some((t) => t.msg === "已清除名片简介"), "bio cleared toast: " + JSON.stringify(toastsH));

  // ── Scenario I: pending card edits staged via commit helpers, then Approve ──
  T.startPendingNameEdit(P_P1);
  await tick(10);
  assert.equal(T.getDraft().pendingNameEditingId, P_P1, "pending name editor opens");
  pendingNameInput(P_P1).value = "周远（改名）";
  T.commitPendingNameEdit(P_P1, true);
  assert.equal(T.getDraft().pendingDraft[P_P1].name, "周远（改名）", "name staged");
  T.startPendingNoteEdit(P_P1);
  await tick(10);
  assert.equal(T.getDraft().pendingNoteEditingId, P_P1, "pending note editor opens");
  pendingNoteInput(P_P1).value = "新的备注：值班中";
  T.commitPendingNoteEdit(P_P1, true);
  assert.equal(T.getDraft().pendingDraft[P_P1].note, "新的备注：值班中", "note staged");

  const markI = apiCalls.length;
  const toastMarkI = createdEls.length;
  await T.runPeerApprove(P_P1);
  await tick(40);
  const callsI = callsSince(markI);
  const apprI = findCall(callsI, "/api/super/peers/" + P_P1 + "/approve", "POST");
  assert.ok(apprI, "approve issues POST .../approve");
  assert.deepEqual(apprI.body, { name: "周远（改名）", note: "新的备注：值班中" }, "approve body carries staged name AND always-present note");
  assert.ok(findCall(callsI, "/api/super/peers", "GET"), "list refreshed after approve");
  assert.equal(mockPeers.find((x) => x.id === P_P1).status, "active", "mock approved the peer");
  assert.equal(T.getDraft().pendingDraft[P_P1], undefined, "stage dropped after approve");
  assert.equal(T.getDraft().busyPeerId, "", "busy flag clears after approve");
  const toastsI = toastRecordsSince(toastMarkI);
  assert.ok(toastsI.some((t) => t.msg === "已通过「周远（改名）」的狗友申请"), "approve toast uses approved name: " + JSON.stringify(toastsI));
  assert.ok(slot.innerHTML.indexOf('data-peer-pending-rename="' + P_P1 + '"') < 0, "approved card leaves the pending section");
  assert.ok(slot.innerHTML.indexOf('data-peer-note="' + P_P1 + '"') >= 0, "approved peer renders as an added row with note cell");
  assert.ok(slot.innerHTML.indexOf("新的备注：值班中") >= 0, "approved row shows the staged note");

  // ── Scenario J: the blur-race — Approve clicked while the name editor is
  //    still mounted (the 80ms blur commit has not fired); collectPendingStage
  //    reads the live input synchronously and folds it into the stage ──
  T.startPendingNameEdit(P_P2);
  await tick(10);
  assert.equal(T.getDraft().pendingNameEditingId, P_P2, "race: name editor mounted");
  assert.ok(slot.innerHTML.indexOf('data-peer-pending-name-input="' + P_P2 + '"') >= 0, "race: name input in DOM");
  pendingNameInput(P_P2).value = "  陈晨改名  ";
  const stageJ = T.collectPendingStage(P_P2);
  assert.deepEqual(stageJ, { name: "陈晨改名", note: "" }, "collect folds the mounted name with trim; seeded empty note stays");
  assert.equal(T.getDraft().pendingNameEditingId, "", "collect clears the name editing flag");
  assert.equal(T.getDraft().pendingNoteEditingId, "", "collect clears the note editing flag");

  const markJ = apiCalls.length;
  const toastMarkJ = createdEls.length;
  await T.runPeerApprove(P_P2);
  await tick(40);
  const callsJ = callsSince(markJ);
  const apprJ = findCall(callsJ, "/api/super/peers/" + P_P2 + "/approve", "POST");
  assert.ok(apprJ, "race approve issues POST");
  assert.deepEqual(apprJ.body, { name: "陈晨改名", note: "" }, "race approve body uses the synchronously collected input value");
  const toastsJ = toastRecordsSince(toastMarkJ);
  assert.ok(toastsJ.some((t) => t.msg === "已通过「陈晨改名」的狗友申请"), "race approve toast: " + JSON.stringify(toastsJ));

  // ── Scenario K: Esc on both pending editors keeps the seeded stage; Approve
  //    then submits the original name + handshake-seeded note ──
  T.startPendingNameEdit(P_P3);
  await tick(10);
  pendingNameInput(P_P3).value = "不该生效的名字";
  T.commitPendingNameEdit(P_P3, false);
  assert.equal(T.getDraft().pendingDraft[P_P3].name, "林夏的边牧", "Esc keeps the seeded pending name");
  T.startPendingNoteEdit(P_P3);
  await tick(10);
  pendingNoteInput(P_P3).value = "不该生效的备注";
  T.commitPendingNoteEdit(P_P3, false);
  assert.equal(T.getDraft().pendingDraft[P_P3].note, "初始名片简介", "Esc keeps the seeded pending note");

  const markK = apiCalls.length;
  await T.runPeerApprove(P_P3);
  await tick(40);
  const apprK = findCall(callsSince(markK), "/api/super/peers/" + P_P3 + "/approve", "POST");
  assert.ok(apprK, "Esc-flow approve issues POST");
  assert.deepEqual(apprK.body, { name: "林夏的边牧", note: "初始名片简介" }, "Esc-cancelled edits must not reach the approve body");

  // ── Scenario L: blank pending name save nudges with attn toast and keeps
  //    the seeded/staged name (names are required; Approve would fall back) ──
  const toastMarkL = createdEls.length;
  T.startPendingNameEdit(P_P4);
  await tick(10);
  assert.equal(T.getDraft().pendingNameEditingId, P_P4);
  pendingNameInput(P_P4).value = "   ";
  T.commitPendingNameEdit(P_P4, true);
  const toastsL = toastRecordsSince(toastMarkL);
  assert.ok(toastsL.some((t) => t.cls.includes("attn") && t.msg === "备注名不能为空"), "blank pending name raises the attn empty-name toast: " + JSON.stringify(toastsL));
  assert.equal(T.getDraft().pendingDraft[P_P4].name, "许知的边牧", "blank pending name keeps the seeded stage name");
  assert.equal(T.getDraft().pendingNameEditingId, "", "blank save exits the name editor");
  assert.ok(slot.innerHTML.indexOf('data-peer-pending-rename="' + P_P4 + '"') >= 0, "pending name trigger restored after blank save");

  // ── Scenario M: cross-cell switch on a pending card must flush the outgoing
  //    name editor synchronously. Real-browser acceptance found the fast click
  //    path (edit name -> click the note line) reverted the name to the stale
  //    edit-start seed and cascade-closed the note editor via the 80ms blur
  //    timers + full-slot re-render. The switch now stages the mounted value,
  //    closes the name cell, and the final Approve carries both edits. ──
  const markM = apiCalls.length;
  T.startPendingNameEdit(P_P4);
  await tick(10);
  pendingNameInput(P_P4).value = "切换保留的名字";
  T.startPendingNoteEdit(P_P4);
  assert.equal(T.getDraft().pendingDraft[P_P4].name, "切换保留的名字", "M: switching to the note cell flushes the mounted name into the stage");
  assert.equal(T.getDraft().pendingNameEditingId, "", "M: the name cell closes on switch");
  assert.equal(T.getDraft().pendingNoteEditingId, P_P4, "M: the note cell opens on switch");
  assert.ok(slot.innerHTML.indexOf('data-peer-pending-rename="' + P_P4 + '"') >= 0, "M: name trigger rendered after switch");
  assert.ok(slot.innerHTML.indexOf("切换保留的名字") >= 0, "M: re-render shows the switched staged name");
  assert.ok(slot.innerHTML.indexOf('data-peer-pending-note-input="' + P_P4 + '"') >= 0, "M: note input mounted after switch");
  pendingNoteInput(P_P4).value = "切换后写的备注";
  await T.runPeerApprove(P_P4);
  await tick(40);
  const apprM = findCall(callsSince(markM), "/api/super/peers/" + P_P4 + "/approve", "POST");
  assert.ok(apprM, "M: approve issues POST after the cross-switch");
  assert.deepEqual(apprM.body, { name: "切换保留的名字", note: "切换后写的备注" }, "M: approve body carries both cross-switched edits");
  assert.equal(mockPeers.find((x) => x.id === P_P4).status, "active", "M: P_P4 approved");

  // ── Scenario N: added-row cross-switch (name editor -> note cell) finalizes
  //    the rename PATCH before opening the note editor, so the delayed blur
  //    commit cannot race the re-render. The reverse switch (note -> name) is
  //    covered by the same await-commit guard in startPeerRename. ──
  const markN = apiCalls.length;
  await T.startPeerRename(P_E);
  await tick(10);
  assert.equal(T.getDraft().renamingPeerId, P_E, "N: row rename editor opens");
  assert.ok(slot.innerHTML.indexOf('data-peer-rename-input="' + P_E + '"') >= 0, "N: row rename input mounted");
  renameInput(P_E).value = "阿边改名";
  await T.startPeerNote(P_E);
  await tick(40);
  assert.equal(T.getDraft().renamingPeerId, "", "N: rename session settled before note opens");
  assert.equal(T.getDraft().noteEditingId, P_E, "N: note editor opens after the rename commit");
  const patchNameN = findCall(callsSince(markN), "/api/super/peers/" + P_E, "PATCH");
  assert.ok(patchNameN, "N: switching away from the name cell saves the rename via PATCH");
  assert.deepEqual(patchNameN.body, { name: "阿边改名" }, "N: rename PATCH body carries the switched name");
  noteInput(P_E).value = "改名后顺便写的备注";
  await T.commitPeerNote(P_E, true);
  await tick(30);
  const patchNoteN = callsSince(markN).filter((c) => c.url === "/api/super/peers/" + P_E && c.method === "PATCH");
  assert.equal(patchNoteN.length, 2, "N: exactly two PATCHes (rename then note)");
  assert.deepEqual(patchNoteN[1].body, { note: "改名后顺便写的备注" }, "N: note PATCH body");
  assert.ok(slot.innerHTML.indexOf("阿边改名") >= 0, "N: row shows the renamed name");
  assert.ok(slot.innerHTML.indexOf("改名后顺便写的备注") >= 0, "N: row shows the new note");

  console.log("OK: v0.3.25 peer bio/note web contracts + VM state machines passed");
})().catch((e) => { console.error("V0325_CONTRACT_FAIL", e && e.stack ? e.stack : e); process.exit(1); });
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("v0325 peer bio/note web VM contracts failed: %v\n%s", err, string(out))
	}
	t.Logf("%s", string(out))
}
