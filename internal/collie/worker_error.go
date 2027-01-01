package collie

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// workerRetryWait defines the exponential backoff delays before each automatic
// retry of a worker turn that stopped on a transient model API error (including
// 5xx/stream interruptions and transient region-restricted 400 proxy egress
// drift). Tests can override Super.workerRetryWaits per instance.
var workerRetryWait = []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}

// workerRateLimitRetryWait defines longer RPM-window-friendly backoff delays
// before each automatic retry of a worker turn stopped on HTTP 429 / rate-limit
// errors (including CLI "exceeded retry limit, last status: 429 Too Many
// Requests" exits when Retry-After is absent). Tests can override
// Super.workerRateLimitRetryWaits per instance.
var workerRateLimitRetryWait = []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second}

const (
	defaultWorkerFastSettleDelay     = 4 * time.Second
	defaultWorkerBgRecheckInterval   = 5 * time.Second
	defaultWorkerWaitingConfirmDelay = 4 * time.Second
	// workerRetryMark starts every automatic worker retry prompt. It intentionally
	// contains no API error keywords or bracketed control prefix so wrapped prompt
	// lines on the terminal never self-trigger error detection or safety filters,
	// and serves as the screen-scan anchor.
	workerRetryMark   = "Retrying after a temporary model interruption"
	workerRetryPrompt = workerRetryMark + " — please continue your previous task from where you left off."
)

type workerAPIError struct {
	Message        string
	Kind           string // "" | "quota" | "rate_limit" | "overloaded" | "refusal" | "stream_cut"
	Retryable      bool
	RateLimit      bool
	Network        bool
	ContentBlocked bool
	MaxRetries     int
}

const workerTransientNotFoundPhrase = "NOT_FOUND (code 404): Requested entity was not found."

func isTransientNotFoundError(msg string) bool {
	return strings.Contains(msg, workerTransientNotFoundPhrase)
}

// workerStaleWorkingMark tracks a worker whose herdr pane still reports
// "working" (for example due to a leftover Braille spinner glyph in OSC title
// after a mid-response API error) while the live terminal screen is idle on
// an API error or resend prompt.
type workerStaleWorkingMark struct {
	paneID      string
	since       time.Time
	retriedAt   time.Time
	activeSince time.Time
	hash        string
	lastErr     string
	bgDebounce  bool // guards an error(quota) worker against transient background-monitor pulses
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
// verb) AND a quota/usage/billing/token/rate noun must qualify "上限" so
// unrelated domain prose (e.g. "超过 128 核上限", "未达到用量上限",
// "已接近用量上限", or "查询 模型套餐 用量上限") never reads as exhaustion.
// The affirmative verb may also precede the noun ("已达到 模型套餐 用量上限")
// or follow "上限" ("用量上限已达到").
const workerHardQuotaZh = `(?:额度|用量|配额)(?:已|已经)?(?:用完|用尽|耗尽|超限|封顶|满)|(?:已达到|已达|超出|超过|突破|用满|用尽|用完)(?:了)?[^，。；！\n]{0,24}(?:额度|用量|配额|积分|余额|次数|请求|调用|频次|速率|套餐|消费|费用|账单|预算|Token|token|(?:今日|当日|本日|本周|本月|每[日天周月]|免费|试用|当前|账户|账号|套餐|模型|API|api)[^，。；！\n]{0,6}使用)[^，。；！\n]{0,8}上限|您(?:已|已经)?(?:达到|达|超出|超过|突破|用满|用尽|用完)(?:了)?[^，。；！\n]{0,12}使用[^，。；！\n]{0,6}上限|(?:额度|用量|配额)(?:已|已经)?(?:达到|达|超出|超过|突破|用满|用尽|用完)(?:了)?上限|(?:额度|用量|配额)上限(?:已|已经)?(?:达到|超出|超过|用尽|用完|封顶)`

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
// timeBudgetScopePrefix and timeBudgetQualifier match timeout/deadline/latency
// time-budget phrasing (such as "time budget exhausted", "deadline budget
// exhausted", "timeout budget exhausted", "request time budget", and Chinese
// "时间预算已耗尽") that must never be misclassified as billing/quota budget
// exhaustion.
const (
	timeBudgetScopePrefix = `(?:request|turn|step|tool|execution|exec|run|running|retry|wait|waiting|response|stream|rpc|call|operation|task|session|startup|init|probe|poll(?:ing)?|read|write|connect(?:ion)?|idle|elapsed|remaining|total|overall|per[_\s-]*(?:request|step|turn|call|tool)|wall(?:[_\s-]*clock)?)`
	timeBudgetQualifier   = `(?:(?:` + timeBudgetScopePrefix + `[_\s-]+)?(?:time|deadline|timeout|latency|duration)|wall[_\s-]*clock|walltime|runtime)`
	timeBudgetPredSuffix  = `(?:\s*\([^)\n]{0,24}\))?(?:(?:\s*[:：]\s*|[_\s-]+)limit)?(?:\s*[:：]\s*|[_\s-]+)(?:(?:has\s+been|is|was)[_\s-]+)?(?:exhausted|exceeded|reached|depleted|expired|overrun)\b`
)

var (
	// timeBudgetPhraseRe strips timeout/deadline time-budget phrases prior to
	// billing/quota budget matching so RE2 (which lacks negative lookbehind)
	// cannot match the inner "budget exhausted" substring on time budgets while
	// keeping real billing/quota budgets and explicit HTTP 402 untouched.
	// Group 1 preserves the preceding delimiter so adjacent tokens stay intact.
	timeBudgetPhraseRe = regexp.MustCompile(`(?i)(?:` +
		`(^|[^a-z0-9-])(?:exceeded|exhausted|depleted|reached|hit|out\s+of|insufficient)[_\s-]+(?:(?:your|the|its|our|a)\s+)?` + timeBudgetQualifier + `[_\s-]+budget(?:[_\s-]+limit)?\b` +
		`|(^|[^a-z0-9-])` + timeBudgetScopePrefix + `[_\s-]+(?:time|deadline|timeout|latency|duration)[_\s-]+budget(?:` + timeBudgetPredSuffix + `|(?:[_\s-]+limit)?\b)` +
		`|(^|[^a-z0-9-])time[_\s-]+budget(?:` + timeBudgetPredSuffix + `|(?:[_\s-]+limit)?\b)` +
		`|(^|[^a-z0-9])(?:deadline|timeout|latency|duration|wall[_\s-]*clock|walltime|runtime)[_\s-]+budget(?:` + timeBudgetPredSuffix + `|(?:[_\s-]+limit)?\b)` +
		`|()(?:(?:请求|执行|运行|等待|重试|响应|单次|总)?(?:时间|超时|耗时|截止时间))预算(?:已|已经)?(?:用完|用尽|耗尽|超限|超出|不足|达到上限)?` +
		`)`)

	// timeBudgetTimeoutRe positively identifies explicit timeout/deadline
	// time-budget exhaustion failures (requiring an exhaustion/exceeded/timeout
	// predicate so ordinary prose like "the time budget is 30s" does not match).
	timeBudgetTimeoutRe = regexp.MustCompile(`(?i)(?:` +
		`(?:^|[^a-z0-9-])(?:exceeded|exhausted|depleted|reached|hit|out\s+of|insufficient)[_\s-]+(?:(?:your|the|its|our|a)\s+)?` + timeBudgetQualifier + `[_\s-]+budget(?:[_\s-]+limit)?\b` +
		`|(?:^|[^a-z0-9-])` + timeBudgetScopePrefix + `[_\s-]+(?:time|deadline|timeout|latency|duration)[_\s-]+budget` + timeBudgetPredSuffix +
		`|(?:^|[^a-z0-9-])time[_\s-]+budget` + timeBudgetPredSuffix +
		`|(?:^|[^a-z0-9])(?:deadline|timeout|latency|duration|wall[_\s-]*clock|walltime|runtime)[_\s-]+budget` + timeBudgetPredSuffix +
		`|(?:(?:请求|执行|运行|等待|重试|响应|单次|总)?(?:时间|超时|耗时|截止时间))预算(?:已|已经)?(?:用完|用尽|耗尽|超限|超出|不足|达到上限)` +
		`)`)

	// timeBudgetBareLeadRe matches a standalone time-budget timeout error
	// anchored at the start of a line (optional CLI error badge/prefix only),
	// so unmarked engineering prose mentioning "time budget exhausted" mid-line
	// is never misread as a raw error in looksLikeTodayRawError.
	timeBudgetBareLeadRe = regexp.MustCompile(`(?i)^\s*(?:[⚠■✖✗]\s*|\[error\]\s*)?(?:` +
		`(?:exceeded|exhausted|depleted|reached|hit|out\s+of|insufficient)[_\s-]+(?:(?:your|the|its|our|a)\s+)?` + timeBudgetQualifier + `[_\s-]+budget(?:[_\s-]+limit)?\b` +
		`|` + timeBudgetScopePrefix + `[_\s-]+(?:time|deadline|timeout|latency|duration)[_\s-]+budget` + timeBudgetPredSuffix +
		`|time[_\s-]+budget` + timeBudgetPredSuffix +
		`|(?:deadline|timeout|latency|duration|wall[_\s-]*clock|walltime|runtime)[_\s-]+budget` + timeBudgetPredSuffix +
		`|(?:(?:请求|执行|运行|等待|重试|响应|单次|总)?(?:时间|超时|耗时|截止时间))预算(?:已|已经)?(?:用完|用尽|耗尽|超限|超出|不足|达到上限)` +
		`)`)
)

// isTimeBudgetBareLead reports whether msg begins with a bare time-budget
// timeout error (with optional leading CLI badge / [error] tag).
func isTimeBudgetBareLead(msg string) bool {
	s := strings.TrimSpace(msg)
	if s == "" {
		return false
	}
	return timeBudgetBareLeadRe.MatchString(s)
}

// stripTimeBudgetPhrases neutralizes timeout/deadline time-budget phrases
// before billing/quota regex matching while preserving surrounding text.
func stripTimeBudgetPhrases(s string) string {
	if s == "" {
		return ""
	}
	return timeBudgetPhraseRe.ReplaceAllString(s, "${1}${2}${3}${4}${5} ")
}

// isTimeBudgetTimeoutError reports whether msg describes a timeout/deadline
// time-budget exhaustion failure rather than a billing/quota exhaustion error.
func isTimeBudgetTimeoutError(msg string) bool {
	s := strings.TrimSpace(msg)
	if s == "" {
		return false
	}
	return timeBudgetTimeoutRe.MatchString(s)
}

// hardBudgetOr402Pattern is the single source of truth for deterministic
// HTTP 402 (Payment Required) and billing/budget exhaustion errors across
// Router, Worker, Watchdog, and Onboarding classification.
const hardBudgetOr402Pattern = `(?:` +
	`(?:api\s*error:\s*|unexpected\s+status\s*|http(?:\s+error)?\s+|(?:last\s+)?status(?:[_\s]+code)?[\s:=]+|error\s*[:：]\s*)402\b` +
	`|\(\s*code\s+402\s*\)` +
	`|\b402(?:\s*[:：]\s*|\s+)(?:payment[_\s-]+required|budget)\b` +
	`|\bpayment[_\s-]+required\b` +
	`|\b(?:(?:your|the)\s+)?(?:(?:monthly|daily|weekly|api|account|spending|billing|cost|credit)[_\s-]+)?budget(?:[_\s-]+limit)?(?:[_\s-]+(?:has\s+been|is))?[_\s-]+(?:exhausted|exceeded|reached|depleted)\b` +
	`|\b(?:exceeded\s+(?:your|the)(?:\s+[\w-]+){0,2}\s+budget|out\s+of\s+budget|insufficient[_\s-]+budget)\b` +
	`|预算(?:已|已经)?(?:用完|用尽|耗尽|超限|不足|达到上限)` +
	`)`

// hardBudgetOr402LeadPattern is the line-start anchored subset used by
// unprefixed workerSummaryLeadRe scanning. Bare "budget exhausted ..." prose
// continuations (e.g. wrapped bilingual narrative landing at column 0) are
// excluded unless anchored by an HTTP 402 status, explicit Error:/⚠/■ prefix,
// machine code (insufficient_budget), or a complete English provider sentence
// ("Your ... budget has been exhausted").
const hardBudgetOr402LeadPattern = `(?:` +
	`\b(?:api\s*error:\s*|unexpected\s+status\s*|http(?:\s+error)?\s+|(?:last\s+)?status(?:[_\s]+code)?[\s:=]+|error\s*[:：]\s*)402\b` +
	`|\(\s*code\s+402\s*\)` +
	`|\b402(?:\s*[:：]\s*|\s+)(?:payment[_\s-]+required|budget)\b` +
	`|\bpayment[_\s-]+required\b` +
	`|\b(?:your|the)\s+(?:(?:monthly|daily|weekly|api|account|spending|billing|cost|credit)[_\s-]+)?budget(?:[_\s-]+limit)?\s+(?:has\s+been|is)\s+(?:exhausted|exceeded|reached|depleted)\b` +
	`|\bexceeded\s+(?:your|the)(?:\s+[\w-]+){0,2}\s+budget\b` +
	`|\binsufficient_budget\b` +
	`|预算(?:已|已经)?(?:用完|用尽|耗尽|超限|不足|达到上限)` +
	`)`

var (
	hardBudgetOr402Re           = regexp.MustCompile(`(?i)` + hardBudgetOr402Pattern)
	hardBudgetOr402LeadRe       = regexp.MustCompile(`(?i)^` + hardBudgetOr402LeadPattern)
	hardHTTP402Re               = regexp.MustCompile(`(?i)(?:(?:api\s*error:\s*|unexpected\s+status\s*|http(?:\s+error)?\s+|(?:last\s+)?status(?:[_\s]+code)?[\s:=]+|error\s*[:：]\s*)402\b|\(\s*code\s+402\s*\)|\b402(?:\s*[:：]\s*|\s+)(?:payment[_\s-]+required|budget)\b|\bpayment[_\s-]+required\b)`)
	workerHardQuotaNegZhRe      = regexp.MustCompile(`(?:未|没有|没|尚未|还没|并非|不是|不|别|无需|不必|接近|查询|查看|了解|咨询|关于)[^。；！\n]{0,12}(?:额度|用量|配额)?[^。；！\n]{0,6}上限`)
	workerHardQuotaExplicitZhRe = regexp.MustCompile(`(?:额度|用量|配额|预算)(?:已|已经)?(?:用完|用尽|耗尽|超限|封顶|满|不足)`)
	workerHardQuotaNegEnRe      = regexp.MustCompile(`(?i)(?:\b(?:no|not|never|haven'?t|hasn'?t|didn'?t|won'?t|without)\s+(?:yet\s+)?(?:hit|reached|exceeded|exhausted|depleted|at|near|over)?\s*(?:your|the|any|a)?\s*(?:[a-z0-9_-]+\s+){0,2}(?:quota|budget(?:\s+limit)?|usage\s+limit|spending\s+limit|billing\s+limit|(?:daily|weekly|monthly|5[\s-]*hour)\s+limit|rate[\s-]*limit|limit)\b|\b(?:quota|budget(?:\s+limit)?|usage\s+limit|spending\s+limit|billing\s+limit|(?:daily|weekly|monthly|5[\s-]*hour)\s+limit|limit)\s+(?:is|are|was|has|have)\s+(?:not|never|n't)\s+(?:been\s+)?(?:reached|exceeded|exhausted|depleted|hit|full)\b)`)
	workerHardQuotaStatusEnRe   = regexp.MustCompile(`(?i)(?:\b(?:remaining|remains?\s+available|available|left|approaching|healthy|plenty)\b|\bat\s+[1-9]\d*(?:\.\d+)?%|\b[1-9]\d*(?:\.\d+)?%\s*(?:remaining|left|available|used|free)\b)`)
	workerHardQuotaExplicitEnRe = regexp.MustCompile(`(?i)(?:\b(?:quota|limit)\s+(?:reached|exceeded|exhausted)\b|\bexceeded\s+your(?:\s+[\w-]+){0,3}\s+quota\b|\binsufficient[_\s-]+quota\b|\b(?:you'?ve\s+|you\s+have\s+)?(?:hit|reached)\s+your(?:\s+[\w-]+){0,3}\s+limit\b|\bcredit\s+balance(?:\s+is)?\s+too\s+low\b|\binsufficient\s+(?:balance|credits?)\b|\bout\s+of\s+credits?\b|` + hardBudgetOr402Pattern + `)`)
)

// isHardBudgetOr402Error reports whether msg is an explicit HTTP 402 (Payment
// Required) or deterministic billing/budget exhaustion failure rather than
// negation, timeout time-budget exhaustion, or normal prose.
func isHardBudgetOr402Error(msg string) bool {
	s := strings.TrimSpace(msg)
	if s == "" {
		return false
	}
	if hardHTTP402Re.MatchString(s) {
		return true
	}
	stripped := stripTimeBudgetPhrases(s)
	if !hardBudgetOr402Re.MatchString(stripped) {
		return false
	}
	if workerHardQuotaNegEnRe.MatchString(stripped) {
		return false
	}
	if workerHardQuotaNegZhRe.MatchString(stripped) && !workerHardQuotaExplicitZhRe.MatchString(stripped) {
		return false
	}
	return true
}

// hardQuotaLineMatches reports whether one line is a deterministic hard-quota
// exhaustion line rather than negation/near-miss/time-budget/status prose.
func hardQuotaLineMatches(s string) bool {
	if hardHTTP402Re.MatchString(s) {
		return true
	}
	stripped := stripTimeBudgetPhrases(s)
	if !strongQuotaExhaustedRe.MatchString(stripped) {
		return false
	}
	if workerHardQuotaNegZhRe.MatchString(stripped) && !workerHardQuotaExplicitZhRe.MatchString(stripped) {
		return false
	}
	if workerHardQuotaNegEnRe.MatchString(stripped) {
		return false
	}
	if workerHardQuotaStatusEnRe.MatchString(s) && !workerHardQuotaExplicitEnRe.MatchString(stripped) {
		return false
	}
	return true
}

// networkTransportErrPattern is the single source of truth for transient
// transport, DNS, proxy, and socket disconnect errors across Router and Worker.
const networkTransportErrPattern = `connection\s+reset(?:\s+by\s+peer)?|\beconnreset\b|connection\s+refused|\beconnrefused\b|\berrno\s*111\b|` +
	`\bdial\s+tcp\b|no\s+such\s+host|\benotfound\b|temporary\s+failure\s+in\s+name\s+resolution|network\s+is\s+unreachable|\benetunreach\b|\behostunreach\b|` +
	`broken\s+pipe|unexpected\s+eof|tls\s+handshake\s+timeout|i/o\s+timeout|deadline[_\s]+exceeded|context\s+deadline\s+exceeded|(?:request|connect(?:ion)?|upstream)\s+timed?\s*out|\betimedout\b|` +
	`socket\s+hang\s+up|fetch\s+failed|connection\s+closed|网络连接|连接超时|连接失败|连接被拒绝|无法连接|断网|域名解析`

var networkTransportErrRe = regexp.MustCompile(`(?i)(?:` + networkTransportErrPattern + `)`)

// workerPayloadTooLargePattern matches HTTP 413 / payload-too-large /
// request_too_large errors that never succeed on blind resend and must fail
// fast with 0 retries.
const workerPayloadTooLargePattern = `(?:(?:api error:\s*|unexpected status\s*|http(?:\s+error)?\s+|status(?:\s+code)?[\s:=]+)413\b|\(\s*413\s*\)|\b413\s+(?:payload|request(?:\s+entity)?)\s+too\s+large\b|\bpayload\s+too\s+large\b|\brequest[_\s-]+(?:entity[_\s-]+)?too[_\s-]+large\b)`

// workerEncryptedReasoningPattern matches deterministic tainted-session /
// cross-account encrypted reasoning/content verification or decryption
// rejections that require a fresh session rather than retry or --resume.
// Always requires an explicit error/failure predicate so ordinary assistant
// prose mentioning "encrypted reasoning" never false-positives or breaks
// recovery-bullet anchoring.
const workerEncryptedReasoningPattern = `(?:` +
	`\bencrypted[_\s-]+(?:reasoning(?:[_\s-]+content)?|content)\b[^\n]{0,80}\b(?:` +
	`(?:could\s+not|cannot|unable\s+to|failed\s+to)\s+(?:be\s+)?(?:decrypt(?:ed)?|verif(?:y|ied))` +
	`|decrypt(?:ion|ing)?\s+(?:fail(?:ed|ure|s)?|error)` +
	`|verif(?:y|ication)\s+(?:fail(?:ed|ure|s)?|error)` +
	`|undecryptable|unverif(?:ied|iable)|invalid(?:ated)?|corrupt(?:ed|ion)?|mismatch(?:ed|es|ing)?|tainted|incompatible|reject(?:ed)?` +
	`)\b` +
	`|\b(?:` +
	`invalid|corrupt(?:ed)?|tainted|incompatible|undecryptable|unverif(?:ied|iable)` +
	`|(?:failed|unable)\s+to\s+(?:decrypt|verify)` +
	`|(?:cannot|could\s+not)\s+(?:decrypt|verify)` +
	`|(?:decryption|verification)\s+(?:fail(?:ed|ure)?|error)\s+(?:for|of|on)` +
	`)\b[^\n]{0,40}\bencrypted[_\s-]+(?:reasoning(?:[_\s-]+content)?|content)\b` +
	`)`

var (
	workerPayloadTooLargeRe    = regexp.MustCompile(`(?i)` + workerPayloadTooLargePattern)
	workerEncryptedReasoningRe = regexp.MustCompile(`(?i)` + workerEncryptedReasoningPattern)
)

func isWorkerPayloadTooLargeError(msg string) bool {
	return workerPayloadTooLargeRe.MatchString(strings.TrimSpace(msg))
}

func isWorkerEncryptedReasoningError(msg string) bool {
	return workerEncryptedReasoningRe.MatchString(strings.TrimSpace(msg))
}

// workerQuotaRe matches explicit model API, auth, quota, and HTTP status
// errors emitted by agent CLIs. Kept generic and open-source neutral.
// Broad network phrases stay out of workerQuotaRe so normal assistant prose
// never pollutes workerSummaryError; transport errors require an explicit CLI
// error banner (⚠/■) or structured error lead (workerSummaryLeadRe).
var workerQuotaRe = regexp.MustCompile(`(?i)(usage limit|spending limit|billing limit|free trial|limit reached|hit your( \w+)? limit|reached your( \w+)? limit|quota (?:exceeded|reached|exhausted|limit)|exceeded your( current)? quota|insufficient[_\s-]+quota|resource.?exhausted|daily limit|weekly limit|monthly limit|rate[_\s-]*limit(?:ed|_error|exceeded)?\b|\bendpoint[_\s-]*rpm[_\s-]*exceeded\b|too many (?:active )?requests|\(\s*429\s*\)|exceeded\s+retry\s+limit\b|exceeds?\s+(?:the\s+)?context\s+window\b|context[_\s-]+(?:length|window)[_\s-]+exceeded\b|maximum\s+context\s+length\b|(?:input|prompt)\s+is\s+too\s+long\b|credit balance|insufficient (?:balance|credits?)|out of credits?|(?:please\s+)?(?:run|type|use)\s+/login\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired|failed|required)\b|authentication\s+timed?\s*out\b|(?:oauth\s+)?token(?:\s+has)?\s+expired\b|(?:your\s+)?(?:login|session|credentials?)\s+(?:have\s+|has\s+)?(?:expired|timed?\s*out|reached\s+its\s+time\s+limit)\b|failed\s+to\s+authenticate\b|could\s+not\s+authenticate\b|run ['"]?(?:claude\s+auth\s+login|codex\s+login|(?:cursor-)?agent\s+login|pi\s+auth\s+login)['"]?|cursor login|not logged in|not signed in|please sign in|select login method|launch the cli without arguments to sign in|not authenticated|authentication required|authentication failed|unauthori[sz]ed|\bunauthenticated\b|\bpermission_denied\b|invalid api key|no api key|missing api key|api key is invalid|credentials or api key are invalid|failed to initialize session services|invalid model|unsupported model|` + modelNotFoundErrPattern + `|no models? (?:available|configured)|` + modelConfigErrPattern + `|has no llm config\b|no provider is configured\b|rpc error\s+-32000\b|(?:\bapi error:\s*\d{3}\b|^api error\s*[:：])|server\s+error\s+mid-response|upstream stream error|stream error:\s*(?:unexpected status|.+)|` + workerStreamCutPattern + `|failed_precondition|user\s+location\s+is\s+not\s+supported|region\s+is\s+not\s+supported|unsupported\s+region|not\s+available\s+in\s+your\s+(?:country|region)|country,\s*region,\s*or\s*territory\s+not\s+supported|service[\s_-]+unavailable|bad[\s_-]+gateway|gateway[\s_-]+timeout|temporarily unavailable|overloaded(?:_error)?\b|connection reset(?:\s+by\s+peer)?|\beconnreset\b|unexpected status \d{3}|(?:http(?:\s+error)?\s+|status(?:\s+code)?[\s:=]+)(?:401|403|404|413|429|500|502|503|504|529)\b|\bnot_found\s*\(\s*code\s+404\s*\)|\bagent\s+execution\s+terminated\s+due\s+to\s+error\b|\b(?:401\s+unauthorized|403\s+forbidden|429\s+too many (?:active )?requests|500\s+internal server error|502\s+bad gateway|503\s+service unavailable|504\s+gateway timeout|529\s+overloaded)\b|try again (?:at|in) |auth_unavailable|登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|未登录|请重新登录|账号被禁用|账号异常|` + workerPayloadTooLargePattern + `|` + workerEncryptedReasoningPattern + `|` + workerContentBlockPattern + `|` + workerHardQuotaZh + `|` + hardBudgetOr402Pattern + `|额度已?(?:用完|耗尽|满)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足|登录二维码已过期|请求频率过高|触发限流|当前(?:网络出口落在了该引擎不支持的)?地区不支持|所在地区不支持)`)

func matchesWorkerQuotaLine(clean string) bool {
	return workerQuotaRe.MatchString(stripTimeBudgetPhrases(clean))
}

func matchesWorkerNonRetryable(clean string) bool {
	return workerNonRetryableRe.MatchString(stripTimeBudgetPhrases(clean))
}

// matchesWorkerErrorLine reports whether clean is a recognized CLI/API error, or
// a network transport / time-budget timeout failure framed by an explicit CLI
// error banner (⚠/■) or structured error lead (Error:/API Error:/Request failed...).
func matchesWorkerErrorLine(raw, clean string) bool {
	if matchesWorkerQuotaLine(clean) {
		return true
	}
	return (hasExplicitErrorPrefix(raw) || workerSummaryLeadRe.MatchString(clean)) &&
		(networkTransportErrRe.MatchString(clean) || isTimeBudgetTimeoutError(clean))
}

// workerSummaryLeadRe identifies lines in a worker's assistant transcript or
// terminal stop area that are structured CLI/API error outputs rather than
// normal prose or tool stdout discussing status codes or rate limits.
var workerSummaryLeadRe = regexp.MustCompile(`(?i)^(?:api error\b|error(?:\s+from\b|\s*[:：])|fatal\s*[:：]|rpc error\b|grpc error\b|request failed\b|api request failed\b|request\s+blocked\s+due\s+to\b|output\s+blocked\s+by\s+content\s+filtering\s+policy\b|prohibited_content\b|an error occurred\b|agent\s+execution\s+terminated\s+due\s+to\s+error\b|agent\s+executor\s+error\b|executor\s+error\s*[:：]|upstream stream error\b|stream error\b|server\s+error\s+mid-response\b|` + workerStreamCutPattern + `|exceeded\s+retry\s+limit\b|your\s+input\s+exceeds\b|exceeds?\s+(?:the\s+)?context\s+window\b|context[_\s-]+(?:length|window)[_\s-]+exceeded\b|maximum\s+context\s+length\b|(?:input|prompt)\s+is\s+too\s+long\b|payload\s+too\s+large\b|request[_\s-]+(?:entity[_\s-]+)?too[_\s-]+large\b|(?:the\s+)?` + workerEncryptedReasoningPattern + `|invalidparameter\b|failed_precondition\b|not_found\s*\(\s*code\s+404\s*\)|user\s+location\s+is\s+not\s+supported\b|region\s+is\s+not\s+supported\b|unsupported\s+region\b|resource_exhausted\b|unauthenticated\b|permission_denied\b|unavailable\b|service[\s_-]+unavailable\b|bad[\s_-]+gateway\b|gateway[\s_-]+timeout\b|too many (?:active )?requests\b|rate[_\s-]*limit(?:ed|_error|exceeded|\s+exceeded|\s+reached)?\b|endpoint[_\s-]*rpm[_\s-]*exceeded\b|overloaded(?:_error)?\b|connection reset\b|unexpected status\s+\d{3}\b|http(?:\s+error)?\s+(?:400|401|403|404|413|422|429|500|502|503|504|529)\b|status(?:\s+code)?[\s:=]+(?:400|401|403|404|413|422|429|500|502|503|504|529)\b|(?:401|403|429|500|502|503|504|529)\s+(?:unauthorized|forbidden|too many (?:active )?requests|internal server error|bad gateway|service unavailable|gateway timeout|overloaded)\b|413\s+(?:payload|request(?:\s+entity)?)\s+too\s+large\b|invalid api key\b|no api key\b|missing api key\b|invalid model\b|unsupported model\b|` + modelNotFoundLinePattern + `|` + modelConfigErrPattern + `|has no llm config\b|no provider is configured\b|authentication\s+(?:failed|required|timed?\s*out)\b|not authenticated\b|failed\s+to\s+authenticate\b|could\s+not\s+authenticate\b|not logged in\b|not signed in\b|please sign in\b|welcome to the antigravity cli\b|select login method\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired|failed|required)\b|your\s+(?:login|session|token|oauth\s+token)\s+(?:has\s+)?(?:expired|timed?\s*out|reached\s+its\s+time\s+limit)\b|(?:oauth\s+)?token(?:\s+has)?\s+expired\b|(?:session|credentials?)\s+(?:have\s+|has\s+)?expired\b|(?:oauth|login)\s+error\b|unauthori[sz]ed\b|(?:third[\s-]*party\s+)?quota\s+(?:exceeded|reached|exhausted|limit)\b|insufficient[_\s-]+quota\b|exceeded your\b|usage limit\b|spending limit\b|billing limit\b|rate\s*/\s*usage\s+limit\b|you'?ve hit your\b|you have reached your\b|credit balance\b|insufficient (?:balance|credits?)\b|out of credits?\b|(?:please\s+)?(?:run|type|use)\s+/login\b|/login\s+(?:required|to\s+(?:sign\s+in|log\s*in|authenticate|continue))\b|run\s+['"]?(?:claude\s+auth\s+login|codex\s+login|(?:cursor-)?agent\s+login|pi\s+auth\s+login)['"]?|auth_unavailable\b|failed to (?:call|connect|initialize|stream|send|complete)\b|登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|未登录|请重新登录|账号被禁用|账号异常|触发风控|内容审核|敏感内容|` + workerHardQuotaZh + `|` + hardBudgetOr402LeadPattern + `|额度已?(?:用完|耗尽|满)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足|登录二维码已过期|请求频率过高|触发限流|当前(?:网络出口落在了该引擎不支持的)?地区不支持|所在地区不支持)`)

// workerNonRetryableRe matches permanent auth, permission, model, precondition,
// payload-too-large (413), tainted encrypted reasoning, context-window, or
// quota errors that should fail immediately without backoff retries. Note: bare
// "exceeded retry limit" is intentionally NOT matched here so HTTP 429 / RPM
// rate-limit and 5xx variants can route into backoff retry, while non-429/5xx
// variants still fall through to non-retryable failure.
var workerNonRetryableRe = regexp.MustCompile(`(?i)(api error:\s*(?:400|401|403|404|413|422)\b|unexpected status\s*(?:400|401|403|404|413|422)\b|(?:http(?:\s+error)?\s+|status(?:\s+code)?[\s:=]+)(?:400|401|403|404|413|422)\b|\bnot_found\s*\(\s*code\s+404\s*\)|\b(?:401\s+unauthorized|403\s+forbidden)\b|exceeds?\s+(?:the\s+)?context\s+window\b|context[_\s-]+(?:length|window)[_\s-]+exceeded\b|maximum\s+context\s+length\b|(?:input|prompt)\s+is\s+too\s+long\b|` + workerPayloadTooLargePattern + `|` + workerEncryptedReasoningPattern + `|\binvalidparameter\b|invalid api key|no api key|missing api key|api key is invalid|credentials or api key are invalid|(?:please\s+)?(?:run|type|use)\s+/login\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired|failed|required)\b|authentication\s+timed?\s*out\b|(?:oauth\s+)?token(?:\s+has)?\s+expired\b|(?:your\s+)?(?:login|session|credentials?)\s+(?:have\s+|has\s+)?(?:expired|timed?\s*out|reached\s+its\s+time\s+limit)\b|failed\s+to\s+authenticate\b|could\s+not\s+authenticate\b|run ['"]?(?:claude\s+auth\s+login|codex\s+login|(?:cursor-)?agent\s+login|pi\s+auth\s+login)['"]?|cursor login|not logged in|not signed in|please sign in|select login method|launch the cli without arguments to sign in|not authenticated|authentication required|authentication failed|\bunauthori[sz]ed\b|\bunauthenticated\b|\bpermission_denied\b|auth_unavailable|invalid model|unsupported model|` + modelNotFoundErrPattern + `|no models? (?:available|configured)|` + modelConfigErrPattern + `|has no llm config\b|no provider is configured\b|invalid_request_error|usage limit|spending limit|billing limit|free trial|hit your( \w+)? limit|reached your( \w+)? limit|quota (?:exceeded|reached|exhausted|limit)|exceeded your( current)? quota|insufficient[_\s-]+quota|daily limit|weekly limit|monthly limit|credit balance|insufficient (?:balance|credits?)|out of credits?|failed to initialize session services|登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|未登录|请重新登录|账号被禁用|账号异常|触发风控|内容审核|` + workerHardQuotaZh + `|` + hardBudgetOr402Pattern + `|额度已?(?:用完|耗尽|满)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足|登录二维码已过期)`)

// workerRateLimitRe matches transient HTTP 429 / RPM / rate-limit errors
// (including parenthesized "(429)", "too many active requests", RateLimitExceeded,
// and EndpointRPMExceeded) that benefit from longer jittered RPM-window backoff
// retries instead of failing immediately.
var workerRateLimitRe = regexp.MustCompile(`(?i)(?:(?:api error:\s*|unexpected status\s*|http(?:\s+error)?\s+|(?:last\s+)?status(?:\s+code)?[\s:=]+|code[\s:=]+)429\b|\(\s*429\s*\)|\b429\s+too\s+many\s+(?:active\s+)?requests\b|\btoo\s+many\s+(?:active\s+)?requests\b|\brate[_\s-]*limit(?:ed|_error|exceeded|\s+exceeded|\s+reached)?\b|\bendpoint[_\s-]*rpm[_\s-]*exceeded\b|请求频率过高|触发限流)`)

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
var workerRetryableRe = regexp.MustCompile(`(?i)(api error:\s*(?:429|500|502|503|504|529)\b|unexpected status\s*(?:429|500|502|503|504|529)\b|(?:http(?:\s+error)?\s+|status(?:\s+code)?[\s:=]+)(?:429|500|502|503|504|529)\b|\(\s*429\s*\)|\b(?:429|500|502|503|504|529)\b(?:\s*(?:too many (?:active )?requests|internal server error|bad gateway|service unavailable|gateway timeout|overloaded))?|upstream stream error|stream error|server\s+error\s+mid-response|the\s+response\s+above\s+may\s+be\s+incomplete|api\s+error:\s*server\s+error\b|` + workerStreamCutPattern + `|internal\s+server\s+error|overloaded(?:_error)?\b|` + workerOverloadedPattern + `|rate[_\s-]*limit(?:ed|_error|exceeded|\s+exceeded|\s+reached)?\b|\bendpoint[_\s-]*rpm[_\s-]*exceeded\b|too many (?:active )?requests|service[\s_-]+unavailable|\btemporarily unavailable\b|bad[\s_-]+gateway|gateway[\s_-]+timeout|` + networkTransportErrPattern + `|请求频率过高|触发限流)`)

// quotaResetHint captures an extracted quota reset duration or clock time from
// a provider error message (e.g. "Resets in 4h 12m" or "Resets at 15:00 UTC").
type quotaResetHint struct {
	Text    string
	IsClock bool // true for wall-clock times ("15:00 UTC"), false for relative durations ("4h 12m")
}

// strongQuotaExhaustedRe matches unambiguous deterministic quota, usage-window,
// billing, or credit exhaustion errors that can never be resolved by short
// backoff retries.
var strongQuotaExhaustedRe = regexp.MustCompile(`(?i)(?:quota\s+(?:reached|exceeded|exhausted|limit)|exceeded\s+your(?:\s+\w+){0,2}\s+quota|\binsufficient[_\s-]+quota\b|usage\s+limit|spending\s+limit|billing\s+limit|(?:daily|weekly|monthly|5[\s-]*hour)\s+limit|free\s+trial(?:\s+(?:ended|expired|limit|quota))?|(?:rate\s*/\s*usage|plan|account|model|third[\s-]*party)\s+(?:quota|limit)\s+(?:reached|exceeded|exhausted)|(?:you'?ve\s+|you\s+have\s+)?(?:hit|reached)\s+your(?:\s+\w+){0,2}\s+limit|credit\s+balance(?:\s+is)?\s+too\s+low|\bcredit\s+balance\b|insufficient\s+(?:balance|credits?)|out\s+of\s+credits?|\bresets?\s+in\s+\d+\s*(?:d|days?|h|hrs?|hours?|m|mins?|minutes?)\b|` + workerHardQuotaZh + `|` + hardBudgetOr402Pattern + `|额度已?(?:用完|耗尽|满|不足|达到上限)|配额(?:不足|已?用完|已?耗尽|已?满)|余额不足|积分不足)`)

// genericLimitReachedRe catches generic "limit reached" messages (e.g.
// "rate/usage limit reached", "plan limit reached") while transientRateBurstRe
// excludes short per-second/per-minute RPM/TPM burst limits that are still
// eligible for short backoff retry.
var (
	genericLimitReachedRe = regexp.MustCompile(`(?i)\blimit\s+reached\b`)
	transientRateBurstRe  = regexp.MustCompile(`(?i)(?:requests?\s+per\s+(?:min(?:ute)?|sec(?:ond)?)|tokens?\s+per\s+(?:min(?:ute)?|sec(?:ond)?)|\b(?:rpm|tpm|qps)\b|try\s+again\s+in\s+\d+\s*s(?:ec(?:ond)?s?)?\b)`)
	quotaResetInRe        = regexp.MustCompile(`(?i)\bresets?\s+in\s+(\d+\s*(?:d|days?|h|hrs?|hours?|m|mins?|minutes?)(?:\s*,?\s*(?:and\s+)?\d+\s*(?:h|hrs?|hours?|m|mins?|minutes?|s|secs?|seconds?))?)`)
	quotaResetParenInRe   = regexp.MustCompile(`(?i)\bresets?\s*\(\s*(?:in\s+)?(\d+\s*(?:d|days?|h|hrs?|hours?|m|mins?|minutes?)(?:\s*,?\s*(?:and\s+)?\d+\s*(?:h|hrs?|hours?|m|mins?|minutes?|s|secs?|seconds?))?)\s*\)`)
	quotaResetAtRe        = regexp.MustCompile(`(?i)\bresets?\s+(?:at\s+)?(\d{1,2}(?::\d{2})?\s*(?:am|pm)(?:\s+[A-Z]{2,5})?|\d{1,2}:\d{2}(?:\s+[A-Z]{2,5})?)`)
	quotaResetParenAtRe   = regexp.MustCompile(`(?i)\bresets?\s*\(\s*(?:at\s+)?(\d{1,2}(?::\d{2})?\s*(?:am|pm)(?:\s+[A-Z]{2,5})?|\d{1,2}:\d{2}(?:\s+[A-Z]{2,5})?)\s*\)`)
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
	stripped := stripTimeBudgetPhrases(s)
	if genericLimitReachedRe.MatchString(stripped) && !transientRateBurstRe.MatchString(s) && !workerHardQuotaNegEnRe.MatchString(stripped) {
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
	if m := quotaResetParenInRe.FindStringSubmatch(s); len(m) > 1 {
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
	if m := quotaResetParenAtRe.FindStringSubmatch(s); len(m) > 1 {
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
	workerHardQuotaContextRe = regexp.MustCompile(`(?i)(?:429|api\s*error|error\s*[:：]|请求失败|request\s+failed|` + hardBudgetOr402Pattern + `)`)
	// workerStartupQuotaContextRe matches deterministic CLI fatal/error context
	// emitted during worker initialization (before any assistant turn exists).
	workerStartupQuotaContextRe = regexp.MustCompile(`(?i)(?:429|api\s*error|error\s*[:：]|fatal\s*[:：]|rpc\s+error|⚠\s*error|请求失败|request\s+failed|insufficient[_\s-]+quota|resource_exhausted|quota[_\s-]+exceeded|credit\s+balance|` + hardBudgetOr402Pattern + `)`)
)

// WorkerQuotaExhaustedError reports deterministic (non-retryable) quota
// exhaustion detected while initializing or starting a worker, carrying
// structured metadata so the Hub aborts fast instead of waiting out startup
// timeouts and gives the Router actionable engine-switch context.
type WorkerQuotaExhaustedError struct {
	Kind      string         `json:"kind"`
	Reason    string         `json:"reason"`
	ResetHint quotaResetHint `json:"reset_hint,omitempty"`
	Phase     string         `json:"phase,omitempty"`
}

func (e *WorkerQuotaExhaustedError) Error() string {
	if e == nil {
		return ""
	}
	msg := strings.TrimSpace(e.Reason)
	if msg == "" {
		msg = "quota exhausted"
	}
	phase := orStr(strings.TrimSpace(e.Phase), "startup")
	if e.ResetHint.Text != "" {
		return fmt.Sprintf("%s quota exhausted during %s (resets %s): %s", orStr(e.Kind, "worker"), phase, e.ResetHint.Text, msg)
	}
	return fmt.Sprintf("%s quota exhausted during %s: %s", orStr(e.Kind, "worker"), phase, msg)
}

func workerQuotaTriggerMeta(w *Worker, kind, summary string, reset quotaResetHint, phase string) map[string]string {
	meta := workerTriggerMeta(w, workerTriggerError, summary)
	meta["error_kind"] = "quota_exhausted"
	meta["quota_exhausted"] = "true"
	meta["non_retryable"] = "true"
	if canon := canonicalEngineKind(kind); canon != "" {
		meta["engine"] = canon
	}
	if phase != "" {
		meta["phase"] = phase
	}
	if reset.Text != "" {
		meta["reset_hint"] = reset.Text
	}
	return meta
}

func lineEchoesIgnoreSpan(line string, spans []string) bool {
	normLine := strings.ToLower(strings.Join(strings.Fields(line), " "))
	if normLine == "" {
		return false
	}
	for _, raw := range spans {
		normSpan := strings.ToLower(strings.Join(strings.Fields(raw), " "))
		if len(normSpan) < 12 {
			continue
		}
		if strings.Contains(normLine, normSpan) || (len(normLine) >= 16 && strings.Contains(normSpan, normLine)) {
			return true
		}
	}
	return false
}

// classifyWorkerAPIError classifies a raw detected API error line as retryable
// (transient 5xx/overload/stream/connection reset and region-restricted 400
// proxy egress drift using the unified workerRetryWait backoff, or 429/RPM
// rate-limit with longer RPM-window backoff) or non-retryable (400/401/403/404/
// 422/auth/invalid model/quota/context window/bare exceeded retry limit without
// 429 or 5xx/generic FAILED_PRECONDITION).
func classifyWorkerAPIError(msg string) workerAPIError {
	clean := clip(trimWorkerErrorLine(msg), 200)
	if clean == "" {
		return workerAPIError{}
	}
	// Region-restricted 400 errors (e.g. FAILED_PRECONDITION + User location is
	// not supported) often stem from transient proxy node drift: treat them as
	// ordinary retryable transient errors on the unified workerRetryWait curve.
	if isRegionRestrictedError(clean) {
		return workerAPIError{Message: clean, Retryable: true}
	}
	// Deterministic content moderation / safety / copyright-recitation blocks
	// reproduce 100% on the same prefix and must never consume backoff retries.
	if isWorkerContentBlockedError(clean) {
		return workerAPIError{Message: clean, Kind: engineFailRefusal, Retryable: false, ContentBlocked: true}
	}
	// Upstream transient NOT_FOUND (code 404) for a requested entity gets at most
	// one short-backoff retry before failing immediately to wake the router; all
	// other 404 errors fall through to workerNonRetryableRe.
	if isTransientNotFoundError(clean) {
		return workerAPIError{Message: clean, Retryable: true, MaxRetries: 1}
	}
	// Permanent auth/model/quota/context failures never benefit from backoff retries.
	if matchesWorkerNonRetryable(clean) || isQuotaExhaustedError(clean) {
		kind := ""
		if isHardBudgetOr402Error(clean) || isQuotaExhaustedError(clean) {
			kind = engineFailQuota
		}
		return workerAPIError{Message: clean, Kind: kind, Retryable: false}
	}
	// Transient HTTP 429 / RPM rate-limit errors (including CLI "exceeded retry
	// limit, last status: 429 Too Many Requests" exits without Retry-After) use
	// longer RPM-window backoff retries to preserve worker context.
	if isWorkerRateLimitError(clean) {
		return workerAPIError{Message: clean, Kind: engineFailRateLimit, Retryable: true, RateLimit: true}
	}
	// Explicit transient HTTP 529 / overload, stream-cut/EOF, 5xx, time-budget
	// timeout, or network/transport errors.
	if workerRetryableRe.MatchString(clean) || isTimeBudgetTimeoutError(clean) {
		kind := classifyEngineFailureKind(clean)
		return workerAPIError{
			Message:   clean,
			Kind:      kind,
			Retryable: true,
			Network:   networkTransportErrRe.MatchString(clean),
		}
	}
	// Other matched API errors (e.g. generic FAILED_PRECONDITION, bare
	// "exceeded retry limit" without 429/5xx context, RESOURCE_EXHAUSTED
	// without rate-limit/429 context, generic API Error) fail immediately so the
	// router can intervene instead of stalling.
	return workerAPIError{Message: clean, Kind: classifyEngineFailureKind(clean), Retryable: false}
}
