package collie

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// claudeTailErrorWindow bounds the maximum tail bytes read from a Claude
	// Code session JSONL when inspecting a generic mid-response stream error,
	// preventing unbounded reads on multi-hundred-megabyte sessions.
	claudeTailErrorWindow = 128 << 10
	// claudeTailErrorMaxLines caps how many non-empty trailing JSONL lines are
	// inspected while skipping post-error housekeeping records.
	claudeTailErrorMaxLines = 64
	// claudeFallbackRecentModWindow bounds how old a session JSONL may be when
	// falling back to cwd-based lookup (only when explicit session ID is absent).
	claudeFallbackRecentModWindow = 30 * time.Minute
)

// workerContentBlockPattern matches deterministic upstream content moderation,
// copyright/recitation, safety classifier refusal, or content filter rejections
// that will repeat on the same conversation prefix and therefore must
// short-circuit blind in-session auto-retry. Shared by Worker and Router paths.
const workerContentBlockPattern = `(?:` +
	`(?:request|response|output|prompt|content|message)\s+(?:above\s+)?(?:was\s+)?(?:blocked|rejected|filtered|stopped|halted|flagged|refused)\s+(?:due\s+to|by)\b[^.\n]{0,120}\b(?:copyright|recitation|prohibited|safety(?:\s+classifier)?|policy|content\s+(?:filter|filtering|moderation|policy|guidelines?|management)|harmful|violation)` +
	`|blocked\s+(?:due\s+to|by)\s+(?:the\s+)?(?:copyright|recitation|prohibited|safety(?:\s+(?:filter|filters|settings|policy|guidelines?|classifier))?|content\s+(?:filter|filtering|moderation|policy|guidelines?|management\s+policy)|usage\s+policy)` +
	`|(?:was\s+)?(?:stopped|blocked|halted|flagged|interrupted|refused)\s+by\s+(?:a\s+|the\s+)?(?:safety\s+classifier|content\s+filter(?:ing)?(?:\s+policy)?)\b` +
	`|not\s+run\s*:[^\n]{0,120}\bsafety\s+classifier\b` +
	`|this\s+model['’]s\s+safeguards\s+flagged\s+this\s+(?:message|request|response)\b` +
	`|\bprohibited_content\b` +
	`|\b(?:Input|Output)(?:Text|Image)?SensitiveContentDetected\b` +
	`|(?:the\s+)?(?:request|response|output|prompt|message)\s+failed\s+because\s+(?:the\s+)?(?:content|(?:input|output)\s+(?:text|image))\s+may\s+contain\s+sensitive\s+information\b` +
	`|\b(?:finish_reason|block_reason|stop_reason|code|status|error)["']?\s*[:=]\s*["']?(?:PROHIBITED_CONTENT|RECITATION|SAFETY|CONTENT_FILTER|REFUSAL)\b` +
	`|violat(?:es?|ed|ing)\s+(?:our\s+|the\s+)?(?:usage|content|safety)\s+polic(?:y|ies)\b` +
	`|触发风控|内容审核(?:拦截|未通过|不通过|拒绝)?|敏感内容(?:拦截|拒绝)?` +
	`)`

// contentBlockBannerPattern anchors content-block / safety-classifier refusal
// notices at the start of an unmarked assistant line or terminal banner so
// ordinary narrative prose discussing moderation/classifiers never false-triggers.
const contentBlockBannerPattern = `^(?:(?:api\s+error(?:\s*:\s*\d{3})?\s*[:\-—–]?\s*|error\s*[:\-—–]\s*)?)(?:` +
	`(?:your\s+|claude['’]s\s+)?(?:request|response|output|prompt|content|message)\s+(?:above\s+)?(?:was\s+)?(?:blocked|rejected|filtered|stopped|halted|flagged|refused)\s+(?:due\s+to|by)\b[^\n]{0,120}\b(?:copyright|recitation|prohibited|safety(?:\s+classifier)?|policy|content\s+(?:filter|filtering|moderation|policy|guidelines?|management)|harmful|violation)` +
	`|not\s+run\s*:[^\n]{0,120}\bsafety\s+classifier\b` +
	`|(?:was\s+)?(?:stopped|blocked|halted|flagged|interrupted|refused)\s+by\s+(?:a\s+|the\s+)?(?:safety\s+classifier|content\s+filter(?:ing)?(?:\s+policy)?)\b` +
	`|this\s+model['’]s\s+safeguards\s+flagged\s+this\s+(?:message|request|response)\b` +
	`|blocked\s+(?:due\s+to|by)\s+(?:the\s+)?(?:copyright|recitation|prohibited|safety(?:\s+(?:filter|filters|settings|policy|guidelines?|classifier))?|content\s+(?:filter|filtering|moderation|policy|guidelines?|management\s+policy)|usage\s+policy)\b` +
	`|prohibited_content\b` +
	`|(?:Input|Output)(?:Text|Image)?SensitiveContentDetected\b` +
	`|(?:the\s+)?(?:request|response|output|prompt|message)\s+failed\s+because\s+(?:the\s+)?(?:content|(?:input|output)\s+(?:text|image))\s+may\s+contain\s+sensitive\s+information\b` +
	`|(?:finish_reason|block_reason|stop_reason)\s*[:=]\s*["']?(?:PROHIBITED_CONTENT|RECITATION|SAFETY|CONTENT_FILTER|REFUSAL)\b` +
	`|(?:your\s+(?:request|message|prompt)\s+)?violat(?:es?|ed|ing)\s+(?:our\s+|the\s+)?(?:usage|content|safety)\s+polic(?:y|ies)\b` +
	`|触发风控|内容审核(?:拦截|未通过|不通过|拒绝)|敏感内容(?:拦截|拒绝)` +
	`)`

var (
	workerContentBlockRe            = regexp.MustCompile(`(?i)` + workerContentBlockPattern)
	contentBlockBannerRe            = regexp.MustCompile(`(?i)` + contentBlockBannerPattern)
	claudeSafetyClassifierToolResRe = regexp.MustCompile(`(?i)^not\s+run\s*:[^\n]{0,160}\bsafety\s+classifier\b`)

	// workerGenericStreamCutRe matches generic streaming interruption lines
	// where the terminal hides the underlying upstream error (such as Claude
	// Code's "API Error: Server error mid-response. The response above may be
	// incomplete."). Only these generic stream-cut errors trigger a bounded
	// tail lookup against the local Claude session JSONL.
	workerGenericStreamCutRe = regexp.MustCompile(`(?i)(?:server\s+error\s+mid-response|the\s+response\s+above\s+may\s+be\s+incomplete|api\s+error:\s*server\s+error\b|upstream\s+stream\s+error|\bstream\s+error\b)`)

	contentBlockReqIDRe     = regexp.MustCompile(`(?i)\s*\(?\b(?:request[_-]?id|req[_-]?id|trace[_-]?id|log[_-]?id|logid|correlation[_-]?id)\s*[:=]\s*[^\s,;)\]}"]+\)?`)
	contentBlockURLRe       = regexp.MustCompile(`(?i)\bhttps?://[^\s)\]}"]+`)
	contentBlockSecretRe    = regexp.MustCompile(`(?i)(?:\bbearer\s+[A-Za-z0-9._~+/=-]{8,}|\bsk-[A-Za-z0-9_-]{8,}|\b(?:api[_-]?key|access[_-]?token|secret|token)\s*[:=]\s*[^\s,;)\]}"]+)`)
	contentBlockSpacePuncRe = regexp.MustCompile(`\s+([.,;:])`)
)

func isWorkerContentBlockedError(msg string) bool {
	s := strings.TrimSpace(msg)
	if s == "" {
		return false
	}
	return workerContentBlockRe.MatchString(s)
}

// isContentBlockErrorBanner reports whether an unmarked assistant message or
// screen line itself starts with a refusal / safety-classifier / content-filter
// banner (as opposed to ordinary narrative prose mentioning those terms).
func isContentBlockErrorBanner(msg string) bool {
	s := trimWorkerErrorLine(strings.TrimSpace(msg))
	if s == "" {
		return false
	}
	first := firstLine(s)
	if contentBlockBannerRe.MatchString(first) {
		return true
	}
	// Tolerate a single wrapped short refusal message (<= 400 chars) whose
	// leading banner wraps across lines.
	if len(s) <= 400 {
		flat := strings.Join(strings.Fields(s), " ")
		if contentBlockBannerRe.MatchString(flat) {
			return true
		}
	}
	return false
}

// isClaudeSafetyClassifierToolResult matches Claude Code's runtime harness
// tool_result error emitted when a safety classifier aborts a tool call
// (e.g. "Not run: ... stopped by a safety classifier.").
func isClaudeSafetyClassifierToolResult(out string) bool {
	s := strings.TrimSpace(out)
	if s == "" || len(s) > 600 {
		return false
	}
	flat := strings.Join(strings.Fields(s), " ")
	return claudeSafetyClassifierToolResRe.MatchString(flat)
}

// isSafetyClassifierToolResult reports whether a tool_result output represents
// an upstream safety classifier / content filtering refusal rather than
// ordinary command stdout.
func isSafetyClassifierToolResult(out string, isErr bool) bool {
	if isClaudeSafetyClassifierToolResult(out) {
		return true
	}
	if !isErr {
		return false
	}
	return isContentBlockErrorBanner(out)
}

func isGenericStreamCutError(msg string) bool {
	s := strings.TrimSpace(msg)
	if s == "" {
		return false
	}
	return workerGenericStreamCutRe.MatchString(s)
}

type claudeTailRecord struct {
	Type              string          `json:"type"`
	Subtype           string          `json:"subtype"`
	IsSidechain       bool            `json:"isSidechain"`
	IsMeta            bool            `json:"isMeta"`
	IsAPIErrorMessage bool            `json:"isApiErrorMessage"`
	Error             json.RawMessage `json:"error"`
	StreamCutCause    string          `json:"streamCutCause"`
	StreamCutError    json.RawMessage `json:"streamCutError"`
	Cause             json.RawMessage `json:"cause"`
	Message           struct {
		StopReason string          `json:"stop_reason"`
		Content    json.RawMessage `json:"content"`
	} `json:"message"`
}

func hasNonNullJSON(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && !bytes.Equal(b, []byte("null"))
}

// extractClaudeErrorTexts unwraps nested JSON error envelopes (including
// stringified JSON inside streamCutError.message) into clean human-readable
// error strings ordered from cleanest to rawest.
func extractClaudeErrorTexts(raw json.RawMessage, depth int) []string {
	if depth > 3 || !hasNonNullJSON(raw) {
		return nil
	}
	trimmed := bytes.TrimSpace(raw)

	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		var out []string
		if strings.HasPrefix(s, "{") {
			out = append(out, extractClaudeErrorTexts([]byte(s), depth+1)...)
		} else if idx := strings.IndexByte(s, '{'); idx > 0 {
			out = append(out, extractClaudeErrorTexts([]byte(s[idx:]), depth+1)...)
		}
		if len(out) > 0 {
			return dedupeNonEmptyStrings(out)
		}
		return []string{s}
	}

	var obj struct {
		Formatted         string          `json:"formatted"`
		Message           json.RawMessage `json:"message"`
		Error             json.RawMessage `json:"error"`
		Detail            json.RawMessage `json:"detail"`
		Reason            json.RawMessage `json:"reason"`
		Code              string          `json:"code"`
		Status            string          `json:"status"`
		Type              string          `json:"type"`
		BlockReason       string          `json:"block_reason"`
		BlockReasonCamel  string          `json:"blockReason"`
		FinishReason      string          `json:"finish_reason"`
		FinishReasonCamel string          `json:"finishReason"`
	}
	if json.Unmarshal(trimmed, &obj) != nil {
		return nil
	}

	var out []string
	if v := strings.TrimSpace(obj.Formatted); v != "" {
		out = append(out, v)
	}
	errTexts := extractClaudeErrorTexts(obj.Error, depth+1)
	msgTexts := extractClaudeErrorTexts(obj.Message, depth+1)
	detailTexts := extractClaudeErrorTexts(obj.Detail, depth+1)
	reasonTexts := extractClaudeErrorTexts(obj.Reason, depth+1)

	out = append(out, errTexts...)
	out = append(out, msgTexts...)
	out = append(out, detailTexts...)
	out = append(out, reasonTexts...)

	primaryMsg := ""
	if len(msgTexts) > 0 {
		primaryMsg = msgTexts[0]
	} else if len(errTexts) > 0 {
		primaryMsg = errTexts[0]
	}
	appendTagged := func(label, val string) {
		val = strings.TrimSpace(val)
		if val == "" {
			return
		}
		tagged := val
		if label != "" {
			tagged = label + ": " + val
		}
		if primaryMsg != "" && !strings.Contains(strings.ToLower(primaryMsg), strings.ToLower(val)) {
			out = append(out, tagged+" — "+primaryMsg)
		}
		out = append(out, tagged)
	}
	appendTagged("", firstNonEmpty(strings.TrimSpace(obj.Code), strings.TrimSpace(obj.Status)))
	appendTagged("block_reason", firstNonEmpty(obj.BlockReason, obj.BlockReasonCamel))
	appendTagged("finish_reason", firstNonEmpty(obj.FinishReason, obj.FinishReasonCamel))
	return dedupeNonEmptyStrings(out)
}

func dedupeNonEmptyStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// sanitizeContentBlockReason strips control characters, request/trace IDs,
// URLs, and credential-like tokens from a matched upstream moderation reason
// so LastError and Router notifications stay concise and safe.
func sanitizeContentBlockReason(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	s := b.String()
	s = contentBlockSecretRe.ReplaceAllString(s, "[redacted]")
	s = contentBlockURLRe.ReplaceAllString(s, "")
	s = contentBlockReqIDRe.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, "()", "")
	s = strings.ReplaceAll(s, "[]", "")
	s = contentBlockSpacePuncRe.ReplaceAllString(s, "$1")
	s = strings.Join(strings.Fields(s), " ")
	s = trimWorkerErrorLine(s)
	s = strings.TrimRight(s, " ,;:|·")
	return clip(s, 200)
}

func matchClaudeTailRecordContentBlock(rec claudeTailRecord) string {
	candidates := make([]string, 0, 6)
	candidates = append(candidates, extractClaudeErrorTexts(rec.StreamCutError, 0)...)
	candidates = append(candidates, extractClaudeErrorTexts(rec.Error, 0)...)
	candidates = append(candidates, extractClaudeErrorTexts(rec.Cause, 0)...)
	if hasNonNullJSON(rec.Message.Content) {
		if txt := strings.TrimSpace(textOf(rec.Message.Content)); txt != "" {
			candidates = append(candidates, txt)
		}
	}
	for _, cand := range dedupeNonEmptyStrings(candidates) {
		if !isWorkerContentBlockedError(cand) {
			continue
		}
		if clean := sanitizeContentBlockReason(cand); clean != "" && isWorkerContentBlockedError(clean) {
			return clean
		}
	}
	if strings.EqualFold(strings.TrimSpace(rec.Message.StopReason), "refusal") {
		return "Response stopped by safety classifier (stop_reason: refusal)"
	}
	return ""
}

func extractClaudeToolResultRefusal(raw json.RawMessage) (reason string, hasToolResult bool, hasUserText bool) {
	if !hasNonNullJSON(raw) {
		return "", false, false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return "", false, strings.TrimSpace(s) != ""
	}
	var blocks []struct {
		Type    string          `json:"type"`
		Text    string          `json:"text"`
		Content json.RawMessage `json:"content"`
		IsError bool            `json:"is_error"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return "", false, false
	}
	for _, b := range blocks {
		switch b.Type {
		case "tool_result":
			hasToolResult = true
			out := textOf(b.Content)
			if isSafetyClassifierToolResult(out, b.IsError) && reason == "" {
				if clean := sanitizeContentBlockReason(out); clean != "" {
					reason = clean
				} else {
					reason = clip(oneLine(out), 200)
				}
			}
		case "text":
			if strings.TrimSpace(b.Text) != "" {
				hasUserText = true
			}
		}
	}
	return reason, hasToolResult, hasUserText
}

func parseClaudeTailContentBlockError(data []byte) string {
	lines := bytes.Split(data, []byte{'\n'})
	inspected := 0
	seenAPIError := false
	for i := len(lines) - 1; i >= 0 && inspected < claudeTailErrorMaxLines; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		inspected++
		var rec claudeTailRecord
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		if rec.IsSidechain {
			continue
		}
		hasStreamCutErr := hasNonNullJSON(rec.StreamCutError)
		isSysAPIError := rec.Type == "system" && rec.Subtype == "api_error"
		isRefusalAssistant := rec.Type == "assistant" && strings.EqualFold(strings.TrimSpace(rec.Message.StopReason), "refusal")
		isAPIErrorRec := rec.IsAPIErrorMessage || hasStreamCutErr || isSysAPIError || isRefusalAssistant
		if isAPIErrorRec {
			// Never cross from the latest API error record into an older turn's
			// isApiErrorMessage record.
			if seenAPIError && rec.IsAPIErrorMessage {
				return ""
			}
			if reason := matchClaudeTailRecordContentBlock(rec); reason != "" {
				return reason
			}
			// If this latest API error record explicitly captured a non-content-block
			// streamCutError (e.g. genuine 5xx/network failure), stop immediately.
			if hasStreamCutErr {
				return ""
			}
			if rec.IsAPIErrorMessage {
				seenAPIError = true
			}
			continue
		}
		switch rec.Type {
		case "assistant":
			if hasNonNullJSON(rec.Message.Content) {
				if txt := strings.TrimSpace(textOf(rec.Message.Content)); isContentBlockErrorBanner(txt) {
					if clean := sanitizeContentBlockReason(txt); clean != "" {
						return clean
					}
					return clip(oneLine(txt), 200)
				}
			}
			// A normal non-error assistant message means either the turn
			// recovered or we crossed before the error's turn boundary.
			return ""
		case "user":
			if reason, hasToolRes, hasUserTxt := extractClaudeToolResultRefusal(rec.Message.Content); reason != "" {
				return reason
			} else if hasToolRes && !hasUserTxt {
				// Tool-result entries belong to the in-progress turn; keep
				// walking back to inspect the preceding assistant stop_reason.
				continue
			}
			if !rec.IsMeta {
				return ""
			}
		}
	}
	return ""
}

// readClaudeTailContentBlockError performs a bounded tail read (at most
// claudeTailErrorWindow bytes) on a Claude Code session JSONL and returns a
// concise sanitized reason if the latest API error is a deterministic content
// moderation or safety block. Any missing, unreadable, malformed, or oversized
// partial-line case silently returns "".
func readClaudeTailContentBlockError(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	f, err := tccPermGuard.open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 {
		return ""
	}
	size := fi.Size()
	start := int64(0)
	if size > claudeTailErrorWindow {
		start = size - claudeTailErrorWindow
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return ""
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, claudeTailErrorWindow+1))
	if err != nil || len(data) == 0 {
		return ""
	}
	if start > 0 {
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			// Single trailing line exceeded claudeTailErrorWindow: do not parse
			// a truncated JSON fragment; safely fall back to default handling.
			return ""
		}
		data = data[nl+1:]
	}
	return parseClaudeTailContentBlockError(data)
}

// locateClaudeWorkerSessionJSONL resolves the local Claude Code session JSONL
// for a worker without holding Super.mu. When an explicit session ID is known
// (either on the Worker or bound to its pane), only that exact session file is
// checked so another worker's transcript is never cross-read. Otherwise it
// tries guessClaude and falls back to the most recently modified non-sidechain
// JSONL in the worker's Claude project directory.
func (sp *Super) locateClaudeWorkerSessionJSONL(localPane, sess, cwd, workerName string) string {
	if sp == nil || sp.s == nil {
		return ""
	}
	root := sp.s.claudeConfigDir()
	if root == "" {
		return ""
	}

	explicitSess := strings.TrimSpace(sess)
	if explicitSess == "" && localPane != "" {
		explicitSess = strings.TrimSpace(sp.s.boundSessionFor("claude", localPane))
	}
	if explicitSess != "" {
		return findClaudeSessionByID(root, explicitSess, cwd)
	}

	if localPane != "" {
		if p := sp.s.guessClaude(root, localPane, cwd); p != "" {
			return p
		}
	}
	if cwd == "" {
		return ""
	}

	var excluded map[string]bool
	if localPane != "" {
		excluded = sp.s.collectExcludedSessions("claude", localPane)
	}
	var bestPath string
	var bestMod time.Time
	bestExact := false
	recentCutoff := time.Now().Add(-claudeFallbackRecentModWindow)
	home := ""
	if sp != nil && sp.s != nil {
		home = sp.s.home
	}
	for _, dir := range claudeProjectDirsForHome(home, root, cwd) {
		entries, err := tccPermGuard.readDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || !isClaudeCandidateFile(ent.Name()) {
				continue
			}
			p := filepath.Join(dir, ent.Name())
			if isPathClaimedByOther(p, localPane) {
				continue
			}
			if sid := claudeSessionID(p); sid != "" && excluded[sid] {
				continue
			}
			fi, err := tccPermGuard.stat(p)
			if err != nil || !fi.Mode().IsRegular() || fi.Size() <= 0 || fi.ModTime().Before(recentCutoff) {
				continue
			}
			meta := claudeTranscriptMeta(p, fi)
			if meta.sidechain || meta.isRouter {
				continue
			}
			if meta.workerName != "" && workerName != "" && meta.workerName != workerName {
				continue
			}
			if meta.cwd != "" && !sameDirForHome(home, meta.cwd, cwd) {
				continue
			}
			exact := workerName != "" && meta.workerName == workerName
			if bestPath == "" || (exact && !bestExact) || (exact == bestExact && fi.ModTime().After(bestMod)) {
				bestPath = p
				bestMod = fi.ModTime()
				bestExact = exact
			}
		}
	}
	return bestPath
}

// enrichWorkerAPIError refines a retryable generic mid-response stream error
// on a local Claude Code worker by boundedly inspecting the tail of its
// session JSONL. If the latest underlying API error is a deterministic content
// moderation or safety block, it reclassifies the error as non-retryable and
// replaces the generic message with the concise sanitized real reason.
// Caller must NOT hold Super.mu or Super.transcriptsMu.
func (sp *Super) enrichWorkerAPIError(w *Worker, errInfo workerAPIError) workerAPIError {
	return sp.enrichWorkerAPIErrorWithPath(w, errInfo, "")
}

func (sp *Super) enrichWorkerAPIErrorWithPath(w *Worker, errInfo workerAPIError, hintPath string) workerAPIError {
	if sp == nil || w == nil || !errInfo.Retryable || errInfo.ContentBlocked || errInfo.Message == "" {
		return errInfo
	}
	if !isGenericStreamCutError(errInfo.Message) {
		return errInfo
	}

	sp.mu.Lock()
	kind, sess, cwd, paneID, machine, name := w.Kind, w.Session, w.Cwd, w.PaneID, w.Machine, w.Name
	sp.mu.Unlock()

	localPane, paneMachine := split(strings.TrimSpace(paneID))
	if machine != "" || paneMachine != "" {
		return errInfo
	}
	txKind := ""
	if sp.s != nil {
		txKind = sp.s.resolveTranscriptKind(kind)
	} else if isClaudeAgentKind(kind) {
		txKind = "claude"
	}
	if txKind != "claude" {
		return errInfo
	}

	path := strings.TrimSpace(hintPath)
	if path == "" {
		path = sp.locateClaudeWorkerSessionJSONL(localPane, sess, cwd, name)
	}
	if path == "" {
		return errInfo
	}
	reason := readClaudeTailContentBlockError(path)
	if reason == "" {
		return errInfo
	}
	log.Printf("worker %s: detected deterministic content block in Claude session tail; short-circuiting auto-retry (%s)", name, reason)
	return workerAPIError{
		Message:        reason,
		Kind:           engineFailRefusal,
		Retryable:      false,
		ContentBlocked: true,
	}
}
