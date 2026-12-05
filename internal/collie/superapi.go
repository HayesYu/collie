package collie

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

func (s *Server) superRoutes(mux *http.ServeMux) {
	api := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.auth(h)) }
	api("GET /api/super", s.superSnapshot)
	api("GET /api/super/events", s.superEvents)
	api("POST /api/super/say", s.superSay)
	api("POST /api/super/reply", s.superReply)
	api("POST /api/super/dismiss", s.superDismiss)
	api("POST /api/super/dismiss-all", s.superDismissAll)
	api("POST /api/super/apply-recommended", s.superApplyRecommended)
	api("POST /api/super/later", s.superLater)
	api("POST /api/super/pin", s.superPin)
	api("POST /api/chat/read", s.superMarkRead)
	api("POST /api/chat/clap", s.superClap)
	api("POST /api/chat/downvote", s.superDownvote)
	api("POST /api/super/spawn", s.superSpawn)
	api("POST /api/super/send", s.superSend)
	api("POST /api/super/report", s.superReport)
	api("POST /api/super/subscribe", s.superSubscribe)
	api("POST /api/super/stop", s.superStop)
	api("POST /api/super/answer", s.superAnswer)
	api("GET /api/super/show/{id}", s.superShow)
	api("GET /api/super/worker/{name}", s.superWorker)
	api("GET /api/super/list", s.superList)
	api("GET /api/super/triggers", s.superTriggers)
	api("GET /api/super/timers", s.superTimers)
	api("POST /api/super/timers", s.superAddTimer)
	api("POST /api/super/timers/{id}/delete", s.superDeleteTimer)
	api("GET /api/super/settings", s.superSettings)
	api("POST /api/super/settings", s.superSaveSettings)
	api("POST /api/super/seen", s.superSeen)
	api("POST /api/super/typing", s.superTyping)
	api("GET /api/super/lark", s.superLark)
	api("GET /api/super/earlier", s.superEarlier)
	api("GET /api/super/search", s.superSearch)
	api("GET /api/super/notebook", s.superNotebook)
	api("GET /api/super/memory", s.superMemory)
	api("GET /api/super/memory/file", s.superMemoryFile)
	api("GET /api/super/memory/done", s.superMemoryDone)
	api("GET /api/super/memory/search", s.superMemorySearch)
	api("POST /api/super/memory", s.superSaveMemory)
	api("GET /api/memory/export", s.memoryExport)
	api("POST /api/memory/import", s.memoryImport)
	api("POST /api/super/dream", s.superDream)
	api("POST /api/super/handover", s.superHandover)
	api("POST /api/super/router/restart", s.superRestartRouter)
	api("GET /api/super/engines", s.superRouterEngines)
	api("POST /api/super/router/engine", s.superSwitchRouterEngine)
	api("POST /api/super/router/recover", s.superRecoverRouter)
	api("GET /api/super/onboarding", s.superOnboarding)
	api("POST /api/super/onboarding/detect", s.superOnboardingDetect)
	api("GET /api/super/integrations", s.superIntegrations)
	api("POST /api/super/integrations/{kind}", s.superSaveIntegration)
	api("POST /api/super/integrations/{kind}/test", s.superTestIntegration)
	api("POST /api/super/integrations/{kind}/sample", s.superSampleIntegration)
	api("GET /api/super/integrations/{kind}/probe", s.superProbeIntegration)
	api("POST /api/super/integrations/{kind}/probe", s.superProbeIntegration)
	api("POST /api/super/integrations/feishu/pair", s.superFeishuPair)
	api("POST /api/super/integrations/feishu/onboard", s.superFeishuOnboardStart)
	api("GET /api/super/integrations/feishu/onboard", s.superFeishuOnboardStatus)
	api("DELETE /api/super/integrations/feishu/onboard", s.superFeishuOnboardCancel)
	api("POST /api/super/integrations/feishu/reply", s.superFeishuReply)
	api("POST /api/super/integrations/{kind}/comment", s.superForgeComment)
	api("POST /api/super/notify/test", s.superTestNotify)
	s.localPluginRoutes(mux)
	mux.HandleFunc("POST /hooks/{source}", s.webhook)
}

// ---------------------------------------------------------------- snapshot

type routerView struct {
	Alive  bool   `json:"alive"`
	Status string `json:"status"`
	PaneID string `json:"pane_id,omitempty"`
	Kind   string `json:"kind"`
	// QuotaKind is the resolved /api/quota agent kind backing the active router
	// session (e.g. a standalone plugin ID or shared provider/gateway kind even
	// when Kind reflects a native detect_as process kind).
	QuotaKind string `json:"quota_kind,omitempty"`
	// How full its context is (percent), and when it rotates to a fresh session.
	Context  int `json:"context,omitempty"`
	RotateAt int `json:"rotate_at"`
	// Exact token usage behind Context, for the header popover.
	ContextUsed   int  `json:"context_used,omitempty"`
	ContextWindow int  `json:"context_window,omitempty"`
	Handover      bool `json:"handover,omitempty"`
	Dreaming      bool `json:"dreaming,omitempty"`
	// It has already replied this turn, and is only wrapping up (memory…).
	Replied bool `json:"replied,omitempty"`
	// QueuedChat is true when at least one human chat message is queued (or just
	// delivered and awaiting router pickup) independently of the active turn.
	QueuedChat bool `json:"queued_chat,omitempty"`
	// TurnKind distinguishes human-chat turns ("chat") from background worker/timer/system turns ("background").
	TurnKind string `json:"turn_kind,omitempty"`
	// Activity is "retrying" only while the router is silently retrying a failed
	// human chat turn; normal thinking copy rotates client-side. Never persisted
	// to Entries or pushed to Feishu.
	Activity string `json:"activity,omitempty"`
	// SilentAck is an ephemeral signal broadcast for ~15s after a human chat
	// turn settles cleanly without a Collie reply, letting live clients play
	// the brief in-place "Noted" transition.
	SilentAck *routerSilentAckState `json:"silent_ack,omitempty"`
	// The model and effort it runs with ("" = the agent's own default), and
	// whether the settings have changed since it started.
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Pending bool   `json:"pending,omitempty"`
	// Error is the classified last router launch/turn failure for the Style A
	// onboarding fail state; nil once the router is healthy or a switch/restart
	// clears it.
	Error *RouterErrorView `json:"error,omitempty"`
	// FallbackActive is true while the router is temporarily running on the
	// configured fallback after deterministic quota exhaustion; PrimaryKind and
	// PrimaryModel retain the user's original preference so the header can offer
	// a one-click return once quota resets.
	FallbackActive bool   `json:"fallback_active,omitempty"`
	PrimaryKind    string `json:"primary_kind,omitempty"`
	PrimaryModel   string `json:"primary_model,omitempty"`
}

type routerSilentAckState struct {
	Seq     uint64    `json:"seq"`
	Entries []string  `json:"entries,omitempty"`
	At      time.Time `json:"at"`
}

const routerSilentAckTTL = 15 * time.Second

type superView struct {
	Router  routerView `json:"router"`
	Entries []*Entry   `json:"entries"`
	Earlier bool       `json:"earlier,omitempty"` // older chat than Entries: /api/super/earlier
	// Pending: active Collie --opt and --check messages in chat:main (within 24h).
	Pending []PendingItem `json:"pending"`
	// Pinned: messages in chat:main manually pinned by the human (separate from Pending).
	Pinned []PinnedItem `json:"pinned"`
	// Topics: compact summaries for recent chat:main topics extending before Entries[0].
	Topics []SuperTopicView `json:"topics,omitempty"`
	// LastReadEntryID: persisted main-chat read watermark shared across devices.
	LastReadEntryID string    `json:"last_read_entry_id,omitempty"`
	Workers         []*Worker `json:"workers"`
	Queued          int       `json:"queued"`
	// QueuedRouter: those waiting for Collie itself, not for a worker.
	QueuedRouter int  `json:"queued_router"`
	Paused       bool `json:"paused"`
	// Follow: the next time Collie set itself to look at something again.
	Follow *followView `json:"follow,omitempty"`
	// TimersCount: total number of enabled scheduled timers for sidebar overview.
	TimersCount int `json:"timers_count,omitempty"`
	// IntegrationsSummary: live counts of connected/error integrations for sidebar & UI badges.
	IntegrationsSummary *IntegrationsSummary `json:"integrations_summary,omitempty"`
	// PeersSummary: live counts of paired peer hubs for UI card & SSE updates.
	PeersSummary *PeersSummary `json:"peers_summary,omitempty"`
	// PluginsSummary: cached counts of local plugins for sidebar & UI badges.
	PluginsSummary *LocalPluginsSummary `json:"plugins_summary,omitempty"`
	// PairedBrowsers: count of paired phone/browser devices (used to suppress desktop-only mobile connect nudges).
	PairedBrowsers int `json:"paired_browsers,omitempty"`
	// NotifyConfigured: true when a legacy webhook or Lark notification channel is configured.
	NotifyConfigured bool `json:"notify_configured,omitempty"`
}

type followView struct {
	Next     time.Time `json:"next"`
	NextText string    `json:"next_text"` // what it will look at then
}

const (
	// Ended workers stay in superView for 12h so sidebar/thread links keep their
	// short task summaries without shipping multi-kilobyte historical prompts or
	// final reports on every SSE tick. Full details remain in store and `collie show`.
	endedWorkerTaskMaxRunes       = 400
	endedWorkerLastReportMaxRunes = 240
)

func clipWorkerSummaryRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return strings.TrimRight(s[:i], " \t\r\n") + "…"
		}
		n++
	}
	return s
}

func slimEndedWorkerView(cp *Worker) {
	if cp == nil {
		return
	}
	if cp.Ended || cp.Status == "gone" || cp.Status == "stopped" {
		cp.Task = clipWorkerSummaryRunes(cp.Task, endedWorkerTaskMaxRunes)
		if rep := clipWorkerSummaryRunes(cp.LastReport, endedWorkerLastReportMaxRunes); rep != cp.LastReport {
			cp.LastReport = rep
			cp.LastReportClipped = true
		}
		if errTxt := clipWorkerSummaryRunes(cp.LastError, endedWorkerLastReportMaxRunes); errTxt != cp.LastError {
			cp.LastError = errTxt
			cp.LastErrorClipped = true
		}
	}
}

func (s *Server) superState(ctx context.Context) superView {
	live, _ := s.sup.liveAgents(ctx)
	return s.superStateWithLive(live)
}

func (s *Server) superStateWithLive(live map[string]liveAgent) superView {
	sp := s.sup
	var pluginsSum *LocalPluginsSummary
	if sp.plugins != nil {
		ps := sp.plugins.Summary()
		pluginsSum = &ps
	}
	sp.mu.Lock()
	st := sp.st.Settings
	eff := sp.effectiveRouterSettingsLocked()
	v := superView{Router: routerView{Kind: eff.RouterKind, Status: "asleep"}, Paused: st.Paused}
	liveRouter, routerAlive := live[routerName]
	if routerAlive {
		v.Router = routerView{Alive: true, Status: liveRouter.Status, PaneID: liveRouter.Pane, Kind: liveRouter.Kind}
	} else if sp.routerLaunching {
		v.Router.Status = "starting"
	}
	activeRouterKind := sp.routerActiveAgentKindLocked(v.Router.Alive, v.Router.Kind, eff)
	effEngineOverrides := cloneEngineOverrides(eff.EngineOverrides)
	effAskPermissions := eff.AskPermissions
	v.Router.Context, v.Router.RotateAt, v.Router.Handover = sp.routerUsage.Pct(), sp.rotateAtLocked(), sp.handover != nil
	v.Router.ContextUsed, v.Router.ContextWindow = sp.routerUsage.Used, sp.routerUsage.Window
	if v.Router.ContextWindow <= 0 && routerAlive {
		if obs := sp.routerObservedWindowLocked(liveRouter.Pane, liveRouter.Session).effectiveWindow(); obs > 0 {
			v.Router.ContextWindow = obs
		}
	}
	v.Router.Dreaming = sp.dream != nil
	routerEff := effectiveEffort(eff.RouterKind, eff.RouterModel, eff.RouterEffort)
	v.Router.Model, v.Router.Effort = eff.RouterModel, routerEff
	v.Router.Error = sp.routerErr
	if fb := sp.routerFallbackLocked(); fb != nil && fb.Active {
		v.Router.FallbackActive = true
		v.Router.PrimaryKind = normalizeRouterWebKind(sp.st.Settings.RouterKind)
		v.Router.PrimaryModel = sp.st.Settings.RouterModel
	}
	if v.Router.Alive {
		if run := sp.routerRunLocked(); run != nil {
			v.Router.Model, v.Router.Effort = run[0], run[1]
		} else if launch := sp.routerLaunchLocked(); launch != nil {
			v.Router.Model, v.Router.Effort = launch.Model, launch.Effort
		}
		v.Router.Pending = sp.routerPendingLocked(v.Router.Kind, eff)
	}
	if sp.dream != nil {
		v.Router.Status = "dreaming"
	}
	const (
		superDefaultEntries      = 60
		superUnreadMaxEntries    = 180
		superUnreadContextBefore = 10
	)
	es := sp.st.Entries
	start := 0
	if len(es) > superDefaultEntries {
		start = len(es) - superDefaultEntries
		if curN := idNum(sp.st.LastReadEntryID); curN > 0 && idNum(es[start].ID) > curN {
			minStart := max(0, len(es)-superUnreadMaxEntries)
			target := start
			for i := start - 1; i >= minStart; i-- {
				target = i
				if idNum(es[i].ID) <= curN {
					break
				}
			}
			start = max(minStart, target-superUnreadContextBefore)
		}
		if start > 0 {
			es = es[start:]
			v.Earlier = true
		}
	}
	now := sp.now()
	v.Entries = append([]*Entry{}, es...)
	v.Pending = sp.pendingLocked(now)
	if v.Pending == nil {
		v.Pending = []PendingItem{}
	}
	v.Pinned = sp.pinnedLocked()
	if v.Pinned == nil {
		v.Pinned = []PinnedItem{}
	}
	if start > 0 {
		v.Topics = sp.superTopicsLocked(now, start, v.Pending)
	}
	v.LastReadEntryID = sp.st.LastReadEntryID
	silencedByPane, silencedByName := sp.workerBlockedSilencedSetLocked(now)
	v.Workers = []*Worker{}
	for _, w := range sp.st.Workers {
		if !w.Ended || time.Since(w.CreatedAt) < 12*time.Hour {
			cp := *w
			cp.AskSilenced = !cp.Ended && cp.Status == "blocked" && (silencedByPane[cp.PaneID] || silencedByName[cp.Name])
			slimEndedWorkerView(&cp)
			v.Workers = append(v.Workers, &cp)
		}
	}
	sort.Slice(v.Workers, func(i, j int) bool {
		if !v.Workers[i].CreatedAt.Equal(v.Workers[j].CreatedAt) {
			return v.Workers[i].CreatedAt.After(v.Workers[j].CreatedAt)
		}
		if v.Workers[i].Name != v.Workers[j].Name {
			return v.Workers[i].Name < v.Workers[j].Name
		}
		return v.Workers[i].PaneID < v.Workers[j].PaneID
	})
	v.Follow = sp.followLocked()
	for _, t := range sp.st.Timers {
		if t.Enabled {
			v.TimersCount++
		}
	}
	if sp.integrations != nil {
		sum := sp.integrations.Summary()
		v.IntegrationsSummary = &sum
	}
	if sp.peers != nil {
		psum := sp.peers.Summary()
		v.PeersSummary = &psum
	}
	if pluginsSum != nil {
		v.PluginsSummary = pluginsSum
	}
	if st.NotifyLark || strings.TrimSpace(st.NotifyWebhook) != "" {
		v.NotifyConfigured = true
	}
	if s.auths != nil {
		for _, d := range s.auths.list() {
			if d.Kind != "machine" {
				v.PairedBrowsers++
			}
		}
	}
	hasQueuedChat := false
	queuedChatEntries := map[string]bool{}
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" {
			v.Queued++
			if len(t.Targets) == 0 || slices.Contains(t.Targets, routerName) {
				v.QueuedRouter++
				if t.Source == "chat" {
					hasQueuedChat = true
					if eid := chatTriggerEntryID(t); eid != "" {
						queuedChatEntries[eid] = true
					}
				}
			}
		}
	}
	retrying := sp.routerRetrying && v.Router.Alive && !v.Router.Dreaming && !v.Router.Handover && (v.Router.Status == "idle" || v.Router.Status == "done")
	if retrying {
		v.Router.Status = "working"
	}
	replied, turnKind, pendingAckChat := sp.routerChatTurnStateLocked(v.Router.Status, retrying, hasQueuedChat, queuedChatEntries)
	v.Router.Replied = replied
	v.Router.TurnKind = turnKind
	v.Router.QueuedChat = hasQueuedChat || pendingAckChat
	if retrying && v.Router.TurnKind == "chat" && !v.Router.Replied && !v.Router.Dreaming && !v.Router.Handover {
		v.Router.Activity = routerActivityRetrying
	}
	if sp.routerSilentAck != nil && now.Sub(sp.routerSilentAck.At) <= routerSilentAckTTL && !v.Router.QueuedChat && v.Router.TurnKind != "chat" && !v.Router.Dreaming && !v.Router.Handover {
		sa := *sp.routerSilentAck
		if len(sp.routerSilentAck.Entries) > 0 {
			sa.Entries = append([]string(nil), sp.routerSilentAck.Entries...)
		}
		v.Router.SilentAck = &sa
	}
	sp.mu.Unlock()
	v.Router.QuotaKind = s.resolveRouterQuotaKind(activeRouterKind, effEngineOverrides)
	if v.Router.ContextWindow <= 0 {
		if cfgWin := s.resolveConfiguredRouterWindow(activeRouterKind, v.Router.Model, effEngineOverrides, effAskPermissions).effectiveWindow(); cfgWin > 0 {
			v.Router.ContextWindow = cfgWin
		}
	}
	return v
}

func chatTriggerEntryID(t *Trigger) string {
	if t == nil {
		return ""
	}
	if id := strings.TrimSpace(t.Entry); id != "" {
		return id
	}
	return strings.TrimSpace(t.Ref)
}

func isCollieChatReplyEntry(e *Entry) bool {
	if e == nil || e.Role != "collie" {
		return false
	}
	if len(e.SwitchOptions) > 0 || e.Tone == "peer-note" {
		return false
	}
	return true
}

func collieReplyTargetsNonChat(c *Entry, entryIdx map[string]int, entries []*Entry) bool {
	if c == nil || c.Re == nil {
		return false
	}
	if strings.TrimSpace(c.Re.Worker) != "" {
		return true
	}
	reEntry := strings.TrimSpace(c.Re.Entry)
	if reEntry != "" {
		if idx, ok := entryIdx[reEntry]; ok && idx >= 0 && idx < len(entries) {
			target := entries[idx]
			if target != nil {
				if target.Role == "event" {
					return true
				}
				if target.Role == "user" {
					return false
				}
				if target.Role == "collie" && target.Pick != nil {
					return false
				}
			}
		}
	}
	who := strings.TrimSpace(c.Re.Who)
	if who != "" && who != "你" && who != "你选择了" {
		return true
	}
	return false
}

func (sp *Super) collieReplyAnswersChatTriggerLocked(
	c *Entry, ci int, t *Trigger, ti int, u *Entry, eid string, afterEntryNum int64, asked time.Time,
	entryIdx map[string]int, entries []*Entry, chatEntryIDs map[string]bool,
) bool {
	if !isCollieChatReplyEntry(c) || t == nil {
		return false
	}
	if normalizeThreadID(c.Thread) != normalizeThreadID(t.Thread) {
		return false
	}
	if afterEntryNum > 0 {
		if cn := idNum(c.ID); cn > 0 && cn <= afterEntryNum {
			return false
		}
	}
	if ti >= 0 && u != nil {
		if ci <= ti {
			return false
		}
		if u.Role == "user" {
			if !u.At.IsZero() && !c.At.IsZero() && c.At.Before(u.At) {
				return false
			}
		} else {
			if !t.At.IsZero() && !c.At.IsZero() && c.At.Before(t.At) {
				return false
			}
			if u.Pick != nil && !u.Pick.At.IsZero() && !c.At.IsZero() && c.At.Before(u.Pick.At) {
				return false
			}
		}
	} else if !t.At.IsZero() && !c.At.IsZero() && c.At.Before(t.At) {
		return false
	}
	if c.Re != nil {
		reEntry := strings.TrimSpace(c.Re.Entry)
		if reEntry != "" {
			if eid != "" {
				if reEntry == eid {
					return true
				}
				if u != nil && u.Role == "user" && u.Re != nil && strings.TrimSpace(u.Re.Entry) == reEntry && !chatEntryIDs[reEntry] {
					if !asked.IsZero() && !c.At.IsZero() && c.At.Before(asked) {
						return false
					}
					return true
				}
				return false
			}
			if chatEntryIDs[reEntry] || collieReplyTargetsNonChat(c, entryIdx, entries) {
				return false
			}
			if !asked.IsZero() && !c.At.IsZero() && c.At.Before(asked) {
				return false
			}
			who := strings.TrimSpace(c.Re.Who)
			return who == "你" || who == "你选择了"
		}
		if collieReplyTargetsNonChat(c, entryIdx, entries) {
			return false
		}
		if !asked.IsZero() && !c.At.IsZero() && c.At.Before(asked) {
			return false
		}
		who := strings.TrimSpace(c.Re.Who)
		return ti < 0 && (who == "你" || who == "你选择了")
	}
	if !asked.IsZero() && !c.At.IsZero() && c.At.Before(asked) {
		return false
	}
	return true
}

func (sp *Super) hasCollieReplySinceLocked(asked time.Time) bool {
	if sp == nil || sp.st == nil || asked.IsZero() {
		return false
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil {
			continue
		}
		if e.At.Before(asked) {
			break
		}
		if isCollieChatReplyEntry(e) {
			return true
		}
	}
	return false
}

// markSilentAckTriggersLocked finds unanswered human chat:main triggers from
// the settled router turn, marks their corresponding user message or resolved
// decision receipt entries with SilentAck=true (persisted via SQLite), and
// returns the marked entry IDs. Background triggers (worker/timer/system/webhook)
// are ignored so they never receive a silent-ack paw or UI flash.
func (sp *Super) markSilentAckTriggersLocked(triggerIDs []string, asked time.Time, deliverAfter map[string]int64) []string {
	if sp == nil || sp.st == nil || len(triggerIDs) == 0 {
		return nil
	}
	entries := sp.st.Entries
	entryIdx := make(map[string]int, len(entries))
	for i, e := range entries {
		if e != nil && e.ID != "" {
			entryIdx[e.ID] = i
		}
	}
	var chatTrigs []*Trigger
	chatEntries := make(map[string]bool, len(triggerIDs))
	seenTrig := make(map[string]bool, len(triggerIDs))
	for _, tid := range triggerIDs {
		if tid == "" || seenTrig[tid] {
			continue
		}
		seenTrig[tid] = true
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Source != "chat" || normalizeThreadID(t.Thread) != mainThread || t.Status == "ignored" || t.Status == "queued" {
			continue
		}
		chatTrigs = append(chatTrigs, t)
		if eid := chatTriggerEntryID(t); eid != "" {
			chatEntries[eid] = true
		}
	}
	if len(chatTrigs) == 0 {
		return nil
	}
	var acked []string
	seenAck := make(map[string]bool, len(chatTrigs))
	markEntry := func(e *Entry) {
		if e == nil || e.ID == "" || normalizeThreadID(e.Thread) != mainThread {
			return
		}
		if !e.SilentAck {
			e.SilentAck = true
			sp.persistEntryMutationLocked(e)
		}
		if !seenAck[e.ID] {
			seenAck[e.ID] = true
			acked = append(acked, e.ID)
		}
	}
	for _, t := range chatTrigs {
		eid := chatTriggerEntryID(t)
		ti := -1
		var u *Entry
		if eid != "" {
			if idx, ok := entryIdx[eid]; ok {
				ti = idx
				u = entries[idx]
			}
		}
		var afterNum int64
		if deliverAfter != nil {
			afterNum = deliverAfter[t.ID]
		}
		startIdx := 0
		if ti >= 0 {
			startIdx = ti + 1
		}
		answered := false
		for ci := len(entries) - 1; ci >= startIdx; ci-- {
			if sp.collieReplyAnswersChatTriggerLocked(entries[ci], ci, t, ti, u, eid, afterNum, asked, entryIdx, entries, chatEntries) {
				answered = true
				break
			}
		}
		if answered {
			continue
		}
		if u == nil && eid != "" {
			u = sp.findEntryLocked(eid)
		}
		if u == nil || normalizeThreadID(u.Thread) != mainThread {
			continue
		}
		if u.Role == "user" {
			markEntry(u)
			if u.InPlace && u.Re != nil && strings.TrimSpace(u.Re.Entry) != "" {
				if card := sp.findEntryLocked(strings.TrimSpace(u.Re.Entry)); card != nil && card.Role == "collie" && card.Pick != nil && card.Pick.InPlace && (card.Pick.State == "picked" || card.Pick.State == "custom") {
					markEntry(card)
				}
			}
		} else if u.Role == "collie" && u.Pick != nil && (u.Pick.State == "picked" || u.Pick.State == "custom") {
			markEntry(u)
		}
	}
	return acked
}

func (sp *Super) routerChatTurnStateLocked(status string, retrying, hasQueuedChat bool, queuedChatEntries map[string]bool) (replied bool, turnKind string, pendingAckChat bool) {
	entries := sp.st.Entries
	var entryIdx map[string]int
	ensureEntryIdx := func() map[string]int {
		if entryIdx == nil {
			entryIdx = make(map[string]int, len(entries))
			for i, e := range entries {
				if e != nil && e.ID != "" {
					entryIdx[e.ID] = i
				}
			}
		}
		return entryIdx
	}

	collectDeliveredChatTrigs := func(ids []string) ([]*Trigger, map[string]bool) {
		var list []*Trigger
		chatEntries := make(map[string]bool, len(queuedChatEntries)+len(ids))
		for k := range queuedChatEntries {
			chatEntries[k] = true
		}
		seen := make(map[string]bool, len(ids))
		for _, tid := range ids {
			if tid == "" || seen[tid] {
				continue
			}
			seen[tid] = true
			t := sp.findTriggerLocked(tid)
			if t == nil || t.Source != "chat" || t.Status == "ignored" || t.Status == "queued" {
				continue
			}
			list = append(list, t)
			if eid := chatTriggerEntryID(t); eid != "" {
				chatEntries[eid] = true
			}
		}
		return list, chatEntries
	}

	isTriggerAnswered := func(t *Trigger, asked time.Time, chatEntries map[string]bool) bool {
		idxMap := ensureEntryIdx()
		eid := chatTriggerEntryID(t)
		ti := -1
		var u *Entry
		if eid != "" {
			if idx, ok := idxMap[eid]; ok {
				ti = idx
				u = entries[idx]
			}
		}
		var afterEntryNum int64
		if sp.routerTurnDeliverAfter != nil {
			afterEntryNum = sp.routerTurnDeliverAfter[t.ID]
		}
		startIdx := 0
		if ti >= 0 {
			startIdx = ti + 1
		}
		for ci := len(entries) - 1; ci >= startIdx; ci-- {
			if sp.collieReplyAnswersChatTriggerLocked(entries[ci], ci, t, ti, u, eid, afterEntryNum, asked, idxMap, entries, chatEntries) {
				return true
			}
		}
		return false
	}

	// Preserve continuity during the brief window between deliverWithLive
	// flipping a chat trigger to "delivered" and herdr reporting "working".
	if (status == "idle" || status == "done") && len(sp.routerPendingAck) > 0 {
		var ackIDs []string
		for _, ack := range sp.routerPendingAck {
			ackIDs = append(ackIDs, ack.triggerIDs...)
		}
		ackChatTrigs, ackChatEntries := collectDeliveredChatTrigs(ackIDs)
		for _, t := range ackChatTrigs {
			if !isTriggerAnswered(t, sp.routerAskedAt, ackChatEntries) {
				pendingAckChat = true
				break
			}
		}
	}

	if status == "starting" {
		if hasQueuedChat || sp.routerAskedChat {
			return false, "chat", pendingAckChat
		}
		return false, "background", pendingAckChat
	}

	if status != "working" {
		return false, "", pendingAckChat
	}

	asked := sp.routerAskedAt
	if asked.IsZero() && !retrying {
		return false, "", pendingAckChat
	}

	activeChatTrigs, activeChatEntries := collectDeliveredChatTrigs(sp.routerTurnTriggers)
	if len(activeChatTrigs) > 0 {
		allAnswered := true
		for _, t := range activeChatTrigs {
			if !isTriggerAnswered(t, asked, activeChatEntries) {
				allAnswered = false
				break
			}
		}
		if allAnswered {
			return true, "", pendingAckChat
		}
		return false, "chat", pendingAckChat
	}

	// Fallback when routerTurnTriggers has no chat trigger entries (e.g. direct
	// retry state or legacy tests setting routerAskedChat without trigger IDs).
	if sp.routerAskedChat || (retrying && sp.routerRetryWasChat) {
		if !asked.IsZero() {
			idxMap := ensureEntryIdx()
			for i := len(entries) - 1; i >= 0 && !entries[i].At.Before(asked); i-- {
				ent := entries[i]
				if ent == nil {
					continue
				}
				if ent.Role == "collie" {
					if !isCollieChatReplyEntry(ent) || collieReplyTargetsNonChat(ent, idxMap, entries) {
						continue
					}
					replied = true
					break
				}
				if ent.Role == "user" {
					replied = false
					break
				}
			}
		}
		if replied {
			return true, "", pendingAckChat
		}
		return false, "chat", pendingAckChat
	}

	// Active background turn: never conflate queued human chat into TurnKind="chat".
	if !asked.IsZero() && !retrying {
		for i := len(entries) - 1; i >= 0 && !entries[i].At.Before(asked); i-- {
			if isCollieChatReplyEntry(entries[i]) {
				replied = true
				break
			}
		}
	}
	if replied {
		return true, "", pendingAckChat
	}
	return false, "background", pendingAckChat
}

func (s *Server) superSnapshot(w http.ResponseWriter, r *http.Request) {
	writeJSONETag(w, r, s.superState(r.Context()))
}

func (s *Server) superEvents(w http.ResponseWriter, r *http.Request) {
	sse, ok := newSSE(w)
	if !ok {
		return
	}
	bc := s.broadcaster()
	ch, unsub := bc.subscribe(s)
	defer unsub()

	skipSuperETag := strings.TrimSpace(r.URL.Query().Get("super_etag"))
	var lastSuperETag string
	var lastSeq uint64
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()
	for {
		snap := bc.snapshot()
		if snap.seq > 0 && snap.seq != lastSeq {
			lastSeq = snap.seq
			if snap.hasSuper && snap.superETag != lastSuperETag {
				if skipSuperETag != "" && matchesIfNoneMatch(skipSuperETag, snap.superETag) {
					lastSuperETag = snap.superETag
					skipSuperETag = ""
				} else {
					skipSuperETag = ""
					lastSuperETag = snap.superETag
					if sse.sendWithID(snap.superETag, "super", snap.superJSON) != nil {
						return
					}
				}
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			sse.comment()
		case <-ch:
		}
	}
}

// ---------------------------------------------------------------- conversation

func (s *Server) superSay(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text            string             `json:"text"`
		Machine         string             `json:"machine"` // where to dispatch this time, "" = the default
		Kind            string             `json:"kind"`
		Model           string             `json:"model"`
		Effort          string             `json:"effort"`
		Re              string             `json:"re"`                // a message of Collie's this answers
		ReplyTo         string             `json:"reply_to"`          // optional alias for re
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
	var entryID, recededID, pickedLabel string
	text := body.Text
	if isSilentPick {
		pickedLabel = strings.TrimSpace(body.Text)
		pickTarget.Pick = &DecisionPick{State: "picked", Text: pickedLabel, At: now}
		sp.untrackPendingLocked(pickTarget.ID)
		sp.persistEntryMutationLocked(pickTarget)
		entryID = pickTarget.ID
		sp.changed()
		text = "[The human picked option \"" + clip(oneLine(pickedLabel), 300) + "\" in reply to your message \"" + clip(pickTarget.Text, 240) + "\"]\n" + pickedLabel
	} else {
		beforeIdx := len(sp.st.Entries)
		e := sp.addEntryReLocked("user", mainThread, body.Text, "", "", re)
		if cid != "" {
			e.ClientMsgID = cid
		}
		if isInPlace {
			e.InPlace = true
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
			sp.resolveQuotedPendingLocked(reTarget, mainThread, body.Text, now, isInPlace)
		} else if re == nil && reRef == "" {
			// #t17337 Rule 2: unquoted reply gently recedes ONLY an immediately
			// preceding same-topic --opt card sent within 5 minutes (keeping buttons clickable).
			recededID = sp.recedeAdjacentOptionLocked(mainThread, beforeIdx, e, now)
		}
		if re != nil && re.Entry != "" {
			sp.resolvePendingChainForUserReplyLocked(e, mainThread)
		}
		if re != nil { // which message they mean: Collie need not guess
			if re.Who == "你" {
				text = "[In reply to what the human said earlier: \"" + clip(re.Text, 300) + "\"]\n" + text
			} else {
				text = "[In reply to what you said earlier: \"" + clip(re.Text, 300) + "\"]\n" + text
			}
		}
	}
	// #t17087: answering one card of an exact-duplicate cluster closes the
	// other recent copies too (both the click and the card-note paths set
	// pickTarget.Pick above). The pending-diff below then syncs their
	// external cards as resolved.
	var sweptPeerIDs []string
	if pickTarget != nil && len(pickTarget.Options) > 0 {
		sweptPeerIDs = sp.supersedeExactPeersOnPickLocked(pickTarget, now)
	}
	st := sp.st.Settings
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
	if body.Kind == "agy" { // the composer's name for it
		body.Kind = "antigravity"
	} else if body.Kind == "cursor-agent" {
		body.Kind = "cursor"
	} else if body.Kind == "oh-my-pi" {
		body.Kind = "omp"
	}
	canonBodyKind, known := kinds[body.Kind]
	if !known && pluginIDRe.MatchString(body.Kind) && !pluginReservedID[body.Kind] {
		canonBodyKind = body.Kind
		known = true
	}
	canonDefKind := kinds[st.WorkerKind]
	if canonDefKind == "" {
		canonDefKind = st.WorkerKind
	}
	if known && canonBodyKind != canonDefKind {
		hint = append(hint, "--kind "+body.Kind)
	}
	// Model choices only differ from the defaults for the default kind.
	defModel, defEffort := "", ""
	if !known || canonBodyKind == canonDefKind {
		defModel, defEffort = st.WorkerModel, st.WorkerEffort
	}
	effKind := body.Kind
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
	if len(hint) > 0 {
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
	if mgr != nil {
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
		if len(resolvedIDs) > 0 {
			prefix := "已在网页端回复："
			if isSilentPick {
				prefix = "已在网页端选择："
			}
			summary := prefix + clip(oneLine(body.Text), 40)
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
	}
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
		Text            string   `json:"text"`
		Thread          string   `json:"thread"`
		Re              string   `json:"re"`
		Topic           string   `json:"topic"`
		Options         []string `json:"options"`
		Files           []string `json:"files"`
		Check           bool     `json:"check"`
		Reversible      bool     `json:"reversible"`
		SourceLabel     string   `json:"source_label"`
		SourceURL       string   `json:"source_url"`
		SourceHandoff   bool     `json:"source_handoff"`
		NoCopyOpen      bool     `json:"no_copy_open"`
		ApprovalAction  string   `json:"approval_action"`
		ApprovalTarget  string   `json:"approval_target"`
		ApprovalOptions []string `json:"approval_options"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, 400, map[string]any{"error": "empty reply"})
		return
	}
	if strings.TrimSpace(body.ApprovalAction) != "" {
		if _, ok := normalizeApprovalAction(body.ApprovalAction); !ok {
			writeJSON(w, 400, map[string]any{"error": fmt.Sprintf("invalid approval_action %q (supported: feishu_reply | forge_comment | peer_send)", body.ApprovalAction)})
			return
		}
	}
	if s.sup.dreaming() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "dream session is offline and silent; write findings to dreams/ instead of messaging the human"})
		return
	}
	e, warn := s.sup.ReplyWithTopic(body.Thread, body.Text, body.Re, body.Options, body.Check, body.Files, SourceMeta{
		Label:   body.SourceLabel,
		URL:     body.SourceURL,
		Handoff: body.SourceHandoff,
	}, body.NoCopyOpen, body.Topic, body.Reversible)
	if len(e.Options) > 0 && (strings.TrimSpace(body.ApprovalAction) != "" || strings.TrimSpace(body.ApprovalTarget) != "" || len(body.ApprovalOptions) > 0) {
		_ = s.sup.SetApprovalScope(e.ID, body.ApprovalAction, body.ApprovalTarget, body.ApprovalOptions)
	}
	res := map[string]any{"ok": true, "entry": e.ID}
	if len(e.Options) > 0 {
		res["approval_pending"] = true
	}
	if e.Topic != "" {
		res["topic"] = e.Topic
	}
	if warn != "" {
		res["warning"] = warn
	}
	writeJSON(w, 200, res)
}

func (s *Server) superDismiss(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "id is required"})
		return
	}
	s.sup.Dismiss(id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) superDismissAll(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Thread string   `json:"thread"`
		IDs    []string `json:"ids"`
	}
	if r.Body != nil {
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
		if err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, 400, map[string]any{"error": "invalid JSON body"})
			return
		}
	}
	dismissed := s.sup.DismissAll(body.Thread, body.IDs)
	writeJSON(w, 200, map[string]any{
		"ok":        true,
		"dismissed": dismissed,
		"count":     len(dismissed),
	})
}

func (s *Server) superApplyRecommended(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Thread string   `json:"thread"`
		IDs    []string `json:"ids"`
	}
	if r.Body != nil {
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body)
		if err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, 400, map[string]any{"error": "invalid JSON body"})
			return
		}
	}
	applied, err := s.sup.ApplyRecommended(body.Thread, body.IDs)
	if err != nil {
		code := 500
		if errors.Is(err, errBatchApplyRejected) {
			code = 400
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":      true,
		"applied": applied,
		"count":   len(applied),
	})
}

// superLater is kept as a one-release compatibility alias for POST /api/super/pin.
func (s *Server) superLater(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
		On bool   `json:"on"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "id is required"})
		return
	}
	if err := s.sup.Pin(id, body.On); err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "pinned": body.On, "on": body.On})
}

func (s *Server) superPin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Pinned *bool  `json:"pinned"`
		On     *bool  `json:"on"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "id is required"})
		return
	}
	on := false
	if body.Pinned != nil {
		on = *body.Pinned
	} else if body.On != nil {
		on = *body.On
	}
	if err := s.sup.Pin(id, on); err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "pinned": on, "on": on})
}

func (s *Server) superMarkRead(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EntryID         string `json:"entry_id"`
		LastReadEntryID string `json:"last_read_entry_id"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.EntryID)
	if id == "" {
		id = strings.TrimSpace(body.LastReadEntryID)
	}
	if id == "" {
		writeJSON(w, 400, map[string]any{"error": "entry_id is required"})
		return
	}
	cur, changed, err := s.sup.MarkChatRead(id)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "last_read_entry_id": cur, "changed": changed})
}

func (s *Server) superClap(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EntryID string `json:"entry_id"`
		ID      string `json:"id"`
		Delta   *int   `json:"delta"`
		Claps   *int   `json:"claps"`
		Reset   bool   `json:"reset"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.EntryID)
	if id == "" {
		id = strings.TrimSpace(body.ID)
	}
	if id == "" || !isValidEntryID(id) {
		writeJSON(w, 400, map[string]any{"error": "invalid entry_id"})
		return
	}
	var delta int
	var setVal *int
	switch {
	case body.Reset:
		z := 0
		setVal = &z
	case body.Claps != nil:
		if *body.Claps < 0 {
			writeJSON(w, 400, map[string]any{"error": "claps must be >= 0"})
			return
		}
		v := *body.Claps
		setVal = &v
	case body.Delta != nil:
		delta = *body.Delta
	default:
		delta = 1
	}
	claps, changed, err := s.sup.ClapEntry(id, delta, setVal)
	if err != nil {
		code := 500
		if errors.Is(err, errEntryNotFound) {
			code = 404
		} else if errors.Is(err, errNotClappable) || strings.Contains(err.Error(), "invalid") {
			code = 400
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":       true,
		"entry_id": id,
		"claps":    claps,
		"max":      maxEntryClaps,
		"changed":  changed,
	})
}

func (s *Server) superDownvote(w http.ResponseWriter, r *http.Request) {
	var body struct {
		EntryID   string `json:"entry_id"`
		ID        string `json:"id"`
		Downvoted *bool  `json:"downvoted"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.EntryID)
	if id == "" {
		id = strings.TrimSpace(body.ID)
	}
	if id == "" || !isValidEntryID(id) {
		writeJSON(w, 400, map[string]any{"error": "invalid entry_id"})
		return
	}
	downvoted, claps, changed, err := s.sup.DownvoteEntry(id, body.Downvoted)
	if err != nil {
		code := 500
		if errors.Is(err, errEntryNotFound) {
			code = 404
		} else if errors.Is(err, errNotDownvotable) || strings.Contains(err.Error(), "invalid") {
			code = 400
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":        true,
		"entry_id":  id,
		"downvoted": downvoted,
		"claps":     claps,
		"changed":   changed,
	})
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

// ---------------------------------------------------------------- workers

func (s *Server) superSpawn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind      string  `json:"kind"`
		Cwd       string  `json:"cwd"`
		Task      string  `json:"task"`
		Thread    string  `json:"thread"`
		Name      string  `json:"name"`
		Label     string  `json:"label"`
		By        string  `json:"by"`
		Machine   *string `json:"machine"`
		Model     string  `json:"model"`
		Effort    string  `json:"effort"`
		Subscribe *bool   `json:"subscribe"`
		Resume    string  `json:"resume"` // a stopped worker to carry on from
		Origin    string  `json:"origin"` // optional originating trigger or entry id
		Topic     string  `json:"topic"`  // optional short topic title for thread grouping
	}
	if !decode(w, r, &body) {
		return
	}
	body.Label = cleanWorkerLabel(body.Label)
	body.Topic = cleanTopic(body.Topic)
	session := ""
	if body.Resume != "" {
		old, err := s.sup.resumeFrom(body.Resume)
		if err != nil {
			writeJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		// Its own computer, directory and agent: that is where the conversation is.
		body.Kind, body.Cwd, session = old.Kind, old.Cwd, old.Session
		m := old.Machine
		body.Machine = &m
		if body.Name == "" {
			body.Name = old.Name
		}
		if body.Label == "" {
			body.Label = old.Label
		}
		if body.Topic == "" {
			body.Topic = cleanTopic(old.Topic)
		}
		if body.Model == "" && body.Effort == "" {
			body.Model, body.Effort = old.Model, old.Effort
			if body.Model == "" && body.Effort == "" && old.Run != nil {
				body.Model, body.Effort = old.Run[0], old.Run[1]
			}
		}
		if body.Thread == "" {
			body.Thread = old.Thread
		}
	}
	if strings.TrimSpace(body.Task) == "" {
		writeJSON(w, 400, map[string]any{"error": "task is required"})
		return
	}
	if !modelNameRe.MatchString(body.Model) || !modelNameRe.MatchString(body.Effort) {
		writeJSON(w, 400, map[string]any{"error": "invalid model or effort"})
		return
	}
	if body.By == "" {
		body.By = routerName
	}
	if body.Thread == "" {
		body.Thread = mainThread
	}
	// Workers subscribe to their own thread unless it is the shared main chat,
	// which always stays with the router.
	sub := body.Thread != mainThread
	if body.Subscribe != nil {
		sub = *body.Subscribe
	}
	machine := s.sup.settings().WorkerMachine
	if session != "" {
		machine = *body.Machine // an id already
	} else if body.Machine != nil {
		machine = s.machineByName(*body.Machine)
	}
	wk, started, err := s.sup.SpawnWithTopic(body.Kind, body.Cwd, body.Task, body.Thread, body.Name, body.Label, body.By, machine, body.Model, body.Effort, sub, session, body.Origin, body.Topic)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	// Most failures (the computer's herdr down, a bad directory) show in the
	// first seconds: say them now, so nobody hears "started" first.
	status := "starting"
	select {
	case err := <-started:
		if err != nil {
			var he *HerdrError
			if errors.As(err, &he) && he.Code == "agent_name_taken" {
				res := map[string]any{
					"error": "worker " + wk.Name + " failed to start: " + err.Error(),
					"code":  he.Code,
				}
				if cands := parseNameTakenCandidates(he.Message, machine); len(cands) > 0 {
					res["candidates"] = cands
				}
				writeJSON(w, 409, res)
				return
			}
			writeJSON(w, 502, map[string]any{"error": "worker " + wk.Name + " failed to start: " + err.Error()})
			return
		}
		status = "started"
	case <-time.After(8 * time.Second):
	}
	s.sup.mu.Lock()
	wkCwd, cwdFallback := wk.Cwd, wk.cwdFallbackNote
	s.sup.mu.Unlock()
	res := map[string]any{"worker": wk.Name, "kind": wk.Kind, "status": status, "thread": wk.Thread, "cwd": wkCwd,
		"note": "its agent is starting; you will get a [collie] event when it reports, finishes, gets blocked or fails. Tell the human it is on its way, not that it is done"}
	if cwdFallback != "" {
		res["cwd_fallback"] = cwdFallback
	}
	if wk.Label != "" {
		res["label"] = wk.Label
	}
	if wk.Topic != "" {
		res["topic"] = wk.Topic
	}
	if wk.OriginEntry != "" {
		res["origin_entry"] = wk.OriginEntry
	}
	writeJSON(w, 202, res)
}

func (s *Server) superSend(w http.ResponseWriter, r *http.Request) {
	var body struct {
		To     string `json:"to"`
		Text   string `json:"text"`
		Thread string `json:"thread"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[body.To]
	if wk == nil || wk.Ended {
		sp.mu.Unlock()
		writeJSON(w, 404, map[string]any{"error": "no running worker named " + body.To})
		return
	}
	if body.Thread == "" {
		body.Thread = wk.Thread
	}
	t := sp.ingestLocked("router", body.Thread, routerName, body.Text, "", body.To, "")
	sp.cancelWorkerRetryLocked(body.To)
	if wk.Status == "retrying" || wk.Status == "error" {
		wk.Status = "idle"
		wk.LastError = ""
		wk.RetryCount = 0
		sp.changed()
	}
	sp.touchWorkerActivityLocked(body.To, time.Now(), true)
	sp.mu.Unlock()
	writeJSON(w, 202, map[string]any{"trigger": t.ID, "note": "queued; delivered when the worker is free"})
}

func (s *Server) superReport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Pane   string `json:"pane"`
		Text   string `json:"text"`
	}
	if !decode(w, r, &body) {
		return
	}
	name := body.Worker
	if name == "" && body.Pane != "" {
		// A worker on another computer reports through that computer's token.
		if _, d := s.identity(r); d != nil && d.Kind == "machine" {
			body.Pane = join(body.Pane, d.ID)
		}
		name = s.sup.workerByPane(body.Pane)
	}
	if name == "" {
		writeJSON(w, 400, map[string]any{"error": "could not tell which worker you are; pass --worker <name>"})
		return
	}
	if err := s.sup.Report(name, strings.TrimSpace(body.Text)); err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) superSubscribe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Thread string `json:"thread"`
		Off    bool   `json:"off"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st.Workers[body.Worker] == nil || body.Thread == "" {
		writeJSON(w, 400, map[string]any{"error": "worker and thread are required"})
		return
	}
	if body.Thread == mainThread && !body.Off {
		writeJSON(w, 400, map[string]any{"error": "chat:main always routes to the router"})
		return
	}
	th := sp.threadLocked(body.Thread)
	if body.Off {
		th.Subscribers = remove(th.Subscribers, body.Worker)
	} else if !contains(th.Subscribers, body.Worker) {
		th.Subscribers = append(th.Subscribers, body.Worker)
	}
	sp.changed()
	writeJSON(w, 200, map[string]any{"thread": th.ID, "subscribers": th.Subscribers})
}

// stopDrainTimings configures superStop's post-report graceful drain behavior.
// When a worker has just called `collie report`, its agent CLI still needs a
// short window to finish streaming and flushing its closing assistant reply;
// sending Esc + workspace.close immediately truncates that reply mid-sentence
// (e.g. Antigravity writes status:"CANCELED" with an unclosed Markdown line).
type stopDrainTimings struct {
	freshWindow time.Duration
	maxWait     time.Duration
	poll        time.Duration
	idleSettle  time.Duration
	escSettle   time.Duration
}

var (
	defaultStopDrainTimings = stopDrainTimings{
		freshWindow: 90 * time.Second,
		maxWait:     30 * time.Second,
		poll:        350 * time.Millisecond,
		idleSettle:  1500 * time.Millisecond,
		escSettle:   700 * time.Millisecond,
	}
	stopDrainTimingsMu       sync.RWMutex
	stopDrainTimingsOverride = map[*Super]stopDrainTimings{}
)

func stopTimingsFor(sp *Super) stopDrainTimings {
	if sp != nil {
		stopDrainTimingsMu.RLock()
		cfg, ok := stopDrainTimingsOverride[sp]
		stopDrainTimingsMu.RUnlock()
		if ok {
			return cfg
		}
	}
	return defaultStopDrainTimings
}

type stopDrainEntry struct {
	done   chan struct{}
	cancel context.CancelFunc
}

var stopDrainGuard = struct {
	sync.Mutex
	m map[string]*stopDrainEntry
}{m: map[string]*stopDrainEntry{}}

func stopDrainKey(sp *Super, paneID string) string {
	return fmt.Sprintf("%p:%s", sp, paneID)
}

func hasTriggerForWorkerAfterLocked(triggers []*Trigger, workerName string, after time.Time) bool {
	if workerName == "" || after.IsZero() {
		return false
	}
	for _, t := range triggers {
		if t == nil || !t.At.After(after) || t.Status == "ignored" {
			continue
		}
		if contains(t.Targets, workerName) {
			return true
		}
	}
	return false
}

// probePaneStopState queries the pane's live status on its machine so
// superStop can tell whether a recently-reported worker is still streaming its
// final turn vs already idle/done or gone.
func (s *Server) probePaneStopState(ctx context.Context, paneID string) (alive, working, blocked, known bool) {
	if s == nil || s.herdr == nil || paneID == "" {
		return false, false, false, false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	panes, err := s.herdr.PanesOnMachine(probeCtx, machineOf(paneID))
	if err == nil {
		for _, p := range panes {
			if p.ID != paneID {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(p.AgentStatus))
			if deref(p.Agent) == "" && !isActiveAgentStatus(st) {
				return false, false, false, true
			}
			if st == "working" {
				return true, true, false, true
			}
			if st == "blocked" {
				return true, false, true, true
			}
			if rr, rerr := s.herdr.Read(probeCtx, paneID, "detection", "text", 0); rerr == nil {
				if screenAsks(rr.Text) {
					return true, false, true, true
				}
				if screenLooksActivelyWorking(rr.Text) {
					return true, true, false, true
				}
			} else if isHerdrNotFoundErr(rerr) {
				return false, false, false, true
			}
			return true, false, false, true
		}
		return false, false, false, true
	}
	if rr, rerr := s.herdr.Read(probeCtx, paneID, "detection", "text", 0); rerr == nil {
		if screenAsks(rr.Text) {
			return true, false, true, true
		}
		if screenLooksActivelyWorking(rr.Text) {
			return true, true, false, true
		}
		return true, false, false, true
	} else if isHerdrNotFoundErr(rerr) {
		return false, false, false, true
	}
	return false, false, false, false
}

// waitForPostReportDrain gives a worker that just invoked `collie report` a
// bounded grace window to finish streaming and flushing its final assistant
// turn before superStop interrupts or closes its workspace. It returns true
// when the pane still needs an Esc interrupt (timeout, blocked dialog, or
// canceled context) and false once the turn has settled cleanly.
func (s *Server) waitForPostReportDrain(ctx context.Context, sp *Super, wk *Worker, cfg stopDrainTimings) bool {
	if s == nil || s.herdr == nil || wk == nil || wk.PaneID == "" || cfg.maxWait <= 0 {
		return true
	}
	deadline := time.Now().Add(cfg.maxWait)
	canonKind := kinds[wk.Kind]
	if canonKind == "" {
		canonKind = canonicalSessionKind(wk.Kind)
	}
	localPane, machine := split(wk.PaneID)
	var idleSince time.Time
	var sawWorking bool

	resolveAgyPath := func() string {
		if machine != "" || canonKind != "agy" {
			return ""
		}
		brain := filepath.Join(s.agyCLIHome(), "brain")
		if wk.Session != "" {
			if p := s.agyTranscriptByID(brain, wk.Session); p != "" {
				return p
			}
		}
		if p := claimedTranscriptForPane(localPane); p != "" {
			if wk.Session == "" {
				wk.Session = agySessionIDFromPath(p)
			}
			return p
		}
		if p, _ := s.findTranscript("agy", "", "", localPane, wk.Cwd); p != "" {
			if wk.Session == "" {
				wk.Session = agySessionIDFromPath(p)
			}
			return p
		}
		return ""
	}

	for {
		if ctx.Err() != nil {
			return true
		}
		alive, working, blocked, known := s.probePaneStopState(ctx, wk.PaneID)
		if known && !alive {
			return false
		}
		if blocked {
			return true
		}
		agySettled, agyPending := false, false
		if canonKind == "agy" && machine == "" {
			if p := resolveAgyPath(); p != "" {
				agySettled, agyPending = agyPostReportReplyState(p, wk.ReportAt)
			}
		}
		if agySettled {
			return false
		}
		if known && !working {
			if !agyPending {
				if sawWorking || time.Since(wk.ReportAt) >= cfg.idleSettle {
					return false
				}
			}
			if idleSince.IsZero() {
				idleSince = time.Now()
			} else if time.Since(idleSince) >= cfg.idleSettle {
				return false
			}
		} else {
			if working {
				sawWorking = true
			}
			idleSince = time.Time{}
			if !known && !agyPending {
				return true
			}
		}
		now := time.Now()
		if sp != nil {
			sp.mu.Lock()
			sp.recordRecentlyClosedPaneLocked(wk.PaneID, now)
			sp.mu.Unlock()
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return true
		}
		wait := cfg.poll
		if wait <= 0 {
			wait = 10 * time.Millisecond
		}
		if rem < wait {
			wait = rem
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return true
		case <-timer.C:
		}
	}
}

func (s *Server) superStop(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Force  bool   `json:"force,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	cfg := stopTimingsFor(sp)
	now := time.Now()
	sp.mu.Lock()
	wk := sp.st.Workers[body.Worker]
	if wk == nil {
		sp.mu.Unlock()
		writeJSON(w, 404, map[string]any{"error": "unknown worker"})
		return
	}
	prevStopped := wk.Stopped
	prevEnded := wk.Ended
	prevStatus := wk.Status
	prevHibernating := wk.Hibernating
	prevStartupFailed := wk.StartupFailed
	var prevIdleSince *time.Time
	if wk.IdleSince != nil {
		t := *wk.IdleSince
		prevIdleSince = &t
	}
	createdAt := wk.CreatedAt
	wkCopy := *wk
	wkCopy.WorkspaceHistory = append([]string(nil), wk.WorkspaceHistory...)
	subs := sp.workerSubscribersLocked(wk.Name)
	shouldDrain := !body.Force &&
		wkCopy.PaneID != "" &&
		!prevStopped &&
		!prevEnded &&
		prevStatus != "failed" &&
		prevStatus != "gone" &&
		!wkCopy.ReportAt.IsZero() &&
		now.Sub(wkCopy.ReportAt) <= cfg.freshWindow &&
		now.Sub(wkCopy.ReportAt) >= -5*time.Second &&
		!hasTriggerForWorkerAfterLocked(sp.st.Triggers, wk.Name, wkCopy.ReportAt)
	// Mark stopped and record the closing pane immediately BEFORE any sleep or
	// herdr RPC so a concurrent tick() / workerDead() / workerSettled() cannot
	// resurrect the worker or emit a duplicate failure alert.
	wk.Stopped = true
	wk.Ended = true
	wk.Hibernating = false
	wk.StartupFailed = false
	wk.IdleSince = nil
	wk.Status = "gone"
	sp.cancelWorkerRetryLocked(wk.Name)
	delete(sp.noAgent, wk.Name)
	delete(sp.workerBgCheckAt, wk.Name)
	delete(sp.workerReadyAt, wk.Name)
	delete(sp.workerSeenLive, wk.Name)
	delete(sp.workerMissed, wk.Name)
	sp.clearWorkerBlockedLocked(wk.Name)
	if wkCopy.PaneID != "" {
		sp.recordRecentlyClosedPaneLocked(wkCopy.PaneID, now)
	}
	for _, th := range sp.st.Threads {
		if th != nil {
			th.Subscribers = remove(th.Subscribers, wk.Name)
		}
	}
	for _, t := range sp.st.Triggers {
		if t != nil && t.Status == "queued" && contains(t.Targets, wk.Name) {
			t.Targets = remove(t.Targets, wk.Name)
			if len(t.Targets) == 0 {
				t.Status = "ignored"
			}
		}
	}
	sp.changed()
	sp.mu.Unlock()

	var drainCtx context.Context
	var drainCancel context.CancelFunc
	if wkCopy.PaneID != "" {
		key := stopDrainKey(sp, wkCopy.PaneID)
		stopDrainGuard.Lock()
		existing := stopDrainGuard.m[key]
		if existing != nil {
			stopDrainGuard.Unlock()
			if body.Force {
				existing.cancel()
			}
			select {
			case <-existing.done:
			case <-r.Context().Done():
			}
		} else if shouldDrain {
			drainCtx, drainCancel = context.WithCancel(r.Context())
			entry := &stopDrainEntry{done: make(chan struct{}), cancel: drainCancel}
			stopDrainGuard.m[key] = entry
			stopDrainGuard.Unlock()
			defer func() {
				drainCancel()
				stopDrainGuard.Lock()
				if stopDrainGuard.m[key] == entry {
					delete(stopDrainGuard.m, key)
				}
				stopDrainGuard.Unlock()
				close(entry.done)
			}()
		} else {
			stopDrainGuard.Unlock()
		}
	}

	if wkCopy.Session == "" && wkCopy.PaneID != "" && !prevStopped {
		// herdr does not always know (Antigravity, or Codex without hook): ask the pane's machine.
		local, m := split(wkCopy.PaneID)
		sess := s.titlesFor(m, r.Context())[local].Session
		if sess == "" && m == "" && kinds[wkCopy.Kind] == "claude" {
			if p, _ := s.findTranscript("claude", "", "", local, wkCopy.Cwd); p != "" {
				sess = claudeSessionID(p)
			}
		} else if sess == "" && m == "" && kinds[wkCopy.Kind] == "codex" {
			if p, _ := s.findTranscript("codex", "", "", local, wkCopy.Cwd); p != "" {
				sess = codexSessionID(p)
			}
		} else if sess == "" && m == "" && kinds[wkCopy.Kind] == "agy" {
			if p, _ := s.findTranscript("agy", "", "", local, wkCopy.Cwd); p != "" {
				sess = agySessionIDFromPath(p)
			}
		} else if sess == "" && m == "" && wkCopy.Kind != "" {
			if meta, ok := readACPPaneMeta(s.bridgeTranscriptDir(canonicalSessionKind(wkCopy.Kind)), local); ok && meta.SessionID != "" {
				sess = meta.SessionID
			}
		}
		if sess != "" {
			wkCopy.Session = sess
			sp.mu.Lock()
			if cur := sp.st.Workers[body.Worker]; cur != nil && cur.CreatedAt.Equal(createdAt) {
				cur.Session = sess
				sp.changed()
			}
			sp.mu.Unlock()
		}
	}
	needInterrupt := wkCopy.PaneID != "" && !prevEnded && prevStatus != "failed" && prevStatus != "gone"
	if shouldDrain && needInterrupt && drainCtx != nil {
		prevSess := wkCopy.Session
		if !s.waitForPostReportDrain(drainCtx, sp, &wkCopy, cfg) {
			needInterrupt = false
		}
		if wkCopy.Session != "" && wkCopy.Session != prevSess {
			sp.mu.Lock()
			if cur := sp.st.Workers[body.Worker]; cur != nil && cur.CreatedAt.Equal(createdAt) && cur.Session == "" {
				cur.Session = wkCopy.Session
				sp.changed()
			}
			sp.mu.Unlock()
		}
	}
	stopCtx := r.Context()
	var stopCancel context.CancelFunc
	if stopCtx.Err() != nil {
		stopCtx, stopCancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
	}
	if needInterrupt {
		// Esc stops the turn it is on, the way you would before closing it:
		// Codex's turn lives in a shared daemon and would carry on without
		// its window.
		s.herdr.Call(stopCtx, "pane.send_keys", map[string]any{"pane_id": wkCopy.PaneID, "keys": []string{"esc"}}, nil)
		if cfg.escSettle > 0 {
			time.Sleep(cfg.escSettle)
		}
	}
	if kinds[wkCopy.Kind] == "codex" && wkCopy.Session != "" {
		// Its turn runs in Codex's shared daemon and outlives the terminal.
		if err := s.stopCodexTurn(stopCtx, wkCopy.Machine, wkCopy.Session); err != nil {
			log.Printf("stop %s: interrupt its codex turn: %v", wkCopy.Name, err)
		}
	}
	closeWS := appendUniqueWorkspace(wkCopy.WorkspaceHistory, wkCopy.WorkspaceID)
	closedPanes := appendUniqueWorkspace(nil, wkCopy.PaneID)
	wsToPane := map[string]string{}
	if wkCopy.WorkspaceID != "" && wkCopy.PaneID != "" {
		wsToPane[wkCopy.WorkspaceID] = wkCopy.PaneID
	}
	if s.herdr != nil {
		wsOwner := map[string]string{}
		if agents, _, err := s.herdr.AgentsWithStatus(stopCtx); err == nil {
			for _, a := range agents {
				if a.WorkspaceID != "" && a.Name != nil && *a.Name != "" {
					wsOwner[a.WorkspaceID] = *a.Name
				}
				if (wkCopy.PaneID != "" && a.PaneID == wkCopy.PaneID) || (a.Name != nil && *a.Name == wkCopy.Name) {
					closeWS = appendUniqueWorkspace(closeWS, a.WorkspaceID)
					closedPanes = appendUniqueWorkspace(closedPanes, a.PaneID)
					if a.WorkspaceID != "" && a.PaneID != "" && wsToPane[a.WorkspaceID] == "" {
						wsToPane[a.WorkspaceID] = a.PaneID
					}
				}
			}
		}
		for _, cand := range parseNameTakenCandidates(wkCopy.Note, wkCopy.Machine) {
			if cand.WorkspaceID == "" {
				continue
			}
			if owner := wsOwner[cand.WorkspaceID]; owner != "" && owner != wkCopy.Name {
				continue
			}
			closeWS = appendUniqueWorkspace(closeWS, cand.WorkspaceID)
			closedPanes = appendUniqueWorkspace(closedPanes, cand.PaneID)
			if cand.PaneID != "" && wsToPane[cand.WorkspaceID] == "" {
				wsToPane[cand.WorkspaceID] = cand.PaneID
			}
		}
	}
	var failedCloseWS []string
	var failedCloseErrs []string
	var firstCloseErr error
	if s.herdr != nil {
		for _, wsID := range closeWS {
			if err := s.herdr.Call(stopCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil); err != nil && !isHerdrNotFoundErr(err) {
				log.Printf("stop %s: workspace.close %s: %v", wkCopy.Name, wsID, err)
				failedCloseWS = append(failedCloseWS, wsID)
				failedCloseErrs = append(failedCloseErrs, fmt.Sprintf("%s: %v", wsID, err))
				if firstCloseErr == nil {
					firstCloseErr = err
				}
			}
		}
		if len(failedCloseWS) == 0 {
			s.herdr.ForgetName(wkCopy.Name)
		}
	}
	if len(failedCloseWS) > 0 {
		sp.mu.Lock()
		if cur := sp.st.Workers[body.Worker]; cur != nil && cur.CreatedAt.Equal(createdAt) {
			if sp.gc.recentlyClosed != nil {
				delete(sp.gc.recentlyClosed, wkCopy.PaneID)
				for _, wsID := range failedCloseWS {
					if pid := wsToPane[wsID]; pid != "" {
						delete(sp.gc.recentlyClosed, pid)
					}
				}
			}
			cur.Stopped = prevStopped
			cur.Ended = prevEnded
			cur.Hibernating = prevHibernating
			cur.StartupFailed = prevStartupFailed
			cur.Status = prevStatus
			cur.IdleSince = prevIdleSince
			if !cur.Ended && (cur.Status == "idle" || cur.Status == "done") && cur.IdleSince == nil {
				t := time.Now()
				cur.IdleSince = &t
			}
			if wkCopy.WorkspaceID != "" && slices.Contains(failedCloseWS, wkCopy.WorkspaceID) {
				cur.WorkspaceID = wkCopy.WorkspaceID
				if wkCopy.PaneID != "" {
					cur.PaneID = wkCopy.PaneID
				} else if pid := wsToPane[cur.WorkspaceID]; pid != "" {
					cur.PaneID = pid
				}
			} else {
				cur.WorkspaceID = failedCloseWS[0]
				if pid := wsToPane[cur.WorkspaceID]; pid != "" {
					cur.PaneID = pid
				} else if wkCopy.PaneID != "" {
					cur.PaneID = wkCopy.PaneID
				}
			}
			cur.WorkspaceHistory = failedCloseWS
			if !cur.Ended {
				for _, tid := range subs {
					if th := sp.st.Threads[tid]; th != nil && !slices.Contains(th.Subscribers, cur.Name) {
						th.Subscribers = append(th.Subscribers, cur.Name)
					}
				}
			}
			sp.changed()
		}
		sp.mu.Unlock()
		code := http.StatusBadGateway
		var he *HerdrError
		if errors.As(firstCloseErr, &he) {
			code = http.StatusConflict
		}
		writeJSON(w, code, map[string]any{
			"error":             fmt.Sprintf("close workspace failed (%s)", strings.Join(failedCloseErrs, "; ")),
			"failed_workspaces": failedCloseWS,
		})
		return
	}
	closeAt := time.Now()
	if wkCopy.Session != "" && !prevStopped {
		sp.archiveWorkerSession(&wkCopy, subs, "stopped", closeAt)
		if wkCopy.Machine == "" {
			s.excludeSession(wkCopy.Kind, wkCopy.Session)
		}
	}
	sp.forgetWorkerTranscripts(wkCopy.Name)
	sp.mu.Lock()
	if cur := sp.st.Workers[body.Worker]; cur != nil && cur.CreatedAt.Equal(createdAt) {
		sp.cancelWorkerRetryLocked(cur.Name)
		delete(sp.noAgent, cur.Name)
		delete(sp.workerBgCheckAt, cur.Name)
		sp.clearWorkerBlockedLocked(cur.Name)
		for _, pid := range closedPanes {
			sp.recordRecentlyClosedPaneLocked(pid, closeAt)
		}
		cur.Stopped = true
		cur.Ended = true
		cur.Hibernating = false
		cur.StartupFailed = false
		cur.IdleSince = nil
		cur.Status = "gone"
		cur.PaneID = ""
		cur.WorkspaceID = ""
		cur.WorkspaceHistory = nil
		for _, th := range sp.st.Threads {
			if th != nil {
				th.Subscribers = remove(th.Subscribers, cur.Name)
			}
		}
		if !(prevStopped && prevEnded && prevStatus == "gone") {
			sp.addEntryLocked("event", cur.Thread, cur.Name+" 已停止", cur.Name, "info")
		} else {
			sp.changed()
		}
	}
	sp.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) superShow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if out, ok := s.sup.Show(id); ok {
		if strings.HasPrefix(out, "thread ") {
			if older := threadHistory(s.sup.db, id, 1<<62, 40); len(older) > 15 {
				out += fmt.Sprintf("  … %d older triggers in history (SQLite)\n", len(older)-15)
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, out)
		return
	}
	http.Error(w, "nothing found for "+id+" (ids look like t12, a thread like chat:main, or a worker name)", 404)
}

// superWorker returns the full, unslimmed detail for one worker (including full
// last_report, last_error, task, and session) plus its archived history entry
// when present. /api/super stays slimmed to 240-rune summaries for list views.
func (s *Server) superWorker(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing worker name"})
		return
	}
	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[name]
	if wk == nil {
		sp.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown worker"})
		return
	}
	cp := *wk
	cp.WorkspaceHistory = slices.Clone(wk.WorkspaceHistory)
	if wk.Run != nil {
		run := *wk.Run
		cp.Run = &run
	}
	if wk.IdleSince != nil {
		t := *wk.IdleSince
		cp.IdleSince = &t
	}
	cp.LastReportClipped = false
	cp.LastErrorClipped = false
	silencedByPane, silencedByName := sp.workerBlockedSilencedSetLocked(sp.now())
	cp.AskSilenced = !cp.Ended && cp.Status == "blocked" && (silencedByPane[cp.PaneID] || silencedByName[cp.Name])
	sp.mu.Unlock()

	ended := s.findEndedForWorker(&cp)
	if cp.Session == "" && ended != nil && ended.Session != "" {
		cp.Session = ended.Session
	}
	resp := map[string]any{"worker": &cp}
	if ended != nil {
		resp["history"] = ended
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) superList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, s.sup.List())
}

func writeJSONETag(w http.ResponseWriter, r *http.Request, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		writeJSON(w, 200, v)
		return
	}
	etag := jsonContentETag(b)
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if etagMatches(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(b)
	w.Write([]byte{'\n'})
}

func (s *Server) superTriggers(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	sp.mu.Lock()
	ts := sp.st.Triggers
	if len(ts) > 120 {
		ts = ts[len(ts)-120:]
	}
	out := make([]*Trigger, 0, len(ts))
	for i := len(ts) - 1; i >= 0; i-- {
		cp := *ts[i]
		cp.Text = clip(cp.Text, 600)
		out = append(out, &cp)
	}
	ths := []*Thread{}
	for _, th := range sp.st.Threads {
		cp := *th
		cp.Subscribers = slices.Clone(th.Subscribers)
		cp.Triggers = slices.Clone(th.Triggers)
		ths = append(ths, &cp)
	}
	sp.mu.Unlock()
	sort.Slice(ths, func(i, j int) bool { return ths[i].LastAt.After(ths[j].LastAt) })
	if len(ths) > 40 {
		ths = ths[:40]
	}
	resp := map[string]any{"triggers": out, "threads": ths}
	if sp.peers != nil {
		if peers, err := sp.peers.ListPeers(); err == nil && len(peers) > 0 {
			names := make(map[string]string, len(peers))
			for _, p := range peers {
				if id := strings.TrimSpace(p.ID); id != "" {
					if name := strings.TrimSpace(p.Name); name != "" {
						names[id] = name
					}
				}
			}
			if len(names) > 0 {
				resp["peer_names"] = names
			}
		}
	}
	writeJSONETag(w, r, resp)
}

// ---------------------------------------------------------------- timers

func (s *Server) superTimers(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	sp.mu.Lock()
	sorted := sortedTimers(sp.st.Timers)
	all := make([]*Timer, len(sorted))
	for i, t := range sorted {
		cp := *t
		if t.LastRun != nil {
			lr := *t.LastRun
			cp.LastRun = &lr
		}
		all[i] = &cp
	}
	sp.mu.Unlock()

	q := r.URL.Query()
	endedOnly := q.Get("ended_only") == "1" || q.Get("ended_only") == "true"
	rawEndedLimit := strings.TrimSpace(q.Get("ended_limit"))
	if !endedOnly && rawEndedLimit == "" {
		writeJSONETag(w, r, map[string]any{"timers": all})
		return
	}

	active := make([]*Timer, 0, len(all))
	ended := make([]*Timer, 0, len(all))
	for _, t := range all {
		if t.Enabled {
			active = append(active, t)
		} else {
			ended = append(ended, t)
		}
	}
	endedLimit := 40
	if rawEndedLimit != "" {
		if n, err := strconv.Atoi(rawEndedLimit); err == nil && n >= 0 {
			endedLimit = n
		}
	}
	if endedLimit > 200 {
		endedLimit = 200
	}
	endedOffset, _ := strconv.Atoi(strings.TrimSpace(q.Get("ended_offset")))
	if endedOffset < 0 {
		endedOffset = 0
	}
	if endedOffset > len(ended) {
		endedOffset = len(ended)
	}
	endedEnd := endedOffset + endedLimit
	if endedEnd > len(ended) {
		endedEnd = len(ended)
	}
	endedSlice := ended[endedOffset:endedEnd]
	hasMore := endedEnd < len(ended)

	if endedOnly {
		writeJSONETag(w, r, map[string]any{
			"ended":          endedSlice,
			"active_count":   len(active),
			"ended_count":    len(ended),
			"ended_offset":   endedOffset,
			"ended_limit":    endedLimit,
			"ended_has_more": hasMore,
		})
		return
	}
	combined := make([]*Timer, 0, len(active)+len(endedSlice))
	combined = append(combined, active...)
	combined = append(combined, endedSlice...)
	writeJSONETag(w, r, map[string]any{
		"timers":         combined,
		"active_count":   len(active),
		"ended_count":    len(ended),
		"ended_has_more": hasMore,
	})
}

func sortedTimers(ts []*Timer) []*Timer {
	out := slices.Clone(ts)
	endAt := func(t *Timer) time.Time {
		if t.LastRun != nil && !t.LastRun.IsZero() {
			return *t.LastRun
		}
		return t.NextRun
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Enabled != b.Enabled {
			return a.Enabled
		}
		if a.Enabled {
			if a.NextRun.IsZero() != b.NextRun.IsZero() {
				return !a.NextRun.IsZero()
			}
			if !a.NextRun.Equal(b.NextRun) {
				return a.NextRun.Before(b.NextRun)
			}
			return idNum(a.ID) < idNum(b.ID)
		}
		ta, tb := endAt(a), endAt(b)
		if ta.IsZero() != tb.IsZero() {
			return !ta.IsZero()
		}
		if !ta.Equal(tb) {
			return ta.After(tb)
		}
		return idNum(a.ID) > idNum(b.ID)
	})
	return out
}

func (s *Server) superAddTimer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Spec   string `json:"spec"`
		Text   string `json:"text"`
		Thread string `json:"thread"`
		Target string `json:"target"`
		Owner  string `json:"owner"`
	}
	if !decode(w, r, &body) {
		return
	}
	next, err := parseSpec(body.Spec, time.Now())
	if err != nil || strings.TrimSpace(body.Text) == "" {
		msg := "text is required"
		if err != nil {
			msg = err.Error()
		}
		writeJSON(w, 400, map[string]any{"error": msg})
		return
	}
	if body.Thread == "" {
		body.Thread = mainThread
	}
	sp := s.sup
	sp.mu.Lock()
	t := &Timer{ID: sp.st.nextID("m"), Spec: strings.TrimSpace(body.Spec), Thread: body.Thread, Target: body.Target,
		Text: body.Text, NextRun: next, Enabled: true, Owner: body.Owner}
	sp.st.Timers = append(sp.st.Timers, t)
	sp.changed()
	sp.mu.Unlock()
	writeJSON(w, 200, t)
}

func (s *Server) superDeleteTimer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sp := s.sup
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for i, t := range sp.st.Timers {
		if t.ID == id {
			sp.st.Timers = append(sp.st.Timers[:i], sp.st.Timers[i+1:]...)
			sp.deletedTimers = append(sp.deletedTimers, id)
			sp.changed()
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
	}
	writeJSON(w, 404, map[string]any{"error": "no timer " + id})
}

// ---------------------------------------------------------------- settings

func (s *Server) hookKey() string {
	h := sha256.Sum256([]byte("collie-hooks:" + s.token))
	return hex.EncodeToString(h[:12])
}

func (s *Server) superSettings(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	sp.mu.Lock()
	st := sp.st.Settings
	st.RouterArgs = slices.Clone(st.RouterArgs)
	st.MorningBrief, st.WeeklyReview, st.StaleFollow, st.ProactiveCheckin = st.effectiveRoutines()
	pol := slices.Clone(sp.st.Policies)
	sp.mu.Unlock()
	writeJSONETag(w, r, map[string]any{
		"settings": st, "policies": pol,
		"hook_key": s.hookKey(), "router_dir": sp.routerDir(), "bin": sp.bin,
	})
}

// superSeen: a page of Collie is open in front of you. Its origin goes in
// the notifications' link.
func (s *Server) superSeen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !strings.HasPrefix(body.URL, "http://") && !strings.HasPrefix(body.URL, "https://") || len(body.URL) > 200 {
		body.URL = ""
	}
	s.sup.Seen(body.URL)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// superTyping receives a lightweight Web UI typing/upload heartbeat so the
// server can hold a just-sent Web message briefly while the human is still
// composing a follow-up or uploading an attachment, and dispatch immediately
// once they stop.
func (s *Server) superTyping(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Active    bool `json:"active"`
		Uploading bool `json:"uploading"`
	}
	if !decode(w, r, &body) {
		return
	}
	s.sup.SetWebTyping(body.Active || body.Uploading)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// superEarlier serves Collie's chat history, oldest first, in three modes:
//   - anchor=<id>&win=<N>: bidirectional context window around a target entry;
//   - after=<id>&limit=<N>: forward pagination toward newer entries;
//   - before=<id>[&limit=<N>|&until=<id>]: backward pagination (backward compatible).
func (s *Server) superEarlier(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	const (
		defaultPage = 80
		maxPage     = 200
		defaultWin  = 120
		maxWin      = 200
	)
	parseBounded := func(raw string, def, maxV int) int {
		if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n > 0 {
			if n > maxV {
				return maxV
			}
			return n
		}
		return def
	}
	sp := s.sup
	if q.Has("anchor") {
		anchor := idNum(q.Get("anchor"))
		if anchor <= 0 {
			writeJSON(w, 400, map[string]any{"error": "anchor?"})
			return
		}
		win := parseBounded(q.Get("win"), defaultWin, maxWin)
		sp.flush() // what memory has but the DB not yet
		es, hasOlder, hasNewer := entryHistoryWindow(sp.db, mainThread, anchor, win)
		if es == nil {
			es = []*Entry{}
		}
		oldestID, newestID := "", ""
		if len(es) > 0 {
			oldestID, newestID = es[0].ID, es[len(es)-1].ID
		}
		writeJSON(w, 200, map[string]any{
			"entries":   es,
			"more":      hasOlder,
			"has_older": hasOlder,
			"has_newer": hasNewer,
			"oldest_id": oldestID,
			"newest_id": newestID,
		})
		return
	}
	if q.Has("after") {
		after := idNum(q.Get("after"))
		if after <= 0 {
			writeJSON(w, 400, map[string]any{"error": "after?"})
			return
		}
		limit := parseBounded(q.Get("limit"), defaultPage, maxPage)
		sp.flush()
		es, hasNewer := entryHistoryAfter(sp.db, mainThread, after, limit)
		if es == nil {
			es = []*Entry{}
		}
		oldestID, newestID := "", ""
		if len(es) > 0 {
			oldestID, newestID = es[0].ID, es[len(es)-1].ID
		}
		writeJSON(w, 200, map[string]any{
			"entries":   es,
			"more":      hasNewer,
			"has_newer": hasNewer,
			"oldest_id": oldestID,
			"newest_id": newestID,
		})
		return
	}
	before := idNum(q.Get("before"))
	if before <= 0 {
		writeJSON(w, 400, map[string]any{"error": "before?"})
		return
	}
	sp.flush() // what memory has but the DB not yet
	page := parseBounded(q.Get("limit"), defaultPage, maxPage)
	var es []*Entry
	var more bool
	if until := idNum(q.Get("until")); until > 0 && until < before {
		es, more = entryHistoryUntil(sp.db, mainThread, before, until, 36, 10000)
	} else {
		es = entryHistory(sp.db, mainThread, before, page+1)
		more = len(es) > page
		if more {
			es = es[:page]
		}
	}
	if es == nil {
		es = []*Entry{}
	}
	for i, j := 0, len(es)-1; i < j; i, j = i+1, j-1 {
		es[i], es[j] = es[j], es[i]
	}
	oldestID, newestID := "", ""
	if len(es) > 0 {
		oldestID, newestID = es[0].ID, es[len(es)-1].ID
	}
	writeJSON(w, 200, map[string]any{
		"entries":   es,
		"more":      more,
		"has_older": more,
		"oldest_id": oldestID,
		"newest_id": newestID,
	})
}

// superSearch searches full chat:main history for user/collie messages.
func (s *Server) superSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	thread := r.URL.Query().Get("thread")
	limit := defaultSearchLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	writeJSON(w, 200, s.sup.Search(thread, q, limit))
}

// superLark says whom the hub's lark-cli would write to.
func (s *Server) superLark(w http.ResponseWriter, r *http.Request) {
	_, _, who, problem := lark.get(r.URL.Query().Has("fresh"))
	writeJSON(w, 200, map[string]any{"ready": problem == "", "who": who, "problem": problem})
}

func (s *Server) superSaveSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Settings      *Settings `json:"settings"`
		Policies      []Policy  `json:"policies"`
		ClearFallback bool      `json:"clear_fallback,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	var resolvedSwitchIDs []string
	var resolvedSwitchSummary string
	var syncMgr *IntegrationManager
	var wakeRouter bool
	sp.mu.Lock()
	if body.Settings != nil {
		prev := sp.st.Settings
		effPrev := sp.effectiveRouterSettingsLocked()
		ns := *body.Settings
		ov, ovErr := normalizeAndValidateEngineOverrides(ns.EngineOverrides)
		if ovErr != nil {
			sp.mu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": ovErr.Error(),
				"code":  "invalid_engine_override",
			})
			return
		}
		ns.EngineOverrides = ov
		ns.RouterKind = normalizeRouterWebKind(ns.RouterKind)
		if canon, ok := kinds[ns.RouterKind]; !ok || !isRouterKind(canon) {
			if p := s.localStandalonePlugin(ns.RouterKind); p != nil {
				ns.RouterKind = p.ID
			} else {
				ns.RouterKind = sp.st.Settings.RouterKind
			}
		}
		ns.RouterFallbackKind = normalizeRouterWebKind(ns.RouterFallbackKind)
		if ns.RouterFallbackKind != "" {
			if canon, ok := kinds[ns.RouterFallbackKind]; !ok || !isRouterKind(canon) {
				if p := s.localStandalonePlugin(ns.RouterFallbackKind); p != nil {
					ns.RouterFallbackKind = p.ID
				} else {
					ns.RouterFallbackKind = ""
				}
			}
		}
		if _, ok := kinds[ns.WorkerKind]; !ok {
			wk := strings.ToLower(strings.TrimSpace(ns.WorkerKind))
			if p := s.localStandalonePlugin(wk); p != nil {
				ns.WorkerKind = p.ID
			} else if ns.WorkerMachine != "" && pluginIDRe.MatchString(wk) && !pluginReservedID[wk] {
				ns.WorkerKind = wk
			} else {
				ns.WorkerKind = sp.st.Settings.WorkerKind
			}
		}
		if ns.NotifyLevel != "normal" {
			ns.NotifyLevel = "quiet"
		}
		for _, p := range []*string{&ns.RouterModel, &ns.RouterEffort, &ns.RouterFallbackModel, &ns.WorkerModel, &ns.WorkerEffort} {
			if *p = strings.TrimSpace(*p); !modelNameRe.MatchString(*p) {
				*p = ""
			}
		}
		if ns.RouterFallbackKind == "" {
			ns.RouterFallbackModel = ""
		}
		ns.RouterEffort = effectiveEffort(ns.RouterKind, ns.RouterModel, ns.RouterEffort)
		ns.WorkerEffort = effectiveEffort(ns.WorkerKind, ns.WorkerModel, ns.WorkerEffort)
		ns.migrateReply()
		if ns.DreamAt != "off" {
			var h, m int
			if _, err := fmt.Sscanf(ns.DreamAt, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
				ns.DreamAt = ""
			} else {
				ns.DreamAt = fmt.Sprintf("%02d:%02d", h, m)
			}
		}
		ns.normalizeRoutines(prev)
		if ns.RotatePct > 95 || (ns.RotatePct > 0 && ns.RotatePct < 20) {
			ns.RotatePct = 0
		} else if ns.RotatePct < 0 {
			ns.RotatePct = -1
		}
		if ns.WorkerIdleGCMinutes < 0 {
			ns.WorkerIdleGCMinutes = -1
		}
		if ns.WorkerMaxLivePerMachine < 0 {
			ns.WorkerMaxLivePerMachine = -1
		}
		ns.WorkerMachine = s.machineByName(ns.WorkerMachine)
		if ns.WorkerMachine == "" {
			// Paths on other computers are resolved there, against their home.
			ns.WorkerCwd = s.expand(ns.WorkerCwd)
		} else if ns.WorkerCwd == "" {
			ns.WorkerCwd = "~"
		}
		routerPrimaryChanged := ns.RouterKind != prev.RouterKind || ns.RouterModel != prev.RouterModel || ns.RouterEffort != prev.RouterEffort
		if routerPrimaryChanged || body.ClearFallback {
			sp.clearRouterFallbackLocked()
			sp.routerErr = nil
			sp.routerLaunchAt = time.Time{}
			sp.routerRetries = 0
			sp.cancelRouterRetryLocked()
			resolvedSwitchSummary = "已切至 " + sp.formatRouterTargetLabel(ns.RouterKind, ns.RouterModel)
			resolvedSwitchIDs = sp.resolveOpenSwitchCardsLocked(resolvedSwitchSummary, time.Now())
			syncMgr = sp.integrations
		}
		// If a pre-upgrade router is already running without a saved router_launch
		// snapshot, remember the settings it was running with so changes to
		// router_args or ask_permissions also surface router.pending accurately.
		effNext := ns
		if fb := sp.routerFallbackLocked(); fb != nil && fb.Active && strings.TrimSpace(fb.ToKind) != "" {
			effNext.RouterKind = fb.ToKind
			effNext.RouterModel = fb.ToModel
			effNext.RouterEffort = effectiveEffort(fb.ToKind, fb.ToModel, "")
		}
		if !routerLaunchEqual(routerLaunchOf(effPrev), routerLaunchOf(effNext)) {
			sp.pendingHandoverRetryAfter = time.Time{}
			wakeRouter = true
			if sp.routerLaunchLocked() == nil {
				prevLaunch := routerLaunchOf(effPrev)
				if run := sp.routerRunLocked(); run != nil {
					prevLaunch.Model, prevLaunch.Effort = run[0], run[1]
				}
				sp.setRouterLaunch(prevLaunch)
			}
		}
		sp.st.Settings = ns
	}
	if body.Policies != nil {
		valid := []Policy{}
		for _, p := range body.Policies {
			if p.Source != "" && (p.Action == "respond" || p.Action == "candidate" || p.Action == "ignore") {
				valid = append(valid, p)
			}
		}
		sp.st.Policies = valid
	}
	sp.changed()
	respSettings := sp.st.Settings
	respSettings.RouterArgs = slices.Clone(respSettings.RouterArgs)
	respSettings.EngineOverrides = cloneEngineOverrides(respSettings.EngineOverrides)
	respSettings.MorningBrief, respSettings.WeeklyReview, respSettings.StaleFollow, respSettings.ProactiveCheckin = respSettings.effectiveRoutines()
	policies := sp.st.Policies
	sp.mu.Unlock()
	if body.Settings != nil {
		// ROUTER.md quotes some settings (reply length, where workers go).
		if err := sp.writeRouterFiles(); err != nil {
			log.Printf("router files: %v", err)
		}
	}
	if wakeRouter {
		sp.wakeRouterLoop()
	}
	if syncMgr != nil && len(resolvedSwitchIDs) > 0 {
		for _, rid := range resolvedSwitchIDs {
			rid := rid
			go syncMgr.SyncResolved(context.Background(), rid, resolvedSwitchSummary, "")
		}
	}
	writeJSON(w, 200, map[string]any{"settings": respSettings, "policies": policies})
}

type recoverRouterRequest struct {
	EntryID        string `json:"entry_id,omitempty"`
	OptionIndex    *int   `json:"option_index,omitempty"`
	RestorePrimary bool   `json:"restore_primary,omitempty"`
}

// superRecoverRouter handles one-click router recovery from a quota-switch card
// (entry_id + option_index) as well as restoring the user's primary model from
// an active temporary fallback override (restore_primary: true).
func (s *Server) superRecoverRouter(w http.ResponseWriter, r *http.Request) {
	var body recoverRouterRequest
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	ctx := r.Context()
	if body.RestorePrimary {
		kind, model, mode, err := sp.RestorePrimaryRouter(ctx)
		if err != nil {
			if errors.Is(err, ErrHandoverInProgress) || errors.Is(err, ErrHandoverRouterBusy) ||
				errors.Is(err, ErrHandoverHubUpdating) || errors.Is(err, ErrHandoverRouterDown) {
				writeHandoverError(w, err)
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "restore_failed"})
			return
		}
		sp.mu.Lock()
		respSettings := sp.st.Settings
		respSettings.RouterArgs = slices.Clone(respSettings.RouterArgs)
		respSettings.EngineOverrides = cloneEngineOverrides(respSettings.EngineOverrides)
		respSettings.MorningBrief, respSettings.WeeklyReview, respSettings.StaleFollow, respSettings.ProactiveCheckin = respSettings.effectiveRoutines()
		sp.mu.Unlock()
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":       true,
			"mode":     mode,
			"kind":     kind,
			"model":    model,
			"label":    sp.formatRouterTargetLabel(kind, model),
			"settings": respSettings,
		})
		return
	}
	if strings.TrimSpace(body.EntryID) == "" || body.OptionIndex == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "entry_id and option_index are required", "code": "invalid_request"})
		return
	}
	opt, requeued, err := sp.ApplyQuotaSwitchRecovery(ctx, body.EntryID, *body.OptionIndex)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "recover_failed"})
		return
	}
	sp.mu.Lock()
	respSettings := sp.st.Settings
	respSettings.RouterArgs = slices.Clone(respSettings.RouterArgs)
	respSettings.EngineOverrides = cloneEngineOverrides(respSettings.EngineOverrides)
	respSettings.MorningBrief, respSettings.WeeklyReview, respSettings.StaleFollow, respSettings.ProactiveCheckin = respSettings.effectiveRoutines()
	sp.mu.Unlock()
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":       true,
		"mode":     "restart",
		"kind":     opt.Kind,
		"model":    opt.Model,
		"effort":   opt.Effort,
		"label":    opt.Label,
		"target":   sp.formatRouterTargetLabel(opt.Kind, opt.Model),
		"requeued": requeued,
		"settings": respSettings,
	})
}

type restartRouterRequest struct {
	Handover bool `json:"handover,omitempty"`
}

func (s *Server) superRestartRouter(w http.ResponseWriter, r *http.Request) {
	var body restartRouterRequest
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
			return
		}
	}
	ctx := r.Context()
	if !body.Handover {
		s.sup.RestartRouter(ctx)
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "restart"})
		return
	}
	// Applying pending settings (e.g. same-engine model switch) prefers a
	// memory handover first so finishHandover relaunches the new model without
	// losing in-session context. Direct RestartRouter remains the fallback when
	// no live router can accept a handover prompt (and remains the sole path
	// when handover is omitted for fault-recovery/force restarts).
	preflightErr := s.sup.handoverPreflight(ctx)
	switch {
	case errors.Is(preflightErr, ErrHandoverInProgress),
		errors.Is(preflightErr, ErrHandoverRouterBusy),
		errors.Is(preflightErr, ErrHandoverHubUpdating):
		writeHandoverError(w, preflightErr)
		return
	case errors.Is(preflightErr, ErrHandoverRouterDown):
		s.sup.RestartRouter(ctx)
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "restart"})
		return
	}
	pct, err := s.sup.RequestHandover(ctx)
	if err != nil {
		if errors.Is(err, ErrHandoverRouterDown) {
			s.sup.RestartRouter(ctx)
			writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "restart"})
			return
		}
		writeHandoverError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "handover", "pct": pct})
}

// superHandover starts a human-requested memory handover immediately. The
// guards in RequestHandover map to 409 (state conflict) or 503 (dependency
// unavailable); the prompt delivery failure maps to 502.
func (s *Server) superHandover(w http.ResponseWriter, r *http.Request) {
	pct, err := s.sup.RequestHandover(r.Context())
	if err != nil {
		writeHandoverError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "pct": pct})
}

// ---------------------------------------------------------------- integrations

// hookBaseURL returns the hub's best non-loopback HTTP(S) base URL for
// external webhook callers (CI, cron scripts, monitors). Reuses peerAddrs so
// explicit -url / COLLIE_URL, non-loopback request hosts, and detected LAN
// addresses follow the same sanitization and priority rules. Returns "" when
// only loopback addresses exist so callers fall back to location.origin.
func (s *Server) hookBaseURL(r *http.Request) string {
	for _, a := range s.peerAddrs(r) {
		if classifyPeerAddr(a) != peerAddrLoopback {
			return a
		}
	}
	return ""
}

func (s *Server) superIntegrations(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	var list []IntegrationView
	var sum IntegrationsSummary
	if sp.integrations != nil {
		list = sp.integrations.ListViews()
		sum = sp.integrations.Summary()
	} else {
		list = []IntegrationView{}
	}
	sp.mu.Lock()
	st := sp.st.Settings
	sp.mu.Unlock()
	resp := map[string]any{
		"integrations": list,
		"summary":      sum,
		"hook_key":     s.hookKey(),
		"notify": map[string]any{
			"notify_webhook": st.NotifyWebhook,
			"notify_lark":    st.NotifyLark,
			"always_notify":  st.AlwaysNotify,
			"notify_level":   st.NotifyLevel,
		},
	}
	if base := s.hookBaseURL(r); base != "" {
		resp["hook_base_url"] = base
	}
	writeJSONETag(w, r, resp)
}

func (s *Server) superSaveIntegration(w http.ResponseWriter, r *http.Request) {
	if s.sup.integrations == nil {
		writeJSON(w, 503, map[string]any{"error": "integrations manager not ready"})
		return
	}
	kind := strings.ToLower(strings.TrimSpace(r.PathValue("kind")))
	var req SaveRequest
	if !decode(w, r, &req) {
		return
	}
	view, err := s.sup.integrations.Save(kind, req)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"integration": view,
		"summary":     s.sup.integrations.Summary(),
	})
}

func (s *Server) superTestIntegration(w http.ResponseWriter, r *http.Request) {
	if s.sup.integrations == nil {
		writeJSON(w, 503, map[string]any{"error": "integrations manager not ready"})
		return
	}
	kind := strings.ToLower(strings.TrimSpace(r.PathValue("kind")))
	var req SaveRequest
	// Allow empty body or partial JSON overlay.
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeJSON(w, 400, map[string]any{"error": "invalid JSON body"})
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res, err := s.sup.integrations.Test(ctx, kind, req)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) superSampleIntegration(w http.ResponseWriter, r *http.Request) {
	if s.sup.integrations == nil {
		writeJSON(w, 503, map[string]any{"error": "integrations manager not ready"})
		return
	}
	kind := strings.ToLower(strings.TrimSpace(r.PathValue("kind")))
	var req SaveRequest
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeJSON(w, 400, map[string]any{"error": "invalid JSON body"})
			return
		}
	}
	limit := forgeDefaultSampleLimit
	if q := strings.TrimSpace(r.URL.Query().Get("limit")); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 && n <= 10 {
			limit = n
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	samples, err := s.sup.integrations.SamplePull(ctx, kind, req, limit)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": cleanAuthError(err), "samples": []SampleEvent{}})
		return
	}
	if samples == nil {
		samples = []SampleEvent{}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "samples": samples})
}

func (s *Server) superProbeIntegration(w http.ResponseWriter, r *http.Request) {
	kind := strings.ToLower(strings.TrimSpace(r.PathValue("kind")))
	switch kind {
	case feishuKind:
		_, openID, who, problem := lark.get(true)
		writeJSON(w, 200, map[string]any{
			"ready":   problem == "" && openID != "",
			"open_id": openID,
			"who":     who,
			"problem": problem,
		})
	default:
		if s.sup.integrations == nil {
			writeJSON(w, 503, map[string]any{"error": "integrations manager not ready"})
			return
		}
		var req SaveRequest
		if r.Body != nil {
			raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			if len(strings.TrimSpace(string(raw))) > 0 {
				_ = json.Unmarshal(raw, &req)
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		res, err := s.sup.integrations.Probe(ctx, kind, req)
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, res)
	}
}

func (s *Server) superFeishuPair(w http.ResponseWriter, r *http.Request) {
	if s.sup.feishu == nil {
		writeJSON(w, 503, map[string]any{"error": "feishu integration not available"})
		return
	}
	var body struct {
		Cancel bool `json:"cancel"`
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if len(strings.TrimSpace(string(raw))) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	if body.Cancel {
		s.sup.feishu.StopPairing()
		writeJSON(w, 200, map[string]any{"ok": true, "active": false})
		return
	}
	exp, err := s.sup.feishu.StartPairing(feishuDefaultPairWindow)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":         true,
		"active":     true,
		"expires_at": exp,
		"message":    "请在 2 分钟内用飞书给机器人发任意一条私信，系统将自动锁定你的 OpenID。",
	})
}

func (s *Server) superFeishuOnboardStart(w http.ResponseWriter, r *http.Request) {
	if s.sup == nil || s.sup.feishuOnboard == nil {
		writeJSON(w, 503, map[string]any{"error": "feishu onboard not available"})
		return
	}
	var req FeishuOnboardStartRequest
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeJSON(w, 400, map[string]any{"error": "invalid JSON body"})
			return
		}
	}
	view, err := s.sup.feishuOnboard.Start(r.Context(), req)
	if err != nil {
		var bad *feishuOnboardBadRequestError
		if errors.As(err, &bad) {
			writeJSON(w, 400, map[string]any{"error": bad.Error()})
			return
		}
		writeJSON(w, 502, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, view)
}

func (s *Server) superFeishuOnboardStatus(w http.ResponseWriter, r *http.Request) {
	if s.sup == nil || s.sup.feishuOnboard == nil {
		writeJSON(w, 503, map[string]any{"error": "feishu onboard not available"})
		return
	}
	writeJSON(w, 200, s.sup.feishuOnboard.Status())
}

func (s *Server) superFeishuOnboardCancel(w http.ResponseWriter, r *http.Request) {
	if s.sup == nil || s.sup.feishuOnboard == nil {
		writeJSON(w, 503, map[string]any{"error": "feishu onboard not available"})
		return
	}
	s.sup.feishuOnboard.Cancel()
	writeJSON(w, 200, map[string]any{"ok": true, "state": feishuOnboardStateIdle})
}

func (s *Server) superFeishuReply(w http.ResponseWriter, r *http.Request) {
	if s.sup == nil || s.sup.feishu == nil {
		writeJSON(w, 503, map[string]any{"error": "feishu integration not available"})
		return
	}
	var body struct {
		ChatID           string       `json:"chat_id"`
		ReplyToMessageID string       `json:"reply_to_message_id"`
		Text             string       `json:"text"`
		Confirm          confirmParam `json:"confirm"`
		ApprovalToken    string       `json:"approval_token"`
		NoMention        bool         `json:"no_mention"`
	}
	if !decode(w, r, &body) {
		return
	}
	confirmed, token := resolveConfirmToken(body.Confirm, body.ApprovalToken)
	if !confirmed {
		writeJSON(w, 400, map[string]any{"error": "必须先获主人明确确认并传入有效审批令牌（confirm / approval_token）才能向飞书群回复"})
		return
	}
	targetKey := strings.TrimSpace(body.ChatID) + ":" + strings.TrimSpace(body.ReplyToMessageID)
	if err := s.sup.validateApprovalToken(token, approvalActionFeishuReply, targetKey); err != nil {
		resp := map[string]any{"error": err.Error()}
		if code := approvalErrCode(err); code != "" {
			resp["code"] = code
		}
		writeJSON(w, approvalHTTPStatus(err), resp)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	receipt, err := s.sup.feishu.ReplyFeedbackGroup(ctx, body.ChatID, body.ReplyToMessageID, body.Text, FeishuFeedbackReplyOptions{
		NoMention: body.NoMention,
		BeforeSend: func() error {
			return s.sup.consumeApprovalToken(token, approvalActionFeishuReply, targetKey)
		},
	})
	if err != nil {
		if code := approvalErrCode(err); code != "" {
			writeJSON(w, approvalHTTPStatus(err), map[string]any{"error": err.Error(), "code": code})
			return
		}
		msg := err.Error()
		if s.sup.integrations != nil {
			msg = s.sup.integrations.redact(msg)
		}
		status := http.StatusBadRequest
		if strings.Contains(msg, "feishu feedback reply failed") {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, map[string]any{"error": msg})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":                  true,
		"kind":                feishuKind,
		"chat_id":             receipt.ChatID,
		"reply_to_message_id": strings.TrimSpace(body.ReplyToMessageID),
		"message_id":          receipt.ExternalID,
	})
}

func (s *Server) superForgeComment(w http.ResponseWriter, r *http.Request) {
	if s.sup == nil || s.sup.integrations == nil {
		writeJSON(w, 503, map[string]any{"error": "integrations manager not ready"})
		return
	}
	kind := strings.ToLower(strings.TrimSpace(r.PathValue("kind")))
	var req struct {
		Thread        string       `json:"thread"`
		Repo          string       `json:"repo"`
		Number        int          `json:"number"`
		Kind          string       `json:"kind"`
		Body          string       `json:"body"`
		Text          string       `json:"text"`
		Confirm       confirmParam `json:"confirm"`
		ApprovalToken string       `json:"approval_token"`
	}
	if !decode(w, r, &req) {
		return
	}
	confirmed, token := resolveConfirmToken(req.Confirm, req.ApprovalToken)
	if !confirmed {
		writeJSON(w, 400, map[string]any{"error": "必须先获主人明确确认并传入有效审批令牌（confirm / approval_token）才能在远端发表评论"})
		return
	}
	preTarget := strings.TrimSpace(req.Thread)
	if preTarget == "" && strings.TrimSpace(req.Repo) != "" && req.Number > 0 {
		preTarget = fmt.Sprintf("%s:%s#%d", kind, normalizeForgeRepo(req.Repo), req.Number)
	}
	if err := s.sup.validateApprovalToken(token, approvalActionForgeComment, preTarget); err != nil {
		resp := map[string]any{"error": err.Error()}
		if code := approvalErrCode(err); code != "" {
			resp["code"] = code
		}
		writeJSON(w, approvalHTTPStatus(err), resp)
		return
	}
	repo := strings.TrimSpace(req.Repo)
	number := req.Number
	if strings.TrimSpace(req.Thread) != "" {
		prov, trRepo, trNum, ok := parseForgeThread(req.Thread)
		if !ok {
			writeJSON(w, 400, map[string]any{"error": "无效的 thread 格式，应为 <provider>:<owner>/<repo>#<number>"})
			return
		}
		if prov != kind {
			writeJSON(w, 400, map[string]any{"error": fmt.Sprintf("thread 所属平台 %q 与目标接入 %q 不一致", prov, kind)})
			return
		}
		if repo != "" && normalizeForgeRepo(repo) != trRepo {
			writeJSON(w, 400, map[string]any{"error": "repo 与 thread 中的仓库不一致"})
			return
		}
		if number > 0 && number != trNum {
			writeJSON(w, 400, map[string]any{"error": "number 与 thread 中的编号不一致"})
			return
		}
		repo = trRepo
		number = trNum
	}
	commentBody := strings.TrimSpace(req.Body)
	if commentBody == "" {
		commentBody = strings.TrimSpace(req.Text)
	}
	if commentBody == "" {
		writeJSON(w, 400, map[string]any{"error": "评论内容不能为空"})
		return
	}

	adapter := s.sup.integrations.Adapter(kind)
	if adapter == nil {
		writeJSON(w, 404, map[string]any{"error": fmt.Sprintf("未找到代码托管接入：%s", kind)})
		return
	}
	ga, ok := adapter.(*GitForgeAdapter)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": fmt.Sprintf("接入 %s 不支持发表代码托管评论", kind)})
		return
	}

	finalTarget := fmt.Sprintf("%s:%s#%d", kind, normalizeForgeRepo(repo), number)
	if err := s.sup.consumeApprovalToken(token, approvalActionForgeComment, finalTarget); err != nil {
		resp := map[string]any{"error": err.Error()}
		if code := approvalErrCode(err); code != "" {
			resp["code"] = code
		}
		writeJSON(w, approvalHTTPStatus(err), resp)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := ga.PostComment(ctx, ForgeCommentTarget{
		Repo:   repo,
		Number: number,
		Kind:   strings.TrimSpace(req.Kind),
	}, commentBody)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":         true,
		"provider":   res.Provider,
		"repo":       res.Repo,
		"number":     res.Number,
		"comment_id": res.CommentID,
		"url":        res.URL,
	})
}

func (s *Server) superTestNotify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if len(strings.TrimSpace(string(raw))) > 0 {
		_ = json.Unmarshal(raw, &body)
	}
	targetURL := strings.TrimSpace(body.URL)
	if targetURL == "" {
		s.sup.mu.Lock()
		targetURL = strings.TrimSpace(s.sup.st.Settings.NotifyWebhook)
		s.sup.mu.Unlock()
	}
	if !strings.HasPrefix(targetURL, "http://") && !strings.HasPrefix(targetURL, "https://") {
		writeJSON(w, 400, map[string]any{"error": "请填写以 http:// 或 https:// 开头的推送地址"})
		return
	}
	msg := "Collie · 测试提醒：通用单向推送通路正常。"
	payload, _ := json.Marshal(map[string]any{
		"msg_type": "text", "content": map[string]string{"text": msg},
		"text": msg,
	})
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, strings.NewReader(string(payload)))
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": "推送地址格式无效"})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": "发送失败：" + err.Error()})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		writeJSON(w, 502, map[string]any{"error": fmt.Sprintf("目标地址返回 HTTP %d", resp.StatusCode)})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": fmt.Sprintf("测试提醒已发送（HTTP %d）", resp.StatusCode)})
}

// ---------------------------------------------------------------- webhooks

// webhook ingests external events (GitHub, Feishu/Lark, anything that can
// POST JSON). It acknowledges immediately; filtering and routing happen in
// the inbox, never in the request path.
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	want := s.hookKey()
	if subtle.ConstantTimeCompare([]byte(key), []byte(want)) != 1 && !s.authed(r) {
		writeJSON(w, 401, map[string]any{"error": "bad hook key"})
		return
	}
	src := strings.ToLower(r.PathValue("source"))
	if !nameRe.MatchString(src) {
		writeJSON(w, 400, map[string]any{"error": "bad source name"})
		return
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	var payload map[string]any
	json.Unmarshal(raw, &payload)

	// Feishu/Lark URL verification handshake.
	if payload["type"] == "url_verification" {
		writeJSON(w, 200, map[string]any{"challenge": payload["challenge"]})
		return
	}

	thread, from, text, idem := genericEvent(src, payload, raw, r)
	switch {
	case r.Header.Get("X-GitHub-Event") != "":
		thread, from, text = githubEvent(r.Header.Get("X-GitHub-Event"), payload)
		idem = r.Header.Get("X-GitHub-Delivery")
	case payload["header"] != nil && payload["event"] != nil:
		thread, from, text, idem = feishuEvent(payload)
	}
	if text == "" {
		writeJSON(w, 202, map[string]any{"ok": true, "ignored": "empty event"})
		return
	}
	t := s.sup.Ingest("webhook:"+src, thread, from, text, idem, "", "")
	res := map[string]any{"ok": true}
	if t != nil {
		res["trigger"], res["action"] = t.ID, t.Action
	} else {
		res["duplicate"] = true
	}
	writeJSON(w, 202, res)
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return fmt.Sprintf("%.0f", x)
	}
	return ""
}

func dig(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func genericEvent(src string, p map[string]any, raw []byte, r *http.Request) (thread, from, text, idem string) {
	thread = r.Header.Get("X-Collie-Thread")
	if thread == "" {
		thread = str(p["thread"])
	}
	if thread == "" {
		thread = src
	}
	if !strings.Contains(thread, ":") {
		thread = src + ":" + thread
	}
	from = str(p["from"])
	text = str(p["text"])
	if text == "" {
		text = clip(string(raw), 4000)
	}
	idem = r.Header.Get("X-Idempotency-Key")
	if idem == "" {
		idem = str(p["id"])
	}
	return
}

func githubEvent(kind string, p map[string]any) (thread, from, text string) {
	repo := str(dig(p, "repository", "full_name"))
	num := str(dig(p, "issue", "number"))
	if num == "" {
		num = str(dig(p, "pull_request", "number"))
	}
	if num == "" {
		num = str(p["number"])
	}
	thread = "github:" + repo
	if num != "" {
		thread += "#" + num
	}
	from = str(dig(p, "sender", "login"))
	title := str(dig(p, "issue", "title"))
	if title == "" {
		title = str(dig(p, "pull_request", "title"))
	}
	body := str(dig(p, "comment", "body"))
	if body == "" {
		body = str(dig(p, "review", "body"))
	}
	if body == "" {
		body = str(dig(p, "issue", "body"))
	}
	if body == "" {
		body = str(dig(p, "pull_request", "body"))
	}
	url := str(dig(p, "comment", "html_url"))
	if url == "" {
		url = str(dig(p, "issue", "html_url"))
	}
	if url == "" {
		url = str(dig(p, "pull_request", "html_url"))
	}
	if kind == "check_run" || kind == "workflow_run" || kind == "check_suite" {
		name := str(dig(p, kind, "name"))
		concl := str(dig(p, kind, "conclusion"))
		branch := str(dig(p, kind, "head_branch"))
		url = str(dig(p, kind, "html_url"))
		if concl == "" {
			return thread, from, ""
		}
		return thread, from, fmt.Sprintf("GitHub %s %q on %s: %s\n%s", kind, name, branch, concl, url)
	}
	text = fmt.Sprintf("GitHub %s/%s on %s: %s\n%s\n%s", kind, str(p["action"]), thread, title, clip(body, 2500), url)
	return thread, from, strings.TrimSpace(text)
}

func feishuEvent(p map[string]any) (thread, from, text, idem string) {
	idem = str(dig(p, "header", "event_id"))
	msg, _ := dig(p, "event", "message").(map[string]any)
	if msg == nil {
		return "feishu:events", "", clip(fmt.Sprint(p["event"]), 2000), idem
	}
	chat := str(msg["chat_id"])
	root := str(msg["root_id"])
	if root == "" {
		root = str(msg["message_id"])
	}
	thread = "feishu:" + chat + ":" + root
	from = str(dig(p, "event", "sender", "sender_id", "open_id"))
	var content struct {
		Text string `json:"text"`
	}
	json.Unmarshal([]byte(str(msg["content"])), &content)
	text = content.Text
	if text == "" {
		text = "[" + str(msg["message_type"]) + " message]"
	}
	return thread, from, "Feishu message in " + chat + ":\n" + text, idem
}

// machineByName accepts a machine id or its display name ("" or "hub" = the
// hub's own machine).
func (s *Server) machineByName(n string) string {
	n = strings.TrimSpace(n)
	if n == "" || n == "hub" || n == "local" {
		return ""
	}
	for _, m := range s.herdr.Machines() {
		if m.ID == n || strings.EqualFold(m.Name, n) {
			return m.ID
		}
	}
	return n
}

// modelNameRe: model ids and effort names go onto a command line as one argument.
var modelNameRe = regexp.MustCompile(`^[A-Za-z0-9._:/@\[\]=,-]{0,120}$`)

// superAnswer: the router answers a dialog a worker is stuck on, by choice
// number, label words or "esc". The human sees what it picked.
func (s *Server) superAnswer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Worker string `json:"worker"`
		Choice string `json:"choice"`
	}
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[body.Worker]
	sp.mu.Unlock()
	if wk == nil || wk.Ended || wk.PaneID == "" {
		writeJSON(w, 404, map[string]any{"error": "no running worker " + body.Worker})
		return
	}
	label := "Esc"
	var err error
	if strings.EqualFold(strings.TrimSpace(body.Choice), "esc") {
		// Always allow escaping non-standard submenus/banners (e.g. Codex hooks
		// detail tables or startup overlays) even when screenAsks() is false.
		err = s.herdr.Call(r.Context(), "pane.send_keys", map[string]any{"pane_id": wk.PaneID, "keys": []string{"esc"}}, nil)
	} else {
		rr, readErr := s.herdr.Read(r.Context(), wk.PaneID, "detection", "text", 0)
		if readErr != nil {
			fail(w, readErr)
			return
		}
		if !screenAsks(rr.Text) {
			writeJSON(w, 409, map[string]any{"error": body.Worker + " isn't showing a dialog now"})
			return
		}
		a := parseApproval(rr.Text)
		c, ok := pickChoice(a, body.Choice)
		if !ok {
			var list []string
			for i, c := range a.Choices {
				list = append(list, fmt.Sprintf("%d. %s", i+1, c.Label))
			}
			writeJSON(w, 400, map[string]any{"error": "no single choice matches " + strconv.Quote(body.Choice), "choices": list})
			return
		}
		label, err = strings.Join(strings.Fields(c.Label), " "), sp.choose(r.Context(), wk.PaneID, c)
	}
	if err != nil {
		fail(w, err)
		return
	}
	sp.mu.Lock()
	sp.noteAnsweredLocked(wk)
	sp.addEntryLocked("event", wk.Thread, "替 "+wk.Name+" 选了："+clip(label, 80), wk.Name, "info")
	sp.mu.Unlock()
	writeJSON(w, 200, map[string]any{"ok": true, "picked": label})
}
