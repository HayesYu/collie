package collie

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Collie's memory is a directory, split by kind so that each session loads
// only what it needs: standing instructions, an index of notes, open tasks and
// what it recently said. Everything else is read on demand.

const memoryLayout = `memory/
  instructions.md   the human's standing instructions and preferences. Read every session.
  notes/index.md    one line per note file saying what it holds. Read every session.
  notes/<topic>.md  reusable knowledge about people, projects, machines, how-tos, and
                    finished work (where data lives, working commands/queries, pitfalls,
                    output paths). Default one file per project or domain (billing-api.md,
                    mobile-app.md); machines.md for computers; agents.md for agent/model
                    availability, machine workarounds, and explicit human preferences.
                    Date changing facts (quotas, outages, job progress): "(as of 11-19)".
                    Read on demand; add one line to index.md per new file.
  tasks/<slug>.md   one file per open job: goal, thread id, agents, done/left, next step.
                    Read every session.
  tasks/done/       finished or abandoned tasks, moved here with a closing outcome line.
  messages.md       recent Collie replies (maintained by hub). Read every session.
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

// recentMessages is how many of Collie's replies messages.md keeps: enough
// not to repeat itself after a restart; older ones are in the chat history.
const recentMessages = 10

// writeMessages records Collie's recent replies to the human.
func (sp *Super) writeMessages() {
	sp.mu.Lock()
	var lines []string
	for i := len(sp.st.Entries) - 1; i >= 0 && len(lines) < recentMessages; i-- {
		e := sp.st.Entries[i]
		if e.Role == "collie" {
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
	sp.mu.Unlock()
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	body := "# What Collie recently told the human (written by the hub, oldest first)\n\n" + strings.Join(lines, "\n") + "\n"
	os.WriteFile(filepath.Join(sp.memDir(), "messages.md"), []byte(body), 0o600)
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

// sessionStart is the preamble of a fresh session's first prompt.
func (sp *Super) sessionStart() string {
	var b strings.Builder
	b.WriteString("[collie] Session start. If ROUTER.md is not already loaded in your project instructions, read it; then read memory/instructions.md, memory/notes/index.md, memory/messages.md")
	if t := sp.openTasks(); len(t) > 0 {
		fmt.Fprintf(&b, " and the open tasks in memory/tasks/ (%s)", strings.Join(t, ", "))
	} else {
		b.WriteString(" (memory/tasks/ is empty: no open work)")
	}
	b.WriteString(". Then handle the events below.\n")
	if sp.legacyMemory() {
		b.WriteString("Also read memory.md. " + migrateNote + " Do that once these events are handled.\n")
	} else if n := sp.upFrontSize(); n > upFrontBudget*2 {
		fmt.Fprintf(&b, "The up-front files (instructions, notes/index.md, open tasks) are %d KB, a lot for every session: once these events are handled, bring them to ~%d KB (detail into notes/, finished work into tasks/done/).\n", n/1024, upFrontBudget/1024)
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
