package collie

import (
	"regexp"
	"strings"
)

// bareIPv6URLRe matches a bare URL whose host is a bracketed IPv6 literal,
// e.g. http://[2001:db8:1234:5678::abcd]:8443 (RFC 3849 documentation
// prefix) or https://[2001:db8::1]:8443/path?x=1. It deliberately requires
// the bracketed-IPv6 host form, so ordinary IPv4 URLs and Markdown links
// such as [官网主页](https://example.com) are never touched.
var bareIPv6URLRe = regexp.MustCompile(
	`[A-Za-z][A-Za-z0-9+.-]*://\[[0-9a-fA-F]{1,4}(?::[0-9a-fA-F]{0,4})+(?:%[^\]\s]+)?\](?::[0-9]{1,5})?(?:/[^\s，。；、）)】\]"'<>]*)?`,
)

// bareIPv6HostRe matches a bare bracketed IPv6 endpoint without a scheme,
// e.g. [2001:db8:1234:5678::abcd]:8443. At least one colon inside the
// brackets is required so ordinary bracketed words like [note] are safe.
var bareIPv6HostRe = regexp.MustCompile(
	`\[[0-9a-fA-F]{1,4}(?::[0-9a-fA-F]{0,4})+\](?::[0-9]{1,5})?`,
)

// sanitizeFeishuCardText strips naked IPv6 endpoints from notification text
// before it is rendered into a Feishu card. Peer request events historically
// embedded the probed peer address (a long internal IPv6 URL) directly in the
// event body, which then reached the approval card verbatim. The event source
// no longer includes the address; this is the defense-in-depth boundary for
// any other event text and for already-queued notifications.
//
// After removal it tidies wrapper punctuation that contained only the address
// (e.g. "name（http://[2001:db8::1]:8443）申请" -> "name申请") and collapses the
// leftover whitespace. Normal Chinese/English text, IPv4 endpoints and
// Markdown links are preserved.
func sanitizeFeishuCardText(s string) string {
	if s == "" {
		return s
	}
	s = bareIPv6URLRe.ReplaceAllString(s, "")
	s = bareIPv6HostRe.ReplaceAllString(s, "")

	// Remove wrapper pairs whose entire inner content is now blank. Loop
	// because nested/adjacent wrappers may need more than one pass.
	for _, pair := range [][2]string{{"（", "）"}, {"(", ")"}, {"【", "】"}, {"[", "]"}} {
		open, close := pair[0], pair[1]
		for {
			oi := strings.Index(s, open)
			if oi < 0 {
				break
			}
			rest := s[oi+len(open):]
			ci := strings.Index(rest, close)
			if ci < 0 {
				break
			}
			inner := strings.TrimSpace(rest[:ci])
			if inner != "" {
				break
			}
			s = s[:oi] + rest[ci+len(close):]
		}
	}

	// Tidy spacing left by removals around CJK punctuation and spaces.
	s = strings.ReplaceAll(s, "（ ", "（")
	s = strings.ReplaceAll(s, " ）", "）")
	s = strings.ReplaceAll(s, "【 ", "【")
	s = strings.ReplaceAll(s, " 】", "】")
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return strings.TrimSpace(s)
}
