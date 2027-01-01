package collie

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
)

func parseFeishuReply(args []string, in io.Reader, tty bool) (map[string]any, error) {
	return parseFeishuReplyWithOutput(args, in, tty, nil)
}

func parseFeishuReplyWithOutput(args []string, in io.Reader, tty bool, helpOut io.Writer) (map[string]any, error) {
	return parseFeishuReplyWithOutputs(args, in, tty, helpOut, helpOut)
}

func parseFeishuReplyWithOutputs(args []string, in io.Reader, tty bool, helpOut, errOut io.Writer) (map[string]any, error) {
	fs := newCLIFlagSet("feishu reply", helpOut, errOut, "")
	chatID := fs.String("chat", "", "target Feishu feedback group chat_id (must be in feedback_chat_ids)")
	replyTo := fs.String("reply-to", "", "original Feishu message_id to quote-reply")
	var confirm confirmFlag
	fs.Var(&confirm, "confirm", "explicitly confirm human approved sending this group reply (pass --confirm=<approval_token> or --approval-token <token>)")
	approvalToken := fs.String("approval-token", "", "hub-activated approval token from the human's --opt pick trigger")
	noMention := fs.Bool("no-mention", false, "skip auto-prefixing @mention of the original sender")
	reordered := reorderKnownFlagsFirst(args,
		map[string]bool{"chat": true, "reply-to": true, "approval-token": true},
		map[string]bool{"confirm": true, "no-mention": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return nil, err
	}
	tok := strings.TrimSpace(*approvalToken)
	if tok == "" {
		tok = strings.TrimSpace(confirm.token)
	}
	if !confirm.confirmed && tok == "" {
		return nil, fmt.Errorf("refusing to send Feishu group reply without --confirm=<approval_token> (or --approval-token <token>; obtain explicit human confirmation first)")
	}
	if strings.TrimSpace(*chatID) == "" {
		return nil, fmt.Errorf("--chat <chat_id> is required")
	}
	if strings.TrimSpace(*replyTo) == "" {
		return nil, fmt.Errorf("--reply-to <message_id> is required")
	}
	text, err := readTextFromArgs(fs, in, tty)
	if err != nil {
		return nil, err
	}
	body := map[string]any{
		"chat_id":             strings.TrimSpace(*chatID),
		"reply_to_message_id": strings.TrimSpace(*replyTo),
		"text":                text,
		"confirm":             true,
	}
	if tok != "" {
		body["approval_token"] = tok
	}
	if *noMention {
		body["no_mention"] = true
	}
	return body, nil
}

const feishuUsageText = `usage: collie feishu <command> [args]

Commands:
  reply --chat <chat_id> --reply-to <message_id> --confirm=<approval_token> [--no-mention] - <<'EOF'
                                               post a human-confirmed quote-reply to a feedback group
`

func runFeishuCLI(args []string, in io.Reader, tty bool, call cliAPICaller, out, errOut io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	if len(args) == 0 {
		return fmt.Errorf("usage: collie feishu reply --chat <chat_id> --reply-to <message_id> --confirm=<approval_token> [--no-mention] <text>")
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(out, feishuUsageText)
		return nil
	case "reply":
		body, err := parseFeishuReplyWithOutputs(args[1:], in, tty, out, errOut)
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		if err != nil {
			return err
		}
		b, err := call("POST", "/api/super/integrations/feishu/reply", body)
		if err == nil {
			writeResult(out, errOut, b)
		}
		return err
	default:
		return fmt.Errorf("unknown feishu command %q (supported: reply)", args[0])
	}
}

func cliFeishu(args []string) error {
	return runFeishuCLI(args, os.Stdin, isTerminal(os.Stdin), cliCall, os.Stdout, os.Stderr)
}

func parseForgeComment(args []string, in io.Reader, tty bool) (provider string, body map[string]any, err error) {
	return parseForgeCommentWithOutput(args, in, tty, nil)
}

func parseForgeCommentWithOutput(args []string, in io.Reader, tty bool, helpOut io.Writer) (provider string, body map[string]any, err error) {
	return parseForgeCommentWithOutputs(args, in, tty, helpOut, helpOut)
}

func parseForgeCommentWithOutputs(args []string, in io.Reader, tty bool, helpOut, errOut io.Writer) (provider string, body map[string]any, err error) {
	fs := newCLIFlagSet("forge comment", helpOut, errOut, "")
	thread := fs.String("thread", "", "tracked code-hosting thread (<provider>:<owner>/<repo>#<number>)")
	prov := fs.String("provider", "", "integration kind (e.g. github or local CLI provider kind)")
	repo := fs.String("repo", "", "repository path (<owner>/<repo>)")
	number := fs.Int("number", 0, "PR/MR or Issue number")
	kind := fs.String("kind", "", "optional target kind (pr | mr | issue)")
	var confirm confirmFlag
	fs.Var(&confirm, "confirm", "explicitly confirm human approved posting this comment (pass --confirm=<approval_token> or --approval-token <token>)")
	approvalToken := fs.String("approval-token", "", "hub-activated approval token from the human's --opt pick trigger")
	reordered := reorderKnownFlagsFirst(args,
		map[string]bool{"thread": true, "provider": true, "repo": true, "number": true, "kind": true, "approval-token": true},
		map[string]bool{"confirm": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return "", nil, err
	}
	tok := strings.TrimSpace(*approvalToken)
	if tok == "" {
		tok = strings.TrimSpace(confirm.token)
	}
	if !confirm.confirmed && tok == "" {
		return "", nil, fmt.Errorf("refusing to post remote comment without --confirm=<approval_token> (or --approval-token <token>; obtain explicit human confirmation first)")
	}
	p := strings.ToLower(strings.TrimSpace(*prov))
	r := strings.TrimSpace(*repo)
	n := *number
	th := strings.TrimSpace(*thread)
	if th != "" {
		tp, tr, tn, ok := parseForgeThread(th)
		if !ok {
			return "", nil, fmt.Errorf("invalid --thread %q (expected <provider>:<owner>/<repo>#<number>)", th)
		}
		if p != "" && p != tp {
			return "", nil, fmt.Errorf("--provider %q conflicts with --thread provider %q", p, tp)
		}
		p = tp
		if r == "" {
			r = tr
		}
		if n == 0 {
			n = tn
		}
	}
	if p == "" {
		return "", nil, fmt.Errorf("--thread or --provider is required")
	}
	if r == "" || n <= 0 {
		return "", nil, fmt.Errorf("--thread or both --repo and --number (>0) are required")
	}
	text, err := readTextFromArgs(fs, in, tty)
	if err != nil {
		return "", nil, err
	}
	payload := map[string]any{
		"repo":    r,
		"number":  n,
		"body":    text,
		"confirm": true,
	}
	if tok != "" {
		payload["approval_token"] = tok
	}
	if th != "" {
		payload["thread"] = th
	}
	if strings.TrimSpace(*kind) != "" {
		payload["kind"] = strings.ToLower(strings.TrimSpace(*kind))
	}
	return p, payload, nil
}

const forgeUsageText = `usage: collie forge <command> [args]

Commands:
  comment --thread <provider>:<owner>/<repo>#<num> --confirm=<approval_token> - <<'EOF'
                                               post a human-confirmed PR/MR/Issue comment
`

func runForgeCLI(args []string, in io.Reader, tty bool, call cliAPICaller, out, errOut io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	if len(args) == 0 {
		return fmt.Errorf("usage: collie forge comment --thread <provider>:<owner>/<repo>#<num> --confirm=<approval_token> <text>")
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(out, forgeUsageText)
		return nil
	case "comment":
		provider, body, err := parseForgeCommentWithOutputs(args[1:], in, tty, out, errOut)
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		if err != nil {
			return err
		}
		b, err := call("POST", "/api/super/integrations/"+url.PathEscape(provider)+"/comment", body)
		if err == nil {
			writeResult(out, errOut, b)
		}
		return err
	default:
		return fmt.Errorf("unknown forge command %q (supported: comment)", args[0])
	}
}

func cliForge(args []string) error {
	return runForgeCLI(args, os.Stdin, isTerminal(os.Stdin), cliCall, os.Stdout, os.Stderr)
}

const approvalUsageText = `usage: collie approval <command> [args]

Commands:
  consume --token <token> --action <action> [--target <target>] [--payload-sha256 <64-hex>]
                                               verify and atomically consume a human-approved token once
`

const approvalConsumeUsageLine = "usage: collie approval consume --token <token> --action <action> [--target <target>] [--payload-sha256 <64-hex>]"

func parseApprovalConsume(args []string, helpOut io.Writer) (approvalConsumeRequest, error) {
	const header = approvalConsumeUsageLine + "\n\nVerify and atomically consume a single-use human approval token via the Hub API\n(POST /api/super/approvals/consume). External plugins and scripts can call this\ncommand right before executing an approved action.\n\n"
	errOut := helpOut
	if helpOut == nil {
		helpOut, errOut = os.Stdout, os.Stderr
	}
	fs := newCLIFlagSet("approval consume", helpOut, errOut, header)
	token := fs.String("token", "", "required approval token (apv_...) to verify and consume")
	action := fs.String("action", "", "required approval action scope (e.g. feishu_reply, forge_comment, peer_send, plugin:<id>:<verb>)")
	target := fs.String("target", "", "optional target bound to the approval token")
	payloadSHA256 := fs.String("payload-sha256", "", "optional 64-char lowercase hex SHA-256 digest of the approved payload")
	sessionID := fs.String("session", "", "optional session_id bound to the approval token")
	paneID := fs.String("pane", "", "optional pane_id bound to the approval token")
	thread := fs.String("thread", "", "optional thread bound to the approval token")
	reordered := reorderKnownFlagsFirst(args,
		map[string]bool{"token": true, "action": true, "target": true, "payload-sha256": true, "session": true, "pane": true, "thread": true},
		map[string]bool{"h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return approvalConsumeRequest{}, err
	}
	if fs.NArg() > 0 {
		return approvalConsumeRequest{}, fmt.Errorf("unexpected arguments: %s\n%s", strings.Join(fs.Args(), " "), approvalConsumeUsageLine)
	}
	tok := strings.TrimSpace(*token)
	if tok == "" {
		return approvalConsumeRequest{}, fmt.Errorf("--token is required\n%s", approvalConsumeUsageLine)
	}
	act := strings.TrimSpace(*action)
	if act == "" {
		return approvalConsumeRequest{}, fmt.Errorf("--action is required\n%s", approvalConsumeUsageLine)
	}
	psha, ok := normalizeApprovalPayloadSHA256(*payloadSHA256)
	if !ok {
		return approvalConsumeRequest{}, errors.New("invalid --payload-sha256: must be 64 lowercase hex characters")
	}
	return approvalConsumeRequest{
		Token:         tok,
		Action:        act,
		Target:        strings.TrimSpace(*target),
		PayloadSHA256: psha,
		SessionID:     strings.TrimSpace(*sessionID),
		PaneID:        strings.TrimSpace(*paneID),
		Thread:        strings.TrimSpace(*thread),
	}, nil
}

func runApprovalCLI(args []string, call func(method, path string, body any) ([]byte, error), out io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if len(args) == 0 {
		return fmt.Errorf("%s", approvalConsumeUsageLine)
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(out, approvalUsageText)
		return nil
	case "consume":
		body, err := parseApprovalConsume(args[1:], out)
		if err == flag.ErrHelp {
			return nil
		}
		if err != nil {
			return err
		}
		b, err := call("POST", "/api/super/approvals/consume", body)
		if err != nil {
			return err
		}
		var receipt struct {
			OK bool `json:"ok"`
			approvalConsumeRequest
		}
		if err := json.Unmarshal(b, &receipt); err != nil {
			return approvalConsumeResponseError(b, "invalid JSON approval consume receipt")
		}
		if !receipt.OK {
			return approvalConsumeResponseError(b, "approval consume receipt did not confirm success")
		}
		if receipt.Token != body.Token || receipt.Action != body.Action ||
			(body.Target != "" && receipt.Target != body.Target) ||
			(body.PayloadSHA256 != "" && receipt.PayloadSHA256 != body.PayloadSHA256) {
			return approvalConsumeResponseError(b, "approval consume receipt does not match the request")
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, b); err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, compact.String())
		return err
	default:
		return fmt.Errorf("unknown approval command %q (supported: consume)", args[0])
	}
}

func cliApproval(args []string) error {
	return runApprovalCLI(args, cliCallWithErrorCode, os.Stdout)
}
