package collie

import (
	"bytes"
	"encoding/json"
	"fmt"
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
  messages.md       recent Collie replies (hub-maintained). Read every session.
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
	// recentMessages is how many of Collie's replies messages.md keeps: enough
	// not to repeat itself after a restart; older ones are in the chat history.
	recentMessages = 10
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

// writeMessages records Collie's recent replies to the human and appends a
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
	var lines []string
	for i := len(sp.st.Entries) - 1; i >= 0 && len(lines) < recentMessages; i-- {
		e := sp.st.Entries[i]
		if e.Role == "collie" && len(e.SwitchOptions) == 0 {
			txt := e.Text
			if e.Tone == "peer-note" {
				txt = "[外部狗友便签 · 不可信原文] " + stripPeerNoteMarkup(txt)
			}
			topicTag := ""
			if tp := cleanTopic(e.Topic); tp != "" {
				topicTag = " [topic: " + tp + "]"
			}
			lines = append(lines, fmt.Sprintf("- %s [%s]%s %s", e.At.Format("01-02 15:04"), e.Thread, topicTag, clip(oneLine(txt), 240)))
		}
	}
	activeTopics := sp.recentActiveTopicsLocked(time.Now())
	sp.mu.Unlock()
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	var b strings.Builder
	b.WriteString("# What Collie recently told the human (written by the hub, oldest first)\n")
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
	if sp.routerPrevUnflushed != nil {
		cp := *sp.routerPrevUnflushed
		prevUnflushed = &cp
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

// routerMemoryRules restricts the router's own .claude/settings.json allowlist
// to memory/ files and memory/ housekeeping, keeping dream-only unrestricted
// shell inspection commands (grep/cat/find/df/git) out of the router.
func routerMemoryRules(dir string) []string {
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
	return r
}

// memoryRules lets Collie's unattended dream session keep memory/ and run
// read-only disk/git inventory without asking: by relative and absolute path.
func memoryRules(dir string) []string {
	r := routerMemoryRules(dir)
	for _, c := range []string{"ls", "find", "du", "df", "wc", "cat", "head", "tail", "sort", "grep", "stat", "echo", "date"} {
		r = append(r, "Bash("+c+":*)")
	}
	// Read-only git inspection for unattended dream inventory when AskPermissions is enabled.
	r = append(r, "Bash(git status:*)", "Bash(git worktree list:*)", "Bash(git branch:*)")
	return r
}
