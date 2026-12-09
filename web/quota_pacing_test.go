package web

import "testing"

func TestQuotaPacingCalculationAndRendering(t *testing.T) {
	t.Parallel()

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const now = Date.parse("2027-01-15T12:00:00Z");
const minute = 60_000;
const day = 1440;
const dateAt = minutes => new Date(now + minutes * minute).toISOString();
const win = (minutes, left, percent, extra = {}) => ({
  duration_mins: minutes, resets_at: dateAt(left), remaining_pct: percent, ...extra
});
class FixedDate extends Date {
  static now() { return now; }
}
const body = {};
const pop = { showPopover() {}, hidePopover() {}, matches: selector => selector === ":popover-open" };
const doc = { querySelector: selector => selector === "#qp-body" ? body : selector === "#quota-popover" ? pop : null };
const context = vm.createContext({ window: {}, document: doc, Date: FixedDate });
vm.runInContext(fs.readFileSync("i18n.js", "utf8"), context);
context.window.CollieI18n.setLang("en", { persist: false, notify: false });
vm.runInContext(fs.readFileSync("quota.js", "utf8"), context);
const quota = context.window.__collieQuota;
const pace = window => quota.quotaPacing(window, now);

for (const invalid of [
  null, undefined, "bad", 42,
  win(0, 30, 50), win(-1, 30, 50), win("300", 30, 50),
  win(300, 0, 50), win(300, -1, 50), win(300, 301, 50),
  win(300, 30, 50, { resets_at: undefined }),
  win(300, 30, 50, { resets_at: "not a date" }),
  win(300, 30, NaN), win(300, 30, null), win(300, 30, "50"),
]) assert.equal(pace(invalid), null);

// Basic expected/delta/daily calculations
assert.equal(pace(win(300, 300, 100)).expected, 100);
assert.equal(pace(win(300, 300, 100)).expectedPct, 100);
assert.equal(pace(win(300, 300, 100)).delta, 0);
assert.equal(pace(win(300, 150, 10)).delta, -40);
assert.equal(pace(win(300, 150, 85)).delta, 35);
assert.equal(pace(win(300, 150, 95, { over: true })).delta, -50);
assert.equal(pace(win(300, 150, -5)).delta, -50);
assert.equal(pace(win(300, 0.01, 1)).daily, null);
assert.equal(pace(win(15, 3, 25)).expected, 20);
assert.equal(pace(win(15, 3, 25)).delta, 5);
assert.equal(pace(win(7 * day, day, 12)).daily, 12);
assert.equal(pace(win(7 * day, day - 1, 12)).daily, null);
assert.equal(pace(win(30 * day, 4 * day, 60)).daily, 15);

// Rounded expected comparison, no -0, and ±2% on-pace tolerance band
const halfPoint = pace(win(200, 99, 50)); // expected = 49.5 -> expectedPct = 50
assert.equal(halfPoint.expectedPct, 50);
assert.ok(Object.is(halfPoint.delta, 0));

const nearZeroNeg = pace(win(200, 100, 49.6)); // Math.round(49.6) = 50 -> 0 (not -0)
assert.ok(Object.is(nearZeroNeg.delta, 0));

assert.equal(pace(win(275, 137.5, 50)).delta, 0);
assert.equal(pace(win(200, 100, 48)).delta, 0);  // -2 pp within ±2% tolerance
assert.equal(pace(win(200, 100, 52)).delta, 0);  // +2 pp within ±2% tolerance
assert.equal(pace(win(200, 100, 47)).delta, -3); // -3 pp outside tolerance
assert.equal(pace(win(200, 100, 53)).delta, 3);  // +3 pp outside tolerance

const agent = {
  kind: "codex", name: "Codex", status: "ok", updated_at: dateAt(0),
  pools: [{ windows: [
    win(300, 150, 25, { label: "Five-hour window" }),
    win(7 * day, 4 * day, 80, { label: "Seven-day window" }),
    win(200, 100, 51, { label: "On pace window" }),
    win(300, 150, 90, { label: "Unknown duration", duration_mins: undefined }),
    win(300, 150, 0, { label: "Zero remaining" }),
    win(300, 150, 15, { label: "Over limit with nonzero pct", over: true }),
    win(300, 150, 0.4, { label: "Rounds to zero" }),
  ] }],
};
const output = snapshot => {
  quota.onEvent({ updated_at: dateAt(0), agents: [agent], ...snapshot });
  return body.innerHTML;
};

const html = output({});
// Only the 3 active, non-exhausted windows with duration_mins render a tick mark
assert.equal((html.match(/class="qm-pace-mark"/g) || []).length, 3);
assert.equal((html.match(/<progress /g) || []).length, 7);

// Quiet popover: no solid band, no always-on pacing text line, no has-pacing wrap override
assert.doesNotMatch(html, /qm-pace-band/);
assert.doesNotMatch(html, /qm-pace-text/);
assert.doesNotMatch(html, /has-pacing/);
assert.doesNotMatch(html, /aria-describedby=/);

// Exact pace, expected %, and daily budget live in hover title tooltips
assert.match(html, /title="Faster than pace by 25 pp · Expected 50% left"/);
assert.match(html, /title="Slower than pace by 23 pp · Expected 57% left · 20% available\/day"/);
assert.match(html, /title="On pace · Expected 50% left"/);

// Exhausted windows (pct===0, over:true, or rounds to 0%) never render a tick mark or pacing title,
// and over:true keeps its reported pct consistently regardless of pacing state
const rowBlock = label => {
  const idx = html.indexOf(">" + label + "</span>");
  assert.ok(idx > 0, "missing row for " + label);
  const start = html.lastIndexOf('<div class="qm-row', idx);
  const nextRow = html.indexOf('<div class="qm-row', idx);
  const end = nextRow > 0 ? nextRow : html.indexOf('</section>', idx);
  return html.slice(start, end);
};
for (const exhaustedLabel of ["Zero remaining", "Over limit with nonzero pct", "Rounds to zero"]) {
  const block = rowBlock(exhaustedLabel);
  assert.doesNotMatch(block, /qm-pace-mark/);
  assert.doesNotMatch(block, /title="/);
}
const freshOverMatch = html.match(/id="qm-codex-6">Over limit with nonzero pct<\/span>[\s\S]*?<span class="qm-pct is-exhausted">(\d+)%<\/span>/);
assert.equal(freshOverMatch && freshOverMatch[1], "15");
const staleHtml = output({ agents: [{ ...agent, updated_at: dateAt(-11) }] });
const staleOverMatch = staleHtml.match(/id="qm-codex-6">Over limit with nonzero pct<\/span>[\s\S]*?<span class="qm-pct is-exhausted">(\d+)%<\/span>/);
assert.equal(staleOverMatch && staleOverMatch[1], "15");

// Freshness single source of truth: machine-level stale: true must NOT hide pacing on a fresh agent
assert.equal((output({ stale: true }).match(/class="qm-pace-mark"/g) || []).length, 3);
assert.equal(
  (output({ machines: [{ machine: "m1", online: true, stale: true, agents: [agent] }] }).match(/class="qm-pace-mark"/g) || []).length,
  3
);

// Agent-level staleness or offline machine hides pacing
assert.doesNotMatch(staleHtml, /qm-pace-mark/);
assert.doesNotMatch(output({ agents: [{ ...agent, stale: true }] }), /qm-pace-mark/);
assert.doesNotMatch(output({ machines: [{ machine: "offline", online: false, agents: [agent] }] }), /qm-pace-mark/);

// Chinese i18n tooltip formatting
context.window.CollieI18n.setLang("zh", { persist: false, notify: false });
const zhHtml = output({});
assert.match(zhHtml, /title="消耗偏快 25 个百分点 · 预期余量 50%"/);
assert.match(zhHtml, /title="消耗偏慢 23 个百分点 · 预期余量 57% · 日均可用 20%"/);
assert.match(zhHtml, /title="符合预期 · 预期余量 50%"/);
`
	if out, err := runNodeScript(t, ".", script); err != nil {
		t.Fatalf("quota pacing contract: %v\n%s", err, out)
	}
}
