package collie

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	larkcallback "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

type parsedCardDoc struct {
	Schema string `json:"schema"`
	Config struct {
		Summary struct {
			Content string `json:"content"`
		} `json:"summary"`
	} `json:"config"`
	Header map[string]any `json:"header"`
	Body   struct {
		Elements []map[string]any `json:"elements"`
	} `json:"body"`
}

func parseCardDoc(t *testing.T, raw string) parsedCardDoc {
	t.Helper()
	var doc parsedCardDoc
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal card json: %v\n%s", err, raw)
	}
	if doc.Schema != "2.0" {
		t.Fatalf("card schema = %q, want 2.0", doc.Schema)
	}
	return doc
}

func cardHeaderTitle(t *testing.T, doc parsedCardDoc) (title, template string) {
	t.Helper()
	titleObj, _ := doc.Header["title"].(map[string]any)
	title, _ = titleObj["content"].(string)
	template, _ = doc.Header["template"].(string)
	return title, template
}

func cardHeaderSubtitle(doc parsedCardDoc) (string, bool) {
	raw, exists := doc.Header["subtitle"]
	if !exists {
		return "", false
	}
	subObj, ok := raw.(map[string]any)
	if !ok {
		return "", true
	}
	tag, _ := subObj["tag"].(string)
	if tag != "plain_text" {
		return "", true
	}
	content, _ := subObj["content"].(string)
	return content, true
}

func TestFeishuCardHeaderTopicVariants(t *testing.T) {
	t.Parallel()
	ownerID := "ou_topic_owner_01"
	wantAt := "<at id=" + ownerID + "></at>"
	link := "http://127.0.0.1:7788/#/collie"

	t.Run("without topic keeps header byte-clean without subtitle", func(t *testing.T) {
		cases := []struct {
			name     string
			entry    Entry
			resolved string
			wantTit  string
			wantTpl  string
		}{
			{"normal", Entry{ID: "e1", Text: "构建完成"}, "", "Collie", "default"},
			{"decision", Entry{ID: "e2", Text: "选哪个？", Options: []string{"A", "B"}}, "", "Collie · 需要你", "orange"},
			{"todo", Entry{ID: "e3", Text: "请确认结果", Check: true}, "", "Collie · 需要你", "orange"},
			{"blocked", Entry{ID: "e4", Text: "等待批准", Tone: "blocked"}, "", "Collie · 需要你", "orange"},
			{"error", Entry{ID: "e5", Text: "测试失败", Tone: "error"}, "", "Collie · 出错了", "red"},
			{"resolved", Entry{ID: "e6", Text: "选哪个？", Options: []string{"A"}}, "已选择：A", "Collie · 已处理", "grey"},
		}
		for _, tc := range cases {
			raw, err := marshalCardJSON(buildFeishuEntryCardWithMention(&tc.entry, link, tc.resolved, ownerID))
			if err != nil {
				t.Fatalf("%s: marshal: %v", tc.name, err)
			}
			doc := parseCardDoc(t, raw)
			gotTit, gotTpl := cardHeaderTitle(t, doc)
			if gotTit != tc.wantTit || gotTpl != tc.wantTpl {
				t.Fatalf("%s: header=(%q, %q), want (%q, %q)", tc.name, gotTit, gotTpl, tc.wantTit, tc.wantTpl)
			}
			if sub, has := cardHeaderSubtitle(doc); has {
				t.Fatalf("%s: expected no subtitle when Topic is empty, got %q", tc.name, sub)
			}
		}
	})

	t.Run("with topic displays single-line subtitle across all card variants without breaking mention or buttons", func(t *testing.T) {
		const topic = "版本发版评审"
		cases := []struct {
			name        string
			entry       Entry
			resolved    string
			wantTit     string
			wantTpl     string
			wantMention bool
			wantAction  string
		}{
			{"normal", Entry{ID: "e1", Text: "构建完成", Topic: topic}, "", "Collie", "default", false, ""},
			{"decision", Entry{ID: "e2", Text: "是否切灰度？", Options: []string{"切 10%", "暂缓"}, Topic: topic}, "", "Collie · 需要你", "orange", true, "pick_opt"},
			{"todo", Entry{ID: "e3", Text: "请核对回滚脚本", Check: true, Topic: topic}, "", "Collie · 需要你", "orange", true, "ack"},
			{"blocked", Entry{ID: "e4", Text: "等待批准执行", Tone: "blocked", Topic: topic}, "", "Collie · 需要你", "orange", true, ""},
			{"error", Entry{ID: "e5", Text: "发布校验失败", Tone: "error", Topic: topic}, "", "Collie · 出错了", "red", true, ""},
			{"resolved", Entry{ID: "e6", Text: "是否切灰度？", Options: []string{"切 10%"}, Topic: topic}, "已选择：切 10%", "Collie · 已处理", "grey", false, ""},
		}
		for _, tc := range cases {
			raw, err := marshalCardJSON(buildFeishuEntryCardWithMention(&tc.entry, link, tc.resolved, ownerID))
			if err != nil {
				t.Fatalf("%s: marshal: %v", tc.name, err)
			}
			doc := parseCardDoc(t, raw)
			gotTit, gotTpl := cardHeaderTitle(t, doc)
			if gotTit != tc.wantTit || gotTpl != tc.wantTpl {
				t.Fatalf("%s: header=(%q, %q), want (%q, %q)", tc.name, gotTit, gotTpl, tc.wantTit, tc.wantTpl)
			}
			sub, has := cardHeaderSubtitle(doc)
			if !has || sub != topic {
				t.Fatalf("%s: subtitle=(%q, %v), want (%q, true)", tc.name, sub, has, topic)
			}
			if gotAt := strings.Contains(raw, wantAt); gotAt != tc.wantMention {
				t.Fatalf("%s: hasMention=%v, want %v\n%s", tc.name, gotAt, tc.wantMention, raw)
			}
			if strings.Contains(doc.Config.Summary.Content, "<at") {
				t.Fatalf("%s: summary must stay clean: %q", tc.name, doc.Config.Summary.Content)
			}
			if tc.wantAction != "" && !strings.Contains(raw, `"action":"`+tc.wantAction+`"`) {
				t.Fatalf("%s: missing callback action %q in:\n%s", tc.name, tc.wantAction, raw)
			}
			if tc.resolved != "" && (strings.Contains(raw, `"action":"pick_opt"`) || strings.Contains(raw, `"action":"ack"`)) {
				t.Fatalf("%s: resolved card must remove interactive buttons:\n%s", tc.name, raw)
			}
		}
	})
}

func TestFeishuCardTopicSanitizeClipAndEscape(t *testing.T) {
	t.Parallel()

	t.Run("blank and control-only topics omit subtitle", func(t *testing.T) {
		for _, rawTopic := range []string{"", "   ", "\n\t\r", "\x00\x1b", "http://[2001:db8::1]:8443"} {
			raw, err := marshalCardJSON(buildFeishuEntryCard(&Entry{ID: "e1", Text: "ok", Topic: rawTopic}, "", ""))
			if err != nil {
				t.Fatalf("marshal(%q): %v", rawTopic, err)
			}
			doc := parseCardDoc(t, raw)
			if sub, has := cardHeaderSubtitle(doc); has {
				t.Fatalf("rawTopic=%q: expected no subtitle, got %q", rawTopic, sub)
			}
		}
	})

	t.Run("whitespace newlines IPv6 and ultra-long rune clipping", func(t *testing.T) {
		if got := feishuCardTopic("  登录\n白屏\t排查\x00  "); got != "登录 白屏 排查" {
			t.Fatalf("whitespace normalize = %q, want %q", got, "登录 白屏 排查")
		}
		if got := feishuCardTopic("节点（http://[2001:db8:1234::1]:8443）排查"); got != "节点排查" {
			t.Fatalf("ipv6 sanitize = %q, want %q", got, "节点排查")
		}

		exact36 := strings.Repeat("测", feishuCardTopicMaxRunes)
		if got := feishuCardTopic(exact36); got != exact36 {
			t.Fatalf("exact 36 runes altered: len=%d got=%q", utf8.RuneCountInString(got), got)
		}

		longCJK := strings.Repeat("话题标题超长测试", 10)
		gotCJK := feishuCardTopic(longCJK)
		if !utf8.ValidString(gotCJK) || utf8.RuneCountInString(gotCJK) != feishuCardTopicMaxRunes || !strings.HasSuffix(gotCJK, "…") {
			t.Fatalf("long CJK clip invalid: runes=%d got=%q", utf8.RuneCountInString(gotCJK), gotCJK)
		}

		longASCII := "Investigate intermittent webhook delivery timeout across worker pool retries"
		gotASCII := feishuCardTopic(longASCII)
		if !utf8.ValidString(gotASCII) || utf8.RuneCountInString(gotASCII) > feishuCardTopicMaxRunes || !strings.HasSuffix(gotASCII, "…") {
			t.Fatalf("long ASCII clip invalid: runes=%d got=%q", utf8.RuneCountInString(gotASCII), gotASCII)
		}
	})

	t.Run("special characters stay JSON-safe in plain_text subtitle and Markdown-escaped in mixed batch body", func(t *testing.T) {
		special := `Fix <tag> & *bold* _it_ [v2] "q" \p`
		raw, err := marshalCardJSON(buildFeishuEntryCard(&Entry{ID: "e_sp", Text: "完成", Topic: special}, "", ""))
		if err != nil {
			t.Fatalf("marshal special topic: %v", err)
		}
		doc := parseCardDoc(t, raw)
		sub, has := cardHeaderSubtitle(doc)
		if !has || sub != special {
			t.Fatalf("plain_text subtitle roundtrip = (%q, %v), want (%q, true)", sub, has, special)
		}

		mixedRaw := larkCard([]notice{
			{text: "第一条", topic: special},
			{text: "第二条", topic: "另一个话题"},
		}, "")
		mixedDoc := parseCardDoc(t, mixedRaw)
		mixedSub, hasMixedSub := cardHeaderSubtitle(mixedDoc)
		if !hasMixedSub || !strings.HasPrefix(mixedSub, "Fix <tag>") {
			t.Fatalf("mixed header subtitle = (%q, %v)", mixedSub, hasMixedSub)
		}
		firstBody, _ := mixedDoc.Body.Elements[0]["content"].(string)
		if strings.Contains(firstBody, "<tag>") || strings.Contains(firstBody, "*bold*") {
			t.Fatalf("mixed batch markdown body must escape special chars in topic:\n%s", firstBody)
		}
		if !strings.Contains(firstBody, "&lt;tag&gt;") || !strings.Contains(firstBody, `\*bold\*`) {
			t.Fatalf("mixed batch markdown body missing escaped topic:\n%s", firstBody)
		}
	})
}

func TestFeishuCardTopicInheritanceAndCallbacks(t *testing.T) {
	t.Parallel()
	_, sp, fa, ff, sink := setupFeishuTestHarness(t)
	ctx := context.Background()

	ownerID := "ou_allowed_owner"
	fa.mu.Lock()
	fa.lastInbound = feishuRoute{chatID: "oc_p2p_topic", chatType: "p2p", openID: ownerID, at: time.Now()}
	fa.lastP2P = fa.lastInbound
	fa.mu.Unlock()

	// 1) Direct --topic decision card: initial push, pick_opt callback, and idempotent double-click all keep topic.
	optEntry, _ := sp.ReplyWithTopic(mainThread, "灰度发布是否切 10% 流量？", "", []string{"切 10%", "先观望"}, false, nil, SourceMeta{}, false, "灰度发布")
	optCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
		return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), optEntry.ID)
	})
	optDoc := parseCardDoc(t, extractCardContent(optCall.Body))
	if tit, tpl := cardHeaderTitle(t, optDoc); tit != "Collie · 需要你" || tpl != "orange" {
		t.Fatalf("opt initial header = (%q, %q), want (Collie · 需要你, orange)", tit, tpl)
	}
	if sub, has := cardHeaderSubtitle(optDoc); !has || sub != "灰度发布" {
		t.Fatalf("opt initial subtitle = (%q, %v), want (灰度发布, true)", sub, has)
	}
	if !strings.Contains(extractCardContent(optCall.Body), "<at id="+ownerID+"></at>") {
		t.Fatalf("opt initial card missing <at> mention")
	}

	pickResp, err := fa.handleCardAction(ctx, &larkcallback.CardActionTriggerEvent{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: "evt_pick_topic_1"}},
		Event: &larkcallback.CardActionTriggerRequest{
			Operator: &larkcallback.Operator{OpenID: ownerID},
			Context:  &larkcallback.Context{OpenChatID: "oc_p2p_topic", OpenMessageID: "om_card_1"},
			Action:   &larkcallback.CallBackAction{Value: map[string]any{"action": "pick_opt", "entry_id": optEntry.ID, "opt_idx": "0"}},
		},
	}, sink)
	if err != nil || pickResp == nil || pickResp.Card == nil {
		t.Fatalf("handleCardAction pick_opt: resp=%+v err=%v", pickResp, err)
	}
	pickCardRaw, err := marshalCardJSON(pickResp.Card.Data.(map[string]any))
	if err != nil {
		t.Fatalf("marshal pick_opt card: %v", err)
	}
	pickDoc := parseCardDoc(t, pickCardRaw)
	if tit, tpl := cardHeaderTitle(t, pickDoc); tit != "Collie · 已处理" || tpl != "grey" {
		t.Fatalf("pick_opt updated header = (%q, %q), want (Collie · 已处理, grey)", tit, tpl)
	}
	if sub, has := cardHeaderSubtitle(pickDoc); !has || sub != "灰度发布" {
		t.Fatalf("pick_opt updated subtitle = (%q, %v), want (灰度发布, true)", sub, has)
	}
	if strings.Contains(pickCardRaw, "<at") {
		t.Fatalf("pick_opt updated card must not contain <at>:\n%s", pickCardRaw)
	}

	// Double-click idempotent refresh must also preserve the topic.
	dupResp, err := fa.handleCardAction(ctx, &larkcallback.CardActionTriggerEvent{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: "evt_pick_topic_dup"}},
		Event: &larkcallback.CardActionTriggerRequest{
			Operator: &larkcallback.Operator{OpenID: ownerID},
			Context:  &larkcallback.Context{OpenChatID: "oc_p2p_topic", OpenMessageID: "om_card_1"},
			Action:   &larkcallback.CallBackAction{Value: map[string]any{"action": "pick_opt", "entry_id": optEntry.ID, "opt_idx": "0"}},
		},
	}, sink)
	if err != nil || dupResp == nil || dupResp.Card == nil {
		t.Fatalf("handleCardAction duplicate: resp=%+v err=%v", dupResp, err)
	}
	dupCardRaw, _ := marshalCardJSON(dupResp.Card.Data.(map[string]any))
	if sub, has := cardHeaderSubtitle(parseCardDoc(t, dupCardRaw)); !has || sub != "灰度发布" {
		t.Fatalf("alreadyResolved card subtitle = (%q, %v), want (灰度发布, true)", sub, has)
	}

	// 2) Inherited topic via multi-hop Re.Entry chain on a --check todo card:
	//    stored Entry.Topic stays empty, initial card + ack callback both show inherited topic.
	sp.mu.Lock()
	rootUser := sp.addEntryLocked("user", mainThread, "排查登录白屏问题", "", "")
	rootUser.Topic = "登录白屏排查"
	followUser := sp.addEntryReLocked("user", mainThread, "顺便看下刷新令牌", "", "", &Quote{Entry: rootUser.ID, Who: "你", Text: "排查登录白屏问题"})
	sp.mu.Unlock()

	chkEntry, _ := sp.ReplyWithTopic(mainThread, "已补齐空态兜底，请确认线上现象。", followUser.ID, nil, true, nil, SourceMeta{}, false, "")
	if chkEntry.Topic != "" {
		t.Fatalf("inherited reply must not mutate stored Entry.Topic, got %q", chkEntry.Topic)
	}
	chkCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
		return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), chkEntry.ID)
	})
	chkDoc := parseCardDoc(t, extractCardContent(chkCall.Body))
	if sub, has := cardHeaderSubtitle(chkDoc); !has || sub != "登录白屏排查" {
		t.Fatalf("inherited --check card subtitle = (%q, %v), want (登录白屏排查, true)", sub, has)
	}

	ackResp, err := fa.handleCardAction(ctx, &larkcallback.CardActionTriggerEvent{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: "evt_ack_topic_1"}},
		Event: &larkcallback.CardActionTriggerRequest{
			Operator: &larkcallback.Operator{OpenID: ownerID},
			Context:  &larkcallback.Context{OpenChatID: "oc_p2p_topic", OpenMessageID: "om_card_2"},
			Action:   &larkcallback.CallBackAction{Value: map[string]any{"action": "ack", "entry_id": chkEntry.ID}},
		},
	}, sink)
	if err != nil || ackResp == nil || ackResp.Card == nil {
		t.Fatalf("handleCardAction ack: resp=%+v err=%v", ackResp, err)
	}
	ackCardRaw, _ := marshalCardJSON(ackResp.Card.Data.(map[string]any))
	ackDoc := parseCardDoc(t, ackCardRaw)
	if tit, tpl := cardHeaderTitle(t, ackDoc); tit != "Collie · 已处理" || tpl != "grey" {
		t.Fatalf("ack updated header = (%q, %q), want (Collie · 已处理, grey)", tit, tpl)
	}
	if sub, has := cardHeaderSubtitle(ackDoc); !has || sub != "登录白屏排查" {
		t.Fatalf("ack updated subtitle = (%q, %v), want (登录白屏排查, true)", sub, has)
	}

	// 3) Inherited topic via Worker.Topic and Worker.OriginEntry (without --topic on reply).
	sp.mu.Lock()
	sp.st.Workers["wk-pipeline"] = &Worker{Name: "wk-pipeline", Thread: mainThread, Kind: "claude", Status: "done", Topic: "流水线巡检"}
	origForWorker := sp.addEntryLocked("user", mainThread, "查下构建缓存", "", "")
	origForWorker.Topic = "构建缓存优化"
	sp.st.Workers["wk-origin"] = &Worker{Name: "wk-origin", Thread: mainThread, Kind: "claude", Status: "done", OriginEntry: origForWorker.ID}
	sp.mu.Unlock()

	if err := sp.Report("wk-pipeline", "流水线全部绿灯。"); err != nil {
		t.Fatalf("Report wk-pipeline: %v", err)
	}
	sp.mu.Lock()
	trigPipe := sp.st.Triggers[len(sp.st.Triggers)-1].ID
	sp.mu.Unlock()
	repPipe, _ := sp.ReplyWithTopic(mainThread, "流水线巡检完成，无异常。", "#"+trigPipe, nil, false, nil, SourceMeta{}, false, "")
	if repPipe.Topic != "" {
		t.Fatalf("worker-inherited reply must keep stored Topic empty, got %q", repPipe.Topic)
	}
	pipeCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
		return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), "流水线巡检完成，无异常。")
	})
	if sub, has := cardHeaderSubtitle(parseCardDoc(t, extractCardContent(pipeCall.Body))); !has || sub != "流水线巡检" {
		t.Fatalf("worker topic card subtitle = (%q, %v), want (流水线巡检, true)", sub, has)
	}

	if err := sp.Report("wk-origin", "缓存命中率提升至 92%。"); err != nil {
		t.Fatalf("Report wk-origin: %v", err)
	}
	sp.mu.Lock()
	trigOrig := sp.st.Triggers[len(sp.st.Triggers)-1].ID
	sp.mu.Unlock()
	_, _ = sp.ReplyWithTopic(mainThread, "缓存优化已生效，命中率 92%。", "#"+trigOrig, nil, false, nil, SourceMeta{}, false, "")
	origCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
		return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), "命中率 92%")
	})
	if sub, has := cardHeaderSubtitle(parseCardDoc(t, extractCardContent(origCall.Body))); !has || sub != "构建缓存优化" {
		t.Fatalf("worker origin fallback card subtitle = (%q, %v), want (构建缓存优化, true)", sub, has)
	}

	// 4) Topic pivot: closer explicit topic overrides older ancestor topic.
	sp.mu.Lock()
	pivotChild := sp.addEntryReLocked("collie", mainThread, "这里顺手开一个新话题。", "", "", &Quote{Entry: rootUser.ID, Who: "你", Text: "排查登录白屏问题"})
	pivotChild.Topic = "监控指标收敛"
	sp.mu.Unlock()
	_, _ = sp.ReplyWithTopic(mainThread, "监控指标已收敛完成。", pivotChild.ID, nil, false, nil, SourceMeta{}, false, "")
	pivotCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
		return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), "监控指标已收敛完成。")
	})
	if sub, has := cardHeaderSubtitle(parseCardDoc(t, extractCardContent(pivotCall.Body))); !has || sub != "监控指标收敛" {
		t.Fatalf("pivoted topic subtitle = (%q, %v), want (监控指标收敛, true)", sub, has)
	}

	// 5) Web-side SyncResolved (PATCH) preserves inherited topic in patched card header.
	webOpt, _ := sp.ReplyWithTopic(mainThread, "是否顺手清理旧缓存键？", followUser.ID, []string{"清理", "保留"}, false, nil, SourceMeta{}, false, "")
	ff.waitForCall(t, func(c fakeFeishuCall) bool {
		return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), webOpt.ID)
	})
	var extID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rec, _ := getIntegrationMessage(sp.db, webOpt.ID, feishuKind); rec != nil && rec.ExternalID != "" {
			extID = rec.ExternalID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if extID == "" {
		t.Fatalf("integration message mapping not persisted for %s", webOpt.ID)
	}
	sp.integrations.SyncResolved(ctx, webOpt.ID, "已在网页端选择：清理", "")
	patchCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
		return c.Method == http.MethodPatch && c.Path == "/open-apis/im/v1/messages/"+extID
	})
	patchDoc := parseCardDoc(t, extractCardContent(patchCall.Body))
	if tit, tpl := cardHeaderTitle(t, patchDoc); tit != "Collie · 已处理" || tpl != "grey" {
		t.Fatalf("SyncResolved patched header = (%q, %q), want (Collie · 已处理, grey)", tit, tpl)
	}
	if sub, has := cardHeaderSubtitle(patchDoc); !has || sub != "登录白屏排查" {
		t.Fatalf("SyncResolved patched subtitle = (%q, %v), want (登录白屏排查, true)", sub, has)
	}

	// 6) Cycle safety in Re.Entry chain returns empty cleanly.
	sp.mu.Lock()
	cycA := &Entry{ID: "e_cyc_a", Role: "user", Thread: mainThread, Text: "A", Re: &Quote{Entry: "e_cyc_b"}}
	cycB := &Entry{ID: "e_cyc_b", Role: "collie", Thread: mainThread, Text: "B", Re: &Quote{Entry: "e_cyc_a"}}
	sp.st.Entries = append(sp.st.Entries, cycA, cycB)
	gotCycle := sp.effectiveEntryTopicDisplayLocked(cycA)
	sp.mu.Unlock()
	if gotCycle != "" {
		t.Fatalf("cyclic untagged chain = %q, want empty", gotCycle)
	}
}

func TestLarkCardAndSendNoticesTopicDisplay(t *testing.T) {
	ownerID := "ou_allowed_owner"

	t.Run("larkCard single and same-topic batch avoid body duplication", func(t *testing.T) {
		single := parseCardDoc(t, larkCard([]notice{{text: "任务完成了", topic: "发布巡检"}}, ""))
		if sub, has := cardHeaderSubtitle(single); !has || sub != "发布巡检" {
			t.Fatalf("single notice subtitle = (%q, %v)", sub, has)
		}
		if body, _ := single.Body.Elements[0]["content"].(string); strings.Contains(body, "发布巡检") {
			t.Fatalf("single notice body should not duplicate header topic:\n%s", body)
		}

		sameBatchRaw := buildFeishuNoticesCard([]notice{
			{text: "步骤一完成", topic: "Auth Fix"},
			{tone: "error", text: "步骤二超时", topic: "auth fix"},
		}, "", ownerID)
		sameBatch := parseCardDoc(t, sameBatchRaw)
		if tit, tpl := cardHeaderTitle(t, sameBatch); tit != "Collie · 出错了" || tpl != "red" {
			t.Fatalf("same-topic batch header = (%q, %q)", tit, tpl)
		}
		if sub, has := cardHeaderSubtitle(sameBatch); !has || sub != "Auth Fix" {
			t.Fatalf("same-topic batch subtitle = (%q, %v), want (Auth Fix, true)", sub, has)
		}
		if strings.Count(sameBatchRaw, "<at id="+ownerID+"></at>") != 1 {
			t.Fatalf("same-topic error batch must mention owner once:\n%s", sameBatchRaw)
		}
		if body0, _ := sameBatch.Body.Elements[0]["content"].(string); strings.Contains(body0, "Auth Fix") {
			t.Fatalf("same-topic batch should not repeat topic per item:\n%s", body0)
		}
	})

	t.Run("larkCard mixed-topic batch joins subtitle and labels tagged items", func(t *testing.T) {
		raw := buildFeishuNoticesCard([]notice{
			{text: "前端打包完成", topic: "发版上线"},
			{tone: "blocked", text: "等待确认权限", topic: "数据库迁移"},
			{text: "顺带一条无话题提醒"},
		}, "", ownerID)
		doc := parseCardDoc(t, raw)
		if sub, has := cardHeaderSubtitle(doc); !has || sub != "发版上线 · 数据库迁移" {
			t.Fatalf("mixed-topic subtitle = (%q, %v), want (发版上线 · 数据库迁移, true)", sub, has)
		}
		if strings.Count(raw, "<at id="+ownerID+"></at>") != 1 {
			t.Fatalf("mixed-topic actionable batch must mention owner once:\n%s", raw)
		}
		b0, _ := doc.Body.Elements[0]["content"].(string)
		b2, _ := doc.Body.Elements[2]["content"].(string)
		b4, _ := doc.Body.Elements[4]["content"].(string)
		if !strings.Contains(b0, "<font color='grey'>发版上线</font>") {
			t.Fatalf("item 0 missing topic caption:\n%s", b0)
		}
		if !strings.Contains(b2, "**Collie · 需要你** · <font color='grey'>数据库迁移</font>") {
			t.Fatalf("item 1 missing combined label + topic:\n%s", b2)
		}
		if strings.Contains(b4, "发版上线") || strings.Contains(b4, "数据库迁移") {
			t.Fatalf("untagged item 2 must not be labeled with another topic:\n%s", b4)
		}
	})

	t.Run("SendNotices enriches inherited topics for both single interactive and away batch cards", func(t *testing.T) {
		_, sp, fa, ff, _ := setupFeishuTestHarness(t)
		ctx := context.Background()

		sp.mu.Lock()
		parent := sp.addEntryLocked("user", mainThread, "排查队列积压", "", "")
		parent.Topic = "队列积压排查"
		awayPlain := sp.addEntryReLocked("collie", mainThread, "积压已清零，吞吐恢复。", "", "", &Quote{Entry: parent.ID, Who: "你", Text: "排查队列积压"})
		awayCheck := sp.addEntryReplyLocked("collie", mainThread, "告警阈值已放宽，请复核。", "", "", &Quote{Entry: parent.ID, Who: "你", Text: "排查队列积压"}, nil, true)
		sp.mu.Unlock()

		// Non-interactive single notice with empty notice.topic -> enriched via entryID inheritance.
		if err := fa.SendNotices(ctx, []notice{{entryID: awayPlain.ID, text: awayPlain.Text}}, "http://127.0.0.1:7788"); err != nil {
			t.Fatalf("SendNotices plain: %v", err)
		}
		plainCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
			return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), "积压已清零")
		})
		if sub, has := cardHeaderSubtitle(parseCardDoc(t, extractCardContent(plainCall.Body))); !has || sub != "队列积压排查" {
			t.Fatalf("SendNotices plain inherited subtitle = (%q, %v), want (队列积压排查, true)", sub, has)
		}

		// Single interactive (--check) notice -> routes through SendReply with inherited topic + ack button.
		if err := fa.SendNotices(ctx, []notice{{entryID: awayCheck.ID, text: awayCheck.Text, check: true}}, "http://127.0.0.1:7788"); err != nil {
			t.Fatalf("SendNotices check: %v", err)
		}
		chkCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
			return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), awayCheck.ID)
		})
		chkDoc := parseCardDoc(t, extractCardContent(chkCall.Body))
		if sub, has := cardHeaderSubtitle(chkDoc); !has || sub != "队列积压排查" {
			t.Fatalf("SendNotices interactive inherited subtitle = (%q, %v), want (队列积压排查, true)", sub, has)
		}
	})

	t.Run("legacy larkSend outbox carries ReplyWithTopic topic to header subtitle", func(t *testing.T) {
		sent := fakeLark(t)
		sp := &Super{
			st:   &State{Settings: Settings{NotifyLark: true, NotifyLevel: "normal"}, Threads: map[string]*Thread{}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}},
			subs: map[chan struct{}]bool{},
		}
		sp.seenAt = time.Now().Add(-5 * time.Minute)
		sp.seenURL = "http://hub:7788"
		sp.notifyAt = time.Time{}

		_, _ = sp.ReplyWithTopic(mainThread, "夜间批处理已完成。", "", nil, false, nil, SourceMeta{}, false, "夜间批处理")
		sp.sendNotifications()

		b, err := os.ReadFile(sent)
		if err != nil {
			t.Fatalf("read fake lark sent: %v", err)
		}
		got := string(b)
		if !strings.Contains(got, `"subtitle":{"content":"夜间批处理","tag":"plain_text"}`) {
			t.Fatalf("legacy larkSend card missing topic subtitle:\n%s", got)
		}
	})
}
