package collie

import (
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const feishuHeaderTopicMaxRunes = 40

// feishuCardTaskMeta holds optional per-task header and footer metadata
// displayed on Feishu interactive cards when FeishuConfig.CardTaskMeta is true.
// Zero values indicate unavailable metrics and are omitted cleanly.
type feishuCardTaskMeta struct {
	Topic    string        // cleaned display topic preserving original casing
	Duration time.Duration // elapsed task duration (>0 to render)
	Turns    int           // conversation turns in this task/chain (>0 to render)
	Tokens   int           // aggregated task-scoped worker tokens (>0 to render)
}

type feishuLinkedWorkerSnap struct {
	Name      string
	Kind      string
	Machine   string
	PaneID    string
	Cwd       string
	Session   string
	CreatedAt time.Time
}

// resolveCardTaskMeta collects task metadata for e when cfg.CardTaskMeta is
// enabled. When the option is off (the default), it returns nil immediately
// with zero locking or disk I/O so default Feishu cards remain byte-for-byte
// identical.
func (f *FeishuAdapter) resolveCardTaskMeta(e *Entry, cfg FeishuConfig) *feishuCardTaskMeta {
	if !cfg.CardTaskMeta || e == nil {
		return nil
	}
	meta := &feishuCardTaskMeta{}
	if f == nil || f.sp == nil {
		meta.Topic = cleanTopic(e.Topic)
		return meta
	}

	sp := f.sp
	var (
		topicDisplay  string
		topicKey      string
		groupEntries  []*Entry
		linkedWorkers []feishuLinkedWorkerSnap
		routerAskedAt time.Time
	)

	sp.mu.Lock()
	routerAskedAt = sp.routerAskedAt
	thread := normalizeThreadID(e.Thread)

	// Build a lookup table of entries in memory plus e itself.
	byID := make(map[string]*Entry, len(sp.st.Entries)+1)
	for _, x := range sp.st.Entries {
		if x != nil && x.ID != "" {
			byID[x.ID] = x
		}
	}
	if e.ID != "" {
		if _, exists := byID[e.ID]; !exists {
			byID[e.ID] = e
		}
	}

	// lookupEntry resolves from memory first, then SQLite history (read-only).
	lookupEntry := func(id string) *Entry {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil
		}
		if x := byID[id]; x != nil {
			return x
		}
		if x := sp.findEntryLocked(id); x != nil {
			byID[id] = x
			return x
		}
		return nil
	}

	// 1. Resolve display topic (preserving original casing):
	//    e.Topic -> quoted/ref worker Topic -> Re.Entry ancestor chain -> origin chain / origin worker.
	resolveDisplayTopic := func(start *Entry) string {
		cur := start
		seen := map[string]bool{}
		for step := 0; step < 64 && cur != nil; step++ {
			if cur.ID != "" {
				if seen[cur.ID] {
					break
				}
				seen[cur.ID] = true
			}
			if tp := cleanTopic(cur.Topic); tp != "" {
				return tp
			}
			if cur.Re != nil && cur.Re.Worker != "" {
				if w := sp.st.Workers[cur.Re.Worker]; w != nil {
					if tp := cleanTopic(w.Topic); tp != "" {
						return tp
					}
				}
			}
			if cur.Ref != "" {
				if w := sp.st.Workers[cur.Ref]; w != nil {
					if tp := cleanTopic(w.Topic); tp != "" {
						return tp
					}
				}
			}
			if cur.Re == nil || cur.Re.Entry == "" {
				break
			}
			cur = lookupEntry(cur.Re.Entry)
		}
		return ""
	}

	topicDisplay = resolveDisplayTopic(e)
	if topicDisplay == "" {
		for _, oid := range e.feishuOriginChain {
			if orig := lookupEntry(oid); orig != nil {
				if tp := resolveDisplayTopic(orig); tp != "" {
					topicDisplay = tp
					break
				}
			}
		}
	}
	if topicDisplay == "" && e.ID != "" {
		for _, w := range sp.st.Workers {
			if w != nil && w.OriginEntry == e.ID {
				if tp := cleanTopic(w.Topic); tp != "" {
					topicDisplay = tp
					break
				}
			}
		}
	}
	topicKey = normalizeTopicKey(topicDisplay)

	// 2. Collect entries belonging to the same task / conversation chain.
	inGroup := map[string]bool{}
	addGroupEntry := func(x *Entry) {
		if x == nil || (x.Role != "user" && x.Role != "collie") {
			return
		}
		if x.ID != "" {
			if inGroup[x.ID] {
				return
			}
			inGroup[x.ID] = true
		}
		groupEntries = append(groupEntries, x)
	}

	// Collect direct Re.Entry ancestors (even if trimmed from memory into DB)
	// so start timestamps stay accurate on long-lived topics/chains.
	var ancestors []*Entry
	{
		cur := e
		seen := map[string]bool{}
		for step := 0; step < 64 && cur != nil; step++ {
			if cur.ID != "" {
				if seen[cur.ID] {
					break
				}
				seen[cur.ID] = true
			}
			ancestors = append(ancestors, cur)
			if cur.Re == nil || cur.Re.Entry == "" {
				break
			}
			cur = lookupEntry(cur.Re.Entry)
		}
	}

	if topicKey != "" {
		for _, x := range sp.st.Entries {
			if x == nil || normalizeThreadID(x.Thread) != thread || (x.Role != "user" && x.Role != "collie") {
				continue
			}
			xTopic := effectiveEntryTopicInMap(x, byID, sp.st.Workers)
			if xTopic == "" && x.Ref != "" {
				if w := sp.st.Workers[x.Ref]; w != nil {
					xTopic = normalizeTopicKey(w.Topic)
				}
			}
			if xTopic == topicKey {
				addGroupEntry(x)
			}
		}
		for _, anc := range ancestors {
			ancTopic := effectiveEntryTopicInMap(anc, byID, sp.st.Workers)
			if ancTopic == "" || ancTopic == topicKey {
				addGroupEntry(anc)
			}
		}
		addGroupEntry(e)
	} else if e.Re != nil && (e.Re.Entry != "" || e.Re.Worker != "") {
		// Untagged reply chain: group entries that share the same chain root.
		chainRootID := func(x *Entry) string {
			cur := x
			seen := map[string]bool{}
			rootID := ""
			for step := 0; step < 64 && cur != nil; step++ {
				if cur.ID != "" {
					if seen[cur.ID] {
						break
					}
					seen[cur.ID] = true
					rootID = cur.ID
				}
				if cur.Re == nil || cur.Re.Entry == "" {
					break
				}
				next := lookupEntry(cur.Re.Entry)
				if next == nil {
					rootID = cur.Re.Entry
					break
				}
				cur = next
			}
			return rootID
		}
		rootID := chainRootID(e)
		for _, anc := range ancestors {
			addGroupEntry(anc)
		}
		if rootID != "" {
			for _, x := range sp.st.Entries {
				if x == nil || normalizeThreadID(x.Thread) != thread || (x.Role != "user" && x.Role != "collie") {
					continue
				}
				if x.ID == rootID || (x.Re != nil && x.Re.Entry != "" && chainRootID(x) == rootID) {
					addGroupEntry(x)
				}
			}
		}
		addGroupEntry(e)
	}

	// 3. Collect unique workers linked to this entry, topic, or reply chain.
	workerSeen := map[string]bool{}
	addWorker := func(w *Worker) {
		if w == nil || w.Name == "" || workerSeen[w.Name] {
			return
		}
		workerSeen[w.Name] = true
		linkedWorkers = append(linkedWorkers, feishuLinkedWorkerSnap{
			Name:      w.Name,
			Kind:      w.Kind,
			Machine:   w.Machine,
			PaneID:    w.PaneID,
			Cwd:       w.Cwd,
			Session:   w.Session,
			CreatedAt: w.CreatedAt,
		})
	}
	addWorkerByName := func(name string) {
		if name = strings.TrimSpace(name); name != "" {
			addWorker(sp.st.Workers[name])
		}
	}

	if e.Re != nil && e.Re.Worker != "" {
		addWorkerByName(e.Re.Worker)
	}
	if e.Ref != "" {
		addWorkerByName(e.Ref)
	}
	for _, x := range groupEntries {
		if x.Re != nil && x.Re.Worker != "" {
			addWorkerByName(x.Re.Worker)
		}
		if x.Ref != "" {
			addWorkerByName(x.Ref)
		}
	}
	originIDs := map[string]bool{}
	if e.ID != "" {
		originIDs[e.ID] = true
	}
	for _, x := range groupEntries {
		if x.ID != "" {
			originIDs[x.ID] = true
		}
	}
	for _, oid := range e.feishuOriginChain {
		if oid != "" {
			originIDs[oid] = true
		}
	}
	for _, w := range sp.st.Workers {
		if w == nil {
			continue
		}
		if topicKey != "" && normalizeTopicKey(w.Topic) == topicKey {
			addWorker(w)
			continue
		}
		if w.OriginEntry != "" && originIDs[w.OriginEntry] {
			addWorker(w)
		}
	}
	sp.mu.Unlock()

	meta.Topic = topicDisplay

	// 4. Compute conversation turns (Collie replies in a named topic or
	//    multi-entry reply chain; omitted for isolated standalone messages).
	if topicKey != "" || len(groupEntries) >= 2 {
		turns := 0
		for _, x := range groupEntries {
			if x.Role == "collie" {
				turns++
			}
		}
		if turns > 0 {
			meta.Turns = turns
		}
	}

	// 5. Compute elapsed task duration from earliest task timestamp to e.At.
	endAt := e.At
	if endAt.IsZero() {
		endAt = time.Now()
	}
	var startAt time.Time
	considerStart := func(t time.Time) {
		if t.IsZero() || t.After(endAt) {
			return
		}
		if startAt.IsZero() || t.Before(startAt) {
			startAt = t
		}
	}
	for _, x := range groupEntries {
		considerStart(x.At)
	}
	for _, w := range linkedWorkers {
		considerStart(w.CreatedAt)
	}
	if (startAt.IsZero() || startAt.Equal(endAt)) && !routerAskedAt.IsZero() && !routerAskedAt.After(endAt) && endAt.Sub(routerAskedAt) < 24*time.Hour {
		considerStart(routerAskedAt)
	}
	if !startAt.IsZero() {
		if d := endAt.Sub(startAt); d >= time.Second {
			meta.Duration = d
		}
	}

	// 6. Aggregate task-scoped token usage from linked local workers' transcripts.
	//    Remote workers (Machine != "") and pure-router turns without linked
	//    workers are skipped cleanly instead of guessing or leaking whole-session
	//    router context size.
	if len(linkedWorkers) > 0 {
		seenPaths := map[string]bool{}
		totalTokens := 0
		for _, w := range linkedWorkers {
			if w.Machine != "" {
				continue
			}
			path, format := resolveWorkerTranscriptForMeta(sp, w)
			if path == "" || seenPaths[path] {
				continue
			}
			seenPaths[path] = true
			if n := sessionTokenUsage(path, format); n > 0 {
				totalTokens += n
			}
		}
		if totalTokens > 0 {
			meta.Tokens = totalTokens
		}
	}

	return meta
}

// resolveWorkerTranscriptForMeta locates a local worker's transcript path and
// canonical format without ever falling back to fuzzy directory guessing.
func resolveWorkerTranscriptForMeta(sp *Super, w feishuLinkedWorkerSnap) (path, format string) {
	if sp == nil {
		return "", ""
	}
	// Fast path: already cached in sp.transcripts by worker name.
	if w.Name != "" {
		prefix := w.Name + "|"
		sp.transcriptsMu.Lock()
		for k, tr := range sp.transcripts {
			if tr != nil && tr.path != "" && strings.HasPrefix(k, prefix) {
				path, format = tr.path, tr.format
				break
			}
		}
		sp.transcriptsMu.Unlock()
		if path != "" {
			return path, format
		}
	}
	if sp.s == nil {
		return "", ""
	}
	kind := canonicalSessionKind(w.Kind)
	if w.Session != "" {
		if p, f := sp.s.findTranscriptByExplicitID(kind, w.Session); p != "" {
			return p, f
		}
		// Bridge / local ACP plugin transcripts live under ~/.collie/transcripts/<kind>/<session>.jsonl.
		if kind != "" && !strings.ContainsAny(w.Session, "/*?[") {
			p := filepath.Join(sp.s.bridgeTranscriptDir(kind), w.Session+".jsonl")
			if isFile(p) {
				fmtName := kind
				if !isBridgeKind(kind) {
					fmtName = "acp"
				}
				return p, fmtName
			}
		}
	}
	if w.PaneID != "" && kind != "" && kind != "claude" && kind != "codex" && kind != "agy" {
		dir := sp.s.bridgeTranscriptDir(kind)
		local, _ := split(w.PaneID)
		if meta, ok := readACPPaneMeta(dir, local); ok {
			fmtName := kind
			if !isBridgeKind(kind) {
				fmtName = "acp"
			}
			if meta.Path != "" && isFile(meta.Path) {
				return meta.Path, fmtName
			}
			if meta.SessionID != "" {
				p := filepath.Join(dir, meta.SessionID+".jsonl")
				if isFile(p) {
					return p, fmtName
				}
			}
		}
	}
	return "", ""
}

func clipFeishuHeaderTopic(s string, maxRunes int) string {
	s = strings.TrimSpace(sanitizeFeishuCardText(cleanTopic(s)))
	if s == "" || maxRunes <= 0 {
		return s
	}
	if len(s) <= maxRunes || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return strings.TrimRight(s[:i], " \t") + "…"
		}
		n++
	}
	return s
}

// formatFeishuCardTitle builds the card header title. When taskMeta is nil or
// carries no topic, defaultTitle is returned verbatim.
func formatFeishuCardTitle(defaultTitle, statusSuffix string, taskMeta *feishuCardTaskMeta) string {
	if taskMeta == nil {
		return defaultTitle
	}
	topic := clipFeishuHeaderTopic(taskMeta.Topic, feishuHeaderTopicMaxRunes)
	if topic == "" {
		return defaultTitle
	}
	if statusSuffix != "" {
		return topic + " · " + statusSuffix
	}
	return topic
}

// formatFeishuDuration renders an elapsed duration in a compact, readable form
// (e.g. "45s", "12m", "1h20m", "2d3h"). Durations below 1s return "".
func formatFeishuDuration(d time.Duration) string {
	if d < time.Second {
		return ""
	}
	totalSec := int64(d / time.Second)
	if totalSec < 60 {
		return fmt.Sprintf("%ds", totalSec)
	}
	totalMin := totalSec / 60
	if totalMin < 60 {
		return fmt.Sprintf("%dm", totalMin)
	}
	totalHours := totalMin / 60
	remMin := totalMin % 60
	if totalHours < 24 {
		if remMin > 0 {
			return fmt.Sprintf("%dh%dm", totalHours, remMin)
		}
		return fmt.Sprintf("%dh", totalHours)
	}
	days := totalHours / 24
	remHours := totalHours % 24
	if remHours > 0 {
		return fmt.Sprintf("%dd%dh", days, remHours)
	}
	return fmt.Sprintf("%dd", days)
}

// formatFeishuTokens renders a positive token count concisely
// (e.g. "850", "1.5k", "18.2k", "125k", "1.2M", "12M").
func formatFeishuTokens(n int) string {
	if n <= 0 {
		return ""
	}
	if n >= 999_500 {
		v := float64(n) / 1_000_000
		if v >= 10 {
			return fmt.Sprintf("%dM", int(math.Round(v)))
		}
		return strings.TrimSuffix(fmt.Sprintf("%.1f", math.Round(v*10)/10), ".0") + "M"
	}
	if n >= 1_000 {
		v := float64(n) / 1_000
		if v >= 100 {
			return fmt.Sprintf("%dk", int(math.Round(v)))
		}
		return strings.TrimSuffix(fmt.Sprintf("%.1f", math.Round(v*10)/10), ".0") + "k"
	}
	return fmt.Sprintf("%d", n)
}

// formatFeishuTaskMetaFooter joins available task metrics with " · ", omitting
// any missing/unavailable fields. Returns "" when no metric is available.
func formatFeishuTaskMetaFooter(meta *feishuCardTaskMeta) string {
	if meta == nil {
		return ""
	}
	var parts []string
	if dur := formatFeishuDuration(meta.Duration); dur != "" {
		parts = append(parts, "耗时 "+dur)
	}
	if meta.Turns > 0 {
		parts = append(parts, fmt.Sprintf("%d 轮", meta.Turns))
	}
	if tok := formatFeishuTokens(meta.Tokens); tok != "" {
		parts = append(parts, tok+" tokens")
	}
	return strings.Join(parts, " · ")
}

// appendFeishuCardFooter appends the task metadata footer when taskMeta has at
// least one metric, or falls back to the standard Collie homepage footer.
func appendFeishuCardFooter(els []any, taskMeta *feishuCardTaskMeta) []any {
	footer := formatFeishuTaskMetaFooter(taskMeta)
	if footer == "" {
		return appendLarkFooter(els)
	}
	return append(els,
		map[string]any{"tag": "hr"},
		map[string]any{
			"tag":       "markdown",
			"content":   "<font color='grey'>" + larkEscape(footer) + "</font>",
			"text_size": "notation",
		},
	)
}

var (
	feishuMetaDurPartRe   = regexp.MustCompile(`^耗时 \d+(?:s|m|h(?:\d+m)?|d(?:\d+h)?)$`)
	feishuMetaTurnsPartRe = regexp.MustCompile(`^\d+ 轮$`)
	feishuMetaTokPartRe   = regexp.MustCompile(`^\d+(?:\.\d)?[kM]? tokens$`)
)

// isFeishuTaskMetaFooterLine recognizes Collie's task metadata footer (either
// raw Card 2.0 markdown or Feishu's downgraded plain-text quote form) so
// quoting a Collie card never leaks its footer into the quoted body.
func isFeishuTaskMetaFooterLine(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	wrapped := false
	if strings.HasPrefix(s, "<font color='grey'>") && strings.HasSuffix(s, "</font>") {
		s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, "<font color='grey'>"), "</font>"))
		wrapped = true
	}
	if s == "" {
		return false
	}
	parts := strings.Split(s, " · ")
	if len(parts) == 0 || len(parts) > 3 {
		return false
	}
	hasDistinctive := wrapped
	for _, p := range parts {
		p = strings.TrimSpace(p)
		switch {
		case feishuMetaDurPartRe.MatchString(p), feishuMetaTokPartRe.MatchString(p):
			hasDistinctive = true
		case feishuMetaTurnsPartRe.MatchString(p):
			// Plain "4 轮" alone without grey font wrapper could be user prose;
			// require either the grey font wrapper or another metric part.
		default:
			return false
		}
	}
	return hasDistinctive
}
