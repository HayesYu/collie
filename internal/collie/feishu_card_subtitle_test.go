package collie

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	larkcallback "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

func TestFeishuCardSubtitleSinglePriorityAndHierarchy(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		notice    notice
		wantTitle string
		wantTpl   string
		wantSub   string
		wantHas   bool
	}{
		{
			name: "default card promotes topic to title and shows readable worker label in subtitle",
			notice: notice{
				topic:       "客户端优化",
				workerLabel: "飞书卡片副标题",
				re:          &Quote{Worker: "feat-card-sub", Who: "feat-card-sub", Text: "完成了基础改造"},
				text:        "全部单测已通过。",
			},
			wantTitle: "客户端优化",
			wantTpl:   "default",
			wantSub:   "飞书卡片副标题",
			wantHas:   true,
		},
		{
			name: "actionable card merges topic and status in title and gives subtitle full width for worker label",
			notice: notice{
				topic:       "客户端优化",
				workerLabel: "飞书卡片副标题",
				options:     []string{"立即合入", "先观察"},
				text:        "是否立即合入主分支？",
			},
			wantTitle: "客户端优化 · 需要你",
			wantTpl:   "orange",
			wantSub:   "飞书卡片副标题",
			wantHas:   true,
		},
		{
			name: "error card merges topic and status in title and shows readable English worker label in subtitle",
			notice: notice{
				topic:       "发布巡检",
				tone:        "error",
				workerLabel: "Release Notes",
				text:        "生成变更日志失败。",
			},
			wantTitle: "发布巡检 · 出错了",
			wantTpl:   "red",
			wantSub:   "Release Notes",
			wantHas:   true,
		},
		{
			name: "non-readable slug worker label falls through to quote summary",
			notice: notice{
				topic:       "登录白屏排查",
				workerLabel: "feat-fix-login-01",
				re:          &Quote{Worker: "feat-fix-login-01", Who: "你", Text: "排查 Safari 下刷新令牌偶发 401。顺便看下缓存。"},
				text:        "已修复令牌刷新竞态。",
			},
			wantTitle: "登录白屏排查",
			wantTpl:   "default",
			wantSub:   "排查 Safari 下刷新令牌偶发 401",
			wantHas:   true,
		},
		{
			name: "worker label equal to worker name falls through to quote summary",
			notice: notice{
				topic:       "缓存优化",
				workerLabel: "Release",
				re:          &Quote{Worker: "Release", Who: "Release", Text: "命中率已提升到 94%。"},
				text:        "巡检完成。",
			},
			wantTitle: "缓存优化",
			wantTpl:   "default",
			wantSub:   "命中率已提升到 94%",
			wantHas:   true,
		},
		{
			name: "generic acknowledgement quote falls through to body first sentence",
			notice: notice{
				topic: "版本发版",
				re:    &Quote{Who: "你", Text: "继续"},
				text:  "已完成全量回归测试，共 42 个用例全部通过。下一步准备打标签。",
			},
			wantTitle: "版本发版",
			wantTpl:   "default",
			wantSub:   "已完成全量回归测试，共 42 个用例全部通过",
			wantHas:   true,
		},
		{
			name: "worker chatter quote falls through to body first sentence",
			notice: notice{
				topic: "构建优化",
				tone:  "blocked",
				re:    &Quote{Worker: "wk-build", Who: "wk-build", Text: "等你确认"},
				text:  "是否跳过慢速集成测试直接打包？",
			},
			wantTitle: "构建优化 · 需要你",
			wantTpl:   "orange",
			wantSub:   "是否跳过慢速集成测试直接打包？",
			wantHas:   true,
		},
		{
			name: "picked option quote strips quotes and uses choice when informative",
			notice: notice{
				topic: "灰度发布",
				re:    &Quote{Who: "你选择了", Text: "「切 10% 流量」"},
				text:  "已开始执行灰度放量。",
			},
			wantTitle: "灰度发布",
			wantTpl:   "default",
			wantSub:   "切 10% 流量",
			wantHas:   true,
		},
		{
			name: "body first sentence avoids topic prefix duplication on default card",
			notice: notice{
				topic: "版本发版评审",
				text:  "版本发版评审：核心链路压测已达标。详情见附表。",
			},
			wantTitle: "版本发版评审",
			wantTpl:   "default",
			wantSub:   "核心链路压测已达标",
			wantHas:   true,
		},
		{
			name: "body duplicating short 2-rune topic keeps full compound word intact",
			notice: notice{
				topic: "登录",
				tone:  "blocked",
				text:  "登录态已刷新，请确认是否继续。",
			},
			wantTitle: "登录 · 需要你",
			wantTpl:   "orange",
			wantSub:   "登录态已刷新，请确认是否继续",
			wantHas:   true,
		},
		{
			name: "default card with topic and exact duplicate body omits redundant subtitle",
			notice: notice{
				topic: "版本发版评审",
				text:  "版本发版评审。",
			},
			wantTitle: "版本发版评审",
			wantTpl:   "default",
			wantSub:   "",
			wantHas:   false,
		},
		{
			name: "status card with topic and exact duplicate body keeps topic in title and omits redundant subtitle",
			notice: notice{
				topic: "版本发版评审",
				check: true,
				text:  "版本发版评审",
			},
			wantTitle: "版本发版评审 · 需要你",
			wantTpl:   "orange",
			wantSub:   "",
			wantHas:   false,
		},
		{
			name: "untagged default card falls back to Collie title and shows worker label directly",
			notice: notice{
				workerLabel: "修分页单测",
				text:        "分页边界用例全部修复。",
			},
			wantTitle: "Collie",
			wantTpl:   "default",
			wantSub:   "修分页单测",
			wantHas:   true,
		},
		{
			name: "untagged decision card falls back to 需要你 and shows specific context directly",
			notice: notice{
				options: []string{"继续", "终止"},
				re:      &Quote{Who: "你", Text: "检查连接池配置"},
				text:    "发现连接数偏低，是否调大上限？",
			},
			wantTitle: "需要你",
			wantTpl:   "orange",
			wantSub:   "检查连接池配置",
			wantHas:   true,
		},
		{
			name: "untagged notice with only internal path and ID omits subtitle cleanly",
			notice: notice{
				text: "#t24345 /Users/dev/project/internal/app/main.go",
			},
			wantTitle: "Collie",
			wantTpl:   "default",
			wantSub:   "",
			wantHas:   false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc := parseCardDoc(t, larkCard([]notice{tc.notice}, ""))
			gotTit, gotTpl := cardHeaderTitle(t, doc)
			if gotTit != tc.wantTitle || gotTpl != tc.wantTpl {
				t.Fatalf("header = (%q, %q), want (%q, %q)", gotTit, gotTpl, tc.wantTitle, tc.wantTpl)
			}
			gotSub, gotHas := cardHeaderSubtitle(doc)
			if gotHas != tc.wantHas || gotSub != tc.wantSub {
				t.Fatalf("subtitle = (%q, %v), want (%q, %v)", gotSub, gotHas, tc.wantSub, tc.wantHas)
			}
		})
	}
}

func TestFeishuCardSubtitleBatchSummaries(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		ns        []notice
		wantTitle string
		wantTpl   string
		wantSub   string
	}{
		{
			name: "default same-topic batch puts topic in title and progress count in subtitle",
			ns: []notice{
				{topic: "发布巡检", text: "前端构建完成"},
				{topic: "发布巡检", text: "后端镜像已推送"},
				{topic: "发布巡检", text: "冒烟验证通过"},
			},
			wantTitle: "发布巡检",
			wantTpl:   "default",
			wantSub:   "3 条进展",
		},
		{
			name: "default multi-topic batch joins short topics in title and shows progress count in subtitle",
			ns: []notice{
				{topic: "发版上线", text: "前端构建完成"},
				{topic: "数据库迁移", text: "索引预热完成"},
			},
			wantTitle: "发版上线 · 数据库迁移",
			wantTpl:   "default",
			wantSub:   "2 条进展",
		},
		{
			name: "default three-topic batch summarizes topics concisely in title",
			ns: []notice{
				{topic: "发版上线", text: "步骤一完成"},
				{topic: "数据库迁移", text: "步骤二完成"},
				{topic: "监控告警", text: "步骤三完成"},
			},
			wantTitle: "发版上线 · 数据库迁移 等 3 个话题",
			wantTpl:   "default",
			wantSub:   "3 条进展",
		},
		{
			name: "default single-topic plus untagged batch adds etc marker in title",
			ns: []notice{
				{topic: "发布巡检", text: "步骤一完成"},
				{text: "顺带一条提醒"},
			},
			wantTitle: "发布巡检 等",
			wantTpl:   "default",
			wantSub:   "2 条进展",
		},
		{
			name: "default untagged batch falls back to Collie title and progress count subtitle",
			ns: []notice{
				{text: "任务一完成"},
				{text: "任务二完成"},
			},
			wantTitle: "Collie",
			wantTpl:   "default",
			wantSub:   "2 条进展",
		},
		{
			name: "actionable same-topic batch puts topic and status in title and pending decisions count in subtitle",
			ns: []notice{
				{topic: "灰度发布", options: []string{"切 10%", "暂缓"}, text: "是否切 10%？"},
				{topic: "灰度发布", check: true, text: "请核对回滚预案"},
			},
			wantTitle: "灰度发布 · 需要你",
			wantTpl:   "orange",
			wantSub:   "待你拍板（2 项）",
		},
		{
			name: "actionable untagged batch falls back to 需要你 and shows pending decisions count directly",
			ns: []notice{
				{options: []string{"A", "B"}, text: "选哪个？"},
				{tone: "blocked", text: "等待授权"},
			},
			wantTitle: "需要你",
			wantTpl:   "orange",
			wantSub:   "待你拍板（2 项）",
		},
		{
			name: "actionable three-topic batch keeps compact multi-topic summary in title and decision count in subtitle",
			ns: []notice{
				{topic: "登录白屏排查", check: true, text: "请确认现象"},
				{topic: "灰度发布", options: []string{"切流", "回滚"}, text: "是否切流？"},
				{topic: "数据库迁移", text: "预检完成"},
			},
			wantTitle: "登录白屏排查等 3 个话题 · 需要你",
			wantTpl:   "orange",
			wantSub:   "待你拍板（2 项）",
		},
		{
			name: "error multi-topic batch puts topics and status in title and error count in subtitle",
			ns: []notice{
				{topic: "支付回调", tone: "error", text: "超时报错"},
				{topic: "库存同步", tone: "error", text: "校验失败"},
			},
			wantTitle: "支付回调、库存同步 · 出错了",
			wantTpl:   "red",
			wantSub:   "出错（2 项）",
		},
		{
			name: "error untagged batch falls back to 出错了 and shows error count directly",
			ns: []notice{
				{tone: "error", text: "构建失败"},
				{text: "日志已归档"},
			},
			wantTitle: "出错了",
			wantTpl:   "red",
			wantSub:   "出错（1 项）",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc := parseCardDoc(t, larkCard(tc.ns, ""))
			gotTit, gotTpl := cardHeaderTitle(t, doc)
			if gotTit != tc.wantTitle || gotTpl != tc.wantTpl {
				t.Fatalf("header = (%q, %q), want (%q, %q)", gotTit, gotTpl, tc.wantTitle, tc.wantTpl)
			}
			gotSub, has := cardHeaderSubtitle(doc)
			if !has || gotSub != tc.wantSub {
				t.Fatalf("subtitle = (%q, %v), want (%q, true)", gotSub, has, tc.wantSub)
			}
			if utf8.RuneCountInString(gotTit) > feishuCardTopicMaxRunes {
				t.Fatalf("title exceeds max runes (%d > %d): %q", utf8.RuneCountInString(gotTit), feishuCardTopicMaxRunes, gotTit)
			}
			if utf8.RuneCountInString(gotSub) > feishuCardSubtitleMaxRunes {
				t.Fatalf("subtitle exceeds max runes (%d > %d): %q", utf8.RuneCountInString(gotSub), feishuCardSubtitleMaxRunes, gotSub)
			}
		})
	}
}

func TestFeishuCardSubtitleMarkdownSanitizeNoiseAndClip(t *testing.T) {
	t.Parallel()

	t.Run("strips Markdown, mentions, code blocks, IPv6, internal paths and IDs while preserving readable content", func(t *testing.T) {
		cases := []struct {
			name    string
			notice  notice
			wantSub string
			forbid  []string
		}{
			{
				name: "markdown formatting, link label, fenced code block and mention",
				notice: notice{
					topic: "发布说明",
					text: "<at id=ou_user_12345></at>\n---\n```go\nfunc ignored() {}\n```\n" +
						"### **重点**：同步 [手册](https://example.com/docs/v2) 修 `sub_max` _截断_ ~~旧版~~。后续观察指标。",
				},
				wantSub: "重点：同步 手册 修 sub_max 截断 旧版",
				forbid:  []string{"**", "```", "https://", "<at", "~~", "`", "func ignored", "###"},
			},
			{
				name: "strips unix path, relative file path, trigger IDs, open_id, commit SHA and IPv6",
				notice: notice{
					topic: "稳定性治理",
					tone:  "error",
					text: "详见 /Users/dev/workspace/app/internal/server/handler.go:128\n" +
						"[#t24345/#t24363] 已定位节点（http://[2001:db8:1234::1]:8443）超时（详见 internal/collie/lark.go:180，commit c14b9b5，ou_abc123456）。",
				},
				wantSub: "已定位节点超时",
				forbid:  []string{"#t24345", "#t24363", "/Users/", "lark.go", "c14b9b5", "ou_abc123456", "2001:db8"},
			},
			{
				name: "preserves dates, ratios, versions and e2e wording",
				notice: notice{
					text: "A/B 10/12 组 2026/12/03 过 v0.3.24 e2e。",
				},
				wantSub: "A/B 10/12 组 2026/12/03 过 v0.3.24 e2e",
			},
			{
				name: "strips control characters and collapses multi-line quotes to single line",
				notice: notice{
					topic: "告警收敛",
					re:    &Quote{Who: "你", Text: "排查\t队列\x00延迟\r\n第二行不进入副标题"},
					text:  "处理完毕。",
				},
				wantSub: "排查 队列延迟",
				forbid:  []string{"\n", "\r", "\t", "\x00", "第二行"},
			},
		}

		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				doc := parseCardDoc(t, larkCard([]notice{tc.notice}, ""))
				gotSub, has := cardHeaderSubtitle(doc)
				if !has {
					t.Fatalf("expected subtitle, got none")
				}
				if gotSub != tc.wantSub {
					t.Fatalf("subtitle = %q, want %q", gotSub, tc.wantSub)
				}
				for _, bad := range tc.forbid {
					if strings.Contains(gotSub, bad) {
						t.Fatalf("subtitle %q leaked forbidden token %q", gotSub, bad)
					}
				}
				if strings.ContainsAny(gotSub, "\r\n\t\x00") {
					t.Fatalf("subtitle must be single-line clean: %q", gotSub)
				}
			})
		}
	})

	t.Run("long single and batch titles and subtitles stay bounded within rune limit with ellipsis", func(t *testing.T) {
		longBody := strings.Repeat("排查线上回调连接池耗尽问题", 5)
		docSingle := parseCardDoc(t, larkCard([]notice{{topic: "稳定性专项", tone: "blocked", text: longBody}}, ""))
		if titSingle, tpl := cardHeaderTitle(t, docSingle); titSingle != "稳定性专项 · 需要你" || tpl != "orange" {
			t.Fatalf("long single header = (%q, %q), want (稳定性专项 · 需要你, orange)", titSingle, tpl)
		}
		subSingle, has := cardHeaderSubtitle(docSingle)
		if !has {
			t.Fatal("expected single subtitle")
		}
		if !utf8.ValidString(subSingle) || utf8.RuneCountInString(subSingle) > feishuCardSubtitleMaxRunes || !strings.HasSuffix(subSingle, "…") {
			t.Fatalf("long single subtitle invalid: runes=%d got=%q", utf8.RuneCountInString(subSingle), subSingle)
		}
		if strings.HasPrefix(subSingle, "稳定性专项 · ") {
			t.Fatalf("long single subtitle must not repeat topic prefix: %q", subSingle)
		}

		// Extremely long topic + normal context clips the topic in title while preserving " · 需要你" and full context in subtitle.
		longTopic := strings.Repeat("超长话题治理专项名称", 4)
		docLongTopic := parseCardDoc(t, larkCard([]notice{{topic: longTopic, tone: "blocked", text: "是否立即回滚灰度版本？"}}, ""))
		titLongTopic, tplLongTopic := cardHeaderTitle(t, docLongTopic)
		if tplLongTopic != "orange" || !utf8.ValidString(titLongTopic) || utf8.RuneCountInString(titLongTopic) > feishuCardTopicMaxRunes || !strings.HasSuffix(titLongTopic, " · 需要你") {
			t.Fatalf("long topic title invalid: runes=%d got=(%q, %q)", utf8.RuneCountInString(titLongTopic), titLongTopic, tplLongTopic)
		}
		subLongTopic, has := cardHeaderSubtitle(docLongTopic)
		if !has || subLongTopic != "是否立即回滚灰度版本？" {
			t.Fatalf("long topic subtitle = (%q, %v), want (是否立即回滚灰度版本？, true)", subLongTopic, has)
		}

		// Long topic batch clips topic in title while preserving trailing status suffix and clean decision count in subtitle.
		docLongBatch := parseCardDoc(t, larkCard([]notice{
			{topic: longTopic, options: []string{"A", "B"}, text: "第一项"},
			{topic: longTopic, check: true, text: "第二项"},
		}, ""))
		titLongBatch, tplLongBatch := cardHeaderTitle(t, docLongBatch)
		if tplLongBatch != "orange" || !utf8.ValidString(titLongBatch) || utf8.RuneCountInString(titLongBatch) > feishuCardTopicMaxRunes || !strings.HasSuffix(titLongBatch, " · 需要你") {
			t.Fatalf("long batch title invalid: runes=%d got=(%q, %q)", utf8.RuneCountInString(titLongBatch), titLongBatch, tplLongBatch)
		}
		subLongBatch, has := cardHeaderSubtitle(docLongBatch)
		if !has || subLongBatch != "待你拍板（2 项）" {
			t.Fatalf("long batch subtitle = (%q, %v), want (待你拍板（2 项）, true)", subLongBatch, has)
		}
	})
}

func TestFeishuCardSubtitleWorkerLabelIntegration(t *testing.T) {
	t.Parallel()
	_, sp, fa, ff, sink := setupFeishuTestHarness(t)
	ctx := context.Background()

	ownerID := "ou_allowed_owner"
	fa.mu.Lock()
	fa.lastInbound = feishuRoute{chatID: "oc_p2p_sub", chatType: "p2p", openID: ownerID, at: time.Now()}
	fa.lastP2P = fa.lastInbound
	fa.mu.Unlock()

	sp.mu.Lock()
	sp.st.Workers["wk-sub-zh"] = &Worker{
		Name:   "wk-sub-zh",
		Label:  "飞书卡片副标题",
		Thread: mainThread,
		Kind:   "claude",
		Status: "done",
		Topic:  "通知体验优化",
	}
	sp.mu.Unlock()

	// 1) Normal worker report reply: default card puts topic in title and readable worker label in subtitle.
	if err := sp.Report("wk-sub-zh", "完成了卡片头部升级并补齐单测。"); err != nil {
		t.Fatalf("Report: %v", err)
	}
	sp.mu.Lock()
	trigID := sp.st.Triggers[len(sp.st.Triggers)-1].ID
	sp.mu.Unlock()

	rep, _ := sp.ReplyWithTopic(mainThread, "已完成改造，请验收。", "#"+trigID, nil, false, nil, SourceMeta{}, false, "")
	if rep.Topic != "" {
		t.Fatalf("must not mutate stored Entry.Topic, got %q", rep.Topic)
	}
	repCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
		return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), "已完成改造，请验收。")
	})
	repDoc := parseCardDoc(t, extractCardContent(repCall.Body))
	if tit, tpl := cardHeaderTitle(t, repDoc); tit != "通知体验优化" || tpl != "default" {
		t.Fatalf("worker normal reply header = (%q, %q), want (通知体验优化, default)", tit, tpl)
	}
	if sub, has := cardHeaderSubtitle(repDoc); !has || sub != "飞书卡片副标题" {
		t.Fatalf("worker normal reply subtitle = (%q, %v), want (飞书卡片副标题, true)", sub, has)
	}

	// 2) Interactive decision reply referencing the same worker keeps "话题 · 需要你/已处理" in title and worker label in subtitle across push, callback, and PATCH.
	optEntry, _ := sp.ReplyWithTopic(mainThread, "是否顺手合入主分支？", "#"+trigID, []string{"合入", "暂缓"}, false, nil, SourceMeta{}, false, "")
	optCall := ff.waitForCall(t, func(c fakeFeishuCall) bool {
		return c.Method == http.MethodPost && c.Path == "/open-apis/im/v1/messages" && strings.Contains(extractCardContent(c.Body), optEntry.ID)
	})
	optDoc := parseCardDoc(t, extractCardContent(optCall.Body))
	if tit, tpl := cardHeaderTitle(t, optDoc); tit != "通知体验优化 · 需要你" || tpl != "orange" {
		t.Fatalf("worker decision header = (%q, %q), want (通知体验优化 · 需要你, orange)", tit, tpl)
	}
	if sub, has := cardHeaderSubtitle(optDoc); !has || sub != "飞书卡片副标题" {
		t.Fatalf("worker decision subtitle = (%q, %v), want (飞书卡片副标题, true)", sub, has)
	}

	pickResp, err := fa.handleCardAction(ctx, &larkcallback.CardActionTriggerEvent{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: "evt_wk_sub_pick"}},
		Event: &larkcallback.CardActionTriggerRequest{
			Operator: &larkcallback.Operator{OpenID: ownerID},
			Context:  &larkcallback.Context{OpenChatID: "oc_p2p_sub", OpenMessageID: "om_wk_sub_1"},
			Action:   &larkcallback.CallBackAction{Value: map[string]any{"action": "pick_opt", "entry_id": optEntry.ID, "opt_idx": "0"}},
		},
	}, sink)
	if err != nil || pickResp == nil || pickResp.Card == nil {
		t.Fatalf("handleCardAction pick_opt: resp=%+v err=%v", pickResp, err)
	}
	pickRaw, err := marshalCardJSON(pickResp.Card.Data.(map[string]any))
	if err != nil {
		t.Fatalf("marshal pick card: %v", err)
	}
	pickDoc := parseCardDoc(t, pickRaw)
	if tit, tpl := cardHeaderTitle(t, pickDoc); tit != "通知体验优化 · 已处理" || tpl != "grey" {
		t.Fatalf("picked worker decision header = (%q, %q), want (通知体验优化 · 已处理, grey)", tit, tpl)
	}
	if sub, has := cardHeaderSubtitle(pickDoc); !has || sub != "飞书卡片副标题" {
		t.Fatalf("picked worker decision subtitle = (%q, %v), want (飞书卡片副标题, true)", sub, has)
	}

	// 3) Direct worker blocked event queued into notifyBuf carries workerLabel into away larkCard.
	sp.mu.Lock()
	sp.notifyBuf = nil
	blk := sp.addEntryLocked("event", mainThread, "wk-sub-zh 等你确认", "wk-sub-zh", "blocked")
	bufSnap := append([]notice(nil), sp.notifyBuf...)
	sp.mu.Unlock()
	if len(bufSnap) != 1 || bufSnap[0].entryID != blk.ID || bufSnap[0].workerLabel != "飞书卡片副标题" {
		t.Fatalf("notifyBuf worker event = %+v, want workerLabel=飞书卡片副标题", bufSnap)
	}
	blkDoc := parseCardDoc(t, larkCard(bufSnap, ""))
	if tit, tpl := cardHeaderTitle(t, blkDoc); tit != "通知体验优化 · 需要你" || tpl != "orange" {
		t.Fatalf("worker blocked card header = (%q, %q), want (通知体验优化 · 需要你, orange)", tit, tpl)
	}
	if sub, has := cardHeaderSubtitle(blkDoc); !has || sub != "飞书卡片副标题" {
		t.Fatalf("worker blocked card subtitle = (%q, %v), want (飞书卡片副标题, true)", sub, has)
	}
}
