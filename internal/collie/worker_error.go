package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"time"
)

// workerRetryWait defines the exponential backoff delays before each automatic
// retry of a worker turn that stopped on a transient model API error (max 2
// automatic retries). Tests can override Super.workerRetryWaits per instance.
var workerRetryWait = []time.Duration{15 * time.Second, 45 * time.Second}

// workerRateLimitRetryWait defines longer RPM-window-friendly backoff delays
// before each automatic retry of a worker turn stopped on HTTP 429 / rate-limit
// errors (including CLI "exceeded retry limit, last status: 429 Too Many
// Requests" exits when Retry-After is absent). Tests can override
// Super.workerRateLimitRetryWaits per instance.
var workerRateLimitRetryWait = []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second}

// workerRegionRetryWait defines the single short silent backoff retry (2.5s)
// for region-restricted 400 errors caused by transient proxy node drift.
var workerRegionRetryWait = []time.Duration{2500 * time.Millisecond}

const (
	defaultWorkerFastSettleDelay   = 4 * time.Second
	defaultWorkerBgRecheckInterval = 5 * time.Second
	// workerRetryMark starts every automatic worker retry prompt. It intentionally
	// contains no API error keywords or bracketed control prefix so wrapped prompt
	// lines on the terminal never self-trigger error detection or safety filters,
	// and serves as the screen-scan anchor.
	workerRetryMark   = "Retrying after a temporary model interruption"
	workerRetryPrompt = workerRetryMark + " — please continue your previous task from where you left off."
)

type workerAPIError struct {
	Message        string
	Retryable      bool
	Region         bool
	RateLimit      bool
	ContentBlocked bool
}

type workerStatusOverlay struct {
	Status          string
	LastError       string
	RetryCount      int
	OverrideWorking bool
}

// workerStaleWorkingMark tracks a worker whose herdr pane still reports
// "working" (for example due to a leftover Braille spinner glyph in OSC title
// after a mid-response API error) while the live terminal screen is idle on
// an API error or resend prompt.
type workerStaleWorkingMark struct {
	paneID    string
	since     time.Time
	retriedAt time.Time
	hash      string
	lastErr   string
}

const (
	workerStaleAPIErrorRule       = "stale-working-api-error"
	workerStaleRetryStuckTimeout  = 10 * time.Second
	workerResendFallbackErrorText = "API Error: Server error mid-response. The response above may be incomplete."
)

// workerResendPromptRe matches Claude Code's post-error resend prompt placeholder
// in the bottom composer area ("❯ Resend your message to try again").
var workerResendPromptRe = regexp.MustCompile(`(?i)^\s*[❯›>]\s+resend\s+your\s+message\s+to\s+try\s+again\b`)

// workerHardQuotaZh matches Chinese hard-quota exhaustion phrasing that some
// providers attach to HTTP 429 responses (e.g. "已达到 模型套餐 用量上限").
// It is spliced into the quota/error regexes below so such responses classify
// as deterministic (non-retryable) quota exhaustion.
//
// The verb before "上限" is required (and must be an affirmative exhaustion
// verb) so less-than / approaching / neutral prose such as "未达到用量上限",
// "已接近用量上限", or "查询 模型套餐 用量上限" never reads as exhaustion.
// The affirmative verb may also precede the noun ("已达到 模型套餐 用量上限")
// or follow "上限" ("用量上限已达到").
const workerHardQuotaZh = `(?:额度|用量|配额)(?:已|已经)?(?:用完|用尽|耗尽|超限|封顶|满)|(?:已达到|已达|超出|超过|突破|用满|用尽|用完)(?:了)?[^，。；！\n]{0,24}上限|(?:额度|用量|配额)(?:已|已经)?(?:达到|达|超出|超过|突破|用满|用尽|用完)(?:了)?上限|(?:额度|用量|配额)上限(?:已|已经)?(?:达到|超出|超过|用尽|用完|封顶)`

// workerHardQuotaNegZhRe vetoes an otherwise-matching Chinese limit phrase when
// it sits behind a negation or neutral verb ("没有超过用量上限", "查询用量上限"),
// while workerHardQuotaExplicitZhRe keeps explicit exhaustion ("额度已用完")
// authoritative even if the same line later contains a negation.
//
// Similarly, workerHardQuotaNegEnRe vetoes English negations ("no usage limit
// reached", "haven't hit your limit"), and workerHardQuotaStatusEnRe vetoes
// English availability/remaining-capacity prose ("at 67% remaining", "80% left",
// "available", "approaching") unless accompanied by an explicit English
// exhaustion predicate.
var (
	workerHardQuotaNegZhRe      = regexp.MustCompile(`(?:未|没有|没|尚未|还没|并非|不是|不|别|无需|不必|接近|查询|查看|了解|咨询|关于)[^。；！\n]{0,12}(?:额度|用量|配额)?[^。；！\n]{0,6}上限`)
	workerHardQuotaExplicitZhRe = regexp.MustCompile(`(?:额度|用量|配额)(?:已|已经)?(?:用完|用尽|耗尽|超限|封顶|满|不足)`)
	workerHardQuotaNegEnRe      = regexp.MustCompile(`(?i)(?:\b(?:no|not|never|haven'?t|hasn'?t|didn'?t|won'?t|without)\s+(?:yet\s+)?(?:hit|reached|exceeded|exhausted|at|near|over)?\s*(?:your|the|any|a)?\s*(?:[a-z0-9_-]+\s+){0,2}(?:quota|usage\s+limit|spending\s+limit|billing\s+limit|(?:daily|weekly|monthly|5[\s-]*hour)\s+limit|rate[\s-]*limit|limit)\b|\b(?:quota|usage\s+limit|spending\s+limit|billing\s+limit|(?:daily|weekly|monthly|5[\s-]*hour)\s+limit|limit)\s+(?:is|are|was|has|have)\s+(?:not|never|n't)\s+(?:been\s+)?(?:reached|exceeded|exhausted|hit|full)\b)`)
	workerHardQuotaStatusEnRe   = regexp.MustCompile(`(?i)(?:\b(?:remaining|remains?\s+available|available|left|approaching|healthy|plenty)\b|\bat\s+[1-9]\d*(?:\.\d+)?%|\b[1-9]\d*(?:\.\d+)?%\s*(?:remaining|left|available|used|free)\b)`)
	workerHardQuotaExplicitEnRe = regexp.MustCompile(`(?i)(?:\b(?:quota|limit)\s+(?:reached|exceeded|exhausted)\b|\bexceeded\s+your(?:\s+[\w-]+){0,3}\s+quota\b|\binsufficient[_\s-]+quota\b|\b(?:you'?ve\s+|you\s+have\s+)?(?:hit|reached)\s+your(?:\s+[\w-]+){0,3}\s+limit\b|\bcredit\s+balance(?:\s+is)?\s+too\s+low\b|\binsufficient\s+(?:balance|credits?)\b|\bout\s+of\s+credits?\b)`)
)

// hardQuotaLineMatches reports whether one line is a deterministic hard-quota
// exhaustion line rather than negation/near-miss/status prose.
func hardQuotaLineMatches(s string) bool {
	if !strongQuotaExhaustedRe.MatchString(s) {
		return false
	}
	if workerHardQuotaNegZhRe.MatchString(s) && !workerHardQuotaExplicitZhRe.MatchString(s) {
		return false
	}
	if workerHardQuotaNegEnRe.MatchString(s) {
		return false
	}
	if workerHardQuotaStatusEnRe.MatchString(s) && !workerHardQuotaExplicitEnRe.MatchString(s) {
		return false
	}
	return true
}

// workerQuotaRe matches explicit model API, auth, quota, network, and HTTP
// status errors emitted by agent CLIs. Kept generic and open-source neutral.
// Note: generic "<Service> API error: ..." lines from tool output must NOT
// match; only standalone "API Error: ..." prefixes or HTTP-coded "API Error: 502"
// model CLI lines qualify.
var workerQuotaRe = regexp.MustCompile(`(?i)(usage limit|spending limit|billing limit|free trial|limit reached|hit your( \w+)? limit|reached your( \w+)? limit|quota (?:exceeded|reached|exhausted|limit)|exceeded your( current)? quota|insufficient[_\s-]+quota|resource.?exhausted|daily limit|weekly limit|monthly limit|rate[_\s-]*limit(?:ed|_error|exceeded)?\b|\bendpoint[_\s-]*rpm[_\s-]*exceeded\b|too many requests|exceeded\s+retry\s+limit\b|exceeds?\s+(?:the\s+)?context\s+window\b|context[_\s-]+(?:length|window)[_\s-]+exceeded\b|maximum\s+context\s+length\b|(?:input|prompt)\s+is\s+too\s+long\b|credit balance|insufficient (?:balance|credits?)|out of credits?|(?:please\s+)?(?:run|type|use)\s+/login\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired|failed|required)\b|authentication\s+timed?\s*out\b|(?:oauth\s+)?token(?:\s+has)?\s+expired\b|(?:your\s+)?(?:login|session|credentials?)\s+(?:have\s+|has\s+)?(?:expired|timed?\s*out|reached\s+its\s+time\s+limit)\b|failed\s+to\s+authenticate\b|could\s+not\s+authenticate\b|run ['"]?(?:claude\s+auth\s+login|codex\s+login|(?:cursor-)?agent\s+login|pi\s+auth\s+login)['"]?|cursor login|not logged in|not signed in|please sign in|select login method|launch the cli without arguments to sign in|not authenticated|authentication required|authentication failed|unauthori[sz]ed|\bunauthenticated\b|\bpermission_denied\b|invalid api key|no api key|missing api key|api key is invalid|credentials or api key are invalid|failed to initialize session services|invalid model|unsupported model|unknown model|model not found|no models? (?:available|configured)|has no llm config\b|no provider is configured\b|rpc error\s+-32000\b|(?:\bapi error:\s*\d{3}\b|^api error\s*[:：])|server\s+error\s+mid-response|upstream stream error|stream error:\s*(?:unexpected status|.+)|failed_precondition|user\s+location\s+is\s+not\s+supported|region\s+is\s+not\s+supported|unsupported\s+region|not\s+available\s+in\s+your\s+(?:country|region)|country,\s*region,\s*or\s*territory\s+not\s+supported|service[\s_-]+unavailable|bad[\s_-]+gateway|gateway[\s_-]+timeout|temporarily unavailable|overloaded(?:_error)?\b|connection reset(?:\s+by\s+peer)?|\beconnreset\b|unexpected status \d{3}|(?:http(?:\s+error)?\s+|status(?:\s+code)?[\s:=]+)(?:401|403|429|500|502|503|504|529)\b|\b(?:401\s+unauthorized|403\s+forbidden|429\s+too many requests|500\s+internal server error|502\s+bad gateway|503\s+service unavailable|504\s+gateway timeout|529\s+overloaded)\b|try again (?:at|in) |auth_unavailable|登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|未登录|请重新登录|账号被禁用|账号异常|` + workerContentBlockPattern + `|` + workerHardQuotaZh + `|额度已?(?:用完|耗尽|满)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足|登录二维码已过期|请求频率过高|触发限流|当前(?:网络出口落在了该引擎不支持的)?地区不支持|所在地区不支持)`)

// workerSummaryLeadRe identifies lines in a worker's assistant transcript or
// terminal stop area that are structured CLI/API error outputs rather than
// normal prose or tool stdout discussing status codes or rate limits.
var workerSummaryLeadRe = regexp.MustCompile(`(?i)^(?:api error\b|error(?:\s+from\b|\s*[:：])|fatal\s*[:：]|rpc error\b|grpc error\b|request failed\b|api request failed\b|request\s+blocked\s+due\s+to\b|output\s+blocked\s+by\s+content\s+filtering\s+policy\b|prohibited_content\b|an error occurred\b|upstream stream error\b|stream error\b|server\s+error\s+mid-response\b|exceeded\s+retry\s+limit\b|your\s+input\s+exceeds\b|exceeds?\s+(?:the\s+)?context\s+window\b|context[_\s-]+(?:length|window)[_\s-]+exceeded\b|maximum\s+context\s+length\b|(?:input|prompt)\s+is\s+too\s+long\b|invalidparameter\b|failed_precondition\b|user\s+location\s+is\s+not\s+supported\b|region\s+is\s+not\s+supported\b|unsupported\s+region\b|resource_exhausted\b|unauthenticated\b|permission_denied\b|unavailable\b|service[\s_-]+unavailable\b|bad[\s_-]+gateway\b|gateway[\s_-]+timeout\b|too many requests\b|rate[_\s-]*limit(?:ed|_error|exceeded|\s+exceeded|\s+reached)?\b|endpoint[_\s-]*rpm[_\s-]*exceeded\b|overloaded(?:_error)?\b|connection reset\b|unexpected status\s+\d{3}\b|http(?:\s+error)?\s+(?:400|401|403|404|422|429|500|502|503|504|529)\b|status(?:\s+code)?[\s:=]+(?:400|401|403|404|422|429|500|502|503|504|529)\b|(?:401|403|429|500|502|503|504|529)\s+(?:unauthorized|forbidden|too many requests|internal server error|bad gateway|service unavailable|gateway timeout|overloaded)\b|invalid api key\b|no api key\b|missing api key\b|invalid model\b|unsupported model\b|unknown model\b|model not found\b|has no llm config\b|no provider is configured\b|authentication\s+(?:failed|required|timed?\s*out)\b|not authenticated\b|failed\s+to\s+authenticate\b|could\s+not\s+authenticate\b|not logged in\b|not signed in\b|please sign in\b|welcome to the antigravity cli\b|select login method\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired|failed|required)\b|your\s+(?:login|session|token|oauth\s+token)\s+(?:has\s+)?(?:expired|timed?\s*out|reached\s+its\s+time\s+limit)\b|(?:oauth\s+)?token(?:\s+has)?\s+expired\b|(?:session|credentials?)\s+(?:have\s+|has\s+)?expired\b|(?:oauth|login)\s+error\b|unauthori[sz]ed\b|(?:third[\s-]*party\s+)?quota\s+(?:exceeded|reached|exhausted|limit)\b|insufficient[_\s-]+quota\b|exceeded your\b|usage limit\b|spending limit\b|billing limit\b|rate\s*/\s*usage\s+limit\b|you'?ve hit your\b|you have reached your\b|credit balance\b|insufficient (?:balance|credits?)\b|out of credits?\b|(?:please\s+)?(?:run|type|use)\s+/login\b|/login\s+(?:required|to\s+(?:sign\s+in|log\s*in|authenticate|continue))\b|run\s+['"]?(?:claude\s+auth\s+login|codex\s+login|(?:cursor-)?agent\s+login|pi\s+auth\s+login)['"]?|auth_unavailable\b|failed to (?:call|connect|initialize|stream|send|complete)\b|登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|未登录|请重新登录|账号被禁用|账号异常|触发风控|内容审核|敏感内容|` + workerHardQuotaZh + `|额度已?(?:用完|耗尽|满)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足|登录二维码已过期|请求频率过高|触发限流|当前(?:网络出口落在了该引擎不支持的)?地区不支持|所在地区不支持)`)

// workerNonRetryableRe matches permanent auth, permission, model, precondition,
// context-window, or quota errors that should fail immediately without backoff
// retries. Note: bare "exceeded retry limit" is intentionally NOT matched here
// so HTTP 429 / RPM rate-limit and 5xx variants can route into backoff retry,
// while non-429/5xx variants still fall through to non-retryable failure.
var workerNonRetryableRe = regexp.MustCompile(`(?i)(api error:\s*(?:400|401|403|404|422)\b|unexpected status\s*(?:400|401|403|404|422)\b|(?:http(?:\s+error)?\s+|status(?:\s+code)?[\s:=]+)(?:400|401|403|404|422)\b|\b(?:401\s+unauthorized|403\s+forbidden)\b|exceeds?\s+(?:the\s+)?context\s+window\b|context[_\s-]+(?:length|window)[_\s-]+exceeded\b|maximum\s+context\s+length\b|(?:input|prompt)\s+is\s+too\s+long\b|\binvalidparameter\b|invalid api key|no api key|missing api key|api key is invalid|credentials or api key are invalid|(?:please\s+)?(?:run|type|use)\s+/login\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired|failed|required)\b|authentication\s+timed?\s*out\b|(?:oauth\s+)?token(?:\s+has)?\s+expired\b|(?:your\s+)?(?:login|session|credentials?)\s+(?:have\s+|has\s+)?(?:expired|timed?\s*out|reached\s+its\s+time\s+limit)\b|failed\s+to\s+authenticate\b|could\s+not\s+authenticate\b|run ['"]?(?:claude\s+auth\s+login|codex\s+login|(?:cursor-)?agent\s+login|pi\s+auth\s+login)['"]?|cursor login|not logged in|not signed in|please sign in|select login method|launch the cli without arguments to sign in|not authenticated|authentication required|authentication failed|\bunauthori[sz]ed\b|\bunauthenticated\b|\bpermission_denied\b|auth_unavailable|invalid model|unsupported model|unknown model|model not found|no models? (?:available|configured)|has no llm config\b|no provider is configured\b|invalid_request_error|usage limit|spending limit|billing limit|free trial|hit your( \w+)? limit|reached your( \w+)? limit|quota (?:exceeded|reached|exhausted|limit)|exceeded your( current)? quota|insufficient[_\s-]+quota|daily limit|weekly limit|monthly limit|credit balance|insufficient (?:balance|credits?)|out of credits?|failed to initialize session services|登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|未登录|请重新登录|账号被禁用|账号异常|触发风控|内容审核|` + workerHardQuotaZh + `|额度已?(?:用完|耗尽|满)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足|登录二维码已过期)`)

// workerRateLimitRe matches transient HTTP 429 / RPM / rate-limit errors
// (including RateLimitExceeded and EndpointRPMExceeded) that benefit from
// longer RPM-window backoff retries instead of failing immediately.
var workerRateLimitRe = regexp.MustCompile(`(?i)(?:(?:api error:\s*|unexpected status\s*|http(?:\s+error)?\s+|(?:last\s+)?status(?:\s+code)?[\s:=]+|code[\s:=]+)429\b|\b429\s+too\s+many\s+requests\b|\btoo\s+many\s+requests\b|\brate[_\s-]*limit(?:ed|_error|exceeded|\s+exceeded|\s+reached)?\b|\bendpoint[_\s-]*rpm[_\s-]*exceeded\b|请求频率过高|触发限流)`)

func isWorkerRateLimitError(msg string) bool {
	return workerRateLimitRe.MatchString(strings.TrimSpace(msg))
}

// workerCLIAuthErrRe matches CLI login/session expiry failures so worker error
// triggers give the router and human an explicit re-authentication hint.
var workerCLIAuthErrRe = regexp.MustCompile(`(?i)((?:please\s+)?(?:run|type|use)\s+/login\b|/login\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired|failed|required)\b|authentication\s+timed?\s*out\b|(?:oauth\s+)?token(?:\s+has)?\s+expired\b|(?:your\s+)?(?:login|session|credentials?)\s+(?:have\s+|has\s+)?(?:expired|timed?\s*out|reached\s+its\s+time\s+limit)\b|not logged in|not signed in|please sign in|select login method|signing\s+in\.{0,3}|your\s+browser\s+should\s+open\s+automatically|launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|run\s+['"]?(?:claude\s+auth\s+login|codex\s+login|(?:cursor-)?agent\s+login|pi\s+auth\s+login)['"]?|cursor login|登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|未登录|请重新登录)`)

// workerRegionRestrictedRe matches geographic/region-restricted API rejections
// (e.g. HTTP 400 FAILED_PRECONDITION + "User location is not supported for the
// API use") that commonly occur on transient proxy node drift and deserve one
// short silent retry before surfacing a plain-language notice.
var workerRegionRestrictedRe = regexp.MustCompile(`(?i)(?:user\s+location\s+is\s+not\s+supported(?:\s+for\s+the\s+api\s+use)?|location\s+is\s+not\s+supported|region\s+is\s+not\s+supported|unsupported\s+region|not\s+available\s+in\s+your\s+(?:country|region)|country,\s*region,\s*or\s*territory\s+not\s+supported|location_not_supported|region_restricted|当前网络出口落在了该引擎不支持的地区|当前地区不支持|所在地区不支持)`)

func isRegionRestrictedError(msg string) bool {
	return workerRegionRestrictedRe.MatchString(strings.TrimSpace(msg))
}

func isWorkerCLIAuthError(msg string) bool {
	return workerCLIAuthErrRe.MatchString(strings.TrimSpace(msg))
}

// workerRetryableRe matches transient upstream, overload, rate-limit, and
// transport errors eligible for bounded exponential-backoff retry.
var workerRetryableRe = regexp.MustCompile(`(?i)(api error:\s*(?:429|500|502|503|504|529)\b|unexpected status\s*(?:429|500|502|503|504|529)\b|(?:http(?:\s+error)?\s+|status(?:\s+code)?[\s:=]+)(?:429|500|502|503|504|529)\b|\b(?:429|500|502|503|504|529)\b(?:\s*(?:too many requests|internal server error|bad gateway|service unavailable|gateway timeout|overloaded))?|upstream stream error|stream error|server\s+error\s+mid-response|the\s+response\s+above\s+may\s+be\s+incomplete|api\s+error:\s*server\s+error\b|internal\s+server\s+error|overloaded(?:_error)?\b|rate[_\s-]*limit(?:ed|_error|exceeded|\s+exceeded|\s+reached)?\b|\bendpoint[_\s-]*rpm[_\s-]*exceeded\b|too many requests|service[\s_-]+unavailable|\btemporarily unavailable\b|bad[\s_-]+gateway|gateway[\s_-]+timeout|connection reset(?:\s+by\s+peer)?|\beconnreset\b|broken pipe|unexpected eof|tls handshake timeout|deadline_exceeded|context deadline exceeded|request timed out|请求频率过高|触发限流)`)

// quotaResetHint captures an extracted quota reset duration or clock time from
// a provider error message (e.g. "Resets in 4h 12m" or "Resets at 15:00 UTC").
type quotaResetHint struct {
	Text    string
	IsClock bool // true for wall-clock times ("15:00 UTC"), false for relative durations ("4h 12m")
}

// strongQuotaExhaustedRe matches unambiguous deterministic quota, usage-window,
// billing, or credit exhaustion errors that can never be resolved by short
// backoff retries.
var strongQuotaExhaustedRe = regexp.MustCompile(`(?i)(?:quota\s+(?:reached|exceeded|exhausted|limit)|exceeded\s+your(?:\s+\w+){0,2}\s+quota|\binsufficient[_\s-]+quota\b|usage\s+limit|spending\s+limit|billing\s+limit|(?:daily|weekly|monthly|5[\s-]*hour)\s+limit|free\s+trial(?:\s+(?:ended|expired|limit|quota))?|(?:rate\s*/\s*usage|plan|account|model|third[\s-]*party)\s+(?:quota|limit)\s+(?:reached|exceeded|exhausted)|(?:you'?ve\s+|you\s+have\s+)?(?:hit|reached)\s+your(?:\s+\w+){0,2}\s+limit|credit\s+balance(?:\s+is)?\s+too\s+low|\bcredit\s+balance\b|insufficient\s+(?:balance|credits?)|out\s+of\s+credits?|\bresets?\s+in\s+\d+\s*(?:d|days?|h|hrs?|hours?|m|mins?|minutes?)\b|` + workerHardQuotaZh + `|额度已?(?:用完|耗尽|满|不足|达到上限)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足|积分不足)`)

// genericLimitReachedRe catches generic "limit reached" messages (e.g.
// "rate/usage limit reached", "plan limit reached") while transientRateBurstRe
// excludes short per-second/per-minute RPM/TPM burst limits that are still
// eligible for short backoff retry.
var (
	genericLimitReachedRe = regexp.MustCompile(`(?i)\blimit\s+reached\b`)
	transientRateBurstRe  = regexp.MustCompile(`(?i)(?:requests?\s+per\s+(?:min(?:ute)?|sec(?:ond)?)|tokens?\s+per\s+(?:min(?:ute)?|sec(?:ond)?)|\b(?:rpm|tpm|qps)\b|try\s+again\s+in\s+\d+\s*s(?:ec(?:ond)?s?)?\b)`)
	quotaResetInRe        = regexp.MustCompile(`(?i)\bresets?\s+in\s+(\d+\s*(?:d|days?|h|hrs?|hours?|m|mins?|minutes?)(?:\s*,?\s*(?:and\s+)?\d+\s*(?:h|hrs?|hours?|m|mins?|minutes?|s|secs?|seconds?))?)`)
	quotaResetAtRe        = regexp.MustCompile(`(?i)\bresets?\s+(?:at\s+)?(\d{1,2}(?::\d{2})?\s*(?:am|pm)(?:\s+[A-Z]{2,5})?|\d{1,2}:\d{2}(?:\s+[A-Z]{2,5})?)`)
	quotaResetZhInRe      = regexp.MustCompile(`(?:预计|将在)?\s*(\d+\s*(?:天|小时|分钟)(?:\s*\d+\s*(?:小时|分钟))?)\s*后重置`)
)

// isQuotaExhaustedError reports whether msg represents a deterministic quota,
// usage-window, or credit exhaustion failure (as opposed to transient 5xx,
// transport, overload, or short per-minute rate-limit bursts).
func isQuotaExhaustedError(msg string) bool {
	s := strings.TrimSpace(msg)
	if s == "" {
		return false
	}
	if hardQuotaLineMatches(s) {
		return true
	}
	if genericLimitReachedRe.MatchString(s) && !transientRateBurstRe.MatchString(s) && !workerHardQuotaNegEnRe.MatchString(s) {
		return true
	}
	return false
}

// extractQuotaResetHint parses a concise reset window or clock time from a
// provider quota-exhausted message (e.g. "Resets in 4h 12m" -> "4h 12m").
func extractQuotaResetHint(msg string) quotaResetHint {
	s := strings.TrimSpace(msg)
	if s == "" {
		return quotaResetHint{}
	}
	if m := quotaResetInRe.FindStringSubmatch(s); len(m) > 1 {
		v := strings.TrimSpace(strings.Join(strings.Fields(m[1]), " "))
		v = strings.TrimRight(v, ".,;。；")
		if v != "" {
			return quotaResetHint{Text: clip(v, 36), IsClock: false}
		}
	}
	if m := quotaResetZhInRe.FindStringSubmatch(s); len(m) > 1 {
		v := strings.TrimSpace(strings.Join(strings.Fields(m[1]), " "))
		if v != "" {
			return quotaResetHint{Text: clip(v, 36), IsClock: false}
		}
	}
	if m := quotaResetAtRe.FindStringSubmatch(s); len(m) > 1 {
		v := strings.TrimSpace(strings.Join(strings.Fields(m[1]), " "))
		v = strings.TrimRight(v, ".,;。；")
		if v != "" {
			return quotaResetHint{Text: clip(v, 36), IsClock: true}
		}
	}
	return quotaResetHint{}
}

// classifyRouterQuotaError distinguishes deterministic quota exhaustion (which
// should skip backoff retries immediately) from transient network/5xx/rate
// jitter, and extracts any reset-time hint present in the error message.
func classifyRouterQuotaError(msg string) (bool, quotaResetHint) {
	if !isQuotaExhaustedError(msg) {
		return false, quotaResetHint{}
	}
	return true, extractQuotaResetHint(msg)
}

// workerHardQuotaRule is the confirmation key used to gate a hard-quota
// terminal abort through the same short re-scan window as CLI auth walls, so a
// quota line that scrolls past within one tick never kills a live worker.
const workerHardQuotaRule = "hard-quota"

var (
	// workerCLIRetryLoopRe matches an explicit CLI retry banner ("Retrying…",
	// "attempt 2/10", "retry in 30s", "正在重试"), not the bare word "retry" that
	// appears in code, diffs, docs, and test logs.
	workerCLIRetryLoopRe = regexp.MustCompile(`(?i)(?:\bretrying\b|\bretry(?:ing)?\s+(?:in|after|attempt)\b|\bretry\s+\d+\s*(?:/|of)\s*\d+\b|\battempt\s+\d+\s*(?:/|of)\s*\d+\b|\bretry\s+in\s+\d+\s*(?:s|sec|seconds?|m|min|minutes?)\b|重试\s*\d+\s*(?:/|of)\s*\d+|正在重试|自动重试|重试中)`)
	// workerHardQuotaContextRe requires explicit error context near the
	// hard-quota phrase so ordinary prose about quotas is not read as a CLI
	// terminal error.
	workerHardQuotaContextRe = regexp.MustCompile(`(?i)(?:429|api\s*error|error\s*[:：]|请求失败|request\s+failed)`)
)

// workerTaskEchoLine reports whether a screen line is just the worker's own task
// brief echoed back by the CLI (for example a prompt that literally mentions
// "usage limit" or "retry"), so a brief about quota detection never aborts its
// own worker.
func workerTaskEchoLine(line, task string) bool {
	line = strings.TrimSpace(trimWorkerErrorLine(line))
	task = strings.TrimSpace(task)
	if line == "" || task == "" {
		return false
	}
	normLine := normalizeSpanText(line)
	if len([]rune(normLine)) < 8 {
		return false
	}
	normTask := normalizeSpanText(task)
	if normTask == "" {
		return false
	}
	return strings.Contains(normTask, normLine)
}

// detectWorkerHardQuotaScreen scans the bottom active tail of a terminal screen
// snapshot for a deterministic hard-quota exhaustion error (e.g. HTTP 429 plus
// "已达到 模型套餐 用量上限", "insufficient_quota", or "Individual quota
// reached") while the CLI is stuck in its own retry loop, which can never
// succeed. It returns the matched error line; transient per-minute RPM bursts
// are left to the normal backoff path.
//
// To avoid killing a live worker whose screen merely contains code, diffs,
// detector source, test logs, or the worker's own brief, it:
//   - only inspects the tail after the last normal assistant reply (a past
//     turn's quota banner never leaks into a recovered turn);
//   - reuses scanWorkerScreenLines and drops tool output, tool JSON, code/diff
//     lines, detector/grep source, and task-echo lines;
//   - requires an explicit CLI retry banner in the same bottom window as the
//     hard-quota line.
func detectWorkerHardQuotaScreen(screen, task string) (string, bool) {
	text := strings.ReplaceAll(screen, "\r\n", "\n")
	infos := stitchExplicitErrorBanners(scanWorkerScreenLines(strings.Split(text, "\n")))

	// Bottom active tail: start after the last normal assistant reply.
	start := 0
	for i, info := range infos {
		if info.isTool {
			continue
		}
		t := trimWorkerErrorLine(info.trimmed)
		if (strings.HasPrefix(info.trimmed, "⏺") || strings.HasPrefix(info.trimmed, "●")) && !workerQuotaRe.MatchString(t) {
			start = i + 1
		}
	}
	tail := infos[start:]
	if len(tail) == 0 {
		return "", false
	}
	if len(tail) > 16 {
		tail = tail[len(tail)-16:]
	}

	filtered := make([]screenLineInfo, 0, len(tail))
	for _, info := range tail {
		t := info.trimmed
		if info.isTool || isToolOutputLine(t) || looksLikeToolJSONLine(t) ||
			isCodeOrDiffLine(t) || isDetectorSourceOrGrepLine(t) {
			continue
		}
		if workerTaskEchoLine(t, task) {
			continue
		}
		filtered = append(filtered, info)
	}
	if len(filtered) == 0 {
		return "", false
	}

	for i, info := range filtered {
		line := trimWorkerErrorLine(info.trimmed)
		if line == "" || !hardQuotaLineMatches(line) {
			continue
		}
		lo, hi := i-2, i+2
		if lo < 0 {
			lo = 0
		}
		if hi >= len(filtered) {
			hi = len(filtered) - 1
		}
		parts := make([]string, 0, hi-lo+1)
		for _, w := range filtered[lo : hi+1] {
			parts = append(parts, w.trimmed)
		}
		window := strings.Join(parts, "\n")
		// The CLI retry banner must sit in the same bottom window as the quota
		// line: a retry banner elsewhere on screen does not prove this quota
		// failure is what the CLI keeps retrying.
		if !workerCLIRetryLoopRe.MatchString(window) {
			continue
		}
		if transientRateBurstRe.MatchString(window) || !workerHardQuotaContextRe.MatchString(window) {
			continue
		}
		return clip(line, 200), true
	}
	return "", false
}

// formatWorkerHardQuotaTrigger builds the router-facing terminal error for a
// worker aborted on hard quota exhaustion. It carries the provider's own error
// line (with any reset hint) and tells the router to move the job to another
// engine instead of retrying this one.
func formatWorkerHardQuotaTrigger(workerName, kind, msg string) string {
	spec := cliAuthSpecFor(kind)
	resetNote := ""
	if reset := extractQuotaResetHint(msg); reset.Text != "" {
		resetNote = " (resets " + reset.Text + ")"
	}
	return fmt.Sprintf(
		"worker %s stopped on a hard quota-exhausted 429 from its agent (kind=%s; %s; retrying can never succeed%s):\n%s\n"+
			"Hand the job to another available engine right away (spawn a fresh worker with this brief and what this one got done) and tell the human in one line that %s has run out of quota.",
		workerName, spec.WebKind, spec.DisplayName, resetNote, clip(msg, 400), spec.DisplayName,
	)
}

// workerToolCallHeaderRe matches TUI tool-invocation headers (e.g. Codex
// "• Ran <cmd>" / "• Called <tool>", Claude "⏺ Bash(...)" / "⏺ Read(...)",
// and checkmark-prefixed tool blocks such as "✓ Bash: <cmd>" / "✓ Command: <cmd>")
// so their stdout/stderr and hard-wrapped lines are never misclassified as fatal
// agent API crashes or CLI sign-in walls.
var (
	workerCheckmarkToolHeaderRe = regexp.MustCompile(`^(?:[✓✔✗✘✖]\s+(?:Bash|Command|Run\s+command|Shell|Exec|Terminal|Read|ReadFile|Write|WriteFile|Edit|EditFile|MultiEdit|Patch|Grep|Ripgrep|Glob|Search|Find|List|LS|Fetch|WebFetch|WebSearch|MCP|Tool|Agent|Subagent)\s*[:(]|[✓✔]\s+[A-Za-z][A-Za-z0-9_.-]*\()`)
	workerToolCallHeaderRe      = regexp.MustCompile(`^(?:[•●⏺]\s+[A-Za-z][A-Za-z0-9_.-]*\(|•\s+(?:Ran|Called|Explored|Edited|Created|Deleted|Wrote|Read|Searched|Listed)\b|[✓✔✗✘✖]\s+(?:Bash|Command|Run\s+command|Shell|Exec|Terminal|Read|ReadFile|Write|WriteFile|Edit|EditFile|MultiEdit|Patch|Grep|Ripgrep|Glob|Search|Find|List|LS|Fetch|WebFetch|WebSearch|MCP|Tool|Agent|Subagent)\s*[:(]|[✓✔]\s+[A-Za-z][A-Za-z0-9_.-]*\()`)
)

var workerToolJSONFieldRe = regexp.MustCompile(`^"[^"]+"\s*:`)

const workerLineTrimCutset = "⎿⏺●•✗✘⚠■>❯ "

func trimWorkerErrorLine(s string) string {
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(s), workerLineTrimCutset))
}

// isToolOutputLine reports whether a terminal line carries a box-drawing tree
// connector used by CLI TUIs to indent tool stdout/stderr (e.g. Codex "└ {...}"
// or "│ ..."). Claude's "⎿" is handled separately via tool-block tracking and
// structured error-lead matching because Claude also uses "⎿" for its own API
// errors.
func isToolOutputLine(line string) bool {
	t := strings.TrimSpace(line)
	for _, p := range []string{"└", "├", "╰", "│", "┃"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

func stripToolOutputPrefix(s string) string {
	t := strings.TrimSpace(s)
	for {
		trimmed := t
		for _, p := range []string{"└", "├", "╰", "│", "┃", "⎿"} {
			if strings.HasPrefix(trimmed, p) {
				trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, p))
			}
		}
		if trimmed == t {
			return t
		}
		t = trimmed
	}
}

// looksLikeToolJSONLine reports whether a line looks like a JSON payload or
// JSON object field printed by a tool invocation rather than a top-level model
// CLI error banner.
func looksLikeToolJSONLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
		return true
	}
	return workerToolJSONFieldRe.MatchString(t)
}

func isToolCallHeaderLine(line string) bool {
	return workerToolCallHeaderRe.MatchString(strings.TrimSpace(line))
}

func hasExplicitErrorPrefix(line string) bool {
	t := strings.TrimSpace(line)
	for _, p := range []string{"⚠", "■", "✗", "✘"} {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// extractCodexJSONError parses a structured API JSON error payload emitted
// directly by a CLI error banner or rollout event (for example
// `{"error":{"code":"InvalidParameter","message":"Your input exceeds the context window..."}}`).
func extractCodexJSONError(s string) (string, bool) {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "{") {
		return "", false
	}
	var env struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal([]byte(t), &env) != nil || len(env.Error) == 0 {
		return "", false
	}
	var errStr string
	if json.Unmarshal(env.Error, &errStr) == nil {
		errStr = strings.TrimSpace(errStr)
		return errStr, errStr != ""
	}
	var errObj struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Type    string `json:"type"`
	}
	if json.Unmarshal(env.Error, &errObj) != nil {
		return "", false
	}
	code := strings.TrimSpace(errObj.Code)
	msg := strings.TrimSpace(errObj.Message)
	typ := strings.TrimSpace(errObj.Type)
	if code != "" && msg != "" && !strings.Contains(strings.ToLower(msg), strings.ToLower(code)) {
		return code + ": " + msg, true
	}
	out := firstNonEmpty(msg, code, typ)
	return out, out != ""
}

// normalizeWorkerErrorCandidate extracts a clean error message from a terminal
// or transcript line while rejecting unprefixed tool JSON stdout. Explicit CLI
// error banners (`■`/`⚠`) carrying structured `{"error":...}` payloads are
// decoded rather than dropped as tool JSON.
func normalizeWorkerErrorCandidate(rawTrimmed string) (string, bool) {
	clean := trimWorkerErrorLine(rawTrimmed)
	if clean == "" {
		return "", false
	}
	if hasExplicitErrorPrefix(rawTrimmed) && strings.HasPrefix(clean, "{") {
		if extracted, ok := extractCodexJSONError(clean); ok {
			return extracted, true
		}
		if workerQuotaRe.MatchString(clean) {
			return clean, true
		}
		return "", false
	}
	if looksLikeToolJSONLine(clean) {
		return "", false
	}
	return clean, false
}

var codexFooterStopRe = regexp.MustCompile(`(?i)^\s*(?:[❯›>](?:\s|$)|\?\s*for shortcuts\b|.*%\s+left\b|.*shift\+tab\s+to\s+cycle\b|.*ask\s+codex\s+to\s+do\s+anything\b)`)

// stitchExplicitErrorBanners rejoins hard-wrapped continuation lines beneath an
// explicit `■ ` CLI error banner (for example a wrapped JSON error payload or
// wrapped `■ exceeded retry limit, last status: 429 Too Many Requests` line)
// without absorbing prompts, tool blocks, assistant bullets, or status footers.
func stitchExplicitErrorBanners(lines []screenLineInfo) []screenLineInfo {
	if len(lines) < 2 {
		return lines
	}
	out := make([]screenLineInfo, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		cur := lines[i]
		if cur.isTool || !strings.HasPrefix(cur.trimmed, "■") {
			out = append(out, cur)
			continue
		}
		joined := cur.trimmed
		body := trimWorkerErrorLine(joined)
		isJSON := strings.HasPrefix(body, "{")
		for steps := 0; steps < 6 && i+1 < len(lines); steps++ {
			if isJSON {
				if _, ok := extractCodexJSONError(trimWorkerErrorLine(joined)); ok {
					break
				}
				if strings.Count(joined, "{") > 0 && strings.Count(joined, "}") >= strings.Count(joined, "{") {
					break
				}
			} else if workerQuotaRe.MatchString(trimWorkerErrorLine(joined)) &&
				!strings.HasSuffix(joined, ":") && !strings.HasSuffix(joined, ",") &&
				!strings.HasSuffix(joined, "429") && !strings.HasSuffix(strings.ToLower(joined), "too many") {
				break
			}
			next := lines[i+1]
			if next.isTool || isToolOutputLine(next.trimmed) || hasExplicitErrorPrefix(next.trimmed) ||
				strings.HasPrefix(next.trimmed, "•") || strings.HasPrefix(next.trimmed, "●") || strings.HasPrefix(next.trimmed, "⏺") ||
				codexFooterStopRe.MatchString(next.trimmed) {
				break
			}
			sep := " "
			if isJSON && (strings.HasSuffix(joined, `"`) || strings.HasSuffix(joined, ":") || strings.HasSuffix(joined, ",") ||
				strings.HasPrefix(next.trimmed, ",") || strings.HasPrefix(next.trimmed, "}") || strings.HasPrefix(next.trimmed, `"`)) {
				sep = ""
			}
			joined += sep + next.trimmed
			i++
		}
		cur.trimmed = joined
		out = append(out, cur)
	}
	return out
}

type screenLineInfo struct {
	raw            string
	trimmed        string
	isTool         bool
	hadBlankBefore bool
}

func hasUnclosedDelimiters(s string) bool {
	parens, braces, brackets := 0, 0, 0
	var quote rune
	var prev rune
	escaped := false
	for _, r := range s {
		if escaped {
			escaped = false
			prev = r
			continue
		}
		if quote != 0 {
			if r == '\\' && quote != '`' {
				escaped = true
				prev = r
				continue
			}
			if r == quote {
				quote = 0
			}
			prev = r
			continue
		}
		switch r {
		case '"', '`':
			quote = r
		case '\'':
			// Skip English apostrophes inside words (e.g. "don't", "you've").
			if !(prev >= 'a' && prev <= 'z' || prev >= 'A' && prev <= 'Z') {
				quote = r
			}
		case '(':
			parens++
		case ')':
			if parens > 0 {
				parens--
			}
		case '{':
			braces++
		case '}':
			if braces > 0 {
				braces--
			}
		case '[':
			brackets++
		case ']':
			if brackets > 0 {
				brackets--
			}
		}
		prev = r
	}
	return quote != 0 || parens > 0 || braces > 0 || brackets > 0
}

func lineLooksHardWrapped(raw, trimmed string) bool {
	if trimmed == "" {
		return false
	}
	if len([]rune(strings.TrimRight(raw, " \t"))) >= 52 {
		return true
	}
	if hasUnclosedDelimiters(trimmed) {
		return true
	}
	switch trimmed[len(trimmed)-1] {
	case '\\', '|', ',', ':', '=', '/', '-', '(', '{', '[':
		return true
	}
	return false
}

// scanWorkerScreenLines classifies non-empty terminal/transcript lines and
// marks tool-call headers, their indented/tree-connected stdout/stderr, and
// hard-wrapped continuation lines inside tool blocks so autonomous tool output
// during debugging never masquerades as worker crashes or CLI sign-in walls.
func scanWorkerScreenLines(rawLines []string) []screenLineInfo {
	var out []screenLineInfo
	inToolBlock := false
	inCheckmarkTool := false
	sawClaudeResult := false
	blankSeen := false
	prevToolRaw := ""
	prevToolTrimmed := ""
	for _, raw := range rawLines {
		t := strings.TrimSpace(raw)
		if t == "" {
			blankSeen = true
			inToolBlock = false
			inCheckmarkTool = false
			sawClaudeResult = false
			prevToolRaw = ""
			prevToolTrimmed = ""
			continue
		}
		if isToolCallHeaderLine(t) {
			inToolBlock = true
			inCheckmarkTool = workerCheckmarkToolHeaderRe.MatchString(t)
			sawClaudeResult = false
			prevToolRaw = raw
			prevToolTrimmed = t
			out = append(out, screenLineInfo{raw: raw, trimmed: t, isTool: true, hadBlankBefore: blankSeen})
			blankSeen = false
			continue
		}
		if inToolBlock {
			isPrompt := strings.HasPrefix(t, "❯") || strings.HasPrefix(t, ">") || strings.HasPrefix(t, "›")
			isAssistantBullet := strings.HasPrefix(t, "⏺") || strings.HasPrefix(t, "●") || strings.HasPrefix(t, "• ")
			low := strings.ToLower(t)
			isFooter := codexFooterStopRe.MatchString(t) || strings.Contains(low, "esc to interrupt") || strings.Contains(low, "esc to cancel")
			isIndented := raw != strings.TrimLeft(raw, " \t")
			isTreeOrSub := isToolOutputLine(t) || strings.HasPrefix(t, "⎿")
			isSecondClaudeSub := sawClaudeResult && strings.HasPrefix(t, "⎿")
			isWrappedCont := !isIndented && !isTreeOrSub && (inCheckmarkTool || lineLooksHardWrapped(prevToolRaw, prevToolTrimmed))
			if hasExplicitErrorPrefix(t) || isPrompt || isAssistantBullet || isFooter || isSecondClaudeSub || (!isIndented && !isTreeOrSub && !isWrappedCont) {
				inToolBlock = false
				inCheckmarkTool = false
				sawClaudeResult = false
				prevToolRaw = ""
				prevToolTrimmed = ""
			} else {
				if strings.HasPrefix(t, "⎿") {
					sawClaudeResult = true
				}
				prevToolRaw = raw
				prevToolTrimmed = t
				out = append(out, screenLineInfo{raw: raw, trimmed: t, isTool: true, hadBlankBefore: blankSeen})
				blankSeen = false
				continue
			}
		}
		isTree := isToolOutputLine(t)
		if isTree {
			inToolBlock = true
			inCheckmarkTool = false
			sawClaudeResult = false
			prevToolRaw = raw
			prevToolTrimmed = t
		}
		out = append(out, screenLineInfo{raw: raw, trimmed: t, isTool: isTree, hadBlankBefore: blankSeen})
		blankSeen = false
	}
	return out
}

// classifyWorkerAPIError classifies a raw detected API error line as retryable
// (transient 5xx/overload/stream/connection reset, 429/RPM rate-limit with
// longer RPM-window backoff, or region-restricted 400 eligible for a single
// short retry) or non-retryable (400/401/403/404/422/auth/invalid model/quota/
// context window/bare exceeded retry limit without 429 or 5xx/generic
// FAILED_PRECONDITION).
func classifyWorkerAPIError(msg string) workerAPIError {
	clean := clip(trimWorkerErrorLine(msg), 200)
	if clean == "" {
		return workerAPIError{}
	}
	// Region-restricted 400 errors (e.g. FAILED_PRECONDITION + User location is
	// not supported) often stem from transient proxy node drift: retry once
	// silently after a short 2.5s backoff before failing cleanly.
	if isRegionRestrictedError(clean) {
		return workerAPIError{Message: clean, Retryable: true, Region: true}
	}
	// Deterministic content moderation / safety / copyright-recitation blocks
	// reproduce 100% on the same prefix and must never consume backoff retries.
	if isWorkerContentBlockedError(clean) {
		return workerAPIError{Message: clean, Retryable: false, ContentBlocked: true}
	}
	// Permanent auth/model/quota/context failures never benefit from backoff retries.
	if workerNonRetryableRe.MatchString(clean) || isQuotaExhaustedError(clean) {
		return workerAPIError{Message: clean, Retryable: false}
	}
	// Transient HTTP 429 / RPM rate-limit errors (including CLI "exceeded retry
	// limit, last status: 429 Too Many Requests" exits without Retry-After) use
	// longer RPM-window backoff retries to preserve worker context.
	if isWorkerRateLimitError(clean) {
		return workerAPIError{Message: clean, Retryable: true, RateLimit: true}
	}
	// Explicit transient HTTP 5xx, overload, stream, or connection resets.
	if workerRetryableRe.MatchString(clean) {
		return workerAPIError{Message: clean, Retryable: true}
	}
	// Other matched API errors (e.g. generic FAILED_PRECONDITION, bare
	// "exceeded retry limit" without 429/5xx context, RESOURCE_EXHAUSTED
	// without rate-limit/429 context, generic API Error) fail immediately so the
	// router can intervene instead of stalling.
	return workerAPIError{Message: clean, Retryable: false}
}

// workerSummaryError checks whether a worker's last assistant transcript output
// itself represents a model API error (for example an ERROR_MESSAGE entry
// prefixed with "⚠ " or a standalone "API Error: 502 ..." response). Normal
// work prose that merely discusses error codes or rate limits returns "".
func workerSummaryError(summary string) string {
	raw := strings.TrimSpace(summary)
	if raw == "" || raw == "(no output captured)" || raw == "(no new output captured for this turn)" {
		return ""
	}
	rawLines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	// When lastAssistant falls back to raw terminal screen lines, anchor after
	// any automatic retry prompt so an earlier turn's error never poisons a
	// recovered turn.
	anchor := 0
	for i, l := range rawLines {
		if strings.Contains(l, workerRetryMark) {
			anchor = i + 1
		}
	}
	nonEmpty := stitchExplicitErrorBanners(scanWorkerScreenLines(rawLines[anchor:]))
	if len(nonEmpty) == 0 {
		return ""
	}
	// If the raw fallback contains a normal (non-error, non-tool) assistant
	// reply line marked with a CLI response bullet (e.g. "⏺ All tests passed"),
	// only inspect lines after it so an error from an earlier turn cannot
	// overshadow recovery.
	scanStart := 0
	for i := len(nonEmpty) - 1; i >= 0; i-- {
		line := nonEmpty[i]
		if line.isTool {
			continue
		}
		if (strings.HasPrefix(line.trimmed, "⏺") || strings.HasPrefix(line.trimmed, "●")) && !workerQuotaRe.MatchString(trimWorkerErrorLine(line.trimmed)) {
			scanStart = i + 1
			break
		}
	}
	tail := nonEmpty[scanStart:]
	if len(tail) == 0 {
		return ""
	}
	// Transcript adapters (agy ERROR_MESSAGE, ACP error, Codex error) prefix error
	// entries with "⚠ " or "■ "; any API error pattern or structured JSON error
	// payload inside such an entry is authoritative.
	if !tail[0].isTool && hasExplicitErrorPrefix(tail[0].trimmed) {
		headTrim, fromExplicitJSON := normalizeWorkerErrorCandidate(tail[0].trimmed)
		if headTrim != "" {
			if fromExplicitJSON {
				return clip(headTrim, 200)
			}
			parts := make([]string, 0, len(tail))
			for _, it := range tail {
				if !it.isTool {
					parts = append(parts, it.trimmed)
				}
			}
			joined := trimWorkerErrorLine(strings.Join(parts, " "))
			if workerQuotaRe.MatchString(joined) {
				return clip(headTrim, 200)
			}
		}
	}
	// Inspect the trailing lines of the assistant output: if the turn ended with
	// a structured CLI/API error line, catch it without false-positiving on
	// narrative work summaries or tool JSON output.
	start := 0
	if len(tail) > 8 {
		start = len(tail) - 8
	}
	for i := start; i < len(tail); i++ {
		line := tail[i]
		if line.isTool || isToolOutputLine(line.trimmed) {
			continue
		}
		trimmed, fromExplicitJSON := normalizeWorkerErrorCandidate(line.trimmed)
		if trimmed == "" {
			continue
		}
		if !fromExplicitJSON && !workerQuotaRe.MatchString(trimmed) {
			continue
		}
		if fromExplicitJSON || hasExplicitErrorPrefix(line.trimmed) || workerSummaryLeadRe.MatchString(trimmed) {
			return clip(trimmed, 200)
		}
	}
	return ""
}

// agentStopLine scans the bottom of a worker's terminal after a turn for an
// agent/API stop error, anchoring after any retry prompt and ignoring tool-call
// output lines, JSON tool payloads, and lines belonging to a normal assistant
// response.
func agentStopLine(screen, summary string) string {
	rawLines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	// Anchor after the latest retry prompt so a previous turn's error never
	// leaks into a successful retry turn.
	anchor := 0
	for i, l := range rawLines {
		if strings.Contains(l, workerRetryMark) {
			anchor = i + 1
		}
	}
	tail := stitchExplicitErrorBanners(scanWorkerScreenLines(rawLines[anchor:]))
	if len(tail) > 16 {
		tail = tail[len(tail)-16:]
	}
	summaryIsErr := workerSummaryError(summary) != ""
	// When summary is a normal assistant response and appears on screen, only
	// scan lines strictly after it so earlier tool/error lines don't overshadow
	// a clean reply (while still catching an error printed right after partial
	// assistant output, e.g. "⏺ 正在读文件\n⎿ You've hit your usage limit").
	scanStart := 0
	if !summaryIsErr {
		if normSum := lastNonEmptyLine(summary); len([]rune(normSum)) >= 4 {
			cleanSum := trimWorkerErrorLine(normSum)
			for i := len(tail) - 1; i >= 0; i-- {
				cleanLine := trimWorkerErrorLine(tail[i].trimmed)
				if cleanLine != "" && (cleanLine == cleanSum || strings.Contains(cleanLine, cleanSum) || (len([]rune(cleanLine)) >= 8 && strings.Contains(summary, cleanLine))) {
					scanStart = i + 1
					break
				}
			}
		}
	}
	for _, l := range tail[scanStart:] {
		if l.isTool || isToolOutputLine(l.trimmed) {
			continue
		}
		clean, fromExplicitJSON := normalizeWorkerErrorCandidate(l.trimmed)
		if clean == "" {
			continue
		}
		if !fromExplicitJSON && !workerQuotaRe.MatchString(clean) {
			continue
		}
		if !fromExplicitJSON && !hasExplicitErrorPrefix(l.trimmed) && !workerSummaryLeadRe.MatchString(clean) {
			continue
		}
		if !summaryIsErr && !hasExplicitErrorPrefix(l.trimmed) && strings.Contains(summary, clean) {
			continue
		}
		return clip(clean, 200)
	}
	return ""
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return ""
}

// detectCLIAuthWallAfterSummary checks the post-retry, post-summary tail of a
// worker terminal screen for an interactive CLI sign-in wall or OAuth wait so
// multi-line login prompts never slip past agentStopLine into "done".
func detectCLIAuthWallAfterSummary(screen, summary string) (cliAuthWall, bool) {
	return detectCLIAuthWallAfterSummaryEx(screen, summary, cliAuthDetectOptions{})
}

func detectCLIAuthWallAfterSummaryEx(screen, summary string, opts cliAuthDetectOptions) (cliAuthWall, bool) {
	rawLines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	anchor := 0
	for i, l := range rawLines {
		if strings.Contains(l, workerRetryMark) {
			anchor = i + 1
		}
	}
	lines := rawLines[anchor:]
	summaryIsErr := workerSummaryError(summary) != ""
	if !summaryIsErr {
		if normSum := lastNonEmptyLine(summary); len([]rune(normSum)) >= 4 {
			cleanSum := trimWorkerErrorLine(normSum)
			for i := len(lines) - 1; i >= 0; i-- {
				cleanLine := trimWorkerErrorLine(strings.TrimSpace(lines[i]))
				if cleanLine != "" && (cleanLine == cleanSum || strings.Contains(cleanLine, cleanSum) || (len([]rune(cleanLine)) >= 8 && strings.Contains(summary, cleanLine))) {
					lines = lines[i+1:]
					break
				}
			}
		}
	}
	if len(lines) == 0 {
		return cliAuthWall{}, false
	}
	return detectCLIAuthWallEx(strings.Join(lines, "\n"), opts)
}

// workerAgentError reads the bottom of a worker's terminal after a turn:
// what its agent printed when it gave up, or "".
func (sp *Super) workerAgentError(ctx context.Context, w *Worker, summary string) (string, bool) {
	if w.PaneID == "" || sp.s == nil || sp.s.herdr == nil {
		return "", false
	}
	rr, err := sp.s.herdr.Read(ctx, w.PaneID, "recent_unwrapped", "text", 40)
	if err != nil {
		return "", false
	}
	if msg := agentStopLine(rr.Text, summary); msg != "" {
		return msg, false
	}
	if wall, ok := detectCLIAuthWallAfterSummaryEx(rr.Text, summary, sp.workerAuthDetectOptions(w)); ok {
		return wall.Reason, true
	}
	return "", false
}

// detectWorkerAPIError inspects both the worker's last assistant transcript
// output and the bottom of its terminal screen to catch model API errors and
// CLI authentication walls, classifying whether backoff retry is appropriate.
func (sp *Super) detectWorkerAPIError(ctx context.Context, w *Worker, summary string) workerAPIError {
	if msg := workerSummaryError(summary); msg != "" {
		return sp.enrichWorkerAPIError(w, classifyWorkerAPIError(msg))
	}
	if wall, ok := detectCLIAuthWallEx(summary, sp.workerAuthDetectOptions(w)); ok {
		return workerAPIError{Message: clip(trimWorkerErrorLine(wall.Reason), 200), Retryable: false}
	}
	if msg, isAuthWall := sp.workerAgentError(ctx, w, summary); msg != "" {
		if isAuthWall {
			return workerAPIError{Message: clip(trimWorkerErrorLine(msg), 200), Retryable: false}
		}
		return sp.enrichWorkerAPIError(w, classifyWorkerAPIError(msg))
	}
	return workerAPIError{}
}

func screenHasResendPrompt(screen string) bool {
	for _, l := range bottomNonEmptyLines(screen, 8) {
		if workerResendPromptRe.MatchString(l) {
			return true
		}
	}
	return false
}

// staleScreenAPIErrorLine inspects the bottom active tail of an already-idle
// terminal screen for an API error banner, ignoring earlier turns (before
// workerRetryMark or the last normal assistant reply bullet), tool output,
// code/diff lines, user prompt lines, and lines echoed from the worker's task.
func staleScreenAPIErrorLine(screen, task string) string {
	rawLines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	anchor := 0
	for i, l := range rawLines {
		if strings.Contains(l, workerRetryMark) {
			anchor = i + 1
		}
	}
	infos := stitchExplicitErrorBanners(scanWorkerScreenLines(rawLines[anchor:]))
	if len(infos) == 0 {
		return ""
	}
	scanStart := 0
	for i := len(infos) - 1; i >= 0; i-- {
		info := infos[i]
		if info.isTool {
			continue
		}
		t := trimWorkerErrorLine(info.trimmed)
		if (strings.HasPrefix(info.trimmed, "⏺") || strings.HasPrefix(info.trimmed, "●")) && !workerQuotaRe.MatchString(t) {
			scanStart = i + 1
			break
		}
	}
	tail := infos[scanStart:]
	if len(tail) > 16 {
		tail = tail[len(tail)-16:]
	}
	var filtered []string
	for _, info := range tail {
		t := info.trimmed
		if info.isTool || isToolOutputLine(t) || looksLikeToolJSONLine(t) ||
			isCodeOrDiffLine(t) || isDetectorSourceOrGrepLine(t) {
			continue
		}
		if strings.HasPrefix(t, "❯") || strings.HasPrefix(t, "›") || strings.HasPrefix(t, ">") {
			continue
		}
		if workerTaskEchoLine(t, task) {
			continue
		}
		filtered = append(filtered, info.raw)
	}
	if len(filtered) == 0 {
		return ""
	}
	return agentStopLine(strings.Join(filtered, "\n"), "")
}

func (sp *Super) localWorkerTailAPIError(w *Worker) (workerAPIError, bool) {
	if sp == nil || w == nil || sp.s == nil {
		return workerAPIError{}, false
	}
	paneID := strings.TrimSpace(w.PaneID)
	localPane, machine := split(paneID)
	if machine != "" {
		return workerAPIError{}, false
	}
	sp.mu.Lock()
	base := sp.workerBaseline[w.Name]
	turnAt := sp.workerTurnAt[w.Name]
	retrySentAt := sp.workerRetrySentAt[w.Name]
	kind, sess, cwd, name := w.Kind, w.Session, w.Cwd, w.Name
	sp.mu.Unlock()

	detail := agentDetail{}
	if kind != "" {
		k := kind
		detail.Agent = &k
	}
	if name != "" {
		nm := name
		detail.Name = &nm
	}
	if cwd != "" {
		c := cwd
		detail.Cwd = &c
	}
	if sess != "" {
		detail.Session = &struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
		}{Kind: "id", Value: sess}
	}

	var errMsg, trPath, trFormat string
	func() {
		sp.transcriptsMu.Lock()
		defer sp.transcriptsMu.Unlock()
		if sp.transcripts == nil {
			sp.transcripts = map[string]*transcript{}
		}
		tr := sp.s.transcriptFor(name, localPane, detail, sp.transcripts)
		if tr == nil {
			return
		}
		if tr.offset == 0 {
			if fi, err := os.Stat(tr.path); err == nil && fi.Size() > 1<<20 {
				tr.openTail()
			} else {
				tr.update()
			}
		} else {
			tr.update()
		}
		msgs := tr.view()
		if len(msgs) == 0 {
			return
		}
		last := msgs[len(msgs)-1]
		if last == nil || last.Kind != "assistant" {
			return
		}
		if base.active() {
			if _, _, _, fresh := selectAssistantAfterBaseline(msgs, base); !fresh {
				return
			}
		}
		if !retrySentAt.IsZero() && last.StartedAt > 0 && last.StartedAt < retrySentAt.UnixMilli()-1000 {
			return
		}
		if !turnAt.IsZero() && last.StartedAt > 0 && last.StartedAt < turnAt.UnixMilli()-1000 {
			return
		}
		errMsg = workerSummaryError(last.Text)
		if errMsg == "" && last.Error {
			errMsg = clip(strings.TrimSpace(last.Text), 200)
		}
		trPath, trFormat = tr.path, tr.format
	}()
	if errMsg == "" {
		return workerAPIError{}, false
	}
	info := classifyWorkerAPIError(errMsg)
	if info.Message == "" {
		return workerAPIError{}, false
	}
	hintPath := ""
	if trFormat == "claude" {
		hintPath = trPath
	}
	return sp.enrichWorkerAPIErrorWithPath(w, info, hintPath), true
}

// detectWorkerStaleAPIError detects a worker that herdr still reports as
// "working" even though its live terminal screen is idle on a model API error
// or resend prompt (zero extra I/O while the screen shows active working cues).
func (sp *Super) detectWorkerStaleAPIError(ctx context.Context, w *Worker, screen, terminalTitle string) (workerAPIError, bool) {
	if sp == nil || w == nil || strings.TrimSpace(screen) == "" {
		return workerAPIError{}, false
	}
	if screenLooksActivelyWorking(screen) || screenAsks(screen) || hasBackground(screen) || !screenLooksIdle(screen) {
		return workerAPIError{}, false
	}
	hasResend := screenHasResendPrompt(screen)
	if msg := staleScreenAPIErrorLine(screen, w.Task); msg != "" {
		if info := sp.enrichWorkerAPIError(w, classifyWorkerAPIError(msg)); info.Message != "" {
			return info, true
		}
	}
	if (hasResend || hasWorkingSpinnerTitle(terminalTitle)) && w.PaneID != "" && sp.s != nil && sp.s.herdr != nil {
		if rr, err := sp.s.herdr.Read(ctx, w.PaneID, "recent_unwrapped", "text", 40); err == nil {
			if msg := staleScreenAPIErrorLine(rr.Text, w.Task); msg != "" {
				if info := sp.enrichWorkerAPIError(w, classifyWorkerAPIError(msg)); info.Message != "" {
					return info, true
				}
			}
		}
	}
	if info, ok := sp.localWorkerTailAPIError(w); ok {
		return info, true
	}
	if hasResend {
		return sp.enrichWorkerAPIError(w, workerAPIError{
			Message:   workerResendFallbackErrorText,
			Retryable: true,
		}), true
	}
	return workerAPIError{}, false
}

func (sp *Super) workerStalePane(paneOrName string) (string, bool) {
	if sp == nil || paneOrName == "" {
		return "", false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil || len(sp.workerStaleWorking) == 0 {
		return "", false
	}
	if w := sp.st.Workers[paneOrName]; w != nil && !w.Ended {
		if mark, ok := sp.workerStaleWorking[w.Name]; ok && (mark.paneID == "" || w.PaneID == "" || mark.paneID == w.PaneID) {
			pane := firstNonEmpty(mark.paneID, w.PaneID)
			return pane, pane != ""
		}
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended {
			continue
		}
		if w.PaneID == paneOrName {
			if mark, ok := sp.workerStaleWorking[w.Name]; ok && (mark.paneID == "" || mark.paneID == w.PaneID) {
				pane := firstNonEmpty(mark.paneID, w.PaneID)
				return pane, pane != ""
			}
			break
		}
	}
	return "", false
}

// handleWorkerStaleWorkingErrorLocked records the stale-working override mark
// for w and delegates to handleWorkerAPIErrorLocked for bounded backoff retry
// or terminal error transition + router notification. Caller holds sp.mu.
func (sp *Super) handleWorkerStaleWorkingErrorLocked(w *Worker, paneID string, errInfo workerAPIError, screenHash string, now time.Time) {
	if w == nil || errInfo.Message == "" {
		return
	}
	sp.initWorkerRetryMapsLocked()
	if paneID == "" {
		paneID = w.PaneID
	}
	sp.workerStaleWorking[w.Name] = workerStaleWorkingMark{
		paneID:  paneID,
		since:   now,
		hash:    screenHash,
		lastErr: errInfo.Message,
	}
	delete(sp.workerWatchdog, w.Name)
	delete(sp.lastScreen, w.Name)
	delete(sp.workerReportState, w.Name)
	sp.handleWorkerAPIErrorLocked(w, errInfo, errInfo.Message)
}

func (sp *Super) retryWaits() []time.Duration {
	if sp != nil && len(sp.workerRetryWaits) > 0 {
		return sp.workerRetryWaits
	}
	return workerRetryWait
}

func (sp *Super) rateLimitRetryWaits() []time.Duration {
	if sp != nil && len(sp.workerRateLimitRetryWaits) > 0 {
		return sp.workerRateLimitRetryWaits
	}
	return workerRateLimitRetryWait
}

func (sp *Super) regionRetryWaits() []time.Duration {
	if sp != nil && len(sp.workerRegionRetryWaits) > 0 {
		return sp.workerRegionRetryWaits
	}
	return workerRegionRetryWait
}

func (sp *Super) workerRetryWaitsFor(errInfo workerAPIError) []time.Duration {
	if errInfo.Region {
		return sp.regionRetryWaits()
	}
	if errInfo.RateLimit {
		return sp.rateLimitRetryWaits()
	}
	return sp.retryWaits()
}

func (sp *Super) handleWorkerAPIErrorLocked(w *Worker, errInfo workerAPIError, summary string) {
	if w == nil || w.Ended || w.Stopped || errInfo.Message == "" {
		return
	}
	delete(sp.workerBgCheckAt, w.Name)
	delete(sp.workerPendingAck, w.Name)
	delete(sp.workerPromptAt, w.Name)
	delete(sp.workerStartupWarned, w.Name)
	sp.clearWorkerBlockedLocked(w.Name)
	waits := sp.workerRetryWaitsFor(errInfo)
	if errInfo.Retryable && !sp.st.Settings.Paused && w.RetryCount < len(waits) {
		wait := waits[w.RetryCount]
		w.RetryCount++
		w.LastError = errInfo.Message
		w.IdleSince = nil
		sp.transitionWorkerStatusLocked(w, workerStatusRetrying, workerTransitionAPIErrorRetry)
		sp.scheduleWorkerRetryLocked(w.Name, wait, errInfo.Message)
		sp.changedLocked()
		log.Printf("worker %s: transient API error (%s); scheduling retry %d/%d in %s", w.Name, errInfo.Message, w.RetryCount, len(waits), wait)
		return
	}
	sp.failWorkerAPIErrorLocked(w, errInfo.Message, summary, w.RetryCount)
}

func (sp *Super) fastSettleDelay() time.Duration {
	if sp != nil && sp.workerFastSettleDelay > 0 {
		return sp.workerFastSettleDelay
	}
	return defaultWorkerFastSettleDelay
}

func (sp *Super) bgRecheckInterval() time.Duration {
	if sp != nil && sp.workerBgRecheckInterval > 0 {
		return sp.workerBgRecheckInterval
	}
	return defaultWorkerBgRecheckInterval
}

func (sp *Super) initWorkerRetryMapsLocked() {
	if sp.workerRetryGen == nil {
		sp.workerRetryGen = map[string]uint64{}
	}
	if sp.workerRetryTimers == nil {
		sp.workerRetryTimers = map[string]*time.Timer{}
	}
	if sp.workerRetryInFlight == nil {
		sp.workerRetryInFlight = map[string]bool{}
	}
	if sp.workerRetrySentAt == nil {
		sp.workerRetrySentAt = map[string]time.Time{}
	}
	if sp.workerTurnAt == nil {
		sp.workerTurnAt = map[string]time.Time{}
	}
	if sp.workerPromptAt == nil {
		sp.workerPromptAt = map[string]time.Time{}
	}
	if sp.workerBgCheckAt == nil {
		sp.workerBgCheckAt = map[string]time.Time{}
	}
	if sp.workerBaseline == nil {
		sp.workerBaseline = map[string]workerTurnBaseline{}
	}
	if sp.workerPendingAck == nil {
		sp.workerPendingAck = map[string]pendingWorkerDelivery{}
	}
	if sp.workerReportState == nil {
		sp.workerReportState = map[string]workerReportTrack{}
	}
	if sp.workerStaleWorking == nil {
		sp.workerStaleWorking = map[string]workerStaleWorkingMark{}
	}
}

func (sp *Super) cancelWorkerRetryLocked(name string) {
	if name == "" {
		return
	}
	sp.initWorkerRetryMapsLocked()
	sp.workerRetryGen[name]++
	if t := sp.workerRetryTimers[name]; t != nil {
		t.Stop()
		delete(sp.workerRetryTimers, name)
	}
	delete(sp.workerRetryInFlight, name)
	delete(sp.workerRetrySentAt, name)
}

func (sp *Super) cancelAllWorkerRetries() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for name, t := range sp.workerRetryTimers {
		sp.workerRetryGen[name]++
		if t != nil {
			t.Stop()
		}
		delete(sp.workerRetryTimers, name)
	}
	clear(sp.workerRetryInFlight)
	clear(sp.workerRetrySentAt)
}

func (sp *Super) scheduleWorkerRetryLocked(name string, wait time.Duration, errMsg string) {
	sp.initWorkerRetryMapsLocked()
	sp.workerRetryGen[name]++
	gen := sp.workerRetryGen[name]
	if prev := sp.workerRetryTimers[name]; prev != nil {
		prev.Stop()
	}
	delete(sp.workerRetryInFlight, name)
	delete(sp.workerRetrySentAt, name)
	if wait < 0 {
		wait = 0
	}
	sp.workerRetryTimers[name] = time.AfterFunc(wait, func() {
		sp.runWorkerRetry(name, gen, errMsg)
	})
}

func (sp *Super) runWorkerRetry(name string, gen uint64, errMsg string) {
	sp.mu.Lock()
	if sp.workerRetryGen[name] != gen {
		sp.mu.Unlock()
		return
	}
	delete(sp.workerRetryTimers, name)
	w := sp.st.Workers[name]
	if w == nil || w.Ended || w.Hibernating || w.Status != "retrying" || sp.st.Settings.Paused {
		sp.mu.Unlock()
		return
	}
	sp.workerRetryInFlight[name] = true
	retryAttempt := w.RetryCount
	staleMark, hasStale := sp.workerStaleWorking[name]
	stalePane := ""
	if hasStale && (staleMark.paneID == "" || w.PaneID == "" || staleMark.paneID == w.PaneID) {
		stalePane = firstNonEmpty(staleMark.paneID, w.PaneID)
	}
	sp.mu.Unlock()

	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := sp.s.herdr.Prompt(ctx, name, workerRetryPrompt)
	var directHash string
	if err != nil && stalePane != "" {
		var he *HerdrError
		if errors.As(err, &he) && (isAgentBlockedWorkingErr(he) || he.Code == "agent_not_ready") {
			if res, rerr := sp.s.herdr.Read(ctx, stalePane, "detection", "text", 0); rerr == nil {
				directHash = progressHash(res.Text)
			}
			if derr := sp.s.herdr.PromptPaneDirect(ctx, stalePane, workerRetryPrompt); derr == nil {
				log.Printf("worker %s: auto-retry #%d recovered from stale working on %s via direct dispatch", name, retryAttempt, stalePane)
				err = nil
			} else {
				err = derr
			}
		}
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.workerRetryGen[name] != gen {
		return
	}
	w = sp.st.Workers[name]
	if w == nil || w.Ended || w.Hibernating || w.Status != "retrying" {
		delete(sp.workerRetryInFlight, name)
		return
	}
	if err != nil {
		delete(sp.workerRetryInFlight, name)
		var he *HerdrError
		if errors.As(err, &he) && (he.Code == "agent_blocked" || he.Code == "agent_not_ready") {
			// Let the next tick observe the blocked/starting state instead of
			// falsely failing it.
			return
		}
		log.Printf("worker %s: auto-retry #%d prompt failed: %v", name, retryAttempt, err)
		sp.failWorkerAPIErrorLocked(w, errMsg, "", retryAttempt)
		return
	}
	now := sp.now()
	sp.initWorkerRetryMapsLocked()
	sp.workerRetrySentAt[name] = now
	sp.workerTurnAt[name] = now
	if mark, ok := sp.workerStaleWorking[name]; ok {
		mark.retriedAt = now
		if directHash != "" {
			mark.hash = directHash
		}
		sp.workerStaleWorking[name] = mark
	}
	sp.markWorkerPostReportWorkLocked(name)
	sp.touchWorkerActivityLocked(name, now, true)
	sp.changedLocked()
}

// failWorkerAPIErrorLocked transitions a worker into the explicit "error"
// status, records its clipped last_error (surfaced in the worker drawer,
// sidebar, and inline spawn status), and delivers a router trigger archived in
// the inbox so Collie can take over, switch engines, or summarize for the human
// in plain language — without injecting raw error cards into chat:main.
func (sp *Super) failWorkerAPIErrorLocked(w *Worker, errMsg, summary string, retriesAttempted int) {
	if w == nil || w.Ended || w.Stopped {
		return
	}
	sp.cancelWorkerRetryLocked(w.Name)
	delete(sp.workerBgCheckAt, w.Name)
	delete(sp.workerPendingAck, w.Name)
	delete(sp.workerPromptAt, w.Name)
	delete(sp.workerStartupWarned, w.Name)
	sp.clearWorkerBlockedLocked(w.Name)
	errMsg = clip(strings.TrimSpace(errMsg), 200)
	if errMsg == "" {
		errMsg = "model API error"
	}
	w.LastError = errMsg
	w.IdleSince = nil
	sp.transitionWorkerStatusLocked(w, workerStatusError, workerTransitionAPIErrorFailed)

	retryNote := ""
	if retriesAttempted > 0 {
		retryNote = fmt.Sprintf(" (after %d automatic retries)", retriesAttempted)
	}
	var body string
	if isWorkerCLIAuthError(errMsg) {
		spec := cliAuthSpecFor(w.Kind)
		rule := classifyCLIAuthRule(errMsg)
		body = fmt.Sprintf(
			"worker %s stopped on an error from its agent, not because it was done (CLI auth gate: rule=%s, kind=%s)%s.\n"+
				"This is the underlying %s CLI (%s) account on that machine (NOT Collie itself). "+
				"Do NOT treat this turn as done or retry blindly: hand the job to another signed-in engine if available, "+
				"and clearly tell the human in one line that %s needs terminal re-authentication (command: `%s`).",
			w.Name, rule, spec.WebKind, retryNote,
			spec.DisplayName, spec.Bin, spec.DisplayName, spec.LoginCmd,
		)
	} else {
		safeSummary := strings.TrimSpace(summary)
		if wall, ok := detectCLIAuthWall(safeSummary); ok {
			spec := cliAuthSpecFor(w.Kind)
			safeSummary = fmt.Sprintf("(redacted CLI auth screen: rule=%s, kind=%s)", firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason)), spec.WebKind)
		}
		if isRegionRestrictedError(errMsg) {
			spec := cliAuthSpecFor(w.Kind)
			body = fmt.Sprintf(
				"worker %s stopped on a region-restricted API error%s (kind=%s; current network egress appears to be in an unsupported region, often caused by proxy node drift):\n%s\nLast message before it:\n%s\nHand the job to another available engine or ask the human to check/switch their proxy node and retry.",
				w.Name, retryNote, spec.WebKind, errMsg, orStr(safeSummary, "(no output captured)"),
			)
		} else if isWorkerContentBlockedError(errMsg) {
			spec := cliAuthSpecFor(w.Kind)
			body = fmt.Sprintf(
				"worker %s stopped on an error from its agent (deterministic upstream content/safety block%s; kind=%s — retrying the same session prefix will repeat the block):\n%s\nLast message before it:\n%s\nDo NOT retry or --resume this session with the tainted prefix; start a fresh worker session (with a concise handoff or rephrased/split input) or switch engines, then tell the human in one line what happened.",
				w.Name, retryNote, spec.WebKind, errMsg, orStr(safeSummary, "(no output captured)"),
			)
		} else {
			body = fmt.Sprintf(
				"worker %s stopped on an error from its agent, not because it was done:\n%s%s\nLast message before it:\n%s\nIf this is a usage limit, a login, an invalid model or a persistent outage, hand the job to another kind of agent (spawn a fresh one with the brief and what this one got done; --resume only works with the same agent), then tell the human in one line what happened and who carries on.",
				w.Name, errMsg, retryNote, orStr(safeSummary, "(no output captured)"),
			)
		}
	}
	sp.ingestLocked("worker", w.Thread, w.Name, body, "", "", w.Name)
	sp.changedLocked()
}

// failWorkerCLIAuthWall cleanly terminates a worker pane stuck on an underlying
// CLI sign-in wall or OAuth browser redirect so Collie never hangs in blocked/
// working state, never tries to click OAuth with `collie answer`, and gives
// both the Router and the UI a plain-language terminal login hint.
func (sp *Super) failWorkerCLIAuthWall(ctx context.Context, w *Worker, wall cliAuthWall) {
	if sp == nil || w == nil {
		return
	}
	sp.mu.Lock()
	if cur := sp.st.Workers[w.Name]; cur != w || w.Stopped || w.Ended {
		sp.mu.Unlock()
		return
	}
	createdAt := w.CreatedAt
	wsID, paneID, kind, name, thread := w.WorkspaceID, w.PaneID, w.Kind, w.Name, w.Thread
	sp.clearWorkerEndedRuntimeLocked(name)
	delete(sp.workerLastPrompts, name)
	errMsg := formatWorkerCLIAuthError(kind)
	w.LastError = errMsg
	w.Note = errMsg
	if w.Session == "" {
		w.StartupFailed = true
	}
	now := sp.now()
	w.markEnded(now)
	w.IdleSince = &now
	sp.transitionWorkerStatusLocked(w, workerStatusError, workerTransitionCLIAuthWall)
	rule := firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason))
	sp.ingestLocked("worker", thread, name, formatWorkerCLIAuthTrigger(name, kind, rule), "", "", name)
	sp.changedLocked()
	sp.mu.Unlock()

	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !sp.workerMatchesGeneration(name, w, createdAt) {
		return
	}
	if wsID == "" && paneID != "" {
		var p Pane
		if err := sp.s.herdr.Call(closeCtx, "pane.get", map[string]any{"pane_id": paneID}, &struct {
			Pane *Pane `json:"pane"`
		}{&p}); err == nil {
			wsID = p.WorkspaceID
		}
	}
	if !sp.workerMatchesGeneration(name, w, createdAt) {
		return
	}
	if wsID != "" {
		_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil)
	}
	if sp.workerMatchesGeneration(name, w, createdAt) {
		sp.s.herdr.ForgetName(name)
	}
	log.Printf("worker %s: stopped on underlying %s CLI sign-in wall (rule=%s)", name, kind, rule)
}

// failWorkerHardQuota cleanly terminates a worker pane stuck retrying a hard
// quota-exhausted 429, so Collie never spends minutes in a futile CLI retry
// loop that keeps the worker looking "working". It marks the worker as a
// terminal, non-retryable error, interrupts and closes the pane, and hands the
// Router a plain-language trigger to switch engines immediately.
func (sp *Super) failWorkerHardQuota(ctx context.Context, w *Worker, msg string) {
	if sp == nil || w == nil {
		return
	}
	sp.mu.Lock()
	if cur := sp.st.Workers[w.Name]; cur != w || w.Stopped || w.Ended {
		sp.mu.Unlock()
		return
	}
	createdAt := w.CreatedAt
	wsID, paneID, kind, name, thread := w.WorkspaceID, w.PaneID, w.Kind, w.Name, w.Thread
	sp.clearWorkerEndedRuntimeLocked(name)
	delete(sp.workerLastPrompts, name)
	errMsg := fmt.Sprintf("额度已耗尽：%s", clip(msg, 200))
	now := sp.now()
	w.markEnded(now)
	w.LastError = errMsg
	w.Note = errMsg
	if w.Session == "" {
		w.StartupFailed = true
	}
	w.IdleSince = &now
	sp.transitionWorkerStatusLocked(w, workerStatusError, workerTransitionHardQuota)
	sp.ingestLocked("worker", thread, name, formatWorkerHardQuotaTrigger(name, kind, msg), "", "", name)
	sp.changedLocked()
	sp.mu.Unlock()

	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !sp.workerMatchesGeneration(name, w, createdAt) {
		return
	}
	if paneID != "" {
		// Interrupt the CLI's own retry loop before tearing the pane down.
		_ = sp.s.herdr.Call(closeCtx, "pane.send_keys", map[string]any{"pane_id": paneID, "keys": []string{"esc"}}, nil)
	}
	if !sp.workerMatchesGeneration(name, w, createdAt) {
		return
	}
	if wsID == "" && paneID != "" {
		var p Pane
		if err := sp.s.herdr.Call(closeCtx, "pane.get", map[string]any{"pane_id": paneID}, &struct {
			Pane *Pane `json:"pane"`
		}{&p}); err == nil {
			wsID = p.WorkspaceID
		}
	}
	if !sp.workerMatchesGeneration(name, w, createdAt) {
		return
	}
	if wsID != "" {
		_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil)
	}
	if sp.workerMatchesGeneration(name, w, createdAt) {
		sp.s.herdr.ForgetName(name)
	}
	log.Printf("worker %s: stopped on hard quota-exhausted 429 (kind=%s)", name, kind)
}

func (sp *Super) workerReportedSinceLocked(w *Worker, turnAt time.Time, now time.Time) bool {
	if w == nil || w.ReportAt.IsZero() {
		return false
	}
	if !turnAt.IsZero() {
		return !w.ReportAt.Before(turnAt)
	}
	return now.Sub(w.ReportAt) <= 90*time.Second
}

// workerStatusOverrides returns active "error" / "retrying" status overlays
// keyed by pane_id and worker name so GET /api/state never lets a raw herdr
// "done"/"idle" pane status disguise a worker whose last turn ended on an API
// error.
func (sp *Super) workerStatusOverrides() (byPane, byName map[string]workerStatusOverlay) {
	if sp == nil {
		return nil, nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return nil, nil
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || (w.Status != "error" && w.Status != "retrying") {
			continue
		}
		staleMark, hasStale := sp.workerStaleWorking[w.Name]
		overrideWorking := hasStale && (staleMark.paneID == "" || w.PaneID == "" || staleMark.paneID == w.PaneID)
		ov := workerStatusOverlay{Status: w.Status, LastError: w.LastError, RetryCount: w.RetryCount, OverrideWorking: overrideWorking}
		if w.PaneID != "" {
			if byPane == nil {
				byPane = map[string]workerStatusOverlay{}
			}
			byPane[w.PaneID] = ov
		}
		if w.Name != "" {
			if byName == nil {
				byName = map[string]workerStatusOverlay{}
			}
			byName[w.Name] = ov
		}
	}
	return byPane, byName
}

func (sp *Super) workerStatusOverrideForPane(pane string) (workerStatusOverlay, bool) {
	if sp == nil || pane == "" {
		return workerStatusOverlay{}, false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return workerStatusOverlay{}, false
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || (w.Status != "error" && w.Status != "retrying") {
			continue
		}
		if w.PaneID == pane || w.Name == pane {
			staleMark, hasStale := sp.workerStaleWorking[w.Name]
			overrideWorking := hasStale && (staleMark.paneID == "" || w.PaneID == "" || staleMark.paneID == w.PaneID || staleMark.paneID == pane)
			return workerStatusOverlay{Status: w.Status, LastError: w.LastError, RetryCount: w.RetryCount, OverrideWorking: overrideWorking}, true
		}
	}
	return workerStatusOverlay{}, false
}

// noteWorkerPrompted records an interactive manual prompt to a worker pane
// (e.g. via Web UI), cancelling any pending automatic retry and clearing a
// previous error state so the fresh turn runs cleanly.
func (sp *Super) noteWorkerPrompted(paneOrName string) {
	if sp == nil || paneOrName == "" {
		return
	}
	now := time.Now()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return
	}
	var w *Worker
	if cand := sp.st.Workers[paneOrName]; cand != nil && !cand.Ended {
		w = cand
	} else {
		for _, cand := range sp.st.Workers {
			if cand != nil && !cand.Ended && cand.PaneID == paneOrName {
				w = cand
				break
			}
		}
	}
	if w == nil {
		return
	}
	sp.cancelWorkerRetryLocked(w.Name)
	sp.initWorkerRetryMapsLocked()
	delete(sp.workerStaleWorking, w.Name)
	delete(sp.workerBgCheckAt, w.Name)
	sp.markWorkerPostReportWorkLocked(w.Name)
	sp.workerPromptAt[w.Name] = now
	sp.workerTurnAt[w.Name] = now
	if w.Status == workerStatusError || w.Status == workerStatusRetrying || w.Status == workerStatusWaiting {
		sp.clearWorkerBlockedLocked(w.Name)
		delete(sp.workerStartupWarned, w.Name)
		w.LastError = ""
		w.RetryCount = 0
		sp.transitionWorkerStatusLocked(w, workerStatusIdle, workerTransitionManualPrompt)
		sp.changedLocked()
	} else if w.RetryCount > 0 || w.LastError != "" {
		w.LastError = ""
		w.RetryCount = 0
		sp.changedLocked()
	}
}
