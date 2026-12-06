package collie

import (
	"strings"
	"time"
)

// timerRunTargetsForTrigger maps a scheduled trigger (custom timer or official
// recommended routine) to its owning custom timer ID or routine kind(s).
// Non-timer triggers return ("", nil).
func timerRunTargetsForTrigger(t *Trigger) (timerID string, routineKinds []string) {
	if t == nil {
		return "", nil
	}
	if t.Source == "timer" {
		id := strings.TrimSpace(t.Ref)
		if id == "" {
			id = strings.TrimSpace(t.From)
		}
		return id, nil
	}
	if t.Source == "system" {
		ref := strings.TrimSpace(t.Ref)
		if ref == "" {
			ref = strings.TrimSpace(t.From)
		}
		switch ref {
		case "routine:" + routineMorningBrief:
			return "", []string{routineMorningBrief}
		case "routine:" + routineWeeklyReview:
			return "", []string{routineWeeklyReview}
		case "routine:" + routineStaleFollow:
			return "", []string{routineStaleFollow}
		case "routine:" + routineProactiveCheckin:
			return "", []string{routineProactiveCheckin}
		case "routine:" + routineMorningWeekly:
			return "", []string{routineMorningBrief, routineWeeklyReview}
		}
	}
	return "", nil
}

func routineQuoteLabel(ref string) string {
	switch strings.TrimSpace(ref) {
	case "routine:" + routineMorningBrief:
		return "每日晨报"
	case "routine:" + routineWeeklyReview:
		return "每周复盘"
	case "routine:" + routineStaleFollow:
		return "滞留事项轻提醒"
	case "routine:" + routineProactiveCheckin:
		return "主动参谋"
	case "routine:" + routineMorningWeekly:
		return "每周复盘 + 每日晨报"
	default:
		return "推荐定时"
	}
}

func (sp *Super) findTimerLocked(id string) *Timer {
	if sp == nil || sp.st == nil || id == "" {
		return nil
	}
	for _, t := range sp.st.Timers {
		if t != nil && t.ID == id {
			return t
		}
	}
	return nil
}

func (sp *Super) isTimerTriggerRunningLocked(trig *Trigger) bool {
	if sp == nil || trig == nil || trig.ID == "" {
		return false
	}
	timerID, rKinds := timerRunTargetsForTrigger(trig)
	if timerID != "" {
		tm := sp.findTimerLocked(timerID)
		if tm == nil {
			return false
		}
		for i := range tm.Runs {
			if tm.Runs[i].TriggerID == trig.ID {
				return tm.Runs[i].Status == timerRunStatusRunning
			}
		}
		return false
	}
	for _, kind := range rKinds {
		rs := sp.loadRoutineStateLocked(kind)
		for i := range rs.Runs {
			if rs.Runs[i].TriggerID == trig.ID && rs.Runs[i].Status == timerRunStatusRunning {
				return true
			}
		}
	}
	return false
}

// uniquePureTimerTurnTriggerLocked returns the sole scheduled trigger in the
// current router turn only when sp.routerTurnTriggers contains exclusively that
// trigger and no human, worker, webhook, peer, or other timer trigger.
func (sp *Super) uniquePureTimerTurnTriggerLocked() *Trigger {
	if sp == nil || sp.st == nil || len(sp.routerTurnTriggers) == 0 {
		return nil
	}
	var only *Trigger
	for _, tid := range sp.routerTurnTriggers {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		trig := sp.findTriggerLocked(tid)
		if trig == nil {
			return nil
		}
		timerID, rKinds := timerRunTargetsForTrigger(trig)
		if timerID == "" && len(rKinds) == 0 {
			return nil
		}
		if only == nil {
			only = trig
		} else if only.ID != trig.ID {
			return nil
		}
	}
	return only
}

// uniqueRunningTimerTurnTriggerLocked returns the unique currently-running
// scheduled trigger in sp.routerTurnTriggers, rejecting mixed batches that
// contain any non-timer trigger or multiple running scheduled triggers.
func (sp *Super) uniqueRunningTimerTurnTriggerLocked() *Trigger {
	if sp == nil || sp.st == nil || len(sp.routerTurnTriggers) == 0 {
		return nil
	}
	var only *Trigger
	for _, tid := range sp.routerTurnTriggers {
		tid = strings.TrimSpace(tid)
		if tid == "" {
			continue
		}
		trig := sp.findTriggerLocked(tid)
		if trig == nil {
			return nil
		}
		timerID, rKinds := timerRunTargetsForTrigger(trig)
		if timerID == "" && len(rKinds) == 0 {
			return nil
		}
		if !sp.isTimerTriggerRunningLocked(trig) {
			continue
		}
		if only == nil {
			only = trig
		} else if only.ID != trig.ID {
			return nil
		}
	}
	return only
}

func (sp *Super) updateRunsForTriggerLocked(trig *Trigger, fn func(run *TimerRun) bool) {
	if sp == nil || trig == nil || trig.ID == "" {
		return
	}
	timerID, rKinds := timerRunTargetsForTrigger(trig)
	if timerID != "" {
		tm := sp.findTimerLocked(timerID)
		if tm == nil {
			return
		}
		for i := range tm.Runs {
			if tm.Runs[i].TriggerID == trig.ID {
				if fn(&tm.Runs[i]) {
					sp.changedLocked()
				}
				return
			}
		}
		return
	}
	for _, kind := range rKinds {
		rs := sp.loadRoutineStateLocked(kind)
		updated := false
		for i := range rs.Runs {
			if rs.Runs[i].TriggerID == trig.ID {
				if fn(&rs.Runs[i]) {
					updated = true
				}
				break
			}
		}
		if updated {
			sp.saveRoutineStateLocked(kind, rs)
		}
	}
}

func (sp *Super) markTimerRunRepliedLocked(trig *Trigger, entryID, text string, now time.Time, strong bool) {
	if trig == nil || entryID == "" {
		return
	}
	summary := cleanTimerRunSummary(firstLine(text))
	sp.updateRunsForTriggerLocked(trig, func(run *TimerRun) bool {
		switch run.Status {
		case timerRunStatusRunning, timerRunStatusDispatched:
			// Normal active transition.
		case timerRunStatusSilent:
			if !strong {
				return false
			}
		default:
			return false
		}
		end := now
		run.Status = timerRunStatusReplied
		run.EntryID = entryID
		run.Summary = summary
		run.EndedAt = &end
		return true
	})
}

func (sp *Super) attributeTimerReplyLocked(rawReID, effReID, entryID, text string, now time.Time) {
	if sp == nil || entryID == "" {
		return
	}
	if tid := strings.TrimPrefix(strings.TrimSpace(effReID), "#"); tid != "" {
		if trig := sp.findTriggerLocked(tid); trig != nil {
			if timerID, rKinds := timerRunTargetsForTrigger(trig); timerID != "" || len(rKinds) > 0 {
				sp.markTimerRunRepliedLocked(trig, entryID, text, now, true)
				return
			}
		}
	}
	if strings.TrimSpace(rawReID) != "" {
		return
	}
	if onlyTrig := sp.uniquePureTimerTurnTriggerLocked(); onlyTrig != nil {
		sp.markTimerRunRepliedLocked(onlyTrig, entryID, text, now, false)
	}
}

func (sp *Super) markTimerRunDispatchedLocked(trig *Trigger, workerName, summary string, now time.Time) {
	if trig == nil || strings.TrimSpace(workerName) == "" {
		return
	}
	sum := cleanTimerRunSummary(summary)
	sp.updateRunsForTriggerLocked(trig, func(run *TimerRun) bool {
		if run.Status != timerRunStatusRunning {
			return false
		}
		end := now
		run.Status = timerRunStatusDispatched
		run.Worker = strings.TrimSpace(workerName)
		if sum != "" {
			run.Summary = sum
		}
		run.EndedAt = &end
		return true
	})
}

func (sp *Super) settleRunningTimerTriggersLocked(triggerIDs []string, status, summary string, now time.Time) {
	if sp == nil || len(triggerIDs) == 0 {
		return
	}
	sum := cleanTimerRunSummary(summary)
	seen := make(map[string]bool, len(triggerIDs))
	for _, tid := range triggerIDs {
		tid = strings.TrimSpace(tid)
		if tid == "" || seen[tid] {
			continue
		}
		seen[tid] = true
		trig := sp.findTriggerLocked(tid)
		if trig == nil {
			continue
		}
		timerID, rKinds := timerRunTargetsForTrigger(trig)
		if timerID == "" && len(rKinds) == 0 {
			continue
		}
		sp.updateRunsForTriggerLocked(trig, func(run *TimerRun) bool {
			if run.Status != timerRunStatusRunning {
				return false
			}
			end := now
			run.Status = status
			if sum != "" {
				run.Summary = sum
			}
			run.EndedAt = &end
			return true
		})
	}
}

func (sp *Super) routineRunsSnapshotLocked() map[string][]TimerRun {
	out := make(map[string][]TimerRun, len(allOfficialRoutineKinds))
	for _, kind := range allOfficialRoutineKinds {
		rs := sp.loadRoutineStateLocked(kind)
		if len(rs.Runs) > 0 {
			out[kind] = cloneTimerRuns(rs.Runs)
		}
	}
	return out
}
