package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Official routines: Morning Briefing, Weekly Review, Stale Follow-up, and
// Proactive Check-in. New installs default-enable all four (with 4h daytime
// cooldown for Proactive Check-in), while effectiveRoutines() still treats nil
// pointers on legacy/zero Settings structs as disabled. Every routine runs a
// pure-Go zero-token gate before ever waking the Router.

const (
	routineMorningBrief     = "morning_brief"
	routineWeeklyReview     = "weekly_review"
	routineMorningWeekly    = "morning_weekly"
	routineStaleFollow      = "stale_follow"
	routineProactiveCheckin = "proactive_checkin"

	defaultMorningBriefAt               = "09:00"
	defaultWeeklyReviewDay              = "mon"
	defaultWeeklyReviewAt               = "09:00"
	defaultStaleFollowAt                = "17:30"
	defaultProactiveStartAt             = "09:00"
	defaultProactiveEndAt               = "22:00"
	defaultProactiveIntervalHours       = 4
	legacyDefaultProactiveIntervalHours = 3
	minProactiveIntervalHours           = 1
	maxProactiveIntervalHours           = 12
	maxProactivePromptRunes             = 2000

	morningBriefPureChatMinUserMsgs = 3

	routineCatchupWindow     = 3 * time.Hour
	routineKVPrefix          = "routine_state_"
	routinesDefaultOnV1KVKey = "routines_default_on_v1"
)

// RoutineConfig configures one official optional routine.
type RoutineConfig struct {
	Enabled       bool   `json:"enabled"`
	At            string `json:"at,omitempty"`             // local "HH:MM" (daily/weekly/weekday routines)
	Day           string `json:"day,omitempty"`            // "mon".."sun" (weekly_review only)
	StartAt       string `json:"start_at,omitempty"`       // local "HH:MM" daytime window start (proactive_checkin only)
	EndAt         string `json:"end_at,omitempty"`         // local "HH:MM" daytime window end (proactive_checkin only)
	IntervalHours int    `json:"interval_hours,omitempty"` // sweep cadence in hours, 1..12 (proactive_checkin only)
	Prompt        string `json:"prompt,omitempty"`         // optional custom check-in focus/copy (proactive_checkin only)
}

type routineState struct {
	Date            string     `json:"date"`                        // local "YYYY-MM-DD"
	Outcome         string     `json:"outcome,omitempty"`           // "triggered" | "skipped"
	At              time.Time  `json:"at,omitempty"`                // last evaluated timestamp
	LastTriggeredAt time.Time  `json:"last_triggered_at,omitempty"` // last triggered timestamp (multi-run routines)
	StandingKeys    []string   `json:"standing_keys,omitempty"`     // last surfaced standing signal keys (anti-repeat)
	Runs            []TimerRun `json:"runs,omitempty"`              // newest first, capped at maxTimerRuns (10)
}

var allOfficialRoutineKinds = []string{
	routineMorningBrief,
	routineWeeklyReview,
	routineStaleFollow,
	routineProactiveCheckin,
}

type routineSignal struct {
	Fired   bool
	Summary []string
}

func defaultMorningBriefConfig() *RoutineConfig {
	return &RoutineConfig{
		Enabled: true,
		At:      defaultMorningBriefAt,
	}
}

func defaultWeeklyReviewConfig() *RoutineConfig {
	return &RoutineConfig{
		Enabled: true,
		Day:     defaultWeeklyReviewDay,
		At:      defaultWeeklyReviewAt,
	}
}

func defaultStaleFollowConfig() *RoutineConfig {
	return &RoutineConfig{
		Enabled: true,
		At:      defaultStaleFollowAt,
	}
}

func defaultProactiveCheckinConfig() *RoutineConfig {
	return &RoutineConfig{
		Enabled:       true,
		StartAt:       defaultProactiveStartAt,
		EndAt:         defaultProactiveEndAt,
		IntervalHours: defaultProactiveIntervalHours,
	}
}

var morningBriefConflictTokens = []string{
	"晨报",
	"早报",
	"morning brief",
	"morning-brief",
	"morning_brief",
	"morning briefing",
	"daily brief",
	"daily-brief",
	"daily_brief",
	"daily briefing",
}

var weeklyReviewConflictTokens = []string{
	"周报",
	"每周复盘",
	"周复盘",
	"每周总结",
	"周总结",
	"weekly review",
	"weekly-review",
	"weekly_review",
	"weekly brief",
	"weekly-brief",
	"weekly summary",
	"weekly-summary",
	"weekly recap",
}

func hasConflictingCustomRoutineTimer(kind string, timers []*Timer) bool {
	var tokens []string
	switch kind {
	case routineMorningBrief:
		tokens = morningBriefConflictTokens
	case routineWeeklyReview:
		tokens = weeklyReviewConflictTokens
	default:
		return false
	}
	for _, tm := range timers {
		if tm == nil || !tm.Enabled {
			continue
		}
		hay := strings.ToLower(tm.Spec + " " + tm.Text)
		for _, tok := range tokens {
			if strings.Contains(hay, tok) {
				return true
			}
		}
	}
	return false
}

// isUntouchedRoutineForDefaultOn reports whether a routine in an existing DB
// was never explicitly configured/disabled by the user:
//   - nil pointer (field never persisted), OR
//   - Enabled == false with exact pre-upgrade factory defaults AND no
//     routine_state_<kind> history in kv (covers users whose frontend passively
//     wrote back effectiveRoutines()'s default-off snapshot when saving another
//     setting such as router model or notify level).
func isUntouchedRoutineForDefaultOn(kind string, cfg *RoutineConfig, kv map[string]string) bool {
	if cfg == nil {
		return true
	}
	if cfg.Enabled {
		return false
	}
	if strings.TrimSpace(kv[routineKVPrefix+kind]) != "" {
		return false
	}
	at := strings.TrimSpace(cfg.At)
	day := strings.TrimSpace(cfg.Day)
	start := strings.TrimSpace(cfg.StartAt)
	end := strings.TrimSpace(cfg.EndAt)
	prompt := strings.TrimSpace(cfg.Prompt)
	switch kind {
	case routineMorningBrief:
		return (at == "" || normalizeRoutineClock(at, "") == defaultMorningBriefAt) &&
			day == "" && start == "" && end == "" && cfg.IntervalHours == 0 && prompt == ""
	case routineWeeklyReview:
		return (day == "" || normalizeRoutineDay(day, "") == defaultWeeklyReviewDay) &&
			(at == "" || normalizeRoutineClock(at, "") == defaultWeeklyReviewAt) &&
			start == "" && end == "" && cfg.IntervalHours == 0 && prompt == ""
	case routineStaleFollow:
		return (at == "" || normalizeRoutineClock(at, "") == defaultStaleFollowAt) &&
			day == "" && start == "" && end == "" && cfg.IntervalHours == 0 && prompt == ""
	case routineProactiveCheckin:
		return (start == "" || normalizeRoutineClock(start, "") == defaultProactiveStartAt) &&
			(end == "" || normalizeRoutineClock(end, "") == defaultProactiveEndAt) &&
			(cfg.IntervalHours == 0 || cfg.IntervalHours == legacyDefaultProactiveIntervalHours) &&
			prompt == "" && at == "" && day == ""
	default:
		return false
	}
}

// migrateDefaultRoutinesV1 applies the one-time default-on upgrade to existing
// databases, respecting explicit user opt-outs/customizations and skipping
// morning_brief / weekly_review when an active custom timer already covers it.
func migrateDefaultRoutinesV1(s *Settings, timers []*Timer, kv map[string]string) bool {
	if s == nil {
		return false
	}
	changed := false
	if isUntouchedRoutineForDefaultOn(routineMorningBrief, s.MorningBrief, kv) &&
		!hasConflictingCustomRoutineTimer(routineMorningBrief, timers) {
		s.MorningBrief = defaultMorningBriefConfig()
		changed = true
	}
	if isUntouchedRoutineForDefaultOn(routineWeeklyReview, s.WeeklyReview, kv) &&
		!hasConflictingCustomRoutineTimer(routineWeeklyReview, timers) {
		s.WeeklyReview = defaultWeeklyReviewConfig()
		changed = true
	}
	if isUntouchedRoutineForDefaultOn(routineStaleFollow, s.StaleFollow, kv) {
		s.StaleFollow = defaultStaleFollowConfig()
		changed = true
	}
	if isUntouchedRoutineForDefaultOn(routineProactiveCheckin, s.ProactiveCheckin, kv) {
		s.ProactiveCheckin = defaultProactiveCheckinConfig()
		changed = true
	}
	return changed
}

func cloneRoutineConfig(c *RoutineConfig) *RoutineConfig {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

func parseRoutineClock(raw string) (h, m int, ok bool) {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, ":")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || len(parts[0]) > 2 || len(parts[1]) != 2 {
		return 0, 0, false
	}
	hv, err1 := strconv.Atoi(parts[0])
	mv, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || hv < 0 || hv > 23 || mv < 0 || mv > 59 {
		return 0, 0, false
	}
	return hv, mv, true
}

func normalizeRoutineClock(raw, fallback string) string {
	if h, m, ok := parseRoutineClock(raw); ok {
		return fmt.Sprintf("%02d:%02d", h, m)
	}
	return fallback
}

func normalizeRoutineDay(raw, fallback string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := weekdayNames[v]; ok {
		return v
	}
	return fallback
}

func normalizeProactiveWindow(startRaw, endRaw string) (string, string) {
	start := normalizeRoutineClock(startRaw, defaultProactiveStartAt)
	end := normalizeRoutineClock(endRaw, defaultProactiveEndAt)
	sh, sm, okS := parseRoutineClock(start)
	eh, em, okE := parseRoutineClock(end)
	if !okS || !okE || sh*60+sm >= eh*60+em {
		return defaultProactiveStartAt, defaultProactiveEndAt
	}
	return start, end
}

func normalizeProactiveInterval(hours int) int {
	if hours < minProactiveIntervalHours || hours > maxProactiveIntervalHours {
		return defaultProactiveIntervalHours
	}
	return hours
}

func normalizeRoutinePrompt(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || utf8.RuneCountInString(s) <= maxProactivePromptRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxProactivePromptRunes {
			return strings.TrimSpace(s[:i])
		}
		n++
	}
	return s
}

// effectiveRoutines returns freshly allocated, normalized copies of all four
// official routine configs so callers and JSON encoders always see valid defaults.
func (s Settings) effectiveRoutines() (morning, weekly, stale, proactive *RoutineConfig) {
	morning = &RoutineConfig{
		Enabled: s.MorningBrief != nil && s.MorningBrief.Enabled,
		At:      defaultMorningBriefAt,
	}
	if s.MorningBrief != nil {
		morning.At = normalizeRoutineClock(s.MorningBrief.At, defaultMorningBriefAt)
	}

	weekly = &RoutineConfig{
		Enabled: s.WeeklyReview != nil && s.WeeklyReview.Enabled,
		Day:     defaultWeeklyReviewDay,
		At:      defaultWeeklyReviewAt,
	}
	if s.WeeklyReview != nil {
		weekly.Day = normalizeRoutineDay(s.WeeklyReview.Day, defaultWeeklyReviewDay)
		weekly.At = normalizeRoutineClock(s.WeeklyReview.At, defaultWeeklyReviewAt)
	}

	stale = &RoutineConfig{
		Enabled: s.StaleFollow != nil && s.StaleFollow.Enabled,
		At:      defaultStaleFollowAt,
	}
	if s.StaleFollow != nil {
		stale.At = normalizeRoutineClock(s.StaleFollow.At, defaultStaleFollowAt)
	}

	proactive = &RoutineConfig{
		Enabled:       s.ProactiveCheckin != nil && s.ProactiveCheckin.Enabled,
		StartAt:       defaultProactiveStartAt,
		EndAt:         defaultProactiveEndAt,
		IntervalHours: defaultProactiveIntervalHours,
	}
	if s.ProactiveCheckin != nil {
		proactive.StartAt, proactive.EndAt = normalizeProactiveWindow(s.ProactiveCheckin.StartAt, s.ProactiveCheckin.EndAt)
		proactive.IntervalHours = normalizeProactiveInterval(s.ProactiveCheckin.IntervalHours)
		proactive.Prompt = normalizeRoutinePrompt(s.ProactiveCheckin.Prompt)
	}
	return morning, weekly, stale, proactive
}

// normalizeRoutines validates incoming routine configs and preserves previous
// values whenever a field is omitted (nil) by an older client.
func (s *Settings) normalizeRoutines(prev Settings) {
	if s.MorningBrief == nil {
		s.MorningBrief = cloneRoutineConfig(prev.MorningBrief)
	} else {
		s.MorningBrief = &RoutineConfig{
			Enabled: s.MorningBrief.Enabled,
			At:      normalizeRoutineClock(s.MorningBrief.At, defaultMorningBriefAt),
		}
	}
	if s.WeeklyReview == nil {
		s.WeeklyReview = cloneRoutineConfig(prev.WeeklyReview)
	} else {
		s.WeeklyReview = &RoutineConfig{
			Enabled: s.WeeklyReview.Enabled,
			Day:     normalizeRoutineDay(s.WeeklyReview.Day, defaultWeeklyReviewDay),
			At:      normalizeRoutineClock(s.WeeklyReview.At, defaultWeeklyReviewAt),
		}
	}
	if s.StaleFollow == nil {
		s.StaleFollow = cloneRoutineConfig(prev.StaleFollow)
	} else {
		s.StaleFollow = &RoutineConfig{
			Enabled: s.StaleFollow.Enabled,
			At:      normalizeRoutineClock(s.StaleFollow.At, defaultStaleFollowAt),
		}
	}
	if s.ProactiveCheckin == nil {
		s.ProactiveCheckin = cloneRoutineConfig(prev.ProactiveCheckin)
	} else {
		startAt, endAt := normalizeProactiveWindow(s.ProactiveCheckin.StartAt, s.ProactiveCheckin.EndAt)
		s.ProactiveCheckin = &RoutineConfig{
			Enabled:       s.ProactiveCheckin.Enabled,
			StartAt:       startAt,
			EndAt:         endAt,
			IntervalHours: normalizeProactiveInterval(s.ProactiveCheckin.IntervalHours),
			Prompt:        normalizeRoutinePrompt(s.ProactiveCheckin.Prompt),
		}
	}
}

func (sp *Super) loadRoutineStateLocked(kind string) routineState {
	if sp.routineStates != nil {
		if rs, ok := sp.routineStates[kind]; ok && rs != nil {
			return cloneRoutineState(*rs)
		}
	}
	if kind == routineProactiveCheckin && sp.proactiveState != nil {
		return cloneRoutineState(*sp.proactiveState)
	}
	if sp.db == nil {
		return routineState{}
	}
	var raw string
	if sp.db.QueryRow(`SELECT v FROM kv WHERE k=?`, routineKVPrefix+kind).Scan(&raw) != nil || strings.TrimSpace(raw) == "" {
		return routineState{}
	}
	var rs routineState
	if err := json.Unmarshal([]byte(raw), &rs); err != nil {
		// Tolerate plain date string if ever stored directly.
		rs = routineState{Date: strings.TrimSpace(raw)}
	}
	cp := cloneRoutineState(rs)
	if sp.routineStates == nil {
		sp.routineStates = map[string]*routineState{}
	}
	sp.routineStates[kind] = &cp
	if kind == routineProactiveCheckin && sp.proactiveState == nil {
		pc := cloneRoutineState(rs)
		sp.proactiveState = &pc
	}
	return cloneRoutineState(rs)
}

func (sp *Super) loadRoutineState(kind string) routineState {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.loadRoutineStateLocked(kind)
}

func (sp *Super) saveRoutineStateLocked(kind string, rs routineState) {
	cp := cloneRoutineState(rs)
	if sp.routineDates == nil {
		sp.routineDates = map[string]string{}
	}
	sp.routineDates[kind] = cp.Date
	if sp.routineStates == nil {
		sp.routineStates = map[string]*routineState{}
	}
	sp.routineStates[kind] = &cp
	if kind == routineProactiveCheckin {
		pc := cloneRoutineState(cp)
		sp.proactiveState = &pc
	}
	if sp.db == nil {
		return
	}
	b, err := json.Marshal(cp)
	if err != nil {
		return
	}
	_, _ = sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, routineKVPrefix+kind, string(b))
}

func (sp *Super) saveRoutineState(kind string, rs routineState) {
	sp.mu.Lock()
	sp.saveRoutineStateLocked(kind, rs)
	sp.mu.Unlock()
}

func (sp *Super) recordRoutineSkipped(kind, today string, now time.Time) {
	sp.mu.Lock()
	prev := sp.loadRoutineStateLocked(kind)
	end := now
	next := routineState{
		Date:    today,
		Outcome: "skipped",
		At:      now,
		Runs: prependTimerRun(prev.Runs, TimerRun{
			FiredAt: now,
			EndedAt: &end,
			Status:  timerRunStatusSkipped,
		}),
	}
	sp.saveRoutineStateLocked(kind, next)
	sp.mu.Unlock()
}

func (sp *Super) routineDoneOnDate(kind, today string) (done bool, prev routineState) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.routineDates != nil {
		if d, ok := sp.routineDates[kind]; ok && d == today {
			return true, sp.loadRoutineStateLocked(kind)
		}
	}
	rs := sp.loadRoutineStateLocked(kind)
	if sp.routineDates == nil {
		sp.routineDates = map[string]string{}
	}
	if sp.routineDates[kind] == "" {
		sp.routineDates[kind] = rs.Date
	}
	return sp.routineDates[kind] == today, rs
}

func routineDueAt(kind string, cfg *RoutineConfig, now time.Time) bool {
	if cfg == nil || !cfg.Enabled {
		return false
	}
	switch kind {
	case routineMorningBrief:
		// Every day.
	case routineWeeklyReview:
		wd, ok := weekdayNames[normalizeRoutineDay(cfg.Day, defaultWeeklyReviewDay)]
		if !ok || now.Weekday() != wd {
			return false
		}
	case routineStaleFollow:
		wd := now.Weekday()
		if wd == time.Saturday || wd == time.Sunday {
			return false
		}
	default:
		return false
	}
	h, m, ok := parseRoutineClock(cfg.At)
	if !ok {
		return false
	}
	sched := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	return !now.Before(sched) && now.Before(sched.Add(routineCatchupWindow))
}

// checkRoutines runs on every Super tick: fast no-op unless an enabled routine
// enters its daily/weekly local-time window and has not yet been evaluated today.
func (sp *Super) checkRoutines(ctx context.Context, live map[string]liveAgent, queued bool) {
	sp.checkRoutinesAt(ctx, time.Now(), live, queued)
}

func cloneRoutineState(rs routineState) routineState {
	rs.StandingKeys = slices.Clone(rs.StandingKeys)
	rs.Runs = cloneTimerRuns(rs.Runs)
	return rs
}

func (sp *Super) getProactiveState() routineState {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.proactiveState != nil {
		return cloneRoutineState(*sp.proactiveState)
	}
	rs := sp.loadRoutineStateLocked(routineProactiveCheckin)
	cp := cloneRoutineState(rs)
	sp.proactiveState = &cp
	return rs
}

func (sp *Super) saveProactiveState(rs routineState) {
	sp.mu.Lock()
	sp.saveRoutineStateLocked(routineProactiveCheckin, rs)
	sp.mu.Unlock()
}

func proactiveInWindow(cfg *RoutineConfig, now time.Time) bool {
	if cfg == nil || !cfg.Enabled {
		return false
	}
	startStr, endStr := normalizeProactiveWindow(cfg.StartAt, cfg.EndAt)
	sh, sm, okS := parseRoutineClock(startStr)
	eh, em, okE := parseRoutineClock(endStr)
	if !okS || !okE {
		return false
	}
	start := time.Date(now.Year(), now.Month(), now.Day(), sh, sm, 0, 0, now.Location())
	end := time.Date(now.Year(), now.Month(), now.Day(), eh, em, 0, 0, now.Location())
	if !end.After(start) {
		return false
	}
	return !now.Before(start) && !now.After(end)
}

func proactiveDueAt(cfg *RoutineConfig, prev routineState, now time.Time) bool {
	if !proactiveInWindow(cfg, now) {
		return false
	}
	if prev.At.IsZero() {
		return false
	}
	interval := time.Duration(normalizeProactiveInterval(cfg.IntervalHours)) * time.Hour
	if now.Before(prev.At) || now.Sub(prev.At) < interval {
		return false
	}
	return true
}

func (sp *Super) checkRoutinesAt(_ context.Context, now time.Time, _ map[string]liveAgent, _ bool) {
	sp.mu.Lock()
	if sp.dream != nil || sp.handover != nil || sp.isHubUpdatingLocked() || sp.st.Settings.Paused {
		sp.mu.Unlock()
		return
	}
	morningCfg, weeklyCfg, staleCfg, proactiveCfg := sp.st.Settings.effectiveRoutines()
	sp.mu.Unlock()

	type item struct {
		kind string
		cfg  *RoutineConfig
	}
	items := []item{
		{routineMorningBrief, morningCfg},
		{routineWeeklyReview, weeklyCfg},
		{routineStaleFollow, staleCfg},
	}

	today := now.Format("2006-01-02")

	// When morning_brief and weekly_review are both enabled and due at the exact
	// same scheduled clock on the same day (e.g. Monday 09:00), evaluate both
	// pure-Go gates together and merge into a single combined trigger if both
	// fire, avoiding back-to-back briefing noise.
	mergedHandled := false
	if routineDueAt(routineMorningBrief, morningCfg, now) &&
		routineDueAt(routineWeeklyReview, weeklyCfg, now) &&
		morningCfg.At == weeklyCfg.At {
		mDone, mPrev := sp.routineDoneOnDate(routineMorningBrief, today)
		wDone, _ := sp.routineDoneOnDate(routineWeeklyReview, today)
		if !mDone && !wDone {
			mergedHandled = true
			var prevTriggered time.Time
			if mPrev.Outcome == "triggered" {
				prevTriggered = mPrev.At
			}
			mSig := sp.evalMorningBriefGate(now, prevTriggered)
			wSig := sp.evalWeeklyReviewGate(now)

			switch {
			case mSig.Fired && wSig.Fired:
				prompt := buildCombinedMorningWeeklyPrompt(sp.cliBin(), now, mSig.Summary, wSig.Summary)
				sp.mu.Lock()
				already := sp.routineDates != nil && (sp.routineDates[routineMorningBrief] == today || sp.routineDates[routineWeeklyReview] == today)
				if !already {
					if sp.routineDates == nil {
						sp.routineDates = map[string]string{}
					}
					sp.routineDates[routineMorningBrief] = today
					sp.routineDates[routineWeeklyReview] = today
					trig := sp.ingestLocked("system", mainThread, "routine:"+routineMorningWeekly, prompt, "routine:"+routineMorningWeekly+":"+today, "", "routine:"+routineMorningWeekly)
					run := routineTriggeredRun(trig, now)
					for _, rk := range []string{routineMorningBrief, routineWeeklyReview} {
						prevRS := sp.loadRoutineStateLocked(rk)
						nextRS := routineState{
							Date:    today,
							Outcome: "triggered",
							At:      now,
							Runs:    prevRS.Runs,
						}
						if run != nil {
							nextRS.Runs = prependTimerRun(prevRS.Runs, *run)
						}
						sp.saveRoutineStateLocked(rk, nextRS)
					}
				}
				sp.mu.Unlock()
			case mSig.Fired:
				sp.recordRoutineSkipped(routineWeeklyReview, today, now)
				sp.fireSingleRoutine(routineMorningBrief, today, now, mSig.Summary)
			case wSig.Fired:
				sp.recordRoutineSkipped(routineMorningBrief, today, now)
				sp.fireSingleRoutine(routineWeeklyReview, today, now, wSig.Summary)
			default:
				sp.recordRoutineSkipped(routineMorningBrief, today, now)
				sp.recordRoutineSkipped(routineWeeklyReview, today, now)
			}
		}
	}

	for _, it := range items {
		if mergedHandled && (it.kind == routineMorningBrief || it.kind == routineWeeklyReview) {
			continue
		}
		if !routineDueAt(it.kind, it.cfg, now) {
			continue
		}
		done, prev := sp.routineDoneOnDate(it.kind, today)
		if done {
			continue
		}

		var sig routineSignal
		switch it.kind {
		case routineMorningBrief:
			var prevTriggered time.Time
			if prev.Outcome == "triggered" {
				prevTriggered = prev.At
			}
			sig = sp.evalMorningBriefGate(now, prevTriggered)
		case routineWeeklyReview:
			sig = sp.evalWeeklyReviewGate(now)
		case routineStaleFollow:
			sig = sp.evalStaleFollowGate(now)
		}

		if !sig.Fired {
			sp.recordRoutineSkipped(it.kind, today, now)
			continue
		}
		sp.fireSingleRoutine(it.kind, today, now, sig.Summary)
	}

	if proactiveInWindow(proactiveCfg, now) {
		prev := sp.getProactiveState()
		if prev.At.IsZero() {
			// Anchor the cooldown baseline on the first in-window observation so
			// newly enabled proactive check-ins wait at least one full interval
			// instead of firing immediately on a user's first chat.
			sp.saveProactiveState(routineState{
				Date:            today,
				Outcome:         "baseline",
				At:              now,
				LastTriggeredAt: prev.LastTriggeredAt,
				StandingKeys:    prev.StandingKeys,
				Runs:            prev.Runs,
			})
		} else if proactiveDueAt(proactiveCfg, prev, now) {
			sig, nextStanding := sp.evalProactiveCheckinGate(now, proactiveCfg, prev)
			if !sig.Fired {
				end := now
				sp.saveProactiveState(routineState{
					Date:            today,
					Outcome:         "skipped",
					At:              now,
					LastTriggeredAt: prev.LastTriggeredAt,
					StandingKeys:    nextStanding,
					Runs: prependTimerRun(prev.Runs, TimerRun{
						FiredAt: now,
						EndedAt: &end,
						Status:  timerRunStatusSkipped,
					}),
				})
			} else {
				sp.fireProactiveRoutine(today, now, proactiveCfg, sig.Summary, nextStanding)
			}
		}
	}
}

func routineTriggeredRun(trig *Trigger, now time.Time) *TimerRun {
	if trig == nil {
		return nil
	}
	run := TimerRun{
		TriggerID: trig.ID,
		FiredAt:   now,
		Status:    timerRunStatusRunning,
	}
	if trig.Status == "ignored" {
		end := now
		run.EndedAt = &end
		run.Status = timerRunStatusSilent
	}
	return &run
}

func (sp *Super) fireProactiveRoutine(today string, now time.Time, cfg *RoutineConfig, signals []string, standingKeys []string) {
	prompt := buildProactiveCheckinPrompt(sp.cliBin(), now, cfg.Prompt, signals)
	sp.mu.Lock()
	if sp.proactiveState != nil && !proactiveDueAt(cfg, *sp.proactiveState, now) {
		sp.mu.Unlock()
		return
	}
	prev := sp.loadRoutineStateLocked(routineProactiveCheckin)
	key := "routine:" + routineProactiveCheckin + ":" + now.Format("2006-01-02T15:04")
	trig := sp.ingestLocked("system", mainThread, "routine:"+routineProactiveCheckin, prompt, key, "", "routine:"+routineProactiveCheckin)
	nextState := routineState{
		Date:            today,
		Outcome:         "triggered",
		At:              now,
		LastTriggeredAt: now,
		StandingKeys:    slices.Clone(standingKeys),
		Runs:            prev.Runs,
	}
	if run := routineTriggeredRun(trig, now); run != nil {
		nextState.Runs = prependTimerRun(prev.Runs, *run)
	}
	sp.saveRoutineStateLocked(routineProactiveCheckin, nextState)
	sp.mu.Unlock()
}

func (sp *Super) fireSingleRoutine(kind, today string, now time.Time, signals []string) {
	prompt := buildRoutinePrompt(sp.cliBin(), kind, now, signals)
	sp.mu.Lock()
	if sp.routineDates != nil && sp.routineDates[kind] == today {
		sp.mu.Unlock()
		return
	}
	if sp.routineDates == nil {
		sp.routineDates = map[string]string{}
	}
	sp.routineDates[kind] = today
	prev := sp.loadRoutineStateLocked(kind)
	trig := sp.ingestLocked("system", mainThread, "routine:"+kind, prompt, "routine:"+kind+":"+today, "", "routine:"+kind)
	nextState := routineState{
		Date:    today,
		Outcome: "triggered",
		At:      now,
		Runs:    prev.Runs,
	}
	if run := routineTriggeredRun(trig, now); run != nil {
		nextState.Runs = prependTimerRun(prev.Runs, *run)
	}
	sp.saveRoutineStateLocked(kind, nextState)
	sp.mu.Unlock()
}

// ---------------------------------------------------------------- pure-Go zero-token gates

type datedFile struct {
	Name string
	Mod  time.Time
}

func listNonEmptyMarkdown(dir string) []datedFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []datedFile
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".md") {
			continue
		}
		p := filepath.Join(dir, name)
		fi, err := de.Info()
		if err != nil || fi.Size() == 0 {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil || strings.TrimSpace(string(b)) == "" {
			continue
		}
		out = append(out, datedFile{Name: name, Mod: fi.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func listOpenTaskMarkdown(dir string) []datedFile {
	all := listNonEmptyMarkdown(dir)
	if len(all) == 0 {
		return nil
	}
	out := make([]datedFile, 0, len(all))
	for _, f := range all {
		if isTasksIndexName(f.Name) {
			continue
		}
		out = append(out, f)
	}
	return out
}

func parseDreamJournalTime(name string, fallback time.Time, loc *time.Location) time.Time {
	base := strings.TrimSuffix(name, ".md")
	if t, err := time.ParseInLocation("2006-01-02-1504", base, loc); err == nil {
		return t
	}
	if t, err := time.ParseInLocation("2006-01-02", base, loc); err == nil {
		return t
	}
	return fallback
}

var dreamNegationTokens = []string{
	"无异常", "没有异常", "未发现异常", "未发现环境异常", "无环境异常",
	"无待关注", "无告警", "无风险", "无报错", "无失败", "无需处理",
	"一切正常", "均正常", "0 error", "no anomalies", "no anomaly",
	"no issues", "no warnings", "nothing needs attention",
	// Routine cleanup / normal inventory phrasing should never trigger anomaly alerts.
	"已清理", "已删除", "已回收", "已归档", "已清除", "常规清理", "常规巡检",
	"cleaned up", "cleaned ", "pruned ", "removed stale", "routine cleanup", "normal inventory",
}

var dreamExplicitAttentionPrefixes = []string{
	dreamAttentionPrefixZH,
	"待关注:",
	dreamAttentionPrefixEN,
	"attention：",
	"环境异常：",
	"环境异常:",
	"anomaly:",
	"anomaly：",
}

var dreamAttentionTokens = []string{
	"待关注", "环境异常", "需关注", "需处理", "待处理", "待拍板", "待确认",
	"告警", "告急", "空间不足", "磁盘告急", "磁盘已满", "占盘过高", "异常", "警告",
	"报错", "超时", "泄漏", "风险",
	"warning", "alert", "anomaly", "needs attention", "action required",
	"disk full", "failed", "error", "todo", "fixme", "⚠",
}

func hasDreamExplicitAttentionPrefix(l string) bool {
	for _, p := range dreamExplicitAttentionPrefixes {
		if _, ok := trimDreamPrefix(l, p); ok {
			return true
		}
	}
	return false
}

func dreamAttentionLines(content string) []string {
	var explicit []string
	var fallback []string
	for _, raw := range strings.Split(content, "\n") {
		l := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), ">-*• "))
		if l == "" || strings.HasPrefix(l, "#") || isDreamStatsLine(l) {
			continue
		}
		if isDreamStructuredLine(l) || hasDreamExplicitAttentionPrefix(l) {
			if len(explicit) < 3 {
				explicit = append(explicit, clip(oneLine(l), 140))
			}
			continue
		}
		low := strings.ToLower(l)
		negated := false
		for _, neg := range dreamNegationTokens {
			if strings.Contains(low, neg) {
				negated = true
				break
			}
		}
		if negated {
			continue
		}
		matched := false
		for _, tok := range dreamAttentionTokens {
			if strings.Contains(low, tok) {
				matched = true
				break
			}
		}
		if matched && len(fallback) < 3 {
			fallback = append(fallback, clip(oneLine(l), 140))
		}
	}
	if len(explicit) > 0 {
		return explicit
	}
	return fallback
}

func (sp *Super) latestDreamAttention(since time.Time, loc *time.Location) (string, []string) {
	dreamsDir := filepath.Join(sp.routerDir(), "dreams")
	entries, err := os.ReadDir(dreamsDir)
	if err != nil {
		return "", nil
	}
	type cand struct {
		name string
		path string
		at   time.Time
	}
	var newest *cand
	for _, de := range entries {
		if de.IsDir() || strings.HasPrefix(de.Name(), ".") || !strings.HasSuffix(de.Name(), ".md") {
			continue
		}
		fi, err := de.Info()
		if err != nil || fi.Size() == 0 {
			continue
		}
		at := parseDreamJournalTime(de.Name(), fi.ModTime(), loc)
		if newest == nil || at.After(newest.at) || (at.Equal(newest.at) && de.Name() > newest.name) {
			newest = &cand{name: de.Name(), path: filepath.Join(dreamsDir, de.Name()), at: at}
		}
	}
	if newest == nil || newest.at.Before(since) {
		return "", nil
	}
	b, err := os.ReadFile(newest.path)
	if err != nil {
		return "", nil
	}
	hits := dreamAttentionLines(string(b))
	if len(hits) == 0 {
		return "", nil
	}
	return newest.name, hits
}

func joinClipNames(names []string, limit int) string {
	if len(names) <= limit {
		return strings.Join(names, "、")
	}
	return fmt.Sprintf("%s 等 %d 项", strings.Join(names[:limit], "、"), len(names))
}

func formatAgeZH(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%d 分钟", max(1, int(d/time.Minute)))
	}
	if d < 48*time.Hour {
		return fmt.Sprintf("%d 小时", int(d/time.Hour))
	}
	return fmt.Sprintf("%d 天", int(d/(24*time.Hour)))
}

func formatPendingSignalLine(items []PendingItem) string {
	if len(items) == 0 {
		return ""
	}
	ids := make([]string, 0, len(items))
	for _, p := range items {
		if p.ID != "" {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	return fmt.Sprintf("当前已有独立待拍板/待确认卡片（%d 项：%s）", len(ids), joinClipNames(ids, 6))
}

func dedupStrings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// evalMorningBriefGate checks near-24h signals purely in Go (0 tokens):
// (a) open tasks in memory/tasks/ or tasks completed in memory/tasks/done/ within 24h,
// (b) recent 24h worker activity (running/finished/errored/reported),
// (c) latest dreams/ journal (within 24h) containing attention items or env anomalies,
// (d) pure main-chat activity only when no other substantive signal exists AND
//
//	at least morningBriefPureChatMinUserMsgs (3) human messages occurred in 24h
//	(preventing a single casual "hello" from waking the Router the next morning).
func (sp *Super) evalMorningBriefGate(now time.Time, prevTriggeredAt time.Time) routineSignal {
	since := now.Add(-24 * time.Hour)
	var summary []string

	// (a) Open tasks and near-24h completed tasks.
	openFiles := listOpenTaskMarkdown(filepath.Join(sp.memDir(), "tasks"))
	if len(openFiles) > 0 {
		names := make([]string, 0, len(openFiles))
		for _, f := range openFiles {
			names = append(names, f.Name)
		}
		summary = append(summary, fmt.Sprintf("未关闭任务（%d 项）：%s", len(names), joinClipNames(names, 6)))
	}
	doneFiles := listNonEmptyMarkdown(filepath.Join(sp.memDir(), "tasks", "done"))
	var recentDone24h []datedFile
	for _, f := range doneFiles {
		if !f.Mod.Before(since) {
			recentDone24h = append(recentDone24h, f)
		}
	}
	sort.Slice(recentDone24h, func(i, j int) bool { return recentDone24h[i].Mod.After(recentDone24h[j].Mod) })
	if len(recentDone24h) > 0 {
		names := make([]string, 0, len(recentDone24h))
		for _, f := range recentDone24h {
			names = append(names, f.Name)
		}
		summary = append(summary, fmt.Sprintf("近 24h 完工归档（%d 项）：%s", len(names), joinClipNames(names, 6)))
	}

	// (b) Recent 24h worker activity or main session activity.
	sp.mu.Lock()
	var workerNotes []string
	workerNames := make([]string, 0, len(sp.st.Workers))
	for name := range sp.st.Workers {
		workerNames = append(workerNames, name)
	}
	sort.Strings(workerNames)
	for _, name := range workerNames {
		w := sp.st.Workers[name]
		if w == nil {
			continue
		}
		active := !w.Ended
		recent := (!w.CreatedAt.IsZero() && !w.CreatedAt.Before(since)) ||
			(!w.ReportAt.IsZero() && !w.ReportAt.Before(since))
		if active || recent {
			lbl := w.Name
			if w.Label != "" {
				lbl = fmt.Sprintf("%s(%s)", w.Label, w.Name)
			}
			workerNotes = append(workerNotes, fmt.Sprintf("%s[%s]", lbl, w.Status))
		}
	}

	userMsgs := 0
	collieMsgs := 0
	workerEvents := 0
	sawUserAfterPrev := false
	if !prevTriggeredAt.IsZero() {
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			e := sp.st.Entries[i]
			if e.At.Before(prevTriggeredAt) {
				break
			}
			if e.Role == "user" {
				sawUserAfterPrev = true
				break
			}
		}
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e.At.Before(since) {
			break
		}
		switch e.Role {
		case "user":
			userMsgs++
		case "collie":
			// Skip self-echo from yesterday's morning briefing reply if no human spoke after it.
			if !sawUserAfterPrev && !prevTriggeredAt.IsZero() && !e.At.Before(prevTriggeredAt) && e.At.Sub(prevTriggeredAt) < 5*time.Minute {
				continue
			}
			collieMsgs++
		case "event":
			if e.Tone == "done" || e.Tone == "error" || e.Tone == "blocked" || e.Tone == "spawn" {
				workerEvents++
			}
		}
	}
	workerTriggers := 0
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if t.At.Before(since) {
			break
		}
		if t.Source == "worker" {
			workerTriggers++
		}
	}
	pendingItems := sp.pendingLocked(now)
	var todayTimers []string
	ny, nm, nd := now.Date()
	for _, tm := range sortedTimers(sp.st.Timers) {
		if tm == nil || !tm.Enabled || tm.NextRun.IsZero() {
			continue
		}
		nr := tm.NextRun.In(now.Location())
		ty, tmMonth, td := nr.Date()
		if ty == ny && tmMonth == nm && td == nd && !nr.Before(now) {
			todayTimers = append(todayTimers, fmt.Sprintf("%s %s", nr.Format("15:04"), clip(oneLine(tm.Text), 32)))
		}
	}
	sp.mu.Unlock()

	if len(workerNotes) > 0 || workerEvents > 0 || workerTriggers > 0 {
		if len(workerNotes) > 0 {
			summary = append(summary, fmt.Sprintf("近 24h worker 动态：%s", joinClipNames(workerNotes, 6)))
		} else {
			summary = append(summary, fmt.Sprintf("近 24h 有 %d 条 worker 完工/汇报/异常事件", max(workerEvents, workerTriggers)))
		}
	}

	// (c) Latest dreams/ journal attention or environment anomalies.
	if dreamName, hits := sp.latestDreamAttention(since, now.Location()); dreamName != "" {
		summary = append(summary, fmt.Sprintf("做梦日志 dreams/%s 记录待关注/异常：%s", dreamName, strings.Join(hits, "；")))
	}

	// (d) Chat activity: attach as context whenever substantive signals exist,
	// or fire on pure chat only when human engagement reached multi-turn depth.
	if len(summary) > 0 {
		if userMsgs > 0 || collieMsgs > 0 {
			summary = append(summary, fmt.Sprintf("近 24h 主会话活跃（用户 %d 条、Collie %d 条）", userMsgs, collieMsgs))
		}
	} else if userMsgs >= morningBriefPureChatMinUserMsgs {
		summary = append(summary, fmt.Sprintf("近 24h 主会话活跃（用户 %d 条、Collie %d 条）", userMsgs, collieMsgs))
	}

	if len(summary) == 0 {
		return routineSignal{Fired: false}
	}
	if line := formatPendingSignalLine(pendingItems); line != "" {
		summary = append(summary, line)
	}
	if len(todayTimers) > 0 {
		summary = append(summary, fmt.Sprintf("今日待触发定时（%d 项）：%s", len(todayTimers), joinClipNames(todayTimers, 5)))
	}
	return routineSignal{Fired: true, Summary: summary}
}

// evalWeeklyReviewGate checks weekly signals purely in Go (0 tokens):
// (a) completed tasks archived in memory/tasks/done/ within the last 7 days,
// (b) open tasks in memory/tasks/ untouched for >= 3 days.
func (sp *Super) evalWeeklyReviewGate(now time.Time) routineSignal {
	doneCutoff := now.Add(-7 * 24 * time.Hour)
	staleCutoff := now.Add(-3 * 24 * time.Hour)
	var summary []string

	doneFiles := listNonEmptyMarkdown(filepath.Join(sp.memDir(), "tasks", "done"))
	var recentDone []datedFile
	for _, f := range doneFiles {
		if !f.Mod.Before(doneCutoff) {
			recentDone = append(recentDone, f)
		}
	}
	sort.Slice(recentDone, func(i, j int) bool { return recentDone[i].Mod.After(recentDone[j].Mod) })
	if len(recentDone) > 0 {
		names := make([]string, 0, len(recentDone))
		for _, f := range recentDone {
			names = append(names, f.Name)
		}
		summary = append(summary, fmt.Sprintf("近 7 天完工归档（%d 项）：%s", len(names), joinClipNames(names, 8)))
	}

	openFiles := listOpenTaskMarkdown(filepath.Join(sp.memDir(), "tasks"))
	var hanging []datedFile
	for _, f := range openFiles {
		if !f.Mod.After(staleCutoff) {
			hanging = append(hanging, f)
		}
	}
	sort.Slice(hanging, func(i, j int) bool { return hanging[i].Mod.Before(hanging[j].Mod) })
	if len(hanging) > 0 {
		parts := make([]string, 0, len(hanging))
		for _, f := range hanging {
			parts = append(parts, fmt.Sprintf("%s（%s未更新）", f.Name, formatAgeZH(now.Sub(f.Mod))))
		}
		summary = append(summary, fmt.Sprintf("挂起超 3 天任务（%d 项）：%s", len(parts), joinClipNames(parts, 6)))
	}

	if len(summary) == 0 {
		return routineSignal{Fired: false}
	}
	sp.mu.Lock()
	pendingItems := sp.pendingLocked(now)
	sp.mu.Unlock()
	if line := formatPendingSignalLine(pendingItems); line != "" {
		summary = append(summary, line)
	}
	return routineSignal{Fired: true, Summary: summary}
}

// evalStaleFollowGate checks stale items purely in Go (0 tokens):
// (a) pending --opt / --check items unanswered for >= 24 hours,
// (b) open tasks in memory/tasks/ untouched for >= 48 hours.
func (sp *Super) evalStaleFollowGate(now time.Time) routineSignal {
	pendingCutoff := now.Add(-24 * time.Hour)
	taskCutoff := now.Add(-48 * time.Hour)
	var summary []string

	const staleFollowPendingMaxAge = 7 * 24 * time.Hour
	sp.mu.Lock()
	pending := sp.pendingForThreadWithMaxAgeLocked(mainThread, now, staleFollowPendingMaxAge)
	sp.mu.Unlock()
	var stalePending []PendingItem
	for _, p := range pending {
		if !p.At.IsZero() && !p.At.After(pendingCutoff) {
			stalePending = append(stalePending, p)
		}
	}
	if len(stalePending) > 0 {
		parts := make([]string, 0, min(len(stalePending), 5))
		for i, p := range stalePending {
			if i >= 5 {
				break
			}
			parts = append(parts, fmt.Sprintf("%s（已等 %s：%s）", p.ID, formatAgeZH(now.Sub(p.At)), clip(oneLine(p.Summary), 48)))
		}
		summary = append(summary, fmt.Sprintf("超 24h 待拍板/待确认（%d 项）：%s", len(stalePending), strings.Join(parts, "；")))
	}

	openFiles := listOpenTaskMarkdown(filepath.Join(sp.memDir(), "tasks"))
	var staleTasks []datedFile
	for _, f := range openFiles {
		if !f.Mod.After(taskCutoff) {
			staleTasks = append(staleTasks, f)
		}
	}
	sort.Slice(staleTasks, func(i, j int) bool { return staleTasks[i].Mod.Before(staleTasks[j].Mod) })
	if len(staleTasks) > 0 {
		parts := make([]string, 0, len(staleTasks))
		for _, f := range staleTasks {
			parts = append(parts, fmt.Sprintf("%s（%s未更新）", f.Name, formatAgeZH(now.Sub(f.Mod))))
		}
		summary = append(summary, fmt.Sprintf("超 48h 未推进任务（%d 项）：%s", len(parts), joinClipNames(parts, 6)))
	}

	if len(summary) == 0 {
		return routineSignal{Fired: false}
	}
	return routineSignal{Fired: true, Summary: summary}
}

func isProactiveCollabSource(source string) bool {
	s := strings.ToLower(strings.TrimSpace(source))
	switch s {
	case "github", "gitlab", "feishu", "lark", "peer":
		return true
	}
	return strings.HasPrefix(s, "webhook:") || strings.HasPrefix(s, "peer:")
}

func hasUnseenStandingKey(cur, prev []string) bool {
	if len(cur) == 0 {
		return false
	}
	seen := make(map[string]struct{}, len(prev))
	for _, k := range prev {
		seen[k] = struct{}{}
	}
	for _, k := range cur {
		if _, ok := seen[k]; !ok {
			return true
		}
	}
	return false
}

func intersectStandingKeys(prev, cur []string) []string {
	if len(prev) == 0 || len(cur) == 0 {
		return nil
	}
	curSet := make(map[string]struct{}, len(cur))
	for _, k := range cur {
		curSet[k] = struct{}{}
	}
	var out []string
	for _, k := range prev {
		if _, ok := curSet[k]; ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return dedupStrings(out)
}

// evalProactiveCheckinGate evaluates daytime proactive check-in signals purely
// in Go (0 tokens) with strict anti-repeat silence:
// (1) Standing signals from memory/okr.md (ready/confirm plans, or stale >48h
//
//	unfinished goals) and memory/tasks/ (open tasks idle >=24h) fire only
//	when newly entering that state (tracked via StandingKeys).
//
// (2) Delta signals strictly newer than LastTriggeredAt (recent completed tasks,
//
//	worker completions/reports/blocks, and external collaboration triggers —
//	never plain chat messages or Collie's own replies alone).
//
// Returns Fired=false whenever no substantive work signal has occurred since the last check-in.
func (sp *Super) evalProactiveCheckinGate(now time.Time, cfg *RoutineConfig, prev routineState) (routineSignal, []string) {
	interval := time.Duration(normalizeProactiveInterval(cfg.IntervalHours)) * time.Hour
	since := prev.LastTriggeredAt
	if since.IsZero() {
		lookback := max(interval, 6*time.Hour)
		since = now.Add(-lookback)
	} else if now.Sub(since) > 24*time.Hour {
		since = now.Add(-24 * time.Hour)
	}

	var standingSummary []string
	var standingKeys []string
	var deltaSummary []string

	// (1) Inspect memory/okr.md for ready/confirm deferred plans or stale goals.
	okrUnfinishedTodo := 0
	okrUnfinishedDoing := 0
	okrFlagged := false
	okrPath := filepath.Join(sp.memDir(), "okr.md")
	if fi, err := os.Stat(okrPath); err == nil && !fi.IsDir() && fi.Size() > 0 {
		if f, err := os.Open(okrPath); err == nil {
			rawBytes, readErr := io.ReadAll(io.LimitReader(f, okrMaxReadBytes))
			_ = f.Close()
			if readErr == nil && strings.TrimSpace(string(rawBytes)) != "" {
				_, _, _, plans, counts := parseOKRMarkdown(string(rawBytes), "memory/okr.md")
				okrUnfinishedTodo = counts.Todo
				okrUnfinishedDoing = counts.Doing
				var readyTitles, confirmTitles []string
				for _, p := range plans {
					if p.Status != "todo" {
						continue
					}
					switch p.State {
					case "ready":
						readyTitles = append(readyTitles, p.Title)
						standingKeys = append(standingKeys, "okr:ready:"+p.Title)
					case "confirm":
						confirmTitles = append(confirmTitles, p.Title)
						standingKeys = append(standingKeys, "okr:confirm:"+p.Title)
					}
				}
				if len(readyTitles) > 0 {
					okrFlagged = true
					standingSummary = append(standingSummary, fmt.Sprintf("memory/okr.md 触发条件已就绪（%d 项）：%s", len(readyTitles), joinClipNames(readyTitles, 5)))
				}
				if len(confirmTitles) > 0 {
					okrFlagged = true
					standingSummary = append(standingSummary, fmt.Sprintf("memory/okr.md 待确认计划（%d 项）：%s", len(confirmTitles), joinClipNames(confirmTitles, 5)))
				}
				if (counts.Todo > 0 || counts.Doing > 0) && !fi.ModTime().After(now.Add(-48*time.Hour)) {
					okrFlagged = true
					standingKeys = append(standingKeys, "okr:stale:"+fi.ModTime().UTC().Format(time.RFC3339))
					standingSummary = append(standingSummary, fmt.Sprintf("memory/okr.md 已 %s 未更新（待办 %d 项、进行中 %d 项）", formatAgeZH(now.Sub(fi.ModTime())), counts.Todo, counts.Doing))
				}
			}
		}
	}

	// (2) Inspect memory/tasks/ for idle open tasks (>=24h) and recent completions.
	idleCutoff := now.Add(-24 * time.Hour)
	openFiles := listOpenTaskMarkdown(filepath.Join(sp.memDir(), "tasks"))
	var idleTasks []datedFile
	for _, f := range openFiles {
		if !f.Mod.After(idleCutoff) {
			idleTasks = append(idleTasks, f)
		}
	}
	sort.Slice(idleTasks, func(i, j int) bool { return idleTasks[i].Mod.Before(idleTasks[j].Mod) })
	if len(idleTasks) > 0 {
		parts := make([]string, 0, len(idleTasks))
		for _, f := range idleTasks {
			standingKeys = append(standingKeys, "task:idle:"+f.Name)
			parts = append(parts, fmt.Sprintf("%s（%s未更新）", f.Name, formatAgeZH(now.Sub(f.Mod))))
		}
		standingSummary = append(standingSummary, fmt.Sprintf("闲置超 24h 进行中任务（%d 项）：%s", len(parts), joinClipNames(parts, 6)))
	}

	doneFiles := listNonEmptyMarkdown(filepath.Join(sp.memDir(), "tasks", "done"))
	var recentDone []datedFile
	for _, f := range doneFiles {
		if f.Mod.After(since) {
			recentDone = append(recentDone, f)
		}
	}
	sort.Slice(recentDone, func(i, j int) bool { return recentDone[i].Mod.After(recentDone[j].Mod) })
	if len(recentDone) > 0 {
		names := make([]string, 0, len(recentDone))
		for _, f := range recentDone {
			names = append(names, f.Name)
		}
		deltaSummary = append(deltaSummary, fmt.Sprintf("近期完工归档（%d 项）：%s", len(names), joinClipNames(names, 6)))
	}

	// (3) Inspect recent worker progress, collaboration triggers, and human chat strictly after since.
	sp.mu.Lock()
	var recentWorkers []string
	workerNames := make([]string, 0, len(sp.st.Workers))
	for name := range sp.st.Workers {
		workerNames = append(workerNames, name)
	}
	sort.Strings(workerNames)
	for _, name := range workerNames {
		w := sp.st.Workers[name]
		if w == nil {
			continue
		}
		recent := (!w.CreatedAt.IsZero() && w.CreatedAt.After(since)) ||
			(!w.ReportAt.IsZero() && w.ReportAt.After(since))
		if recent {
			lbl := w.Name
			if w.Label != "" {
				lbl = fmt.Sprintf("%s(%s)", w.Label, w.Name)
			}
			recentWorkers = append(recentWorkers, fmt.Sprintf("%s[%s]", lbl, w.Status))
		}
	}

	userMsgs := 0
	workerEvents := 0
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if !e.At.After(since) {
			break
		}
		switch e.Role {
		case "user":
			userMsgs++
		case "event":
			if e.Tone == "done" || e.Tone == "error" || e.Tone == "blocked" || e.Tone == "spawn" {
				workerEvents++
			}
		}
	}

	workerTriggers := 0
	collabTriggers := 0
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if !t.At.After(since) {
			if t.Source != "system" {
				break
			}
			continue
		}
		if t.Source == "worker" {
			workerTriggers++
		} else if isProactiveCollabSource(t.Source) {
			collabTriggers++
		}
	}
	pendingItems := sp.pendingLocked(now)
	sp.mu.Unlock()

	if len(recentWorkers) > 0 {
		deltaSummary = append(deltaSummary, fmt.Sprintf("近期 worker 进展：%s", joinClipNames(recentWorkers, 6)))
	} else if workerEvents > 0 || workerTriggers > 0 {
		deltaSummary = append(deltaSummary, fmt.Sprintf("近期有 %d 条 worker 完工/汇报/异常事件", max(workerEvents, workerTriggers)))
	}
	if collabTriggers > 0 {
		deltaSummary = append(deltaSummary, fmt.Sprintf("近期有 %d 条外部协作/仓库动态", collabTriggers))
	}

	sort.Strings(standingKeys)
	standingKeys = dedupStrings(standingKeys)

	hasNew := len(deltaSummary) > 0 || hasUnseenStandingKey(standingKeys, prev.StandingKeys)
	if !hasNew {
		return routineSignal{Fired: false}, intersectStandingKeys(prev.StandingKeys, standingKeys)
	}

	var summary []string
	summary = append(summary, standingSummary...)
	summary = append(summary, deltaSummary...)
	if userMsgs > 0 {
		summary = append(summary, fmt.Sprintf("近期主会话有 %d 条新讨论上下文", userMsgs))
	}
	if !okrFlagged && (okrUnfinishedTodo > 0 || okrUnfinishedDoing > 0) {
		summary = append(summary, fmt.Sprintf("memory/okr.md 当前有 %d 项待办、%d 项进行中", okrUnfinishedTodo, okrUnfinishedDoing))
	}
	if len(idleTasks) == 0 && len(openFiles) > 0 {
		names := make([]string, 0, len(openFiles))
		for _, f := range openFiles {
			names = append(names, f.Name)
		}
		summary = append(summary, fmt.Sprintf("当前进行中任务（%d 项）：%s", len(names), joinClipNames(names, 6)))
	}
	if line := formatPendingSignalLine(pendingItems); line != "" {
		summary = append(summary, line)
	}
	return routineSignal{Fired: true, Summary: summary}, standingKeys
}

func buildProactiveCheckinPrompt(bin string, now time.Time, customPrompt string, signals []string) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	stamp := now.Format("2006-01-02 15:04")
	var b strings.Builder
	fmt.Fprintf(&b, "[Official Routine · Proactive Check-in] %s — daytime check-in signals detected:\n", stamp)
	for _, s := range slices.Compact(dedupStrings(signals)) {
		b.WriteString("- " + s + "\n")
	}
	custom := normalizeRoutinePrompt(customPrompt)
	if custom != "" {
		fmt.Fprintf(&b, "Custom check-in instructions from the human:\n%s\n\n"+
			"Cross-check memory/okr.md, memory/tasks/*.md, and memory/messages.md before replying via `%s reply` in the human's language (use one fixed topic title with no date/time prefix; anti-duplicate `--opt` rule: skip `--opt` for any item that already has an open pending decision card earlier in chat).\n"+
			"Proactive nudge guideline: send 1 brief, scannable message whenever this check-in surfaces high-value progress, a blocker or stalled item to move forward, a timely next step, or a useful cross-task insight aligned with the instructions above. Save the human's attention and stay silent when there is no substantive progress, only routine/trivial churn, or points already covered recently in memory/messages.md with nothing new to add.", custom, bin)
		return b.String()
	}
	fmt.Fprintf(&b, "Run a lightweight proactive check-in across memory/okr.md (goals and deferred plans), memory/tasks/*.md (in-progress tasks), memory/messages.md (recent replies), and recent code, project progress, and collaboration context:\n"+
		"1. Progress, loose ends & blockers — check meaningful milestones, discussed-but-unlanded items ready to wrap up, deferred plans worth moving forward, and stalled tasks or blockers that need a nudge.\n"+
		"2. Concrete next moves & cross-task insights — from recent code, project momentum, and collaboration context, distill 1–2 useful, concrete suggestions, blind spots, or cross-task connections worth acting on now (share only what is genuinely relevant; attach 2–4 concise, mutually exclusive `--opt` choices when a decision or one-tap kickoff helps; anti-duplicate `--opt` rule: skip `--opt` for any item that already has an open pending decision card earlier in chat).\n"+
		"Proactive nudge guideline: send 1 brief, scannable message via `%s reply` in the human's language (using one fixed topic title with no date/time prefix) whenever this check-in surfaces high-value progress, a blocker or stalled item to move forward, a timely next step, or a useful cross-task insight that has not been raised recently. Save the human's attention and stay silent when verification shows no substantive progress, only routine/trivial churn, or points already covered recently in memory/messages.md with nothing new to add.", bin)
	return b.String()
}

func buildRoutinePrompt(bin, kind string, now time.Time, signals []string) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	stamp := now.Format("2006-01-02 15:04")
	var b strings.Builder
	switch kind {
	case routineMorningBrief:
		fmt.Fprintf(&b, "[Official Routine · Morning Brief] %s — near-24h signals detected:\n", stamp)
		for _, s := range slices.Compact(dedupStrings(signals)) {
			b.WriteString("- " + s + "\n")
		}
		fmt.Fprintf(&b, "Send a 30-second mobile-scannable morning brief combining big-picture tracks and near-24h progress via `%s reply` in the human's language (use rich blocks like `metrics`/`steps` when helpful; omit any empty section):\n"+
			"1. Active long-term tracks — cross-check memory/notes/*.md and memory/tasks/*.md; one crisp line per active track stating its current stage and what remains to reach the next milestone.\n"+
			"2. Completed in the last 24h — scan memory/tasks/done/ and memory/messages.md; synthesize key numbers and artifact paths instead of dumping a raw log.\n"+
			"3. In-flight & pending decisions — list running workers, blocked items, and any flagged anomalies or skill suggestions from the latest dreams/ journal. Anti-duplicate `--opt` rule: if an item already has an open pending decision card earlier in chat, remind in plain text only and do NOT attach duplicate `--opt` buttons for the same unresolved decision.\n"+
			"4. Today's scheduled checkpoints — list upcoming timers due today (omit if none).\n"+
			"Stay silent if verification shows nothing needs attention.", bin)
	case routineWeeklyReview:
		fmt.Fprintf(&b, "[Official Routine · Weekly Review] %s — weekly signals detected:\n", stamp)
		for _, s := range slices.Compact(dedupStrings(signals)) {
			b.WriteString("- " + s + "\n")
		}
		fmt.Fprintf(&b, "Review the last 7 days of memory/tasks/done/, open memory/tasks/*.md, memory/notes/*.md, and recent dreams/ journals, then send a big-picture weekly review via `%s reply` in the human's language (omit empty sections):\n"+
			"1. Main-track stage transitions — summarize key milestones and stage leaps achieved across active tracks this week with concrete numbers/deliverables.\n"+
			"2. Stalled debt (>7 days idle) & cleanup proposals — surface tasks idle for over a week with concrete continue-vs-close recommendations, attaching concise `--opt` choices (skip `--opt` for any item that already has an open pending decision card earlier in chat so you never duplicate pending buttons).\n"+
			"3. Next week's primary focus — recommend 1–3 top priorities and any candidate Skill or workflow improvements surfaced this week.\n"+
			"Stay silent if nothing substantial needs a recap.", bin)
	case routineStaleFollow:
		fmt.Fprintf(&b, "[Official Routine · Stale Follow-up] %s — stale items detected:\n", stamp)
		for _, s := range slices.Compact(dedupStrings(signals)) {
			b.WriteString("- " + s + "\n")
		}
		fmt.Fprintf(&b, "Check whether these items still need action. If so, send a brief, gentle nudge via `%s reply` in the human's language:\n"+
			"- Anti-duplicate `--opt` rule: for items that already have an open pending decision card earlier in chat (such as unanswered >24h pending cards), remind in plain text referencing the existing card and do NOT attach duplicate `--opt` buttons for the same unresolved decision.\n"+
			"- For stalled open tasks that do not yet have an open pending card, attach 2–4 concise `--opt` choices tailored to the specific items (e.g. continue, defer, or close).\n"+
			"Stay silent if everything is already resolved.", bin)
	}
	return b.String()
}

func buildCombinedMorningWeeklyPrompt(bin string, now time.Time, morningSignals, weeklySignals []string) string {
	bin = orStr(strings.TrimSpace(bin), "collie")
	stamp := now.Format("2006-01-02 15:04")
	merged := make([]string, 0, len(weeklySignals)+len(morningSignals))
	merged = append(merged, weeklySignals...)
	merged = append(merged, morningSignals...)

	var b strings.Builder
	fmt.Fprintf(&b, "[Official Routine · Weekly Review + Morning Brief] %s — weekly & near-24h signals detected (merged):\n", stamp)
	for _, s := range dedupStrings(merged) {
		b.WriteString("- " + s + "\n")
	}
	fmt.Fprintf(&b, "Both Weekly Review and Morning Brief triggered at the same scheduled slot. Send ONE combined, mobile-scannable weekly review + morning brief via `%s reply` in the human's language (do NOT send two separate messages; use rich blocks like `metrics`/`steps` when helpful; omit empty sections):\n"+
		"1. Active long-term tracks & weekly stage transitions — cross-check memory/notes/*.md, memory/tasks/*.md, and the last 7 days of memory/tasks/done/; one line per active track noting its current stage, weekly leap, and gap to the next milestone.\n"+
		"2. Key completions (last 24h & past 7 days) — scan memory/tasks/done/ and memory/messages.md; synthesize key numbers and artifact paths instead of dumping a raw log.\n"+
		"3. In-flight, pending decisions & >7d stalled debt — list running workers, dreams/ anomalies, and tasks idle for over a week with continue-vs-close proposals. Anti-duplicate `--opt` rule: attach concise `--opt` choices only for items without an existing open pending decision card; if an item already has an open pending card earlier in chat, remind in plain text only without duplicating `--opt`.\n"+
		"4. This week's primary focus & today's checkpoints — recommend 1–3 top priorities (plus any candidate Skill improvements) and note upcoming timers due today if any.\n"+
		"Stay silent if verification shows nothing substantial needs attention.", bin)
	return b.String()
}
