package collie

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mustWriteFileWithMod(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if !mod.IsZero() {
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
}

func routineTriggers(sp *Super, from string) []*Trigger {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	var out []*Trigger
	for _, t := range sp.st.Triggers {
		if from == "" || t.From == from {
			out = append(out, t)
		}
	}
	return out
}

func TestRoutinesSettingsAPIAndBackwardsCompat(t *testing.T) {
	t.Parallel()
	sp, db, call := newPendingTestEnv(t)

	// 1) GET /api/super/settings on fresh DB exposes all 4 official routines enabled with defaults,
	//    while zero-value Settings{}.effectiveRoutines() still treats nil pointers as disabled.
	{
		zm, zw, zs, zp := (Settings{}).effectiveRoutines()
		if zm.Enabled || zw.Enabled || zs.Enabled || zp.Enabled {
			t.Fatalf("nil routine pointers must remain disabled in effectiveRoutines(): mb=%+v wr=%+v sf=%+v pc=%+v", zm, zw, zs, zp)
		}
		if zp.IntervalHours != 4 {
			t.Fatalf("nil proactive_checkin fallback interval = %d, want 4", zp.IntervalHours)
		}
	}
	rec := call("GET", "/api/super/settings", nil)
	if rec.Code != 200 {
		t.Fatalf("GET /api/super/settings = %d: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Settings Settings `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Settings.MorningBrief == nil || !got.Settings.MorningBrief.Enabled || got.Settings.MorningBrief.At != "09:00" || got.Settings.MorningBrief.Day != "" {
		t.Fatalf("default morning_brief = %+v, want enabled 09:00", got.Settings.MorningBrief)
	}
	if got.Settings.WeeklyReview == nil || !got.Settings.WeeklyReview.Enabled || got.Settings.WeeklyReview.Day != "mon" || got.Settings.WeeklyReview.At != "09:00" {
		t.Fatalf("default weekly_review = %+v, want enabled mon 09:00", got.Settings.WeeklyReview)
	}
	if got.Settings.StaleFollow == nil || !got.Settings.StaleFollow.Enabled || got.Settings.StaleFollow.At != "17:30" || got.Settings.StaleFollow.Day != "" {
		t.Fatalf("default stale_follow = %+v, want enabled 17:30", got.Settings.StaleFollow)
	}
	if got.Settings.ProactiveCheckin == nil || !got.Settings.ProactiveCheckin.Enabled ||
		got.Settings.ProactiveCheckin.StartAt != "09:00" || got.Settings.ProactiveCheckin.EndAt != "22:00" ||
		got.Settings.ProactiveCheckin.IntervalHours != 4 || got.Settings.ProactiveCheckin.Prompt != "" {
		t.Fatalf("default proactive_checkin = %+v, want enabled 09:00-22:00 every 4h", got.Settings.ProactiveCheckin)
	}

	// 2) POST /api/super/settings saves and normalizes custom schedules (including malformed fallbacks).
	savePayload := map[string]any{
		"settings": map[string]any{
			"router_kind":   "claude",
			"worker_kind":   "claude",
			"worker_cwd":    "~",
			"notify_level":  "quiet",
			"reply_chars":   200,
			"morning_brief": map[string]any{"enabled": true, "at": "8:05", "day": "sun"},
			"weekly_review": map[string]any{"enabled": true, "day": "FRI", "at": "10:15"},
			"stale_follow":  map[string]any{"enabled": true, "at": "99:99"},
			"proactive_checkin": map[string]any{
				"enabled":        true,
				"start_at":       "8:30",
				"end_at":         "21:45",
				"interval_hours": 2,
				"prompt":         "  Focus on ready OKR items and release blockers.  ",
			},
		},
	}
	rec = call("POST", "/api/super/settings", savePayload)
	if rec.Code != 200 {
		t.Fatalf("POST /api/super/settings = %d: %s", rec.Code, rec.Body.String())
	}
	var saved struct {
		Settings Settings `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.Settings.MorningBrief.Enabled || saved.Settings.MorningBrief.At != "08:05" || saved.Settings.MorningBrief.Day != "" {
		t.Fatalf("saved morning_brief = %+v, want enabled 08:05 (no day)", saved.Settings.MorningBrief)
	}
	if !saved.Settings.WeeklyReview.Enabled || saved.Settings.WeeklyReview.Day != "fri" || saved.Settings.WeeklyReview.At != "10:15" {
		t.Fatalf("saved weekly_review = %+v, want enabled fri 10:15", saved.Settings.WeeklyReview)
	}
	if !saved.Settings.StaleFollow.Enabled || saved.Settings.StaleFollow.At != "17:30" {
		t.Fatalf("saved stale_follow = %+v, want enabled fallback 17:30", saved.Settings.StaleFollow)
	}
	if !saved.Settings.ProactiveCheckin.Enabled || saved.Settings.ProactiveCheckin.StartAt != "08:30" ||
		saved.Settings.ProactiveCheckin.EndAt != "21:45" || saved.Settings.ProactiveCheckin.IntervalHours != 2 ||
		saved.Settings.ProactiveCheckin.Prompt != "Focus on ready OKR items and release blockers." {
		t.Fatalf("saved proactive_checkin = %+v", saved.Settings.ProactiveCheckin)
	}

	// 2b) Inverted daytime window or out-of-range interval falls back safely to defaults.
	invalidWindowPayload := map[string]any{
		"settings": map[string]any{
			"router_kind":  "claude",
			"worker_kind":  "claude",
			"worker_cwd":   "~",
			"notify_level": "quiet",
			"reply_chars":  200,
			"proactive_checkin": map[string]any{
				"enabled":        true,
				"start_at":       "22:00",
				"end_at":         "09:00",
				"interval_hours": 99,
				"prompt":         "Focus on ready OKR items and release blockers.",
			},
		},
	}
	rec = call("POST", "/api/super/settings", invalidWindowPayload)
	if rec.Code != 200 {
		t.Fatalf("invalid window POST = %d: %s", rec.Code, rec.Body.String())
	}
	var afterInvalid struct {
		Settings Settings `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &afterInvalid); err != nil {
		t.Fatal(err)
	}
	if !afterInvalid.Settings.ProactiveCheckin.Enabled ||
		afterInvalid.Settings.ProactiveCheckin.StartAt != "09:00" ||
		afterInvalid.Settings.ProactiveCheckin.EndAt != "22:00" ||
		afterInvalid.Settings.ProactiveCheckin.IntervalHours != 4 {
		t.Fatalf("inverted proactive_checkin = %+v, want fallback 09:00-22:00 every 4h", afterInvalid.Settings.ProactiveCheckin)
	}

	// Restore custom proactive_checkin before legacy client test.
	if rec = call("POST", "/api/super/settings", savePayload); rec.Code != 200 {
		t.Fatalf("restore savePayload = %d", rec.Code)
	}

	// 3) Backwards compatibility: older client omitting routine fields must preserve saved configs.
	legacyPayload := map[string]any{
		"settings": map[string]any{
			"router_kind":  "claude",
			"worker_kind":  "claude",
			"worker_cwd":   "~",
			"notify_level": "normal",
			"reply_chars":  240,
			"dream_at":     "03:30",
		},
	}
	rec = call("POST", "/api/super/settings", legacyPayload)
	if rec.Code != 200 {
		t.Fatalf("legacy POST /api/super/settings = %d: %s", rec.Code, rec.Body.String())
	}
	var afterLegacy struct {
		Settings Settings `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &afterLegacy); err != nil {
		t.Fatal(err)
	}
	if !afterLegacy.Settings.MorningBrief.Enabled || afterLegacy.Settings.MorningBrief.At != "08:05" {
		t.Fatalf("legacy POST clobbered morning_brief: %+v", afterLegacy.Settings.MorningBrief)
	}
	if !afterLegacy.Settings.WeeklyReview.Enabled || afterLegacy.Settings.WeeklyReview.Day != "fri" {
		t.Fatalf("legacy POST clobbered weekly_review: %+v", afterLegacy.Settings.WeeklyReview)
	}
	if !afterLegacy.Settings.StaleFollow.Enabled || afterLegacy.Settings.StaleFollow.At != "17:30" {
		t.Fatalf("legacy POST clobbered stale_follow: %+v", afterLegacy.Settings.StaleFollow)
	}
	if !afterLegacy.Settings.ProactiveCheckin.Enabled || afterLegacy.Settings.ProactiveCheckin.StartAt != "08:30" ||
		afterLegacy.Settings.ProactiveCheckin.EndAt != "21:45" || afterLegacy.Settings.ProactiveCheckin.IntervalHours != 2 ||
		afterLegacy.Settings.ProactiveCheckin.Prompt != "Focus on ready OKR items and release blockers." {
		t.Fatalf("legacy POST clobbered proactive_checkin: %+v", afterLegacy.Settings.ProactiveCheckin)
	}

	// 4) Explicit disable persists across SQLite flush + reload.
	disablePayload := map[string]any{
		"settings": map[string]any{
			"router_kind":       "claude",
			"worker_kind":       "claude",
			"worker_cwd":        "~",
			"notify_level":      "normal",
			"reply_chars":       240,
			"morning_brief":     map[string]any{"enabled": false, "at": "08:05"},
			"proactive_checkin": map[string]any{"enabled": false, "start_at": "08:30", "end_at": "21:45", "interval_hours": 2, "prompt": "Focus on ready OKR items and release blockers."},
		},
	}
	if rec = call("POST", "/api/super/settings", disablePayload); rec.Code != 200 {
		t.Fatalf("disable POST = %d", rec.Code)
	}
	sp.flush()
	reloaded, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	mb, wr, sf, pc := reloaded.Settings.effectiveRoutines()
	if mb.Enabled || mb.At != "08:05" {
		t.Fatalf("reloaded morning_brief = %+v, want disabled 08:05", mb)
	}
	if !wr.Enabled || wr.Day != "fri" || wr.At != "10:15" {
		t.Fatalf("reloaded weekly_review = %+v, want enabled fri 10:15", wr)
	}
	if !sf.Enabled || sf.At != "17:30" {
		t.Fatalf("reloaded stale_follow = %+v, want enabled 17:30", sf)
	}
	if pc.Enabled || pc.StartAt != "08:30" || pc.EndAt != "21:45" || pc.IntervalHours != 2 || pc.Prompt != "Focus on ready OKR items and release blockers." {
		t.Fatalf("reloaded proactive_checkin = %+v, want disabled 08:30-21:45 every 2h", pc)
	}
}

func TestMorningBriefZeroTokenGateSignalsAndDedup(t *testing.T) {
	t.Parallel()
	loc := time.FixedZone("CST", 8*3600)
	sp, db, _ := newPendingTestEnv(t)

	// Explicitly disabled: even with open tasks at 09:05, must do nothing.
	sp.mu.Lock()
	sp.st.Settings.MorningBrief = &RoutineConfig{Enabled: false, At: "09:00"}
	sp.st.Settings.WeeklyReview = &RoutineConfig{Enabled: false, Day: "mon", At: "09:00"}
	sp.st.Settings.StaleFollow = &RoutineConfig{Enabled: false, At: "17:30"}
	sp.st.Settings.ProactiveCheckin = &RoutineConfig{Enabled: false, StartAt: "09:00", EndAt: "22:00", IntervalHours: 4}
	sp.mu.Unlock()
	day1 := time.Date(2026, 11, 23, 9, 5, 0, 0, loc)
	taskPath := filepath.Join(sp.memDir(), "tasks", "release-v1.md")
	mustWriteFileWithMod(t, taskPath, "# Release v1\n- finish checks\n", day1.Add(-2*time.Hour))
	sp.checkRoutinesAt(context.Background(), day1, nil, false)
	if ts := routineTriggers(sp, "routine:morning_brief"); len(ts) != 0 {
		t.Fatalf("disabled morning_brief unexpectedly triggered: %+v", ts)
	}

	// Enable morning_brief at 09:00, remove open task -> empty state must silently skip (0 tokens).
	_ = os.Remove(taskPath)
	sp.mu.Lock()
	sp.st.Settings.MorningBrief = &RoutineConfig{Enabled: true, At: "09:00"}
	sp.mu.Unlock()

	// Before scheduled minute (08:59): not evaluated yet.
	sp.checkRoutinesAt(context.Background(), time.Date(2026, 11, 23, 8, 59, 0, 0, loc), nil, false)
	if rs := sp.loadRoutineState(routineMorningBrief); rs.Date != "" {
		t.Fatalf("evaluated before scheduled time: %+v", rs)
	}

	// Past catchup window (12:01 = >3h after 09:00): does not fire.
	sp.checkRoutinesAt(context.Background(), time.Date(2026, 11, 23, 12, 1, 0, 0, loc), nil, false)
	if rs := sp.loadRoutineState(routineMorningBrief); rs.Date != "" {
		t.Fatalf("evaluated past catchup window: %+v", rs)
	}

	// At 09:01 with zero signals: silently skip and record date so it does not re-check today.
	sp.checkRoutinesAt(context.Background(), time.Date(2026, 11, 23, 9, 1, 0, 0, loc), nil, false)
	if ts := routineTriggers(sp, "routine:morning_brief"); len(ts) != 0 {
		t.Fatalf("empty state triggered morning_brief: %+v", ts)
	}
	if rs := sp.loadRoutineState(routineMorningBrief); rs.Date != "2026-11-23" || rs.Outcome != "skipped" {
		t.Fatalf("expected skipped state for 2026-11-23, got %+v", rs)
	}

	// Even if a task is created later on the same day (09:30), same-day dedup holds.
	mustWriteFileWithMod(t, taskPath, "# Release v1\n- open item\n", time.Date(2026, 11, 23, 9, 20, 0, 0, loc))
	sp.checkRoutinesAt(context.Background(), time.Date(2026, 11, 23, 9, 30, 0, 0, loc), nil, false)
	if ts := routineTriggers(sp, "routine:morning_brief"); len(ts) != 0 {
		t.Fatalf("same-day dedup failed after skip: %+v", ts)
	}

	// Day 2 (2026-11-24 09:05): signal (a) open task triggers morning brief once,
	// including today's scheduled custom timer and upgraded 4-part prompt rules.
	day2 := time.Date(2026, 11, 24, 9, 5, 0, 0, loc)
	sp.mu.Lock()
	sp.st.Timers = append(sp.st.Timers, &Timer{
		ID: "tm1", Spec: "daily 14:00", Text: "检查构建与回归进度", Enabled: true,
		NextRun: time.Date(2026, 11, 24, 14, 0, 0, 0, loc),
	})
	sp.mu.Unlock()
	// Defer while dreaming; do not skip or lose the day's run.
	sp.mu.Lock()
	sp.dream = &dreamRun{at: day2.Add(-5 * time.Minute)}
	sp.mu.Unlock()
	sp.checkRoutinesAt(context.Background(), day2, nil, false)
	if ts := routineTriggers(sp, "routine:morning_brief"); len(ts) != 0 {
		t.Fatalf("triggered while dreaming: %+v", ts)
	}
	sp.mu.Lock()
	sp.dream = nil
	sp.mu.Unlock()

	sp.checkRoutinesAt(context.Background(), day2.Add(time.Minute), nil, false)
	ts := routineTriggers(sp, "routine:morning_brief")
	if len(ts) != 1 {
		t.Fatalf("day2 open task triggers = %d, want 1", len(ts))
	}
	for _, want := range []string{
		"release-v1.md", "reply",
		"memory/notes/*.md", "memory/tasks/done/", "memory/messages.md",
		"Anti-duplicate `--opt` rule", "14:00 检查构建与回归进度",
	} {
		if !strings.Contains(ts[0].Text, want) {
			t.Fatalf("morning brief trigger missing %q:\n%s", want, ts[0].Text)
		}
	}
	if ts[0].Source != "system" || ts[0].Thread != mainThread || strings.Contains(ts[0].Text, "5 行以内") {
		t.Fatalf("unexpected morning brief trigger: %+v", ts[0])
	}
	// Calling again same day (even after simulated Hub restart with fresh in-memory cache) must NOT double-fire.
	sp.flush()
	st2, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	restarted := &Super{s: sp.s, db: db, dir: sp.dir, st: st2, subs: map[chan struct{}]bool{}}
	restarted.checkRoutinesAt(context.Background(), day2.Add(15*time.Minute), nil, false)
	if got := routineTriggers(restarted, "routine:morning_brief"); len(got) != 1 {
		t.Fatalf("same-day dedup failed after restart: len=%d, want 1", len(got))
	}

	// Day 3 (2026-11-25 09:05): simulate Day 2's own morning brief reply at Day 2 09:06:20,
	// with open task removed and NO user/worker activity -> anti-self-echo must skip (0 tokens).
	_ = os.Remove(taskPath)
	sp.mu.Lock()
	sp.st.Timers = nil
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread,
		Text: "早安，昨晚进展汇总…", At: day2.Add(time.Minute + 20*time.Second),
	})
	sp.mu.Unlock()
	day3 := time.Date(2026, 11, 25, 9, 5, 0, 0, loc)
	sp.checkRoutinesAt(context.Background(), day3, nil, false)
	if got := routineTriggers(sp, "routine:morning_brief"); len(got) != 1 {
		t.Fatalf("self-echo caused unwanted morning brief on day3: len=%d", len(got))
	}
	if rs := sp.loadRoutineState(routineMorningBrief); rs.Date != "2026-11-25" || rs.Outcome != "skipped" {
		t.Fatalf("expected day3 skipped, got %+v", rs)
	}

	// Day 4 (2026-11-26 09:05): signal (b) recent 24h worker report triggers morning brief.
	day4 := time.Date(2026, 11, 26, 9, 5, 0, 0, loc)
	sp.mu.Lock()
	sp.st.Workers["nightly-bench"] = &Worker{
		Name: "nightly-bench", Label: "压测回归", Status: "done", Ended: true,
		CreatedAt: day4.Add(-8 * time.Hour), ReportAt: day4.Add(-7 * time.Hour),
	}
	sp.mu.Unlock()
	sp.checkRoutinesAt(context.Background(), day4, nil, false)
	if got := routineTriggers(sp, "routine:morning_brief"); len(got) != 2 {
		t.Fatalf("day4 worker report triggers = %d, want 2", len(got))
	} else if !strings.Contains(got[1].Text, "nightly-bench") {
		t.Fatalf("day4 trigger missing worker hint: %s", got[1].Text)
	}

	// Day 5 (2026-11-27 09:05): clean dream journal (negated anomaly) must silently skip.
	day5 := time.Date(2026, 11, 27, 9, 5, 0, 0, loc)
	sp.mu.Lock()
	sp.st.Workers = map[string]*Worker{}
	sp.mu.Unlock()
	dreamsDir := filepath.Join(sp.routerDir(), "dreams")
	mustWriteFileWithMod(t, filepath.Join(dreamsDir, "2026-11-27-0400.md"),
		"精简了 instructions.md，归档 1 个已完成任务。\n\n- 巡检临时目录一切正常，未发现环境异常。\n",
		day5.Add(-5*time.Hour))
	sp.checkRoutinesAt(context.Background(), day5, nil, false)
	if got := routineTriggers(sp, "routine:morning_brief"); len(got) != 2 {
		t.Fatalf("clean dream journal falsely triggered morning brief: len=%d", len(got))
	}

	// Day 6 (2026-11-28 09:05): signal (c) dream journal with environment anomaly triggers!
	day6 := time.Date(2026, 11, 28, 9, 5, 0, 0, loc)
	mustWriteFileWithMod(t, filepath.Join(dreamsDir, "2026-11-28-0400.md"),
		"整理了近期笔记并巡检运行环境。\n\n- 环境异常：工作盘剩余空间不足 8%，存在 3 个孤儿临时目录待关注。\n",
		day6.Add(-5*time.Hour))
	sp.checkRoutinesAt(context.Background(), day6, nil, false)
	if got := routineTriggers(sp, "routine:morning_brief"); len(got) != 3 {
		t.Fatalf("anomaly dream journal did not trigger morning brief: len=%d", len(got))
	} else if !strings.Contains(got[2].Text, "dreams/2026-11-28-0400.md") || !strings.Contains(got[2].Text, "环境异常") {
		t.Fatalf("day6 trigger missing dream anomaly detail: %s", got[2].Text)
	}
}

func TestWeeklyReviewZeroTokenGateAndWeekday(t *testing.T) {
	t.Parallel()
	loc := time.FixedZone("CST", 8*3600)
	sp, _, _ := newPendingTestEnv(t)
	sp.mu.Lock()
	sp.st.Settings.WeeklyReview = &RoutineConfig{Enabled: true, Day: "wed", At: "09:30"}
	sp.mu.Unlock()

	// Tuesday 09:35: wrong weekday -> does not evaluate.
	tue := time.Date(2026, 11, 24, 9, 35, 0, 0, loc)
	mustWriteFileWithMod(t, filepath.Join(sp.memDir(), "tasks", "done", "ship-api.md"), "# Ship API\nDone.\n", tue.Add(-24*time.Hour))
	sp.checkRoutinesAt(context.Background(), tue, nil, false)
	if got := routineTriggers(sp, "routine:weekly_review"); len(got) != 0 {
		t.Fatalf("weekly_review fired on wrong weekday: %+v", got)
	}

	// Wednesday 09:35 with only an old done task (>7d) and a fresh open task (1d): silently skip (0 tokens).
	wed1 := time.Date(2026, 11, 25, 9, 35, 0, 0, loc)
	_ = os.Remove(filepath.Join(sp.memDir(), "tasks", "done", "ship-api.md"))
	mustWriteFileWithMod(t, filepath.Join(sp.memDir(), "tasks", "done", "ancient.md"), "# Old\nDone.\n", wed1.Add(-10*24*time.Hour))
	mustWriteFileWithMod(t, filepath.Join(sp.memDir(), "tasks", "fresh.md"), "# Fresh\nIn progress.\n", wed1.Add(-24*time.Hour))
	sp.checkRoutinesAt(context.Background(), wed1, nil, false)
	if got := routineTriggers(sp, "routine:weekly_review"); len(got) != 0 {
		t.Fatalf("weekly_review fired without recent done or >3d hanging task: %+v", got)
	}
	if rs := sp.loadRoutineState(routineWeeklyReview); rs.Date != "2026-11-25" || rs.Outcome != "skipped" {
		t.Fatalf("expected skipped state for wed1, got %+v", rs)
	}

	// Next Wednesday: recent done task (<7d) triggers weekly review!
	wed2 := time.Date(2026, 12, 2, 9, 35, 0, 0, loc)
	mustWriteFileWithMod(t, filepath.Join(sp.memDir(), "tasks", "done", "ship-search.md"), "# Ship Search\nMerged.\n", wed2.Add(-2*24*time.Hour))
	sp.checkRoutinesAt(context.Background(), wed2, nil, false)
	if got := routineTriggers(sp, "routine:weekly_review"); len(got) != 1 {
		t.Fatalf("wed2 recent done task triggers = %d, want 1", len(got))
	} else {
		for _, want := range []string{"ship-search.md", "Skill", "memory/notes/*.md", ">7 days idle", "never duplicate pending buttons"} {
			if !strings.Contains(got[0].Text, want) {
				t.Fatalf("weekly_review prompt missing %q:\n%s", want, got[0].Text)
			}
		}
	}

	// Next Wednesday: no recent done, but open task untouched >3 days triggers weekly review!
	wed3 := time.Date(2026, 12, 9, 9, 35, 0, 0, loc)
	_ = os.Remove(filepath.Join(sp.memDir(), "tasks", "done", "ship-search.md"))
	mustWriteFileWithMod(t, filepath.Join(sp.memDir(), "tasks", "stale-migration.md"), "# Migration\nBlocked.\n", wed3.Add(-5*24*time.Hour))
	sp.checkRoutinesAt(context.Background(), wed3, nil, false)
	if got := routineTriggers(sp, "routine:weekly_review"); len(got) != 2 {
		t.Fatalf("wed3 >3d hanging task triggers = %d, want 2", len(got))
	} else if !strings.Contains(got[1].Text, "stale-migration.md") {
		t.Fatalf("wed3 trigger missing hanging task: %s", got[1].Text)
	}
}

func TestStaleFollowZeroTokenGateAndWeekdays(t *testing.T) {
	t.Parallel()
	loc := time.FixedZone("CST", 8*3600)
	sp, _, _ := newPendingTestEnv(t)
	sp.mu.Lock()
	sp.st.Settings.StaleFollow = &RoutineConfig{Enabled: true, At: "17:30"}
	sp.mu.Unlock()

	// Seed a stale pending option (>24h) to verify weekend is strictly skipped.
	sat := time.Date(2026, 11, 28, 17, 35, 0, 0, loc)
	sp.mu.Lock()
	staleOpt := &Entry{
		ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread,
		Text: "要合并这个 PR 吗？", Options: []string{"合并", "先等等"},
		At: sat.Add(-30 * time.Hour),
	}
	sp.st.Entries = append(sp.st.Entries, staleOpt)
	sp.mu.Unlock()

	sp.checkRoutinesAt(context.Background(), sat, nil, false)
	sp.checkRoutinesAt(context.Background(), sat.AddDate(0, 0, 1), nil, false) // Sunday
	if got := routineTriggers(sp, "routine:stale_follow"); len(got) != 0 {
		t.Fatalf("stale_follow fired on weekend: %+v", got)
	}

	// Monday 17:35: resolve old pending item and add fresh ones (<24h option, <48h task) -> silent skip!
	mon := time.Date(2026, 11, 30, 17, 35, 0, 0, loc)
	sp.mu.Lock()
	sp.st.Dismissed[staleOpt.ID] = true
	freshOpt := &Entry{
		ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread,
		Text: "刚问的选项", Options: []string{"好", "不用"},
		At: mon.Add(-3 * time.Hour),
	}
	sp.st.Entries = append(sp.st.Entries, freshOpt)
	sp.mu.Unlock()
	mustWriteFileWithMod(t, filepath.Join(sp.memDir(), "tasks", "active-work.md"), "# Active\nMoving.\n", mon.Add(-12*time.Hour))

	sp.checkRoutinesAt(context.Background(), mon, nil, false)
	if got := routineTriggers(sp, "routine:stale_follow"); len(got) != 0 {
		t.Fatalf("stale_follow fired for fresh items: %+v", got)
	}
	if rs := sp.loadRoutineState(routineStaleFollow); rs.Date != "2026-11-30" || rs.Outcome != "skipped" {
		t.Fatalf("expected skipped state for mon, got %+v", rs)
	}

	// Tuesday 17:35: freshOpt is now 27h old (>24h) -> fires with one-tap options guidance!
	tue := time.Date(2026, 12, 1, 17, 35, 0, 0, loc)
	sp.checkRoutinesAt(context.Background(), tue, nil, false)
	if got := routineTriggers(sp, "routine:stale_follow"); len(got) != 1 {
		t.Fatalf("tue stale pending triggers = %d, want 1", len(got))
	} else {
		for _, want := range []string{freshOpt.ID, "--opt", "reply", "Anti-duplicate `--opt` rule", "do NOT attach duplicate `--opt` buttons"} {
			if !strings.Contains(got[0].Text, want) {
				t.Fatalf("stale_follow trigger missing %q:\n%s", want, got[0].Text)
			}
		}
		if strings.Contains(got[0].Text, `--opt "继续" --opt "延到明天" --opt "关掉"`) {
			t.Fatalf("stale_follow trigger should not hardcode rigid 3-button template:\n%s", got[0].Text)
		}
	}

	// Wednesday 17:35: dismiss pending item, active-work.md is now 60h untouched (>48h) -> fires!
	wed := time.Date(2026, 12, 2, 17, 35, 0, 0, loc)
	sp.mu.Lock()
	sp.st.Dismissed[freshOpt.ID] = true
	sp.mu.Unlock()
	sp.checkRoutinesAt(context.Background(), wed, nil, false)
	if got := routineTriggers(sp, "routine:stale_follow"); len(got) != 2 {
		t.Fatalf("wed >48h stale task triggers = %d, want 2", len(got))
	} else if !strings.Contains(got[1].Text, "active-work.md") {
		t.Fatalf("wed trigger missing stale task name: %s", got[1].Text)
	}
}

func TestMorningWeeklySameSlotMergeAndDedup(t *testing.T) {
	t.Parallel()
	loc := time.FixedZone("CST", 8*3600)

	// 1) Same day & same clock (Mon 09:00), both enabled & both gates fire ->
	//    merged into ONE single routine:morning_weekly trigger, both marked triggered,
	//    restart does not double-fire, and Tuesday's morning anti-self-echo still holds.
	t.Run("both_fire_merged_into_single_trigger", func(t *testing.T) {
		t.Parallel()
		sp, db, _ := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.st.Settings.MorningBrief = &RoutineConfig{Enabled: true, At: "09:00"}
		sp.st.Settings.WeeklyReview = &RoutineConfig{Enabled: true, Day: "mon", At: "09:00"}
		sp.st.Entries = append(sp.st.Entries, &Entry{
			ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread,
			Text: "要不要切新方案？", Options: []string{"切", "维持现状"},
			At: time.Date(2026, 11, 22, 20, 0, 0, 0, loc),
		})
		sp.mu.Unlock()

		mon := time.Date(2026, 11, 23, 9, 5, 0, 0, loc)
		openTask := filepath.Join(sp.memDir(), "tasks", "long-track.md")
		doneTask := filepath.Join(sp.memDir(), "tasks", "done", "ship-index.md")
		mustWriteFileWithMod(t, openTask, "# Long Track\nWaiting on milestone 2.\n", mon.Add(-9*24*time.Hour))
		mustWriteFileWithMod(t, doneTask, "# Ship Index\nCompleted.\n", mon.Add(-2*24*time.Hour))

		sp.checkRoutinesAt(context.Background(), mon, nil, false)
		if got := routineTriggers(sp, "routine:morning_brief"); len(got) != 0 {
			t.Fatalf("expected 0 standalone morning_brief triggers when merged, got %d", len(got))
		}
		if got := routineTriggers(sp, "routine:weekly_review"); len(got) != 0 {
			t.Fatalf("expected 0 standalone weekly_review triggers when merged, got %d", len(got))
		}
		merged := routineTriggers(sp, "routine:morning_weekly")
		if len(merged) != 1 {
			t.Fatalf("merged routine:morning_weekly triggers = %d, want 1", len(merged))
		}
		for _, want := range []string{
			"Weekly Review + Morning Brief",
			"long-track.md", "ship-index.md",
			"do NOT send two separate messages",
			"Anti-duplicate `--opt` rule",
			"memory/notes/*.md", "memory/messages.md",
		} {
			if !strings.Contains(merged[0].Text, want) {
				t.Fatalf("merged trigger missing %q:\n%s", want, merged[0].Text)
			}
		}
		if rs := sp.loadRoutineState(routineMorningBrief); rs.Date != "2026-11-23" || rs.Outcome != "triggered" {
			t.Fatalf("morning_brief state = %+v, want triggered on 2026-11-23", rs)
		}
		if rs := sp.loadRoutineState(routineWeeklyReview); rs.Date != "2026-11-23" || rs.Outcome != "triggered" {
			t.Fatalf("weekly_review state = %+v, want triggered on 2026-11-23", rs)
		}

		// Simulated Hub restart same morning must NOT fire merged or individual triggers again.
		sp.flush()
		st2, err := loadState(db, sp.dir)
		if err != nil {
			t.Fatal(err)
		}
		restarted := &Super{s: sp.s, db: db, dir: sp.dir, st: st2, subs: map[chan struct{}]bool{}}
		restarted.checkRoutinesAt(context.Background(), mon.Add(20*time.Minute), nil, false)
		if len(routineTriggers(restarted, "")) != 1 {
			t.Fatalf("same-day restart fired extra routine trigger: total=%d", len(routineTriggers(restarted, "")))
		}

		// Tuesday 09:05: clear open/done tasks & add Monday's reply echo -> anti-self-echo must skip.
		_ = os.Remove(openTask)
		_ = os.Remove(doneTask)
		sp.mu.Lock()
		sp.st.Entries = append(sp.st.Entries, &Entry{
			ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread,
			Text: "周一综合周报与晨报…", At: mon.Add(30 * time.Second),
		})
		sp.mu.Unlock()
		tue := time.Date(2026, 11, 24, 9, 5, 0, 0, loc)
		sp.checkRoutinesAt(context.Background(), tue, nil, false)
		if got := routineTriggers(sp, "routine:morning_brief"); len(got) != 0 {
			t.Fatalf("tuesday anti-self-echo failed after monday merge: got %d", len(got))
		}
	})

	// 2) Same day & same clock, only morning fires (weekly gate silent) -> standalone morning_brief only.
	t.Run("same_slot_only_morning_fires", func(t *testing.T) {
		t.Parallel()
		sp, _, _ := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.st.Settings.MorningBrief = &RoutineConfig{Enabled: true, At: "09:00"}
		sp.st.Settings.WeeklyReview = &RoutineConfig{Enabled: true, Day: "mon", At: "09:00"}
		sp.mu.Unlock()
		mon := time.Date(2026, 11, 23, 9, 5, 0, 0, loc)
		// Fresh open task (12h old): triggers morning_brief, does NOT trigger weekly_review (<3d, no done).
		mustWriteFileWithMod(t, filepath.Join(sp.memDir(), "tasks", "fresh-task.md"), "# Fresh\nActive.\n", mon.Add(-12*time.Hour))

		sp.checkRoutinesAt(context.Background(), mon, nil, false)
		if len(routineTriggers(sp, "routine:morning_weekly")) != 0 {
			t.Fatalf("unexpected merged trigger when weekly gate was silent")
		}
		if len(routineTriggers(sp, "routine:morning_brief")) != 1 {
			t.Fatalf("expected 1 morning_brief trigger, got %d", len(routineTriggers(sp, "routine:morning_brief")))
		}
		if rs := sp.loadRoutineState(routineWeeklyReview); rs.Date != "2026-11-23" || rs.Outcome != "skipped" {
			t.Fatalf("expected weekly_review skipped, got %+v", rs)
		}
	})

	// 3) Same day & same clock, only weekly fires (recent 4-day-old done task, no 24h activity) -> standalone weekly_review only.
	t.Run("same_slot_only_weekly_fires", func(t *testing.T) {
		t.Parallel()
		sp, _, _ := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.st.Settings.MorningBrief = &RoutineConfig{Enabled: true, At: "09:00"}
		sp.st.Settings.WeeklyReview = &RoutineConfig{Enabled: true, Day: "mon", At: "09:00"}
		sp.mu.Unlock()
		mon := time.Date(2026, 11, 23, 9, 5, 0, 0, loc)
		mustWriteFileWithMod(t, filepath.Join(sp.memDir(), "tasks", "done", "midweek-done.md"), "# Done\nShipped.\n", mon.Add(-4*24*time.Hour))

		sp.checkRoutinesAt(context.Background(), mon, nil, false)
		if len(routineTriggers(sp, "routine:morning_weekly")) != 0 {
			t.Fatalf("unexpected merged trigger when morning gate was silent")
		}
		if len(routineTriggers(sp, "routine:weekly_review")) != 1 {
			t.Fatalf("expected 1 weekly_review trigger, got %d", len(routineTriggers(sp, "routine:weekly_review")))
		}
		if rs := sp.loadRoutineState(routineMorningBrief); rs.Date != "2026-11-23" || rs.Outcome != "skipped" {
			t.Fatalf("expected morning_brief skipped, got %+v", rs)
		}
	})

	// 4) Same day & same clock, neither fires -> 0 triggers, both skipped.
	t.Run("same_slot_neither_fires", func(t *testing.T) {
		t.Parallel()
		sp, _, _ := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.st.Settings.MorningBrief = &RoutineConfig{Enabled: true, At: "09:00"}
		sp.st.Settings.WeeklyReview = &RoutineConfig{Enabled: true, Day: "mon", At: "09:00"}
		sp.mu.Unlock()
		mon := time.Date(2026, 11, 23, 9, 5, 0, 0, loc)

		sp.checkRoutinesAt(context.Background(), mon, nil, false)
		if len(routineTriggers(sp, "")) != 0 {
			t.Fatalf("expected 0 triggers when both gates silent, got %d", len(routineTriggers(sp, "")))
		}
		if rs := sp.loadRoutineState(routineMorningBrief); rs.Outcome != "skipped" {
			t.Fatalf("morning_brief state = %+v, want skipped", rs)
		}
		if rs := sp.loadRoutineState(routineWeeklyReview); rs.Outcome != "skipped" {
			t.Fatalf("weekly_review state = %+v, want skipped", rs)
		}
	})

	// 5) Same day with DIFFERENT clocks (08:00 vs 10:00) -> fired independently, NOT merged.
	t.Run("different_clocks_stay_separate", func(t *testing.T) {
		t.Parallel()
		sp, _, _ := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.st.Settings.MorningBrief = &RoutineConfig{Enabled: true, At: "08:00"}
		sp.st.Settings.WeeklyReview = &RoutineConfig{Enabled: true, Day: "mon", At: "10:00"}
		sp.mu.Unlock()
		mon8 := time.Date(2026, 11, 23, 8, 5, 0, 0, loc)
		mon10 := time.Date(2026, 11, 23, 10, 5, 0, 0, loc)
		mustWriteFileWithMod(t, filepath.Join(sp.memDir(), "tasks", "steady.md"), "# Steady\nHanging.\n", mon8.Add(-5*24*time.Hour))

		sp.checkRoutinesAt(context.Background(), mon8, nil, false)
		sp.checkRoutinesAt(context.Background(), mon10, nil, false)
		if len(routineTriggers(sp, "routine:morning_weekly")) != 0 {
			t.Fatalf("different clocks must not merge")
		}
		if len(routineTriggers(sp, "routine:morning_brief")) != 1 || len(routineTriggers(sp, "routine:weekly_review")) != 1 {
			t.Fatalf("expected 1 morning_brief + 1 weekly_review, got morning=%d weekly=%d",
				len(routineTriggers(sp, "routine:morning_brief")), len(routineTriggers(sp, "routine:weekly_review")))
		}
	})
}

func TestProactiveCheckinWindowGateSilenceAndCustomPrompt(t *testing.T) {
	t.Parallel()
	loc := time.FixedZone("CST", 8*3600)
	sp, db, _ := newPendingTestEnv(t)

	okrPath := filepath.Join(sp.memDir(), "okr.md")
	day1 := time.Date(2026, 12, 3, 10, 0, 0, 0, loc)
	mustWriteFileWithMod(t, okrPath, "# Goals\n\n## O1 · Quality\n- `[ ]` **Ship mobile perf fix**：触发＝条件已就绪（索引合入后即可开工）。\n", day1.Add(-1*time.Hour))

	// 1) Explicitly disabled: even inside 09:00-22:00 with a ready OKR item, must do nothing.
	sp.mu.Lock()
	sp.st.Settings.MorningBrief = &RoutineConfig{Enabled: false, At: "09:00"}
	sp.st.Settings.WeeklyReview = &RoutineConfig{Enabled: false, Day: "mon", At: "09:00"}
	sp.st.Settings.StaleFollow = &RoutineConfig{Enabled: false, At: "17:30"}
	sp.st.Settings.ProactiveCheckin = &RoutineConfig{Enabled: false, StartAt: "09:00", EndAt: "22:00", IntervalHours: 4}
	sp.mu.Unlock()
	sp.checkRoutinesAt(context.Background(), day1, nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 0 {
		t.Fatalf("disabled proactive_checkin unexpectedly triggered: %+v", got)
	}

	// 2) Enable proactive_checkin (09:00-22:00, every 3h); outside daytime window must not evaluate.
	sp.mu.Lock()
	sp.st.Settings.ProactiveCheckin = &RoutineConfig{Enabled: true, StartAt: "09:00", EndAt: "22:00", IntervalHours: 3}
	sp.mu.Unlock()

	sp.checkRoutinesAt(context.Background(), time.Date(2026, 12, 3, 8, 59, 0, 0, loc), nil, false)
	sp.checkRoutinesAt(context.Background(), time.Date(2026, 12, 3, 22, 1, 0, 0, loc), nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 0 {
		t.Fatalf("proactive_checkin fired outside daytime window: %+v", got)
	}
	if rs := sp.loadRoutineState(routineProactiveCheckin); !rs.At.IsZero() {
		t.Fatalf("proactive_checkin should not evaluate outside window, got state %+v", rs)
	}

	// 3) First in-window tick anchors cooldown baseline without firing (0 tokens, no spurious runs).
	_ = os.Remove(okrPath)
	t0900 := time.Date(2026, 12, 3, 9, 0, 0, 0, loc)
	if proactiveDueAt(sp.st.Settings.ProactiveCheckin, routineState{}, t0900) {
		t.Fatalf("proactiveDueAt must return false when prev.At is zero")
	}
	sp.checkRoutinesAt(context.Background(), t0900, nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 0 {
		t.Fatalf("first in-window observation triggered proactive_checkin: %+v", got)
	}
	if rs := sp.loadRoutineState(routineProactiveCheckin); rs.Outcome != "baseline" || !rs.At.Equal(t0900) || len(rs.Runs) != 0 {
		t.Fatalf("expected baseline state at 09:00 with 0 runs, got %+v", rs)
	}

	// 4) Within 3h cooldown (11:30): even if ready OKR appears, does not re-evaluate until >=3h elapsed.
	mustWriteFileWithMod(t, okrPath, "# Goals\n\n## O1 · Quality\n- `[ ]` **Ship mobile perf fix**：触发＝条件已就绪。\n", time.Date(2026, 12, 3, 10, 30, 0, 0, loc))
	sp.checkRoutinesAt(context.Background(), time.Date(2026, 12, 3, 11, 30, 0, 0, loc), nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 0 {
		t.Fatalf("proactive_checkin bypassed 3h cooldown: %+v", got)
	}

	// 5) Defer while dreaming without losing the 12:00 sweep.
	t1200 := time.Date(2026, 12, 3, 12, 0, 0, 0, loc)
	sp.mu.Lock()
	sp.dream = &dreamRun{at: t1200.Add(-5 * time.Minute)}
	sp.mu.Unlock()
	sp.checkRoutinesAt(context.Background(), t1200, nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 0 {
		t.Fatalf("proactive_checkin fired while dreaming: %+v", got)
	}
	sp.mu.Lock()
	sp.dream = nil
	sp.mu.Unlock()

	// 6) At 12:00 (3h after 09:00 skip): ready OKR item triggers with generic open-source prompt.
	sp.checkRoutinesAt(context.Background(), t1200, nil, false)
	ts := routineTriggers(sp, "routine:proactive_checkin")
	if len(ts) != 1 {
		t.Fatalf("expected 1 proactive_checkin trigger at 12:00, got %d", len(ts))
	}
	for _, want := range []string{
		"[Official Routine · Proactive Check-in]",
		"Ship mobile perf fix",
		"memory/okr.md",
		"memory/tasks/*.md",
		"memory/messages.md",
		"1–2",
		"Proactive nudge guideline",
		"high-value progress",
		"blocker or stalled item",
		"timely next step",
		"cross-task insight",
		"stay silent when verification shows no substantive progress",
		"routine/trivial churn",
		"one fixed topic title with no date/time prefix",
		"anti-duplicate `--opt` rule",
	} {
		if !strings.Contains(ts[0].Text, want) {
			t.Fatalf("proactive_checkin prompt missing %q:\n%s", want, ts[0].Text)
		}
	}
	for _, forbidden := range []string{"Strict silence rule", "stay strictly silent"} {
		if strings.Contains(ts[0].Text, forbidden) {
			t.Fatalf("proactive_checkin default prompt retained overly strict phrase %q:\n%s", forbidden, ts[0].Text)
		}
	}
	if ts[0].Source != "system" || ts[0].Thread != mainThread || ts[0].From != "routine:proactive_checkin" {
		t.Fatalf("unexpected proactive_checkin trigger metadata: %+v", ts[0])
	}

	// 7) Simulated Hub restart 1h later (13:00) must respect persisted cooldown and NOT double-fire.
	sp.flush()
	st2, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	restarted := &Super{s: sp.s, db: db, dir: sp.dir, st: st2, subs: map[chan struct{}]bool{}}
	restarted.checkRoutinesAt(context.Background(), time.Date(2026, 12, 3, 13, 0, 0, 0, loc), nil, false)
	if got := routineTriggers(restarted, "routine:proactive_checkin"); len(got) != 1 {
		t.Fatalf("cooldown failed after restart: len=%d, want 1", len(got))
	}

	// 8) Strict silence / anti-repeat + anti-self-echo at 15:00:
	//    Collie replied at 12:01, nothing else changed, same OKR item is still ready -> MUST stay silent!
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread,
		Text: "主动参谋建议：可以启动移动端性能修复。", At: t1200.Add(time.Minute),
	})
	sp.mu.Unlock()
	t1500 := time.Date(2026, 12, 3, 15, 0, 0, 0, loc)
	sp.checkRoutinesAt(context.Background(), t1500, nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 1 {
		t.Fatalf("anti-repeat / anti-self-echo failed at 15:00: len=%d, want 1", len(got))
	}
	if rs := sp.loadRoutineState(routineProactiveCheckin); rs.Outcome != "skipped" || !rs.At.Equal(t1500) || !rs.LastTriggeredAt.Equal(t1200) {
		t.Fatalf("expected silent skip preserving LastTriggeredAt=12:00, got %+v", rs)
	}

	// 9) At 18:00: a new open task has sat idle >24h -> unseen standing key fires a fresh check-in!
	t1800 := time.Date(2026, 12, 3, 18, 0, 0, 0, loc)
	idleTaskPath := filepath.Join(sp.memDir(), "tasks", "api-cleanup.md")
	mustWriteFileWithMod(t, idleTaskPath, "# API cleanup\n- Remove legacy flags\n", t1800.Add(-30*time.Hour))
	sp.checkRoutinesAt(context.Background(), t1800, nil, false)
	ts = routineTriggers(sp, "routine:proactive_checkin")
	if len(ts) != 2 {
		t.Fatalf("expected 2nd trigger for newly idle task at 18:00, got %d", len(ts))
	}
	if !strings.Contains(ts[1].Text, "api-cleanup.md") {
		t.Fatalf("18:00 trigger missing idle task name:\n%s", ts[1].Text)
	}

	// 10) At 21:00: worker completed at 19:30 + custom prompt + custom interval/window!
	t2100 := time.Date(2026, 12, 3, 21, 0, 0, 0, loc)
	sp.mu.Lock()
	sp.st.Settings.ProactiveCheckin = &RoutineConfig{
		Enabled:       true,
		StartAt:       "10:00",
		EndAt:         "21:30",
		IntervalHours: 2,
		Prompt:        "Prioritize open PR reviews and release readiness checks.",
	}
	sp.st.Workers["release-check"] = &Worker{
		Name: "release-check", Label: "发布回归", Status: "done", Ended: true,
		CreatedAt: t1800.Add(30 * time.Minute), ReportAt: t1800.Add(90 * time.Minute),
	}
	sp.mu.Unlock()
	sp.checkRoutinesAt(context.Background(), t2100, nil, false)
	ts = routineTriggers(sp, "routine:proactive_checkin")
	if len(ts) != 3 {
		t.Fatalf("expected 3rd trigger for recent worker completion at 21:00, got %d", len(ts))
	}
	for _, want := range []string{
		"Custom check-in instructions from the human:",
		"Prioritize open PR reviews and release readiness checks.",
		"release-check",
		"Proactive nudge guideline",
		"no substantive progress",
		"routine/trivial churn",
	} {
		if !strings.Contains(ts[2].Text, want) {
			t.Fatalf("custom prompt trigger missing %q:\n%s", want, ts[2].Text)
		}
	}
	for _, forbidden := range []string{"Strict silence rule", "stay strictly silent"} {
		if strings.Contains(ts[2].Text, forbidden) {
			t.Fatalf("custom prompt retained overly strict phrase %q:\n%s", forbidden, ts[2].Text)
		}
	}

	// 11) Next day 09:30 is outside custom start_at 10:00 -> must NOT fire; 10:00 with external collab trigger fires!
	day2Early := time.Date(2026, 12, 4, 9, 30, 0, 0, loc)
	sp.mu.Lock()
	sp.st.Triggers = append(sp.st.Triggers, &Trigger{
		ID: sp.st.nextID("t"), Source: "github", Thread: "github:org/repo#42",
		From: "reviewer", Text: "PR review requested changes", At: day2Early.Add(-15 * time.Minute),
	})
	sp.mu.Unlock()
	sp.checkRoutinesAt(context.Background(), day2Early, nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 3 {
		t.Fatalf("custom start_at 10:00 violated at 09:30: len=%d, want 3", len(got))
	}
	day2Open := time.Date(2026, 12, 4, 10, 0, 0, 0, loc)
	sp.checkRoutinesAt(context.Background(), day2Open, nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 4 {
		t.Fatalf("expected 4th trigger at custom start_at 10:00 for github collab event, got %d", len(got))
	} else if !strings.Contains(got[3].Text, "外部协作") {
		t.Fatalf("collab trigger missing collaboration signal:\n%s", got[3].Text)
	}
}

func TestBuildProactiveCheckinPromptBalancedCadence(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 14, 0, 0, 0, time.FixedZone("CST", 8*3600))
	signals := []string{
		"近期 worker 进展：api-fix[done]",
		"近期 worker 进展：api-fix[done]",
		"当前进行中任务（1 项）：release-check.md",
	}

	defPrompt := buildProactiveCheckinPrompt("", now, "", signals)
	if strings.Count(defPrompt, "近期 worker 进展：api-fix[done]") != 1 {
		t.Fatalf("duplicate signals were not compacted:\n%s", defPrompt)
	}
	for _, want := range []string{
		"`collie reply`",
		"Progress, loose ends & blockers",
		"Concrete next moves & cross-task insights",
		"Proactive nudge guideline: send 1 brief, scannable message",
		"high-value progress",
		"blocker or stalled item",
		"timely next step",
		"cross-task insight",
		"no substantive progress, only routine/trivial churn",
		"already covered recently in memory/messages.md",
	} {
		if !strings.Contains(defPrompt, want) {
			t.Fatalf("default proactive prompt missing %q:\n%s", want, defPrompt)
		}
	}
	for _, forbidden := range []string{"Strict silence rule", "stay strictly silent", "ONLY when"} {
		if strings.Contains(defPrompt, forbidden) {
			t.Fatalf("default proactive prompt must not contain overly strict %q:\n%s", forbidden, defPrompt)
		}
	}

	customPrompt := buildProactiveCheckinPrompt("/usr/local/bin/collie", now, "Focus on release blockers and test flakes.", signals)
	for _, want := range []string{
		"Custom check-in instructions from the human:\nFocus on release blockers and test flakes.",
		"`/usr/local/bin/collie reply`",
		"Proactive nudge guideline: send 1 brief, scannable message",
		"no substantive progress, only routine/trivial churn",
	} {
		if !strings.Contains(customPrompt, want) {
			t.Fatalf("custom proactive prompt missing %q:\n%s", want, customPrompt)
		}
	}
	for _, forbidden := range []string{"Strict silence rule", "stay strictly silent", "ONLY when"} {
		if strings.Contains(customPrompt, forbidden) {
			t.Fatalf("custom proactive prompt must not contain overly strict %q:\n%s", forbidden, customPrompt)
		}
	}
}

func TestMorningBriefPureChatGate(t *testing.T) {
	t.Parallel()
	loc := time.FixedZone("CST", 8*3600)
	sp, _, _ := newPendingTestEnv(t)
	now := time.Date(2026, 12, 7, 9, 5, 0, 0, loc)

	// Empty workspace: silent skip.
	if sig := sp.evalMorningBriefGate(now, time.Time{}); sig.Fired {
		t.Fatalf("empty workspace must skip morning brief: %+v", sig)
	}

	// 1 casual greeting + Collie reply: must skip (no wake next morning after "你好").
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: "你好", At: now.Add(-12 * time.Hour)},
		&Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, Text: "你好，有什么可以帮你的？", At: now.Add(-12*time.Hour + 5*time.Second)},
	)
	sp.mu.Unlock()
	if sig := sp.evalMorningBriefGate(now, time.Time{}); sig.Fired {
		t.Fatalf("single casual user message must not fire morning brief: %+v", sig)
	}

	// 2 user messages + 2 Collie replies: still below pure-chat threshold (3).
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: "测试一下", At: now.Add(-10 * time.Hour)},
		&Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, Text: "收到。", At: now.Add(-10*time.Hour + 5*time.Second)},
	)
	sp.mu.Unlock()
	if sig := sp.evalMorningBriefGate(now, time.Time{}); sig.Fired {
		t.Fatalf("two user messages without substantive work must not fire morning brief: %+v", sig)
	}

	// 3rd user message within 24h: multi-turn conversation fires morning brief.
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: "帮我看看下周排期", At: now.Add(-8 * time.Hour)},
	)
	sp.mu.Unlock()
	if sig := sp.evalMorningBriefGate(now, time.Time{}); !sig.Fired {
		t.Fatalf("three user messages within 24h should fire morning brief")
	}

	// Clear chat and verify substantive open task fires even with 0 human messages.
	sp.mu.Lock()
	sp.st.Entries = nil
	sp.mu.Unlock()
	mustWriteFileWithMod(t, filepath.Join(sp.memDir(), "tasks", "ship-v2.md"), "# Ship v2\n- verify release\n", now.Add(-2*time.Hour))
	if sig := sp.evalMorningBriefGate(now, time.Time{}); !sig.Fired {
		t.Fatalf("open task must fire morning brief even with 0 human messages")
	}
}

func TestProactiveCheckinDefaultOnGuardrails(t *testing.T) {
	t.Parallel()
	loc := time.FixedZone("CST", 8*3600)
	sp, _, _ := newPendingTestEnv(t)

	// Fresh install defaults: proactive_checkin is enabled with 4h interval (09:00-22:00).
	_, _, _, pc := sp.st.Settings.effectiveRoutines()
	if !pc.Enabled || pc.StartAt != "09:00" || pc.EndAt != "22:00" || pc.IntervalHours != 4 {
		t.Fatalf("default proactive_checkin = %+v, want enabled 09:00-22:00 4h", pc)
	}

	// Disable the other 3 routines here so assertions isolate proactive_checkin cleanly.
	sp.mu.Lock()
	sp.st.Settings.MorningBrief = &RoutineConfig{Enabled: false, At: "09:00"}
	sp.st.Settings.WeeklyReview = &RoutineConfig{Enabled: false, Day: "mon", At: "09:00"}
	sp.st.Settings.StaleFollow = &RoutineConfig{Enabled: false, At: "17:30"}
	sp.mu.Unlock()

	// Guardrail 1: even when a user sends first chat AND a ready OKR exists right at 10:00,
	// first in-window observation anchors baseline and MUST NOT wake immediately.
	t1000 := time.Date(2026, 12, 7, 10, 0, 0, 0, loc)
	okrPath := filepath.Join(sp.memDir(), "okr.md")
	mustWriteFileWithMod(t, okrPath, "# Goals\n\n## O1 · Launch\n- `[ ]` **Ship CLI v2**：触发＝条件已就绪。\n", t1000.Add(-10*time.Minute))
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: "你好，刚装好 Collie", At: t1000,
	})
	sp.mu.Unlock()

	if proactiveDueAt(pc, routineState{}, t1000) {
		t.Fatalf("proactiveDueAt must return false when prev.At is zero")
	}
	sp.checkRoutinesAt(context.Background(), t1000, nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 0 {
		t.Fatalf("first chat must not immediately trigger proactive_checkin: %+v", got)
	}
	if rs := sp.loadRoutineState(routineProactiveCheckin); rs.Outcome != "baseline" || !rs.At.Equal(t1000) {
		t.Fatalf("expected baseline anchor at 10:00, got %+v", rs)
	}

	// Still inside 4h cooldown at 10:05 and 13:59 -> must NOT trigger.
	sp.checkRoutinesAt(context.Background(), t1000.Add(5*time.Minute), nil, false)
	sp.checkRoutinesAt(context.Background(), t1000.Add(4*time.Hour-time.Minute), nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 0 {
		t.Fatalf("proactive_checkin bypassed 4h baseline cooldown: %+v", got)
	}

	// Guardrail 2: remove OKR so only plain human chat exists -> at 14:00 (4h later) MUST skip (0 tokens).
	_ = os.Remove(okrPath)
	t1400 := t1000.Add(4 * time.Hour)
	sp.mu.Lock()
	for i := 1; i <= 5; i++ {
		sp.st.Entries = append(sp.st.Entries, &Entry{
			ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Text: "随便聊聊", At: t1000.Add(time.Duration(i) * 20 * time.Minute),
		})
	}
	sp.mu.Unlock()
	sp.checkRoutinesAt(context.Background(), t1400, nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 0 {
		t.Fatalf("pure chat without tasks/okr/workers/collab must not trigger proactive_checkin: %+v", got)
	}
	if rs := sp.loadRoutineState(routineProactiveCheckin); rs.Outcome != "skipped" || !rs.At.Equal(t1400) {
		t.Fatalf("expected skipped state at 14:00 for pure chat, got %+v", rs)
	}

	// Guardrail 3: substantive work signal (worker completion) fires cleanly after next 4h cooldown (18:00).
	t1800 := t1400.Add(4 * time.Hour)
	sp.mu.Lock()
	sp.st.Workers["build-check"] = &Worker{
		Name: "build-check", Label: "回归测试", Status: "done", Ended: true,
		CreatedAt: t1400.Add(30 * time.Minute), ReportAt: t1400.Add(45 * time.Minute),
	}
	sp.mu.Unlock()
	sp.checkRoutinesAt(context.Background(), t1800, nil, false)
	if got := routineTriggers(sp, "routine:proactive_checkin"); len(got) != 1 {
		t.Fatalf("expected 1 trigger at 18:00 for substantive worker signal, got %d", len(got))
	} else if !strings.Contains(got[0].Text, "build-check") {
		t.Fatalf("18:00 trigger missing worker detail:\n%s", got[0].Text)
	}
}

func TestDefaultRoutinesInitAndMigrationV1(t *testing.T) {
	t.Parallel()
	loc := time.FixedZone("CST", 8*3600)

	openFreshDB := func(t *testing.T) (*Super, string) {
		t.Helper()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		st, err := initState(db, dir, defaultSettings)
		if err != nil {
			t.Fatal(err)
		}
		srv := &Server{token: "test-tok", home: dir}
		sp := &Super{s: srv, db: db, dir: dir, st: st, subs: map[chan struct{}]bool{}}
		return sp, dir
	}

	t.Run("fresh_empty_db_enables_all_four_and_empty_gates_skip", func(t *testing.T) {
		t.Parallel()
		sp, _ := openFreshDB(t)
		mb, wr, sf, pc := sp.st.Settings.effectiveRoutines()
		if !mb.Enabled || mb.At != "09:00" {
			t.Fatalf("fresh morning_brief = %+v, want enabled 09:00", mb)
		}
		if !wr.Enabled || wr.Day != "mon" || wr.At != "09:00" {
			t.Fatalf("fresh weekly_review = %+v, want enabled mon 09:00", wr)
		}
		if !sf.Enabled || sf.At != "17:30" {
			t.Fatalf("fresh stale_follow = %+v, want enabled 17:30", sf)
		}
		if !pc.Enabled || pc.StartAt != "09:00" || pc.EndAt != "22:00" || pc.IntervalHours != 4 {
			t.Fatalf("fresh proactive_checkin = %+v, want enabled 09:00-22:00 4h", pc)
		}
		if sp.st.Settings.DreamAt != "" {
			t.Fatalf("fresh dream_at = %q, want empty (default 04:00)", sp.st.Settings.DreamAt)
		}
		var flag string
		if err := sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, routinesDefaultOnV1KVKey).Scan(&flag); err != nil || flag != "1" {
			t.Fatalf("kv[%s] = %q err=%v, want 1", routinesDefaultOnV1KVKey, flag, err)
		}

		// Empty workspace: all 4 pure-Go gates skip 100% (0 tokens, 0 triggers).
		mon0905 := time.Date(2026, 12, 7, 9, 5, 0, 0, loc)
		mon1735 := time.Date(2026, 12, 7, 17, 35, 0, 0, loc)
		if sig := sp.evalMorningBriefGate(mon0905, time.Time{}); sig.Fired {
			t.Fatalf("empty fresh DB fired morning brief gate: %+v", sig)
		}
		if sig := sp.evalWeeklyReviewGate(mon0905); sig.Fired {
			t.Fatalf("empty fresh DB fired weekly review gate: %+v", sig)
		}
		if sig := sp.evalStaleFollowGate(mon1735); sig.Fired {
			t.Fatalf("empty fresh DB fired stale follow gate: %+v", sig)
		}
		if sig, _ := sp.evalProactiveCheckinGate(mon1735, pc, routineState{At: mon0905}); sig.Fired {
			t.Fatalf("empty fresh DB fired proactive check-in gate: %+v", sig)
		}
		sp.checkRoutinesAt(context.Background(), mon0905, nil, false)
		sp.checkRoutinesAt(context.Background(), mon1735, nil, false)
		if got := routineTriggers(sp, ""); len(got) != 0 {
			t.Fatalf("empty fresh DB must fire 0 triggers across all 4 routines, got %d: %+v", len(got), got)
		}
	})

	t.Run("legacy_nil_routines_auto_enabled_once", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		// Legacy settings row omitting all 4 routine fields.
		raw := `{"router_kind":"claude","worker_kind":"codex","worker_cwd":"~","notify_level":"quiet","reply_chars":200}`
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('settings',?)`, raw); err != nil {
			t.Fatal(err)
		}

		// loadState keeps nil -> disabled via effectiveRoutines() without mutating.
		loaded, err := loadState(db, dir)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.Settings.MorningBrief != nil || loaded.Settings.WeeklyReview != nil ||
			loaded.Settings.StaleFollow != nil || loaded.Settings.ProactiveCheckin != nil {
			t.Fatalf("loadState must keep omitted legacy routine pointers nil: %+v", loaded.Settings)
		}
		lm, lw, ls, lp := loaded.Settings.effectiveRoutines()
		if lm.Enabled || lw.Enabled || ls.Enabled || lp.Enabled {
			t.Fatalf("effectiveRoutines on nil legacy settings must return disabled")
		}

		// initState applies routines_default_on_v1 once.
		st, err := initState(db, dir, func(string) Settings {
			t.Fatal("detector must not run on existing DB")
			return Settings{}
		})
		if err != nil {
			t.Fatal(err)
		}
		mb, wr, sf, pc := st.Settings.effectiveRoutines()
		if !mb.Enabled || !wr.Enabled || !sf.Enabled || !pc.Enabled || pc.IntervalHours != 4 {
			t.Fatalf("expected all 4 enabled (proactive 4h) after migration, got mb=%+v wr=%+v sf=%+v pc=%+v", mb, wr, sf, pc)
		}
		if st.Settings.WorkerKind != "codex" {
			t.Fatalf("migration altered unrelated settings: %+v", st.Settings)
		}
	})

	t.Run("legacy_model_save_default_false_without_history_auto_enabled", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		// Simulates an active old user who switched models/notify so the frontend
		// wrote back GET /api/super/settings's default-off snapshot (interval_hours=3)
		// without ever enabling or running any routine (no routine_state_* rows in kv).
		raw := `{"router_kind":"antigravity","router_model":"gemini-4-neon-medium","worker_kind":"codex","worker_cwd":"~","notify_level":"normal","reply_chars":240,"morning_brief":{"enabled":false,"at":"09:00"},"weekly_review":{"enabled":false,"day":"mon","at":"09:00"},"stale_follow":{"enabled":false,"at":"17:30"},"proactive_checkin":{"enabled":false,"start_at":"09:00","end_at":"22:00","interval_hours":3}}`
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('settings',?)`, raw); err != nil {
			t.Fatal(err)
		}

		st, err := initState(db, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		mb, wr, sf, pc := st.Settings.effectiveRoutines()
		if !mb.Enabled || mb.At != "09:00" ||
			!wr.Enabled || wr.Day != "mon" || wr.At != "09:00" ||
			!sf.Enabled || sf.At != "17:30" ||
			!pc.Enabled || pc.StartAt != "09:00" || pc.EndAt != "22:00" || pc.IntervalHours != 4 {
			t.Fatalf("passively-written factory defaults should auto-enable (proactive upgraded to 4h), got mb=%+v wr=%+v sf=%+v pc=%+v", mb, wr, sf, pc)
		}
		if st.Settings.RouterModel != "gemini-4-neon-medium" || st.Settings.NotifyLevel != "normal" {
			t.Fatalf("unrelated user settings altered: %+v", st.Settings)
		}
	})

	t.Run("legacy_previously_run_then_disabled_stays_off", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		// User previously ran morning_brief and proactive_checkin (so routine_state_* exists)
		// and later manually disabled them; weekly_review and stale_follow were never touched.
		raw := `{"router_kind":"claude","worker_kind":"claude","worker_cwd":"~","notify_level":"quiet","reply_chars":200,"morning_brief":{"enabled":false,"at":"09:00"},"weekly_review":{"enabled":false,"day":"mon","at":"09:00"},"stale_follow":{"enabled":false,"at":"17:30"},"proactive_checkin":{"enabled":false,"start_at":"09:00","end_at":"22:00","interval_hours":3}}`
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('settings',?)`, raw); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('routine_state_morning_brief',?)`, `{"date":"2026-12-01","outcome":"triggered"}`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('routine_state_proactive_checkin',?)`, `{"date":"2026-12-01","outcome":"skipped"}`); err != nil {
			t.Fatal(err)
		}

		st, err := initState(db, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		mb, wr, sf, pc := st.Settings.effectiveRoutines()
		if mb.Enabled {
			t.Fatalf("morning_brief with prior routine_state must remain disabled: %+v", mb)
		}
		if pc.Enabled || pc.IntervalHours != 3 {
			t.Fatalf("proactive_checkin with prior routine_state must remain disabled with original interval 3: %+v", pc)
		}
		if !wr.Enabled || !sf.Enabled {
			t.Fatalf("untouched weekly_review and stale_follow should auto-enable: wr=%+v sf=%+v", wr, sf)
		}
	})

	t.Run("legacy_customized_then_disabled_stays_off", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		// Non-default schedules/prompts disabled without routine_state_* must remain strictly off.
		raw := `{"router_kind":"claude","worker_kind":"claude","worker_cwd":"~","notify_level":"quiet","reply_chars":200,"morning_brief":{"enabled":false,"at":"08:30"},"weekly_review":{"enabled":false,"day":"fri","at":"09:00"},"stale_follow":{"enabled":false,"at":"18:00"},"proactive_checkin":{"enabled":false,"start_at":"09:00","end_at":"22:00","interval_hours":3,"prompt":"Only review open PRs"}}`
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('settings',?)`, raw); err != nil {
			t.Fatal(err)
		}

		st, err := initState(db, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		mb, wr, sf, pc := st.Settings.effectiveRoutines()
		if mb.Enabled || mb.At != "08:30" {
			t.Fatalf("customized disabled morning_brief overwritten: %+v", mb)
		}
		if wr.Enabled || wr.Day != "fri" {
			t.Fatalf("customized disabled weekly_review overwritten: %+v", wr)
		}
		if sf.Enabled || sf.At != "18:00" {
			t.Fatalf("customized disabled stale_follow overwritten: %+v", sf)
		}
		if pc.Enabled || pc.Prompt != "Only review open PRs" {
			t.Fatalf("customized disabled proactive_checkin overwritten: %+v", pc)
		}
	})

	t.Run("legacy_active_custom_timer_collision_guard", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		raw := `{"router_kind":"claude","worker_kind":"claude","worker_cwd":"~","notify_level":"quiet","reply_chars":200}`
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('settings',?)`, raw); err != nil {
			t.Fatal(err)
		}
		tmMorning, _ := json.Marshal(&Timer{ID: "tm1", Spec: "daily 09:00", Text: "每天汇总一份每日晨报发给我", Enabled: true})
		tmWeekly, _ := json.Marshal(&Timer{ID: "tm2", Spec: "weekly fri 18:00", Text: "Send weekly review summary", Enabled: true})
		if _, err := db.Exec(`INSERT INTO timers(id,data) VALUES('tm1',?),('tm2',?)`, string(tmMorning), string(tmWeekly)); err != nil {
			t.Fatal(err)
		}

		st, err := initState(db, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		mb, wr, sf, pc := st.Settings.effectiveRoutines()
		if mb.Enabled {
			t.Fatalf("morning_brief must skip auto-enable when an active custom morning brief timer exists: %+v", mb)
		}
		if wr.Enabled {
			t.Fatalf("weekly_review must skip auto-enable when an active custom weekly review timer exists: %+v", wr)
		}
		if !sf.Enabled || !pc.Enabled || pc.IntervalHours != 4 {
			t.Fatalf("non-colliding stale_follow & proactive_checkin should still auto-enable: sf=%+v pc=%+v", sf, pc)
		}

		// Verify disabled custom morning timer + active unrelated timer do NOT block auto-enable.
		dir2 := t.TempDir()
		db2, err := openDB(filepath.Join(dir2, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db2.Close()
		if _, err := db2.Exec(`INSERT INTO kv(k,v) VALUES('settings',?)`, raw); err != nil {
			t.Fatal(err)
		}
		tmDisabled, _ := json.Marshal(&Timer{ID: "tm1", Spec: "daily 09:00", Text: "每日晨报", Enabled: false})
		tmUnrelated, _ := json.Marshal(&Timer{ID: "tm2", Spec: "daily 09:00", Text: "检查 CI 构建状态", Enabled: true})
		if _, err := db2.Exec(`INSERT INTO timers(id,data) VALUES('tm1',?),('tm2',?)`, string(tmDisabled), string(tmUnrelated)); err != nil {
			t.Fatal(err)
		}
		st2, err := initState(db2, dir2, nil)
		if err != nil {
			t.Fatal(err)
		}
		mb2, wr2, _, _ := st2.Settings.effectiveRoutines()
		if !mb2.Enabled || !wr2.Enabled {
			t.Fatalf("disabled or unrelated custom timers must not block migration: mb=%+v wr=%+v", mb2, wr2)
		}
	})

	t.Run("second_boot_never_reruns_migration", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		// 1st boot on legacy nil DB runs migration and writes kv marker.
		raw := `{"router_kind":"claude","worker_kind":"claude","worker_cwd":"~","notify_level":"quiet","reply_chars":200}`
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('settings',?)`, raw); err != nil {
			t.Fatal(err)
		}
		st1, err := initState(db, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		if mb, _, _, _ := st1.Settings.effectiveRoutines(); !mb.Enabled {
			t.Fatalf("expected first boot migration to enable morning_brief")
		}

		// User manually turns all 4 off afterwards (even with factory defaults & no routine_state_*).
		st1.Settings.MorningBrief = &RoutineConfig{Enabled: false, At: "09:00"}
		st1.Settings.WeeklyReview = &RoutineConfig{Enabled: false, Day: "mon", At: "09:00"}
		st1.Settings.StaleFollow = &RoutineConfig{Enabled: false, At: "17:30"}
		st1.Settings.ProactiveCheckin = &RoutineConfig{Enabled: false, StartAt: "09:00", EndAt: "22:00", IntervalHours: 3}
		if err := saveState(db, st1, nil); err != nil {
			t.Fatal(err)
		}

		// 2nd boot must respect routines_default_on_v1 marker and keep all 4 off permanently.
		st2, err := initState(db, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		mb, wr, sf, pc := st2.Settings.effectiveRoutines()
		if mb.Enabled || wr.Enabled || sf.Enabled || pc.Enabled {
			t.Fatalf("second boot re-enabled routines after user disabled them: mb=%+v wr=%+v sf=%+v pc=%+v", mb, wr, sf, pc)
		}
	})
}
