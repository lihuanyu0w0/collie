package collie

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type handoffMeta struct {
	SessionID     string    `json:"session_id,omitempty"`
	SourceSession string    `json:"source_session,omitempty"` // legacy alias accepted on read
	AsOfEntryID   string    `json:"as_of_entry_id,omitempty"`
	WrittenAt     time.Time `json:"written_at,omitempty"`
	Consumed      bool      `json:"consumed,omitempty"`
}

func (m handoffMeta) sessionID() string {
	return firstNonEmpty(strings.TrimSpace(m.SessionID), strings.TrimSpace(m.SourceSession))
}

func parseHandoffFile(raw []byte) (handoffMeta, bool, string) {
	s := strings.ToValidUTF8(string(raw), "\ufffd")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var meta handoffMeta
	hasMeta := false
	lines := strings.Split(s, "\n")
	clean := make([]string, 0, len(lines))
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, handoffMetaLinePrefix) && strings.HasSuffix(trimmed, handoffMetaLineSuffix) {
			if !hasMeta {
				payload := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, handoffMetaLinePrefix), handoffMetaLineSuffix))
				var parsed handoffMeta
				if json.Unmarshal([]byte(payload), &parsed) == nil {
					meta = parsed
					hasMeta = true
				}
			}
			continue
		}
		clean = append(clean, ln)
	}
	body := strings.TrimSpace(strings.Join(clean, "\n"))
	return meta, hasMeta, body
}

func clipUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	if maxBytes <= len("…") {
		return ""
	}
	limit := maxBytes - len("…")
	cut := 0
	for i := range s {
		if i > limit {
			break
		}
		cut = i
	}
	return strings.TrimRight(s[:cut], " \t\r\n") + "…"
}

func isHandoffBulletStart(line string) bool {
	t := strings.TrimSpace(line)
	if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "+ ") {
		return true
	}
	i := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	return i > 0 && i+1 < len(t) && (t[i] == '.' || t[i] == ')') && t[i+1] == ' '
}

func isHandoffHeadingLine(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "#")
}

type handoffSection struct {
	heading       string
	priority      int // 3=Decided, 2=Open, 1=Active, 0=other/preamble
	trailingBlank bool
	units         [][]string // atomic whole-line / multi-line bullet units
}

func handoffSectionPriority(line string) (int, bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "## ") {
		return 0, false
	}
	name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(t, "## ")))
	switch {
	case name == "decided" || strings.HasPrefix(name, "decided ") || strings.HasPrefix(name, "decided(") || strings.HasPrefix(name, "decided:") || strings.HasPrefix(name, "decided："):
		return 3, true
	case name == "open" || strings.HasPrefix(name, "open ") || strings.HasPrefix(name, "open(") || strings.HasPrefix(name, "open:") || strings.HasPrefix(name, "open："):
		return 2, true
	case name == "active" || strings.HasPrefix(name, "active ") || strings.HasPrefix(name, "active(") || strings.HasPrefix(name, "active:") || strings.HasPrefix(name, "active："):
		return 1, true
	default:
		return 0, true
	}
}

func renderHandoffSections(sections []handoffSection) string {
	var parts []string
	var seps []bool
	for _, sec := range sections {
		if len(sec.units) == 0 {
			continue
		}
		var lines []string
		if sec.heading != "" {
			lines = append(lines, sec.heading)
		}
		for _, u := range sec.units {
			lines = append(lines, u...)
		}
		parts = append(parts, strings.Join(lines, "\n"))
		seps = append(seps, sec.trailingBlank)
	}
	if len(parts) == 0 {
		return ""
	}
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			if seps[i-1] {
				b.WriteString("\n\n")
			} else {
				b.WriteByte('\n')
			}
		}
		b.WriteString(p)
	}
	return b.String()
}

// clipHandoffBySectionPriority trims oversized ## Decided / ## Open / ## Active
// handoff sheets on whole-bullet boundaries, protecting irreplaceable vetoes
// and guardrails (## Decided > ## Open) ahead of ## Active cues whose live
// workers/cards are already auto-injected in Layer 2.
//
// Drop order:
//  1. Unrecognized/preamble sections (priority 0) down to 0 units.
//  2. Pass 1 (starvation guard): lowest-priority known section with >1 unit
//     (## Active -> ## Open -> ## Decided) so a single oversized section cannot
//     wipe another non-empty section to zero.
//  3. Pass 2 (extreme fallback): lowest-priority remaining non-empty section.
func clipHandoffBySectionPriority(s string, maxBytes int) (string, bool) {
	lines := strings.Split(s, "\n")
	var sections []handoffSection
	cur := handoffSection{priority: 0}
	sawKnown := false
	flushCur := func() {
		if cur.heading != "" || len(cur.units) > 0 {
			sections = append(sections, cur)
		}
	}
	for _, ln := range lines {
		if prio, isH2 := handoffSectionPriority(ln); isH2 {
			flushCur()
			if prio > 0 {
				sawKnown = true
			}
			cur = handoffSection{heading: ln, priority: prio}
			continue
		}
		if strings.TrimSpace(ln) == "" {
			if len(cur.units) > 0 {
				cur.trailingBlank = true
			}
			continue
		}
		cur.trailingBlank = false
		if (strings.HasPrefix(ln, "  ") || strings.HasPrefix(ln, "\t")) && !isHandoffBulletStart(ln) && len(cur.units) > 0 {
			last := len(cur.units) - 1
			cur.units[last] = append(cur.units[last], ln)
			continue
		}
		cur.units = append(cur.units, []string{ln})
	}
	flushCur()
	if !sawKnown {
		return "", false
	}

	const suffix = "\n… (trimmed)"
	limit := maxBytes - len(suffix)
	if limit <= 0 {
		return clipUTF8Bytes(s, maxBytes), true
	}
	for {
		rendered := renderHandoffSections(sections)
		if rendered == "" {
			return "", false
		}
		if len(rendered) <= limit {
			return rendered + suffix, true
		}
		// 1) Shed unknown/preamble sections first (down to 0 units).
		victim := -1
		for i := range sections {
			if sections[i].priority == 0 && len(sections[i].units) > 0 {
				victim = i
			}
		}
		// 2) Pass 1: shed trailing units from the lowest-priority known section
		//    that still holds >1 unit (tie-break: later section in doc order).
		if victim < 0 {
			for i := range sections {
				if len(sections[i].units) <= 1 {
					continue
				}
				if victim < 0 || sections[i].priority <= sections[victim].priority {
					victim = i
				}
			}
		}
		// 3) Pass 2: if every known section is at <=1 unit and still oversized,
		//    drop the lowest-priority remaining non-empty section.
		if victim < 0 {
			for i := range sections {
				if len(sections[i].units) == 0 {
					continue
				}
				if victim < 0 || sections[i].priority <= sections[victim].priority {
					victim = i
				}
			}
		}
		if victim < 0 {
			return "", false
		}
		sections[victim].units = sections[victim].units[:len(sections[victim].units)-1]
	}
}

// clipHandoffLines bounds handoff.md body to <= maxBytes on whole-line / bullet
// boundaries so sentences and file paths are never sliced mid-line. For
// three-section handoff sheets (## Decided / ## Open / ## Active), it trims
// lowest-priority sections first (## Active -> ## Open -> ## Decided, with a
// per-section starvation guard) so irreplaceable vetoes and gotchas survive.
func clipHandoffLines(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	if out, ok := clipHandoffBySectionPriority(s, maxBytes); ok {
		return out
	}
	return clipHandoffLinesPlain(s, maxBytes)
}

func clipHandoffLinesPlain(s string, maxBytes int) string {
	const suffix = "\n… (trimmed)"
	limit := maxBytes - len(suffix)
	if limit <= 0 {
		return clipUTF8Bytes(s, maxBytes)
	}
	lines := strings.Split(s, "\n")
	var kept []string
	used := 0
	droppedAt := len(lines)
	for i, ln := range lines {
		add := len(ln)
		if len(kept) > 0 {
			add++ // '\n'
		}
		if used+add > limit {
			droppedAt = i
			break
		}
		kept = append(kept, ln)
		used += add
	}
	if len(kept) == 0 {
		// Single oversized line without newline in the first limit bytes:
		// prefer a clean word/punctuation boundary in the latter half of limit.
		const inlineSuffix = " … (trimmed)"
		if maxBytes > len(inlineSuffix)+16 {
			ilimit := maxBytes - len(inlineSuffix)
			cut := 0
			for i := range s {
				if i > ilimit {
					break
				}
				cut = i
			}
			head := s[:cut]
			if idx := strings.LastIndexAny(head, " \t;。；，,"); idx > len(head)/2 {
				return strings.TrimRight(head[:idx], " \t") + inlineSuffix
			}
			return strings.TrimRight(head, " \t\r\n") + inlineSuffix
		}
		return clipUTF8Bytes(s, maxBytes)
	}
	// Avoid splitting a multi-line bullet when the first dropped line is an
	// indented continuation of the last kept bullet.
	if droppedAt < len(lines) {
		next := lines[droppedAt]
		if (strings.HasPrefix(next, "  ") || strings.HasPrefix(next, "\t")) && !isHandoffBulletStart(next) {
			j := len(kept) - 1
			for j > 0 && (strings.HasPrefix(kept[j], "  ") || strings.HasPrefix(kept[j], "\t")) && !isHandoffBulletStart(kept[j]) {
				j--
			}
			if j > 0 && isHandoffBulletStart(kept[j]) {
				kept = kept[:j]
			}
		}
	}
	// Strip dangling blank lines or orphan headings at the truncation boundary.
	for len(kept) > 0 && (strings.TrimSpace(kept[len(kept)-1]) == "" || isHandoffHeadingLine(kept[len(kept)-1])) {
		kept = kept[:len(kept)-1]
	}
	if len(kept) == 0 {
		return clipUTF8Bytes(s, maxBytes)
	}
	return strings.Join(kept, "\n") + suffix
}

func (sp *Super) sanitizeHandoffBody(body string, maxBytes int) string {
	body = strings.ToValidUTF8(body, "\ufffd")
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	body = sanitizeUpdateErr(redactApprovalTokens(redactPluginText(sp.secrets, body)))
	body = strings.ReplaceAll(body, sessionStartHandoffEndMarker, "--- end handoff notes (escaped) ---")
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	return clipHandoffLines(body, maxBytes)
}

const lastHandoverSessionKVKey = "last_handover_session"

func (sp *Super) loadLastHandoverSessionLocked() string {
	if sp == nil || sp.st == nil {
		return ""
	}
	if !sp.lastHandoverSessionLoaded {
		sp.lastHandoverSessionLoaded = true
		if strings.TrimSpace(sp.lastHandoverSession) == "" && sp.st.routerKV != nil {
			sp.lastHandoverSession = strings.TrimSpace(sp.st.routerKV[lastHandoverSessionKVKey])
		}
	}
	return strings.TrimSpace(sp.lastHandoverSession)
}

func (sp *Super) setLastHandoverSessionLocked(sess string) {
	if sp == nil || sp.st == nil {
		return
	}
	sess = strings.TrimSpace(sess)
	sp.lastHandoverSessionLoaded = true
	sp.lastHandoverSession = sess
	sp.setRouterKVLocked(lastHandoverSessionKVKey, sess)
}

// readBoundedHeadFile reads at most maxReadBytes from the start of path so
// leading metadata headers are never truncated away by a tail seek on an
// oversized file.
func readBoundedHeadFile(path string, maxReadBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if maxReadBytes <= 0 {
		return nil, nil
	}
	return io.ReadAll(io.LimitReader(f, maxReadBytes))
}

func markHandoffFileConsumed(path string, now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	var meta handoffMeta
	if raw, err := readBoundedHeadFile(path, 16<<10); err == nil && len(raw) > 0 {
		if parsed, ok, _ := parseHandoffFile(raw); ok {
			meta = parsed
		}
	}
	meta.Consumed = true
	if meta.WrittenAt.IsZero() {
		meta.WrittenAt = now.UTC().Truncate(time.Second)
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return
	}
	content := []byte(handoffMetaLinePrefix + " " + string(metaJSON) + " " + handoffMetaLineSuffix + "\n")
	if err := writeFileAtomic(path, content, 0o600); err != nil {
		// Fall back to direct in-place truncation/overwrite when directory write
		// permission prevents unlink/rename (e.g. 0500 directory with 0600 file).
		if werr := os.WriteFile(path, content, 0o600); werr != nil {
			log.Printf("handoff mark consumed %s: atomic=%v direct=%v", path, err, werr)
		}
	}
}

func (sp *Super) clearStaleHandoffFile() {
	if sp == nil || strings.TrimSpace(sp.dir) == "" {
		return
	}
	p := filepath.Join(sp.memDir(), handoffRelPath)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return
	}
	if rerr := os.Remove(p); rerr != nil && !os.IsNotExist(rerr) {
		log.Printf("handoff remove %s failed, persisting consumed marker: %v", p, rerr)
		markHandoffFileConsumed(p, sp.now())
	}
}

// consumeHandoffFile cleans up memory/handoff.md immediately after the fresh
// router session receives Turn 1 so temporary handoff notes are strictly
// one-shot and can never leak across later restarts or rotations. If file
// removal fails, Consumed: true is persisted on disk and last_handover_session
// is cleared in SQLite KV so re-injection is impossible.
func (sp *Super) consumeHandoffFile() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	sp.setLastHandoverSessionLocked("")
	sp.mu.Unlock()
	sp.clearStaleHandoffFile()
	sp.flush()
}

func isEmptyHandoffPlaceholderLine(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return true
	}
	if strings.HasPrefix(t, "```") {
		return false
	}
	if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "+ ") {
		t = strings.TrimSpace(t[2:])
	} else {
		i := 0
		for i < len(t) && t[i] >= '0' && t[i] <= '9' {
			i++
		}
		if i > 0 && i+1 < len(t) && (t[i] == '.' || t[i] == ')') && t[i+1] == ' ' {
			t = strings.TrimSpace(t[i+2:])
		}
	}
	t = strings.Trim(strings.ToLower(t), "()（）[]【】.。!！,，;；:：`'\" ")
	switch t {
	case "", "-", "—", "--", "none", "n/a", "na", "nil", "null", "nothing", "nothing new", "no updates", "no new items",
		"无", "暂无", "无新增", "略":
		return true
	}
	return false
}

func isTrivialHandoverAck(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	if len(s) > 240 {
		return false
	}
	for _, ln := range strings.Split(s, "\n") {
		if isHandoffHeadingLine(ln) || isHandoffBulletStart(ln) {
			return false
		}
	}
	norm := strings.ToLower(strings.Trim(oneLine(s), ".。!！?？~～`\"' "))
	switch norm {
	case "", "ok", "okay", "done", "ack", "acknowledged", "got it", "understood", "noted", "roger",
		"copy", "copy that", "sure", "yes", "yep", "all set", "all good", "sounds good", "no problem", "will do",
		"none", "n/a", "na", "nothing", "nothing new", "nothing to hand off", "nothing to handoff", "nothing to add",
		"no handoff", "no handoff needed", "no handoff notes", "no delta", "no delta notes", "no updates", "no new updates",
		"no unsaved context", "no extra context", "no new context", "handover complete", "handover done",
		"handoff complete", "handoff done", "saved", "updated", "all saved", "ready", "ready for handover",
		"ready to restart", "ready for restart",
		"好", "好的", "好哒", "行", "可以", "收到", "已收到", "收到啦", "明白", "明白了", "了解", "了解了",
		"知道", "知道了", "没问题", "好的，收到", "好的,收到", "收到，明白", "收到,明白", "收到，无新增", "收到,无新增",
		"无", "没有", "暂无", "完成", "已完成", "已保存", "已交接", "交接完成", "已更新", "已同步",
		"无新增", "无更新", "无新增交接内容", "无新增交接事项", "无需交接", "无额外交接内容",
		"没有新增内容", "没有需要交接的内容", "已准备好交接", "可以重启":
		return true
	}
	if !strings.Contains(s, "\n") && len(s) <= 120 {
		for _, prefix := range []string{
			"done.", "done,", "handover complete", "handover done", "handoff complete", "handoff done",
			"nothing to hand off", "nothing to handoff", "no unsaved ", "no extra handoff",
			"no additional handoff", "no delta ", "nothing new to hand off",
			"无新增交接", "无额外交接", "无需交接", "没有需要交接", "没有新增交接",
		} {
			if strings.HasPrefix(norm, prefix) {
				return true
			}
		}
	}
	return false
}

func isMarkdownFenceOpen(line string) bool {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "```") {
		return false
	}
	lang := strings.TrimSpace(strings.TrimPrefix(t, "```"))
	for _, r := range lang {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// unwrapHandoffMarkdownFence unwraps a markdown code fence wrapping the handoff
// notes — both when the entire reply is fenced and when brief conversational
// preamble precedes a fenced handoff block containing ## Decided/Open/Active
// (avoiding a dangling closing "```" line after preamble stripping).
func unwrapHandoffMarkdownFence(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) < 3 {
		return s
	}
	if isMarkdownFenceOpen(lines[0]) && strings.TrimSpace(lines[len(lines)-1]) == "```" {
		inner := lines[1 : len(lines)-1]
		hasInnerFence := false
		for _, ln := range inner {
			if strings.HasPrefix(strings.TrimSpace(ln), "```") {
				hasInnerFence = true
				break
			}
		}
		if !hasInnerFence {
			return strings.TrimSpace(strings.Join(inner, "\n"))
		}
	}
	openIdx := -1
	for i, ln := range lines {
		if prio, isH2 := handoffSectionPriority(ln); isH2 && prio > 0 {
			// A recognized heading appeared outside any fence; keep inline code blocks intact.
			break
		}
		if isMarkdownFenceOpen(ln) {
			openIdx = i
			break
		}
	}
	if openIdx >= 0 {
		closeIdx := -1
		for i := len(lines) - 1; i > openIdx; i-- {
			if strings.TrimSpace(lines[i]) == "```" {
				closeIdx = i
				break
			}
		}
		if closeIdx > openIdx+1 {
			inner := lines[openIdx+1 : closeIdx]
			for _, ln := range inner {
				if prio, isH2 := handoffSectionPriority(ln); isH2 && prio > 0 {
					return strings.TrimSpace(strings.Join(inner, "\n"))
				}
			}
		}
	}
	return s
}

// extractHandoffBodyFromReply extracts clean delta handoff notes from the
// router's final plain-text handover reply: unwraps an outer/prefixed markdown
// fence, drops conversational preamble before recognized ## Decided/Open/Active
// headings, omits placeholder-only sections, and filters trivial ack replies.
func extractHandoffBodyFromReply(raw string) string {
	s := strings.ToValidUTF8(raw, "\ufffd")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = unwrapHandoffMarkdownFence(s)
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	firstKnown := -1
	for i, ln := range lines {
		if prio, isH2 := handoffSectionPriority(ln); isH2 && prio > 0 {
			firstKnown = i
			break
		}
	}
	if firstKnown >= 0 {
		type sec struct {
			heading string
			lines   []string
		}
		var secs []sec
		var cur *sec
		inFence := false
		for _, ln := range lines[firstKnown:] {
			trimmed := strings.TrimSpace(ln)
			if strings.HasPrefix(trimmed, "```") {
				inFence = !inFence
				if cur != nil {
					cur.lines = append(cur.lines, ln)
				}
				continue
			}
			if !inFence {
				if _, isH2 := handoffSectionPriority(ln); isH2 {
					secs = append(secs, sec{heading: trimmed})
					cur = &secs[len(secs)-1]
					continue
				}
			}
			if cur != nil {
				cur.lines = append(cur.lines, ln)
			}
		}
		var kept []string
		for _, sc := range secs {
			var bodyLines []string
			hasSubstantive := false
			secInFence := false
			for _, ln := range sc.lines {
				trimmed := strings.TrimSpace(ln)
				if strings.HasPrefix(trimmed, "```") {
					secInFence = !secInFence
					hasSubstantive = true
					bodyLines = append(bodyLines, ln)
					continue
				}
				if secInFence {
					hasSubstantive = true
					bodyLines = append(bodyLines, ln)
					continue
				}
				if trimmed == "" {
					if len(bodyLines) > 0 && bodyLines[len(bodyLines)-1] != "" {
						bodyLines = append(bodyLines, "")
					}
					continue
				}
				if !isEmptyHandoffPlaceholderLine(ln) {
					hasSubstantive = true
					bodyLines = append(bodyLines, ln)
				}
			}
			for len(bodyLines) > 0 && bodyLines[len(bodyLines)-1] == "" {
				bodyLines = bodyLines[:len(bodyLines)-1]
			}
			if !hasSubstantive || len(bodyLines) == 0 {
				continue
			}
			kept = append(kept, sc.heading+"\n"+strings.Join(bodyLines, "\n"))
		}
		return strings.TrimSpace(strings.Join(kept, "\n\n"))
	}
	if isTrivialHandoverAck(s) {
		return ""
	}
	return s
}

// finalizeHandoffFile validates, redacts, bounds (<= 8 KiB), and stamps
// metadata onto memory/handoff.md after a handover completes.
//
// Resolution order:
//  1. Fresh disk write: if memory/handoff.md exists and was written/modified
//     during this handover (hash differs from h.preHandoffHash), use it
//     (backward-compatible fallback for tools/tests that write handoff.md).
//  2. Direct plain-text capture: otherwise, remove any untouched stale disk
//     file and capture the handover turn's final non-interim assistant reply
//     from the local structured transcript (0 extra tool calls).
//
// Returns final file byte size (0 if absent/empty).
func (sp *Super) finalizeHandoffFile(h *handover, now time.Time) int {
	if sp == nil || strings.TrimSpace(sp.dir) == "" {
		return 0
	}
	path := filepath.Join(sp.memDir(), handoffRelPath)
	curSess := ""
	if h != nil {
		curSess = strings.TrimSpace(h.session)
	}
	body := ""
	staleDisk := false
	if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() {
		if h != nil && h.preHandoffHash != "" && handoffFileHashHex(path) == h.preHandoffHash {
			staleDisk = true
		} else if raw, rerr := readBoundedHeadFile(path, 64<<10); rerr == nil {
			meta, hasMeta, parsedBody := parseHandoffFile(raw)
			if hasMeta {
				// Fail-closed on Hub-stamped headers: never re-stamp a consumed,
				// empty-session, or foreign-session disk file as a fresh handoff.
				metaSess := meta.sessionID()
				if meta.Consumed || metaSess == "" || curSess == "" || metaSess != curSess {
					staleDisk = true
				} else {
					body = parsedBody
				}
			} else {
				body = parsedBody
			}
		}
	}
	if body == "" {
		if staleDisk {
			sp.clearStaleHandoffFile()
		}
		body = sp.extractHandoverReplyFromTranscript(h)
	}
	if body == "" {
		sp.clearStaleHandoffFile()
		return 0
	}
	asOf := ""
	sp.mu.Lock()
	if sp.st != nil && len(sp.st.Entries) > 0 {
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			if sp.st.Entries[i] != nil && sp.st.Entries[i].ID != "" {
				asOf = sp.st.Entries[i].ID
				break
			}
		}
	}
	sp.mu.Unlock()
	srcSess := ""
	if h != nil {
		srcSess = strings.TrimSpace(h.session)
	}
	if now.IsZero() {
		now = time.Now()
	}
	meta := handoffMeta{
		SessionID:   srcSess,
		AsOfEntryID: asOf,
		WrittenAt:   now.UTC().Truncate(time.Second),
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return 0
	}
	header := handoffMetaLinePrefix + " " + string(metaJSON) + " " + handoffMetaLineSuffix + "\n"
	bodyBudget := handoffMaxBytes - len(header) - 1
	if bodyBudget < 64 {
		return 0
	}
	cleanBody := sp.sanitizeHandoffBody(body, bodyBudget)
	if cleanBody == "" {
		_ = os.Remove(path)
		return 0
	}
	finalContent := header + cleanBody + "\n"
	if err := writeFileAtomic(path, []byte(finalContent), 0o600); err != nil {
		return 0
	}
	return len(finalContent)
}

// readValidatedHandoff reads memory/handoff.md fail-closed: it reads from the
// head of the file (so metadata at offset 0 is never truncated away) and
// strictly requires a stamped header, Consumed == false, a valid non-zero
// WrittenAt within the 2h TTL, and an exact non-empty session_id match against
// expectedPrevSession. Returns "" silently on any missing, stale, consumed,
// malformed, or mismatched file.
func (sp *Super) readValidatedHandoff(memDir, expectedPrevSession string, now time.Time) string {
	if sp == nil || strings.TrimSpace(memDir) == "" {
		return ""
	}
	expectedPrevSession = strings.TrimSpace(expectedPrevSession)
	if expectedPrevSession == "" {
		return ""
	}
	path := filepath.Join(memDir, handoffRelPath)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return ""
	}
	raw, err := readBoundedHeadFile(path, 16<<10)
	if err != nil || len(raw) == 0 {
		return ""
	}
	meta, hasMeta, body := parseHandoffFile(raw)
	if !hasMeta || meta.Consumed || body == "" {
		return ""
	}
	if now.IsZero() {
		now = sp.now()
	}
	if meta.WrittenAt.IsZero() || now.Sub(meta.WrittenAt) > handoffMaxAge || meta.WrittenAt.Sub(now) > 5*time.Minute {
		return ""
	}
	sid := meta.sessionID()
	if sid == "" || sid != expectedPrevSession {
		return ""
	}
	cleanBody := sp.sanitizeHandoffBody(body, handoffMaxBytes)
	if cleanBody == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(sessionStartHandoffStartMarker)
	b.WriteByte('\n')
	tags := []string{"session_id=" + sid}
	if meta.AsOfEntryID != "" {
		tags = append(tags, "as_of_entry_id="+meta.AsOfEntryID)
	}
	fmt.Fprintf(&b, "(%s)\n", strings.Join(tags, ", "))
	b.WriteString(cleanBody)
	b.WriteByte('\n')
	b.WriteString(sessionStartHandoffEndMarker)
	b.WriteByte('\n')
	return b.String()
}
