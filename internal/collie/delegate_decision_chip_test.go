package collie

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// TestDelegateDecisionBackendApprovalSafety verifies two backend guarantees for
// the quick "delegate decision" chip (「就决定交给你了」/「Your call」):
//
//  1. Binding an external approval scope via --approval-action / SetApprovalScope
//     stamps Entry.ApprovalAction (persisted in SQLite and returned in /api/super)
//     so the Web UI can deterministically hide the chip on external-approval cards
//     even when option labels look generic.
//  2. Picking a delegation phrase via POST /api/super/say {pick: true} settles
//     the card with Pick.State="picked" and clears pending, while NEVER activating
//     the card's external-send approval token.
func TestDelegateDecisionBackendApprovalSafety(t *testing.T) {
	t.Parallel()
	hubA := newTestPeerHub(t, "hub-a")

	// 1) Explicit approval_action stamps Entry.ApprovalAction and surfaces in /api/super.
	_, scopedRaw := hubA.doOwner("POST", "/api/super/reply", map[string]any{
		"text":             "请确认这条外发评论草稿",
		"options":          []string{"方案 A", "方案 B"},
		"approval_action":  "forge_comment",
		"approval_target":  "mockforge:org/repo#12",
		"approval_options": []string{"1"},
	})
	var scopedOut struct {
		Entry string `json:"entry"`
	}
	if err := json.Unmarshal(scopedRaw, &scopedOut); err != nil || scopedOut.Entry == "" {
		t.Fatalf("decode scoped reply: err=%v raw=%s", err, scopedRaw)
	}

	// Target/options-only scope (empty approval_action) stamps "external".
	_, extRaw := hubA.doOwner("POST", "/api/super/reply", map[string]any{
		"text":            "草稿待确认",
		"options":         []string{"好", "再改改"},
		"approval_target": "oc_target_1",
	})
	var extOut struct {
		Entry string `json:"entry"`
	}
	if err := json.Unmarshal(extRaw, &extOut); err != nil || extOut.Entry == "" {
		t.Fatalf("decode target-scoped reply: err=%v raw=%s", err, extRaw)
	}

	// Ordinary --opt card leaves ApprovalAction empty.
	_, normalRaw := hubA.doOwner("POST", "/api/super/reply", map[string]any{
		"text":    "布局样式选哪一种？",
		"options": []string{"紧凑列表", "双栏网格"},
	})
	var normalOut struct {
		Entry string `json:"entry"`
	}
	if err := json.Unmarshal(normalRaw, &normalOut); err != nil || normalOut.Entry == "" {
		t.Fatalf("decode normal reply: err=%v raw=%s", err, normalRaw)
	}

	// Verify /api/super JSON exposes approval_action on scoped cards only.
	rSup, rawSup := hubA.doOwner("GET", "/api/super", nil)
	if rSup.StatusCode != 200 {
		t.Fatalf("GET /api/super status=%d body=%s", rSup.StatusCode, rawSup)
	}
	var snap struct {
		Entries []Entry       `json:"entries"`
		Pending []PendingItem `json:"pending"`
	}
	if err := json.Unmarshal(rawSup, &snap); err != nil {
		t.Fatalf("decode /api/super: %v", err)
	}
	byID := map[string]Entry{}
	for _, e := range snap.Entries {
		byID[e.ID] = e
	}
	if got := byID[scopedOut.Entry].ApprovalAction; got != "forge_comment" {
		t.Fatalf("scoped entry ApprovalAction = %q, want %q", got, "forge_comment")
	}
	if got := byID[extOut.Entry].ApprovalAction; got != "external" {
		t.Fatalf("target-only scoped entry ApprovalAction = %q, want %q", got, "external")
	}
	if got := byID[normalOut.Entry].ApprovalAction; got != "" {
		t.Fatalf("normal entry ApprovalAction = %q, want empty", got)
	}

	// Verify SQLite persistence survives reload.
	if hubA.sup.db != nil {
		reloaded := loadEntryByID(hubA.sup.db, scopedOut.Entry)
		if reloaded == nil || reloaded.ApprovalAction != "forge_comment" {
			t.Fatalf("SQLite reloaded scoped entry = %+v, want ApprovalAction=forge_comment", reloaded)
		}
	}

	// 2) Clicking「就决定交给你了」or「Your call」settles the card cleanly, clears pending,
	//    and NEVER activates an external-write approval token.
	for _, tc := range []struct {
		name string
		pick string
	}{
		{name: "zh", pick: "就决定交给你了"},
		{name: "en", pick: "Your call"},
	} {
		_, repRaw := hubA.doOwner("POST", "/api/super/reply", map[string]any{
			"text":    "配色方案二选一：" + tc.name,
			"options": []string{"暖白", "深灰"},
		})
		var repOut struct {
			Entry string `json:"entry"`
		}
		if err := json.Unmarshal(repRaw, &repOut); err != nil || repOut.Entry == "" {
			t.Fatalf("%s reply decode: %v %s", tc.name, err, repRaw)
		}
		rSay, rawSay := hubA.doOwner("POST", "/api/super/say", map[string]any{
			"text": tc.pick,
			"re":   repOut.Entry,
			"pick": true,
		})
		if rSay.StatusCode != 200 {
			t.Fatalf("%s pick status=%d body=%s", tc.name, rSay.StatusCode, rawSay)
		}
		var sayResp struct {
			Entry   string `json:"entry"`
			Trigger string `json:"trigger"`
			Picked  bool   `json:"picked"`
		}
		if err := json.Unmarshal(rawSay, &sayResp); err != nil || !sayResp.Picked || sayResp.Trigger == "" {
			t.Fatalf("%s unexpected pick response: %s", tc.name, rawSay)
		}

		// Entry settled with Pick.State="picked" and Pick.Text=tc.pick, removed from pending.
		hubA.sup.mu.Lock()
		ent := hubA.sup.findEntryLocked(repOut.Entry)
		trig := hubA.sup.findTriggerLocked(sayResp.Trigger)
		pend := hubA.sup.pendingLocked(hubA.sup.now())
		hubA.sup.mu.Unlock()
		if ent == nil || ent.Pick == nil || ent.Pick.State != "picked" || ent.Pick.Text != tc.pick {
			t.Fatalf("%s entry pick = %+v, want state=picked text=%q", tc.name, ent, tc.pick)
		}
		for _, p := range pend {
			if p.ID == repOut.Entry {
				t.Fatalf("%s entry %s must be removed from pending after delegate pick", tc.name, repOut.Entry)
			}
		}
		if trig == nil || trig.ApprovalToken != "" {
			t.Fatalf("%s delegate pick must NOT attach ApprovalToken to trigger: %+v", tc.name, trig)
		}
		if rec, ok := hubA.sup.approvalStatusForEntry(repOut.Entry); ok && rec.Status != approvalStatusRevoked {
			t.Fatalf("%s delegate pick must revoke pending approval token, got status=%q", tc.name, rec.Status)
		}
	}
}

// TestDelegateDecisionChipJS validates the frontend single-constant copy,
// trigger & exemption rules, click-to-settle flow (main stream + thread drawer +
// bottom pending bar sync + SSE in-place receipt patch + rollback), and dual
// theme/touch CSS contracts on both web/ and docs/demo/ bundles.
func TestDelegateDecisionChipJS(t *testing.T) {
	t.Parallel()
	requireNode(t)
	root := filepath.Join("..", "..")
	script := `
const fs = require("fs");
const path = require("path");
const vm = require("vm");
const assert = require("assert/strict");

const root = process.cwd();
const bundle = require(path.resolve(root, "scripts/web-bundle.cjs"));
const webAppSrc = bundle.readWebAppJS(root);
const demoAppSrc = fs.readFileSync(path.resolve(root, "docs/demo/app.js"), "utf8");
const webCssSrc = bundle.readWebAppCSS(root);
const demoCssSrc = fs.readFileSync(path.resolve(root, "docs/demo/app.css"), "utf8");
const webI18nSrc = fs.readFileSync(path.resolve(root, "web/i18n.js"), "utf8");
const demoI18nSrc = fs.readFileSync(path.resolve(root, "docs/demo/i18n.js"), "utf8");

// ─── Static contracts: single copy constant, i18n parity, CSS dual-theme & touch rules ───
for (const [label, i18n] of [["web/i18n.js", webI18nSrc], ["docs/demo/i18n.js", demoI18nSrc]]) {
  assert.ok(i18n.includes('"collie.delegateDecision": "就决定交给你了"'), label + ": zh copy must be 就决定交给你了");
  assert.ok(i18n.includes('"collie.delegateDecision": "Your call"'), label + ": en copy must be Your call");
}
for (const [label, app] of [["web/app.js", webAppSrc], ["docs/demo/app.js", demoAppSrc]]) {
  assert.ok(app.includes("const DELEGATE_DECISION_COPY = Object.freeze("), label + ": single copy constant exists");
  assert.ok(app.includes('zh: "就决定交给你了"') && app.includes('en: "Your call"'), label + ": constant holds zh/en copy");
  assert.ok(app.includes("function shouldShowDelegateDecisionBtn("), label + ": eligibility helper exists");
  assert.ok(!app.includes("DELEGATE_HIGH_RISK_PROSE_RE") && !app.includes("DELEGATE_HIGH_RISK_OPT_RE") && !app.includes("isHighRiskDecisionCard"), label + ": keyword high-risk hiding guardrail removed");
  assert.ok(app.includes('const PAW_SVG_INNER = \x60<g transform="rotate(-16 12 12)">'), label + ": shared PAW_SVG_INNER applies unified -16deg playful tilt across all UI paws");
  assert.ok(app.includes("const ICON_DELEGATE_PAW =") && app.includes('class="reply-delegate-paw"'), label + ": delegate paw icon constant exists");
  assert.ok(app.includes('class="reply-opt reply-opt-delegate"'), label + ": delegate chip uses .reply-opt.reply-opt-delegate");
}
for (const [label, css] of [["web/app.css", webCssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(css.includes(".reply-opt.reply-opt-delegate {"), label + ": base delegate chip style exists");
  assert.ok(css.includes("border-color: transparent;") && css.includes("background: transparent;"), label + ": muted ghost borderless rest state");
  assert.ok(css.includes(".reply-opt.reply-opt-delegate .reply-delegate-paw") && !css.includes("transform: rotate(-16deg);"), label + ": delegate paw inherits SVG tilt without double rotation");
  assert.ok(css.includes(".reply-opt.reply-opt-delegate:not(:disabled):hover .reply-delegate-paw") && css.includes("transform: rotate(3deg);"), label + ": tilted paw icon subtle +3deg hover straighten exists");
  assert.ok(css.includes(".reply-opt.reply-opt-delegate:not(:disabled):hover"), label + ": hover wash state exists");
  assert.ok(css.includes(".reply-opt.reply-opt-delegate { min-block-size: 44px;"), label + ": coarse pointer 44px target exists");
  assert.ok(css.includes(".reply-opt.reply-opt-delegate { border-radius: 18px; white-space: nowrap; }"), label + ": mobile nowrap rule exists");
  assert.ok(css.includes("@media (forced-colors: active)") && css.includes("border-color: ButtonBorder;"), label + ": forced-colors fallback exists");
}

// ─── Behavioral VM harness ───
function makeClassList(el) {
  const set = new Set();
  return {
    add(...c) { c.forEach((x) => { if (x) set.add(x); }); },
    remove(...c) { c.forEach((x) => set.delete(x)); },
    contains(x) { return set.has(x); },
    toggle(x, f) { if (f === undefined) { if (set.has(x)) { set.delete(x); return false; } set.add(x); return true; } if (f) set.add(x); else set.delete(x); return !!f; },
    get value() { return [...set].join(" "); },
    set value(v) { set.clear(); String(v || "").split(/\s+/).filter(Boolean).forEach((x) => set.add(x)); },
  };
}

function makeEl(id = "", tag = "DIV") {
  const attrs = new Map();
  const el = {
    id, tagName: tag, nodeType: 1,
    hidden: false, disabled: false, open: false,
    innerHTML: "", textContent: "", value: "",
    dataset: {}, style: { setProperty() {}, removeProperty() {} },
    classList: null,
    _listeners: new Map(),
    get className() { return this.classList.value; },
    set className(v) { this.classList.value = v; },
    addEventListener(t, fn) { if (!this._listeners.has(t)) this._listeners.set(t, []); this._listeners.get(t).push(fn); },
    removeEventListener() {},
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    append(...ns) { for (const n of ns) if (n && typeof n === "object") { n.parentNode = n.parentElement = el; el.children.push(n); } },
    appendChild(n) { el.append(n); return n; },
    prepend(...ns) { for (const n of ns) if (n && typeof n === "object") { n.parentNode = n.parentElement = el; el.children.unshift(n); } },
    insertBefore(n) { el.append(n); return n; },
    removeChild(n) { const i = el.children.indexOf(n); if (i >= 0) el.children.splice(i, 1); return n; },
    remove() {},
    replaceChildren(...ns) { el.children = []; el.append(...ns); },
    _qs: Object.create(null),
    querySelector(sel) {
      if (!sel || sel === "dialog[open]") return null;
      if (!el._qs[sel]) el._qs[sel] = makeEl();
      return el._qs[sel];
    },
    querySelectorAll() { return []; },
    closest() { return null; },
    matches() { return false; },
    contains(x) { return x === el; },
    focus() {}, blur() {}, scrollTo() {}, setSelectionRange() {},
    getBoundingClientRect() { return { top: 0, left: 0, right: 400, bottom: 40, width: 400, height: 40 }; },
    parentNode: null,
    parentElement: null,
    children: [],
  };
  el.classList = makeClassList(el);
  return el;
}

async function runSuite(label, appSrc, i18nSrc) {
  const els = new Map();
  const getEl = (sel) => {
    if (!els.has(sel)) {
      const id = sel.startsWith("#") ? sel.slice(1) : "";
      const e = makeEl(id);
      e.parentElement = makeEl("parent");
      els.set(sel, e);
    }
    return els.get(sel);
  };
  for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"]]) {
    const f = getEl(formSel);
    f.querySelector = (s) => {
      if (s === "textarea") return getEl(inputSel);
      if (s === ".send" || s === ".files" || s === ".attach" || s === 'input[type="file"]') return getEl(formSel + " " + s);
      return null;
    };
  }
  const scroller = makeEl("super-scroller");
  scroller.clientHeight = 700;
  scroller.scrollHeight = 700;
  scroller.scrollTop = 0;
  getEl("#super-thread").parentElement = scroller;
  getEl("#td-list").parentElement = getEl("#td-body");
  getEl("#thread-drawer").hidden = true;
  getEl("#thread-scrim").hidden = true;
  getEl("#file-view").hidden = true;

  let fetchCalls = [];
  let failNextSay = false;
  const storage = new Map();
  const sandbox = {
    console,
    setTimeout: (fn, ms = 0) => (ms <= 500 ? setTimeout(fn, 1) : 1), clearTimeout, setInterval: () => 1, clearInterval() {},
    Promise, URL, URLSearchParams, Date, Math, JSON, Map, Set, WeakMap, WeakSet, Array, Object, String, Number, Boolean, RegExp, Error, TypeError, Uint8Array, Intl,
    TextEncoder, TextDecoder, AbortController, encodeURIComponent, decodeURIComponent,
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    HTMLDialogElement: { prototype: {} },
    requestAnimationFrame: (fn) => { fn(0); return 1; },
    cancelAnimationFrame() {},
    performance: { now: () => Date.now() },
    CSS: { escape: (s) => String(s || ""), supports: () => true },
    navigator: { language: "zh-CN", clipboard: { writeText: async () => {} }, userAgent: "Test", maxTouchPoints: 0 },
    location: { hash: "#/collie", search: "", pathname: "/", origin: "http://127.0.0.1", href: "http://127.0.0.1/#/collie", protocol: "http:", host: "127.0.0.1" },
    history: { state: { collieIdx: 0 }, replaceState() {}, pushState() {} },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    innerWidth: 1440, innerHeight: 900,
    document: {
      hidden: false, title: "Collie", activeElement: null,
      documentElement: makeEl("html", "HTML"),
      body: makeEl("body", "BODY"),
      querySelector: (s) => (s === "dialog[open]" ? null : getEl(s)),
      querySelectorAll: () => [],
      getElementById: (id) => getEl("#" + id),
      createElement: (tag) => makeEl("", tag.toUpperCase()),
      createDocumentFragment: () => makeEl("", "#FRAGMENT"),
      createTextNode: (t) => ({ nodeType: 3, textContent: String(t ?? "") }),
      addEventListener() {}, removeEventListener() {},
      dispatchEvent() {},
    },
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    EventSource: class { constructor() {} close() {} addEventListener() {} },
    fetch: async (url, init = {}) => {
      const body = init.body ? JSON.parse(init.body) : null;
      fetchCalls.push({ url: String(url), method: init.method || "GET", body });
      if (String(url).includes("/api/super/say")) {
        if (failNextSay) {
          failNextSay = false;
          return { ok: false, status: 500, headers: { get: () => "application/json" }, text: async () => '{"error":"boom"}' };
        }
        const out = JSON.stringify({ entry: body?.re || "e1", trigger: "t1", picked: !!body?.pick });
        return { ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => out };
      }
      if (String(url).includes("/api/state")) {
        return { ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => '{"ok":true,"agents":[],"shells":[],"machines":[]}' };
      }
      if (String(url).includes("/api/super")) {
        return { ok: false, status: 503, headers: { get: () => "application/json" }, text: async () => '{"error":"offline"}' };
      }
      return { ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => '{"ok":true}' };
    },
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;

  const hook = [
    ";window.__delTest = {",
    "  DELEGATE_DECISION_COPY,",
    "  delegateDecisionLabel,",
    "  shouldShowDelegateDecisionBtn,",
    "  replyOptsMarkup,",
    "  replyOptsSig,",
    "  patchReplyReceiptInPlace,",
    "  handleQuickOptionClick,",
    "  activePending,",
    "  renderPendingBar,",
    "  pickedReplyOpts,",
    "  setSup(s) { sup = { ...sup, ...s, hasPending: true }; },",
    "  setView(v) { view = v; },",
    "};",
  ].join("\n");
  const idx = appSrc.lastIndexOf("})();");
  assert.ok(idx > 0, label + ": IIFE end");
  const ctx = vm.createContext(sandbox);
  vm.runInContext(i18nSrc, ctx);
  vm.runInContext(appSrc.slice(0, idx) + hook + appSrc.slice(idx), ctx, { filename: label });
  const T = sandbox.__delTest;
  sandbox.CollieI18n.setLang("zh");
  T.setView("collie");

  const nowIso = new Date().toISOString();

  // 1) Normal >=2 options -> eligible in zh & en, rendered at end after 补充一句.
  const normalCard = { id: "e1", role: "collie", text: "页面排版选哪种风格？", at: nowIso, options: ["紧凑列表", "双栏卡片"] };
  assert.equal(T.shouldShowDelegateDecisionBtn(normalCard, normalCard.options, [normalCard]), true, label + ": normal 2-opt card eligible");
  const zhHtml = T.replyOptsMarkup(normalCard, 0, [normalCard], new Set(["e1"]));
  assert.ok(zhHtml.includes('class="reply-opt reply-opt-delegate" data-opt="就决定交给你了" data-delegate-opt="1"'), label + ": zh delegate button rendered");
  assert.ok(zhHtml.includes('class="reply-delegate-paw"'), label + ": zh delegate button renders tilted paw SVG");
  assert.ok(zhHtml.indexOf("reply-more-btn") < zhHtml.indexOf("reply-opt-delegate"), label + ": delegate chip sits at end of option row after add-note");

  sandbox.CollieI18n.setLang("en");
  const enHtml = T.replyOptsMarkup(normalCard, 0, [normalCard], new Set(["e1"]));
  assert.ok(enHtml.includes('class="reply-opt reply-opt-delegate" data-opt="Your call" data-delegate-opt="1"'), label + ": en delegate button rendered as Your call");
  sandbox.CollieI18n.setLang("zh");

  // 2) Single-option, --check, quota-switch, peer-note -> NOT shown.
  assert.equal(T.shouldShowDelegateDecisionBtn({ id: "e2", role: "collie", text: "确认继续", options: ["继续"] }, ["继续"], []), false, label + ": single-opt excluded");
  const checkCard = { id: "e3", role: "collie", text: "请手动核对", check: true };
  assert.ok(!T.replyOptsMarkup(checkCard, 0, [checkCard], new Set(["e3"])).includes("reply-opt-delegate"), label + ": --check card excluded");
  const switchCard = { id: "e4", role: "collie", text: "额度已满", tone: "quota-switch", options: ["切引擎 A", "切引擎 B"], switch_options: [{ label: "切引擎 A", kind: "codex" }, { label: "切引擎 B", kind: "claude" }] };
  assert.equal(T.shouldShowDelegateDecisionBtn(switchCard, switchCard.options, []), false, label + ": quota-switch excluded");
  assert.ok(!T.replyOptsMarkup(switchCard, 0, [switchCard], new Set(["e4"])).includes("reply-opt-delegate"), label + ": quota-switch markup omits delegate");

  // 3) Dedup exemption: existing delegation option (including 就决定交给你了 & Your call & legacy variants).
  const dupOptsList = [
    ["方案 A", "就决定交给你了"],
    ["方案 A", "你来定"],
    ["方案 A", "你看着办"],
    ["方案 A", "你来判断"],
    ["方案 A", "听你的"],
    ["方案 A", "交给你"],
    ["方案 A", "由你决定"],
    ["Option A", "You decide"],
    ["Option A", "Your call"],
    ["Option A", "Up to you"],
  ];
  for (const opts of dupOptsList) {
    const c = { id: "edup", role: "collie", text: "选一个方案", options: opts };
    assert.equal(T.shouldShowDelegateDecisionBtn(c, opts, [c]), false, label + ": dedup must skip when options include " + JSON.stringify(opts));
  }

  // 4) External approval context exemption even with neutral option copy.
  const extOriginEntry = { id: "uext", role: "user", text: "外部群消息", source_label: "Group · #ops" };
  const extCards = [
    { name: "approval_action", e: { id: "ea1", role: "collie", text: "草稿如下", options: ["好", "再改"], approval_action: "feishu_reply" } },
    { name: "peer ref", e: { id: "ea2", role: "collie", text: "收到好友来信", options: ["方案 A", "方案 B"], ref: "peer:sam" } },
    { name: "source_label", e: { id: "ea3", role: "collie", text: "看下这条动态", options: ["方案 A", "方案 B"], source_label: "GitHub · org/repo#9" } },
    { name: "source_url", e: { id: "ea4", role: "collie", text: "处理这个链接", options: ["方案 A", "方案 B"], source_url: "https://example.com/pr/9" } },
    { name: "re.source_label", e: { id: "ea5", role: "collie", text: "看下怎么回", options: ["方案 A", "方案 B"], re: { entry: "uext", source_label: "Group · #ops" } } },
    { name: "re.entry external", e: { id: "ea6", role: "collie", text: "看下怎么回", options: ["方案 A", "方案 B"], re: { entry: "uext" } } },
  ];
  for (const tc of extCards) {
    assert.equal(T.shouldShowDelegateDecisionBtn(tc.e, tc.e.options, [extOriginEntry, tc.e]), false, label + ": external approval context (" + tc.name + ") must be exempt");
  }

  // 5) Regular >=2-option cards with formerly filtered action keywords now uniformly show the delegate chip.
  const keywordCards = [
    { name: "发群", e: { id: "hr1", role: "collie", text: "公告已拟好，发群吗？", options: ["发群", "先不发"] } },
    { name: "外发", e: { id: "hr2", role: "collie", text: "对外草稿就绪", options: ["外发", "取消"] } },
    { name: "发版", e: { id: "hr3", role: "collie", text: "v0.4.0 验收完成", options: ["直接发版", "先等等"] } },
    { name: "删除", e: { id: "hr4", role: "collie", text: "清理旧文件", options: ["全部删除", "保留"] } },
    { name: "清空", e: { id: "hr5", role: "collie", text: "缓存已满", options: ["清空缓存", "先不管"] } },
    { name: "合并", e: { id: "hr6", role: "collie", text: "分支检查通过", options: ["合并到 main", "再等等"] } },
    { name: "覆盖", e: { id: "hr7", role: "collie", text: "配置有冲突", options: ["覆盖本地", "保留现有"] } },
    { name: "确认发送", e: { id: "hr8", role: "collie", text: "回复草稿如下", options: ["确认发送", "先不回"] } },
    { name: "付款", e: { id: "hr9", role: "collie", text: "账单 199 元待处理", options: ["确认付款", "暂不支付"] } },
    { name: "topic 发版", e: { id: "hr10", role: "collie", text: "要继续下一步吗？", topic: "正式发版", options: ["继续", "暂停"] } },
    { name: "EN delete", e: { id: "hr11", role: "collie", text: "Remove stale snapshots?", options: ["Delete all", "Keep"] } },
    { name: "EN send", e: { id: "hr12", role: "collie", text: "Draft reply ready", options: ["Send", "Cancel"] } },
    { name: "EN pay", e: { id: "hr13", role: "collie", text: "Invoice ready for checkout", options: ["Pay now", "Skip"] } },
  ];
  for (const tc of keywordCards) {
    assert.equal(T.shouldShowDelegateDecisionBtn(tc.e, tc.e.options, [tc.e]), true, label + ": regular card with keyword (" + tc.name + ") must show delegate chip");
    const html = T.replyOptsMarkup(tc.e, 0, [tc.e], new Set([tc.e.id]));
    assert.ok(html.includes('class="reply-opt reply-opt-delegate"'), label + ": markup for (" + tc.name + ") renders delegate chip");
  }

  // 6) Code-fence prose stays eligible.
  const codeCard = {
    id: "ecode", role: "collie",
    text: "两种写法你更喜欢哪一种？\n" + "\x60\x60\x60js\n// delete unused key\nconst a = 1;\n\x60\x60\x60",
    options: ["写法 A", "写法 B"],
  };
  assert.equal(T.shouldShowDelegateDecisionBtn(codeCard, codeCard.options, [codeCard]), true, label + ": code fence prose stays eligible");

  // 7) Click flow: sends pick=true with 「就决定交给你了」, settles receipt, clears bottom pending bar!
  const card10 = { id: "e10", role: "collie", text: "按钮间距选哪种？", at: nowIso, options: ["宽松 12px", "紧凑 8px"] };
  T.setSup({
    router: { alive: true, status: "idle" },
    entries: [card10],
    pending: [{ id: "e10", at: nowIso, summary: "按钮间距选哪种？", options: ["宽松 12px", "紧凑 8px"], kind: "opt" }],
    pinned: [],
    workers: [],
  });
  T.renderPendingBar();
  assert.equal(T.activePending().length, 1, label + ": pending bar starts with e10");
  assert.equal(getEl("#pending-wrap").hidden, false, label + ": pending bar visible before click");

  const fakeGrp = makeEl("grp-e10");
  fakeGrp.dataset.entry = "e10";
  const fakeDelBtn = makeEl("del-e10", "BUTTON");
  fakeDelBtn.dataset.opt = T.delegateDecisionLabel();
  fakeDelBtn.dataset.delegateOpt = "1";
  fakeDelBtn.closest = (sel) => (sel === ".reply-opt[data-opt]" ? fakeDelBtn : sel === ".reply-opts[data-entry]" ? fakeGrp : null);
  fetchCalls = [];
  await T.handleQuickOptionClick({ target: fakeDelBtn, preventDefault() {} });

  const sayCall = fetchCalls.find((c) => c.url.includes("/api/super/say"));
  assert.ok(sayCall && sayCall.body.pick === true && sayCall.body.re === "e10" && sayCall.body.text === "就决定交给你了",
    label + ": click submits pick=true with 就决定交给你了, got " + JSON.stringify(sayCall));
  assert.equal(T.activePending().length, 0, label + ": pending queue clears e10 immediately after click");
  assert.equal(getEl("#pending-wrap").hidden, true, label + ": bottom pending bar hides at 0 pending");

  const receiptHtml = T.replyOptsMarkup(card10, 0, [card10], new Set());
  assert.ok(receiptHtml.includes('class="reply-receipt"') && receiptHtml.includes("就决定交给你了") && !receiptHtml.includes("reply-opt-delegate"),
    label + ": options row collapses into decision receipt with 就决定交给你了");

  // 8) In-place receipt patch (is-sending -> SSE settled) preserves <details> identity for delegate receipts!
  const mkReceiptNode = (sending, textVal) => {
    const valEl = makeEl("", "SPAN"); valEl.textContent = textVal;
    const sumEl = makeEl("", "SUMMARY");
    const node = makeEl("", "DETAILS");
    node.className = "reply-receipt" + (sending ? " is-sending" : "");
    node.dataset.entry = "e10";
    node.querySelector = (s) => (s === ".rr-val" ? valEl : s.includes("summary") ? sumEl : null);
    return node;
  };
  const oldRec = mkReceiptNode(true, "就决定交给你了");
  const newRec = mkReceiptNode(false, "就决定交给你了");
  const patchRes = T.patchReplyReceiptInPlace(oldRec, newRec);
  assert.ok(patchRes && !oldRec.classList.contains("is-sending"), label + ": delegate receipt patches in-place without DOM replacement");

  // 9) English click sends "Your call" and rollback restores state on API failure.
  sandbox.CollieI18n.setLang("en");
  const card11 = { id: "e11", role: "collie", text: "Which theme?", at: nowIso, options: ["Warm light", "Cool slate"] };
  T.setSup({
    router: { alive: true, status: "idle" },
    entries: [card11],
    pending: [{ id: "e11", at: nowIso, summary: "Which theme?", options: ["Warm light", "Cool slate"], kind: "opt" }],
    pinned: [],
    workers: [],
  });
  const grp11 = makeEl("grp-e11"); grp11.dataset.entry = "e11";
  const btn11 = makeEl("del-e11", "BUTTON");
  btn11.dataset.opt = T.delegateDecisionLabel();
  btn11.closest = (sel) => (sel === ".reply-opt[data-opt]" ? btn11 : sel === ".reply-opts[data-entry]" ? grp11 : null);
  failNextSay = true;
  await T.handleQuickOptionClick({ target: btn11, preventDefault() {} });
  assert.equal(T.pickedReplyOpts.has("e11"), false, label + ": rollback clears pickedReplyOpts on API error");
  assert.equal(T.activePending().length, 1, label + ": rollback restores bottom pending bar on API error");

  fetchCalls = [];
  await T.handleQuickOptionClick({ target: btn11, preventDefault() {} });
  const enSay = fetchCalls.find((c) => c.url.includes("/api/super/say"));
  assert.ok(enSay && enSay.body.pick === true && enSay.body.text === "Your call",
    label + ": EN click submits Your call, got calls=" + JSON.stringify(fetchCalls) + " busy=" + JSON.stringify(grp11.dataset) + " toast=" + getEl("#toast").textContent);
  assert.equal(T.activePending().length, 0, label + ": EN click clears bottom pending bar");
}

(async () => {
  await runSuite("web/app.js", webAppSrc, webI18nSrc);
  await runSuite("docs/demo/app.js", demoAppSrc, demoI18nSrc);
  console.log("ALL DELEGATE DECISION CHIP TESTS PASSED");
})().catch((err) => { console.error(err); process.exit(1); });
`
	out, err := runNodeTest(t, root, script)
	if err != nil {
		t.Fatalf("delegate decision chip JS test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL DELEGATE DECISION CHIP TESTS PASSED") {
		t.Fatalf("missing completion marker:\n%s", string(out))
	}
}
