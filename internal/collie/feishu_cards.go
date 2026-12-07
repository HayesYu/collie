package collie

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// feishuCardMaxBodyRunes caps a single card body markdown element while
	// staying comfortably below Feishu Card JSON 2.0's 30 KB payload limit
	// even when a full numbered option list is appended below.
	feishuCardMaxBodyRunes = 6000
	// feishuCardBodyTailRunes preserves trailing approval context/questions
	// when an extra-long body exceeds feishuCardMaxBodyRunes.
	feishuCardBodyTailRunes = 1200
	// feishuOptionLongDisplayWidth (~14 CJK chars / 28 ASCII chars) is the
	// threshold where Feishu mobile single-line buttons start ellipsizing.
	feishuOptionLongDisplayWidth = 28
	// feishuOptionCompactBtnWidth caps numbered button labels so full-width
	// mobile buttons keep the index and leading context readable on one line.
	feishuOptionCompactBtnWidth = 30
)

// ---------------------------------------------------------------- card builders (JSON 2.0)

func marshalJSONNoEscapeHTML(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func marshalCardJSON(card map[string]any) (string, error) {
	return marshalJSONNoEscapeHTML(card)
}

var feishuMentionOpenIDRe = regexp.MustCompile(`^ou_[A-Za-z0-9_-]{1,125}$`)

func sanitizeFeishuMentionOpenID(openID string) string {
	openID = strings.TrimSpace(openID)
	if !feishuMentionOpenIDRe.MatchString(openID) {
		return ""
	}
	return openID
}

func sanitizeFeishuTextMentionName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(name))
	lastSpace := false
	for _, r := range name {
		switch r {
		case '<', '>':
			continue
		case '\r', '\n', '\t':
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
		default:
			if r < 0x20 || r == 0x7f {
				continue
			}
			b.WriteRune(r)
			lastSpace = r == ' '
		}
	}
	return strings.TrimSpace(b.String())
}

func feishuTextMentionTag(openID, name string) string {
	id := sanitizeFeishuMentionOpenID(openID)
	if id == "" {
		return ""
	}
	return fmt.Sprintf(`<at user_id="%s">%s</at>`, id, sanitizeFeishuTextMentionName(name))
}

func prependFeishuTextMention(text, openID, name string) string {
	if strings.Contains(strings.ToLower(text), "<at user_id=") {
		return text
	}
	tag := feishuTextMentionTag(openID, name)
	if tag == "" {
		return text
	}
	if text == "" {
		return tag
	}
	return tag + " " + text
}

func firstValidFeishuOpenID(ids []string) string {
	for _, id := range ids {
		if clean := sanitizeFeishuMentionOpenID(id); clean != "" {
			return clean
		}
	}
	return ""
}

func feishuMentionTag(openID string) string {
	id := sanitizeFeishuMentionOpenID(openID)
	if id == "" {
		return ""
	}
	return "<at id=" + id + "></at>"
}

func prependFeishuMention(content, mentionTag string) string {
	if mentionTag == "" || strings.Contains(content, mentionTag) {
		return content
	}
	if content == "" {
		return mentionTag
	}
	return mentionTag + "\n" + content
}

func entryNeedsFeishuMention(e *Entry, opts []string) bool {
	if e == nil {
		return false
	}
	if e.suppressFeishuMention && e.Tone != "blocked" && e.Tone != "error" {
		return false
	}
	return len(opts) > 0 || e.Check || e.Tone == "blocked" || e.Tone == "error"
}

func noticeNeedsFeishuMention(n notice) bool {
	if n.suppressMention && n.tone != "blocked" && n.tone != "error" {
		return false
	}
	return len(cleanOptions(n.options)) > 0 || n.check || n.tone == "blocked" || n.tone == "error"
}

func noticesNeedFeishuMention(ns []notice) bool {
	for _, n := range ns {
		if noticeNeedsFeishuMention(n) {
			return true
		}
	}
	return false
}

func buildFeishuNoticesCard(ns []notice, link, mentionOpenID string) string {
	raw := larkCard(ns, link)
	if !noticesNeedFeishuMention(ns) {
		return raw
	}
	mentionTag := feishuMentionTag(mentionOpenID)
	if mentionTag == "" {
		return raw
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return raw
	}
	body, _ := doc["body"].(map[string]any)
	els, _ := body["elements"].([]any)
	for _, el := range els {
		m, ok := el.(map[string]any)
		if !ok || m["tag"] != "markdown" || m["text_size"] == "notation" {
			continue
		}
		content, _ := m["content"].(string)
		m["content"] = prependFeishuMention(content, mentionTag)
		updated, err := marshalCardJSON(doc)
		if err != nil {
			return raw
		}
		return updated
	}
	return raw
}

func buildFeishuEntryCard(e *Entry, link string, resolvedSummary string) map[string]any {
	return buildFeishuEntryCardWithMention(e, link, resolvedSummary, "")
}

func buildFeishuEntryCardWithMention(e *Entry, link, resolvedSummary, mentionOpenID string) map[string]any {
	link = larkJumpURL(link)
	opts := cleanOptions(e.Options)
	needsAction := len(opts) > 0 || e.Check || e.Tone == "blocked"

	title, color := "Collie", "default"
	switch {
	case resolvedSummary != "":
		title, color = "已处理", "grey"
	case needsAction:
		title, color = "需要你", "orange"
	case e.Tone == "error":
		title, color = "出错了", "red"
	}

	mentionTag := ""
	if resolvedSummary == "" && entryNeedsFeishuMention(e, opts) {
		mentionTag = feishuMentionTag(mentionOpenID)
	}

	var els []any
	bodyText := clipFeishuCardBody(sanitizeFeishuCardText(e.Text), feishuCardMaxBodyRunes, link != "")
	if mentionTag != "" {
		bodyText = prependFeishuMention(bodyText, mentionTag)
	}
	if e.Re != nil {
		bodyText = "<font color='grey'>↩ " + larkEscape(e.Re.line()) + "</font>\n" + bodyText
	}
	els = append(els, map[string]any{"tag": "markdown", "content": bodyText})

	if resolvedSummary != "" {
		els = append(els, map[string]any{
			"tag":     "markdown",
			"content": "<font color='grey'>✓ " + larkEscape(resolvedSummary) + "</font>",
		})
	} else if len(opts) > 0 {
		longOpts := hasLongFeishuOptions(opts)
		if longOpts {
			els = append(els, map[string]any{
				"tag":     "markdown",
				"content": formatFeishuOptionsMarkdown(opts),
			})
		}
		for i, opt := range opts {
			btnType := "default"
			if i == 0 {
				btnType = "primary"
			}
			els = append(els, map[string]any{
				"tag":   "button",
				"type":  btnType,
				"width": "fill",
				"text":  map[string]string{"tag": "plain_text", "content": formatFeishuOptionButtonLabel(i, opt, longOpts)},
				"behaviors": []any{
					map[string]any{
						"type": "callback",
						"value": map[string]string{
							"action":   "pick_opt",
							"entry_id": e.ID,
							"opt_idx":  strconv.Itoa(i),
						},
					},
				},
			})
		}
	} else if e.Check {
		els = append(els, map[string]any{
			"tag":   "button",
			"type":  "primary",
			"width": "default",
			"text":  map[string]string{"tag": "plain_text", "content": "已处理"},
			"behaviors": []any{
				map[string]any{
					"type": "callback",
					"value": map[string]string{
						"action":   "ack",
						"entry_id": e.ID,
					},
				},
			},
		})
	}

	if link != "" {
		els = append(els, map[string]any{
			"tag":   "button",
			"type":  "default",
			"width": "default",
			"text":  map[string]string{"tag": "plain_text", "content": "打开 Collie"},
			"behaviors": []any{
				map[string]string{"type": "open_url", "default_url": link},
			},
		})
	}
	els = appendLarkFooter(els)

	entryNotice := notice{
		tone:        e.Tone,
		text:        e.Text,
		topic:       e.Topic,
		workerLabel: e.feishuWorkerLabel,
		re:          e.Re,
		options:     opts,
		check:       e.Check,
	}
	summary := cardSummary([]notice{entryNotice})
	headerTitle, headerSubtitle := feishuCardHeaderFields([]notice{entryNotice}, title, color)
	return map[string]any{
		"schema": "2.0",
		"config": map[string]any{
			"update_multi": true,
			"summary":      map[string]string{"content": clip(summary, 60)},
		},
		"header": buildFeishuCardHeader(headerTitle, color, headerSubtitle),
		"body":   map[string]any{"elements": els},
	}
}

func buildFeishuTestCard(link string) map[string]any {
	link = larkJumpURL(link)
	els := []any{
		map[string]any{
			"tag":     "markdown",
			"content": "飞书主动长连接验证成功！之后可以直接在这里私信或在群里 @Collie 派活，Collie 的选项按钮也会直接推送到这里。",
		},
		map[string]any{
			"tag":   "button",
			"type":  "primary",
			"width": "default",
			"text":  map[string]string{"tag": "plain_text", "content": "点我验证按钮回调"},
			"behaviors": []any{
				map[string]any{
					"type":  "callback",
					"value": map[string]string{"action": "test_ping"},
				},
			},
		},
	}
	if link != "" {
		els = append(els, map[string]any{
			"tag":   "button",
			"type":  "default",
			"width": "default",
			"text":  map[string]string{"tag": "plain_text", "content": "打开 Collie"},
			"behaviors": []any{
				map[string]string{"type": "open_url", "default_url": link},
			},
		})
	}
	els = appendLarkFooter(els)
	return map[string]any{
		"schema": "2.0",
		"config": map[string]any{
			"update_multi": true,
			"summary":      map[string]string{"content": "Collie 飞书长连接验证卡片"},
		},
		"header": map[string]any{
			"title":    map[string]string{"tag": "plain_text", "content": "Collie · 连通验证"},
			"template": "green",
		},
		"body": map[string]any{"elements": els},
	}
}

func buildFeishuNoticeCard(title, template, markdownBody, link string) map[string]any {
	link = larkJumpURL(link)
	els := []any{
		map[string]any{"tag": "markdown", "content": clipFeishuCardBody(sanitizeFeishuCardText(markdownBody), feishuCardMaxBodyRunes, link != "")},
	}
	if link != "" {
		els = append(els, map[string]any{
			"tag":   "button",
			"type":  "default",
			"width": "default",
			"text":  map[string]string{"tag": "plain_text", "content": "打开 Collie"},
			"behaviors": []any{
				map[string]string{"type": "open_url", "default_url": link},
			},
		})
	}
	els = appendLarkFooter(els)
	return map[string]any{
		"schema": "2.0",
		"config": map[string]any{
			"update_multi": true,
			"summary":      map[string]string{"content": clip(title, 60)},
		},
		"header": map[string]any{
			"title":    map[string]string{"tag": "plain_text", "content": title},
			"template": template,
		},
		"body": map[string]any{"elements": els},
	}
}

func feishuRuneDisplayWidth(r rune) int {
	if r < 0x80 {
		return 1
	}
	switch {
	case r >= 0x1100 && r <= 0x115f,
		r >= 0x2e80 && r <= 0xa4cf,
		r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff,
		r >= 0xfe10 && r <= 0xfe19,
		r >= 0xfe30 && r <= 0xfe6f,
		r >= 0xff01 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6,
		r >= 0x1f300 && r <= 0x1faff,
		r >= 0x20000 && r <= 0x3fffd:
		return 2
	default:
		return 1
	}
}

func feishuDisplayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += feishuRuneDisplayWidth(r)
	}
	return w
}

func clipFeishuDisplayWidth(s string, maxWidth int) string {
	s = strings.TrimSpace(s)
	if maxWidth <= 0 || feishuDisplayWidth(s) <= maxWidth {
		return s
	}
	if maxWidth <= 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := feishuRuneDisplayWidth(r)
		if w+rw > maxWidth-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return strings.TrimRight(b.String(), " \t") + "…"
}

func hasLongFeishuOptions(opts []string) bool {
	for _, opt := range opts {
		if feishuDisplayWidth(opt) > feishuOptionLongDisplayWidth {
			return true
		}
	}
	return false
}

func stripMatchingFeishuOptionIndex(idx int, opt string) string {
	num := strconv.Itoa(idx + 1)
	if !strings.HasPrefix(opt, num) {
		return opt
	}
	rest := opt[len(num):]
	if rest == "" {
		return opt
	}
	r, size := utf8.DecodeRuneInString(rest)
	switch r {
	case '.', '、', ')', '）', ':', '：':
		after := rest[size:]
		if r == '.' && len(after) > 0 && after[0] >= '0' && after[0] <= '9' {
			// Preserve decimals/versions such as "1.5x rollout".
			return opt
		}
		if trimmed := strings.TrimSpace(after); trimmed != "" {
			return trimmed
		}
	}
	return opt
}

func formatFeishuOptionButtonLabel(idx int, opt string, numbered bool) string {
	if !numbered {
		return opt
	}
	prefix := fmt.Sprintf("%d. ", idx+1)
	body := stripMatchingFeishuOptionIndex(idx, opt)
	avail := feishuOptionCompactBtnWidth - feishuDisplayWidth(prefix)
	if avail < 6 {
		avail = 6
	}
	return prefix + clipFeishuDisplayWidth(body, avail)
}

func formatFeishuOptionsMarkdown(opts []string) string {
	var b strings.Builder
	b.WriteString("**选项说明**")
	for i, opt := range opts {
		clean := bareIPv6URLRe.ReplaceAllString(opt, "")
		clean = bareIPv6HostRe.ReplaceAllString(clean, "")
		clean = strings.TrimSpace(clean)
		if clean == "" {
			clean = opt
		}
		fmt.Fprintf(&b, "\n**%d.** %s", i+1, larkEscape(clean))
	}
	return b.String()
}

// clipFeishuCardBody keeps short/medium card bodies verbatim up to maxRunes,
// and for extra-long bodies preserves both the leading context and trailing
// summary/approval question with a clear omission marker in between.
func clipFeishuCardBody(s string, maxRunes int, hasLink bool) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	notice := "<font color='grey'>…… 已省略中间部分内容 ……</font>"
	if hasLink {
		notice = "<font color='grey'>…… 已省略中间部分内容，点下方「打开 Collie」查看完整全文 ……</font>"
	}
	noticeRunes := utf8.RuneCountInString(notice) + 4
	tailBudget := min(feishuCardBodyTailRunes, maxRunes/4)
	headBudget := maxRunes - tailBudget - noticeRunes
	if tailBudget < 80 || headBudget < 160 {
		return clipFeishuCardMarkdown(s, maxRunes)
	}

	head := trimTrailingFeishuClipEllipsis(clipFeishuCardMarkdown(s, headBudget))
	tail := extractFeishuCardMarkdownTail(s, tailBudget)
	if tail == "" {
		return clipFeishuCardMarkdown(s, maxRunes)
	}
	return head + "\n\n" + notice + "\n\n" + tail
}

func trimTrailingFeishuClipEllipsis(s string) string {
	if strings.HasSuffix(s, "\n…") {
		return strings.TrimSuffix(s, "\n…")
	}
	return strings.TrimSuffix(s, "…")
}

func extractFeishuCardMarkdownTail(s string, maxRunes int) string {
	totalRunes := utf8.RuneCountInString(s)
	if maxRunes <= 0 || totalRunes <= maxRunes {
		return strings.TrimSpace(s)
	}
	startRune := totalRunes - maxRunes
	byteStart := 0
	for i := 0; i < startRune && byteStart < len(s); i++ {
		_, size := utf8.DecodeRuneInString(s[byteStart:])
		byteStart += size
	}

	tailStart := byteStart
	alignedToLine := false
	if nl := strings.IndexByte(s[byteStart:], '\n'); nl >= 0 {
		cand := byteStart + nl + 1
		for cand < len(s) && s[cand] == '\n' {
			cand++
		}
		if cand < len(s) && utf8.RuneCountInString(s[cand:]) >= maxRunes/3 {
			tailStart = cand
			alignedToLine = true
		}
	}
	if !alignedToLine {
		lookbackStart := max(0, tailStart-80)
		before := s[lookbackStart:tailStart]
		if lt := strings.LastIndexByte(before, '<'); lt >= 0 && lt > strings.LastIndexByte(before, '>') {
			seg := s[tailStart:]
			limit := min(len(seg), 80)
			if gt := strings.IndexByte(seg[:limit], '>'); gt >= 0 {
				tailStart += gt + 1
			}
		}
	}

	inFence := false
	var fenceCh byte
	fenceLen := 0
	openFenceLine := ""
	for _, ln := range strings.Split(s[:tailStart], "\n") {
		if !inFence {
			if fm := feishuFenceOpenRe.FindStringSubmatch(ln); fm != nil {
				ch := fm[2][0]
				if !(ch == '`' && strings.ContainsRune(fm[3], '`')) {
					inFence = true
					fenceCh = ch
					fenceLen = len(fm[2])
					openFenceLine = strings.TrimSpace(ln)
					continue
				}
			}
		} else if isFeishuFenceClose(ln, fenceCh, fenceLen) {
			inFence = false
			openFenceLine = ""
		}
	}

	tail := strings.TrimLeft(s[tailStart:], "\n")
	if inFence && tail != "" {
		firstLine, rest, hasNL := strings.Cut(tail, "\n")
		if isFeishuFenceClose(firstLine, fenceCh, fenceLen) {
			if hasNL {
				tail = strings.TrimLeft(rest, "\n")
			} else {
				tail = ""
			}
		} else {
			tail = openFenceLine + "\n" + tail
		}
	}
	if strings.TrimSpace(tail) == "" {
		return ""
	}
	return balanceFeishuTailMarkdown(tail)
}

func balanceFeishuTailMarkdown(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	inFence := false
	var fenceCh byte
	fenceLen := 0
	var stack []string

	for _, ln := range lines {
		if !inFence {
			if fm := feishuFenceOpenRe.FindStringSubmatch(ln); fm != nil {
				ch := fm[2][0]
				if !(ch == '`' && strings.ContainsRune(fm[3], '`')) {
					inFence = true
					fenceCh = ch
					fenceLen = len(fm[2])
					out = append(out, ln)
					continue
				}
			}
			var cleaned string
			cleaned, stack = balanceFeishuTagsInLine(ln, stack)
			out = append(out, cleaned)
		} else {
			if isFeishuFenceClose(ln, fenceCh, fenceLen) {
				inFence = false
			}
			out = append(out, ln)
		}
	}

	res := strings.TrimSpace(strings.Join(out, "\n"))
	if res == "" {
		return ""
	}
	if inFence {
		res += "\n" + strings.Repeat(string(fenceCh), fenceLen)
		return res
	}
	var suffix strings.Builder
	for i := len(stack) - 1; i >= 0; i-- {
		suffix.WriteString("</")
		suffix.WriteString(stack[i])
		suffix.WriteByte('>')
	}
	return res + suffix.String()
}

func balanceFeishuTagsInLine(ln string, stack []string) (string, []string) {
	type tagEv struct {
		start int
		end   int
		name  string
		close bool
	}
	var evs []tagEv
	for _, loc := range feishuFeishuOpenTagRe.FindAllStringSubmatchIndex(ln, -1) {
		evs = append(evs, tagEv{start: loc[0], end: loc[1], name: strings.ToLower(ln[loc[2]:loc[3]]), close: false})
	}
	for _, loc := range feishuFeishuCloseTagRe.FindAllStringSubmatchIndex(ln, -1) {
		evs = append(evs, tagEv{start: loc[0], end: loc[1], name: strings.ToLower(ln[loc[2]:loc[3]]), close: true})
	}
	if len(evs) == 0 {
		return ln, stack
	}
	for i := 1; i < len(evs); i++ {
		for j := i; j > 0 && evs[j].start < evs[j-1].start; j-- {
			evs[j], evs[j-1] = evs[j-1], evs[j]
		}
	}
	var b strings.Builder
	b.Grow(len(ln))
	pos := 0
	for _, ev := range evs {
		if ev.start < pos {
			continue
		}
		b.WriteString(ln[pos:ev.start])
		if !ev.close {
			stack = append(stack, ev.name)
			b.WriteString(ln[ev.start:ev.end])
		} else {
			matched := -1
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i] == ev.name {
					matched = i
					break
				}
			}
			if matched >= 0 {
				stack = append(stack[:matched], stack[matched+1:]...)
				b.WriteString(ln[ev.start:ev.end])
			}
		}
		pos = ev.end
	}
	b.WriteString(ln[pos:])
	return b.String(), stack
}
