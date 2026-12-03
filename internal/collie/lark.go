package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Notifications can also go out as a Feishu/Lark message from the hub's own
// lark-cli: its bot writes to whoever is logged in to it. No lark-cli on the
// hub, or no one logged in, and nothing is sent.

type larkTarget struct {
	mu      sync.Mutex
	bin     string
	openID  string
	who     string
	err     string
	checked time.Time
}

var lark larkTarget

// get says who lark-cli would write to, looking again every 10 minutes (or
// at once when asked), so installing or logging in later just works.
func (l *larkTarget) get(fresh bool) (bin, openID, who, problem string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if fresh || time.Since(l.checked) > 10*time.Minute {
		l.checked = time.Now()
		l.bin, l.openID, l.who, l.err = larkLookup()
	}
	return l.bin, l.openID, l.who, l.err
}

// cachedWho returns the last cached lark-cli display name without spawning a
// subprocess or blocking HTTP handlers.
func (l *larkTarget) cachedWho() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.TrimSpace(l.who)
}

func larkLookup() (bin, openID, who, problem string) {
	home, _ := os.UserHomeDir()
	if bin = findBin("lark-cli", home); bin == "" {
		return "", "", "", "hub 上没有 lark-cli"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "auth", "status").Output()
	var st struct {
		Identities struct {
			Bot struct {
				Available bool `json:"available"`
			} `json:"bot"`
			User struct {
				OpenID   string `json:"openId"`
				UserName string `json:"userName"`
			} `json:"user"`
		} `json:"identities"`
	}
	if err != nil || json.Unmarshal(out, &st) != nil {
		return bin, "", "", "lark-cli 读不到登录状态"
	}
	if !st.Identities.Bot.Available {
		return bin, "", "", "lark-cli 的机器人身份不可用"
	}
	if st.Identities.User.OpenID == "" {
		return bin, "", "", "lark-cli 没有登录用户（lark-cli auth login）"
	}
	return bin, st.Identities.User.OpenID, st.Identities.User.UserName, ""
}

// larkJumpURL adds Feishu's official external-browser query parameters before
// any #fragment so both mobile (iOS/Android) and desktop Feishu open Collie in
// the system default browser (reusing the 1-year login cookie) instead of
// Feishu's ephemeral built-in WebView.
func larkJumpURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return raw
	}
	if u.Path == "" {
		u.Path = "/"
	}
	q := u.Query()
	var extra []string
	if !q.Has("lk_mobile_jump_to_browser") {
		extra = append(extra, "lk_mobile_jump_to_browser=true")
	}
	if !q.Has("lk_jump_to_browser") {
		extra = append(extra, "lk_jump_to_browser=true")
	}
	if len(extra) > 0 {
		if u.RawQuery != "" {
			u.RawQuery += "&" + strings.Join(extra, "&")
		} else {
			u.RawQuery = strings.Join(extra, "&")
		}
	}
	return u.String()
}

// larkSend writes to the logged-in user, as the bot (a message from yourself
// would not ring): a card, or plain text if the card is turned down.
func larkSend(ns []notice, link string) error {
	bin, openID, _, problem := lark.get(false)
	if problem != "" {
		return errors.New(problem)
	}
	jumpLink := larkJumpURL(link)
	send := func(args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		args = append([]string{"im", "+messages-send", "--as", "bot", "--user-id", openID}, args...)
		if out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput(); err != nil {
			return errors.New(clip(string(out), 300))
		}
		return nil
	}
	err := send("--msg-type", "interactive", "--content", larkCard(ns, jumpLink))
	if err == nil {
		return nil
	}
	text := noticesText(ns)
	if jumpLink != "" {
		text += "\n\n打开 Collie：" + jumpLink
	}
	if err2 := send("--text", text); err2 != nil {
		lark.get(true) // logged out, or moved: look again next time
		return err2
	}
	log.Printf("notify lark: card refused, sent as text: %v", err)
	return nil
}

const (
	collieHomepageURL          = "https://lihuanyu0w0.github.io/collie/"
	larkFooterMarkdown         = "<font color='grey'>Collie · 你的个人 Super Agent · </font>[官网主页](" + collieHomepageURL + ")"
	feishuCardTopicMaxRunes    = 36
	feishuCardSubtitleMaxRunes = 38
)

var (
	feishuSubAtTagRe        = regexp.MustCompile(`(?i)<at\b[^>]*>.*?</at>|<at\b[^>]*/?>`)
	feishuSubFontTagRe      = regexp.MustCompile(`(?i)</?font\b[^>]*>`)
	feishuSubBrTagRe        = regexp.MustCompile(`(?i)<br\s*/?>`)
	feishuSubMDImageRe      = regexp.MustCompile(`!\[([^\]\n]*)\]\([^)\s\n]+\)`)
	feishuSubMDLinkRe       = regexp.MustCompile(`\[([^\]\n]+)\]\([^)\s\n]+\)`)
	feishuSubInlineCodeRe   = regexp.MustCompile("`([^`\n]+)`")
	feishuSubBoldStarRe     = regexp.MustCompile(`\*\*([^*\n]+?)\*\*`)
	feishuSubBoldUnderRe    = regexp.MustCompile(`__([^_\n]+?)__`)
	feishuSubStrikeRe       = regexp.MustCompile(`~~([^~\n]+?)~~`)
	feishuSubItalicStarRe   = regexp.MustCompile(`\*([^*\s\n](?:[^*\n]*?[^*\s\n])?)\*`)
	feishuSubItalicUnderRe  = regexp.MustCompile(`(^|[^A-Za-z0-9_])_([^_\s\n](?:[^_\n]*?[^_\s\n])?)_($|[^A-Za-z0-9_])`)
	feishuSubLineHeadingRe  = regexp.MustCompile(`^\s*#{1,6}\s+`)
	feishuSubLineQuoteRe    = regexp.MustCompile(`^\s*>\s*`)
	feishuSubLineTaskRe     = regexp.MustCompile(`^\s*[-*+•]\s+\[[ xX]\]\s+`)
	feishuSubLineBulletRe   = regexp.MustCompile(`^\s*[-*+•]\s+`)
	feishuSubLineNumberRe   = regexp.MustCompile(`^\s*\d+[.)]\s+`)
	feishuSubDividerRe      = regexp.MustCompile(`^\s*(?:[-*_=\s]{3,}|\|[\s:|-]+\|)\s*$`)
	feishuSubBareURLRe      = regexp.MustCompile(`(?i)https?://[^\s，。；、）)】\]"'<>]+`)
	feishuSubWinPathRe      = regexp.MustCompile(`[A-Za-z]:\\[^\s，。；、）)】\]"'<>]+`)
	feishuSubHomePathRe     = regexp.MustCompile(`~/[A-Za-z0-9._/@:+~-]+`)
	feishuSubAbsPathRe      = regexp.MustCompile(`(^|[^A-Za-z0-9_.:/-])((?:/(?:Users|home|data\d*|tmp|var|etc|opt|usr|root|private|mnt|srv|workspace|proc)/[A-Za-z0-9._/@:+-]+)|(?:/[A-Za-z0-9._-]+){3,}(?::\d+(?:[-:]\d+)?)?(?:#L\d+(?:-L?\d+)?)?)`)
	feishuSubRelFilePathRe  = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_.:/-])((?:/?[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)+)\.(?:go|js|jsx|ts|tsx|mjs|cjs|py|rs|java|kt|c|cc|cpp|h|hpp|rb|php|sh|bash|zsh|sql|json|jsonl|ya?ml|toml|ini|conf|cfg|env|md|txt|log|css|scss|html|xml|svg|csv|db|sqlite|lock)(?::\d+(?:[-:]\d+)?)?(?:#L\d+(?:-L?\d+)?)?)`)
	feishuSubTriggerHashRe  = regexp.MustCompile(`(?i)#t\d+(?:/#?t\d+)*`)
	feishuSubBareIDRe       = regexp.MustCompile(`(^|[^A-Za-z0-9_])(?:[te]\d{3,}|(?:ou|oc|om|on|cli|evt)_[A-Za-z0-9_-]{4,}|chat:[A-Za-z0-9_-]+|peer(?:-req)?:[A-Za-z0-9_:-]+)($|[^A-Za-z0-9_])`)
	feishuSubUUIDRe         = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	feishuSubCommitSHARe    = regexp.MustCompile(`(?i)\b(?:commit|sha|rev)\s+[0-9a-f]{7,40}\b`)
	feishuSubLongHexRe      = regexp.MustCompile(`\b[0-9a-fA-F]{12,40}\b`)
	feishuSubParenSHARe     = regexp.MustCompile(`(?i)([（(])\s*([0-9a-f]{7,40})\s*([）)])`)
	feishuSubEmptyPtrWrapRe = regexp.MustCompile(`(?i)(?:（|\()\s*(?:详见|见|路径|文件|位于|参考|提交|分支|see|in|at|from|commit|ref)?[\s:：,，、;；·/-]*(?:）|\))`)
	feishuSubEmptyBracketRe = regexp.MustCompile(`(?:【[\s:：,，、;；·/-]*】|\[[\s:：,，、;；·/-]*\]|「\s*」)`)
	feishuSubMultiPunctRe   = regexp.MustCompile(`([，,、；;])\s*[，,、；;]+`)
)

var genericWorkerSlugs = map[string]bool{
	"worker": true, "router": true, "collie": true, "agent": true,
	"claude": true, "codex": true, "cursor": true, "doubao": true,
	"antigravity": true, "agy": true, "pi": true, "omp": true,
}

var genericSubtitleQuotes = map[string]bool{
	"好": true, "好的": true, "行": true, "嗯": true, "是的": true, "是": true, "否": true,
	"对": true, "继续": true, "确认": true, "收到": true, "谢谢": true, "感谢": true,
	"明白": true, "了解": true, "知道了": true, "可以": true, "开始": true, "执行": true,
	"同意": true, "通过": true, "拒绝": true, "取消": true, "跳过": true, "已处理": true,
	"完成": true, "完成了": true, "搞定": true, "完成了一轮": true, "等你确认": true,
	"已退出": true, "已停止": true, "出错了": true, "启动失败": true,
	"回来了（herdr 恢复了它的窗格）": true,
	"ok": true, "okay": true, "yes": true, "no": true, "y": true, "n": true,
	"go": true, "go ahead": true, "continue": true, "proceed": true,
	"confirm": true, "confirmed": true, "ack": true, "done": true,
	"thanks": true, "thx": true, "lgtm": true, "sure": true, "yep": true, "nope": true,
}

var barePointerWords = map[string]bool{
	"详见": true, "见": true, "参考": true, "路径": true, "文件": true, "代码": true, "日志": true,
	"collie": true, "collie · 需要你": true, "collie · 出错了": true, "collie · 已处理": true,
	"需要你": true, "出错了": true, "已处理": true,
	"see": true, "path": true, "file": true,
}

// boundCJKSuffixes are single CJK characters that usually form a compound noun
// with the preceding topic (e.g. "登录" + "态") rather than starting a new clause.
const boundCJKSuffixes = "态率数量性化中里内外上下前后时页端器层口点项组表库池链键值码权费额度期制型版号名称词语句段文图片卡"

func collapseSingleLine(s string) string {
	if s == "" {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func clipSubtitleRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" || maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	r := []rune(s)
	head := strings.TrimRight(string(r[:maxRunes-1]), " \t·•-—/:：,，;；、")
	if head == "" {
		head = strings.TrimSpace(string(r[:maxRunes-1]))
	}
	return head + "…"
}

func looksLikeHexHash(s string) bool {
	hasDigit := false
	hasHexLetter := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'):
			hasHexLetter = true
		default:
			return false
		}
	}
	return (hasDigit && hasHexLetter) || len(s) >= 16
}

func stripFeishuSubtitleMarkdown(s string) string {
	if s == "" {
		return ""
	}
	s = sanitizeFeishuCardText(s)
	s = feishuSubAtTagRe.ReplaceAllString(s, " ")
	s = feishuSubFontTagRe.ReplaceAllString(s, "")
	s = feishuSubBrTagRe.ReplaceAllString(s, "\n")
	s = feishuSubMDImageRe.ReplaceAllString(s, "$1")
	s = feishuSubMDLinkRe.ReplaceAllString(s, "$1")
	s = feishuSubInlineCodeRe.ReplaceAllString(s, "$1")
	s = feishuSubBoldStarRe.ReplaceAllString(s, "$1")
	s = feishuSubBoldUnderRe.ReplaceAllString(s, "$1")
	s = feishuSubStrikeRe.ReplaceAllString(s, "$1")
	s = feishuSubItalicStarRe.ReplaceAllString(s, "$1")
	for range 2 {
		s = feishuSubItalicUnderRe.ReplaceAllString(s, "$1$2$3")
	}
	s = strings.NewReplacer("**", "", "~~", "", "`", "").Replace(s)
	return s
}

func stripFeishuSubtitleNoise(s string) string {
	if s == "" {
		return ""
	}
	s = feishuSubBareURLRe.ReplaceAllString(s, " ")
	s = feishuSubWinPathRe.ReplaceAllString(s, " ")
	s = feishuSubHomePathRe.ReplaceAllString(s, " ")
	for range 2 {
		s = feishuSubAbsPathRe.ReplaceAllString(s, "$1")
		s = feishuSubRelFilePathRe.ReplaceAllString(s, "$1")
	}
	s = feishuSubTriggerHashRe.ReplaceAllString(s, " ")
	s = feishuSubUUIDRe.ReplaceAllString(s, " ")
	s = feishuSubCommitSHARe.ReplaceAllString(s, " ")
	s = feishuSubParenSHARe.ReplaceAllStringFunc(s, func(m string) string {
		sub := feishuSubParenSHARe.FindStringSubmatch(m)
		if len(sub) == 4 && looksLikeHexHash(sub[2]) {
			return ""
		}
		return m
	})
	s = feishuSubLongHexRe.ReplaceAllStringFunc(s, func(m string) string {
		if looksLikeHexHash(m) {
			return ""
		}
		return m
	})
	for range 2 {
		s = feishuSubBareIDRe.ReplaceAllString(s, "$1$2")
	}
	s = strings.ReplaceAll(s, "📎", " ")
	for range 3 {
		prev := s
		s = feishuSubEmptyPtrWrapRe.ReplaceAllString(s, "")
		s = feishuSubEmptyBracketRe.ReplaceAllString(s, "")
		if s == prev {
			break
		}
	}
	s = feishuSubMultiPunctRe.ReplaceAllString(s, "$1")
	s = strings.NewReplacer(
		"（ ", "（", " ）", "）",
		"( ", "(", " )", ")",
		"【 ", "【", " 】", "】",
		" ，", "，", " 。", "。", " ：", "：", " ；", "；", " 、", "、",
		" ？", "？", " ！", "！",
	).Replace(s)
	s = collapseSingleLine(s)
	s = strings.TrimLeft(s, " \t·•-—/:：,，;；、|。.")
	s = strings.TrimRight(s, " \t·•-—/:：,，;；、|")
	return strings.TrimSpace(s)
}

func sanitizeFeishuCardSubtitle(raw string) string {
	s := collapseSingleLine(stripFeishuSubtitleMarkdown(raw))
	if s == "" {
		return ""
	}
	return clipSubtitleRunes(s, feishuCardSubtitleMaxRunes)
}

func isReadableWorkerLabel(label, workerName string) bool {
	s := collapseSingleLine(sanitizeFeishuCardText(label))
	if s == "" {
		return false
	}
	if workerName != "" && strings.EqualFold(s, strings.TrimSpace(workerName)) {
		return false
	}
	if feishuSubBareURLRe.MatchString(s) || feishuSubWinPathRe.MatchString(s) ||
		feishuSubHomePathRe.MatchString(s) || feishuSubAbsPathRe.MatchString(s) ||
		feishuSubRelFilePathRe.MatchString(s) || feishuSubUUIDRe.MatchString(s) ||
		feishuSubTriggerHashRe.MatchString(s) {
		return false
	}
	if stripFeishuSubtitleNoise(stripFeishuSubtitleMarkdown(s)) == "" {
		return false
	}
	hasCJKOrNonASCII := false
	hasSpace := false
	asciiLetters := 0
	hasSlugSep := false
	hasDigit := false
	var firstRune rune
	for i, r := range s {
		if i == 0 {
			firstRune = r
		}
		switch {
		case unicode.Is(unicode.Han, r) || (r > 127 && unicode.IsLetter(r)):
			hasCJKOrNonASCII = true
		case r == ' ':
			hasSpace = true
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			asciiLetters++
		case r >= '0' && r <= '9':
			hasDigit = true
		case r == '-' || r == '_' || r == '/' || r == '\\':
			hasSlugSep = true
		}
	}
	if hasCJKOrNonASCII {
		return true
	}
	if genericWorkerSlugs[strings.ToLower(s)] {
		return false
	}
	if hasSpace && asciiLetters >= 2 && !strings.ContainsAny(s, "/\\") {
		return true
	}
	if !hasSlugSep && !hasDigit && asciiLetters >= 3 && unicode.IsUpper(firstRune) {
		return true
	}
	return false
}

func firstSentenceOfLine(s string) string {
	r := []rune(s)
	for i, ch := range r {
		switch ch {
		case '。', '；', ';':
			return strings.TrimRight(string(r[:i]), " \t·•-—/:：,，;；、|。.")
		case '？', '?', '！', '!':
			return strings.TrimSpace(string(r[:i+1]))
		case '.':
			if i == len(r)-1 || unicode.IsSpace(r[i+1]) {
				return strings.TrimRight(string(r[:i]), " \t·•-—/:：,，;；、|。.")
			}
		}
	}
	return strings.TrimRight(s, " \t·•-—/:：,，;；、|。.")
}

func extractFirstSubtitleSentence(raw string) string {
	if raw == "" {
		return ""
	}
	s := sanitizeFeishuCardText(raw)
	s = feishuSubBrTagRe.ReplaceAllString(s, "\n")
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)
	inFence := false
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || trimmed == "" || feishuSubDividerRe.MatchString(trimmed) {
			continue
		}
		for range 4 {
			prev := trimmed
			trimmed = feishuSubLineHeadingRe.ReplaceAllString(trimmed, "")
			trimmed = feishuSubLineQuoteRe.ReplaceAllString(trimmed, "")
			trimmed = feishuSubLineTaskRe.ReplaceAllString(trimmed, "")
			trimmed = feishuSubLineBulletRe.ReplaceAllString(trimmed, "")
			trimmed = feishuSubLineNumberRe.ReplaceAllString(trimmed, "")
			trimmed = strings.TrimSpace(trimmed)
			if trimmed == prev {
				break
			}
		}
		if strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") {
			cells := strings.Split(strings.Trim(trimmed, "|"), "|")
			var kept []string
			for _, c := range cells {
				if c = strings.TrimSpace(c); c != "" {
					kept = append(kept, c)
				}
			}
			trimmed = strings.Join(kept, " · ")
		}
		cleaned := stripFeishuSubtitleNoise(stripFeishuSubtitleMarkdown(trimmed))
		if cleaned == "" || barePointerWords[strings.ToLower(cleaned)] {
			continue
		}
		sent := firstSentenceOfLine(cleaned)
		sent = strings.TrimSpace(sent)
		if sent == "" || barePointerWords[strings.ToLower(sent)] {
			continue
		}
		return sent
	}
	return ""
}

func isGenericSubtitleQuote(s string) bool {
	norm := strings.ToLower(strings.Trim(strings.TrimSpace(s), " \t。！？?!.：:,，;；·-—「」\"'"))
	if norm == "" || utf8.RuneCountInString(norm) < 2 {
		return true
	}
	return genericSubtitleQuotes[norm]
}

func normalizeDedupKey(s string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(s), " \t。！？?!.：:,，;；·-—「」\"'"))
}

func allInformativeRunesInTopic(ctx, topic string) bool {
	topicRunes := map[rune]bool{}
	for _, r := range strings.ToLower(topic) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			topicRunes[r] = true
		}
	}
	hasInformative := false
	for _, r := range strings.ToLower(ctx) {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			continue
		}
		hasInformative = true
		if !topicRunes[r] {
			return false
		}
	}
	return hasInformative
}

func hasFoldRunePrefix(s, prefix string) (rest string, ok bool) {
	sr := []rune(s)
	pr := []rune(prefix)
	if len(sr) < len(pr) || len(pr) == 0 {
		return s, false
	}
	if !strings.EqualFold(string(sr[:len(pr)]), prefix) {
		return s, false
	}
	return string(sr[len(pr):]), true
}

func isASCIIAlphaNum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func dedupContextAgainstTopic(ctx, topic string) string {
	ctx = strings.TrimSpace(ctx)
	topic = strings.TrimSpace(topic)
	if ctx == "" {
		return ""
	}
	if topic == "" {
		return ctx
	}
	ctxNorm := normalizeDedupKey(ctx)
	topicNorm := normalizeDedupKey(topic)
	if ctxNorm == "" || ctxNorm == topicNorm || strings.Contains(topicNorm, ctxNorm) || allInformativeRunesInTopic(ctxNorm, topicNorm) {
		return ""
	}
	if rawRest, ok := hasFoldRunePrefix(ctx, topic); ok {
		trimmedRest := strings.TrimLeft(rawRest, " \t：:·—-,，、/|.。")
		hadSep := len(trimmedRest) < len(rawRest)
		if trimmedRest == "" {
			return ""
		}
		stripOK := false
		if hadSep {
			stripOK = true
		} else {
			topicRunes := []rune(topic)
			lastTopic := topicRunes[len(topicRunes)-1]
			firstRest, _ := utf8.DecodeRuneInString(trimmedRest)
			if isASCIIAlphaNum(lastTopic) {
				stripOK = !isASCIIAlphaNum(firstRest)
			} else if len(topicRunes) >= 3 && utf8.RuneCountInString(trimmedRest) >= 2 && !strings.ContainsRune(boundCJKSuffixes, firstRest) {
				stripOK = true
			}
		}
		if stripOK {
			restNorm := normalizeDedupKey(trimmedRest)
			if restNorm == "" || restNorm == topicNorm || strings.Contains(topicNorm, restNorm) || allInformativeRunesInTopic(restNorm, topicNorm) {
				return ""
			}
			return trimmedRest
		}
	}
	return ctx
}

// feishuSingleNoticeContext extracts the most specific single-line context for
// one notice in priority order: readable Worker label > quote summary > first
// sentence of the Markdown-stripped body.
func feishuSingleNoticeContext(n notice, topic string) string {
	workerName := ""
	if n.re != nil {
		workerName = n.re.Worker
	}
	if wl := cleanWorkerLabel(n.workerLabel); isReadableWorkerLabel(wl, workerName) {
		cand := stripFeishuSubtitleNoise(stripFeishuSubtitleMarkdown(wl))
		if cand = dedupContextAgainstTopic(cand, topic); cand != "" {
			return cand
		}
	}
	if n.re != nil && strings.TrimSpace(n.re.Text) != "" {
		qt := strings.TrimSpace(n.re.Text)
		if n.re.Who == "你选择了" {
			qt = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(qt, "「"), "」"))
		}
		if cand := extractFirstSubtitleSentence(qt); cand != "" && !isGenericSubtitleQuote(cand) {
			if cand = dedupContextAgainstTopic(cand, topic); cand != "" {
				return cand
			}
		}
	}
	if cand := extractFirstSubtitleSentence(n.text); cand != "" {
		if cand = dedupContextAgainstTopic(cand, topic); cand != "" {
			return cand
		}
	}
	return ""
}

func feishuCombineTopicAndContext(topic, ctx string, maxRunes int, preserveCtx bool) string {
	topic = collapseSingleLine(stripFeishuSubtitleMarkdown(topic))
	ctx = collapseSingleLine(ctx)
	if topic == "" {
		return clipSubtitleRunes(ctx, maxRunes)
	}
	if ctx == "" {
		return clipSubtitleRunes(topic, maxRunes)
	}
	const sep = " · "
	tRunes := utf8.RuneCountInString(topic)
	cRunes := utf8.RuneCountInString(ctx)
	if tRunes+3+cRunes <= maxRunes {
		return topic + sep + ctx
	}
	if preserveCtx {
		availTopic := maxRunes - 3 - cRunes
		if availTopic < 4 {
			return clipSubtitleRunes(ctx, maxRunes)
		}
		return clipSubtitleRunes(topic, availTopic) + sep + ctx
	}
	availCtx := maxRunes - 3 - tRunes
	if availCtx >= 6 {
		return topic + sep + clipSubtitleRunes(ctx, availCtx)
	}
	ctxBudget := min(cRunes, 16)
	availTopic := maxRunes - 3 - ctxBudget
	if availTopic < 6 {
		return clipSubtitleRunes(topic, maxRunes)
	}
	return clipSubtitleRunes(topic, availTopic) + sep + clipSubtitleRunes(ctx, maxRunes-3-availTopic)
}

func feishuBatchSummary(ns []notice) string {
	actionCount := 0
	errorCount := 0
	for _, n := range ns {
		switch {
		case n.needsYou():
			actionCount++
		case n.tone == "error":
			errorCount++
		}
	}
	switch {
	case actionCount > 0:
		return fmt.Sprintf("待你拍板（%d 项）", actionCount)
	case errorCount > 0:
		return fmt.Sprintf("出错（%d 项）", errorCount)
	default:
		return fmt.Sprintf("%d 条进展", len(ns))
	}
}

func feishuCardUniqueTopics(ns []notice) (uniqueTopics []string, hasUntagged bool) {
	seenTopics := map[string]bool{}
	for _, n := range ns {
		tp := feishuCardTopic(n.topic)
		if tp == "" {
			hasUntagged = true
			continue
		}
		k := strings.ToLower(tp)
		if !seenTopics[k] {
			seenTopics[k] = true
			uniqueTopics = append(uniqueTopics, tp)
		}
	}
	return uniqueTopics, hasUntagged
}

func feishuBatchTopicTitle(uniqueTopics []string, hasUntagged bool, maxRunes int) string {
	if len(uniqueTopics) == 0 {
		return ""
	}
	cleanTopics := make([]string, 0, len(uniqueTopics))
	for _, tp := range uniqueTopics {
		if c := collapseSingleLine(stripFeishuSubtitleMarkdown(tp)); c != "" {
			cleanTopics = append(cleanTopics, c)
		}
	}
	if len(cleanTopics) == 0 {
		return ""
	}
	if len(cleanTopics) == 1 {
		if !hasUntagged {
			return clipSubtitleRunes(cleanTopics[0], maxRunes)
		}
		const suffix = " 等"
		avail := maxRunes - utf8.RuneCountInString(suffix)
		return clipSubtitleRunes(cleanTopics[0], avail) + suffix
	}
	if len(cleanTopics) == 2 {
		cand := cleanTopics[0] + " · " + cleanTopics[1]
		if hasUntagged {
			cand += " 等"
		}
		if utf8.RuneCountInString(cand) <= maxRunes {
			return cand
		}
		suffix := " 等 2 个话题"
		avail := maxRunes - utf8.RuneCountInString(suffix)
		return clipSubtitleRunes(cleanTopics[0], avail) + suffix
	}
	suffix := fmt.Sprintf(" 等 %d 个话题", len(cleanTopics))
	twoJoined := cleanTopics[0] + " · " + cleanTopics[1] + suffix
	if utf8.RuneCountInString(twoJoined) <= maxRunes {
		return twoJoined
	}
	avail := maxRunes - utf8.RuneCountInString(suffix)
	return clipSubtitleRunes(cleanTopics[0], avail) + suffix
}

func trimCollieStatusPrefix(s string) string {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "Collie · "); ok {
		return strings.TrimSpace(rest)
	}
	return s
}

func feishuBatchTopicWithSuffix(uniqueTopics []string, hasUntagged bool, suffixLabel string, maxRunes int) string {
	if len(uniqueTopics) == 0 {
		return clipSubtitleRunes(suffixLabel, maxRunes)
	}
	cleanTopics := make([]string, 0, len(uniqueTopics))
	for _, tp := range uniqueTopics {
		if c := collapseSingleLine(stripFeishuSubtitleMarkdown(tp)); c != "" {
			cleanTopics = append(cleanTopics, c)
		}
	}
	if len(cleanTopics) == 0 {
		return clipSubtitleRunes(suffixLabel, maxRunes)
	}
	if len(cleanTopics) == 1 {
		prefix := cleanTopics[0]
		if hasUntagged {
			suffix := "等 · " + suffixLabel
			avail := maxRunes - utf8.RuneCountInString(suffix)
			if avail < 4 {
				return clipSubtitleRunes(suffixLabel, maxRunes)
			}
			return clipSubtitleRunes(prefix, avail) + suffix
		}
		return feishuCombineTopicAndContext(prefix, suffixLabel, maxRunes, true)
	}
	if len(cleanTopics) == 2 {
		joined := cleanTopics[0] + "、" + cleanTopics[1]
		if hasUntagged {
			joined += "等"
		}
		cand := joined + " · " + suffixLabel
		if utf8.RuneCountInString(cand) <= maxRunes {
			return cand
		}
	}
	suffix := fmt.Sprintf("等 %d 个话题 · %s", len(cleanTopics), suffixLabel)
	avail := maxRunes - utf8.RuneCountInString(suffix)
	if avail < 4 {
		return clipSubtitleRunes(suffixLabel, maxRunes)
	}
	return clipSubtitleRunes(cleanTopics[0], avail) + suffix
}

// feishuCardHeaderFields computes the Feishu Card 2.0 header title & subtitle:
//   - Normal default cards promote the short topic (or concise multi-topic join)
//     to header.title and put specific context / batch count in header.subtitle
//     without repeating the topic name (falling back to "Collie" only when untagged).
//   - Actionable / error / resolved cards drop the redundant "Collie · " prefix
//     and synthesize "话题 · 需要你" / "话题 · 出错了" / "话题 · 已处理" (or compact
//     multi-topic equivalents) in header.title, falling back to "需要你" / "出错了" /
//     "已处理" when untagged so header.subtitle gets the full width for context
//     or batch summaries.
func feishuCardHeaderFields(ns []notice, statusTitle, template string) (title, subtitle string) {
	if template != "default" {
		statusTitle = trimCollieStatusPrefix(statusTitle)
	}
	if strings.TrimSpace(statusTitle) == "" {
		statusTitle = "Collie"
	}
	if len(ns) == 0 {
		return statusTitle, ""
	}
	uniqueTopics, hasUntagged := feishuCardUniqueTopics(ns)

	if template == "default" {
		if len(ns) == 1 {
			tp := ""
			if len(uniqueTopics) == 1 {
				tp = collapseSingleLine(stripFeishuSubtitleMarkdown(uniqueTopics[0]))
			}
			ctx := feishuSingleNoticeContext(ns[0], tp)
			if tp != "" {
				return clipSubtitleRunes(tp, feishuCardTopicMaxRunes), clipSubtitleRunes(ctx, feishuCardSubtitleMaxRunes)
			}
			return statusTitle, clipSubtitleRunes(ctx, feishuCardSubtitleMaxRunes)
		}
		batchSub := feishuBatchSummary(ns)
		if batchTitle := feishuBatchTopicTitle(uniqueTopics, hasUntagged, feishuCardTopicMaxRunes); batchTitle != "" {
			return batchTitle, batchSub
		}
		return statusTitle, batchSub
	}

	if len(ns) == 1 {
		tpClean := ""
		if len(uniqueTopics) == 1 {
			tpClean = collapseSingleLine(stripFeishuSubtitleMarkdown(uniqueTopics[0]))
		}
		ctx := feishuSingleNoticeContext(ns[0], tpClean)
		return feishuCombineTopicAndContext(tpClean, statusTitle, feishuCardTopicMaxRunes, true),
			clipSubtitleRunes(ctx, feishuCardSubtitleMaxRunes)
	}
	batchSub := feishuBatchSummary(ns)
	return feishuBatchTopicWithSuffix(uniqueTopics, hasUntagged, statusTitle, feishuCardTopicMaxRunes),
		clipSubtitleRunes(batchSub, feishuCardSubtitleMaxRunes)
}

// feishuCardTopic cleans and bounds a topic title for Feishu card headers
// (single line, IPv6-sanitized, rune-capped with an ellipsis). Returns "" when
// blank so untagged cards omit the topic cleanly.
func feishuCardTopic(raw string) string {
	s := cleanTopic(sanitizeFeishuCardText(raw))
	if s == "" {
		return ""
	}
	return clipSubtitleRunes(s, feishuCardTopicMaxRunes)
}

// buildFeishuCardHeader builds a Feishu Card JSON 2.0 header, adding a single-
// line plain_text subtitle only when subtitle is non-empty after sanitization.
func buildFeishuCardHeader(title, template, subtitle string) map[string]any {
	if strings.TrimSpace(title) == "" {
		title = "Collie"
	}
	h := map[string]any{
		"title":    map[string]string{"tag": "plain_text", "content": title},
		"template": template,
	}
	if sub := sanitizeFeishuCardSubtitle(subtitle); sub != "" {
		h["subtitle"] = map[string]string{"tag": "plain_text", "content": sub}
	}
	return h
}

// appendLarkFooter appends a restrained Card JSON 2.0 divider and notation
// caption linking to Collie's public homepage.
func appendLarkFooter(els []any) []any {
	return append(els,
		map[string]any{"tag": "hr"},
		map[string]any{
			"tag":       "markdown",
			"content":   larkFooterMarkdown,
			"text_size": "notation",
		},
	)
}

// larkCard is a Feishu card (JSON 2.0): the header says how much it matters
// (orange when it needs you, as on the page), the body is Collie's own
// Markdown, and a button opens Collie.
func larkCard(ns []notice, link string) string {
	link = larkJumpURL(link)
	title, color := "Collie", "default" // plain white: colour only when it needs you
	for _, n := range ns {
		switch {
		case n.needsYou():
			title, color = "需要你", "orange"
		case n.tone == "error" && color != "orange":
			title, color = "出错了", "red"
		}
	}
	uniqueTopics, hasUntagged := feishuCardUniqueTopics(ns)
	headerTitle, headerSubtitle := feishuCardHeaderFields(ns, title, color)
	mixedBatchTopics := len(ns) > 1 && (len(uniqueTopics) > 1 || (len(uniqueTopics) == 1 && hasUntagged))

	var els []any
	for i, n := range ns {
		if i > 0 {
			els = append(els, map[string]any{"tag": "hr"})
		}
		t := clip(sanitizeFeishuCardText(n.text), 1500)
		if n.re != nil {
			t = "<font color='grey'>↩ " + larkEscape(n.re.line()) + "</font>\n" + t
		}
		itemLabel := ""
		if len(ns) > 1 && ((n.tone != "" && n.tone != "collie") || n.needsYou()) {
			itemLabel = "**" + n.label() + "**"
		}
		itemTopic := ""
		if mixedBatchTopics {
			if tp := feishuCardTopic(n.topic); tp != "" {
				itemTopic = "<font color='grey'>" + larkEscape(tp) + "</font>"
			}
		}
		switch {
		case itemLabel != "" && itemTopic != "":
			t = itemLabel + " · " + itemTopic + "\n" + t
		case itemLabel != "":
			t = itemLabel + "\n" + t
		case itemTopic != "":
			t = itemTopic + "\n" + t
		}
		if len(n.options) > 0 {
			var qs []string
			for _, o := range n.options {
				qs = append(qs, "「"+larkEscape(o)+"」")
			}
			t += "\n<font color='grey'>可选：" + strings.Join(qs, " · ") + "</font>"
		}
		els = append(els, map[string]any{"tag": "markdown", "content": t})
	}
	if link != "" {
		els = append(els, map[string]any{
			"tag": "button", "type": "default", "width": "default",
			"text":      map[string]string{"tag": "plain_text", "content": "打开 Collie"},
			"behaviors": []any{map[string]string{"type": "open_url", "default_url": link}},
		})
	}
	els = appendLarkFooter(els)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.Encode(map[string]any{
		"schema": "2.0",
		"config": map[string]any{"summary": map[string]string{"content": clip(cardSummary(ns), 60)}},
		"header": buildFeishuCardHeader(headerTitle, color, headerSubtitle),
		"body":   map[string]any{"elements": els},
	})
	return strings.TrimSuffix(buf.String(), "\n")
}

// larkEscape keeps quoted text from being read as card Markdown.
var larkEscape = strings.NewReplacer("<", "&lt;", ">", "&gt;", "*", "\\*", "`", "'", "[", "\\[", "_", "\\_").Replace

// cardSummary is what the chat list shows for the card: the first line of
// what matters most (needs you, then an error, else the latest), without
// the Markdown marks the list would show as they are.
var mdMarks = strings.NewReplacer("**", "", "__", "", "`", "")

func cardSummary(ns []notice) string {
	pick := ns[len(ns)-1]
	for _, n := range ns {
		if n.tone == "error" {
			pick = n
		}
	}
	for _, n := range ns {
		if n.needsYou() {
			pick = n
		}
	}
	for _, l := range strings.Split(sanitizeFeishuCardText(pick.text), "\n") {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#>-*• "))
		if l = strings.TrimSpace(mdMarks.Replace(l)); l != "" {
			return l
		}
	}
	return pick.label()
}
