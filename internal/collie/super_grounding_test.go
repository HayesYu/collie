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

	t.Run("multi-worker batch with different topics matches matching worker instead of vetoing batch", func(t *testing.T) {
		sp.mu.Lock()
		sp.routerTurnTriggers = []string{tWkA.ID, tWkB.ID}
		sp.mu.Unlock()
		// Router only ran collie search / memory edit to look up topic names, then reported wk-alpha under its topic.
		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态重构已完成，共修复 3 处边界条件并通过单测。", "", "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeFromTask || e.Grounding.Worker != "wk-alpha" {
			t.Fatalf("multi-worker matching topic grounding = %+v, want from_task/wk-alpha", e.Grounding)
		}
		if len(e.Grounding.Evidence) != 1 || e.Grounding.Evidence[0].Worker != "wk-alpha" {
			t.Fatalf("want only matching worker wk-alpha in evidence, got %+v", e.Grounding.Evidence)
		}
	})

	t.Run("pure worker batch with rewritten normalized topic stays from_task not memory", func(t *testing.T) {
		sp.mu.Lock()
		sp.routerTurnTriggers = []string{tWkA.ID, tWkB.ID}
		sp.mu.Unlock()
		// Router ran collie search + memory edit and normalized --topic to a canonical name different from both workers' original topics.
		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "全量回归质检完成，当前线上 99.8% 指标正常。", "", "", nil, false, nil, SourceMeta{}, false, "全量回归质检", false, scan)
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeFromTask {
			t.Fatalf("pure worker turn with rewritten topic grounding = %+v, want from_task (never memory)", e.Grounding)
		}
		if len(e.Grounding.Evidence) != 2 || e.Grounding.Evidence[0].Worker != "wk-alpha" || e.Grounding.Evidence[1].Worker != "wk-beta" {
			t.Fatalf("expected fallback to turn workers, got %+v", e.Grounding.Evidence)
		}
	})

	t.Run("mixed human+worker turn isolates human --re and only attributes unquoted exact worker topic", func(t *testing.T) {
		sp.mu.Lock()
		uBill := sp.addEntryLocked("user", mainThread, "顺便问下账单服务超时是多少", "", "")
		uBill.Topic = "账单"
		tUserBill := sp.ingestLocked("chat", mainThread, "you", uBill.Text, "", "", uBill.ID)
		tUserBill.Topic = "账单"
		sp.routerTurnTriggers = []string{tUserBill.ID, tWkA.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		// 1) Explicit --re to human trigger must NEVER steal wk-alpha even if --topic matches wk-alpha.
		eHumanRe, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，超时默认 30 秒。", tUserBill.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eHumanRe.Grounding == nil || eHumanRe.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("explicit --re human in mixed turn = %+v, want memory (must not steal wk-alpha)", eHumanRe.Grounding)
		}
		// 2) Unquoted reply under human's topic must NOT steal wk-alpha.
		eHumanTopic, _ := sp.replyWithTopicWorkerGrounding(mainThread, "账单服务默认超时是 30 秒。", "", "", nil, false, nil, SourceMeta{}, false, "账单", false, scan)
		if eHumanTopic.Grounding == nil || eHumanTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("unquoted human topic in mixed turn = %+v, want memory", eHumanTopic.Grounding)
		}
		// 3) Unquoted reply matching ONLY wk-alpha's topic attributes cleanly to wk-alpha.
		eWorkerTopic, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态重构已收口，3 项测试全绿。", "", "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eWorkerTopic.Grounding == nil || eWorkerTopic.Grounding.Mode != GroundingModeFromTask || eWorkerTopic.Grounding.Worker != "wk-alpha" {
			t.Fatalf("unquoted worker topic in mixed turn = %+v, want from_task/wk-alpha", eWorkerTopic.Grounding)
		}
	})
}

// TestGroundingWorkerTurnHistoricalRe covers replies to a worker-driven turn
// whose --re points at an earlier human/collie message or trigger (topic
// backbinding) rather than at a competing new question delivered this turn.
// Same-topic / linked replies still ground to the turn's workers, while
// cross-topic historical targets, in-flight delivering prompts, indirect
// mixed-turn quotes, auto external source quotes, and empty-turn late replies
// must never mislabel memory-only replies as from_task.
func TestGroundingWorkerTurnHistoricalRe(t *testing.T) {
	t.Parallel()

	markDelivered := func(tr *Trigger) {
		tr.Status = "delivered"
		tr.Targets = nil
	}

	t.Run("single worker turn with --re to historical human entry stays from_task", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		u1 := sp.addEntryLocked("user", mainThread, "帮我看看登录", "", "")
		// The human question was delivered and answered in an earlier turn.
		tUser := sp.ingestLocked("chat", mainThread, "you", "帮我看看登录", "", "", u1.ID)
		markDelivered(tUser)
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		// The current turn is driven purely by the worker report.
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tWkA.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		e, warn := sp.replyWithTopicWorkerGrounding(mainThread, "登录态已经修好了。", u1.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if warn != "" || e.Re == nil || e.Re.Entry != u1.ID {
			t.Fatalf("expected clean historical entry quote for %s, got warn=%q re=%+v", u1.ID, warn, e.Re)
		}
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeFromTask || e.Grounding.Worker != "wk-alpha" {
			t.Fatalf("single worker turn + historical --re = %+v, want from_task/wk-alpha (never memory)", e.Grounding)
		}
	})

	t.Run("single worker turn with --re to delivered historical chat trigger stays from_task", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		u1 := sp.addEntryLocked("user", mainThread, "帮我看看登录", "", "")
		tUser := sp.ingestLocked("chat", mainThread, "you", "帮我看看登录", "", "", u1.ID)
		markDelivered(tUser)
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tWkA.ID}
		hasHistory := sp.routerHasDeliveryHistoryLocked()
		sp.mu.Unlock()

		if !hasHistory {
			t.Fatalf("expected routerHasDeliveryHistoryLocked()=true so queued triggers would be rejected")
		}
		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		e, warn := sp.replyWithTopicWorkerGrounding(mainThread, "登录态已经修好了。", "#"+tUser.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if warn != "" || e.Re == nil || e.Re.Entry != u1.ID {
			t.Fatalf("expected delivered historical trigger quote to resolve cleanly to %s, got warn=%q re=%+v", u1.ID, warn, e.Re)
		}
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeFromTask || e.Grounding.Worker != "wk-alpha" {
			t.Fatalf("worker turn + delivered historical trigger --re = %+v, want from_task/wk-alpha (never memory)", e.Grounding)
		}
	})

	t.Run("multi-worker batch turn with --re to historical human entry stays from_task", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		u1 := sp.addEntryLocked("user", mainThread, "帮我看看登录和账单", "", "")
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录", OriginEntry: u1.ID}
		sp.st.Workers["wk-beta"] = &Worker{Name: "wk-beta", Label: "核对账单", Thread: mainThread, Topic: "账单", OriginEntry: u1.ID}
		tUser := sp.ingestLocked("chat", mainThread, "you", "帮我看看登录和账单", "", "", u1.ID)
		markDelivered(tUser)
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		tWkB := sp.ingestLocked("worker", mainThread, "wk-beta", "账单差异已核对", "", "", "wk-beta")
		markDelivered(tWkB)
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tWkA.ID, tWkB.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "两个后台任务都已经收口。", u1.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeFromTask {
			t.Fatalf("multi-worker turn + historical --re = %+v, want from_task (never memory)", e.Grounding)
		}
		if len(e.Grounding.Evidence) != 2 || e.Grounding.Evidence[0].Worker != "wk-alpha" || e.Grounding.Evidence[1].Worker != "wk-beta" {
			t.Fatalf("want both turn workers in evidence, got %+v", e.Grounding.Evidence)
		}
	})

	t.Run("P1 pure worker turn with untagged unlinked historical --re and empty --topic must not mark from_task", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		uLogin := sp.addEntryLocked("user", mainThread, "帮我看看登录态重构", "", "")
		cLogin := sp.addEntryReplyLocked("collie", mainThread, "已派给后台任务重构登录态。", "", "", &Quote{Entry: uLogin.ID, Who: "你", Text: uLogin.Text}, nil, false)
		uBill := sp.addEntryLocked("user", mainThread, "账单服务的默认超时是多少", "", "")
		tBill := sp.ingestLocked("chat", mainThread, "you", uBill.Text, "", "", uBill.ID)
		markDelivered(tBill)
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录", OriginEntry: uLogin.ID}
		sp.st.Workers["wk-ops"] = &Worker{Name: "wk-ops", Label: "巡检节点", Thread: mainThread, Topic: "运维"}
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		tWkOps := sp.ingestLocked("worker", mainThread, "wk-ops", "节点巡检全部正常", "", "", "wk-ops")
		markDelivered(tWkOps)
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tWkA.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		// 1) Single-worker turn + --re to untagged, unlinked historical billing entry without --topic -> must stay memory.
		eBillEntry, warn := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单接口的默认超时时间是 30 秒。", uBill.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if warn != "" || eBillEntry.Re == nil || eBillEntry.Re.Entry != uBill.ID {
			t.Fatalf("unexpected quote for untagged uBill: warn=%q re=%+v", warn, eBillEntry.Re)
		}
		if eBillEntry.Grounding == nil || eBillEntry.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("untagged unlinked historical --re entry without --topic = %+v, want memory (no positive evidence for wk-alpha)", eBillEntry.Grounding)
		}
		// 2) Same with delivered historical trigger ID #tBill and empty --topic -> must stay memory.
		eBillTrig, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单接口的默认超时时间是 30 秒。", "#"+tBill.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if eBillTrig.Grounding == nil || eBillTrig.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("untagged unlinked historical --re trigger without --topic = %+v, want memory", eBillTrig.Grounding)
		}
		// 3) Also reject when wk-alpha has no OriginEntry at all.
		sp.mu.Lock()
		sp.st.Workers["wk-alpha"].OriginEntry = ""
		sp.mu.Unlock()
		eNoOrig, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单接口的默认超时时间是 30 秒。", uBill.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if eNoOrig.Grounding == nil || eNoOrig.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("untagged unlinked historical --re (worker OriginEntry empty) = %+v, want memory", eNoOrig.Grounding)
		}
		// 4) Multi-worker pure turn with untagged unlinked historical --re and empty --topic -> must stay memory.
		sp.mu.Lock()
		sp.st.Workers["wk-alpha"].OriginEntry = uLogin.ID
		sp.routerTurnTriggers = []string{tWkA.ID, tWkOps.ID}
		sp.mu.Unlock()
		eMultiUnlinked, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单接口的默认超时时间是 30 秒。", uBill.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if eMultiUnlinked.Grounding == nil || eMultiUnlinked.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("multi-worker untagged unlinked historical --re without --topic = %+v, want memory", eMultiUnlinked.Grounding)
		}
		// 5) Positive controls: origin-linked untagged user entry or collie reply quoting it still grounds to wk-alpha without --topic.
		sp.mu.Lock()
		sp.routerTurnTriggers = []string{tWkA.ID}
		sp.mu.Unlock()
		eLinkedUser, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态重构已经修复并通过测试。", uLogin.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if eLinkedUser.Grounding == nil || eLinkedUser.Grounding.Mode != GroundingModeFromTask || eLinkedUser.Grounding.Worker != "wk-alpha" {
			t.Fatalf("origin-linked untagged historical user --re = %+v, want from_task/wk-alpha", eLinkedUser.Grounding)
		}
		eLinkedCollie, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态重构已经修复并通过测试。", cLogin.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if eLinkedCollie.Grounding == nil || eLinkedCollie.Grounding.Mode != GroundingModeFromTask || eLinkedCollie.Grounding.Worker != "wk-alpha" {
			t.Fatalf("origin-linked untagged historical collie --re = %+v, want from_task/wk-alpha", eLinkedCollie.Grounding)
		}
	})

	t.Run("P1 pure worker turn with cross-topic historical --re and empty --topic must not mark from_task", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		sp.st.Workers["wk-ops"] = &Worker{Name: "wk-ops", Label: "巡检节点", Thread: mainThread, Topic: "运维"}
		uBill := sp.addEntryLocked("user", mainThread, "账单服务的默认超时是多少", "", "")
		uBill.Topic = "账单"
		tBill := sp.ingestLocked("chat", mainThread, "you", uBill.Text, "", "", uBill.ID)
		tBill.Topic = "账单"
		markDelivered(tBill)
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		tWkOps := sp.ingestLocked("worker", mainThread, "wk-ops", "节点巡检全部正常", "", "", "wk-ops")
		markDelivered(tWkOps)
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tWkA.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		// Single worker turn + cross-topic historical --re without --topic.
		eSingle, warn := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单接口的默认超时时间是 30 秒。", uBill.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if warn != "" || eSingle.Re == nil || eSingle.Re.Entry != uBill.ID {
			t.Fatalf("unexpected quote resolution: warn=%q re=%+v", warn, eSingle.Re)
		}
		if eSingle.Grounding == nil || eSingle.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("cross-topic historical --re without --topic (single worker) = %+v, want memory (must not mark from_task)", eSingle.Grounding)
		}

		// Multi-worker pure turn + cross-topic historical --re without --topic (allWorkers fallback disabled).
		sp.mu.Lock()
		sp.routerTurnTriggers = []string{tWkA.ID, tWkOps.ID}
		sp.mu.Unlock()
		eMulti, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单接口的默认超时时间是 30 秒。", uBill.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if eMulti.Grounding == nil || eMulti.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("cross-topic historical --re without --topic (multi worker) = %+v, want memory (must not fall back to allWorkers)", eMulti.Grounding)
		}
	})

	t.Run("P1 pure worker turn with cross-topic historical --re and --topic must not mark from_task", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		uBill := sp.addEntryLocked("user", mainThread, "账单服务的默认超时是多少", "", "")
		uBill.Topic = "账单"
		tBill := sp.ingestLocked("chat", mainThread, "you", uBill.Text, "", "", uBill.ID)
		tBill.Topic = "账单"
		markDelivered(tBill)
		uUntagged := sp.addEntryLocked("user", mainThread, "之前那个配置默认是多少", "", "")
		tUntagged := sp.ingestLocked("chat", mainThread, "you", uUntagged.Text, "", "", uUntagged.ID)
		markDelivered(tUntagged)
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tWkA.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		// 1) --topic matches historical entry ("账单") but conflicts with wk-alpha ("登录"): allWorkers fallback must stay disabled.
		eBillTopic, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单接口的默认超时时间是 30 秒。", uBill.ID, "", nil, false, nil, SourceMeta{}, false, "账单", false, scan)
		if eBillTopic.Grounding == nil || eBillTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("cross-topic historical --re with --topic=账单 = %+v, want memory (must not fall back to allWorkers)", eBillTopic.Grounding)
		}
		// 2) --topic tries to use wk-alpha's topic ("登录") while --re points at "账单": topicsConflict(reTopic, topic) must reject.
		eWorkerTopic, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单接口的默认超时时间是 30 秒。", uBill.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eWorkerTopic.Grounding == nil || eWorkerTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("cross-topic historical --re with --topic=登录 = %+v, want memory (topicsConflict must reject)", eWorkerTopic.Grounding)
		}
		// 3) Untagged historical entry + explicit --topic "账单" conflicting with wk-alpha ("登录"): allWorkers fallback must stay disabled.
		eUntaggedCross, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，配置默认超时是 30 秒。", uUntagged.ID, "", nil, false, nil, SourceMeta{}, false, "账单", false, scan)
		if eUntaggedCross.Grounding == nil || eUntaggedCross.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("untagged historical --re with cross --topic=账单 = %+v, want memory", eUntaggedCross.Grounding)
		}
		// 4) Second-layer worker check: even if the worker trigger carried a stale matching topic
		// ("账单"), wk-alpha's actual worker topic ("登录") conflicts with uBill ("账单") and is rejected.
		sp.mu.Lock()
		tWkA.Topic = "账单"
		sp.mu.Unlock()
		eStaleTrigTopic, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单接口的默认超时时间是 30 秒。", uBill.ID, "", nil, false, nil, SourceMeta{}, false, "账单", false, scan)
		if eStaleTrigTopic.Grounding == nil || eStaleTrigTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("stale trigger topic conflicting with workerTopicLocked = %+v, want memory", eStaleTrigTopic.Grounding)
		}
	})

	t.Run("pure worker turn with --re to historical collie entry respects inherited topic", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		uLogin := sp.addEntryLocked("user", mainThread, "排查登录问题", "", "")
		uLogin.Topic = "登录"
		cLogin := sp.addEntryReplyLocked("collie", mainThread, "已派给后台任务处理登录问题。", "", "", &Quote{Entry: uLogin.ID, Who: "你", Text: uLogin.Text}, nil, false)

		uBill := sp.addEntryLocked("user", mainThread, "账单超时默认多少", "", "")
		uBill.Topic = "账单"
		cBill := sp.addEntryReplyLocked("collie", mainThread, "上次检查账单服务超时配置为 30 秒。", "", "", &Quote{Entry: uBill.ID, Who: "你", Text: uBill.Text}, nil, false)

		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录", OriginEntry: uLogin.ID}
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tWkA.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		// Same-topic historical collie entry (inherits "登录" via cLogin.Re.Entry -> uLogin).
		eSame, warn := sp.replyWithTopicWorkerGrounding(mainThread, "登录态重构已经收口，单测全绿。", cLogin.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if warn != "" || eSame.Re == nil || eSame.Re.Entry != cLogin.ID {
			t.Fatalf("unexpected quote for historical collie entry: warn=%q re=%+v", warn, eSame.Re)
		}
		if eSame.Grounding == nil || eSame.Grounding.Mode != GroundingModeFromTask || eSame.Grounding.Worker != "wk-alpha" {
			t.Fatalf("same-topic historical collie --re = %+v, want from_task/wk-alpha", eSame.Grounding)
		}
		// Cross-topic historical collie entry (inherits "账单" via cBill.Re.Entry -> uBill), empty --topic and matching worker --topic.
		eCrossNoTopic, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单超时默认值还是 30 秒。", cBill.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if eCrossNoTopic.Grounding == nil || eCrossNoTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("cross-topic historical collie --re (no --topic) = %+v, want memory", eCrossNoTopic.Grounding)
		}
		eCrossWithTopic, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，账单超时默认值还是 30 秒。", cBill.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eCrossWithTopic.Grounding == nil || eCrossWithTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("cross-topic historical collie --re (--topic=登录) = %+v, want memory", eCrossWithTopic.Grounding)
		}
	})

	t.Run("pure worker turn with --re to historical timer or routine trigger respects trigger topic", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		tTimerCross := sp.ingestLocked("timer", mainThread, "tm-patrol", "每日巡检", "", "", "tm-patrol")
		tTimerCross.Topic = "巡检"
		markDelivered(tTimerCross)
		tTimerSame := sp.ingestLocked("timer", mainThread, "tm-login", "登录态定期回归", "", "", "tm-login")
		tTimerSame.Topic = "登录"
		markDelivered(tTimerSame)
		tRoutineCross := sp.ingestLocked("system", mainThread, "routine:"+routineMorningBrief, "晨报整理", "", "", "routine:"+routineMorningBrief)
		tRoutineCross.Topic = "晨报"
		markDelivered(tRoutineCross)
		tRoutineUntagged := sp.ingestLocked("system", mainThread, "routine:"+routineWeeklyReview, "周报整理", "", "", "routine:"+routineWeeklyReview)
		markDelivered(tRoutineUntagged)
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tWkA.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		// Historical cross-topic timer without --topic or with worker's --topic -> must not mark from_task.
		eTmCross, warn := sp.replyWithTopicWorkerGrounding(mainThread, "按上次巡检记录，各项指标保持稳定。", "#"+tTimerCross.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if warn != "" || eTmCross.Re == nil {
			t.Fatalf("expected delivered timer trigger to resolve without warning, got warn=%q re=%+v", warn, eTmCross.Re)
		}
		if eTmCross.Grounding == nil || eTmCross.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("historical cross-topic timer --re (no --topic) = %+v, want memory", eTmCross.Grounding)
		}
		eTmCrossTopic, warn := sp.replyWithTopicWorkerGrounding(mainThread, "按上次巡检记录，各项指标保持稳定。", "#"+tTimerCross.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if warn != "" || eTmCrossTopic.Re == nil {
			t.Fatalf("expected delivered timer trigger to resolve cleanly, got warn=%q re=%+v", warn, eTmCrossTopic.Re)
		}
		if eTmCrossTopic.Grounding == nil || eTmCrossTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("historical cross-topic timer --re (--topic=登录) = %+v, want memory", eTmCrossTopic.Grounding)
		}
		// Historical same-topic timer -> grounds to matching turn worker.
		eTmSame, warn := sp.replyWithTopicWorkerGrounding(mainThread, "登录态定期回归已完成，单测全部通过。", "#"+tTimerSame.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if warn != "" || eTmSame.Re == nil {
			t.Fatalf("expected same-topic timer trigger to resolve cleanly, got warn=%q re=%+v", warn, eTmSame.Re)
		}
		if eTmSame.Grounding == nil || eTmSame.Grounding.Mode != GroundingModeFromTask || eTmSame.Grounding.Worker != "wk-alpha" {
			t.Fatalf("historical same-topic timer --re = %+v, want from_task/wk-alpha", eTmSame.Grounding)
		}
		// Historical cross-topic routine -> must not mark from_task.
		eRoutCross, warn := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，晨报里的待办已经同步。", "#"+tRoutineCross.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if warn != "" || eRoutCross.Re == nil {
			t.Fatalf("expected delivered routine trigger to resolve cleanly, got warn=%q re=%+v", warn, eRoutCross.Re)
		}
		if eRoutCross.Grounding == nil || eRoutCross.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("historical cross-topic routine --re = %+v, want memory", eRoutCross.Grounding)
		}
		// Historical untagged routine with cross --topic -> allWorkers fallback disabled -> memory.
		eRoutUntaggedCross, warn := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，本周周报已经完成提交。", "#"+tRoutineUntagged.ID, "", nil, false, nil, SourceMeta{}, false, "周报", false, scan)
		if warn != "" || eRoutUntaggedCross.Re == nil {
			t.Fatalf("expected delivered untagged routine trigger to resolve cleanly, got warn=%q re=%+v", warn, eRoutUntaggedCross.Re)
		}
		if eRoutUntaggedCross.Grounding == nil || eRoutUntaggedCross.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("historical untagged routine --re with cross --topic = %+v, want memory", eRoutUntaggedCross.Grounding)
		}
		// Historical untagged routine with worker's matching --topic -> grounds to wk-alpha.
		eRoutUntaggedMatch, warn := sp.replyWithTopicWorkerGrounding(mainThread, "登录态修复已经完成并通过测试。", "#"+tRoutineUntagged.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if warn != "" || eRoutUntaggedMatch.Re == nil {
			t.Fatalf("expected delivered untagged routine trigger to resolve cleanly, got warn=%q re=%+v", warn, eRoutUntaggedMatch.Re)
		}
		if eRoutUntaggedMatch.Grounding == nil || eRoutUntaggedMatch.Grounding.Mode != GroundingModeFromTask || eRoutUntaggedMatch.Grounding.Worker != "wk-alpha" {
			t.Fatalf("historical untagged routine --re with matching --topic = %+v, want from_task/wk-alpha", eRoutUntaggedMatch.Grounding)
		}
		// Current-turn timer (in routerDelivering) with matching topic must still be intercepted as non-worker.
		sp.mu.Lock()
		tTimerCurrent := sp.ingestLocked("timer", mainThread, "tm-now", "登录巡检", "", "", "tm-now")
		tTimerCurrent.Topic = "登录"
		sp.routerDelivering = map[string]bool{tTimerCurrent.ID: true}
		sp.mu.Unlock()
		eTmCurrent, warn := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，登录巡检结果正常。", "#"+tTimerCurrent.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if warn != "" || eTmCurrent.Re == nil {
			t.Fatalf("expected delivering timer trigger to resolve cleanly, got warn=%q re=%+v", warn, eTmCurrent.Re)
		}
		if eTmCurrent.Grounding == nil || eTmCurrent.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("current-turn delivering timer --re = %+v, want memory", eTmCurrent.Grounding)
		}
	})

	t.Run("late reply when routerTurnTriggers is empty stays safe without worker guessing", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		u1 := sp.addEntryLocked("user", mainThread, "帮我看看登录", "", "")
		u1.Topic = "登录"
		tUser := sp.ingestLocked("chat", mainThread, "you", u1.Text, "", "", u1.ID)
		tUser.Topic = "登录"
		markDelivered(tUser)
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		// Turn already settled and cleared routerTurnTriggers.
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Time{}
		sp.routerTurnTriggers = nil
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		// Late reply with --re to historical entry or chat trigger (no active turn workers) -> must stay memory.
		eEntry, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态已经修复并上线。", u1.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eEntry.Grounding == nil || eEntry.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("late reply with empty routerTurnTriggers (--re entry) = %+v, want memory", eEntry.Grounding)
		}
		eChatTrig, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态已经修复并上线。", "#"+tUser.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eChatTrig.Grounding == nil || eChatTrig.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("late reply with empty routerTurnTriggers (--re chat trigger) = %+v, want memory", eChatTrig.Grounding)
		}
		// Explicit worker trigger or --worker still attributes cleanly even after routerTurnTriggers cleared.
		eWkTrig, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态已经修复并上线。", "#"+tWkA.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eWkTrig.Grounding == nil || eWkTrig.Grounding.Mode != GroundingModeFromTask || eWkTrig.Grounding.Worker != "wk-alpha" {
			t.Fatalf("late reply with explicit worker trigger = %+v, want from_task/wk-alpha", eWkTrig.Grounding)
		}
		eExplicitWk, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态已经修复并上线。", u1.ID, "wk-alpha", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eExplicitWk.Grounding == nil || eExplicitWk.Grounding.Mode != GroundingModeFromTask || eExplicitWk.Grounding.Worker != "wk-alpha" {
			t.Fatalf("late reply with explicit --worker = %+v, want from_task/wk-alpha", eExplicitWk.Grounding)
		}
	})

	t.Run("P2 concurrent routerDelivering window intercepts --re to in-flight human prompt", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		uOld := sp.addEntryLocked("user", mainThread, "帮我重构登录态", "", "")
		uOld.Topic = "登录"
		tOld := sp.ingestLocked("chat", mainThread, "you", uOld.Text, "", "", uOld.ID)
		tOld.Topic = "登录"
		markDelivered(tOld)
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		// Active worker turn is already in routerTurnTriggers.
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tWkA.ID}

		// A fresh human question in the SAME topic is mid-flight in routerDelivering
		// (Status is still "queued", not yet appended to routerTurnTriggers).
		uNew := sp.addEntryLocked("user", mainThread, "顺便问下登录 token 过期时间默认是多久", "", "")
		uNew.Topic = "登录"
		tNew := sp.ingestLocked("chat", mainThread, "you", uNew.Text, "", "", uNew.ID)
		tNew.Topic = "登录"
		sp.routerDelivering = map[string]bool{tNew.ID: true}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		// 1) --re #<in-flight trigger> accepted by resolveReplyQuoteLocked must NOT borrow wk-alpha.
		eTrig, warn := sp.replyWithTopicWorkerGrounding(mainThread, "按之前印象，登录 token 默认过期时间是 24 小时。", "#"+tNew.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if warn != "" || eTrig.Re == nil || eTrig.Re.Entry != uNew.ID {
			t.Fatalf("expected routerDelivering trigger quote to resolve cleanly to %s, got warn=%q re=%+v", uNew.ID, warn, eTrig.Re)
		}
		if eTrig.Grounding == nil || eTrig.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("in-flight routerDelivering --re trigger = %+v, want memory (must not steal wk-alpha)", eTrig.Grounding)
		}
		// 2) --re <in-flight entry> must also be intercepted via routerDelivering.
		eEnt, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前印象，登录 token 默认过期时间是 24 小时。", uNew.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eEnt.Grounding == nil || eEnt.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("in-flight routerDelivering --re entry = %+v, want memory (must not steal wk-alpha)", eEnt.Grounding)
		}
		// 3) Same-topic human trigger in routerDelivering + --re pointing to another historical
		// message (or unquoted reply) must NOT borrow wk-alpha before delivery confirms.
		eHistSameTopic, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前印象，登录 token 默认过期时间是 24 小时。", uOld.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eHistSameTopic.Grounding == nil || eHistSameTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("historical --re during same-topic routerDelivering = %+v, want memory (must not borrow wk-alpha)", eHistSameTopic.Grounding)
		}
		eUnquotedSameTopic, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前印象，登录 token 默认过期时间是 24 小时。", "", "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eUnquotedSameTopic.Grounding == nil || eUnquotedSameTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("unquoted reply during same-topic routerDelivering = %+v, want memory (must not borrow wk-alpha)", eUnquotedSameTopic.Grounding)
		}
		// 4) Explicit worker attribution still succeeds even while same-topic human prompt is delivering.
		eExplicitWorker, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态重构已经修复并通过测试。", uOld.ID, "wk-alpha", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eExplicitWorker.Grounding == nil || eExplicitWorker.Grounding.Mode != GroundingModeFromTask || eExplicitWorker.Grounding.Worker != "wk-alpha" {
			t.Fatalf("explicit --worker during same-topic routerDelivering = %+v, want from_task/wk-alpha", eExplicitWorker.Grounding)
		}
		// 5) When the in-flight routerDelivering human prompt is on a DIFFERENT topic,
		// normal same-topic worker reports quoting uOld still ground cleanly to wk-alpha.
		sp.mu.Lock()
		uOther := sp.addEntryLocked("user", mainThread, "顺便问下账单服务超时是多少", "", "")
		uOther.Topic = "账单"
		tOther := sp.ingestLocked("chat", mainThread, "you", uOther.Text, "", "", uOther.ID)
		tOther.Topic = "账单"
		sp.routerDelivering = map[string]bool{tOther.ID: true}
		sp.mu.Unlock()
		eCrossDelivering, _ := sp.replyWithTopicWorkerGrounding(mainThread, "登录态重构已经修复并通过测试。", uOld.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eCrossDelivering.Grounding == nil || eCrossDelivering.Grounding.Mode != GroundingModeFromTask || eCrossDelivering.Grounding.Worker != "wk-alpha" {
			t.Fatalf("historical --re during different-topic routerDelivering = %+v, want from_task/wk-alpha", eCrossDelivering.Grounding)
		}
	})

	t.Run("P3 mixed turn intercepts --re to older collie entry quoted by current-turn human message", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		// Earlier untagged collie entry X; current-turn human message quotes X.
		cOld := sp.addEntryLocked("collie", mainThread, "上次排查确认默认超时配置为 30 秒。", "", "")
		uFollow := sp.addEntryReplyLocked("user", mainThread, "这个超时配置目前还是 30 秒吗？", "", "", &Quote{Entry: cOld.ID, Who: "Collie", Text: cOld.Text}, nil, false)
		tFollow := sp.ingestLocked("chat", mainThread, "you", uFollow.Text, "", "", uFollow.ID)
		markDelivered(tFollow)

		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)

		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tFollow.ID, tWkA.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		// Even with --topic matching wk-alpha, quoting cOld (linked from uFollow in this turn) must be intercepted.
		eWithTopic, warn := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，目前默认值还是 30 秒。", cOld.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if warn != "" || eWithTopic.Re == nil || eWithTopic.Re.Entry != cOld.ID {
			t.Fatalf("unexpected quote for indirect collie entry: warn=%q re=%+v", warn, eWithTopic.Re)
		}
		if eWithTopic.Grounding == nil || eWithTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("mixed turn indirect --re cOld (with --topic=登录) = %+v, want memory (must not steal wk-alpha)", eWithTopic.Grounding)
		}
		eNoTopic, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，目前默认值还是 30 秒。", cOld.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if eNoTopic.Grounding == nil || eNoTopic.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("mixed turn indirect --re cOld (no --topic) = %+v, want memory", eNoTopic.Grounding)
		}
	})

	t.Run("auto external source quote without --re intercepts mixed-turn worker borrowing", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		now := time.Now()
		sp.mu.Lock()
		// Untagged external human message carrying SourceURL, delivered in this turn
		// alongside a worker spawned for it with Topic "登录".
		uExt := sp.addEntryLocked("user", mainThread, "这个工单里的默认超时配置是多少？", "", "")
		uExt.At = now.Add(-30 * time.Second)
		uExt.SourceURL = "https://example.com/tickets/42"
		uExt.SourceLabel = "Issue #42"
		tExt := sp.ingestLocked("chat", mainThread, "you", uExt.Text, "", "", uExt.ID)
		tExt.At = now.Add(-29 * time.Second)
		markDelivered(tExt)

		sp.st.Workers["wk-alpha"] = &Worker{
			Name:        "wk-alpha",
			Label:       "重构登录态",
			Thread:      mainThread,
			Topic:       "登录",
			OriginEntry: uExt.ID,
			CreatedAt:   now.Add(-20 * time.Second),
		}
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		tWkA.At = now.Add(-10 * time.Second)
		markDelivered(tWkA)

		sp.routerWasAlive = true
		sp.routerAskedAt = now.Add(-8 * time.Second)
		sp.routerTurnTriggers = []string{tExt.ID, tWkA.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		// Reply omits --re (so effReID == ""), triggers autoExternalSourceQuoteLocked
		// setting e.Re.Entry = uExt.ID, and carries --topic "登录".
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，这个接口的默认超时时间是 30 秒。", "", "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if e.Re == nil || e.Re.Entry != uExt.ID {
			t.Fatalf("expected autoExternalSourceQuoteLocked to attach quote for %s, got %+v", uExt.ID, e.Re)
		}
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("auto external source quote reply = %+v, want memory (e.Re.Entry guard must prevent borrowing wk-alpha)", e.Grounding)
		}
	})

	t.Run("P3 partial-answer residual trigger and resent chat trigger never steal next worker", func(t *testing.T) {
		// Part A: routerSettled narrows routerTurnTriggers to unanswered chat trigger
		// after a partial reply + transient error; once retry runs and a new worker
		// joins mid-turn, replying to the residual trigger/entry must not steal the worker.
		errScreen := "Reply with `collie reply`.\nError: HTTP 503 service unavailable\n❯ \n"
		_, sp, _, _ := newQuotaFallbackTestEnv(t, errScreen)
		t.Cleanup(sp.cancelRouterRetry)
		sp.routerRetryWaits = []time.Duration{time.Hour}
		base := time.Now().Add(-15 * time.Second)

		sp.mu.Lock()
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		sp.st.Workers["wk-beta"] = &Worker{Name: "wk-beta", Label: "重构登录态二期", Thread: mainThread, Topic: "登录"}
		eWkA := sp.addEntryLocked("event", mainThread, "wk-alpha 汇报完成", "wk-alpha", "")
		eWkA.At = base
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复", "", routerName, "wk-alpha")
		tWkA.At = base
		tWkA.Entry = eWkA.ID
		markDelivered(tWkA)

		uUnanswered := sp.addEntryLocked("user", mainThread, "顺便确认下配置超时默认是多少", "", "")
		uUnanswered.At = base.Add(1 * time.Second)
		tUnanswered := sp.ingestLocked("chat", mainThread, "you", uUnanswered.Text, "", routerName, uUnanswered.ID)
		tUnanswered.At = base.Add(1 * time.Second)
		markDelivered(tUnanswered)

		sp.routerWasAlive = true
		sp.routerAskedAt = base.Add(2 * time.Second)
		sp.routerAskedChat = true
		sp.routerTurnTriggers = []string{tWkA.ID, tUnanswered.ID}
		sp.routerTurnDeliverAfter = map[string]int64{
			tWkA.ID:        idNum(eWkA.ID),
			tUnanswered.ID: idNum(uUnanswered.ID),
		}
		// Turn 1 answered only wk-alpha, leaving tUnanswered open.
		eRepA := sp.addEntryReplyLocked("collie", mainThread, "wk-alpha 的登录态重构已完成。", "", "", &Quote{Worker: "wk-alpha", Entry: eWkA.ID, Who: "wk-alpha", Text: eWkA.Text}, nil, false)
		eRepA.At = base.Add(4 * time.Second)
		sp.mu.Unlock()

		sp.routerSettled(context.Background(), "w1:p1")

		sp.mu.Lock()
		retrying := sp.routerRetrying
		residual := append([]string(nil), sp.routerTurnTriggers...)
		// Simulate retry running and wk-beta arriving mid-turn.
		tWkB := sp.ingestLocked("worker", mainThread, "wk-beta", "二期改造完成", "", routerName, "wk-beta")
		markDelivered(tWkB)
		sp.routerAskedAt = time.Now().Add(-2 * time.Second)
		sp.routerTurnTriggers = append(sp.routerTurnTriggers, tWkB.ID)
		sp.mu.Unlock()

		if !retrying || len(residual) != 1 || residual[0] != tUnanswered.ID {
			t.Fatalf("expected routerSettled partial retry to keep [%s], got retrying=%v residual=%v", tUnanswered.ID, retrying, residual)
		}

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		eTrig, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，默认超时是 30 秒。", "#"+tUnanswered.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eTrig.Grounding == nil || eTrig.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("residual unanswered trigger reply (--re #trig) = %+v, want memory (must not steal wk-beta)", eTrig.Grounding)
		}
		eEnt, _ := sp.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，默认超时是 30 秒。", uUnanswered.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if eEnt.Grounding == nil || eEnt.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("residual unanswered entry reply (--re entry) = %+v, want memory (must not steal wk-beta)", eEnt.Grounding)
		}

		// Part B: Resent chat trigger (tResent in current turn, Router quotes old trigger ID #tOrig).
		sp2, _ := newGroundingTestSuper(t)
		sp2.mu.Lock()
		sp2.st.Workers["wk-beta"] = &Worker{Name: "wk-beta", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		uOrig := sp2.addEntryLocked("user", mainThread, "默认超时时间是多少", "", "")
		tOrig := sp2.ingestLocked("chat", mainThread, "you", uOrig.Text, "", routerName, uOrig.ID)
		markDelivered(tOrig)
		tResent := sp2.ingestLocked("chat", mainThread, "you", uOrig.Text, "", routerName, uOrig.ID)
		markDelivered(tResent)
		tWkB2 := sp2.ingestLocked("worker", mainThread, "wk-beta", "登录态已修复", "", routerName, "wk-beta")
		markDelivered(tWkB2)
		sp2.routerWasAlive = true
		sp2.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp2.routerTurnTriggers = []string{tResent.ID, tWkB2.ID}
		sp2.mu.Unlock()

		eResentOldID, warn := sp2.replyWithTopicWorkerGrounding(mainThread, "按之前记忆，默认超时时间是 30 秒。", "#"+tOrig.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if warn != "" || eResentOldID.Re == nil || eResentOldID.Re.Entry != uOrig.ID {
			t.Fatalf("expected old trigger ID quote to resolve to %s, got warn=%q re=%+v", uOrig.ID, warn, eResentOldID.Re)
		}
		if eResentOldID.Grounding == nil || eResentOldID.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("resent chat entry quoted via old trigger ID = %+v, want memory (must not steal wk-beta)", eResentOldID.Grounding)
		}
	})

	t.Run("mixed turn with --re to current-turn unrelated human trigger still intercepted", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		sp.st.Workers["wk-alpha"] = &Worker{Name: "wk-alpha", Label: "重构登录态", Thread: mainThread, Topic: "登录"}
		uBill := sp.addEntryLocked("user", mainThread, "顺便问下账单服务超时是多少", "", "")
		uBill.Topic = "账单"
		tUserBill := sp.ingestLocked("chat", mainThread, "you", uBill.Text, "", "", uBill.ID)
		tUserBill.Topic = "账单"
		markDelivered(tUserBill)
		tWkA := sp.ingestLocked("worker", mainThread, "wk-alpha", "登录态已修复并通过测试", "", "", "wk-alpha")
		markDelivered(tWkA)
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tUserBill.ID, tWkA.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "这个接口的默认超时时间是 30 秒左右，按之前的印象是不需要额外调整的。", tUserBill.ID, "", nil, false, nil, SourceMeta{}, false, "登录", false, scan)
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("mixed turn --re to current-turn human = %+v, want memory (must not steal wk-alpha)", e.Grounding)
		}
	})

	t.Run("pure human turn keeps original memory behavior", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		u1 := sp.addEntryLocked("user", mainThread, "这个接口的默认超时时间是多少", "", "")
		tUser := sp.ingestLocked("chat", mainThread, "you", u1.Text, "", "", u1.ID)
		markDelivered(tUser)
		sp.routerWasAlive = true
		sp.routerAskedAt = time.Now().Add(-5 * time.Second)
		sp.routerTurnTriggers = []string{tUser.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasMemory: true}
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "这个接口的默认超时时间是 30 秒左右，按之前的印象是不需要额外调整的。", tUser.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeMemory {
			t.Fatalf("pure human turn = %+v, want memory", e.Grounding)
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
		got := sp.finalizeScanGroundingLocked(sysEntry, routerTurnScan{HasTranscript: true, HasLiveCheck: true}, time.Time{}, nil, "", "")
		sp.mu.Unlock()
		if got != nil {
			t.Fatalf("system/non-collie entry %s must be exempt, got %+v", sysEntry.ID, got)
		}
	}

	// 2. Pure dispatch receipt & management op confirmation are exempt.
	sp.mu.Lock()
	if g := sp.finalizeScanGroundingLocked(&Entry{ID: "e5", Role: "collie", Text: "已派给 worker-a 处理，完成后汇报。"}, routerTurnScan{HasTranscript: true, HasDispatch: true}, time.Time{}, nil, "", ""); g != nil {
		t.Fatalf("pure dispatch receipt must be exempt, got %+v", g)
	}
	if g := sp.finalizeScanGroundingLocked(&Entry{ID: "e6", Role: "collie", Text: "已停止 worker-a 并取消该定时器。"}, routerTurnScan{HasTranscript: true, HasAdmin: true}, time.Time{}, nil, "", ""); g != nil {
		t.Fatalf("management op confirmation must be exempt, got %+v", g)
	}
	sp.mu.Unlock()

	// 3. Factual/state claims vs chitchat/opinion/discussion boundary matrix.
	claimCases := []struct {
		name       string
		text       string
		options    []string
		files      []string
		wantExempt bool
	}{
		{name: "short greeting", text: "收到，马上处理。", wantExempt: true},
		{name: "plain confirmation prose", text: strings.Repeat("好", 40), wantExempt: true},
		{name: "long design opinion discussion", text: "同意这个方向，纯文字轻提示确实更克制，不会打断聊天流。点击直接核查也比弹白卡更符合直觉，按这个方案收口就好。", wantExempt: true},
		{name: "ordered list pure opinion", text: "交互建议两点：\n1. 正常查证完全静默\n2. 异常态轻提示支持一键核查", wantExempt: true},
		{name: "pure preference decision card", text: "文案你更倾向哪种风格？", options: []string{"极简风", "详细说明"}, wantExempt: true},
		{name: "english design opinion", text: "Dropping the popover keeps the chat calm and clean. Let's keep normal checks silent.", wantExempt: true},
		{name: "short zh live status claim", text: "线上服务正常", wantExempt: false},
		{name: "contains digit", text: "端口是 7788", wantExempt: false},
		{name: "contains path", text: "改在 web/app.js 里", wantExempt: false},
		{name: "contains file extension", text: "store.go 里已经加上该字段了", wantExempt: false},
		{name: "contains backtick code", text: "跑 `go test` 已经通过了", wantExempt: false},
		{name: "zh state assertion without digits", text: "目前线上没有报错，最新提交已经合并到主分支。", wantExempt: false},
		{name: "en state assertion without digits", text: "The service is currently online and all tests passed with zero errors.", wantExempt: false},
		{name: "contains markdown table", text: "| A | B |\n|---|---|\n| 甲 | 乙 |", wantExempt: false},
		{name: "decision card with factual claim", text: "目前 7788 线上还是旧版，有 2 个任务挂起，要现在热替吗？", options: []string{"立即热替", "暂不操作"}, wantExempt: false},
		{name: "has deliverable files", text: "报告在这里", files: []string{"/tmp/report.md"}, wantExempt: false},
	}

	for _, tc := range claimCases {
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
			}, mode.scan, time.Time{}, nil, "", "")
			sp.mu.Unlock()
			if tc.wantExempt && got != nil {
				t.Fatalf("%s (%s): want exempt nil, got %+v", tc.name, mode.name, got)
			}
			if !tc.wantExempt && (got == nil || got.Mode != mode.want) {
				t.Fatalf("%s (%s): want mode %q, got %+v", tc.name, mode.name, mode.want, got)
			}
		}
	}

	// 4. Short text with live check is NOT exempt (backend retains checked; frontend stays silent).
	sp.mu.Lock()
	gotShortChecked := sp.finalizeScanGroundingLocked(&Entry{ID: "e-ok", Role: "collie", Text: "搞定了。"}, routerTurnScan{
		HasTranscript: true,
		HasLiveCheck:  true,
		Evidence:      []GroundingEvidence{{Kind: "command", Summary: "go test ./..."}},
	}, time.Time{}, nil, "", "")
	sp.mu.Unlock()
	if gotShortChecked == nil || gotShortChecked.Mode != GroundingModeChecked {
		t.Fatalf("short live-checked reply must retain checked mode, got %+v", gotShortChecked)
	}
}

func TestGroundingAttachmentAndImageExemptions(t *testing.T) {
	t.Parallel()

	t.Run("web screenshot upload review with numbers and CSS names is exempt", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		uShot := sp.addEntryLocked("user", mainThread, "帮我点评下这个按钮设计\n\n附件：\n/home/alex/.collie/uploads/20261209/design-shot.png", "", "")
		tShot := sp.ingestLocked("chat", mainThread, "you", uShot.Text, "", "", uShot.ID)
		sp.routerTurnTriggers = []string{tShot.ID}
		sp.mu.Unlock()

		// Router views image directly without running any tool and replies with concrete px/CSS observations.
		scan := &routerTurnScan{HasTranscript: true}
		e, _ := sp.replyWithTopicWorkerGrounding(
			mainThread,
			"截图里按钮高度大概 28px，建议压到 20px、字号 11px，放到 `.msg-acts` 左端对齐会克制很多。",
			tShot.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan,
		)
		if e.Grounding != nil {
			t.Fatalf("screenshot design review must be exempt (nil), got %+v", e.Grounding)
		}
	})

	t.Run("feishu inline image token and quoted parent screenshot are exempt", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		uImg := sp.addEntryLocked("user", mainThread, "[image:~/.collie/images/ui-card.png]\n看看这个卡片间距", "", "")
		tImg := sp.ingestLocked("chat", mainThread, "feishu", uImg.Text, "", "", uImg.ID)
		sp.routerTurnTriggers = []string{tImg.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true}
		e1, _ := sp.replyWithTopicWorkerGrounding(mainThread, "卡片上边距大约 16px，改成 6px 更紧凑。", "", "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if e1.Grounding != nil {
			t.Fatalf("inline [image:...] reply must be exempt, got %+v", e1.Grounding)
		}

		// Follow-up message quoting the earlier image message.
		sp.mu.Lock()
		uFollow := sp.addEntryReLocked("user", mainThread, "左下角那行小字颜色是不是太深了？", "", "", &Quote{Entry: uImg.ID, Who: "你", Text: uImg.Text})
		tFollow := sp.ingestLocked("chat", mainThread, "you", uFollow.Text, "", "", uFollow.ID)
		sp.routerTurnTriggers = []string{tFollow.ID}
		sp.mu.Unlock()

		e2, _ := sp.replyWithTopicWorkerGrounding(mainThread, "是的，建议把透明度降到 0.88，字号保持 11px。", tFollow.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if e2.Grounding != nil {
			t.Fatalf("follow-up quoting image message must be exempt, got %+v", e2.Grounding)
		}
	})

	t.Run("multimodal transcript [image] block exempts direct visual reply", func(t *testing.T) {
		lines := []string{
			`{"type":"user","timestamp":"2026-12-09T01:00:00Z","message":{"content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}},{"type":"text","text":"#t99 点评下布局"}]}}`,
			`{"type":"assistant","timestamp":"2026-12-09T01:00:01Z","message":{"id":"m1","content":[{"type":"tool_use","id":"tu1","name":"Bash","input":{"command":"collie reply \"间距 12px 偏大\""}}]}}`,
		}
		msgs, uc := parseTranscriptFixture(t, "claude", lines)
		scan := analyzeRouterTurnMessages(msgs, uc, 0, []string{"t99"})
		if !scan.HasUserAttachment {
			t.Fatalf("expected HasUserAttachment=true for multimodal [image] user turn, got %+v", scan)
		}
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		got := sp.finalizeScanGroundingLocked(&Entry{ID: "e-img", Role: "collie", Text: "间距 12px 偏大，建议收紧到 6px。"}, scan, time.Time{}, nil, "", "")
		sp.mu.Unlock()
		if got != nil {
			t.Fatalf("multimodal [image] turn must be exempt, got %+v", got)
		}
	})

	t.Run("mixed batch screenshot + plain factual question does not cross-exempt", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		uShot := sp.addEntryLocked("user", mainThread, "看看这张图\n\n附件：\n/tmp/shot.png", "", "")
		tShot := sp.ingestLocked("chat", mainThread, "you", uShot.Text, "", "", uShot.ID)
		uFact := sp.addEntryLocked("user", mainThread, "顺便查下 7788 当前是什么版本", "", "")
		tFact := sp.ingestLocked("chat", mainThread, "you", uFact.Text, "", "", uFact.ID)
		sp.routerTurnTriggers = []string{tShot.ID, tFact.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{HasTranscript: true, HasUserAttachment: true}
		eShot, _ := sp.replyWithTopicWorkerGrounding(mainThread, "截图里字号大约 14px，建议调小到 11px。", tShot.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if eShot.Grounding != nil {
			t.Fatalf("reply to screenshot trigger must be exempt, got %+v", eShot.Grounding)
		}
		eFact, _ := sp.replyWithTopicWorkerGrounding(mainThread, "7788 线上目前跑的是 v0.3.5。", tFact.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if eFact.Grounding == nil || eFact.Grounding.Mode != GroundingModeNoCheck {
			t.Fatalf("reply to non-attachment factual trigger in mixed batch must still flag no_check, got %+v", eFact.Grounding)
		}
	})

	t.Run("screenshot trigger with live tool still records checked internally", func(t *testing.T) {
		sp, _ := newGroundingTestSuper(t)
		sp.mu.Lock()
		uShot := sp.addEntryLocked("user", mainThread, "对比下截图和代码\n\n附件：\n/tmp/shot.png", "", "")
		tShot := sp.ingestLocked("chat", mainThread, "you", uShot.Text, "", "", uShot.ID)
		sp.routerTurnTriggers = []string{tShot.ID}
		sp.mu.Unlock()

		scan := &routerTurnScan{
			HasTranscript:     true,
			HasUserAttachment: true,
			HasLiveCheck:      true,
			Evidence:          []GroundingEvidence{{Kind: "read", Summary: "web/css/01-conversation-composer.css"}},
		}
		e, _ := sp.replyWithTopicWorkerGrounding(mainThread, "核对过 CSS 了，目前高度是 20px。", tShot.ID, "", nil, false, nil, SourceMeta{}, false, "", false, scan)
		if e.Grounding == nil || e.Grounding.Mode != GroundingModeChecked {
			t.Fatalf("live-checked screenshot turn should retain checked mode, got %+v", e.Grounding)
		}
	})
}

func TestGroundingVerifySayPreservesReplyToAndTopic(t *testing.T) {
	t.Parallel()

	sp, srv := newGroundingTestSuper(t)
	orig, _ := sp.replyWithTopicWorkerGrounding(
		mainThread,
		"线上 7788 当前版本是 v0.3.1，最近没有报错。",
		"", "", nil, false, nil, SourceMeta{}, false, "灰度核查", false,
		&routerTurnScan{HasTranscript: true, HasMemory: true},
	)
	if orig.Grounding == nil || orig.Grounding.Mode != GroundingModeMemory {
		t.Fatalf("orig grounding = %+v, want memory", orig.Grounding)
	}

	body, _ := json.Marshal(map[string]any{
		"text":     "请实时核查上面这条回复里的关键信息，有出入直接纠正",
		"reply_to": orig.ID,
		"topic":    "灰度核查",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/super/say", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.superSay(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("superSay status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	eid, _ := resp["entry"].(string)
	tid, _ := resp["trigger"].(string)
	sp.mu.Lock()
	ent := sp.findEntryLocked(eid)
	trig := sp.findTriggerLocked(tid)
	sp.mu.Unlock()
	if ent == nil || ent.Re == nil || ent.Re.Entry != orig.ID {
		t.Fatalf("verify say entry = %+v, want Re.Entry=%s", ent, orig.ID)
	}
	if ent.Topic != "灰度核查" {
		t.Fatalf("verify say entry topic = %q, want 灰度核查", ent.Topic)
	}
	if trig == nil || trig.Topic != "灰度核查" {
		t.Fatalf("verify say trigger = %+v, want Topic=灰度核查", trig)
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

func TestGroundingMinimalFrontendContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)

	root := filepath.Join("..", "..")
	script := `
const fs = require("fs");
const assert = require("assert/strict");

const appJS = require("./scripts/web-bundle.cjs").readWebAppJS();
const appCSS = require("./scripts/web-bundle.cjs").readWebAppCSS();
const demoJS = fs.readFileSync("docs/demo/app.js", "utf8");
const demoCSS = fs.readFileSync("docs/demo/app.css", "utf8");
const i18nJS = fs.readFileSync("web/i18n.js", "utf8");
const demoI18nJS = fs.readFileSync("docs/demo/i18n.js", "utf8");

// 1. Popover DOM/CSS/JS and live-mode labels must be completely absent.
for (const [name, src] of [["web/app.js", appJS], ["docs/demo/app.js", demoJS]]) {
  for (const forbidden of ["grounding-popover", "grounding-pop", "toggleGroundingPopover", "groundingKindLabel", "grounding.checked", "grounding.fromTask"]) {
    assert.ok(!src.includes(forbidden), name + " must not contain " + forbidden);
  }
  assert.ok(src.includes('if (mode !== "memory" && mode !== "no_check") return null;'), name + " must silence checked/from_task/unknown");
  assert.ok(src.includes("data-grounding-verify"), name + " must wire direct click-to-verify");
  assert.ok(src.includes("reply_to: String(opts.replyTo)"), name + " must send reply_to on verify");
  assert.ok(src.includes("renderGroundingMetaHtml(e)"), name + " must place grounding meta above decision buttons");
}
for (const [name, src] of [["web/app.css", appCSS], ["docs/demo/app.css", demoCSS]]) {
  assert.ok(!src.includes(".grounding-pop"), name + " must not contain .grounding-pop styles");
  assert.ok(!src.includes(".grounding-btn.is-live"), name + " must not contain .is-live grounding styles");
  assert.ok(src.includes(".grounding-meta"), name + " must style .grounding-meta above decision buttons");
  assert.ok(src.includes("transition: opacity 150ms ease;"), name + " must restrict grounding transition to opacity only");
}
for (const [name, src] of [["web/i18n.js", i18nJS], ["docs/demo/i18n.js", demoI18nJS]]) {
  for (const forbidden of ['"grounding.checked"', '"grounding.fromTask"', '"grounding.popAria"', '"grounding.openRouter"']) {
    assert.ok(!src.includes(forbidden), name + " must not contain " + forbidden);
  }
  for (const required of ['"grounding.memory": "仅凭记忆"', '"grounding.memory": "Memory only"', '"grounding.verifying": "核查中…"', '"grounding.requested": "已请求核查"', '"grounding.verifyPrompt"']) {
    assert.ok(src.includes(required), name + " missing " + required);
  }
}

// 2. Order invariant in Collie message template: groundingMetaHtml sits strictly before optsHtml.
const renderIdx = appJS.indexOf("${attachedWorkersHtml}${groundingMetaHtml}${optsHtml}${inPlaceHtml}${renderFoot()}");
assert.ok(renderIdx > 0, "Collie message template must render groundingMetaHtml immediately before optsHtml");
`
	if out, err := runNodeTest(t, root, script); err != nil {
		t.Fatalf("TestGroundingMinimalFrontendContracts failed: %v\n%s", err, string(out))
	}
}
