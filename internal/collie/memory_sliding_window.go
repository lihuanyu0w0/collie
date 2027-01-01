package collie

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

func formatCompactDurationAge(d time.Duration) string {
	if d < time.Minute {
		return "<1m"
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	if d < 48*time.Hour {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

func (sp *Super) sanitizeAnchorText(s string, maxRunes int) string {
	s = strings.ToValidUTF8(s, "\ufffd")
	s = sanitizeUpdateErr(redactApprovalTokens(redactPluginText(sp.secrets, s)))
	s = strings.ReplaceAll(s, sessionStartAnchorsEndMarker, "--- end live Hub state (escaped) ---")
	s = strings.ReplaceAll(s, sessionStartSlidingEndMarker, "--- end recent open-topic conversation (escaped) ---")
	s = strings.ReplaceAll(s, sessionStartHandoffEndMarker, "--- end handoff notes (escaped) ---")
	return clipTaskIndexCol(s, maxRunes)
}

func workerAnchorPriority(w *Worker) int {
	if w == nil {
		return 99
	}
	if w.Ended {
		return 40
	}
	switch w.Status {
	case workerStatusBlocked:
		return 0
	case workerStatusError:
		return 5
	case workerStatusWorking, workerStatusStarting, workerStatusWaiting, workerStatusRetrying:
		return 10
	case workerStatusIdle, workerStatusDone:
		return 20
	default:
		if (w.Status == "" || w.Status == "shell") && isWorkerAgentKind(w.Kind) {
			return 12
		}
		return 30
	}
}

// buildSessionStartAnchorsLocked renders Layer 2 (<= 3.5 KiB): deterministic,
// 0ms Hub-authoritative state covering live & recently-ended workers, open
// confirmation cards (--opt), active/pending approval cards (never leaking raw
// apv_* secrets), open --check todos, and ClosedTopics-filtered active topics.
// Returns "" when no anchors exist. Caller holds sp.mu.
func (sp *Super) buildSessionStartAnchorsLocked(now time.Time) string {
	if sp == nil || sp.st == nil {
		return ""
	}
	if now.IsZero() {
		now = sp.now()
	}
	closedFilter := sp.buildClosedTopicFilterLocked()

	// 1) In-flight & recently ended (<=30m) workers.
	type workerAnchor struct {
		w    *Worker
		prio int
		ts   time.Time
	}
	var wkList []workerAnchor
	for _, w := range sp.st.Workers {
		if w == nil || w.Name == routerName || w.Stopped || w.Hibernating || sp.isQuarantinedWorkerLocked(w) {
			continue
		}
		if !w.Ended && (w.Status == workerStatusGone || w.Status == workerStatusFailed) {
			continue
		}
		refAt := w.CreatedAt
		if w.ReportAt.After(refAt) {
			refAt = w.ReportAt
		}
		if w.IdleSince != nil && w.IdleSince.After(refAt) {
			refAt = *w.IdleSince
		}
		if w.Ended {
			if refAt.IsZero() || now.Sub(refAt) > sessionStartRecentWorkerWindow {
				continue
			}
			if w.Topic != "" && closedFilter.isClosed(w.Topic) {
				continue
			}
		} else if sp.isTopicWarmGraceExemptWorkerLocked(w) && w.Topic != "" && closedFilter.isClosed(w.Topic) {
			continue
		}
		wkList = append(wkList, workerAnchor{w: w, prio: workerAnchorPriority(w), ts: refAt})
	}
	sort.Slice(wkList, func(i, j int) bool {
		if wkList[i].prio != wkList[j].prio {
			return wkList[i].prio < wkList[j].prio
		}
		if !wkList[i].ts.Equal(wkList[j].ts) {
			return wkList[i].ts.After(wkList[j].ts)
		}
		return wkList[i].w.Name < wkList[j].w.Name
	})
	totalWorkers := len(wkList)
	if len(wkList) > sessionStartMaxAnchorWorkers {
		wkList = wkList[:sessionStartMaxAnchorWorkers]
	}

	var workerLines []string
	for _, item := range wkList {
		w := item.w
		st := w.Status
		if w.Ended {
			st = "ended"
		} else if st == "" {
			st = workerStatusWorking
		}
		age := ""
		if !item.ts.IsZero() && !now.Before(item.ts) {
			age = formatCompactDurationAge(now.Sub(item.ts))
		}
		parts := []string{w.Name, st}
		if age != "" {
			parts = append(parts, age)
		}
		if tp := cleanTopic(w.Topic); tp != "" {
			parts = append(parts, "topic:"+sp.sanitizeAnchorText(tp, 36))
		}
		detail := ""
		if w.Status == workerStatusError && strings.TrimSpace(w.LastError) != "" {
			detail = "err:" + sp.sanitizeAnchorText(w.LastError, 96)
		} else if strings.TrimSpace(w.LastReport) != "" {
			detail = "last:" + sp.sanitizeAnchorText(w.LastReport, 96)
		} else if strings.TrimSpace(w.Task) != "" {
			detail = "task:" + sp.sanitizeAnchorText(w.Task, 96)
		}
		if detail != "" {
			parts = append(parts, detail)
		}
		workerLines = append(workerLines, "- "+strings.Join(parts, " | "))
	}

	// 2) Open --opt decision cards (7d lookback), open approval tokens (secret-free), and --check todos.
	pending7d, todos, _ := pendingAndTodosForThread(sp.st, mainThread, now, topicPendingMaxAge, sp.entryByIDCachedLocked)
	var cardLines []string
	seenOpt := map[string]bool{}
	for _, p := range pending7d {
		if len(p.Options) == 0 || p.ID == "" || seenOpt[p.ID] {
			continue
		}
		if p.Topic != "" && closedFilter.isClosed(p.Topic) {
			continue
		}
		seenOpt[p.ID] = true
		age := ""
		if !p.At.IsZero() && !now.Before(p.At) {
			age = " (" + formatCompactDurationAge(now.Sub(p.At)) + ")"
		}
		topicPart := ""
		if tp := cleanTopic(p.Topic); tp != "" {
			topicPart = " [topic:" + sp.sanitizeAnchorText(tp, 32) + "]"
		}
		opts := make([]string, 0, len(p.Options))
		for _, o := range p.Options {
			if co := sp.sanitizeAnchorText(o, 28); co != "" {
				opts = append(opts, co)
			}
		}
		sum := sp.sanitizeAnchorText(p.Summary, 88)
		cardLines = append(cardLines, fmt.Sprintf("- [opt] %s%s%s: %s | options: %s", p.ID, topicPart, age, sum, strings.Join(opts, " / ")))
		if len(cardLines) >= sessionStartMaxAnchorCards {
			break
		}
	}

	sp.ensureApprovalTokensLoadedLocked()
	var openApprovals []*approvalToken
	for _, rec := range sp.approvalTokens {
		if rec == nil {
			continue
		}
		if rec.Status != approvalStatusPending && rec.Status != approvalStatusActive && rec.Status != approvalStatusInFlight {
			continue
		}
		if !rec.ExpiresAt.IsZero() && !rec.ExpiresAt.After(now) {
			continue
		}
		openApprovals = append(openApprovals, rec)
	}
	sort.Slice(openApprovals, func(i, j int) bool {
		if !openApprovals[i].CreatedAt.Equal(openApprovals[j].CreatedAt) {
			return openApprovals[i].CreatedAt.After(openApprovals[j].CreatedAt)
		}
		return openApprovals[i].EntryID < openApprovals[j].EntryID
	})
	for _, rec := range openApprovals {
		if len(cardLines) >= sessionStartMaxAnchorCards {
			break
		}
		parts := []string{"status=" + rec.Status}
		if rec.Action != "" {
			parts = append(parts, "action="+sp.sanitizeAnchorText(rec.Action, 32))
		}
		if rec.Target != "" {
			parts = append(parts, "target="+sp.sanitizeAnchorText(rec.Target, 48))
		}
		if rec.PickedOption != "" {
			parts = append(parts, "picked="+sp.sanitizeAnchorText(rec.PickedOption, 32))
		}
		eid := firstNonEmpty(strings.TrimSpace(rec.EntryID), "(approval)")
		cardLines = append(cardLines, fmt.Sprintf("- [approval] %s %s", eid, strings.Join(parts, " ")))
	}

	seenTodo := map[string]bool{}
	var openTodos []PendingItem
	for _, td := range todos {
		if td.ID != "" && !seenTodo[td.ID] {
			if td.Topic != "" && closedFilter.isClosed(td.Topic) {
				continue
			}
			seenTodo[td.ID] = true
			openTodos = append(openTodos, td)
		}
	}
	for _, p := range pending7d {
		if p.ID != "" && !seenTodo[p.ID] && (p.Kind == "check" || (p.Check && len(p.Options) == 0)) {
			if p.Topic != "" && closedFilter.isClosed(p.Topic) {
				continue
			}
			seenTodo[p.ID] = true
			openTodos = append(openTodos, p)
		}
	}
	for _, td := range openTodos {
		if len(cardLines) >= sessionStartMaxAnchorCards {
			break
		}
		topicPart := ""
		if tp := cleanTopic(td.Topic); tp != "" {
			topicPart = " [topic:" + sp.sanitizeAnchorText(tp, 32) + "]"
		}
		rem := ""
		if td.RemindAt != nil && !td.RemindAt.IsZero() {
			rem = " (remind " + td.RemindAt.Format("01-02 15:04") + ")"
		}
		cardLines = append(cardLines, fmt.Sprintf("- [todo] %s%s: %s%s", td.ID, topicPart, sp.sanitizeAnchorText(td.Summary, 64), rem))
	}

	// 3) ClosedTopics-filtered active topics.
	activeTopics := sp.recentActiveTopicsLocked(now)

	if len(workerLines) == 0 && len(cardLines) == 0 && len(activeTopics) == 0 {
		return ""
	}

	overhead := len(sessionStartAnchorsStartMarker) + 1 + len(sessionStartAnchorsEndMarker) + 1
	budget := sessionStartAnchorsMaxBytes - overhead
	if budget < 128 {
		return ""
	}
	var sec strings.Builder
	appendLine := func(ln string) bool {
		need := len(ln) + 1
		if sec.Len()+need > budget {
			return false
		}
		sec.WriteString(ln)
		sec.WriteByte('\n')
		return true
	}
	if len(workerLines) > 0 && appendLine("In-flight & recent workers:") {
		// Reserve a slice of budget for cards/topics when many (15-20+) workers
		// are active so worker anchors never starve open confirmation cards.
		workerBudget := budget
		if len(cardLines) > 0 || len(activeTopics) > 0 {
			workerBudget = budget * 60 / 100
		}
		shown := 0
		for _, ln := range workerLines {
			if sec.Len()+len(ln)+1 > workerBudget {
				break
			}
			if !appendLine(ln) {
				break
			}
			shown++
		}
		if omitted := totalWorkers - shown; omitted > 0 {
			appendLine(fmt.Sprintf("- (+%d more workers; run `collie list` if needed)", omitted))
		}
	}
	if len(cardLines) > 0 && appendLine("Open confirmation cards / approvals / todos:") {
		for _, ln := range cardLines {
			if !appendLine(ln) {
				break
			}
		}
	}
	if len(activeTopics) > 0 {
		line := "Active topics (live, closed filtered): " + strings.Join(activeTopics, " | ")
		if len(line)+1 > budget-sec.Len() {
			avail := budget - sec.Len() - 4
			if avail > 48 {
				line = clipRunesPreserveLines(line, avail/3)
			}
		}
		appendLine(line)
	}
	if sec.Len() == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString(sessionStartAnchorsStartMarker)
	out.WriteByte('\n')
	out.WriteString(sec.String())
	out.WriteString(sessionStartAnchorsEndMarker)
	out.WriteByte('\n')
	return out.String()
}

// hasLiveConversationEntriesLocked reports whether Hub state or SQLite holds at
// least one non-empty user/collie conversation entry.
// Caller holds sp.mu.
func (sp *Super) hasLiveConversationEntriesLocked() bool {
	if sp == nil || sp.st == nil {
		return false
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if isConversationEntryForMemory(sp.st.Entries[i]) {
			return true
		}
	}
	if rdb := sp.readDB(); rdb != nil {
		var one int
		if rdb.QueryRow(`SELECT 1 FROM entries WHERE json_valid(data) AND json_extract(data,'$.role') IN ('user','collie') LIMIT 1`).Scan(&one) == nil && one == 1 {
			return true
		}
	}
	return false
}

// buildSessionStartSlidingWindowLocked builds Layer 3 (<= maxBytes): a
// deterministic, topic-aware sliding conversation window that:
//   - filters out all ClosedTopics (0 bytes for closed topics),
//   - excludes queued/delivering waking triggers and any deduplicated IDs,
//   - guarantees the newest 3 open/untopicked turns as a hot tail,
//   - recalls 1-2 latest turns per remaining open active topic ordered by
//     priority (open --opt/approval > live worker > waiting timer > pinned > recency),
//   - emits retained entries strictly oldest-first within maxBytes.
//
// Caller holds sp.mu.
func (sp *Super) buildSessionStartSlidingWindowLocked(now time.Time, excludeEntryIDs map[string]bool, maxBytes int) (string, map[string]bool) {
	if sp == nil || sp.st == nil || maxBytes <= 0 {
		return "", nil
	}
	if now.IsZero() {
		now = sp.now()
	}
	closedFilter := sp.buildClosedTopicFilterLocked()

	// Collect candidate conversation entries newest-first from RAM + SQLite tail.
	var newestFirst []*Entry
	seenIDs := map[string]bool{}
	collect := func(e *Entry) {
		if !isConversationEntryForMemory(e) {
			return
		}
		if e.ID != "" {
			if excludeEntryIDs[e.ID] || seenIDs[e.ID] {
				return
			}
			seenIDs[e.ID] = true
		}
		if e.Topic != "" && closedFilter.isClosed(e.Topic) {
			return
		}
		newestFirst = append(newestFirst, e)
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		collect(sp.st.Entries[i])
	}
	if rdb := sp.readDB(); rdb != nil && len(newestFirst) < 120 {
		rows, err := rdb.Query(`SELECT data FROM entries ORDER BY n DESC LIMIT 200`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var raw string
				if rows.Scan(&raw) != nil {
					continue
				}
				var e Entry
				if json.Unmarshal([]byte(raw), &e) != nil {
					continue
				}
				cp := e
				collect(&cp)
			}
		}
	}
	if len(newestFirst) == 0 {
		return "", nil
	}

	// Build oldest-first slice and stable index map.
	chrono := make([]*Entry, len(newestFirst))
	for i := range newestFirst {
		chrono[len(newestFirst)-1-i] = newestFirst[i]
	}

	// Group turns backward (pairing a Collie reply with up to 2 preceding Human
	// messages on compatible/adjacent slots) from a candidate index list.
	pickTurnsFrom := func(indices []int, maxTurns int) []int {
		var picked []int
		turns := 0
		attachedUsers := 0
		canAttachUser := false
		for i := len(indices) - 1; i >= 0; i-- {
			idx := indices[i]
			e := chrono[idx]
			if e.Role == "user" && canAttachUser && attachedUsers < recentMessageMaxAttachedUsers {
				picked = append(picked, idx)
				attachedUsers++
				continue
			}
			if turns >= maxTurns {
				break
			}
			picked = append(picked, idx)
			turns++
			if e.Role == "collie" {
				canAttachUser = true
				attachedUsers = 0
			} else {
				canAttachUser = false
				attachedUsers = 0
			}
		}
		return picked
	}

	allIdx := make([]int, len(chrono))
	for i := range chrono {
		allIdx[i] = i
	}
	hotIdx := pickTurnsFrom(allIdx, sessionStartSlidingHotTailTurns)

	// Rank remaining open topics: opt/approval > live worker > waiting timer > pinned > recency.
	optTopics := map[string]bool{}
	pending7d, _, _ := pendingAndTodosForThread(sp.st, mainThread, now, topicPendingMaxAge, sp.entryByIDCachedLocked)
	for _, p := range pending7d {
		if len(p.Options) > 0 {
			if tk := normalizeTopicKey(p.Topic); tk != "" {
				optTopics[tk] = true
			}
		}
	}
	liveWorkerTopics := map[string]bool{}
	for _, w := range sp.st.Workers {
		if w != nil && !w.Ended && !w.Stopped && !w.Hibernating && !sp.isQuarantinedWorkerLocked(w) {
			if tk := normalizeTopicKey(w.Topic); tk != "" {
				liveWorkerTopics[tk] = true
			}
		}
	}
	waitingTimerTopics := activeWaitingTimersByTopic(sp.st)
	pinnedTopics := normalizePinnedTopics(sp.st.PinnedTopics)
	isPinned := func(tp string) bool {
		for _, pin := range pinnedTopics {
			if pinnedTopicEqual(pin, tp) {
				return true
			}
		}
		return false
	}

	topicIndices := map[string][]int{}
	topicDisplay := map[string]string{}
	topicLastIdx := map[string]int{}
	for i, e := range chrono {
		tp := cleanTopic(e.Topic)
		if tp == "" {
			continue
		}
		tk := normalizeTopicKey(tp)
		topicIndices[tk] = append(topicIndices[tk], i)
		topicDisplay[tk] = tp
		topicLastIdx[tk] = i
	}
	type rankedTopic struct {
		key     string
		prio    int
		lastIdx int
	}
	var ranked []rankedTopic
	for tk := range topicIndices {
		prio := 0
		switch {
		case optTopics[tk]:
			prio = 4
		case liveWorkerTopics[tk]:
			prio = 3
		case waitingTimerTopics[tk].Topic != "":
			prio = 2
		case isPinned(topicDisplay[tk]):
			prio = 1
		}
		ranked = append(ranked, rankedTopic{key: tk, prio: prio, lastIdx: topicLastIdx[tk]})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].prio != ranked[j].prio {
			return ranked[i].prio > ranked[j].prio
		}
		return ranked[i].lastIdx > ranked[j].lastIdx
	})

	overhead := len(sessionStartSlidingStartMarker) + 1 + len(sessionStartSlidingEndMarker) + 1
	budget := maxBytes - overhead
	if budget < 128 {
		return "", nil
	}

	hotSet := make(map[int]bool, len(hotIdx))
	for _, idx := range hotIdx {
		hotSet[idx] = true
	}
	hasOtherOpenTopics := len(ranked) > 1
	if !hasOtherOpenTopics && len(ranked) == 1 {
		for _, idx := range pickTurnsFrom(topicIndices[ranked[0].key], sessionStartSlidingPerTopicTurns) {
			if !hotSet[idx] {
				hasOtherOpenTopics = true
				break
			}
		}
	}
	// Reserve 2/3 of the 12 KiB budget (~8 KiB) for the contiguous recent hot tail
	// when other open topics exist so they keep >=4 KiB; use the full budget otherwise.
	// Unused hot-tail bytes flow automatically to remaining open topics.
	hotBudget := budget
	if hasOtherOpenTopics {
		hotBudget = budget * 2 / 3
	}

	type formattedItem struct {
		idx  int
		id   string
		line string
	}
	var kept []formattedItem
	keptIdx := make(map[int]bool, len(hotIdx)+len(ranked)*2)
	hotKeptTopics := map[string]bool{}
	blockedTopicForZoneB := map[string]bool{}
	used := 0

	// Phase 1 (recent verbatim floor): pack hot tail newest-first contiguously.
	// On budget boundary, truncate the boundary entry if room remains and BREAK
	// immediately — never skip a newer long reply to let older turns jump ahead.
	for _, idx := range hotIdx {
		e := chrono[idx]
		line := sp.formatSlidingWindowBullet(e, sessionStartSlidingVerbatimRunes, sessionStartSlidingVerbatimLines, 0)
		if line == "" {
			continue
		}
		tk := normalizeTopicKey(cleanTopic(e.Topic))
		need := len(line) + 1
		if used+need <= hotBudget {
			kept = append(kept, formattedItem{idx: idx, id: e.ID, line: line})
			keptIdx[idx] = true
			if tk != "" {
				hotKeptTopics[tk] = true
			}
			used += need
			continue
		}
		rem := hotBudget - used - 1
		if rem >= 256 || (len(kept) == 0 && rem >= 64) {
			if clipped := sp.formatSlidingWindowBullet(e, sessionStartSlidingVerbatimRunes, sessionStartSlidingVerbatimLines, rem); clipped != "" && used+len(clipped)+1 <= hotBudget {
				kept = append(kept, formattedItem{idx: idx, id: e.ID, line: clipped})
				keptIdx[idx] = true
				used += len(clipped) + 1
			}
		}
		if tk != "" && (keptIdx[idx] || hotKeptTopics[tk]) {
			blockedTopicForZoneB[tk] = true
		}
		break
	}

	// Phase 2 (remaining open topics): spend all remaining budget across other
	// open topics in priority order with a compact per-entry cap.
	for _, rt := range ranked {
		if blockedTopicForZoneB[rt.key] {
			continue
		}
		for _, idx := range pickTurnsFrom(topicIndices[rt.key], sessionStartSlidingPerTopicTurns) {
			if keptIdx[idx] {
				continue
			}
			rem := budget - used - 1
			if rem < 128 {
				break
			}
			e := chrono[idx]
			line := sp.formatSlidingWindowBullet(e, sessionStartSlidingTopicRunes, sessionStartSlidingTopicLines, 0)
			if line == "" {
				continue
			}
			if len(line) > rem {
				line = sp.formatSlidingWindowBullet(e, sessionStartSlidingTopicRunes, sessionStartSlidingTopicLines, rem)
				if line == "" || len(line) > rem {
					break
				}
			}
			kept = append(kept, formattedItem{idx: idx, id: e.ID, line: line})
			keptIdx[idx] = true
			used += len(line) + 1
		}
		if budget-used-1 < 128 {
			break
		}
	}
	if len(kept) == 0 {
		return "", nil
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].idx < kept[j].idx })

	includedIDs := map[string]bool{}
	var b strings.Builder
	b.WriteString(sessionStartSlidingStartMarker)
	b.WriteByte('\n')
	for _, it := range kept {
		b.WriteString(it.line)
		b.WriteByte('\n')
		if it.id != "" {
			includedIDs[it.id] = true
		}
	}
	b.WriteString(sessionStartSlidingEndMarker)
	b.WriteByte('\n')
	return b.String(), includedIDs
}
