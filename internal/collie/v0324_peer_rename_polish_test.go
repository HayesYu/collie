package collie

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestV0324PeerRenameBackendContracts locks the Go side of the Phase-1
// peer-note rename / de-IPv6 polish: the CLI rename subcommand, the strict
// PATCH validation messages, the address-free peer-request notification
// source, and the Feishu card sanitizer wiring. Behavioural coverage of the
// same paths lives in peer_rename_test.go and feishu_card_sanitize_test.go.
func TestV0324PeerRenameBackendContracts(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}

	cli := read("internal/collie/cli.go")
	for _, want := range []string{
		`usage: collie peer rename <peer_id> <new_name>`,
		`fmt.Errorf("new note name must not be empty")`,
		`case "rename":`,
		`cliCall("PATCH", "/api/super/peers/"+url.PathEscape(pid), map[string]any{"name": name})`,
		`fmt.Printf("已更新狗友备注：%s（%s · %s）\n", r.Peer.Name, r.Peer.ID, r.Peer.Status)`,
		`rename <peer_id> <new_name>                  rename an added pal's local note`,
	} {
		if !strings.Contains(cli, want) {
			t.Errorf("cli.go missing contract marker %q", want)
		}
	}

	peer := read("internal/collie/peer.go")
	for _, want := range []string{
		`fmt.Errorf("备注名不能为空")`,
		`fmt.Errorf("备注名最长 %d 个字符（当前 %d 个 rune）", peerHubNameMaxRunes, len(r))`,
		`fmt.Sprintf("%s发来好狗友申请，点此审批", remoteName)`,
	} {
		if !strings.Contains(peer, want) {
			t.Errorf("peer.go missing contract marker %q", want)
		}
	}
	// The peer-request source text must no longer wrap the remote address in
	// the notification string that feeds the Feishu approval card.
	if strings.Contains(peer, `%s（%s）发来好狗友申请`) {
		t.Errorf("peer.go still builds the peer-request text with a raw address wrapper")
	}

	cards := read("internal/collie/feishu_cards.go")
	lark := read("internal/collie/lark.go")
	san := read("internal/collie/feishu_card_sanitize.go")
	if !strings.Contains(cards, "sanitizeFeishuCardText(e.Text)") {
		t.Error("feishu_cards.go must sanitize the entry card body text")
	}
	if !strings.Contains(lark, "sanitizeFeishuCardText(n.text)") {
		t.Error("lark.go must sanitize notice card text before clipping")
	}
	if !strings.Contains(san, "func sanitizeFeishuCardText(s string) string") {
		t.Error("feishu_card_sanitize.go must define the sanitizer")
	}

	// Bilingual rename keys must ship in source and the static demo bundle.
	i18n := read("web/i18n.js")
	for _, want := range []string{
		`"peer.renameMenu": "修改备注名"`,
		`"peer.renamedToast": "已更新「{name}」的备注名"`,
		`"peer.renameEmptyToast": "备注名不能为空"`,
		`"peer.renameMenu": "Rename note"`,
		`"peer.renameEmptyToast": "Note name must not be empty"`,
	} {
		if !strings.Contains(i18n, want) {
			t.Errorf("web/i18n.js missing i18n contract %q", want)
		}
	}

	demoApp := read("docs/demo/app.js")
	if c := strings.Count(demoApp, "guardPopoverClosePin"); c < 4 {
		t.Errorf("docs/demo/app.js guard markers count=%d, want >= 4 (definition + 3 popovers)", c)
	}
	demoCss := read("docs/demo/app.css")
	if !strings.Contains(demoCss, "color-mix(in srgb, var(--fg) 3%, var(--bg))") {
		t.Error("docs/demo/app.css missing the lightweight neutral banner tint")
	}
	if !strings.Contains(demoCss, "inherits the modal's standard input metrics") {
		t.Error("docs/demo/app.css missing the rename-input metrics contract comment")
	}
}

// TestWebV0324PeerRenamePolishAndClosePin is the frontend contract + runtime
// regression for the Phase-1 polish and the #t16432 popover close-jump fix:
//   - static markers for the inline rename UI, bilingual toasts, the light
//     neutral banner skin (and removal of the old attn-tinted override), the
//     metric-inheriting rename input, and the hidePopover close-pin guard
//     (source AND regenerated docs/demo);
//   - a Node VM drive of the real startPeerRename/commitPeerRename state
//     machine: valid save PATCHes then refreshes and toasts the interpolated
//     name; Esc / blank / unchanged saves send no PATCH (blank raises the
//     attn empty-name toast); the action menu renders the rename entry;
//   - the guard wrapper installs the close pin synchronously BEFORE the native
//     hidePopover runs (the exact async-toggle race from #t16432) and is
//     idempotent.
func TestWebV0324PeerRenamePolishAndClosePin(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");
process.on("unhandledRejection", () => {});

const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const demoI18nSrc = fs.readFileSync("docs/demo/i18n.js", "utf8");

// ── 1. Static JS contracts: rename + close-pin guard (web and demo) ──
const jsMarkers = [
  'data-peer-rename-form="${pid}"',
  'data-peer-rename-input="${pid}"',
  'data-peer-rename="${pid}"',
  "function startPeerRename(pid)",
  "async function commitPeerRename(pid, save)",
  'peer.renamedToast',
  'peer.renameEmptyToast',
  "commitPeerRename(pid, true)",
  "commitPeerRename(pid, false)",
  "setTimeout(() => { commitPeerRename(pid, true); }, 80)",
  "function guardPopoverClosePin(pop)",
  "pop.__closePinGuarded = true",
  "pop.hidePopover = function guardedHidePopover(...args)",
  'guardPopoverClosePin($("#peer-mode-popover"));',
  'guardPopoverClosePin($("#peer-action-popover"));',
  'guardPopoverClosePin($("#wd-more-menu"));',
  's.setProperty("position-area", "none");',
  's.setProperty("position-anchor", "auto");',
  "pinPopoverForClose(wdMoreMenu);",
  "startPeerRename(p.id)",
  "dispatched async",
];
for (const [name, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  for (const marker of jsMarkers) {
    assert.ok(src.includes(marker), name + " missing JS marker: " + marker);
  }
  const count = src.split("guardPopoverClosePin").length - 1;
  assert.ok(count >= 4, name + " guardPopoverClosePin occurrences=" + count + " want >= 4");
}

// ── 2. Bilingual i18n keys (source and demo copy) ──
for (const [name, src] of [["web/i18n.js", i18nSrc], ["docs/demo/i18n.js", demoI18nSrc]]) {
  assert.ok(src.includes('"peer.renameMenu": "修改备注名"'), name + " zh renameMenu");
  assert.ok(src.includes('"peer.renameNameTitle": "点击修改备注名"'), name + " zh renameNameTitle");
  assert.ok(src.includes('"peer.renameAria": "修改狗友备注名 {name}"'), name + " zh renameAria");
  assert.ok(src.includes('"peer.renameInputAria": "狗友备注名"'), name + " zh renameInputAria");
  assert.ok(src.includes('"peer.renamedToast": "已更新「{name}」的备注名"'), name + " zh renamedToast");
  assert.ok(src.includes('"peer.renameEmptyToast": "备注名不能为空"'), name + " zh renameEmptyToast");
  assert.ok(src.includes('"peer.renameMenu": "Rename note"'), name + " en renameMenu");
  assert.ok(src.includes('"peer.renameNameTitle": "Click to rename this pal\'s note"'), name + " en renameNameTitle");
  assert.ok(src.includes('"peer.renameAria": "Rename pal note {name}"'), name + " en renameAria");
  assert.ok(src.includes('"peer.renameInputAria": "Pal note name"'), name + " en renameInputAria");
  assert.ok(src.includes('"peer.renamedToast": "Note updated to'), name + " en renamedToast");
  assert.ok(src.includes('"peer.renameEmptyToast": "Note name must not be empty"'), name + " en renameEmptyToast");
  // Address-free peer-request event localization (v0.3.24 de-IPv6 copy):
  // the new branch trims the bare nickname and translates it to English,
  // while the legacy address-wrapped branch above still emits "(addr)".
  assert.ok(src.includes("Address-free peer-request copy"), name + " address-free event branch comment");
  assert.ok(src.includes("m[1].trim()} sent a pal request — click to review"), name + " address-free en localization branch");
}

// ── 3. Static CSS contracts: light banner + metric-inheriting editor ──
for (const [name, src] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(src.includes("deliberately light and neutral"), name + " banner light-skin comment");
  const barBlock = src.match(/\.peer-req-bar \{\n([\s\S]*?)\n\}/);
  assert.ok(barBlock, name + " .peer-req-bar rule block present");
  assert.ok(barBlock[1].includes("background: color-mix(in srgb, var(--fg) 3%, var(--bg));"), name + " neutral banner tint");
  assert.ok(barBlock[1].includes("border-bottom: 1px solid var(--line);"), name + " hairline separator");
  assert.ok(barBlock[1].includes("color: var(--fg-2);"), name + " muted neutral banner text");
  assert.ok(!barBlock[1].includes("attn"), name + " peer bar base block must be attn-free");
  assert.ok(
    !src.includes(".peer-req-bar { border-color: color-mix(in srgb, var(--attn) 30%, var(--line)); }"),
    name + " old attn-tinted peer-bar override must be removed",
  );
  const btnBlock = src.match(/\.peer-req-bar \.rp-btn \{[^}]*\}/);
  assert.ok(btnBlock, name + " .peer-req-bar .rp-btn rule present");
  assert.ok(!btnBlock[0].includes("attn"), name + " peer banner button must not be amber: " + btnBlock[0]);
  assert.ok(btnBlock[0].includes("color: var(--fg);"), name + " peer banner button uses neutral fg");
  assert.ok(src.includes("inherits the modal's standard input metrics"), name + " rename input metrics comment");
  assert.ok(!/\.pm-rename-input\s*\{[^}]*font-size:\s*15px/.test(src), name + " rename input must not hardcode 15px");
  assert.ok(src.includes(".wd-more-pop[popover] {"), name + " wd anchor block must be ungated");
  assert.ok(src.includes("Keep anchor geometry active for the whole exit fade"), name + " wd ungated anchor comment must explain the exit-fade pin");
}

// ── 4. Boot the real app in a VM with a minimal DOM/fetch mock ──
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
  let popOpen = false;
  const el = {
    id, tagName: "DIV", value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
    className: "", title: "", dataset: {}, classList: makeClassList(), children: [],
    selectedOptions: [], options: [], scrollTop: 0, scrollHeight: 800, clientHeight: 600,
    scrollWidth: 400, clientWidth: 400, offsetWidth: 160, offsetHeight: 32, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {},
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
      set width(v) { styles.set("width", String(v)); },
      get width() { return styles.get("width") || ""; },
      set minWidth(v) { styles.set("min-width", String(v)); },
      set maxWidth(v) { styles.set("max-width", String(v)); },
      set left(v) { styles.set("left", String(v)); },
      get left() { return styles.get("left") || ""; },
      set top(v) { styles.set("top", String(v)); },
      get top() { return styles.get("top") || ""; },
    },
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, stopImmediatePropagation() {}, composedPath: () => [el], ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    querySelector(sel) {
      if (el._qs[sel]) return el._qs[sel];
      if (sel.startsWith("#")) return getEl(sel);
      const c = makeEl(id + ":" + sel);
      el._qs[sel] = c;
      return c;
    },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    toggleAttribute(k, f) { const on = f === undefined ? !attrs.has(k) : !!f; if (on) attrs.set(k, ""); else attrs.delete(k); return on; },
    matches(sel) { return sel === ":popover-open" ? popOpen : false; },
    showPopover() { popOpen = true; el.dispatch("toggle", { newState: "open", oldState: "closed" }); },
    hidePopover() { if (!popOpen) return; popOpen = false; el.dispatch("toggle", { newState: "closed", oldState: "open" }); },
    closest() { return null; }, contains() { return false; },
    _focusCount: 0, _clickCount: 0,
    append() {}, remove() {}, after() {},
    focus() { el._focusCount++; }, select() {}, click() { el._clickCount++; }, scrollIntoView() {},
    showModal() { el.open = true; }, close() { el.open = false; el.dispatch("close"); },
    getBoundingClientRect() { return { top: 200, bottom: 236, left: 20, right: 20 + el.offsetWidth, width: el.offsetWidth, height: el.offsetHeight }; },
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

const createdEls = [];
const apiCalls = [];
const PID = "peer-active-demo";
const mock = {
  peers: {
    hub_id: "hub_self_01",
    hub_name: "测试灰 hub",
    enabled: true,
    default_mode: "advise",
    addrs: ["http://127.0.0.1:18788"],
    peers: [
      { id: PID, name: "旧备注", status: "active", mode: "advise", addr: "http://127.0.0.1:18080" },
    ],
    blocklist: [],
  },
};

const storage = new Map();
const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  activeElement: null,
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => { const el = makeEl(tag); createdEls.push(el); return el; },
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener() {}, removeEventListener() {},
};
const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/collie", origin: "http://127.0.0.1:18788", href: "http://127.0.0.1:18788/#/collie", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { platform: "Linux", userAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/120 Safari/537.36", maxTouchPoints: 0, clipboard: { writeText: async () => {}, readText: async () => "" } },
  isSecureContext: true, innerWidth: 1280, innerHeight: 860,
  visualViewport: { height: 860, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: { closedBy: "any" } },
  HTMLElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "v0324-uuid" },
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
  fetch: async (url, init = {}) => {
    const u = String(url);
    const method = (init.method || "GET").toUpperCase();
    const body = init.body ? JSON.parse(init.body) : null;
    apiCalls.push({ url: u, method, body });
    const respond = (obj, status = 200) => ({
      ok: status >= 200 && status < 300, status, statusText: status === 200 ? "OK" : "ERR",
      headers: { get: () => null },
      text: async () => JSON.stringify(obj), json: async () => obj,
    });
    if (u === "/api/super/peers" && method === "GET") return respond(mock.peers);
    const patchMatch = u.match(/^\/api\/super\/peers\/([^/]+)$/);
    if (patchMatch && method === "PATCH") {
      const pid = decodeURIComponent(patchMatch[1]);
      const p = mock.peers.peers.find((x) => x.id === pid);
      if (!p) return respond({ error: "peer not found" }, 404);
      if (body && typeof body.name === "string") p.name = body.name;
      return respond({ ok: true, peer: { id: p.id, name: p.name, status: p.status, mode: p.mode } });
    }
    return respond({ ok: true });
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__test = { openPeerModal, startPeerRename, commitPeerRename, populatePeerActionPopover, patchPeerHeaderAndList, guardPopoverClosePin, getDraft: () => intModalDraft };\n})();"
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__test;
assert.ok(T, "app must export the v0324 test hooks");

const tick = (ms = 25) => new Promise((r) => setTimeout(r, ms));
const toastRecordsSince = (mark) => createdEls.slice(mark).filter((e) => e.dataset && typeof e.dataset.msg === "string")
  .map((e) => ({ cls: e.className || "", msg: e.dataset.msg }));
const slot = getEl("#peer-list-slot");
const renameInput = (pid) => slot.querySelector('[data-peer-rename-input="' + pid + '"]');

(async () => {
  // Boot-time guard installation wrapped all three anchored popovers.
  assert.equal(getEl("#peer-mode-popover").__closePinGuarded, true, "mode popover guarded at boot");
  assert.equal(getEl("#peer-action-popover").__closePinGuarded, true, "action popover guarded at boot");
  assert.equal(getEl("#wd-more-menu").__closePinGuarded, true, "wd-more menu guarded at boot");

  // ── Scenario A: valid inline save → PATCH {name}, GET refresh, toast ──
  await T.openPeerModal("friends", { refresh: true });
  await tick(40);
  assert.equal(getEl("#int-modal").open, true, "peer modal opens");
  assert.equal(T.getDraft().tab, "friends", "opens on the friends tab");
  T.patchPeerHeaderAndList();
  assert.ok(slot.innerHTML.indexOf('data-peer-rename="' + PID + '"') >= 0, "added-pal row renders the name rename trigger");
  assert.ok(slot.innerHTML.indexOf("pm-rename-trigger") >= 0, "name trigger carries the minimalist pm-rename-trigger class");

  const markA = apiCalls.length;
  const toastMarkA = createdEls.length;
  T.startPeerRename(PID);
  await tick(10);
  assert.equal(T.getDraft().renamingPeerId, PID, "startPeerRename enters rename mode");
  assert.ok(slot.innerHTML.indexOf('data-peer-rename-form="' + PID + '"') >= 0, "rename form rendered");
  assert.ok(slot.innerHTML.indexOf('data-peer-rename-input="' + PID + '"') >= 0, "rename input rendered");
  renameInput(PID).value = "新备注 🐶";
  await T.commitPeerRename(PID, true);
  await tick(30);
  const callsA = apiCalls.slice(markA);
  const patchA = callsA.find((c) => c.url === "/api/super/peers/" + PID && c.method === "PATCH");
  assert.ok(patchA, "valid rename issues PATCH to /api/super/peers/{id}");
  assert.deepEqual(patchA.body, { name: "新备注 🐶" }, "PATCH body is the trimmed note");
  assert.ok(callsA.some((c) => c.url === "/api/super/peers" && c.method === "GET"), "list is refreshed after rename");
  assert.equal(mock.peers.peers[0].name, "新备注 🐶", "mock backend persisted the new note");
  assert.equal(T.getDraft().renamingPeerId, "", "rename editor state clears after success");
  const toastsA = toastRecordsSince(toastMarkA);
  assert.ok(toastsA.some((t) => t.msg === "已更新「新备注 🐶」的备注名" && t.cls === "toast"), "success toast interpolates the saved name: " + JSON.stringify(toastsA));
  assert.ok(slot.innerHTML.indexOf('data-peer-rename="' + PID + '"') >= 0, "row returns to the name trigger after save");

  // ── Scenario B: Esc / cancel save → no request, no toast, editor unmounts ──
  const markB = apiCalls.length;
  const toastMarkB = createdEls.length;
  T.startPeerRename(PID);
  await tick(10);
  renameInput(PID).value = "不该保存";
  await T.commitPeerRename(PID, false);
  await tick(20);
  assert.equal(T.getDraft().renamingPeerId, "", "Esc clears rename mode");
  assert.ok(!apiCalls.slice(markB).some((c) => c.method === "PATCH"), "Esc must not PATCH");
  assert.equal(toastRecordsSince(toastMarkB).length, 0, "Esc shows no toast");
  assert.ok(slot.innerHTML.indexOf("data-peer-rename-form") < 0, "rename form unmounted after Esc");
  assert.ok(slot.innerHTML.indexOf('data-peer-rename="' + PID + '"') >= 0, "name trigger restored after Esc");

  // ── Scenario C: empty explicit save → attn toast, no PATCH ──
  const markC = apiCalls.length;
  const toastMarkC = createdEls.length;
  T.startPeerRename(PID);
  await tick(10);
  renameInput(PID).value = "   ";
  await T.commitPeerRename(PID, true);
  await tick(20);
  assert.ok(!apiCalls.slice(markC).some((c) => c.method === "PATCH"), "blank note must not PATCH");
  const toastsC = toastRecordsSince(toastMarkC);
  assert.ok(toastsC.some((t) => t.cls.includes("attn") && t.msg === "备注名不能为空"), "blank save raises the attn empty-name toast: " + JSON.stringify(toastsC));
  assert.equal(T.getDraft().renamingPeerId, "", "blank save exits edit mode");

  // ── Scenario D: unchanged name → no request, no toast ──
  const markD = apiCalls.length;
  const toastMarkD = createdEls.length;
  T.startPeerRename(PID);
  await tick(10);
  renameInput(PID).value = "新备注 🐶";
  await T.commitPeerRename(PID, true);
  await tick(20);
  assert.ok(!apiCalls.slice(markD).some((c) => c.method === "PATCH"), "unchanged note must not PATCH");
  assert.equal(toastRecordsSince(toastMarkD).length, 0, "unchanged save shows no toast");

  // ── Scenario E: the ⋯ action menu offers the rename entry first ──
  const actionPop = getEl("#peer-action-popover");
  T.populatePeerActionPopover(PID);
  assert.ok(actionPop.innerHTML.indexOf('data-pm-act="rename"') >= 0, "action menu renders the rename item");
  assert.ok(actionPop.innerHTML.indexOf("修改备注名") >= 0, "rename item uses the bilingual menu label");
  assert.ok(actionPop.innerHTML.indexOf('data-pm-act="revoke"') >= 0, "action menu still renders revoke");
  const renameIdx = actionPop.innerHTML.indexOf('data-pm-act="rename"');
  const revokeIdx = actionPop.innerHTML.indexOf('data-pm-act="revoke"');
  assert.ok(renameIdx < revokeIdx, "rename entry precedes the destructive revoke entry");

  // ── Scenario F: guard wrapper pins synchronously before native close ──
  const spy = makeEl("spy-guard-pop");
  spy.hidePopover = function () { this._nativeClosed = true; this.nativeSawPin = !!this._closePin; };
  T.guardPopoverClosePin(spy);
  assert.equal(spy.__closePinGuarded, true, "guard marks the popover");
  const wrappedHide = spy.hidePopover;
  spy.hidePopover();
  assert.equal(spy._nativeClosed, true, "native hidePopover still runs");
  assert.equal(spy.nativeSawPin, true, "close pin is installed BEFORE the native close (race fix)");
  assert.ok(spy._closePin, "pin state recorded");
  assert.equal(spy.style.getPropertyValue("position"), "fixed", "pin freezes position:fixed");
  assert.equal(spy.style.getPropertyValue("left"), "20px", "pin captures rounded viewport left");
  assert.equal(spy.style.getPropertyValue("top"), "200px", "pin captures rounded viewport top");
  assert.equal(spy.style.getPropertyValue("position-area"), "none", "pin neutralizes anchor positioning");
  assert.equal(spy.style.getPropertyValue("position-anchor"), "auto", "pin resets position-anchor");
  T.guardPopoverClosePin(spy);
  assert.equal(spy.hidePopover, wrappedHide, "guard is idempotent (no double wrap)");

  console.log("OK: v0.3.24 peer rename polish + close-pin guard contracts passed");
})().catch((e) => { console.error(e); process.exit(1); });
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("v0324 peer rename polish VM contracts failed: %v\n%s", err, string(out))
	}
	t.Logf("%s", string(out))
}
