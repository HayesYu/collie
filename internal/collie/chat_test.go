package collie

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func parse(t *testing.T, format, data string) []*Message {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(p, []byte(data), 0o600)
	tr := newTranscript(p, format)
	tr.update()
	return tr.view()
}

func TestClaudeTranscript(t *testing.T) {
	t.Parallel()
	msgs := parse(t, "claude", `{"type":"mode","mode":"x"}
{"type":"user","message":{"content":"<command-name>/clear</command-name>"}}
{"type":"user","message":{"content":"fix the tests"}}
{"type":"assistant","message":{"id":"m1","content":[{"type":"thinking","thinking":"hm"}]}}
{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"Running them."}]}}
{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test ./..."}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"ok","is_error":false}]}}
{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"All green."}]}}
{"type":"assistant","isSidechain":true,"message":{"id":"m3","content":[{"type":"text","text":"subagent"}]}}
`)
	want := []string{"user:fix the tests", "thought:hm", "assistant:Running them.", "tool:Bash", "assistant:All green."}
	if len(msgs) != len(want) {
		t.Fatalf("got %d messages: %+v", len(msgs), msgs)
	}
	for i, m := range msgs {
		got := m.Kind + ":" + m.Text
		if m.Kind == "tool" {
			got = m.Kind + ":" + m.Name
			if m.Input != "go test ./..." || m.Output != "ok" || m.Category != "command" || m.Status != "done" || m.StepID != "tool:t1" {
				t.Errorf("tool = %+v", m)
			}
		}
		if got != want[i] {
			t.Errorf("msg %d = %q, want %q", i, got, want[i])
		}
	}
	if msgs[2].Phase != "interim" || msgs[4].Phase != "" {
		t.Errorf("expected interim phase on pre-tool assistant only: msg[2]=%q msg[4]=%q", msgs[2].Phase, msgs[4].Phase)
	}
	if msgs[0].TurnID == "" || msgs[1].TurnID != msgs[0].TurnID || msgs[4].TurnID != msgs[0].TurnID {
		t.Errorf("expected shared TurnID across turn: %+v", msgs)
	}
}

func TestCodexTranscript(t *testing.T) {
	t.Parallel()
	msgs := parse(t, "codex", `{"type":"session_meta","payload":{}}
{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"sys"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions"},{"type":"input_text","text":"<environment_context/>"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"list files"}]}}
{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"ls -la\"}","call_id":"c1"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":"a\nb"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Two files."}]}}
`)
	if len(msgs) != 3 || msgs[0].Text != "list files" || msgs[1].Input != "ls -la" || msgs[1].Output != "a\nb" || msgs[2].Text != "Two files." {
		t.Fatalf("unexpected: %+v %+v %+v", msgs[0], msgs[1], msgs[len(msgs)-1])
	}
}

func TestAgyTranscript(t *testing.T) {
	t.Parallel()
	msgs := parse(t, "agy", `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"<USER_REQUEST>\nlist files\n</USER_REQUEST>\n<ADDITIONAL_METADATA>x</ADDITIONAL_METADATA>"}
{"type":"PLANNER_RESPONSE","source":"MODEL","tool_calls":[{"name":"run_command","args":{"CommandLine":"\"ls -la\"","toolSummary":"\"List files\""}}]}
{"type":"GENERIC","source":"MODEL","content":"Created At: x\nCommand exited with code 0.\n\nCommand output:\na b"}
{"type":"SYSTEM_MESSAGE","source":"SYSTEM","content":"noise"}
{"type":"PLANNER_RESPONSE","source":"MODEL","content":"Two files."}
`)
	if len(msgs) != 3 || msgs[0].Text != "list files" || msgs[1].Input != "ls -la" || msgs[1].Error ||
		!strings.Contains(msgs[1].Output, "a b") || strings.Contains(msgs[1].Output, "Created At") || msgs[2].Text != "Two files." {
		t.Fatalf("unexpected: %+v %+v %+v", msgs[0], msgs[1], msgs[len(msgs)-1])
	}
}

func TestDoubaoTranscript(t *testing.T) {
	t.Parallel()
	msgs := parse(t, "doubao", `{"type":"user","text":"check sample.txt"}
{"type":"assistant_chunk","id":"m1","text":"我先"}
{"type":"assistant_chunk","id":"m1","text":"看看。"}
{"type":"tool","id":"t1","title":"继续处理任务中","kind":"read","status":"in_progress"}
{"type":"tool","id":"t1","title":"已读取 sample.txt","kind":"read","status":"completed","locations":["/tmp/sample.txt"],"output":"magic=42\n"}
{"type":"assistant_chunk","id":"m2","text":"结果是 42"}
{"type":"error","text":"rate limit"}
`)
	if len(msgs) != 5 {
		t.Fatalf("got %d msgs: %+v", len(msgs), msgs)
	}
	if msgs[0].Kind != "user" || msgs[0].Text != "check sample.txt" {
		t.Errorf("msg[0] = %+v", msgs[0])
	}
	if msgs[1].Kind != "assistant" || msgs[1].Text != "我先看看。" {
		t.Errorf("msg[1] = %+v", msgs[1])
	}
	if msgs[2].Kind != "tool" || msgs[2].Name != "已读取 sample.txt" || msgs[2].Input != "/tmp/sample.txt" || msgs[2].Output != "magic=42" || msgs[2].Error {
		t.Errorf("msg[2] = %+v", msgs[2])
	}
	if msgs[3].Kind != "assistant" || msgs[3].Text != "结果是 42" {
		t.Errorf("msg[3] = %+v", msgs[3])
	}
	if msgs[4].Kind != "assistant" || msgs[4].Text != "⚠ rate limit" {
		t.Errorf("msg[4] = %+v", msgs[4])
	}
}

func TestDoubaoApprovalMenuParsed(t *testing.T) {
	t.Parallel()
	screen := "────────────────────────────────────────\nDoubao 请求执行权限：Bash\n  echo hello\n\n1. Allow once\n2. Reject\nEnter number (1-2) to confirm · Esc to cancel\n"
	if !screenAsks(screen) {
		t.Fatal("screenAsks should detect doubao permission menu")
	}
	a := parseApproval(screen)
	if len(a.Choices) != 2 || a.Choices[0].Text != "1" || a.Choices[0].Label != "Allow once" || a.Choices[1].Text != "2" || a.Choices[1].Label != "Reject" {
		t.Fatalf("choices = %+v", a.Choices)
	}
	if !strings.Contains(a.Question, "echo hello") || a.Hint == "" {
		t.Fatalf("question=%q hint=%q", a.Question, a.Hint)
	}
}

func TestCursorTranscriptAndApprovalMenu(t *testing.T) {
	t.Parallel()
	msgs := parse(t, "cursor", `{"type":"user","text":"inspect build"}
{"type":"tool","id":"tc1","title":"Run shell command","kind":"execute","status":"in_progress"}
{"type":"tool","id":"tc1","title":"Run shell command","kind":"execute","status":"completed","locations":["/tmp/repo"],"output":"PASS\n"}
{"type":"assistant_chunk","id":"m1","text":"All "}
{"type":"assistant_chunk","id":"m1","text":"green."}
`)
	if len(msgs) != 3 {
		t.Fatalf("got %d msgs: %+v", len(msgs), msgs)
	}
	if msgs[0].Kind != "user" || msgs[0].Text != "inspect build" {
		t.Errorf("msg[0] = %+v", msgs[0])
	}
	if msgs[1].Kind != "tool" || msgs[1].Name != "Run shell command" || msgs[1].Input != "/tmp/repo" || msgs[1].Output != "PASS" {
		t.Errorf("msg[1] = %+v", msgs[1])
	}
	if msgs[2].Kind != "assistant" || msgs[2].Text != "All green." {
		t.Errorf("msg[2] = %+v", msgs[2])
	}

	screen := "────────────────────────────────────────\nCursor 提问：Choose target\n  Which environment?\n\n1. Staging\n2. Production\n3. Skip\nEnter number (1-3) to confirm · Esc to cancel\n"
	if !screenAsks(screen) {
		t.Fatal("screenAsks should detect cursor ask_question menu")
	}
	a := parseApproval(screen)
	if len(a.Choices) != 3 || a.Choices[1].Text != "2" || a.Choices[1].Label != "Production" {
		t.Fatalf("choices = %+v", a.Choices)
	}
}

func TestApprovalNumbered(t *testing.T) {
	t.Parallel()
	a := parseApproval("╭────╮\n│ Bash command\n│   git push origin main\n│ Do you want to proceed?\n│ ❯ 1. Yes\n│   2. Yes, and don't ask again\n│   3. No, and tell Claude what to do differently (esc)\n╰────╯")
	if len(a.Choices) != 3 || a.Choices[0].Text != "1" || !a.Choices[0].Current || a.Choices[1].Label != "Yes, and don't ask again" {
		t.Fatalf("choices = %+v", a.Choices)
	}
	if !strings.Contains(a.Question, "git push origin main") || !strings.Contains(a.Question, "proceed?") {
		t.Fatalf("question = %q", a.Question)
	}
}

func TestApprovalCursorMenu(t *testing.T) {
	t.Parallel()
	a := parseApproval(" Quick safety check: Is this a project you trust?\n\n ❯ No, exit\n   Yes, I trust this folder\n\n Enter to confirm · Esc to cancel")
	if len(a.Choices) != 2 || a.Choices[0].Label != "No, exit" || a.Choices[1].Label != "Yes, I trust this folder" {
		t.Fatalf("choices = %+v", a.Choices)
	}
	if got := strings.Join(a.Choices[1].Keys, ","); got != "down,enter" {
		t.Fatalf("keys = %s", got)
	}
	if !strings.Contains(a.Question, "trust?") || a.Hint == "" {
		t.Fatalf("question=%q hint=%q", a.Question, a.Hint)
	}
}

func TestTimerSpecs(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 17, 10, 0, 0, 0, time.Local)
	if n, _ := parseSpec("weekly sat,mon 09:00", now); n.Weekday() != time.Saturday && n.Weekday() != time.Monday {
		t.Fatalf("weekly = %v", n)
	}
	if n, _ := parseSpec("weekdays 09:00", now); n.Weekday() == time.Saturday || n.Weekday() == time.Sunday || !n.After(now) {
		t.Fatalf("weekdays = %v", n)
	}
	wt := &Timer{Spec: "weekdays 09:00", Enabled: true}
	wt.NextRun, _ = parseSpec(wt.Spec, now)
	for i := 0; i < 7; i++ {
		prev := wt.NextRun
		wt.advance(prev)
		if !wt.NextRun.After(prev) || wt.NextRun.Weekday() == time.Saturday || wt.NextRun.Weekday() == time.Sunday || wt.NextRun.Hour() != 9 {
			t.Fatalf("weekdays advance %v -> %v", prev, wt.NextRun)
		}
	}
	if _, err := parseSpec("weekly xyz 09:00", now); err == nil {
		t.Fatal("bad weekday accepted")
	}
	if n, _ := parseSpec("daily 09:00", now); n.Day() != 18 || n.Hour() != 9 {
		t.Fatalf("daily = %v", n)
	}
	if n, _ := parseSpec("every 30m", now); n.Sub(now) != 30*time.Minute {
		t.Fatalf("every = %v", n)
	}
	tm := &Timer{Spec: "in 5m", NextRun: now, Enabled: true}
	tm.advance(now)
	if tm.Enabled {
		t.Fatal("one-shot timer should disable after firing")
	}
	if _, err := parseSpec("every 10s", now); err == nil {
		t.Fatal("sub-minute intervals should be rejected")
	}
}

func TestMsgSyncPatches(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	line := func(text string) string {
		return `{"type":"user","message":{"content":"` + text + `"}}` + "\n"
	}
	os.WriteFile(p, []byte(line("one")+line("two")), 0o600)
	tr := newTranscript(p, "claude")
	tr.update()
	var ms msgSync
	first := ms.patch(tr)
	if first == nil || first.From != first.Base || len(first.Msgs) != 2 {
		t.Fatalf("first patch = %+v", first)
	}
	if ms.patch(tr) != nil {
		t.Fatal("no change should send nothing")
	}
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(line("three"))
	f.Close()
	tr.update()
	next := ms.patch(tr)
	if next == nil || next.From != 2 || len(next.Msgs) != 1 || next.Msgs[0].Text != "three" {
		t.Fatalf("append patch = %+v", next)
	}
	tr.msgs[0].Text = "changed" // a message filled in later (a tool's output)
	if p := ms.patch(tr); p == nil || p.From != 0 || len(p.Msgs) != 3 {
		t.Fatalf("change patch = %+v", p)
	}
}

func TestOpenTail(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	var b strings.Builder
	pad := strings.Repeat("x", 60000)
	for i := 0; b.Len() < 9<<20; i++ {
		b.WriteString(`{"type":"user","message":{"content":"m` + strings.Repeat("0", 6-len(itoa(i))) + itoa(i) + ` ` + pad + `"}}` + "\n")
	}
	os.WriteFile(p, []byte(b.String()), 0o600)
	full := newTranscript(p, "claude")
	full.update()
	tail := newTranscript(p, "claude")
	tail.openTail()
	if tail.offset != full.offset {
		t.Fatalf("tail stopped at %d, file ends at %d", tail.offset, full.offset)
	}
	fv, tv := full.view(), tail.view()
	if len(tv) < maxMessages/2 || fv[len(fv)-1].Text != tv[len(tv)-1].Text {
		t.Fatalf("tail view %d msgs, last %q", len(tv), tv[len(tv)-1].Text[:8])
	}
	for _, m := range tv {
		if !strings.HasPrefix(m.Text, "m") {
			t.Fatalf("partial line parsed: %q", m.Text[:20])
		}
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func TestEarlierMessagesWalkBack(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	var b strings.Builder
	pad := strings.Repeat("y", 3000)
	n := 0
	for ; b.Len() < 9<<20; n++ {
		b.WriteString(`{"type":"user","message":{"content":"m` + fmt.Sprintf("%06d", n) + ` ` + pad + `"}}` + "\n")
	}
	os.WriteFile(p, []byte(b.String()), 0o600)

	tr := newTranscript(p, "claude")
	tr.openTail()
	var got []string
	for _, m := range tr.view() {
		got = append(got, m.Text[:7])
	}
	cursor := tr.earlierCursor()
	for pages := 0; cursor > 0; pages++ {
		if pages > 100 {
			t.Fatal("never reached the top")
		}
		msgs, next := earlierMessages(p, "claude", cursor, earlierPage)
		if len(msgs) == 0 || next >= cursor {
			t.Fatalf("page %d: %d msgs, cursor %d → %d", pages, len(msgs), cursor, next)
		}
		var page []string
		for _, m := range msgs {
			page = append(page, m.Text[:7])
		}
		got, cursor = append(page, got...), next
	}
	if len(got) != n {
		t.Fatalf("walked back %d messages, the log has %d", len(got), n)
	}
	for i, s := range got {
		if s != fmt.Sprintf("m%06d", i) {
			t.Fatalf("message %d is %q", i, s)
		}
	}
}

func TestEarlierCursorShortLog(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(p, []byte(`{"type":"user","message":{"content":"hi"}}`+"\n"), 0o600)
	tr := newTranscript(p, "claude")
	tr.openTail()
	if c := tr.earlierCursor(); c != 0 {
		t.Fatalf("a short log has nothing earlier, got cursor %d", c)
	}
}

func TestActivityLine(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		// counters without a key hint (newer Claude)
		"✻ Pondering… (42s · ↓ 1.8k tokens)\n❯ ": "Pondering…|42s · ↓ 1.8k tokens",
		// Claude being interrupted (the screenshot)
		"✻ Interrupting Claude…\n\n────────\n❯ \n────────\n  ⏵⏵ auto mode on · esc to interrupt": "Interrupting Claude…",
		// Claude thinking, with the timing parenthetical
		"● Earlier output line\n\n✶ Thinking… (12s · ↓ 1.2k tokens · esc to interrupt)\n\n╭──────╮\n│ > draft │\n╰──────╯\n  ? for shortcuts": "Thinking…|12s · ↓ 1.2k tokens",
		// Codex
		// agy (from a real screen)
		"● Explored 2 files (index.md, df-check.md) (ctrl+o to expand)\n⣻  Memory structure appears clean. Creating a note file...\n────\n> Auto mode: edits & safe commands auto-approved (shift+tab to cycle)\n────\nesc to cancel        auto · Gemini 4 Carbon · high": "Memory structure appears clean. Creating a note file...",
		"• Working (5s • esc to interrupt)\n\n› Ask Codex to do anything\n\n  ⏎ send   ⇧⏎ newline": "Working|5s",
		// Claude thinking/phase word appended to counters inside parens (IMG_4807 regression)
		"✻ Osmosing... (1m 49s · ↓ 38.0k tokens · thinking)\n❯ ":               "Osmosing...|1m 49s · ↓ 38.0k tokens",
		"✶ Pondering… (12s · ↑ 420 tokens · reasoning · esc to interrupt)\n❯ ": "Pondering…|12s · ↑ 420 tokens",
		// a parenthetical of words stays in the text
		"✻ Reading (src/main.go)\n❯ ": "Reading (src/main.go)",
	}
	for in, want := range cases {
		text, meta := activityLine(in)
		got := text
		if meta != "" {
			got += "|" + meta
		}
		if got != want {
			t.Errorf("activityLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBridgeTranscriptPiAndOmp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	srv := &Server{home: dir, sup: &Super{dir: dir}}
	for _, kind := range []string{"pi", "omp"} {
		td := srv.bridgeTranscriptDir(kind)
		if err := os.MkdirAll(td, 0o700); err != nil {
			t.Fatal(err)
		}
		sid := kind + "-sess-1"
		lp := filepath.Join(td, sid+".jsonl")
		lines := strings.Join([]string{
			`{"type":"user","text":"hello ` + kind + `"}`,
			`{"type":"tool","id":"t1","title":"read","status":"in_progress","input":"README.md"}`,
			`{"type":"tool","id":"t1","title":"read","status":"completed","output":"ok"}`,
			`{"type":"assistant_chunk","id":"m1","text":"hi "}`,
			`{"type":"assistant_chunk","id":"m1","text":"there"}`,
		}, "\n") + "\n"
		if err := os.WriteFile(lp, []byte(lines), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := writeACPPaneMeta(td, acpPaneMeta{PaneID: "w1:p1", SessionID: sid, Path: lp}); err != nil {
			t.Fatal(err)
		}
		gotPath, gotFmt := srv.findTranscript(kind, "id", sid, "", dir)
		if gotPath != lp || gotFmt != kind {
			t.Fatalf("%s findTranscript(id) = %q, %q", kind, gotPath, gotFmt)
		}
		gotPath2, gotFmt2 := srv.findTranscript(kind, "", "", "w1:p1", dir)
		if gotPath2 != lp || gotFmt2 != kind {
			t.Fatalf("%s findTranscript(pane) = %q, %q", kind, gotPath2, gotFmt2)
		}
		tr := newTranscript(lp, gotFmt)
		tr.update()
		msgs := tr.view()
		if len(msgs) != 3 || msgs[0].Text != "hello "+kind || msgs[1].Name != "read" || msgs[1].Output != "ok" || msgs[2].Text != "hi there" {
			t.Fatalf("%s transcript msgs = %+v", kind, msgs)
		}
	}
}

func TestUnwrapPastedContent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain text unchanged", "fix the tests", "fix the tests"},
		{"other harness xml untouched", "<system-reminder>\nCodebase instructions\n</system-reminder>", "<system-reminder>\nCodebase instructions\n</system-reminder>"},
		{"command tag untouched", "<command-name>/clear</command-name>", "<command-name>/clear</command-name>"},
		{
			"real brief shape with id on both tags and outer whitespace",
			"\n\n<pasted_content id=\"25c2\">\n按 SKILL.md 阶段一修复硬伤（#t16416）。\n</pasted_content id=\"25c2\">\n",
			"按 SKILL.md 阶段一修复硬伤（#t16416）。",
		},
		{
			"queued follow shape without outer whitespace",
			"<pasted_content id=\"25c2\">\n[collie] Follow-up for this task\n\n#t16491 · 15:54\n去掉角标点。\n</pasted_content id=\"25c2\">",
			"[collie] Follow-up for this task\n\n#t16491 · 15:54\n去掉角标点。",
		},
		{"idless tags", "<pasted_content>\nhello\n</pasted_content>", "hello"},
		{
			"multiple envelopes concatenated",
			"<pasted_content id=\"1\">\nA\n</pasted_content><pasted_content id=\"2\">\nB\n</pasted_content>",
			"A\n\nB",
		},
		{"text around envelopes preserved", "before <pasted_content id=\"1\">mid</pasted_content> after", "before mid after"},
		{"unclosed envelope left intact", "<pasted_content id=\"1\">oops", "<pasted_content id=\"1\">oops"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := unwrapPastedContent(tc.in); got != tc.want {
				t.Errorf("unwrapPastedContent() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestClaudePastedContentMessages reproduces the #t16525 regression from the
// real fix-opt-click-jitter transcript: Collie's herdr delivers the first task
// brief and later `collie send` follow-ups through bracketed paste, which
// Claude Code logs wrapped in <pasted_content>. noise() used to swallow the
// whole wrapped string because it starts with "<", so the worker drawer showed
// neither the brief nor any follow-up.
func TestClaudePastedContentMessages(t *testing.T) {
	t.Parallel()

	briefBody := "按 ~/.gemini/config/skills/collie-release-upgrade/SKILL.md 的阶段一修复硬伤（#t16525）。\n\n" +
		"Local collaboration notes for worker \"fix-claude-pasted-msg\" (thread chat:main):\n" +
		"- When the task is done, report the outcome with collie report.\n" +
		"- Follow-up messages for this thread arrive as plain messages starting with `[collie]`."
	followBody := "[collie] Follow-up for this task\n\n#t16491 · 15:54\n顺手去掉角标点，只保留圆环自身变色。"
	blockBody := "用户手动多行粘贴的内容\n第二行"

	wrapUser := func(id, body string) string {
		return "\n\n<pasted_content id=\"" + id + "\">\n" + body + "\n</pasted_content id=\"" + id + "\">\n"
	}
	wrapQueued := func(id, body string) string {
		return "<pasted_content id=\"" + id + "\">\n" + body + "\n</pasted_content id=\"" + id + "\">"
	}

	records := []any{
		// Harness XML that must still be filtered by noise().
		map[string]any{"type": "user", "message": map[string]any{"content": "<command-name>/clear</command-name>"}},
		map[string]any{"type": "user", "message": map[string]any{"content": "<system-reminder>\nCodebase and user instructions\n</system-reminder>"}},
		// First Collie task brief: user message with a plain string content.
		map[string]any{"type": "user", "message": map[string]any{"content": wrapUser("9035", briefBody)}},
		map[string]any{"type": "assistant", "message": map[string]any{"id": "m1", "content": []any{
			map[string]any{"type": "text", "text": "收到任务，开始修复。"},
		}}},
		// Mid-turn collie send follow-up: queued_command attachment, string prompt.
		map[string]any{"type": "attachment", "attachment": map[string]any{
			"type":   "queued_command",
			"origin": map[string]any{"kind": "human"},
			"prompt": wrapQueued("25c2", followBody),
		}},
		// Manually pasted multi-line text as content blocks.
		map[string]any{"type": "user", "message": map[string]any{"content": []any{
			map[string]any{"type": "text", "text": wrapQueued("7", blockBody)},
		}}},
		// Same queued follow-up shape but with block-form prompt.
		map[string]any{"type": "attachment", "attachment": map[string]any{
			"type":   "queued_command",
			"origin": map[string]any{"kind": "human"},
			"prompt": []any{map[string]any{"type": "text", "text": wrapQueued("8", "block 形式的追发")}},
		}},
	}

	lines := make([]string, 0, len(records))
	for _, r := range records {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(b))
	}
	msgs := parse(t, "claude", strings.Join(lines, "\n")+"\n")

	var users []*Message
	for _, m := range msgs {
		if m.Kind == "user" {
			users = append(users, m)
		}
	}
	if len(users) != 4 {
		t.Fatalf("user messages = %d (%+v), want 4: brief, string follow-up, block paste, block queued follow-up", len(users), users)
	}

	want := []string{
		strings.TrimSpace(briefBody),
		strings.TrimSpace(followBody),
		blockBody,
		"block 形式的追发",
	}
	for i, w := range want {
		if users[i].Text != w {
			t.Errorf("user[%d].Text = %q, want %q", i, users[i].Text, w)
		}
		if strings.Contains(users[i].Text, "<pasted_content") || strings.HasPrefix(strings.TrimSpace(users[i].Text), "<") {
			t.Errorf("user[%d].Text still carries harness wrapper/tag: %q", i, users[i].Text)
		}
	}

	// The brief keeps its Collie collaboration footer for the frontend envelope
	// parser to fold into the "任务指令" card; only the paste tags are stripped.
	if !strings.Contains(users[0].Text, "#t16525") || !strings.Contains(users[0].Text, `Local collaboration notes for worker "fix-claude-pasted-msg"`) {
		t.Errorf("brief body lost its task/footer content: %q", users[0].Text)
	}
	if !strings.HasPrefix(users[1].Text, "[collie] Follow-up for this task") || !strings.Contains(users[1].Text, "#t16491 · 15:54") {
		t.Errorf("follow-up body not restored correctly: %q", users[1].Text)
	}

	// The assistant turn between brief and follow-up must survive in order.
	if len(msgs) != 5 || msgs[1].Kind != "assistant" || msgs[1].Text != "收到任务，开始修复。" {
		t.Fatalf("full message order = %+v, want user(brief), assistant, user(follow), user(block), user(block-queued)", msgs)
	}
}
