package collie

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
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
	bodyText := clipFeishuCardMarkdown(sanitizeFeishuCardText(e.Text), 3500)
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
		for i, opt := range opts {
			btnType := "default"
			if i == 0 {
				btnType = "primary"
			}
			els = append(els, map[string]any{
				"tag":   "button",
				"type":  btnType,
				"width": "default",
				"text":  map[string]string{"tag": "plain_text", "content": clip(opt, 80)},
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
		map[string]any{"tag": "markdown", "content": clipFeishuCardMarkdown(sanitizeFeishuCardText(markdownBody), 3500)},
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
