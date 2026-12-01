package collie

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"
)

func TestCleanSourceMetaSecurity(t *testing.T) {
	t.Parallel()

	// Label normalization: whitespace collapse, control-char strip, rune cap.
	if got := cleanSourceLabel("  Bridge\t·\n#ops\x00\x1b  "); got != "Bridge · #ops" {
		t.Fatalf("cleanSourceLabel control/ws = %q, want %q", got, "Bridge · #ops")
	}
	longLabel := strings.Repeat("桥接频道", 30) // 120 CJK runes
	clipped := cleanSourceLabel(longLabel)
	if !utf8.ValidString(clipped) || utf8.RuneCountInString(clipped) != sourceLabelMaxRunes {
		t.Fatalf("clipped label runes=%d valid=%v, want %d", utf8.RuneCountInString(clipped), utf8.ValidString(clipped), sourceLabelMaxRunes)
	}

	// Strict http(s):// allowlist.
	validURLs := []struct {
		in, want string
	}{
		{"https://chat.example.com/channels/ops/messages/42?tab=thread#m9", "https://chat.example.com/channels/ops/messages/42?tab=thread#m9"},
		{"HTTP://Bridge.Example.org:8080/thread/7", "http://Bridge.Example.org:8080/thread/7"},
		{"  https://[::1]:8443/msg/1  ", "https://[::1]:8443/msg/1"},
	}
	for _, tc := range validURLs {
		if got := cleanSourceURL(tc.in); got != tc.want {
			t.Errorf("cleanSourceURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalidURLs := []string{
		"",
		"   ",
		"javascript:alert(1)",
		"  JaVaScRiPt:alert(document.domain)",
		"java\nscript:alert(1)",
		"java\tscript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"vbscript:msgbox(1)",
		"file:///etc/passwd",
		"ftp://files.example.com/a",
		"mailto:user@example.com",
		"blob:https://example.com/abc",
		"customapp://open?id=1",
		"//evil.example.com/path",
		"/relative/path",
		"https://",
		"http://:8080/no-host",
		"https://user:pass@example.com/secret",
		"https://example.com/space here",
		"https://example.com/" + strings.Repeat("a", sourceURLMaxBytes+10),
	}
	for _, bad := range invalidURLs {
		if got := cleanSourceURL(bad); got != "" {
			t.Errorf("cleanSourceURL(%q) = %q, want empty", bad, got)
		}
	}

	// Handoff flag must be cleared whenever URL is missing or stripped as unsafe.
	smBad := cleanSourceMeta(SourceMeta{Label: "Webhook · CI", URL: "javascript:alert(1)", Handoff: true})
	if smBad.Label != "Webhook · CI" || smBad.URL != "" || smBad.Handoff {
		t.Fatalf("cleanSourceMeta unsafe URL = %+v", smBad)
	}
	smGood := cleanSourceMeta(SourceMeta{Label: "Bridge · #ops", URL: "https://chat.example.com/m/1", Handoff: true})
	if smGood.Label != "Bridge · #ops" || smGood.URL != "https://chat.example.com/m/1" || !smGood.Handoff {
		t.Fatalf("cleanSourceMeta valid = %+v", smGood)
	}
}

func TestSourceBadgeSQLiteMigrationAndRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "herd.db")

	// 1) Simulate a legacy SQLite DB created before source_label/source_url/source_handoff/claps columns existed.
	legacy, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`
		CREATE TABLE entries (id TEXT PRIMARY KEY, n INTEGER NOT NULL, at INTEGER NOT NULL, thread TEXT NOT NULL, data TEXT NOT NULL);
		CREATE INDEX entries_thread ON entries(thread, n);
	`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	legacyEntry := &Entry{ID: "e1", Role: "user", Thread: mainThread, Text: "legacy message", At: now.Add(-10 * time.Minute)}
	b, _ := json.Marshal(legacyEntry)
	if _, err := legacy.Exec(`INSERT INTO entries(id,n,at,thread,data) VALUES(?,?,?,?,?)`,
		legacyEntry.ID, idNum(legacyEntry.ID), legacyEntry.At.Unix(), legacyEntry.Thread, string(b)); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	// 2) Open via openDB twice to verify lossless & idempotent migration.
	db, err := openDB(dbPath)
	if err != nil {
		t.Fatalf("first openDB: %v", err)
	}
	for _, col := range []string{"source_label", "source_url", "source_handoff"} {
		ok, err := tableHasColumn(db, "entries", col)
		if err != nil || !ok {
			t.Fatalf("entries column %q missing after migration (ok=%v err=%v)", col, ok, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openDB(dbPath)
	if err != nil {
		t.Fatalf("second openDB (idempotency): %v", err)
	}
	defer db.Close()

	st, err := loadState(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Entries) != 1 || st.Entries[0].SourceLabel != "" || st.Entries[0].SourceURL != "" || st.Entries[0].SourceHandoff {
		t.Fatalf("legacy entry mismatch: %+v", st.Entries)
	}

	// 3) Persist new entries (handoff link, label-only, and unsafe URL) and reload via loadState + history queries.
	st.Seq = 4
	st.Entries = append(st.Entries,
		&Entry{
			ID:            "e2",
			Role:          "user",
			Thread:        mainThread,
			Text:          "deployment alert in ops",
			At:            now.Add(-5 * time.Minute),
			SourceLabel:   "Bridge · #ops",
			SourceURL:     "https://chat.example.com/c/ops/m/2",
			SourceHandoff: true,
		},
		&Entry{
			ID:          "e3",
			Role:        "user",
			Thread:      mainThread,
			Text:        "webhook status only",
			At:          now.Add(-4 * time.Minute),
			SourceLabel: "Webhook · Build",
		},
		&Entry{
			ID:            "e4",
			Role:          "collie",
			Thread:        mainThread,
			Text:          "unsafe link must be stripped on save and load",
			At:            now.Add(-3 * time.Minute),
			SourceLabel:   "Chat · #security",
			SourceURL:     "javascript:alert(1)",
			SourceHandoff: true,
		},
	)
	if err := saveState(db, st, nil); err != nil {
		t.Fatal(err)
	}

	// Verify SQLite columns match cleaned values.
	var colLabel, colURL string
	var colHandoff int
	if err := db.QueryRow(`SELECT source_label, source_url, source_handoff FROM entries WHERE id='e2'`).Scan(&colLabel, &colURL, &colHandoff); err != nil {
		t.Fatal(err)
	}
	if colLabel != "Bridge · #ops" || colURL != "https://chat.example.com/c/ops/m/2" || colHandoff != 1 {
		t.Fatalf("e2 columns = (%q, %q, %d)", colLabel, colURL, colHandoff)
	}
	if err := db.QueryRow(`SELECT source_label, source_url, source_handoff FROM entries WHERE id='e4'`).Scan(&colLabel, &colURL, &colHandoff); err != nil {
		t.Fatal(err)
	}
	if colLabel != "Chat · #security" || colURL != "" || colHandoff != 0 {
		t.Fatalf("e4 unsafe URL columns = (%q, %q, %d), want stripped", colLabel, colURL, colHandoff)
	}

	// Reload through loadState, entryHistory, entryHistoryUntil, and threadEntries.
	reloaded, err := loadState(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Entries) != 4 {
		t.Fatalf("reloaded len=%d, want 4", len(reloaded.Entries))
	}
	if reloaded.Entries[1].SourceLabel != "Bridge · #ops" || reloaded.Entries[1].SourceURL != "https://chat.example.com/c/ops/m/2" || !reloaded.Entries[1].SourceHandoff {
		t.Fatalf("reloaded e2 = %+v", reloaded.Entries[1])
	}
	if reloaded.Entries[2].SourceLabel != "Webhook · Build" || reloaded.Entries[2].SourceURL != "" || reloaded.Entries[2].SourceHandoff {
		t.Fatalf("reloaded e3 = %+v", reloaded.Entries[2])
	}
	if reloaded.Entries[3].SourceLabel != "Chat · #security" || reloaded.Entries[3].SourceURL != "" || reloaded.Entries[3].SourceHandoff {
		t.Fatalf("reloaded e4 = %+v", reloaded.Entries[3])
	}

	hist := entryHistory(db, mainThread, 4, 10)
	if len(hist) != 3 || hist[1].ID != "e2" || hist[1].SourceURL != "https://chat.example.com/c/ops/m/2" || !hist[1].SourceHandoff {
		t.Fatalf("entryHistory mismatch: %+v", hist)
	}
	until, _ := entryHistoryUntil(db, mainThread, 4, 2, 1, 10)
	if len(until) < 2 || until[1].ID != "e2" || until[1].SourceLabel != "Bridge · #ops" {
		t.Fatalf("entryHistoryUntil mismatch: %+v", until)
	}
}

func TestSourceBadgeAPISSEHistorySearch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	st, err := loadState(db, dir)
	if err != nil {
		t.Fatal(err)
	}
	herdr := newHerdr(filepath.Join(dir, "missing-herdr.sock"), "devbox", dir)
	herdr.local.conn.dial = func(context.Context) (net.Conn, error) { return nil, errors.New("offline") }
	srv := &Server{
		herdr: herdr,
		token: "test-tok",
		home:  dir,
		web:   fstest.MapFS{},
		auths: newAuth(db, "test-tok"),
	}
	sp := &Super{s: srv, db: db, dir: dir, st: st, subs: map[chan struct{}]bool{}}
	srv.sup = sp
	ts := httptest.NewServer(srv.Routes())
	defer ts.Close()

	call := func(method, path string, body any) (int, []byte) {
		t.Helper()
		var rd *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		} else {
			rd = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, ts.URL+path, rd)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer test-tok")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.Bytes()
	}

	// 1) POST /api/super/say with valid https source_url + source_handoff.
	code, raw := call("POST", "/api/super/say", map[string]any{
		"text":           "Please check the canary latency spike.",
		"source_label":   "Bridge · #ops",
		"source_url":     "https://chat.example.com/channels/ops/msg/701",
		"source_handoff": true,
	})
	if code != 200 {
		t.Fatalf("say 1 status=%d body=%s", code, raw)
	}
	var say1 struct {
		Entry string `json:"entry"`
	}
	_ = json.Unmarshal(raw, &say1)

	// 2) POST /api/super/say with unsafe javascript: URL -> stripped safely.
	code, raw = call("POST", "/api/super/say", map[string]any{
		"text":           "Alert from webhook without safe link.",
		"source_label":   "Webhook · Monitor",
		"source_url":     "javascript:alert(1)",
		"source_handoff": true,
	})
	if code != 200 {
		t.Fatalf("say 2 status=%d body=%s", code, raw)
	}

	// 3) POST /api/super/say plain message without source metadata.
	code, raw = call("POST", "/api/super/say", map[string]any{
		"text": "Normal direct message from web.",
	})
	if code != 200 {
		t.Fatalf("say 3 status=%d body=%s", code, raw)
	}

	// 4) POST /api/super/reply quoting say1 -> Quote inherits parent source_label/source_url/source_handoff.
	code, raw = call("POST", "/api/super/reply", map[string]any{
		"text": "Canary p99 recovered to 24ms after rolling back build 42.",
		"re":   say1.Entry,
	})
	if code != 200 {
		t.Fatalf("reply 1 status=%d body=%s", code, raw)
	}

	// 5) POST /api/super/reply with its own source_label + source_url (normal web link, non-handoff).
	code, raw = call("POST", "/api/super/reply", map[string]any{
		"text":         "Synced review summary to pull request.",
		"source_label": "Chat · #reviews",
		"source_url":   "https://code.example.com/org/repo/pull/88",
	})
	if code != 200 {
		t.Fatalf("reply 2 status=%d body=%s", code, raw)
	}

	// Verify GET /api/super snapshot.
	code, raw = call("GET", "/api/super", nil)
	if code != 200 {
		t.Fatalf("GET /api/super status=%d", code)
	}
	if strings.Contains(string(raw), "javascript:") {
		t.Fatalf("unsafe javascript: URL leaked in snapshot: %s", raw)
	}
	var snap superView
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Entries) != 5 {
		t.Fatalf("entries len=%d, want 5", len(snap.Entries))
	}
	if snap.Entries[0].SourceLabel != "Bridge · #ops" || snap.Entries[0].SourceURL != "https://chat.example.com/channels/ops/msg/701" || !snap.Entries[0].SourceHandoff {
		t.Fatalf("entry 0 mismatch: %+v", snap.Entries[0])
	}
	if snap.Entries[1].SourceLabel != "Webhook · Monitor" || snap.Entries[1].SourceURL != "" || snap.Entries[1].SourceHandoff {
		t.Fatalf("entry 1 unsafe URL not stripped: %+v", snap.Entries[1])
	}
	if snap.Entries[2].SourceLabel != "" || snap.Entries[2].SourceURL != "" || snap.Entries[2].SourceHandoff {
		t.Fatalf("entry 2 plain message unexpectedly had source fields: %+v", snap.Entries[2])
	}
	if snap.Entries[3].Re == nil || snap.Entries[3].Re.SourceLabel != "Bridge · #ops" || snap.Entries[3].Re.SourceURL != "https://chat.example.com/channels/ops/msg/701" || !snap.Entries[3].Re.SourceHandoff {
		t.Fatalf("entry 3 quote did not inherit parent source meta: %+v", snap.Entries[3].Re)
	}
	if snap.Entries[4].SourceLabel != "Chat · #reviews" || snap.Entries[4].SourceURL != "https://code.example.com/org/repo/pull/88" || snap.Entries[4].SourceHandoff {
		t.Fatalf("entry 4 reply source meta mismatch: %+v", snap.Entries[4])
	}

	// Verify SSE /api/super/events transmits source fields and zero javascript: URLs.
	sseCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, "GET", ts.URL+"/api/super/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.Header.Set("Authorization", "Bearer test-tok")
	sseResp, err := ts.Client().Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	sc := bufio.NewScanner(sseResp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var ssePayload string
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: ") {
			ssePayload = strings.TrimPrefix(line, "data: ")
			break
		}
	}
	if ssePayload == "" {
		t.Fatalf("SSE did not yield super snapshot payload")
	}
	if !strings.Contains(ssePayload, `"source_label":"Bridge · #ops"`) ||
		!strings.Contains(ssePayload, `"source_url":"https://chat.example.com/channels/ops/msg/701"`) ||
		!strings.Contains(ssePayload, `"source_handoff":true`) ||
		strings.Contains(ssePayload, "javascript:") {
		t.Fatalf("unexpected SSE payload: %s", ssePayload)
	}

	// Verify /api/super/earlier pagination returns persisted source metadata from SQLite.
	lastID := snap.Entries[len(snap.Entries)-1].ID
	code, raw = call("GET", "/api/super/earlier?before="+url.QueryEscape(lastID), nil)
	if code != 200 {
		t.Fatalf("GET /api/super/earlier status=%d body=%s", code, raw)
	}
	var earlier struct {
		Entries []*Entry `json:"entries"`
	}
	if err := json.Unmarshal(raw, &earlier); err != nil {
		t.Fatal(err)
	}
	if len(earlier.Entries) != 4 || earlier.Entries[0].SourceLabel != "Bridge · #ops" || earlier.Entries[0].SourceURL != "https://chat.example.com/channels/ops/msg/701" || !earlier.Entries[0].SourceHandoff {
		t.Fatalf("earlier entries mismatch: %+v", earlier.Entries)
	}

	// Verify /api/super/search matches by source_label and exposes source metadata on SearchHit.
	code, raw = call("GET", "/api/super/search?q="+url.QueryEscape("Bridge #ops"), nil)
	if code != 200 {
		t.Fatalf("GET /api/super/search status=%d body=%s", code, raw)
	}
	var sr SearchResult
	if err := json.Unmarshal(raw, &sr); err != nil {
		t.Fatal(err)
	}
	if sr.Total != 1 || len(sr.Results) != 1 || sr.Results[0].ID != say1.Entry ||
		sr.Results[0].SourceLabel != "Bridge · #ops" ||
		sr.Results[0].SourceURL != "https://chat.example.com/channels/ops/msg/701" ||
		!sr.Results[0].SourceHandoff {
		t.Fatalf("search hit mismatch: %+v", sr)
	}
}

func TestParseSayAndReplySourceFlags(t *testing.T) {
	t.Parallel()

	// Flags before and after positional message for `collie say`.
	sayBody, err := parseSay([]string{
		"hello", "from", "bridge",
		"--source-label", "Bridge · #ops",
		"--source-url", "https://chat.example.com/c/1",
		"--source-handoff",
	}, nil, true)
	if err != nil {
		t.Fatalf("parseSay: %v", err)
	}
	if sayBody["text"] != "hello from bridge" ||
		sayBody["source_label"] != "Bridge · #ops" ||
		sayBody["source_url"] != "https://chat.example.com/c/1" ||
		sayBody["source_handoff"] != true {
		t.Fatalf("parseSay body = %#v", sayBody)
	}

	// Piped stdin for `collie say`.
	sayStdin, err := parseSay([]string{"--source-label", "Webhook · CI"}, strings.NewReader("build passed"), false)
	if err != nil {
		t.Fatalf("parseSay stdin: %v", err)
	}
	if sayStdin["text"] != "build passed" || sayStdin["source_label"] != "Webhook · CI" {
		t.Fatalf("parseSay stdin body = %#v", sayStdin)
	}

	// Flags before and after positional text for `collie reply`.
	replyBody, err := parseReply([]string{
		"--re", "e12",
		"Fixed the cache key.",
		"--source-label", "Chat · #eng",
		"--source-url", "https://chat.example.com/c/2",
		"--source-handoff",
	}, nil, true)
	if err != nil {
		t.Fatalf("parseReply: %v", err)
	}
	if replyBody["text"] != "Fixed the cache key." ||
		replyBody["re"] != "e12" ||
		replyBody["source_label"] != "Chat · #eng" ||
		replyBody["source_url"] != "https://chat.example.com/c/2" ||
		replyBody["source_handoff"] != true {
		t.Fatalf("parseReply body = %#v", replyBody)
	}
}

func TestSourceBadgeWebContract(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const appSrc = fs.readFileSync("web/app.js", "utf8");
const cacheSrc = fs.readFileSync("web/cache.js", "utf8");

// 1) Zero TDZ: core source-badge & handoff helpers must be hoisted function declarations.
for (const fn of [
  "cleanSourceBadgeLabel",
  "parseSafeSourceUrl",
  "renderSourceBadgeHtml",
  "resolveEntrySourceTarget",
  "renderCopyOpenBtnHtml",
  "copyTextForGesture",
  "isIOSWebKit",
  "openViaGestureAnchor",
  "closePendingHandoff",
  "trackHandoffWindow",
  "openHandoffExternalUrl",
  "openSafeExternalUrl",
]) {
  assert.ok(new RegExp("\\bfunction\\s+" + fn + "\\s*\\(").test(appSrc), "must be hoisted function: " + fn);
}

// Extract helper block cleanly for isolated behavioral tests.
function extractFn(src, name) {
  const idx = src.indexOf("function " + name + "(");
  assert.ok(idx >= 0, "missing function " + name);
  let i = src.indexOf("(", idx);
  let pDepth = 0;
  for (; i < src.length; i++) {
    if (src[i] === "(") pDepth++;
    else if (src[i] === ")") { pDepth--; if (pDepth === 0) { i++; break; } }
  }
  i = src.indexOf("{", i);
  let depth = 0, inStr = "", esc = false;
  for (; i < src.length; i++) {
    const ch = src[i];
    if (esc) { esc = false; continue; }
    if (inStr) {
      if (ch === "\\") { esc = true; continue; }
      if (ch === inStr) inStr = "";
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "` + "`" + `") { inStr = ch; continue; }
    if (ch === "{") depth++;
    else if (ch === "}") { depth--; if (depth === 0) return src.slice(idx, i + 1); }
  }
  throw new Error("unclosed function " + name);
}

const helpersCode = [
  "const esc = (s) => String(s ?? '').replace(/[&<>\"']/g, (c) => ({'&':'&amp;','<':'&lt;','>':'&gt;','\"':'&quot;',\"'\":'&#39;'}[c]));",
  "const tx = (_k, zh, vars) => !vars ? zh : zh.replace(/\\{([a-zA-Z0-9_]+)\\}/g, (_, k) => String(vars[k] ?? ''));",
  "let _isStandalone = false, _isIOS = false;",
  "function isStandaloneMode() { return _isStandalone; }",
  "function isIOSWebKit() { return _isIOS; }",
  "const openedCalls = [];",
  "const fakeListeners = { focus: [], visibilitychange: [], pagehide: [] };",
  "let _docHidden = false, _docVis = 'visible', _docFocused = true;",
  "const timers = [];",
  "const window = { open(url, target, features) { const w = { url, target, features, closed: false, opener: {}, focused: false, focus() { this.focused = true; }, close() { this.closed = true; } }; openedCalls.push(w); return w; }, addEventListener(t, f) { (fakeListeners[t] ||= []).push(f); }, removeEventListener(t, f) { fakeListeners[t] = (fakeListeners[t] || []).filter(x => x !== f); } };",
  "const document = { get hidden() { return _docHidden; }, get visibilityState() { return _docVis; }, hasFocus() { return _docFocused; }, addEventListener(t, f) { (fakeListeners[t] ||= []).push(f); }, removeEventListener(t, f) { fakeListeners[t] = (fakeListeners[t] || []).filter(x => x !== f); }, body: { appendChild(el) { this.last = el; }, }, createElement(tag) { return { tag, style: {}, clicked: false, removed: false, click() { this.clicked = true; openedCalls.push({ anchorHref: this.href, target: this.target, rel: this.rel }); }, remove() { this.removed = true; } }; } };",
  "const location = { href: 'https://collie.example.com/', origin: 'https://collie.example.com' };",
  "function setTimeout(fn, ms) { const rec = { fn, ms, cleared: false }; timers.push(rec); return rec; }",
  "function clearTimeout(rec) { if (rec) rec.cleared = true; }",
  "var _pendingHandoff = null;",
  extractFn(appSrc, "cleanSourceBadgeLabel"),
  extractFn(appSrc, "parseSafeSourceUrl"),
  extractFn(appSrc, "srcExtIconHtml"),
  extractFn(appSrc, "renderSourceBadgeHtml"),
  extractFn(appSrc, "resolveEntrySourceTarget"),
  extractFn(appSrc, "renderCopyOpenBtnHtml"),
  extractFn(appSrc, "parseSafeExternalUrl"),
  extractFn(appSrc, "openViaGestureAnchor"),
  extractFn(appSrc, "closePendingHandoff"),
  extractFn(appSrc, "trackHandoffWindow"),
  extractFn(appSrc, "notifyExtLinkBlocked"),
  extractFn(appSrc, "openHandoffExternalUrl"),
  extractFn(appSrc, "openSafeExternalUrl"),
  "module.exports = { cleanSourceBadgeLabel, parseSafeSourceUrl, renderSourceBadgeHtml, resolveEntrySourceTarget, renderCopyOpenBtnHtml, openSafeExternalUrl, openHandoffExternalUrl, openedCalls, fakeListeners, timers, setEnv(o) { if ('standalone' in o) _isStandalone = o.standalone; if ('ios' in o) _isIOS = o.ios; if ('hidden' in o) _docHidden = o.hidden; if ('vis' in o) _docVis = o.vis; if ('focused' in o) _docFocused = o.focused; } };",
].join("\n");

const sandbox = { module: { exports: {} }, URL, Date, Math, Number, String, Array, Map, Set, Promise, Object, RegExp };
vm.runInNewContext(helpersCode, sandbox);
const H = sandbox.module.exports;

// 2) Badge rendering & XSS protocol filtering.
assert.strictEqual(H.renderSourceBadgeHtml({ role: "user", text: "hi" }), "", "plain entry must render no badge");
const linked = H.renderSourceBadgeHtml({ source_label: "Bridge · #ops", source_url: "https://chat.example.com/m/1", source_handoff: true });
assert.ok(linked.startsWith('<a class="src-badge is-link"'), "valid https renders link badge");
assert.ok(linked.includes('target="_blank" rel="noopener noreferrer"'), "link badge has noopener noreferrer");
assert.ok(linked.includes('data-source-handoff="1"'), "handoff badge carries data-source-handoff=1");

const badJs = H.renderSourceBadgeHtml({ source_label: "Webhook · Test", source_url: "javascript:alert(1)", source_handoff: true });
assert.ok(badJs.startsWith('<span class="src-badge"'), "javascript: URL must downgrade to non-link span");
assert.ok(!badJs.includes("href=") && !badJs.includes("javascript:"), "no href or javascript: in rendered markup");

// 3) Parent source_url inheritance for Collie replies.
const parentMap = new Map([
  ["e1", { id: "e1", role: "user", source_label: "Bridge · #ops", source_url: "https://chat.example.com/m/1", source_handoff: true }],
  ["e2", { id: "e2", role: "user", source_label: "Webhook · Only", source_url: "javascript:alert(1)" }],
]);
const tOwn = H.resolveEntrySourceTarget({ id: "e10", role: "collie", source_label: "Chat · #eng", source_url: "https://chat.example.com/m/10" }, parentMap);
assert.strictEqual(tOwn.url, "https://chat.example.com/m/10");
assert.strictEqual(tOwn.inherited, false);

const tParent = H.resolveEntrySourceTarget({ id: "e11", role: "collie", re: { entry: "e1" } }, parentMap);
assert.strictEqual(tParent.url, "https://chat.example.com/m/1");
assert.strictEqual(tParent.handoff, true);
assert.strictEqual(tParent.inherited, true);

const tTrimmedQuote = H.resolveEntrySourceTarget({ id: "e12", role: "collie", re: { entry: "e999", source_label: "Bridge · #old", source_url: "https://chat.example.com/m/999", source_handoff: true } }, parentMap);
assert.strictEqual(tTrimmedQuote.url, "https://chat.example.com/m/999");
assert.strictEqual(tTrimmedQuote.handoff, true);

assert.strictEqual(H.resolveEntrySourceTarget({ id: "e13", role: "collie", re: { entry: "e2" } }, parentMap), null, "unsafe/empty parent URL must not produce copy-open target");

const btnHtml = H.renderCopyOpenBtnHtml("e11", tParent, "main");
assert.ok(btnHtml.includes('data-copy-open="e11"') && btnHtml.includes('data-source-handoff="1"') && btnHtml.includes("复制并跳转"), "copy-open button markup");

// 4) Handoff auto-reclaim vs normal web link preservation.
H.setEnv({ standalone: false, ios: false, hidden: true, vis: "hidden", focused: false });
const normalRes = H.openSafeExternalUrl("https://code.example.com/org/repo/pull/1", { handoff: false, preserveClipboard: true });
assert.strictEqual(normalRes, true);
const normalWin = H.openedCalls.at(-1);
assert.strictEqual(normalWin.features, "noopener,noreferrer");
assert.strictEqual(normalWin.closed, false, "normal web link must NOT be auto-closed");

const handoffRes = H.openSafeExternalUrl("https://chat.example.com/handoff/1", { handoff: true, preserveClipboard: true, bgReclaimMs: 400 });
assert.strictEqual(handoffRes, true);
const handoffWin = H.openedCalls.at(-1);
assert.ok(handoffWin.features && handoffWin.features.includes("popup"), "desktop handoff uses compact launcher popup");
assert.strictEqual(handoffWin.closed, false);
// Background reclaim timer closes stub window when tab is blurred/hidden.
const reclaimTimer = H.timers.find((x) => !x.cleared && x.ms === 400);
assert.ok(reclaimTimer, "reclaim timer must be scheduled");
reclaimTimer.fn();
assert.strictEqual(handoffWin.closed, true, "handoff stub window must auto-close");

// Return-to-Collie focus/visibility reclaim in macOS PWA standalone mode.
H.setEnv({ standalone: true, ios: false, hidden: false, vis: "visible", focused: true });
H.openSafeExternalUrl("https://chat.example.com/handoff/2", { handoff: true, returnMinMs: 0 });
const pwaWin = H.openedCalls.at(-1);
assert.strictEqual(pwaWin.closed, false);
for (const fn of [...H.fakeListeners.visibilitychange]) fn();
assert.strictEqual(pwaWin.closed, true, "PWA return visibilitychange must immediately close handoff stub");

// iOS Safari / iOS PWA uses native gesture anchor (no window.open SFSafariViewController trap).
H.setEnv({ standalone: true, ios: true });
const beforeCount = H.openedCalls.length;
H.openSafeExternalUrl("https://chat.example.com/universal/3", { handoff: true });
assert.strictEqual(H.openedCalls.length, beforeCount + 1);
assert.strictEqual(H.openedCalls.at(-1).anchorHref, "https://chat.example.com/universal/3");
assert.strictEqual(H.openedCalls.at(-1).rel, "noopener noreferrer");

// 5) Snapshot cache preserves valid source metadata and drops unsafe URLs.
const cacheCtx = { window: {}, localStorage: { getItem: () => null, setItem() {}, removeItem() {} }, location: { origin: "https://collie.example.com" }, TextEncoder };
vm.runInNewContext(cacheSrc, cacheCtx);
const compacted = cacheCtx.window.__collieCache.compactPayload({
  entries: [
    {
      id: "e1", role: "user", at: "2026-12-01T00:00:00Z", text: "hi",
      source_label: "Bridge · #ops", source_url: "https://chat.example.com/m/1", source_handoff: true,
      re: { entry: "e0", who: "你", text: "prev", source_label: "Bridge · #ops", source_url: "https://chat.example.com/m/0", source_handoff: true },
    },
    {
      id: "e2", role: "user", at: "2026-12-01T00:01:00Z", text: "bad",
      source_label: "Webhook", source_url: "javascript:alert(1)", source_handoff: true,
    },
  ],
}, {});
assert.strictEqual(compacted.sup.entries[0].source_label, "Bridge · #ops");
assert.strictEqual(compacted.sup.entries[0].source_url, "https://chat.example.com/m/1");
assert.strictEqual(compacted.sup.entries[0].source_handoff, true);
assert.strictEqual(compacted.sup.entries[0].re.source_url, "https://chat.example.com/m/0");
assert.strictEqual(compacted.sup.entries[0].re.source_handoff, true);
assert.strictEqual(compacted.sup.entries[1].source_label, "Webhook");
assert.strictEqual(compacted.sup.entries[1].source_url, undefined);
assert.strictEqual(compacted.sup.entries[1].source_handoff, undefined);
console.log("source-badge web contract ok");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node web contract test failed: %v\n%s", err, out)
	}
}
