package collie

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setTestCollieDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("COLLIE_HOME", dir)
	return dir
}

func newTestNodeHub(t *testing.T, hubName, master, machineID, machineName, machineToken string) (*Server, *httptest.Server) {
	t.Helper()
	home := t.TempDir()
	dataDir := filepath.Join(home, ".collie")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	srv := &Server{
		herdr:   newHerdr(filepath.Join(home, "missing.sock"), hubName, home),
		token:   master,
		home:    home,
		dataDir: dataDir,
	}
	sp, err := newSuper(srv, dataDir)
	if err != nil {
		t.Fatalf("newSuper: %v", err)
	}
	srv.sup = sp
	srv.auths = newAuth(sp.db, master)
	srv.herdr.onChange = sp.markChanged
	if machineToken != "" {
		now := time.Now().UTC()
		h := hashToken(machineToken)
		srv.auths.mu.Lock()
		srv.auths.devices[h] = &Device{
			ID:        machineID,
			Kind:      "machine",
			Name:      machineName,
			Hash:      h,
			CreatedAt: now,
			LastSeen:  now,
		}
		srv.auths.mu.Unlock()
	}
	ts := httptest.NewServer(srv.Routes())
	t.Cleanup(func() {
		ts.Close()
		srv.herdr.DisconnectRemoteNodes()
		sp.closeReadDB()
		if sp.db != nil {
			_ = sp.db.Close()
		}
	})
	return srv, ts
}

func TestNodeConfigHubURLsBackwardCompatibleAndDedup(t *testing.T) {
	dir := setTestCollieDir(t)

	// 1) Legacy single-hub node.json remains 100% compatible.
	legacy := `{"hub":"http://10.0.0.1:7788/","id":"m1","name":"box","token":"tok-1"}`
	if err := os.WriteFile(filepath.Join(dir, "node.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, ok := loadNodeConfig()
	if !ok {
		t.Fatal("loadNodeConfig failed on legacy single-hub node.json")
	}
	if cfg.Hub != "http://10.0.0.1:7788" {
		t.Fatalf("cfg.Hub = %q, want http://10.0.0.1:7788", cfg.Hub)
	}
	if len(cfg.HubURLs) != 0 {
		t.Fatalf("legacy cfg.HubURLs = %v, want empty", cfg.HubURLs)
	}
	if got := cfg.candidateHubURLs(); !slices.Equal(got, []string{"http://10.0.0.1:7788"}) {
		t.Fatalf("candidateHubURLs = %v", got)
	}

	// 2) addNodeHubURLs appends deduplicated backup URLs preserving order.
	updated, err := addNodeHubURLs("http://10.0.0.2:7788/, http://10.0.0.1:7788", "http://10.0.0.3:7788")
	if err != nil {
		t.Fatalf("addNodeHubURLs: %v", err)
	}
	want := []string{"http://10.0.0.1:7788", "http://10.0.0.2:7788", "http://10.0.0.3:7788"}
	if got := updated.candidateHubURLs(); !slices.Equal(got, want) {
		t.Fatalf("updated candidateHubURLs = %v, want %v", got, want)
	}

	// 3) persistNodeUIToken must preserve hub_urls when writing ui_token.
	persistNodeUIToken("ui-tok-123")
	reloaded, ok := loadNodeConfig()
	if !ok {
		t.Fatal("loadNodeConfig failed after persistNodeUIToken")
	}
	if reloaded.UIToken != "ui-tok-123" {
		t.Fatalf("reloaded.UIToken = %q, want ui-tok-123", reloaded.UIToken)
	}
	if got := reloaded.candidateHubURLs(); !slices.Equal(got, want) {
		t.Fatalf("hub_urls after persistNodeUIToken = %v, want %v", got, want)
	}

	// 4) activeNodeHubURL prefers node-hub only when it is a configured candidate.
	writeActiveNodeHub(nodeActiveHubPath(), "http://10.0.0.2:7788/")
	if got := activeNodeHubURL(reloaded); got != "http://10.0.0.2:7788" {
		t.Fatalf("activeNodeHubURL = %q, want http://10.0.0.2:7788", got)
	}
	base, tok, err := cliTarget()
	if err != nil || base != "http://10.0.0.2:7788" || tok != "tok-1" {
		t.Fatalf("cliTarget = (%q, %q, %v)", base, tok, err)
	}
	writeActiveNodeHub(nodeActiveHubPath(), "http://10.99.99.99:7788")
	if got := activeNodeHubURL(reloaded); got != "http://10.0.0.1:7788" {
		t.Fatalf("unconfigured activeNodeHubURL = %q, want fallback to primary", got)
	}
}

func TestNodeLoopMultiHubReconnectKeepsHerdrAliveAndSwitchesTargets(t *testing.T) {
	dir := setTestCollieDir(t)
	const machineTok = "shared-node-machine-token"

	hubA, tsA := newTestNodeHub(t, "hub-a", "master-a", "node-1", "worker-box", machineTok)
	hubB, tsB := newTestNodeHub(t, "hub-b", "master-b", "node-1", "worker-box", machineTok)

	// Start a mock local herdr Unix socket server; verify it survives hub switch
	// without ever being closed or receiving any stop/close RPC.
	sockPath := filepath.Join(dir, "mock-herdr.sock")
	herdrLn, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer herdrLn.Close()

	var herdrMethodsMu sync.Mutex
	var herdrMethods []string
	var herdrPings atomic.Int32
	go func() {
		for {
			c, err := herdrLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				sc := bufio.NewScanner(conn)
				for sc.Scan() {
					var req struct {
						ID     any    `json:"id"`
						Method string `json:"method"`
					}
					if json.Unmarshal(sc.Bytes(), &req) != nil {
						continue
					}
					herdrMethodsMu.Lock()
					herdrMethods = append(herdrMethods, req.Method)
					herdrMethodsMu.Unlock()
					if req.Method == "ping" {
						herdrPings.Add(1)
					}
					resp, _ := json.Marshal(map[string]any{
						"jsonrpc": "2.0",
						"id":      req.ID,
						"result":  map[string]any{"ok": true, "method": req.Method},
					})
					_, _ = conn.Write(append(resp, '\n'))
				}
			}(c)
		}
	}()

	localHerdr := newHerdr(sockPath, "worker-box", dir)
	cfg := nodeConfig{
		Hub:     tsA.URL,
		HubURLs: []string{tsA.URL, tsB.URL},
		ID:      "node-1",
		Name:    "worker-box",
		Token:   machineTok,
	}
	if err := saveNodeConfig(cfg); err != nil {
		t.Fatalf("saveNodeConfig: %v", err)
	}

	// Register a real localUIProxy pointing initially at Hub A.
	targetA, _ := url.Parse(tsA.URL)
	proxy := newLocalUIProxy(tsA.URL, machineTok, "", targetA)
	oldProxy := nodeUIProxy.Swap(proxy)
	t.Cleanup(func() { nodeUIProxy.Store(oldProxy) })

	connectedCh := make(chan string, 8)
	activeHubPath := nodeActiveHubPath()
	nodeAPI := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	loopDone := make(chan error, 1)
	go func() {
		loopDone <- runNodeLoop(ctx, nodeLoopOptions{
			cfg:            cfg,
			reloadConfig:   loadNodeConfig,
			initialBackoff: 20 * time.Millisecond,
			maxBackoff:     50 * time.Millisecond,
			resetAfter:     time.Hour,
			onConnected: func(activeHub string) {
				writeActiveNodeHub(activeHubPath, activeHub)
				setNodeLocalUIHub(activeHub)
				connectedCh <- activeHub
			},
			dialSession: func(ctx context.Context, hubURL string, c nodeConfig, onConnected func(string)) error {
				c.Hub = hubURL
				return nodeSession(ctx, c, "worker-box", dir, "", localHerdr, nodeAPI, onConnected)
			},
		})
	}()

	// Step 1: Wait for connection to Hub A.
	select {
	case got := <-connectedCh:
		if got != tsA.URL {
			t.Fatalf("first connected hub = %q, want Hub A %q", got, tsA.URL)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for node to connect to Hub A")
	}

	// Verify Hub A can reach local herdr through the tunnel.
	pingRemoteHerdr := func(t *testing.T, hub *Server, label string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			hub.herdr.mu.RLock()
			m := hub.herdr.remote["node-1"]
			hub.herdr.mu.RUnlock()
			if m != nil && m.Online && m.conn != nil && m.conn.dial != nil {
				dctx, dcancel := context.WithTimeout(context.Background(), 2*time.Second)
				conn, err := m.conn.dial(dctx)
				dcancel()
				if err == nil {
					defer conn.Close()
					_, _ = conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n"))
					line, rerr := bufio.NewReader(conn).ReadString('\n')
					if rerr == nil && strings.Contains(line, `"ok":true`) {
						return
					}
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s failed to reach mock local herdr through node tunnel", label)
	}
	pingRemoteHerdr(t, hubA, "Hub A")

	if base, _, err := cliTarget(); err != nil || base != tsA.URL {
		t.Fatalf("cliTarget while on Hub A = (%q, %v), want %q", base, err, tsA.URL)
	}
	if curHub, _ := proxy.hubSnapshot(); curHub != tsA.URL {
		t.Fatalf("localUIProxy hub while on Hub A = %q, want %q", curHub, tsA.URL)
	}

	// Step 2: Disconnect remote tunnels on Hub A (simulating Hub A shutdown) ->
	// closes the yamux tunnel without stopping remote herdr, and makes Hub A
	// reject late /api/node/connect attempts with 503.
	if detached := hubA.herdr.DisconnectRemoteNodes(); detached != 1 {
		t.Fatalf("hubA.herdr.DisconnectRemoteNodes() = %d, want 1", detached)
	}

	// Step 3: Node automatically reconnects to Hub B without restarting herdr.
	select {
	case got := <-connectedCh:
		if got != tsB.URL {
			t.Fatalf("failover connected hub = %q, want Hub B %q", got, tsB.URL)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for node failover to Hub B")
	}

	// Verify Hub B reaches the exact same surviving local herdr instance.
	pingRemoteHerdr(t, hubB, "Hub B")
	if herdrPings.Load() < 2 {
		t.Fatalf("expected >= 2 herdr pings across Hub A and Hub B, got %d", herdrPings.Load())
	}
	herdrMethodsMu.Lock()
	methodsCopy := slices.Clone(herdrMethods)
	herdrMethodsMu.Unlock()
	for _, m := range methodsCopy {
		if strings.Contains(strings.ToLower(m), "close") || strings.Contains(strings.ToLower(m), "stop") || strings.Contains(strings.ToLower(m), "kill") {
			t.Fatalf("unexpected destructive herdr RPC during failover: %q (all=%v)", m, methodsCopy)
		}
	}

	// Step 4: Verify cliTarget() and localUIProxy upstream switched to Hub B.
	if base, _, err := cliTarget(); err != nil || base != tsB.URL {
		t.Fatalf("cliTarget after failover = (%q, %v), want Hub B %q", base, err, tsB.URL)
	}
	if curHub, curTarget := proxy.hubSnapshot(); curHub != tsB.URL || curTarget.String() != tsB.URL {
		t.Fatalf("localUIProxy after failover = (%q, %v), want Hub B %q", curHub, curTarget, tsB.URL)
	}

	// Verify an actual proxied request through localUIProxy hits Hub B (/api/version).
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:17788/api/version", nil)
	req.Header.Set("Authorization", "Bearer "+machineTok)
	proxy.proxy.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"hub-b"`) {
		t.Fatalf("localUIProxy forwarded /api/version = %d %s, want 200 containing hub-b", rec.Code, rec.Body.String())
	}

	cancel()
	select {
	case <-loopDone:
	case <-time.After(3 * time.Second):
		t.Fatal("runNodeLoop did not exit after cancel")
	}
}

func TestNodeLoopRevoked401StopsWithoutInfiniteLoop(t *testing.T) {
	t.Parallel()

	t.Run("single hub 401 stops immediately", func(t *testing.T) {
		var calls atomic.Int32
		err := runNodeLoop(context.Background(), nodeLoopOptions{
			cfg:            nodeConfig{Hub: "http://hub-a:7788", Token: "bad"},
			initialBackoff: 5 * time.Millisecond,
			maxBackoff:     10 * time.Millisecond,
			dialSession: func(ctx context.Context, hubURL string, cfg nodeConfig, onConnected func(string)) error {
				calls.Add(1)
				return errRevoked
			},
		})
		if !errors.Is(err, errRevoked) {
			t.Fatalf("err = %v, want errRevoked", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("dial calls = %d, want 1 (must not loop on 401)", calls.Load())
		}
	})

	t.Run("all hubs 401 stops after one pass", func(t *testing.T) {
		var tried []string
		err := runNodeLoop(context.Background(), nodeLoopOptions{
			cfg:            nodeConfig{Hub: "http://hub-a:7788", HubURLs: []string{"http://hub-a:7788", "http://hub-b:7788"}, Token: "bad"},
			initialBackoff: 5 * time.Millisecond,
			maxBackoff:     10 * time.Millisecond,
			dialSession: func(ctx context.Context, hubURL string, cfg nodeConfig, onConnected func(string)) error {
				tried = append(tried, hubURL)
				return errRevoked
			},
		})
		if !errors.Is(err, errRevoked) {
			t.Fatalf("err = %v, want errRevoked", err)
		}
		if !slices.Equal(tried, []string{"http://hub-a:7788", "http://hub-b:7788"}) {
			t.Fatalf("tried = %v, want single pass over both hubs", tried)
		}
	})

	t.Run("unreachable primary plus 401 backup retries until primary recovers", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var tried []string
		var hubAAttempts int
		var connectedTo string
		err := runNodeLoop(ctx, nodeLoopOptions{
			cfg:            nodeConfig{Hub: "http://hub-a:7788", HubURLs: []string{"http://hub-a:7788", "http://hub-b:7788"}, Token: "good-on-a"},
			initialBackoff: 5 * time.Millisecond,
			maxBackoff:     10 * time.Millisecond,
			dialSession: func(ctx context.Context, hubURL string, cfg nodeConfig, onConnected func(string)) error {
				tried = append(tried, hubURL)
				if hubURL == "http://hub-b:7788" {
					return errRevoked
				}
				hubAAttempts++
				if hubAAttempts == 1 {
					return errors.New("connection refused")
				}
				onConnected(hubURL)
				connectedTo = hubURL
				cancel()
				return ctx.Err()
			},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled (must not exit while hub-a is only temporarily unreachable)", err)
		}
		if connectedTo != "http://hub-a:7788" {
			t.Fatalf("connectedTo = %q, want http://hub-a:7788", connectedTo)
		}
		wantTried := []string{"http://hub-a:7788", "http://hub-b:7788", "http://hub-a:7788"}
		if !slices.Equal(tried, wantTried) {
			t.Fatalf("tried = %v, want %v", tried, wantTried)
		}
	})

	t.Run("stale 401 primary falls over to valid backup", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var connectedTo string
		err := runNodeLoop(ctx, nodeLoopOptions{
			cfg:            nodeConfig{Hub: "http://hub-stale:7788", HubURLs: []string{"http://hub-stale:7788", "http://hub-good:7788"}, Token: "good"},
			initialBackoff: 5 * time.Millisecond,
			maxBackoff:     10 * time.Millisecond,
			dialSession: func(ctx context.Context, hubURL string, cfg nodeConfig, onConnected func(string)) error {
				if hubURL == "http://hub-stale:7788" {
					return errRevoked
				}
				onConnected(hubURL)
				connectedTo = hubURL
				cancel()
				return ctx.Err()
			},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if connectedTo != "http://hub-good:7788" {
			t.Fatalf("connectedTo = %q, want http://hub-good:7788", connectedTo)
		}
	})
}

func TestNodeLoopReloadsAddedHubURLsLive(t *testing.T) {
	setTestCollieDir(t)
	cfg := nodeConfig{Hub: "http://hub-a:7788", ID: "n1", Name: "n1", Token: "tok"}
	if err := saveNodeConfig(cfg); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var visited []string
	err := runNodeLoop(ctx, nodeLoopOptions{
		cfg:            cfg,
		reloadConfig:   loadNodeConfig,
		initialBackoff: 5 * time.Millisecond,
		maxBackoff:     10 * time.Millisecond,
		dialSession: func(ctx context.Context, hubURL string, cfg nodeConfig, onConnected func(string)) error {
			visited = append(visited, hubURL)
			if hubURL == "http://hub-a:7788" {
				onConnected(hubURL)
				// Operator appends Hub B while Hub A is connected, then Hub A drops.
				if _, addErr := addNodeHubURLs("http://hub-b:7788"); addErr != nil {
					t.Errorf("addNodeHubURLs: %v", addErr)
				}
				return io.EOF
			}
			onConnected(hubURL)
			cancel()
			return ctx.Err()
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if !slices.Equal(visited, []string{"http://hub-a:7788", "http://hub-b:7788"}) {
		t.Fatalf("visited = %v, want [hub-a, hub-b]", visited)
	}
}

func TestCLITargetResolverRotatesOnPreConnectError(t *testing.T) {
	setTestCollieDir(t)

	// Allocate and immediately close a listener so Hub A refuses TCP connect fast.
	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadURL := fmt.Sprintf("http://%s", deadLn.Addr().String())
	deadLn.Close()

	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-cli" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hub": "backup"})
	}))
	defer live.Close()

	cfg := nodeConfig{
		Hub:     deadURL,
		HubURLs: []string{deadURL, live.URL},
		ID:      "n1",
		Name:    "n1",
		Token:   "tok-cli",
	}
	if err := saveNodeConfig(cfg); err != nil {
		t.Fatal(err)
	}
	writeActiveNodeHub(nodeActiveHubPath(), deadURL)

	resp, err := cliRequest(&http.Client{Timeout: 3 * time.Second}, http.MethodGet, "/api/version", nil)
	if err != nil {
		t.Fatalf("cliRequest failed to fail over to live backup hub: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"hub":"backup"`) {
		t.Fatalf("resp = %d %s, want 200 from backup hub", resp.StatusCode, string(body))
	}
}

func TestNodeHubOverrideIsRuntimeOnlyAndPreservesNodeJSON(t *testing.T) {
	setTestCollieDir(t)

	// Start with an existing paired node.json pointing to "old".
	orig := nodeConfig{Hub: "http://old-hub:7788", ID: "n1", Name: "box", Token: "tok-1"}
	if err := saveNodeConfig(orig); err != nil {
		t.Fatal(err)
	}

	// Applying `--hub a,b` at runtime must replace old -> [a, b] in memory
	// (never [a, old, b]) WITHOUT overwriting node.json on disk.
	cliHubs := normalizeHubURLs("http://hub-a:7788,http://hub-b:7788")
	runtimeCfg := applyNodeHubOverride(orig, cliHubs, nil)
	want := []string{"http://hub-a:7788", "http://hub-b:7788"}
	if !slices.Equal(runtimeCfg.candidateHubURLs(), want) {
		t.Fatalf("applyNodeHubOverride = %v, want %v", runtimeCfg.candidateHubURLs(), want)
	}

	// node.json on disk must still hold the original persisted hub URL.
	onDisk, ok := loadNodeConfig()
	if !ok {
		t.Fatal("loadNodeConfig failed")
	}
	if !slices.Equal(onDisk.candidateHubURLs(), []string{"http://old-hub:7788"}) {
		t.Fatalf("node.json on disk mutated to %v, want [http://old-hub:7788]", onDisk.candidateHubURLs())
	}

	// runNodeLoop using nodeLoopConfigReloader must keep [a, b] without injecting
	// stale node.json URLs between a and b, while still picking up updated fields
	// (such as ui_token) from node.json.
	persistNodeUIToken("ui-tok-fresh")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var visited []string
	var seenUIToken string
	err := runNodeLoop(ctx, nodeLoopOptions{
		cfg:            runtimeCfg,
		reloadConfig:   nodeLoopConfigReloader(runtimeCfg, cliHubs, nil, loadNodeConfig),
		initialBackoff: 5 * time.Millisecond,
		maxBackoff:     10 * time.Millisecond,
		dialSession: func(ctx context.Context, hubURL string, cfg nodeConfig, onConnected func(string)) error {
			visited = append(visited, hubURL)
			seenUIToken = cfg.UIToken
			if hubURL == "http://hub-a:7788" {
				return errors.New("hub-a down")
			}
			onConnected(hubURL)
			cancel()
			return ctx.Err()
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if !slices.Equal(visited, want) {
		t.Fatalf("visited = %v, want %v (must not include old-hub)", visited, want)
	}
	if seenUIToken != "ui-tok-fresh" {
		t.Fatalf("reloaded cfg.UIToken = %q, want ui-tok-fresh", seenUIToken)
	}

	// After runtime override run, node.json must still preserve original hub.
	afterDisk, ok := loadNodeConfig()
	if !ok {
		t.Fatal("loadNodeConfig failed after run")
	}
	if afterDisk.Hub != "http://old-hub:7788" || len(afterDisk.HubURLs) != 0 {
		t.Fatalf("node.json after runtime override = (%q, %v), want (http://old-hub:7788, nil)", afterDisk.Hub, afterDisk.HubURLs)
	}
}

func TestHerdrDisconnectRemoteNodesRejectsLateAttach(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := newHerdr(filepath.Join(dir, "missing.sock"), "hub", dir)

	var closedA, closedB, closedLate atomic.Int32
	if !h.attach(&Machine{ID: "m1", Name: "node-a", Online: true, close: func() { closedA.Add(1) }}) {
		t.Fatal("attach m1 returned false")
	}
	if !h.attach(&Machine{ID: "m2", Name: "node-b", Online: true, close: func() { closedB.Add(1) }}) {
		t.Fatal("attach m2 returned false")
	}
	if !h.attach(&Machine{ID: "m3", Name: "offline-c", Online: false, close: func() { t.Error("offline machine should not be closed") }}) {
		t.Fatal("attach m3 returned false")
	}

	if got := h.DisconnectRemoteNodes(); got != 2 {
		t.Fatalf("DisconnectRemoteNodes() = %d, want 2", got)
	}
	if closedA.Load() != 1 || closedB.Load() != 1 {
		t.Fatalf("close counts = (%d, %d), want (1, 1)", closedA.Load(), closedB.Load())
	}
	if !h.isClosing() {
		t.Fatal("isClosing() = false after DisconnectRemoteNodes(), want true")
	}

	// Late attach after DisconnectRemoteNodes must be rejected and closed immediately.
	if h.attach(&Machine{ID: "m4", Name: "late-node", Online: true, close: func() { closedLate.Add(1) }}) {
		t.Fatal("attach succeeded after DisconnectRemoteNodes(), want false")
	}
	if closedLate.Load() != 1 {
		t.Fatalf("late machine close count = %d, want 1", closedLate.Load())
	}
}

func TestHubDialAddrRejectsUnsafeURLs(t *testing.T) {
	t.Parallel()
	for _, valid := range []string{
		"http://10.0.0.1:7788",
		"https://hub.example.com",
		"10.0.0.1:7788",
		"http://[::1]:7788/",
	} {
		if _, _, err := hubDialAddr(valid); err != nil {
			t.Fatalf("hubDialAddr(%q) unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"ftp://10.0.0.1:7788",
		"ws://10.0.0.1:7788",
		"file:///etc/passwd",
		"http://user:pass@10.0.0.1:7788",
		"https://user@hub.example.com:7788",
		"http://10.0.0.1:7788?foo=bar",
		"http://10.0.0.1:7788?",
		"http://10.0.0.1:7788#frag",
		"http://10.0.0.1:7788#",
	} {
		if _, _, err := hubDialAddr(invalid); err == nil {
			t.Fatalf("hubDialAddr(%q) succeeded, want error", invalid)
		}
	}
}

func TestLocalUIProxyDisablesRedirectsAndGuardsHubSwitchInExchange(t *testing.T) {
	t.Parallel()

	// 1) Redirects must NOT be followed by localUIProxy.client (Bearer token must not leak).
	var redirectTargetHit atomic.Int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectTargetHit.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{"token": "stolen", "cookie_name": "evil"})
	}))
	defer targetSrv.Close()

	redirHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/steal", http.StatusFound)
	}))
	defer redirHub.Close()

	uRedir, _ := url.Parse(redirHub.URL)
	p1 := newLocalUIProxy(redirHub.URL, "secret-machine-tok", "", uRedir)
	if _, err := p1.exchangeUIToken(context.Background()); err == nil {
		t.Fatal("exchangeUIToken unexpectedly succeeded across 302 redirect")
	}
	if redirectTargetHit.Load() != 0 {
		t.Fatalf("redirect target received %d requests, want 0", redirectTargetHit.Load())
	}

	// 2) Concurrent setHub during in-flight exchangeUIToken must not clobber new hub state.
	entered := make(chan struct{})
	release := make(chan struct{})
	hubA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		writeJSON(w, http.StatusOK, map[string]any{"token": "tok-hub-a", "cookie_name": "collie_token_a"})
	}))
	defer hubA.Close()

	uA, _ := url.Parse(hubA.URL)
	p2 := newLocalUIProxy(hubA.URL, "secret-machine-tok", "", uA)
	errCh := make(chan error, 1)
	go func() {
		_, err := p2.exchangeUIToken(context.Background())
		errCh <- err
	}()
	<-entered
	if !p2.setHub("http://127.0.0.1:19999") {
		t.Fatal("setHub to new hub returned false")
	}
	close(release)
	if err := <-errCh; err == nil {
		t.Fatal("exchangeUIToken succeeded despite hub switching mid-flight, want error")
	}
	p2.mu.Lock()
	gotHub, gotTok, gotCookie := p2.hub, p2.uiToken, p2.cookieName
	p2.mu.Unlock()
	if gotHub != "http://127.0.0.1:19999" || gotTok != "" || gotCookie != "" {
		t.Fatalf("stale exchange clobbered new hub state: hub=%q tok=%q cookie=%q", gotHub, gotTok, gotCookie)
	}
}
