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
	srv, sp, _ := newFlushUnlockTestEnv(t)

	now := time.Now().Truncate(time.Second)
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
	_ = sp.peers.Summary() // warm summary cache so superStateFromLive stays lock-light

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

	// 3. superStateFromLive must also return immediately without blocking on seen writeDisk.
	viewCh := make(chan superView, 1)
	go func() {
		viewCh <- srv.superStateFromLive(context.Background(), nil, live, superStateOpts{now: now}, nil)
	}()
	select {
	case v := <-viewCh:
		if len(v.Workers) != 1 || v.Workers[0].Status != workerStatusDone {
			t.Fatalf("superStateFromLive workers = %+v, want 1 done worker", v.Workers)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("superStateFromLive blocked while primary SQLite connection was busy")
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

	// Hold the single primary SQLite connection briefly so MarkChatReadWithOptions
	// waits inside withSQLiteWrite.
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

	resCh := make(chan error, 1)
	go func() {
		_, err := sp.MarkChatReadWithOptions(MarkChatReadOpts{
			EntryID:   "e55",
			TopicKeys: []string{"topic-a"},
		})
		resCh <- err
	}()

	time.Sleep(30 * time.Millisecond)

	// Super.mu must stay completely free while MarkChatReadWithOptions waits on SQLite.
	// Also exercise a concurrent in-memory cursor advance on another topic to ensure
	// monotonic merging preserves concurrent updates when sp.mu is re-acquired.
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

	_ = tx.Rollback()
	released = true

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
