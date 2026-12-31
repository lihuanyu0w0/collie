package collie

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// MarkChatReadWithOptions monotonically advances per-topic and/or global
// chat:main read cursors and persists only the changed KV rows to SQLite.
func (sp *Super) MarkChatReadWithOptions(opts MarkChatReadOpts) (MarkChatReadResult, error) {
	id := normalizeEntryIDToken(opts.EntryID)
	if !isValidEntryID(id) {
		return MarkChatReadResult{}, errors.New("invalid entry_id")
	}
	var cleanKeys []string
	if len(opts.TopicKeys) > 0 {
		cleanKeys = make([]string, 0, len(opts.TopicKeys))
		for _, raw := range opts.TopicKeys {
			ck := cleanTopicReadKey(raw)
			if ck != "" && !slices.Contains(cleanKeys, ck) {
				cleanKeys = append(cleanKeys, ck)
			}
		}
		if len(cleanKeys) == 0 {
			return MarkChatReadResult{}, errors.New("invalid topic_key")
		}
	}
	// Serialize read-cursor commits with flushMu (outer), snapshot under sp.mu
	// (inner), and release sp.mu before SQLite I/O so slow disk fsync never
	// stalls concurrent readers or writers waiting on sp.mu.
	sp.flushMu.Lock()
	defer sp.flushMu.Unlock()

	minRecent := sp.minRecentEntryNum7d()

	sp.mu.Lock()
	curLast := sp.st.LastReadEntryID
	curFloor := sp.st.TopicReadFloor
	curCursors := normalizeTopicReadCursors(sp.st.TopicReadCursors)

	nextLast := curLast
	nextFloor := curFloor
	nextCursors := maps.Clone(curCursors)
	if nextCursors == nil {
		nextCursors = map[string]string{}
	}
	changed := false
	if len(cleanKeys) == 0 && !opts.TimelineOnly {
		// Backward-compatible global mark-all read: advances both global
		// timeline divider and topic floor, pruning superseded topic keys.
		if idNum(id) > idNum(nextLast) {
			nextLast = id
			changed = true
		}
		if idNum(id) > idNum(nextFloor) {
			nextFloor = id
			changed = true
		}
		if changed {
			nextCursors = pruneTopicReadCursorsMap(nextCursors, sp.st.ClosedTopics, nextFloor, minRecent)
		}
	} else {
		// Scoped topic read and/or timeline-only divider advance: freeze
		// pre-existing global watermark as floor so older topics stay read
		// while unrelated concurrent topics are never swallowed.
		if nextFloor == "" && nextLast != "" {
			nextFloor = nextLast
		}
		floorN := idNum(nextFloor)
		for _, ck := range cleanKeys {
			if idNum(id) > floorN && idNum(id) > idNum(nextCursors[ck]) {
				nextCursors[ck] = id
				changed = true
			}
		}
		if (opts.TimelineOnly || opts.AdvanceGlobal) && idNum(id) > idNum(nextLast) {
			nextLast = id
			changed = true
		}
		if changed {
			nextCursors = pruneTopicReadCursorsMap(nextCursors, sp.st.ClosedTopics, nextFloor, minRecent)
		}
	}
	if !changed {
		sp.mu.Unlock()
		return MarkChatReadResult{
			LastReadEntryID:  curLast,
			TopicReadFloor:   curFloor,
			TopicReadCursors: cloneStringMap(curCursors),
			Changed:          false,
		}, nil
	}
	lastChanged := nextLast != curLast
	floorChanged := nextFloor != curFloor
	cursorsChanged := !maps.Equal(nextCursors, curCursors)
	var cursorsJSON string
	if cursorsChanged {
		b, err := json.Marshal(nextCursors)
		if err != nil {
			sp.mu.Unlock()
			return MarkChatReadResult{}, err
		}
		cursorsJSON = string(b)
	}
	db := sp.db
	writeFn := sp.markChatReadWriteFn
	if db == nil && writeFn == nil {
		sp.st.LastReadEntryID = nextLast
		sp.st.TopicReadFloor = nextFloor
		sp.st.TopicReadCursors = nextCursors
		sp.dirtyGen++
		sp.broadcastSSELocked()
		sp.mu.Unlock()
		return MarkChatReadResult{
			LastReadEntryID:  nextLast,
			TopicReadFloor:   nextFloor,
			TopicReadCursors: cloneStringMap(nextCursors),
			Changed:          true,
		}, nil
	}
	sp.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), humanWriteTimeout)
	writeOp := func(tx sqlExecer) (bool, error) {
		if lastChanged {
			if _, err := tx.Exec(upsertKVSQL, "last_read_entry_id", nextLast); err != nil {
				return false, err
			}
		}
		if floorChanged {
			if _, err := tx.Exec(upsertKVSQL, "topic_read_floor", nextFloor); err != nil {
				return false, err
			}
		}
		if cursorsChanged {
			if _, err := tx.Exec(upsertKVSQL, "topic_read_cursors", cursorsJSON); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	var err error
	if writeFn != nil {
		err = writeFn(ctx, db, writeOp)
	} else {
		_, err = withSQLiteWrite(ctx, db, humanWriteTimeout, writeOp)
	}
	cancel()
	if err != nil {
		return MarkChatReadResult{
			LastReadEntryID:  curLast,
			TopicReadFloor:   curFloor,
			TopicReadCursors: cloneStringMap(curCursors),
			Changed:          false,
		}, err
	}

	sp.mu.Lock()
	if idNum(nextLast) > idNum(sp.st.LastReadEntryID) {
		sp.st.LastReadEntryID = nextLast
	}
	if idNum(nextFloor) > idNum(sp.st.TopicReadFloor) {
		sp.st.TopicReadFloor = nextFloor
	}
	// Always reflect the exact values committed to SQLite in sp.saved.kv so
	// flushCache never diverges from disk when concurrent advances also land.
	if sp.saved != nil {
		sp.saved.ensureMaps()
		if lastChanged {
			sp.saved.kv["last_read_entry_id"] = nextLast
		}
		if floorChanged {
			sp.saved.kv["topic_read_floor"] = nextFloor
		}
		if cursorsChanged {
			sp.saved.kv["topic_read_cursors"] = cursorsJSON
		}
	}
	// Merge nextCursors with any concurrent in-memory advances, then prune FIRST
	// so 7d-expired or closed keys already removed from nextCursors are never
	// misclassified as concurrent advances.
	mergedCursors := cloneStringMap(nextCursors)
	for k, v := range sp.st.TopicReadCursors {
		if idNum(v) > idNum(mergedCursors[k]) && idNum(v) > idNum(sp.st.TopicReadFloor) {
			if mergedCursors == nil {
				mergedCursors = make(map[string]string)
			}
			mergedCursors[k] = v
		}
	}
	mergedCursors = pruneTopicReadCursorsMap(mergedCursors, sp.st.ClosedTopics, sp.st.TopicReadFloor, minRecent)
	sp.st.TopicReadCursors = mergedCursors

	committedLast := curLast
	if lastChanged {
		committedLast = nextLast
	}
	committedFloor := curFloor
	if floorChanged {
		committedFloor = nextFloor
	}
	committedCursors := curCursors
	if cursorsChanged {
		committedCursors = nextCursors
	}
	if sp.st.LastReadEntryID != committedLast ||
		sp.st.TopicReadFloor != committedFloor ||
		!maps.Equal(mergedCursors, committedCursors) {
		sp.dirty = true
	}
	pubLast := sp.st.LastReadEntryID
	pubFloor := sp.st.TopicReadFloor
	pubCursors := cloneStringMap(sp.st.TopicReadCursors)
	sp.dirtyGen++
	sp.broadcastSSELocked()
	sp.mu.Unlock()
	return MarkChatReadResult{
		LastReadEntryID:  pubLast,
		TopicReadFloor:   pubFloor,
		TopicReadCursors: pubCursors,
		Changed:          true,
	}, nil
}

var (
	errEntryNotFound  = errors.New("找不到这条消息")
	errNotClappable   = errors.New("只能给 Collie 的回复点赞")
	errNotDownvotable = errors.New("只能给 Collie 的回复点踩")
)

// ClapEntry increments or sets lightweight applause on a Collie reply via the
// unified Reactions primitive (zero-token, no router wake or trigger creation).
// Clapping (> 0) silently clears any active downvote on the same reply.
func (sp *Super) ClapEntry(entryID string, delta int, setVal *int) (int, bool, error) {
	id := strings.TrimSpace(entryID)
	if !isValidEntryID(id) {
		return 0, false, errors.New("invalid entry_id")
	}
	opts := ReactEntryOpts{
		Target: id,
		Kind:   ReactionClap,
		By:     ReactionByYou,
	}
	if setVal != nil {
		v := *setVal
		opts.Count = &v
	} else {
		d := delta
		opts.Delta = &d
	}
	res, err := sp.ReactEntry(opts)
	if err != nil {
		return 0, false, err
	}
	return res.Claps, res.Changed, nil
}

// DownvoteEntry toggles or sets lightweight negative feedback on a Collie reply
// via the unified Reactions primitive. Setting downvoted=true silently clears
// claps on the same reply.
func (sp *Super) DownvoteEntry(entryID string, setVal *bool) (bool, int, bool, error) {
	id := strings.TrimSpace(entryID)
	if !isValidEntryID(id) {
		return false, 0, false, errors.New("invalid entry_id")
	}
	opts := ReactEntryOpts{
		Target: id,
		Kind:   ReactionDownvote,
		By:     ReactionByYou,
	}
	switch {
	case setVal == nil:
		opts.Toggle = true
	case !*setVal:
		opts.Remove = true
	}
	res, err := sp.ReactEntry(opts)
	if err != nil {
		return false, 0, false, err
	}
	return res.Downvoted, res.Claps, res.Changed, nil
}

// Dismiss marks one pending message as acknowledged/ignored by the human and persists it.
func (sp *Super) Dismiss(id string) {
	sp.dismiss(id, true)
}

func (sp *Super) dismissWithoutSync(id string) {
	sp.dismiss(id, false)
}

func (sp *Super) dismiss(id string, syncExternal bool) {
	id = normalizeEntryIDToken(id)
	if id == "" {
		return
	}
	now := sp.now()
	sp.mu.Lock()
	if sp.st.Dismissed == nil {
		sp.st.Dismissed = map[string]bool{}
	}
	e := sp.entryByIDCachedLocked(id)
	isAction := e == nil || (e.Role == "collie" && (len(cleanOptions(e.Options)) > 0 || e.Check))
	alreadyResolved := e != nil && e.Pick != nil && e.Pick.State != PickStateReceded
	untracked := sp.untrackPendingLocked(id)
	if alreadyResolved {
		canceledTimers := sp.cancelOrphanedLinkedTimersLocked(now)
		if untracked || canceledTimers {
			sp.changedLocked()
		}
		sp.pruneEntryCacheIfUnusedLocked(id)
		hasDB := sp.db != nil
		dir := sp.dir
		sp.mu.Unlock()
		if (untracked || canceledTimers) && hasDB {
			sp.flush()
		}
		if (untracked || canceledTimers) && dir != "" {
			sp.writeMessages()
		}
		return
	}
	changed := untracked
	if isAction && !sp.st.Dismissed[id] {
		sp.st.Dismissed[id] = true
		changed = true
	}
	if e != nil && isAction && (e.Pick == nil || e.Pick.State == PickStateReceded) {
		e.Pick = &DecisionPick{State: "dismissed", At: now}
		sp.persistEntryMutationLocked(e)
		changed = true
	}
	if isAction {
		changed = sp.resolveDreamSkillsForEntryLocked(id, "dismissed", now) > 0 || changed
		sp.revokeApprovalForEntryLocked(id)
	}
	if sp.cancelOrphanedLinkedTimersLocked(now) {
		changed = true
	}
	sp.pruneEntryCacheIfUnusedLocked(id)
	if changed {
		sp.dropNotifyBufLocked(map[string]bool{id: true})
		sp.changedLocked()
	}
	hasDB := sp.db != nil
	dir := sp.dir
	mgr := sp.integrations
	sp.mu.Unlock()
	if changed && hasDB {
		sp.flush()
	}
	if changed && dir != "" {
		sp.writeMessages()
	}
	if changed && syncExternal && isAction && mgr != nil {
		go mgr.SyncResolved(context.Background(), id, "已在网页端标记已处理", "")
	}
}

// inReplyChain reports whether startID reaches targetID by following Quote
// parent pointers (with a cycle-safe hop cap).
func inReplyChain(startID, targetID string, parentOf map[string]string) bool {
	if startID == "" || targetID == "" {
		return false
	}
	cur := startID
	for step := 0; step < 64 && cur != ""; step++ {
		if cur == targetID {
			return true
		}
		cur = parentOf[cur]
	}
	return false
}

// pendingLocked computes unanswered --opt and --check Collie messages in chat:main.
func (sp *Super) pendingLocked(now time.Time) []PendingItem {
	return sp.pendingForThreadLocked(mainThread, now)
}

// pendingWithIndexLocked returns pendingLocked's items along with the in-memory
// entry lookup maps it already constructed, so snapshot assembly can reuse them
// in pinnedWithIndexLocked and superTopicsWithIndexLocked without rebuilding.
func (sp *Super) pendingWithIndexLocked(now time.Time) ([]PendingItem, superEntryIndex) {
	return sp.pendingForThreadWithIndexLocked(mainThread, now, pendingMaxAge)
}

var (
	pendingFenceRe = regexp.MustCompile("(?s)```.*?```")
	pendingImgRe   = regexp.MustCompile(`\[image:[^\]]+\]`)
	pendingLinkRe  = regexp.MustCompile(`\[([^\]\n]+)\]\([^)\n]+\)`)
	pendingListRe  = regexp.MustCompile(`^\s*(?:[#>*•\-]+|\d+[.)])\s+`)
)

func pendingEntrySummary(e *Entry, opts []string) string {
	if e == nil {
		return ""
	}
	if s := pendingSummary(e.Text, opts); s != "" {
		return s
	}
	for _, fp := range e.Files {
		fp = strings.TrimSpace(fp)
		if fp != "" {
			return clip(path.Base(strings.ReplaceAll(fp, "\\", "/")), 120)
		}
	}
	return ""
}

func pendingSummary(text string, opts []string) string {
	s := pendingFenceRe.ReplaceAllString(text, " ")
	s = pendingImgRe.ReplaceAllString(s, " ")
	s = pendingLinkRe.ReplaceAllString(s, "$1")
	var parts []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(searchReplyCalloutRe.ReplaceAllString(l, ""))
		l = strings.TrimSpace(pendingListRe.ReplaceAllString(l, ""))
		l = strings.TrimSpace(searchReplyCalloutRe.ReplaceAllString(l, ""))
		l = strings.TrimSpace(mdMarks.Replace(l))
		if l != "" {
			parts = append(parts, l)
		}
	}
	out := oneLine(strings.Join(parts, " "))
	if out == "" {
		out = strings.Join(opts, " / ")
	}
	if out == "" {
		out = oneLine(text)
	}
	return clip(out, 120)
}

// humanText is your message as you wrote it: without the attachment list and
// the notes the hub adds for Collie.
func humanText(t string) string {
	if i := strings.Index(t, "\n\n[The human picked"); i >= 0 {
		t = t[:i]
	}
	if i := strings.LastIndex(t, "附件：\n"); i >= 0 {
		t = strings.TrimSpace(t[:i]) + " 📎"
	}
	return strings.TrimSpace(t)
}

const (
	defaultSearchLimit      = 30
	maxSearchLimit          = 50
	searchSnippetRunes      = 140
	searchReplySnippetRunes = 120
	searchLeadRunes         = 36
)

var (
	searchCodeFenceRe        = regexp.MustCompile("(?s)```[^\\n`]*\\n?(.*?)(?:```|$)")
	searchLinkKeepURLRe      = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\n]+)\)`)
	searchQuoteLeadRe        = regexp.MustCompile(`^\s*[#>*•]+\s+`)
	searchBulletRe           = regexp.MustCompile(`^\s*-\s+`)
	searchReplyLocalPathRe   = regexp.MustCompile(`(?i)(^|[\s(（\[【:：'"` + "`" + `])((?:~/|[a-z]:\\|/(?:users|home|data\d*|tmp|var|opt|etc|mnt|volumes|private|root)/)[^\s"'` + "`" + `<>()（）\]】，。！？、；;]+)`)
	searchReplyCalloutRe     = regexp.MustCompile(`(?i)^\s*(?:>\s*)?\[!(?:NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*`)
	searchReplyStatusBadgeRe = regexp.MustCompile(`(?i)\[!(?:ok|warn|danger|info):([^\[\]\n]{1,48})\]`)
	searchReplyHTMLTagRe     = regexp.MustCompile(`(?i)</?(?:details|summary|br|hr|font|span|div|b|i|em|strong|code|sub|sup|p|a)(?:\s[^>]*)?>`)
	searchReplyMdImgRe       = regexp.MustCompile(`!\[[^\]]*\]\([^)\n]+\)`)
	searchReplyFenceOpenRe   = regexp.MustCompile("^[ \\t]{0,3}(`{3,}|~{3,})(.*)$")
	searchReplyStepLeadRe    = regexp.MustCompile(`^\s*\[(?:x|X|~|!|\s)\]\s*`)
	searchReplyTaskListRe    = regexp.MustCompile(`^\s*(?:[-*+•]\s+)?\[(?:x|X|\s)\]\s+`)
	searchReplyListLeadRe    = regexp.MustCompile(`^\s*(?:[#>*•\-+]+|\d+[.)])\s+`)
	searchReplyHRRe          = regexp.MustCompile(`^\s*(?:[-*_]\s*){3,}$`)
	searchReplyTableSepRe    = regexp.MustCompile(`^\s*\|?(?:\s*:?-{1,}:?\s*\|)+\s*:?-{1,}:?\s*\|?\s*$`)
	searchReplyEscPunctRe    = regexp.MustCompile(`\\([!"#$%&'()*+,\-./:;<=>?@\[\]^_` + "`" + `{|}~])`)
	searchReplyItalicStarRe  = regexp.MustCompile(`(^|[\s(（\[【「『])\*([^\s*][^*]*?[^\s*]|[^\s*])\*($|[\s，。！？、：；.,!?)）\]】」』])`)
	searchReplyStripMarks    = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "")
	searchWorkerChatterRe    = regexp.MustCompile(`\s(完成了一轮|等你确认|已停止|已退出|回来了（herdr 恢复了它的窗格）)$`)
	searchWorkerReportRe     = regexp.MustCompile(`(?i)\s(?:回报[：:]|reported:)`)
	searchInternalMaintRe    = regexp.MustCompile(`(?i)^(?:Collie\s+(?:睡一会儿|醒了|的上下文|换了一个新会话|卡住了\s+\d+\s+分钟|新模型配置已保存)|Hub\s+重启后已自动清理上次未完成的整理记忆工作区|Collie\s+(?:switched to a new session|is handing over|is dreaming|woke up|context))`)
	searchUploadPathRe       = regexp.MustCompile(`(?i)(?:~/|[a-z]:\\|/)[^\s"'` + "`" + `<>\]\)]*?[\\/]\.collie[\\/](?:uploads|images)[\\/][^\s"'` + "`" + `<>\]\)]+`)
	searchUploadHashPrefixRe = regexp.MustCompile(`^[0-9a-fA-F]{6}-(.+)$`)
	searchImageTokenRe       = regexp.MustCompile(`(?i)\[image:([^\]]+)\]`)
	searchLeadAttachBlockRe  = regexp.MustCompile(`(?i)^(?:Attached files?|附件)[：:]\s*\n((?:[ \t]*[-•]\s+.+\n?)+)(?:\n([\s\S]*))?$`)
	searchInlineAttachRe     = regexp.MustCompile(`(?i)(?:^|\n)(?:Attached files?|附件)[：:][ \t]*((?:/|~/|\.\.?/|[a-z]:\\)[^\n]*(?:\n(?:[ \t]*[-•]\s+)?(?:/|~/|\.\.?/|[a-z]:\\)[^\n]*)*)\s*$`)
	searchAutoMetaInnerRe    = regexp.MustCompile(
		`(?i)(?:` +
			`^(?:经|由|来自)[^】\]]{0,48}(?:触发|转发|同步|推送|转入|静默标记|自动标记|唤醒)` +
			`|(?:静默|自动|定时|外部|标记|反应|表情|webhook|flag|reaction|bot|bridge|relay|cron|schedule)\s*(?:标记)?\s*(?:触发|转发|同步|推送|转入|唤醒)` +
			`|^(?:自动触发|定时触发|外部触发|静默触发|自动转发|自动同步|消息转发|跨群转发|来源[：:]|渠道[：:]|触发[：:])` +
			`|^(?:auto[- ]?(?:triggered?|forwarded?|synced?|relayed?)|triggered?\s+(?:via|by|from)|forwarded?\s+(?:via|by|from)|silent(?:ly)?\s+(?:flagged|triggered?)|via\s+(?:feishu|lark|slack|webhook|flag|bridge|relay)\b)` +
			`)`,
	)
)

func entryInThread(e *Entry, thread string) bool {
	if e == nil || e.ID == "" {
		return false
	}
	if thread == mainThread {
		return e.Thread == "" || e.Thread == mainThread
	}
	return e.Thread == thread
}

// isHiddenMainEntry mirrors the frontend's isHiddenSuperEntry so main-chat
// search never returns an un-jumpable hidden target.
func isHiddenMainEntry(e *Entry) bool {
	if e == nil || e.ID == "" {
		return true
	}
	if e.Role == "user" && e.InPlace && e.Re != nil && e.Re.Entry != "" {
		return true
	}
	if e.Ref == routerName && e.Tone == "info" && e.Role != "user" && e.Role != "collie" {
		return true
	}
	if e.Role == "event" && e.Ref != "" && e.Ref != routerName && !isPeerEventRef(e.Ref) &&
		(e.Tone == "done" || e.Tone == "info" || e.Tone == "blocked") &&
		searchWorkerChatterRe.MatchString(e.Text) {
		return true
	}
	if e.Role == "event" && e.Ref != "" && e.Ref != routerName && !isPeerEventRef(e.Ref) &&
		e.Tone == "info" && workerSleepChatterRe.MatchString(e.Text) {
		return true
	}
	if e.Role == "event" && e.Ref != "" && e.Ref != routerName && !isPeerEventRef(e.Ref) &&
		e.Tone == "error" && workerErrorChatterRe.MatchString(e.Text) {
		return true
	}
	if e.Role == "event" && e.Ref != "" && e.Ref != routerName && !isPeerEventRef(e.Ref) &&
		e.Tone != "spawn" && e.Tone != "error" && e.Tone != "blocked" &&
		searchWorkerReportRe.MatchString(e.Text) {
		return true
	}
	if e.Role == "event" && e.Tone == "info" && !isPeerEventRef(e.Ref) &&
		searchInternalMaintRe.MatchString(e.Text) {
		return true
	}
	return false
}

func toLowerRunes(s string) []rune {
	rs := []rune(s)
	out := make([]rune, len(rs))
	for i, r := range rs {
		out[i] = unicode.ToLower(r)
	}
	return out
}

func runesIndexFold(hayLow, needleLow []rune) int {
	n, m := len(hayLow), len(needleLow)
	if m == 0 {
		return 0
	}
	if m > n {
		return -1
	}
	first := needleLow[0]
	limit := n - m
	for i := 0; i <= limit; i++ {
		if hayLow[i] != first {
			continue
		}
		ok := true
		for j := 1; j < m; j++ {
			if hayLow[i+j] != needleLow[j] {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

func looksLikeSearchAttachPath(line string) bool {
	s := strings.TrimSpace(line)
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") {
		return true
	}
	return len(s) >= 3 && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) && s[1] == ':' && (s[2] == '\\' || s[2] == '/')
}

func cleanSearchAttachName(rawPath string, stripHash bool) string {
	s := strings.TrimSpace(rawPath)
	if s == "" {
		return ""
	}
	if idx := strings.IndexAny(s, "?#"); idx > 0 {
		s = s[:idx]
	}
	s = strings.TrimRight(s, "/\\")
	if idx := strings.LastIndexAny(s, "/\\"); idx >= 0 {
		s = s[idx+1:]
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if stripHash {
		if m := searchUploadHashPrefixRe.FindStringSubmatch(s); len(m) == 2 && strings.TrimSpace(m[1]) != "" {
			return strings.TrimSpace(m[1])
		}
	}
	return s
}

func scrubSearchUploadPaths(s string, stripHash bool) string {
	if s == "" {
		return ""
	}
	if strings.Contains(s, "📎") {
		s = strings.ReplaceAll(s, "📎", " ")
	}
	if strings.Contains(strings.ToLower(s), ".collie") {
		s = searchUploadPathRe.ReplaceAllStringFunc(s, func(m string) string {
			if name := cleanSearchAttachName(m, stripHash); name != "" {
				return name
			}
			return ""
		})
	}
	return s
}

func stripSearchMetaPrefixes(raw string, allowEmpty bool) string {
	orig := strings.TrimSpace(raw)
	cur := orig
	for pass := 0; pass < 3 && cur != ""; pass++ {
		var closeStr string
		var openLen int
		switch {
		case strings.HasPrefix(cur, "【"):
			closeStr, openLen = "】", len("【")
		case strings.HasPrefix(cur, "["):
			closeStr, openLen = "]", 1
		default:
			return cur
		}
		end := strings.Index(cur[openLen:], closeStr)
		if end <= 0 {
			break
		}
		blockEnd := openLen + end + len(closeStr)
		// Never touch Markdown links like [label](url).
		if closeStr == "]" && blockEnd < len(cur) && cur[blockEnd] == '(' {
			break
		}
		block := cur[:blockEnd]
		inner := strings.TrimSpace(cur[openLen : openLen+end])
		if strings.ContainsAny(inner, "\r\n") {
			break
		}
		matched := false
		if loc := externalChannelRoutingTagRe.FindStringIndex(block); loc != nil && loc[0] == 0 && loc[1] == len(block) {
			matched = true
		} else if searchAutoMetaInnerRe.MatchString(inner) {
			matched = true
		}
		if !matched {
			break
		}
		rest := strings.TrimLeft(cur[blockEnd:], " \t\r\n:：-—–·|")
		if rest == "" {
			if allowEmpty {
				return ""
			}
			return orig
		}
		cur = rest
	}
	return cur
}

func extractSearchUserAttachments(raw string) (string, []string) {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	if i := strings.Index(s, "\n\n[The human picked"); i >= 0 {
		s = s[:i]
	}
	body := s
	var paths []string
	if m := searchLeadAttachBlockRe.FindStringSubmatch(s); len(m) >= 2 {
		for _, line := range strings.Split(strings.TrimSpace(m[1]), "\n") {
			clean := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-• \t"))
			if clean != "" {
				paths = append(paths, clean)
			}
		}
		body = strings.TrimSpace(m[2])
	} else {
		mlIdx := -1
		for _, hdr := range []string{"附件：\n", "附件:\n", "Attached files:\n", "Attached file:\n"} {
			if idx := strings.LastIndex(s, hdr); idx > mlIdx {
				mlIdx = idx
			}
		}
		if mlIdx >= 0 && (mlIdx == 0 || s[mlIdx-1] == '\n') {
			nl := strings.IndexByte(s[mlIdx:], '\n')
			after := ""
			if nl >= 0 {
				after = s[mlIdx+nl+1:]
			}
			var cand []string
			valid := true
			for _, line := range strings.Split(after, "\n") {
				clean := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-• \t"))
				if clean == "" {
					continue
				}
				if strings.HasPrefix(clean, "[The human picked") {
					valid = false
					break
				}
				cand = append(cand, clean)
			}
			if valid && len(cand) > 0 {
				body = strings.TrimRight(s[:mlIdx], " \t\r\n")
				paths = append(paths, cand...)
			}
		} else if loc := searchInlineAttachRe.FindStringSubmatchIndex(s); loc != nil && len(loc) >= 4 {
			var cand []string
			for _, line := range strings.Split(s[loc[2]:loc[3]], "\n") {
				clean := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-• \t"))
				if clean != "" && looksLikeSearchAttachPath(clean) {
					cand = append(cand, clean)
				}
			}
			if len(cand) > 0 {
				body = strings.TrimRight(s[:loc[0]], " \t\r\n")
				paths = append(paths, cand...)
			}
		}
	}
	if strings.Contains(strings.ToLower(body), "[image:") {
		body = searchImageTokenRe.ReplaceAllStringFunc(body, func(tok string) string {
			if m := searchImageTokenRe.FindStringSubmatch(tok); len(m) == 2 {
				if p := strings.TrimSpace(m[1]); p != "" {
					paths = append(paths, p)
				}
			}
			return " "
		})
	}
	return strings.TrimSpace(body), paths
}
