package collie

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SubagentCall carries structured metadata for a subagent invocation tool call
// (Antigravity invoke_subagent/swarm, Claude Agent/Task, Codex spawn_agent).
type SubagentCall struct {
	Type   string `json:"type,omitempty"`
	Role   string `json:"role,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	Model  string `json:"model,omitempty"`
	ID     string `json:"id,omitempty"`
}

// DiffStat summarizes line-level additions and removals for an edit tool call.
type DiffStat struct {
	Added   int `json:"added,omitempty"`
	Removed int `json:"removed,omitempty"`
}

// Message is one entry of the conversation view that wraps an agent terminal.
type Message struct {
	Kind string `json:"kind"` // user | assistant | thought | tool | ask
	Text string `json:"text,omitempty"`
	Name string `json:"name,omitempty"`
	// ask: the agent's question to the human (Claude's AskUserQuestion, or
	// the Claude app's end-of-turn box); Options are its answers' labels,
	// Output the answer once given, Input a recap that came with it.
	Options    []string      `json:"options,omitempty"`
	Input      string        `json:"input,omitempty"`
	Detail     string        `json:"detail,omitempty"`
	Output     string        `json:"output,omitempty"`
	Error      bool          `json:"error,omitempty"`
	Subagent   *SubagentCall `json:"subagent,omitempty"`
	Phase      string        `json:"phase,omitempty"`       // assistant: "interim" (timeline note) | ""/"final" (default)
	TurnID     string        `json:"turn_id,omitempty"`     // turn grouping key, advances on each user message
	StepID     string        `json:"step_id,omitempty"`     // stable disclosure key (tool_call_id / byte-offset)
	Category   string        `json:"category,omitempty"`    // tool semantic category: read | search | edit | command | subagent | web
	Status     string        `json:"status,omitempty"`      // running | done | error | interrupted | canceled
	Summary    string        `json:"summary,omitempty"`     // thought first-line summary / tool single-line target
	Diff       string        `json:"diff,omitempty"`        // optional unified diff for edit tools
	DiffStat   *DiffStat     `json:"diff_stat,omitempty"`   // {added, removed}
	StartedAt  int64         `json:"started_at,omitempty"`  // Unix ms
	DurationMs int64         `json:"duration_ms,omitempty"` // elapsed ms
	Truncated  bool          `json:"truncated,omitempty"`   // thought body clipped at maxThought
	at         int64         // where in the log its line starts
}

// transcript incrementally parses an agent's JSONL session log.
type transcript struct {
	path      string
	format    string // claude | codex | agy | acp
	offset    int64
	msgs      []*Message
	tools     map[string]*Message
	pending   []*Message // agy: tool calls waiting for their output, in order
	lastID    string
	turnID    string   // current turn_id (immutable byte-offset key of the turn's user line)
	lastPlan  *Message // latest update_steps / TodoWrite / update_plan tool call across the full log
	dropped   int      // messages trimmed off the front, so positions stay stable
	userCount int      // monotonic total user messages parsed in this transcript
	partial   bool     // offset may be mid-line: skip to the next line first
	began     int64    // where reading started (0: the top of the log)
	lineAt    int64    // where the line being parsed starts
	limit     int64    // stop reading here (0: at the end)
}

const (
	maxMessages         = 60      // what a viewer gets first; older ones load on demand
	maxTailTurnMessages = 240     // bounded lookback for a single long turn without a user boundary in the last maxMessages
	maxTailTurnBytes    = 4 << 20 // max tail byte window grown while looking back for a single long turn's starting user
	maxOutput           = 1600
	maxInput            = 400
	maxDetail           = 2400
	maxThought          = 8000
	maxDiff             = 4000
)

// resolveTranscriptPath maps Antigravity's compact transcript.jsonl to its
// sibling transcript_full.jsonl when present, since transcript.jsonl clips
// long fields while transcript_full.jsonl keeps the full text line for line.
func resolveTranscriptPath(path, format string) string {
	if format == "agy" && strings.HasSuffix(path, "transcript.jsonl") {
		if full := strings.TrimSuffix(path, "transcript.jsonl") + "transcript_full.jsonl"; full != path && isFile(full) {
			return full
		}
	}
	return path
}

func newTranscript(path, format string) *transcript {
	path = resolveTranscriptPath(path, format)
	return &transcript{path: path, format: format, tools: map[string]*Message{}}
}

func clipRaw(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut] + " …"
}

func clip(s string, n int) string {
	return clipRaw(strings.TrimSpace(s), n)
}

func clipThoughtRaw(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	return clipRaw(s, n), true
}

func clipThought(s string, n int) (string, bool) {
	return clipThoughtRaw(strings.TrimSpace(s), n)
}

// update reads any complete lines appended since the last call. It reports
// whether the conversation changed.
func (t *transcript) update() bool {
	// If an Antigravity session was opened while only compact transcript.jsonl
	// existed and sibling transcript_full.jsonl appeared afterwards, upgrade to
	// the full log once it has caught up so truncated_fields never persist in
	// live views.
	if t.limit == 0 && t.format == "agy" && strings.HasSuffix(t.path, "transcript.jsonl") {
		if full := resolveTranscriptPath(t.path, t.format); full != t.path {
			if ffi, err := os.Stat(full); err == nil && ffi.Mode().IsRegular() && ffi.Size() > 0 {
				next := newTranscript(full, t.format)
				if ffi.Size() > 1<<20 {
					next.openTail()
				} else {
					next.update()
				}
				if len(next.msgs) > 0 && (ffi.Size() > 1<<20 || len(next.msgs) >= len(t.msgs)) {
					*t = *next
					return true
				}
			}
		}
	}
	if fi, err := os.Stat(t.path); err != nil || fi.Size() == t.offset {
		return false
	}
	f, err := os.Open(t.path)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() == t.offset {
		return false
	}
	if fi.Size() < t.offset { // rewritten
		*t = *newTranscript(t.path, t.format)
	}
	f.Seek(t.offset, io.SeekStart)
	r := bufio.NewReaderSize(f, 1<<20)
	if t.partial {
		skip, err := r.ReadBytes('\n')
		if err != nil {
			return false
		}
		t.offset += int64(len(skip))
		t.partial = false
		t.began = t.offset
	}
	changed := false
	for t.limit == 0 || t.offset < t.limit {
		line, err := r.ReadBytes('\n')
		if err != nil { // incomplete trailing line: retry next tick
			break
		}
		t.lineAt = t.offset
		t.offset += int64(len(line))
		changed = t.line(line) || changed
	}
	if len(t.msgs) > maxMessages*2 && t.limit == 0 { // a bounded read keeps all it reads
		if len(t.msgs) > maxTailTurnMessages || t.hasUserInLast(maxMessages) {
			if keepFrom := t.tailStart(); keepFrom > 0 {
				t.dropped += keepFrom
				t.msgs = append([]*Message(nil), t.msgs[keepFrom:]...)
			}
		}
	}
	return changed
}

// openTail reads only the end of a long log: enough of it to fill the view,
// growing the window when the last few megabytes hold too few messages or when
// a single long turn has not yet reached its starting user message within the
// bounded lookback cap. A 40 MB Claude session otherwise takes most of a second
// to open.
func (t *transcript) openTail() {
	fi, err := os.Stat(t.path)
	if err != nil {
		return
	}
	for win := int64(1 << 20); ; win *= 4 {
		*t = *newTranscript(t.path, t.format)
		if win >= fi.Size() {
			t.update()
			return
		}
		t.offset, t.partial = fi.Size()-win, true
		t.update()
		if len(t.msgs) >= maxMessages/2 {
			if !t.viewHasUser() && len(t.msgs) < maxTailTurnMessages && t.dropped == 0 && win < maxTailTurnBytes {
				continue
			}
			if t.lastPlan == nil && t.began > 0 {
				t.lastPlan = findLatestPlanBefore(t.path, t.format, t.began)
			}
			return
		}
	}
}

func isPlanToolName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "update_steps", "todowrite", "todo_write", "update_plan":
		return true
	}
	return false
}

func isPlanMessage(m *Message) bool {
	if m == nil || m.Kind != "tool" || !isPlanToolName(m.Name) {
		return false
	}
	return strings.TrimSpace(m.Detail) != "" || strings.TrimSpace(m.Input) != ""
}

func chunkHasPlanMarker(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	low := bytes.ToLower(b)
	return bytes.Contains(low, []byte("update_steps")) ||
		bytes.Contains(low, []byte("todowrite")) ||
		bytes.Contains(low, []byte("todo_write")) ||
		bytes.Contains(low, []byte("update_plan"))
}

// findLatestPlanBefore scans backwards from `before` for the most recent
// structured plan/todo tool call when openTail's initial byte window started
// past the last update_steps / TodoWrite / update_plan entry.
func findLatestPlanBefore(path, format string, before int64) *Message {
	if before <= 0 || path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	const (
		defaultChunk = 512 << 10
		maxLineChunk = 16 << 20
		maxBackScan  = 64 << 20
	)
	minStart := int64(0)
	if before > maxBackScan {
		minStart = before - maxBackScan
	}
	isACP := format == "doubao" || format == "cursor" || format == "pi" || format == "omp" || format == "acp"
	end := before
	chunkSize := int64(defaultChunk)
	for end > minStart {
		start := end - chunkSize
		if start < minStart {
			start = minStart
		}
		buf := make([]byte, end-start)
		n, _ := f.ReadAt(buf, start)
		if n <= 0 {
			break
		}
		buf = buf[:n]
		var aligned []byte
		var nextEnd int64
		if start > 0 {
			nl := bytes.IndexByte(buf, '\n')
			if nl < 0 || nl == len(buf)-1 || start+int64(nl)+1 >= end {
				if start == minStart || chunkSize >= maxLineChunk {
					break
				}
				chunkSize *= 2
				continue
			}
			aligned = buf[nl+1:]
			nextEnd = start + int64(nl) + 1
		} else {
			aligned = buf
			nextEnd = 0
		}
		chunkSize = defaultChunk
		if chunkHasPlanMarker(aligned) {
			lines := bytes.Split(aligned, []byte{'\n'})
			if isACP {
				tmp := &transcript{format: format, tools: map[string]*Message{}}
				for _, ln := range lines {
					if len(ln) > 0 {
						tmp.line(ln)
					}
				}
				if tmp.lastPlan != nil {
					return tmp.lastPlan
				}
			} else {
				for i := len(lines) - 1; i >= 0; i-- {
					ln := lines[i]
					if len(ln) == 0 || !chunkHasPlanMarker(ln) {
						continue
					}
					tmp := &transcript{format: format, tools: map[string]*Message{}}
					tmp.line(ln)
					if tmp.lastPlan != nil {
						return tmp.lastPlan
					}
				}
			}
		}
		end = nextEnd
	}
	return nil
}

// TodoProgress summarizes an active agent's latest structured plan/todo list
// (from update_steps / TodoWrite / update_plan) for compact sidebar display.
type TodoProgress struct {
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Step    int    `json:"step,omitempty"`    // 1-based active step index (or Done when none active)
	Current string `json:"current,omitempty"` // active step title (empty when all done)
}

type todoCacheEntry struct {
	size    int64
	modNano int64
	format  string
	todo    *TodoProgress
}

var todoCache = struct {
	sync.Mutex
	m map[string]todoCacheEntry
}{m: map[string]todoCacheEntry{}}

func cloneTodoProgress(p *TodoProgress) *TodoProgress {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}

func parseTodoProgressFromPlan(m *Message) *TodoProgress {
	if !isPlanMessage(m) {
		return nil
	}
	var done, total int
	activeIdx := -1
	var activeTitle, firstPending, firstTitle string

	if det := strings.TrimSpace(m.Detail); det != "" {
		for _, rawLine := range strings.Split(det, "\n") {
			ln := strings.TrimSpace(rawLine)
			if len(ln) < 5 || ln[0] != '[' || ln[2] != ']' || ln[3] != ' ' {
				continue
			}
			title := strings.TrimSpace(ln[4:])
			if title == "" {
				continue
			}
			switch ln[1] {
			case 'x', 'X':
				done++
			case '>':
				if activeIdx < 0 {
					activeIdx = total
					activeTitle = title
				}
			case ' ':
				if firstPending == "" {
					firstPending = title
				}
			case '-', '!':
			default:
				continue
			}
			if firstTitle == "" {
				firstTitle = title
			}
			total++
		}
	}

	if total == 0 {
		raw := strings.TrimSpace(m.Detail)
		if raw == "" {
			raw = strings.TrimSpace(m.Input)
		}
		if strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "[") {
			var parsed any
			if json.Unmarshal([]byte(raw), &parsed) == nil {
				var arr []any
				switch v := parsed.(type) {
				case []any:
					arr = v
				case map[string]any:
					if rawSteps, ok := lookupArg(v, "steps", "todos", "plan"); ok {
						arr, _ = rawSteps.([]any)
					}
				}
				for _, item := range arr {
					step, ok := item.(map[string]any)
					if !ok {
						continue
					}
					title := argString(step, "title", "content", "step", "activeForm")
					if title == "" {
						continue
					}
					st := strings.ToLower(argString(step, "status"))
					switch st {
					case "done", "completed":
						done++
					case "in_progress", "running", "active":
						if activeIdx < 0 {
							activeIdx = total
							activeTitle = title
						}
					case "skipped", "cancelled", "canceled", "failed", "error":
					default:
						if firstPending == "" {
							firstPending = title
						}
					}
					if firstTitle == "" {
						firstTitle = title
					}
					total++
				}
			}
		}
	}

	if total == 0 {
		return nil
	}
	step := done
	current := ""
	if activeIdx >= 0 {
		step = activeIdx + 1
		current = activeTitle
	} else if done < total {
		current = firstNonEmpty(firstPending, firstTitle)
	}
	if current != "" {
		current = clipWorkerSummaryRunes(strings.Join(strings.Fields(current), " "), 80)
	}
	return &TodoProgress{Done: done, Total: total, Step: step, Current: current}
}

// transcriptTodoProgress returns the latest structured todo/plan progress from
// a transcript file, reusing chat.go's reverse plan scanner with a stat-keyed
// cache so unchanged logs incur zero file reads.
func transcriptTodoProgress(path, format string) *TodoProgress {
	path = resolveTranscriptPath(strings.TrimSpace(path), format)
	if path == "" {
		return nil
	}
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() || fi.Size() <= 0 {
		return nil
	}
	size, modNano := fi.Size(), fi.ModTime().UnixNano()
	todoCache.Lock()
	if ent, ok := todoCache.m[path]; ok && ent.size == size && ent.modNano == modNano && ent.format == format {
		todoCache.Unlock()
		return cloneTodoProgress(ent.todo)
	}
	todoCache.Unlock()

	plan := findLatestPlanBefore(path, format, size)
	todo := parseTodoProgressFromPlan(plan)

	todoCache.Lock()
	if len(todoCache.m) >= 128 {
		todoCache.m = map[string]todoCacheEntry{}
	}
	todoCache.m[path] = todoCacheEntry{size: size, modNano: modNano, format: format, todo: cloneTodoProgress(todo)}
	todoCache.Unlock()
	return todo
}

// msgSync sends a transcript to one viewer as patches: the first carries the
// whole view, later ones only the messages from the first one that changed
// (a tool call gets its output, a new message lands), or a compact append_text
// delta when only the trailing assistant message grew its text suffix.
type msgSync struct {
	hasSent  bool
	base     int
	sent     []msgSnapshot
	hasPlan  bool
	sentPlan msgSnapshot
}

// msgSnapshot holds a comparable value snapshot of Message so msgSync.patch
// can diff a 60-message view in O(N) pointer/header comparisons with zero
// json.Marshal allocations per tick.
type msgSnapshot struct {
	kind, text, name, input, detail, output, phase, turnID, stepID, category, status, summary, diff string
	errFlag, truncated                                                                              bool
	startedAt, durationMs                                                                           int64
	options                                                                                         []string
	hasSubagent                                                                                     bool
	subagent                                                                                        SubagentCall
	hasDiffStat                                                                                     bool
	diffStat                                                                                        DiffStat
}

func snapshotMessage(m *Message) msgSnapshot {
	if m == nil {
		return msgSnapshot{}
	}
	s := msgSnapshot{
		kind:       m.Kind,
		text:       m.Text,
		name:       m.Name,
		input:      m.Input,
		detail:     m.Detail,
		output:     m.Output,
		phase:      m.Phase,
		turnID:     m.TurnID,
		stepID:     m.StepID,
		category:   m.Category,
		status:     m.Status,
		summary:    m.Summary,
		diff:       m.Diff,
		errFlag:    m.Error,
		truncated:  m.Truncated,
		startedAt:  m.StartedAt,
		durationMs: m.DurationMs,
	}
	if len(m.Options) > 0 {
		s.options = append([]string(nil), m.Options...)
	}
	if m.Subagent != nil {
		s.hasSubagent = true
		s.subagent = *m.Subagent
	}
	if m.DiffStat != nil {
		s.hasDiffStat = true
		s.diffStat = *m.DiffStat
	}
	return s
}

func msgSnapshotMetaEqual(s *msgSnapshot, m *Message) bool {
	if m == nil {
		return false
	}
	if s.kind != m.Kind || s.name != m.Name || s.input != m.Input || s.detail != m.Detail ||
		s.output != m.Output || s.phase != m.Phase || s.turnID != m.TurnID || s.stepID != m.StepID ||
		s.category != m.Category || s.status != m.Status || s.summary != m.Summary || s.diff != m.Diff ||
		s.errFlag != m.Error || s.truncated != m.Truncated || s.startedAt != m.StartedAt || s.durationMs != m.DurationMs {
		return false
	}
	if len(s.options) != len(m.Options) {
		return false
	}
	for i := range s.options {
		if s.options[i] != m.Options[i] {
			return false
		}
	}
	if s.hasSubagent != (m.Subagent != nil) || (s.hasSubagent && s.subagent != *m.Subagent) {
		return false
	}
	if s.hasDiffStat != (m.DiffStat != nil) || (s.hasDiffStat && s.diffStat != *m.DiffStat) {
		return false
	}
	return true
}

func msgSnapshotEqual(s *msgSnapshot, m *Message) bool {
	return m != nil && s.text == m.Text && msgSnapshotMetaEqual(s, m)
}

func isAppendOnlyAssistantText(prev *msgSnapshot, cur *Message) bool {
	if cur == nil || prev.kind != "assistant" || cur.Kind != "assistant" {
		return false
	}
	if len(cur.Text) <= len(prev.text) || !strings.HasPrefix(cur.Text, prev.text) {
		return false
	}
	return msgSnapshotMetaEqual(prev, cur)
}

type msgPatch struct {
	Base       int        `json:"base"`                  // position of the first message in the view
	From       int        `json:"from"`                  // position of msgs[0] (or pos for append-only delta)
	Msgs       []*Message `json:"msgs,omitempty"`        // full messages from From onwards
	Pos        *int       `json:"pos,omitempty"`         // absolute index of target message for append_text delta
	AppendText string     `json:"append_text,omitempty"` // text suffix appended to the message at Pos
	Earlier    int64      `json:"earlier,omitempty"`     // cursor for older messages (see earlier)
	Plan       *Message   `json:"plan,omitempty"`        // latest plan tool message even when older than the tail view
}

func (p msgPatch) MarshalJSON() ([]byte, error) {
	if p.Pos != nil && p.AppendText != "" {
		type deltaPatch struct {
			Base       int      `json:"base"`
			From       int      `json:"from"`
			Pos        *int     `json:"pos"`
			AppendText string   `json:"append_text"`
			Earlier    int64    `json:"earlier,omitempty"`
			Plan       *Message `json:"plan,omitempty"`
		}
		return json.Marshal(deltaPatch{
			Base:       p.Base,
			From:       p.From,
			Pos:        p.Pos,
			AppendText: p.AppendText,
			Earlier:    p.Earlier,
			Plan:       p.Plan,
		})
	}
	msgs := p.Msgs
	if msgs == nil {
		msgs = []*Message{}
	}
	type fullPatch struct {
		Base    int        `json:"base"`
		From    int        `json:"from"`
		Msgs    []*Message `json:"msgs"`
		Earlier int64      `json:"earlier,omitempty"`
		Plan    *Message   `json:"plan,omitempty"`
	}
	return json.Marshal(fullPatch{
		Base:    p.Base,
		From:    p.From,
		Msgs:    msgs,
		Earlier: p.Earlier,
		Plan:    p.Plan,
	})
}

// patch: what changed since the last call, or nil.
func (m *msgSync) patch(t *transcript) *msgPatch {
	view := t.view()
	base := t.dropped + len(t.msgs) - len(view)
	initial := !m.hasSent
	planChanged := m.hasPlan != (t.lastPlan != nil) || (m.hasPlan && !msgSnapshotEqual(&m.sentPlan, t.lastPlan))

	from := base + len(view)
	if initial {
		from = base
	} else {
		for i, msg := range view {
			oldIdx := (base + i) - m.base
			if oldIdx < 0 || oldIdx >= len(m.sent) || !msgSnapshotEqual(&m.sent[oldIdx], msg) {
				from = base + i
				break
			}
		}
		if from == base+len(view) && base == m.base && len(m.sent) == len(view) && !planChanged {
			return nil
		}
		// Fast path: only the trailing assistant message appended text.
		if !planChanged && base == m.base && len(m.sent) == len(view) && len(view) > 0 && from == base+len(view)-1 {
			last := len(view) - 1
			if isAppendOnlyAssistantText(&m.sent[last], view[last]) {
				delta := view[last].Text[len(m.sent[last].text):]
				m.sent[last].text = view[last].Text
				pos := from
				return &msgPatch{
					Base:       base,
					From:       from,
					Pos:        &pos,
					AppendText: delta,
					Earlier:    t.earlierCursor(),
				}
			}
		}
	}

	nextSent := make([]msgSnapshot, len(view))
	for i, msg := range view {
		if !initial && base+i < from {
			oldIdx := (base + i) - m.base
			if oldIdx >= 0 && oldIdx < len(m.sent) {
				nextSent[i] = m.sent[oldIdx]
				continue
			}
		}
		nextSent[i] = snapshotMessage(msg)
	}
	m.hasSent = true
	m.base = base
	m.sent = nextSent
	m.hasPlan = t.lastPlan != nil
	if m.hasPlan {
		m.sentPlan = snapshotMessage(t.lastPlan)
	} else {
		m.sentPlan = msgSnapshot{}
	}

	p := &msgPatch{Base: base, From: from, Msgs: append([]*Message{}, view[from-base:]...), Earlier: t.earlierCursor()}
	if t.lastPlan != nil && (initial || planChanged || from == base) {
		p.Plan = t.lastPlan
	}
	return p
}

func (t *transcript) curTurnID() string {
	if t.turnID == "" {
		return "turn-0"
	}
	return t.turnID
}

func (t *transcript) add(m *Message) {
	m.at = t.lineAt
	if m.Kind == "user" {
		t.turnID = fmt.Sprintf("turn-%d", t.lineAt)
		t.userCount++
	}
	if m.TurnID == "" {
		m.TurnID = t.curTurnID()
	}
	if m.StepID == "" && (m.Kind == "tool" || m.Kind == "thought") {
		m.StepID = fmt.Sprintf("%s:%d:%d", m.Kind, t.lineAt, len(t.msgs)+t.dropped)
	}
	if m.Kind == "tool" && m.Summary == "" && m.Input != "" {
		m.Summary = m.Input
	}
	if isPlanMessage(m) {
		t.lastPlan = m
	}
	t.msgs = append(t.msgs, m)
}

// markTurnAssistantsInterim marks any earlier non-error assistant prose in the
// current turn as Phase="interim" once a tool call follows it, so short mid-turn
// commentary collapses onto the vertical execution rail while the final reply
// stays at L1.
func (t *transcript) markTurnAssistantsInterim() {
	tid := t.curTurnID()
	for i := len(t.msgs) - 1; i >= 0; i-- {
		m := t.msgs[i]
		if m.TurnID != tid {
			break
		}
		if m.Kind == "user" || m.Kind == "compaction" {
			break
		}
		if m.Kind == "assistant" && m.Phase == "" && !strings.HasPrefix(strings.TrimSpace(m.Text), "⚠") {
			m.Phase = "interim"
		}
	}
}

// finishRunningThoughts settles any in-flight thought steps in the current turn
// once a tool call, assistant message, or next user turn arrives.
func (t *transcript) finishRunningThoughts(tsMs int64) {
	tid := t.curTurnID()
	for i := len(t.msgs) - 1; i >= 0; i-- {
		m := t.msgs[i]
		if m.TurnID != tid || m.Kind == "user" {
			break
		}
		if m.Kind == "thought" && m.Status == "running" {
			m.Status = "done"
			if tsMs > 0 && m.StartedAt > 0 && tsMs >= m.StartedAt && m.DurationMs == 0 {
				if d := tsMs - m.StartedAt; d < 10*60*1000 {
					m.DurationMs = d
				}
			}
		}
	}
}

func parseTimestampMs(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if ts, ok := parseRFC3339Any(raw); ok {
		return ts.UnixMilli()
	}
	return 0
}

func thoughtSummary(text string) string {
	line := firstMeaningfulLine(text)
	if line == "" {
		return ""
	}
	line = strings.ReplaceAll(line, "**", "")
	line = strings.ReplaceAll(line, "__", "")
	line = strings.ReplaceAll(line, "`", "")
	line = strings.TrimSpace(line)
	runes := []rune(line)
	if len(runes) > 84 {
		return strings.TrimSpace(string(runes[:84])) + "…"
	}
	return line
}

func toolCategory(name string, sub *SubagentCall) string {
	if sub != nil {
		return "subagent"
	}
	low := strings.ToLower(strings.TrimSpace(name))
	switch low {
	case "invoke_subagent", "agent", "task", "spawn_agent", "swarm", "define_subagent", "manage_subagents":
		return "subagent"
	case "read_file", "read", "fs.read", "view_file", "view_file_outline", "view_code_item", "list_dir", "cat":
		return "read"
	case "grep_search", "grep", "glob", "find_by_name", "workspace.search", "search", "ripgrep", "rg":
		return "search"
	case "edit_file", "edit", "multiedit", "multi_edit", "write_file", "write", "write_to_file",
		"replace_file_content", "multi_replace_file_content", "fs.patch", "fs.write", "apply_patch", "notebookedit":
		return "edit"
	case "run_command", "bash", "local_shell_call", "exec_command", "shell", "terminal.exec", "execute",
		"command_status", "send_command_input":
		return "command"
	case "search_web", "websearch", "webfetch", "read_url_content", "fetch":
		return "web"
	case "update_steps", "todowrite", "todo_write", "update_plan":
		return ""
	}
	if strings.Contains(low, "read") || strings.Contains(low, "view_file") {
		return "read"
	}
	if strings.Contains(low, "grep") || strings.Contains(low, "search") || strings.Contains(low, "find") || strings.Contains(low, "glob") {
		return "search"
	}
	if strings.Contains(low, "edit") || strings.Contains(low, "patch") || strings.Contains(low, "write") || strings.Contains(low, "replace") {
		return "edit"
	}
	if strings.Contains(low, "bash") || strings.Contains(low, "shell") || strings.Contains(low, "exec") || strings.Contains(low, "command") || strings.Contains(low, "terminal") {
		return "command"
	}
	return ""
}

func acpKindCategory(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "read":
		return "read"
	case "search":
		return "search"
	case "edit", "delete", "move", "write":
		return "edit"
	case "execute", "command", "shell":
		return "command"
	case "fetch", "web":
		return "web"
	}
	return ""
}

func diffStatFromUnified(diff string) *DiffStat {
	if strings.TrimSpace(diff) == "" {
		return nil
	}
	var add, del int
	for _, l := range strings.Split(strings.ReplaceAll(diff, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---") || strings.HasPrefix(l, "@@") {
			continue
		}
		if strings.HasPrefix(l, "+") {
			add++
		} else if strings.HasPrefix(l, "-") {
			del++
		}
	}
	if add == 0 && del == 0 {
		return nil
	}
	return &DiffStat{Added: add, Removed: del}
}

func buildUnifiedDiff(oldText, newText string, limit int) (string, *DiffStat) {
	oldNorm := strings.ReplaceAll(oldText, "\r\n", "\n")
	newNorm := strings.ReplaceAll(newText, "\r\n", "\n")
	if oldNorm == newNorm {
		return "", nil
	}
	var oldLines, newLines []string
	if oldNorm != "" {
		oldLines = strings.Split(oldNorm, "\n")
	}
	if newNorm != "" {
		newLines = strings.Split(newNorm, "\n")
	}
	pref := 0
	for pref < len(oldLines) && pref < len(newLines) && oldLines[pref] == newLines[pref] {
		pref++
	}
	suff := 0
	for suff < len(oldLines)-pref && suff < len(newLines)-pref &&
		oldLines[len(oldLines)-1-suff] == newLines[len(newLines)-1-suff] {
		suff++
	}
	delSlice := oldLines[pref : len(oldLines)-suff]
	addSlice := newLines[pref : len(newLines)-suff]
	if len(delSlice) == 0 && len(addSlice) == 0 {
		return "", nil
	}
	ctxBefore := min(2, pref)
	ctxAfter := min(2, suff)
	oldStart := pref - ctxBefore + 1
	newStart := pref - ctxBefore + 1
	oldCount := ctxBefore + len(delSlice) + ctxAfter
	newCount := ctxBefore + len(addSlice) + ctxAfter
	var b strings.Builder
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@", oldStart, oldCount, newStart, newCount)
	for i := pref - ctxBefore; i < pref; i++ {
		b.WriteString("\n ")
		b.WriteString(oldLines[i])
	}
	for _, l := range delSlice {
		b.WriteString("\n-")
		b.WriteString(l)
	}
	for _, l := range addSlice {
		b.WriteString("\n+")
		b.WriteString(l)
	}
	for i := len(oldLines) - suff; i < len(oldLines)-suff+ctxAfter; i++ {
		b.WriteString("\n ")
		b.WriteString(oldLines[i])
	}
	if limit <= 0 {
		limit = maxDiff
	}
	return clip(b.String(), limit), &DiffStat{Added: len(addSlice), Removed: len(delSlice)}
}

func parseApplyPatchDiff(patch string, limit int) (target, diff string, stat *DiffStat) {
	norm := strings.ReplaceAll(patch, "\r\n", "\n")
	var files []string
	var lines []string
	var add, del int
	for _, l := range strings.Split(norm, "\n") {
		switch {
		case strings.HasPrefix(l, "*** Update File: "):
			f := strings.TrimSpace(strings.TrimPrefix(l, "*** Update File: "))
			if f != "" {
				files = append(files, f)
				lines = append(lines, "@@ "+f+" @@")
			}
		case strings.HasPrefix(l, "*** Add File: "):
			f := strings.TrimSpace(strings.TrimPrefix(l, "*** Add File: "))
			if f != "" {
				files = append(files, f)
				lines = append(lines, "@@ +"+f+" @@")
			}
		case strings.HasPrefix(l, "*** Delete File: "):
			f := strings.TrimSpace(strings.TrimPrefix(l, "*** Delete File: "))
			if f != "" {
				files = append(files, f)
				lines = append(lines, "@@ -"+f+" @@")
			}
		case strings.HasPrefix(l, "@@"):
			lines = append(lines, l)
		case strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++"):
			add++
			lines = append(lines, l)
		case strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---"):
			del++
			lines = append(lines, l)
		case strings.HasPrefix(l, " "):
			lines = append(lines, l)
		}
	}
	if len(files) > 0 {
		target = strings.Join(files, ", ")
	}
	if add > 0 || del > 0 {
		stat = &DiffStat{Added: add, Removed: del}
	}
	if len(lines) > 0 {
		if limit <= 0 {
			limit = maxDiff
		}
		diff = clip(strings.Join(lines, "\n"), limit)
	}
	return target, diff, stat
}

func extractToolDiff(name string, m map[string]any, plain string) (target, diff string, stat *DiffStat) {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "apply_patch" {
		rawPatch := plain
		if rawPatch == "" && m != nil {
			rawPatch = argString(m, "patch", "input", "content", "diff")
		}
		if rawPatch != "" {
			return parseApplyPatchDiff(rawPatch, maxDiff)
		}
		return "", "", nil
	}
	if m == nil {
		return "", "", nil
	}
	switch low {
	case "edit_file", "edit", "replace_file_content", "fs.patch":
		oldStr := argString(m, "Target", "old_string", "oldString", "TargetContent", "oldText", "old_text")
		newStr := argString(m, "Replacement", "new_string", "newString", "ReplacementContent", "newText", "new_text")
		if oldStr != "" || newStr != "" {
			d, st := buildUnifiedDiff(oldStr, newStr, maxDiff)
			return "", d, st
		}
	case "write_file", "write", "write_to_file", "fs.write":
		content := argString(m, "Content", "content", "CodeContent")
		if content != "" {
			lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
			d, st := buildUnifiedDiff("", content, maxDiff)
			if st == nil && len(lines) > 0 {
				st = &DiffStat{Added: len(lines)}
			}
			return "", d, st
		}
	}
	return "", "", nil
}

// earlierCursor: where the messages before the view end, or 0 when the view
// starts at the top of the log.
func (t *transcript) earlierCursor() int64 {
	view := t.view()
	if len(view) == 0 || (t.began == 0 && len(view) == len(t.msgs) && t.dropped == 0) {
		return 0
	}
	return view[0].at
}

// earlierMessages reads the messages whose lines start before `before`: the
// last `want` of them, and the cursor for the ones before those (0: none).
// It reads a little past `before` too, so a tool call there gets its output.
func earlierMessages(path, format string, before int64, want int) ([]*Message, int64) {
	path = resolveTranscriptPath(path, format)
	fi, err := os.Stat(path)
	if err != nil || before <= 0 {
		return nil, 0
	}
	end := min(fi.Size(), before+1<<20)
	for win := int64(512 << 10); ; win *= 4 {
		t := newTranscript(path, format)
		if start := before - win; start > 0 {
			t.offset, t.partial = start, true
		}
		t.limit = end
		t.update()
		var keep []*Message
		for _, m := range t.msgs {
			if m.at < before {
				keep = append(keep, m)
			}
		}
		// Read from the top of the log: nothing is older than what we have.
		top := t.began == 0
		if len(keep) > want {
			keep = keep[len(keep)-want:]
			return keep, keep[0].at
		}
		if top {
			if t.dropped > 0 && len(keep) > 0 {
				return keep, keep[0].at
			}
			return keep, 0
		}
	}
}

// line parses one complete log line.
func (t *transcript) line(line []byte) bool {
	switch t.format {
	case "codex":
		return t.codexLine(line)
	case "agy":
		return t.agyLine(line)
	case "doubao", "cursor", "pi", "omp", "acp":
		return t.acpLine(line)
	}
	return t.claudeLine(line)
}

func (t *transcript) hasUserInLast(n int) bool {
	start := len(t.msgs) - n
	if start < 0 {
		start = 0
	}
	for i := start; i < len(t.msgs); i++ {
		if t.msgs[i] != nil && t.msgs[i].Kind == "user" {
			return true
		}
	}
	return false
}

func (t *transcript) tailStart() int {
	n := len(t.msgs)
	if n <= maxMessages {
		return 0
	}
	start := n - maxMessages
	if t.hasUserInLast(maxMessages) {
		return start
	}
	floor := n - maxTailTurnMessages
	if floor < 0 {
		floor = 0
	}
	for i := start - 1; i >= floor; i-- {
		if t.msgs[i] != nil && t.msgs[i].Kind == "user" {
			return i
		}
	}
	return start
}

func (t *transcript) viewHasUser() bool {
	for _, m := range t.view() {
		if m != nil && m.Kind == "user" {
			return true
		}
	}
	return false
}

func (t *transcript) view() []*Message {
	if start := t.tailStart(); start > 0 {
		return t.msgs[start:]
	}
	return t.msgs
}

// noise filters harness-injected text that isn't part of the human conversation.
func noise(s string) bool {
	s = strings.TrimSpace(s)
	return s == "" || strings.HasPrefix(s, "<") || strings.HasPrefix(s, "# AGENTS.md") ||
		strings.HasPrefix(s, "Caveat: ")
}

// pastedContentRe matches the <pasted_content> envelope Claude Code writes
// around text delivered through bracketed paste into its PTY — the mechanism
// Collie's herdr uses for worker task briefs and later `collie send`
// follow-ups. The closing tag repeats the id attribute in real transcripts
// (e.g. </pasted_content id="25c2">), so the tag tail is matched loosely.
var pastedContentRe = regexp.MustCompile(`(?s)<pasted_content\b[^>]*>(.*?)</pasted_content\b[^>]*>`)

// unwrapPastedContent strips Claude Code's <pasted_content> wrapper and
// returns the pasted body. Every envelope in s is unwrapped (multiple pastes
// concatenate), while text outside the envelopes is preserved; strings without
// the marker are returned unchanged. Other harness XML such as
// <system-reminder> or <command-name> is never touched, so noise() still
// filters those. An unclosed/malformed envelope is left intact (the safe
// pre-fix behavior: noise() drops it).
func unwrapPastedContent(s string) string {
	if !strings.Contains(s, "<pasted_content") {
		return s
	}
	return strings.TrimSpace(pastedContentRe.ReplaceAllString(s, "$1"))
}

var (
	subagentIDRe = regexp.MustCompile(`"(?:conversationId|agentId|conversation_id|agent_id)"\s*:\s*"([^"]+)"`)
	uuidPrefixRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// unwrapArgValue decodes Antigravity's JSON-encoded string parameter values
// (e.g. "\"ls -la\"" → "ls -la", "[{...}]" → []any{...}).
func unwrapArgValue(v any) any {
	s, ok := v.(string)
	if !ok || len(s) < 2 {
		return v
	}
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 {
		return v
	}
	if trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		var inner string
		if json.Unmarshal([]byte(trimmed), &inner) == nil {
			return inner
		}
	}
	if (trimmed[0] == '[' && trimmed[len(trimmed)-1] == ']') || (trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}') {
		var inner any
		if json.Unmarshal([]byte(trimmed), &inner) == nil {
			return inner
		}
	}
	return v
}

func parseToolArgs(raw json.RawMessage) (map[string]any, string) {
	if len(raw) == 0 {
		return nil, ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if json.Unmarshal([]byte(s), &m) != nil {
				return nil, strings.TrimSpace(s)
			}
		} else {
			return nil, ""
		}
	}
	if m == nil {
		return nil, ""
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = unwrapArgValue(v)
	}
	return out, ""
}

func lookupArg(m map[string]any, keys ...string) (any, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v, true
		}
	}
	for _, k := range keys {
		for mk, mv := range m {
			if strings.EqualFold(mk, k) {
				return mv, true
			}
		}
	}
	return nil, false
}

func scalarString(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case []any:
		parts := make([]string, 0, len(x))
		for _, p := range x {
			if s := scalarString(p); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

func argString(m map[string]any, keys ...string) string {
	v, ok := lookupArg(m, keys...)
	if !ok {
		return ""
	}
	return scalarString(v)
}

func shortRef(s string) string {
	s = strings.TrimSpace(s)
	if uuidPrefixRe.MatchString(s) {
		return s[:8]
	}
	return s
}

func firstMeaningfulLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		l = strings.TrimLeft(l, "#>-*• ")
		l = strings.TrimSpace(l)
		if l != "" {
			return oneLine(l)
		}
	}
	return ""
}

func hasExecDirectivePrefix(s string) bool {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	return strings.HasPrefix(low, "// @exec") ||
		strings.HasPrefix(low, "//@exec") ||
		strings.HasPrefix(low, "/* @exec") ||
		strings.HasPrefix(low, "/*@exec") ||
		strings.HasPrefix(low, "# @exec") ||
		strings.HasPrefix(low, "#@exec")
}

// firstCodeIntentLine skips leading execution control directives (e.g.
// `// @exec: {"yield_time_ms": ...}`, `/* @exec ... */`, `# @exec: ...`) and
// comment headers to extract the first concrete intent line from a code snippet.
func firstCodeIntentLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	inBlock := false
	for _, raw := range strings.Split(s, "\n") {
		l := strings.TrimSpace(raw)
		if l == "" {
			continue
		}
		if inBlock {
			if idx := strings.Index(l, "*/"); idx >= 0 {
				inBlock = false
				l = strings.TrimSpace(l[idx+2:])
				if l == "" {
					continue
				}
			} else {
				continue
			}
		}
		if strings.HasPrefix(l, "/*") {
			if idx := strings.Index(l, "*/"); idx >= 0 {
				l = strings.TrimSpace(l[idx+2:])
				if l == "" {
					continue
				}
			} else {
				inBlock = true
				continue
			}
		}
		low := strings.ToLower(l)
		if strings.HasPrefix(low, "//") || strings.HasPrefix(low, "# @") || strings.HasPrefix(low, "#@") {
			continue
		}
		return oneLine(l)
	}
	return ""
}

func stripCodeKeyPrefix(s string) (body string, hadPrefix bool) {
	trimmed := strings.TrimSpace(s)
	low := strings.ToLower(trimmed)
	for _, p := range []string{"code:", "script:"} {
		if strings.HasPrefix(low, p) {
			return strings.TrimSpace(trimmed[len(p):]), true
		}
	}
	return trimmed, false
}

// isCodeModeBoilerplate detects Code Mode tool inputs wrapped in execution
// directives (`// @exec: ...`) or JS/TS orchestration scaffolding (`code: const ...`).
func isCodeModeBoilerplate(inp string) bool {
	trimmed := strings.TrimSpace(inp)
	if trimmed == "" {
		return false
	}
	if hasExecDirectivePrefix(trimmed) {
		return true
	}
	body, hadCodePrefix := stripCodeKeyPrefix(trimmed)
	if body == "" {
		return hadCodePrefix
	}
	if hasExecDirectivePrefix(body) {
		return true
	}
	low := strings.ToLower(body)
	for _, p := range []string{"const ", "let ", "var ", "async ", "await ", "import ", "function "} {
		if strings.HasPrefix(low, p) {
			return true
		}
	}
	if hadCodePrefix && (strings.HasPrefix(low, "//") || strings.HasPrefix(low, "/*")) {
		return true
	}
	return false
}

// semanticACPTitleTarget extracts a clean target phrase from a descriptive ACP
// tool title (e.g. "Read: SKILL.md (+2)" -> "SKILL.md (+2)"), returning "" for
// generic/placeholder titles that add no target detail beyond the step verb.
func semanticACPTitleTarget(title, category string) string {
	t := strings.TrimSpace(title)
	if t == "" || t == doubaoPlaceholderTool {
		return ""
	}
	low := strings.ToLower(t)
	switch low {
	case "tool", "code", "exec", "execute", "command", "bash", "shell",
		"read", "read_file", "edit", "edit_file", "write", "write_file",
		"search", "grep", "glob", "fetch", "web":
		return ""
	}
	// Strip redundant verb prefix already conveyed by the timeline step category.
	if idx := strings.Index(t, ":"); idx > 0 && idx < 16 {
		prefix := strings.ToLower(strings.TrimSpace(t[:idx]))
		rest := strings.TrimSpace(t[idx+1:])
		if rest != "" {
			strip := false
			switch category {
			case "read":
				strip = prefix == "read" || prefix == "view" || prefix == "cat"
			case "search":
				strip = prefix == "search" || prefix == "grep" || prefix == "glob" || prefix == "find"
			case "edit":
				strip = prefix == "edit" || prefix == "write" || prefix == "patch" || prefix == "delete" || prefix == "move"
			case "command":
				strip = prefix == "bash" || prefix == "shell" || prefix == "run" || prefix == "exec" || prefix == "execute" || prefix == "command"
			case "web":
				strip = prefix == "web" || prefix == "fetch" || prefix == "websearch" || prefix == "webfetch"
			}
			if strip {
				return rest
			}
		}
	}
	return t
}

func acpToolSummary(title, category, input string, locs []string) (summary, detail string) {
	var paths []string
	for _, p := range locs {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	inp := strings.TrimSpace(input)
	if inp == "" {
		if len(paths) > 0 {
			return clip(strings.Join(paths, ", "), maxInput), ""
		}
		if sem := semanticACPTitleTarget(title, category); sem != "" {
			return clip(sem, maxInput), ""
		}
		return "", ""
	}
	if isCodeModeBoilerplate(inp) {
		body, _ := stripCodeKeyPrefix(inp)
		intent := firstCodeIntentLine(body)
		if sem := semanticACPTitleTarget(title, category); sem != "" {
			if intent != "" && intent != sem {
				detail = clip(body, maxDetail)
			}
			return clip(sem, maxInput), detail
		}
		if len(paths) > 0 {
			if intent != "" {
				detail = clip(body, maxDetail)
			}
			return clip(strings.Join(paths, ", "), maxInput), detail
		}
		if intent != "" {
			if intent != body {
				detail = clip(body, maxDetail)
			}
			return clip(intent, maxInput), detail
		}
		return "", ""
	}
	if isPlanToolName(title) && (strings.HasPrefix(inp, "{") || strings.HasPrefix(inp, "[")) {
		var parsed any
		if json.Unmarshal([]byte(inp), &parsed) == nil {
			var obj map[string]any
			switch v := parsed.(type) {
			case map[string]any:
				obj = v
			case []any:
				obj = map[string]any{"steps": v}
			}
			if obj != nil {
				if sum, det := formatStepsSummary(obj); sum != "" {
					return sum, det
				}
			}
		}
	}
	return clip(inp, maxInput), ""
}

func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

func isLongParamKey(k string) bool {
	switch strings.ToLower(k) {
	case "prompt", "message", "brief", "systemprompt", "system_prompt", "description", "content", "replacement", "target", "script", "text", "body":
		return true
	}
	return false
}

// formatToolDetail renders structured tool parameters as clean readable lines
// (scalar metadata first, multi-line prose fields last) instead of raw escaped JSON.
func formatToolDetail(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if strings.EqualFold(k, "toolSummary") {
			continue
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		li, lj := isLongParamKey(keys[i]), isLongParamKey(keys[j])
		if li != lj {
			return !li
		}
		return strings.ToLower(keys[i]) < strings.ToLower(keys[j])
	})
	var b strings.Builder
	for _, k := range keys {
		v := m[k]
		if v == nil {
			continue
		}
		var val string
		var multiline bool
		switch x := v.(type) {
		case string:
			val = strings.TrimSpace(x)
			multiline = strings.Contains(val, "\n") || len(val) > 100
		case float64, bool:
			val = scalarString(x)
		default:
			if jb, err := json.MarshalIndent(x, "", "  "); err == nil {
				val = string(jb)
				multiline = strings.Contains(val, "\n")
			}
		}
		if val == "" {
			continue
		}
		if b.Len() > 0 {
			if multiline {
				b.WriteString("\n\n")
			} else {
				b.WriteString("\n")
			}
		}
		if multiline {
			b.WriteString(k)
			b.WriteString(":\n")
			b.WriteString(val)
		} else {
			b.WriteString(k)
			b.WriteString(": ")
			b.WriteString(val)
		}
		if b.Len() >= maxDetail {
			break
		}
	}
	return clip(b.String(), maxDetail)
}

func subagentOf(name string, m map[string]any) (*SubagentCall, string) {
	lower := strings.ToLower(strings.TrimSpace(name))
	var typ, role, prompt, model string
	switch lower {
	case "invoke_subagent":
		typ = argString(m, "TypeName", "type_name", "subagent_type", "type")
		role = argString(m, "Role", "role", "description", "name")
		prompt = argString(m, "Prompt", "prompt", "message", "brief")
		model = argString(m, "Model", "model")
	case "agent", "task":
		typ = argString(m, "subagent_type", "TypeName", "type")
		role = argString(m, "description", "name", "Role", "role")
		prompt = argString(m, "prompt", "Prompt", "message")
		model = argString(m, "model", "Model")
	case "spawn_agent":
		typ = argString(m, "agent_type", "subagent_type", "type")
		role = argString(m, "nickname", "role", "name", "description")
		prompt = argString(m, "message", "prompt", "Prompt")
		model = argString(m, "model")
	case "swarm":
		if !strings.EqualFold(argString(m, "action"), "add") {
			return nil, ""
		}
		typ = "swarm"
		role = argString(m, "name")
		prompt = argString(m, "brief", "prompt")
		model = argString(m, "model")
	default:
		return nil, ""
	}
	if strings.EqualFold(model, "inherit") {
		model = ""
	}
	if typ == "" && role == "" && prompt == "" {
		return nil, ""
	}
	sub := &SubagentCall{
		Type:   clip(typ, 64),
		Role:   clip(role, 120),
		Prompt: clip(prompt, maxDetail),
		Model:  clip(model, 64),
	}
	summary := firstMeaningfulLine(prompt)
	if summary == "" {
		summary = joinNonEmpty(" · ", role, typ)
	}
	return sub, clip(summary, 180)
}

func formatStepsSummary(m map[string]any) (string, string) {
	rawSteps, ok := lookupArg(m, "steps", "todos", "plan")
	if !ok {
		return "", ""
	}
	arr, ok := rawSteps.([]any)
	if !ok || len(arr) == 0 {
		return "", ""
	}
	done := 0
	active := ""
	var lines []string
	for _, item := range arr {
		step, ok := item.(map[string]any)
		if !ok {
			continue
		}
		title := argString(step, "title", "content", "step", "activeForm")
		st := strings.ToLower(argString(step, "status"))
		mark := "[ ]"
		switch st {
		case "done", "completed":
			done++
			mark = "[x]"
		case "in_progress", "running", "active":
			mark = "[>]"
			if active == "" {
				active = argString(step, "activeForm", "title", "content", "step")
			}
		case "skipped", "cancelled", "canceled":
			mark = "[-]"
		case "failed", "error":
			mark = "[!]"
		}
		if title != "" {
			lines = append(lines, mark+" "+title)
		}
	}
	if len(lines) == 0 {
		return "", ""
	}
	head := fmt.Sprintf("%d/%d", done, len(lines))
	if active != "" {
		head += " · " + active
	} else if done == len(lines) {
		head += " · 全部完成"
	}
	return clip(head, maxInput), clip(strings.Join(lines, "\n"), maxDetail)
}

func buildToolMessage(name string, raw json.RawMessage) *Message {
	msg := &Message{Kind: "tool", Name: name}
	m, plain := parseToolArgs(raw)
	if tTarget, tDiff, tStat := extractToolDiff(name, m, plain); tDiff != "" || tStat != nil || tTarget != "" {
		msg.Diff = tDiff
		msg.DiffStat = tStat
		if tTarget != "" && m == nil {
			msg.Input = clip(tTarget, maxInput)
			msg.Summary = msg.Input
			msg.Category = toolCategory(name, nil)
			return msg
		}
	}
	if m == nil {
		cleanPlain := plain
		if hasExecDirectivePrefix(plain) {
			cleanPlain = firstCodeIntentLine(plain)
			if cleanPlain != plain && plain != "" {
				msg.Detail = clip(plain, maxDetail)
			}
		}
		msg.Input = clip(cleanPlain, maxInput)
		msg.Summary = msg.Input
		msg.Category = toolCategory(name, nil)
		return msg
	}
	if sub, summary := subagentOf(name, m); sub != nil {
		msg.Input = summary
		msg.Summary = summary
		msg.Subagent = sub
		msg.Category = "subagent"
		return msg
	}
	msg.Category = toolCategory(name, nil)

	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "generate_image":
		imgName := argString(m, "ImageName", "image_name", "name")
		ratio := argString(m, "AspectRatio", "aspect_ratio")
		prompt := firstMeaningfulLine(argString(m, "Prompt", "prompt"))
		head := imgName
		if ratio != "" {
			if head != "" {
				head += " (" + ratio + ")"
			} else {
				head = ratio
			}
		}
		msg.Input = clip(joinNonEmpty(" · ", head, prompt), maxInput)
		msg.Detail = formatToolDetail(m)
		return msg
	case "send_message":
		rcpt := shortRef(argString(m, "Recipient", "recipient", "to", "target"))
		body := firstMeaningfulLine(argString(m, "Message", "message", "content", "text"))
		if rcpt != "" {
			rcpt = "→ " + rcpt
		}
		msg.Input = clip(joinNonEmpty(" · ", rcpt, body), maxInput)
		msg.Detail = formatToolDetail(m)
		return msg
	case "define_subagent":
		n := argString(m, "Name", "name")
		desc := firstMeaningfulLine(argString(m, "Description", "description"))
		msg.Input = clip(joinNonEmpty(" · ", n, desc), maxInput)
		msg.Detail = formatToolDetail(m)
		return msg
	case "manage_subagents":
		act := argString(m, "Action", "action")
		var ids []string
		if rawIDs, ok := lookupArg(m, "ConversationIds", "conversation_ids", "ids"); ok {
			if arr, ok := rawIDs.([]any); ok {
				for _, x := range arr {
					if s := shortRef(scalarString(x)); s != "" {
						ids = append(ids, s)
					}
				}
			}
		}
		msg.Input = clip(joinNonEmpty(" · ", act, strings.Join(ids, ", ")), maxInput)
		if len(m) > 1 {
			msg.Detail = formatToolDetail(m)
		}
		return msg
	case "manage_task":
		act := argString(m, "Action", "action")
		tid := shortRef(argString(m, "TaskId", "task_id"))
		inp := firstMeaningfulLine(argString(m, "Input", "input"))
		msg.Input = clip(joinNonEmpty(" · ", act, tid, inp), maxInput)
		if inp != "" || len(m) > 2 {
			msg.Detail = formatToolDetail(m)
		}
		return msg
	case "schedule":
		cron := argString(m, "CronExpression", "cron_expression")
		dur := argString(m, "DurationSeconds", "duration_seconds")
		prompt := firstMeaningfulLine(argString(m, "Prompt", "prompt"))
		when := cron
		if when == "" && dur != "" {
			when = "in " + dur + "s"
		}
		msg.Input = clip(joinNonEmpty(" · ", when, prompt), maxInput)
		msg.Detail = formatToolDetail(m)
		return msg
	case "update_steps", "todowrite", "todo_write", "update_plan":
		if sum, det := formatStepsSummary(m); sum != "" {
			msg.Input = sum
			msg.Detail = det
			return msg
		}
	case "ask_question":
		if rawQs, ok := lookupArg(m, "questions"); ok {
			if arr, ok := rawQs.([]any); ok && len(arr) > 0 {
				if q0, ok := arr[0].(map[string]any); ok {
					if q := firstMeaningfulLine(argString(q0, "question")); q != "" {
						msg.Input = clip(q, maxInput)
						msg.Detail = formatToolDetail(m)
						return msg
					}
				}
			}
		}
	case "search_web":
		q := argString(m, "query", "Query")
		dom := argString(m, "domain", "Domain")
		if dom != "" && q != "" {
			q += " (" + dom + ")"
		}
		if q != "" {
			msg.Input = clip(q, maxInput)
			return msg
		}
	case "swarm":
		act := argString(m, "action")
		nm := argString(m, "name", "title")
		mod := argString(m, "model")
		msg.Input = clip(joinNonEmpty(" · ", act, nm, mod), maxInput)
		if len(m) > 2 || argString(m, "brief") != "" {
			msg.Detail = formatToolDetail(m)
		}
		return msg
	}

	// Tier 1: concrete command / path / search target / URL.
	for _, k := range []string{"command", "cmd", "CommandLine", "file_path", "path", "Path", "AbsolutePath", "TargetFile", "pattern", "Query", "query", "url", "Url"} {
		v, ok := m[k]
		if !ok {
			continue
		}
		var s string
		switch x := v.(type) {
		case string:
			s = strings.TrimSpace(x)
		case []any:
			parts := make([]string, 0, len(x))
			for _, p := range x {
				if ps, ok := p.(string); ok {
					parts = append(parts, ps)
				}
			}
			s = strings.Join(parts, " ")
		}
		if s == "" {
			continue
		}
		msg.Input = clip(s, maxInput)
		if (k == "command" || k == "cmd" || k == "CommandLine") && (len(s) > maxInput || strings.Contains(s, "\n")) {
			msg.Detail = clip(s, maxDetail)
		}
		return msg
	}

	// Tier 2: human-readable descriptive parameter (case-insensitive).
	for _, k := range []string{"toolSummary", "description", "title", "summary", "message", "prompt", "brief", "text", "task", "question", "action", "name"} {
		if v := argString(m, k); v != "" {
			msg.Input = clip(firstMeaningfulLine(v), maxInput)
			if len(m) > 1 || strings.Contains(v, "\n") || len(v) > maxInput {
				msg.Detail = formatToolDetail(m)
			}
			return msg
		}
	}

	// Fallback: synthesize a compact key: value preview instead of dumping raw JSON.
	keys := make([]string, 0, len(m))
	for k := range m {
		if strings.EqualFold(k, "toolSummary") {
			continue
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		li, lj := isLongParamKey(keys[i]), isLongParamKey(keys[j])
		if li != lj {
			return !li
		}
		return strings.ToLower(keys[i]) < strings.ToLower(keys[j])
	})
	var parts []string
	for _, k := range keys {
		rawVal := scalarString(m[k])
		isCodeKey := strings.EqualFold(k, "code") || strings.EqualFold(k, "script")
		var val string
		if isCodeKey || hasExecDirectivePrefix(rawVal) {
			val = firstCodeIntentLine(rawVal)
		} else {
			val = shortRef(firstMeaningfulLine(rawVal))
		}
		if val == "" {
			continue
		}
		if len(keys) == 1 && isCodeKey {
			parts = append(parts, clip(val, 80))
		} else {
			parts = append(parts, k+": "+clip(val, 60))
		}
		if len(parts) >= 3 {
			break
		}
	}
	if len(parts) > 0 {
		msg.Input = clip(strings.Join(parts, " · "), maxInput)
		msg.Detail = formatToolDetail(m)
		return msg
	}
	msg.Detail = formatToolDetail(m)
	return msg
}

func attachToolOutput(m *Message, output string, isErr bool) {
	if m == nil {
		return
	}
	m.Output = clip(output, maxOutput)
	m.Error = isErr
	if isErr {
		m.Status = "error"
	} else {
		m.Status = "done"
	}
	if m.Subagent != nil && m.Subagent.ID == "" {
		if match := subagentIDRe.FindStringSubmatch(output); match != nil {
			m.Subagent.ID = match[1]
		}
	}
}

func toolSummary(name string, raw json.RawMessage) string {
	return buildToolMessage(name, raw).Input
}

// textOf flattens string-or-blocks content into plain text.
func textOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(raw, &blocks)
	var b strings.Builder
	for _, bl := range blocks {
		if bl.Text != "" {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(bl.Text)
		} else if bl.Type == "image" {
			b.WriteString("[image]")
		}
	}
	return b.String()
}

// isClaudeCompactContinuation reports whether text is the auto-compact
// continuation summary Claude Code injects as a synthetic role=user message
// when a conversation runs out of context.
func isClaudeCompactContinuation(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	const prefix = "this session is being continued from a previous conversation that ran out of context"
	return strings.HasPrefix(strings.ToLower(t), prefix)
}

func (t *transcript) claudeLine(line []byte) bool {
	var e struct {
		Type             string `json:"type"`
		Timestamp        string `json:"timestamp"`
		IsMeta           bool   `json:"isMeta"`
		IsCompactSummary bool   `json:"isCompactSummary"`
		Sidechain        bool   `json:"isSidechain"`
		Message          struct {
			ID      string          `json:"id"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Origin *struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
			Body string `json:"body"`
		} `json:"origin"`
		Attachment *struct {
			Type   string          `json:"type"`
			Prompt json.RawMessage `json:"prompt"`
			Origin *struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			} `json:"origin"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &e) != nil || e.Sidechain {
		return false
	}
	tsMs := parseTimestampMs(e.Timestamp)
	// What the human typed while the agent was busy is logged as a queued
	// command once the agent takes it, not as a user line.
	if a := e.Attachment; e.Type == "attachment" && a != nil && a.Type == "queued_command" {
		kind := ""
		if a.Origin != nil {
			kind = a.Origin.Kind
		}
		// Bracketed-paste delivery (Collie briefs and collie send follow-ups)
		// is logged wrapped in <pasted_content>; unwrap before collieBody/noise
		// or noise() drops the whole message as an XML tag.
		text := unwrapPastedContent(promptText(a.Prompt))
		if body, ok := collieBody(text); ok {
			text, kind = body, "human"
		}
		if kind != "human" || strings.TrimSpace(text) == "" || noise(text) {
			return false
		}
		t.finishRunningThoughts(tsMs)
		t.add(&Message{Kind: "user", Text: strings.TrimSpace(text), StartedAt: tsMs})
		t.lastID = ""
		return true
	}
	if len(e.Message.Content) == 0 {
		return false
	}
	if e.IsMeta && !e.IsCompactSummary {
		// A message Collie delivered through the peer inbox is logged as meta; it is the human's.
		if e.Type != "user" || e.Origin == nil || e.Origin.Kind != "peer" || e.Origin.Name != "Collie" {
			return false
		}
		body := stripPeerHead(e.Origin.Body)
		if body == "" {
			return false
		}
		t.finishRunningThoughts(tsMs)
		t.add(&Message{Kind: "user", Text: body, StartedAt: tsMs})
		t.lastID = ""
		return true
	}
	switch e.Type {
	case "user":
		var s string
		if json.Unmarshal(e.Message.Content, &s) == nil {
			s = unwrapPastedContent(s)
			isCompact := e.IsCompactSummary || isClaudeCompactContinuation(s)
			if !isCompact {
				if body, ok := collieBody(s); ok {
					s = body // a message Collie delivered through the peer inbox
				}
				if noise(s) {
					return false
				}
			} else if strings.TrimSpace(s) == "" {
				return false
			}
			t.finishRunningThoughts(tsMs)
			kind := "user"
			if isCompact {
				kind = "compaction"
				s = strings.TrimSpace(s)
			}
			t.add(&Message{Kind: kind, Text: s, StartedAt: tsMs})
			t.lastID = ""
			return true
		}
		var blocks []struct {
			Type      string          `json:"type"`
			Text      string          `json:"text"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
			IsError   bool            `json:"is_error"`
			Source    imageSource     `json:"source"`
		}
		json.Unmarshal(e.Message.Content, &blocks)
		changed := false
		var text []string
		for _, b := range blocks {
			switch b.Type {
			case "tool_result":
				if m := t.tools[b.ToolUseID]; m != nil {
					attachToolOutput(m, textOf(b.Content), b.IsError)
					if tsMs > 0 && m.StartedAt > 0 && tsMs >= m.StartedAt {
						m.DurationMs = tsMs - m.StartedAt
					}
					changed = true
				}
			case "text":
				bt := unwrapPastedContent(b.Text)
				if !noise(bt) {
					text = append(text, bt)
				}
			case "image":
				text = append(text, imageToken(b.Source))
			}
		}
		if len(text) > 0 {
			joined := strings.Join(text, "\n")
			isCompact := e.IsCompactSummary || isClaudeCompactContinuation(joined)
			t.finishRunningThoughts(tsMs)
			kind := "user"
			if isCompact {
				kind = "compaction"
				joined = strings.TrimSpace(joined)
			}
			t.add(&Message{Kind: kind, Text: joined, StartedAt: tsMs})
			t.lastID = ""
			changed = true
		}
		return changed
	case "assistant":
		var blocks []struct {
			Type     string          `json:"type"`
			Text     string          `json:"text"`
			Thinking string          `json:"thinking"`
			ID       string          `json:"id"`
			Name     string          `json:"name"`
			Input    json.RawMessage `json:"input"`
		}
		json.Unmarshal(e.Message.Content, &blocks)
		changed := false
		for bi, b := range blocks {
			switch b.Type {
			case "thinking":
				th := strings.TrimSpace(orStr(b.Thinking, b.Text))
				if th == "" {
					continue
				}
				if n := len(t.msgs); n > 0 && e.Message.ID != "" && t.lastID == e.Message.ID && t.msgs[n-1].Kind == "thought" {
					prev := t.msgs[n-1]
					if !prev.Truncated {
						prev.Text, prev.Truncated = clipThought(prev.Text+"\n\n"+th, maxThought)
						prev.Summary = thoughtSummary(prev.Text)
					}
					if tsMs > 0 && prev.StartedAt > 0 && tsMs > prev.StartedAt {
						prev.DurationMs = tsMs - prev.StartedAt
					}
				} else {
					sid := ""
					if e.Message.ID != "" {
						sid = fmt.Sprintf("thought:%s:%d", e.Message.ID, bi)
					}
					body, truncated := clipThought(th, maxThought)
					t.add(&Message{
						Kind:      "thought",
						Text:      body,
						Summary:   thoughtSummary(body),
						StepID:    sid,
						Status:    "done",
						StartedAt: tsMs,
						Truncated: truncated,
					})
				}
				changed = true
			case "text":
				if strings.TrimSpace(b.Text) == "" {
					continue
				}
				t.finishRunningThoughts(tsMs)
				// Claude Code streams one API message as several entries; merge them.
				if n := len(t.msgs); n > 0 && t.lastID == e.Message.ID && t.msgs[n-1].Kind == "assistant" {
					t.msgs[n-1].Text += "\n\n" + b.Text
				} else {
					t.add(&Message{Kind: "assistant", Text: b.Text, StartedAt: tsMs})
				}
				changed = true
			case "tool_use":
				t.finishRunningThoughts(tsMs)
				if m := askOf(b.Name, b.Input); m != nil {
					if m.Name == "AskUserQuestion" {
						t.tools[b.ID] = m // its result is the answer
					}
					m.StartedAt = tsMs
					t.add(m)
					changed = true
					continue
				}
				t.markTurnAssistantsInterim()
				m := buildToolMessage(b.Name, b.Input)
				if b.ID != "" {
					m.StepID = "tool:" + b.ID
				}
				m.Status = "running"
				m.StartedAt = tsMs
				t.tools[b.ID] = m
				t.add(m)
				changed = true
			}
		}
		t.lastID = e.Message.ID
		return changed
	}
	return false
}

func (t *transcript) codexLine(line []byte) bool {
	var e struct {
		Type      string `json:"type"`
		Timestamp string `json:"timestamp"`
		Payload   struct {
			Type    string          `json:"type"`
			Role    string          `json:"role"`
			Message string          `json:"message"`
			Content json.RawMessage `json:"content"`
			Summary []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"summary"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Input     json.RawMessage `json:"input"`
			Action    json.RawMessage `json:"action"`
			CallID    string          `json:"call_id"`
			Output    json.RawMessage `json:"output"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &e) != nil {
		return false
	}
	tsMs := parseTimestampMs(e.Timestamp)
	p := e.Payload
	if e.Type == "event_msg" {
		if p.Type != "error" {
			return false
		}
		msg := strings.TrimSpace(p.Message)
		if msg == "" {
			return false
		}
		low := strings.ToLower(msg)
		if strings.HasPrefix(low, "reconnecting") || strings.HasPrefix(low, "retrying") {
			return false
		}
		if extracted, ok := extractCodexJSONError(msg); ok {
			t.finishRunningThoughts(tsMs)
			t.add(&Message{Kind: "assistant", Text: "⚠ " + extracted, StartedAt: tsMs})
			return true
		}
		if workerQuotaRe.MatchString(msg) {
			t.finishRunningThoughts(tsMs)
			t.add(&Message{Kind: "assistant", Text: "⚠ " + msg, StartedAt: tsMs})
			return true
		}
		return false
	}
	if e.Type != "response_item" {
		return false
	}
	switch p.Type {
	case "reasoning":
		var parts []string
		for _, s := range p.Summary {
			if txt := strings.TrimSpace(s.Text); txt != "" {
				parts = append(parts, txt)
			}
		}
		if len(parts) == 0 && len(p.Content) > 0 {
			if txt := strings.TrimSpace(textOf(p.Content)); txt != "" {
				parts = append(parts, txt)
			}
		}
		if len(parts) == 0 {
			return false
		}
		body, truncated := clipThought(strings.Join(parts, "\n\n"), maxThought)
		t.add(&Message{
			Kind:      "thought",
			Text:      body,
			Summary:   thoughtSummary(body),
			Status:    "done",
			StartedAt: tsMs,
			Truncated: truncated,
		})
		return true
	case "message":
		if p.Role != "user" && p.Role != "assistant" {
			return false
		}
		var blocks []struct {
			Text string `json:"text"`
		}
		json.Unmarshal(p.Content, &blocks)
		var parts []string
		for _, b := range blocks {
			if p.Role == "assistant" || !noise(b.Text) {
				if strings.TrimSpace(b.Text) != "" {
					parts = append(parts, b.Text)
				}
			}
		}
		if len(parts) == 0 {
			return false
		}
		t.finishRunningThoughts(tsMs)
		t.add(&Message{Kind: p.Role, Text: strings.Join(parts, "\n\n"), StartedAt: tsMs})
		return true
	case "function_call", "custom_tool_call", "local_shell_call":
		args := p.Arguments
		if len(args) == 0 {
			args = p.Input
		}
		if len(args) == 0 {
			args = p.Action
		}
		toolName := p.Name
		if toolName == "" {
			if p.Type == "local_shell_call" {
				toolName = "local_shell_call"
			} else {
				toolName = "shell"
			}
		}
		t.finishRunningThoughts(tsMs)
		t.markTurnAssistantsInterim()
		m := buildToolMessage(toolName, args)
		if p.CallID != "" {
			m.StepID = "tool:" + p.CallID
		}
		m.Status = "running"
		m.StartedAt = tsMs
		t.tools[p.CallID] = m
		t.add(m)
		return true
	case "function_call_output", "custom_tool_call_output":
		if m := t.tools[p.CallID]; m != nil {
			out := textOf(p.Output)
			isErr := strings.Contains(out, "Process exited with code ") && !strings.Contains(out, "Process exited with code 0")
			attachToolOutput(m, out, isErr)
			if tsMs > 0 && m.StartedAt > 0 && tsMs >= m.StartedAt {
				m.DurationMs = tsMs - m.StartedAt
			}
			return true
		}
	}
	return false
}

var agyRequestRe = regexp.MustCompile(`(?s)<USER_REQUEST>\s*(.*?)\s*</USER_REQUEST>`)

// agyLine parses Antigravity CLI's brain/<id>/.system_generated/logs/transcript.jsonl.
func (t *transcript) agyLine(line []byte) bool {
	var e struct {
		Type      string `json:"type"`
		Source    string `json:"source"`
		Status    string `json:"status"`
		CreatedAt string `json:"created_at"`
		Content   string `json:"content"`
		Thinking  string `json:"thinking"`
		Thought   string `json:"thought"`
		ToolCalls []struct {
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		} `json:"tool_calls"`
	}
	if json.Unmarshal(line, &e) != nil {
		return false
	}
	tsMs := parseTimestampMs(e.CreatedAt)
	switch e.Type {
	case "USER_INPUT":
		text := e.Content
		if m := agyRequestRe.FindStringSubmatch(text); m != nil {
			text = m[1]
		} else if noise(text) {
			return false
		}
		if strings.TrimSpace(text) == "" {
			return false
		}
		t.finishRunningThoughts(tsMs)
		t.add(&Message{Kind: "user", Text: text, StartedAt: tsMs})
		return true
	case "PLANNER_RESPONSE":
		changed := false
		th := strings.TrimSpace(orStr(e.Thinking, e.Thought))
		if th != "" {
			body, truncated := clipThought(th, maxThought)
			t.add(&Message{
				Kind:      "thought",
				Text:      body,
				Summary:   thoughtSummary(body),
				Status:    "done",
				StartedAt: tsMs,
				Truncated: truncated,
			})
			changed = true
		}
		if strings.TrimSpace(e.Content) != "" {
			phase := ""
			if len(e.ToolCalls) > 0 {
				phase = "interim"
			}
			msg := &Message{Kind: "assistant", Text: e.Content, Phase: phase, StartedAt: tsMs}
			if strings.EqualFold(strings.TrimSpace(e.Status), "CANCELED") {
				msg.Status = "canceled"
			}
			t.add(msg)
			changed = true
		}
		if len(e.ToolCalls) > 0 {
			t.markTurnAssistantsInterim()
		}
		for i, c := range e.ToolCalls {
			m := buildToolMessage(c.Name, c.Args)
			m.StepID = fmt.Sprintf("tool:%d:%d", t.lineAt, i)
			m.Status = "running"
			m.StartedAt = tsMs
			t.add(m)
			t.pending = append(t.pending, m)
			changed = true
		}
		return changed
	case "GENERIC":
		if len(t.pending) == 0 {
			return false
		}
		m := t.pending[0]
		t.pending = t.pending[1:]
		startMs, endMs := agyTimingFromContent(e.Content)
		if startMs > 0 {
			// Backfill duration on a preceding thought in the same turn when it
			// started at PLANNER_RESPONSE.created_at and has no duration yet.
			for i := len(t.msgs) - 1; i >= 0; i-- {
				prev := t.msgs[i]
				if prev.TurnID != m.TurnID || prev.Kind == "user" {
					break
				}
				if prev.Kind == "thought" && prev.StartedAt > 0 && prev.DurationMs == 0 && startMs > prev.StartedAt {
					if d := startMs - prev.StartedAt; d < 10*60*1000 {
						prev.DurationMs = d
					}
					break
				}
			}
			m.StartedAt = startMs
		}
		if endMs > 0 && m.StartedAt > 0 && endMs >= m.StartedAt {
			m.DurationMs = endMs - m.StartedAt
		} else if tsMs > 0 && m.StartedAt > 0 && tsMs >= m.StartedAt {
			m.DurationMs = tsMs - m.StartedAt
		}
		isErr := strings.Contains(e.Content, "exited with code") && !strings.Contains(e.Content, "exited with code 0")
		attachToolOutput(m, agyOutput(e.Content), isErr)
		return true
	case "ERROR_MESSAGE":
		if strings.TrimSpace(e.Content) == "" {
			return false
		}
		t.finishRunningThoughts(tsMs)
		t.add(&Message{Kind: "assistant", Text: "⚠ " + e.Content, StartedAt: tsMs})
		return true
	}
	return false
}

func agyToolSummary(raw json.RawMessage) string {
	return buildToolMessage("", raw).Input
}

// agyTimingFromContent extracts Created At / Completed At timestamps from
// Antigravity's tool result header before agyOutput strips them for display.
func agyTimingFromContent(s string) (startMs, endMs int64) {
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(l, "Created At:") {
			if ms := parseTimestampMs(strings.TrimPrefix(l, "Created At:")); ms > 0 {
				startMs = ms
			}
		} else if strings.HasPrefix(l, "Completed At:") {
			if ms := parseTimestampMs(strings.TrimPrefix(l, "Completed At:")); ms > 0 {
				endMs = ms
			}
		} else if startMs > 0 && endMs > 0 {
			break
		}
	}
	return startMs, endMs
}

// agyOutput drops agy's timing preamble from a tool result.
func agyOutput(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := lines[:0]
	for _, l := range lines {
		if strings.HasPrefix(l, "Created At:") || strings.HasPrefix(l, "Completed At:") {
			continue
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// acpLine parses one incremental event line persisted by `collie _bridge <kind>`.
func (t *transcript) acpLine(line []byte) bool {
	var e acpLogEntry
	if json.Unmarshal(line, &e) != nil {
		return false
	}
	switch e.Type {
	case "user":
		if e.Text == "" {
			return false
		}
		if e.ID != "" && len(t.msgs) > 0 && t.lastID == "u:"+e.ID && t.msgs[len(t.msgs)-1].Kind == "user" {
			t.msgs[len(t.msgs)-1].Text += e.Text
			return true
		}
		if strings.TrimSpace(e.Text) == "" {
			return false
		}
		t.finishRunningThoughts(e.TS)
		t.add(&Message{Kind: "user", Text: e.Text, StartedAt: e.TS})
		if e.ID != "" {
			t.lastID = "u:" + e.ID
		} else {
			t.lastID = ""
		}
		return true
	case "thought_chunk", "thought":
		if e.Text == "" {
			return false
		}
		thKey := "th:" + e.ID
		if len(t.msgs) > 0 && t.lastID == thKey && t.msgs[len(t.msgs)-1].Kind == "thought" {
			prev := t.msgs[len(t.msgs)-1]
			if !prev.Truncated {
				prev.Text, prev.Truncated = clipThoughtRaw(prev.Text+e.Text, maxThought)
				prev.Summary = thoughtSummary(prev.Text)
			}
			if e.TS > 0 && prev.StartedAt > 0 && e.TS >= prev.StartedAt {
				prev.DurationMs = e.TS - prev.StartedAt
			}
			if e.Type == "thought" {
				prev.Status = "done"
			}
			return true
		}
		if strings.TrimSpace(e.Text) == "" {
			return false
		}
		status := "running"
		if e.Type == "thought" {
			status = "done"
		}
		sid := fmt.Sprintf("thought:%d", t.lineAt)
		if e.ID != "" {
			sid = fmt.Sprintf("thought:%s:%d", e.ID, t.lineAt)
		}
		body, truncated := clipThoughtRaw(strings.TrimLeft(e.Text, "\r\n"), maxThought)
		t.add(&Message{
			Kind:      "thought",
			Text:      body,
			Summary:   thoughtSummary(body),
			StepID:    sid,
			Status:    status,
			StartedAt: e.TS,
			Truncated: truncated,
		})
		t.lastID = thKey
		return true
	case "assistant_chunk", "assistant":
		if e.Text == "" {
			return false
		}
		t.finishRunningThoughts(e.TS)
		if e.ID != "" && len(t.msgs) > 0 && t.lastID == e.ID && t.msgs[len(t.msgs)-1].Kind == "assistant" {
			t.msgs[len(t.msgs)-1].Text += e.Text
			return true
		}
		t.add(&Message{Kind: "assistant", Text: e.Text, StartedAt: e.TS})
		t.lastID = e.ID
		return true
	case "tool":
		t.finishRunningThoughts(e.TS)
		t.markTurnAssistantsInterim()
		var m *Message
		if e.ID != "" {
			m = t.tools[e.ID]
		}
		if m == nil {
			m = &Message{
				Kind:      "tool",
				Status:    "running",
				StartedAt: e.TS,
			}
			if e.ID != "" {
				m.StepID = "tool:" + e.ID
				t.tools[e.ID] = m
			}
			t.add(m)
			t.lastID = ""
		}
		title := strings.TrimSpace(e.Title)
		if title != "" && (m.Name == "" || title != doubaoPlaceholderTool) {
			m.Name = title
		}
		if m.Name == "" {
			m.Name = orStr(strings.TrimSpace(e.Kind), "Tool")
		}
		if cat := orStr(acpKindCategory(e.Kind), toolCategory(m.Name, m.Subagent)); cat != "" {
			m.Category = cat
		}
		if strings.TrimSpace(e.Input) != "" || len(e.Locations) > 0 {
			sum, det := acpToolSummary(m.Name, m.Category, e.Input, e.Locations)
			if sum != "" {
				m.Input = sum
				m.Summary = sum
			} else if isCodeModeBoilerplate(e.Input) && m.Summary == "" {
				m.Input = ""
				m.Summary = ""
			}
			if det != "" && m.Detail == "" {
				m.Detail = det
			}
		} else if m.Summary == "" {
			if sem := semanticACPTitleTarget(m.Name, m.Category); sem != "" {
				m.Summary = clip(sem, maxInput)
				if m.Input == "" {
					m.Input = m.Summary
				}
			}
		} else if isCodeModeBoilerplate(m.Summary) {
			if sem := semanticACPTitleTarget(m.Name, m.Category); sem != "" {
				m.Input = clip(sem, maxInput)
				m.Summary = m.Input
			}
		}
		if out := strings.TrimSpace(e.Output); out != "" {
			m.Output = clip(out, maxOutput)
		}
		if d := strings.TrimSpace(e.Diff); d != "" {
			m.Diff = clip(d, maxDiff)
			m.DiffStat = diffStatFromUnified(m.Diff)
		}
		stLow := strings.ToLower(strings.TrimSpace(e.Status))
		if e.Error || stLow == "failed" || stLow == "error" {
			m.Error = true
			m.Status = "error"
		} else if stLow == "completed" || stLow == "done" {
			m.Status = "done"
		} else if stLow == "in_progress" || stLow == "pending" || stLow == "running" {
			if m.Status == "" {
				m.Status = "running"
			}
		} else if m.Output != "" {
			m.Status = "done"
		}
		if e.TS > 0 {
			if m.StartedAt == 0 {
				m.StartedAt = e.TS
			} else if e.TS >= m.StartedAt {
				m.DurationMs = e.TS - m.StartedAt
			}
		}
		if isPlanMessage(m) {
			t.lastPlan = m
		}
		return true
	case "error":
		if strings.TrimSpace(e.Text) == "" {
			return false
		}
		t.finishRunningThoughts(e.TS)
		t.add(&Message{Kind: "assistant", Text: "⚠ " + strings.TrimSpace(e.Text), StartedAt: e.TS})
		t.lastID = ""
		return true
	}
	return false
}

// ---------------------------------------------------------------- locating

type agentDetail struct {
	Name    *string `json:"name"`
	Agent   *string `json:"agent"`
	Status  string  `json:"agent_status"`
	Cwd     *string `json:"cwd"`
	Session *struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	} `json:"agent_session"`
}

var claimed = struct {
	sync.Mutex
	m map[string]string // transcript path → pane
}{m: map[string]string{}}

// transcriptFor resolves (and caches) the transcript for the agent in a pane.
func (s *Server) transcriptFor(key, pane string, a agentDetail, cache map[string]*transcript) *transcript {
	if pane != "" {
		if nm := deref(a.Name); nm != "" {
			s.observePaneName(pane, nm)
		}
	}
	kind := deref(a.Agent)
	sessKind, value := "", ""
	if a.Session != nil {
		sessKind, value = a.Session.Kind, a.Session.Value
	}
	var epoch int64
	if pane != "" {
		if t, ok := s.startedAt(pane); ok {
			epoch = t.UnixNano()
		}
	}
	ck := fmt.Sprintf("%s|%s|%d|%s|%s:%s", key, pane, epoch, kind, sessKind, value)
	if tr := cache[ck]; tr != nil {
		return tr
	}
	path, format := s.findTranscript(kind, sessKind, value, pane, deref(a.Cwd))
	if path == "" {
		return nil
	}
	tr := newTranscript(path, format)
	cache[ck] = tr
	return tr
}

func (s *Server) findTranscript(kind, sessKind, value, pane, cwd string) (path, format string) {
	format = kind
	if kind == windowsCodexKind {
		format = "codex"
	}
	isBuiltInNative := kind == "claude" || kind == "codex" || kind == "agy"
	if !isBuiltInNative && !isBridgeKind(kind) {
		format = "acp"
	}
	if sessKind == "path" {
		if isFile(value) {
			if pane != "" {
				claimTranscript(value, pane)
			}
			return value, format
		}
		return "", ""
	}
	if strings.ContainsAny(value, "/*?[") {
		return "", ""
	}
	switch kind {
	case "claude":
		if claudeSGLauncher() != "" {
			dir := claudeSGStateDir(s.home)
			if isSafeSessionID(value) {
				if p := filepath.Join(dir, "transcripts", value+".jsonl"); isFile(p) {
					if pane != "" {
						claimTranscript(p, pane)
					}
					return p, "claude"
				}
			}
			if value == "" && pane != "" {
				local, _ := split(pane)
				if ev, ok := readClaudeSGEvent(claudeSGEventFile(dir, local)); ok && isSafeSessionID(ev.SessionID) {
					if p := filepath.Join(dir, "transcripts", ev.SessionID+".jsonl"); isFile(p) {
						claimTranscript(p, pane)
						return p, "claude"
					}
				}
			}
		}
		root := s.claudeConfigDir()
		if value != "" {
			if cwd != "" {
				for _, dir := range claudeProjectDirs(root, cwd) {
					p := filepath.Join(dir, value+".jsonl")
					if tccPermGuard.isFile(p) {
						if pane != "" {
							claimTranscript(p, pane)
						}
						return p, "claude"
					}
				}
			}
			if m, _ := tccPermGuard.glob(filepath.Join(root, "projects", "*", value+".jsonl")); len(m) > 0 {
				if pane != "" {
					claimTranscript(m[0], pane)
				}
				return m[0], "claude"
			}
			return "", ""
		}
		if p := s.guessClaude(root, pane, cwd); p != "" {
			return p, "claude"
		}
	case "codex":
		root := envOr("CODEX_HOME", filepath.Join(s.home, ".codex"))
		if value != "" {
			if m, _ := tccPermGuard.glob(filepath.Join(root, "sessions", "*", "*", "*", "rollout-*"+value+".jsonl")); len(m) > 0 {
				p := m[len(m)-1]
				if pane != "" {
					claimTranscript(p, pane)
				}
				return p, "codex"
			}
			return "", ""
		}
		if p := s.guessCodex(root, pane, cwd); p != "" {
			return p, "codex"
		}
	case "agy":
		brain := filepath.Join(s.agyCLIHome(), "brain")
		if value != "" {
			if p := s.agyTranscriptByID(brain, value); p != "" {
				if pane != "" {
					claimTranscript(p, pane)
				}
				return p, "agy"
			}
			// Explicit conversation ID was requested but not found on disk:
			// never fall through to guessing an unrelated conversation.
			return "", ""
		}
		return s.guessAgy(brain, pane, cwd), "agy"
	default:
		if kind == "" {
			return "", ""
		}
		dir := s.bridgeTranscriptDir(kind)
		if value != "" {
			if p := filepath.Join(dir, value+".jsonl"); isFile(p) {
				return p, format
			}
		}
		if pane != "" {
			local, _ := split(pane)
			if meta, ok := readACPPaneMeta(dir, local); ok {
				if meta.Path != "" && isFile(meta.Path) {
					return meta.Path, format
				}
				if meta.SessionID != "" {
					if p := filepath.Join(dir, meta.SessionID+".jsonl"); isFile(p) {
						return p, format
					}
				}
			}
		}
	}
	return "", ""
}

func isFile(p string) bool { fi, err := os.Stat(p); return err == nil && fi.Mode().IsRegular() }

// ---------------------------------------------------------------- approvals

type Choice struct {
	Label   string   `json:"label"`
	Keys    []string `json:"keys,omitempty"`
	Text    string   `json:"text,omitempty"`
	Desc    string   `json:"desc,omitempty"` // a line under the option that explains it
	Current bool     `json:"current,omitempty"`
}

type Approval struct {
	Title     string   `json:"title"`
	Question  string   `json:"question"`
	Choices   []Choice `json:"choices"`
	Hint      string   `json:"hint,omitempty"`
	Screen    string   `json:"screen"`
	after     int      // lines of other text below the menu
	cursors   int      // choices marked with a selection cursor glyph
	idleBelow bool     // an idle input prompt or shortcut footer appears below the menu
}

var (
	numberedRe           = regexp.MustCompile(`^\s*([❯›>▸●➜→]\s*)?(\d)[.)]\s+(.{1,220}?)\s*$`)
	cursorRe             = regexp.MustCompile(`^\s*[❯›>▸●➜→]\s+(.{1,220}?)\s*$`)
	hintRe               = regexp.MustCompile(`(?i)((enter|esc|tab)\b|↑|↓).*(confirm|cancel|select|navigate|continue|back|skip|close|review|amend|dismiss|submit)`)
	pressEnterOnlyHintRe = regexp.MustCompile(`(?i)^\s*press\s+enter\s+to\s+(?:continue|proceed|restart|retry)\b`)
	pressEnterMultiKeyRe = regexp.MustCompile(`(?i)(?:\bconfirm\b|\bselect\b|\bnavigate\b|\bcancel\b|\bnumber\b|\besc\b|\btab\b|↑|↓)`)
	blockArtOnlyRe       = regexp.MustCompile(`^[\s.*░▒▓█▀▄\x{2580}-\x{259F}╔╗╚╝═║╭╮╰╯┌┐└┘─━│┃]+$`)
	blockArtGlyphRe      = regexp.MustCompile(`[░▒▓█▀▄\x{2580}-\x{259F}╔╗╚╝]|(?:[.*]\s*){4,}`)
	idleBelowRe          = regexp.MustCompile(`(?i)^\s*[❯›>]\s*$|\?\s*for shortcuts\b|\bshift\+tab to cycle\b|⏎\s*send\b`)
	frameRe              = regexp.MustCompile(`^[\s│┃|╭╮╰╯─━═┌┐└┘╌┄┈]*$`)
	ruleRe               = regexp.MustCompile(`[─━═]{12,}`)
)

func isPressEnterOnlyHint(s string) bool {
	t := strings.TrimSpace(s)
	return t != "" && pressEnterOnlyHintRe.MatchString(t) && !pressEnterMultiKeyRe.MatchString(t)
}

func isPureBlockArtLine(s string) bool {
	t := strings.TrimSpace(s)
	return t != "" && blockArtOnlyRe.MatchString(t) && blockArtGlyphRe.MatchString(t)
}

func isSingleEnterContinueChoice(a Approval) bool {
	return len(a.Choices) == 1 &&
		a.cursors == 0 &&
		len(a.Choices[0].Keys) == 1 &&
		a.Choices[0].Keys[0] == "enter" &&
		isPressEnterOnlyHint(a.Hint)
}

func stripBlockArtLines(ls []string) []string {
	out := make([]string, 0, len(ls))
	for _, l := range ls {
		if isPureBlockArtLine(l) {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			continue
		}
		out = append(out, l)
	}
	return trimBlank(out)
}

// moveKeys builds the arrow+Enter keystrokes from cur to target idx.
func moveKeys(cur, idx int) []string {
	var keys []string
	for d := cur; d < idx; d++ {
		keys = append(keys, "down")
	}
	for d := cur; d > idx; d-- {
		keys = append(keys, "up")
	}
	return append(keys, "enter")
}

// parseApproval turns the bottom of a blocked agent's screen into a question
// and a set of choices. Menus with a cursor ("❯ 1. Yes" / "› 1. Trust and
// continue" / "❯ Yes") answer by moving the cursor and pressing Enter (Codex's
// numbered Folder access menu does not confirm on a bare digit); cursorless
// numbered menus answer with the digit.
func parseApproval(screen string) Approval {
	// Blank and frame lines become paragraph breaks (""), so the card can
	// reflow the dialog's text; a long rule marks where the dialog begins.
	var lines []string
	top, width := 0, 0
	for _, l := range strings.Split(screen, "\n") {
		width = max(width, cells(strings.TrimRight(l, " ")))
		l = strings.TrimRight(strings.Trim(strings.TrimRight(l, " "), "│┃"), " ")
		if frameRe.MatchString(l) {
			if ruleRe.MatchString(l) {
				top = len(lines)
			}
			if len(lines) > 0 && lines[len(lines)-1] != "" {
				lines = append(lines, "")
			}
			continue
		}
		lines = append(lines, l)
	}
	a := Approval{Screen: strings.Join(tailSlice(lines, 18), "\n")}

	// Find the menu block: the last run of numbered or cursor-style options.
	end, hintIdx := -1, -1
	for i := len(lines) - 1; i >= 0; i-- {
		if numberedRe.MatchString(lines[i]) || cursorRe.MatchString(lines[i]) {
			end = i
			break
		}
		if (hintRe.MatchString(lines[i]) || isPressEnterOnlyHint(lines[i])) && a.Hint == "" {
			a.Hint = strings.TrimSpace(lines[i])
			hintIdx = i
		}
	}
	if end < 0 {
		if hintIdx >= 0 && isPressEnterOnlyHint(a.Hint) {
			for _, l := range lines[hintIdx+1:] {
				if idleBelowRe.MatchString(l) {
					a.idleBelow = true
				}
				if strings.TrimSpace(l) != "" && !hintRe.MatchString(l) && !isPressEnterOnlyHint(l) {
					a.after++
				}
			}
			if !a.idleBelow && a.after <= maxBelowMenu {
				from := hintIdx - 18
				if top > from && top < hintIdx {
					from = top
				}
				if from < 0 {
					from = 0
				}
				a.Question = strings.Join(stripBlockArtLines(lines[from:hintIdx]), "\n")
				a.Choices = []Choice{{Label: "Continue (Enter)", Keys: []string{"enter"}, Current: true}}
				return a
			}
		}
		a.Question = strings.Join(tailSlice(stripBlockArtLines(lines), 6), "\n")
		return a
	}
	start := end
	numbered := numberedRe.MatchString(lines[end])
	// A narrow pane wraps long options onto deeper-indented lines (or hard-wraps
	// at column 0 when an option carries a long command/path prefix).
	wrapped := func(l string) bool {
		return strings.TrimSpace(l) != "" && len(l)-len(strings.TrimLeft(l, " ")) >= 4 && !numberedRe.MatchString(l)
	}
	softWrapped := func(l string) bool {
		t := strings.TrimSpace(l)
		return t != "" && !numberedRe.MatchString(l) && !hintRe.MatchString(l) && !idleBelowRe.MatchString(l)
	}
	digit := func(l string) int {
		if m := numberedRe.FindStringSubmatch(l); m != nil {
			return int(m[2][0] - '0')
		}
		return -1
	}
	first := digit(lines[end]) // the lowest option number found so far
	for start > 0 {
		prev := lines[start-1]
		if numbered && numberedRe.MatchString(prev) {
			if d := digit(prev); d >= 0 && d == first-1 {
				first = d
				start--
				continue
			}
			break
		}
		if numbered && first > 1 && wrapped(prev) {
			start--
			continue
		}
		// Hard-wrapped or 2-space-indented continuation lines between numbered
		// options (e.g. `2. Yes, and always allow ...` wrapping onto the next
		// line before `3. Yes, and always allow ...`).
		if numbered && first > 1 && softWrapped(prev) {
			j := start - 1
			for steps := 0; steps < 4 && j > 0 && softWrapped(lines[j]); steps++ {
				j--
			}
			if d := digit(lines[j]); d >= 0 && d == first-1 {
				start--
				continue
			}
		}
		// Claude's question box sets its last options apart with a rule
		// ("4. Type something." ── "5. Chat about this"): one menu if the
		// numbers carry on across the break.
		if numbered && prev == "" && start >= 2 {
			j := start - 2
			for j > 0 && wrapped(lines[j]) {
				j--
			}
			if d := digit(lines[j]); d >= 0 && d == first-1 {
				start--
				continue
			}
		}
		// cursor menus: siblings are indented plain lines next to the ❯ line
		if !numbered && strings.TrimSpace(prev) != "" && (cursorRe.MatchString(prev) || strings.HasPrefix(prev, "  ")) &&
			len(strings.TrimSpace(prev)) <= 90 && !strings.HasSuffix(strings.TrimSpace(prev), "?") && !strings.HasSuffix(strings.TrimSpace(prev), "？") {
			start--
			continue
		}
		break
	}
	for numbered && start < end && !numberedRe.MatchString(lines[start]) {
		start++
	}
	// Trailing wrapped continuation lines of the final numbered option
	// (e.g. a wrapped path + "(Persist to settings.json)" below option 3).
	if numbered && first == 1 {
		for steps := 0; steps < 3 && end+1 < len(lines); steps++ {
			next := lines[end+1]
			if !softWrapped(next) {
				break
			}
			prevLine := lines[end]
			indented := len(next)-len(strings.TrimLeft(next, " ")) >= 2
			hardWrap := width >= 40 && cells(strings.TrimRight(prevLine, " ")) >= width-16
			if !indented && !hardWrap {
				break
			}
			end++
		}
	}
	// Cursor menus may continue below the ❯ line.
	for !numbered && end+1 < len(lines) && strings.HasPrefix(lines[end+1], "  ") && strings.TrimSpace(lines[end+1]) != "" &&
		!hintRe.MatchString(lines[end+1]) && !idleBelowRe.MatchString(lines[end+1]) {
		end++
	}
	for _, l := range lines[end+1:] {
		if idleBelowRe.MatchString(l) {
			a.idleBelow = true
		}
		if strings.TrimSpace(l) != "" && !hintRe.MatchString(l) && !isPressEnterOnlyHint(l) {
			a.after++
		}
	}

	cur := -1
	opts := lines[start : end+1]
	for i, l := range opts {
		if cursorRe.MatchString(l) {
			cur = i
		}
	}
	for i, l := range opts {
		if numbered {
			m := numberedRe.FindStringSubmatch(l)
			if m == nil {
				if n := len(a.Choices); n > 0 && (wrapped(l) || softWrapped(l)) {
					// The terminal wraps a line only when the next word does
					// not fit; a line that would have fit explains the option.
					c, t := &a.Choices[n-1], strings.TrimSpace(l)
					above := strings.TrimRight(opts[i-1], " ")
					switch {
					case c.Desc != "":
						c.Desc += " " + t
					case wrapped(l) && cells(above)+1+cells(strings.Fields(t)[0]) <= width:
						c.Desc = t
					default:
						c.Label += " " + t
					}
				}
				continue
			}
			if m[1] != "" {
				a.cursors++
			}
			a.Choices = append(a.Choices, Choice{Label: m[3], Text: m[2], Current: m[1] != ""})
			continue
		}
		if cursorRe.MatchString(l) {
			a.cursors++
		}
		label := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "❯›>▸●➜→"))
		if label == "" {
			continue
		}
		var keys []string
		if cur >= 0 {
			keys = moveKeys(cur, i)
		} else {
			keys = []string{"enter"}
		}
		a.Choices = append(a.Choices, Choice{Label: label, Keys: keys, Current: i == cur})
	}
	if numbered {
		curChoice := -1
		for i, c := range a.Choices {
			if c.Current {
				curChoice = i
				break
			}
		}
		if curChoice >= 0 {
			for i := range a.Choices {
				a.Choices[i].Keys = moveKeys(curChoice, i)
			}
		}
	}
	// A cursorless screen ending in a pure single-key "Press Enter to continue"
	// hint (such as Claude Code's startup "Security notes:" disclaimer with
	// static numbered notes) must NOT split prose items into digit choices that
	// the terminal ignores; keep the prose as Question and expose one Enter action.
	if a.cursors == 0 && !a.idleBelow && a.after <= maxBelowMenu && isPressEnterOnlyHint(a.Hint) {
		bodyEnd := end + 1
		if hintIdx > end {
			bodyEnd = hintIdx
		}
		from := bodyEnd - 18
		if top > from && top < bodyEnd {
			from = top
		}
		if from < 0 {
			from = 0
		}
		a.Question = strings.Join(stripBlockArtLines(lines[from:bodyEnd]), "\n")
		a.Choices = []Choice{{Label: "Continue (Enter)", Keys: []string{"enter"}, Current: true}}
		return a
	}
	if len(a.Choices) < 2 || len(a.Choices) > 9 {
		a.Choices = nil
	}
	from := start - 18
	if top > from && top < start {
		from = top
	}
	if from < 0 {
		from = 0
	}
	a.Question = strings.Join(stripBlockArtLines(lines[from:start]), "\n")
	return a
}

// cells: how many terminal columns s takes (CJK and full-width take two).
func cells(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x1100 && (r <= 0x115f || (r >= 0x2e80 && r <= 0xa4cf) || (r >= 0xac00 && r <= 0xd7a3) ||
			(r >= 0xf900 && r <= 0xfaff) || (r >= 0xfe30 && r <= 0xfe4f) || (r >= 0xff00 && r <= 0xff60) || (r >= 0xffe0 && r <= 0xffe6)) {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func trimBlank(ls []string) []string {
	for len(ls) > 0 && strings.TrimSpace(ls[0]) == "" {
		ls = ls[1:]
	}
	for len(ls) > 0 && strings.TrimSpace(ls[len(ls)-1]) == "" {
		ls = ls[:len(ls)-1]
	}
	return ls
}

func tailSlice(ls []string, n int) []string {
	if len(ls) > n {
		return ls[len(ls)-n:]
	}
	return ls
}

func tailLines(s string, n int) string {
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimRight(l, " \t")
		if strings.TrimSpace(strings.Trim(l, "─━═│╭╮╰╯")) == "" {
			continue
		}
		keep = append(keep, l)
	}
	return strings.Join(tailSlice(keep, n), "\n")
}

// activityLine is what a working agent says it is doing ("Thinking…",
// "Running tests…"): the bottom of its screen without the input box, the
// key hints and the spinner, which mean nothing outside the terminal. The
// status line's own counters ("42s · ↓ 1.8k tokens") come back as meta.
var (
	liveHint      = regexp.MustCompile(`\s*[(（][^()（）]*(esc to (interrupt|cancel)|ctrl\+c)[^()（）]*[)）]`)
	liveParen     = regexp.MustCompile(`\s*[(（]([^()（）]*)[)）]\s*$`)
	liveKey       = regexp.MustCompile(`(?i)\besc\b|ctrl\+|to (interrupt|cancel|expand)`)
	liveDigit     = regexp.MustCompile(`\d`)
	livePhaseWord = regexp.MustCompile(`(?i)^(thinking|reasoning|thought|compacting|waiting|streaming|working|running|planning|paused|retrying|evaluating)$`)
	liveChrome    = regexp.MustCompile(`(?i)esc to (interrupt|cancel)|shift\+tab|for shortcuts|auto mode|bypass permissions|accept edits|plan mode|ctrl\+[a-z] to |^[❯>›]( |$)|^[⏵▸►»⏎]|⏎ send`)
	liveBullet    = regexp.MustCompile(`^[✻✽✢✶✳✺✹✸✷·*•◐◓◑◒◔◕○●⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏⣾⣽⣻⢿⡿⣟⣯⣷]+\s*`)
	liveSpinner   = regexp.MustCompile(`^[✻✽✢✶✳✺✹✸✷·*◐◓◑◒◔◕⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏⣾⣽⣻⢿⡿⣟⣯⣷]`) // animated: a status line
)

func activityLine(screen string) (text, meta string) {
	var keep []string
	status, statusMeta := "", ""
	for _, l := range strings.Split(screen, "\n") {
		l = strings.TrimSpace(strings.Trim(strings.TrimSpace(l), "│┃|"))
		hinted := liveHint.MatchString(l)
		m := ""
		if liveSpinner.MatchString(l) || hinted {
			l, m = splitCounters(l)
		}
		l = strings.TrimSpace(liveHint.ReplaceAllString(l, ""))
		if l == "" || strings.Trim(l, "─━═╭╮╰╯ ") == "" || liveChrome.MatchString(l) {
			continue
		}
		spun := liveSpinner.MatchString(l)
		l = strings.TrimSpace(liveBullet.ReplaceAllString(l, ""))
		if hinted || spun {
			status, statusMeta = l, m // the agent's own status line wins
		}
		keep = append(keep, l)
	}
	if status != "" {
		return status, statusMeta
	}
	return strings.Join(tailSlice(keep, 2), "\n"), ""
}

// splitCounters takes a status line's closing parenthetical apart:
// "Thinking… (42s · ↓ 1.8k tokens · esc to interrupt)" is "Thinking…" with
// "42s · ↓ 1.8k tokens"; key hints and trailing phase words like "thinking"
// are stripped when paired with numeric counters so the footer format never
// jumps between single-line parenthetical and split left/right layouts.
func splitCounters(l string) (string, string) {
	m := liveParen.FindStringSubmatchIndex(l)
	if m == nil {
		return l, ""
	}
	var counters []string
	hasPhaseWord := false
	for _, p := range strings.FieldsFunc(l[m[2]:m[3]], func(r rune) bool { return r == '·' || r == '•' }) {
		p = strings.TrimSpace(p)
		switch {
		case p == "" || liveKey.MatchString(p):
		case liveDigit.MatchString(p):
			counters = append(counters, p)
		case livePhaseWord.MatchString(p):
			hasPhaseWord = true
		default:
			return l, "" // words, not counters: leave the line as it is
		}
	}
	if len(counters) == 0 && hasPhaseWord {
		return l, ""
	}
	return strings.TrimSpace(l[:m[0]]), strings.Join(counters, " · ")
}

// ---------------------------------------------------------------- streaming

const (
	streamChatSlowInterval   = 700 * time.Millisecond
	streamChatFastInterval   = 36 * time.Millisecond
	streamChatWriteKeepalive = 1500 * time.Millisecond
)

func isStreamChatFastStatus(status string) bool {
	return status == "working" || status == "starting"
}

func isStreamChatFast(status string, tr *transcript, lastWrite, now time.Time) bool {
	if tr == nil {
		return false
	}
	if isStreamChatFastStatus(status) {
		return true
	}
	return !lastWrite.IsZero() && now.Sub(lastWrite) < streamChatWriteKeepalive
}

var (
	startupShellPromptRe = regexp.MustCompile(`^(?:[\w.-]+@[\w.-]+[:\s][^\n]*?[$%#❯›>]|\[[^\]]+\][$%#]|[$%#❯›>])\s*(.*)$`)
	startupLaunchFlagsRe = regexp.MustCompile(`(?:--dangerously-skip-permissions|--dangerously-bypass-approvals-and-sandbox|--full-auto|--ask-for-approval|--sandbox\b|model_reasoning_effort=|--allowedTools|--disallowedTools|--permission-mode|--append-system-prompt|--output-format|--input-format|--session-id|--resume\b|--auto-approve|--approve\b|\bcollie\s+_bridge\b)`)
	startupCLIBinRe      = regexp.MustCompile(`^(?:(?:env|exec|nohup|cd\s+\S+\s*&&)\s+)*(?:[A-Z_][A-Z0-9_]*=(?:'[^']*'|"[^"]*"|\S+)\s+)*(?:/[\w./-]+/)?(?:claude|codex|gemini|agy|antigravity|cursor-agent|cursor|doubao|pi|omp|oh-my-pi|collie)\b`)
	startupLaunchContRe  = regexp.MustCompile(`^(?:--?[\w-]+|['"\x60,/]|Bash\(|Read\b|Edit\b|Write\b|Grep\b|Glob\b)`)
	startupTrustPromptRe = regexp.MustCompile(`(?i)(?:do you trust (?:the (?:files|contents) (?:in|of) )?this (?:folder|directory|workspace|project)|trust this (?:folder|directory|workspace|project)|yes,\s*(?:i\s+)?trust\s+this\s+folder|hooks\s+need\s+review|continue\s+without\s+trusting|quick safety check|do you want to (?:proceed|continue|allow|trust)|press enter to (?:continue|confirm)|enter to confirm|信任此文件夹|是否信任|确认继续|按回车继续)`)
	startupShellErrRe    = regexp.MustCompile(`(?i)(?:\b(?:command not found|no such file or directory|permission denied|exec format error|cannot execute|segmentation fault|cannot find module)\b|\bexited with code [1-9]\d*\b|^panic:|^traceback \(most recent call last\)|^(?:syntax|reference|type)error\s*:)`)
	startupBannerLineRe  = regexp.MustCompile(`(?i)^(?:claude code|>?_?\s*openai codex|gemini cli|antigravity|cursor agent|welcome to |loading\b|initializing\b|booting\b|starting\b|connecting\b|[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏]\s|\?\s*for shortcuts|shift\+tab)`)
	startupArtLineRe     = regexp.MustCompile(`^[\s█▀▄▌▐░▒▓╔╗╚╝═║╭╮╰╯─━│┃┌┐└┘├┤┬┴┼·•~]+$`)
	startupZeroErrRe     = regexp.MustCompile(`(?i)\b0\s+errors?\b`)
)

func isStartupLaunchCmdLine(ln string) bool {
	if startupLaunchFlagsRe.MatchString(ln) {
		return true
	}
	body := ln
	if m := startupShellPromptRe.FindStringSubmatch(ln); len(m) > 1 {
		body = strings.TrimSpace(m[1])
	}
	return body != "" && startupCLIBinRe.MatchString(body)
}

// classifyStartupLog inspects raw terminal output captured before a worker's
// structured transcript appears. It filters out shell prompts and CLI launch
// command lines (e.g. --dangerously-skip-permissions --allowedTools ...) so
// startup flags never trigger false alerts or leak as body text, and returns:
//   - bootOnly: true when only shell prompts, CLI launch commands, ASCII art,
//     or boot banners/spinners are present;
//   - alert: "prompt" | "auth" | "error" when an interactive trust/confirm
//     dialog, login/auth wall, or explicit startup error is detected.
func classifyStartupLog(raw string) (bootOnly bool, alert string) {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	rawLines := strings.Split(norm, "\n")
	var kept []string
	inLaunch := false
	var openQuote byte
	updateQuote := func(s string) {
		for i := 0; i < len(s); i++ {
			c := s[i]
			if openQuote == 0 {
				if c == '\'' || c == '"' {
					openQuote = c
				}
			} else if c == openQuote && (i == 0 || s[i-1] != '\\') {
				openQuote = 0
			}
		}
	}
	for _, rl := range rawLines {
		ln := strings.TrimSpace(rl)
		if ln == "" {
			inLaunch = false
			openQuote = 0
			continue
		}
		if isStartupLaunchCmdLine(ln) {
			openQuote = 0
			updateQuote(ln)
			inLaunch = openQuote != 0 || strings.HasSuffix(ln, `\`) || strings.HasSuffix(ln, ",") || strings.HasSuffix(ln, "=") ||
				strings.Contains(ln, "--allowedTools") || strings.Contains(ln, "--append-system-prompt")
			continue
		}
		if inLaunch && !startupShellErrRe.MatchString(ln) && !startupTrustPromptRe.MatchString(ln) &&
			(openQuote != 0 || startupLaunchContRe.MatchString(ln) || startupLaunchFlagsRe.MatchString(ln)) {
			updateQuote(ln)
			if openQuote == 0 && !strings.HasSuffix(ln, `\`) && !strings.HasSuffix(ln, ",") && !strings.HasSuffix(ln, "=") {
				inLaunch = false
			}
			continue
		}
		inLaunch = false
		openQuote = 0
		if startupArtLineRe.MatchString(ln) {
			continue
		}
		kept = append(kept, rl)
	}
	if len(kept) == 0 {
		return true, ""
	}
	body := strings.Join(kept, "\n")
	if _, ok := detectCLIAuthWall(body); ok {
		return false, "auth"
	}
	if screenAsks(body) || startupTrustPromptRe.MatchString(body) {
		return false, "prompt"
	}
	bootOnly = true
	for _, rl := range kept {
		ln := strings.TrimSpace(rl)
		lead := trimWorkerErrorLine(ln)
		if startupShellErrRe.MatchString(ln) ||
			(lead != "" && workerSummaryLeadRe.MatchString(lead)) ||
			(hasExplicitErrorPrefix(ln) && !startupZeroErrRe.MatchString(ln)) {
			return false, "error"
		}
		if m := startupShellPromptRe.FindStringSubmatch(ln); len(m) > 1 && strings.TrimSpace(m[1]) == "" {
			continue
		}
		if bareShellLineRe.MatchString(ln) || startupBannerLineRe.MatchString(ln) || strings.ContainsAny(ln, "\ue0b0\ue0b2\ue0b4\ue0b6") {
			continue
		}
		bootOnly = false
	}
	return bootOnly, ""
}

// streamChat wraps an agent terminal as a conversation: structured messages
// from the agent's own transcript, plus a live card with what the terminal is
// showing right now (progress, or the question it is blocked on).
func (s *Server) streamChat(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sse, ok := newSSE(w)
	if !ok {
		return
	}
	cache := map[string]*transcript{}
	var (
		tr                    *transcript
		lastLive, lastLog     string
		lastAgentLogSig       string
		lastMeta              string
		lastKind              string
		lastTranscriptWriteAt time.Time
		kind, status          = "", "shell"
		beat                  = time.Now()
		nextPoll              time.Time
		ms                    msgSync
		timer                 *time.Timer
	)
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	send := func(ev string, v any) bool {
		b, _ := json.Marshal(v)
		beat = time.Now()
		return sse.send(ev, b) == nil
	}
	flushTranscript := func() bool {
		if tr == nil {
			return true
		}
		isInitial := lastLog == ""
		if isInitial {
			tr.openTail()
			ms = msgSync{}
		}
		updated := tr.update()
		if updated && !isInitial {
			lastTranscriptWriteAt = time.Now()
		}
		if updated || isInitial {
			lastLog = "-"
			if p := ms.patch(tr); p != nil && !send("patch", p) {
				return false
			}
		}
		return true
	}
	for {
		now := time.Now()
		fullPoll := nextPoll.IsZero() || !now.Before(nextPoll)
		if !fullPoll && isStreamChatFast(status, tr, lastTranscriptWriteAt, now) {
			if !flushTranscript() {
				return
			}
		} else {
			// Flush transcript updates BEFORE periodic herdr RPCs (agent.get / pane.read)
			// so slow RPC round-trips never block streaming text delivery.
			if tr != nil && lastLog != "" {
				if !flushTranscript() {
					return
				}
			}
			prevStatus := status
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			var info struct {
				Agent agentDetail `json:"agent"`
			}
			err := s.herdr.Call(ctx, "agent.get", map[string]any{"target": id}, &info)
			kind, status = "", "shell"
			agentName := ""
			if err == nil && info.Agent.Agent != nil {
				kind, status = *info.Agent.Agent, info.Agent.Status
				agentName = deref(info.Agent.Name)
				lastKind = kind
				// herdr says "idle" while a startup dialog is up (Codex's hooks
				// review, a folder trust); the header already shows it as needing
				// you, and the card with its choices belongs here too.
				if status == "idle" && s.herdr.idleButAsking(ctx, id) {
					status = "blocked"
				}
				if s.sup != nil && (status == "idle" || status == "done" || status == "unknown") {
					if ov, ok := s.sup.workerStatusOverrideForPane(id); ok {
						status = ov.Status
					}
				}
			} else if err == nil {
				if knownKind, knownStatus, ok := s.knownAgentPane(id); ok {
					kind, status = knownKind, knownStatus
					lastKind = kind
					if status == "idle" && s.herdr.idleButAsking(ctx, id) {
						status = "blocked"
					}
				}
			} else if err != nil {
				if _, e := s.herdr.Read(ctx, id, "visible", "text", 1); e != nil {
					cancel()
					send("gone", map[string]any{"error": e.Error()})
					return
				}
				// Transient agent.get RPC failure while the pane is still alive:
				// keep the previously detected agent kind or known worker kind
				// instead of falsely downgrading meta to status:"shell".
				if lastKind != "" {
					kind, status = lastKind, "working"
				} else if knownKind, knownStatus, ok := s.knownAgentPane(id); ok {
					kind, status = knownKind, knownStatus
					lastKind = kind
				}
			}
			if isStreamChatFastStatus(prevStatus) && !isStreamChatFastStatus(status) && tr != nil {
				lastTranscriptWriteAt = time.Now()
			}

			if err == nil && info.Agent.Agent != nil && kind != "" {
				if next := s.transcriptFor(id, id, info.Agent, cache); next != tr && next != nil {
					hadPrev := tr != nil
					tr, lastLog, lastAgentLogSig = next, "", ""
					lastTranscriptWriteAt = time.Time{}
					if hadPrev && !send("reset", map[string]any{}) {
						cancel()
						return
					}
				}
			}
			meta := kind + "|" + status + "|" + boolStr(tr != nil)
			if meta != lastMeta {
				lastMeta = meta
				if !send("meta", map[string]any{"kind": kind, "status": status, "structured": tr != nil}) {
					cancel()
					return
				}
			}
			if tr != nil {
				if !flushTranscript() {
					cancel()
					return
				}
			} else if kind != "" {
				// Known agent/worker without a structured transcript yet: classify
				// startup alerts server-side and emit structured status only — never
				// stream raw terminal text into the chat conversation feed.
				if res, e := s.herdr.Read(ctx, id, "recent_unwrapped", "text", 400); e == nil {
					bootOnly, alert := classifyStartupLog(res.Text)
					sig := boolStr(bootOnly) + "|" + alert
					if sig != lastAgentLogSig {
						lastAgentLogSig = sig
						payload := map[string]any{"text": ""}
						if bootOnly {
							payload["boot_only"] = true
						}
						if alert != "" {
							payload["alert"] = alert
						}
						if !send("log", payload) {
							cancel()
							return
						}
					}
				}
			} else if res, e := s.herdr.Read(ctx, id, "recent_unwrapped", "text", 400); e == nil && res.Text != lastLog {
				// Plain shell pane: keep raw terminal log fallback unchanged.
				lastLog = res.Text
				bootOnly, alert := classifyStartupLog(res.Text)
				payload := map[string]any{"text": res.Text}
				if bootOnly {
					payload["boot_only"] = true
				}
				if alert != "" {
					payload["alert"] = alert
				}
				if !send("log", payload) {
					cancel()
					return
				}
			}

			// Live card: progress while working, the question while blocked.
			live := map[string]any{"status": status}
			if status == "blocked" {
				pollNow := time.Now()
				if s.sup != nil {
					pollNow = s.sup.now()
				}
				if s.sup != nil && s.sup.isPaneAskSilenced(id, agentName, pollNow) {
					live["ask_silenced"] = true
					live["asking"] = false
				} else if res, e := s.herdr.Read(ctx, id, "detection", "text", 0); e == nil {
					if screenAsks(res.Text) {
						live["asking"] = true
						live["approval"] = parseApproval(res.Text)
					} else {
						live["asking"] = false
					}
				}
			} else if status == "working" {
				if res, e := s.herdr.Read(ctx, id, "detection", "text", 0); e == nil {
					live["tail"], live["meta"] = activityLine(res.Text)
				}
			}
			cancel()
			if b, _ := json.Marshal(live); string(b) != lastLive {
				lastLive = string(b)
				if sse.send("live", b) != nil {
					return
				}
				beat = time.Now()
			}
			nextPoll = time.Now().Add(streamChatSlowInterval)
		}

		if time.Since(beat) > 15*time.Second {
			sse.comment()
			beat = time.Now()
		}
		wait := time.Until(nextPoll)
		if isStreamChatFast(status, tr, lastTranscriptWriteAt, time.Now()) && wait > streamChatFastInterval+5*time.Millisecond {
			wait = streamChatFastInterval
		}
		if wait <= 0 {
			select {
			case <-r.Context().Done():
				return
			default:
				continue
			}
		}
		if timer == nil {
			timer = time.NewTimer(wait)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(wait)
		}
		select {
		case <-r.Context().Done():
			return
		case <-timer.C:
		}
	}
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// lastMessage returns the agent's latest reply (or its screen), for the hub's
// worker summaries. When since_ms or after_turn is supplied, only assistant
// messages produced after that baseline are returned (and old terminal screen
// lines are never substituted for missing new output).
func (s *Server) lastMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var base workerTurnBaseline
	if rawSince := strings.TrimSpace(r.URL.Query().Get("since_ms")); rawSince != "" {
		if ms, err := strconv.ParseInt(rawSince, 10, 64); err == nil && ms > 0 {
			base.deliveredAt = time.UnixMilli(ms)
		}
	}
	if afterTurn := strings.TrimSpace(r.URL.Query().Get("after_turn")); afterTurn != "" {
		base.lastTurnID = afterTurn
	}
	if rawLastAt := strings.TrimSpace(r.URL.Query().Get("after_ms")); rawLastAt != "" {
		if ms, err := strconv.ParseInt(rawLastAt, 10, 64); err == nil && ms > 0 {
			base.lastAssistantAt = ms
		}
	}

	var info struct {
		Agent agentDetail `json:"agent"`
	}
	if s.herdr.Call(r.Context(), "agent.get", map[string]any{"target": id}, &info) == nil {
		if info.Agent.Session == nil {
			if hint := strings.TrimSpace(r.URL.Query().Get("session")); hint != "" && !strings.ContainsAny(hint, "/*?[") {
				info.Agent.Session = &struct {
					Kind  string `json:"kind"`
					Value string `json:"value"`
				}{Kind: "id", Value: hint}
			}
		}
		if tr := s.transcriptFor("last:"+id, id, info.Agent, map[string]*transcript{}); tr != nil {
			tr.update()
			msgs := tr.view()
			if text, turnID, startedAt, ok := selectAssistantAfterBaseline(msgs, base); ok {
				writeJSON(w, 200, map[string]any{
					"text":       text,
					"turn_id":    turnID,
					"started_at": startedAt,
				})
				return
			}
			if base.active() {
				writeJSON(w, 200, map[string]any{"text": "", "stale": true})
				return
			}
		}
	}
	if base.active() {
		writeJSON(w, 200, map[string]any{"text": "", "stale": true})
		return
	}
	if res, err := s.herdr.Read(r.Context(), id, "detection", "text", 0); err == nil {
		writeJSON(w, 200, map[string]any{"text": tailLines(res.Text, 14)})
		return
	}
	writeJSON(w, 404, map[string]any{"error": "pane not found"})
}

// paneAsk: the dialog a pane is showing, if any, so it can be answered from
// Collie's conversation without opening the pane.
func (s *Server) paneAsk(w http.ResponseWriter, r *http.Request) {
	res, err := s.herdr.Read(r.Context(), r.PathValue("id"), "detection", "text", 0)
	if err != nil {
		fail(w, err)
		return
	}
	if !screenAsks(res.Text) {
		writeJSON(w, 200, map[string]any{"asking": false})
		return
	}
	writeJSON(w, 200, map[string]any{"asking": true, "approval": parseApproval(res.Text)})
}

// askOf turns a question to the human into an ask item: Claude's
// AskUserQuestion, or the Claude app's end-of-turn box (its wrap_up tool,
// whose buttons just send their label back as the human's reply).
func askOf(name string, raw json.RawMessage) *Message {
	switch {
	case name == "AskUserQuestion":
		var in struct {
			Questions []struct {
				Question string `json:"question"`
				Header   string `json:"header"`
				Options  []struct {
					Label string `json:"label"`
				} `json:"options"`
			} `json:"questions"`
		}
		if json.Unmarshal(raw, &in) != nil || len(in.Questions) == 0 {
			return nil
		}
		m := &Message{Kind: "ask", Name: name}
		var qs []string
		for _, q := range in.Questions {
			qs = append(qs, q.Question)
		}
		m.Text = strings.Join(qs, "\n")
		if len(in.Questions) == 1 {
			for _, o := range in.Questions[0].Options {
				m.Options = append(m.Options, o.Label)
			}
		}
		return m
	case strings.HasSuffix(name, "__wrap_up"):
		var in struct {
			Recap   string `json:"recap"`
			Ask     string `json:"ask"`
			Actions []struct {
				Label  string `json:"label"`
				Action string `json:"action"`
			} `json:"actions"`
		}
		if json.Unmarshal(raw, &in) != nil || (in.Ask == "" && in.Recap == "") {
			return nil
		}
		if in.Ask == "" {
			return &Message{Kind: "ask", Name: "recap", Input: in.Recap} // where the turn left things
		}
		m := &Message{Kind: "ask", Name: "wrap_up", Text: in.Ask, Input: in.Recap}
		for _, a := range in.Actions {
			if a.Action == "" && a.Label != "" {
				m.Options = append(m.Options, a.Label)
			}
		}
		return m
	}
	return nil
}

// promptText reads a queued prompt: a string, or blocks of text and images.
func promptText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type   string      `json:"type"`
		Text   string      `json:"text"`
		Source imageSource `json:"source"`
	}
	json.Unmarshal(raw, &blocks)
	var out []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if bt := unwrapPastedContent(b.Text); !noise(bt) {
				out = append(out, bt)
			}
		case "image":
			out = append(out, imageToken(b.Source))
		}
	}
	return strings.Join(out, "\n")
}
