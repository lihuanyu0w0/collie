package collie

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeDualClock struct {
	mu   sync.Mutex
	mono time.Time
	wall time.Time
}

func newFakeDualClock(start time.Time) *fakeDualClock {
	s := start.UTC()
	return &fakeDualClock{mono: s, wall: s}
}

func (c *fakeDualClock) Mono() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mono
}

func (c *fakeDualClock) Wall() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.wall
}

func (c *fakeDualClock) AdvanceBoth(d time.Duration) {
	c.mu.Lock()
	c.mono = c.mono.Add(d)
	c.wall = c.wall.Add(d)
	c.mu.Unlock()
}

func (c *fakeDualClock) AdvanceMono(d time.Duration) {
	c.mu.Lock()
	c.mono = c.mono.Add(d)
	c.mu.Unlock()
}

func (c *fakeDualClock) AdvanceWall(d time.Duration) {
	c.mu.Lock()
	c.wall = c.wall.Add(d)
	c.mu.Unlock()
}

func TestHAFenceConfigValidationAndInstanceIDPersistence(t *testing.T) {
	off := haServeConfig{Role: "off"}
	if err := off.validate(); err != nil {
		t.Fatalf("off role should validate: %v", err)
	}
	if off.enabled() || off.mode() != "off" {
		t.Fatalf("off role enabled=%v mode=%q", off.enabled(), off.mode())
	}

	missingGroup := haServeConfig{Role: "auto"}
	if err := missingGroup.validate(); err == nil {
		t.Fatal("expected error when --ha-group missing")
	}

	badTTL := haServeConfig{Role: "auto", Group: "g1", LeaseTTL: 3 * time.Second}
	if err := badTTL.validate(); err == nil {
		t.Fatal("expected error for TTL < 6s")
	}

	badRenew := haServeConfig{Role: "auto", Group: "g1", LeaseTTL: 15 * time.Second, LeaseRenew: 6 * time.Second}
	if err := badRenew.validate(); err == nil {
		t.Fatal("expected error for renew > TTL/3")
	}

	dir := t.TempDir()
	tokPath := filepath.Join(dir, "witness.token")
	if err := os.WriteFile(tokPath, []byte("  shared-secret \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	valid := haServeConfig{
		Role:           "auto",
		Group:          "g1",
		LeaseURL:       "http://127.0.0.1:7799/",
		LeaseTokenFile: tokPath,
		LeaseTTL:       15 * time.Second,
	}
	if err := valid.validate(); err != nil {
		t.Fatalf("valid config failed: %v", err)
	}
	if valid.mode() != "witness" || valid.LeaseToken != "shared-secret" || valid.LeaseRenew != 5*time.Second {
		t.Fatalf("normalized config mismatch: %+v", valid)
	}

	// Instance ID persistence across restarts.
	id1, err := loadOrCreateHAInstanceID(dir, "", "Studio-Mac.local")
	if err != nil || id1 == "" {
		t.Fatalf("loadOrCreateHAInstanceID first: id=%q err=%v", id1, err)
	}
	id2, err := loadOrCreateHAInstanceID(dir, "", "different-host")
	if err != nil || id2 != id1 {
		t.Fatalf("loadOrCreateHAInstanceID second: id=%q want %q err=%v", id2, id1, err)
	}
	explicit, err := loadOrCreateHAInstanceID(dir, "hub-explicit", "ignored")
	if err != nil || explicit != "hub-explicit" {
		t.Fatalf("explicit instance ID: got=%q err=%v", explicit, err)
	}
}

func TestHAFenceDualClockEarlyExpirySuspendWakeAndLateRenewal(t *testing.T) {
	newWitnessServer := func(t *testing.T, clk *fakeDualClock) *httptest.Server {
		t.Helper()
		db, err := openWitnessDB(filepath.Join(t.TempDir(), "witness.db"))
		if err != nil {
			t.Fatalf("openWitnessDB: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		ws := newWitnessService(db, "tok", 0, clk.Wall)
		ts := httptest.NewServer(ws.Routes())
		t.Cleanup(ts.Close)
		return ts
	}

	t.Run("monotonic_early_expiry_2s_before_ttl", func(t *testing.T) {
		clk := newFakeDualClock(time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC))
		ts := newWitnessServer(t, clk)

		f := newHAFence(haServeConfig{
			Role:       "auto",
			Group:      "g-mono",
			InstanceID: "hub-a",
			LeaseURL:   ts.URL,
			LeaseToken: "tok",
			LeaseTTL:   12 * time.Second, // safety margin = 2s => effective window = 10s
			LeaseRenew: 4 * time.Second,
		}, ts.Client())
		f.nowMono = clk.Mono
		f.nowWall = clk.Wall
		f.watchdogInterval = 10 * time.Millisecond

		active, err := f.Bootstrap(context.Background(), 0)
		if err != nil || !active || f.Controller().Epoch() != 1 {
			t.Fatalf("Bootstrap: active=%v epoch=%d err=%v", active, f.Controller().Epoch(), err)
		}

		var tripped atomic.Bool
		leaseCtx, stop := f.Start(context.Background(), func(reason string) {
			tripped.Store(true)
		})
		defer stop()

		// Advance monotonic clock by 9.5s (still within 10s safe window).
		clk.AdvanceMono(9500 * time.Millisecond)
		if !f.isLeaseValidNow() {
			t.Fatal("lease should still be valid at T+9.5s (window=10s)")
		}

		// Advance monotonic clock past T+10s (still 1.5s before Witness's 12s TTL!).
		clk.AdvanceMono(1 * time.Second)
		select {
		case <-leaseCtx.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("watchdog failed to trip fence after monotonic early expiry")
		}
		if !tripped.Load() || f.Controller().Ready() || f.Controller().Writable() || !f.Controller().fenced.Load() {
			t.Fatalf("expected fenced state: tripped=%v ready=%v writable=%v fenced=%v",
				tripped.Load(), f.Controller().Ready(), f.Controller().Writable(), f.Controller().fenced.Load())
		}
	})

	t.Run("suspend_wake_wall_clock_jump_trips_fence", func(t *testing.T) {
		clk := newFakeDualClock(time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC))
		ts := newWitnessServer(t, clk)

		f := newHAFence(haServeConfig{
			Role:       "auto",
			Group:      "g-wall",
			InstanceID: "hub-a",
			LeaseURL:   ts.URL,
			LeaseToken: "tok",
			LeaseTTL:   12 * time.Second,
			LeaseRenew: 4 * time.Second,
		}, ts.Client())
		f.nowMono = clk.Mono
		f.nowWall = clk.Wall
		f.watchdogInterval = 10 * time.Millisecond

		active, err := f.Bootstrap(context.Background(), 0)
		if err != nil || !active {
			t.Fatalf("Bootstrap: active=%v err=%v", active, err)
		}
		leaseCtx, stop := f.Start(context.Background(), nil)
		defer stop()

		// Simulate host sleep/wake: monotonic pauses (+1s) while wall jumps +11s!
		clk.AdvanceMono(1 * time.Second)
		clk.AdvanceWall(11 * time.Second)

		select {
		case <-leaseCtx.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("watchdog failed to trip fence on wall-clock suspend jump")
		}
		if !f.Controller().fenced.Load() || f.Controller().Writable() {
			t.Fatal("hub must be fenced immediately after wall-clock jump past ttl-margin")
		}
	})

	t.Run("late_renewal_response_is_rejected_and_trips_fence", func(t *testing.T) {
		clk := newFakeDualClock(time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC))
		db, err := openWitnessDB(filepath.Join(t.TempDir(), "witness.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		ws := newWitnessService(db, "tok", 0, clk.Wall)
		var stallRenew atomic.Bool
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/lease/renew" && stallRenew.Load() {
				// Simulate huge GC pause / network RTT exceeding ttl - safetyMargin.
				clk.AdvanceBoth(10500 * time.Millisecond)
			}
			ws.Routes().ServeHTTP(w, r)
		}))
		defer ts.Close()

		f := newHAFence(haServeConfig{
			Role:       "auto",
			Group:      "g-late",
			InstanceID: "hub-a",
			LeaseURL:   ts.URL,
			LeaseToken: "tok",
			LeaseTTL:   12 * time.Second,
			LeaseRenew: 4 * time.Second,
		}, ts.Client())
		f.nowMono = clk.Mono
		f.nowWall = clk.Wall

		active, err := f.Bootstrap(context.Background(), 0)
		if err != nil || !active {
			t.Fatalf("Bootstrap: active=%v err=%v", active, err)
		}
		stallRenew.Store(true)
		if err := f.RenewOnce(context.Background()); !errors.Is(err, errHALeaseLost) {
			t.Fatalf("expected errHALeaseLost on late renewal reply, got %v", err)
		}
		if !f.Controller().fenced.Load() || f.Controller().Writable() {
			t.Fatal("late renewal reply must fence hub")
		}
	})
}

func TestHAFenceFullChannelFencingOnLeaseLoss(t *testing.T) {
	clk := newFakeDualClock(time.Date(2027, 1, 1, 11, 0, 0, 0, time.UTC))
	wdb, err := openWitnessDB(filepath.Join(t.TempDir(), "witness.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer wdb.Close()
	ws := newWitnessService(wdb, "wit-tok", 0, clk.Wall)
	wSrv := httptest.NewServer(ws.Routes())
	defer wSrv.Close()

	srv, sup, _ := newHATestHub(t, "master-fence-tok")

	fence := newHAFence(haServeConfig{
		Role:       "auto",
		Group:      "g-full",
		InstanceID: "hub-primary",
		LeaseURL:   wSrv.URL,
		LeaseToken: "wit-tok",
		LeaseTTL:   12 * time.Second,
		LeaseRenew: 4 * time.Second,
	}, wSrv.Client())
	fence.nowMono = clk.Mono
	fence.nowWall = clk.Wall
	fence.watchdogInterval = 15 * time.Millisecond

	active, err := fence.Bootstrap(context.Background(), 0)
	if err != nil || !active {
		t.Fatalf("Bootstrap: active=%v err=%v", active, err)
	}
	srv.setHAController(fence.Controller())
	registerDBHAFence(sup.db, fence.Controller())
	defer unregisterDBHAFence(sup.db)

	if err := persistHAEpoch(sup.db, fence.Controller().Epoch()); err != nil {
		t.Fatalf("persistHAEpoch: %v", err)
	}

	// Attach a mock remote node so we can verify fencing detaches it.
	var nodeClosed atomic.Bool
	srv.herdr.attach(&Machine{
		ID:     "m_node1",
		Name:   "node-1",
		Online: true,
		Since:  time.Now(),
		close:  func() { nodeClosed.Store(true) },
	})
	if len(srv.herdr.ConnectedRemoteIDs()) != 1 {
		t.Fatalf("expected 1 remote node attached")
	}

	// Add a due timer to verify fencing blocks timer firing.
	now := time.Now().UTC()
	sup.mu.Lock()
	sup.st.Timers = append(sup.st.Timers, &Timer{
		ID:      "tm_fence",
		Enabled: true,
		Text:    "do not fire after fence",
		NextRun: now.Add(-time.Second),
	})
	sup.mu.Unlock()

	leaseCtx, stopFence := fence.Start(context.Background(), func(reason string) {
		srv.herdr.DetachAllRemote()
	})
	defer stopFence()

	// Active baseline: DB write succeeds.
	if _, err := withSQLiteWrite(context.Background(), sup.db, 2*time.Second, func(tx sqlExecer) (bool, error) {
		_, err := tx.Exec(`INSERT INTO kv(k,v) VALUES('fence_probe','ok') ON CONFLICT(k) DO UPDATE SET v=excluded.v`)
		return err == nil, err
	}); err != nil {
		t.Fatalf("active withSQLiteWrite failed: %v", err)
	}

	// Trip fence via monotonic expiry.
	clk.AdvanceMono(11 * time.Second)
	select {
	case <-leaseCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("fence did not cancel leaseCtx")
	}
	if !nodeClosed.Load() || len(srv.herdr.ConnectedRemoteIDs()) != 0 {
		t.Fatalf("fence must detach all remote nodes (closed=%v remaining=%v)", nodeClosed.Load(), srv.herdr.ConnectedRemoteIDs())
	}

	// 1. Super flushErr blocked.
	sup.mu.Lock()
	sup.dirty = true
	sup.mu.Unlock()
	if err := sup.flushErr(); !errors.Is(err, errHALeaseLost) {
		t.Fatalf("fenced flushErr = %v, want errHALeaseLost", err)
	}

	// 2. withSQLiteWrite blocked with zero rows modified.
	if _, err := withSQLiteWrite(context.Background(), sup.db, 2*time.Second, func(tx sqlExecer) (bool, error) {
		_, err := tx.Exec(`INSERT INTO kv(k,v) VALUES('fence_probe','CORRUPT') ON CONFLICT(k) DO UPDATE SET v=excluded.v`)
		return err == nil, err
	}); !errors.Is(err, errHALeaseLost) {
		t.Fatalf("fenced withSQLiteWrite = %v, want errHALeaseLost", err)
	}
	var probeVal string
	if err := sup.db.QueryRow(`SELECT v FROM kv WHERE k='fence_probe'`).Scan(&probeVal); err != nil || probeVal != "ok" {
		t.Fatalf("fenced DB write mutated kv: val=%q err=%v", probeVal, err)
	}

	// 3. Auth.saveLocked blocked.
	srv.auths.mu.Lock()
	srv.auths.dirty = true
	srv.auths.mu.Unlock()
	if err := srv.auths.save(); !errors.Is(err, errHALeaseLost) {
		t.Fatalf("fenced Auth.save = %v, want errHALeaseLost", err)
	}

	// 4. HTTP writes & /api/ha/resume & /api/node/ready.
	handler := srv.Routes()
	reqSay := httptest.NewRequest(http.MethodPost, "/api/super/say", bytes.NewBufferString(`{"text":"hi"}`))
	reqSay.Header.Set("Authorization", "Bearer "+srv.token)
	wSay := httptest.NewRecorder()
	handler.ServeHTTP(wSay, reqSay)
	if wSay.Code != http.StatusServiceUnavailable {
		t.Fatalf("fenced POST /api/super/say = %d, want 503", wSay.Code)
	}

	reqResume := httptest.NewRequest(http.MethodPost, "/api/ha/resume", nil)
	reqResume.Header.Set("Authorization", "Bearer "+srv.token)
	wResume := httptest.NewRecorder()
	handler.ServeHTTP(wResume, reqResume)
	if wResume.Code != http.StatusConflict {
		t.Fatalf("fenced POST /api/ha/resume = %d, want 409", wResume.Code)
	}

	reqReady := httptest.NewRequest(http.MethodGet, "/api/node/ready", nil)
	reqReady.Header.Set("Authorization", "Bearer "+srv.token)
	wReady := httptest.NewRecorder()
	handler.ServeHTTP(wReady, reqReady)
	var ready nodeReadyResponse
	if err := json.Unmarshal(wReady.Body.Bytes(), &ready); err != nil || ready.Ready || ready.Writable || ready.Role != "standby" {
		t.Fatalf("fenced /api/node/ready = %+v err=%v", ready, err)
	}

	// 5. Integration outbound & inbound sink blocked.
	sink := &managerSink{mgr: sup.integrations, kind: "feishu"}
	if err := sink.EmitHuman(context.Background(), HumanEvent{Source: "feishu", Text: "hello", DedupKey: "k1"}); !errors.Is(err, errHALeaseLost) {
		t.Fatalf("fenced EmitHuman = %v, want errHALeaseLost", err)
	}
	if _, err := sink.EmitEvent(context.Background(), ExternalEvent{Source: "feishu", Text: "ev", DedupKey: "k2"}); !errors.Is(err, errHALeaseLost) {
		t.Fatalf("fenced EmitEvent = %v, want errHALeaseLost", err)
	}
	if got := sup.integrations.SendReply(context.Background(), &Entry{ID: "e1", Text: "x"}, ""); got != nil {
		t.Fatalf("fenced SendReply should return nil, got %+v", got)
	}

	// 6. Peer inbox, poll, and outbound SendToPeer blocked.
	reqInbox := httptest.NewRequest(http.MethodPost, "/api/peer/inbox", bytes.NewBufferString(`{}`))
	wInbox := httptest.NewRecorder()
	srv.peerInbox(wInbox, reqInbox)
	if wInbox.Code != http.StatusServiceUnavailable {
		t.Fatalf("fenced peerInbox = %d, want 503", wInbox.Code)
	}
	reqPoll := httptest.NewRequest(http.MethodGet, "/api/peer/poll?wait=1", nil)
	wPoll := httptest.NewRecorder()
	sup.peerManager().HandlePoll(wPoll, reqPoll, &Peer{ID: "p1", LinkMode: peerLinkPullServer, Status: "active"})
	if wPoll.Code != http.StatusServiceUnavailable {
		t.Fatalf("fenced HandlePoll = %d, want 503", wPoll.Code)
	}
	if _, code, err := sup.peerManager().SendToPeer(context.Background(), "p1", PeerSendRequest{Body: "hi", Confirm: true}, srv.token); code != http.StatusServiceUnavailable || !errors.Is(err, errHALeaseLost) {
		t.Fatalf("fenced SendToPeer = code %d err %v, want 503 errHALeaseLost", code, err)
	}

	// 7. Timers blocked.
	sup.mu.Lock()
	due := sup.fireDueTimersLocked(now)
	fireCount := sup.st.Timers[0].FireCount
	sup.mu.Unlock()
	if len(due) != 0 || fireCount != 0 {
		t.Fatalf("fenced timer fired: due=%d fireCount=%d", len(due), fireCount)
	}
}

func TestHAFenceWitnessBootGraceRetryAndDrainReleaseLease(t *testing.T) {
	wdb, err := openWitnessDB(filepath.Join(t.TempDir(), "witness.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer wdb.Close()

	// Real wall clock with tiny 120ms boot grace so Hub A exercises boot_grace_active retry loop.
	ws := newWitnessService(wdb, "grace-tok", 120*time.Millisecond, time.Now)
	wSrv := httptest.NewServer(ws.Routes())
	defer wSrv.Close()

	srvA, supA, _ := newHATestHub(t, "master-drain-tok")
	fenceA := newHAFence(haServeConfig{
		Role:       "auto",
		Group:      "g-switch",
		InstanceID: "hub-a",
		LeaseURL:   wSrv.URL,
		LeaseToken: "grace-tok",
		LeaseTTL:   15 * time.Second,
		LeaseRenew: 5 * time.Second,
	}, wSrv.Client())
	fenceA.Controller().releaseLeaseFn = fenceA.Release
	srvA.setHAController(fenceA.Controller())
	registerDBHAFence(supA.db, fenceA.Controller())
	defer unregisterDBHAFence(supA.db)

	activeA, err := fenceA.Bootstrap(context.Background(), 0)
	if err != nil || !activeA || fenceA.Controller().Epoch() != 1 {
		t.Fatalf("Hub A bootstrap after boot grace: active=%v epoch=%d err=%v", activeA, fenceA.Controller().Epoch(), err)
	}

	// Drain Hub A with release_lease=true so Hub B can immediately take over epoch=2.
	req := httptest.NewRequest(http.MethodPost, "/api/ha/drain", bytes.NewBufferString(`{"reason":"planned","disconnect_nodes":true,"release_lease":true}`))
	req.Header.Set("Authorization", "Bearer "+srvA.token)
	w := httptest.NewRecorder()
	srvA.Routes().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("drain+release HTTP %d: %s", w.Code, w.Body.String())
	}
	var drainResp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &drainResp); err != nil || drainResp["lease_released"] != true {
		t.Fatalf("expected lease_released=true, got %s", w.Body.String())
	}

	// Hub B immediately acquires epoch=2 without waiting 15s TTL!
	fenceB := newHAFence(haServeConfig{
		Role:       "auto",
		Group:      "g-switch",
		InstanceID: "hub-b",
		LeaseURL:   wSrv.URL,
		LeaseToken: "grace-tok",
		LeaseTTL:   15 * time.Second,
		LeaseRenew: 5 * time.Second,
	}, wSrv.Client())
	activeB, err := fenceB.Bootstrap(context.Background(), 0)
	if err != nil || !activeB || fenceB.Controller().Epoch() != 2 {
		t.Fatalf("Hub B immediate takeover after release: active=%v epoch=%d err=%v", activeB, fenceB.Controller().Epoch(), err)
	}
}

func TestHAFenceModeBPragmaticPeerHigherEpochStepDown(t *testing.T) {
	var peerEpoch atomic.Uint64
	var peerActive atomic.Bool
	peerEpoch.Store(5)
	peerActive.Store(true)

	peerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/node/ready" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer shared-owner-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		role := "standby"
		if peerActive.Load() {
			role = "active"
		}
		writeJSON(w, http.StatusOK, nodeReadyResponse{
			OK:       true,
			Ready:    peerActive.Load(),
			Writable: peerActive.Load(),
			Role:     role,
			HAMode:   "pragmatic",
			HAGroup:  "g-prag",
			HubName:  "peer-hub",
			Epoch:    peerEpoch.Load(),
		})
	}))
	defer peerSrv.Close()

	// Case 1: Startup sees active peer at epoch=5 -> must step down to standby.
	fStandby := newHAFence(haServeConfig{
		Role:          "auto",
		Group:         "g-prag",
		InstanceID:    "hub-local",
		PeerURLs:      []string{peerSrv.URL},
		PeerAuthToken: "shared-owner-tok",
		LeaseTTL:      15 * time.Second,
		LeaseRenew:    50 * time.Millisecond,
		MinEpoch:      4,
	}, peerSrv.Client())
	active, err := fStandby.Bootstrap(context.Background(), 4)
	if err != nil || active {
		t.Fatalf("Mode B startup with higher-epoch peer: active=%v err=%v, want false", active, err)
	}
	if fStandby.Controller().Role() != haRoleStandby || fStandby.Controller().Epoch() != 5 {
		t.Fatalf("expected standby epoch=5, got role=%s epoch=%d", fStandby.Controller().Role(), fStandby.Controller().Epoch())
	}

	// Case 2: Runtime periodic probe detects peer epoch jumped higher -> auto-step-down!
	peerActive.Store(false)
	peerEpoch.Store(4)
	fRuntime := newHAFence(haServeConfig{
		Role:          "auto",
		Group:         "g-prag",
		InstanceID:    "hub-a",
		PeerURLs:      []string{peerSrv.URL},
		PeerAuthToken: "shared-owner-tok",
		LeaseTTL:      15 * time.Second,
		LeaseRenew:    20 * time.Millisecond,
		MinEpoch:      5,
	}, peerSrv.Client())
	active, err = fRuntime.Bootstrap(context.Background(), 5)
	if err != nil || !active || fRuntime.Controller().Epoch() != 5 {
		t.Fatalf("Mode B runtime startup: active=%v epoch=%d err=%v", active, fRuntime.Controller().Epoch(), err)
	}
	var trippedReason atomic.Value
	leaseCtx, stop := fRuntime.Start(context.Background(), func(reason string) {
		trippedReason.Store(reason)
	})
	defer stop()

	// Peer gets promoted to epoch=6.
	peerActive.Store(true)
	peerEpoch.Store(6)

	select {
	case <-leaseCtx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Mode B periodic peer watcher failed to step down when peer epoch advanced")
	}
	if got, _ := trippedReason.Load().(string); got != "peer_higher_epoch" {
		t.Fatalf("trip reason = %q, want peer_higher_epoch", got)
	}
	if fRuntime.Controller().Writable() || fRuntime.Controller().Ready() || fRuntime.Controller().Role() != haRoleStandby {
		t.Fatalf("hub must be fenced standby after peer_higher_epoch")
	}
}

func TestHAStandbyReadOnlyBootNeverTouchesHerdDB(t *testing.T) {
	// Seed a real herd.db with hub identity, ha_epoch, and a paired machine token,
	// then close it cleanly (truncating WAL) and verify standby mode never modifies a byte.
	dir := t.TempDir()
	seedHerdr := newHerdr(filepath.Join(dir, "seed.sock"), "seed-hub", dir)
	defer seedHerdr.Close()
	srvSeed := &Server{herdr: seedHerdr, token: "owner-tok-ro", home: dir, dataDir: dir, isolated: true}
	supSeed, err := newSuper(srvSeed, dir)
	if err != nil {
		t.Fatalf("seed newSuper: %v", err)
	}
	if _, err := supSeed.db.Exec(`INSERT INTO kv(k,v) VALUES('hub_id','hub-ro-1'),('peer_hub_name','Studio-Hub') ON CONFLICT(k) DO UPDATE SET v=excluded.v`); err != nil {
		t.Fatal(err)
	}
	if err := persistHAEpoch(supSeed.db, 7); err != nil {
		t.Fatal(err)
	}
	authSeed := newAuth(supSeed.db, "owner-tok-ro")
	code, _ := authSeed.newCode("machine")
	machDev, machTok, err := authSeed.redeemAndSave(code, "machine", "node-worker", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	supSeed.flush()
	_, _ = walCheckpoint(supSeed.db, "TRUNCATE")
	supSeed.closeReadDB()
	_ = supSeed.db.Close()

	dbPath := filepath.Join(dir, "herd.db")
	beforeBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeHash := sha256.Sum256(beforeBytes)

	// Boot standby strictly read-only.
	snap := readStandbyDBSnapshot(dir)
	if snap.HubID != "hub-ro-1" || snap.HubName != "Studio-Hub" || snap.Epoch != 7 || len(snap.Devices) == 0 {
		t.Fatalf("readStandbyDBSnapshot mismatch: %+v", snap)
	}
	fence := newHAFence(haServeConfig{Role: "standby", Group: "g-ro", InstanceID: "hub-standby"}, nil)
	fence.Controller().setStandbySnapshot(snap)
	active, err := fence.Bootstrap(context.Background(), snap.Epoch)
	if err != nil || active {
		t.Fatalf("standby bootstrap: active=%v err=%v", active, err)
	}

	standbyHerdr := newHerdr(filepath.Join(dir, "standby.sock"), "standby-hub", dir)
	defer standbyHerdr.Close()
	standbySrv := &Server{
		herdr: standbyHerdr,
		token: "owner-tok-ro",
		auths: newReadOnlyStandbyAuth("owner-tok-ro", snap.Devices),
	}
	standbySrv.setHAController(fence.Controller())
	h := standbySrv.StandbyRoutes()

	// Machine token can read /api/node/ready and sees role=standby, epoch=7, device_id.
	reqReady := httptest.NewRequest(http.MethodGet, "/api/node/ready", nil)
	reqReady.Header.Set("Authorization", "Bearer "+machTok)
	wReady := httptest.NewRecorder()
	h.ServeHTTP(wReady, reqReady)
	if wReady.Code != http.StatusOK {
		t.Fatalf("standby /api/node/ready HTTP %d: %s", wReady.Code, wReady.Body.String())
	}
	var ready nodeReadyResponse
	if err := json.Unmarshal(wReady.Body.Bytes(), &ready); err != nil {
		t.Fatal(err)
	}
	if ready.Ready || ready.Writable || ready.Role != "standby" || ready.Epoch != 7 || ready.HubID != "hub-ro-1" || ready.HubName != "Studio-Hub" || ready.DeviceID != machDev.ID {
		t.Fatalf("standby /api/node/ready payload mismatch: %+v", ready)
	}

	// Owner can read /api/ha/status.
	reqStatus := httptest.NewRequest(http.MethodGet, "/api/ha/status", nil)
	reqStatus.Header.Set("Authorization", "Bearer owner-tok-ro")
	wStatus := httptest.NewRecorder()
	h.ServeHTTP(wStatus, reqStatus)
	if wStatus.Code != http.StatusOK {
		t.Fatalf("standby /api/ha/status HTTP %d", wStatus.Code)
	}

	// Node tunnel & mutating APIs are rejected with 503.
	reqConn := httptest.NewRequest(http.MethodGet, "/api/node/connect", nil)
	reqConn.Header.Set("Authorization", "Bearer "+machTok)
	wConn := httptest.NewRecorder()
	h.ServeHTTP(wConn, reqConn)
	if wConn.Code != http.StatusServiceUnavailable {
		t.Fatalf("standby /api/node/connect = %d, want 503", wConn.Code)
	}

	reqPost := httptest.NewRequest(http.MethodPost, "/api/super/say", bytes.NewBufferString(`{"text":"nope"}`))
	reqPost.Header.Set("Authorization", "Bearer owner-tok-ro")
	wPost := httptest.NewRecorder()
	h.ServeHTTP(wPost, reqPost)
	if wPost.Code != http.StatusServiceUnavailable {
		t.Fatalf("standby POST /api/super/say = %d, want 503", wPost.Code)
	}

	afterBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(afterBytes) != beforeHash {
		t.Fatal("standby read-only boot mutated herd.db bytes!")
	}
}

func TestHATimerClaimsIdempotentAcrossFailover(t *testing.T) {
	srv, sup, _ := newHATestHub(t, "master-timer-tok")
	ctrl := &haController{role: haRoleActive, mode: "witness", group: "g-timers"}
	ctrl.ready.Store(true)
	ctrl.writable.Store(true)
	ctrl.epoch.Store(1)
	srv.setHAController(ctrl)
	registerDBHAFence(sup.db, ctrl)
	defer unregisterDBHAFence(sup.db)

	sched := time.Date(2027, 1, 1, 14, 0, 0, 0, time.UTC)
	now := sched.Add(time.Second)

	sup.mu.Lock()
	sup.st.Timers = []*Timer{{
		ID:      "tm_dedup",
		Enabled: true,
		Spec:    "every 1h",
		Text:    "hourly health check",
		Thread:  mainThread,
		NextRun: sched,
	}}
	sup.mu.Unlock()

	// Hub A (epoch=1) pre-claims and fires once.
	claimsA := sup.preclaimDueTimers(context.Background(), now)
	sup.mu.Lock()
	sup.fireDueTimersLockedWithClaims(now, claimsA)
	firesA := sup.st.Timers[0].FireCount
	triggersA := len(sup.st.Triggers)
	sup.mu.Unlock()
	if firesA != 1 || triggersA != 1 {
		t.Fatalf("Hub A fire: fires=%d triggers=%d, want 1/1", firesA, triggersA)
	}

	// Simulate failover to Hub B (epoch=2) loading a replicated snapshot whose
	// timer NextRun had not yet flushed past `sched` (the timer_claims row WAS synced).
	ctrl.epoch.Store(2)
	sup.mu.Lock()
	sup.st.Timers[0].NextRun = sched
	sup.mu.Unlock()

	claimsB := sup.preclaimDueTimers(context.Background(), now)
	sup.mu.Lock()
	sup.fireDueTimersLockedWithClaims(now, claimsB)
	firesB := sup.st.Timers[0].FireCount
	triggersB := len(sup.st.Triggers)
	nextRunB := sup.st.Timers[0].NextRun
	sup.mu.Unlock()

	if firesB != 1 || triggersB != 1 {
		t.Fatalf("Hub B duplicated timer fire after failover: fires=%d triggers=%d, want 1/1", firesB, triggersB)
	}
	if !nextRunB.After(now) {
		t.Fatalf("Hub B should advance timer NextRun past already-claimed slot, got %v", nextRunB)
	}

	// Fenced hub cannot insert new timer_claims rows.
	ctrl.fenced.Store(true)
	ctrl.writable.Store(false)
	won, err := claimTimerSlot(context.Background(), sup.db, "tm_fenced", sched.Add(time.Hour), 2)
	if won || !errors.Is(err, errHALeaseLost) {
		t.Fatalf("fenced claimTimerSlot: won=%v err=%v, want false errHALeaseLost", won, err)
	}
}
