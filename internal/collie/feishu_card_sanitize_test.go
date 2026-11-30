package collie

import (
	"encoding/json"
	"strings"
	"testing"
)

// NOTE: all IPv6 literals below use the RFC 3849 documentation prefix
// (2001:db8::/32); never paste real peer addresses or machine labels into
// committed tests — the production leak this guards against was a real
// internal address seen in a private screenshot.

func TestSanitizeFeishuCardText(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		in      string
		want    string
		notWant []string
	}{
		{
			name: "peer request shaped like the reported card with bracketed IPv6 URL",
			in:   "测试边牧（http://[2001:db8:1234:5678::abcd]:8443）发来好狗友申请，点此审批",
			want: "测试边牧发来好狗友申请，点此审批",
			notWant: []string{
				"2001:db8", "[2001", ":8443", "http://[", "1234:5678", "abcd",
			},
		},
		{
			name:    "ipv6 url with path and query collapses surrounding spaces",
			in:      "see http://[2001:db8::1]:8443/path?x=1 now",
			want:    "see now",
			notWant: []string{"2001:db8", "[2001", ":8443"},
		},
		{
			name:    "bare bracketed ipv6 host with port without scheme",
			in:      "addr [2001:db8:1234:5678::abcd]:8443 end",
			want:    "addr end",
			notWant: []string{"2001:db8", ":8443", "1234:5678"},
		},
		{
			name:    "ipv6 zone id",
			in:      "link http://[fe80::1%25eth0]:8443/ ok",
			want:    "link ok",
			notWant: []string{"fe80", "eth0", ":8443"},
		},
		{
			name: "plain chinese notification untouched",
			in:   "收到 1 条狗友申请，通过后即可双向协作",
			want: "收到 1 条狗友申请，通过后即可双向协作",
		},
		{
			name: "markdown link to public site untouched",
			in:   "[官网主页](https://lihuanyu0w0.github.io/collie/) 欢迎查看",
			want: "[官网主页](https://lihuanyu0w0.github.io/collie/) 欢迎查看",
		},
		{
			name: "ipv4 url untouched",
			in:   "打开 http://127.0.0.1:18080 审批",
			want: "打开 http://127.0.0.1:18080 审批",
		},
		{
			name: "empty full-width wrapper tidied",
			in:   "测试边牧（）发来申请",
			want: "测试边牧发来申请",
		},
		{
			name: "ordinary bracketed note without colon kept",
			in:   "见 [abcd] 备注即可",
			want: "见 [abcd] 备注即可",
		},
		{
			name: "empty string",
			in:   "",
			want: "",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := sanitizeFeishuCardText(tc.in)
			if got != tc.want {
				t.Fatalf("sanitizeFeishuCardText(%q) = %q, want %q", tc.in, got, tc.want)
			}
			for _, bad := range tc.notWant {
				if strings.Contains(got, bad) {
					t.Fatalf("sanitized text %q still contains leaked fragment %q", got, bad)
				}
			}
		})
	}
}

// TestFeishuPeerRequestCardHasNoBareIPv6 renders a peer-request event with
// the same shape as the reported production card through both card builders
// and asserts the long IPv6 endpoint never reaches the card JSON (body or
// summary).
func TestFeishuPeerRequestCardHasNoBareIPv6(t *testing.T) {
	t.Parallel()

	peerText := "测试边牧（http://[2001:db8:1234:5678::abcd]:8443）发来好狗友申请，点此审批"
	leakFragments := []string{"2001:db8", "[2001", ":8443", "http://[", "1234:5678", "abcd"}

	assertCardClean := func(t *testing.T, raw string) {
		t.Helper()
		for _, bad := range leakFragments {
			if strings.Contains(raw, bad) {
				t.Fatalf("card JSON leaks IPv6 fragment %q:\n%s", bad, raw)
			}
		}
		if !strings.Contains(raw, "测试边牧") {
			t.Fatalf("card lost the pal nickname:\n%s", raw)
		}
		if !strings.Contains(raw, "发来好狗友申请") {
			t.Fatalf("card lost the request wording:\n%s", raw)
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatalf("card JSON invalid: %v\n%s", err, raw)
		}
		cfg, _ := doc["config"].(map[string]any)
		summary, _ := cfg["summary"].(map[string]any)["content"].(string)
		for _, bad := range leakFragments {
			if strings.Contains(summary, bad) {
				t.Fatalf("card summary leaks IPv6 fragment %q: %q", bad, summary)
			}
		}
	}

	// Single-entry Schema 2.0 card (the peer approval card path).
	entry := &Entry{ID: "e_peer_req_ipv6", Text: peerText, Tone: "blocked"}
	card := buildFeishuEntryCardWithMention(entry, "http://127.0.0.1:18080/?t=test-token", "", "")
	rawEntry, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	assertCardClean(t, string(rawEntry))

	// Batch / notices card path (larkCard + optional mention prepend).
	ns := []notice{{tone: "blocked", text: peerText}}
	rawNotices := buildFeishuNoticesCard(ns, "http://127.0.0.1:18080", "")
	assertCardClean(t, rawNotices)

	// The plain builder wrapper used elsewhere shares the same sanitization.
	rawPlain, err := json.Marshal(buildFeishuEntryCard(entry, "http://127.0.0.1:18080", ""))
	if err != nil {
		t.Fatal(err)
	}
	assertCardClean(t, string(rawPlain))
}
