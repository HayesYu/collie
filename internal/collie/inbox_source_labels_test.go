package collie

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestInboxTriggersIncludePeerNames(t *testing.T) {
	t.Parallel()
	hub := newTestPeerHub(t, "Alice")

	// 1. With zero peers, /api/super/triggers omits peer_names cleanly.
	resp, raw := hub.doOwner(http.MethodGet, "/api/super/triggers", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/super/triggers status=%d body=%s", resp.StatusCode, raw)
	}
	var initial map[string]any
	if err := json.Unmarshal(raw, &initial); err != nil {
		t.Fatalf("unmarshal initial response: %v", err)
	}
	if _, exists := initial["peer_names"]; exists {
		t.Fatalf("expected peer_names omitted when no peers exist, got %v", initial["peer_names"])
	}
	etag1 := resp.Header.Get("ETag")

	// 2. After adding paired peers, /api/super/triggers includes peer_names map (id -> display name).
	now := time.Now().Unix()
	if err := hub.sup.peers.savePeer(&Peer{
		ID:          "bob-hub",
		HubID:       "hub_bob_01",
		Name:        "Bob",
		Addrs:       []string{"http://127.0.0.1:7799"},
		Mode:        "advise",
		Status:      "active",
		ProtocolVer: 2,
		CreatedAt:   now,
		UpdatedAt:   now,
	}); err != nil {
		t.Fatalf("savePeer bob: %v", err)
	}
	if err := hub.sup.peers.savePeer(&Peer{
		ID:          "carol-2",
		HubID:       "hub_carol_02",
		Name:        "Carol's Collie",
		Addrs:       []string{"http://127.0.0.1:7800"},
		Mode:        "advise",
		Status:      "active",
		ProtocolVer: 2,
		CreatedAt:   now,
		UpdatedAt:   now,
	}); err != nil {
		t.Fatalf("savePeer carol: %v", err)
	}

	resp2, raw2 := hub.doOwner(http.MethodGet, "/api/super/triggers", nil)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/super/triggers with peers status=%d body=%s", resp2.StatusCode, raw2)
	}
	var withPeers struct {
		PeerNames map[string]string `json:"peer_names"`
	}
	if err := json.Unmarshal(raw2, &withPeers); err != nil {
		t.Fatalf("unmarshal withPeers: %v", err)
	}
	if withPeers.PeerNames["bob-hub"] != "Bob" || withPeers.PeerNames["carol-2"] != "Carol's Collie" {
		t.Fatalf("peer_names mismatch: %+v", withPeers.PeerNames)
	}
	etag2 := resp2.Header.Get("ETag")
	if etag2 == "" || etag2 == etag1 {
		t.Fatalf("expected ETag to change when peer_names added: etag1=%q etag2=%q", etag1, etag2)
	}

	// 3. Renaming a peer updates both peer_names and ETag so the Events tab refreshes automatically.
	if err := hub.sup.peers.savePeer(&Peer{
		ID:          "bob-hub",
		HubID:       "hub_bob_01",
		Name:        "Bob Studio",
		Addrs:       []string{"http://127.0.0.1:7799"},
		Mode:        "advise",
		Status:      "active",
		ProtocolVer: 2,
		CreatedAt:   now,
		UpdatedAt:   now,
	}); err != nil {
		t.Fatalf("rename peer bob: %v", err)
	}
	resp3, raw3 := hub.doOwner(http.MethodGet, "/api/super/triggers", nil)
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/super/triggers after rename status=%d body=%s", resp3.StatusCode, raw3)
	}
	var renamed struct {
		PeerNames map[string]string `json:"peer_names"`
	}
	if err := json.Unmarshal(raw3, &renamed); err != nil {
		t.Fatalf("unmarshal renamed: %v", err)
	}
	if renamed.PeerNames["bob-hub"] != "Bob Studio" {
		t.Fatalf("renamed peer_names mismatch: %+v", renamed.PeerNames)
	}
	if resp3.Header.Get("ETag") == etag2 {
		t.Fatalf("expected ETag to change after peer rename")
	}
}

func TestInboxSourceLabelsJS(t *testing.T) {
	t.Parallel()
	requireNode(t)
	root := filepath.Join("..", "..")
	jsTest := `
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const assert = require("node:assert/strict");

const root = process.argv[1];
const i18nSrc = fs.readFileSync(path.join(root, "web", "i18n.js"), "utf8");
const appSrc = require(path.resolve(root, "scripts/web-bundle.cjs")).readWebAppJS(root);
const demoI18nSrc = fs.readFileSync(path.join(root, "docs", "demo", "i18n.js"), "utf8");
const demoAppSrc = fs.readFileSync(path.join(root, "docs", "demo", "app.js"), "utf8");

// ─── 1. Sync & static contracts across web/ and docs/demo/ ───
assert.equal(i18nSrc, demoI18nSrc, "docs/demo/i18n.js must stay byte-identical to web/i18n.js");
for (const [label, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  assert.ok(src.includes("function formatThreadSourceLabel("), label + " must define formatThreadSourceLabel");
  assert.ok(src.includes("function formatThreadSourceInfo("), label + " must define formatThreadSourceInfo");
  assert.ok(src.includes("function formatEventSourceLabel("), label + " must define formatEventSourceLabel");
  assert.ok(src.includes("function ensureInboxPeersLoaded("), label + " must ensure peers are loaded for inbox");
}

// ─── 2. Runtime VM harness with real web/i18n.js + web/app.js ───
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

function makeEl(id = "", tag = "DIV") {
  const listeners = new Map();
  const attrs = new Map();
  const styles = new Map();
  const el = {
    id,
    tagName: tag,
    value: "",
    textContent: "",
    innerHTML: "",
    hidden: false,
    disabled: false,
    checked: false,
    open: false,
    tabIndex: 0,
    className: "",
    title: "",
    dataset: {},
    classList: makeClassList(),
    children: [],
    options: [],
    selectedOptions: [],
    scrollTop: 0,
    scrollHeight: 200,
    clientHeight: 500,
    clientWidth: 600,
    offsetWidth: 200,
    offsetHeight: 32,
    offsetParent: {},
    isConnected: true,
    _qs: {},
    _qsa: {},
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    addEventListener(type, fn) { (listeners.get(type) || (listeners.set(type, []), listeners.get(type))).push(fn); },
    removeEventListener() {},
    dispatchEvent() {},
    querySelector(sel) {
      if (Object.prototype.hasOwnProperty.call(el._qs, sel)) return el._qs[sel];
      const child = makeEl(id + ":" + sel);
      el._qs[sel] = child;
      return child;
    },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === "title") el.title = String(v); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; },
    contains(n) { return n === el; },
    append(...nodes) { el.children.push(...nodes); },
    appendChild(n) { el.children.push(n); return n; },
    remove() {},
    after() {},
    focus() {},
    click() {},
    scrollIntoView() {},
    getBoundingClientRect() { return { top: 40, bottom: 72, left: 20, right: 220, width: 200, height: 32 }; },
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
for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"]]) {
  const f = getEl(formSel);
  f._qs["textarea"] = getEl(inputSel);
  f._qs[".send"] = makeEl(formSel + " .send");
  f._qs[".files"] = makeEl(formSel + " .files");
  f._qs[".attach"] = makeEl(formSel + " .attach");
  f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
}
getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");
getEl("#thread-drawer").hidden = true;
getEl("#thread-scrim").hidden = true;
getEl("#file-view").hidden = true;

const storage = new Map();
const docEl = makeEl("html", "HTML");
const bodyEl = makeEl("body", "BODY");
const doc = {
  documentElement: docEl,
  body: bodyEl,
  title: "Collie",
  activeElement: null,
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => makeEl(tag, tag.toUpperCase()),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener() {},
  removeEventListener() {},
};

let mockTriggersResp = { triggers: [], threads: [] };
let mockPeersResp = { enabled: true, peers: [] };
const fetchCalls = [];

const ctx = {
  console, URL, URLSearchParams, JSON, Math, Date, Map, Set, RegExp, Promise, Array, Object, Number, String, Boolean, Error, Proxy,
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  setTimeout: () => 0,
  clearTimeout() {},
  setInterval: () => 0,
  clearInterval() {},
  queueMicrotask,
  performance: { now: () => 1000 },
  document: doc,
  EventSource: class { addEventListener() {} close() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} unobserve() {} },
  HTMLElement: function() {},
  HTMLDialogElement: { prototype: {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  crypto: { randomUUID: () => "inbox-src-test-uuid" },
  isSecureContext: true,
  innerWidth: 1440,
  innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  focus() {},
  dispatchEvent() {},
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  navigator: { language: "zh-CN", languages: ["zh-CN"], userAgent: "NodeTest", platform: "Linux", clipboard: { writeText: async () => {} } },
  location: { origin: "http://127.0.0.1:7788", hostname: "127.0.0.1", hash: "#/auto", search: "", pathname: "/" },
  history: { state: {}, pushState() {}, replaceState() {}, back() {} },
  localStorage: {
    getItem: (k) => (storage.has(k) ? storage.get(k) : null),
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k),
  },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  getSelection: () => ({ toString: () => "" }),
  addEventListener() {},
  removeEventListener() {},
  requestAnimationFrame: (fn) => { fn(); return 1; },
  cancelAnimationFrame() {},
  fetch: async (url) => {
    const u = String(url);
    fetchCalls.push(u);
    const okJson = (obj) => ({
      ok: true,
      status: 200,
      headers: { get: () => "application/json" },
      text: async () => JSON.stringify(obj),
      json: async () => obj,
    });
    if (u === "/api/super/triggers") return okJson(mockTriggersResp);
    if (u === "/api/super/peers") return okJson(mockPeersResp);
    return okJson({ ok: true });
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const marker = "  boot();\n})();";
assert.ok(appSrc.includes(marker), "expected boot() tail in web/app.js");
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__test = { formatThreadSourceLabel, formatThreadSourceInfo, formatEventSourceLabel, buildInboxThreadFormatCtx, inboxHTML, inboxRowHTML, selectInboxThread, loadAuto, syncPick, openPick, closePick, pickPop, autoCache, setView: (v) => { view = v; }, setAutoTab: (t) => { autoTab = t; }, setInboxThread: (t) => { inboxThread = t; }, getInboxThread: () => inboxThread, setPeersPayload: (p) => { peersPayload = p; }, setInboxPeerNames: (m) => { inboxPeerNames = m || {}; }, setIntPayload: (p) => { intPayload = p; }, getBody: () => $(\"#auto-body\") };\n})();"
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__test;

(async () => {
  const now = new Date().toISOString();

  // ─── 3. Core formatThreadSourceLabel unit matrix (zh & en) ───
  // 3a) chat:main
  assert.equal(T.formatThreadSourceLabel("chat:main"), "主会话");
  assert.equal(T.formatThreadSourceLabel(""), "主会话");

  // 3b) peer:<id>:<topic> & peer:<id> WITHOUT peers cache or triggers -> fallback 好狗友 / Pal
  T.setPeersPayload(null);
  T.setInboxPeerNames({});
  assert.equal(T.formatThreadSourceLabel("peer:alice-hub:release-audit"), "好狗友");
  assert.equal(T.formatThreadSourceLabel("peer:alice-hub"), "好狗友");
  assert.ok(!T.formatThreadSourceLabel("peer:alice-hub:release-audit").includes("peer:"), "never expose peer: prefix");
  assert.ok(!T.formatThreadSourceLabel("peer:alice-hub:release-audit").includes("alice-hub"), "never expose raw peer machine id");

  // 3c) peer:<id>:<topic> WITHOUT peers cache, WITH trigger from fallback (ignores worker triggers)
  const fallbackTriggers = [
    { id: "t1", source: "worker", thread: "peer:bob-hub:deploy-check", from: "codex-1", text: "worker update", at: now },
    { id: "t2", source: "peer:bob-hub", thread: "peer:bob-hub:deploy-check", from: "Bob", text: "hi from Bob", at: now },
  ];
  assert.equal(T.formatThreadSourceLabel("peer:bob-hub:deploy-check", { triggers: fallbackTriggers }), "Bob");
  assert.equal(
    T.formatThreadSourceLabel("peer:carol-hub:deploy-check", {
      triggers: [{ id: "t3", source: "worker", thread: "peer:carol-hub:deploy-check", from: "codex-2", text: "only worker", at: now }],
    }),
    "好狗友",
    "worker trigger from must not be misread as pal name"
  );

  // 3d) peer:<id>:<topic> WITH peers cache (single topic vs multi-topic disambiguation)
  T.setPeersPayload({
    enabled: true,
    peers: [
      { id: "alice-hub", name: "Alice" },
      { id: "bob-hub", name: "Bob" },
    ],
  });
  assert.equal(T.formatThreadSourceLabel("peer:alice-hub"), "Alice");
  assert.equal(T.formatThreadSourceLabel("peer:alice-hub:release-audit"), "Alice");
  const multiPeerThreads = [
    { id: "peer:alice-hub:release-audit", title: "发布核查", triggers: ["t10"], subscribers: [], last_at: now },
    { id: "peer:alice-hub:schema-sync", triggers: ["t11"], subscribers: [], last_at: now },
    { id: "peer:bob-hub:weekly-note", triggers: ["t12"], subscribers: [], last_at: now },
  ];
  const multiCtx = T.buildInboxThreadFormatCtx([], multiPeerThreads);
  assert.equal(T.formatThreadSourceLabel("peer:alice-hub:release-audit", multiCtx), "Alice · 发布核查");
  assert.equal(T.formatThreadSourceLabel("peer:alice-hub:schema-sync", multiCtx), "Alice · schema sync");
  assert.equal(T.formatThreadSourceLabel("peer:bob-hub:weekly-note", multiCtx), "Bob");

  // Opaque-topic collisions for the same pal stay distinct without leaking hashes
  const opaquePeerThreads = [
    { id: "peer:bob-hub:a1b2c3d4e5f6a1b2c3d4", triggers: ["t1"], subscribers: [], last_at: now },
    { id: "peer:bob-hub:f6e5d4c3b2a1f6e5d4c3", triggers: ["t2"], subscribers: [], last_at: now },
  ];
  const opaqueCtx = T.buildInboxThreadFormatCtx([], opaquePeerThreads);
  assert.equal(T.formatThreadSourceLabel("peer:bob-hub:a1b2c3d4e5f6a1b2c3d4", opaqueCtx), "Bob #1");
  assert.equal(T.formatThreadSourceLabel("peer:bob-hub:f6e5d4c3b2a1f6e5d4c3", opaqueCtx), "Bob #2");

  // 3e) Code hosting providers (GitHub, GitLab, custom CLI providers)
  assert.equal(T.formatThreadSourceLabel("github:acme/shop-api#12"), "GitHub · shop-api #12");
  assert.equal(T.formatThreadSourceLabel("github:acme/shop-api"), "GitHub · shop-api");
  assert.equal(T.formatThreadSourceLabel("github:events"), "GitHub 动态");
  assert.equal(T.formatThreadSourceLabel("gitlab:acme/platform/web-ui!42"), "GitLab · web-ui !42");
  assert.equal(T.formatThreadSourceLabel("gitlab:acme/billing#9"), "GitLab · billing #9");
  assert.equal(T.formatThreadSourceLabel("my-forge:team/core#7"), "My Forge · core #7");
  T.setIntPayload({ integrations: [{ kind: "my-forge", name: "Acme Forge" }] });
  assert.equal(T.formatThreadSourceLabel("my-forge:team/core#7"), "Acme Forge · core #7");
  T.setIntPayload(null);

  // 3f) Feishu / Lark / Group feedback / Webhook / generic colon IDs
  assert.equal(T.formatThreadSourceLabel("feishu:oc_a1b2c3d4e5f6:om_9e8d7c6b5a4f"), "飞书会话");
  assert.equal(T.formatThreadSourceLabel("feishu:group-feedback:oc_a1b2c3d4e5f6"), "飞书群反馈");
  assert.equal(T.formatThreadSourceLabel("feishu:events"), "飞书 动态");
  assert.equal(T.formatThreadSourceLabel("lark:oc_a1b2c3d4e5f6:om_9e8d7c6b5a4f"), "Lark 会话");
  assert.equal(T.formatThreadSourceLabel("group:feedback"), "群反馈");
  assert.equal(T.formatThreadSourceLabel("group:ops-room"), "群聊 · ops room");
  assert.equal(T.formatThreadSourceLabel("webhook:ci"), "Webhook · CI");
  assert.equal(T.formatThreadSourceLabel("ci:build-42"), "CI · build 42");
  assert.equal(T.formatThreadSourceLabel("ci:ci"), "CI");

  // ─── 4. English language switch on formatter ───
  ctx.CollieI18n.setLang("en");
  assert.equal(T.formatThreadSourceLabel("chat:main"), "Main chat");
  T.setPeersPayload(null);
  assert.equal(T.formatThreadSourceLabel("peer:unknown-1:sync-job"), "Pal");
  assert.equal(T.formatThreadSourceLabel("github:acme/shop-api#12"), "GitHub · shop-api #12");
  assert.equal(T.formatThreadSourceLabel("github:events"), "GitHub events");
  assert.equal(T.formatThreadSourceLabel("feishu:oc_a1b2c3d4e5f6:om_9e8d7c6b5a4f"), "Feishu chat");
  assert.equal(T.formatThreadSourceLabel("feishu:group-feedback:oc_a1b2c3d4e5f6"), "Feishu group feedback");
  assert.equal(T.formatThreadSourceLabel("group:feedback"), "Group feedback");
  assert.equal(T.formatThreadSourceLabel("group:ops-room"), "Group · ops room");
  ctx.CollieI18n.setLang("zh");

  // ─── 5. All UI display points in inboxHTML + custom picker (syncPick / openPick) ───
  T.setPeersPayload({
    enabled: true,
    peers: [
      { id: "alice-hub", name: "Alice" },
      { id: "xss-hub", name: "Eve <img src=x>" },
    ],
  });
  const sampleTriggers = [
    { id: "t1", source: "chat", thread: "chat:main", from: "you", action: "respond", status: "delivered", text: "你好", at: now, targets: ["collie"] },
    { id: "t2", source: "peer:alice-hub", thread: "peer:alice-hub:release-audit", from: "Alice", action: "respond", status: "delivered", text: "请帮忙核查发布单", at: now, targets: ["collie"] },
    { id: "t3", source: "peer:alice-hub", thread: "peer:alice-hub:schema-sync", from: "Alice", action: "respond", status: "delivered", text: "字段已对齐", at: now, targets: ["collie"] },
    { id: "t4", source: "webhook:github", thread: "github:acme/shop-api#12", from: "octo-dev", action: "candidate", status: "delivered", text: "LGTM", at: now, targets: ["collie"] },
    { id: "t5", source: "webhook:feishu", thread: "feishu:oc_a1b2c3d4e5f6:om_9e8d7c6b5a4f", from: "ou_1234567890ab", action: "respond", status: "delivered", text: "群里反馈一个问题", at: now, targets: ["collie"] },
    { id: "t6", source: "peer:xss-hub", thread: "peer:xss-hub:check", from: "Eve <img src=x>", action: "respond", status: "delivered", text: "escape test", at: now, targets: ["collie"] },
  ];
  const sampleThreads = [
    { id: "chat:main", triggers: ["t1"], subscribers: [], last_at: now },
    { id: "peer:alice-hub:release-audit", title: "发布核查", triggers: ["t2"], subscribers: [], last_at: now },
    { id: "peer:alice-hub:schema-sync", triggers: ["t3"], subscribers: ["codex-1"], last_at: now },
    { id: "github:acme/shop-api#12", triggers: ["t4"], subscribers: ["codex-1"], last_at: now },
    { id: "feishu:oc_a1b2c3d4e5f6:om_9e8d7c6b5a4f", triggers: ["t5"], subscribers: [], last_at: now },
    { id: "peer:xss-hub:check", triggers: ["t6"], subscribers: [], last_at: now },
  ];

  const htmlZh = T.inboxHTML(sampleTriggers, sampleThreads);

  // Dropdown <option> keeps real threadId in value, shows human-readable label & clean non-redundant data-sub
  assert.ok(htmlZh.includes('<option value="chat:main" data-sub="→ Collie · 1 条" >主会话</option>'), "chat:main option must show 主会话 without redundant → Collie（主会话）");
  assert.ok(!htmlZh.includes("→ Collie（主会话）"), "must not repeat （主会话） under 主会话");
  assert.ok(htmlZh.includes('<option value="peer:alice-hub:release-audit" data-sub="→ Collie · 1 条" >Alice · 发布核查</option>'), "multi-topic pal option 1 uses readable title");
  assert.ok(htmlZh.includes('<option value="peer:alice-hub:schema-sync" data-sub="订阅：codex-1 · 1 条" >Alice · schema sync</option>'), "multi-topic pal option 2 uses readable slug");
  assert.ok(htmlZh.includes('<option value="github:acme/shop-api#12" data-sub="订阅：codex-1 · 1 条" >GitHub · shop-api #12</option>'), "GitHub option formatted cleanly");
  assert.ok(htmlZh.includes('<option value="feishu:oc_a1b2c3d4e5f6:om_9e8d7c6b5a4f" data-sub="→ Collie · 1 条" >飞书会话</option>'), "Feishu option formatted cleanly");

  // Routes panel buttons keep data-inbox-pick-thread as real ID and display human label
  assert.ok(htmlZh.includes('data-inbox-pick-thread="chat:main" title="筛选该来源">主会话</button><span class="muted">→ Collie</span>'), "routes panel chat:main uses clean label");
  assert.ok(htmlZh.includes('data-inbox-pick-thread="peer:alice-hub:release-audit" title="筛选该来源">Alice · 发布核查</button>'), "routes panel peer thread uses pal name");
  assert.ok(htmlZh.includes('data-inbox-pick-thread="github:acme/shop-api#12" title="筛选该来源">GitHub · shop-api #12</button>'), "routes panel github thread uses clean label");

  // Event rows must NEVER expose raw thread/source internal strings in visible text
  const listPart = htmlZh.slice(htmlZh.indexOf('id="inbox-list"'));
  assert.ok(listPart.includes("<span>对话</span><span>主会话</span>"), "chat row shows 对话 + 主会话");
  assert.ok(listPart.includes("<span>好狗友</span><span>Alice · 发布核查</span>"), "peer row shows 好狗友 + Alice · 发布核查");
  assert.ok(!listPart.includes("from Alice"), "peer row omits redundant from Alice");
  assert.ok(listPart.includes("<span>GitHub · shop-api #12</span><span>from octo-dev</span>"), "GitHub row omits duplicate GitHub badge");
  assert.ok(listPart.includes("<span>飞书会话</span>"), "Feishu row shows 飞书会话");
  assert.ok(!listPart.includes("peer:alice-hub"), "event rows must never leak peer:<id>");
  assert.ok(!listPart.includes("webhook:github"), "event rows must never leak webhook: prefix");
  assert.ok(!listPart.includes("webhook:feishu"), "event rows must never leak webhook:feishu");
  assert.ok(!listPart.includes("chat:main"), "event rows must never leak chat:main");
  assert.ok(!listPart.includes("github:acme/"), "event rows must never leak raw github: string");
  assert.ok(!listPart.includes("oc_a1b2c3d4e5f6"), "event rows must never leak Feishu chat_id");
  assert.ok(!listPart.includes("ou_1234567890ab"), "event rows must never leak Feishu open_id");
  assert.ok(!htmlZh.includes("<img src=x>"), "XSS characters in pal name must be escaped");
  assert.ok(htmlZh.includes("Eve &lt;img src=x&gt;"), "escaped pal name renders safely");

  // Custom select trigger (syncPick) + popover (openPick) render human-readable selected label & clean sub
  const mockSelect = makeEl("inbox-thread-filter", "SELECT");
  mockSelect.dataset = { pick: "compact", title: "按事件来源筛选" };
  const optMain = { tagName: "OPTION", value: "chat:main", textContent: "主会话", selected: true, disabled: false, dataset: { sub: "→ Collie · 1 条" } };
  const optPeer = { tagName: "OPTION", value: "peer:alice-hub:release-audit", textContent: "Alice · 发布核查", selected: false, disabled: false, dataset: { sub: "→ Collie · 1 条" } };
  mockSelect.options = [optMain, optPeer];
  mockSelect.children = [optMain, optPeer];
  mockSelect.selectedOptions = [optMain];
  const triggerBtn = makeEl("pick-btn", "BUTTON");
  const pvEl = makeEl("pv", "SPAN");
  triggerBtn._qs[".pv"] = pvEl;
  mockSelect._pick = triggerBtn;
  T.syncPick(mockSelect);
  assert.equal(pvEl.innerHTML, '<span class="pt">主会话</span>', "dropdown trigger shows selected 主会话");
  T.openPick(mockSelect);
  assert.ok(T.pickPop.innerHTML.includes('data-v="chat:main"') && T.pickPop.innerHTML.includes("<span>主会话</span><small>→ Collie · 1 条</small>"), "popover renders clean 主会话 title and non-redundant sub");
  assert.ok(T.pickPop.innerHTML.includes('data-v="peer:alice-hub:release-audit"') && T.pickPop.innerHTML.includes("<span>Alice · 发布核查</span><small>→ Collie · 1 条</small>"), "popover renders pal title with real threadId data-v");

  // Filtering still works using real threadId
  T.setView("auto");
  T.setAutoTab("inbox");
  T.autoCache.inbox = { triggers: sampleTriggers, threads: sampleThreads };
  T.selectInboxThread("peer:alice-hub:release-audit");
  assert.equal(T.getInboxThread(), "peer:alice-hub:release-audit");
  const filteredHtml = T.getBody().innerHTML;
  assert.ok(filteredHtml.includes('data-inbox-id="t2"') && !filteredHtml.includes('data-inbox-id="t3"'), "filtering by real peer threadId isolates matching events");
  assert.ok(filteredHtml.includes('value="peer:alice-hub:release-audit"') && filteredHtml.includes("selected>Alice · 发布核查</option>"), "selected option preserves real value and human label");

  // Live bilingual switch repaints #auto-body immediately in English
  T.selectInboxThread("");
  ctx.CollieI18n.setLang("en");
  const htmlEn = T.getBody().innerHTML;
  assert.ok(htmlEn.includes('<option value="chat:main" data-sub="→ Collie · 1 events" >Main chat</option>'), "English dropdown uses Main chat with clean sub");
  assert.ok(!htmlEn.includes("→ Collie (main)"), "English dropdown omits redundant (main)");
  assert.ok(htmlEn.includes("<span>Pal</span><span>Alice · 发布核查</span>"), "English peer row uses Pal");
  assert.ok(htmlEn.includes("<span>Feishu chat</span>"), "English Feishu row uses Feishu chat");
  ctx.CollieI18n.setLang("zh");

  // ─── 6. Async peers hydration when /api/super/triggers has peer threads without peer_names ───
  T.closePick?.();
  T.setPeersPayload(null);
  T.setInboxPeerNames({});
  T.autoCache.integrations = null;
  T.autoCache.inbox = null;
  T.getBody()._inboxRendered = false;
  T.getBody()._inboxSig = "";
  fetchCalls.length = 0;

  mockTriggersResp = {
    triggers: [
      { id: "t99", source: "peer:remote-9", thread: "peer:remote-9:nightly-sync", from: "", action: "respond", status: "delivered", text: "nightly summary", at: now, targets: ["collie"] },
      { id: "t98", source: "chat", thread: "chat:main", from: "you", action: "respond", status: "delivered", text: "ok", at: now, targets: ["collie"] },
    ],
    threads: [
      { id: "chat:main", triggers: ["t98"], subscribers: [], last_at: now },
      { id: "peer:remote-9:nightly-sync", triggers: ["t99"], subscribers: [], last_at: now },
    ],
  };
  mockPeersResp = {
    enabled: true,
    peers: [{ id: "remote-9", name: "Carol" }],
  };
  await T.loadAuto();
  // Drain the full async fetch -> text -> JSON -> refreshInboxIfStale microtask chain
  await new Promise((r) => setImmediate(r));
  assert.ok(fetchCalls.includes("/api/super/peers"), "loadAuto must proactively fetch /api/super/peers when peer threads exist and peers cache is absent");
  assert.ok(T.getBody().innerHTML.includes(">Carol</option>"), "inbox repaints with resolved pal name after /api/super/peers completes, got: " + T.getBody().innerHTML);
  assert.ok(!T.getBody().innerHTML.includes("remote-9</option>"), "raw peer ID must never appear in option label");

  console.log("OK: all inbox source label unit, bilingual, picker & async peers hydration tests passed");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	out, err := runNodeScript(t, jsTest, root)
	if err != nil {
		t.Fatalf("inbox source labels JS test failed: %v\n%s", err, out)
	}
}
