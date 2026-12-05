package collie

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestTopbarTwoLineDecoupleContracts verifies Plan A (two-line decoupled header tracks)
// across web/ and docs/demo/: Row 1 hosts identity + live state (omitting redundant
// "在线"/"Online" copy when idle), Row 2 locks model name + chevron without engine
// prefix or permanent context meter for 0px horizontal/vertical shift across state
// transitions, and the existing Popover & keyboard accessibility flow stays intact.
func TestTopbarTwoLineDecoupleContracts(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const fs = require("node:fs");
const vm = require("node:vm");
const assert = require("node:assert/strict");
const bundle = require("./scripts/web-bundle.cjs");

const webHTML = fs.readFileSync("web/index.html", "utf8");
const demoHTML = fs.readFileSync("docs/demo/index.html", "utf8");
const webCSS = bundle.readWebAppCSS(".");
const demoCSS = fs.readFileSync("docs/demo/app.css", "utf8");
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");

// ─── 1. Two-line decoupled HTML markup contract (web + docs/demo) ───
for (const [name, html] of [["web/index.html", webHTML], ["docs/demo/index.html", demoHTML]]) {
  const btnMatch = html.match(/<button[^>]*id="collie-head-btn"[\s\S]*?<\/button>/);
  assert.ok(btnMatch, name + ": missing #collie-head-btn");
  const btn = btnMatch[0];

  // Existing Popover & ARIA wiring preserved
  for (const attr of [
    'popovertarget="collie-head-pop"',
    'aria-haspopup="dialog"',
    'aria-expanded="false"',
    'aria-controls="collie-head-pop"',
    'data-i18n-aria="collie.head.popAria"',
    'data-i18n-title="collie.head.popTitle"',
  ]) {
    assert.ok(btn.includes(attr), name + ": #collie-head-btn missing " + attr);
  }

  // Row 1 (.chp-top) and Row 2 (.chp-sub) are separate sequential tracks
  const topIdx = btn.indexOf('class="chp-top"');
  const subIdx = btn.indexOf('class="chp-sub"');
  assert.ok(topIdx > 0 && subIdx > topIdx, name + ": .chp-top must precede .chp-sub inside #collie-head-btn");
  const topSlice = btn.slice(topIdx, subIdx);
  const subSlice = btn.slice(subIdx);

  assert.ok(topSlice.includes('class="plan-title"'), name + ": Row 1 missing .plan-title");
  assert.ok(topSlice.includes('class="chp-dot-slot"'), name + ": Row 1 missing fixed .chp-dot-slot");
  assert.ok(topSlice.includes('id="collie-head-dot"'), name + ": Row 1 missing #collie-head-dot");
  assert.ok(topSlice.includes('id="collie-head-human"></span>'), name + ": Row 1 #collie-head-human must start empty (no redundant idle copy)");
  assert.ok(topSlice.includes('class="chp-warn" id="collie-head-nudge" hidden'), name + ": Row 1 missing frameless .chp-warn #collie-head-nudge");
  assert.ok(topSlice.includes('id="collie-head-ring"') && topSlice.includes('id="collie-head-nudge-pct"'), name + ": Row 1 warn must include micro ring + pct");
  assert.ok(!topSlice.includes('nudge-txt') && !btn.includes('plan-b-nudge'), name + ": legacy hard-pill .plan-b-nudge/.nudge-txt must be removed");
  assert.ok(!topSlice.includes('id="collie-head-model"'), name + ": model must not live in Row 1");

  assert.ok(subSlice.includes('id="collie-head-model"'), name + ": Row 2 missing #collie-head-model");
  assert.ok(subSlice.includes('class="hdr-chev"'), name + ": Row 2 missing .hdr-chev");
  assert.ok(!subSlice.includes('id="collie-head-human"') && !subSlice.includes('id="collie-head-dot"'), name + ": state elements must not live in Row 2");
}

// ─── 2. CSS zero-shift, frameless, & multi-viewport visibility contract ───
for (const [name, css] of [["web/app.css", webCSS], ["docs/demo/app.css", demoCSS]]) {
  assert.match(
    css,
    /#collie-head-btn\s*\{[^}]*display:\s*inline-flex;[^}]*flex-direction:\s*column;[^}]*align-items:\s*flex-start;/,
    name + ": #collie-head-btn must stack tracks vertically with left alignment for 0px horizontal shift",
  );
  assert.match(
    css,
    /\.chp-dot-slot\s*\{[^}]*width:\s*11px;[^}]*height:\s*11px;[^}]*flex:\s*none;/,
    name + ": .chp-dot-slot must lock 11px box so dot <-> spinner never shifts Row 1",
  );
  assert.match(
    css,
    /\.chp-top\s*\{[^}]*min-height:\s*18px;/,
    name + ": .chp-top must lock min-height to prevent vertical shift across states",
  );
  assert.match(
    css,
    /\.chp-sub\s*\{[^}]*min-height:\s*15px;/,
    name + ": .chp-sub must lock min-height to keep Row 2 vertically steady",
  );
  assert.ok(css.includes("#collie-head-human:empty"), name + ": empty idle state must collapse cleanly");
  assert.ok(css.includes("#collie-head-btn .dot.sm.warn"), name + ": header warn dot must have amber styling");
  assert.ok(!css.includes("#collie-head-model::before"), name + ": Row 2 model must not prepend middot separator");
  assert.ok(!css.includes("#collie-head-model { display: none; }"), name + ": model must stay visible across desktop, 560px split, and 390px phone");
  assert.ok(!css.includes(".plan-b-nudge"), name + ": legacy hard pill .plan-b-nudge CSS must be removed");
  assert.match(
    css,
    /#collie-head-btn:focus-visible\s*\{[^}]*outline:\s*2px solid CanvasText;/,
    name + ": focus-visible must use high-contrast CanvasText outline",
  );
  assert.match(
    css,
    /@media \(prefers-reduced-motion: reduce\)[\s\S]*?#collie-head-btn[^{]*\{\s*transition:\s*none;\s*\}/,
    name + ": reduced motion must disable header transitions",
  );
}

// ─── 3. Behavioral Node VM suite (web/app.js + docs/demo/app.js) ───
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
  return el;
}
function okJSON(data) {
  return { ok: true, status: 200, headers: { get: () => null }, text: async () => JSON.stringify(data), json: async () => data };
}

function makeHarness(bundlePath) {
  const src = bundle.readWebAsset(bundlePath);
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
    crypto: { randomUUID: () => "tb-uuid" }, performance: { now: () => 1000 },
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
    fetch: async (url) => {
      const u = String(url);
      if (u.startsWith("/api/models?")) {
        return okJSON({
          kind: "agy",
          default: "gemini-4-pro-medium",
          models: [
            { id: "gemini-4-pro-medium", label: "Gemini 4 Pro (Medium)" },
            { id: "gemini-4-pro-high", label: "Gemini 4 Pro (High)" },
          ],
          efforts: [],
        });
      }
      if (u === "/api/super/engines") return okJSON({ engines: [{ kind: "antigravity", label: "Antigravity" }, { kind: "claude", label: "Claude" }] });
      if (u === "/api/super/settings") return okJSON({ settings: { router_kind: "antigravity", router_model: "gemini-4-pro-medium" } });
      return okJSON({ ok: true });
    },
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;

  vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
  const marker = "  boot();\n})();";
  const instrumented = src.replace(
    marker,
    "  globalThis.__test = { renderCollieHead, renderCollieHeadPop, chpHeadState, chpHeadModelText, setSup: (s) => { sup = normSup(s); }, setModels: (k, info) => { modelInfoResolved[k + '@'] = info; } };\n})();",
  );
  vm.runInNewContext(instrumented, ctx, { filename: bundlePath });
  return { T: ctx.__test, I: ctx.CollieI18n, getEl };
}

for (const bundlePath of ["web/app.js", "docs/demo/app.js"]) {
  const { T, I, getEl } = makeHarness(bundlePath);
  T.setModels("agy", {
    default: "gemini-4-pro-medium",
    models: [
      { id: "gemini-4-pro-medium", label: "Gemini 4 Pro (Medium)" },
      { id: "gemini-4-pro-high", label: "Gemini 4 Pro (High)" },
    ],
  });

  const baseRouter = { alive: true, kind: "agy", model: "gemini-4-pro-medium", status: "idle", context: 42, rotate_at: 80 };

  // 1) Idle online: Row 1 shows soft green dot ONLY (no redundant "在线" text), Row 2 locks clean model name
  T.setSup({ router: { ...baseRouter }, workers: [] });
  T.renderCollieHead();
  assert.equal(getEl("#collie-head-dot").className, "dot sm online", bundlePath + ": idle dot must be online");
  assert.equal(getEl("#collie-head-human").textContent, "", bundlePath + ": idle online must omit redundant 在线 text on Row 1");
  assert.equal(getEl("#collie-head-nudge").hidden, true, bundlePath + ": idle 42% must hide near-handover nudge");
  assert.equal(getEl("#collie-head-model").hidden, false, bundlePath + ": Row 2 model must be visible");
  assert.equal(getEl("#collie-head-model").textContent, "Gemini 4 Pro (Medium)", bundlePath + ": Row 2 shows clean model name without engine prefix or pct");
  assert.equal(T.chpHeadState(baseRouter).human, "在线", bundlePath + ": chpHeadState.human stays 在线 for popover badge");

  // Open popover while idle -> badge still shows 在线 and keyboard Escape closes cleanly
  const pop = getEl("#collie-head-pop");
  const btn = getEl("#collie-head-btn");
  pop.dispatch("beforetoggle", { newState: "open" });
  assert.equal(btn.getAttribute("aria-expanded"), "true", bundlePath + ": opening popover sets aria-expanded=true");
  assert.ok(pop.innerHTML.includes(">在线<"), bundlePath + ": popover state badge keeps 在线 copy when idle");
  pop.dispatch("keydown", { key: "Escape" });
  assert.equal(btn.getAttribute("aria-expanded"), "false", bundlePath + ": Escape closes popover and resets aria-expanded");
  assert.equal(btn._focused, true, bundlePath + ": Escape returns focus to #collie-head-btn");

  // 2) Sweep all dynamic states: Row 1 updates cleanly while Row 2 model text & visibility never mutate
  const lockedModel = getEl("#collie-head-model").textContent;
  const states = [
    {
      name: "thinking",
      sup: { router: { ...baseRouter, status: "working" }, workers: [] },
      wantDot: "dot sm working",
      wantHuman: "在想…",
      wantNudgeHidden: true,
    },
    {
      name: "tasks",
      sup: { router: { ...baseRouter, status: "idle" }, workers: [{ name: "w1", status: "working" }, { name: "w2", status: "working" }] },
      wantDot: "dot sm running",
      wantHuman: "2 个任务在跑",
      wantNudgeHidden: true,
    },
    {
      name: "warn",
      sup: { router: { ...baseRouter, status: "idle", context: 78 }, workers: [] },
      wantDot: "dot sm warn",
      wantHuman: "",
      wantNudgeHidden: false,
      wantPct: "78%",
    },
    {
      name: "handover",
      sup: { router: { ...baseRouter, status: "idle", context: 82, handover: true }, workers: [] },
      wantDot: "dot sm working",
      wantHuman: "正在整理记忆…",
      wantNudgeHidden: true,
    },
    {
      name: "paused",
      sup: { router: { ...baseRouter, status: "idle" }, paused: true, workers: [] },
      wantDot: "dot sm idle",
      wantHuman: "已暂停",
      wantNudgeHidden: true,
    },
    {
      name: "asleep",
      sup: { router: { ...baseRouter, alive: false, status: "asleep" }, workers: [] },
      wantDot: "dot sm asleep",
      wantHuman: "休眠中",
      wantNudgeHidden: true,
    },
    {
      name: "idle-return",
      sup: { router: { ...baseRouter, status: "idle", context: 42 }, workers: [] },
      wantDot: "dot sm online",
      wantHuman: "",
      wantNudgeHidden: true,
    },
  ];
  for (const tc of states) {
    T.setSup(tc.sup);
    T.renderCollieHead();
    assert.equal(getEl("#collie-head-dot").className, tc.wantDot, bundlePath + "/" + tc.name + ": dot mismatch");
    assert.equal(getEl("#collie-head-human").textContent, tc.wantHuman, bundlePath + "/" + tc.name + ": Row 1 text mismatch");
    assert.equal(getEl("#collie-head-nudge").hidden, tc.wantNudgeHidden, bundlePath + "/" + tc.name + ": warn visibility mismatch");
    if (tc.wantPct) {
      assert.equal(getEl("#collie-head-nudge-pct").textContent, tc.wantPct, bundlePath + "/" + tc.name + ": warn pct mismatch");
      assert.ok(getEl("#collie-head-ring-fill").style.getPropertyValue("stroke-dashoffset"), bundlePath + "/" + tc.name + ": ring offset updated");
    }
    assert.equal(getEl("#collie-head-model").hidden, false, bundlePath + "/" + tc.name + ": Row 2 model must never hide");
    assert.equal(getEl("#collie-head-model").textContent, lockedModel, bundlePath + "/" + tc.name + ": Row 2 model text must stay invariant across state transitions");
  }

  // 3) English locale parity + default model fallback when engine has no catalog default
  I.setLang("en");
  T.setSup({ router: { alive: true, kind: "claude", model: "", status: "idle", context: 20 }, workers: [] });
  T.renderCollieHead();
  assert.equal(getEl("#collie-head-human").textContent, "", bundlePath + ": EN idle omits redundant Online on Row 1");
  assert.equal(getEl("#collie-head-model").textContent, "Default model", bundlePath + ": empty model with known engine falls back to Default model");
  assert.equal(T.chpHeadState({ alive: true, kind: "claude", status: "idle", context: 20 }).human, "Online", bundlePath + ": EN popover badge keeps Online");

  T.setSup({ router: { alive: true, kind: "claude", model: "", status: "working", context: 20 }, workers: [] });
  T.renderCollieHead();
  assert.equal(getEl("#collie-head-human").textContent, "Thinking…", bundlePath + ": EN working text");
  assert.equal(getEl("#collie-head-model").textContent, "Default model", bundlePath + ": EN model stays locked");
}

console.log("topbar two-line decouple contracts ok (HTML/CSS/JS across web + docs/demo)");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("topbar two-line decouple contract test failed: %v\n%s", err, string(out))
	}
	t.Logf("%s", strings.TrimSpace(string(out)))
}
