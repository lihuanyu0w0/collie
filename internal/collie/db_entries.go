package collie

import (
	"database/sql"
	"encoding/json"
	"log"
	"sort"
	"strings"
)

func clampClaps(n int) int {
	if n < 0 {
		return 0
	}
	if n > maxEntryClaps {
		return maxEntryClaps
	}
	return n
}

func hydrateEntryRow(data string, colSourceLabel, colSourceURL string, colSourceHandoff int) (*Entry, bool) {
	v := new(Entry)
	if json.Unmarshal([]byte(data), v) != nil {
		return nil, false
	}
	if v.SourceLabel == "" && colSourceLabel != "" {
		v.SourceLabel = colSourceLabel
	}
	if v.SourceURL == "" && colSourceURL != "" {
		v.SourceURL = colSourceURL
	}
	if !v.SourceHandoff && colSourceHandoff != 0 {
		v.SourceHandoff = true
	}
	sm := cleanSourceMeta(SourceMeta{Label: v.SourceLabel, URL: v.SourceURL, Handoff: v.SourceHandoff})
	v.SourceLabel, v.SourceURL, v.SourceHandoff = sm.Label, sm.URL, sm.Handoff
	if v.Topic != "" {
		v.Topic = cleanTopic(v.Topic)
	}
	normalizeEntryFeedback(v)
	normalizeEntryReportWorkers(v)
	return v, true
}

func loadEntryByID(db *sql.DB, id string) *Entry {
	if db == nil || id == "" {
		return nil
	}
	var data, colSourceLabel, colSourceURL string
	var colSourceHandoff int
	if err := db.QueryRow(
		`SELECT data, source_label, source_url, source_handoff FROM entries WHERE id = ?`,
		id,
	).Scan(&data, &colSourceLabel, &colSourceURL, &colSourceHandoff); err != nil {
		return nil
	}
	v, ok := hydrateEntryRow(data, colSourceLabel, colSourceURL, colSourceHandoff)
	if !ok {
		return nil
	}
	return v
}

func loadEntryRows(db *sql.DB, q string, into func(*Entry), args ...any) error {
	rows, err := db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data, colSourceLabel, colSourceURL string
		var colSourceHandoff int
		if err := rows.Scan(&data, &colSourceLabel, &colSourceURL, &colSourceHandoff); err != nil {
			return err
		}
		if v, ok := hydrateEntryRow(data, colSourceLabel, colSourceURL, colSourceHandoff); ok {
			into(v)
		}
	}
	return rows.Err()
}

func loadEntryRowsWithN(db *sql.DB, q string, into func(*Entry), args ...any) error {
	rows, err := db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data, colSourceLabel, colSourceURL string
		var colSourceHandoff int
		var n int64
		if err := rows.Scan(&data, &colSourceLabel, &colSourceURL, &colSourceHandoff, &n); err != nil {
			return err
		}
		if v, ok := hydrateEntryRow(data, colSourceLabel, colSourceURL, colSourceHandoff); ok {
			into(v)
		}
	}
	return rows.Err()
}

func upsertEntry(db *sql.DB, e *Entry) error {
	return upsertEntryPinned(db, e, nil)
}

// upsertEntryPinned persists a single entry mutation and refreshes its
// search document. pinned carries the caller's current pin set so the indexed
// boost keeps its +0.35 instead of being reset by every reaction/pick update.
func upsertEntryPinned(db *sql.DB, e *Entry, pinned map[string]bool) error {
	if db == nil || e == nil || e.ID == "" {
		return nil
	}
	// Keep the entry row and its search document in one transaction.
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeEntryWithSearch(tx, upsertEntrySQL, e, pinned); err != nil {
		return err
	}
	return tx.Commit()
}

func writeEntryWithSearch(tx sqlExecer, query string, e *Entry, pinned map[string]bool) error {
	cp := *e
	sm := cleanSourceMeta(SourceMeta{Label: cp.SourceLabel, URL: cp.SourceURL, Handoff: cp.SourceHandoff})
	cp.SourceLabel, cp.SourceURL, cp.SourceHandoff = sm.Label, sm.URL, sm.Handoff
	cp.Topic = cleanTopic(cp.Topic)
	normalizeEntryFeedback(&cp)
	b, err := json.Marshal(&cp)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(query,
		cp.ID, idNum(cp.ID), cp.At.Unix(), cp.Thread, string(b), cp.SourceLabel, cp.SourceURL, boolToInt(cp.SourceHandoff), cp.Topic,
	); err != nil {
		return err
	}
	if searchEntryIndexable(&cp) {
		return upsertSearchDoc(tx, searchDocForEntry(&cp, pinned))
	}
	return nil
}

// upsertEntryData persists a single Entry update (such as Pick on an off-window
// pending card) directly to SQLite without rewriting the whole working set.
func upsertEntryData(db *sql.DB, e *Entry) error {
	return upsertEntry(db, e)
}

// threadHistory reads older triggers of a thread straight from the DB, for
// recall beyond the in-memory working set.
func threadHistory(db *sql.DB, thread string, before int64, limit int) []*Trigger {
	var out []*Trigger
	loadRows(db, `SELECT data FROM triggers WHERE thread = ? AND n < ? ORDER BY n DESC LIMIT ?`,
		func(t *Trigger) { out = append(out, t) }, thread, before, limit)
	return out
}

const entryHistoryCols = `data, source_label, source_url, source_handoff, n`

func entryHistoryQuery(thread string, before int64, limit int) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n < ? ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND n < ? ` +
			`ORDER BY n DESC LIMIT ?`, []any{mainThread, before, before, limit}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n < ? ORDER BY n DESC LIMIT ?`,
		[]any{thread, before, limit}
}

func entryHistoryUntilQuery(thread string, before, until int64, limit int) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n < ? AND n >= ? ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND n < ? AND n >= ? ` +
			`ORDER BY n DESC LIMIT ?`, []any{mainThread, before, until, before, until, limit}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n < ? AND n >= ? ORDER BY n DESC LIMIT ?`,
		[]any{thread, before, until, limit}
}

func entryHistoryAfterQuery(thread string, after int64, limit int) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n > ? ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND n > ? ` +
			`ORDER BY n ASC LIMIT ?`, []any{mainThread, after, after, limit}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n > ? ORDER BY n ASC LIMIT ?`,
		[]any{thread, after, limit}
}

func entryHistoryFromQuery(thread string, from int64, limit int) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n >= ? ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND n >= ? ` +
			`ORDER BY n ASC LIMIT ?`, []any{mainThread, from, from, limit}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n >= ? ORDER BY n ASC LIMIT ?`,
		[]any{thread, from, limit}
}

func threadEntriesQuery(thread string) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' ` +
			`ORDER BY n DESC`, []any{mainThread}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? ORDER BY n DESC`, []any{thread}
}

func entryUserTimelineQuery(thread string, limit, offset int) (string, []any) {
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND json_valid(data) AND json_extract(data, '$.role') = 'user' ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND json_valid(data) AND json_extract(data, '$.role') = 'user' ` +
			`ORDER BY n DESC LIMIT ? OFFSET ?`, []any{mainThread, limit, offset}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND json_valid(data) AND json_extract(data, '$.role') = 'user' ORDER BY n DESC LIMIT ? OFFSET ?`,
		[]any{thread, limit, offset}
}

func entryUserTimelinePage(db *sql.DB, thread string, limit, offset int) []*Entry {
	if db == nil || limit <= 0 {
		return nil
	}
	var out []*Entry
	q, args := entryUserTimelineQuery(thread, limit, offset)
	if err := loadEntryRowsWithN(db, q, func(e *Entry) { out = append(out, e) }, args...); err != nil {
		log.Printf("search: user timeline page: %v", err)
		return nil
	}
	return out
}

func entryCollieRangeQuery(thread string, afterN, beforeN int64, limit int) (string, []any) {
	if beforeN > 0 {
		if thread == mainThread {
			return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n > ? AND n < ? AND json_valid(data) AND json_extract(data, '$.role') = 'collie' ` +
				`UNION ALL ` +
				`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND n > ? AND n < ? AND json_valid(data) AND json_extract(data, '$.role') = 'collie' ` +
				`ORDER BY n DESC LIMIT ?`, []any{mainThread, afterN, beforeN, afterN, beforeN, limit}
		}
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n > ? AND n < ? AND json_valid(data) AND json_extract(data, '$.role') = 'collie' ORDER BY n DESC LIMIT ?`,
			[]any{thread, afterN, beforeN, limit}
	}
	if thread == mainThread {
		return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n > ? AND json_valid(data) AND json_extract(data, '$.role') = 'collie' ` +
			`UNION ALL ` +
			`SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = '' AND n > ? AND json_valid(data) AND json_extract(data, '$.role') = 'collie' ` +
			`ORDER BY n DESC LIMIT ?`, []any{mainThread, afterN, afterN, limit}
	}
	return `SELECT ` + entryHistoryCols + ` FROM entries WHERE thread = ? AND n > ? AND json_valid(data) AND json_extract(data, '$.role') = 'collie' ORDER BY n DESC LIMIT ?`,
		[]any{thread, afterN, limit}
}

func entryCollieRange(db *sql.DB, thread string, afterN, beforeN int64, limit int) []*Entry {
	if db == nil || limit <= 0 {
		return nil
	}
	var out []*Entry
	q, args := entryCollieRangeQuery(thread, afterN, beforeN, limit)
	if err := loadEntryRowsWithN(db, q, func(e *Entry) { out = append(out, e) }, args...); err != nil {
		log.Printf("search: collie range: %v", err)
		return nil
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// entryHistory reads a thread's chat from before entry number `before`,
// newest first, straight from the DB (memory keeps only the recent ones).
func entryHistory(db *sql.DB, thread string, before int64, limit int) []*Entry {
	if db == nil {
		return nil
	}
	var out []*Entry
	q, args := entryHistoryQuery(thread, before, limit)
	loadEntryRowsWithN(db, q, func(e *Entry) { out = append(out, e) }, args...)
	return out
}

// entryHistoryUntil reads a thread's chat from before `before` down to `until`
// (inclusive) plus up to `pad` older context entries, newest first, capped at maxRows.
func entryHistoryUntil(db *sql.DB, thread string, before, until int64, pad, maxRows int) ([]*Entry, bool) {
	if db == nil {
		return nil, false
	}
	var out []*Entry
	q, args := entryHistoryUntilQuery(thread, before, until, maxRows+1)
	loadEntryRowsWithN(db, q, func(e *Entry) { out = append(out, e) }, args...)
	if len(out) > maxRows {
		return out[:maxRows], true
	}
	if pad < 0 {
		pad = 0
	}
	tail := entryHistory(db, thread, until, pad+1)
	more := len(tail) > pad
	if more {
		tail = tail[:pad]
	}
	out = append(out, tail...)
	return out, more
}

// entryHistoryAfter reads a thread's chat strictly after entry number `after`,
// oldest first, up to `limit` rows, plus whether additional newer rows exist.
func entryHistoryAfter(db *sql.DB, thread string, after int64, limit int) ([]*Entry, bool) {
	if db == nil || limit <= 0 {
		return nil, false
	}
	var out []*Entry
	q, args := entryHistoryAfterQuery(thread, after, limit+1)
	loadEntryRowsWithN(db, q, func(e *Entry) { out = append(out, e) }, args...)
	hasNewer := len(out) > limit
	if hasNewer {
		out = out[:limit]
	}
	return out, hasNewer
}

// entryHistoryWindow reads a bidirectional window around `anchor`: up to `win`
// entries strictly older than `anchor`, `anchor` itself (when present), and up
// to `win` entries strictly newer than `anchor`, returned oldest first with
// hasOlder / hasNewer flags for both edges.
func entryHistoryWindow(db *sql.DB, thread string, anchor int64, win int) (entries []*Entry, hasOlder, hasNewer bool) {
	if db == nil || anchor <= 0 || win <= 0 {
		return nil, false, false
	}
	older := entryHistory(db, thread, anchor, win+1)
	hasOlder = len(older) > win
	if hasOlder {
		older = older[:win]
	}
	for i, j := 0, len(older)-1; i < j; i, j = i+1, j-1 {
		older[i], older[j] = older[j], older[i]
	}
	var newer []*Entry
	q, args := entryHistoryFromQuery(thread, anchor, win+2)
	loadEntryRowsWithN(db, q, func(e *Entry) { newer = append(newer, e) }, args...)
	wantNewer := win
	if len(newer) > 0 && idNum(newer[0].ID) == anchor {
		wantNewer = win + 1
	}
	hasNewer = len(newer) > wantNewer
	if hasNewer {
		newer = newer[:wantNewer]
	}
	entries = make([]*Entry, 0, len(older)+len(newer))
	entries = append(entries, older...)
	entries = append(entries, newer...)
	return entries, hasOlder, hasNewer
}

// entryInPlaceRepliesForTargets returns all in_place user replies in `thread`
// whose re.entry targets any entry ID in `targets`, ordered oldest first.
// Runs in a single batched IN (...) query backed by entries_inplace_target.
func entryInPlaceRepliesForTargets(db *sql.DB, thread string, targets []*Entry) []*Entry {
	if db == nil || len(targets) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(targets))
	ids := make([]string, 0, len(targets))
	for _, e := range targets {
		if e == nil || e.ID == "" {
			continue
		}
		if _, ok := seen[e.ID]; ok {
			continue
		}
		seen[e.ID] = struct{}{}
		ids = append(ids, e.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	var out []*Entry
	outSeen := make(map[string]struct{})
	const chunkSize = 500
	for off := 0; off < len(ids); off += chunkSize {
		end := off + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[off:end]
		placeholders := strings.Repeat("?,", len(part))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, 0, len(part)+1)
		for _, id := range part {
			args = append(args, id)
		}
		var q string
		if thread == mainThread {
			q = `SELECT ` + entryHistoryCols + ` FROM entries ` +
				`WHERE json_extract(data, '$.in_place') = 1 ` +
				`AND json_extract(data, '$.re.entry') IN (` + placeholders + `) ` +
				`AND (+thread = ? OR +thread = '') ` +
				`ORDER BY n ASC`
			args = append(args, mainThread)
		} else {
			q = `SELECT ` + entryHistoryCols + ` FROM entries ` +
				`WHERE json_extract(data, '$.in_place') = 1 ` +
				`AND json_extract(data, '$.re.entry') IN (` + placeholders + `) ` +
				`AND +thread = ? ` +
				`ORDER BY n ASC`
			args = append(args, thread)
		}
		_ = loadEntryRowsWithN(db, q, func(e *Entry) {
			if e == nil || e.ID == "" || e.Role != "user" || !e.InPlace || e.Re == nil || e.Re.Entry == "" {
				return
			}
			if thread == mainThread {
				if e.Thread != "" && e.Thread != mainThread {
					return
				}
			} else if e.Thread != thread {
				return
			}
			if _, ok := seen[e.Re.Entry]; !ok {
				return
			}
			if _, dup := outSeen[e.ID]; dup {
				return
			}
			outSeen[e.ID] = struct{}{}
			out = append(out, e)
		}, args...)
	}
	if len(out) > 1 {
		sort.Slice(out, func(i, j int) bool {
			return idNum(out[i].ID) < idNum(out[j].ID)
		})
	}
	return out
}

// threadEntries reads all stored entries of a thread from SQLite, newest first.
func threadEntries(db *sql.DB, thread string) []*Entry {
	if db == nil {
		return nil
	}
	var out []*Entry
	q, args := threadEntriesQuery(thread)
	loadEntryRowsWithN(db, q, func(e *Entry) { out = append(out, e) }, args...)
	return out
}
