package collie

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func envDuration(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}

func envUint64(key string, def uint64) uint64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

const (
	haDefaultLeaseTTL      = 15 * time.Second
	haMinLeaseTTL          = 6 * time.Second
	haMaxLeaseTTL          = 120 * time.Second
	haDefaultLeaseRenew    = 5 * time.Second
	haDefaultSafetyMargin  = 2 * time.Second
	haDefaultWatchdogTick  = 500 * time.Millisecond
	haDefaultBootGraceWait = 20 * time.Second
	haEpochKVKey           = "ha_epoch"
)

// ---------------------------------------------------------------- DB-level HA write fence registry

var (
	dbHAFenceCount atomic.Int32
	dbHAFenceMap   sync.Map // *sql.DB -> *haController
)

func registerDBHAFence(db *sql.DB, ctrl *haController) {
	if db == nil || ctrl == nil {
		return
	}
	if _, loaded := dbHAFenceMap.Swap(db, ctrl); !loaded {
		dbHAFenceCount.Add(1)
	}
}

func unregisterDBHAFence(db *sql.DB) {
	if db == nil {
		return
	}
	if _, loaded := dbHAFenceMap.LoadAndDelete(db); loaded {
		dbHAFenceCount.Add(-1)
	}
}

// assertDBHAWritable enforces HA writability at the SQLite boundary for
// direct-write transactions (withSQLiteWrite, Auth.saveLocked, memory import,
// timer_claims). In standalone mode (dbHAFenceCount == 0), this is a single
// atomic load with zero map lookups.
func assertDBHAWritable(db *sql.DB) error {
	if db == nil || dbHAFenceCount.Load() == 0 {
		return nil
	}
	v, ok := dbHAFenceMap.Load(db)
	if !ok {
		return nil
	}
	ctrl, _ := v.(*haController)
	return ctrl.AssertWritable()
}

// ---------------------------------------------------------------- HA serve config & persistence

type haServeConfig struct {
	Role            string // "off" | "auto" | "active" | "standby"
	Group           string
	InstanceID      string
	LeaseURL        string
	LeaseToken      string
	LeaseTokenFile  string
	LeaseTTL        time.Duration
	LeaseRenew      time.Duration
	PeerURLs        []string
	PeerAuthToken   string // Hub owner token used to probe peers in Mode B
	SelfURL         string // advertised holder_url for Witness
	MinEpoch        uint64
	ExitOnFenceLoss bool
}

func parseHAPeerURLs(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		u := normalizeBaseURL(part)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

func (cfg *haServeConfig) normalizedRole() string {
	r := strings.ToLower(strings.TrimSpace(cfg.Role))
	if r == "" {
		return "off"
	}
	return r
}

func (cfg *haServeConfig) enabled() bool {
	return cfg.normalizedRole() != "off"
}

func (cfg *haServeConfig) mode() string {
	if !cfg.enabled() {
		return "off"
	}
	if strings.TrimSpace(cfg.LeaseURL) != "" {
		return "witness"
	}
	return "pragmatic"
}

func (cfg *haServeConfig) validate() error {
	role := cfg.normalizedRole()
	switch role {
	case "off":
		return nil
	case "auto", "active", "standby":
	default:
		return fmt.Errorf("invalid --ha-role %q (want off, auto, active, or standby)", cfg.Role)
	}
	cfg.Role = role
	cfg.Group = strings.TrimSpace(cfg.Group)
	if cfg.Group == "" {
		return errors.New("--ha-group is required when --ha-role is not off")
	}
	cfg.LeaseURL = normalizeBaseURL(cfg.LeaseURL)
	if cfg.LeaseTTL == 0 {
		cfg.LeaseTTL = haDefaultLeaseTTL
	}
	if cfg.LeaseTTL < haMinLeaseTTL || cfg.LeaseTTL > haMaxLeaseTTL {
		return fmt.Errorf("--ha-lease-ttl must be between %s and %s (got %s)", haMinLeaseTTL, haMaxLeaseTTL, cfg.LeaseTTL)
	}
	if cfg.LeaseRenew == 0 {
		cfg.LeaseRenew = min(haDefaultLeaseRenew, cfg.LeaseTTL/3)
	}
	if cfg.LeaseRenew <= 0 || cfg.LeaseRenew > cfg.LeaseTTL/3 {
		return fmt.Errorf("--ha-lease-renew (%s) must be > 0 and <= --ha-lease-ttl/3 (%s)", cfg.LeaseRenew, cfg.LeaseTTL/3)
	}
	if p := strings.TrimSpace(cfg.LeaseTokenFile); p != "" && cfg.LeaseToken == "" {
		raw, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("read --ha-lease-token-file %s: %w", p, err)
		}
		cfg.LeaseToken = strings.TrimSpace(string(raw))
		if cfg.LeaseToken == "" {
			return fmt.Errorf("--ha-lease-token-file %s is empty", p)
		}
	}
	return nil
}

func haSafetyMargin(ttl time.Duration) time.Duration {
	m := haDefaultSafetyMargin
	if q := ttl / 4; q < m {
		m = q
	}
	if m < 250*time.Millisecond {
		m = 250 * time.Millisecond
	}
	return m
}

func loadOrCreateHAInstanceID(dir, explicit, host string) (string, error) {
	if id := strings.TrimSpace(explicit); id != "" {
		return id, nil
	}
	path := filepath.Join(dir, "ha-instance-id")
	if b, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(b)); id != "" {
			return id, nil
		}
	}
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	prefix := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), ".local"))
	var clean strings.Builder
	for _, r := range prefix {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			clean.WriteRune(r)
		}
		if clean.Len() >= 16 {
			break
		}
	}
	h := strings.Trim(clean.String(), "-")
	if h == "" {
		h = "hub"
	}
	id := fmt.Sprintf("hub-%s-%s", h, hex.EncodeToString(rnd[:]))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := writeFileAtomic(path, []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// standbyDBSnapshot holds strictly read-only metadata read from an existing
// herd.db without creating or mutating the database file (used before standby
// startup and epoch floor lookup).
type standbyDBSnapshot struct {
	HubID    string
	HubName  string
	Epoch    uint64
	EntrySeq int64
	Devices  []*Device
}

func readStandbyDBSnapshot(dir string) standbyDBSnapshot {
	dbPath := filepath.Join(dir, "herd.db")
	if _, err := os.Stat(dbPath); err != nil {
		return standbyDBSnapshot{}
	}
	dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(2000)&_pragma=query_only(1)", dbPath)
	db, err := openGuardedSQLiteDB(dsn)
	if err != nil {
		return standbyDBSnapshot{}
	}
	defer db.Close()

	var snap standbyDBSnapshot
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k='hub_id'`).Scan(&raw) == nil {
		snap.HubID = strings.TrimSpace(raw)
	}
	if db.QueryRow(`SELECT v FROM kv WHERE k='peer_hub_name'`).Scan(&raw) == nil {
		snap.HubName = strings.TrimSpace(raw)
	}
	if db.QueryRow(`SELECT v FROM kv WHERE k=?`, haEpochKVKey).Scan(&raw) == nil {
		if ep, perr := strconv.ParseUint(strings.TrimSpace(raw), 10, 64); perr == nil {
			snap.Epoch = ep
		}
	}
	if db.QueryRow(`SELECT v FROM kv WHERE k='seq'`).Scan(&raw) == nil {
		if n, perr := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); perr == nil && n > snap.EntrySeq {
			snap.EntrySeq = n
		}
	}
	var maxN int64
	if db.QueryRow(`SELECT COALESCE(MAX(n), 0) FROM entries`).Scan(&maxN) == nil && maxN > snap.EntrySeq {
		snap.EntrySeq = maxN
	}
	if db.QueryRow(`SELECT v FROM kv WHERE k='devices'`).Scan(&raw) == nil && strings.TrimSpace(raw) != "" {
		var list []*Device
		if json.Unmarshal([]byte(raw), &list) == nil {
			snap.Devices = list
		}
	}
	return snap
}

func newReadOnlyStandbyAuth(master string, devices []*Device) *Auth {
	a := &Auth{
		db:      nil, // strictly read-only: never writes to herd.db
		master:  master,
		devices: map[string]*Device{},
		codes:   map[string]pairCode{},
	}
	for _, d := range devices {
		if d == nil || d.Hash == "" {
			continue
		}
		cp := *d
		a.devices[cp.Hash] = &cp
	}
	return a
}

// persistHAEpoch records a monotonic epoch floor in kv["ha_epoch"] on an
// active Hub so restarts never regress below a previously held epoch.
func persistHAEpoch(db *sql.DB, epoch uint64) error {
	if db == nil || epoch == 0 {
		return nil
	}
	if err := assertDBHAWritable(db); err != nil {
		return err
	}
	_, err := db.Exec(
		`INSERT INTO kv(k,v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v = CASE WHEN CAST(v AS INTEGER) < CAST(excluded.v AS INTEGER) THEN excluded.v ELSE v END`,
		haEpochKVKey, strconv.FormatUint(epoch, 10),
	)
	return err
}

// ---------------------------------------------------------------- Timer Claims (failover dedup)

type timerClaimKey struct {
	timerID      string
	scheduledUTC string
}

// claimTimerSlot durably claims (timer_id, scheduled_utc) in timer_claims
// before firing a timer trigger or check_cmd. Returns true iff this hub won
// the claim (rows affected == 1).
func claimTimerSlot(ctx context.Context, db *sql.DB, timerID string, scheduled time.Time, epoch uint64) (bool, error) {
	if db == nil || strings.TrimSpace(timerID) == "" || scheduled.IsZero() {
		return true, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	schedStr := scheduled.UTC().Format(time.RFC3339Nano)
	var claimed bool
	_, err := withSQLiteWrite(ctx, db, humanWriteTimeout, func(tx sqlExecer) (bool, error) {
		res, err := tx.Exec(
			`INSERT OR IGNORE INTO timer_claims(timer_id, scheduled_utc, epoch) VALUES(?, ?, ?)`,
			timerID, schedStr, int64(epoch),
		)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return false, err
		}
		claimed = n == 1
		return claimed, nil
	})
	if err != nil {
		return false, err
	}
	return claimed, nil
}

// ---------------------------------------------------------------- HA Lease Fence Controller

type haFence struct {
	cfg    haServeConfig
	ctrl   *haController
	client *http.Client

	// Injectable clocks and intervals for deterministic unit tests.
	nowMono            func() time.Time
	nowWall            func() time.Time
	sleep              func(context.Context, time.Duration) bool
	watchdogInterval   time.Duration
	bootGraceWaitLimit time.Duration

	leaseMu      sync.RWMutex
	monoDeadline time.Time
	wallDeadline time.Time

	tripOnce    sync.Once
	leaseCancel context.CancelFunc
	onTripFn    func(reason string)
	released    atomic.Bool
}

func newHAFence(cfg haServeConfig, client *http.Client) *haFence {
	if client == nil {
		client = newHubHTTPClient(min(cfg.LeaseTTL/2, 5*time.Second))
	}
	ctrl := &haController{
		role:       haRoleStandby,
		mode:       cfg.mode(),
		group:      cfg.Group,
		instanceID: cfg.InstanceID,
	}
	ctrl.ready.Store(false)
	ctrl.writable.Store(false)

	f := &haFence{
		cfg:                cfg,
		ctrl:               ctrl,
		client:             client,
		nowMono:            time.Now,
		nowWall:            func() time.Time { return time.Now().UTC().Round(0) },
		watchdogInterval:   haDefaultWatchdogTick,
		bootGraceWaitLimit: haDefaultBootGraceWait,
	}
	f.sleep = func(ctx context.Context, d time.Duration) bool {
		if d <= 0 {
			return ctx.Err() == nil
		}
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}
	ctrl.leaseValidFn = f.isLeaseValidNow
	return f
}

func (f *haFence) Controller() *haController {
	if f == nil {
		return nil
	}
	return f.ctrl
}

func (f *haFence) isLeaseValidNow() bool {
	if f == nil || f.ctrl == nil {
		return true
	}
	if f.ctrl.fenced.Load() {
		return false
	}
	if f.cfg.mode() != "witness" {
		return true
	}
	f.leaseMu.RLock()
	mDead := f.monoDeadline
	wDead := f.wallDeadline
	f.leaseMu.RUnlock()
	if mDead.IsZero() || wDead.IsZero() {
		return false
	}
	if f.nowMono().After(mDead) {
		return false
	}
	if f.nowWall().After(wDead) {
		return false
	}
	return true
}

func (f *haFence) witnessDo(ctx context.Context, path string, reqBody any, respOut any) (int, error) {
	b, err := json.Marshal(reqBody)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, normalizeBaseURL(f.cfg.LeaseURL)+path, bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if f.cfg.LeaseToken != "" {
		req.Header.Set("Authorization", "Bearer "+f.cfg.LeaseToken)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return resp.StatusCode, err
	}
	if respOut != nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, respOut)
	}
	return resp.StatusCode, nil
}

func (f *haFence) tryAcceptLeaseWindow(monoStart, wallStart time.Time, ttl time.Duration, epoch uint64) bool {
	margin := haSafetyMargin(ttl)
	window := ttl - margin
	mDead := monoStart.Add(window)
	wDead := wallStart.Add(window)
	// Reject late acquire/renew responses whose RTT already exceeded ttl - safetyMargin.
	if f.nowMono().After(mDead) || f.nowWall().After(wDead) {
		return false
	}
	f.leaseMu.Lock()
	f.monoDeadline = mDead
	f.wallDeadline = wDead
	f.leaseMu.Unlock()

	f.ctrl.mu.Lock()
	f.ctrl.leaseUntil = wallStart.Add(ttl)
	f.ctrl.leaseHolder = f.cfg.InstanceID
	f.ctrl.leaseHolderURL = f.cfg.SelfURL
	f.ctrl.mu.Unlock()
	if epoch > 0 {
		f.ctrl.epoch.Store(epoch)
	}
	return true
}

func (f *haFence) enterStandby(reason, holder, holderURL string, observedEpoch uint64) {
	f.ctrl.ready.Store(false)
	f.ctrl.writable.Store(false)
	f.ctrl.fenced.Store(true)
	if observedEpoch > f.ctrl.epoch.Load() {
		f.ctrl.epoch.Store(observedEpoch)
	}
	f.ctrl.mu.Lock()
	f.ctrl.role = haRoleStandby
	f.ctrl.fencedReason = reason
	if holder != "" {
		f.ctrl.leaseHolder = holder
	}
	if holderURL != "" {
		f.ctrl.leaseHolderURL = holderURL
	}
	f.ctrl.mu.Unlock()
}

func (f *haFence) enterActive(epoch uint64) {
	f.ctrl.fenced.Store(false)
	f.ctrl.epoch.Store(epoch)
	f.ctrl.mu.Lock()
	f.ctrl.role = haRoleActive
	f.ctrl.preDrainRole = haRoleActive
	f.ctrl.fencedReason = ""
	f.ctrl.leaseHolder = f.cfg.InstanceID
	f.ctrl.leaseHolderURL = f.cfg.SelfURL
	f.ctrl.mu.Unlock()
	f.ctrl.ready.Store(true)
	f.ctrl.writable.Store(true)
}

// Bootstrap determines the Hub's startup HA role BEFORE newSuper is invoked.
// Returns active=true iff this Hub is authorized to open herd.db read-write
// and run Super.Run; returns active=false when fenced into read-only standby.
func (f *haFence) Bootstrap(ctx context.Context, persistedEpoch uint64) (bool, error) {
	if f == nil || !f.cfg.enabled() {
		return true, nil
	}
	floor := f.cfg.MinEpoch
	if persistedEpoch > floor {
		floor = persistedEpoch
	}
	if f.cfg.Role == "standby" {
		f.enterStandby("configured_standby", "", "", floor)
		return false, nil
	}
	if f.cfg.mode() == "witness" {
		return f.bootstrapWitness(ctx, floor)
	}
	return f.bootstrapPragmatic(ctx, floor)
}

func (f *haFence) bootstrapWitness(ctx context.Context, minEpoch uint64) (bool, error) {
	ttl := f.cfg.LeaseTTL
	ttlMS := ttl.Milliseconds()
	waitLimit := f.bootGraceWaitLimit
	if waitLimit <= 0 {
		waitLimit = haDefaultBootGraceWait
	}
	graceDeadline := f.nowMono().Add(waitLimit)

	for {
		monoStart := f.nowMono()
		wallStart := f.nowWall()
		var out witnessLeaseResponse
		code, err := f.witnessDo(ctx, "/v1/lease/acquire", witnessAcquireRequest{
			HAGroup:   f.cfg.Group,
			HolderID:  f.cfg.InstanceID,
			HolderURL: f.cfg.SelfURL,
			TTLMS:     ttlMS,
			MinEpoch:  minEpoch,
		}, &out)
		if err != nil {
			f.enterStandby("witness_unreachable: "+err.Error(), "", "", minEpoch)
			return false, nil
		}
		if code == http.StatusOK && out.OK {
			effTTL := ttl
			if out.TTLMS > 0 {
				effTTL = time.Duration(out.TTLMS) * time.Millisecond
			}
			if !f.tryAcceptLeaseWindow(monoStart, wallStart, effTTL, out.Epoch) {
				f.enterStandby("lease_acquire_late_response", "", "", out.Epoch)
				return false, nil
			}
			f.enterActive(out.Epoch)
			return true, nil
		}
		if code == http.StatusConflict && out.Error == "boot_grace_active" {
			if f.nowMono().After(graceDeadline) || ctx.Err() != nil {
				f.enterStandby("witness_boot_grace_timeout", out.HolderID, out.HolderURL, max(minEpoch, out.Epoch))
				return false, nil
			}
			wait := time.Duration(out.RetryAfterMS)*time.Millisecond + 100*time.Millisecond
			if wait < 100*time.Millisecond {
				wait = 200 * time.Millisecond
			}
			if wait > time.Second {
				wait = time.Second
			}
			if !f.sleep(ctx, wait) {
				f.enterStandby("context_canceled", out.HolderID, out.HolderURL, max(minEpoch, out.Epoch))
				return false, nil
			}
			continue
		}
		reason := out.Error
		if reason == "" {
			reason = fmt.Sprintf("witness_http_%d", code)
		}
		f.enterStandby(reason, out.HolderID, out.HolderURL, max(minEpoch, out.Epoch))
		return false, nil
	}
}

type peerReadyProbe struct {
	URL   string
	Ready nodeReadyResponse
	OK    bool
}

func (f *haFence) probePeers(ctx context.Context) []peerReadyProbe {
	peers := f.cfg.PeerURLs
	if len(peers) == 0 {
		return nil
	}
	results := make([]peerReadyProbe, len(peers))
	var wg sync.WaitGroup
	for i, peerURL := range peers {
		wg.Add(1)
		go func(idx int, rawURL string) {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			status, ready, err := fetchNodeReady(pctx, f.client, rawURL, f.cfg.PeerAuthToken)
			if err == nil && status == http.StatusOK && ready.OK {
				results[idx] = peerReadyProbe{URL: rawURL, Ready: ready, OK: true}
			}
		}(i, peerURL)
	}
	wg.Wait()
	return results
}

func (f *haFence) bootstrapPragmatic(ctx context.Context, floor uint64) (bool, error) {
	localEpoch := floor
	if localEpoch == 0 {
		localEpoch = 1
	}
	probes := f.probePeers(ctx)
	for _, p := range probes {
		if !p.OK {
			continue
		}
		if f.cfg.Group != "" && p.Ready.HAGroup != "" && p.Ready.HAGroup != f.cfg.Group {
			continue
		}
		if p.Ready.Epoch > localEpoch || (p.Ready.Role == "active" && p.Ready.Ready && p.Ready.Epoch >= localEpoch) {
			log.Printf("ha(pragmatic): stepping down to standby; peer %s holds epoch=%d (local=%d, role=%s)",
				p.URL, p.Ready.Epoch, localEpoch, p.Ready.Role)
			f.enterStandby("peer_higher_epoch", p.Ready.HubName, p.URL, p.Ready.Epoch)
			return false, nil
		}
	}
	f.enterActive(localEpoch)
	return true, nil
}

// Start launches the background lease renewal + monotonic/wall watchdog (Mode A)
// or peer epoch monitor (Mode B). Returns a term-scoped leaseCtx that is
// canceled the instant the fence trips.
func (f *haFence) Start(parentCtx context.Context, onTrip func(reason string)) (context.Context, func()) {
	leaseCtx, leaseCancel := context.WithCancel(parentCtx)
	f.leaseMu.Lock()
	f.leaseCancel = leaseCancel
	f.onTripFn = onTrip
	f.leaseMu.Unlock()

	if f.cfg.mode() == "witness" {
		f.ctrl.mu.Lock()
		f.ctrl.leaseValidFn = f.isLeaseValidNow
		f.ctrl.mu.Unlock()
	}

	stopCh := make(chan struct{})
	var wg sync.WaitGroup

	switch f.cfg.mode() {
	case "witness":
		wg.Add(2)
		go func() {
			defer wg.Done()
			f.runWitnessWatchdog(leaseCtx, stopCh)
		}()
		go func() {
			defer wg.Done()
			f.runWitnessRenewer(leaseCtx, stopCh)
		}()
	case "pragmatic":
		if len(f.cfg.PeerURLs) > 0 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				f.runPragmaticPeerWatch(leaseCtx, stopCh)
			}()
		}
	}

	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			close(stopCh)
			leaseCancel()
			wg.Wait()
		})
	}
	return leaseCtx, stop
}

func (f *haFence) tripFence(reason string) {
	f.tripOnce.Do(func() {
		log.Printf("ha: FENCE TRIPPED (reason=%s, group=%s, instance=%s, epoch=%d); stopping writes and external channels",
			reason, f.cfg.Group, f.cfg.InstanceID, f.ctrl.Epoch())
		f.enterStandby(reason, "", "", f.ctrl.Epoch())
		f.leaseMu.RLock()
		cancel := f.leaseCancel
		cb := f.onTripFn
		f.leaseMu.RUnlock()
		if cancel != nil {
			cancel()
		}
		if cb != nil {
			cb(reason)
		}
	})
}

func (f *haFence) runWitnessWatchdog(ctx context.Context, stopCh <-chan struct{}) {
	tick := f.watchdogInterval
	if tick <= 0 {
		tick = haDefaultWatchdogTick
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stopCh:
			return
		case <-t.C:
			if !f.isLeaseValidNow() {
				f.tripFence("lease_expired")
				return
			}
		}
	}
}

// RenewOnce performs a single Witness lease renewal with dual-clock late-reply
// protection. Exported within package for direct deterministic unit tests.
func (f *haFence) RenewOnce(ctx context.Context) error {
	if !f.isLeaseValidNow() {
		f.tripFence("lease_expired")
		return errHALeaseLost
	}
	monoStart := f.nowMono()
	wallStart := f.nowWall()
	ttl := f.cfg.LeaseTTL
	ep := f.ctrl.Epoch()
	var out witnessLeaseResponse
	code, err := f.witnessDo(ctx, "/v1/lease/renew", witnessRenewRequest{
		HAGroup:  f.cfg.Group,
		HolderID: f.cfg.InstanceID,
		Epoch:    ep,
		TTLMS:    ttl.Milliseconds(),
	}, &out)
	if err != nil {
		if !f.isLeaseValidNow() {
			f.tripFence("lease_renew_failed_expired")
			return errHALeaseLost
		}
		return err
	}
	if code == http.StatusConflict {
		f.enterStandby("witness_rejected_renew", out.HolderID, "", max(ep, out.CurrentEpoch))
		f.tripFence("witness_rejected_renew")
		return errHALeaseLost
	}
	if code != http.StatusOK || !out.OK {
		if !f.isLeaseValidNow() {
			f.tripFence("lease_renew_http_error")
			return errHALeaseLost
		}
		return fmt.Errorf("witness renew returned HTTP %d: %s", code, out.Error)
	}
	effTTL := ttl
	if out.TTLMS > 0 {
		effTTL = time.Duration(out.TTLMS) * time.Millisecond
	}
	if !f.tryAcceptLeaseWindow(monoStart, wallStart, effTTL, out.Epoch) {
		f.tripFence("lease_renew_late_response")
		return errHALeaseLost
	}
	return nil
}

func (f *haFence) runWitnessRenewer(ctx context.Context, stopCh <-chan struct{}) {
	interval := f.cfg.LeaseRenew
	if interval <= 0 {
		interval = haDefaultLeaseRenew
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stopCh:
			return
		case <-t.C:
			rctx, cancel := context.WithTimeout(ctx, min(interval, 4*time.Second))
			err := f.RenewOnce(rctx)
			cancel()
			if errors.Is(err, errHALeaseLost) {
				return
			}
			if err != nil {
				log.Printf("ha: witness renew transient error: %v", err)
			}
		}
	}
}

func (f *haFence) runPragmaticPeerWatch(ctx context.Context, stopCh <-chan struct{}) {
	interval := f.cfg.LeaseRenew
	if interval <= 0 {
		interval = haDefaultLeaseRenew
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stopCh:
			return
		case <-t.C:
			localEp := f.ctrl.Epoch()
			for _, p := range f.probePeers(ctx) {
				if !p.OK {
					continue
				}
				if f.cfg.Group != "" && p.Ready.HAGroup != "" && p.Ready.HAGroup != f.cfg.Group {
					continue
				}
				if p.Ready.Epoch > localEp {
					f.enterStandby("peer_higher_epoch", p.Ready.HubName, p.URL, p.Ready.Epoch)
					f.tripFence("peer_higher_epoch")
					return
				}
			}
		}
	}
}

// Release voluntarily releases the Witness lease during a planned switchover
// or clean shutdown after drain, preserving monotonic epoch on Witness.
func (f *haFence) Release(ctx context.Context) error {
	if f == nil || f.cfg.mode() != "witness" || f.ctrl.fenced.Load() {
		return nil
	}
	if !f.released.CompareAndSwap(false, true) {
		return nil
	}
	ep := f.ctrl.Epoch()
	f.ctrl.ready.Store(false)
	f.ctrl.writable.Store(false)
	f.ctrl.fenced.Store(true)
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
	}
	var out witnessLeaseResponse
	code, err := f.witnessDo(ctx, "/v1/lease/release", witnessReleaseRequest{
		HAGroup:  f.cfg.Group,
		HolderID: f.cfg.InstanceID,
		Epoch:    ep,
	}, &out)
	if err != nil {
		return err
	}
	if code != http.StatusOK && code != http.StatusConflict {
		return fmt.Errorf("witness release returned HTTP %d: %s", code, out.Error)
	}
	return nil
}

// ---------------------------------------------------------------- Restricted Standby HTTP Router

// StandbyRoutes serves only read-only HA/version endpoints and rejects all
// mutating calls and node tunnels when the Hub boots into fenced standby mode
// (without initializing Super or touching herd.db).
func (s *Server) StandbyRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/node/ready", s.nodeReady)
	mux.HandleFunc("GET /api/ha/status", s.haStatus)
	mux.HandleFunc("POST /api/ha/drain", s.haDrain)
	mux.HandleFunc("POST /api/ha/resume", s.haResume)
	mux.HandleFunc("GET /api/node/connect", s.nodeConnect)
	mux.Handle("GET /api/version", s.auth(http.HandlerFunc(s.getVersion)))
	for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		mux.Handle(m+" /api/", s.auth(http.NotFoundHandler()))
	}
	return securityHeaders(cors(apiGzip(s.haWriteGate(mux))))
}
