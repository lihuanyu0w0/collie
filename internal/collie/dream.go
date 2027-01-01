package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Dreaming: while Collie sleeps (nightly, or on demand) a separate session
// reviews what happened since the last dream (the chat with the human and
// Collie's own session logs), tidies memory/, and performs safe environment
// and resource hygiene (silently cleaning provably safe leftovers while only
// inventorying anything risky for the human). Collie then wakes up in a fresh
// session.

const (
	dreamName                      = "collie-dream"
	dreamLabel                     = "collie · dream"
	activeDreamKVKey               = "active_dream"
	lastDreamOutcomeKVKey          = "last_dream_outcome"
	dreamRecoveryRetryKVKey        = "dream_recovery_retry"
	dreamNightlyWindow             = 3 * time.Hour
	dreamNightlyMaxRecoveryRetries = 1
)

var (
	dreamLaunchTimeout        = 4 * time.Minute
	dreamPromptTimeout        = 90 * time.Second
	dreamPromptFirstTimeout   = 60 * time.Second
	dreamPromptPoll           = 2 * time.Second
	dreamStaleWorkingSettle   = 6 * time.Second
	dreamRelaunchAfterWorking = 20 * time.Second
	dreamRelaunchStaticMin    = 10 * time.Second
	dreamNightlyRetryWaits    = []time.Duration{5 * time.Minute, 15 * time.Minute}
	dreamMaxLaunchAttempts    = 2

	routerStaleLaunchGrace   = 2 * time.Minute
	routerStaleQuietAfter    = 5 * time.Minute
	routerStaleObserveWindow = 20 * time.Second
	routerStaleReadInterval  = 5 * time.Second
	routerStaleScreenSettle  = 15 * time.Second
	routerStaleLongQuiet     = 15 * time.Minute
	routerStaleLongSettle    = 15 * time.Minute
)

type activeDreamMarker struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason,omitempty"`
}

type dreamRecoveryRetry struct {
	Day   string `json:"day"`
	Count int    `json:"count"`
}

type dreamFileStamp struct {
	modTime time.Time
	size    int64
}

type dreamRun struct {
	at        time.Time
	started   bool // the dream session is up and has its prompt
	worked    bool
	idleAt    time.Time
	missingAt time.Time
	reason    string
	pane      string
	baseline  map[string]dreamFileStamp
	blockedAt time.Time
	told      bool
}

func (sp *Super) dreaming() bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.dream != nil
}

func (sp *Super) lastDream() time.Time {
	rdb := sp.readDB()
	if rdb == nil {
		return time.Time{}
	}
	var raw string
	if rdb.QueryRow(`SELECT v FROM kv WHERE k='last_dream'`).Scan(&raw) == nil {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (sp *Super) setLastDream(t time.Time) {
	if sp.db == nil {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES('last_dream',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, t.Format(time.RFC3339))
}

func (sp *Super) setLastDreamOutcome(outcome string) {
	if sp.db == nil || outcome == "" {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, lastDreamOutcomeKVKey, outcome)
}

func (sp *Super) setActiveDream(at time.Time, reason string) {
	if sp.db == nil {
		return
	}
	b, err := json.Marshal(activeDreamMarker{At: at, Reason: reason})
	if err != nil {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, activeDreamKVKey, string(b))
}

func (sp *Super) clearActiveDream() {
	if sp.db == nil {
		return
	}
	sp.db.Exec(`DELETE FROM kv WHERE k=?`, activeDreamKVKey)
}

func (sp *Super) loadActiveDream() (activeDreamMarker, bool) {
	rdb := sp.readDB()
	if rdb == nil {
		return activeDreamMarker{}, false
	}
	var raw string
	if rdb.QueryRow(`SELECT v FROM kv WHERE k=?`, activeDreamKVKey).Scan(&raw) != nil || strings.TrimSpace(raw) == "" {
		return activeDreamMarker{}, false
	}
	var m activeDreamMarker
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return activeDreamMarker{}, true
	}
	return m, true
}

func (sp *Super) loadDreamRecoveryRetries(day string) int {
	rdb := sp.readDB()
	if rdb == nil || day == "" {
		return 0
	}
	var raw string
	if rdb.QueryRow(`SELECT v FROM kv WHERE k=?`, dreamRecoveryRetryKVKey).Scan(&raw) != nil || strings.TrimSpace(raw) == "" {
		return 0
	}
	var rec dreamRecoveryRetry
	if err := json.Unmarshal([]byte(raw), &rec); err != nil || rec.Day != day || rec.Count < 0 {
		return 0
	}
	return rec.Count
}

func (sp *Super) saveDreamRecoveryRetries(day string, count int) {
	if sp.db == nil || day == "" {
		return
	}
	b, err := json.Marshal(dreamRecoveryRetry{Day: day, Count: count})
	if err != nil {
		return
	}
	sp.db.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, dreamRecoveryRetryKVKey, string(b))
}

func (sp *Super) clearDreamRecoveryRetries() {
	if sp.db == nil {
		return
	}
	sp.db.Exec(`DELETE FROM kv WHERE k=?`, dreamRecoveryRetryKVKey)
}

// recoverActiveDream cleans up any orphan dream workspace left behind if the
// hub restarted mid-dream and clears the SQLite active_dream marker. If a
// nightly dream is interrupted within its 3-hour window, it allows at most one
// persisted automatic retry for the day before advancing the nightly watermark
// to stop crash loops.
func (sp *Super) recoverActiveDream(ctx context.Context) {
	if sp.WorkerRecoveryBlocked() {
		sp.mu.Lock()
		sp.activeDreamPending = false
		sp.mu.Unlock()
		return
	}
	marker, ok := sp.loadActiveDream()
	if !ok {
		sp.mu.Lock()
		sp.activeDreamPending = false
		sp.mu.Unlock()
		return
	}
	sp.mu.Lock()
	if sp.dream != nil {
		sp.activeDreamPending = false
		sp.mu.Unlock()
		return
	}
	sp.mu.Unlock()

	closed := 0
	if sp.s != nil && sp.s.herdr != nil {
		wss, err := sp.s.herdr.workspacesOnMachine(ctx, "")
		if err != nil {
			// Keep the marker until herdr responds so orphan workspaces are not leaked.
			sp.mu.Lock()
			sp.activeDreamPending = true
			sp.mu.Unlock()
			return
		}
		for _, ws := range wss {
			if _, m := split(ws.ID); ws.Label == dreamLabel && m == "" {
				if sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": ws.ID}, nil) == nil {
					closed++
				}
			}
		}
	}
	if ctx.Err() != nil {
		sp.mu.Lock()
		sp.activeDreamPending = true
		sp.mu.Unlock()
		return
	}

	now := sp.now()
	sp.clearActiveDream()
	retryingNightly := false
	if marker.Reason == "nightly" {
		sp.mu.Lock()
		winStart, winEnd, enabled := sp.nightlyDreamWindowLocked(now)
		sp.mu.Unlock()
		inWindow := false
		day := ""
		if enabled && !marker.At.IsZero() &&
			!now.Before(winStart) && !now.After(winEnd) &&
			!marker.At.Before(winStart) && now.Sub(marker.At) <= dreamNightlyWindow {
			inWindow = true
			day = winStart.Format("2006-01-02")
		}
		if inWindow {
			if retries := sp.loadDreamRecoveryRetries(day); retries < dreamNightlyMaxRecoveryRetries {
				sp.saveDreamRecoveryRetries(day, retries+1)
				retryingNightly = true
			}
		}
		if !retryingNightly {
			wm := now
			if !marker.At.IsZero() && now.Sub(marker.At) > dreamNightlyWindow {
				wm = marker.At
			}
			if sp.lastDream().Before(wm) {
				sp.setLastDream(wm)
			}
		}
	}
	sp.setLastDreamOutcome("recovered")
	sp.recordDreamRun(now, "recovered", "")
	sp.mu.Lock()
	sp.activeDreamPending = false
	if closed > 0 {
		sp.routerLaunchAt = time.Time{}
		msg := "Hub 重启后已自动清理上次未完成的整理记忆工作区"
		if retryingNightly {
			msg = "Hub 重启后已自动清理上次未完成的整理记忆工作区，窗口内将自动补跑一次"
		}
		sp.addSilentEntryLocked("event", mainThread, msg, "", "info")
	}
	sp.mu.Unlock()
	log.Printf("dream: recovered active_dream marker after hub restart (closed=%d, reason=%s, retry=%v)", closed, marker.Reason, retryingNightly)
}

// dreamAtLocked parses the nightly time ("04:00" by default; "off" disables).
func (sp *Super) dreamAtLocked() (h, m int, ok bool) {
	v := sp.st.Settings.DreamAt
	if v == "" {
		v = "04:00"
	}
	if v == "off" {
		return 0, 0, false
	}
	if _, err := fmt.Sscanf(v, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 4, 0, true
	}
	return h, m, true
}

// nextDream is when the nightly dream is due next (zero when off).
func (sp *Super) nextDream(now time.Time) time.Time {
	sp.mu.Lock()
	h, m, ok := sp.dreamAtLocked()
	sp.mu.Unlock()
	if !ok {
		return time.Time{}
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	if !sp.lastDream().Before(t) || now.After(t.Add(dreamNightlyWindow)) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

// somethingHappenedLocked: was there any conversation since t?
func (sp *Super) somethingHappenedLocked(t time.Time) bool {
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e.At.Before(t) {
			return false
		}
		if e.Role == "user" || e.Role == "collie" {
			return true
		}
	}
	return false
}

// nightlyDreamWindowLocked returns today's 3-hour nightly dream window
// [start, end] (ok=false when dreaming is disabled).
func (sp *Super) nightlyDreamWindowLocked(now time.Time) (start, end time.Time, ok bool) {
	h, m, enabled := sp.dreamAtLocked()
	if !enabled {
		return time.Time{}, time.Time{}, false
	}
	start = time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	return start, start.Add(dreamNightlyWindow), true
}

// scheduleNightlyDreamRetryLocked defers the next nightly dream attempt with
// bounded backoff while still inside today's nightly window.
func (sp *Super) scheduleNightlyDreamRetryLocked(now time.Time) (scheduled bool, attempt, max int, wait time.Duration) {
	if len(dreamNightlyRetryWaits) == 0 {
		return false, 0, 0, 0
	}
	winStart, winEnd, ok := sp.nightlyDreamWindowLocked(now)
	if !ok || now.Before(winStart) {
		return false, 0, len(dreamNightlyRetryWaits), 0
	}
	today := winStart.Format("2006-01-02")
	if sp.dreamRetryDay != today {
		sp.dreamRetryDay = today
		sp.dreamNightlyRetries = 0
	}
	max = len(dreamNightlyRetryWaits)
	if sp.dreamNightlyRetries >= max {
		return false, sp.dreamNightlyRetries, max, 0
	}
	wait = dreamNightlyRetryWaits[sp.dreamNightlyRetries]
	if !now.Add(wait).Before(winEnd) {
		return false, sp.dreamNightlyRetries, max, 0
	}
	sp.dreamNightlyRetries++
	sp.dreamRetryAfter = now.Add(wait)
	return true, sp.dreamNightlyRetries, max, wait
}

func (sp *Super) resetNightlyDreamRetryLocked() {
	sp.dreamRetryAfter = time.Time{}
	sp.dreamNightlyRetries = 0
	sp.dreamRetryDay = ""
}

func formatDreamRetryWait(d time.Duration) string {
	if d >= time.Minute {
		mins := int((d + 30*time.Second) / time.Minute)
		if mins < 1 {
			mins = 1
		}
		return fmt.Sprintf("%d 分钟", mins)
	}
	secs := int((d + 500*time.Millisecond) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return fmt.Sprintf("%d 秒", secs)
}

func (sp *Super) snapshotDreamJournals() map[string]dreamFileStamp {
	dir := filepath.Join(sp.routerDir(), "dreams")
	entries, err := os.ReadDir(dir)
	snap := make(map[string]dreamFileStamp)
	if err != nil {
		return snap
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			snap[e.Name()] = dreamFileStamp{modTime: info.ModTime(), size: info.Size()}
		}
	}
	return snap
}

func isNonEmptyDreamJournal(path string) (os.FileInfo, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, false
	}
	b, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(b)) == "" {
		return nil, false
	}
	return info, true
}

// findDreamJournal verifies that this run produced or updated a non-empty
// dreams/*.md journal file. It checks the expected timestamped path first and,
// when a pre-run baseline snapshot exists, also accepts any newly created or
// modified dreams/*.md file written during the run.
func (sp *Super) findDreamJournal(at time.Time, baseline map[string]dreamFileStamp) (string, bool) {
	if sp == nil {
		return "", false
	}
	dreamsDir := filepath.Join(sp.routerDir(), "dreams")
	changed := func(name string, info os.FileInfo) bool {
		if baseline == nil {
			return true
		}
		prev, existed := baseline[name]
		if !existed {
			return true
		}
		return !info.ModTime().Equal(prev.modTime) || info.Size() != prev.size
	}
	if !at.IsZero() {
		expectedName := journalName(at) + ".md"
		expectedPath := filepath.Join(dreamsDir, expectedName)
		if info, ok := isNonEmptyDreamJournal(expectedPath); ok && changed(expectedName, info) {
			return expectedPath, true
		}
	}
	if baseline == nil {
		return "", false
	}
	entries, err := os.ReadDir(dreamsDir)
	if err != nil {
		return "", false
	}
	var bestPath string
	var bestMod time.Time
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		p := filepath.Join(dreamsDir, name)
		info, ok := isNonEmptyDreamJournal(p)
		if !ok || !changed(name, info) {
			continue
		}
		if bestPath == "" || info.ModTime().After(bestMod) || (info.ModTime().Equal(bestMod) && name > filepath.Base(bestPath)) {
			bestPath = p
			bestMod = info.ModTime()
		}
	}
	return bestPath, bestPath != ""
}

func (sp *Super) inspectDreamPaneError(ctx context.Context, pane string) (msg string, isAuthWall bool) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || pane == "" {
		return "", false
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rr, err := sp.s.herdr.Read(readCtx, pane, "recent_unwrapped", "text", 40)
	if err != nil {
		return "", false
	}
	wall, hasWall, stopMsg := inspectWorkerScreen(rr.Text, "", cliAuthDetectOptions{})
	if hasWall {
		return clip(trimWorkerErrorLine(wall.Reason), 200), true
	}
	if stopMsg != "" {
		return classifyWorkerAPIError(stopMsg).Message, false
	}
	return "", false
}

// isDreamNonRetryableError reports whether an incomplete dream hit a permanent
// error (auth wall, invalid key/model, context limit, content block, or hard
// quota exhaustion) that should not consume nightly backoff retries.
func isDreamNonRetryableError(msg string, isAuthWall bool) bool {
	if isAuthWall {
		return true
	}
	clean := strings.TrimSpace(msg)
	if clean == "" {
		return false
	}
	if isRegionRestrictedError(clean) || isTransientNotFoundError(clean) {
		return false
	}
	return isWorkerContentBlockedError(clean) || matchesWorkerNonRetryable(clean) || isQuotaExhaustedError(clean)
}

// checkDream runs every tick: drives a dream in progress, or starts the nightly one.
func (sp *Super) checkDream(ctx context.Context, live map[string]liveAgent, queued, routerStale bool) {
	sp.mu.Lock()
	if sp.workerRecoveryBlocked {
		sp.mu.Unlock()
		return
	}
	d := sp.dream
	pendingRecovery := sp.activeDreamPending
	sp.mu.Unlock()
	if pendingRecovery && d == nil {
		sp.recoverActiveDream(ctx)
		sp.mu.Lock()
		stillPending := sp.activeDreamPending
		sp.mu.Unlock()
		if stillPending {
			return
		}
	}
	if d != nil {
		sp.driveDream(ctx, d, live)
		return
	}
	now := sp.now()
	next := sp.nextDream(now)
	if next.IsZero() || now.Before(next) || now.After(next.Add(dreamNightlyWindow)) {
		return
	}
	a, alive := live[routerName]
	sp.mu.Lock()
	if !sp.dreamRetryAfter.IsZero() && now.Before(sp.dreamRetryAfter) {
		sp.mu.Unlock()
		return
	}
	routerBusy := alive && a.Status != "idle" && a.Status != "done" && !(a.Status == "working" && routerStale)
	askedBusy := (!sp.routerAskedAt.IsZero() && !routerStale) || sp.routerRetrying || sp.routerNudgeInFlight != nil
	busy := sp.handoverBusyLocked() || sp.isHubUpdatingLocked() || sp.st.Settings.Paused || queued || askedBusy || routerBusy
	happened := sp.somethingHappenedLocked(sp.lastDream())
	sp.mu.Unlock()
	if busy {
		return
	}
	if !happened {
		sp.setLastDream(now) // a quiet day: nothing to dream about
		sp.setLastDreamOutcome("skipped")
		sp.recordDreamRun(now, "skipped", "")
		return
	}
	if alive && a.Status == "working" && routerStale {
		log.Printf("dream: router %s appears stale-working (title=%q); proceeding with nightly dream", a.Pane, a.TerminalTitle)
	}
	sp.StartDream(ctx, "nightly")
}
