package collie

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// paneBoundSession remembers an explicit session ID associated with a pane
// (e.g. from --resume, --conversation, codex resume, or claude --session-id)
// so transcript lookup resolves that exact conversation without guessing.
type paneBoundSession struct {
	Kind    string
	Session string
}

// livePaneSession snapshots a live agent's explicit session reported by herdr
// on this machine so guessing panes never steal another live pane's session.
type livePaneSession struct {
	Kind    string
	Session string
	Path    string
}

// nodePaneContext is the internal hub-to-node tunnel payload used to keep a
// remote node's local transcript-guard state (launch clock, worker name,
// initial prompt fingerprint, explicit session binding, and claimed/historical
// session exclusions) synchronized with the hub.
type nodePaneContext struct {
	PaneID          string            `json:"pane_id,omitempty"`
	Name            string            `json:"name,omitempty"`
	Kind            string            `json:"kind,omitempty"`
	Cwd             string            `json:"cwd,omitempty"`
	Prompt          string            `json:"prompt,omitempty"`
	ExplicitSession string            `json:"explicit_session,omitempty"`
	MarkStarted     bool              `json:"mark_started,omitempty"`
	ExcludeSessions []string          `json:"exclude_sessions,omitempty"`
	Panes           []nodePaneContext `json:"panes,omitempty"`
}

func canonicalSessionKind(kind string) string {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if k := kinds[kind]; k != "" {
		return k
	}
	return kind
}

func sessionExcludeKey(kind, session string) string {
	kind = canonicalSessionKind(kind)
	session = strings.TrimSpace(session)
	if kind == "" || session == "" {
		return ""
	}
	return kind + ":" + session
}

// newUUIDv4 generates a random RFC 4122 version-4 UUID string.
func newUUIDv4() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Fallback should never happen with crypto/rand, but keep a valid UUID shape.
		now := uint64(time.Now().UnixNano())
		for i := 0; i < 8; i++ {
			b[i] = byte(now >> (i * 8))
		}
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// hasClaudeSessionFlag reports whether args already specify a session
// selection flag for Claude Code (--resume/-r/--continue/-c/--session-id).
func hasClaudeSessionFlag(args []string) bool {
	for _, a := range args {
		switch {
		case a == "--resume" || a == "-r" || a == "--continue" || a == "-c" || a == "--session-id":
			return true
		case strings.HasPrefix(a, "--resume=") || strings.HasPrefix(a, "-r=") || strings.HasPrefix(a, "--session-id="):
			return true
		}
	}
	return false
}

// claudeSessionArg extracts an explicit session ID passed to Claude Code via
// --session-id, --resume, or -r.
func claudeSessionArg(args []string) string {
	for i, a := range args {
		switch {
		case a == "--session-id" || a == "--resume" || a == "-r":
			if i+1 < len(args) {
				v := strings.TrimSpace(args[i+1])
				if v != "" && !strings.HasPrefix(v, "-") && !strings.ContainsAny(v, "/*?[") {
					return v
				}
			}
		case strings.HasPrefix(a, "--session-id="):
			v := strings.TrimSpace(strings.TrimPrefix(a, "--session-id="))
			if v != "" && !strings.ContainsAny(v, "/*?[") {
				return v
			}
		case strings.HasPrefix(a, "--resume="):
			v := strings.TrimSpace(strings.TrimPrefix(a, "--resume="))
			if v != "" && !strings.ContainsAny(v, "/*?[") {
				return v
			}
		case strings.HasPrefix(a, "-r="):
			v := strings.TrimSpace(strings.TrimPrefix(a, "-r="))
			if v != "" && !strings.ContainsAny(v, "/*?[") {
				return v
			}
		}
	}
	return ""
}

// explicitSessionArg extracts any explicit session/conversation ID from CLI
// arguments for claude, codex, or agy.
func explicitSessionArg(kind string, args []string) string {
	switch canonicalSessionKind(kind) {
	case "claude":
		return claudeSessionArg(args)
	case "codex":
		if id := codexResumeID(args); id != "" {
			return id
		}
		// Fallback for non-UUID resume ids in unit tests (e.g. "resume sess-1").
		for i := 0; i < len(args); i++ {
			if args[i] == "resume" && i+1 < len(args) {
				v := strings.TrimSpace(args[i+1])
				if v != "" && !strings.HasPrefix(v, "-") && !strings.ContainsAny(v, "/*?[") {
					return v
				}
			}
		}
		return ""
	case windowsCodexKind:
		return claudeSessionArg(args) // same --resume form, separate kind/store
	case "agy":
		return agyConversationArg(args)
	}
	return ""
}

// bornBeforeStart reports whether a candidate transcript's creation timestamp
// predates a fresh (non-resume) pane's launch timestamp.
//
// Whole-second timestamps (such as Antigravity's RFC3339 created_at or coarse
// filesystem timestamps) truncate sub-second precision, so they compare at
// whole-second granularity; sub-second timestamps compare strictly.
func bornBeforeStart(born, since time.Time) bool {
	if born.IsZero() || since.IsZero() {
		return true
	}
	if born.Nanosecond() == 0 {
		return born.Before(since.Truncate(time.Second))
	}
	return born.Before(since)
}

// normalizePromptForMatch strips agent transcript wrappers and the Collie
// worker collaboration footer, then collapses whitespace so an expected task
// brief can be compared reliably against a transcript's first user message.
func normalizePromptForMatch(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if m := agyRequestRe.FindStringSubmatch(s); m != nil {
		s = m[1]
	}
	s = unwrapPastedContent(s)
	if body, ok := collieBody(s); ok {
		s = body
	}
	if idx := strings.Index(s, workerBriefFooterHeading); idx >= 0 {
		s = s[:idx]
	}
	if strings.HasPrefix(strings.TrimSpace(s), `You are worker "`) {
		if idx := strings.Index(s, "Your task:"); idx >= 0 {
			s = s[idx+len("Your task:"):]
		}
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return strings.Join(fields, " ")
}

// promptMatch scores how well a transcript's first user prompt matches the
// expected initial prompt recorded when launching a pane/worker:
//
//	+2: exact normalized match
//	+1: prefix or middle-truncated match
//	 0: indeterminate (either side missing)
//	-1: clear mismatch
func promptMatch(expected, actual string) int {
	exp := normalizePromptForMatch(expected)
	act := normalizePromptForMatch(actual)
	if exp == "" || act == "" {
		return 0
	}
	if exp == act {
		return 2
	}
	expRunes := []rune(exp)
	actRunes := []rune(act)
	// Handle middle-truncated logs (e.g. Antigravity "<truncated N bytes>").
	if strings.Contains(act, "<truncated ") {
		const edge = 32
		if len(expRunes) >= edge && len(actRunes) >= edge &&
			string(expRunes[:edge]) == string(actRunes[:edge]) {
			return 1
		}
	}
	minLen := len(expRunes)
	if len(actRunes) < minLen {
		minLen = len(actRunes)
	}
	if minLen >= 16 && string(expRunes[:minLen]) == string(actRunes[:minLen]) {
		return 1
	}
	return -1
}

func (s *Server) rememberPaneSession(pane, kind, session string) {
	if s == nil || pane == "" || session == "" {
		return
	}
	kind = canonicalSessionKind(kind)
	if kind == "" {
		return
	}
	local, _ := split(pane)
	s.startMu.Lock()
	if s.paneSessions == nil {
		s.paneSessions = map[string]paneBoundSession{}
	}
	b := paneBoundSession{Kind: kind, Session: session}
	s.paneSessions[local] = b
	if pane != local {
		s.paneSessions[pane] = b
	}
	if s.excludedSessions != nil {
		delete(s.excludedSessions, sessionExcludeKey(kind, session))
	}
	s.startMu.Unlock()
}

func (s *Server) forgetPaneSession(pane string) {
	if s == nil || pane == "" {
		return
	}
	local, _ := split(pane)
	s.startMu.Lock()
	if s.paneSessions != nil {
		delete(s.paneSessions, pane)
		delete(s.paneSessions, local)
	}
	s.startMu.Unlock()
}

func (s *Server) boundSessionFor(kind, pane string) string {
	if s == nil || pane == "" {
		return ""
	}
	kind = canonicalSessionKind(kind)
	local, machine := split(pane)
	s.startMu.Lock()
	if b, ok := s.paneSessions[pane]; ok && b.Kind == kind && b.Session != "" {
		s.startMu.Unlock()
		return b.Session
	}
	if b, ok := s.paneSessions[local]; ok && b.Kind == kind && b.Session != "" {
		s.startMu.Unlock()
		return b.Session
	}
	s.startMu.Unlock()
	if kind == "agy" {
		if id := agySessionForPane(pane); id != "" {
			return id
		}
	}
	if machine == "" && s.sup != nil {
		s.sup.mu.Lock()
		for _, w := range s.sup.st.Workers {
			if w == nil || w.Ended || w.Session == "" || w.Machine != "" || w.PaneID == "" {
				continue
			}
			wLocal, _ := split(w.PaneID)
			if (w.PaneID == pane || wLocal == local) && canonicalSessionKind(w.Kind) == kind {
				sess := w.Session
				s.sup.mu.Unlock()
				return sess
			}
		}
		s.sup.mu.Unlock()
	}
	return ""
}

func (s *Server) rememberPanePrompt(pane, prompt string) {
	if s == nil || pane == "" {
		return
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return
	}
	local, _ := split(pane)
	s.startMu.Lock()
	if s.panePrompts == nil {
		s.panePrompts = map[string]string{}
	}
	s.panePrompts[local] = prompt
	if pane != local {
		s.panePrompts[pane] = prompt
	}
	s.startMu.Unlock()
}

func (s *Server) expectedPromptFor(pane, wantName string) string {
	if s == nil || pane == "" {
		return ""
	}
	local, machine := split(pane)
	s.startMu.Lock()
	if p := s.panePrompts[pane]; p != "" {
		s.startMu.Unlock()
		return p
	}
	if p := s.panePrompts[local]; p != "" {
		s.startMu.Unlock()
		return p
	}
	s.startMu.Unlock()
	if machine == "" && s.sup != nil {
		s.sup.mu.Lock()
		for _, w := range s.sup.st.Workers {
			if w == nil || w.Ended || w.Machine != "" || strings.TrimSpace(w.Task) == "" {
				continue
			}
			// Resumed workers keep an earlier conversation whose first user
			// message is unrelated to the follow-up task.
			if w.Session != "" {
				continue
			}
			wLocal, _ := split(w.PaneID)
			if (w.PaneID != "" && (w.PaneID == pane || wLocal == local)) || (wantName != "" && w.Name == wantName) {
				task := w.Task
				s.sup.mu.Unlock()
				return task
			}
		}
		s.sup.mu.Unlock()
	}
	return ""
}

func (s *Server) excludeSession(kind, session string) {
	if s == nil {
		return
	}
	key := sessionExcludeKey(kind, session)
	if key == "" {
		return
	}
	s.startMu.Lock()
	if s.excludedSessions == nil {
		s.excludedSessions = map[string]bool{}
	}
	s.excludedSessions[key] = true
	s.startMu.Unlock()
}

func (s *Server) unexcludeSession(kind, session string) {
	if s == nil {
		return
	}
	key := sessionExcludeKey(kind, session)
	if key == "" {
		return
	}
	s.startMu.Lock()
	if s.excludedSessions != nil {
		delete(s.excludedSessions, key)
	}
	s.startMu.Unlock()
}

func (s *Server) setObservedPaneName(pane, name string) {
	if s == nil || pane == "" || name == "" {
		return
	}
	local, _ := split(pane)
	s.startMu.Lock()
	if s.observedNames == nil {
		s.observedNames = map[string]string{}
	}
	s.observedNames[local] = name
	if pane != local {
		s.observedNames[pane] = name
	}
	s.startMu.Unlock()
}

// observePaneName records the live agent name reported by herdr for pane. If
// herdr reused a pane ID for a different agent name (e.g. on a remote node),
// it retires any stale transcript claim from the previous agent.
func (s *Server) observePaneName(pane, name string) {
	if s == nil || pane == "" || name == "" {
		return
	}
	local, _ := split(pane)
	herdrPrev := ""
	if s.herdr != nil {
		herdrPrev = s.herdr.Name(local)
	}
	s.startMu.Lock()
	if s.observedNames == nil {
		s.observedNames = map[string]string{}
	}
	prev := s.observedNames[local]
	if prev == "" {
		prev = herdrPrev
	}
	reused := prev != "" && prev != name
	s.observedNames[local] = name
	if pane != local {
		s.observedNames[pane] = name
	}
	s.startMu.Unlock()
	if reused {
		s.markStarted(pane)
		s.startMu.Lock()
		if s.observedNames == nil {
			s.observedNames = map[string]string{}
		}
		s.observedNames[local] = name
		if pane != local {
			s.observedNames[pane] = name
		}
		s.startMu.Unlock()
	}
}

// recordLiveHerdrSessions refreshes this server's snapshot of explicit
// agent_session bindings reported by herdr for local panes and claims their
// resolved transcript paths so guessing panes cannot steal them.
func (s *Server) recordLiveHerdrSessions(agents []Agent) {
	if s == nil {
		return
	}
	snap := make(map[string]livePaneSession)
	for _, a := range agents {
		local, machine := split(a.PaneID)
		if machine != "" || local == "" {
			continue
		}
		if nm := deref(a.Name); nm != "" {
			s.observePaneName(local, nm)
		}
		if a.Session == nil {
			continue
		}
		kind := canonicalSessionKind(deref(a.Agent))
		sid := sessionID(a.Session.Kind, a.Session.Value)
		if strings.ContainsAny(sid, "/") {
			sid = ""
		}
		if kind == "" && sid == "" {
			continue
		}
		var path string
		if a.Session.Kind == "path" && isFile(a.Session.Value) {
			path = a.Session.Value
		} else if sid != "" && kind != "" {
			if p, _ := s.findTranscriptByExplicitID(kind, sid); p != "" {
				path = p
			}
		}
		if path != "" {
			claimTranscript(path, local)
		}
		if sid != "" || path != "" {
			snap[local] = livePaneSession{Kind: kind, Session: sid, Path: path}
		}
	}
	s.startMu.Lock()
	s.liveHerdrSess = snap
	s.startMu.Unlock()
}

// collectExcludedSessions gathers all session IDs of kind on this machine that
// are already owned by another active/ended worker, another live pane, another
// explicit pane binding, or archived session history.
//
// Must be called BEFORE acquiring claimed.Lock() so lock ordering stays acyclic.
func (s *Server) collectExcludedSessions(kind, pane string) map[string]bool {
	kind = canonicalSessionKind(kind)
	local, _ := split(pane)
	out := map[string]bool{}
	if s == nil || kind == "" {
		return out
	}
	prefix := kind + ":"

	s.startMu.Lock()
	for k := range s.excludedSessions {
		if strings.HasPrefix(k, prefix) {
			if sid := strings.TrimPrefix(k, prefix); sid != "" {
				out[sid] = true
			}
		}
	}
	for p, b := range s.paneSessions {
		pLocal, _ := split(p)
		if p != pane && pLocal != local && b.Kind == kind && b.Session != "" {
			out[b.Session] = true
		}
	}
	for p, ls := range s.liveHerdrSess {
		pLocal, _ := split(p)
		if p != pane && pLocal != local && ls.Session != "" && (ls.Kind == "" || ls.Kind == kind) {
			out[ls.Session] = true
		}
	}
	s.startMu.Unlock()

	if kind == "agy" {
		agyPaneSessions.Lock()
		for p, sid := range agyPaneSessions.m {
			pLocal, _ := split(p)
			if p != pane && pLocal != local && sid != "" {
				out[sid] = true
			}
		}
		agyPaneSessions.Unlock()
	}

	if s.sup != nil {
		s.sup.mu.Lock()
		for _, w := range s.sup.st.Workers {
			if w == nil || w.Session == "" || w.Machine != "" {
				continue
			}
			if canonicalSessionKind(w.Kind) != kind {
				continue
			}
			if !w.Ended && w.PaneID != "" {
				wLocal, _ := split(w.PaneID)
				if w.PaneID == pane || wLocal == local {
					continue
				}
			}
			out[w.Session] = true
		}
		s.sup.mu.Unlock()

		history.Lock()
		s.loadHistory()
		for _, e := range history.list {
			if e == nil || e.Session == "" || e.Machine != "" {
				continue
			}
			if canonicalSessionKind(e.Kind) == kind {
				out[e.Session] = true
			}
		}
		history.Unlock()
	}

	return out
}

func pathSessionIDForClaim(path string) (kind, sid string) {
	base := filepath.Base(path)
	switch {
	case strings.HasPrefix(base, "rollout-") && strings.HasSuffix(base, ".jsonl"):
		return "codex", sessionID("path", path)
	case base == "transcript.jsonl" || base == "transcript_full.jsonl":
		dir := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
		if conversationRe.MatchString(dir) {
			return "agy", dir
		}
	case isClaudeTranscriptPath(path):
		return "claude", claudeSessionID(path)
	}
	return "", ""
}

// isPathClaimedByOtherLocked reports whether path (or its symlink-resolved
// equivalent) is already claimed by another pane or retired (owner == "").
// Caller must hold claimed.Lock().
func isPathClaimedByOtherLocked(path, pane string) bool {
	if owner, taken := claimed.m[path]; taken && owner != pane {
		return true
	}
	canon := normPath(path)
	for p, owner := range claimed.m {
		if owner == pane {
			continue
		}
		if p == path || (canon != "" && normPath(p) == canon) {
			return true
		}
	}
	return false
}

// findTranscriptByExplicitID resolves a known session ID directly without
// invoking any guess* fallback.
func (s *Server) findTranscriptByExplicitID(kind, id string) (path, format string) {
	if s == nil || id == "" || strings.ContainsAny(id, "/*?[") {
		return "", ""
	}
	kind = canonicalSessionKind(kind)
	switch kind {
	case "claude":
		root := s.claudeConfigDir()
		if m, _ := tccPermGuard.glob(filepath.Join(root, "projects", "*", id+".jsonl")); len(m) > 0 {
			return m[0], "claude"
		}
	case "codex":
		root := envOr("CODEX_HOME", filepath.Join(s.home, ".codex"))
		if m, _ := tccPermGuard.glob(filepath.Join(root, "sessions", "*", "*", "*", "rollout-*"+id+".jsonl")); len(m) > 0 {
			return m[len(m)-1], "codex"
		}
	case windowsCodexKind:
		if p := filepath.Join(s.bridgeTranscriptDir(kind), id+".jsonl"); isFile(p) {
			return p, "codex"
		}
	case "agy":
		brain := filepath.Join(s.agyCLIHome(), "brain")
		if p := s.agyTranscriptByID(brain, id); p != "" {
			return p, "agy"
		}
	}
	return "", ""
}

// collectRemoteExcludeSessions gathers all "kind:session" pairs known by the
// hub for machine (active workers, ended workers, and history) so a remote
// collie node can enforce the same exclusive claimed set locally.
func (s *Server) collectRemoteExcludeSessions(machine string) []string {
	if s == nil || machine == "" {
		return nil
	}
	seen := map[string]bool{}
	add := func(kind, sid string) {
		if k := sessionExcludeKey(kind, sid); k != "" {
			seen[k] = true
		}
	}
	if s.sup != nil {
		s.sup.mu.Lock()
		for _, w := range s.sup.st.Workers {
			if w != nil && w.Machine == machine && w.Session != "" {
				add(w.Kind, w.Session)
			}
		}
		s.sup.mu.Unlock()

		history.Lock()
		s.loadHistory()
		for _, e := range history.list {
			if e != nil && e.Machine == machine && e.Session != "" {
				add(e.Kind, e.Session)
			}
		}
		history.Unlock()
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	return out
}

// syncRemotePaneContext pushes launch/session/exclusion metadata to a remote
// node over its yamux tunnel. Best-effort: older nodes that do not implement
// POST /api/node/pane-context return 404 and are ignored cleanly.
func (s *Server) syncRemotePaneContext(ctx context.Context, machine string, payload nodePaneContext) {
	if s == nil || machine == "" || s.herdr == nil {
		return
	}
	client, err := s.herdr.Client(machine)
	if err != nil {
		return
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(tctx, http.MethodPost, "http://node/api/node/pane-context", bytes.NewReader(b))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

// syncRemoteMachineSessions pushes the hub's known active panes and excluded
// sessions for machine whenever that node connects or reconnects.
func (s *Server) syncRemoteMachineSessions(machine string) {
	if s == nil || machine == "" || s.sup == nil {
		return
	}
	payload := nodePaneContext{
		ExcludeSessions: s.collectRemoteExcludeSessions(machine),
	}
	s.sup.mu.Lock()
	for _, w := range s.sup.st.Workers {
		if w == nil || w.Ended || w.Machine != machine || w.PaneID == "" {
			continue
		}
		local, _ := split(w.PaneID)
		pc := nodePaneContext{
			PaneID:          local,
			Name:            w.Name,
			Kind:            canonicalSessionKind(w.Kind),
			Cwd:             w.Cwd,
			ExplicitSession: w.Session,
		}
		if w.Session == "" && strings.TrimSpace(w.Task) != "" {
			pc.Prompt = w.Task
		}
		payload.Panes = append(payload.Panes, pc)
	}
	s.sup.mu.Unlock()
	if len(payload.ExcludeSessions) == 0 && len(payload.Panes) == 0 {
		return
	}
	s.syncRemotePaneContext(context.Background(), machine, payload)
}

func (s *Server) applyNodePaneContext(pc nodePaneContext) {
	for _, entry := range pc.ExcludeSessions {
		if k, sid, ok := strings.Cut(entry, ":"); ok {
			s.excludeSession(k, sid)
		}
	}
	if pc.PaneID != "" {
		local, _ := split(pc.PaneID)
		if pc.MarkStarted {
			s.markStarted(local)
		}
		if pc.Kind != "" {
			s.rememberPaneKind(local, canonicalSessionKind(pc.Kind))
		}
		if pc.Name != "" {
			s.observePaneName(local, pc.Name)
			if s.herdr != nil {
				s.herdr.Remember(local, pc.Name)
			}
		}
		if pc.ExplicitSession != "" && pc.Kind != "" {
			kind := canonicalSessionKind(pc.Kind)
			s.rememberPaneSession(local, kind, pc.ExplicitSession)
			if kind == "agy" {
				s.rememberAgySession(local, pc.ExplicitSession)
			}
			if p, _ := s.findTranscriptByExplicitID(kind, pc.ExplicitSession); p != "" {
				claimTranscript(p, local)
			}
		} else if pc.Prompt != "" {
			s.rememberPanePrompt(local, pc.Prompt)
		}
	}
	for _, sub := range pc.Panes {
		s.applyNodePaneContext(sub)
	}
}

// handleNodePaneContext is served only on NodeRoutes() inside the authenticated
// hub-to-node tunnel.
func (s *Server) handleNodePaneContext(w http.ResponseWriter, r *http.Request) {
	var pc nodePaneContext
	if !decode(w, r, &pc) {
		return
	}
	s.applyNodePaneContext(pc)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// sessionOwnedByOtherWorkerLocked reports whether session on machine/kind is
// already assigned to another worker or archived in ended history. Caller must
// hold sp.mu.
func (sp *Super) sessionOwnedByOtherWorkerLocked(machine, kind, session, selfName string) bool {
	kind = canonicalSessionKind(kind)
	if kind == "" || session == "" {
		return false
	}
	for _, other := range sp.st.Workers {
		if other == nil || other.Name == selfName || other.Session == "" {
			continue
		}
		if other.Machine == machine && canonicalSessionKind(other.Kind) == kind && other.Session == session {
			return true
		}
	}
	if sp.s != nil {
		history.Lock()
		sp.s.loadHistory()
		for _, e := range history.list {
			if e != nil && e.Machine == machine && canonicalSessionKind(e.Kind) == kind && e.Session == session {
				history.Unlock()
				return true
			}
		}
		history.Unlock()
	}
	return false
}
