package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNodeSelectReadyCandidateSplitBrainAndEpochRules(t *testing.T) {
	t.Parallel()

	t.Run("dual active same epoch refuses to connect", func(t *testing.T) {
		cfg := nodeConfig{Hub: "http://hub-a:7788", HAGroup: "grp1"}
		probes := []candidateProbeResult{
			{
				Candidate:  nodeHubCandidate{URL: "http://hub-a:7788", Priority: 0},
				StatusCode: 200,
				Ready:      nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "active", HAGroup: "grp1", Epoch: 5},
			},
			{
				Candidate:  nodeHubCandidate{URL: "http://hub-b:7788", Priority: 1},
				StatusCode: 200,
				Ready:      nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "active", HAGroup: "grp1", Epoch: 5},
			},
		}
		sel := selectReadyCandidate(cfg, probes)
		if !sel.SplitBrain || sel.Selected != nil || sel.Reason != "split_brain" {
			t.Fatalf("want split_brain refusal, got %+v", sel)
		}
	})

	t.Run("dual active epoch 0 also refuses to connect", func(t *testing.T) {
		cfg := nodeConfig{Hub: "http://hub-a:7788"}
		probes := []candidateProbeResult{
			{
				Candidate:  nodeHubCandidate{URL: "http://hub-a:7788", Priority: 0},
				StatusCode: 200,
				Ready:      nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "standalone", Epoch: 0},
			},
			{
				Candidate:  nodeHubCandidate{URL: "http://hub-b:7788", Priority: 1},
				StatusCode: 200,
				Ready:      nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "standalone", Epoch: 0},
			},
		}
		sel := selectReadyCandidate(cfg, probes)
		if !sel.SplitBrain || sel.Selected != nil {
			t.Fatalf("want split_brain refusal at epoch 0, got %+v", sel)
		}
	})

	t.Run("higher epoch wins among dual actives", func(t *testing.T) {
		cfg := nodeConfig{Hub: "http://hub-a:7788", HAGroup: "grp1", LastKnownEpoch: 5}
		probes := []candidateProbeResult{
			{
				Candidate:  nodeHubCandidate{URL: "http://hub-a:7788", Priority: 0},
				StatusCode: 200,
				Ready:      nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "active", HAGroup: "grp1", Epoch: 5},
			},
			{
				Candidate:  nodeHubCandidate{URL: "http://hub-b:7788", Priority: 1},
				StatusCode: 200,
				Ready:      nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "active", HAGroup: "grp1", Epoch: 6},
			},
		}
		sel := selectReadyCandidate(cfg, probes)
		if sel.SplitBrain || sel.Selected == nil || sel.Selected.Candidate.URL != "http://hub-b:7788" || sel.Selected.Ready.Epoch != 6 {
			t.Fatalf("want hub-b at epoch 6, got %+v", sel)
		}
	})

	t.Run("stale epoch single active is rejected", func(t *testing.T) {
		cfg := nodeConfig{Hub: "http://hub-a:7788", HAGroup: "grp1", LastKnownEpoch: 5}
		probes := []candidateProbeResult{
			{
				Candidate:  nodeHubCandidate{URL: "http://hub-a:7788", Priority: 0},
				StatusCode: 200,
				Ready:      nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "active", HAGroup: "grp1", Epoch: 4},
			},
			{
				Candidate:  nodeHubCandidate{URL: "http://hub-b:7788", Priority: 1},
				StatusCode: 200,
				Ready:      nodeReadyResponse{OK: true, Ready: false, Writable: false, Role: "standby", HAGroup: "grp1", Epoch: 5},
			},
		}
		sel := selectReadyCandidate(cfg, probes)
		if !sel.StaleEpoch || sel.Selected != nil {
			t.Fatalf("want stale_epoch rejection, got %+v", sel)
		}
	})

	t.Run("ha_group mismatch excluded and all 401 signals revocation", func(t *testing.T) {
		cfg := nodeConfig{Hub: "http://hub-a:7788", HAGroup: "grp1"}
		mismatch := selectReadyCandidate(cfg, []candidateProbeResult{
			{
				Candidate:  nodeHubCandidate{URL: "http://hub-b:7788", HAGroup: "grp1"},
				StatusCode: 200,
				Ready:      nodeReadyResponse{OK: true, Ready: true, Writable: true, HAGroup: "other-grp", Epoch: 3},
			},
		})
		if mismatch.Selected != nil || mismatch.Reason != "no_ready_hub" {
			t.Fatalf("want mismatch filtered out, got %+v", mismatch)
		}

		revoked := selectReadyCandidate(cfg, []candidateProbeResult{
			{Candidate: nodeHubCandidate{URL: "http://hub-a:7788"}, StatusCode: 401},
			{Candidate: nodeHubCandidate{URL: "http://hub-b:7788"}, StatusCode: 401},
		})
		if !revoked.AllRevoked {
			t.Fatalf("want AllRevoked=true, got %+v", revoked)
		}
	})
}

func TestNodeProbeSameGroup401TokenInheritanceFallback(t *testing.T) {
	t.Parallel()
	const primaryTok = "primary-restored-token"
	const staleStandbyTok = "old-standby-token"

	hubB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/node/ready" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+primaryTok {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
			return
		}
		writeJSON(w, http.StatusOK, nodeReadyResponse{
			OK:       true,
			Ready:    true,
			Writable: true,
			Role:     "active",
			HAMode:   "witness",
			HAGroup:  "grp-restore",
			DeviceID: "dev-primary-1",
			Epoch:    3,
		})
	}))
	defer hubB.Close()

	cfg := nodeConfig{
		Hub:     "http://hub-a.invalid:7788",
		ID:      "dev-primary-1",
		Token:   primaryTok,
		HAGroup: "grp-restore",
		Candidates: []nodeHubCandidate{
			{URL: "http://hub-a.invalid:7788", ID: "dev-primary-1", Token: primaryTok, Priority: 0},
			{URL: hubB.URL, ID: "dev-old-b", Token: staleStandbyTok, Priority: 1},
		},
	}

	pr := probeCandidateReady(context.Background(), hubB.Client(), cfg, cfg.Candidates[1])
	if pr.Err != nil || pr.StatusCode != http.StatusOK || !pr.UsedInheritedToken {
		t.Fatalf("expected 401 fallback to primary token to succeed, got %+v", pr)
	}
	if pr.EffectiveToken != primaryTok || pr.EffectiveID != "dev-primary-1" || pr.Ready.Epoch != 3 {
		t.Fatalf("unexpected inherited probe result: %+v", pr)
	}
}

func TestNodeFailoverRunnerThreeStrikesAndImmediate503(t *testing.T) {
	t.Parallel()

	t.Run("3 failures trigger probe and switch to Hub B", func(t *testing.T) {
		cfg := nodeConfig{
			Hub:   "http://hub-a:7788",
			ID:    "node-1",
			Name:  "mac-c",
			Token: "tok-1",
			Candidates: []nodeHubCandidate{
				{URL: "http://hub-a:7788", Priority: 0},
				{URL: "http://hub-b:7788", Priority: 1},
			},
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var (
			mu         sync.Mutex
			dialOrder  []string
			savedCfg   nodeConfig
			savedState nodeActiveState
			probeCalls int
		)
		runner := newNodeFailoverRunner(cfg, "mac-c", t.TempDir(), "collie", nil, http.NotFoundHandler(), nil)
		runner.jitterDisabled = true
		runner.sleep = func(ctx context.Context, _ time.Duration) bool { return ctx.Err() == nil }
		runner.persistConfig = func(c nodeConfig) error {
			mu.Lock()
			savedCfg = c
			mu.Unlock()
			return nil
		}
		runner.persistActive = func(st nodeActiveState) error {
			mu.Lock()
			savedState = st
			mu.Unlock()
			return nil
		}
		runner.dialSession = func(ctx context.Context, target nodeConfig, opts nodeSessionOpts) error {
			mu.Lock()
			dialOrder = append(dialOrder, target.Hub)
			mu.Unlock()
			if target.Hub == "http://hub-a:7788" {
				return errors.New("dial tcp: connection refused")
			}
			// Connected to Hub B!
			opts.onConnected(nodeConnectedMeta{
				Hub:     target.Hub,
				ID:      target.ID,
				Token:   target.Token,
				HAGroup: "grp-1",
				Epoch:   2,
			})
			cancel()
			return ctx.Err()
		}
		runner.probeAll = func(_ context.Context, _ nodeConfig) []candidateProbeResult {
			mu.Lock()
			probeCalls++
			mu.Unlock()
			return []candidateProbeResult{
				{Candidate: nodeHubCandidate{URL: "http://hub-a:7788", Priority: 0}, Err: errors.New("down")},
				{
					Candidate:      nodeHubCandidate{URL: "http://hub-b:7788", Priority: 1},
					EffectiveToken: "tok-1",
					EffectiveID:    "node-1",
					StatusCode:     200,
					Ready:          nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "active", HAGroup: "grp-1", Epoch: 2},
				},
			}
		}

		_ = runner.Run(ctx)
		mu.Lock()
		defer mu.Unlock()
		if len(dialOrder) != 4 || dialOrder[0] != "http://hub-a:7788" || dialOrder[1] != "http://hub-a:7788" ||
			dialOrder[2] != "http://hub-a:7788" || dialOrder[3] != "http://hub-b:7788" {
			t.Fatalf("dialOrder = %v, want 3x hub-a then hub-b", dialOrder)
		}
		if probeCalls != 1 {
			t.Fatalf("probeCalls = %d, want 1", probeCalls)
		}
		if savedCfg.ActiveHub != "http://hub-b:7788" || savedCfg.LastKnownEpoch != 2 {
			t.Fatalf("savedCfg = %+v, want active=hub-b epoch=2", savedCfg)
		}
		if savedState.Hub != "http://hub-b:7788" || savedState.Switching || savedState.Epoch != 2 {
			t.Fatalf("savedState = %+v, want hub-b non-switching epoch=2", savedState)
		}
	})

	t.Run("503 hub_not_active switches immediately with 0 retry delay", func(t *testing.T) {
		cfg := nodeConfig{
			Hub:   "http://hub-a:7788",
			ID:    "node-1",
			Name:  "mac-c",
			Token: "tok-1",
			Candidates: []nodeHubCandidate{
				{URL: "http://hub-a:7788", Priority: 0},
				{URL: "http://hub-b:7788", Priority: 1},
			},
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var (
			dialOrder          []string
			sleepsBeforeSwitch atomic.Int32
			switchedToB        atomic.Bool
		)
		runner := newNodeFailoverRunner(cfg, "mac-c", t.TempDir(), "collie", nil, http.NotFoundHandler(), nil)
		runner.jitterDisabled = true
		runner.persistConfig = func(nodeConfig) error { return nil }
		runner.persistActive = func(nodeActiveState) error { return nil }
		runner.sleep = func(sctx context.Context, _ time.Duration) bool {
			if !switchedToB.Load() {
				sleepsBeforeSwitch.Add(1)
				return sctx.Err() == nil
			}
			<-sctx.Done()
			return false
		}
		runner.dialSession = func(sctx context.Context, target nodeConfig, opts nodeSessionOpts) error {
			dialOrder = append(dialOrder, target.Hub)
			if target.Hub == "http://hub-a:7788" {
				return errHubNotActive
			}
			switchedToB.Store(true)
			opts.onConnected(nodeConnectedMeta{Hub: target.Hub, ID: target.ID, Token: target.Token, Epoch: 3})
			cancel()
			return sctx.Err()
		}
		runner.probeAll = func(_ context.Context, _ nodeConfig) []candidateProbeResult {
			return []candidateProbeResult{
				{Candidate: nodeHubCandidate{URL: "http://hub-a:7788", Priority: 0}, StatusCode: 200, Ready: nodeReadyResponse{OK: true, Ready: false, Role: "draining", Epoch: 2}},
				{Candidate: nodeHubCandidate{URL: "http://hub-b:7788", Priority: 1}, EffectiveToken: "tok-1", EffectiveID: "node-1", StatusCode: 200, Ready: nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "active", Epoch: 3}},
			}
		}

		_ = runner.Run(ctx)
		if len(dialOrder) != 2 || dialOrder[0] != "http://hub-a:7788" || dialOrder[1] != "http://hub-b:7788" {
			t.Fatalf("dialOrder = %v, want immediate switch [hub-a, hub-b]", dialOrder)
		}
		if n := sleepsBeforeSwitch.Load(); n != 0 {
			t.Fatalf("expected 0 sleeps before immediate 503 switch, got %d", n)
		}
	})
}

func TestNodePreferredFailbackWhenIdle(t *testing.T) {
	t.Parallel()
	cfg := nodeConfig{
		Hub:       "http://hub-a:7788",
		ActiveHub: "http://hub-b:7788",
		ID:        "node-1",
		Name:      "mac-c",
		Token:     "tok-1",
		Candidates: []nodeHubCandidate{
			{URL: "http://hub-a:7788", Priority: 0},
			{URL: "http://hub-b:7788", Priority: 1},
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		nowMu   sync.Mutex
		fakeNow = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
		dials   []string
	)
	runner := newNodeFailoverRunner(cfg, "mac-c", t.TempDir(), "collie", nil, http.NotFoundHandler(), nil)
	runner.jitterDisabled = true
	runner.preferredProbeInterval = 1 * time.Millisecond
	runner.failbackWindow = 60 * time.Second
	runner.persistConfig = func(nodeConfig) error { return nil }
	runner.persistActive = func(nodeActiveState) error { return nil }
	runner.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return fakeNow
	}
	runner.sleep = func(sctx context.Context, _ time.Duration) bool {
		nowMu.Lock()
		fakeNow = fakeNow.Add(35 * time.Second)
		nowMu.Unlock()
		return sctx.Err() == nil
	}
	runner.probeAll = func(_ context.Context, _ nodeConfig) []candidateProbeResult {
		return []candidateProbeResult{
			{Candidate: nodeHubCandidate{URL: "http://hub-a:7788", Priority: 0}, EffectiveToken: "tok-1", EffectiveID: "node-1", StatusCode: 200, Ready: nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "active", Epoch: 4}},
			{Candidate: nodeHubCandidate{URL: "http://hub-b:7788", Priority: 1}, EffectiveToken: "tok-1", EffectiveID: "node-1", StatusCode: 200, Ready: nodeReadyResponse{OK: true, Ready: true, Writable: true, Role: "active", Epoch: 3}},
		}
	}
	runner.dialSession = func(sctx context.Context, target nodeConfig, opts nodeSessionOpts) error {
		nowMu.Lock()
		dials = append(dials, target.Hub)
		nowMu.Unlock()
		opts.onConnected(nodeConnectedMeta{Hub: target.Hub, ID: target.ID, Token: target.Token, Epoch: 3})
		if target.Hub == "http://hub-a:7788" {
			cancel()
			return nil
		}
		<-sctx.Done()
		return sctx.Err()
	}

	_ = runner.Run(ctx)
	if len(dials) != 2 || dials[0] != "http://hub-b:7788" || dials[1] != "http://hub-a:7788" {
		t.Fatalf("dials = %v, want [hub-b, hub-a]", dials)
	}
}

func TestNodeRealDualHubFailoverAndGracefulDrain(t *testing.T) {
	t.Parallel()
	srvA, _, hA := newHATestHub(t, "owner-a")
	srvB, _, hB := newHATestHub(t, "owner-b")

	// Pair same machine credential on both hubs (simulating restored kv["devices"]).
	devA, tokA := pairTestDevice(t, srvA, "machine", "node-real")
	srvB.auths.mu.Lock()
	srvB.auths.devices[devA.Hash] = &Device{
		ID:        devA.ID,
		Kind:      "machine",
		Name:      devA.Name,
		Hash:      devA.Hash,
		CreatedAt: devA.CreatedAt,
	}
	srvB.auths.dirty = true
	srvB.auths.mu.Unlock()
	_ = srvB.auths.save()

	ctrlA := &haController{role: haRoleActive, preDrainRole: haRoleActive, mode: "witness", group: "e2e-real"}
	ctrlA.ready.Store(true)
	ctrlA.writable.Store(true)
	ctrlA.epoch.Store(1)
	srvA.setHAController(ctrlA)

	ctrlB := &haController{role: haRoleStandby, mode: "witness", group: "e2e-real"}
	ctrlB.ready.Store(false)
	ctrlB.writable.Store(false)
	ctrlB.epoch.Store(1)
	srvB.setHAController(ctrlB)

	tsA := httptest.NewServer(hA)
	defer tsA.Close()
	tsB := httptest.NewServer(hB)
	defer tsB.Close()

	nodeDir := t.TempDir()
	nodeHerdr := newHerdr(filepath.Join(nodeDir, "herdr.sock"), "node-real", nodeDir)
	defer nodeHerdr.Close()
	nodeSrv := &Server{herdr: nodeHerdr, home: nodeDir, node: true, isolated: true}

	// Track in-flight HTTP stream drain on the node API.
	inFlightStarted := make(chan struct{}, 1)
	inFlightRelease := make(chan struct{})
	var inFlightDone atomic.Bool
	nodeAPI := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/slow-prompt" {
			select {
			case inFlightStarted <- struct{}{}:
			default:
			}
			<-inFlightRelease
			inFlightDone.Store(true)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		nodeSrv.NodeRoutes().ServeHTTP(w, r)
	})

	cfg := nodeConfig{
		Hub:     tsA.URL,
		ID:      devA.ID,
		Name:    "node-real",
		Token:   tokA,
		HAGroup: "e2e-real",
		Candidates: []nodeHubCandidate{
			{URL: tsA.URL, Priority: 0},
			{URL: tsB.URL, Priority: 1},
		},
	}

	var (
		stateMu     sync.Mutex
		latestState nodeActiveState
	)
	connectedToB := make(chan struct{}, 1)
	runner := newNodeFailoverRunner(cfg, "node-real", nodeDir, "collie", nodeSrv, nodeAPI, nil)
	runner.jitterDisabled = true
	runner.initialRetryBackoff = 20 * time.Millisecond
	runner.probeBackoffSteps = []time.Duration{20 * time.Millisecond}
	runner.persistConfig = func(nodeConfig) error { return nil }
	runner.persistActive = func(st nodeActiveState) error {
		stateMu.Lock()
		latestState = st
		stateMu.Unlock()
		if !st.Switching && normalizeBaseURL(st.Hub) == normalizeBaseURL(tsB.URL) {
			select {
			case connectedToB <- struct{}{}:
			default:
			}
		}
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runDone := make(chan error, 1)
	go func() { runDone <- runner.Run(ctx) }()

	// Wait for Node to connect to Hub A.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ids := srvA.herdr.ConnectedRemoteIDs(); len(ids) == 1 && ids[0] == devA.ID {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if ids := srvA.herdr.ConnectedRemoteIDs(); len(ids) != 1 {
		t.Fatalf("node never connected to Hub A: %v", ids)
	}

	// Verify graceful drain on standalone session cancel (does NOT kill herdr).
	clientA, err := srvA.herdr.Client(devA.ID)
	if err != nil {
		t.Fatalf("Hub A client for node: %v", err)
	}
	slowDone := make(chan int, 1)
	go func() {
		resp, reqErr := clientA.Get("http://node/api/slow-prompt")
		if reqErr != nil {
			slowDone <- 0
			return
		}
		resp.Body.Close()
		slowDone <- resp.StatusCode
	}()
	select {
	case <-inFlightStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("slow-prompt request did not reach node tunnel")
	}
	close(inFlightRelease)
	if code := <-slowDone; code != http.StatusOK || !inFlightDone.Load() {
		t.Fatalf("slow-prompt status=%d done=%v, want 200 true", code, inFlightDone.Load())
	}

	// Promote Hub B to active epoch=2 and drain Hub A with disconnect_nodes=true!
	ctrlB.mu.Lock()
	ctrlB.role = haRoleActive
	ctrlB.mu.Unlock()
	ctrlB.epoch.Store(2)
	ctrlB.ready.Store(true)
	ctrlB.writable.Store(true)

	drainReq, _ := http.NewRequest(http.MethodPost, tsA.URL+"/api/ha/drain", strings.NewReader(`{"reason":"switchover","disconnect_nodes":true}`))
	drainReq.Header.Set("Authorization", "Bearer owner-a")
	drainResp, err := tsA.Client().Do(drainReq)
	if err != nil || drainResp.StatusCode != http.StatusOK {
		t.Fatalf("drain Hub A failed: err=%v resp=%v", err, drainResp)
	}
	drainResp.Body.Close()

	// Node must automatically fail over to Hub B!
	select {
	case <-connectedToB:
	case <-time.After(5 * time.Second):
		t.Fatalf("node did not fail over to Hub B in time; Hub B nodes=%v", srvB.herdr.ConnectedRemoteIDs())
	}
	if ids := srvB.herdr.ConnectedRemoteIDs(); len(ids) != 1 || ids[0] != devA.ID {
		t.Fatalf("Hub B connected nodes = %v, want [%s]", ids, devA.ID)
	}
	stateMu.Lock()
	st := latestState
	stateMu.Unlock()
	if st.Hub != tsB.URL || st.Epoch != 2 || st.Switching {
		t.Fatalf("node-active state after failover = %+v, want Hub B epoch 2", st)
	}
	cancel()
	<-runDone
}

func TestLocalUIProxyFailoverWriteRejectAndCookieIsolation(t *testing.T) {
	collieHome := t.TempDir()
	t.Setenv("COLLIE_HOME", collieHome)

	srvA, _, hA := newHATestHub(t, "master-token-hub-a")
	srvB, _, hB := newHATestHub(t, "master-token-hub-b")
	devA, tokA := pairTestDevice(t, srvA, "machine", "node-ui")
	devB, tokB := pairTestDevice(t, srvB, "machine", "node-ui")

	tsA := httptest.NewServer(hA)
	defer tsA.Close()
	tsB := httptest.NewServer(hB)
	defer tsB.Close()

	cfg := nodeConfig{
		Hub:   tsA.URL,
		ID:    devA.ID,
		Name:  "node-ui",
		Token: tokA,
		Candidates: []nodeHubCandidate{
			{URL: tsA.URL, ID: devA.ID, Token: tokA, Priority: 0},
			{URL: tsB.URL, ID: devB.ID, Token: tokB, Priority: 1},
		},
	}
	if err := saveNodeConfig(cfg); err != nil {
		t.Fatal(err)
	}

	uA, _ := url.Parse(tsA.URL)
	proxy := newLocalUIProxy(tsA.URL, tokA, "", uA)

	// 1. Exchange UI token on Hub A -> gets Hub A's scoped cookie name.
	tokUIA, err := proxy.exchangeUIToken(context.Background())
	if err != nil || tokUIA == "" {
		t.Fatalf("exchangeUIToken(Hub A): tok=%q err=%v", tokUIA, err)
	}
	cookieA := proxy.targetCookieName()
	if cookieA != srvA.cookieName() {
		t.Fatalf("Hub A cookieName = %q, want %q", cookieA, srvA.cookieName())
	}

	// 2. While switching: write methods return 503 hub_switching; GET still allowed.
	proxy.SetSwitching(true)
	postRec := httptest.NewRecorder()
	postReq := httptest.NewRequest(http.MethodPost, "/api/super/say", strings.NewReader(`{"text":"hi"}`))
	proxy.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusServiceUnavailable || !strings.Contains(postRec.Body.String(), `"hub_switching"`) {
		t.Fatalf("switching POST = %d %s, want 503 hub_switching", postRec.Code, postRec.Body.String())
	}

	getRec := httptest.NewRecorder()
	getReq := httptest.NewRequest(http.MethodGet, "/api/version", nil)
	getReq.Header.Set("Authorization", "Bearer "+tokA)
	proxy.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("switching GET /api/version = %d, want 200", getRec.Code)
	}

	// 3. Switch target to Hub B -> gets isolated cookieName and isolated ui_token persisted on candidate[1].
	if err := proxy.SetTarget(tsB.URL, tokB, ""); err != nil {
		t.Fatalf("SetTarget(Hub B): %v", err)
	}
	tokUIB, err := proxy.exchangeUIToken(context.Background())
	if err != nil || tokUIB == "" || tokUIB == tokUIA {
		t.Fatalf("exchangeUIToken(Hub B): tok=%q err=%v", tokUIB, err)
	}
	cookieB := proxy.targetCookieName()
	if cookieB != srvB.cookieName() || cookieB == cookieA {
		t.Fatalf("Hub B cookieName = %q, want distinct %q (Hub A=%q)", cookieB, srvB.cookieName(), cookieA)
	}

	// Verify per-hub ui_token isolation in node.json.
	saved, ok := loadNodeConfig()
	if !ok || len(saved.Candidates) != 2 {
		t.Fatalf("saved node.json invalid: ok=%v cfg=%+v", ok, saved)
	}
	if saved.Candidates[0].UIToken != tokUIA || saved.Candidates[1].UIToken != tokUIB {
		t.Fatalf("per-hub ui_tokens not isolated: cand0=%q (want %q), cand1=%q (want %q)",
			saved.Candidates[0].UIToken, tokUIA, saved.Candidates[1].UIToken, tokUIB)
	}
}

func TestCLITargetUsesNodeActiveJSONAndRetriesDuringSwitch(t *testing.T) {
	collieHome := t.TempDir()
	t.Setenv("COLLIE_HOME", collieHome)

	var hitA, hitB atomic.Int32
	hubA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitA.Add(1)
		writeJSON(w, http.StatusOK, map[string]any{"hub": "A"})
	}))
	defer hubA.Close()
	hubB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitB.Add(1)
		if r.Header.Get("Authorization") != "Bearer tok-b" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "bad token"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"hub": "B"})
	}))
	defer hubB.Close()

	cfg := nodeConfig{
		Hub:   hubA.URL,
		ID:    "node-cli",
		Name:  "node-cli",
		Token: "tok-a",
		Candidates: []nodeHubCandidate{
			{URL: hubA.URL, Token: "tok-a", Priority: 0},
			{URL: hubB.URL, Token: "tok-b", Priority: 1},
		},
	}
	if err := saveNodeConfig(cfg); err != nil {
		t.Fatal(err)
	}

	// 1. Without node-active.json -> falls back to Hub A.
	base, tok, err := cliTarget()
	if err != nil || base != hubA.URL || tok != "tok-a" {
		t.Fatalf("fallback cliTarget = (%q, %q, %v), want Hub A", base, tok, err)
	}

	// 2. Untrusted hub in node-active.json -> ignored, falls back to Hub A.
	if err := saveNodeActiveState(nodeActiveState{Hub: "http://evil.invalid:9999", Token: "bad"}); err != nil {
		t.Fatal(err)
	}
	base, tok, err = cliTarget()
	if err != nil || base != hubA.URL || tok != "tok-a" {
		t.Fatalf("untrusted node-active.json not ignored: (%q, %q, %v)", base, tok, err)
	}

	// 3. Switching=true -> cliCall retries until Switching=false with Hub B, then hits Hub B!
	if err := saveNodeActiveState(nodeActiveState{Hub: hubA.URL, Token: "tok-a", Switching: true}); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		_ = saveNodeActiveState(nodeActiveState{Hub: hubB.URL, Token: "tok-b", Epoch: 2, Switching: false})
	}()
	out, err := cliCall(http.MethodPost, "/api/super/report", map[string]any{"text": "done"})
	if err != nil {
		t.Fatalf("cliCall across switch failed: %v", err)
	}
	if !strings.Contains(string(out), `"B"`) || hitB.Load() != 1 || hitA.Load() != 0 {
		t.Fatalf("cliCall output=%s hitA=%d hitB=%d, want Hub B", string(out), hitA.Load(), hitB.Load())
	}
}

func TestNodeCandidateCLIManagement(t *testing.T) {
	collieHome := t.TempDir()
	t.Setenv("COLLIE_HOME", collieHome)

	// Start a mock standby hub for --same-group online check.
	standbyHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/node/ready" {
			writeJSON(w, http.StatusOK, nodeReadyResponse{
				OK: true, Ready: false, Writable: false, Role: "standby", HAGroup: "grp-cli", Epoch: 1,
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer standbyHub.Close()

	// Seed primary node.json.
	if err := saveNodeConfig(nodeConfig{
		Hub:   "http://127.0.0.1:17001",
		ID:    "dev-1",
		Name:  "workstation",
		Token: "tok-primary",
	}); err != nil {
		t.Fatal(err)
	}

	// Add same-group standby (online): adopts ha_group & promotes primary to candidates[0].
	cfg, notice, err := nodeAddHub(nodeAddHubOptions{
		URL:       standbyHub.URL,
		SameGroup: true,
		Client:    standbyHub.Client(),
	})
	if err != nil {
		t.Fatalf("nodeAddHub(same-group): %v", err)
	}
	if notice != "" {
		t.Fatalf("unexpected offline notice for online hub: %q", notice)
	}
	if len(cfg.Candidates) != 2 || cfg.HAGroup != "grp-cli" || cfg.Candidates[0].Priority != 0 || cfg.Candidates[1].Token != "" {
		t.Fatalf("unexpected candidates after --same-group: %+v", cfg)
	}

	// Mismatched ha_group must fail.
	if _, _, err := nodeAddHub(nodeAddHubOptions{
		URL:       standbyHub.URL,
		SameGroup: true,
		HAGroup:   "wrong-group",
		Client:    standbyHub.Client(),
	}); err == nil {
		t.Fatalf("expected ha_group mismatch error")
	}

	// List hubs returns both candidates with standby probe info.
	view, err := nodeListHubs(context.Background(), standbyHub.Client(), true)
	if err != nil || len(view.Candidates) != 2 || view.FailoverPolicy != "auto" {
		t.Fatalf("nodeListHubs: view=%+v err=%v", view, err)
	}
	if !view.Candidates[1].Reachable || view.Candidates[1].Role != "standby" || !view.Candidates[1].InheritedToken {
		t.Fatalf("unexpected standby list entry: %+v", view.Candidates[1])
	}

	// Failover policy validation & update.
	if _, err := nodeSetFailoverPolicy("invalid"); err == nil {
		t.Fatal("expected invalid failover policy error")
	}
	if cfg, err = nodeSetFailoverPolicy("manual"); err != nil || cfg.FailoverPolicy != "manual" {
		t.Fatalf("nodeSetFailoverPolicy(manual): cfg=%+v err=%v", cfg, err)
	}

	// Remove standby candidate succeeds; removing the last remaining candidate fails.
	if cfg, err = nodeRemoveHub(standbyHub.URL); err != nil || len(cfg.Candidates) != 1 {
		t.Fatalf("nodeRemoveHub(standby): cfg=%+v err=%v", cfg, err)
	}
	if _, err := nodeRemoveHub("http://127.0.0.1:17001"); err == nil {
		t.Fatal("expected error when removing last hub candidate")
	}
}

func TestNodePaneContextHAValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	nodeSrv := &Server{home: dir, node: true}
	nodeSrv.setNodeSessionIdentity("dev-node-c", 5)
	h := nodeSrv.NodeRoutes()

	postCtx := func(pc nodePaneContext) *httptest.ResponseRecorder {
		b, _ := json.Marshal(pc)
		req := httptest.NewRequest(http.MethodPost, "/api/node/pane-context", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Valid payload at epoch=5 accepted.
	rec := postCtx(nodePaneContext{
		PaneID:      "%1",
		WorkerID:    "wk-incarnation-1",
		DeviceID:    "dev-node-c",
		Epoch:       5,
		Name:        "worker-alpha",
		Kind:        "claude",
		MarkStarted: true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("valid pane context = %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Stale epoch (4 < 5) rejected with 409.
	rec = postCtx(nodePaneContext{
		PaneID:   "%1",
		WorkerID: "wk-incarnation-1",
		DeviceID: "dev-node-c",
		Epoch:    4,
		Name:     "worker-alpha",
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stale_epoch") {
		t.Fatalf("stale epoch = %d %s, want 409 stale_epoch", rec.Code, rec.Body.String())
	}

	// 3. Wrong DeviceID rejected with 409.
	rec = postCtx(nodePaneContext{
		PaneID:   "%1",
		WorkerID: "wk-incarnation-1",
		DeviceID: "dev-other",
		Epoch:    5,
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "device_id mismatch") {
		t.Fatalf("wrong device_id = %d %s, want 409 device_id mismatch", rec.Code, rec.Body.String())
	}

	// 4. Mismatched WorkerID without MarkStarted at same epoch rejected with 409.
	rec = postCtx(nodePaneContext{
		PaneID:   "%1",
		WorkerID: "wk-other-incarnation",
		DeviceID: "dev-node-c",
		Epoch:    5,
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "worker_id mismatch") {
		t.Fatalf("wrong worker_id = %d %s, want 409 worker_id mismatch", rec.Code, rec.Body.String())
	}

	// 5. Fresh launch (MarkStarted: true) on reused pane updates WorkerID cleanly.
	rec = postCtx(nodePaneContext{
		PaneID:      "%1",
		WorkerID:    "wk-incarnation-2",
		DeviceID:    "dev-node-c",
		Epoch:       6,
		Name:        "worker-beta",
		MarkStarted: true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("fresh pane launch = %d: %s", rec.Code, rec.Body.String())
	}

	// Keep unused imports happy if adjusted.
	_ = io.Discard
	_ = os.DevNull
}

func TestNodeSessionGracefulDrainWaitsForInFlightHTTP(t *testing.T) {
	t.Parallel()
	srvA, _, hA := newHATestHub(t, "owner-drain")
	devA, tokA := pairTestDevice(t, srvA, "machine", "node-drain")
	tsA := httptest.NewServer(hA)
	defer tsA.Close()

	nodeDir := t.TempDir()
	nodeHerdr := newHerdr(filepath.Join(nodeDir, "herdr.sock"), "node-drain", nodeDir)
	defer nodeHerdr.Close()

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agents/w1/prompt" {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "drained": true})
			return
		}
		http.NotFound(w, r)
	})

	sessCtx, sessCancel := context.WithCancel(context.Background())
	sessDone := make(chan error, 1)
	go func() {
		sessDone <- nodeSessionWithOpts(sessCtx, nodeConfig{
			Hub:   tsA.URL,
			ID:    devA.ID,
			Name:  "node-drain",
			Token: tokA,
		}, "node-drain", nodeDir, "collie", nodeHerdr, api, nodeSessionOpts{
			drainTimeout: 2 * time.Second,
		})
	}()

	// Wait until node attaches.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if len(srvA.herdr.ConnectedRemoteIDs()) == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	client, err := srvA.herdr.Client(devA.ID)
	if err != nil {
		t.Fatalf("herdr.Client: %v", err)
	}

	reqDone := make(chan int, 1)
	go func() {
		resp, rerr := client.Post("http://node/api/agents/w1/prompt", "application/json", strings.NewReader(`{"text":"hi"}`))
		if rerr != nil {
			reqDone <- 0
			return
		}
		resp.Body.Close()
		reqDone <- resp.StatusCode
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight prompt did not arrive")
	}

	// Cancel session context while HTTP prompt is still running: graceful drain
	// must NOT kill the yamux session until the in-flight HTTP request completes!
	sessCancel()
	select {
	case <-sessDone:
		t.Fatal("session exited before in-flight HTTP request finished draining")
	case <-time.After(150 * time.Millisecond):
	}

	close(release)
	select {
	case code := <-reqDone:
		if code != http.StatusOK {
			t.Fatalf("drained HTTP request status = %d, want 200", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight HTTP request never completed")
	}
	select {
	case <-sessDone:
	case <-time.After(3 * time.Second):
		t.Fatal("session did not exit after drain completed")
	}
}
