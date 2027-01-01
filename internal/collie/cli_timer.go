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

const timerUsageText = `usage: collie timer <command> [args]

Commands:
  ls | list                                    list scheduled timers
  show <id>                                    show details and recent runs for a timer (e.g. m12)
  add [--thread T] [--to worker] [--topic "t"] [--check-cmd "cmd"] [--in 30m | --every 2h | "<spec>"] <text>
                                               create a scheduled timer (e.g. "in 30m", "every 2h", "daily 09:00", "weekdays 09:00", "weekly mon,thu 09:00", "at 2026-11-18 09:00")
  update <id> [--check-cmd "cmd"] [--spec "<spec>"] [--text "<text>"] [--topic "t"] [--to worker] [--thread T]
                                               update an existing timer in place (empty --check-cmd "" clears check_cmd)
  rm | delete <id>                             delete a user timer (e.g. m12)
  run [--force] <routine>                      run a built-in routine (morning_brief | weekly_review | stale_follow | proactive_checkin)
`

func cliTimer(args []string) error {
	return runTimerCLI(args, cliCall, os.Stdout, os.Stderr)
}

func runTimerCLI(args []string, call cliAPICaller, out, errOut io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	if len(args) == 0 {
		return fmt.Errorf("usage: collie timer show|add|update|ls|rm|run …")
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(out, timerUsageText)
		return nil
	case "show":
		if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
			fmt.Fprintln(out, "usage: collie timer show <id>")
			return nil
		}
		if len(args) < 2 {
			return fmt.Errorf("usage: collie timer show <id>")
		}
		return runShowCLI(args[1:], call, out, errOut)
	case "ls", "list":
		if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
			fmt.Fprintln(out, "usage: collie timer ls")
			return nil
		}
		b, err := call("GET", "/api/super/timers", nil)
		if err != nil {
			return err
		}
		var r struct{ Timers []*Timer }
		json.Unmarshal(b, &r)
		for _, t := range r.Timers {
			state := "off"
			if t.Enabled {
				state = "next " + t.NextRun.Format("01-02 15:04")
			}
			topicTag := ""
			if tp := cleanTopic(t.Topic); tp != "" {
				topicTag = " [" + tp + "]"
			}
			forTag := ""
			if fid := strings.TrimSpace(t.For); fid != "" {
				forTag = " for " + fid
			}
			fmt.Fprintf(out, "%-5s %-18s %-18s → %s%s%s  %s\n", t.ID, t.Spec, state, orStr(t.Target, "router"), topicTag, forTag, clip(t.Text, 70))
		}
		return nil
	case "rm", "delete":
		if len(args) == 2 && (args[1] == "-h" || args[1] == "--help") {
			fmt.Fprintln(out, "usage: collie timer rm <id>")
			return nil
		}
		if len(args) != 2 {
			return fmt.Errorf("usage: collie timer rm <id>")
		}
		b, err := call("POST", "/api/super/timers/"+args[1]+"/delete", nil)
		if err == nil {
			writeResult(out, errOut, b)
		}
		return err
	case "add":
		body, err := parseTimerAddWithOutputs(args[1:], out, errOut)
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		if err != nil {
			return err
		}
		b, err := call("POST", "/api/super/timers", body)
		if err == nil {
			writeResult(out, errOut, b)
		}
		return err
	case "update":
		id, body, err := parseTimerUpdate(args[1:], out, errOut)
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		if err != nil {
			return err
		}
		b, err := call("PATCH", "/api/super/timers/"+url.PathEscape(id), body)
		if err == nil {
			writeResult(out, errOut, b)
		}
		return err
	case "run":
		kind, force, err := parseTimerRunWithOutputs(args[1:], out, errOut)
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		if err != nil {
			return err
		}
		var body any
		if force {
			body = map[string]any{"force": true}
		}
		b, err := call("POST", "/api/super/timers/"+url.PathEscape(kind)+"/run", body)
		if err == nil {
			writeResult(out, errOut, b)
		}
		return err
	}
	return fmt.Errorf("unknown timer command %q", args[0])
}

func parseTimerRun(args []string, errOut io.Writer) (string, bool, error) {
	return parseTimerRunWithOutputs(args, errOut, errOut)
}

func parseTimerRunWithOutputs(args []string, helpOut, errOut io.Writer) (string, bool, error) {
	const usage = "usage: collie timer run [--force] <morning_brief|weekly_review|stale_follow|proactive_checkin>"
	fs := newCLIFlagSet("timer run", helpOut, errOut, usage)
	force := fs.Bool("force", false, "enqueue even when the pure-Go gate has no current signals")
	reordered := reorderKnownFlagsFirst(args, nil, map[string]bool{"force": true, "h": true, "help": true})
	if err := fs.Parse(reordered); err != nil {
		return "", false, err
	}
	if fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" {
		return "", false, errors.New(usage)
	}
	return strings.TrimSpace(fs.Arg(0)), *force, nil
}

func normalizeTimerSpecAlias(prefix, raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(v), prefix+" ") {
		return v
	}
	return prefix + " " + v
}

func parseTimerAdd(args []string) (map[string]any, error) {
	return parseTimerAddWithOutputs(args, os.Stdout, os.Stderr)
}

func flagParseConsumedTerminator(reordered []string, takesVal, boolFlags map[string]bool) bool {
	for i := 0; i < len(reordered); i++ {
		arg := reordered[i]
		if arg == "--" {
			return true
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			return false
		}
		name := strings.TrimLeft(arg, "-")
		if strings.IndexByte(name, '=') >= 0 {
			continue
		}
		if boolFlags[name] {
			continue
		}
		if takesVal[name] {
			i++
			continue
		}
		return false
	}
	return false
}

func parseTimerAddWithOutputs(args []string, helpOut, errOut io.Writer) (map[string]any, error) {
	const usage = `usage: collie timer add [--thread T] [--to worker] [--topic "title"] [--check-cmd "cmd"] [--in 30m | --every 2h | "<every 2h | daily 09:00 | weekdays 09:00 | weekly mon,thu 09:00 | in 30m | at 2026-11-18 09:00>"] <text>`
	fs := newCLIFlagSet("timer add", helpOut, errOut, usage)
	thread := fs.String("thread", mainThread, "thread the timer fires into")
	to := fs.String("to", "", "worker to wake (default: router)")
	topic := fs.String("topic", "", "short fixed topic title for thread grouping")
	checkCmd := fs.String("check-cmd", "", "optional local shell pre-check (15s timeout): exit 0 with empty stdout records a silent run without waking router")
	inSpec := fs.String("in", "", "one-shot relative delay alias (e.g. --in 30m => spec \"in 30m\")")
	everySpec := fs.String("every", "", "recurring interval alias (e.g. --every 2h => spec \"every 2h\")")
	takesVal := map[string]bool{"thread": true, "to": true, "topic": true, "check-cmd": true, "in": true, "every": true}
	boolFlags := map[string]bool{"h": true, "help": true}
	reordered := reorderKnownFlagsFirst(args, takesVal, boolFlags)
	consumedTerminator := flagParseConsumedTerminator(reordered, takesVal, boolFlags)
	if err := fs.Parse(reordered); err != nil {
		return nil, err
	}
	tp, err := normalizeTopicInput(*topic)
	if err != nil {
		return nil, err
	}
	inVal := strings.TrimSpace(*inSpec)
	everyVal := strings.TrimSpace(*everySpec)
	if inVal != "" && everyVal != "" {
		return nil, errors.New("--in and --every are mutually exclusive")
	}
	var spec, text string
	switch {
	case inVal != "":
		spec = normalizeTimerSpecAlias("in", inVal)
		text = strings.Join(fs.Args(), " ")
	case everyVal != "":
		spec = normalizeTimerSpecAlias("every", everyVal)
		text = strings.Join(fs.Args(), " ")
	default:
		pos := fs.Args()
		if len(pos) < 2 {
			return nil, errors.New(usage)
		}
		spec = pos[0]
		rest := pos[1:]
		if !consumedTerminator && len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		text = strings.Join(rest, " ")
	}
	if strings.TrimSpace(text) == "" {
		return nil, errors.New(usage)
	}
	body := map[string]any{
		"spec":   spec,
		"text":   text,
		"thread": *thread,
		"target": *to,
		"owner":  by(),
	}
	if tp != "" {
		body["topic"] = tp
	}
	if cmd := strings.TrimSpace(*checkCmd); cmd != "" {
		body["check_cmd"] = cmd
	}
	return body, nil
}

const timerUpdateUsageText = `usage: collie timer update <id> [--check-cmd "cmd"] [--spec "<spec>"] [--text "<text>"] [--topic "t"] [--to worker] [--thread T]

Update an existing scheduled timer in place without changing its timer ID.
Pass --check-cmd "" to clear an existing pre-check command.
`

func parseTimerUpdate(args []string, out, errOut io.Writer) (string, map[string]any, error) {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	fs := flag.NewFlagSet("timer update", flag.ContinueOnError)
	fs.SetOutput(errOut)
	checkCmd := fs.String("check-cmd", "", "local shell pre-check command (pass empty string to clear)")
	spec := fs.String("spec", "", "updated schedule spec (e.g. \"every 30m\", \"daily 09:00\")")
	text := fs.String("text", "", "updated prompt text")
	topic := fs.String("topic", "", "updated topic title (pass empty string to clear)")
	to := fs.String("to", "", "updated worker target (pass empty string for router)")
	thread := fs.String("thread", "", "updated thread ID")
	fs.Usage = func() {
		fmt.Fprint(out, timerUpdateUsageText)
		fs.SetOutput(out)
		fs.PrintDefaults()
		fs.SetOutput(errOut)
	}
	reordered := reorderKnownFlagsFirst(args,
		map[string]bool{"check-cmd": true, "spec": true, "text": true, "topic": true, "to": true, "thread": true},
		map[string]bool{"h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return "", nil, err
	}
	if fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" {
		return "", nil, fmt.Errorf(`usage: collie timer update <id> [--check-cmd "cmd"] [--spec "<spec>"] [--text "<text>"] [--topic "t"] [--to worker] [--thread T]`)
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if len(set) == 0 {
		return "", nil, fmt.Errorf("timer update requires at least one flag (--check-cmd, --spec, --text, --topic, --to, or --thread)")
	}
	body := map[string]any{}
	if set["check-cmd"] {
		body["check_cmd"] = strings.TrimSpace(*checkCmd)
	}
	if set["spec"] {
		if s := strings.TrimSpace(*spec); s == "" {
			return "", nil, fmt.Errorf("--spec cannot be empty")
		} else {
			body["spec"] = s
		}
	}
	if set["text"] {
		if t := strings.TrimSpace(*text); t == "" {
			return "", nil, fmt.Errorf("--text cannot be empty")
		} else {
			body["text"] = t
		}
	}
	if set["topic"] {
		tp, err := normalizeTopicInput(*topic)
		if err != nil {
			return "", nil, err
		}
		body["topic"] = tp
	}
	if set["to"] {
		body["target"] = strings.TrimSpace(*to)
	}
	if set["thread"] {
		body["thread"] = strings.TrimSpace(*thread)
	}
	return strings.TrimSpace(fs.Arg(0)), body, nil
}
