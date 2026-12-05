package collie

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// When an agent exits (its pane closes, or the program quits back to the
// shell) its conversation is still on disk. The hub remembers those sessions
// so they can be read and continued later.

type Ended struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"` // claude | codex | agy | doubao | cursor
	Machine     string    `json:"machine,omitempty"`
	Cwd         string    `json:"cwd"`
	Title       string    `json:"title,omitempty"`
	Name        string    `json:"name,omitempty"`
	Label       string    `json:"label,omitempty"`
	Model       string    `json:"model,omitempty"`
	Effort      string    `json:"effort,omitempty"`
	Thread      string    `json:"thread,omitempty"`
	CreatedBy   string    `json:"created_by,omitempty"`
	Subscribers []string  `json:"subscribers,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	Unflushed   bool      `json:"unflushed,omitempty"`
	Session     string    `json:"session"`
	Ended       time.Time `json:"ended"`
}

const maxEnded = 200

var history = struct {
	sync.Mutex
	list   []*Ended
	loaded bool
}{}

func (s *Server) healEndedEntryLocked(e *Ended) bool {
	if e == nil || !isDirtyTerminalTitle(e.Title) {
		return false
	}
	e.Title = ""
	if lbl := cleanWorkerLabel(e.Label); lbl != "" {
		e.Title = lbl
		return true
	}
	if e.Name != "" && s != nil && s.sup != nil && s.sup.db != nil {
		var wLabel string
		if s.sup.db.QueryRow(`SELECT label FROM workers WHERE name=?`, e.Name).Scan(&wLabel) == nil {
			if lbl := cleanWorkerLabel(wLabel); lbl != "" {
				e.Label = lbl
				e.Title = lbl
			}
		}
	}
	return true
}

func (s *Server) loadHistory() {
	if history.loaded {
		return
	}
	history.loaded = true
	var raw string
	if s.sup != nil && s.sup.db != nil && s.sup.db.QueryRow(`SELECT v FROM kv WHERE k='ended_sessions'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &history.list)
		healed := false
		for _, e := range history.list {
			if s.healEndedEntryLocked(e) {
				healed = true
			}
		}
		if healed {
			s.saveHistory()
		}
	}
}

func (s *Server) saveHistory() {
	if s.sup == nil || s.sup.db == nil {
		return
	}
	b, _ := json.Marshal(history.list)
	if _, err := s.sup.db.Exec(`INSERT INTO kv(k,v) VALUES('ended_sessions',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b)); err != nil {
		log.Printf("save ended sessions: %v", err)
	}
}

func mergeEndedMeta(dst, prev *Ended) {
	if dst == nil || prev == nil {
		return
	}
	if isDirtyTerminalTitle(dst.Title) {
		dst.Title = ""
	}
	if dst.Cwd == "" {
		dst.Cwd = prev.Cwd
	}
	if dst.Name == "" {
		dst.Name = prev.Name
	}
	if dst.Label == "" {
		dst.Label = prev.Label
	}
	if dst.Title == "" {
		if prev.Title != "" && !isDirtyTerminalTitle(prev.Title) {
			dst.Title = prev.Title
		} else if lbl := cleanWorkerLabel(dst.Label); lbl != "" {
			dst.Title = lbl
		}
	}
	if dst.Model == "" {
		dst.Model = prev.Model
	}
	if dst.Effort == "" {
		dst.Effort = prev.Effort
	}
	if dst.Thread == "" {
		dst.Thread = prev.Thread
	}
	if dst.CreatedBy == "" {
		dst.CreatedBy = prev.CreatedBy
	}
	if len(dst.Subscribers) == 0 && len(prev.Subscribers) > 0 {
		dst.Subscribers = append([]string(nil), prev.Subscribers...)
	}
	if dst.Reason == "" {
		dst.Reason = prev.Reason
	}
	if !dst.Unflushed && prev.Unflushed {
		dst.Unflushed = true
	}
}

func (s *Server) remember(e *Ended) {
	if e == nil {
		return
	}
	if isDirtyTerminalTitle(e.Title) {
		e.Title = ""
	}
	history.Lock()
	defer history.Unlock()
	s.loadHistory()
	kept := history.list[:0]
	var prevID string
	for _, x := range history.list {
		if x.Kind == e.Kind && x.Session == e.Session && x.Machine == e.Machine {
			if prevID == "" && x.ID != "" {
				prevID = x.ID
			}
			mergeEndedMeta(e, x)
			continue
		}
		kept = append(kept, x)
	}
	if e.Title == "" {
		if lbl := cleanWorkerLabel(e.Label); lbl != "" {
			e.Title = lbl
		}
	}
	if prevID != "" {
		e.ID = prevID
	} else {
		e.ID = randomToken()[:10]
	}
	history.list = append([]*Ended{e}, kept...)
	if len(history.list) > maxEnded {
		history.list = history.list[:maxEnded]
	}
	s.saveHistory()
}

// findEndedByName returns the most recent archived session matching a worker
// name (with a valid resumable session id), or nil.
func (s *Server) findEndedByName(name string) *Ended {
	if s == nil || name == "" {
		return nil
	}
	history.Lock()
	defer history.Unlock()
	s.loadHistory()
	var best *Ended
	for _, x := range history.list {
		if x == nil || x.Name != name || x.Session == "" {
			continue
		}
		if best == nil || x.Ended.After(best.Ended) {
			best = x
		}
	}
	if best == nil {
		return nil
	}
	cp := *best
	if len(best.Subscribers) > 0 {
		cp.Subscribers = append([]string(nil), best.Subscribers...)
	}
	return &cp
}

// findEndedForWorker returns the archived session matching a worker record,
// preferring an exact (kind, machine, session) match before falling back to
// worker name + creation time so reused worker names never bind to stale runs.
func (s *Server) findEndedForWorker(wk *Worker) *Ended {
	if s == nil || wk == nil {
		return nil
	}
	history.Lock()
	defer history.Unlock()
	s.loadHistory()
	wantKind := canonicalSessionKind(wk.Kind)
	wantMachine := workerMachineID(wk)
	wantSess := strings.TrimSpace(wk.Session)
	var bySess, byNameAfter, byNameAny *Ended
	for _, x := range history.list {
		if x == nil || x.Session == "" {
			continue
		}
		if wantSess != "" && x.Session == wantSess && x.Machine == wantMachine &&
			(wantKind == "" || canonicalSessionKind(x.Kind) == wantKind) {
			if bySess == nil || x.Ended.After(bySess.Ended) {
				bySess = x
			}
			continue
		}
		if wk.Name != "" && x.Name == wk.Name && wantSess == "" {
			if !wk.CreatedAt.IsZero() && !x.Ended.Before(wk.CreatedAt) {
				if byNameAfter == nil || x.Ended.Before(byNameAfter.Ended) {
					byNameAfter = x
				}
			}
			if byNameAny == nil || x.Ended.After(byNameAny.Ended) {
				byNameAny = x
			}
		}
	}
	best := bySess
	if best == nil {
		best = byNameAfter
	}
	if best == nil {
		best = byNameAny
	}
	if best == nil {
		return nil
	}
	cp := *best
	if len(best.Subscribers) > 0 {
		cp.Subscribers = append([]string(nil), best.Subscribers...)
	}
	return &cp
}

// forgetSession drops a session that is live again (it was continued).
func (s *Server) forgetSession(kind, machine, session string) {
	history.Lock()
	defer history.Unlock()
	s.loadHistory()
	kept := history.list[:0]
	for _, x := range history.list {
		if !(x.Kind == kind && x.Session == session && x.Machine == machine) {
			kept = append(kept, x)
		}
	}
	if len(kept) != len(history.list) {
		history.list = kept
		s.saveHistory()
	}
}

// watchEndings polls the fleet and records agents that went away.
func (s *Server) watchEndings(ctx context.Context) {
	type seen struct {
		Ended
		missed int
	}
	prev := map[string]*seen{}
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		st := s.state(c)
		cancel()
		if !st.OK {
			continue
		}
		online := map[string]bool{"": true}
		for _, m := range st.Machines {
			if m.Online {
				online[m.ID] = true
			}
		}
		now := map[string]bool{}
		seenAt := time.Now()
		for _, a := range st.Agents {
			// Skip panes that GC is closing or just closed so an in-flight poll
			// cannot call forgetSession and wipe a freshly archived hibernation.
			if s.sup != nil && s.sup.isPaneGCProtected(a.PaneID, seenAt) {
				delete(prev, a.PaneID)
				continue
			}
			now[a.PaneID] = true
			// Collie's own session isn't one to reopen; its name can lag behind
			// after a restart, its workspace label doesn't.
			if a.Name == routerName || a.WorkspaceLabel == routerLabel || a.Name == dreamName || a.WorkspaceLabel == dreamLabel || a.Session == "" {
				delete(prev, a.PaneID)
				continue
			}
			kind := a.Kind
			if kind == "antigravity" {
				kind = "agy"
			}
			title := a.Topic
			if isDirtyTerminalTitle(title) {
				title = ""
			}
			label := cleanWorkerLabel(a.Label)
			if title == "" {
				title = label
			}
			if old := prev[a.PaneID]; old != nil {
				if label == "" {
					label = old.Label
				}
				if title == "" && !isDirtyTerminalTitle(old.Title) {
					title = old.Title
				}
			}
			prev[a.PaneID] = &seen{Ended: Ended{Kind: kind, Machine: a.Machine, Cwd: a.Cwd, Title: title, Name: a.Name, Label: label, Session: a.Session}}
			s.forgetSession(kind, a.Machine, a.Session)
		}
		for id, p := range prev {
			if now[id] {
				continue
			}
			if !online[p.Machine] {
				continue // the machine went away, not the agent
			}
			// Two misses in a row: herdr can briefly drop an agent while it restarts.
			if p.missed++; p.missed < 2 {
				continue
			}
			delete(prev, id)
			e := p.Ended
			e.Ended = time.Now()
			s.remember(&e)
		}
	}
}

func (s *Server) listHistory(w http.ResponseWriter, r *http.Request) {
	history.Lock()
	s.loadHistory()
	list := append([]*Ended{}, history.list...)
	history.Unlock()
	sort.SliceStable(list, func(i, j int) bool { return list[i].Ended.After(list[j].Ended) })
	writeJSONETag(w, r, map[string]any{"sessions": list})
}

func (s *Server) deleteHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	history.Lock()
	s.loadHistory()
	kept := history.list[:0]
	for _, x := range history.list {
		if x.ID != id {
			kept = append(kept, x)
		}
	}
	history.list = kept
	s.saveHistory()
	history.Unlock()
	writeJSON(w, 200, map[string]any{"ok": true})
}

// settleEndedTranscriptMessages closes any dangling in-flight tool or thought
// steps left behind when a session was interrupted or terminated mid-step.
func settleEndedTranscriptMessages(msgs []*Message) []*Message {
	for _, m := range msgs {
		if m == nil {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(m.Status))
		switch m.Kind {
		case "tool":
			if st == "running" || st == "in_progress" || st == "pending" ||
				(st == "" && !m.Error && m.Output == "" && m.Diff == "") {
				m.Status = "interrupted"
			}
		case "thought":
			if st == "running" || st == "in_progress" || st == "pending" {
				m.Status = "interrupted"
			}
		}
	}
	return msgs
}

func (s *Server) transcriptKindForHistory(kind string) string {
	kind = canonicalSessionKind(normalizeRouterLiveKind(kind))
	if kind == "claude" || kind == "codex" || kind == "agy" || kind == windowsCodexKind {
		return kind
	}
	if p := s.localStandalonePlugin(kind); p != nil && p.Protocol == "tui" {
		if detectAs := canonicalSessionKind(p.DetectAs); detectAs == "claude" || detectAs == "codex" || detectAs == "agy" {
			return detectAs
		}
	}
	return kind
}

// getTranscript reads a finished conversation on this machine.
func (s *Server) getTranscript(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind, session := q.Get("kind"), q.Get("session")
	kind = s.transcriptKindForHistory(kind)
	if session == "" || strings.ContainsAny(session, "/\\*?[") {
		writeJSON(w, 400, map[string]any{"error": "bad session"})
		return
	}
	path, format := s.findTranscript(kind, "id", session, "", s.expand(q.Get("cwd")))
	if path == "" {
		writeJSON(w, 404, map[string]any{"error": "这台电脑上找不到这个会话的记录了"})
		return
	}
	if before := queryOffset(r); before > 0 {
		msgs, cursor := earlierMessages(path, format, before, earlierPage)
		if msgs == nil {
			msgs = []*Message{}
		}
		writeJSON(w, 200, map[string]any{"messages": settleEndedTranscriptMessages(msgs), "earlier": cursor})
		return
	}
	tr := newTranscript(path, format)
	tr.openTail()
	resp := map[string]any{"messages": settleEndedTranscriptMessages(tr.view()), "earlier": tr.earlierCursor()}
	if tr.lastPlan != nil {
		resp["plan"] = tr.lastPlan
	}
	writeJSON(w, 200, resp)
}

// earlierPage is how many older messages one "load earlier" brings.
const earlierPage = 120

func queryOffset(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	return n
}

func writeEarlier(w http.ResponseWriter, path, format string, before int64) {
	msgs, cursor := earlierMessages(path, format, before, earlierPage)
	if msgs == nil {
		msgs = []*Message{}
	}
	writeJSON(w, 200, map[string]any{"messages": msgs, "earlier": cursor})
}

// externalEarlier: older messages of a session running elsewhere on this computer.
func (s *Server) externalEarlier(w http.ResponseWriter, r *http.Request) {
	e := s.viewableByID(r.PathValue("id"))
	if e == nil || e.path == "" {
		writeJSON(w, 404, map[string]any{"error": "这个会话没有记录"})
		return
	}
	writeEarlier(w, e.path, e.format, queryOffset(r))
}

// paneEarlier: older messages of the agent in a herdr pane.
func (s *Server) paneEarlier(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var info struct {
		Agent agentDetail `json:"agent"`
	}
	if err := s.herdr.Call(ctx, "agent.get", map[string]any{"target": id}, &info); err != nil || info.Agent.Agent == nil {
		writeJSON(w, 404, map[string]any{"error": "这个窗格里没有 agent", "code": "pane_agent_gone"})
		return
	}
	tr := s.transcriptFor(id, id, info.Agent, map[string]*transcript{})
	if tr == nil {
		writeJSON(w, 404, map[string]any{"error": "这个 agent 没有会话记录"})
		return
	}
	writeEarlier(w, tr.path, tr.format, queryOffset(r))
}
