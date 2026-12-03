package collie

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseOKRMarkdownObjectivesTriggersAndFallback(t *testing.T) {
	t.Parallel()

	raw := `# OKR — Active Objectives & Key Milestones

> Rolling maintenance: mark [x] when done, archive >3d into memory/okr-done.md.

## O1 · Core Experience & Performance
- ` + "`[x]`" + ` **Shipped v1.2 (12-01)**：All nodes green, zero regressions.
- ` + "`[ ]`" + ` **Safari keyboard regression suite**：触发＝条件已就绪（iOS viewport patch merged）.
- ` + "`[~]`" + ` **WebSocket reconnect backoff**：PR open, running soak test.
- ` + "`[ ]`" + ` **Frontend module split**：触发＝after v1.2 stabilizes 24h（keep zero build）.

## O2 · Reliability & Ops
- [ ] **Clean up orphan temp processes**：触发＝待确认是否保留崩溃日志目录.
- [ ] **Offline cache cold-start benchmark**: Trigger: IndexedDB shard PR merged (not ready yet)
- [x] **CI dependency cache**: Build time dropped from 9m to 4m.
`

	title, summary, objs, plans, counts := parseOKRMarkdown(raw, "~/.collie/router/memory/okr.md")
	if title != "OKR — Active Objectives & Key Milestones" {
		t.Fatalf("title = %q", title)
	}
	if !strings.Contains(summary, "Rolling maintenance") {
		t.Fatalf("summary = %q", summary)
	}
	if len(objs) != 2 {
		t.Fatalf("objectives len = %d, want 2", len(objs))
	}
	if objs[0].Title != "O1 · Core Experience & Performance" || objs[1].Title != "O2 · Reliability & Ops" {
		t.Fatalf("unexpected objective titles: %+v", objs)
	}

	// Within O1: [~] doing -> [ ] ready -> [ ] waiting -> [x] done.
	wantO1 := []struct {
		status string
		state  string
		title  string
	}{
		{"doing", "doing", "WebSocket reconnect backoff"},
		{"todo", "ready", "Safari keyboard regression suite"},
		{"todo", "waiting", "Frontend module split"},
		{"done", "done", "Shipped v1.2 (12-01)"},
	}
	if len(objs[0].Items) != len(wantO1) {
		t.Fatalf("O1 items len = %d, want %d", len(objs[0].Items), len(wantO1))
	}
	for i, w := range wantO1 {
		got := objs[0].Items[i]
		if got.Status != w.status || got.State != w.state || got.Title != w.title {
			t.Fatalf("O1[%d] = (%s, %s, %q), want (%s, %s, %q)", i, got.Status, got.State, got.Title, w.status, w.state, w.title)
		}
	}
	if objs[0].Items[1].Trigger != "条件已就绪" {
		t.Fatalf("ready trigger = %q, want 条件已就绪", objs[0].Items[1].Trigger)
	}
	if objs[0].Items[2].Trigger != "after v1.2 stabilizes 24h" && !strings.HasPrefix(objs[0].Items[2].Trigger, "after v1.2") {
		t.Fatalf("waiting trigger = %q", objs[0].Items[2].Trigger)
	}

	// Within O2: "待确认..." -> confirm, "not ready yet" MUST NOT classify as ready!
	if objs[1].Items[0].State != "confirm" {
		t.Fatalf("O2[0].State = %q, want confirm", objs[1].Items[0].State)
	}
	if objs[1].Items[1].State != "waiting" {
		t.Fatalf("O2[1].State = %q, want waiting (negated 'not ready yet' must not be ready)", objs[1].Items[1].State)
	}
	if objs[1].Items[2].Status != "done" || objs[1].Items[2].State != "done" {
		t.Fatalf("O2[2] = %+v, want done", objs[1].Items[2])
	}

	// Counts & flattened compact plan priority: ready first, then todo, then doing, then done.
	if counts.Total != 7 || counts.Todo != 4 || counts.Doing != 1 || counts.Done != 2 || counts.Ready != 1 {
		t.Fatalf("counts = %+v", counts)
	}
	if len(plans) != 7 {
		t.Fatalf("plans len = %d, want 7", len(plans))
	}
	if plans[0].Title != "Safari keyboard regression suite" || plans[0].State != "ready" {
		t.Fatalf("plans[0] = %+v, want ready item first", plans[0])
	}
	if plans[4].Status != "doing" || plans[5].Status != "done" || plans[6].Status != "done" {
		t.Fatalf("unexpected tail ordering: %+v", plans[4:])
	}

	// Fallback plain section format (## Plan Title + - 触发：...)
	plain := "## Run release perf audit\n- 触发：Ready after PR #42 merges\n- 原因：Verify scroll FPS\n"
	_, _, pObjs, pPlans, pCounts := parseOKRMarkdown(plain, "~/.collie/router/memory/okr.md")
	if len(pObjs) != 1 || len(pPlans) != 1 || pCounts.Ready != 1 {
		t.Fatalf("plain fallback failed: objs=%+v plans=%+v counts=%+v", pObjs, pPlans, pCounts)
	}
	if pPlans[0].Title != "Run release perf audit" || pPlans[0].State != "ready" {
		t.Fatalf("plain plan = %+v", pPlans[0])
	}
}

func TestNotebookAndMemoryAPIOKRIntegration(t *testing.T) {
	t.Parallel()
	sp, _, call := newPendingTestEnv(t)

	// 1. Without memory/okr.md: graceful empty state, sessionStart does not mention okr.md.
	if strings.Contains(sp.sessionStart(), "memory/okr.md") {
		t.Fatalf("sessionStart should not mention memory/okr.md when file is absent")
	}
	rec := call("GET", "/api/super/notebook", nil)
	if rec.Code != 200 {
		t.Fatalf("GET /api/super/notebook (empty) = %d: %s", rec.Code, rec.Body.String())
	}
	var nbEmpty notebookView
	if err := json.Unmarshal(rec.Body.Bytes(), &nbEmpty); err != nil {
		t.Fatal(err)
	}
	if nbEmpty.OKR == nil || nbEmpty.OKR.Exists || len(nbEmpty.Plans) != 0 {
		t.Fatalf("expected exists=false and empty plans, got okr=%+v plans=%+v", nbEmpty.OKR, nbEmpty.Plans)
	}

	// 2. Write memory/okr.md and memory/okr-done.md.
	if err := os.MkdirAll(sp.memDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	okrBody := "# OKR\n\n## O1 · Launch\n- `[~]` **Cut release**：Testing RC1.\n- `[ ]` **Publish docs**：触发＝条件已就绪。\n- `[x]` **Tag beta**：Done.\n"
	doneBody := "# OKR Done\n\n## O0 · Setup\n- `[x]` **Init repo**：Archived.\n"
	if err := os.WriteFile(filepath.Join(sp.memDir(), "okr.md"), []byte(okrBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sp.memDir(), "okr-done.md"), []byte(doneBody), 0o600); err != nil {
		t.Fatal(err)
	}

	// sessionStart mentions memory/okr.md when present.
	if !strings.Contains(sp.sessionStart(), "memory/okr.md") {
		t.Fatalf("sessionStart should include memory/okr.md when file exists: %s", sp.sessionStart())
	}

	// GET /api/super/notebook returns structured objectives, counts, plans, and archive paths.
	rec2 := call("GET", "/api/super/notebook", nil)
	if rec2.Code != 200 {
		t.Fatalf("GET /api/super/notebook = %d: %s", rec2.Code, rec2.Body.String())
	}
	var nb notebookView
	if err := json.Unmarshal(rec2.Body.Bytes(), &nb); err != nil {
		t.Fatal(err)
	}
	if nb.OKR == nil || !nb.OKR.Exists || !nb.OKR.DoneExists {
		t.Fatalf("expected okr.exists=true & done_exists=true, got %+v", nb.OKR)
	}
	if !strings.HasSuffix(nb.OKR.FilePath, "/okr.md") || !strings.HasSuffix(nb.OKR.DoneFilePath, "/okr-done.md") {
		t.Fatalf("unexpected file paths: %+v", nb.OKR)
	}
	if len(nb.OKR.Objectives) != 1 || len(nb.OKR.Objectives[0].Items) != 3 || nb.OKR.Counts.Ready != 1 {
		t.Fatalf("unexpected okr structure: %+v", nb.OKR)
	}
	if len(nb.Plans) != 3 || nb.Plans[0].Title != "Publish docs" || nb.Plans[0].State != "ready" {
		t.Fatalf("unexpected plans list: %+v", nb.Plans)
	}

	// GET /api/super/memory?summary=1 serves okr.md eagerly, okr-done.md as summary_only, plus structured okr field.
	memRec := call("GET", "/api/super/memory?summary=1", nil)
	if memRec.Code != 200 {
		t.Fatalf("GET /api/super/memory?summary=1 = %d", memRec.Code)
	}
	var memOut struct {
		Files []*memFile   `json:"files"`
		OKR   *notebookOKR `json:"okr"`
	}
	if err := json.Unmarshal(memRec.Body.Bytes(), &memOut); err != nil {
		t.Fatal(err)
	}
	if memOut.OKR == nil || !memOut.OKR.Exists || !memOut.OKR.DoneExists || memOut.OKR.Counts.Total != 3 {
		t.Fatalf("memory API okr field unexpected: %+v", memOut.OKR)
	}
	var foundOKR, foundDone *memFile
	for _, f := range memOut.Files {
		if f.Name == "okr.md" {
			foundOKR = f
		} else if f.Name == "okr-done.md" {
			foundDone = f
		}
	}
	if foundOKR == nil || foundOKR.SummaryOnly || !strings.Contains(foundOKR.Text, "Publish docs") {
		t.Fatalf("okr.md should be loaded up-front in memory summary mode: %+v", foundOKR)
	}
	if foundDone == nil || !foundDone.SummaryOnly {
		t.Fatalf("okr-done.md should be summary_only in memory summary mode: %+v", foundDone)
	}

	// GET /api/super/memory/file reads both okr.md and okr-done.md cleanly.
	for _, p := range []string{"okr.md", "okr-done.md"} {
		fr := call("GET", "/api/super/memory/file?path="+p, nil)
		if fr.Code != 200 {
			t.Fatalf("GET /api/super/memory/file?path=%s = %d: %s", p, fr.Code, fr.Body.String())
		}
	}

	// ROUTER.md & dreamPrompt include open-source generic OKR guidance.
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatal(err)
	}
	rBytes, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatal(err)
	}
	rDoc := string(rBytes)
	for _, want := range []string{"okr.md", "okr-done.md", "[x]`/`[~]`/`[ ]"} {
		if !strings.Contains(rDoc, want) {
			t.Fatalf("ROUTER.md missing %q", want)
		}
	}
	dPrompt := renderDreamPrompt("2026-12-03-0400", "collie", 10, "", false)
	for _, want := range []string{"memory/okr.md", "memory/okr-done.md", "never silently delete or rewrite unconfirmed objectives"} {
		if !strings.Contains(dPrompt, want) {
			t.Fatalf("dreamPrompt missing %q", want)
		}
	}
	_ = httptest.NewRecorder()
}

func TestWebNotesSchemeAOKRContracts(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	rootDir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const rootDir = process.argv[1];
const htmlSrc = fs.readFileSync(path.join(rootDir, "web", "index.html"), "utf8");
const demoHtmlSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "index.html"), "utf8");
const cssSrc = require(path.resolve(rootDir, "scripts/web-bundle.cjs")).readWebAppCSS(rootDir);
const i18nSrc = fs.readFileSync(path.join(rootDir, "web", "i18n.js"), "utf8");

// 1) Scheme A static contract: ZERO 3rd tab; default remains 话题; 规划中 sits inline inside #np-panel-tasks below #np-tasks-list
for (const [label, src] of [["web/index.html", htmlSrc], ["docs/demo/index.html", demoHtmlSrc]]) {
  const tabsBlock = src.match(/<div class="np-slash-tabs" id="np-tabs"[\s\S]*?<\/div>/);
  assert.ok(tabsBlock, label + ": #np-tabs exists");
  const tabMatches = tabsBlock[0].match(/role="tab"/g) || [];
  assert.equal(tabMatches.length, 2, label + ": #np-tabs MUST have exactly 2 tabs (话题 / 进行中), NEVER a 3rd tab");
  assert.ok(!tabsBlock[0].includes("np-tab-plans"), label + ": rejected Scheme B tab must not exist");
  assert.ok(src.includes('id="np-tab-threads" role="tab" aria-selected="true"'), label + ": 话题 remains default selected tab");

  const panelBlock = src.match(/<div class="np-sec-panel" id="np-panel-tasks"[\s\S]*?<\/section>/);
  assert.ok(panelBlock, label + ": #np-panel-tasks exists");
  assert.ok(
    panelBlock[0].indexOf('id="np-tasks-list"') < panelBlock[0].indexOf('id="np-sec-plans"'),
    label + ": #np-sec-plans sits below #np-tasks-list inside #np-panel-tasks"
  );
  assert.ok(panelBlock[0].includes('id="np-plans-list"') && panelBlock[0].includes('id="np-plans-tree"') && panelBlock[0].includes('id="np-plans-groups"'), label + ": compact list & grouped tree exist");
}

// 2) CSS contract: 1px hairline separator, frameless OKR headings, integer font-weights, forced-colors & reduced-motion
assert.ok(cssSrc.includes(".np-plan-subsec { margin-top: 8px; padding-top: 8px; border-top: 1px solid var(--line);"), "1px hairline separator for 规划中");
assert.ok(cssSrc.includes(".np-okr-obj") && cssSrc.includes(".np-okr-group + .np-okr-group"), "frameless OKR group subheadings defined");
assert.ok(cssSrc.includes(".np-plan-mark.is-ready .mark-ring"), "high-contrast & ready micro-mark styles defined");

function runSuite(label, appSrc) {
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
    const listeners = new Map(), attrs = new Map();
    const el = {
      id, tagName: "DIV", value: "", textContent: "", innerHTML: "",
      hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
      className: "", title: "", style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => "" },
      dataset: {}, classList: makeClassList(), children: [], selectedOptions: [], options: [],
      scrollTop: 0, scrollHeight: 200, clientHeight: 200, offsetWidth: 248, offsetHeight: 98, offsetParent: {}, isConnected: true,
      _qs: {}, _qsa: {},
      addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
      removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
      dispatch(type, ev = {}) {
        const e = { type, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath: () => [el], ...ev };
        for (const fn of [...(listeners.get(type) || [])]) fn(e);
        return e;
      },
      querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
      querySelectorAll(sel) { return el._qsa[sel] || []; },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.get(k) ?? ""; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      closest() { return null; }, contains() { return false; },
      append() {}, remove() {}, after() {}, focus() {}, blur() {}, click() {}, scrollIntoView() {},
      showModal() { el.open = true; }, close() { el.open = false; },
      getBoundingClientRect() { return { top: 0, bottom: 40, left: 0, right: 248, width: 248, height: 40 }; },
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
    f._qs[".send"] = makeEl(formSel + " .send");
    f._qs[".files"] = makeEl(formSel + " .files");
    f._qs[".attach"] = makeEl(formSel + " .attach");
    f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
  }
  getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
  getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");
  getEl("#np-plans-tree").hidden = true;

  const storage = new Map();
  let openedFile = null;
  const doc = {
    documentElement: makeEl("html"),
    body: makeEl("body"),
    hidden: false,
    hasFocus: () => true,
    createElement: (tag) => makeEl(tag),
    getElementById: (id) => getEl("#" + id),
    querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
    querySelectorAll: () => [],
    addEventListener() {}, removeEventListener() {},
  };
  const ctx = {
    console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
    setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
    requestAnimationFrame: (fn) => { fn(Date.now()); return 1; },
    cancelAnimationFrame() {},
    document: doc,
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
    history: { state: null, pushState() {}, replaceState() {}, back() {} },
    navigator: { language: "zh-CN", languages: ["zh-CN"], platform: "MacIntel", clipboard: { writeText: async () => {} } },
    isSecureContext: true, innerWidth: 1440, innerHeight: 900,
    visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
    CSS: { escape: (s) => String(s), supports: () => true },
    HTMLDialogElement: { prototype: {} },
    Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
    crypto: { randomUUID: () => "okr-test-uuid" },
    performance: { now: () => 0 },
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
    fetch: async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) }),
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;
  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx, { filename: "web/i18n.js" });

  const marker = "  boot();\n})();";
  const hook = [
    "  openFile = (p, o) => { globalThis.__openedFile = { path: p, opts: o }; };",
    "  globalThis.__test = {",
    "    setView: (v) => { view = v; },",
    "    setNotebookData: (d) => { notebookData = d; },",
    "    renderNotebook, syncNotebookVisibility,",
    "    getMode: () => sidePaneActiveMode,",
    "    getNotesExpanded: () => notesExpanded,",
    "    getPlansExpanded: () => plansExpanded,",
    "  };",
    "})();",
  ].join("\n");
  assert.ok(appSrc.includes(marker), label + ": expected boot marker");
  vm.runInContext(appSrc.replace(marker, hook), ctx, { filename: label });
  const T = ctx.__test;
  ctx.window.CollieI18n.setLang("zh");
  T.setView("collie");

  // Default tab MUST be threads (话题)
  T.setNotebookData({ date: "2026-12-03", tasks: [], plans: [], okr: { exists: false }, artifacts: [], timers: [] });
  T.syncNotebookVisibility({ immediate: true });
  assert.equal(T.getMode(), "threads", label + ": default tab must remain threads (话题)");
  assert.equal(getEl("#np-panel-threads").hidden, false, label + ": threads panel visible by default");
  assert.equal(getEl("#np-panel-tasks").hidden, true, label + ": tasks panel hidden by default");

  // Switch to 进行中 tab: restrained empty state when no okr.md
  getEl("#np-tab-notes").dispatch("click");
  assert.equal(T.getMode(), "notes", label + ": switched to 进行中 tab");
  assert.equal(getEl("#np-panel-tasks").hidden, false);
  assert.ok(getEl("#np-plans-list").innerHTML.includes("暂无规划中事项"), label + ": restrained empty state in zh");
  assert.equal(getEl("#np-plans-more").hidden, true, label + ": expand toggle hidden when empty");
  assert.equal(getEl("#np-plans-open").hidden, true, label + ": okr.md button hidden when file does not exist");

  // Populate structured OKR data (4 todo + 1 doing + 1 done across O1 & O2)
  const okrFile = "~/.collie/router/memory/okr.md";
  const okrDoneFile = "~/.collie/router/memory/okr-done.md";
  const pReady = { id: "okr-1", objective: "O1 · 极简体验", title: "Safari 键盘回归", trigger: "条件已就绪", trigger_detail: "视口补丁已合并", status: "todo", state: "ready", file_path: okrFile };
  const pWait1 = { id: "okr-2", objective: "O1 · 极简体验", title: "前端模块拆分", trigger: "发版稳定 24h 后", status: "todo", state: "waiting", file_path: okrFile };
  const pConf = { id: "okr-3", objective: "O2 · 运维自动化", title: "孤立进程巡检", trigger: "待确认", status: "todo", state: "confirm", file_path: okrFile };
  const pWait2 = { id: "okr-4", objective: "O2 · 运维自动化", title: "离线缓存基准", trigger: "存储重构后", status: "todo", state: "waiting", file_path: okrFile };
  const pDoing = { id: "okr-5", objective: "O1 · 极简体验", title: "重连退避 PR", detail: "压测中", status: "doing", state: "doing", file_path: okrFile };
  const pDone = { id: "okr-6", objective: "O1 · 极简体验", title: "v1.2 发布", detail: "全绿", status: "done", state: "done", file_path: okrFile };

  T.setNotebookData({
    date: "2026-12-03",
    tasks: [{ id: "t1", title: "合并 PR", tone: "active" }],
    plans: [pReady, pWait1, pConf, pWait2, pDoing, pDone],
    okr: {
      exists: true, path: "okr.md", file_path: okrFile,
      done_exists: true, done_path: "okr-done.md", done_file_path: okrDoneFile,
      objectives: [
        { id: "obj-1", title: "O1 · 极简体验", items: [pDoing, pReady, pWait1, pDone] },
        { id: "obj-2", title: "O2 · 运维自动化", items: [pConf, pWait2] },
      ],
      counts: { todo: 4, doing: 1, done: 1, ready: 1, total: 6 },
    },
    artifacts: [], timers: [],
  });
  T.renderNotebook();

  // Collapsed state: top 3 only in #np-plans-list, #np-plans-tree hidden, count = 4, toggle = 展开全部
  assert.equal(getEl("#np-plans-count").textContent, "4", label + ": header count shows open todo count");
  assert.equal(getEl("#np-plans-more").hidden, false, label + ": 展开全部 visible");
  assert.equal(getEl("#np-plans-more").textContent, "展开全部");
  assert.equal(getEl("#np-plans-list").hidden, false);
  assert.equal(getEl("#np-plans-tree").hidden, true);
  const compactRows = getEl("#np-plans-list").innerHTML.match(/class="np-plan-row/g) || [];
  assert.equal(compactRows.length, 3, label + ": collapsed view must render strictly 3 rows");
  assert.ok(getEl("#np-plans-list").innerHTML.includes("Safari 键盘回归") && !getEl("#np-plans-list").innerHTML.includes("离线缓存基准"), label + ": 4th item hidden in collapsed view");

  // Click 展开全部 -> switches to grouped O1/O2 tree with [~]/[ ]/[x] items + okr.md & okr-done.md footer, without toggling notesExpanded
  const groupsHtmlBefore = getEl("#np-plans-groups").innerHTML;
  const expandTarget = makeEl("expand");
  expandTarget.closest = (sel) => (sel === "[data-np-plans-expand]" ? expandTarget : null);
  getEl("#notes-pane").dispatch("click", { target: expandTarget });
  assert.equal(T.getPlansExpanded(), true, label + ": plansExpanded toggled true");
  assert.equal(T.getNotesExpanded(), false, label + ": clicking 展开全部 must NOT toggle card notesExpanded");
  assert.equal(getEl("#np-plans-list").hidden, true, label + ": compact list hidden when expanded");
  assert.equal(getEl("#np-plans-tree").hidden, false, label + ": grouped OKR tree visible when expanded");
  assert.equal(getEl("#np-plans-more").textContent, "收起");
  assert.equal(getEl("#np-plans-groups").innerHTML, groupsHtmlBefore, label + ": toggling expand must not rebuild DOM");
  assert.ok(
    groupsHtmlBefore.includes('<h4 class="np-okr-obj" title="O1 · 极简体验">O1 · 极简体验</h4>') &&
    groupsHtmlBefore.includes('<h4 class="np-okr-obj" title="O2 · 运维自动化">O2 · 运维自动化</h4>') &&
    groupsHtmlBefore.includes("is-doing") &&
    groupsHtmlBefore.includes("is-ready") &&
    groupsHtmlBefore.includes("is-done"),
    label + ": expanded tree renders frameless O1/O2 headings with [~]/[ ]/[x] items"
  );
  assert.ok(getEl("#np-plans-foot").innerHTML.includes("okr.md") && getEl("#np-plans-foot").innerHTML.includes("okr-done.md"), label + ": expanded footer exposes okr.md and okr-done.md");

  // Click a plan row -> opens memory/okr.md in file preview with returnTo notes tab
  const rowTarget = makeEl("plan-row");
  rowTarget.dataset.npFilePath = okrFile;
  rowTarget.closest = (sel) => (sel.includes("[data-np-plan]") ? rowTarget : null);
  getEl("#notes-pane").dispatch("click", { target: rowTarget });
  assert.equal(ctx.__openedFile?.path, okrFile, label + ": clicking plan opens memory/okr.md preview");
  assert.equal(ctx.__openedFile?.opts?.returnTo?.tab, "notes", label + ": return stack points back to notes tab");

  // Click 收起 -> returns cleanly to 3-row collapsed state
  getEl("#notes-pane").dispatch("click", { target: expandTarget });
  assert.equal(T.getPlansExpanded(), false);
  assert.equal(getEl("#np-plans-list").hidden, false);
  assert.equal(getEl("#np-plans-tree").hidden, true);
  assert.equal(getEl("#np-plans-more").textContent, "展开全部");

  // English i18n check
  ctx.window.CollieI18n.setLang("en");
  T.renderNotebook();
  assert.equal(getEl("#np-plans-more").textContent, "Show all", label + ": English Show all");
  assert.ok(getEl("#np-plans-groups").innerHTML.includes("In progress"), label + ": English In progress cue");
}

for (const tgt of [
  { label: "web/app.js", file: path.join(rootDir, "web", "app.js") },
  { label: "docs/demo/app.js", file: path.join(rootDir, "docs", "demo", "app.js") },
]) {
  runSuite(tgt.label, require(path.resolve(rootDir, "scripts/web-bundle.cjs")).readWebAsset(tgt.file));
}
console.log("OK_NOTES_OKR_SCHEME_A");
`
	cmd := exec.Command(nodeBin, "-e", script, rootDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("notes OKR Scheme A contract test failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	if !strings.Contains(string(out), "OK_NOTES_OKR_SCHEME_A") {
		t.Fatalf("unexpected output: %s", string(out))
	}
}
