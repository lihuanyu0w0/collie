package collie

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeWitnessClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeWitnessClock(start time.Time) *fakeWitnessClock {
	return &fakeWitnessClock{now: start.UTC()}
}

func (c *fakeWitnessClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeWitnessClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func witnessJSONCall[T any](t *testing.T, baseURL, token, method, path string, body any) (int, T) {
	t.Helper()
	var reqBody *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		reqBody = bytes.NewReader(b)
	} else {
		reqBody = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, baseURL+path, reqBody)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("%s %s Cache-Control = %q, want no-store", method, path, cc)
	}
	var out T
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s %s response (HTTP %d): %v", method, path, resp.StatusCode, err)
	}
	return resp.StatusCode, out
}

func TestWitnessAcquireRenewReleaseAndEpochMonotonicity(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "witness.db")
	db, err := openWitnessDB(dbPath)
	if err != nil {
		t.Fatalf("openWitnessDB: %v", err)
	}
	defer db.Close()

	clk := newFakeWitnessClock(time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC))
	ws := newWitnessService(db, "wit-secret", 0, clk.Now)
	ts := httptest.NewServer(ws.Routes())
	defer ts.Close()

	// Empty group status before first acquire (Contract C: ?group=<gid>).
	code, st := witnessJSONCall[witnessStatusResponse](t, ts.URL, "wit-secret", http.MethodGet, "/v1/lease/status?group=g1", nil)
	if code != http.StatusOK || !st.OK || st.Exists || !st.Expired || st.Epoch != 0 {
		t.Fatalf("empty status = HTTP %d %+v", code, st)
	}

	// Hub A acquires lease -> epoch 1.
	code, acq := witnessJSONCall[witnessLeaseResponse](t, ts.URL, "wit-secret", http.MethodPost, "/v1/lease/acquire", witnessAcquireRequest{
		HAGroup:   "g1",
		HolderID:  "hub-a",
		HolderURL: "http://10.0.0.1:7788",
		TTLMS:     15000,
	})
	if code != http.StatusOK || !acq.OK || acq.Epoch != 1 || acq.HolderID != "hub-a" || acq.ExpiresInMS != 15000 {
		t.Fatalf("hub-a acquire = HTTP %d %+v", code, acq)
	}

	// Advance 5s -> Hub B is rejected with 409 lease_held and retry_after_ms=10000.
	clk.Advance(5 * time.Second)
	code, acqB := witnessJSONCall[witnessLeaseResponse](t, ts.URL, "wit-secret", http.MethodPost, "/v1/lease/acquire", witnessAcquireRequest{
		HAGroup:   "g1",
		HolderID:  "hub-b",
		HolderURL: "http://10.0.0.2:7788",
		TTLMS:     15000,
	})
	if code != http.StatusConflict || acqB.OK || acqB.Error != "lease_held" || acqB.HolderID != "hub-a" || acqB.Epoch != 1 || acqB.RetryAfterMS != 10000 {
		t.Fatalf("hub-b active conflict = HTTP %d %+v", code, acqB)
	}

	// Hub A renews -> succeeds and extends lease by 15s from T+5s (to T+20s).
	code, ren := witnessJSONCall[witnessLeaseResponse](t, ts.URL, "wit-secret", http.MethodPost, "/v1/lease/renew", witnessRenewRequest{
		HAGroup:  "g1",
		HolderID: "hub-a",
		Epoch:    1,
		TTLMS:    15000,
	})
	if code != http.StatusOK || !ren.OK || ren.Epoch != 1 || ren.ExpiresInMS != 15000 {
		t.Fatalf("hub-a renew = HTTP %d %+v", code, ren)
	}

	// Wrong holder / wrong epoch renew -> 409.
	code, badRen := witnessJSONCall[witnessLeaseResponse](t, ts.URL, "wit-secret", http.MethodPost, "/v1/lease/renew", witnessRenewRequest{
		HAGroup:  "g1",
		HolderID: "hub-b",
		Epoch:    1,
		TTLMS:    15000,
	})
	if code != http.StatusConflict || badRen.Error != "epoch_mismatch_or_expired" || badRen.CurrentEpoch != 1 {
		t.Fatalf("wrong holder renew = HTTP %d %+v", code, badRen)
	}

	// Advance 15s (T+20s, expired) -> Hub B takes over with epoch 2.
	clk.Advance(15 * time.Second)
	code, acqB = witnessJSONCall[witnessLeaseResponse](t, ts.URL, "wit-secret", http.MethodPost, "/v1/lease/acquire", witnessAcquireRequest{
		HAGroup:   "g1",
		HolderID:  "hub-b",
		HolderURL: "http://10.0.0.2:7788",
		TTLMS:     15000,
	})
	if code != http.StatusOK || !acqB.OK || acqB.Epoch != 2 || acqB.HolderID != "hub-b" {
		t.Fatalf("hub-b takeover = HTTP %d %+v", code, acqB)
	}

	// Old Hub A renew with epoch=1 must be rejected with current_epoch=2.
	code, oldRen := witnessJSONCall[witnessLeaseResponse](t, ts.URL, "wit-secret", http.MethodPost, "/v1/lease/renew", witnessRenewRequest{
		HAGroup:  "g1",
		HolderID: "hub-a",
		Epoch:    1,
		TTLMS:    15000,
	})
	if code != http.StatusConflict || oldRen.CurrentEpoch != 2 {
		t.Fatalf("stale hub-a renew = HTTP %d %+v", code, oldRen)
	}

	// Hub B releases lease -> expires_at_ms=0 while preserving epoch=2.
	code, rel := witnessJSONCall[witnessLeaseResponse](t, ts.URL, "wit-secret", http.MethodPost, "/v1/lease/release", witnessReleaseRequest{
		HAGroup:  "g1",
		HolderID: "hub-b",
		Epoch:    2,
	})
	if code != http.StatusOK || !rel.OK || !rel.Released || rel.Epoch != 2 {
		t.Fatalf("hub-b release = HTTP %d %+v", code, rel)
	}

	code, st = witnessJSONCall[witnessStatusResponse](t, ts.URL, "wit-secret", http.MethodGet, "/v1/lease/status?group=g1", nil)
	if code != http.StatusOK || !st.Exists || !st.Expired || st.Epoch != 2 || st.RemainingMS != 0 {
		t.Fatalf("post-release status = HTTP %d %+v", code, st)
	}

	// Hub A immediately acquires after release -> epoch advances to 3 (monotonic).
	code, acq = witnessJSONCall[witnessLeaseResponse](t, ts.URL, "wit-secret", http.MethodPost, "/v1/lease/acquire", witnessAcquireRequest{
		HAGroup:   "g1",
		HolderID:  "hub-a",
		HolderURL: "http://10.0.0.1:7788",
		TTLMS:     15000,
	})
	if code != http.StatusOK || !acq.OK || acq.Epoch != 3 {
		t.Fatalf("hub-a post-release acquire = HTTP %d %+v", code, acq)
	}

	// min_epoch floor raises epoch monotonically on next takeover.
	clk.Advance(16 * time.Second)
	code, acqB = witnessJSONCall[witnessLeaseResponse](t, ts.URL, "wit-secret", http.MethodPost, "/v1/lease/acquire", witnessAcquireRequest{
		HAGroup:   "g1",
		HolderID:  "hub-b",
		HolderURL: "http://10.0.0.2:7788",
		TTLMS:     15000,
		MinEpoch:  10,
	})
	if code != http.StatusOK || !acqB.OK || acqB.Epoch != 10 {
		t.Fatalf("min_epoch takeover = HTTP %d %+v", code, acqB)
	}
}

func TestWitnessBootGraceBlocksTakeoverAllowsExistingHolder(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "witness.db")
	db, err := openWitnessDB(dbPath)
	if err != nil {
		t.Fatalf("openWitnessDB: %v", err)
	}
	clk := newFakeWitnessClock(time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC))

	// First Witness run grants epoch=4 to hub-a.
	ws1 := newWitnessService(db, "", 0, clk.Now)
	code, acq := ws1.Acquire(witnessAcquireRequest{
		HAGroup:   "g-grace",
		HolderID:  "hub-a",
		HolderURL: "http://hub-a:7788",
		TTLMS:     10000,
		MinEpoch:  4,
	})
	if code != http.StatusOK || acq.Epoch != 4 {
		t.Fatalf("seed acquire = HTTP %d %+v", code, acq)
	}
	_ = db.Close()

	// Witness restarts with 15s boot grace window.
	db2, err := openWitnessDB(dbPath)
	if err != nil {
		t.Fatalf("reopen witness db: %v", err)
	}
	defer db2.Close()
	ws2 := newWitnessService(db2, "", 15*time.Second, clk.Now)

	// Existing holder hub-a can renew during boot grace.
	clk.Advance(2 * time.Second)
	code, ren := ws2.Renew(witnessRenewRequest{
		HAGroup:  "g-grace",
		HolderID: "hub-a",
		Epoch:    4,
		TTLMS:    8000, // expires at T+10s
	})
	if code != http.StatusOK || !ren.OK || ren.Epoch != 4 {
		t.Fatalf("existing holder renew during boot grace = HTTP %d %+v", code, ren)
	}

	// Advance to T+11s: lease is expired, but still inside 15s boot grace.
	// Competing hub-b MUST be blocked by boot_grace_active.
	clk.Advance(9 * time.Second)
	code, acqB := ws2.Acquire(witnessAcquireRequest{
		HAGroup:   "g-grace",
		HolderID:  "hub-b",
		HolderURL: "http://hub-b:7788",
		TTLMS:     10000,
	})
	if code != http.StatusConflict || acqB.Error != "boot_grace_active" || acqB.RetryAfterMS <= 0 {
		t.Fatalf("hub-b during boot grace = HTTP %d %+v", code, acqB)
	}

	// Same holder hub-a can re-acquire cleanly during boot grace (epoch increments because expired).
	code, acqA := ws2.Acquire(witnessAcquireRequest{
		HAGroup:   "g-grace",
		HolderID:  "hub-a",
		HolderURL: "http://hub-a:7788",
		TTLMS:     4000, // expires at T+15s
	})
	if code != http.StatusOK || !acqA.OK || acqA.Epoch != 5 {
		t.Fatalf("same holder re-acquire during boot grace = HTTP %d %+v", code, acqA)
	}

	// Advance to T+16s (past boot grace AND lease expiry) -> hub-b can now take over.
	clk.Advance(5 * time.Second)
	code, acqB = ws2.Acquire(witnessAcquireRequest{
		HAGroup:   "g-grace",
		HolderID:  "hub-b",
		HolderURL: "http://hub-b:7788",
		TTLMS:     10000,
	})
	if code != http.StatusOK || !acqB.OK || acqB.Epoch != 6 || acqB.HolderID != "hub-b" {
		t.Fatalf("hub-b post-grace takeover = HTTP %d %+v", code, acqB)
	}
}

func TestWitnessBearerAuthAndCLIClassification(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "witness.db")
	db, err := openWitnessDB(dbPath)
	if err != nil {
		t.Fatalf("openWitnessDB: %v", err)
	}
	defer db.Close()

	ws := newWitnessService(db, "top-secret-token", 0, time.Now)
	ts := httptest.NewServer(ws.Routes())
	defer ts.Close()

	// Missing token -> 401.
	code, _ := witnessJSONCall[witnessLeaseResponse](t, ts.URL, "", http.MethodGet, "/v1/lease/status?group=g1", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("no-token status = %d, want 401", code)
	}
	// Wrong token -> 401.
	code, _ = witnessJSONCall[witnessLeaseResponse](t, ts.URL, "wrong-token", http.MethodGet, "/v1/lease/status?group=g1", nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("wrong-token status = %d, want 401", code)
	}
	// Valid token -> 200.
	code, st := witnessJSONCall[witnessStatusResponse](t, ts.URL, "top-secret-token", http.MethodGet, "/v1/lease/status?group=g1", nil)
	if code != http.StatusOK || !st.OK {
		t.Fatalf("valid-token status = HTTP %d %+v", code, st)
	}

	if got := classifyMainArg("witness"); got != mainActionWitness {
		t.Fatalf("classifyMainArg(\"witness\") = %v, want mainActionWitness", got)
	}
	if !strings.Contains(serveUsageHeader, "collie witness ") {
		t.Fatalf("serveUsageHeader missing collie witness usage line:\n%s", serveUsageHeader)
	}
}
