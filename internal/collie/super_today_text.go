package collie

import (
	"strings"
	"unicode/utf8"
)

func isASCIIAlnumByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// stripMarkdownLinksAndImages converts inline Markdown links `[label](dest)`
// and images `![alt](dest)` to their visible text, supporting relative paths
// and balanced parentheses inside destinations (e.g. `Foo_(bar)`).
func stripMarkdownLinksAndImages(s string) string {
	if !strings.Contains(s, "](") {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	i := 0
	for i < len(s) {
		isImg := s[i] == '!' && i+1 < len(s) && s[i+1] == '['
		isLink := s[i] == '[' && (i == 0 || !isASCIIAlnumByte(s[i-1]))
		if !isImg && !isLink {
			out.WriteByte(s[i])
			i++
			continue
		}
		labelStart := i + 1
		if isImg {
			labelStart = i + 2
		}
		// Find matching ']' for the label (nesting-safe for brackets inside label).
		bracketDepth := 1
		j := labelStart
		for j < len(s) && bracketDepth > 0 {
			if s[j] == '\\' && j+1 < len(s) {
				j += 2
				continue
			}
			if s[j] == '[' {
				bracketDepth++
			} else if s[j] == ']' {
				bracketDepth--
				if bracketDepth == 0 {
					break
				}
			}
			j++
		}
		if bracketDepth != 0 || j+1 >= len(s) || s[j+1] != '(' {
			out.WriteByte(s[i])
			i++
			continue
		}
		// Find matching ')' for the destination with balanced parentheses.
		parenDepth := 1
		k := j + 2
		for k < len(s) && parenDepth > 0 {
			if s[k] == '\\' && k+1 < len(s) {
				k += 2
				continue
			}
			if s[k] == '(' {
				parenDepth++
			} else if s[k] == ')' {
				parenDepth--
				if parenDepth == 0 {
					break
				}
			}
			k++
		}
		if parenDepth != 0 {
			out.WriteByte(s[i])
			i++
			continue
		}
		label := s[labelStart:j]
		out.WriteString(label)
		i = k + 1
	}
	return out.String()
}

// stripPairedAsteriskItalics removes paired single-asterisk Markdown italic
// delimiters (`*word*`) while preserving globs (`*.go`), math (`2*3`, `a * b`),
// and unmatched asterisks.
func stripPairedAsteriskItalics(s string) string {
	if !strings.ContainsRune(s, '*') {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	i := 0
	for i < len(s) {
		if s[i] != '*' {
			out.WriteByte(s[i])
			i++
			continue
		}
		// Reject opening '*' if adjacent to ASCII alnum on the left, followed by
		// space/'*'/EOS, or starting a file-glob extension like `*.go`.
		prevAlnum := i > 0 && isASCIIAlnumByte(s[i-1])
		nextSpaceOrStar := i+1 >= len(s) || s[i+1] == ' ' || s[i+1] == '\t' || s[i+1] == '*'
		nextGlobExt := i+2 < len(s) && s[i+1] == '.' && isASCIIAlnumByte(s[i+2])
		if prevAlnum || nextSpaceOrStar || nextGlobExt {
			out.WriteByte(s[i])
			i++
			continue
		}
		// Search for a valid closing '*'.
		closeIdx := -1
		for j := i + 1; j < len(s); j++ {
			if s[j] != '*' {
				continue
			}
			// Closing '*' must not be preceded by whitespace or '*'.
			if s[j-1] == ' ' || s[j-1] == '\t' || s[j-1] == '*' {
				continue
			}
			// Closing '*' must not be immediately followed by ASCII alnum or a file-glob extension (`.ext`).
			if j+1 < len(s) {
				if isASCIIAlnumByte(s[j+1]) {
					continue
				}
				if s[j+1] == '.' && j+2 < len(s) && isASCIIAlnumByte(s[j+2]) {
					continue
				}
			}
			closeIdx = j
			break
		}
		if closeIdx > i+1 {
			out.WriteString(s[i+1 : closeIdx])
			i = closeIdx + 1
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

// stripPairedUnderscoreItalics removes paired `_word_` Markdown emphasis while
// preserving snake_case identifiers (`foo_bar_baz`) and unmatched underscores.
func stripPairedUnderscoreItalics(s string) string {
	if !strings.ContainsRune(s, '_') {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	i := 0
	for i < len(s) {
		if s[i] != '_' {
			out.WriteByte(s[i])
			i++
			continue
		}
		prevAlnum := i > 0 && (isASCIIAlnumByte(s[i-1]) || s[i-1] == '_')
		nextBad := i+1 >= len(s) || s[i+1] == ' ' || s[i+1] == '\t' || s[i+1] == '_'
		if prevAlnum || nextBad {
			out.WriteByte(s[i])
			i++
			continue
		}
		closeIdx := -1
		for j := i + 1; j < len(s); j++ {
			if s[j] != '_' {
				continue
			}
			if s[j-1] == ' ' || s[j-1] == '\t' || s[j-1] == '_' {
				continue
			}
			if j+1 < len(s) && (isASCIIAlnumByte(s[j+1]) || s[j+1] == '_') {
				continue
			}
			closeIdx = j
			break
		}
		if closeIdx > i+1 {
			out.WriteString(s[i+1 : closeIdx])
			i = closeIdx + 1
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

func cleanTodayInlineMarkdown(line string) string {
	line = todayRichBadgeRe.ReplaceAllString(line, "$1")
	line = todayHighlightRe.ReplaceAllString(line, "$1")
	line = stripMarkdownLinksAndImages(line)
	line = todayRefLinkRe.ReplaceAllString(line, "$1")
	line = todayAutoLinkRe.ReplaceAllString(line, "$1")
	line = todayHTMLBreakRe.ReplaceAllString(line, " ")
	line = todayHTMLTagRe.ReplaceAllString(line, "")
	line = todayEmphStripper.Replace(line)
	line = stripPairedAsteriskItalics(line)
	line = stripPairedUnderscoreItalics(line)
	line = todayMarkdownEscapeRe.ReplaceAllString(line, "$1")
	line = strings.Join(strings.Fields(line), " ")
	line = trimLeadingDecorEmoji(line)
	if strings.HasPrefix(line, "|") && strings.HasSuffix(line, "|") {
		cells := strings.Split(strings.Trim(line, "|"), "|")
		parts := make([]string, 0, len(cells))
		for _, c := range cells {
			if ct := strings.TrimSpace(c); ct != "" {
				parts = append(parts, ct)
			}
		}
		line = strings.Join(parts, " · ")
	}
	return strings.TrimSpace(line)
}

func isTodayPureLeadInLine(line string) bool {
	s := strings.TrimSpace(line)
	if s == "" {
		return true
	}
	return todayLeadZhPureRe.MatchString(s) || todayLeadEnPureRe.MatchString(s)
}

// todayGistWeight measures substantive characters (CJK=2, Latin/digit=1, punct/space=0)
// so pleasantry stripping never wipes out a short reply into a meaningless fragment.
func todayGistWeight(s string) int {
	w := 0
	for _, r := range s {
		switch {
		case (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) ||
			(r >= 0x3040 && r <= 0x30FF) || (r >= 0xAC00 && r <= 0xD7AF):
			w += 2
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			w++
		case r > 127 && !strings.ContainsRune("，。！？、；：（）【】《》“”‘’—–…·～", r):
			w++
		}
	}
	return w
}

var todayLowerCLIWords = map[string]bool{
	"go": true, "git": true, "npm": true, "npx": true, "sh": true,
	"bash": true, "curl": true, "ssh": true, "http": true, "https": true,
}

func capitalizeLeadEnglishWord(s string) string {
	if len(s) < 2 || s[0] < 'a' || s[0] > 'z' {
		return s
	}
	end := 0
	for end < len(s) && s[end] != ' ' && s[end] != '\t' {
		end++
	}
	word := s[:end]
	trimmed := strings.TrimRight(word, ".,;:!?")
	if len(trimmed) < 2 || todayLowerCLIWords[trimmed] {
		return s
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 'a' || trimmed[i] > 'z' {
			return s
		}
	}
	return string(s[0]-'a'+'A') + s[1:]
}

// stripTodayLeadIn strips common Chinese and English opening pleasantries or
// conversational lead-ins (e.g. "好的，", "收到，", "有条新的：", "刚查了一下，",
// "我来帮你…", "Heads up:", "Sure,", "Got it,") with a safe fallback guard:
// if the stripped result is empty, too short, or still a pure receipt, it
// returns the original sentence untouched.
func stripTodayLeadIn(raw string) string {
	orig := strings.TrimSpace(raw)
	if orig == "" {
		return ""
	}
	cand := orig
	strippedAny := false
	strippedEn := false
	for pass := 0; pass < 3; pass++ {
		next := cand
		if loc := todayLeadZhDelimRe.FindStringIndex(next); loc != nil && loc[0] == 0 {
			next = strings.TrimSpace(next[loc[1]:])
		} else if loc := todayLeadZhActionRe.FindStringIndex(next); loc != nil && loc[0] == 0 {
			next = strings.TrimSpace(next[loc[1]:])
		} else if loc := todayLeadEnDelimRe.FindStringIndex(next); loc != nil && loc[0] == 0 {
			next = strings.TrimSpace(next[loc[1]:])
			strippedEn = true
		} else if loc := todayLeadEnClauseRe.FindStringIndex(next); loc != nil && loc[0] == 0 {
			next = strings.TrimSpace(next[loc[1]:])
			strippedEn = true
		}
		if next == cand {
			break
		}
		strippedAny = true
		cand = next
	}
	if !strippedAny {
		return orig
	}
	cand = strings.TrimLeft(cand, ",:：，、—–-· ")
	cand = strings.TrimSpace(cand)
	if cand == "" || todayGistWeight(cand) < 5 || isTodayShortReceipt(cand) {
		return orig
	}
	if strippedEn {
		cand = capitalizeLeadEnglishWord(cand)
	}
	return cand
}

// cleanTodayExplicitSummary removes residual Markdown/link shells and opening
// pleasantries from an explicit TopicMeta summary while preserving concise
// multi-clause summaries without cutting at semicolons.
func cleanTodayExplicitSummary(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = todayDetailsBlockRe.ReplaceAllString(s, " ")
	s = todaySVGBlockRe.ReplaceAllString(s, " ")
	s = stripMarkdownFencesForArtifacts(s)
	s = todayStrayFenceRe.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, "\n", " ")
	for {
		next := todayQuoteRe.ReplaceAllString(s, "")
		next = todayHeadingRe.ReplaceAllString(next, "")
		next = todayListPrefixRe.ReplaceAllString(next, "")
		next = strings.TrimSpace(next)
		if next == s {
			break
		}
		s = next
	}
	s = cleanTodayInlineMarkdown(s)
	if s == "" {
		return strings.TrimSpace(raw)
	}
	s = stripTodayLeadIn(s)
	return clipRunes(s, topicSummaryMaxRunes)
}

// todayGist deterministically purifies a raw message into a crisp single-line
// gist for the Today view: strips residual Markdown/HTML/link shells, skips
// pure pleasantry lines, removes CN/EN opening pleasantries with an empty/short
// fallback guard, cuts at the first sentence, and bounds length to maxRunes.
func todayGist(raw string, maxRunes int) string {
	chosen := extractTodayCleanedLine(raw, true)
	if chosen == "" {
		return ""
	}
	chosen = stripTodayLeadIn(chosen)
	chosen = firstSentenceCut(chosen)
	if maxRunes > 0 {
		return clipRunes(chosen, maxRunes)
	}
	return chosen
}

// extractFirstSentenceSummary strips Markdown/HTML/code noise and returns a
// single clean first sentence bounded to maxRunes.
func extractFirstSentenceSummary(raw string, maxRunes int) string {
	chosen := extractTodayCleanedLine(raw, false)
	if chosen == "" {
		return ""
	}
	chosen = firstSentenceCut(chosen)
	if maxRunes > 0 {
		return clipRunes(chosen, maxRunes)
	}
	return chosen
}

func extractTodayCleanedLine(raw string, skipPureLeadIn bool) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	text = todayDetailsBlockRe.ReplaceAllString(text, "\n")
	text = todaySVGBlockRe.ReplaceAllString(text, "\n")
	text = stripMarkdownFencesForArtifacts(text)
	text = todayStrayFenceRe.ReplaceAllString(text, "\n")

	lines := strings.Split(text, "\n")
	var chosen string
	var pendingLabel string
	var leadFallback string
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || todayHRuleRe.MatchString(line) || todayTableSepRe.MatchString(line) {
			continue
		}
		// Strip blockquote / heading / list / step markers.
		isHeading := todayHeadingRe.MatchString(line)
		for {
			next := todayQuoteRe.ReplaceAllString(line, "")
			next = todayHeadingRe.ReplaceAllString(next, "")
			next = todayListPrefixRe.ReplaceAllString(next, "")
			next = strings.TrimSpace(next)
			if next == line {
				break
			}
			line = next
		}
		if line == "" || todayCalloutRe.MatchString(line) {
			continue
		}
		line = cleanTodayInlineMarkdown(line)
		if line == "" {
			continue
		}
		// Skip bare-URL-only lines when better prose follows.
		if strings.HasPrefix(strings.ToLower(line), "http://") || strings.HasPrefix(strings.ToLower(line), "https://") {
			if !strings.Contains(line, " ") {
				continue
			}
		}
		if skipPureLeadIn && pendingLabel == "" && isTodayPureLeadInLine(line) {
			if leadFallback == "" {
				leadFallback = line
			}
			continue
		}
		// If this line is just a short label ending in ":" / "：" or a short Markdown heading,
		// combine with the next substantive line so summaries never stop at a bare heading.
		isColonLabel := (strings.HasSuffix(line, ":") || strings.HasSuffix(line, "：")) && utf8.RuneCountInString(line) <= 18
		isShortHeading := isHeading && utf8.RuneCountInString(line) <= 24 && !strings.HasSuffix(line, "。") && !strings.HasSuffix(line, ".") && !strings.HasSuffix(line, "!") && !strings.HasSuffix(line, "！")
		if (isColonLabel || isShortHeading) && pendingLabel == "" {
			pendingLabel = line
			continue
		}
		if pendingLabel != "" {
			sep := " — "
			if strings.HasSuffix(pendingLabel, ":") || strings.HasSuffix(pendingLabel, "：") {
				sep = " "
			}
			chosen = pendingLabel + sep + line
			pendingLabel = ""
		} else {
			chosen = line
		}
		break
	}
	if chosen == "" {
		chosen = strings.TrimRight(pendingLabel, ":： ")
	}
	if chosen == "" {
		chosen = leadFallback
	}
	return strings.TrimSpace(chosen)
}

var todayFriendlyErrorZh = map[string]string{
	"rate_limit":     "请求过于频繁，稍后会自动重试",
	"quota":          "模型额度已用完，需要切换引擎或补充配额",
	"auth":           "登录或 API 凭据已失效，需要重新认证",
	"timeout":        "请求响应超时，请稍后重试",
	"network":        "网络连接异常，暂时无法连通服务",
	"context_length": "上下文超出模型上限，需精简或新开对话",
	"overloaded":     "模型服务暂时过载，请稍后再试",
	"refusal":        "触发上游安全拒答，请切换引擎或新开会话",
	"stream_cut":     "响应流中途中断，可稍后重试或切换引擎",
	"server_error":   "上游服务暂时异常，请稍后重试",
	"region":         "当前网络地区不支持该模型服务",
	"model_invalid":  "所选模型不可用，请在设置中检查模型配置",
	"unknown":        "执行遇到异常，点进话题查看详情",
}

func isTodayProseLead(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	return todayErrProseEnRe.MatchString(t) || todayErrProseZhRe.MatchString(t)
}

// looksLikeTodayRawError reports whether unmarked text is clearly a raw API
// error, JSON error payload, stack trace, or transport failure rather than
// normal engineering prose discussing errors (e.g. "Fixed the 429 retry bug",
// "已修复 context deadline exceeded", or a postmortem quoting JSON/stack fences).
func looksLikeTodayRawError(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	// Strip <details> and fenced code blocks first so postmortems / fix notes
	// quoting sample JSON errors or stack traces never misclassify as live errors.
	prose := strings.TrimSpace(stripMarkdownFencesForArtifacts(todayDetailsBlockRe.ReplaceAllString(s, "\n")))
	if prose == "" {
		// Pure fenced-code payload with zero prose outside: inspect inner text so
		// pasted raw stack traces or JSON errors still get humanized.
		inner := strings.TrimSpace(todayStrayFenceRe.ReplaceAllString(s, "\n"))
		if inner == "" {
			return false
		}
		firstInner := strings.TrimSpace(firstLine(inner))
		return todayErrStackRe.MatchString(inner) || (strings.HasPrefix(firstInner, "{") && todayErrRawJSONRe.MatchString(inner))
	}
	firstRaw := strings.TrimSpace(firstLine(prose))
	firstClean := extractTodayCleanedLine(prose, true)
	if isTodayProseLead(firstRaw) || isTodayProseLead(firstClean) || isTodayProseLead(stripTodayLeadIn(firstClean)) {
		return false
	}
	if todayErrStackRe.MatchString(prose) {
		return true
	}
	if strings.HasPrefix(firstRaw, "{") && todayErrRawJSONRe.MatchString(prose) {
		return true
	}
	if todayErrStructLeadRe.MatchString(firstRaw) || workerSummaryLeadRe.MatchString(firstRaw) || todayErrBareLeadRe.MatchString(firstRaw) || isTimeBudgetTimeoutError(firstRaw) {
		return true
	}
	return false
}

// todayFriendlyErrorStrict classifies unmarked text only when it unmistakably
// looks like a raw error/stack/JSON failure, avoiding false positives on normal
// engineering discussion.
func todayFriendlyErrorStrict(raw string) (kind string, summary string) {
	if !looksLikeTodayRawError(raw) {
		return "", ""
	}
	return todayFriendlyError(raw)
}

// todayFriendlyError maps raw low-level error strings (HTTP 429/401/403/5xx,
// quota/budget exhaustion, timeout/deadline exceeded, network/connection
// refused, context length, overloaded, stack traces, JSON payloads) into a
// structured error_kind and concise human-readable Chinese fallback phrase.
// Frontend i18n localizes error_kind into zh/en automatically.
func todayFriendlyError(raw string) (kind string, summary string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	switch {
	case hardQuotaLineMatches(s) || todayErrBudgetRe.MatchString(stripTimeBudgetPhrases(s)) || (isQuotaExhaustedError(s) && !todayErrRateLimitRe.MatchString(s)):
		kind = "quota"
	case isRegionRestrictedError(s):
		kind = "region"
	case todayErrContextLenRe.MatchString(s):
		kind = "context_length"
	case isWorkerContentBlockedError(s):
		kind = "refusal"
	case isWorkerOverloadedError(s) || todayErrOverloadedRe.MatchString(s):
		kind = "overloaded"
	case todayErrRateLimitRe.MatchString(s):
		kind = "rate_limit"
	case isWorkerStreamCutError(s):
		kind = "stream_cut"
	case isWorkerCLIAuthError(s) || todayErrAuthRe.MatchString(s):
		kind = "auth"
	case todayErrTimeoutRe.MatchString(s) || isTimeBudgetTimeoutError(s):
		kind = "timeout"
	case networkTransportErrRe.MatchString(s):
		kind = "network"
	case todayErrServerRe.MatchString(s):
		kind = "server_error"
	case todayErrModelRe.MatchString(s):
		kind = "model_invalid"
	case todayErrStackRe.MatchString(s) || todayErrRawJSONRe.MatchString(s) || todayErrGenericTechRe.MatchString(s):
		kind = "unknown"
	default:
		return "", ""
	}
	return kind, todayFriendlyErrorZh[kind]
}

func firstSentenceCut(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	for i, r := range runes {
		switch r {
		case '。', '！', '？', '；':
			if i >= 4 {
				return strings.TrimSpace(string(runes[:i+1]))
			}
		case '.', '!', '?', ';':
			// Only break on ASCII punctuation when followed by whitespace or end of string,
			// avoiding version strings (v0.5.1), decimals (3.14), and filenames (report.md).
			atEnd := i+1 >= len(runes)
			nextSpace := !atEnd && (runes[i+1] == ' ' || runes[i+1] == '\t')
			prevDigit := i > 0 && runes[i-1] >= '0' && runes[i-1] <= '9'
			if (atEnd || nextSpace) && i >= 6 && !(r == '.' && prevDigit && i < 10) {
				return strings.TrimSpace(string(runes[:i+1]))
			}
		}
	}
	return s
}
