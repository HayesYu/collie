package collie

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWebMemoryUXContractsAndBehavior(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const vm = require("vm");
const assert = require("assert");

const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();

// ─── 1. Static CSS contracts (minimal paper-flow, 0 reflow, monochrome, highlight & native dialog) ───
assert.ok(cssSrc.includes("::highlight(mem-search)"), "CSS must style ::highlight(mem-search)");
assert.ok(cssSrc.includes("mark.mem-hl"), "CSS must provide mark.mem-hl fallback style");
assert.ok(cssSrc.includes("#v-auto .mem-search {"), "CSS must define #v-auto .mem-search");
assert.ok(cssSrc.includes("#v-auto .mem-okr-stream {"), "CSS must define #v-auto .mem-okr-stream");
assert.ok(cssSrc.includes("#v-auto .mem-paper-row {"), "CSS must define #v-auto .mem-paper-row");
assert.ok(cssSrc.includes("#v-auto .mem-rules-paper {"), "CSS must define #v-auto .mem-rules-paper");
assert.ok(cssSrc.includes("#v-auto .mem-dream-row {"), "CSS must define #v-auto .mem-dream-row");
assert.ok(cssSrc.includes("#v-auto .mem-reader-pane {"), "CSS must define #v-auto .mem-reader-pane");
assert.ok(cssSrc.includes("dialog.mem-reader-dialog {"), "CSS must define dialog.mem-reader-dialog");
assert.ok(cssSrc.includes("dialog.mem-reader-dialog:modal {\n  overscroll-behavior: contain;"), "mobile reader dialog must contain overscroll");
assert.ok(!/dialog\.mem-reader-dialog::backdrop\s*\{[^}]*transition-property:\s*background-color/i.test(cssSrc), "reader dialog backdrop must animate GPU opacity, not background-color");

function cssBlock(selector) {
  const esc = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const m = cssSrc.match(new RegExp(esc + "\\s*\\{([^}]*)\\}"));
  assert.ok(m, "expected CSS block for " + selector);
  return m[1];
}
// Restrained monochrome chrome: search, paper rows, rules, dreams & reader pane must stay monochrome without --attn
for (const sel of ["#v-auto .mem-search", "#v-auto .mem-paper-row", "#v-auto .mem-rules-paper", "#v-auto .mem-dream-row", "#v-auto .mem-reader-pane"]) {
  assert.ok(!cssBlock(sel).includes("--attn"), sel + " must stay restrained monochrome without --attn");
}
// Zero layout reflow transitions on grid/toolbar width
assert.ok(!cssBlock("#v-auto .mem-toolbar-inner").includes("transition"), ".mem-toolbar-inner must not animate max-width");
assert.ok(!cssBlock("#v-auto .mem-grid").includes("transition"), ".mem-grid must not animate max-width");

// ─── 2. Load web/app.js in sandboxed VM and verify parsers, minimal v2 HTML & reader/editor interactions ───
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
  const listeners = new Map();
  const attrs = new Map();
  const el = {
    id,
    tagName: "DIV",
    value: "",
    textContent: "",
    innerHTML: "",
    hidden: false,
    disabled: false,
    checked: false,
    open: false,
    className: "",
    title: "",
    style: { setProperty() {}, removeProperty() {} },
    dataset: {},
    classList: makeClassList(),
    children: [],
    scrollTop: 0,
    scrollHeight: 200,
    clientHeight: 200,
    clientWidth: 1200,
    offsetWidth: 1200,
    offsetParent: {},
    isConnected: true,
    _qs: {},
    _qsa: {},
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const list = listeners.get(type);
      if (!list) return;
      const idx = list.indexOf(fn);
      if (idx >= 0) list.splice(idx, 1);
    },
    dispatch(type, ev = {}) {
      const e = {
        type,
        target: el,
        currentTarget: el,
        defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() {},
        composedPath: () => [el],
        ...ev,
      };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    querySelector(sel) {
      if (el._qs[sel]) return el._qs[sel];
      const child = makeEl(id + ":" + sel);
      el._qs[sel] = child;
      return child;
    },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; },
    contains() { return false; },
    append() {},
    remove() {},
    after() {},
    focus() { el._focused = true; },
    blur() { el._blurred = true; },
    showModal() { el.open = true; },
    close() { el.open = false; },
    setSelectionRange(a, b) { el._sel = [a, b]; },
    click() {},
    scrollIntoView() {},
    getBoundingClientRect() { return { top: 0, bottom: 40, left: 0, right: el.clientWidth, width: el.clientWidth, height: 40 }; },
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

for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"]]) {
  const f = getEl(formSel);
  f._qs["textarea"] = getEl(inputSel);
  f._qs[".send"] = formSel === "#td-composer" ? getEl("#td-send") : makeEl(formSel + " .send");
  f._qs[".files"] = makeEl(formSel + " .files");
  f._qs[".attach"] = makeEl(formSel + " .attach");
  f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
}
getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");

const storage = new Map();
const highlightMap = new Map();
const apiPosts = [];
let mockMem = null;

const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => makeEl(tag),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener() {},
  removeEventListener() {},
};

const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; },
  cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/auto", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/auto", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { platform: "MacIntel", clipboard: { writeText: async () => {} } },
  isSecureContext: true,
  innerWidth: 1440,
  innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true, highlights: highlightMap },
  HTMLDialogElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, atob, AbortController,
  crypto: { randomUUID: () => "mem-ux-uuid" },
  performance: { now: () => 0 },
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
  getComputedStyle: () => ({ getPropertyValue: () => "", lineHeight: "21px" }),
  addEventListener() {},
  removeEventListener() {},
  dispatchEvent() {},
  fetch: async (url, init = {}) => {
    const method = (init.method || "GET").toUpperCase();
    if (String(url).includes("/api/super/memory") && method === "POST") {
      const body = JSON.parse(init.body || "{}");
      apiPosts.push(body);
      if (mockMem && body.path) {
        const f = mockMem.files.find((x) => x.name === body.path);
        if (f) f.text = body.text;
      }
      return { ok: true, status: 200, json: async () => ({ ok: true }), text: async () => '{"ok":true}' };
    }
    if (String(url).includes("/api/super/memory")) {
      return { ok: true, status: 200, json: async () => mockMem, text: async () => JSON.stringify(mockMem) };
    }
    return { ok: true, status: 200, json: async () => ({ ok: true }), text: async () => '{"ok":true}' };
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
assert.ok(appSrc.includes(marker), "expected boot() tail in web/app.js");
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__test = { parseInstructions, removeInstructionLines, lineRangeOffsets, parseOkrSummary, parseMessagesLines, extractDreamSummary, formatDreamStamp, renderMemoryHTML, renderMemoryToolbarState, buildMemorySnippet, openMemoryReader, saveMemoryReader, closeMemoryReader, setMemData: (d) => { memData = d; }, setView: (v) => { view = v; }, setAutoTab: (t) => { autoTab = t; }, getMemSelectedPath: () => memSelectedPath, getMemEditing: () => memEditing };\n})();"
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });

const T = ctx.__test;

// 2a) parseInstructions: splits explicit vs (inferred) prefix/suffix/full-width + nested sub-bullets, preserves code blocks
const sampleIns = [
  "# 你的约定",
  "- 发布说明用中文，每条一句话",
  "- (inferred) 优先在 devbox 上跑测试",
  "  - 界面相关改动放 macbook",
  "- （inferred）：汇报时先给结论再展开细节",
  "- 动生产数据库前先问我",
  "- 合并前确认单测通过（inferred）。",
  "",
  "~~~text",
  "- not a bullet inside code fence",
  "~~~",
].join("\n").replace(/~~~/g, "\x60\x60\x60") + "\n";

const parsed = T.parseInstructions(sampleIns);
assert.equal(parsed.explicit.length, 2, "expected 2 explicit rules");
assert.equal(parsed.inferred.length, 3, "expected 3 inferred rules");
assert.equal(parsed.extraBlocks.length, 1, "code fence block must be preserved as extraBlock");
assert.equal(parsed.explicit[0].text, "发布说明用中文，每条一句话");
assert.equal(parsed.explicit[1].text, "动生产数据库前先问我");
assert.equal(parsed.inferred[0].text, "优先在 devbox 上跑测试");
assert.equal(parsed.inferred[0].startLine, 2);
assert.equal(parsed.inferred[0].endLine, 3, "nested sub-bullet must stay attached to parent inferred item");
assert.equal(parsed.inferred[1].text, "汇报时先给结论再展开细节");
assert.equal(parsed.inferred[2].text, "合并前确认单测通过。");

// 2b) removeInstructionLines & lineRangeOffsets remain intact
const afterDel = T.removeInstructionLines(sampleIns, 2, 3);
assert.ok(!afterDel.includes("优先在 devbox 上跑测试"), "deleted parent line must be gone");
assert.ok(!afterDel.includes("界面相关改动放 macbook"), "deleted nested sub-bullet must be gone");
assert.ok(afterDel.includes("- 发布说明用中文，每条一句话"), "explicit rule must remain verbatim");
const off = T.lineRangeOffsets(sampleIns, 1, 1);
assert.equal(sampleIns.slice(off.start, off.end), "- 发布说明用中文，每条一句话");

// 2c) parseOkrSummary & extractDreamSummary
const sampleOkr = [
  "# Q4 活跃目标",
  "## O1 · 发布 shop-api v1.4 稳定版",
  "- [x] 整理 27 个提交生成中文发布说明",
  "- [ ] 修复 /orders 游标分页并跑 200 次压力回归",
  "## 移动端首屏加载达标",
  "- [x] 校准暗色模式对比度",
].join("\n");
const okrItems = T.parseOkrSummary(sampleOkr);
assert.equal(okrItems.length, 2);
assert.equal(okrItems[0].title, "发布 shop-api v1.4 稳定版", "must strip O1 prefix cleanly");
assert.equal(okrItems[0].focus, "修复 /orders 游标分页并跑 200 次压力回归");
assert.equal(okrItems[1].focus, "");
assert.equal(okrItems[1].fallback, "校准暗色模式对比度");

const dreamEntry = {
  name: "2026-11-27-0400.md",
  text: [
    "# 2026-11-27 做梦日记",
    "整理了分页测试笔记并归档 1 个已完成任务。",
    "",
    "- notes/shop-api.md：补充同秒订单按 id 二次排序说明",
    "- instructions.md：新增 1 条推断习惯 (inferred)",
    "- tasks/done/dark-mode.md：归档已完成任务",
    "- notes/machines.md：更新工具清单（第 4 条不应挤进前 3 要点）",
  ].join("\n"),
};
const dSum = T.extractDreamSummary(dreamEntry);
assert.equal(dSum.stamp, "2026-11-27 04:00");
assert.equal(dSum.headline, "整理了分页测试笔记并归档 1 个已完成任务。");
assert.equal(dSum.points.length, 3, "summary points must be capped at 3");

// 2d) renderMemoryHTML: minimal four-section paper stream vs flat search results
const nowIso = new Date().toISOString();
mockMem = {
  dir: "~/.collie",
  up_front: 4096,
  messages: 1024,
  loaded: 5120,
  budget: 10240,
  dreaming: false,
  last_dream: nowIso,
  next_dream: nowIso,
  dreams: [dreamEntry],
  files: [
    { name: "okr.md", text: sampleOkr, size: 320, mod: nowIso },
    { name: "instructions.md", text: sampleIns, size: 512, mod: nowIso },
    { name: "tasks/v1.4-release.md", text: "# v1.4 发布\n- [ ] 核对分页压测脚本", size: 256, mod: nowIso },
    { name: "notes/index.md", text: "# 索引\n- shop-api.md：订单分页与索引", size: 128, mod: nowIso },
    { name: "notes/shop-api.md", text: "# shop-api\n- 同一秒内订单排序必须加 id 兜底", size: 256, mod: nowIso },
    { name: "tasks/done/ci-cache.md", text: "# CI 缓存提速\n已完成：构建从 9 分钟降到 4 分钟。", size: 180, mod: nowIso },
    { name: "messages.md", text: "# recent\n- 11-27 09:00 [chat:main] 已完成回归", size: 120, mod: nowIso },
  ],
};

const idle = T.renderMemoryHTML(mockMem, "");
assert.equal(idle.searching, false);
assert.equal(idle.overBudget, false);
assert.ok(!idle.html.includes("mem-status-card") && !idle.html.includes("mem-meter"), "minimal v2 omits persistent status card and progress bar");
assert.ok(idle.html.includes('class="mem-okr-stream"') && idle.html.includes("发布 shop-api v1.4 稳定版") && idle.html.includes("焦点："), "Section 1 renders pure-text OKR summary");
assert.ok(idle.html.includes('class="mem-paper-row"') && idle.html.includes('data-open-path="tasks/v1.4-release.md"'), "Section 2 renders active task two-line paper row");
assert.ok(idle.html.includes('id="mem-done-fold"') && idle.html.includes("已完成归档 (1)"), "Section 2 includes inline quiet archive disclosure");
assert.ok(idle.html.includes('class="mem-rules-paper"') && idle.html.includes("（自动提炼）"), "Section 3 renders unwrapped plain standing rules with subtle inferred note");
assert.ok(!idle.html.includes("mem-ins-del") && !idle.html.includes("mem-ins-tag"), "Section 3 removes pill tags and per-row button groups");
assert.ok(idle.html.includes('data-open-path="notes/shop-api.md"') && idle.html.includes("订单分页与索引"), "Section 4 enriches notes with notes/index.md summaries");
assert.ok(idle.html.includes('class="mem-dream-row"') && idle.html.includes('data-open-path="dreams/2026-11-27-0400.md"'), "Section 4B renders minimal dream rows");
assert.ok(idle.html.includes('class="mem-msg-footnote"') && idle.html.includes('id="mem-msg-fold"'), "messages.md renders as bottom collapsible read-only footnote");

// Conditional over-budget notice only appears when up_front > budget
const mockShell = makeEl("mem-shell");
const noticeEl = makeEl("mem-budget-notice");
mockShell._qs["#mem-budget-notice"] = noticeEl;
T.renderMemoryToolbarState(mockShell, mockMem, idle);
assert.equal(noticeEl.hidden, true, "budget notice must stay hidden when within 10 KB");
const overRes = T.renderMemoryHTML({ ...mockMem, up_front: 12000 }, "");
assert.equal(overRes.overBudget, true);
T.renderMemoryToolbarState(mockShell, { ...mockMem, up_front: 12000 }, overRes);
assert.equal(noticeEl.hidden, false, "budget notice appears gently when > 10 KB");
assert.ok(noticeEl.textContent.includes("10 KB"), "over-budget notice mentions 10 KB cap");

// Search across done task + notes + dreams + instructions
const hitDone = T.renderMemoryHTML(mockMem, "缓存提速");
assert.equal(hitDone.searching, true);
assert.equal(hitDone.matchedFiles, 1, "expected 1 matched done task");
assert.ok(hitDone.html.includes("搜索结果") && hitDone.html.includes('data-open-path="tasks/done/ci-cache.md"'), "search surfaces matched done task in flat results");

// Multi-term search matching path + body
const hitMulti = T.renderMemoryHTML(mockMem, "shop-api 兜底");
assert.equal(hitMulti.matchedFiles, 1);
assert.ok(hitMulti.html.includes('data-open-path="notes/shop-api.md"'), "multi-term search must match across path and body");

// Search matching dream journal
const hitDream = T.renderMemoryHTML(mockMem, "归档 1 个");
assert.equal(hitDream.matchedFiles, 1);
assert.ok(hitDream.html.includes('data-open-path="dreams/2026-11-27-0400.md"'), "dream journal search matches dream entry");

// Empty search result state + XSS safety
const hitNone = T.renderMemoryHTML(mockMem, "不存在的关键词xyz");
assert.equal(hitNone.matchedFiles, 0);
assert.ok(hitNone.html.includes("未找到包含「不存在的关键词xyz」的记忆"), "empty search must show friendly empty state");
assert.ok(hitNone.html.includes('data-act="mem-search-clear"'), "empty search must offer clear button");
const xss = T.renderMemoryHTML(mockMem, "<img src=x onerror=alert(1)>");
assert.ok(!xss.html.includes("<img src=x"), "search query must be HTML-escaped in empty state");

// 2e) Paper Reader open -> edit -> save -> POST /api/super/memory
(async () => {
  T.setView("auto");
  T.setAutoTab("memory");
  T.setMemData(mockMem);
  getEl("#mem-shell").clientWidth = 1200;
  await T.openMemoryReader("instructions.md", { edit: true });
  assert.equal(T.getMemSelectedPath(), "instructions.md");
  assert.equal(T.getMemEditing(), true);
  assert.ok(getEl("#mem-shell").classList.contains("has-reader"), "desktop reader opens same-plane split pane");
  assert.ok(getEl("#mem-reader-pane").innerHTML.includes('id="mem-reader-edit-form"'), "edit mode renders markdown light editor");

  await T.saveMemoryReader("instructions.md", "# 长期约定\n- 极简纸面排版\n");
  assert.equal(apiPosts.length, 1, "saving must POST /api/super/memory");
  assert.equal(apiPosts[0].path, "instructions.md");
  assert.ok(apiPosts[0].text.includes("极简纸面排版"));
  assert.equal(T.getMemEditing(), false, "saving exits edit mode back to paper reader");

  // Narrow viewport opens native <dialog> bottom sheet
  getEl("#mem-shell").clientWidth = 390;
  await T.openMemoryReader("tasks/v1.4-release.md", { edit: false });
  assert.equal(getEl("#mem-reader-dialog").open, true, "narrow viewport opens native <dialog> bottom sheet");
  T.closeMemoryReader({ silent: true });
  assert.equal(T.getMemSelectedPath(), null);
  assert.equal(getEl("#mem-reader-dialog").open, false);

  console.log("ALL MEMORY MINIMAL V2 UX TESTS PASSED");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node memory ux test failed: %v\n%s", err, out)
	}
}
