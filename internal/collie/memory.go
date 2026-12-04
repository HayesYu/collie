package collie

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Collie's memory is a directory, split by kind so that each session loads
// only what it needs: standing instructions, an index of notes, open tasks and
// what it recently said. Everything else is read on demand.

const memoryLayout = `memory/
  instructions.md   standing rules & preferences. Read every session.
  notes/index.md    one line per top-level active notes/<topic>.md. Read every session.
  notes/<topic>.md  on-demand card (projects, people, how-tos, machines.md, agents.md);
                    date changing facts "(as of MM-DD)".
  notes/archive/    <topic>-history.md cold archive (for history lookup).
  tasks/<slug>.md   one file per open job: goal, thread, agents, status, next step. Read every session.
  tasks/done/       finished or abandoned tasks with a closing outcome line.
  okr.md            optional goals/triggers (` + "`[x]`/`[~]`/`[ ]`" + ` → okr-done.md); read/edit
                    on demand (morning/weekly reports, proactive check-ins, milestones, goals).
  messages.md       recent Collie replies (hub-maintained). Read every session.
Store pointers (paths, thread ids, URLs), not copies.`

func (sp *Super) memDir() string { return filepath.Join(sp.routerDir(), "memory") }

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

// openTasks lists memory/tasks/*.md (not done/).
func (sp *Super) openTasks() []string {
	m, _ := filepath.Glob(filepath.Join(sp.memDir(), "tasks", "*.md"))
	out := []string{}
	for _, p := range m {
		out = append(out, filepath.Base(p))
	}
	sort.Strings(out)
	return out
}

// upFrontSize is what Collie writes and every session reads up front, in bytes:
// instructions.md, notes/index.md, open tasks (and legacy memory.md until migrated).
func (sp *Super) upFrontSize() int64 {
	var n int64
	add := func(p string) {
		if fi, err := os.Stat(p); err == nil {
			n += fi.Size()
		}
	}
	dir := sp.memDir()
	add(filepath.Join(dir, "instructions.md"))
	add(filepath.Join(dir, "notes", "index.md"))
	for _, t := range sp.openTasks() {
		add(filepath.Join(dir, "tasks", t))
	}
	add(filepath.Join(sp.routerDir(), "memory.md")) // the old single file, until migrated
	return n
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

const migrateNote = "memory.md (and memory-archive.md, if present) are the old single-file memory. Move their contents into memory/ as laid out in ROUTER.md (instructions, notes with an index, one file per open task, finished work to tasks/done/), then delete those two files."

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

func (p *routerUnflushedPrev) startNote() string {
	if p == nil {
		return ""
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
	if p.Transcript != "" {
		return fmt.Sprintf("Previous session was rotated lightly after idle cache expiry without a memory flush (%s). If the incoming message references recent details missing from memory/messages.md, read the tail of that transcript first.\n", strings.Join(refs, ", "))
	}
	return fmt.Sprintf("Previous session was rotated lightly after idle cache expiry without a memory flush (%s). If the incoming message references recent details missing from memory/messages.md, check that session's history first.\n", strings.Join(refs, ", "))
}

// sessionStart is the preamble of a fresh session's first prompt.
func (sp *Super) sessionStart() string {
	sp.mu.Lock()
	var prevUnflushed *routerUnflushedPrev
	if sp.routerPrevUnflushed != nil {
		cp := *sp.routerPrevUnflushed
		prevUnflushed = &cp
	}
	sp.mu.Unlock()

	var b strings.Builder
	b.WriteString("[collie] Session start. If ROUTER.md is not already loaded in your project instructions, read it; then read memory/instructions.md, memory/notes/index.md, memory/messages.md")
	if t := sp.openTasks(); len(t) > 0 {
		fmt.Fprintf(&b, " and the open tasks in memory/tasks/ (%s)", strings.Join(t, ", "))
	} else {
		b.WriteString(" (memory/tasks/ is empty: no open work)")
	}
	b.WriteString(". Then handle the events below.\n")
	if note := prevUnflushed.startNote(); note != "" {
		b.WriteString(note)
	}
	if sp.legacyMemory() {
		b.WriteString("Also read memory.md. " + migrateNote + " Do that once these events are handled.\n")
	} else if n := sp.upFrontSize(); n > upFrontBudget*2 {
		fmt.Fprintf(&b, "The up-front files (instructions, notes/index.md, open tasks) are %d KB, a lot for every session: once these events are handled, bring them to ~%d KB (detail into notes/, finished work into tasks/done/).\n", n/1024, upFrontBudget/1024)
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

// memoryRules lets Collie (and its dream session, which nobody watches) keep
// memory/ without asking: by relative and absolute path, plus read-only looks.
func memoryRules(dir string) []string {
	abs := "/" + strings.TrimPrefix(dir, "/") // Claude Code writes absolute paths as //path
	var r []string
	for _, p := range []string{"memory/**", "dreams/**", "memory.md", "memory-archive.md"} {
		r = append(r, "Read("+p+")", "Edit("+p+")", "Write("+p+")", "Read(/"+abs+"/"+p+")", "Edit(/"+abs+"/"+p+")", "Write(/"+abs+"/"+p+")")
	}
	r = append(r, "Read(dream/**)", "Read(/"+abs+"/dream/**)")
	for _, base := range []string{"", dir + "/"} {
		r = append(r, "Bash(mkdir -p "+base+"memory:*)", "Bash(mv "+base+"memory:*)", "Bash(rm "+base+"memory.md:*)", "Bash(rm "+base+"memory-archive.md:*)")
	}
	for _, c := range []string{"ls", "find", "du", "df", "wc", "cat", "head", "tail", "sort", "grep", "stat", "echo", "date"} {
		r = append(r, "Bash("+c+":*)")
	}
	// Read-only git inspection for unattended dream inventory when AskPermissions is enabled.
	r = append(r, "Bash(git status:*)", "Bash(git worktree list:*)", "Bash(git branch:*)")
	return r
}
