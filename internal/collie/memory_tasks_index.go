package collie

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

func isTasksIndexName(name string) bool {
	return strings.EqualFold(filepath.Base(strings.TrimSpace(name)), tasksIndexFile)
}

var (
	taskInlineWorkerPtrRe = regexp.MustCompile(`(?i)\bworker:([A-Za-z0-9._-]+)`)
	taskInlineTimerPtrRe  = regexp.MustCompile(`(?i)\btimer:([A-Za-z0-9._-]+)`)
	taskTimerIDRe         = regexp.MustCompile(`^m\d+$`)
	taskPtrSplitRe        = regexp.MustCompile(`[,，、;/]+`)
	taskPtrParenRe        = regexp.MustCompile(`\s*[\(（][^\)）]*[\)）]`)
)

func clipTaskIndexCol(s string, maxRunes int) string {
	s = stripMarkdownInline(s)
	s = strings.ReplaceAll(s, "|", "/")
	s = oneLine(s)
	if s == "" || maxRunes <= 0 {
		return s
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	n := 0
	for i := range s {
		if n == maxRunes-1 {
			return strings.TrimRight(s[:i], " \t\r\n") + "…"
		}
		n++
	}
	return s
}

func isEmptyTaskPtrToken(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	switch low {
	case "", "-", "—", "none", "n/a", "na", "nil", "null", "无", "暂无", "待定", "tbd":
		return true
	}
	return false
}

func extractTaskPointers(raw string, explicitWorkers, explicitTimers []string, explicitThread string, knownWorkers []string, activeTimers []string) string {
	var ptrs []string
	seen := map[string]bool{}
	add := func(prefix, val string) {
		val = strings.TrimSpace(taskPtrParenRe.ReplaceAllString(val, ""))
		val = strings.Trim(val, "`'\"[]<> ")
		if isEmptyTaskPtrToken(val) {
			return
		}
		low := strings.ToLower(val)
		if prefix != "" && !strings.HasPrefix(low, prefix+":") {
			val = prefix + ":" + val
		}
		key := strings.ToLower(val)
		if seen[key] {
			return
		}
		seen[key] = true
		ptrs = append(ptrs, val)
	}
	parseFieldList := func(prefix string, vals []string) {
		for _, v := range vals {
			v = stripMarkdownInline(v)
			for _, part := range taskPtrSplitRe.Split(v, -1) {
				part = strings.TrimSpace(part)
				if isEmptyTaskPtrToken(part) {
					continue
				}
				// Take leading identifier token when prose follows (e.g. "w1 running").
				fields := strings.Fields(part)
				if len(fields) == 0 {
					continue
				}
				tok := strings.TrimRight(fields[0], ":：")
				if prefix == "timer" && len(fields) > 1 && !strings.HasPrefix(strings.ToLower(tok), "timer:") && !taskTimerIDRe.MatchString(tok) {
					// Keep short spec like "in 30m" / "daily 09:00" when no timer ID is given.
					tok = strings.Join(fields[:min(2, len(fields))], " ")
				}
				add(prefix, tok)
			}
		}
	}
	parseFieldList("worker", explicitWorkers)
	parseFieldList("timer", explicitTimers)
	for _, m := range taskInlineWorkerPtrRe.FindAllStringSubmatch(raw, -1) {
		if len(m) == 2 {
			add("worker", m[1])
		}
	}
	for _, m := range taskInlineTimerPtrRe.FindAllStringSubmatch(raw, -1) {
		if len(m) == 2 {
			add("timer", m[1])
		}
	}
	if len(knownWorkers) > 0 || len(activeTimers) > 0 {
		// Tokenize raw once with the zero-alloc word tokenizer instead of
		// scanning raw per worker and per timer.
		var workerWant, timerWant map[string]bool
		if len(knownWorkers) > 0 {
			workerWant = make(map[string]bool, len(knownWorkers))
			for _, wn := range knownWorkers {
				if wn != "" {
					workerWant[wn] = true
				}
			}
		}
		if len(activeTimers) > 0 {
			timerWant = make(map[string]bool, len(activeTimers))
			for _, tid := range activeTimers {
				if tid != "" {
					timerWant[tid] = true
				}
			}
		}
		var workerHit, timerHit map[string]bool
		forEachWordToken(raw, func(tok string) bool {
			if workerWant[tok] {
				if workerHit == nil {
					workerHit = make(map[string]bool)
				}
				workerHit[tok] = true
			}
			if timerWant[tok] {
				if timerHit == nil {
					timerHit = make(map[string]bool)
				}
				timerHit[tok] = true
			}
			return true
		})
		for _, wn := range knownWorkers {
			if wn != "" && workerHit[wn] {
				add("worker", wn)
			}
		}
		for _, tid := range activeTimers {
			if tid != "" && timerHit[tid] {
				add("timer", tid)
			}
		}
	}
	if len(ptrs) == 0 {
		th := strings.TrimSpace(stripMarkdownInline(explicitThread))
		if th != "" && th != mainThread && !isEmptyTaskPtrToken(th) {
			add("thread", th)
		}
	}
	if len(ptrs) == 0 {
		return "-"
	}
	return joinTaskPointers(ptrs, taskIndexPtrRunes)
}

// joinTaskPointers joins task pointers (worker:..., timer:..., thread:...) on
// whole-token boundaries up to maxRunes so individual worker names or timer
// IDs are never sliced in half; overflow is summarized cleanly as ", +N more".
func joinTaskPointers(ptrs []string, maxRunes int) string {
	clean := make([]string, 0, len(ptrs))
	for _, p := range ptrs {
		p = clipTaskIndexCol(p, 0)
		if p != "" {
			clean = append(clean, p)
		}
	}
	if len(clean) == 0 {
		return "-"
	}
	full := strings.Join(clean, ", ")
	if maxRunes <= 0 || utf8.RuneCountInString(full) <= maxRunes {
		return full
	}
	for keep := len(clean) - 1; keep >= 1; keep-- {
		cand := fmt.Sprintf("%s, +%d more", strings.Join(clean[:keep], ", "), len(clean)-keep)
		if utf8.RuneCountInString(cand) <= maxRunes {
			return cand
		}
	}
	if len(clean) == 1 {
		return clipTaskIndexCol(clean[0], maxRunes)
	}
	suffix := fmt.Sprintf(", +%d more", len(clean)-1)
	headBudget := maxRunes - utf8.RuneCountInString(suffix)
	if headBudget < 8 {
		return clipTaskIndexCol(full, maxRunes)
	}
	return clipTaskIndexCol(clean[0], headBudget) + suffix
}

type taskIndexRow struct {
	Slug     string
	Goal     string
	Pointers string
	Next     string
}

func parseTaskIndexRow(slug, raw string, knownWorkers, activeTimers []string) taskIndexRow {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	inFence := false
	var (
		h1Title         string
		goalVal         string
		nextVal         string
		statusVal       string
		firstUnchecked  string
		firstFallback   string
		explicitWorkers []string
		explicitTimers  []string
		explicitThread  string
		pendingField    string // "goal" | "next" | "status" | "worker" | "timer"
		sectionKind     string // "goal" | "next" | "status"
	)

	classifyKey := func(k string) string {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "goal", "目标", "summary", "摘要", "说明":
			return "goal"
		case "next", "next step", "next_step", "下一步", "待办", "blocked", "阻塞", "卡点":
			return "next"
		case "status", "状态", "进展", "当前进展", "进行中", "进度":
			return "status"
		case "worker", "workers", "agent", "agents", "工人":
			return "worker"
		case "timer", "timers", "定时器", "定时":
			return "timer"
		case "thread", "线程":
			return "thread"
		}
		return ""
	}

	assign := func(kind, val string) {
		val = stripMarkdownInline(val)
		if val == "" {
			return
		}
		switch kind {
		case "goal":
			if goalVal == "" {
				goalVal = val
			}
		case "next":
			if nextVal == "" {
				nextVal = val
			}
		case "status":
			if statusVal == "" {
				statusVal = val
			}
		case "worker":
			explicitWorkers = append(explicitWorkers, val)
		case "timer":
			explicitTimers = append(explicitTimers, val)
		case "thread":
			if explicitThread == "" {
				explicitThread = val
			}
		}
	}

	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || trimmed == "" || memRuleOnlyRe.MatchString(trimmed) {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			pendingField = ""
			h := stripMarkdownInline(strings.TrimLeft(trimmed, "# "))
			if strings.HasPrefix(trimmed, "# ") && h1Title == "" && h != "" {
				h1Title = h
			}
			sectionKind = classifyKey(h)
			continue
		}

		isIndented := strings.HasPrefix(l, "  ") || strings.HasPrefix(l, "\t")
		if isIndented && pendingField != "" {
			val := nbCheckPrefix.ReplaceAllString(trimmed, "")
			assign(pendingField, val)
			pendingField = ""
			continue
		}
		pendingField = ""

		isChecked := nbCheckedLine.MatchString(l)
		isUnchecked := strings.HasPrefix(trimmed, "- [ ]") || strings.HasPrefix(trimmed, "* [ ]") || strings.HasPrefix(trimmed, "+ [ ]")
		unbulleted := nbCheckPrefix.ReplaceAllString(trimmed, "")
		if m := nbFieldLineRe.FindStringSubmatch(unbulleted); len(m) == 3 {
			key, val := m[1], strings.TrimSpace(m[2])
			if kind := classifyKey(key); kind != "" {
				if val != "" {
					assign(kind, val)
				} else {
					pendingField = kind
				}
				continue
			}
			if isTaskMetaFieldKey(key) {
				continue
			}
		}

		clean := stripMarkdownInline(unbulleted)
		if clean == "" {
			continue
		}
		if sectionKind != "" {
			assign(sectionKind, clean)
			sectionKind = ""
		}
		if isUnchecked && !isChecked && firstUnchecked == "" {
			firstUnchecked = clean
		}
		if !isChecked && firstFallback == "" {
			firstFallback = clean
		}
	}

	goal := goalVal
	if goal == "" {
		goal = h1Title
	}
	if goal == "" {
		goal = firstFallback
	}
	if goal == "" {
		goal = slug
	}

	next := nextVal
	if next == "" {
		next = firstUnchecked
	}
	if next == "" {
		next = statusVal
	}
	if next == "" {
		next = "-"
	}

	return taskIndexRow{
		Slug:     clipTaskIndexCol(slug, 64),
		Goal:     clipTaskIndexCol(goal, taskIndexGoalRunes),
		Pointers: extractTaskPointers(raw, explicitWorkers, explicitTimers, explicitThread, knownWorkers, activeTimers),
		Next:     clipTaskIndexCol(next, taskIndexNextRunes),
	}
}

func (sp *Super) renderTasksIndexBody() string {
	tasksDir := filepath.Join(sp.memDir(), "tasks")
	names := sp.openTasks()

	var knownWorkers, activeTimers []string
	sp.mu.Lock()
	if sp.st != nil {
		for name, w := range sp.st.Workers {
			if w != nil && !w.Ended {
				knownWorkers = append(knownWorkers, name)
			}
		}
		for _, tm := range sp.st.Timers {
			if tm != nil && tm.Enabled && tm.ID != "" {
				activeTimers = append(activeTimers, tm.ID)
			}
		}
	}
	sp.mu.Unlock()
	sort.Strings(knownWorkers)
	sort.Strings(activeTimers)

	var b strings.Builder
	b.WriteString("# Open tasks index (written by the hub; open memory/tasks/<slug>.md on demand)\n")
	if len(names) == 0 {
		b.WriteString("\n(no open tasks)\n")
		return b.String()
	}
	b.WriteString("# Format: slug | Goal | Pointers | Next\n\n")
	for _, name := range names {
		slug := strings.TrimSuffix(name, ".md")
		rawBytes, err := os.ReadFile(filepath.Join(tasksDir, name))
		if err != nil {
			continue
		}
		row := parseTaskIndexRow(slug, string(rawBytes), knownWorkers, activeTimers)
		fmt.Fprintf(&b, "- %s | %s | %s | %s\n", row.Slug, row.Goal, row.Pointers, row.Next)
	}
	return b.String()
}

// writeTasksIndex atomically regenerates memory/tasks/index.md from open
// memory/tasks/<slug>.md files (skipping the write when content is unchanged so
// file mtime and HTTP ETags stay stable).
func (sp *Super) writeTasksIndex() {
	sp.writeTasksIndexInternal(true)
}

// refreshTasksIndex regenerates memory/tasks/index.md only when memory/tasks/
// already exists on disk, avoiding creating stray directories in bare unit tests.
func (sp *Super) refreshTasksIndex() {
	sp.writeTasksIndexInternal(false)
}

func (sp *Super) writeTasksIndexInternal(createDir bool) {
	if sp == nil {
		return
	}
	sp.taskIndexWriteMu.Lock()
	defer sp.taskIndexWriteMu.Unlock()
	sp.mu.Lock()
	dir := sp.dir
	sp.mu.Unlock()
	if dir == "" {
		return
	}
	tasksDir := filepath.Join(sp.memDir(), "tasks")
	if !createDir {
		if fi, err := os.Stat(tasksDir); err != nil || !fi.IsDir() {
			return
		}
	} else {
		if err := os.MkdirAll(tasksDir, 0o700); err != nil {
			return
		}
	}
	body := []byte(sp.renderTasksIndexBody())
	dst := filepath.Join(tasksDir, tasksIndexFile)
	if existing, err := os.ReadFile(dst); err == nil && bytes.Equal(existing, body) {
		return
	}
	tmp, err := os.CreateTemp(tasksDir, "index-*.tmp")
	if err != nil {
		_ = os.WriteFile(dst, body, 0o600)
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		_ = os.WriteFile(dst, body, 0o600)
	}
}

// openTasks lists memory/tasks/*.md (excluding hub-maintained index.md and done/).
func (sp *Super) openTasks() []string {
	m, _ := filepath.Glob(filepath.Join(sp.memDir(), "tasks", "*.md"))
	out := []string{}
	for _, p := range m {
		base := filepath.Base(p)
		if isTasksIndexName(base) {
			continue
		}
		out = append(out, base)
	}
	sort.Strings(out)
	return out
}
