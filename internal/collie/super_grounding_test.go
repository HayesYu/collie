package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"
)

func newGroundingTestSuper(t *testing.T) (*Super, *Server) {
	t.Helper()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st, err := loadState(db, dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	srv := &Server{token: "test-tok", home: dir, web: fstest.MapFS{}}
	sp := &Super{s: srv, db: db, dir: dir, st: st, subs: map[chan struct{}]bool{}}
	srv.sup = sp
	return sp, srv
}

func TestClassifyRouterToolCallMatrix(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		msg        *Message
		wantClass  routerToolClass
		wantLive   bool
		wantMemory bool
		wantDisp   bool
		wantAdmin  bool
		wantWorker string
		wantKind   string
		wantSubstr string
	}{
		{
			name:       "read source file is live check",
			msg:        &Message{Kind: "tool", Name: "Read", Category: "read", Input: "internal/collie/super.go", Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "read",
			wantSubstr: "internal/collie/super.go",
		},
		{
			name:       "read internal memory.go is not memory dir",
			msg:        &Message{Kind: "tool", Name: "read_file", Category: "read", Input: "internal/collie/memory.go", Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "read",
			wantSubstr: "internal/collie/memory.go",
		},
		{
			name:       "grep across codebase is live check",
			msg:        &Message{Kind: "tool", Name: "Grep", Category: "search", Input: "EntryGrounding", Detail: "path: internal/collie", Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "search",
			wantSubstr: "EntryGrounding",
		},
		{
			name:       "web search is live check",
			msg:        &Message{Kind: "tool", Name: "search_web", Category: "web", Input: "go race detector", Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "web",
			wantSubstr: "go race detector",
		},
		{
			name:       "subagent invocation is live check",
			msg:        &Message{Kind: "tool", Name: "invoke_subagent", Category: "subagent", Input: "Codebase Researcher · inspect store", Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "subagent",
			wantSubstr: "Codebase Researcher",
		},
		{
			name:       "mcp external tool is live check",
			msg:        &Message{Kind: "tool", Name: "mcp__github__get_pr", Input: "repo#42", Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "tool",
			wantSubstr: "mcp__github__get_pr",
		},
		{
			name:       "collie show --screen worker is live check",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "collie show --screen build-wk", Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "screen",
			wantWorker: "build-wk",
			wantSubstr: "collie show --screen build-wk",
		},
		{
			name:       "collie show -screen=worker is live check",
			msg:        &Message{Kind: "tool", Name: "run_command", Category: "command", Input: "/usr/local/bin/collie show -screen=qa-bot --lines 40", Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "screen",
			wantWorker: "qa-bot",
		},
		{
			name:       "collie show worker is live check",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "collie show impl-a", Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "worker",
			wantWorker: "impl-a",
		},
		{
			name:       "compound shell with git status and collie reply",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `git status --short && collie reply "working tree clean"`, Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "command",
			wantSubstr: "git status --short",
		},
		{
			name:       "compound shell semicolon with curl and collie list",
			msg:        &Message{Kind: "tool", Name: "exec_command", Category: "command", Input: `collie list ; curl -fsS https://example.com/health && collie reply "ok"`, Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "command",
			wantSubstr: "curl -fsS https://example.com/health",
		},
		{
			name:       "compound shell cd and rg pipeline",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `cd /repo && rg "func main" internal/ | head -n 5`, Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "command",
			wantSubstr: `rg "func main" internal/`,
		},
		{
			name:       "shell reading mixed memory and real file is live check",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "cat memory/prefs.md README.md", Status: "done"},
			wantClass:  routerToolLiveCheck,
			wantLive:   true,
			wantKind:   "command",
			wantSubstr: "README.md",
		},
		// Anti-false-positive exclusions
		{
			name:      "collie reply alone is ignored",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `collie reply "all set"`, Status: "done"},
			wantClass: routerToolIgnore,
		},
		{
			name:      "collie react alone is ignored",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `collie react --re e12 ack`, Status: "done"},
			wantClass: routerToolIgnore,
		},
		{
			name:      "printf piped to collie reply is ignored",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `printf 'git status\ncurl example.com' | collie reply`, Status: "done"},
			wantClass: routerToolIgnore,
		},
		{
			name: "collie reply heredoc containing commands is ignored",
			msg: &Message{
				Kind: "tool", Name: "Bash", Category: "command", Status: "done",
				Detail: "collie reply <<'EOF'\nPlease run:\ngit status && curl https://example.com\nEOF",
			},
			wantClass: routerToolIgnore,
		},
		{
			name:       "read memory/ file is memory not live check",
			msg:        &Message{Kind: "tool", Name: "Read", Category: "read", Input: "/home/u/.collie/router/memory/prefs.md", Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "write ROUTER.md is memory not live check",
			msg:        &Message{Kind: "tool", Name: "Edit", Category: "edit", Input: "/home/u/.collie/router/ROUTER.md", Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "read CLAUDE.md is memory not live check",
			msg:        &Message{Kind: "tool", Name: "read_file", Category: "read", Input: "CLAUDE.md", Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "read AGENTS.md is memory not live check",
			msg:        &Message{Kind: "tool", Name: "Read", Category: "read", Input: "/repo/AGENTS.md", Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "read GEMINI.md is memory not live check",
			msg:        &Message{Kind: "tool", Name: "Read", Category: "read", Input: "/repo/GEMINI.md", Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "grep scoped to memory/ is memory not live check",
			msg:        &Message{Kind: "tool", Name: "Grep", Category: "search", Input: "deploy", Detail: "path: memory/", Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "shell cat memory piped to grep is memory not live check",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `cat memory/prefs.md | grep dark && collie reply "dark mode"`, Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "bash -c reading memory is memory not live check",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `bash -c "sed -n '1,20p' memory/notes.md && collie reply done"`, Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "echo appending to memory/ is memory not live check",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `echo "- prefers dark" >> memory/prefs.md`, Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "collie memory is memory not live check",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "collie memory export /tmp/m.zip", Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "collie search is memory not live check",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `collie search --scope chat "deploy" | head -n 5`, Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "collie show t123 is excluded as memory",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "collie show t123", Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:       "collie show #e456 is excluded as memory",
			msg:        &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "collie show --json #e456", Status: "done"},
			wantClass:  routerToolMemory,
			wantMemory: true,
		},
		{
			name:      "collie list piped to grep is glue not live check",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "collie list | grep online", Status: "done"},
			wantClass: routerToolGlue,
		},
		{
			name:      "collie spawn is dispatch not live check",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `collie spawn --name fix-1 -- "run tests"`, Status: "done"},
			wantClass: routerToolDispatch,
			wantDisp:  true,
		},
		{
			name:      "collie send is dispatch not live check",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `collie send fix-1 "also check css"`, Status: "done"},
			wantClass: routerToolDispatch,
			wantDisp:  true,
		},
		{
			name:      "collie timer is admin not live check",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: `collie timer add 10m "ping"`, Status: "done"},
			wantClass: routerToolAdmin,
			wantAdmin: true,
		},
		{
			name:      "collie stop is admin not live check",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "collie stop fix-1", Status: "done"},
			wantClass: routerToolAdmin,
			wantAdmin: true,
		},
		{
			name:      "collie subscribe is admin not live check",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "collie subscribe chat:main", Status: "done"},
			wantClass: routerToolAdmin,
			wantAdmin: true,
		},
		{
			name:      "collie answer is admin not live check",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "collie answer fix-1 yes", Status: "done"},
			wantClass: routerToolAdmin,
			wantAdmin: true,
		},
		{
			name:      "TodoWrite planning tool is ignored",
			msg:       &Message{Kind: "tool", Name: "TodoWrite", Input: "2 steps", Status: "done"},
			wantClass: routerToolIgnore,
		},
		{
			name:      "UpdateSteps planning tool is ignored",
			msg:       &Message{Kind: "tool", Name: "default_api:update_steps", Input: "step 1", Status: "done"},
			wantClass: routerToolIgnore,
		},
		{
			name:      "UpdatePlan planning tool is ignored",
			msg:       &Message{Kind: "tool", Name: "UpdatePlan", Input: "plan", Status: "done"},
			wantClass: routerToolIgnore,
		},
		{
			name:      "failed tool call with Error=true is excluded",
			msg:       &Message{Kind: "tool", Name: "Bash", Category: "command", Input: "git status", Error: true, Status: "error"},
			wantClass: routerToolIgnore,
		},
		{
			name:      "failed tool call with Status=failed is excluded",
			msg:       &Message{Kind: "tool", Name: "Read", Category: "read", Input: "internal/collie/super.go", Status: "failed"},
			wantClass: routerToolIgnore,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := classifyRouterToolCall(tc.msg)
			if got.Class != tc.wantClass {
				t.Fatalf("class = %v, want %v (got=%+v)", got.Class, tc.wantClass, got)
			}
			if got.HasLive != tc.wantLive {
				t.Fatalf("HasLive = %v, want %v", got.HasLive, tc.wantLive)
			}
			if got.HasMemory != tc.wantMemory {
				t.Fatalf("HasMemory = %v, want %v", got.HasMemory, tc.wantMemory)
			}
			if got.HasDispatch != tc.wantDisp {
				t.Fatalf("HasDispatch = %v, want %v", got.HasDispatch, tc.wantDisp)
			}
			if got.HasAdmin != tc.wantAdmin {
				t.Fatalf("HasAdmin = %v, want %v", got.HasAdmin, tc.wantAdmin)
			}
			if tc.wantLive {
				if len(got.Evidence) == 0 {
					t.Fatalf("expected non-empty evidence for live check")
				}
				ev := got.Evidence[0]
				if tc.wantKind != "" && ev.Kind != tc.wantKind {
					t.Fatalf("evidence kind = %q, want %q", ev.Kind, tc.wantKind)
				}
				if tc.wantWorker != "" && ev.Worker != tc.wantWorker {
					t.Fatalf("evidence worker = %q, want %q", ev.Worker, tc.wantWorker)
				}
				if tc.wantSubstr != "" && !strings.Contains(ev.Summary, tc.wantSubstr) {
					t.Fatalf("evidence summary %q missing %q", ev.Summary, tc.wantSubstr)
				}
			} else if len(got.Evidence) > 0 {
				t.Fatalf("non-live tool must not emit evidence, got %+v", got.Evidence)
			}
		})
	}
}

func parseTranscriptFixture(t *testing.T, format string, lines []string) ([]*Message, int) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	tr := newTranscript(p, format)
	tr.update()
	return tr.view(), tr.userCount
}

func TestGroundingFourEngineFixtures(t *testing.T) {
	t.Parallel()

	t.Run("claude live check and multi-turn preUserCnt isolation", func(t *testing.T) {
		lines := []string{
			// Turn 1: live check Read
			`{"type":"user","timestamp":"2026-12-09T01:00:00Z","message":{"content":"#t1 check store"}}`,
			`{"type":"assistant","timestamp":"2026-12-09T01:00:01Z","message":{"id":"m1","content":[{"type":"tool_use","id":"tu1","name":"Read","input":{"file_path":"internal/collie/store.go"}}]}}`,
			`{"type":"user","timestamp":"2026-12-09T01:00:02Z","message":{"content":[{"type":"tool_result","tool_use_id":"tu1","content":"package collie","is_error":false}]}}`,
			`{"type":"assistant","timestamp":"2026-12-09T01:00:03Z","message":{"id":"m2","content":[{"type":"tool_use","id":"tu2","name":"Bash","input":{"command":"collie reply \"verified store.go\""}}]}}`,
			// Turn 2: no live check, only failed tool + collie reply
			`{"type":"user","timestamp":"2026-12-09T01:01:00Z","message":{"content":"#t2 what port is active?"}}`,
			`{"type":"assistant","timestamp":"2026-12-09T01:01:01Z","message":{"id":"m3","content":[{"type":"tool_use","id":"tu3","name":"Bash","input":{"command":"ss -ltnp"}}]}}`,
			`{"type":"user","timestamp":"2026-12-09T01:01:02Z","message":{"content":[{"type":"tool_result","tool_use_id":"tu3","content":"permission denied","is_error":true}]}}`,
			`{"type":"assistant","timestamp":"2026-12-09T01:01:03Z","message":{"id":"m4","content":[{"type":"tool_use","id":"tu4","name":"Bash","input":{"command":"collie reply \"port is 7788\""}}]}}`,
		}
		msgs, userCnt := parseTranscriptFixture(t, "claude", lines)
		if userCnt != 2 {
			t.Fatalf("userCnt = %d, want 2", userCnt)
		}
		// Scanning turn 2 with preUserCnt=1 must NOT inherit turn 1's Read.
		scanT2 := analyzeRouterTurnMessages(msgs, userCnt, 1, []string{"t2"})
		if !scanT2.HasTranscript || scanT2.TurnNotFlushed {
			t.Fatalf("turn 2 scan unexpected flags: %+v", scanT2)
		}
		if scanT2.HasLiveCheck || scanT2.HasMemory {
			t.Fatalf("turn 2 must be no_check (failed tool + isolated from turn 1), got %+v", scanT2)
		}

		// Scanning turn 1 alone -> checked with store.go evidence.
		msgs1, userCnt1 := parseTranscriptFixture(t, "claude", lines[:4])
		scanT1 := analyzeRouterTurnMessages(msgs1, userCnt1, 0, []string{"t1"})
		if !scanT1.HasLiveCheck || len(scanT1.Evidence) != 1 || scanT1.Evidence[0].Summary != "internal/collie/store.go" {
			t.Fatalf("turn 1 scan = %+v, want checked with store.go", scanT1)
		}
	})

	t.Run("codex live check, failed exit code, and memory patch", func(t *testing.T) {
		okLines := []string{
			`{"type":"response_item","timestamp":"2026-12-09T01:00:00Z","payload":{"type":"message","role":"user","content":[{"text":"#t10 check git log"}]}}`,
			`{"type":"response_item","timestamp":"2026-12-09T01:00:01Z","payload":{"type":"function_call","name":"exec_command","call_id":"c1","arguments":"{\"cmd\":\"git log -n 1 --oneline\"}"}}`,
			`{"type":"response_item","timestamp":"2026-12-09T01:00:02Z","payload":{"type":"function_call_output","call_id":"c1","output":"Process exited with code 0\nabc1234 feat"}}`,
		}
		msgs, uc := parseTranscriptFixture(t, "codex", okLines)
		scan := analyzeRouterTurnMessages(msgs, uc, 0, []string{"t10"})
		if !scan.HasLiveCheck || len(scan.Evidence) != 1 || scan.Evidence[0].Kind != "command" {
			t.Fatalf("codex ok scan = %+v", scan)
		}

		failLines := []string{
			`{"type":"response_item","timestamp":"2026-12-09T01:00:00Z","payload":{"type":"message","role":"user","content":[{"text":"#t11 check build"}]}}`,
			`{"type":"response_item","timestamp":"2026-12-09T01:00:01Z","payload":{"type":"function_call","name":"exec_command","call_id":"c2","arguments":"{\"cmd\":\"go test ./...\"}"}}`,
			`{"type":"response_item","timestamp":"2026-12-09T01:00:02Z","payload":{"type":"function_call_output","call_id":"c2","output":"Process exited with code 1\nFAIL"}}`,
		}
		msgsFail, ucFail := parseTranscriptFixture(t, "codex", failLines)
		scanFail := analyzeRouterTurnMessages(msgsFail, ucFail, 0, []string{"t11"})
		if scanFail.HasLiveCheck {
			t.Fatalf("codex failed command must not count as live check: %+v", scanFail)
		}

		memLines := []string{
			`{"type":"response_item","timestamp":"2026-12-09T01:00:00Z","payload":{"type":"message","role":"user","content":[{"text":"#t12 remember preference"}]}}`,
			`{"type":"response_item","timestamp":"2026-12-09T01:00:01Z","payload":{"type":"custom_tool_call","name":"apply_patch","call_id":"c3","input":"*** Update File: memory/prefs.md\n@@\n+dark"}}`,
			`{"type":"response_item","timestamp":"2026-12-09T01:00:02Z","payload":{"type":"custom_tool_call_output","call_id":"c3","output":"ok"}}`,
		}
		msgsMem, ucMem := parseTranscriptFixture(t, "codex", memLines)
		scanMem := analyzeRouterTurnMessages(msgsMem, ucMem, 0, []string{"t12"})
		if scanMem.HasLiveCheck || !scanMem.HasMemory {
			t.Fatalf("codex memory apply_patch = %+v, want HasMemory=true HasLiveCheck=false", scanMem)
		}
	})

	t.Run("gemini-agy live check, plan exclusion, and unflushed turn", func(t *testing.T) {
		okLines := []string{
			`{"type":"USER_INPUT","created_at":"2026-12-09T01:00:00Z","content":"<USER_REQUEST>#t20 check super.go</USER_REQUEST>"}`,
			`{"type":"PLANNER_RESPONSE","created_at":"2026-12-09T01:00:01Z","tool_calls":[{"name":"default_api:update_steps","args":{"steps":[{"title":"read","status":"in_progress"}]}},{"name":"default_api:read_file","args":{"Path":"/repo/internal/collie/super.go"}}]}`,
			`{"type":"GENERIC","created_at":"2026-12-09T01:00:02Z","content":"OK"}`,
			`{"type":"GENERIC","created_at":"2026-12-09T01:00:02Z","content":"package collie"}`,
		}
		msgs, uc := parseTranscriptFixture(t, "agy", okLines)
		scan := analyzeRouterTurnMessages(msgs, uc, 0, []string{"t20"})
		if !scan.HasLiveCheck || len(scan.Evidence) != 1 || !strings.Contains(scan.Evidence[0].Summary, "super.go") {
			t.Fatalf("agy ok scan = %+v", scan)
		}

		// Unflushed turn: only USER_INPUT landed on disk, no PLANNER_RESPONSE yet.
		unflushedMsgs, unflushedUC := parseTranscriptFixture(t, "agy", okLines[:1])
		scanUnflushed := analyzeRouterTurnMessages(unflushedMsgs, unflushedUC, 0, []string{"t20"})
		if !scanUnflushed.TurnNotFlushed {
			t.Fatalf("agy user-only turn must mark TurnNotFlushed=true, got %+v", scanUnflushed)
		}
	})

	t.Run("acp live check, failed tool, and AGENTS.md memory exclusion", func(t *testing.T) {
		okLines := []string{
			`{"type":"user","id":"u1","ts":1765242000000,"text":"#t30 run unit test"}`,
			`{"type":"tool","id":"tc1","ts":1765242001000,"title":"Terminal","kind":"execute","input":"go test ./internal/collie -run TestFoo","status":"completed"}`,
		}
		msgs, uc := parseTranscriptFixture(t, "acp", okLines)
		scan := analyzeRouterTurnMessages(msgs, uc, 0, []string{"t30"})
		if !scan.HasLiveCheck || len(scan.Evidence) != 1 {
			t.Fatalf("acp ok scan = %+v", scan)
		}

		failLines := []string{
			`{"type":"user","id":"u2","ts":1765242000000,"text":"#t31 check"}`,
			`{"type":"tool","id":"tc2","ts":1765242001000,"title":"Terminal","kind":"execute","input":"git status","status":"failed","error":true}`,
		}
		msgsFail, ucFail := parseTranscriptFixture(t, "acp", failLines)
		scanFail := analyzeRouterTurnMessages(msgsFail, ucFail, 0, []string{"t31"})
		if scanFail.HasLiveCheck {
			t.Fatalf("acp failed tool must not count as live check: %+v", scanFail)
		}

		memLines := []string{
			`{"type":"user","id":"u3","ts":1765242000000,"text":"#t32 read rules"}`,
			`{"type":"tool","id":"tc3","ts":1765242001000,"title":"Read","kind":"read","input":"/repo/AGENTS.md","status":"completed"}`,
		}
		msgsMem, ucMem := parseTranscriptFixture(t, "acp", memLines)
		scanMem := analyzeRouterTurnMessages(msgsMem, ucMem, 0, []string{"t32"})
		if scanMem.HasLiveCheck || !scanMem.HasMemory {
			t.Fatalf("acp AGENTS.md read = %+v, want memory only", scanMem)
		}
	})
}

func TestGroundingCredentialRedactionAndCap(t *testing.T) {
	t.Parallel()

	samples := []struct {
		raw       string
		forbidden []string
		wantSub   string
	}{
		{
			raw:       `curl -H "Authorization: Bearer super_secret_tok_987" https://api.example.com/v1`,
			forbidden: []string{"super_secret_tok_987"},
			wantSub:   "Bearer [REDACTED]",
		},
		{
			raw:       `mycli --token=tok_secret_12345 --api-key "key_secret_67890" status`,
			forbidden: []string{"tok_secret_12345", "key_secret_67890"},
			wantSub:   "--token=[REDACTED]",
		},
		{
			raw:       `OPENAI_API_KEY=sk-proj-secretvalue1234567890 ./run.sh`,
			forbidden: []string{"sk-proj-secretvalue1234567890"},
			wantSub:   "OPENAI_API_KEY=[REDACTED]",
		},
		{
			raw:       `curl "https://user:hunter2@api.example.com/items?token=abc999&api_key=xyz888"`,
			forbidden: []string{"hunter2", "abc999", "xyz888"},
			wantSub:   "[REDACTED]",
		},
		{
			raw:       `gh api /user # ghp_1234567890abcdefghij`,
			forbidden: []string{"ghp_1234567890abcdefghij"},
			wantSub:   "[REDACTED]",
		},
	}

	for _, s := range samples {
		got := sanitizeGroundingSummary(s.raw)
		for _, bad := range s.forbidden {
			if strings.Contains(got, bad) {
				t.Fatalf("sanitizeGroundingSummary(%q) leaked %q -> %q", s.raw, bad, got)
			}
		}
		if s.wantSub != "" && !strings.Contains(got, s.wantSub) {
			t.Fatalf("sanitizeGroundingSummary(%q) = %q, want substring %q", s.raw, got, s.wantSub)
		}
		if n := utf8.RuneCountInString(got); n > maxGroundingSummaryRunes {
			t.Fatalf("summary exceeded %d runes (%d): %q", maxGroundingSummaryRunes, n, got)
		}
	}

	longCJK := strings.Repeat("查证实时状态信息", 20)
	clipped := sanitizeGroundingSummary(longCJK)
	if n := utf8.RuneCountInString(clipped); n > maxGroundingSummaryRunes {
		t.Fatalf("CJK summary exceeded %d runes (%d): %q", maxGroundingSummaryRunes, n, clipped)
	}
	if !strings.HasSuffix(clipped, "…") {
		t.Fatalf("long summary should end with ellipsis, got %q", clipped)
	}

	// Verify 5-item cap and deduplication.
	var evs []GroundingEvidence
	for i := 0; i < 8; i++ {
		evs = appendGroundingEvidence(evs, GroundingEvidence{Kind: "read", Summary: "file-" + string(rune('a'+i)) + ".go"})
		evs = appendGroundingEvidence(evs, GroundingEvidence{Kind: "read", Summary: "file-" + string(rune('a'+i)) + ".go"}) // dup
	}
	if len(evs) != maxGroundingEvidence {
		t.Fatalf("evidence count = %d, want %d", len(evs), maxGroundingEvidence)
	}
}

func TestGroundingWorkerProvenanceAndDualSource(t *testing.T) {
	t.Parallel()

	sp, _ := newGroundingTestSuper(t)
	sp.mu.Lock()
	sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
	sp.st.Workers["wk-beta"] = &Worker{Name: "wk-beta", Label: "核对账单", Thread: mainThread, Topic: "账单"}
	u1 := sp.addEntryLocked("user", mainThread, "帮我看看登录", "", "")
	tUser := sp.ingestLocked("chat", mainThread, "you", "帮我看看登录", "", "", u1.ID)
	tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
	tWkB := sp.ingestLocked("worker", mainThread, "wk-beta", "账单差异已核对", "", "", "wk-beta")
	sp.mu.Unlock()

	t.Run("explicit --worker beats missing transcript", func(t *testing.T) {
		scan := &routerTurnScan{HasTranscript: false}
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态已经修好了。", "", "wk-alpha", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeFromTask || e.Grounding.Worker != "wk-alpha" {
			t.Fatalf("explicit --worker grounding = %+v, want from_task/wk-alpha", e.Grounding)
		}
		if len(e.Grounding.Evidence) != 1 || e.Grounding.Evidence[0].Worker != "wk-alpha" {
			t.Fatalf("evidence = %+v", e.Grounding.Evidence)
		}
	})

	t.Run("singleTurnWorkerLocked yields from_task even on scan timeout", func(t *testing.T) {
		sp.mu.Lock()
		sp.routerTurnTriggers = []string{tWkA.ID}
		sp.mu.Unlock()
		scan := &routerTurnScan{TimedOut: true}
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "已汇总任务结论。", "", "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeFromTask || e.Grounding.Worker != "wk-alpha" {
			t.Fatalf("singleTurnWorker grounding = %+v", e.Grounding)
		}
	})

	t.Run("mixed human+worker turn without --worker does not misattribute", func(t *testing.T) {
		sp.mu.Lock()
		sp.routerTurnTriggers = []string{tUser.ID, tWkA.ID}
		sp.mu.Unlock()
		scan := &routerTurnScan{HasTranscript: true}
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "这个接口的默认超时时间是 30 秒左右，按之前的印象是不需要额外调整的。", "", "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeNoCheck {
			t.Fatalf("mixed turn grounding = %+v, want no_check (must not guess wk-alpha)", e.Grounding)
		}
	})

	t.Run("pure multi-worker turn includes both workers plus live tool evidence", func(t *testing.T) {
		sp.mu.Lock()
		sp.routerTurnTriggers = []string{tWkA.ID, tWkB.ID}
		sp.mu.Unlock()
		scan := &routerTurnScan{
			HasTranscript: true,
			HasLiveCheck:  true,
			Evidence:      []GroundingEvidence{{Kind: "command", Summary: "git diff --stat"}},
		}
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "两个后台任务都已经收口。", "", "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeFromTask {
			t.Fatalf("multi-worker grounding = %+v, want from_task", e.Grounding)
		}
		if len(e.Grounding.Evidence) != 3 {
			t.Fatalf("want 2 workers + 1 live check evidence, got %+v", e.Grounding.Evidence)
		}
		if e.Grounding.Evidence[0].Worker != "wk-alpha" || e.Grounding.Evidence[1].Worker != "wk-beta" || e.Grounding.Evidence[2].Summary != "git diff --stat" {
			t.Fatalf("unexpected evidence order: %+v", e.Grounding.Evidence)
		}
	})
}

func TestGroundingSilentExemptions(t *testing.T) {
	t.Parallel()

	sp, _ := newGroundingTestSuper(t)

	// 1. System cards are always exempt.
	for _, sysEntry := range []*Entry{
		{ID: "e1", Role: "collie", Tone: "quota-switch", Text: "额度已满", SwitchOptions: []RouterSwitchOption{{Label: "切换", Kind: "codex"}}},
		{ID: "e2", Role: "collie", Tone: "peer-note", Ref: "peer:alice:1", Text: "狗友同步消息"},
		{ID: "e3", Role: "user", Text: "hi"},
		{ID: "e4", Role: "event", Tone: "done", Text: "worker done"},
	} {
		sp.mu.Lock()
		got := sp.finalizeScanGroundingLocked(sysEntry, routerTurnScan{HasTranscript: true, HasLiveCheck: true}, time.Time{})
		sp.mu.Unlock()
		if got != nil {
			t.Fatalf("system/non-collie entry %s must be exempt, got %+v", sysEntry.ID, got)
		}
	}

	// 2. Pure dispatch receipt & management op confirmation are exempt.
	sp.mu.Lock()
	if g := sp.finalizeScanGroundingLocked(&Entry{ID: "e5", Role: "collie", Text: "已派给 worker-a 处理，完成后汇报。"}, routerTurnScan{HasTranscript: true, HasDispatch: true}, time.Time{}); g != nil {
		t.Fatalf("pure dispatch receipt must be exempt, got %+v", g)
	}
	if g := sp.finalizeScanGroundingLocked(&Entry{ID: "e6", Role: "collie", Text: "已停止 worker-a 并取消该定时器。"}, routerTurnScan{HasTranscript: true, HasAdmin: true}, time.Time{}); g != nil {
		t.Fatalf("management op confirmation must be exempt, got %+v", g)
	}
	sp.mu.Unlock()

	// 3. Short chitchat boundary matrix for memory / no_check.
	chitchatCases := []struct {
		name       string
		text       string
		options    []string
		files      []string
		wantExempt bool
	}{
		{name: "short greeting", text: "收到，马上处理。", wantExempt: true},
		{name: "exact 36 runes plain prose", text: strings.Repeat("好", 36), wantExempt: true},
		{name: "37 runes exceeds threshold", text: strings.Repeat("好", 37), wantExempt: false},
		{name: "contains digit", text: "端口是 7788", wantExempt: false},
		{name: "contains path", text: "改在 web/app.js 里", wantExempt: false},
		{name: "contains file extension", text: "查一下 store.go", wantExempt: false},
		{name: "contains backtick code", text: "跑 `go test` 就行", wantExempt: false},
		{name: "contains bullet list", text: "好的：\n- 第一项\n- 第二项", wantExempt: false},
		{name: "contains markdown table", text: "| A | B |\n|---|---|\n| 甲 | 乙 |", wantExempt: false},
		{name: "has decision options", text: "选一个", options: []string{"继续", "取消"}, wantExempt: false},
		{name: "has deliverable files", text: "报告在这里", files: []string{"/tmp/report.md"}, wantExempt: false},
	}

	for _, tc := range chitchatCases {
		for _, mode := range []struct {
			name string
			scan routerTurnScan
			want string
		}{
			{"no_check", routerTurnScan{HasTranscript: true}, GroundingModeNoCheck},
			{"memory", routerTurnScan{HasTranscript: true, HasMemory: true}, GroundingModeMemory},
		} {
			sp.mu.Lock()
			got := sp.finalizeScanGroundingLocked(&Entry{
				ID:      "e-cc",
				Role:    "collie",
				Text:    tc.text,
				Options: tc.options,
				Files:   tc.files,
			}, mode.scan, time.Time{})
			sp.mu.Unlock()
			if tc.wantExempt && got != nil {
				t.Fatalf("%s (%s): want exempt nil, got %+v", tc.name, mode.name, got)
			}
			if !tc.wantExempt && (got == nil || got.Mode != mode.want) {
				t.Fatalf("%s (%s): want mode %q, got %+v", tc.name, mode.name, mode.want, got)
			}
		}
	}

	// 4. Short text with live check is NOT exempt.
	sp.mu.Lock()
	gotShortChecked := sp.finalizeScanGroundingLocked(&Entry{ID: "e-ok", Role: "collie", Text: "搞定了。"}, routerTurnScan{
		HasTranscript: true,
		HasLiveCheck:  true,
		Evidence:      []GroundingEvidence{{Kind: "command", Summary: "go test ./..."}},
	}, time.Time{})
	sp.mu.Unlock()
	if gotShortChecked == nil || gotShortChecked.Mode != GroundingModeChecked {
		t.Fatalf("short live-checked reply must not be exempt, got %+v", gotShortChecked)
	}
}

func TestGroundingUnknownTUITimeoutNoSelfReportAndSettledBackfill(t *testing.T) {
	t.Parallel()

	t.Run("unknown TUI degrades to unknown and ignores forged self-report", func(t *testing.T) {
		sp, srv := newGroundingTestSuper(t)
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "custom-tui"
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnPane = "r1:p1"
		sp.routerTurnSession = "missing-sess"
		sp.mu.Unlock()

		// Forge a "grounding" field in the HTTP body; Hub must completely ignore it.
		payload := map[string]any{
			"text":      "线上服务全部正常，QPS 约 1200。",
			"grounding": map[string]any{"mode": "checked", "evidence": []any{map[string]any{"kind": "command", "summary": "fake"}}},
		}
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "/api/super/reply", bytes.NewReader(raw))
		rec := httptest.NewRecorder()
		srv.superReply(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		sp.mu.Lock()
		last := sp.st.Entries[len(sp.st.Entries)-1]
		g := cloneEntryGrounding(last.Grounding)
		sp.mu.Unlock()
		if g == nil || g.Mode != GroundingModeUnknown || len(g.Evidence) != 0 {
			t.Fatalf("unknown TUI grounding = %+v, want Mode=unknown with zero forged evidence", g)
		}
	})

	t.Run("150ms bounded scan timeout degrades honestly without blocking reply", func(t *testing.T) {
		sp, srv := newGroundingTestSuper(t)
		sp.mu.Lock()
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnPane = "r1:p1"
		sp.groundingScanTimeout = 40 * time.Millisecond
		sp.groundingScanFn = func(ctx context.Context, snap groundingTurnSnap) routerTurnScan {
			select {
			case <-time.After(300 * time.Millisecond):
				return routerTurnScan{HasTranscript: true, HasLiveCheck: true}
			case <-ctx.Done():
				return routerTurnScan{TimedOut: true}
			}
		}
		sp.mu.Unlock()

		start := time.Now()
		raw := []byte(`{"text":"当前数据库连接数大概在 200 左右。"}`)
		req := httptest.NewRequest(http.MethodPost, "/api/super/reply", bytes.NewReader(raw))
		rec := httptest.NewRecorder()
		srv.superReply(rec, req)
		elapsed := time.Since(start)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		if elapsed > 200*time.Millisecond {
			t.Fatalf("superReply took %s, expected bounded ~40ms timeout", elapsed)
		}
		sp.mu.Lock()
		last := sp.st.Entries[len(sp.st.Entries)-1]
		g := cloneEntryGrounding(last.Grounding)
		sp.mu.Unlock()
		if g == nil || g.Mode != GroundingModeUnknown {
			t.Fatalf("timed-out grounding = %+v, want unknown", g)
		}
	})

	t.Run("routerSettled backfills unknown agy reply once after flush", func(t *testing.T) {
		sp, srv := newGroundingTestSuper(t)
		home := srv.home

		// Create an Antigravity transcript path discovered by findTranscript(agy, id, convID).
		convID := "conv-agy-backfill-1"
		logDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", convID, ".system_generated", "logs")
		if err := os.MkdirAll(logDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		logPath := filepath.Join(logDir, "transcript.jsonl")
		doneCh := make(chan *EntryGrounding, 1)
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		tChat := sp.ingestLocked("chat", mainThread, "you", "check store.go", "", "", "")
		sp.routerAskedAt = time.Now().Add(-6 * time.Second)
		sp.routerAskedChat = true
		sp.routerTurnTriggers = []string{tChat.ID}
		sp.routerTurnPane = "r1:p1"
		sp.routerTurnSession = convID
		sp.routerTurnPreUserCnt = 0
		sp.groundingBackfillDelay = 20 * time.Millisecond
		sp.groundingBackfillHook = func(_ string, g *EntryGrounding) {
			select {
			case doneCh <- g:
			default:
			}
		}
		sp.mu.Unlock()

		// Initially only USER_INPUT is flushed on disk (simulating agy flush lag).
		initLine := `{"type":"USER_INPUT","created_at":"2026-12-09T01:00:00Z","content":"<USER_REQUEST>#` + tChat.ID + ` check store.go</USER_REQUEST>"}` + "\n"
		if err := os.WriteFile(logPath, []byte(initLine), 0o600); err != nil {
			t.Fatalf("write init transcript: %v", err)
		}

		// 1) Reply arrives before agy flushes PLANNER_RESPONSE -> initially unknown.
		req := httptest.NewRequest(http.MethodPost, "/api/super/reply", bytes.NewReader([]byte(`{"text":"store.go 里已经加上 EntryGrounding 字段了。"}`)))
		rec := httptest.NewRecorder()
		srv.superReply(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("superReply status = %d", rec.Code)
		}
		sp.mu.Lock()
		replyEntry := sp.st.Entries[len(sp.st.Entries)-1]
		initG := cloneEntryGrounding(replyEntry.Grounding)
		replyID := replyEntry.ID
		sp.mu.Unlock()
		if initG == nil || initG.Mode != GroundingModeUnknown {
			t.Fatalf("initial grounding before agy flush = %+v, want unknown", initG)
		}

		// 2) Now agy flushes PLANNER_RESPONSE with read_file.
		flushedLines := initLine +
			`{"type":"PLANNER_RESPONSE","created_at":"2026-12-09T01:00:01Z","tool_calls":[{"name":"default_api:read_file","args":{"Path":"internal/collie/store.go"}}]}` + "\n" +
			`{"type":"GENERIC","created_at":"2026-12-09T01:00:02Z","content":"package collie"}` + "\n"
		if err := os.WriteFile(logPath, []byte(flushedLines), 0o600); err != nil {
			t.Fatalf("write flushed transcript: %v", err)
		}

		// 3) routerSettled kicks off one async backfill.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		sp.routerSettled(ctx, "r1:p1")

		select {
		case got := <-doneCh:
			if got == nil || got.Mode != GroundingModeChecked || len(got.Evidence) != 1 || got.Evidence[0].Summary != "internal/collie/store.go" {
				t.Fatalf("backfilled grounding = %+v, want checked with store.go", got)
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for routerSettled grounding backfill")
		}

		// Verify cloneEntry deep-copies Grounding and Evidence slice.
		sp.mu.Lock()
		cur := sp.findEntryLocked(replyID)
		cp := cloneEntry(cur)
		sp.mu.Unlock()
		if cp.Grounding == nil || cp.Grounding.Mode != GroundingModeChecked {
			t.Fatalf("cloned grounding = %+v", cp.Grounding)
		}
		cp.Grounding.Mode = "mutated"
		cp.Grounding.Evidence[0].Summary = "mutated"
		sp.mu.Lock()
		orig := sp.findEntryLocked(replyID)
		if orig.Grounding.Mode != GroundingModeChecked || orig.Grounding.Evidence[0].Summary != "internal/collie/store.go" {
			t.Fatalf("cloneEntry failed to deep-copy Grounding: %+v", orig.Grounding)
		}
		sp.mu.Unlock()

		// Verify SQLite reload preserves Entry.Grounding with zero schema migration.
		sp.flush()
		reloaded, err := loadState(sp.db, sp.dir)
		if err != nil {
			t.Fatalf("reload loadState: %v", err)
		}
		var found *Entry
		for _, ent := range reloaded.Entries {
			if ent.ID == replyID {
				found = ent
				break
			}
		}
		if found == nil || found.Grounding == nil || found.Grounding.Mode != GroundingModeChecked || len(found.Grounding.Evidence) != 1 {
			t.Fatalf("reloaded SQLite entry grounding = %+v, want checked with 1 evidence", found)
		}
	})
}
