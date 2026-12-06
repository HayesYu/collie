package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestPeerOverviewCollapseContract locks the Automation -> Integrations
// "Connected pals" (.peer-ov-list) collapse behavior:
//   - pending_incoming peers stay sorted at the top;
//   - default shows up to 5 peers, or ALL pending_incoming peers when > 5 are pending;
//   - renders a monochrome 1px footer toggle ("展开其余 {n} 位" / "Show {n} more"
//     <-> "收起" / "Collapse") only when total > default limit;
//   - clicking the toggle updates in-place with zero forced-reflow layout reads;
//   - expanded state persists across SSE/poll integrationsHTML re-renders;
//   - bilingual i18n keys and docs/demo/ stay strictly in sync.
func TestPeerOverviewCollapseContract(t *testing.T) {
	t.Parallel()
	requireNode(t)
	root := filepath.Join("..", "..")
	readRepo := func(rel string) string {
		b, err := readWebBundleFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}
	appCSS := readRepo(filepath.Join("web", "app.css"))
	demoCSS := readRepo(filepath.Join("docs", "demo", "app.css"))
	i18nJS := readRepo(filepath.Join("web", "i18n.js"))
	demoI18n := readRepo(filepath.Join("docs", "demo", "i18n.js"))

	for _, needle := range []string{
		".peer-ov-toggle {",
		"border-top: 1px solid var(--line);",
		".peer-ov-toggle[aria-expanded=\"true\"] .peer-ov-toggle-chev",
		"@media (pointer: coarse)",
	} {
		if !strings.Contains(appCSS, needle) {
			t.Errorf("web/app.css missing %q", needle)
		}
		if !strings.Contains(demoCSS, needle) {
			t.Errorf("docs/demo/app.css out of sync (run sh scripts/demo.sh); missing %q", needle)
		}
	}
	if i18nJS != demoI18n {
		t.Errorf("docs/demo/i18n.js out of sync with web/i18n.js (run sh scripts/demo.sh)")
	}
	if n := strings.Count(i18nJS, `"peer.overviewMore":`); n != 2 {
		t.Errorf(`i18n key "peer.overviewMore" must appear once in D.zh and once in D.en (got %d)`, n)
	}

	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const marker = "  boot();\n})();";
assert.ok(appSrc.includes(marker), "app.js keeps boot tail marker");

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

let layoutReads = 0;
function makeEl(id) {
  const attrs = new Map();
  const listeners = new Map();
  const el = {
    id, tagName: "DIV", value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, className: "", title: "",
    style: { setProperty() {}, removeProperty() {} },
    dataset: {}, classList: makeClassList(), children: [],
    isConnected: true, _qs: {}, _qsa: {},
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (l) listeners.set(type, l.filter((f) => f !== fn)); },
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, preventDefault() {}, stopPropagation() {}, ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    querySelector(sel) { if (!this._qs[sel]) this._qs[sel] = makeEl(id + ":" + sel); return this._qs[sel]; },
    querySelectorAll(sel) { return this._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; }, contains() { return false; },
    append() {}, remove() {}, after() {}, focus() {}, click() {}, scrollIntoView() {},
    getBoundingClientRect() { layoutReads++; return { top: 0, bottom: 40, left: 0, right: 260, width: 260, height: 40 }; },
  };
  for (const prop of ["offsetHeight", "offsetWidth", "scrollHeight", "clientHeight", "scrollTop"]) {
    Object.defineProperty(el, prop, {
      get() { layoutReads++; return 0; },
      set() {},
      configurable: true,
    });
  }
  for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
  return el;
}

const storage = new Map();
const bySel = new Map();
function getEl(sel) {
  if (!bySel.has(sel)) { const el = makeEl(sel); el.parentElement = makeEl(sel + ":parent"); bySel.set(sel, el); }
  return bySel.get(sel);
}
const doc = {
  documentElement: makeEl("html"), body: makeEl("body"),
  hidden: false, hasFocus() { return true; },
  createElement(tag) { return makeEl(tag); },
  getElementById(id) { return getEl("#" + id); },
  querySelector(sel) { return sel === "dialog[open]" ? null : getEl(sel); },
  querySelectorAll() { return []; },
  addEventListener() {}, removeEventListener() {},
};
const ctx = {
  console, document: doc, window: null, globalThis: null,
  location: { hash: "#/auto", search: "", pathname: "/", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/auto" },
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
  crypto: { randomUUID() { return "pov-uuid-1"; } },
  performance: { now() { return 1000; } },
  requestAnimationFrame(fn) { try { fn(1000); } catch (e) {} return 0; },
  cancelAnimationFrame() {},
  setTimeout() { return 0; }, clearTimeout() {},
  setInterval() { return 0; }, clearInterval() {},
  queueMicrotask, addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  Event, CustomEvent, HTMLDialogElement: { prototype: {} },
  getComputedStyle() { layoutReads++; return { getPropertyValue() { return ""; } }; },
  getSelection() { return { isCollapsed: true, toString() { return ""; } }; },
  fetch: async () => ({ ok: true, status: 200, headers: { get() { return ""; } }, json: async () => ({ ok: true }) }),
};
ctx.window = ctx;
ctx.globalThis = ctx;
vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const expose = "  globalThis.__T = { setPeers: (p) => { peersPayload = p; }, getExpanded: () => peerOvExpanded, setExpanded: (v) => { peerOvExpanded = !!v; }, peerOverviewState, integrationsHTML };\n})();";
vm.runInNewContext(appSrc.replace(marker, expose), ctx, { filename: "web/app.js" });
const T = ctx.__T;

const mkPeer = (i, status = "active") => ({
  id: "pal_" + i,
  name: "Pal " + i,
  mode: "advise",
  status,
  primary_addr: "http://100.64.0." + i + ":7788",
  today_count: i,
});
const baseInt = { integrations: [], notify: {}, hook_key: "k" };
const countRows = (html) => (html.match(/class="peer-ov-row"/g) || []).length;

// 1) <= 5 peers: all rendered, no toggle button
const fivePeers = [1, 2, 3, 4, 5].map((i) => mkPeer(i));
const html5 = T.integrationsHTML(baseInt, { enabled: true, peers: fivePeers }, { plugins: [] });
assert.equal(countRows(html5), 5);
assert.equal(html5.includes("data-peer-ov-toggle"), false, "<=5 peers must not render toggle");

// 2) 7 peers with pending_incoming at tail: pinned first, default 5 rows + "展开其余 2 位"
const sevenPeers = [
  mkPeer(1), mkPeer(2), mkPeer(3), mkPeer(4), mkPeer(5), mkPeer(6),
  mkPeer(7, "pending_incoming"),
];
const pr7 = { enabled: true, peers: sevenPeers };
T.setPeers(pr7);
const html7Collapsed = T.integrationsHTML(baseInt, pr7, { plugins: [] });
assert.equal(countRows(html7Collapsed), 5, "default collapsed shows 5 peers");
assert.ok(html7Collapsed.indexOf("@pal_7") < html7Collapsed.indexOf("@pal_1"), "pending_incoming must be pinned at top");
assert.equal(html7Collapsed.includes("@pal_5"), false, "6th sorted peer hidden while collapsed");
assert.equal(html7Collapsed.includes("@pal_6"), false, "7th sorted peer hidden while collapsed");
assert.ok(html7Collapsed.includes('aria-expanded="false"'));
assert.ok(html7Collapsed.includes("展开其余 2 位"));

// 3) Click toggle in #auto-body: expands to 7 in-place with zero forced-reflow layout reads
const autoBody = getEl("#auto-body");
const ul = makeEl("peer-ov-list");
const lbl = makeEl("peer-ov-toggle-txt");
const card = makeEl("peer-ov-card");
card._qs[".peer-ov-list"] = ul;
const btn = makeEl("peer-ov-toggle");
btn.setAttribute("data-peer-ov-toggle", "");
btn.setAttribute("aria-expanded", "false");
btn._qs[".peer-ov-toggle-txt"] = lbl;
btn.closest = (sel) => (sel === "button" ? btn : sel === ".peer-ov-card" ? card : null);

layoutReads = 0;
autoBody.dispatch("click", { target: btn });
assert.equal(layoutReads, 0, "toggle click must trigger zero forced-reflow layout reads");
assert.equal(T.getExpanded(), true);
assert.equal(countRows(ul.innerHTML), 7, "expanded shows all 7 peers");
assert.equal(btn.getAttribute("aria-expanded"), "true");
assert.equal(lbl.textContent, "收起");

// 4) SSE partial refresh re-render while expanded: stays expanded, no snap-back
const pr8 = { enabled: true, peers: [...sevenPeers.map((p, idx) => idx === 0 ? { ...p, today_count: 99 } : p), mkPeer(8)] };
T.setPeers(pr8);
const html8AfterSSE = T.integrationsHTML(baseInt, pr8, { plugins: [] });
assert.equal(countRows(html8AfterSSE), 8, "expanded state persists across SSE refresh");
assert.ok(html8AfterSSE.includes('aria-expanded="true"'));
assert.ok(html8AfterSSE.includes(">收起<"));

// 5) Click toggle again: collapses back to 5 with updated remaining count (3)
layoutReads = 0;
autoBody.dispatch("click", { target: btn });
assert.equal(layoutReads, 0, "collapse click must trigger zero forced-reflow layout reads");
assert.equal(T.getExpanded(), false);
assert.equal(countRows(ul.innerHTML), 5);
assert.equal(btn.getAttribute("aria-expanded"), "false");
assert.equal(lbl.textContent, "展开其余 3 位");

// 6) >5 pending_incoming: NEVER hide pending items
const sixPendingOnly = [1, 2, 3, 4, 5, 6].map((i) => mkPeer(i, "pending_incoming"));
const html6Pending = T.integrationsHTML(baseInt, { enabled: true, peers: sixPendingOnly }, { plugins: [] });
assert.equal(countRows(html6Pending), 6, "all 6 pending_incoming peers must be shown by default");
assert.equal(html6Pending.includes("data-peer-ov-toggle"), false, "no toggle when all peers are already shown");

const sixPendingPlusTwo = [...sixPendingOnly, mkPeer(7, "active"), mkPeer(8, "active")];
const html6Plus2 = T.integrationsHTML(baseInt, { enabled: true, peers: sixPendingPlusTwo }, { plugins: [] });
assert.equal(countRows(html6Plus2), 6, "all 6 pending_incoming shown while 2 active remain collapsed");
assert.ok(html6Plus2.includes("展开其余 2 位"));

// 7) Bilingual English parity
ctx.CollieI18n.setLang("en");
const html7En = T.integrationsHTML(baseInt, pr7, { plugins: [] });
assert.ok(html7En.includes("Show 2 more"), "English collapsed label");
T.setExpanded(true);
const html7EnExp = T.integrationsHTML(baseInt, pr7, { plugins: [] });
assert.ok(html7EnExp.includes(">Collapse<"), "English expanded label");
`
	out, err := runNodeTest(t, root, script)
	if err != nil {
		t.Fatalf("peer overview collapse contract failed: %v\n%s", err, string(out))
	}
}
