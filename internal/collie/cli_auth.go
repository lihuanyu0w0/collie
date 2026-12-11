package collie

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// cliAuthSpec describes how a human signs in to an underlying agent CLI in
// their terminal — distinct from signing in to Collie itself.
type cliAuthSpec struct {
	WebKind     string
	DisplayName string
	Bin         string
	LoginCmd    string
}

func cliAuthSpecFor(kind string) cliAuthSpec {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case "antigravity", "agy":
		// Antigravity CLI (v1.5+) rejects `agy auth login` (exit 2) and opens
		// its interactive sign-in flow when launched directly as `agy`.
		return cliAuthSpec{
			WebKind:     "antigravity",
			DisplayName: "Antigravity",
			Bin:         "agy",
			LoginCmd:    "agy",
		}
	case "claude":
		return cliAuthSpec{
			WebKind:     "claude",
			DisplayName: "Claude Code",
			Bin:         "claude",
			LoginCmd:    "claude auth login",
		}
	case "codex":
		return cliAuthSpec{
			WebKind:     "codex",
			DisplayName: "Codex",
			Bin:         "codex",
			LoginCmd:    "codex login",
		}
	case "cursor", "cursor-agent":
		return cliAuthSpec{
			WebKind:     "cursor",
			DisplayName: "Cursor",
			Bin:         "cursor-agent",
			LoginCmd:    "cursor-agent login",
		}
	case "pi":
		return cliAuthSpec{
			WebKind:     "pi",
			DisplayName: "Pi",
			Bin:         "pi",
			LoginCmd:    "pi",
		}
	case "omp", "oh-my-pi":
		return cliAuthSpec{
			WebKind:     "omp",
			DisplayName: "Oh My Pi",
			Bin:         "omp",
			LoginCmd:    "omp",
		}
	default:
		canon := kinds[k]
		if canon == "" {
			canon = k
		}
		name := agentNames[canon]
		if name == "" {
			name = kind
		}
		bin := binForKind(canon)
		if bin == "" {
			bin = canon
		}
		return cliAuthSpec{
			WebKind:     normalizeRouterWebKind(kind),
			DisplayName: name,
			Bin:         bin,
			LoginCmd:    bin,
		}
	}
}

// CLIAuthRequiredError reports that an underlying agent CLI stopped on an
// interactive sign-in screen or OAuth browser-wait prompt instead of becoming
// ready. Distinct from Collie's own web/device authentication.
type CLIAuthRequiredError struct {
	Kind    string
	Reason  string
	Rule    string
	Waiting bool
}

func (e *CLIAuthRequiredError) Error() string {
	if e == nil {
		return ""
	}
	spec := cliAuthSpecFor(e.Kind)
	reason := strings.TrimSpace(e.Reason)
	if reason == "" {
		reason = "not signed in"
	}
	return fmt.Sprintf("underlying %s CLI (%s) is not signed in: %s", spec.DisplayName, spec.Bin, reason)
}

// cliAuthWall holds a matched interactive CLI sign-in screen or OAuth wait.
type cliAuthWall struct {
	Reason  string
	Rule    string // normalized rule name for sanitized cross-session summaries
	Waiting bool   // true when stuck waiting on an OAuth browser redirect ("Signing in...")
}

const (
	cliAuthRuleOAuthWait     = "oauth_wait"
	cliAuthRuleLoginTimeout  = "login_timeout"
	cliAuthRuleLoginBanner   = "login_banner"
	cliAuthRuleLoginSelector = "login_selector"
	cliAuthRuleSignInChooser = "signin_chooser"
	cliAuthRuleNotLoggedIn   = "not_logged_in"
	cliAuthRuleGeneric       = "cli_auth_required"
)

// cliAuthDetectOptions carries session context for detectCLIAuthWallEx so
// prompts/triggers delivered by Collie itself never self-trigger auth detection.
type cliAuthDetectOptions struct {
	// IgnoreSpans holds recently delivered prompt/trigger payloads for this
	// pane; matching lines and hard-wrapped continuations are excluded.
	IgnoreSpans []string
	// AnchorAfterRouterPrompt skips lines up through the latest Collie router
	// prompt delivery marker/footer so only fresh CLI output is scanned.
	AnchorAfterRouterPrompt bool
}

var (
	// Unambiguous CLI-level sign-in banners that never appear in ordinary tool
	// approval prompts or normal assistant replies.
	cliAuthBannerRe = regexp.MustCompile(`(?i)(` +
		`welcome\s+to\s+the\s+antigravity\s+cli\.?\s+you\s+are\s+currently\s+not\s+signed\s+in|` +
		`you\s+are\s+currently\s+not\s+signed\s+in|` +
		`please\s+sign\s+in\s+to\s+(?:view|continue|use)|` +
		`launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|` +
		`authentication\s+required\.?\s+please\s+visit\s+the\s+url\s+to\s+log\s*in|` +
		`login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired)\b|` +
		`(?:your\s+)?(?:login|session|oauth\s+token)\s+(?:has\s+)?(?:expired|timed?\s*out|reached\s+its\s+time\s+limit)\b|` +
		`(?:please\s+)?(?:run|type|use)\s+/login\b|` +
		`run\s+['"]?(?:claude\s+auth\s+login|codex\s+login|(?:cursor-)?agent\s+login|pi\s+auth\s+login)['"]?|` +
		`no\s+api\s+key(?:\s+(?:found|configured|for|set))\b|` +
		`登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期))|请重新登录` +
		`)`)

	// Full-sentence CLI banners that remain unmistakable even when preceded by
	// a short prefix (such as "Error: " or a status icon). Shorter phrases like
	// "/login" or "Login reached its time limit" require a structured error lead
	// (workerSummaryLeadRe) so prose or task prompts discussing them never trip.
	cliAuthStrongBannerRe = regexp.MustCompile(`(?i)(` +
		`welcome\s+to\s+the\s+antigravity\s+cli\.?\s+you\s+are\s+currently\s+not\s+signed\s+in|` +
		`you\s+are\s+currently\s+not\s+signed\s+in|` +
		`please\s+sign\s+in\s+to\s+(?:view|continue|use)|` +
		`launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|` +
		`authentication\s+required\.?\s+please\s+visit\s+the\s+url\s+to\s+log\s*in` +
		`)`)

	// Anchored variant used on assistant response bullets (⏺ / ● / ⎿) so a
	// normal assistant prose bullet quoting a banner phrase mid-sentence opens
	// inAssistantReply instead of tripping as a CLI auth banner.
	cliAuthStrongBannerLeadRe = regexp.MustCompile(`(?i)^(?:` +
		`welcome\s+to\s+the\s+antigravity\s+cli\.?\s+you\s+are\s+currently\s+not\s+signed\s+in|` +
		`you\s+are\s+currently\s+not\s+signed\s+in|` +
		`please\s+sign\s+in\s+to\s+(?:view|continue|use)|` +
		`launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|` +
		`authentication\s+required\.?\s+please\s+visit\s+the\s+url\s+to\s+log\s*in` +
		`)`)

	// Paired cues for TUI login-method selectors (Antigravity, Claude Code, Codex, Cursor, Gemini, Pi, Oh My Pi).
	cliAuthSelectHeaderRe = regexp.MustCompile(`(?i)(?:select\s+(?:login|auth)\s+method|choose\s+(?:a\s+)?(?:login|auth)\s+method|choose\s+how\s+to\s+sign\s+in|how\s+would\s+you\s+like\s+to\s+sign\s+in|sign\s+in\s+to\s+(?:antigravity|claude|codex|cursor|gemini|pi|oh\s+my\s+pi|omp))`)
	cliAuthSelectOptionRe = regexp.MustCompile(`(?i)(?:google\s+oauth|use\s+a\s+google\s+cloud\s+project|use\s+gemini\s+api\s+key|claude\s+account(?:\s+with\s+subscription)?|anthropic\s+console\s+account|sign\s+in\s+with\s+chatgpt|sign\s+in\s+with\s+api\s+key|use\s+(?:an?\s+)?api\s+key|device\s+code|login\s+with\s+google)`)

	// Paired cues for Codex / Claude welcome sign-in screens without a "Select login method" title.
	cliAuthWelcomeSignInRe = regexp.MustCompile(`(?i)(?:sign\s+in\s+with\s+chatgpt)`)
	cliAuthAPIKeyOptionRe  = regexp.MustCompile(`(?i)(?:sign\s+in\s+with\s+api\s+key|use\s+api\s+key|provide\s+your\s+own\s+api\s+key)`)

	// Paired cues for an interactive OAuth browser-wait screen ("Signing in...
	// Your browser should open automatically. If not: https://.../oauth2/auth?...").
	cliAuthWaitingHeaderRe = regexp.MustCompile(`(?i)(?:signing\s+in\.{0,3}|opening\s+(?:your\s+)?browser\s+to\s+(?:sign|log)\s*in|waiting\s+for\s+(?:browser\s+)?(?:authentication|sign[- ]?in|login)|browser\s+didn'?t\s+open|your\s+browser\s+should\s+open\s+automatically)`)
	cliAuthOAuthURLRe      = regexp.MustCompile(`(?i)(?:https?://[^\s]*(?:/o/oauth2/auth|/oauth/authorize|/oauth2/auth|/device|accounts\.google\.com/o/oauth|claude\.ai/oauth|auth\.openai\.com)|your\s+browser\s+should\s+open\s+automatically)`)

	// Standalone "Not logged in" / "Not signed in" paired with a CLI login hint.
	cliAuthNotLoggedRe = regexp.MustCompile(`(?i)\b(?:not\s+logged\s+in|not\s+signed\s+in)\b`)
	cliAuthLoginCueRe  = regexp.MustCompile(`(?i)(?:/login\b|auth\s+login|codex\s+login|cursor-agent\s+login|sign\s+in|log\s*in|oauth)`)

	// Timeout/expiry qualifier for mapping banner hits to login_timeout vs login_banner.
	cliAuthTimeoutRuleRe = regexp.MustCompile(`(?i)(?:time\s+limit|timed?\s*out|expired|登录(?:超时|已?过期|已?失效|态已?(?:失效|过期)|状态已?(?:失效|过期)))`)

	// Used to classify whether an auth RouterErrorView specifically represents
	// "underlying CLI not signed in yet" versus an expired token / 401.
	cliAuthNotSignedInRe = regexp.MustCompile(`(?i)(?:not\s+signed\s+in|not\s+logged\s+in|select\s+login\s+method|signing\s+in\.\.\.|your\s+browser\s+should\s+open\s+automatically|launch\s+the\s+cli\s+without\s+arguments\s+to\s+sign\s+in|authentication\s+required\.?\s+please\s+visit|please\s+sign\s+in|(?:please\s+)?(?:run|type|use)\s+/login\b|pi\s+auth\s+login\b|no\s+api\s+key(?:\s+(?:found|configured|for|set))\b|login\s+(?:reached\s+its\s+time\s+limit|timed?\s*out|expired)\b|尚未登录|未登录|登录(?:超时|已?过期|已?失效)|请重新登录)`)
)

var (
	cliAuthCodeLineRe   = regexp.MustCompile(`^(?://|/\*|\*\s|\+|-\s|\d+\s*[:│|-]\s|["'\x60])`)
	cliAuthMenuChoiceRe = regexp.MustCompile(`^[❯›>]\s*\d+[.)]\s`)
	// Matches detector/test source code lines, regex literals with metacharacters,
	// grep/ripgrep file:line: output, and multi-alternation search patterns.
	cliAuthRegexSourceRe          = regexp.MustCompile(`(?:regexp\.MustCompile\(|\\s[+*?]|\\S[+*?]|\\b|\\d[+*?]|\\w[+*?]|\(\?[imsU-]*:|\(\?i\)|[^\s|]+\|[^\s|]+\|[^\s|]+)`)
	cliAuthGrepLineRe             = regexp.MustCompile(`^(?:[A-Za-z0-9_./-]+\.[A-Za-z0-9_+-]+:\d+(?::\d+)?[:-]|[A-Za-z0-9_./-]+/[A-Za-z0-9_./-]+:\d+[:-])`)
	cliAuthTriggerHdrRe           = regexp.MustCompile(`^#t\d+\s*·`)
	cliAuthWorkerRelayRe          = regexp.MustCompile(`(?i)^worker\s+\S+\s+(?:stopped\s+(?:because|on\s+an\s+)|is\s+blocked\s+on\s+a\s+dialog|failed(?:\s+to\s+start)?\s*:|finished\s+a\s+turn)`)
	cliAuthRelayMetaRe            = regexp.MustCompile(`(?i)(?:^\s*(?:[❯›>]\s*)?\[collie\]\s+\d+\s+new\s+event|^\s*report\s+from\s+\S+\s*:|^\s*local\s+collaboration\s+notes\b|^\s*\[approval_token:|^\s*quoted\s+context:|^\s*follow-ups?\s*\(|^\s*ref\s+#t\d+\s*:|\(screen:\s|\(summary:\s*rule=|\(this\s+is\s+the\s+cli\s+(?:login|account),\s*not\s+collie\s+itself\)|do\s+not\s+retry\s+\S+\s+or\s+answer\s+|this\s+is\s+the\s+underlying\s+.+\s+cli\s+\([^)]+\)\s+(?:login|account)\s+on\s+that\s+machine|你已登录\s*Collie，但底层|底层\s+.+\s+CLI（[^）]+）尚未登录)`)
	cliAuthRouterFootRe           = regexp.MustCompile("(?i)^use\\s+`[^`]*\\breply`\\s+only\\s+when\\s+the\\s+human\\s+needs\\s+a\\s+response\\b")
	cliAuthRouterFootStartRe      = regexp.MustCompile("(?i)^use\\s+`")
	cliAuthLegacyReplyFootRe      = regexp.MustCompile("(?i)^reply\\s+with\\s+`?(?:[^\\s`]+\\s+)?reply`?(?:\\b|[.\\s]|$)")
	cliAuthLegacyReplyFootStartRe = regexp.MustCompile(`(?i)^reply\s+with\b`)
	cliAuthLegacyFootTailRe       = regexp.MustCompile(`(?i)^\(usually\s*[≤<=]\s*\d+\s*chars?\s+for\s+plain\s+updates\)\.?$`)
	topLevelCollieBatchHdrRe      = regexp.MustCompile(`^\[collie\]\s+\d+\s+new\s+events?\b`)
	cliAuthUnindentedLeadRe       = regexp.MustCompile(`(?i)^(?:signing\s+in\.{0,3}|opening\s+(?:your\s+)?browser\s+to\s+(?:sign|log)\s*in|waiting\s+for\s+(?:browser\s+)?(?:authentication|sign[- ]?in|login)|choose\s+(?:a\s+)?(?:login|auth)\s+method|choose\s+how\s+to\s+sign\s+in|how\s+would\s+you\s+like\s+to\s+sign\s+in|sign\s+in\s+to\s+(?:antigravity|claude|codex|cursor|gemini|pi|oh\s+my\s+pi|omp)|sign\s+in\s+with\s+chatgpt)\b`)
	cliAuthUnindentedErrCodeRe    = regexp.MustCompile(`(?i)^(?:400|401|403|429|500|502|503|504|529)\s+(?:resource_exhausted|rate[\s_-]*limit(?:ed|_error|exceeded)?|too\s+many\s+requests|overloaded(?:_error)?|unauthori[sz]ed|unauthenticated|forbidden|permission_denied|failed_precondition|bad[\s_-]+gateway|service[\s_-]+unavailable|gateway[\s_-]+timeout|internal[\s_-]+server[\s_-]+error|unavailable)\b`)
	cliAuthNotLoggedLeadRe        = regexp.MustCompile(`(?i)^(?:not\s+logged\s+in|not\s+signed\s+in|please\s+sign\s+in|authentication\s+required)\b`)
	cliAuthStatusFooterRe         = regexp.MustCompile(`(?i)^\s*(?:\?\s*for shortcuts\b|.*%\s+left\b|.*shift\+tab\s+to\s+cycle\b|.*ask\s+codex\s+to\s+do\s+anything\b)`)
	cliAuthEscFooterRe            = regexp.MustCompile(`(?i)(?:\([^)]*\besc\s+to\s+(?:interrupt|cancel)\b|[·•]\s*esc\s+to\s+(?:interrupt|cancel)\b|^esc\s+to\s+(?:interrupt|cancel)(?:\s{2,}|\s*[·•]|$))`)
)

func isCodeOrDiffLine(s string) bool {
	return cliAuthCodeLineRe.MatchString(strings.TrimSpace(s))
}

func isDetectorSourceOrGrepLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	if cliAuthGrepLineRe.MatchString(t) || cliAuthRegexSourceRe.MatchString(t) {
		return true
	}
	// Tool invocation lines rendered with checkmark/cross prefixes (e.g. "✓ Bash: ...", "✗ Command: ...").
	if isToolCallHeaderLine(t) {
		return true
	}
	return false
}

func stripTopLevelPromptGlyph(raw string) (rest string, hadGlyph bool, ok bool) {
	if raw == "" || raw[0] == ' ' || raw[0] == '\t' {
		return "", false, false
	}
	t := strings.TrimSpace(raw)
	for _, g := range []string{"❯ ", "› ", "> "} {
		if strings.HasPrefix(t, g) {
			return strings.TrimSpace(strings.TrimPrefix(t, g)), true, true
		}
	}
	return t, false, true
}

func isLegacyRouterFooterLine(raw string) bool {
	rest, _, ok := stripTopLevelPromptGlyph(raw)
	if !ok || rest == "" {
		return false
	}
	return cliAuthRouterFootRe.MatchString(rest) || cliAuthLegacyReplyFootRe.MatchString(rest)
}

func isTopLevelCollieHeaderLine(raw string) bool {
	rest, hadGlyph, ok := stripTopLevelPromptGlyph(raw)
	if !ok || rest == "" {
		return false
	}
	if topLevelCollieBatchHdrRe.MatchString(rest) ||
		strings.HasPrefix(rest, routerRetryMark) ||
		strings.HasPrefix(rest, "[collie] Handover.") {
		return true
	}
	// ACP bridges (Cursor / Pi / OMP) echo single-line turn anchors as "> [collie] ...".
	if hadGlyph && strings.HasPrefix(raw, "> ") && strings.HasPrefix(rest, "[collie] ") {
		return true
	}
	return false
}

func isCollieWorkerRelayStart(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	return strings.HasPrefix(trimmed, "report from ") ||
		strings.HasPrefix(trimmed, workerBriefFooterHeading) ||
		strings.HasPrefix(trimmed, "Follow-up (ref #") ||
		strings.HasPrefix(trimmed, "Follow-ups (")
}

func isCollieRelayEnvelopeStart(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	unpref := strings.TrimSpace(strings.TrimLeft(t, "❯›> "))
	return topLevelCollieBatchHdrRe.MatchString(unpref) ||
		strings.HasPrefix(unpref, routerRetryMark) ||
		strings.HasPrefix(unpref, "[collie] Handover.") ||
		cliAuthTriggerHdrRe.MatchString(unpref) ||
		isCollieWorkerRelayStart(unpref)
}

func isCollieRelayOrMetaLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	if isCollieRelayEnvelopeStart(t) || cliAuthRouterFootRe.MatchString(t) {
		return true
	}
	unpref := strings.TrimSpace(strings.TrimLeft(t, "❯›> "))
	return cliAuthWorkerRelayRe.MatchString(unpref) || cliAuthRelayMetaRe.MatchString(t)
}

func isRouterPromptAnchorLine(s string) bool {
	return isLegacyRouterFooterLine(s) || isTopLevelCollieHeaderLine(s)
}

func stripLeadingSpinnerRune(trimmed string) (rest string, isBraille, hadSpinner bool) {
	if trimmed == "" {
		return "", false, false
	}
	r, size := utf8.DecodeRuneInString(trimmed)
	braille := r >= 0x2800 && r <= 0x28FF
	spinner := braille || r == '◐' || r == '◓' || r == '◑' || r == '◒' || r == '⏳' || r == '🔄' ||
		r == '✻' || r == '✶' || r == '✳' || r == '✢' || r == '·'
	if !spinner {
		return trimmed, false, false
	}
	tail := trimmed[size:]
	if tail != "" && tail[0] != ' ' && tail[0] != '\t' {
		return trimmed, false, false
	}
	return strings.TrimSpace(tail), braille, true
}

func isUnindentedHardErrorOrAuthStart(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	if hasExplicitErrorPrefix(trimmed) {
		return true
	}
	if agentErrPrefixRe.MatchString(trimmed) ||
		workerSummaryLeadRe.MatchString(trimmed) ||
		routerAssistantFatalLeadRe.MatchString(trimmed) ||
		cliAuthStrongBannerLeadRe.MatchString(trimmed) ||
		cliAuthUnindentedLeadRe.MatchString(trimmed) ||
		cliAuthUnindentedErrCodeRe.MatchString(trimmed) ||
		cliAuthNotLoggedLeadRe.MatchString(trimmed) {
		return true
	}
	if rest, isBraille, hadSpinner := stripLeadingSpinnerRune(trimmed); hadSpinner {
		if isBraille {
			return true
		}
		if rest != "" && (cliAuthWaitingHeaderRe.MatchString(rest) ||
			cliAuthStrongBannerLeadRe.MatchString(rest) ||
			cliAuthUnindentedLeadRe.MatchString(rest) ||
			cliAuthNotLoggedLeadRe.MatchString(rest)) {
			return true
		}
	}
	return false
}

func isUnindentedCLIErrorOrAuthStart(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "⎿") {
		return true
	}
	return isUnindentedHardErrorOrAuthStart(trimmed)
}

func isUnindentedEnvelopeBoundaryLine(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	return isRouterPromptChromeLine(trimmed) ||
		isUserPromptInputLine(trimmed) ||
		isToolCallHeaderLine(trimmed) ||
		isCLIAuthFooterLine(trimmed) ||
		isUnindentedCLIErrorOrAuthStart(trimmed)
}

func isUserPromptInputLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	if cliAuthMenuChoiceRe.MatchString(t) {
		return false
	}
	return strings.HasPrefix(t, "❯ ") || strings.HasPrefix(t, "› ") || strings.HasPrefix(t, "> ") || t == "❯" || t == "›" || t == ">"
}

func isCLIAuthFooterLine(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	return cliAuthStatusFooterRe.MatchString(t) || cliAuthEscFooterRe.MatchString(t)
}

// parseCodeFenceLine parses a markdown fenced code block delimiter (``` or ~~~).
func parseCodeFenceLine(s string) (marker byte, length int, info string, ok bool) {
	t := strings.TrimSpace(s)
	if len(t) < 3 {
		return 0, 0, "", false
	}
	ch := t[0]
	if ch != '`' && ch != '~' {
		return 0, 0, "", false
	}
	n := 0
	for n < len(t) && t[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	return ch, n, strings.TrimSpace(t[n:]), true
}

func normalizeSpanText(s string) string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(s)))
	if len(fields) == 0 {
		return ""
	}
	return strings.Join(fields, " ")
}

type cliAuthSpanMatcher struct {
	fullSpans               []string
	exactLine               map[string]bool
	skipStandaloneAuthLines bool
	prevNorm                string
	prevHit                 bool
}

func newCLIAuthSpanMatcher(spans []string) *cliAuthSpanMatcher {
	return newCLIAuthSpanMatcherEx(spans, false)
}

func newCLIAuthSpanMatcherEx(spans []string, skipStandaloneAuthLines bool) *cliAuthSpanMatcher {
	if len(spans) == 0 {
		return nil
	}
	m := &cliAuthSpanMatcher{
		exactLine:               map[string]bool{},
		skipStandaloneAuthLines: skipStandaloneAuthLines,
	}
	for _, sp := range spans {
		if strings.TrimSpace(sp) == "" {
			continue
		}
		if full := normalizeSpanText(sp); len([]rune(full)) >= 12 {
			m.fullSpans = append(m.fullSpans, full)
		}
		for _, ln := range strings.Split(strings.ReplaceAll(sp, "\r\n", "\n"), "\n") {
			if nl := normalizeSpanText(ln); len([]rune(nl)) >= 8 {
				m.exactLine[nl] = true
			}
		}
	}
	if len(m.fullSpans) == 0 && len(m.exactLine) == 0 {
		return nil
	}
	return m
}

func (m *cliAuthSpanMatcher) matchLine(line string) bool {
	if m == nil {
		return false
	}
	stripped := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "❯›>│┃ "))
	norm := normalizeSpanText(stripped)
	if norm == "" {
		m.prevNorm = ""
		m.prevHit = false
		return false
	}
	if m.skipStandaloneAuthLines && !m.prevHit && looksLikeStandaloneCLIAuthOrErrLine(stripped) {
		m.prevNorm = ""
		m.prevHit = false
		return false
	}
	nRunes := len([]rune(norm))
	matched := false
	if nRunes >= 8 && m.exactLine[norm] {
		matched = true
	}
	if !matched && nRunes >= 12 {
		for _, fs := range m.fullSpans {
			if strings.Contains(fs, norm) {
				matched = true
				break
			}
		}
	}
	if !matched && m.prevHit && m.prevNorm != "" && nRunes >= 3 {
		withSpace := m.prevNorm + " " + norm
		joined := m.prevNorm + norm
		for _, fs := range m.fullSpans {
			if strings.Contains(fs, withSpace) || strings.Contains(fs, joined) {
				matched = true
				break
			}
		}
	}
	m.prevNorm = norm
	m.prevHit = matched
	return matched
}

func compactRunes(s string) []rune {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if !unicode.IsSpace(r) {
			out = append(out, r)
		}
	}
	return out
}

func runesHasPrefix(s, prefix []rune) bool {
	if len(prefix) > len(s) {
		return false
	}
	for i := range prefix {
		if s[i] != prefix[i] {
			return false
		}
	}
	return true
}

func indexRunesFrom(haystack, needle []rune, from int) int {
	if len(needle) == 0 || from < 0 || from+len(needle) > len(haystack) {
		return -1
	}
	limit := len(haystack) - len(needle)
	first := needle[0]
	for i := from; i <= limit; i++ {
		if haystack[i] != first {
			continue
		}
		if runesHasPrefix(haystack[i:], needle) {
			return i
		}
	}
	return -1
}

// compactRunesAfterTUIPrefix strips optional TUI frame/prompt chrome (a box
// border `│`/`┃` and/or a single leading `❯`/`›`/`>` prompt glyph) when that
// prefix does not match expectedNext in the delivered prompt.
func compactRunesAfterTUIPrefix(raw string, expectedNext rune) (runes []rune, blankBox bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, false
	}
	stripped := false
	// Optional vertical box border (`│ ... │` / `┃ ... ┃`).
	if r, size := utf8.DecodeRuneInString(s); (r == '│' || r == '┃') && r != expectedNext {
		s = strings.TrimSpace(s[size:])
		if strings.HasSuffix(s, "│") || strings.HasSuffix(s, "┃") {
			s = strings.TrimSpace(strings.TrimRight(s, "│┃"))
		}
		stripped = true
		if s == "" {
			return nil, true
		}
	}
	// Optional single prompt glyph (`❯ `, `› `, `> `) before the delivered text.
	if r, size := utf8.DecodeRuneInString(s); (r == '❯' || r == '›' || r == '>') && r != expectedNext {
		rest := s[size:]
		if rest == "" || rest[0] == ' ' || rest[0] == '\t' {
			s = strings.TrimSpace(rest)
			stripped = true
		}
	}
	if !stripped {
		return nil, false
	}
	return compactRunes(s), false
}

func leadingIndentCols(raw string) int {
	cols := 0
	for _, r := range raw {
		switch r {
		case ' ':
			cols++
		case '\t':
			cols += 4
		default:
			return cols
		}
	}
	return cols
}

func displayRuneWidth(r rune) int {
	if r == '\t' {
		return 4
	}
	if unicode.In(r, unicode.Han, unicode.Hangul, unicode.Hiragana, unicode.Katakana) ||
		(r >= 0x3000 && r <= 0x303F) || (r >= 0xFF01 && r <= 0xFF60) || (r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1FAFF) {
		return 2
	}
	return 1
}

func displayCols(s string) int {
	cols := 0
	for _, r := range s {
		cols += displayRuneWidth(r)
	}
	return cols
}

func firstWordCols(trimmed string) int {
	if trimmed == "" {
		return 0
	}
	cols := 0
	for _, r := range trimmed {
		if unicode.IsSpace(r) {
			break
		}
		cols += displayRuneWidth(r)
	}
	return cols
}

func endsWithWrapPunct(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	switch trimmed[len(trimmed)-1] {
	case '\\', '|', ',', ':', '=', '/', '-', '(', '{', '[':
		return true
	}
	return false
}

// inferredScreenWrapWidth estimates the terminal wrap width from actual
// wrapped line pairs (for narrow terminals 24..51 cols) or wide lines (>=52
// cols), avoiding false wrap inference from two unrelated short lines of
// similar length.
func inferredScreenWrapWidth(rawLines []string) int {
	maxPairW := 0
	maxWideW := 0
	for i, raw := range rawLines {
		r := strings.TrimRight(raw, " \t")
		t := strings.TrimSpace(r)
		if t == "" || strings.Trim(t, "─━═-_=*·•") == "" {
			continue
		}
		w := displayCols(r)
		if w >= 52 && w > maxWideW {
			maxWideW = w
		}
		if i+1 < len(rawLines) {
			nextRaw := rawLines[i+1]
			nextTrim := strings.TrimSpace(nextRaw)
			if nextTrim != "" &&
				nextRaw == strings.TrimLeft(nextRaw, " \t") &&
				!isTopLevelCollieHeaderLine(nextRaw) &&
				!cliAuthTriggerHdrRe.MatchString(nextTrim) &&
				!isUnindentedEnvelopeBoundaryLine(nextTrim) &&
				w >= 24 && w > maxPairW {
				maxPairW = w
			}
		}
	}
	if maxPairW >= 24 {
		return maxPairW
	}
	return maxWideW
}

func prevLineWrappedAtMargin(prevRaw, prevTrim, nextTrim string, wrapW int) bool {
	if prevTrim == "" {
		return false
	}
	if hasUnclosedDelimiters(prevTrim) || endsWithWrapPunct(prevTrim) {
		return true
	}
	prevCols := displayCols(strings.TrimRight(prevRaw, " \t"))
	if wrapW >= 24 {
		if prevCols >= wrapW-1 {
			return true
		}
		if prevCols >= wrapW-12 && nextTrim != "" {
			if fw := firstWordCols(nextTrim); fw > 0 && prevCols+1+fw > wrapW {
				return true
			}
		}
	}
	return false
}

func prevLineWrappedIntoNext(prevRaw, prevTrim, nextTrim string, wrapW int) bool {
	if prevLineWrappedAtMargin(prevRaw, prevTrim, nextTrim, wrapW) {
		return true
	}
	return lineLooksHardWrapped(prevRaw, prevTrim)
}

func nextNonBlankContinuesEnvelope(rawLines []string, idx int) bool {
	for j := idx + 1; j < len(rawLines); j++ {
		raw := rawLines[j]
		t := strings.TrimSpace(raw)
		if t == "" {
			return false
		}
		if raw != strings.TrimLeft(raw, " \t") {
			return true
		}
		return cliAuthTriggerHdrRe.MatchString(t)
	}
	return false
}

// matchLegacyRouterFooterAt matches a pre-upgrade top-level router delivery
// footer (`Use \`... reply\` only when the human needs a response (usually ≤N
// chars for plain updates).` or legacy `Reply with ...`) even when hard-wrapped
// across multiple short-width terminal lines.
func matchLegacyRouterFooterAt(rawLines []string, start int) (end int, ok bool) {
	if start < 0 || start >= len(rawLines) {
		return -1, false
	}
	rest0, _, ok0 := stripTopLevelPromptGlyph(rawLines[start])
	if !ok0 || rest0 == "" {
		return -1, false
	}
	isUse := cliAuthRouterFootStartRe.MatchString(rest0)
	isReplyWith := cliAuthLegacyReplyFootStartRe.MatchString(rest0)
	if !isUse && !isReplyWith {
		return -1, false
	}
	joinedSp := rest0
	joinedTight := rest0
	matchedCore := cliAuthRouterFootRe.MatchString(rest0) || cliAuthLegacyReplyFootRe.MatchString(rest0)
	bestEnd := -1
	if matchedCore {
		bestEnd = start
	}
	for k := start + 1; k < len(rawLines) && k < start+6; k++ {
		raw := rawLines[k]
		t := strings.TrimSpace(raw)
		if t == "" || raw != strings.TrimLeft(raw, " \t") {
			break
		}
		if _, hadGlyph, _ := stripTopLevelPromptGlyph(raw); hadGlyph {
			break
		}
		if isTopLevelCollieHeaderLine(raw) || cliAuthTriggerHdrRe.MatchString(t) || isUnindentedEnvelopeBoundaryLine(t) {
			break
		}
		candSp := joinedSp + " " + t
		candTight := joinedTight + t
		if !matchedCore {
			if cliAuthRouterFootRe.MatchString(candSp) || cliAuthRouterFootRe.MatchString(candTight) ||
				cliAuthLegacyReplyFootRe.MatchString(candSp) || cliAuthLegacyReplyFootRe.MatchString(candTight) {
				matchedCore = true
				bestEnd = k
				joinedSp = candSp
				joinedTight = candTight
				continue
			}
			// Only keep accumulating before core match while still within the
			// known footer prefix structure (avoid swallowing arbitrary prose).
			lowCand := strings.ToLower(candSp)
			if isUse && (strings.Contains(lowCand, "reply") || strings.Contains(lowCand, "only") || strings.Count(candSp, "`") < 2) {
				joinedSp = candSp
				joinedTight = candTight
				continue
			}
			if isReplyWith && strings.Count(candSp, "`") < 2 {
				joinedSp = candSp
				joinedTight = candTight
				continue
			}
			break
		}
		// Core footer already matched: consume wrapped parenthetical tail
		// `(usually ≤N chars for plain updates).` cleanly, stopping once closed.
		if isUse {
			tailStart := strings.Index(strings.ToLower(joinedSp), "needs a response")
			if tailStart >= 0 {
				afterResp := strings.TrimSpace(joinedSp[tailStart+len("needs a response"):])
				if afterResp != "" && strings.Contains(afterResp, ")") {
					break
				}
				candTail := strings.TrimSpace(afterResp + " " + t)
				if afterResp == "" {
					candTail = t
				}
				if cliAuthLegacyFootTailRe.MatchString(candTail) {
					bestEnd = k
					joinedSp = candSp
					break
				}
				if strings.HasPrefix(strings.ToLower(candTail), "(usually") && !strings.Contains(candTail, ")") {
					bestEnd = k
					joinedSp = candSp
					continue
				}
			}
		}
		break
	}
	if !matchedCore || bestEnd < start {
		return -1, false
	}
	return bestEnd, true
}

func hasAnglePrefix(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if r, size := utf8.DecodeRuneInString(s); r == '│' || r == '┃' {
		s = strings.TrimSpace(s[size:])
	}
	return strings.HasPrefix(s, "> ")
}

func matchPromptAt(lineCompacts [][]rune, rawLines []string, startIdx int, target []rune, targetOffset int, requireAnglePrefix bool, maxStartIndent int) (endIdx int, nonEmptyMatched int, ok bool) {
	if startIdx < 0 || startIdx >= len(lineCompacts) {
		return -1, 0, false
	}
	if targetOffset == 0 {
		if requireAnglePrefix && !hasAnglePrefix(rawLines[startIdx]) {
			return -1, 0, false
		}
		if maxStartIndent >= 0 && leadingIndentCols(rawLines[startIdx]) > maxStartIndent {
			return -1, 0, false
		}
	}
	pos := targetOffset
	lastMatched := -1
	for i := startIdx; i < len(lineCompacts) && pos < len(target); i++ {
		lr := lineCompacts[i]
		if len(lr) == 0 {
			if lastMatched < 0 {
				return -1, 0, false
			}
			continue
		}
		cand := lr
		if !runesHasPrefix(target[pos:], cand) {
			alt, blankBox := compactRunesAfterTUIPrefix(rawLines[i], target[pos])
			if blankBox && lastMatched >= 0 {
				continue
			}
			if len(alt) == 0 || !runesHasPrefix(target[pos:], alt) {
				return -1, 0, false
			}
			cand = alt
		}
		pos += len(cand)
		lastMatched = i
		nonEmptyMatched++
	}
	if pos == len(target) && lastMatched >= startIdx {
		return lastMatched, nonEmptyMatched, true
	}
	return -1, 0, false
}

const (
	minDeliveredPromptMatchRunes = 8
	minScrolledSuffixMatchRunes  = 16
)

type deliveredTarget struct {
	runes              []rune
	requireAnglePrefix bool
	isColliePrompt     bool
}

func deliveredPromptTargets(prompt string) []deliveredTarget {
	norm := strings.ReplaceAll(prompt, "\r\n", "\n")
	full := compactRunes(norm)
	if len(full) < minDeliveredPromptMatchRunes {
		return nil
	}
	trimmedNorm := strings.TrimSpace(norm)
	isCollie := strings.HasPrefix(trimmedNorm, "[collie] ") ||
		strings.HasPrefix(trimmedNorm, routerRetryMark) ||
		strings.Contains(norm, "\n[collie] ")
	targets := []deliveredTarget{{runes: full, isColliePrompt: isCollie}}
	// Fresh router prompts prepend sessionPreamble before "\n[collie] ". Include
	// the [collie] batch tail as a secondary target in case the preamble scrolled
	// off or was rendered separately.
	if idx := strings.Index(norm, "\n[collie] "); idx >= 0 {
		if tail := compactRunes(norm[idx+1:]); len(tail) >= minDeliveredPromptMatchRunes && len(tail) < len(full) {
			targets = append(targets, deliveredTarget{runes: tail, isColliePrompt: true})
		}
	}
	// ACP / Pi RPC bridges echo prompts as a single flattened line clipped to
	// 120 bytes with a trailing " …": `> <clip(oneLine(prompt), 120)>`.
	one := oneLine(norm)
	if clipped := clip(one, 120); clipped != "" && clipped != one {
		if cr := compactRunes(clipped); len(cr) >= minDeliveredPromptMatchRunes {
			targets = append(targets, deliveredTarget{
				runes:              cr,
				requireAnglePrefix: true,
				isColliePrompt:     isCollie,
			})
		}
	}
	return targets
}

func looksLikeStandaloneCLIAuthOrErrLine(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	return isUnindentedCLIErrorOrAuthStart(trimmed) ||
		cliAuthBannerRe.MatchString(trimmed) ||
		cliAuthNotLoggedRe.MatchString(trimmed) ||
		cliAuthWaitingHeaderRe.MatchString(trimmed) ||
		cliAuthSelectHeaderRe.MatchString(trimmed) ||
		cliAuthWelcomeSignInRe.MatchString(trimmed) ||
		isAgentErrLine(trimmed)
}

// scrolledSuffixHasVerifiableEchoBoundary requires concrete Collie/TUI echo
// structure on a top-scrolled prompt tail so a bare post-scroll CLI login wall
// (e.g. standalone "Not logged in · Please run /login") that happens to match
// an older prompt's last line is never swallowed.
func scrolledSuffixHasVerifiableEchoBoundary(rawLines []string, start, end int) bool {
	if start < 0 || end < start || end >= len(rawLines) {
		return false
	}
	nonEmpty := 0
	hasCollieMarker := false
	hasEchoIndent := false
	hasEchoChrome := false
	hasNonErrLine := false
	for k := start; k <= end; k++ {
		raw := rawLines[k]
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		nonEmpty++
		if isTopLevelCollieHeaderLine(raw) || isLegacyRouterFooterLine(raw) || cliAuthTriggerHdrRe.MatchString(t) {
			hasCollieMarker = true
		}
		if raw != strings.TrimLeft(raw, " \t") {
			hasEchoIndent = true
		}
		if r, _ := utf8.DecodeRuneInString(t); r == '❯' || r == '›' || r == '>' || r == '│' || r == '┃' {
			hasEchoChrome = true
		}
		if !looksLikeStandaloneCLIAuthOrErrLine(t) {
			hasNonErrLine = true
		}
	}
	if nonEmpty == 0 {
		return false
	}
	if hasCollieMarker {
		return true
	}
	firstRaw := rawLines[start]
	firstTrim := strings.TrimSpace(firstRaw)
	firstIndented := firstRaw != strings.TrimLeft(firstRaw, " \t")
	firstHasChrome := false
	if r, _ := utf8.DecodeRuneInString(firstTrim); r == '❯' || r == '›' || r == '>' || r == '│' || r == '┃' {
		firstHasChrome = true
	}
	if !firstIndented && !firstHasChrome && looksLikeStandaloneCLIAuthOrErrLine(firstTrim) {
		return false
	}
	return (hasEchoIndent || hasEchoChrome) && hasNonErrLine
}

type collieInputBoundary struct {
	scanStart       int
	relayLines      []bool
	toolLines       []bool
	hasInputEnd     bool
	consumedPrompts []bool
}

// analyzeCollieInputBoundary performs a single sequential top-to-bottom pass
// over rawLines shared by routerScreenErrorWithBoundary, detectCLIAuthWallEx,
// and markCollieRelayLines.
//
// Tool blocks, delivered prompt spans (including ACP truncated single-line
// echoes and verifiable top-scrolled tails), wrapped legacy router footers,
// and structural [collie]/#t envelopes are classified in one unified order so:
//  1. Prompts printed inside tool stdout stay classified as toolLines and
//     never move scanStart.
//  2. Quoted tool headers (e.g. `  ⏺ Bash(...)`) inside a delivered event body
//     stay classified as relayLines (never toolLines) and never leak tool state.
//  3. Bare post-event errors (`429 RESOURCE_EXHAUSTED`, `API Error: ...`,
//     spinner OAuth waits, `Not logged in · Please run /login`) exit fallback
//     envelopes immediately and are never swallowed by stale prompt history.
func analyzeCollieInputBoundary(rawLines []string, deliveredPrompts []string, anchorRouter bool) collieInputBoundary {
	n := len(rawLines)
	relayLines := make([]bool, n)
	toolLines := make([]bool, n)
	consumed := make([]bool, len(deliveredPrompts))
	if n == 0 {
		return collieInputBoundary{
			relayLines:      relayLines,
			toolLines:       toolLines,
			consumedPrompts: consumed,
		}
	}

	lineCompacts := make([][]rune, n)
	firstNonEmpty := -1
	for i, raw := range rawLines {
		lr := compactRunes(raw)
		lineCompacts[i] = lr
		if len(lr) > 0 && firstNonEmpty < 0 {
			firstNonEmpty = i
		}
	}
	if firstNonEmpty < 0 {
		return collieInputBoundary{
			relayLines:      relayLines,
			toolLines:       toolLines,
			consumedPrompts: consumed,
		}
	}

	allTargets := make([][]deliveredTarget, len(deliveredPrompts))
	for pi, prompt := range deliveredPrompts {
		allTargets[pi] = deliveredPromptTargets(prompt)
	}
	wrapW := inferredScreenWrapWidth(rawLines)

	tryFullDeliveredMatch := func(startIdx int) (endIdx int, matchedPrompt int, ok bool) {
		bestEnd := -1
		bestPI := -1
		bestLen := 0
		for pi := len(allTargets) - 1; pi >= 0; pi-- {
			for _, tgt := range allTargets[pi] {
				maxIndent := -1
				if tgt.isColliePrompt || anchorRouter {
					maxIndent = 2
				}
				if e, _, hit := matchPromptAt(lineCompacts, rawLines, startIdx, tgt.runes, 0, tgt.requireAnglePrefix, maxIndent); hit {
					if len(tgt.runes) > bestLen {
						bestEnd = e
						bestPI = pi
						bestLen = len(tgt.runes)
					}
				}
			}
		}
		if bestEnd >= startIdx {
			return bestEnd, bestPI, true
		}
		return -1, -1, false
	}

	tryScrolledSuffixMatch := func(startIdx int) (endIdx int, matchedPrompt int, ok bool) {
		if len(allTargets) == 0 {
			return -1, -1, false
		}
		firstLineCandidates := [][]rune{lineCompacts[startIdx]}
		if alt, _ := compactRunesAfterTUIPrefix(rawLines[startIdx], 0); len(alt) > 0 {
			firstLineCandidates = append(firstLineCandidates, alt)
		}
		bestEnd := -1
		bestPI := -1
		bestSuffixLen := 0
		for pi := len(allTargets) - 1; pi >= 0; pi-- {
			if len(allTargets[pi]) == 0 {
				continue
			}
			target := allTargets[pi][0].runes
			for _, fl := range firstLineCandidates {
				if len(fl) == 0 {
					continue
				}
				for off := 1; off < len(target); {
					idx := indexRunesFrom(target, fl, off)
					if idx < 0 {
						break
					}
					suffixLen := len(target) - idx
					if suffixLen >= 10 {
						if e, nonEmpty, hit := matchPromptAt(lineCompacts, rawLines, startIdx, target, idx, false, -1); hit {
							if (suffixLen >= minScrolledSuffixMatchRunes || nonEmpty >= 2) &&
								suffixLen > bestSuffixLen &&
								scrolledSuffixHasVerifiableEchoBoundary(rawLines, startIdx, e) {
								bestEnd = e
								bestPI = pi
								bestSuffixLen = suffixLen
							}
						}
					}
					off = idx + 1
				}
			}
		}
		if bestEnd >= startIdx {
			return bestEnd, bestPI, true
		}
		return -1, -1, false
	}

	var ts workerToolBlockScanner
	scanStart := 0
	hasInputEnd := false
	inEnvelope := false
	inACPEcho := false
	inPara := false
	hadBlank := false
	prevWasHeader := false
	prevRaw := ""
	prevTrimmed := ""

	for i := 0; i < n; i++ {
		raw := rawLines[i]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			hadBlank = true
			ts.reset()
			continue
		}

		// 1. Active tool block takes precedence over prompt matching so a tool
		//    printing a full delivered prompt never moves scanStart.
		if ts.tryContinue(raw, trimmed) {
			toolLines[i] = true
			hadBlank = false
			continue
		}

		// 2. Exact delivered-prompt match (full prompt, [collie] batch tail,
		//    ACP single-line truncated echo, or verifiable top-scrolled tail)
		//    outside active envelopes and tool blocks.
		if !inEnvelope && !inACPEcho && !inPara && len(allTargets) > 0 {
			if endIdx, pi, hit := tryFullDeliveredMatch(i); hit {
				for k := i; k <= endIdx; k++ {
					relayLines[k] = true
					toolLines[k] = false
				}
				consumed[pi] = true
				hasInputEnd = true
				if anchorRouter && endIdx+1 > scanStart {
					scanStart = endIdx + 1
				}
				ts.reset()
				hadBlank = false
				prevWasHeader = false
				i = endIdx
				continue
			}
			if i == firstNonEmpty {
				if endIdx, pi, hit := tryScrolledSuffixMatch(i); hit {
					for k := i; k <= endIdx; k++ {
						relayLines[k] = true
						toolLines[k] = false
					}
					consumed[pi] = true
					hasInputEnd = true
					if anchorRouter && endIdx+1 > scanStart {
						scanStart = endIdx + 1
					}
					ts.reset()
					hadBlank = false
					prevWasHeader = false
					i = endIdx
					continue
				}
			}
		}

		isIndented := raw != strings.TrimLeft(raw, " \t")

		// 3. Legacy pre-upgrade router footers (unindented top-level, wrap-aware).
		if !isIndented {
			if endIdx, ok := matchLegacyRouterFooterAt(rawLines, i); ok {
				for k := i; k <= endIdx; k++ {
					relayLines[k] = true
					toolLines[k] = false
				}
				hasInputEnd = true
				if anchorRouter && endIdx+1 > scanStart {
					scanStart = endIdx + 1
				}
				inEnvelope = false
				inACPEcho = false
				inPara = false
				hadBlank = false
				prevWasHeader = false
				i = endIdx
				continue
			}
		}

		// 4. Top-level unindented [collie] delivery / retry / handover / ACP echo.
		if !isIndented && isTopLevelCollieHeaderLine(raw) {
			relayLines[i] = true
			hasInputEnd = true
			if anchorRouter && i+1 > scanStart {
				scanStart = i + 1
			}
			rest, hadGlyph, _ := stripTopLevelPromptGlyph(raw)
			isACPClipped := hadGlyph && strings.HasPrefix(raw, "> ") && strings.HasPrefix(rest, "[collie] ") &&
				!strings.HasPrefix(rest, routerRetryMark) && !strings.HasPrefix(rest, "[collie] Handover.") &&
				(strings.HasSuffix(trimmed, "…") || strings.Contains(rest, "#t"))
			if isACPClipped {
				inEnvelope = false
				inPara = false
				inACPEcho = !strings.HasSuffix(trimmed, "…")
				prevWasHeader = false
			} else if strings.HasPrefix(rest, routerRetryMark) || strings.HasPrefix(rest, "[collie] Handover.") {
				inEnvelope = false
				inACPEcho = false
				inPara = true
				prevWasHeader = false
			} else {
				inEnvelope = true
				inACPEcho = false
				inPara = false
				prevWasHeader = true
			}
			hadBlank = false
			prevRaw = raw
			prevTrimmed = trimmed
			continue
		}

		// 5. Continuation lines of a wrapped ACP single-line truncated echo
		//    (`> [collie] ... …`) stop cleanly at the trailing `…` or boundary.
		if inACPEcho {
			if !hadBlank && !isIndented &&
				!isUnindentedHardErrorOrAuthStart(trimmed) &&
				!isRouterPromptChromeLine(trimmed) &&
				!isUserPromptInputLine(trimmed) &&
				!isToolCallHeaderLine(trimmed) &&
				!isCLIAuthFooterLine(trimmed) &&
				prevLineWrappedIntoNext(prevRaw, prevTrimmed, trimmed, wrapW) {
				relayLines[i] = true
				if anchorRouter && i+1 > scanStart {
					scanStart = i + 1
				}
				prevRaw = raw
				prevTrimmed = trimmed
				if strings.HasSuffix(trimmed, "…") {
					inACPEcho = false
				}
				continue
			}
			inACPEcho = false
		}

		// 6. Trigger metadata header (#t123 · ...) separates events within a
		//    batch (or anchors a top-scrolled batch whose [collie] header scrolled off).
		if !isIndented && cliAuthTriggerHdrRe.MatchString(trimmed) {
			relayLines[i] = true
			inEnvelope = true
			inACPEcho = false
			inPara = false
			hadBlank = false
			prevWasHeader = true
			prevRaw = raw
			prevTrimmed = trimmed
			continue
		}

		// 7. Inside a structural [collie]/#t fallback envelope.
		if inEnvelope {
			if isIndented {
				relayLines[i] = true
				hadBlank = false
				prevWasHeader = false
				prevRaw = raw
				prevTrimmed = trimmed
				continue
			}
			wrappedCont := false
			if !hadBlank {
				if strings.HasPrefix(trimmed, "⎿") {
					// A col-0 `⎿ ...` line right after an indented body line is
					// treated as a wrapped body continuation only when the
					// previous body line wrapped at the terminal margin / wrap
					// punctuation or subsequent lines clearly continue the batch.
					wrappedCont = !prevWasHeader &&
						(nextNonBlankContinuesEnvelope(rawLines, i) || prevLineWrappedAtMargin(prevRaw, prevTrimmed, trimmed, wrapW))
				} else if !isUnindentedEnvelopeBoundaryLine(trimmed) {
					wrappedCont = (prevWasHeader && cliAuthTriggerHdrRe.MatchString(prevTrimmed) && prevLineWrappedIntoNext(prevRaw, prevTrimmed, trimmed, wrapW)) ||
						(!prevWasHeader && prevLineWrappedIntoNext(prevRaw, prevTrimmed, trimmed, wrapW))
				}
			}
			if !wrappedCont {
				inEnvelope = false
				inPara = false
				hadBlank = false
				prevWasHeader = false
			} else {
				relayLines[i] = true
				hadBlank = false
				prevWasHeader = false
				prevRaw = raw
				prevTrimmed = trimmed
				continue
			}
		}

		// 8. Inside a non-indented retry/handover/worker-relay paragraph.
		if inPara {
			if hadBlank || (!isIndented && isUnindentedEnvelopeBoundaryLine(trimmed)) ||
				(!isIndented && !prevLineWrappedIntoNext(prevRaw, prevTrimmed, trimmed, wrapW) && !strings.HasPrefix(trimmed, "- ")) {
				inPara = false
				hadBlank = false
			} else {
				relayLines[i] = true
				hadBlank = false
				prevRaw = raw
				prevTrimmed = trimmed
				continue
			}
		}

		// 9. New tool call header or tree-connected tool output (only outside
		//    Collie prompt/relay envelopes so quoted `  ⏺ Bash(...)` inside an
		//    event body stays relayLines=true, toolLines=false).
		if ts.tryStart(raw, trimmed) {
			toolLines[i] = true
			hadBlank = false
			continue
		}

		// 10. Standalone unindented worker relay / meta line outside tool blocks.
		if !isIndented && (isCollieWorkerRelayStart(trimmed) || isCollieRelayOrMetaLine(trimmed)) {
			relayLines[i] = true
			inPara = true
			hadBlank = false
			prevRaw = raw
			prevTrimmed = trimmed
			continue
		}
		hadBlank = false
	}

	return collieInputBoundary{
		scanStart:       scanStart,
		relayLines:      relayLines,
		toolLines:       toolLines,
		hasInputEnd:     hasInputEnd,
		consumedPrompts: consumed,
	}
}

// markCollieRelayLines flags lines that belong to a Collie-delivered trigger
// batch or worker relay message (including terminal hard-wrapped continuation
// lines) using the unified single-pass screen classifier.
func markCollieRelayLines(scanned []screenLineInfo, deliveredPrompts ...string) []bool {
	if len(scanned) == 0 {
		return nil
	}
	rawLines := make([]string, 0, len(scanned)*2)
	scanToRaw := make([]int, len(scanned))
	for i, info := range scanned {
		if info.hadBlankBefore && len(rawLines) > 0 {
			rawLines = append(rawLines, "")
		}
		scanToRaw[i] = len(rawLines)
		rawLines = append(rawLines, info.raw)
	}
	boundary := analyzeCollieInputBoundary(rawLines, deliveredPrompts, false)
	flags := make([]bool, len(scanned))
	for i, rawIdx := range scanToRaw {
		flags[i] = boundary.relayLines[rawIdx]
	}
	return flags
}

func matchCLIAuthBannerLine(line string) string {
	cleaned := trimWorkerErrorLine(line)
	if cleaned == "" || !cliAuthBannerRe.MatchString(cleaned) {
		return ""
	}
	if hasExplicitErrorPrefix(line) || workerSummaryLeadRe.MatchString(cleaned) || cliAuthStrongBannerRe.MatchString(cleaned) {
		return cleaned
	}
	return ""
}

func matchCLIAuthBulletBannerLine(line string) string {
	cleaned := trimWorkerErrorLine(line)
	if cleaned == "" || !cliAuthBannerRe.MatchString(cleaned) {
		return ""
	}
	if workerSummaryLeadRe.MatchString(cleaned) || cliAuthStrongBannerLeadRe.MatchString(cleaned) {
		return cleaned
	}
	return ""
}

// classifyCLIAuthRule maps a raw screen reason or existing rule name into a
// stable, sanitized rule identifier so cross-session triggers never echo raw
// terminal login banners.
func classifyCLIAuthRule(reasonOrRule string) string {
	s := strings.TrimSpace(reasonOrRule)
	switch s {
	case cliAuthRuleOAuthWait, cliAuthRuleLoginTimeout, cliAuthRuleLoginBanner,
		cliAuthRuleLoginSelector, cliAuthRuleSignInChooser, cliAuthRuleNotLoggedIn, cliAuthRuleGeneric:
		return s
	}
	if s == "" {
		return cliAuthRuleGeneric
	}
	low := strings.ToLower(s)
	switch {
	case cliAuthWaitingHeaderRe.MatchString(s) || cliAuthOAuthURLRe.MatchString(s) || strings.Contains(low, "visit the url to log in"):
		return cliAuthRuleOAuthWait
	case cliAuthTimeoutRuleRe.MatchString(s):
		return cliAuthRuleLoginTimeout
	case cliAuthSelectHeaderRe.MatchString(s):
		return cliAuthRuleLoginSelector
	case cliAuthWelcomeSignInRe.MatchString(s):
		return cliAuthRuleSignInChooser
	case cliAuthBannerRe.MatchString(s):
		return cliAuthRuleLoginBanner
	case cliAuthNotLoggedRe.MatchString(s):
		return cliAuthRuleNotLoggedIn
	default:
		return cliAuthRuleGeneric
	}
}

// detectCLIAuthWall inspects a terminal pane screen and reports whether the
// underlying CLI is sitting on an interactive sign-in wall or OAuth browser
// wait. Indented tool output, JSON lines, code/diff lines, Collie relay text,
// detector source/regex lines, and normal assistant prose are ignored so
// ordinary coding sessions discussing OAuth or login never trigger.
func detectCLIAuthWall(screen string) (cliAuthWall, bool) {
	return detectCLIAuthWallEx(screen, cliAuthDetectOptions{})
}

// detectCLIAuthWallEx is the context-aware entry point for CLI sign-in wall
// detection. Callers with delivered prompts/triggers pass them in opts so
// echoed delivery text and router prompt batches can never self-trigger.
func detectCLIAuthWallEx(screen string, opts cliAuthDetectOptions) (cliAuthWall, bool) {
	if strings.TrimSpace(screen) == "" {
		return cliAuthWall{}, false
	}
	rawLines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	boundary := analyzeCollieInputBoundary(rawLines, opts.IgnoreSpans, opts.AnchorAfterRouterPrompt)
	return detectCLIAuthWallWithBoundary(rawLines, boundary, opts)
}

func detectCLIAuthWallWithBoundary(rawLines []string, boundary collieInputBoundary, opts cliAuthDetectOptions) (cliAuthWall, bool) {
	if len(rawLines) == 0 {
		return cliAuthWall{}, false
	}
	relayRaw := boundary.relayLines
	toolRaw := boundary.toolLines
	if opts.AnchorAfterRouterPrompt && boundary.scanStart > 0 {
		if boundary.scanStart >= len(rawLines) {
			return cliAuthWall{}, false
		}
		rawLines = rawLines[boundary.scanStart:]
		relayRaw = relayRaw[boundary.scanStart:]
		toolRaw = toolRaw[boundary.scanStart:]
	}
	scanned := make([]screenLineInfo, 0, len(rawLines))
	relayFlags := make([]bool, 0, len(rawLines))
	blankSeen := false
	for i, raw := range rawLines {
		t := strings.TrimSpace(raw)
		if t == "" {
			blankSeen = true
			continue
		}
		isTool := i < len(toolRaw) && toolRaw[i]
		isRelay := i < len(relayRaw) && relayRaw[i]
		scanned = append(scanned, screenLineInfo{
			raw:            raw,
			trimmed:        t,
			isTool:         isTool,
			hadBlankBefore: blankSeen,
		})
		relayFlags = append(relayFlags, isRelay)
		blankSeen = false
	}
	if len(scanned) == 0 {
		return cliAuthWall{}, false
	}
	// Scan the full line stream to preserve assistant-reply and fenced-code
	// state across long replies, while collecting visible candidates only from
	// the active 32-line tail so stale scrolled-off output never triggers.
	tailStart := 0
	if len(scanned) > 32 {
		tailStart = len(scanned) - 32
	}

	// Once a confirmed router input-end boundary has been established, everything
	// at >= scanStart is fresh post-prompt CLI output; never let older prompts
	// suppress real login banners via line-level span filtering. Even when no
	// router boundary is visible on screen, prevent stale router prompts from
	// swallowing isolated standalone CLI auth banners.
	var spanMatcher *cliAuthSpanMatcher
	if !(opts.AnchorAfterRouterPrompt && boundary.hasInputEnd) {
		var fallbackSpans []string
		for i, sp := range opts.IgnoreSpans {
			if i < len(boundary.consumedPrompts) && boundary.consumedPrompts[i] {
				continue
			}
			fallbackSpans = append(fallbackSpans, sp)
		}
		spanMatcher = newCLIAuthSpanMatcherEx(fallbackSpans, opts.AnchorAfterRouterPrompt)
	}
	var visible []string
	inAssistantReply := false
	var fenceMarker byte
	fenceLen := 0
	for i, info := range scanned {
		t := info.trimmed
		inTail := i >= tailStart

		// While inside an open markdown fenced code block, only a matching
		// closing fence delimiter (same marker, length >= opening length, no
		// trailing info text) may exit the fence. Content lines inside the
		// block (such as "Press Esc to cancel" or quoted TUI footers) must
		// never terminate the fence early.
		if fenceMarker != 0 {
			if marker, n, rest, ok := parseCodeFenceLine(t); ok && marker == fenceMarker && n >= fenceLen && rest == "" {
				fenceMarker = 0
				fenceLen = 0
			}
			if spanMatcher != nil {
				spanMatcher.prevHit = false
			}
			continue
		}

		if relayFlags[i] || isCollieRelayOrMetaLine(t) {
			if relayFlags[i] || isCollieRelayEnvelopeStart(t) {
				inAssistantReply = false
			}
			if spanMatcher != nil {
				spanMatcher.prevHit = false
			}
			continue
		}
		if info.isTool || isToolOutputLine(t) {
			if isToolCallHeaderLine(t) {
				inAssistantReply = false
			}
			if spanMatcher != nil {
				spanMatcher.prevHit = false
			}
			continue
		}
		// Track opening markdown fenced code blocks (``` / ~~~) before
		// code-line filtering because isCodeOrDiffLine skips lines starting
		// with '`'. Running after relay/tool filtering prevents truncated
		// tool output or relayed triggers from leaving an unclosed fence that
		// could hide a subsequent real terminal login wall.
		if marker, n, rest, ok := parseCodeFenceLine(t); ok {
			if marker == '~' || !strings.ContainsRune(rest, '`') {
				fenceMarker = marker
				fenceLen = n
			}
			if spanMatcher != nil {
				spanMatcher.prevHit = false
			}
			continue
		}
		if isUserPromptInputLine(t) || isCLIAuthFooterLine(t) {
			inAssistantReply = false
			if spanMatcher != nil {
				spanMatcher.prevHit = false
			}
			continue
		}
		if spanMatcher.matchLine(t) {
			continue
		}
		// Assistant response bullets indicate a running, authenticated conversation
		// rather than a startup/TUI login screen — except when the CLI itself
		// prints a structured auth/login error line with a response bullet or
		// Claude error subline (e.g. "⏺ Login reached its time limit · Please run /login").
		if strings.HasPrefix(t, "⏺ ") || strings.HasPrefix(t, "● ") {
			if m := matchCLIAuthBulletBannerLine(t); m != "" {
				inAssistantReply = false
				if inTail {
					visible = append(visible, m)
				}
				continue
			}
			// Reset prior lines and enter assistant-reply prose mode so
			// continuation paragraphs, numbered lists, and quoted rules never
			// masquerade as an interactive CLI login wall.
			inAssistantReply = true
			visible = visible[:0]
			continue
		}
		if strings.HasPrefix(t, "⎿") {
			if m := matchCLIAuthBulletBannerLine(t); m != "" {
				inAssistantReply = false
				if inTail {
					visible = append(visible, m)
				}
				continue
			}
		}
		isSpinnerOAuth := false
		if info.raw == strings.TrimLeft(info.raw, " \t") {
			if rest, isBraille, hadSpinner := stripLeadingSpinnerRune(t); hadSpinner && isBraille && rest != "" && cliAuthWaitingHeaderRe.MatchString(rest) {
				isSpinnerOAuth = true
			}
		}
		if hasExplicitErrorPrefix(t) || isSpinnerOAuth {
			inAssistantReply = false
		} else if inAssistantReply {
			continue
		}
		if looksLikeToolJSONLine(t) || isCodeOrDiffLine(t) || isDetectorSourceOrGrepLine(t) {
			continue
		}
		if inTail {
			visible = append(visible, t)
		}
	}
	if len(visible) == 0 {
		return cliAuthWall{}, false
	}

	joined := strings.Join(visible, "\n")

	// 1. Stuck in OAuth browser redirect ("Signing in... Your browser should open automatically...").
	if cliAuthWaitingHeaderRe.MatchString(joined) && cliAuthOAuthURLRe.MatchString(joined) {
		reason := firstMatchingLine(visible, cliAuthWaitingHeaderRe)
		if reason == "" {
			reason = "Signing in... waiting for browser OAuth"
		}
		return cliAuthWall{Reason: clip(reason, 180), Rule: cliAuthRuleOAuthWait, Waiting: true}, true
	}

	// 2. Unambiguous CLI login banner (e.g. Antigravity sign-in banner or Claude session timeout).
	for _, line := range visible {
		if m := matchCLIAuthBannerLine(line); m != "" {
			waiting := strings.Contains(strings.ToLower(joined), "visit the url to log in") ||
				(cliAuthWaitingHeaderRe.MatchString(joined) && cliAuthOAuthURLRe.MatchString(joined))
			rule := cliAuthRuleLoginBanner
			if waiting {
				rule = cliAuthRuleOAuthWait
			} else if cliAuthTimeoutRuleRe.MatchString(m) {
				rule = cliAuthRuleLoginTimeout
			}
			return cliAuthWall{Reason: clip(m, 180), Rule: rule, Waiting: waiting}, true
		}
	}

	// 3. TUI login-method selector ("Select login method:" + provider choices).
	if cliAuthSelectHeaderRe.MatchString(joined) && cliAuthSelectOptionRe.MatchString(joined) {
		reason := firstMatchingLine(visible, cliAuthSelectHeaderRe)
		if reason == "" {
			reason = "Select login method"
		}
		return cliAuthWall{Reason: clip(reason, 180), Rule: cliAuthRuleLoginSelector, Waiting: false}, true
	}

	// 4. Codex / ChatGPT TUI sign-in chooser.
	if cliAuthWelcomeSignInRe.MatchString(joined) && cliAuthAPIKeyOptionRe.MatchString(joined) {
		reason := firstMatchingLine(visible, cliAuthWelcomeSignInRe)
		return cliAuthWall{Reason: clip(reason, 180), Rule: cliAuthRuleSignInChooser, Waiting: false}, true
	}

	// 5. Short bare "Not logged in" / "Not signed in" output paired with a login instruction.
	if len(visible) <= 12 && cliAuthNotLoggedRe.MatchString(joined) && cliAuthLoginCueRe.MatchString(joined) {
		reason := firstMatchingLine(visible, cliAuthNotLoggedRe)
		return cliAuthWall{Reason: clip(reason, 180), Rule: cliAuthRuleNotLoggedIn, Waiting: false}, true
	}

	return cliAuthWall{}, false
}

func firstMatchingLine(lines []string, re *regexp.Regexp) string {
	for _, l := range lines {
		if re.MatchString(l) {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

func isCLIAuthNotSignedIn(detail string) bool {
	return cliAuthNotSignedInRe.MatchString(strings.TrimSpace(detail))
}

func newCLIAuthRouterError(kind, detail string) *RouterErrorView {
	spec := cliAuthSpecFor(kind)
	clean := strings.TrimSpace(detail)
	if clean == "" {
		clean = fmt.Sprintf("underlying %s CLI (%s) is not signed in", spec.DisplayName, spec.Bin)
	}
	return &RouterErrorView{
		Code:     "auth",
		Reason:   "not_signed_in",
		Kind:     spec.WebKind,
		LoginCmd: spec.LoginCmd,
		Detail:   clipRunes(clean, 2000),
		At:       time.Now(),
		Retries:  0,
	}
}

// formatRouterCLIAuthNotice builds a single plain-language main-chat event
// distinguishing Collie itself from the underlying CLI that still needs login.
func formatRouterCLIAuthNotice(kind string) string {
	spec := cliAuthSpecFor(kind)
	return fmt.Sprintf(
		"你已登录 Collie，但底层 %s CLI（%s）尚未登录：请在终端运行 %s 完成登录，再点「我已登录，重试」，或在左上角切换其他引擎",
		spec.DisplayName, spec.Bin, spec.LoginCmd,
	)
}

func formatWorkerCLIAuthError(kind string) string {
	spec := cliAuthSpecFor(kind)
	return fmt.Sprintf("底层 %s CLI（%s）尚未登录：请在终端运行 %s 完成登录", spec.DisplayName, spec.Bin, spec.LoginCmd)
}

func formatWorkerCLIAuthTrigger(workerName, kind string, reasons ...string) string {
	spec := cliAuthSpecFor(kind)
	rule := cliAuthRuleGeneric
	if len(reasons) > 0 && strings.TrimSpace(reasons[0]) != "" {
		rule = classifyCLIAuthRule(reasons[0])
	}
	return fmt.Sprintf(
		"worker %s stopped on an underlying CLI auth gate (summary: rule=%s, kind=%s; %s/%s; this is the CLI account, NOT Collie itself). Do not retry %s or answer pane prompts; terminal login: `%s`.",
		workerName, rule, spec.WebKind, spec.DisplayName, spec.Bin, spec.Bin, spec.LoginCmd,
	)
}
