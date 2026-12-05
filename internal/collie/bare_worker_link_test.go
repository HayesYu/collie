package collie

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWebBareKnownWorkerNameAutoLinkify(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}

	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");

function makeEl(id = "", tag = "DIV") {
  const cls = new Set();
  const el = {
    id, tagName: tag, nodeType: 1, hidden: false, disabled: false, open: false, value: "",
    textContent: "", innerHTML: "", title: "", href: "", dataset: {}, children: [],
    style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => "" },
    classList: {
      add: (...cs) => cs.forEach((c) => c && cls.add(c)),
      remove: (...cs) => cs.forEach((c) => c && cls.delete(c)),
      toggle: (c, f) => { const on = f === undefined ? !cls.has(c) : !!f; if (on) cls.add(c); else cls.delete(c); return on; },
      contains: (c) => cls.has(c),
    },
    append() {}, appendChild(c) { return c; }, removeChild(c) { return c; },
    setAttribute() {}, getAttribute: () => null, removeAttribute() {}, hasAttribute: () => false,
    addEventListener() {}, removeEventListener() {},
    querySelector: (sel) => makeEl(sel), querySelectorAll: () => [], closest: () => null,
    getBoundingClientRect: () => ({ top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0 }),
  };
  return el;
}

const noop = () => {};
const els = new Map();
const getEl = (sel) => {
  if (!els.has(sel)) els.set(sel, makeEl(sel));
  return els.get(sel);
};

const ctx = {
  console, Math, Date, JSON, Object, Array, String, Number, Boolean, RegExp, Map, Set, WeakMap, WeakSet, Promise, Error, Symbol,
  parseInt, parseFloat, isNaN, isFinite, encodeURIComponent, decodeURIComponent,
  setTimeout: () => 0, clearTimeout: noop, setInterval: () => 0, clearInterval: noop,
  requestAnimationFrame: () => 0, cancelAnimationFrame: noop, queueMicrotask: (fn) => fn(),
  performance: { now: () => 1000 },
  innerWidth: 1280, innerHeight: 800, devicePixelRatio: 2,
  visualViewport: { height: 800, width: 1280, offsetTop: 0, scale: 1, addEventListener: noop, removeEventListener: noop },
  navigator: { userAgent: "Mozilla/5.0", platform: "MacIntel", language: "zh-CN", languages: ["zh-CN"], clipboard: { writeText: async () => {} } },
  location: { hash: "#/collie", origin: "http://127.0.0.1:7788", pathname: "/", search: "" },
  history: { state: {}, replaceState: noop, pushState: noop },
  localStorage: { getItem: () => null, setItem: noop, removeItem: noop },
  sessionStorage: { getItem: () => null, setItem: noop, removeItem: noop },
  matchMedia: () => ({ matches: false, addEventListener: noop }),
  CSS: { escape: (s) => String(s), supports: () => true },
  URL, URLSearchParams,
  Event: class { constructor(t) { this.type = t; } },
  HTMLElement: { prototype: {} }, HTMLDialogElement: { prototype: {} },
  ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  getComputedStyle: () => ({ opacity: "1", getPropertyValue: () => "" }),
  fetch: async () => ({ ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({ ok: true }), text: async () => "{}" }),
  addEventListener: noop, removeEventListener: noop, dispatchEvent: noop,
  document: {
    documentElement: makeEl("html", "HTML"),
    head: makeEl("head", "HEAD"),
    body: makeEl("body", "BODY"),
    hidden: false, visibilityState: "visible",
    querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
    querySelectorAll: () => [],
    getElementById: (id) => getEl("#" + id),
    createElement: (tag) => makeEl("", String(tag || "DIV").toUpperCase()),
    createDocumentFragment: () => makeEl("frag", "FRAGMENT"),
    addEventListener: noop, removeEventListener: noop,
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const marker = "  boot();\n})();";
const expose = [
  "  globalThis.__bw = {",
  "    md, mdCache, mdCacheWorkerKeys,",
  "    setWorkers: (ws) => { sup.workers = ws; },",
  "    setAgents: (as) => { state.agents = as; },",
  "  };",
  "})();",
].join("\n");
vm.runInNewContext(appSrc.replace(marker, expose), ctx, { filename: "web/app.js" });

const T = ctx.__bw;

T.setWorkers([
  { name: "wk-alpha", label: "主修复任务", pane_id: "w1:p1", status: "working", ended: false },
  { name: "wk-alpha-sub", label: "子任务", pane_id: "w1:p2", status: "done", ended: false },
  { name: "amp", pane_id: "w1:p3", status: "idle", ended: false },
  { name: "10", pane_id: "w1:p4", status: "idle", ended: false },
]);
T.setAgents([
  { name: "agent-gamma", pane_id: "w2:p1", status: "working", is_agent: true },
  { name: "collie", pane_id: "r0:p0", status: "idle", is_agent: true },
]);

// 1. Bare worker name + fullwidth CJK parentheses / punctuation
{
  const html = T.md("已派给 wk-alpha（修复中），同时 wk-alpha-sub：已完成。");
  assert.ok(html.includes('<a class="worker-link has-code-link" href="#/p/w1%3Ap1" data-open-worker="wk-alpha" data-worker-status="working"'), "bare name before fullwidth （ renders clickable chip");
  assert.ok(html.includes('<code class="code-link">wk-alpha</code></a>（修复中）'), "keeps fullwidth （ immediately after chip");
  assert.ok(html.includes('data-open-worker="wk-alpha-sub" data-worker-status="done"'), "longer worker name wins over shorter prefix");
  assert.ok(html.includes('<code class="code-link">wk-alpha-sub</code></a>：已完成'), "keeps fullwidth colon after chip");
}

// 2. Bare worker name + spaces, start/end of line, trailing sentence dot, and bold emphasis
{
  const html = T.md("wk-alpha 跑完后通知 agent-gamma，详见 **wk-alpha**.");
  const matches = html.match(/data-open-worker="wk-alpha"/g) || [];
  assert.equal(matches.length, 2, "start-of-line and bold bare mentions both linkify");
  assert.ok(html.includes('<strong><a class="worker-link has-code-link"'), "bold wrapping bare worker name preserves <strong>");
  assert.ok(html.includes('data-open-worker="agent-gamma"'), "standalone known agent linkifies");
  assert.ok(html.includes('</code></a></strong>.'), "trailing sentence period stays outside chip");
}

// 3. Backtick inline code produces identical markup (no regression)
{
  const bare = T.md("检查 wk-alpha 状态");
  const ticked = T.md("检查 ` + "`wk-alpha`" + ` 状态");
  assert.equal(bare, ticked, "bare worker name produces exact same chip HTML as backticked inline code");
}

// 4. Router name must NOT linkify
{
  const html = T.md("请 collie 继续处理");
  assert.ok(!html.includes("worker-link"), "router name must not become a worker-link chip");
}

// 5. Prefix/suffix adhesion must NOT false-match
{
  const html = T.md("对比 my-wk-alpha、xwk-alpha、wk-alpha2、wk-alpha_v2、wk-alpha-extra、wk-alpha.js 和 foo.wk-alpha");
  assert.ok(!html.includes("worker-link"), "prefix/suffix/extension adhesion must NOT match: " + html);
}

// 6. URLs, file paths, Markdown links, and fenced code blocks must NOT double-wrap
{
  const html = T.md(
    "链接 https://example.com/wk-alpha/run 和 [查看 wk-alpha](https://example.com/wk-alpha) 路径 /tmp/wk-alpha/main.go 以及 ./src/wk-alpha.ts 和 src/wk-alpha.ts",
    { basePath: "/repo" }
  );
  assert.ok(!html.includes("worker-link"), "URL, Markdown link, absolute path, and relative paths must NOT be double-wrapped: " + html);
  assert.equal((html.match(/<a /g) || []).length, 4, "exactly 4 original links (URL, md link, abs file, rel file)");

  const fenced = T.md("` + "```" + `txt\nwk-alpha\n` + "```" + `");
  assert.ok(!fenced.includes("worker-link"), "fenced code block must NOT linkify worker names");
}

// 7. HTML entities & numeric stash tokens must NOT be corrupted even if a worker is named "amp" or "10"
{
  const html = T.md("A & B 使用 ` + "`foo`" + ` 和 ` + "`bar`" + ` 与 amp 和 10");
  assert.ok(html.includes("A &amp; B"), "HTML entity &amp; stays intact even when worker named amp exists");
  assert.ok(html.includes('data-open-worker="amp"'), "actual bare worker amp still linkifies");
  assert.ok(html.includes('data-open-worker="10"'), "actual bare numeric worker 10 still linkifies");
  assert.ok(!html.includes("\u0001"), "zero leaked stash placeholders");
}

// 8. Cache invalidation on status flip, worker removal, and post-render spawn (with unrelated cache isolation!)
{
  T.mdCache.clear();
  T.mdCacheWorkerKeys.clear();
  T.setWorkers([
    { name: "wk-flip", pane_id: "w3:p1", status: "working", ended: false },
  ]);
  const plainKey = "普通文本不包含任务名";
  const bareKey = "正在跟进 wk-flip（步骤一）";
  const preSpawnKey = "准备启动 wk-later（稍后）";

  T.md(plainKey);
  const h1 = T.md(bareKey);
  const hPre1 = T.md(preSpawnKey);
  assert.ok(h1.includes('data-open-worker="wk-flip" data-worker-status="working"'), "initial bare render is working");
  assert.ok(!hPre1.includes("worker-link"), "unknown bare name stays plain text before spawn");
  assert.ok(!T.mdCacheWorkerKeys.has(plainKey), "plain text not tracked in mdCacheWorkerKeys");

  // Put sentinel in plainKey to verify unrelated cache entry is NEVER evicted
  T.mdCache.set(plainKey, "SENTINEL_PLAIN");

  // Status flip: working -> ended
  T.setWorkers([
    { name: "wk-flip", pane_id: "w3:p1", status: "done", ended: true },
  ]);
  const h2 = T.md(bareKey);
  assert.ok(h2.includes('data-open-worker="wk-flip" data-worker-status="ended"'), "status flip invalidates cache and updates data-worker-status to ended");
  assert.equal(T.mdCache.get(plainKey), "SENTINEL_PLAIN", "status flip does NOT evict unrelated plain entry");

  // Spawn wk-later -> preSpawnKey upgrades to clickable chip, plainKey untouched
  T.setWorkers([
    { name: "wk-flip", pane_id: "w3:p1", status: "done", ended: true },
    { name: "wk-later", pane_id: "w3:p2", status: "working", ended: false },
  ]);
  const hPre2 = T.md(preSpawnKey);
  assert.ok(hPre2.includes('data-open-worker="wk-later" data-worker-status="working"'), "newly spawned worker invalidates prior bare mention and upgrades to chip");
  assert.equal(T.mdCache.get(plainKey), "SENTINEL_PLAIN", "spawning new worker does NOT evict unrelated plain entry");

  // Remove wk-flip -> bareKey reverts to plain text
  T.setWorkers([
    { name: "wk-later", pane_id: "w3:p2", status: "working", ended: false },
  ]);
  const h3 = T.md(bareKey);
  assert.ok(!h3.includes("worker-link"), "removed worker invalidates cache and reverts bare mention to plain text");
  assert.equal(T.mdCache.get(plainKey), "SENTINEL_PLAIN", "removing worker does NOT evict unrelated plain entry");
}

console.log("ALL_BARE_WORKER_LINK_VM_TESTS_OK");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bare worker link VM test failed: %v\n%s", err, string(out))
	}
	t.Log(string(out))
}
