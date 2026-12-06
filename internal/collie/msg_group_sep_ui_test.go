package collie

import (
	"path/filepath"
	"testing"
)

// TestWebMsgGroupSepSplitRules locks the consecutive-Collie grouping contract
// for the main timeline (web/app.js + web/app.css):
//   - adjacent Collie messages within 10 minutes (same sender avatar, with no
//     intervening human message, visible event, date/time/unread separator)
//     ALWAYS group into .say.cont (including cross-topic replies, quoted bars,
//     decision cards, and source badges) so only the first message shows the
//     Collie avatar;
//   - subsequent consecutive Collie rows hide the duplicate avatar while keeping
//     identical left gutter alignment for body text and quote bars, separated by
//     clean whitespace only (no divider line) with breathing room;
//   - gaps > 10 minutes, non-Collie rows, and peer-note sender switches start a
//     fresh group with a visible avatar.
//
// The pure helper is extracted from its marked block in app.js and table-tested
// in Node, mirroring the DOM-harness pattern in v0294_ui_test.go.
func TestWebMsgGroupSepSplitRules(t *testing.T) {
	t.Parallel()
	requireNode(t)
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

// 2) Static CSS contracts: same-run cont rhythm and the trailing gap after a
//    message stay pure whitespace (no divider line); the row itself stays
//    frameless. Intra-message prose→receipt spacing (6px) stays tighter than
//    same-run continuation (32px) < human→Collie (34px) < Collie→human/new group (40px),
//    and stays scoped to #v-collie.
assert.ok(
  cssSrc.indexOf(".msg.assistant > :has(+ :is(.reply-receipt, .reply-receipt-wrap, .inplace-receipts)) { margin-bottom: 6px; }") !== -1,
  "intra-message prose→receipt margin must tighten to 6px so receipt groups closely with its message",
);
assert.ok(cssSrc.indexOf("#v-collie .thread > .say.cont { margin-top: calc(32px - var(--thread-gap)); }") !== -1, "cont boundary must be scoped to #v-collie with a calibrated 32px effective gap");
assert.ok(!/(?:^|\n)\.thread > \.say\.cont\s*\{/.test(cssSrc), ".thread > .say.cont must not leak outside #v-collie scope");
assert.ok(cssSrc.indexOf(".say.cont { margin-top: calc(36px - var(--thread-gap)); }") === -1, "inverted 36px cont rhythm must be gone");
assert.ok(cssSrc.indexOf(".say.cont { margin-top: calc(38px - var(--thread-gap)); }") === -1, "non-cont breathing gap belongs to the sibling rule, not the cont rule");
assert.ok(cssSrc.indexOf(".say.cont { margin-top: calc(20px - var(--thread-gap)); }") === -1, "old cramped 20px cont rhythm must be gone");
assert.ok(cssSrc.indexOf(".say.cont { margin-top: calc(22px - var(--thread-gap)); }") === -1, "old 22px cont rhythm must be gone");
assert.ok(cssSrc.indexOf(".say.cont { margin-top: calc(10px - var(--thread-gap)); }") === -1, "old 10px cont rhythm must be gone");
assert.ok(
  cssSrc.indexOf("#v-collie .thread > .mine + .say:not(.working-row) { margin-top: calc(34px - var(--thread-gap)); }") !== -1,
  "human→Collie turn must keep a 34px effective gap below .mine .msg-acts",
);
assert.ok(
  cssSrc.indexOf("#v-collie .thread > .say:not(.working-row) + .say:not(.cont):not(.working-row),") !== -1
  && cssSrc.indexOf("#v-collie .thread > .say:not(.working-row) + .mine { margin-top: calc(40px - var(--thread-gap)); }") !== -1,
  "next message row after a Collie reply must keep a 40px effective band below the floating action bar (wider than 32px cont)",
);
const contGapMatch = cssSrc.match(/#v-collie \.thread > \.say\.cont \{ margin-top: calc\((\d+)px - var\(--thread-gap\)\); \}/);
const humanTurnMatch = cssSrc.match(/#v-collie \.thread > \.mine \+ \.say:not\(\.working-row\) \{ margin-top: calc\((\d+)px - var\(--thread-gap\)\); \}/);
const turnGapMatch = cssSrc.match(/#v-collie \.thread > \.say:not\(\.working-row\) \+ \.mine \{ margin-top: calc\((\d+)px - var\(--thread-gap\)\); \}/);
assert.ok(contGapMatch && humanTurnMatch && turnGapMatch, "must parse cont, human→Collie, and Collie→human gap values");
assert.ok(Number(contGapMatch[1]) >= 30 && Number(contGapMatch[1]) <= 34, "cont gap must stay in 30-34px, got " + contGapMatch[1]);
assert.ok(Number(humanTurnMatch[1]) >= 32 && Number(humanTurnMatch[1]) <= 36, "human→Collie gap must stay in 32-36px, got " + humanTurnMatch[1]);
assert.ok(Number(turnGapMatch[1]) >= 38 && Number(turnGapMatch[1]) <= 42, "turn gap must stay in 38-42px, got " + turnGapMatch[1]);
assert.ok(Number(contGapMatch[1]) < Number(turnGapMatch[1]), "speaker turn gap must exceed same-run continuation gap");
assert.ok(cssSrc.indexOf(".say.cont .avatar { border-color: transparent; background: none; visibility: hidden; }") !== -1, ".say.cont .avatar must keep grid gutter while hiding duplicate avatar");
assert.ok(cssSrc.indexOf("#v-collie .thread > .say.cont::after") === -1, "consecutive Collie rows must not draw a 1px hairline divider");
assert.ok(!/\.say\.cont::after/.test(cssSrc), "no .say.cont::after hover/transition divider rules may remain");
// Unread and day separators are distinct affordances and must survive untouched.
assert.ok(cssSrc.indexOf(".unread-sep") !== -1, "unread separator styles must remain");
assert.ok(cssSrc.indexOf(".day-sep") !== -1, "day separator styles must remain");

// 2a) Spacing calibration: consecutive human bubbles stay tighter than Collie continuations
//     (30px < 32px) while clearing the 26px floating .mine .msg-acts bar and 20px corner paw;
//     quoted/pinned/source-badged consecutive human rows use the full 34px band so hover actions
//     never collide with .re; time separator keeps 10px below its line on desktop and mobile.
assert.ok(cssSrc.indexOf("#super-thread > .mine + .mine { margin-top: calc(30px - var(--thread-gap)); }") !== -1, "consecutive .mine bubbles must keep a 30px effective gap to clear .mine .msg-acts and corner paw");
assert.ok(
  cssSrc.indexOf("#super-thread > .mine + .mine:is(.has-quote, .is-pinned, :has(> .re, > .pin-ind, > .src-badge)) { margin-top: calc(34px - var(--thread-gap)); }") !== -1,
  "consecutive .mine with top quote/pin/source header must keep a 34px effective gap so hover .msg-acts never overlaps .re",
);
assert.ok(cssSrc.indexOf("#super-thread > .mine + .mine { margin-top: calc(12px - var(--thread-gap)); }") === -1, "old cramped 12px .mine + .mine gap that collided with .msg-acts/.re must be gone");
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
const plainPrev = { role: "collie", key: "c1", at: T0, re: null, senderKey: "collie", hasDecisionCard: false, threadRoot: "" };
const plainCur = (over) => Object.assign({ role: "collie", key: "c2", at: T0 + 20000, re: null, senderKey: "collie", hasDecisionCard: false, quoteVisible: false, threadRoot: "" }, over || {});
const cases = [
  { name: "plain same-run supplements join", prev: plainPrev, cur: plainCur(), join: true, reason: "same-run" },
  { name: "current --opt/--check decision card still groups consecutive Collie avatar", prev: plainPrev, cur: plainCur({ hasDecisionCard: true }), join: true, reason: "same-run" },
  { name: "previous decision card still groups consecutive Collie avatar", prev: Object.assign({}, plainPrev, { hasDecisionCard: true }), cur: plainCur(), join: true, reason: "same-run" },
  { name: "rendered quote bar on later consecutive Collie row still groups", prev: plainPrev, cur: plainCur({ re: { entry: "u9" }, quoteVisible: true }), join: true, reason: "same-run" },
  { name: "cross-topic / different reply_to entry targets still group", prev: Object.assign({}, plainPrev, { re: { entry: "u1" } }), cur: plainCur({ re: { entry: "u2" } }), join: true, reason: "same-run" },
  { name: "different worker reply targets still group", prev: Object.assign({}, plainPrev, { re: { worker: "worker-a" } }), cur: plainCur({ re: { worker: "worker-b" } }), join: true, reason: "same-run" },
  { name: "source badge on consecutive Collie row still groups", prev: plainPrev, cur: plainCur({ hasSourceBadge: true }), join: true, reason: "same-run" },
  { name: "previous row ending a multi-message thread still groups consecutive Collie", prev: Object.assign({}, plainPrev, { threadRoot: "t1" }), cur: plainCur(), join: true, reason: "same-run" },
  { name: "consecutive rows inside same multi-message thread join", prev: Object.assign({}, plainPrev, { threadRoot: "t1" }), cur: plainCur({ threadRoot: "t1" }), join: true, reason: "same-run" },
  { name: "gap beyond 10 minutes splits", prev: plainPrev, cur: plainCur({ at: T0 + 11 * 60000 }), join: false, reason: "time-gap" },
  { name: "gap exactly 10 minutes stays grouped", prev: plainPrev, cur: plainCur({ at: T0 + 10 * 60000 }), join: true, reason: "same-run" },
  { name: "peer-note avatar switch splits from Collie", prev: plainPrev, cur: plainCur({ senderKey: "peer:pal-1" }), join: false, reason: "sender-change" },
  { name: "Collie reply after peer-note restores Collie avatar", prev: Object.assign({}, plainPrev, { senderKey: "peer:pal-1" }), cur: plainCur({ senderKey: "collie" }), join: false, reason: "sender-change" },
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
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("msg-group-sep UI contract checks failed: %v\n%s", err, string(out))
	}
}
