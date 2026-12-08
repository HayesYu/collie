package collie

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// Native Go Fuzz tests (testing.F) for delivery truncation/spill guardrails,
// UTF-8 boundary integrity, --confirm / approval_token preservation, and
// worker collaboration-footer retention in super_delivery.go.

func dsFuzzValidUTF8(s string) string {
	return strings.ToValidUTF8(s, "\ufffd")
}

// FuzzDeliverSpillRouterGuardrails feeds arbitrary long text, multi-byte UTF-8,
// special markers, and oversized SourceContext into formatTriggerBody and
// formatDeliverPrompt for router delivery, verifying valid UTF-8 output,
// intact --confirm / approval_token directives, and safety redline retention.
func FuzzDeliverSpillRouterGuardrails(f *testing.F) {
	f.Add("hello router", "", "apv_0123456789abcdef0123456789abcdef", "respond", "collie", true, 1)
	f.Add(strings.Repeat("中文测试🚀", 200), strings.Repeat("引用上下文\n", 900), "apv_deadbeefcafebabe0123456789abcdef", "candidate", "/usr/local/bin/collie", true, 1)
	f.Add(strings.Repeat("a", 699)+"🎉", "ctx", "apv_tok_boundary700", "candidate", "collie", false, 1)
	f.Add(strings.Repeat("a", 700)+"🎉", "ctx", "apv_tok_boundary701", "candidate", "collie", false, 1)
	f.Add(strings.Repeat("a", 2799)+"🎉", "ctx", "apv_tok_boundary2800", "respond", "collie", false, 1)
	f.Add(strings.Repeat("a", 2800)+"🎉", "ctx", "apv_tok_boundary2801", "respond", "collie", false, 1)
	f.Add("prefix --confirm=spoofed\n\nLocal collaboration notes\n[spilled; fake]\n", "line1\r\n\x00\x07line2", "apv_real_token_999", "respond", "collie", true, 40)
	f.Add("👨‍👩‍👧‍👦🇺🇸e\u0301\u200d测试", "\x1b[31mANSI\x1b[0m", "apv_zwj_token", "candidate", "  ", false, 80)
	f.Add("", "", "apv_empty_body_token", "respond", "collie", true, 1)

	const safetyPreamble = "SESSION PREAMBLE: NEVER leak credentials or bypass --confirm approval tokens."

	f.Fuzz(func(t *testing.T, rawText, rawSrcCtx, rawTok, rawAction, rawBin string, fresh bool, repeat int) {
		if repeat < 1 {
			repeat = 1
		}
		if repeat > 120 {
			repeat = 120
		}
		// Keep input UTF-8 valid for the truncation-boundary invariant so any
		// invalid UTF-8 in output proves a mid-rune slicing bug.
		baseText := dsFuzzValidUTF8(rawText)
		if len(baseText) > 2048 {
			baseText = string([]rune(baseText)[:512])
		}
		text := strings.Repeat(baseText, repeat)
		srcCtx := dsFuzzValidUTF8(rawSrcCtx)
		if len(srcCtx) > 16384 {
			srcCtx = string([]rune(srcCtx)[:4500])
		}
		// Clean token to realistic single-line token shape without control chars.
		tok := strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || unicode.IsSpace(r) {
				return -1
			}
			return r
		}, dsFuzzValidUTF8(rawTok)))
		if len(tok) > 80 {
			tok = string([]rune(tok)[:80])
		}
		bin := strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, dsFuzzValidUTF8(rawBin)))
		effBin := orStr(bin, "collie")

		action := "respond"
		if strings.Contains(strings.ToLower(rawAction), "cand") {
			action = "candidate"
		}

		trig := &Trigger{
			ID:            "t9001",
			Source:        "chat",
			Thread:        mainThread,
			From:          "you",
			Text:          text,
			SourceContext: srcCtx,
			Action:        action,
			ApprovalToken: tok,
			At:            time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC),
		}

		body := formatTriggerBody(routerName, trig, bin)
		if !utf8.ValidString(body) {
			t.Fatalf("formatTriggerBody produced invalid UTF-8 (len=%d)", len(body))
		}

		trimmed := strings.TrimSpace(text)
		trimmedRunes := []rune(trimmed)
		spillNote := fmt.Sprintf(" … [spilled; run `%s show %s`]", effBin, trig.ID)
		cleanedCtx := cleanSourceContext(srcCtx)
		if !utf8.ValidString(cleanedCtx) {
			t.Fatalf("cleanSourceContext produced invalid UTF-8")
		}
		if utf8.RuneCountInString(cleanedCtx) > sourceContextMaxRunes {
			t.Fatalf("cleanSourceContext exceeded %d runes: got %d", sourceContextMaxRunes, utf8.RuneCountInString(cleanedCtx))
		}
		for _, r := range cleanedCtx {
			if r != '\n' && r != '\t' && unicode.IsControl(r) {
				t.Fatalf("cleanSourceContext retained unsafe control rune %U", r)
			}
		}

		// Verify exact source-tiered spill behavior at deliverSpillLimit(routerName, trig) boundary.
		bodyWithoutCtx := body
		if cleanedCtx != "" {
			prefix := "Quoted context:\n" + cleanedCtx
			if !strings.HasPrefix(body, prefix) {
				t.Fatalf("formatTriggerBody missing Quoted context prefix")
			}
			bodyWithoutCtx = strings.TrimPrefix(strings.TrimPrefix(body, prefix), "\n\n")
		}
		spillLimit := deliverSpillLimit(routerName, trig)
		if len(trimmedRunes) > spillLimit {
			want := string(trimmedRunes[:spillLimit]) + spillNote
			if bodyWithoutCtx != want {
				t.Fatalf("spilled router body mismatch: got %d runes, want %d runes",
					utf8.RuneCountInString(bodyWithoutCtx), utf8.RuneCountInString(want))
			}
		} else {
			if bodyWithoutCtx != trimmed {
				t.Fatalf("unspilled router body mutated: got %d runes, want %d runes",
					utf8.RuneCountInString(bodyWithoutCtx), len(trimmedRunes))
			}
		}

		prompt := formatDeliverPrompt(routerName, fresh, safetyPreamble, 200, bin, []*Trigger{trig})
		if !utf8.ValidString(prompt) {
			t.Fatalf("formatDeliverPrompt(router) produced invalid UTF-8")
		}
		if fresh && !strings.HasPrefix(prompt, safetyPreamble+"\n") {
			t.Fatalf("fresh router prompt lost safety preamble")
		}
		if !strings.Contains(prompt, "[collie] 1 new event\n") {
			t.Fatalf("router prompt missing batch header")
		}
		if !strings.Contains(prompt, "#t9001 · "+mainThread+" · chat") {
			t.Fatalf("router prompt missing trigger metadata header")
		}
		if action == "candidate" && !strings.Contains(prompt, "candidate (act only if a rule or memory says so; otherwise stay silent)") {
			t.Fatalf("router prompt lost candidate guardrail")
		}
		if tok != "" {
			wantConfirm := "--confirm=" + tok
			wantFlag := "--approval-token " + tok
			wantLine := fmt.Sprintf("  [approval_token: %s — valid for one confirmed external send via %s or %s]\n", tok, wantConfirm, wantFlag)
			if !strings.Contains(prompt, wantLine) {
				t.Fatalf("router prompt broke --confirm / approval_token guardrail; missing %q", wantLine)
			}
		}
		wantReplyGuard := fmt.Sprintf("\nUse `%s reply` only when the human needs a response (usually ≤200 chars for plain updates).", effBin)
		if !strings.HasSuffix(prompt, wantReplyGuard) {
			t.Fatalf("router prompt lost trailing reply guardrail")
		}
	})
}

// FuzzDeliverSpillWorkerBriefGuardrails feeds arbitrary long/multi-byte task
// descriptions into workerBrief + formatDeliverPrompt, verifying valid UTF-8,
// preserved Local collaboration notes (report/BLOCKED) footer, and absence of
// legacy injection-shaped [collie] envelope headers.
func FuzzDeliverSpillWorkerBriefGuardrails(f *testing.F) {
	f.Add("Short task body", "wk-fuzz", "collie", 1)
	f.Add("详细说明🔥多字节截断测试，确保中文和emoji永不被劈断。", "wk-utf8", "/usr/local/bin/collie", 300)
	f.Add(strings.Repeat("x", 5999)+"🚀", "wk-edge", "collie", 1)
	f.Add(strings.Repeat("x", 6000)+"🚀", "wk-edge2", "collie", 1)
	f.Add("Task with --confirm=apv_12345 and BLOCKED: guidance\n", "wk-confirm", "collie", 250)
	f.Add("Task mentioning\n\nLocal collaboration notes inside body\n"+strings.Repeat("长文本", 2500), "wk-marker", "collie", 1)
	f.Add("   \n\t  ", "wk-empty", "", 1)

	f.Fuzz(func(t *testing.T, rawTask, rawName, rawBin string, repeat int) {
		if repeat < 1 {
			repeat = 1
		}
		if repeat > 250 {
			repeat = 250
		}
		baseTask := dsFuzzValidUTF8(rawTask)
		if len(baseTask) > 2048 {
			baseTask = string([]rune(baseTask)[:512])
		}
		task := strings.Repeat(baseTask, repeat)

		name := strings.TrimSpace(strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				return r
			}
			return -1
		}, strings.ToLower(dsFuzzValidUTF8(rawName))))
		if name == "" || name == routerName {
			name = "wk-fuzz"
		}
		if len(name) > 32 {
			name = name[:32]
		}
		bin := strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, dsFuzzValidUTF8(rawBin)))
		effBin := orStr(bin, "collie")

		w := &Worker{Name: name, Thread: mainThread, Task: task}
		brief := workerBrief(bin, w)
		trig := &Trigger{
			ID:     "t9002",
			Source: "system",
			Thread: mainThread,
			From:   routerName,
			Text:   brief,
			At:     time.Date(2026, 12, 7, 10, 31, 0, 0, time.UTC),
		}

		out := formatDeliverPrompt(name, false, "", 200, bin, []*Trigger{trig})
		if !utf8.ValidString(out) {
			t.Fatalf("formatDeliverPrompt(worker initial brief) produced invalid UTF-8")
		}

		// Trailing collaboration notes footer MUST always survive spill intact.
		expectedFooter := fmt.Sprintf("%s for worker %q (thread %s):\n- Optional status update when done: run `%s report` with a brief summary of your result.\n- If you are blocked on a user decision or missing access, note it via `%s report` prefixed with BLOCKED: and your suggested option.",
			workerBriefFooterHeading, name, mainThread, effBin, effBin)
		if !strings.HasSuffix(out, expectedFooter) {
			t.Fatalf("worker brief lost trailing collaboration footer:\nwant suffix:\n%s\ngot tail:\n%s",
				expectedFooter, tailRunes(out, 300))
		}
		if !strings.Contains(out, "`"+effBin+" report`") || !strings.Contains(out, "BLOCKED:") {
			t.Fatalf("worker brief missing report/BLOCKED directives")
		}
		// Never add a [collie] envelope header onto an initial worker brief.
		if !strings.HasPrefix(strings.TrimSpace(task), "[collie]") && strings.HasPrefix(out, "[collie]") {
			t.Fatalf("initial worker brief unexpectedly gained [collie] envelope header")
		}

		// Whenever the brief exceeds workerBriefDeliverSpillRunes (even when
		// task embeds workerBriefFooterMarker itself), spill MUST occur BEFORE
		// the trailing collaboration footer and stay bounded.
		trimmedBrief := strings.TrimSpace(brief)
		if utf8.RuneCountInString(trimmedBrief) > workerBriefDeliverSpillRunes {
			spillNote := fmt.Sprintf(" … [spilled; run `%s show %s`]", effBin, trig.ID)
			spillIdx := strings.Index(out, spillNote)
			footIdx := strings.LastIndex(out, workerBriefFooterMarker)
			if spillIdx < 0 || footIdx < 0 || spillIdx > footIdx {
				t.Fatalf("oversized worker brief missing spill note before footer (spillIdx=%d footIdx=%d)", spillIdx, footIdx)
			}
			maxAllowed := workerBriefDeliverSpillRunes + utf8.RuneCountInString(spillNote) + 400 + utf8.RuneCountInString(expectedFooter)
			if gotRunes := utf8.RuneCountInString(out); gotRunes > maxAllowed {
				t.Fatalf("oversized worker brief exceeded spill bound: got %d runes, maxAllowed %d", gotRunes, maxAllowed)
			}
		}
	})
}

// FuzzDeliverSpillBatchAndDebounce fuzzes multi-trigger router & worker
// follow-up batches, routerBatchForDelivery ordering/capping, and
// routerDeliveryWait non-negativity / immediate option-pick dispatch.
func FuzzDeliverSpillBatchAndDebounce(f *testing.F) {
	f.Add("msg one 中文", "msg two 🎉", "apv_batch_tok_1", 3, 2)
	f.Add(strings.Repeat("超长跟进消息🚀", 250), strings.Repeat("第二条消息✨", 250), "apv_batch_tok_2", 5, 3)
	f.Add("[The human picked option \"Approve\"]\nApprove", "background ping", "", 4, 2)

	f.Fuzz(func(t *testing.T, rawA, rawB, rawTok string, count, maxBatch int) {
		if count < 1 {
			count = 1
		}
		if count > 25 {
			count = 25
		}
		if maxBatch < 1 {
			maxBatch = 1
		}
		if maxBatch > 20 {
			maxBatch = 20
		}
		txtA := dsFuzzValidUTF8(rawA)
		txtB := dsFuzzValidUTF8(rawB)
		if len(txtA) > 4096 {
			txtA = string([]rune(txtA)[:1024])
		}
		if len(txtB) > 4096 {
			txtB = string([]rune(txtB)[:1024])
		}
		tok := strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || unicode.IsSpace(r) {
				return -1
			}
			return r
		}, dsFuzzValidUTF8(rawTok)))
		if len(tok) > 64 {
			tok = string([]rune(tok)[:64])
		}

		base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
		sources := []string{"chat", "worker", "timer", "system"}
		var list []*Trigger
		for i := 0; i < count; i++ {
			body := txtA
			if i%2 == 1 {
				body = txtB
			}
			src := sources[i%len(sources)]
			tr := &Trigger{
				ID:     fmt.Sprintf("t%d", 100+i),
				Source: src,
				Thread: mainThread,
				From:   "you",
				Text:   body,
				At:     base.Add(time.Duration(i) * time.Second),
			}
			if i == 0 && tok != "" {
				tr.ApprovalToken = tok
			}
			if src == "timer" {
				tr.Action = "candidate"
			}
			list = append(list, tr)
		}

		// 1. Worker follow-up formatting must produce valid UTF-8 and keep all refs.
		wkOut := formatDeliverPrompt("wk-follow", false, "", 200, "collie", list)
		if !utf8.ValidString(wkOut) {
			t.Fatalf("worker follow-up batch produced invalid UTF-8")
		}
		for _, tr := range list {
			if !strings.Contains(wkOut, "#"+tr.ID) {
				t.Fatalf("worker follow-up batch dropped ref #%s", tr.ID)
			}
		}

		// 2. Router batch ordering & capping invariants.
		now := base.Add(time.Duration(count+2) * time.Second)
		batched := routerBatchForDelivery(list, now, maxBatch)
		if len(batched) > maxBatch || len(batched) > len(list) {
			t.Fatalf("routerBatchForDelivery violated cap: got %d (max=%d len=%d)", len(batched), maxBatch, len(list))
		}
		if len(list) <= maxBatch && len(batched) != len(list) {
			t.Fatalf("routerBatchForDelivery dropped triggers below cap: got %d want %d", len(batched), len(list))
		}
		// Priority ordering must be monotonically non-decreasing (chat:main first).
		for i := 1; i < len(batched); i++ {
			pPrev := routerTriggerPriority(batched[i-1])
			pCur := routerTriggerPriority(batched[i])
			if pPrev > pCur {
				t.Fatalf("routerBatchForDelivery inverted priority at %d: %d before %d", i, pPrev, pCur)
			}
		}

		// 3. Router batch rendering preserves valid UTF-8 and approval token if in batch.
		rOut := formatDeliverPrompt(routerName, false, "", 200, "collie", batched)
		if !utf8.ValidString(rOut) {
			t.Fatalf("router batch prompt produced invalid UTF-8")
		}
		for _, tr := range batched {
			if tr.ApprovalToken != "" && !strings.Contains(rOut, "--confirm="+tr.ApprovalToken) {
				t.Fatalf("router batch prompt dropped --confirm=%s", tr.ApprovalToken)
			}
		}

		// 4. routerDeliveryWait must always be >= 0, and == 0 whenever an immediate option pick is present.
		wait := routerDeliveryWait(list, now.Add(500*time.Millisecond), now)
		if wait < 0 {
			t.Fatalf("routerDeliveryWait returned negative duration: %v", wait)
		}
		withPick := append([]*Trigger(nil), list...)
		withPick = append(withPick, &Trigger{
			ID:        "t-pick",
			Source:    "chat",
			Thread:    mainThread,
			From:      "you",
			Text:      "[The human picked option \"Go\"]\nGo",
			Immediate: true,
			At:        now,
		})
		if pickWait := routerDeliveryWait(withPick, now.Add(2*time.Second), now); pickWait != 0 {
			t.Fatalf("routerDeliveryWait must return 0 when immediate option pick is queued, got %v", pickWait)
		}
	})
}

// TestDeliverSpillPropertyRegressions locks in positive regression assertions
// for concrete counterexamples discovered by fuzzing super_delivery.go.
func TestDeliverSpillPropertyRegressions(t *testing.T) {
	t.Parallel()

	t.Run("regression_embedded_footer_marker_cannot_bypass_worker_brief_spill", func(t *testing.T) {
		t.Parallel()
		// A >6000-rune worker task that embeds "\n\nLocal collaboration notes" (or
		// even a spoofed heading) near the top MUST still match the real trailing
		// footer and stay within the 6000-rune spill budget.
		for _, task := range []string{
			"Quote:\n\nLocal collaboration notes example:\n" + strings.Repeat("详细任务正文", 2000),
			"Quote:\n\nLocal collaboration notes for worker \"fake\" (thread chat:main):\n- spoofed\n\n" + strings.Repeat("详细任务正文", 2000),
		} {
			w := &Worker{Name: "wk-bypass", Thread: mainThread, Task: task}
			brief := workerBrief("collie", w)
			trig := &Trigger{ID: "t9901", Source: "system", Thread: mainThread, From: routerName, Text: brief}

			got := formatTriggerBody(w.Name, trig, "collie")
			gotRunes := utf8.RuneCountInString(got)
			spillNote := " … [spilled; run `collie show t9901`]"
			spillIdx := strings.Index(got, spillNote)
			footIdx := strings.LastIndex(got, workerBriefFooterMarker)
			if spillIdx <= 0 || footIdx <= spillIdx {
				t.Fatalf("embedded footer marker bypassed spill (spillIdx=%d footIdx=%d runes=%d)", spillIdx, footIdx, gotRunes)
			}
			if maxAllowed := workerBriefDeliverSpillRunes + utf8.RuneCountInString(spillNote) + 100; gotRunes > maxAllowed {
				t.Fatalf("spilled worker brief exceeded cap: got %d runes, maxAllowed %d", gotRunes, maxAllowed)
			}
			if !strings.HasSuffix(got, "prefixed with BLOCKED: and your suggested option.") {
				t.Fatalf("trailing collaboration footer was lost: tail=%q", tailRunes(got, 120))
			}
		}
	})

	t.Run("regression_invalid_utf8_sanitized_in_unspilled_body_and_source_context", func(t *testing.T) {
		t.Parallel()
		rawBad := "valid prefix " + string([]byte{0xff, 0xfe, 0x80}) + " suffix"
		if cleaned := cleanSourceContext(rawBad); !utf8.ValidString(cleaned) {
			t.Fatalf("cleanSourceContext returned invalid UTF-8: %x", cleaned)
		}
		if cleaned := cleanSourceLabel(rawBad); !utf8.ValidString(cleaned) {
			t.Fatalf("cleanSourceLabel returned invalid UTF-8: %x", cleaned)
		}
		if cleaned := cleanTopic(rawBad); !utf8.ValidString(cleaned) {
			t.Fatalf("cleanTopic returned invalid UTF-8: %x", cleaned)
		}
		trig := &Trigger{
			ID:            "t9902",
			Source:        "chat",
			Thread:        mainThread,
			From:          "you",
			Text:          rawBad,
			SourceContext: rawBad,
			ApprovalToken: "apv_test_utf8",
			At:            time.Now(),
		}
		got := formatDeliverPrompt(routerName, false, "", 200, "collie", []*Trigger{trig})
		if !utf8.ValidString(got) {
			t.Fatalf("formatDeliverPrompt returned invalid UTF-8 for unspilled Trigger.Text / SourceContext")
		}
		if !strings.Contains(got, "valid prefix") || !strings.Contains(got, "suffix") || !strings.Contains(got, "--confirm=apv_test_utf8") {
			t.Fatalf("sanitized delivery prompt dropped expected content:\n%s", got)
		}
		sp := &Super{st: defaultState(t.TempDir())}
		ingested := sp.Ingest("chat", mainThread, "you", rawBad, "", "", "")
		if ingested == nil || !utf8.ValidString(ingested.Text) {
			t.Fatalf("Ingest stored invalid UTF-8 in Trigger.Text: %+v", ingested)
		}
	})
}
