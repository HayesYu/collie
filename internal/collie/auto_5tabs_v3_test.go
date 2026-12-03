package collie

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestAuto5TabsV3StaticContracts pins the v0.3.34 Automation 5-tab UI upgrade
// across web/ and the regenerated docs/demo/ bundle:
//  1. Unified 792px centered container with same-axis left-aligned tabs.
//  2. Pure-white (0 grey wash) canvas with 1px hairline skeleton (light + dark).
//  3. Per-page layered layout (Integrations 3/2-col cards + pals box, Settings 6
//     light group boxes, Memory/Timers/Inbox paper flow with crisp 1px controls).
//  4. Compact segmented controls for small option sets (2-5) and content-sized
//     1.25px double-chevron dropdowns for multi-option lists.
func TestAuto5TabsV3StaticContracts(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := readWebBundleFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}
	contains := func(haystack, needle, msg string) {
		t.Helper()
		if !strings.Contains(haystack, needle) {
			t.Errorf("missing contract %q: %s", needle, msg)
		}
	}

	for _, prefix := range []string{"web", filepath.Join("docs", "demo")} {
		html := read(filepath.Join(prefix, "index.html"))
		css := read(filepath.Join(prefix, "app.css"))
		app := read(filepath.Join(prefix, "app.js"))

		// 1. HTML shell: unified tab bar wrapper + accessible tabs + inbox counter badge.
		contains(html, `<div class="auto-tabs-bar">`, prefix+" wraps #auto-tabs in .auto-tabs-bar")
		contains(html, `<div class="tabs" id="auto-tabs">`, prefix+" keeps #auto-tabs selector contract intact")
		for _, tab := range []string{"memory", "timers", "inbox", "integrations", "settings"} {
			contains(html, `role="tab" data-tab="`+tab+`"`, prefix+" tab "+tab+" carries role=tab")
		}
		contains(html, `id="auto-tab-inbox-cnt"`, prefix+" inbox tab keeps unread counter span")

		// 2. CSS: 792px centered axis, underline border indicator, pure-white 1px skeleton,
		//    unified 3-tier borderless button grammar, soft-trough segmented controls & mobile.
		for _, needle := range []string{
			"--auto-col: 792px;",
			"--auto-tonal:",
			"--auto-seg-bg:",
			"--auto-attn-soft:",
			"--auto-ghost-hover:",
			"#v-auto .auto-tabs-bar",
			"#v-auto #auto-tabs {",
			"max-width: var(--auto-col);",
			"margin-inline: auto;",
			"scroll-snap-type: inline proximity;",
			"border-block-end: 2px solid var(--fg);",
			"#v-auto #auto-body > *",
			".pick .pc.pc-ud {",
			".auto-seg {",
			".auto-seg-btn {",
			"#v-auto .btn.primary {",
			"#v-auto .set-sec .pick.compact {",
			"width: auto;",
			"#v-auto .mem-shell {",
			"#v-auto .mem-reader-pane {",
			"dialog.mem-reader-dialog {",
			"#v-auto .tm-new-btn {",
			"#v-auto .set-box {",
			"#v-auto .set-row {",
			"#v-auto .int-grid.is-two {",
			"#v-auto #peer-int-card .int-status.is-paused ~ .int-act",
			"#v-auto .peer-ov-row .btn.primary.small {",
			"#v-auto .mem-quiet-fold > summary::before {",
			"#v-auto .set-row.is-stack-mobile .set-row-copy {",
			"@media (forced-colors: active)",
		} {
			contains(css, needle, prefix+" app.css v3 contract")
		}

		// 3. JS: segmented control helper, double-chevron trigger, 6 settings boxes, 2-col local plugins.
		for _, needle := range []string{
			"function pickShouldUseSeg(sel)",
			"function ensureAutoSeg(sel, b)",
			`<svg class="pc pc-ud" viewBox="0 0 16 16"`,
			"function syncAutoTabsUI(activeTab)",
			"function splitColonLabel(raw)",
			`class="int-grid is-two"`,
			`class="set-box"`,
			`data-seg-max="4"`,
			`data-seg-max="5"`,
			`input type="checkbox" switch class="set-switch"`,
		} {
			contains(app, needle, prefix+" app.js v3 contract")
		}
	}
}

// TestAuto5TabsV3SelectorBehaviorJS exercises the actual segmented-control and
// enhanced-select helpers from web/app.js inside a Node VM sandbox.
func TestAuto5TabsV3SelectorBehaviorJS(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	root := filepath.Join("..", "..")
	jsTest := `
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const assert = require("node:assert/strict");

const root = process.argv[1];
const appSrc = require(path.resolve(root, "scripts/web-bundle.cjs")).readWebAppJS(root);

function extractFn(src, name) {
  const start = src.indexOf("function " + name + "(");
  assert.ok(start >= 0, "missing function " + name);
  let i = src.indexOf("{", start);
  let depth = 0;
  let inStr = null;
  let esc = false;
  for (; i < src.length; i++) {
    const ch = src[i];
    if (inStr) {
      if (esc) { esc = false; continue; }
      if (ch === "\\") { esc = true; continue; }
      if (ch === inStr) inStr = null;
      continue;
    }
    if (ch === "'" || ch === '"' || ch === String.fromCharCode(96)) { inStr = ch; continue; }
    if (ch === "{") depth++;
    else if (ch === "}") {
      depth--;
      if (depth === 0) return src.slice(start, i + 1);
    }
  }
  throw new Error("unterminated function " + name);
}

const fns = [
  extractFn(appSrc, "pickShouldUseSeg"),
  extractFn(appSrc, "ensureAutoSeg"),
  extractFn(appSrc, "syncPick"),
  extractFn(appSrc, "enhance"),
  extractFn(appSrc, "splitColonLabel"),
].join("\n\n");

function makeEl(tag) {
  const attrs = new Map();
  const listeners = new Map();
  const cls = new Set();
  const el = {
    tagName: tag.toUpperCase(),
    type: "",
    className: "",
    title: "",
    hidden: false,
    disabled: false,
    tabIndex: 0,
    dataset: {},
    _innerHTML: "",
    _children: [],
    _siblings: [],
    classList: {
      add: (...c) => c.forEach((x) => x && cls.add(x)),
      remove: (...c) => c.forEach((x) => cls.delete(x)),
      toggle: (c, f) => { const on = f === undefined ? !cls.has(c) : !!f; if (on) cls.add(c); else cls.delete(c); return on; },
      contains: (c) => cls.has(c),
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    addEventListener(ev, fn) {
      if (!listeners.has(ev)) listeners.set(ev, []);
      listeners.get(ev).push(fn);
    },
    dispatchEvent(e) {
      e.target = e.target || el;
      for (const fn of (listeners.get(e.type) || [])) fn(e);
      return true;
    },
    after(node) { el._siblings.push(node); },
    focus() { sandbox.document.activeElement = el; },
    querySelector(sel) {
      if (sel === ".pv") {
        if (!el._pv) el._pv = makeEl("span");
        return el._pv;
      }
      if (sel === '.auto-seg-btn[aria-checked="true"]') {
        return el._children.find((c) => c.getAttribute("aria-checked") === "true") || null;
      }
      if (sel === ".auto-seg-btn") return el._children[0] || null;
      return null;
    },
    querySelectorAll(sel) {
      if (sel === ".auto-seg-btn:not([disabled])") return el._children.filter((c) => !c.disabled);
      if (sel === ".auto-seg-btn") return [...el._children];
      return [];
    },
  };
  Object.defineProperty(el, "innerHTML", {
    get() { return el._innerHTML; },
    set(html) {
      el._innerHTML = String(html);
      el._children = [];
      const re = /<button\b([^>]*)>([\s\S]*?)<\/button>/g;
      let m;
      while ((m = re.exec(el._innerHTML))) {
        const b = makeEl("button");
        const attrStr = m[1];
        b.textContent = m[2];
        const dv = attrStr.match(/data-v="([^"]*)"/);
        if (dv) b.dataset.v = dv[1];
        const ac = attrStr.match(/aria-checked="([^"]*)"/);
        if (ac) b.setAttribute("aria-checked", ac[1]);
        const ti = attrStr.match(/tabindex="([^"]*)"/);
        if (ti) b.tabIndex = Number(ti[1]);
        const rl = attrStr.match(/role="([^"]*)"/);
        if (rl) b.setAttribute("role", rl[1]);
        if (/\bdisabled\b/.test(attrStr)) b.disabled = true;
        if (/class="[^"]*\bis-on\b/.test(attrStr)) b.classList.add("is-on");
        b.closest = (s) => (s === ".auto-seg-btn" ? b : null);
        el._children.push(b);
      }
    },
  });
  return el;
}

function makeSelect(opts, dataset = {}, value) {
  const sel = makeEl("select");
  sel.dataset = { ...dataset };
  sel.options = opts.map((o) => ({
    value: o.value,
    textContent: o.label,
    disabled: !!o.disabled,
    dataset: o.dataset || {},
  }));
  sel.value = value !== undefined ? value : (opts[0]?.value ?? "");
  Object.defineProperty(sel, "selectedOptions", {
    get() {
      const hit = sel.options.find((o) => o.value === sel.value);
      return hit ? [hit] : [];
    },
  });
  return sel;
}

const sandbox = {
  document: {
    activeElement: null,
    createElement: (t) => makeEl(t),
  },
  Event: class FakeEvent {
    constructor(type, init = {}) { this.type = type; this.bubbles = !!init.bubbles; }
    preventDefault() { this.defaultPrevented = true; }
  },
  esc: (s) => String(s ?? "").replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;"),
  optIcon: () => "",
  pickOpen: null,
  closePick: () => {},
  openPick: () => {},
};

vm.runInNewContext(fns + "\n;globalThis.__exp = { pickShouldUseSeg, ensureAutoSeg, syncPick, enhance, splitColonLabel };", sandbox);
const { pickShouldUseSeg, syncPick, enhance, splitColonLabel } = sandbox.__exp;

// 1. splitColonLabel handles both full-width and ASCII colons cleanly.
assert.deepEqual({ ...splitColonLabel("跳过权限确认：自动执行命令") }, { title: "跳过权限确认", hint: "自动执行命令" });
assert.deepEqual({ ...splitColonLabel("Pause intake: keep storing events") }, { title: "Pause intake", hint: "keep storing events" });
assert.deepEqual({ ...splitColonLabel("Plain label") }, { title: "Plain label", hint: "" });

// 2. Multi-option select without segMax renders refined double-chevron dropdown (.pc-ud).
const modelSel = makeSelect([
  { value: "sonnet", label: "Sonnet" },
  { value: "opus", label: "Opus" },
  { value: "haiku", label: "Haiku" },
], { pick: "compact" }, "sonnet");
enhance(modelSel);
assert.equal(pickShouldUseSeg(modelSel), false);
assert.equal(modelSel._pick.hidden, false);
assert.match(modelSel._pick.innerHTML, /class="pc pc-ud"/, "regular enhanced select must use double-chevron .pc-ud");
assert.equal(modelSel._seg, undefined);

// Composer chip keeps single chevron.
const chipSel = makeSelect([{ value: "a", label: "A" }, { value: "b", label: "B" }], { pick: "chip" }, "a");
enhance(chipSel);
assert.doesNotMatch(chipSel._pick.innerHTML, /pc-ud/, "composer chip keeps compact single chevron");

// 3. Few-option select with data-seg-max="4" upgrades into accessible segmented control.
const kindSel = makeSelect([
  { value: "claude", label: "Claude" },
  { value: "codex", label: "Codex" },
  { value: "antigravity", label: "Antigravity" },
  { value: "cursor", label: "Cursor" },
], { pick: "compact", segMax: "4", title: "Router Agent" }, "claude");
enhance(kindSel);
assert.equal(pickShouldUseSeg(kindSel), true);
assert.equal(kindSel._pick.hidden, true, "dropdown trigger hidden when segmented control is active");
assert.ok(kindSel._seg, "segmented control element created");
assert.equal(kindSel._seg.getAttribute("role"), "radiogroup");
assert.equal(kindSel._seg.getAttribute("aria-label"), "Router Agent");
assert.equal(kindSel._seg.hidden, false);
assert.equal(kindSel._seg._children.length, 4);
assert.equal(kindSel._seg._children[0].getAttribute("aria-checked"), "true");
assert.equal(kindSel._seg._children[0].tabIndex, 0);
assert.equal(kindSel._seg._children[1].tabIndex, -1);

// Clicking a segment updates select value and fires input + change events.
const fired = [];
kindSel.addEventListener("input", () => fired.push("input"));
kindSel.addEventListener("change", () => fired.push("change"));
kindSel._seg.dispatchEvent({ type: "click", target: kindSel._seg._children[1] });
assert.equal(kindSel.value, "codex");
assert.deepEqual(fired, ["input", "change"]);
assert.equal(kindSel._seg._children[1].getAttribute("aria-checked"), "true");
assert.equal(kindSel._seg._children[0].getAttribute("aria-checked"), "false");

// ArrowRight keyboard navigation moves focus & updates value.
fired.length = 0;
sandbox.document.activeElement = kindSel._seg._children[1];
let prevented = false;
kindSel._seg.dispatchEvent({ type: "keydown", key: "ArrowRight", preventDefault() { prevented = true; } });
assert.equal(prevented, true);
assert.equal(kindSel.value, "antigravity");
assert.deepEqual(fired, ["input", "change"]);
assert.equal(sandbox.document.activeElement, kindSel._seg._children[2]);

// 4. Dynamic fallback: adding extra plugin options past segMax switches cleanly back to dropdown.
kindSel.options.push({ value: "local-plugin", label: "Local Plugin", disabled: false, dataset: {} });
syncPick(kindSel);
assert.equal(pickShouldUseSeg(kindSel), false);
assert.equal(kindSel._seg.hidden, true);
assert.equal(kindSel._pick.hidden, false);

// 5. Loading or __custom sentinel options stay in dropdown mode.
kindSel.options.pop();
kindSel.dataset.loading = "1";
syncPick(kindSel);
assert.equal(pickShouldUseSeg(kindSel), false);
delete kindSel.dataset.loading;
kindSel.options[3] = { value: "__custom", label: "Custom...", disabled: false, dataset: {} };
syncPick(kindSel);
assert.equal(pickShouldUseSeg(kindSel), false);

// 6. Unrecognized initial value still gives first button roving tabindex="0".
const fallbackSel = makeSelect([
  { value: "low", label: "Low" },
  { value: "high", label: "High" },
], { segMax: "4" }, "unknown");
enhance(fallbackSel);
assert.equal(fallbackSel._seg._children[0].tabIndex, 0);
assert.equal(fallbackSel._seg._children[1].tabIndex, -1);
`
	cmd := exec.Command(nodeBin, "-e", jsTest, root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("selector behavior contract failed: %v\n%s", err, string(out))
	}
}
