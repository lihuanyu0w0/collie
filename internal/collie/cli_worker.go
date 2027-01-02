package collie

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func parseSpawn(args []string, in io.Reader, tty bool) (map[string]any, error) {
	body, _, err := parseSpawnWithWarn(args, in, tty)
	return body, err
}

func parseSpawnWithWarn(args []string, in io.Reader, tty bool) (map[string]any, string, error) {
	fs := newCLIFlagSet("spawn", os.Stdout, os.Stderr, "")
	kind := fs.String("kind", "", "claude | codex | windows-codex | antigravity | doubao | cursor | pi | omp | <plugin-id> (default from settings)")
	cwd := fs.String("cwd", "", "working directory (default from settings)")
	thread := fs.String("thread", mainThread, "thread this work belongs to")
	name := fs.String("name", "", "worker name (default kind-N)")
	label := fs.String("label", "", "short human-readable display label (e.g. \"修分页单测\" or \"Fix Auth\")")
	machine := fs.String("machine", "", `which computer (see `+"`collie list`"+`, or "auto"; default from settings)`)
	model := fs.String("model", "", "model to launch with (default from settings for the default kind)")
	effort := fs.String("effort", "", "thinking effort: low | medium | high | xhigh | max ...")
	sub := fs.Bool("subscribe", false, "route later events of --thread straight to this worker")
	oneshot := fs.Bool("oneshot", false, "auto-hibernate losslessly shortly after a normal (non-BLOCKED) report; resumable via --resume")
	noTurnEndWake := fs.Bool("no-turn-end-wake", false, "suppress automatic turn-end router wakes when a turn settles without `collie report`; explicit reports and alerts still wake")
	resume := fs.String("resume", "", "a stopped worker to carry on from: its computer, directory and conversation")
	orSend := fs.Bool("or-send", false, "with --resume: send directly if the worker is still online")
	origin := fs.String("origin", "", "optional trigger or entry id (e.g. t123 or e123) that originated this worker")
	re := fs.String("re", "", "alias for --origin (trigger or entry id, e.g. t123 or e123)")
	topic := fs.String("topic", "", "optional short topic title (4–12 chars) to name or group this worker's thread")
	reordered := reorderKnownFlagsFirst(args,
		map[string]bool{
			"kind": true, "cwd": true, "thread": true, "name": true, "label": true,
			"machine": true, "model": true, "effort": true, "resume": true, "origin": true, "re": true, "topic": true,
		},
		map[string]bool{"subscribe": true, "oneshot": true, "no-turn-end-wake": true, "or-send": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return nil, "", err
	}
	if *orSend && strings.TrimSpace(*resume) == "" {
		return nil, "", errors.New("--or-send requires --resume <worker>")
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
	if err := validateWorkerBrief(t); err != nil {
		return nil, "", err
	}
	effOrigin := strings.TrimSpace(*origin)
	if effOrigin == "" {
		effOrigin = strings.TrimSpace(*re)
	}
	body := map[string]any{
		"kind":   *kind,
		"cwd":    *cwd,
		"name":   *name,
		"label":  cleanWorkerLabel(*label),
		"task":   t,
		"by":     by(),
		"model":  *model,
		"effort": *effort,
		"resume": *resume,
		"origin": effOrigin,
	}
	if tp != "" {
		body["topic"] = tp
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "subscribe" {
			body["subscribe"] = *sub
		}
		if f.Name == "oneshot" {
			body["oneshot"] = *oneshot
		}
		if f.Name == "no-turn-end-wake" {
			body["no_turn_end_wake"] = *noTurnEndWake
		}
		if f.Name == "or-send" {
			body["or_send"] = *orSend
		}
		if f.Name == "machine" {
			body["machine"] = *machine
		}
		if f.Name == "thread" {
			body["thread"] = *thread
		}
	})
	return body, "", nil
}

func cliSpawn(args []string) error {
	body, warn, err := parseSpawnWithWarn(args, os.Stdin, isTerminal(os.Stdin))
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	if warn != "" {
		fmt.Println("warning:", warn)
	}
	b, err := cliCall("POST", "/api/super/spawn", body)
	if err == nil {
		printResult(b)
	}
	return err
}

func by() string {
	if os.Getenv("HERDR_PANE_ID") != "" {
		return routerName
	}
	return "cli"
}

func parseSend(args []string, in io.Reader, tty bool) (map[string]any, error) {
	const usage = "usage: collie send <worker> <text> [--if-busy fail|warn|queue] [--interrupt]"
	fs := newCLIFlagSet("send", os.Stdout, os.Stderr, usage)
	thread := fs.String("thread", "", "thread (default: the worker's)")
	ifBusy := fs.String("if-busy", "warn", "when the worker is busy: fail, warn, or queue")
	interrupt := fs.Bool("interrupt", false, "interrupt a busy worker (ACP session/cancel or soft Esc) before delivering immediately")
	reordered := reorderKnownFlagsFirst(args,
		map[string]bool{"thread": true, "if-busy": true},
		map[string]bool{"interrupt": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return nil, err
	}
	if fs.NArg() < 1 {
		return nil, errors.New(usage)
	}
	if !validSendBusyPolicy(*ifBusy) {
		return nil, errors.New("--if-busy must be fail, warn, or queue")
	}
	to := fs.Arg(0)
	t := strings.Join(fs.Args()[1:], " ")
	if t == "-" || (t == "" && !tty && in != nil) {
		b, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		t = string(b)
	}
	if strings.TrimSpace(t) == "" {
		return nil, errors.New(usage)
	}
	if err := validateWorkerBrief(t); err != nil {
		return nil, err
	}
	body := map[string]any{"to": to, "text": t, "thread": *thread, "if_busy": *ifBusy}
	if *interrupt {
		body["interrupt"] = true
	}
	return body, nil
}

func cliSend(args []string) error {
	body, err := parseSend(args, os.Stdin, isTerminal(os.Stdin))
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := cliCall("POST", "/api/super/send", body)
	if err == nil {
		printResult(b)
	}
	return err
}

var reportProbePlaceholders = map[string]bool{
	"test":      true,
	"testing":   true,
	"ping":      true,
	"pong":      true,
	"hello":     true,
	"hi":        true,
	"ok":        true,
	"okay":      true,
	"check":     true,
	"probe":     true,
	"heartbeat": true,
}

func isReportProbePlaceholder(text string) bool {
	cleaned := strings.TrimSpace(text)
	if cleaned == "" {
		return false
	}
	cleaned = strings.TrimSpace(strings.TrimRight(cleaned, "!.。！？?"))
	if cleaned == "" {
		return false
	}
	return reportProbePlaceholders[strings.ToLower(cleaned)]
}

func parseReport(args []string, in io.Reader, tty bool) (map[string]any, error) {
	fs := newCLIFlagSet("report", os.Stdout, os.Stderr, "")
	worker := fs.String("worker", "", "worker name (default: detected from the herdr pane)")
	done := fs.Bool("done", false, "signal completion and auto-hibernate losslessly after a brief grace window")
	force := fs.Bool("force", false, "allow sending short probe-like placeholder text")
	reordered := reorderKnownFlagsFirst(args, map[string]bool{"worker": true}, map[string]bool{"done": true, "force": true, "h": true, "help": true})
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
	if strings.TrimSpace(t) == "" {
		return nil, fmt.Errorf("text is required")
	}
	if !*force && isReportProbePlaceholder(t) {
		return nil, fmt.Errorf("refusing to send probe placeholder %q via `collie report`: do not use `collie report` for connectivity checks; pass --force if you really meant to send this message", strings.TrimSpace(t))
	}
	body := map[string]any{"worker": *worker, "pane": os.Getenv("HERDR_PANE_ID"), "text": t}
	if *done {
		body["done"] = true
	}
	return body, nil
}

func cliReport(args []string) error {
	body, err := parseReport(args, os.Stdin, isTerminal(os.Stdin))
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := cliCall("POST", "/api/super/report", body)
	if err == nil {
		printResult(b)
	}
	return err
}

func cliSubscribe(args []string) error {
	const usage = "usage: collie subscribe [--off] <worker> <thread>"
	fs := newCLIFlagSet("subscribe", os.Stdout, os.Stderr, usage)
	off := fs.Bool("off", false, "unsubscribe")
	if err := fs.Parse(args); err == flag.ErrHelp {
		return nil
	} else if err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return errors.New(usage)
	}
	b, err := cliCall("POST", "/api/super/subscribe", map[string]any{"worker": fs.Arg(0), "thread": fs.Arg(1), "off": *off})
	if err == nil {
		printResult(b)
	}
	return err
}

const stopUsageLine = "usage: collie stop [--force] <worker> [worker ...]\n" +
	"       collie stop --drain [--timeout 10s] [--json]"

func parseStopTargets(args []string, helpOut io.Writer) ([]string, bool, error) {
	return parseStopTargetsWithOutputs(args, helpOut, helpOut)
}

func parseStopTargetsWithOutputs(args []string, helpOut, errOut io.Writer) ([]string, bool, error) {
	fs := newCLIFlagSet("stop", helpOut, errOut, stopUsageLine)
	force := fs.Bool("force", false, "interrupt immediately without waiting for a post-report reply to finish")
	reordered := reorderKnownFlagsFirst(args, nil, map[string]bool{"force": true, "h": true, "help": true})
	if err := fs.Parse(reordered); err != nil {
		return nil, false, err
	}
	var workers []string
	seen := make(map[string]bool, fs.NArg())
	for _, raw := range fs.Args() {
		w := strings.TrimSpace(raw)
		if w == "" {
			return nil, false, errors.New(stopUsageLine)
		}
		if seen[w] {
			continue
		}
		seen[w] = true
		workers = append(workers, w)
	}
	if len(workers) == 0 {
		return nil, false, errors.New(stopUsageLine)
	}
	return workers, *force, nil
}

func parseStop(args []string) (map[string]any, error) {
	workers, force, err := parseStopTargets(args, nil)
	if err != nil {
		return nil, err
	}
	body := map[string]any{}
	if len(workers) == 1 {
		body["worker"] = workers[0]
	} else {
		body["workers"] = workers
	}
	if force {
		body["force"] = true
	}
	return body, nil
}

func parseStopDrain(args []string, helpOut, errOut io.Writer) (drain bool, timeout time.Duration, asJSON bool, err error) {
	for _, a := range args {
		if a == "--" {
			return false, 0, false, nil
		}
		if a == "--drain" || a == "-drain" || strings.HasPrefix(a, "--drain=") || strings.HasPrefix(a, "-drain=") {
			drain = true
			break
		}
	}
	if !drain {
		return false, 0, false, nil
	}
	fs := newCLIFlagSet("stop", helpOut, errOut, stopUsageLine)
	dFlag := fs.Bool("drain", false, "gracefully drain and stop the Hub")
	tFlag := fs.Duration("timeout", defaultHubDrainTimeout, "max wait for in-flight hub work")
	jFlag := fs.Bool("json", false, "output raw JSON response")
	if err := fs.Parse(reorderKnownFlagsFirst(args,
		map[string]bool{"timeout": true},
		map[string]bool{"drain": true, "json": true, "h": true, "help": true},
	)); err != nil {
		return true, 0, false, err
	}
	if !*dFlag || fs.NArg() > 0 || *tFlag <= 0 {
		return true, 0, false, errors.New("--drain requires a positive --timeout and cannot be combined with worker names")
	}
	return true, *tFlag, *jFlag, nil
}

func runStopCLI(args []string, call cliAPICaller, out, errOut io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	if drain, timeout, asJSON, err := parseStopDrain(args, out, errOut); drain {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		if err != nil {
			return err
		}
		b, err := call("POST", "/api/hub/drain", map[string]any{"timeout_ms": timeout.Milliseconds(), "exit": true})
		if err != nil {
			return err
		}
		if asJSON {
			return writeCLIJSONLine(out, b)
		}
		var res hubDrainResult
		if json.Unmarshal(b, &res) == nil && res.Drained {
			wal := "skipped"
			if res.Error != "" {
				wal = "error: " + res.Error
			} else if res.WALCheckpointed {
				wal = "ok"
			}
			fmt.Fprintf(out, "hub drained (wal_checkpoint=%s, disconnected_nodes=%d, timed_out=%v, duration=%dms)\n",
				wal, res.DisconnectedNodes, res.TimedOut, res.DurationMS)
			return nil
		}
		writeResult(out, errOut, b)
		return nil
	}
	workers, force, err := parseStopTargetsWithOutputs(args, out, errOut)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(workers) == 1 {
		body := map[string]any{"worker": workers[0]}
		if force {
			body["force"] = true
		}
		b, err := call("POST", "/api/super/stop", body)
		if err == nil {
			writeResult(out, errOut, b)
		}
		return err
	}

	type stopBatchItem struct {
		Worker string         `json:"worker"`
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result,omitempty"`
		Error  string         `json:"error,omitempty"`
	}
	results := make([]stopBatchItem, len(workers))
	sem := make(chan struct{}, min(len(workers), 8))
	var wg sync.WaitGroup
	for i, name := range workers {
		wg.Add(1)
		go func(idx int, workerName string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			body := map[string]any{"worker": workerName}
			if force {
				body["force"] = true
			}
			b, callErr := call("POST", "/api/super/stop", body)
			item := stopBatchItem{Worker: workerName}
			if callErr != nil {
				item.Error = callErr.Error()
			} else {
				item.OK = true
				var parsed map[string]any
				if json.Unmarshal(b, &parsed) == nil {
					item.Result = parsed
				}
			}
			results[idx] = item
		}(i, name)
	}
	wg.Wait()

	var stopped, failed, errMsgs []string
	for _, item := range results {
		if item.OK {
			stopped = append(stopped, item.Worker)
		} else {
			failed = append(failed, item.Worker)
			errMsgs = append(errMsgs, item.Worker+": "+item.Error)
		}
	}
	summary, _ := json.Marshal(map[string]any{
		"ok":      len(failed) == 0,
		"stopped": stopped,
		"failed":  failed,
		"results": results,
	})
	fmt.Fprintln(out, string(summary))
	if len(failed) > 0 {
		return fmt.Errorf("failed to stop %d of %d workers (%s)", len(failed), len(workers), strings.Join(errMsgs, "; "))
	}
	return nil
}

func cliStop(args []string) error {
	callTimeout := 45 * time.Second
	drain, dt, _, err := parseStopDrain(args, io.Discard, io.Discard)
	if drain && err == nil {
		callTimeout = max(callTimeout, dt+15*time.Second)
	}
	err = runStopCLI(args, func(method, path string, body any) ([]byte, error) {
		return cliCallWithTimeout(method, path, body, callTimeout)
	}, os.Stdout, os.Stderr)
	if err == nil && drain {
		addrPath := filepath.Join(collieDir(), "addr")
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
			if _, stErr := os.Stat(addrPath); os.IsNotExist(stErr) {
				break
			}
		}
	}
	return err
}

func cliHook(args []string) error {
	fs := flag.NewFlagSet("hook", flag.ExitOnError)
	thread := fs.String("thread", "", "thread id")
	from := fs.String("from", "", "sender")
	fs.Parse(args)
	if fs.NArg() < 2 {
		return fmt.Errorf("usage: collie hook <source> <text>")
	}
	b, err := cliCall("POST", "/hooks/"+fs.Arg(0), map[string]any{"thread": *thread, "from": *from, "text": strings.Join(fs.Args()[1:], " ")})
	if err == nil {
		printResult(b)
	}
	return err
}
