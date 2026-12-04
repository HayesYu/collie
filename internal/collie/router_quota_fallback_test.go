package collie

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	larkcallback "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

func waitRouterLaunchSettled(t *testing.T, sp *Super) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		sp.mu.Lock()
		launching := sp.routerLaunching
		sp.mu.Unlock()
		if !launching {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("routerLaunching did not settle within 5s")
}

func newQuotaFallbackTestEnv(t *testing.T, routerScreen string) (*Server, *Super, *workerErrMockHerdr, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "herd.db")
	db, err := openDB(dbPath)
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	mock := &workerErrMockHerdr{
		panes: []workerErrMockPane{
			{
				name:   routerName,
				paneID: "w1:p1",
				wsID:   "w1",
				kind:   "agy",
				status: "idle",
				cwd:    filepath.Join(dir, "router"),
				screen: routerScreen,
			},
		},
	}
	h := newHerdr(filepath.Join(dir, "unused.sock"), "test-hub", dir)
	h.local.conn = mock.conn()
	srv := &Server{
		token:        "handover-test-tok",
		home:         dir,
		herdr:        h,
		engineLookup: engineTestLookup("agy", "claude", "codex"),
	}
	sp := &Super{
		s:                      srv,
		db:                     db,
		bin:                    "collie",
		dir:                    dir,
		st:                     defaultState(dir),
		subs:                   map[chan struct{}]bool{},
		lastScreen:             map[string]screenMark{},
		routerDebounceDisabled: true, // quota/retry tests drive immediate synchronous tick() steps
		quotaModelProbe: func(_ context.Context, canonKind string) *ModelInfo {
			switch canonKind {
			case "agy":
				return &ModelInfo{
					Kind:    "agy",
					Default: "gemini-4-neon-medium",
					Models: []ModelOpt{
						{ID: "claude-opus-4-6-thinking", Label: "Claude Opus 4.6 (Thinking)"},
						{ID: "gemini-4-neon-medium", Label: "Gemini 4 Neon (Medium)"},
						{ID: "gemini-3-flash", Label: "Gemini 3 Flash"},
					},
				}
			case "claude":
				return &ModelInfo{
					Kind:    "claude",
					Default: "sonnet",
					Models: []ModelOpt{
						{ID: "sonnet", Label: "Sonnet"},
						{ID: "haiku", Label: "Haiku"},
					},
				}
			case "codex":
				return &ModelInfo{
					Kind:    "codex",
					Default: "gpt-5.4",
					Models: []ModelOpt{
						{ID: "gpt-5.4", Label: "GPT-5.4"},
					},
				}
			default:
				return &ModelInfo{Kind: canonKind}
			}
		},
	}
	srv.sup = sp
	return srv, sp, mock, dbPath
}

func TestDeterministicQuotaExhaustionClassification(t *testing.T) {
	t.Parallel()

	quotaCases := []struct {
		name      string
		msg       string
		wantReset string
		wantClock bool
	}{
		{
			name:      "third-party quota reached with resets in",
			msg:       "Third-party quota reached. Please switch to Gemini models or wait. Resets in 4h 12m.",
			wantReset: "4h 12m",
		},
		{
			name: "rate/usage limit reached",
			msg:  "Error: rate/usage limit reached for this plan",
		},
		{
			name:      "usage limit with clock reset",
			msg:       "You've hit your usage limit. Resets at 15:00 UTC.",
			wantReset: "15:00 UTC",
			wantClock: true,
		},
		{
			name: "credit balance too low",
			msg:  "API Error: 400 Your credit balance is too low to access the API.",
		},
		{
			name: "insufficient_quota",
			msg:  "Error: insufficient_quota — You exceeded your current quota",
		},
		{
			name: "out of credits",
			msg:  "out of credits; please add billing",
		},
		{
			name:      "chinese quota full with reset",
			msg:       "当前模型额度已满，预计 2小时30分钟 后重置",
			wantReset: "2小时30分钟",
		},
	}
	for _, tc := range quotaCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			exhausted, reset := classifyRouterQuotaError(tc.msg)
			if !exhausted {
				t.Fatalf("classifyRouterQuotaError(%q) exhausted=false, want true", tc.msg)
			}
			if reset.Text != tc.wantReset || reset.IsClock != tc.wantClock {
				t.Fatalf("reset = %+v, want {Text:%q IsClock:%v}", reset, tc.wantReset, tc.wantClock)
			}
			if code := classifyRouterErrorCode(tc.msg); code != "quota" {
				t.Fatalf("classifyRouterErrorCode(%q) = %q, want quota", tc.msg, code)
			}
		})
	}

	transientCases := []string{
		"API Error: 503 Service Unavailable",
		"API Error: 502 Bad Gateway",
		"⎿  API Error: 529 overloaded",
		"connection reset by peer",
		"HTTP 429 Too Many Requests, retry-after: 30",
		"Rate limit reached for requests per min (RPM): try again in 20s",
		"upstream stream error: unexpected EOF",
	}
	for _, msg := range transientCases {
		if exhausted, _ := classifyRouterQuotaError(msg); exhausted {
			t.Fatalf("transient error %q must NOT classify as deterministic quota exhaustion", msg)
		}
	}

	// Verify routerScreenError captures multi-line third-party quota banners verbatim.
	screen := strings.Join([]string{
		"reply with collie reply if needed.",
		"Third-party quota reached. Please switch to Gemini models.",
		"Resets in 3h 20m.",
		"",
		"❯ ",
	}, "\n")
	got := routerScreenError(screen)
	if !strings.Contains(got, "Third-party quota reached") || !strings.Contains(got, "Resets in 3h 20m") {
		t.Fatalf("routerScreenError missed multi-line quota banner: %q", got)
	}
}

func TestRouterQuotaExhaustedSkipsRetriesWhileTransient503Retries(t *testing.T) {
	// Not parallel because it temporarily shrinks routerRetryWait.
	oldWait := routerRetryWait
	routerRetryWait = []time.Duration{5 * time.Second, 10 * time.Second, 15 * time.Second}
	defer func() { routerRetryWait = oldWait }()

	t.Run("transient 503 enters normal retry loop", func(t *testing.T) {
		screen503 := "reply with collie reply if needed.\nAPI Error: 503 Service Unavailable\n❯ \n"
		_, sp, _, _ := newQuotaFallbackTestEnv(t, screen503)
		t.Cleanup(sp.cancelRouterRetry)
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "claude-opus-4-6-thinking"
		sp.routerAskedAt = time.Now().Add(-10 * time.Second)
		sp.mu.Unlock()

		sp.routerSettled(context.Background(), "w1:p1")

		sp.mu.Lock()
		retries := sp.routerRetries
		retrying := sp.routerRetrying
		entries := append([]*Entry(nil), sp.st.Entries...)
		rErr := sp.routerErr
		sp.mu.Unlock()

		if retries != 1 {
			t.Fatalf("transient 503 routerRetries = %d, want 1", retries)
		}
		if !retrying {
			t.Fatal("transient 503 should schedule a silent automatic retry")
		}
		if rErr != nil {
			t.Fatalf("transient 503 should not fail hard on first attempt, got %+v", rErr)
		}
		if len(entries) != 0 {
			t.Fatalf("transient 503 first retry must stay silent without persisting raw error events, got %+v", entries)
		}
	})

	t.Run("deterministic quota skips all 3 retries and emits one-click switch card", func(t *testing.T) {
		screenQuota := "reply with collie reply if needed.\nThird-party quota reached. Please switch to Gemini models.\nResets in 4h 12m.\n❯ \n"
		_, sp, _, _ := newQuotaFallbackTestEnv(t, screenQuota)
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "claude-opus-4-6-thinking"
		sp.st.Settings.RouterFallbackKind = ""
		sp.st.Settings.RouterFallbackModel = ""
		trig := sp.ingestLocked("chat", mainThread, "you", "帮我看一下发布清单", "", "", "e0")
		trig.Status = "delivered"
		trig.Targets = nil
		sp.routerTurnTriggers = []string{trig.ID}
		sp.routerAskedAt = time.Now().Add(-10 * time.Second)
		sp.mu.Unlock()

		sp.routerSettled(context.Background(), "w1:p1")

		sp.mu.Lock()
		retries := sp.routerRetries
		rErr := sp.routerErr
		blocked := append([]string(nil), sp.routerBlockedTriggersLocked()...)
		var switchCard *Entry
		for _, e := range sp.st.Entries {
			if strings.Contains(e.Text, "自动重试") {
				sp.mu.Unlock()
				t.Fatalf("deterministic quota must skip retries, found retry event: %q", e.Text)
			}
			if e.Role == "collie" && e.Tone == "quota-switch" {
				switchCard = e
			}
		}
		sp.mu.Unlock()

		if retries != 0 {
			t.Fatalf("quota exhausted routerRetries = %d, want 0", retries)
		}
		if rErr == nil || rErr.Code != "quota" || rErr.Retries != 0 {
			t.Fatalf("routerErr = %+v, want code=quota retries=0", rErr)
		}
		if len(blocked) != 1 || blocked[0] != trig.ID {
			t.Fatalf("blocked triggers = %v, want [%s]", blocked, trig.ID)
		}
		if switchCard == nil {
			t.Fatal("expected quota-switch recovery card in chat:main")
		}
		if !strings.Contains(switchCard.Text, "4h 12m") {
			t.Fatalf("switch card should include reset hint: %q", switchCard.Text)
		}
		if len(switchCard.SwitchOptions) < 2 || len(switchCard.SwitchOptions) > 3 {
			t.Fatalf("expected 2-3 one-click switch options, got %+v", switchCard.SwitchOptions)
		}
		if switchCard.SwitchOptions[0].Kind != "antigravity" || !strings.Contains(switchCard.SwitchOptions[0].Model, "gemini") {
			t.Fatalf("first option should prioritize same-engine Gemini model, got %+v", switchCard.SwitchOptions[0])
		}
		if len(switchCard.Options) != len(switchCard.SwitchOptions) {
			t.Fatalf("Options len %d != SwitchOptions len %d", len(switchCard.Options), len(switchCard.SwitchOptions))
		}
	})
}

func TestRouterQuotaAutoFallbackResumeAndAntiLoop(t *testing.T) {
	screenQuota := "reply with collie reply if needed.\nThird-party quota reached. Please switch to Gemini models.\nResets in 2h 15m.\n❯ \n"
	srv, sp, mock, dbPath := newQuotaFallbackTestEnv(t, screenQuota)

	sp.mu.Lock()
	sp.st.Settings.RouterKind = "antigravity"
	sp.st.Settings.RouterModel = "claude-opus-4-6-thinking"
	sp.st.Settings.RouterFallbackKind = "antigravity"
	sp.st.Settings.RouterFallbackModel = "gemini-4-neon-medium"
	sp.st.Settings.NotifyLark = true // verify channel notification is queued too
	trig := sp.ingestLocked("chat", mainThread, "you", "整理今天的线上回归结果", "", "", "e1")
	trig.Status = "delivered"
	trig.Targets = nil
	sp.routerTurnTriggers = []string{trig.ID}
	sp.routerAskedAt = time.Now().Add(-10 * time.Second)
	sp.mu.Unlock()

	// 1) Primary hits deterministic quota -> auto-switch to fallback immediately.
	sp.routerSettled(context.Background(), "w1:p1")
	waitRouterLaunchSettled(t, sp)

	sp.mu.Lock()
	primaryKind := sp.st.Settings.RouterKind
	primaryModel := sp.st.Settings.RouterModel
	eff := sp.effectiveRouterSettingsLocked()
	fb := sp.routerFallbackLocked().clone()
	trigStatus := trig.Status
	trigTargets := append([]string(nil), trig.Targets...)
	notifyLen := len(sp.notifyBuf)
	var noticeEntry *Entry
	for _, e := range sp.st.Entries {
		if e.Role == "event" && e.Tone == "info" && strings.Contains(e.Text, "已自动切至备用") {
			noticeEntry = e
		}
	}
	sp.mu.Unlock()

	if primaryKind != "antigravity" || primaryModel != "claude-opus-4-6-thinking" {
		t.Fatalf("primary preference must NOT be overwritten: got %s/%s", primaryKind, primaryModel)
	}
	if eff.RouterKind != "antigravity" || eff.RouterModel != "gemini-4-neon-medium" {
		t.Fatalf("effective router settings = %s/%s, want antigravity/gemini-4-neon-medium", eff.RouterKind, eff.RouterModel)
	}
	if fb == nil || !fb.Active || !fb.AutoSwitchUsed {
		t.Fatalf("fallback state = %+v, want active & auto_switch_used", fb)
	}
	if trigStatus != "queued" || len(trigTargets) == 0 || trigTargets[0] != routerName {
		t.Fatalf("blocked trigger must be re-queued for router: status=%q targets=%v", trigStatus, trigTargets)
	}
	if noticeEntry == nil {
		t.Fatal("expected visible light notification event in chat:main")
	}
	if noticeEntry.Ref == routerName {
		t.Fatalf("light notification ref must not be routerName (would be hidden as wakeup chatter)")
	}
	if !strings.Contains(noticeEntry.Text, "2h 15m") || !strings.Contains(noticeEntry.Text, "gemini-4-neon-medium") {
		t.Fatalf("light notification copy unexpected: %q", noticeEntry.Text)
	}
	if notifyLen == 0 {
		t.Fatal("expected light notification to also queue into notifyBuf for external channels")
	}

	// Verify GET /api/super surfaces fallback_active + preserved primary without false pending flag.
	snap := srv.superState(context.Background())
	if !snap.Router.FallbackActive || snap.Router.PrimaryKind != "antigravity" || snap.Router.PrimaryModel != "claude-opus-4-6-thinking" {
		t.Fatalf("superState router fallback view wrong: %+v", snap.Router)
	}
	if snap.Router.Model != "gemini-4-neon-medium" || snap.Router.Pending {
		t.Fatalf("superState router should show running fallback model without pending: %+v", snap.Router)
	}

	// 2) Anti-loop across Hub restart: a fresh Super opened on the same SQLite DB
	// must stay on the active fallback instead of bouncing back into the exhausted primary.
	sp.flush()
	db2, err := openDB(dbPath)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer db2.Close()
	sp2 := &Super{db: db2, st: defaultState(sp.dir), subs: map[chan struct{}]bool{}}
	sp2.st.Settings = sp.st.Settings
	sp2.mu.Lock()
	effAfterRestart := sp2.effectiveRouterSettingsLocked()
	fbAfterRestart := sp2.routerFallbackLocked().clone()
	sp2.mu.Unlock()
	if effAfterRestart.RouterKind != "antigravity" || effAfterRestart.RouterModel != "gemini-4-neon-medium" {
		t.Fatalf("after restart effective router bounced back to %s/%s, want fallback", effAfterRestart.RouterKind, effAfterRestart.RouterModel)
	}
	if fbAfterRestart == nil || !fbAfterRestart.Active || !fbAfterRestart.AutoSwitchUsed {
		t.Fatalf("fallback state not persisted across restart: %+v", fbAfterRestart)
	}

	// 3) Double-exhaustion stop-loss: fallback model ALSO hits quota -> MUST NOT
	// auto-switch again or loop back to primary; emits one-click switch options
	// excluding BOTH exhausted models.
	mock.setPane(routerName, "idle", "reply with collie reply if needed.\nError: usage limit reached\n❯ \n")
	sp.mu.Lock()
	trig.Status = "delivered"
	trig.Targets = nil
	sp.routerTurnTriggers = []string{trig.ID}
	sp.routerAskedAt = time.Now().Add(-10 * time.Second)
	sp.mu.Unlock()

	sp.routerSettled(context.Background(), "w1:p1")

	sp.mu.Lock()
	var fallbackExhaustedCard *Entry
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if e := sp.st.Entries[i]; e.Role == "collie" && e.Tone == "quota-switch" {
			fallbackExhaustedCard = e
			break
		}
	}
	sp.mu.Unlock()
	if fallbackExhaustedCard == nil {
		t.Fatal("expected quota-switch stop-loss card when fallback also exhausted")
	}
	if !strings.Contains(fallbackExhaustedCard.Text, "备用模型") || !strings.Contains(fallbackExhaustedCard.Text, "停止自动切换") {
		t.Fatalf("stop-loss card text unexpected: %q", fallbackExhaustedCard.Text)
	}
	for _, opt := range fallbackExhaustedCard.SwitchOptions {
		if opt.Kind == "antigravity" && (opt.Model == "claude-opus-4-6-thinking" || opt.Model == "gemini-4-neon-medium") {
			t.Fatalf("stop-loss options must exclude BOTH exhausted models, got %+v", fallbackExhaustedCard.SwitchOptions)
		}
	}

	// 4) Explicit restore to primary clears fallback override and anti-loop state.
	rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/recover", `{"restore_primary":true}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("restore_primary status = %d body=%s", rec.Code, rec.Body.String())
	}
	sp.mu.Lock()
	fbCleared := sp.routerFallbackLocked()
	sp.mu.Unlock()
	if fbCleared != nil {
		t.Fatalf("restore_primary must clear routerFallback, got %+v", fbCleared)
	}
	waitRouterLaunchSettled(t, sp)
	waitRouterFilesSettled(t, sp.dir)
}

func TestRouterQuotaAutoFallbackGuardsSameAndUninstalled(t *testing.T) {
	t.Run("same fallback as primary skips auto-switch", func(t *testing.T) {
		screen := "reply with collie reply if needed.\nError: credit balance is too low\n❯ \n"
		_, sp, _, _ := newQuotaFallbackTestEnv(t, screen)
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "gemini-4-neon-medium"
		sp.st.Settings.RouterFallbackKind = "agy" // alias of antigravity!
		sp.st.Settings.RouterFallbackModel = "gemini-4-neon-medium"
		sp.routerAskedAt = time.Now().Add(-10 * time.Second)
		sp.mu.Unlock()

		sp.routerSettled(context.Background(), "w1:p1")

		sp.mu.Lock()
		fb := sp.routerFallbackLocked()
		hasCard := false
		for _, e := range sp.st.Entries {
			if e.Role == "collie" && e.Tone == "quota-switch" {
				hasCard = true
			}
		}
		sp.mu.Unlock()
		if fb != nil && fb.Active {
			t.Fatalf("identical fallback must not activate auto-switch: %+v", fb)
		}
		if !hasCard {
			t.Fatal("identical fallback must fall through to one-click switch card")
		}
	})

	t.Run("uninstalled fallback engine skips auto-switch", func(t *testing.T) {
		screen := "reply with collie reply if needed.\nError: out of credits\n❯ \n"
		srv, sp, _, _ := newQuotaFallbackTestEnv(t, screen)
		srv.engineLookup = engineTestLookup("agy", "claude") // codex NOT installed
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "claude-opus-4-6-thinking"
		sp.st.Settings.RouterFallbackKind = "codex"
		sp.st.Settings.RouterFallbackModel = ""
		sp.routerAskedAt = time.Now().Add(-10 * time.Second)
		sp.mu.Unlock()

		sp.routerSettled(context.Background(), "w1:p1")

		sp.mu.Lock()
		fb := sp.routerFallbackLocked()
		var card *Entry
		for _, e := range sp.st.Entries {
			if e.Role == "collie" && e.Tone == "quota-switch" {
				card = e
			}
		}
		sp.mu.Unlock()
		if fb != nil && fb.Active {
			t.Fatalf("uninstalled fallback engine must not activate auto-switch: %+v", fb)
		}
		if card == nil {
			t.Fatal("expected one-click switch card")
		}
		for _, opt := range card.SwitchOptions {
			if opt.Kind == "codex" {
				t.Fatalf("uninstalled engine codex must not appear in one-click options: %+v", card.SwitchOptions)
			}
		}
	})
}

func TestQuotaOneClickSwitchWebFeishuAndLegacyPick(t *testing.T) {
	t.Run("quota-aware ranking and Web POST /api/super/router/recover", func(t *testing.T) {
		screen := "reply with collie reply if needed.\nThird-party quota reached.\n❯ \n"
		srv, sp, _, _ := newQuotaFallbackTestEnv(t, screen)
		// Seed cached QuotaSnapshot: Claude/GPT pool at 0%, Gemini pool at 100%, Codex at 80%.
		qm := newQuotaManager(sp.dir, sp.dir)
		qm.mu.Lock()
		qm.loaded = true
		qm.fetchedAt = time.Now()
		qm.snapshot = QuotaSnapshot{
			Agents: []AgentQuota{
				{
					Kind:   "agy",
					Status: "ok",
					Pools: []QuotaPool{
						{Group: "Claude", Models: []string{"claude-opus-4-6-thinking"}, Windows: []QuotaWindow{{ID: "5h", RemainingPct: 0}}},
						{Group: "Gemini", Models: []string{"gemini-4-neon-medium", "gemini-3-flash"}, Windows: []QuotaWindow{{ID: "5h", RemainingPct: 100}}},
					},
				},
				{
					Kind:   "codex",
					Status: "ok",
					Pools:  []QuotaPool{{Group: "Codex", Windows: []QuotaWindow{{ID: "5h", RemainingPct: 80}}}},
				},
			},
		}
		qm.mu.Unlock()
		srv.quota = qm

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "claude-opus-4-6-thinking"
		trig := sp.ingestLocked("chat", mainThread, "you", "继续把单测补完", "", "", "e1")
		trig.Status = "delivered"
		trig.Targets = nil
		sp.routerTurnTriggers = []string{trig.ID}
		sp.routerAskedAt = time.Now().Add(-10 * time.Second)
		sp.mu.Unlock()

		sp.routerSettled(context.Background(), "w1:p1")

		sp.mu.Lock()
		var card *Entry
		for _, e := range sp.st.Entries {
			if e.Role == "collie" && e.Tone == "quota-switch" {
				card = e
			}
		}
		sp.mu.Unlock()
		if card == nil || len(card.SwitchOptions) < 2 {
			t.Fatalf("expected >=2 switch options, got %+v", card)
		}
		if card.SwitchOptions[0].Kind != "antigravity" || card.SwitchOptions[0].Model != "gemini-4-neon-medium" {
			t.Fatalf("top option should pick remaining-quota Gemini default, got %+v", card.SwitchOptions[0])
		}

		// Click option 0 via Web API POST /api/super/router/recover.
		rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/recover",
			`{"entry_id":"`+card.ID+`","option_index":0}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("recover status = %d body=%s", rec.Code, rec.Body.String())
		}
		body := decodeEngineBody(t, rec)
		if body["kind"] != "antigravity" || body["model"] != "gemini-4-neon-medium" {
			t.Fatalf("recover response = %#v", body)
		}
		waitRouterLaunchSettled(t, sp)

		sp.mu.Lock()
		gotSt := sp.st.Settings
		gotPick := card.Pick
		gotTrigStatus := trig.Status
		gotErr := sp.routerErr
		sp.mu.Unlock()

		if gotSt.RouterKind != "antigravity" || gotSt.RouterModel != "gemini-4-neon-medium" {
			t.Fatalf("settings not switched: %+v", gotSt)
		}
		if gotPick == nil || gotPick.State != "picked" {
			t.Fatalf("card not resolved on recover: %+v", gotPick)
		}
		if gotTrigStatus != "queued" {
			t.Fatalf("blocked trigger not re-queued on recover: status=%q", gotTrigStatus)
		}
		if gotErr != nil {
			t.Fatalf("routerErr not cleared on recover: %+v", gotErr)
		}
	})

	t.Run("Feishu card callback pick_opt executes one-click switch and resumes", func(t *testing.T) {
		screen := "reply with collie reply if needed.\nError: rate/usage limit reached\n❯ \n"
		_, sp, _, _ := newQuotaFallbackTestEnv(t, screen)
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "claude-opus-4-6-thinking"
		trig := sp.ingestLocked("chat", mainThread, "you", "飞书发来的任务", "", "", "e1")
		trig.Status = "delivered"
		trig.Targets = nil
		sp.routerTurnTriggers = []string{trig.ID}
		sp.routerAskedAt = time.Now().Add(-10 * time.Second)
		sp.mu.Unlock()

		sp.routerSettled(context.Background(), "w1:p1")

		sp.mu.Lock()
		var card *Entry
		for _, e := range sp.st.Entries {
			if e.Role == "collie" && e.Tone == "quota-switch" {
				card = e
			}
		}
		sp.mu.Unlock()
		if card == nil || len(card.SwitchOptions) < 2 {
			t.Fatalf("missing switch card: %+v", card)
		}
		// Pick option 1 (another installed engine, e.g. Claude or Codex) via Feishu card callback!
		wantOpt := card.SwitchOptions[1]
		fa := newFeishuAdapter(sp, nil)
		fa.mu.Lock()
		fa.activeCfg = FeishuConfig{AppID: "cli_test", AllowOpenIDs: []string{"ou_owner"}}
		fa.mu.Unlock()

		resp, err := fa.handleCardAction(context.Background(), &larkcallback.CardActionTriggerEvent{
			EventV2Base: &larkevent.EventV2Base{Header: &larkevent.EventHeader{EventID: "evt_quota_switch_1"}},
			Event: &larkcallback.CardActionTriggerRequest{
				Operator: &larkcallback.Operator{OpenID: "ou_owner"},
				Context:  &larkcallback.Context{OpenChatID: "oc_chat_1", OpenMessageID: "om_msg_1"},
				Action:   &larkcallback.CallBackAction{Value: map[string]any{"action": "pick_opt", "entry_id": card.ID, "opt_idx": "1"}},
			},
		}, nil)
		if err != nil {
			t.Fatalf("handleCardAction: %v", err)
		}
		if resp == nil || resp.Toast == nil || resp.Toast.Type != "success" || resp.Card == nil {
			t.Fatalf("unexpected Feishu card response: %+v", resp)
		}
		waitRouterLaunchSettled(t, sp)

		sp.mu.Lock()
		gotKind := sp.st.Settings.RouterKind
		gotModel := sp.st.Settings.RouterModel
		gotTrigStatus := trig.Status
		gotPick := card.Pick
		sp.mu.Unlock()

		if gotKind != wantOpt.Kind || gotModel != wantOpt.Model {
			t.Fatalf("Feishu pick switched to %s/%s, want %s/%s", gotKind, gotModel, wantOpt.Kind, wantOpt.Model)
		}
		if gotTrigStatus != "queued" {
			t.Fatalf("blocked trigger status = %q, want queued", gotTrigStatus)
		}
		if gotPick == nil || gotPick.State != "picked" {
			t.Fatalf("card pick = %+v, want picked", gotPick)
		}
	})

	t.Run("legacy POST /api/super/say pick intercepts SwitchOptions cleanly", func(t *testing.T) {
		screen := "reply with collie reply if needed.\nError: insufficient_quota\n❯ \n"
		srv, sp, _, _ := newQuotaFallbackTestEnv(t, screen)
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "claude-opus-4-6-thinking"
		trig := sp.ingestLocked("chat", mainThread, "you", "旧客户端发来的消息", "", "", "e1")
		trig.Status = "delivered"
		trig.Targets = nil
		sp.routerTurnTriggers = []string{trig.ID}
		sp.routerAskedAt = time.Now().Add(-10 * time.Second)
		sp.mu.Unlock()

		sp.routerSettled(context.Background(), "w1:p1")

		sp.mu.Lock()
		var card *Entry
		for _, e := range sp.st.Entries {
			if e.Role == "collie" && e.Tone == "quota-switch" {
				card = e
			}
		}
		sp.mu.Unlock()
		if card == nil || len(card.SwitchOptions) == 0 {
			t.Fatal("missing switch card")
		}
		payload, _ := json.Marshal(map[string]any{
			"text": card.SwitchOptions[0].Label,
			"re":   card.ID,
			"pick": true,
		})
		rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/say", string(payload))
		if rec.Code != http.StatusOK {
			t.Fatalf("say pick status = %d body=%s", rec.Code, rec.Body.String())
		}
		body := decodeEngineBody(t, rec)
		if body["switched"] != true {
			t.Fatalf("expected switched=true from say pick, got %#v", body)
		}
		waitRouterLaunchSettled(t, sp)
		sp.mu.Lock()
		if trig.Status != "queued" {
			sp.mu.Unlock()
			t.Fatalf("blocked trigger not re-queued on say pick: %q", trig.Status)
		}
		sp.mu.Unlock()
	})
}

func TestSettingsRouterFallbackPersistenceAndValidation(t *testing.T) {
	t.Parallel()

	srv, sp := newHandoverTestSuper(t)
	srv.engineLookup = engineTestLookup("agy", "claude", "codex")

	// 1) Save valid fallback (with alias normalization "agy" -> "antigravity").
	rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/settings",
		`{"settings":{"router_kind":"claude","router_model":"opus","router_fallback_kind":"agy","router_fallback_model":"gemini-4-neon-medium","worker_kind":"claude","worker_cwd":"~"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("save settings status = %d body=%s", rec.Code, rec.Body.String())
	}
	var saved struct {
		Settings Settings `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Settings.RouterFallbackKind != "antigravity" || saved.Settings.RouterFallbackModel != "gemini-4-neon-medium" {
		t.Fatalf("saved fallback = %q/%q, want antigravity/gemini-4-neon-medium", saved.Settings.RouterFallbackKind, saved.Settings.RouterFallbackModel)
	}

	// 2) Active fallback stays active when editing an unrelated field (e.g. reply_chars).
	sp.mu.Lock()
	sp.setRouterFallbackLocked(&routerFallbackState{Active: true, AutoSwitchUsed: true, ToKind: "antigravity", ToModel: "gemini-4-neon-medium"})
	sp.mu.Unlock()
	rec = engineSwitchRequest(t, srv, http.MethodPost, "/api/super/settings",
		`{"settings":{"router_kind":"claude","router_model":"opus","router_fallback_kind":"antigravity","router_fallback_model":"gemini-4-neon-medium","worker_kind":"claude","worker_cwd":"~","reply_chars":260}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("unrelated save status = %d", rec.Code)
	}
	sp.mu.Lock()
	if fb := sp.routerFallbackLocked(); fb == nil || !fb.Active {
		sp.mu.Unlock()
		t.Fatalf("unrelated settings edit must not clear active fallback: %+v", fb)
	}
	sp.mu.Unlock()

	// 3) Invalid fallback kind or empty kind clears both kind and model cleanly.
	rec = engineSwitchRequest(t, srv, http.MethodPost, "/api/super/settings",
		`{"settings":{"router_kind":"claude","router_model":"sonnet","router_fallback_kind":"invalid-engine","router_fallback_model":"foo","worker_kind":"claude","worker_cwd":"~"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("invalid fallback save status = %d", rec.Code)
	}
	saved.Settings = Settings{}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Settings.RouterFallbackKind != "" || saved.Settings.RouterFallbackModel != "" {
		t.Fatalf("invalid fallback should clear both fields, got %q/%q", saved.Settings.RouterFallbackKind, saved.Settings.RouterFallbackModel)
	}
	// Changing primary router_model from opus -> sonnet clears active fallback.
	sp.mu.Lock()
	if fb := sp.routerFallbackLocked(); fb != nil {
		sp.mu.Unlock()
		t.Fatalf("primary model change should clear active fallback, got %+v", fb)
	}
	sp.mu.Unlock()

	waitRouterFilesSettled(t, sp.dir)
}

func TestRouterQuotaFallbackFrontendI18nDemoAndCleanRoom(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")
	read := func(rel string) string {
		b, err := readWebBundleFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}

	appJS := read("web/app.js")
	appCSS := read("web/app.css")
	i18nJS := read("web/i18n.js")
	demoJS := read("docs/demo/app.js")
	demoCSS := read("docs/demo/app.css")
	demoI18n := read("docs/demo/i18n.js")
	demoMock := read("docs/demo/demo.js")

	// 1) Sync checks between web/ and docs/demo/.
	if i18nJS != demoI18n {
		t.Fatal("docs/demo/i18n.js out of sync with web/i18n.js (run sh scripts/demo.sh)")
	}
	for _, marker := range []string{
		"function routerFallbackFieldHTML(",
		"function fillRouterFallback(",
		"/api/super/router/recover",
		"data-switch-opt-idx",
		"data-restore-primary",
	} {
		if !strings.Contains(appJS, marker) {
			t.Errorf("web/app.js missing marker %q", marker)
		}
		if !strings.Contains(demoJS, marker) {
			t.Errorf("docs/demo/app.js missing synced marker %q", marker)
		}
	}
	for _, cssMarker := range []string{".set-fallback-row", ".chp-fallback-bar", ".chp-restore-btn"} {
		if !strings.Contains(appCSS, cssMarker) || !strings.Contains(demoCSS, cssMarker) {
			t.Errorf("CSS marker %q missing in web/app.css or docs/demo/app.css", cssMarker)
		}
	}
	if !strings.Contains(demoMock, "/api/super/router/recover") {
		t.Error("docs/demo/demo.js missing /api/super/router/recover mock")
	}

	// 2) Bilingual key parity (each key once in D.zh and once in D.en).
	keys := []string{
		"set.routerFallbackLabel",
		"set.routerFallbackTitle",
		"set.routerFallbackOff",
		"set.routerFallbackOffSub",
		"set.routerFallbackHelp",
		"set.routerFallbackSameGroup",
		"set.routerFallbackOtherGroup",
		"set.routerFallbackDefaultModel",
		"set.routerFallbackEngineSub",
		"collie.quotaSwitchOk",
		"collie.quotaSwitchFailed",
		"collie.head.fallbackActive",
		"collie.head.fallbackRestore",
		"collie.head.fallbackRestoring",
		"collie.head.fallbackRestored",
	}
	for _, k := range keys {
		if n := strings.Count(i18nJS, `"`+k+`":`); n != 2 {
			t.Errorf("web/i18n.js key %q must appear twice (zh + en), got %d", k, n)
		}
	}

	// 3) Run Node.js VM tests for i18n localization + JS syntax + fallback helper logic.
	if nodeBin, err := exec.LookPath("node"); err == nil {
		script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");
const path = require("path");

const root = process.argv[1];
const i18nSrc = fs.readFileSync(path.join(root, "web/i18n.js"), "utf8");
const ctx = { window: {}, globalThis: {}, navigator: { language: "en-US" } };
ctx.window = ctx;
ctx.globalThis = ctx;
vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const I = ctx.CollieI18n;
assert.ok(I && typeof I.localizeEventText === "function");

// Auto-fallback light notice EN localization (with and without reset time).
const autoZh = "原模型（Antigravity · claude-opus-4-6）额度已满（预计 4h 12m 后重置），已自动切至备用 Antigravity · gemini-4-neon-medium 并继续处理刚才的消息（原主模型偏好未改，随时可在顶栏切回）";
const autoEn = I.localizeEventText(autoZh, "en");
assert.ok(autoEn.includes("auto-switched to fallback Antigravity · gemini-4-neon-medium") && autoEn.includes("resets in 4h 12m"), autoEn);

// Unconfigured & fallback-exhausted card copy EN localization.
const cardZh = "当前模型（Antigravity · claude-opus-4-6）额度已满（预计 2h 后重置），已跳过重试以免空等。点下方按钮直接切换并继续处理刚才的消息：";
const cardEn = I.localizeEventText(cardZh, "en");
assert.ok(cardEn.includes("skipped retries") && cardEn.includes("resets in 2h"), cardEn);

const stopZh = "备用模型（Antigravity · gemini-4-neon-medium）额度也已满，已停止自动切换。点下方按钮换一个模型并继续处理刚才的消息：";
const stopEn = I.localizeEventText(stopZh, "en");
assert.ok(stopEn.includes("Fallback model") && stopEn.includes("auto-switch paused"), stopEn);

assert.strictEqual(I.localizeEventText("切到 Codex", "en"), "Switch to Codex");
assert.strictEqual(I.localizeEventText("切到 Claude 默认模型", "en"), "Switch to Claude default model");

// Extract and verify fallback encoder/decoder + settings HTML contract from web/app.js.
const appSrc = require(path.resolve(root, "scripts/web-bundle.cjs")).readWebAppJS(root);
const mStart = appSrc.indexOf('const ROUTER_FALLBACK_SEP = "|";');
const mEnd = appSrc.indexOf("  function engineOverridesSectionHTML(", mStart);
assert.ok(mStart > 0 && mEnd > mStart, "could not locate fallback helpers block in web/app.js");
const helperEnd = appSrc.indexOf("  async function fillRouterFallback(", mStart);
const fieldStart = appSrc.indexOf("  function routerFallbackFieldHTML(", mStart);
const fieldEnd = appSrc.indexOf("\n  }", fieldStart) + 4;
const snippet = appSrc.slice(mStart, helperEnd) + "\n" + appSrc.slice(fieldStart, fieldEnd) + "\n;({ normRouterFallbackKind, encodeRouterFallback, parseRouterFallback, formatRouterFallbackLabel, routerFallbackFieldHTML })";
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
const tx = (k, def, vars) => I.t(k, vars) || def;
const fbCtx = {
  esc, tx, chpEngines: [], standalonePluginsFor: () => [], pluginLabelOf: (k) => k, pluginGlyphKey: () => "plugin",
};
const fb = vm.runInNewContext(snippet, fbCtx, { filename: "fallback-helpers.js" });

assert.strictEqual(fb.encodeRouterFallback("", ""), "");
assert.strictEqual(fb.encodeRouterFallback("agy", "gemini-4-neon-medium"), "antigravity|gemini-4-neon-medium");
assert.deepStrictEqual({ ...fb.parseRouterFallback("") }, { kind: "", model: "" });
assert.deepStrictEqual({ ...fb.parseRouterFallback("antigravity|gemini-4-neon-medium") }, { kind: "antigravity", model: "gemini-4-neon-medium" });
assert.deepStrictEqual({ ...fb.parseRouterFallback("codex|") }, { kind: "codex", model: "" });

// Verify default (off) settings row renders accessible label/for/id/aria-describedby and default off label.
I.setLang("zh", { persist: false, notify: false });
const htmlOffZh = fb.routerFallbackFieldHTML({ router_fallback_kind: "", router_fallback_model: "" });
assert.ok(htmlOffZh.includes('for="set-router-fallback"') && htmlOffZh.includes('id="set-router-fallback"'), "explicit label-select for/id association");
assert.ok(htmlOffZh.includes('aria-describedby="set-router-fallback-help"') && htmlOffZh.includes('id="set-router-fallback-help"'), "aria-describedby helper text");
assert.ok(htmlOffZh.includes("不自动切换（问我再切）"), "default ZH off option");
assert.ok(htmlOffZh.includes("备用模型"), "ZH label");

I.setLang("en", { persist: false, notify: false });
const htmlOffEn = fb.routerFallbackFieldHTML({ router_fallback_kind: "", router_fallback_model: "" });
assert.ok(htmlOffEn.includes("Fallback model") && htmlOffEn.includes("Don&#39;t auto-switch (ask first)"), "EN fallback row: " + htmlOffEn);
const htmlSetEn = fb.routerFallbackFieldHTML({ router_fallback_kind: "agy", router_fallback_model: "gemini-4-neon-medium" });
assert.ok(htmlSetEn.includes('value="antigravity|gemini-4-neon-medium"') && htmlSetEn.includes("Antigravity · gemini-4-neon-medium"), htmlSetEn);
`
		cmd := exec.Command(nodeBin, "-e", script, root)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("node i18n test failed: %v\n%s", err, string(out))
		}
	}

	// 4) Zero internal/intranet terms check across touched source files.
	// Assemble forbidden markers from fragments so this test file stays clean too.
	forbidden := []string{
		strings.Join([]string{"byted", "ance"}, ""),
		strings.Join([]string{"byte", "cloud"}, ""),
		strings.Join([]string{"byted", "cli"}, ""),
		strings.Join([]string{"byte", "faas"}, ""),
		strings.Join([]string{"tou", "tiao"}, ""),
		strings.Join([]string{"dora", "do"}, ""),
		strings.Join([]string{"data", "seek"}, ""),
		strings.Join([]string{"data", "pilot"}, ""),
		strings.Join([]string{"llm", "box"}, ""),
	}
	filesToAudit := []string{
		"internal/collie/router_fallback.go",
		"internal/collie/worker_error.go",
		"internal/collie/store.go",
		"internal/collie/onboarding.go",
		"internal/collie/engine_switch.go",
		"web/i18n.js",
	}
	for _, rel := range filesToAudit {
		low := strings.ToLower(read(rel))
		for _, bad := range forbidden {
			if strings.Contains(low, bad) {
				t.Errorf("public repo file %s contains forbidden internal term %q", rel, bad)
			}
		}
	}
}
