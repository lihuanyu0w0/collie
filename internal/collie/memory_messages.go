package collie

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type closedTopicFilter struct {
	closed        map[string]string
	activeWorkers map[string]bool
	waitingTimers map[string]WaitingTimerView
	liveMaxN      map[string]int64
}

// buildClosedTopicFilterLocked builds the exact closed/revived topic predicate
// aligned with topic_ops.go (listTopics / Web Notebook / topic ls --live).
// Caller holds sp.mu.
func (sp *Super) buildClosedTopicFilterLocked() closedTopicFilter {
	f := closedTopicFilter{}
	if sp == nil || sp.st == nil || len(sp.st.ClosedTopics) == 0 {
		return f
	}
	f.closed = normalizeClosedTopics(sp.st.ClosedTopics)
	if len(f.closed) == 0 {
		return f
	}
	f.activeWorkers = map[string]bool{}
	for _, w := range sp.st.Workers {
		if w != nil && !w.Ended && !w.Stopped && !w.Hibernating && !sp.isTopicWarmGraceExemptWorkerLocked(w) {
			if tk := cleanClosedTopicKey(w.Topic); tk != "" {
				f.activeWorkers[tk] = true
			}
		}
	}
	f.waitingTimers = activeWaitingTimersByTopic(sp.st)
	f.liveMaxN = map[string]int64{}
	for _, e := range sp.st.Entries {
		if e != nil && (e.Role == "user" || e.Role == "collie") {
			if tk := cleanClosedTopicKey(e.Topic); tk != "" {
				if n := idNum(e.ID); n > f.liveMaxN[tk] {
					f.liveMaxN[tk] = n
				}
			}
		}
	}
	return f
}

func (f closedTopicFilter) isClosed(topic string) bool {
	if len(f.closed) == 0 {
		return false
	}
	tk := cleanClosedTopicKey(topic)
	if tk == "" {
		return false
	}
	archivedID, ok := f.closed[tk]
	if !ok {
		return false
	}
	if f.activeWorkers[tk] || f.waitingTimers[tk].Topic != "" {
		return false
	}
	if archivedID != "" && f.liveMaxN[tk] > idNum(archivedID) {
		return false
	}
	return true
}

type activeTopicItem struct {
	topic      string
	at         time.Time
	seq        int
	msgCount   int
	hasLiveWkr bool
}

func (it *activeTopicItem) isMainline() bool {
	return it.hasLiveWkr || it.msgCount >= recentTopicMainlineMinMsgs
}

// recentActiveTopicsLocked collects up to recentTopicsMax deduplicated topic
// names active within recentTopicsWindow (from recent entries and workers,
// plus any currently live workers). When more than recentTopicsMax topics exist
// in the 24h window, ongoing mainline topics (>=3 messages in 24h or a live
// worker) are retained ahead of 1-2 message one-offs, bounded by
// recentTopicsMaxBytes, and the selected topics are ordered newest-first.
func (sp *Super) recentActiveTopicsLocked(now time.Time) []string {
	return sp.recentActiveTopics(now, true)
}

func (sp *Super) recentActiveTopics(now time.Time, locked bool) []string {
	if sp == nil {
		return nil
	}
	if !locked {
		sp.mu.Lock()
	}
	if sp.st == nil {
		if !locked {
			sp.mu.Unlock()
		}
		return nil
	}
	cutoff := now.Add(-recentTopicsWindow)
	closedFilter := sp.buildClosedTopicFilterLocked()
	seen := map[string]*activeTopicItem{}
	record := func(raw string, at time.Time, seq int, isMsg bool, liveWorker bool) {
		tp := cleanTopic(raw)
		if tp == "" || closedFilter.isClosed(tp) {
			return
		}
		key := normalizeTopicKey(tp)
		if cur, ok := seen[key]; ok {
			if isMsg {
				cur.msgCount++
			}
			if liveWorker {
				cur.hasLiveWkr = true
			}
			if at.After(cur.at) || (at.Equal(cur.at) && seq > cur.seq) {
				cur.at = at
				cur.seq = seq
				cur.topic = tp
			}
			return
		}
		cnt := 0
		if isMsg {
			cnt = 1
		}
		seen[key] = &activeTopicItem{
			topic:      tp,
			at:         at,
			seq:        seq,
			msgCount:   cnt,
			hasLiveWkr: liveWorker,
		}
	}

	seenEntryIDs := make(map[string]struct{}, len(sp.st.Entries))
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil {
			continue
		}
		if e.ID != "" {
			seenEntryIDs[e.ID] = struct{}{}
		}
		if e.Topic == "" || e.At.IsZero() || e.At.Before(cutoff) {
			continue
		}
		record(e.Topic, e.At, i, e.Role == "user" || e.Role == "collie", false)
	}
	var tailDB *sql.DB
	if rdb := sp.readDB(); rdb != nil && len(sp.st.Entries) >= 600 {
		if oldest := sp.st.Entries[0]; oldest != nil && !oldest.At.IsZero() && !oldest.At.Before(cutoff) {
			tailDB = rdb
		}
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Topic == "" {
			continue
		}
		ts := w.CreatedAt
		if w.ReportAt.After(ts) {
			ts = w.ReportAt
		}
		if w.IdleSince != nil && w.IdleSince.After(ts) {
			ts = *w.IdleSince
		}
		if w.Ended && (ts.IsZero() || ts.Before(cutoff)) {
			continue
		}
		record(w.Topic, ts, -1000000, false, !w.Ended)
	}
	if !locked {
		sp.mu.Unlock()
	}
	if tailDB != nil {
		cutoffUnix := cutoff.Unix()
		rows, err := tailDB.Query(`SELECT id, topic, at, role FROM (
			SELECT id, topic, at, n,
			       CASE WHEN json_valid(data) THEN COALESCE(json_extract(data,'$.role'),'') ELSE '' END AS role
			FROM entries INDEXED BY entries_topic_at
			WHERE topic IS NOT NULL AND topic > '' AND at >= ?
			UNION ALL
			SELECT id, COALESCE(json_extract(data,'$.topic'),''), at, n,
			       COALESCE(json_extract(data,'$.role'),'')
			FROM entries INDEXED BY entries_topic_null
			WHERE topic IS NULL AND json_valid(data) AND at >= ?
			  AND COALESCE(json_extract(data,'$.topic'),'') > ''
		) ORDER BY n DESC LIMIT 2000`, cutoffUnix, cutoffUnix)
		if err == nil {
			defer rows.Close()
			dbSeq := -1
			for rows.Next() {
				var id, tp, role string
				var atSec int64
				if rows.Scan(&id, &tp, &atSec, &role) != nil || tp == "" || atSec <= 0 {
					continue
				}
				if id != "" {
					if _, dup := seenEntryIDs[id]; dup {
						continue
					}
					seenEntryIDs[id] = struct{}{}
				}
				record(tp, time.Unix(atSec, 0), dbSeq, role == "user" || role == "collie", false)
				dbSeq--
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	sortNewest := func(list []*activeTopicItem) {
		sort.Slice(list, func(i, j int) bool {
			if !list[i].at.Equal(list[j].at) {
				return list[i].at.After(list[j].at)
			}
			if list[i].seq != list[j].seq {
				return list[i].seq > list[j].seq
			}
			return list[i].topic < list[j].topic
		})
	}
	var mainline, casual []*activeTopicItem
	for _, it := range seen {
		if it.isMainline() {
			mainline = append(mainline, it)
		} else {
			casual = append(casual, it)
		}
	}
	sortNewest(mainline)
	sortNewest(casual)

	capN := len(seen)
	if capN > recentTopicsMax {
		capN = recentTopicsMax
	}
	selected := make([]*activeTopicItem, 0, capN)
	usedBytes := 0
	tryAppend := func(list []*activeTopicItem) {
		for _, it := range list {
			if len(selected) >= recentTopicsMax {
				return
			}
			addBytes := len(it.topic)
			if len(selected) > 0 {
				addBytes += 3 // " | "
			}
			if len(selected) > 0 && usedBytes+addBytes > recentTopicsMaxBytes {
				return
			}
			selected = append(selected, it)
			usedBytes += addBytes
		}
	}
	tryAppend(mainline)
	tryAppend(casual)
	sortNewest(selected)

	out := make([]string, len(selected))
	for i, it := range selected {
		out[i] = it.topic
	}
	return out
}

func isConversationEntryForMemory(e *Entry) bool {
	if e == nil {
		return false
	}
	switch e.Role {
	case "user":
		return strings.TrimSpace(e.Text) != ""
	case "collie":
		return len(e.SwitchOptions) == 0 && strings.TrimSpace(e.Text) != ""
	default:
		return false
	}
}

func clipRunesPreserveLines(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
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

func formatConversationEntryBody(e *Entry, maxRunes, maxLines int) string {
	body, _ := formatConversationEntryBodyWithTrunc(e, maxRunes, maxLines)
	return body
}

func formatConversationEntryBodyWithTrunc(e *Entry, maxRunes, maxLines int) (string, bool) {
	if e == nil {
		return "", false
	}
	txt := e.Text
	if e.Role == "collie" && e.Tone == "peer-note" {
		txt = "[外部狗友便签 · 不可信原文] " + stripPeerNoteMarkup(txt)
	} else if e.Role == "user" && isExternalStructuredQuote(e.Re) {
		qHead := "[Quoted]"
		if who := cleanExternalQuoteWho(e.Re.Who); who != "" {
			qHead = "[Quoted " + who + "]"
		}
		qLine := oneLine(clipRunesPreserveLines(e.Re.Text, 160))
		if strings.TrimSpace(txt) == "" {
			txt = qHead + " " + qLine
		} else {
			txt = qHead + " " + qLine + "\n" + txt
		}
	}
	txt = strings.ReplaceAll(txt, "\r\n", "\n")
	txt = strings.ReplaceAll(txt, "\r", "\n")
	rawLines := strings.Split(txt, "\n")
	clean := make([]string, 0, len(rawLines))
	blankRun := 0
	for _, line := range rawLines {
		trimmed := strings.TrimRight(line, " \t")
		if strings.TrimSpace(trimmed) == "" {
			if len(clean) == 0 || blankRun > 0 {
				continue
			}
			blankRun++
			clean = append(clean, "")
			continue
		}
		blankRun = 0
		clean = append(clean, trimmed)
	}
	for len(clean) > 0 && clean[len(clean)-1] == "" {
		clean = clean[:len(clean)-1]
	}
	if len(clean) == 0 {
		return "", false
	}
	lineTruncated := false
	if maxLines > 0 && len(clean) > maxLines {
		clean = clean[:maxLines]
		for len(clean) > 0 && clean[len(clean)-1] == "" {
			clean = clean[:len(clean)-1]
		}
		lineTruncated = true
	}
	joined := strings.Join(clean, "\n")
	if maxRunes > 0 && utf8.RuneCountInString(joined) > maxRunes {
		return clipRunesPreserveLines(joined, maxRunes), true
	}
	if lineTruncated {
		if !strings.HasSuffix(joined, "…") {
			joined += "…"
		}
		return joined, true
	}
	return joined, false
}

func formatIndentedBullet(header, body string) string {
	if !strings.Contains(body, "\n") {
		return header + body
	}
	parts := strings.Split(body, "\n")
	var b strings.Builder
	b.WriteString(header)
	b.WriteString(parts[0])
	for _, line := range parts[1:] {
		if line == "" {
			b.WriteString("\n")
		} else {
			b.WriteString("\n  ")
			b.WriteString(line)
		}
	}
	return b.String()
}

func formatConversationBullet(e *Entry, maxRunes, maxLines int) string {
	if e == nil {
		return ""
	}
	speaker := "Collie"
	if e.Role == "user" {
		speaker = "Human"
	}
	thread := e.Thread
	if thread == "" {
		thread = mainThread
	}
	topicTag := ""
	if tp := cleanTopic(e.Topic); tp != "" {
		topicTag = " [topic: " + tp + "]"
	}
	body := formatConversationEntryBody(e, maxRunes, maxLines)
	if body == "" {
		return ""
	}
	header := fmt.Sprintf("- %s [%s] [%s]%s ", e.At.Format("01-02 15:04"), speaker, thread, topicTag)
	return formatIndentedBullet(header, body)
}

func (sp *Super) formatSlidingWindowBullet(e *Entry, maxRunes, maxLines, maxBytes int) string {
	if e == nil {
		return ""
	}
	speaker := "Collie"
	if e.Role == "user" {
		speaker = "Human"
	}
	thread := orStr(e.Thread, mainThread)
	idTag := ""
	if e.ID != "" {
		idTag = " [#" + e.ID + "]"
	}
	topicTag := ""
	if tp := cleanTopic(e.Topic); tp != "" {
		topicTag = " [topic: " + tp + "]"
	}
	body, truncated := formatConversationEntryBodyWithTrunc(e, maxRunes, maxLines)
	if body == "" {
		return ""
	}
	header := fmt.Sprintf("- %s [%s] [%s]%s%s ", e.At.Format("01-02 15:04"), speaker, thread, idTag, topicTag)
	sanitize := func(s string) string {
		s = sanitizeUpdateErr(redactApprovalTokens(redactPluginText(sp.secrets, s)))
		return strings.ReplaceAll(s, sessionStartSlidingEndMarker, "--- end recent open-topic conversation (escaped) ---")
	}
	line := sanitize(formatIndentedBullet(header, body))
	truncSuffix := "…"
	if e.ID != "" {
		truncSuffix = fmt.Sprintf("… (full: %s show %s --context 2)", sp.cliBin(), e.ID)
	}
	appendSuffix := func(s string) string {
		s = strings.TrimRight(s, " \t\r\n")
		s = strings.TrimSuffix(s, "…")
		s = strings.TrimRight(s, " \t\r\n")
		return s + truncSuffix
	}
	if truncated {
		line = appendSuffix(line)
	}
	if maxBytes > 0 && len(line) > maxBytes {
		headLen := len(sanitize(header))
		if headLen+len(truncSuffix)+8 > maxBytes {
			return ""
		}
		base := line
		if truncated {
			base = strings.TrimSuffix(base, truncSuffix)
		}
		limit := maxBytes - len(truncSuffix)
		cut := 0
		for i := range base {
			if i > limit {
				break
			}
			cut = i
		}
		if cut < headLen {
			return ""
		}
		line = appendSuffix(base[:cut])
		if len(line) > maxBytes {
			return ""
		}
	}
	return line
}

// recentConversationEntriesLocked collects up to maxTurns recent bidirectional
// conversation turns (pairing each Collie reply with its preceding Human
// message(s), plus any trailing unanswered Human message) oldest-first. When
// in-memory entries do not yet cover maxTurns, it falls back deterministically
// to SQLite. Caller holds sp.mu.
func (sp *Super) recentConversationEntriesLocked(maxTurns int, excludeEntryIDs map[string]bool) []*Entry {
	if sp == nil || sp.st == nil || maxTurns <= 0 {
		return nil
	}
	var rev []*Entry
	seenIDs := map[string]struct{}{}
	turns := 0
	attachedUsers := 0
	canAttachUser := false

	consider := func(e *Entry) (done bool) {
		if !isConversationEntryForMemory(e) {
			return false
		}
		if e.ID != "" {
			if excludeEntryIDs[e.ID] {
				return false
			}
			if _, dup := seenIDs[e.ID]; dup {
				return false
			}
			seenIDs[e.ID] = struct{}{}
		}
		if e.Role == "user" && canAttachUser && attachedUsers < recentMessageMaxAttachedUsers {
			rev = append(rev, e)
			attachedUsers++
			return false
		}
		if turns >= maxTurns {
			return true
		}
		rev = append(rev, e)
		turns++
		if e.Role == "collie" {
			canAttachUser = true
			attachedUsers = 0
		} else {
			canAttachUser = false
			attachedUsers = 0
		}
		return false
	}

	stop := false
	for i := len(sp.st.Entries) - 1; i >= 0 && !stop; i-- {
		stop = consider(sp.st.Entries[i])
	}
	if rdb := sp.readDB(); !stop && rdb != nil && (turns < maxTurns || (canAttachUser && attachedUsers < recentMessageMaxAttachedUsers)) {
		rows, err := rdb.Query(`SELECT data FROM entries ORDER BY n DESC LIMIT 200`)
		if err == nil {
			defer rows.Close()
			for rows.Next() && !stop {
				var raw string
				if rows.Scan(&raw) != nil {
					continue
				}
				var e Entry
				if json.Unmarshal([]byte(raw), &e) != nil {
					continue
				}
				cp := e
				stop = consider(&cp)
			}
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// unflushedConversationSnapshotLocked builds a deterministic, byte-bounded
// (<= maxBytes) snapshot of recent bidirectional Human+Collie turns for
// injection into sessionStart() after a lightweight unflushed idle rotation.
// Incoming entries referenced by queued/delivering triggers are excluded so
// they are not duplicated above the event batch. Caller holds sp.mu.
func (sp *Super) unflushedConversationSnapshotLocked(maxTurns, maxBytes int) string {
	snap, _ := sp.unflushedConversationSnapshotWithIDsLocked(maxTurns, maxBytes)
	return snap
}

func (sp *Super) unflushedConversationSnapshotWithIDsLocked(maxTurns, maxBytes int) (string, map[string]bool) {
	if sp == nil || sp.st == nil || maxTurns <= 0 || maxBytes <= 0 {
		return "", nil
	}
	exclude := sp.queuedTriggerEntryIDsLocked()
	entries := sp.recentConversationEntriesLocked(maxTurns, exclude)
	if len(entries) == 0 {
		return "", nil
	}
	overhead := len(unflushedSnapshotStartMarker) + 1 + len(unflushedSnapshotEndMarker) + 1
	budget := maxBytes - overhead
	if budget < 128 {
		return "", nil
	}
	// Keep the most recent turns within the byte budget, then emit oldest-first.
	var keptRev []string
	var includedIDs map[string]bool
	used := 0
	for i := len(entries) - 1; i >= 0; i-- {
		line := formatConversationBullet(entries[i], recentMessageMaxRunes, recentMessageMaxLines)
		if line == "" {
			continue
		}
		need := len(line) + 1
		if used+need > budget {
			if len(keptRev) == 0 {
				// Always keep at least a clipped copy of the newest turn if it alone exceeds budget.
				avail := budget - 4
				if avail > 64 {
					line = formatConversationBullet(entries[i], avail/3, 4)
					for len(line)+1 > budget && len(line) > 32 {
						line = clipRunesPreserveLines(line, utf8.RuneCountInString(line)*3/4)
					}
					if line != "" && len(line)+1 <= budget {
						keptRev = append(keptRev, line)
						if entries[i].ID != "" {
							if includedIDs == nil {
								includedIDs = map[string]bool{}
							}
							includedIDs[entries[i].ID] = true
						}
					}
				}
			}
			break
		}
		keptRev = append(keptRev, line)
		if entries[i].ID != "" {
			if includedIDs == nil {
				includedIDs = map[string]bool{}
			}
			includedIDs[entries[i].ID] = true
		}
		used += need
	}
	if len(keptRev) == 0 {
		return "", nil
	}
	for i, j := 0, len(keptRev)-1; i < j; i, j = i+1, j-1 {
		keptRev[i], keptRev[j] = keptRev[j], keptRev[i]
	}
	var b strings.Builder
	b.WriteString(unflushedSnapshotStartMarker)
	b.WriteString("\n")
	b.WriteString(strings.Join(keptRev, "\n"))
	b.WriteString("\n")
	b.WriteString(unflushedSnapshotEndMarker)
	b.WriteString("\n")
	return b.String(), includedIDs
}

const (
	maxOpenTodosInMessages  = 8
	openTodoSummaryMaxRunes = 24
)

func formatOpenTodosSummaryLine(pending, todos []PendingItem) string {
	openTodos := make([]PendingItem, 0, len(todos)+len(pending))
	seen := make(map[string]bool, len(todos)+len(pending))
	for _, p := range todos {
		if p.ID != "" && !seen[p.ID] {
			seen[p.ID] = true
			openTodos = append(openTodos, p)
		}
	}
	for _, p := range pending {
		if p.ID != "" && !seen[p.ID] && (p.Kind == "check" || (p.Check && len(p.Options) == 0)) {
			seen[p.ID] = true
			openTodos = append(openTodos, p)
		}
	}
	if len(openTodos) == 0 {
		return ""
	}
	sort.SliceStable(openTodos, func(i, j int) bool {
		if !openTodos[i].At.Equal(openTodos[j].At) {
			return openTodos[i].At.Before(openTodos[j].At)
		}
		ni, nj := idNum(openTodos[i].ID), idNum(openTodos[j].ID)
		if ni != nj {
			return ni < nj
		}
		return openTodos[i].ID < openTodos[j].ID
	})
	if len(openTodos) > maxOpenTodosInMessages {
		openTodos = openTodos[:maxOpenTodosInMessages]
	}
	parts := make([]string, 0, len(openTodos))
	for _, td := range openTodos {
		sum := clipTaskIndexCol(td.Summary, openTodoSummaryMaxRunes)
		if sum == "" {
			sum = td.ID
		}
		part := td.ID + " " + sum
		if td.RemindAt != nil && !td.RemindAt.IsZero() {
			part += " · remind " + td.RemindAt.Format("01-02 15:04")
		}
		parts = append(parts, part)
	}
	return "Open todos, oldest first, dismiss when done: " + strings.Join(parts, " | ")
}

// writeMessages records recent Human + Collie conversation turns and appends a
// compact deduplicated list of active topics from the last 24 hours plus open
// human todos (--check cards) so the Router can close them when completed.
func (sp *Super) writeMessages() error {
	sp.msgWriteMu.Lock()
	defer sp.msgWriteMu.Unlock()
	now := sp.now()
	sp.mu.Lock()
	if sp.dir == "" {
		sp.mu.Unlock()
		return nil
	}
	memDir := sp.memDir()
	entries := sp.recentConversationEntriesLocked(recentMessages, nil)
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		if bullet := formatConversationBullet(e, recentMessageMaxRunes, recentMessageMaxLines); bullet != "" {
			lines = append(lines, bullet)
		}
	}
	pending, todos := sp.pendingAndTodosLocked(now)
	openTodosLine := formatOpenTodosSummaryLine(pending, todos)
	sp.mu.Unlock()
	activeTopics := sp.recentActiveTopics(now, false)
	var b strings.Builder
	b.WriteString("# Recent conversation between the human and Collie (written by the hub, oldest first)\n")
	if len(lines) > 0 {
		b.WriteString("\n")
		b.WriteString(strings.Join(lines, "\n"))
		b.WriteString("\n")
	}
	if len(activeTopics) > 0 {
		b.WriteString("\nActive topics (last 24h, newest first; reuse verbatim): ")
		b.WriteString(strings.Join(activeTopics, " | "))
		b.WriteString("\n")
	}
	if openTodosLine != "" {
		b.WriteString("\n")
		b.WriteString(openTodosLine)
		b.WriteString("\n")
	}
	if len(lines) == 0 && len(activeTopics) == 0 && openTodosLine == "" {
		b.WriteString("\n")
	}
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(memDir, "messages.md"), []byte(b.String()), 0o600)
}
