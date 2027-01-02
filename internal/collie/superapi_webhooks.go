package collie

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// Incoming webhook ingestion (`POST /hooks/{source}`) and payload normalizers.

// webhook ingests external events (GitHub, Feishu/Lark, anything that can
// POST JSON). It acknowledges immediately; filtering and routing happen in
// the inbox, never in the request path.
func (s *Server) webhook(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("key")
	want := s.hookKey()
	if subtle.ConstantTimeCompare([]byte(key), []byte(want)) != 1 && !s.isOwnerInteraction(r) {
		writeJSON(w, 401, map[string]any{"error": "bad hook key"})
		return
	}
	if s.isDraining() {
		s.writeDraining(w)
		return
	}
	src := strings.ToLower(r.PathValue("source"))
	if !nameRe.MatchString(src) {
		writeJSON(w, 400, map[string]any{"error": "bad source name"})
		return
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	var payload map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	_ = dec.Decode(&payload)

	if s.sup != nil && s.sup.integrations != nil {
		policyKind := resolveWebhookPolicyKind(src, r, payload)
		if err := s.sup.integrations.DisabledError(policyKind); err != nil {
			writeIntegrationPolicyError(w, err)
			return
		}
		if policyKind == feishuKind {
			if err := s.sup.integrations.DisabledError("lark"); err != nil {
				writeIntegrationPolicyError(w, err)
				return
			}
		}
	}

	// Feishu/Lark URL verification handshake.
	if payload["type"] == "url_verification" {
		writeJSON(w, 200, map[string]any{"challenge": payload["challenge"]})
		return
	}

	thread, from, text, idem := genericEvent(src, payload, raw, r)
	switch {
	case r.Header.Get("X-GitHub-Event") != "":
		ghEvent := r.Header.Get("X-GitHub-Event")
		if isGitHubSelfCommentWebhook(s.sup, ghEvent, payload) {
			writeJSON(w, 202, map[string]any{"ok": true, "ignored": "self_comment_echo"})
			return
		}
		thread, from, text = githubEvent(ghEvent, payload)
		idem = r.Header.Get("X-GitHub-Delivery")
	case payload["header"] != nil && payload["event"] != nil:
		thread, from, text, idem = feishuEvent(payload)
	}
	if text == "" {
		writeJSON(w, 202, map[string]any{"ok": true, "ignored": "empty event"})
		return
	}
	t := s.sup.Ingest("webhook:"+src, thread, from, text, idem, "", "")
	res := map[string]any{"ok": true}
	if t != nil {
		res["trigger"], res["action"] = t.ID, t.Action
	} else {
		res["duplicate"] = true
	}
	writeJSON(w, 202, res)
}

func resolveWebhookPolicyKind(src string, r *http.Request, payload map[string]any) string {
	s := strings.ToLower(strings.TrimSpace(src))
	switch {
	case s == feishuKind || s == "lark":
		return feishuKind
	case payload["type"] == "url_verification" || (payload["header"] != nil && payload["event"] != nil):
		return feishuKind
	case s == githubKind || (r != nil && r.Header.Get("X-GitHub-Event") != ""):
		return githubKind
	default:
		return s
	}
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return fmt.Sprintf("%.0f", x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	}
	return ""
}

func isGitHubSelfCommentWebhook(sp *Super, ghEvent string, p map[string]any) bool {
	if sp == nil || sp.integrations == nil {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(ghEvent), "issue_comment") {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(str(p["action"])), "created") {
		return false
	}
	repo := normalizeForgeRepo(str(dig(p, "repository", "full_name")))
	num, err := strconv.Atoi(strings.TrimSpace(str(dig(p, "issue", "number"))))
	if repo == "" || err != nil || num <= 0 {
		return false
	}
	commentID := strings.TrimSpace(str(dig(p, "comment", "id")))
	if commentID == "" {
		commentID = extractGitHubIssueCommentID(str(dig(p, "comment", "html_url")))
	}
	if commentID == "" {
		return false
	}
	if sp.integrations.isSelfForgeCommentDirect(githubKind, repo, num, commentID) {
		log.Printf("webhook github: absorbed self-comment echo repo=%s #%d comment_id=%s", repo, num, commentID)
		return true
	}
	return false
}

func dig(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func genericEvent(src string, p map[string]any, raw []byte, r *http.Request) (thread, from, text, idem string) {
	thread = r.Header.Get("X-Collie-Thread")
	if thread == "" {
		thread = str(p["thread"])
	}
	if thread == "" {
		thread = src
	}
	if !strings.Contains(thread, ":") {
		thread = src + ":" + thread
	}
	from = str(p["from"])
	text = str(p["text"])
	if text == "" {
		text = clip(string(raw), 4000)
	}
	idem = r.Header.Get("X-Idempotency-Key")
	if idem == "" {
		idem = str(p["id"])
	}
	return
}

func githubEvent(kind string, p map[string]any) (thread, from, text string) {
	repo := str(dig(p, "repository", "full_name"))
	num := str(dig(p, "issue", "number"))
	if num == "" {
		num = str(dig(p, "pull_request", "number"))
	}
	if num == "" {
		num = str(p["number"])
	}
	thread = "github:" + repo
	if num != "" {
		thread += "#" + num
	}
	from = str(dig(p, "sender", "login"))
	title := str(dig(p, "issue", "title"))
	if title == "" {
		title = str(dig(p, "pull_request", "title"))
	}
	body := str(dig(p, "comment", "body"))
	if body == "" {
		body = str(dig(p, "review", "body"))
	}
	if body == "" {
		body = str(dig(p, "issue", "body"))
	}
	if body == "" {
		body = str(dig(p, "pull_request", "body"))
	}
	url := str(dig(p, "comment", "html_url"))
	if url == "" {
		url = str(dig(p, "issue", "html_url"))
	}
	if url == "" {
		url = str(dig(p, "pull_request", "html_url"))
	}
	if kind == "check_run" || kind == "workflow_run" || kind == "check_suite" {
		name := str(dig(p, kind, "name"))
		concl := str(dig(p, kind, "conclusion"))
		branch := str(dig(p, kind, "head_branch"))
		url = str(dig(p, kind, "html_url"))
		if concl == "" {
			return thread, from, ""
		}
		return thread, from, fmt.Sprintf("GitHub %s %q on %s: %s\n%s", kind, name, branch, concl, url)
	}
	text = fmt.Sprintf("GitHub %s/%s on %s: %s\n%s\n%s", kind, str(p["action"]), thread, title, clip(body, 2500), url)
	return thread, from, strings.TrimSpace(text)
}

func feishuEvent(p map[string]any) (thread, from, text, idem string) {
	idem = str(dig(p, "header", "event_id"))
	msg, _ := dig(p, "event", "message").(map[string]any)
	if msg == nil {
		return "feishu:events", "", clip(fmt.Sprint(p["event"]), 2000), idem
	}
	chat := str(msg["chat_id"])
	root := str(msg["root_id"])
	if root == "" {
		root = str(msg["message_id"])
	}
	thread = "feishu:" + chat + ":" + root
	from = str(dig(p, "event", "sender", "sender_id", "open_id"))
	var content struct {
		Text string `json:"text"`
	}
	json.Unmarshal([]byte(str(msg["content"])), &content)
	text = content.Text
	if text == "" {
		text = "[" + str(msg["message_type"]) + " message]"
	}
	return thread, from, "Feishu message in " + chat + ":\n" + text, idem
}
