package collie

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"time"
)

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

const workerLineTrimCutset = "⎿⏺●•✦✗✘⚠■>❯› "

func trimWorkerErrorLine(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, workerLineTrimCutset+"\ufe0f\ufe0e")
	s = strings.TrimRight(s, workerLineTrimCutset)
	return strings.TrimSpace(s)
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
		if matchesWorkerQuotaLine(clean) {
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
			} else if matchesWorkerQuotaLine(trimWorkerErrorLine(joined)) &&
				!strings.HasSuffix(joined, ":") && !strings.HasSuffix(joined, ",") &&
				!strings.HasSuffix(joined, "429") && !strings.HasSuffix(strings.ToLower(joined), "too many") {
				break
			}
			next := lines[i+1]
			if next.isTool || next.hadBlankBefore || isToolOutputLine(next.trimmed) || hasExplicitErrorPrefix(next.trimmed) ||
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

type workerToolBlockScanner struct {
	inToolBlock     bool
	inCheckmarkTool bool
	sawClaudeResult bool
	prevToolRaw     string
	prevToolTrimmed string
}

func (s *workerToolBlockScanner) reset() {
	s.inToolBlock = false
	s.inCheckmarkTool = false
	s.sawClaudeResult = false
	s.prevToolRaw = ""
	s.prevToolTrimmed = ""
}

// tryContinue reports whether raw/trimmed continues an already-open tool block.
// When the line terminates the block, scanner state is reset and false is returned.
func (s *workerToolBlockScanner) tryContinue(raw, t string) bool {
	if !s.inToolBlock {
		return false
	}
	isAssistantBullet := strings.HasPrefix(t, "⏺") || strings.HasPrefix(t, "●") || strings.HasPrefix(t, "• ")
	low := strings.ToLower(t)
	isFooter := codexFooterStopRe.MatchString(t) || strings.Contains(low, "esc to interrupt") || strings.Contains(low, "esc to cancel")
	isIndented := raw != strings.TrimLeft(raw, " \t")
	isPrompt := !isIndented && isUserPromptInputLine(t)
	isTreeOrSub := isToolOutputLine(t) || strings.HasPrefix(t, "⎿")
	isSecondClaudeSub := s.sawClaudeResult && strings.HasPrefix(t, "⎿")
	isWrappedCont := !isIndented && !isTreeOrSub && (s.inCheckmarkTool || lineLooksHardWrapped(s.prevToolRaw, s.prevToolTrimmed))
	if hasExplicitErrorPrefix(t) || isPrompt || isAssistantBullet || isFooter || isSecondClaudeSub || (!isIndented && !isTreeOrSub && !isWrappedCont) {
		s.reset()
		return false
	}
	if strings.HasPrefix(t, "⎿") {
		s.sawClaudeResult = true
	}
	s.prevToolRaw = raw
	s.prevToolTrimmed = t
	return true
}

// tryStart reports whether raw/trimmed opens a new tool block (call header or
// tree-connected stdout/stderr line).
func (s *workerToolBlockScanner) tryStart(raw, t string) bool {
	if isToolCallHeaderLine(t) {
		s.inToolBlock = true
		s.inCheckmarkTool = workerCheckmarkToolHeaderRe.MatchString(t)
		s.sawClaudeResult = false
		s.prevToolRaw = raw
		s.prevToolTrimmed = t
		return true
	}
	if isToolOutputLine(t) {
		s.inToolBlock = true
		s.inCheckmarkTool = false
		s.sawClaudeResult = false
		s.prevToolRaw = raw
		s.prevToolTrimmed = t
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
	var ts workerToolBlockScanner
	blankSeen := false
	for _, raw := range rawLines {
		t := strings.TrimSpace(raw)
		if t == "" {
			blankSeen = true
			ts.reset()
			continue
		}
		if isToolCallHeaderLine(t) {
			ts.tryStart(raw, t)
			out = append(out, screenLineInfo{raw: raw, trimmed: t, isTool: true, hadBlankBefore: blankSeen})
			blankSeen = false
			continue
		}
		if ts.tryContinue(raw, t) {
			out = append(out, screenLineInfo{raw: raw, trimmed: t, isTool: true, hadBlankBefore: blankSeen})
			blankSeen = false
			continue
		}
		isTree := ts.tryStart(raw, t)
		out = append(out, screenLineInfo{raw: raw, trimmed: t, isTool: isTree, hadBlankBefore: blankSeen})
		blankSeen = false
	}
	return out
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
		if (strings.HasPrefix(line.trimmed, "⏺") || strings.HasPrefix(line.trimmed, "●")) && !matchesWorkerQuotaLine(trimWorkerErrorLine(line.trimmed)) {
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
			if matchesWorkerErrorLine(tail[0].trimmed, joined) {
				if !matchesWorkerErrorLine(tail[0].trimmed, headTrim) || (isTransientNotFoundError(joined) && !isTransientNotFoundError(headTrim)) {
					return clip(joined, 200)
				}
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
		if !fromExplicitJSON && !matchesWorkerErrorLine(line.trimmed, trimmed) {
			continue
		}
		if fromExplicitJSON || hasExplicitErrorPrefix(line.trimmed) || workerSummaryLeadRe.MatchString(trimmed) || isContentBlockErrorBanner(trimmed) {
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
	lines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	boundary := analyzeCollieInputBoundary(lines, cliAuthDetectOptions{})
	start, summaryIsErr := workerScreenStart(lines, boundary, summary)
	return workerStopLine(workerScreenLines(lines, boundary, start), summary, summaryIsErr)
}

func workerRetryStart(lines []string, boundary collieInputBoundary) int {
	start := 0
	for i, line := range lines {
		if boundary.toolLines[i] {
			continue
		}
		if strings.HasPrefix(trimWorkerErrorLine(line), workerRetryMark+" —") {
			start = i + 1
		}
	}
	return start
}

func workerScreenStart(lines []string, boundary collieInputBoundary, summary string) (int, bool) {
	start := workerRetryStart(lines, boundary)
	summaryIsErr := workerSummaryError(summary) != ""
	cleanSum := trimWorkerErrorLine(lastNonEmptyLine(summary))
	if !summaryIsErr && len([]rune(cleanSum)) >= 4 {
		// Match a rendered assistant line, never the same text in tool output
		// or in the prompt echo.
		for i := len(lines) - 1; i >= start; i-- {
			if boundary.ignored(i) || isUserPromptInputLine(lines[i]) {
				continue
			}
			clean := trimWorkerErrorLine(lines[i])
			if strings.Contains(clean, cleanSum) || (len([]rune(clean)) > 8 && strings.Contains(summary, clean)) {
				return i + 1, false
			}
		}
	}
	return start, summaryIsErr
}

func workerScreenLines(lines []string, boundary collieInputBoundary, start int) []screenLineInfo {
	var out []screenLineInfo
	blankSeen := false
	for i := start; i < len(lines); i++ {
		raw := lines[i]
		t := strings.TrimSpace(raw)
		if t == "" {
			blankSeen = true
			continue
		}
		// Keep excluded rows as block boundaries so stitching cannot cross them.
		out = append(out, screenLineInfo{raw: raw, trimmed: t, isTool: boundary.ignored(i) || isUserPromptInputLine(t), hadBlankBefore: blankSeen})
		blankSeen = false
	}
	return stitchExplicitErrorBanners(out)
}

func summaryContainsRenderedLine(summary, clean string) bool {
	if clean == "" || summary == "" {
		return false
	}
	if strings.Contains(summary, clean) {
		return true
	}
	normClean := strings.Join(strings.Fields(stripMarkdownInline(clean)), " ")
	if len([]rune(normClean)) < 6 {
		return false
	}
	normSummary := strings.Join(strings.Fields(stripMarkdownInline(summary)), " ")
	return strings.Contains(normSummary, normClean)
}

func workerStopLine(tail []screenLineInfo, summary string, summaryIsErr bool) string {
	return workerStopLineWithMode(tail, summary, summaryIsErr, false)
}

// isExplicitCleanTurnPTYError reports whether a PTY stop-line candidate is an
// explicit CLI error banner (⚠/■/✗/✘), structured JSON error payload, or
// explicit HTTP 402 failure that must NEVER be suppressed even when a local
// structured transcript looks clean. Unprefixed wrapped prose that verbatim
// echoes the clean assistant summary is excluded only when no explicit CLI
// error chrome (⚠/■/✗/✘/⎿) frames the line.
func isExplicitCleanTurnPTYError(rawTrimmed, clean string, fromExplicitJSON bool, cleanSummary string) bool {
	if fromExplicitJSON || hasExplicitErrorPrefix(rawTrimmed) {
		return true
	}
	if hardHTTP402Re.MatchString(clean) && workerSummaryLeadRe.MatchString(clean) {
		if strings.HasPrefix(rawTrimmed, "⎿") {
			return true
		}
		return !summaryContainsRenderedLine(cleanSummary, clean)
	}
	return false
}

func workerStopLineWithMode(tail []screenLineInfo, summary string, summaryIsErr, explicitOnly bool) string {
	if len(tail) > 16 {
		tail = tail[len(tail)-16:]
	}
	fallback := ""
	for _, l := range tail {
		if l.isTool || isToolOutputLine(l.trimmed) || isCodeOrDiffLine(l.trimmed) || isDetectorSourceOrGrepLine(l.trimmed) {
			continue
		}
		clean, fromExplicitJSON := normalizeWorkerErrorCandidate(l.trimmed)
		if clean == "" {
			continue
		}
		if !fromExplicitJSON && !matchesWorkerErrorLine(l.trimmed, clean) {
			continue
		}
		if !fromExplicitJSON && !hasExplicitErrorPrefix(l.trimmed) && !workerSummaryLeadRe.MatchString(clean) && !isContentBlockErrorBanner(clean) {
			continue
		}
		if explicitOnly {
			if !isExplicitCleanTurnPTYError(l.trimmed, clean, fromExplicitJSON, summary) {
				continue
			}
		} else if !summaryIsErr && !hasExplicitErrorPrefix(l.trimmed) && summaryContainsRenderedLine(summary, clean) {
			continue
		}
		clipped := clip(clean, 200)
		if fallback == "" {
			fallback = clipped
		}
		if isTransientNotFoundError(clean) || !strings.EqualFold(strings.TrimRight(clean, ".。:： "), "agent execution terminated due to error") {
			return clipped
		}
	}
	return fallback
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

// inspectWorkerScreen shares one echo and tool classification between the
// auth detector and the worker's API error scan.
func inspectWorkerScreen(screen, summary string, opts cliAuthDetectOptions) (cliAuthWall, bool, string) {
	return inspectWorkerScreenWithMode(screen, summary, opts, false)
}

func inspectWorkerScreenWithMode(screen, summary string, opts cliAuthDetectOptions, explicitOnly bool) (cliAuthWall, bool, string) {
	lines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	boundary := analyzeCollieInputBoundary(lines, opts)
	start, summaryIsErr := workerScreenStart(lines, boundary, summary)
	if wall, ok := detectCLIAuthWallWithBoundary(lines, boundary, start); ok {
		return wall, true, ""
	}
	return cliAuthWall{}, false, workerStopLineWithMode(workerScreenLines(lines, boundary, start), summary, summaryIsErr, explicitOnly)
}

// workerAgentError reads the bottom of a worker's terminal after a turn:
// what its agent printed when it gave up, or "".
func (sp *Super) workerAgentError(ctx context.Context, w *Worker, summary string) (string, bool) {
	return sp.workerAgentErrorWithMode(ctx, w, summary, false)
}

func (sp *Super) workerAgentErrorWithMode(ctx context.Context, w *Worker, summary string, explicitOnly bool) (string, bool) {
	if w.PaneID == "" || sp.s == nil || sp.s.herdr == nil {
		return "", false
	}
	rr, err := sp.s.herdr.Read(ctx, w.PaneID, "recent_unwrapped", "text", 40)
	if err != nil {
		return "", false
	}
	wall, hasWall, msg := inspectWorkerScreenWithMode(rr.Text, summary, sp.workerAuthDetectOptions(w), explicitOnly)
	if hasWall {
		return wall.Reason, true
	}
	return msg, false
}

// detectWorkerAPIError inspects both the worker's last assistant transcript
// output and the bottom of its terminal screen to catch model API errors and
// CLI authentication walls, classifying whether backoff retry is appropriate.
func (sp *Super) detectWorkerAPIError(ctx context.Context, w *Worker, summary string) workerAPIError {
	return sp.detectWorkerAPIErrorWithTranscriptTrust(ctx, w, summary, false, "")
}

func (sp *Super) detectWorkerAPIErrorWithTranscriptTrust(ctx context.Context, w *Worker, summary string, trustCleanTranscript bool, cleanSummary string) workerAPIError {
	if msg := workerSummaryError(summary); msg != "" {
		return sp.enrichWorkerAPIError(w, classifyWorkerAPIError(msg))
	}
	if wall, ok := detectCLIAuthWallEx(summary, sp.workerAuthDetectOptions(w)); ok {
		return workerAPIError{Message: clip(trimWorkerErrorLine(wall.Reason), 200), Retryable: false}
	}
	screenSummary := summary
	if trustCleanTranscript && strings.TrimSpace(cleanSummary) != "" {
		screenSummary = cleanSummary
	}
	// Even when trustCleanTranscript is true, NEVER skip explicit PTY 402,
	// ⚠/■ error banners, or CLI AuthWall checks; only suppress unprefixed
	// non-402/prose lines echoed from history or the clean assistant body.
	if msg, isAuthWall := sp.workerAgentErrorWithMode(ctx, w, screenSummary, trustCleanTranscript); msg != "" {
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

func workerActiveScreenLines(screen string, opts cliAuthDetectOptions) []screenLineInfo {
	lines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	boundary := analyzeCollieInputBoundary(lines, opts)
	return workerActiveDiagnosticTail(workerScreenLines(lines, boundary, workerRetryStart(lines, boundary)))
}

func workerActiveDiagnosticTail(infos []screenLineInfo) []screenLineInfo {
	start := max(0, len(infos)-16)
	for i := len(infos) - 1; i >= start; i-- {
		info := infos[i]
		if !info.isTool && isRouterNormalAssistantLine(info.trimmed) {
			return infos[i+1:]
		}
	}
	return infos[start:]
}

// workerTranscriptTailIsClean reports whether msgs from a local structured
// transcript prove the worker's current foreground turn ended cleanly
// (turnEnded==true) on a normal non-error assistant message following a user
// prompt, with verified freshness against base/turnAt/retrySentAt/reportAt.
// Returns (clean, cleanSummary).
func workerTranscriptTailIsClean(
	msgs []*Message,
	base workerTurnBaseline,
	turnAt, retrySentAt, reportAt time.Time,
	reportDone, txPostReportWorked, turnEnded bool,
	authOpts cliAuthDetectOptions,
) (bool, string) {
	if len(msgs) == 0 || !turnEnded {
		return false, ""
	}
	tailIdx := -1
	var tailMsg *Message
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m == nil || m.background || m.Kind == "thought" {
			continue
		}
		tailIdx = i
		tailMsg = m
		break
	}
	if tailMsg == nil || tailMsg.Kind != "assistant" {
		return false, ""
	}
	// Require a preceding user turn anchor; never trust an orphan/truncated
	// transcript fragment without a user line.
	lastUserIdx := -1
	for i := tailIdx - 1; i >= 0; i-- {
		if msgs[i] != nil && msgs[i].Kind == "user" {
			lastUserIdx = i
			break
		}
	}
	if lastUserIdx < 0 {
		return false, ""
	}
	if tailMsg.Error || tailMsg.Phase == "interim" {
		return false, ""
	}
	if st := strings.ToLower(strings.TrimSpace(tailMsg.Status)); st != "" && st != "done" {
		return false, ""
	}
	txt := strings.TrimSpace(tailMsg.Text)
	if txt == "" || hasExplicitErrorPrefix(txt) || workerSummaryError(txt) != "" {
		return false, ""
	}
	if _, isAuth := detectCLIAuthWallEx(txt, authOpts); isAuth {
		return false, ""
	}
	// Timeless messages (StartedAt==0, e.g. Cursor transcripts) cannot prove
	// ordering against turnAt or retrySentAt; fail closed instead of bypassing.
	if !retrySentAt.IsZero() {
		if tailMsg.StartedAt <= 0 || tailMsg.StartedAt < retrySentAt.UnixMilli()-1000 {
			return false, ""
		}
	}
	if !turnAt.IsZero() {
		if tailMsg.StartedAt <= 0 || tailMsg.StartedAt < turnAt.UnixMilli()-1000 {
			return false, ""
		}
	}
	if base.active() {
		_, _, _, bgReply, errReply, fresh := selectAssistantAfterBaselineWithMeta(msgs, base)
		if fresh && !bgReply && !errReply {
			return true, txt
		}
		// Waiting-beat fallback: only trust an already-absorbed reply when
		// reportDone is active for this turn AND tailMsg's own timestamp ties
		// it to reportAt's turn (never an older turn's tail).
		if reportDone && !txPostReportWorked && !reportAt.IsZero() && tailMsg.StartedAt > 0 &&
			(turnAt.IsZero() || !reportAt.Before(turnAt)) &&
			(retrySentAt.IsZero() || !reportAt.Before(retrySentAt)) &&
			(base.deliveredAt.IsZero() || (!reportAt.Before(base.deliveredAt) && tailMsg.StartedAt >= base.deliveredAt.UnixMilli()-1000)) &&
			tailMsg.StartedAt >= reportAt.UnixMilli()-postReportToolSkewMs &&
			(base.lastAssistantAt == 0 || tailMsg.StartedAt >= base.lastAssistantAt) {
			return true, txt
		}
		return false, ""
	}
	// Without an active baseline, never blindly return true; require positive
	// timestamp proof tying tailMsg to the current turnAt or active reportDone.
	if tailMsg.StartedAt <= 0 {
		return false, ""
	}
	if !turnAt.IsZero() {
		if tailMsg.StartedAt >= turnAt.UnixMilli()-1000 {
			return true, txt
		}
		return false, ""
	}
	if reportDone && !txPostReportWorked && !reportAt.IsZero() && tailMsg.StartedAt >= reportAt.UnixMilli()-postReportToolSkewMs {
		return true, txt
	}
	return false, ""
}

func (sp *Super) localWorkerTailAPIError(w *Worker) (workerAPIError, bool) {
	return sp.localWorkerTailAPIErrorEx(w, false)
}

func (sp *Super) localWorkerTailAPIErrorEx(w *Worker, requireExplicitError bool) (workerAPIError, bool) {
	info, hasErr, _, _ := sp.inspectLocalWorkerTranscriptError(w, requireExplicitError)
	return info, hasErr
}

func (sp *Super) inspectLocalWorkerTranscriptError(w *Worker, requireExplicitError bool) (workerAPIError, bool, bool, string) {
	if sp == nil || w == nil || sp.s == nil {
		return workerAPIError{}, false, false, ""
	}
	paneID := strings.TrimSpace(w.PaneID)
	localPane, machine := split(paneID)
	if machine != "" {
		return workerAPIError{}, false, false, ""
	}
	authOpts := sp.workerAuthDetectOptions(w)
	sp.mu.Lock()
	base := sp.workerBaseline[w.Name]
	turnAt := sp.workerTurnAt[w.Name]
	retrySentAt := sp.workerRetrySentAt[w.Name]
	reportAt := w.ReportAt
	reportDone := false
	if sp.st != nil {
		if liveW := sp.st.Workers[w.Name]; liveW != nil {
			reportAt = liveW.ReportAt
			reportDone = sp.workerReportDoneActiveLocked(liveW)
		}
	}
	if !reportDone {
		reportDone = sp.workerReportDoneActiveLocked(w)
	}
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

	var errMsg, trPath, trFormat, cleanSummary string
	var cleanTurn bool
	func() {
		tr := sp.lockWorkerTranscript(*w, localPane, detail)
		defer sp.transcriptsMu.Unlock()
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
		turnEnded := tr.turnEndClean && tr.turnEndUserCount == tr.userCount && (tr.userCount > 0 || tr.sawExplicitTurnEnd)
		worked := !reportAt.IsZero() && transcriptHasPostReportWorkWithTurnState(msgs, reportAt, turnAt, turnEnded)
		cleanTurn, cleanSummary = workerTranscriptTailIsClean(msgs, base, turnAt, retrySentAt, reportAt, reportDone, worked, turnEnded, authOpts)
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
		if requireExplicitError && !last.Error {
			return
		}
		errMsg = workerSummaryError(last.Text)
		if errMsg == "" && last.Error {
			errMsg = clip(strings.TrimSpace(last.Text), 200)
		}
		trPath, trFormat = tr.path, tr.format
	}()
	if errMsg == "" {
		return workerAPIError{}, false, cleanTurn, cleanSummary
	}
	info := classifyWorkerAPIError(errMsg)
	if info.Message == "" {
		return workerAPIError{}, false, cleanTurn, cleanSummary
	}
	hintPath := ""
	if trFormat == "claude" {
		hintPath = trPath
	}
	return sp.enrichWorkerAPIErrorWithPath(w, info, hintPath), true, false, ""
}

// detectWorkerStaleAPIError detects a worker that herdr still reports as
// "working" even though its live terminal screen is idle on a model API error
// or resend prompt (zero extra I/O while the screen shows active working cues).
func (sp *Super) detectWorkerStaleAPIError(ctx context.Context, w *Worker, screen, terminalTitle string) (workerAPIError, bool) {
	return sp.detectWorkerStaleAPIErrorWithLines(ctx, w, screen, terminalTitle, nil)
}

func (sp *Super) detectWorkerStaleAPIErrorWithLines(ctx context.Context, w *Worker, screen, terminalTitle string, tail []screenLineInfo) (workerAPIError, bool) {
	if sp == nil || w == nil || strings.TrimSpace(screen) == "" {
		return workerAPIError{}, false
	}
	hasBg := hasBackground(screen)
	if screenLooksActivelyWorking(screen) {
		return workerAPIError{}, false
	}
	authOpts := sp.workerAuthDetectOptions(w)
	if !hasBg {
		lines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
		boundary := analyzeCollieInputBoundary(lines, authOpts)
		if wall, ok := detectCLIAuthWallWithBoundary(lines, boundary, workerRetryStart(lines, boundary)); ok {
			return workerAPIError{Message: clip(trimWorkerErrorLine(wall.Reason), 200), Retryable: false}, true
		}
	}
	if hasBg {
		if screenAsks(screen) || !screenHasIdlePromptIgnoringBg(screen) {
			return workerAPIError{}, false
		}
	} else if screenAsks(screen) || !screenLooksIdle(screen) {
		return workerAPIError{}, false
	}
	accept := func(info workerAPIError) bool {
		if info.Message == "" {
			return false
		}
		if hasBg {
			return !info.Retryable && isQuotaExhaustedError(info.Message)
		}
		return true
	}
	hasResend := screenHasResendPrompt(screen)
	// Prefer a local structured transcript when present: explicit error tails
	// fast-fail immediately. A verified clean turn suppresses unprefixed
	// history/prose false positives on PTY, while NEVER bypassing explicit
	// PTY 402, ⚠/■ error banners, or CLI AuthWall checks.
	info, hasErr, cleanTurn, cleanSummary := sp.inspectLocalWorkerTranscriptError(w, hasBg)
	if hasErr && accept(info) {
		return info, true
	}
	explicitOnly := cleanTurn && !hasResend
	if tail == nil {
		tail = workerActiveScreenLines(screen, authOpts)
	}
	if msg := workerStopLineWithMode(tail, cleanSummary, false, explicitOnly); msg != "" {
		if info := sp.enrichWorkerAPIError(w, classifyWorkerAPIError(msg)); accept(info) {
			return info, true
		}
	}
	if (hasResend || hasWorkingSpinnerTitle(terminalTitle)) && w.PaneID != "" && sp.s != nil && sp.s.herdr != nil {
		if rr, err := sp.s.herdr.Read(ctx, w.PaneID, "recent_unwrapped", "text", 40); err == nil {
			if !hasBg {
				lines := strings.Split(strings.ReplaceAll(rr.Text, "\r\n", "\n"), "\n")
				boundary := analyzeCollieInputBoundary(lines, authOpts)
				if wall, ok := detectCLIAuthWallWithBoundary(lines, boundary, workerRetryStart(lines, boundary)); ok {
					return workerAPIError{Message: clip(trimWorkerErrorLine(wall.Reason), 200), Retryable: false}, true
				}
			}
			if msg := workerStopLineWithMode(workerActiveScreenLines(rr.Text, authOpts), cleanSummary, false, explicitOnly); msg != "" {
				if info := sp.enrichWorkerAPIError(w, classifyWorkerAPIError(msg)); accept(info) {
					return info, true
				}
			}
		}
	}
	if hasResend && !hasBg {
		return sp.enrichWorkerAPIError(w, workerAPIError{
			Message:   workerResendFallbackErrorText,
			Retryable: true,
		}), true
	}
	return workerAPIError{}, false
}
