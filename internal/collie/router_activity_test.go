package collie

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClassifyRouterActivitySemanticMappingAndLeakSafety(t *testing.T) {
	t.Parallel()
	now := time.Now()
	nowMs := now.UnixMilli()

	cases := []struct {
		name  string
		since time.Time
		msgs  []*Message
		want  string
	}{
		{
			name: "empty messages returns default thinking",
			msgs: nil,
			want: "",
		},
		{
			name: "read memory task file maps to memory without leaking path",
			msgs: []*Message{
				{Kind: "user", Text: "看看之前记的任务", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "Read", Category: "read", Input: "/home/alice/.config/collie/memory/tasks/secret-project.md", StartedAt: nowMs},
			},
			want: routerActivityMemory,
		},
		{
			name: "edit instructions.md maps to memory",
			msgs: []*Message{
				{Kind: "user", Text: "记住我的习惯", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "Edit", Category: "edit", Input: "memory/instructions.md", StartedAt: nowMs},
			},
			want: routerActivityMemory,
		},
		{
			name: "collie memory command maps to memory",
			msgs: []*Message{
				{Kind: "user", Text: "查记忆", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "Bash", Category: "command", Input: "collie memory search deploy", StartedAt: nowMs},
			},
			want: routerActivityMemory,
		},
		{
			name: "collie list and show map to progress without leaking worker names",
			msgs: []*Message{
				{Kind: "user", Text: "现在进展咋样", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "Bash", Category: "command", Input: "/usr/local/bin/collie show worker-secret-99", StartedAt: nowMs},
			},
			want: routerActivityProgress,
		},
		{
			name: "herdr agent read maps to progress",
			msgs: []*Message{
				{Kind: "user", Text: "看看它在干嘛", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "run_command", Category: "command", Input: "herdr pane read w1:p2", StartedAt: nowMs},
			},
			want: routerActivityProgress,
		},
		{
			name: "collie spawn maps to dispatch",
			msgs: []*Message{
				{Kind: "user", Text: "帮我修这个 bug", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "Bash", Category: "command", Input: "collie spawn --name fix-auth --cwd /repo 'fix login'", StartedAt: nowMs},
			},
			want: routerActivityDispatch,
		},
		{
			name: "compound command prioritizes reply over list",
			msgs: []*Message{
				{Kind: "user", Text: "汇报下", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "Bash", Category: "command", Input: "collie list && collie reply '一切正常'", StartedAt: nowMs},
			},
			want: routerActivityReplying,
		},
		{
			name: "assistant draft text maps to replying",
			msgs: []*Message{
				{Kind: "user", Text: "总结下", StartedAt: nowMs - 1000},
				{Kind: "assistant", Text: "正在整理最终结论…", StartedAt: nowMs},
			},
			want: routerActivityReplying,
		},
		{
			name: "general code grep with word memory does NOT misclassify as memory",
			msgs: []*Message{
				{Kind: "user", Text: "查下内存泄漏", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "grep_search", Category: "search", Input: "memory leak src/server.go", StartedAt: nowMs},
			},
			want: routerActivityReading,
		},
		{
			name: "web search maps to reading",
			msgs: []*Message{
				{Kind: "user", Text: "查下文档", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "search_web", Category: "web", Input: "go 1.24 release notes", StartedAt: nowMs},
			},
			want: routerActivityReading,
		},
		{
			name: "plan update skips to underlying active tool",
			msgs: []*Message{
				{Kind: "user", Text: "查进展", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "Bash", Category: "command", Input: "collie list", StartedAt: nowMs - 200},
				{Kind: "tool", Name: "update_steps", Input: "step 1", StartedAt: nowMs},
			},
			want: routerActivityProgress,
		},
		{
			name: "pure thought returns default empty",
			msgs: []*Message{
				{Kind: "user", Text: "怎么设计", StartedAt: nowMs - 1000},
				{Kind: "tool", Name: "Read", Category: "read", Input: "memory/notes/index.md", StartedAt: nowMs - 500},
				{Kind: "thought", Text: "Let me weigh options", StartedAt: nowMs},
			},
			want: "",
		},
		{
			name:  "previous turn tool before user message never leaks into new turn",
			since: now,
			msgs: []*Message{
				{Kind: "tool", Name: "Bash", Category: "command", Input: "collie spawn old-worker", StartedAt: nowMs - 60000},
				{Kind: "user", Text: "新问题", StartedAt: nowMs},
			},
			want: "",
		},
		{
			name:  "stale tool older than askedAt window is ignored even without user boundary",
			since: now,
			msgs: []*Message{
				{Kind: "tool", Name: "Read", Category: "read", Input: "memory/tasks/old.md", StartedAt: nowMs - 20000},
			},
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyRouterActivity(tc.msgs, tc.since)
			if got != tc.want {
				t.Fatalf("classifyRouterActivity() = %q, want %q", got, tc.want)
			}
			if got != "" && normalizeRouterActivity(got) != got {
				t.Fatalf("activity %q outside strict semantic allowlist", got)
			}
		})
	}
}

func TestRouterActivityDebounceAndZeroSideEffects(t *testing.T) {
	ctx := context.Background()
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(t.TempDir(), ".claude"))
	srv, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
		{name: routerName, paneID: "r1:p1", wsID: "r1", kind: "claude", status: "working", cwd: spDirPlaceholder(t)},
	})
	routerCwd := sp.routerDir()
	mock.mu.Lock()
	mock.panes[0].cwd = routerCwd
	mock.mu.Unlock()

	// Point router session to a real Claude JSONL transcript inside the isolated test config dir.
	sessID := "11111111-2222-3333-4444-555555555555"
	projDir := filepath.Join(srv.claudeConfigDir(), "projects", claudeProjectSlug(routerCwd))
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatalf("mkdir projDir: %v", err)
	}
	logPath := filepath.Join(projDir, sessID+".jsonl")
	appendLine := func(v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			t.Fatalf("open transcript: %v", err)
		}
		defer f.Close()
		if _, err := f.Write(append(b, '\n')); err != nil {
			t.Fatalf("write transcript: %v", err)
		}
	}

	subCh, unsub := sp.subscribe()
	defer unsub()
	drain := func() {
		for {
			select {
			case <-subCh:
			default:
				return
			}
		}
	}

	t0 := time.Now()
	sp.mu.Lock()
	sp.routerAskedAt = t0
	sp.routerAskedChat = true
	sp.dirty = false
	sp.notifyBuf = nil
	sp.mu.Unlock()

	// 1) First tool in chat turn: Read memory/instructions.md -> immediately sets "memory".
	appendLine(map[string]any{
		"type":      "assistant",
		"timestamp": t0.Format(time.RFC3339Nano),
		"message": map[string]any{
			"id": "m1",
			"content": []map[string]any{
				{"type": "tool_use", "id": "tu1", "name": "Read", "input": map[string]any{"file_path": "/secret/memory/instructions.md"}},
			},
		},
	})
	drain()
	live, _ := sp.liveAgents(ctx)
	sp.refreshRouterActivity(ctx, live, false, t0.Add(200*time.Millisecond))

	view1 := srv.superState(ctx)
	if view1.Router.TurnKind != "chat" || view1.Router.Activity != routerActivityMemory {
		t.Fatalf("expected TurnKind=chat Activity=%q, got turn_kind=%q activity=%q", routerActivityMemory, view1.Router.TurnKind, view1.Router.Activity)
	}
	select {
	case <-subCh:
	default:
		t.Fatal("expected SSE broadcast on activity change")
	}

	// Verify 0 persistence, 0 Entries, 0 Feishu/notify side effects!
	sp.mu.Lock()
	if sp.dirty {
		sp.mu.Unlock()
		t.Fatal("ephemeral router activity must NOT mark SQLite state dirty")
	}
	if len(sp.st.Entries) != 0 {
		sp.mu.Unlock()
		t.Fatalf("ephemeral router activity must NOT write sp.st.Entries, got %d", len(sp.st.Entries))
	}
	if len(sp.notifyBuf) != 0 {
		sp.mu.Unlock()
		t.Fatalf("ephemeral router activity must NOT queue Feishu/webhook notifications, got %d", len(sp.notifyBuf))
	}
	sp.mu.Unlock()

	// 2) Within 2s debounce window: tool switches to `collie list` -> stays "memory" (no flicker!).
	appendLine(map[string]any{
		"type":      "assistant",
		"timestamp": t0.Add(800 * time.Millisecond).Format(time.RFC3339Nano),
		"message": map[string]any{
			"id": "m2",
			"content": []map[string]any{
				{"type": "tool_use", "id": "tu2", "name": "Bash", "input": map[string]any{"command": "collie list"}},
			},
		},
	})
	sp.refreshRouterActivity(ctx, live, false, t0.Add(1200*time.Millisecond))
	view2 := srv.superState(ctx)
	if view2.Router.Activity != routerActivityMemory {
		t.Fatalf("activity changed inside 2s debounce window: got %q, want %q", view2.Router.Activity, routerActivityMemory)
	}

	// 3) After >=2s elapsed: switches cleanly to "progress".
	sp.refreshRouterActivity(ctx, live, false, t0.Add(2300*time.Millisecond))
	view3 := srv.superState(ctx)
	if view3.Router.Activity != routerActivityProgress {
		t.Fatalf("activity after 2s debounce = %q, want %q", view3.Router.Activity, routerActivityProgress)
	}

	// 4) Background turn (routerAskedChat=false) MUST NOT expose activity.
	sp.mu.Lock()
	sp.routerAskedChat = false
	sp.mu.Unlock()
	viewBg := srv.superState(ctx)
	if viewBg.Router.TurnKind != "background" || viewBg.Router.Activity != "" {
		t.Fatalf("background turn must not expose activity: turn_kind=%q activity=%q", viewBg.Router.TurnKind, viewBg.Router.Activity)
	}
	sp.refreshRouterActivity(ctx, live, false, t0.Add(2500*time.Millisecond))
	sp.mu.Lock()
	if sp.routerActivity != "" {
		sp.mu.Unlock()
		t.Fatalf("refreshRouterActivity must clear activity on non-chat turn, got %q", sp.routerActivity)
	}
	sp.mu.Unlock()

	// 5) Re-enter chat turn, acquire activity, then Reply clears immediately (0ms, no debounce).
	sp.mu.Lock()
	sp.routerAskedAt = t0.Add(3 * time.Second)
	sp.routerAskedChat = true
	sp.mu.Unlock()
	appendLine(map[string]any{
		"type":      "assistant",
		"timestamp": t0.Add(3200 * time.Millisecond).Format(time.RFC3339Nano),
		"message": map[string]any{
			"id": "m3",
			"content": []map[string]any{
				{"type": "tool_use", "id": "tu3", "name": "Bash", "input": map[string]any{"command": "collie spawn --name wk1 'do task'"}},
			},
		},
	})
	sp.refreshRouterActivity(ctx, live, false, t0.Add(3300*time.Millisecond))
	if got := srv.superState(ctx).Router.Activity; got != routerActivityDispatch {
		t.Fatalf("expected %q, got %q", routerActivityDispatch, got)
	}
	// Collie posts reply -> activity clears immediately, even <2s since last change!
	sp.Reply(mainThread, "已派人处理。", "", nil)
	viewReplied := srv.superState(ctx)
	if viewReplied.Router.Activity != "" {
		t.Fatalf("reply must immediately clear router activity, got %q", viewReplied.Router.Activity)
	}

	// 6) Idle transition also clears immediately (0ms).
	sp.mu.Lock()
	sp.routerAskedAt = t0.Add(5 * time.Second)
	sp.routerAskedChat = true
	sp.routerActivity = routerActivityReading
	sp.routerActivityChangedAt = t0.Add(5100 * time.Millisecond)
	sp.mu.Unlock()
	mock.setPane(routerName, "idle", "❯ ")
	liveIdle, _ := sp.liveAgents(ctx)
	sp.refreshRouterActivity(ctx, liveIdle, false, t0.Add(5200*time.Millisecond))
	if got := srv.superState(ctx).Router.Activity; got != "" {
		t.Fatalf("idle router must immediately clear activity, got %q", got)
	}
}

func spDirPlaceholder(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}
