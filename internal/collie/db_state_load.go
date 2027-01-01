package collie

import (
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

func loadWorkers(db *sql.DB, into func(*Worker)) error {
	rows, err := db.Query(`SELECT label, origin_entry, data FROM workers`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var colLabel, colOrigin, data string
		if err := rows.Scan(&colLabel, &colOrigin, &data); err != nil {
			return err
		}
		w := new(Worker)
		if json.Unmarshal([]byte(data), w) == nil {
			if w.Label == "" && colLabel != "" {
				w.Label = cleanWorkerLabel(colLabel)
			} else if w.Label != "" {
				w.Label = cleanWorkerLabel(w.Label)
			}
			if w.OriginEntry == "" && colOrigin != "" {
				w.OriginEntry = strings.TrimSpace(colOrigin)
			} else if w.OriginEntry != "" {
				w.OriginEntry = strings.TrimSpace(w.OriginEntry)
			}
			if w.Topic != "" {
				w.Topic = cleanTopic(w.Topic)
			}
			into(w)
		}
	}
	return rows.Err()
}

func loadState(db *sql.DB, home string) (*State, error) {
	st, _, err := loadStateWithMeta(db, home)
	return st, err
}

// initState loads durable state from db and persists detected defaults on first
// initialization (when no "settings" row exists yet). Existing user settings
// are preserved losslessly without overwriting custom toggles or schedules.
func initState(db *sql.DB, home string, detect func(string) Settings) (*State, error) {
	st, _, hasSettings, err := loadStateWithKV(db, home)
	if err != nil {
		return nil, err
	}
	if !hasSettings {
		if detect == nil {
			detect = detectDefaultSettings
		}
		st.Settings = detect(home)
		b, err := json.Marshal(st.Settings)
		if err != nil {
			return nil, err
		}
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('settings',?) ON CONFLICT(k) DO NOTHING`, string(b)); err != nil {
			return nil, err
		}
	}
	return st, nil
}

func loadStateWithMeta(db *sql.DB, home string) (*State, bool, error) {
	st, _, hasSettings, err := loadStateWithKV(db, home)
	return st, hasSettings, err
}

func loadStateWithKV(db *sql.DB, home string) (*State, map[string]string, bool, error) {
	st := defaultState(home)
	kv := map[string]string{}
	rows, err := db.Query(`SELECT k, v FROM kv`)
	if err != nil {
		return nil, nil, false, err
	}
	for rows.Next() {
		var k, v string
		rows.Scan(&k, &v)
		kv[k] = v
	}
	rows.Close()
	// Router runtime state comes from the same startup read as the working set.
	// The live getters only decode these values in memory.
	st.routerKV = make(map[string]string)
	for _, key := range []string{
		kvRouterMissedEntriesKey, kvRouterBlockedTriggersKey, kvRouterActiveTurnKey,
		kvRouterFallbackKey, routerCanonicalKVKey, "router_run", "router_launch",
		dreamSkillSuggestionsKVKey, lastHandoverSessionKVKey,
	} {
		if raw, ok := kv[key]; ok {
			st.routerKV[key] = raw
		}
	}
	st.ChatRevision, _ = strconv.Atoi(kv["chat_revision"])
	if v, ok := kv["seq"]; ok {
		st.Seq, _ = strconv.Atoi(v)
	}
	v, hasSettings := kv["settings"]
	if hasSettings {
		// Clear default-on routine pointers before unmarshaling persisted
		// settings so omitted fields remain nil (never silently overwritten).
		st.Settings.MorningBrief = nil
		st.Settings.WeeklyReview = nil
		st.Settings.StaleFollow = nil
		st.Settings.ProactiveCheckin = nil
		json.Unmarshal([]byte(v), &st.Settings)
		st.Settings.migrateReply()
	}
	if v, ok := kv["dismissed"]; ok {
		var ids []string
		if json.Unmarshal([]byte(v), &ids) == nil {
			for _, id := range ids {
				if id != "" {
					st.Dismissed[id] = true
				}
			}
		}
	}
	if v, ok := kv["last_read_entry_id"]; ok {
		v = strings.TrimSpace(v)
		if isValidEntryID(v) {
			st.LastReadEntryID = v
		}
	}
	_, hasTopicReadFloor := kv["topic_read_floor"]
	if v, ok := kv["topic_read_floor"]; ok {
		v = strings.TrimSpace(v)
		if isValidEntryID(v) {
			st.TopicReadFloor = v
		}
	}

	var trig []*Trigger
	err = loadRows(db, `SELECT data FROM (SELECT data, n FROM triggers ORDER BY n DESC LIMIT 600) ORDER BY n`, func(t *Trigger) { trig = append(trig, t) })
	if err != nil {
		return nil, nil, false, err
	}
	// Keep older queued triggers in ascending ID order too.
	seen := map[string]bool{}
	for _, t := range trig {
		seen[t.ID] = true
	}
	var older []*Trigger
	err = loadRows(db, `SELECT data FROM triggers WHERE status='queued' ORDER BY n`, func(t *Trigger) {
		if !seen[t.ID] {
			older = append(older, t)
		}
	})
	if err != nil {
		return nil, nil, false, err
	}
	st.Triggers = append(older, trig...)
	loadEntryRows(db, `SELECT data, source_label, source_url, source_handoff FROM (SELECT data, source_label, source_url, source_handoff, n FROM entries ORDER BY n DESC LIMIT 600) ORDER BY n`, func(e *Entry) { st.Entries = append(st.Entries, e) })
	loadRows(db, `SELECT data FROM threads ORDER BY last_at DESC LIMIT 500`, func(t *Thread) { st.Threads[t.ID] = t })
	if err := loadWorkers(db, func(w *Worker) { st.Workers[w.Name] = w }); err != nil {
		return nil, nil, false, err
	}
	var loadedTimers []*Timer
	loadRows(db, `SELECT data FROM timers`, func(t *Timer) { loadedTimers = append(loadedTimers, t) })
	loadNow := time.Now()
	isIgnoredTrigger := func(id string) bool {
		var status string
		return id != "" && db.QueryRow(`SELECT status FROM triggers WHERE id = ?`, id).Scan(&status) == nil && status == "ignored"
	}
	for _, t := range loadedTimers {
		if t == nil {
			continue
		}
		if convergeOrphanTimerRuns(t.Runs, loadNow, isIgnoredTrigger) {
			if b, merr := json.Marshal(t); merr == nil {
				_, _ = db.Exec(`INSERT INTO timers(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`, t.ID, string(b))
			}
		}
		if kind, ok := builtinTimerKindFromTimer(t); ok {
			t.Builtin = true
			t.Kind = kind
			t.ID = builtinTimerID(kind)
			st.BuiltinTimers[kind] = t
		} else {
			st.Timers = append(st.Timers, t)
		}
	}
	migrateLegacyBuiltinTimers(db, st, kv, loadNow, isIgnoredTrigger)

	inMemEntries := make(map[string]*Entry, len(st.Entries))
	for _, e := range st.Entries {
		if e != nil && e.ID != "" {
			inMemEntries[e.ID] = e
		}
	}
	lookupEntry := func(id string) *Entry {
		if e := inMemEntries[id]; e != nil {
			return e
		}
		return loadEntryByID(db, id)
	}

	// Restore kv.pinned and losslessly merge any kv.later IDs from interim builds
	// once, then clear kv.later so unpinned items never resurrect on restart.
	seenPinned := map[string]bool{}
	appendPinIDs := func(raw string) {
		var ids []string
		if json.Unmarshal([]byte(raw), &ids) != nil {
			return
		}
		for _, id := range ids {
			id = strings.TrimSpace(id)
			if id == "" || seenPinned[id] {
				continue
			}
			if e := lookupEntry(id); !pinnableEntry(e) {
				continue
			}
			seenPinned[id] = true
			st.Pinned = append(st.Pinned, id)
		}
	}
	if pv, hasPinned := kv["pinned"]; hasPinned {
		appendPinIDs(pv)
	}
	if lv, hasLater := kv["later"]; hasLater {
		appendPinIDs(lv)
		if n := len(st.Pinned); n > maxPinned {
			st.Pinned = append([]string(nil), st.Pinned[n-maxPinned:]...)
		}
		merged := st.Pinned
		if merged == nil {
			merged = []string{}
		}
		if b, err := json.Marshal(merged); err == nil {
			_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('pinned',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
		}
		_, _ = db.Exec(`DELETE FROM kv WHERE k = 'later'`)
	} else if n := len(st.Pinned); n > maxPinned {
		st.Pinned = append([]string(nil), st.Pinned[n-maxPinned:]...)
	}
	if ptv, hasPinnedTopics := kv["pinned_topics"]; hasPinnedTopics {
		var topics []string
		if json.Unmarshal([]byte(ptv), &topics) == nil {
			cleaned := normalizePinnedTopics(topics)
			st.PinnedTopics = cleaned
			if !slices.Equal(topics, cleaned) {
				if b, err := json.Marshal(cleaned); err == nil {
					_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('pinned_topics',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
				}
			}
		}
	}
	if ctv, hasClosedTopics := kv["closed_topics"]; hasClosedTopics {
		var closed map[string]string
		if json.Unmarshal([]byte(ctv), &closed) == nil {
			cleaned := normalizeClosedTopics(closed)
			st.ClosedTopics = cleaned
			if !maps.Equal(closed, cleaned) {
				if b, err := json.Marshal(cleaned); err == nil {
					_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('closed_topics',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
				}
			}
		}
	}
	if tmv, hasTopicMeta := kv["topic_meta"]; hasTopicMeta {
		var meta map[string]TopicMeta
		if json.Unmarshal([]byte(tmv), &meta) == nil {
			cleaned := normalizeTopicMeta(meta)
			st.TopicMeta = cleaned
			if !topicMetaEqual(meta, cleaned) {
				if b, err := json.Marshal(cleaned); err == nil {
					_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('topic_meta',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
				}
			}
		}
	}
	trv, hasTopicReadCursors := kv["topic_read_cursors"]
	if hasTopicReadCursors {
		var cursors map[string]string
		if json.Unmarshal([]byte(trv), &cursors) == nil {
			var minRecentN int64
			cutoff7d := time.Now().Add(-topicReadCursorMaxAge).Unix()
			_ = db.QueryRow(`SELECT COALESCE(MIN(n), 0) FROM entries WHERE at >= ?`, cutoff7d).Scan(&minRecentN)
			cleaned := pruneTopicReadCursorsMap(cursors, st.ClosedTopics, st.TopicReadFloor, minRecentN)
			st.TopicReadCursors = cleaned
			if !maps.Equal(cursors, cleaned) {
				if b, err := json.Marshal(cleaned); err == nil {
					_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('topic_read_cursors',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
				}
			}
		}
	}
	if st.TopicReadFloor == "" && len(st.TopicReadCursors) == 0 && st.LastReadEntryID != "" {
		// One-time upgrade baseline: treat topics at or before the pre-upgrade
		// global watermark as already read without letting future global
		// timeline advances swallow newly arriving topics.
		st.TopicReadFloor = st.LastReadEntryID
	}
	_ = hasTopicReadFloor

	healDismissedEntryPicks(db, st)

	// Load or bootstrap kv.pending_ids, pruning --opt entries older than
	// pendingMaxAge (24h) or already answered by a subsequent user reply in
	// SQLite. Tracked --check cards never expire on age.
	nowLoad := time.Now()
	cutoff := nowLoad.Add(-pendingMaxAge).Unix()
	recentByID := make(map[string]*Entry, len(st.Entries))
	recentParentOf := make(map[string]string, len(st.Entries))
	var recentOrder []*Entry
	addRecent := func(e *Entry) {
		if e == nil || e.ID == "" {
			return
		}
		if _, dup := recentByID[e.ID]; dup {
			return
		}
		recentByID[e.ID] = e
		if e.Re != nil && e.Re.Entry != "" {
			recentParentOf[e.ID] = e.Re.Entry
		}
		recentOrder = append(recentOrder, e)
	}
	loadEntryRows(db, `SELECT data, source_label, source_url, source_handoff FROM entries WHERE at >= ? ORDER BY n`, addRecent, cutoff)
	for _, e := range st.Entries {
		addRecent(e)
	}
	userRepliesByThread := map[string][]*Entry{}
	for _, e := range recentOrder {
		if e.Role == "user" && e.Re != nil && e.Re.Entry != "" {
			th := normalizeThreadID(e.Thread)
			userRepliesByThread[th] = append(userRepliesByThread[th], e)
		}
	}
	isActiveUnansweredPending := func(e *Entry, keepColdCheck bool) bool {
		if e == nil || e.ID == "" || e.Role != "collie" {
			return false
		}
		if st.Dismissed[e.ID] || e.Pick != nil {
			return false
		}
		opts := cleanOptions(e.Options)
		if len(opts) == 0 && !e.Check {
			return false
		}
		if (len(opts) > 0 || !keepColdCheck) && !e.At.IsZero() && nowLoad.Sub(e.At) > pendingMaxAge {
			return false
		}
		th := normalizeThreadID(e.Thread)
		eNum := idNum(e.ID)
		eTopic := effectiveEntryTopicInMap(e, recentByID, st.Workers)
		for _, u := range userRepliesByThread[th] {
			if eNum > 0 && idNum(u.ID) > 0 && idNum(u.ID) <= eNum {
				continue
			}
			reID := u.Re.Entry
			if reID == e.ID {
				return false
			}
			// Walk strictly upward from reID to its ancestors so quoting an
			// upstream message never prunes later descendant pending items.
			if inReplyChain(reID, e.ID, recentParentOf) {
				uTopic := effectiveEntryTopicInMap(u, recentByID, st.Workers)
				if !topicsConflict(eTopic, uTopic) {
					return false
				}
			}
		}
		return true
	}

	if v, hasPending := kv["pending_ids"]; hasPending {
		var ids []string
		if json.Unmarshal([]byte(v), &ids) == nil {
			seenPend := map[string]bool{}
			for _, id := range ids {
				id = strings.TrimSpace(id)
				if id == "" || seenPend[id] {
					continue
				}
				e := recentByID[id]
				if e == nil {
					e = lookupEntry(id)
				}
				if !isActiveUnansweredPending(e, true) {
					continue
				}
				seenPend[id] = true
				st.PendingIDs = append(st.PendingIDs, id)
			}
			if n := len(st.PendingIDs); n > maxTrackedPending {
				st.PendingIDs = append([]string(nil), st.PendingIDs[n-maxTrackedPending:]...)
			}
			if len(st.PendingIDs) != len(ids) {
				pruned := st.PendingIDs
				if pruned == nil {
					pruned = []string{}
				}
				if b, err := json.Marshal(pruned); err == nil {
					_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('pending_ids',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b))
				}
			}
		}
	} else {
		// One-time bootstrap for existing databases: recover active (<24h),
		// unanswered --opt/--check entries from SQLite past the 600-entry window.
		seenPend := map[string]bool{}
		for _, e := range recentOrder {
			if seenPend[e.ID] || !isActiveUnansweredPending(e, false) {
				continue
			}
			seenPend[e.ID] = true
			st.PendingIDs = append(st.PendingIDs, e.ID)
		}
		if n := len(st.PendingIDs); n > maxTrackedPending {
			st.PendingIDs = append([]string(nil), st.PendingIDs[n-maxTrackedPending:]...)
		}
		if len(st.PendingIDs) > 0 || len(st.Entries) > 0 {
			boot := st.PendingIDs
			if boot == nil {
				boot = []string{}
			}
			if b, err := json.Marshal(boot); err == nil {
				_, _ = db.Exec(`INSERT INTO kv(k,v) VALUES('pending_ids',?) ON CONFLICT(k) DO NOTHING`, string(b))
			}
		}
	}
	return st, kv, hasSettings, nil
}

// healDismissedEntryPicks backfills Pick.State="dismissed" onto any action card
// recorded in kv.dismissed whose SQLite row still has pick == null (such as
// legacy --check dismissals before Pick persistence). Keeping entries.data.pick
// aligned ensures dismissed cold cards never resurrect after kv.dismissed trims
// past keepDismissed.
func healDismissedEntryPicks(db *sql.DB, st *State) {
	if db == nil || st == nil || len(st.Dismissed) == 0 {
		return
	}
	ids := make([]string, 0, len(st.Dismissed))
	for id, on := range st.Dismissed {
		if on && id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	inMem := make(map[string]*Entry, len(st.Entries))
	for _, e := range st.Entries {
		if e != nil && e.ID != "" {
			inMem[e.ID] = e
		}
	}
	var toHeal []*Entry
	for batch := range slices.Chunk(ids, 400) {
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		q := `SELECT data, source_label, source_url, source_handoff FROM entries
			WHERE id IN (` + strings.Repeat("?,", len(batch)-1) + `?)
			  AND json_valid(data)
			  AND json_extract(data,'$.role') = 'collie'
			  AND json_extract(data,'$.pick') IS NULL
			  AND (json_extract(data,'$.check') = 1 OR COALESCE(json_array_length(data,'$.options'), 0) > 0)`
		_ = loadEntryRows(db, q, func(e *Entry) {
			if e != nil && e.ID != "" && e.Pick == nil {
				e.Pick = &DecisionPick{State: "dismissed"}
				toHeal = append(toHeal, e)
				if mem := inMem[e.ID]; mem != nil && mem.Pick == nil {
					cp := *e.Pick
					mem.Pick = &cp
				}
			}
		}, args...)
	}
	if len(toHeal) == 0 {
		return
	}
	pinned := make(map[string]bool, len(st.Pinned))
	for _, id := range st.Pinned {
		pinned[id] = true
	}
	tx, err := db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	for _, e := range toHeal {
		if err := writeEntryWithSearch(tx, upsertEntrySQL, e, pinned); err != nil {
			return
		}
	}
	_ = tx.Commit()
}
