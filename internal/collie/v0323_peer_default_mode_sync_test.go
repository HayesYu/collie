package collie

import (
	"path/filepath"
	"testing"
)

// TestWebV0323PeerDefaultModeSync contracts the cross-layer default_mode
// fix:
//   - opening the Collie card echoes GET /api/super/peers default_mode
//     (CLI `peer config --mode propose|notify`) instead of hardcoding advise;
//   - the card-open invite request never carries a mode that would overwrite
//     the persisted peer_card_mode;
//   - changing the default mode persists via POST /api/super/peers/settings
//     before refreshing the card, with a success toast only on full success;
//   - settings failure rolls the optimistic selection back and shows an
//     attn error toast (no false success); card-refresh failure after a
//     successful save also gets an explicit error toast;
//   - refreshPeerModalData re-syncs default_mode changed out-of-band.
func TestWebV0323PeerDefaultModeSync(t *testing.T) {
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();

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
const mock = {
  peers: {
    hub_id: "hub_self_01",
    hub_name: "小屿的边牧",
    enabled: true,
    default_mode: "propose",
    addrs: ["http://127.0.0.1:18788"],
    peers: [],
    blocklist: [],
  },
  settingsFail: false,
  inviteFail: false,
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
  crypto: { randomUUID: () => "v0323-uuid" },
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
      if (mock.settingsFail) return respond({ error: "模拟保存失败：服务暂时不可用" }, 500);
      if (body && body.default_mode) mock.peers.default_mode = body.default_mode;
      if (body && body.hub_name) mock.peers.hub_name = body.hub_name;
      return respond({ ok: true, hub_id: mock.peers.hub_id, hub_name: mock.peers.hub_name, enabled: mock.peers.enabled, default_mode: mock.peers.default_mode, summary: {} });
    }
    if (u === "/api/super/peers/invite" && method === "POST") {
      if (mock.inviteFail) return respond({ error: "模拟名片拉取失败" }, 500);
      const b64 = Buffer.from(JSON.stringify({ h: mock.peers.hub_id, n: mock.peers.hub_name, a: ["127.0.0.1:18788"], t: "card_test_1" })).toString("base64url");
      return respond({
        invite_code: "collie-peer://v2/" + b64,
        join_url: "https://example.invalid/join/#2." + b64,
        hub_id: mock.peers.hub_id, hub_name: mock.peers.hub_name,
        mode: mock.peers.default_mode, addrs: mock.peers.addrs, permanent: true,
      });
    }
    return respond({ ok: true });
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__test = { openPeerModal, getDraft: () => intModalDraft, populatePeerModePopover, refreshPeerModalData };\n})();"
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__test;

const tick = (ms = 25) => new Promise((r) => setTimeout(r, ms));
const toastRecordsSince = (mark) => createdEls.slice(mark).filter((e) => e.dataset && typeof e.dataset.msg === "string")
  .map((e) => ({ cls: e.className || "", msg: e.dataset.msg }));
const seedModeItems = (pop) => {
  const mk = (mode) => { const it = makeEl("pm-item-" + mode); it.dataset.pmPickMode = mode; return it; };
  const items = [mk("advise"), mk("notify"), mk("propose")];
  pop._qsa["[data-pm-pick-mode]"] = items;
  return items;
};

(async () => {
  // ── Scenario 1: CLI-persisted propose is echoed on card open and the
  //    open invite call must not send a mode that overwrites it. ──
  await T.openPeerModal("card", { refresh: true });
  await tick(30);
  assert.equal(getEl("#int-modal").open, true, "peer modal opens");
  assert.equal(T.getDraft().genMode, "propose", "genMode must initialize from data.default_mode (CLI set propose)");
  assert.equal(getEl("#peer-default-mode-label").textContent, "协查并可提议执行", "card default-mode label echoes persisted propose");
  const openInvites = apiCalls.filter((c) => c.url === "/api/super/peers/invite");
  assert.ok(openInvites.length >= 1, "card open fetches the invite card");
  for (const c of openInvites) {
    assert.ok(!Object.prototype.hasOwnProperty.call(c.body || {}, "mode"), "open invite must not carry hardcoded mode, got body=" + JSON.stringify(c.body));
  }
  assert.ok(!apiCalls.some((c) => c.url === "/api/super/peers/settings"), "plain card open must not call settings");
  assert.equal(mock.peers.default_mode, "propose", "server-side default_mode stays propose after opening the card");

  // Popover renders with the persisted mode selected.
  const pop = getEl("#peer-mode-popover");
  seedModeItems(pop);
  T.populatePeerModePopover({ kind: "default", triggerEl: getEl("#peer-default-mode-btn") });
  const proposeTag = pop.innerHTML.match(/<button[^>]*data-pm-pick-mode="propose"[^>]*>/)[0];
  assert.ok(proposeTag.includes("is-selected") && proposeTag.includes('aria-checked="true"'), "propose is marked selected in the popover: " + proposeTag);

  // ── Scenario 2: explicit switch to notify persists via settings, then
  //    refreshes the card; success toast only after both succeed. ──
  const items2 = pop._qsa["[data-pm-pick-mode]"];
  const callsMark2 = apiCalls.length;
  const toastMark2 = createdEls.length;
  items2[1].dispatch("click"); // notify
  await tick(40);
  assert.equal(T.getDraft().genMode, "notify", "draft genMode becomes notify after the settings save");
  assert.equal(getEl("#peer-default-mode-label").textContent, "只留便签，不唤醒 Collie", "label updates to notify");
  const calls2 = apiCalls.slice(callsMark2);
  const setCall2 = calls2.find((c) => c.url === "/api/super/peers/settings");
  assert.ok(setCall2 && setCall2.body && setCall2.body.default_mode === "notify", "switch POSTs /settings with default_mode=notify");
  const setIdx2 = apiCalls.indexOf(setCall2);
  const inviteAfter2 = apiCalls.slice(setIdx2 + 1).filter((c) => c.url === "/api/super/peers/invite");
  assert.ok(inviteAfter2.length >= 1, "card is refreshed after settings persistence");
  assert.ok(inviteAfter2.every((c) => !Object.prototype.hasOwnProperty.call(c.body || {}, "mode")), "post-switch invite carries no mode");
  assert.equal(mock.peers.default_mode, "notify", "mock hub persisted notify");
  const toasts2 = toastRecordsSince(toastMark2);
  assert.ok(toasts2.some((t) => t.msg.includes("默认接待方式已设为") && t.msg.includes("只留便签")), "success toast names the new mode: " + JSON.stringify(toasts2));
  assert.ok(!toasts2.some((t) => t.cls.includes("attn")), "successful switch must not raise an attn toast");

  // ── Scenario 3: settings POST fails -> rollback + attn error toast,
  //    no success toast and no card refresh. ──
  mock.settingsFail = true;
  const items3 = seedModeItems(pop);
  T.populatePeerModePopover({ kind: "default", triggerEl: getEl("#peer-default-mode-btn") });
  const callsMark3 = apiCalls.length;
  const toastMark3 = createdEls.length;
  items3[2].dispatch("click"); // propose
  await tick(40);
  assert.equal(T.getDraft().genMode, "notify", "failed settings save rolls optimistic mode back to previous (notify)");
  assert.equal(getEl("#peer-default-mode-label").textContent, "只留便签，不唤醒 Collie", "label rolls back after save failure");
  const calls3 = apiCalls.slice(callsMark3);
  const failSet3 = calls3.find((c) => c.url === "/api/super/peers/settings");
  assert.ok(failSet3 && failSet3.body && failSet3.body.default_mode === "propose", "failed switch attempted settings default_mode=propose");
  const failIdx3 = apiCalls.indexOf(failSet3);
  assert.ok(!apiCalls.slice(failIdx3 + 1).some((c) => c.url === "/api/super/peers/invite"), "no card refresh after a failed persistence call");
  const toasts3 = toastRecordsSince(toastMark3);
  assert.ok(toasts3.some((t) => t.cls.includes("attn") && t.msg.includes("模拟保存失败")), "attn toast surfaces the server error: " + JSON.stringify(toasts3));
  assert.ok(!toasts3.some((t) => t.msg.includes("默认接待方式已设为")), "no success toast when settings save fails");
  mock.settingsFail = false;

  // ── Scenario 4: settings succeeds but card refresh fails -> explicit
  //    card-refresh error toast, still no false success toast. ──
  mock.inviteFail = true;
  const items4 = seedModeItems(pop);
  T.populatePeerModePopover({ kind: "default", triggerEl: getEl("#peer-default-mode-btn") });
  const toastMark4 = createdEls.length;
  items4[0].dispatch("click"); // advise
  await tick(40);
  assert.equal(T.getDraft().genMode, "advise", "mode stays at the persisted new value when only the card refresh fails");
  const toasts4 = toastRecordsSince(toastMark4);
  assert.ok(toasts4.some((t) => t.cls.includes("attn") && t.msg.includes("名片刷新失败")), "card-refresh failure shows explicit error: " + JSON.stringify(toasts4));
  assert.ok(!toasts4.some((t) => t.msg.includes("默认接待方式已设为")), "no success toast when card refresh fails");
  mock.inviteFail = false;

  // ── Scenario 5: out-of-band CLI change (GET payload default_mode flips)
  //    is synced by refreshPeerModalData via the widened signature. ──
  mock.peers.default_mode = "propose";
  await T.refreshPeerModalData();
  await tick(25);
  assert.equal(T.getDraft().genMode, "propose", "refreshPeerModalData syncs an externally changed default_mode");
  assert.equal(getEl("#peer-default-mode-label").textContent, "协查并可提议执行", "label re-syncs to externally set propose");

  console.log("OK: v0.3.23 peer default_mode sync contracts passed");
})().catch((e) => { console.error(e); process.exit(1); });
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("v0.3.23 peer default_mode sync tests failed: %v\n%s", err, string(out))
	}
	t.Logf("%s", string(out))
}
