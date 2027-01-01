package collie

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"
)

type todayBucket struct {
	key                 string
	topic               string
	topicKey            string
	rootID              string
	latestID            string
	latestAt            time.Time
	latestChatID        string
	latestChatRole      string
	latestChatAt        time.Time
	latestChatSilentAck bool
	entries             []*Entry
	hasCollieReply      bool
	hasUserMsg          bool
	closedExplicit      bool
	closedAt            time.Time
}

type todayBucketSet struct {
	hr                      messageHistory
	dayEntries              []*Entry
	buckets                 map[string]*todayBucket
	bucketOrder             []string
	knownRootByTopic        map[string]string
	maxChatEntryByTopic     map[string]int64
	pendingItems            []PendingItem
	pendingByTopic          map[string]bool
	pendingByRoot           map[string]bool
	activeWorkersByTopic    map[string]bool
	blockedWorkersByTopic   map[string]bool
	blockedWorkerErrByTopic map[string]string
	activeWorkerCount       int
}

func isTodayTopicStillClosed(tk string, isToday bool, closedTopics map[string]string, activeWorkersByTopic map[string]bool, maxChatEntryByTopic map[string]int64) bool {
	if tk == "" {
		return false
	}
	archivedID, ok := closedTopics[tk]
	if !ok {
		return false
	}
	if isToday && activeWorkersByTopic[tk] {
		return false
	}
	if archivedID != "" && maxChatEntryByTopic[tk] > idNum(archivedID) {
		return false
	}
	return true
}

func collectTodayBuckets(
	ctx context.Context,
	now, dayStart, dayEnd time.Time,
	loc *time.Location,
	isToday bool,
	st *State,
	cached map[string]*Entry,
	rdb *sql.DB,
	closedTopics map[string]string,
	topicMeta map[string]TopicMeta,
	workers []*Worker,
) (*todayBucketSet, error) {
	h := indexHistory(st, cached)
	var readErr error
	recordReadErr := func(err error) {
		if err != nil && readErr == nil {
			readErr = err
		}
	}

	// Collect all entries on [dayStart, dayEnd): read-only SQLite WAL + in-memory entries.
	dayByID := make(map[string]*Entry, 64)
	addDayEntry := func(e *Entry) {
		if e == nil || e.ID == "" || e.At.IsZero() || !entryInThread(e, mainThread) {
			return
		}
		atLocal := e.At.In(loc)
		if atLocal.Before(dayStart) || !atLocal.Before(dayEnd) {
			return
		}
		if _, dup := dayByID[e.ID]; dup {
			return
		}
		dayByID[e.ID] = e
		if _, known := h.entries[e.ID]; !known {
			h.entries[e.ID] = e
		}
	}
	if rdb != nil {
		recordReadErr(loadEntryRows(rdb, `SELECT data, source_label, source_url, source_handoff FROM entries WHERE at >= ? AND at < ? ORDER BY n`, addDayEntry, dayStart.Unix(), dayEnd.Unix()))
	}
	for _, e := range st.Entries {
		addDayEntry(e)
	}

	dayEntries := make([]*Entry, 0, len(dayByID))
	for _, e := range dayByID {
		dayEntries = append(dayEntries, e)
	}
	sort.Slice(dayEntries, func(i, j int) bool {
		if !dayEntries[i].At.Equal(dayEntries[j].At) {
			return dayEntries[i].At.Before(dayEntries[j].At)
		}
		return idNum(dayEntries[i].ID) < idNum(dayEntries[j].ID)
	})

	// Collect ancestor / closed / worker origin links so topic attribution and root IDs
	// work accurately even for conversations that started days earlier.
	var linkRoots []string
	linkRoots = append(linkRoots, pendingHistoryRoots(st)...)
	for _, e := range dayEntries {
		if e.Re != nil && e.Re.Entry != "" {
			linkRoots = append(linkRoots, e.Re.Entry)
		}
		if e.Re != nil && e.Re.Worker != "" {
			if w := st.Workers[e.Re.Worker]; w != nil && w.OriginEntry != "" {
				linkRoots = append(linkRoots, w.OriginEntry)
			}
		}
		if e.Role == "event" && isWorkerEntryRef(e.Ref) {
			if w := st.Workers[e.Ref]; w != nil && w.OriginEntry != "" {
				linkRoots = append(linkRoots, w.OriginEntry)
			}
		}
	}
	for tk, closedID := range closedTopics {
		if closedID != "" {
			if m, ok := topicMeta[tk]; ok && !m.ClosedAt.IsZero() {
				ca := m.ClosedAt.In(loc)
				if !ca.Before(dayStart) && ca.Before(dayEnd) {
					linkRoots = append(linkRoots, closedID)
				}
			}
		}
	}
	for _, wk := range workers {
		if wk != nil && strings.TrimSpace(wk.OriginEntry) != "" {
			linkRoots = append(linkRoots, strings.TrimSpace(wk.OriginEntry))
		}
	}
	recordReadErr(h.loadEntryLinks(ctx, rdb, st, linkRoots))

	// Align chat-entry (topic, rootID) attribution with canonical buildTopicGroups
	// so Today buckets match /api/super/topics/view, Notebook, and topic_read_cursors
	// even when a reply quotes an event entry, a sibling/later branch adds a topic,
	// or a worker/peer thread merges multiple messages.
	type todayCanonGroup struct {
		topic    string
		topicKey string
		rootID   string
	}
	buildCanonGroups := func() map[string]todayCanonGroup {
		allLoaded := make([]*Entry, 0, len(h.entries))
		for _, e := range h.entries {
			if e != nil && e.ID != "" && entryInThread(e, mainThread) {
				allLoaded = append(allLoaded, e)
			}
		}
		sort.Slice(allLoaded, func(i, j int) bool {
			ni, nj := idNum(allLoaded[i].ID), idNum(allLoaded[j].ID)
			if ni != nj {
				return ni < nj
			}
			if !allLoaded[i].At.Equal(allLoaded[j].At) {
				return allLoaded[i].At.Before(allLoaded[j].At)
			}
			return allLoaded[i].ID < allLoaded[j].ID
		})
		groups := buildTopicGroups(allLoaded, st.Workers)
		out := make(map[string]todayCanonGroup, len(allLoaded))
		for _, g := range groups {
			tk := normalizeTopicKey(g.Topic)
			cg := todayCanonGroup{topic: g.Topic, topicKey: tk, rootID: g.RootID}
			for _, eid := range g.EntryIDs {
				if eid != "" {
					out[eid] = cg
				}
			}
			if g.RootID != "" {
				if _, exists := out[g.RootID]; !exists {
					out[g.RootID] = cg
				}
			}
		}
		return out
	}
	canonByEntry := buildCanonGroups()
	if rdb != nil {
		// If an untagged day chat entry hangs off a chain whose root may have cold
		// tagged siblings/descendants in SQLite (e.g. from an earlier day), hydrate
		// those descendants via entries_reply_target so buildTopicGroups stays exact.
		var untaggedRoots []string
		seenRoot := map[string]bool{}
		for _, e := range dayEntries {
			if e == nil || (e.Role != "user" && e.Role != "collie") {
				continue
			}
			cg, ok := canonByEntry[e.ID]
			if !ok || cg.topicKey != "" || cg.rootID == "" || seenRoot[cg.rootID] {
				continue
			}
			seenRoot[cg.rootID] = true
			untaggedRoots = append(untaggedRoots, cg.rootID)
		}
		if len(untaggedRoots) > 0 {
			descIDs, err := queryReplyDescendantIDs(ctx, rdb, untaggedRoots)
			recordReadErr(err)
			if err == nil && len(descIDs) > 0 {
				var missingDesc []string
				for _, id := range descIDs {
					if id != "" && h.entries[id] == nil {
						missingDesc = append(missingDesc, id)
					}
				}
				if len(missingDesc) > 0 {
					loadErr := h.loadEntries(ctx, rdb, missingDesc, st.offWindowAcks)
					recordReadErr(loadErr)
					if loadErr == nil {
						canonByEntry = buildCanonGroups()
					}
				}
			}
		}
	}
	hr := h.reader(st.Workers)

	// Open pending items & active workers (live signals for today).
	pendingItems, _ := pendingForThread(st, mainThread, now, pendingMaxAge, hr.entry)
	pendingByTopic := map[string]bool{}
	pendingByRoot := map[string]bool{}
	for _, p := range pendingItems {
		if tk := normalizeTopicKey(p.Topic); tk != "" {
			pendingByTopic[tk] = true
		}
		if cg, ok := canonByEntry[p.ID]; ok {
			if cg.topicKey != "" {
				pendingByTopic[cg.topicKey] = true
			}
			if cg.rootID != "" {
				pendingByRoot[cg.rootID] = true
			}
		}
		if pe := hr.entry(p.ID); pe != nil {
			if tk := normalizeTopicKey(hr.topic(pe)); tk != "" {
				pendingByTopic[tk] = true
			}
			if root := resolveTodayEntryRoot(pe, hr.entry); root != "" {
				pendingByRoot[root] = true
			}
		}
	}

	activeWorkersByTopic := map[string]bool{}
	blockedWorkersByTopic := map[string]bool{}
	blockedWorkerErrByTopic := map[string]string{}
	blockedWorkerErrAtByTopic := map[string]time.Time{}
	activeWorkerCount := 0
	for _, wk := range workers {
		if wk == nil || isNotebookInactiveWorker(wk) {
			continue
		}
		activeWorkerCount++
		tp := cleanTopic(wk.Topic)
		if tp == "" && strings.TrimSpace(wk.OriginEntry) != "" {
			if orig := hr.entry(strings.TrimSpace(wk.OriginEntry)); orig != nil {
				tp = hr.topic(orig)
			}
		}
		if tk := normalizeTopicKey(tp); tk != "" {
			activeWorkersByTopic[tk] = true
			if wk.Status == "blocked" || wk.Status == "error" || wk.Status == "failed" {
				blockedWorkersByTopic[tk] = true
				if errText := strings.TrimSpace(wk.LastError); errText != "" {
					wkAt := wk.ReportAt
					if wkAt.IsZero() {
						wkAt = wk.CreatedAt
					}
					if prevAt, ok := blockedWorkerErrAtByTopic[tk]; !ok || !wkAt.Before(prevAt) {
						blockedWorkerErrByTopic[tk] = errText
						blockedWorkerErrAtByTopic[tk] = wkAt
					}
				}
			}
		}
	}

	// Build max known entry num per topic key (across loaded state) so we can verify
	// whether a closed_topics watermark is still closed (not auto-reopened by newer chat).
	maxChatEntryByTopic := map[string]int64{}
	knownRootByTopic := map[string]string{}
	knownTitleByTopic := map[string]string{}
	recordTopicEntry := func(e *Entry) {
		if e == nil || e.ID == "" || !entryInThread(e, mainThread) {
			return
		}
		tp := ""
		rootID := ""
		if e.Role == "user" || e.Role == "collie" {
			if cg, ok := canonByEntry[e.ID]; ok {
				tp = cg.topic
				rootID = cg.rootID
			}
		}
		if tp == "" {
			tp = hr.topic(e)
		}
		if tp == "" {
			if e.Role == "user" || e.Role == "collie" {
				if rootID == "" {
					rootID = resolveTodayEntryRoot(e, hr.entry)
				}
				if rootID != "" {
					if rk := cleanClosedTopicKey(rootID); rk != "" {
						if n := idNum(e.ID); n > maxChatEntryByTopic[rk] {
							maxChatEntryByTopic[rk] = n
						}
					}
				}
			}
			return
		}
		tk := normalizeTopicKey(tp)
		if tk == "" {
			return
		}
		if knownTitleByTopic[tk] == "" {
			knownTitleByTopic[tk] = tp
		}
		candRoot := rootID
		if candRoot == "" {
			candRoot = e.ID
		}
		if r := knownRootByTopic[tk]; r == "" || idNum(candRoot) < idNum(r) {
			knownRootByTopic[tk] = candRoot
		}
		if e.Role == "user" || e.Role == "collie" {
			if n := idNum(e.ID); n > maxChatEntryByTopic[tk] {
				maxChatEntryByTopic[tk] = n
			}
		}
	}
	for _, e := range st.Entries {
		recordTopicEntry(e)
	}
	for _, e := range dayEntries {
		recordTopicEntry(e)
	}

	buckets := map[string]*todayBucket{}
	bucketOrder := make([]string, 0, 16)
	getBucket := func(key, topic, topicKey, rootID string) *todayBucket {
		b, ok := buckets[key]
		if !ok {
			b = &todayBucket{key: key, topic: topic, topicKey: topicKey, rootID: rootID}
			buckets[key] = b
			bucketOrder = append(bucketOrder, key)
			return b
		}
		if b.topic == "" && topic != "" {
			b.topic = topic
		}
		if rootID != "" && (b.rootID == "" || idNum(rootID) < idNum(b.rootID)) {
			b.rootID = rootID
		}
		return b
	}

	for _, e := range dayEntries {
		if e.Role != "user" && e.Role != "collie" && !(e.Role == "event" && (e.Tone == "done" || e.Tone == "error" || e.Tone == "blocked" || len(e.Files) > 0)) {
			continue
		}
		var tp, tk, chainRoot string
		if e.Role == "user" || e.Role == "collie" {
			if cg, ok := canonByEntry[e.ID]; ok {
				tp = cg.topic
				tk = cg.topicKey
				chainRoot = cg.rootID
			}
		} else if e.Re != nil && e.Re.Entry != "" {
			if cg, ok := canonByEntry[strings.TrimSpace(e.Re.Entry)]; ok {
				tp = cg.topic
				tk = cg.topicKey
				chainRoot = cg.rootID
			}
		}
		if tp == "" {
			tp = hr.topic(e)
			tk = normalizeTopicKey(tp)
		}
		if chainRoot == "" {
			chainRoot = resolveTodayEntryRoot(e, hr.entry)
		}
		if chainRoot == "" {
			chainRoot = e.ID
		}
		var bKey, rootID string
		if tk != "" {
			bKey = "t:" + tk
			rootID = knownRootByTopic[tk]
			if rootID == "" {
				rootID = chainRoot
			}
		} else {
			bKey = "r:" + chainRoot
			rootID = chainRoot
		}
		b := getBucket(bKey, tp, tk, rootID)
		b.entries = append(b.entries, e)
		if e.Role == "collie" {
			b.hasCollieReply = true
		} else if e.Role == "user" {
			b.hasUserMsg = true
		}
		if b.latestAt.IsZero() || e.At.After(b.latestAt) || (e.At.Equal(b.latestAt) && idNum(e.ID) > idNum(b.latestID)) {
			b.latestAt = e.At
			b.latestID = e.ID
		}
		if (e.Role == "user" || e.Role == "collie") && idNum(e.ID) > idNum(b.latestChatID) {
			b.latestChatID = e.ID
			b.latestChatRole = e.Role
			b.latestChatAt = e.At
			b.latestChatSilentAck = e.SilentAck
		}
	}

	// Include topics explicitly closed on target day even if their last message was earlier.
	for tk, closedID := range closedTopics {
		if !isTodayTopicStillClosed(tk, isToday, closedTopics, activeWorkersByTopic, maxChatEntryByTopic) {
			continue
		}
		meta, hasMeta := topicMeta[tk]
		if !hasMeta || meta.ClosedAt.IsZero() {
			continue
		}
		caLocal := meta.ClosedAt.In(loc)
		if caLocal.Before(dayStart) || !caLocal.Before(dayEnd) {
			continue
		}
		bKey := "t:" + tk
		if existing, ok := buckets[bKey]; ok {
			existing.closedExplicit = true
			existing.closedAt = meta.ClosedAt
			continue
		}
		if isDigitsRef(tk, 'e') {
			bKey = "r:" + tk
			if existing, ok := buckets[bKey]; ok {
				existing.closedExplicit = true
				existing.closedAt = meta.ClosedAt
				continue
			}
		}
		refEntry := hr.entry(closedID)
		displayTopic := knownTitleByTopic[tk]
		if displayTopic == "" && refEntry != nil {
			displayTopic = hr.topic(refEntry)
		}
		if displayTopic == "" && !isDigitsRef(tk, 'e') {
			displayTopic = tk
		}
		rootID := knownRootByTopic[tk]
		if rootID == "" && refEntry != nil {
			if cg, ok := canonByEntry[refEntry.ID]; ok && cg.rootID != "" {
				rootID = cg.rootID
			} else {
				rootID = resolveTodayEntryRoot(refEntry, hr.entry)
			}
		}
		if rootID == "" {
			rootID = closedID
		}
		if rootID == "" && isDigitsRef(tk, 'e') {
			rootID = tk
		}
		b := getBucket(bKey, displayTopic, tk, rootID)
		b.closedExplicit = true
		b.closedAt = meta.ClosedAt
		b.latestID = firstNonEmpty(closedID, rootID)
		b.latestAt = meta.ClosedAt
		if refEntry != nil {
			b.entries = append(b.entries, refEntry)
		}
	}

	// Load cold SQLite entries for any legacy closed topics (no ClosedAt) present
	// in today's buckets so we can check whether their closedID belongs to this day.
	var legacyClosedIDs []string
	for _, bKey := range bucketOrder {
		b := buckets[bKey]
		if b == nil || b.closedExplicit {
			continue
		}
		checkKey := b.topicKey
		if checkKey == "" {
			checkKey = cleanClosedTopicKey(b.rootID)
		}
		closedID, ok := closedTopics[checkKey]
		if !ok || closedID == "" {
			continue
		}
		if m, hasM := topicMeta[checkKey]; hasM && !m.ClosedAt.IsZero() {
			continue
		}
		if hr.entry(closedID) == nil {
			legacyClosedIDs = append(legacyClosedIDs, closedID)
		}
	}
	if len(legacyClosedIDs) > 0 {
		recordReadErr(h.loadEntryLinks(ctx, rdb, st, legacyClosedIDs))
	}

	return &todayBucketSet{
		hr:                      hr,
		dayEntries:              dayEntries,
		buckets:                 buckets,
		bucketOrder:             bucketOrder,
		knownRootByTopic:        knownRootByTopic,
		maxChatEntryByTopic:     maxChatEntryByTopic,
		pendingItems:            pendingItems,
		pendingByTopic:          pendingByTopic,
		pendingByRoot:           pendingByRoot,
		activeWorkersByTopic:    activeWorkersByTopic,
		blockedWorkersByTopic:   blockedWorkersByTopic,
		blockedWorkerErrByTopic: blockedWorkerErrByTopic,
		activeWorkerCount:       activeWorkerCount,
	}, readErr
}

func buildTodayTopicSections(
	s *Server,
	bs *todayBucketSet,
	now, dayStart, dayEnd time.Time,
	loc *time.Location,
	isToday bool,
	closedTopics map[string]string,
	topicMeta map[string]TopicMeta,
	readFloor int64,
	hasReadState bool,
	readCursors map[string]string,
	activeRouterErr *RouterErrorView,
) ([]todayTopicItem, []todayTopicItem, []todayQuietItem, int) {
	hr := bs.hr
	dayEntries := bs.dayEntries
	buckets := bs.buckets
	bucketOrder := bs.bucketOrder
	maxChatEntryByTopic := bs.maxChatEntryByTopic
	pendingByTopic := bs.pendingByTopic
	pendingByRoot := bs.pendingByRoot
	activeWorkersByTopic := bs.activeWorkersByTopic
	blockedWorkersByTopic := bs.blockedWorkersByTopic
	blockedWorkerErrByTopic := bs.blockedWorkerErrByTopic

	recent := make([]todayTopicItem, 0, len(bucketOrder))
	done := make([]todayTopicItem, 0, len(bucketOrder))
	quietFromEvents := make([]todayQuietItem, 0)
	totalArtifacts := 0

	for _, bKey := range bucketOrder {
		b := buckets[bKey]
		if b == nil {
			continue
		}
		// Skip pure standalone untagged noise (e.g. a lone tiny user message without reply,
		// artifacts, or explicit close/summary).
		if b.topicKey == "" && !b.hasCollieReply && !b.closedExplicit {
			hasFiles := false
			for _, e := range b.entries {
				if len(e.Files) > 0 {
					hasFiles = true
					break
				}
			}
			if !hasFiles && len(b.entries) <= 1 {
				if len(b.entries) == 0 || isTodayShortReceipt(b.entries[0].Text) {
					continue
				}
			}
		}

		// Collect that day's deliverable artifacts for this topic.
		artCol := newArtifactCollector()
		for i := len(b.entries) - 1; i >= 0; i-- {
			e := b.entries[i]
			if e == nil || e.At.IsZero() {
				continue
			}
			atLocal := e.At.In(loc)
			if atLocal.Before(dayStart) || !atLocal.Before(dayEnd) {
				continue
			}
			if e.Role != "collie" && !(e.Role == "event" && e.Tone == "done") && len(e.Files) == 0 {
				continue
			}
			artCol.collectEntry(s, e, b.topic, b.rootID, true)
		}
		rawArtifacts := artCol.finish(maxTodayArtifactsPerTopic, true)
		artifacts := make([]todayArtifactItem, 0, len(rawArtifacts))
		for _, a := range rawArtifacts {
			artifacts = append(artifacts, todayArtifactItem{
				Kind:    a.Kind,
				Path:    a.Path,
				URL:     a.URL,
				Name:    a.Name,
				Title:   a.Title,
				Ext:     a.Ext,
				EntryID: a.EntryID,
				At:      a.At,
			})
		}

		// Resolve explicit summary vs high-SNR fallback summary (with pleasantry
		// purification via todayGist and human-friendly error mapping).
		metaKey := b.topicKey
		if metaKey == "" {
			metaKey = cleanTopicMetaKey(b.rootID)
		}
		meta, hasMeta := topicMeta[metaKey]
		hasPending := (b.topicKey != "" && pendingByTopic[b.topicKey]) || (b.rootID != "" && pendingByRoot[b.rootID])
		hasActiveWorker := b.topicKey != "" && activeWorkersByTopic[b.topicKey]
		hasBlockedWorker := b.topicKey != "" && blockedWorkersByTopic[b.topicKey]
		blockedWorkerErr := ""
		if isToday && hasBlockedWorker && b.topicKey != "" {
			blockedWorkerErr = blockedWorkerErrByTopic[b.topicKey]
		}

		summary := ""
		summarySource := ""
		errorKind := ""
		if hasMeta && meta.Summary != "" {
			// Use explicit summary if it belongs to this day or an earlier/unset timestamp
			// (avoid leaking a future day's summary onto yesterday's historical view).
			if meta.UpdatedAt.IsZero() || meta.UpdatedAt.In(loc).Before(dayEnd) {
				if ek, friendly := todayFriendlyErrorStrict(meta.Summary); ek != "" {
					summary = friendly
					errorKind = ek
					summarySource = "error"
				} else {
					summary = cleanTodayExplicitSummary(meta.Summary)
					summarySource = "explicit"
				}
			}
		}
		if summary == "" && blockedWorkerErr != "" {
			if ek, friendly := todayFriendlyError(blockedWorkerErr); ek != "" {
				summary = friendly
				errorKind = ek
				summarySource = "error"
			}
		}
		if summary == "" {
			ek, fb := extractTodayFallbackSummaryWithError(b.entries)
			if fb != "" {
				summary = fb
				errorKind = ek
				if ek != "" {
					summarySource = "error"
				} else {
					summarySource = "fallback"
				}
			}
		}

		// Determine title.
		title := b.topic
		if title == "" {
			title = deriveTodayUntitledTopicTitle(b.entries, hr.entry, b.rootID)
		}
		if title == "" {
			title = b.rootID
		}
		if summary == "" {
			summary = title
			summarySource = "fallback"
		}

		// Closed check.
		closed := b.closedExplicit
		if !closed {
			checkKey := b.topicKey
			if checkKey == "" {
				checkKey = cleanClosedTopicKey(b.rootID)
			}
			if isTodayTopicStillClosed(checkKey, isToday, closedTopics, activeWorkersByTopic, maxChatEntryByTopic) {
				if hasMeta && !meta.ClosedAt.IsZero() {
					ca := meta.ClosedAt.In(loc)
					closed = !ca.Before(dayStart) && ca.Before(dayEnd)
				} else if closedID := closedTopics[checkKey]; closedID != "" {
					// Legacy closed topic without ClosedAt: verify closedID's timestamp belongs to this day.
					if ce := hr.entry(closedID); ce != nil && !ce.At.IsZero() {
						ca := ce.At.In(loc)
						closed = !ca.Before(dayStart) && ca.Before(dayEnd)
					}
				}
			}
		}

		// Unread check aligned with projectTopicsWithBusy (super_topics.go:2825,2896):
		// requires latest chat entry from collie (non-silent-ack), established read state,
		// within read cursor max age, and newer than effective read cursor/floor.
		unread := false
		if isToday && !closed && hasReadState && b.latestChatRole == "collie" && !b.latestChatSilentAck && b.latestChatID != "" {
			inReadAge := b.latestChatAt.IsZero() || now.IsZero() || now.Sub(b.latestChatAt) <= topicReadCursorMaxAge
			cursorN := max(readFloor, lookupTopicReadCursorNum(readCursors, b.topic, b.rootID))
			if lk := cleanTopicReadKey(b.latestChatID); lk != "" {
				cursorN = max(cursorN, idNum(readCursors[lk]))
			}
			unread = inReadAge && idNum(b.latestChatID) > cursorN
		}

		displayAt := b.latestAt
		if closed && !b.closedAt.IsZero() && b.closedAt.After(displayAt) {
			displayAt = b.closedAt
		}
		timeStr := ""
		if !displayAt.IsZero() {
			timeStr = displayAt.In(loc).Format("15:04")
		}

		// Resolve recovered standalone router CLI auth error events (emitted as
		// untagged `event` entries with Ref==routerName, Tone=="error", errorKind=="auth"):
		// once Collie subsequently replies normally, completes a session handoff,
		// or switches to a different engine (and no live auth error remains for
		// the same engine today), the earlier notice is no longer pending.
		routerErrRecovered := false
		quietReasonKind := ""
		if errorKind == "auth" && b.topic == "" && !b.hasUserMsg && !b.hasCollieReply && len(b.entries) > 0 {
			allRouterErr := true
			for _, e := range b.entries {
				if e == nil || e.Role != "event" || e.Ref != routerName || e.Tone != "error" {
					allRouterErr = false
					break
				}
			}
			if allRouterErr && isStandaloneRouterErrorRecovered(b.entries[len(b.entries)-1], dayEntries, isToday, activeRouterErr) {
				routerErrRecovered = true
				errorKind = ""
				summary = ""
				summarySource = ""
				quietReasonKind = "recovered"
			}
		}

		itemRootID := b.rootID
		if !b.hasUserMsg && !b.hasCollieReply && b.topic == "" {
			itemRootID = ""
		}
		item := todayTopicItem{
			Topic:         b.topic,
			Title:         title,
			RootID:        itemRootID,
			LatestID:      firstNonEmpty(b.latestID, b.rootID),
			LatestAt:      displayAt,
			Time:          timeStr,
			Summary:       summary,
			SummarySource: summarySource,
			ErrorKind:     errorKind,
			Unread:        unread,
			Closed:        closed,
			Artifacts:     artifacts,
		}

		// Classify into done vs recent vs quiet (mutually exclusive — zero duplicate rows).
		hasArtifacts := len(artifacts) > 0
		liveBlocking := isToday && (hasPending || hasActiveWorker || hasBlockedWorker || errorKind != "")
		hasEventAlert := false
		if !routerErrRecovered {
			for _, e := range b.entries {
				if e != nil && (e.Tone == "error" || e.Tone == "blocked") {
					hasEventAlert = true
					break
				}
			}
		}
		isPureUntaggedEvent := b.topic == "" && itemRootID == ""
		if isPureUntaggedEvent && !closed && !hasArtifacts && !hasPending && !hasActiveWorker && !hasBlockedWorker && !hasEventAlert && errorKind == "" {
			reason := ""
			if quietReasonKind == "" && summary != "" && summary != title {
				reason = summary
			}
			quietFromEvents = append(quietFromEvents, todayQuietItem{
				ID:         firstNonEmpty(b.latestID, b.rootID),
				Kind:       "event",
				Title:      title,
				Time:       timeStr,
				FiredAt:    displayAt,
				Status:     "silent",
				ReasonKind: quietReasonKind,
				Reason:     reason,
			})
			continue
		}
		if closed {
			item.Status = "done"
			item.DoneReason = "closed"
			totalArtifacts += len(artifacts)
			done = append(done, item)
		} else if hasArtifacts && !liveBlocking {
			item.Status = "done"
			item.DoneReason = "artifact"
			totalArtifacts += len(artifacts)
			done = append(done, item)
		} else {
			switch {
			case isToday && (hasPending || hasBlockedWorker || errorKind != ""):
				item.Status = "attn"
			case isToday && hasActiveWorker:
				item.Status = "running"
			case unread:
				item.Status = "unread"
			default:
				item.Status = "active"
			}
			// Keep recent rows crisp (artifacts surface on done deliverables).
			item.Artifacts = nil
			recent = append(recent, item)
		}
	}

	sortTodayItems := func(list []todayTopicItem) {
		sort.SliceStable(list, func(i, j int) bool {
			if !list[i].LatestAt.Equal(list[j].LatestAt) {
				return list[i].LatestAt.After(list[j].LatestAt)
			}
			return idNum(list[i].LatestID) > idNum(list[j].LatestID)
		})
	}
	sortTodayItems(recent)
	sortTodayItems(done)

	return recent, done, quietFromEvents, totalArtifacts
}

func buildTodayScheduleAndQuiet(
	now, dayStart, dayEnd time.Time,
	dateStr string,
	loc *time.Location,
	isToday bool,
	timers, allTimers []*Timer,
	builtinTimers map[string]*Timer,
	knownRootByTopic map[string]string,
	quietFromEvents []todayQuietItem,
	recent, done []todayTopicItem,
	totalArtifacts, openPendingCount, activeWorkerCount int,
) ([]todayTimerItem, []todayQuietItem, todayStats) {
	// Remaining un-fired timers for today only (sorted by NextRun ASC).
	remainingTimers := make([]todayTimerItem, 0, 8)
	if isToday {
		for _, tm := range sortedTimers(timers) {
			if tm == nil || !tm.Enabled || tm.NextRun.IsZero() {
				continue
			}
			nextLocal := tm.NextRun.In(loc)
			if nextLocal.Before(now) || !nextLocal.Before(dayEnd) {
				continue
			}
			tmTopic := cleanTopic(tm.Topic)
			tmRoot := ""
			if tk := normalizeTopicKey(tmTopic); tk != "" {
				tmRoot = knownRootByTopic[tk]
			}
			title := clipRunes(stripMarkdownInline(oneLine(tm.Text)), 80)
			if title == "" {
				title = tmTopic
			}
			remainingTimers = append(remainingTimers, todayTimerItem{
				ID:      tm.ID,
				Time:    nextLocal.Format("15:04"),
				NextRun: tm.NextRun,
				Title:   title,
				Spec:    tm.Spec,
				Topic:   tmTopic,
				RootID:  tmRoot,
			})
		}
	}

	quiet := collectTodayQuietRuns(allTimers, builtinTimers, dayStart, dayEnd, dateStr, loc)
	if len(quietFromEvents) > 0 {
		quiet = append(quiet, quietFromEvents...)
		sort.SliceStable(quiet, func(i, j int) bool {
			if !quiet[i].FiredAt.Equal(quiet[j].FiredAt) {
				return quiet[i].FiredAt.After(quiet[j].FiredAt)
			}
			return quiet[i].ID < quiet[j].ID
		})
	}

	if !isToday {
		openPendingCount = 0
		activeWorkerCount = 0
	}
	hasActionableRecent := false
	for _, it := range recent {
		if it.Unread || it.Status == "unread" || it.Status == "attn" || it.Status == "running" {
			hasActionableRecent = true
			break
		}
	}
	wrappedUp := isToday && len(done) > 0 && openPendingCount == 0 && activeWorkerCount == 0 && len(remainingTimers) == 0 && !hasActionableRecent

	return remainingTimers, quiet, todayStats{
		RecentCount:         len(recent),
		DoneCount:           len(done),
		ArtifactCount:       totalArtifacts,
		RemainingTimerCount: len(remainingTimers),
		QuietCount:          len(quiet),
		OpenPendingCount:    openPendingCount,
		ActiveWorkerCount:   activeWorkerCount,
		WrappedUp:           wrappedUp,
	}
}
