package collie

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestJoinPageV1V2AndPWAContracts(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const html = fs.readFileSync("docs/join/index.html", "utf8");

// Static privacy & zero-outbound invariants
assert.ok(html.includes('name="referrer" content="no-referrer"'), "must set no-referrer");
assert.ok(html.includes("collie-join-hub-url"), "must remember Hub URL in localStorage");
assert.ok(html.includes("http://127.0.0.1:17788"), "must include local Node proxy preset");
assert.ok(html.includes("http://127.0.0.1:7788"), "must include local Hub preset");
assert.ok(html.includes("http://your-hub:7788"), "must include neutral custom placeholder");
assert.ok(html.includes("web+collie://"), "must integrate web+collie:// PWA protocol");
// Privacy contract (refined for the probe-first fix): the page may only probe
// the standard loopback Collie presets via a short no-cors fetch / icon
// channel. XHR and WebSocket stay forbidden, no fetch may target a hard-coded
// remote URL, and the failure guide must ship the official installer + exits.
assert.ok(!/XMLHttpRequest|new WebSocket/.test(html), "join page must never use XMLHttpRequest or WebSocket");
assert.ok(html.includes('mode: "no-cors"'), "local probe must use no-cors fetch");
assert.ok(!html.includes('redirect: "manual"'), "probe fetch must not set redirect:manual (Chromium fails no-cors+manual before sending)");
assert.ok(html.includes("PROBE_TIMEOUT_MS = 700"), "probe timeout must stay within the 500-800ms budget");
assert.ok(!/fetch\(\s*["']https?:\/\//.test(html), "probe fetch must target computed loopback bases, never hard-coded remote URLs");
assert.ok(html.includes("curl -fsSL https://lihuanyu0w0.github.io/collie/install.sh | sh"), "guide must include the official one-line installer");
assert.ok(html.includes('<a class="probe-home-link" href="../"'), "install exit must link to the official site via ../");
for (const probeId of ["probe-guide", "probe-retry-btn", "probe-custom-btn", "probe-copy-code-btn", "probe-fallback-btn", "copy-install-btn", "install-cmd", "probe-fallback-host"]) {
  assert.ok(html.includes('id="' + probeId + '"'), "probe guide must contain #" + probeId);
}
// At phone width the install row stacks; the code block must reclaim full
// width instead of keeping the row-layout width:0 flex trick (which rendered
// the command one character per line at 390px).
assert.ok(html.includes("@media (max-width: 520px)") && html.includes(".install-cmd { flex: none; width: 100%; }"), "mobile media query must give the install command full width when stacked");

// Extract main inline script (last <script>...</script>)
const scripts = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)];
assert.ok(scripts.length >= 2, "expected FOUC theme script + main script");
const mainSrc = scripts[scripts.length - 1][1];

// Map id -> data-i18n key for tags carrying both, so the VM harness's
// querySelectorAll("[data-i18n]") populates the same cached stub elements
// that getElementById returns (the harness stubs the DOM rather than parsing).
const i18nById = new Map();
for (const tagMatch of html.matchAll(/<[a-zA-Z][^>]*>/g)) {
  const tag = tagMatch[0];
  const idMatch = tag.match(/\bid="([^"]+)"/);
  const keyMatch = tag.match(/\bdata-i18n="([a-z0-9_]+)"/);
  if (idMatch && keyMatch) i18nById.set(idMatch[1], keyMatch[1]);
}

function runJoinPage({ hash = "", savedHub = null, lang = "zh-CN", userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/128.0.0.0 Safari/537.36", maxTouchPoints = 0, clipboardFail = false, execCopyOk = true, reachable = [] } = {}) {
  const storage = new Map();
  if (savedHub !== null) storage.set("collie-join-hub-url", savedHub);

  function makeClassList() {
    const set = new Set();
    return {
      add: (...cs) => cs.forEach((c) => c && set.add(c)),
      remove: (...cs) => cs.forEach((c) => set.delete(c)),
      toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
      contains: (c) => set.has(c),
    };
  }
  function makeEl(id = "") {
    const listeners = new Map(), attrs = new Map();
    let popOpen = false;
    const el = {
      id, tagName: "DIV", value: "", textContent: "", innerHTML: "", placeholder: "", content: "light dark",
      hidden: false, disabled: false, checked: false, open: false, className: "", dataset: {},
      children: [], classList: makeClassList(), style: {},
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
      focus() {}, select() {}, setSelectionRange() {}, remove() {},
    };
    return el;
  }

  const byId = new Map();
  function getEl(id) {
    if (!byId.has(id)) byId.set(id, makeEl(id));
    return byId.get(id);
  }
  const radios = [
    Object.assign(getEl("mode-node"), { name: "hub_mode", value: "node", checked: true }),
    Object.assign(getEl("mode-hub"), { name: "hub_mode", value: "hub", checked: false }),
    Object.assign(getEl("mode-pwa"), { name: "hub_mode", value: "pwa", checked: false }),
    Object.assign(getEl("mode-custom"), { name: "hub_mode", value: "custom", checked: false }),
  ];
  const metaScheme = makeEl("meta-scheme");
  metaScheme.content = "light dark";
  const winListeners = new Map();
  const docListeners = new Map();
  let clipboardText = "";

  // Configurable loopback probe fake. reachable lists host:port strings that
  // answer the no-cors probe (e.g. "127.0.0.1:17788"); every other host
  // rejects like ECONNREFUSED. The returned Set is mutable so a test can flip
  // reachability between the first submit and the Recheck retry.
  const probeCalls = [];
  const reachableHosts = new Set((reachable || []).map((r) => String(r).replace(/^https?:\/\//, "").replace(/\/+$/, "")));
  const fakeFetch = async (url, opts) => {
    probeCalls.push({ url: String(url), mode: opts && opts.mode, cache: opts && opts.cache, redirect: opts && opts.redirect });
    let host = "";
    try { host = new URL(String(url)).host; } catch { host = ""; }
    if (reachableHosts.has(host)) return { type: "opaque", ok: true, status: 0 };
    const err = new Error("probe fetch failed: ECONNREFUSED " + host);
    err.name = "TypeError";
    err.cause = { code: "ECONNREFUSED" };
    throw err;
  };
  class FakeAbortController {
    constructor() { this.signal = { aborted: false }; }
    abort() { this.signal.aborted = true; }
  }

  // Controllable timer queue: the page's setTimeout calls are recorded instead
  // of dropped, and a test can flush the pending restore callbacks (e.g. the
  // 2200ms copy-done label restore) deterministically.
  const timerQueue = [];
  let timerSeq = 1;

  const ctx = {
    console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, Object, Array, Number, String, Boolean,
    Uint8Array, TextDecoder, atob, encodeURIComponent, decodeURIComponent,
    setTimeout: (fn) => { const id = timerSeq++; timerQueue.push({ id, fn }); return id; },
    clearTimeout: (id) => { const i = timerQueue.findIndex((t) => t.id === id); if (i >= 0) timerQueue.splice(i, 1); },
    setInterval: () => 1, clearInterval() {},
    requestAnimationFrame: (fn) => { fn(); return 1; },
    document: {
      title: "",
      hidden: false,
      activeElement: null,
      documentElement: makeEl("html"),
      body: makeEl("body"),
      createElement: (tag) => makeEl(tag),
      createTextNode: (txt) => ({ textContent: String(txt) }),
      getElementById: (id) => getEl(id),
      querySelector: (sel) => (sel.includes("color-scheme") ? metaScheme : null),
      querySelectorAll: (sel) => {
        if (sel.includes('hub_mode')) return radios;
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
      addEventListener(type, fn) { if (!docListeners.has(type)) docListeners.set(type, []); docListeners.get(type).push(fn); },
      removeEventListener() {},
      execCommand() { return execCopyOk; },
    },
    location: {
      hash,
      origin: "https://lihuanyu0w0.github.io",
      pathname: "/collie/join/",
      href: "https://lihuanyu0w0.github.io/collie/join/" + hash,
    },
    navigator: {
      language: lang,
      userAgent,
      maxTouchPoints,
      clipboard: {
        writeText: async (txt) => {
          if (clipboardFail) throw new Error("denied");
          clipboardText = txt;
        },
      },
    },
    fetch: fakeFetch,
    AbortController: FakeAbortController,
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    matchMedia: () => ({ matches: false }),
    addEventListener(type, fn) { if (!winListeners.has(type)) winListeners.set(type, []); winListeners.get(type).push(fn); },
    removeEventListener() {},
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;

  const instrumented = mainSrc.replace(
    "syncFromHash();\n})();",
    "syncFromHash();\nglobalThis.__join = { getState: () => cardState, getMode: () => selectedMode, isMobileClient, detectMobileClient, extractInviteFromInput, parseCardFromHash, buildPwaLaunchUrl, buildHttpLaunchUrl, normalizeUserHubUrl, COPY, INSTALL_CMD, PROBE_TIMEOUT_MS, isLoopbackUrl, localProbeCandidates, probeLocalBase, probeLocalCandidates, launchLocalWithProbe, showProbeGuide, hideProbeGuide };\n})();"
  );
  vm.runInNewContext(instrumented, ctx, { filename: "docs/join/index.html" });

  return {
    ctx,
    getEl,
    storage,
    winListeners,
    getClipboard: () => clipboardText,
    flushTimers: () => { const pending = timerQueue.splice(0, timerQueue.length); for (const t of pending) t.fn(); },
    probe: { calls: probeCalls, reachable: reachableHosts },
    J: ctx.__join,
  };
}

// 1) Compact v2 permanent card (#2.<b64>): auto http:// prefix + https:// preserved + web+collie://join/2.<b64> + collie-peer://v2/<b64>
const v2Obj = {
  h: "hub_demo002",
  n: "Alex 的 Collie",
  a: ["198.51.100.12:7788", "[2001:db8::12]:7788", "https://collie.example.com"],
  t: "TOKEN_V2_DEMO",
};
const v2B64 = Buffer.from(JSON.stringify(v2Obj)).toString("base64url");
const runV2 = runJoinPage({ hash: "#2." + v2B64 });
const stV2 = runV2.J.getState();
assert.equal(stV2.status, "permanent");
assert.equal(stV2.version, 2);
assert.equal(stV2.hashPayload, "2." + v2B64);
assert.equal(stV2.inviteCode, "collie-peer://v2/" + v2B64);
assert.deepEqual(stV2.payload.addrs, [
  "http://198.51.100.12:7788",
  "http://[2001:db8::12]:7788",
  "https://collie.example.com",
]);
assert.equal(runV2.J.buildPwaLaunchUrl(stV2), "web+collie://join/2." + v2B64);
assert.equal(runV2.getEl("card-title").textContent, "Alex 的 Collie 邀请你成为好狗友");
assert.equal(runV2.ctx.document.title, "Alex 的 Collie · Collie 好狗友邀请");
assert.equal(runV2.getEl("meta-hub-id").textContent, "hub_demo002");
assert.equal(runV2.getEl("open-section").hidden, false);
assert.equal(runV2.getEl("mode-node").checked, true, "default preset should be local Node proxy 127.0.0.1:17788");
assert.equal(runV2.getEl("custom-wrap").hidden, true, "custom input must remain hidden by default");

// Submitting the default desktop form now enters the probe-first flow
// synchronously: the primary button shows its spinner and is disabled while
// the local ports are checked. The async hit/jump and miss/guide outcomes are
// asserted in section 6 below (this runV2 harness defaults to a fail-closed
// probe fake, so its continuation settles as a miss during later flushes).
runV2.getEl("hub-form").dispatch("submit", { preventDefault() {} });
assert.equal(runV2.getEl("open-btn").classList.contains("is-probing"), true, "primary button gets is-probing while probes run");
assert.equal(runV2.getEl("open-btn").disabled, true, "primary button is disabled during probe");
assert.equal(runV2.getEl("open-btn-text").textContent, "正在探测本机 Collie…", "probing label uses zh probe_checking");

// Copy invite code copies collie-peer://v2/<b64>
runV2.getEl("copy-code-btn").dispatch("click");
assert.equal(runV2.getClipboard(), "collie-peer://v2/" + v2B64);

// Direct PWA launch sets location.href to web+collie://join/2.<b64> and persists web+collie:// upon window blur handoff
const runPwa = runJoinPage({ hash: "#2." + v2B64 });
runPwa.getEl("pwa-direct-btn").dispatch("click");
assert.equal(runPwa.ctx.location.href, "web+collie://join/2." + v2B64);
assert.equal(runPwa.storage.get("collie-join-hub-url"), undefined, "do not persist PWA before handoff confirmation");
(runPwa.winListeners.get("blur") || []).forEach((fn) => fn());
assert.equal(runPwa.storage.get("collie-join-hub-url"), "web+collie://", "persist web+collie:// after handoff");
assert.equal(runPwa.getEl("mode-pwa").checked, true);
assert.equal(runPwa.getEl("pwa-quick-row").hidden, true);

// 2) v2 one-time invite (k: "once", e: future) & expired v2 invite
const v2OnceObj = { h: "hub_once01", n: "Sam", a: ["203.0.113.8:7788"], t: "ONCE_TOK", k: "once", e: Math.floor(Date.now() / 1000) + 600 };
const v2OnceB64 = Buffer.from(JSON.stringify(v2OnceObj)).toString("base64url");
const runOnce = runJoinPage({ hash: "#collie-peer://v2/" + v2OnceB64 });
assert.equal(runOnce.J.getState().status, "legacy");
assert.equal(runOnce.J.getState().kind, "once");
assert.equal(runOnce.getEl("status-note").hidden, false);

const v2ExpObj = { h: "hub_exp01", n: "Sam", a: ["203.0.113.8:7788"], t: "EXP_TOK", k: "once", e: Math.floor(Date.now() / 1000) - 60 };
const v2ExpB64 = Buffer.from(JSON.stringify(v2ExpObj)).toString("base64url");
const runExp = runJoinPage({ hash: "#2." + v2ExpB64 });
assert.equal(runExp.J.getState().status, "expired");
assert.equal(runExp.getEl("card-sub").textContent, "该邀请已过期，请让对方分享长期有效的 Collie 名片链接。");
assert.equal(runExp.getEl("open-section").hidden, true);
assert.equal(runExp.getEl("manual-box").hidden, false);

const runInvZh = runJoinPage({ hash: "#invalid-card", lang: "zh-CN" });
assert.equal(runInvZh.J.getState().status, "invalid");
assert.equal(runInvZh.getEl("card-title").textContent, "无法读取这张 Collie 名片");

const runInvEn = runJoinPage({ hash: "#invalid-card", lang: "en-US" });
assert.equal(runInvEn.J.getState().status, "invalid");
assert.equal(runInvEn.getEl("card-title").textContent, "Couldn't read this Collie Card");

// 3) Legacy v1 permanent card (#<v1b64>) stays 100% compatible
const v1Obj = { v: 1, code: "PERMCARD_V1", hub_id: "hub_v1_001", hub_name: "Alice's Collie", addrs: ["http://198.51.100.20:7788"] };
const v1B64 = Buffer.from(JSON.stringify(v1Obj)).toString("base64url");
const runV1 = runJoinPage({ hash: "#" + v1B64, savedHub: "web+collie://", lang: "en-US" });
const stV1 = runV1.J.getState();
assert.equal(stV1.status, "permanent");
assert.equal(stV1.version, 1);
assert.equal(stV1.hashPayload, v1B64);
assert.equal(stV1.inviteCode, "collie-peer://v1/" + v1B64);
assert.equal(runV1.getEl("card-title").textContent, "Alice's Collie invites you to become pals");
assert.equal(runV1.ctx.document.title, "Alice's Collie · Collie Pal Invite");
assert.equal(runV1.getEl("mode-pwa").checked, true, "remembered web+collie:// restores pwa mode");
assert.equal(runV1.getEl("pwa-quick-row").hidden, true);
runV1.getEl("hub-form").dispatch("submit", { preventDefault() {} });
assert.equal(runV1.ctx.location.href, "web+collie://join/" + v1B64);

// 4) Extraction handles v2 share copy, web+collie://join/2.<b64>, ?peer_invite=, and v1 variants
assert.deepEqual(runV2.J.extractInviteFromInput("https://lihuanyu0w0.github.io/collie/join/#2." + v2B64), { ver: 2, b64: v2B64 });
assert.deepEqual(runV2.J.extractInviteFromInput("web+collie://join/2." + v2B64), { ver: 2, b64: v2B64 });
assert.deepEqual(runV2.J.extractInviteFromInput("collie-peer://v2/" + v2B64), { ver: 2, b64: v2B64 });
assert.deepEqual(runV2.J.extractInviteFromInput("http://127.0.0.1:17788/?peer_invite=" + encodeURIComponent("collie-peer://v2/" + v2B64)), { ver: 2, b64: v2B64 });
assert.deepEqual(runV2.J.extractInviteFromInput("https://lihuanyu0w0.github.io/collie/join/#" + v1B64), { ver: 1, b64: v1B64 });
assert.deepEqual(runV2.J.extractInviteFromInput("collie-peer://v1/" + v1B64), { ver: 1, b64: v1B64 });

// 5) Mobile UX (iPhone Safari / in-app WebView / Android / iPadOS) without saved custom URL:
//    - Hides desktop 127.0.0.1 presets & web+collie:// quick launch
//    - Never selects web+collie:// even if stale localStorage had it
//    - Primary CTA copies raw invite code & opens clear toast + inline guidance
//    - Saving custom LAN/Tailscale URL switches seamlessly to direct http(s) launch
(async () => {
  const iPhoneLarkUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 Lark/7.20";
  const androidWechatUA = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/126.0.0.0 Mobile Safari/537.36 MicroMessenger/8.0";
  const iPadDesktopUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15";

  // 5a) Fresh mobile visit (even with stale web+collie:// in localStorage) defaults to mobile_copy
  const runMob = runJoinPage({ hash: "#2." + v2B64, savedHub: "web+collie://", lang: "zh-CN", userAgent: iPhoneLarkUA });
  assert.equal(runMob.J.isMobileClient, true);
  assert.equal(runMob.J.getMode(), "mobile_copy", "mobile must ignore stale web+collie:// and default to copy-first");
  assert.equal(runMob.getEl("addr-presets-desktop").hidden, true, "desktop presets must be hidden on mobile");
  assert.equal(runMob.getEl("pwa-quick-row").hidden, true, "web+collie:// quick row must be hidden on mobile");
  assert.equal(runMob.getEl("mode-pwa").checked, false, "mobile must never check web+collie://");
  assert.equal(runMob.getEl("copy-code-btn").hidden, true, "duplicate secondary copy button hidden in copy-first mode");
  assert.equal(runMob.getEl("open-btn").classList.contains("is-copy-primary"), true);
  assert.equal(runMob.getEl("open-btn-text").textContent, "复制邀请码，去 Collie 粘贴");
  assert.equal(runMob.getEl("addr-switch-text").textContent, "填写我的局域网 / Tailscale 地址直达");
  assert.equal(runMob.getEl("custom-wrap").hidden, false, "custom URL input ready inside collapsible disclosure");

  // Submitting in mobile_copy mode copies invite code without navigating away
  const origHref = runMob.ctx.location.href;
  runMob.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(runMob.ctx.location.href, origHref, "mobile copy primary CTA must NOT navigate to web+collie://");
  assert.equal(runMob.getClipboard(), "collie-peer://v2/" + v2B64);
  assert.equal(runMob.getEl("join-toast").hidden, false, "mobile copy shows toast guidance");
  assert.ok(runMob.getEl("join-toast-msg").textContent.includes("狗友"), "toast guides back to Collie peer modal");
  assert.equal(runMob.getEl("mobile-copy-guide").hidden, false, "inline copy guide remains visible");

  // Rejects web+collie:// and 127.0.0.1 / [::1] in mobile custom URL input, and accepts bracketed IPv6 literals
  assert.equal(runMob.J.normalizeUserHubUrl("web+collie://").ok, false, "mobile rejects web+collie://");
  assert.equal(runMob.J.normalizeUserHubUrl("http://127.0.0.1:7788").ok, false, "mobile rejects 127.0.0.1");
  assert.equal(runMob.J.normalizeUserHubUrl("http://[::1]:7788").ok, false, "mobile rejects [::1]");
  assert.deepEqual(runMob.J.normalizeUserHubUrl("[2001:db8::42]:7788"), { ok: true, normalized: "http://[2001:db8::42]:7788" }, "mobile accepts bracketed IPv6 literal");

  // Saving LAN/Tailscale URL remembers it & transitions live to direct http(s) launch + secondary copy button
  runMob.getEl("hub-url").value = "192.168.1.42:7788";
  runMob.getEl("save-custom-btn").dispatch("click");
  assert.equal(runMob.storage.get("collie-join-hub-url"), "http://192.168.1.42:7788");
  assert.equal(runMob.J.getMode(), "custom");
  assert.equal(runMob.getEl("open-btn").classList.contains("is-copy-primary"), false);
  assert.equal(runMob.getEl("open-btn-text").textContent, "在我的 Collie 中打开");
  assert.equal(runMob.getEl("copy-code-btn").hidden, false, "secondary copy button appears once custom URL is saved");
  assert.equal(runMob.getEl("clear-custom-btn").hidden, false, "clear saved URL button visible on mobile custom mode");
  runMob.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  assert.equal(
    runMob.ctx.location.href,
    "http://192.168.1.42:7788/?peer_invite=" + encodeURIComponent("collie-peer://v2/" + v2B64)
  );

  // Clearing saved custom URL returns cleanly to copy-first mode
  runMob.getEl("clear-custom-btn").dispatch("click");
  assert.equal(runMob.storage.get("collie-join-hub-url"), undefined);
  assert.equal(runMob.J.getMode(), "mobile_copy");
  assert.equal(runMob.getEl("open-btn-text").textContent, "复制邀请码，去 Collie 粘贴");
  assert.equal(runMob.getEl("copy-code-btn").hidden, true);

  // 5b) Mobile with remembered custom HTTPS URL (English)
  const runMobSaved = runJoinPage({ hash: "#2." + v2B64, savedHub: "https://collie.example.com", lang: "en-US", userAgent: androidWechatUA });
  assert.equal(runMobSaved.J.isMobileClient, true);
  assert.equal(runMobSaved.J.getMode(), "custom");
  assert.equal(runMobSaved.getEl("open-btn-text").textContent, "Open in my Collie");
  assert.equal(runMobSaved.getEl("copy-code-btn").hidden, false);
  assert.equal(runMobSaved.getEl("pwa-quick-row").hidden, true);
  runMobSaved.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  assert.equal(
    runMobSaved.ctx.location.href,
    "https://collie.example.com/?peer_invite=" + encodeURIComponent("collie-peer://v2/" + v2B64)
  );

  // 5c) iPadOS desktop-UA with multi-touch detected as mobile; macOS with 0 touch points stays desktop
  const runIpad = runJoinPage({ hash: "#2." + v2B64, userAgent: iPadDesktopUA, maxTouchPoints: 5, lang: "en-US" });
  assert.equal(runIpad.J.isMobileClient, true, "iPadOS desktop UA + touchPoints>1 must be treated as mobile");
  assert.equal(runIpad.getEl("open-btn-text").textContent, "Copy invite code & paste in Collie");
  assert.equal(runV2.J.isMobileClient, false, "macOS desktop with 0 touchPoints stays desktop");

  // 5d) Clipboard write failure shows selectable fallback code input
  const runFail = runJoinPage({ hash: "#2." + v2B64, userAgent: iPhoneLarkUA, clipboardFail: true, execCopyOk: false });
  runFail.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(runFail.getEl("mobile-copy-guide").classList.contains("is-err"), true);
  assert.equal(runFail.getEl("mobile-copy-fallback-code").hidden, false);
  assert.equal(runFail.getEl("mobile-copy-fallback-code").value, "collie-peer://v2/" + v2B64);

  // 6) Probe-first desktop launch (task #t16469): never blind-jump a dead
  //    loopback port. Concurrent no-cors probes of the selected port and the
  //    other preset; first answer wins; a miss expands the in-place bilingual
  //    guide with the install / remote / explicit-fallback exits.
  const flushProbe = () => new Promise((r) => setTimeout(r, 20));
  const inviteV2 = "collie-peer://v2/" + v2B64;
  const launch17788 = "http://127.0.0.1:17788/?peer_invite=" + encodeURIComponent(inviteV2);
  const launch7788 = "http://127.0.0.1:7788/?peer_invite=" + encodeURIComponent(inviteV2);

  // 6a) Preferred 17788 answers → smooth jump carrying the invite; both
  //     preset ports were probed with no-cors; spinner/guide cleaned up and
  //     the hit port persisted as the node preset.
  const runHit = runJoinPage({ hash: "#2." + v2B64, lang: "en-US", reachable: ["127.0.0.1:17788"] });
  runHit.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  assert.equal(runHit.getEl("open-btn").classList.contains("is-probing"), true, "spinner shown while probing");
  await flushProbe();
  assert.equal(runHit.ctx.location.href, launch17788, "probe hit on 17788 must jump with the invite");
  assert.equal(runHit.probe.calls.length, 2, "default node mode probes exactly [17788 preferred, 7788]");
  assert.ok(runHit.probe.calls.some((c) => c.url === "http://127.0.0.1:17788/?collie_probe=1"), "probe URL for 17788");
  assert.ok(runHit.probe.calls.some((c) => c.url === "http://127.0.0.1:7788/?collie_probe=1"), "probe URL for 7788");
  assert.ok(runHit.probe.calls.every((c) => c.mode === "no-cors" && c.cache === "no-store" && c.redirect !== "manual"), "probes use no-cors/no-store and must not force redirect:manual (Chromium rejects the no-cors+manual combo before dispatch)");
  assert.equal(runHit.getEl("probe-guide").hidden, true, "guide stays hidden on probe hit");
  assert.equal(runHit.getEl("open-btn").classList.contains("is-probing"), false, "spinner cleared after probe");
  assert.equal(runHit.getEl("open-btn").disabled, false, "button re-enabled after probe");
  assert.equal(runHit.getEl("open-btn-text").textContent, "Open in my Collie & Request", "primary label restored after probe");
  assert.equal(runHit.storage.get("collie-join-hub-url"), "http://127.0.0.1:17788", "hit node port persisted");
  assert.equal(runHit.J.getMode(), "node");

  // 6b) Only the Hub preset 7788 answers (node proxy absent) → auto-switch,
  //     persist hub mode and jump to 7788 with the same invite.
  const runHub = runJoinPage({ hash: "#2." + v2B64, lang: "en-US", reachable: ["127.0.0.1:7788"] });
  runHub.getEl("mode-hub").checked = true;
  runHub.getEl("mode-hub").dispatch("change", {});
  assert.equal(runHub.J.getMode(), "hub");
  runHub.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  await flushProbe();
  assert.equal(runHub.ctx.location.href, launch7788, "probe must auto-select the answering 7788 Hub");
  assert.equal(runHub.J.getMode(), "hub");
  assert.equal(runHub.storage.get("collie-join-hub-url"), "http://127.0.0.1:7788", "hub port persisted");
  assert.ok(runHub.probe.calls.some((c) => c.url.indexOf("http://127.0.0.1:7788/?collie_probe=1") === 0));
  assert.ok(runHub.probe.calls.some((c) => c.url.indexOf("http://127.0.0.1:17788/?collie_probe=1") === 0));

  // 6c) Nothing answers → stay on the page; the zh guide renders with the
  //     exact installer command copy, guide invite-code copy, the custom
  //     address exit and the explicit forced fallback jump.
  const runMiss = runJoinPage({ hash: "#2." + v2B64 });
  const missHref = runMiss.ctx.location.href;
  runMiss.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  await flushProbe();
  assert.equal(runMiss.ctx.location.href, missHref, "miss must never navigate to a dead loopback URL");
  assert.equal(runMiss.getEl("probe-guide").hidden, false, "in-place probe guide shown");
  assert.equal(runMiss.getEl("probe-guide-title").textContent, "未检测到可连接的本机 Collie", "zh guide title localized");
  assert.ok(runMiss.J.COPY.zh.probe_sub.includes("127.0.0.1:17788") && runMiss.J.COPY.zh.probe_sub.includes("127.0.0.1:7788"), "zh guide sub copy lists both ports");
  assert.ok(html.includes('data-i18n="probe_sub"'), "guide sub element is wired to the probe_sub key");
  assert.equal(runMiss.getEl("probe-fallback-host").textContent, "(127.0.0.1:17788)", "fallback labels the attempted preferred port");
  assert.equal(runMiss.J.INSTALL_CMD, "curl -fsSL https://lihuanyu0w0.github.io/collie/install.sh | sh", "installer constant is the official one-liner");
  assert.ok(html.includes('<code class="install-cmd" id="install-cmd">curl -fsSL https://lihuanyu0w0.github.io/collie/install.sh | sh</code>'), "install command rendered verbatim in the guide");
  assert.ok(html.includes('<a class="probe-home-link" href="../"'), "official-site exit uses ../");

  runMiss.getEl("copy-install-btn").dispatch("click");
  await flushProbe();
  assert.equal(runMiss.getClipboard(), runMiss.J.INSTALL_CMD, "copy-install copies the official one-liner");
  assert.equal(runMiss.getEl("copy-install-text").textContent, "命令已复制", "install copy done label localized");
  assert.ok(runMiss.getEl("copy-install-btn").classList.contains("done"), "install button shows done state");

  runMiss.getEl("probe-copy-code-btn").dispatch("click");
  await flushProbe();
  assert.equal(runMiss.getClipboard(), inviteV2, "guide invite-copy copies the canonical invite code");
  assert.equal(runMiss.getEl("probe-copy-code-text").textContent, "邀请码已复制", "guide code-copy done label localized");

  // 6c-timers) Each copy button owns its restore timer: the second copy must
  //     not cancel the first button's 2200ms done-state restore (a shared
  //     timer id left the install button stuck on "命令已复制" in the browser).
  assert.ok(runMiss.getEl("copy-install-btn").classList.contains("done"), "install button still in done state before timer flush");
  runMiss.flushTimers();
  assert.equal(runMiss.getEl("copy-install-btn").classList.contains("done"), false, "install copy button restores its done class independently");
  assert.equal(runMiss.getEl("copy-install-text").textContent, runMiss.J.COPY.zh.probe_copy_cmd, "install label restores to the idle copy-command label");
  assert.equal(runMiss.getEl("probe-copy-code-btn").classList.contains("done"), false, "code copy button restores its done class independently");
  assert.equal(runMiss.getEl("probe-copy-code-text").textContent, runMiss.J.COPY.zh.copy_code, "code label restores to the idle copy-code label");

  runMiss.getEl("probe-custom-btn").dispatch("click");
  assert.equal(runMiss.getEl("addr-details").open, true, "custom exit expands the address disclosure");
  assert.equal(runMiss.J.getMode(), "custom", "custom exit switches to custom mode");

  runMiss.getEl("probe-fallback-btn").dispatch("click");
  assert.equal(runMiss.ctx.location.href, launch17788, "explicit fallback forces the direct local jump");

  // 6c-retry) Recheck after Collie starts on 17788 → probe hits and jumps.
  const runRetry = runJoinPage({ hash: "#2." + v2B64, lang: "en-US" });
  runRetry.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  await flushProbe();
  assert.equal(runRetry.getEl("probe-guide").hidden, false, "retry scenario starts with guide visible");
  runRetry.probe.reachable.add("127.0.0.1:17788");
  runRetry.getEl("probe-retry-btn").dispatch("click");
  await flushProbe();
  assert.equal(runRetry.ctx.location.href, launch17788, "Recheck must recover once a local Collie answers");
  assert.equal(runRetry.getEl("probe-guide").hidden, true, "guide dismissed after retry hit");

  // 6d) Explicit remote custom URL keeps the original direct-jump path and
  //     must not issue any loopback probe. The real UI reaches custom mode
  //     via the custom radio (which reveals the input) before Save.
  const runRemote = runJoinPage({ hash: "#2." + v2B64, lang: "en-US" });
  runRemote.getEl("mode-custom").checked = true;
  runRemote.getEl("mode-custom").dispatch("change", {});
  assert.equal(runRemote.J.getMode(), "custom");
  runRemote.getEl("hub-url").value = "https://collie.example.com";
  runRemote.getEl("save-custom-btn").dispatch("click");
  assert.equal(runRemote.J.getMode(), "custom");
  runRemote.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  await flushProbe();
  assert.equal(runRemote.probe.calls.length, 0, "remote custom target skips probing entirely");
  assert.equal(runRemote.ctx.location.href, "https://collie.example.com/?peer_invite=" + encodeURIComponent(inviteV2), "remote custom keeps direct jump");
  assert.equal(runRemote.getEl("probe-guide").hidden, true);

  // 6e) A custom loopback port is itself a this-machine target: probe it
  //     first together with both standard presets, then jump to the port.
  const runLoop = runJoinPage({ hash: "#2." + v2B64, reachable: ["127.0.0.1:18080"] });
  runLoop.getEl("mode-custom").checked = true;
  runLoop.getEl("mode-custom").dispatch("change", {});
  runLoop.getEl("hub-url").value = "http://127.0.0.1:18080";
  runLoop.getEl("save-custom-btn").dispatch("click");
  assert.equal(runLoop.J.getMode(), "custom");
  runLoop.getEl("hub-form").dispatch("submit", { preventDefault() {} });
  await flushProbe();
  assert.equal(runLoop.probe.calls.length, 3, "custom loopback preferred + 17788 + 7788");
  assert.ok(runLoop.probe.calls.some((c) => c.url.indexOf("http://127.0.0.1:18080/?collie_probe=1") === 0), "custom port probed");
  assert.equal(runLoop.ctx.location.href, "http://127.0.0.1:18080/?peer_invite=" + encodeURIComponent(inviteV2), "custom loopback hit jumps to the custom port");
  assert.equal(runLoop.storage.get("collie-join-hub-url"), "http://127.0.0.1:18080");

  // 6f) Probe engine unit contracts with injected deps: candidate order /
  //     dedupe, fetch-channel selection, image-channel hit/miss and helpers.
  assert.deepEqual(runV2.J.localProbeCandidates("http://127.0.0.1:7788"), ["http://127.0.0.1:7788", "http://127.0.0.1:17788"]);
  assert.deepEqual(runV2.J.localProbeCandidates("http://127.0.0.1:18080"), ["http://127.0.0.1:18080", "http://127.0.0.1:17788", "http://127.0.0.1:7788"]);
  const fetchOnlyHub = async (url) => {
    if (new URL(String(url)).host === "127.0.0.1:7788") return { ok: true };
    throw new Error("ECONNREFUSED");
  };
  const pickedHub = await runV2.J.probeLocalCandidates("http://127.0.0.1:17788", { fetchImpl: fetchOnlyHub });
  assert.equal(pickedHub, "http://127.0.0.1:7788", "injected concurrent probes select the answering preset");
  const blockedFetch = async () => { throw new Error("mixed-content/PNA blocked"); };
  class FakeImageOk {
    constructor() { this.onload = null; this.onerror = null; }
    set src(v) { const u = String(v); queueMicrotask(() => { if (u.indexOf("/icon.svg?collie_probe=1") >= 0 && this.onload) this.onload(); }); }
  }
  class FakeImageBad {
    constructor() { this.onload = null; this.onerror = null; }
    set src(_v) { queueMicrotask(() => { if (this.onerror) this.onerror(); }); }
  }
  const imgHit = await runV2.J.probeLocalBase("http://127.0.0.1:17788/", { fetchImpl: blockedFetch, ImageCtor: FakeImageOk, timeoutMs: 50 });
  assert.equal(imgHit, "http://127.0.0.1:17788", "image onload is a positive probe and trailing slash is stripped");
  const imgMiss = await runV2.J.probeLocalBase("http://127.0.0.1:17788", { fetchImpl: blockedFetch, ImageCtor: FakeImageBad, timeoutMs: 50 });
  assert.equal(imgMiss, "", "image onerror is ambiguous and counts as miss");
  assert.equal(runV2.J.PROBE_TIMEOUT_MS, 700);
  assert.equal(runV2.J.isLoopbackUrl("http://127.0.0.1:7788"), true);
  assert.equal(runV2.J.isLoopbackUrl("https://collie.example.com"), false);

  // 6g) Every data-i18n key used by the page exists as a non-empty string in
  //     both dictionaries (the new probe guide keys included).
  const i18nKeys = [...html.matchAll(/data-i18n="([a-z0-9_]+)"/g)].map((m) => m[1]);
  assert.ok(i18nKeys.length >= 35, "expected the full join page key set, got " + i18nKeys.length);
  for (const k of i18nKeys) {
    assert.equal(typeof runV2.J.COPY.en[k], "string", "COPY.en missing data-i18n key: " + k);
    assert.ok(runV2.J.COPY.en[k].length > 0, "COPY.en empty for key: " + k);
    assert.equal(typeof runV2.J.COPY.zh[k], "string", "COPY.zh missing data-i18n key: " + k);
    assert.ok(runV2.J.COPY.zh[k].length > 0, "COPY.zh empty for key: " + k);
  }
  assert.equal(runV2.J.COPY.zh.probe_fallback_btn, "仍然尝试本机打开");
  assert.ok(runV2.J.COPY.en.probe_install_title.indexOf("Install Collie") >= 0);

  console.log("OK: all join page v1/v2/PWA, mobile UX & probe-first contracts passed");
})().catch((e) => { console.error(e); process.exit(1); });
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("join page v1/v2/PWA contracts failed: %v\n%s", err, string(out))
	}
}
