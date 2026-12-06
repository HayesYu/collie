package collie

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSidebarStraysCopyAndCollapseContract locks the v0.3.36 sidebar external
// sessions group ("散养的" / "Strays") copy, aria/title, demo sync, and
// frameless heading-click whole-section collapse + localStorage persistence.
func TestSidebarStraysCopyAndCollapseContract(t *testing.T) {
	requireNode(t)
	root := filepath.Join("..", "..")
	readRepo := func(rel string) string {
		b, err := readWebBundleFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}
	readDisk := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read disk %s: %v", rel, err)
		}
		return string(b)
	}

	indexHTML := readRepo(filepath.Join("web", "index.html"))
	appCSS := readRepo(filepath.Join("web", "app.css"))
	i18nJS := readRepo(filepath.Join("web", "i18n.js"))
	demoHTML := readDisk(filepath.Join("docs", "demo", "index.html"))
	demoI18n := readDisk(filepath.Join("docs", "demo", "i18n.js"))

	mustContain := func(haystack, needle, what string) {
		t.Helper()
		if !strings.Contains(haystack, needle) {
			t.Errorf("sidebar strays contract: %s missing %q", what, needle)
		}
	}
	mustNotContain := func(haystack, needle, what string) {
		t.Helper()
		if strings.Contains(haystack, needle) {
			t.Errorf("sidebar strays contract: %s must not contain %q", what, needle)
		}
	}

	// ── Static HTML / CSS / i18n / demo sync checks ──
	wantHeading := `<h2 id="recent-title"><button type="button" class="recent-toggle" id="recent-toggle" aria-expanded="true" aria-controls="recent-list"><span data-i18n="side.recent">散养的</span></button></h2>`
	mustContain(indexHTML, wantHeading, "web/index.html frameless heading collapse toggle with 散养的")
	mustContain(indexHTML, `aria-label="筛选散养的会话" title="筛选散养的会话"`, "web/index.html #recent-find-btn aria/title synced")
	mustContain(indexHTML, `<span class="visually-hidden" data-i18n="side.recentFindAria">筛选散养的会话</span>`, "web/index.html inline search visually-hidden label synced")
	mustNotContain(indexHTML, `data-i18n="side.recent">最近<`, "old 最近 heading removed from web/index.html")
	mustNotContain(indexHTML, `筛选最近任务`, "old 筛选最近任务 aria/title removed from web/index.html")

	// Guard against adding extra "collapse all" or "archive/hide" buttons in #recent-head.
	headStart := strings.Index(indexHTML, `<div class="recent-head" id="recent-head">`)
	headEnd := strings.Index(indexHTML, `<ul class="list" id="recent-list"></ul>`)
	if headStart < 0 || headEnd <= headStart {
		t.Fatalf("failed to slice #recent-head block from web/index.html")
	}
	recentHeadSlice := indexHTML[headStart:headEnd]
	if got := strings.Count(recentHeadSlice, "<button "); got != 4 {
		t.Errorf("#recent-head must have exactly 4 buttons (heading toggle, find trigger, add-stray trigger, inline clear), got %d:\n%s", got, recentHeadSlice)
	}
	mustContain(recentHeadSlice, `id="recent-add-btn"`, "#recent-head includes subtle add-agent button")

	// Frameless CSS + chevron parity + reduced-motion & coarse-pointer guards.
	mustContain(appCSS, `.side.is-plan-a .recent-toggle {`, "frameless recent-toggle rule")
	mustContain(appCSS, `background: transparent; color: inherit; font: inherit;`, "frameless inherited typography")
	mustContain(appCSS, `.side.is-plan-a .recent-toggle[aria-expanded="true"]::after`, "expanded chevron rotation")
	mustContain(appCSS, `@media (prefers-reduced-motion: reduce) { .side.is-plan-a .recent-toggle::after { transition: none; } }`, "reduced-motion chevron guard")
	mustContain(appCSS, `.side.is-plan-a .recent-toggle::before { content: ""; position: absolute; inset: -10px 0; }`, "coarse pointer touch-target guard")

	// i18n dictionary checks: external group updated; time-range keys preserved untouched.
	mustContain(i18nJS, `"side.recent": "散养的"`, "zh side.recent copy")
	mustContain(i18nJS, `"side.recent": "Strays"`, "en side.recent copy")
	mustContain(i18nJS, `"side.recentFindAria": "筛选散养的会话"`, "zh side.recentFindAria copy")
	mustContain(i18nJS, `"side.recentFindAria": "Filter strays"`, "en side.recentFindAria copy")
	mustContain(i18nJS, `"plg.logsRecent": "最近"`, "time-range plg.logsRecent ZH untouched")
	mustContain(i18nJS, `"plg.logsRecent": "Last"`, "time-range plg.logsRecent EN untouched")
	mustContain(i18nJS, `"dir.recent": "常用 / 最近"`, "dir.recent ZH untouched")
	mustContain(i18nJS, `"dir.recent": "Frequent / Recent"`, "dir.recent EN untouched")
	mustContain(i18nJS, `"dev.recentSeen": "最近 {time}"`, "dev.recentSeen ZH untouched")
	mustContain(i18nJS, `"mem.msgsTitle": "最近说过的话"`, "mem.msgsTitle ZH untouched")
	mustContain(i18nJS, `"mem.msgsTitle": "Recent messages"`, "mem.msgsTitle EN untouched")

	// Demo output sync checks.
	mustContain(demoHTML, wantHeading, "docs/demo/index.html synced with heading toggle")
	mustContain(demoI18n, `"side.recent": "散养的"`, "docs/demo/i18n.js synced ZH")
	mustContain(demoI18n, `"side.recent": "Strays"`, "docs/demo/i18n.js synced EN")

	// ── Runtime VM behavioral contract ──
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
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

function makeEl(rawId) {
  const id = String(rawId || "").replace(/^#/, "");
  const listeners = new Map();
  const attrs = new Map();
  const el = {
    id, tagName: "DIV", value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, className: "", title: "",
    style: { setProperty() {}, removeProperty() {} },
    dataset: {}, classList: makeClassList(), children: [],
    scrollTop: 0, scrollHeight: 200, clientHeight: 200, clientWidth: 400,
    offsetWidth: 400, offsetHeight: 40, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {},
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(type, ev) {
      ev = ev || {};
      const e = { type, target: el, currentTarget: el, defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() {}, composedPath() { return [el]; } };
      for (const k of Object.keys(ev)) e[k] = ev[k];
      for (const fn of (listeners.get(type) || []).slice()) fn(e);
      return e;
    },
    requestSubmit() { el.dispatch("submit", {}); },
    querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; },
    contains() { return false; },
    append() {}, remove() {}, after() {},
    focus() { if (el._doc) el._doc.activeElement = el; },
    blur() { if (el._doc && el._doc.activeElement === el) el._doc.activeElement = null; },
    select() {},
    click() { el.dispatch("click", { button: 0 }); },
    scrollIntoView() {},
    getBoundingClientRect() { return { top: 0, bottom: 40, left: 0, right: 300, width: 300, height: 40 }; },
  };
  for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
  return el;
}

function buildEnv(sharedStorage) {
  const storage = sharedStorage || new Map();
  const bySel = new Map();
  const doc = {
    documentElement: makeEl("html"), body: makeEl("body"), activeElement: null,
    hidden: false, hasFocus() { return true; },
    createElement(tag) { return makeEl(tag); },
    getElementById(id) { return getEl("#" + id); },
    querySelector(sel) { return sel === "dialog[open]" ? null : getEl(sel); },
    querySelectorAll() { return []; },
    addEventListener() {}, removeEventListener() {},
  };
  function getEl(sel) {
    if (!bySel.has(sel)) {
      const el = makeEl(sel);
      el._doc = doc;
      el.parentElement = makeEl(sel + ":parent");
      if (sel === "#recent-inline" || sel === "#recent-inline-cnt") el.hidden = true;
      bySel.set(sel, el);
    }
    return bySel.get(sel);
  }
  const ctx = {
    console: { log() {}, info() {}, warn() {}, error() { console.error.apply(console, arguments); } },
    document: doc, window: null, globalThis: null,
    location: { hash: "#/collie", search: "", pathname: "/", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie" },
    history: { state: {}, replaceState() {}, pushState() {}, back() {} },
    navigator: { userAgent: "NodeTest", platform: "Linux", language: "zh-CN", languages: ["zh-CN", "zh"] },
    localStorage: {
      getItem(k) { return storage.has(k) ? storage.get(k) : null; },
      setItem(k, v) { storage.set(k, String(v)); },
      removeItem(k) { storage.delete(k); },
    },
    matchMedia() { return { matches: false, addEventListener() {}, addListener() {}, removeEventListener() {} }; },
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
    isSecureContext: true, innerWidth: 1440, innerHeight: 900,
    CSS: { escape(s) { return String(s); }, supports() { return true; } },
    URL, URLSearchParams, Blob, Uint8Array, TextEncoder, atob, AbortController,
    crypto: { randomUUID() { return "strays-uuid-" + storage.size; } },
    performance: { now() { return 1000; } },
    requestAnimationFrame(fn) { try { fn(1000); } catch (e) {} return 0; },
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
  const expose = "  globalThis.__sc = { setState: (s) => { state = s; }, setSup: (s) => { sup = normSup(s); }, setExt: (e) => { ext = e; }, setHist: (h) => { hist = h || []; }, setView: (v) => { view = v; }, renderSide };\n})();";
  vm.runInNewContext(appSrc.replace(marker, expose), ctx, { filename: "web/app.js" });
  return { ctx, getEl, storage, T: ctx.__sc };
}

const base = Date.parse("2026-12-03T12:00:00Z");
const ts = (min) => new Date(base - min * 60000).toISOString();
const oneMachine = [{ id: "", name: "devbox", local: true, online: true }];
const sampleExt = [
  { id: "x1", kind: "claude", app: "iTerm", title: "外部脚本排查", status: "idle", live: true, started: ts(15), updated: ts(5) },
  { id: "x2", kind: "codex", app: "Terminal", title: "日志压缩测试", status: "idle", live: true, started: ts(30), updated: ts(10) },
];
const sampleHist = [
  { id: "h1", name: "local-1", title: "手工迁移演练", kind: "claude", cwd: "/tmp/a", ended: ts(20) },
  { id: "h2", name: "local-2", title: "配置清理脚本", kind: "codex", cwd: "/tmp/b", ended: ts(40) },
  { id: "h3", name: "local-3", title: "性能剖析记录", kind: "claude", cwd: "/tmp/c", ended: ts(60) },
];

function hydrate(env) {
  env.T.setView("collie");
  env.T.setState({ ok: true, agents: [], shells: [], machines: oneMachine });
  env.T.setSup({ router: { status: "idle", alive: true }, entries: [], workers: [] });
  env.T.setExt(sampleExt);
  env.T.setHist(sampleHist);
  env.T.renderSide();
}

// 1. Default state: expanded, zh/en i18n verified, time-range keys preserved.
const env1 = buildEnv();
hydrate(env1);
assert.equal(env1.ctx.CollieI18n.t("side.recent"), "散养的", "ZH heading is 散养的");
assert.equal(env1.ctx.CollieI18n.t("side.recentFindAria"), "筛选散养的会话", "ZH filter aria is 筛选散养的会话");
env1.ctx.CollieI18n.setLang("en", { notify: false, persist: false });
assert.equal(env1.ctx.CollieI18n.t("side.recent"), "Strays", "EN heading is Strays");
assert.equal(env1.ctx.CollieI18n.t("side.recentFindAria"), "Filter strays", "EN filter aria is Filter strays");
assert.equal(env1.ctx.CollieI18n.t("dir.recent"), "Frequent / Recent", "EN dir.recent untouched");
assert.equal(env1.ctx.CollieI18n.t("plg.logsRecent"), "Last", "EN plg.logsRecent untouched");
env1.ctx.CollieI18n.setLang("zh", { notify: false, persist: false });

assert.equal(env1.getEl("#recent-group").hidden, false, "group visible with stray sessions");
assert.equal(env1.getEl("#recent-toggle").getAttribute("aria-expanded"), "true", "starts expanded");
assert.equal(env1.getEl("#recent-list").hidden, false, "list visible by default");

// Expand extAll first to verify whole-group collapse keeps extAll independent.
const expandTarget = { closest: (sel) => (sel === "[data-act=recent-expand]" ? {} : null) };
env1.getEl("#recent-list").dispatch("click", { target: expandTarget, button: 0 });
assert.equal(JSON.parse(env1.storage.get("collie.extAll")), true, "extAll expanded to true");
assert.equal((env1.getEl("#recent-list").innerHTML.match(/href="#\/[xh]\//g) || []).length, 5, "all 5 stray rows rendered");

// 2. One-click collapse on heading toggle hides whole #recent-list and persists to localStorage.
const evCollapse = env1.getEl("#recent-toggle").dispatch("click", { button: 0 });
assert.equal(evCollapse.defaultPrevented, true, "toggle click prevents default");
assert.equal(env1.getEl("#recent-group").hidden, false, "heading stays visible when collapsed");
assert.equal(env1.getEl("#recent-toggle").getAttribute("aria-expanded"), "false", "aria-expanded flips to false");
assert.equal(env1.getEl("#recent-list").hidden, true, "entire list hidden on collapse");
assert.equal(JSON.parse(env1.storage.get("collie.recentGroupOpen")), false, "collapsed state persisted to collie.recentGroupOpen");
assert.equal(JSON.parse(env1.storage.get("collie.extAll")), true, "collapsing group preserves extAll preference");

// 3. Simulated page reload restores persisted collapsed state and keeps it across renderSide().
const env2 = buildEnv(env1.storage);
assert.equal(env2.getEl("#recent-toggle").getAttribute("aria-expanded"), "false", "reloaded toggle boots aria-expanded=false");
assert.equal(env2.getEl("#recent-list").hidden, true, "reloaded list boots hidden");
hydrate(env2);
assert.equal(env2.getEl("#recent-group").hidden, false, "reloaded heading visible with data");
assert.equal(env2.getEl("#recent-toggle").getAttribute("aria-expanded"), "false", "reloaded aria-expanded stays false after renderSide");
assert.equal(env2.getEl("#recent-list").hidden, true, "reloaded list stays hidden after renderSide");

// 4. Opening inline filter while collapsed reveals list temporarily; Esc restores collapsed state without overwriting localStorage.
env2.getEl("#recent-find-btn").dispatch("click", { button: 0 });
assert.equal(env2.getEl("#recent-inline").hidden, false, "inline search opens while collapsed");
assert.equal(env2.getEl("#recent-list").hidden, false, "inline search temporarily reveals list for filtering");
const inp = env2.getEl("#recent-find-input");
inp.value = "外部";
inp.dispatch("input", {});
assert.ok(env2.getEl("#recent-list").innerHTML.includes("外部"), "matching stray session shown while filtering");
inp.dispatch("keydown", { key: "Escape", keyCode: 27 });
assert.equal(env2.getEl("#recent-inline").hidden, true, "Esc closes inline search");
assert.equal(env2.getEl("#recent-list").hidden, true, "Esc returns collapsed group to hidden");
assert.equal(env2.getEl("#recent-toggle").getAttribute("aria-expanded"), "false", "Esc preserves collapsed aria-expanded=false");
assert.equal(JSON.parse(env2.storage.get("collie.recentGroupOpen")), false, "inline search does not clobber persisted collapsed state");

// 5. Clicking heading toggle again expands list, persists true, and retains extAll=true rows.
env2.getEl("#recent-toggle").dispatch("click", { button: 0 });
assert.equal(env2.getEl("#recent-toggle").getAttribute("aria-expanded"), "true", "re-expand sets aria-expanded=true");
assert.equal(env2.getEl("#recent-list").hidden, false, "re-expand reveals list");
assert.equal(JSON.parse(env2.storage.get("collie.recentGroupOpen")), true, "expanded state persisted to collie.recentGroupOpen");
assert.equal((env2.getEl("#recent-list").innerHTML.match(/href="#\/[xh]\//g) || []).length, 5, "re-expanding preserves extAll expanded row count");

// 6. Second reload honors persisted expanded state.
const env3 = buildEnv(env2.storage);
hydrate(env3);
assert.equal(env3.getEl("#recent-toggle").getAttribute("aria-expanded"), "true", "reloaded expanded state honors true");
assert.equal(env3.getEl("#recent-list").hidden, false, "reloaded expanded list stays visible");

console.log("OK: sidebar Strays copy, heading collapse, persistence, and inline filter interplay passed");
`
	out, err := runNodeTest(t, root, script)
	if err != nil {
		t.Fatalf("sidebar strays collapse contract failed: %v\n%s", err, string(out))
	}
	t.Logf("%s", string(out))
}
