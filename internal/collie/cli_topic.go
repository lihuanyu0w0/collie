package collie

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const topicUsage = `usage: collie topic ls [--limit N] [--json]
       collie topic mv <from> <to> [--dry-run] [--json]
       collie topic set <to> [--entry ID]... [--worker NAME]... [--timer ID]... [--dry-run] [--json]

Topic names containing spaces must be quoted. ID flags accept comma-separated lists.
`

func cliTopic(args []string) error {
	return runTopicCLI(args, cliCall, os.Stdout, os.Stderr)
}

func runTopicCLI(args []string, call cliAPICaller, out, errOut io.Writer) error {
	if len(args) == 0 || isCLIHelpToken(args[0]) {
		_, err := fmt.Fprint(out, topicUsage)
		return err
	}
	cmd := args[0]
	fs := flag.NewFlagSet("topic "+cmd, flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() { fmt.Fprint(errOut, topicUsage) }
	asJSON := fs.Bool("json", false, "output raw JSON")
	valueFlags := map[string]bool{}
	boolFlags := map[string]bool{"json": true, "h": true, "help": true}
	var req topicOrganizeRequest
	limit := defaultTopicLimit
	positionalCount := 0
	switch cmd {
	case "ls":
		fs.IntVar(&limit, "limit", defaultTopicLimit, "maximum number of topics")
		valueFlags["limit"] = true
	case "mv", "set":
		positionalCount = 2
		fs.BoolVar(&req.DryRun, "dry-run", false, "preview changes")
		boolFlags["dry-run"] = true
		if cmd == "set" {
			positionalCount = 1
			for name, ids := range map[string]*[]string{"entry": &req.Entries, "worker": &req.Workers, "timer": &req.Timers} {
				fs.Func(name, "comma-separated IDs (repeatable)", func(value string) error {
					*ids = append(*ids, strings.Split(value, ",")...)
					return nil
				})
				valueFlags[name] = true
			}
		}
	default:
		return fmt.Errorf("unknown topic command %q (supported: ls, mv, set)", cmd)
	}
	args = args[1:]
	var literal []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, literal = args[:i], args[i+1:]
	}
	if err := fs.Parse(reorderKnownFlagsFirst(args, valueFlags, boolFlags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	for _, arg := range fs.Args() {
		if strings.HasPrefix(arg, "-") {
			return fmt.Errorf("unexpected flag %q (use -- before literal topic names)", arg)
		}
	}
	positional := append(fs.Args(), literal...)
	if len(positional) != positionalCount {
		return errors.New(strings.TrimSpace(topicUsage))
	}
	if cmd == "ls" {
		if limit < 1 {
			return errors.New("--limit must be positive")
		}
		raw, err := call(http.MethodGet, topicListPath+"?limit="+strconv.Itoa(limit), nil)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeCLIJSONLine(out, raw)
		}
		var result topicListResult
		if err := json.Unmarshal(raw, &result); err != nil {
			return fmt.Errorf("decode topics response: %w", err)
		}
		return printTopicList(out, result.Topics)
	}
	if cmd == "mv" {
		req.From, req.To = positional[0], positional[1]
	} else {
		req.To = positional[0]
	}
	if err := req.validate(); err != nil {
		return err
	}
	raw, err := call(http.MethodPost, topicOrganizePath, req)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeCLIJSONLine(out, raw)
	}
	var result topicOrganizeResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("decode topic organization response: %w", err)
	}
	if result.Warning != "" {
		fmt.Fprintln(errOut, result.Warning)
	}
	action := "Updated"
	if result.DryRun {
		action = "Would update"
	}
	_, err = fmt.Fprintf(out, "%s %d entries, %d workers, %d timers to %q (pin moved: %t)\n",
		action, result.Entries, result.Workers, result.Timers, result.To, result.Pinned)
	return err
}

func printTopicList(out io.Writer, topics []topicSummary) error {
	if len(topics) == 0 {
		_, err := fmt.Fprintln(out, "No topics.")
		return err
	}
	table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(table, "TOPIC\tENTRIES\tWORKERS\tTIMERS\tPINNED\tLAST ACTIVE")
	for _, row := range topics {
		topic, at := strconv.Quote(row.Topic), "-"
		if row.Topic == "" {
			topic = "(uncategorized)"
		}
		if row.LastAt != nil {
			at = row.LastAt.Format(time.RFC3339)
		}
		fmt.Fprintf(table, "%s\t%d\t%d\t%d\t%t\t%s\n", topic, row.Entries, row.Workers, row.Timers, row.Pinned, at)
	}
	return table.Flush()
}
