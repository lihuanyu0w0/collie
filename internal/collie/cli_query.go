package collie

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
)

const showUsageLine = "usage: collie show [--full] [--context N | -C N] [--same-topic] [--screen | --with-screen] [--lines N] [--source visible|recent-unwrapped|full|scrollback|recent|detection|transcript] <trigger-id | entry-id | timer-id | approval-token | thread | worker> [id ...]"

type showCLIRequest struct {
	ID   string
	Path string
}

func parseShowTargets(args []string, helpOut io.Writer) ([]showCLIRequest, error) {
	return parseShowTargetsWithOutputs(args, helpOut, helpOut)
}

// isShowNonWorkerObjectID reports whether id is a canonical non-worker show
// target (entry e<N>, trigger t<N>, timer m<N> or builtin:<kind>, approval
// token apv_*, or thread id containing ':'). Worker names only use [a-z0-9_-].
func isShowNonWorkerObjectID(id string) bool {
	clean := strings.TrimPrefix(strings.TrimSpace(id), "#")
	if clean == "" {
		return false
	}
	if isValidEntryID(clean) || isValidTriggerID(clean) || strings.HasPrefix(clean, approvalTokenPrefix) || strings.Contains(clean, ":") {
		return true
	}
	if len(clean) >= 2 && len(clean) <= 32 && clean[0] == 'm' {
		for i := 1; i < len(clean); i++ {
			if clean[i] < '0' || clean[i] > '9' {
				return false
			}
		}
		return idNum(clean) > 0
	}
	return false
}

func parseShowTargetsWithOutputs(args []string, helpOut, errOut io.Writer) ([]showCLIRequest, error) {
	fs := newCLIFlagSet("show", helpOut, errOut, showUsageLine)
	full := fs.Bool("full", false, "show full unfolded worker task text")
	var contextTurns int
	fs.IntVar(&contextTurns, "context", 0, "include N surrounding conversation turns before and after an entry or trigger (0..10)")
	fs.IntVar(&contextTurns, "C", 0, "shorthand for --context")
	sameTopic := fs.Bool("same-topic", false, "with --context, include only surrounding turns on the same topic")
	screen := fs.Bool("screen", false, "read live terminal screen of a worker (works for both hub and remote node workers)")
	withScreen := fs.Bool("with-screen", false, "include live terminal tail screen alongside worker summary")
	lines := fs.Int("lines", 0, "max lines to read with --screen or --with-screen (default: 80 for --screen, 40 for --with-screen)")
	source := fs.String("source", "", "screen source with --screen or --with-screen (visible | recent-unwrapped | full | scrollback | recent | detection | transcript)")
	reordered := reorderKnownFlagsFirst(
		args,
		map[string]bool{"lines": true, "source": true, "context": true, "C": true},
		map[string]bool{"full": true, "same-topic": true, "screen": true, "with-screen": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return nil, err
	}
	if *screen && *withScreen {
		return nil, errors.New("--screen and --with-screen are mutually exclusive")
	}
	if contextTurns < 0 || contextTurns > maxShowContextTurns {
		return nil, fmt.Errorf("--context must be between 0 and %d", maxShowContextTurns)
	}
	if *sameTopic && contextTurns == 0 {
		return nil, errors.New("--same-topic requires --context N (1..10)")
	}
	if fs.NArg() < 1 {
		return nil, errors.New(showUsageLine)
	}
	if *lines < 0 || *lines > maxShowScreenLines {
		return nil, fmt.Errorf("--lines must be between 1 and %d", maxShowScreenLines)
	}
	normSource, ok := normalizeShowScreenSource(*source)
	if !ok {
		return nil, fmt.Errorf("invalid --source %q (supported: visible | recent-unwrapped | full | scrollback | recent | detection | transcript)", *source)
	}
	bareSourceFull := !*screen && !*withScreen && *lines == 0 && strings.EqualFold(strings.TrimSpace(*source), "full")
	wantScreenOnly := !*withScreen && (*screen || *lines > 0 || normSource != "")
	ids := make([]string, 0, fs.NArg())
	allNonWorkerTargets := true
	for _, raw := range fs.Args() {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, errors.New(showUsageLine)
		}
		ids = append(ids, id)
		if !isShowNonWorkerObjectID(id) {
			allNonWorkerTargets = false
		}
	}
	if contextTurns > 0 && (*withScreen || (wantScreenOnly && !(bareSourceFull && allNonWorkerTargets))) {
		return nil, errors.New("--context cannot be combined with --screen or --with-screen")
	}
	buildQuery := func(screenOnlyForTarget, fullForTarget bool) string {
		q := url.Values{}
		if contextTurns > 0 {
			q.Set("context", strconv.Itoa(contextTurns))
			if *sameTopic {
				q.Set("same_topic", "1")
			}
		} else if screenOnlyForTarget || *withScreen {
			if *withScreen {
				q.Set("with_screen", "1")
				if !fullForTarget {
					q.Set("fold", "1")
				}
			} else {
				q.Set("screen", "1")
			}
			if *lines > 0 {
				q.Set("lines", strconv.Itoa(*lines))
			}
			if normSource != "" {
				q.Set("source", normSource)
			}
		} else if !fullForTarget {
			q.Set("fold", "1")
		}
		if encoded := q.Encode(); encoded != "" {
			return "?" + encoded
		}
		return ""
	}
	reqs := make([]showCLIRequest, 0, len(ids))
	for _, id := range ids {
		treatSourceFullAsFull := bareSourceFull && isShowNonWorkerObjectID(id)
		reqs = append(reqs, showCLIRequest{
			ID:   id,
			Path: "/api/super/show/" + url.PathEscape(id) + buildQuery(wantScreenOnly && !treatSourceFullAsFull, *full || treatSourceFullAsFull),
		})
	}
	return reqs, nil
}

func parseShow(args []string) (string, error) {
	reqs, err := parseShowTargets(args, nil)
	if err != nil {
		return "", err
	}
	if len(reqs) != 1 {
		return "", errors.New(showUsageLine)
	}
	return reqs[0].Path, nil
}

func runShowCLI(args []string, call cliAPICaller, out, errOut io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	reqs, err := parseShowTargetsWithOutputs(args, out, errOut)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(reqs) == 1 {
		b, err := call("GET", reqs[0].Path, nil)
		if err == nil {
			_, _ = out.Write(b)
		}
		return err
	}

	type showBatchResult struct {
		body []byte
		err  error
	}
	results := make([]showBatchResult, len(reqs))
	sem := make(chan struct{}, min(len(reqs), 8))
	var wg sync.WaitGroup
	for i, req := range reqs {
		wg.Add(1)
		go func(idx int, r showCLIRequest) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			b, callErr := call("GET", r.Path, nil)
			results[idx] = showBatchResult{body: b, err: callErr}
		}(i, req)
	}
	wg.Wait()

	var failed []string
	for i, req := range reqs {
		if i > 0 {
			fmt.Fprintln(out)
		}
		fmt.Fprintf(out, "=== %s ===\n", req.ID)
		if results[i].err != nil {
			fmt.Fprintf(out, "error: %s\n", results[i].err.Error())
			failed = append(failed, req.ID)
			continue
		}
		_, _ = out.Write(results[i].body)
		if len(results[i].body) > 0 && results[i].body[len(results[i].body)-1] != '\n' {
			fmt.Fprintln(out)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d show lookups failed (%s)", len(failed), len(reqs), strings.Join(failed, ", "))
	}
	return nil
}

func cliShow(args []string) error {
	return runShowCLI(args, cliCall, os.Stdout, os.Stderr)
}

const listUsageLine = "usage: collie list [--active | --all] [--limit N | -n N]"

func parseListPath(args []string, helpOut, errOut io.Writer) (string, error) {
	fs := newCLIFlagSet("list", helpOut, errOut, listUsageLine)
	active := fs.Bool("active", false, "show only active (non-ended, non-stopped, non-hibernating) workers")
	all := fs.Bool("all", false, "show all workers including ended workers older than 24h")
	var limit int
	fs.IntVar(&limit, "limit", 0, "max items to show per section (workers, threads, timers)")
	fs.IntVar(&limit, "n", 0, "shorthand for --limit")
	reordered := reorderKnownFlagsFirst(
		args,
		map[string]bool{"limit": true, "n": true},
		map[string]bool{"active": true, "all": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return "", err
	}
	if fs.NArg() > 0 {
		return "", errors.New(listUsageLine)
	}
	if *active && *all {
		return "", errors.New("--active and --all are mutually exclusive")
	}
	limitSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "limit" || f.Name == "n" {
			limitSet = true
		}
	})
	if limitSet && limit <= 0 {
		return "", errors.New("--limit must be a positive integer")
	}
	q := url.Values{}
	if *active {
		q.Set("active", "1")
	}
	if *all {
		q.Set("all", "1")
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if encoded := q.Encode(); encoded != "" {
		return "/api/super/list?" + encoded, nil
	}
	return "/api/super/list", nil
}

func runListCLI(args []string, call cliAPICaller, out, errOut io.Writer) error {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	path, err := parseListPath(args, out, errOut)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := call("GET", path, nil)
	if err == nil {
		_, _ = out.Write(b)
	}
	return err
}

func cliList(args []string) error {
	return runListCLI(args, cliCall, os.Stdout, os.Stderr)
}

const (
	defaultCLISearchLimit    = 10
	cliSearchSnippetMaxRunes = 120
	cliSearchMetaMaxRunes    = 32
	searchUsageLine          = "usage: collie search [--scope all|chat|worker|topic|memory|file] [--limit N] [--thread ID] [--cursor C] [--json] <query>"
)

type searchCLIOpts struct {
	Path   string
	Query  string
	Scope  string
	Thread string
	Limit  int
	Cursor string
	JSON   bool
}

func normalizeCLISearchScope(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case searchScopeAll, searchScopeChat, searchScopeWorker, searchScopeTopic, searchScopeMemory, searchScopeFile:
		return strings.ToLower(strings.TrimSpace(raw)), true
	default:
		return "", false
	}
}

func parseSearch(args []string) (searchCLIOpts, error) {
	fs := newCLIFlagSet("search", os.Stdout, os.Stderr, searchUsageLine)
	scopeFlag := fs.String("scope", searchScopeAll, "search scope: all | chat | worker | topic | memory | file (defaults to chat when --thread is set)")
	limitFlag := fs.Int("limit", defaultCLISearchLimit, fmt.Sprintf("max results to return (1-%d)", maxSearchLimit))
	threadFlag := fs.String("thread", "", "filter chat results to a specific thread id (e.g. chat:main)")
	cursorFlag := fs.String("cursor", "", "pagination cursor from a previous search")
	jsonFlag := fs.Bool("json", false, "output raw JSON response")
	reordered := reorderKnownFlagsFirst(
		args,
		map[string]bool{"scope": true, "limit": true, "thread": true, "cursor": true},
		map[string]bool{"json": true, "h": true, "help": true},
	)
	if err := fs.Parse(reordered); err != nil {
		return searchCLIOpts{}, err
	}
	scopeSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "scope" {
			scopeSet = true
		}
	})
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" {
		return searchCLIOpts{}, fmt.Errorf("%s", searchUsageLine)
	}
	if *limitFlag < 1 || *limitFlag > maxSearchLimit {
		return searchCLIOpts{}, fmt.Errorf("--limit must be between 1 and %d", maxSearchLimit)
	}
	thread := strings.TrimSpace(*threadFlag)
	scope := searchScopeAll
	if scopeSet {
		norm, ok := normalizeCLISearchScope(*scopeFlag)
		if !ok {
			return searchCLIOpts{}, fmt.Errorf("invalid --scope %q (supported: all | chat | worker | topic | memory | file)", *scopeFlag)
		}
		scope = norm
	} else if thread != "" {
		// Backend SearchScoped applies thread filtering only to scope=chat.
		scope = searchScopeChat
	}
	cursor := strings.TrimSpace(*cursorFlag)

	q := url.Values{}
	q.Set("q", query)
	q.Set("scope", scope)
	q.Set("limit", strconv.Itoa(*limitFlag))
	if thread != "" {
		q.Set("thread", thread)
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return searchCLIOpts{
		Path:   "/api/super/search?" + q.Encode(),
		Query:  query,
		Scope:  scope,
		Thread: thread,
		Limit:  *limitFlag,
		Cursor: cursor,
		JSON:   *jsonFlag,
	}, nil
}

func formatSearchHit(idx int, h SearchHit) string {
	kind := strings.ToLower(strings.TrimSpace(h.Kind))
	if kind == "" {
		kind = searchKindEntry
	}
	ts := "-"
	if !h.At.IsZero() {
		ts = h.At.Format("2006-01-02 15:04")
	}
	id := oneLine(h.ID)
	title := oneLine(h.Title)
	if id == "" {
		id = title
	}
	if id == "" {
		id = "-"
	}

	var meta []string
	switch kind {
	case searchKindEntry:
		if r := strings.TrimSpace(h.Role); r != "" {
			meta = append(meta, r)
		}
		if tp := clipWorkerSummaryRunes(oneLine(h.Topic), cliSearchMetaMaxRunes); tp != "" {
			meta = append(meta, tp)
		}
		if th := strings.TrimSpace(h.Thread); th != "" && th != mainThread {
			meta = append(meta, th)
		}
		if sl := clipWorkerSummaryRunes(oneLine(h.SourceLabel), cliSearchMetaMaxRunes); sl != "" {
			meta = append(meta, sl)
		}
	case searchKindWorker:
		if title != "" && !strings.EqualFold(title, id) {
			meta = append(meta, clipWorkerSummaryRunes(title, cliSearchMetaMaxRunes))
		}
		if st := searchRouteStatus(string(h.Route)); st != "" {
			meta = append(meta, st)
		}
		if th := strings.TrimSpace(h.Thread); th != "" && th != mainThread {
			meta = append(meta, th)
		}
	case searchKindTopic:
		if title != "" && title != id {
			meta = append(meta, clipWorkerSummaryRunes(title, cliSearchMetaMaxRunes))
		}
		if th := strings.TrimSpace(h.Thread); th != "" && th != id {
			meta = append(meta, th)
		}
	case searchKindFile:
		if th := strings.TrimSpace(h.Thread); th != "" && th != mainThread {
			meta = append(meta, th)
		}
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "%d. [%s] %s %s", idx, kind, ts, id)
	if len(meta) > 0 {
		sb.WriteString(" (")
		sb.WriteString(strings.Join(meta, " · "))
		sb.WriteString(")")
	}
	snip := oneLine(h.Snippet)
	if snip == "" && (kind == searchKindMemory || kind == searchKindDream) && title != "" && title != id {
		snip = title
	}
	if snip != "" && snip != id {
		sb.WriteString(" — ")
		sb.WriteString(clipWorkerSummaryRunes(snip, cliSearchSnippetMaxRunes))
	}
	return sb.String()
}

func formatSearchResult(res SearchResult, thread string) string {
	scope := strings.TrimSpace(res.Scope)
	if scope == "" {
		scope = searchScopeAll
	}
	ctx := "scope=" + scope
	if th := strings.TrimSpace(thread); th != "" {
		ctx += ", thread=" + th
	}
	if len(res.Results) == 0 {
		return fmt.Sprintf("No matches for %q (%s).\n", res.Query, ctx)
	}
	total := res.Total
	if total < len(res.Results) {
		total = len(res.Results)
	}
	noun := "matches"
	if total == 1 {
		noun = "match"
	}
	var sb strings.Builder
	if len(res.Results) < total {
		fmt.Fprintf(&sb, "Found %d %s (showing %d, %s):\n", total, noun, len(res.Results), ctx)
	} else {
		fmt.Fprintf(&sb, "Found %d %s (%s):\n", total, noun, ctx)
	}
	for i, h := range res.Results {
		sb.WriteString(formatSearchHit(i+1, h))
		sb.WriteByte('\n')
	}
	if res.HasMore {
		if cur := strings.TrimSpace(res.NextCursor); cur != "" {
			fmt.Fprintf(&sb, "... more results available (use --cursor %s)\n", cur)
		} else {
			sb.WriteString("... more results available\n")
		}
	}
	return sb.String()
}

func runSearchCLI(args []string, call func(method, path string, body any) ([]byte, error), out io.Writer) error {
	opts, err := parseSearch(args)
	if err == flag.ErrHelp {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := call("GET", opts.Path, nil)
	if err != nil {
		return err
	}
	if opts.JSON {
		if _, err := out.Write(b); err != nil {
			return err
		}
		if len(b) == 0 || b[len(b)-1] != '\n' {
			_, err = out.Write([]byte{'\n'})
			return err
		}
		return nil
	}
	var res SearchResult
	if err := json.Unmarshal(b, &res); err != nil {
		return fmt.Errorf("decode search response: %w", err)
	}
	if strings.TrimSpace(res.Query) == "" {
		res.Query = opts.Query
	}
	if strings.TrimSpace(res.Scope) == "" {
		res.Scope = opts.Scope
	}
	_, err = io.WriteString(out, formatSearchResult(res, opts.Thread))
	return err
}

func cliSearch(args []string) error {
	return runSearchCLI(args, cliCall, os.Stdout)
}
