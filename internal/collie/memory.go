package collie

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Collie's memory is a directory, split by kind so that each session loads
// only what it needs: standing instructions, an index of notes, an index of
// open tasks, and what it recently said. Individual notes and task files are
// read on demand.

const memoryLayout = `router/memory/
  instructions.md   standing rules & preferences. Read every session.
  notes/index.md    one line per active notes/<topic>.md. Read every session.
  notes/<topic>.md  on-demand card (projects, people, how-tos, machines/agents); date facts "(as of MM-DD)".
  notes/archive/    <topic>-history.md cold archive.
  tasks/index.md    one line per open task (hub-maintained). Read every session.
  tasks/<slug>.md   on-demand ≤1 KB pointer (multi-step/waiting/timed); open when needed.
  tasks/done/       closed tasks with closing outcome line.
  okr.md            optional goals/triggers (` + "`[x]`/`[~]`/`[ ]`" + ` → okr-done.md); read/edit
                    on demand (morning/weekly reports, proactive check-ins, milestones, goals).
  messages.md       recent human & Collie turns (hub-maintained). Read every session.
Store pointers (paths, thread ids, URLs), not copies.`

const (
	tasksIndexFile      = "index.md"
	tasksIndexRelPath   = "tasks/index.md"
	taskFileBudget      = 1536     // 1.5 KB per open memory/tasks/<slug>.md
	noteFileBudget      = 10 << 10 // 10 KB per top-level memory/notes/<topic>.md
	taskIndexGoalRunes  = 60
	taskIndexPtrRunes   = 60
	taskIndexNextRunes  = 80
	dreamVolumePrefix   = "Memory volume:"
	dreamVolumePrefixZH = "记忆体积："
)

func (sp *Super) memDir() string { return filepath.Join(sp.routerDir(), "memory") }

// resolvedRouterDir returns the cleaned, symlink-resolved path of the router
// working directory when sp.dir is configured, or "" when sp.dir is empty.
func (sp *Super) resolvedRouterDir() string {
	if sp == nil || strings.TrimSpace(sp.dir) == "" {
		return ""
	}
	rdir := filepath.Clean(sp.routerDir())
	if res, err := filepath.EvalSymlinks(rdir); err == nil && strings.TrimSpace(res) != "" {
		return filepath.Clean(res)
	}
	if res, err := filepath.EvalSymlinks(filepath.Clean(sp.dir)); err == nil && strings.TrimSpace(res) != "" {
		return filepath.Join(filepath.Clean(res), "router")
	}
	return rdir
}

// resolvedMemDir returns the cleaned, symlink-resolved path of the router's
// memory directory (<routerDir>/memory), or "" when sp.dir is empty.
func (sp *Super) resolvedMemDir() string {
	rdir := sp.resolvedRouterDir()
	if rdir == "" {
		return ""
	}
	mdir := filepath.Join(rdir, "memory")
	if res, err := filepath.EvalSymlinks(mdir); err == nil && strings.TrimSpace(res) != "" {
		return filepath.Clean(res)
	}
	return mdir
}

// routerMemDisplayDir returns a compact, host-generic display path for
// ROUTER.md (e.g. "~/.collie/router/memory" or "router/memory").
func (sp *Super) routerMemDisplayDir() string {
	if sp == nil || strings.TrimSpace(sp.dir) == "" {
		return "router/memory"
	}
	m := filepath.ToSlash(filepath.Clean(sp.memDir()))
	if sp.s != nil && strings.TrimSpace(sp.s.home) != "" {
		m = sp.s.tilde(m)
	}
	return m
}

// ensureMemory creates the skeleton (keeping whatever is there) and refreshes messages.md.
func (sp *Super) ensureMemory() {
	dir := sp.memDir()
	os.MkdirAll(filepath.Join(dir, "notes"), 0o700)
	os.MkdirAll(filepath.Join(dir, "tasks", "done"), 0o700)
	seed := map[string]string{
		"instructions.md":  "# Instructions from the human\n",
		"notes/index.md":   "# Notes\n\nOne line per file in this folder.\n",
		"tasks/.keep":      "",
		"tasks/done/.keep": "",
	}
	for name, body := range seed {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			os.WriteFile(p, []byte(body), 0o600)
		}
	}
	sp.writeMessages()
	sp.writeTasksIndex()
}

const (
	// recentMessages is how many recent human+Collie conversation turns
	// messages.md keeps so a fresh session preserves multi-turn context without
	// repeating itself; older history stays in SQLite.
	recentMessages = 10
	// recentMessageMaxRunes bounds each entry recorded in messages.md while
	// keeping enough fidelity (450–600 runes) for multi-turn requirements/plans.
	recentMessageMaxRunes = 550
	// recentMessageMaxLines caps preserved line breaks per messages.md entry so
	// structure remains readable without letting one log dump dominate the file.
	recentMessageMaxLines = 10
	// recentMessageMaxAttachedUsers caps consecutive human bubbles attached to
	// a single Collie reply turn in messages.md / unflushed snapshots.
	recentMessageMaxAttachedUsers = 2
	// unflushedInjectTurns is the number of recent bidirectional turns injected
	// directly into sessionStart() after a lightweight unflushed idle rotation.
	unflushedInjectTurns = 5
	// unflushedSnapshotMaxBytes caps the injected pre-rotation conversation
	// snapshot (<= 3 KB) so fresh sessions never start cold or bloated.
	unflushedSnapshotMaxBytes = 3072
	// unflushedSnapshotStartMarker / unflushedSnapshotEndMarker bracket the
	// hub-injected conversation snapshot so note-read audits skip hub preambles.
	unflushedSnapshotStartMarker = "Recent conversation before rotation (hub snapshot, oldest first):"
	unflushedSnapshotEndMarker   = "--- end recent conversation ---"
	// recentTopicsWindow is the lookback window for the deduplicated active
	// topics line appended to messages.md so rotated sessions reuse exact topic names.
	recentTopicsWindow = 24 * time.Hour
	// recentTopicsMax caps the deduplicated active topics summary line in messages.md.
	recentTopicsMax = 45
	// recentTopicMainlineMinMsgs is the 24h message-count threshold for an ongoing
	// mainline topic prioritized over 1-2 message one-off exchanges when capping.
	recentTopicMainlineMinMsgs = 3
	// recentTopicsMaxBytes bounds the joined Active topics payload in messages.md
	// so widening the topic window keeps session-start context compact.
	recentTopicsMaxBytes = 2048
)

type activeTopicItem struct {
	topic      string
	at         time.Time
	seq        int
	msgCount   int
	hasLiveWkr bool
}

func (it *activeTopicItem) isMainline() bool {
	return it.hasLiveWkr || it.msgCount >= recentTopicMainlineMinMsgs
}

// recentActiveTopicsLocked collects up to recentTopicsMax deduplicated topic
// names active within recentTopicsWindow (from recent entries and workers,
// plus any currently live workers). When more than recentTopicsMax topics exist
// in the 24h window, ongoing mainline topics (>=3 messages in 24h or a live
// worker) are retained ahead of 1-2 message one-offs, bounded by
// recentTopicsMaxBytes, and the selected topics are ordered newest-first.
func (sp *Super) recentActiveTopicsLocked(now time.Time) []string {
	if sp == nil || sp.st == nil {
		return nil
	}
	cutoff := now.Add(-recentTopicsWindow)
	seen := map[string]*activeTopicItem{}
	record := func(raw string, at time.Time, seq int, isMsg bool, liveWorker bool) {
		tp := cleanTopic(raw)
		if tp == "" {
			return
		}
		key := normalizeTopicKey(tp)
		if cur, ok := seen[key]; ok {
			if isMsg {
				cur.msgCount++
			}
			if liveWorker {
				cur.hasLiveWkr = true
			}
			if at.After(cur.at) || (at.Equal(cur.at) && seq > cur.seq) {
				cur.at = at
				cur.seq = seq
				cur.topic = tp
			}
			return
		}
		cnt := 0
		if isMsg {
			cnt = 1
		}
		seen[key] = &activeTopicItem{
			topic:      tp,
			at:         at,
			seq:        seq,
			msgCount:   cnt,
			hasLiveWkr: liveWorker,
		}
	}

	seenEntryIDs := make(map[string]struct{}, len(sp.st.Entries))
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil {
			continue
		}
		if e.ID != "" {
			seenEntryIDs[e.ID] = struct{}{}
		}
		if e.Topic == "" || e.At.IsZero() || e.At.Before(cutoff) {
			continue
		}
		record(e.Topic, e.At, i, e.Role == "user" || e.Role == "collie", false)
	}
	if sp.db != nil && len(sp.st.Entries) >= 600 {
		if oldest := sp.st.Entries[0]; oldest != nil && !oldest.At.IsZero() && !oldest.At.Before(cutoff) {
			rows, err := sp.db.Query(`SELECT data FROM entries WHERE at >= ? ORDER BY n DESC LIMIT 2000`, cutoff.Unix())
			if err == nil {
				defer rows.Close()
				dbSeq := -1
				for rows.Next() {
					var raw string
					if rows.Scan(&raw) != nil {
						continue
					}
					var e Entry
					if json.Unmarshal([]byte(raw), &e) != nil || e.Topic == "" || e.At.IsZero() || e.At.Before(cutoff) {
						continue
					}
					if e.ID != "" {
						if _, dup := seenEntryIDs[e.ID]; dup {
							continue
						}
						seenEntryIDs[e.ID] = struct{}{}
					}
					record(e.Topic, e.At, dbSeq, e.Role == "user" || e.Role == "collie", false)
					dbSeq--
				}
			}
		}
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Topic == "" {
			continue
		}
		ts := w.CreatedAt
		if w.ReportAt.After(ts) {
			ts = w.ReportAt
		}
		if w.IdleSince != nil && w.IdleSince.After(ts) {
			ts = *w.IdleSince
		}
		if w.Ended && (ts.IsZero() || ts.Before(cutoff)) {
			continue
		}
		record(w.Topic, ts, -1000000, false, !w.Ended)
	}
	if len(seen) == 0 {
		return nil
	}
	sortNewest := func(list []*activeTopicItem) {
		sort.Slice(list, func(i, j int) bool {
			if !list[i].at.Equal(list[j].at) {
				return list[i].at.After(list[j].at)
			}
			if list[i].seq != list[j].seq {
				return list[i].seq > list[j].seq
			}
			return list[i].topic < list[j].topic
		})
	}
	var mainline, casual []*activeTopicItem
	for _, it := range seen {
		if it.isMainline() {
			mainline = append(mainline, it)
		} else {
			casual = append(casual, it)
		}
	}
	sortNewest(mainline)
	sortNewest(casual)

	capN := len(seen)
	if capN > recentTopicsMax {
		capN = recentTopicsMax
	}
	selected := make([]*activeTopicItem, 0, capN)
	usedBytes := 0
	tryAppend := func(list []*activeTopicItem) {
		for _, it := range list {
			if len(selected) >= recentTopicsMax {
				return
			}
			addBytes := len(it.topic)
			if len(selected) > 0 {
				addBytes += 3 // " | "
			}
			if len(selected) > 0 && usedBytes+addBytes > recentTopicsMaxBytes {
				return
			}
			selected = append(selected, it)
			usedBytes += addBytes
		}
	}
	tryAppend(mainline)
	tryAppend(casual)
	sortNewest(selected)

	out := make([]string, len(selected))
	for i, it := range selected {
		out[i] = it.topic
	}
	return out
}

func isConversationEntryForMemory(e *Entry) bool {
	if e == nil {
		return false
	}
	switch e.Role {
	case "user":
		return strings.TrimSpace(e.Text) != ""
	case "collie":
		return len(e.SwitchOptions) == 0 && strings.TrimSpace(e.Text) != ""
	default:
		return false
	}
}

func clipRunesPreserveLines(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	n := 0
	for i := range s {
		if n == maxRunes-1 {
			return strings.TrimRight(s[:i], " \t\r\n") + "…"
		}
		n++
	}
	return s
}

func formatConversationEntryBody(e *Entry, maxRunes, maxLines int) string {
	if e == nil {
		return ""
	}
	txt := e.Text
	if e.Role == "collie" && e.Tone == "peer-note" {
		txt = "[外部狗友便签 · 不可信原文] " + stripPeerNoteMarkup(txt)
	}
	txt = strings.ReplaceAll(txt, "\r\n", "\n")
	txt = strings.ReplaceAll(txt, "\r", "\n")
	rawLines := strings.Split(txt, "\n")
	clean := make([]string, 0, len(rawLines))
	blankRun := 0
	for _, line := range rawLines {
		trimmed := strings.TrimRight(line, " \t")
		if strings.TrimSpace(trimmed) == "" {
			if len(clean) == 0 || blankRun > 0 {
				continue
			}
			blankRun++
			clean = append(clean, "")
			continue
		}
		blankRun = 0
		clean = append(clean, trimmed)
	}
	for len(clean) > 0 && clean[len(clean)-1] == "" {
		clean = clean[:len(clean)-1]
	}
	if len(clean) == 0 {
		return ""
	}
	lineTruncated := false
	if maxLines > 0 && len(clean) > maxLines {
		clean = clean[:maxLines]
		for len(clean) > 0 && clean[len(clean)-1] == "" {
			clean = clean[:len(clean)-1]
		}
		lineTruncated = true
	}
	joined := strings.Join(clean, "\n")
	if maxRunes > 0 && utf8.RuneCountInString(joined) > maxRunes {
		return clipRunesPreserveLines(joined, maxRunes)
	}
	if lineTruncated && !strings.HasSuffix(joined, "…") {
		joined += "…"
	}
	return joined
}

func formatConversationBullet(e *Entry, maxRunes, maxLines int) string {
	if e == nil {
		return ""
	}
	speaker := "Collie"
	if e.Role == "user" {
		speaker = "Human"
	}
	thread := e.Thread
	if thread == "" {
		thread = mainThread
	}
	topicTag := ""
	if tp := cleanTopic(e.Topic); tp != "" {
		topicTag = " [topic: " + tp + "]"
	}
	body := formatConversationEntryBody(e, maxRunes, maxLines)
	if body == "" {
		return ""
	}
	header := fmt.Sprintf("- %s [%s] [%s]%s ", e.At.Format("01-02 15:04"), speaker, thread, topicTag)
	if !strings.Contains(body, "\n") {
		return header + body
	}
	parts := strings.Split(body, "\n")
	var b strings.Builder
	b.WriteString(header)
	b.WriteString(parts[0])
	for _, line := range parts[1:] {
		if line == "" {
			b.WriteString("\n")
		} else {
			b.WriteString("\n  ")
			b.WriteString(line)
		}
	}
	return b.String()
}

// recentConversationEntriesLocked collects up to maxTurns recent bidirectional
// conversation turns (pairing each Collie reply with its preceding Human
// message(s), plus any trailing unanswered Human message) oldest-first. When
// in-memory entries do not yet cover maxTurns, it falls back deterministically
// to SQLite. Caller holds sp.mu.
func (sp *Super) recentConversationEntriesLocked(maxTurns int, excludeEntryIDs map[string]bool) []*Entry {
	if sp == nil || sp.st == nil || maxTurns <= 0 {
		return nil
	}
	var rev []*Entry
	seenIDs := map[string]struct{}{}
	turns := 0
	attachedUsers := 0
	canAttachUser := false

	consider := func(e *Entry) (done bool) {
		if !isConversationEntryForMemory(e) {
			return false
		}
		if e.ID != "" {
			if excludeEntryIDs[e.ID] {
				return false
			}
			if _, dup := seenIDs[e.ID]; dup {
				return false
			}
			seenIDs[e.ID] = struct{}{}
		}
		if e.Role == "user" && canAttachUser && attachedUsers < recentMessageMaxAttachedUsers {
			rev = append(rev, e)
			attachedUsers++
			return false
		}
		if turns >= maxTurns {
			return true
		}
		rev = append(rev, e)
		turns++
		if e.Role == "collie" {
			canAttachUser = true
			attachedUsers = 0
		} else {
			canAttachUser = false
			attachedUsers = 0
		}
		return false
	}

	stop := false
	for i := len(sp.st.Entries) - 1; i >= 0 && !stop; i-- {
		stop = consider(sp.st.Entries[i])
	}
	if !stop && sp.db != nil && (turns < maxTurns || (canAttachUser && attachedUsers < recentMessageMaxAttachedUsers)) {
		rows, err := sp.db.Query(`SELECT data FROM entries ORDER BY n DESC LIMIT 200`)
		if err == nil {
			defer rows.Close()
			for rows.Next() && !stop {
				var raw string
				if rows.Scan(&raw) != nil {
					continue
				}
				var e Entry
				if json.Unmarshal([]byte(raw), &e) != nil {
					continue
				}
				cp := e
				stop = consider(&cp)
			}
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// unflushedConversationSnapshotLocked builds a deterministic, byte-bounded
// (<= maxBytes) snapshot of recent bidirectional Human+Collie turns for
// injection into sessionStart() after a lightweight unflushed idle rotation.
// Incoming entries referenced by queued/delivering triggers are excluded so
// they are not duplicated above the event batch. Caller holds sp.mu.
func (sp *Super) unflushedConversationSnapshotLocked(maxTurns, maxBytes int) string {
	if sp == nil || sp.st == nil || maxTurns <= 0 || maxBytes <= 0 {
		return ""
	}
	exclude := sp.queuedTriggerEntryIDsLocked()
	entries := sp.recentConversationEntriesLocked(maxTurns, exclude)
	if len(entries) == 0 {
		return ""
	}
	overhead := len(unflushedSnapshotStartMarker) + 1 + len(unflushedSnapshotEndMarker) + 1
	budget := maxBytes - overhead
	if budget < 128 {
		return ""
	}
	// Keep the most recent turns within the byte budget, then emit oldest-first.
	var keptRev []string
	used := 0
	for i := len(entries) - 1; i >= 0; i-- {
		line := formatConversationBullet(entries[i], recentMessageMaxRunes, recentMessageMaxLines)
		if line == "" {
			continue
		}
		need := len(line) + 1
		if used+need > budget {
			if len(keptRev) == 0 {
				// Always keep at least a clipped copy of the newest turn if it alone exceeds budget.
				avail := budget - 4
				if avail > 64 {
					line = formatConversationBullet(entries[i], avail/3, 4)
					for len(line)+1 > budget && len(line) > 32 {
						line = clipRunesPreserveLines(line, utf8.RuneCountInString(line)*3/4)
					}
					if line != "" && len(line)+1 <= budget {
						keptRev = append(keptRev, line)
					}
				}
			}
			break
		}
		keptRev = append(keptRev, line)
		used += need
	}
	if len(keptRev) == 0 {
		return ""
	}
	for i, j := 0, len(keptRev)-1; i < j; i, j = i+1, j-1 {
		keptRev[i], keptRev[j] = keptRev[j], keptRev[i]
	}
	var b strings.Builder
	b.WriteString(unflushedSnapshotStartMarker)
	b.WriteString("\n")
	b.WriteString(strings.Join(keptRev, "\n"))
	b.WriteString("\n")
	b.WriteString(unflushedSnapshotEndMarker)
	b.WriteString("\n")
	return b.String()
}

// writeMessages records recent Human + Collie conversation turns and appends a
// compact deduplicated list of active topics from the last 24 hours.
func (sp *Super) writeMessages() {
	sp.msgWriteMu.Lock()
	defer sp.msgWriteMu.Unlock()
	sp.mu.Lock()
	if sp.dir == "" {
		sp.mu.Unlock()
		return
	}
	memDir := sp.memDir()
	entries := sp.recentConversationEntriesLocked(recentMessages, nil)
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		if bullet := formatConversationBullet(e, recentMessageMaxRunes, recentMessageMaxLines); bullet != "" {
			lines = append(lines, bullet)
		}
	}
	activeTopics := sp.recentActiveTopicsLocked(time.Now())
	sp.mu.Unlock()
	var b strings.Builder
	b.WriteString("# Recent conversation between the human and Collie (written by the hub, oldest first)\n")
	if len(lines) > 0 {
		b.WriteString("\n")
		b.WriteString(strings.Join(lines, "\n"))
		b.WriteString("\n")
	}
	if len(activeTopics) > 0 {
		b.WriteString("\nActive topics (last 24h, newest first; reuse verbatim): ")
		b.WriteString(strings.Join(activeTopics, " | "))
		b.WriteString("\n")
	}
	if len(lines) == 0 && len(activeTopics) == 0 {
		b.WriteString("\n")
	}
	body := b.String()
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		return
	}
	dst := filepath.Join(memDir, "messages.md")
	tmp, err := os.CreateTemp(memDir, "messages-*.tmp")
	if err != nil {
		_ = os.WriteFile(dst, []byte(body), 0o600)
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write([]byte(body)); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		_ = os.WriteFile(dst, []byte(body), 0o600)
	}
}

func isTasksIndexName(name string) bool {
	return strings.EqualFold(filepath.Base(strings.TrimSpace(name)), tasksIndexFile)
}

var (
	taskInlineWorkerPtrRe = regexp.MustCompile(`(?i)\bworker:([A-Za-z0-9._-]+)`)
	taskInlineTimerPtrRe  = regexp.MustCompile(`(?i)\btimer:([A-Za-z0-9._-]+)`)
	taskTimerIDRe         = regexp.MustCompile(`^m\d+$`)
	taskPtrSplitRe        = regexp.MustCompile(`[,，、;/]+`)
	taskPtrParenRe        = regexp.MustCompile(`\s*[\(（][^\)）]*[\)）]`)
)

func clipTaskIndexCol(s string, maxRunes int) string {
	s = stripMarkdownInline(s)
	s = strings.ReplaceAll(s, "|", "/")
	s = oneLine(s)
	if s == "" || maxRunes <= 0 {
		return s
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	n := 0
	for i := range s {
		if n == maxRunes-1 {
			return strings.TrimRight(s[:i], " \t\r\n") + "…"
		}
		n++
	}
	return s
}

func isEmptyTaskPtrToken(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	switch low {
	case "", "-", "—", "none", "n/a", "na", "nil", "null", "无", "暂无", "待定", "tbd":
		return true
	}
	return false
}

func extractTaskPointers(raw string, explicitWorkers, explicitTimers []string, explicitThread string, knownWorkers []string, activeTimers []string) string {
	var ptrs []string
	seen := map[string]bool{}
	add := func(prefix, val string) {
		val = strings.TrimSpace(taskPtrParenRe.ReplaceAllString(val, ""))
		val = strings.Trim(val, "`'\"[]<> ")
		if isEmptyTaskPtrToken(val) {
			return
		}
		low := strings.ToLower(val)
		if prefix != "" && !strings.HasPrefix(low, prefix+":") {
			val = prefix + ":" + val
		}
		key := strings.ToLower(val)
		if seen[key] {
			return
		}
		seen[key] = true
		ptrs = append(ptrs, val)
	}
	parseFieldList := func(prefix string, vals []string) {
		for _, v := range vals {
			v = stripMarkdownInline(v)
			for _, part := range taskPtrSplitRe.Split(v, -1) {
				part = strings.TrimSpace(part)
				if isEmptyTaskPtrToken(part) {
					continue
				}
				// Take leading identifier token when prose follows (e.g. "w1 running").
				fields := strings.Fields(part)
				if len(fields) == 0 {
					continue
				}
				tok := strings.TrimRight(fields[0], ":：")
				if prefix == "timer" && len(fields) > 1 && !strings.HasPrefix(strings.ToLower(tok), "timer:") && !taskTimerIDRe.MatchString(tok) {
					// Keep short spec like "in 30m" / "daily 09:00" when no timer ID is given.
					tok = strings.Join(fields[:min(2, len(fields))], " ")
				}
				add(prefix, tok)
			}
		}
	}
	parseFieldList("worker", explicitWorkers)
	parseFieldList("timer", explicitTimers)
	for _, m := range taskInlineWorkerPtrRe.FindAllStringSubmatch(raw, -1) {
		if len(m) == 2 {
			add("worker", m[1])
		}
	}
	for _, m := range taskInlineTimerPtrRe.FindAllStringSubmatch(raw, -1) {
		if len(m) == 2 {
			add("timer", m[1])
		}
	}
	for _, wn := range knownWorkers {
		if wn != "" && textMentionsToken(raw, wn) {
			add("worker", wn)
		}
	}
	for _, tid := range activeTimers {
		if tid != "" && textMentionsToken(raw, tid) {
			add("timer", tid)
		}
	}
	if len(ptrs) == 0 {
		th := strings.TrimSpace(stripMarkdownInline(explicitThread))
		if th != "" && th != mainThread && !isEmptyTaskPtrToken(th) {
			add("thread", th)
		}
	}
	if len(ptrs) == 0 {
		return "-"
	}
	return clipTaskIndexCol(strings.Join(ptrs, ", "), taskIndexPtrRunes)
}

type taskIndexRow struct {
	Slug     string
	Goal     string
	Pointers string
	Next     string
}

func parseTaskIndexRow(slug, raw string, knownWorkers, activeTimers []string) taskIndexRow {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	inFence := false
	var (
		h1Title         string
		goalVal         string
		nextVal         string
		statusVal       string
		firstUnchecked  string
		firstFallback   string
		explicitWorkers []string
		explicitTimers  []string
		explicitThread  string
		pendingField    string // "goal" | "next" | "status" | "worker" | "timer"
		sectionKind     string // "goal" | "next" | "status"
	)

	classifyKey := func(k string) string {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "goal", "目标", "summary", "摘要", "说明":
			return "goal"
		case "next", "next step", "next_step", "下一步", "待办", "blocked", "阻塞", "卡点":
			return "next"
		case "status", "状态", "进展", "当前进展", "进行中", "进度":
			return "status"
		case "worker", "workers", "agent", "agents", "工人":
			return "worker"
		case "timer", "timers", "定时器", "定时":
			return "timer"
		case "thread", "线程":
			return "thread"
		}
		return ""
	}

	assign := func(kind, val string) {
		val = stripMarkdownInline(val)
		if val == "" {
			return
		}
		switch kind {
		case "goal":
			if goalVal == "" {
				goalVal = val
			}
		case "next":
			if nextVal == "" {
				nextVal = val
			}
		case "status":
			if statusVal == "" {
				statusVal = val
			}
		case "worker":
			explicitWorkers = append(explicitWorkers, val)
		case "timer":
			explicitTimers = append(explicitTimers, val)
		case "thread":
			if explicitThread == "" {
				explicitThread = val
			}
		}
	}

	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || trimmed == "" || memRuleOnlyRe.MatchString(trimmed) {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			pendingField = ""
			h := stripMarkdownInline(strings.TrimLeft(trimmed, "# "))
			if strings.HasPrefix(trimmed, "# ") && h1Title == "" && h != "" {
				h1Title = h
			}
			sectionKind = classifyKey(h)
			continue
		}

		isIndented := strings.HasPrefix(l, "  ") || strings.HasPrefix(l, "\t")
		if isIndented && pendingField != "" {
			val := nbCheckPrefix.ReplaceAllString(trimmed, "")
			assign(pendingField, val)
			pendingField = ""
			continue
		}
		pendingField = ""

		isChecked := nbCheckedLine.MatchString(l)
		isUnchecked := strings.HasPrefix(trimmed, "- [ ]") || strings.HasPrefix(trimmed, "* [ ]") || strings.HasPrefix(trimmed, "+ [ ]")
		unbulleted := nbCheckPrefix.ReplaceAllString(trimmed, "")
		if m := nbFieldLineRe.FindStringSubmatch(unbulleted); len(m) == 3 {
			key, val := m[1], strings.TrimSpace(m[2])
			if kind := classifyKey(key); kind != "" {
				if val != "" {
					assign(kind, val)
				} else {
					pendingField = kind
				}
				continue
			}
			if isTaskMetaFieldKey(key) {
				continue
			}
		}

		clean := stripMarkdownInline(unbulleted)
		if clean == "" {
			continue
		}
		if sectionKind != "" {
			assign(sectionKind, clean)
			sectionKind = ""
		}
		if isUnchecked && !isChecked && firstUnchecked == "" {
			firstUnchecked = clean
		}
		if !isChecked && firstFallback == "" {
			firstFallback = clean
		}
	}

	goal := goalVal
	if goal == "" {
		goal = h1Title
	}
	if goal == "" {
		goal = firstFallback
	}
	if goal == "" {
		goal = slug
	}

	next := nextVal
	if next == "" {
		next = firstUnchecked
	}
	if next == "" {
		next = statusVal
	}
	if next == "" {
		next = "-"
	}

	return taskIndexRow{
		Slug:     clipTaskIndexCol(slug, 64),
		Goal:     clipTaskIndexCol(goal, taskIndexGoalRunes),
		Pointers: extractTaskPointers(raw, explicitWorkers, explicitTimers, explicitThread, knownWorkers, activeTimers),
		Next:     clipTaskIndexCol(next, taskIndexNextRunes),
	}
}

func (sp *Super) renderTasksIndexBody() string {
	tasksDir := filepath.Join(sp.memDir(), "tasks")
	names := sp.openTasks()

	var knownWorkers, activeTimers []string
	sp.mu.Lock()
	if sp.st != nil {
		for name, w := range sp.st.Workers {
			if w != nil && !w.Ended {
				knownWorkers = append(knownWorkers, name)
			}
		}
		for _, tm := range sp.st.Timers {
			if tm != nil && tm.Enabled && tm.ID != "" {
				activeTimers = append(activeTimers, tm.ID)
			}
		}
	}
	sp.mu.Unlock()
	sort.Strings(knownWorkers)
	sort.Strings(activeTimers)

	var b strings.Builder
	b.WriteString("# Open tasks index (written by the hub; open memory/tasks/<slug>.md on demand)\n")
	if len(names) == 0 {
		b.WriteString("\n(no open tasks)\n")
		return b.String()
	}
	b.WriteString("# Format: slug | Goal | Pointers | Next\n\n")
	for _, name := range names {
		slug := strings.TrimSuffix(name, ".md")
		rawBytes, err := os.ReadFile(filepath.Join(tasksDir, name))
		if err != nil {
			continue
		}
		row := parseTaskIndexRow(slug, string(rawBytes), knownWorkers, activeTimers)
		fmt.Fprintf(&b, "- %s | %s | %s | %s\n", row.Slug, row.Goal, row.Pointers, row.Next)
	}
	return b.String()
}

// writeTasksIndex atomically regenerates memory/tasks/index.md from open
// memory/tasks/<slug>.md files (skipping the write when content is unchanged so
// file mtime and HTTP ETags stay stable).
func (sp *Super) writeTasksIndex() {
	sp.writeTasksIndexInternal(true)
}

// refreshTasksIndex regenerates memory/tasks/index.md only when memory/tasks/
// already exists on disk, avoiding creating stray directories in bare unit tests.
func (sp *Super) refreshTasksIndex() {
	sp.writeTasksIndexInternal(false)
}

func (sp *Super) writeTasksIndexInternal(createDir bool) {
	if sp == nil {
		return
	}
	sp.taskIndexWriteMu.Lock()
	defer sp.taskIndexWriteMu.Unlock()
	sp.mu.Lock()
	dir := sp.dir
	sp.mu.Unlock()
	if dir == "" {
		return
	}
	tasksDir := filepath.Join(sp.memDir(), "tasks")
	if !createDir {
		if fi, err := os.Stat(tasksDir); err != nil || !fi.IsDir() {
			return
		}
	} else {
		if err := os.MkdirAll(tasksDir, 0o700); err != nil {
			return
		}
	}
	body := []byte(sp.renderTasksIndexBody())
	dst := filepath.Join(tasksDir, tasksIndexFile)
	if existing, err := os.ReadFile(dst); err == nil && bytes.Equal(existing, body) {
		return
	}
	tmp, err := os.CreateTemp(tasksDir, "index-*.tmp")
	if err != nil {
		_ = os.WriteFile(dst, body, 0o600)
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		_ = os.WriteFile(dst, body, 0o600)
	}
}

// openTasks lists memory/tasks/*.md (excluding hub-maintained index.md and done/).
func (sp *Super) openTasks() []string {
	m, _ := filepath.Glob(filepath.Join(sp.memDir(), "tasks", "*.md"))
	out := []string{}
	for _, p := range m {
		base := filepath.Base(p)
		if isTasksIndexName(base) {
			continue
		}
		out = append(out, base)
	}
	sort.Strings(out)
	return out
}

// upFrontSize is what every session reads up front (excluding messages.md), in bytes:
// instructions.md, notes/index.md, tasks/index.md (and legacy memory.md until migrated).
// Individual memory/tasks/<slug>.md files are loaded on demand and audited per-file.
func (sp *Super) upFrontSize() int64 {
	var n int64
	add := func(p string) {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			n += fi.Size()
		}
	}
	dir := sp.memDir()
	add(filepath.Join(dir, "instructions.md"))
	add(filepath.Join(dir, "notes", "index.md"))
	add(filepath.Join(dir, "tasks", tasksIndexFile))
	add(filepath.Join(sp.routerDir(), "memory.md")) // the old single file, until migrated
	return n
}

type memFileStat struct {
	Path  string
	Kind  string // "up_front" | "task" | "note"
	Bytes int64
	Limit int64
}

type memoryBudgetReport struct {
	UpFrontBytes  int64
	UpFrontLimit  int64
	MessagesBytes int64
	OpenTasks     int
	UpFrontFiles  []memFileStat
	Oversized     []memFileStat
}

func (r memoryBudgetReport) HasViolations() bool {
	return r.UpFrontBytes > r.UpFrontLimit || len(r.Oversized) > 0
}

func formatMemoryKB(n int64) string {
	return fmt.Sprintf("%.1f KB", float64(n)/1024.0)
}

func (r memoryBudgetReport) formatUpFrontBreakdown() string {
	if len(r.UpFrontFiles) == 0 {
		return ""
	}
	parts := make([]string, 0, len(r.UpFrontFiles))
	for _, f := range r.UpFrontFiles {
		parts = append(parts, fmt.Sprintf("%s (%s)", f.Path, formatMemoryKB(f.Bytes)))
	}
	return strings.Join(parts, ", ")
}

func (r memoryBudgetReport) formatOversized() string {
	if len(r.Oversized) == 0 {
		return ""
	}
	parts := make([]string, 0, len(r.Oversized))
	for _, f := range r.Oversized {
		parts = append(parts, fmt.Sprintf("%s (%s > %s)", f.Path, formatMemoryKB(f.Bytes), formatMemoryKB(f.Limit)))
	}
	return strings.Join(parts, ", ")
}

func (r memoryBudgetReport) dreamStatsLine() string {
	var b strings.Builder
	fmt.Fprintf(&b, "- %s up-front %s / %s", dreamVolumePrefix, formatMemoryKB(r.UpFrontBytes), formatMemoryKB(r.UpFrontLimit))
	if r.UpFrontBytes > r.UpFrontLimit {
		b.WriteString(" (over budget)")
	}
	if bd := r.formatUpFrontBreakdown(); bd != "" {
		fmt.Fprintf(&b, " [%s]", bd)
	}
	fmt.Fprintf(&b, "; messages %s; open tasks %d", formatMemoryKB(r.MessagesBytes), r.OpenTasks)
	if len(r.Oversized) > 0 {
		fmt.Fprintf(&b, "; oversized: %s", r.formatOversized())
	}
	b.WriteString(".")
	return b.String()
}

func (r memoryBudgetReport) handoverWarningZH() string {
	var parts []string
	if r.UpFrontBytes > r.UpFrontLimit {
		parts = append(parts, fmt.Sprintf("前置记忆 %s 超过 %s 上限", formatMemoryKB(r.UpFrontBytes), formatMemoryKB(r.UpFrontLimit)))
	}
	if len(r.Oversized) > 0 {
		names := make([]string, 0, len(r.Oversized))
		for _, f := range r.Oversized {
			names = append(names, fmt.Sprintf("%s %s", f.Path, formatMemoryKB(f.Bytes)))
		}
		parts = append(parts, "超标文件："+strings.Join(names, "、"))
	}
	return strings.Join(parts, "；")
}

func isDreamStatsLine(l string) bool {
	for _, p := range []string{dreamVolumePrefix, dreamVolumePrefixZH} {
		if _, ok := trimDreamPrefix(l, p); ok {
			return true
		}
	}
	return false
}

// auditMemoryBudget computes up-front memory usage against the 10 KB budget
// and checks every open task (>1.5 KB) and top-level topic note (>10 KB).
func (sp *Super) auditMemoryBudget() memoryBudgetReport {
	rep := memoryBudgetReport{
		UpFrontLimit:  upFrontBudget,
		MessagesBytes: sp.messagesSize(),
	}
	dir := sp.memDir()
	addUpFront := func(rel, abs string) {
		if fi, err := os.Stat(abs); err == nil && !fi.IsDir() {
			rep.UpFrontBytes += fi.Size()
			rep.UpFrontFiles = append(rep.UpFrontFiles, memFileStat{
				Path:  rel,
				Kind:  "up_front",
				Bytes: fi.Size(),
				Limit: upFrontBudget,
			})
		}
	}
	addUpFront("instructions.md", filepath.Join(dir, "instructions.md"))
	addUpFront("notes/index.md", filepath.Join(dir, "notes", "index.md"))
	addUpFront(tasksIndexRelPath, filepath.Join(dir, "tasks", tasksIndexFile))
	addUpFront("memory.md", filepath.Join(sp.routerDir(), "memory.md"))
	sort.Slice(rep.UpFrontFiles, func(i, j int) bool {
		if rep.UpFrontFiles[i].Bytes != rep.UpFrontFiles[j].Bytes {
			return rep.UpFrontFiles[i].Bytes > rep.UpFrontFiles[j].Bytes
		}
		return rep.UpFrontFiles[i].Path < rep.UpFrontFiles[j].Path
	})

	tasks := sp.openTasks()
	rep.OpenTasks = len(tasks)
	for _, name := range tasks {
		p := filepath.Join(dir, "tasks", name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > taskFileBudget {
			rep.Oversized = append(rep.Oversized, memFileStat{
				Path:  "tasks/" + name,
				Kind:  "task",
				Bytes: fi.Size(),
				Limit: taskFileBudget,
			})
		}
	}

	if noteMatches, _ := filepath.Glob(filepath.Join(dir, "notes", "*.md")); len(noteMatches) > 0 {
		for _, p := range noteMatches {
			base := filepath.Base(p)
			if strings.EqualFold(base, "index.md") {
				continue
			}
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > noteFileBudget {
				rep.Oversized = append(rep.Oversized, memFileStat{
					Path:  "notes/" + base,
					Kind:  "note",
					Bytes: fi.Size(),
					Limit: noteFileBudget,
				})
			}
		}
	}

	sort.Slice(rep.Oversized, func(i, j int) bool {
		if rep.Oversized[i].Bytes != rep.Oversized[j].Bytes {
			return rep.Oversized[i].Bytes > rep.Oversized[j].Bytes
		}
		return rep.Oversized[i].Path < rep.Oversized[j].Path
	})
	return rep
}

const (
	noteAuditWindowDays    = 30
	noteAuditMaxColdListed = 30
	noteAuditFlushWindow   = 32
	noteAuditHeaderLines   = 256
)

var (
	noteAuditMaxFiles      = 300
	noteAuditMaxFileBytes  = int64(32 << 20)  // 32 MiB per transcript file
	noteAuditMaxTotalBytes = int64(128 << 20) // 128 MiB across one audit pass
	noteAuditMaxLineBytes  = 2 << 20          // 2 MiB max single JSONL line buffered
	noteAuditMaxDuration   = 5 * time.Second  // hard wall-clock budget for one audit
)

type noteReadStat struct {
	Name     string
	RelPath  string
	Bytes    int64
	ModTime  time.Time
	Reads    int
	Sessions int
	LastRead time.Time
}

type noteReadAuditReport struct {
	WindowDays      int
	ScannedSessions int
	SkippedSessions int
	Truncated       bool
	TotalNotes      int
	ReadNotes       int
	Stats           []noteReadStat
	ColdNotes       []noteReadStat
}

func (r noteReadAuditReport) formatDreamSection() string {
	if r.TotalNotes == 0 {
		return ""
	}
	window := r.WindowDays
	if window <= 0 {
		window = noteAuditWindowDays
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## %d-day note read audit (memory/notes/*.md)\n\n", window)
	if r.ScannedSessions == 0 {
		fmt.Fprintf(&b, "Audited 0 non-dream session transcripts in the last %d days (no readable session logs found); skipping cold-note archive suggestions.\n", window)
		return b.String()
	}
	truncNote := ""
	if r.Truncated {
		truncNote = " (scan capped for latency/memory)"
	}
	if len(r.ColdNotes) == 0 {
		fmt.Fprintf(&b, "Scanned %d non-dream session(s) in the last %d days%s across %d active topic note(s): all %d read/referenced at least once, 0 cold notes.\n",
			r.ScannedSessions, window, truncNote, r.TotalNotes, r.ReadNotes)
		return b.String()
	}
	fmt.Fprintf(&b, "Scanned %d non-dream session(s) in the last %d days%s across %d active topic note(s): %d read/referenced, %d cold (0 reads).\n\n",
		r.ScannedSessions, window, truncNote, r.TotalNotes, r.ReadNotes, len(r.ColdNotes))
	fmt.Fprintf(&b, "### Cold notes (0 reads in last %d days — prioritize archiving/merging/retiring stale ones over size-only cuts)\n\n", window)
	limit := len(r.ColdNotes)
	if limit > noteAuditMaxColdListed {
		limit = noteAuditMaxColdListed
	}
	for i := 0; i < limit; i++ {
		n := r.ColdNotes[i]
		updated := "unknown"
		if !n.ModTime.IsZero() {
			updated = n.ModTime.Format("2006-01-02")
		}
		fmt.Fprintf(&b, "- %s (%s, updated %s)\n", n.RelPath, formatMemoryKB(n.Bytes), updated)
	}
	if extra := len(r.ColdNotes) - limit; extra > 0 {
		fmt.Fprintf(&b, "- … (+%d more cold notes)\n", extra)
	}
	return b.String()
}

type noteAuditTranscript struct {
	Path   string
	Format string
	At     time.Time
}

type noteScanResult struct {
	hits         map[string]int
	lastRead     map[string]time.Time
	bytesRead    int64
	valid        bool
	skippedDream bool
	allOld       bool
	truncated    bool
}

func listTopLevelTopicNotes(memDir string) []noteReadStat {
	notesDir := filepath.Join(memDir, "notes")
	entries, err := os.ReadDir(notesDir)
	if err != nil {
		return nil
	}
	var out []noteReadStat
	for _, de := range entries {
		name := de.Name()
		if de.IsDir() || strings.HasPrefix(name, ".") || strings.EqualFold(name, "index.md") {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		fi, err := de.Info()
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		out = append(out, noteReadStat{
			Name:    name,
			RelPath: "notes/" + name,
			Bytes:   fi.Size(),
			ModTime: fi.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func isDreamSessionUserPrompt(text string) bool {
	low := strings.ToLower(strings.TrimSpace(text))
	if low == "" {
		return false
	}
	return strings.HasPrefix(low, "scheduled offline memory-maintenance session") ||
		strings.Contains(low, "act solely as collie's offline memory keeper")
}

func stripHubNoteAuditPreamble(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "[collie] Handover.") {
		return ""
	}
	if !strings.HasPrefix(trimmed, "[collie] Session start.") {
		return text
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	inPals := false
	inRecentConv := false
	for _, l := range lines {
		tl := strings.TrimSpace(l)
		if inRecentConv {
			if tl == unflushedSnapshotEndMarker {
				inRecentConv = false
			}
			continue
		}
		if inPals {
			if strings.HasPrefix(tl, "- ") {
				continue
			}
			inPals = false
		}
		switch {
		case strings.HasPrefix(tl, "[collie] Session start."),
			strings.HasPrefix(tl, "Previous session was rotated lightly"),
			strings.HasPrefix(tl, "Also read "),
			strings.HasPrefix(tl, "The up-front files ("),
			strings.HasPrefix(tl, "Oversized memory files:"):
			continue
		case strings.HasPrefix(tl, unflushedSnapshotStartMarker):
			inRecentConv = true
			continue
		case strings.HasPrefix(tl, "Active pals ("):
			inPals = true
			continue
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func containsASCIIFold(b []byte, lowerNeedle string) bool {
	n := len(lowerNeedle)
	if n == 0 {
		return true
	}
	if len(b) < n {
		return false
	}
	first := lowerNeedle[0]
	firstUpper := first
	if first >= 'a' && first <= 'z' {
		firstUpper = first - ('a' - 'A')
	}
	limit := len(b) - n
	for i := 0; i <= limit; i++ {
		c := b[i]
		if c != first && c != firstUpper {
			continue
		}
		if hasPrefixASCIIFold(b[i:], lowerNeedle) {
			return true
		}
	}
	return false
}

func lineMayReferenceNote(b []byte) bool {
	return containsASCIIFold(b, "notes") && containsASCIIFold(b, ".md")
}

func isNoteBoundaryWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

func isNoteHardStopByte(c byte) bool {
	switch c {
	case '/', '\\', '\n', '\r', '\t', '"', '\'', '`', '(', ')', '[', ']', '{', '}', '<', '>', ',', ';', '|', '#', '?':
		return true
	}
	return false
}

// extractNoteRefs scans text for references to top-level notes/<topic>.md files
// present in known (lowercase basename -> canonical basename), ignoring archive
// subpaths (notes/archive/...), unrelated prefixes (footnotes/...), and suffix
// extensions (.md.bak).
func extractNoteRefs(text string, known map[string]string, emit func(base string)) {
	if len(known) == 0 || len(text) < len("notes/a.md") {
		return
	}
	const prefixLen = len("notes/")
	const maxSegBytes = 256
	for i := 0; i+prefixLen < len(text); i++ {
		c := text[i]
		if c != 'n' && c != 'N' {
			continue
		}
		if i > 0 && isNoteBoundaryWordByte(text[i-1]) {
			continue
		}
		if !strings.EqualFold(text[i:i+5], "notes") {
			continue
		}
		sep := text[i+5]
		if sep != '/' && sep != '\\' {
			continue
		}
		start := i + prefixLen
		limit := start + maxSegBytes
		if limit > len(text) {
			limit = len(text)
		}
		for j := start; j < limit; j++ {
			b := text[j]
			if isNoteHardStopByte(b) {
				break
			}
			if b == '.' && j+3 <= limit && (text[j+1] == 'm' || text[j+1] == 'M') && (text[j+2] == 'd' || text[j+2] == 'D') {
				end := j + 3
				validRight := true
				if end < len(text) {
					next := text[end]
					if isNoteBoundaryWordByte(next) {
						validRight = false
					} else if next == '.' && end+1 < len(text) && isNoteBoundaryWordByte(text[end+1]) {
						validRight = false
					}
				}
				if validRight {
					cand := strings.TrimSpace(text[start:end])
					if base, ok := known[strings.ToLower(cand)]; ok {
						emit(base)
						i = end - 1
						break
					}
				}
			}
		}
	}
}

func readBoundedJSONLLine(br *bufio.Reader, maxBytes int) (line []byte, totalRead int, oversized bool, eof bool) {
	var buf []byte
	for {
		frag, err := br.ReadSlice('\n')
		totalRead += len(frag)
		if !oversized {
			if maxBytes > 0 && len(buf)+len(frag) > maxBytes {
				oversized = true
				buf = nil
			} else if err == nil && len(buf) == 0 {
				return frag, totalRead, false, false
			} else {
				buf = append(buf, frag...)
			}
		}
		if err == nil {
			return buf, totalRead, oversized, false
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			return buf, totalRead, oversized, true
		}
		return buf, totalRead, oversized, true
	}
}

func scanTranscriptNoteReads(cand noteAuditTranscript, cutoff time.Time, known map[string]string, maxFileBytes int64, maxLineBytes int, deadline time.Time) noteScanResult {
	var res noteScanResult
	f, err := os.Open(cand.Path)
	if err != nil {
		return res
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return res
	}

	tr := newTranscript(cand.Path, cand.Format)
	br := bufio.NewReaderSize(f, 64<<10)
	isACP := isACPFormat(cand.Format)
	cutoffMs := cutoff.UnixMilli()

	var (
		checkedDreamHeader      bool
		hasTimestampedMsg       bool
		hasRecentTimestampedMsg bool
		skippedByPrefilter      bool
		lineNum                 int
	)

	inspectMsg := func(m *Message) bool {
		if m == nil {
			return false
		}
		res.valid = true
		if !checkedDreamHeader && m.Kind == "user" {
			checkedDreamHeader = true
			if isDreamSessionUserPrompt(m.Text) {
				return true
			}
		}
		msgAt := cand.At
		if m.StartedAt > 0 {
			hasTimestampedMsg = true
			if m.StartedAt < cutoffMs {
				return false
			}
			hasRecentTimestampedMsg = true
			msgAt = time.UnixMilli(m.StartedAt)
		}
		var seenInMsg map[string]bool
		record := func(base string) {
			if seenInMsg == nil {
				seenInMsg = map[string]bool{}
			}
			if seenInMsg[base] {
				return
			}
			seenInMsg[base] = true
			if res.hits == nil {
				res.hits = map[string]int{}
				res.lastRead = map[string]time.Time{}
			}
			res.hits[base]++
			if msgAt.After(res.lastRead[base]) {
				res.lastRead[base] = msgAt
			}
		}
		switch m.Kind {
		case "tool":
			// Writing/editing a note is not a read; never scan m.Output (e.g. Read(notes/index.md)) or m.Diff.
			if m.Category == "edit" {
				return false
			}
			extractNoteRefs(m.Input, known, record)
			extractNoteRefs(m.Detail, known, record)
			extractNoteRefs(m.Summary, known, record)
			if m.Subagent != nil {
				extractNoteRefs(m.Subagent.Prompt, known, record)
			}
		case "assistant":
			extractNoteRefs(m.Text, known, record)
		case "user":
			if clean := stripHubNoteAuditPreamble(m.Text); clean != "" {
				extractNoteRefs(clean, known, record)
			}
		}
		return false
	}

	const tailKeep = 4
	flushMsgs := func(drainAll bool) bool {
		keep := tailKeep
		if drainAll {
			keep = 0
		}
		n := len(tr.msgs)
		if n <= keep {
			return false
		}
		cut := n - keep
		for i := 0; i < cut; i++ {
			if inspectMsg(tr.msgs[i]) {
				return true
			}
		}
		if cut == n {
			tr.msgs = tr.msgs[:0]
		} else {
			rem := copy(tr.msgs, tr.msgs[cut:])
			for i := rem; i < n; i++ {
				tr.msgs[i] = nil
			}
			tr.msgs = tr.msgs[:rem]
		}
		if len(tr.tools) > 64 {
			keepTools := make(map[string]*Message, len(tr.msgs))
			for _, m := range tr.msgs {
				if m != nil && strings.HasPrefix(m.StepID, "tool:") {
					keepTools[strings.TrimPrefix(m.StepID, "tool:")] = m
				}
			}
			tr.tools = keepTools
		}
		if len(tr.pending) > 64 {
			tr.pending = append([]*Message(nil), tr.pending[len(tr.pending)-16:]...)
		}
		return false
	}

	for {
		if !deadline.IsZero() && (lineNum&0x3f) == 0 && time.Now().After(deadline) {
			res.truncated = true
			break
		}
		if maxFileBytes > 0 && res.bytesRead >= maxFileBytes {
			res.truncated = true
			break
		}
		line, n, oversized, eof := readBoundedJSONLLine(br, maxLineBytes)
		res.bytesRead += int64(n)
		lineNum++
		if oversized {
			if eof {
				break
			}
			continue
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			if eof {
				break
			}
			continue
		}
		needParse := isACP || (!checkedDreamHeader && lineNum <= noteAuditHeaderLines) || lineMayReferenceNote(trimmed)
		if !needParse {
			skippedByPrefilter = true
		} else {
			tr.lineAt = res.bytesRead - int64(n)
			if tr.line(trimmed) {
				res.valid = true
				if !checkedDreamHeader && !isACP {
					for _, m := range tr.msgs {
						if m != nil && m.Kind == "user" {
							checkedDreamHeader = true
							if isDreamSessionUserPrompt(m.Text) {
								res.skippedDream = true
								return res
							}
							break
						}
					}
				}
				if len(tr.msgs) >= noteAuditFlushWindow {
					if flushMsgs(false) {
						res.skippedDream = true
						return res
					}
				}
			}
		}
		if eof {
			break
		}
	}
	if flushMsgs(true) {
		res.skippedDream = true
		return res
	}
	if hasTimestampedMsg && !hasRecentTimestampedMsg && !skippedByPrefilter {
		res.allOld = true
	}
	return res
}

func (sp *Super) collectNoteAuditTranscripts(cutoff time.Time) ([]noteAuditTranscript, bool) {
	if sp == nil || sp.dir == "" {
		return nil, false
	}
	seen := map[string]bool{}
	excluded := map[string]bool{}
	var cands []noteAuditTranscript

	markExcluded := func(p, format string) {
		if p == "" {
			return
		}
		excluded[filepath.Clean(p)] = true
		if rp := resolveTranscriptPath(p, format); rp != "" {
			excluded[filepath.Clean(rp)] = true
		}
	}
	addCand := func(p, format string, at time.Time) {
		if p == "" {
			return
		}
		cp := filepath.Clean(p)
		rp := filepath.Clean(resolveTranscriptPath(cp, format))
		if excluded[cp] || excluded[rp] || seen[rp] {
			return
		}
		seen[rp] = true
		cands = append(cands, noteAuditTranscript{Path: rp, Format: format, At: at})
	}

	// 1) Ended local sessions recorded in history (router + local workers; excludes dream).
	if sp.s != nil {
		history.Lock()
		sp.s.loadHistory()
		ended := append([]*Ended(nil), history.list...)
		history.Unlock()
		sort.SliceStable(ended, func(i, j int) bool {
			if ended[i] == nil || ended[j] == nil {
				return ended[i] != nil
			}
			return ended[i].Ended.After(ended[j].Ended)
		})
		for _, h := range ended {
			if h == nil || h.Session == "" || h.Machine != "" {
				continue
			}
			p, format := sp.s.findTranscript(h.Kind, "id", h.Session, "", h.Cwd)
			if p == "" && !strings.ContainsAny(h.Session, "/*?[") {
				k := sp.s.resolveTranscriptKind(h.Kind)
				if k != "" && k != "claude" && k != "codex" && k != "agy" {
					if cand := filepath.Join(sp.dir, "transcripts", k, h.Session+".jsonl"); isFile(cand) {
						p = cand
						format = "acp"
						if k == windowsCodexKind {
							format = "codex"
						}
					}
				}
			}
			if p == "" {
				continue
			}
			if h.Name == dreamName || h.Label == dreamLabel || h.Ended.Before(cutoff) {
				markExcluded(p, format)
				continue
			}
			addCand(p, format, h.Ended)
		}
	}

	// 2) Live transcripts currently tracked by the hub (excluding dream).
	sp.mu.Lock()
	var liveTracked []struct{ path, format string }
	for key, tr := range sp.transcripts {
		if tr == nil || tr.path == "" || strings.Contains(key, dreamName) {
			continue
		}
		liveTracked = append(liveTracked, struct{ path, format string }{tr.path, tr.format})
	}
	sp.mu.Unlock()
	for _, lt := range liveTracked {
		if fi, err := os.Stat(lt.path); err == nil && fi.Mode().IsRegular() && !fi.ModTime().Before(cutoff) {
			addCand(lt.path, lt.format, fi.ModTime())
		}
	}

	// 3) Bridge transcripts directly under sp.dir/transcripts/<kind>/*.jsonl.
	if kindDirs, err := os.ReadDir(filepath.Join(sp.dir, "transcripts")); err == nil {
		for _, kd := range kindDirs {
			if !kd.IsDir() {
				continue
			}
			kind := kd.Name()
			format := "acp"
			if kind == windowsCodexKind {
				format = "codex"
			}
			kdir := filepath.Join(sp.dir, "transcripts", kind)
			files, err := os.ReadDir(kdir)
			if err != nil {
				continue
			}
			for _, f := range files {
				if f.IsDir() || !strings.HasSuffix(f.Name(), ".jsonl") {
					continue
				}
				fi, err := f.Info()
				if err != nil || !fi.Mode().IsRegular() || fi.ModTime().Before(cutoff) {
					continue
				}
				addCand(filepath.Join(kdir, f.Name()), format, fi.ModTime())
			}
		}
	}

	// 4) Router's own Claude project JSONLs on disk (covers sessions older than history's ring cap).
	if sp.s != nil {
		for _, projDir := range claudeProjectDirs(sp.s.claudeConfigDir(), sp.routerDir()) {
			files, err := os.ReadDir(projDir)
			if err != nil {
				continue
			}
			for _, f := range files {
				if f.IsDir() || !isClaudeCandidateFile(f.Name()) {
					continue
				}
				fi, err := f.Info()
				if err != nil || !fi.Mode().IsRegular() || fi.ModTime().Before(cutoff) {
					continue
				}
				addCand(filepath.Join(projDir, f.Name()), "claude", fi.ModTime())
			}
		}
	}

	sort.Slice(cands, func(i, j int) bool {
		if !cands[i].At.Equal(cands[j].At) {
			return cands[i].At.After(cands[j].At)
		}
		return cands[i].Path < cands[j].Path
	})
	truncated := false
	if noteAuditMaxFiles > 0 && len(cands) > noteAuditMaxFiles {
		cands = cands[:noteAuditMaxFiles]
		truncated = true
	}
	return cands, truncated
}

// auditNoteReadRates streams native JSONL transcripts from the last 30 days to
// count actual Read/reference hits for each top-level memory/notes/<topic>.md
// file, identifying unread cold notes while enforcing strict memory and time bounds.
func (sp *Super) auditNoteReadRates(now time.Time) noteReadAuditReport {
	rep := noteReadAuditReport{WindowDays: noteAuditWindowDays}
	if sp == nil || sp.dir == "" {
		return rep
	}
	if now.IsZero() {
		now = time.Now()
	}
	notes := listTopLevelTopicNotes(sp.memDir())
	rep.TotalNotes = len(notes)
	if len(notes) == 0 {
		return rep
	}

	known := make(map[string]string, len(notes))
	idxByName := make(map[string]int, len(notes))
	for i, n := range notes {
		known[strings.ToLower(n.Name)] = n.Name
		idxByName[n.Name] = i
	}

	cutoff := now.AddDate(0, 0, -noteAuditWindowDays)
	cands, listTruncated := sp.collectNoteAuditTranscripts(cutoff)
	rep.Truncated = listTruncated

	var deadline time.Time
	if noteAuditMaxDuration > 0 {
		deadline = time.Now().Add(noteAuditMaxDuration)
	}
	var totalBytes int64
	for _, cand := range cands {
		if !deadline.IsZero() && time.Now().After(deadline) {
			rep.Truncated = true
			break
		}
		if noteAuditMaxTotalBytes > 0 && totalBytes >= noteAuditMaxTotalBytes {
			rep.Truncated = true
			break
		}
		fileBudget := noteAuditMaxFileBytes
		if noteAuditMaxTotalBytes > 0 {
			rem := noteAuditMaxTotalBytes - totalBytes
			if fileBudget <= 0 || rem < fileBudget {
				fileBudget = rem
			}
		}
		scan := scanTranscriptNoteReads(cand, cutoff, known, fileBudget, noteAuditMaxLineBytes, deadline)
		totalBytes += scan.bytesRead
		if scan.truncated {
			rep.Truncated = true
		}
		if scan.skippedDream || scan.allOld {
			continue
		}
		if !scan.valid {
			rep.SkippedSessions++
			continue
		}
		rep.ScannedSessions++
		for base, count := range scan.hits {
			idx, ok := idxByName[base]
			if !ok {
				continue
			}
			notes[idx].Reads += count
			notes[idx].Sessions++
			if lr := scan.lastRead[base]; lr.After(notes[idx].LastRead) {
				notes[idx].LastRead = lr
			}
		}
	}

	rep.Stats = notes
	for _, n := range notes {
		if n.Reads > 0 {
			rep.ReadNotes++
		} else {
			rep.ColdNotes = append(rep.ColdNotes, n)
		}
	}
	// Oldest modified cold notes first (then largest, then alphabetical).
	sort.Slice(rep.ColdNotes, func(i, j int) bool {
		if !rep.ColdNotes[i].ModTime.Equal(rep.ColdNotes[j].ModTime) {
			return rep.ColdNotes[i].ModTime.Before(rep.ColdNotes[j].ModTime)
		}
		if rep.ColdNotes[i].Bytes != rep.ColdNotes[j].Bytes {
			return rep.ColdNotes[i].Bytes > rep.ColdNotes[j].Bytes
		}
		return rep.ColdNotes[i].Name < rep.ColdNotes[j].Name
	})
	return rep
}

// messagesSize is the size of memory/messages.md (written automatically by the hub).
func (sp *Super) messagesSize() int64 {
	if fi, err := os.Stat(filepath.Join(sp.memDir(), "messages.md")); err == nil {
		return fi.Size()
	}
	return 0
}

// loadedSize is everything a session reads up front (upFrontSize + messages.md), in bytes.
func (sp *Super) loadedSize() int64 {
	return sp.upFrontSize() + sp.messagesSize()
}

func (sp *Super) legacyMemory() bool {
	return isFile(filepath.Join(sp.routerDir(), "memory.md"))
}

const migrateNote = "memory.md (and memory-archive.md, if present) are the old single-file memory. Move their contents into memory/ as laid out in ROUTER.md (instructions, notes with an index, concise pointer files in tasks/ for multi-step/waiting work, finished work to tasks/done/), then delete those two files."

// routerUnflushedPrev records the previous router session replaced by a
// lightweight idle cold-cache rotation (which skips the handover flush) so the
// next session's first prompt can point directly to its transcript/history if
// the user refers to recent details missing from memory/messages.md.
type routerUnflushedPrev struct {
	Kind       string
	Session    string
	HistoryRef string
	Transcript string
}

func (p *routerUnflushedPrev) startNote(memPrefix string) string {
	if p == nil {
		return ""
	}
	if strings.TrimSpace(memPrefix) == "" {
		memPrefix = "memory"
	}
	var refs []string
	if p.HistoryRef != "" {
		refs = append(refs, "history "+p.HistoryRef)
	}
	if p.Session != "" {
		refs = append(refs, "session "+p.Session)
	}
	if p.Transcript != "" {
		refs = append(refs, "transcript: "+p.Transcript)
	} else if p.Kind != "" {
		refs = append(refs, "kind "+p.Kind)
	}
	if len(refs) == 0 {
		return ""
	}
	msgPath := memPrefix + "/messages.md"
	if p.Transcript != "" {
		return fmt.Sprintf("Previous session was rotated lightly after idle cache expiry without a memory flush (%s). If the incoming message references recent details missing from %s, read the tail of that transcript first.\n", strings.Join(refs, ", "), msgPath)
	}
	return fmt.Sprintf("Previous session was rotated lightly after idle cache expiry without a memory flush (%s). If the incoming message references recent details missing from %s, check that session's history first.\n", strings.Join(refs, ", "), msgPath)
}

// sessionStart is the preamble of a fresh session's first prompt.
func (sp *Super) sessionStart() string {
	sp.refreshTasksIndex()
	rep := sp.auditMemoryBudget()

	sp.mu.Lock()
	var prevUnflushed *routerUnflushedPrev
	var prevSnapshot string
	if sp.routerPrevUnflushed != nil {
		cp := *sp.routerPrevUnflushed
		prevUnflushed = &cp
		prevSnapshot = sp.unflushedConversationSnapshotLocked(unflushedInjectTurns, unflushedSnapshotMaxBytes)
	}
	sp.mu.Unlock()

	rdir := sp.resolvedRouterDir()
	mdir := sp.resolvedMemDir()
	routerDocPath := routerMasterFile
	memPrefix := "memory"
	if rdir != "" {
		routerDocPath = filepath.ToSlash(filepath.Join(rdir, routerMasterFile))
	}
	if mdir != "" {
		memPrefix = filepath.ToSlash(mdir)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[collie] Session start. If ROUTER.md is not already loaded in your project instructions, read %s; then read %s/instructions.md, %s/notes/index.md, %s/tasks/index.md, %s/messages.md",
		routerDocPath, memPrefix, memPrefix, memPrefix, memPrefix)
	if rep.OpenTasks > 0 {
		fmt.Fprintf(&b, " (%d open task(s) indexed; open individual %s/tasks/<slug>.md files only on demand)", rep.OpenTasks, memPrefix)
	} else {
		b.WriteString(" (no open tasks)")
	}
	b.WriteString(". Then handle the events below.\n")
	if note := prevUnflushed.startNote(memPrefix); note != "" {
		b.WriteString(note)
	}
	if prevSnapshot != "" {
		b.WriteString(prevSnapshot)
	}
	if sp.legacyMemory() {
		legacyPath := "memory.md"
		if rdir != "" {
			legacyPath = filepath.ToSlash(filepath.Join(rdir, "memory.md"))
		}
		fmt.Fprintf(&b, "Also read %s. %s Do that once these events are handled.\n", legacyPath, migrateNote)
	} else {
		if rep.UpFrontBytes > rep.UpFrontLimit {
			fmt.Fprintf(&b, "The up-front files (instructions.md, notes/index.md, tasks/index.md) are %s (over the ~%d KB budget; files: %s): once these events are handled, bring them to ~%d KB (detail into notes/ or notes/archive/, finished work into tasks/done/).\n",
				formatMemoryKB(rep.UpFrontBytes), rep.UpFrontLimit/1024, rep.formatUpFrontBreakdown(), rep.UpFrontLimit/1024)
		}
		if len(rep.Oversized) > 0 {
			fmt.Fprintf(&b, "Oversized memory files: %s (limits: open task ≤1.5 KB, main note ≤10 KB). Once these events are handled, slim/split oversized tasks into ≤1 KB pointers and split oversized notes into notes/archive/.\n",
				rep.formatOversized())
		}
	}
	if palsBlock := sp.activePalsStartContext(); palsBlock != "" {
		b.WriteString(palsBlock)
	}
	return b.String()
}

const (
	sessionStartMaxPals      = 12
	sessionStartPalNameRunes = 32
	sessionStartPalNoteRunes = 80
)

func collapseAndClipRunes(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	return clipWorkerSummaryRunes(s, maxRunes)
}

// activePalsStartContext builds a compact, secret-free active pals roster for
// the router's session-start preamble (id + name + truncated note only, zero
// addresses/tokens). Returns "" when peer inbox is disabled or no active pals
// exist so ROUTER.md stays churn-free and zero bytes are injected when unused.
func (sp *Super) activePalsStartContext() string {
	if sp == nil || sp.peers == nil {
		return ""
	}
	_, _, enabled := sp.peers.Identity()
	if !enabled {
		return ""
	}
	list, err := sp.peers.ListPeers()
	if err != nil || len(list) == 0 {
		return ""
	}
	var active []*Peer
	for _, p := range list {
		if p != nil && p.Status == "active" {
			active = append(active, p)
		}
	}
	if len(active) == 0 {
		return ""
	}
	sort.Slice(active, func(i, j int) bool { return active[i].ID < active[j].ID })
	var b strings.Builder
	b.WriteString("Active pals (id | name | note):\n")
	shown := len(active)
	if shown > sessionStartMaxPals {
		shown = sessionStartMaxPals
	}
	for i := 0; i < shown; i++ {
		p := active[i]
		name := collapseAndClipRunes(p.Name, sessionStartPalNameRunes)
		if name == "" {
			name = p.ID
		}
		note := collapseAndClipRunes(p.Note, sessionStartPalNoteRunes)
		if note != "" {
			fmt.Fprintf(&b, "- %s | %s | %s\n", p.ID, name, note)
		} else {
			fmt.Fprintf(&b, "- %s | %s\n", p.ID, name)
		}
	}
	if extra := len(active) - shown; extra > 0 {
		fmt.Fprintf(&b, "- ... (+%d more; run `%s peer ls`)\n", extra, sp.cliBin())
	}
	return b.String()
}

// memFiles lists the memory directory for the web UI (relative paths).
func (sp *Super) memFiles() []*memFile {
	var out []*memFile
	root := sp.memDir()
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		if f := readMemFile(p); f != nil {
			rel, _ := filepath.Rel(root, p)
			f.Name = filepath.ToSlash(rel)
			out = append(out, f)
		}
		return nil
	})
	for _, name := range []string{"memory.md", "memory-archive.md"} {
		if f := readMemFile(filepath.Join(sp.routerDir(), name)); f != nil {
			f.Name, f.Legacy = name, true
			out = append(out, f)
		}
	}
	return out
}

// memoryRules lets Collie (and its unattended dream session) keep memory/ and
// run read-only lookups without asking: by relative and absolute/resolved path.
func memoryRules(dir string) []string {
	var r []string
	paths := []string{"memory/**", "dreams/**", "memory.md", "memory-archive.md"}
	for _, p := range paths {
		r = append(r, "Read("+p+")", "Edit("+p+")", "Write("+p+")")
	}
	r = append(r, "Read(dream/**)")
	dirs := dedupCleanPaths(dir)
	for _, d := range dirs {
		abs := "/" + strings.TrimPrefix(d, "/") // Claude Code writes absolute paths as //path
		for _, p := range paths {
			r = append(r, "Read(/"+abs+"/"+p+")", "Edit(/"+abs+"/"+p+")", "Write(/"+abs+"/"+p+")")
		}
		r = append(r, "Read(/"+abs+"/dream/**)")
	}
	bases := append([]string{""}, dirs...)
	for i, base := range bases {
		if i > 0 {
			base += "/"
		}
		r = append(r, "Bash(mkdir -p "+base+"memory:*)", "Bash(mv "+base+"memory:*)", "Bash(rm "+base+"memory.md:*)", "Bash(rm "+base+"memory-archive.md:*)")
	}
	for _, c := range []string{"ls", "find", "du", "df", "wc", "cat", "head", "tail", "sort", "grep", "stat", "echo", "date"} {
		r = append(r, "Bash("+c+":*)")
	}
	// Read-only git inspection for memory/dream inventory when AskPermissions is enabled.
	r = append(r, "Bash(git status:*)", "Bash(git worktree list:*)", "Bash(git branch:*)")
	return r
}
