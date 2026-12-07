package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	larkcallback "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

type recordingFeishuCardSink struct {
	events []HumanEvent
}

func (s *recordingFeishuCardSink) EmitHuman(_ context.Context, ev HumanEvent) error {
	s.events = append(s.events, ev)
	return nil
}

func (s *recordingFeishuCardSink) EmitEvent(_ context.Context, _ ExternalEvent) (bool, error) {
	return true, nil
}

func (s *recordingFeishuCardSink) ReportHealth(_ HealthState, _ string) {}

type parsedFeishuCard struct {
	Schema string `json:"schema"`
	Body   struct {
		Elements []map[string]any `json:"elements"`
	} `json:"body"`
}

func decodeFeishuCardForTest(t *testing.T, card map[string]any) (string, parsedFeishuCard) {
	t.Helper()
	raw, err := marshalCardJSON(card)
	if err != nil {
		t.Fatalf("marshalCardJSON: %v", err)
	}
	var doc parsedFeishuCard
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal card JSON: %v\n%s", err, raw)
	}
	return raw, doc
}

func extractPickOptButtons(els []map[string]any) []map[string]any {
	var out []map[string]any
	for _, el := range els {
		if el["tag"] != "button" {
			continue
		}
		behaviors, _ := el["behaviors"].([]any)
		for _, b := range behaviors {
			bm, _ := b.(map[string]any)
			if bm["type"] != "callback" {
				continue
			}
			val, _ := bm["value"].(map[string]any)
			if val["action"] == "pick_opt" {
				out = append(out, el)
				break
			}
		}
	}
	return out
}

func TestFeishuCardShortOptionsStayMinimal(t *testing.T) {
	t.Parallel()

	boundary14CJK := strings.Repeat("批", 14) // display width = 28 == feishuOptionLongDisplayWidth
	entry := &Entry{
		ID:      "e_short_opts",
		Text:    "请确认是否执行本次发布？",
		Options: []string{"立即执行", boundary14CJK, "暂缓"},
	}

	raw, doc := decodeFeishuCardForTest(t, buildFeishuEntryCardWithMention(entry, "http://127.0.0.1:7788/#/collie", "", "ou_owner_1"))
	if doc.Schema != "2.0" {
		t.Fatalf("schema = %q, want 2.0", doc.Schema)
	}
	if strings.Contains(raw, "**选项说明**") {
		t.Fatalf("short options should not add redundant option legend block:\n%s", raw)
	}
	body0, _ := doc.Body.Elements[0]["content"].(string)
	if !strings.Contains(body0, "<at id=ou_owner_1></at>") {
		t.Fatalf("missing push mention tag in body[0]: %q", body0)
	}

	btns := extractPickOptButtons(doc.Body.Elements)
	if len(btns) != 3 {
		t.Fatalf("pick_opt buttons = %d, want 3", len(btns))
	}
	wantLabels := []string{"立即执行", boundary14CJK, "暂缓"}
	for i, btn := range btns {
		if btn["width"] != "fill" {
			t.Fatalf("btn[%d] width = %v, want fill", i, btn["width"])
		}
		txt, _ := btn["text"].(map[string]any)["content"].(string)
		if txt != wantLabels[i] {
			t.Fatalf("btn[%d] text = %q, want %q", i, txt, wantLabels[i])
		}
		val := btn["behaviors"].([]any)[0].(map[string]any)["value"].(map[string]any)
		if val["entry_id"] != entry.ID || val["opt_idx"] != fmt.Sprintf("%d", i) {
			t.Fatalf("btn[%d] callback value = %#v", i, val)
		}
	}

	// Resolved card removes buttons and mention cleanly.
	resolvedRaw, resolvedDoc := decodeFeishuCardForTest(t, buildFeishuEntryCardWithMention(entry, "http://127.0.0.1:7788/#/collie", "已选择：立即执行", "ou_owner_1"))
	if strings.Contains(resolvedRaw, "<at ") {
		t.Fatalf("resolved card must omit <at>: %s", resolvedRaw)
	}
	if got := extractPickOptButtons(resolvedDoc.Body.Elements); len(got) != 0 {
		t.Fatalf("resolved card must have 0 pick_opt buttons, got %d", len(got))
	}
}

func TestFeishuCardLongOptionsBodyListCompactButtonsAndCallbackParity(t *testing.T) {
	t.Parallel()

	longCN := "先按样例表跑完增量核验，确认字段完整且无回归后再切全量回刷并同步更新文档与监控指标"
	longEN := "Approve rollout to 10 percent canary traffic and watch error rate for 24 hours before full promotion"
	shortOpt := "暂缓"
	prefixedOpt := "4. 先只跑离线校验脚本并在测试环境观察两小时再决定是否上线"
	decimalOpt := "5.5 倍扩容方案并开启自动降级与熔断保护阈值校验"
	specialOpt := "确认发送 <tag> & *bold* _it_ [v2] 到目标通道（附回滚说明）"

	opts := []string{longCN, longEN, shortOpt, prefixedOpt, decimalOpt, specialOpt}
	entry := &Entry{
		ID:      "e_long_opts",
		Text:    "请拍板下一步发布策略：",
		Options: opts,
	}

	raw, doc := decodeFeishuCardForTest(t, buildFeishuEntryCardWithMention(entry, "http://127.0.0.1:7788/#/collie", "", "ou_owner_1"))
	body0, _ := doc.Body.Elements[0]["content"].(string)
	if !strings.Contains(body0, "<at id=ou_owner_1></at>") {
		t.Fatalf("missing push mention tag in body[0]: %q", body0)
	}

	// Element[1] must be the dedicated numbered options legend with complete escaped text.
	if len(doc.Body.Elements) < 2 || doc.Body.Elements[1]["tag"] != "markdown" {
		t.Fatalf("expected markdown option legend at elements[1], got %#v", doc.Body.Elements)
	}
	legend, _ := doc.Body.Elements[1]["content"].(string)
	if !strings.HasPrefix(legend, "**选项说明**\n") {
		t.Fatalf("legend header mismatch: %q", legend)
	}
	for i, opt := range opts {
		wantLine := fmt.Sprintf("**%d.** %s", i+1, larkEscape(opt))
		if !strings.Contains(legend, wantLine) {
			t.Fatalf("legend missing full option %d:\nwant substring: %q\nfull legend:\n%s", i+1, wantLine, legend)
		}
	}
	if strings.Contains(legend, "<tag>") {
		t.Fatalf("legend leaked unescaped HTML tag:\n%s", legend)
	}

	// Buttons must be fill-width, numbered 1..N, compact on mobile, and keep exact pick_opt callbacks.
	btns := extractPickOptButtons(doc.Body.Elements)
	if len(btns) != len(opts) {
		t.Fatalf("pick_opt buttons = %d, want %d", len(btns), len(opts))
	}
	for i, btn := range btns {
		if btn["width"] != "fill" {
			t.Fatalf("btn[%d] width = %v, want fill", i, btn["width"])
		}
		txt, _ := btn["text"].(map[string]any)["content"].(string)
		if !utf8.ValidString(txt) {
			t.Fatalf("btn[%d] text invalid UTF-8: %q", i, txt)
		}
		wantPrefix := fmt.Sprintf("%d. ", i+1)
		if !strings.HasPrefix(txt, wantPrefix) {
			t.Fatalf("btn[%d] text = %q, want prefix %q", i, txt, wantPrefix)
		}
		if w := feishuDisplayWidth(txt); w > feishuOptionCompactBtnWidth {
			t.Fatalf("btn[%d] text %q display width = %d > %d", i, txt, w, feishuOptionCompactBtnWidth)
		}
		val := btn["behaviors"].([]any)[0].(map[string]any)["value"].(map[string]any)
		if val["action"] != "pick_opt" || val["entry_id"] != entry.ID || val["opt_idx"] != fmt.Sprintf("%d", i) {
			t.Fatalf("btn[%d] callback mismatch: %#v", i, val)
		}
	}
	// Short option in mixed card stays un-ellipsized; already-numbered option avoids "4. 4. "; decimal option preserves "5.5".
	if got := btns[2]["text"].(map[string]any)["content"].(string); got != "3. 暂缓" {
		t.Fatalf("short option in mixed card = %q, want %q", got, "3. 暂缓")
	}
	if got := btns[3]["text"].(map[string]any)["content"].(string); strings.HasPrefix(got, "4. 4.") {
		t.Fatalf("already-numbered option doubled prefix: %q", got)
	}
	if got := btns[4]["text"].(map[string]any)["content"].(string); !strings.HasPrefix(got, "5. 5.5 ") {
		t.Fatalf("decimal option lost version prefix: %q", got)
	}
	if !strings.Contains(raw, `"type":"primary"`) {
		t.Fatalf("first option button should remain primary")
	}

	// Resolved card hides the unresolved option legend and buttons while preserving full picked summary.
	resolvedRaw, resolvedDoc := decodeFeishuCardForTest(t, buildFeishuEntryCardWithMention(entry, "http://127.0.0.1:7788/#/collie", "已选择："+longCN, "ou_owner_1"))
	if strings.Contains(resolvedRaw, "**选项说明**") {
		t.Fatalf("resolved card should omit unresolved option legend:\n%s", resolvedRaw)
	}
	if len(extractPickOptButtons(resolvedDoc.Body.Elements)) != 0 {
		t.Fatalf("resolved card must remove pick_opt buttons")
	}
	if !strings.Contains(resolvedRaw, longCN) {
		t.Fatalf("resolved card missing full picked option text")
	}

	// End-to-end callback parity: clicking button index 0 resolves to the FULL original long option text.
	sp, _, _ := newPendingTestEnv(t)
	created, _ := sp.Reply(mainThread, entry.Text, "", opts, false)
	fa := newFeishuAdapter(sp, nil)
	fa.mu.Lock()
	fa.activeCfg = FeishuConfig{AppID: "cli_test", AllowOpenIDs: []string{"ou_owner_1"}}
	fa.mu.Unlock()
	sink := &recordingFeishuCardSink{}
	resp, err := fa.handleCardAction(context.Background(), &larkcallback.CardActionTriggerEvent{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: "evt_long_opt_pick_0"}},
		Event: &larkcallback.CardActionTriggerRequest{
			Operator: &larkcallback.Operator{OpenID: "ou_owner_1"},
			Context:  &larkcallback.Context{OpenChatID: "oc_chat_1", OpenMessageID: "om_msg_1"},
			Action:   &larkcallback.CallBackAction{Value: map[string]any{"action": "pick_opt", "entry_id": created.ID, "opt_idx": "0"}},
		},
	}, sink)
	if err != nil {
		t.Fatalf("handleCardAction pick_opt: %v", err)
	}
	if resp == nil || resp.Toast == nil || resp.Toast.Type != "success" || resp.Card == nil {
		t.Fatalf("unexpected callback response: %+v", resp)
	}
	if len(sink.events) != 1 || sink.events[0].Text != longCN {
		t.Fatalf("callback emitted text = %+v, want exact full option %q", sink.events, longCN)
	}
}

func TestFeishuCardLongBodyTruncationPreservesContextAndOptions(t *testing.T) {
	t.Parallel()

	t.Run("4500-rune approval body is no longer truncated at legacy 3500 cap", func(t *testing.T) {
		t.Parallel()
		headAnchor := "HEAD_CONTEXT_4500"
		tailAnchor := "TAIL_QUESTION_4500：是否批准立即执行发布？"
		filler := strings.Repeat("审批上下文详情说明。", 440) // 4400 runes
		body := headAnchor + "\n\n" + filler + "\n\n" + tailAnchor

		entry := &Entry{
			ID:      "e_body_4500",
			Text:    body,
			Options: []string{"批准", "暂缓"},
		}
		_, doc := decodeFeishuCardForTest(t, buildFeishuEntryCardWithMention(entry, "http://127.0.0.1:7788/#/collie", "", "ou_owner_1"))
		body0, _ := doc.Body.Elements[0]["content"].(string)
		if !strings.Contains(body0, headAnchor) || !strings.Contains(body0, tailAnchor) {
			t.Fatalf("4500-rune body lost head or tail anchor")
		}
		if strings.Contains(body0, "已省略中间部分内容") {
			t.Fatalf("4500-rune body should not be truncated under %d-rune cap", feishuCardMaxBodyRunes)
		}

		// buildFeishuNoticeCard shares the same higher cap.
		_, noticeDoc := decodeFeishuCardForTest(t, buildFeishuNoticeCard("审批详情", "blue", body, "http://127.0.0.1:7788/#/collie"))
		noticeBody, _ := noticeDoc.Body.Elements[0]["content"].(string)
		if !strings.Contains(noticeBody, headAnchor) || !strings.Contains(noticeBody, tailAnchor) || strings.Contains(noticeBody, "已省略中间部分内容") {
			t.Fatalf("notice card should preserve 4500-rune body verbatim")
		}
	})

	t.Run("extra-long body preserves quote mention head tail and complete long options within 30KB", func(t *testing.T) {
		t.Parallel()
		headAnchor := "APPROVAL_HEAD_BEGIN：本次变更涉及以下核心模块"
		tailAnchor := "APPROVAL_TAIL_END：确认无误后请点击下方对应序号按钮批准执行"
		var lines []string
		lines = append(lines, headAnchor)
		for i := 0; i < 320; i++ {
			lines = append(lines, fmt.Sprintf("- 第 %03d 项变更明细：核验配置字段、索引结构与回滚脚本一致性检查", i+1))
		}
		lines = append(lines, tailAnchor)
		hugeBody := strings.Join(lines, "\n")
		if got := utf8.RuneCountInString(hugeBody); got <= feishuCardMaxBodyRunes {
			t.Fatalf("fixture body runes = %d, want > %d", got, feishuCardMaxBodyRunes)
		}

		maxedOpts := make([]string, maxReplyOptions)
		for i := range maxedOpts {
			maxedOpts[i] = fmt.Sprintf("方案 %d：", i+1) + strings.Repeat("详细执行说明与风险兜底", 20)
		}
		entry := &Entry{
			ID:      "e_huge_body",
			Text:    hugeBody,
			Options: maxedOpts,
			Re:      &Quote{Who: "你", Text: "请给出完整审批单"},
		}

		rawWithLink, docWithLink := decodeFeishuCardForTest(t, buildFeishuEntryCardWithMention(entry, "http://127.0.0.1:7788/#/collie", "", "ou_owner_1"))
		if len(rawWithLink) >= 30*1024 {
			t.Fatalf("worst-case card JSON size = %d bytes, must stay under Feishu 30 KB limit", len(rawWithLink))
		}
		body0, _ := docWithLink.Body.Elements[0]["content"].(string)
		for _, want := range []string{
			"↩",
			"<at id=ou_owner_1></at>",
			headAnchor,
			tailAnchor,
			"已省略中间部分内容，点下方「打开 Collie」查看完整全文",
		} {
			if !strings.Contains(body0, want) {
				t.Fatalf("truncated body[0] missing %q", want)
			}
		}
		if strings.Index(body0, "↩") > strings.Index(body0, "<at id=ou_owner_1></at>") {
			t.Fatalf("quote line must precede mention tag")
		}

		// Complete numbered options survive untouched in elements[1].
		legend, _ := docWithLink.Body.Elements[1]["content"].(string)
		for i, opt := range cleanOptions(maxedOpts) {
			wantLine := fmt.Sprintf("**%d.** %s", i+1, larkEscape(opt))
			if !strings.Contains(legend, wantLine) {
				t.Fatalf("option %d truncated or missing under huge body", i+1)
			}
		}

		// Without link, omission notice omits the "打开 Collie" hint cleanly.
		_, docNoLink := decodeFeishuCardForTest(t, buildFeishuEntryCardWithMention(entry, "", "", "ou_owner_1"))
		bodyNoLink, _ := docNoLink.Body.Elements[0]["content"].(string)
		if !strings.Contains(bodyNoLink, "已省略中间部分内容") || strings.Contains(bodyNoLink, "打开 Collie") {
			t.Fatalf("no-link omission notice mismatch:\n%s", bodyNoLink)
		}
	})

	t.Run("long body cut inside fenced code block and font tag keeps balanced markup", func(t *testing.T) {
		t.Parallel()
		var b strings.Builder
		b.WriteString("审批头部说明\n\n```diff\n")
		for i := 0; i < 240; i++ {
			fmt.Fprintf(&b, "+ line %03d: keep diff payload long enough to cross head and tail boundaries cleanly\n", i)
		}
		b.WriteString("```\n\n<font color='orange'>")
		for i := 0; i < 40; i++ {
			b.WriteString("尾部重点风险确认项，需要人工二次核对。")
		}
		b.WriteString("</font>\n最终问题：是否确认继续？")

		clipped := clipFeishuCardBody(b.String(), 2000, true)
		if !utf8.ValidString(clipped) {
			t.Fatalf("clipped body is not valid UTF-8")
		}
		if !strings.Contains(clipped, "审批头部说明") || !strings.Contains(clipped, "最终问题：是否确认继续？") {
			t.Fatalf("clipped body missing head or tail:\n%s", clipped)
		}
		// Fences must be balanced (even number of ``` lines).
		fenceCount := 0
		for _, ln := range strings.Split(clipped, "\n") {
			if strings.HasPrefix(strings.TrimSpace(ln), "```") {
				fenceCount++
			}
		}
		if fenceCount%2 != 0 {
			t.Fatalf("unbalanced fenced code blocks (count=%d):\n%s", fenceCount, clipped)
		}
		// <font ...> and </font> counts must match outside fences.
		openFonts := strings.Count(clipped, "<font ")
		closeFonts := strings.Count(clipped, "</font>")
		if openFonts != closeFonts {
			t.Fatalf("unbalanced <font> tags: open=%d close=%d\n%s", openFonts, closeFonts, clipped)
		}
	})

	t.Run("exact boundary 6000 vs 6001 runes and single-line mid-tag cut", func(t *testing.T) {
		t.Parallel()
		exact := strings.Repeat("审", feishuCardMaxBodyRunes)
		if got := clipFeishuCardBody(exact, feishuCardMaxBodyRunes, true); got != exact {
			t.Fatalf("exact %d-rune body was unexpectedly modified", feishuCardMaxBodyRunes)
		}

		overOne := "HEAD_6001" + strings.Repeat("正", feishuCardMaxBodyRunes-20) + "TAIL_6001_END"
		if utf8.RuneCountInString(overOne) <= feishuCardMaxBodyRunes {
			t.Fatalf("fixture should exceed %d runes, got %d", feishuCardMaxBodyRunes, utf8.RuneCountInString(overOne))
		}
		gotOver := clipFeishuCardBody(overOne, feishuCardMaxBodyRunes, true)
		if !utf8.ValidString(gotOver) {
			t.Fatalf("over-boundary clipped body invalid UTF-8")
		}
		if !strings.Contains(gotOver, "HEAD_6001") || !strings.Contains(gotOver, "TAIL_6001_END") || !strings.Contains(gotOver, "已省略中间部分内容") {
			t.Fatalf("6001-rune single-line body failed head+tail preservation")
		}

		// Cut falling inside a <font color='orange'> tag on a single line must not emit broken markup.
		midTagSingleLine := strings.Repeat("甲", 1500) + "<font color='orange'>" + strings.Repeat("乙", 495) + "</font>END_OK"
		gotMid := clipFeishuCardBody(midTagSingleLine, 1200, false)
		if !utf8.ValidString(gotMid) || !strings.Contains(gotMid, "END_OK") {
			t.Fatalf("single-line mid-tag cut lost tail: %q", gotMid)
		}
		if strings.Count(gotMid, "<font ") != strings.Count(gotMid, "</font>") {
			t.Fatalf("single-line mid-tag cut unbalanced font tags: open=%d close=%d\n%s",
				strings.Count(gotMid, "<font "), strings.Count(gotMid, "</font>"), gotMid)
		}
	})
}
