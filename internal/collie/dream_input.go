package collie

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	dreamChatMaxLines         = 1600      // priority cap for human/Collie chat entries (user + collie)
	dreamEventMaxLines        = 300       // separate cap for routine event entries; never evicts chat
	dreamSessionBudgetDefault = 240 << 10 // 240 KiB fallback for unknown or <350K windows
	dreamSessionBudgetMid     = 384 << 10 // 384 KiB for 350K..499K windows
	dreamSessionBudgetLarge   = 576 << 10 // 576 KiB for 500K..899K windows
	dreamSessionBudget1M      = 640 << 10 // 640 KiB for >=900K (1M+) windows
	dreamInputMaxBytes        = 200 << 10 // strict <200 KiB cap for dream/input.md
	dreamSessionShardMaxBytes = 180 << 10 // strict <180 KiB cap for each dream/sessions/*.md
	dreamSessionShardSoftMax  = 172 << 10 // target split threshold leaving room for part headers
	dreamInlineSessionsMax    = 16 << 10  // low-traffic threshold for optional inline convenience
)

type dreamEntryLine struct {
	idx     int
	key     string // dedup key for consecutive identical non-error routine events
	isError bool
	count   int
	line    string
}

func foldRoutineDreamEvents(events []dreamEntryLine) []dreamEntryLine {
	if len(events) <= 1 {
		return events
	}
	out := make([]dreamEntryLine, 0, len(events))
	for _, ev := range events {
		if n := len(out); n > 0 && !ev.isError && !out[n-1].isError && ev.key != "" && ev.key == out[n-1].key {
			out[n-1].count++
			out[n-1].idx = ev.idx
			out[n-1].line = ev.line
			continue
		}
		ev.count = 1
		out = append(out, ev)
	}
	for i := range out {
		if out[i].count > 1 {
			out[i].line = fmt.Sprintf("%s (×%d)", out[i].line, out[i].count)
		}
	}
	return out
}

func mergeDreamEntryLines(chatLines, eventLines []dreamEntryLine) []string {
	merged := make([]string, 0, len(chatLines)+len(eventLines))
	ci, ei := 0, 0
	for ci < len(chatLines) && ei < len(eventLines) {
		if chatLines[ci].idx < eventLines[ei].idx {
			merged = append(merged, chatLines[ci].line)
			ci++
		} else {
			merged = append(merged, eventLines[ei].line)
			ei++
		}
	}
	for ; ci < len(chatLines); ci++ {
		merged = append(merged, chatLines[ci].line)
	}
	for ; ei < len(eventLines); ei++ {
		merged = append(merged, eventLines[ei].line)
	}
	return merged
}

// dreamSessionLogBudget scales Dream's session-log byte budget to the Dream
// model's observed or configured context window, preserving the conservative
// 240 KiB fallback whenever the window is small or unknown.
func dreamSessionLogBudget(windowTokens int) int {
	switch {
	case windowTokens >= 900000:
		return dreamSessionBudget1M
	case windowTokens >= 500000:
		return dreamSessionBudgetLarge
	case windowTokens >= 350000:
		return dreamSessionBudgetMid
	default:
		return dreamSessionBudgetDefault
	}
}

// dreamEffectiveWindowTokens clamps Dream's effective context window to
// min(ContextWindow, safeAutoCompactTokens(AutoCompactWindow)), aligned
// single-source with handover.go so models with a lower auto-compact window
// never receive an oversized Dream session-log budget.
func dreamEffectiveWindowTokens(spec contextWindowSpec) int {
	pct := sanitizeAutoCompactPct(spec.AutoCompactPct)
	spec = sanitizeContextWindowSpec(spec.ContextWindow, spec.AutoCompactWindow)
	spec.AutoCompactPct = pct
	spec = applyAutoCompactPct(spec)
	win := spec.ContextWindow
	if validContextWindowTokens(spec.AutoCompactWindow) {
		if safe := safeAutoCompactTokens(spec.AutoCompactWindow); safe > 0 && (win <= 0 || safe < win) {
			win = safe
		}
	}
	return win
}

// dreamSessionLogBudgetForSpec resolves Dream's total session-log byte budget
// from a full contextWindowSpec (clamped by safeAutoCompactTokens when
// AutoCompactWindow is set).
func dreamSessionLogBudgetForSpec(spec contextWindowSpec) int {
	return dreamSessionLogBudget(dreamEffectiveWindowTokens(spec))
}

// dreamContextWindowLocked resolves the Dream session model's full
// contextWindowSpec (single-source with handover.go) along with whether Dream
// runs on the same kind+model as the active router (allowing live/recent router
// transcript measurements to apply).
func (sp *Super) dreamContextWindowLocked() (spec contextWindowSpec, sameModelAsRouter bool) {
	if sp == nil || sp.st == nil {
		return contextWindowSpec{}, false
	}
	st := sp.st.Settings
	dreamKind := st.RouterKind
	dreamModel := st.RouterModel
	sameModelAsRouter = true
	if st.WorkerModel != "" && kinds[st.RouterKind] != "" && kinds[st.WorkerKind] == kinds[st.RouterKind] {
		if st.WorkerModel != st.RouterModel {
			sameModelAsRouter = false
		}
		dreamModel = st.WorkerModel
	}
	dreamArgs := sp.dreamArgsLocked()
	var resolved contextWindowSpec
	if sp.s != nil {
		resolved = sp.s.resolveConfiguredRouterWindow(dreamKind, dreamModel, st.EngineOverrides, st.AskPermissions)
	}
	if sameModelAsRouter {
		if uSpec := sanitizeContextWindowSpec(sp.routerUsage.Window, sp.routerUsage.AutoCompactWindow); uSpec.effectiveWindow() > 0 {
			resolved = resolved.mergeFallback(uSpec)
		}
		if canon := sp.routerCanonicalLocked(); canon != nil &&
			(canon.Kind == "" || normalizeRouterLiveKind(canon.Kind) == normalizeRouterLiveKind(dreamKind)) {
			if cSpec := sanitizeContextWindowSpec(canon.ContextWindow, canon.AutoCompactWindow); cSpec.effectiveWindow() > 0 {
				resolved = resolved.mergeFallback(cSpec)
			}
		}
		if p := sp.routerWindowProbe; p != nil && p.found && p.spec.effectiveWindow() > 0 {
			resolved = resolved.mergeFallback(p.spec)
		}
	}
	if resolved.effectiveWindow() > 0 {
		return resolved, sameModelAsRouter
	}
	if fb := sp.routerFallbackWindow(dreamKind, dreamModel, dreamArgs, resolved); fb.effectiveWindow() > 200000 || fb.effectiveAutoCompact() > 0 || validContextWindowTokens(fb.AutoCompactWindow) {
		return fb, sameModelAsRouter
	}
	return resolved, sameModelAsRouter
}

// cleanDreamSessionUserText strips repeated session_start_inline / handover /
// cold-switch preambles from a router transcript user turn before Dream packs
// it, preserving the actual triggering event batch when present.
func cleanDreamSessionUserText(raw string) string {
	s := strings.ToValidUTF8(raw, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = stripBracketedBlock(s, sessionStartInlineStartMarker, sessionStartInlineEndMarker)
	s = stripBracketedBlock(s, sessionStartAnchorsStartMarker, sessionStartAnchorsEndMarker)
	s = stripBracketedBlock(s, sessionStartSlidingStartMarker, sessionStartSlidingEndMarker)
	s = stripBracketedBlock(s, unflushedSnapshotStartMarker, unflushedSnapshotEndMarker)
	s = stripBracketedBlock(s, coldSwitchTailStartMarker, coldSwitchTailEndMarker)
	s = stripBracketedBlock(s, sessionStartHandoffStartPrefix, sessionStartHandoffEndMarker)
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	if strings.HasPrefix(trimmed, "[collie] Session start.") {
		batchIdx := -1
		for i, ln := range lines {
			if isCollieEventBatchHeader(ln) {
				batchIdx = i
				break
			}
		}
		if batchIdx < 0 {
			return ""
		}
		lines = lines[batchIdx:]
	}
	kept := make([]string, 0, len(lines))
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.Contains(t, "[if replying to this scheduled check,") ||
			strings.HasPrefix(t, "Not inlined (read on demand):") {
			continue
		}
		kept = append(kept, strings.TrimRight(ln, " \t"))
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// isDreamTimerOnlyUserMsg reports whether a cleaned router event batch contains
// only scheduled timer triggers (no human chat, worker report, or peer event).
func isDreamTimerOnlyUserMsg(cleaned string) bool {
	if cleaned == "" {
		return false
	}
	lines := strings.Split(cleaned, "\n")
	headers := 0
	for _, ln := range lines {
		if _, ok := triggerIDFromEventHeader(ln); !ok {
			continue
		}
		headers++
		parts := strings.Split(ln, " · ")
		if len(parts) < 3 || strings.TrimSpace(parts[2]) != "timer" {
			return false
		}
	}
	return headers > 0
}

var dreamMutatingCollieCmdRe = regexp.MustCompile(`(?i)(?:^|[\s/\\;|&(])collie(?:\.exe)?\s+(?:reply|spawn|send|stop|say|answer|react|feishu|peer|handover|dream|plugin|timer\s+(?:add|rm|delete|update|run))\b`)
var dreamShellWriteOpRe = regexp.MustCompile(`(?i)(?:>>?|\btee\s|\bsed\s+-i\b|\brm\s|\bmv\s|\bcp\s|\bmkdir\s|\btouch\s|\bgit\s+(?:commit|push|merge|rebase|checkout|switch|reset|tag)\b|\bsystemctl\s|\bkill\s)`)

func isDreamActionableToolCall(m *Message) bool {
	if m == nil {
		return false
	}
	if m.Error {
		return true
	}
	name := strings.ToLower(strings.TrimSpace(m.Name))
	switch name {
	case "read", "read_file", "view_file", "glob", "grep", "grep_search",
		"find_by_name", "list_dir", "ls", "view_file_outline", "view_code_item":
		return false
	case "write", "edit", "multiedit", "notebookedit", "write_file", "edit_file",
		"replace_file_content", "multi_replace_file_content", "apply_patch",
		"invoke_subagent", "agent", "task":
		return true
	}
	if name == "bash" || name == "shell" || name == "run_command" ||
		name == "exec_command" || name == "terminal" || m.Category == "command" {
		in := strings.TrimSpace(m.Input)
		return dreamMutatingCollieCmdRe.MatchString(in) || dreamShellWriteOpRe.MatchString(in)
	}
	// Preserve unknown/MCP tools conservatively.
	return true
}

func isDreamNoOpTimerTurn(cleanedUser string, rest []*Message) bool {
	if !isDreamTimerOnlyUserMsg(cleanedUser) {
		return false
	}
	for _, m := range rest {
		if m == nil {
			continue
		}
		if m.Error {
			return false
		}
		if m.Kind == "tool" && isDreamActionableToolCall(m) {
			return false
		}
	}
	return true
}

func formatDreamSessionMessages(msgs []*Message) string {
	var p strings.Builder
	omittedNoOpTimers := 0
	for i := 0; i < len(msgs); {
		m := msgs[i]
		if m == nil {
			i++
			continue
		}
		if m.Kind != "user" {
			switch m.Kind {
			case "assistant":
				fmt.Fprintf(&p, "COLLIE: %s\n\n", clip(m.Text, 1500))
			case "tool":
				fmt.Fprintf(&p, "TOOL %s: %s → %s\n\n", m.Name, clip(oneLine(m.Input), 300), clip(oneLine(m.Output), 300))
			}
			i++
			continue
		}
		end := i + 1
		for end < len(msgs) && (msgs[end] == nil || msgs[end].Kind != "user") {
			end++
		}
		cleanedUser := cleanDreamSessionUserText(m.Text)
		if isDreamNoOpTimerTurn(cleanedUser, msgs[i+1:end]) {
			omittedNoOpTimers++
			i = end
			continue
		}
		if cleanedUser != "" {
			fmt.Fprintf(&p, "IN: %s\n\n", clip(cleanedUser, 1500))
		}
		for _, sub := range msgs[i+1 : end] {
			if sub == nil {
				continue
			}
			switch sub.Kind {
			case "assistant":
				fmt.Fprintf(&p, "COLLIE: %s\n\n", clip(sub.Text, 1500))
			case "tool":
				fmt.Fprintf(&p, "TOOL %s: %s → %s\n\n", sub.Name, clip(oneLine(sub.Input), 300), clip(oneLine(sub.Output), 300))
			}
		}
		i = end
	}
	if omittedNoOpTimers > 0 {
		fmt.Fprintf(&p, "(%d no-op timer turns omitted.)\n\n", omittedNoOpTimers)
	}
	return p.String()
}

// writeDreamInput condenses what happened since the last dream into
// dream/input.md (strictly <200 KiB, index-first) and writes sharded ended
// session details into dream/sessions/<idx>-<id>.md (each strictly <180 KiB).
func (sp *Super) writeDreamInput() error {
	since := sp.lastDream()
	var header strings.Builder
	fmt.Fprintf(&header, "# What happened since the last dream (%s)\n\n", func() string {
		if since.IsZero() {
			return "never"
		}
		return since.Format("2006-01-02 15:04")
	}())
	header.WriteString("## Chat with the human and Collie's event log\n\n")

	sp.mu.Lock()
	dreamSpec, sameModelAsRouter := sp.dreamContextWindowLocked()
	skillItems := sp.loadDreamSkillStoreLocked().Items
	var chatLines []dreamEntryLine
	var eventLines []dreamEntryLine
	var applauded []*Entry
	var downvoted []*Entry
	downvotedSeen := map[string]bool{}
	entryByID := make(map[string]*Entry, len(sp.st.Entries))
	for _, e := range sp.st.Entries {
		if e != nil && e.ID != "" {
			entryByID[e.ID] = e
		}
	}
	correctionsByTarget := map[string][]*Entry{}
	entrySeq := 0
	for _, e := range sp.st.Entries {
		if e == nil || e.At.Before(since) {
			continue
		}
		who := map[string]string{"user": "human", "collie": "Collie"}[e.Role]
		isChat := who != ""
		if who == "" {
			who = "event"
		}
		var feedbackTags strings.Builder
		if e.Role == "collie" {
			if claps := e.clapCount(); claps > 0 {
				fmt.Fprintf(&feedbackTags, " [claps:%d]", claps)
				cp := *e
				applauded = append(applauded, &cp)
			}
			if e.isDownvoted() {
				feedbackTags.WriteString(" [downvoted]")
				if !downvotedSeen[e.ID] {
					downvotedSeen[e.ID] = true
					cp := *e
					downvoted = append(downvoted, &cp)
				}
			}
		}
		if e.Role == "user" && e.Re != nil {
			if targetID := strings.TrimSpace(e.Re.Entry); targetID != "" {
				cp := *e
				correctionsByTarget[targetID] = append(correctionsByTarget[targetID], &cp)
				if target := entryByID[targetID]; target != nil && target.Role == "collie" && target.isDownvoted() && !downvotedSeen[target.ID] {
					downvotedSeen[target.ID] = true
					tcp := *target
					downvoted = append(downvoted, &tcp)
				}
			}
		}
		clippedText := clipRunesPreserveLines(oneLine(e.Text), recentMessageMaxRunes)
		formatted := fmt.Sprintf("- %s %s%s: %s", e.At.Format("01-02 15:04"), who, feedbackTags.String(), clippedText)
		item := dreamEntryLine{
			idx:     entrySeq,
			key:     clippedText,
			isError: e.Tone == "error",
			line:    formatted,
		}
		entrySeq++
		if isChat {
			chatLines = append(chatLines, item)
		} else {
			eventLines = append(eventLines, item)
		}
	}
	sp.mu.Unlock()

	if len(chatLines) > dreamChatMaxLines {
		chatLines = chatLines[len(chatLines)-dreamChatMaxLines:]
	}
	foldedEvents := foldRoutineDreamEvents(eventLines)
	omittedEvents := 0
	if len(foldedEvents) > dreamEventMaxLines {
		omittedEvents = len(foldedEvents) - dreamEventMaxLines
		foldedEvents = foldedEvents[len(foldedEvents)-dreamEventMaxLines:]
	}

	var tail strings.Builder
	if len(applauded) > 0 {
		sort.SliceStable(applauded, func(i, j int) bool {
			if ci, cj := applauded[i].clapCount(), applauded[j].clapCount(); ci != cj {
				return ci > cj
			}
			return applauded[i].At.After(applauded[j].At)
		})
		if len(applauded) > 8 {
			applauded = applauded[:8]
		}
		tail.WriteString("\n\n### Replies the human applauded (positive feedback signal)\n\n")
		for _, e := range applauded {
			fmt.Fprintf(&tail, "- [claps:%d] %s: %s\n", e.clapCount(), e.At.Format("01-02 15:04"), clip(oneLine(e.Text), 240))
		}
	}
	if len(downvoted) > 0 {
		sort.SliceStable(downvoted, func(i, j int) bool {
			if !downvoted[i].At.Equal(downvoted[j].At) {
				return downvoted[i].At.After(downvoted[j].At)
			}
			return idNum(downvoted[i].ID) > idNum(downvoted[j].ID)
		})
		if len(downvoted) > 8 {
			downvoted = downvoted[:8]
		}
		tail.WriteString("\n\n### Replies the human downvoted (negative feedback / correction signal)\n\n")
		for _, e := range downvoted {
			fmt.Fprintf(&tail, "- [downvoted] %s: %s\n", e.At.Format("01-02 15:04"), clip(oneLine(e.Text), 240))
			notes := correctionsByTarget[e.ID]
			if len(notes) > 3 {
				notes = notes[len(notes)-3:]
			}
			for _, u := range notes {
				fmt.Fprintf(&tail, "  - human correction (%s): %s\n", u.At.Format("01-02 15:04"), clip(oneLine(u.Text), 240))
			}
		}
	}
	if len(skillItems) > 0 {
		tail.WriteString("\n\n## Dream skill queue\n\n")
		for _, it := range skillItems {
			fmt.Fprintf(&tail, "- %q [%s] %s\n", it.Key, it.Status, clip(oneLine(it.Raw), 240))
		}
	}
	sp.writeDreamNoteMetadata(&tail)
	tail.WriteString("\n\n## Collie's own sessions (index; details in dream/sessions/)\n")

	history.Lock()
	sp.s.loadHistory()
	var sess []*Ended
	for _, h := range history.list {
		if h.Name == routerName && h.Ended.After(since) {
			sess = append(sess, h)
		}
	}
	history.Unlock()
	sort.Slice(sess, func(i, j int) bool { return sess[i].Ended.Before(sess[j].Ended) })
	var parts []dreamSessionPart
	var latestTranscriptSpec contextWindowSpec
	for _, h := range sess {
		path, format := sp.s.findTranscript(h.Kind, "id", h.Session, "", "")
		if path == "" {
			continue
		}
		if sameModelAsRouter {
			if u := contextUsage(path, format, 0); validContextWindowTokens(u.Window) || validContextWindowTokens(u.AutoCompactWindow) {
				latestTranscriptSpec = sanitizeContextWindowSpec(u.Window, u.AutoCompactWindow)
			}
		}
		tr := newTranscript(path, format)
		tr.update()
		var p strings.Builder
		tag := ""
		if h.Unflushed {
			tag = " [unflushed — rotated without memory handover]"
		}
		fmt.Fprintf(&p, "\n### %s (ended %s)%s\n\n", h.Title, h.Ended.Format("01-02 15:04"), tag)
		p.WriteString(formatDreamSessionMessages(tr.msgs))
		parts = append(parts, dreamSessionPart{
			id:        h.Session,
			title:     h.Title,
			ended:     h.Ended,
			text:      p.String(),
			unflushed: h.Unflushed,
		})
	}
	dreamSpec = dreamSpec.mergeFallback(latestTranscriptSpec)
	budget := dreamSessionLogBudgetForSpec(dreamSpec)
	keptItems, omitted := selectDreamSessionPartItems(parts, budget)

	dir := filepath.Join(sp.routerDir(), "dream")
	sessionsDir := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.RemoveAll(sessionsDir); err != nil {
		return err
	}
	if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
		return err
	}

	type dreamShardIndexRow struct {
		idx       string
		title     string
		ended     string
		status    string
		relPath   string
		sizeBytes int
	}
	var shardRows []dreamShardIndexRow
	totalShardBytes := 0
	for i, item := range keptItems {
		idxStr := fmt.Sprintf("%02d", i+1)
		slug := sanitizeDreamSessionSlug(item.id)
		status := "flushed"
		if item.unflushed {
			status = "[unflushed — rotated without memory handover]"
		}
		body := strings.TrimSpace(item.text) + "\n"
		partHeading := fmt.Sprintf("### %s (ended %s)%s", item.title, item.ended.Format("01-02 15:04"), func() string {
			if item.unflushed {
				return " [unflushed — rotated without memory handover]"
			}
			return ""
		}())
		shardHeader := ""
		if !strings.HasPrefix(body, "### ") {
			shardHeader = partHeading + "\n\n"
		}
		shards := splitDreamSessionShards(shardHeader, partHeading, body, dreamSessionShardMaxBytes, dreamSessionShardSoftMax)
		for partIdx, shardBody := range shards {
			fname := fmt.Sprintf("%s-%s.md", idxStr, slug)
			title := item.title
			if len(shards) > 1 {
				fname = fmt.Sprintf("%s-%s-p%d.md", idxStr, slug, partIdx+1)
				title = fmt.Sprintf("%s (part %d/%d)", item.title, partIdx+1, len(shards))
			}
			if err := os.WriteFile(filepath.Join(sessionsDir, fname), []byte(shardBody), 0o600); err != nil {
				return err
			}
			totalShardBytes += len(shardBody)
			shardRows = append(shardRows, dreamShardIndexRow{
				idx:       idxStr,
				title:     title,
				ended:     item.ended.Format("01-02 15:04"),
				status:    status,
				relPath:   "dream/sessions/" + fname,
				sizeBytes: len(shardBody),
			})
		}
	}

	if omitted > 0 {
		fmt.Fprintf(&tail, "\n(%d older sessions left out for length.)\n", omitted)
	}
	if len(parts) == 0 {
		tail.WriteString("\n(no session logs found)\n")
	} else {
		fmt.Fprintf(&tail, "\nSession transcripts are sharded under `dream/sessions/` (budget %s; read on demand, prioritizing `unflushed` sessions).\n\n", formatDreamBytes(budget))
		tail.WriteString("| # | Session | Ended | Status | Path | Size |\n")
		tail.WriteString("| --- | --- | --- | --- | --- | --- |\n")
		for _, row := range shardRows {
			fmt.Fprintf(&tail, "| %s | %s | %s | %s | `%s` | %s |\n",
				row.idx,
				escapeDreamTableCell(clip(oneLine(row.title), 120)),
				row.ended,
				row.status,
				row.relPath,
				formatDreamBytes(row.sizeBytes),
			)
		}
	}

	// Keep dream/input.md strictly <200 KiB even on extreme chat-volume days:
	// trim oldest routine events first so human/Collie chat is preserved, then
	// oldest chat lines only if chat alone exceeds the remaining budget.
	const inputSafetyMargin = 512
	chatBudget := dreamInputMaxBytes - inputSafetyMargin - header.Len() - tail.Len()
	if chatBudget < 0 {
		chatBudget = 0
	}
	entryBytes := func(list []dreamEntryLine) int {
		n := 0
		for _, it := range list {
			n += len(it.line) + 1
		}
		return n
	}
	chatBytes := entryBytes(chatLines)
	evBytes := entryBytes(foldedEvents)
	for len(foldedEvents) > 0 && chatBytes+evBytes > chatBudget {
		evBytes -= len(foldedEvents[0].line) + 1
		foldedEvents = foldedEvents[1:]
		omittedEvents++
	}
	omittedChat := 0
	for len(chatLines) > 0 && chatBytes+evBytes > chatBudget {
		chatBytes -= len(chatLines[0].line) + 1
		chatLines = chatLines[1:]
		omittedChat++
	}

	lines := mergeDreamEntryLines(chatLines, foldedEvents)
	var b strings.Builder
	b.WriteString(header.String())
	if omittedEvents > 0 {
		fmt.Fprintf(&b, "(%d older routine events omitted; human/Collie chat preserved.)\n", omittedEvents)
	}
	if omittedChat > 0 {
		fmt.Fprintf(&b, "(%d older chat lines omitted to keep dream/input.md under 200 KiB.)\n", omittedChat)
	}
	b.WriteString(strings.Join(lines, "\n"))
	b.WriteString(tail.String())

	// On genuinely low-traffic days (total kept session logs <=16 KiB and total
	// input.md stays comfortably under 100 KiB), inline the compact session log
	// below the index table so Dream stays fast and readable in a single pass
	// while still populating dream/sessions/*.md consistently.
	if totalShardBytes > 0 && totalShardBytes <= dreamInlineSessionsMax {
		var inlineBuf strings.Builder
		for _, item := range keptItems {
			inlineBuf.WriteString(item.text)
		}
		if b.Len()+inlineBuf.Len()+64 < dreamInputMaxBytes/2 {
			b.WriteString("\n")
			b.WriteString(inlineBuf.String())
		}
	}

	out := b.String()
	if len(out) >= dreamInputMaxBytes {
		out = trimDreamPrefixUTF8(out, dreamInputMaxBytes-1)
	}
	return os.WriteFile(filepath.Join(dir, "input.md"), []byte(out), 0o600)
}
