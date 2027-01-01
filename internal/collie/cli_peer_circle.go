package collie

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
)

func parsePeerSend(args []string, in io.Reader, tty bool) (peerID string, body map[string]any, err error) {
	fs := newCLIFlagSet("peer send", os.Stdout, os.Stderr, "")
	to := fs.String("to", "", "target peer id (optional if passed as first positional arg; see `collie peer ls`)")
	topic := fs.String("topic", "", "topic id or display label (e.g. checkout-timeout; routes the peer thread)")
	kind := fs.String("kind", "", "message kind: ask | assist | fyi | reply | ack (legacy alias: handoff)")
	inReplyTo := fs.String("in-reply-to", "", "peer message id this replies to")
	subject := fs.String("subject", "", "short subject line")
	hop := fs.Int("hop", 0, "relay hop count (0-2)")
	var confirm confirmFlag
	fs.Var(&confirm, "confirm", "approval token (--confirm=<approval_token>; omit or pass bare --confirm only for [auto-send] pals)")
	approvalToken := fs.String("approval-token", "", "hub-activated approval token from the human's --opt pick trigger")
	reordered := reorderFlagsFirst(args, map[string]bool{
		"to": true, "topic": true, "kind": true, "in-reply-to": true, "subject": true, "hop": true, "approval-token": true,
	})
	if err := fs.Parse(reordered); err != nil {
		return "", nil, err
	}
	tok := strings.TrimSpace(*approvalToken)
	if tok == "" {
		tok = strings.TrimSpace(confirm.token)
	}
	pid := strings.TrimSpace(*to)
	posArgs := fs.Args()
	if pid == "" {
		if len(posArgs) == 0 || strings.TrimSpace(posArgs[0]) == "" || strings.TrimSpace(posArgs[0]) == "-" {
			return "", nil, fmt.Errorf("target peer id is required (pass --to <peer_id> or positional <peer_id>)")
		}
		pid = strings.TrimSpace(posArgs[0])
		posArgs = posArgs[1:]
	}
	k := strings.ToLower(strings.TrimSpace(*kind))
	text := strings.Join(posArgs, " ")
	if text == "-" || (text == "" && !tty && in != nil) {
		b, rerr := io.ReadAll(in)
		if rerr != nil {
			return "", nil, rerr
		}
		text = string(b)
	}
	text = strings.TrimSpace(text)
	if text == "" && k != "ack" {
		return "", nil, fmt.Errorf("text is required")
	}
	// Approval enforcement is strictly fail-closed on the Hub server (SendToPeer):
	// [auto-send] pals may send directly while unmarked pals require a valid approval token.
	payload := map[string]any{
		"body":    text,
		"confirm": true,
	}
	if tok != "" {
		payload["approval_token"] = tok
	}
	if v := strings.TrimSpace(*topic); v != "" {
		payload["topic_id"] = v
	}
	if k != "" {
		payload["kind"] = k
	}
	if v := strings.TrimSpace(*inReplyTo); v != "" {
		payload["in_reply_to"] = v
	}
	if v := strings.TrimSpace(*subject); v != "" {
		payload["subject"] = v
	}
	if *hop != 0 {
		payload["hop"] = *hop
	}
	return pid, payload, nil
}

// parsePeerSendDispatch parses `collie peer send` across 1v1 sends, Pal Circle
// broadcasts (`--circle <id>`), and targeted failed-recipient retries
// (`--retry-broadcast <bc_id>`).
func parsePeerSendDispatch(args []string, in io.Reader, tty bool) (mode, target string, body map[string]any, err error) {
	hasCircle := false
	hasRetry := false
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "--circle" || strings.HasPrefix(a, "--circle=") || a == "-circle" || strings.HasPrefix(a, "-circle=") {
			hasCircle = true
		}
		if a == "--retry-broadcast" || strings.HasPrefix(a, "--retry-broadcast=") || a == "-retry-broadcast" || strings.HasPrefix(a, "-retry-broadcast=") {
			hasRetry = true
		}
	}
	if !hasCircle && !hasRetry {
		pid, payload, perr := parsePeerSend(args, in, tty)
		return "peer", pid, payload, perr
	}
	fs := newCLIFlagSet("peer send", os.Stdout, os.Stderr, "")
	circle := fs.String("circle", "", "target pal circle id for one-way broadcast")
	retryBC := fs.String("retry-broadcast", "", "broadcast id (bc_...) to retry failed recipients within 2h")
	topic := fs.String("topic", "", "topic id anchor (defaults to circle topic)")
	kind := fs.String("kind", "", "broadcast kind: fyi | ask (default fyi)")
	subject := fs.String("subject", "", "short subject line")
	hop := fs.Int("hop", 0, "broadcast hop (must be 1)")
	dryRun := fs.Bool("dry-run", false, "preview active/skipped members and compute canonical approval_payload_sha256 without sending")
	var confirm confirmFlag
	fs.Var(&confirm, "confirm", "approval token (--confirm=<approval_token>; bare --confirm only when 100% active members are [auto-send])")
	approvalToken := fs.String("approval-token", "", "hub-activated approval token from the batch --opt card")
	reordered := reorderFlagsFirst(args, map[string]bool{
		"circle": true, "retry-broadcast": true, "topic": true, "kind": true, "subject": true, "hop": true, "approval-token": true,
	})
	if err := fs.Parse(reordered); err != nil {
		return "", "", nil, err
	}
	cid := strings.TrimSpace(*circle)
	rbc := strings.TrimSpace(*retryBC)
	if cid != "" && rbc != "" {
		return "", "", nil, fmt.Errorf("--circle and --retry-broadcast cannot be used together")
	}
	if rbc != "" {
		if fs.NArg() > 0 {
			return "", "", nil, fmt.Errorf("usage: collie peer send --retry-broadcast <bc_id>")
		}
		return "retry_broadcast", rbc, nil, nil
	}
	if cid == "" {
		return "", "", nil, fmt.Errorf("--circle requires a circle id")
	}
	tok := strings.TrimSpace(*approvalToken)
	if tok == "" {
		tok = strings.TrimSpace(confirm.token)
	}
	text := strings.Join(fs.Args(), " ")
	if text == "-" || (text == "" && !tty && in != nil) {
		b, rerr := io.ReadAll(in)
		if rerr != nil {
			return "", "", nil, rerr
		}
		text = string(b)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", nil, fmt.Errorf("text is required")
	}
	payload := map[string]any{
		"body":    text,
		"confirm": !*dryRun,
	}
	if *dryRun {
		payload["preview"] = true
	}
	if tok != "" {
		payload["approval_token"] = tok
	}
	if v := strings.TrimSpace(*topic); v != "" {
		payload["topic_id"] = v
	}
	if v := strings.ToLower(strings.TrimSpace(*kind)); v != "" {
		payload["kind"] = v
	}
	if v := strings.TrimSpace(*subject); v != "" {
		payload["subject"] = v
	}
	if *hop != 0 {
		payload["hop"] = *hop
	}
	return "circle", cid, payload, nil
}

func splitCommaPeerIDs(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

const peerCircleUsageText = `usage: collie peer circle <command> [args]

Commands:
  ls [--json]                                  list local pal circles
  create "<name>" --members a,b,c [--topic <slug>] [--id <slug>]
                                               create a local pal circle
  add <circle_id> <peer_id> [peer_id...]       add paired pal(s) to a circle
  rm <circle_id> <peer_id> [peer_id...]        remove pal(s) from a circle
  set <circle_id> [--name "..."] [--topic "..."] [--members a,b,c]
                                               update circle name, default topic, or members
  delete <circle_id>                           delete a local pal circle
`

func cliPeerCircle(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Print(peerCircleUsageText)
		return nil
	}
	switch args[0] {
	case "ls", "list":
		fs := newCLIFlagSet("peer circle ls", os.Stdout, os.Stderr, "usage: collie peer circle ls [--json]")
		asJSON := fs.Bool("json", false, "output raw JSON")
		if err := fs.Parse(args[1:]); err != nil {
			if err == flag.ErrHelp {
				return nil
			}
			return err
		}
		if fs.NArg() > 0 {
			return fmt.Errorf("usage: collie peer circle ls [--json]")
		}
		b, err := cliCall("GET", "/api/super/peers/circles", nil)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeCLIJSONLine(os.Stdout, b)
		}
		var r struct {
			Circles []PeerCircleView `json:"circles"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			os.Stdout.Write(b)
			return nil
		}
		if len(r.Circles) == 0 {
			fmt.Println("No pal circles yet. Run `collie peer circle create \"<name>\" --members a,b`.")
			return nil
		}
		for _, c := range r.Circles {
			topicCol := "-"
			if c.Topic != "" {
				topicCol = "#" + c.Topic
			}
			fmt.Printf("%-18s %-20s %-18s members=%d(%d active)  [%s]\n",
				c.ID, c.Name, topicCol, c.MemberCount, c.ActiveCount, strings.Join(c.MemberIDs, ","))
		}
		return nil
	case "create":
		fs := newCLIFlagSet("peer circle create", os.Stdout, os.Stderr, "usage: collie peer circle create \"<name>\" --members a,b [--topic <slug>] [--id <slug>]")
		members := fs.String("members", "", "comma-separated paired peer ids")
		topic := fs.String("topic", "", "optional default topic anchor slug")
		id := fs.String("id", "", "optional explicit circle id slug")
		reordered := reorderFlagsFirst(args[1:], map[string]bool{"members": true, "topic": true, "id": true})
		if err := fs.Parse(reordered); err != nil {
			if err == flag.ErrHelp {
				return nil
			}
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: collie peer circle create \"<name>\" --members a,b [--topic <slug>] [--id <slug>]")
		}
		mids := splitCommaPeerIDs(*members)
		if len(mids) == 0 {
			return fmt.Errorf("--members is required (comma-separated paired peer ids)")
		}
		b, err := cliCall("POST", "/api/super/peers/circles", map[string]any{
			"id":         strings.TrimSpace(*id),
			"name":       strings.TrimSpace(fs.Arg(0)),
			"topic":      strings.TrimSpace(*topic),
			"member_ids": mids,
		})
		if err == nil {
			printResult(b)
		}
		return err
	case "add", "rm", "remove":
		verb := args[0]
		fs := newCLIFlagSet("peer circle "+verb, os.Stdout, os.Stderr, fmt.Sprintf("usage: collie peer circle %s <circle_id> <peer_id> [peer_id...]", verb))
		if err := fs.Parse(args[1:]); err != nil {
			if err == flag.ErrHelp {
				return nil
			}
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: collie peer circle %s <circle_id> <peer_id> [peer_id...]", verb)
		}
		cid := strings.TrimSpace(fs.Arg(0))
		ids := make([]string, 0, fs.NArg()-1)
		for _, a := range fs.Args()[1:] {
			ids = append(ids, splitCommaPeerIDs(a)...)
		}
		key := "add_members"
		if verb != "add" {
			key = "remove_members"
		}
		b, err := cliCall("PATCH", "/api/super/peers/circles/"+url.PathEscape(cid), map[string]any{key: ids})
		if err == nil {
			printResult(b)
		}
		return err
	case "set":
		fs := newCLIFlagSet("peer circle set", os.Stdout, os.Stderr, "usage: collie peer circle set <circle_id> [--name \"...\"] [--topic \"...\"] [--members a,b]")
		nameFlag := fs.String("name", "", "updated circle display name")
		topicFlag := fs.String("topic", "", "updated default topic anchor (empty clears)")
		membersFlag := fs.String("members", "", "replace circle member ids (comma-separated)")
		reordered := reorderFlagsFirst(args[1:], map[string]bool{"name": true, "topic": true, "members": true})
		if err := fs.Parse(reordered); err != nil {
			if err == flag.ErrHelp {
				return nil
			}
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: collie peer circle set <circle_id> [--name \"...\"] [--topic \"...\"] [--members a,b]")
		}
		seen := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { seen[f.Name] = true })
		if len(seen) == 0 {
			return fmt.Errorf("specify at least one of --name, --topic, or --members")
		}
		body := map[string]any{}
		if seen["name"] {
			body["name"] = strings.TrimSpace(*nameFlag)
		}
		if seen["topic"] {
			body["topic"] = strings.TrimSpace(*topicFlag)
		}
		if seen["members"] {
			body["member_ids"] = splitCommaPeerIDs(*membersFlag)
		}
		b, err := cliCall("PATCH", "/api/super/peers/circles/"+url.PathEscape(strings.TrimSpace(fs.Arg(0))), body)
		if err == nil {
			printResult(b)
		}
		return err
	case "delete", "del":
		fs := newCLIFlagSet("peer circle delete", os.Stdout, os.Stderr, "usage: collie peer circle delete <circle_id>")
		if err := fs.Parse(args[1:]); err != nil {
			if err == flag.ErrHelp {
				return nil
			}
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("usage: collie peer circle delete <circle_id>")
		}
		b, err := cliCall("DELETE", "/api/super/peers/circles/"+url.PathEscape(strings.TrimSpace(fs.Arg(0))), nil)
		if err == nil {
			printResult(b)
		}
		return err
	default:
		return fmt.Errorf("unknown peer circle command %q (supported: ls, create, add, rm, set, delete)", args[0])
	}
}

func cliPeerSend(args []string) error {
	mode, target, body, err := parsePeerSendDispatch(args, os.Stdin, isTerminal(os.Stdin))
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	var b []byte
	switch mode {
	case "circle":
		b, err = cliCall("POST", "/api/super/peers/circles/"+url.PathEscape(target)+"/send", body)
	case "retry_broadcast":
		b, err = cliCall("POST", "/api/super/peer-broadcasts/"+url.PathEscape(target)+"/retry", nil)
	default:
		b, err = cliCall("POST", "/api/super/peers/"+url.PathEscape(target)+"/send", body)
	}
	if err == nil {
		printResult(b)
	}
	return err
}
