package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	larksdk "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func (f *FeishuAdapter) fetchMessageItems(ctx context.Context, client *larksdk.Client, messageID string) ([]*larkim.Message, error) {
	if client == nil || strings.TrimSpace(messageID) == "" {
		return nil, errors.New("missing client or message id")
	}
	fetchTimeout := feishuQuoteFetchTimeout
	if fetchTimeout <= 0 {
		fetchTimeout = 8 * time.Second
	}
	getCtx, getCancel := context.WithTimeout(ctx, fetchTimeout)
	defer getCancel()
	req := larkim.NewGetMessageReqBuilder().MessageId(messageID).Build()
	resp, err := client.Im.V1.Message.Get(getCtx, req)
	if err != nil {
		return nil, err
	}
	if resp == nil || !resp.Success() {
		if resp != nil {
			return nil, fmt.Errorf("feishu message get api error: code=%d msg=%s", resp.Code, resp.Msg)
		}
		return nil, errors.New("empty response from feishu message get")
	}
	if resp.Data == nil {
		return nil, nil
	}
	return resp.Data.Items, nil
}

func clipRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return ""
	}
	rs := []rune(s)
	if len(rs) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return strings.TrimRight(string(rs[:maxRunes-1]), " \t\r\n") + "…"
}

func isFeishuGroupHistoryPermissionErr(statusCode, code int, msg string) bool {
	if statusCode == http.StatusForbidden {
		return true
	}
	if code == 99991672 || code == 99991663 || code == 99991668 || code == 230027 || code == 230002 {
		return true
	}
	low := strings.ToLower(msg)
	return strings.Contains(low, "im:message.group_msg") ||
		strings.Contains(low, "permission") ||
		strings.Contains(low, "scope") ||
		strings.Contains(low, "forbidden")
}

func compactFeishuContextBody(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	rawLines := strings.Split(s, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if cleaned := strings.Join(strings.Fields(line), " "); cleaned != "" {
			lines = append(lines, cleaned)
		}
	}
	return strings.Join(lines, "\n")
}

func formatGroupContextTime(tsMillis int64) string {
	if tsMillis <= 0 {
		return ""
	}
	return time.UnixMilli(tsMillis).Format("15:04")
}

type feishuGroupCtxOptions struct {
	chatID          string
	threadID        string
	rootID          string
	currentMsgID    string
	skipMsgIDs      []string
	triggerCreateTS int64 // normalized Unix millis of the triggering message, if known
}

type feishuGroupCtxItem struct {
	id   string
	msg  *larkim.Message
	body string
	ts   int64 // normalized Unix millis (0 if unavailable)
}

func (f *FeishuAdapter) resolveGroupContextSender(ctx context.Context, client *larksdk.Client, sender *larkim.Sender) string {
	if sender == nil {
		return "未知用户"
	}
	if name := strings.TrimSpace(deref(sender.SenderName)); name != "" {
		return name
	}
	if sender.SenderI18nNames != nil {
		for _, cand := range []*string{sender.SenderI18nNames.ZhCn, sender.SenderI18nNames.EnUs, sender.SenderI18nNames.JaJp} {
			if name := strings.TrimSpace(deref(cand)); name != "" {
				return name
			}
		}
	}
	id := strings.TrimSpace(deref(sender.Id))
	senderType := strings.ToLower(strings.TrimSpace(deref(sender.SenderType)))
	idType := strings.ToLower(strings.TrimSpace(deref(sender.IdType)))
	if senderType == "app" || senderType == "bot" {
		f.mu.RLock()
		botID := f.botOpenID
		botName := f.botName
		appID := f.activeCfg.AppID
		f.mu.RUnlock()
		openBotID := strings.TrimSpace(deref(sender.OpenBotId))
		if (openBotID != "" && openBotID == botID) || (id != "" && (id == botID || (appID != "" && id == appID))) {
			return nonEmpty(botName, "Collie")
		}
		if id != "" {
			return "机器人(" + maskIdentifier(id) + ")"
		}
		return "机器人"
	}
	if id == "" {
		if senderType == "anonymous" {
			return "匿名用户"
		}
		return "未知用户"
	}
	if idType == "" || idType == "open_id" || strings.HasPrefix(id, "ou_") {
		_, from := f.resolveSenderLabel(ctx, client, id)
		if from != "" {
			return from
		}
	}
	return maskIdentifier(id)
}

func (f *FeishuAdapter) extractGroupContextBody(item *larkim.Message) string {
	if item == nil || (item.Deleted != nil && *item.Deleted) {
		return ""
	}
	itemID := strings.TrimSpace(deref(item.MessageId))
	msgType := strings.ToLower(strings.TrimSpace(deref(item.MsgType)))
	rawContent := ""
	if item.Body != nil {
		rawContent = deref(item.Body.Content)
	}
	switch msgType {
	case "text":
		var body struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(rawContent), &body); err != nil {
			return ""
		}
		return compactFeishuContextBody(cleanFeishuInboundHTML(replaceFeishuMessageMentions(body.Text, item.Mentions)))
	case "post":
		txt, imgs := parseFeishuPostContent(rawContent)
		txt = compactFeishuContextBody(cleanFeishuInboundHTML(replaceFeishuMessageMentions(txt, item.Mentions)))
		nImg := len(dedupNonEmpty(imgs))
		if txt == "" {
			if nImg > 1 {
				return fmt.Sprintf("[图片（%d 张）]", nImg)
			}
			if nImg == 1 {
				return "[图片]"
			}
			return ""
		}
		if nImg > 0 {
			txt += fmt.Sprintf("（含 %d 张图片）", nImg)
		}
		return txt
	case "interactive":
		if ownText, ok := f.lookupOwnQuotedCard(itemID); ok {
			return compactFeishuContextBody(ownText)
		}
		txt, imgs := parseFeishuInteractiveContent(rawContent)
		txt = compactFeishuContextBody(cleanFeishuInboundHTML(replaceFeishuMessageMentions(txt, item.Mentions)))
		if txt == "" {
			if len(dedupNonEmpty(imgs)) > 0 {
				return "[飞书卡片（含图片）]"
			}
			return "[飞书卡片消息]"
		}
		return txt
	case "image":
		return "[图片]"
	case "file":
		var body struct {
			FileName string `json:"file_name"`
		}
		_ = json.Unmarshal([]byte(rawContent), &body)
		if name := strings.TrimSpace(body.FileName); name != "" {
			return fmt.Sprintf("[飞书文件：%s]", name)
		}
		return "[飞书文件]"
	case "audio":
		return "[语音]"
	case "media":
		return "[视频]"
	case "sticker":
		return "[表情]"
	case "merge_forward":
		return "[合并转发消息]"
	default:
		if msgType == "" {
			return ""
		}
		return fmt.Sprintf("[飞书 %s 消息]", msgType)
	}
}

func (f *FeishuAdapter) listFeishuContainerMessages(ctx context.Context, client *larksdk.Client, containerType, containerID string, endTimeSec int64) (items []*larkim.Message, permErr bool, err error) {
	builder := larkim.NewListMessageReqBuilder().
		ContainerIdType(containerType).
		ContainerId(containerID).
		SortType("ByCreateTimeDesc").
		PageSize(feishuGroupCtxPageSize)
	// Feishu OpenAPI supports end_time (Unix seconds) on "chat" containers;
	// "thread" containers do not support start_time/end_time filtering.
	if containerType == "chat" && endTimeSec > 0 {
		builder.EndTime(strconv.FormatInt(endTimeSec, 10))
	}
	resp, err := client.Im.V1.Message.List(ctx, builder.Build())
	if err != nil {
		return nil, false, err
	}
	if resp == nil {
		return nil, false, errors.New("empty list response")
	}
	statusCode := 0
	if resp.ApiResp != nil {
		statusCode = resp.ApiResp.StatusCode
	}
	if !resp.Success() || statusCode >= 400 {
		isPerm := isFeishuGroupHistoryPermissionErr(statusCode, resp.Code, resp.Msg)
		return nil, isPerm, fmt.Errorf("status=%d code=%d msg=%s", statusCode, resp.Code, resp.Msg)
	}
	if resp.Data == nil {
		return nil, false, nil
	}
	return resp.Data.Items, false, nil
}

func (f *FeishuAdapter) filterGroupContextItems(items []*larkim.Message, skipSet map[string]bool, triggerCreateTS int64) []feishuGroupCtxItem {
	seen := make(map[string]bool, len(items))
	var filtered []feishuGroupCtxItem
	for _, it := range items {
		if it == nil {
			continue
		}
		id := strings.TrimSpace(deref(it.MessageId))
		if id != "" {
			if skipSet[id] || seen[id] {
				continue
			}
			seen[id] = true
		}
		if it.Deleted != nil && *it.Deleted {
			continue
		}
		ts := normalizeFeishuEpochMillis(parseFeishuCreateTime(it.CreateTime))
		if triggerCreateTS > 0 && ts > triggerCreateTS {
			continue
		}
		body := f.extractGroupContextBody(it)
		if body == "" {
			continue
		}
		filtered = append(filtered, feishuGroupCtxItem{
			id:   id,
			msg:  it,
			body: clipRunes(body, feishuGroupCtxMsgMaxRunes),
			ts:   ts,
		})
	}
	// API returns newest-first (ByCreateTimeDesc); reverse to chronological order
	// and stably sort by CreateTime when timestamps are available.
	slices.Reverse(filtered)
	slices.SortStableFunc(filtered, func(a, b feishuGroupCtxItem) int {
		if a.ts <= 0 || b.ts <= 0 || a.ts == b.ts {
			return 0
		}
		if a.ts < b.ts {
			return -1
		}
		return 1
	})
	return filtered
}

func hasGroupCtxItem(items []feishuGroupCtxItem, msgID string) bool {
	if msgID == "" {
		return false
	}
	for _, it := range items {
		if it.id == msgID {
			return true
		}
	}
	return false
}

// fetchGroupRecentContext fetches recent messages (up to feishuGroupCtxMaxMessages)
// before an inbound group chat message. For topic/thread messages (thread_id != ""),
// it prioritizes the thread container to avoid pulling unrelated group chatter and
// falls back to the chat container only when the thread yields no additional context.
// Any permission error (e.g. HTTP 403 / missing im:message.group_msg) or timeout
// degrades silently to "" so inbound message delivery is never blocked.
func (f *FeishuAdapter) fetchGroupRecentContext(ctx context.Context, client *larksdk.Client, opts feishuGroupCtxOptions) string {
	chatID := strings.TrimSpace(opts.chatID)
	threadID := strings.TrimSpace(opts.threadID)
	rootID := strings.TrimSpace(opts.rootID)
	currentMsgID := strings.TrimSpace(opts.currentMsgID)
	if client == nil || (chatID == "" && threadID == "") {
		return ""
	}
	timeout := feishuGroupCtxFetchTimeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	skipSet := make(map[string]bool, 1+len(opts.skipMsgIDs))
	if currentMsgID != "" {
		skipSet[currentMsgID] = true
	}
	for _, id := range opts.skipMsgIDs {
		if id = strings.TrimSpace(id); id != "" {
			skipSet[id] = true
		}
	}

	var filtered []feishuGroupCtxItem
	fromThread := false
	if threadID != "" {
		items, permErr, err := f.listFeishuContainerMessages(reqCtx, client, "thread", threadID, 0)
		if err != nil {
			if permErr {
				log.Printf("feishu-ws: group thread context unavailable for thread=%s (%v; enable optional scope im:message.group_msg to attach recent group history)", maskIdentifier(threadID), err)
				return ""
			}
			log.Printf("feishu-ws: fetch group thread context thread=%s failed (falling back to chat): %v", maskIdentifier(threadID), err)
		} else {
			filtered = f.filterGroupContextItems(items, skipSet, opts.triggerCreateTS)
			if len(filtered) > 0 {
				fromThread = true
			}
		}
	}
	if !fromThread && reqCtx.Err() == nil && chatID != "" {
		var endTimeSec int64
		if opts.triggerCreateTS > 0 {
			endTimeSec = opts.triggerCreateTS/1000 + 1
		}
		items, permErr, err := f.listFeishuContainerMessages(reqCtx, client, "chat", chatID, endTimeSec)
		if err != nil {
			if permErr {
				log.Printf("feishu-ws: group recent context unavailable for chat=%s (%v; enable optional scope im:message.group_msg to attach recent group history)", maskIdentifier(chatID), err)
			} else {
				log.Printf("feishu-ws: fetch group recent context chat=%s failed (degrading): %v", maskIdentifier(chatID), err)
			}
			return ""
		}
		filtered = f.filterGroupContextItems(items, skipSet, opts.triggerCreateTS)
	}

	// If this is a multi-hop reply chain whose root message scrolled past the
	// recent window (and wasn't already expanded as the quoted parent), recover
	// the root message within the same short timeout budget.
	var rootItem *feishuGroupCtxItem
	if rootID != "" && !skipSet[rootID] && !hasGroupCtxItem(filtered, rootID) && reqCtx.Err() == nil {
		if rootItems, err := f.fetchMessageItems(reqCtx, client, rootID); err == nil && len(rootItems) > 0 {
			if rmsg := findFeishuMessageItem(rootItems, rootID); rmsg != nil && (rmsg.Deleted == nil || !*rmsg.Deleted) {
				rChatID := strings.TrimSpace(deref(rmsg.ChatId))
				if rChatID == "" || chatID == "" || rChatID == chatID {
					ts := normalizeFeishuEpochMillis(parseFeishuCreateTime(rmsg.CreateTime))
					if opts.triggerCreateTS <= 0 || ts <= opts.triggerCreateTS {
						if body := f.extractGroupContextBody(rmsg); body != "" {
							rootItem = &feishuGroupCtxItem{
								id:   rootID,
								msg:  rmsg,
								body: clipRunes(body, feishuGroupCtxMsgMaxRunes),
								ts:   ts,
							}
						}
					}
				}
			}
		}
	}

	if rootItem != nil {
		keepRecent := feishuGroupCtxMaxMessages - 1
		if keepRecent < 0 {
			keepRecent = 0
		}
		if len(filtered) > keepRecent {
			filtered = filtered[len(filtered)-keepRecent:]
		}
		filtered = append([]feishuGroupCtxItem{*rootItem}, filtered...)
		slices.SortStableFunc(filtered, func(a, b feishuGroupCtxItem) int {
			if a.ts <= 0 || b.ts <= 0 || a.ts == b.ts {
				return 0
			}
			if a.ts < b.ts {
				return -1
			}
			return 1
		})
	} else if len(filtered) > feishuGroupCtxMaxMessages {
		filtered = filtered[len(filtered)-feishuGroupCtxMaxMessages:]
	}

	if len(filtered) == 0 {
		return ""
	}

	formatted := make([]string, 0, len(filtered))
	for _, it := range filtered {
		sender := f.resolveGroupContextSender(reqCtx, client, it.msg.Sender)
		prefix := sender
		if hhmm := formatGroupContextTime(it.ts); hhmm != "" {
			prefix = "[" + hhmm + "] " + sender
		}
		lines := appendFormattedSenderLines(nil, "", prefix, it.body)
		if len(lines) > 0 {
			formatted = append(formatted, strings.Join(lines, "\n"))
		}
	}
	if len(formatted) == 0 {
		return ""
	}

	const header = "[群聊最近上下文]"
	headerRunes := len([]rune(header))
	maxTotal := feishuGroupCtxTotalMaxRunes
	if maxTotal <= headerRunes+10 {
		maxTotal = 1800
	}

	// Keep the most recent entries that fit within feishuGroupCtxTotalMaxRunes.
	var keptRev []string
	used := headerRunes
	for i := len(formatted) - 1; i >= 0; i-- {
		entry := formatted[i]
		need := 1 + len([]rune(entry)) // leading '\n' + entry
		if used+need > maxTotal {
			if len(keptRev) == 0 {
				avail := maxTotal - used - 1
				if avail > 0 {
					keptRev = append(keptRev, clipRunes(entry, avail))
				}
			}
			break
		}
		keptRev = append(keptRev, entry)
		used += need
	}
	if len(keptRev) == 0 {
		return ""
	}
	slices.Reverse(keptRev)
	return header + "\n" + strings.Join(keptRev, "\n")
}

type feishuSubImageStatus int

const (
	feishuSubImgSaved feishuSubImageStatus = iota
	feishuSubImgFailed
	feishuSubImgOmitted
	feishuSubImgDuplicate
)

type feishuMergeForwardState struct {
	totalCtx       context.Context
	client         *larksdk.Client
	visited        map[string]bool
	seenImages     map[string]bool
	seenFiles      map[string]bool
	selfOpenID     string
	unknownSenders map[string]string
	unknownSeq     int
	msgCount       int
	truncatedMsgs  int
	maxMessages    int
	maxImages      int
	imgAttempted   int
	maxBytes       int64
	imgTimeout     time.Duration
	maxFiles       int
	fileAttempted  int
	maxFileBytes   int64
	fileTimeout    time.Duration
	attachments    []string
	savedImages    int
	failedImages   int
	omittedImages  int
	savedFiles     int
	failedFiles    int
	omittedFiles   int
}

func formatUnknownMemberLabel(idx int) string {
	if idx < 0 {
		idx = 0
	}
	var letters []byte
	for n := idx; ; n = n/26 - 1 {
		letters = append(letters, byte('A'+(n%26)))
		if n < 26 {
			break
		}
	}
	for i, j := 0, len(letters)-1; i < j; i, j = i+1, j-1 {
		letters[i], letters[j] = letters[j], letters[i]
	}
	return "成员 " + string(letters)
}

func (st *feishuMergeForwardState) unknownMemberLabel(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "未知用户"
	}
	if st == nil {
		return maskIdentifier(id)
	}
	if st.unknownSenders == nil {
		st.unknownSenders = map[string]string{}
	}
	if label, ok := st.unknownSenders[id]; ok {
		return label
	}
	label := formatUnknownMemberLabel(st.unknownSeq)
	st.unknownSeq++
	st.unknownSenders[id] = label
	return label
}

func (st *feishuMergeForwardState) downloadSubImage(f *FeishuAdapter, subMsgID, imageKey string, optional bool, ancestorIDs []string) feishuSubImageStatus {
	subMsgID = strings.TrimSpace(subMsgID)
	imageKey = strings.TrimSpace(imageKey)
	if imageKey == "" {
		return feishuSubImgFailed
	}
	dedupKey := subMsgID + "\x00" + imageKey
	if st.seenImages[dedupKey] {
		return feishuSubImgDuplicate
	}
	st.seenImages[dedupKey] = true

	if st.imgAttempted >= st.maxImages {
		if !optional {
			st.omittedImages++
		}
		return feishuSubImgOmitted
	}
	st.imgAttempted++
	if st.totalCtx.Err() != nil {
		if !optional {
			st.failedImages++
		}
		return feishuSubImgFailed
	}

	var saved string
	var err error
	if subMsgID != "" {
		saved, err = f.downloadImageWithLimit(st.totalCtx, st.client, subMsgID, imageKey, st.maxBytes, st.imgTimeout)
	}
	// Cross-chat forwarded or rich-text sub-messages in merge_forward may return
	// code=234003 ("File not in msg") or cross-chat access errors on childID;
	// fall back to enclosing merge_forward container message_id(s), and finally
	// im/v1/images/:image_key for app-owned images.
	if (err != nil || saved == "") && (subMsgID == "" || shouldFallbackMergeForwardResource(err)) {
		tried := map[string]bool{}
		if subMsgID != "" {
			tried[subMsgID] = true
		}
		for _, outerID := range ancestorIDs {
			outerID = strings.TrimSpace(outerID)
			if outerID == "" || tried[outerID] || st.totalCtx.Err() != nil {
				continue
			}
			tried[outerID] = true
			if fbSaved, fbErr := f.downloadImageWithLimit(st.totalCtx, st.client, outerID, imageKey, st.maxBytes, st.imgTimeout); fbErr == nil && fbSaved != "" {
				saved, err = fbSaved, nil
				break
			} else if fbErr != nil {
				err = fbErr
			}
		}
		if (err != nil || saved == "") && st.totalCtx.Err() == nil {
			if fbSaved, fbErr := f.downloadImageByKeyWithLimit(st.totalCtx, st.client, imageKey, st.maxBytes, st.imgTimeout); fbErr == nil && fbSaved != "" {
				saved, err = fbSaved, nil
			}
		}
	}
	if err != nil || saved == "" {
		if !optional {
			st.failedImages++
			log.Printf("feishu-ws: download merge_forward image %s/%s failed: %v", subMsgID, imageKey, err)
		}
		return feishuSubImgFailed
	}
	st.attachments = append(st.attachments, saved)
	st.savedImages++
	return feishuSubImgSaved
}

func (st *feishuMergeForwardState) downloadSubFile(f *FeishuAdapter, subMsgID, fileKey, fileName string, ancestorIDs []string) feishuSubImageStatus {
	subMsgID = strings.TrimSpace(subMsgID)
	fileKey = strings.TrimSpace(fileKey)
	if fileKey == "" {
		return feishuSubImgFailed
	}
	dedupKey := subMsgID + "\x00" + fileKey
	if st.seenFiles[dedupKey] {
		return feishuSubImgDuplicate
	}
	st.seenFiles[dedupKey] = true

	if st.fileAttempted >= st.maxFiles {
		st.omittedFiles++
		return feishuSubImgOmitted
	}
	st.fileAttempted++
	if st.totalCtx.Err() != nil {
		st.failedFiles++
		return feishuSubImgFailed
	}

	var saved string
	var err error
	if subMsgID != "" {
		saved, err = f.downloadFileWithLimit(st.totalCtx, st.client, subMsgID, fileKey, fileName, st.maxFileBytes, st.fileTimeout)
	}
	if (err != nil || saved == "") && (subMsgID == "" || shouldFallbackMergeForwardResource(err)) {
		tried := map[string]bool{}
		if subMsgID != "" {
			tried[subMsgID] = true
		}
		for _, outerID := range ancestorIDs {
			outerID = strings.TrimSpace(outerID)
			if outerID == "" || tried[outerID] || st.totalCtx.Err() != nil {
				continue
			}
			tried[outerID] = true
			if fbSaved, fbErr := f.downloadFileWithLimit(st.totalCtx, st.client, outerID, fileKey, fileName, st.maxFileBytes, st.fileTimeout); fbErr == nil && fbSaved != "" {
				saved, err = fbSaved, nil
				break
			} else if fbErr != nil {
				err = fbErr
			}
		}
	}
	if err != nil || saved == "" {
		st.failedFiles++
		log.Printf("feishu-ws: download merge_forward file %s/%s failed: %v", subMsgID, fileKey, err)
		return feishuSubImgFailed
	}
	st.attachments = append(st.attachments, saved)
	st.savedFiles++
	return feishuSubImgSaved
}

func parseFeishuCreateTime(raw *string) int64 {
	if raw == nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(*raw), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func buildMergeForwardChildren(rootID string, items []*larkim.Message) map[string][]*larkim.Message {
	byID := make(map[string]*larkim.Message, len(items))
	for _, it := range items {
		if it == nil {
			continue
		}
		if id := strings.TrimSpace(deref(it.MessageId)); id != "" {
			byID[id] = it
		}
	}
	children := make(map[string][]*larkim.Message)
	for _, it := range items {
		if it == nil {
			continue
		}
		id := strings.TrimSpace(deref(it.MessageId))
		if id == rootID {
			continue
		}
		upper := strings.TrimSpace(deref(it.UpperMessageId))
		if upper == "" || (upper != rootID && byID[upper] == nil) {
			upper = rootID
		}
		children[upper] = append(children[upper], it)
	}
	for k := range children {
		slices.SortStableFunc(children[k], func(a, b *larkim.Message) int {
			ta, tb := parseFeishuCreateTime(a.CreateTime), parseFeishuCreateTime(b.CreateTime)
			switch {
			case ta < tb:
				return -1
			case ta > tb:
				return 1
			default:
				return 0
			}
		})
	}
	return children
}

func (f *FeishuAdapter) isMergeForwardSelf(openID, inboundSenderOpenID string) bool {
	openID = strings.TrimSpace(openID)
	if openID == "" {
		return false
	}
	f.mu.RLock()
	allow := slices.Clone(f.activeCfg.AllowOpenIDs)
	f.mu.RUnlock()
	if len(allow) == 0 {
		return false
	}
	inboundSenderOpenID = strings.TrimSpace(inboundSenderOpenID)
	if inboundSenderOpenID != "" && slices.Contains(allow, inboundSenderOpenID) {
		return openID == inboundSenderOpenID
	}
	return len(allow) == 1 && allow[0] == openID
}

func (f *FeishuAdapter) resolveMergeForwardSender(st *feishuMergeForwardState, sender *larkim.Sender) string {
	if sender == nil {
		return "未知用户"
	}
	if name := strings.TrimSpace(deref(sender.SenderName)); name != "" {
		return name
	}
	if sender.SenderI18nNames != nil {
		for _, cand := range []*string{sender.SenderI18nNames.ZhCn, sender.SenderI18nNames.EnUs, sender.SenderI18nNames.JaJp} {
			if name := strings.TrimSpace(deref(cand)); name != "" {
				return name
			}
		}
	}
	id := strings.TrimSpace(deref(sender.Id))
	senderType := strings.ToLower(strings.TrimSpace(deref(sender.SenderType)))
	idType := strings.ToLower(strings.TrimSpace(deref(sender.IdType)))
	if senderType == "app" || senderType == "bot" {
		f.mu.RLock()
		botID := f.botOpenID
		botName := f.botName
		f.mu.RUnlock()
		openBotID := strings.TrimSpace(deref(sender.OpenBotId))
		if botName != "" && ((openBotID != "" && openBotID == botID) || (id != "" && id == botID)) {
			return botName
		}
		if id != "" {
			return "机器人(" + maskIdentifier(id) + ")"
		}
		return "机器人"
	}
	if id == "" {
		if senderType == "anonymous" {
			return "匿名用户"
		}
		return "未知用户"
	}
	var ctx context.Context
	var client *larksdk.Client
	var selfOpenID string
	if st != nil {
		ctx = st.totalCtx
		client = st.client
		selfOpenID = st.selfOpenID
	}
	if f.isMergeForwardSelf(id, selfOpenID) {
		return "你"
	}
	if idType == "" || idType == "open_id" || strings.HasPrefix(id, "ou_") {
		if name := f.resolveSenderName(ctx, client, id); name != "" {
			return name
		}
	}
	return st.unknownMemberLabel(id)
}

func formatSubPostImageNote(saved, failed, omitted int) string {
	var notes []string
	if saved > 0 {
		notes = append(notes, fmt.Sprintf("含 %d 张图片", saved))
	}
	if failed > 0 {
		notes = append(notes, fmt.Sprintf("%d 张图片下载失败", failed))
	}
	if omitted > 0 {
		notes = append(notes, fmt.Sprintf("另略去 %d 张图片", omitted))
	}
	if len(notes) == 0 {
		return ""
	}
	return "（" + strings.Join(notes, "，") + "）"
}

func formatImageOnlyPlaceholder(saved, failed, omitted int) string {
	switch {
	case saved > 0 && failed > 0 && omitted > 0:
		return fmt.Sprintf("[图片（已保存 %d 张，%d 张下载失败，另略去 %d 张）]", saved, failed, omitted)
	case saved > 0 && failed > 0:
		return fmt.Sprintf("[图片（已保存 %d 张，%d 张下载失败）]", saved, failed)
	case saved > 0 && omitted > 0:
		return fmt.Sprintf("[图片（已保存前 %d 张，另略去 %d 张）]", saved, omitted)
	case saved > 1:
		return fmt.Sprintf("[图片（%d 张）]", saved)
	case saved == 1:
		return "[图片]"
	case failed > 1:
		return fmt.Sprintf("[图片（%d 张下载失败）]", failed)
	case failed == 1:
		return "[图片（下载失败）]"
	case omitted > 0:
		return "[图片（超出上限已略去）]"
	default:
		return "[图片]"
	}
}

func appendFormattedSenderLines(lines []string, indent, sender, body string) []string {
	body = strings.TrimSpace(body)
	if body == "" {
		return lines
	}
	parts := strings.Split(body, "\n")
	lines = append(lines, fmt.Sprintf("%s%s：%s", indent, sender, parts[0]))
	for _, p := range parts[1:] {
		lines = append(lines, fmt.Sprintf("%s  %s", indent, p))
	}
	return lines
}

func (f *FeishuAdapter) renderMergeForwardChildren(st *feishuMergeForwardState, parentID string, children map[string][]*larkim.Message, depth int, ancestors []string) []string {
	if parentID != "" {
		st.visited[parentID] = true
	}
	kids := children[parentID]
	if len(kids) == 0 {
		return nil
	}
	nextAncestors := make([]string, 0, len(ancestors)+1)
	if parentID != "" {
		nextAncestors = append(nextAncestors, parentID)
	}
	nextAncestors = append(nextAncestors, ancestors...)

	indent := strings.Repeat("  ", depth)
	var lines []string
	for _, child := range kids {
		if child == nil {
			continue
		}
		if st.msgCount >= st.maxMessages {
			st.truncatedMsgs++
			continue
		}
		st.msgCount++

		sender := f.resolveMergeForwardSender(st, child.Sender)
		childID := strings.TrimSpace(deref(child.MessageId))
		childType := strings.ToLower(strings.TrimSpace(deref(child.MsgType)))
		rawContent := ""
		if child.Body != nil {
			rawContent = deref(child.Body.Content)
		}

		if child.Deleted != nil && *child.Deleted {
			lines = appendFormattedSenderLines(lines, indent, sender, "[原消息已撤回]")
			continue
		}

		switch childType {
		case "text":
			var body struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal([]byte(rawContent), &body); err != nil {
				lines = appendFormattedSenderLines(lines, indent, sender, "[飞书 text 消息]")
				continue
			}
			txt := cleanFeishuInboundHTML(replaceFeishuMessageMentions(body.Text, child.Mentions))
			if txt == "" {
				continue
			}
			lines = appendFormattedSenderLines(lines, indent, sender, txt)

		case "image":
			var body struct {
				ImageKey string `json:"image_key"`
			}
			if err := json.Unmarshal([]byte(rawContent), &body); err != nil || strings.TrimSpace(body.ImageKey) == "" {
				lines = appendFormattedSenderLines(lines, indent, sender, "[图片]")
				continue
			}
			switch st.downloadSubImage(f, childID, body.ImageKey, false, nextAncestors) {
			case feishuSubImgSaved, feishuSubImgDuplicate:
				lines = appendFormattedSenderLines(lines, indent, sender, "[图片]")
			case feishuSubImgOmitted:
				lines = appendFormattedSenderLines(lines, indent, sender, "[图片（超出上限已略去）]")
			default:
				lines = appendFormattedSenderLines(lines, indent, sender, "[图片（下载失败）]")
			}

		case "post":
			txt, keys := parseFeishuPostContent(rawContent)
			txt = cleanFeishuInboundHTML(replaceFeishuMessageMentions(txt, child.Mentions))
			var saved, failed, omitted int
			for _, k := range dedupNonEmpty(keys) {
				switch st.downloadSubImage(f, childID, k, false, nextAncestors) {
				case feishuSubImgSaved:
					saved++
				case feishuSubImgFailed:
					failed++
				case feishuSubImgOmitted:
					omitted++
				}
			}
			if txt == "" {
				if saved+failed+omitted > 0 {
					lines = appendFormattedSenderLines(lines, indent, sender, formatImageOnlyPlaceholder(saved, failed, omitted))
				}
				continue
			}
			if note := formatSubPostImageNote(saved, failed, omitted); note != "" {
				txt += note
			}
			lines = appendFormattedSenderLines(lines, indent, sender, txt)

		case "interactive":
			if ownText, ok := f.lookupOwnQuotedCard(childID); ok {
				lines = appendFormattedSenderLines(lines, indent, sender, ownText)
				continue
			}
			txt, keys := parseFeishuInteractiveContent(rawContent)
			txt = cleanFeishuInboundHTML(replaceFeishuMessageMentions(txt, child.Mentions))
			saved := 0
			for _, k := range dedupNonEmpty(keys) {
				if st.downloadSubImage(f, childID, k, true, nextAncestors) == feishuSubImgSaved {
					saved++
				}
			}
			if txt == "" {
				if saved > 0 {
					lines = appendFormattedSenderLines(lines, indent, sender, formatImageOnlyPlaceholder(saved, 0, 0))
				} else {
					lines = appendFormattedSenderLines(lines, indent, sender, "[飞书卡片消息]")
				}
				continue
			}
			if saved > 0 {
				txt += fmt.Sprintf("（含 %d 张图片）", saved)
			}
			lines = appendFormattedSenderLines(lines, indent, sender, txt)

		case "file":
			var body struct {
				FileKey  string `json:"file_key"`
				FileName string `json:"file_name"`
			}
			_ = json.Unmarshal([]byte(rawContent), &body)
			fileName := strings.TrimSpace(body.FileName)
			fileKey := strings.TrimSpace(body.FileKey)
			label := "[飞书 file 消息]"
			if fileName != "" {
				label = fmt.Sprintf("[飞书文件：%s]", fileName)
			}
			if fileKey == "" {
				lines = appendFormattedSenderLines(lines, indent, sender, label)
				continue
			}
			switch st.downloadSubFile(f, childID, fileKey, fileName, nextAncestors) {
			case feishuSubImgSaved, feishuSubImgDuplicate:
				lines = appendFormattedSenderLines(lines, indent, sender, label)
			case feishuSubImgOmitted:
				if fileName != "" {
					lines = appendFormattedSenderLines(lines, indent, sender, fmt.Sprintf("[飞书文件：%s（超出上限已略去）]", fileName))
				} else {
					lines = appendFormattedSenderLines(lines, indent, sender, "[飞书文件（超出上限已略去）]")
				}
			default:
				if fileName != "" {
					lines = appendFormattedSenderLines(lines, indent, sender, fmt.Sprintf("[飞书文件：%s（下载失败）]", fileName))
				} else {
					lines = appendFormattedSenderLines(lines, indent, sender, "[飞书文件（下载失败）]")
				}
			}

		case "merge_forward":
			if childID != "" && st.visited[childID] {
				lines = appendFormattedSenderLines(lines, indent, sender, "[循环引用合并转发已跳过]")
				continue
			}
			if depth+1 >= feishuMergeForwardMaxDepth {
				lines = appendFormattedSenderLines(lines, indent, sender, "[嵌套合并转发已达展开深度上限]")
				continue
			}
			var subLines []string
			if childID != "" && len(children[childID]) > 0 {
				subLines = f.renderMergeForwardChildren(st, childID, children, depth+1, nextAncestors)
			} else if childID != "" && st.client != nil && st.totalCtx.Err() == nil {
				if subItems, err := f.fetchMessageItems(st.totalCtx, st.client, childID); err == nil && len(subItems) > 0 {
					subChildren := buildMergeForwardChildren(childID, subItems)
					subLines = f.renderMergeForwardChildren(st, childID, subChildren, depth+1, nextAncestors)
				}
			}
			if len(subLines) > 0 {
				lines = append(lines, fmt.Sprintf("%s%s：[合并转发]", indent, sender))
				lines = append(lines, subLines...)
			} else {
				lines = appendFormattedSenderLines(lines, indent, sender, "[合并转发消息]")
			}

		default:
			if childType != "" {
				lines = appendFormattedSenderLines(lines, indent, sender, fmt.Sprintf("[飞书 %s 消息]", childType))
			}
		}
	}
	return lines
}

type feishuMergeForwardResult struct {
	text          string
	attachments   []string
	savedImages   int
	failedImages  int
	omittedImages int
	savedFiles    int
	failedFiles   int
	omittedFiles  int
}

func (f *FeishuAdapter) expandMergeForward(totalCtx context.Context, client *larksdk.Client, rootID string, items []*larkim.Message, maxImages int) (text string, paths []string, failedImages, omittedImages int) {
	res := f.expandMergeForwardWithSender(totalCtx, client, rootID, items, maxImages, "")
	return res.text, res.attachments, res.failedImages, res.omittedImages
}

func (f *FeishuAdapter) expandMergeForwardWithSender(totalCtx context.Context, client *larksdk.Client, rootID string, items []*larkim.Message, maxImages int, selfOpenID string) feishuMergeForwardResult {
	if len(items) == 0 {
		return feishuMergeForwardResult{}
	}
	if maxImages <= 0 {
		maxImages = feishuMergeForwardMaxImages
		if maxImages <= 0 {
			maxImages = 8
		}
	}
	maxBytes := feishuQuoteMaxImageBytes
	if maxBytes <= 0 {
		maxBytes = 20 << 20
	}
	imgTimeout := feishuQuoteImageTimeout
	if imgTimeout <= 0 {
		imgTimeout = 15 * time.Second
	}
	maxFiles := feishuMergeForwardMaxFiles
	if maxFiles <= 0 {
		maxFiles = 6
	}
	maxFileBytes := feishuMaxFileBytes
	if maxFileBytes <= 0 {
		maxFileBytes = maxUpload
	}
	fileTimeout := feishuFileTimeout
	if fileTimeout <= 0 {
		fileTimeout = 25 * time.Second
	}
	st := &feishuMergeForwardState{
		totalCtx:       totalCtx,
		client:         client,
		visited:        map[string]bool{},
		seenImages:     map[string]bool{},
		seenFiles:      map[string]bool{},
		selfOpenID:     strings.TrimSpace(selfOpenID),
		unknownSenders: map[string]string{},
		maxMessages:    feishuMergeForwardMaxMessages,
		maxImages:      maxImages,
		maxBytes:       maxBytes,
		imgTimeout:     imgTimeout,
		maxFiles:       maxFiles,
		maxFileBytes:   maxFileBytes,
		fileTimeout:    fileTimeout,
	}
	children := buildMergeForwardChildren(rootID, items)
	lines := f.renderMergeForwardChildren(st, rootID, children, 0, nil)
	res := feishuMergeForwardResult{
		attachments:   dedupNonEmpty(st.attachments),
		savedImages:   st.savedImages,
		failedImages:  st.failedImages,
		omittedImages: st.omittedImages,
		savedFiles:    st.savedFiles,
		failedFiles:   st.failedFiles,
		omittedFiles:  st.omittedFiles,
	}
	if len(lines) == 0 {
		return res
	}
	if st.truncatedMsgs > 0 {
		lines = append(lines, fmt.Sprintf("…（已省略后续 %d 条子消息）", st.truncatedMsgs))
	}
	res.text = "[合并转发]\n" + strings.Join(lines, "\n")
	return res
}

func (f *FeishuAdapter) fetchMergeForward(ctx context.Context, client *larksdk.Client, messageID string) (string, []string, error) {
	return f.fetchMergeForwardWithSender(ctx, client, messageID, "")
}

func (f *FeishuAdapter) fetchMergeForwardWithSender(ctx context.Context, client *larksdk.Client, messageID, selfOpenID string) (string, []string, error) {
	if client == nil || strings.TrimSpace(messageID) == "" {
		return "", nil, nil
	}
	totalTimeout := feishuQuoteTotalTimeout
	if totalTimeout <= 0 {
		totalTimeout = 25 * time.Second
	}
	totalCtx, totalCancel := context.WithTimeout(ctx, totalTimeout)
	defer totalCancel()

	items, err := f.fetchMessageItems(totalCtx, client, messageID)
	if err != nil {
		return "", nil, err
	}
	res := f.expandMergeForwardWithSender(totalCtx, client, messageID, items, feishuMergeForwardMaxImages, selfOpenID)
	text := res.text
	if text != "" {
		text = clip(text, feishuMergeForwardMaxRunes)
	}
	return text, res.attachments, nil
}

func findFeishuMessageItem(items []*larkim.Message, targetID string) *larkim.Message {
	var item *larkim.Message
	for _, cand := range items {
		if cand == nil {
			continue
		}
		if strings.TrimSpace(deref(cand.MessageId)) == targetID {
			return cand
		}
		if item == nil {
			item = cand
		}
	}
	return item
}

func (f *FeishuAdapter) fetchQuotedParent(ctx context.Context, client *larksdk.Client, parentID string) *feishuQuotedParent {
	return f.fetchQuotedParentWithSender(ctx, client, parentID, "")
}

func (f *FeishuAdapter) fetchQuotedParentWithSender(ctx context.Context, client *larksdk.Client, parentID, selfOpenID string) *feishuQuotedParent {
	if parentID == "" {
		return nil
	}
	// Feishu im.v1.message.get downgrades Card JSON 2.0 into a client-upgrade
	// placeholder plus a non-downloadable system icon. Resolve Collie's own
	// outbound cards directly from local history/cache first so quotes carry
	// the full original text without bogus image download failures.
	if ownText, ok := f.lookupOwnQuotedCard(parentID); ok {
		return &feishuQuotedParent{text: ownText}
	}
	if client == nil {
		return nil
	}
	totalTimeout := feishuQuoteTotalTimeout
	if totalTimeout <= 0 {
		totalTimeout = 25 * time.Second
	}
	totalCtx, totalCancel := context.WithTimeout(ctx, totalTimeout)
	defer totalCancel()

	items, err := f.fetchMessageItems(totalCtx, client, parentID)
	if err != nil {
		log.Printf("feishu-ws: fetch quoted parent %s failed: %v", parentID, err)
		return nil
	}
	if len(items) == 0 {
		return nil
	}
	return f.buildQuotedParentFromItems(totalCtx, client, parentID, items, selfOpenID)
}

func (f *FeishuAdapter) buildQuotedParentFromItems(totalCtx context.Context, client *larksdk.Client, parentID string, items []*larkim.Message, selfOpenID string) *feishuQuotedParent {
	item := findFeishuMessageItem(items, parentID)
	if item == nil {
		return nil
	}
	if item.Deleted != nil && *item.Deleted {
		return &feishuQuotedParent{text: "[原消息已撤回]"}
	}

	parentType := strings.ToLower(strings.TrimSpace(deref(item.MsgType)))
	isInteractive := parentType == "interactive"
	rawContent := ""
	if item.Body != nil {
		rawContent = deref(item.Body.Content)
	}

	maxImgs := feishuQuoteMaxImages
	if maxImgs <= 0 {
		maxImgs = 4
	}
	if parentType == "merge_forward" {
		mfMaxImgs := feishuMergeForwardMaxImages
		if mfMaxImgs <= 0 {
			mfMaxImgs = maxImgs
		}
		res := f.expandMergeForwardWithSender(totalCtx, client, parentID, items, mfMaxImgs, selfOpenID)
		text := res.text
		if strings.TrimSpace(text) == "" && len(res.attachments) == 0 {
			text = "[飞书 merge_forward 消息]"
		}
		return &feishuQuotedParent{
			text:          text,
			attachments:   res.attachments,
			savedImages:   res.savedImages,
			failedImages:  res.failedImages,
			omittedImages: res.omittedImages,
			savedFiles:    res.savedFiles,
			failedFiles:   res.failedFiles,
			omittedFiles:  res.omittedFiles,
			maxRunes:      feishuMergeForwardQuoteMaxRune,
		}
	}

	q := &feishuQuotedParent{}
	var imgKeys []string
	switch parentType {
	case "text":
		var body struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(rawContent), &body); err != nil {
			log.Printf("feishu-ws: decode quoted text %s: %v", parentID, err)
			return nil
		}
		q.text = cleanFeishuInboundHTML(replaceFeishuMessageMentions(body.Text, item.Mentions))
	case "image":
		var body struct {
			ImageKey string `json:"image_key"`
		}
		if err := json.Unmarshal([]byte(rawContent), &body); err != nil || strings.TrimSpace(body.ImageKey) == "" {
			q.text = "[飞书图片]"
		} else {
			imgKeys = append(imgKeys, strings.TrimSpace(body.ImageKey))
		}
	case "post":
		text, keys := parseFeishuPostContent(rawContent)
		q.text = cleanFeishuInboundHTML(replaceFeishuMessageMentions(text, item.Mentions))
		imgKeys = append(imgKeys, keys...)
	case "interactive":
		text, keys := parseFeishuInteractiveContent(rawContent)
		q.text = cleanFeishuInboundHTML(replaceFeishuMessageMentions(text, item.Mentions))
		imgKeys = append(imgKeys, keys...)
		if q.text == "" && len(imgKeys) == 0 {
			q.text = "[飞书卡片消息]"
		}
	case "file":
		var body struct {
			FileKey  string `json:"file_key"`
			FileName string `json:"file_name"`
		}
		_ = json.Unmarshal([]byte(rawContent), &body)
		fileName := strings.TrimSpace(body.FileName)
		fileKey := strings.TrimSpace(body.FileKey)
		if fileName != "" {
			q.text = fmt.Sprintf("[飞书文件：%s]", fileName)
		} else {
			q.text = "[飞书 file 消息]"
		}
		if fileKey != "" && totalCtx.Err() == nil {
			maxFileBytes := feishuMaxFileBytes
			if maxFileBytes <= 0 {
				maxFileBytes = maxUpload
			}
			fileTimeout := feishuFileTimeout
			if fileTimeout <= 0 {
				fileTimeout = 25 * time.Second
			}
			saved, derr := f.downloadFileWithLimit(totalCtx, client, parentID, fileKey, fileName, maxFileBytes, fileTimeout)
			if derr != nil || saved == "" {
				q.failedFiles++
				log.Printf("feishu-ws: download quoted file %s/%s failed: %v", parentID, fileKey, derr)
			} else {
				q.attachments = append(q.attachments, saved)
				q.savedFiles++
			}
		}
	default:
		if parentType != "" {
			q.text = fmt.Sprintf("[飞书 %s 消息]", parentType)
		}
	}

	imgKeys = dedupNonEmpty(imgKeys)
	if len(imgKeys) > maxImgs {
		q.omittedImages = len(imgKeys) - maxImgs
		imgKeys = imgKeys[:maxImgs]
	}

	maxBytes := feishuQuoteMaxImageBytes
	if maxBytes <= 0 {
		maxBytes = 20 << 20
	}
	imgTimeout := feishuQuoteImageTimeout
	if imgTimeout <= 0 {
		imgTimeout = 15 * time.Second
	}
	for _, key := range imgKeys {
		if totalCtx.Err() != nil {
			if !isInteractive {
				q.failedImages++
			}
			log.Printf("feishu-ws: quoted image download budget exceeded for parent %s", parentID)
			continue
		}
		saved, derr := f.downloadImageWithLimit(totalCtx, client, parentID, key, maxBytes, imgTimeout)
		if derr != nil || saved == "" {
			// Card-embedded images (e.g. icons/illustrations uploaded via image.create)
			// are not message attachment resources; im.v1.messageResource.get rejects
			// them with code=14005/234001. Do not report false download errors for them.
			if !isInteractive {
				q.failedImages++
				log.Printf("feishu-ws: download quoted image %s/%s failed: %v", parentID, key, derr)
			}
			continue
		}
		q.attachments = append(q.attachments, saved)
		q.savedImages++
	}
	if isInteractive && strings.TrimSpace(q.text) == "" && len(q.attachments) == 0 {
		q.text = "[飞书卡片消息]"
	}

	if strings.TrimSpace(q.text) == "" && len(q.attachments) == 0 && q.failedImages == 0 && q.failedFiles == 0 {
		return nil
	}
	return q
}

func formatQuotedParentBlock(q *feishuQuotedParent) string {
	if q == nil {
		return ""
	}
	text := strings.TrimSpace(q.text)
	maxRunes := q.maxRunes
	if maxRunes <= 0 {
		maxRunes = feishuQuoteMaxRunes
	}
	if text != "" {
		text = clip(text, maxRunes)
	}
	imgCount := q.savedImages
	fileCount := q.savedFiles
	if imgCount == 0 && fileCount == 0 && len(q.attachments) > 0 {
		imgCount = len(q.attachments)
	}
	if text == "" {
		switch {
		case imgCount > 0 && q.omittedImages > 0 && q.failedImages > 0:
			return fmt.Sprintf("[引用图片（已保存 %d 张，%d 张下载失败，另略去 %d 张）]", imgCount, q.failedImages, q.omittedImages)
		case imgCount > 0 && q.omittedImages > 0:
			return fmt.Sprintf("[引用图片（已保存前 %d 张，另略去 %d 张）]", imgCount, q.omittedImages)
		case imgCount > 0 && q.failedImages > 0:
			return fmt.Sprintf("[引用图片（已保存 %d 张，%d 张下载失败）]", imgCount, q.failedImages)
		case imgCount > 0:
			// Clean image attachments speak for themselves under "附件：";
			// avoid prepending a redundant "[引用图片]" banner line.
			return ""
		case q.failedImages > 0:
			return "[引用图片（下载失败）]"
		default:
			return ""
		}
	}

	var notes []string
	if imgCount > 0 {
		notes = append(notes, fmt.Sprintf("含 %d 张图片", imgCount))
	}
	if q.failedImages > 0 {
		notes = append(notes, fmt.Sprintf("%d 张图片下载失败", q.failedImages))
	}
	if q.omittedImages > 0 {
		notes = append(notes, fmt.Sprintf("另略去 %d 张", q.omittedImages))
	}
	if fileCount > 0 {
		notes = append(notes, fmt.Sprintf("含 %d 个文件", fileCount))
	}
	if q.failedFiles > 0 {
		notes = append(notes, fmt.Sprintf("%d 个文件下载失败", q.failedFiles))
	}
	if q.omittedFiles > 0 {
		notes = append(notes, fmt.Sprintf("另略去 %d 个文件", q.omittedFiles))
	}
	header := "[引用消息]"
	if len(notes) > 0 {
		header = "[引用消息（" + strings.Join(notes, "，") + "）]"
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		lines = append(lines, "> "+line)
	}
	return header + "\n" + strings.Join(lines, "\n")
}

func composeFeishuInboundText(mainText string, mainPaths []string, quote *feishuQuotedParent) string {
	mainText = strings.TrimSpace(mainText)
	quoteBlock := formatQuotedParentBlock(quote)

	var body string
	switch {
	case quoteBlock != "" && mainText != "":
		body = quoteBlock + "\n\n" + mainText
	case quoteBlock != "":
		body = quoteBlock
	default:
		body = mainText
	}

	var paths []string
	if quote != nil {
		paths = append(paths, quote.attachments...)
	}
	paths = append(paths, mainPaths...)
	paths = dedupNonEmpty(paths)

	if len(paths) > 0 {
		if body != "" {
			return body + "\n\n附件：\n" + strings.Join(paths, "\n")
		}
		return "附件：\n" + strings.Join(paths, "\n")
	}
	return body
}

type feishuPostBody struct {
	Title   string `json:"title"`
	Content [][]struct {
		Tag      string `json:"tag"`
		Text     string `json:"text"`
		Href     string `json:"href"`
		ImageKey string `json:"image_key"`
		UserName string `json:"user_name"`
	} `json:"content"`
}

func parseFeishuPostContent(raw string) (string, []string) {
	var body feishuPostBody
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		return "", nil
	}
	// Feishu im.v1.message.get may wrap post payloads under a locale key (e.g. "zh_cn").
	if strings.TrimSpace(body.Title) == "" && len(body.Content) == 0 {
		var localized map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &localized) == nil {
			tryKeys := []string{"zh_cn", "en_us", "ja_jp"}
			for k := range localized {
				if !slices.Contains(tryKeys, k) {
					tryKeys = append(tryKeys, k)
				}
			}
			for _, k := range tryKeys {
				sub, ok := localized[k]
				if !ok || len(bytes.TrimSpace(sub)) == 0 {
					continue
				}
				var candidate feishuPostBody
				if json.Unmarshal(sub, &candidate) == nil && (strings.TrimSpace(candidate.Title) != "" || len(candidate.Content) > 0) {
					body = candidate
					break
				}
			}
		}
	}

	var lines []string
	var imgs []string
	if t := strings.TrimSpace(body.Title); t != "" {
		lines = append(lines, t)
	}
	for _, row := range body.Content {
		var parts []string
		for _, cell := range row {
			switch cell.Tag {
			case "text", "md", "code_block":
				parts = append(parts, cell.Text)
			case "at":
				if name := strings.TrimSpace(cell.UserName); name != "" {
					parts = append(parts, "@"+name)
				} else if cell.Text != "" {
					parts = append(parts, cell.Text)
				}
			case "a":
				if cell.Text != "" && cell.Href != "" {
					parts = append(parts, fmt.Sprintf("[%s](%s)", cell.Text, cell.Href))
				} else if cell.Text != "" {
					parts = append(parts, cell.Text)
				} else if cell.Href != "" {
					parts = append(parts, cell.Href)
				}
			case "img":
				if cell.ImageKey != "" {
					imgs = append(imgs, cell.ImageKey)
				}
			}
		}
		if line := strings.TrimSpace(strings.Join(parts, "")); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n"), imgs
}

func isFeishuCardDowngradePlaceholder(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	clean := strings.TrimRight(s, "。.!！ \t\r\n")
	if strings.Contains(clean, "请升级至最新版本客户端") ||
		strings.Contains(clean, "请升级至最新版客户端") ||
		strings.Contains(clean, "请升级到最新版本客户端") ||
		strings.Contains(clean, "请升级到最新版客户端") {
		return true
	}
	low := strings.ToLower(clean)
	return strings.Contains(low, "please upgrade to the latest version") &&
		(strings.Contains(low, "view") || strings.Contains(low, "content"))
}

func isLarkFooterLine(s string) bool {
	s = strings.TrimSpace(s)
	return s == larkFooterMarkdown ||
		(strings.Contains(s, collieHomepageURL) &&
			(strings.Contains(s, "你的个人 Super Agent") || strings.Contains(s, "放牧一群 Agent")))
}

// parseFeishuInteractiveContent extracts readable text and image keys from
// Feishu interactive card JSON (both im.v1.message.get downgraded format and
// Card JSON 1.0/2.0 payloads), filtering out Feishu's client-upgrade fallback
// placeholder and Collie's own homepage footer.
func parseFeishuInteractiveContent(raw string) (string, []string) {
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil || doc == nil {
		return "", nil
	}
	var titleLines []string
	var bodyLines []string
	var imgs []string
	sawDowngrade := false

	addTitle := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || isFeishuCardDowngradePlaceholder(s) || slices.Contains(titleLines, s) {
			return
		}
		titleLines = append(titleLines, s)
	}
	addBody := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || isLarkFooterLine(s) {
			return
		}
		if isFeishuCardDowngradePlaceholder(s) {
			sawDowngrade = true
			return
		}
		bodyLines = append(bodyLines, s)
	}

	if title, _ := doc["title"].(string); title != "" {
		addTitle(title)
	}
	if header, ok := doc["header"].(map[string]any); ok {
		if titleObj, ok := header["title"].(map[string]any); ok {
			if content, _ := titleObj["content"].(string); content != "" {
				addTitle(content)
			}
		}
		if subObj, ok := header["subtitle"].(map[string]any); ok {
			if content, _ := subObj["content"].(string); content != "" {
				addTitle(content)
			}
		}
	}

	var walk func(any)
	walk = func(node any) {
		switch v := node.(type) {
		case []any:
			var rowParts []string
			hasInline := false
			for _, it := range v {
				if m, ok := it.(map[string]any); ok {
					tag, _ := m["tag"].(string)
					switch tag {
					case "text":
						s, _ := m["text"].(string)
						if s == "" {
							s, _ = m["content"].(string)
						}
						if s != "" {
							if isFeishuCardDowngradePlaceholder(s) {
								sawDowngrade = true
							} else {
								rowParts = append(rowParts, s)
								hasInline = true
							}
						}
						continue
					case "md", "markdown", "lark_md":
						s, _ := m["content"].(string)
						if s == "" {
							s, _ = m["text"].(string)
						}
						if strings.TrimSpace(s) != "" {
							addBody(s)
						}
						continue
					case "at":
						if name, _ := m["user_name"].(string); strings.TrimSpace(name) != "" {
							rowParts = append(rowParts, "@"+strings.TrimSpace(name))
							hasInline = true
						} else if s, _ := m["text"].(string); s != "" {
							rowParts = append(rowParts, s)
							hasInline = true
						}
						continue
					case "a":
						txt, _ := m["text"].(string)
						href, _ := m["href"].(string)
						if txt != "" && href != "" {
							rowParts = append(rowParts, fmt.Sprintf("[%s](%s)", txt, href))
							hasInline = true
						} else if txt != "" {
							rowParts = append(rowParts, txt)
							hasInline = true
						} else if href != "" {
							rowParts = append(rowParts, href)
							hasInline = true
						}
						continue
					case "img":
						if k, _ := m["image_key"].(string); strings.TrimSpace(k) != "" {
							imgs = append(imgs, strings.TrimSpace(k))
						} else if k, _ := m["img_key"].(string); strings.TrimSpace(k) != "" {
							imgs = append(imgs, strings.TrimSpace(k))
						}
						continue
					case "button", "hr", "action":
						continue
					}
				}
				walk(it)
			}
			if hasInline {
				addBody(strings.Join(rowParts, ""))
			}
		case map[string]any:
			tag, _ := v["tag"].(string)
			switch tag {
			case "markdown", "lark_md", "md":
				s, _ := v["content"].(string)
				if s == "" {
					s, _ = v["text"].(string)
				}
				addBody(s)
			case "plain_text":
				s, _ := v["content"].(string)
				if s == "" {
					s, _ = v["text"].(string)
				}
				addBody(s)
			case "text":
				s, _ := v["text"].(string)
				if s == "" {
					s, _ = v["content"].(string)
				}
				addBody(s)
			case "img":
				if k, _ := v["image_key"].(string); strings.TrimSpace(k) != "" {
					imgs = append(imgs, strings.TrimSpace(k))
				} else if k, _ := v["img_key"].(string); strings.TrimSpace(k) != "" {
					imgs = append(imgs, strings.TrimSpace(k))
				}
			case "button", "hr", "action":
				return
			default:
				if header, ok := v["header"].(map[string]any); ok {
					if titleObj, ok := header["title"]; ok {
						walk(titleObj)
					}
				}
				if txt, ok := v["text"]; ok {
					walk(txt)
				}
				if fields, ok := v["fields"]; ok {
					walk(fields)
				}
				if cols, ok := v["columns"]; ok {
					walk(cols)
				}
				if els, ok := v["elements"]; ok {
					walk(els)
				}
			}
		}
	}

	if body, ok := doc["body"].(map[string]any); ok {
		if els, ok := body["elements"]; ok {
			walk(els)
		}
	}
	if els, ok := doc["elements"]; ok {
		walk(els)
	}
	if len(bodyLines) == 0 {
		if i18nEls, ok := doc["i18n_elements"].(map[string]any); ok {
			tryKeys := []string{"zh_cn", "en_us", "ja_jp"}
			for k := range i18nEls {
				if !slices.Contains(tryKeys, k) {
					tryKeys = append(tryKeys, k)
				}
			}
			for _, k := range tryKeys {
				if sub, ok := i18nEls[k]; ok {
					before := len(bodyLines)
					walk(sub)
					if len(bodyLines) > before {
						break
					}
				}
			}
		}
	}
	if len(bodyLines) == 0 {
		if cfg, ok := doc["config"].(map[string]any); ok {
			if sum, ok := cfg["summary"].(map[string]any); ok {
				if content, _ := sum["content"].(string); strings.TrimSpace(content) != "" && !slices.Contains(titleLines, strings.TrimSpace(content)) {
					addBody(content)
				}
			}
		}
	}

	if len(bodyLines) > 0 {
		lines := append(append([]string{}, titleLines...), bodyLines...)
		return strings.Join(lines, "\n"), imgs
	}
	if sawDowngrade {
		// Downgraded Card 2.0 fallback payloads include a system placeholder icon
		// (img_v3_...) alongside the upgrade notice; never try downloading it.
		if len(titleLines) > 0 {
			return fmt.Sprintf("[飞书卡片：%s]", strings.Join(titleLines, " · ")), nil
		}
		return "", nil
	}
	return strings.Join(titleLines, "\n"), imgs
}
