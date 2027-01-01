package collie

import (
	"database/sql"
	"encoding/json"
	"strings"
)

const schema = `
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
PRAGMA journal_size_limit=16777216;
CREATE TABLE IF NOT EXISTS kv       (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS triggers (id TEXT PRIMARY KEY, n INTEGER NOT NULL, at INTEGER NOT NULL,
                                     status TEXT NOT NULL, source TEXT NOT NULL, thread TEXT NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS triggers_status ON triggers(status);
CREATE INDEX IF NOT EXISTS triggers_thread ON triggers(thread, n);
CREATE INDEX IF NOT EXISTS triggers_n ON triggers(n);
CREATE INDEX IF NOT EXISTS triggers_entry ON triggers(json_extract(data, '$.entry')) WHERE json_valid(data) AND json_extract(data, '$.entry') IS NOT NULL AND json_extract(data, '$.entry') != '';
CREATE TABLE IF NOT EXISTS threads  (id TEXT PRIMARY KEY, last_at INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS workers  (name TEXT PRIMARY KEY, created_at INTEGER NOT NULL, label TEXT NOT NULL DEFAULT '', origin_entry TEXT NOT NULL DEFAULT '', data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS entries  (id TEXT PRIMARY KEY, n INTEGER NOT NULL, at INTEGER NOT NULL, thread TEXT NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS entries_thread ON entries(thread, n);
CREATE INDEX IF NOT EXISTS entries_at ON entries(at);
CREATE INDEX IF NOT EXISTS entries_n ON entries(n);
CREATE INDEX IF NOT EXISTS entries_user_thread_n ON entries(thread, n DESC) WHERE json_valid(data) AND json_extract(data, '$.role') = 'user';
CREATE INDEX IF NOT EXISTS entries_collie_thread_n ON entries(thread, n) WHERE json_valid(data) AND json_extract(data, '$.role') = 'collie';
CREATE TABLE IF NOT EXISTS timers   (id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS integrations (
    kind       TEXT PRIMARY KEY,
    enabled    INTEGER NOT NULL DEFAULT 0,
    config     TEXT NOT NULL DEFAULT '{}',
    cursor     TEXT NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS integration_dedup (
    source     TEXT NOT NULL,
    dedup_key  TEXT NOT NULL,
    seen_at    INTEGER NOT NULL,
    PRIMARY KEY (source, dedup_key)
);
CREATE INDEX IF NOT EXISTS integration_dedup_seen ON integration_dedup(seen_at);
CREATE TABLE IF NOT EXISTS integration_messages (
    entry_id    TEXT NOT NULL,
    kind        TEXT NOT NULL,
    chat_id     TEXT NOT NULL,
    external_id TEXT NOT NULL,
    image_keys  TEXT NOT NULL DEFAULT '',
    resolved    INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (entry_id, kind)
);
CREATE INDEX IF NOT EXISTS integration_messages_ext ON integration_messages(kind, external_id);
CREATE TABLE IF NOT EXISTS feishu_origins (
    entry_id   TEXT PRIMARY KEY,
    app_id     TEXT NOT NULL DEFAULT '',
    chat_id    TEXT NOT NULL,
    chat_type  TEXT NOT NULL DEFAULT '',
    message_id TEXT NOT NULL DEFAULT '',
    root_id    TEXT NOT NULL DEFAULT '',
    thread_id  TEXT NOT NULL DEFAULT '',
    open_id    TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS feishu_origins_created ON feishu_origins(created_at DESC);
CREATE INDEX IF NOT EXISTS feishu_origins_group_chat ON feishu_origins(chat_id) WHERE chat_type='group';
CREATE TABLE IF NOT EXISTS feishu_group_threads (
    app_id     TEXT NOT NULL DEFAULT '',
    chat_id    TEXT NOT NULL,
    kind       TEXT NOT NULL,
    ref_id     TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (app_id, chat_id, kind, ref_id)
);
CREATE INDEX IF NOT EXISTS feishu_group_threads_updated ON feishu_group_threads(updated_at DESC);
CREATE TABLE IF NOT EXISTS peers (
    id              TEXT PRIMARY KEY,
    hub_id          TEXT NOT NULL UNIQUE,
    name            TEXT NOT NULL,
    note            TEXT NOT NULL DEFAULT '',
    avatar          TEXT NOT NULL DEFAULT '',
    addrs           TEXT NOT NULL DEFAULT '[]',
    mode            TEXT NOT NULL DEFAULT 'advise',
    status          TEXT NOT NULL DEFAULT 'active',
    link_mode       TEXT NOT NULL DEFAULT 'direct',
    auto_approve_send INTEGER NOT NULL DEFAULT 0,
    inbound_hash    TEXT NOT NULL DEFAULT '',
    protocol_ver    INTEGER NOT NULL DEFAULT 1,
    last_ok_at      INTEGER NOT NULL DEFAULT 0,
    last_active_at  INTEGER NOT NULL DEFAULT 0,
    last_error      TEXT NOT NULL DEFAULT '',
    last_error_at   INTEGER NOT NULL DEFAULT 0,
    revoked_reason  TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS peers_inbound_hash ON peers(inbound_hash) WHERE inbound_hash != '';
CREATE TABLE IF NOT EXISTS peer_pending_repairs (
    peer_id          TEXT PRIMARY KEY,
    hub_id           TEXT NOT NULL UNIQUE,
    remote_name      TEXT NOT NULL DEFAULT '',
    remote_bio       TEXT NOT NULL DEFAULT '',
    remote_avatar    TEXT NOT NULL DEFAULT '',
    addrs            TEXT NOT NULL DEFAULT '[]',
    link_mode        TEXT NOT NULL DEFAULT 'direct',
    inbound_hash     TEXT NOT NULL DEFAULT '',
    protocol_ver     INTEGER NOT NULL DEFAULT 1,
    request_approval INTEGER NOT NULL DEFAULT 1,
    created_at       INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS peer_pending_repairs_inbound_hash ON peer_pending_repairs(inbound_hash) WHERE inbound_hash != '';
CREATE TABLE IF NOT EXISTS peer_outbox (
    seq         INTEGER PRIMARY KEY AUTOINCREMENT,
    id          TEXT NOT NULL UNIQUE,
    peer_id     TEXT NOT NULL,
    event_type  TEXT NOT NULL,
    msg_id      TEXT NOT NULL DEFAULT '',
    payload     TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS peer_outbox_peer_seq ON peer_outbox(peer_id, seq);
CREATE INDEX IF NOT EXISTS peer_outbox_expires  ON peer_outbox(expires_at);
CREATE TABLE IF NOT EXISTS peer_messages (
    msg_id          TEXT PRIMARY KEY,
    peer_id         TEXT NOT NULL,
    topic_id        TEXT NOT NULL,
    thread          TEXT NOT NULL,
    direction       TEXT NOT NULL,
    kind            TEXT NOT NULL,
    subject         TEXT NOT NULL DEFAULT '',
    body            TEXT NOT NULL DEFAULT '',
    in_reply_to     TEXT NOT NULL DEFAULT '',
    trigger_id      TEXT NOT NULL DEFAULT '',
    entry_id        TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL,
    hop             INTEGER NOT NULL DEFAULT 0,
    broadcast_id    TEXT NOT NULL DEFAULT '',
    meta_json       TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS peer_messages_thread    ON peer_messages(thread, created_at);
CREATE INDEX IF NOT EXISTS peer_messages_peer      ON peer_messages(peer_id, created_at DESC);
CREATE INDEX IF NOT EXISTS peer_messages_entry     ON peer_messages(peer_id, entry_id) WHERE entry_id != '';
CREATE TABLE IF NOT EXISTS peer_blocklist (
    hub_id          TEXT PRIMARY KEY,
    name            TEXT NOT NULL DEFAULT '',
    blocked_at      INTEGER NOT NULL,
    token_hash      TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS approval_tokens (
    token           TEXT PRIMARY KEY,
    entry_id        TEXT NOT NULL,
    thread          TEXT NOT NULL DEFAULT '',
    action          TEXT NOT NULL DEFAULT '',
    target          TEXT NOT NULL DEFAULT '',
    payload_sha256   TEXT NOT NULL DEFAULT '',
    session_id       TEXT NOT NULL DEFAULT '',
    pane_id          TEXT NOT NULL DEFAULT '',
    explicit_session INTEGER NOT NULL DEFAULT 0,
    options_json     TEXT NOT NULL DEFAULT '[]',
    approve_opts    TEXT NOT NULL DEFAULT '[]',
    status          TEXT NOT NULL,
    picked_option   TEXT NOT NULL DEFAULT '',
    trigger_id      TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    activated_at    INTEGER NOT NULL DEFAULT 0,
    expires_at      INTEGER NOT NULL,
    used_at          INTEGER NOT NULL DEFAULT 0,
    used_action      TEXT NOT NULL DEFAULT '',
    used_target      TEXT NOT NULL DEFAULT '',
    used_targets     TEXT NOT NULL DEFAULT '[]',
    in_flight_targets TEXT NOT NULL DEFAULT '[]'
);
CREATE INDEX IF NOT EXISTS approval_tokens_entry ON approval_tokens(entry_id);
CREATE INDEX IF NOT EXISTS approval_tokens_status_exp ON approval_tokens(status, expires_at);
CREATE TABLE IF NOT EXISTS search_docs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    doc_id      TEXT NOT NULL UNIQUE,
    kind        TEXT NOT NULL,
    title       TEXT NOT NULL DEFAULT '',
    body        TEXT NOT NULL DEFAULT '',
    meta        TEXT NOT NULL DEFAULT '',
    route_json  TEXT NOT NULL DEFAULT '{}',
    ts          INTEGER NOT NULL DEFAULT 0,
    boost       REAL NOT NULL DEFAULT 0,
    hash        TEXT NOT NULL DEFAULT '',
    chat_thread TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS search_docs_kind ON search_docs(kind);
CREATE INDEX IF NOT EXISTS search_docs_ts ON search_docs(ts);
CREATE VIRTUAL TABLE IF NOT EXISTS search_fts USING fts5(
    doc_id UNINDEXED,
    kind UNINDEXED,
    title,
    meta,
    body,
    content='',
    contentless_delete=1,
    tokenize='unicode61 remove_diacritics 2'
);
CREATE TABLE IF NOT EXISTS search_files (
    rel      TEXT PRIMARY KEY,
    size     INTEGER NOT NULL DEFAULT 0,
    mtime_ns INTEGER NOT NULL DEFAULT 0,
    hash     TEXT NOT NULL DEFAULT '',
    doc_id   TEXT NOT NULL DEFAULT ''
);
`

// migrateDB applies lossless, idempotent schema upgrades for existing databases.
func migrateDB(db *sql.DB) error {
	hasImageKeys, err := tableHasColumn(db, "integration_messages", "image_keys")
	if err != nil {
		return err
	}
	if !hasImageKeys {
		if _, err := db.Exec(`ALTER TABLE integration_messages ADD COLUMN image_keys TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasLabel, err := tableHasColumn(db, "workers", "label")
	if err != nil {
		return err
	}
	if !hasLabel {
		if _, err := db.Exec(`ALTER TABLE workers ADD COLUMN label TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasOriginEntry, err := tableHasColumn(db, "workers", "origin_entry")
	if err != nil {
		return err
	}
	if !hasOriginEntry {
		if _, err := db.Exec(`ALTER TABLE workers ADD COLUMN origin_entry TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if err := migrateLegacyEntryFeedbackColumns(db); err != nil {
		return err
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS entries_inplace_target ON entries(json_extract(data, '$.re.entry'), n) WHERE json_extract(data, '$.in_place') = 1`); err != nil {
		return err
	}
	hasSourceLabel, err := tableHasColumn(db, "entries", "source_label")
	if err != nil {
		return err
	}
	if !hasSourceLabel {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN source_label TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasSourceURL, err := tableHasColumn(db, "entries", "source_url")
	if err != nil {
		return err
	}
	if !hasSourceURL {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN source_url TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasSourceHandoff, err := tableHasColumn(db, "entries", "source_handoff")
	if err != nil {
		return err
	}
	if !hasSourceHandoff {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN source_handoff INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	hasPeerNote, err := tableHasColumn(db, "peers", "note")
	if err != nil {
		return err
	}
	if !hasPeerNote {
		if _, err := db.Exec(`ALTER TABLE peers ADD COLUMN note TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	// #t17085: peer-synced custom assistant avatar (canonical bitmap data URL,
	// whitelist-validated on every inbound path). Empty string means the built-in
	// default border-collie mark; older rows/peers stay fully compatible.
	hasPeerAvatar, err := tableHasColumn(db, "peers", "avatar")
	if err != nil {
		return err
	}
	if !hasPeerAvatar {
		if _, err := db.Exec(`ALTER TABLE peers ADD COLUMN avatar TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasPeerLinkMode, err := tableHasColumn(db, "peers", "link_mode")
	if err != nil {
		return err
	}
	if !hasPeerLinkMode {
		if _, err := db.Exec(`ALTER TABLE peers ADD COLUMN link_mode TEXT NOT NULL DEFAULT 'direct'`); err != nil {
			return err
		}
	}
	hasPeerAutoApproveSend, err := tableHasColumn(db, "peers", "auto_approve_send")
	if err != nil {
		return err
	}
	if !hasPeerAutoApproveSend {
		if _, err := db.Exec(`ALTER TABLE peers ADD COLUMN auto_approve_send INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	hasPeerLastError, err := tableHasColumn(db, "peers", "last_error")
	if err != nil {
		return err
	}
	if !hasPeerLastError {
		if _, err := db.Exec(`ALTER TABLE peers ADD COLUMN last_error TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasPeerLastErrorAt, err := tableHasColumn(db, "peers", "last_error_at")
	if err != nil {
		return err
	}
	if !hasPeerLastErrorAt {
		if _, err := db.Exec(`ALTER TABLE peers ADD COLUMN last_error_at INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	hasPeerRevokedReason, err := tableHasColumn(db, "peers", "revoked_reason")
	if err != nil {
		return err
	}
	if !hasPeerRevokedReason {
		if _, err := db.Exec(`ALTER TABLE peers ADD COLUMN revoked_reason TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasPeerMsgBody, err := tableHasColumn(db, "peer_messages", "body")
	if err != nil {
		return err
	}
	if !hasPeerMsgBody {
		if _, err := db.Exec(`ALTER TABLE peer_messages ADD COLUMN body TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasPeerMsgBroadcastID, err := tableHasColumn(db, "peer_messages", "broadcast_id")
	if err != nil {
		return err
	}
	if !hasPeerMsgBroadcastID {
		if _, err := db.Exec(`ALTER TABLE peer_messages ADD COLUMN broadcast_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasPeerMsgMetaJSON, err := tableHasColumn(db, "peer_messages", "meta_json")
	if err != nil {
		return err
	}
	if !hasPeerMsgMetaJSON {
		if _, err := db.Exec(`ALTER TABLE peer_messages ADD COLUMN meta_json TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS peer_messages_entry ON peer_messages(peer_id, entry_id) WHERE entry_id != ''`); err != nil {
		return err
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS peer_messages_broadcast ON peer_messages(broadcast_id) WHERE broadcast_id != ''`); err != nil {
		return err
	}
	hasApprovalPayloadSHA, err := tableHasColumn(db, "approval_tokens", "payload_sha256")
	if err != nil {
		return err
	}
	if !hasApprovalPayloadSHA {
		if _, err := db.Exec(`ALTER TABLE approval_tokens ADD COLUMN payload_sha256 TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasApprovalSessionID, err := tableHasColumn(db, "approval_tokens", "session_id")
	if err != nil {
		return err
	}
	if !hasApprovalSessionID {
		if _, err := db.Exec(`ALTER TABLE approval_tokens ADD COLUMN session_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasApprovalPaneID, err := tableHasColumn(db, "approval_tokens", "pane_id")
	if err != nil {
		return err
	}
	if !hasApprovalPaneID {
		if _, err := db.Exec(`ALTER TABLE approval_tokens ADD COLUMN pane_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	hasApprovalExplicitSession, err := tableHasColumn(db, "approval_tokens", "explicit_session")
	if err != nil {
		return err
	}
	if !hasApprovalExplicitSession {
		if _, err := db.Exec(`ALTER TABLE approval_tokens ADD COLUMN explicit_session INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	hasApprovalUsedTargets, err := tableHasColumn(db, "approval_tokens", "used_targets")
	if err != nil {
		return err
	}
	if !hasApprovalUsedTargets {
		if _, err := db.Exec(`ALTER TABLE approval_tokens ADD COLUMN used_targets TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return err
		}
	}
	hasApprovalInFlightTargets, err := tableHasColumn(db, "approval_tokens", "in_flight_targets")
	if err != nil {
		return err
	}
	if !hasApprovalInFlightTargets {
		if _, err := db.Exec(`ALTER TABLE approval_tokens ADD COLUMN in_flight_targets TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return err
		}
	}
	if err := migrateSearchDocsRowID(db); err != nil {
		return err
	}
	if err := migrateSearchDocsChatThread(db); err != nil {
		return err
	}
	if err := migrateSearchFTSContentless(db); err != nil {
		return err
	}
	if err := migrateEntriesTopic(db); err != nil {
		return err
	}
	if err := migrateEntriesReplyTarget(db); err != nil {
		return err
	}
	for _, idxSQL := range []string{
		`CREATE INDEX IF NOT EXISTS triggers_n ON triggers(n)`,
		`CREATE INDEX IF NOT EXISTS triggers_entry ON triggers(json_extract(data, '$.entry')) WHERE json_valid(data) AND json_extract(data, '$.entry') IS NOT NULL AND json_extract(data, '$.entry') != ''`,
		`CREATE INDEX IF NOT EXISTS entries_n ON entries(n)`,
		`CREATE INDEX IF NOT EXISTS entries_user_thread_n ON entries(thread, n DESC) WHERE json_valid(data) AND json_extract(data, '$.role') = 'user'`,
		`CREATE INDEX IF NOT EXISTS entries_collie_thread_n ON entries(thread, n) WHERE json_valid(data) AND json_extract(data, '$.role') = 'collie'`,
	} {
		if _, err := db.Exec(idxSQL); err != nil {
			return err
		}
	}
	return nil
}

// Narrow the legacy index once; reopening an upgraded database leaves it intact.
func migrateEntriesReplyTarget(db *sql.DB) error {
	tx, err := beginWriteTx(db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var definition string
	err = tx.QueryRow(`SELECT sql FROM sqlite_master WHERE type='index' AND name='entries_reply_target'`).Scan(&definition)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil && !strings.Contains(strings.Join(strings.Fields(definition), ""), "json_extract(data,'$.re.entry')!=''") {
		if _, err := tx.Exec(`DROP INDEX entries_reply_target`); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS entries_reply_target ON entries(json_extract(data,'$.re.entry'))
		WHERE json_valid(data) AND json_extract(data,'$.re.entry') IS NOT NULL AND json_extract(data,'$.re.entry') != ''`); err != nil {
		return err
	}
	return tx.Commit()
}

// migrateEntriesTopic materializes entries.topic (NULL for malformed/unmigrated
// rows, ” for untagged valid entries) and creates a covering index on
// (topic, at) so /api/super/topics aggregates 30k+ rows without table fetches
// or per-row JSON parsing.
func migrateEntriesTopic(db *sql.DB) error {
	hasCol, err := tableHasColumn(db, "entries", "topic")
	if err != nil {
		return err
	}
	if !hasCol {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN topic TEXT`); err != nil {
			return err
		}
		if _, err := db.Exec(`UPDATE entries SET topic = COALESCE(json_extract(data,'$.topic'),'') WHERE json_valid(data)`); err != nil {
			return err
		}
	}
	// Replace any legacy expression index on entries_topic_at with the covering
	// column index.
	var idxSQL string
	if err := db.QueryRow(`SELECT COALESCE(sql,'') FROM sqlite_master WHERE type='index' AND name='entries_topic_at'`).Scan(&idxSQL); err == nil && strings.Contains(idxSQL, "json_extract") {
		if _, err := db.Exec(`DROP INDEX IF EXISTS entries_topic_at`); err != nil {
			return err
		}
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS entries_topic_at ON entries(topic, at) WHERE topic IS NOT NULL`); err != nil {
		return err
	}
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS entries_topic_null ON entries(id) WHERE topic IS NULL`); err != nil {
		return err
	}
	return nil
}

// migrateSearchDocsChatThread materializes the normalized chat thread on
// indexable entry rows in search_docs so chat/all FTS5 queries filter directly
// on an indexed-width text column instead of invoking json_extract(route_json)
// multiple times per matched row.
func migrateSearchDocsChatThread(db *sql.DB) error {
	hasCol, err := tableHasColumn(db, "search_docs", "chat_thread")
	if err != nil {
		return err
	}
	if hasCol {
		return nil
	}
	if _, err := db.Exec(`ALTER TABLE search_docs ADD COLUMN chat_thread TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE search_docs
		SET chat_thread = CASE
			WHEN COALESCE(json_extract(route_json,'$.thread'),'') = '' THEN ?
			ELSE json_extract(route_json,'$.thread')
		END
		WHERE kind = 'entry' AND json_valid(route_json)
		  AND (json_extract(route_json,'$.role') IN ('user','collie')
		       OR (json_extract(route_json,'$.role') = 'event' AND json_extract(route_json,'$.peer_event') = 1))`, mainThread)
	return err
}

// migrateSearchDocsRowID upgrades the original search_docs table (doc_id TEXT
// PRIMARY KEY, implicit rowid) to an explicit INTEGER PRIMARY KEY so its rowid
// is stable across VACUUM. Existing ids are preserved verbatim because
// search_fts rows were written against those same rowids.
func migrateSearchDocsRowID(db *sql.DB) error {
	hasID, err := tableHasColumn(db, "search_docs", "id")
	if err != nil {
		return err
	}
	if hasID {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`ALTER TABLE search_docs RENAME TO search_docs_legacy`,
		`CREATE TABLE search_docs (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			doc_id     TEXT NOT NULL UNIQUE,
			kind       TEXT NOT NULL,
			title      TEXT NOT NULL DEFAULT '',
			body       TEXT NOT NULL DEFAULT '',
			meta       TEXT NOT NULL DEFAULT '',
			route_json TEXT NOT NULL DEFAULT '{}',
			ts         INTEGER NOT NULL DEFAULT 0,
			boost      REAL NOT NULL DEFAULT 0,
			hash       TEXT NOT NULL DEFAULT ''
		)`,
		`INSERT INTO search_docs(id,doc_id,kind,title,body,meta,route_json,ts,boost,hash)
			SELECT rowid,doc_id,kind,title,body,meta,route_json,ts,boost,hash FROM search_docs_legacy`,
		`DROP TABLE search_docs_legacy`,
		`CREATE INDEX IF NOT EXISTS search_docs_kind ON search_docs(kind)`,
		`CREATE INDEX IF NOT EXISTS search_docs_ts ON search_docs(ts)`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func isContentlessSearchFTS(createSQL string) bool {
	low := strings.ToLower(strings.ReplaceAll(createSQL, " ", ""))
	hasContentless := strings.Contains(low, "content=''") || strings.Contains(low, `content=""`)
	return hasContentless && strings.Contains(low, "contentless_delete=1")
}

// migrateSearchFTSContentless upgrades legacy content-storing search_fts tables
// (which duplicated every tokenized document body inside search_fts_content) to
// a contentless FTS5 index (content=”, contentless_delete=1) and repopulates
// the inverted index from search_docs while keeping rowid alignment intact.
// Existing gone-worker rows above the 4 KB cap are trimmed in the same pass.
func migrateSearchFTSContentless(db *sql.DB) error {
	var createSQL string
	err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='search_fts'`).Scan(&createSQL)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == nil && isContentlessSearchFTS(createSQL) {
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DROP TABLE IF EXISTS search_fts`); err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE VIRTUAL TABLE search_fts USING fts5(
		doc_id UNINDEXED,
		kind UNINDEXED,
		title,
		meta,
		body,
		content='',
		contentless_delete=1,
		tokenize='unicode61 remove_diacritics 2'
	)`); err != nil {
		return err
	}

	insStmt, err := tx.Prepare(`INSERT INTO search_fts(rowid,doc_id,kind,title,meta,body) VALUES(?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer insStmt.Close()

	updStmt, err := tx.Prepare(`UPDATE search_docs SET body=?, hash=? WHERE id=?`)
	if err != nil {
		return err
	}
	defer updStmt.Close()

	type docRow struct {
		id        int64
		docID     string
		kind      string
		title     string
		meta      string
		body      string
		routeJSON string
		ts        int64
		boost     float64
	}
	var lastID int64
	for {
		rows, err := tx.Query(`SELECT id, doc_id, kind, title, meta, body, route_json, ts, boost
			FROM search_docs WHERE id > ? ORDER BY id ASC LIMIT 500`, lastID)
		if err != nil {
			return err
		}
		batch := make([]docRow, 0, 500)
		for rows.Next() {
			var r docRow
			if err := rows.Scan(&r.id, &r.docID, &r.kind, &r.title, &r.meta, &r.body, &r.routeJSON, &r.ts, &r.boost); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(batch) == 0 {
			break
		}
		for _, r := range batch {
			lastID = r.id
			body := r.body
			if r.kind == searchKindWorker && len(body) > searchGoneWorkerMaxBodyBytes && isGoneWorkerStatus(searchRouteStatus(r.routeJSON)) {
				body = truncateUTF8Bytes(body, searchGoneWorkerMaxBodyBytes)
				updated := searchDoc{
					DocID:     r.docID,
					Kind:      r.kind,
					Title:     r.title,
					Body:      body,
					Meta:      r.meta,
					RouteJSON: r.routeJSON,
					TS:        r.ts,
					Boost:     r.boost,
				}.withHash()
				if _, err := updStmt.Exec(body, updated.Hash, r.id); err != nil {
					return err
				}
			}
			if _, err := insStmt.Exec(r.id, r.docID, r.kind, searchIndexText(r.title), searchIndexText(r.meta), searchIndexText(body)); err != nil {
				return err
			}
		}
	}
	_ = insStmt.Close()
	_ = updStmt.Close()
	if err := tx.Commit(); err != nil {
		return err
	}
	// Reclaim WAL frames produced by the one-time FTS5 rebuild immediately.
	_, _ = walCheckpoint(db, "TRUNCATE")
	return nil
}

func tableHasColumn(db *sql.DB, table, col string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

// migrateLegacyEntryFeedbackColumns folds historical entries.claps and
// entries.downvoted columns (when present on upgraded DBs) into canonical
// Entry.Reactions in data JSON once, then drops the redundant partial indexes.
func migrateLegacyEntryFeedbackColumns(db *sql.DB) error {
	hasClaps, err := tableHasColumn(db, "entries", "claps")
	if err != nil {
		return err
	}
	hasDownvoted, err := tableHasColumn(db, "entries", "downvoted")
	if err != nil {
		return err
	}
	if !hasClaps && !hasDownvoted {
		return nil
	}
	clapExpr, downExpr := "0", "0"
	var whereParts []string
	var clearCols []string
	if hasClaps {
		clapExpr = "claps"
		whereParts = append(whereParts, "claps > 0")
		clearCols = append(clearCols, "claps = 0")
	}
	if hasDownvoted {
		downExpr = "downvoted"
		whereParts = append(whereParts, "downvoted != 0")
		clearCols = append(clearCols, "downvoted = 0")
	}
	type legacyRow struct {
		id, data    string
		claps, down int
	}
	rows, err := db.Query(`SELECT id, data, ` + clapExpr + `, ` + downExpr + ` FROM entries WHERE ` + strings.Join(whereParts, " OR "))
	if err != nil {
		return err
	}
	var pending []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.data, &r.claps, &r.down); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(pending) > 0 {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		updSQL := `UPDATE entries SET data = ?, ` + strings.Join(clearCols, ", ") + ` WHERE id = ?`
		stmt, err := tx.Prepare(updSQL)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, r := range pending {
			v := new(Entry)
			if json.Unmarshal([]byte(r.data), v) != nil {
				continue
			}
			if r.claps > 0 && v.Claps == 0 {
				v.Claps = r.claps
			}
			if r.down != 0 && !v.Downvoted {
				v.Downvoted = true
			}
			normalizeEntryFeedback(v)
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			if _, err := stmt.Exec(string(b), r.id); err != nil {
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	_, _ = db.Exec(`DROP INDEX IF EXISTS entries_claps`)
	_, _ = db.Exec(`DROP INDEX IF EXISTS entries_downvoted`)
	return nil
}
