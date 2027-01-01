package collie

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func (sp *Super) addEntryLocked(role, thread, text, ref, tone string) *Entry {
	return sp.addEntryReplyLocked(role, thread, text, ref, tone, nil, nil, false)
}

// addSilentEntryLocked records an Entry in the local timeline without queuing
// any external push notifications (Lark/Feishu/webhook). Used by offline
// background maintenance such as nightly dreaming so it never wakes the human.
func (sp *Super) addSilentEntryLocked(role, thread, text, ref, tone string) *Entry {
	e := &Entry{ID: sp.st.nextID("e"), Role: role, Thread: thread, Text: text, At: time.Now(), Ref: ref, Tone: tone}
	sp.st.Entries = append(sp.st.Entries, e)
	sp.changedLocked()
	return e
}

func (sp *Super) addEntryReLocked(role, thread, text, ref, tone string, re *Quote) *Entry {
	return sp.addEntryReplyLocked(role, thread, text, ref, tone, re, nil, false)
}

func (sp *Super) addEntryReplyLocked(role, thread, text, ref, tone string, re *Quote, opts []string, check bool, files ...string) *Entry {
	e := &Entry{ID: sp.st.nextID("e"), Role: role, Thread: thread, Text: text, At: time.Now(), Ref: ref, Tone: tone, Re: re, Options: opts, Files: files, Check: check}
	sp.publishEntryLocked(e, false)
	return e
}

func (sp *Super) publishEntryLocked(e *Entry, externalOrigin bool) {
	if e.Role == "event" && isWorkerEntryRef(e.Ref) && sp.st != nil {
		if w := sp.st.Workers[e.Ref]; w != nil {
			e.WorkerID = w.ID
			if tp := sp.workerTopicLocked(e.Ref); tp != "" {
				e.Topic = tp
			}
			if e.replyChannel == "" {
				e.replyChannel = sp.resolveWorkerIMChannelLocked(w, 0)
			}
		}
	}
	if n := len(sp.st.Entries); n > 0 && idNum(e.ID) > 0 && idNum(e.ID) < idNum(sp.st.Entries[n-1].ID) {
		pos := n
		for pos > 0 && sp.st.Entries[pos-1] != nil && idNum(sp.st.Entries[pos-1].ID) > idNum(e.ID) {
			pos--
		}
		sp.st.Entries = append(sp.st.Entries, nil)
		copy(sp.st.Entries[pos+1:], sp.st.Entries[pos:])
		sp.st.Entries[pos] = e
	} else {
		sp.st.Entries = append(sp.st.Entries, e)
	}
	if entryInThread(e, mainThread) && (e.Role == "user" || e.Role == "collie") {
		sp.reviveClosedTopicForEntryLocked(e)
	}
	if e.Role == "collie" && e.ID != "" && (len(cleanOptions(e.Options)) > 0 || e.Check) {
		sp.trackPendingLocked(e.ID)
	}
	if e.Role == "collie" || e.Tone == "blocked" || e.Tone == "error" {
		ext := externalOrigin || isExternalQuote(e.Re) || e.replyChannel != ""
		if sp.queueNotifyWithOriginLocked(e.Role, e.Text, e.Tone, e.Re, e.Check, ext, e.Options...) {
			idx := len(sp.notifyBuf) - 1
			sp.notifyBuf[idx].entryID = e.ID
			sp.notifyBuf[idx].topic = sp.effectiveEntryTopicDisplayLocked(e)
			sp.notifyBuf[idx].workerLabel = sp.effectiveEntryWorkerLabelLocked(e)
			sp.notifyBuf[idx].targetChannel = e.replyChannel
		}
	}
	sp.changedLocked()
}

const (
	maxReplyOptions           = 6
	maxReplyOptionRunes       = 240
	maxReplySuggestRunes      = 80
	maxReplyFiles             = 12
	topicInputMaxRunes        = 40
	sayDedupTTL               = 2 * time.Minute
	maxSayDedup               = 512
	replyBackfillWorkerMaxAge = 90 * time.Second
	// autoSourceReMaxAge bounds how old the human's latest external chat:main
	// message may be for an unquoted Collie reply (`collie reply` without --re)
	// to automatically inherit its quote so the UI Copy & open button resolves.
	autoSourceReMaxAge = time.Hour
)

func isWorkerNameBoundaryBlock(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_'
}

func replyMentionsWorkerName(text, name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || text == "" {
		return false
	}
	for off := 0; off < len(text); {
		idx := strings.Index(text[off:], name)
		if idx < 0 {
			return false
		}
		start := off + idx
		end := start + len(name)
		leftOK := start == 0 || !isWorkerNameBoundaryBlock(text[start-1])
		rightOK := end == len(text) || !isWorkerNameBoundaryBlock(text[end])
		if leftOK && rightOK {
			return true
		}
		off = start + 1
	}
	return false
}

// backfillMentionedBareWorkersLocked closes attribution gaps when the router
// spawns a recent worker without --topic/--origin (or hits the multi-topic
// ambiguity guard) and then explicitly names that worker in a same-turn reply,
// or replies directly to/mentioning a recently-reported done (non-gone) worker.
// Existing Topic/OriginEntry values are never overwritten and conflicting
// topics are never bridged.
func (sp *Super) backfillMentionedBareWorkersLocked(thread, text, replyTopic, replyOrigin, reWorker string, now time.Time) bool {
	if sp == nil || sp.st == nil || (text == "" && strings.TrimSpace(reWorker) == "") {
		return false
	}
	replyTopic = cleanTopic(replyTopic)
	replyOrigin = strings.TrimSpace(replyOrigin)
	reWorker = strings.TrimSpace(reWorker)
	if replyTopic == "" && replyOrigin == "" {
		return false
	}
	wantThread := normalizeThreadID(thread)
	replyTopicKey := normalizeTopicKey(replyTopic)
	changed := false
	topicChanged := false
	spawnTopicTargets := map[string]*Worker{}
	for _, w := range sp.st.Workers {
		if w == nil || w.Name == "" || normalizeThreadID(w.Thread) != wantThread {
			continue
		}
		if w.Status == "gone" {
			continue
		}
		curTopic := cleanTopic(w.Topic)
		curOrigin := strings.TrimSpace(w.OriginEntry)
		if curTopic != "" && curOrigin != "" {
			continue
		}
		if curTopic != "" && replyTopicKey != "" && normalizeTopicKey(curTopic) != replyTopicKey {
			continue
		}
		if curOrigin != "" && replyTopicKey != "" {
			if orig := sp.findEntryLocked(curOrigin); orig != nil {
				if ot := cleanTopic(orig.Topic); ot != "" && normalizeTopicKey(ot) != replyTopicKey {
					continue
				}
			}
		}
		isReWorker := reWorker != "" && w.Name == reWorker
		if !isReWorker {
			recent := false
			if !w.CreatedAt.IsZero() {
				age := now.Sub(w.CreatedAt)
				if age >= -5*time.Second && age <= replyBackfillWorkerMaxAge {
					recent = true
				}
			}
			if !recent && w.Status == "done" && !w.ReportAt.IsZero() {
				reportAge := now.Sub(w.ReportAt)
				if reportAge >= -5*time.Second && reportAge <= replyBackfillWorkerMaxAge {
					recent = true
				}
			}
			if !recent {
				continue
			}
			if !replyMentionsWorkerName(text, w.Name) {
				continue
			}
		}
		wChanged := false
		if curTopic == "" && replyTopic != "" {
			w.Topic = replyTopic
			wChanged = true
			topicChanged = true
			spawnTopicTargets[w.Name] = w
		}
		if curOrigin == "" && replyOrigin != "" {
			w.OriginEntry = replyOrigin
			wChanged = true
		}
		if wChanged {
			changed = true
		}
	}
	if len(spawnTopicTargets) > 0 {
		for i := len(sp.st.Entries) - 1; i >= 0; i-- {
			ent := sp.st.Entries[i]
			if ent == nil || ent.Role != "event" || ent.Tone != "spawn" {
				continue
			}
			w := spawnTopicTargets[ent.Ref]
			if w == nil || cleanTopic(ent.Topic) != "" {
				continue
			}
			if w.ID != "" && ent.WorkerID != "" && ent.WorkerID != w.ID {
				continue
			}
			if !ent.At.IsZero() && ent.At.Before(w.CreatedAt.Add(-5*time.Second)) {
				continue
			}
			cp := *ent
			cp.Topic = replyTopic
			sp.st.Entries[i] = &cp
			if sp.entryCache != nil {
				if _, ok := sp.entryCache[ent.ID]; ok {
					sp.entryCache[ent.ID] = &cp
				}
			}
			changed = true
		}
	}
	if changed {
		sp.changedLocked()
	}
	return topicChanged
}

func cleanOptions(raw []string) []string {
	var out []string
	for _, s := range raw {
		s = oneLine(s)
		if r := []rune(s); len(r) > maxReplyOptionRunes {
			s = strings.TrimSpace(string(r[:maxReplyOptionRunes]))
		}
		if s == "" || slices.Contains(out, s) {
			continue
		}
		out = append(out, s)
		if len(out) >= maxReplyOptions {
			break
		}
	}
	return out
}

func cleanSuggest(raw string) string {
	s := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	s = oneLine(s)
	if s == "" {
		return ""
	}
	for _, pair := range [][2]string{
		{`"`, `"`},
		{`'`, `'`},
		{"\u201c", "\u201d"},
		{"\u2018", "\u2019"},
		{"\u300c", "\u300d"},
	} {
		if strings.HasPrefix(s, pair[0]) && strings.HasSuffix(s, pair[1]) && len(s) > len(pair[0])+len(pair[1]) {
			inner := strings.TrimSpace(s[len(pair[0]) : len(s)-len(pair[1])])
			if inner != "" && !strings.Contains(inner, pair[0]) && !strings.Contains(inner, pair[1]) {
				s = inner
				break
			}
		}
	}
	if r := []rune(s); len(r) > maxReplySuggestRunes {
		s = strings.TrimSpace(string(r[:maxReplySuggestRunes]))
	}
	return s
}

func cleanFiles(raw []string) []string {
	var out []string
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" || strings.ContainsAny(s, "\r\n\x00") || slices.Contains(out, s) {
			continue
		}
		out = append(out, s)
		if len(out) >= maxReplyFiles {
			break
		}
	}
	return out
}

// ---------------------------------------------------------------- router tool guardrails

var externalChannelRoutingTagRe = regexp.MustCompile(
	`(?i)(?:\[|【)\s*(?:` +
		`群只读反馈` +
		`|受控回群(?:指引)?` +
		`|(?:好?狗友|好友边牧)来信` +
		`|模式[:：]\s*(?:无在线订阅\s*Agent[，,]?\s*降级为)?只读调研建议` +
		`|(?:(?:collie\s+|friend\s+collie\s+)?pal|peer)\s+mail` +
		`|(?:(?:feishu|lark)\s+)?(?:read[- ]?only\s+)?group\s+(?:read[- ]?only\s+)?feedback` +
		`|(?:feishu|lark)\s+read[- ]?only\s+feedback` +
		`|read[- ]?only\s+feedback` +
		`|controlled\s+group\s+reply` +
		`|mode[:：]\s*read[- ]?only\s+advise` +
		`)(?:\s*[\]】]|[\s·:：\-—–|/….,][^\r\n\]】]*[\]】])`,
)

func stripInlineBackticks(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		j := i
		for j < len(line) && line[j] == '`' {
			j++
		}
		ticks := j - i
		closeEnd := -1
		for k := j; k < len(line); {
			if line[k] != '`' {
				k++
				continue
			}
			m := k
			for m < len(line) && line[m] == '`' {
				m++
			}
			if m-k == ticks {
				closeEnd = m
				break
			}
			k = m
		}
		if closeEnd >= 0 {
			b.WriteByte(' ')
			i = closeEnd
		} else {
			b.WriteString(line[i:j])
			i = j
		}
	}
	return b.String()
}

func stripMarkdownCodeSpans(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	inFence := false
	var fenceChar byte
	fenceLen := 0
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if !inFence {
			if len(trim) >= 3 && (trim[0] == '`' || trim[0] == '~') {
				ch := trim[0]
				n := 0
				for n < len(trim) && trim[n] == ch {
					n++
				}
				if n >= 3 && (ch == '~' || !strings.ContainsRune(trim[n:], '`')) {
					inFence = true
					fenceChar = ch
					fenceLen = n
					continue
				}
			}
			out = append(out, stripInlineBackticks(line))
		} else if len(trim) >= fenceLen && trim[0] == fenceChar {
			n := 0
			for n < len(trim) && trim[n] == fenceChar {
				n++
			}
			if n >= fenceLen && strings.TrimSpace(trim[n:]) == "" {
				inFence = false
			}
		}
	}
	return strings.Join(out, "\n")
}

// findExternalChannelRoutingTag scans a worker brief or send payload for copied
// router-only external channel routing tags (Feishu group feedback, Pal mail,
// GitForge read-only advise headers, and their English forms), ignoring code
// spans/fences and Markdown links.
func findExternalChannelRoutingTag(text string) string {
	cleaned := stripMarkdownCodeSpans(text)
	for _, loc := range externalChannelRoutingTagRe.FindAllStringIndex(cleaned, -1) {
		// Skip Markdown links like [Group feedback](https://...).
		if loc[1] < len(cleaned) && cleaned[loc[1]] == '(' {
			continue
		}
		return cleaned[loc[0]:loc[1]]
	}
	return ""
}

// validateWorkerBrief rejects router-only external channel routing headers
// accidentally copied verbatim into `collie spawn` or `collie send`.
func validateWorkerBrief(text string) error {
	if tag := findExternalChannelRoutingTag(text); tag != "" {
		return fmt.Errorf(
			"brief contains copied external channel routing tag %q; remove router-only channel wrappers and write a self-contained worker brief (goal, context, constraints, done criteria; wrap literal tag names in backticks if referencing them in code)",
			clip(oneLine(tag), 64),
		)
	}
	return nil
}

// validateReplyCheckOptExclusion enforces mutual exclusion between --check
// (pure offline wrap-up) and --opt (actionable buttons that wake Collie).
func validateReplyCheckOptExclusion(check bool, options []string) error {
	if check && len(options) > 0 {
		return fmt.Errorf("--check and --opt cannot be used together (use --check alone for a pure offline finish needing no Collie follow-up, or --opt alone when Collie should act on the human's pick)")
	}
	return nil
}

const (
	topicDatePattern = `(?:` +
		`20\d{2}[-/.](?:1[0-2]|0?[1-9])[-/.](?:3[01]|[12]\d|0?[1-9])` +
		`|20\d{2}(?:1[0-2]|0[1-9])(?:3[01]|[12]\d|0[1-9])` +
		`|20\d{2}-?[Ww](?:5[0-3]|[1-4]\d|0?[1-9])` +
		`|(?:1[0-2]|0?[1-9])[-/](?:3[01]|[12]\d|0?[1-9])(?:[-/]20\d{2})?` +
		`|(?:20\d{2}年)?(?:1[0-2]|0?[1-9])月(?:3[01]|[12]\d|0?[1-9])[日号]` +
		`|(?:[Jj]an(?:uary)?|[Ff]eb(?:ruary)?|[Mm]ar(?:ch)?|[Aa]pr(?:il)?|[Mm]ay|[Jj]un(?:e)?|[Jj]ul(?:y)?|[Aa]ug(?:ust)?|[Ss]ep(?:t(?:ember)?)?|[Oo]ct(?:ober)?|[Nn]ov(?:ember)?|[Dd]ec(?:ember)?)\.?\s+(?:3[01]|[12]\d|0?[1-9])(?:st|nd|rd|th)?(?:,\s*20\d{2})?` +
		`)`
	topicTimePattern = `(?:2[0-3]|1\d|0?\d):[0-5]\d(?::[0-5]\d)?(?:\s*[AaPp][Mm])?`
)

var topicDateTimeExprRe = regexp.MustCompile(`^(?:` + topicDatePattern + `(?:\s+` + topicTimePattern + `)?|` + topicTimePattern + `)`)

func cleanTopicSpaces(s string) string {
	if s == "" {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func trimTopicPrefixSeparators(s string) string {
	return strings.TrimLeft(s, " \t-–—:：·|/_、，,")
}

func isTopicPrefixBoundary(rest string) bool {
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	if strings.ContainsRune(" \t-–—:：·|/_、，,", r) {
		return true
	}
	return r >= 0x80 && !unicode.IsDigit(r)
}

func stripLeadingTopicDateTime(s string) (string, bool) {
	cur := strings.TrimSpace(s)
	stripped := false
	for pass := 0; pass < 3 && cur != ""; pass++ {
		var closeStr string
		var openLen int
		switch {
		case strings.HasPrefix(cur, "["):
			closeStr, openLen = "]", 1
		case strings.HasPrefix(cur, "("):
			closeStr, openLen = ")", 1
		case strings.HasPrefix(cur, "【"):
			closeStr, openLen = "】", len("【")
		case strings.HasPrefix(cur, "（"):
			closeStr, openLen = "）", len("（")
		}
		if openLen > 0 {
			if idx := strings.Index(cur[openLen:], closeStr); idx > 0 {
				inner := strings.TrimSpace(cur[openLen : openLen+idx])
				if loc := topicDateTimeExprRe.FindStringIndex(inner); loc != nil && loc[1] == len(inner) {
					cur = trimTopicPrefixSeparators(cur[openLen+idx+len(closeStr):])
					stripped = true
					continue
				}
			}
		}
		loc := topicDateTimeExprRe.FindStringIndex(cur)
		if loc == nil {
			break
		}
		rest := cur[loc[1]:]
		if !isTopicPrefixBoundary(rest) {
			break
		}
		cur = trimTopicPrefixSeparators(rest)
		stripped = true
	}
	return strings.TrimSpace(cur), stripped
}

// normalizeTopicInput cleans an explicit --topic value from CLI/API callers:
// collapses control characters/whitespace, silently strips leading date/time
// prefixes (rejecting pure date/time topics), and enforces topicInputMaxRunes.
func normalizeTopicInput(raw string) (topic string, err error) {
	orig := cleanTopicSpaces(raw)
	if orig == "" {
		return "", nil
	}
	cleaned, stripped := stripLeadingTopicDateTime(orig)
	if stripped && cleaned == "" {
		return "", fmt.Errorf("--topic %q contains only a date/time; pass a short fixed title without a date/time prefix", orig)
	}
	if n := utf8.RuneCountInString(cleaned); n > topicInputMaxRunes {
		return "", fmt.Errorf("--topic is too long (%d chars, max %d); pass a concise title (4–12 CJK chars or a few English words)", n, topicInputMaxRunes)
	}
	return cleaned, nil
}

func (sp *Super) lookupSayDedupLocked(id string, now time.Time) (sayReceipt, bool) {
	if id == "" || len(sp.sayDedup) == 0 {
		return sayReceipt{}, false
	}
	r, ok := sp.sayDedup[id]
	if !ok {
		return sayReceipt{}, false
	}
	if now.Sub(r.at) > sayDedupTTL {
		delete(sp.sayDedup, id)
		return sayReceipt{}, false
	}
	return r, true
}

func (sp *Super) recordSayDedupLocked(id, entryID, triggerID string, now time.Time) {
	if id == "" {
		return
	}
	if sp.sayDedup == nil {
		sp.sayDedup = map[string]sayReceipt{}
	}
	for k, v := range sp.sayDedup {
		if now.Sub(v.at) > sayDedupTTL {
			delete(sp.sayDedup, k)
		}
	}
	for len(sp.sayDedup) >= maxSayDedup {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range sp.sayDedup {
			if oldestKey == "" || v.at.Before(oldestAt) {
				oldestKey, oldestAt = k, v.at
			}
		}
		if oldestKey == "" {
			break
		}
		delete(sp.sayDedup, oldestKey)
	}
	sp.sayDedup[id] = sayReceipt{entry: entryID, trigger: triggerID, at: now}
}

// Reply posts Collie's message to a conversation thread, with optional quote,
// quick-reply buttons or --check review flag, and returns any soft warning for the CLI.
func (sp *Super) Reply(thread, text, reID string, options []string, check ...bool) (*Entry, string) {
	chk := len(check) > 0 && check[0]
	return sp.ReplyFiles(thread, text, reID, options, chk, nil)
}

// ReplyFiles posts Collie's message with optional attached deliverable file paths.
func (sp *Super) ReplyFiles(thread, text, reID string, options []string, check bool, files []string) (*Entry, string) {
	return sp.ReplyWithSource(thread, text, reID, options, check, files, SourceMeta{})
}

// ReplyWithSource posts Collie's message with optional deliverable file paths,
// external source badge metadata (source_label + http(s):// or native app scheme://
// source_url + source_handoff), and optional noCopyOpen opt-out flag.
func (sp *Super) ReplyWithSource(thread, text, reID string, options []string, check bool, files []string, src SourceMeta, noCopyOpen ...bool) (*Entry, string) {
	hideCopyOpen := len(noCopyOpen) > 0 && noCopyOpen[0]
	return sp.ReplyWithTopic(thread, text, reID, options, check, files, src, hideCopyOpen, "")
}

// ReplyWithTopic posts Collie's message with optional source metadata,
// noCopyOpen flag, and optional short topic title. When topic is non-empty,
// it is persisted on the reply and auto-backbound to the originating untagged
// message (from --re or the unique active trigger on thread).
func (sp *Super) ReplyWithTopic(thread, text, reID string, options []string, check bool, files []string, src SourceMeta, noCopyOpen bool, topic string) (*Entry, string) {
	return sp.ReplyWithTopicWorker(thread, text, reID, "", options, check, files, src, noCopyOpen, topic)
}

// ReplyWithTopicWorker posts Collie's message like ReplyWithTopic, additionally
// accepting an optional worker name when --re is omitted. Provenance resolves
// strictly in priority order: explicit --re > explicit --worker / single-worker
// active turn (tracing OriginEntry first, falling back to worker label) > topic.
func (sp *Super) ReplyWithTopicWorker(thread, text, reID, worker string, options []string, check bool, files []string, src SourceMeta, noCopyOpen bool, topic string) (*Entry, string) {
	e, warn, err := sp.postReplyWithGrounding(thread, text, reID, worker, cleanOptions(options), check, files, src, noCopyOpen, topic, nil, approvalScope{})
	if err != nil {
		return nil, err.Error()
	}
	return e, warn
}

func (sp *Super) postReplyWithGrounding(thread, text, reID, worker string, opts []string, check bool, files []string, src SourceMeta, noCopyOpen bool, topic string, scan *routerReplyGrounding, scope approvalScope) (*Entry, string, error) {
	e, _, warn, err := sp.postReplyWithGroundingAndSupersedes(thread, text, reID, worker, opts, check, files, src, noCopyOpen, topic, nil, scan, scope)
	return e, warn, err
}

func (sp *Super) postReplyWithGroundingAndSupersedes(thread, text, reID, worker string, opts []string, check bool, files []string, src SourceMeta, noCopyOpen bool, topic string, supersedes []string, scan *routerReplyGrounding, scope approvalScope) (*Entry, []string, string, error) {
	e, sup, _, warn, err := sp.postReplyWithRemind(thread, text, reID, worker, opts, check, files, src, false, noCopyOpen, topic, supersedes, "", "", scan, scope)
	return e, sup, warn, err
}

func (sp *Super) postReplyWithRemind(thread, text, reID, worker string, opts []string, check bool, files []string, src SourceMeta, copyOpen, noCopyOpen bool, topic string, supersedes []string, remindSpec string, suggest string, scan *routerReplyGrounding, scope approvalScope) (*Entry, []string, string, string, error) {
	return sp.postReplyWithRemindAndSummary(thread, text, reID, worker, opts, check, files, src, copyOpen, noCopyOpen, topic, "", supersedes, remindSpec, suggest, scan, scope)
}
