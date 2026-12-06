package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestTopbarEffortPickerContracts covers the thinking-effort switcher added to
// the Collie header popover: it reuses the shared effortsFor catalog helper,
// renders nothing for engines/models without effort levels, marks the saved
// router_effort as pressed, and saves picks through POST /api/super/settings.
func TestTopbarEffortPickerContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
const fs = require("node:fs");
const vm = require("node:vm");
const assert = require("node:assert/strict");
const bundle = require("./scripts/web-bundle.cjs");

const appSrc = bundle.readWebAppJS();
const cssSrc = bundle.readWebAppCSS(".");

// ─── 1. Source contracts ─────────────────────────────────────────────
assert.ok(appSrc.includes("pop-sec-effort"), "popover must contain the effort section");
assert.ok(appSrc.includes("data-pick-effort"), "effort options must carry data-pick-effort");
assert.ok(appSrc.includes("effortsFor(info, kindKey, checkedId)"), "effort choices must reuse effortsFor(info, kindKey, checkedId)");
assert.ok(/chpPickEffort\(pickEff\.dataset\.pickEffort \|\| ""\)/.test(appSrc), "click delegation must route data-pick-effort to chpPickEffort");
assert.ok(appSrc.includes("router_effort: next"), "effort save must POST router_effort through /api/super/settings");
assert.ok(cssSrc.includes(".chp-pop .pop-sec-effort"), "effort section must have popover-scoped CSS");
assert.ok(cssSrc.includes('.chp-pop .eff-opt[aria-pressed="true"]'), "selected effort pill must have a pressed style");

// ─── 2. Runtime harness over the real bundled app ────────────────────
function makeClassList() {
  const set = new Set();
  return {
    add: (...cs) => cs.forEach((c) => c && set.add(c)),
    remove: (...cs) => cs.forEach((c) => set.delete(c)),
    toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
    contains: (c) => set.has(c),
  };
}
function makeEl(id = "", tagName = "DIV") {
  const listeners = new Map(), attrs = new Map(), styles = new Map();
  let _innerHTML = "";
  const el = {
    id, tagName, value: "", textContent: "",
    get innerHTML() { return _innerHTML; },
    set innerHTML(v) { _innerHTML = String(v); },
    hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
    className: "", title: "", href: "",
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    dataset: {}, classList: makeClassList(), children: [], selectedOptions: [], options: [],
    scrollTop: 0, scrollHeight: 400, clientHeight: 400, scrollWidth: 400, clientWidth: 400,
    offsetWidth: 320, offsetHeight: 42, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {}, _popoverOpen: false,
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (l) listeners.set(type, l.filter((f) => f !== fn)); },
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath: () => [el], ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === "title") el.title = String(v); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; }, contains(n) { return n === el; },
    append(...ns) { for (const n of ns) if (n && typeof n === "object") { n.parentNode = el; el.children.push(n); } },
    appendChild(c) { c.parentNode = el; el.children.push(c); return c; },
    remove() {}, after() {}, focus() { el._focused = true; }, blur() {}, click() {}, scrollIntoView() {},
    showPopover() { el._popoverOpen = true; }, hidePopover() { el._popoverOpen = false; },
    matches(sel) { return sel === ":popover-open" ? el._popoverOpen : false; },
    getBoundingClientRect() { return { top: 9, bottom: 51, left: 8, right: 192, width: 184, height: 42 }; },
  };
  for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
  return el;
}
function okJSON(data) {
  return { ok: true, status: 200, headers: { get: () => null }, text: async () => JSON.stringify(data), json: async () => data };
}

const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const src = bundle.readWebAsset("web/app.js");
const bySel = new Map();
function getEl(sel) {
  if (!bySel.has(sel)) {
    const el = makeEl(sel);
    el.parentElement = makeEl(sel + ":parent");
    bySel.set(sel, el);
  }
  return bySel.get(sel);
}
for (const [f, inp] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"]]) {
  const fm = getEl(f);
  fm._qs["textarea"] = getEl(inp);
  fm._qs[".send"] = makeEl(f + " .send");
  fm._qs[".files"] = makeEl(f + " .files");
  fm._qs[".attach"] = makeEl(f + " .attach");
  fm._qs['input[type="file"]'] = makeEl(f + " input[type=file]");
}
getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");

const storage = new Map();
const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  activeElement: null,
  hidden: false,
  hasFocus: () => true,
  ariaNotify() {},
  createElement: (tag) => makeEl(tag, tag.toUpperCase()),
  createDocumentFragment: () => makeEl("frag", "FRAGMENT"),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener() {}, removeEventListener() {},
};
const winListeners = new Map();
const settingsPosts = [];
let currentSettings = {
  router_kind: "claude",
  router_model: "claude-sonnet-4-6",
  router_effort: "medium",
};
let catalogs = {};
const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { platform: "Linux", language: "zh-CN", languages: ["zh-CN"], clipboard: { writeText: async () => {} } },
  isSecureContext: true, innerWidth: 1440, innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: {} },
  HTMLElement: { prototype: { showPopover() {} } },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "effort-uuid" }, performance: { now: () => 1000 },
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  localStorage: {
    getItem: (k) => (storage.has(k) ? storage.get(k) : null),
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k),
  },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  Intl: { DateTimeFormat: function () { return { resolvedOptions: () => ({ locale: "zh-CN" }) }; } },
  addEventListener(type, fn) { if (!winListeners.has(type)) winListeners.set(type, []); winListeners.get(type).push(fn); },
  removeEventListener() {},
  dispatchEvent(ev) { for (const fn of [...(winListeners.get(ev.type) || [])]) fn(ev); },
  fetch: async (url, opts) => {
    const u = String(url);
    if (u === "/api/super/settings") {
      if (opts && String(opts.method || "GET").toUpperCase() === "POST") {
        const body = JSON.parse(opts.body || "{}");
        settingsPosts.push({ url: u, method: "POST", body });
        if (body && body.settings && typeof body.settings === "object") {
          currentSettings = { ...currentSettings, ...body.settings };
        }
        return okJSON({ settings: currentSettings, policies: [] });
      }
      return okJSON({ settings: currentSettings, policies: [] });
    }
    if (u.startsWith("/api/models?")) {
      const kind = new URL(u, "http://127.0.0.1").searchParams.get("kind") || "";
      if (catalogs[kind]) return okJSON(catalogs[kind]);
      return okJSON({ kind, default: "", models: [], efforts: [] });
    }
    if (u === "/api/super/engines") return okJSON({ engines: [{ kind: "claude", label: "Claude" }, { kind: "cursor", label: "Cursor" }] });
    return okJSON({ ok: true });
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const marker = "  boot();\n})();";
const instrumented = src.replace(
  marker,
  "  globalThis.__test = {" +
  " renderCollieHeadPop, chpPickEffort," +
  " setSup: (s) => { sup = normSup(s); chpPopSig = ''; }," +
  " getRouter: () => sup.router," +
  " setSettings: (s) => { chpSyncSettingsBase(s, sup.router); chpPopSig = ''; }," +
  " getSettings: () => chpSettingsBase," +
  " setCatalog: (kind, info) => { const k = chpKindKey(kind); chpModelsKind = k; chpModelsInfo = info; modelInfoResolved[k + '@'] = info; chpPopSig = ''; }," +
  " setLang: (l) => CollieI18n.setLang(l)," +
  " };\n})();",
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });

const T = ctx.__test;
const pop = getEl("#collie-head-pop");
T.setLang("zh");

const claudeRouter = { alive: true, kind: "claude", model: "claude-sonnet-4-6", effort: "medium", status: "idle", context: 20 };
const claudeCatalog = {
  kind: "claude",
  default: "claude-sonnet-4-6",
  models: [{ id: "claude-sonnet-4-6", label: "Claude Sonnet 4.6" }],
  efforts: ["low", "medium", "high", "xhigh", "max"],
};

T.setSup({ router: claudeRouter, workers: [] });
T.setCatalog("claude", claudeCatalog);
T.setSettings({ router_kind: "claude", router_model: "claude-sonnet-4-6", router_effort: "medium" });
T.renderCollieHeadPop();
let html = pop.innerHTML;
assert.ok(html.includes("思考强度"), "popover renders the effort section label");
assert.ok(html.includes('class="eff-seg"'), "effort options live in a compact segmented row");
for (const val of ["", "low", "medium", "high", "xhigh", "max"]) {
  assert.ok(html.includes('data-pick-effort="' + val + '"'), "effort option missing: " + (val || "default"));
}
assert.ok(html.includes('aria-pressed="true" data-pick-effort="medium"'), "saved router_effort is highlighted");
assert.ok(html.includes('aria-pressed="false" data-pick-effort=""'), "default pill is not highlighted when an effort is saved");
assert.ok(html.includes(">高<") && html.includes(">默认<"), "effort labels use EFFORT_LABEL/i18n copy");

// Empty router_effort highlights 默认; an effort unsupported by the current model
// also falls back to 默认 instead of leaving nothing pressed.
T.setSettings({ router_kind: "claude", router_model: "claude-sonnet-4-6", router_effort: "" });
T.renderCollieHeadPop();
html = pop.innerHTML;
assert.ok(html.includes('aria-pressed="true" data-pick-effort=""'), "empty router_effort highlights 默认");
T.setSettings({ router_kind: "claude", router_model: "claude-sonnet-4-6", router_effort: "ultra" });
T.renderCollieHeadPop();
html = pop.innerHTML;
assert.ok(html.includes('aria-pressed="true" data-pick-effort=""'), "unsupported router_effort falls back to 默认");

// Cursor and effort-suffixed agy models expose no effort levels -> no section.
T.setSup({ router: { alive: true, kind: "cursor", model: "cursor-x", effort: "", status: "idle", context: 20 }, workers: [] });
T.setCatalog("cursor", { kind: "cursor", default: "cursor-x", models: [{ id: "cursor-x", label: "Cursor X" }], efforts: ["low", "high"] });
T.setSettings({ router_kind: "cursor", router_model: "cursor-x", router_effort: "" });
T.renderCollieHeadPop();
assert.ok(!pop.innerHTML.includes("data-pick-effort"), "cursor hides the effort section");

T.setSup({ router: { alive: true, kind: "agy", model: "gemini-4-pro-high", effort: "", status: "idle", context: 20 }, workers: [] });
T.setCatalog("agy", { kind: "agy", default: "gemini-4-pro-high", models: [{ id: "gemini-4-pro-high", label: "Gemini 4 Pro (High)" }], efforts: ["low", "high"] });
T.setSettings({ router_kind: "antigravity", router_model: "gemini-4-pro-high", router_effort: "" });
T.renderCollieHeadPop();
assert.ok(!pop.innerHTML.includes("data-pick-effort"), "effort-suffixed agy model hides the effort section");

// Clicking an effort pill (chpPickEffort) saves router_effort via POST /api/super/settings.
(async () => {
  T.setSup({ router: claudeRouter, workers: [] });
  T.setCatalog("claude", claudeCatalog);
  T.setSettings({ router_kind: "claude", router_model: "claude-sonnet-4-6", router_effort: "medium" });
  T.renderCollieHeadPop();

  const before = settingsPosts.length;
  await T.chpPickEffort("high");
  assert.equal(settingsPosts.length, before + 1, "effort pick must issue exactly one settings POST");
  const post = settingsPosts[settingsPosts.length - 1];
  assert.equal(post.url, "/api/super/settings");
  assert.equal(post.method, "POST");
  assert.equal(post.body.settings.router_effort, "high", "POST body must carry the picked router_effort");
  assert.equal(post.body.settings.router_model, "claude-sonnet-4-6", "effort save must preserve the model");
  assert.equal(T.getSettings().router_effort, "high", "local settings base must reflect the new effort");
  assert.equal(T.getRouter().pending, true, "a live router marks the effort change pending until idle");
  T.renderCollieHeadPop();
  assert.ok(pop.innerHTML.includes('aria-pressed="true" data-pick-effort="high"'), "re-render highlights the saved effort");

  console.log("topbar effort picker contracts ok");
})().then(
  () => {},
  (err) => { console.error(err); process.exit(1); },
);
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("topbar effort picker contract test failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	t.Logf("%s", strings.TrimSpace(string(out)))
}
