package collie

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newFlushUnlockTestEnv(t *testing.T) (*Server, *Super, *PeerManager) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "herd.db")
	db, err := openDB(dbPath)
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	roDB, err := openReadOnlyDB(dbPath)
	if err != nil {
		_ = db.Close()
		t.Fatalf("openReadOnlyDB: %v", err)
	}

	srv := &Server{home: dir, dataDir: dir}
	srv.seen.attachDB(db)
	sp := &Super{
		s:    srv,
		db:   db,
		roDB: roDB,
		dir:  dir,
		st:   defaultState(dir),
		subs: map[chan struct{}]bool{},
	}
	pm := newPeerManager(sp, db, nil)
	sp.peers = pm
	srv.sup = sp

	t.Cleanup(func() {
		pm.Stop(2 * time.Second)
		_ = srv.seen.flush()
		_ = roDB.Close()
		_ = db.Close()
	})
	return srv, sp, pm
}

// TestWorkerStateSnapshotDoesNotHoldSuperLockWhenPrimaryDBBusy reproduces the
// exact production stall where a slow primary SQLite writer (fsync) caused
// workerStateSnapshot -> seen.statusSince -> writeDisk to block while holding
// Super.mu, freezing all callers across the hub.
func TestWorkerStateSnapshotDoesNotHoldSuperLockWhenPrimaryDBBusy(t *testing.T) {
	t.Parallel()
	srv, sp, pm := newFlushUnlockTestEnv(t)

	now := time.Now().Truncate(time.Second)
	p := testPeerRecord("peer-cold", "hub_cold", "Cold Peer", "active", now.Add(-time.Minute).Unix())
	if err := pm.savePeer(p); err != nil {
		t.Fatalf("savePeer: %v", err)
	}
	if err := pm.savePendingRepair(&peerPendingRepair{
		PeerID:          "peer-cold",
		HubID:           "hub_cold",
		RemoteName:      "Cold Peer",
		Addrs:           []string{"http://127.0.0.1:19999"},
		LinkMode:        peerLinkDirect,
		RequestApproval: true,
		CreatedAt:       now.Unix(),
	}); err != nil {
		t.Fatalf("savePendingRepair: %v", err)
	}
	// Explicitly invalidate summary cache so superStateFromLive, Summary, ListViews,
	// and GetPeerView MUST hit peer_store queries on a cold cache while primary DB is held.
	pm.invalidateSummaryCache()

	sp.mu.Lock()
	sp.st.Workers["w-alpha"] = &Worker{
		ID:          "w1",
		Name:        "w-alpha",
		Kind:        "codex",
		PaneID:      "ws1:p1",
		WorkspaceID: "ws1",
		Status:      workerStatusWorking,
		CreatedAt:   now.Add(-time.Minute),
		generation:  1,
	}
	sp.mu.Unlock()

	live := workerLiveSnapshot{
		at: now,
		byPane: map[string]liveAgent{
			"ws1:p1": {
				Pane:      "ws1:p1",
				Workspace: "ws1",
				Name:      "w-alpha",
				Kind:      "codex",
				Status:    workerStatusDone,
			},
		},
	}

	// Hold the single primary SQLite connection to simulate a slow fsync writer.
	tx, err := sp.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin: %v", err)
	}
	released := false
	defer func() {
		if !released {
			_ = tx.Rollback()
		}
	}()

	// 1. workerStateSnapshot must complete immediately without blocking on SQLite
	// or holding Super.mu across DB I/O.
	snapCh := make(chan workerStateSnap, 1)
	go func() {
		snapCh <- srv.workerStateSnapshot(live, now)
	}()
	select {
	case snap := <-snapCh:
		got, ok := snap.byPane["ws1:p1"]
		if !ok || got.status != workerStatusDone {
			t.Fatalf("workerStateSnapshot pane = (%+v, %v), want status=done", got, ok)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("workerStateSnapshot blocked while primary SQLite connection was busy")
	}

	// 2. Concurrent Super.mu acquisition must succeed while primary DB tx stays held.
	lockDone := make(chan struct{})
	go func() {
		sp.mu.Lock()
		_ = len(sp.st.Workers)
		sp.mu.Unlock()
		close(lockDone)
	}()
	select {
	case <-lockDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Super.mu was blocked after workerStateSnapshot during slow primary DB")
	}

	// 3. superStateFromLive (with cold PeerManager.Summary cache), Summary,
	// ListViews, and GetPeerView must all return without blocking on primary SQLite.
	viewCh := make(chan superView, 1)
	go func() {
		viewCh <- srv.superStateFromLive(context.Background(), nil, live, superStateOpts{now: now}, nil)
	}()
	select {
	case v := <-viewCh:
		if len(v.Workers) != 1 || v.Workers[0].Status != workerStatusDone {
			t.Fatalf("superStateFromLive workers = %+v, want 1 done worker", v.Workers)
		}
		if v.PeersSummary == nil || v.PeersSummary.Total != 1 || v.PeersSummary.PendingIncoming != 1 {
			t.Fatalf("cold Summary via superStateFromLive = %+v, want Total=1 PendingIncoming=1", v.PeersSummary)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("superStateFromLive blocked while primary SQLite connection was busy")
	}
	pm.invalidateSummaryCache()
	peerViewsDone := make(chan error, 1)
	go func() {
		sum := pm.Summary()
		if sum.Total != 1 || sum.PendingIncoming != 1 {
			peerViewsDone <- fmt.Errorf("cold Summary = %+v, want Total=1 PendingIncoming=1", sum)
			return
		}
		views, err := pm.ListViews()
		if err != nil || len(views) != 1 || !views[0].PendingRepair {
			peerViewsDone <- fmt.Errorf("ListViews = (%+v, %v), want 1 view with PendingRepair", views, err)
			return
		}
		gv, err := pm.GetPeerView("peer-cold")
		if err != nil || gv == nil || !gv.PendingRepair {
			peerViewsDone <- fmt.Errorf("GetPeerView = (%+v, %v), want PendingRepair", gv, err)
			return
		}
		peerViewsDone <- nil
	}()
	select {
	case err := <-peerViewsDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("PeerManager Summary/ListViews/GetPeerView blocked while primary SQLite connection was busy")
	}

	// 4. POST /api/seen must return 200 immediately even while primary SQLite is blocked.
	time.Sleep(2 * time.Millisecond)
	seenDone := make(chan int, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/seen", bytes.NewBufferString(`{"pane":"ws1:p1"}`))
		rec := httptest.NewRecorder()
		srv.seenPane(rec, req)
		seenDone <- rec.Code
	}()
	select {
	case code := <-seenDone:
		if code != http.StatusOK {
			t.Fatalf("POST /api/seen status = %d, want 200", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("POST /api/seen blocked while primary SQLite connection was busy")
	}

	// Release primary SQLite write lock and drain deferred seen persistence.
	_ = tx.Rollback()
	released = true
	if err := srv.seen.flush(); err != nil {
		t.Fatalf("seen.flush: %v", err)
	}

	// Verify deferred watermarks survived into SQLite across restart.
	var restarted seenPanes
	restarted.attachDB(sp.db)
	if got := restarted.status("ws1:p1", workerStatusDone); got != workerStatusIdle {
		t.Fatalf("after restart seen status = %q, want idle", got)
	}
}

func TestSeenPanesCoalescingErrorRecoveryAndShutdownDrain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()

	var sp seenPanes
	sp.attachDB(db)

	enteredFirst := make(chan struct{})
	releaseFirst := make(chan struct{})
	var writes atomic.Int32
	var active atomic.Int32
	var maxConcurrent atomic.Int32

	sp.writeFn = func(targetDB *sql.DB, payload []byte) error {
		cur := active.Add(1)
		defer active.Add(-1)
		for {
			prev := maxConcurrent.Load()
			if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
				break
			}
		}
		n := writes.Add(1)
		if n == 1 {
			close(enteredFirst)
			<-releaseFirst
			return errors.New("simulated transient disk failure")
		}
		_, err := targetDB.Exec(upsertKVSQL, seenPanesKVKey, string(payload))
		return err
	}

	// Trigger first async persist and pause inside writeFn.
	if _, dirty := sp.statusSinceInMem("p1", workerStatusDone, time.Time{}); !dirty {
		t.Fatal("expected dirty=true on initial done observation")
	}
	sp.schedulePersist()
	select {
	case <-enteredFirst:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first seen persist attempt")
	}

	// While write #1 is stalled, apply additional updates; they must stay non-blocking.
	time.Sleep(2 * time.Millisecond)
	sp.markInMem("p1")
	sp.statusSinceInMem("p2", workerStatusDone, time.Time{})
	sp.schedulePersist()

	// Release write #1 with simulated failure; dirty state must be preserved.
	close(releaseFirst)
	if err := sp.flush(); err != nil {
		t.Fatalf("seen.flush retry failed: %v", err)
	}
	if maxConcurrent.Load() > 1 {
		t.Fatalf("seenPanes writes overlapped: maxConcurrent=%d", maxConcurrent.Load())
	}
	if writes.Load() < 2 {
		t.Fatalf("expected retry after transient failure, writes=%d", writes.Load())
	}

	// Stress concurrent schedulePersist + flush under -race to verify barrier safety.
	var stressWG sync.WaitGroup
	stressWG.Add(2)
	go func() {
		defer stressWG.Done()
		for i := 0; i < 20; i++ {
			sp.markInMem(fmt.Sprintf("stress-%d", i%4))
			sp.schedulePersist()
		}
	}()
	go func() {
		defer stressWG.Done()
		for i := 0; i < 20; i++ {
			_ = sp.flush()
		}
	}()
	stressWG.Wait()
	if err := sp.flush(); err != nil {
		t.Fatalf("final seen.flush: %v", err)
	}

	// Reopen from SQLite and verify the latest coalesced state (both p1 marked and p2 done) persisted.
	var reloaded seenPanes
	reloaded.attachDB(db)
	if got := reloaded.status("p1", workerStatusDone); got != workerStatusIdle {
		t.Fatalf("reloaded p1 status = %q, want idle", got)
	}
	if got := reloaded.status("p2", workerStatusDone); got != workerStatusDone {
		t.Fatalf("reloaded p2 status = %q, want done", got)
	}
}

func TestTouchPeerLastOKCoalescedAsyncAndOutboxReadIsolated(t *testing.T) {
	t.Parallel()
	_, sp, pm := newFlushUnlockTestEnv(t)

	base := time.Now().Truncate(time.Second)
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("peer-%d", i)
		p := testPeerRecord(id, fmt.Sprintf("hub_%d", i), fmt.Sprintf("Peer %d", i), "active", base.Add(-10*time.Minute).Unix())
		p.LinkMode = peerLinkPullServer
		if err := pm.savePeer(p); err != nil {
			t.Fatalf("savePeer %s: %v", id, err)
		}
	}

	// Hold the single primary SQLite connection to simulate a slow fsync writer.
	tx, err := sp.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin: %v", err)
	}
	released := false
	defer func() {
		if !released {
			_ = tx.Rollback()
		}
	}()

	// Heartbeat touches must coalesce asynchronously and never block callers.
	touchDone := make(chan struct{})
	go func() {
		pm.touchPeerLastOK("peer-1", false)
		pm.touchPeerLastOK("peer-2", false)
		pm.touchPeerLastOK("peer-3", true)
		close(touchDone)
	}()
	select {
	case <-touchDone:
	case <-time.After(2 * time.Second):
		t.Fatal("touchPeerLastOK blocked while primary SQLite connection was busy")
	}

	// Outbox fetch and peer metadata reads must use readDB and never block on primary writer.
	// Note: tx stays open until AFTER readDone returns, so any accidental use of sp.db
	// (MaxOpenConns=1) deadlocks past this timeout regardless of host load.
	readDone := make(chan error, 1)
	go func() {
		if _, _, err := pm.fetchOutboxBatch("peer-1", 10); err != nil {
			readDone <- fmt.Errorf("fetchOutboxBatch: %w", err)
			return
		}
		p1, err := pm.GetPeer("peer-1")
		if err != nil || p1 == nil {
			readDone <- fmt.Errorf("GetPeer: %v %v", p1, err)
			return
		}
		if p1.LastOKAt < base.Unix() {
			readDone <- fmt.Errorf("GetPeer overlay LastOKAt=%d, want >= %d", p1.LastOKAt, base.Unix())
			return
		}
		peers, err := pm.ListPeers()
		if err != nil || len(peers) != 3 {
			readDone <- fmt.Errorf("ListPeers: len=%d err=%v", len(peers), err)
			return
		}
		readDone <- nil
	}()
	select {
	case err := <-readDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fetchOutboxBatch/GetPeer/ListPeers blocked while primary SQLite connection was busy")
	}

	// Release primary SQLite lock and verify Stop drains all pending heartbeats to SQLite.
	_ = tx.Rollback()
	released = true
	pm.Stop(2 * time.Second)

	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("peer-%d", i)
		var persisted int64
		if err := sp.db.QueryRow(`SELECT last_ok_at FROM peers WHERE id = ?`, id).Scan(&persisted); err != nil {
			t.Fatalf("query last_ok_at %s: %v", id, err)
		}
		if persisted < base.Unix() {
			t.Fatalf("peer %s last_ok_at = %d, want >= %d", id, persisted, base.Unix())
		}
	}
}

func TestTouchPeerLastOKFailureRecoveryAndMonotonicUpdate(t *testing.T) {
	t.Parallel()
	_, sp, pm := newFlushUnlockTestEnv(t)

	now := time.Now().Truncate(time.Second)
	older := now.Add(-5 * time.Minute)
	newer := now.Add(5 * time.Minute)

	p := testPeerRecord("peer-rec", "hub_rec", "Peer Rec", "active", older.Unix())
	p.LinkMode = peerLinkPullServer
	if err := pm.savePeer(p); err != nil {
		t.Fatalf("savePeer: %v", err)
	}

	var attempts atomic.Int32
	firstEntered := make(chan struct{})
	firstRelease := make(chan struct{})
	pm.lastOKWriteFn = func(db *sql.DB, batch map[string]int64) error {
		if attempts.Add(1) == 1 {
			close(firstEntered)
			<-firstRelease
			return errors.New("disk I/O timeout")
		}
		return writePeerLastOKBatch(db, batch)
	}

	pm.nowFn = func() time.Time { return now }
	pm.touchPeerLastOK("peer-rec", true)

	select {
	case <-firstEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first heartbeat batch write")
	}

	// Let first write fail; pendingLastOK must preserve the failed timestamp.
	close(firstRelease)
	if err := pm.flushLastOK(); err != nil {
		t.Fatalf("flushLastOK retry failed: %v", err)
	}
	var got int64
	if err := sp.db.QueryRow(`SELECT last_ok_at FROM peers WHERE id = 'peer-rec'`).Scan(&got); err != nil {
		t.Fatalf("query last_ok_at: %v", err)
	}
	if got != now.Unix() {
		t.Fatalf("persisted last_ok_at = %d, want %d", got, now.Unix())
	}

	// Advance last_ok_at directly in DB to a newer timestamp; a stale batch write
	// must never regress last_ok_at backwards.
	if _, err := sp.db.Exec(`UPDATE peers SET last_ok_at = ? WHERE id = 'peer-rec'`, newer.Unix()); err != nil {
		t.Fatalf("update newer last_ok_at: %v", err)
	}
	pm.nowFn = func() time.Time { return older }
	pm.touchPeerLastOK("peer-rec", true)
	if err := pm.flushLastOK(); err != nil {
		t.Fatalf("flushLastOK stale: %v", err)
	}
	if err := sp.db.QueryRow(`SELECT last_ok_at FROM peers WHERE id = 'peer-rec'`).Scan(&got); err != nil {
		t.Fatalf("query monotonic last_ok_at: %v", err)
	}
	if got != newer.Unix() {
		t.Fatalf("stale heartbeat regressed last_ok_at to %d, want %d", got, newer.Unix())
	}
}

func TestRouterEndedSessionAndLockedReadsIsolatedFromPrimaryWriter(t *testing.T) {
	t.Parallel()
	_, sp, _ := newFlushUnlockTestEnv(t)

	now := time.Now().Truncate(time.Second)
	endedRaw, err := json.Marshal([]*Ended{{
		Name:    routerName,
		Kind:    "codex",
		Session: "sess-retired-1",
	}})
	if err != nil {
		t.Fatalf("marshal ended_sessions: %v", err)
	}
	if _, err := sp.db.Exec(upsertKVSQL, "ended_sessions", string(endedRaw)); err != nil {
		t.Fatalf("seed ended_sessions: %v", err)
	}
	if _, err := sp.db.Exec(upsertKVSQL, "last_dream", now.UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("seed last_dream: %v", err)
	}
	rec := &approvalToken{
		Token:     "apv_ro_test_1",
		EntryID:   "e101",
		Thread:    mainThread,
		Action:    "github_comment",
		Target:    "org/repo#1",
		Options:   []string{"Approve", "Cancel"},
		Status:    approvalStatusActive,
		CreatedAt: now,
		ExpiresAt: now.Add(time.Hour),
	}
	if err := writeApprovalToken(sp.db, rec); err != nil {
		t.Fatalf("writeApprovalToken: %v", err)
	}

	// Hold the single primary SQLite connection.
	tx, err := sp.db.Begin()
	if err != nil {
		t.Fatalf("db.Begin: %v", err)
	}
	defer tx.Rollback()

	done := make(chan error, 1)
	go func() {
		if !sp.isEndedRouterSession("codex", "sess-retired-1") {
			done <- errors.New("isEndedRouterSession returned false, want true")
			return
		}
		if sp.lastDream().IsZero() {
			done <- errors.New("lastDream returned zero time")
			return
		}
		_ = sp.minRecentEntryNum7d()
		sp.mu.Lock()
		gotByTok := sp.lookupApprovalTokenLocked("apv_ro_test_1")
		gotByEntry := sp.findApprovalByEntryLocked("e101")
		sp.mu.Unlock()
		if gotByTok == nil || gotByEntry == nil {
			done <- fmt.Errorf("approval lookup failed: byTok=%v byEntry=%v", gotByTok, gotByEntry)
			return
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("read-only queries blocked while primary SQLite connection was busy")
	}
}

func TestFlushSlowDiskNonBlockingSerializationFailureRecoveryAndShutdown(t *testing.T) {
	t.Parallel()
	_, sp, _ := newFlushUnlockTestEnv(t)

	// 1. Slow disk (250ms simulated fsync) must never block Super.mu callers,
	//    and concurrent flushes must serialize strictly in order without an older
	//    snapshot overwriting a newer snapshot.
	var activeFlushes atomic.Int32
	var maxConcurrent atomic.Int32
	var callNum atomic.Int32
	firstEntered := make(chan struct{})
	firstRelease := make(chan struct{})
	var failNext atomic.Bool

	sp.flushSaveFn = func(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) {
		cur := activeFlushes.Add(1)
		defer activeFlushes.Add(-1)
		for {
			prev := maxConcurrent.Load()
			if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
				break
			}
		}
		n := callNum.Add(1)
		if n == 1 {
			close(firstEntered)
			<-firstRelease
		} else {
			time.Sleep(30 * time.Millisecond)
		}
		if failNext.Load() {
			return nil, errors.New("simulated fsync EIO")
		}
		return saveStateCachedWithSearchDelta(db, st, deletedTimers, cache)
	}

	sp.mu.Lock()
	sp.addEntryLocked("collie", mainThread, "entry-v1", "", "")
	sp.mu.Unlock()

	errCh1 := make(chan error, 1)
	go func() {
		errCh1 <- sp.flushErr()
	}()
	select {
	case <-firstEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for flush #1")
	}

	// While flush #1 is blocked simulating a slow fsync (firstRelease is not closed
	// until AFTER this loop completes, so holding Super.mu across flush would deadlock):
	// - high-frequency Super.mu readers & writers must complete without waiting on disk;
	// - concurrent flush #2 must wait on flushMu and then persist the newer state.
	lockDone := make(chan struct{})
	go func() {
		for i := 0; i < 20; i++ {
			sp.mu.Lock()
			_ = len(sp.st.Entries)
			sp.mu.Unlock()
		}
		close(lockDone)
	}()
	select {
	case <-lockDone:
	case <-time.After(2 * time.Second):
		t.Fatal("20 Super.mu acquisitions blocked while slow flush was in flight")
	}

	sp.mu.Lock()
	sp.addEntryLocked("collie", mainThread, "entry-v2", "", "")
	sp.mu.Unlock()

	errCh2 := make(chan error, 1)
	go func() {
		errCh2 <- sp.flushErr()
	}()

	// Hold flush #1 for 200ms to confirm flush #2 serializes behind it.
	time.Sleep(200 * time.Millisecond)
	if maxConcurrent.Load() > 1 {
		t.Fatalf("concurrent flushes overlapped: maxConcurrent=%d", maxConcurrent.Load())
	}
	close(firstRelease)

	if err := <-errCh1; err != nil {
		t.Fatalf("flush #1 error: %v", err)
	}
	if err := <-errCh2; err != nil {
		t.Fatalf("flush #2 error: %v", err)
	}
	if maxConcurrent.Load() != 1 {
		t.Fatalf("expected strictly serialized flushes, maxConcurrent=%d", maxConcurrent.Load())
	}

	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState after concurrent flush: %v", err)
	}
	if len(reloaded.Entries) != 2 || reloaded.Entries[1].Text != "entry-v2" {
		t.Fatalf("expected entry-v2 preserved in SQLite, got %+v", reloaded.Entries)
	}

	// 2. Write failure must retain dirty flag, deletedTimers, and offWindowAcks,
	//    and subsequent retry must persist all of them cleanly.
	now := time.Now().Truncate(time.Second)
	sp.mu.Lock()
	sp.st.Timers = []*Timer{{ID: "tm-del", Spec: "daily 09:00", Thread: mainThread, Text: "old", NextRun: now, Enabled: true}}
	sp.changedLocked()
	sp.mu.Unlock()
	if err := sp.flushErr(); err != nil {
		t.Fatalf("seed timer flush: %v", err)
	}

	failNext.Store(true)
	sp.mu.Lock()
	sp.st.Timers = nil
	sp.deletedTimers = append(sp.deletedTimers, "tm-del")
	if sp.st.offWindowAcks == nil {
		sp.st.offWindowAcks = map[string]bool{}
	}
	sp.st.offWindowAcks["e1"] = true
	sp.addEntryLocked("collie", mainThread, "entry-after-fail", "", "")
	sp.mu.Unlock()

	if err := sp.flushErr(); err == nil {
		t.Fatal("expected simulated flush failure, got nil")
	}
	sp.mu.Lock()
	if !sp.dirty || len(sp.deletedTimers) != 1 || !sp.st.offWindowAcks["e1"] {
		sp.mu.Unlock()
		t.Fatalf("failed flush dropped dirty state: dirty=%v delTimers=%v acks=%v", sp.dirty, sp.deletedTimers, sp.st.offWindowAcks)
	}
	sp.mu.Unlock()

	failNext.Store(false)
	if err := sp.flushErr(); err != nil {
		t.Fatalf("retry flush after failure: %v", err)
	}
	reloaded, err = loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState after retry: %v", err)
	}
	if len(reloaded.Timers) != 0 {
		t.Fatalf("deleted timer survived retry flush: %+v", reloaded.Timers)
	}
	if len(reloaded.Entries) != 3 || reloaded.Entries[2].Text != "entry-after-fail" {
		t.Fatalf("retried entry missing after recovery: %+v", reloaded.Entries)
	}

	// 3. Shutdown flush must wait for an in-flight slow flush and commit trailing
	//    mutations before returning (zero data loss).
	inFlightStarted := make(chan struct{})
	inFlightRelease := make(chan struct{})
	var shutdownPhase atomic.Int32
	sp.flushSaveFn = func(db *sql.DB, st *State, deletedTimers []string, cache *flushCache) (map[string]string, error) {
		if shutdownPhase.Add(1) == 1 {
			close(inFlightStarted)
			<-inFlightRelease
		}
		return saveStateCachedWithSearchDelta(db, st, deletedTimers, cache)
	}
	sp.mu.Lock()
	sp.addEntryLocked("collie", mainThread, "entry-inflight", "", "")
	sp.mu.Unlock()

	bgFlushDone := make(chan struct{})
	go func() {
		defer close(bgFlushDone)
		sp.flush()
	}()
	select {
	case <-inFlightStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight flush")
	}

	// Mutate again while first flush is in flight, then run shutdown flush.
	sp.mu.Lock()
	sp.addEntryLocked("collie", mainThread, "entry-final-shutdown", "", "")
	sp.mu.Unlock()

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		sp.flush()
	}()
	select {
	case <-shutdownDone:
		t.Fatal("shutdown flush returned before in-flight flush completed")
	case <-time.After(60 * time.Millisecond):
	}

	close(inFlightRelease)
	select {
	case <-shutdownDone:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown flush did not finish after in-flight flush released")
	}
	<-bgFlushDone

	reloaded, err = loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState after shutdown flush: %v", err)
	}
	if len(reloaded.Entries) != 5 || reloaded.Entries[4].Text != "entry-final-shutdown" {
		t.Fatalf("shutdown flush lost trailing entry: %+v", reloaded.Entries)
	}
}

func TestMarkChatReadReleasesSuperLockDuringSQLiteWrite(t *testing.T) {
	t.Parallel()
	_, sp, _ := newFlushUnlockTestEnv(t)

	writeEntered := make(chan struct{})
	writeRelease := make(chan struct{})
	sp.markChatReadWriteFn = func(ctx context.Context, db *sql.DB, fn func(sqlExecer) (bool, error)) error {
		close(writeEntered)
		<-writeRelease
		_, err := withSQLiteWrite(ctx, db, humanWriteTimeout, fn)
		return err
	}

	resCh := make(chan error, 1)
	go func() {
		_, err := sp.MarkChatReadWithOptions(MarkChatReadOpts{
			EntryID:   "e55",
			TopicKeys: []string{"topic-a"},
		})
		resCh <- err
	}()

	select {
	case <-writeEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for MarkChatReadWithOptions to enter SQLite write")
	}

	// Super.mu must stay completely free while MarkChatReadWithOptions waits inside
	// its unlocked SQLite write. Also exercise a concurrent in-memory cursor advance
	// on another topic to ensure monotonic merging preserves concurrent updates.
	lockDone := make(chan struct{})
	go func() {
		sp.mu.Lock()
		if sp.st.TopicReadCursors == nil {
			sp.st.TopicReadCursors = map[string]string{}
		}
		sp.st.TopicReadCursors["topic-b"] = "e77"
		sp.mu.Unlock()
		close(lockDone)
	}()
	select {
	case <-lockDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Super.mu was blocked while MarkChatReadWithOptions waited on SQLite")
	}

	close(writeRelease)

	select {
	case err := <-resCh:
		if err != nil {
			t.Fatalf("MarkChatReadWithOptions: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for MarkChatReadWithOptions after SQLite released")
	}

	if err := sp.flushErr(); err != nil {
		t.Fatalf("flush after concurrent topic cursor advance: %v", err)
	}
	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if reloaded.TopicReadCursors["topic-a"] != "e55" {
		t.Fatalf("persisted topic-a cursor = %q, want e55", reloaded.TopicReadCursors["topic-a"])
	}
	if reloaded.TopicReadCursors["topic-b"] != "e77" {
		t.Fatalf("concurrent topic-b cursor lost after MarkChatReadWithOptions: got %q, want e77", reloaded.TopicReadCursors["topic-b"])
	}
}

func TestSingleFlightPersistLoopsNeverMissConcurrentWakeup(t *testing.T) {
	t.Parallel()

	t.Run("seenPanes_empty_writePending_followed_by_late_mark_still_persists", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatalf("openDB: %v", err)
		}
		defer db.Close()

		var sp seenPanes
		sp.attachDB(db)

		// First drain steals the dirty flag while persistLoop is queued on persistMu,
		// so persistLoop's writePending returns (false, nil). Pause right before
		// persistLoop re-acquires sp.mu, inject a new markInMem + schedulePersist
		// (which skips spawning because persistDone != nil), then verify persistLoop
		// loops and persists the late pane without calling sp.flush().
		stealEntered := make(chan struct{})
		stealRelease := make(chan struct{})
		hookEntered := make(chan struct{})
		hookRelease := make(chan struct{})
		latePersisted := make(chan struct{})
		var writeCalls atomic.Int32
		var hookOnce sync.Once

		sp.writeFn = func(targetDB *sql.DB, payload []byte) error {
			n := writeCalls.Add(1)
			if n == 1 {
				close(stealEntered)
				<-stealRelease
			}
			_, err := targetDB.Exec(upsertKVSQL, seenPanesKVKey, string(payload))
			if err == nil && bytes.Contains(payload, []byte("pane-late-wakeup")) {
				select {
				case <-latePersisted:
				default:
					close(latePersisted)
				}
			}
			return err
		}
		sp.persistLoopHook = func(wrote bool) {
			if !wrote {
				hookOnce.Do(func() {
					close(hookEntered)
					<-hookRelease
				})
			}
		}

		// 1) Direct writePending holds persistMu and clears dirty for pane-initial.
		sp.markInMem("pane-initial")
		stealDone := make(chan struct{})
		go func() {
			defer close(stealDone)
			_, _ = sp.writePending()
		}()
		select {
		case <-stealEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for stealing writePending")
		}

		// 2) Queue persistLoop while persistMu is held, then clear dirty before
		//    persistLoop acquires persistMu so its writePending returns (false, nil).
		sp.markInMem("pane-stolen")
		sp.schedulePersist()
		sp.mu.Lock()
		sp.dirty = false
		sp.mu.Unlock()
		close(stealRelease)
		<-stealDone

		select {
		case <-hookEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for persistLoop after wrote=false")
		}

		// 3) Arrive while persistDone != nil; schedulePersist skips spawning.
		sp.markInMem("pane-late-wakeup")
		sp.schedulePersist()
		close(hookRelease)

		// 4) persistLoop must re-check sp.dirty and write pane-late-wakeup on its own.
		select {
		case <-latePersisted:
		case <-time.After(2 * time.Second):
			t.Fatal("missed wakeup: seenPanes persistLoop exited on !wrote while sp.dirty was true")
		}
		_ = sp.flush()
	})

	t.Run("peerLastOK_empty_writePending_followed_by_late_touch_still_persists", func(t *testing.T) {
		t.Parallel()
		_, _, pm := newFlushUnlockTestEnv(t)

		base := time.Now().Truncate(time.Second)
		for _, id := range []string{"peer-init", "peer-late"} {
			p := testPeerRecord(id, "hub_"+id, id, "active", base.Add(-10*time.Minute).Unix())
			p.LinkMode = peerLinkPullServer
			if err := pm.savePeer(p); err != nil {
				t.Fatalf("savePeer %s: %v", id, err)
			}
		}

		stealEntered := make(chan struct{})
		stealRelease := make(chan struct{})
		hookEntered := make(chan struct{})
		hookRelease := make(chan struct{})
		latePersisted := make(chan struct{})
		var writeCalls atomic.Int32
		var hookOnce sync.Once

		pm.lastOKWriteFn = func(db *sql.DB, batch map[string]int64) error {
			n := writeCalls.Add(1)
			if n == 1 {
				close(stealEntered)
				<-stealRelease
			}
			err := writePeerLastOKBatch(db, batch)
			if err == nil && batch["peer-late"] > 0 {
				select {
				case <-latePersisted:
				default:
					close(latePersisted)
				}
			}
			return err
		}
		pm.lastOKLoopHook = func(wrote bool) {
			if !wrote {
				hookOnce.Do(func() {
					close(hookEntered)
					<-hookRelease
				})
			}
		}

		// 1) Steal lastOKWriteMu with direct writePendingLastOK.
		pm.mu.Lock()
		pm.pendingLastOK = map[string]int64{"peer-init": base.Unix()}
		pm.mu.Unlock()
		stealDone := make(chan struct{})
		go func() {
			defer close(stealDone)
			_, _ = pm.writePendingLastOK()
		}()
		select {
		case <-stealEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for stealing writePendingLastOK")
		}

		// 2) Spawn flushLastOKLoop while lastOKWriteMu is held, then drain pendingLastOK
		//    so flushLastOKLoop's writePendingLastOK returns (false, nil).
		pm.touchPeerLastOK("peer-init", true)
		pm.mu.Lock()
		pm.pendingLastOK = nil
		pm.mu.Unlock()
		close(stealRelease)
		<-stealDone

		select {
		case <-hookEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for flushLastOKLoop after wrote=false")
		}

		// 3) New heartbeat arrives while lastOKDone != nil; touchPeerLastOK skips spawning.
		pm.touchPeerLastOK("peer-late", true)
		close(hookRelease)

		// 4) flushLastOKLoop must re-check pendingLastOK and persist peer-late automatically.
		select {
		case <-latePersisted:
		case <-time.After(2 * time.Second):
			t.Fatal("missed wakeup: flushLastOKLoop exited on !wrote while pendingLastOK was non-empty")
		}
		if err := pm.flushLastOK(); err != nil {
			t.Fatalf("flushLastOK: %v", err)
		}
	})
}

func TestMarkChatReadSavedKVConsistency7dPruneAndWriteFailureRollback(t *testing.T) {
	t.Parallel()

	t.Run("7d_expired_key_pruned_without_false_dirty_and_saved_kv_matches_db", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newFlushUnlockTestEnv(t)

		now := time.Now().Truncate(time.Second)
		sp.mu.Lock()
		// Seed a recent entry e100 so minRecentEntryNum7d() returns 100.
		sp.st.Entries = []*Entry{{ID: "e100", Role: "user", Thread: mainThread, Text: "recent", At: now}}
		sp.st.Seq = 110
		sp.st.TopicReadCursors = map[string]string{
			"expired-topic": "e5",
			"live-topic":    "e105",
		}
		sp.changedLocked()
		sp.mu.Unlock()
		if err := sp.flushErr(); err != nil {
			t.Fatalf("initial flush: %v", err)
		}

		sp.mu.Lock()
		sp.st.TopicReadCursors = map[string]string{
			"expired-topic": "e5",
			"live-topic":    "e105",
		}
		sp.dirty = false
		sp.mu.Unlock()

		res, err := sp.MarkChatReadWithOptions(MarkChatReadOpts{
			EntryID:   "e110",
			TopicKeys: []string{"topic-a"},
		})
		if err != nil {
			t.Fatalf("MarkChatReadWithOptions: %v", err)
		}
		if !res.Changed {
			t.Fatal("expected Changed=true")
		}
		if _, exists := res.TopicReadCursors["expired-topic"]; exists {
			t.Fatalf("expired-topic should have been pruned, got %+v", res.TopicReadCursors)
		}
		if res.TopicReadCursors["topic-a"] != "e110" || res.TopicReadCursors["live-topic"] != "e105" {
			t.Fatalf("unexpected cursors: %+v", res.TopicReadCursors)
		}

		sp.mu.Lock()
		dirtyAfter := sp.dirty
		savedCursorsRaw := sp.saved.kv["topic_read_cursors"]
		sp.mu.Unlock()
		if dirtyAfter {
			t.Fatal("pruning 7d-expired key must not falsely set sp.dirty=true when no concurrent advance occurred")
		}
		var dbCursorsRaw string
		if err := sp.db.QueryRow(`SELECT v FROM kv WHERE k = 'topic_read_cursors'`).Scan(&dbCursorsRaw); err != nil {
			t.Fatalf("read topic_read_cursors kv: %v", err)
		}
		if savedCursorsRaw != dbCursorsRaw {
			t.Fatalf("sp.saved.kv mismatch: saved=%q db=%q", savedCursorsRaw, dbCursorsRaw)
		}
	})

	t.Run("concurrent_advance_keeps_saved_kv_equal_to_committed_db_and_marks_dirty", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newFlushUnlockTestEnv(t)

		sp.mu.Lock()
		sp.changedLocked()
		sp.mu.Unlock()
		if err := sp.flushErr(); err != nil {
			t.Fatalf("initial flush: %v", err)
		}

		entered := make(chan struct{})
		release := make(chan struct{})
		sp.markChatReadWriteFn = func(ctx context.Context, db *sql.DB, fn func(sqlExecer) (bool, error)) error {
			close(entered)
			<-release
			_, err := withSQLiteWrite(ctx, db, humanWriteTimeout, fn)
			return err
		}

		errCh := make(chan error, 1)
		go func() {
			_, err := sp.MarkChatReadWithOptions(MarkChatReadOpts{
				EntryID:       "e50",
				TopicKeys:     []string{"topic-a"},
				AdvanceGlobal: true,
			})
			errCh <- err
		}()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for markChatReadWriteFn")
		}

		// Land concurrent advances on both LastReadEntryID and another topic while unlocked.
		sp.mu.Lock()
		sp.st.LastReadEntryID = "e90"
		if sp.st.TopicReadCursors == nil {
			sp.st.TopicReadCursors = map[string]string{}
		}
		sp.st.TopicReadCursors["topic-concurrent"] = "e95"
		sp.mu.Unlock()
		close(release)

		if err := <-errCh; err != nil {
			t.Fatalf("MarkChatReadWithOptions: %v", err)
		}

		// sp.saved.kv must match what was actually committed to SQLite (e50 / topic-a),
		// while sp.dirty must be true so the subsequent flush persists e90 / topic-concurrent.
		var dbLast, dbCursors string
		if err := sp.db.QueryRow(`SELECT v FROM kv WHERE k = 'last_read_entry_id'`).Scan(&dbLast); err != nil {
			t.Fatalf("query db last_read_entry_id: %v", err)
		}
		if err := sp.db.QueryRow(`SELECT v FROM kv WHERE k = 'topic_read_cursors'`).Scan(&dbCursors); err != nil {
			t.Fatalf("query db topic_read_cursors: %v", err)
		}
		sp.mu.Lock()
		savedLast := sp.saved.kv["last_read_entry_id"]
		savedCursors := sp.saved.kv["topic_read_cursors"]
		dirty := sp.dirty
		sp.mu.Unlock()
		if savedLast != dbLast {
			t.Fatalf("saved.kv last_read_entry_id = %q, db = %q", savedLast, dbLast)
		}
		if savedCursors != dbCursors {
			t.Fatalf("saved.kv topic_read_cursors = %q, db = %q", savedCursors, dbCursors)
		}
		if !dirty {
			t.Fatal("expected sp.dirty=true after concurrent cursor advance")
		}

		if err := sp.flushErr(); err != nil {
			t.Fatalf("flush merged cursors: %v", err)
		}
		reloaded, err := loadState(sp.db, sp.dir)
		if err != nil {
			t.Fatalf("loadState: %v", err)
		}
		if reloaded.LastReadEntryID != "e90" || reloaded.TopicReadCursors["topic-a"] != "e50" || reloaded.TopicReadCursors["topic-concurrent"] != "e95" {
			t.Fatalf("reloaded state after flush = last=%q cursors=%+v", reloaded.LastReadEntryID, reloaded.TopicReadCursors)
		}
	})

	t.Run("write_failure_rolls_back_without_mutating_state_or_saved_kv", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newFlushUnlockTestEnv(t)

		sp.mu.Lock()
		sp.st.LastReadEntryID = "e10"
		sp.changedLocked()
		sp.mu.Unlock()
		if err := sp.flushErr(); err != nil {
			t.Fatalf("seed flush: %v", err)
		}

		sp.markChatReadWriteFn = func(ctx context.Context, db *sql.DB, fn func(sqlExecer) (bool, error)) error {
			return errors.New("simulated kv write failure")
		}
		res, err := sp.MarkChatReadWithOptions(MarkChatReadOpts{
			EntryID:   "e88",
			TopicKeys: []string{"topic-fail"},
		})
		if err == nil {
			t.Fatal("expected error on simulated write failure")
		}
		if res.Changed {
			t.Fatal("expected Changed=false on write failure")
		}
		sp.mu.Lock()
		gotLast := sp.st.LastReadEntryID
		gotCursors := cloneStringMap(sp.st.TopicReadCursors)
		savedLast := sp.saved.kv["last_read_entry_id"]
		sp.mu.Unlock()
		if gotLast != "e10" || len(gotCursors) != 0 || savedLast != "e10" {
			t.Fatalf("state/saved corrupted after failure: last=%q cursors=%+v savedLast=%q", gotLast, gotCursors, savedLast)
		}
	})
}

func TestReactApprovalOffWindowAndHumanIngestDecoupledFromPrimaryDB(t *testing.T) {
	t.Parallel()

	t.Run("ReactEntry_releases_Super_mu_during_SQLite_write_and_merges_concurrent_topic", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newFlushUnlockTestEnv(t)

		now := time.Now().Truncate(time.Second)
		sp.mu.Lock()
		sp.st.Entries = []*Entry{{ID: "e1", Role: "collie", Thread: mainThread, Text: "reply", At: now}}
		sp.st.Seq = 1
		sp.changedLocked()
		sp.mu.Unlock()
		if err := sp.flushErr(); err != nil {
			t.Fatalf("initial flush: %v", err)
		}

		writeEntered := make(chan struct{})
		writeRelease := make(chan struct{})
		sp.reactWriteFn = func(db *sql.DB, e *Entry, pinned map[string]bool) error {
			close(writeEntered)
			<-writeRelease
			return upsertEntryPinned(db, e, pinned)
		}

		resCh := make(chan error, 1)
		go func() {
			_, err := sp.ReactEntry(ReactEntryOpts{Target: "e1", Kind: ReactionClap, By: ReactionByYou})
			resCh <- err
		}()
		select {
		case <-writeEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for ReactEntry to enter SQLite write")
		}

		// Super.mu must stay free; apply a concurrent topic bind on the same entry.
		muDone := make(chan bool, 1)
		go func() {
			sp.mu.Lock()
			bound := sp.bindEntryTopicLocked("e1", "Concurrent Topic")
			sp.mu.Unlock()
			muDone <- bound
		}()
		select {
		case bound := <-muDone:
			if !bound {
				t.Fatal("concurrent bindEntryTopicLocked returned false")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Super.mu blocked while ReactEntry was executing SQLite write")
		}

		close(writeRelease)
		if err := <-resCh; err != nil {
			t.Fatalf("ReactEntry: %v", err)
		}
		if err := sp.flushErr(); err != nil {
			t.Fatalf("flush after ReactEntry merge: %v", err)
		}
		got := loadEntryByID(sp.db, "e1")
		if got == nil || got.Topic != "Concurrent Topic" || got.clapCount() != 1 {
			t.Fatalf("reloaded e1 = %+v, want topic='Concurrent Topic' and claps=1", got)
		}
	})

	t.Run("human_ingest_stage_inherits_roDB_and_avoids_primary_db_under_mu", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newFlushUnlockTestEnv(t)

		now := time.Now().Truncate(time.Second)
		rec := &approvalToken{
			Token:     "apv_stage_ro_1",
			EntryID:   "e20",
			Thread:    mainThread,
			Action:    "github_comment",
			Target:    "org/repo#2",
			Options:   []string{"Approve", "Cancel"},
			Status:    approvalStatusPending,
			CreatedAt: now,
			ExpiresAt: now.Add(time.Hour),
		}
		if err := writeApprovalToken(sp.db, rec); err != nil {
			t.Fatalf("writeApprovalToken: %v", err)
		}

		tx, err := sp.db.Begin()
		if err != nil {
			t.Fatalf("db.Begin: %v", err)
		}
		defer tx.Rollback()

		done := make(chan error, 1)
		go func() {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			next := sp.stageHumanWriteLocked()
			if next.roDB != sp.roDB {
				done <- errors.New("stageHumanWriteLocked did not copy roDB")
				return
			}
			got := next.lookupApprovalTokenLocked("apv_stage_ro_1")
			if got == nil || got.Token != "apv_stage_ro_1" {
				done <- fmt.Errorf("staged lookupApprovalTokenLocked = %+v, want apv_stage_ro_1", got)
				return
			}
			done <- nil
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("staged human_ingest approval lookup blocked while primary SQLite was busy")
		}
	})

	t.Run("off_window_mutations_and_approval_revocation_prune_never_block_Super_mu", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newFlushUnlockTestEnv(t)

		now := time.Now().Truncate(time.Second)
		coldBind := &Entry{ID: "e10", Role: "user", Thread: mainThread, Text: "cold bind", At: now.Add(-time.Hour)}
		coldPick := &Entry{ID: "e11", Role: "collie", Thread: mainThread, Text: "cold pick", Options: []string{"Yes", "No"}, At: now.Add(-time.Hour)}
		if err := upsertEntryPinned(sp.db, coldBind, nil); err != nil {
			t.Fatalf("seed coldBind: %v", err)
		}
		if err := upsertEntryPinned(sp.db, coldPick, nil); err != nil {
			t.Fatalf("seed coldPick: %v", err)
		}
		pendingRec := &approvalToken{
			Token:     "apv_revoke_1",
			EntryID:   "e11",
			Thread:    mainThread,
			Action:    "github_comment",
			Target:    "org/repo#11",
			Options:   []string{"Yes", "No"},
			Status:    approvalStatusPending,
			CreatedAt: now,
			ExpiresAt: now.Add(time.Hour),
		}
		oldRevoked := &approvalToken{
			Token:     "apv_old_prune_1",
			EntryID:   "e1",
			Thread:    mainThread,
			Action:    "github_comment",
			Target:    "org/repo#1",
			Options:   []string{"Yes", "No"},
			Status:    approvalStatusRevoked,
			CreatedAt: now.Add(-30 * 24 * time.Hour),
			ExpiresAt: now.Add(-29 * 24 * time.Hour),
		}
		if err := writeApprovalToken(sp.db, pendingRec); err != nil {
			t.Fatalf("seed pendingRec: %v", err)
		}
		if err := writeApprovalToken(sp.db, oldRevoked); err != nil {
			t.Fatalf("seed oldRevoked: %v", err)
		}

		// Hold the single primary SQLite connection open across all locked operations.
		tx, err := sp.db.Begin()
		if err != nil {
			t.Fatalf("db.Begin: %v", err)
		}
		released := false
		defer func() {
			if !released {
				_ = tx.Rollback()
			}
		}()

		opsDone := make(chan error, 1)
		go func() {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			if !sp.bindEntryTopicLocked("e10", "Cold Deferred Topic") {
				opsDone <- errors.New("bindEntryTopicLocked returned false for cold entry")
				return
			}
			pickCopy := cloneEntry(coldPick)
			pickCopy.Pick = &DecisionPick{State: "dismissed", At: now}
			sp.persistEntryMutationLocked(pickCopy)
			sp.revokeApprovalForEntryLocked("e11")
			sp.pruneApprovalTokensLocked(now)
			opsDone <- nil
		}()
		select {
		case err := <-opsDone:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("off-window entry / approval locked mutations blocked while primary SQLite was busy")
		}

		_ = tx.Rollback()
		released = true

		// Flushing outside sp.mu must atomically persist all queued off-window and approval changes.
		if err := sp.flushErr(); err != nil {
			t.Fatalf("flushErr: %v", err)
		}
		gotBind := loadEntryByID(sp.db, "e10")
		if gotBind == nil || gotBind.Topic != "Cold Deferred Topic" {
			t.Fatalf("flushed cold bind entry = %+v, want topic='Cold Deferred Topic'", gotBind)
		}
		gotPick := loadEntryByID(sp.db, "e11")
		if gotPick == nil || gotPick.Pick == nil || gotPick.Pick.State != "dismissed" {
			t.Fatalf("flushed cold pick entry = %+v, want dismissed pick", gotPick)
		}
		gotTok := loadApprovalTokenByToken(sp.db, "apv_revoke_1")
		if gotTok == nil || gotTok.Status != approvalStatusRevoked {
			t.Fatalf("flushed revoked token = %+v, want revoked", gotTok)
		}
		if pruned := loadApprovalTokenByToken(sp.db, "apv_old_prune_1"); pruned != nil {
			t.Fatalf("expected old revoked token pruned by flush, still got %+v", pruned)
		}
	})

	t.Run("Reply_approval_issuance_releases_Super_mu_and_fails_closed_on_error", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newFlushUnlockTestEnv(t)

		entered := make(chan struct{})
		release := make(chan struct{})
		sp.approvalWriteFn = func(db *sql.DB, rec *approvalToken) error {
			close(entered)
			<-release
			return writeApprovalToken(db, rec)
		}

		replyDone := make(chan error, 1)
		go func() {
			_, _, _, _, err := sp.postReplyWithRemindAndSummary(
				mainThread, "Approve outbound draft?", "", "", []string{"Approve", "Cancel"},
				false, nil, SourceMeta{}, false, false, "", "", nil, "", "", nil,
				approvalScope{action: "github_comment", target: "org/repo#99", label: "github_comment"},
			)
			replyDone <- err
		}()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Reply approvalWriteFn")
		}

		// While approval token write is in flight, Super.mu must stay free and
		// concurrent entry appends must keep Entries in ascending idNum order.
		concDone := make(chan struct{})
		go func() {
			sp.mu.Lock()
			sp.addEntryLocked("user", mainThread, "concurrent message", "", "")
			sp.mu.Unlock()
			close(concDone)
		}()
		select {
		case <-concDone:
		case <-time.After(2 * time.Second):
			t.Fatal("Super.mu blocked while Reply waited on approval token SQLite write")
		}

		close(release)
		if err := <-replyDone; err != nil {
			t.Fatalf("ReplyWithOptionsAndFiles: %v", err)
		}

		sp.mu.Lock()
		for i := 1; i < len(sp.st.Entries); i++ {
			if idNum(sp.st.Entries[i-1].ID) > idNum(sp.st.Entries[i].ID) {
				sp.mu.Unlock()
				t.Fatalf("Entries out of ascending idNum order: %s before %s", sp.st.Entries[i-1].ID, sp.st.Entries[i].ID)
			}
		}
		beforeFailCount := len(sp.st.Entries)
		sp.mu.Unlock()

		// Failure in approvalWriteFn must fail closed without publishing the card.
		sp.approvalWriteFn = func(db *sql.DB, rec *approvalToken) error {
			return errors.New("simulated approval write failure")
		}
		_, _, _, _, err := sp.postReplyWithRemindAndSummary(
			mainThread, "Should fail closed", "", "", []string{"Approve", "Cancel"},
			false, nil, SourceMeta{}, false, false, "", "", nil, "", "", nil,
			approvalScope{action: "github_comment", target: "org/repo#100", label: "github_comment"},
		)
		if err == nil {
			t.Fatal("expected ReplyWithOptionsAndFiles to fail closed when approval write fails")
		}
		sp.mu.Lock()
		afterFailCount := len(sp.st.Entries)
		sp.mu.Unlock()
		if afterFailCount != beforeFailCount {
			t.Fatalf("failed approval card leaked into Entries: before=%d after=%d", beforeFailCount, afterFailCount)
		}
	})
}

func TestReactEntryPreservesConcurrentInPlacePickAndSilentAck(t *testing.T) {
	t.Parallel()

	t.Run("in_place_dismiss_pick_on_same_pointer_not_resurrected_after_react", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newFlushUnlockTestEnv(t)

		now := time.Now().Truncate(time.Second)
		card := &Entry{
			ID:      "e1",
			Role:    "collie",
			Thread:  mainThread,
			Text:    "Confirm action?",
			Options: []string{"Approve", "Cancel"},
			At:      now,
		}
		sp.mu.Lock()
		sp.st.Entries = []*Entry{card}
		sp.st.Seq = 1
		sp.trackPendingLocked("e1")
		sp.changedLocked()
		sp.mu.Unlock()
		if err := sp.flushErr(); err != nil {
			t.Fatalf("initial flush: %v", err)
		}

		writeEntered := make(chan struct{})
		writeRelease := make(chan struct{})
		sp.reactWriteFn = func(db *sql.DB, e *Entry, pinned map[string]bool) error {
			close(writeEntered)
			<-writeRelease
			return upsertEntryPinned(db, e, pinned)
		}

		resCh := make(chan error, 1)
		go func() {
			_, err := sp.ReactEntry(ReactEntryOpts{Target: "e1", Kind: ReactionClap, By: ReactionByYou})
			resCh <- err
		}()
		select {
		case <-writeEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for ReactEntry to enter SQLite write")
		}

		// Mutate *card IN PLACE (same pointer, matching dismiss / DismissAll /
		// markCardSupersededLocked) while ReactEntry holds flushMu and has unlocked sp.mu.
		sp.mu.Lock()
		livePtr := sp.st.Entries[0]
		if livePtr != card {
			sp.mu.Unlock()
			t.Fatal("expected same *Entry pointer in sp.st.Entries[0]")
		}
		livePtr.Pick = &DecisionPick{State: "dismissed", At: now.Add(time.Second)}
		sp.st.Dismissed["e1"] = true
		sp.untrackPendingLocked("e1")
		sp.mu.Unlock()

		close(writeRelease)
		if err := <-resCh; err != nil {
			t.Fatalf("ReactEntry: %v", err)
		}

		sp.mu.Lock()
		inMem := sp.st.Entries[0]
		dirty := sp.dirty
		sp.mu.Unlock()
		if inMem.Pick == nil || inMem.Pick.State != "dismissed" {
			t.Fatalf("ReactEntry resurrected dismissed card in memory: pick=%+v", inMem.Pick)
		}
		if inMem.clapCount() != 1 {
			t.Fatalf("ReactEntry clap count = %d, want 1", inMem.clapCount())
		}
		if !dirty {
			t.Fatal("expected sp.dirty=true so subsequent flush persists merged Pick + Reaction")
		}

		if err := sp.flushErr(); err != nil {
			t.Fatalf("flush merged entry: %v", err)
		}
		got := loadEntryByID(sp.db, "e1")
		if got == nil || got.Pick == nil || got.Pick.State != "dismissed" || got.clapCount() != 1 {
			t.Fatalf("SQLite e1 after flush = %+v, want Pick.State=dismissed and claps=1", got)
		}
	})

	t.Run("in_place_silent_ack_not_clobbered_by_unrelated_reaction", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newFlushUnlockTestEnv(t)

		now := time.Now().Truncate(time.Second)
		entry := &Entry{
			ID:     "e2",
			Role:   "collie",
			Thread: mainThread,
			Text:   "Ack target",
			At:     now,
		}
		sp.mu.Lock()
		sp.st.Entries = []*Entry{entry}
		sp.st.Seq = 2
		sp.changedLocked()
		sp.mu.Unlock()
		if err := sp.flushErr(); err != nil {
			t.Fatalf("initial flush: %v", err)
		}

		writeEntered := make(chan struct{})
		writeRelease := make(chan struct{})
		sp.reactWriteFn = func(db *sql.DB, e *Entry, pinned map[string]bool) error {
			close(writeEntered)
			<-writeRelease
			return upsertEntryPinned(db, e, pinned)
		}

		type reactOut struct {
			res ReactEntryResult
			err error
		}
		resCh := make(chan reactOut, 1)
		go func() {
			r, err := sp.ReactEntry(ReactEntryOpts{Target: "e2", Kind: ReactionClap, By: ReactionByYou})
			resCh <- reactOut{res: r, err: err}
		}()
		select {
		case <-writeEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for ReactEntry to enter SQLite write")
		}

		// Concurrently stage SilentAck=true IN PLACE on the same *Entry pointer.
		sp.mu.Lock()
		sp.stageSilentAckLocked(sp.st.Entries[0], true)
		sp.mu.Unlock()

		close(writeRelease)
		out := <-resCh
		if out.err != nil {
			t.Fatalf("ReactEntry: %v", out.err)
		}
		if !out.res.SilentAck {
			t.Fatalf("ReactEntryResult.SilentAck = false, want true (concurrent SilentAck clobbered)")
		}
		sp.mu.Lock()
		inMem := sp.st.Entries[0]
		sp.mu.Unlock()
		if !inMem.SilentAck || inMem.clapCount() != 1 {
			t.Fatalf("live e2 = (SilentAck=%v claps=%d), want (true, 1)", inMem.SilentAck, inMem.clapCount())
		}

		if err := sp.flushErr(); err != nil {
			t.Fatalf("flush merged silent_ack + reaction: %v", err)
		}
		got := loadEntryByID(sp.db, "e2")
		if got == nil || !got.SilentAck || got.clapCount() != 1 {
			t.Fatalf("SQLite e2 after flush = %+v, want SilentAck=true and claps=1", got)
		}
	})
}

func TestHumanCommitClearsStaleOffWindowEntryAndApprovalWritesBeforeFlush(t *testing.T) {
	t.Parallel()
	_, sp, _ := newFlushUnlockTestEnv(t)

	now := time.Now().Truncate(time.Second)
	coldCard := &Entry{
		ID:      "e10",
		Role:    "collie",
		Thread:  mainThread,
		Text:    "Cold option card",
		Options: []string{"Approve", "Cancel"},
		At:      now.Add(-2 * time.Hour),
	}
	if err := upsertEntryPinned(sp.db, coldCard, nil); err != nil {
		t.Fatalf("seed coldCard: %v", err)
	}
	tokRec := &approvalToken{
		Token:     "apv_cold_human_1",
		EntryID:   "e10",
		Thread:    mainThread,
		Action:    "github_comment",
		Target:    "org/repo#10",
		Options:   []string{"Approve", "Cancel"},
		Status:    approvalStatusPending,
		CreatedAt: now.Add(-time.Minute),
		ExpiresAt: now.Add(time.Hour),
	}
	if err := writeApprovalToken(sp.db, tokRec); err != nil {
		t.Fatalf("seed approval token: %v", err)
	}

	// 1) Queue an unflushed off-window bind (Pick=nil) and a deferred approval write.
	sp.mu.Lock()
	sp.st.Seq = 20
	if !sp.bindEntryTopicLocked("e10", "Cold Bound Topic") {
		sp.mu.Unlock()
		t.Fatal("bindEntryTopicLocked failed for coldCard")
	}
	sp.queueApprovalTokenWriteLocked(cloneApprovalToken(tokRec))
	if sp.st.offWindowEntries["e10"] == nil || sp.st.pendingApprovalWrites["apv_cold_human_1"] == nil {
		sp.mu.Unlock()
		t.Fatal("expected pending offWindowEntries and pendingApprovalWrites before human commit")
	}
	sp.mu.Unlock()

	// 2) Before sp.flush() runs, commit a human pick + approval activation via human_ingest.
	unlock := sp.lockHumanWrite()
	next := sp.stageHumanWriteLocked()
	pickTarget := next.findEntryLocked("e10")
	if pickTarget == nil {
		unlock()
		t.Fatal("staged findEntryLocked(e10) returned nil")
	}
	if pickTarget.Topic != "Cold Bound Topic" {
		unlock()
		t.Fatalf("staged cold entry topic = %q, want Cold Bound Topic", pickTarget.Topic)
	}
	pickTarget.Pick = &DecisionPick{State: "picked", Text: "Approve", At: now}
	// Verify stageHumanWriteLocked deep-cloned offWindowEntries (live still Pick=nil pre-commit).
	if sp.st.offWindowEntries["e10"].Pick != nil {
		unlock()
		t.Fatal("stageHumanWriteLocked aliased live sp.st.offWindowEntries pointer")
	}
	next.persistEntryMutationLocked(pickTarget)
	tok, ok := next.activateApprovalOnPickLocked("e10", "Approve", "t21", now)
	if !ok || tok != "apv_cold_human_1" {
		unlock()
		t.Fatalf("activateApprovalOnPickLocked = (%q, %v), want (apv_cold_human_1, true)", tok, ok)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	committed, err := sp.commitHumanWriteLocked(ctx, next, humanKey{})
	cancel()
	if err != nil || !committed {
		unlock()
		t.Fatalf("commitHumanWriteLocked = (%v, %v)", committed, err)
	}
	if _, stillQueued := sp.st.offWindowEntries["e10"]; stillQueued {
		unlock()
		t.Fatal("commitHumanWriteLocked left stale e10 in sp.st.offWindowEntries")
	}
	if _, stillQueued := sp.st.pendingApprovalWrites["apv_cold_human_1"]; stillQueued {
		unlock()
		t.Fatal("commitHumanWriteLocked left stale apv_cold_human_1 in sp.st.pendingApprovalWrites")
	}
	unlock()

	// 3) Run a subsequent sp.flushErr(); it must NOT overwrite the committed Pick or Active token.
	sp.mu.Lock()
	sp.markDirtyLocked()
	sp.mu.Unlock()
	if err := sp.flushErr(); err != nil {
		t.Fatalf("subsequent flushErr: %v", err)
	}

	gotEntry := loadEntryByID(sp.db, "e10")
	if gotEntry == nil || gotEntry.Topic != "Cold Bound Topic" || gotEntry.Pick == nil || gotEntry.Pick.State != "picked" || gotEntry.Pick.Text != "Approve" {
		t.Fatalf("SQLite e10 after flush = %+v, want Topic='Cold Bound Topic' and Pick=(picked, Approve)", gotEntry)
	}
	gotTok := loadApprovalTokenByToken(sp.db, "apv_cold_human_1")
	if gotTok == nil || gotTok.Status != approvalStatusActive {
		t.Fatalf("SQLite approval token after flush = %+v, want status=active", gotTok)
	}
}

func TestBackfillMentionedBareWorkersConcurrentWithFlushRaceFree(t *testing.T) {
	t.Parallel()
	_, sp, _ := newFlushUnlockTestEnv(t)

	now := time.Now().Truncate(time.Second)
	sp.mu.Lock()
	sp.st.Workers["worker-race"] = &Worker{
		ID:        "wr1",
		Name:      "worker-race",
		Kind:      "codex",
		Thread:    mainThread,
		Status:    workerStatusWorking,
		CreatedAt: now,
	}
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID:       sp.st.nextID("e"),
		Role:     "event",
		Tone:     "spawn",
		Thread:   mainThread,
		Ref:      "worker-race",
		WorkerID: "wr1",
		Text:     "spawned",
		At:       now,
	})
	sp.changedLocked()
	sp.mu.Unlock()

	// Seed sp.saved cache baseline first.
	if err := sp.flushErr(); err != nil {
		t.Fatalf("initial flush: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			sp.mu.Lock()
			sp.st.Workers["worker-race"].Topic = ""
			sp.st.Workers["worker-race"].OriginEntry = ""
			sp.backfillMentionedBareWorkersLocked(mainThread, "dispatched worker-race", fmt.Sprintf("topic-%d", i), "e1", "", now.Add(time.Second))
			sp.mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			_ = sp.flushErr()
		}
	}()
	wg.Wait()

	if err := sp.flushErr(); err != nil {
		t.Fatalf("final flush: %v", err)
	}
	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	w := reloaded.Workers["worker-race"]
	if w == nil || w.Topic != "topic-29" || w.OriginEntry != "e1" {
		t.Fatalf("reloaded worker = %+v, want topic=topic-29 origin=e1", w)
	}
}
