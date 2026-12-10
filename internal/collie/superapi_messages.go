package collie

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// Chat message actions (dismiss/pin/read/clap/downvote), browser presence
// (seen/typing), history pagination (`earlier`), and unified search (`search`).

func (s *Server) superDismiss(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "id is required"})
		return
	}
	s.sup.Dismiss(id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) superDismissAll(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Thread string   `json:"thread"`
		IDs    []string `json:"ids"`
	}
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	dismissed := s.sup.DismissAll(body.Thread, body.IDs)
	writeJSON(w, 200, map[string]any{
		"ok":        true,
		"dismissed": dismissed,
		"count":     len(dismissed),
	})
}

func (s *Server) superApplyRecommended(w http.ResponseWriter, r *http.Request) {
	if !s.isOwnerInteraction(r) {
		writeOwnerInteractionRequired(w)
		return
	}
	var body struct {
		Thread string   `json:"thread"`
		IDs    []string `json:"ids"`
	}
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	applied, err := s.sup.ApplyRecommended(body.Thread, body.IDs)
	if err != nil {
		code := 500
		if errors.Is(err, errBatchApplyRejected) {
			code = 400
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":      true,
		"applied": applied,
		"count":   len(applied),
	})
}

// superLater is kept as a one-release compatibility alias for POST /api/super/pin.
func (s *Server) superLater(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
		On bool   `json:"on"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "id is required"})
		return
	}
	if err := s.sup.Pin(id, body.On); err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "pinned": body.On, "on": body.On})
}

func (s *Server) superPin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Pinned *bool  `json:"pinned"`
		On     *bool  `json:"on"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "id is required"})
		return
	}
	on := false
	if body.Pinned != nil {
		on = *body.Pinned
	} else if body.On != nil {
		on = *body.On
	}
	if err := s.sup.Pin(id, on); err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "pinned": on, "on": on})
}

func (s *Server) superTopicPin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Topic  string `json:"topic"`
		Pinned *bool  `json:"pinned"`
	}
	if !decode(w, r, &body) {
		return
	}
	topic := cleanPinnedTopicName(body.Topic)
	if topic == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "topic is required"})
		return
	}
	pinned, topics, err := s.sup.PinTopic(topic, body.Pinned)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errTopicRequired) {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"topic":         topic,
		"pinned":        pinned,
		"pinned_topics": topics,
	})
}

func (s *Server) superMarkRead(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EntryID         string `json:"entry_id"`
		LastReadEntryID string `json:"last_read_entry_id"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.EntryID)
	if id == "" {
		id = strings.TrimSpace(body.LastReadEntryID)
	}
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "entry_id is required"})
		return
	}
	cur, changed, err := s.sup.MarkChatRead(id)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "last_read_entry_id": cur, "changed": changed})
}

func (s *Server) superClap(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EntryID string `json:"entry_id"`
		ID      string `json:"id"`
		Delta   *int   `json:"delta"`
		Claps   *int   `json:"claps"`
		Reset   bool   `json:"reset"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.EntryID)
	if id == "" {
		id = strings.TrimSpace(body.ID)
	}
	if id == "" || !isValidEntryID(id) {
		writeJSON(w, 400, map[string]any{"error": "invalid entry_id"})
		return
	}
	var delta int
	var setVal *int
	switch {
	case body.Reset:
		z := 0
		setVal = &z
	case body.Claps != nil:
		if *body.Claps < 0 {
			writeJSON(w, 400, map[string]any{"error": "claps must be >= 0"})
			return
		}
		v := *body.Claps
		setVal = &v
	case body.Delta != nil:
		delta = *body.Delta
	default:
		delta = 1
	}
	claps, changed, err := s.sup.ClapEntry(id, delta, setVal)
	if err != nil {
		code := 500
		if errors.Is(err, errEntryNotFound) {
			code = 404
		} else if errors.Is(err, errNotClappable) || strings.Contains(err.Error(), "invalid") {
			code = 400
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":       true,
		"entry_id": id,
		"claps":    claps,
		"max":      maxEntryClaps,
		"changed":  changed,
	})
}

func (s *Server) superDownvote(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EntryID   string `json:"entry_id"`
		ID        string `json:"id"`
		Downvoted *bool  `json:"downvoted"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.EntryID)
	if id == "" {
		id = strings.TrimSpace(body.ID)
	}
	if id == "" || !isValidEntryID(id) {
		writeJSON(w, 400, map[string]any{"error": "invalid entry_id"})
		return
	}
	downvoted, claps, changed, err := s.sup.DownvoteEntry(id, body.Downvoted)
	if err != nil {
		code := 500
		if errors.Is(err, errEntryNotFound) {
			code = 404
		} else if errors.Is(err, errNotDownvotable) || strings.Contains(err.Error(), "invalid") {
			code = 400
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":        true,
		"entry_id":  id,
		"downvoted": downvoted,
		"claps":     claps,
		"changed":   changed,
	})
}

func (s *Server) superReact(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EntryID string `json:"entry_id"`
		ID      string `json:"id"`
		Re      string `json:"re"`
		Kind    string `json:"kind"`
		Note    string `json:"note"`
		By      string `json:"by"`
		Toggle  bool   `json:"toggle"`
		Off     bool   `json:"off"`
		Remove  bool   `json:"remove"`
	}
	if !decode(w, r, &body) {
		return
	}
	target := strings.TrimSpace(body.EntryID)
	if target == "" {
		target = strings.TrimSpace(body.ID)
	}
	if target == "" {
		target = strings.TrimSpace(body.Re)
	}
	if target == "" {
		writeJSON(w, 400, map[string]any{"error": "entry_id is required"})
		return
	}
	by, okBy := normalizeReactionBy(body.By)
	if !okBy {
		writeJSON(w, 400, map[string]any{"error": errInvalidReactionBy.Error()})
		return
	}
	if by == ReactionByCollie && s.sup.dreaming() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "dream session is offline and silent; write findings to dreams/ instead of reacting in chat"})
		return
	}
	res, err := s.sup.ReactEntry(ReactEntryOpts{
		Target: target,
		Kind:   body.Kind,
		Note:   body.Note,
		By:     by,
		Toggle: body.Toggle,
		Remove: body.Off || body.Remove,
	})
	if err != nil {
		code := 500
		if errors.Is(err, errEntryNotFound) {
			code = 404
		} else if errors.Is(err, errNotReactable) || errors.Is(err, errInvalidReactionKind) || errors.Is(err, errInvalidReactionBy) || strings.Contains(err.Error(), "invalid") {
			code = 400
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	reactions := res.Reactions
	if reactions == nil {
		reactions = []EntryReaction{}
	}
	writeJSON(w, 200, map[string]any{
		"ok":         true,
		"entry_id":   res.EntryID,
		"reactions":  reactions,
		"silent_ack": res.SilentAck,
		"changed":    res.Changed,
	})
}

// superSeen: a page of Collie is open in front of you. Its origin goes in
// the notifications' link.
func (s *Server) superSeen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !strings.HasPrefix(body.URL, "http://") && !strings.HasPrefix(body.URL, "https://") || len(body.URL) > 200 {
		body.URL = ""
	}
	s.sup.Seen(body.URL)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// superTyping receives a lightweight Web UI typing/upload heartbeat so the
// server can hold a just-sent Web message briefly while the human is still
// composing a follow-up or uploading an attachment, and dispatch immediately
// once they stop.
func (s *Server) superTyping(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Active    bool `json:"active"`
		Uploading bool `json:"uploading"`
	}
	if !decode(w, r, &body) {
		return
	}
	s.sup.SetWebTyping(body.Active || body.Uploading)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// superEarlier serves Collie's chat history, oldest first, in three modes:
//   - anchor=<id>&win=<N>: bidirectional context window around a target entry;
//   - after=<id>&limit=<N>: forward pagination toward newer entries;
//   - before=<id>[&limit=<N>|&until=<id>]: backward pagination (backward compatible).
func (s *Server) superEarlier(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	const (
		defaultPage = 80
		maxPage     = 200
		defaultWin  = 120
		maxWin      = 200
	)
	parseBounded := func(raw string, def, maxV int) int {
		if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n > 0 {
			if n > maxV {
				return maxV
			}
			return n
		}
		return def
	}
	sp := s.sup
	if q.Has("anchor") {
		anchor := idNum(q.Get("anchor"))
		if anchor <= 0 {
			writeJSON(w, 400, map[string]any{"error": "anchor?"})
			return
		}
		win := parseBounded(q.Get("win"), defaultWin, maxWin)
		sp.flush() // what memory has but the DB not yet
		es, hasOlder, hasNewer := entryHistoryWindow(sp.db, mainThread, anchor, win)
		if es == nil {
			es = []*Entry{}
		}
		inPlace := entryInPlaceRepliesForTargets(sp.db, mainThread, es)
		if inPlace == nil {
			inPlace = []*Entry{}
		}
		oldestID, newestID := "", ""
		if len(es) > 0 {
			oldestID, newestID = es[0].ID, es[len(es)-1].ID
		}
		writeJSON(w, 200, map[string]any{
			"entries":         es,
			"inplace_entries": inPlace,
			"more":            hasOlder,
			"has_older":       hasOlder,
			"has_newer":       hasNewer,
			"oldest_id":       oldestID,
			"newest_id":       newestID,
		})
		return
	}
	if q.Has("after") {
		after := idNum(q.Get("after"))
		if after <= 0 {
			writeJSON(w, 400, map[string]any{"error": "after?"})
			return
		}
		limit := parseBounded(q.Get("limit"), defaultPage, maxPage)
		sp.flush()
		es, hasNewer := entryHistoryAfter(sp.db, mainThread, after, limit)
		if es == nil {
			es = []*Entry{}
		}
		oldestID, newestID := "", ""
		if len(es) > 0 {
			oldestID, newestID = es[0].ID, es[len(es)-1].ID
		}
		writeJSON(w, 200, map[string]any{
			"entries":   es,
			"more":      hasNewer,
			"has_newer": hasNewer,
			"oldest_id": oldestID,
			"newest_id": newestID,
		})
		return
	}
	before := idNum(q.Get("before"))
	if before <= 0 {
		writeJSON(w, 400, map[string]any{"error": "before?"})
		return
	}
	sp.flush() // what memory has but the DB not yet
	page := parseBounded(q.Get("limit"), defaultPage, maxPage)
	var es []*Entry
	var more bool
	if until := idNum(q.Get("until")); until > 0 && until < before {
		es, more = entryHistoryUntil(sp.db, mainThread, before, until, 36, 10000)
	} else {
		es = entryHistory(sp.db, mainThread, before, page+1)
		more = len(es) > page
		if more {
			es = es[:page]
		}
	}
	if es == nil {
		es = []*Entry{}
	}
	for i, j := 0, len(es)-1; i < j; i, j = i+1, j-1 {
		es[i], es[j] = es[j], es[i]
	}
	oldestID, newestID := "", ""
	if len(es) > 0 {
		oldestID, newestID = es[0].ID, es[len(es)-1].ID
	}
	writeJSON(w, 200, map[string]any{
		"entries":   es,
		"more":      more,
		"has_older": more,
		"oldest_id": oldestID,
		"newest_id": newestID,
	})
}

// superSearch searches the unified FTS5 index. scope defaults to chat for
// backward compatibility; worker/topic/memory/file/all widen the dimension.
func (s *Server) superSearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	q := query.Get("q")
	thread := query.Get("thread")
	scope := query.Get("scope")
	cursor := query.Get("cursor")
	limit := defaultSearchLimit
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, 200, s.sup.SearchScoped(thread, q, limit, scope, cursor))
}
