package collie

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"sync"
	"time"
)

// herdr says "done" (finished, not looked at yet) until its own TUI focuses
// the pane. Opening it in Collie is looking at it too, so the hub keeps that
// here: a pane that finished before you last opened it reads "idle", and a
// terminal-error pane viewed by a human carries seen=true across devices and
// restarts. Asking herdr to focus it instead would move your terminal's focus.

const (
	seenPanesKVKey      = "seen_panes"
	seenPanesMaxEntries = 128
)

type seenPanesDisk struct {
	At         map[string]time.Time `json:"at,omitempty"`
	DoneSince  map[string]time.Time `json:"done_since,omitempty"`
	ErrorSince map[string]time.Time `json:"error_since,omitempty"`
}

type seenPanes struct {
	mu              sync.Mutex
	persistMu       sync.Mutex // lock order: persistMu -> mu (never acquired while holding Super.mu)
	persistDone     chan struct{}
	db              *sql.DB
	writeFn         func(db *sql.DB, payload []byte) error // optional test hook
	persistLoopHook func(wrote bool)                       // optional test hook called after writePending
	dirty           bool
	at              map[string]time.Time // pane → when you last had it open in Collie
	doneSince       map[string]time.Time // pane → when it turned "done"
	errorSince      map[string]time.Time // pane → when it turned "error"
}

func (sp *seenPanes) ensureMapsLocked() {
	if sp.at == nil {
		sp.at = map[string]time.Time{}
	}
	if sp.doneSince == nil {
		sp.doneSince = map[string]time.Time{}
	}
	if sp.errorSince == nil {
		sp.errorSince = map[string]time.Time{}
	}
}

// attachDB binds seenPanes to the hub's SQLite kv table and restores any
// persisted watermarks so seen panes survive hub restarts.
func (sp *seenPanes) attachDB(db *sql.DB) {
	if sp == nil || db == nil {
		return
	}
	var disk seenPanesDisk
	var raw string
	if db.QueryRow(`SELECT v FROM kv WHERE k = ?`, seenPanesKVKey).Scan(&raw) == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &disk)
	}
	sp.mu.Lock()
	sp.ensureMapsLocked()
	sp.db = db
	for k, t := range disk.At {
		if k != "" && !t.IsZero() && t.After(sp.at[k]) {
			sp.at[k] = t
		}
	}
	for k, t := range disk.DoneSince {
		if k != "" && !t.IsZero() && sp.doneSince[k].IsZero() {
			sp.doneSince[k] = t
		}
	}
	for k, t := range disk.ErrorSince {
		if k != "" && !t.IsZero() && sp.errorSince[k].IsZero() {
			sp.errorSince[k] = t
		}
	}
	sp.mu.Unlock()
}

func pruneSeenTimeMap(m map[string]time.Time, limit int) {
	if len(m) <= limit {
		return
	}
	type pair struct {
		k string
		t time.Time
	}
	items := make([]pair, 0, len(m))
	for k, t := range m {
		items = append(items, pair{k, t})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].t.After(items[j].t) })
	for i := limit; i < len(items); i++ {
		delete(m, items[i].k)
	}
}

func (sp *seenPanes) snapshotDiskLocked() (*sql.DB, []byte) {
	if sp.db == nil && sp.writeFn == nil {
		return nil, nil
	}
	pruneSeenTimeMap(sp.at, seenPanesMaxEntries)
	pruneSeenTimeMap(sp.doneSince, seenPanesMaxEntries)
	pruneSeenTimeMap(sp.errorSince, seenPanesMaxEntries)
	disk := seenPanesDisk{
		At:         sp.at,
		DoneSince:  sp.doneSince,
		ErrorSince: sp.errorSince,
	}
	b, err := json.Marshal(disk)
	if err != nil {
		return nil, nil
	}
	return sp.db, b
}

// writePending serializes snapshots and SQLite writes under persistMu -> mu so
// concurrent writers can never overwrite newer watermarks with older snapshots,
// and failed writes preserve dirty state for the next retry or shutdown flush.
func (sp *seenPanes) writePending() (bool, error) {
	if sp == nil {
		return false, nil
	}
	sp.persistMu.Lock()
	defer sp.persistMu.Unlock()

	sp.mu.Lock()
	if !sp.dirty || (sp.db == nil && sp.writeFn == nil) {
		sp.mu.Unlock()
		return false, nil
	}
	db, payload := sp.snapshotDiskLocked()
	writeFn := sp.writeFn
	sp.dirty = false
	sp.mu.Unlock()

	if len(payload) == 0 || (db == nil && writeFn == nil) {
		return false, nil
	}
	var err error
	if writeFn != nil {
		err = writeFn(db, payload)
	} else {
		_, err = db.Exec(upsertKVSQL, seenPanesKVKey, string(payload))
	}
	if err != nil {
		sp.mu.Lock()
		sp.dirty = true
		sp.mu.Unlock()
		return false, err
	}
	return true, nil
}

// schedulePersist starts a single-flight coalesced background persist loop if
// seen state is dirty. Callers MUST NOT hold Super.mu when calling flush or
// writePending; schedulePersist itself is non-blocking and never touches SQLite.
func (sp *seenPanes) schedulePersist() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	if !sp.dirty || (sp.db == nil && sp.writeFn == nil) || sp.persistDone != nil {
		sp.mu.Unlock()
		return
	}
	done := make(chan struct{})
	sp.persistDone = done
	sp.mu.Unlock()
	go sp.persistLoop(done)
}

func (sp *seenPanes) persistLoop(done chan struct{}) {
	defer close(done)
	for {
		wrote, err := sp.writePending()
		if err != nil {
			// Leave sp.dirty=true for the next mutation or shutdown flush
			// without busy-spinning on a broken or closed DB handle.
			sp.mu.Lock()
			if sp.persistDone == done {
				sp.persistDone = nil
			}
			sp.mu.Unlock()
			return
		}
		if sp.persistLoopHook != nil {
			sp.persistLoopHook(wrote)
		}
		sp.mu.Lock()
		if !sp.dirty || (sp.db == nil && sp.writeFn == nil) {
			if sp.persistDone == done {
				sp.persistDone = nil
			}
			sp.mu.Unlock()
			return
		}
		sp.mu.Unlock()
	}
}

// flush waits for any in-flight async persistence and synchronously writes any
// remaining dirty watermarks. Safe to call during graceful shutdown and safe
// concurrently with schedulePersist.
func (sp *seenPanes) flush() error {
	if sp == nil {
		return nil
	}
	for {
		sp.mu.Lock()
		done := sp.persistDone
		sp.mu.Unlock()
		if done == nil {
			break
		}
		<-done
	}
	_, err := sp.writePending()
	return err
}

// status is what to show for a pane herdr reports as status.
func (sp *seenPanes) status(pane, status string) string {
	return sp.statusSince(pane, status, time.Time{})
}

func (sp *seenPanes) statusInMem(pane, status string) (string, bool) {
	return sp.statusSinceInMem(pane, status, time.Time{})
}

// statusSinceInMem updates in-memory seen watermarks without touching SQLite,
// making it safe to call while holding Super.mu. Callers outside Super.mu
// should call schedulePersist when dirty is true.
func (sp *seenPanes) statusSinceInMem(pane, status string, createdAt time.Time) (string, bool) {
	sp.mu.Lock()
	sp.ensureMapsLocked()
	dirty := false
	res := status
	if status != "done" {
		if _, ok := sp.doneSince[pane]; ok {
			delete(sp.doneSince, pane)
			dirty = true
		}
	} else {
		since, ok := sp.doneSince[pane]
		if !ok || since.Before(createdAt) {
			since = time.Now()
			sp.doneSince[pane] = since
			dirty = true
		}
		if seen := sp.at[pane]; !seen.IsZero() && !seen.Before(since) {
			res = "idle"
		}
	}
	if dirty {
		sp.dirty = true
	}
	sp.mu.Unlock()
	return res, dirty
}

func (sp *seenPanes) statusSince(pane, status string, createdAt time.Time) string {
	res, dirty := sp.statusSinceInMem(pane, status, createdAt)
	if dirty {
		_, _ = sp.writePending()
	}
	return res
}

// observeErrorInMem updates in-memory error watermarks without touching SQLite.
func (sp *seenPanes) observeErrorInMem(pane, status string, createdAt time.Time) (bool, bool) {
	if pane == "" {
		return false, false
	}
	sp.mu.Lock()
	sp.ensureMapsLocked()
	dirty := false
	seen := false
	if status != workerStatusError {
		if _, ok := sp.errorSince[pane]; ok {
			delete(sp.errorSince, pane)
			dirty = true
		}
	} else {
		since, ok := sp.errorSince[pane]
		if !ok || since.Before(createdAt) {
			since = time.Now()
			sp.errorSince[pane] = since
			dirty = true
		}
		if at := sp.at[pane]; !at.IsZero() && !at.Before(since) {
			seen = true
		}
	}
	if dirty {
		sp.dirty = true
	}
	sp.mu.Unlock()
	return seen, dirty
}

// observeError tracks when a pane entered terminal "error" and reports whether
// a human has already viewed it since then.
func (sp *seenPanes) observeError(pane, status string, createdAt time.Time) bool {
	seen, dirty := sp.observeErrorInMem(pane, status, createdAt)
	if dirty {
		_, _ = sp.writePending()
	}
	return seen
}

func (sp *seenPanes) markInMem(pane string) bool {
	if pane == "" {
		return false
	}
	sp.mu.Lock()
	sp.ensureMapsLocked()
	sp.at[pane] = time.Now()
	sp.dirty = true
	sp.mu.Unlock()
	return true
}

func (sp *seenPanes) mark(pane string) {
	if sp.markInMem(pane) {
		_, _ = sp.writePending()
	}
}

// seenPane: the page has this pane open in front of you.
func (s *Server) seenPane(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Pane string `json:"pane"`
	}
	if !decode(w, r, &body) || body.Pane == "" {
		return
	}
	if s.seen.markInMem(body.Pane) {
		s.seen.schedulePersist()
	}
	s.stateRev.Add(1)
	if s.sup != nil {
		s.sup.mu.Lock()
		s.sup.broadcastSSELocked()
		s.sup.mu.Unlock()
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
