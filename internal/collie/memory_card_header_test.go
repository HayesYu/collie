package collie

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMemoryTitleAndPreviewExtraction(t *testing.T) {
	t.Parallel()

	// 1) Pure extraction unit cases
	taskDoc := "\uFEFF# Release Rollout Plan (topic: `release-v2`) ##\r\n" +
		"- **已完成（2/3）**：\r\n" +
		"  - Guardrails verified in staging with 0 errors.\r\n" +
		"- **进行中**：[Migration Spec](https://example.com/spec)\r\n"
	if got := memTitleFromText(taskDoc); got != "Release Rollout Plan (topic: release-v2)" {
		t.Fatalf("memTitleFromText(taskDoc) = %q, want %q", got, "Release Rollout Plan (topic: release-v2)")
	}
	// Bare colon-ended section stub is skipped in favor of the first substantive line.
	if got := memPreviewFromText(taskDoc); got != "Guardrails verified in staging with 0 errors." {
		t.Fatalf("memPreviewFromText(taskDoc) = %q, want substantive bullet", got)
	}

	// File containing only a colon-ended stub still falls back to that stub rather than empty.
	stubOnly := "# Stub Task\n- **待确认**：\n"
	if got := memPreviewFromText(stubOnly); got != "待确认：" {
		t.Fatalf("memPreviewFromText(stubOnly) = %q, want %q", got, "待确认：")
	}

	// Dream journal starting with prose followed by a heading later must NOT extract that later heading as Title.
	dreamDoc := "Consolidated 3 notes and archived completed tasks.\n\n# 2026-11-28 Dream Journal\n- Updated notes.\n"
	if got := memTitleFromText(dreamDoc); got != "" {
		t.Fatalf("memTitleFromText(dreamDoc) = %q, want empty when prose precedes heading", got)
	}
	if got := memPreviewFromText(dreamDoc); got != "Consolidated 3 notes and archived completed tasks." {
		t.Fatalf("memPreviewFromText(dreamDoc) = %q", got)
	}

	// Checkbox + markdown links cleaned cleanly in preview.
	checkDoc := "# Dark Mode Fixes\n- [x] Verify [contrast spec](https://example.com/a11y) in dark theme\n"
	if got := memTitleFromText(checkDoc); got != "Dark Mode Fixes" {
		t.Fatalf("memTitleFromText(checkDoc) = %q", got)
	}
	if got := memPreviewFromText(checkDoc); got != "Verify contrast spec in dark theme" {
		t.Fatalf("memPreviewFromText(checkDoc) = %q", got)
	}

	// 2) End-to-end API endpoints emit Title + Preview in summary, done, and file modes.
	sp, _, call := newPendingTestEnv(t)
	sp.ensureMemory()
	memDir := sp.memDir()
	now := time.Now().Truncate(time.Second)
	writeFile := func(rel, body string) {
		t.Helper()
		p := filepath.Join(memDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, now, now)
	}
	writeFile("tasks/overnight-rollout.md", taskDoc)
	writeFile("notes/deploy-guide.md", "# Deployment Runbook\n- **Prerequisites**：\n  - Run smoke checks first.\n")
	writeFile("tasks/done/2026-11-done-job.md", "# Archive Compaction Fix\n- **Thread**: chat:main (#t101)\n")

	sumRec := call("GET", "/api/super/memory?summary=1&include_done=0", nil)
	if sumRec.Code != 200 {
		t.Fatalf("summary GET = %d: %s", sumRec.Code, sumRec.Body.String())
	}
	var sumOut struct {
		Files []memFile `json:"files"`
	}
	if err := json.Unmarshal(sumRec.Body.Bytes(), &sumOut); err != nil {
		t.Fatal(err)
	}
	byName := map[string]memFile{}
	for _, f := range sumOut.Files {
		byName[f.Name] = f
	}
	if tk := byName["tasks/overnight-rollout.md"]; tk.Title != "Release Rollout Plan (topic: release-v2)" {
		t.Fatalf("active task Title = %q, want heading", tk.Title)
	}
	if nt := byName["notes/deploy-guide.md"]; !nt.SummaryOnly || nt.Title != "Deployment Runbook" || nt.Preview != "Run smoke checks first." {
		t.Fatalf("summary note unexpected meta: %+v", nt)
	}

	doneRec := call("GET", "/api/super/memory/done?offset=0&limit=10", nil)
	if doneRec.Code != 200 {
		t.Fatalf("done GET = %d: %s", doneRec.Code, doneRec.Body.String())
	}
	var doneOut struct {
		Files []memFile `json:"files"`
	}
	if err := json.Unmarshal(doneRec.Body.Bytes(), &doneOut); err != nil {
		t.Fatal(err)
	}
	if len(doneOut.Files) != 1 || doneOut.Files[0].Title != "Archive Compaction Fix" {
		t.Fatalf("done endpoint must include Title from H1, got %+v", doneOut.Files)
	}

	fileRec := call("GET", "/api/super/memory/file?path=tasks/done/2026-11-done-job.md", nil)
	if fileRec.Code != 200 {
		t.Fatalf("file GET = %d: %s", fileRec.Code, fileRec.Body.String())
	}
	var fileOut struct {
		File memFile `json:"file"`
	}
	if err := json.Unmarshal(fileRec.Body.Bytes(), &fileOut); err != nil {
		t.Fatal(err)
	}
	if fileOut.File.Title != "Archive Compaction Fix" {
		t.Fatalf("single file endpoint Title = %q, want %q", fileOut.File.Title, "Archive Compaction Fix")
	}
}

func TestWebMemoryCardHeaderAndPaperFlowJS(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	root := filepath.Join("..", "..")
	for _, prefix := range []string{"web", filepath.Join("docs", "demo")} {
		cssBytes, err := readWebBundleFile(filepath.Join(root, prefix, "app.css"))
		if err != nil {
			t.Fatalf("read %s/app.css: %v", prefix, err)
		}
		css := string(cssBytes)
		for _, needle := range []string{
			"#v-auto .mem-shell {",
			"#v-auto .mem-paper-row {",
			"#v-auto .mem-okr-stream {",
			"#v-auto .mem-rules-paper {",
			"#v-auto .mem-dream-row {",
			"#v-auto .mem-reader-pane {",
			"dialog.mem-reader-dialog {",
			"overscroll-behavior: contain;",
			"transform: none;",
		} {
			if !strings.Contains(css, needle) {
				t.Errorf("%s/app.css missing minimal v2 paper-flow rule %q", prefix, needle)
			}
		}
	}

	script := `
const path = require("node:path");
const vm = require("node:vm");
const assert = require("node:assert/strict");

const root = process.argv[1];
const appSrc = require(path.resolve(root, "scripts/web-bundle.cjs")).readWebAppJS(root);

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
  const attrs = new Map();
  const el = {
    id, tagName: "DIV", value: "", textContent: "", innerHTML: "", hidden: false, disabled: false, open: false,
    className: "", title: "", style: { setProperty() {}, removeProperty() {} }, dataset: {},
    classList: makeClassList(), children: [], isConnected: true, _qs: {}, _qsa: {},
    addEventListener() {}, removeEventListener() {},
    querySelector(sel) { return el._qs[sel] || (el._qs[sel] = makeEl(id + ":" + sel)); },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; }, contains() { return false; },
    append() {}, remove() {}, after() {}, insertAdjacentHTML() {},
    focus() {}, blur() {}, click() {}, scrollIntoView() {},
    getBoundingClientRect() { return { top: 0, bottom: 40, left: 0, right: 390, width: 390, height: 40 }; },
  };
  return el;
}
const bySel = new Map();
const getEl = (sel) => bySel.get(sel) || (bySel.set(sel, makeEl(sel)), bySel.get(sel));
const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: () => 1, cancelAnimationFrame() {},
  document: {
    documentElement: makeEl("html"), body: makeEl("body"), hidden: false, hasFocus: () => true,
    createElement: (t) => makeEl(t), getElementById: (id) => getEl("#" + id),
    querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)), querySelectorAll: () => [],
    addEventListener() {}, removeEventListener() {},
  },
  location: { hash: "#/auto", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/auto", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { platform: "Linux", clipboard: { writeText: async () => {} } },
  isSecureContext: true, innerWidth: 390, innerHeight: 844,
  visualViewport: { height: 844, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, atob, AbortController,
  crypto: { randomUUID: () => "card-header-uuid" },
  performance: { now: () => 0 },
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  getComputedStyle: () => ({ getPropertyValue: () => "", lineHeight: "21px" }),
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  fetch: async () => ({ ok: true, status: 200, headers: { get: () => "" }, text: async () => "{}" }),
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__test = { memTitleFromText, memFirstLine, isRedundantMemTitle, stripLeadingMemHeading, resolveMemRowTitle, resolveMemRowSummary, parseNotesIndexMap, renderMemPaperRowHTML, renderMemReaderInnerHTML, renderMemoryHTML };\n})();"
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__test;

// 1) Task starting with # Main Title + "- **已完成（2/3）**：" picks H1 title, skips stub in summary, and deduplicates H1 in reader.
const overnightTask = {
  name: "tasks/overnight-prep.md",
  path: "tasks/overnight-prep.md",
  kind: "task",
  text: "# 目录系统通宵推进与排期（topic: \x60目录进展\x60）\n- **已完成（2/3）**：\n  - 聚类护栏已线上验活\n- **进行中**：离线去重任务按计划巡检\n",
  size: 1620,
  mod: new Date().toISOString(),
};
assert.equal(T.resolveMemRowTitle(overnightTask, "task"), "目录系统通宵推进与排期（topic: 目录进展）");
assert.equal(T.resolveMemRowSummary(overnightTask, "task"), "聚类护栏已线上验活");

const rowHtml = T.renderMemPaperRowHTML(overnightTask, "task");
assert.ok(rowHtml.includes('class="mem-paper-row-title">目录系统通宵推进与排期（topic: 目录进展）</span>'), "paper row must show H1 title");
assert.ok(rowHtml.includes('class="mem-paper-row-summary">聚类护栏已线上验活</span>'), "paper row summary must skip colon stub");

const readerHtml = T.renderMemReaderInnerHTML(overnightTask, false);
const proseChunk = readerHtml.slice(readerHtml.indexOf('class="mem-reader-prose'));
assert.ok(!proseChunk.includes("<h1>"), "paper reader must strip duplicate leading H1");
assert.ok(proseChunk.includes("已完成（2/3）"), "paper reader retains body bullets cleanly");

// 2) Heading matching filename stem falls back cleanly to filename + index/body summary.
const shopNote = {
  name: "notes/shop-api.md",
  text: "# shop-api\n- Repo ~/code/shop-api, Go 1.25\n",
  size: 400,
  mod: new Date().toISOString(),
};
assert.equal(T.resolveMemRowTitle(shopNote, "note"), "shop-api.md");
assert.equal(T.resolveMemRowSummary(shopNote, "note"), "Repo ~/code/shop-api, Go 1.25");
const idxMap = T.parseNotesIndexMap("# 索引\n- shop-api.md：订单服务仓库与游标分页排障\n");
assert.equal(T.resolveMemRowSummary(shopNote, "note", idxMap), "订单服务仓库与游标分页排障");

// 3) Summary-only note & done task with descriptive H1 use H1 title and preview summary.
const sumNote = {
  name: "notes/deploy-guide.md",
  text: "",
  title: "Deployment Runbook",
  preview: "Run smoke checks first.",
  summary_only: true,
  size: 1200,
  mod: new Date().toISOString(),
};
assert.equal(T.resolveMemRowTitle(sumNote, "note"), "Deployment Runbook");
assert.equal(T.resolveMemRowSummary(sumNote, "note"), "Run smoke checks first.");

const sumDone = {
  name: "tasks/done/archive-job.md",
  text: "",
  title: "Archive Compaction Fix",
  preview: "Thread: chat:main (#t101)",
  summary_only: true,
  size: 800,
  mod: new Date().toISOString(),
};
assert.equal(T.resolveMemRowTitle(sumDone, "done"), "Archive Compaction Fix");

// 4) messages.md skips hub boilerplate heading and surfaces recent message line in bottom read-only footnote.
const memAll = T.renderMemoryHTML({
  dir: "~/.collie", up_front: 2000, messages: 500, loaded: 2500, budget: 10240, dreams: [],
  files: [
    overnightTask,
    { name: "messages.md", text: "# What Collie recently told the human (written by the hub, oldest first)\n\n- 12-03 03:00 [chat:main] All checks green.\n", size: 500, mod: new Date().toISOString() },
  ],
}, "");
assert.ok(!memAll.html.includes("What Collie recently told the human"), "messages.md must not surface hub boilerplate H1");
assert.ok(memAll.html.includes("12-03 03:00 [chat:main] All checks green."), "messages.md footnote must include recent message line");
assert.ok(memAll.html.includes('id="mem-msg-fold"'), "messages.md must live in bottom collapsible footnote");

// 5) Heading-only document and link-bearing heading keep body content safe.
assert.equal(T.stripLeadingMemHeading("# Solo Title\n"), "# Solo Title\n");
assert.ok(T.stripLeadingMemHeading("# See [Spec](https://example.com)\nBody\n").includes("[Spec](https://example.com)"));
`
	cmd := exec.Command(nodeBin, "-e", script, root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("memory card header JS contract failed: %v\n%s", err, string(out))
	}
}
