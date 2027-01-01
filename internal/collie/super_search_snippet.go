package collie

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// cleanSearchText turns raw Markdown entry text into clean single-line plain text
// while stripping OS paperclip emojis, local .collie/uploads/ paths, hub pick
// hints, and verbose machine trigger prefixes (when !includeURLs), while keeping
// code bodies, numbers, filenames, and (when includeURLs is set) link URLs and
// quick-reply options searchable.
func cleanSearchText(e *Entry, includeURLs bool) string {
	t := e.Text
	hadImageTok := strings.Contains(strings.ToLower(t), "[image:")
	if e.Role == "user" {
		body, paths := extractSearchUserAttachments(t)
		if body == "" && len(paths) == 0 && len(e.Files) > 0 {
			paths = append(paths, e.Files...)
		}
		var attNames []string
		seenAtt := map[string]bool{}
		addAtt := func(name string) {
			if name == "" || seenAtt[name] {
				return
			}
			seenAtt[name] = true
			attNames = append(attNames, name)
		}
		for _, p := range paths {
			if includeURLs {
				addAtt(cleanSearchAttachName(p, false))
				addAtt(cleanSearchAttachName(p, true))
			} else {
				addAtt(cleanSearchAttachName(p, true))
			}
		}
		body = scrubSearchUploadPaths(body, !includeURLs)
		if !includeURLs {
			body = stripSearchMetaPrefixes(body, len(attNames) > 0)
		}
		if len(attNames) > 0 {
			attText := "附件：" + strings.Join(attNames, "、")
			if body != "" {
				t = strings.TrimSpace(body) + " " + attText
			} else {
				t = attText
			}
		} else {
			t = body
		}
	} else {
		t = scrubSearchUploadPaths(t, !includeURLs)
	}
	t = searchCodeFenceRe.ReplaceAllString(t, " $1 ")
	if !includeURLs {
		t = pendingImgRe.ReplaceAllString(t, " ")
		t = pendingLinkRe.ReplaceAllString(t, "$1")
	} else {
		t = searchLinkKeepURLRe.ReplaceAllString(t, "$1 ($2)")
	}
	var parts []string
	for _, l := range strings.Split(t, "\n") {
		l = searchQuoteLeadRe.ReplaceAllString(l, "")
		l = searchBulletRe.ReplaceAllString(l, "")
		l = strings.TrimSpace(mdMarks.Replace(l))
		if l != "" {
			parts = append(parts, l)
		}
	}
	if includeURLs && len(e.Options) > 0 {
		parts = append(parts, strings.Join(e.Options, " / "))
	}
	if includeURLs {
		if sl := cleanSourceLabel(e.SourceLabel); sl != "" {
			parts = append(parts, sl)
		}
	}
	out := scrubSearchUploadPaths(oneLine(strings.Join(parts, " ")), !includeURLs)
	if out == "" {
		if e.Role == "user" && hadImageTok {
			return "图片消息"
		}
		out = scrubSearchUploadPaths(oneLine(t), !includeURLs)
	}
	return out
}

func scrubSearchReplyPaths(s string) string {
	s = scrubSearchUploadPaths(s, true)
	if s == "" {
		return ""
	}
	return searchReplyLocalPathRe.ReplaceAllStringFunc(s, func(match string) string {
		m := searchReplyLocalPathRe.FindStringSubmatch(match)
		if len(m) != 3 {
			return match
		}
		if name := cleanSearchAttachName(m[2], true); name != "" {
			return m[1] + name
		}
		return m[1]
	})
}

func cleanSearchReplyInline(raw string) string {
	s := searchReplyHTMLTagRe.ReplaceAllString(raw, " ")
	s = searchReplyMdImgRe.ReplaceAllString(s, " ")
	s = searchImageTokenRe.ReplaceAllString(s, " ")
	s = searchReplyStatusBadgeRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := searchReplyStatusBadgeRe.FindStringSubmatch(m)
		if len(sub) != 2 {
			return m
		}
		return strings.TrimSpace(sub[1])
	})
	if strings.Contains(s, "==") {
		s = replaceFeishuInlineMark(s)
	}
	s = pendingLinkRe.ReplaceAllString(s, "$1")
	s = searchReplyStripMarks.Replace(s)
	for pass := 0; pass < 2; pass++ {
		next := searchReplyItalicStarRe.ReplaceAllString(s, "$1$2$3")
		if next == s {
			break
		}
		s = next
	}
	s = searchReplyEscPunctRe.ReplaceAllString(s, "$1")
	s = scrubSearchReplyPaths(s)
	return oneLine(s)
}

func formatSearchReplyMetricsBlock(bodyLines []string) string {
	var items []string
	for _, rawLine := range bodyLines {
		line := strings.TrimSpace(rawLine)
		line = feishuMetricsBulletRe.ReplaceAllString(line, "")
		if line == "" || feishuMetricsSepRe.MatchString(line) {
			continue
		}
		var label, val string
		if strings.Contains(line, "|") {
			trimmed := strings.TrimPrefix(strings.TrimSuffix(line, "|"), "|")
			parts := splitUnescapedPipes(trimmed)
			if len(parts) < 2 {
				continue
			}
			label = strings.TrimRight(cleanSearchReplyInline(parts[0]), ":：")
			val = cleanSearchReplyInline(parts[1])
		} else if cm := feishuMetricsColonRe.FindStringSubmatch(line); cm != nil {
			label = strings.TrimRight(cleanSearchReplyInline(cm[1]), ":：")
			val = cleanSearchReplyInline(cm[2])
		} else {
			continue
		}
		if label != "" && val != "" {
			items = append(items, label+" "+val)
		}
		if len(items) >= 4 {
			break
		}
	}
	return strings.Join(items, " · ")
}

func formatSearchReplyStepsBlock(bodyLines []string) string {
	var items []string
	for _, rawLine := range bodyLines {
		line := strings.TrimSpace(rawLine)
		if line == "" || searchReplyHRRe.MatchString(line) {
			continue
		}
		line = searchReplyStepLeadRe.ReplaceAllString(line, "")
		var cells []string
		for _, p := range splitUnescapedPipes(line) {
			if c := cleanSearchReplyInline(p); c != "" {
				cells = append(cells, c)
			}
		}
		if len(cells) > 0 {
			items = append(items, strings.Join(cells, " "))
		}
		if len(items) >= 3 {
			break
		}
	}
	return strings.Join(items, " · ")
}

func formatSearchReplyCompareBlock(bodyLines []string) string {
	for _, rawLine := range bodyLines {
		line := strings.TrimSpace(rawLine)
		if line == "" || !strings.Contains(line, "|") || feishuMetricsSepRe.MatchString(line) {
			continue
		}
		trimmed := line
		if len(trimmed) >= 2 && strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") {
			trimmed = trimmed[1 : len(trimmed)-1]
		}
		parts := splitUnescapedPipes(trimmed)
		if len(parts) < 2 {
			continue
		}
		start := 0
		if len(parts) >= 3 {
			start = 1
		}
		var plans []string
		for _, p := range parts[start:] {
			if idx := strings.Index(p, "::"); idx >= 0 {
				p = p[:idx]
			}
			p = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(p), "*"))
			if c := cleanSearchReplyInline(p); c != "" {
				plans = append(plans, c)
			}
		}
		if len(plans) >= 2 {
			return strings.Join(plans, " vs ")
		}
	}
	return ""
}

// cleanSearchReplySnippet builds a compact 1-line plain-text summary of a
// Collie reply for Cmd+K recent-prompt rows, stripping Markdown/metrics/code
// fence noise, internal routing tags, and local filesystem paths.
func cleanSearchReplySnippet(e *Entry) string {
	if e == nil {
		return ""
	}
	t := strings.ReplaceAll(e.Text, "\r\n", "\n")
	if i := strings.Index(t, "\n\n[The human picked"); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimSpace(t)
	lines := strings.Split(t, "\n")
	var proseParts []string
	var codeFallback []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if m := searchReplyFenceOpenRe.FindStringSubmatch(line); len(m) == 3 {
			fenceCh := m[1][0]
			fenceLen := len(m[1])
			info := strings.TrimSpace(m[2])
			if !(fenceCh == '`' && strings.Contains(info, "`")) {
				var body []string
				j := i + 1
				for ; j < len(lines); j++ {
					trimmed := strings.TrimLeft(lines[j], " ")
					if len(lines[j])-len(trimmed) <= 3 {
						run := 0
						for run < len(trimmed) && trimmed[run] == fenceCh {
							run++
						}
						if run >= fenceLen && strings.TrimSpace(trimmed[run:]) == "" {
							break
						}
					}
					body = append(body, lines[j])
				}
				i = j
				tag, _ := parseFenceInfoTokens(info)
				switch tag {
				case "metrics":
					if s := formatSearchReplyMetricsBlock(body); s != "" {
						proseParts = append(proseParts, s)
					}
				case "steps":
					if s := formatSearchReplyStepsBlock(body); s != "" {
						proseParts = append(proseParts, s)
					}
				case "compare":
					if s := formatSearchReplyCompareBlock(body); s != "" {
						proseParts = append(proseParts, s)
					}
				case "svg", "mermaid", "html-card", "html":
					// Skip raw markup/diagram source in single-line previews.
				default:
					if len(codeFallback) < 2 {
						for _, bl := range body {
							if c := cleanSearchReplyInline(bl); c != "" {
								codeFallback = append(codeFallback, c)
								if len(codeFallback) >= 2 {
									break
								}
							}
						}
					}
				}
				continue
			}
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || searchReplyHRRe.MatchString(trimmed) || searchReplyTableSepRe.MatchString(trimmed) {
			continue
		}
		trimmed = searchReplyCalloutRe.ReplaceAllString(trimmed, "")
		if len(proseParts) == 0 {
			trimmed = stripSearchMetaPrefixes(trimmed, true)
		}
		if strings.HasPrefix(trimmed, "|") || strings.Count(trimmed, "|") >= 2 {
			inner := strings.TrimPrefix(strings.TrimSuffix(trimmed, "|"), "|")
			var cells []string
			for _, p := range splitUnescapedPipes(inner) {
				if c := cleanSearchReplyInline(p); c != "" {
					cells = append(cells, c)
				}
			}
			if len(cells) > 0 {
				proseParts = append(proseParts, strings.Join(cells, " · "))
			}
			continue
		}
		trimmed = searchReplyTaskListRe.ReplaceAllString(trimmed, "")
		trimmed = searchReplyListLeadRe.ReplaceAllString(trimmed, "")
		if c := cleanSearchReplyInline(trimmed); c != "" {
			if len(proseParts) == 0 {
				c = stripSearchMetaPrefixes(c, true)
			}
			if c != "" {
				proseParts = append(proseParts, c)
			}
		}
	}
	parts := proseParts
	if len(parts) == 0 {
		parts = codeFallback
	}
	out := oneLine(stripSearchMetaPrefixes(scrubSearchReplyPaths(strings.Join(parts, " ")), true))
	if out == "" && len(e.Files) > 0 {
		var names []string
		seen := map[string]bool{}
		for _, fp := range e.Files {
			if name := cleanSearchAttachName(fp, true); name != "" && !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			out = "附件：" + strings.Join(names, "、")
		}
	}
	if out == "" {
		return ""
	}
	return clipSearchReplyRunes(out, searchReplySnippetRunes)
}

func clipSearchReplyRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	rs := []rune(s)
	if len(rs) <= maxRunes {
		return s
	}
	return strings.TrimRight(string(rs[:maxRunes]), " \t") + "…"
}

func matchTermsSnippet(text string, terms [][]rune) (string, bool) {
	if text == "" {
		return "", false
	}
	orig := []rune(text)
	low := make([]rune, len(orig))
	for i, r := range orig {
		low[i] = unicode.ToLower(r)
	}
	firstIdx := -1
	for ti, tr := range terms {
		idx := runesIndexFold(low, tr)
		if idx < 0 {
			return "", false
		}
		if ti == 0 {
			firstIdx = idx
		}
	}
	if len(orig) <= searchSnippetRunes {
		return text, true
	}
	start := max(0, firstIdx-searchLeadRunes)
	end := start + searchSnippetRunes
	if end > len(orig) {
		end = len(orig)
		start = max(0, end-searchSnippetRunes)
	}
	if termEnd := firstIdx + len(terms[0]); termEnd > end && termEnd <= len(orig) {
		if len(terms[0]) >= searchSnippetRunes {
			start = firstIdx
			end = min(len(orig), firstIdx+searchSnippetRunes)
		} else {
			end = termEnd
			start = max(0, end-searchSnippetRunes)
		}
	}
	out := string(orig[start:end])
	if start > 0 {
		out = "…" + strings.TrimLeft(out, " ")
	}
	if end < len(orig) {
		out = strings.TrimRight(out, " ") + "…"
	}
	return out, true
}

// ---------------------------------------------------------------- recall

func formatShowAgo(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds ago", int(d/time.Second))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	}
	if d < 24*time.Hour {
		h := int(d / time.Hour)
		m := int((d % time.Hour) / time.Minute)
		if m > 0 {
			return fmt.Sprintf("%dh%dm ago", h, m)
		}
		return fmt.Sprintf("%dh ago", h)
	}
	days := int(d / (24 * time.Hour))
	h := int((d % (24 * time.Hour)) / time.Hour)
	if h > 0 {
		return fmt.Sprintf("%dd%dh ago", days, h)
	}
	return fmt.Sprintf("%dd ago", days)
}

func formatShowProgress(todo *TodoProgress) string {
	if todo == nil || todo.Total <= 0 {
		return ""
	}
	step := todo.Step
	if step <= 0 {
		step = todo.Done
	}
	if cur := strings.TrimSpace(firstLine(todo.Current)); cur != "" {
		return fmt.Sprintf("step %d/%d · %s", step, todo.Total, clip(cur, 90))
	}
	if todo.Done >= todo.Total {
		return fmt.Sprintf("step %d/%d (done)", todo.Total, todo.Total)
	}
	return fmt.Sprintf("step %d/%d", step, todo.Total)
}

func (sp *Super) workerShowSignals(w *Worker, isLocal bool, lastActive time.Time) (time.Time, *TodoProgress) {
	var todo *TodoProgress
	sess := w.Session
	localPane, machine := split(w.PaneID)
	if !w.Ended && localPane != "" {
		titles.Lock()
		if c := titles.by[machine]; c != nil && c.m != nil {
			if ps, ok := c.m[localPane]; ok {
				todo = cloneTodoProgress(ps.Todo)
				if sess == "" {
					sess = ps.Session
				}
			}
		}
		titles.Unlock()
	}
	if isLocal && sp.s != nil && w.Kind != "" && (sess != "" || (!w.Ended && localPane != "")) {
		txKind := sp.s.resolveTranscriptKind(w.Kind)
		var txPath, txFormat string
		if sess != "" {
			txPath, txFormat = sp.s.findTranscript(txKind, "id", sess, localPane, w.Cwd)
		} else {
			txPath, txFormat = sp.s.findTranscript(txKind, "", "", localPane, w.Cwd)
		}
		if txPath != "" {
			if mtime, ok := fileModTimeWithFull(txPath); ok && mtime.After(lastActive) {
				lastActive = mtime
			}
			if fresh := transcriptTodoProgress(txPath, txFormat); fresh != nil {
				todo = fresh
			}
		}
	}
	return lastActive, todo
}

func workerDisplayStatusText(w *Worker) string {
	if w == nil {
		return ""
	}
	if w.Ended && !w.Stopped && (w.Status == workerStatusIdle || w.Status == workerStatusDone) {
		return w.Status + " (hibernated)"
	}
	if w.Status == workerStatusGone && isWorkerAborted(w) {
		return "stopped"
	}
	return w.Status
}

// Show renders any object by id with links to related ids (chain of recall).
func (sp *Super) Show(id string) (string, bool) {
	return sp.show(id, true)
}

func (sp *Super) workerTopicForTrigger(t *Trigger) string {
	if sp == nil || t == nil {
		return ""
	}
	if !(t.Source == "worker" || (t.Source == "system" && t.From == "watchdog")) {
		return ""
	}
	name := strings.TrimSpace(workerTriggerName(t))
	if name == "" {
		return ""
	}
	sp.mu.Lock()
	var (
		hasWorker bool
		wc        Worker
		orig      *Entry
	)
	if sp.st != nil {
		if w := sp.st.Workers[name]; w != nil {
			hasWorker = true
			wc = Worker{
				ID:          w.ID,
				Name:        w.Name,
				Topic:       w.Topic,
				CreatedAt:   w.CreatedAt,
				OriginEntry: w.OriginEntry,
			}
			if wc.OriginEntry != "" {
				if e := sp.findEntryInMemLocked(wc.OriginEntry); e != nil {
					orig = cloneEntry(e)
				}
			}
		}
	}
	sp.mu.Unlock()
	if !hasWorker {
		return ""
	}
	if wc.OriginEntry != "" && orig == nil {
		orig = loadEntryByID(sp.readDB(), wc.OriginEntry)
	}
	entryLookup := func(id string) *Entry {
		if id == wc.OriginEntry {
			return orig
		}
		return nil
	}
	if !workerMatchesEvent(&wc, t.Meta[triggerMetaWorkerID], t.At, entryLookup) {
		return ""
	}
	if tp := cleanTopic(wc.Topic); tp != "" {
		return tp
	}
	if orig != nil {
		return cleanTopic(orig.Topic)
	}
	return ""
}

func (sp *Super) snapshotEntryMetaLocked(entryID string) (workers []string, memMatch, memOther map[string]bool) {
	if sp == nil || sp.st == nil || entryID == "" {
		return nil, nil, nil
	}
	for _, w := range sp.st.Workers {
		if w != nil && w.OriginEntry == entryID {
			workers = append(workers, w.Name)
		}
	}
	if len(workers) > 0 {
		sort.Strings(workers)
	}
	if len(sp.st.Triggers) > 0 {
		memMatch = make(map[string]bool)
		memOther = make(map[string]bool)
		for _, t := range sp.st.Triggers {
			if t == nil {
				continue
			}
			if t.Entry == entryID {
				memMatch[t.ID] = true
			} else {
				memOther[t.ID] = true
			}
		}
	}
	return workers, memMatch, memOther
}

func (sp *Super) show(id string, includeApprovalToken bool) (string, bool) {
	return sp.showWithOptions(id, includeApprovalToken, false)
}

const showFoldTaskMaxRunes = 240
const showFoldTaskMaxLines = 3

func formatFoldedWorkerTask(task, bin, workerName string) string {
	norm := strings.ReplaceAll(task, "\r\n", "\n")
	totalRunes := utf8.RuneCountInString(norm)
	lines := strings.Split(norm, "\n")
	totalLines := len(lines)
	if totalRunes <= showFoldTaskMaxRunes && totalLines <= showFoldTaskMaxLines {
		return task
	}
	preview := norm
	if totalLines > showFoldTaskMaxLines {
		preview = strings.Join(lines[:showFoldTaskMaxLines], "\n")
	}
	if utf8.RuneCountInString(preview) > showFoldTaskMaxRunes {
		preview = string([]rune(preview)[:showFoldTaskMaxRunes])
	}
	preview = strings.TrimRight(preview, " \t\n")
	return fmt.Sprintf("%s…\n(task folded: %d chars, %d lines — pass `%s show --full %s` for full text)", preview, totalRunes, totalLines, bin, workerName)
}
