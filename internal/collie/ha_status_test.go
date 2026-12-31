package collie

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newHATestHub(t *testing.T, masterToken string) (*Server, *Super, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	herdr := newHerdr(filepath.Join(dir, "herdr.sock"), "test-hub", dir)
	t.Cleanup(func() { _ = herdr.Close() })
	srv := &Server{
		herdr:    herdr,
		token:    masterToken,
		home:     dir,
		dataDir:  dir,
		isolated: true,
	}
	sup, err := newSuper(srv, dir)
	if err != nil {
		t.Fatalf("newSuper: %v", err)
	}
	t.Cleanup(func() {
		sup.closeReadDB()
		_ = sup.db.Close()
	})
	srv.sup = sup
	srv.auths = newAuth(sup.db, masterToken)
	return srv, sup, srv.Routes()
}

func pairTestDevice(t *testing.T, srv *Server, kind, name string) (*Device, string) {
	t.Helper()
	code, _ := srv.auths.newCode(kind)
	dev, tok, err := srv.auths.redeemAndSave(code, kind, name, "linux/amd64")
	if err != nil {
		t.Fatalf("redeemAndSave(%s): %v", kind, err)
	}
	return dev, tok
}

func TestHANodeReadyAuthAndStandaloneDefaults(t *testing.T) {
	t.Parallel()
	srv, sup, h := newHATestHub(t, "master-secret-token")
	machineDev, machineTok := pairTestDevice(t, srv, "machine", "node-c")
	browserDev, browserTok := pairTestDevice(t, srv, "browser", "safari")

	// Seed an entry so entry_seq > 0.
	sup.mu.Lock()
	sup.addEntryLocked("user", mainThread, "hello ha", "", "")
	sup.mu.Unlock()
	if err := sup.flushErr(); err != nil {
		t.Fatalf("flushErr: %v", err)
	}

	// 1. Unauthenticated -> 401
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/node/ready", nil)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth GET /api/node/ready = %d, want 401", rec.Code)
	}

	// 2. Owner bearer token -> 200 standalone defaults
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/node/ready", nil)
	req.Header.Set("Authorization", "Bearer master-secret-token")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner GET /api/node/ready = %d: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	var out nodeReadyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode ready: %v", err)
	}
	if !out.OK || !out.Ready || !out.Writable {
		t.Fatalf("standalone ready flags wrong: %+v", out)
	}
	if out.Role != "standalone" || out.HAMode != "off" || out.Epoch != 0 {
		t.Fatalf("standalone role/mode/epoch wrong: %+v", out)
	}
	if out.EntrySeq <= 0 || out.LastFlushAt == "" {
		t.Fatalf("expected non-zero entry_seq and last_flush_at, got %+v", out)
	}

	// 3. Machine token -> 200 with device_id populated
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/node/ready", nil)
	req.Header.Set("Authorization", "Bearer "+machineTok)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("machine GET /api/node/ready = %d: %s", rec.Code, rec.Body.String())
	}
	var mOut nodeReadyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &mOut); err != nil {
		t.Fatalf("decode machine ready: %v", err)
	}
	if mOut.DeviceID != machineDev.ID {
		t.Fatalf("machine device_id = %q, want %q", mOut.DeviceID, machineDev.ID)
	}

	// 4. Browser cookie -> 200 with device_id populated
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/node/ready", nil)
	req.AddCookie(&http.Cookie{Name: srv.cookieName(), Value: browserTok})
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("browser cookie GET /api/node/ready = %d: %s", rec.Code, rec.Body.String())
	}
	var bOut nodeReadyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &bOut); err != nil {
		t.Fatalf("decode browser ready: %v", err)
	}
	if bOut.DeviceID != browserDev.ID {
		t.Fatalf("browser device_id = %q, want %q", bOut.DeviceID, browserDev.ID)
	}
}

func TestHAStatusDrainResumeAndConnectGate(t *testing.T) {
	t.Parallel()
	srv, sup, h := newHATestHub(t, "owner-tok")
	_, machineTok := pairTestDevice(t, srv, "machine", "node-d")

	// Attach a fake remote machine to verify connected_nodes & disconnect_nodes.
	var closedRemote bool
	srv.herdr.attach(&Machine{
		ID:     "dev_remote_1",
		Name:   "remote-1",
		Online: true,
		Since:  time.Now(),
		close:  func() { closedRemote = true },
	})

	// Configure HA controller as active (witness mode, epoch=4).
	ctrl := &haController{
		role:           haRoleActive,
		preDrainRole:   haRoleActive,
		mode:           "witness",
		group:          "grp_main_01",
		instanceID:     "hub-a-8f3a",
		leaseHolder:    "hub-a-8f3a",
		leaseHolderURL: "http://127.0.0.1:7788",
		leaseUntil:     time.Now().Add(15 * time.Second),
	}
	ctrl.ready.Store(true)
	ctrl.writable.Store(true)
	ctrl.epoch.Store(4)
	srv.setHAController(ctrl)

	// Machine token is rejected with 403 on /api/ha/* owner endpoints.
	for _, ep := range []struct{ method, path string }{
		{http.MethodGet, "/api/ha/status"},
		{http.MethodPost, "/api/ha/drain"},
		{http.MethodPost, "/api/ha/resume"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(ep.method, ep.path, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+machineTok)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("machine %s %s = %d, want 403", ep.method, ep.path, rec.Code)
		}
	}

	// Owner GET /api/ha/status returns full metadata.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/ha/status", nil)
	req.Header.Set("Authorization", "Bearer owner-tok")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/ha/status = %d: %s", rec.Code, rec.Body.String())
	}
	var st haStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !st.Ready || !st.Writable || st.Role != "active" || st.HAMode != "witness" || st.HAGroup != "grp_main_01" || st.Epoch != 4 {
		t.Fatalf("unexpected ha status: %+v", st)
	}
	if st.InstanceID != "hub-a-8f3a" || st.LeaseHolder != "hub-a-8f3a" || len(st.ConnectedNodes) != 1 || st.ConnectedNodes[0] != "dev_remote_1" {
		t.Fatalf("unexpected ha status extended fields: %+v", st)
	}

	// Add dirty in-memory entry BEFORE drain, then verify drain flushes it.
	sup.mu.Lock()
	sup.addEntryLocked("user", mainThread, "before switchover", "", "")
	sup.mu.Unlock()

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/ha/drain", strings.NewReader(`{"reason":"switchover","disconnect_nodes":true}`))
	req.Header.Set("Authorization", "Bearer owner-tok")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ha/drain = %d: %s", rec.Code, rec.Body.String())
	}
	var drainOut struct {
		OK          bool   `json:"ok"`
		Role        string `json:"role"`
		Epoch       uint64 `json:"epoch"`
		EntrySeq    int64  `json:"entry_seq"`
		LastFlushAt string `json:"last_flush_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &drainOut); err != nil {
		t.Fatalf("decode drain: %v", err)
	}
	if !drainOut.OK || drainOut.Role != "draining" || drainOut.Epoch != 4 || drainOut.EntrySeq <= 0 || drainOut.LastFlushAt == "" {
		t.Fatalf("unexpected drain response: %+v", drainOut)
	}
	if !closedRemote {
		t.Fatalf("expected disconnect_nodes=true to detach remote node")
	}
	// Verify dirty state was actually flushed to SQLite.
	sup.mu.Lock()
	stillDirty := sup.dirty
	sup.mu.Unlock()
	if stillDirty {
		t.Fatalf("expected drain to flush dirty state to SQLite")
	}

	// While draining:
	// 1) /api/node/ready returns 200 with ready=false, writable=false, role="draining"
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/node/ready", nil)
	req.Header.Set("Authorization", "Bearer "+machineTok)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("draining GET /api/node/ready = %d", rec.Code)
	}
	var readyDrain nodeReadyResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &readyDrain)
	if readyDrain.Ready || readyDrain.Writable || readyDrain.Role != "draining" {
		t.Fatalf("draining ready payload wrong: %+v", readyDrain)
	}

	// 2) Mutating non-/api/ha/* HTTP route returns 503 ha_not_active
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/identity", strings.NewReader(`{"name":"x"}`))
	req.Header.Set("Authorization", "Bearer owner-tok")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("draining POST /api/identity = %d, want 503", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"ha_not_active"`) {
		t.Fatalf("draining POST body = %s, want ha_not_active", rec.Body.String())
	}

	// 3) GET /api/node/connect returns 503 hub_not_active
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/node/connect", nil)
	req.Header.Set("Authorization", "Bearer "+machineTok)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "collie-node")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"hub_not_active"`) {
		t.Fatalf("draining /api/node/connect = %d %s, want 503 hub_not_active", rec.Code, rec.Body.String())
	}

	// 4) POST /api/ha/resume restores active state when lease is still valid.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/ha/resume", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer owner-tok")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ha/resume = %d: %s", rec.Code, rec.Body.String())
	}
	var resumeOut struct {
		OK    bool   `json:"ok"`
		Role  string `json:"role"`
		Epoch uint64 `json:"epoch"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resumeOut)
	if !resumeOut.OK || resumeOut.Role != "active" || resumeOut.Epoch != 4 {
		t.Fatalf("unexpected resume response: %+v", resumeOut)
	}
	if !srv.haReady() || !srv.haWritable() {
		t.Fatalf("expected hub to be ready & writable after resume")
	}

	// 5) Once fenced/lease lost, resume returns 409 lease_lost and drain returns 409.
	ctrl.fenced.Store(true)
	ctrl.ready.Store(false)
	ctrl.writable.Store(false)
	ctrl.mu.Lock()
	ctrl.role = haRoleStandby
	ctrl.fencedReason = "lease_expired"
	ctrl.mu.Unlock()

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/ha/resume", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer owner-tok")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"lease_lost"`) {
		t.Fatalf("fenced resume = %d %s, want 409 lease_lost", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/ha/drain", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer owner-tok")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("fenced drain = %d, want 409", rec.Code)
	}
}

func TestNodeConnectUpgradeEmitsHAHeaders(t *testing.T) {
	t.Parallel()
	srv, _, h := newHATestHub(t, "owner-tok")
	_, machineTok := pairTestDevice(t, srv, "machine", "node-hdr")
	ctrl := &haController{
		role:  haRoleActive,
		mode:  "witness",
		group: "grp_hdr_01",
	}
	ctrl.ready.Store(true)
	ctrl.writable.Store(true)
	ctrl.epoch.Store(7)
	srv.setHAController(ctrl)

	ts := httptest.NewServer(h)
	defer ts.Close()

	_, addr, err := hubDialAddr(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/node/connect", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+machineTok)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "collie-node")
	req.Header.Set("X-Collie-Name", "node-hdr")
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		body, _ := json.Marshal(resp.Status)
		t.Fatalf("upgrade status = %d (%s), want 101", resp.StatusCode, string(body))
	}
	if got := resp.Header.Get("X-Collie-HA-Group"); got != "grp_hdr_01" {
		t.Fatalf("X-Collie-HA-Group = %q, want grp_hdr_01", got)
	}
	if got := resp.Header.Get("X-Collie-HA-Epoch"); got != "7" {
		t.Fatalf("X-Collie-HA-Epoch = %q, want 7", got)
	}
	_ = context.Background()
	_ = bytes.NewReader(nil)
}
