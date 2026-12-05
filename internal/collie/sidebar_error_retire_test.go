package collie

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSidebarErrorWorkerRetire locks the 工作中 auto-retirement of stopped
// error workers: a worker whose last turn died on an API error (pane idle,
// worker status "error") leaves 工作中 once a human has read it in the drawer
// or once a newer worker on the same topic has taken over, and stays
// reviewable as a red row under 散养的. "retrying" is not terminal and keeps
// its row.
func TestSidebarErrorWorkerRetire(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}

	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");

function makeClassList() {
  const set = new Set();
  return {
    add(...cs) { cs.forEach((c) => { if (c) set.add(c); }); },
    remove(...cs) { cs.forEach((c) => set.delete(c)); },
    toggle(c, force) {
      const on = force === undefined ? !set.has(c) : !!force;
      if (on) set.add(c); else set.delete(c);
      return on;
    },
    contains(c) { return set.has(c); },
    toString() { return [...set].join(" "); },
  };
}
function makeEl(id, tag = "DIV") {
  const attrs = new Map();
  const styles = new Map();
  let _html = "";
  let _text = "";
  const cl = makeClassList();
  const el = {
    id, tagName: tag, localName: tag.toLowerCase(), nodeType: 1,
    hidden: false, disabled: false, checked: false, open: true, inert: false, tabIndex: 0,
    value: "", title: "", href: "",
    get innerHTML() { return _html; },
    set innerHTML(v) { _html = String(v); },
    get textContent() { return _text; },
    set textContent(v) { _text = String(v); },
    get className() { return cl.toString(); },
    set className(v) {
      for (const c of cl.toString().split(/\s+/).filter(Boolean)) cl.remove(c);
      for (const c of String(v || "").split(/\s+/).filter(Boolean)) cl.add(c);
    },
    style: {
      transform: "", opacity: "", transition: "", top: "", left: "", right: "", width: "", height: "",
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    dataset: {}, classList: cl, children: [], selectedOptions: [], options: [],
    scrollTop: 0, scrollHeight: 1200, clientHeight: 600, scrollWidth: 400, clientWidth: 400,
    offsetWidth: 400, offsetHeight: 98, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {},
    addEventListener() {}, removeEventListener() {},
    dispatch(t, ev = {}) {
      const e = { type: t, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath: () => [el], ...ev };
      return e;
    },
    querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === "href") el.href = String(v); if (k === "title") el.title = String(v); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    toggleAttribute(k, force) { const on = force === undefined ? !attrs.has(k) : !!force; if (on) attrs.set(k, ""); else attrs.delete(k); return on; },
    closest() { return null; }, contains(n) { return n === el || el.children.includes(n); },
    append(...ns) { for (const n of ns) if (n) { n.parentNode = el; el.children.push(n); } },
    appendChild(c) { c.parentNode = el; el.children.push(c); return c; },
    remove() { if (el.parentNode) el.parentNode.children = el.parentNode.children.filter((x) => x !== el); },
    after() {}, focus() {}, blur() {}, click() {}, scrollIntoView() {},
    showModal() { el.open = true; }, close() { el.open = false; },
    getBoundingClientRect() { return { top: 0, bottom: 40, left: 0, right: 300, width: 300, height: 40 }; },
  };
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
for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"], ["#wd-composer", "#wd-input"]]) {
  const f = getEl(formSel);
  f._qs["textarea"] = getEl(inputSel);
  f._qs[".send"] = makeEl(formSel + " .send");
  f._qs[".files"] = makeEl(formSel + " .files");
  f._qs[".attach"] = makeEl(formSel + " .attach");
  f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
}
getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");
for (const hid of ["#super-search", "#file-view", "#thread-drawer", "#worker-drawer", "#worker-scrim", "#collie-head-pop"]) getEl(hid).hidden = true;

const storage = new Map();
const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  hidden: false,
  activeElement: null,
  hasFocus: () => true,
  createElement: (tag) => makeEl(tag, tag.toUpperCase()),
  createDocumentFragment: () => makeEl("frag", "FRAGMENT"),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener() {}, removeEventListener() {},
};
const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean, Intl,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; },
  cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState(_, __, u) { if (typeof u === "string" && u.startsWith("#")) ctx.location.hash = u; }, back() {} },
  navigator: { platform: "MacIntel", language: "zh-CN", languages: ["zh-CN"], clipboard: { writeText: async () => {} } },
  isSecureContext: true, innerWidth: 1440, innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "err-retire-uuid" },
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
  fetch: async () => ({ ok: true, status: 200, json: async () => ({ ok: true, settings: {}, hooks: [], plugins: [], entries: [] }) }),
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
const hook = [
  "  globalThis.__T = {",
  "    setState: (s) => { state = s; },",
  "    setSup: (s) => { sup = normSup(s); },",
  "    setExt: (e) => { ext = e; },",
  "    setView: (v, cur) => { view = v; current = cur === undefined ? null : cur; },",
  "    renderSide,",
  "    markHerdSeenForPane,",
  "    openWorkerDrawer,",
  "    closeWorkerDrawer,",
  "  };",
  "})();",
].join("\n");
vm.runInNewContext(appSrc.replace(marker, hook), ctx, { filename: "web/app.js" });
const T = ctx.__T;

const hrefIds = (html) => [...String(html || "").matchAll(/href="#\/[pxh]\/([^"]+)"/g)].map((m) => decodeURIComponent(m[1]));
const rowOf = (html, pane) => String(html || "").match(new RegExp("<li[^>]*>(?:(?!</li>)[\\s\\S])*" + pane.replace(":", "%3A") + "(?:(?!</li>)[\\s\\S])*</li>"))?.[0] || "";

const base = Date.parse("2026-12-05T10:00:00Z");
const ts = (min) => new Date(base + min * 60000).toISOString();
const ERR = "exceeded retry limit, last status: 429";

// Stopped error worker: pane already idle, worker record still says error.
const errAgent = { pane_id: "w2:p1", name: "wk-err", kind: "codex", status: "idle", is_agent: true, cwd: "/tmp/api", created_at: ts(10), topic: "写 token" };
const errWorker = { name: "wk-err", kind: "codex", pane_id: "w2:p1", status: "error", ended: false, created_at: ts(10), topic: "写 token", last_error: ERR, task: "签发写 token" };
const routerAgent = { pane_id: "w1:p1", name: "collie", kind: "claude", status: "idle", is_agent: true, cwd: "/tmp/router" };
const machines = [{ id: "", name: "devbox", local: true, online: true }];

const render = (agents, workers) => {
  T.setState({ ok: true, agents, shells: [], machines });
  T.setSup({ router: { status: "idle", alive: true }, entries: [], workers });
  T.setExt([]);
  T.renderSide();
  return { live: getEl("#live-list").innerHTML, recent: getEl("#recent-list").innerHTML, rail: getEl("#rail-live").innerHTML };
};

// ── 1) Unread stopped error with no successor stays in 工作中 as a red row ──
let r = render([routerAgent, errAgent], [errWorker]);
assert.deepEqual(hrefIds(r.live), ["w2:p1"], "unread stopped error worker stays in 工作中");
assert.ok(rowOf(r.live, "w2:p1").includes("item-st-badge is-error") && rowOf(r.live, "w2:p1").includes(ERR), "error row keeps red badge + last_error: " + rowOf(r.live, "w2:p1"));
assert.ok(!hrefIds(r.recent).includes("w2:p1"), "unretired error worker is not duplicated under 散养的");

// ── 2) "retrying" is still running: never retires, even after being read ──
const retryAgent = { ...errAgent, pane_id: "w3:p1", name: "wk-retry", created_at: ts(11) };
const retryWorker = { ...errWorker, name: "wk-retry", pane_id: "w3:p1", status: "retrying", created_at: ts(11) };
r = render([routerAgent, errAgent, retryAgent], [errWorker, retryWorker]);
T.markHerdSeenForPane("w3:p1");
T.renderSide();
assert.ok(hrefIds(getEl("#live-list").innerHTML).includes("w3:p1"), "retrying worker keeps its row even after being read");

// ── 3) Human opened the drawer for the error state -> retires, red row lands under 散养的 ──
T.openWorkerDrawer({ worker: "wk-err", immediate: true });
T.closeWorkerDrawer({ immediate: true });
T.renderSide();
assert.deepEqual(hrefIds(getEl("#live-list").innerHTML), ["w3:p1"], "read stopped error worker retires from 工作中 while the retrying one stays");
assert.deepEqual(hrefIds(getEl("#rail-live").innerHTML), ["w3:p1"], "read stopped error worker retires from the icon rail too");
const seenRecent = rowOf(getEl("#recent-list").innerHTML, "w2:p1");
assert.ok(seenRecent, "retired error worker stays reviewable under 散养的");
assert.ok(seenRecent.includes("item-st-badge is-error") && seenRecent.includes(ERR), "retired row keeps red badge + last_error instead of being swallowed: " + seenRecent);

// A fresh pane reused for a new worker must not inherit the old seen signature.
r = render([routerAgent, { ...errAgent, created_at: ts(40), status: "idle" }], [{ ...errWorker, created_at: ts(40) }]);
assert.deepEqual(hrefIds(r.live), ["w2:p1"], "a newly spawned worker on the same pane is unread again");

// ── 4) Newer same-topic worker running -> 接棒, old error row retires without being read ──
// Forget the drawer read from step 3 so every takeover case below stands on its own.
storage.clear();
const succAgent = (over = {}) => ({ pane_id: "w4:p1", name: "wk-succ", kind: "claude", status: "working", is_agent: true, cwd: "/tmp/api", created_at: ts(20), topic: "写 token", ...over });
const succWorker = (over = {}) => ({ name: "wk-succ", kind: "claude", pane_id: "w4:p1", status: "working", ended: false, created_at: ts(20), topic: "写 token", task: "改派 claude 签发写 token", ...over });

r = render([routerAgent, errAgent, succAgent()], [errWorker, succWorker()]);
assert.deepEqual(hrefIds(r.live), ["w4:p1"], "running same-topic successor takes over; old error row retires");
assert.ok(rowOf(r.recent, "w2:p1").includes(ERR), "superseded error row keeps its last_error under 散养的");

// ── 5) Newer same-topic worker already finished -> still a takeover ──
r = render([routerAgent, errAgent, succAgent({ status: "done" })], [errWorker, succWorker({ status: "done" })]);
assert.deepEqual(hrefIds(r.live), ["w4:p1"], "finished same-topic successor also retires the old error row");

// ── 6) Guards: older / other-topic / itself-failed / ended successors do NOT retire ──
r = render([routerAgent, errAgent, succAgent({ created_at: ts(5) })], [errWorker, succWorker({ created_at: ts(5) })]);
assert.ok(hrefIds(r.live).includes("w2:p1"), "an OLDER same-topic worker is not a takeover");

r = render([routerAgent, errAgent, succAgent({ topic: "另一个话题" })], [errWorker, succWorker({ topic: "另一个话题" })]);
assert.ok(hrefIds(r.live).includes("w2:p1"), "a newer worker on another topic is not a takeover");

r = render([routerAgent, errAgent, succAgent({ status: "idle" })], [errWorker, succWorker({ status: "error", last_error: "boom" })]);
assert.ok(hrefIds(r.live).includes("w2:p1"), "a newer same-topic worker that also died on an error is not a takeover");

r = render([routerAgent, errAgent], [errWorker, succWorker({ ended: true, status: "gone", pane_id: "" })]);
assert.ok(hrefIds(r.live).includes("w2:p1"), "an ended (gone) same-topic worker is neither running nor finished");

// ── 7) The row being looked at right now never retires ──
T.setView("pane", "w2:p1");
T.markHerdSeenForPane("w2:p1");
T.renderSide();
assert.ok(hrefIds(getEl("#live-list").innerHTML).includes("w2:p1"), "the pane currently open stays in 工作中");
T.setView("collie", null);

// ── 8) Generated demo bundle carries the same logic ──
assert.ok(demoAppSrc.includes("shouldRetireErrorWorker") && demoAppSrc.includes("ERR_TAKEOVER_STATUS"), "docs/demo/app.js synced with error retirement");

console.log("OK: stopped error workers retire from 工作中 once read or superseded, and stay reviewable under 散养的");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("sidebar error worker retire test failed: %v\n%s", err, string(out))
	}
	t.Logf("%s", string(out))
}
