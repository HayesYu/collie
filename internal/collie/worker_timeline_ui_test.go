package collie

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWebWorkerTimelineAndCoTContracts(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");

const cssSrc = fs.readFileSync("web/app.css", "utf8");
const appSrc = fs.readFileSync("web/app.js", "utf8");
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");
const demoI18nSrc = fs.readFileSync("docs/demo/i18n.js", "utf8");

// ─── 1. Static CSS, i18n & Demo Sync Contracts ───
for (const [name, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(src.includes("@keyframes tl-breathe") && src.includes("@keyframes tl-reveal"), name + " must declare GPU timeline keyframes");
  assert.ok(src.includes("html.is-bg .tl-node-live::after") && src.includes(".side-drawer.is-sheet-opening .tl-node-live::after"), name + " must pause breathing ring when hidden or sheet sliding");
  assert.ok(src.includes("#wd-thread > .turn,") && src.includes("contain: layout style;"), name + " must isolate .turn blocks with contain: layout style");
  assert.ok(!/\.tl-[^{]*:has\(/.test(src) && !/\.turn[^{]*:has\(/.test(src), name + " must not use :has() on timeline selectors");
  assert.ok(!/\.tl-[^{]*\{[^}]*transition:[^;]*(?:max-height|height|block-size)/i.test(src), name + " must never animate height/max-height/block-size on .tl-* disclosures");
  assert.ok(!/#wd-thread[^{]*\{[^}]*content-visibility:\s*auto/.test(src), name + " must never apply content-visibility: auto to #wd-thread");
}

// Verify full bilingual tl.* keys in web/i18n.js & docs/demo/i18n.js
for (const [name, src] of [["web/i18n.js", i18nSrc], ["docs/demo/i18n.js", demoI18nSrc]]) {
  const sbox = { window: {}, globalThis: {}, localStorage: { getItem: () => null, setItem() {} } };
  vm.runInNewContext(src, sbox, { filename: name });
  const D = sbox.globalThis.CollieI18n.D;
  for (const key of [
    "tl.verbThought", "tl.verbRead", "tl.verbSearch", "tl.verbEdit", "tl.verbExec",
    "tl.verbSubagent", "tl.verbWeb", "tl.thinking", "tl.doneThoughtAndSteps",
    "tl.doneStepsOnly", "tl.doneThoughtOnly", "tl.earlierSteps", "tl.errCount",
    "tl.badgePass", "tl.badgeErr", "tl.changedFiles", "tl.changedOneFile",
  ]) {
    assert.ok(D.zh[key], name + " missing zh key " + key);
    assert.ok(D.en[key], name + " missing en key " + key);
  }
}

assert.ok(demoCssSrc.startsWith(cssSrc), "docs/demo/app.css must start with web/app.css");
assert.ok(demoAppSrc.includes("function renderTurnTimelineSegment(") && demoAppSrc.includes("function syncTlTurnTransitions("), "docs/demo/app.js must be synced with worker timeline renderer");
assert.equal(i18nSrc, demoI18nSrc, "docs/demo/i18n.js must match web/i18n.js");

// ─── 2. Runtime VM Verification: Grouping, CoT, Diff, Lazy Hydrate, userPinned ───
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
function makeEl(id = "", tagName = "DIV") {
  const listeners = new Map(), attrs = new Map(), styles = new Map();
  let _html = "", _text = "";
  const el = {
    id, tagName, localName: tagName.toLowerCase(), nodeType: 1,
    hidden: false, inert: false, disabled: false, value: "", tabIndex: 0,
    title: "", href: "", className: "",
    scrollTop: 0, scrollLeft: 0, clientWidth: 480, clientHeight: 720, scrollWidth: 480, scrollHeight: 720,
    dataset: {}, children: [], parentElement: null, isConnected: true,
    classList: makeClassList(),
    style: {
      setProperty: (k, v) => styles.set(k, String(v)),
      removeProperty: (k) => styles.delete(k),
      getPropertyValue: (k) => styles.get(k) || "",
      transform: "", opacity: "", width: "", height: "", willChange: "", overflowAnchor: "",
    },
    get innerHTML() { return _html; },
    set innerHTML(v) { _html = String(v); },
    get textContent() { return _text; },
    set textContent(v) { _text = String(v); },
    get childElementCount() { return el.children.length || (_html ? 1 : 0); },
    setAttribute: (k, v) => attrs.set(k, String(v)),
    getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
    removeAttribute: (k) => attrs.delete(k),
    hasAttribute: (k) => attrs.has(k),
    addEventListener: (t, fn) => { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener: (t, fn) => { const arr = listeners.get(t); if (arr) listeners.set(t, arr.filter((f) => f !== fn)); },
    dispatch: (type, ev = {}) => {
      const e = { type, target: el, currentTarget: el, preventDefault() {}, stopPropagation() {}, ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    querySelector: (sel) => {
      if (sel === ".in-active-thread" || sel === ".thread-skel") return null;
      return getEl(id + ":" + sel);
    },
    querySelectorAll: () => [],
    closest: () => null,
    contains: (n) => n === el,
    focus: () => {},
    blur: () => {},
    append: (...ns) => { for (const n of ns) if (n && typeof n === "object") { n.parentElement = el; el.children.push(n); } },
    appendChild: (n) => { if (n && typeof n === "object") { n.parentElement = el; el.children.push(n); } return n; },
    removeChild: (n) => { el.children = el.children.filter((x) => x !== n); return n; },
    getBoundingClientRect: () => ({ top: 0, left: 0, right: 480, bottom: 720, width: 480, height: 720 }),
  };
  return el;
}

const byId = new Map();
const getEl = (sel) => {
  const key = String(sel || "");
  const id = key.startsWith("#") ? key.slice(1) : key;
  if (!byId.has(key)) byId.set(key, makeEl(id));
  return byId.get(key);
};
for (const id of [
  "app", "v-collie", "super-thread", "super-composer", "super-input", "super-send",
  "worker-drawer", "worker-scrim", "wd-thread", "wd-live", "thread",
]) {
  getEl("#" + id);
}

let copiedTexts = [];
const noop = () => {};
const storeMap = new Map();
const ctx = {
  console,
  setTimeout: () => 1, clearTimeout: noop,
  setInterval: () => 1, clearInterval: noop,
  requestAnimationFrame: () => 1, cancelAnimationFrame: noop,
  performance: { now: () => 1000 },
  innerWidth: 1440, innerHeight: 900, devicePixelRatio: 2,
  isSecureContext: true,
  navigator: {
    userAgent: "Mozilla/5.0",
    language: "zh-CN",
    languages: ["zh-CN"],
    clipboard: { writeText: async (s) => { copiedTexts.push(s); } },
  },
  location: { hash: "#/collie", origin: "http://127.0.0.1:8080", pathname: "/", search: "" },
  history: { state: {}, replaceState: noop, pushState: noop },
  localStorage: {
    getItem: (k) => (storeMap.has(k) ? storeMap.get(k) : null),
    setItem: (k, v) => storeMap.set(k, String(v)),
    removeItem: (k) => storeMap.delete(k),
  },
  sessionStorage: { getItem: () => null, setItem: noop, removeItem: noop },
  matchMedia: () => ({ matches: false, addEventListener: noop }),
  CSS: { escape: (s) => String(s) },
  URL, URLSearchParams, Event: class { constructor(t) { this.type = t; } },
  HTMLElement: { prototype: { onbeforematch: null } },
  HTMLDialogElement: { prototype: {} },
  ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  fetch: async () => ({ ok: true, json: async () => ({}), text: async () => "{}" }),
  addEventListener: noop, removeEventListener: noop, dispatchEvent: noop,
  document: {
    documentElement: makeEl("html", "HTML"),
    head: makeEl("head", "HEAD"),
    body: makeEl("body", "BODY"),
    activeElement: null,
    hidden: false,
    visibilityState: "visible",
    querySelector: (sel) => (sel.includes(".in-active-thread") ? null : getEl(sel)),
    querySelectorAll: () => [],
    createElement: (tag) => makeEl("", tag),
    addEventListener: noop, removeEventListener: noop,
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

// Load i18n first, then app.js exposing timeline helpers
vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const marker = "  boot();\n})();";
const expose = [
  "  globalThis.__tlTest = {",
  "    drawThread, groupThreadMsgs, ensureTlState, prefs,",
  "    setWorkerLive: (working, tail) => {",
  "      activeWorkerKey = 'wk-1'; wdWorkerName = 'wk-1'; wdPaneId = 'w5:p1';",
  "      state = { ok: true, agents: [{ pane_id: 'w5:p1', name: 'wk-1', kind: 'agy', status: working ? 'working' : 'idle', is_agent: true }], shells: [], machines: [] };",
  "      sup = { router: { alive: true, status: 'idle' }, entries: [], workers: [{ name: 'wk-1', pane_id: 'w5:p1', status: working ? 'working' : 'done' }] };",
  "      wdLastLive = working ? { status: 'working', tail: tail || '' } : null;",
  "    },",
  "  };",
  "})();",
].join("\n");
vm.runInNewContext(appSrc.replace(marker, expose), ctx, { filename: "web/app.js" });
const T = ctx.__tlTest;

const wdThread = getEl("#wd-thread");
T.setWorkerLive(true, "running 142/200 iterations");

const msgsTurn1And2Active = [
  // Turn 1 (done): 5 steps (thought, error bash, interim note, edit with diff, pass bash) + final reply
  { kind: "user", turn_id: "turn-1", text: "修复分页缓存键冲突并补单测" },
  { kind: "thought", turn_id: "turn-1", step_id: "t1-th1", summary: "检查 buildPageKey 键拼接逻辑", duration_ms: 2400, text: "先看 \x60buildPageKey\x60 是否遗漏了 \x60cursor\x60 参数。" },
  { kind: "tool", turn_id: "turn-1", step_id: "t1-err", name: "Bash", category: "command", input: "go test ./internal/cache", output: "FAIL: duplicate key", error: true, status: "error", duration_ms: 1900 },
  { kind: "assistant", turn_id: "turn-1", phase: "interim", text: "定位到 \x60buildPageKey\x60 缺少游标指纹，开始修改。" },
  { kind: "tool", turn_id: "turn-1", step_id: "t1-edit", name: "edit_file", category: "edit", input: "internal/cache/pager.go", output: "ok", duration_ms: 600, diff_stat: { added: 2, removed: 1 }, diff: "@@ -64,2 +64,3 @@\n-oldKey()\n+newKey()\n+cloneResp()" },
  { kind: "tool", turn_id: "turn-1", step_id: "t1-pass", name: "Bash", category: "command", input: "go test ./internal/cache", output: "PASS\nok kv-store/internal/cache 0.41s", duration_ms: 3100 },
  { kind: "assistant", turn_id: "turn-1", phase: "final", text: "已修复分页游标缓存键冲突，单测全部通过。" },

  // Turn 2 (active): 5 steps -> first 2 fold into .tl-earlier, tail 3 visible, last running
  { kind: "user", turn_id: "turn-2", text: "顺便跑一下 -race 压测" },
  { kind: "thought", turn_id: "turn-2", step_id: "t2-th1", summary: "梳理并发读锁边界", duration_ms: 1800, text: "检查 \x60PurgeExpired\x60 解锁后是否仍访问可变节点。" },
  { kind: "tool", turn_id: "turn-2", step_id: "t2-r1", name: "read_file", category: "read", input: "internal/cache/lru.go", output: "func PurgeExpired() {}", duration_ms: 200 },
  { kind: "thought", turn_id: "turn-2", step_id: "t2-th2", summary: "确认需要快照不可变条目后再派发回调", duration_ms: 2100, text: "在持锁区拷贝 \x60evictItem\x60，解锁后派发 \x60onEvict\x60。" },
  { kind: "tool", turn_id: "turn-2", step_id: "t2-edit", name: "edit_file", category: "edit", input: "internal/cache/lru.go", output: "ok", duration_ms: 500, diff_stat: { added: 4, removed: 2 }, diff: "@@ -108,2 +108,4 @@\n-stale := collect()\n-emit(stale)\n+evicted := detach()\n+for _, it := range evicted {\n+  cb(it.key, it.val)\n+}" },
  { kind: "tool", turn_id: "turn-2", step_id: "t2-run", name: "run_command", category: "command", input: "go test -race -count=200 ./internal/cache", status: "running", started_at: Date.now() - 3200 },
];

T.drawThread(msgsTurn1And2Active, wdThread);
const html1 = wdThread.innerHTML;

// Turn 1 assertions: collapsed single-line summary, amber error count, lazy body, L1 conclusion & file diff footer
assert.ok(html1.includes('data-turn-id="turn-1" data-turn-status="done"'), "turn-1 rendered as done");
assert.ok(html1.includes('data-turn-det="turn-1">') && !html1.includes('data-turn-det="turn-1" open'), "historical turn-1 defaults collapsed");
assert.ok(html1.includes("思考并执行 5 步"), "historical turn-1 shows combined thought+steps summary");
assert.ok(html1.includes("1 处异常"), "historical turn-1 surfaces amber error count");
assert.ok(html1.includes('data-lazy-turn="turn-1"'), "collapsed historical turn-1 uses lazy hydration");
assert.ok(html1.includes("已修复分页游标缓存键冲突，单测全部通过。"), "L1 conclusion prose visible");
assert.ok(html1.includes("变更 1 个文件") && html1.includes("+2") && html1.includes("-1"), "L1 footer meta shows changed file diff stat");
assert.ok(!/<summary[\s\S]*?<h[1-6]\b/i.test(html1), "no headings inside <summary>");
assert.ok(!/<details[^>]*\sname=/.test(html1), "no exclusive accordion name= attribute");

// Turn 2 assertions: active turn, earlier 2 steps folded, tail 3 visible, breathing ring, CoT hairline, Unified Diff table
assert.ok(html1.includes('data-turn-id="turn-2" data-turn-status="active"'), "turn-2 rendered as active");
assert.ok(html1.includes('data-earlier-turn="turn-2"') && html1.includes("已执行前 2 步"), "active turn folds earlier 2 steps");
assert.ok(html1.includes('data-lazy-earlier="turn-2"'), "collapsed earlier steps use lazy hydration");
assert.ok(html1.includes('data-det-step="t2-th2"') && html1.includes('class="cot-box"') && html1.includes("<code>evictItem</code>"), "CoT step renders hairline box with inline code");
assert.ok(html1.includes('class="diff-lines"') && html1.includes('class="diff-row is-hunk"') && html1.includes('class="diff-row is-add"') && html1.includes('class="diff-row is-del"'), "Edit tool renders Unified Diff with line numbers");
assert.ok(html1.includes('data-copy-step="t2-edit"'), "Tool panel includes copy button");
assert.ok(html1.includes('class="tl-node-live"') && html1.includes("running 142/200 iterations"), "Running step shows concentric breathing node & live whisper");

// Verify lazy hydration of collapsed Turn 1 on toggle event
const lazyBodyEl = makeEl("lazy-body");
lazyBodyEl.dataset.lazyTurn = "turn-1";
const doneDetEl = makeEl("done-det", "DETAILS");
doneDetEl.open = true;
doneDetEl.classList.add("tl-done-group");
doneDetEl.dataset.turnDet = "turn-1";
doneDetEl.querySelector = (sel) => (sel.includes("data-lazy-turn") ? lazyBodyEl : null);
wdThread.dispatch("toggle", { target: doneDetEl });
assert.ok(lazyBodyEl.innerHTML.includes("检查 buildPageKey 键拼接逻辑") && lazyBodyEl.innerHTML.includes("internal/cache/pager.go"), "expanding collapsed historical turn lazy-hydrates its steps");
assert.equal(lazyBodyEl.dataset.lazyTurn, undefined, "data-lazy-turn cleared after hydration");

// Verify copy button copies unified diff payload
const copyBtn = makeEl("copy-btn", "BUTTON");
copyBtn.dataset.copyStep = "t2-edit";
copyBtn.closest = (sel) => (sel === "[data-copy-step]" ? copyBtn : null);
wdThread.dispatch("click", { target: copyBtn });
assert.ok(copiedTexts.length === 1 && copiedTexts[0].includes("evicted := detach()"), "clicking copy button copies step diff payload");

// ─── 3. userPinned Lifecycle Tests ───
// 3a) Unpinned active turn auto-collapses when completing (active -> done)
T.setWorkerLive(false, "");
const msgsTurn2Completed = msgsTurn1And2Active.map((m) =>
  m.step_id === "t2-run" ? { ...m, status: "done", output: "PASS\nok kv-store/internal/cache 4.2s", duration_ms: 4200 } : m
).concat([{ kind: "assistant", turn_id: "turn-2", phase: "final", text: "200 轮 -race 压测全部通过。" }]);

T.drawThread(msgsTurn2Completed, wdThread);
const htmlAutoCollapse = wdThread.innerHTML;
assert.ok(htmlAutoCollapse.includes('data-turn-id="turn-2" data-turn-status="done"'), "turn-2 transitioned to done");
assert.ok(htmlAutoCollapse.includes('data-turn-det="turn-2">') && !htmlAutoCollapse.includes('data-turn-det="turn-2" open'), "unpinned turn-2 auto-collapses on completion");
assert.ok(htmlAutoCollapse.includes("200 轮 -race 压测全部通过。"), "final conclusion remains visible in L1");

// 3b) Pinned active turn (user expanded a step while active) MUST stay open on completion!
wdThread._tlState = null; wdThread._sig = ""; wdThread._dataSigAll = ""; wdThread._blocks = null;
T.setWorkerLive(true, "running");
T.drawThread(msgsTurn1And2Active, wdThread);
const stepDetEl = makeEl("step-det", "DETAILS");
stepDetEl.open = true;
stepDetEl.classList.add("tl-step-det");
stepDetEl.dataset.detStep = "t2-th2";
stepDetEl.dataset.stepTurn = "turn-2";
wdThread.dispatch("toggle", { target: stepDetEl });
assert.equal(wdThread._tlState.pinnedTurnIds.has("turn-2"), true, "expanding a step in active turn sets userPinned");

T.setWorkerLive(false, "");
T.drawThread(msgsTurn2Completed, wdThread);
const htmlPinned = wdThread.innerHTML;
assert.ok(htmlPinned.includes('data-turn-det="turn-2" open'), "userPinned turn-2 MUST stay open after completing");

// ─── 4. Legacy Server Fallback (no turn_id / phase / category) ───
wdThread._tlState = null; wdThread._sig = ""; wdThread._dataSigAll = ""; wdThread._blocks = null;
const legacyMsgs = [
  { kind: "user", text: "check tests" },
  { kind: "assistant", text: "Checking now." },
  { kind: "tool", name: "Bash", input: "go test ./...", output: "ok" },
  { kind: "assistant", text: "All tests passed." },
];
const legacyGroups = T.groupThreadMsgs(legacyMsgs, { isLiveWorking: false });
assert.equal(legacyGroups.length, 1, "legacy messages group into 1 turn");
assert.equal(legacyGroups[0].replies.length, 1, "only trailing assistant is L1 final reply");
assert.equal(legacyGroups[0].segments[0].kind, "steps", "interim assistant + tool grouped into timeline steps");
assert.equal(legacyGroups[0].segments[0].steps.length, 2, "interim assistant promoted to rail note alongside tool");

// ─── 5. English Locale Rendering Verification ───
ctx.CollieI18n.setLang("en", { persist: false, notify: false });
wdThread._tlState = null; wdThread._sig = ""; wdThread._dataSigAll = ""; wdThread._blocks = null;
T.setWorkerLive(true, "running 142/200 iterations");
T.drawThread(msgsTurn1And2Active, wdThread);
const htmlEn = wdThread.innerHTML;
assert.ok(htmlEn.includes("Thought &amp; ran 5 steps"), "en locale renders completed turn summary");
assert.ok(htmlEn.includes("1 error") && !htmlEn.includes("1 errors"), "en locale renders singular error count");
assert.ok(htmlEn.includes("2 earlier steps"), "en locale renders active turn earlier fold");
assert.ok(htmlEn.includes("1 file changed"), "en locale renders changed file footer");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worker timeline UI contract test failed: %v\n%s", err, out)
	}
}
