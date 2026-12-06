package collie

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestSmartPendingRule1QuotedReplySettlesOptAndCheck(t *testing.T) {
	t.Parallel()
	sp, db, call := newPendingTestEnv(t)

	// 1) Quoted reply via `re` settles a pending --opt card immediately.
	opt1, _ := sp.Reply(mainThread, "要不要现在合入 PR？", "", []string{"立即合入", "稍后再说"})
	ch, unsub := sp.subscribe()
	defer unsub()

	rec := call("POST", "/api/super/say", map[string]any{
		"text": "等 CI 跑完再合",
		"re":   opt1.ID,
	})
	if rec.Code != 200 {
		t.Fatalf("say with re status = %d: %s", rec.Code, rec.Body.String())
	}
	select {
	case <-ch:
	default:
		t.Fatal("quoted reply did not wake SSE subscriber")
	}
	if got := pendingIDs(t, call); len(got) != 0 {
		t.Fatalf("pending after quoted reply to --opt = %v, want empty", got)
	}
	sp.mu.Lock()
	eOpt1 := sp.findEntryLocked(opt1.ID)
	opt1Dismissed := sp.st.Dismissed[opt1.ID]
	sp.mu.Unlock()
	if eOpt1 == nil || eOpt1.Pick == nil || eOpt1.Pick.State != "custom" || eOpt1.Pick.Text != "等 CI 跑完再合" {
		t.Fatalf("opt1.Pick = %+v, want state=custom", eOpt1)
	}
	if !opt1Dismissed {
		t.Fatal("expected opt1 to be recorded in Dismissed")
	}

	// 2) Quoted reply via `reply_to` alias settles a pending --check card.
	chk1, _ := sp.Reply(mainThread, "测试环境证书明天到期，请手动续签。", "", nil, true)
	if got := pendingIDs(t, call); !slices.Equal(got, []string{chk1.ID}) {
		t.Fatalf("pending before reply_to --check = %v, want [%s]", got, chk1.ID)
	}
	recChk := call("POST", "/api/super/say", map[string]any{
		"text":     "刚在控制台续好了",
		"reply_to": chk1.ID,
	})
	if recChk.Code != 200 {
		t.Fatalf("say with reply_to status = %d: %s", recChk.Code, recChk.Body.String())
	}
	if got := pendingIDs(t, call); len(got) != 0 {
		t.Fatalf("pending after reply_to --check = %v, want empty", got)
	}
	sp.mu.Lock()
	eChk1 := sp.findEntryLocked(chk1.ID)
	chk1Dismissed := sp.st.Dismissed[chk1.ID]
	sp.mu.Unlock()
	if eChk1 == nil || eChk1.Pick == nil || eChk1.Pick.State != "custom" || eChk1.Pick.Text != "刚在控制台续好了" {
		t.Fatalf("chk1.Pick = %+v, want state=custom", eChk1)
	}
	if !chk1Dismissed {
		t.Fatal("expected chk1 to be recorded in Dismissed")
	}

	// 3) Quoting an unrelated Collie message leaves other pending cards untouched.
	plain, _ := sp.Reply(mainThread, "顺便说下，日志清理完了。", "", nil)
	optKeep, _ := sp.Reply(mainThread, "旧缓存目录要删吗？", "", []string{"删掉", "保留"})
	if rec := call("POST", "/api/super/say", map[string]any{"text": "日志收到", "re": plain.ID}); rec.Code != 200 {
		t.Fatalf("quote unrelated status = %d", rec.Code)
	}
	if got := pendingIDs(t, call); !slices.Equal(got, []string{optKeep.ID}) {
		t.Fatalf("quoting unrelated entry must keep optKeep pending, got %v", got)
	}

	// 4) Reload from SQLite: both settled cards remain resolved.
	sp.flush()
	reloaded, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	srv2 := &Server{token: "test-tok", home: sp.dir, web: fstest.MapFS{}}
	sp2 := &Super{s: srv2, db: db, dir: sp.dir, st: reloaded, subs: map[chan struct{}]bool{}}
	srv2.sup = sp2
	snap := srv2.superState(t.Context())
	if len(snap.Pending) != 1 || snap.Pending[0].ID != optKeep.ID {
		t.Fatalf("reloaded pending = %+v, want only %s", snap.Pending, optKeep.ID)
	}
}

func TestSmartPendingQuoteUpstreamDoesNotClearDescendantPending(t *testing.T) {
	t.Parallel()
	sp, db, call := newPendingTestEnv(t)

	sayRe := func(text, reID string) string {
		t.Helper()
		payload := map[string]any{"text": text}
		if reID != "" {
			payload["re"] = reID
		}
		rec := call("POST", "/api/super/say", payload)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/super/say(%q, re=%q) = %d: %s", text, reID, rec.Code, rec.Body.String())
		}
		var out struct {
			Entry string `json:"entry"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Entry
	}

	// Build a multi-hop reply chain under a named topic:
	//   ancRoot (plain, topic "数据回填")
	//     <- ancUser (user, re=ancRoot)
	//       <- descOpt (collie --opt, re=ancUser, topic "数据回填")
	//         <- descNote (collie plain, re=descOpt, topic "数据回填")
	//           <- descCheck (collie --check, re=descNote, topic "数据回填")
	ancRoot, _ := sp.ReplyWithTopic(mainThread, "前置分析：已定位到缓存命中缺口。", "", nil, false, nil, SourceMeta{}, false, "数据回填")
	ancUser := sayRe("那接下来怎么推进？", ancRoot.ID)
	descOpt, _ := sp.ReplyWithTopic(mainThread, "第一步先做全量只读摸底，现在开跑吗？", ancUser, []string{"立刻开跑", "先小样本", "暂缓"}, false, nil, SourceMeta{}, false, "数据回填")
	descNote, _ := sp.ReplyWithTopic(mainThread, "补充：只读摸底预计耗时 10 分钟。", descOpt.ID, nil, false, nil, SourceMeta{}, false, "数据回填")
	descCheck, _ := sp.ReplyWithTopic(mainThread, "请线下确认归档开关已打开。", descNote.ID, nil, true, nil, SourceMeta{}, false, "数据回填")

	if got := pendingIDs(t, call); !slices.Equal(got, []string{descOpt.ID, descCheck.ID}) {
		t.Fatalf("initial pending = %v, want [%s %s]", got, descOpt.ID, descCheck.ID)
	}

	// 1) User quotes UPSTREAM grandparent ancRoot to ask a clarifying side-question:
	//    must NOT dismiss or hide later descendants descOpt or descCheck!
	sideQ := sayRe("刚才说的缓存缺口是按全局维度算的吗？", ancRoot.ID)
	if got := pendingIDs(t, call); !slices.Equal(got, []string{descOpt.ID, descCheck.ID}) {
		t.Fatalf("quoting upstream ancRoot must keep descendants pending, got %v", got)
	}
	sp.mu.Lock()
	if sp.st.Dismissed[descOpt.ID] || sp.st.Dismissed[descCheck.ID] {
		sp.mu.Unlock()
		t.Fatalf("quoting upstream ancRoot must NOT mark descendants dismissed: opt=%v check=%v",
			sp.st.Dismissed[descOpt.ID], sp.st.Dismissed[descCheck.ID])
	}
	if sp.findEntryLocked(descOpt.ID).Pick != nil {
		sp.mu.Unlock()
		t.Fatalf("descOpt.Pick must stay nil after quoting upstream ancRoot")
	}
	sp.mu.Unlock()

	// Even when Collie answers that upstream side-question under the SAME topic,
	// descOpt and descCheck must remain pending (neither dismissed nor receded)!
	sp.ReplyWithTopic(mainThread, "是的，按全局维度统计。", sideQ, nil, false, nil, SourceMeta{}, false, "数据回填")
	if got := pendingIDs(t, call); !slices.Equal(got, []string{descOpt.ID, descCheck.ID}) {
		t.Fatalf("Collie reply to upstream side-question must keep descendants pending, got %v", got)
	}

	// 2) User quotes direct parent ancUser of descOpt: STILL upstream of descOpt & descCheck,
	//    so neither descendant may be cleared!
	sayRe("顺便补充下，我们只要最近一周的数据。", ancUser)
	if got := pendingIDs(t, call); !slices.Equal(got, []string{descOpt.ID, descCheck.ID}) {
		t.Fatalf("quoting parent ancUser must keep descendants pending, got %v", got)
	}

	// 3) Reload from SQLite (loadState): descendants must STILL stay active and unpruned!
	sp.flush()
	reloaded, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	srv2 := &Server{token: "test-tok", home: sp.dir, web: fstest.MapFS{}}
	sp2 := &Super{s: srv2, db: db, dir: sp.dir, st: reloaded, subs: map[chan struct{}]bool{}}
	srv2.sup = sp2
	snap2 := srv2.superState(t.Context())
	var reloadedIDs []string
	for _, p := range snap2.Pending {
		reloadedIDs = append(reloadedIDs, p.ID)
	}
	if !slices.Equal(reloadedIDs, []string{descOpt.ID, descCheck.ID}) {
		t.Fatalf("reloaded pending after upstream quotes = %v, want [%s %s]", reloadedIDs, descOpt.ID, descCheck.ID)
	}

	// 4) Quoting descNote (a child of descOpt, parent of descCheck) MUST resolve its
	//    ancestor descOpt while STILL leaving its later descendant descCheck pending!
	sayRe("10 分钟可以接受，按方案开跑吧。", descNote.ID)
	if got := pendingIDs(t, call); !slices.Equal(got, []string{descCheck.ID}) {
		t.Fatalf("quoting mid-chain descNote must close ancestor descOpt and keep descendant descCheck, got %v", got)
	}
	sp.mu.Lock()
	if !sp.st.Dismissed[descOpt.ID] || sp.st.Dismissed[descCheck.ID] {
		sp.mu.Unlock()
		t.Fatalf("after quoting descNote: want descOpt dismissed=true, descCheck dismissed=false; got %v/%v",
			sp.st.Dismissed[descOpt.ID], sp.st.Dismissed[descCheck.ID])
	}
	sp.mu.Unlock()

	// 5) Quoting descCheck directly (or a child of descCheck) resolves descCheck cleanly.
	chkFollow, _ := sp.ReplyWithTopic(mainThread, "开关在后台配置页第二行。", descCheck.ID, nil, false, nil, SourceMeta{}, false, "数据回填")
	sayRe("已经在后台打开了。", chkFollow.ID)
	if got := pendingIDs(t, call); len(got) != 0 {
		t.Fatalf("quoting descendant follow-up of descCheck should resolve descCheck, got %v", got)
	}

	// 6) Verify multi-ancestor resolution: quoting a leaf closes BOTH quoted pending
	//    card and its ancestor pending card, while keeping an unrelated later descendant
	//    of an ancestor untouched if quoted higher up.
	grandOpt, _ := sp.Reply(mainThread, "祖先问题：要开启压缩吗？", "", []string{"开启", "关闭"})
	midOpt, _ := sp.Reply(mainThread, "子问题：压缩级别选几？", grandOpt.ID, []string{"快速", "高压缩"})
	leafOpt, _ := sp.Reply(mainThread, "孙问题：顺手清理旧缓存吗？", midOpt.ID, []string{"清理", "保留"})

	// Quoting grandOpt directly resolves ONLY grandOpt; midOpt and leafOpt stay pending!
	sayRe("先开启压缩", grandOpt.ID)
	if got := pendingIDs(t, call); !slices.Equal(got, []string{leafOpt.ID, midOpt.ID}) {
		t.Fatalf("quoting grandOpt must leave descendants midOpt and leafOpt pending, got %v", got)
	}

	// Quoting leafOpt directly resolves BOTH leafOpt itself AND its ancestor midOpt!
	sayRe("高压缩并清理旧缓存", leafOpt.ID)
	if got := pendingIDs(t, call); len(got) != 0 {
		t.Fatalf("quoting leafOpt should close leafOpt and ancestor midOpt, got %v", got)
	}
}

func TestSmartPendingRule2AdjacentDirectReplyRecedesOnlyImmediateRecentOpt(t *testing.T) {
	t.Parallel()
	sp, db, call := newPendingTestEnv(t)

	// Case A: Two async pending --opt cards -> unquoted direct reply recedes ONLY
	// the immediately preceding one (within 5m); the earlier async card stays pending!
	earlierAsync, _ := sp.Reply(mainThread, "异步待拍板 A：要升级依赖吗？", "", []string{"升级", "暂缓"})
	recentAdj, _ := sp.Reply(mainThread, "紧邻提问 B：要直接跑全量单测吗？", "", []string{"跑全量", "先跑核心"})
	// Invisible/background worker event in between must not block immediate detection.
	sp.mu.Lock()
	sp.addEntryLocked("event", mainThread, "worker-a 完成了一轮", "worker-a", "done")
	sp.mu.Unlock()

	if got := pendingIDs(t, call); !slices.Equal(got, []string{recentAdj.ID, earlierAsync.ID}) {
		t.Fatalf("initial pending = %v, want [%s %s]", got, recentAdj.ID, earlierAsync.ID)
	}

	if rec := call("POST", "/api/super/say", map[string]any{"text": "先跑核心就行，顺便加上 -race"}); rec.Code != 200 {
		t.Fatalf("unquoted say status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := pendingIDs(t, call); !slices.Equal(got, []string{earlierAsync.ID}) {
		t.Fatalf("pending after unquoted reply = %v, want ONLY earlierAsync [%s]", got, earlierAsync.ID)
	}

	sp.mu.Lock()
	eAsync := sp.findEntryLocked(earlierAsync.ID)
	eAdj := sp.findEntryLocked(recentAdj.ID)
	adjDismissed := sp.st.Dismissed[recentAdj.ID]
	sp.mu.Unlock()
	if eAsync.Pick != nil {
		t.Fatalf("earlierAsync must NOT be touched, got Pick=%+v", eAsync.Pick)
	}
	if eAdj.Pick == nil || eAdj.Pick.State != PickStateReceded {
		t.Fatalf("recentAdj.Pick = %+v, want state=%q", eAdj.Pick, PickStateReceded)
	}
	if adjDismissed {
		t.Fatal("receded card must NOT be marked hard-dismissed so it stays clickable")
	}

	// Second consecutive unquoted reply must NOT cascade into earlierAsync!
	if rec := call("POST", "/api/super/say", map[string]any{"text": "对了，顺便看看日志"}); rec.Code != 200 {
		t.Fatalf("second unquoted say status = %d", rec.Code)
	}
	if got := pendingIDs(t, call); !slices.Equal(got, []string{earlierAsync.ID}) {
		t.Fatalf("second unquoted reply must NEVER touch earlierAsync, got %v", got)
	}

	// A receded --opt card STILL allows late button click (upgrades receded -> picked).
	if rec := call("POST", "/api/super/say", map[string]any{
		"text": "跑全量",
		"re":   recentAdj.ID,
		"pick": true,
	}); rec.Code != 200 {
		t.Fatalf("late pick on receded card status = %d: %s", rec.Code, rec.Body.String())
	}
	sp.mu.Lock()
	eAdjAfterPick := sp.findEntryLocked(recentAdj.ID)
	sp.mu.Unlock()
	if eAdjAfterPick.Pick == nil || eAdjAfterPick.Pick.State != "picked" || eAdjAfterPick.Pick.Text != "跑全量" {
		t.Fatalf("late pick on receded card got %+v, want state=picked", eAdjAfterPick.Pick)
	}

	// Also verify a receded card accepts a later quoted text reply (receded -> custom).
	recTarget, _ := sp.Reply(mainThread, "要切新镜像吗？", "", []string{"切换", "暂不"})
	call("POST", "/api/super/say", map[string]any{"text": "先看下监控"})
	sp.mu.Lock()
	if sp.findEntryLocked(recTarget.ID).Pick == nil || sp.findEntryLocked(recTarget.ID).Pick.State != PickStateReceded {
		sp.mu.Unlock()
		t.Fatalf("expected recTarget to be receded")
	}
	sp.mu.Unlock()
	call("POST", "/api/super/say", map[string]any{"text": "还是先切灰度吧", "re": recTarget.ID})
	sp.mu.Lock()
	if p := sp.findEntryLocked(recTarget.ID).Pick; p == nil || p.State != "custom" || p.Text != "还是先切灰度吧" {
		sp.mu.Unlock()
		t.Fatalf("quoting receded card got %+v, want state=custom", p)
	}
	sp.mu.Unlock()

	// Case B: Immediately preceding --opt OLDER than 5 minutes -> must NOT recede!
	sp.mu.Lock()
	oldOpt := &Entry{
		ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread,
		Text:    "6 分钟前的待拍板：要开启归档吗？",
		At:      time.Now().Add(-6 * time.Minute),
		Options: []string{"开启", "关闭"},
	}
	sp.st.Entries = append(sp.st.Entries, oldOpt)
	sp.changedLocked()
	sp.mu.Unlock()

	call("POST", "/api/super/say", map[string]any{"text": "帮我查个新问题"})
	if got := pendingIDs(t, call); !slices.Equal(got, []string{earlierAsync.ID, oldOpt.ID}) {
		t.Fatalf(">5m --opt must NOT recede on unquoted reply, got pending %v", got)
	}
	sp.mu.Lock()
	if p := sp.findEntryLocked(oldOpt.ID).Pick; p != nil {
		sp.mu.Unlock()
		t.Fatalf(">5m --opt Pick = %+v, want nil", p)
	}
	sp.mu.Unlock()

	// Case C: Immediately preceding pure --check (even 1s old) -> must NOT recede!
	chkRecent, _ := sp.Reply(mainThread, "请手动批一下审批单。", "", nil, true)
	call("POST", "/api/super/say", map[string]any{"text": "顺便帮我看看另一个任务"})
	if got := pendingIDs(t, call); !slices.Equal(got, []string{earlierAsync.ID, oldOpt.ID, chkRecent.ID}) {
		t.Fatalf("pure --check must NOT recede on unquoted reply, got %v", got)
	}

	// Case D: Intervening plain Collie message blocks receding an earlier <5m --opt.
	optBeforePlain, _ := sp.Reply(mainThread, "要重跑索引吗？", "", []string{"重跑", "跳过"})
	sp.Reply(mainThread, "另外顺便汇报：备份完成了。", "", nil)
	call("POST", "/api/super/say", map[string]any{"text": "备份收到"})
	if got := pendingIDs(t, call); !slices.Equal(got, []string{optBeforePlain.ID, earlierAsync.ID, oldOpt.ID, chkRecent.ID}) {
		t.Fatalf("intervening plain Collie reply must protect optBeforePlain, got %v", got)
	}

	// Case E: Non-main thread isolation — another thread's recent --opt is untouched.
	otherThreadOpt, _ := sp.Reply("github:org/repo#42", "要合入这个 PR 吗？", "", []string{"合入", "等等"})
	call("POST", "/api/super/say", map[string]any{"text": "主会话随便聊一句"})
	sp.mu.Lock()
	otherPick := sp.findEntryLocked(otherThreadOpt.ID).Pick
	sp.mu.Unlock()
	if otherPick != nil {
		t.Fatalf("other-thread --opt must never be touched by chat:main say, got %+v", otherPick)
	}

	// Persistence: receded state survives SQLite reload.
	recPersist, _ := sp.Reply(mainThread, "持久化测试：选哪一个？", "", []string{"A", "B"})
	call("POST", "/api/super/say", map[string]any{"text": "先按默认走"})
	sp.flush()
	reloaded, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	srv2 := &Server{token: "test-tok", home: sp.dir, web: fstest.MapFS{}}
	sp2 := &Super{s: srv2, db: db, dir: sp.dir, st: reloaded, subs: map[chan struct{}]bool{}}
	srv2.sup = sp2
	snap := srv2.superState(t.Context())
	for _, p := range snap.Pending {
		if p.ID == recPersist.ID {
			t.Fatalf("receded entry %s resurfaced in pending after reload", recPersist.ID)
		}
	}
	var foundReceded bool
	for _, e := range snap.Entries {
		if e.ID == recPersist.ID && e.Pick != nil && e.Pick.State == PickStateReceded {
			foundReceded = true
		}
	}
	if !foundReceded {
		t.Fatalf("receded state did not persist across SQLite reload for %s", recPersist.ID)
	}
}

func TestSmartPendingSameTopicProgressedOralReplyRecedesOldOpt(t *testing.T) {
	t.Parallel()
	sp, db, call := newPendingTestEnv(t)

	// 1) Topic A has an --opt older than 5m (30m ago); Topic B has an open --opt too.
	optA, _ := sp.ReplyWithTopic(mainThread, "灰度比例选 10% 还是 20%？", "", []string{"10%", "20%"}, false, nil, SourceMeta{}, false, "灰度发布")
	optB, _ := sp.ReplyWithTopic(mainThread, "发版窗口定今晚 22:00 吗？", "", []string{"22:00", "改明早"}, false, nil, SourceMeta{}, false, "发版审批")
	sp.mu.Lock()
	optA.At = time.Now().Add(-30 * time.Minute)
	optB.At = time.Now().Add(-25 * time.Minute)
	sp.mu.Unlock()

	// Interleave other topics + untagged casual exchange in between.
	recOther := call("POST", "/api/super/say", map[string]any{"text": "帮我查下日志告警"})
	var otherOut struct {
		Entry string `json:"entry"`
	}
	_ = json.Unmarshal(recOther.Body.Bytes(), &otherOut)
	sp.ReplyWithTopic(mainThread, "日志告警已查完，一切正常。", otherOut.Entry, nil, false, nil, SourceMeta{}, false, "日志排查")
	call("POST", "/api/super/say", map[string]any{"text": "辛苦啦"})
	sp.Reply(mainThread, "不客气！", "", nil)

	// Both Topic A and Topic B remain open before Topic A progresses (newest opt first: optB > optA).
	if got := pendingIDs(t, call); !slices.Equal(got, []string{optB.ID, optA.ID}) {
		t.Fatalf("pending before Topic A oral reply = %v, want [%s %s]", got, optB.ID, optA.ID)
	}

	// User sends unquoted oral follow-up for Topic A (>5m after optA, across interleaved topics).
	recOral := call("POST", "/api/super/say", map[string]any{"text": "灰度那个就按 10% 推进吧"})
	if recOral.Code != http.StatusOK {
		t.Fatalf("oral say status = %d", recOral.Code)
	}
	var oralOut struct {
		Entry string `json:"entry"`
	}
	_ = json.Unmarshal(recOral.Body.Bytes(), &oralOut)

	// Before Collie classifies and progresses Topic A, neither optA nor optB is touched prematurely.
	if got := pendingIDs(t, call); !slices.Equal(got, []string{optB.ID, optA.ID}) {
		t.Fatalf("untagged oral say before classification must keep [%s %s], got %v", optB.ID, optA.ID, got)
	}

	// Collie replies substantively in Topic A -> optA (>5m, interleaved) automatically recedes,
	// while Topic B's optB remains untouched!
	sp.ReplyWithTopic(mainThread, "收到，已按 10% 切灰度并开启观察。", oralOut.Entry, nil, false, nil, SourceMeta{}, false, "灰度发布")

	if got := pendingIDs(t, call); !slices.Equal(got, []string{optB.ID}) {
		t.Fatalf("pending after Topic A substantive progression = %v, want ONLY optB [%s]", got, optB.ID)
	}
	sp.mu.Lock()
	pickA := sp.findEntryLocked(optA.ID).Pick
	pickB := sp.findEntryLocked(optB.ID).Pick
	sp.mu.Unlock()
	if pickA == nil || pickA.State != PickStateReceded {
		t.Fatalf("optA.Pick = %+v, want state=%q", pickA, PickStateReceded)
	}
	if pickB != nil {
		t.Fatalf("different-topic optB must NOT be touched, got Pick=%+v", pickB)
	}

	// Verify immediate SQLite persistence across reload without an extra manual flush.
	reloaded, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	srv2 := &Server{token: "test-tok", home: sp.dir, web: fstest.MapFS{}}
	sp2 := &Super{s: srv2, db: db, dir: sp.dir, st: reloaded, subs: map[chan struct{}]bool{}}
	srv2.sup = sp2
	snap := srv2.superState(t.Context())
	if len(snap.Pending) != 1 || snap.Pending[0].ID != optB.ID {
		t.Fatalf("reloaded pending = %+v, want only optB %s", snap.Pending, optB.ID)
	}

	// 2) Collie follow-up in same topic WITHOUT any user message in between must NOT recede.
	optNoUser, _ := sp.ReplyWithTopic(mainThread, "容量扩容选 2 节点还是 4 节点？", "", []string{"2 节点", "4 节点"}, false, nil, SourceMeta{}, false, "容量评估")
	sp.ReplyWithTopic(mainThread, "补充：2 节点成本省一半。", "", nil, false, nil, SourceMeta{}, false, "容量评估")
	if got := pendingIDs(t, call); !slices.Equal(got, []string{optNoUser.ID, optB.ID}) {
		t.Fatalf("Collie-only follow-up without user message must keep optNoUser pending, got %v", got)
	}

	// 3) Pure --check item in same topic NEVER auto-recedes even after user oral reply + Collie progression.
	chkSame, _ := sp.ReplyWithTopic(mainThread, "测试证书明天到期，空了在控制台点一下续签。", "", nil, true, nil, SourceMeta{}, false, "证书续签")
	sp.mu.Lock()
	chkSame.At = time.Now().Add(-40 * time.Minute)
	sp.mu.Unlock()
	recChkOral := call("POST", "/api/super/say", map[string]any{"text": "知道了，下午抽空处理证书"})
	var chkOralOut struct {
		Entry string `json:"entry"`
	}
	_ = json.Unmarshal(recChkOral.Body.Bytes(), &chkOralOut)
	sp.ReplyWithTopic(mainThread, "好，待办留着提醒你。", chkOralOut.Entry, nil, false, nil, SourceMeta{}, false, "证书续签")
	if got := pendingIDs(t, call); !slices.Equal(got, []string{optNoUser.ID, optB.ID, chkSame.ID}) {
		t.Fatalf("pure --check must NEVER auto-recede on same-topic progression, got %v", got)
	}

	// 4) Sibling --opt cards in the same topic: user clicking/quoting sibA + Collie replying must NOT recede sibB.
	sibA, _ := sp.ReplyWithTopic(mainThread, "第一件事：先合 PR 吗？", "", []string{"合 PR", "暂缓"}, false, nil, SourceMeta{}, false, "双项核对")
	sibB, _ := sp.ReplyWithTopic(mainThread, "第二件事：顺手清理旧分支吗？", "", []string{"清理", "保留"}, false, nil, SourceMeta{}, false, "双项核对")
	recSib := call("POST", "/api/super/say", map[string]any{"text": "合 PR", "re": sibA.ID, "pick": true})
	if recSib.Code != http.StatusOK {
		t.Fatalf("sibA pick status = %d", recSib.Code)
	}
	var sibOut struct {
		Entry string `json:"entry"`
	}
	_ = json.Unmarshal(recSib.Body.Bytes(), &sibOut)
	sp.ReplyWithTopic(mainThread, "好，正在合入 PR。", sibOut.Entry, nil, false, nil, SourceMeta{}, false, "双项核对")
	if got := pendingIDs(t, call); !slices.Equal(got, []string{sibB.ID, optNoUser.ID, optB.ID, chkSame.ID}) {
		t.Fatalf("targeted pick on sibA must NOT recede sibling sibB, got %v", got)
	}

	// 5) Untagged >5m --opt + untagged user say + untagged Collie reply must NOT recede.
	untaggedOld, _ := sp.Reply(mainThread, "无话题旧选项：选 X 还是 Y？", "", []string{"X", "Y"})
	sp.mu.Lock()
	untaggedOld.At = time.Now().Add(-15 * time.Minute)
	sp.mu.Unlock()
	call("POST", "/api/super/say", map[string]any{"text": "随便聊一句别的"})
	sp.Reply(mainThread, "好的，了解。", "", nil)
	if got := pendingIDs(t, call); !slices.Equal(got, []string{sibB.ID, optNoUser.ID, untaggedOld.ID, optB.ID, chkSame.ID}) {
		t.Fatalf("untagged exchange must NEVER auto-recede untagged >5m --opt, got %v", got)
	}
}

func TestSmartPendingRule3DismissAllBatchIdempotentAndPersisted(t *testing.T) {
	t.Parallel()
	sp, db, call := newPendingTestEnv(t)

	// Seed mixed pending items in chat:main (--opt + --check), a pinned bookmark,
	// a receded --opt item, and an item in another thread.
	eOpt1, _ := sp.Reply(mainThread, "问题 1：发布灰度吗？", "", []string{"发灰度", "暂缓"})
	eChk1, _ := sp.Reply(mainThread, "线下待办：续签测试证书。", "", nil, true)
	eOpt2, _ := sp.Reply(mainThread, "问题 2：清理临时表吗？", "", []string{"清理", "保留"})
	ePinned, _ := sp.Reply(mainThread, "架构长文：钉住留档。", "", nil)
	eOther, _ := sp.Reply("github:org/repo#77", "外部线程选项", "", []string{"同意", "拒绝"})

	// Also seed a receded --opt card (by sending unquoted message right after eRec).
	eRec, _ := sp.Reply(mainThread, "已退居二线的卡片", "", []string{"继续", "算了"})
	call("POST", "/api/super/say", map[string]any{"text": "先看别的"})
	// Pin ePinned so we confirm pinned stays separate from pending and untouched by DismissAll.
	if err := sp.Pin(ePinned.ID, true); err != nil {
		t.Fatalf("pin: %v", err)
	}

	if got := pendingIDs(t, call); !slices.Equal(got, []string{eOpt2.ID, eOpt1.ID, eChk1.ID}) {
		t.Fatalf("pending before dismiss-all = %v, want [%s %s %s]", got, eOpt2.ID, eOpt1.ID, eChk1.ID)
	}

	ch, unsub := sp.subscribe()
	defer unsub()

	// Empty body works and dismisses all currently pending items in chat:main (opt + check).
	req := httptest.NewRequest(http.MethodPost, "/api/super/dismiss-all", nil)
	req.Header.Set("Authorization", "Bearer test-tok")
	rec := call("POST", "/api/super/dismiss-all", nil)
	if rec.Code != 200 {
		t.Fatalf("POST /api/super/dismiss-all status = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK        bool     `json:"ok"`
		Dismissed []string `json:"dismissed"`
		Count     int      `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Count != 3 || !slices.Equal(out.Dismissed, []string{eOpt2.ID, eOpt1.ID, eChk1.ID}) {
		t.Fatalf("dismiss-all response = %+v, want count=3 ids=[%s %s %s]", out, eOpt2.ID, eOpt1.ID, eChk1.ID)
	}
	select {
	case <-ch:
	default:
		t.Fatal("DismissAll did not wake SSE subscriber")
	}

	// Pending is now 0; pinned stays intact; receded card remains receded (still clickable);
	// other-thread card remains open!
	if got := pendingIDs(t, call); len(got) != 0 {
		t.Fatalf("pending after dismiss-all = %v, want empty", got)
	}
	sp.mu.Lock()
	if p := sp.findEntryLocked(eOpt1.ID).Pick; p == nil || p.State != "dismissed" {
		sp.mu.Unlock()
		t.Fatalf("eOpt1.Pick = %+v, want dismissed", p)
	}
	if p := sp.findEntryLocked(eOpt2.ID).Pick; p == nil || p.State != "dismissed" {
		sp.mu.Unlock()
		t.Fatalf("eOpt2.Pick = %+v, want dismissed", p)
	}
	if !sp.st.Dismissed[eChk1.ID] {
		sp.mu.Unlock()
		t.Fatal("eChk1 not marked dismissed")
	}
	if p := sp.findEntryLocked(eRec.ID).Pick; p == nil || p.State != PickStateReceded {
		sp.mu.Unlock()
		t.Fatalf("already-receded card should keep state=receded, got %+v", p)
	}
	if p := sp.findEntryLocked(eOther.ID).Pick; p != nil || sp.st.Dismissed[eOther.ID] {
		sp.mu.Unlock()
		t.Fatalf("other-thread item must not be touched by chat:main dismiss-all")
	}
	sp.mu.Unlock()

	// Idempotent second call returns count=0 with empty JSON array.
	rec2 := call("POST", "/api/super/dismiss-all", map[string]any{"thread": mainThread})
	if rec2.Code != 200 {
		t.Fatalf("second dismiss-all status = %d", rec2.Code)
	}
	var out2 struct {
		OK        bool     `json:"ok"`
		Dismissed []string `json:"dismissed"`
		Count     int      `json:"count"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &out2); err != nil {
		t.Fatal(err)
	}
	if !out2.OK || out2.Count != 0 || out2.Dismissed == nil || len(out2.Dismissed) != 0 {
		t.Fatalf("idempotent dismiss-all = %+v, want ok=true count=0 dismissed=[]", out2)
	}

	// Malformed JSON returns 400.
	badReq := httptest.NewRequest(http.MethodPost, "/api/super/dismiss-all", strings.NewReader("{bad"))
	badReq.Header.Set("Authorization", "Bearer test-tok")
	mux := http.NewServeMux()
	sp.s.superRoutes(mux)
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != 400 {
		t.Fatalf("malformed dismiss-all status = %d, want 400", badRec.Code)
	}
	_ = req

	// Persists immediately across SQLite reload without needing extra flush.
	reloaded, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatal(err)
	}
	srv2 := &Server{token: "test-tok", home: sp.dir, web: fstest.MapFS{}}
	sp2 := &Super{s: srv2, db: db, dir: sp.dir, st: reloaded, subs: map[chan struct{}]bool{}}
	srv2.sup = sp2
	snap := srv2.superState(t.Context())
	if len(snap.Pending) != 0 {
		t.Fatalf("reloaded pending after dismiss-all = %+v, want empty", snap.Pending)
	}
	if len(reloaded.Pinned) != 1 || reloaded.Pinned[0] != ePinned.ID {
		t.Fatalf("reloaded pinned after dismiss-all = %v, want [%s]", reloaded.Pinned, ePinned.ID)
	}
}

func TestSmartPendingWebUIContractsAndBehaviorJS(t *testing.T) {
	t.Parallel()
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const demoI18nSrc = fs.readFileSync("docs/demo/i18n.js", "utf8");

// 1) CSS + demo parity contracts
assert.ok(cssSrc.includes(".decision-wrap.is-receded > .reply-opts"), "receded options CSS present");
assert.ok(cssSrc.includes(".pending-more-menu {"), "overflow menu CSS present");
assert.ok(demoCssSrc.includes(".decision-wrap.is-receded > .reply-opts"), "docs/demo app.css synced (receded)");
assert.ok(demoCssSrc.includes(".pending-more-menu {"), "docs/demo app.css synced (overflow menu)");
assert.ok(demoAppSrc.includes("data-dismiss-all"), "docs/demo app.js synced (dismiss-all)");
assert.ok(demoI18nSrc.includes('"collie.dismissAll": "全部不处理"'), "docs/demo i18n synced (zh)");
assert.ok(demoI18nSrc.includes('"collie.dismissAll": "Dismiss all"'), "docs/demo i18n synced (en)");

// 2) Load real i18n.js + app.js in lightweight VM
function makeClassList() {
  const set = new Set();
  return {
    add: (...cs) => cs.forEach((c) => c && set.add(c)),
    remove: (...cs) => cs.forEach((c) => set.delete(c)),
    toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
    contains: (c) => set.has(c),
    toString: () => [...set].join(" "),
  };
}
function makeEl(id = "") {
  const attrs = new Map();
  const listeners = new Map();
  const el = {
    id, tagName: "DIV", hidden: false, disabled: false, checked: false, open: false,
    value: "", textContent: "", _innerHTML: "", className: "", title: "",
    style: { setProperty() {}, removeProperty() {} }, dataset: {},
    classList: makeClassList(), children: [], selectedOptions: [], options: [],
    scrollTop: 0, scrollLeft: 0, scrollHeight: 400, clientHeight: 400,
    offsetWidth: 400, offsetParent: {}, isConnected: true, firstElementChild: null,
    _qs: {}, _qsa: {},
    get innerHTML() { return el._innerHTML; },
    set innerHTML(v) { el._innerHTML = String(v || ""); },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener(t, fn) { const l = listeners.get(t); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    closest() { return null; },
    contains() { return false; },
    append() {}, prepend() {}, remove() {}, after() {}, before() {}, insertBefore() {},
    focus() {}, click() {}, scrollIntoView() {},
    showModal() { el.open = true; }, close() { el.open = false; },
    getBoundingClientRect() { return { top: 0, bottom: 40, left: 0, right: 300, width: 300, height: 40 }; },
    parentElement: null,
  };
  for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
  return el;
}
const els = new Map();
function getEl(sel) {
  const key = sel.startsWith("#") ? sel : "#" + sel;
  if (!els.has(key)) {
    const el = makeEl(key);
    el.parentElement = makeEl(key + ":parent");
    els.set(key, el);
  }
  return els.get(key);
}
for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"]]) {
  const f = getEl(formSel);
  f._qs["textarea"] = getEl(inputSel);
  f._qs[".send"] = formSel === "#td-composer" ? getEl("#td-send") : makeEl(formSel + " .send");
  f._qs[".files"] = makeEl(formSel + " .files");
  f._qs[".attach"] = makeEl(formSel + " .attach");
  f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
}
getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");

const fetchCalls = [];
const storage = new Map();
const sandbox = {
  console, setTimeout: () => 0, clearTimeout() {}, setInterval: () => 0, clearInterval() {}, queueMicrotask, Promise, URL, URLSearchParams,
  Math, Date, JSON, Map, Set, WeakMap, RegExp, Error, Number, String, Boolean, Array, Object, Symbol,
  Blob, Uint8Array, TextEncoder, atob, AbortController,
  HTMLDialogElement: { prototype: {} },
  crypto: { randomUUID: () => "smart-pending-uuid" },
  navigator: { userAgent: "Mozilla/5.0", platform: "MacIntel", language: "zh-CN", clipboard: { writeText: async () => {} } },
  location: { hash: "#/collie", search: "", pathname: "/", href: "http://127.0.0.1:7788/#/collie", origin: "http://127.0.0.1:7788" },
  history: { state: {}, replaceState() {}, pushState() {}, back() {} },
  localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
  sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
  requestAnimationFrame: (fn) => { fn(0); return 1; },
  cancelAnimationFrame() {},
  performance: { now: () => Date.now() },
  CSS: { escape: (s) => String(s), supports: () => true },
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  isSecureContext: true,
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  EventSource: class { addEventListener() {} close() {} },
  fetch: async (url, init = {}) => {
    const body = init.body ? JSON.parse(init.body) : null;
    fetchCalls.push({ url, method: init.method || "GET", body });
    const mkResp = (obj) => ({ ok: true, status: 200, json: async () => obj, text: async () => JSON.stringify(obj) });
    if (url === "/api/super/say") return mkResp({ entry: "e999", trigger: "t999", ...(body?.pick ? { picked: true } : {}) });
    if (url === "/api/super/dismiss-all") return mkResp({ ok: true, dismissed: ["e1", "e2"], count: 2 });
    return mkResp({ ok: true });
  },
  document: {
    documentElement: makeEl("html"),
    body: makeEl("body"),
    hidden: false,
    title: "Collie",
    activeElement: null,
    head: makeEl("head"),
    hasFocus: () => true,
    querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
    querySelectorAll: () => [],
    getElementById: (id) => getEl("#" + id),
    createElement: (tag) => { const e = makeEl(); e.tagName = tag.toUpperCase(); return e; },
    addEventListener() {},
    removeEventListener() {},
  },
  addEventListener() {},
  removeEventListener() {},
  dispatchEvent() {},
  innerWidth: 1440,
  innerHeight: 900,
};
sandbox.window = sandbox;
sandbox.globalThis = sandbox;

const exposed = appSrc.replace(
  "  boot();\n})();",
  "  globalThis.__test = { setSup: (s) => { sup = normSup(s); }, setState: (st) => { localState = st; state = mergedState(); }, setView: (v) => { view = v; }, setPendingOpen: (v) => { pendingOpen = !!v; renderPendingBar(); }, replyOptsMarkup, renderPendingBar, dismissAllPending, activePending, sendSuper, syncNavPendingBadge, clearLocal: () => { dismissedLocal.clear(); pickedReplyOpts.clear(); pendingSays.length = 0; } };\n})();"
);
vm.runInNewContext(i18nSrc, sandbox);
vm.runInNewContext(exposed, sandbox);
const T = sandbox.__test;

(async () => {
  T.setView("collie");
  const now = Date.now();
  const iso = (deltaMs) => new Date(now + deltaMs).toISOString();

  // A) Rule 1: quoted text reply receipts for --opt and --check (zh + en)
  const optEntry = { id: "e10", role: "collie", text: "要发布吗？", at: iso(-60000), options: ["发布", "暂缓"], pick: { state: "custom", text: "明天再发", at: iso(-10000) } };
  const chkReplied = { id: "e11", role: "collie", text: "请手动续签证书", at: iso(-60000), check: true, pick: { state: "custom", text: "已续签", at: iso(-5000) } };
  const chkDismissed = { id: "e12", role: "collie", text: "请审批工单", at: iso(-60000), check: true };
  T.setSup({ router: { alive: true, status: "idle" }, entries: [optEntry, chkReplied, chkDismissed], pending: [], pinned: [], workers: [] });

  const optZh = T.replyOptsMarkup(optEntry, 0, [optEntry], new Set());
  assert.ok(optZh.includes("is-replied") && optZh.includes("已文字回复"), "zh --opt custom receipt shows 已文字回复: " + optZh);
  const chkRepliedZh = T.replyOptsMarkup(chkReplied, 0, [chkReplied], new Set());
  assert.ok(chkRepliedZh.includes("reply-ack-done") && chkRepliedZh.includes("is-replied") && chkRepliedZh.includes("已文字回复"), "zh --check quoted receipt shows 已文字回复: " + chkRepliedZh);
  const chkDismissedZh = T.replyOptsMarkup(chkDismissed, 0, [chkDismissed], new Set());
  assert.ok(chkDismissedZh.includes("reply-ack-done") && chkDismissedZh.includes("已处理") && !chkDismissedZh.includes("已文字回复"), "zh --check dismissed keeps 已处理: " + chkDismissedZh);

  sandbox.CollieI18n.setLang("en");
  assert.ok(T.replyOptsMarkup(optEntry, 0, [optEntry], new Set()).includes("Replied"), "en --opt custom receipt shows Replied");
  assert.ok(T.replyOptsMarkup(chkReplied, 0, [chkReplied], new Set()).includes("Replied"), "en --check quoted receipt shows Replied");
  assert.ok(T.replyOptsMarkup(chkDismissed, 0, [chkDismissed], new Set()).includes("Done"), "en --check dismissed keeps Done");
  sandbox.CollieI18n.setLang("zh");

  // B) Rule 2: receded --opt renders dimmed clickable buttons + optimistic recede only hits immediate <5m --opt
  const recededEntry = { id: "e20", role: "collie", text: "选哪个方案？", at: iso(-30000), options: ["方案 A", "方案 B"], pick: { state: "receded", at: iso(-5000) } };
  const recHtml = T.replyOptsMarkup(recededEntry, 0, [recededEntry], new Set());
  assert.ok(recHtml.includes('class="decision-wrap is-receded"'), "receded card wears .is-receded wrapper");
  assert.ok(recHtml.includes('class="reply-opts is-receded"'), "receded options row wears .is-receded");
  assert.ok(recHtml.includes('<button type="button" class="reply-opt" data-opt="方案 A">'), "receded option buttons stay enabled and clickable");

  // Optimistic Rule 2: two pending cards [e30 (2m ago), e31 (30s ago)] -> unquoted sendSuper recedes ONLY e31
  T.clearLocal();
  const e30 = { id: "e30", role: "collie", text: "旧异步待办", at: iso(-120000), options: ["A", "B"] };
  const e31 = { id: "e31", role: "collie", text: "刚刚的提问", at: iso(-30000), options: ["C", "D"] };
  T.setSup({
    router: { alive: true, status: "idle" },
    entries: [e30, e31],
    pending: [
      { id: "e30", at: e30.at, summary: "旧异步待办", options: ["A", "B"] },
      { id: "e31", at: e31.at, summary: "刚刚的提问", options: ["C", "D"] },
    ],
    pinned: [],
    workers: [],
  });
  await T.sendSuper("按 C 处理吧", null, false);
  assert.deepEqual(T.activePending().map((p) => p.id), ["e30"], "optimistic unquoted send recedes ONLY immediate e31 and preserves earlier e30");

  // Optimistic Rule 2 boundary: >5m old immediately-preceding --opt stays pending!
  T.clearLocal();
  const eOld = { id: "e32", role: "collie", text: "6 分钟前的问题", at: iso(-6 * 60000), options: ["好", "不"] };
  T.setSup({
    router: { alive: true, status: "idle" },
    entries: [eOld],
    pending: [{ id: "e32", at: eOld.at, summary: "6 分钟前的问题", options: ["好", "不"] }],
    pinned: [],
    workers: [],
  });
  await T.sendSuper("顺便查个事", null, false);
  assert.deepEqual(T.activePending().map((p) => p.id), ["e32"], ">5m --opt must stay pending on optimistic unquoted send");

  // C) Rule 3: Pending bar「全部略过 / Dismiss all」appears when total >= 2 (unified queue incl. later) and clears all in one click
  T.clearLocal();
  fetchCalls.length = 0;
  // Single item -> shows one-click done, NO dismiss-all button!
  T.setSup({
    router: { alive: true, status: "idle" },
    entries: [
      { id: "e2", role: "collie", text: "唯一待处理", at: iso(-60000), options: ["是", "否"] },
    ],
    pending: [{ id: "e2", at: iso(-60000), summary: "唯一待处理", options: ["是", "否"], kind: "opt" }],
    workers: [],
  });
  T.renderPendingBar();
  assert.ok(!getEl("#pending-bar").innerHTML.includes("data-dismiss-all"), "must NOT show dismiss-all when total === 1");

  // 1 opt + 1 later (total === 2 in unified queue) -> collapsed bar stays quiet, expanded overflow menu exposes 全部不处理!
  T.setSup({
    router: { alive: true, status: "idle" },
    entries: [
      { id: "e1", role: "collie", text: "普通稍后看消息", at: iso(-30000) },
      { id: "e2", role: "collie", text: "待拍板问题", at: iso(-60000), options: ["是", "否"] },
    ],
    pending: [
      { id: "e2", at: iso(-60000), summary: "待拍板问题", options: ["是", "否"], kind: "opt" },
      { id: "e1", at: iso(-30000), summary: "普通稍后看消息", kind: "later" },
    ],
    workers: [],
  });
  T.renderPendingBar();
  assert.ok(getEl("#pending-bar").innerHTML.includes('data-goto-pending="e2"'), "opt outranks newer later in unified bar");
  assert.ok(!getEl("#pending-bar").innerHTML.includes("data-dismiss-all"), "A3: collapsed bar must keep dismiss-all tucked into overflow menu");

  // P === 2 -> expanded list renders ⋯ popover menu with「全部不处理」in zh and「Dismiss all」in en!
  T.setSup({
    router: { alive: true, status: "idle" },
    entries: [
      { id: "e1", role: "collie", text: "待处理一", at: iso(-90000), options: ["好", "否"] },
      { id: "e2", role: "collie", text: "待处理二", at: iso(-60000), check: true },
    ],
    pending: [
      { id: "e1", at: iso(-90000), summary: "待处理一", options: ["好", "否"] },
      { id: "e2", at: iso(-60000), summary: "待处理二", check: true },
    ],
    pinned: [],
    workers: [],
  });
  T.setPendingOpen(true);
  const listZh = getEl("#pending-list").innerHTML;
  assert.ok(listZh.includes('id="pending-more-btn"') && listZh.includes('id="pending-more-menu" popover="auto"'), "zh expanded list renders native popover overflow menu");
  assert.ok(listZh.includes('class="pending-menu-item" data-dismiss-all') && listZh.includes(">全部不处理<"), "zh overflow menu shows 全部不处理: " + listZh);
  assert.ok(listZh.includes('aria-label="全部不处理（2 条）"'), "zh aria-label preserves visible label");

  sandbox.CollieI18n.setLang("en");
  T.renderPendingBar();
  const listEn = getEl("#pending-list").innerHTML;
  assert.ok(listEn.includes('class="pending-menu-item" data-dismiss-all') && listEn.includes(">Dismiss all<"), "en overflow menu shows Dismiss all: " + listEn);
  assert.ok(listEn.includes('aria-label="Dismiss all (2 items)"'), "en aria-label preserves visible label");
  sandbox.CollieI18n.setLang("zh");

  await T.dismissAllPending();
  const batchCall = fetchCalls.find((c) => c.url === "/api/super/dismiss-all");
  assert.ok(batchCall && batchCall.method === "POST", "dismissAllPending POSTs /api/super/dismiss-all");
  assert.equal(T.activePending().length, 0, "activePending drops to 0 immediately");
  assert.equal(getEl("#pending-wrap").hidden, true, "pending bar hides immediately at 0");
  assert.equal(getEl("#nav-pending").hidden, true, "sidebar pending badge hides immediately at 0");

  console.log("ALL SMART PENDING WEB UI TESTS PASSED");
})().catch((err) => { console.error(err); process.exit(1); });
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("smart pending web UI test failed: %v\n%s", err, out)
	}
}
