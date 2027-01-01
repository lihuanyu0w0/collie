package collie

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// ---------------------------------------------------------------- integrations storage

type IntegrationRecord struct {
	Kind      string
	Enabled   bool
	Config    json.RawMessage
	Cursor    json.RawMessage
	UpdatedAt int64
}

type IntegrationMessage struct {
	EntryID    string
	Kind       string
	ChatID     string
	ExternalID string
	Resolved   bool
	CreatedAt  int64
	imageKeys  []string
}

func loadIntegrations(db *sql.DB) (map[string]IntegrationRecord, error) {
	out := map[string]IntegrationRecord{}
	if db == nil {
		return out, nil
	}
	rows, err := db.Query(`SELECT kind, enabled, config, cursor, updated_at FROM integrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var rec IntegrationRecord
		var enabled int
		var cfg, cur string
		if err := rows.Scan(&rec.Kind, &enabled, &cfg, &cur, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		rec.Enabled = enabled != 0
		if strings.TrimSpace(cfg) == "" {
			cfg = "{}"
		}
		if strings.TrimSpace(cur) == "" {
			cur = "{}"
		}
		rec.Config = json.RawMessage(cfg)
		rec.Cursor = json.RawMessage(cur)
		out[rec.Kind] = rec
	}
	return out, rows.Err()
}

func saveIntegration(db *sql.DB, rec IntegrationRecord) error {
	if db == nil {
		return nil
	}
	cfg := strings.TrimSpace(string(rec.Config))
	if cfg == "" {
		cfg = "{}"
	}
	cur := strings.TrimSpace(string(rec.Cursor))
	if cur == "" {
		cur = "{}"
	}
	enabled := 0
	if rec.Enabled {
		enabled = 1
	}
	if rec.UpdatedAt == 0 {
		rec.UpdatedAt = time.Now().Unix()
	}
	_, err := db.Exec(`
		INSERT INTO integrations(kind, enabled, config, cursor, updated_at)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(kind) DO UPDATE SET
			enabled=excluded.enabled,
			config=excluded.config,
			cursor=CASE WHEN excluded.cursor='{}' AND integrations.cursor!='{}' THEN integrations.cursor ELSE excluded.cursor END,
			updated_at=excluded.updated_at`,
		rec.Kind, enabled, cfg, cur, rec.UpdatedAt)
	return err
}

func saveIntegrationCursor(db *sql.DB, kind string, cursor json.RawMessage) error {
	if db == nil {
		return nil
	}
	cur := strings.TrimSpace(string(cursor))
	if cur == "" {
		cur = "{}"
	}
	_, err := db.Exec(`
		INSERT INTO integrations(kind, enabled, config, cursor, updated_at)
		VALUES(?, 0, '{}', ?, ?)
		ON CONFLICT(kind) DO UPDATE SET cursor=excluded.cursor, updated_at=excluded.updated_at`,
		kind, cur, time.Now().Unix())
	return err
}

// dedupInsert atomically records (source, dedupKey) in SQLite. It returns true
// if the key is new and false if it was already processed.
func dedupInsert(db *sql.DB, source, dedupKey string, now time.Time) (bool, error) {
	if db == nil || source == "" || dedupKey == "" {
		return true, nil
	}
	return insertDedupRow(db, source, dedupKey, now)
}

func insertDedupRow(tx sqlExecer, source, dedupKey string, now time.Time) (bool, error) {
	res, err := tx.Exec(`INSERT OR IGNORE INTO integration_dedup(source, dedup_key, seen_at) VALUES(?, ?, ?)`,
		source, dedupKey, now.Unix())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func dedupPrune(db *sql.DB, cutoff time.Time) (int64, error) {
	if db == nil {
		return 0, nil
	}
	res, err := db.Exec(`DELETE FROM integration_dedup WHERE seen_at < ?`, cutoff.Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func saveIntegrationMessage(db *sql.DB, m IntegrationMessage) error {
	if db == nil || m.EntryID == "" || m.Kind == "" || m.ExternalID == "" {
		return nil
	}
	resolved := 0
	if m.Resolved {
		resolved = 1
	}
	if m.CreatedAt == 0 {
		m.CreatedAt = time.Now().Unix()
	}
	var keys []byte
	if len(m.imageKeys) > 0 {
		keys, _ = json.Marshal(m.imageKeys)
	}
	_, err := db.Exec(`
		INSERT INTO integration_messages(entry_id, kind, chat_id, external_id, resolved, created_at, image_keys)
		VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(entry_id, kind) DO UPDATE SET
			chat_id=excluded.chat_id,
			external_id=excluded.external_id,
			image_keys=excluded.image_keys,
			resolved=excluded.resolved`,
		m.EntryID, m.Kind, m.ChatID, m.ExternalID, resolved, m.CreatedAt, string(keys))
	return err
}

func getIntegrationMessage(db *sql.DB, entryID, kind string) (*IntegrationMessage, error) {
	if db == nil || entryID == "" || kind == "" {
		return nil, nil
	}
	return scanIntegrationMessage(db.QueryRow(`SELECT entry_id, kind, chat_id, external_id, resolved, created_at, image_keys
		FROM integration_messages WHERE entry_id=? AND kind=?`, entryID, kind))
}

func getIntegrationMessageByExternal(db *sql.DB, kind, externalID string) (*IntegrationMessage, error) {
	if db == nil || kind == "" || externalID == "" {
		return nil, nil
	}
	return scanIntegrationMessage(db.QueryRow(`SELECT entry_id, kind, chat_id, external_id, resolved, created_at, image_keys
		FROM integration_messages WHERE kind=? AND external_id=? LIMIT 1`, kind, externalID))
}

func scanIntegrationMessage(row *sql.Row) (*IntegrationMessage, error) {
	var m IntegrationMessage
	var resolved int
	var keys string
	err := row.Scan(&m.EntryID, &m.Kind, &m.ChatID, &m.ExternalID, &resolved, &m.CreatedAt, &keys)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.Resolved = resolved != 0
	if keys != "" && json.Unmarshal([]byte(keys), &m.imageKeys) != nil {
		m.imageKeys = nil // Malformed preview data must not block resolution.
	}
	return &m, nil
}

// markIntegrationMessageResolved flips resolved 0 -> 1 atomically and reports
// whether this call performed the transition.
func markIntegrationMessageResolved(db *sql.DB, entryID, kind string) (bool, error) {
	if db == nil || entryID == "" || kind == "" {
		return false, nil
	}
	return resolveIntegrationMessage(db, entryID, kind)
}

func resolveIntegrationMessage(tx sqlExecer, entryID, kind string) (bool, error) {
	res, err := tx.Exec(`UPDATE integration_messages SET resolved=1 WHERE entry_id=? AND kind=? AND resolved=0`, entryID, kind)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// FeishuOriginRecord persists the mapping from a Collie chat entry ID to the
// originating Feishu chat/message/thread anchor so topic replies survive Hub
// restarts and exceed the small in-memory cache.
type FeishuOriginRecord struct {
	EntryID   string
	AppID     string
	ChatID    string
	ChatType  string
	MessageID string
	RootID    string
	ThreadID  string
	OpenID    string
	CreatedAt int64
}

func saveFeishuOrigin(db *sql.DB, rec FeishuOriginRecord) error {
	if db == nil {
		return nil
	}
	return writeFeishuOrigin(db, rec)
}

func writeFeishuOrigin(tx sqlExecer, rec FeishuOriginRecord) error {
	rec.EntryID = strings.TrimSpace(rec.EntryID)
	rec.ChatID = strings.TrimSpace(rec.ChatID)
	if rec.EntryID == "" || rec.ChatID == "" {
		return nil
	}
	if rec.CreatedAt == 0 {
		rec.CreatedAt = time.Now().Unix()
	}
	_, err := tx.Exec(`
		INSERT INTO feishu_origins(entry_id, app_id, chat_id, chat_type, message_id, root_id, thread_id, open_id, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(entry_id) DO UPDATE SET
			app_id=CASE WHEN excluded.app_id!='' THEN excluded.app_id ELSE feishu_origins.app_id END,
			chat_id=excluded.chat_id,
			chat_type=excluded.chat_type,
			message_id=excluded.message_id,
			root_id=excluded.root_id,
			thread_id=excluded.thread_id,
			open_id=excluded.open_id,
			created_at=excluded.created_at`,
		rec.EntryID, strings.TrimSpace(rec.AppID), rec.ChatID,
		strings.ToLower(strings.TrimSpace(rec.ChatType)),
		strings.TrimSpace(rec.MessageID), strings.TrimSpace(rec.RootID),
		strings.TrimSpace(rec.ThreadID), strings.TrimSpace(rec.OpenID), rec.CreatedAt)
	return err
}

func getFeishuOrigin(db *sql.DB, entryID, appID string) (*FeishuOriginRecord, error) {
	if db == nil {
		return nil, nil
	}
	entryID = strings.TrimSpace(entryID)
	appID = strings.TrimSpace(appID)
	if entryID == "" {
		return nil, nil
	}
	var rec FeishuOriginRecord
	err := db.QueryRow(`
		SELECT entry_id, app_id, chat_id, chat_type, message_id, root_id, thread_id, open_id, created_at
		FROM feishu_origins
		WHERE entry_id=? AND (?='' OR app_id='' OR app_id=?)`,
		entryID, appID, appID).Scan(
		&rec.EntryID, &rec.AppID, &rec.ChatID, &rec.ChatType,
		&rec.MessageID, &rec.RootID, &rec.ThreadID, &rec.OpenID, &rec.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func getFeishuOriginsBatch(db *sql.DB, entryIDs []string, appID string) (map[string]FeishuOriginRecord, error) {
	if db == nil || len(entryIDs) == 0 {
		return nil, nil
	}
	appID = strings.TrimSpace(appID)
	out := make(map[string]FeishuOriginRecord, len(entryIDs))
	for batch := range slices.Chunk(entryIDs, 400) {
		args := make([]any, 0, len(batch)+2)
		for _, id := range batch {
			args = append(args, id)
		}
		args = append(args, appID, appID)
		rows, err := db.Query(`SELECT entry_id, app_id, chat_id, chat_type, message_id, root_id, thread_id, open_id, created_at
			FROM feishu_origins WHERE entry_id IN (`+strings.Repeat("?,", len(batch)-1)+`?) AND (?='' OR app_id='' OR app_id=?)`, args...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var rec FeishuOriginRecord
			if rows.Scan(&rec.EntryID, &rec.AppID, &rec.ChatID, &rec.ChatType,
				&rec.MessageID, &rec.RootID, &rec.ThreadID, &rec.OpenID, &rec.CreatedAt) == nil && rec.EntryID != "" && rec.ChatID != "" {
				out[rec.EntryID] = rec
			}
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// loadFeishuOrigins returns up to limit most recent persisted Feishu origins
// ordered chronologically (oldest first) so callers can rehydrate caches and
// last-seen route markers deterministically.
func loadFeishuOrigins(db *sql.DB, appID string, limit int) ([]FeishuOriginRecord, error) {
	if db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 1000
	}
	appID = strings.TrimSpace(appID)
	rows, err := db.Query(`
		SELECT entry_id, app_id, chat_id, chat_type, message_id, root_id, thread_id, open_id, created_at
		FROM (
			SELECT rowid, entry_id, app_id, chat_id, chat_type, message_id, root_id, thread_id, open_id, created_at
			FROM feishu_origins
			WHERE (?='' OR app_id='' OR app_id=?)
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		)
		ORDER BY created_at ASC, rowid ASC`,
		appID, appID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeishuOriginRecord
	for rows.Next() {
		var rec FeishuOriginRecord
		if err := rows.Scan(
			&rec.EntryID, &rec.AppID, &rec.ChatID, &rec.ChatType,
			&rec.MessageID, &rec.RootID, &rec.ThreadID, &rec.OpenID, &rec.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// pruneFeishuOrigins keeps at most maxRows newest rows in feishu_origins so
// the table stays strictly bounded across long-lived hubs.
func pruneFeishuOrigins(db *sql.DB, maxRows int) (int64, error) {
	if db == nil || maxRows <= 0 {
		return 0, nil
	}
	res, err := db.Exec(`
		DELETE FROM feishu_origins
		WHERE entry_id NOT IN (
			SELECT entry_id FROM feishu_origins
			ORDER BY created_at DESC, rowid DESC
			LIMIT ?
		)`, maxRows)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

const (
	feishuGroupRefThread = "thread"
	feishuGroupRefRoot   = "root"
	feishuGroupRefBotMsg = "bot_msg"
)

// FeishuGroupThreadRecord persists group thread/root participation and
// outbound bot message anchors so group_mention_only=true follow-ups survive
// Hub restarts without amnesia.
type FeishuGroupThreadRecord struct {
	AppID     string
	ChatID    string
	Kind      string // "thread" | "root" | "bot_msg"
	RefID     string
	UpdatedAt int64
}

func saveFeishuGroupThread(db *sql.DB, rec FeishuGroupThreadRecord) error {
	if db == nil {
		return nil
	}
	rec.ChatID = strings.TrimSpace(rec.ChatID)
	rec.Kind = strings.TrimSpace(rec.Kind)
	rec.RefID = strings.TrimSpace(rec.RefID)
	if rec.ChatID == "" || rec.Kind == "" || rec.RefID == "" {
		return nil
	}
	if rec.UpdatedAt == 0 {
		rec.UpdatedAt = time.Now().Unix()
	}
	_, err := db.Exec(`
		INSERT INTO feishu_group_threads(app_id, chat_id, kind, ref_id, updated_at)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(app_id, chat_id, kind, ref_id) DO UPDATE SET
			updated_at=CASE WHEN excluded.updated_at > feishu_group_threads.updated_at THEN excluded.updated_at ELSE feishu_group_threads.updated_at END`,
		strings.TrimSpace(rec.AppID), rec.ChatID, rec.Kind, rec.RefID, rec.UpdatedAt)
	return err
}

func hasFeishuGroupThread(db *sql.DB, appID, chatID, kind, refID string) (bool, error) {
	if db == nil {
		return false, nil
	}
	appID = strings.TrimSpace(appID)
	chatID = strings.TrimSpace(chatID)
	kind = strings.TrimSpace(kind)
	refID = strings.TrimSpace(refID)
	if chatID == "" || kind == "" || refID == "" {
		return false, nil
	}
	var one int
	err := db.QueryRow(`
		SELECT 1
		FROM feishu_group_threads
		WHERE (?='' OR app_id='' OR app_id=?) AND chat_id=? AND kind=? AND ref_id=?
		LIMIT 1`,
		appID, appID, chatID, kind, refID).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// hasFeishuGroupOrigin checks persisted feishu_origins rows for a matching
// group thread_id or canonical root_id (root_id, or message_id when root_id is
// empty), providing seamless backward compatibility for pre-existing databases
// and SQLite fallback beyond the in-memory cache cap.
func hasFeishuGroupOrigin(db *sql.DB, appID, chatID, threadID, rootID string) (bool, error) {
	if db == nil {
		return false, nil
	}
	appID = strings.TrimSpace(appID)
	chatID = strings.TrimSpace(chatID)
	threadID = strings.TrimSpace(threadID)
	rootID = strings.TrimSpace(rootID)
	if chatID == "" || (threadID == "" && rootID == "") {
		return false, nil
	}
	var one int
	err := db.QueryRow(`
		SELECT 1
		FROM feishu_origins
		WHERE (?='' OR app_id='' OR app_id=?)
		  AND chat_id=?
		  AND chat_type='group'
		  AND (
		    (? != '' AND thread_id = ?)
		    OR (? != '' AND (CASE WHEN root_id != '' THEN root_id ELSE message_id END) = ?)
		  )
		LIMIT 1`,
		appID, appID, chatID, threadID, threadID, rootID, rootID).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// loadFeishuGroupThreads returns up to limit most recent persisted group thread
// participation records ordered chronologically (oldest first) for deterministic
// cache rehydration.
func loadFeishuGroupThreads(db *sql.DB, appID string, limit int) ([]FeishuGroupThreadRecord, error) {
	if db == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 1000
	}
	appID = strings.TrimSpace(appID)
	rows, err := db.Query(`
		SELECT app_id, chat_id, kind, ref_id, updated_at
		FROM (
			SELECT rowid, app_id, chat_id, kind, ref_id, updated_at
			FROM feishu_group_threads
			WHERE (?='' OR app_id='' OR app_id=?)
			ORDER BY updated_at DESC, rowid DESC
			LIMIT ?
		)
		ORDER BY updated_at ASC, rowid ASC`,
		appID, appID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeishuGroupThreadRecord
	for rows.Next() {
		var rec FeishuGroupThreadRecord
		if err := rows.Scan(&rec.AppID, &rec.ChatID, &rec.Kind, &rec.RefID, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// pruneFeishuGroupThreads keeps at most maxRows newest rows in
// feishu_group_threads so the table stays bounded across long-lived hubs.
func pruneFeishuGroupThreads(db *sql.DB, maxRows int) (int64, error) {
	if db == nil || maxRows <= 0 {
		return 0, nil
	}
	res, err := db.Exec(`
		DELETE FROM feishu_group_threads
		WHERE rowid NOT IN (
			SELECT rowid FROM feishu_group_threads
			ORDER BY updated_at DESC, rowid DESC
			LIMIT ?
		)`, maxRows)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
