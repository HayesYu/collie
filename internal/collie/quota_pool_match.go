package collie

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	quotaFreshAgentMaxAge      = 10 * time.Minute
	quotaCrossPoolHealthyFloor = 20
)

var (
	quotaBracketTagRe = regexp.MustCompile(`\s*\[[^\]]*\]`)
	quotaBracketEffRe = regexp.MustCompile(`(?i)(?:^|[,;\s])effort\s*=\s*(off|none|minimal|low|medium|high|xhigh|max|ultra|auto|thinking)\b`)
	quotaParenEffRe   = regexp.MustCompile(`(?i)\s*\((off|none|minimal|low|medium|high|xhigh|max|ultra|auto|thinking)\)\s*$`)
	quotaTrailEffRe   = regexp.MustCompile(`(?i)[-:_](off|none|minimal|low|medium|high|xhigh|max|ultra|auto|thinking)$`)
	quotaSlugSepRe    = regexp.MustCompile(`[\s._:]+`)
	quotaSlugBadRe    = regexp.MustCompile(`[^a-z0-9-]+`)
	quotaSlugDashRe   = regexp.MustCompile(`-+`)
	quotaScopeSplitRe = regexp.MustCompile(`(?i)(?:\s*/\s*|\s*[,&+、·]\s*|\s+and\s+|\s+和\s+)`)
	quotaZhNoiseRe    = regexp.MustCompile(`(?:\d+\s*(?:分钟|小时|天)(?:窗口)?|周额度|日额度|月额度|主窗口|副窗口|周期额度|默认窗口|模型池|模型|额度|窗口|池)`)
	quotaEnNoiseRe    = regexp.MustCompile(`(?i)(?:^|[\s_-])(?:five[\s_-]?hour|seven[\s_-]?day|thirty[\s_-]?day|24[\s_-]?hours?|5[\s_-]?hours?|7[\s_-]?days?|30[\s_-]?days?|\d+[mhd]|weekly|daily|monthly|primary|secondary|window|limits?|remaining|models?|pool|quota|default|all|shared|general|overall|account)(?:$|[\s_-])`)
	quotaHasAlphaRe   = regexp.MustCompile(`[a-z]`)
	quotaOSeriesRe    = regexp.MustCompile(`^o[134]$`)

	quotaEffortTokens = map[string]bool{
		"off": true, "none": true, "minimal": true, "low": true, "medium": true,
		"high": true, "xhigh": true, "max": true, "ultra": true, "auto": true, "thinking": true,
	}

	// quotaSwitchSuggestionRe strips remediation advice ("Please switch to Gemini
	// models", "use Claude instead", "请切换至 Gemini 模型") before attributing a
	// quota error message to a specific sub-pool.
	quotaSwitchSuggestionRe = regexp.MustCompile(`(?i)(?:\b(?:please\s+)?(?:switch\s+to|try\s+using|use|fall(?:ing)?\s+back\s+to)\s+[^.!?\n;。！？；,，:：]+|(?:请)?(?:切换(?:至|到)|切到|改用)\s*[^.!?\n;。！？；,，:：]+)`)
	quotaThirdPartyErrRe    = regexp.MustCompile(`(?i)(?:\bthird[\s-]*party\b|第三方(?:模型)?(?:额度|配额)?)`)
	quotaGeminiErrRe        = regexp.MustCompile(`(?i)\bgemini\b`)
	quotaClaudeErrRe        = regexp.MustCompile(`(?i)\b(?:claude|opus|sonnet|haiku|anthropic)\b`)
	quotaGPTErrRe           = regexp.MustCompile(`(?i)\b(?:gpt(?:-[a-z0-9.]+)?|openai|o[134](?:-[a-z0-9.]+)?)\b`)
	quotaSparkErrRe         = regexp.MustCompile(`(?i)\b(?:codex[\s-]*spark|spark)\b`)

	// quotaClauseExhaustedRe requires an explicit exhaustion predicate in the
	// same clause as a model/family mention before attributing exhaustion to
	// that sub-pool.
	quotaClauseExhaustedRe = regexp.MustCompile(`(?i)(?:` +
		`\b(?:quota|limit)(?:\s+(?:for|of)\s+[a-z0-9._/-]+(?:\s+[a-z0-9._/-]+)?)?(?:\s+limit)?\s+(?:(?:is|has\s+been|has)\s+)?(?:reached|exceeded|exhausted|depleted|full|hit)\b|` +
		`\bquota\s+limit\b|` +
		`\b(?:reached|exceeded|exhausted|depleted|hit)\s+(?:(?:your|the)\s+)?(?:[a-z0-9._/-]+\s+){0,4}(?:quota|limit|credits?)\b|` +
		`\binsufficient[_\s-]+(?:quota|credits?|balance)\b|` +
		`\bout\s+of\s+(?:[a-z0-9._/-]+\s+){0,2}(?:quota|credits?)\b|` +
		`\bcredit\s+balance(?:\s+is)?\s+too\s+low\b|` +
		`\b(?:usage|spending|billing|daily|weekly|monthly|5[\s-]*hour)\s+limit\b|` +
		`(?:额度|配额)(?:已|已经)?(?:用完|耗尽|满|不足|达到上限|超限|触顶)|` +
		`已达到.{0,24}(?:额度|配额|用量)上限|` +
		`(?:余额|积分)不足` +
		`)`)

	// quotaClauseNonExhaustedRe excludes clauses describing availability,
	// remaining capacity, switching, fallback, or active usage rather than
	// exhaustion of the mentioned model/pool.
	quotaClauseNonExhaustedRe = regexp.MustCompile(`(?i)(?:` +
		`\b(?:available|remains?|remaining|left|switch(?:ing|ed)?|fall(?:ing)?[\s-]*back|fallback|using)\b|` +
		`(?:仍|还|依然)可用|剩余|切换|改用|回退` +
		`)`)
)

type quotaModelDescriptor struct {
	rawSlug       string
	baseSlug      string
	effort        string
	tokens        []string
	familyAliases map[string]bool
}

func canonicalQuotaPoolKind(kind string) string {
	wk := normalizeRouterWebKind(kind)
	if canon, ok := kinds[wk]; ok && canon != "" {
		wk = canon
	}
	return normalizeRouterLiveKind(strings.ToLower(strings.TrimSpace(wk)))
}

func stripQuotaProviderPrefix(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "/") && !strings.Contains(s, " / ") {
		parts := strings.Split(s, "/")
		for i := len(parts) - 1; i >= 0; i-- {
			if p := strings.TrimSpace(parts[i]); p != "" {
				return p
			}
		}
	}
	return s
}

func canonicalQuotaSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	s = quotaSlugSepRe.ReplaceAllString(s, "-")
	s = quotaSlugBadRe.ReplaceAllString(s, "-")
	s = quotaSlugDashRe.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

func parseQuotaModelDescriptor(raw string, stripProvider bool) quotaModelDescriptor {
	s := strings.TrimSpace(raw)
	if stripProvider {
		s = stripQuotaProviderPrefix(s)
	}
	if s == "" {
		return quotaModelDescriptor{}
	}

	effort := ""
	// Extract optional effort tag from bracket annotations like "[effort=high]"
	// before stripping all "[...]" context/modifier tags (e.g. "[1m]").
	for _, m := range quotaBracketTagRe.FindAllString(s, -1) {
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(m), "["), "]"))
		if em := quotaBracketEffRe.FindStringSubmatch(inner); len(em) == 2 {
			e := strings.ToLower(em[1])
			if effort == "" && e != "thinking" {
				effort = e
			}
		}
	}
	if cleaned := strings.TrimSpace(quotaBracketTagRe.ReplaceAllString(s, " ")); cleaned != "" {
		s = cleaned
	}

	working := s
	for i := 0; i < 6; i++ {
		loc := quotaParenEffRe.FindStringSubmatchIndex(working)
		if loc == nil || loc[0] <= 0 {
			break
		}
		e := strings.ToLower(working[loc[2]:loc[3]])
		if effort == "" && e != "thinking" {
			effort = e
		}
		working = strings.TrimSpace(working[:loc[0]])
	}
	rawSlug := canonicalQuotaSlug(working)

	baseWorking := working
	for i := 0; i < 6; i++ {
		prev := baseWorking
		if loc := quotaParenEffRe.FindStringSubmatchIndex(baseWorking); loc != nil && loc[0] > 0 {
			e := strings.ToLower(baseWorking[loc[2]:loc[3]])
			if effort == "" && e != "thinking" {
				effort = e
			}
			baseWorking = strings.TrimSpace(baseWorking[:loc[0]])
		}
		if loc := quotaTrailEffRe.FindStringSubmatchIndex(baseWorking); loc != nil && loc[0] > 0 {
			e := strings.ToLower(baseWorking[loc[2]:loc[3]])
			if effort == "" && e != "thinking" {
				effort = e
			}
			baseWorking = strings.TrimSpace(baseWorking[:loc[0]])
		}
		if baseWorking == prev {
			break
		}
	}
	baseSlug := canonicalQuotaSlug(baseWorking)
	if baseSlug == "" {
		baseSlug = rawSlug
	}
	var tokens []string
	if baseSlug != "" {
		for _, tok := range strings.Split(baseSlug, "-") {
			if tok != "" {
				tokens = append(tokens, tok)
			}
		}
	}
	familyAliases := map[string]bool{}
	for _, tok := range tokens {
		switch {
		case tok == "claude" || tok == "sonnet" || tok == "opus" || tok == "haiku":
			familyAliases["claude"] = true
		case tok == "gpt" || tok == "chatgpt" || tok == "codex" || tok == "openai" || quotaOSeriesRe.MatchString(tok):
			familyAliases["gpt"] = true
			familyAliases["openai"] = true
		case tok == "gemini":
			familyAliases["gemini"] = true
		}
	}
	return quotaModelDescriptor{
		rawSlug:       rawSlug,
		baseSlug:      baseSlug,
		effort:        effort,
		tokens:        tokens,
		familyAliases: familyAliases,
	}
}

// normalizeModelBaseKey strips provider prefixes, "[...]" tags, ":thinking",
// and trailing "(effort)" / "-effort" suffixes so thinking-effort variants of
// the same underlying model collapse to one canonical base key.
func normalizeModelBaseKey(raw string) string {
	return parseQuotaModelDescriptor(raw, true).baseSlug
}

func cleanQuotaScopeSegment(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = quotaZhNoiseRe.ReplaceAllString(s, " ")
	for i := 0; i < 4; i++ {
		next := quotaEnNoiseRe.ReplaceAllString(s, " ")
		if next == s {
			break
		}
		s = next
	}
	return strings.TrimSpace(strings.Trim(s, " \t\r\n-_.:·"))
}

func extractQuotaScopeSegments(raw string) []string {
	str := strings.TrimSpace(raw)
	if str == "" {
		return nil
	}
	var out []string
	for _, part := range quotaScopeSplitRe.Split(str, -1) {
		cleaned := cleanQuotaScopeSegment(part)
		if cleaned == "" {
			continue
		}
		desc := parseQuotaModelDescriptor(cleaned, false)
		if desc.baseSlug == "" || !quotaHasAlphaRe.MatchString(desc.baseSlug) {
			continue
		}
		if quotaEffortTokens[desc.baseSlug] {
			continue
		}
		out = append(out, cleaned)
	}
	return out
}

func groupMatchesAgentSelf(group string, ag *AgentQuota) bool {
	g := canonicalQuotaSlug(group)
	if g == "" || ag == nil {
		return false
	}
	k := canonicalQuotaPoolKind(ag.Kind)
	if g == canonicalQuotaSlug(ag.Kind) || g == canonicalQuotaSlug(ag.Name) || g == k {
		return true
	}
	switch k {
	case "agy":
		return g == "antigravity"
	case "claude":
		return g == "claude" || g == "claude-code"
	case "codex":
		return g == "codex"
	case "cursor":
		return g == "cursor" || g == "cursor-agent"
	default:
		return false
	}
}

func collectQuotaPoolScopes(ag *AgentQuota, pool QuotaPool) []string {
	var out []string
	seen := map[string]bool{}
	push := func(seg string) {
		k := canonicalQuotaSlug(seg)
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		out = append(out, seg)
	}
	for _, m := range pool.Models {
		if t := strings.TrimSpace(m); t != "" {
			push(t)
		}
	}
	if len(pool.Models) > 0 || !groupMatchesAgentSelf(pool.Group, ag) {
		for _, seg := range extractQuotaScopeSegments(pool.Group) {
			push(seg)
		}
	}
	return out
}

func collectQuotaWindowScopes(win QuotaWindow) []string {
	var out []string
	seen := map[string]bool{}
	push := func(seg string) {
		k := canonicalQuotaSlug(seg)
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		out = append(out, seg)
	}
	if t := strings.TrimSpace(win.Model); t != "" {
		push(t)
	}
	for _, m := range win.Models {
		if t := strings.TrimSpace(m); t != "" {
			push(t)
		}
	}
	for _, seg := range extractQuotaScopeSegments(win.ID) {
		push(seg)
	}
	for _, seg := range extractQuotaScopeSegments(win.Label) {
		push(seg)
	}
	return out
}

func scoreQuotaModelMatch(modelRaw, scopeRaw string) int {
	m := parseQuotaModelDescriptor(modelRaw, true)
	s := parseQuotaModelDescriptor(scopeRaw, true)
	if m.baseSlug == "" || s.baseSlug == "" {
		return 0
	}
	// Tier 1: exact raw ID match (including effort suffix if present on both).
	if m.rawSlug != "" && s.rawSlug != "" && m.rawSlug == s.rawSlug {
		return 100
	}
	// Tier 2: exact normalized base model match (effort suffix stripped).
	// If both explicitly declare differing effort tiers, rank slightly below an
	// effort-agnostic base match so effort-split buckets still win if present,
	// while single pools listing one effort variant still match sibling efforts.
	if m.baseSlug == s.baseSlug {
		if s.effort != "" && m.effort != "" && s.effort != m.effort {
			return 85
		}
		return 90
	}
	// Tier 3: token-boundary prefix match.
	// A broader scope (e.g. "gemini" or "gemini-4") always matches a narrower
	// model ("gemini-4-neon"). The reverse direction (narrower scope matching a
	// shorter model name) is only allowed when the scope's extra tokens are
	// purely version numbers or the model's own family name (e.g. "sonnet" ->
	// "claude-sonnet-4-6"), never a distinct sub-pool variant like "-spark".
	if strings.HasPrefix(m.baseSlug, s.baseSlug+"-") {
		return 70 + min(18, len(s.baseSlug))
	}
	mSet := make(map[string]bool, len(m.tokens))
	for _, t := range m.tokens {
		mSet[t] = true
	}
	sSet := make(map[string]bool, len(s.tokens))
	for _, t := range s.tokens {
		sSet[t] = true
	}
	if strings.HasPrefix(s.baseSlug, m.baseSlug+"-") && extraScopeTokensCompatible(s.tokens, mSet, m.familyAliases) {
		return 65 + min(18, len(m.baseSlug))
	}
	// Tier 4: subset token match (>=1 alpha token).
	if len(s.tokens) > 0 && hasAlphaToken(s.tokens) && allTokensIn(s.tokens, mSet) {
		return 60 + min(9, len(s.tokens)*3)
	}
	if len(m.tokens) > 0 && hasAlphaToken(m.tokens) && allTokensIn(m.tokens, sSet) && extraScopeTokensCompatible(s.tokens, mSet, m.familyAliases) {
		return 58 + min(9, len(m.tokens)*3)
	}
	// Tier 5: family alias match (e.g. sonnet -> claude, o3-mini -> gpt).
	if len(s.tokens) == 1 && m.familyAliases[s.baseSlug] {
		return 50 + min(9, len(s.baseSlug))
	}
	// Tier 5b: explicit third-party pool group (e.g. "Third-Party") matching non-Gemini families.
	if (s.baseSlug == "third-party" || strings.Contains(s.baseSlug, "third-party")) &&
		!m.familyAliases["gemini"] &&
		(m.familyAliases["claude"] || m.familyAliases["gpt"] || m.familyAliases["openai"]) {
		return 52
	}
	return 0
}

func hasAlphaToken(tokens []string) bool {
	for _, t := range tokens {
		if quotaHasAlphaRe.MatchString(t) {
			return true
		}
	}
	return false
}

func allTokensIn(tokens []string, set map[string]bool) bool {
	for _, t := range tokens {
		if !set[t] {
			return false
		}
	}
	return true
}

func extraScopeTokensCompatible(scopeTokens []string, modelTokenSet map[string]bool, modelFamilies map[string]bool) bool {
	for _, tok := range scopeTokens {
		if modelTokenSet[tok] {
			continue
		}
		if !quotaHasAlphaRe.MatchString(tok) {
			continue // pure version/date number
		}
		if modelFamilies[tok] {
			continue // e.g. "claude" prefix on "claude-sonnet-4-6" when model is "sonnet"
		}
		return false
	}
	return true
}

func isQuotaWindowExpired(w QuotaWindow, now time.Time) bool {
	if w.ResetsAt == nil {
		return false
	}
	raw := strings.TrimSpace(*w.ResetsAt)
	if raw == "" {
		return false
	}
	rt, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return false
	}
	return !rt.After(now)
}

func quotaWindowEffectivePct(w QuotaWindow) int {
	if w.Over {
		return 0
	}
	return clampPct(w.RemainingPct)
}

func poolMinActivePct(p QuotaPool, now time.Time) int {
	best := -1
	for _, w := range p.Windows {
		if isQuotaWindowExpired(w, now) {
			continue
		}
		pct := quotaWindowEffectivePct(w)
		if best < 0 || pct < best {
			best = pct
		}
	}
	return best
}

func matchQuotaAgent(agents []AgentQuota, canonKind string) *AgentQuota {
	target := canonicalQuotaPoolKind(canonKind)
	if target == "" || len(agents) == 0 {
		return nil
	}
	for i := range agents {
		ag := &agents[i]
		if ag.Status == "ok" && len(ag.Pools) > 0 && canonicalQuotaPoolKind(ag.Kind) == target {
			return ag
		}
	}
	for i := range agents {
		ag := &agents[i]
		if ag.Status != "ok" || len(ag.Pools) == 0 {
			continue
		}
		for _, ak := range ag.AgentKinds {
			if canonicalQuotaPoolKind(ak) == target {
				return ag
			}
		}
	}
	return nil
}

func isQuotaAgentFresh(snap QuotaSnapshot, ag *AgentQuota, now time.Time) bool {
	if ag == nil || ag.Status != "ok" || ag.Stale || snap.Stale {
		return false
	}
	ts := firstNonEmpty(strings.TrimSpace(ag.UpdatedAt), strings.TrimSpace(snap.UpdatedAt))
	if ts != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			if now.Sub(parsed) >= quotaFreshAgentMaxAge {
				return false
			}
		}
	}
	return true
}

func maxActivePoolRemainingPct(snap QuotaSnapshot, canonKind string, now time.Time) int {
	if now.IsZero() {
		now = time.Now()
	}
	ag := matchQuotaAgent(snap.Agents, canonKind)
	if ag == nil {
		return -1
	}
	best := -1
	for _, p := range ag.Pools {
		if pct := poolMinActivePct(p, now); pct >= 0 && pct > best {
			best = pct
		}
	}
	return best
}

type quotaPoolEntry struct {
	poolIdx      int
	winIdx       int
	pct          int
	effectivePct int
	over         bool
	enforcing    bool
	poolIsScoped bool
	isScoped     bool
	allScopes    []string
	matchScore   int
}

func quotaEntryMoreSevere(a, b quotaPoolEntry) bool {
	if a.effectivePct != b.effectivePct {
		return a.effectivePct < b.effectivePct
	}
	if a.over != b.over {
		return a.over
	}
	if a.enforcing != b.enforcing {
		return a.enforcing
	}
	if a.pct != b.pct {
		return a.pct < b.pct
	}
	return a.poolIdx < b.poolIdx
}

func structuralModelQuotaPool(canonKind, modelID, modelLabel string) string {
	kind := canonicalQuotaPoolKind(canonKind)
	if kind == "" {
		return ""
	}
	baseKey := normalizeModelBaseKey(firstNonEmpty(strings.TrimSpace(modelID), strings.TrimSpace(modelLabel)))
	hintText := strings.ToLower(strings.TrimSpace(modelID + " " + modelLabel))
	switch kind {
	case "agy":
		switch {
		case strings.Contains(hintText, "gemini"):
			return "struct:agy:gemini"
		case isThirdPartyModelHint(hintText):
			return "struct:agy:third-party"
		case baseKey != "":
			return "struct:agy:base:" + baseKey
		default:
			return ""
		}
	case "claude":
		return "struct:claude:account"
	case "cursor":
		return "struct:cursor:account"
	case "codex":
		return "struct:codex:default"
	default:
		if baseKey != "" {
			return "struct:" + kind + ":base:" + baseKey
		}
		return ""
	}
}

func isThirdPartyModelHint(s string) bool {
	fam := modelFamilyHint(s)
	return fam == "claude" || fam == "gpt" ||
		strings.Contains(s, "third-party") || strings.Contains(s, "third party") ||
		strings.Contains(s, "anthropic") || strings.Contains(s, "openai")
}

// resolveModelQuotaPool resolves (canonKind, modelID, modelLabel) into a
// canonical quota pool key, its binding remaining percentage (-1 if unknown),
// and whether it matched a model-scoped pool in the cached snapshot.
//
// When a cached snapshot is present, it mirrors web/quota.js:selectAgentBottleneck
// (skipping expired windows where resets_at <= now). When an engine exposes
// only named sub-pools and none matched the queried model, it deliberately
// refuses to fall back to the engine-wide minimum percentage and instead falls
// through to structural pool grouping with remainingPct = -1.
func resolveModelQuotaPool(
	snap QuotaSnapshot,
	hasQuota bool,
	canonKind, modelID, modelLabel string,
	now time.Time,
) (poolKey string, remainingPct int, scoped bool) {
	kind := canonicalQuotaPoolKind(canonKind)
	if kind == "" {
		return "", -1, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	cleanID := strings.TrimSpace(modelID)
	cleanLabel := strings.TrimSpace(modelLabel)

	if hasQuota {
		if ag := matchQuotaAgent(snap.Agents, kind); ag != nil {
			var entries []quotaPoolEntry
			for poolIdx, p := range ag.Pools {
				poolScopes := collectQuotaPoolScopes(ag, p)
				poolIsScoped := len(poolScopes) > 0
				for winIdx, w := range p.Windows {
					if isQuotaWindowExpired(w, now) {
						continue
					}
					pct := clampPct(w.RemainingPct)
					over := w.Over || pct <= 0
					effPct := pct
					if over {
						effPct = 0
					}
					winScopes := collectQuotaWindowScopes(w)
					allScopes := make([]string, 0, len(poolScopes)+len(winScopes))
					allScopes = append(allScopes, poolScopes...)
					allScopes = append(allScopes, winScopes...)
					entries = append(entries, quotaPoolEntry{
						poolIdx:      poolIdx,
						winIdx:       winIdx,
						pct:          pct,
						effectivePct: effPct,
						over:         over,
						enforcing:    w.Enforcing,
						poolIsScoped: poolIsScoped,
						isScoped:     len(allScopes) > 0,
						allScopes:    allScopes,
					})
				}
			}

			if len(entries) > 0 {
				maxScore := 0
				if cleanID != "" || cleanLabel != "" {
					for i := range entries {
						best := 0
						for _, sc := range entries[i].allScopes {
							if cleanID != "" {
								if s := scoreQuotaModelMatch(cleanID, sc); s > best {
									best = s
								}
							}
							if cleanLabel != "" {
								if s := scoreQuotaModelMatch(cleanLabel, sc); s > best {
									best = s
								}
							}
						}
						entries[i].matchScore = best
						if best > maxScore {
							maxScore = best
						}
					}
				}

				if (cleanID != "" || cleanLabel != "") && maxScore > 0 {
					var matched []quotaPoolEntry
					unscopedPoolIdx := map[int]bool{}
					for _, e := range entries {
						if e.matchScore == maxScore {
							matched = append(matched, e)
							if !e.poolIsScoped {
								unscopedPoolIdx[e.poolIdx] = true
							}
						}
					}
					candidates := matched
					if len(unscopedPoolIdx) > 0 {
						seen := make(map[[2]int]bool, len(matched))
						for _, e := range matched {
							seen[[2]int{e.poolIdx, e.winIdx}] = true
						}
						for _, e := range entries {
							if !e.isScoped && unscopedPoolIdx[e.poolIdx] && !seen[[2]int{e.poolIdx, e.winIdx}] {
								candidates = append(candidates, e)
							}
						}
					}
					best := candidates[0]
					for i := 1; i < len(candidates); i++ {
						if quotaEntryMoreSevere(candidates[i], best) {
							best = candidates[i]
						}
					}
					return fmt.Sprintf("snap:%s:#%d", kind, best.poolIdx), best.effectivePct, true
				}

				var unscoped []quotaPoolEntry
				for _, e := range entries {
					if !e.isScoped {
						unscoped = append(unscoped, e)
					}
				}
				if len(unscoped) > 0 {
					best := unscoped[0]
					for i := 1; i < len(unscoped); i++ {
						if quotaEntryMoreSevere(unscoped[i], best) {
							best = unscoped[i]
						}
					}
					return fmt.Sprintf("snap:%s:#%d", kind, best.poolIdx), best.effectivePct, false
				}
				// All active pools are named sub-pools and none matched:
				// never fall back to global minimum; drop to structural pool.
			}
		}
	}

	return structuralModelQuotaPool(kind, cleanID, cleanLabel), -1, false
}

// sameQuotaPool enforces the hard invariant that within the same canonical
// engine, two models sharing either the same normalized base key or the same
// resolved quota pool key share one quota pool.
func sameQuotaPool(
	snap QuotaSnapshot,
	hasQuota bool,
	canonKind, modelA, labelA, modelB, labelB string,
	now time.Time,
) bool {
	kind := canonicalQuotaPoolKind(canonKind)
	if kind == "" {
		return false
	}
	baseA := normalizeModelBaseKey(firstNonEmpty(strings.TrimSpace(modelA), strings.TrimSpace(labelA)))
	baseB := normalizeModelBaseKey(firstNonEmpty(strings.TrimSpace(modelB), strings.TrimSpace(labelB)))
	if baseA != "" && baseA == baseB {
		return true
	}
	poolA, _, _ := resolveModelQuotaPool(snap, hasQuota, kind, modelA, labelA, now)
	poolB, _, _ := resolveModelQuotaPool(snap, hasQuota, kind, modelB, labelB, now)
	return poolA != "" && poolA == poolB
}

func parseRouterTargetKey(key string) (canonKind, model string) {
	parts := strings.SplitN(strings.TrimSpace(key), "|", 2)
	if len(parts) == 0 {
		return "", ""
	}
	canon := canonicalQuotaPoolKind(parts[0])
	if len(parts) == 2 {
		model = strings.TrimSpace(parts[1])
	}
	return canon, model
}

func deriveExhaustedQuotaSets(
	exhaustedSet map[string]bool,
	snap QuotaSnapshot,
	hasQuota bool,
	defaultModelFn func(canonKind string) string,
	now time.Time,
) (exhaustedPools map[string]bool, exhaustedBases map[string]bool) {
	exhaustedPools = map[string]bool{}
	exhaustedBases = map[string]bool{}
	for k := range exhaustedSet {
		canon, model := parseRouterTargetKey(k)
		if canon == "" {
			continue
		}
		effModel := model
		if effModel == "" && defaultModelFn != nil {
			effModel = strings.TrimSpace(defaultModelFn(canon))
		}
		if base := normalizeModelBaseKey(effModel); base != "" {
			exhaustedBases[canon+"|"+base] = true
		}
		if poolKey, _, _ := resolveModelQuotaPool(snap, hasQuota, canon, effModel, "", now); poolKey != "" {
			exhaustedPools[poolKey] = true
		}
	}
	return exhaustedPools, exhaustedBases
}

func parseSnapPoolIndex(poolKey string) (int, bool) {
	if !strings.HasPrefix(poolKey, "snap:") {
		return -1, false
	}
	idx := strings.LastIndex(poolKey, ":#")
	if idx < 0 {
		return -1, false
	}
	n, err := strconv.Atoi(poolKey[idx+2:])
	if err != nil || n < 0 {
		return -1, false
	}
	return n, true
}

func stripQuotaSwitchSuggestion(msg string) string {
	return strings.TrimSpace(quotaSwitchSuggestionRe.ReplaceAllString(msg, " "))
}

type quotaErrorClause struct {
	low  string
	slug string
}

// splitQuotaErrorClauses splits an error banner into sentence/clause fragments
// on . ; , 。；， ! ！ ? ？ \n \r — while keeping decimal model versions (e.g.
// "gpt-5.4", "4.6") intact.
func splitQuotaErrorClauses(msg string) []string {
	var clauses []string
	var buf strings.Builder
	flush := func() {
		if s := strings.TrimSpace(buf.String()); s != "" {
			clauses = append(clauses, s)
		}
		buf.Reset()
	}
	runes := []rune(msg)
	for i, r := range runes {
		switch r {
		case ';', ',', '。', '；', '，', '!', '！', '?', '？', '\n', '\r', '—':
			flush()
		case '.':
			if i > 0 && i+1 < len(runes) && runes[i-1] >= '0' && runes[i-1] <= '9' && runes[i+1] >= '0' && runes[i+1] <= '9' {
				buf.WriteRune(r)
			} else {
				flush()
			}
		default:
			buf.WriteRune(r)
		}
	}
	flush()
	return clauses
}

// extractQuotaExhaustionClauses returns only those clauses that contain an
// explicit quota/limit exhaustion predicate and do NOT carry availability,
// switching, fallback, or usage context (e.g. "Gemini remains available" or
// "using Gemini").
func extractQuotaExhaustionClauses(msg string) []quotaErrorClause {
	cleaned := stripQuotaSwitchSuggestion(msg)
	rawClauses := splitQuotaErrorClauses(cleaned)
	var blamed []quotaErrorClause
	for _, c := range rawClauses {
		low := strings.ToLower(strings.TrimSpace(c))
		if low == "" {
			continue
		}
		if !quotaClauseExhaustedRe.MatchString(low) || quotaClauseNonExhaustedRe.MatchString(low) {
			continue
		}
		blamed = append(blamed, quotaErrorClause{
			low:  low,
			slug: canonicalQuotaSlug(low),
		})
	}
	return blamed
}

func clausesMatchRegex(clauses []quotaErrorClause, re *regexp.Regexp) bool {
	for _, c := range clauses {
		if re.MatchString(c.low) {
			return true
		}
	}
	return false
}

func clausesBlameModelOrScope(clauses []quotaErrorClause, model, base string, scopes []string) bool {
	for _, c := range clauses {
		if msgMentionsModelOrScope(c.low, c.slug, model, base, scopes) {
			return true
		}
	}
	return false
}

func clausesBlameOtherPoolScopes(clauses []quotaErrorClause, activeDesc quotaModelDescriptor, otherScopes []string) bool {
	for _, c := range clauses {
		if msgBlamesOtherPoolScopes(c.low, c.slug, activeDesc, otherScopes) {
			return true
		}
	}
	return false
}

func msgMentionsModelOrScope(msgCauseLow, msgCauseSlug, model, base string, scopes []string) bool {
	if msgCauseLow == "" {
		return false
	}
	if m := strings.ToLower(strings.TrimSpace(model)); len(m) >= 3 && strings.Contains(msgCauseLow, m) {
		return true
	}
	if base != "" {
		if strings.Contains(msgCauseLow, base) ||
			strings.Contains(msgCauseLow, strings.ReplaceAll(base, "-", " ")) ||
			(msgCauseSlug != "" && strings.Contains(msgCauseSlug, base)) {
			return true
		}
	}
	for _, sc := range scopes {
		desc := parseQuotaModelDescriptor(sc, true)
		if desc.baseSlug == "" {
			continue
		}
		if strings.Contains(msgCauseLow, desc.baseSlug) ||
			strings.Contains(msgCauseLow, strings.ReplaceAll(desc.baseSlug, "-", " ")) ||
			(msgCauseSlug != "" && strings.Contains(msgCauseSlug, desc.baseSlug)) {
			return true
		}
		if desc.baseSlug == "third-party" && quotaThirdPartyErrRe.MatchString(msgCauseLow) {
			return true
		}
		if desc.familyAliases["gemini"] && quotaGeminiErrRe.MatchString(msgCauseLow) {
			return true
		}
		if desc.familyAliases["claude"] && (quotaClaudeErrRe.MatchString(msgCauseLow) || quotaThirdPartyErrRe.MatchString(msgCauseLow)) {
			return true
		}
		if (desc.familyAliases["gpt"] || desc.familyAliases["openai"]) && (quotaGPTErrRe.MatchString(msgCauseLow) || quotaThirdPartyErrRe.MatchString(msgCauseLow)) {
			return true
		}
	}
	return false
}

func msgBlamesOtherPoolScopes(msgCauseLow, msgCauseSlug string, activeDesc quotaModelDescriptor, otherScopes []string) bool {
	if msgCauseLow == "" || len(otherScopes) == 0 {
		return false
	}
	for _, sc := range otherScopes {
		desc := parseQuotaModelDescriptor(sc, true)
		if desc.baseSlug == "" {
			continue
		}
		if strings.Contains(msgCauseLow, desc.baseSlug) ||
			strings.Contains(msgCauseLow, strings.ReplaceAll(desc.baseSlug, "-", " ")) ||
			(msgCauseSlug != "" && strings.Contains(msgCauseSlug, desc.baseSlug)) {
			return true
		}
		if desc.baseSlug == "third-party" && quotaThirdPartyErrRe.MatchString(msgCauseLow) && !activeDesc.familyAliases["claude"] && !activeDesc.familyAliases["gpt"] {
			return true
		}
		if len(desc.tokens) == 1 {
			if desc.familyAliases["gemini"] && !activeDesc.familyAliases["gemini"] && quotaGeminiErrRe.MatchString(msgCauseLow) {
				return true
			}
			if desc.familyAliases["claude"] && !activeDesc.familyAliases["claude"] && (quotaClaudeErrRe.MatchString(msgCauseLow) || quotaThirdPartyErrRe.MatchString(msgCauseLow)) {
				return true
			}
			if (desc.familyAliases["gpt"] || desc.familyAliases["openai"]) && !activeDesc.familyAliases["gpt"] && !activeDesc.familyAliases["openai"] && (quotaGPTErrRe.MatchString(msgCauseLow) || quotaThirdPartyErrRe.MatchString(msgCauseLow)) {
				return true
			}
		}
	}
	return false
}

// confirmRouterQuotaErrorMatchesActivePool guards handleRouterQuotaExhausted
// against cross-sub-pool false positives:
//  1. If msg explicitly attributes the quota exhaustion to a different sub-pool
//     than the live active model (for example active is agy/gemini-* while msg
//     says "Third-party quota reached" or "Claude quota limit" without blaming
//     Gemini), return false so the healthy active model is not killed.
//  2. If a fresh cached quota snapshot shows the active sub-pool is healthy
//     (>=20%) while another sub-pool of the same engine is at 0%, and msg does
//     not explicitly name the active model or sub-pool, return false so the
//     turn downgrades to regular backoff retry instead of popping a false
//     "current model quota full" card.
func (sp *Super) confirmRouterQuotaErrorMatchesActivePool(curKind, curModel, msg string) bool {
	var qSnap QuotaSnapshot
	hasQuota := false
	if sp != nil && sp.s != nil && sp.s.quota != nil {
		qSnap, hasQuota = sp.s.quota.CachedSnapshot()
	}
	now := time.Now()
	if sp != nil {
		now = sp.now()
	}
	return quotaErrorMatchesActivePool(qSnap, hasQuota, curKind, curModel, msg, now)
}

func quotaErrorMatchesActivePool(
	qSnap QuotaSnapshot,
	hasQuota bool,
	curKind, curModel, msg string,
	now time.Time,
) bool {
	canon := canonicalQuotaPoolKind(curKind)
	if canon == "" {
		return true
	}
	model := strings.TrimSpace(curModel)
	modelLow := strings.ToLower(model)
	activeDesc := parseQuotaModelDescriptor(model, true)
	base := activeDesc.baseSlug

	// Strip remediation hints and split into exhaustion-blaming clauses so
	// availability/fallback mentions ("Gemini remains available", "using Gemini")
	// never falsely implicate the healthy active sub-pool.
	blamedClauses := extractQuotaExhaustionClauses(msg)

	// 1) Explicit cross-sub-pool conflict check (works even without a snapshot).
	if canon == "agy" && model != "" {
		activeIsGemini := strings.Contains(modelLow, "gemini")
		activeIsThirdParty := !activeIsGemini && isThirdPartyModelHint(modelLow)
		blamesGemini := clausesMatchRegex(blamedClauses, quotaGeminiErrRe) ||
			(activeIsGemini && clausesBlameModelOrScope(blamedClauses, model, base, nil))
		blamesThirdParty := clausesMatchRegex(blamedClauses, quotaThirdPartyErrRe) ||
			clausesMatchRegex(blamedClauses, quotaClaudeErrRe) ||
			clausesMatchRegex(blamedClauses, quotaGPTErrRe) ||
			(activeIsThirdParty && clausesBlameModelOrScope(blamedClauses, model, base, nil))

		if activeIsGemini && blamesThirdParty && !blamesGemini {
			return false
		}
		if activeIsThirdParty && blamesGemini && !blamesThirdParty {
			return false
		}
	}
	if canon == "codex" && model != "" {
		activeIsSpark := strings.Contains(modelLow, "spark")
		blamesSpark := clausesMatchRegex(blamedClauses, quotaSparkErrRe)
		if !activeIsSpark && blamesSpark && !clausesBlameModelOrScope(blamedClauses, model, base, nil) {
			return false
		}
	}

	// 2) Fresh snapshot cross-sub-pool check: if the active pool is healthy
	// (>=20%) while another pool on the same engine is at 0% and no exhaustion
	// clause explicitly blames the active model/pool, downgrade to normal retry.
	if !hasQuota {
		return true
	}
	ag := matchQuotaAgent(qSnap.Agents, canon)
	if ag == nil || len(ag.Pools) < 2 {
		return true
	}
	curPoolKey, curPct, _ := resolveModelQuotaPool(qSnap, true, canon, model, "", now)
	curPoolIdx, okIdx := parseSnapPoolIndex(curPoolKey)
	if !okIdx || curPoolIdx < 0 || curPoolIdx >= len(ag.Pools) {
		return true
	}

	activeScopes := collectQuotaPoolScopes(ag, ag.Pools[curPoolIdx])
	blamesActive := clausesBlameModelOrScope(blamedClauses, model, base, activeScopes)

	// Also reject if an exhaustion clause explicitly blames another pool's scopes
	// while no exhaustion clause blames the active model/pool (generalized
	// multi-pool protection).
	if !blamesActive {
		for idx, p := range ag.Pools {
			if idx == curPoolIdx {
				continue
			}
			otherScopes := collectQuotaPoolScopes(ag, p)
			if len(otherScopes) > 0 && clausesBlameOtherPoolScopes(blamedClauses, activeDesc, otherScopes) {
				return false
			}
		}
	}

	if !isQuotaAgentFresh(qSnap, ag, now) || curPct < quotaCrossPoolHealthyFloor {
		return true
	}
	otherExhausted := false
	for idx, p := range ag.Pools {
		if idx == curPoolIdx {
			continue
		}
		if poolMinActivePct(p, now) == 0 {
			otherExhausted = true
			break
		}
	}
	if otherExhausted && !blamesActive {
		return false
	}
	return true
}

func modelFamilyHint(s string) string {
	switch {
	case strings.Contains(s, "gemini"):
		return "gemini"
	case strings.Contains(s, "claude") || strings.Contains(s, "opus") || strings.Contains(s, "sonnet") || strings.Contains(s, "haiku"):
		return "claude"
	case strings.Contains(s, "gpt") || strings.Contains(s, "o1") || strings.Contains(s, "o3") || strings.Contains(s, "o4") || strings.Contains(s, "codex"):
		return "gpt"
	default:
		return ""
	}
}
