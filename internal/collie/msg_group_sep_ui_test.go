package collie

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestWebMsgGroupSepSplitRules locks the consecutive-Collie grouping contract
// for the main timeline (web/app.js + web/app.css):
//   - different reply targets / a rendered quote bar force independent rows;
//   - decision cards (--opt options or --check) on either side force a split;
//   - a multi-message thread boundary on the previous row and the 10-minute
//     time window reuse the existing separation signals;
//   - only true same-run plain supplements keep the quiet .cont rail, which
//     must carry the wider-than-paragraph rhythm and the restrained hairline.
//
// The pure helper is extracted from its marked block in app.js and table-tested
// in Node, mirroring the DOM-harness pattern in v0294_ui_test.go.
func TestWebMsgGroupSepSplitRules(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();

// 1) Static contracts: the marked pure helper exists and is wired into the
//    timeline render loop; the old root-based predicate is gone.
assert.ok(appSrc.indexOf("@@MSG_GROUP_BOUNDARY_START@@") !== -1, "boundary start marker missing");
assert.ok(appSrc.indexOf("@@MSG_GROUP_BOUNDARY_END@@") !== -1, "boundary end marker missing");
assert.ok(appSrc.indexOf("function collieGroupBoundary(prev, cur)") !== -1, "collieGroupBoundary helper missing");
assert.ok(appSrc.indexOf("collieGroupBoundary(prevCollieInfo, curCollieInfo)") !== -1, "loop must call collieGroupBoundary");
assert.ok(appSrc.indexOf("quoteVisible: !!qi") !== -1, "current descriptor must carry rendered-quote visibility");
assert.ok(appSrc.indexOf("threadRoot: eThreadRoot") !== -1, "descriptors must carry multi-message thread boundary state");
assert.ok(appSrc.indexOf("prevCollieRoot") === -1, "old prevCollieRoot grouping state must be removed");
assert.ok(appSrc.indexOf("prevCollieHasEntry") === -1, "old prevCollieHasEntry grouping state must be removed");
// Avatar restoration contract: cont rows keep the empty quiet rail; every
// split row renders the Collie avatar image.
assert.ok(appSrc.indexOf("cont ? \"\" :") !== -1, "avatar must still be gated on cont");
assert.ok(appSrc.indexOf("<img src=\"/icon.svg\" alt=\"\">") !== -1, "avatar img markup must remain");

// 2) Static CSS contracts: same-run cont rhythm is wider than a paragraph and
//    gets a restrained theme-adaptive hairline; the row itself stays frameless.
assert.ok(cssSrc.indexOf(".thread > .say.cont { margin-top: calc(20px - var(--thread-gap)); }") !== -1, "cont boundary rhythm must be 20px effective");
assert.ok(cssSrc.indexOf(".thread > .say.cont { margin-top: calc(22px - var(--thread-gap)); }") === -1, "old 22px cont rhythm must be gone");
assert.ok(cssSrc.indexOf(".thread > .say.cont { margin-top: calc(10px - var(--thread-gap)); }") === -1, "old 10px cont rhythm must be gone");
assert.ok(cssSrc.indexOf("#v-collie .thread > .say.cont::after {") !== -1, "cont hairline rule missing");
const hairIdx = cssSrc.indexOf("#v-collie .thread > .say.cont::after {");
const hairBlock = cssSrc.slice(hairIdx, cssSrc.indexOf("}", hairIdx));
assert.ok(hairBlock.indexOf("top: -10px;") !== -1, "hairline must sit at the midpoint of the 20px rhythm");
assert.ok(hairBlock.indexOf("left: calc(var(--say-av, 26px) + var(--say-gap, 12px));") !== -1, "hairline must align to the message column");
assert.ok(hairBlock.indexOf("color-mix(in srgb, var(--line-2) 72%, var(--bg))") !== -1, "hairline must use a theme-adaptive restrained mix");
assert.ok(hairBlock.indexOf("pointer-events: none;") !== -1, "hairline must not intercept pointer events");

// 2a) Spacing calibration: consecutive human bubbles compress inside one burst,
//     and the time separator keeps 10px below its line on desktop and mobile.
assert.ok(cssSrc.indexOf("#super-thread > .mine + .mine { margin-top: calc(12px - var(--thread-gap)); }") !== -1, "consecutive .mine bubbles must compress to a 12px effective gap");
assert.ok(cssSrc.indexOf(".thread > .time-sep { margin: calc(18px - var(--thread-gap)) 0 calc(10px - var(--thread-gap)); }") !== -1, "time separator must keep 10px below its line (desktop and mobile)");
assert.ok(cssSrc.indexOf(".thread > .time-sep { margin: calc(18px - var(--thread-gap)) 0 6px; }") === -1, "old 6px time-sep bottom margin (34px effective) must be gone");

// 2b) Silent-ack tail: the paw row collapses its box smoothly instead of being
//     hard-hidden in one frame (runtime timing lives in silent_ack_test.go).
const collapseSel = ".working-row.say.is-ack-collapsing {";
assert.ok(cssSrc.indexOf(collapseSel) !== -1, "silent-ack collapse rule missing");
const collapseBlock = cssSrc.slice(cssSrc.indexOf(collapseSel), cssSrc.indexOf("}", cssSrc.indexOf(collapseSel)));
assert.ok(/height:\s*var\(--ack-collapse-h, auto\)/.test(collapseBlock), "collapse must start from the measured row height");
assert.ok(/overflow:\s*hidden/.test(collapseBlock), "collapse must clip the row while it shrinks");
for (const prop of ["height 200ms ease", "padding-top 200ms ease", "padding-bottom 200ms ease", "margin-top 200ms ease"]) {
  assert.ok(collapseBlock.indexOf(prop) !== -1, "collapse must transition " + prop);
}
const collapseEndSel = ".working-row.say.is-ack-collapsing.is-ack-collapsed {";
assert.ok(cssSrc.indexOf(collapseEndSel) !== -1, "collapse target rule missing");
const collapseEndBlock = cssSrc.slice(cssSrc.indexOf(collapseEndSel), cssSrc.indexOf("}", cssSrc.indexOf(collapseEndSel)));
for (const prop of ["height: 0;", "padding-top: 0;", "padding-bottom: 0;", "margin-top: 0;"]) {
  assert.ok(collapseEndBlock.indexOf(prop) !== -1, "collapse target must zero " + prop);
}
assert.ok(appSrc.indexOf("const SUPER_SILENT_ACK_COLLAPSE_MS = 200;") !== -1, "collapse duration constant must be 200ms");
assert.ok(appSrc.indexOf('wk.classList?.add("is-ack-collapsing");') !== -1, "leave timer must arm the smooth collapse");
assert.ok(appSrc.indexOf('wk.classList?.add("is-ack-collapsed");') !== -1, "leave timer must arm the collapse target");
assert.ok(
  !/wk\.classList\?\.remove\("is-ack-leaving", "is-ack-flash"\);\s*wk\.querySelector\?\.\("\.ack-paw"\)\?\.remove\?\.\(\);\s*wk\.hidden = true;/.test(appSrc),
  "silent-ack leave must no longer hard-hide the row in one frame",
);
const cssNoComments = cssSrc.replace(/\/\*[\s\S]*?\*\//g, "");
const ruleRe = /([^{}]+)\{([^{}]*)\}/g;
let rm;
while ((rm = ruleRe.exec(cssNoComments)) !== null) {
  const sel = rm[1];
  const body = rm[2];
  if (sel.indexOf("say.cont") !== -1 && sel.indexOf("::") === -1 && sel.indexOf(".avatar") === -1) {
    assert.ok(body.indexOf("background") === -1, ".say.cont row must not paint a background box: " + sel.trim());
    assert.ok(body.indexOf("border") === -1, ".say.cont row must not paint a border box: " + sel.trim());
  }
}

// 3) Runtime table tests of the extracted pure helper.
const markerRe = /@@MSG_GROUP_BOUNDARY_START@@([\s\S]*?)@@MSG_GROUP_BOUNDARY_END@@/;
const mm = appSrc.match(markerRe);
assert.ok(mm, "boundary helper block must be extractable");
const sandbox = {};
vm.createContext(sandbox);
vm.runInContext(mm[1] + "\n;this.__b = { collieGroupBoundary: collieGroupBoundary, collieQuoteTargetKey: collieQuoteTargetKey, collieEntryHasDecisionCard: collieEntryHasDecisionCard, COLLIE_CONT_MAX_GAP_MS: COLLIE_CONT_MAX_GAP_MS };", sandbox);
const B = sandbox.__b;
assert.strictEqual(B.COLLIE_CONT_MAX_GAP_MS, 10 * 60 * 1000, "window must reuse the existing 10-minute threshold");

const T0 = 1000000000000;
const plainPrev = { role: "collie", key: "c1", at: T0, re: null, hasDecisionCard: false, threadRoot: "" };
const plainCur = (over) => Object.assign({ role: "collie", key: "c2", at: T0 + 20000, re: null, hasDecisionCard: false, quoteVisible: false, threadRoot: "" }, over || {});
const cases = [
  { name: "plain same-run supplements join", prev: plainPrev, cur: plainCur(), join: true, reason: "same-run" },
  { name: "current --opt/--check decision card splits", prev: plainPrev, cur: plainCur({ hasDecisionCard: true }), join: false, reason: "decision-card-current" },
  { name: "previous decision card splits", prev: Object.assign({}, plainPrev, { hasDecisionCard: true }), cur: plainCur(), join: false, reason: "decision-card-prev" },
  { name: "rendered quote bar on later row splits", prev: plainPrev, cur: plainCur({ re: { entry: "u9" }, quoteVisible: true }), join: false, reason: "quote-bar" },
  { name: "different reply_to entry targets split", prev: Object.assign({}, plainPrev, { re: { entry: "u1" } }), cur: plainCur({ re: { entry: "u2" } }), join: false, reason: "reply-target" },
  { name: "different worker reply targets split", prev: Object.assign({}, plainPrev, { re: { worker: "worker-a" } }), cur: plainCur({ re: { worker: "worker-b" } }), join: false, reason: "reply-target" },
  { name: "new quote anchor with no previous anchor splits", prev: plainPrev, cur: plainCur({ re: { who: "Reviewer", text: "a quoted line" } }), join: false, reason: "reply-target" },
  { name: "same reply target without visible bar stays same-run", prev: Object.assign({}, plainPrev, { re: { entry: "u1" } }), cur: plainCur({ re: { entry: "u1" } }), join: true, reason: "same-run" },
  { name: "suppressed self-quote of previous Collie stays grouped", prev: plainPrev, cur: plainCur({ re: { entry: "c1" } }), join: true, reason: "same-run" },
  { name: "visible self-quote bar splits", prev: plainPrev, cur: plainCur({ re: { entry: "c1" }, quoteVisible: true }), join: false, reason: "quote-bar" },
  { name: "gap beyond 10 minutes splits", prev: plainPrev, cur: plainCur({ at: T0 + 11 * 60000 }), join: false, reason: "time-gap" },
  { name: "gap exactly 10 minutes stays grouped", prev: plainPrev, cur: plainCur({ at: T0 + 10 * 60000 }), join: true, reason: "same-run" },
  { name: "previous row ending a multi-message thread splits", prev: Object.assign({}, plainPrev, { threadRoot: "t1" }), cur: plainCur(), join: false, reason: "thread-boundary" },
  { name: "consecutive rows inside same multi-message thread join", prev: Object.assign({}, plainPrev, { threadRoot: "t1" }), cur: plainCur({ threadRoot: "t1" }), join: true, reason: "same-run" },
  { name: "non-consecutive previous user splits", prev: { role: "user", key: "u0", at: T0 }, cur: plainCur(), join: false, reason: "not-consecutive" },
  { name: "current non-collie splits", prev: plainPrev, cur: { role: "user", key: "u2", at: T0 + 20000 }, join: false, reason: "not-collie" },
  { name: "missing previous descriptor splits", prev: null, cur: plainCur(), join: false, reason: "not-consecutive" },
  { name: "missing current descriptor splits", prev: plainPrev, cur: null, join: false, reason: "not-collie" },
];
for (const c of cases) {
  const r = B.collieGroupBoundary(c.prev, c.cur);
  assert.strictEqual(r.join, c.join, c.name + " (join): got " + JSON.stringify(r));
  assert.strictEqual(r.reason, c.reason, c.name + " (reason): got " + r.reason);
}

// 4) Decision-card detector mirrors the loop field contract.
assert.strictEqual(B.collieEntryHasDecisionCard({ role: "collie", options: ["A", "B"] }), true, "options array is a card");
assert.strictEqual(B.collieEntryHasDecisionCard({ role: "collie", options: [] }), false, "empty options is not a card");
assert.strictEqual(B.collieEntryHasDecisionCard({ role: "collie", check: true }), true, "check flag is a card");
assert.strictEqual(B.collieEntryHasDecisionCard({ role: "user", options: ["A"] }), false, "user entries never count");
assert.strictEqual(B.collieEntryHasDecisionCard(null), false, "null entry is safe");

// 5) Quote target key normalization.
assert.strictEqual(B.collieQuoteTargetKey({ entry: "e1" }), "entry:e1");
assert.strictEqual(B.collieQuoteTargetKey({ worker: "w1" }), "worker:w1");
assert.strictEqual(B.collieQuoteTargetKey({ who: "Ada", text: "hello" }), "quote:Ada|hello");
assert.strictEqual(B.collieQuoteTargetKey(null), "");

console.log("msg-group-sep contract checks passed: " + cases.length + " boundary cases");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("msg-group-sep UI contract checks failed: %v\n%s", err, string(out))
	}
}
