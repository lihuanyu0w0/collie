package collie

import (
	"log"
	"regexp"
	"strings"
)

// Unified outbound secret-leak prevention (DLP) bus.
//
// Every external outbound delivery path (IM replies/notices, card PATCH
// updates, feedback-group replies, code-forge comments, local lark-cli
// fallback, generic webhooks, and peer-to-peer messages) checks outbound text
// through detectOutboundSecretLeak before leaving the local Hub. Matches are
// blocked (or redacted on card resolution updates) with a structured audit log
// that never includes the plaintext secret or message payload.

const outboundDLPRedactedSummary = "已在网页端处理（内容已安全脱敏）"

type outboundSecretPattern struct {
	label         string
	re            *regexp.Regexp
	extractBody   func(token string) string
	alwaysStrict  bool
	checkDocDummy bool
}

var outboundSecretLeakPatterns = []outboundSecretPattern{
	{
		label:        "私钥内容",
		re:           regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`),
		alwaysStrict: true,
	},
	{
		label: "好狗友令牌",
		re:    regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(clp_[A-Za-z0-9_-]{32,})(?:[^A-Za-z0-9_-]|$)`),
		extractBody: func(m string) string {
			return strings.TrimPrefix(m, "clp_")
		},
	},
	{
		label: "GitHub 令牌",
		re:    regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])((?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,}))(?:[^A-Za-z0-9_-]|$)`),
		extractBody: func(m string) string {
			if _, body, ok := strings.Cut(m, "_"); ok {
				return strings.TrimPrefix(body, "pat_")
			}
			return m
		},
	},
	{
		label: "GitLab 令牌",
		re:    regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(glpat-[A-Za-z0-9_-]{20,})(?:[^A-Za-z0-9_-]|$)`),
		extractBody: func(m string) string {
			return strings.TrimPrefix(m, "glpat-")
		},
	},
	{
		// Matches both standalone "<bot_id>:<35-char-token>" and official Bot API
		// URLs like "https://api.telegram.org/bot<bot_id>:<35-char-token>/sendMessage",
		// including tokens that end with '-'.
		label: "Telegram Bot 令牌",
		re:    regexp.MustCompile(`(?:\b|(?i:bot))(\d{8,12}:[A-Za-z0-9_-]{35})(?:[^A-Za-z0-9_-]|$)`),
		extractBody: func(m string) string {
			if _, body, ok := strings.Cut(m, ":"); ok {
				return body
			}
			return m
		},
	},
	{
		label: "API 密钥",
		re:    regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])((?:sk-[A-Za-z0-9_-]{20,}|(?:AKIA|ASIA)[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{10,}|AIza[0-9A-Za-z_-]{35}))(?:[^A-Za-z0-9_-]|$)`),
		extractBody: func(m string) string {
			switch {
			case strings.HasPrefix(m, "sk-"):
				return strings.TrimPrefix(m, "sk-")
			case strings.HasPrefix(m, "AKIA"), strings.HasPrefix(m, "ASIA"):
				return m[4:]
			case strings.HasPrefix(m, "AIza"):
				return m[4:]
			default:
				if _, body, ok := strings.Cut(m, "-"); ok {
					return body
				}
				return m
			}
		},
	},
	{
		// Covers HTTP headers ("Authorization: Bearer ...") and JSON/JS objects
		// ({"Authorization": "Bearer ..."}).
		label: "Bearer 凭据",
		re:    regexp.MustCompile(`(?i)\bAuthorization["']?\s*:\s*["']?Bearer\s+([A-Za-z0-9._~+/=-]{20,})`),
	},
	{
		// URL userinfo credentials such as https://user:pass@host or socks5://u:p@host.
		label:         "URL 凭据",
		re:            regexp.MustCompile(`(?i)\b(?:https?|socks5h?|ftp|postgres(?:ql)?|mysql|redis|amqp|mongodb(?:\+srv)?)://[^/\s:@<>]{1,64}:([^/\s@<>]{4,128})@[^\s/]+`),
		checkDocDummy: true,
	},
	{
		// High-confidence credential query parameters in URLs (?token=..., &api_key=..., etc.).
		label:         "URL 令牌参数",
		re:            regexp.MustCompile(`(?i)[?&](?:access_token|api_key|apikey|auth_token|client_secret|private_token|bot_token|token)=([A-Za-z0-9._~%+-]{12,})(?:[^A-Za-z0-9._~%+-]|$)`),
		checkDocDummy: true,
	},
}

// isLowDiversityPlaceholderBody reports whether a matched credential body is an
// obvious repeated-character redaction/placeholder (e.g., "xxxxxxxxxxxxxxxxxxxx",
// "00000000000000000000", or "****") so documentation examples do not false-positive.
func isLowDiversityPlaceholderBody(body string) bool {
	s := strings.TrimSpace(body)
	if len(s) < 4 {
		return false
	}
	if strings.Trim(s, "*xX0._-") == "" {
		return true
	}
	if len(s) < 10 {
		return false
	}
	seen := make(map[rune]struct{}, 4)
	for _, r := range s {
		if r == '-' || r == '_' {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		seen[r] = struct{}{}
		if len(seen) > 2 {
			return false
		}
	}
	return len(seen) <= 2
}

func isDocDummySecret(body string) bool {
	low := strings.ToLower(strings.TrimSpace(body))
	switch low {
	case "password", "passwd", "secret", "changeme", "example",
		"your_password", "your-password", "your_token", "your-token",
		"your_api_key", "your-api-key", "placeholder", "replace_me", "replace-me":
		return true
	}
	return strings.Contains(low, "placeholder") ||
		strings.Contains(low, "your_token") ||
		strings.Contains(low, "your-token") ||
		strings.Contains(low, "your_api_key") ||
		strings.Contains(low, "your-api-key") ||
		strings.Contains(low, "example_token")
}

// detectOutboundSecretLeak inspects text for registered local credentials, the
// Hub master token, or high-confidence secret patterns. It returns a neutral
// human-readable category label and true when outbound delivery must be blocked.
func detectOutboundSecretLeak(text string, secrets *SecretStore, masterToken string) (string, bool) {
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	if secrets != nil && secrets.Redact(text) != text {
		return "本机已注册凭据/密钥", true
	}
	if mt := strings.TrimSpace(masterToken); len(mt) >= 8 && strings.Contains(text, mt) {
		return "Hub 访问令牌", true
	}
	for _, pat := range outboundSecretLeakPatterns {
		for off := 0; off < len(text); {
			loc := pat.re.FindStringSubmatchIndex(text[off:])
			if loc == nil {
				break
			}
			if pat.alwaysStrict {
				return pat.label, true
			}
			token := text[off+loc[0] : off+loc[1]]
			if len(loc) >= 4 && loc[2] >= 0 && loc[3] > loc[2] {
				token = text[off+loc[2] : off+loc[3]]
			}
			body := token
			if pat.extractBody != nil {
				body = pat.extractBody(token)
			}
			if !isLowDiversityPlaceholderBody(body) && (!pat.checkDocDummy || !isDocDummySecret(body)) {
				return pat.label, true
			}
			advance := loc[1]
			if len(loc) >= 4 && loc[3] > loc[0] {
				advance = loc[3]
			}
			if advance <= 0 {
				advance = 1
			}
			off += advance
		}
	}
	return "", false
}

// redactOutboundSummaryIfLeaked returns a safe placeholder when summary (or
// fullRawText before truncation) triggers DLP, logging metadata without secrets.
func redactOutboundSummaryIfLeaked(channel, ref, summary, fullRawText string, secrets *SecretStore, masterToken string) (string, bool) {
	if fullRawText != "" {
		if label, leaked := detectOutboundSecretLeak(fullRawText, secrets, masterToken); leaked {
			logOutboundDLPBlocked(channel, label, ref)
			return outboundDLPRedactedSummary, true
		}
	}
	if summary != "" {
		if label, leaked := detectOutboundSecretLeak(summary, secrets, masterToken); leaked {
			logOutboundDLPBlocked(channel, label, ref)
			return outboundDLPRedactedSummary, true
		}
	}
	return summary, false
}

// outboundDLPLogFn is a test seam for verifying audit logs without plaintext leakage.
var outboundDLPLogFn = log.Printf

func logOutboundDLPBlocked(channel, kindLabel, ref string) {
	ch := strings.TrimSpace(channel)
	if ch == "" {
		ch = "unknown"
	}
	lbl := strings.TrimSpace(kindLabel)
	if lbl == "" {
		lbl = "敏感凭据"
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = "-"
	}
	// Never log payload text or matched credentials—metadata only.
	outboundDLPLogFn("outbound-dlp: blocked channel=%s kind=%s ref=%s", ch, lbl, ref)
}

func entryOutboundText(e *Entry) string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	write := func(s string) {
		if strings.TrimSpace(s) == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(s)
	}
	write(e.Topic)
	write(e.Text)
	if e.Re != nil {
		write(e.Re.Text)
	}
	for _, opt := range e.Options {
		write(opt)
	}
	return b.String()
}

func noticeOutboundText(n notice) string {
	var b strings.Builder
	write := func(s string) {
		if strings.TrimSpace(s) == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(s)
	}
	write(n.topic)
	write(n.text)
	if n.re != nil {
		write(n.re.Text)
	}
	for _, opt := range n.options {
		write(opt)
	}
	return b.String()
}

func checkOutboundEntryLeak(channel string, e *Entry, secrets *SecretStore, masterToken string) (string, bool) {
	if e == nil {
		return "", false
	}
	label, leaked := detectOutboundSecretLeak(entryOutboundText(e), secrets, masterToken)
	if !leaked {
		return "", false
	}
	logOutboundDLPBlocked(channel, label, e.ID)
	return label, true
}

func filterSafeOutboundNotices(channel string, ns []notice, secrets *SecretStore, masterToken string) (safe []notice, blocked int, lastLabel string) {
	if len(ns) == 0 {
		return nil, 0, ""
	}
	safe = make([]notice, 0, len(ns))
	for _, n := range ns {
		if label, leaked := detectOutboundSecretLeak(noticeOutboundText(n), secrets, masterToken); leaked {
			blocked++
			lastLabel = label
			logOutboundDLPBlocked(channel, label, n.entryID)
			continue
		}
		safe = append(safe, n)
	}
	return safe, blocked, lastLabel
}

func (sp *Super) masterToken() string {
	if sp == nil || sp.s == nil {
		return ""
	}
	if tok := strings.TrimSpace(sp.s.token); tok != "" {
		return tok
	}
	if sp.s.auths != nil {
		return strings.TrimSpace(sp.s.auths.master)
	}
	return ""
}

func (m *IntegrationManager) masterToken() string {
	if m == nil || m.sp == nil {
		return ""
	}
	return m.sp.masterToken()
}

func (f *FeishuAdapter) secretStore() *SecretStore {
	if f == nil {
		return nil
	}
	if f.mgr != nil && f.mgr.secrets != nil {
		return f.mgr.secrets
	}
	if f.sp != nil {
		return f.sp.secrets
	}
	return nil
}

func (f *FeishuAdapter) masterToken() string {
	if f == nil {
		return ""
	}
	if f.mgr != nil {
		if tok := f.mgr.masterToken(); tok != "" {
			return tok
		}
	}
	if f.sp != nil {
		return f.sp.masterToken()
	}
	return ""
}
