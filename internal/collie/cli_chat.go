package collie

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
)

const replyUsageText = `usage: collie reply [flags] - <<'EOF'
<reply body>
EOF
       collie reply [flags] "short plain text"

Default to single-quoted heredoc stdin (- <<'EOF') so bash preserves the body verbatim.
Never pass double-quoted positional text when the body contains backticks (` + "`" + `), $, or multiple lines (bash expands backticks and $ inside "...").
Wrap flag values containing spaces in quotes (e.g. --opt "A B" --topic "My topic").

Example:
collie reply --re t123 --topic "Bug fix" --opt "Ship it" --opt "Hold" - <<'EOF'
Fixed ` + "`parseReply`" + ` and verified ` + "`go test ./...`" + ` ($HOME untouched).
EOF

Rich syntax: metrics (Label|Val[|Sub[|ok|warn|danger]]), steps ([x]/[~]/[!]/[ ] Title|Note), compare (Dim|Plan1*[::Sub]|Plan2[|Plan3] + Dim|Val[::Note], 2-3 cols, links 1-3 --opt), alerts (> [!NOTE|WARNING|...]), tables, <details>, script-free svg (viewBox, --collie-*) / html-card, [!ok|warn|danger|info:label], ==highlight== (<=2/msg).
Outbound approvals: pair --opt with --approval-action (feishu_reply|forge_comment|peer_send|peer_broadcast|plugin:<id>:<verb>) and --approval-target <id> (repeatable or ;-separated explicit threads for forge_comment, zero wildcards; required --approval-payload-sha256 for peer_broadcast, optional for others); on mixed cards add --approve-opt <label|1-based-index> to bind which option(s) arm --confirm=TOKEN.
Follow-up prediction: --suggest "short human reply" shows one optional inline suggestion below an unreplied message (one decided ask written in the human's voice to Tab+Enter verbatim, not an assistant offer or A-or-B fork — use --opt for choices; click or press Tab to fill the composer; plain replies only, ignored with --opt or --check).

Flags:
`

func parseReply(args []string, in io.Reader, tty bool) (map[string]any, error) {
	body, _, err := parseReplyWithWarn(args, in, tty)
	return body, err
}

func parseReplyWithWarn(args []string, in io.Reader, tty bool) (map[string]any, string, error) {
	return parseReplyWithWarnAndOutput(args, in, tty, nil)
}

func parseReplyWithWarnAndOutput(args []string, in io.Reader, tty bool, out io.Writer) (map[string]any, string, error) {
	helpOut, errOut := out, out
	if out == nil {
		helpOut, errOut = os.Stdout, os.Stderr
	}
	fs := newCLIFlagSet("reply", helpOut, errOut, replyUsageText)
	thread := fs.String("thread", mainThread, "thread to reply in")
	re := fs.String("re", "", "the event (t123) this answers, shown to the human as a quote")
	var workers flagList
	fs.Var(&workers, "worker", "source worker name(s) this reply reports on (repeatable; auto-filled when --re points to a worker trigger)")
	topic := fs.String("topic", "", "optional short topic title (4–12 chars) to name or group this thread")
	summary := fs.String("summary", "", "optional 1-line progress summary recorded on topic metadata for Today view")
	var opts flagList
	fs.Var(&opts, "opt", "quick-reply choice button for the human (repeatable; put the option you would genuinely execute if delegated first)")
	var files flagList
	fs.Var(&files, "file", "deliverable file path to attach as a preview chip (repeatable)")
	var supersedes flagList
	fs.Var(&supersedes, "supersedes", "old pending entry ID(s) superseded by this reply (comma-separated or repeatable, e.g. e123,e456)")
	check := fs.Bool("check", false, "mark as an external human todo (no --opt; silently checkable)")
	suggest := fs.String("suggest", "", "optional single decided Tab+Enter-ready reply written in the human's voice to you (not an assistant offer or A-or-B fork; plain replies only, ignored with --opt/--check)")
	remind := fs.String("remind", "", "follow-up for a --check/--opt card (in 2h | at YYYY-MM-DD HH:MM | daily 09:00 …); auto-voids once the card closes")
	sourceLabel := fs.String("source-label", "", "optional external origin badge label (e.g. \"Bridge · #ops\")")
	sourceURL := fs.String("source-url", "", "optional http(s):// or native app scheme:// link to the original external message")
	sourceHandoff := fs.Bool("source-handoff", false, "hint that --source-url hands off to an external app so temporary browser stub tabs auto-close")
	copyOpen := fs.Bool("copy-open", false, "show the Copy & open button on this reply (explicit draft mode for external chats)")
	noCopyOpen := fs.Bool("no-copy-open", false, "legacy compatibility flag; force-hide the Copy & open button (overrides --copy-open)")
	approvalAction := fs.String("approval-action", "", "optional external write scope bound to this --opt card (feishu_reply | forge_comment | peer_send | peer_broadcast | plugin:<id>:<verb>)")
	var approvalTargets flagList
	fs.Var(&approvalTargets, "approval-target", "optional target bound to this --opt card approval token (repeatable or ;-separated explicit threads for forge_comment)")
	approvalPayloadSHA256 := fs.String("approval-payload-sha256", "", "optional 64-char lowercase hex SHA-256 digest of the approved payload")
	approvalSession := fs.String("approval-session", "", "optional session_id strictly bound to this --opt card approval token")
	var approveOpts flagList
	fs.Var(&approveOpts, "approve-opt", "optional subset of --opt labels (or 1-based indices) that activate the approval token (repeatable)")
	reordered, reorderMeta := reorderKnownFlagsFirstDetailed(args,
		map[string]bool{
			"thread": true, "re": true, "worker": true, "topic": true, "summary": true, "opt": true, "file": true, "supersedes": true, "suggest": true, "remind": true,
			"source-label": true, "source-url": true,
			"approval-action": true, "approval-target": true, "approval-payload-sha256": true, "approval-session": true, "approve-opt": true,
		},
		map[string]bool{"check": true, "source-handoff": true, "copy-open": true, "no-copy-open": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return nil, "", err
	}
	if err := validateReplyCheckOptExclusion(*check, opts); err != nil {
		return nil, "", err
	}
	remindSpec := strings.TrimSpace(*remind)
	if remindSpec != "" && !*check && len(opts) == 0 {
		return nil, "", fmt.Errorf("--remind requires --check or --opt")
	}
	if err := validateReplyPositionalGuard(fs.Args(), reorderMeta, in, tty); err != nil {
		return nil, "", err
	}
	tp, err := normalizeTopicInput(*topic)
	if err != nil {
		return nil, "", err
	}
	t := strings.Join(fs.Args(), " ")
	if t == "-" || (t == "" && !tty && in != nil) {
		b, err := io.ReadAll(in)
		if err != nil {
			return nil, "", err
		}
		t = string(b)
	}
	if strings.TrimSpace(t) == "" {
		return nil, "", fmt.Errorf("text is required")
	}
	body := map[string]any{"text": t, "thread": *thread, "re": *re}
	if wList := cleanWorkerNameList(workers); len(wList) > 0 {
		if len(wList) == 1 {
			body["worker"] = wList[0]
		} else {
			body["workers"] = wList
		}
	}
	if tp != "" {
		body["topic"] = tp
	}
	if sum := cleanTopicSummary(*summary); sum != "" {
		body["summary"] = sum
	}
	if len(opts) > 0 {
		body["options"] = []string(opts)
	}
	if len(files) > 0 {
		body["files"] = []string(files)
	}
	if supIDs := cleanEntryIDList(supersedes); len(supIDs) > 0 {
		body["supersedes"] = supIDs
	}
	if *check {
		body["check"] = true
	}
	if remindSpec != "" {
		body["remind"] = remindSpec
	}
	if sl := cleanSourceLabel(*sourceLabel); sl != "" {
		body["source_label"] = sl
	}
	if su := strings.TrimSpace(*sourceURL); su != "" {
		body["source_url"] = su
	}
	if *sourceHandoff {
		body["source_handoff"] = true
	}
	if *noCopyOpen {
		body["no_copy_open"] = true
	} else if *copyOpen {
		body["copy_open"] = true
	}
	aa := strings.TrimSpace(*approvalAction)
	normAA := ""
	if aa != "" {
		var ok bool
		normAA, ok = normalizeApprovalAction(aa)
		if !ok {
			return nil, "", fmt.Errorf("invalid --approval-action %q (supported: %s)", aa, supportedApprovalActionsDesc)
		}
		body["approval_action"] = aa
	}
	at := ""
	if len(approvalTargets) > 0 {
		if aa == "" {
			return nil, "", fmt.Errorf("--approval-target / --approval-payload-sha256 / --approval-session / --approve-opt require an explicit --approval-action (supported: %s)", supportedApprovalActionsDesc)
		}
		for _, raw := range approvalTargets {
			if strings.TrimSpace(raw) == "" {
				return nil, "", errors.New("--approval-target cannot be empty")
			}
		}
		if normAA == approvalActionForgeComment {
			normTarget, _, err := normalizeForgeCommentApprovalTargets("", []string(approvalTargets))
			if err != nil {
				return nil, "", err
			}
			at = normTarget
		} else {
			if len(approvalTargets) > 1 {
				return nil, "", fmt.Errorf("multiple --approval-target values are only supported for --approval-action %s", approvalActionForgeComment)
			}
			at = strings.TrimSpace(approvalTargets[0])
		}
		body["approval_target"] = at
	}
	apSHA, ok := normalizeApprovalPayloadSHA256(*approvalPayloadSHA256)
	if !ok {
		return nil, "", fmt.Errorf("invalid --approval-payload-sha256: must be 64 lowercase hex characters")
	}
	if apSHA != "" {
		body["approval_payload_sha256"] = apSHA
	}
	as := strings.TrimSpace(*approvalSession)
	if as != "" {
		body["approval_session"] = as
	}
	if aa == "" && (at != "" || apSHA != "" || as != "" || len(approveOpts) > 0) {
		return nil, "", fmt.Errorf("--approval-target / --approval-payload-sha256 / --approval-session / --approve-opt require an explicit --approval-action (supported: %s)", supportedApprovalActionsDesc)
	}
	var warn string
	if sg := cleanSuggest(*suggest); sg != "" {
		if len(opts) > 0 || *check {
			warn = "--suggest ignored when --opt or --check is set"
		} else {
			body["suggest"] = sg
		}
	}
	if len(approveOpts) > 0 {
		body["approval_options"] = []string(approveOpts)
	}
	return body, warn, nil
}

func cliReply(args []string) error {
	body, warn, err := parseReplyWithWarn(args, os.Stdin, isTerminal(os.Stdin))
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	if pane := strings.TrimSpace(os.Getenv("HERDR_PANE_ID")); pane != "" {
		body["pane"] = pane
	}
	if warn != "" {
		fmt.Println("warning:", warn)
	}
	b, err := cliCall("POST", "/api/super/reply", body)
	if err == nil {
		printResult(b)
	}
	return err
}

const reactUsageLine = "usage: collie react [--re ID] <ack|watching|approved> [note] [--note \"...\"] [--by collie|you] [--toggle] [--off]"

func parseReact(args []string) (map[string]any, error) {
	fs := newCLIFlagSet("react", os.Stdout, os.Stderr, reactUsageLine)
	re := fs.String("re", "", "target message or trigger ID (e.g. t123 or e45)")
	note := fs.String("note", "", "optional short hover note (<= 80 chars)")
	by := fs.String("by", "", "reaction actor: collie (default) | you")
	toggle := fs.Bool("toggle", false, "toggle reaction on/off (or switch to a new kind)")
	off := fs.Bool("off", false, "remove the reaction")
	reordered := reorderKnownFlagsFirst(args,
		map[string]bool{"re": true, "note": true, "by": true},
		map[string]bool{"toggle": true, "off": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return nil, err
	}
	pos := fs.Args()
	target := strings.TrimSpace(*re)
	kind := ""
	noteVal := strings.TrimSpace(*note)

	if target == "" && len(pos) > 0 {
		cand := strings.TrimPrefix(strings.TrimSpace(pos[0]), "#")
		if isValidEntryID(cand) || (strings.HasPrefix(cand, "t") && idNum(cand) > 0) {
			target = pos[0]
			pos = pos[1:]
		}
	}
	if target == "" {
		return nil, fmt.Errorf("target entry or trigger ID is required (pass --re ID or positional ID)")
	}
	if len(pos) > 0 {
		kind = strings.TrimSpace(pos[0])
		pos = pos[1:]
	}
	if noteVal == "" && len(pos) > 0 {
		noteVal = strings.TrimSpace(strings.Join(pos, " "))
	}
	if !*off {
		canon, ok := normalizeStampReactionKind(kind)
		if !ok {
			return nil, errInvalidReactionKind
		}
		kind = canon
	} else if kind != "" {
		canon, ok := normalizeStampReactionKind(kind)
		if !ok {
			return nil, errInvalidReactionKind
		}
		kind = canon
	}
	actor, okBy := normalizeReactionBy(*by)
	if !okBy {
		return nil, errInvalidReactionBy
	}
	body := map[string]any{
		"re": target,
		"by": actor,
	}
	if kind != "" {
		body["kind"] = kind
	}
	if noteVal != "" {
		body["note"] = cleanReactionNote(noteVal)
	}
	if *toggle {
		body["toggle"] = true
	}
	if *off {
		body["off"] = true
	}
	return body, nil
}

func cliReact(args []string) error {
	body, err := parseReact(args)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := cliCall("POST", "/api/super/react", body)
	if err == nil {
		printResult(b)
	}
	return err
}

func parseSay(args []string, in io.Reader, tty bool) (map[string]any, error) {
	fs := newCLIFlagSet("say", os.Stdout, os.Stderr, "")
	sourceLabel := fs.String("source-label", "", "optional external origin badge label (e.g. \"Bridge · #ops\")")
	sourceURL := fs.String("source-url", "", "optional http(s):// or native app scheme:// link to the original external message")
	sourceHandoff := fs.Bool("source-handoff", false, "hint that --source-url hands off to an external app so temporary browser stub tabs auto-close")
	sourceContext := fs.String("source-context", "", "optional hidden external context prepended for the router without cluttering the chat bubble")
	sourceChannel := fs.String("source-channel", "", "optional external channel identifier (e.g. \"feishu\")")
	sourceChatID := fs.String("source-chat-id", "", "optional external chat/group ID for outbound topic anchoring")
	sourceChatType := fs.String("source-chat-type", "", "optional external chat type (\"p2p\" | \"group\")")
	sourceMessageID := fs.String("source-message-id", "", "optional external message ID to anchor replies to")
	sourceRootID := fs.String("source-root-id", "", "optional external thread root message ID")
	sourceThreadID := fs.String("source-thread-id", "", "optional external thread/topic ID")
	sourceOpenID := fs.String("source-open-id", "", "optional sender open_id for outbound mention targeting")
	quoteWho := fs.String("quote-who", "", "optional author label of a structured external quoted message")
	quoteText := fs.String("quote-text", "", "optional text of a structured external quoted message")
	reordered := reorderKnownFlagsFirst(args,
		map[string]bool{
			"source-label": true, "source-url": true, "source-context": true,
			"source-channel": true, "source-chat-id": true, "source-chat-type": true,
			"source-message-id": true, "source-root-id": true, "source-thread-id": true,
			"source-open-id": true, "quote-who": true, "quote-text": true,
		},
		map[string]bool{"source-handoff": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return nil, err
	}
	t := strings.Join(fs.Args(), " ")
	if t == "-" || (t == "" && !tty && in != nil) {
		b, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		t = string(b)
	}
	extQ := cleanExternalQuote(&ExternalQuoteInput{Who: *quoteWho, Text: *quoteText})
	if strings.TrimSpace(t) == "" && extQ == nil {
		return nil, fmt.Errorf("text is required")
	}
	body := map[string]any{"text": t}
	if extQ != nil {
		qObj := map[string]any{"text": extQ.Text}
		if extQ.Who != "" {
			qObj["who"] = extQ.Who
		}
		body["quote"] = qObj
	}
	if sl := cleanSourceLabel(*sourceLabel); sl != "" {
		body["source_label"] = sl
	}
	if su := strings.TrimSpace(*sourceURL); su != "" {
		body["source_url"] = su
	}
	if *sourceHandoff {
		body["source_handoff"] = true
	}
	if sc := cleanSourceContext(*sourceContext); sc != "" {
		body["source_context"] = sc
	}
	if v := strings.TrimSpace(*sourceChannel); v != "" {
		body["source_channel"] = v
	}
	if v := strings.TrimSpace(*sourceChatID); v != "" {
		body["source_chat_id"] = v
	}
	if v := strings.TrimSpace(*sourceChatType); v != "" {
		body["source_chat_type"] = v
	}
	if v := strings.TrimSpace(*sourceMessageID); v != "" {
		body["source_message_id"] = v
	}
	if v := strings.TrimSpace(*sourceRootID); v != "" {
		body["source_root_id"] = v
	}
	if v := strings.TrimSpace(*sourceThreadID); v != "" {
		body["source_thread_id"] = v
	}
	if v := strings.TrimSpace(*sourceOpenID); v != "" {
		body["source_open_id"] = v
	}
	return body, nil
}

func cliSay(args []string) error {
	body, err := parseSay(args, os.Stdin, isTerminal(os.Stdin))
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := cliCall("POST", "/api/super/say", body)
	if err == nil {
		printResult(b)
	}
	return err
}

func runQueueCLI(args []string, call cliAPICaller, out, errOut io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	const usage = "usage: collie queue list|ls [--before <id>] | cancel <id> [id ...]"
	switch {
	case len(args) > 0 && (args[0] == "list" || args[0] == "ls"):
		fs := newCLIFlagSet("queue list", out, errOut, "usage: collie queue list|ls [--before <id>]")
		before := fs.String("before", "", "list before this trigger ID (next_before from the previous page)")
		reordered := reorderKnownFlagsFirst(args[1:], map[string]bool{"before": true}, map[string]bool{"h": true, "help": true})
		if err := fs.Parse(reordered); errors.Is(err, flag.ErrHelp) {
			return nil
		} else if err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return errors.New(usage)
		}
		path := "/api/super/triggers?queued=1"
		if *before != "" {
			path += "&before=" + url.QueryEscape(*before)
		}
		result, err := call("GET", path, nil)
		if err == nil {
			writeResult(out, errOut, result)
		}
		return err
	case len(args) > 0 && args[0] == "cancel":
		const cancelUsage = "usage: collie queue cancel <id> [id ...]"
		fs := newCLIFlagSet("queue cancel", out, errOut, cancelUsage)
		reordered := reorderKnownFlagsFirst(args[1:], nil, map[string]bool{"h": true, "help": true})
		if err := fs.Parse(reordered); errors.Is(err, flag.ErrHelp) {
			return nil
		} else if err != nil {
			return err
		}
		var ids []string
		seen := make(map[string]bool, fs.NArg())
		for _, raw := range fs.Args() {
			id := strings.TrimSpace(raw)
			if id == "" {
				return errors.New(cancelUsage)
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			return errors.New(cancelUsage)
		}
		if len(ids) == 1 {
			result, err := call("POST", "/api/super/queue/cancel", map[string]string{"id": ids[0]})
			if err == nil {
				writeResult(out, errOut, result)
			}
			return err
		}
		type queueCancelBatchItem struct {
			ID     string         `json:"id"`
			OK     bool           `json:"ok"`
			Result map[string]any `json:"result,omitempty"`
			Error  string         `json:"error,omitempty"`
		}
		results := make([]queueCancelBatchItem, len(ids))
		var cancelled, failed, errMsgs []string
		for i, id := range ids {
			b, callErr := call("POST", "/api/super/queue/cancel", map[string]string{"id": id})
			item := queueCancelBatchItem{ID: id}
			if callErr != nil {
				item.Error = callErr.Error()
				failed = append(failed, id)
				errMsgs = append(errMsgs, id+": "+callErr.Error())
			} else {
				item.OK = true
				cancelled = append(cancelled, id)
				var parsed map[string]any
				if json.Unmarshal(b, &parsed) == nil {
					item.Result = parsed
				}
			}
			results[i] = item
		}
		summary, _ := json.Marshal(map[string]any{
			"ok":        len(failed) == 0,
			"cancelled": cancelled,
			"failed":    failed,
			"results":   results,
		})
		fmt.Fprintln(out, string(summary))
		if len(failed) > 0 {
			return fmt.Errorf("failed to cancel %d of %d queued items (%s)", len(failed), len(ids), strings.Join(errMsgs, "; "))
		}
		return nil
	case len(args) > 0 && (args[0] == "--help" || args[0] == "-h"):
		fmt.Fprintln(out, usage)
		return nil
	default:
		return errors.New(usage)
	}
}

func cliQueue(args []string) error {
	return runQueueCLI(args, cliCall, os.Stdout, os.Stderr)
}

func cliAnswer(args []string) error {
	fs := flag.NewFlagSet("answer", flag.ContinueOnError)
	sessionID := fs.String("session", "", "optional worker session_id to bind this interactive approval")
	paneID := fs.String("pane", "", "optional worker pane_id to bind this interactive approval")
	dialogID := fs.String("dialog", "", "optional dialog_id fingerprint to bind this interactive approval")
	reordered := reorderKnownFlagsFirst(args,
		map[string]bool{"session": true, "pane": true, "dialog": true},
		map[string]bool{"h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) < 2 {
		return fmt.Errorf("usage: collie answer [--session ID] [--pane ID] [--dialog ID] <worker> <choice number | label words | esc>")
	}
	payload := map[string]any{"worker": rest[0], "choice": strings.Join(rest[1:], " ")}
	if v := strings.TrimSpace(*sessionID); v != "" {
		payload["session_id"] = v
	}
	if v := strings.TrimSpace(*paneID); v != "" {
		payload["pane_id"] = v
	}
	if v := strings.TrimSpace(*dialogID); v != "" {
		payload["dialog_id"] = v
	}
	b, err := cliCall("POST", "/api/super/answer", payload)
	if err == nil {
		printResult(b)
	}
	return err
}
