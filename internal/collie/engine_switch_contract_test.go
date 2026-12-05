package collie

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWebEngineSwitchContracts is the node-side frontend contract for the
// header engine switcher (#t16563 original segmented pills; #t16729 redesign
// into a minimal lightweight dropdown) and the strictly concentric Plan-B
// thinking ring (#t16566/#t16571). The Go HTTP/behavior contract lives in
// engine_switch_test.go; this test pins the web/CSS/i18n wiring and
// table-tests the extracted dropdown renderer (0/1/3/5 engines, open/closed,
// current/preview states) that the browser matrix then exercises end to end.
func TestWebEngineSwitchContracts(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const app = require("./scripts/web-bundle.cjs").readWebAppJS();
const css = require("./scripts/web-bundle.cjs").readWebAppCSS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const engGo = fs.readFileSync("internal/collie/engine_switch.go", "utf8");
const apiGo = fs.readFileSync("internal/collie/superapi.go", "utf8");
const srvGo = fs.readFileSync("internal/collie/server.go", "utf8");

const WARN_ZH = "切换引擎将交接并重启新会话（记忆自动保留）";
const NEW_KEYS = [
  "collie.head.engineSwitchAria",
  "collie.head.engineTriggerAria",
  "collie.head.enginePreviewTitle",
  "collie.head.enginePreviewSection",
  "collie.head.enginePreviewAria",
  "collie.head.engineSwitchConfirm",
  "collie.head.engineCancel",
  "collie.head.engineConfirm",
  "collie.head.engineSwitching",
  "collie.head.engineSwitched",
  "collie.head.engineSwitchFailed",
  "collie.head.engineErrInvalid",
  "collie.head.engineErrNotInstalled",
  "collie.head.engineErrConfirm",
];

// ─── 1. Frontend API contract (unchanged by the dropdown redesign) ──────
assert.ok(app.includes('api("/api/super/engines")'), "ensureChpEngines must GET /api/super/engines");
assert.ok(app.includes('api("/api/super/router/engine", {'), "chpConfirmEngineSwitch must POST /api/super/router/engine");
assert.ok(app.includes("body: { kind, model, effort: \"\", confirm: true }"), "switch POST must send kind/model/effort and explicit confirm:true");
assert.ok(app.includes(WARN_ZH), "app.js inline default must carry the exact mandated Chinese warning");
assert.ok(i18nSrc.includes('"collie.head.engineSwitchConfirm": "' + WARN_ZH + '"'), "zh i18n must carry the exact mandated warning wording");

// ─── 2. Dropdown DOM hooks, state machine and safety gates (#t16729) ────
for (const hook of [
  "data-engine-dd",
  "data-engine-menu-toggle",
  "data-engine-menu",
  "data-engine-opt",
  "data-preview-model",
  "data-engine-confirm",
  "data-engine-cancel",
]) {
  assert.ok(app.includes(hook), "missing dropdown DOM hook " + hook);
}
for (const fn of [
  "async function ensureChpEngines",
  "function chpEngineLabel",
  "function chpCurrentWebKind",
  "function chpEngineErrText",
  "function chpEngineDropdownHtml",
  "function chpSetEngineMenuOpen",
  "function chpToggleEngineMenu",
  "function chpEngineMenuKey",
  "async function chpChooseEngine",
  "function chpPickPreviewModel",
  "function chpCancelEnginePreview",
  "async function chpConfirmEngineSwitch",
]) {
  assert.ok(app.includes(fn), "missing engine-switch function: " + fn);
}
// The old horizontal pill implementation must be fully removed (no black
// capsule regression): no pill hooks, classes or selector wiring remain.
assert.ok(app.indexOf("data-engine-pill") === -1, "old data-engine-pill hook must be gone");
assert.ok(app.indexOf("chp-eng-pill") === -1, "old chp-eng-pill classes must be gone from app.js");
assert.ok(css.indexOf(".chp-eng-pill") === -1, "old chp-eng-pill CSS must be removed");
assert.ok(app.indexOf("chpSelectEnginePill") === -1, "old chpSelectEnginePill name must be gone");
// The pure renderer degrades to the static label for 0/1 engines and only
// builds the trigger+list for 2+; the loading/API-failure path passes the
// exact existing「引擎 · {engine}」copy.
assert.ok(app.includes("if (engines.length <= 1)"), "dropdown renderer must gate the static branch on <=1 engine");
assert.ok(
  app.includes('tx("collie.head.engine", "引擎 · {engine}", { engine })'),
  "single-engine/loading fallback must keep the static 引擎 · {engine} label",
);
assert.ok(app.includes('class="pop-id-engine chp-engine-static"'), "static branch must carry the chp-engine-static class");
// Clicking the current engine's row dismisses preview instead of switching.
assert.match(app, /if \(kind === cur\) \{ chpCancelEnginePreview\(\); return; \}/);
// Async catalog loads are superseded by newer option/cancel actions.
assert.ok(app.includes("if (chpEnginePreview !== kind) return;"), "stale preview catalog load must not overwrite newer state");
// Document-level delegation must scope clicks to the live pop and respect disabled.
assert.ok(app.includes('e.target.closest("[data-engine-menu-toggle]")') && app.includes("pop.contains(engToggle)"), "trigger clicks must be delegated and pop-scoped");
assert.ok(app.includes('e.target.closest("[data-engine-opt]")') && app.includes("pop.contains(engOpt)"), "option clicks must be delegated and pop-scoped");
assert.ok(app.includes("chpSetEngineMenuOpen(false);") && app.includes('chpChooseEngine(engOpt.dataset.engineOpt || "")'), "choosing a row must close the list then enter the preview/confirm flow");
assert.ok(app.includes("if (chpEngineMenuKey(e)) return;"), "pop keydown must route dropdown keys first");
assert.ok(app.includes("queueMicrotask(() => { if (chpOpen) renderCollieHeadPop(); })"), "outside-click menu close must defer its render so the same click can activate an underlying action");
assert.ok(app.includes('e.target.closest("[data-engine-confirm]")') && app.includes("!engConfirm.disabled"), "confirm delegation must respect disabled state");
assert.ok(app.includes('e.target.closest("[data-engine-cancel]")') && app.includes("!engCancel.disabled"), "cancel delegation must respect disabled state");
// Focus/scroll preservation across wholesale re-renders covers every new control.
assert.ok(app.includes('data-preview-model="${chpCssEsc(activeEl.dataset.previewModel)}"'), "focus restore must cover preview model rows");
assert.ok(app.includes('activeSel = "[data-engine-menu-toggle]"'), "focus restore must cover the engine trigger");
assert.ok(app.includes('data-engine-opt="${chpCssEsc(activeEl.dataset.engineOpt)}"'), "focus restore must cover engine option rows");
assert.ok(app.includes('activeSel = "[data-engine-confirm]"') && app.includes('activeSel = "[data-engine-cancel]"'), "focus restore must cover confirm/cancel");
// Success path: bilingual toast + settings adoption + catalog cache invalidation.
assert.ok(app.includes('tx("collie.head.engineSwitched"'), "success must show the bilingual engine-switched toast key");
assert.ok(app.includes("chpModelsInfo = null;") && app.includes('ensureChpEngines(true)'), "after switch the model catalog cache and engine list must refresh");
// The long-badge compaction class is driven by the locale-aware width estimate.
assert.ok(app.includes('class="pop-head${longBadge ? " is-long-badge" : ""}"'), "pop-head must receive is-long-badge for wide badges");
assert.ok(app.includes('class="pop-state-badge-txt"'), "badge text must be wrapped for ellipsis guarding");

// ─── 3. CSS: opacity-only thinking pulse (#collie-head-dot) avoiding WebKit transform layer glitch ───
assert.match(
  css,
  /@keyframes chp-head-dot-breathe\s*\{[\s\S]*?opacity:\s*1;[\s\S]*?opacity:\s*\.28;/,
  "must define pure-opacity chp-head-dot-breathe keyframes without transform",
);
const breatheIdx = css.indexOf("@keyframes chp-head-dot-breathe");
const breatheBlock = css.slice(breatheIdx, css.indexOf("}\n", breatheIdx) + 1);
assert.equal(/transform|rotate|scale/.test(breatheBlock), false, "chp-head-dot-breathe must not use transform/rotate/scale");
assert.match(
  css,
  /#collie-head-btn \.dot\.sm\.working,\s*#collie-head-btn \.dot\.sm\.starting\s*\{[^}]*width:\s*7px;[^}]*height:\s*7px;[^}]*background:\s*var\(--fg\);[^}]*border-radius:\s*50%;/,
  "header thinking dot must render as a fixed-size monochrome dot",
);
assert.match(
  css,
  /#collie-head-btn \.dot\.sm\.working::after,\s*#collie-head-btn \.dot\.sm\.starting::after\s*\{\s*content:\s*none;\s*animation:\s*none;\s*\}/,
  "header thinking dot must disable inherited rotating ::after pseudo-element",
);
assert.ok(
  /@media \(prefers-reduced-motion: no-preference\) \{[^@]*#collie-head-btn \.dot\.sm\.working,\s*#collie-head-btn \.dot\.sm\.starting\s*\{\s*animation:\s*chp-head-dot-breathe 1\.6s ease-in-out infinite;\s*\}/.test(css),
  "header dot pulse must only animate under prefers-reduced-motion: no-preference",
);
assert.ok(css.includes(".chp-pop .pop-state-badge .dot.sm.working"), "pop badge must get the same thinking dot treatment");
assert.match(
  css,
  /\.chp-pop \.pop-state-badge \.dot\.sm\.working::after,\s*\.chp-pop \.pop-state-badge \.dot\.sm\.starting::after\s*\{\s*content:\s*none;\s*animation:\s*none;\s*\}/,
  "pop badge thinking dot must disable inherited rotating ::after pseudo-element",
);
assert.match(
  css,
  /\.chp-pop \.pop-state-badge \.dot\.sm\.working,\s*\.chp-pop \.pop-state-badge \.dot\.sm\.starting\s*\{\s*animation:\s*chp-head-dot-breathe 1\.6s ease-in-out infinite;/,
  "pop badge thinking dot must reuse the shared opacity-only pulse",
);
// The global .dot.working composite must remain untouched for sidebar/crew surfaces.
assert.match(
  css,
  /\.dot\.working, \.dot\.starting \{ box-shadow: inset 0 0 0 1\.5px var\(--fg\); \}/,
  "global .dot.working rule must stay as-is (header override is scoped)",
);
assert.ok(css.includes("contain: strict; animation: spin .9s linear infinite;"), "global spinner must keep its original strict-contain spin");

// ─── 4. CSS: minimal dropdown + confirm bar + fit/overflow guards ────────
for (const sel of [
  ".chp-pop .pop-id-engine.chp-engine-dd",
  ".chp-eng-trigger",
  ".chp-eng-trigger-name",
  ".chp-eng-caret",
  ".chp-eng-menu",
  "@keyframes chp-eng-menu-in",
  ".chp-eng-opt",
  ".chp-eng-opt-name",
  ".chp-eng-check",
  ".chp-eng-opt.is-current .chp-eng-check",
  ".chp-eng-opt.is-preview",
  ".chp-eng-confirm",
  ".chp-eng-confirm-title",
  ".chp-eng-confirm-warn",
  ".chp-eng-confirm-err",
  ".chp-eng-confirm-acts",
  ".chp-eng-confirm-primary",
  ".chp-pop .pop-head.is-long-badge .chp-eng-trigger",
  ".chp-pop .pop-state-badge-txt",
]) {
  assert.ok(css.includes(sel), "CSS missing selector " + sel);
}
assert.match(
  css,
  /\.chp-pop\s*\{[^}]*width:\s*min\(336px, calc\(100vw - 24px\)\);/,
  "pop width must stay 336px for the head cluster + dropdown",
);
// Strict left-edge alignment: trigger label glyph edge must sit on the
// .pop-id-name ("Collie") edge: -4px margin-left paired with 4px padding-left.
assert.match(
  css,
  /\.chp-eng-trigger\s*\{[^}]*margin-left:\s*-4px;[^}]*padding:\s*2px 6px 2px 4px;/,
  "trigger must use the -4px margin / 4px left-padding alignment trick",
);
// The vertical list must be an in-pop absolute panel (no nested popover)
// with a bounded height and internal scroll so 10+ engines never overflow.
assert.match(
  css,
  /\.chp-eng-menu\s*\{[^}]*position:\s*absolute;[^}]*top:\s*calc\(100% \+ 6px\);[^}]*min-width:\s*168px;[^}]*max-width:\s*min\(248px, calc\(100vw - 56px\)\);[^}]*max-height:\s*min\(224px, 42vh\);[^}]*overflow-y:\s*auto;/,
  "menu must be an absolute bounded scrolling vertical panel",
);
// Rows stack full-width with no wrapping: 5+ engines cannot crowd or wrap.
assert.match(
  css,
  /\.chp-eng-opt\s*\{[^}]*display:\s*flex;[^}]*width:\s*100%;[^}]*white-space:\s*nowrap;/,
  "engine rows must be full-width flex rows with nowrap labels",
);
// Entrance motion is GPU-only (opacity/transform) and disabled for reduced motion.
const menuKeyframes = css.slice(css.indexOf("@keyframes chp-eng-menu-in"), css.indexOf("}", css.indexOf("@keyframes chp-eng-menu-in")) + 1);
assert.ok(menuKeyframes.includes("opacity") && menuKeyframes.includes("transform"), "menu entrance must animate opacity/transform");
assert.ok(!/width|height|left|top|margin/.test(menuKeyframes.replace(/transform[^;]*/g, "")), "menu keyframes must not animate layout properties");
assert.ok(/@media \(prefers-reduced-motion: reduce\)[^@]*\.chp-eng-menu\s*\{\s*animation:\s*none;\s*\}/.test(css), "menu animation must be disabled under reduced motion");
assert.ok(
  css.includes("@media (max-width: 430px) {\n  .chp-pop { width: calc(100vw - 24px); max-height: min(440px, calc(var(--vh, 100dvh) - 24px)); }"),
  "phone media query must keep the full-viewport pop width",
);

// ─── 5. i18n dictionaries: all keys bilingual with placeholder parity ────
function loadI18n() {
  const storage = new Map();
  const doc = {
    documentElement: { lang: "", dataset: {}, setAttribute() {}, getAttribute() { return null; } },
    title: "Collie",
    querySelectorAll: () => [],
    querySelector: () => null,
    getElementById: () => null,
  };
  const win = {
    navigator: { language: "zh-CN", languages: ["zh-CN"] },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    document: doc,
    addEventListener() {},
    dispatchEvent() {},
    console, Math, Date, JSON, Set, Map, RegExp, Object, Array, String, Number, Boolean, Error,
    Intl: { DateTimeFormat: function () { return { resolvedOptions: () => ({ locale: "zh-CN" }) }; } },
  };
  win.window = win;
  win.globalThis = win;
  vm.runInNewContext(i18nSrc, win, { filename: "web/i18n.js" });
  return win.CollieI18n;
}
const I = loadI18n();
for (const k of NEW_KEYS) {
  assert.ok(Object.prototype.hasOwnProperty.call(I.D.zh, k), "missing zh key " + k);
  assert.ok(Object.prototype.hasOwnProperty.call(I.D.en, k), "missing en key " + k);
  assert.ok(typeof I.D.zh[k] === "string" && I.D.zh[k].length > 0, "zh key empty: " + k);
  assert.ok(typeof I.D.en[k] === "string" && I.D.en[k].length > 0, "en key empty: " + k);
  const zp = [...I.D.zh[k].matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();
  const ep = [...I.D.en[k].matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();
  assert.deepEqual(zp, ep, "placeholder mismatch for " + k);
}
assert.equal(I.D.zh["collie.head.engineSwitchConfirm"], WARN_ZH);
assert.ok(
  I.D.en["collie.head.engineSwitchConfirm"].includes("hands over and restarts a new session")
    && I.D.en["collie.head.engineSwitchConfirm"].includes("memory is kept automatically"),
  "en warning must convey handover/restart + memory preservation",
);
assert.ok(I.D.zh["collie.head.enginePreviewTitle"].includes("{engine}"), "preview title must parameterize engine");
assert.ok(I.D.en["collie.head.enginePreviewTitle"].includes("{engine}"), "en preview title must parameterize engine");
assert.ok(I.D.zh["collie.head.engineTriggerAria"].includes("{engine}"), "trigger aria zh must parameterize current engine");
assert.ok(I.D.en["collie.head.engineTriggerAria"].includes("{engine}"), "trigger aria en must parameterize current engine");

// ─── 6. Runtime table tests of the extracted dropdown renderer ───────────
// This is the contract-level coverage for the task's required cases:
// 5 engines must all render as stacked rows without pill-style overflow,
// a single engine must be the static non-interactive label, and opening the
// list produces the option markup whose click is wired to the preview +
// handover-confirm flow asserted in section 2/1.
const ddMarker = /@@ENGINE_DROPDOWN_START@@([\s\S]*?)@@ENGINE_DROPDOWN_END@@/;
const ddMatch = app.match(ddMarker);
assert.ok(ddMatch, "engine dropdown helper block must be extractable");
const ddSandbox = {
  esc: function (s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;").replace(/'/g, "&#39;");
  },
};
vm.createContext(ddSandbox);
vm.runInContext(ddMatch[1] + "\n;this.__dd = chpEngineDropdownHtml;", ddSandbox);
const dd = ddSandbox.__dd;
assert.strictEqual(typeof dd, "function", "chpEngineDropdownHtml must be a function");

const three = [
  { kind: "claude", label: "Claude" },
  { kind: "codex", label: "Codex" },
  { kind: "antigravity", label: "Antigravity" },
];
const five = [
  { kind: "claude", label: "Claude" },
  { kind: "codex", label: "Codex" },
  { kind: "antigravity", label: "Antigravity" },
  { kind: "cursor", label: "Cursor" },
  { kind: "doubao", label: "豆包" },
];

// 0 engines (first load / API failure) -> static secondary text, no control.
const h0 = dd({ engines: [], cur: "claude", open: true, staticText: "引擎 · Claude" });
assert.ok(h0.indexOf("chp-engine-static") !== -1, "0 engines must render the static slot");
assert.ok(h0.indexOf("引擎 · Claude") !== -1, "static text must be rendered");
assert.ok(h0.indexOf("data-engine-menu-toggle") === -1, "0 engines must not render a trigger");
assert.ok(h0.indexOf("chp-eng-menu") === -1, "0 engines must not render a menu");

// 1 engine -> static label with no caret and no click target even if open=true.
const h1 = dd({ engines: [three[2]], cur: "antigravity", open: true, staticText: "引擎 · Antigravity" });
assert.ok(h1.indexOf("chp-engine-static") !== -1, "single engine must degrade to the static label");
assert.ok(h1.indexOf("引擎 · Antigravity") !== -1, "single-engine static text must name the engine");
assert.ok(h1.indexOf("chp-eng-caret") === -1, "single engine must not show the caret");
assert.ok(h1.indexOf("data-engine-menu-toggle") === -1, "single engine must not be interactive");
assert.ok(h1.indexOf("chp-eng-check") === -1, "static state must not render the list check");

// 3 engines closed -> aligned lightweight trigger only; list not in DOM.
const hc = dd({ engines: three, cur: "antigravity", open: false, triggerName: "Antigravity", triggerAria: "切换引擎（当前：Antigravity）", ariaLabel: "切换 Collie 引擎", staticText: "引擎 · Antigravity" });
assert.ok(hc.indexOf('class="pop-id-engine chp-engine-dd" data-engine-dd') !== -1, "multi-engine slot must be the dropdown wrapper");
assert.ok(hc.indexOf('data-engine-menu-toggle') !== -1, "must render the trigger button");
assert.ok(hc.indexOf('aria-expanded="false"') !== -1, "closed trigger must expose aria-expanded=false");
assert.ok(hc.indexOf('aria-haspopup="listbox"') !== -1, "trigger must declare a listbox popup");
assert.ok(hc.indexOf("chp-eng-caret") !== -1, "trigger must carry the tiny caret");
assert.ok(hc.indexOf('class="chp-eng-trigger-name">Antigravity<') !== -1, "trigger must show the current engine name");
assert.ok(hc.indexOf('id="chp-engine-menu"') === -1, "closed menu must not be rendered");
assert.ok(hc.indexOf("chp-eng-pill") === -1, "dropdown output must never contain pill classes");

// 3 engines open -> vertical list, exactly one current row with the ✓.
const ho = dd({ engines: three, cur: "antigravity", open: true, triggerName: "Antigravity", ariaLabel: "Switch Collie engine" });
assert.ok(ho.indexOf('aria-expanded="true"') !== -1, "open trigger must expose aria-expanded=true");
assert.ok(ho.indexOf('role="listbox"') !== -1, "menu must have listbox role");
assert.strictEqual((ho.match(/data-engine-opt=/g) || []).length, 3, "open menu must render all 3 rows");
assert.strictEqual((ho.match(/class="chp-eng-opt is-current"/g) || []).length, 1, "exactly one current row");
assert.ok(ho.indexOf('data-engine-opt="antigravity"') !== -1, "current engine row must be keyed");
const curIdx = ho.indexOf('data-engine-opt="antigravity"');
const curRow = ho.slice(Math.max(0, curIdx - 260), curIdx + 320);
assert.ok(curRow.indexOf('aria-selected="true"') !== -1, "current row must be aria-selected=true");
assert.ok(curRow.indexOf("chp-eng-check") !== -1, "current row must carry the check glyph");
assert.ok(ho.indexOf('data-engine-opt="claude"') !== -1 && ho.indexOf('data-engine-opt="codex"') !== -1, "the other engines must be listed");
assert.strictEqual((ho.match(/role="option"/g) || []).length, 3, "each row must be an option");

// 5 engines (future Cursor / 豆包 / Pi ...) -> all rows stack, one check,
// preview target marked amber without moving the current check.
const h5 = dd({ engines: five, cur: "claude", preview: "cursor", open: true, triggerName: "Claude", ariaLabel: "Switch Collie engine" });
assert.strictEqual((h5.match(/data-engine-opt=/g) || []).length, 5, "all 5 engines must render rows");
assert.strictEqual((h5.match(/class="chp-eng-opt is-current"/g) || []).length, 1, "exactly one current row among 5");
assert.ok(h5.indexOf('class="chp-eng-opt is-preview"') !== -1, "preview target row must carry is-preview");
assert.ok(h5.indexOf('data-engine-opt="doubao"') !== -1 && h5.indexOf("豆包") !== -1, "fifth CJK engine must render");
assert.strictEqual((h5.match(/role="option"/g) || []).length, 5, "all 5 rows must be options");
const cur5Idx = h5.indexOf('data-engine-opt="claude"');
assert.ok(h5.slice(cur5Idx, cur5Idx + 300).indexOf("chp-eng-check") !== -1, "the live engine keeps the ✓ at 5-engine scale");

// API-supplied labels are escaped (defense in depth for the mock/future kinds).
const hx = dd({ engines: [{ kind: "x", label: "<img src=x onerror=1>" }, { kind: "y", label: "Y" }], cur: "y", open: true, triggerName: "Y" });
assert.ok(hx.indexOf("&lt;img src=x onerror=1&gt;") !== -1, "engine labels must be HTML-escaped");
assert.ok(hx.indexOf("<img src=x") === -1, "raw markup must not survive into the slot");

// ─── 7. Go route + handler wiring (backend contract unchanged) ───────────
assert.ok(apiGo.includes('api("GET /api/super/engines", s.superRouterEngines)'), "superapi must register GET /api/super/engines");
assert.ok(apiGo.includes('api("POST /api/super/router/engine", s.superSwitchRouterEngine)'), "superapi must register POST /api/super/router/engine");
assert.ok(engGo.includes("func (s *Server) superRouterEngines"), "engine_switch.go must implement superRouterEngines");
assert.ok(engGo.includes("func (s *Server) superSwitchRouterEngine"), "engine_switch.go must implement superSwitchRouterEngine");
assert.ok(engGo.includes('var routerEngineWebKinds = []string{"claude", "codex", "antigravity", "cursor"}'), "router engine web kinds must include claude/codex/antigravity/cursor");
assert.ok(app.includes('cursor: "Cursor"'), "CHP_ENGINE_SHORT must include Cursor");
assert.ok(app.includes('["cursor", "Cursor", "cursor"]'), "settingsRouterKindOptsHTML must include Cursor");
assert.ok(app.includes('k === "claude" || k === "codex" || k === "antigravity" || k === "cursor"'), "onbWebKind must allow cursor");
for (const code of ["invalid_engine", "confirm_required", "engine_not_installed", "handover_in_progress", "router_busy", "hub_updating", "router_down", "handover_failed"]) {
  assert.ok(engGo.includes('"' + code + '"'), "engine_switch.go must emit error code " + code);
}
assert.ok(srvGo.includes("engineLookup func(binName string) string"), "Server must carry the injectable engineLookup seam");
// The shared handover error mapper must be used by both the legacy handover route and the new switch.
assert.ok(apiGo.includes("writeHandoverError(w, err)"), "legacy superHandover must reuse writeHandoverError");

console.log("engine dropdown contract ok (" + NEW_KEYS.length + " i18n keys, extracted renderer cases 0/1/3/5, ring + routes)");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("engine switch frontend contract failed: %v\n%s", err, string(out))
	}
	t.Logf("%s", strings.TrimSpace(string(out)))
}
