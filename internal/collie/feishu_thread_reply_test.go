package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func makeFeishuGroupReplyMsg(eventID, msgID, chatID, parentID, rootID, threadID, openID, msgType, content string, withMention bool) *larkim.P2MessageReceiveV1 {
	if msgType == "" {
		msgType = "text"
	}
	msg := &larkim.EventMessage{
		MessageId:   strPtr(msgID),
		ChatId:      strPtr(chatID),
		ChatType:    strPtr("group"),
		MessageType: strPtr(msgType),
		Content:     strPtr(content),
	}
	if parentID != "" {
		msg.ParentId = strPtr(parentID)
	}
	if rootID != "" {
		msg.RootId = strPtr(rootID)
	}
	if threadID != "" {
		msg.ThreadId = strPtr(threadID)
	}
	if withMention {
		msg.Mentions = []*larkim.MentionEvent{{
			Key:           strPtr("@_user_1"),
			Id:            &larkim.UserId{OpenId: strPtr("ou_bot_collie")},
			MentionedType: strPtr("bot"),
			Name:          strPtr("Collie Test Bot"),
		}}
	}
	return &larkim.P2MessageReceiveV1{
		EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: eventID}},
		Event: &larkim.P2MessageReceiveV1Data{
			Sender: &larkim.EventSender{
				SenderType: strPtr("user"),
				SenderId:   &larkim.UserId{OpenId: strPtr(openID)},
			},
			Message: msg,
		},
	}
}

func makeFeishuGroupTextMsg(eventID, msgID, chatID, parentID, rootID, threadID, openID, text string, withMention bool) *larkim.P2MessageReceiveV1 {
	body, _ := json.Marshal(map[string]string{"text": text})
	return makeFeishuGroupReplyMsg(eventID, msgID, chatID, parentID, rootID, threadID, openID, "text", string(body), withMention)
}

func TestFeishuGroupMentionOnlyThreadFollowUpPositiveAndGuards(t *testing.T) {
	t.Parallel()
	_, sp, fa, ff, sink := setupFeishuTestHarness(t)
	sp.integrations.humanBurst = 50
	ctx := context.Background()

	// Configure two allowlisted owners so multi-owner thread follow-up is also exercised.
	cfg := FeishuConfig{
		Region:           "cn",
		AppID:            "cli_test_app",
		AllowOpenIDs:     []string{"ou_allowed_owner", "ou_allowed_coowner"},
		GroupMentionOnly: true,
		InstantChatSync:  true,
	}
	cfgJSON, _ := json.Marshal(cfg)
	rec := IntegrationRecord{Kind: feishuKind, Enabled: true, Config: cfgJSON}
	_ = saveIntegration(sp.db, rec)
	sp.integrations.mu.Lock()
	sp.integrations.records[feishuKind] = rec
	sp.integrations.mu.Unlock()
	fa.mu.Lock()
	fa.activeCfg = cfg
	fa.mu.Unlock()

	entryCount := func() int {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		return len(sp.st.Entries)
	}
	lastEntry := func() Entry {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		return *sp.st.Entries[len(sp.st.Entries)-1]
	}

	// 1) Baseline: standalone normal group message without @Collie is dropped.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_base_drop", "om_base_1", "oc_grp_work", "", "", "", "ou_allowed_owner", "随便聊聊今天天气", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 0 {
		t.Fatalf("unparticipated standalone group message should be dropped, entries=%d", entryCount())
	}

	// 2) Owner @Collie in Topic A (thread_id + root_id).
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_topic_a_at", "om_ta_1", "oc_grp_work", "", "om_ta_root", "omt_topic_a", "ou_allowed_owner", "@_user_1 帮我排查下构建失败", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 1 || lastEntry().Text != "帮我排查下构建失败" {
		t.Fatalf("expected initial @Collie message to be accepted, got count=%d", entryCount())
	}
	topicAEntryID := lastEntry().ID

	// 3) Owner follows up in Topic A WITHOUT @Collie (even before Collie replies) -> accepted,
	//    and Collie's reply to that follow-up routes straight back into Topic A with reply_in_thread=true.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_topic_a_follow1", "om_ta_2", "oc_grp_work", "", "om_ta_root", "omt_topic_a", "ou_allowed_owner", "顺便把单测日志也看一眼", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 2 || lastEntry().Text != "顺便把单测日志也看一眼" {
		t.Fatalf("expected thread follow-up without @Collie to be accepted, got count=%d", entryCount())
	}
	followUpEntryID := lastEntry().ID
	followUpTarget := fa.resolveDeliveryTarget(&Entry{ID: "e_synth_reply", Re: &Quote{Entry: followUpEntryID}}, cfg)
	if followUpTarget.recvType != "chat_id" || followUpTarget.recvID != "oc_grp_work" || followUpTarget.replyMsgID != "om_ta_2" || !followUpTarget.replyInThread {
		t.Fatalf("reply to no-mention thread follow-up must route back in-thread: got %+v", followUpTarget)
	}

	// 4) Second allowlisted member follows up in Topic A with an image (cannot carry @mention) -> accepted.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupReplyMsg(
		"evt_topic_a_img", "om_ta_3", "oc_grp_work", "", "om_ta_root", "omt_topic_a", "ou_allowed_coowner", "image", `{"image_key":"img_err_shot"}`, false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 3 || !strings.Contains(lastEntry().Text, "附件：") {
		t.Fatalf("expected image follow-up in participated thread to be accepted, got count=%d text=%q", entryCount(), lastEntry().Text)
	}

	// 5) Collie replies into Topic A; verify reply lands in thread and its message_id is tracked as bot_msg.
	replyA, _ := sp.Reply(mainThread, "定位到是缓存竞态导致的失败。", topicAEntryID, nil, false)
	ff.waitForCall(t, func(c fakeFeishuCall) bool {
		return c.Method == http.MethodPost &&
			c.Path == "/open-apis/im/v1/messages/om_ta_1/reply" &&
			strings.Contains(extractCardContent(c.Body), "定位到是缓存竞态导致的失败。")
	})
	var botReplyMsgID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if m, _ := getIntegrationMessage(sp.db, replyA.ID, feishuKind); m != nil && m.ExternalID != "" {
			botReplyMsgID = m.ExternalID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if botReplyMsgID == "" {
		t.Fatal("timed out waiting for outbound bot reply message_id to persist")
	}

	// 6) Direct quote of Collie's card WITHOUT @Collie (even with empty thread_id/root_id) -> accepted & card text recovered.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_quote_bot", "om_quote_bot_1", "oc_grp_work", botReplyMsgID, "", "", "ou_allowed_owner", "那直接给个修复补丁吧", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 5 { // 3 user entries + 1 collie reply + 1 new user entry
		t.Fatalf("expected direct quote of bot message to be accepted, count=%d", entryCount())
	}
	quotedEntry := lastEntry()
	if !strings.Contains(quotedEntry.Text, "定位到是缓存竞态导致的失败。") || !strings.Contains(quotedEntry.Text, "那直接给个修复补丁吧") {
		t.Fatalf("quoted bot card entry missing expected content: %q", quotedEntry.Text)
	}

	// 7) Normal (non-topic) group reply chain: owner @Collie on top-level message (root_id="" thread_id=""),
	//    then replies in the chain with root_id=om_plain_root without @Collie -> accepted.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_plain_at", "om_plain_root", "oc_grp_work", "", "", "", "ou_allowed_owner", "@_user_1 帮我总结下发布清单", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 6 {
		t.Fatalf("expected plain group @Collie to be accepted, count=%d", entryCount())
	}
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_plain_hop1", "om_plain_hop1", "oc_grp_work", "om_plain_root", "om_plain_root", "", "ou_allowed_owner", "补一条：回滚脚本也要核对", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 7 || lastEntry().Text != "补一条：回滚脚本也要核对" {
		t.Fatalf("expected follow-up on participated root_id to be accepted, count=%d text=%q", entryCount(), lastEntry().Text)
	}
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_plain_hop2", "om_plain_hop2", "oc_grp_work", "om_plain_hop1", "om_plain_root", "", "ou_allowed_owner", "再加一条灰度监控", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 8 || lastEntry().Text != "再加一条灰度监控" {
		t.Fatalf("expected multi-hop follow-up on participated root_id to be accepted, count=%d", entryCount())
	}

	// 8) Mid-chain @Collie: owner @Collie inside an existing reply chain (root_id=om_mid_root),
	//    then follows up in that same root_id chain without @Collie -> accepted.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_mid_at", "om_mid_2", "oc_grp_work", "om_mid_root", "om_mid_root", "", "ou_allowed_owner", "@_user_1 看看这条讨论的结论", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 9 {
		t.Fatalf("expected mid-chain @Collie to be accepted, count=%d", entryCount())
	}
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_mid_follow", "om_mid_3", "oc_grp_work", "om_mid_2", "om_mid_root", "", "ou_allowed_owner", "顺便列出行动项", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 10 {
		t.Fatalf("expected mid-chain follow-up on root_id to be accepted, count=%d", entryCount())
	}

	// 9) Negative guards: all of the following MUST be silently dropped (count stays 10).
	negCases := []struct {
		name string
		ev   *larkim.P2MessageReceiveV1
	}{
		{
			name: "standalone message in same group without mention",
			ev:   makeFeishuGroupTextMsg("evt_neg_1", "om_neg_1", "oc_grp_work", "", "", "", "ou_allowed_owner", "群里新开的一句闲聊", false),
		},
		{
			name: "unfamiliar thread in same group without mention",
			ev:   makeFeishuGroupTextMsg("evt_neg_2", "om_neg_2", "oc_grp_work", "om_other_root", "om_other_root", "omt_topic_stranger", "ou_allowed_owner", "陌生话题里的讨论", false),
		},
		{
			name: "quoting unrelated colleague message without mention",
			ev:   makeFeishuGroupTextMsg("evt_neg_3", "om_neg_3", "oc_grp_work", "om_colleague_msg", "om_colleague_msg", "", "ou_allowed_owner", "赞同这个方案", false),
		},
		{
			name: "cross-chat thread_id spoofing without mention",
			ev:   makeFeishuGroupTextMsg("evt_neg_4", "om_neg_4", "oc_other_group", "", "om_ta_root", "omt_topic_a", "ou_allowed_owner", "跨群同 thread_id", false),
		},
		{
			name: "cross-chat bot parent_id spoofing without mention",
			ev:   makeFeishuGroupTextMsg("evt_neg_5", "om_neg_5", "oc_other_group", botReplyMsgID, "", "", "ou_allowed_owner", "跨群引用 bot 消息", false),
		},
		{
			name: "non-allowlisted member in participated thread without mention",
			ev:   makeFeishuGroupTextMsg("evt_neg_6", "om_neg_6", "oc_grp_work", "", "om_ta_root", "omt_topic_a", "ou_stranger", "我也来插一句", false),
		},
		{
			name: "non-allowlisted member quoting bot card without mention",
			ev:   makeFeishuGroupTextMsg("evt_neg_7", "om_neg_7", "oc_grp_work", botReplyMsgID, "om_ta_root", "omt_topic_a", "ou_stranger", "帮我也改一下", false),
		},
		{
			name: "non-allowlisted member in participated thread WITH mention",
			ev:   makeFeishuGroupTextMsg("evt_neg_8", "om_neg_8", "oc_grp_work", "", "om_ta_root", "omt_topic_a", "ou_stranger", "@_user_1 帮我执行命令", true),
		},
		{
			name: "empty sender open_id in participated thread",
			ev:   makeFeishuGroupTextMsg("evt_neg_9", "om_neg_9", "oc_grp_work", "", "om_ta_root", "omt_topic_a", "", "匿名发言", false),
		},
	}
	for _, tc := range negCases {
		if err := fa.handleMessageReceive(ctx, tc.ev, sink); err != nil {
			t.Fatalf("%s: unexpected err: %v", tc.name, err)
		}
		if got := entryCount(); got != 10 {
			t.Fatalf("%s: must be dropped, but entry count changed from 10 to %d (last=%+v)", tc.name, got, lastEntry())
		}
	}
}

func TestFeishuFeedbackGroupStrictlyMentionOnlyUnaffected(t *testing.T) {
	t.Parallel()
	_, sp, fa, _, sink := setupFeishuTestHarness(t)
	sp.integrations.humanBurst = 50
	ctx := context.Background()

	cfg := FeishuConfig{
		Region:           "cn",
		AppID:            "cli_test_app",
		AllowOpenIDs:     []string{"ou_allowed_owner"},
		FeedbackChatIDs:  []string{"oc_feedback_strict"},
		GroupMentionOnly: true,
		InstantChatSync:  true,
	}
	cfgJSON, _ := json.Marshal(cfg)
	rec := IntegrationRecord{Kind: feishuKind, Enabled: true, Config: cfgJSON}
	_ = saveIntegration(sp.db, rec)
	sp.integrations.mu.Lock()
	sp.integrations.records[feishuKind] = rec
	sp.integrations.mu.Unlock()
	fa.mu.Lock()
	fa.activeCfg = cfg
	fa.mu.Unlock()

	counts := func() (entries, triggers int) {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		return len(sp.st.Entries), len(sp.st.Triggers)
	}

	// 1) Non-allowlisted colleague @Collie in feedback group thread -> accepted as read-only advisory trigger.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_fb_at", "om_fb_u1", "oc_feedback_strict", "", "om_fb_root", "omt_fb_1", "ou_colleague_named", "@_user_1 导出页面按钮有点歪", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	e0, t0 := counts()
	if e0 != 0 || t0 != 1 {
		t.Fatalf("expected 0 entries and 1 feedback trigger, got entries=%d triggers=%d", e0, t0)
	}

	// 2) Confirmed feedback reply posted into feedback group via ReplyFeedbackGroup.
	receipt, err := fa.ReplyFeedbackGroup(ctx, "oc_feedback_strict", "om_fb_u1", "收到，已排期处理")
	if err != nil || receipt.ExternalID == "" {
		t.Fatalf("ReplyFeedbackGroup failed: receipt=%+v err=%v", receipt, err)
	}

	// 3) Allowlisted owner explicitly @Collie in a feedback group thread (persists in feishu_origins).
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_fb_owner_at", "om_fb_owner_1", "oc_feedback_strict", "", "om_fb_owner_root", "omt_fb_owner", "ou_allowed_owner", "@_user_1 查下版本号", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	e1, t1 := counts()
	if e1 != 1 || t1 != 2 {
		t.Fatalf("expected owner @Collie in feedback group to succeed, got entries=%d triggers=%d", e1, t1)
	}

	// 4) Safety redline: in feedback_chat_ids, NONE of the following without @Collie may pass —
	//    neither non-allowlisted members nor allowlisted owners, even inside the same thread
	//    or directly quoting Collie's ReplyFeedbackGroup message.
	blocked := []struct {
		name string
		ev   *larkim.P2MessageReceiveV1
	}{
		{
			name: "colleague follow-up in feedback thread without mention",
			ev:   makeFeishuGroupTextMsg("evt_fb_blk_1", "om_fb_blk_1", "oc_feedback_strict", "om_fb_u1", "om_fb_root", "omt_fb_1", "ou_colleague_named", "顺便补充个截图说明", false),
		},
		{
			name: "colleague quoting bot feedback reply without mention",
			ev:   makeFeishuGroupTextMsg("evt_fb_blk_2", "om_fb_blk_2", "oc_feedback_strict", receipt.ExternalID, "om_fb_root", "omt_fb_1", "ou_colleague_named", "谢谢大概啥时候好", false),
		},
		{
			name: "owner follow-up in feedback thread without mention",
			ev:   makeFeishuGroupTextMsg("evt_fb_blk_3", "om_fb_blk_3", "oc_feedback_strict", "om_fb_owner_1", "om_fb_owner_root", "omt_fb_owner", "ou_allowed_owner", "这条我跟群友同步下", false),
		},
		{
			name: "owner quoting bot feedback reply without mention",
			ev:   makeFeishuGroupTextMsg("evt_fb_blk_4", "om_fb_blk_4", "oc_feedback_strict", receipt.ExternalID, "", "", "ou_allowed_owner", "收到辛苦", false),
		},
	}
	for _, tc := range blocked {
		if err := fa.handleMessageReceive(ctx, tc.ev, sink); err != nil {
			t.Fatalf("%s: unexpected err: %v", tc.name, err)
		}
		eNow, tNow := counts()
		if eNow != e1 || tNow != t1 {
			t.Fatalf("%s: feedback group must strictly require @Collie; got entries=%d(want %d) triggers=%d(want %d)", tc.name, eNow, e1, tNow, t1)
		}
	}

	// 5) Dynamic config change: a normal group that already had a participated thread
	//    becomes strictly mention-only the moment it is added to feedback_chat_ids.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_norm_then_fb_1", "om_ntf_1", "oc_becomes_fb", "", "om_ntf_root", "omt_ntf", "ou_allowed_owner", "@_user_1 先在普通群聊两句", true,
	), sink); err != nil {
		t.Fatal(err)
	}
	e2, t2 := counts()
	if e2 != e1+1 {
		t.Fatalf("expected normal group @Collie to succeed, entries=%d", e2)
	}
	fa.mu.Lock()
	fa.activeCfg.FeedbackChatIDs = append(fa.activeCfg.FeedbackChatIDs, "oc_becomes_fb")
	fa.mu.Unlock()
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_norm_then_fb_2", "om_ntf_2", "oc_becomes_fb", "om_ntf_1", "om_ntf_root", "omt_ntf", "ou_allowed_owner", "切换成反馈群后不 @ 不应触发", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	e3, t3 := counts()
	if e3 != e2 || t3 != t2 {
		t.Fatalf("chat newly added to feedback_chat_ids must immediately reject non-mention follow-up: entries=%d/%d triggers=%d/%d", e3, e2, t3, t2)
	}
}

func TestFeishuGroupThreadFollowUpRestartRecoveryLRUFallbackAndAppIsolation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ctx := context.Background()

	// Custom fake Feishu server where replying to om_plain_creates_thread returns
	// a brand-new server-assigned thread_id ("omt_server_created") in resp.Data,
	// simulating Feishu creating a thread on bot reply.
	var seqMu sync.Mutex
	replySeq := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","tenant_access_token":"t-fake-token","expire":7200}`))
		case r.URL.Path == "/open-apis/bot/v3/info":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","bot":{"app_name":"Collie Test Bot","open_id":"ou_bot_collie"}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reply"):
			seqMu.Lock()
			replySeq++
			msgID := fmt.Sprintf("om_bot_srv_%d", replySeq)
			seqMu.Unlock()
			data := map[string]any{"message_id": msgID, "chat_id": "oc_restart_grp"}
			if strings.Contains(r.URL.Path, "/om_plain_creates_thread/") {
				data["root_id"] = "om_plain_creates_thread"
				data["thread_id"] = "omt_server_created"
			} else if strings.Contains(r.URL.Path, "/om_r_t1/") {
				data["root_id"] = "om_r_root_1"
				data["thread_id"] = "omt_r_1"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok", "data": data})
		case r.Method == http.MethodPost && r.URL.Path == "/open-apis/im/v1/messages":
			seqMu.Lock()
			replySeq++
			msgID := fmt.Sprintf("om_bot_create_%d", replySeq)
			seqMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "ok", "data": map[string]any{"message_id": msgID}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reactions"):
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":{"reaction_id":"r_1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/open-apis/im/v1/messages":
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":{"items":[],"has_more":false}}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/open-apis/im/v1/messages/"):
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"code":230011,"msg":"message not found"}`))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"code":404,"msg":"not found"}`))
		}
	}))
	t.Cleanup(srv.Close)

	newBoot := func(appID string) (*Super, *FeishuAdapter, EventSink) {
		s := &Server{token: "tok-thread-restart", home: dir}
		sp, err := newSuper(s, dir)
		if err != nil {
			t.Fatalf("newSuper: %v", err)
		}
		sp.integrations.humanBurst = 50
		s.sup = sp
		sp.Seen("http://127.0.0.1:7788")

		fa := sp.feishu
		fa.baseURLOverride = srv.URL
		fa.httpClient = srv.Client()

		cfg := FeishuConfig{
			Region:           "cn",
			AppID:            appID,
			AllowOpenIDs:     []string{"ou_allowed_owner"},
			FeedbackChatIDs:  []string{"oc_restart_fb"},
			GroupMentionOnly: true,
			InstantChatSync:  true,
		}
		cfgJSON, _ := json.Marshal(cfg)
		_ = sp.secrets.Update(feishuKind, map[string]string{
			"app_id":     appID,
			"app_secret": "sec_valid_feishu_test",
		})
		rec := IntegrationRecord{Kind: feishuKind, Enabled: true, Config: cfgJSON}
		_ = saveIntegration(sp.db, rec)
		sp.integrations.mu.Lock()
		sp.integrations.records[feishuKind] = rec
		sp.integrations.mu.Unlock()

		client := fa.newSDKClient(appID, "sec_valid_feishu_test", "cn")
		sink := &managerSink{mgr: sp.integrations, kind: feishuKind}
		fa.mu.Lock()
		fa.activeCfg = cfg
		fa.activeSecret = "sec_valid_feishu_test"
		fa.activeClient = client
		fa.activeSink = sink
		fa.botOpenID = "ou_bot_collie"
		fa.botName = "Collie Test Bot"
		fa.mu.Unlock()
		return sp, fa, sink
	}

	// ---------------- Boot 1 ----------------
	sp1, fa1, sink1 := newBoot("cli_app_v1")

	// A) Topic wakeup + bot reply card in oc_restart_grp.
	if err := fa1.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_b1_t1", "om_r_t1", "oc_restart_grp", "", "om_r_root_1", "omt_r_1", "ou_allowed_owner", "@_user_1 重启前话题一", true,
	), sink1); err != nil {
		t.Fatal(err)
	}
	sp1.mu.Lock()
	eT1 := sp1.st.Entries[len(sp1.st.Entries)-1]
	sp1.mu.Unlock()
	replyT1, _ := sp1.Reply(mainThread, "话题一的卡片回复。", eT1.ID, nil, false)
	var botMsgT1 string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if m, _ := getIntegrationMessage(sp1.db, replyT1.ID, feishuKind); m != nil && m.ExternalID != "" {
			botMsgT1 = m.ExternalID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if botMsgT1 == "" {
		t.Fatal("timed out waiting for botMsgT1")
	}

	// B) Plain group message whose bot reply receives a new server-assigned thread_id ("omt_server_created").
	if err := fa1.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_b1_plain", "om_plain_creates_thread", "oc_restart_grp", "", "", "", "ou_allowed_owner", "@_user_1 普通群里拉起一个回复", true,
	), sink1); err != nil {
		t.Fatal(err)
	}
	sp1.mu.Lock()
	ePlain := sp1.st.Entries[len(sp1.st.Entries)-1]
	sp1.mu.Unlock()
	replyPlain, _ := sp1.Reply(mainThread, "已拉起新话题回复。", ePlain.ID, nil, false)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if m, _ := getIntegrationMessage(sp1.db, replyPlain.ID, feishuKind); m != nil && m.ExternalID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// C) Owner @Collie in feedback group before restart (must STILL require @ after restart!).
	if err := fa1.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_b1_fb", "om_r_fb_1", "oc_restart_fb", "", "om_r_fb_root", "omt_r_fb", "ou_allowed_owner", "@_user_1 反馈群重启前查一下", true,
	), sink1); err != nil {
		t.Fatal(err)
	}

	// D) Simulate pre-upgrade legacy DB rows (only in feishu_origins + integration_messages,
	//    zero rows in feishu_group_threads).
	if err := saveFeishuOrigin(sp1.db, FeishuOriginRecord{
		EntryID:   "e_legacy_origin",
		AppID:     "cli_app_v1",
		ChatID:    "oc_restart_grp",
		ChatType:  "group",
		MessageID: "om_legacy_u1",
		RootID:    "om_legacy_root",
		ThreadID:  "omt_legacy_only",
		OpenID:    "ou_allowed_owner",
		CreatedAt: time.Now().Add(-time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("seed legacy feishu_origins: %v", err)
	}
	legacyReplyEntry := &Entry{
		ID:     "e_legacy_bot_reply",
		Role:   "collie",
		Thread: mainThread,
		Text:   "升级前发出的历史卡片回复",
		At:     time.Now().Add(-time.Hour),
		Re:     &Quote{Entry: "e_legacy_origin"},
	}
	sp1.mu.Lock()
	sp1.st.Entries = append(sp1.st.Entries, legacyReplyEntry)
	sp1.changedLocked()
	sp1.mu.Unlock()
	if err := saveIntegrationMessage(sp1.db, IntegrationMessage{
		EntryID:    legacyReplyEntry.ID,
		Kind:       feishuKind,
		ChatID:     "oc_restart_grp",
		ExternalID: "om_legacy_bot_card",
		CreatedAt:  time.Now().Add(-time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("seed legacy integration_messages: %v", err)
	}

	sp1.flush()
	if err := sp1.db.Close(); err != nil {
		t.Fatalf("close boot 1 db: %v", err)
	}

	// ---------------- Boot 2 (same app_id) ----------------
	sp2, fa2, sink2 := newBoot("cli_app_v1")
	t.Cleanup(func() { sp2.db.Close() })

	entryCount2 := func() int {
		sp2.mu.Lock()
		defer sp2.mu.Unlock()
		return len(sp2.st.Entries)
	}
	baseCount := entryCount2()

	// 1) Follow-up without @Collie in omt_r_1 -> allowed via rehydrated feishu_group_threads.
	if err := fa2.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_b2_t1", "om_b2_t1", "oc_restart_grp", "", "om_r_root_1", "omt_r_1", "ou_allowed_owner", "重启后继续聊话题一", false,
	), sink2); err != nil {
		t.Fatal(err)
	}
	if entryCount2() != baseCount+1 {
		t.Fatalf("post-restart follow-up in omt_r_1 should be allowed: got %d want %d", entryCount2(), baseCount+1)
	}

	// 2) Follow-up without @Collie in bot-created thread omt_server_created (carrying ONLY thread_id) -> allowed.
	if err := fa2.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_b2_srv_thread", "om_b2_srv_thread", "oc_restart_grp", "", "", "omt_server_created", "ou_allowed_owner", "重启后在 bot 新建话题里追问", false,
	), sink2); err != nil {
		t.Fatal(err)
	}
	if entryCount2() != baseCount+2 {
		t.Fatalf("post-restart follow-up in server-created thread should be allowed: got %d want %d", entryCount2(), baseCount+2)
	}

	// 3) Direct quote of Collie's pre-restart card without @Collie (parent_id only) -> allowed.
	if err := fa2.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_b2_quote_bot", "om_b2_quote_bot", "oc_restart_grp", botMsgT1, "", "", "ou_allowed_owner", "重启后直接引用你发过的卡片", false,
	), sink2); err != nil {
		t.Fatal(err)
	}
	if entryCount2() != baseCount+3 {
		t.Fatalf("post-restart direct quote of bot message should be allowed: got %d want %d", entryCount2(), baseCount+3)
	}

	// 4) Legacy pre-upgrade feishu_origins thread -> allowed without @Collie.
	if err := fa2.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_b2_legacy_thread", "om_b2_legacy_t", "oc_restart_grp", "", "", "omt_legacy_only", "ou_allowed_owner", "升级前老话题续聊", false,
	), sink2); err != nil {
		t.Fatal(err)
	}
	if entryCount2() != baseCount+4 {
		t.Fatalf("legacy feishu_origins thread should be allowed after restart: got %d want %d", entryCount2(), baseCount+4)
	}

	// 5) Legacy pre-upgrade integration_messages bot card quote -> allowed without @Collie.
	if err := fa2.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_b2_legacy_card", "om_b2_legacy_c", "oc_restart_grp", "om_legacy_bot_card", "", "", "ou_allowed_owner", "引用升级前的卡片", false,
	), sink2); err != nil {
		t.Fatal(err)
	}
	if entryCount2() != baseCount+5 {
		t.Fatalf("legacy integration_messages bot card quote should be allowed after restart: got %d want %d", entryCount2(), baseCount+5)
	}

	// 6) Post-restart negative guards: unfamiliar thread, stranger in participated thread, feedback group owner without @.
	for _, tc := range []struct {
		name string
		ev   *larkim.P2MessageReceiveV1
	}{
		{
			name: "post-restart unfamiliar thread",
			ev:   makeFeishuGroupTextMsg("evt_b2_neg_1", "om_b2_neg_1", "oc_restart_grp", "", "om_unknown_root", "omt_unknown", "ou_allowed_owner", "重启后的陌生话题", false),
		},
		{
			name: "post-restart non-allowlisted in participated thread",
			ev:   makeFeishuGroupTextMsg("evt_b2_neg_2", "om_b2_neg_2", "oc_restart_grp", "", "om_r_root_1", "omt_r_1", "ou_stranger", "重启后非白名单插话", false),
		},
		{
			name: "post-restart allowlisted owner in feedback group without mention",
			ev:   makeFeishuGroupTextMsg("evt_b2_neg_3", "om_b2_neg_3", "oc_restart_fb", "om_r_fb_1", "om_r_fb_root", "omt_r_fb", "ou_allowed_owner", "重启后反馈群无 @ 发言", false),
		},
	} {
		if err := fa2.handleMessageReceive(ctx, tc.ev, sink2); err != nil {
			t.Fatalf("%s: unexpected err: %v", tc.name, err)
		}
		if entryCount2() != baseCount+5 {
			t.Fatalf("%s: must be dropped after restart, count=%d want %d", tc.name, entryCount2(), baseCount+5)
		}
	}

	// 7) Exceeding in-memory LRU cap evicts omt_r_1 from RAM, yet SQLite fallback still allows follow-up & re-warms cache.
	fa2.maxMemoryGroupThreads = 8
	baseTS := time.Now().Add(-10 * time.Minute)
	for i := 0; i < 16; i++ {
		fa2.recordGroupParticipation(fa2.activeCfg, "oc_bulk_grp", fmt.Sprintf("omt_bulk_%d", i), "", "", baseTS.Add(time.Duration(i)*time.Second))
	}
	fa2.mu.RLock()
	inMemBefore := fa2.hasGroupThreadKeyInMemoryLocked("cli_app_v1", "oc_restart_grp", feishuGroupRefThread, "omt_r_1")
	fa2.mu.RUnlock()
	if inMemBefore {
		t.Fatal("expected omt_r_1 to be evicted from in-memory groupThreads cache")
	}
	if err := fa2.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_b2_after_evict", "om_b2_after_evict", "oc_restart_grp", "", "", "omt_r_1", "ou_allowed_owner", "内存淘汰后 SQLite 兜底续聊", false,
	), sink2); err != nil {
		t.Fatal(err)
	}
	if entryCount2() != baseCount+6 {
		t.Fatalf("SQLite fallback after LRU eviction failed: got %d want %d", entryCount2(), baseCount+6)
	}
	fa2.mu.RLock()
	inMemAfter := fa2.hasGroupThreadKeyInMemoryLocked("cli_app_v1", "oc_restart_grp", feishuGroupRefThread, "omt_r_1")
	fa2.mu.RUnlock()
	if !inMemAfter {
		t.Fatal("expected SQLite fallback hit to re-warm in-memory groupThreads cache")
	}

	// 8) Bounded pruning keeps only the requested number of newest rows.
	if _, err := pruneFeishuGroupThreads(sp2.db, 10); err != nil {
		t.Fatalf("pruneFeishuGroupThreads: %v", err)
	}
	var prunedCount int
	if err := sp2.db.QueryRow(`SELECT COUNT(*) FROM feishu_group_threads`).Scan(&prunedCount); err != nil {
		t.Fatalf("count feishu_group_threads: %v", err)
	}
	if prunedCount != 10 {
		t.Fatalf("feishu_group_threads count after prune(10) = %d, want 10", prunedCount)
	}

	// 9) App-ID isolation: switching to a different Feishu app must NOT inherit cli_app_v1 threads or bot messages.
	fa2.mu.Lock()
	fa2.activeCfg.AppID = "cli_app_v2"
	fa2.origins = map[string]feishuRoute{}
	fa2.originOrder = nil
	fa2.groupThreads = map[feishuGroupThreadKey]struct{}{}
	fa2.groupThreadOrder = nil
	fa2.sentCards = map[string]string{}
	fa2.sentCardOrder = nil
	fa2.mu.Unlock()
	fa2.rehydrateOrigins("cli_app_v2")

	for _, tc := range []struct {
		name string
		ev   *larkim.P2MessageReceiveV1
	}{
		{
			name: "different app cannot reuse v1 thread",
			ev:   makeFeishuGroupTextMsg("evt_app2_1", "om_app2_1", "oc_restart_grp", "", "om_r_root_1", "omt_r_1", "ou_allowed_owner", "换应用后同话题无 @", false),
		},
		{
			name: "different app cannot reuse v1 bot message quote",
			ev:   makeFeishuGroupTextMsg("evt_app2_2", "om_app2_2", "oc_restart_grp", botMsgT1, "", "", "ou_allowed_owner", "换应用后引用旧应用卡片", false),
		},
		{
			name: "different app cannot reuse v1 legacy bot card quote",
			ev:   makeFeishuGroupTextMsg("evt_app2_3", "om_app2_3", "oc_restart_grp", "om_legacy_bot_card", "", "", "ou_allowed_owner", "换应用后引用旧应用历史卡片", false),
		},
	} {
		if err := fa2.handleMessageReceive(ctx, tc.ev, sink2); err != nil {
			t.Fatalf("%s: unexpected err: %v", tc.name, err)
		}
		if entryCount2() != baseCount+6 {
			t.Fatalf("%s: cross-app leakage detected, count=%d want %d", tc.name, entryCount2(), baseCount+6)
		}
	}
}

func TestFeishuGroupProactiveBotCardFollowUpWithoutPriorMention(t *testing.T) {
	t.Parallel()
	_, sp, fa, _, sink := setupFeishuTestHarness(t)
	sp.integrations.humanBurst = 50
	ctx := context.Background()

	// Seed an origin pointing to a normal group with no message_id/root_id/thread_id
	// so SendReply posts a top-level card directly into the group (CreateMessage).
	fa.bindEntryOrigin("e_proactive_seed", feishuRoute{
		at:       time.Now(),
		chatID:   "oc_proactive_grp",
		chatType: "group",
		openID:   "ou_allowed_owner",
	})
	receipt, err := fa.SendReply(ctx, &Entry{
		ID:     "e_proactive_card",
		Role:   "collie",
		Thread: mainThread,
		Text:   "定时巡检报告：所有服务均正常。",
		Re:     &Quote{Entry: "e_proactive_seed"},
	}, "")
	if err != nil || receipt.ExternalID == "" {
		t.Fatalf("SendReply proactive group card failed: receipt=%+v err=%v", receipt, err)
	}
	botCardID := receipt.ExternalID

	entryCount := func() int {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		return len(sp.st.Entries)
	}

	// 1) Owner directly quotes the proactive bot card without @Collie -> accepted.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_pro_1", "om_pro_u1", "oc_proactive_grp", botCardID, botCardID, "", "ou_allowed_owner", "帮我把延迟明细展开看下", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 1 {
		t.Fatalf("expected quote of proactive bot card to be accepted, entries=%d", entryCount())
	}

	// 2) Owner replies in the same reply chain (parent_id=om_pro_u1, root_id=botCardID) without @Collie -> accepted.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_pro_2", "om_pro_u2", "oc_proactive_grp", "om_pro_u1", botCardID, "", "ou_allowed_owner", "重点看 p99", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 2 {
		t.Fatalf("expected multi-hop reply rooted at proactive bot card to be accepted, entries=%d", entryCount())
	}

	// 3) Unrelated standalone message in the same group without @Collie -> still dropped.
	if err := fa.handleMessageReceive(ctx, makeFeishuGroupTextMsg(
		"evt_pro_3", "om_pro_u3", "oc_proactive_grp", "", "", "", "ou_allowed_owner", "群里另外一件事", false,
	), sink); err != nil {
		t.Fatal(err)
	}
	if entryCount() != 2 {
		t.Fatalf("standalone message in proactive group must still be dropped, entries=%d", entryCount())
	}
}
