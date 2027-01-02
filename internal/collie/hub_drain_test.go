package collie

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHubDrainBlocksNewTurnsTimersAndNodesAllowsInFlightSettlement(t *testing.T) {
	t.Parallel()
	const master = "drain-owner-token"
	const machineTok = "drain-machine-token"
	srv, ts := newTestDrainHub(t, master, "node-1", "box-1", machineTok)

	// 1) /api/node/ready requires auth, accepts owner or machine token, reports ready=true.
	reqNoAuth, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/node/ready", nil)
	respNoAuth, err := http.DefaultClient.Do(reqNoAuth)
	if err != nil {
		t.Fatal(err)
	}
	respNoAuth.Body.Close()
	if respNoAuth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /api/node/ready without auth = %d, want 401", respNoAuth.StatusCode)
	}

	checkReady := func(tok string, wantCode int, wantDraining bool) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/node/ready", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct {
			Ready    bool `json:"ready"`
			Draining bool `json:"draining"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != wantCode || out.Draining != wantDraining || out.Ready == wantDraining {
			t.Fatalf("GET /api/node/ready = %d %+v, want status %d draining=%v", resp.StatusCode, out, wantCode, wantDraining)
		}
	}
	checkReady(master, http.StatusOK, false)
	checkReady(machineTok, http.StatusOK, false)

	// 2) POST /api/hub/drain is owner-only (machine token rejected without draining).
	reqMach, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/hub/drain", strings.NewReader(`{"exit":false}`))
	reqMach.Header.Set("Authorization", "Bearer "+machineTok)
	respMach, err := http.DefaultClient.Do(reqMach)
	if err != nil {
		t.Fatal(err)
	}
	respMach.Body.Close()
	if respMach.StatusCode != http.StatusUnauthorized && respMach.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /api/hub/drain with machine token = %d, want 401 or 403", respMach.StatusCode)
	}
	if srv.isDraining() {
		t.Fatal("rejected machine token unexpectedly triggered drain")
	}

	// 3) Seed a due timer and simulate active in-flight turn/delivery.
	srv.sup.mu.Lock()
	srv.sup.st.Timers = append(srv.sup.st.Timers, &Timer{
		ID:      "tm-1",
		Spec:    "every 5m",
		Thread:  mainThread,
		Enabled: true,
		NextRun: time.Now().Add(-time.Minute),
		Text:    "should not fire during drain",
	})
	srv.sup.hubDeliveries = 1
	srv.sup.routerAskedAt = time.Now()
	srv.sup.mu.Unlock()

	// Start draining asynchronously while in-flight work is active.
	drainDone := make(chan hubDrainResult, 1)
	drainErr := make(chan error, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/hub/drain", strings.NewReader(`{"timeout_ms":3000,"exit":false}`))
		req.Header.Set("Authorization", "Bearer "+master)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			drainErr <- err
			return
		}
		defer resp.Body.Close()
		var res hubDrainResult
		if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
			drainErr <- err
			return
		}
		drainDone <- res
	}()

	// Wait until drain mode is active.
	deadline := time.Now().Add(2 * time.Second)
	for !srv.isDraining() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !srv.isDraining() {
		t.Fatal("server did not enter draining state")
	}

	// While draining: /api/node/ready -> 503, /api/node/connect -> 503.
	checkReady(machineTok, http.StatusServiceUnavailable, true)
	reqConn, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/node/connect", nil)
	reqConn.Header.Set("Authorization", "Bearer "+machineTok)
	reqConn.Header.Set("Upgrade", "collie-node")
	respConn, err := http.DefaultClient.Do(reqConn)
	if err != nil {
		t.Fatal(err)
	}
	respConn.Body.Close()
	if respConn.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/node/connect while draining = %d, want 503", respConn.StatusCode)
	}

	// While draining: unauthenticated requests MUST still return 401 (auth before drain guard).
	for _, path := range []string{
		"/api/super/say",
		"/api/super/spawn",
		"/api/super/timers/tm-1/run",
		"/hooks/demo",
		"/hooks/demo?key=wrong-hook-key",
	} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(`{}`))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("unauthenticated POST %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthenticated POST %s while draining = %d, want 401", path, resp.StatusCode)
		}
	}

	// While draining: authenticated new turns / triggers / timer runs / webhooks return 503 hub_draining.
	for _, tc := range []struct {
		path string
		auth string
	}{
		{"/api/super/say", master},
		{"/api/super/spawn", master},
		{"/api/super/send", master},
		{"/api/super/timers/tm-1/run", master},
		{"/hooks/demo", master},
		{"/hooks/demo?key=" + srv.hookKey(), ""},
	} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+tc.path, strings.NewReader(`{}`))
		if tc.auth != "" {
			req.Header.Set("Authorization", "Bearer "+tc.auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", tc.path, err)
		}
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable || out["code"] != "hub_draining" {
			t.Fatalf("POST %s while draining = %d %v, want 503 hub_draining", tc.path, resp.StatusCode, out)
		}
	}

	// While draining: due timers must not fire.
	srv.sup.mu.Lock()
	due := srv.sup.fireDueTimersLocked(time.Now())
	fired := srv.sup.st.Timers[0].FireCount
	srv.sup.mu.Unlock()
	if len(due) != 0 || fired != 0 {
		t.Fatalf("fireDueTimersLocked during drain = (checks=%d, fireCount=%d), want (0, 0)", len(due), fired)
	}

	// While draining: in-flight settlement endpoints (reply/report) are NOT blocked by drainGuard.
	for _, path := range []string{"/api/super/reply", "/api/super/report"} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+master)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		if resp.StatusCode == http.StatusServiceUnavailable && out["code"] == "hub_draining" {
			t.Fatalf("POST %s was blocked by drainGuard, must remain open for in-flight completion", path)
		}
	}

	// Finish in-flight work -> Drain completes promptly with timed_out=false.
	srv.sup.mu.Lock()
	srv.sup.hubDeliveries = 0
	srv.sup.routerAskedAt = time.Time{}
	srv.sup.mu.Unlock()

	select {
	case err := <-drainErr:
		t.Fatalf("POST /api/hub/drain error: %v", err)
	case res := <-drainDone:
		if !res.OK || !res.Drained || res.TimedOut || res.InFlight != 0 || !res.WALCheckpointed {
			t.Fatalf("drain result = %+v, want ok=true drained=true timed_out=false in_flight=0 wal_checkpointed=true", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for POST /api/hub/drain to finish after in-flight cleared")
	}
}

func TestHubDrainBoundedTimeoutNeverHangs(t *testing.T) {
	t.Parallel()
	srv, _ := newTestDrainHub(t, "master", "", "", "")

	srv.sup.mu.Lock()
	srv.sup.hubDeliveries = 2
	srv.sup.mu.Unlock()

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	res := srv.Drain(ctx)
	elapsed := time.Since(start)

	if !res.Drained || !res.TimedOut || res.InFlight != 2 || !res.WALCheckpointed {
		t.Fatalf("bounded drain result = %+v, want drained=true timed_out=true in_flight=2 wal_checkpointed=true", res)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("bounded drain took %s, expected prompt bounded return", elapsed)
	}
}

func TestHubDrainFlushesAndTruncatesSQLiteWAL(t *testing.T) {
	t.Parallel()
	srv, _ := newTestDrainHub(t, "master", "", "", "")
	dbPath := filepath.Join(srv.dataDir, "herd.db")
	walPath := dbPath + "-wal"

	// Write dirty state + multiple rows so SQLite WAL is guaranteed non-empty
	// while the dedicated read-only pool (sp.roDB) is also open.
	if err := srv.sup.saveKV("drain_test_key", strings.Repeat("payload-", 1024)); err != nil {
		t.Fatalf("saveKV: %v", err)
	}
	srv.sup.mu.Lock()
	srv.sup.dirty = true
	srv.sup.mu.Unlock()

	if fi, err := os.Stat(walPath); err != nil || fi.Size() == 0 {
		t.Fatalf("expected non-empty WAL before drain, stat=(%v, %v)", fi, err)
	}

	var loopStopped atomic.Bool
	srv.stopRunLoop = func(context.Context) bool { loopStopped.Store(true); return true }

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res := srv.Drain(ctx)
	if !res.OK || !res.Drained || !res.WALCheckpointed || res.WALBusy != 0 {
		t.Fatalf("Drain() = %+v, want clean WAL TRUNCATE", res)
	}
	if !loopStopped.Load() {
		t.Fatal("Drain() did not invoke stopRunLoop")
	}
	if fi, err := os.Stat(walPath); err == nil && fi.Size() != 0 {
		t.Fatalf("WAL size after Drain() = %d bytes, want 0", fi.Size())
	}

	// Drain with exit:false must keep sp.roDB open so live HTTP reads continue working.
	if got, ok := srv.sup.loadKV("drain_test_key"); !ok || got != strings.Repeat("payload-", 1024) {
		t.Fatalf("loadKV via sp.roDB after Drain() = (ok=%v len=%d), want readable roDB", ok, len(got))
	}

	// finalizeShutdown cleanly closes DB; reopening verifies durability.
	srv.finalizeShutdown()
	reopened, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("reopen herd.db: %v", err)
	}
	defer reopened.Close()
	var got string
	if err := reopened.QueryRow(`SELECT v FROM kv WHERE k = ?`, "drain_test_key").Scan(&got); err != nil {
		t.Fatalf("query persisted key after drain+close: %v", err)
	}
	if got != strings.Repeat("payload-", 1024) {
		t.Fatalf("persisted value mismatch (len=%d)", len(got))
	}
}

func TestHubDrainDisconnectsRemoteNodesKeepingHerdrAlive(t *testing.T) {
	t.Parallel()
	srv, _ := newTestDrainHub(t, "master", "", "", "")

	var tunnelClosed atomic.Int32
	var herdrDialed atomic.Int32
	srv.herdr.attach(&Machine{
		ID:     "node-a",
		Name:   "box-a",
		Online: true,
		Since:  time.Now(),
		conn: &herdrConn{
			dial: func(ctx context.Context) (net.Conn, error) {
				herdrDialed.Add(1)
				return nil, context.Canceled
			},
		},
		close: func() { tunnelClosed.Add(1) },
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res1 := srv.Drain(ctx)
	if !res1.Drained || res1.DisconnectedNodes != 1 {
		t.Fatalf("first Drain() = %+v, want DisconnectedNodes=1", res1)
	}
	if tunnelClosed.Load() != 1 {
		t.Fatalf("tunnelClosed = %d, want 1", tunnelClosed.Load())
	}
	if herdrDialed.Load() != 0 {
		t.Fatalf("herdrDialed = %d, want 0 (drain must never dial remote herdr to stop/close)", herdrDialed.Load())
	}

	// Second Drain() is idempotent and does not double-close tunnels.
	res2 := srv.Drain(ctx)
	if res2 != res1 || tunnelClosed.Load() != 1 {
		t.Fatalf("second Drain() = %+v (tunnelClosed=%d), want idempotent result %+v", res2, tunnelClosed.Load(), res1)
	}

	// Late nodeConnect/attach racing post-drain must be rejected under Herdr.mu and closed immediately.
	var lateClosed atomic.Int32
	if attached := srv.herdr.attach(&Machine{
		ID:     "node-late",
		Name:   "box-late",
		Online: true,
		Since:  time.Now(),
		close:  func() { lateClosed.Add(1) },
	}); attached {
		t.Fatal("herdr.attach succeeded after DisconnectRemoteNodes(), want false")
	}
	if lateClosed.Load() != 1 {
		t.Fatalf("lateClosed = %d, want 1", lateClosed.Load())
	}
	if _, _, err := srv.herdr.MachineInfo("node-late"); err == nil {
		t.Fatal("rejected late node unexpectedly present in herdr.remote")
	}
}

func TestHubDrainWALCheckpointIsBoundedWhenWALPinned(t *testing.T) {
	t.Parallel()
	srv, _ := newTestDrainHub(t, "master", "", "", "")

	if err := srv.sup.saveKV("pin_key", strings.Repeat("v", 4096)); err != nil {
		t.Fatalf("saveKV: %v", err)
	}
	// Pin a read snapshot on roDB so TRUNCATE sees a busy reader.
	rows, err := srv.sup.roDB.Query(`SELECT k, v FROM kv`)
	if err != nil {
		t.Fatalf("roDB.Query: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("expected at least one row in kv")
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res := srv.Drain(ctx)
	elapsed := time.Since(start)

	if !res.Drained || res.WALCheckpointed || res.WALBusy == 0 {
		t.Fatalf("pinned WAL Drain() = %+v, want drained=true wal_checkpointed=false wal_busy>0", res)
	}
	if elapsed > 2500*time.Millisecond {
		t.Fatalf("pinned WAL Drain() took %s, expected bounded walCheckpointBounded wait", elapsed)
	}
}

func TestStopCLIDrainFlagsAndBackwardCompatibility(t *testing.T) {
	t.Parallel()

	// 1) --drain --timeout 3s calls POST /api/hub/drain and prints summary.
	var gotMethod, gotPath string
	var gotBody map[string]any
	var out, errOut bytes.Buffer
	err := runStopCLI([]string{"--drain", "--timeout", "3s"}, func(method, path string, body any) ([]byte, error) {
		gotMethod, gotPath = method, path
		gotBody, _ = body.(map[string]any)
		return json.Marshal(hubDrainResult{
			OK:                true,
			Drained:           true,
			WALCheckpointed:   true,
			DisconnectedNodes: 2,
			DurationMS:        42,
		})
	}, &out, &errOut)
	if err != nil {
		t.Fatalf("runStopCLI(--drain): %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/hub/drain" {
		t.Fatalf("called %s %s, want POST /api/hub/drain", gotMethod, gotPath)
	}
	if gotBody["timeout_ms"] != int64(3000) || gotBody["exit"] != true {
		t.Fatalf("drain payload = %#v, want timeout_ms=3000 exit=true", gotBody)
	}
	if !strings.Contains(out.String(), "hub drained (wal_checkpoint=ok, disconnected_nodes=2") {
		t.Fatalf("stdout = %q", out.String())
	}

	// 2) --drain --json emits raw JSON.
	out.Reset()
	errOut.Reset()
	err = runStopCLI([]string{"--drain", "--json"}, func(method, path string, body any) ([]byte, error) {
		return []byte(`{"ok":true,"drained":true,"wal_checkpointed":true,"disconnected_nodes":1}`), nil
	}, &out, &errOut)
	if err != nil {
		t.Fatalf("runStopCLI(--drain --json): %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &parsed); err != nil || parsed["drained"] != true {
		t.Fatalf("json stdout = %q, err=%v", out.String(), err)
	}

	// 3) Invalid flag combinations fail cleanly without making an HTTP call.
	for _, bad := range [][]string{
		{"--drain", "wk-1"},
		{"--drain", "--force"},
		{"--drain", "--timeout", "0s"},
		{"--timeout", "3s", "wk-1"},
	} {
		called := false
		out.Reset()
		errOut.Reset()
		err := runStopCLI(bad, func(method, path string, body any) ([]byte, error) {
			called = true
			return nil, nil
		}, &out, &errOut)
		if err == nil || called {
			t.Fatalf("runStopCLI(%v) = err:%v called:%v, want parse error without RPC", bad, err, called)
		}
	}

	// 4) --help and --drain --help succeed cleanly on stdout with empty stderr.
	for _, args := range [][]string{{"--help"}, {"--drain", "--help"}} {
		out.Reset()
		errOut.Reset()
		if err := runStopCLI(args, nil, &out, &errOut); err != nil {
			t.Fatalf("runStopCLI(%v): %v", args, err)
		}
		if !strings.Contains(out.String(), "usage: collie stop") || !strings.Contains(out.String(), "--drain") || errOut.Len() != 0 {
			t.Fatalf("help(%v) stdout=%q stderr=%q", args, out.String(), errOut.String())
		}
	}

	// 5) Existing worker stop remains backward compatible.
	var workerBody map[string]any
	out.Reset()
	errOut.Reset()
	err = runStopCLI([]string{"wk-1", "--force"}, func(method, path string, body any) ([]byte, error) {
		gotMethod, gotPath = method, path
		workerBody, _ = body.(map[string]any)
		return []byte(`{"ok":true}`), nil
	}, &out, &errOut)
	if err != nil {
		t.Fatalf("runStopCLI(wk-1 --force): %v", err)
	}
	if gotPath != "/api/super/stop" || workerBody["worker"] != "wk-1" || workerBody["force"] != true {
		t.Fatalf("worker stop = %s %#v", gotPath, workerBody)
	}

	// Sanity check helper slices usage on parseStopTargets.
	ws, force, err := parseStopTargets([]string{"a", "b", "a", "--force"}, io.Discard)
	if err != nil || !force || !slices.Equal(ws, []string{"a", "b"}) {
		t.Fatalf("parseStopTargets = (%v, %v, %v)", ws, force, err)
	}
}
