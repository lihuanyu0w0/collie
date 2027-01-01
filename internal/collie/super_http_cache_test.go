package collie

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func doGetWithETag(h http.HandlerFunc, target, inm string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if inm != "" {
		req.Header.Set("If-None-Match", inm)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestSuperTodayHTTPCacheHitAndInvalidationBoundaries(t *testing.T) {
	t.Parallel()
	sp, _, call := newPendingTestEnv(t)
	srv := sp.s

	loc := time.Local
	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 31, 14, 0, 0, 0, loc)
	sp.mu.Lock()
	sp.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	}
	sp.st.Seq = 10
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "Cache Audit", Text: "Inspect today cache", At: curNow.Add(-30 * time.Minute)},
		&Entry{ID: "e2", Role: "collie", Thread: mainThread, Topic: "Cache Audit", Re: &Quote{Entry: "e1"}, Text: "Added revision cache for today endpoint.", At: curNow.Add(-20 * time.Minute)},
	)
	sp.st.Timers = []*Timer{
		{ID: "m1", Spec: "at 15:00", Text: "Afternoon check", Thread: mainThread, Topic: "Cache Ops", Enabled: true, NextRun: time.Date(2026, 12, 31, 15, 0, 0, 0, loc)},
	}
	sp.changedLocked()
	sp.mu.Unlock()
	sp.flush()

	// 1. Cold 200 populates cache; warm 200 & 304 hit cache with identical ETag.
	r1 := doGetWithETag(srv.superToday, "/api/super/today", "")
	if r1.Code != http.StatusOK {
		t.Fatalf("cold today = %d: %s", r1.Code, r1.Body.String())
	}
	etag1 := r1.Header().Get("ETag")
	if etag1 == "" {
		t.Fatal("missing ETag on /api/super/today")
	}
	r2 := doGetWithETag(srv.superToday, "/api/super/today", etag1)
	if r2.Code != http.StatusNotModified {
		t.Fatalf("warm 304 = %d, want 304", r2.Code)
	}
	r3 := doGetWithETag(srv.superToday, "/api/super/today", "")
	if r3.Code != http.StatusOK || r3.Header().Get("ETag") != etag1 || r3.Body.String() != r1.Body.String() {
		t.Fatalf("warm 200 mismatch: code=%d etag=%q", r3.Code, r3.Header().Get("ETag"))
	}

	assertInvalidated := func(step string, prevETag string) (todayView, string) {
		t.Helper()
		rec := doGetWithETag(srv.superToday, "/api/super/today", prevETag)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200 after mutation, got %d (stale 304)", step, rec.Code)
		}
		nextETag := rec.Header().Get("ETag")
		if nextETag == "" || nextETag == prevETag {
			t.Fatalf("%s: ETag did not advance: prev=%q next=%q", step, prevETag, nextETag)
		}
		var tv todayView
		if err := json.Unmarshal(rec.Body.Bytes(), &tv); err != nil {
			t.Fatalf("%s: unmarshal: %v", step, err)
		}
		// Immediately re-checking with new ETag must short-circuit to 304.
		rec304 := doGetWithETag(srv.superToday, "/api/super/today", nextETag)
		if rec304.Code != http.StatusNotModified {
			t.Fatalf("%s: follow-up 304 = %d, want 304", step, rec304.Code)
		}
		return tv, nextETag
	}

	// 2. Worker status change (working -> blocked with error) immediately invalidates.
	sp.mu.Lock()
	sp.st.Workers["wk-1"] = &Worker{
		Name: "wk-1", Thread: mainThread, Topic: "Cache Audit", Status: "blocked",
		LastError: "429 rate_limit_error", CreatedAt: curNow.Add(-5 * time.Minute), ReportAt: curNow.Add(-1 * time.Minute),
	}
	sp.changedLocked()
	sp.mu.Unlock()
	tv, etag := assertInvalidated("worker blocked", etag1)
	if tv.Stats.ActiveWorkerCount != 1 || len(tv.Recent) != 1 || tv.Recent[0].Status != "attn" {
		t.Fatalf("worker blocked not reflected: %+v", tv)
	}

	// 3. Worker settles -> immediately invalidates.
	sp.mu.Lock()
	sp.st.Workers["wk-1"].Ended = true
	sp.st.Workers["wk-1"].Status = "done"
	sp.changedLocked()
	sp.mu.Unlock()
	tv, etag = assertInvalidated("worker ended", etag)
	if tv.Stats.ActiveWorkerCount != 0 {
		t.Fatalf("worker ended not reflected: %+v", tv.Stats)
	}

	// 4. TopicMeta summary update via API immediately invalidates.
	sumRec := call(http.MethodPost, topicUpdatePath, map[string]any{"topic": "Cache Audit", "summary": "Explicit summary v1"})
	if sumRec.Code != http.StatusOK {
		t.Fatalf("topic update = %d: %s", sumRec.Code, sumRec.Body.String())
	}
	tv, etag = assertInvalidated("topic summary update", etag)
	if len(tv.Recent) != 1 || tv.Recent[0].Summary != "Explicit summary v1" {
		t.Fatalf("topic summary not reflected: %+v", tv.Recent)
	}

	// 5. Read cursor mutation immediately invalidates.
	if _, err := sp.MarkChatReadWithOptions(MarkChatReadOpts{EntryID: "e1"}); err != nil {
		t.Fatalf("MarkChatRead: %v", err)
	}
	tv, etag = assertInvalidated("mark read", etag)
	if len(tv.Recent) != 1 || !tv.Recent[0].Unread {
		t.Fatalf("read floor change not reflected: %+v", tv.Recent)
	}

	// 6. Topic close immediately invalidates.
	closeRec := call(http.MethodPost, topicClosePath, map[string]any{"topic": "Cache Audit", "closed": true})
	if closeRec.Code != http.StatusOK {
		t.Fatalf("topic close = %d: %s", closeRec.Code, closeRec.Body.String())
	}
	tv, etag = assertInvalidated("topic close", etag)
	if len(tv.Done) != 1 || !tv.Done[0].Closed || len(tv.Recent) != 0 {
		t.Fatalf("topic close not reflected: done=%+v recent=%+v", tv.Done, tv.Recent)
	}

	// 7. Timer NextRun passing wall clock without any state write immediately invalidates via validUntil.
	if len(tv.RemainingTimers) != 1 {
		t.Fatalf("expected 1 remaining timer before 15:00, got %+v", tv.RemainingTimers)
	}
	clockMu.Lock()
	curNow = time.Date(2026, 12, 31, 15, 0, 1, 0, loc)
	clockMu.Unlock()
	tv, etag = assertInvalidated("timer next_run passed", etag)
	if len(tv.RemainingTimers) != 0 {
		t.Fatalf("remaining_timers must drop passed timer: %+v", tv.RemainingTimers)
	}

	// 8. Timer creation via HTTP API immediately invalidates.
	addTmRec := call(http.MethodPost, "/api/super/timers", map[string]any{
		"spec": "at 2026-12-31 18:30", "text": "Evening check", "topic": "Cache Ops",
	})
	if addTmRec.Code != http.StatusOK {
		t.Fatalf("add timer = %d: %s", addTmRec.Code, addTmRec.Body.String())
	}
	tv, etag = assertInvalidated("timer added", etag)
	if len(tv.RemainingTimers) != 1 {
		t.Fatalf("new timer not reflected: %+v", tv.RemainingTimers)
	}

	// 9. New chat reply immediately invalidates.
	repRec := call(http.MethodPost, "/api/super/reply", map[string]any{
		"re": "e2", "topic": "Cache Audit", "text": "Reopened with a new follow-up reply.",
	})
	if repRec.Code != http.StatusOK {
		t.Fatalf("reply = %d: %s", repRec.Code, repRec.Body.String())
	}
	tv, etag = assertInvalidated("new reply", etag)
	if len(tv.Recent) != 1 {
		t.Fatalf("new reply did not reopen topic in today recent: %+v", tv)
	}

	// 10. Router auth error set/clear immediately invalidates.
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID: sp.st.nextID("e"), Role: "event", Thread: mainThread, Ref: routerName, Tone: "error",
		Text: "CLI(claude) auth expired", At: curNow.Add(-1 * time.Minute),
	})
	sp.changedLocked()
	sp.routerErr = &RouterErrorView{Code: "auth", Kind: "claude", At: curNow}
	sp.mu.Unlock()
	_, etag = assertInvalidated("routerErr set", etag)
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, Topic: "Recovery",
		Text: "Back online after re-auth.", At: curNow,
	})
	sp.routerErr = nil
	sp.changedLocked()
	sp.mu.Unlock()
	_, etag = assertInvalidated("routerErr cleared", etag)

	// 11. Historical date query (?date=2026-12-30) has independent cache slot.
	histRec := doGetWithETag(srv.superToday, "/api/super/today?date=2026-12-30", "")
	if histRec.Code != http.StatusOK {
		t.Fatalf("historical date = %d", histRec.Code)
	}
	histETag := histRec.Header().Get("ETag")
	if histRec304 := doGetWithETag(srv.superToday, "/api/super/today?date=2026-12-30", histETag); histRec304.Code != http.StatusNotModified {
		t.Fatalf("historical 304 = %d, want 304", histRec304.Code)
	}

	// 12. Midnight cross-day rollover invalidates both live today and historical next_date/is_today!
	clockMu.Lock()
	curNow = time.Date(2027, 1, 1, 0, 0, 5, 0, loc)
	clockMu.Unlock()
	tvNextDay, _ := assertInvalidated("midnight rollover", etag)
	if tvNextDay.Date != "2027-01-01" || !tvNextDay.IsToday || tvNextDay.PrevDate != "2026-12-31" {
		t.Fatalf("midnight rollover view mismatch: %+v", tvNextDay)
	}
}

func TestSuperTopicsHTTPCacheHitInvalidationAndLiveTasks(t *testing.T) {
	t.Parallel()
	env := newTopicPinTestEnv(t)
	sp := env.sp
	srv := env.srv

	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	sp.mu.Lock()
	sp.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	}
	sp.st.Seq = 10
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "Alpha", Text: "Start Alpha", At: curNow.Add(-2 * time.Hour)},
		&Entry{ID: "e2", Role: "collie", Thread: mainThread, Topic: "Alpha", Re: &Quote{Entry: "e1"}, Text: "Working on Alpha", At: curNow.Add(-1 * time.Hour)},
		&Entry{ID: "e3", Role: "user", Thread: mainThread, Topic: "Beta", Text: "Start Beta", At: curNow.Add(-30 * time.Minute)},
	)
	sp.changedLocked()
	sp.mu.Unlock()
	if err := sp.flushErr(); err != nil {
		t.Fatal(err)
	}

	// Default /api/super/topics and ?live=1 and ?limit=1 each cache independently and return 304.
	rDef := doGetWithETag(srv.superTopicList, topicListPath, "")
	rLim := doGetWithETag(srv.superTopicList, topicListPath+"?limit=1", "")
	rLive := doGetWithETag(srv.superTopicList, topicListPath+"?live=1", "")
	for name, rec := range map[string]*httptest.ResponseRecorder{"default": rDef, "limit=1": rLim, "live=1": rLive} {
		if rec.Code != http.StatusOK || rec.Header().Get("ETag") == "" {
			t.Fatalf("%s initial GET = %d etag=%q", name, rec.Code, rec.Header().Get("ETag"))
		}
	}
	etagDef := rDef.Header().Get("ETag")
	etagLim := rLim.Header().Get("ETag")
	etagLive := rLive.Header().Get("ETag")
	if etagDef == etagLim {
		t.Fatalf("limit=1 must not collide with default limit ETag: %q", etagDef)
	}
	if rec := doGetWithETag(srv.superTopicList, topicListPath, etagDef); rec.Code != http.StatusNotModified {
		t.Fatalf("default 304 = %d", rec.Code)
	}
	if rec := doGetWithETag(srv.superTopicList, topicListPath+"?limit=1", etagLim); rec.Code != http.StatusNotModified {
		t.Fatalf("limit=1 304 = %d", rec.Code)
	}
	if rec := doGetWithETag(srv.superTopicList, topicListPath+"?live=1", etagLive); rec.Code != http.StatusNotModified {
		t.Fatalf("live=1 304 = %d", rec.Code)
	}

	// 1. Pin topic invalidates BOTH default and ?live=1 immediately.
	if rec := env.call(http.MethodPost, "/api/super/topics/pin", map[string]any{"topic": "Alpha", "pinned": true}); rec.Code != http.StatusOK {
		t.Fatalf("pin = %d: %s", rec.Code, rec.Body.String())
	}
	rDef2 := doGetWithETag(srv.superTopicList, topicListPath, etagDef)
	rLive2 := doGetWithETag(srv.superTopicList, topicListPath+"?live=1", etagLive)
	if rDef2.Code != http.StatusOK || rLive2.Code != http.StatusOK {
		t.Fatalf("pin must invalidate default (%d) and live (%d)", rDef2.Code, rLive2.Code)
	}
	etagDef = rDef2.Header().Get("ETag")
	etagLive = rLive2.Header().Get("ETag")

	// 2. Topic summary update invalidates default list immediately.
	if rec := env.call(http.MethodPost, topicUpdatePath, map[string]any{"topic": "Alpha", "summary": "Cached summary"}); rec.Code != http.StatusOK {
		t.Fatalf("update summary = %d", rec.Code)
	}
	rDef3 := doGetWithETag(srv.superTopicList, topicListPath, etagDef)
	if rDef3.Code != http.StatusOK {
		t.Fatalf("summary update must invalidate default topics, got %d", rDef3.Code)
	}
	etagDef = rDef3.Header().Get("ETag")

	// 3. Topic rename/organize invalidates both default and ?live=1.
	if rec := env.call(http.MethodPost, topicOrganizePath, map[string]any{"from": "Beta", "to": "Beta Renamed"}); rec.Code != http.StatusOK {
		t.Fatalf("organize = %d: %s", rec.Code, rec.Body.String())
	}
	rDef4 := doGetWithETag(srv.superTopicList, topicListPath, etagDef)
	rLive4 := doGetWithETag(srv.superTopicList, topicListPath+"?live=1", etagLive)
	if rDef4.Code != http.StatusOK || rLive4.Code != http.StatusOK {
		t.Fatalf("organize must invalidate default (%d) and live (%d)", rDef4.Code, rLive4.Code)
	}
	etagLive = rLive4.Header().Get("ETag")

	// 4. Adding a memory/tasks/*.md note invalidates ?live=1 via tasksSig.
	tasksDir := filepath.Join(sp.memDir(), "tasks")
	if err := os.MkdirAll(tasksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	taskFile := filepath.Join(tasksDir, "t-cache.md")
	if err := os.WriteFile(taskFile, []byte("# Cache Task\n- [ ] Verify invalidation\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rLive5 := doGetWithETag(srv.superTopicList, topicListPath+"?live=1", etagLive)
	if rLive5.Code != http.StatusOK {
		t.Fatalf("adding memory/tasks file must invalidate ?live=1, got %d", rLive5.Code)
	}
	var liveOut topicLiveResult
	if err := json.Unmarshal(rLive5.Body.Bytes(), &liveOut); err != nil {
		t.Fatal(err)
	}
	if len(liveOut.UnlinkedTasks) == 0 {
		t.Fatalf("expected new unlinked task in ?live=1, got %+v", liveOut)
	}
	etagLive = rLive5.Header().Get("ETag")

	// 5. Advancing clock past 72h live cooldown expires ?live=1 cache automatically.
	clockMu.Lock()
	curNow = curNow.Add(73 * time.Hour)
	clockMu.Unlock()
	rLive6 := doGetWithETag(srv.superTopicList, topicListPath+"?live=1", etagLive)
	if rLive6.Code != http.StatusOK {
		t.Fatalf("advancing clock past 72h must expire ?live=1 cache, got %d", rLive6.Code)
	}
}

func TestSuperTodayAndTopicsHTTPCacheConcurrentRace(t *testing.T) {
	t.Parallel()
	env := newTopicPinTestEnv(t)
	sp := env.sp
	srv := env.srv

	now := time.Now().UTC().Truncate(time.Second)
	sp.mu.Lock()
	sp.st.Seq = 100
	for i := 1; i <= 12; i++ {
		tp := fmt.Sprintf("Topic %d", i)
		sp.st.Entries = append(sp.st.Entries,
			&Entry{ID: fmt.Sprintf("e%d", i*2-1), Role: "user", Thread: mainThread, Topic: tp, Text: "Prompt " + tp, At: now.Add(-time.Duration(i) * time.Minute)},
			&Entry{ID: fmt.Sprintf("e%d", i*2), Role: "collie", Thread: mainThread, Topic: tp, Re: &Quote{Entry: fmt.Sprintf("e%d", i*2-1)}, Text: "Reply " + tp, At: now.Add(-time.Duration(i)*time.Minute + 10*time.Second)},
		)
	}
	sp.changedLocked()
	sp.mu.Unlock()
	if err := sp.flushErr(); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup

	// Concurrent readers across /api/super/today, /api/super/topics, /api/super/topics?live=1 (200 & 304).
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var lastTodayETag, lastTopicsETag, lastLiveETag string
			for {
				select {
				case <-stop:
					return
				default:
				}
				recT := doGetWithETag(srv.superToday, "/api/super/today", lastTodayETag)
				if recT.Code == http.StatusOK {
					var tv todayView
					if err := json.Unmarshal(recT.Body.Bytes(), &tv); err != nil {
						t.Errorf("reader %d bad today JSON: %v", id, err)
						return
					}
					lastTodayETag = recT.Header().Get("ETag")
				} else if recT.Code != http.StatusNotModified {
					t.Errorf("reader %d today status=%d", id, recT.Code)
					return
				}

				recL := doGetWithETag(srv.superTopicList, topicListPath, lastTopicsETag)
				if recL.Code == http.StatusOK {
					var out topicListResult
					if err := json.Unmarshal(recL.Body.Bytes(), &out); err != nil {
						t.Errorf("reader %d bad topics JSON: %v", id, err)
						return
					}
					lastTopicsETag = recL.Header().Get("ETag")
				} else if recL.Code != http.StatusNotModified {
					t.Errorf("reader %d topics status=%d", id, recL.Code)
					return
				}

				recLive := doGetWithETag(srv.superTopicList, topicListPath+"?live=1", lastLiveETag)
				if recLive.Code == http.StatusOK {
					var out topicLiveResult
					if err := json.Unmarshal(recLive.Body.Bytes(), &out); err != nil {
						t.Errorf("reader %d bad live topics JSON: %v", id, err)
						return
					}
					lastLiveETag = recLive.Header().Get("ETag")
				} else if recLive.Code != http.StatusNotModified {
					t.Errorf("reader %d live topics status=%d", id, recLive.Code)
					return
				}
			}
		}(g)
	}

	// Concurrent writers mutating entries, workers, timers, pins, summaries, and read cursors.
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func(wid int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				sp.mu.Lock()
				eid := sp.st.nextID("e")
				tp := fmt.Sprintf("Topic %d", (i%6)+1)
				sp.st.Entries = append(sp.st.Entries, &Entry{
					ID: eid, Role: "collie", Thread: mainThread, Topic: tp,
					Text: fmt.Sprintf("Concurrent update %d-%d", wid, i), At: time.Now().UTC(),
				})
				wkName := fmt.Sprintf("race-wk-%d-%d", wid, i%4)
				sp.st.Workers[wkName] = &Worker{
					Name: wkName, Thread: mainThread, Topic: tp,
					Status: "working", CreatedAt: time.Now().UTC(),
				}
				sp.changedLocked()
				sp.mu.Unlock()
				if i%4 == 0 {
					_, _, _ = sp.PinTopic(tp, nil)
				}
				if i%5 == 0 {
					_, _ = sp.UpdateTopicSummary(t.Context(), tp, fmt.Sprintf("Sum %d-%d", wid, i))
				}
			}
		}(w)
	}

	time.Sleep(150 * time.Millisecond)
	close(stop)
	wg.Wait()

	// Final read after all writers settle must reflect a final explicit marker (no torn/stale cached entry).
	const finalMarker = "FINAL-CONCURRENT-SUMMARY-MARKER"
	if _, err := sp.UpdateTopicSummary(t.Context(), "Topic 1", finalMarker); err != nil {
		t.Fatal(err)
	}
	finalToday := doGetWithETag(srv.superToday, "/api/super/today", "")
	if finalToday.Code != http.StatusOK {
		t.Fatalf("final today = %d", finalToday.Code)
	}
	var tv todayView
	if err := json.Unmarshal(finalToday.Body.Bytes(), &tv); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range tv.Recent {
		if it.Topic == "Topic 1" && it.Summary == finalMarker {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("final today missing latest summary %q after concurrent race: %+v", finalMarker, tv.Recent)
	}
}

func TestSuperTodayAndTopicsHTTPCacheSkipOnSQLiteReadError(t *testing.T) {
	t.Parallel()
	env := newTopicPinTestEnv(t)
	sp := env.sp
	srv := env.srv

	now := time.Date(2026, 12, 31, 14, 0, 0, 0, time.Local)
	sp.mu.Lock()
	sp.nowFn = func() time.Time { return now }
	sp.st.Seq = 10
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "Cold Alpha", Text: "Cold history entry", At: now.Add(-2 * time.Hour)},
		&Entry{ID: "e2", Role: "collie", Thread: mainThread, Topic: "Cold Alpha", Re: &Quote{Entry: "e1"}, Text: "Cold reply", At: now.Add(-1 * time.Hour)},
	)
	sp.changedLocked()
	sp.mu.Unlock()
	if err := sp.flushErr(); err != nil {
		t.Fatal(err)
	}

	// Evict in-memory entries so SQLite read is required for complete data.
	sp.mu.Lock()
	sp.st.Entries = nil
	sp.entryCache = map[string]*Entry{}
	sp.mu.Unlock()

	closedDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	_ = closedDB.Close()

	// Temporarily inject closed readDB to simulate transient SQLite read error.
	origRoDB := sp.roDB
	sp.roDB = closedDB

	errTodayRec := doGetWithETag(srv.superToday, "/api/super/today", "")
	if errTodayRec.Code != http.StatusOK {
		t.Fatalf("today during transient sqlite error = %d, want 200 fallback", errTodayRec.Code)
	}
	srv.todayCacheMu.Lock()
	todayCacheLen := len(srv.todayCache)
	srv.todayCacheMu.Unlock()
	if todayCacheLen != 0 {
		t.Fatalf("todayCache must NOT store result built with SQLite read error, got len=%d", todayCacheLen)
	}

	errLiveRec := doGetWithETag(srv.superTopicList, topicListPath+"?live=1", "")
	if errLiveRec.Code != http.StatusOK {
		t.Fatalf("live topics during transient sqlite error = %d, want 200 fallback", errLiveRec.Code)
	}
	srv.topicsCacheMu.Lock()
	topicsCacheLen := len(srv.topicsCache)
	srv.topicsCacheMu.Unlock()
	if topicsCacheLen != 0 {
		t.Fatalf("topicsCache must NOT store live result built with SQLite read error, got len=%d", topicsCacheLen)
	}

	// Restore healthy readDB: next requests must immediately fetch real SQLite rows and populate cache.
	sp.roDB = origRoDB

	okTodayRec := doGetWithETag(srv.superToday, "/api/super/today", errTodayRec.Header().Get("ETag"))
	if okTodayRec.Code != http.StatusOK {
		t.Fatalf("recovered today = %d, want 200", okTodayRec.Code)
	}
	var tv todayView
	if err := json.Unmarshal(okTodayRec.Body.Bytes(), &tv); err != nil {
		t.Fatalf("unmarshal recovered today: %v", err)
	}
	if len(tv.Recent) != 1 || tv.Recent[0].Topic != "Cold Alpha" {
		t.Fatalf("recovered today missing SQLite topic Cold Alpha: %+v", tv.Recent)
	}
	srv.todayCacheMu.Lock()
	todayCacheLen = len(srv.todayCache)
	srv.todayCacheMu.Unlock()
	if todayCacheLen == 0 {
		t.Fatal("todayCache should populate once SQLite read succeeds")
	}

	okLiveRec := doGetWithETag(srv.superTopicList, topicListPath+"?live=1", errLiveRec.Header().Get("ETag"))
	if okLiveRec.Code != http.StatusOK {
		t.Fatalf("recovered live topics = %d, want 200", okLiveRec.Code)
	}
	var liveRes topicLiveResult
	if err := json.Unmarshal(okLiveRec.Body.Bytes(), &liveRes); err != nil {
		t.Fatalf("unmarshal recovered live topics: %v", err)
	}
	if len(liveRes.Live) != 1 || liveRes.Live[0].Topic != "Cold Alpha" {
		t.Fatalf("recovered live topics missing SQLite topic Cold Alpha: %+v", liveRes.Live)
	}
	srv.topicsCacheMu.Lock()
	topicsCacheLen = len(srv.topicsCache)
	srv.topicsCacheMu.Unlock()
	if topicsCacheLen == 0 {
		t.Fatal("topicsCache should populate once SQLite read succeeds")
	}
}

func TestETagMatchesMultiHeaderIfNoneMatch(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	srv := sp.s

	rec := doGetWithETag(srv.superToday, "/api/super/today", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("today = %d", rec.Code)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}

	// Multiple If-None-Match header lines: match appears on 2nd header line.
	reqMulti := httptest.NewRequest(http.MethodGet, "/api/super/today", nil)
	reqMulti.Header.Add("If-None-Match", `"stale-first-line"`)
	reqMulti.Header.Add("If-None-Match", `"other", `+etag)
	if !etagMatches(reqMulti, etag) {
		t.Fatalf("etagMatches must match across multiple If-None-Match header lines")
	}
	rec304 := httptest.NewRecorder()
	srv.superToday(rec304, reqMulti)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("multi-header If-None-Match today = %d, want 304", rec304.Code)
	}

	// Wildcard on 2nd If-None-Match header line.
	reqStar := httptest.NewRequest(http.MethodGet, "/api/super/today", nil)
	reqStar.Header.Add("If-None-Match", `"nope"`)
	reqStar.Header.Add("If-None-Match", "*")
	if !etagMatches(reqStar, etag) {
		t.Fatalf("etagMatches must match wildcard on subsequent If-None-Match header line")
	}

	// Non-matching across multiple lines must remain false.
	reqMiss := httptest.NewRequest(http.MethodGet, "/api/super/today", nil)
	reqMiss.Header.Add("If-None-Match", `"miss-1"`)
	reqMiss.Header.Add("If-None-Match", `"miss-2"`)
	if etagMatches(reqMiss, etag) {
		t.Fatalf("etagMatches must not match unrelated multi-line If-None-Match headers")
	}
}
