package collie

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Worker lifecycle, dialog answer, inspection, and thread/trigger listing APIs.

func (s *Server) superSpawn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind      string  `json:"kind"`
		Cwd       string  `json:"cwd"`
		Task      string  `json:"task"`
		Thread    string  `json:"thread"`
		Name      string  `json:"name"`
		Label     string  `json:"label"`
		By        string  `json:"by"`
		Machine   *string `json:"machine"`
		Model     string  `json:"model"`
		Effort    string  `json:"effort"`
		Subscribe *bool   `json:"subscribe"`
		Resume    string  `json:"resume"` // a stopped worker to carry on from
		Origin    string  `json:"origin"` // optional originating trigger or entry id
		Topic     string  `json:"topic"`  // optional short topic title for thread grouping
	}
	if !decode(w, r, &body) {
		return
	}
	body.Label = cleanWorkerLabel(body.Label)
	topic, topicWarn, err := normalizeTopicInput(body.Topic)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	body.Topic = topic
	session := ""
	if body.Resume != "" {
		old, err := s.sup.resumeFrom(body.Resume)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		// Its own computer, directory and agent: that is where the conversation is.
		body.Kind, body.Cwd, session = old.Kind, old.Cwd, old.Session
		m := old.Machine
		body.Machine = &m
		if body.Name == "" {
			body.Name = old.Name
		}
		if body.Label == "" {
			body.Label = old.Label
		}
		if body.Topic == "" {
			body.Topic = cleanTopic(old.Topic)
		}
		if body.Model == "" && body.Effort == "" {
			body.Model, body.Effort = old.Model, old.Effort
			if body.Model == "" && body.Effort == "" && old.Run != nil {
				body.Model, body.Effort = old.Run[0], old.Run[1]
			}
		}
		if body.Thread == "" {
			body.Thread = old.Thread
		}
	}
	if strings.TrimSpace(body.Task) == "" {
		writeJSON(w, 400, map[string]any{"error": "task is required"})
		return
	}
	if err := validateWorkerBrief(body.Task); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	if !modelNameRe.MatchString(body.Model) || !modelNameRe.MatchString(body.Effort) {
		writeJSON(w, 400, map[string]any{"error": "invalid model or effort"})
		return
	}
	body.By = normalizeWorkerCreatedBy(body.By)
	if body.By == "" {
		body.By = routerName
	}
	if body.Thread == "" {
		body.Thread = mainThread
	}
	// Workers subscribe to their own thread unless it is the shared main chat,
	// which always stays with the router.
	sub := body.Thread != mainThread
	if body.Subscribe != nil {
		sub = *body.Subscribe
	}
	machine := s.sup.settings().WorkerMachine
	if session != "" {
		machine = *body.Machine // an id already
	} else if body.Machine != nil {
		machine = s.machineByName(*body.Machine)
	}
	wk, started, err := s.sup.SpawnWithTopic(body.Kind, body.Cwd, body.Task, body.Thread, body.Name, body.Label, body.By, machine, body.Model, body.Effort, sub, session, body.Origin, body.Topic)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	// Most failures (the computer's herdr down, a bad directory) show in the
	// first seconds: say them now, so nobody hears "started" first.
	status := "starting"
	select {
	case err := <-started:
		if err != nil {
			var he *HerdrError
			if errors.As(err, &he) && he.Code == "agent_name_taken" {
				res := map[string]any{
					"error": "worker " + wk.Name + " failed to start: " + err.Error(),
					"code":  he.Code,
				}
				if cands := parseNameTakenCandidates(he.Message, machine); len(cands) > 0 {
					res["candidates"] = cands
				}
				writeJSON(w, 409, res)
				return
			}
			writeJSON(w, 502, map[string]any{"error": "worker " + wk.Name + " failed to start: " + err.Error()})
			return
		}
		status = "started"
	case <-time.After(8 * time.Second):
	}
	s.sup.mu.Lock()
	wkCwd, cwdFallback := wk.Cwd, wk.cwdFallbackNote
	s.sup.mu.Unlock()
	res := map[string]any{"worker": wk.Name, "kind": wk.Kind, "status": status, "thread": wk.Thread, "cwd": wkCwd,
		"note": "its agent is starting; you will get a [collie] event when it reports, finishes, gets blocked or fails. Tell the human it is on its way, not that it is done"}
	if cwdFallback != "" {
		res["cwd_fallback"] = cwdFallback
	}
	if wk.Label != "" {
		res["label"] = wk.Label
	}
	if wk.Topic != "" {
		res["topic"] = wk.Topic
	}
	if wk.OriginEntry != "" {
		res["origin_entry"] = wk.OriginEntry
	}
	if topicWarn != "" {
		res["warning"] = topicWarn
	}
	writeJSON(w, 202, res)
}

func (s *Server) superSend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		To     string `json:"to"`
		Text   string `json:"text"`
		Thread string `json:"thread"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, 400, map[string]any{"error": "text is required"})
		return
	}
	if err := validateWorkerBrief(body.Text); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[body.To]
	if wk == nil || wk.Ended {
		sp.mu.Unlock()
		writeJSON(w, 404, map[string]any{"error": "no running worker named " + body.To})
		return
	}
	if body.Thread == "" {
		body.Thread = wk.Thread
	}
	t := sp.ingestLocked("router", body.Thread, routerName, body.Text, "", body.To, "")
	sp.cancelWorkerRetryLocked(body.To)
	delete(sp.workerStaleWorking, body.To)
	if wk.Status == workerStatusRetrying || wk.Status == workerStatusError {
		sp.clearWorkerBlockedLocked(body.To)
		delete(sp.workerBgCheckAt, body.To)
		delete(sp.workerStartupWarned, body.To)
		wk.LastError = ""
		wk.RetryCount = 0
		sp.transitionWorkerStatusLocked(wk, workerStatusIdle, workerTransitionManualSend)
		sp.changedLocked()
	}
	sp.touchWorkerActivityLocked(body.To, time.Now(), true)
	sp.mu.Unlock()
	writeJSON(w, 202, map[string]any{"trigger": t.ID, "note": "queued; delivered when the worker is free"})
}

func (s *Server) superReport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Pane   string `json:"pane"`
		Text   string `json:"text"`
	}
	if !decode(w, r, &body) {
		return
	}
	name := body.Worker
	if name == "" && body.Pane != "" {
		// A worker on another computer reports through that computer's token.
		if _, d := s.identity(r); d != nil && d.Kind == "machine" {
			body.Pane = join(body.Pane, d.ID)
		}
		name = s.sup.workerByPane(body.Pane)
	}
	if name == "" {
		writeJSON(w, 400, map[string]any{"error": "could not tell which worker you are; pass --worker <name>"})
		return
	}
	if err := s.sup.Report(name, strings.TrimSpace(body.Text)); err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) superSubscribe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Thread string `json:"thread"`
		Off    bool   `json:"off"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st.Workers[body.Worker] == nil || body.Thread == "" {
		writeJSON(w, 400, map[string]any{"error": "worker and thread are required"})
		return
	}
	if body.Thread == mainThread && !body.Off {
		writeJSON(w, 400, map[string]any{"error": "chat:main always routes to the router"})
		return
	}
	th := sp.threadLocked(body.Thread)
	if body.Off {
		th.Subscribers = remove(th.Subscribers, body.Worker)
	} else if !contains(th.Subscribers, body.Worker) {
		th.Subscribers = append(th.Subscribers, body.Worker)
	}
	sp.changedLocked()
	writeJSON(w, 200, map[string]any{"thread": th.ID, "subscribers": th.Subscribers})
}

func (s *Server) superStop(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Force  bool   `json:"force,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	code, res := s.stopWorker(r.Context(), body.Worker, body.Force)
	writeJSON(w, code, res)
}

// superAnswer: the router answers a dialog a worker is stuck on, by choice
// number, label words or "esc". The human sees what it picked.
func (s *Server) superAnswer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Choice string `json:"choice"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[body.Worker]
	var paneID, workerName, workerThread string
	var wkCreatedAt time.Time
	valid := wk != nil && !wk.Ended && !wk.Stopped && wk.PaneID != ""
	if valid {
		paneID = wk.PaneID
		workerName = wk.Name
		workerThread = wk.Thread
		wkCreatedAt = wk.CreatedAt
	}
	sp.mu.Unlock()
	if !valid {
		writeJSON(w, 404, map[string]any{"error": "no running worker " + body.Worker})
		return
	}
	label := "Esc"
	var err error
	if strings.EqualFold(strings.TrimSpace(body.Choice), "esc") {
		// Always allow escaping non-standard submenus/banners (e.g. Codex hooks
		// detail tables or startup overlays) even when screenAsks() is false.
		err = s.herdr.Call(r.Context(), "pane.send_keys", map[string]any{"pane_id": paneID, "keys": []string{"esc"}}, nil)
	} else {
		rr, readErr := s.herdr.Read(r.Context(), paneID, "detection", "text", 0)
		if readErr != nil {
			fail(w, readErr)
			return
		}
		if !screenAsks(rr.Text) {
			writeJSON(w, 409, map[string]any{"error": body.Worker + " isn't showing a dialog now"})
			return
		}
		a := parseApproval(rr.Text)
		c, ok := pickChoice(a, body.Choice)
		if !ok {
			var list []string
			for i, c := range a.Choices {
				list = append(list, fmt.Sprintf("%d. %s", i+1, c.Label))
			}
			writeJSON(w, 400, map[string]any{"error": "no single choice matches " + strconv.Quote(body.Choice), "choices": list})
			return
		}
		label, err = strings.Join(strings.Fields(c.Label), " "), sp.choose(r.Context(), paneID, c)
	}
	if err != nil {
		fail(w, err)
		return
	}
	sp.mu.Lock()
	if cur, ok := sp.workerMatchesGenerationLocked(workerName, wk, wkCreatedAt); ok && !cur.Ended && !cur.Stopped {
		sp.noteAnsweredLocked(cur)
		sp.addEntryLocked("event", workerThread, "替 "+workerName+" 选了："+clip(label, 80), workerName, "info")
	}
	sp.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ok": true, "picked": label})
}

const (
	defaultShowScreenLines = 80
	maxShowScreenLines     = 2000
)

func normalizeShowScreenSource(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "_")
	switch s {
	case "", "visible", "recent_unwrapped", "recent", "detection":
		return s, true
	default:
		return "", false
	}
}

func queryBoolTrue(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func (s *Server) superShow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	q := r.URL.Query()
	owner := s.isOwnerInteraction(r)
	if queryBoolTrue(q.Get("screen")) {
		if !owner {
			writeOwnerInteractionRequired(w)
			return
		}
		s.superShowWorkerScreen(w, r, id)
		return
	}
	if out, ok := s.sup.show(id, owner); ok {
		if strings.HasPrefix(out, "thread ") {
			if older := threadHistory(s.sup.db, id, 1<<62, 40); len(older) > 15 {
				out += fmt.Sprintf("  … %d older triggers in history (SQLite)\n", len(older)-15)
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, out)
		return
	}
	http.Error(w, "nothing found for "+id+" (ids look like t12, e12, a thread like chat:main, or a worker name)", 404)
}

func (s *Server) superShowWorkerScreen(w http.ResponseWriter, r *http.Request, name string) {
	q := r.URL.Query()
	src, ok := normalizeShowScreenSource(q.Get("source"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid screen source (supported: visible | recent-unwrapped | recent | detection)"})
		return
	}
	lines := -1
	if rawLines := strings.TrimSpace(q.Get("lines")); rawLines != "" {
		n, err := strconv.Atoi(rawLines)
		if err != nil || n <= 0 || n > maxShowScreenLines {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("lines must be an integer between 1 and %d", maxShowScreenLines)})
			return
		}
		lines = n
	}

	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[name]
	if wk == nil {
		sp.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown worker " + name})
		return
	}
	ended := wk.Ended || wk.Stopped || wk.Hibernating
	paneID := wk.PaneID
	status := wk.Status
	sp.mu.Unlock()

	if ended || paneID == "" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": fmt.Sprintf("worker %s has no live terminal pane (status=%s)", name, status)})
		return
	}
	if s.herdr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "herdr unavailable"})
		return
	}
	if src == "" {
		if status == workerStatusWorking || status == workerStatusStarting {
			src = "visible"
		} else {
			src = "recent_unwrapped"
		}
	}
	if lines < 0 {
		if src == "detection" {
			lines = 0
		} else {
			lines = defaultShowScreenLines
		}
	}
	res, err := s.herdr.Read(r.Context(), paneID, src, "text", lines)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, res.Text)
	if res.Text != "" && !strings.HasSuffix(res.Text, "\n") {
		io.WriteString(w, "\n")
	}
}

// superWorker returns the full, unslimmed detail for one worker (including full
// last_report, last_error, task, and session) plus its archived history entry
// when present. /api/super stays slimmed to 240-rune summaries for list views.
func (s *Server) superWorker(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing worker name"})
		return
	}
	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[name]
	if wk == nil {
		sp.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown worker"})
		return
	}
	cp := cloneWorker(wk)
	normalizeWorkerViewMeta(cp)
	cp.TaskClipped = false
	cp.LastReportClipped = false
	cp.LastErrorClipped = false
	cp.NoteClipped = false
	silencedByPane, silencedByName := sp.workerBlockedSilencedSetLocked(sp.now())
	cp.AskSilenced = !cp.Ended && cp.Status == "blocked" && (silencedByPane[cp.PaneID] || silencedByName[cp.Name])
	sp.mu.Unlock()

	ended := s.findEndedForWorker(cp)
	if cp.Session == "" && ended != nil && ended.Session != "" {
		cp.Session = ended.Session
	}
	resp := map[string]any{"worker": cp}
	if ended != nil {
		resp["history"] = ended
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) superList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, s.sup.List())
}

func (s *Server) superTriggers(w http.ResponseWriter, r *http.Request) {
	owner := s.isOwnerInteraction(r)
	sp := s.sup
	sp.mu.Lock()
	ts := sp.st.Triggers
	if len(ts) > 120 {
		ts = ts[len(ts)-120:]
	}
	out := make([]*Trigger, 0, len(ts))
	for i := len(ts) - 1; i >= 0; i-- {
		cp := *ts[i]
		if !owner {
			cp.ApprovalToken = ""
		}
		cp.Targets = slices.Clone(ts[i].Targets)
		cp.Text = clip(cp.Text, 600)
		out = append(out, &cp)
	}
	ths := []*Thread{}
	for _, th := range sp.st.Threads {
		cp := *th
		cp.Subscribers = slices.Clone(th.Subscribers)
		cp.Triggers = slices.Clone(th.Triggers)
		ths = append(ths, &cp)
	}
	sp.mu.Unlock()
	sort.Slice(ths, func(i, j int) bool { return ths[i].LastAt.After(ths[j].LastAt) })
	if len(ths) > 40 {
		ths = ths[:40]
	}
	resp := map[string]any{"triggers": out, "threads": ths}
	if sp.peers != nil {
		if peers, err := sp.peers.ListPeers(); err == nil && len(peers) > 0 {
			names := make(map[string]string, len(peers))
			for _, p := range peers {
				if id := strings.TrimSpace(p.ID); id != "" {
					if name := strings.TrimSpace(p.Name); name != "" {
						names[id] = name
					}
				}
			}
			if len(names) > 0 {
				resp["peer_names"] = names
			}
		}
	}
	w.Header().Add("Vary", "Authorization")
	w.Header().Add("Vary", "Cookie")
	writeJSONETag(w, r, resp)
}
