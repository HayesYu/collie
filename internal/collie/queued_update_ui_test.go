package collie

import (
	"path/filepath"
	"testing"
)

// TestQueuedUpdateAndAutoUpdateUIContracts pins the queued-update lifecycle,
// cancel action, reload recovery, restarting auto-reload, message receipt copy
// ("更新重启后处理" / "After update"), and Devices auto-update toggle across
// web/ and docs/demo/ using scalar-only Node assertions.
func TestQueuedUpdateAndAutoUpdateUIContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
(async () => {
  const fs = require("fs");
  const vm = require("vm");
  const assert = require("assert");

  const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
  const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
  const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");
  const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
  const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
  const demoI18nSrc = fs.readFileSync("docs/demo/i18n.js", "utf8");

  assert.equal(i18nSrc, demoI18nSrc, "docs/demo/i18n.js must stay byte-identical to web/i18n.js");

  // ─── A. Static JS & CSS contracts across web/ and docs/demo/ ──────────────
  for (const [label, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
    for (const token of [
      "function syncPendingUpdateFromServer(",
      "async function cancelQueuedUpdate()",
      "async function toggleAutoUpdate(btn)",
      "function updateQueuedLabel(pu)",
      "function updateQueuedNoteText(pu, fallbackVer)",
      'data-update-cancel',
      'data-chp-maint="update-cancel"',
      'data-act="toggle-auto-update"',
      'if (reason === "updating") return tx("collie.msgState.updating"',
      '/api/update/cancel',
    ]) {
      assert.equal(src.includes(token), true, label + " missing token: " + token);
    }
  }
  for (const [label, css] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
    for (const token of [
      ".dev-auto-upd {",
      ".dev-auto-upd-sw {",
      ".update-note.queued {",
      ".chp-pop .chp-maint-update-queued {",
      ".chp-pop .chp-maint-cancel {",
    ]) {
      assert.equal(css.includes(token), true, label + " missing CSS token: " + token);
    }
  }

  // ─── B. Bilingual i18n keys ──────────────────────────────────────────────
  function loadI18n(lang) {
    const store = new Map();
    const doc = {
      documentElement: { lang: "", dataset: {}, setAttribute() {}, getAttribute() { return null; } },
      title: "Collie", querySelectorAll: () => [], querySelector: () => null, getElementById: () => null,
    };
    const win = {
      navigator: { language: lang, languages: [lang] },
      localStorage: {
        getItem: (k) => (store.has(k) ? store.get(k) : null),
        setItem: (k, v) => store.set(k, String(v)),
        removeItem: (k) => store.delete(k),
      },
      document: doc, addEventListener() {}, dispatchEvent() {},
      console, Math, Date, JSON, Set, Map, RegExp, Object, Array, String, Number, Boolean, Error,
      Intl: { DateTimeFormat: function () { return { resolvedOptions: () => ({ locale: lang }) }; } },
    };
    win.window = win; win.globalThis = win;
    vm.runInNewContext(i18nSrc, win, { filename: "web/i18n.js" });
    return win.CollieI18n;
  }

  const I = loadI18n("zh-CN");
  for (const k of [
    "collie.msgState.updating",
    "dev.autoUpdate",
    "dev.autoUpdateTip",
    "dev.autoUpdateOnToast",
    "dev.autoUpdateOffToast",
    "upd.waitingTurn",
    "upd.waitingDream",
    "upd.waitingHandover",
    "upd.waitingConfirm",
    "upd.canceling",
    "upd.canceledToast",
    "upd.queuedNoteTurnDl",
    "upd.queuedNoteTurnReady",
    "upd.queuedNoteBlockedReady",
  ]) {
    assert.equal(Object.prototype.hasOwnProperty.call(I.D.zh, k), true, "missing zh i18n key: " + k);
    assert.equal(Object.prototype.hasOwnProperty.call(I.D.en, k), true, "missing en i18n key: " + k);
  }
  assert.equal(I.D.zh["collie.msgState.updating"], "更新重启后处理");
  assert.equal(I.D.en["collie.msgState.updating"], "After update");

  // ─── C. Behavioral VM simulation with cycle-safe DomNode ─────────────────
  function createHarness(lang, apiHandler) {
    const storage = new Map();
    const els = new Map();
    const toasts = [];
    let reloaded = 0;

    function mkEl(tag, id) {
      const attrs = new Map();
      const classes = new Set();
      const listeners = new Map();
      let _innerHTML = "";
      let _textContent = "";
      let _hidden = false;
      const el = {
        tagName: String(tag || "DIV").toUpperCase(),
        id: id || "",
        title: "",
        dataset: {},
        style: {},
        clientWidth: 600,
        clientHeight: 600,
        scrollHeight: 600,
        scrollTop: 0,
        disabled: false,
        get hidden() { return _hidden; },
        set hidden(v) { _hidden = Boolean(v); },
        get className() { return [...classes].join(" "); },
        set className(v) {
          classes.clear();
          for (const c of String(v || "").split(/\s+/).filter(Boolean)) classes.add(c);
        },
        classList: {
          add: (...cs) => cs.forEach((c) => classes.add(c)),
          remove: (...cs) => cs.forEach((c) => classes.delete(c)),
          toggle: (c, f) => { if (f === undefined) { if (classes.has(c)) classes.delete(c); else classes.add(c); } else if (f) classes.add(c); else classes.delete(c); },
          contains: (c) => classes.has(c),
        },
        get textContent() { return _textContent; },
        set textContent(v) { _textContent = String(v ?? ""); },
        get innerHTML() { return _innerHTML; },
        set innerHTML(v) { _innerHTML = String(v ?? ""); },
        setAttribute(k, v) {
          attrs.set(k, String(v));
          if (k === "class") el.className = v;
          if (k === "title") el.title = String(v);
        },
        getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
        removeAttribute(k) { attrs.delete(k); },
        hasAttribute(k) { return attrs.has(k); },
        addEventListener(type, fn) {
          if (!listeners.has(type)) listeners.set(type, []);
          listeners.get(type).push(fn);
        },
        removeEventListener() {},
        dispatch(type, ev) {
          for (const fn of listeners.get(type) || []) fn(ev);
        },
        append() {}, remove() {}, after() {}, click() {}, focus() {}, blur() {},
        contains() { return false; },
        closest() { return null; },
        getBoundingClientRect() { return { top: 0, bottom: 40, left: 0, right: 300, width: 300, height: 40 }; },
        querySelector(sel) {
          if (!el._qs) el._qs = {};
          if (!el._qs[sel]) el._qs[sel] = mkEl("div", "");
          return el._qs[sel];
        },
        querySelectorAll() { return []; },
      };
      Object.defineProperty(el, "parentNode", { value: null, enumerable: false, configurable: true, writable: true });
      Object.defineProperty(el, "parentElement", { value: null, enumerable: false, configurable: true, writable: true });
      Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + el.tagName + ">", enumerable: false, configurable: true });
      return el;
    }
    const getEl = (sel) => {
      const k = String(sel).replace(/^#/, "");
      if (!els.has(k)) {
        const e = mkEl(k === "update-all-btn" ? "button" : "div", k);
        if (k === "login" || k === "update-all-btn") e.hidden = true;
        els.set(k, e);
      }
      return els.get(k);
    };

    const i18n = loadI18n(lang);
    const doc = {
      documentElement: mkEl("html", ""), body: mkEl("body", ""), title: "Collie", visibilityState: "visible", hidden: false,
      hasFocus: () => true, activeElement: null,
      getElementById: (id) => getEl(id),
      querySelector: (s) => (s === "dialog[open]" ? null : getEl(s)),
      querySelectorAll: () => [],
      createElement: (tag) => mkEl(tag, ""),
      addEventListener() {}, removeEventListener() {},
    };
    doc.documentElement.lang = lang;
    doc.documentElement.style.setProperty = () => {};

    let nextTid = 1;
    const activeTimers = new Set();
    const ctx = {
      console, Math, Date, JSON, Set, Map, RegExp, Object, Array, String, Number, Boolean, Error, DOMException, Promise, Proxy,
      URL, URLSearchParams, encodeURIComponent, decodeURIComponent, queueMicrotask,
      setTimeout: (fn) => {
        const id = nextTid++;
        activeTimers.add(id);
        Promise.resolve().then(() => { if (activeTimers.delete(id)) fn(); });
        return id;
      },
      clearTimeout: (id) => { activeTimers.delete(id); },
      setInterval: () => 1, clearInterval() {},
      requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame() {},
      performance: { now: () => Date.now() },
      navigator: { platform: "Linux", language: lang, languages: [lang], clipboard: { writeText: async () => {} } },
      isSecureContext: false, innerWidth: 1280, innerHeight: 800,
      visualViewport: { height: 800, offsetTop: 0, addEventListener() {} },
      CSS: { escape: (s) => String(s), supports: () => true },
      HTMLDialogElement: { prototype: {} },
      Blob, Uint8Array, TextEncoder, atob, AbortController,
      crypto: { randomUUID: () => "upd-ui-uuid" },
      Event: class Event { constructor(t) { this.type = t; } },
      CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d && d.detail; } },
      location: { origin: "http://127.0.0.1:7788", host: "127.0.0.1:7788", href: "http://127.0.0.1:7788/#/devices", search: "", protocol: "http:", hash: "#/devices", pathname: "/", reload() { reloaded++; } },
      history: { state: null, replaceState() {}, pushState() {}, back() {} },
      document: doc,
      CollieI18n: i18n,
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
      getComputedStyle: () => ({ getPropertyValue: () => "", columnGap: "5px" }),
      addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
      fetch: async (url, init) => {
        const res = await apiHandler(String(url), init || {});
        const status = res.status || 200;
        const body = res.body ?? {};
        return {
          ok: status >= 200 && status < 300,
          status,
          statusText: String(status),
          headers: { get: () => null },
          text: async () => JSON.stringify(body),
          json: async () => body,
        };
      },
    };
    ctx.window = ctx; ctx.globalThis = ctx;

    const marker = "  boot();\n})();";
    const instrumented = appSrc.replace(
      marker,
      "  globalThis.__test = { setView: (v) => { view = v; }, setChpOpen: (o) => { chpOpen = o; }, updateFlow, loadDevices, checkUpdates, runUpdateAll, cancelQueuedUpdate, toggleAutoUpdate, syncPendingUpdateFromServer, renderCollieHeadPop, userQueuedStateLabel };\n})();"
    );
    vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
    return { ctx, getEl, getReloaded: () => reloaded, toasts };
  }

  // C1. Message receipt copy in zh & en for queuedReason="updating".
  const zhH = createHarness("zh-CN", async () => ({ body: {} }));
  assert.equal(zhH.ctx.__test.userQueuedStateLabel("updating"), "更新重启后处理", "zh updating receipt copy");
  const enH = createHarness("en-US", async () => ({ body: {} }));
  assert.equal(enH.ctx.__test.userQueuedStateLabel("updating"), "After update", "en updating receipt copy");

  // C2. 202 Accepted queued update -> Devices card + Header popover -> Cancel -> Reload recovery -> SSE restarting auto-reload.
  let serverVersion = "v0.4.3";
  let serverPending = null;
  let serverAutoUpdate = true;
  const apiCalls = [];

  const h = createHarness("zh-CN", async (url, init) => {
    const method = (init.method || "GET").toUpperCase();
    const body = init.body ? JSON.parse(init.body) : {};
    apiCalls.push(method + " " + url);
    if (url.startsWith("/api/version")) {
      return {
        body: {
          version: serverVersion,
          latest: "v0.4.4",
          outdated: serverVersion === "v0.4.3" ? ["devbox"] : [],
          machines: [{ id: "", name: "devbox", version: serverVersion, local: true, online: true, outdated: serverVersion === "v0.4.3" }],
          auto_update: serverAutoUpdate,
          ...(serverPending ? { pending_update: serverPending } : {}),
        },
      };
    }
    if (url.startsWith("/api/devices")) {
      return {
        body: {
          hub: { name: "devbox", alias: "", home: "/home/u", herdr: true, version: serverVersion, agents: ["claude"] },
          devices: [],
          addresses: ["http://127.0.0.1:7788"],
          latest: "v0.4.4",
          auto_update: serverAutoUpdate,
          ...(serverPending ? { pending_update: serverPending } : {}),
        },
      };
    }
    if (url.startsWith("/api/pair/new")) {
      return { body: { code: "PAIR0001", expires: new Date(Date.now() + 600000).toISOString(), kind: "browser" } };
    }
    if (url.startsWith("/api/pair/status")) {
      return { body: { code: "PAIR0001", kind: "browser", state: "active", expires: new Date(Date.now() + 600000).toISOString() } };
    }
    if (url === "/api/update" && method === "POST") {
      serverPending = { from: "v0.4.3", version: "v0.4.4", source: "manual", state: "queued", reason: "router_turn", download_state: "downloading", router_blocked: false };
      return { status: 202, body: { ok: true, queued: true, from: "v0.4.3", version: "v0.4.4", reason: "router_turn", download_state: "downloading", router_blocked: false } };
    }
    if (url === "/api/update/cancel" && method === "POST") {
      serverPending = null;
      return { body: { ok: true, canceled: true, version: "v0.4.4" } };
    }
    if (url === "/api/super/settings" && method === "POST") {
      if (typeof body.auto_update === "boolean") serverAutoUpdate = body.auto_update;
      return { body: { settings: { auto_update: serverAutoUpdate }, policies: [] } };
    }
    return { body: {} };
  });

  h.ctx.__test.setView("devices");
  await h.ctx.__test.checkUpdates();
  await h.ctx.__test.loadDevices();

  // Default auto-update switch renders on Computers card header with aria-checked="true".
  const initialDevHtml = h.getEl("#devices-body").innerHTML;
  assert.equal(initialDevHtml.includes('data-act="toggle-auto-update"'), true, "Devices page renders auto_update switch");
  assert.equal(initialDevHtml.includes('role="switch" aria-checked="true"'), true, "auto_update switch defaults to aria-checked=true");

  // Toggle auto-update off -> POST /api/super/settings {auto_update:false} -> aria-checked="false".
  await h.ctx.__test.toggleAutoUpdate(null);
  assert.equal(serverAutoUpdate, false, "toggleAutoUpdate persists auto_update=false");
  assert.equal(h.getEl("#devices-body").innerHTML.includes('role="switch" aria-checked="false"'), true, "auto_update switch updates to aria-checked=false");

  // Trigger runUpdateAll -> receives 202 queued -> Devices card + Header popover show 等待本轮结束… + 取消.
  await h.ctx.__test.runUpdateAll();
  assert.equal(h.ctx.__test.updateFlow.phase, "queued", "202 response enters queued phase");
  await h.ctx.__test.loadDevices();
  const queuedDevHtml = h.getEl("#devices-body").innerHTML;
  assert.equal(queuedDevHtml.includes("等待本轮结束…"), true, "Devices card shows 等待本轮结束…");
  assert.equal(queuedDevHtml.includes("data-update-cancel"), true, "Devices card shows cancel button");
  assert.equal(queuedDevHtml.includes("update-note queued"), true, "Devices card renders calm queued note");

  h.ctx.__test.setChpOpen(true);
  h.ctx.__test.renderCollieHeadPop();
  const popHtml = h.getEl("#collie-head-pop").innerHTML;
  assert.equal(popHtml.includes("等待本轮结束…"), true, "Header popover shows 等待本轮结束…");
  assert.equal(popHtml.includes("预下载中"), true, "Header popover shows pre-download state");
  assert.equal(popHtml.includes('data-chp-maint="update-cancel"'), true, "Header popover shows cancel button");

  // Cancel queued update -> POST /api/update/cancel -> restores idle state.
  await h.ctx.__test.cancelQueuedUpdate();
  assert.equal(apiCalls.includes("POST /api/update/cancel"), true, "cancelQueuedUpdate calls POST /api/update/cancel");
  assert.equal(h.ctx.__test.updateFlow.phase, "idle", "cancel resets updateFlow to idle");
  assert.equal(h.getEl("#collie-head-pop").innerHTML.includes('data-chp-maint="update-cancel"'), false, "Header popover hides cancel after canceling");

  // C3. Fresh page reload recovery with router_blocked + ready binary, followed by SSE restarting auto-reload.
  serverPending = { from: "v0.4.3", version: "v0.4.4", source: "manual", state: "queued", reason: "router_blocked", download_state: "ready", router_blocked: true };
  await h.ctx.__test.checkUpdates();
  await h.ctx.__test.loadDevices();
  assert.equal(h.ctx.__test.updateFlow.phase, "queued", "reload recovers queued phase from /api/version");
  assert.equal(h.getEl("#devices-body").innerHTML.includes("等待确认…"), true, "blocked router shows 等待确认…");
  assert.equal(h.getEl("#devices-body").innerHTML.includes("等你确认"), true, "blocked router note prompts 等你确认");
  h.ctx.__test.renderCollieHeadPop();
  assert.equal(h.getEl("#collie-head-pop").innerHTML.includes("等你确认"), true, "Header popover prompts 等你确认 when router blocked");

  // Turn ends -> server broadcasts pending_update state="restarting" and restarts into v0.4.4 -> auto-reloads page!
  serverVersion = "v0.4.4";
  serverPending = { from: "v0.4.3", version: "v0.4.4", source: "manual", state: "restarting", reason: "restarting", download_state: "ready", router_blocked: false };
  h.ctx.__test.syncPendingUpdateFromServer(serverPending, null, { fromSSE: true });
  // Drain microtasks so waitForHubRestartAndReload completes poll & calls location.reload().
  for (let i = 0; i < 15; i++) await Promise.resolve();
  assert.equal(h.getReloaded() >= 1, true, "restarting state automatically reloads page once new version is up");

  console.log("ALL_QUEUED_UPDATE_AND_AUTO_UPDATE_UI_CONTRACTS_OK");
})().catch((err) => { console.error(err); process.exit(1); });
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("queued update UI contract test failed: %v\n%s", err, string(out))
	}
	t.Log(string(out))
}
