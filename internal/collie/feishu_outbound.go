package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"

	larksdk "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// ---------------------------------------------------------------- outbound cards & reverse sync

func (f *FeishuAdapter) knownChatType(chatID string, cfg FeishuConfig) string {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return "p2p"
	}
	if f.isFeedbackChat(cfg, chatID) {
		return "group"
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.lastP2P.chatID == chatID {
		return "p2p"
	}
	if f.lastInbound.chatID == chatID && f.lastInbound.chatType != "" {
		return f.lastInbound.chatType
	}
	for _, r := range f.origins {
		if r.chatID == chatID && r.chatType != "" {
			return r.chatType
		}
	}
	return "p2p"
}

// isFeishuFallbackSafeP2P reports whether r is an explicit plain P2P chat
// (never a group, topic/thread, or unknown chat type) eligible as an unanchored
// fallback delivery target.
func isFeishuFallbackSafeP2P(r feishuRoute) bool {
	return r.chatID != "" && r.chatType == "p2p" && r.threadID == ""
}

// FeishuOriginInput carries optional Feishu source-anchor metadata passed by
// external collectors (e.g. via POST /api/super/say).
type FeishuOriginInput struct {
	Channel   string `json:"channel"`
	ChatID    string `json:"chat_id"`
	ChatType  string `json:"chat_type"`
	MessageID string `json:"message_id"`
	RootID    string `json:"root_id"`
	ThreadID  string `json:"thread_id"`
	OpenID    string `json:"open_id"`
}

func normalizeFeishuChatType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "group", "topic_group", "group_chat":
		return "group"
	case "p2p", "private", "dm":
		return "p2p"
	default:
		return ""
	}
}

// normalizeFeishuOriginInput validates optional external Feishu origin anchor
// metadata. Both chat_id and message_id are required so persisted anchors
// always support message-level replies. When chat_type is omitted and unknown,
// it defaults conservatively to "group" so unverified external chats can never
// become unanchored fallback targets.
func normalizeFeishuOriginInput(in FeishuOriginInput, fa *FeishuAdapter, at time.Time) (feishuRoute, bool) {
	channel := strings.ToLower(strings.TrimSpace(in.Channel))
	switch channel {
	case "", feishuKind, "lark":
	default:
		return feishuRoute{}, false
	}
	chatID := strings.TrimSpace(in.ChatID)
	messageID := strings.TrimSpace(in.MessageID)
	if !feishuSafeIDRe.MatchString(chatID) || !feishuSafeIDRe.MatchString(messageID) {
		return feishuRoute{}, false
	}
	if channel == "" && (!strings.HasPrefix(chatID, "oc_") || !strings.HasPrefix(messageID, "om_")) {
		return feishuRoute{}, false
	}
	rootID := strings.TrimSpace(in.RootID)
	if rootID != "" && !feishuSafeIDRe.MatchString(rootID) {
		rootID = ""
	}
	threadID := strings.TrimSpace(in.ThreadID)
	if threadID != "" && !feishuSafeIDRe.MatchString(threadID) {
		threadID = ""
	}
	openID := sanitizeFeishuMentionOpenID(in.OpenID)
	chatType := normalizeFeishuChatType(in.ChatType)
	if chatType == "" {
		if threadID != "" || rootID != "" {
			chatType = "group"
		} else if fa != nil {
			chatType = fa.exactKnownChatType(chatID)
		}
	}
	if chatType == "" {
		chatType = "group"
	}
	if at.IsZero() {
		at = time.Now()
	}
	return feishuRoute{
		at:        at,
		chatID:    chatID,
		chatType:  chatType,
		messageID: messageID,
		rootID:    rootID,
		threadID:  threadID,
		openID:    openID,
	}, true
}

// exactKnownChatType returns the observed chat type ("p2p" or "group") only
// when chatID has been explicitly seen before; unlike knownChatType it returns
// "" when unknown so external callers never misclassify a group as P2P.
func (f *FeishuAdapter) exactKnownChatType(chatID string) string {
	if f == nil {
		return ""
	}
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return ""
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.isFeedbackChat(f.activeCfg, chatID) {
		return "group"
	}
	if f.lastP2P.chatID == chatID {
		return "p2p"
	}
	if f.lastInbound.chatID == chatID && (f.lastInbound.chatType == "p2p" || f.lastInbound.chatType == "group") {
		return f.lastInbound.chatType
	}
	for _, r := range f.origins {
		if r.chatID == chatID && (r.chatType == "p2p" || r.chatType == "group") {
			return r.chatType
		}
	}
	return ""
}

func (f *FeishuAdapter) recordInboundRoute(r feishuRoute) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.chatID != "" {
		f.lastInbound = r
		if isFeishuFallbackSafeP2P(r) {
			f.lastP2P = r
		}
	}
}

func (f *FeishuAdapter) recordFeedbackEvent(at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if at.After(f.lastFeedbackAt) {
		f.lastFeedbackAt = at
	}
}

func (f *FeishuAdapter) recordFeedbackMessage(messageID, chatID, senderOpenID, senderName string) {
	messageID = strings.TrimSpace(messageID)
	chatID = strings.TrimSpace(chatID)
	if messageID == "" || chatID == "" {
		return
	}
	meta := feishuFeedbackMsgMeta{
		chatID:       chatID,
		senderOpenID: strings.TrimSpace(senderOpenID),
		senderName:   strings.TrimSpace(senderName),
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.feedbackMsgChats == nil {
		f.feedbackMsgChats = map[string]feishuFeedbackMsgMeta{}
	}
	if _, exists := f.feedbackMsgChats[messageID]; !exists {
		f.feedbackMsgOrder = append(f.feedbackMsgOrder, messageID)
		if len(f.feedbackMsgOrder) > feishuMaxTrackedOrigins {
			drop := f.feedbackMsgOrder[0]
			f.feedbackMsgOrder = f.feedbackMsgOrder[1:]
			delete(f.feedbackMsgChats, drop)
		}
	}
	f.feedbackMsgChats[messageID] = meta
}

var feishuSafeIDRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,128}$`)

// ReplyFeedbackGroup posts a human-confirmed quote-reply back to a configured
// read-only feedback group message. It strictly enforces:
//  1. chat_id must be in the configured feedback_chat_ids allowlist;
//  2. reply_to_message_id is mandatory (prevents unsolicited group broadcasts);
//  3. if reply_to_message_id was observed in another chat, reject cross-chat mixup;
//  4. sends a clean plain-text quote-reply (never exposes private Hub jump links
//     or interactive buttons, and never mutates lastInbound / lastP2P routing);
//  5. unless disabled via NoMention, auto-prefixes an <at user_id="..."> mention
//     for the original feedback sender recorded in memory (degrading safely when
//     missing or invalid, and never leaking raw open_id to LLM/UI/sentCards).
func (f *FeishuAdapter) ReplyFeedbackGroup(ctx context.Context, chatID, replyToMessageID, text string, opts ...FeishuFeedbackReplyOptions) (OutboundReceipt, error) {
	chatID = strings.TrimSpace(chatID)
	replyToMessageID = strings.TrimSpace(replyToMessageID)
	text = strings.TrimSpace(text)

	if !feishuSafeIDRe.MatchString(chatID) {
		return OutboundReceipt{}, errors.New("缺少有效的飞书群 ID（chat_id）")
	}
	if !feishuSafeIDRe.MatchString(replyToMessageID) {
		return OutboundReceipt{}, errors.New("缺少有效的原消息 ID（reply_to_message_id），受控回群必须显式引用原消息")
	}
	if text == "" {
		return OutboundReceipt{}, errors.New("回复内容不能为空")
	}
	if len([]rune(text)) > 4000 {
		return OutboundReceipt{}, errors.New("回复内容不能超过 4000 字")
	}

	client, cfg, err := f.sdkClientForOutbound()
	if err != nil {
		return OutboundReceipt{}, err
	}
	// Reload latest persisted feedback_chat_ids from IntegrationManager if available
	// so config edits take effect even when WS is reconnecting.
	if f.mgr != nil {
		snap := f.mgr.ConfigSnapshot(feishuKind)
		if !snap.Enabled {
			return OutboundReceipt{}, errors.New("飞书接入当前未启用")
		}
		latestCfg := parseFeishuConfig(snap.Config)
		if len(latestCfg.FeedbackChatIDs) > 0 || len(cfg.FeedbackChatIDs) == 0 {
			cfg.FeedbackChatIDs = latestCfg.FeedbackChatIDs
		}
	}
	if !f.isFeedbackChat(cfg, chatID) {
		return OutboundReceipt{}, errors.New("目标群未配置在只读反馈群（feedback_chat_ids）中，已拒绝外发")
	}

	f.mu.RLock()
	meta, hasMeta := f.feedbackMsgChats[replyToMessageID]
	f.mu.RUnlock()
	if hasMeta && meta.chatID != "" && meta.chatID != chatID {
		return OutboundReceipt{}, errors.New("目标消息 ID 与指定群 ID 不匹配，已拒绝外发")
	}

	var opt FeishuFeedbackReplyOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	outboundText := text
	if hasMeta && !opt.NoMention {
		outboundText = prependFeishuTextMention(outboundText, meta.senderOpenID, meta.senderName)
	}

	contentStr, err := marshalJSONNoEscapeHTML(map[string]string{"text": outboundText})
	if err != nil {
		return OutboundReceipt{}, err
	}
	if opt.BeforeSend != nil {
		if err := opt.BeforeSend(); err != nil {
			return OutboundReceipt{}, err
		}
	}
	sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req := larkim.NewReplyMessageReqBuilder().
		MessageId(replyToMessageID).
		Body(larkim.NewReplyMessageReqBodyBuilder().
			MsgType("text").
			Content(contentStr).
			Build()).
		Build()
	resp, err := client.Im.V1.Message.Reply(sctx, req)
	if err != nil {
		return OutboundReceipt{}, err
	}
	if !resp.Success() {
		return OutboundReceipt{}, fmt.Errorf("feishu feedback reply failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	sentID := ""
	if resp.Data != nil && resp.Data.MessageId != nil {
		sentID = strings.TrimSpace(*resp.Data.MessageId)
	}
	if sentID != "" {
		f.recordSentCard(sentID, text)
	}
	if f.mgr != nil {
		f.mgr.recordActivity(feishuKind)
	}
	log.Printf("feishu-ws: confirmed feedback reply sent chat=%s reply_to=%s msg=%s", maskIdentifier(chatID), maskIdentifier(replyToMessageID), maskIdentifier(sentID))
	return OutboundReceipt{
		Kind:       feishuKind,
		ChatID:     chatID,
		ExternalID: sentID,
	}, nil
}

func (f *FeishuAdapter) memoryOriginCap() int {
	if f != nil && f.maxMemoryOrigins > 0 {
		return f.maxMemoryOrigins
	}
	return feishuMaxMemoryOrigins
}

func (f *FeishuAdapter) memoryGroupThreadCap() int {
	if f != nil && f.maxMemoryGroupThreads > 0 {
		return f.maxMemoryGroupThreads
	}
	return feishuMaxMemoryGroupThreads
}

func (f *FeishuAdapter) rememberGroupThreadLocked(appID, chatID, kind, refID string, memCap int) {
	appID = strings.TrimSpace(appID)
	chatID = strings.TrimSpace(chatID)
	kind = strings.TrimSpace(kind)
	refID = strings.TrimSpace(refID)
	if chatID == "" || kind == "" || refID == "" {
		return
	}
	if memCap <= 0 {
		memCap = feishuMaxMemoryGroupThreads
	}
	if f.groupThreads == nil {
		f.groupThreads = map[feishuGroupThreadKey]struct{}{}
	}
	key := feishuGroupThreadKey{
		appID:  appID,
		chatID: chatID,
		kind:   kind,
		refID:  refID,
	}
	if _, exists := f.groupThreads[key]; exists {
		if idx := slices.Index(f.groupThreadOrder, key); idx >= 0 && idx < len(f.groupThreadOrder)-1 {
			copy(f.groupThreadOrder[idx:], f.groupThreadOrder[idx+1:])
			f.groupThreadOrder[len(f.groupThreadOrder)-1] = key
		}
		return
	}
	f.groupThreads[key] = struct{}{}
	f.groupThreadOrder = append(f.groupThreadOrder, key)
	for len(f.groupThreadOrder) > memCap {
		drop := f.groupThreadOrder[0]
		f.groupThreadOrder = f.groupThreadOrder[1:]
		delete(f.groupThreads, drop)
	}
}

func (f *FeishuAdapter) hasGroupThreadKeyInMemoryLocked(appID, chatID, kind, refID string) bool {
	if len(f.groupThreads) == 0 || chatID == "" || kind == "" || refID == "" {
		return false
	}
	if _, ok := f.groupThreads[feishuGroupThreadKey{appID: appID, chatID: chatID, kind: kind, refID: refID}]; ok {
		return true
	}
	if appID != "" {
		if _, ok := f.groupThreads[feishuGroupThreadKey{appID: "", chatID: chatID, kind: kind, refID: refID}]; ok {
			return true
		}
		return false
	}
	for k := range f.groupThreads {
		if k.chatID == chatID && k.kind == kind && k.refID == refID {
			return true
		}
	}
	return false
}

func (f *FeishuAdapter) recordGroupParticipation(cfg FeishuConfig, chatID, threadID, rootID, botMsgID string, at time.Time) {
	chatID = strings.TrimSpace(chatID)
	threadID = strings.TrimSpace(threadID)
	rootID = strings.TrimSpace(rootID)
	botMsgID = strings.TrimSpace(botMsgID)
	if chatID == "" || f.isFeedbackChat(cfg, chatID) {
		return
	}
	type item struct {
		kind  string
		refID string
	}
	var items []item
	if threadID != "" {
		items = append(items, item{kind: feishuGroupRefThread, refID: threadID})
	}
	if rootID != "" {
		items = append(items, item{kind: feishuGroupRefRoot, refID: rootID})
	}
	if botMsgID != "" {
		items = append(items, item{kind: feishuGroupRefBotMsg, refID: botMsgID})
	}
	if len(items) == 0 {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	memCap := f.memoryGroupThreadCap()
	f.mu.Lock()
	appID := strings.TrimSpace(cfg.AppID)
	if appID == "" {
		appID = strings.TrimSpace(f.activeCfg.AppID)
	}
	for _, it := range items {
		f.rememberGroupThreadLocked(appID, chatID, it.kind, it.refID, memCap)
	}
	f.groupThreadPersistCount += len(items)
	shouldPrune := f.groupThreadPersistCount >= feishuGroupThreadPruneInterval
	if shouldPrune {
		f.groupThreadPersistCount = 0
	}
	f.mu.Unlock()

	if db := f.db(); db != nil {
		if appID == "" {
			appID = f.savedAppID(db)
		}
		ts := at.Unix()
		for _, it := range items {
			if err := saveFeishuGroupThread(db, FeishuGroupThreadRecord{
				AppID:     appID,
				ChatID:    chatID,
				Kind:      it.kind,
				RefID:     it.refID,
				UpdatedAt: ts,
			}); err != nil {
				log.Printf("feishu-ws: save group thread (%s/%s): %v", it.kind, maskIdentifier(it.refID), err)
			}
		}
		if shouldPrune {
			if _, err := pruneFeishuGroupThreads(db, feishuMaxPersistedGroupThreads); err != nil {
				log.Printf("feishu-ws: prune group threads: %v", err)
			}
		}
	}
}

func (f *FeishuAdapter) isPersistedOwnFeishuMessage(db *sql.DB, appID, chatID, messageID string) bool {
	if db == nil || f.sp == nil {
		return false
	}
	messageID = strings.TrimSpace(messageID)
	chatID = strings.TrimSpace(chatID)
	if messageID == "" || chatID == "" {
		return false
	}
	rec, err := getIntegrationMessageByExternal(db, feishuKind, messageID)
	if err != nil || rec == nil || strings.TrimSpace(rec.EntryID) == "" {
		return false
	}
	if recChat := strings.TrimSpace(rec.ChatID); recChat != "" && recChat != chatID {
		return false
	}
	f.sp.mu.Lock()
	var isOutbound bool
	var originEntryID string
	if e := f.sp.findEntryLocked(rec.EntryID); e != nil && e.Role != "user" {
		isOutbound = true
		if e.Re != nil {
			originEntryID = strings.TrimSpace(e.Re.Entry)
		}
	}
	f.sp.mu.Unlock()
	if !isOutbound {
		return false
	}
	if appID != "" && originEntryID != "" {
		var originAppID string
		if err := db.QueryRow(`SELECT app_id FROM feishu_origins WHERE entry_id=? LIMIT 1`, originEntryID).Scan(&originAppID); err == nil {
			if originAppID = strings.TrimSpace(originAppID); originAppID != "" && originAppID != appID {
				return false
			}
		}
	}
	return true
}

func (f *FeishuAdapter) allowGroupThreadFollowUp(cfg FeishuConfig, chatID, senderOpenID, threadID, rootID, parentID string) bool {
	if !f.allowSender(cfg, senderOpenID) {
		return false
	}
	chatID = strings.TrimSpace(chatID)
	if chatID == "" || f.isFeedbackChat(cfg, chatID) {
		return false
	}
	threadID = strings.TrimSpace(threadID)
	rootID = strings.TrimSpace(rootID)
	parentID = strings.TrimSpace(parentID)
	if threadID == "" && rootID == "" && parentID == "" {
		return false
	}

	appID := strings.TrimSpace(cfg.AppID)
	f.mu.RLock()
	if appID == "" {
		appID = strings.TrimSpace(f.activeCfg.AppID)
	}
	inMem := (threadID != "" && f.hasGroupThreadKeyInMemoryLocked(appID, chatID, feishuGroupRefThread, threadID)) ||
		(rootID != "" && f.hasGroupThreadKeyInMemoryLocked(appID, chatID, feishuGroupRefRoot, rootID)) ||
		(parentID != "" && f.hasGroupThreadKeyInMemoryLocked(appID, chatID, feishuGroupRefBotMsg, parentID))
	f.mu.RUnlock()
	if inMem {
		return true
	}

	db := f.db()
	if db == nil {
		return false
	}
	if appID == "" {
		appID = f.savedAppID(db)
	}

	warm := func(kind, refID string) bool {
		if kind != "" && refID != "" {
			memCap := f.memoryGroupThreadCap()
			f.mu.Lock()
			f.rememberGroupThreadLocked(appID, chatID, kind, refID, memCap)
			f.mu.Unlock()
		}
		return true
	}

	if threadID != "" {
		if ok, err := hasFeishuGroupThread(db, appID, chatID, feishuGroupRefThread, threadID); err == nil && ok {
			return warm(feishuGroupRefThread, threadID)
		}
	}
	if rootID != "" {
		if ok, err := hasFeishuGroupThread(db, appID, chatID, feishuGroupRefRoot, rootID); err == nil && ok {
			return warm(feishuGroupRefRoot, rootID)
		}
	}
	if parentID != "" {
		if ok, err := hasFeishuGroupThread(db, appID, chatID, feishuGroupRefBotMsg, parentID); err == nil && ok {
			return warm(feishuGroupRefBotMsg, parentID)
		}
	}
	if threadID != "" || rootID != "" {
		if ok, err := hasFeishuGroupOrigin(db, appID, chatID, threadID, rootID); err == nil && ok {
			if threadID != "" {
				warm(feishuGroupRefThread, threadID)
			}
			if rootID != "" {
				warm(feishuGroupRefRoot, rootID)
			}
			return true
		}
	}
	if parentID != "" && f.isPersistedOwnFeishuMessage(db, appID, chatID, parentID) {
		return warm(feishuGroupRefBotMsg, parentID)
	}
	return false
}

func (f *FeishuAdapter) db() *sql.DB {
	if f == nil {
		return nil
	}
	if f.mgr != nil && f.mgr.db != nil {
		return f.mgr.db
	}
	if f.sp != nil {
		return f.sp.db
	}
	return nil
}

func (f *FeishuAdapter) savedAppID(db *sql.DB) string {
	f.mu.RLock()
	id := strings.TrimSpace(f.activeCfg.AppID)
	f.mu.RUnlock()
	if id != "" {
		return id
	}
	if db != nil {
		var rawCfg string
		if db.QueryRow(`SELECT config FROM integrations WHERE kind=? LIMIT 1`, feishuKind).Scan(&rawCfg) == nil {
			if cfg := parseFeishuConfig(json.RawMessage(rawCfg)); cfg.AppID != "" {
				return cfg.AppID
			}
		}
	}
	if f.mgr != nil && f.mgr.secrets != nil {
		if secID := strings.TrimSpace(f.mgr.secrets.Get(feishuKind)["app_id"]); secID != "" {
			return secID
		}
	}
	return ""
}

func feishuRouteFromRecord(rec FeishuOriginRecord) feishuRoute {
	var at time.Time
	if rec.CreatedAt > 0 {
		at = time.Unix(rec.CreatedAt, 0)
	}
	return feishuRoute{
		at:        at,
		chatID:    rec.ChatID,
		chatType:  rec.ChatType,
		messageID: rec.MessageID,
		rootID:    rec.RootID,
		threadID:  rec.ThreadID,
		openID:    rec.OpenID,
	}
}

func (f *FeishuAdapter) rehydrateOrigins(appID string) {
	db := f.db()
	if db == nil {
		return
	}
	appID = strings.TrimSpace(appID)
	if appID == "" {
		appID = f.savedAppID(db)
	}
	if _, err := pruneFeishuOrigins(db, feishuMaxPersistedOrigins); err != nil {
		log.Printf("feishu-ws: prune origins on boot: %v", err)
	}
	memCap := f.memoryOriginCap()
	recs, err := loadFeishuOrigins(db, appID, memCap)
	if err != nil {
		log.Printf("feishu-ws: rehydrate origins: %v", err)
	}
	if _, err := pruneFeishuGroupThreads(db, feishuMaxPersistedGroupThreads); err != nil {
		log.Printf("feishu-ws: prune group threads on boot: %v", err)
	}
	groupThreadCap := f.memoryGroupThreadCap()
	threadRecs, terr := loadFeishuGroupThreads(db, appID, groupThreadCap)
	if terr != nil {
		log.Printf("feishu-ws: rehydrate group threads: %v", terr)
	}
	if len(recs) == 0 && len(threadRecs) == 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.origins == nil {
		f.origins = map[string]feishuRoute{}
	}
	for _, rec := range recs {
		r := feishuRouteFromRecord(rec)
		if _, exists := f.origins[rec.EntryID]; !exists {
			f.originOrder = append(f.originOrder, rec.EntryID)
			if len(f.originOrder) > memCap {
				drop := f.originOrder[0]
				f.originOrder = f.originOrder[1:]
				delete(f.origins, drop)
			}
		}
		f.origins[rec.EntryID] = r
		if r.chatID != "" {
			if f.lastInbound.chatID == "" || !r.at.Before(f.lastInbound.at) {
				f.lastInbound = r
			}
			if isFeishuFallbackSafeP2P(r) && (f.lastP2P.chatID == "" || !r.at.Before(f.lastP2P.at)) {
				f.lastP2P = r
			}
			if r.chatType == "group" {
				f.rememberGroupThreadLocked(rec.AppID, r.chatID, feishuGroupRefThread, r.threadID, groupThreadCap)
				f.rememberGroupThreadLocked(rec.AppID, r.chatID, feishuGroupRefRoot, nonEmpty(r.rootID, r.messageID), groupThreadCap)
			}
		}
	}
	for _, trec := range threadRecs {
		f.rememberGroupThreadLocked(trec.AppID, trec.ChatID, trec.Kind, trec.RefID, groupThreadCap)
	}
}

func (f *FeishuAdapter) bindEntryOrigin(entryID string, r feishuRoute) {
	entryID = strings.TrimSpace(entryID)
	if entryID == "" || r.chatID == "" {
		return
	}
	if r.at.IsZero() {
		r.at = time.Now()
	}
	memCap := f.memoryOriginCap()
	f.mu.Lock()
	if f.origins == nil {
		f.origins = map[string]feishuRoute{}
	}
	if _, exists := f.origins[entryID]; !exists {
		f.originOrder = append(f.originOrder, entryID)
		for len(f.originOrder) > memCap {
			drop := f.originOrder[0]
			f.originOrder = f.originOrder[1:]
			delete(f.origins, drop)
		}
	}
	f.origins[entryID] = r
	cfg := f.activeCfg
	appID := strings.TrimSpace(cfg.AppID)
	f.originPersistCount++
	shouldPrune := f.originPersistCount%feishuOriginPruneInterval == 0
	f.mu.Unlock()

	if db := f.db(); db != nil {
		if appID == "" {
			appID = f.savedAppID(db)
		}
		if err := saveFeishuOrigin(db, FeishuOriginRecord{
			EntryID:   entryID,
			AppID:     appID,
			ChatID:    r.chatID,
			ChatType:  r.chatType,
			MessageID: r.messageID,
			RootID:    r.rootID,
			ThreadID:  r.threadID,
			OpenID:    r.openID,
			CreatedAt: r.at.Unix(),
		}); err != nil {
			log.Printf("feishu-ws: save origin (%s): %v", entryID, err)
		} else if shouldPrune {
			if _, err := pruneFeishuOrigins(db, feishuMaxPersistedOrigins); err != nil {
				log.Printf("feishu-ws: prune origins: %v", err)
			}
		}
	}
	if r.chatType == "group" && !f.isFeedbackChat(cfg, r.chatID) {
		f.recordGroupParticipation(cfg, r.chatID, r.threadID, nonEmpty(r.rootID, r.messageID), "", r.at)
	}
}

func (f *FeishuAdapter) lookupFirstOrigin(candidates []string, appID string) (feishuRoute, bool) {
	if f == nil || len(candidates) == 0 {
		return feishuRoute{}, false
	}
	f.mu.RLock()
	curAppID := strings.TrimSpace(appID)
	if curAppID == "" {
		curAppID = strings.TrimSpace(f.activeCfg.AppID)
	}
	for _, eid := range candidates {
		if r, ok := f.origins[eid]; ok && r.chatID != "" {
			f.mu.RUnlock()
			return r, true
		}
	}
	f.mu.RUnlock()

	db := f.db()
	if db == nil {
		return feishuRoute{}, false
	}
	for _, eid := range candidates {
		rec, err := getFeishuOrigin(db, eid, curAppID)
		if err != nil || rec == nil || rec.ChatID == "" {
			continue
		}
		r := feishuRouteFromRecord(*rec)
		memCap := f.memoryOriginCap()
		f.mu.Lock()
		if f.origins == nil {
			f.origins = map[string]feishuRoute{}
		}
		if _, exists := f.origins[eid]; !exists {
			f.originOrder = append(f.originOrder, eid)
			for len(f.originOrder) > memCap {
				drop := f.originOrder[0]
				f.originOrder = f.originOrder[1:]
				delete(f.origins, drop)
			}
		}
		f.origins[eid] = r
		f.mu.Unlock()
		return r, true
	}
	return feishuRoute{}, false
}

func entryOriginCandidatesNoSuperLock(e *Entry) []string {
	if e == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if e.Re != nil && e.Re.Entry != "" {
		add(e.Re.Entry)
	}
	for _, id := range e.feishuOriginChain {
		add(id)
	}
	return out
}

// resolveOriginForEntry resolves the originating Feishu route for an outbound
// reply entry by walking e.Re (including worker reports via worker.OriginEntry
// and reply chains) against both the in-memory cache and persisted feishu_origins.
// Must NOT be called while holding f.mu (it acquires f.sp.mu briefly).
func (f *FeishuAdapter) resolveOriginForEntry(e *Entry, appID string) (feishuRoute, bool) {
	if f == nil || e == nil {
		return feishuRoute{}, false
	}
	var candidates []string
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			candidates = append(candidates, id)
		}
	}
	if f.sp != nil && e.Re != nil {
		for _, id := range f.sp.originEntryChain(e) {
			add(id)
		}
	}
	for _, id := range entryOriginCandidatesNoSuperLock(e) {
		add(id)
	}
	if len(candidates) == 0 {
		return feishuRoute{}, false
	}
	return f.lookupFirstOrigin(candidates, appID)
}

func (f *FeishuAdapter) recordSentCard(msgID, text string) {
	msgID = strings.TrimSpace(msgID)
	text = strings.TrimSpace(text)
	if msgID == "" || text == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sentCards == nil {
		f.sentCards = map[string]string{}
	}
	if _, exists := f.sentCards[msgID]; !exists {
		f.sentCardOrder = append(f.sentCardOrder, msgID)
		if len(f.sentCardOrder) > feishuMaxTrackedOrigins {
			drop := f.sentCardOrder[0]
			f.sentCardOrder = f.sentCardOrder[1:]
			delete(f.sentCards, drop)
		}
	}
	f.sentCards[msgID] = text
}

// ShouldInstantSync reports whether Collie's reply should be mirrored immediately
// to Feishu (bypassing the 20s notification batch and 75s browser-seen silence).
// Callers holding sp.mu pass reFromFeishu so this method never locks sp.mu.
func (f *FeishuAdapter) ShouldInstantSync(e *Entry, reFromFeishu bool) bool {
	if f == nil || e == nil || f.mgr == nil {
		return false
	}
	f.mgr.mu.Lock()
	rec := f.mgr.records[feishuKind]
	f.mgr.mu.Unlock()
	if !rec.Enabled {
		return false
	}
	fc := parseFeishuConfig(rec.Config)
	if !fc.InstantChatSync {
		return false
	}
	if !f.IsConfigured(IntegrationConfig{Kind: feishuKind, Config: rec.Config, Secrets: f.mgr.secrets.Get(feishuKind)}) {
		return false
	}

	if reFromFeishu {
		return true
	}

	if candidates := entryOriginCandidatesNoSuperLock(e); len(candidates) > 0 {
		if _, ok := f.lookupFirstOrigin(candidates, fc.AppID); ok {
			return true
		}
	}

	f.mu.RLock()
	last := f.lastInbound
	f.mu.RUnlock()

	if !last.at.IsZero() && isFeishuFallbackSafeP2P(last) && time.Since(last.at) <= feishuInstantSyncWindow {
		return true
	}
	return false
}

// CanSendFallback reports whether Feishu WS is enabled and configured to take
// over outbound async notifications from legacy lark-cli.
func (f *FeishuAdapter) CanSendFallback() bool {
	if f == nil || f.mgr == nil {
		return false
	}
	f.mgr.mu.Lock()
	rec := f.mgr.records[feishuKind]
	f.mgr.mu.Unlock()
	if !rec.Enabled {
		return false
	}
	cfg := IntegrationConfig{Kind: feishuKind, Config: rec.Config, Secrets: f.mgr.secrets.Get(feishuKind)}
	if !f.IsConfigured(cfg) {
		return false
	}
	fc := parseFeishuConfig(rec.Config)
	f.mu.RLock()
	hasChat := isFeishuFallbackSafeP2P(f.lastInbound) || isFeishuFallbackSafeP2P(f.lastP2P)
	f.mu.RUnlock()
	return len(fc.AllowOpenIDs) > 0 || hasChat
}

func (f *FeishuAdapter) sdkClientForOutbound() (*larksdk.Client, FeishuConfig, error) {
	f.mu.RLock()
	c := f.activeClient
	cfg := f.activeCfg
	f.mu.RUnlock()
	if c != nil {
		return c, cfg, nil
	}
	if f.mgr == nil {
		return nil, cfg, errors.New("feishu integration not initialized")
	}
	f.mgr.mu.Lock()
	rec := f.mgr.records[feishuKind]
	f.mgr.mu.Unlock()
	cfg = parseFeishuConfig(rec.Config)
	sec := f.mgr.secrets.Get(feishuKind)
	if cfg.AppID == "" {
		cfg.AppID = strings.TrimSpace(sec["app_id"])
	}
	secret := strings.TrimSpace(sec["app_secret"])
	if cfg.AppID == "" || secret == "" {
		return nil, cfg, errors.New("feishu credentials not configured")
	}
	return f.newSDKClient(cfg.AppID, secret, cfg.Region), cfg, nil
}

func (f *FeishuAdapter) targetForEntry(e *Entry, cfg FeishuConfig) (recvType, recvID, replyMsgID string) {
	t := f.resolveDeliveryTarget(e, cfg)
	return t.recvType, t.recvID, t.replyMsgID
}

func (f *FeishuAdapter) routeTargetForEntry(e *Entry, cfg FeishuConfig) (recvType, recvID, replyMsgID, mentionOpenID string) {
	t := f.resolveDeliveryTarget(e, cfg)
	return t.recvType, t.recvID, t.replyMsgID, t.mentionOpenID
}

func (f *FeishuAdapter) resolveDeliveryTarget(e *Entry, cfg FeishuConfig) feishuDeliveryTarget {
	var origin feishuRoute
	var hasOrigin bool
	if e != nil {
		origin, hasOrigin = f.resolveOriginForEntry(e, cfg.AppID)
	}

	f.mu.RLock()
	last := f.lastInbound
	lastP2P := f.lastP2P
	f.mu.RUnlock()

	fallbackOpenID := firstValidFeishuOpenID(cfg.AllowOpenIDs)
	pickOpenID := func(primary string) string {
		if id := sanitizeFeishuMentionOpenID(primary); id != "" {
			return id
		}
		return fallbackOpenID
	}

	if hasOrigin && origin.chatID != "" {
		replyID := nonEmpty(origin.messageID, origin.rootID)
		inThread := origin.threadID != ""
		originRootID := nonEmpty(origin.rootID, origin.messageID)
		if (origin.chatType == "group" || inThread) && replyID != "" {
			return feishuDeliveryTarget{
				recvType:      "chat_id",
				recvID:        origin.chatID,
				replyMsgID:    replyID,
				replyInThread: inThread,
				mentionOpenID: pickOpenID(origin.openID),
				chatType:      "group",
				rootID:        originRootID,
				threadID:      origin.threadID,
			}
		}
		return feishuDeliveryTarget{
			recvType:      "chat_id",
			recvID:        origin.chatID,
			mentionOpenID: pickOpenID(origin.openID),
			chatType:      origin.chatType,
			rootID:        originRootID,
			threadID:      origin.threadID,
		}
	}
	// Never route fallback replies or unsolicited notices into a group chat or
	// Feishu topic/thread: group and thread destinations are ONLY valid when
	// explicitly replying to a tracked origin (including via worker OriginEntry).
	if isFeishuFallbackSafeP2P(last) {
		return feishuDeliveryTarget{
			recvType:      "chat_id",
			recvID:        last.chatID,
			mentionOpenID: pickOpenID(last.openID),
			chatType:      "p2p",
		}
	}
	if isFeishuFallbackSafeP2P(lastP2P) {
		return feishuDeliveryTarget{
			recvType:      "chat_id",
			recvID:        lastP2P.chatID,
			mentionOpenID: pickOpenID(lastP2P.openID),
			chatType:      "p2p",
		}
	}
	if len(cfg.AllowOpenIDs) > 0 {
		return feishuDeliveryTarget{
			recvType:      "open_id",
			recvID:        cfg.AllowOpenIDs[0],
			mentionOpenID: pickOpenID(cfg.AllowOpenIDs[0]),
			chatType:      "p2p",
		}
	}
	return feishuDeliveryTarget{}
}

// SendReply mirrors one Collie reply (including --opt buttons and --check) to
// Feishu as an Interactive Card 2.0.
func (f *FeishuAdapter) SendReply(ctx context.Context, e *Entry, link string) (OutboundReceipt, error) {
	if e == nil {
		return OutboundReceipt{}, nil
	}
	client, cfg, err := f.sdkClientForOutbound()
	if err != nil {
		return OutboundReceipt{}, err
	}
	target := f.resolveDeliveryTarget(e, cfg)
	if target.recvID == "" {
		return OutboundReceipt{}, errors.New("no target Feishu chat_id or allow_open_id available")
	}
	if !e.suppressFeishuMention && f.sp != nil && e.Re != nil && e.Re.Entry != "" && f.sp.isPeerFYIEntry(e.Re.Entry) {
		cp := *e
		cp.suppressFeishuMention = true
		e = &cp
	}
	if f.sp != nil {
		needTopic := cleanTopic(e.Topic) == ""
		needWorkerLabel := strings.TrimSpace(e.feishuWorkerLabel) == ""
		if needTopic || needWorkerLabel {
			var tp, wl string
			if needTopic {
				tp = f.sp.effectiveEntryTopicDisplay(e)
			}
			if needWorkerLabel {
				wl = f.sp.effectiveEntryWorkerLabel(e)
			}
			if tp != "" || wl != "" {
				cp := *e
				if tp != "" {
					cp.Topic = tp
				}
				if wl != "" {
					cp.feishuWorkerLabel = wl
				}
				e = &cp
			}
		}
	}
	link = f.resolveCardLink(link)
	card := buildFeishuEntryCardWithMention(e, link, "", target.mentionOpenID)
	sent, err := f.sendCardWithMeta(ctx, client, target.recvType, target.recvID, target.replyMsgID, target.replyInThread, card)
	if err != nil {
		return OutboundReceipt{}, err
	}
	f.recordSentCard(sent.messageID, e.Text)
	sentChatID := sent.chatID
	if sentChatID == "" && target.recvType == "chat_id" {
		sentChatID = target.recvID
	}
	isGroupSend := target.chatType == "group" || target.replyInThread || target.replyMsgID != "" || sent.threadID != "" || target.threadID != ""
	if isGroupSend && sentChatID != "" && !f.isFeedbackChat(cfg, sentChatID) {
		sentThreadID := firstNonEmpty(sent.threadID, target.threadID)
		sentRootID := firstNonEmpty(sent.rootID, target.rootID, target.replyMsgID, sent.messageID)
		f.recordGroupParticipation(cfg, sentChatID, sentThreadID, sentRootID, sent.messageID, time.Now())
	}
	return OutboundReceipt{
		Kind:       feishuKind,
		ChatID:     target.recvID,
		ExternalID: sent.messageID,
	}, nil
}

// SendNotices sends batched asynchronous notifications (when the human is away
// from the web page) using the active Feishu OpenAPI credentials.
func (f *FeishuAdapter) SendNotices(ctx context.Context, ns []notice, link string) error {
	if len(ns) == 0 {
		return nil
	}
	client, cfg, err := f.sdkClientForOutbound()
	if err != nil {
		return err
	}
	recvType, recvID, _, mentionOpenID := f.routeTargetForEntry(nil, cfg)
	if recvID == "" {
		return errors.New("no target Feishu chat_id or allow_open_id available")
	}
	link = f.resolveCardLink(link)
	// If there is a single notice backed by an interactive Entry, send with real
	// callback buttons and persist the mapping for bidirectional sync.
	if len(ns) == 1 && ns[0].entryID != "" && (len(ns[0].options) > 0 || ns[0].check) && f.sp != nil {
		f.sp.mu.Lock()
		e := f.sp.findEntryLocked(ns[0].entryID)
		var cp Entry
		if e != nil {
			cp = *e
			if cleanTopic(cp.Topic) == "" {
				cp.Topic = f.sp.effectiveEntryTopicDisplayLocked(e)
			}
			if cleanTopic(cp.Topic) == "" {
				cp.Topic = cleanTopic(ns[0].topic)
			}
			if strings.TrimSpace(cp.feishuWorkerLabel) == "" {
				cp.feishuWorkerLabel = f.sp.effectiveEntryWorkerLabelLocked(e)
			}
			if strings.TrimSpace(cp.feishuWorkerLabel) == "" {
				cp.feishuWorkerLabel = cleanWorkerLabel(ns[0].workerLabel)
			}
		}
		f.sp.mu.Unlock()
		if e != nil {
			receipt, err := f.SendReply(ctx, &cp, link)
			if err != nil {
				return err
			}
			if receipt.ExternalID != "" && f.mgr != nil {
				_ = saveIntegrationMessage(f.mgr.db, IntegrationMessage{
					EntryID:    cp.ID,
					Kind:       feishuKind,
					ChatID:     receipt.ChatID,
					ExternalID: receipt.ExternalID,
					CreatedAt:  time.Now().Unix(),
				})
				f.mgr.recordActivity(feishuKind)
			}
			return nil
		}
	}
	if f.sp != nil {
		needsLookup := false
		for _, n := range ns {
			if n.entryID != "" && (cleanTopic(n.topic) == "" || strings.TrimSpace(n.workerLabel) == "") {
				needsLookup = true
				break
			}
		}
		if needsLookup {
			enriched := append([]notice(nil), ns...)
			f.sp.mu.Lock()
			for i := range enriched {
				if enriched[i].entryID == "" {
					continue
				}
				if e := f.sp.findEntryLocked(enriched[i].entryID); e != nil {
					if cleanTopic(enriched[i].topic) == "" {
						enriched[i].topic = f.sp.effectiveEntryTopicDisplayLocked(e)
					}
					if strings.TrimSpace(enriched[i].workerLabel) == "" {
						enriched[i].workerLabel = f.sp.effectiveEntryWorkerLabelLocked(e)
					}
				}
			}
			f.sp.mu.Unlock()
			ns = enriched
		}
	}
	raw := buildFeishuNoticesCard(ns, link, mentionOpenID)
	msgID, err := f.sendRawCard(ctx, client, recvType, recvID, "", raw)
	if err == nil {
		if msgID != "" {
			f.recordSentCard(msgID, noticesText(ns))
			if len(ns) == 1 && ns[0].entryID != "" && f.mgr != nil && f.mgr.db != nil {
				_ = saveIntegrationMessage(f.mgr.db, IntegrationMessage{
					EntryID:    ns[0].entryID,
					Kind:       feishuKind,
					ChatID:     recvID,
					ExternalID: msgID,
					Resolved:   true,
					CreatedAt:  time.Now().Unix(),
				})
			}
		}
		if f.mgr != nil {
			f.mgr.recordActivity(feishuKind)
		}
	}
	return err
}

// SyncResolved updates a previously sent Feishu interactive card in place
// (PATCH /im/v1/messages/{message_id}) when resolved on the Web UI.
func (f *FeishuAdapter) SyncResolved(ctx context.Context, receipt OutboundReceipt, summary string) error {
	if receipt.ExternalID == "" {
		return nil
	}
	client, _, err := f.sdkClientForOutbound()
	if err != nil {
		return err
	}
	var entry *Entry
	if f.sp != nil && f.mgr != nil {
		if rec, _ := getIntegrationMessageByExternal(f.mgr.db, feishuKind, receipt.ExternalID); rec != nil {
			f.sp.mu.Lock()
			if e := f.sp.findEntryLocked(rec.EntryID); e != nil {
				cp := *e
				if cleanTopic(cp.Topic) == "" {
					cp.Topic = f.sp.effectiveEntryTopicDisplayLocked(e)
				}
				if strings.TrimSpace(cp.feishuWorkerLabel) == "" {
					cp.feishuWorkerLabel = f.sp.effectiveEntryWorkerLabelLocked(e)
				}
				entry = &cp
			}
			f.sp.mu.Unlock()
		}
	}
	if summary == "" {
		summary = "已在网页端处理"
	}
	var card map[string]any
	if entry != nil {
		card = buildFeishuEntryCard(entry, f.jumpLink(), summary)
	} else {
		card = buildFeishuNoticeCard("已处理", "grey", "✓ "+summary, f.jumpLink())
	}
	cardJSON, err := marshalCardJSON(card)
	if err != nil {
		return err
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req := larkim.NewPatchMessageReqBuilder().
		MessageId(receipt.ExternalID).
		Body(larkim.NewPatchMessageReqBodyBuilder().Content(cardJSON).Build()).
		Build()
	resp, err := client.Im.V1.Message.Patch(pctx, req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("feishu patch card failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	return nil
}

func (f *FeishuAdapter) sendCard(ctx context.Context, client *larksdk.Client, recvType, recvID, replyMsgID string, card map[string]any) (string, error) {
	return f.sendCardWithThread(ctx, client, recvType, recvID, replyMsgID, false, card)
}

func (f *FeishuAdapter) sendCardWithThread(ctx context.Context, client *larksdk.Client, recvType, recvID, replyMsgID string, replyInThread bool, card map[string]any) (string, error) {
	sent, err := f.sendCardWithMeta(ctx, client, recvType, recvID, replyMsgID, replyInThread, card)
	return sent.messageID, err
}

func (f *FeishuAdapter) sendCardWithMeta(ctx context.Context, client *larksdk.Client, recvType, recvID, replyMsgID string, replyInThread bool, card map[string]any) (feishuSentMessage, error) {
	raw, err := marshalCardJSON(card)
	if err != nil {
		return feishuSentMessage{}, err
	}
	return f.sendRawCardWithMeta(ctx, client, recvType, recvID, replyMsgID, replyInThread, raw)
}

func (f *FeishuAdapter) sendRawCard(ctx context.Context, client *larksdk.Client, recvType, recvID, replyMsgID, cardJSON string) (string, error) {
	return f.sendRawCardWithThread(ctx, client, recvType, recvID, replyMsgID, false, cardJSON)
}

func (f *FeishuAdapter) sendRawCardWithThread(ctx context.Context, client *larksdk.Client, recvType, recvID, replyMsgID string, replyInThread bool, cardJSON string) (string, error) {
	sent, err := f.sendRawCardWithMeta(ctx, client, recvType, recvID, replyMsgID, replyInThread, cardJSON)
	return sent.messageID, err
}

func (f *FeishuAdapter) sendRawCardWithMeta(ctx context.Context, client *larksdk.Client, recvType, recvID, replyMsgID string, replyInThread bool, cardJSON string) (feishuSentMessage, error) {
	sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if replyMsgID != "" {
		doReply := func(inThread bool) (*larkim.ReplyMessageResp, error) {
			body := larkim.NewReplyMessageReqBodyBuilder().
				MsgType("interactive").
				Content(cardJSON)
			if inThread {
				body.ReplyInThread(true)
			}
			req := larkim.NewReplyMessageReqBuilder().
				MessageId(replyMsgID).
				Body(body.Build()).
				Build()
			return client.Im.V1.Message.Reply(sctx, req)
		}
		resp, err := doReply(replyInThread)
		if err != nil {
			return feishuSentMessage{}, err
		}
		// Error 230071: target chat does not support reply_in_thread; degrade cleanly
		// to a regular quote-reply on the same message_id without leaving the chat.
		if !resp.Success() && replyInThread && resp.Code == 230071 {
			resp, err = doReply(false)
			if err != nil {
				return feishuSentMessage{}, err
			}
		}
		if !resp.Success() {
			return feishuSentMessage{}, fmt.Errorf("feishu reply failed: code=%d msg=%s", resp.Code, resp.Msg)
		}
		if resp.Data != nil {
			return feishuSentMessage{
				messageID: strings.TrimSpace(deref(resp.Data.MessageId)),
				chatID:    strings.TrimSpace(deref(resp.Data.ChatId)),
				rootID:    strings.TrimSpace(deref(resp.Data.RootId)),
				threadID:  strings.TrimSpace(deref(resp.Data.ThreadId)),
			}, nil
		}
		return feishuSentMessage{}, nil
	}
	req := larkim.NewCreateMessageReqBuilder().
		ReceiveIdType(recvType).
		Body(larkim.NewCreateMessageReqBodyBuilder().
			ReceiveId(recvID).
			MsgType("interactive").
			Content(cardJSON).
			Build()).
		Build()
	resp, err := client.Im.V1.Message.Create(sctx, req)
	if err != nil {
		return feishuSentMessage{}, err
	}
	if !resp.Success() {
		return feishuSentMessage{}, fmt.Errorf("feishu send failed: code=%d msg=%s", resp.Code, resp.Msg)
	}
	if resp.Data != nil {
		return feishuSentMessage{
			messageID: strings.TrimSpace(deref(resp.Data.MessageId)),
			chatID:    strings.TrimSpace(deref(resp.Data.ChatId)),
			rootID:    strings.TrimSpace(deref(resp.Data.RootId)),
			threadID:  strings.TrimSpace(deref(resp.Data.ThreadId)),
		}, nil
	}
	return feishuSentMessage{}, nil
}
