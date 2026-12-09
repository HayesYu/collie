package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestWebFullUXPolish1209 verifies all 12 UX polish fixes across web/ and docs/demo/:
//   - P0-1: Main chat .super-jump centered over .cbox across desktop/tablet/mobile with pure-CSS bottom clearance for trailing unfinished decision options.
//   - P1-2: High-contrast light/dark ANSI terminal palette, minimumContrastRatio, and horizontal scroll overflow cues.
//   - P1-3: Share card sticky .sc-png-meta (unclipped) and user bubble local attachment path sanitization to [图片]/[附件].
//   - P1-4: Topic drawer .td-worker running/retrying spinner concentric 10px ring with border-box centering.
//   - P1-5: Quote eyebrow & pin summary replace raw paperclip emoji with monochrome SVG icons + i18n labels.
//   - P1-6: Notebook compact Goals header count aligns strictly with +N overflow pill (and explicit +N 已完成 / +N done).
//   - P1-7: .btn strips native link underline and Notification card sibling buttons share bordered .btn.small styling.
//   - P1-8: Global search default archived worker list deduplicates same ended run across workers + history without merging distinct sessions.
//   - P2-9: Settings 3-column grid widens Agent column while slimming Effort, and Notification picker avoids wrapping subtitle.
//   - P2-10: Integrations paired pals overview hides bare IPv4/IPv6 URLs while showing clean note/status/count, and peer.cardSub avoids truncation.
//   - P2-11: Global search top-right meta count and bottom-left hint use the exact same combined denominator.
//   - P2-13: Memory active tasks filter out tasks/index.md; Devices hint is direction-agnostic; topbar model popover strips colon routing prefixes and prevents orphan trailing chars.
func TestWebFullUXPolish1209(t *testing.T) {
	t.Parallel()
	requireNode(t)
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
const bundle = require(path.resolve(rootDir, "scripts/web-bundle.cjs"));
const cssSrc = bundle.readWebAppCSS(rootDir);
const demoCssSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.css"), "utf8");
const appSrc = bundle.readWebAppJS(rootDir);
const demoAppSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.js"), "utf8");
const shareCssSrc = fs.readFileSync(path.join(rootDir, "web", "share-card.css"), "utf8");
const demoShareCssSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "share-card.css"), "utf8");
const shareJsSrc = fs.readFileSync(path.join(rootDir, "web", "share-card.js"), "utf8");
const demoShareJsSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "share-card.js"), "utf8");
const i18nSrc = fs.readFileSync(path.join(rootDir, "web", "i18n.js"), "utf8");

assert.equal(demoCssSrc.startsWith(cssSrc), true, "docs/demo/app.css stays synced");
assert.equal(demoShareCssSrc, shareCssSrc, "docs/demo/share-card.css stays synced");
assert.equal(demoShareJsSrc, shareJsSrc, "docs/demo/share-card.js stays synced");

// ── 1. Static CSS Contracts (P0-1, P1-2, P1-3, P1-4, P1-7, P2-9, P2-13) ──
for (const [label, css] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  // P0-1: centered .super-jump aligned to .cbox + pure-CSS bottom clearance for trailing decision options
  assert.equal(/\.super-jump\s*\{\s*position:\s*absolute;\s*left:\s*50%;\s*right:\s*auto;\s*bottom:\s*calc\(100% \+ 10px\);\s*opacity:\s*1;\s*translate:\s*-50% 0;/.test(css), true, label + ": .super-jump centered cleanly above composer");
  assert.equal(/\.super-jump\s+\.sj-badge\s*\{[^}]*left:\s*21px;\s*right:\s*auto;/.test(css), true, label + ": .super-jump .sj-badge keeps top-right offset on centered button");
  assert.equal(css.includes("left: calc(50% + (var(--comp-pl) - var(--comp-pr)) / 2);"), true, label + ": .super-jump centers over .cbox across asymmetric 1280px-1399px composer padding");
  assert.equal(
    css.includes("#v-collie > .viewer:has(~ #super-composer > .super-jump:not([hidden]):not([data-closing])) > #super-thread:has(> :last-child :is(.decision-wrap, .reply-opts:not(.is-done):not(.reply-picked))) {\n  padding-bottom: calc(var(--thread-pb, 24px) + 48px);\n}"),
    true,
    label + ": reserves 48px bottom clearance on #v-collie > .viewer > #super-thread via sibling :has() when .super-jump is visible over trailing unfinished decision options",
  );
  assert.equal(
    css.includes("#v-collie:has("),
    false,
    label + ": must not attach :has() to root #v-collie (prevents full-view style recalculation on unrelated DOM updates)",
  );

  // P1-2: terminal horizontal scrolling + overflow fade reuse
  assert.equal(css.includes("scrollbar-width: thin; scrollbar-color: var(--scroll-thumb) transparent;"), true, label + ": .screen exposes clean thin horizontal scrollbar");
  assert.equal(css.includes(".td-workers.is-overflow, .screen.is-overflow {"), true, label + ": .screen shares horizontal overflow edge fade");

  // P1-4: concentric spinner with border-box & transform-origin center for .td-worker and base .dot
  assert.equal(css.includes(".dot.working::after, .dot.starting::after {\n    content: \"\"; position: absolute; inset: -4px; box-sizing: border-box;"), true, label + ": base .dot.working::after uses border-box");
  assert.equal(css.includes(".td-worker .dot.working, .td-worker .dot.starting,"), true, label + ": .td-worker included in concentric 10px spinner rules");
  assert.equal(css.includes(".td-worker .dot.working::after, .td-worker .dot.starting::after,"), true, label + ": .td-worker spinner ::after included in concentric rules");
  assert.equal(css.includes(".td-worker .dot.retrying::after,"), true, label + ": .td-worker retrying spinner included in concentric rules");

  // P1-7: .btn strips native link underline
  assert.equal(/\.btn\s*\{[^}]*text-decoration:\s*none;/.test(css), true, label + ": .btn disables link underline");

  // P2-9: settings 3-column proportion & notification picker width cap
  assert.equal(css.includes(".set-grid.three { grid-template-columns: minmax(210px, 1.35fr) minmax(176px, 1.15fr) minmax(96px, 0.65fr); }"), true, label + ": .set-grid.three widens Agent and trims Effort column");
  assert.equal(css.includes(".pref .pick { flex: 0 1 auto; width: auto; min-width: 176px; max-width: 240px; }"), true, label + ": .pref .pick prevents crushing subtitle into two lines");

  // P2-13: topbar model popover prevents orphan trailing character
  assert.equal(/\.chp-pop\s+\.ctx-desc\s*\{[^}]*text-wrap:\s*pretty;/.test(css), true, label + ": .chp-pop .ctx-desc uses text-wrap: pretty");
}

// P1-3: Share card sticky bottom metadata row without image squish
assert.equal(/\.sc-png-meta\s*\{[^}]*position:\s*sticky;\s*bottom:\s*0;/.test(shareCssSrc), true, "share-card.css pins .sc-png-meta cleanly above footer");
assert.equal(shareCssSrc.includes("max-height: 58vh;"), false, "share-card.css does not squish tall 2x preview images");

// ── 2. Share Card Attachment Sanitization Runtime Test (P1-3) ──
{
  const sCtx = vm.createContext({
    console, Math, Date, JSON, RegExp, Set, Map, Array, Object, String, Number, Boolean, Error, Promise,
    navigator: { language: "zh-CN", languages: ["zh-CN"] },
    localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    dispatchEvent() {}, addEventListener() {},
    window: null,
    document: {
      documentElement: { dataset: {}, getAttribute: () => "light", setAttribute() {} },
      querySelectorAll: () => [],
      querySelector: () => null,
    },
  });
  sCtx.window = sCtx;
  sCtx.globalThis = sCtx;
  vm.runInContext(i18nSrc, sCtx, { filename: "web/i18n.js" });
  const scMarker = '  if (typeof window !== "undefined") window.__collieShareCard = api;';
  assert.equal(shareJsSrc.includes(scMarker), true, "share-card export marker present");
  const scInst = shareJsSrc.replace(
    scMarker,
    "  window.__SC_T = { stripUserAttachHeader, parseMessageBlocks, formatUserAttachLabel, snippetOf, buildDomCardHtml };\n" + scMarker,
  );
  vm.runInContext(scInst, sCtx, { filename: "web/share-card.js" });
  const SC = sCtx.__SC_T;

  const uImg = {
    id: "u1",
    role: "user",
    at: "2026-12-09T12:01:00Z",
    text: "现在全局不可以点击展开了\n\n附件：\n/home/alex/.collie/uploads/20261209/b700d6-image.png",
  };
  const sp1 = SC.stripUserAttachHeader(uImg.text);
  assert.equal(sp1.body, "现在全局不可以点击展开了", "strips trailing Chinese 附件： block cleanly");
  assert.equal(sp1.imageCount, 1, "detects 1 uploaded image");
  assert.equal(sp1.fileCount, 0, "no non-image file");
  const b1 = SC.parseMessageBlocks(uImg, "m0");
  assert.equal(b1.length, 2, "user turn splits into paragraph + attach block");
  assert.equal(SC.formatUserAttachLabel(b1[1]), "[图片]", "single image formats as [图片]");

  const cardHtml = SC.buildDomCardHtml({
    theme: "light", coat: "border", showEyebrow: false, showColophon: false, hideUser: false, sanitize: false,
    userLabel: "我", assistantName: "Collie", topic: "", eyebrowMeta: "", redactedIds: new Set(),
    messages: [{ role: "user", time: "20:01", blocks: b1 }],
  });
  assert.equal(cardHtml.includes("/home/alex/.collie/uploads"), false, "share card HTML must never leak local upload absolute path");
  assert.equal(cardHtml.includes("[图片]"), true, "share card HTML renders [图片] placeholder");

  // Inline upload path & single-line file & prose guard
  const inlineRes = SC.stripUserAttachHeader("看下 /home/alex/.collie/uploads/20261209/a1b2c3-spec.pdf 和截图");
  assert.equal(inlineRes.body.includes("/home/alex/.collie/uploads"), false, "inline upload path scrubbed");
  assert.equal(inlineRes.body.includes("[附件]"), true, "inline non-image upload path becomes [附件]");

  const proseRes = SC.stripUserAttachHeader("请看说明\n附件：请先备份数据库");
  assert.equal(proseRes.body.includes("请先备份数据库"), true, "normal prose mentioning 附件： is preserved");

  // English localization
  sCtx.CollieI18n.setLang("en");
  assert.equal(SC.formatUserAttachLabel({ imageCount: 1, fileCount: 0, count: 1 }), "[Image]", "EN single image tag");
  assert.equal(SC.formatUserAttachLabel({ imageCount: 0, fileCount: 2, count: 2 }), "[Attachments ×2]", "EN multi attachment tag");
}

// ── 3. Full App VM Runtime Tests (P1-2, P1-5, P1-6, P1-7, P1-8, P2-10, P2-11, P2-13) ──
function makeClassList() {
  const s = new Set();
  return {
    add: (...cs) => cs.forEach((c) => c && s.add(c)),
    remove: (...cs) => cs.forEach((c) => s.delete(c)),
    toggle: (c, f) => { const on = f === undefined ? !s.has(c) : !!f; if (on) s.add(c); else s.delete(c); return on; },
    contains: (c) => s.has(c),
    toString: () => [...s].join(" "),
  };
}
const els = new Map();
function makeEl(id = "", tag = "DIV") {
  const attrs = new Map(), listeners = new Map();
  let _html = "", _txt = "";
  const el = {
    id, tagName: tag, localName: tag.toLowerCase(), nodeType: 1,
    hidden: false, disabled: false, value: "", title: "", tabIndex: 0,
    scrollLeft: 0, scrollTop: 0, scrollWidth: 0, clientWidth: 0, scrollHeight: 0, clientHeight: 0,
    style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => "" },
    dataset: {}, classList: makeClassList(), children: [],
    get innerHTML() { return _html; }, set innerHTML(v) { _html = String(v ?? ""); },
    get textContent() { return _txt; }, set textContent(v) { _txt = String(v ?? ""); },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener() {},
    dispatch(t, ev = {}) { for (const fn of listeners.get(t) || []) fn({ preventDefault() {}, stopPropagation() {}, target: el, currentTarget: el, ...ev }); },
    querySelector(sel) {
      if (sel.startsWith("#")) return getEl(sel);
      return getEl((el.id || "el") + "::" + sel);
    },
    querySelectorAll: () => [],
    closest: () => null,
    contains: () => false,
    focus() {}, blur() {}, scrollIntoView() {}, setSelectionRange() {}, remove() {},
    append(...cs) { el.children.push(...cs); },
    prepend(...cs) { el.children.unshift(...cs); },
    appendChild(c) { el.children.push(c); return c; },
    insertBefore(c) { el.children.push(c); return c; },
    replaceChildren(...cs) { el.children = cs; },
    after() {}, before() {},
    animate: () => ({ finished: Promise.resolve(), cancel() {}, onfinish: null }),
    getBoundingClientRect: () => ({ top: 0, left: 0, right: 400, bottom: 300, width: 400, height: 300 }),
  };
  return el;
}
function getEl(sel) {
  if (!els.has(sel)) els.set(sel, makeEl(sel.startsWith("#") ? sel.slice(1) : sel));
  return els.get(sel);
}

let themeTokens = { "--term-bg": "#fbfbfa", "--term-fg": "#1b1b1b", "--mono": "monospace" };
let darkMatches = false;
const storage = new Map();
const ctx = vm.createContext({
  console, Math, Date, JSON, RegExp, Set, Map, Array, Object, String, Number, Boolean, Error, Promise, URL, URLSearchParams,
  encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite,
  setTimeout: (fn) => { return 1; }, clearTimeout() {}, setInterval: () => 1, clearInterval() {},
  requestAnimationFrame: (fn) => { fn(0); return 1; }, cancelAnimationFrame() {},
  queueMicrotask: (fn) => Promise.resolve().then(fn),
  performance: { now: () => 1000 },
  innerWidth: 1440, innerHeight: 900, devicePixelRatio: 2,
  visualViewport: { width: 1440, height: 900, offsetTop: 0, scale: 1, addEventListener() {}, removeEventListener() {} },
  scrollTo() {}, open() {}, getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  navigator: { platform: "MacIntel", language: "zh-CN", languages: ["zh-CN"], userAgent: "Test", clipboard: { writeText: async () => {} } },
  location: { origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", hash: "#/collie", pathname: "/", search: "" },
  history: { replaceState() {}, pushState() {} },
  localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
  sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: (q) => ({ matches: q.includes("prefers-color-scheme: dark") ? darkMatches : false, addEventListener() {}, removeEventListener() {} }),
  getComputedStyle: () => ({ getPropertyValue: (k) => themeTokens[k] || "", paddingLeft: "14px", paddingRight: "14px", paddingTop: "12px", paddingBottom: "12px" }),
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  fetch: async () => ({ ok: true, status: 200, headers: { get: () => "" }, json: async () => ({}), text: async () => "" }),
  EventSource: function () { this.close = () => {}; this.addEventListener = () => {}; },
  AbortController: function () { this.signal = {}; this.abort = () => {}; },
  MutationObserver: function () { this.observe = () => {}; this.disconnect = () => {}; },
  ResizeObserver: function () { this.observe = () => {}; this.disconnect = () => {}; },
  IntersectionObserver: function () { this.observe = () => {}; this.disconnect = () => {}; },
  CustomEvent: function (t, o) { this.type = t; this.detail = o?.detail; },
  Event: function (t) { this.type = t; },
  HTMLElement: function () {},
  HTMLDialogElement: function () {},
  Element: function () {},
  Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
  CSS: { escape: (s) => String(s), supports: () => false },
  document: {
    hidden: false, visibilityState: "visible", activeElement: null,
    documentElement: {
      dataset: {},
      classList: makeClassList(),
      style: { setProperty() {}, removeProperty() {} },
      getAttribute: () => (darkMatches ? "dark" : "light"),
      setAttribute() {},
      removeAttribute() {},
    },
    body: makeEl("body", "BODY"),
    head: makeEl("head", "HEAD"),
    querySelector: (sel) => getEl(sel),
    querySelectorAll: () => [],
    getElementById: (id) => getEl("#" + id),
    createElement: (tag) => makeEl("", tag.toUpperCase()),
    createTextNode: (t) => ({ nodeType: 3, textContent: String(t) }),
    addEventListener() {}, removeEventListener() {},
  },
});
ctx.window = ctx;
ctx.globalThis = ctx;

vm.runInContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const bootMarker = "  boot();\n})();";
assert.equal(appSrc.includes(bootMarker), true, "boot marker present in web/app.js");
const expose = [
  "  window.__UX = {",
  "    termTheme, syncScreenOverflowX, formatQuoteSnippet, renderSuperQuoteHtml, clientPinSummary,",
  "    setNotebookData: (d) => { notebookData = d; _lastNotebookRenderKey = ''; },",
  "    renderNotebook, setSup: (s) => { sup = normSup(s); }, setHist: (h) => { hist = h || []; },",
  "    setState: (s) => { state = { ...state, ...s }; },",
  "    collectArchivedWorkerTasks, archiveForWorker, peerOverviewRowsHTML, renderMemoryHTML,",
  "    renderPrefs, setPrefsTab: (t) => { prefsTab = t; },",
  "    cleanModelOptionSubId,",
  "    runSearchRender: (q, hits, total, hasMore) => {",
  "      const inp = $('#super-search-input'); inp.value = q;",
  "      searchQuery = q; searchHits = hits; searchTotal = total; searchHasMore = hasMore;",
  "      superSearchOpen = true; window.__collieRefreshSearchResults();",
  "    },",
  "    expandSearchTasks: () => { searchTasksExpanded = true; window.__collieRefreshSearchResults(); },",
  "  };",
].join("\n");
vm.runInContext(appSrc.replace(bootMarker, expose + "\n})();"), ctx, { filename: "web/app.js" });
const UX = ctx.__UX;

// Helper: WCAG 2.1 contrast ratio
function hexLum(hex) {
  const m = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex);
  assert.equal(Boolean(m), true, "valid 6-digit hex: " + hex);
  const ch = [1, 2, 3].map((i) => {
    const v = parseInt(m[i], 16) / 255;
    return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
  });
  return 0.2126 * ch[0] + 0.7152 * ch[1] + 0.0722 * ch[2];
}
function contrastRatio(fgHex, bgHex) {
  const l1 = hexLum(fgHex), l2 = hexLum(bgHex);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

// ── P1-2: Light/Dark ANSI terminal palette contrast + horizontal overflow classes ──
{
  themeTokens = { "--term-bg": "#fbfbfa", "--term-fg": "#1b1b1b" };
  darkMatches = false;
  const lt = UX.termTheme();
  assert.equal(lt.background, "#fbfbfa", "light termTheme uses opaque --term-bg so minimumContrastRatio compares against light paper");
  assert.equal(lt.foreground, "#1b1b1b");
  for (const k of ["yellow", "brightYellow", "green", "brightGreen", "cyan", "brightCyan", "brightBlack", "white", "brightWhite"]) {
    const cr = contrastRatio(lt[k], lt.background);
    assert.equal(cr >= 4.5, true, "light ANSI " + k + " (" + lt[k] + ") must meet >=4.5:1 contrast on " + lt.background + ", got " + cr.toFixed(2));
  }

  themeTokens = { "--term-bg": "#131316", "--term-fg": "#e6e6e3" };
  darkMatches = true;
  const dk = UX.termTheme();
  assert.equal(dk.background, "#131316", "dark termTheme uses dark --term-bg");
  assert.equal(contrastRatio(dk.yellow, dk.background) >= 7.0, true, "dark ANSI yellow stays bright and crisp");
  assert.equal(appSrc.includes("minimumContrastRatio: 4.5"), true, "terminals enable minimumContrastRatio: 4.5");

  const scEl = makeEl("wd-screen");
  scEl.clientWidth = 420; scEl.scrollWidth = 620; scEl.scrollLeft = 0;
  UX.syncScreenOverflowX(scEl);
  assert.equal(scEl.classList.contains("is-overflow"), true, "wide terminal sets is-overflow");
  assert.equal(scEl.classList.contains("more-start"), false, "at left edge more-start is false");
  assert.equal(scEl.classList.contains("more-end"), true, "at left edge more-end is true");
  scEl.scrollLeft = 200;
  UX.syncScreenOverflowX(scEl);
  assert.equal(scEl.classList.contains("more-start"), true, "scrolled right sets more-start");
  assert.equal(scEl.classList.contains("more-end"), false, "at right edge clears more-end");
}

// ── P1-5: Quote eyebrow & pin summary replace raw 📎 with monochrome SVG + i18n text ──
{
  ctx.CollieI18n.setLang("zh");
  const imgEntry = { id: "u-img", role: "user", text: "附件：\n/home/alex/.collie/uploads/20261209/a1b2c3-shot.png" };
  const fileEntry = { id: "u-pdf", role: "user", text: "附件：\n/home/alex/.collie/uploads/20261209/a1b2c3-report.pdf" };
  const byId = new Map([["u-img", imgEntry], ["u-pdf", fileEntry]]);
  const dummyInfo = { byId };

  const qImgHtml = UX.renderSuperQuoteHtml(
    { q: { entry: "u-img", who: "你", text: "📎" }, targetId: "u-img", isWorkerQuote: false, openRoot: "", topicTitle: "", totalCount: 1, hasExplicitTopic: false, workerLabel: "", fullTitle: "" },
    { id: "c1", role: "collie" }, byId, dummyInfo, dummyInfo,
  );
  assert.equal(qImgHtml.includes("📎"), false, "pure-image quote eyebrow must never contain OS emoji 📎");
  assert.equal(qImgHtml.includes('class="re-att-ico"'), true, "pure-image quote renders monochrome SVG icon");
  assert.equal(qImgHtml.includes(">图片<"), true, "pure-image quote renders ZH 图片 label");

  const qFileHtml = UX.renderSuperQuoteHtml(
    { q: { entry: "u-pdf", who: "你", text: "📎" }, targetId: "u-pdf", isWorkerQuote: false, openRoot: "", topicTitle: "", totalCount: 1, hasExplicitTopic: false, workerLabel: "", fullTitle: "" },
    { id: "c2", role: "collie" }, byId, dummyInfo, dummyInfo,
  );
  assert.equal(qFileHtml.includes("📎"), false, "file quote eyebrow has no 📎");
  assert.equal(qFileHtml.includes(">report.pdf<"), true, "single-file quote shows stripped filename");

  const qFallback = UX.formatQuoteSnippet("📎", null);
  assert.equal(qFallback.html.includes("📎"), false, "unloaded 📎 fallback strips OS emoji");
  assert.equal(qFallback.html.includes('class="re-att-ico"'), true, "unloaded 📎 fallback renders monochrome paperclip SVG");
  assert.equal(qFallback.plain, "附件", "unloaded 📎 fallback shows ZH 附件 label");

  const qTextPlusImg = UX.formatQuoteSnippet("帮我看下 📎", imgEntry);
  assert.equal(qTextPlusImg.html.includes("📎"), false, "text+image quote strips 📎");
  assert.equal(qTextPlusImg.html.includes("is-trailing"), true, "text+image quote appends trailing monochrome SVG");

  assert.equal(UX.clientPinSummary(imgEntry).includes("📎"), false, "clientPinSummary never leaks 📎");
  assert.equal(UX.clientPinSummary(imgEntry), "图片", "clientPinSummary renders clean 图片 for pure image");

  ctx.CollieI18n.setLang("en");
  assert.equal(UX.formatQuoteSnippet("📎", imgEntry).plain, "Image", "EN pure-image quote label");
  assert.equal(UX.formatQuoteSnippet("📎", null).plain, "Attachment", "EN fallback attachment label");
  ctx.CollieI18n.setLang("zh");
}

// ── P1-6: Notebook Goals header count aligns with +N pill ──
{
  const mkPlan = (i, status) => ({ id: "p" + i, title: "Goal " + i, status, state: status === "done" ? "done" : (i === 1 ? "doing" : "waiting") });
  const plans12 = [
    mkPlan(1, "doing"), mkPlan(2, "todo"), mkPlan(3, "todo"), mkPlan(4, "todo"), mkPlan(5, "todo"), mkPlan(6, "todo"),
    mkPlan(7, "done"), mkPlan(8, "done"), mkPlan(9, "done"), mkPlan(10, "done"), mkPlan(11, "done"), mkPlan(12, "done"),
  ];
  UX.setNotebookData({ date: "2026-12-09", tasks: [], plans: plans12, okr: { exists: true, counts: { doing: 1, todo: 5, done: 6, total: 12 } }, artifacts: [], timers: [] });
  UX.renderNotebook();
  const visibleRows = (getEl("#np-plans-list").innerHTML.match(/class="np-plan-row/g) || []).length;
  assert.equal(getEl("#np-plans-count").textContent, "6", "Goals header shows 6 active goals");
  assert.equal(visibleRows, 2, "compact view shows 2 rows");
  assert.equal(getEl("#np-plans-more").textContent, "+4", "2 visible + 4 = 6 active goals (never +10)");

  const plansDoneOnly = [mkPlan(1, "doing"), mkPlan(2, "todo"), mkPlan(3, "done"), mkPlan(4, "done"), mkPlan(5, "done")];
  UX.setNotebookData({ date: "2026-12-09", tasks: [], plans: plansDoneOnly, okr: { exists: true, counts: { doing: 1, todo: 1, done: 3, total: 5 } }, artifacts: [], timers: [] });
  UX.renderNotebook();
  assert.equal(getEl("#np-plans-count").textContent, "2", "Goals header shows 2 active goals");
  assert.equal(getEl("#np-plans-more").textContent, "+3 已完成", "when all active fit, overflow pill labels completed goals explicitly");
}

// ── P1-7: Settings Notification card sibling buttons share bordered .btn.small ──
{
  UX.setPrefsTab("notify");
  UX.renderPrefs();
  const notifyHtml = getEl("#prefs-body").innerHTML;
  assert.equal(notifyHtml.includes('class="btn small" data-go-tab="integrations"'), true, "Configure button uses .btn.small");
  assert.equal(notifyHtml.includes('class="btn small" data-act="open-mobile-connect"'), true, "Pair phone button uses matching bordered .btn.small (not ghost)");
  assert.equal(notifyHtml.includes('class="btn small ghost" data-act="open-mobile-connect"'), false, "Pair phone button must not use borderless ghost");
}

// ── P1-8 & P2-11: Global search ended-worker dedup & unified count/hint denominator ──
{
  const tNow = "2026-12-09T13:00:00.000Z";
  const tStart = "2026-12-09T12:55:00.000Z";
  UX.setState({ agents: [] });
  UX.setSup({
    entries: [],
    workers: [
      { name: "daily-sync-audit", label: "每日任务闭环对账", kind: "claude-custom", session: "sess-dup-1", status: "done", ended: true, task: "执行例行对账检查", created_at: tStart, ended_at: tNow },
      { name: "nightly-build", label: "夜间构建检查", kind: "codex", session: "", status: "done", ended: true, task: "核对构建产物", created_at: tStart, ended_at: tNow },
    ],
  });
  UX.setHist([
    // Duplicate archive of daily-sync-audit whose base kind ("claude") differs from plugin kind ("claude-custom")
    { id: "h-dup-1", name: "daily-sync-audit", label: "每日任务闭环对账", created_by: "collie", kind: "claude", session: "sess-dup-1", cwd: "/repo/ws", ended: tNow },
    // Duplicate archive of nightly-build where worker had empty session
    { id: "h-dup-2", name: "nightly-build", label: "夜间构建检查", created_by: "collie", kind: "codex", session: "sess-nb-1", cwd: "/repo/ws", ended: tNow },
    // Distinct earlier run of same worker name with a different session -> MUST NOT be deduplicated
    { id: "h-old-run", name: "daily-sync-audit", label: "每日任务闭环对账", created_by: "collie", kind: "claude", session: "sess-earlier-day", cwd: "/repo/ws", ended: "2026-12-08T13:00:00.000Z" },
  ]);
  const archived = UX.collectArchivedWorkerTasks();
  assert.equal(archived.length, 3, "deduplicates both same-run worker+archive pairs while preserving distinct earlier run");
  const curDup = archived.find((t) => t.source === "ended-worker" && t.matchSlug === "daily-sync-audit");
  assert.equal(curDup?.action?.histId, "h-dup-1", "surviving ended-worker wires up archive histId across plugin-kind mismatch");

  // P2-11: top-right meta and bottom-left hint share combined denominator
  const manyWorkers = Array.from({ length: 22 }, (_, i) => ({
    name: "git-task-" + i, label: "Git task " + i, kind: "codex", status: "done", ended: true, task: "run git check " + i, created_at: tStart, ended_at: tNow,
  }));
  UX.setSup({ entries: [], workers: manyWorkers });
  UX.setHist([]);
  const fakeHits = Array.from({ length: 30 }, (_, i) => ({ id: "e" + i, role: "collie", at: tNow, snippet: "git result " + i }));
  UX.runSearchRender("git", fakeHits, 482, true);
  assert.equal(getEl("#super-search-meta").textContent, "33/504 条", "top-right meta shows combined 33/504");
  assert.equal(getEl("#super-search-hint").textContent, "共 504 条命中，当前展示 33 条", "bottom-left hint matches combined 33/504");
  UX.expandSearchTasks();
  assert.equal(getEl("#super-search-meta").textContent, "52/504 条", "expanding tasks updates top-right meta to 52/504");
  assert.equal(getEl("#super-search-hint").textContent, "共 504 条命中，当前展示 52 条", "expanding tasks updates bottom-left hint to 52/504");
}

// ── P2-10: Integrations paired pals hides bare IP URLs & trims cardSub ──
{
  const rowsHtml = UX.peerOverviewRowsHTML([
    { id: "peer-a", name: "Alice 的 Collie", note: "工程搭子", mode: "advise", status: "active", primary_addr: "http://[2001:db8::42]:9967", today_count: 2 },
    { id: "peer-b", name: "Bob 的 Collie", mode: "advise", status: "revoked_by_peer", primary_addr: "http://10.0.0.12:7788", today_count: 0 },
  ], { enabled: true });
  assert.equal(rowsHtml.includes("2001:db8::42"), false, "peer overview row hides bare IPv6 URL");
  assert.equal(rowsHtml.includes("10.0.0.12:7788"), false, "peer overview row hides bare IPv4 URL");
  assert.equal(rowsHtml.includes("工程搭子"), true, "peer overview row renders clean remark note");
  assert.equal(rowsHtml.includes("今日 2 条"), true, "peer overview row keeps today count");
  assert.equal(ctx.CollieI18n.t("peer.cardSub"), "点对点收件箱 · 扫码加狗友", "peer.cardSub tightened to avoid 3-col truncation");
}

// ── P2-13: Memory filters tasks/index.md, Devices wording direction-agnostic, Topbar model sub-ID clean ──
{
  const memRes = UX.renderMemoryHTML({
    files: [
      { name: "tasks/index.md", text: "# Open tasks index\n- demo\n", size: 60, mod: "2026-12-09T12:00:00Z" },
      { name: "tasks/demo-work.md", text: "# Demo Work\n- step 1\n", size: 120, mod: "2026-12-09T12:00:00Z" },
    ],
    dreams: [],
  });
  const memHtml = String(memRes?.html ?? memRes ?? "");
  assert.equal(memHtml.includes("demo-work.md"), true, "Memory active tasks keeps real task files");
  assert.equal(memHtml.includes("Open tasks index"), false, "Memory active tasks filters out hub-maintained tasks/index.md");
  assert.equal(memHtml.includes(">index.md<"), false, "Memory active tasks does not render index.md row");

  assert.equal(ctx.CollieI18n.t("dev.pairMachineNetHint").includes("上面的"), false, "ZH devices hint avoids direction-dependent 上面的");
  assert.equal(ctx.CollieI18n.t("dev.pairMachineNetHint").includes("该地址"), true, "ZH devices hint uses direction-agnostic 该地址");
  ctx.CollieI18n.setLang("en");
  assert.equal(ctx.CollieI18n.t("dev.pairMachineNetHint").includes("above"), false, "EN devices hint avoids direction-dependent above");
  ctx.CollieI18n.setLang("zh");

  assert.equal(UX.cleanModelOptionSubId("gateway:86:gemini-4-neon-261118"), "gemini-4-neon-261118", "strips colon gateway routing prefix cleanly");
  assert.equal(UX.cleanModelOptionSubId("provider/claude-sonnet-4-6"), "claude-sonnet-4-6", "strips provider slash prefix cleanly");
  assert.equal(UX.cleanModelOptionSubId("gateway:86:claude-opus-4-6:high"), "claude-opus-4-6:high", "preserves trailing effort suffix while stripping gateway prefix");
  assert.equal(ctx.CollieI18n.t("collie.head.ctxDescNormal", { pct: 60 }), "用到 60% 时自动整理记忆并开新会话，平时无需关注。", "concise context description avoids trailing orphan character");
}

console.log("OK: all 12 UX polish regression checks passed");
`

	out, err := runNodeTest(t, rootDir, script, rootDir)
	if err != nil {
		t.Fatalf("UX polish 1209 regression test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "OK: all 12 UX polish regression checks passed") {
		t.Fatalf("unexpected test output:\n%s", string(out))
	}
}
