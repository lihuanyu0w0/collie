package collie

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"
)

// originEntryChainLocked returns candidate chat entry IDs to inspect when
// routing a reply back to its originating external topic (ordered most-specific
// first, deduplicated). It walks worker reports through worker.OriginEntry and
// Collie reply chains without ever walking past a human ("user") entry.
func (sp *Super) originEntryChainLocked(re *Quote, reID string, replyAt time.Time) []string {
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}

	var walkQuote func(q *Quote, at time.Time, depth int)
	var walkEntry func(eid string, depth int)

	walkWorker := func(name string, at time.Time, depth int) {
		if depth > 6 {
			return
		}
		if w := sp.workerForEventLocked(name, at); w != nil && strings.TrimSpace(w.OriginEntry) != "" {
			orig := strings.TrimSpace(w.OriginEntry)
			add(orig)
			walkEntry(orig, depth+1)
		}
	}

	walkEntry = func(eid string, depth int) {
		eid = strings.TrimSpace(eid)
		if eid == "" || depth > 6 {
			return
		}
		e := sp.findEntryLocked(eid)
		if e == nil {
			return
		}
		switch e.Role {
		case "user":
			// Stop at leaf human messages so a Web UI message quoting a Feishu
			// message cannot inherit that Feishu group/topic route.
			return
		case "event":
			if isWorkerEntryRef(e.Ref) {
				walkWorker(e.Ref, e.At, depth+1)
			}
		case "collie":
			if e.Re != nil {
				walkQuote(e.Re, e.At, depth+1)
			}
		}
	}

	walkQuote = func(q *Quote, at time.Time, depth int) {
		if q == nil || depth > 6 {
			return
		}
		if q.Entry != "" {
			add(q.Entry)
		}
		if q.Worker != "" {
			walkWorker(q.Worker, quotedWorkerEventAt(q, at, sp.findEntryLocked), depth+1)
		}
		if q.Entry != "" {
			walkEntry(q.Entry, depth+1)
		}
	}

	if re != nil {
		walkQuote(re, replyAt, 0)
	}
	if tid := strings.TrimPrefix(strings.TrimSpace(reID), "#"); tid != "" {
		if t := sp.findTriggerLocked(tid); t != nil {
			switch t.Source {
			case "chat":
				if t.Ref != "" {
					add(t.Ref)
					walkEntry(t.Ref, 1)
				}
			case "worker":
				name := strings.TrimSpace(t.Ref)
				if name == "" {
					name = strings.TrimSpace(t.From)
				}
				walkWorker(name, t.At, 1)
			}
		}
	}
	return out
}

func (sp *Super) originEntryChain(e *Entry) []string {
	if sp == nil || e == nil || e.Re == nil {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.originEntryChainLocked(e.Re, "", e.At)
}

func (sp *Super) isLinkedToEntryLocked(entryID, targetID string) bool {
	if entryID == "" || targetID == "" {
		return false
	}
	if entryID == targetID {
		return true
	}
	cur := entryID
	for steps := 0; steps < 8 && cur != ""; steps++ {
		ent := sp.findEntryLocked(cur)
		if ent == nil {
			return false
		}
		next := ""
		if ent.Re != nil && ent.Re.Entry != "" {
			next = ent.Re.Entry
		} else if ent.Role == "event" && isWorkerEntryRef(ent.Ref) && sp.st != nil {
			if w := sp.workerForEventLocked(ent.Ref, ent.At); w != nil {
				next = strings.TrimSpace(w.OriginEntry)
			}
		}
		if next == "" {
			return false
		}
		if next == targetID {
			return true
		}
		cur = next
	}
	return false
}

func isExternalEntry(e *Entry) bool {
	if e == nil {
		return false
	}
	return cleanSourceURL(e.SourceURL) != "" || strings.TrimSpace(e.Channel) != "" || cleanSourceLabel(e.SourceLabel) != ""
}

// topicConflictsWithExternalEntryLocked reports whether an explicit reply
// --topic conflicts with attaching or backbinding an external human message
// target when --re was omitted:
//   - Always conflicts when target (or a quoted ancestor of target) already
//     carries a different topic.
//   - Allows a brand-new topic title that does not exist on other entries or
//     workers, or a topic already linked to target.
//   - When tp already exists elsewhere (e.g. an ongoing Web UI / worker /
//     other-group topic), conflicts unless an existing entry/origin in topic tp
//     shares target's external source (same Feishu chat/thread or external
//     source label/URL).
func (sp *Super) topicConflictsWithExternalEntryLocked(tp string, target *Entry) bool {
	tpKey := normalizeTopicKey(tp)
	if tpKey == "" || target == nil {
		return false
	}
	if targetKey := normalizeTopicKey(target.Topic); targetKey != "" {
		return targetKey != tpKey
	}
	if target.Re != nil && target.Re.Entry != "" {
		cur := target.Re.Entry
		for steps := 0; steps < 8 && cur != ""; steps++ {
			anc := sp.findEntryLocked(cur)
			if anc == nil {
				break
			}
			if ancKey := normalizeTopicKey(anc.Topic); ancKey != "" {
				return ancKey != tpKey
			}
			if anc.Re == nil {
				break
			}
			cur = anc.Re.Entry
		}
	}
	var matchedEntries []*Entry
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e == nil || e.ID == target.ID || normalizeTopicKey(e.Topic) != tpKey {
			continue
		}
		if sp.isLinkedToEntryLocked(e.ID, target.ID) {
			return false
		}
		matchedEntries = append(matchedEntries, e)
	}
	var matchedWorkers []*Worker
	for _, w := range sp.st.Workers {
		if w == nil || normalizeTopicKey(w.Topic) != tpKey {
			continue
		}
		if w.OriginEntry != "" && sp.isLinkedToEntryLocked(w.OriginEntry, target.ID) {
			continue
		}
		matchedWorkers = append(matchedWorkers, w)
	}
	if len(matchedEntries) == 0 && len(matchedWorkers) == 0 {
		if rdb := sp.readDB(); rdb != nil && len(sp.st.Entries) >= 600 {
			cutoff := sp.now().Add(-recentTopicsWindow)
			if oldest := sp.st.Entries[0]; oldest != nil && !oldest.At.IsZero() && !oldest.At.Before(cutoff) {
				return hasRecentTopicInDB(rdb, cleanTopic(tp), tpKey, cutoff.Unix())
			}
		}
		return false
	}

	targetLabel := cleanSourceLabel(target.SourceLabel)
	targetURL := cleanSourceURL(target.SourceURL)
	targetChannel := strings.TrimSpace(target.Channel)
	var workerOrigins []*Entry
	if len(matchedWorkers) > 0 {
		workerOrigins = make([]*Entry, 0, len(matchedWorkers))
		for _, w := range matchedWorkers {
			if w.OriginEntry != "" {
				if orig := sp.findEntryLocked(w.OriginEntry); orig != nil {
					workerOrigins = append(workerOrigins, orig)
				}
			}
		}
	}

	var targetFeishuRoute feishuRoute
	hasTargetFeishuRoute := false
	var feishuRoutes map[string]feishuRoute
	if targetChannel == feishuKind && sp.feishu != nil {
		if m := sp.feishu.lookupOriginMap([]string{target.ID}, ""); len(m) > 0 {
			targetFeishuRoute, hasTargetFeishuRoute = m[target.ID]
		}
		if hasTargetFeishuRoute {
			var cands []string
			collectCands := func(list []*Entry) {
				for _, e := range list {
					if e == nil {
						continue
					}
					if ch := strings.TrimSpace(e.Channel); ch != "" && ch != feishuKind {
						continue
					}
					if e.ID != "" {
						cands = append(cands, e.ID)
					}
					if e.Re != nil && e.Re.Entry != "" {
						cands = append(cands, e.Re.Entry)
					}
				}
			}
			collectCands(matchedEntries)
			collectCands(workerOrigins)
			feishuRoutes = sp.feishu.lookupOriginMap(cands, "")
		}
	}

	sharesExternalSource := func(e *Entry) bool {
		if e == nil {
			return false
		}
		eLabel := cleanSourceLabel(e.SourceLabel)
		eURL := cleanSourceURL(e.SourceURL)
		if eLabel == "" && e.Re != nil {
			eLabel = cleanSourceLabel(e.Re.SourceLabel)
		}
		if eURL == "" && e.Re != nil {
			eURL = cleanSourceURL(e.Re.SourceURL)
		}
		eChannel := strings.TrimSpace(e.Channel)
		if eChannel == "" && e.Re != nil && e.Re.Entry != "" {
			if ref := sp.findEntryLocked(e.Re.Entry); ref != nil {
				eChannel = strings.TrimSpace(ref.Channel)
			}
		}
		if targetChannel != "" && eChannel != "" && targetChannel != eChannel {
			return false
		}
		if hasTargetFeishuRoute && len(feishuRoutes) > 0 {
			er, ok := feishuRoutes[e.ID]
			if !ok && e.Re != nil && e.Re.Entry != "" {
				er, ok = feishuRoutes[e.Re.Entry]
			}
			if ok {
				if er.chatID != targetFeishuRoute.chatID {
					return false
				}
				if targetFeishuRoute.threadID != "" && er.threadID != "" && er.threadID != targetFeishuRoute.threadID {
					return false
				}
				return true
			}
		}
		if targetLabel != "" && eLabel != "" {
			if targetChannel != "" && eChannel == "" && eURL == "" {
				return false
			}
			return strings.EqualFold(targetLabel, eLabel)
		}
		if targetURL != "" && eURL != "" {
			return targetURL == eURL
		}
		return false
	}

	for _, e := range matchedEntries {
		if sharesExternalSource(e) {
			return false
		}
	}
	for _, orig := range workerOrigins {
		if sharesExternalSource(orig) {
			return false
		}
	}
	return true
}

func hasRecentTopicInDB(db *sql.DB, tp, tpKey string, cutoffUnix int64) bool {
	if db == nil || tpKey == "" {
		return false
	}
	var one int
	if tp != "" && db.QueryRow(
		`SELECT 1 FROM entries INDEXED BY entries_topic_at WHERE topic IS NOT NULL AND topic = ? AND at >= ? LIMIT 1`,
		tp, cutoffUnix,
	).Scan(&one) == nil {
		return true
	}
	rows, err := db.Query(
		`SELECT topic FROM entries INDEXED BY entries_topic_at WHERE topic IS NOT NULL AND topic > '' AND at >= ? GROUP BY topic
		 UNION ALL
		 SELECT COALESCE(json_extract(data,'$.topic'),'') FROM entries INDEXED BY entries_topic_null WHERE topic IS NULL AND json_valid(data) AND at >= ?`,
		cutoffUnix, cutoffUnix,
	)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cand string
		if rows.Scan(&cand) == nil && normalizeTopicKey(cand) == tpKey {
			return true
		}
	}
	return false
}

// captureDeliveredReplyOriginLocked resolves the unambiguous origin entry of
// the Router's active/latest delivered turn on thread for unquoted --topic
// backbinding. Unlike captureActiveOriginLocked (which keeps a cold-start
// queued fallback for direct Spawn), replies NEVER backbind to queued /
// undelivered triggers, NEVER guess across mixed batches, and refuse to
// cross-tag an external entry with an unrelated existing topic.
func (sp *Super) captureDeliveredReplyOriginLocked(thread, replyTopic string) string {
	if len(sp.routerTurnTriggers) == 0 {
		return ""
	}
	wantThread := normalizeThreadID(thread)
	tp := cleanTopic(replyTopic)
	var uniqueOrigin string
	for _, tid := range sp.routerTurnTriggers {
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Status == "ignored" {
			continue
		}
		if t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			continue
		}
		if normalizeThreadID(t.Thread) != wantThread {
			return ""
		}
		if tp != "" && (t.Source == "worker" || (t.Source == "system" && t.From == "watchdog")) {
			wTopic := cleanTopic(t.Topic)
			if wTopic == "" {
				wTopic = sp.workerEventTopicLocked(t.Source, t.From, t.Ref)
			}
			if topicsConflict(wTopic, tp) {
				return ""
			}
		}
		eid := sp.entryOriginFromTriggerLocked(t, 0)
		if eid == "" {
			return ""
		}
		if uniqueOrigin == "" {
			uniqueOrigin = eid
		} else if uniqueOrigin != eid {
			return ""
		}
	}
	if uniqueOrigin == "" {
		return ""
	}
	ref := sp.findEntryLocked(uniqueOrigin)
	if ref == nil || (ref.Role != "user" && ref.Role != "collie") {
		return ""
	}
	if tp != "" {
		if topicsConflict(ref.Topic, tp) {
			return ""
		}
		if ref.Re != nil && ref.Re.Entry != "" {
			cur := ref.Re.Entry
			for steps := 0; steps < 8 && cur != ""; steps++ {
				anc := sp.findEntryLocked(cur)
				if anc == nil {
					break
				}
				if cleanTopic(anc.Topic) != "" {
					if topicsConflict(anc.Topic, tp) {
						return ""
					}
					break
				}
				if anc.Re == nil {
					break
				}
				cur = anc.Re.Entry
			}
		}
		if isExternalEntry(ref) && sp.topicConflictsWithExternalEntryLocked(tp, ref) {
			return ""
		}
	}
	return ref.ID
}

// captureActiveTurnTopicLocked resolves the single unambiguous topic of the
// Router's active delivered turn on thread. It returns "" whenever there is no
// active turn, any trigger belongs to a different thread or has no topic, or
// the batch spans multiple distinct topics (matched via cleanTopic +
// normalizeTopicKey).
func (sp *Super) captureActiveTurnTopicLocked(thread string) string {
	if sp == nil || sp.st == nil || len(sp.routerTurnTriggers) == 0 {
		return ""
	}
	wantThread := normalizeThreadID(thread)
	var uniqueKey, uniqueDisplay string
	for _, tid := range sp.routerTurnTriggers {
		t := sp.findTriggerLocked(tid)
		if t == nil || t.Status == "ignored" {
			continue
		}
		if t.Source == "router" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, routerName) {
			continue
		}
		if t.Source == "system" && !strings.HasPrefix(t.From, "routine:") && t.From != "watchdog" {
			continue
		}
		if normalizeThreadID(t.Thread) != wantThread {
			return ""
		}
		tp := sp.triggerExplicitTopicLocked(t)
		if tp == "" {
			if eid := sp.entryOriginFromTriggerLocked(t, 0); eid != "" {
				if e := sp.findEntryLocked(eid); e != nil {
					tp = sp.effectiveEntryTopicDisplayLocked(e)
				}
			}
		}
		if tp == "" {
			return ""
		}
		tk := normalizeTopicKey(tp)
		if tk == "" {
			return ""
		}
		if uniqueKey == "" {
			uniqueKey = tk
			uniqueDisplay = tp
		} else if tk != uniqueKey {
			return ""
		}
	}
	return uniqueDisplay
}

// WaitingTimerView summarizes the earliest active one-shot waiting timer for a
// main-chat topic so both in-window and off-window topics render a quiet
// waiting indicator.
type WaitingTimerView struct {
	Topic   string    `json:"topic"`
	NextRun time.Time `json:"next_run"`
}

func activeWaitingTimersByTopic(st *State) map[string]WaitingTimerView {
	if st == nil || len(st.Timers) == 0 {
		return nil
	}
	var byTopic map[string]WaitingTimerView
	for _, t := range st.Timers {
		if !isActiveOneShotTimer(t) || normalizeThreadID(t.Thread) != mainThread || strings.TrimSpace(t.For) != "" {
			continue
		}
		tp := cleanTopic(t.Topic)
		tk := normalizeTopicKey(tp)
		if tp == "" || tk == "" {
			continue
		}
		if byTopic == nil {
			byTopic = make(map[string]WaitingTimerView)
		}
		prev, ok := byTopic[tk]
		if !ok || t.NextRun.Before(prev.NextRun) || (t.NextRun.Equal(prev.NextRun) && tp < prev.Topic) {
			byTopic[tk] = WaitingTimerView{Topic: tp, NextRun: t.NextRun}
		}
	}
	return byTopic
}

func (sp *Super) activeWaitingTimersViewLocked() []WaitingTimerView {
	byTopic := activeWaitingTimersByTopic(sp.st)
	if len(byTopic) == 0 {
		return nil
	}
	keys := make([]string, 0, len(byTopic))
	for tk := range byTopic {
		keys = append(keys, tk)
	}
	sort.Strings(keys)
	out := make([]WaitingTimerView, 0, len(keys))
	for _, tk := range keys {
		out = append(out, byTopic[tk])
	}
	return out
}

// SuperTopicView is the conversation projection used by HTTP, SSE and the drawer.
type SuperTopicView struct {
	RootID              string                     `json:"root_id"`
	LatestID            string                     `json:"latest_id"`
	LatestAt            time.Time                  `json:"latest_at,omitempty"`
	LatestRole          string                     `json:"latest_role,omitempty"`
	Topic               string                     `json:"topic,omitempty"`
	Title               string                     `json:"title,omitempty"`
	Preview             string                     `json:"preview,omitempty"`
	TotalCount          int                        `json:"total_count"`
	ReplyCount          int                        `json:"reply_count,omitempty"`
	PendingIDs          []string                   `json:"pending_ids,omitempty"`
	PendingKind         string                     `json:"pending_kind,omitempty"` // "opt" | "check"
	Workers             []string                   `json:"workers,omitempty"`
	HasInPlace          bool                       `json:"has_in_place,omitempty"`
	RouterBusy          bool                       `json:"router_busy,omitempty"`
	RouterBusySince     *time.Time                 `json:"router_busy_since,omitempty"`
	HasWaitingTimer     bool                       `json:"has_waiting_timer,omitempty"`
	WaitingTimerNextRun *time.Time                 `json:"waiting_timer_next_run,omitempty"`
	Pinned              bool                       `json:"pinned"`
	Closed              bool                       `json:"closed,omitempty"`
	Unread              bool                       `json:"unread"` // relative to the shared main-chat cursor
	EntryIDs            []string                   `json:"entry_ids,omitempty"`
	ParentIDs           map[string]string          `json:"parent_ids,omitempty"`
	WorkerReports       map[string]string          `json:"worker_reports,omitempty"`
	WorkerLinks         map[string]topicWorkerLink `json:"worker_links,omitempty"`
	WorkerLinksTrimmed  bool                       `json:"worker_links_trimmed,omitempty"`
	ActiveWorkers       []string                   `json:"active_workers,omitempty"`
	Stuck               bool                       `json:"stuck,omitempty"`
	FocusID             string                     `json:"focus_id,omitempty"`
	BranchCount         int                        `json:"branch_count,omitempty"`
	FullTitle           string                     `json:"full_title,omitempty"`
	PreviewRole         string                     `json:"preview_role,omitempty"`
	MissingRoot         *Quote                     `json:"missing_root,omitempty"`
	Progress            *topicProgress             `json:"progress,omitempty"`
	fromTail            int
}

// A worker can be mentioned in several conversations. Only an owned link
// can make a conversation active or connect it to a task file.
type topicWorkerLink struct {
	EntryID    string    `json:"entry_id"`
	MentionAt  time.Time `json:"mention_at,omitzero"`
	Structured bool      `json:"structured,omitempty"`
	Owns       bool      `json:"owns,omitempty"`
	TopicMatch bool      `json:"topic_match,omitempty"`
}

func peerThreadKeyGo(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "peer:") {
		return ""
	}
	rest := s[5:]
	sep := strings.IndexByte(rest, ':')
	if sep > 0 && sep < len(rest)-1 {
		return s
	}
	return ""
}

func isIgnoredThreadWorkerName(name string) bool {
	if name == "" || name == routerName || isHubSystemName(name) ||
		strings.HasPrefix(name, "h:") || strings.HasPrefix(name, "peer:") ||
		strings.HasPrefix(name, "peer-req:") || strings.HasPrefix(name, "peer-bc:") ||
		strings.HasPrefix(name, "peers:") {
		return true
	}
	switch strings.ToLower(name) {
	case "you", "你", "user", "system", "hub", "watchdog", "collie", "assistant", "router",
		"feishu", "lark", "telegram", "wechat", "github", "gitlab", "webhook",
		"timer", "定时", "cron", memGuardRef:
		return true
	}
	return false
}

// Chat writes and worker changes advance dirtyGen. Transactional chat
// deletion and retagging advance ChatRevision.
type topicRevision struct {
	dirty      uint64
	chat       int
	entryCount int // a successful flush may trim the window without a write
}

type topicWindowCacheKey struct {
	revision  topicRevision
	tasksSig  string
	pinsSig   string
	closedSig string
}

type superTopicsCache struct {
	revision  topicRevision
	key       topicWindowCacheKey
	groups    []SuperTopicView
	pending7d []PendingItem
	builds    uint64
	tasksSig  string
	tasks     []topicTaskRef
}

const (
	superTopicsRecallWindow = 14 * 24 * time.Hour
	maxColdRecallTopics     = 120
)

func (sp *Super) topicRevisionLocked() topicRevision {
	return topicRevision{sp.dirtyGen, sp.st.ChatRevision, len(sp.st.Entries)}
}

func topicPinsSignature(raw []string) string {
	pins := normalizePinnedTopics(raw)
	if len(pins) == 0 {
		return ""
	}
	return strings.Join(pins, "\x00")
}

func topicClosedSignature(raw map[string]string) string {
	closed := normalizeClosedTopics(raw)
	if len(closed) == 0 {
		return ""
	}
	keys := make([]string, 0, len(closed))
	for k := range closed {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(0)
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(closed[k])
	}
	return b.String()
}

func (sp *Super) topicGroups(ctx context.Context, st *State, revision topicRevision, h historySnapshot) []SuperTopicView {
	groups, _ := sp.topicGroupsAndPending7d(ctx, st, revision, h, sp.now(), nil, "")
	return groups
}

// topicGroupsAndPending7d builds (or reuses from topicsCache) both the topic
// graph and the 7-day unanswered pending list. When the cache key is unchanged
// (dirtyGen, chatRevision, entryCount, and when backed by SQLite, tasks/pins/
// closed signatures), it performs zero SQLite queries.
func (sp *Super) topicGroupsAndPending7d(ctx context.Context, st *State, revision topicRevision, h historySnapshot, now time.Time, tasks []topicTaskRef, tasksSig string) ([]SuperTopicView, []PendingItem) {
	groups, pending, _ := sp.topicGroupsAndPending7dErr(ctx, st, revision, h, now, tasks, tasksSig)
	return groups, pending
}

func (sp *Super) topicGroupsAndPending7dErr(ctx context.Context, st *State, revision topicRevision, h historySnapshot, now time.Time, tasks []topicTaskRef, tasksSig string) ([]SuperTopicView, []PendingItem, error) {
	rdb := sp.readDB()
	key := topicWindowCacheKey{revision: revision}
	if rdb != nil {
		key.tasksSig = tasksSig
		key.pinsSig = topicPinsSignature(st.PinnedTopics)
		key.closedSig = topicClosedSignature(st.ClosedTopics)
	}
	sp.topicsMu.Lock()
	defer sp.topicsMu.Unlock()
	cache := &sp.topicsCache
	if cache.builds != 0 && cache.key == key {
		return cache.groups, filterPendingByMaxAge(cache.pending7d, now, topicPendingMaxAge), nil
	}
	entries, err := sp.topicWindowEntries(ctx, st, h, now, tasks)
	groups := buildTopicGroups(entries, st.Workers)
	snap := State{
		Entries:    entries,
		Dismissed:  st.Dismissed,
		Workers:    st.Workers,
		PendingIDs: st.PendingIDs,
	}
	pendingAll, _ := pendingForThread(&snap, mainThread, time.Time{}, 0, func(id string) *Entry { return h.entries[id] })
	if err == nil {
		cache.revision, cache.key = revision, key
		cache.groups, cache.pending7d = groups, pendingAll
		cache.builds++
	}
	return groups, filterPendingByMaxAge(pendingAll, now, topicPendingMaxAge), err
}
