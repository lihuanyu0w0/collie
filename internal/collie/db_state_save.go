package collie

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strconv"
)

// flushCache remembers the last payload or 128-bit digest persisted to SQLite
// for each row in a Super's working set so frequent flushes only upsert rows
// that changed. Unbounded collections (workers, timers) store compact flushSigs
// instead of multi-megabyte raw JSON strings.
type flushCache struct {
	kv           map[string]string
	triggers     map[string]flushSig
	threads      map[string]string
	workers      map[string]flushSig
	workerQuicks map[string]workerQuick
	entries      map[string]string
	timers       map[string]flushSig
	// search maps search doc IDs to their indexed content hash, letting both
	// saveStateCached and the search path skip unchanged documents.
	search map[string]string
	// workerTopics caches the per-topic aggregate across sp.st.Workers so
	// incremental flushes with unchanged workers avoid re-scanning 3,000+ workers
	// to rebuild topic search docs.
	workerTopics      map[string]topicAgg
	workerTopicsCount int
	topicAggs         map[string]topicAgg
}

func newFlushCache() *flushCache {
	return &flushCache{
		kv:           map[string]string{},
		triggers:     map[string]flushSig{},
		threads:      map[string]string{},
		workers:      map[string]flushSig{},
		workerQuicks: map[string]workerQuick{},
		entries:      map[string]string{},
		timers:       map[string]flushSig{},
		search:       map[string]string{},
		topicAggs:    map[string]topicAgg{},
	}
}

func (c *flushCache) ensureMaps() {
	if c == nil {
		return
	}
	if c.kv == nil {
		c.kv = map[string]string{}
	}
	if c.triggers == nil {
		c.triggers = map[string]flushSig{}
	}
	if c.threads == nil {
		c.threads = map[string]string{}
	}
	if c.workers == nil {
		c.workers = map[string]flushSig{}
	}
	if c.workerQuicks == nil {
		c.workerQuicks = map[string]workerQuick{}
	}
	if c.entries == nil {
		c.entries = map[string]string{}
	}
	if c.timers == nil {
		c.timers = map[string]flushSig{}
	}
	if c.search == nil {
		c.search = map[string]string{}
	}
	if c.topicAggs == nil {
		c.topicAggs = map[string]topicAgg{}
	}
}

func (c *flushCache) invalidateWorker(name string) {
	if c == nil {
		return
	}
	delete(c.workers, name)
	delete(c.workerQuicks, name)
	c.workerTopics = nil
}

func (c *flushCache) invalidateTimer(id string) {
	if c == nil {
		return
	}
	delete(c.timers, id)
}

func (c *flushCache) prune(st *State) {
	if c == nil || st == nil {
		return
	}
	if len(c.triggers) > len(st.Triggers) {
		keep := make(map[string]flushSig, len(st.Triggers))
		for _, t := range st.Triggers {
			if sig, ok := c.triggers[t.ID]; ok {
				keep[t.ID] = sig
			}
		}
		c.triggers = keep
	}
	if len(c.threads) > len(st.Threads) {
		keep := make(map[string]string, len(st.Threads))
		for id := range st.Threads {
			if raw, ok := c.threads[id]; ok {
				keep[id] = raw
			}
		}
		c.threads = keep
	}
	if len(c.workers) > len(st.Workers) {
		keep := make(map[string]flushSig, len(st.Workers))
		keepQ := make(map[string]workerQuick, len(st.Workers))
		for name := range st.Workers {
			if sig, ok := c.workers[name]; ok {
				keep[name] = sig
			}
			if q, ok := c.workerQuicks[name]; ok {
				keepQ[name] = q
			}
		}
		c.workers = keep
		c.workerQuicks = keepQ
		c.workerTopics = nil
	}
	if len(c.entries) > len(st.Entries) {
		keep := make(map[string]string, len(st.Entries))
		for _, e := range st.Entries {
			if raw, ok := c.entries[e.ID]; ok {
				keep[e.ID] = raw
			}
		}
		c.entries = keep
	}
	if totalTimers := len(st.Timers) + len(st.BuiltinTimers); len(c.timers) > totalTimers {
		keep := make(map[string]flushSig, totalTimers)
		for _, t := range st.Timers {
			if t != nil {
				if sig, ok := c.timers[t.ID]; ok {
					keep[t.ID] = sig
				}
			}
		}
		for _, t := range st.BuiltinTimers {
			if t != nil {
				if sig, ok := c.timers[t.ID]; ok {
					keep[t.ID] = sig
				}
			}
		}
		c.timers = keep
	}
	// search hashes outlive their documents when history is trimmed; rebuild the
	// keep set from the live working set so the cache stays proportional to it.
	// Memory/dream hashes live in search_files watermarks, not this map, and
	// dropped file hashes only cost one redundant idempotent re-index.
	if limit := 3*len(st.Entries) + len(st.Workers) + len(st.Threads) + 512; len(c.search) > limit {
		keep := make(map[string]string, limit)
		keepDoc := func(id string) {
			if raw, ok := c.search[id]; ok {
				keep[id] = raw
			}
		}
		for _, e := range st.Entries {
			if e == nil {
				continue
			}
			keepDoc("entry:" + e.ID)
			for _, fd := range searchDocsForEntryFiles(e) {
				keepDoc(fd.DocID)
			}
			if isTopicAggEntry(e) {
				if key := topicDocID(e.Topic); key != "" {
					keepDoc(key)
				}
			}
		}
		for name, w := range st.Workers {
			keepDoc("worker:" + name)
			if isTopicAggWorker(w) {
				if key := topicDocID(w.Topic); key != "" {
					keepDoc(key)
				}
			}
		}
		for id := range st.Threads {
			keepDoc("topic:thread:" + id)
		}
		c.search = keep
	}
}

// saveState upserts the in-memory working set in one transaction.
func saveState(db *sql.DB, st *State, deletedTimers []string) error {
	return saveStateCached(db, st, deletedTimers, nil)
}

func saveStateCached(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) error {
	_, err := saveStateCachedWithSearchDelta(db, st, deletedTimers, cache)
	return err
}

func saveStateCachedWithSearchDelta(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) {
	return saveStateWithChatDelete(db, st, deletedTimers, cache, nil)
}

func saveStateWithChatDelete(db *sql.DB, st *State, deletedTimers []string, cache *flushCache, deleteIDs []string) (map[string]string, error) {
	if cache != nil {
		cache.ensureMaps()
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	js := func(v any) string { b, _ := json.Marshal(v); return string(b) }

	pinnedSet := make(map[string]bool, len(st.Pinned))
	for _, id := range st.Pinned {
		if id != "" {
			pinnedSet[id] = true
		}
	}

	var nextKV, nextThreads, nextEntries, nextSearch map[string]string
	var nextTriggers, nextWorkers, nextTimers map[string]flushSig
	var nextWorkerQuicks map[string]workerQuick
	var sigHasher flushSigHasher
	if cache != nil {
		nextKV = map[string]string{}
		nextTriggers = map[string]flushSig{}
		nextThreads = map[string]string{}
		nextWorkers = map[string]flushSig{}
		nextWorkerQuicks = map[string]workerQuick{}
		nextEntries = map[string]string{}
		nextTimers = map[string]flushSig{}
		nextSearch = map[string]string{}
	}

	var kvStmt, trigStmt, threadStmt, workerStmt, entryStmt, timerStmt, delTimerStmt *sql.Stmt
	closeStmts := func() {
		for _, s := range []*sql.Stmt{kvStmt, trigStmt, threadStmt, workerStmt, entryStmt, timerStmt, delTimerStmt} {
			if s != nil {
				_ = s.Close()
			}
		}
	}
	defer closeStmts()

	putKV := func(k, v string) {
		if err != nil {
			return
		}
		if cache != nil && cache.kv[k] == v {
			return
		}
		if kvStmt == nil {
			kvStmt, err = tx.Prepare(upsertKVSQL)
			if err != nil {
				return
			}
		}
		if _, err = kvStmt.Exec(k, v); err == nil && nextKV != nil {
			nextKV[k] = v
		}
	}

	if len(deleteIDs) > 0 {
		putKV("chat_revision", strconv.Itoa(st.ChatRevision))
	}
	putKV("seq", strconv.Itoa(st.Seq))
	if st.hubRestart != nil {
		putKV(kvHubRestartCheckpoint, js(st.hubRestart))
	}
	putKV("settings", js(st.Settings))
	dismissed := make([]string, 0, len(st.Dismissed))
	for id, on := range st.Dismissed {
		if on && id != "" {
			dismissed = append(dismissed, id)
		}
	}
	sort.Slice(dismissed, func(i, j int) bool {
		ni, nj := idNum(dismissed[i]), idNum(dismissed[j])
		if ni != nj {
			return ni < nj
		}
		return dismissed[i] < dismissed[j]
	})
	putKV("dismissed", js(dismissed))
	pinned := st.Pinned
	if pinned == nil {
		pinned = []string{}
	}
	if len(pinned) > maxPinned {
		pinned = pinned[len(pinned)-maxPinned:]
	}
	putKV("pinned", js(pinned))
	pinnedTopics := normalizePinnedTopics(st.PinnedTopics)
	putKV("pinned_topics", js(pinnedTopics))
	closedTopics := normalizeClosedTopics(st.ClosedTopics)
	putKV("closed_topics", js(closedTopics))
	topicMeta := normalizeTopicMeta(st.TopicMeta)
	putKV("topic_meta", js(topicMeta))
	pendingIDs := st.PendingIDs
	if pendingIDs == nil {
		pendingIDs = []string{}
	}
	if len(pendingIDs) > maxTrackedPending {
		pendingIDs = pendingIDs[len(pendingIDs)-maxTrackedPending:]
	}
	putKV("pending_ids", js(pendingIDs))
	putKV("last_read_entry_id", st.LastReadEntryID)
	putKV("topic_read_floor", st.TopicReadFloor)
	topicReadCursors := pruneTopicReadCursorsMap(st.TopicReadCursors, closedTopics, st.TopicReadFloor, 0)
	putKV("topic_read_cursors", js(topicReadCursors))

	// Aggregate entry/worker topic titles into topic docs before the per-row
	// loops so scope=topic spans the full historical topic vocabulary.
	var topicDocs []searchDoc
	var nextTopicAggs map[string]topicAgg
	if st.flushDelta != nil && st.flushDelta.topicAggs != nil {
		if cache != nil && cache.topicAggs != nil {
			changedAggs := make(map[string]*topicAgg)
			for key, a := range st.flushDelta.topicAggs {
				if prev, ok := cache.topicAggs[key]; ok && prev == *a && cache.search["topic:"+key] != "" {
					continue
				}
				changedAggs[key] = a
				if nextTopicAggs == nil {
					nextTopicAggs = make(map[string]topicAgg)
				}
				nextTopicAggs[key] = *a
			}
			if len(changedAggs) > 0 {
				topicDocs = topicDocsFromAggs(changedAggs)
			}
		} else {
			topicDocs = topicDocsFromAggs(st.flushDelta.topicAggs)
		}
	} else {
		topicDocs = searchDocsForTopics(st)
	}
	for _, d := range topicDocs {
		if cache != nil && cache.search[d.DocID] == d.Hash {
			continue
		}
		if err = upsertSearchDoc(tx, d); err != nil {
			break
		}
		if nextSearch != nil {
			nextSearch[d.DocID] = d.Hash
		}
	}

	for _, t := range st.Triggers {
		if err != nil {
			break
		}
		var sig flushSig
		if cache != nil {
			sig = sigHasher.trigger(t)
			if prev, ok := cache.triggers[t.ID]; ok && prev == sig {
				continue
			}
		}
		raw := js(t)
		if trigStmt == nil {
			trigStmt, err = tx.Prepare(upsertTriggerSQL)
			if err != nil {
				break
			}
		}
		if _, err = trigStmt.Exec(t.ID, idNum(t.ID), t.At.Unix(), t.Status, t.Source, t.Thread, raw); err == nil && nextTriggers != nil {
			nextTriggers[t.ID] = sig
		}
	}

	for _, th := range st.Threads {
		if err != nil {
			break
		}
		raw := js(th)
		if cache != nil && cache.threads[th.ID] == raw {
			continue
		}
		if threadStmt == nil {
			threadStmt, err = tx.Prepare(upsertThreadSQL)
			if err != nil {
				break
			}
		}
		if _, err = threadStmt.Exec(th.ID, th.LastAt.Unix(), raw); err == nil {
			if nextThreads != nil {
				nextThreads[th.ID] = raw
			}
			doc := searchDocForThread(th)
			if ierr := upsertSearchDoc(tx, doc); ierr != nil {
				err = ierr
				break
			} else if nextSearch != nil {
				nextSearch[doc.DocID] = doc.Hash
			}
		}
	}

	for _, w := range st.Workers {
		if err != nil {
			break
		}
		var sig flushSig
		if cache != nil {
			sig = sigHasher.worker(w)
			if prev, ok := cache.workers[w.Name]; ok && prev == sig {
				continue
			}
		}
		cp := *w
		cp.Topic = cleanTopic(cp.Topic)
		raw := js(&cp)
		if workerStmt == nil {
			workerStmt, err = tx.Prepare(`INSERT INTO workers(name,created_at,label,origin_entry,data) VALUES(?,?,?,?,?) ON CONFLICT(name) DO UPDATE SET created_at=excluded.created_at, label=excluded.label, origin_entry=excluded.origin_entry, data=excluded.data`)
			if err != nil {
				break
			}
		}
		if _, err = workerStmt.Exec(cp.Name, cp.CreatedAt.Unix(), cp.Label, cp.OriginEntry, raw); err == nil {
			if nextWorkers != nil {
				nextWorkers[w.Name] = sig
				nextWorkerQuicks[w.Name] = makeWorkerQuick(w)
			}
			doc := searchDocForWorker(&cp)
			if ierr := upsertSearchDoc(tx, doc); ierr != nil {
				err = ierr
				break
			} else if nextSearch != nil {
				nextSearch[doc.DocID] = doc.Hash
			}
		}
	}

	for _, e := range st.Entries {
		if err != nil {
			break
		}
		cp := *e
		sm := cleanSourceMeta(SourceMeta{Label: cp.SourceLabel, URL: cp.SourceURL, Handoff: cp.SourceHandoff})
		cp.SourceLabel, cp.SourceURL, cp.SourceHandoff = sm.Label, sm.URL, sm.Handoff
		cp.Topic = cleanTopic(cp.Topic)
		normalizeEntryFeedback(&cp)
		raw := js(&cp)
		if cache != nil && cache.entries[e.ID] == raw {
			continue
		}
		if entryStmt == nil {
			entryStmt, err = tx.Prepare(upsertEntrySQL)
			if err != nil {
				break
			}
		}
		if _, err = entryStmt.Exec(cp.ID, idNum(cp.ID), cp.At.Unix(), cp.Thread, raw, cp.SourceLabel, cp.SourceURL, boolToInt(cp.SourceHandoff), cp.Topic); err == nil {
			if nextEntries != nil {
				nextEntries[e.ID] = raw
			}
			// role=event rows are timeline chrome, never searchable content.
			if searchEntryIndexable(&cp) {
				doc := searchDocForEntry(&cp, pinnedSet)
				if ierr := upsertSearchDoc(tx, doc); ierr != nil {
					err = ierr
					break
				} else if nextSearch != nil {
					nextSearch[doc.DocID] = doc.Hash
				}
				for _, fd := range searchDocsForEntryFiles(&cp) {
					if ierr := upsertSearchDoc(tx, fd); ierr != nil {
						err = ierr
						break
					} else if nextSearch != nil {
						nextSearch[fd.DocID] = fd.Hash
					}
				}
			}
			if err != nil {
				break
			}
		}
	}

	writeTimer := func(t *Timer) {
		if err != nil || t == nil || t.ID == "" {
			return
		}
		var sig flushSig
		if cache != nil {
			sig = sigHasher.timer(t)
			if prev, ok := cache.timers[t.ID]; ok && prev == sig {
				return
			}
		}
		raw := js(t)
		if timerStmt == nil {
			timerStmt, err = tx.Prepare(`INSERT INTO timers(id,data) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`)
			if err != nil {
				return
			}
		}
		if _, err = timerStmt.Exec(t.ID, raw); err == nil && nextTimers != nil {
			nextTimers[t.ID] = sig
		}
	}
	for _, t := range st.Timers {
		writeTimer(t)
	}
	for i := range builtinTimerRegistry {
		if t := st.BuiltinTimers[builtinTimerRegistry[i].Kind]; t != nil {
			writeTimer(t)
		}
	}

	// Pending off-window entry mutations (e.g. cold topic backbind or off-window
	// pick/dismiss) persist atomically in the flush transaction rather than under Super.mu.
	for _, e := range st.offWindowEntries {
		if err != nil {
			break
		}
		if e == nil || e.ID == "" {
			continue
		}
		if err = writeEntryWithSearch(tx, upsertEntrySQL, e, pinnedSet); err != nil {
			break
		}
		if nextSearch != nil && searchEntryIndexable(e) {
			doc := searchDocForEntry(e, pinnedSet)
			nextSearch[doc.DocID] = doc.Hash
		}
	}

	// Off-window entries only need the settlement bit updated. Keep any other
	// fields in the row intact, and do not reinsert a deleted message.
	for id, ack := range st.offWindowAcks {
		if err != nil {
			break
		}
		if ack {
			_, err = tx.Exec(`UPDATE entries SET data=json_set(data,'$.silent_ack',json('true')) WHERE id=?`, id)
		} else {
			_, err = tx.Exec(`UPDATE entries SET data=json_remove(data,'$.silent_ack') WHERE id=?`, id)
		}
	}

	// Pending approval token mutations (e.g. revocation on dismiss/supersede)
	// and deferred retention pruning run inside the flush transaction rather than under Super.mu.
	for _, rec := range st.pendingApprovalWrites {
		if err != nil {
			break
		}
		if rec == nil || rec.Token == "" {
			continue
		}
		err = writeApprovalToken(tx, rec)
	}
	if err == nil && st.approvalPruneBefore > 0 {
		_, err = tx.Exec(`DELETE FROM approval_tokens WHERE status IN ('used','revoked') AND created_at < ?`, st.approvalPruneBefore)
	}

	// Update the checkpoint in the same commit as delivery and settlement
	// rows. The flush writer owns both, including snapshots from chat deletion.
	for k, v := range st.routerKV {
		if err != nil {
			break
		}
		if cache != nil {
			if cached, ok := cache.kv[k]; ok && cached == v {
				continue
			}
		}
		if v == "" {
			if _, err = tx.Exec(`DELETE FROM kv WHERE k=?`, k); err == nil && nextKV != nil {
				nextKV[k] = v
			}
		} else {
			putKV(k, v)
		}
	}

	for _, id := range deletedTimers {
		if err != nil {
			break
		}
		if delTimerStmt == nil {
			delTimerStmt, err = tx.Prepare(`DELETE FROM timers WHERE id=?`)
			if err != nil {
				break
			}
		}
		_, err = delTimerStmt.Exec(id)
	}
	closeStmts()
	kvStmt, trigStmt, threadStmt, workerStmt, entryStmt, timerStmt, delTimerStmt = nil, nil, nil, nil, nil, nil, nil
	if err != nil {
		return nil, err
	}
	if len(deleteIDs) > 0 {
		if err := deleteChatRows(tx, deleteIDs, st, nextSearch); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if cache != nil {
		for k, v := range nextKV {
			cache.kv[k] = v
		}
		for k, v := range nextTriggers {
			cache.triggers[k] = v
		}
		for k, v := range nextThreads {
			cache.threads[k] = v
		}
		for k, v := range nextWorkers {
			cache.workers[k] = v
		}
		if cache.workerQuicks == nil {
			cache.workerQuicks = map[string]workerQuick{}
		}
		for k, v := range nextWorkerQuicks {
			cache.workerQuicks[k] = v
		}
		for k, v := range nextEntries {
			cache.entries[k] = v
		}
		for k, v := range nextTimers {
			cache.timers[k] = v
		}
		if cache.search == nil {
			cache.search = map[string]string{}
		}
		for k, v := range nextSearch {
			if v == "" {
				delete(cache.search, k)
			} else {
				cache.search[k] = v
			}
		}
		for _, id := range deletedTimers {
			delete(cache.timers, id)
		}
		if len(nextTopicAggs) > 0 {
			if cache.topicAggs == nil {
				cache.topicAggs = map[string]topicAgg{}
			}
			for k, v := range nextTopicAggs {
				cache.topicAggs[k] = v
			}
		}
	}
	return nextSearch, nil
}
