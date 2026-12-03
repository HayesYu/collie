package collie

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Codex does not need a global ~/.codex/hooks.json integration for Collie to
// drive it; without the hook, herdr leaves agent_session empty. Like guessAgy,
// guessCodex pairs a pane with its rollout-*.jsonl under $CODEX_HOME/sessions
// using cwd + creation time and claims each rollout exclusively per pane so
// multiple panes in the same directory never cross-talk.

func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a = strings.TrimSuffix(filepath.Clean(a), "/")
	b = strings.TrimSuffix(filepath.Clean(b), "/")
	if a == b {
		return true
	}
	if shouldSkipMacOSBackgroundPath("", a) || shouldSkipMacOSBackgroundPath("", b) {
		return false
	}
	ra, err1 := tccPermGuard.evalSymlinks(a)
	rb, err2 := tccPermGuard.evalSymlinks(b)
	if err1 == nil && err2 == nil {
		return strings.TrimSuffix(filepath.Clean(ra), "/") == strings.TrimSuffix(filepath.Clean(rb), "/")
	}
	return false
}

type codexMetaInfo struct {
	id          string
	cwd         string
	born        time.Time
	subagent    bool
	workerName  string
	isRouter    bool
	firstPrompt string
	hasPrompt   bool
}

func isCodexSubagentSource(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return strings.EqualFold(strings.TrimSpace(s), "subagent")
	}
	var obj map[string]any
	if json.Unmarshal(trimmed, &obj) == nil {
		if _, ok := obj["subagent"]; ok {
			return true
		}
		if t, ok := obj["type"].(string); ok && strings.EqualFold(strings.TrimSpace(t), "subagent") {
			return true
		}
	}
	return false
}

func extractCodexUserText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimSpace(s)
		if s == "" || noise(s) {
			return ""
		}
		return s
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, b := range blocks {
			t := strings.TrimSpace(b.Text)
			if t != "" && !noise(t) {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n\n")
	}
	return ""
}

// codexRolloutMetaFull inspects the leading lines of a Codex rollout JSONL to
// recover its session id, cwd, immutable creation timestamp, subagent flag,
// first non-noise user prompt, and optional Collie worker/router identity.
func codexRolloutMetaFull(path string, fi os.FileInfo) codexMetaInfo {
	var info codexMetaInfo
	if f, err := tccPermGuard.open(path); err == nil {
		defer f.Close()
		r := bufio.NewReaderSize(f, 64<<10)
		const (
			maxLines    = 48
			maxLineSize = 512 << 10
			maxTotal    = 1 << 20
		)
		var total int
		for i := 0; i < maxLines && total < maxTotal; i++ {
			line, err := r.ReadBytes('\n')
			if len(line) == 0 && err != nil {
				break
			}
			total += len(line)
			if len(line) <= maxLineSize {
				var e struct {
					Type      string `json:"type"`
					Timestamp string `json:"timestamp"`
					Payload   struct {
						ID           string          `json:"id"`
						Cwd          string          `json:"cwd"`
						Timestamp    string          `json:"timestamp"`
						Source       json.RawMessage `json:"source"`
						ForkedFromID string          `json:"forked_from_id"`
						Type         string          `json:"type"`
						Role         string          `json:"role"`
						Content      json.RawMessage `json:"content"`
						Message      string          `json:"message"`
					} `json:"payload"`
				}
				if json.Unmarshal(line, &e) == nil {
					if i == 0 || e.Type == "session_meta" {
						if info.id == "" && e.Payload.ID != "" {
							info.id = e.Payload.ID
						}
						if info.cwd == "" && e.Payload.Cwd != "" {
							info.cwd = e.Payload.Cwd
						}
						if info.born.IsZero() {
							for _, ts := range []string{e.Payload.Timestamp, e.Timestamp} {
								if t, ok := parseRFC3339Any(ts); ok {
									info.born = t
									break
								}
							}
						}
						if e.Payload.ForkedFromID != "" || isCodexSubagentSource(e.Payload.Source) {
							info.subagent = true
							break
						}
					}
					if !info.hasPrompt {
						var prompt string
						switch {
						case e.Type == "response_item" && e.Payload.Type == "message" && e.Payload.Role == "user":
							prompt = extractCodexUserText(e.Payload.Content)
						case e.Type == "event_msg" && e.Payload.Type == "user_message":
							t := strings.TrimSpace(e.Payload.Message)
							if t != "" && !noise(t) {
								prompt = t
							}
						}
						if prompt != "" {
							info.firstPrompt = prompt
							info.hasPrompt = true
							if match := agyWorkerLineRe.FindStringSubmatch(prompt); match != nil {
								info.workerName = match[1]
							} else if match := agyWorkerBriefRe.FindStringSubmatch(prompt); match != nil {
								info.workerName = match[1]
							}
							if strings.Contains(prompt, "[collie] Session start.") {
								info.isRouter = true
							}
							if info.id != "" && info.cwd != "" && !info.born.IsZero() {
								break
							}
						}
					}
				}
			}
			if err == io.EOF || err != nil {
				break
			}
		}
	}
	if info.id == "" {
		info.id = sessionID("path", path)
	}
	if info.born.IsZero() && fi != nil {
		if bt := birthTime(fi); !bt.IsZero() {
			info.born = bt
		} else {
			info.born = fi.ModTime()
		}
	}
	return info
}

// codexRolloutMeta reads a rollout's session id, cwd, and creation timestamp
// from its session_meta header line, falling back to birthTime / ModTime.
func codexRolloutMeta(path string, fi os.FileInfo) (id, cwd string, born time.Time) {
	info := codexRolloutMetaFull(path, fi)
	return info.id, info.cwd, info.born
}

// codexSessionID returns the resume id for a Codex rollout path.
func codexSessionID(path string) string {
	if id := sessionID("path", path); id != "" {
		return id
	}
	id, _ := codexMeta(path)
	return id
}

// codexTitlePart strips the " | <user>" suffix Codex appends to terminal titles.
func codexTitlePart(tt string) string {
	if i := strings.LastIndex(tt, " | "); i > 0 {
		tt = tt[:i]
	}
	return strings.TrimSpace(tt)
}

// claimTranscript explicitly binds a known transcript path (e.g. from
// `codex resume <id>` or an explicit agent_session) to pane.
func claimTranscript(path, pane string) {
	pane, _ = split(pane)
	if path == "" || pane == "" {
		return
	}
	claimed.Lock()
	defer claimed.Unlock()
	for p, owner := range claimed.m {
		if owner == pane && p != path {
			claimed.m[p] = ""
		}
	}
	claimed.m[path] = pane
}

// canBindCodexTitleSession validates a Codex session ID resolved from a
// terminal title against the exclusive claimed set, strict birth-time lower
// bound, cwd, worker identity, and expected prompt before binding it to pane.
func (s *Server) canBindCodexTitleSession(pane, cwd, id string) (string, bool) {
	pane, _ = split(pane)
	if s == nil || pane == "" || id == "" {
		return "", false
	}
	if bound := s.boundSessionFor("codex", pane); bound != "" && bound != id {
		return "", false
	}
	excluded := s.collectExcludedSessions("codex", pane)
	if excluded[id] {
		return "", false
	}
	p, _ := s.findTranscriptByExplicitID("codex", id)
	if p == "" {
		return "", false
	}
	claimed.Lock()
	taken := isPathClaimedByOtherLocked(p, pane)
	claimed.Unlock()
	if taken {
		return "", false
	}
	fi, err := tccPermGuard.stat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return "", false
	}
	meta := codexRolloutMetaFull(p, fi)
	if meta.subagent {
		return "", false
	}
	if cwd != "" && meta.cwd != "" && !sameDir(meta.cwd, cwd) {
		return "", false
	}
	if since, known := s.startedAt(pane); known && s.boundSessionFor("codex", pane) == "" {
		if bornBeforeStart(meta.born, since) {
			return "", false
		}
	}
	wantName := s.paneName(pane)
	if wantName != "" {
		if meta.workerName != "" && meta.workerName != wantName {
			return "", false
		}
		if meta.isRouter && wantName != routerName {
			return "", false
		}
		if wantName == routerName && meta.workerName != "" {
			return "", false
		}
	}
	if exp := s.expectedPromptFor(pane, wantName); exp != "" {
		if !meta.hasPrompt || promptMatch(exp, meta.firstPrompt) < 0 {
			return "", false
		}
	}
	return p, true
}

func (s *Server) guessCodex(root, pane, cwd string) string {
	if sess := s.boundSessionFor("codex", pane); sess != "" {
		if m, _ := tccPermGuard.glob(filepath.Join(root, "sessions", "*", "*", "*", "rollout-*"+sess+".jsonl")); len(m) > 0 {
			p := m[len(m)-1]
			claimTranscript(p, pane)
			return p
		}
		// Explicitly bound session (codex resume) not found: never guess another rollout.
		return ""
	}
	pane, _ = split(pane)
	if pane == "" {
		return ""
	}
	since, known := s.startedAt(pane)
	wantName := s.paneName(pane)
	expectedPrompt := s.expectedPromptFor(pane, wantName)
	excluded := s.collectExcludedSessions("codex", pane)

	claimed.Lock()
	defer claimed.Unlock()
	for p, owner := range claimed.m {
		if owner == pane && strings.HasPrefix(filepath.Base(p), "rollout-") && tccPermGuard.isFile(p) {
			return p
		}
	}
	if cwd == "" {
		return ""
	}
	cutoff6h := time.Now().Add(-6 * time.Hour)
	modFloor := cutoff6h
	if known {
		modFloor = since.Truncate(time.Second)
	}

	files, _ := tccPermGuard.glob(filepath.Join(root, "sessions", "*", "*", "*", "rollout-*.jsonl"))
	type cand struct {
		path        string
		born        time.Time
		mod         time.Time
		exact       bool
		promptScore int
	}
	var cs []cand
	for _, f := range files {
		if isPathClaimedByOtherLocked(f, pane) {
			continue
		}
		fi, err := tccPermGuard.stat(f)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.ModTime().Before(modFloor) {
			continue
		}
		meta := codexRolloutMetaFull(f, fi)
		if meta.subagent {
			continue
		}
		if meta.id != "" && excluded[meta.id] {
			continue
		}
		if !sameDir(meta.cwd, cwd) {
			continue
		}
		if known {
			if bornBeforeStart(meta.born, since) {
				continue
			}
		} else if meta.born.Before(cutoff6h) {
			continue
		}
		if wantName != "" {
			if meta.workerName != "" && meta.workerName != wantName {
				continue
			}
			if meta.isRouter && wantName != routerName {
				continue
			}
			if wantName == routerName && meta.workerName != "" {
				continue
			}
		}
		pm := 0
		if expectedPrompt != "" {
			if !meta.hasPrompt {
				// Wait for the initial user prompt to land before claiming so
				// concurrent header-only rollouts in the same dir never swap.
				continue
			}
			pm = promptMatch(expectedPrompt, meta.firstPrompt)
			if pm < 0 {
				continue
			}
		}
		exact := wantName != "" && (meta.workerName == wantName || (wantName == routerName && meta.isRouter))
		cs = append(cs, cand{path: f, born: meta.born, mod: fi.ModTime(), exact: exact, promptScore: pm})
	}
	if len(cs) == 0 {
		return ""
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].promptScore != cs[j].promptScore {
			return cs[i].promptScore > cs[j].promptScore
		}
		if cs[i].exact != cs[j].exact {
			return cs[i].exact
		}
		if known {
			if !cs[i].born.Equal(cs[j].born) {
				return cs[i].born.Before(cs[j].born)
			}
			return cs[i].mod.After(cs[j].mod)
		}
		// Unknown start time: prefer the most recently active rollout.
		if !cs[i].mod.Equal(cs[j].mod) {
			return cs[i].mod.After(cs[j].mod)
		}
		return cs[i].born.After(cs[j].born)
	})
	claimed.m[cs[0].path] = pane
	return cs[0].path
}
