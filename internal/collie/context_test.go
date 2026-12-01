package collie

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContextUsage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cl := filepath.Join(dir, "c.jsonl")
	os.WriteFile(cl, []byte(`{"type":"assistant","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":1000,"cache_creation_input_tokens":0,"output_tokens":5}}}
{"type":"assistant","isSidechain":true,"message":{"usage":{"input_tokens":99999}}}
{"type":"user","message":{"content":"hi"}}
{"type":"assistant","message":{"usage":{"input_tokens":731,"cache_read_input_tokens":37688,"cache_creation_input_tokens":0,"output_tokens":71}}}
`), 0o600)
	if u := contextUsage(cl, "claude", 0); u.Used != 38490 || u.Window != 200000 || u.Pct() != 19 {
		t.Fatalf("claude: %+v", u)
	}
	cx := filepath.Join(dir, "x.jsonl")
	os.WriteFile(cx, []byte(`{"type":"event_msg","payload":{"type":"token_count","info":null}}
{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":21500,"total_tokens":21619},"model_context_window":475000}}}
`), 0o600)
	if u := contextUsage(cx, "codex", 0); u.Used != 21619 || u.Window != 475000 || u.Pct() != 4 {
		t.Fatalf("codex: %+v", u)
	}

	// ACP bridge transcripts (built-in cursor and standalone local ACP plugins):
	// 1) Token counts without an explicit window use fallbackWindow (default 200k).
	cur := filepath.Join(dir, "cursor.jsonl")
	os.WriteFile(cur, []byte(`{"type":"user","text":"we should inspect usage later"}
{"type":"assistant_chunk","text":"checking usage now"}
{"ts":"2026-11-30T10:00:00Z","type":"usage","input_tokens":12000,"output_tokens":300}
`), 0o600)
	if u := contextUsage(cur, "cursor", 200000); u.Used != 12300 || u.Window != 200000 || u.Pct() != 6 {
		t.Fatalf("cursor token usage: %+v", u)
	}
	if u := contextUsage(cur, "cursor", 1000000); u.Used != 12300 || u.Window != 1000000 || u.Pct() != 1 {
		t.Fatalf("cursor 1m fallback window: %+v", u)
	}

	// 2) Explicit window/size from ACP usage_update is preserved and carried forward
	// across subsequent usage records that omit window.
	acp := filepath.Join(dir, "plugin.jsonl")
	os.WriteFile(acp, []byte(`{"type":"usage","used":53000,"size":1000000}
{"type":"usage","usage":{"inputTokens":600000,"cachedReadTokens":50000,"outputTokens":2000}}
`), 0o600)
	if u := contextUsage(acp, "acp", 200000); u.Used != 652000 || u.Window != 1000000 || u.Pct() != 65 {
		t.Fatalf("acp carry-forward window: %+v", u)
	}

	// 3) Transcript without any usage records stays zero (never guesses from prose).
	plain := filepath.Join(dir, "plain.jsonl")
	os.WriteFile(plain, []byte(`{"type":"user","text":"usage is 99%"}
{"type":"assistant_chunk","text":"ok"}
`), 0o600)
	if u := contextUsage(plain, "cursor", 200000); u.Used != 0 || u.Window != 0 || u.Pct() != 0 {
		t.Fatalf("plain acp transcript must stay zero: %+v", u)
	}
}

func TestCollieBody(t *testing.T) {
	t.Parallel()
	logged := "Another Claude session sent a message:\n" + peerEnvelope("只回复两个字：收到啦") + "\n\nThis came from another Claude session — not the user."
	if b, ok := collieBody(logged); !ok || b != "只回复两个字：收到啦" {
		t.Fatalf("got %q %v", b, ok)
	}
	if _, ok := collieBody("hello"); ok {
		t.Fatal("plain text taken as a peer message")
	}
}

func TestReplyLen(t *testing.T) {
	t.Parallel()
	if n := replyLen("file-counter 做完了：6 个文件"); n != 8 {
		t.Fatalf("replyLen = %d", n)
	}
	s := Settings{ReplyWords: 100}
	s.migrateReply()
	if s.ReplyChars != 200 || s.ReplyWords != 0 {
		t.Fatalf("migrate = %+v", s)
	}
	s = Settings{}
	s.migrateReply()
	if s.ReplyChars != 200 {
		t.Fatalf("default = %d", s.ReplyChars)
	}
}

func TestWithBypass(t *testing.T) {
	t.Parallel()
	cases := []struct {
		kind string
		ask  bool
		in   []string
		want string
	}{
		{"claude", false, []string{"--model", "opus"}, "--model opus --dangerously-skip-permissions"},
		{"antigravity", false, nil, "--dangerously-skip-permissions"},
		{"codex", false, []string{"-m", "x"}, "-m x --dangerously-bypass-approvals-and-sandbox"},
		{"claude", true, []string{"--model", "opus"}, "--model opus"},
		{"claude", false, []string{"--dangerously-skip-permissions"}, "--dangerously-skip-permissions"},
	}
	for _, c := range cases {
		if got := strings.Join(withBypass(c.in, c.kind, c.ask), " "); got != c.want {
			t.Errorf("withBypass(%v, %s, %v) = %q, want %q", c.in, c.kind, c.ask, got, c.want)
		}
	}
}

func TestCollieBodyOldHead(t *testing.T) {
	t.Parallel()
	for _, h := range append([]string{peerHead}, oldPeerHeads...) {
		s := "<cross-session-message from-name=\"Collie\">\n" + h + "\n\nBlue\n</cross-session-message>"
		if b, ok := collieBody(s); !ok || b != "Blue" {
			t.Fatalf("%q -> %q", h[:20], b)
		}
	}
}
