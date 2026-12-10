package collie

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

func (s *Server) superRoutes(mux *http.ServeMux) {
	api := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.auth(h)) }
	api("GET /api/super", s.superSnapshot)
	api("GET /api/super/events", s.superEvents)
	api("POST /api/super/say", s.superSay)
	api("POST /api/super/resend", s.superResend)
	api("POST /api/super/ask-reply", s.superAskReply)
	api("POST /api/super/reply", s.superReply)
	api("POST /api/super/react", s.superReact)
	api("POST /api/super/dismiss", s.superDismiss)
	api("POST /api/super/dismiss-all", s.superDismissAll)
	api("POST /api/super/apply-recommended", s.superApplyRecommended)
	api("POST /api/super/later", s.superLater)
	api("POST /api/super/pin", s.superPin)
	api("POST /api/super/topics/pin", s.superTopicPin)
	api("POST /api/chat/read", s.superMarkRead)
	api("POST /api/chat/delete", s.superDeleteChat)
	api("POST /api/chat/clap", s.superClap)
	api("POST /api/chat/downvote", s.superDownvote)
	api("POST /api/chat/react", s.superReact)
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
	api("POST /api/super/memory/task-state", s.superMemoryTaskState)
	api("GET /api/memory/export", s.memoryExport)
	api("POST /api/memory/import", s.memoryImport)
	api("POST /api/super/dream", s.superDream)
	api("POST /api/super/handover", s.superHandover)
	api("POST /api/super/router/restart", s.superRestartRouter)
	api("GET /api/super/engines", s.superRouterEngines)
	api("POST /api/super/router/engine", s.superSwitchRouterEngine)
	api("POST /api/super/router/engine/cancel", s.superCancelSwitchRouterEngine)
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
	api("POST /api/super/approvals/consume", s.superConsumeApproval)
	api("POST /api/super/notify/test", s.superTestNotify)
	s.localPluginRoutes(mux)
	mux.HandleFunc("POST /hooks/{source}", s.webhook)
}

// ---------------------------------------------------------------- shared HTTP helpers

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

func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Body == nil {
		return true
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body"})
		return false
	}
	return true
}

func (s *Server) hookKey() string {
	h := sha256.Sum256([]byte("collie-hooks:" + s.token))
	return hex.EncodeToString(h[:12])
}

// machineByName accepts a machine id or its display name ("" or "hub" = the
// hub's own machine).
func (s *Server) machineByName(n string) string {
	n = strings.TrimSpace(n)
	if n == "" || n == "hub" || n == "local" {
		return ""
	}
	for _, m := range s.herdr.Machines() {
		if m.ID == n || strings.EqualFold(m.Name, n) || (strings.TrimSpace(m.Alias) != "" && strings.EqualFold(strings.TrimSpace(m.Alias), n)) {
			return m.ID
		}
	}
	return n
}

// modelNameRe: model ids and effort names go onto a command line as one argument.
var modelNameRe = regexp.MustCompile(`^[A-Za-z0-9._:/@\[\]=,-]{0,120}$`)

func (sp *Super) settingsSnapshotLocked() Settings {
	st := sp.st.Settings
	st.RouterArgs = slices.Clone(st.RouterArgs)
	st.EngineOverrides = cloneEngineOverrides(st.EngineOverrides)
	st.MorningBrief, st.WeeklyReview, st.StaleFollow, st.ProactiveCheckin = st.effectiveRoutines()
	st.AutoUpdate = newBool(st.autoUpdateEnabled())
	st.DelegateDecisionEnabled = newBool(st.delegateDecisionEnabled())
	st.DelegateDecisionLabel = newString(st.delegateDecisionLabel())
	return st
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
	// PendingSwitch is non-nil while a cross-engine switch is queued behind an
	// active router turn and will automatically hand over once the turn settles.
	PendingSwitch *PendingEngineSwitchView `json:"pending_switch,omitempty"`
}

type routerSilentAckState struct {
	Seq     uint64    `json:"seq"`
	Entries []string  `json:"entries,omitempty"`
	At      time.Time `json:"at"`
}

const routerSilentAckTTL = 15 * time.Second

type superView struct {
	ChatRevision   int        `json:"chat_revision,omitempty"`
	DeletedEntries []string   `json:"deleted_entries,omitempty"`
	Router         routerView `json:"router"`
	Entries        []*Entry   `json:"entries"`
	Earlier        bool       `json:"earlier,omitempty"` // older chat than Entries: /api/super/earlier
	// Pending: active Collie --opt and --check messages in chat:main (within 24h).
	Pending []PendingItem `json:"pending"`
	// Pinned: messages in chat:main manually pinned by the human (separate from Pending).
	Pinned []PinnedItem `json:"pinned"`
	// PinnedTopics: topic titles/keys manually pinned by the human, preserving pin order.
	PinnedTopics []string `json:"pinned_topics"`
	// Topics: compact summaries for recent chat:main topics extending before Entries[0].
	Topics []SuperTopicView `json:"topics,omitempty"`
	// WaitingTimers: earliest next_run per topic for active one-shot main-chat timers.
	WaitingTimers []WaitingTimerView `json:"waiting_timers,omitempty"`
	// MsgStates maps entry_id -> live lifecycle state (queued | processing | missed)
	// for unclosed active human chat:main messages. Replied messages are omitted.
	MsgStates map[string]MsgStateView `json:"msg_states,omitempty"`
	// LastReadEntryID: persisted main-chat read watermark shared across devices.
	LastReadEntryID     string                  `json:"last_read_entry_id,omitempty"`
	Workers             []*Worker               `json:"workers"`
	EndedWorkerIndex    []EndedWorkerIndexEntry `json:"ended_worker_index,omitempty"`
	EndedWorkersTotal   int                     `json:"ended_workers_total,omitempty"`
	EndedWorkersOmitted int                     `json:"ended_workers_omitted,omitempty"`
	Queued              int                     `json:"queued"`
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
	// PendingUpdate surfaces an active queued/pre-downloading/restarting Hub update.
	PendingUpdate *PendingUpdateView `json:"pending_update,omitempty"`
	// UpdateError surfaces a brief failure notice when a manual queued update fails pre-download/rename.
	UpdateError *UpdateErrorView `json:"update_error,omitempty"`
	// TasksSig is a lightweight signature (count + mtime hash) of memory/tasks/*.md
	// so live clients refresh the notebook automatically on background task edits.
	TasksSig string `json:"tasks_sig,omitempty"`
	// DelegateDecision carries cross-device preference for the single
	// decision-bar delegate button (enabled flag + optional custom copy).
	DelegateDecision *DelegateDecisionPrefView `json:"delegate_decision,omitempty"`
}

type DelegateDecisionPrefView struct {
	Enabled bool   `json:"enabled"`
	Label   string `json:"label,omitempty"`
}

type followView struct {
	Next     time.Time `json:"next"`
	NextText string    `json:"next_text"` // what it will look at then
}

// EndedWorkerIndexEntry carries minimal metadata for ended workers within the
// 12h snapshot window that fall beyond superDefaultEndedWorkersCap. Heavy text
// fields (task, last_report, last_error, note, workspace_history) are omitted
// so /api/super stays compact while sidebar session filtering, task search,
// inline worker chips, and memory crew links retain 100% fidelity.
type EndedWorkerIndexEntry struct {
	Name       string    `json:"name"`
	Label      string    `json:"label,omitempty"`
	Kind       string    `json:"kind,omitempty"`
	Machine    string    `json:"machine,omitempty"`
	Status     string    `json:"status"`
	Ended      bool      `json:"ended"`
	Session    string    `json:"session,omitempty"`
	SessionKey string    `json:"session_key,omitempty"`
	CreatedBy  string    `json:"created_by,omitempty"`
	CreatedAt  time.Time `json:"created_at,omitempty"`
	EndedAt    time.Time `json:"ended_at,omitzero"`
	Topic      string    `json:"topic,omitempty"`
}

func workerSessionKey(machine, session string) string {
	if session == "" {
		return ""
	}
	b, _ := json.Marshal([3]string{"", machine, session})
	return string(b)
}

func endedWorkerIndexEntry(cp *Worker) EndedWorkerIndexEntry {
	return EndedWorkerIndexEntry{
		Name:       cp.Name,
		Label:      cp.Label,
		Kind:       cp.Kind,
		Machine:    cp.Machine,
		Status:     cp.Status,
		Ended:      true,
		Session:    cp.Session,
		SessionKey: workerSessionKey(cp.Machine, cp.Session),
		CreatedBy:  cp.CreatedBy,
		CreatedAt:  cp.CreatedAt,
		EndedAt:    cp.EndedAt,
		Topic:      cp.Topic,
	}
}

const (
	// Ended workers stay in superView for 12h so sidebar/thread links keep their
	// short task summaries without shipping multi-kilobyte historical prompts or
	// final reports on every SSE tick. Default /api/super + SSE caps ended
	// workers to the 15 most recently active within the 12h window; callers can
	// opt in to all ended workers via GET /api/super?workers=all, and full
	// unslimmed details always remain in store and `/api/super/worker/{name}` /
	// `collie show`.
	superDefaultEndedWorkersCap   = 15
	endedWorkerTaskMaxRunes       = 400
	endedWorkerOldTaskMaxRunes    = 120
	endedWorkerOldTaskAge         = time.Hour
	endedWorkerLastReportMaxRunes = 160
	endedWorkerNoteMaxRunes       = 160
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

func normalizeWorkerViewMeta(cp *Worker) {
	if cp == nil {
		return
	}
	model, effort, run := resolveWorkerEffectiveRun(cp)
	cp.Model = model
	cp.Effort = effort
	cp.Run = run
}

func endedWorkerRefTime(cp *Worker) time.Time {
	if cp == nil {
		return time.Time{}
	}
	ref := cp.ReportAt
	if cp.EndedAt.After(ref) {
		ref = cp.EndedAt
	}
	if cp.IdleSince != nil && cp.IdleSince.After(ref) {
		ref = *cp.IdleSince
	}
	if cp.CreatedAt.After(ref) {
		ref = cp.CreatedAt
	}
	return ref
}

func isEndedWorkerView(cp *Worker) bool {
	return cp != nil && (cp.Ended || cp.Status == "gone" || cp.Status == "stopped")
}

func slimEndedWorkerView(cp *Worker, now time.Time) {
	if !isEndedWorkerView(cp) {
		return
	}
	taskMax := endedWorkerTaskMaxRunes
	if ref := endedWorkerRefTime(cp); !ref.IsZero() && now.Sub(ref) > endedWorkerOldTaskAge {
		taskMax = endedWorkerOldTaskMaxRunes
	}
	if task := clipWorkerSummaryRunes(cp.Task, taskMax); task != cp.Task {
		cp.Task = task
		cp.TaskClipped = true
	}
	if rep := clipWorkerSummaryRunes(cp.LastReport, endedWorkerLastReportMaxRunes); rep != cp.LastReport {
		cp.LastReport = rep
		cp.LastReportClipped = true
	}
	if errTxt := clipWorkerSummaryRunes(cp.LastError, endedWorkerLastReportMaxRunes); errTxt != cp.LastError {
		cp.LastError = errTxt
		cp.LastErrorClipped = true
	}
	if note := clipWorkerSummaryRunes(cp.Note, endedWorkerNoteMaxRunes); note != cp.Note {
		cp.Note = note
		cp.NoteClipped = true
	}
	cp.WorkspaceHistory = nil
}

type superStateOpts struct {
	allWorkers bool
}

func (s *Server) superState(ctx context.Context) superView {
	return s.superStateWithOpts(ctx, superStateOpts{})
}

func (s *Server) superStateWithOpts(ctx context.Context, opts superStateOpts) superView {
	live, _ := s.sup.liveAgents(ctx)
	return s.superStateWithLiveOpts(live, opts)
}

func (s *Server) superStateWithLive(live map[string]liveAgent) superView {
	return s.superStateWithLiveOpts(live, superStateOpts{})
}

func (s *Server) superStateWithLiveOpts(live map[string]liveAgent, opts superStateOpts) superView {
	sp := s.sup
	var pluginsSum *LocalPluginsSummary
	if sp.plugins != nil {
		ps := sp.plugins.Summary()
		pluginsSum = &ps
	}
	var peersSum *PeersSummary
	if sp.peers != nil {
		psum := sp.peers.Summary()
		peersSum = &psum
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
	if ps := sp.pendingEngineSwitch; ps != nil {
		v.Router.PendingSwitch = ps.view()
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
	v.Entries = make([]*Entry, 0, len(es))
	for _, e := range es {
		if e == nil {
			continue
		}
		v.Entries = append(v.Entries, cloneEntry(e))
	}
	var entryIdx superEntryIndex
	v.Pending, entryIdx = sp.pendingWithIndexLocked(now)
	if v.Pending == nil {
		v.Pending = []PendingItem{}
	}
	v.Pinned = sp.pinnedWithIndexLocked(entryIdx.byID)
	if v.Pinned == nil {
		v.Pinned = []PinnedItem{}
	}
	v.PinnedTopics = sp.pinnedTopicsLocked()
	v.LastReadEntryID = sp.st.LastReadEntryID
	v.ChatRevision = sp.st.ChatRevision
	if now.Before(sp.lastChatDeleteUntil) {
		v.DeletedEntries = sp.lastChatDelete
	} else {
		sp.lastChatDelete = nil
	}
	silencedByPane, silencedByName := sp.workerBlockedSilencedSetLocked(now)
	activeWorkers := make([]*Worker, 0, len(sp.st.Workers))
	endedWorkers := make([]*Worker, 0, len(sp.st.Workers))
	for _, w := range sp.st.Workers {
		if w == nil {
			continue
		}
		last := w.EndedAt
		if last.IsZero() {
			last = w.CreatedAt // legacy worker without an end timestamp
		}
		if !opts.allWorkers && w.Ended && now.Sub(last) >= 12*time.Hour {
			continue
		}
		cp := cloneWorker(w)
		normalizeWorkerViewMeta(cp)
		cp.AskSilenced = !cp.Ended && cp.Status == "blocked" && (silencedByPane[cp.PaneID] || silencedByName[cp.Name])
		if isEndedWorkerView(cp) {
			slimEndedWorkerView(cp, now)
			endedWorkers = append(endedWorkers, cp)
		} else {
			activeWorkers = append(activeWorkers, cp)
		}
	}
	v.EndedWorkersTotal = len(endedWorkers)
	if !opts.allWorkers && len(endedWorkers) > superDefaultEndedWorkersCap {
		sort.Slice(endedWorkers, func(i, j int) bool {
			ri, rj := endedWorkerRefTime(endedWorkers[i]), endedWorkerRefTime(endedWorkers[j])
			if !ri.Equal(rj) {
				return ri.After(rj)
			}
			if !endedWorkers[i].CreatedAt.Equal(endedWorkers[j].CreatedAt) {
				return endedWorkers[i].CreatedAt.After(endedWorkers[j].CreatedAt)
			}
			if endedWorkers[i].Name != endedWorkers[j].Name {
				return endedWorkers[i].Name < endedWorkers[j].Name
			}
			return endedWorkers[i].PaneID < endedWorkers[j].PaneID
		})
		v.EndedWorkersOmitted = len(endedWorkers) - superDefaultEndedWorkersCap
		omitted := endedWorkers[superDefaultEndedWorkersCap:]
		v.EndedWorkerIndex = make([]EndedWorkerIndexEntry, 0, len(omitted))
		for _, ow := range omitted {
			v.EndedWorkerIndex = append(v.EndedWorkerIndex, endedWorkerIndexEntry(ow))
		}
		endedWorkers = endedWorkers[:superDefaultEndedWorkersCap]
	}
	v.Workers = make([]*Worker, 0, len(activeWorkers)+len(endedWorkers))
	v.Workers = append(v.Workers, activeWorkers...)
	v.Workers = append(v.Workers, endedWorkers...)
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
	v.WaitingTimers = sp.activeWaitingTimersViewLocked()
	for _, t := range sp.st.Timers {
		if t.Enabled {
			v.TimersCount++
		}
	}
	if sp.integrations != nil {
		sum := sp.integrations.Summary()
		v.IntegrationsSummary = &sum
	}
	if peersSum != nil {
		v.PeersSummary = peersSum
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
	var processingEntries map[string]bool
	v.MsgStates, processingEntries = sp.computeMsgStatesLocked(v.Router, retrying, now)
	v.PendingUpdate = sp.pendingUpdateViewLocked()
	v.UpdateError = sp.lastUpdateErrorViewLocked(now)
	v.DelegateDecision = &DelegateDecisionPrefView{
		Enabled: sp.st.Settings.delegateDecisionEnabled(),
		Label:   sp.st.Settings.delegateDecisionLabel(),
	}
	if start > 0 {
		v.Topics = sp.superTopicsWithIndexLocked(now, start, v.Pending, processingEntries, entryIdx)
	}
	sp.mu.Unlock()
	v.TasksSig = memoryTasksDirSig(sp.memDir())
	v.Router.QuotaKind = s.resolveRouterQuotaKind(activeRouterKind, effEngineOverrides)
	if v.Router.ContextWindow <= 0 {
		if cfgWin := s.resolveConfiguredRouterWindow(activeRouterKind, v.Router.Model, effEngineOverrides, effAskPermissions).effectiveWindow(); cfgWin > 0 {
			v.Router.ContextWindow = cfgWin
		}
	}
	return v
}

func (s *Server) superSnapshot(w http.ResponseWriter, r *http.Request) {
	allWorkers := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("workers")), "all")
	writeJSONETag(w, r, s.superStateWithOpts(r.Context(), superStateOpts{allWorkers: allWorkers}))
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

// ---------------------------------------------------------------- router control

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
		sp.pendingEngineSwitch = nil
		respSettings := sp.settingsSnapshotLocked()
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
	respSettings := sp.settingsSnapshotLocked()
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
	if !decodeOptionalJSON(w, r, &body) {
		return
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
