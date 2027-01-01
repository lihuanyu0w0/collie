package collie

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// SQLite (WAL) is the source of truth for the super-agent: the trigger inbox,
// threads, workers, conversation, timers and settings (in ~/.collie/herd.db). The process keeps a
// recent working set in memory and upserts it back; history stays in the DB.

const (
	sqliteBusyTimeoutMS       = 5000
	sqliteWALAutoCheckpoint   = 1000
	sqliteReadPoolMaxConns    = 4
	sqliteReadPoolMaxIdle     = 2
	sqliteReadPoolMaxIdleTime = 30 * time.Second
)

func openDBDSN(path string) string {
	// Put all connection-scoped PRAGMAs and _txlock=immediate into the DSN so
	// every connection (including replacements after driver.ErrBadConn) keeps
	// NORMAL sync, 16 MiB journal_size_limit, wal_autocheckpoint=1000, and
	// BEGIN IMMEDIATE semantics without silently regressing.
	return fmt.Sprintf(
		"file:%s?_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=journal_size_limit(%d)&_pragma=wal_autocheckpoint(%d)&_txlock=immediate",
		path, sqliteBusyTimeoutMS, dbJournalSizeLimitBytes, sqliteWALAutoCheckpoint,
	)
}

// beginWriteTx starts a write transaction on a handle opened by openDB.
// Because openDB sets _txlock=immediate in its DSN, Begin issues BEGIN IMMEDIATE
// up front so read-then-write sequences wait on busy_timeout rather than failing
// immediately with SQLITE_BUSY_SNAPSHOT (517).
func beginWriteTx(db *sql.DB) (*sql.Tx, error) {
	return db.Begin()
}

func openDB(path string) (*sql.DB, error) {
	// On a brand-new database file (missing or 0 bytes), configure
	// auto_vacuum=INCREMENTAL before DSN's journal_mode(WAL) writes page 1 so
	// future deletions can reclaim dead pages without a full VACUUM. Existing
	// databases with auto_vacuum=0 stay untouched until low-peak maintenance.
	if fi, statErr := os.Stat(path); os.IsNotExist(statErr) || (statErr == nil && fi.Size() == 0) {
		if initDB, initErr := openGuardedSQLiteDB(fmt.Sprintf("file:%s?_pragma=busy_timeout(%d)&_pragma=auto_vacuum(INCREMENTAL)", path, sqliteBusyTimeoutMS)); initErr == nil {
			initDB.SetMaxOpenConns(1)
			_, _ = initDB.Exec(`PRAGMA journal_mode=WAL`)
			_ = initDB.Close()
		}
	}
	db, err := openGuardedSQLiteDB(openDBDSN(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var initPages int64
	if err := db.QueryRow(`PRAGMA page_count`).Scan(&initPages); err == nil && initPages == 0 {
		_, _ = db.Exec(`PRAGMA auto_vacuum=INCREMENTAL`)
	}
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrateDB(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// openReadOnlyDB opens a dedicated read-only SQLite connection pool against an
// existing WAL-mode database file so hot-path read queries are physically
// isolated from the single-connection write and checkpoint handle.
func openReadOnlyDB(path string) (*sql.DB, error) {
	path = strings.TrimSpace(path)
	if path == "" || strings.HasPrefix(path, ":memory:") {
		return nil, fmt.Errorf("read-only pool requires a file-backed database path")
	}
	db, err := openGuardedSQLiteDB(fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(%d)&_pragma=query_only(1)", path, sqliteBusyTimeoutMS))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(sqliteReadPoolMaxConns)
	db.SetMaxIdleConns(sqliteReadPoolMaxIdle)
	db.SetConnMaxIdleTime(sqliteReadPoolMaxIdleTime)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

type walCheckpointResult struct {
	Busy         int
	Log          int
	Checkpointed int
}

const (
	walPassiveInterval        = 5 * time.Minute
	walTruncateInterval       = 30 * time.Minute
	walTruncateMinBytes       = 4 << 20  // 4 MiB: skip low-frequency TRUNCATE when WAL is small
	walTruncateUrgentBytes    = 16 << 20 // 16 MiB: eligible for idle TRUNCATE on passive tick
	walTruncateEmergencyBytes = 64 << 20 // 64 MiB: override !dirty idle gate to break WAL starvation
	walCheckpointMaxWait      = 500 * time.Millisecond
	walBlockedWarnInterval    = 5 * time.Minute
	walSevereWarnBytes        = 128 << 20 // 128 MiB: persistent WAL growth operator alert
	walSevereStreakThreshold  = 3
)

func walCheckpoint(db *sql.DB, mode string) (walCheckpointResult, error) {
	if db == nil {
		return walCheckpointResult{}, nil
	}
	switch mode {
	case "PASSIVE", "FULL", "RESTART", "TRUNCATE":
	default:
		return walCheckpointResult{}, fmt.Errorf("invalid wal_checkpoint mode: %q", mode)
	}
	var res walCheckpointResult
	if err := db.QueryRow(`PRAGMA wal_checkpoint(`+mode+`)`).Scan(&res.Busy, &res.Log, &res.Checkpointed); err != nil {
		if isSQLiteLockedErr(err) {
			discardPoisonedSQLiteConn(db)
		}
		return walCheckpointResult{}, err
	}
	return res, nil
}

// walCheckpointBounded runs PRAGMA wal_checkpoint(<mode>) while capping SQLite's
// busy handler wait to maxWait for blocking modes (FULL/RESTART/TRUNCATE) so a
// pinned read snapshot cannot occupy the single write connection for 5s and
// starve foreground human writes.
func walCheckpointBounded(ctx context.Context, db *sql.DB, mode string, maxWait time.Duration) (walCheckpointResult, error) {
	if db == nil {
		return walCheckpointResult{}, nil
	}
	switch mode {
	case "PASSIVE", "FULL", "RESTART", "TRUNCATE":
	default:
		return walCheckpointResult{}, fmt.Errorf("invalid wal_checkpoint mode: %q", mode)
	}
	if mode == "PASSIVE" || maxWait <= 0 {
		return walCheckpoint(db, mode)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return walCheckpointResult{}, err
	}
	defer conn.Close()

	var originalBusyTimeout int
	if err := conn.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&originalBusyTimeout); err != nil {
		return walCheckpointResult{}, err
	}
	discardConn := func() { _ = conn.Raw(func(any) error { return driver.ErrBadConn }) }
	waitMS := int(maxWait.Milliseconds())
	if waitMS < 1 {
		waitMS = 1
	}
	if originalBusyTimeout > 0 && waitMS > originalBusyTimeout {
		waitMS = originalBusyTimeout
	}
	if waitMS != originalBusyTimeout {
		if _, err := conn.ExecContext(ctx, sqliteBusyTimeout(waitMS)); err != nil {
			discardConn()
			return walCheckpointResult{}, err
		}
		defer func() {
			if _, err := conn.ExecContext(context.Background(), sqliteBusyTimeout(originalBusyTimeout)); err != nil {
				discardConn()
			}
		}()
	}

	var res walCheckpointResult
	if err := conn.QueryRowContext(ctx, `PRAGMA wal_checkpoint(`+mode+`)`).Scan(&res.Busy, &res.Log, &res.Checkpointed); err != nil {
		if ctx.Err() != nil || isSQLiteLockedErr(err) {
			discardConn()
		}
		return walCheckpointResult{}, err
	}
	return res, nil
}

func walFileSize(dbPath string) int64 {
	if dbPath == "" {
		return 0
	}
	fi, err := os.Stat(dbPath + "-wal")
	if err != nil {
		return 0
	}
	return fi.Size()
}

func (sp *Super) searchBackfillIdle() bool {
	if sp == nil || sp.searchBackfillDone == nil {
		return true
	}
	select {
	case <-sp.searchBackfillDone:
		return true
	default:
		return false
	}
}

// maybeCheckpointWAL runs periodic lightweight PASSIVE checkpoints and bounded
// TRUNCATE checkpoints so herd.db-wal cannot stay bloated indefinitely.
func (sp *Super) maybeCheckpointWAL(now time.Time) (string, walCheckpointResult, bool) {
	return sp.maybeCheckpointWALWithThresholds(now, walTruncateMinBytes, walTruncateUrgentBytes, walTruncateEmergencyBytes)
}

func (sp *Super) maybeCheckpointWALWith(now time.Time, minTruncateBytes, urgentTruncateBytes int64) (string, walCheckpointResult, bool) {
	return sp.maybeCheckpointWALWithThresholds(now, minTruncateBytes, urgentTruncateBytes, walTruncateEmergencyBytes)
}

func (sp *Super) maybeCheckpointWALWithThresholds(now time.Time, minTruncateBytes, urgentTruncateBytes, emergencyTruncateBytes int64) (string, walCheckpointResult, bool) {
	if sp == nil || sp.db == nil || sp.dbMaintRunning.Load() {
		return "", walCheckpointResult{}, false
	}
	if !sp.walCheckpointMu.TryLock() {
		return "", walCheckpointResult{}, false
	}
	defer sp.walCheckpointMu.Unlock()

	dbPath := ""
	if sp.dir != "" {
		dbPath = filepath.Join(sp.dir, "herd.db")
	}
	walBytes := walFileSize(dbPath)

	sp.mu.Lock()
	idle := !sp.dirty && !sp.routerLaunching && sp.handover == nil && sp.dream == nil && sp.searchBackfillIdle()
	lastPassive := sp.lastWALPassive
	lastTruncate := sp.lastWALTruncate
	sp.mu.Unlock()

	emergency := emergencyTruncateBytes > 0 && walBytes >= emergencyTruncateBytes &&
		(lastPassive.IsZero() || now.Sub(lastPassive) >= walPassiveInterval)

	mode := ""
	isEmergency := false
	switch {
	case emergency:
		mode = "TRUNCATE"
		isEmergency = true
	case idle && now.Sub(lastTruncate) >= walTruncateInterval && (walBytes >= minTruncateBytes || dbPath == ""):
		mode = "TRUNCATE"
	case idle && walBytes >= urgentTruncateBytes && now.Sub(lastTruncate) >= walPassiveInterval:
		mode = "TRUNCATE"
	case now.Sub(lastPassive) >= walPassiveInterval && (walBytes > 0 || dbPath == ""):
		mode = "PASSIVE"
	default:
		return "", walCheckpointResult{}, false
	}

	if isEmergency {
		if sp.roDB != nil {
			// Recycle idle read-only pool connections so stale handles cannot
			// retain old WAL read marks across emergency recovery.
			sp.roDB.SetMaxIdleConns(0)
			sp.roDB.SetMaxIdleConns(sqliteReadPoolMaxIdle)
		}
		// Flush unpinned frames first before bounded TRUNCATE attempts a reset.
		_, _ = walCheckpointBounded(context.Background(), sp.db, "PASSIVE", walCheckpointMaxWait)
	}

	res, err := walCheckpointBounded(context.Background(), sp.db, mode, walCheckpointMaxWait)
	if err != nil {
		log.Printf("db: wal_checkpoint(%s): %v", mode, err)
		return mode, res, false
	}

	blocked := res.Busy != 0 || (res.Log > 0 && res.Checkpointed < res.Log)
	var warnBlocked bool
	var warnSevere bool
	var streak int
	sp.mu.Lock()
	sp.lastWALPassive = now
	if mode == "TRUNCATE" && res.Busy == 0 {
		sp.lastWALTruncate = now
	}
	if blocked {
		if walBytes >= urgentTruncateBytes || (mode == "TRUNCATE" && res.Busy != 0) {
			sp.walBlockedStreak++
			streak = sp.walBlockedStreak
			if sp.lastWALBlockedWarn.IsZero() || now.Sub(sp.lastWALBlockedWarn) >= walBlockedWarnInterval {
				sp.lastWALBlockedWarn = now
				warnBlocked = true
				if walBytes >= walSevereWarnBytes && streak >= walSevereStreakThreshold {
					warnSevere = true
				}
			}
		}
	} else {
		sp.walBlockedStreak = 0
	}
	sp.mu.Unlock()

	if warnBlocked {
		log.Printf("db: wal_checkpoint(%s) blocked/partial: wal=%dB busy=%d log=%d checkpointed=%d emergency=%v streak=%d",
			mode, walBytes, res.Busy, res.Log, res.Checkpointed, isEmergency, streak)
	}
	if warnSevere {
		log.Printf("db: herd.db-wal stayed >=%dB across %d consecutive blocked checkpoints (%s); check for lingering readers or external processes holding the database (e.g. lsof)",
			walSevereWarnBytes, streak, dbPath)
	}
	return mode, res, true
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

const (
	upsertKVSQL      = `INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`
	insertTriggerSQL = `INSERT INTO triggers(id,n,at,status,source,thread,data) VALUES(?,?,?,?,?,?,?)`
	upsertTriggerSQL = insertTriggerSQL + ` ON CONFLICT(id) DO UPDATE SET status=excluded.status, data=excluded.data`
	upsertThreadSQL  = `INSERT INTO threads(id,last_at,data) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET last_at=excluded.last_at, data=excluded.data`
	insertEntrySQL   = `INSERT INTO entries(id,n,at,thread,data,source_label,source_url,source_handoff,topic) VALUES(?,?,?,?,?,?,?,?,?)`
	upsertEntrySQL   = insertEntrySQL + ` ON CONFLICT(id) DO UPDATE SET data=excluded.data, source_label=excluded.source_label, source_url=excluded.source_url, source_handoff=excluded.source_handoff, topic=excluded.topic`
)

func idNum(id string) int64 {
	n, _ := strconv.ParseInt(strings.TrimLeft(id, "abcdefghijklmnopqrstuvwxyz"), 10, 64)
	return n
}

func loadRows[T any](db *sql.DB, q string, into func(*T), args ...any) error {
	rows, err := db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return err
		}
		v := new(T)
		if json.Unmarshal([]byte(data), v) == nil {
			into(v)
		}
	}
	return rows.Err()
}

// loadAgentRuns restores the models agents were started with (Herdr.runs).
func loadAgentRuns(db *sql.DB, h *Herdr) {
	m := map[string][2]string{}
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k='agent_runs'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &m)
	}
	h.LoadRuns(m, func(m map[string][2]string) {
		b, _ := json.Marshal(m)
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('agent_runs',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b)); err != nil {
			log.Printf("save agent runs: %v", err)
		}
	})
}

// loadAgentNames restores the names Collie gave its agents (see Herdr.named)
// and keeps them saved in the kv table.
func loadAgentNames(db *sql.DB, h *Herdr) {
	m := map[string]string{}
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k='agent_names'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &m)
	}
	h.LoadNames(m, func(m map[string]string) {
		b, _ := json.Marshal(m)
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('agent_names',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b)); err != nil {
			log.Printf("save agent names: %v", err)
		}
	})
}

// loadMachineAliases restores custom computer display names (see
// Herdr.aliases) and keeps them saved in the kv table under machine_aliases.
func loadMachineAliases(db *sql.DB, h *Herdr) {
	m := map[string]string{}
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k='machine_aliases'`).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &m)
	}
	h.LoadMachineAliases(m, func(m map[string]string) {
		b, _ := json.Marshal(m)
		if _, err := db.Exec(`INSERT INTO kv(k,v) VALUES('machine_aliases',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, string(b)); err != nil {
			log.Printf("save machine aliases: %v", err)
		}
	})
}
