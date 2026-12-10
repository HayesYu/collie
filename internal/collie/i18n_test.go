package collie

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lihuanyu0w0/collie/web"
)

func TestWebI18nEmbeddedAndDemoSynced(t *testing.T) {
	t.Parallel()
	embedded, err := fs.ReadFile(web.FS, "i18n.js")
	if err != nil {
		t.Fatalf("web/i18n.js must be embedded in web.FS: %v", err)
	}
	if len(embedded) < 1024 {
		t.Fatalf("embedded web/i18n.js unexpectedly small (%d bytes)", len(embedded))
	}
	rawWeb, err := os.ReadFile(filepath.Join("..", "..", "web", "i18n.js"))
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	if len(embedded) >= len(rawWeb) {
		t.Fatalf("served web.FS i18n.js (%d B) should be stripped smaller than raw web/i18n.js (%d B)", len(embedded), len(rawWeb))
	}
	demoCopy, err := os.ReadFile(filepath.Join("..", "..", "docs", "demo", "i18n.js"))
	if err != nil {
		t.Fatalf("docs/demo/i18n.js must exist (run scripts/demo.sh): %v", err)
	}
	if !bytes.Equal(rawWeb, demoCopy) {
		t.Fatalf("docs/demo/i18n.js is out of sync with web/i18n.js; run `sh scripts/demo.sh`")
	}
}

func TestWebBilingualI18nAndNamingContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const htmlSrc = fs.readFileSync("web/index.html", "utf8");
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const quotaSrc = fs.readFileSync("web/quota.js", "utf8");
const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");
const joinSrc = fs.readFileSync("docs/join/index.html", "utf8");
const demoJsSrc = fs.readFileSync("scripts/demo/demo.js", "utf8");
const demoHtmlSrc = fs.readFileSync("docs/demo/index.html", "utf8");

// ─── 1. Pre-paint anti-flicker & script order contracts ───
assert.ok(htmlSrc.includes('localStorage.getItem("collie.lang")'), "web/index.html <head> must initialize language before first paint");
assert.ok(htmlSrc.indexOf('<script src="/i18n.js"></script>') > 0 &&
  htmlSrc.indexOf('<script src="/i18n.js"></script>') < htmlSrc.indexOf('<script src="/quota.js"></script>') &&
  htmlSrc.indexOf('<script src="/quota.js"></script>') < htmlSrc.indexOf('<script src="/app.js"></script>'),
  "web/index.html must load i18n.js before quota.js and app.js");
assert.ok(demoHtmlSrc.includes('<script src="i18n.js"></script>') &&
  demoHtmlSrc.indexOf('<script src="i18n.js"></script>') < demoHtmlSrc.indexOf('<script src="demo.js"></script>'),
  "docs/demo/index.html must load i18n.js before demo.js and app.js");
assert.ok(joinSrc.includes('localStorage.getItem("collie.lang")'), "docs/join/index.html must honor collie.lang preference before paint");

// ─── 2. Load CollieI18n module & verify 100% dictionary completeness & parity ───
// signals controls the three auto-detection sources: navigator.language (navLang),
// the full navigator.languages list (languages, defaults to [navLang]) and the
// Intl resolved locale (intlLocale, defaults to navLang; intlPresent=false
// simulates a runtime without Intl).
function loadI18n({ navLang = "zh-CN", languages = null, savedPref = null, intlLocale = undefined, intlPresent = true } = {}) {
  const storage = new Map();
  if (savedPref !== null) storage.set("collie.lang", savedPref);
  const navLanguages = languages !== null ? languages : [navLang];
  const resolvedIntlLocale = intlLocale === undefined ? navLang : intlLocale;
  const attrs = new Map();
  const docEl = {
    lang: "",
    dataset: {},
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? null; },
  };
  const listeners = new Map();
  const nodes = {
    text: [],
    ph: [],
    title: [],
    aria: [],
    lead: [],
    notesBtn: null,
  };
  const doc = {
    documentElement: docEl,
    title: "Collie",
    querySelectorAll(sel) {
      if (sel === "[data-i18n]") return nodes.text;
      if (sel === "[data-i18n-placeholder]") return nodes.ph;
      if (sel === "[data-i18n-title]") return nodes.title;
      if (sel === "[data-i18n-aria]") return nodes.aria;
      if (sel === "[data-i18n-lead]") return nodes.lead;
      return [];
    },
    querySelector(sel) {
      if (sel === "#open-notes-btn > span:first-child") return nodes.notesBtn;
      return null;
    },
    getElementById() { return null; },
  };
  const win = {
    navigator: { language: navLang, languages: navLanguages },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    document: doc,
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    dispatchEvent() {},
    console, Math, Date, JSON, Set, Map, RegExp, Object, Array, String, Number, Boolean, Error,
  };
  if (intlPresent) {
    win.Intl = {
      DateTimeFormat: function () {
        return { resolvedOptions: () => ({ locale: resolvedIntlLocale }) };
      },
    };
  } else {
    win.Intl = undefined;
  }
  win.window = win;
  win.globalThis = win;
  vm.runInNewContext(i18nSrc, win, { filename: "web/i18n.js" });
  return { I: win.CollieI18n, docEl, storage, nodes, win, listeners };
}

const { I } = loadI18n({ navLang: "zh-CN" });
const zhKeys = Object.keys(I.D.zh).sort();
const enKeys = Object.keys(I.D.en).sort();
assert.deepEqual(zhKeys, enKeys, "D.zh and D.en must have identical key sets");
assert.ok(zhKeys.length >= 1000, "dictionary should cover the full UI surface (" + zhKeys.length + " keys)");

// Every key non-empty + 100% placeholder parity
for (const k of zhKeys) {
  assert.equal(typeof I.D.zh[k], "string", "zh key must be string: " + k);
  assert.equal(typeof I.D.en[k], "string", "en key must be string: " + k);
  assert.ok(I.D.zh[k].length > 0, "zh key must be non-empty: " + k);
  assert.ok(I.D.en[k].length > 0, "en key must be non-empty: " + k);
  const zp = [...I.D.zh[k].matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();
  const ep = [...I.D.en[k].matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();
  assert.deepEqual(zp, ep, "placeholder mismatch for key: " + k);
}

// Every referenced key in HTML / app.js / quota.js / demo.js exists in both dictionaries
const usedKeys = new Set();
for (const m of htmlSrc.matchAll(/data-i18n(?:-[a-z-]+)?="([^"]+)"/g)) usedKeys.add(m[1]);
for (const m of appSrc.matchAll(/\btx\(\s*["']([^"']+)["']/g)) {
  if (!m[1].endsWith(".")) usedKeys.add(m[1]);
}
for (const m of quotaSrc.matchAll(/\btr\(\s*["']([^"']+)["']/g)) usedKeys.add(m[1]);
for (const m of demoJsSrc.matchAll(/\bCollieI18n\.t\(\s*["']([^"']+)["']/g)) usedKeys.add(m[1]);
for (const k of usedKeys) {
  assert.ok(Object.prototype.hasOwnProperty.call(I.D.zh, k), "missing zh key: " + k);
  assert.ok(Object.prototype.hasOwnProperty.call(I.D.en, k), "missing en key: " + k);
}

// ─── 3. Auto system language detection & switching ───
for (const [nav, wantLang, wantHtmlLang] of [
  ["zh-CN", "zh", "zh-CN"],
  ["zh-TW", "zh", "zh-CN"],
  ["zh-HK", "zh", "zh-CN"],
  ["zh", "zh", "zh-CN"],
  ["en-US", "en", "en"],
  ["en-GB", "en", "en"],
  ["ja-JP", "en", "en"],
  ["fr-FR", "en", "en"],
  ["", "en", "en"],
]) {
  const r = loadI18n({ navLang: nav });
  assert.equal(r.I.getPref(), "auto");
  assert.equal(r.I.getLang(), wantLang, "auto detection failed for navigator.language=" + nav);
  assert.equal(r.docEl.lang, wantHtmlLang, "html lang failed for navigator.language=" + nav);
}

// ─── 3b. Multi-signal system detection regression: scan the full navigator.languages
// list and the Intl resolved locale, not just navigator.language's first item.
// Reproduces the Chinese-system / English-first-browser case (e.g. ["en-US","zh-CN"]). ───
// Explicit-argument contract stays deterministic: string uses the zh prefix rule;
// array is "zh" when ANY item matches.
assert.equal(I.detectSystemLang("en-US"), "en", "explicit string detectSystemLang(\"en-US\") stays en");
assert.equal(I.detectSystemLang("zh-CN"), "zh", "explicit string detectSystemLang(\"zh-CN\") stays zh");
assert.equal(I.detectSystemLang("zh-Hans-CN"), "zh", "explicit string zh-Hans-CN matches the zh prefix");
assert.equal(I.detectSystemLang(["en-US", "zh-CN"]), "zh", "explicit array [en-US, zh-CN] -> zh");
assert.equal(I.detectSystemLang(["en-US", "en-GB"]), "en", "explicit all-English array -> en");
assert.equal(I.detectSystemLang([]), "en", "explicit empty array -> en");

// Reported macOS scenario: navigator.language is English but the languages list
// carries zh-CN; the Intl locale is English too. The full list must win.
{
  const r = loadI18n({ navLang: "en-US", languages: ["en-US", "zh-CN"], intlLocale: "en-US" });
  assert.equal(r.I.getPref(), "auto");
  assert.equal(r.I.getLang(), "zh", '["en-US","zh-CN"] must resolve to zh via navigator.languages');
  assert.equal(r.docEl.lang, "zh-CN", "html lang must be zh-CN for the mixed-list case");
  assert.equal(r.I.detectSystemLang(), "zh", "auto detectSystemLang() reads the mocked full signal set");
}

// Only the Intl.DateTimeFormat resolved locale is Chinese (all navigator signals English).
{
  const r = loadI18n({ navLang: "en-US", languages: ["en-US"], intlLocale: "zh-Hans-CN" });
  assert.equal(r.I.getLang(), "zh", "Intl locale zh-Hans-CN alone must resolve to zh");
  assert.equal(r.docEl.lang, "zh-CN");
  assert.equal(r.I.detectSystemLang(), "zh");
}

// Pure English signals across navigator.language, languages and Intl -> en.
{
  const r = loadI18n({ navLang: "en-US", languages: ["en-US"], intlLocale: "en-US" });
  assert.equal(r.I.getLang(), "en", "pure English signals must resolve to en");
  assert.equal(r.docEl.lang, "en");
  assert.equal(r.I.detectSystemLang(), "en");
}

// A runtime without Intl must still detect via the navigator list and never throw.
{
  const r = loadI18n({ navLang: "en-US", languages: ["en-US", "zh-CN"], intlPresent: false });
  assert.equal(r.I.getLang(), "zh", "navigator.languages scan still catches zh when Intl is absent");
}

// Explicit user preference stored in localStorage is 100% authoritative over system signals.
{
  const r = loadI18n({
    navLang: "zh-CN",
    languages: ["zh-CN", "zh-Hans-CN"],
    intlLocale: "zh-Hans-CN",
    savedPref: JSON.stringify("en"),
  });
  assert.equal(r.I.getPref(), "en");
  assert.equal(r.I.getLang(), "en", 'saved preference "en" must override all-Chinese system signals');
  assert.equal(r.docEl.lang, "en");

  const r2 = loadI18n({
    navLang: "en-US",
    languages: ["en-US"],
    intlLocale: "en-US",
    savedPref: JSON.stringify("zh"),
  });
  assert.equal(r2.I.getPref(), "zh");
  assert.equal(r2.I.getLang(), "zh", 'saved preference "zh" must override an English system');
  assert.equal(r2.docEl.lang, "zh-CN");
}

// Explicit preference overrides navigator.language and updates DOM without reload
{
  const r = loadI18n({ navLang: "zh-CN" });
  const mkNode = (attrs) => {
    const a = { ...attrs };
    return {
      textContent: "",
      placeholder: "",
      title: "",
      getAttribute(k) { return Object.prototype.hasOwnProperty.call(a, k) ? a[k] : null; },
      setAttribute(k, v) { a[k] = String(v); this[k] = String(v); },
    };
  };
  const textEl = mkNode({ "data-i18n": "peer.title" });
  const phEl = mkNode({ "data-i18n-placeholder": "collie.composerPh" });
  const titleEl = mkNode({ "data-i18n-title": "side.pals" });
  const ariaEl = mkNode({ "data-i18n-aria": "side.pals" });
  const notesSpan = { textContent: "小本本" };
  r.nodes.text.push(textEl);
  r.nodes.ph.push(phEl);
  r.nodes.title.push(titleEl);
  r.nodes.aria.push(ariaEl);
  r.nodes.notesBtn = notesSpan;

  let changes = 0;
  r.I.onChange(() => changes++);
  r.I.setLang("en");
  assert.equal(r.I.getPref(), "en");
  assert.equal(r.I.getLang(), "en");
  assert.equal(JSON.parse(r.storage.get("collie.lang")), "en");
  assert.equal(r.docEl.lang, "en");
  assert.equal(textEl.textContent, "Collie's Pals");
  assert.equal(titleEl.title, "Pals");
  assert.equal(ariaEl["aria-label"], "Pals");
  assert.equal(notesSpan.textContent, "Notes");
  assert.equal(changes, 1);

  r.I.setLang("zh");
  assert.equal(r.I.getLang(), "zh");
  assert.equal(r.docEl.lang, "zh-CN");
  assert.equal(textEl.textContent, "Collie 的好狗友");
  assert.equal(titleEl.title, "狗友");
  assert.equal(notesSpan.textContent, "小本本");
  assert.equal(changes, 2);

  r.I.setLang("auto");
  assert.equal(r.I.getPref(), "auto");
  assert.equal(r.I.getLang(), "zh");
}

// ─── 4. Naming convergence regression ('Collie 的好狗友' / '狗友' ↔ 'Collie's Pals' / 'Pals') ───
assert.equal(I.D.zh["peer.title"], "Collie 的好狗友");
assert.equal(I.D.en["peer.title"], "Collie's Pals");
assert.equal(I.D.zh["side.pals"], "狗友");
assert.equal(I.D.en["side.pals"], "Pals");
assert.equal(I.D.zh["peer.tabAdd"], "添加狗友");
assert.equal(I.D.en["peer.tabAdd"], "Add a pal");
assert.equal(I.D.zh["peer.myCard"], "Collie 名片");
assert.equal(I.D.en["peer.myCard"], "Collie Card");
assert.equal(I.D.zh["peer.tabCard"], "Collie 名片");
assert.equal(I.D.en["peer.tabCard"], "Collie Card");
assert.equal(I.D.zh["peer.emptyViewCard"], "查看 Collie 名片");
assert.equal(I.D.en["peer.emptyViewCard"], "View Collie Card");
assert.equal(I.D.zh["peer.myCollie"], "我的 Collie");
assert.equal(I.D.en["peer.myCollie"], "My Collie");
assert.equal(I.D.zh["peer.cardHeroAria"], "Collie 名片");
assert.equal(I.D.en["peer.cardHeroAria"], "Collie Card");
assert.equal(I.D.zh["peer.qrPlateAria"], "Collie 名片二维码");
assert.equal(I.D.en["peer.qrPlateAria"], "Collie Card QR code");
assert.equal(I.D.zh["peer.qrImgAlt"], "Collie 名片二维码");
assert.equal(I.D.en["peer.qrImgAlt"], "Collie Card QR code");
assert.equal(I.D.zh["peer.nameInputPlaceholder"], "输入 Collie 昵称");
assert.equal(I.D.en["peer.nameInputPlaceholder"], "Enter Collie name");
assert.equal(I.D.zh["peer.parseErrSelf"], "不能添加自己的 Collie（Hub 标识与本机相同）");
assert.equal(I.D.en["peer.parseErrSelf"], "You can't add your own Collie (matching Hub ID)");
assert.equal(I.D.zh["peer.shareText"], "「{name}」邀请你成为好狗友，点击链接即可发起申请：\n{url}");
assert.equal(I.D.en["peer.shareText"], "\"{name}\" invites you to become pals — open the link to send a request:\n{url}");
assert.equal(I.D.zh["peer.imgNoQr"], "未在图片中识别到有效的 Collie 名片二维码，请确认图片清晰或直接粘贴分享链接。");
assert.equal(I.D.en["peer.imgNoQr"], "No valid Collie Card QR code found in that image — check clarity or paste the share link.");
assert.equal(I.D.zh["peer.advCode"], "邀请码");
assert.equal(I.D.en["peer.advCode"], "Invite code");
assert.equal(I.D.zh["peer.advSecret"], "名片密钥");
assert.equal(I.D.en["peer.advSecret"], "Card secret");

for (const [name, text] of [
  ["web/index.html", htmlSrc],
  ["web/app.js", appSrc],
  ["web/quota.js", quotaSrc],
  ["docs/join/index.html", joinSrc],
  ["scripts/demo/demo.js", demoJsSrc],
  ["docs/demo/index.html", demoHtmlSrc],
]) {
  const nonComment = text.split("\n").filter((l) => !/^\s*\/\//.test(l)).join("\n");
  assert.ok(!nonComment.includes("好友边牧"), name + " must not contain legacy wording '好友边牧'");
  assert.ok(!nonComment.includes("名片码"), name + " must unify '名片码' to '邀请码'");
  assert.ok(!nonComment.includes("我的名片"), name + " must unify '我的名片' to 'Collie 名片'");
  assert.ok(!nonComment.includes("Collie 狗友名片二维码"), name + " must tighten 'Collie 狗友名片二维码' to 'Collie 名片二维码'");
}
for (const k of zhKeys) {
  assert.ok(!I.D.zh[k].includes("好友边牧"), "D.zh[" + k + "] must not contain '好友边牧'");
  assert.ok(!I.D.zh[k].includes("好友"), "D.zh[" + k + "] should converge '好友' to '狗友'");
  assert.ok(!/Peer Collie/i.test(I.D.en[k]), "D.en[" + k + "] must not contain 'Peer Collie'");
  if (k.startsWith("peer.")) {
    assert.ok(!I.D.zh[k].includes("边牧"), "D.zh[" + k + "] should unify '边牧' to 'Collie'");
    assert.ok(!I.D.zh[k].includes("名片码"), "D.zh[" + k + "] should unify '名片码' to '邀请码'");
    assert.ok(!I.D.zh[k].includes("我的名片"), "D.zh[" + k + "] should unify '我的名片' to 'Collie 名片'");
    assert.ok(!/card code/i.test(I.D.en[k]), "D.en[" + k + "] should unify 'card code' to 'invite code'");
    assert.ok(!/\bmy card\b/i.test(I.D.en[k]), "D.en[" + k + "] should unify 'My card' to 'Collie Card'");
  }
}
assert.ok(!/Peer Collie/i.test(joinSrc), "docs/join/index.html must not contain 'Peer Collie'");
assert.ok(!joinSrc.includes("边牧名片"), "docs/join/index.html must unify '边牧名片' to 'Collie 名片'");
assert.ok(joinSrc.includes("还没养自己的边牧？"), "docs/join/index.html must preserve external slogan '养一只边牧'");

// Historical & unified 好狗友 backend event localization compatibility
assert.equal(I.localizeEventText("[好友边牧来信 · Alice] 帮忙查下构建", "zh"), "[狗友来信 · Alice] 帮忙查下构建");
assert.equal(I.localizeEventText("[好友边牧来信 · Alice] check build", "en"), "[Pal mail · Alice] check build");
assert.equal(I.localizeEventText("Alice（hub_1）发来好友边牧申请，点此审批", "zh"), "Alice（hub_1）发来狗友申请，点此审批");
assert.equal(I.localizeEventText("Alice（hub_1）发来好友边牧申请，点此审批", "en"), "Alice (hub_1) sent a pal request — click to review");
assert.equal(I.localizeEventText("Alice（http://192.168.1.2:7788）发来好狗友申请，点此审批", "zh"), "Alice（http://192.168.1.2:7788）发来好狗友申请，点此审批");
assert.equal(I.localizeEventText("Alice（http://192.168.1.2:7788）发来好狗友申请，点此审批", "en"), "Alice (http://192.168.1.2:7788) sent a pal request — click to review");
// v0.3.24 address-free peer-request copy (no embedded remote address; no stray space).
assert.equal(I.localizeEventText("Bob的边牧发来好狗友申请，点此审批", "zh"), "Bob的边牧发来好狗友申请，点此审批");
assert.equal(I.localizeEventText("Bob的边牧发来好狗友申请，点此审批", "en"), "Bob的边牧 sent a pal request — click to review");
assert.equal(I.localizeEventText("Bob 的 Collie发来好狗友申请，点此审批", "zh"), "Bob 的 Collie发来好狗友申请，点此审批");
assert.equal(I.localizeEventText("Bob 的 Collie发来好狗友申请，点此审批", "en"), "Bob 的 Collie sent a pal request — click to review");
assert.equal(I.localizeEventText("林晓的 Collie发来好狗友申请，点此审批", "zh"), "林晓的 Collie发来好狗友申请，点此审批");
assert.equal(I.localizeEventText("林晓的 Collie发来好狗友申请，点此审批", "en"), "林晓的 Collie sent a pal request — click to review");
assert.equal(I.localizeEventText("NewPal 发来好狗友申请，点此审批", "en"), "NewPal sent a pal request — click to review");
assert.equal(I.localizeEventText("已通过 Alice 的好狗友申请，双方已直连", "en"), "Approved pal request from Alice — now connected");
assert.equal(I.localizeEventText("Alice 已通过你的好狗友申请，现在可以双向协作了", "en"), "Alice approved your pal request — ready to collaborate");
assert.equal(I.localizeEventText("Alice 已解除好狗友连接", "en"), "Alice disconnected as a pal");
assert.equal(I.localizeEventText("Alice 拒绝了你的好狗友申请", "en"), "Alice declined your pal request");
assert.equal(I.localizeEventText("好狗友 Alice 触发频率限制，过去 1 分钟已折叠 3 条来信", "en"), "Pal Alice hit rate limit — folded 3 messages in the past minute");
// v2 mode labels & full peer inbound/outbound/ack event localization (zh/en)
assert.equal(I.D.zh["peer.mode.notify.label"], "只留便签，不唤醒 Collie");
assert.equal(I.D.en["peer.mode.notify.label"], "Save as note only");
assert.equal(I.D.zh["peer.mode.advise.label"], "只读协查与知会");
assert.equal(I.D.en["peer.mode.advise.label"], "Read-only research & notes");
assert.equal(I.D.zh["peer.mode.propose.label"], "协查并可提议执行");
assert.equal(I.D.en["peer.mode.propose.label"], "Research & propose actions");
// Legacy persisted peer events (with (#slug) and · Nms) strip slug/ms smoothly in BOTH zh and en.
assert.equal(I.localizeEventText("Alice发来协查（#orders）：check rows", "zh"), "Alice 发来协查：check rows");
assert.equal(I.localizeEventText("Alice发来协查（#orders）：check rows", "en"), "Alice sent an ask: check rows");
assert.equal(I.localizeEventText("Alice发来协助（#orders）：rerun job", "zh"), "Alice 发来协助：rerun job");
assert.equal(I.localizeEventText("Alice发来协助（#orders）：rerun job", "en"), "Alice sent an assist request: rerun job");
assert.equal(I.localizeEventText("Alice发来交接（#orders）：legacy handoff", "zh"), "Alice 发来交接：legacy handoff");
assert.equal(I.localizeEventText("Alice发来交接（#orders）：legacy handoff", "en"), "Alice sent an assist request: legacy handoff");
assert.equal(I.localizeEventText("Alice发来知会（#api）：switch field", "zh"), "Alice 发来知会：switch field");
assert.equal(I.localizeEventText("Alice发来知会（#api）：switch field", "en"), "Alice sent an FYI: switch field");
assert.equal(I.localizeEventText("Alice发来知会（#api · 仅留便签）：switch field", "zh"), "Alice 发来知会（仅留便签）：switch field");
assert.equal(I.localizeEventText("Alice发来知会（#api · 仅留便签）：switch field", "en"), "Alice sent an FYI (note only): switch field");
assert.equal(I.localizeEventText("Alice发来回信（#orders）：done", "zh"), "Alice 发来回信：done");
assert.equal(I.localizeEventText("Alice发来回信（#orders）：done", "en"), "Alice sent a reply: done");
assert.equal(I.localizeEventText("Alice回执（#api）：已收到", "zh"), "Alice 回执：已收到");
assert.equal(I.localizeEventText("Alice回执（#api）：已收到", "en"), "Alice sent an ack: Received");
assert.equal(I.localizeEventText("林晓的 Collie回执（#audit-run）：收到只读进展", "zh"), "林晓的 Collie 回执：收到只读进展");
assert.equal(I.localizeEventText("林晓的 Collie回执（#audit-run）：收到只读进展", "en"), "林晓的 Collie sent an ack: 收到只读进展");
assert.equal(I.localizeEventText("Bob的边牧发来协助（#orders-gap）：补跑昨日分区", "zh"), "Bob的边牧发来协助：补跑昨日分区");
assert.equal(I.localizeEventText("Bob的边牧回执（#api）：已收到", "zh"), "Bob的边牧回执：已收到");
assert.equal(I.localizeEventText("已发协查给Bob（#orders · 18ms）：check rows", "zh"), "已发协查给 Bob：check rows");
assert.equal(I.localizeEventText("已发协查给Bob（#orders · 18ms）：check rows", "en"), "Sent ask to Bob: check rows");
assert.equal(I.localizeEventText("已发协助给Bob（#orders · 22ms）：rerun job", "zh"), "已发协助给 Bob：rerun job");
assert.equal(I.localizeEventText("已发协助给Bob（#orders · 22ms）：rerun job", "en"), "Sent assist to Bob: rerun job");
assert.equal(I.localizeEventText("已发知会给Bob（#api · 9ms）：switch field", "zh"), "已发知会给 Bob：switch field");
assert.equal(I.localizeEventText("已发知会给Bob（#api · 9ms）：switch field", "en"), "Sent FYI to Bob: switch field");
assert.equal(I.localizeEventText("已发知会给林晓的 Collie（#api-schema · 9ms）：更新字段", "zh"), "已发知会给林晓的 Collie：更新字段");
assert.equal(I.localizeEventText("已发知会给林晓的 Collie（#api-schema · 9ms）：更新字段", "en"), "Sent FYI to 林晓的 Collie: 更新字段");
assert.equal(I.localizeEventText("已回信给Bob（#orders · 14ms）：done", "zh"), "已回信给 Bob：done");
assert.equal(I.localizeEventText("已回信给Bob（#orders · 14ms）：done", "en"), "Replied to Bob: done");
assert.equal(I.localizeEventText("已发回执给Bob（#api · 6ms）：已收到", "zh"), "已发回执给 Bob：已收到");
assert.equal(I.localizeEventText("已发回执给Bob（#api · 6ms）：已收到", "en"), "Sent ack to Bob: Received");
assert.equal(I.localizeEventText("已发给Bob（#orders · 15ms）：legacy", "zh"), "已发给 Bob：legacy");
assert.equal(I.localizeEventText("已发给Bob（#orders · 15ms）：legacy", "en"), "Sent to Bob: legacy");
assert.equal(I.localizeEventText("已发回给Bob（#orders · 15ms）：legacy reply", "zh"), "已发回给 Bob：legacy reply");
assert.equal(I.localizeEventText("已发回给Bob（#orders · 15ms）：legacy reply", "en"), "Replied to Bob: legacy reply");
assert.equal(I.localizeEventText("已发知会给Bob（#api）：switch field", "zh"), "已发知会给 Bob：switch field");
assert.equal(I.localizeEventText("已发知会给Bob（#api）：switch field", "en"), "Sent FYI to Bob: switch field");
assert.equal(I.localizeEventText("已发知会给林晓的 Collie（#api · 已暂存，待上线送达）：更新字段", "zh"), "已发知会给林晓的 Collie（已暂存，待上线送达）：更新字段");
assert.equal(I.localizeEventText("已发知会给林晓的 Collie（#api · 已暂存，待上线送达）：更新字段", "en"), "Sent FYI to 林晓的 Collie (queued until online): 更新字段");
assert.equal(I.localizeEventText("已发回执给Alice（#api · 已暂存，待上线送达）：已收到", "en"), "Sent ack to Alice (queued until online): Received");

// Current clean peer events (slug-free & ms-free) stay natural and idempotent in zh and en.
assert.equal(I.localizeEventText("林晓的 Collie 发来知会：更新字段", "zh"), "林晓的 Collie 发来知会：更新字段");
assert.equal(I.localizeEventText("林晓的 Collie 发来知会：更新字段", "en"), "林晓的 Collie sent an FYI: 更新字段");
assert.equal(I.localizeEventText("林晓的 Collie 发来知会（仅留便签）：更新字段", "zh"), "林晓的 Collie 发来知会（仅留便签）：更新字段");
assert.equal(I.localizeEventText("林晓的 Collie 发来知会（仅留便签）：更新字段", "en"), "林晓的 Collie sent an FYI (note only): 更新字段");
assert.equal(I.localizeEventText("林晓的 Collie 回执：收到只读进展", "zh"), "林晓的 Collie 回执：收到只读进展");
assert.equal(I.localizeEventText("林晓的 Collie 回执：收到只读进展", "en"), "林晓的 Collie sent an ack: 收到只读进展");
assert.equal(I.localizeEventText("Alice 回执：已收到", "zh"), "Alice 回执：已收到");
assert.equal(I.localizeEventText("Alice 回执：已收到", "en"), "Alice sent an ack: Received");
assert.equal(I.localizeEventText("已发知会给林晓的 Collie：更新字段", "zh"), "已发知会给林晓的 Collie：更新字段");
assert.equal(I.localizeEventText("已发知会给林晓的 Collie：更新字段", "en"), "Sent FYI to 林晓的 Collie: 更新字段");
assert.equal(I.localizeEventText("已发知会给林晓的 Collie（已暂存，待上线送达）：更新字段", "zh"), "已发知会给林晓的 Collie（已暂存，待上线送达）：更新字段");
assert.equal(I.localizeEventText("已发知会给林晓的 Collie（已暂存，待上线送达）：更新字段", "en"), "Sent FYI to 林晓的 Collie (queued until online): 更新字段");
assert.equal(I.localizeEventText("已发协查给 Bob 的 Collie：check rows", "zh"), "已发协查给 Bob 的 Collie：check rows");
assert.equal(I.localizeEventText("已发协查给 Bob 的 Collie：check rows", "en"), "Sent ask to Bob 的 Collie: check rows");
assert.equal(I.localizeEventText("已发回执给 Alice：已收到", "en"), "Sent ack to Alice: Received");
// Subject text containing (#42), colons, or ms must never be stripped.
assert.equal(I.localizeEventText("已发知会给 Alice（#api-fix · 18ms）：修复 PR（#42）：耗时 18ms", "zh"), "已发知会给 Alice：修复 PR（#42）：耗时 18ms");
assert.equal(I.localizeEventText("已发知会给 Alice（#api-fix · 18ms）：修复 PR（#42）：耗时 18ms", "en"), "Sent FYI to Alice: 修复 PR（#42）：耗时 18ms");
assert.equal(I.localizeEventText("已发协查给小王（北京）（#orders · 12ms）：核对报表", "zh"), "已发协查给小王（北京）：核对报表");
assert.equal(I.localizeEventText("已发协查给小王（北京）（#orders · 12ms）：核对报表", "en"), "Sent ask to 小王（北京）: 核对报表");

// ─── 5. Live zero-reload switching in web/app.js + web/quota.js together ───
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
  const listeners = new Map(), attrs = new Map(), styles = new Map();
  const el = {
    id, tagName: "DIV", value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
    className: "", title: "", dataset: {}, classList: makeClassList(), children: [],
    selectedOptions: [], options: [], scrollTop: 0, scrollHeight: 600, clientHeight: 600,
    scrollWidth: 400, clientWidth: 400, offsetWidth: 160, offsetHeight: 32, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {},
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener() {},
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath: () => [el], ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; if (sel.startsWith("#")) return getEl(sel); const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === "title") el.title = String(v); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; }, contains() { return false; },
    append() {}, appendChild(c) { el.children.push(c); return c; }, remove() {}, after() {},
    focus() {}, click() {}, scrollIntoView() {}, showModal() { el.open = true; }, close() { el.open = false; },
    getBoundingClientRect() { return { top: 0, bottom: 32, left: 0, right: 160, width: 160, height: 32 }; },
  };
  for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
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

const storage = new Map();
const docEl = makeEl("html");
const doc = {
  documentElement: docEl,
  body: makeEl("body"),
  title: "Collie",
  activeElement: null,
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => makeEl(tag),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener() {}, removeEventListener() {},
};
const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean, Proxy,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/prefs", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/prefs", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { language: "zh-CN", languages: ["zh-CN"], platform: "MacIntel", userAgent: "Mozilla/5.0 (Macintosh)", maxTouchPoints: 0, clipboard: { writeText: async () => {}, readText: async () => "" } },
  isSecureContext: true, innerWidth: 1440, innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: { closedBy: "any" } },
  HTMLElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "i18n-test-uuid" },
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
  fetch: async (url) => {
    const u = String(url);
    const okJson = (obj) => ({ ok: true, status: 200, text: async () => JSON.stringify(obj), json: async () => obj });
    if (u === "/api/super/peers") return okJson({ hub_id: "hub_1", hub_name: "Demo Collie", enabled: true, addrs: ["http://127.0.0.1:7788"], peers: [], blocklist: [] });
    if (u === "/api/super/peers/invite") return okJson({ invite_code: "collie-peer://v2/e30", join_url: "https://lihuanyu0w0.github.io/collie/join/#2.e30", hub_id: "hub_1", hub_name: "Demo Collie", permanent: true });
    return okJson({ ok: true });
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
vm.runInNewContext(quotaSrc, ctx, { filename: "web/quota.js" });
const marker = "  boot();\n})();";
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__i18nTest = { renderPrefs, openPeerModal, openCliGuideModal, renderRouterPendingBars, syncNavPendingBadge, locEv, isHiddenSuperEntry, setSup: (s) => { sup = normSup(s); }, setAgents: (a) => { state.agents = a; }, setView: (v) => { view = v; } };\n})();"
);
let badgeCalls = [];
ctx.navigator.setAppBadge = async (n) => { badgeCalls.push(["set", n]); };
ctx.navigator.clearAppBadge = async () => { badgeCalls.push(["clear"]); };
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__i18nTest;

(async () => {
  // P0-2 copy & guardrail contracts
  assert.ok(!I.D.zh["dev.pairMachineIntro"].includes("Go 1.25+") && !I.D.zh["dev.pairMachineIntro"].includes("源码编译"), "zh dev.pairMachineIntro must not reference outdated Go source build");
  assert.ok(!I.D.en["dev.pairMachineIntro"].includes("Go 1.25+") && !I.D.en["dev.pairMachineIntro"].includes("builds Collie"), "en dev.pairMachineIntro must not reference outdated Go source build");
  assert.ok(I.D.zh["int.advScriptPrompt"].includes("<COLLIE_HOOK_KEY>") && I.D.en["int.advScriptPrompt"].includes("<COLLIE_HOOK_KEY>"), "webhook AI prompt must use placeholder hook key");
  assert.ok(I.D.zh["int.cliGuidePrompt"].includes("~/.collie/providers/") && I.D.en["int.cliGuidePrompt"].includes("~/.collie/providers/"), "CLI guide AI prompt must reference ~/.collie/providers/");

  T.setView("prefs");
  T.renderPrefs();
  assert.ok(getEl("#prefs-body").innerHTML.includes("语言") && getEl("#prefs-body").innerHTML.includes("跟随系统"), "prefs renders Chinese language control");
  assert.ok(getEl("#prefs-body").innerHTML.includes('lang="zh-CN"') && getEl("#prefs-body").innerHTML.includes('lang="en"'), "WCAG 3.1.2 lang spans present on language options");

  T.setSup({ router: { alive: true, pending: false }, peers_summary: { total: 1, active: 0, pending_incoming: 2, enabled: true } });
  T.renderRouterPendingBars();
  assert.ok(getEl("#peer-req-bar").innerHTML.includes("收到 2 条狗友申请"), "zh peer request bar uses converged wording");

  await T.openPeerModal("auto", { refresh: true });
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(getEl("#int-modal-title").textContent, "Collie 的好狗友");

  // Switch live to English — zero reload, all open views + modal repaint immediately
  ctx.CollieI18n.setLang("en");
  assert.equal(docEl.lang, "en");
  assert.equal(JSON.parse(storage.get("collie.lang")), "en");
  assert.ok(getEl("#prefs-body").innerHTML.includes("Language") && getEl("#prefs-body").innerHTML.includes("Auto"), "prefs repaints immediately in English");
  assert.ok(getEl("#peer-req-bar").innerHTML.includes("2 pal request(s) waiting"), "peer request bar repaints immediately in English");
  assert.equal(getEl("#int-modal-title").textContent, "Collie's Pals", "open peer modal repaints immediately in English");

  // Switch back to Chinese live
  ctx.CollieI18n.setLang("zh");
  assert.equal(docEl.lang, "zh-CN");
  assert.ok(getEl("#prefs-body").innerHTML.includes("语言"), "prefs repaints immediately back to Chinese");
  assert.equal(getEl("#int-modal-title").textContent, "Collie 的好狗友", "open peer modal repaints immediately back to Chinese");

  // P0-2 CLI guide modal live language switch
  T.openCliGuideModal();
  assert.equal(getEl("#int-modal-title").textContent, "自定义代码托管 CLI");
  assert.ok(getEl("#int-modal-foot").innerHTML.includes("复制给 AI 自动生成并自测"));
  ctx.CollieI18n.setLang("en");
  assert.equal(getEl("#int-modal-title").textContent, "Custom Git CLI");
  assert.ok(getEl("#int-modal-foot").innerHTML.includes("Copy prompt for AI setup"));
  ctx.CollieI18n.setLang("zh");

  // P0-4 document.title includes activePending + blocked & progressive app badge
  T.setView("collie");
  T.setSup({ router: { alive: true }, pending: [{ id: "e1", summary: "Approve PR?" }, { id: "e2", summary: "Deploy?" }] });
  T.setAgents([{ id: "a1", status: "blocked" }]);
  T.syncNavPendingBadge();
  assert.equal(ctx.document.title, "(3) Collie", "document.title must include activePending + blocked count");
  assert.deepEqual(badgeCalls[badgeCalls.length - 1], ["set", 3], "navigator.setAppBadge must sync with needYou count");
  T.setSup({ router: { alive: true }, pending: [] });
  T.setAgents([]);
  T.syncNavPendingBadge();
  assert.equal(ctx.document.title, "Collie", "document.title resets when pending and blocked clear");
  assert.deepEqual(badgeCalls[badgeCalls.length - 1], ["clear"], "navigator.clearAppBadge called when needYou returns to 0");

  // Peer gray-bar visibility & live zh/en rendering via web/app.js locEv (legacy + new)
  const samplePeerEvents = [
    { id: "e1", role: "event", ref: "peer:lin:audit-run", tone: "info", text: "林晓的 Collie发来协查（#audit-run）：核对全量进度" },
    { id: "e2", role: "event", ref: "peer:lin:audit-run", tone: "info", text: "林晓的 Collie回执（#audit-run）：收到只读进展" },
    { id: "e3", role: "event", ref: "peer:lin:audit-run", tone: "done", text: "已发知会给林晓的 Collie（#audit-run · 18ms）：同步更新" },
    { id: "e4", role: "event", ref: "peer:lin:audit-run", tone: "done", text: "已发回执给林晓的 Collie：已收到" },
  ];
  for (const ev of samplePeerEvents) {
    assert.equal(T.isHiddenSuperEntry(ev), false, "peer event gray bar must never be hidden: " + ev.text);
  }
  ctx.CollieI18n.setLang("zh");
  assert.equal(T.locEv(samplePeerEvents[0].text), "林晓的 Collie 发来协查：核对全量进度");
  assert.equal(T.locEv(samplePeerEvents[1].text), "林晓的 Collie 回执：收到只读进展");
  assert.equal(T.locEv(samplePeerEvents[2].text), "已发知会给林晓的 Collie：同步更新");
  assert.equal(T.locEv(samplePeerEvents[3].text), "已发回执给林晓的 Collie：已收到");
  ctx.CollieI18n.setLang("en");
  assert.equal(T.locEv(samplePeerEvents[0].text), "林晓的 Collie sent an ask: 核对全量进度");
  assert.equal(T.locEv(samplePeerEvents[1].text), "林晓的 Collie sent an ack: 收到只读进展");
  assert.equal(T.locEv(samplePeerEvents[2].text), "Sent FYI to 林晓的 Collie: 同步更新");
  assert.equal(T.locEv(samplePeerEvents[3].text), "Sent ack to 林晓的 Collie: Received");
  ctx.CollieI18n.setLang("zh");
  assert.ok(demoAppSrc.includes("发来(?:协查|协助|交接|知会|回信|回执))（#"), "docs/demo/app.js must stay synced with peer-note header cleanup");

  console.log("OK: bilingual i18n, completeness (" + zhKeys.length + " keys), and naming convergence contracts passed");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	if out, err := runNodeTest(t, filepath.Join("..", ".."), script); err != nil {
		t.Fatalf("bilingual i18n contracts failed: %v\n%s", err, string(out))
	}
}

func TestAIDistributionAndSecurityDocs(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(raw)
	}

	llms := read("docs/llms.txt")
	if regexp.MustCompile(`\bv0\.\d+\.\d+\b`).MatchString(llms) {
		t.Fatalf("docs/llms.txt must not hardcode a release version")
	}
	for _, want := range []string{
		"https://github.com/lihuanyu0w0/collie",
		"https://lihuanyu0w0.github.io/collie/install.sh",
		"checksums.txt",
		"WSL2",
		"`claude`", "`codex`", "`agy`", "`cursor`", "`doubao`", "`pi`", "`omp`",
	} {
		if !strings.Contains(llms, want) {
			t.Errorf("docs/llms.txt missing %q", want)
		}
	}

	sec := read("SECURITY.md")
	if regexp.MustCompile(`\bv0\.\d+\.\d+\b`).MatchString(sec) {
		t.Fatalf("SECURITY.md must not hardcode a release version")
	}
	for _, want := range []string{
		"https://github.com/lihuanyu0w0/collie",
		"https://lihuanyu0w0.github.io/collie/install.sh",
		"checksums.txt",
		".exe",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("SECURITY.md missing %q", want)
		}
	}

	indexHTML := read("docs/index.html")
	for _, want := range []string{
		`href="llms.txt"`,
		`id="tab-ai"`,
		`id="panel-ai"`,
		`SECURITY.md`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("docs/index.html missing %q", want)
		}
	}

	for _, rel := range []string{"README.md", "README.zh-CN.md"} {
		body := read(rel)
		if !strings.Contains(body, "<!-- AI Agent Install Protocol") {
			t.Errorf("%s missing AI Agent Install Protocol comment", rel)
		}
		if !strings.Contains(body, "SECURITY.md") || !strings.Contains(body, "docs/llms.txt") {
			t.Errorf("%s missing SECURITY.md or docs/llms.txt link", rel)
		}
	}
}
