package collie

import (
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Scheduled timer APIs (`GET/POST /api/super/timers`, `POST /api/super/timers/{id}/delete`).

func (s *Server) superTimers(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	sp.mu.Lock()
	sorted := sortedTimers(sp.st.Timers)
	all := make([]*Timer, len(sorted))
	for i, t := range sorted {
		cp := *t
		if t.LastRun != nil {
			lr := *t.LastRun
			cp.LastRun = &lr
		}
		if len(t.Runs) > 0 {
			cp.Runs = cloneTimerRuns(t.Runs)
		}
		all[i] = &cp
	}
	routineRuns := sp.routineRunsSnapshotLocked()
	sp.mu.Unlock()

	q := r.URL.Query()
	endedOnly := q.Get("ended_only") == "1" || q.Get("ended_only") == "true"
	rawEndedLimit := strings.TrimSpace(q.Get("ended_limit"))
	if !endedOnly && rawEndedLimit == "" {
		writeJSONETag(w, r, map[string]any{"timers": all, "routine_runs": routineRuns})
		return
	}

	active := make([]*Timer, 0, len(all))
	ended := make([]*Timer, 0, len(all))
	for _, t := range all {
		if t.Enabled {
			active = append(active, t)
		} else {
			ended = append(ended, t)
		}
	}
	endedLimit := 40
	if rawEndedLimit != "" {
		if n, err := strconv.Atoi(rawEndedLimit); err == nil && n >= 0 {
			endedLimit = n
		}
	}
	if endedLimit > 200 {
		endedLimit = 200
	}
	endedOffset, _ := strconv.Atoi(strings.TrimSpace(q.Get("ended_offset")))
	if endedOffset < 0 {
		endedOffset = 0
	}
	if endedOffset > len(ended) {
		endedOffset = len(ended)
	}
	endedEnd := endedOffset + endedLimit
	if endedEnd > len(ended) {
		endedEnd = len(ended)
	}
	endedSlice := ended[endedOffset:endedEnd]
	hasMore := endedEnd < len(ended)

	if endedOnly {
		writeJSONETag(w, r, map[string]any{
			"ended":          endedSlice,
			"active_count":   len(active),
			"ended_count":    len(ended),
			"ended_offset":   endedOffset,
			"ended_limit":    endedLimit,
			"ended_has_more": hasMore,
		})
		return
	}
	combined := make([]*Timer, 0, len(active)+len(endedSlice))
	combined = append(combined, active...)
	combined = append(combined, endedSlice...)
	writeJSONETag(w, r, map[string]any{
		"timers":         combined,
		"active_count":   len(active),
		"ended_count":    len(ended),
		"ended_has_more": hasMore,
		"routine_runs":   routineRuns,
	})
}

func sortedTimers(ts []*Timer) []*Timer {
	out := slices.Clone(ts)
	endAt := func(t *Timer) time.Time {
		if t.LastRun != nil && !t.LastRun.IsZero() {
			return *t.LastRun
		}
		return t.NextRun
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Enabled != b.Enabled {
			return a.Enabled
		}
		if a.Enabled {
			if a.NextRun.IsZero() != b.NextRun.IsZero() {
				return !a.NextRun.IsZero()
			}
			if !a.NextRun.Equal(b.NextRun) {
				return a.NextRun.Before(b.NextRun)
			}
			return idNum(a.ID) < idNum(b.ID)
		}
		ta, tb := endAt(a), endAt(b)
		if ta.IsZero() != tb.IsZero() {
			return !ta.IsZero()
		}
		if !ta.Equal(tb) {
			return ta.After(tb)
		}
		return idNum(a.ID) > idNum(b.ID)
	})
	return out
}

func (s *Server) superAddTimer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Spec   string `json:"spec"`
		Text   string `json:"text"`
		Thread string `json:"thread"`
		Target string `json:"target"`
		Topic  string `json:"topic"`
		Owner  string `json:"owner"`
	}
	if !decode(w, r, &body) {
		return
	}
	topic, _, err := normalizeTopicInput(body.Topic)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	next, err := parseSpec(body.Spec, time.Now())
	if err != nil || strings.TrimSpace(body.Text) == "" {
		msg := "text is required"
		if err != nil {
			msg = err.Error()
		}
		writeJSON(w, 400, map[string]any{"error": msg})
		return
	}
	if body.Thread == "" {
		body.Thread = mainThread
	}
	sp := s.sup
	sp.mu.Lock()
	if topic == "" && (body.Owner == "" || isRouterCreatedBy(body.Owner)) {
		topic = sp.captureActiveTurnTopicLocked(body.Thread)
	}
	t := &Timer{ID: sp.st.nextID("m"), Spec: strings.TrimSpace(body.Spec), Thread: body.Thread, Target: body.Target,
		Topic: topic, Text: body.Text, NextRun: next, Enabled: true, Owner: body.Owner}
	sp.st.Timers = append(sp.st.Timers, t)
	sp.changedLocked()
	sp.mu.Unlock()
	writeJSON(w, 200, t)
}

func (s *Server) superDeleteTimer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for i, t := range sp.st.Timers {
		if t.ID == id {
			sp.st.Timers = append(sp.st.Timers[:i], sp.st.Timers[i+1:]...)
			sp.deletedTimers = append(sp.deletedTimers, id)
			sp.changedLocked()
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
	}
	writeJSON(w, 404, map[string]any{"error": "no timer " + id})
}
