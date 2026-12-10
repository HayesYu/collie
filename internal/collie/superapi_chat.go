package collie

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

// Human <-> Collie conversation endpoints (`POST /api/super/say`,
// `POST /api/super/reply`) and prose reply-length helpers.

type superSayRequest struct {
	Text            string             `json:"text"`
	Machine         string             `json:"machine"` // where to dispatch this time, "" = the default
	Kind            string             `json:"kind"`
	Model           string             `json:"model"`
	Effort          string             `json:"effort"`
	Re              string             `json:"re"`                // a message of Collie's this answers
	ReplyTo         string             `json:"reply_to"`          // optional alias for re
	QuoteText       string             `json:"quote_text"`        // optional user-selected excerpt from the quoted entry
	Topic           string             `json:"topic"`             // optional explicit topic to preserve on the new user entry/trigger
	Pick            bool               `json:"pick"`              // true when tapping a --opt button: collapse card in-place without a user bubble
	InPlace         bool               `json:"in_place"`          // true when replying to an earlier message while scrolled up: settle under target & thread without a main-bottom bubble
	ClientMsgID     string             `json:"client_msg_id"`     // optional client idempotency token
	SourceLabel     string             `json:"source_label"`      // optional external origin badge label (e.g. "Bridge · #ops")
	SourceURL       string             `json:"source_url"`        // optional http(s):// or native app scheme:// link to the original external message
	SourceHandoff   bool               `json:"source_handoff"`    // optional hint that source_url hands off to an external app so stub tabs auto-close
	SourceContext   string             `json:"source_context"`    // optional hidden external context delivered to Router before the message (never shown in UI bubble)
	SourceChannel   string             `json:"source_channel"`    // optional external channel identifier (e.g. "feishu")
	SourceChatID    string             `json:"source_chat_id"`    // optional external chat/group ID for outbound topic anchoring
	SourceChatType  string             `json:"source_chat_type"`  // optional chat type ("p2p" | "group")
	SourceMessageID string             `json:"source_message_id"` // optional external message ID to anchor replies to
	SourceRootID    string             `json:"source_root_id"`    // optional external thread root message ID
	SourceThreadID  string             `json:"source_thread_id"`  // optional external thread/topic ID
	SourceOpenID    string             `json:"source_open_id"`    // optional sender open_id for outbound mention targeting
	ReplyTarget     *FeishuOriginInput `json:"reply_target"`      // optional structured reply-target anchor (alias for source_* anchor fields)
}

func extractFeishuOriginInput(body superSayRequest) FeishuOriginInput {
	var originIn FeishuOriginInput
	if body.ReplyTarget != nil {
		originIn = *body.ReplyTarget
	}
	if v := strings.TrimSpace(body.SourceChannel); v != "" {
		originIn.Channel = v
	}
	if v := strings.TrimSpace(body.SourceChatID); v != "" {
		originIn.ChatID = v
	}
	if v := strings.TrimSpace(body.SourceChatType); v != "" {
		originIn.ChatType = v
	}
	if v := strings.TrimSpace(body.SourceMessageID); v != "" {
		originIn.MessageID = v
	}
	if v := strings.TrimSpace(body.SourceRootID); v != "" {
		originIn.RootID = v
	}
	if v := strings.TrimSpace(body.SourceThreadID); v != "" {
		originIn.ThreadID = v
	}
	if v := strings.TrimSpace(body.SourceOpenID); v != "" {
		originIn.OpenID = v
	}
	return originIn
}

func (s *Server) buildComposerSpawnHints(body superSayRequest, st Settings) []string {
	var hint []string
	if m := s.machineByName(body.Machine); m != "" || body.Machine == "local" {
		if m != st.WorkerMachine {
			name := "hub"
			if m != "" {
				name = m
			}
			hint = append(hint, "--machine "+name)
		}
	}
	kind := body.Kind
	if kind == "agy" { // the composer's name for it
		kind = "antigravity"
	} else if kind == "cursor-agent" {
		kind = "cursor"
	} else if kind == "oh-my-pi" {
		kind = "omp"
	}
	canonBodyKind, known := kinds[kind]
	if !known && pluginIDRe.MatchString(kind) && !pluginReservedID[kind] {
		canonBodyKind = kind
		known = true
	}
	canonDefKind := kinds[st.WorkerKind]
	if canonDefKind == "" {
		canonDefKind = st.WorkerKind
	}
	if known && canonBodyKind != canonDefKind {
		hint = append(hint, "--kind "+kind)
	}
	// Model choices only differ from the defaults for the default kind.
	defModel, defEffort := "", ""
	if !known || canonBodyKind == canonDefKind {
		defModel, defEffort = st.WorkerModel, st.WorkerEffort
	}
	effKind := kind
	if !known {
		effKind = st.WorkerKind
	}
	effModel := strings.TrimSpace(body.Model)
	if effModel == "" {
		effModel = defModel
	}
	if m := strings.TrimSpace(body.Model); m != "" && m != defModel && modelNameRe.MatchString(m) {
		hint = append(hint, "--model "+m)
	}
	if e := effectiveEffort(effKind, effModel, body.Effort); e != "" && e != effectiveEffort(effKind, effModel, defEffort) && modelNameRe.MatchString(e) {
		hint = append(hint, "--effort "+e)
	}
	return hint
}

func syncResolvedPendingCards(mgr *IntegrationManager, beforePending, afterPending []PendingItem, recededID string, re *Quote, isSilentPick bool, rawText string, sweptPeerIDs []string) {
	if mgr == nil {
		return
	}
	stillPending := make(map[string]bool, len(afterPending))
	for _, p := range afterPending {
		stillPending[p.ID] = true
	}
	resolvedIDs := map[string]bool{}
	for _, p := range beforePending {
		if !stillPending[p.ID] && p.ID != recededID {
			resolvedIDs[p.ID] = true
		}
	}
	if re != nil && re.Entry != "" && re.Who == "Collie" {
		resolvedIDs[re.Entry] = true
	}
	if len(resolvedIDs) == 0 {
		return
	}
	prefix := "已在网页端回复："
	if isSilentPick {
		prefix = "已在网页端选择："
	}
	summary := prefix + clip(oneLine(rawText), 40)
	sweptSet := make(map[string]bool, len(sweptPeerIDs))
	for _, id := range sweptPeerIDs {
		sweptSet[id] = true
	}
	supersededSummary := "相同选项组已随该提问的回答自动顶替"
	for rid := range resolvedIDs {
		id := rid
		cardSummary := summary
		if sweptSet[id] {
			cardSummary = supersededSummary
		}
		go mgr.SyncResolved(context.Background(), id, cardSummary, "")
	}
}

func (s *Server) superSay(w http.ResponseWriter, r *http.Request) {
	var body superSayRequest
	if !decode(w, r, &body) || strings.TrimSpace(body.Text) == "" {
		if strings.TrimSpace(body.Text) == "" {
			writeJSON(w, 400, map[string]any{"error": "empty message"})
		}
		return
	}
	reRef := strings.TrimSpace(body.Re)
	if reRef == "" {
		reRef = strings.TrimSpace(body.ReplyTo)
	}
	quoteExcerpt := cleanQuoteExcerpt(body.QuoteText)
	cid := strings.TrimSpace(body.ClientMsgID)
	if len(cid) > 128 {
		cid = cid[:128]
	}
	srcMeta := cleanSourceMeta(SourceMeta{
		Label:   body.SourceLabel,
		URL:     body.SourceURL,
		Handoff: body.SourceHandoff,
	})
	srcContext := cleanSourceContext(body.SourceContext)
	now := time.Now()
	sp := s.sup
	originIn := extractFeishuOriginInput(body)
	feishuOrigin, hasFeishuOrigin := normalizeFeishuOriginInput(originIn, sp.feishu, now)
	sp.mu.Lock()
	if prev, ok := sp.lookupSayDedupLocked(cid, now); ok {
		sp.mu.Unlock()
		dupResp := map[string]any{"entry": prev.entry, "trigger": prev.trigger, "duplicate": true}
		if prev.picked {
			dupResp["picked"] = true
		}
		if prev.inPlace {
			dupResp["in_place"] = true
		}
		writeJSON(w, 200, dupResp)
		return
	}
	beforePending := sp.pendingLocked(now)
	re := sp.sayQuoteLocked(reRef)
	if re != nil && quoteExcerpt != "" {
		re.Text = quoteExcerpt
		re.Excerpt = true
	}
	var reTarget, pickTarget *Entry
	if re != nil && re.Entry != "" {
		reTarget = sp.findEntryLocked(re.Entry)
		if reTarget != nil && reTarget.Role == "collie" && len(reTarget.Options) > 0 {
			pickTarget = reTarget
		}
	}
	isSilentPick := body.Pick && pickTarget != nil
	if isSilentPick && len(pickTarget.SwitchOptions) > 0 {
		pickedLabel := strings.TrimSpace(body.Text)
		optIdx := -1
		for i, o := range pickTarget.SwitchOptions {
			if o.Label == pickedLabel {
				optIdx = i
				break
			}
		}
		if optIdx < 0 {
			for i, o := range pickTarget.Options {
				if o == pickedLabel && i < len(pickTarget.SwitchOptions) {
					optIdx = i
					break
				}
			}
		}
		if optIdx >= 0 {
			targetEntryID := pickTarget.ID
			sp.mu.Unlock()
			opt, requeued, err := sp.ApplyQuotaSwitchRecovery(r.Context(), targetEntryID, optIdx)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"entry":    targetEntryID,
				"picked":   true,
				"switched": true,
				"kind":     opt.Kind,
				"model":    opt.Model,
				"requeued": requeued,
			})
			return
		}
	}
	isInPlace := !isSilentPick && body.InPlace && re != nil && re.Entry != ""
	sayTopic := cleanTopic(body.Topic)
	if sayTopic == "" && reTarget != nil {
		sayTopic = sp.effectiveEntryTopicDisplayLocked(reTarget)
	}
	var entryID, recededID, pickedLabel string
	resolvedPickTarget := false
	text := body.Text
	if isSilentPick {
		pickedLabel = strings.TrimSpace(body.Text)
		wasResolvable := pickTarget.Pick == nil || pickTarget.Pick.State == PickStateReceded
		pickTarget.Pick = &DecisionPick{State: "picked", Text: pickedLabel, At: now}
		sp.untrackPendingLocked(pickTarget.ID)
		sp.persistEntryMutationLocked(pickTarget)
		entryID = pickTarget.ID
		sp.changedLocked()
		resolvedPickTarget = wasResolvable
		text = "[The human picked option \"" + clip(oneLine(pickedLabel), 300) + "\" in reply to your message \"" + clipQuoteRunes(pickTarget.Text, silentPickTargetClipRunes) + "\"]\n" + pickedLabel
	} else {
		beforeIdx := len(sp.st.Entries)
		e := sp.addEntryReLocked("user", mainThread, body.Text, "", "", re)
		if cid != "" {
			e.ClientMsgID = cid
		}
		if isInPlace {
			e.InPlace = true
		}
		if sayTopic != "" {
			e.Topic = sayTopic
		}
		if srcMeta.Label != "" {
			e.SourceLabel = srcMeta.Label
		}
		if srcMeta.URL != "" {
			e.SourceURL = srcMeta.URL
		}
		if srcMeta.Handoff {
			e.SourceHandoff = true
		}
		if hasFeishuOrigin {
			e.Channel = feishuKind
		} else if ch := cleanSourceChannel(originIn.Channel); ch != "" {
			e.Channel = ch
		}
		entryID = e.ID
		if reTarget != nil {
			// #t17337 Rule 1: quoted text reply settles the referenced --opt or --check card.
			resolvedPickTarget = sp.resolveQuotedPendingLocked(reTarget, mainThread, body.Text, now, isInPlace) && reTarget == pickTarget
		} else if re == nil && reRef == "" {
			// #t17337 Rule 2: unquoted reply gently recedes ONLY an immediately
			// preceding same-topic --opt card sent within 5 minutes (keeping buttons clickable).
			recededID = sp.recedeAdjacentOptionLocked(mainThread, beforeIdx, e, now)
		}
		if re != nil && re.Entry != "" {
			sp.resolvePendingChainForUserReplyLocked(e, mainThread)
		}
		if re != nil { // which message they mean: Collie need not guess
			text = formatReplyQuoteContext(re) + "\n" + text
		}
	}
	// #t17087: answering one card of an exact-duplicate cluster closes the
	// other recent copies too (only when this request actually resolved an
	// open/receded card; quoting an already-superseded or already-picked card
	// must never sweep newer live peers). The pending-diff below then syncs
	// their external cards as resolved.
	var sweptPeerIDs []string
	if resolvedPickTarget && pickTarget != nil && len(pickTarget.Options) > 0 {
		sweptPeerIDs = sp.supersedeExactPeersOnPickLocked(pickTarget, now)
	}
	if hint := s.buildComposerSpawnHints(body, sp.st.Settings); len(hint) > 0 {
		text += "\n\n[The human picked where this runs: spawn with " + strings.Join(hint, " ") + "]"
	}
	sayFrom := "you"
	trigChannel := ""
	if hasFeishuOrigin {
		trigChannel = feishuKind
	} else if ch := cleanSourceChannel(originIn.Channel); ch != "" {
		trigChannel = ch
	}
	if isSilentPick && trigChannel != "" {
		sayFrom = trigChannel
	}
	t := sp.ingestLocked("chat", mainThread, sayFrom, text, "", "", entryID)
	if t != nil && sayTopic != "" && cleanTopic(t.Topic) == "" {
		t.Topic = sayTopic
	}
	if sp.routerErr != nil && sp.routerErr.Code == "auth" && !sp.routerLaunching && time.Since(sp.routerErr.At) >= 10*time.Second {
		// If the user finished signing in to the underlying CLI in their
		// terminal and sent a new message directly, let the next tick try
		// waking the router instead of staying paused forever.
		sp.routerErr = nil
		sp.routerLaunchAt = time.Time{}
	}
	wakeImmediate := false
	if t != nil {
		if isSilentPick {
			t.Immediate = true
			wakeImmediate = true
			if tok, ok := sp.activateApprovalOnPickLocked(pickTarget.ID, pickedLabel, t.ID, now); ok {
				t.ApprovalToken = tok
			}
		}
		if trigChannel != "" {
			t.Channel = trigChannel
		}
		if srcMeta.Label != "" {
			t.SourceLabel = srcMeta.Label
		}
		if srcContext != "" {
			t.SourceContext = srcContext
		}
		if trigChannel == "" {
			// Clear any pre-send typing state so a single completed Web
			// message dispatches cleanly after the ~1s quiet window unless
			// the user starts typing a follow-up afterwards.
			sp.webTypingUntil = time.Time{}
		}
		if !wakeImmediate {
			wait := routerDebounceWebHuman
			if routerTriggerTrack(t) == routerTrackExternalHuman {
				wait = routerDebounceExternalHuman
			}
			sp.scheduleRouterDebounceWakeLocked(wait, t.At)
		}
	}
	sp.recordSayDedupLocked(cid, entryID, t.ID, now)
	if cid != "" {
		if rec, ok := sp.sayDedup[cid]; ok {
			rec.picked = isSilentPick
			rec.inPlace = isInPlace
			sp.sayDedup[cid] = rec
		}
	}
	afterPending := sp.pendingLocked(now)
	mgr := sp.integrations
	feishu := sp.feishu
	db := sp.db
	sp.mu.Unlock()
	if wakeImmediate {
		sp.wakeRouterLoop()
	}
	if hasFeishuOrigin && entryID != "" {
		if feishu != nil {
			feishu.bindEntryOrigin(entryID, feishuOrigin)
		} else if db != nil {
			if err := saveFeishuOrigin(db, FeishuOriginRecord{
				EntryID:   entryID,
				ChatID:    feishuOrigin.chatID,
				ChatType:  feishuOrigin.chatType,
				MessageID: feishuOrigin.messageID,
				RootID:    feishuOrigin.rootID,
				ThreadID:  feishuOrigin.threadID,
				OpenID:    feishuOrigin.openID,
				CreatedAt: feishuOrigin.at.Unix(),
			}); err != nil {
				log.Printf("super say: save feishu origin (%s): %v", entryID, err)
			}
		}
	}
	syncResolvedPendingCards(mgr, beforePending, afterPending, recededID, re, isSilentPick, body.Text, sweptPeerIDs)
	resp := map[string]any{"entry": entryID, "trigger": t.ID}
	if isSilentPick {
		resp["picked"] = true
	}
	if isInPlace {
		resp["in_place"] = true
	}
	writeJSON(w, 200, resp)
}

func (s *Server) superReply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text                  string   `json:"text"`
		Thread                string   `json:"thread"`
		Re                    string   `json:"re"`
		Worker                string   `json:"worker"`
		Topic                 string   `json:"topic"`
		Options               []string `json:"options"`
		Files                 []string `json:"files"`
		Check                 bool     `json:"check"`
		Reversible            bool     `json:"reversible"`
		SourceLabel           string   `json:"source_label"`
		SourceURL             string   `json:"source_url"`
		SourceHandoff         bool     `json:"source_handoff"`
		NoCopyOpen            bool     `json:"no_copy_open"`
		ApprovalAction        string   `json:"approval_action"`
		ApprovalTarget        string   `json:"approval_target"`
		ApprovalPayloadSHA256 string   `json:"approval_payload_sha256"`
		ApprovalOptions       []string `json:"approval_options"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, 400, map[string]any{"error": "empty reply"})
		return
	}
	if err := validateReplyCheckOptExclusion(body.Check, body.Options); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	topic, topicWarn, err := normalizeTopicInput(body.Topic)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if strings.TrimSpace(body.ApprovalAction) != "" {
		if _, ok := normalizeApprovalAction(body.ApprovalAction); !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("invalid approval_action %q (supported: %s)", body.ApprovalAction, supportedApprovalActionsDesc)})
			return
		}
	}
	if _, ok := normalizeApprovalPayloadSHA256(body.ApprovalPayloadSHA256); !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid approval_payload_sha256 (must be 64 lowercase hex characters)"})
		return
	}
	if s.sup.dreaming() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "dream session is offline and silent; write findings to dreams/ instead of messaging the human"})
		return
	}
	scan := s.sup.scanRouterTurnGrounding(r.Context())
	e, warn := s.sup.replyWithTopicWorkerGrounding(body.Thread, body.Text, body.Re, body.Worker, body.Options, body.Check, body.Files, SourceMeta{
		Label:   body.SourceLabel,
		URL:     body.SourceURL,
		Handoff: body.SourceHandoff,
	}, body.NoCopyOpen, topic, body.Reversible, scan)
	if len(e.Options) > 0 && (strings.TrimSpace(body.ApprovalAction) != "" || strings.TrimSpace(body.ApprovalTarget) != "" || strings.TrimSpace(body.ApprovalPayloadSHA256) != "" || len(body.ApprovalOptions) > 0) {
		_ = s.sup.SetApprovalScopeWithPayload(e.ID, body.ApprovalAction, body.ApprovalTarget, body.ApprovalPayloadSHA256, body.ApprovalOptions)
	}
	res := map[string]any{"ok": true, "entry": e.ID}
	if len(e.Options) > 0 {
		res["approval_pending"] = true
	}
	if e.Topic != "" {
		res["topic"] = e.Topic
	}
	if mergedWarn := joinWarnings(topicWarn, warn); mergedWarn != "" {
		res["warning"] = mergedWarn
	}
	writeJSON(w, 200, res)
}

var richVisualFenceLangs = map[string]bool{
	"metrics":   true,
	"steps":     true,
	"mermaid":   true,
	"svg":       true,
	"html-card": true,
}

// stripRichBlocksForLen removes fenced rich visual blocks (metrics/steps/mermaid/
// svg/html-card) and collapsed <details> bodies (keeping visible <summary> text)
// so replyLen measures only the human-visible prose summary.
func stripRichBlocksForLen(s string) string {
	// 1. Strip fenced rich visual blocks line-by-line.
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	inRich := false
	var fenceChar byte
	fenceLen := 0
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if !inRich {
			if len(trim) >= 3 && (trim[0] == '`' || trim[0] == '~') {
				ch := trim[0]
				n := 0
				for n < len(trim) && trim[n] == ch {
					n++
				}
				if n >= 3 {
					info := strings.Fields(strings.TrimSpace(trim[n:]))
					if len(info) > 0 && richVisualFenceLangs[strings.ToLower(info[0])] {
						inRich = true
						fenceChar = ch
						fenceLen = n
						continue
					}
				}
			}
			kept = append(kept, line)
		} else {
			if len(trim) >= fenceLen && trim[0] == fenceChar {
				allFence := true
				for i := 0; i < len(trim); i++ {
					if trim[i] != fenceChar {
						allFence = false
						break
					}
				}
				if allFence {
					inRich = false
				}
			}
		}
	}
	out := strings.Join(kept, "\n")

	// 2. Replace <details ...>...</details> with only its visible <summary> text.
	var b strings.Builder
	rem := out
	for {
		low := strings.ToLower(rem)
		idx := strings.Index(low, "<details")
		if idx < 0 {
			b.WriteString(rem)
			break
		}
		afterTag := idx + len("<details")
		if afterTag < len(rem) {
			c := rem[afterTag]
			if c != '>' && c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '/' {
				b.WriteString(rem[:afterTag])
				rem = rem[afterTag:]
				continue
			}
		}
		b.WriteString(rem[:idx])
		openGT := strings.IndexByte(rem[afterTag:], '>')
		if openGT < 0 {
			break
		}
		bodyStart := afterTag + openGT + 1
		closeIdx := strings.Index(strings.ToLower(rem[bodyStart:]), "</details>")
		var inner string
		if closeIdx < 0 {
			inner = rem[bodyStart:]
			rem = ""
		} else {
			inner = rem[bodyStart : bodyStart+closeIdx]
			rem = rem[bodyStart+closeIdx+len("</details>"):]
		}
		if summary := extractDetailsSummary(inner); summary != "" {
			b.WriteByte(' ')
			b.WriteString(summary)
			b.WriteByte(' ')
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

func extractDetailsSummary(inner string) string {
	low := strings.ToLower(inner)
	start := strings.Index(low, "<summary")
	if start < 0 {
		return ""
	}
	after := start + len("<summary")
	if after < len(inner) {
		c := inner[after]
		if c != '>' && c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return ""
		}
	}
	gt := strings.IndexByte(inner[after:], '>')
	if gt < 0 {
		return ""
	}
	contentStart := after + gt + 1
	end := strings.Index(strings.ToLower(inner[contentStart:]), "</summary>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(inner[contentStart : contentStart+end])
}

// replyLen is a reply's length as people read it: each Chinese/Japanese/Korean
// character counts one, and so does each run of Latin text (a word).
// Fenced rich visual blocks and collapsed <details> bodies are excluded.
func replyLen(s string) int {
	s = stripRichBlocksForLen(s)
	n, cjk := 0, 0
	for _, f := range strings.Fields(s) {
		ascii := true
		for _, r := range f {
			if r > 0x2E80 {
				cjk++
				ascii = false
			}
		}
		if ascii {
			n++
		}
	}
	return n + cjk
}
