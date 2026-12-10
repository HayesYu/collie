package collie

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// cliAuthSpec describes how a human signs in to an underlying agent CLI in
// their terminal — distinct from signing in to Collie itself.
type cliAuthSpec struct {
	WebKind     string
	DisplayName string
	Bin         string
	LoginCmd    string
}

func cliAuthSpecFor(kind string) cliAuthSpec {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case "antigravity", "agy":
		// Antigravity CLI (v1.5+) rejects `agy auth login` (exit 2) and opens
		// its interactive sign-in flow when launched directly as `agy`.
		return cliAuthSpec{
			WebKind:     "antigravity",
			DisplayName: "Antigravity",
			Bin:         "agy",
			LoginCmd:    "agy",
		}
	case "claude":
		return cliAuthSpec{
			WebKind:     "claude",
			DisplayName: "Claude Code",
			Bin:         "claude",
			LoginCmd:    "claude auth login",
		}
	case "codex":
		return cliAuthSpec{
			WebKind:     "codex",
			DisplayName: "Codex",
			Bin:         "codex",
			LoginCmd:    "codex login",
		}
	case "cursor", "cursor-agent":
		return cliAuthSpec{
			WebKind:     "cursor",
			DisplayName: "Cursor",
			Bin:         "cursor-agent",
			LoginCmd:    "cursor-agent login",
		}
	case "pi":
		return cliAuthSpec{
			WebKind:     "pi",
			DisplayName: "Pi",
			Bin:         "pi",
			LoginCmd:    "pi",
		}
	case "omp", "oh-my-pi":
		return cliAuthSpec{
			WebKind:     "omp",
			DisplayName: "Oh My Pi",
			Bin:         "omp",
			LoginCmd:    "omp",
		}
	default:
		canon := kinds[k]
		if canon == "" {
			canon = k
		}
		name := agentNames[canon]
		if name == "" {
			name = kind
		}
		bin := binForKind(canon)
		if bin == "" {
			bin = canon
		}
		return cliAuthSpec{
			WebKind:     normalizeRouterWebKind(kind),
			DisplayName: name,
			Bin:         bin,
			LoginCmd:    bin,
		}
	}
}

// CLIAuthRequiredError reports that an underlying agent CLI stopped on an
// interactive sign-in screen or OAuth browser-wait prompt instead of becoming
// ready. Distinct from Collie's own web/device authentication.
type CLIAuthRequiredError struct {
	Kind    string
	Reason  string
	Rule    string
	Waiting bool
}

func (e *CLIAuthRequiredError) Error() string {
	if e == nil {
		return ""
	}
	spec := cliAuthSpecFor(e.Kind)
	reason := strings.TrimSpace(e.Reason)
	if reason == "" {
		reason = "not signed in"
	}
	return fmt.Sprintf("underlying %s CLI (%s) is not signed in: %s", spec.DisplayName, spec.Bin, reason)
}

// cliAuthWall holds a matched interactive CLI sign-in screen or OAuth wait.
type cliAuthWall struct {
	Reason  string
	Rule    string // normalized rule name for sanitized cross-session summaries
	Waiting bool   // true when stuck waiting on an OAuth browser redirect ("Signing in...")
}

const (
	cliAuthRuleOAuthWait     = "oauth_wait"
	cliAuthRuleLoginTimeout  = "login_timeout"
	cliAuthRuleLoginBanner   = "login_banner"
	cliAuthRuleLoginSelector = "login_selector"
	cliAuthRuleSignInChooser = "signin_chooser"
	cliAuthRuleNotLoggedIn   = "not_logged_in"
	cliAuthRuleGeneric       = "cli_auth_required"
)

// cliAuthDetectOptions carries session context for detectCLIAuthWallEx so
// prompts/triggers delivered by Collie itself never self-trigger auth detection.
type cliAuthDetectOptions struct {
	// IgnoreSpans holds recently delivered prompt/trigger payloads for this
	// pane; matching lines and hard-wrapped continuations are excluded.
	IgnoreSpans []string
	// AnchorAfterRouterPrompt skips lines up through the latest Collie router
	// prompt delivery marker/footer so only fresh CLI output is scanned.
	AnchorAfterRouterPrompt bool
}

var (
	// Unambiguous CLI-level sign-in banners that never appear in ordinary tool
	// approval prompts or normal assistant replies.
	cliAuthBannerRe = regexp.MustCompile(`(?i)(` +
		`welcome\s+to\s+the\s+antigravity\s+cli\.?\s+you\s+are\s+currently\s+not\s+signed\s+in|` +
		`you\s+are\s+currently\s+not\s+signed\s+in|` +
		`please\s+sign\s+in\s+to\s+(?:view|continue|use)|` +
		`launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|` +
		`authentication\s+required\.?\s+please\s+visit\s+the\s+url\s+to\s+log\s*in|` +
		`login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired)\b|` +
		`(?:your\s+)?(?:login|session|oauth\s+token)\s+(?:has\s+)?(?:expired|timed?\s*out|reached\s+its\s+time\s+limit)\b|` +
		`(?:please\s+)?(?:run|type|use)\s+/login\b|` +
		`run\s+['"]?(?:claude\s+auth\s+login|codex\s+login|(?:cursor-)?agent\s+login|pi\s+auth\s+login)['"]?|` +
		`no\s+api\s+key(?:\s+(?:found|configured|for|set))\b|` +
		`登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|请重新登录` +
		`)`)

	// Full-sentence CLI banners that remain unmistakable even when preceded by
	// a short prefix (such as "Error: " or a status icon). Shorter phrases like
	// "/login" or "Login reached its time limit" require a structured error lead
	// (workerSummaryLeadRe) so prose or task prompts discussing them never trip.
	cliAuthStrongBannerRe = regexp.MustCompile(`(?i)(` +
		`welcome\s+to\s+the\s+antigravity\s+cli\.?\s+you\s+are\s+currently\s+not\s+signed\s+in|` +
		`you\s+are\s+currently\s+not\s+signed\s+in|` +
		`please\s+sign\s+in\s+to\s+(?:view|continue|use)|` +
		`launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|` +
		`authentication\s+required\.?\s+please\s+visit\s+the\s+url\s+to\s+log\s*in` +
		`)`)

	// Anchored variant used on assistant response bullets (⏺ / ● / ⎿) so a
	// normal assistant prose bullet quoting a banner phrase mid-sentence opens
	// inAssistantReply instead of tripping as a CLI auth banner.
	cliAuthStrongBannerLeadRe = regexp.MustCompile(`(?i)^(?:` +
		`welcome\s+to\s+the\s+antigravity\s+cli\.?\s+you\s+are\s+currently\s+not\s+signed\s+in|` +
		`you\s+are\s+currently\s+not\s+signed\s+in|` +
		`please\s+sign\s+in\s+to\s+(?:view|continue|use)|` +
		`launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|` +
		`authentication\s+required\.?\s+please\s+visit\s+the\s+url\s+to\s+log\s*in` +
		`)`)

	// Paired cues for TUI login-method selectors (Antigravity, Claude Code, Codex, Cursor, Gemini, Pi, Oh My Pi).
	cliAuthSelectHeaderRe = regexp.MustCompile(`(?i)(?:select\s+(?:login|auth)\s+method|choose\s+(?:a\s+)?(?:login|auth)\s+method|choose\s+how\s+to\s+sign\s+in|how\s+would\s+you\s+like\s+to\s+sign\s+in|sign\s+in\s+to\s+(?:antigravity|claude|codex|cursor|gemini|pi|oh\s+my\s+pi|omp))`)
	cliAuthSelectOptionRe = regexp.MustCompile(`(?i)(?:google\s+oauth|use\s+a\s+google\s+cloud\s+project|use\s+gemini\s+api\s+key|claude\s+account(?:\s+with\s+subscription)?|anthropic\s+console\s+account|sign\s+in\s+with\s+chatgpt|sign\s+in\s+with\s+api\s+key|use\s+(?:an?\s+)?api\s+key|device\s+code|login\s+with\s+google)`)

	// Paired cues for Codex / Claude welcome sign-in screens without a "Select login method" title.
	cliAuthWelcomeSignInRe = regexp.MustCompile(`(?i)(?:sign\s+in\s+with\s+chatgpt)`)
	cliAuthAPIKeyOptionRe  = regexp.MustCompile(`(?i)(?:sign\s+in\s+with\s+api\s+key|use\s+api\s+key|provide\s+your\s+own\s+api\s+key)`)

	// Paired cues for an interactive OAuth browser-wait screen ("Signing in...
	// Your browser should open automatically. If not: https://.../oauth2/auth?...").
	cliAuthWaitingHeaderRe = regexp.MustCompile(`(?i)(?:signing\s+in\.{0,3}|opening\s+(?:your\s+)?browser\s+to\s+(?:sign|log)\s*in|waiting\s+for\s+(?:browser\s+)?(?:authentication|sign[- ]?in|login)|browser\s+didn'?t\s+open|your\s+browser\s+should\s+open\s+automatically)`)
	cliAuthOAuthURLRe      = regexp.MustCompile(`(?i)(?:https?://[^\s]*(?:/o/oauth2/auth|/oauth/authorize|/oauth2/auth|/device|accounts\.google\.com/o/oauth|claude\.ai/oauth|auth\.openai\.com)|your\s+browser\s+should\s+open\s+automatically)`)

	// Standalone "Not logged in" / "Not signed in" paired with a CLI login hint.
	cliAuthNotLoggedRe = regexp.MustCompile(`(?i)\b(?:not\s+logged\s+in|not\s+signed\s+in)\b`)
	cliAuthLoginCueRe  = regexp.MustCompile(`(?i)(?:/login\b|auth\s+login|codex\s+login|cursor-agent\s+login|sign\s+in|log\s*in|oauth)`)

	// Timeout/expiry qualifier for mapping banner hits to login_timeout vs login_banner.
	cliAuthTimeoutRuleRe = regexp.MustCompile(`(?i)(?:time\s+limit|timed?\s*out|expired|登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期)))`)

	// Used to classify whether an auth RouterErrorView specifically represents
	// "underlying CLI not signed in yet" versus an expired token / 401.
	cliAuthNotSignedInRe = regexp.MustCompile(`(?i)(?:not\s+signed\s+in|not\s+logged\s+in|select\s+login\s+method|signing\s+in\.\.\.|your\s+browser\s+should\s+open\s+automatically|launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|authentication\s+required\.?\s+please\s+visit|please\s+sign\s+in|(?:please\s+)?(?:run|type|use)\s+/login\b|pi\s+auth\s+login\b|no\s+api\s+key(?:\s+(?:found|configured|for|set))\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired)\b|尚未登录|未登录|登录(?:超时|已?过期|已?失效)|请重新登录)`)
)

var (
	cliAuthCodeLineRe   = regexp.MustCompile(`^(?://|/\*|\*\s|\+|-\s|\d+\s*[:│|-]\s|["'\x60])`)
	cliAuthMenuChoiceRe = regexp.MustCompile(`^[❯›>]\s*\d+[.)]\s`)
	// Matches detector/test source code lines, regex literals with metacharacters,
	// grep/ripgrep file:line: output, and multi-alternation search patterns.
	cliAuthRegexSourceRe  = regexp.MustCompile(`(?:regexp\.MustCompile\(|\\s[+*?]|\\S[+*?]|\\b|\\d[+*?]|\\w[+*?]|\(\?[imsU-]*:|\(\?i\)|[^\s|]+\|[^\s|]+\|[^\s|]+)`)
	cliAuthGrepLineRe     = regexp.MustCompile(`^(?:[A-Za-z0-9_./-]+\.[A-Za-z0-9_+-]+:\d+(?::\d+)?[:-]|[A-Za-z0-9_./-]+/[A-Za-z0-9_./-]+:\d+[:-])`)
	cliAuthTriggerHdrRe   = regexp.MustCompile(`^#t\d+\s*·`)
	cliAuthWorkerRelayRe  = regexp.MustCompile(`(?i)^worker\s+\S+\s+(?:stopped\s+(?:because|on\s+an\s+)|is\s+blocked\s+on\s+a\s+dialog|failed(?:\s+to\s+start)?\s*:|finished\s+a\s+turn)`)
	cliAuthRelayMetaRe    = regexp.MustCompile(`(?i)(?:^\s*(?:[❯›>]\s*)?\[collie\]\s+\d+\s+new\s+event|^\s*report\s+from\s+\S+\s*:|^\s*local\s+collaboration\s+notes\b|^\s*\[approval_token:|^\s*quoted\s+context:|^\s*follow-ups?\s*\(|^\s*ref\s+#t\d+\s*:|\(screen:\s|\(summary:\s*rule=|\(this\s+is\s+the\s+cli\s+(?:login|account),\s*not\s+collie\s+itself\)|do\s+not\s+retry\s+\S+\s+or\s+answer\s+|this\s+is\s+the\s+underlying\s+.+\s+cli\s+\([^)]+\)\s+(?:login|account)\s+on\s+that\s+machine|你已登录\s*Collie，但底层|底层\s+.+\s+CLI（[^）]+）尚未登录)`)
	cliAuthRouterFootRe   = regexp.MustCompile(`(?i)(?:use\s+\x60[^\x60]*reply\x60\s+only\s+when\s+the\s+human\s+needs\s+a\s+response|only\s+when\s+the\s+human\s+needs\s+a\s+response)`)
	cliAuthStatusFooterRe = regexp.MustCompile(`(?i)^\s*(?:\?\s*for shortcuts\b|.*%\s+left\b|.*shift\+tab\s+to\s+cycle\b|.*ask\s+codex\s+to\s+do\s+anything\b)`)
	cliAuthEscFooterRe    = regexp.MustCompile(`(?i)(?:\([^)]*\besc\s+to\s+(?:interrupt|cancel)\b|[·•]\s*esc\s+to\s+(?:interrupt|cancel)\b|^esc\s+to\s+(?:interrupt|cancel)(?:\s{2,}|\s*[·•]|$))`)
)

func isCodeOrDiffLine(s string) bool {
	return cliAuthCodeLineRe.MatchString(strings.TrimSpace(s))
}

func isDetectorSourceOrGrepLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	if cliAuthGrepLineRe.MatchString(t) || cliAuthRegexSourceRe.MatchString(t) {
		return true
	}
	// Tool invocation lines rendered with checkmark/cross prefixes (e.g. "✓ Bash: ...", "✗ Command: ...").
	if isToolCallHeaderLine(t) {
		return true
	}
	return false
}

func isCollieRelayEnvelopeStart(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	unpref := strings.TrimSpace(strings.TrimLeft(t, "❯›> "))
	return strings.HasPrefix(unpref, "[collie] ") ||
		cliAuthTriggerHdrRe.MatchString(unpref) ||
		strings.HasPrefix(unpref, "report from ") ||
		strings.HasPrefix(unpref, workerBriefFooterHeading) ||
		strings.HasPrefix(unpref, "Follow-up (ref #") ||
		strings.HasPrefix(unpref, "Follow-ups (")
}

func isCollieRelayOrMetaLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	if isCollieRelayEnvelopeStart(t) || cliAuthRouterFootRe.MatchString(t) {
		return true
	}
	unpref := strings.TrimSpace(strings.TrimLeft(t, "❯›> "))
	return cliAuthWorkerRelayRe.MatchString(unpref) || cliAuthRelayMetaRe.MatchString(t)
}

func isRouterPromptAnchorLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	return cliAuthRouterFootRe.MatchString(t) ||
		strings.Contains(t, routerRetryMark) ||
		strings.Contains(t, "Reply with `collie reply`") ||
		strings.Contains(t, "collie reply` only when") ||
		strings.HasPrefix(t, "> [collie]")
}

func isUserPromptInputLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	if cliAuthMenuChoiceRe.MatchString(t) {
		return false
	}
	return strings.HasPrefix(t, "❯ ") || strings.HasPrefix(t, "› ") || strings.HasPrefix(t, "> ") || t == "❯" || t == "›" || t == ">"
}

func isCLIAuthFooterLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	return cliAuthStatusFooterRe.MatchString(t) || cliAuthEscFooterRe.MatchString(t)
}

// parseCodeFenceLine parses a markdown fenced code block delimiter (``` or ~~~).
func parseCodeFenceLine(s string) (marker byte, length int, info string, ok bool) {
	t := strings.TrimSpace(s)
	if len(t) < 3 {
		return 0, 0, "", false
	}
	ch := t[0]
	if ch != '`' && ch != '~' {
		return 0, 0, "", false
	}
	n := 0
	for n < len(t) && t[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	return ch, n, strings.TrimSpace(t[n:]), true
}

func normalizeSpanText(s string) string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(s)))
	if len(fields) == 0 {
		return ""
	}
	return strings.Join(fields, " ")
}

type cliAuthSpanMatcher struct {
	fullSpans []string
	exactLine map[string]bool
	prevNorm  string
	prevHit   bool
}

func newCLIAuthSpanMatcher(spans []string) *cliAuthSpanMatcher {
	if len(spans) == 0 {
		return nil
	}
	m := &cliAuthSpanMatcher{exactLine: map[string]bool{}}
	for _, sp := range spans {
		if strings.TrimSpace(sp) == "" {
			continue
		}
		if full := normalizeSpanText(sp); len([]rune(full)) >= 12 {
			m.fullSpans = append(m.fullSpans, full)
		}
		for _, ln := range strings.Split(strings.ReplaceAll(sp, "\r\n", "\n"), "\n") {
			if nl := normalizeSpanText(ln); len([]rune(nl)) >= 8 {
				m.exactLine[nl] = true
			}
		}
	}
	if len(m.fullSpans) == 0 && len(m.exactLine) == 0 {
		return nil
	}
	return m
}

func (m *cliAuthSpanMatcher) matchLine(line string) bool {
	if m == nil {
		return false
	}
	stripped := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "❯›>│┃ "))
	norm := normalizeSpanText(stripped)
	if norm == "" {
		m.prevNorm = ""
		m.prevHit = false
		return false
	}
	nRunes := len([]rune(norm))
	matched := false
	if nRunes >= 8 && m.exactLine[norm] {
		matched = true
	}
	if !matched && nRunes >= 12 {
		for _, fs := range m.fullSpans {
			if strings.Contains(fs, norm) {
				matched = true
				break
			}
		}
	}
	if !matched && m.prevHit && m.prevNorm != "" && nRunes >= 3 {
		withSpace := m.prevNorm + " " + norm
		joined := m.prevNorm + norm
		for _, fs := range m.fullSpans {
			if strings.Contains(fs, withSpace) || strings.Contains(fs, joined) {
				matched = true
				break
			}
		}
	}
	m.prevNorm = norm
	m.prevHit = matched
	return matched
}

// markCollieRelayLines flags lines that belong to a Collie-delivered trigger
// batch or worker relay message (including terminal hard-wrapped continuation
// lines) so relayed worker auth errors never trigger the receiving session.
func markCollieRelayLines(scanned []screenLineInfo) []bool {
	flags := make([]bool, len(scanned))
	inEnvelope := false
	inPara := false
	for i, info := range scanned {
		t := info.trimmed
		if info.isTool {
			inEnvelope = false
			inPara = false
			continue
		}
		if isCollieRelayEnvelopeStart(t) {
			inEnvelope = true
			inPara = true
			flags[i] = true
			continue
		}
		if cliAuthRouterFootRe.MatchString(t) {
			flags[i] = true
			inEnvelope = false
			inPara = false
			continue
		}
		if isCollieRelayOrMetaLine(t) {
			inPara = true
			flags[i] = true
			continue
		}
		if inEnvelope || inPara {
			isAssistantBullet := strings.HasPrefix(t, "⏺ ") || strings.HasPrefix(t, "● ")
			isPrompt := isUserPromptInputLine(t)
			isFooter := codexFooterStopRe.MatchString(t)
			if isAssistantBullet || isPrompt || isFooter || hasExplicitErrorPrefix(t) {
				inEnvelope = false
				inPara = false
				continue
			}
			if !inEnvelope && info.hadBlankBefore {
				inPara = false
				continue
			}
			flags[i] = true
		}
	}
	return flags
}

func matchCLIAuthBannerLine(line string) string {
	cleaned := trimWorkerErrorLine(line)
	if cleaned == "" || !cliAuthBannerRe.MatchString(cleaned) {
		return ""
	}
	if hasExplicitErrorPrefix(line) || workerSummaryLeadRe.MatchString(cleaned) || cliAuthStrongBannerRe.MatchString(cleaned) {
		return cleaned
	}
	return ""
}

func matchCLIAuthBulletBannerLine(line string) string {
	cleaned := trimWorkerErrorLine(line)
	if cleaned == "" || !cliAuthBannerRe.MatchString(cleaned) {
		return ""
	}
	if workerSummaryLeadRe.MatchString(cleaned) || cliAuthStrongBannerLeadRe.MatchString(cleaned) {
		return cleaned
	}
	return ""
}

// classifyCLIAuthRule maps a raw screen reason or existing rule name into a
// stable, sanitized rule identifier so cross-session triggers never echo raw
// terminal login banners.
func classifyCLIAuthRule(reasonOrRule string) string {
	s := strings.TrimSpace(reasonOrRule)
	switch s {
	case cliAuthRuleOAuthWait, cliAuthRuleLoginTimeout, cliAuthRuleLoginBanner,
		cliAuthRuleLoginSelector, cliAuthRuleSignInChooser, cliAuthRuleNotLoggedIn, cliAuthRuleGeneric:
		return s
	}
	if s == "" {
		return cliAuthRuleGeneric
	}
	low := strings.ToLower(s)
	switch {
	case cliAuthWaitingHeaderRe.MatchString(s) || cliAuthOAuthURLRe.MatchString(s) || strings.Contains(low, "visit the url to log in"):
		return cliAuthRuleOAuthWait
	case cliAuthTimeoutRuleRe.MatchString(s):
		return cliAuthRuleLoginTimeout
	case cliAuthSelectHeaderRe.MatchString(s):
		return cliAuthRuleLoginSelector
	case cliAuthWelcomeSignInRe.MatchString(s):
		return cliAuthRuleSignInChooser
	case cliAuthBannerRe.MatchString(s):
		return cliAuthRuleLoginBanner
	case cliAuthNotLoggedRe.MatchString(s):
		return cliAuthRuleNotLoggedIn
	default:
		return cliAuthRuleGeneric
	}
}

// detectCLIAuthWall inspects a terminal pane screen and reports whether the
// underlying CLI is sitting on an interactive sign-in wall or OAuth browser
// wait. Indented tool output, JSON lines, code/diff lines, Collie relay text,
// detector source/regex lines, and normal assistant prose are ignored so
// ordinary coding sessions discussing OAuth or login never trigger.
func detectCLIAuthWall(screen string) (cliAuthWall, bool) {
	return detectCLIAuthWallEx(screen, cliAuthDetectOptions{})
}

// detectCLIAuthWallEx is the context-aware entry point for CLI sign-in wall
// detection. Callers with delivered prompts/triggers pass them in opts so
// echoed delivery text and router prompt batches can never self-trigger.
func detectCLIAuthWallEx(screen string, opts cliAuthDetectOptions) (cliAuthWall, bool) {
	raw := strings.TrimSpace(screen)
	if raw == "" {
		return cliAuthWall{}, false
	}
	rawLines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	if opts.AnchorAfterRouterPrompt {
		anchor := 0
		for i, l := range rawLines {
			if isRouterPromptAnchorLine(l) {
				anchor = i + 1
			}
		}
		if anchor > 0 {
			if anchor >= len(rawLines) {
				return cliAuthWall{}, false
			}
			rawLines = rawLines[anchor:]
		}
	}
	scanned := scanWorkerScreenLines(rawLines)
	if len(scanned) == 0 {
		return cliAuthWall{}, false
	}
	relayFlags := markCollieRelayLines(scanned)
	// Scan the full line stream to preserve assistant-reply and fenced-code
	// state across long replies, while collecting visible candidates only from
	// the active 32-line tail so stale scrolled-off output never triggers.
	tailStart := 0
	if len(scanned) > 32 {
		tailStart = len(scanned) - 32
	}

	spanMatcher := newCLIAuthSpanMatcher(opts.IgnoreSpans)
	var visible []string
	inAssistantReply := false
	var fenceMarker byte
	fenceLen := 0
	for i, info := range scanned {
		t := info.trimmed
		inTail := i >= tailStart

		// While inside an open markdown fenced code block, only a matching
		// closing fence delimiter (same marker, length >= opening length, no
		// trailing info text) may exit the fence. Content lines inside the
		// block (such as "Press Esc to cancel" or quoted TUI footers) must
		// never terminate the fence early.
		if fenceMarker != 0 {
			if marker, n, rest, ok := parseCodeFenceLine(t); ok && marker == fenceMarker && n >= fenceLen && rest == "" {
				fenceMarker = 0
				fenceLen = 0
			}
			if spanMatcher != nil {
				spanMatcher.prevHit = false
			}
			continue
		}

		if relayFlags[i] || isCollieRelayOrMetaLine(t) {
			if relayFlags[i] || isCollieRelayEnvelopeStart(t) {
				inAssistantReply = false
			}
			if spanMatcher != nil {
				spanMatcher.prevHit = false
			}
			continue
		}
		if info.isTool || isToolOutputLine(t) {
			if isToolCallHeaderLine(t) {
				inAssistantReply = false
			}
			if spanMatcher != nil {
				spanMatcher.prevHit = false
			}
			continue
		}
		// Track opening markdown fenced code blocks (``` / ~~~) before
		// code-line filtering because isCodeOrDiffLine skips lines starting
		// with '`'. Running after relay/tool filtering prevents truncated
		// tool output or relayed triggers from leaving an unclosed fence that
		// could hide a subsequent real terminal login wall.
		if marker, n, rest, ok := parseCodeFenceLine(t); ok {
			if marker == '~' || !strings.ContainsRune(rest, '`') {
				fenceMarker = marker
				fenceLen = n
			}
			if spanMatcher != nil {
				spanMatcher.prevHit = false
			}
			continue
		}
		if isUserPromptInputLine(t) || isCLIAuthFooterLine(t) {
			inAssistantReply = false
			if spanMatcher != nil {
				spanMatcher.prevHit = false
			}
			continue
		}
		if spanMatcher.matchLine(t) {
			continue
		}
		// Assistant response bullets indicate a running, authenticated conversation
		// rather than a startup/TUI login screen — except when the CLI itself
		// prints a structured auth/login error line with a response bullet or
		// Claude error subline (e.g. "⏺ Login reached its time limit · Please run /login").
		if strings.HasPrefix(t, "⏺ ") || strings.HasPrefix(t, "● ") {
			if m := matchCLIAuthBulletBannerLine(t); m != "" {
				inAssistantReply = false
				if inTail {
					visible = append(visible, m)
				}
				continue
			}
			// Reset prior lines and enter assistant-reply prose mode so
			// continuation paragraphs, numbered lists, and quoted rules never
			// masquerade as an interactive CLI login wall.
			inAssistantReply = true
			visible = visible[:0]
			continue
		}
		if strings.HasPrefix(t, "⎿") {
			if m := matchCLIAuthBulletBannerLine(t); m != "" {
				inAssistantReply = false
				if inTail {
					visible = append(visible, m)
				}
				continue
			}
		}
		if hasExplicitErrorPrefix(t) {
			inAssistantReply = false
		} else if inAssistantReply {
			continue
		}
		if looksLikeToolJSONLine(t) || isCodeOrDiffLine(t) || isDetectorSourceOrGrepLine(t) {
			continue
		}
		if inTail {
			visible = append(visible, t)
		}
	}
	if len(visible) == 0 {
		return cliAuthWall{}, false
	}

	joined := strings.Join(visible, "\n")

	// 1. Stuck in OAuth browser redirect ("Signing in... Your browser should open automatically...").
	if cliAuthWaitingHeaderRe.MatchString(joined) && cliAuthOAuthURLRe.MatchString(joined) {
		reason := firstMatchingLine(visible, cliAuthWaitingHeaderRe)
		if reason == "" {
			reason = "Signing in... waiting for browser OAuth"
		}
		return cliAuthWall{Reason: clip(reason, 180), Rule: cliAuthRuleOAuthWait, Waiting: true}, true
	}

	// 2. Unambiguous CLI login banner (e.g. Antigravity sign-in banner or Claude session timeout).
	for _, line := range visible {
		if m := matchCLIAuthBannerLine(line); m != "" {
			waiting := strings.Contains(strings.ToLower(joined), "visit the url to log in") ||
				(cliAuthWaitingHeaderRe.MatchString(joined) && cliAuthOAuthURLRe.MatchString(joined))
			rule := cliAuthRuleLoginBanner
			if waiting {
				rule = cliAuthRuleOAuthWait
			} else if cliAuthTimeoutRuleRe.MatchString(m) {
				rule = cliAuthRuleLoginTimeout
			}
			return cliAuthWall{Reason: clip(m, 180), Rule: rule, Waiting: waiting}, true
		}
	}

	// 3. TUI login-method selector ("Select login method:" + provider choices).
	if cliAuthSelectHeaderRe.MatchString(joined) && cliAuthSelectOptionRe.MatchString(joined) {
		reason := firstMatchingLine(visible, cliAuthSelectHeaderRe)
		if reason == "" {
			reason = "Select login method"
		}
		return cliAuthWall{Reason: clip(reason, 180), Rule: cliAuthRuleLoginSelector, Waiting: false}, true
	}

	// 4. Codex / ChatGPT TUI sign-in chooser.
	if cliAuthWelcomeSignInRe.MatchString(joined) && cliAuthAPIKeyOptionRe.MatchString(joined) {
		reason := firstMatchingLine(visible, cliAuthWelcomeSignInRe)
		return cliAuthWall{Reason: clip(reason, 180), Rule: cliAuthRuleSignInChooser, Waiting: false}, true
	}

	// 5. Short bare "Not logged in" / "Not signed in" output paired with a login instruction.
	if len(visible) <= 12 && cliAuthNotLoggedRe.MatchString(joined) && cliAuthLoginCueRe.MatchString(joined) {
		reason := firstMatchingLine(visible, cliAuthNotLoggedRe)
		return cliAuthWall{Reason: clip(reason, 180), Rule: cliAuthRuleNotLoggedIn, Waiting: false}, true
	}

	return cliAuthWall{}, false
}

func firstMatchingLine(lines []string, re *regexp.Regexp) string {
	for _, l := range lines {
		if re.MatchString(l) {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

func isCLIAuthNotSignedIn(detail string) bool {
	return cliAuthNotSignedInRe.MatchString(strings.TrimSpace(detail))
}

func newCLIAuthRouterError(kind, detail string) *RouterErrorView {
	spec := cliAuthSpecFor(kind)
	clean := strings.TrimSpace(detail)
	if clean == "" {
		clean = fmt.Sprintf("underlying %s CLI (%s) is not signed in", spec.DisplayName, spec.Bin)
	}
	return &RouterErrorView{
		Code:     "auth",
		Reason:   "not_signed_in",
		Kind:     spec.WebKind,
		LoginCmd: spec.LoginCmd,
		Detail:   clipRunes(clean, 2000),
		At:       time.Now(),
		Retries:  0,
	}
}

// formatRouterCLIAuthNotice builds a single plain-language main-chat event
// distinguishing Collie itself from the underlying CLI that still needs login.
func formatRouterCLIAuthNotice(kind string) string {
	spec := cliAuthSpecFor(kind)
	return fmt.Sprintf(
		"你已登录 Collie，但底层 %s CLI（%s）尚未登录：请在终端运行 %s 完成登录，再点「我已登录，重试」，或在左上角切换其他引擎",
		spec.DisplayName, spec.Bin, spec.LoginCmd,
	)
}

func formatWorkerCLIAuthError(kind string) string {
	spec := cliAuthSpecFor(kind)
	return fmt.Sprintf("底层 %s CLI（%s）尚未登录：请在终端运行 %s 完成登录", spec.DisplayName, spec.Bin, spec.LoginCmd)
}

func formatWorkerCLIAuthTrigger(workerName, kind string, reasons ...string) string {
	spec := cliAuthSpecFor(kind)
	rule := cliAuthRuleGeneric
	if len(reasons) > 0 && strings.TrimSpace(reasons[0]) != "" {
		rule = classifyCLIAuthRule(reasons[0])
	}
	return fmt.Sprintf(
		"worker %s stopped on an underlying CLI auth gate (summary: rule=%s, kind=%s; %s/%s; this is the CLI account, NOT Collie itself). "+
			"Do not retry %s or answer prompts in its pane; hand the job to another signed-in engine if available, or tell the human in one line to re-authenticate via `%s` in their terminal.",
		workerName, rule, spec.WebKind, spec.DisplayName, spec.Bin, spec.Bin, spec.LoginCmd,
	)
}
