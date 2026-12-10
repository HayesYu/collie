package collie

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// quoteLine is a Quote as one line: "你：首页加一个暗色模式…".
func (q *Quote) line() string {
	t := strings.Join(strings.Fields(q.Text), " ")
	if t == "" {
		return q.Who
	}
	if q.Who == "" {
		return clip(t, 60)
	}
	return q.Who + "：" + clip(t, 60)
}

// workerChatterRe, workerSleepChatterRe, and workerErrorChatterRe mirror
// web/app.js CHATTER / WORKER_SLEEP_CHATTER / WORKER_ERR_CHATTER so quotes
// never target an event row that the main chat timeline intentionally hides.
var workerChatterRe = regexp.MustCompile(`\s(完成了一轮|等你确认|已停止|已退出|回来了（herdr 恢复了它的窗格）)$`)

var workerSleepChatterRe = regexp.MustCompile(`^已自动休眠\s+\S+`)

var workerErrorChatterRe = regexp.MustCompile(`\s(?:出错了(?:（已自动重试\s*\d+\s*次）)?[：:]|的\s+\S+\s+没有跑起来（或已退出），任务没发出去)`)

func isVisibleTimelineEvent(e *Entry) bool {
	if e == nil || e.ID == "" || e.Role != "event" {
		return false
	}
	if e.Ref == routerName && e.Tone == "info" {
		return false
	}
	if e.Ref != "" && e.Ref != routerName && (e.Tone == "done" || e.Tone == "info" || e.Tone == "blocked") && workerChatterRe.MatchString(e.Text) {
		return false
	}
	if e.Ref != "" && e.Ref != routerName && e.Tone == "info" && workerSleepChatterRe.MatchString(e.Text) {
		return false
	}
	if e.Ref != "" && e.Ref != routerName && e.Tone == "error" && workerErrorChatterRe.MatchString(e.Text) {
		return false
	}
	return true
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// workerTriggerEntryLocked finds the visible main-chat timeline entry that
// corresponds to a worker trigger (its explicit Report/error event, or for
// older/chatter-only triggers the nearest matching visible event of that worker).
func (sp *Super) workerTriggerEntryLocked(t *Trigger, name string) (string, *Entry) {
	var linked *Entry
	if t.Entry != "" {
		if e := sp.findEntryLocked(t.Entry); e != nil {
			linked = e
			if isVisibleTimelineEvent(e) {
				return e.ID, e
			}
		}
	}
	if name == "" {
		return "", linked
	}
	raw := strings.TrimSpace(t.Text)
	reportBody, isReport := cutPrefixFold(raw, "report from "+name+":")
	reportBody = strings.TrimSpace(reportBody)
	// Worker API/process failures no longer emit visible error rows into
	// chat:main, so only legacy start-failure triggers search for a dedicated
	// Tone=="error" entry; other failure triggers fall through to anchor on the
	// worker's latest visible timeline row at or before the trigger.
	isStartFailure := strings.HasPrefix(raw, "worker "+name+" failed to start:")
	sameThread := func(e *Entry) bool {
		if t.Thread == "" || e.Thread == "" {
			return true
		}
		return e.Thread == t.Thread
	}

	if isReport {
		wantPrefix := name + " 回报："
		wantClip := clip(reportBody, 160)
		var best *Entry
		var bestDiff time.Duration
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			e := sp.st.Entries[i]
			if !isVisibleTimelineEvent(e) || e.Ref != name || e.Tone != "done" || !strings.HasPrefix(e.Text, wantPrefix) || !sameThread(e) {
				continue
			}
			gotBody := strings.TrimPrefix(e.Text, wantPrefix)
			exact := wantClip != "" && gotBody == wantClip
			if !t.At.IsZero() && !e.At.IsZero() {
				diff := absDuration(e.At.Sub(t.At))
				if diff <= 10*time.Second && (best == nil || diff < bestDiff) {
					best, bestDiff = e, diff
					if exact && diff <= 2*time.Second {
						break
					}
				}
			} else if exact {
				return e.ID, e
			} else if best == nil {
				best = e
			}
		}
		if best != nil {
			return best.ID, best
		}
	}

	if isStartFailure {
		var best *Entry
		var bestDiff time.Duration
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			e := sp.st.Entries[i]
			if !isVisibleTimelineEvent(e) || e.Ref != name || e.Tone != "error" || !sameThread(e) {
				continue
			}
			if !t.At.IsZero() && !e.At.IsZero() {
				diff := absDuration(e.At.Sub(t.At))
				if diff <= 10*time.Second && (best == nil || diff < bestDiff) {
					best, bestDiff = e, diff
				}
			} else if best == nil {
				best = e
				break
			}
		}
		if best != nil {
			return best.ID, best
		}
	}

	// Chatter-only triggers (finished a turn, blocked dialog, exited, watchdog)
	// have no dedicated visible timeline row: anchor to the worker's latest
	// visible event (typically its spawn line) at or before the trigger.
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if !isVisibleTimelineEvent(e) || e.Ref != name || !sameThread(e) {
			continue
		}
		if !t.At.IsZero() && !e.At.IsZero() && e.At.After(t.At.Add(2*time.Second)) {
			continue
		}
		if linked == nil {
			linked = e
		}
		return e.ID, linked
	}
	return "", linked
}

func cleanWorkerEventText(text, name string) string {
	s := strings.TrimSpace(text)
	if name == "" {
		return s
	}
	for _, p := range []string{name + " 回报：", name + " 的 ", name + " "} {
		if strings.HasPrefix(s, p) {
			return strings.TrimSpace(strings.TrimPrefix(s, p))
		}
	}
	return s
}

func workerQuoteText(t *Trigger, linked *Entry, w *Worker, name string) string {
	raw := strings.TrimSpace(t.Text)
	if raw != "" {
		if body, ok := cutPrefixFold(raw, "report from "+name+":"); ok {
			if body = strings.TrimSpace(body); body != "" {
				return clip(body, 600)
			}
		}
		if body, ok := cutPrefixFold(raw, "worker "+name+" finished a turn. Last message:"); ok {
			body = strings.TrimSpace(body)
			if body != "" && body != "(no output captured)" {
				return clip(body, 600)
			}
			return "完成了一轮"
		}
		if body, ok := cutPrefixFold(raw, "worker "+name+" stopped on an error from its agent, not because it was done:"); ok {
			if i := strings.Index(body, "\nLast message before it:"); i >= 0 {
				body = body[:i]
			}
			if body = strings.TrimSpace(body); body != "" {
				return clip("出错了："+body, 600)
			}
			return "出错了"
		}
		if strings.HasPrefix(raw, "worker "+name+" is BLOCKED on a dialog") {
			body := ""
			if _, after, ok := strings.Cut(raw, "Screen:\n"); ok {
				body = after
				if i := strings.Index(body, "\nIf the answer follows"); i >= 0 {
					body = body[:i]
				}
				body = strings.TrimSpace(body)
			}
			if body != "" && body != "(no output captured)" {
				return clip("等你确认："+body, 600)
			}
			return "等你确认"
		}
		if body, ok := cutPrefixFold(raw, "worker "+name+" failed to start:"); ok {
			if body = strings.TrimSpace(body); body != "" {
				return clip("启动失败："+body, 600)
			}
			return "启动失败"
		}
		if strings.HasPrefix(raw, "worker "+name+" failed:") {
			if linked != nil && linked.Tone == "error" && strings.TrimSpace(linked.Text) != "" {
				return clip(cleanWorkerEventText(linked.Text, name), 600)
			}
			body := raw
			if i := strings.Index(body, "\nFix the cause"); i >= 0 {
				body = body[:i]
			}
			return clip(strings.TrimSpace(strings.TrimPrefix(body, "worker "+name+" ")), 600)
		}
		if strings.HasPrefix(raw, "worker "+name+" exited") {
			return "已退出"
		}
		if strings.HasPrefix(raw, "worker "+name+" is back") {
			return "回来了（herdr 恢复了它的窗格）"
		}
		if t.From == "watchdog" && strings.HasPrefix(raw, "watchdog:") {
			body := strings.TrimSpace(strings.TrimPrefix(raw, "watchdog:"))
			if i := strings.Index(body, " Inspect with"); i >= 0 {
				body = body[:i]
			}
			if body != "" {
				return clip(strings.TrimSpace(body), 600)
			}
		}
		if t.Source == "system" && t.From == routerName && w != nil && strings.TrimSpace(w.Task) != "" {
			// The spawn brief wraps the clean task in collaboration notes
			// (legacy role-override wording or the new task-first footer):
			// quote the worker's task itself for the sidebar/timeline.
			if strings.HasPrefix(raw, "You are worker ") || strings.Contains(raw, workerBriefFooterMarker) {
				return clip(strings.TrimSpace(w.Task), 600)
			}
		}
		return clip(raw, 600)
	}
	if linked != nil && linked.Tone != "spawn" && strings.TrimSpace(linked.Text) != "" {
		return clip(cleanWorkerEventText(linked.Text, name), 600)
	}
	if w != nil && strings.TrimSpace(w.Task) != "" {
		return clip(strings.TrimSpace(w.Task), 600)
	}
	return ""
}

// routerHasDeliveryHistoryLocked reports whether this Super has actually run
// a live router session or delivered a turn via deliverWithLive (distinguishing
// production/integration turns from direct unit tests that ingest a trigger and
// call Reply immediately without ever running the router loop).
func (sp *Super) routerHasDeliveryHistoryLocked() bool {
	if sp == nil || sp.st == nil {
		return false
	}
	return sp.routerWasAlive || !sp.routerAskedAt.IsZero()
}

// peerTriggerConflictsWithTopicLocked reports whether a peer:* trigger is being
// attached to an explicit --topic that already exists in chat:main for
// unrelated non-peer (or different-peer) entries. Brand-new topic titles and
// topics already linked to the same peer thread are allowed.
func (sp *Super) peerTriggerConflictsWithTopicLocked(t *Trigger, tp string) bool {
	if sp == nil || sp.st == nil || t == nil || !strings.HasPrefix(t.Source, "peer:") {
		return false
	}
	tpKey := normalizeTopicKey(tp)
	if tpKey == "" {
		return false
	}
	if tKey := normalizeTopicKey(t.Topic); tKey != "" {
		return tKey != tpKey
	}
	peerThread := strings.TrimSpace(t.Thread)
	peerEntryID := strings.TrimSpace(t.Entry)
	hasExisting := false
	hasMatch := false
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || normalizeThreadID(e.Thread) != mainThread {
			continue
		}
		if normalizeTopicKey(e.Topic) != tpKey {
			continue
		}
		hasExisting = true
		if (peerEntryID != "" && (e.ID == peerEntryID || (e.Re != nil && e.Re.Entry == peerEntryID))) ||
			(peerThread != "" && e.Ref == peerThread) {
			hasMatch = true
			break
		}
	}
	if !hasMatch {
		for _, w := range sp.st.Workers {
			if w == nil || normalizeTopicKey(w.Topic) != tpKey {
				continue
			}
			hasExisting = true
			if peerThread != "" && w.Thread == peerThread {
				hasMatch = true
				break
			}
		}
	}
	return hasExisting && !hasMatch
}

// resolveReplyQuoteLocked validates and resolves --re for ReplyWithTopic.
// Guards against guessed/hallucinated trigger IDs (undelivered queued triggers
// sitting in the inbox, ignored triggers, or peer:* triggers conflicting with
// an unrelated existing --topic) so neither e.Re nor downstream metadata (Ref,
// origin chain, topic, Feishu routing) is polluted.
func (sp *Super) resolveReplyQuoteLocked(reID, tp string) (*Quote, string, string) {
	raw := strings.TrimSpace(reID)
	id := strings.TrimPrefix(raw, "#")
	if id == "" {
		return nil, "", ""
	}
	if sp.findEntryLocked(id) != nil {
		q, warn := sp.derefReplyQuoteLocked(id, raw)
		return q, raw, warn
	}
	t := sp.findTriggerLocked(id)
	if t == nil {
		return nil, "", "--re " + raw + " is not an event or message I know; the reply went out without it"
	}
	if t.Status == "ignored" {
		return nil, "", "--re " + raw + " was ignored and never delivered; the reply went out without it"
	}
	if t.Status == "queued" && !sp.routerDelivering[t.ID] && sp.routerHasDeliveryHistoryLocked() {
		return nil, "", "--re " + raw + " is still queued and has not been delivered yet; the reply went out without it"
	}
	if strings.HasPrefix(t.Source, "peer:") && sp.peerTriggerConflictsWithTopicLocked(t, tp) {
		return nil, "", "--re " + raw + " belongs to peer thread " + t.Thread + " which conflicts with existing --topic " + strconvQuote(tp) + "; the reply went out without it"
	}
	q, warn := sp.derefReplyQuoteLocked(id, raw)
	if q == nil && warn == "" {
		return nil, "", "--re " + raw + " is not an event or message I know; the reply went out without it"
	}
	return q, raw, warn
}

// workerTriggerSemanticallyHidden reports whether a worker trigger's text is
// one of the chatter/error/exit notices whose main-chat timeline row is
// intentionally hidden, regardless of whether it carries an entry link.
func workerTriggerSemanticallyHidden(t *Trigger, name string) bool {
	if t == nil || t.Source != "worker" || name == "" {
		return false
	}
	raw := strings.TrimSpace(t.Text)
	if raw == "" {
		return false
	}
	if _, isReport := cutPrefixFold(raw, "report from "+name+":"); isReport {
		return false
	}
	if strings.HasPrefix(raw, "worker "+name+" failed to start:") {
		return false
	}
	prefixes := []string{
		"worker " + name + " finished a turn.",
		"worker " + name + " stopped on an error from its agent",
		"worker " + name + " stopped on a hard quota-exhausted 429",
		"worker " + name + " stopped on a region-restricted API error",
		"worker " + name + " stopped on an underlying CLI auth gate",
		"worker " + name + " exited",
		"worker " + name + " is back",
		"worker " + name + " is BLOCKED on a dialog",
		"worker " + name + " failed:",
		"worker " + name + " did not appear to start after delivering its prompt",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(raw, p) {
			return true
		}
	}
	return false
}

// hiddenWorkerEventNameLocked reports the worker name when id names a worker
// event row that the main chat timeline intentionally hides (worker chatter,
// sleep/exit/error notices), whether given as an entry ID or as a worker
// trigger anchored on such a row. Visible rows (reports, spawns, start
// failures, blocked dialogs) return "".
func (sp *Super) hiddenWorkerEventNameLocked(id string) string {
	id = strings.TrimPrefix(strings.TrimSpace(id), "#")
	if id == "" {
		return ""
	}
	hiddenEventName := func(e *Entry) string {
		if e == nil || e.Role != "event" || isVisibleTimelineEvent(e) {
			return ""
		}
		ref := strings.TrimSpace(e.Ref)
		if !isWorkerEntryRef(ref) {
			return ""
		}
		return ref
	}
	if e := sp.findEntryLocked(id); e != nil {
		return hiddenEventName(e)
	}
	t := sp.findTriggerLocked(id)
	if t == nil || t.Source != "worker" {
		return ""
	}
	name := strings.TrimSpace(t.Ref)
	if name == "" {
		name = strings.TrimSpace(t.From)
	}
	if name == "" {
		return ""
	}
	if t.Entry != "" {
		if hiddenEventName(sp.findEntryLocked(t.Entry)) != "" {
			return name
		}
		return ""
	}
	// Pure chatter/error/exit triggers are identified by their semantics. Do not
	// rely on workerTriggerEntryLocked here: when the worker also has a visible
	// spawn row, it returns that row and would hide the fact that this trigger
	// actually stands for an invisible timeline event.
	if workerTriggerSemanticallyHidden(t, name) {
		return name
	}
	// Other legacy triggers carry no entry link: treat them as hidden only when
	// no visible timeline row anchors them AND the worker does have an invisible
	// event row to dereference from. A bare trigger with no event rows at all
	// (e.g. a synthetic unit-test report) keeps its own worker quote.
	if eid, _ := sp.workerTriggerEntryLocked(t, name); eid == "" {
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			e := sp.st.Entries[i]
			if e == nil || e.Role != "event" || e.Ref != name || isVisibleTimelineEvent(e) {
				continue
			}
			if t.Thread == "" || e.Thread == "" || e.Thread == t.Thread {
				return name
			}
		}
	}
	return ""
}

// humanOriginQuoteLocked walks a worker's OriginEntry back to the human
// message that spawned it (through intermediate Collie quotes or a parent
// worker's report). Workers without a human origin (timers, routines,
// webhook/system turns) yield nil.
func (sp *Super) humanOriginQuoteLocked(name string) *Quote {
	w := sp.st.Workers[strings.TrimSpace(name)]
	if w == nil {
		return nil
	}
	seen := map[string]bool{}
	id := strings.TrimSpace(w.OriginEntry)
	for depth := 0; id != "" && depth < 6 && !seen[id]; depth++ {
		seen[id] = true
		e := sp.findEntryLocked(id)
		if e == nil {
			return nil
		}
		switch e.Role {
		case "user":
			return sp.quoteLocked(e.ID)
		case "collie":
			// A pick decision card carries the human's actual choice, so prefer
			// "你选择了" even when the card also quotes an earlier message; only
			// fall back to walking e.Re when there is no pick.
			if e.Pick != nil && (e.Pick.State == "picked" || e.Pick.State == "custom") && e.Pick.Text != "" {
				return &Quote{Entry: e.ID, Who: "你选择了", Text: "「" + e.Pick.Text + "」"}
			}
			if e.Re != nil && strings.TrimSpace(e.Re.Entry) != "" {
				id = strings.TrimSpace(e.Re.Entry)
				continue
			}
			return nil
		case "event":
			ref := strings.TrimSpace(e.Ref)
			if isWorkerEntryRef(ref) {
				if pw := sp.st.Workers[ref]; pw != nil && strings.TrimSpace(pw.OriginEntry) != "" {
					id = strings.TrimSpace(pw.OriginEntry)
					continue
				}
			}
			return nil
		}
		return nil
	}
	return nil
}

// derefReplyQuoteLocked resolves a reply's --re. When it points at a hidden
// worker event row, the quote is rewritten to the human message that originated
// that worker so the UI can anchor the reply under a visible bubble; a worker
// with no human origin (timer/routine/webhook) yields no quote at all instead of
// a reference to an invisible event.
func (sp *Super) derefReplyQuoteLocked(id, raw string) (*Quote, string) {
	q := sp.quoteLocked(id)
	name := sp.hiddenWorkerEventNameLocked(id)
	if name == "" {
		return q, ""
	}
	if hq := sp.humanOriginQuoteLocked(name); hq != nil {
		return hq, ""
	}
	return nil, "--re " + raw + " points at a hidden worker event with no human original message; the reply went out without a quote"
}

// quoteLocked finds what a reply's --re points at: an event Collie was given
// (#t942), or an entry. Unknown ids give nil: the reply goes out anyway.
func (sp *Super) quoteLocked(id string) *Quote {
	id = strings.TrimPrefix(strings.TrimSpace(id), "#")
	if id == "" {
		return nil
	}
	entryQuote := func(eid string, allowAny bool) *Quote {
		e := sp.findEntryLocked(eid)
		if e == nil {
			return nil
		}
		if e.Role == "user" {
			sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
			return &Quote{
				Entry:         e.ID,
				Who:           "你",
				Text:          humanText(e.Text),
				SourceLabel:   sm.Label,
				SourceURL:     sm.URL,
				SourceHandoff: sm.Handoff,
			}
		}
		if !allowAny {
			return nil
		}
		if e.Role == "collie" {
			sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
			return &Quote{
				Entry:         e.ID,
				Who:           "Collie",
				Text:          clipQuoteRunes(e.Text, replyToQuoteClipRunes),
				SourceLabel:   sm.Label,
				SourceURL:     sm.URL,
				SourceHandoff: sm.Handoff,
			}
		}
		if e.Role == "event" {
			who, worker, text := "事件", "", strings.TrimSpace(e.Text)
			if isWorkerEntryRef(e.Ref) {
				who = e.Ref
				worker = e.Ref
				text = cleanWorkerEventText(e.Text, e.Ref)
			} else if e.Ref == routerName {
				who = e.Ref
				text = cleanWorkerEventText(e.Text, e.Ref)
			}
			targetID := ""
			if isVisibleTimelineEvent(e) {
				targetID = e.ID
			} else if worker != "" {
				targetID, _ = sp.workerTriggerEntryLocked(&Trigger{Thread: e.Thread, At: e.At}, worker)
			}
			return &Quote{Entry: targetID, Worker: worker, Who: who, Text: clip(text, 600)}
		}
		return nil
	}
	if q := entryQuote(id, true); q != nil {
		return q
	}
	t := sp.findTriggerLocked(id)
	if t == nil {
		return nil
	}
	switch t.Source {
	case "chat":
		if q := entryQuote(t.Ref, false); q != nil {
			return q
		}
		e := sp.findEntryLocked(t.Ref)
		// A task may finish after its originating message was deleted. Never
		// reconstruct that quote from the router's original trigger payload.
		if e == nil && isValidEntryID(t.Ref) {
			return nil
		}
		if e != nil && e.Role == "collie" && e.Pick != nil && e.Pick.State == "picked" && e.Pick.Text != "" {
			return &Quote{Entry: e.ID, Who: "你选择了", Text: "「" + e.Pick.Text + "」"}
		}
		return &Quote{Who: "你", Text: humanText(t.Text)}
	case "timer":
		return &Quote{Who: "定时", Text: t.Text}
	case "system":
		if _, rKinds := timerRunTargetsForTrigger(t); len(rKinds) > 0 {
			return &Quote{Who: "定时", Text: routineQuoteLabel(t.Ref)}
		}
	case "webhook:feishu":
		if strings.HasPrefix(strings.TrimSpace(t.Text), feishuGroupFeedbackTag) {
			who := "群反馈"
			if from := strings.TrimSpace(t.From); from != "" {
				who = "群反馈·" + from
			}
			body := strings.TrimSpace(t.Text)
			if idx := strings.Index(body, "\n反馈内容：\n"); idx >= 0 {
				body = strings.TrimSpace(body[idx+len("\n反馈内容：\n"):])
			}
			for _, cut := range []string{"\n\n[群聊最近上下文]", "\n\n[受控回群"} {
				if idx := strings.Index(body, cut); idx >= 0 {
					body = strings.TrimSpace(body[:idx])
				}
			}
			return &Quote{Who: who, Text: clip(oneLine(body), 300)}
		}
	}
	if strings.HasPrefix(t.Source, "peer:") {
		if q := formatPeerTriggerQuote(t); q != nil {
			return q
		}
	}
	name := t.Ref
	if name == "" {
		name = t.From
	}
	w := sp.st.Workers[name]
	if w != nil || (t.Source == "worker" && name != "") {
		entryID, linked := sp.workerTriggerEntryLocked(t, name)
		text := workerQuoteText(t, linked, w, name)
		if text == "" {
			return nil
		}
		return &Quote{Entry: entryID, Worker: name, Who: name, Text: text}
	}
	return nil
}

// singleTurnWorkerLocked returns the unique worker name driving the Router's
// active delivered turn on thread when the turn contains only triggers from
// that single worker (ignoring silent system housekeeping). Mixed turns
// (human chat, multiple workers, timers, routines, webhooks, peers — including
// non-worker triggers mid-flight in routerDelivering) or topic conflicts return
// "" so replies never guess across parallel work.
func (sp *Super) singleTurnWorkerLocked(thread, replyTopic string) string {
	if sp == nil || sp.st == nil || len(sp.routerTurnTriggers) == 0 {
		return ""
	}
	wantThread := normalizeThreadID(thread)
	tp := cleanTopic(replyTopic)
	var uniqueWorker string
	for _, tid := range sp.routerTurnTriggers {
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Status == "ignored" || t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			continue
		}
		if normalizeThreadID(t.Thread) != wantThread {
			return ""
		}
		var wName string
		if t.Source == "worker" {
			wName = strings.TrimSpace(t.Ref)
			if wName == "" {
				wName = strings.TrimSpace(t.From)
			}
		} else if t.Source == "system" && t.From == "watchdog" {
			wName = strings.TrimSpace(t.Ref)
		} else {
			return ""
		}
		if wName == "" {
			return ""
		}
		if tp != "" {
			wTopic := cleanTopic(t.Topic)
			if wTopic == "" {
				wTopic = sp.workerEventTopicLocked(t.Source, t.From, t.Ref)
			}
			if topicsConflict(wTopic, tp) {
				return ""
			}
		}
		if uniqueWorker == "" {
			uniqueWorker = wName
		} else if uniqueWorker != wName {
			return ""
		}
	}
	if uniqueWorker == "" {
		return ""
	}
	for tid, delivering := range sp.routerDelivering {
		if !delivering || contains(sp.routerTurnTriggers, tid) {
			continue
		}
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Status == "ignored" || t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			continue
		}
		if t.Source == "worker" || (t.Source == "system" && t.From == "watchdog") {
			continue
		}
		return ""
	}
	return uniqueWorker
}

// workerProvenanceQuoteLocked builds a provenance Quote for a background
// worker when --re was omitted: prefer tracing the worker's OriginEntry to its
// originating chat message; when no origin exists, fall back to a lightweight
// worker-label quote so UI/multi-end renderers show `topic · <worker label>`
// without ever inventing a fake link to an unrelated sibling message.
func (sp *Super) workerProvenanceQuoteLocked(workerName, replyTopic string, explicit bool) (*Quote, string) {
	name := strings.TrimSpace(workerName)
	if name == "" || sp == nil || sp.st == nil {
		return nil, ""
	}
	w := sp.st.Workers[name]
	if w == nil {
		if explicit {
			return nil, "--worker " + name + " is not a worker I know; the reply went out without it"
		}
		return nil, ""
	}
	tp := cleanTopic(replyTopic)
	if !explicit && tp != "" && topicsConflict(sp.workerTopicLocked(name), tp) {
		return nil, ""
	}
	hq := sp.humanOriginQuoteLocked(name)
	if hq == nil {
		if origID := strings.TrimSpace(w.OriginEntry); origID != "" {
			if orig := sp.findEntryLocked(origID); orig != nil && orig.Role == "collie" {
				hq = sp.quoteLocked(orig.ID)
			}
		}
	}
	if hq != nil {
		if !explicit && tp != "" && hq.Entry != "" {
			if orig := sp.findEntryLocked(hq.Entry); orig != nil {
				if topicsConflict(sp.effectiveEntryTopicDisplayLocked(orig), tp) ||
					(isExternalEntry(orig) && sp.topicConflictsWithExternalEntryLocked(tp, orig)) {
					return nil, ""
				}
			}
		}
		return hq, ""
	}
	lbl := cleanWorkerLabel(w.Label)
	if lbl == "" {
		lbl = w.Name
	}
	return &Quote{Worker: w.Name, Who: lbl}, ""
}

// autoExternalSourceQuoteLocked implements a conservative fallback for unquoted
// Collie replies (`collie reply` without --re) in chat:main. When the router
// omits --re while answering an external inbound message carrying a valid
// source_url, this inherits its quote so the UI Copy & open button resolves.
//
// Guardrails against false attachment:
//   - Only inspects chat:main (caller guarantees empty reID and own src.URL).
//   - Stops at the very latest human (`role == "user"`) entry in chat:main; if
//     that entry is in-place or lacks a valid source_url, returns nil (never
//     skips past a newer non-external human message to an older external one).
//   - Enforces autoSourceReMaxAge so stale external messages are never linked.
//   - Hard prerequisite 1: latestUser's chat trigger (or a silent option pick
//     trigger linked to latestUser) MUST actually be delivered into the current
//     sp.routerTurnTriggers batch; freshly queued / undelivered external
//     messages are never stolen by an in-flight earlier turn.
//   - Hard prerequisite 2: rejects when sp.routerTurnTriggers contains only
//     non-human triggers or any conflicting trigger in the same batch (timer,
//     routine, webhook, peer, unrelated chat, or unrelated worker/watchdog),
//     when an unrelated silent option pick or delivered trigger supersedes
//     latestUser, or when replyTopic points to an unrelated existing topic.
func (sp *Super) autoExternalSourceQuoteLocked(now time.Time, replyTopic string) *Quote {
	if len(sp.routerTurnTriggers) == 0 {
		return nil
	}
	var latestUser *Entry
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || normalizeThreadID(e.Thread) != mainThread {
			continue
		}
		if e.Role == "user" {
			latestUser = e
			break
		}
	}
	if latestUser == nil || latestUser.ID == "" || latestUser.InPlace {
		return nil
	}
	sm := cleanSourceMeta(SourceMeta{
		Label:   latestUser.SourceLabel,
		URL:     latestUser.SourceURL,
		Handoff: latestUser.SourceHandoff,
	})
	if sm.URL == "" {
		return nil
	}
	if !now.IsZero() && !latestUser.At.IsZero() && now.Sub(latestUser.At) > autoSourceReMaxAge {
		return nil
	}

	isLinkedToLatestUser := func(entryID string) bool {
		return sp.isLinkedToEntryLocked(entryID, latestUser.ID)
	}

	// Guard against a silent --opt pick on an unrelated earlier card after latestUser.
	if !latestUser.At.IsZero() {
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			e := sp.st.Entries[i]
			if e == nil || e.Role != "collie" || normalizeThreadID(e.Thread) != mainThread {
				continue
			}
			if e.Pick == nil || (e.Pick.State != "picked" && e.Pick.State != "custom") {
				continue
			}
			if !e.Pick.At.IsZero() && e.Pick.At.After(latestUser.At) && !isLinkedToLatestUser(e.ID) {
				return nil
			}
		}
	}

	// Locate latestUser's chat trigger in sp.st.Triggers.
	uTrigIdx := -1
	var uTrig *Trigger
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		t := sp.st.Triggers[i]
		if t == nil || t.Source != "chat" {
			continue
		}
		ref := strings.TrimSpace(t.Ref)
		if ref == "" {
			ref = strings.TrimSpace(t.Entry)
		}
		if ref == latestUser.ID {
			uTrigIdx = i
			uTrig = t
			break
		}
	}

	findTriggerIdx := func(tid string) (*Trigger, int) {
		for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
			if t := sp.st.Triggers[i]; t != nil && t.ID == tid {
				return t, i
			}
		}
		return sp.findTriggerLocked(tid), -1
	}

	isWorkerTimer := func(timerID string) bool {
		if timerID == "" {
			return false
		}
		for _, tm := range sp.st.Timers {
			if tm != nil && tm.ID == timerID {
				return tm.Target != "" && tm.Target != routerName
			}
		}
		return false
	}

	isWorkerTriggerRelated := func(t *Trigger, trigIdx int) bool {
		if t == nil {
			return false
		}
		name := strings.TrimSpace(t.Ref)
		if name == "" && t.Source == "worker" {
			name = strings.TrimSpace(t.From)
		}
		w := sp.st.Workers[name]
		if w == nil || w.CreatedAt.IsZero() || (!latestUser.At.IsZero() && w.CreatedAt.Before(latestUser.At)) {
			return false
		}
		// A worker spawned for latestUser cannot emit a trigger before latestUser's trigger.
		if uTrigIdx >= 0 && trigIdx >= 0 && trigIdx <= uTrigIdx {
			return false
		}
		if uTrig != nil && (uTrigIdx < 0 || trigIdx < 0) {
			if idNum(t.ID) > 0 && idNum(uTrig.ID) > 0 && idNum(t.ID) <= idNum(uTrig.ID) {
				return false
			}
		}
		if w.OriginEntry != "" {
			if !isLinkedToLatestUser(w.OriginEntry) {
				return false
			}
		} else {
			if w.CreatedBy != "" && !isRouterCreatedBy(w.CreatedBy) {
				return false
			}
			if wtp := cleanTopic(w.Topic); wtp != "" {
				if cleanTopic(latestUser.Topic) == "" || topicsConflict(wtp, latestUser.Topic) {
					return false
				}
			}
		}
		if wtp := cleanTopic(w.Topic); wtp != "" {
			if topicsConflict(wtp, latestUser.Topic) || topicsConflict(wtp, replyTopic) {
				return false
			}
		}
		return true
	}

	// Hard prerequisite 1 + batch conflict guard: latestUser's chat trigger (or
	// a silent pick trigger linked to latestUser) must actually be delivered in
	// sp.routerTurnTriggers, and the same delivered turn batch must not contain
	// any conflicting trigger (regardless of whether it arrived before or after
	// latestUser).
	deliveredLatestUserChat := false
	for _, tid := range sp.routerTurnTriggers {
		t, trigIdx := findTriggerIdx(tid)
		if t == nil || t.Status == "ignored" {
			continue
		}
		if t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		switch {
		case t.Source == "chat":
			if normalizeThreadID(t.Thread) != mainThread {
				return nil
			}
			ref := strings.TrimSpace(t.Ref)
			if ref == "" {
				ref = strings.TrimSpace(t.Entry)
			}
			if isLinkedToLatestUser(ref) {
				deliveredLatestUserChat = true
			} else {
				return nil
			}
		case t.Source == "system":
			if strings.HasPrefix(t.From, "routine:") {
				return nil
			}
			if t.From == "watchdog" && !isWorkerTriggerRelated(t, trigIdx) {
				return nil
			}
		case t.Source == "timer":
			if !isWorkerTimer(t.Ref) {
				return nil
			}
		case strings.HasPrefix(t.Source, "webhook:") || strings.HasPrefix(t.Source, "peer:"):
			return nil
		case t.Source == "worker":
			if !isWorkerTriggerRelated(t, trigIdx) {
				return nil
			}
		default:
			return nil
		}
	}
	if !deliveredLatestUserChat {
		return nil
	}

	// Guard against conflicting router triggers arriving after latestUser.
	for i := len(sp.st.Triggers) - 1; i >= 0; i-- {
		if uTrigIdx >= 0 && i <= uTrigIdx {
			break
		}
		t := sp.st.Triggers[i]
		if t == nil || t.Status == "ignored" {
			continue
		}
		if uTrigIdx < 0 {
			if latestUser.At.IsZero() || t.At.IsZero() || !t.At.After(latestUser.At) {
				continue
			}
		}
		// Skip triggers directed exclusively at workers (never delivered to router).
		if t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		switch {
		case t.Source == "chat":
			// A newer chat trigger (even while still queued, e.g. a silent pick)
			// for an unrelated entry supersedes latestUser.
			ref := strings.TrimSpace(t.Ref)
			if ref == "" {
				ref = strings.TrimSpace(t.Entry)
			}
			if !isLinkedToLatestUser(ref) {
				return nil
			}
		case t.Source == "system":
			// Ignore silent ROUTER.md reload and worker spawn briefs; block
			// delivered scheduled routine briefings and unrelated watchdog alerts.
			if strings.HasPrefix(t.From, "routine:") && t.Status == "delivered" {
				return nil
			}
			if t.From == "watchdog" && t.Status == "delivered" && !isWorkerTriggerRelated(t, i) {
				return nil
			}
		case t.Source == "timer":
			if t.Status == "delivered" && !isWorkerTimer(t.Ref) {
				return nil
			}
		case strings.HasPrefix(t.Source, "webhook:") || strings.HasPrefix(t.Source, "peer:"):
			if t.Status == "delivered" {
				return nil
			}
		case t.Source == "worker":
			if t.Status == "delivered" && !isWorkerTriggerRelated(t, i) {
				return nil
			}
		}
	}

	// Hard prerequisite 2 (topic guard): refuse to attach an external message
	// when the reply explicitly targets an unrelated existing topic.
	if tp := cleanTopic(replyTopic); tp != "" && sp.topicConflictsWithExternalEntryLocked(tp, latestUser) {
		return nil
	}

	return &Quote{
		Entry:         latestUser.ID,
		Who:           "你",
		Text:          humanText(latestUser.Text),
		SourceLabel:   sm.Label,
		SourceURL:     sm.URL,
		SourceHandoff: sm.Handoff,
	}
}

const (
	// replyToQuoteClipRunes bounds the quoted earlier message text attached to a
	// reply-to prompt (in runes, not bytes) so multi-turn CJK/English discussions
	// retain enough context.
	replyToQuoteClipRunes = 800
	// silentPickTargetClipRunes bounds the referenced Collie card text (in runes)
	// in a silent option-pick trigger envelope.
	silentPickTargetClipRunes = 500
)

func clipQuoteRunes(s string, maxRunes int) string {
	return clipRunesPreserveLines(strings.TrimSpace(s), maxRunes)
}

// formatReplyQuoteContext builds the bracketed reply context header prepended to
// a human chat trigger sent to the Router, distinguishing user-selected excerpts
// from whole-message replies while preserving legacy formatting verbatim.
func formatReplyQuoteContext(re *Quote) string {
	if re == nil {
		return ""
	}
	if re.Excerpt {
		excerpt := cleanQuoteExcerpt(re.Text)
		if excerpt != "" {
			if re.Who == "你" {
				return "[In reply to an excerpt from what the human said earlier: \"" + excerpt + "\"]"
			}
			return "[In reply to an excerpt from what you said earlier: \"" + excerpt + "\"]"
		}
	}
	if re.Who == "你" {
		return "[In reply to what the human said earlier: \"" + clipQuoteRunes(re.Text, replyToQuoteClipRunes) + "\"]"
	}
	return "[In reply to what you said earlier: \"" + clipQuoteRunes(re.Text, replyToQuoteClipRunes) + "\"]"
}

// collieQuoteLocked is a message of Collie's you answer, as a Quote.
func (sp *Super) collieQuoteLocked(id string) *Quote {
	if id == "" {
		return nil
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if e := sp.st.Entries[i]; e.ID == id && e.Role == "collie" {
			sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
			return &Quote{
				Entry:         e.ID,
				Who:           "Collie",
				Text:          clipQuoteRunes(e.Text, replyToQuoteClipRunes),
				SourceLabel:   sm.Label,
				SourceURL:     sm.URL,
				SourceHandoff: sm.Handoff,
			}
		}
	}
	if sp.db != nil {
		var raw, colSourceLabel, colSourceURL string
		var colSourceHandoff int
		var e Entry
		if sp.db.QueryRow(`SELECT data, source_label, source_url, source_handoff FROM entries WHERE id = ?`, id).Scan(&raw, &colSourceLabel, &colSourceURL, &colSourceHandoff) == nil &&
			json.Unmarshal([]byte(raw), &e) == nil && e.Role == "collie" {
			if e.SourceLabel == "" {
				e.SourceLabel = colSourceLabel
			}
			if e.SourceURL == "" {
				e.SourceURL = colSourceURL
			}
			if !e.SourceHandoff && colSourceHandoff != 0 {
				e.SourceHandoff = true
			}
			sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
			return &Quote{
				Entry:         e.ID,
				Who:           "Collie",
				Text:          clipQuoteRunes(e.Text, replyToQuoteClipRunes),
				SourceLabel:   sm.Label,
				SourceURL:     sm.URL,
				SourceHandoff: sm.Handoff,
			}
		}
	}
	return nil
}

// sayQuoteLocked resolves a chat message the human is replying to (either
// Collie's message or an earlier message of their own, e.g. continuing a reply
// thread whose latest node is a user message).
func (sp *Super) sayQuoteLocked(id string) *Quote {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	e := sp.findEntryLocked(id)
	if e == nil {
		return nil
	}
	sm := cleanSourceMeta(SourceMeta{Label: e.SourceLabel, URL: e.SourceURL, Handoff: e.SourceHandoff})
	switch e.Role {
	case "collie":
		return &Quote{
			Entry:         e.ID,
			Who:           "Collie",
			Text:          clipQuoteRunes(e.Text, replyToQuoteClipRunes),
			SourceLabel:   sm.Label,
			SourceURL:     sm.URL,
			SourceHandoff: sm.Handoff,
		}
	case "user":
		return &Quote{
			Entry:         e.ID,
			Who:           "你",
			Text:          humanText(e.Text),
			SourceLabel:   sm.Label,
			SourceURL:     sm.URL,
			SourceHandoff: sm.Handoff,
		}
	default:
		return nil
	}
}
