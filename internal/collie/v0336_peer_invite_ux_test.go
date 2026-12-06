package collie

import (
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestV0336PeerInviteCommandExtractBackend(t *testing.T) {
	t.Parallel()
	v2Raw, err := json.Marshal(peerInviteCompactV2{
		H: "hub_fwd01",
		N: "Sam's Collie",
		A: []string{"198.51.100.15:7788"},
		T: "TOK_V2_FWD",
	})
	if err != nil {
		t.Fatal(err)
	}
	b64V2 := base64.RawURLEncoding.EncodeToString(v2Raw)
	wantV2 := peerInvitePrefixV2 + b64V2

	v1Raw, err := json.Marshal(PeerInvitePayload{
		V:       1,
		Code:    "TOK_V1_FWD",
		HubID:   "hub_fwd02",
		HubName: "Alex's Collie",
		Addrs:   []string{"http://198.51.100.16:7788"},
	})
	if err != nil {
		t.Fatal(err)
	}
	b64V1 := base64.RawURLEncoding.EncodeToString(v1Raw)
	wantV1 := peerInvitePrefix + b64V1

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"zh command v2", "帮我加这个好狗友：" + wantV2, wantV2},
		{"en command v2", "Add this Collie pal for me: " + wantV2, wantV2},
		{"zh command v1", "帮我加这个好狗友：" + wantV1, wantV1},
		{"en command v1", "Add this Collie pal for me: " + wantV1, wantV1},
		{"join link v2", peerJoinBaseURL + "2." + b64V2, wantV2},
		{"join link v1", peerJoinBaseURL + b64V1, wantV1},
	}
	for _, tc := range cases {
		if got := extractPeerInvite(tc.in); got != tc.want {
			t.Errorf("%s: extractPeerInvite(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestV0336JoinPagePortForwardFallbackAndHTTPClipboard(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const html = fs.readFileSync("docs/join/index.html", "utf8");
for (const id of [
  "fallback-details",
  "fallback-summary",
  "fallback-summary-text",
  "fallback-desc",
  "fallback-prompt-preview",
  "copy-prompt-btn",
  "copy-prompt-text",
  "copy-link-btn",
  "copy-link-text",
  "fallback-copy-code-btn",
  "fallback-copy-code-text",
  "fallback-custom-btn",
  "probe-copy-prompt-btn",
  "probe-copy-prompt-text",
  "probe-copy-link-btn",
  "probe-copy-link-text",
]) {
  assert.ok(html.includes('id="' + id + '"'), "join page must include #" + id);
}
assert.ok(
  html.indexOf('id="probe-copy-prompt-btn"') < html.indexOf('id="copy-install-btn"'),
  "port-forwarding / remote recovery option must come ahead of installer in #probe-guide"
);

const scripts = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)];
const mainSrc = scripts[scripts.length - 1][1];
const i18nById = new Map();
for (const tagMatch of html.matchAll(/<[a-zA-Z][^>]*>/g)) {
  const tag = tagMatch[0];
  const idMatch = tag.match(/\bid="([^"]+)"/);
  const keyMatch = tag.match(/\bdata-i18n="([a-z0-9_]+)"/);
  if (idMatch && keyMatch) i18nById.set(idMatch[1], keyMatch[1]);
}

function runJoin({
  hash = "",
  lang = "zh-CN",
  origin = "https://lihuanyu0w0.github.io",
  pathname = "/collie/join/",
  isSecureContext = true,
  hasClipboardApi = true,
  clipboardFail = false,
  execCopyOk = true,
  userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/128.0.0.0 Safari/537.36",
  maxTouchPoints = 0,
  reachable = [],
} = {}) {
  const storage = new Map();
  function makeClassList() {
    const set = new Set();
    return {
      add: (...cs) => cs.forEach((c) => c && set.add(c)),
      remove: (...cs) => cs.forEach((c) => set.delete(c)),
      toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
      contains: (c) => set.has(c),
    };
  }
  let activeEl = null;
  function makeEl(id = "", tagName = "DIV") {
    const listeners = new Map(), attrs = new Map();
    let popOpen = false;
    const el = {
      id, tagName, value: "", textContent: "", innerHTML: "", placeholder: "", content: "light dark",
      hidden: false, disabled: false, checked: false, open: false, className: "", dataset: {},
      children: [], classList: makeClassList(), style: {}, _focusCount: 0, _selectCount: 0,
      addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
      removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
      dispatch(type, ev = {}) { (listeners.get(type) || []).forEach((fn) => fn(ev)); },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.get(k) ?? ""; },
      removeAttribute(k) { attrs.delete(k); },
      setCustomValidity(m) { el._validity = m; },
      matches(sel) { return sel === ":popover-open" ? popOpen : false; },
      showPopover() { popOpen = true; },
      hidePopover() { popOpen = false; },
      contains() { return false; },
      append(...nodes) {
        for (const n of nodes) {
          el.children.push(n);
          el.textContent += typeof n === "string" ? n : (n.textContent || "");
        }
      },
      focus() { el._focusCount++; activeEl = el; },
      select() { el._selectCount++; },
      setSelectionRange() {},
      remove() { const idx = body.children.indexOf(el); if (idx >= 0) body.children.splice(idx, 1); },
    };
    for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
    Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
    return el;
  }
  const byId = new Map();
  const getEl = (id) => { if (!byId.has(id)) byId.set(id, makeEl(id)); return byId.get(id); };
  const body = makeEl("body", "BODY");
  const radios = [
    Object.assign(getEl("mode-node"), { name: "hub_mode", value: "node", checked: true }),
    Object.assign(getEl("mode-hub"), { name: "hub_mode", value: "hub", checked: false }),
    Object.assign(getEl("mode-pwa"), { name: "hub_mode", value: "pwa", checked: false }),
    Object.assign(getEl("mode-custom"), { name: "hub_mode", value: "custom", checked: false }),
  ];
  const metaScheme = makeEl("meta-scheme");
  let asyncClipCalls = 0;
  let execCopyCalls = 0;
  let copiedText = "";
  const timerQueue = [];
  let timerSeq = 1;
  const reachableHosts = new Set((reachable || []).map((r) => String(r).replace(/^https?:\/\//, "").replace(/\/+$/, "")));
  const probeCalls = [];

  const doc = {
    title: "",
    hidden: false,
    get activeElement() { return activeEl; },
    set activeElement(v) { activeEl = v; },
    documentElement: makeEl("html", "HTML"),
    body,
    createElement: (tag) => makeEl("", String(tag).toUpperCase()),
    createTextNode: (txt) => ({ textContent: String(txt) }),
    getElementById: (id) => getEl(id),
    querySelector: (sel) => (sel.includes("color-scheme") ? metaScheme : null),
    querySelectorAll: (sel) => {
      if (sel.includes("hub_mode")) return radios;
      if (sel.includes("data-i18n-placeholder")) return [];
      if (sel.includes("data-i18n")) {
        return [...i18nById.entries()].map(([id, key]) => {
          const el = getEl(id);
          el.dataset.i18n = key;
          return el;
        });
      }
      return [];
    },
    addEventListener() {},
    removeEventListener() {},
    execCommand(cmd) {
      if (cmd === "copy") {
        execCopyCalls++;
        if (!execCopyOk) return false;
        const ta = body.children.find((c) => c.tagName === "TEXTAREA");
        if (ta) copiedText = ta.value;
        return true;
      }
      return false;
    },
  };
  const nav = {
    language: lang,
    userAgent,
    maxTouchPoints,
  };
  if (hasClipboardApi) {
    nav.clipboard = {
      writeText: async (txt) => {
        asyncClipCalls++;
        if (clipboardFail) throw new Error("denied");
        copiedText = txt;
      },
    };
  }
  const ctx = {
    console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, Object, Array, Number, String, Boolean,
    Uint8Array, TextDecoder, atob, encodeURIComponent, decodeURIComponent,
    isSecureContext,
    setTimeout: (fn) => { const id = timerSeq++; timerQueue.push({ id, fn }); return id; },
    clearTimeout: (id) => { const i = timerQueue.findIndex((t) => t.id === id); if (i >= 0) timerQueue.splice(i, 1); },
    setInterval: () => 1, clearInterval() {},
    requestAnimationFrame: (fn) => { fn(); return 1; },
    document: doc,
    location: { hash, origin, pathname, href: (origin === "null" ? "file:///join/index.html" : origin + pathname) + hash },
    navigator: nav,
    fetch: async (url) => {
      probeCalls.push(String(url));
      const host = new URL(String(url)).host;
      if (reachableHosts.has(host)) return { type: "opaque", ok: true, status: 0 };
      throw new TypeError("ECONNREFUSED " + host);
    },
    AbortController: class { constructor() { this.signal = { aborted: false }; } abort() { this.signal.aborted = true; } },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    matchMedia: () => ({ matches: false }),
    addEventListener() {},
    removeEventListener() {},
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;
  const instrumented = mainSrc.replace(
    "syncFromHash();\n})();",
    "syncFromHash();\nglobalThis.__J = { buildInviteLink, buildCollieAddPrompt, getState: () => cardState, getMode: () => selectedMode, COPY };\n})();"
  );
  vm.runInNewContext(instrumented, ctx, { filename: "docs/join/index.html" });
  return {
    ctx, getEl, storage, probeCalls,
    getCopied: () => copiedText,
    getCounts: () => ({ asyncClipCalls, execCopyCalls }),
    flushTimers: () => { const q = timerQueue.splice(0, timerQueue.length); q.forEach((t) => t.fn()); },
    J: ctx.__J,
  };
}

const v2Obj = { h: "hub_portfwd", n: "Sam 的 Collie", a: ["198.51.100.22:7788"], t: "TOK_PFWD" };
const v2B64 = Buffer.from(JSON.stringify(v2Obj)).toString("base64url");
const canonicalV2 = "collie-peer://v2/" + v2B64;
const joinLinkV2 = "https://lihuanyu0w0.github.io/collie/join/#2." + v2B64;

(async () => {
  const tick = () => new Promise((r) => setTimeout(r, 15));

  // 1) Desktop fallback disclosure: prompt preview + copy prompt/link/code + port-forward custom jump
  const desk = runJoin({ hash: "#2." + v2B64, lang: "zh-CN", reachable: ["127.0.0.1:17790"] });
  assert.equal(desk.getEl("fallback-summary-text").textContent, "没跳过去 / 用端口转发打开 Collie？");
  assert.equal(desk.getEl("fallback-prompt-preview").textContent, "帮我加这个好狗友：" + canonicalV2);
  assert.equal(desk.getEl("fallback-custom-btn").hidden, false);

  desk.getEl("copy-prompt-btn").dispatch("click");
  await tick();
  assert.equal(desk.getCopied(), "帮我加这个好狗友：" + canonicalV2);
  assert.equal(desk.getEl("copy-prompt-text").textContent, "已复制口令");
  assert.ok(desk.getEl("copy-prompt-btn").classList.contains("done"));
  assert.equal(desk.getEl("join-toast").hidden, false);

  // Switch language to English while copy-prompt is flashing, then flush timer -> restores English label!
  desk.getEl("lang-toggle").dispatch("click");
  assert.equal(desk.getEl("fallback-prompt-preview").textContent, "Add this Collie pal for me: " + canonicalV2);
  desk.flushTimers();
  assert.equal(desk.getEl("copy-prompt-text").textContent, "Copy command for Collie");

  desk.getEl("copy-link-btn").dispatch("click");
  await tick();
  assert.equal(desk.getCopied(), joinLinkV2);
  assert.equal(desk.getEl("copy-link-text").textContent, "Invite link copied");

  desk.getEl("fallback-copy-code-btn").dispatch("click");
  await tick();
  assert.equal(desk.getCopied(), canonicalV2);

  // Clicking "Set forwarded / custom Collie URL" opens #addr-details in custom mode, then 127.0.0.1:17790 probes & jumps!
  desk.getEl("fallback-custom-btn").dispatch("click");
  assert.equal(desk.getEl("addr-details").open, true);
  assert.equal(desk.J.getMode(), "custom");
  desk.getEl("hub-url").value = "127.0.0.1:17790";
  desk.getEl("save-custom-btn").dispatch("click");
  desk.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  await tick();
  assert.equal(
    desk.ctx.location.href,
    "http://127.0.0.1:17790/?peer_invite=" + encodeURIComponent(canonicalV2),
    "port-forwarded 127.0.0.1:17790 must probe & jump cleanly"
  );

  // 2) Probe miss guide: copy command & copy link buttons work right inside #probe-guide
  const miss = runJoin({ hash: "#2." + v2B64, lang: "zh-CN", reachable: [] });
  miss.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  await tick();
  assert.equal(miss.getEl("probe-guide").hidden, false);
  miss.getEl("probe-copy-prompt-btn").dispatch("click");
  await tick();
  assert.equal(miss.getCopied(), "帮我加这个好狗友：" + canonicalV2);
  assert.equal(miss.getEl("probe-copy-prompt-text").textContent, "已复制口令");
  miss.getEl("probe-copy-link-btn").dispatch("click");
  await tick();
  assert.equal(miss.getCopied(), joinLinkV2);
  assert.equal(miss.getEl("probe-copy-link-text").textContent, "已复制链接");
  miss.flushTimers();
  assert.equal(miss.getEl("probe-copy-prompt-text").textContent, "复制给 Collie 的口令");
  assert.equal(miss.getEl("probe-copy-link-text").textContent, "复制邀请链接");

  // 3) Plain HTTP (isSecureContext=false): skips async clipboard synchronously, uses execCommand, restores focus
  const httpRun = runJoin({
    hash: "#2." + v2B64,
    lang: "zh-CN",
    origin: "http://192.168.1.9:8080",
    pathname: "/join/",
    isSecureContext: false,
    hasClipboardApi: true,
    execCopyOk: true,
  });
  const btn = httpRun.getEl("copy-prompt-btn");
  btn.focus();
  btn.dispatch("click");
  await tick();
  assert.equal(httpRun.getCounts().asyncClipCalls, 0, "plain HTTP must bypass navigator.clipboard without awaiting");
  assert.equal(httpRun.getCounts().execCopyCalls, 1, "plain HTTP must fall back synchronously to execCommand(copy)");
  assert.equal(httpRun.getCopied(), "帮我加这个好狗友：" + canonicalV2);
  assert.equal(httpRun.ctx.document.activeElement, btn, "legacyCopyText must restore previous focus");

  // 4) Plain HTTP + execCommand blocked: reveals selectable manual fallback input with exact failed payload
  const blocked = runJoin({
    hash: "#2." + v2B64,
    lang: "zh-CN",
    isSecureContext: false,
    hasClipboardApi: false,
    execCopyOk: false,
  });
  blocked.getEl("copy-prompt-btn").dispatch("click");
  await tick();
  assert.equal(blocked.getEl("mobile-copy-guide").hidden, false);
  assert.equal(blocked.getEl("mobile-copy-guide").classList.contains("is-err"), true);
  assert.equal(blocked.getEl("mobile-copy-fallback-code").hidden, false);
  assert.equal(blocked.getEl("mobile-copy-fallback-code").value, "帮我加这个好狗友：" + canonicalV2);

  blocked.getEl("copy-link-btn").dispatch("click");
  await tick();
  assert.equal(blocked.getEl("mobile-copy-fallback-code").value, joinLinkV2);

  // 5) Mobile client: shows tailored mobile fallback disclosure, hides desktop custom-url link, copies command cleanly
  const mob = runJoin({
    hash: "#2." + v2B64,
    lang: "zh-CN",
    userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1",
  });
  assert.equal(mob.getEl("fallback-summary-text").textContent, "复制给 Collie 的口令或邀请链接");
  assert.equal(mob.getEl("fallback-custom-btn").hidden, true);
  mob.getEl("copy-prompt-btn").dispatch("click");
  await tick();
  assert.equal(mob.getCopied(), "帮我加这个好狗友：" + canonicalV2);
  assert.equal(mob.getEl("mobile-copy-guide").hidden, false);
  assert.ok(mob.getEl("mobile-copy-guide-text").textContent.includes("对话框"), "mobile prompt copy guide explains sending in Collie chat");

  // 6) file:// opaque origin falls back to canonical public join base URL
  const localFile = runJoin({ hash: "#2." + v2B64, origin: "null", pathname: "/join/index.html" });
  assert.equal(localFile.J.buildInviteLink(localFile.J.getState()), joinLinkV2);

  console.log("OK: all v0.3.36 join page port-forwarding & HTTP clipboard contracts passed");
})().catch((e) => { console.error(e); process.exit(1); });
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("v0.3.36 join page contracts failed: %v\n%s", err, string(out))
	}
}

func TestV0336WebPeerRevokedRepairAndCommandContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const demoI18nSrc = fs.readFileSync("docs/demo/i18n.js", "utf8");

assert.equal(i18nSrc, demoI18nSrc, "docs/demo/i18n.js must stay byte-identical to web/i18n.js");
for (const k of [
  "peer.cmdText",
  "peer.copyCmdBtn",
  "peer.copiedCmdBtn",
  "peer.copiedCmd",
  "peer.repairCopyCmdBtn",
  "peer.repairCopyCmdTitle",
  "peer.repairCopyCmdOk",
  "peer.openCardResetMenu",
  "peer.openCardResetShort",
  "peer.histRevokedHint",
  "peer.advCmd",
  "peer.copyInviteFailOpenCard",
]) {
  assert.equal(i18nSrc.split('"' + k + '":').length - 1, 2, "key must exist in both zh & en: " + k);
}
for (const marker of [".pm-hist-repair {", ".pm-hist-repair-acts {"]) {
  assert.ok(cssSrc.includes(marker) && demoCssSrc.includes(marker), "web/demo CSS missing " + marker);
}
for (const marker of ["data-peer-ov-repair-cmd", "data-peer-hist-repair", "peer-adv-copy-cmd", "copy-repair-cmd", "open-card-reset"]) {
  assert.ok(appSrc.includes(marker) && demoAppSrc.includes(marker), "web/demo app.js missing " + marker);
}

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
    scrollWidth: 400, clientWidth: 400, offsetWidth: 120, offsetHeight: 32, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {},
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
      set transform(v) { styles.set("transform", String(v)); },
      get transform() { return styles.get("transform") || ""; },
    },
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, preventDefault() {}, stopPropagation() {}, ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    querySelector(sel) {
      if (Object.prototype.hasOwnProperty.call(el._qs, sel)) return el._qs[sel];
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
    showPopover() { popOpen = true; },
    hidePopover() { popOpen = false; },
    closest() { return null; }, contains() { return false; },
    append() {}, remove() {}, after() {}, focus() {}, select() {}, click() {}, scrollIntoView() {},
    showModal() { el.open = true; }, close() { el.open = false; },
    getBoundingClientRect() { return { top: 0, bottom: 40, left: 0, right: 300, width: 300, height: 40 }; },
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
getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");

const storage = new Map();
let copiedText = "";
let clipboardFail = false;
let execCopyOk = true;
let inviteCalls = 0;

const payloadObj = { h: "hub_me01", n: "我的边牧", a: ["198.51.100.30:7788"], t: "REPAIR_TOK_01" };
const b64V2 = Buffer.from(JSON.stringify(payloadObj)).toString("base64url");
const canonicalV2 = "collie-peer://v2/" + b64V2;
const joinUrlV2 = "https://lihuanyu0w0.github.io/collie/join/#2." + b64V2;

const mockPeers = {
  hub_id: "hub_me01",
  hub_name: "我的边牧",
  enabled: true,
  addrs: ["http://198.51.100.30:7788"],
  peers: [
    { id: "pal_rev", name: "Sam 的边牧", mode: "advise", status: "revoked_by_peer", primary_addr: "http://198.51.100.9:7788" },
    { id: "pal_ok", name: "Alex 的边牧", mode: "advise", status: "active", primary_addr: "http://198.51.100.8:7788" },
  ],
  blocklist: [],
};

const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  activeElement: null,
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => makeEl(tag),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener() {}, removeEventListener() {},
  execCommand: () => execCopyOk,
};
const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/auto", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/auto", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: {
    platform: "MacIntel",
    language: "zh-CN",
    languages: ["zh-CN", "zh"],
    clipboard: {
      writeText: async (t) => {
        if (clipboardFail) throw new Error("denied");
        copiedText = t;
      },
    },
  },
  isSecureContext: true, innerWidth: 1280, innerHeight: 860,
  visualViewport: { height: 860, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: {} },
  HTMLElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "v0336-uuid" },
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
  fetch: async (url) => {
    const u = String(url);
    const okJson = (o) => ({ ok: true, status: 200, text: async () => JSON.stringify(o), json: async () => o });
    if (u === "/api/super/peers") return okJson(mockPeers);
    if (u === "/api/super/peers/invite") {
      inviteCalls++;
      return okJson({
        invite_code: canonicalV2,
        join_url: joinUrlV2,
        hub_id: mockPeers.hub_id,
        hub_name: mockPeers.hub_name,
        mode: "advise",
        addrs: mockPeers.addrs,
        permanent: true,
      });
    }
    if (u.startsWith("/api/super/peers/pal_rev/messages")) {
      return okJson({ peer: mockPeers.peers[0], messages: [], total: 0, has_more: false });
    }
    if (u.startsWith("/api/super/peers/pal_ok/messages")) {
      return okJson({ peer: mockPeers.peers[1], messages: [], total: 0, has_more: false });
    }
    return okJson({ ok: true });
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;
vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });

const marker = "  boot();\n})();";
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__T = { setPeers: (p) => { peersPayload = p; }, peerCommandText, extractPeerInviteCode, parsePeerInviteClient, integrationsHTML, copyMyPeerInviteForRepair, openPeerModal, openPeerHistoryModal, populatePeerActionPopover, getDraft: () => intModalDraft, openPeerCardForRepair, peerErrorText, peerAddrsLoopbackOnly };\n})();"
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__T;
T.setPeers(mockPeers);

(async () => {
  const tick = () => new Promise((r) => setTimeout(r, 15));

  // 1) Natural-language command round-trips cleanly through extractPeerInviteCode & parsePeerInviteClient
  const zhCmd = T.peerCommandText({ invite_code: canonicalV2 });
  assert.equal(zhCmd, "帮我加这个好狗友：" + canonicalV2);
  assert.equal(T.extractPeerInviteCode(zhCmd), canonicalV2);
  assert.equal(T.parsePeerInviteClient(zhCmd, "hub_other")?.ok, true);

  // 2) Overview card renders both command copy & link copy for revoked_by_peer rows
  const intHtml = T.integrationsHTML({ integrations: [], notify: {}, hook_key: "k" }, mockPeers, { plugins: [] });
  assert.ok(intHtml.includes('data-peer-ov-repair-cmd="pal_rev"'), "overview revoked row exposes one-click command copy");
  assert.ok(intHtml.includes('data-peer-ov-repair="pal_rev"'), "overview revoked row keeps invite link repair CTA");

  // 3) First repair command copy fetches invite once & caches it; second call reuses cache with 0 network calls
  const fakeBtn = makeEl("ov-cmd-btn");
  fakeBtn._qs["span"] = null;
  fakeBtn.textContent = "复制口令";
  await T.copyMyPeerInviteForRepair("Sam 的边牧", fakeBtn, null, { mode: "command" });
  assert.equal(inviteCalls, 1);
  assert.equal(copiedText, "帮我加这个好狗友：" + canonicalV2);
  assert.equal(fakeBtn.textContent, "已复制口令");

  copiedText = "";
  await T.copyMyPeerInviteForRepair("Sam 的边牧", fakeBtn, null, { mode: "link" });
  assert.equal(inviteCalls, 1, "subsequent repair copy must hit cachedPeerInvite synchronously without extra fetch");
  assert.ok(copiedText.includes(joinUrlV2));

  // 4) Action popover for revoked peer includes copy-repair-cmd and open-card-reset
  await T.openPeerModal("friends");
  await tick();
  T.populatePeerActionPopover("pal_rev");
  const popHtml = getEl("#peer-action-popover").innerHTML;
  assert.ok(popHtml.includes('data-pm-act="copy-repair-cmd"') && popHtml.includes("复制重配口令"));
  assert.ok(popHtml.includes('data-pm-act="open-card-reset"') && popHtml.includes("查看名片 / 重置邀请"));

  // Active peer popover must NOT show revoked-only actions
  T.populatePeerActionPopover("pal_ok");
  assert.equal(getEl("#peer-action-popover").innerHTML.includes("copy-repair-cmd"), false);

  // 5) Revoked peer correspondence history renders quiet borderless repair strip; active peer does not
  await T.openPeerHistoryModal("pal_rev");
  await tick();
  const revHistHtml = getEl("#peer-history-slot").innerHTML;
  assert.ok(revHistHtml.includes("pm-hist-repair") && revHistHtml.includes('data-peer-hist-repair="command"') && revHistHtml.includes("data-peer-hist-card"));

  await T.openPeerHistoryModal("pal_ok");
  await tick();
  assert.equal(getEl("#peer-history-slot").innerHTML.includes("pm-hist-repair"), false, "active peer history must stay clean");

  // 6) Clipboard failure during repair gracefully opens Collie Card tab with #peer-adv-details expanded
  clipboardFail = true;
  execCopyOk = false;
  await T.openPeerModal("friends");
  await tick();
  getEl("#peer-adv-details").open = false;
  await T.copyMyPeerInviteForRepair("Sam 的边牧", null, T.getDraft(), { mode: "command" });
  await tick();
  assert.equal(T.getDraft().tab, "card", "clipboard failure must open Card tab so user can copy manually");
  assert.equal(getEl("#peer-adv-details").open, true, "advanced details expanded to expose code/command/reset immediately");
  assert.equal(getEl("#peer-adv-cmd").textContent, "帮我加这个好狗友：" + canonicalV2);

  // 7) Loopback-only cards are detected and backend error codes map to clear,
  //    localized guidance (never the misleading self-add message).
  assert.equal(T.peerAddrsLoopbackOnly(["http://127.0.0.1:7788", "http://localhost:7788"]), true);
  assert.equal(T.peerAddrsLoopbackOnly(["http://127.0.0.1:7788", "http://198.51.100.30:7788"]), false);
  assert.ok(T.peerErrorText({ code: "peer_loopback_only_generate", message: "raw" }).startsWith("当前 Hub 只有回环地址"));
  assert.ok(T.peerErrorText({ code: "peer_loopback_card", message: "raw" }).startsWith("这张名片只包含本机回环地址"));
  assert.ok(!T.peerErrorText({ code: "peer_loopback_card", message: "raw" }).includes("不能添加自己的 Collie"));
  assert.equal(T.peerErrorText({ message: "其他错误" }), "其他错误", "unknown errors keep the server message");

  // 8) English parity for command text + loopback guidance
  ctx.CollieI18n.setLang("en");
  assert.equal(T.peerCommandText({ invite_code: canonicalV2 }), "Add this Collie pal for me: " + canonicalV2);
  assert.ok(T.peerErrorText({ code: "peer_loopback_only_generate", message: "raw" }).includes("only has loopback addresses"));
  assert.ok(T.peerErrorText({ code: "peer_loopback_card", message: "raw" }).includes("connects back to your own Collie"));

  console.log("OK: all v0.3.36 web peer revoked repair & command contracts passed");
})().catch((e) => { console.error(e); process.exit(1); });
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("v0.3.36 web peer repair contracts failed: %v\n%s", err, string(out))
	}
}
