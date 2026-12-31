package collie

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const witnessSchema = `
CREATE TABLE IF NOT EXISTS ha_leases (
    ha_group      TEXT PRIMARY KEY,
    holder_id     TEXT NOT NULL,
    holder_url    TEXT NOT NULL DEFAULT '',
    epoch         INTEGER NOT NULL,
    ttl_ms        INTEGER NOT NULL,
    expires_at_ms INTEGER NOT NULL,
    updated_at_ms INTEGER NOT NULL
);
`

const (
	witnessDefaultTTLMS = int64(15000)
	witnessMinTTLMS     = int64(1000)
	witnessMaxTTLMS     = int64(300000)
	witnessMaxBodyBytes = 16 << 10
)

type witnessLeaseRow struct {
	HAGroup     string
	HolderID    string
	HolderURL   string
	Epoch       uint64
	TTLMS       int64
	ExpiresAtMS int64
	UpdatedAtMS int64
}

type witnessAcquireRequest struct {
	HAGroup   string `json:"ha_group"`
	HolderID  string `json:"holder_id"`
	HolderURL string `json:"holder_url,omitempty"`
	TTLMS     int64  `json:"ttl_ms"`
	MinEpoch  uint64 `json:"min_epoch,omitempty"`
}

type witnessRenewRequest struct {
	HAGroup  string `json:"ha_group"`
	HolderID string `json:"holder_id"`
	Epoch    uint64 `json:"epoch"`
	TTLMS    int64  `json:"ttl_ms"`
}

type witnessReleaseRequest struct {
	HAGroup  string `json:"ha_group"`
	HolderID string `json:"holder_id"`
	Epoch    uint64 `json:"epoch"`
}

type witnessLeaseResponse struct {
	OK           bool   `json:"ok"`
	Error        string `json:"error,omitempty"`
	HAGroup      string `json:"ha_group,omitempty"`
	HolderID     string `json:"holder_id,omitempty"`
	HolderURL    string `json:"holder_url,omitempty"`
	Epoch        uint64 `json:"epoch,omitempty"`
	CurrentEpoch uint64 `json:"current_epoch,omitempty"`
	TTLMS        int64  `json:"ttl_ms,omitempty"`
	ExpiresInMS  int64  `json:"expires_in_ms,omitempty"`
	RetryAfterMS int64  `json:"retry_after_ms,omitempty"`
	Released     bool   `json:"released,omitempty"`
}

type witnessStatusResponse struct {
	OK          bool   `json:"ok"`
	Exists      bool   `json:"exists"`
	HAGroup     string `json:"ha_group"`
	HolderID    string `json:"holder_id,omitempty"`
	HolderURL   string `json:"holder_url,omitempty"`
	Epoch       uint64 `json:"epoch"`
	Expired     bool   `json:"expired"`
	RemainingMS int64  `json:"remaining_ms"`
}

// witnessService implements the lightweight single-table SQLite HA lease
// arbiter (`collie witness`) serving Contract C (/v1/lease/*).
type witnessService struct {
	db        *sql.DB
	token     string
	bootGrace time.Duration
	startedAt time.Time
	nowFn     func() time.Time
	txMu      sync.Mutex
}

func openWitnessDB(dbPath string) (*sql.DB, error) {
	if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create witness db dir: %w", err)
		}
	}
	db, err := openGuardedSQLiteDB(openDBDSN(dbPath))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(witnessSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init witness schema: %w", err)
	}
	return db, nil
}

func newWitnessService(db *sql.DB, token string, bootGrace time.Duration, nowFn func() time.Time) *witnessService {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &witnessService{
		db:        db,
		token:     strings.TrimSpace(token),
		bootGrace: bootGrace,
		startedAt: nowFn(),
		nowFn:     nowFn,
	}
}

func (ws *witnessService) now() time.Time {
	if ws.nowFn != nil {
		return ws.nowFn()
	}
	return time.Now()
}

func (ws *witnessService) bootGraceRemainingMS(now time.Time) int64 {
	if ws.bootGrace <= 0 {
		return 0
	}
	rem := ws.bootGrace - now.Sub(ws.startedAt)
	if rem <= 0 {
		return 0
	}
	return rem.Milliseconds()
}

func (ws *witnessService) authorize(w http.ResponseWriter, r *http.Request) bool {
	if ws.token == "" {
		return true
	}
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(h, "Bearer ") {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return false
	}
	got := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	if len(got) != len(ws.token) || subtle.ConstantTimeCompare([]byte(got), []byte(ws.token)) != 1 {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return false
	}
	return true
}

func (ws *witnessService) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/lease/acquire", ws.handleAcquire)
	mux.HandleFunc("POST /v1/lease/renew", ws.handleRenew)
	mux.HandleFunc("POST /v1/lease/release", ws.handleRelease)
	mux.HandleFunc("GET /v1/lease/status", ws.handleStatus)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !ws.authorize(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func normalizeWitnessTTL(ttlMS int64) (int64, error) {
	if ttlMS == 0 {
		return witnessDefaultTTLMS, nil
	}
	if ttlMS < witnessMinTTLMS || ttlMS > witnessMaxTTLMS {
		return 0, fmt.Errorf("ttl_ms must be between %d and %d", witnessMinTTLMS, witnessMaxTTLMS)
	}
	return ttlMS, nil
}

func queryWitnessLeaseTx(tx *sql.Tx, group string) (witnessLeaseRow, bool, error) {
	var row witnessLeaseRow
	var ep int64
	err := tx.QueryRow(
		`SELECT ha_group, holder_id, holder_url, epoch, ttl_ms, expires_at_ms, updated_at_ms FROM ha_leases WHERE ha_group=?`,
		group,
	).Scan(&row.HAGroup, &row.HolderID, &row.HolderURL, &ep, &row.TTLMS, &row.ExpiresAtMS, &row.UpdatedAtMS)
	if errors.Is(err, sql.ErrNoRows) {
		return witnessLeaseRow{}, false, nil
	}
	if err != nil {
		return witnessLeaseRow{}, false, err
	}
	if ep > 0 {
		row.Epoch = uint64(ep)
	}
	return row, true, nil
}

func (ws *witnessService) Acquire(req witnessAcquireRequest) (int, witnessLeaseResponse) {
	group := strings.TrimSpace(req.HAGroup)
	holder := strings.TrimSpace(req.HolderID)
	holderURL := strings.TrimSpace(req.HolderURL)
	if group == "" || holder == "" {
		return http.StatusBadRequest, witnessLeaseResponse{OK: false, Error: "ha_group and holder_id are required"}
	}
	ttlMS, err := normalizeWitnessTTL(req.TTLMS)
	if err != nil {
		return http.StatusBadRequest, witnessLeaseResponse{OK: false, Error: err.Error()}
	}

	ws.txMu.Lock()
	defer ws.txMu.Unlock()

	now := ws.now()
	nowMS := now.UnixMilli()
	graceRemMS := ws.bootGraceRemainingMS(now)

	tx, err := beginWriteTx(ws.db)
	if err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	defer tx.Rollback()

	cur, exists, err := queryWitnessLeaseTx(tx, group)
	if err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}

	if !exists {
		if graceRemMS > 0 {
			return http.StatusConflict, witnessLeaseResponse{
				OK:           false,
				Error:        "boot_grace_active",
				HAGroup:      group,
				RetryAfterMS: graceRemMS,
			}
		}
		ep := uint64(1)
		if req.MinEpoch > ep {
			ep = req.MinEpoch
		}
		expMS := nowMS + ttlMS
		if _, err := tx.Exec(
			`INSERT INTO ha_leases(ha_group, holder_id, holder_url, epoch, ttl_ms, expires_at_ms, updated_at_ms) VALUES(?, ?, ?, ?, ?, ?, ?)`,
			group, holder, holderURL, int64(ep), ttlMS, expMS, nowMS,
		); err != nil {
			return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
		}
		if err := tx.Commit(); err != nil {
			return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
		}
		return http.StatusOK, witnessLeaseResponse{
			OK:          true,
			HAGroup:     group,
			HolderID:    holder,
			Epoch:       ep,
			TTLMS:       ttlMS,
			ExpiresInMS: ttlMS,
		}
	}

	if cur.HolderID == holder {
		ep := cur.Epoch
		if nowMS >= cur.ExpiresAtMS {
			ep = cur.Epoch + 1
		}
		if req.MinEpoch > ep {
			ep = req.MinEpoch
		}
		if ep == 0 {
			ep = 1
		}
		expMS := nowMS + ttlMS
		if holderURL == "" {
			holderURL = cur.HolderURL
		}
		if _, err := tx.Exec(
			`UPDATE ha_leases SET holder_url=?, epoch=?, ttl_ms=?, expires_at_ms=?, updated_at_ms=? WHERE ha_group=?`,
			holderURL, int64(ep), ttlMS, expMS, nowMS, group,
		); err != nil {
			return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
		}
		if err := tx.Commit(); err != nil {
			return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
		}
		return http.StatusOK, witnessLeaseResponse{
			OK:          true,
			HAGroup:     group,
			HolderID:    holder,
			Epoch:       ep,
			TTLMS:       ttlMS,
			ExpiresInMS: ttlMS,
		}
	}

	// Different holder attempting to take over.
	if graceRemMS > 0 {
		retryMS := graceRemMS
		if rem := cur.ExpiresAtMS - nowMS; rem > retryMS {
			retryMS = rem
		}
		return http.StatusConflict, witnessLeaseResponse{
			OK:           false,
			Error:        "boot_grace_active",
			HAGroup:      group,
			HolderID:     cur.HolderID,
			HolderURL:    cur.HolderURL,
			Epoch:        cur.Epoch,
			RetryAfterMS: retryMS,
		}
	}
	if nowMS < cur.ExpiresAtMS {
		return http.StatusConflict, witnessLeaseResponse{
			OK:           false,
			Error:        "lease_held",
			HAGroup:      group,
			HolderID:     cur.HolderID,
			HolderURL:    cur.HolderURL,
			Epoch:        cur.Epoch,
			RetryAfterMS: cur.ExpiresAtMS - nowMS,
		}
	}

	// Prior lease has expired: atomically advance epoch and grant to new holder.
	ep := cur.Epoch + 1
	if req.MinEpoch > ep {
		ep = req.MinEpoch
	}
	expMS := nowMS + ttlMS
	if _, err := tx.Exec(
		`UPDATE ha_leases SET holder_id=?, holder_url=?, epoch=?, ttl_ms=?, expires_at_ms=?, updated_at_ms=? WHERE ha_group=?`,
		holder, holderURL, int64(ep), ttlMS, expMS, nowMS, group,
	); err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	if err := tx.Commit(); err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	return http.StatusOK, witnessLeaseResponse{
		OK:          true,
		HAGroup:     group,
		HolderID:    holder,
		Epoch:       ep,
		TTLMS:       ttlMS,
		ExpiresInMS: ttlMS,
	}
}

func (ws *witnessService) Renew(req witnessRenewRequest) (int, witnessLeaseResponse) {
	group := strings.TrimSpace(req.HAGroup)
	holder := strings.TrimSpace(req.HolderID)
	if group == "" || holder == "" || req.Epoch == 0 {
		return http.StatusBadRequest, witnessLeaseResponse{OK: false, Error: "ha_group, holder_id, and epoch are required"}
	}
	ttlMS, err := normalizeWitnessTTL(req.TTLMS)
	if err != nil {
		return http.StatusBadRequest, witnessLeaseResponse{OK: false, Error: err.Error()}
	}

	ws.txMu.Lock()
	defer ws.txMu.Unlock()

	nowMS := ws.now().UnixMilli()
	tx, err := beginWriteTx(ws.db)
	if err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	defer tx.Rollback()

	cur, exists, err := queryWitnessLeaseTx(tx, group)
	if err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	if !exists || cur.HolderID != holder || cur.Epoch != req.Epoch || nowMS >= cur.ExpiresAtMS {
		return http.StatusConflict, witnessLeaseResponse{
			OK:           false,
			Error:        "epoch_mismatch_or_expired",
			HAGroup:      group,
			HolderID:     cur.HolderID,
			CurrentEpoch: cur.Epoch,
		}
	}

	expMS := nowMS + ttlMS
	if _, err := tx.Exec(
		`UPDATE ha_leases SET ttl_ms=?, expires_at_ms=?, updated_at_ms=? WHERE ha_group=?`,
		ttlMS, expMS, nowMS, group,
	); err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	if err := tx.Commit(); err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	return http.StatusOK, witnessLeaseResponse{
		OK:          true,
		HAGroup:     group,
		HolderID:    holder,
		Epoch:       cur.Epoch,
		TTLMS:       ttlMS,
		ExpiresInMS: ttlMS,
	}
}

func (ws *witnessService) Release(req witnessReleaseRequest) (int, witnessLeaseResponse) {
	group := strings.TrimSpace(req.HAGroup)
	holder := strings.TrimSpace(req.HolderID)
	if group == "" || holder == "" || req.Epoch == 0 {
		return http.StatusBadRequest, witnessLeaseResponse{OK: false, Error: "ha_group, holder_id, and epoch are required"}
	}

	ws.txMu.Lock()
	defer ws.txMu.Unlock()

	nowMS := ws.now().UnixMilli()
	tx, err := beginWriteTx(ws.db)
	if err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	defer tx.Rollback()

	cur, exists, err := queryWitnessLeaseTx(tx, group)
	if err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	if !exists || cur.HolderID != holder || cur.Epoch != req.Epoch {
		return http.StatusConflict, witnessLeaseResponse{
			OK:           false,
			Error:        "epoch_mismatch_or_not_holder",
			HAGroup:      group,
			HolderID:     cur.HolderID,
			CurrentEpoch: cur.Epoch,
		}
	}

	// Set expires_at_ms = 0 while preserving epoch monotonically.
	if _, err := tx.Exec(
		`UPDATE ha_leases SET expires_at_ms=0, updated_at_ms=? WHERE ha_group=?`,
		nowMS, group,
	); err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	if err := tx.Commit(); err != nil {
		return http.StatusInternalServerError, witnessLeaseResponse{OK: false, Error: err.Error()}
	}
	return http.StatusOK, witnessLeaseResponse{
		OK:       true,
		Released: true,
		HAGroup:  group,
		Epoch:    cur.Epoch,
	}
}

func (ws *witnessService) Status(group string) (int, witnessStatusResponse) {
	group = strings.TrimSpace(group)
	if group == "" {
		return http.StatusBadRequest, witnessStatusResponse{OK: false}
	}
	ws.txMu.Lock()
	defer ws.txMu.Unlock()

	nowMS := ws.now().UnixMilli()
	var (
		holder    string
		holderURL string
		ep        int64
		expMS     int64
	)
	err := ws.db.QueryRow(
		`SELECT holder_id, holder_url, epoch, expires_at_ms FROM ha_leases WHERE ha_group=?`,
		group,
	).Scan(&holder, &holderURL, &ep, &expMS)
	if errors.Is(err, sql.ErrNoRows) {
		return http.StatusOK, witnessStatusResponse{
			OK:      true,
			Exists:  false,
			HAGroup: group,
			Expired: true,
		}
	}
	if err != nil {
		return http.StatusInternalServerError, witnessStatusResponse{OK: false, HAGroup: group}
	}
	rem := expMS - nowMS
	if rem < 0 {
		rem = 0
	}
	var epoch uint64
	if ep > 0 {
		epoch = uint64(ep)
	}
	return http.StatusOK, witnessStatusResponse{
		OK:          true,
		Exists:      true,
		HAGroup:     group,
		HolderID:    holder,
		HolderURL:   holderURL,
		Epoch:       epoch,
		Expired:     rem == 0,
		RemainingMS: rem,
	}
}

func (ws *witnessService) handleAcquire(w http.ResponseWriter, r *http.Request) {
	var req witnessAcquireRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, witnessMaxBodyBytes)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
		return
	}
	code, resp := ws.Acquire(req)
	writeJSON(w, code, resp)
}

func (ws *witnessService) handleRenew(w http.ResponseWriter, r *http.Request) {
	var req witnessRenewRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, witnessMaxBodyBytes)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
		return
	}
	code, resp := ws.Renew(req)
	writeJSON(w, code, resp)
}

func (ws *witnessService) handleRelease(w http.ResponseWriter, r *http.Request) {
	var req witnessReleaseRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, witnessMaxBodyBytes)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
		return
	}
	code, resp := ws.Release(req)
	writeJSON(w, code, resp)
}

func (ws *witnessService) handleStatus(w http.ResponseWriter, r *http.Request) {
	group := strings.TrimSpace(r.URL.Query().Get("group"))
	if group == "" {
		group = strings.TrimSpace(r.URL.Query().Get("ha_group"))
	}
	if group == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "group query parameter is required"})
		return
	}
	code, resp := ws.Status(group)
	writeJSON(w, code, resp)
}

func runWitness(args []string) {
	fs := flag.NewFlagSet("witness", flag.ExitOnError)
	addr := fs.String("addr", envOr("COLLIE_WITNESS_ADDR", ":7799"), "listen address")
	dbPath := fs.String("db", envOr("COLLIE_WITNESS_DB", filepath.Join(collieDir(), "witness.db")), "SQLite lease database path")
	tokenFile := fs.String("token-file", os.Getenv("COLLIE_WITNESS_TOKEN_FILE"), "file containing Bearer token for witness API auth (optional)")
	bootGrace := fs.Duration("boot-grace", 15*time.Second, "startup grace window rejecting takeover by new holders")
	exitWithParent := fs.Bool("exit-with-parent", envTruthy(os.Getenv(collieExitWithParentEnv)), "shut down automatically when the parent process exits")
	parentPID := fs.Int("parent-pid", envInt(collieParentPIDEnv, 0), "shut down automatically when this parent PID exits")
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: collie witness [--addr :7799] [--db ~/.collie/witness.db] [--token-file PATH] [--boot-grace 15s]\n\n")
		fs.PrintDefaults()
	}
	fs.Parse(args)

	var tok string
	if p := strings.TrimSpace(*tokenFile); p != "" {
		raw, err := os.ReadFile(p)
		if err != nil {
			log.Fatalf("witness: read token-file %s: %v", p, err)
		}
		tok = strings.TrimSpace(string(raw))
		if tok == "" {
			log.Fatalf("witness: token-file %s is empty", p)
		}
	}

	db, err := openWitnessDB(*dbPath)
	if err != nil {
		log.Fatalf("witness: open db %s: %v", *dbPath, err)
	}
	defer db.Close()

	ws := newWitnessService(db, tok, *bootGrace, time.Now)
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("witness: listen %s: %v", *addr, err)
	}
	log.Printf("collie witness listening on %s (db=%s, boot_grace=%s, auth=%v)", ln.Addr().String(), *dbPath, *bootGrace, tok != "")

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(sigCtx)
	defer cancel()
	watchPID := *parentPID
	if watchPID <= 0 && *exitWithParent {
		if ppid := os.Getppid(); ppid > 1 {
			watchPID = ppid
		}
	}
	if watchPID > 1 {
		go watchParentPID(ctx, watchPID, cancel)
	}

	hs := &http.Server{Handler: ws.Routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sc, c := context.WithTimeout(context.Background(), 3*time.Second)
		defer c()
		_ = hs.Shutdown(sc)
	}()
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("witness: serve: %v", err)
	}
}
