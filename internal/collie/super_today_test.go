package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSuperTodayAggregationCrossDaySummaryArtifactsAndTimers(t *testing.T) {
	t.Parallel()
	sp, _, call := newPendingTestEnv(t)

	// Deterministic clock: 2026-12-25 14:30:00 local time.
	loc := time.Local
	fixedNow := time.Date(2026, 12, 25, 14, 30, 0, 0, loc)
	sp.mu.Lock()
	sp.nowFn = func() time.Time { return fixedNow }
	sp.mu.Unlock()

	// Create two local deliverable files so artifact titles resolve cleanly.
	tmpDir := t.TempDir()
	reportPath := filepath.Join(tmpDir, "release-audit.md")
	if err := os.WriteFile(reportPath, []byte("# Release Audit Report\nAll checks green.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	specPath := filepath.Join(tmpDir, "api-spec.json")
	if err := os.WriteFile(specPath, []byte(`{"version":"0.5.1"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	yesterday := time.Date(2026, 12, 24, 16, 20, 0, 0, loc)
	todayMorning := time.Date(2026, 12, 25, 9, 45, 0, 0, loc)
	todayMidday := time.Date(2026, 12, 25, 11, 15, 0, 0, loc)
	todayAfternoon := time.Date(2026, 12, 25, 14, 10, 0, 0, loc)

	sp.mu.Lock()
	sp.st.Seq = 20
	sp.st.Entries = append(sp.st.Entries,
		// Yesterday's closed/delivered topic (verifies cross-day review and summary isolation).
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "Legacy Migration", Text: "Finish DB migration dry-run", At: yesterday.Add(-15 * time.Minute)},
		&Entry{ID: "e2", Role: "collie", Thread: mainThread, Topic: "Legacy Migration", Re: &Quote{Entry: "e1"}, Text: "**Migration dry-run passed** with zero schema drift. Next step is production cutover.", At: yesterday},

		// Today's active topic WITHOUT explicit summary: latest reply is a short receipt ("收到，马上看"),
		// so high-SNR fallback must pick the earlier substantive reply's cleaned first sentence.
		&Entry{ID: "e3", Role: "user", Thread: mainThread, Topic: "Query Planner", Text: "Check slow index scan", At: todayMorning.Add(-10 * time.Minute)},
		&Entry{ID: "e4", Role: "collie", Thread: mainThread, Topic: "Query Planner", Re: &Quote{Entry: "e3"}, Text: "### Root Cause\n- **Composite index** cut p99 latency from 180ms to 24ms in staging. Full trace attached below.\n```sql\nEXPLAIN SELECT 1;\n```", At: todayMorning},
		&Entry{ID: "e5", Role: "collie", Thread: mainThread, Topic: "Query Planner", Re: &Quote{Entry: "e3"}, Text: "收到，马上看。", At: todayAfternoon},

		// Today's deliverable topic (unclosed, has --file and doc link, no live worker/pending -> lands in done).
		&Entry{ID: "e6", Role: "user", Thread: mainThread, Topic: "Release Audit", Text: "Generate release audit package", At: todayMidday.Add(-20 * time.Minute)},
		&Entry{ID: "e7", Role: "collie", Thread: mainThread, Topic: "Release Audit", Re: &Quote{Entry: "e6"}, Text: "Compiled audit bundle and linked [Design Doc](https://docs.example.com/docs/v051-spec) for review.", Files: []string{reportPath, specPath}, At: todayMidday},

		// Today's closed topic WITH explicit summary set via TopicMeta.
		&Entry{ID: "e8", Role: "user", Thread: mainThread, Topic: "Bench Cleanup", Text: "Prune stale fixtures", At: todayMorning.Add(30 * time.Minute)},
		&Entry{ID: "e9", Role: "collie", Thread: mainThread, Topic: "Bench Cleanup", Re: &Quote{Entry: "e8"}, Text: "Removed 14 obsolete fixtures and updated CI.", At: todayMorning.Add(45 * time.Minute)},
	)
	sp.st.ClosedTopics = map[string]string{
		"bench cleanup": "e9",
	}
	sp.st.TopicMeta = map[string]TopicMeta{
		"bench cleanup": {
			Summary:   "Cleaned 14 stale bench fixtures and verified green CI",
			UpdatedAt: todayMorning.Add(50 * time.Minute).UTC(),
			ClosedAt:  todayMorning.Add(50 * time.Minute).UTC(),
		},
		// Explicit summary updated TODAY on yesterday's topic must NOT leak onto yesterday's view.
		"legacy migration": {
			Summary:   "Follow-up note written on Dec 25",
			UpdatedAt: todayAfternoon.UTC(),
		},
	}
	sp.st.LastReadEntryID = "e4"
	sp.st.TopicReadFloor = "e4"
	sp.st.Timers = []*Timer{
		// Past timer (already before 14:30) -> excluded.
		{ID: "tm1", Spec: "daily 09:00", Text: "Morning standup check", Enabled: true, NextRun: time.Date(2026, 12, 25, 9, 0, 0, 0, loc)},
		// Remaining today timers -> included, sorted ASC.
		{ID: "tm2", Spec: "at 2026-12-25 18:00", Text: "Cut **v0.5.1** release candidate", Topic: "Release Audit", Enabled: true, NextRun: time.Date(2026, 12, 25, 18, 0, 0, 0, loc)},
		{ID: "tm3", Spec: "at 2026-12-25 16:15", Text: "Sync benchmark metrics", Enabled: true, NextRun: time.Date(2026, 12, 25, 16, 15, 0, 0, loc)},
		// Tomorrow timer -> excluded.
		{ID: "tm4", Spec: "daily 09:00", Text: "Tomorrow check", Enabled: true, NextRun: time.Date(2026, 12, 26, 9, 0, 0, 0, loc)},
		// Disabled timer today -> excluded.
		{ID: "tm5", Spec: "at 2026-12-25 17:00", Text: "Disabled job", Enabled: false, NextRun: time.Date(2026, 12, 25, 17, 0, 0, 0, loc)},
		// Card-linked reminder timer today -> excluded.
		{ID: "tm6", Spec: "in 1h", Text: "Remind decision", For: "e7", Enabled: true, NextRun: time.Date(2026, 12, 25, 15, 30, 0, 0, loc)},
		// Non-main-thread timer today -> excluded.
		{ID: "tm7", Spec: "at 2026-12-25 16:45", Text: "Peer follow-up", Thread: "peer:alice", Enabled: true, NextRun: time.Date(2026, 12, 25, 16, 45, 0, 0, loc)},
	}
	sp.mu.Unlock()
	sp.flush()

	// 1. Today's view (default date = 2026-12-25)
	rec := call(http.MethodGet, "/api/super/today", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/super/today = %d: %s", rec.Code, rec.Body.String())
	}
	var today todayView
	if err := json.Unmarshal(rec.Body.Bytes(), &today); err != nil {
		t.Fatalf("unmarshal todayView: %v", err)
	}
	if today.Date != "2026-12-25" || !today.IsToday {
		t.Fatalf("unexpected date/is_today: %+v", today)
	}
	if today.PrevDate != "2026-12-24" {
		t.Fatalf("prev_date = %q, want 2026-12-24", today.PrevDate)
	}
	if today.NextDate != "" {
		t.Fatalf("next_date on today must be empty, got %q", today.NextDate)
	}

	// Recent: only "Query Planner", unread, fallback summary skips "收到，马上看。" and strips Markdown!
	if len(today.Recent) != 1 {
		t.Fatalf("len(today.Recent) = %d, want 1 (%+v)", len(today.Recent), today.Recent)
	}
	r0 := today.Recent[0]
	if r0.Topic != "Query Planner" || r0.LatestID != "e5" || r0.RootID != "e3" {
		t.Fatalf("unexpected recent item: %+v", r0)
	}
	if !r0.Unread || r0.Status != "unread" {
		t.Fatalf("expected unread status on Query Planner, got unread=%v status=%q", r0.Unread, r0.Status)
	}
	if r0.SummarySource != "fallback" {
		t.Fatalf("summary_source = %q, want fallback", r0.SummarySource)
	}
	if strings.Contains(r0.Summary, "收到") || strings.Contains(r0.Summary, "**") || strings.Contains(r0.Summary, "###") {
		t.Fatalf("fallback summary leaked receipt or markdown noise: %q", r0.Summary)
	}
	if !strings.Contains(r0.Summary, "Composite index") {
		t.Fatalf("fallback summary did not extract substantive sentence: %q", r0.Summary)
	}

	// Done: "Release Audit" (artifact) + "Bench Cleanup" (closed + explicit summary).
	if len(today.Done) != 2 {
		t.Fatalf("len(today.Done) = %d, want 2 (%+v)", len(today.Done), today.Done)
	}
	byTopic := map[string]todayTopicItem{}
	for _, it := range today.Done {
		byTopic[it.Topic] = it
	}
	bc, ok := byTopic["Bench Cleanup"]
	if !ok || !bc.Closed || bc.DoneReason != "closed" {
		t.Fatalf("Bench Cleanup missing or wrong done_reason: %+v", bc)
	}
	if bc.SummarySource != "explicit" || bc.Summary != "Cleaned 14 stale bench fixtures and verified green CI" {
		t.Fatalf("explicit summary not preferred on Bench Cleanup: %+v", bc)
	}
	ra, ok := byTopic["Release Audit"]
	if !ok || ra.DoneReason != "artifact" {
		t.Fatalf("Release Audit missing or wrong done_reason: %+v", ra)
	}
	if len(ra.Artifacts) != 3 {
		t.Fatalf("Release Audit artifacts = %d, want 3 (2 files + 1 doc link): %+v", len(ra.Artifacts), ra.Artifacts)
	}

	// Remaining timers: only tm3 (16:15) and tm2 (18:00), in ascending order.
	if len(today.RemainingTimers) != 2 {
		t.Fatalf("len(remaining_timers) = %d, want 2 (%+v)", len(today.RemainingTimers), today.RemainingTimers)
	}
	if today.RemainingTimers[0].ID != "tm3" || today.RemainingTimers[0].Time != "16:15" {
		t.Fatalf("first remaining timer = %+v, want tm3 at 16:15", today.RemainingTimers[0])
	}
	if today.RemainingTimers[1].ID != "tm2" || today.RemainingTimers[1].Time != "18:00" || strings.Contains(today.RemainingTimers[1].Title, "**") {
		t.Fatalf("second remaining timer = %+v, want tm2 at 18:00 with stripped title", today.RemainingTimers[1])
	}
	if today.Stats.WrappedUp || today.Stats.DoneCount != 2 || today.Stats.ArtifactCount != 3 || today.Stats.RemainingTimerCount != 2 {
		t.Fatalf("expected wrapped_up=false while remaining timers & unread exist; got stats: %+v", today.Stats)
	}

	// 1b. ETag 304 Not Modified on unchanged /api/super/today.
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("GET /api/super/today must emit ETag header")
	}
	req304 := httptest.NewRequest(http.MethodGet, "/api/super/today", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	sp.s.superToday(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("GET /api/super/today with matching ETag = %d, want 304", rec304.Code)
	}

	// 2. Yesterday's view (?date=2026-12-24): next_date present, no remaining timers, no future summary leak!
	recY := call(http.MethodGet, "/api/super/today?date=2026-12-24", nil)
	if recY.Code != http.StatusOK {
		t.Fatalf("GET yesterday = %d: %s", recY.Code, recY.Body.String())
	}
	var yday todayView
	if err := json.Unmarshal(recY.Body.Bytes(), &yday); err != nil {
		t.Fatalf("unmarshal yesterday: %v", err)
	}
	if yday.Date != "2026-12-24" || yday.IsToday || yday.PrevDate != "2026-12-23" || yday.NextDate != "2026-12-25" {
		t.Fatalf("unexpected yesterday nav metadata: %+v", yday)
	}
	if len(yday.RemainingTimers) != 0 {
		t.Fatalf("yesterday must have 0 remaining_timers, got %+v", yday.RemainingTimers)
	}
	if len(yday.Recent) != 1 || yday.Recent[0].Topic != "Legacy Migration" {
		t.Fatalf("unexpected yesterday recent: %+v", yday.Recent)
	}
	if yday.Recent[0].SummarySource != "fallback" || strings.Contains(yday.Recent[0].Summary, "Dec 25") {
		t.Fatalf("today's explicit summary must not leak into yesterday: %+v", yday.Recent[0])
	}
	if !strings.Contains(yday.Recent[0].Summary, "Migration dry-run passed") {
		t.Fatalf("unexpected yesterday fallback summary: %q", yday.Recent[0].Summary)
	}

	// 3. Empty day (?date=2026-12-20): all sections empty non-nil slices, wrapped_up=false.
	recE := call(http.MethodGet, "/api/super/today?date=2026-12-20", nil)
	if recE.Code != http.StatusOK {
		t.Fatalf("GET empty day = %d: %s", recE.Code, recE.Body.String())
	}
	var emptyDay todayView
	if err := json.Unmarshal(recE.Body.Bytes(), &emptyDay); err != nil {
		t.Fatalf("unmarshal empty day: %v", err)
	}
	if len(emptyDay.Recent) != 0 || len(emptyDay.Done) != 0 || len(emptyDay.RemainingTimers) != 0 || emptyDay.Stats.WrappedUp {
		t.Fatalf("expected empty day slices and wrapped_up=false, got %+v", emptyDay)
	}

	// 4. Invalid date format -> 400 Bad Request.
	recBad := call(http.MethodGet, "/api/super/today?date=2026/12/25", nil)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("invalid date status = %d, want 400", recBad.Code)
	}
}

func TestReplyAndTopicUpdateSummaryCLIAndPersistence(t *testing.T) {
	t.Parallel()
	sp, _, call := newPendingTestEnv(t)

	fixedNow := time.Date(2026, 12, 25, 15, 0, 0, 0, time.Local)
	sp.mu.Lock()
	sp.nowFn = func() time.Time { return fixedNow }
	sp.mu.Unlock()

	// 1. CLI parseReply parses --summary cleanly.
	body, warn, err := parseReplyWithWarn([]string{"--topic", "Cache Layer", "--summary", "Hit rate rose to 94% in staging", "Full details in benchmark log."}, strings.NewReader(""), true)
	if err != nil {
		t.Fatalf("parseReplyWithWarn: %v", err)
	}
	if warn != "" {
		t.Fatalf("unexpected warn: %q", warn)
	}
	if body["summary"] != "Hit rate rose to 94% in staging" {
		t.Fatalf("parsed summary = %#v, want explicit string", body["summary"])
	}

	// 2. POST /api/super/reply with summary saves TopicMeta and surfaces in GET /api/super/today.
	rec := call(http.MethodPost, "/api/super/reply", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/super/reply = %d: %s", rec.Code, rec.Body.String())
	}
	var replyResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &replyResp); err != nil {
		t.Fatalf("unmarshal reply resp: %v", err)
	}
	if replyResp["summary"] != "Hit rate rose to 94% in staging" {
		t.Fatalf("reply response summary = %#v", replyResp["summary"])
	}

	recToday := call(http.MethodGet, "/api/super/today", nil)
	var tv todayView
	if err := json.Unmarshal(recToday.Body.Bytes(), &tv); err != nil {
		t.Fatalf("unmarshal today: %v", err)
	}
	if len(tv.Recent) != 1 || tv.Recent[0].Summary != "Hit rate rose to 94% in staging" || tv.Recent[0].SummarySource != "explicit" {
		t.Fatalf("reply --summary not reflected in today view: %+v", tv.Recent)
	}

	// 3. CLI `collie topic update` updates and clears summary via HTTP API.
	apiCaller := func(method, path string, payload any) ([]byte, error) {
		r := call(method, path, payload)
		if r.Code >= 400 {
			return nil, context.DeadlineExceeded
		}
		return r.Body.Bytes(), nil
	}
	var out, errOut bytes.Buffer
	if err := runTopicCLI([]string{"update", "Cache Layer", "--summary", "Promoted cache v2 to 100% traffic"}, apiCaller, &out, &errOut); err != nil {
		t.Fatalf("runTopicCLI update: %v (stderr=%s)", err, errOut.String())
	}
	if !strings.Contains(out.String(), "Promoted cache v2 to 100% traffic") {
		t.Fatalf("unexpected update output: %q", out.String())
	}

	// 4. Close topic with --summary via CLI -> lands in done with updated summary.
	out.Reset()
	if err := runTopicCLI([]string{"close", "Cache Layer", "--summary", "Cache v2 shipped and verified"}, apiCaller, &out, &errOut); err != nil {
		t.Fatalf("runTopicCLI close --summary: %v", err)
	}
	recAfterClose := call(http.MethodGet, "/api/super/today", nil)
	var tvClosed todayView
	if err := json.Unmarshal(recAfterClose.Body.Bytes(), &tvClosed); err != nil {
		t.Fatalf("unmarshal today after close: %v", err)
	}
	if len(tvClosed.Recent) != 0 || len(tvClosed.Done) != 1 {
		t.Fatalf("closed topic should move from recent to done: recent=%+v done=%+v", tvClosed.Recent, tvClosed.Done)
	}
	if tvClosed.Done[0].Summary != "Cache v2 shipped and verified" || !tvClosed.Done[0].Closed {
		t.Fatalf("closed topic summary/state mismatch: %+v", tvClosed.Done[0])
	}

	// 5. Verify SQLite round-trip reload preserves kv.topic_meta cleanly.
	sp.flush()
	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if got := reloaded.TopicMeta["cache layer"].Summary; got != "Cache v2 shipped and verified" {
		t.Fatalf("reloaded TopicMeta summary = %q, want persisted summary", got)
	}

	// 6. Clear summary via `collie topic update <topic> --summary ""`.
	out.Reset()
	if err := runTopicCLI([]string{"update", "Cache Layer", "--summary", ""}, apiCaller, &out, &errOut); err != nil {
		t.Fatalf("runTopicCLI clear summary: %v", err)
	}
	if !strings.Contains(out.String(), "Cleared summary") {
		t.Fatalf("unexpected clear output: %q", out.String())
	}
}

func TestTodayActiveWorkOverridesArtifactDoneAndWrappedUp(t *testing.T) {
	t.Parallel()
	sp, _, call := newPendingTestEnv(t)

	fixedNow := time.Date(2026, 12, 25, 13, 0, 0, 0, time.Local)
	sp.mu.Lock()
	sp.nowFn = func() time.Time { return fixedNow }
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "Live Build", Text: "Run build", At: fixedNow.Add(-20 * time.Minute)},
		&Entry{ID: "e2", Role: "collie", Thread: mainThread, Topic: "Live Build", Re: &Quote{Entry: "e1"}, Text: "Uploaded draft spec [Spec](https://docs.example.com/docs/live-spec).", At: fixedNow.Add(-5 * time.Minute)},
	)
	sp.st.Workers["wk-live"] = &Worker{
		Name: "wk-live", Kind: "claude", Status: "working", Topic: "Live Build", OriginEntry: "e1", CreatedAt: fixedNow.Add(-15 * time.Minute),
	}
	sp.mu.Unlock()

	rec := call(http.MethodGet, "/api/super/today", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/super/today = %d: %s", rec.Code, rec.Body.String())
	}
	var tv todayView
	if err := json.Unmarshal(rec.Body.Bytes(), &tv); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// Active running worker keeps topic in recent (not duplicated into done) and wrapped_up=false.
	if len(tv.Recent) != 1 || tv.Recent[0].Status != "running" || len(tv.Done) != 0 {
		t.Fatalf("active worker topic must stay in recent only: recent=%+v done=%+v", tv.Recent, tv.Done)
	}
	if tv.Stats.WrappedUp || tv.Stats.ActiveWorkerCount != 1 {
		t.Fatalf("wrapped_up must be false while worker active: %+v", tv.Stats)
	}
}

func TestSuperTodayETag304WrappedUpAndUnreadAlignment(t *testing.T) {
	t.Parallel()
	sp, _, call := newPendingTestEnv(t)
	srv := sp.s

	loc := time.Local
	fixedNow := time.Date(2026, 12, 25, 17, 0, 0, 0, loc)
	sp.mu.Lock()
	sp.nowFn = func() time.Time { return fixedNow }
	sp.st.Seq = 20
	sp.st.Entries = append(sp.st.Entries,
		// Topic A: collie replied e2, then user replied e3 -> latestRole == "user", so unread MUST be false.
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "User Replied", Text: "Start", At: fixedNow.Add(-90 * time.Minute)},
		&Entry{ID: "e2", Role: "collie", Thread: mainThread, Topic: "User Replied", Re: &Quote{Entry: "e1"}, Text: "Ready for review.", At: fixedNow.Add(-80 * time.Minute)},
		&Entry{ID: "e3", Role: "user", Thread: mainThread, Topic: "User Replied", Re: &Quote{Entry: "e2"}, Text: "Thanks, checking now.", At: fixedNow.Add(-70 * time.Minute)},
		// Topic B: collie replied e5 -> unread only when hasReadState && idNum(e5) > cursor.
		&Entry{ID: "e4", Role: "user", Thread: mainThread, Topic: "Collie Replied", Text: "Check build", At: fixedNow.Add(-60 * time.Minute)},
		&Entry{ID: "e5", Role: "collie", Thread: mainThread, Topic: "Collie Replied", Re: &Quote{Entry: "e4"}, Text: "Build artifacts uploaded.", At: fixedNow.Add(-50 * time.Minute)},
		// Topic C: closed today -> lands in done.
		&Entry{ID: "e6", Role: "user", Thread: mainThread, Topic: "Done Item", Text: "Ship patch", At: fixedNow.Add(-40 * time.Minute)},
		&Entry{ID: "e7", Role: "collie", Thread: mainThread, Topic: "Done Item", Re: &Quote{Entry: "e6"}, Text: "Patch merged to main.", At: fixedNow.Add(-30 * time.Minute)},
	)
	sp.st.ClosedTopics = map[string]string{"done item": "e7"}
	sp.st.TopicMeta = map[string]TopicMeta{
		"done item": {Summary: "Patch merged", UpdatedAt: fixedNow.Add(-25 * time.Minute).UTC(), ClosedAt: fixedNow.Add(-25 * time.Minute).UTC()},
	}
	// Fresh DB with NO read state: both recent topics must have unread=false -> wrapped_up=true!
	sp.st.LastReadEntryID = ""
	sp.st.TopicReadFloor = ""
	sp.mu.Unlock()

	rec1 := call(http.MethodGet, "/api/super/today", nil)
	if rec1.Code != http.StatusOK {
		t.Fatalf("GET /api/super/today = %d: %s", rec1.Code, rec1.Body.String())
	}
	var tv1 todayView
	if err := json.Unmarshal(rec1.Body.Bytes(), &tv1); err != nil {
		t.Fatal(err)
	}
	for _, r := range tv1.Recent {
		if r.Unread {
			t.Fatalf("without read state (hasReadState=false), topic %q must not be unread: %+v", r.Topic, r)
		}
	}
	if !tv1.Stats.WrappedUp {
		t.Fatalf("expected wrapped_up=true when done>0 and no unread/pending/workers/timers, got %+v", tv1.Stats)
	}

	// Verify real HTTP ETag 304 Not Modified via srv.superToday.
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("missing ETag header on /api/super/today")
	}
	req304 := httptest.NewRequest(http.MethodGet, "/api/super/today", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	srv.superToday(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match status = %d, want 304 Not Modified", rec304.Code)
	}

	// Establish read state at e1: Topic A latestRole=="user" stays unread=false; Topic B latestRole=="collie" becomes unread=true -> wrapped_up=false.
	sp.mu.Lock()
	sp.st.LastReadEntryID = "e1"
	sp.st.TopicReadFloor = "e1"
	sp.mu.Unlock()

	rec2 := call(http.MethodGet, "/api/super/today", nil)
	var tv2 todayView
	if err := json.Unmarshal(rec2.Body.Bytes(), &tv2); err != nil {
		t.Fatal(err)
	}
	recentByTopic := map[string]todayTopicItem{}
	for _, r := range tv2.Recent {
		recentByTopic[r.Topic] = r
	}
	if recentByTopic["User Replied"].Unread {
		t.Fatalf("topic whose latest chat entry is from user must NOT be unread: %+v", recentByTopic["User Replied"])
	}
	if !recentByTopic["Collie Replied"].Unread || recentByTopic["Collie Replied"].Status != "unread" {
		t.Fatalf("topic whose latest chat entry is from collie > readFloor must be unread: %+v", recentByTopic["Collie Replied"])
	}
	if tv2.Stats.WrappedUp {
		t.Fatalf("wrapped_up must be false while an unread topic exists: %+v", tv2.Stats)
	}
}

func TestSuperTodayColdSQLiteAndLegacyClosedDate(t *testing.T) {
	t.Parallel()
	sp, _, call := newPendingTestEnv(t)

	loc := time.Local
	fixedNow := time.Date(2026, 12, 25, 16, 0, 0, 0, loc)
	yday := time.Date(2026, 12, 24, 15, 0, 0, 0, loc)
	sp.mu.Lock()
	sp.nowFn = func() time.Time { return fixedNow }
	sp.st.Seq = 10
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "Cold Legacy", Text: "Old task", At: yday.Add(-10 * time.Minute)},
		&Entry{ID: "e2", Role: "collie", Thread: mainThread, Topic: "Cold Legacy", Re: &Quote{Entry: "e1"}, Text: "Finished cold task yesterday.", At: yday},
		&Entry{ID: "e3", Role: "user", Thread: mainThread, Topic: "Cold Today", Text: "Today cold task", At: fixedNow.Add(-20 * time.Minute)},
		&Entry{ID: "e4", Role: "collie", Thread: mainThread, Topic: "Cold Today", Re: &Quote{Entry: "e3"}, Text: "Completed today cold task.", At: fixedNow.Add(-10 * time.Minute)},
	)
	// Legacy closed topic WITHOUT ClosedAt in TopicMeta: closed watermark e2 belongs to Dec 24.
	sp.st.ClosedTopics = map[string]string{"cold legacy": "e2"}
	sp.changedLocked()
	sp.mu.Unlock()
	sp.flush()

	// Evict all entries from RAM to force cold SQLite read path.
	sp.mu.Lock()
	sp.st.Entries = nil
	sp.mu.Unlock()

	recToday := call(http.MethodGet, "/api/super/today", nil)
	if recToday.Code != http.StatusOK {
		t.Fatalf("GET cold today = %d: %s", recToday.Code, recToday.Body.String())
	}
	var tvToday todayView
	if err := json.Unmarshal(recToday.Body.Bytes(), &tvToday); err != nil {
		t.Fatal(err)
	}
	if len(tvToday.Recent) != 1 || tvToday.Recent[0].Topic != "Cold Today" {
		t.Fatalf("expected Cold Today from cold SQLite, got %+v", tvToday.Recent)
	}

	recY := call(http.MethodGet, "/api/super/today?date=2026-12-24", nil)
	var tvY todayView
	if err := json.Unmarshal(recY.Body.Bytes(), &tvY); err != nil {
		t.Fatal(err)
	}
	if len(tvY.Done) != 1 || tvY.Done[0].Topic != "Cold Legacy" || !tvY.Done[0].Closed {
		t.Fatalf("legacy closed topic without ClosedAt should land in done on closedID's day (Dec 24): done=%+v recent=%+v", tvY.Done, tvY.Recent)
	}
	if tvY.Stats.WrappedUp {
		t.Fatalf("historical day must never report wrapped_up=true: %+v", tvY.Stats)
	}

	// Add a Dec 25 non-chat done event on "Cold Legacy" (does not reopen closedID e2) —
	// legacy topic without ClosedAt must NOT be marked closed on Dec 25 since e2's timestamp is Dec 24.
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e5", Role: "event", Tone: "done", Thread: mainThread, Topic: "Cold Legacy", Text: "Cleanup hook ran", At: fixedNow.Add(-5 * time.Minute)},
	)
	sp.mu.Unlock()
	recToday2 := call(http.MethodGet, "/api/super/today", nil)
	var tvToday2 todayView
	if err := json.Unmarshal(recToday2.Body.Bytes(), &tvToday2); err != nil {
		t.Fatal(err)
	}
	for _, it := range tvToday2.Done {
		if it.Topic == "Cold Legacy" && it.Closed {
			t.Fatalf("legacy topic closed on Dec 24 must not appear closed on Dec 25: %+v", it)
		}
	}
}

func TestSuperTodayUntaggedMultiTurnSummaryAndReopen(t *testing.T) {
	t.Parallel()
	sp, _, call := newPendingTestEnv(t)

	fixedNow := time.Date(2026, 12, 25, 15, 0, 0, 0, time.Local)
	sp.mu.Lock()
	sp.nowFn = func() time.Time { return fixedNow }
	sp.st.Seq = 10
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Text: "Investigate flaky test", At: fixedNow.Add(-40 * time.Minute)},
		&Entry{ID: "e2", Role: "collie", Thread: mainThread, Re: &Quote{Entry: "e1"}, Text: "Reproduced timeout on CI.", At: fixedNow.Add(-35 * time.Minute)},
		&Entry{ID: "e3", Role: "user", Thread: mainThread, Re: &Quote{Entry: "e2"}, Text: "Can we fix the race?", At: fixedNow.Add(-30 * time.Minute)},
	)
	sp.mu.Unlock()

	// Reply to e3 with --summary on untagged multi-turn thread -> must trace back to root e1!
	rec := call(http.MethodPost, "/api/super/reply", map[string]any{
		"re":      "e3",
		"text":    "Replaced wall-clock sleep with channel barrier.",
		"summary": "Eliminated flaky race via channel barrier",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/super/reply = %d: %s", rec.Code, rec.Body.String())
	}
	var rResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rResp); err != nil {
		t.Fatal(err)
	}
	e4ID, _ := rResp["entry"].(string)

	// Non-main-thread untagged reply with --summary must NOT pollute TopicMeta.
	recPeer := call(http.MethodPost, "/api/super/reply", map[string]any{
		"thread":  "sub:worker-aux",
		"text":    "Side-channel note",
		"summary": "Should not pollute main TopicMeta",
	})
	if recPeer.Code != http.StatusOK {
		t.Fatalf("POST side-thread reply = %d: %s", recPeer.Code, recPeer.Body.String())
	}

	sp.mu.Lock()
	if got := sp.st.TopicMeta["e1"].Summary; got != "Eliminated flaky race via channel barrier" {
		sp.mu.Unlock()
		t.Fatalf("TopicMeta[e1].Summary = %q, want traced root summary (meta=%+v)", got, sp.st.TopicMeta)
	}
	if _, wrong := sp.st.TopicMeta["e3"]; wrong {
		sp.mu.Unlock()
		t.Fatalf("TopicMeta must NOT be keyed by mid-chain e3: %+v", sp.st.TopicMeta)
	}
	for k, v := range sp.st.TopicMeta {
		if strings.Contains(v.Summary, "Should not pollute") {
			sp.mu.Unlock()
			t.Fatalf("non-main-thread untagged summary leaked into TopicMeta[%q]=%+v", k, v)
		}
	}
	sp.mu.Unlock()

	// Today view must pick up explicit summary on root e1.
	recT1 := call(http.MethodGet, "/api/super/today", nil)
	var tv1 todayView
	if err := json.Unmarshal(recT1.Body.Bytes(), &tv1); err != nil {
		t.Fatal(err)
	}
	if len(tv1.Recent) != 1 || tv1.Recent[0].RootID != "e1" || tv1.Recent[0].SummarySource != "explicit" || tv1.Recent[0].Summary != "Eliminated flaky race via channel barrier" {
		t.Fatalf("untagged multi-turn explicit summary mismatch: %+v", tv1.Recent)
	}

	// Close untagged thread by rootID e1 (watermark e4ID) -> moves to done.
	sp.mu.Lock()
	sp.st.ClosedTopics = map[string]string{"e1": e4ID}
	m := sp.st.TopicMeta["e1"]
	m.ClosedAt = fixedNow.Add(-15 * time.Minute).UTC()
	sp.st.TopicMeta["e1"] = m
	sp.mu.Unlock()

	recT2 := call(http.MethodGet, "/api/super/today", nil)
	var tv2 todayView
	if err := json.Unmarshal(recT2.Body.Bytes(), &tv2); err != nil {
		t.Fatal(err)
	}
	if len(tv2.Done) != 1 || !tv2.Done[0].Closed || len(tv2.Recent) != 0 {
		t.Fatalf("closed untagged thread must land in done: done=%+v recent=%+v", tv2.Done, tv2.Recent)
	}

	// Newer reply on the untagged thread (re: e4ID) must auto-reopen it (NOT stuck closed:true!).
	sp.mu.Lock()
	e5 := &Entry{ID: sp.st.nextID("e"), Role: "user", Thread: mainThread, Re: &Quote{Entry: e4ID}, Text: "Saw one more edge case", At: fixedNow.Add(-5 * time.Minute)}
	e6 := &Entry{ID: sp.st.nextID("e"), Role: "collie", Thread: mainThread, Re: &Quote{Entry: e5.ID}, Text: "Investigating the second edge case now.", At: fixedNow.Add(-2 * time.Minute)}
	sp.st.Entries = append(sp.st.Entries, e5, e6)
	sp.mu.Unlock()

	recT3 := call(http.MethodGet, "/api/super/today", nil)
	var tv3 todayView
	if err := json.Unmarshal(recT3.Body.Bytes(), &tv3); err != nil {
		t.Fatal(err)
	}
	if len(tv3.Recent) != 1 || tv3.Recent[0].Closed || len(tv3.Done) != 0 {
		t.Fatalf("reopened untagged thread must move back to recent with closed=false: recent=%+v done=%+v", tv3.Recent, tv3.Done)
	}
}

func TestSuperTodayConcurrentTopicMetaWrites(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)

	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n*2)
	for i := 0; i < n; i++ {
		i := i
		topic := "Topic-" + string(rune('A'+i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := sp.UpdateTopicSummary(context.Background(), topic, "Summary for "+topic); err != nil {
				errs <- err
			}
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			altTopic := "ReplyTopic-" + string(rune('A'+i))
			if _, _, _, _, err := sp.postReplyWithRemindAndSummary(mainThread, "Done "+altTopic, "", "", nil, false, nil, SourceMeta{}, false, false, altTopic, "Reply summary "+altTopic, nil, "", "", nil, approvalScope{}); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent TopicMeta write failed: %v", err)
	}
	sp.flush()

	sp.mu.Lock()
	for i := 0; i < n; i++ {
		k1 := cleanTopicMetaKey("Topic-" + string(rune('A'+i)))
		k2 := cleanTopicMetaKey("ReplyTopic-" + string(rune('A'+i)))
		if sp.st.TopicMeta[k1].Summary == "" {
			sp.mu.Unlock()
			t.Fatalf("lost UpdateTopicSummary write for %q in RAM: %+v", k1, sp.st.TopicMeta)
		}
		if sp.st.TopicMeta[k2].Summary == "" {
			sp.mu.Unlock()
			t.Fatalf("lost postReply summary write for %q in RAM: %+v", k2, sp.st.TopicMeta)
		}
	}
	sp.mu.Unlock()

	reloaded, err := loadState(sp.db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	for i := 0; i < n; i++ {
		k1 := cleanTopicMetaKey("Topic-" + string(rune('A'+i)))
		k2 := cleanTopicMetaKey("ReplyTopic-" + string(rune('A'+i)))
		if reloaded.TopicMeta[k1].Summary == "" || reloaded.TopicMeta[k2].Summary == "" {
			t.Fatalf("lost TopicMeta write after SQLite reload for %q/%q", k1, k2)
		}
	}
}

func TestTodayFallbackSummaryAndShortReceiptEdgeCases(t *testing.T) {
	t.Parallel()

	// 1. Angle-bracket math/comparisons must NOT be swallowed by HTML tag stripper.
	if got := extractFirstSentenceSummary("实测 p99 < 20ms，吞吐 > 1000 QPS。", 110); got != "实测 p99 < 20ms，吞吐 > 1000 QPS。" {
		t.Fatalf("comparison operators corrupted: %q", got)
	}
	if got := extractFirstSentenceSummary("<b>Ready</b> and <span class=\"ok\">verified</span>.", 110); got != "Ready and verified." {
		t.Fatalf("HTML tags not stripped cleanly: %q", got)
	}

	// 2. Short receipt filter must NOT swallow real concise outcomes.
	for _, substantive := range []string{"好的，已合并到 main。", "OK, PR merged", "收到，已修复并回归通过", "OK, v0.5.1 tagged"} {
		if isTodayShortReceipt(substantive) {
			t.Fatalf("isTodayShortReceipt falsely skipped substantive outcome %q", substantive)
		}
	}
	for _, receipt := range []string{"收到", "好的", "好的，马上看。", "收到，我来看看", "OK, on it", "Got it, checking"} {
		if !isTodayShortReceipt(receipt) {
			t.Fatalf("isTodayShortReceipt missed pure receipt %q", receipt)
		}
	}

	// 3. Paired italic stripping preserves globs (`*.go`) and multiplication (`2*3*4`, `a * b`).
	if got := extractFirstSentenceSummary("Updated *.go and 2*3*4 with *fast* path.", 110); got != "Updated *.go and 2*3*4 with fast path." {
		t.Fatalf("asterisk handling corrupted globs/math: %q", got)
	}
	if got := extractFirstSentenceSummary("Matched *.go,*.js with a * b.", 110); got != "Matched *.go,*.js with a * b." {
		t.Fatalf("adjacent globs corrupted: %q", got)
	}

	// 4. Relative paths and parenthesized URLs in Markdown links/images.
	if got := extractFirstSentenceSummary("See [Spec](docs/guide_(v2).md) and [Wiki](https://en.wikipedia.org/wiki/Foo_(bar)) now.", 110); got != "See Spec and Wiki now." {
		t.Fatalf("markdown link stripping failed on relative/paren URLs: %q", got)
	}
}

func TestStateBroadcasterDetectsTimerChanges(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	srv := sp.s
	now := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)

	sp.mu.Lock()
	sp.st.Timers = []*Timer{
		{ID: "tm1", Spec: "at 16:00", Text: "First check", Enabled: true, NextRun: now.Add(2 * time.Hour)},
	}
	rev1 := srv.computeSuperUrgentDigestLocked(now)
	stateRev1 := srv.computeSuperStateRevLocked(superExternalSummaries{}, false, "", [16]byte{}, true, "idle", now)

	// Mutating NextRun on the same enabled timer must change both urgent digest & state rev.
	sp.st.Timers[0].NextRun = now.Add(3 * time.Hour)
	rev2 := srv.computeSuperUrgentDigestLocked(now)
	stateRev2 := srv.computeSuperStateRevLocked(superExternalSummaries{}, false, "", [16]byte{}, true, "idle", now)

	// Mutating Text on the same enabled timer must also change both.
	sp.st.Timers[0].Text = "Updated check"
	rev3 := srv.computeSuperUrgentDigestLocked(now)
	stateRev3 := srv.computeSuperStateRevLocked(superExternalSummaries{}, false, "", [16]byte{}, true, "idle", now)

	// Recording a new silent run on a timer or built-in timer must also invalidate the hash.
	end := now
	sp.st.Timers[0].Runs = prependTimerRun(sp.st.Timers[0].Runs, TimerRun{
		FiredAt: now, EndedAt: &end, Status: timerRunStatusSilent, Summary: "check_cmd 静默通过（退出码 0，无输出）",
	})
	rev4 := srv.computeSuperUrgentDigestLocked(now)
	stateRev4 := srv.computeSuperStateRevLocked(superExternalSummaries{}, false, "", [16]byte{}, true, "idle", now)
	if sp.st.BuiltinTimers == nil {
		sp.st.BuiltinTimers = map[string]*Timer{}
	}
	sp.st.BuiltinTimers[routineStaleFollow] = &Timer{
		ID: builtinTimerID(routineStaleFollow), Builtin: true, Kind: routineStaleFollow,
		Runs: []TimerRun{{FiredAt: now, EndedAt: &end, Status: timerRunStatusSkipped}},
	}
	rev5 := srv.computeSuperUrgentDigestLocked(now)
	stateRev5 := srv.computeSuperStateRevLocked(superExternalSummaries{}, false, "", [16]byte{}, true, "idle", now)

	// Updating an older run's status or EntryID (beyond index 0) must also invalidate the hash.
	olderAt := now.Add(-1 * time.Hour)
	sp.st.Timers[0].Runs = []TimerRun{
		{FiredAt: now, EndedAt: &end, Status: timerRunStatusSilent, Summary: "check_cmd 静默通过（退出码 0，无输出）"},
		{FiredAt: olderAt, Status: timerRunStatusRunning},
	}
	rev6 := srv.computeSuperUrgentDigestLocked(now)
	stateRev6 := srv.computeSuperStateRevLocked(superExternalSummaries{}, false, "", [16]byte{}, true, "idle", now)
	sp.st.Timers[0].Runs[1].Status = timerRunStatusReplied
	sp.st.Timers[0].Runs[1].EntryID = "e42"
	rev7 := srv.computeSuperUrgentDigestLocked(now)
	stateRev7 := srv.computeSuperStateRevLocked(superExternalSummaries{}, false, "", [16]byte{}, true, "idle", now)
	sp.mu.Unlock()

	if rev1.timersHash == rev2.timersHash || stateRev1.timersHash == stateRev2.timersHash {
		t.Fatalf("changing enabled timer NextRun must invalidate broadcaster/state timer hash")
	}
	if rev2.timersHash == rev3.timersHash || stateRev2.timersHash == stateRev3.timersHash {
		t.Fatalf("changing enabled timer Text must invalidate broadcaster/state timer hash")
	}
	if rev3.timersHash == rev4.timersHash || stateRev3.timersHash == stateRev4.timersHash {
		t.Fatalf("appending silent TimerRun must invalidate broadcaster/state timer hash")
	}
	if rev4.timersHash == rev5.timersHash || stateRev4.timersHash == stateRev5.timersHash {
		t.Fatalf("appending built-in timer skipped run must invalidate broadcaster/state timer hash")
	}
	if rev6.timersHash == rev7.timersHash || stateRev6.timersHash == stateRev7.timersHash {
		t.Fatalf("settling non-head TimerRun status/EntryID must invalidate broadcaster/state timer hash")
	}
}

func TestTodayGistPleasantriesMarkdownAndFallbackGuard(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "zh_haode", in: "好的，缓存命中率已提升到 94%。", want: "缓存命中率已提升到 94%。"},
		{name: "zh_shoudao", in: "收到，复合游标排序已通过 200 轮竞态压测。", want: "复合游标排序已通过 200 轮竞态压测。"},
		{name: "zh_youtiaoxinde", in: "有条新的：PR #42 已通过全部 CI 检查。", want: "PR #42 已通过全部 CI 检查。"},
		{name: "zh_gangchale", in: "刚查了一下，昨天 3 个遗留告警都已自愈。", want: "昨天 3 个遗留告警都已自愈。"},
		{name: "zh_wolaibangni", in: "我来帮你把数据库连接池泄漏修复好了。", want: "把数据库连接池泄漏修复好了。"},
		{name: "zh_chained", in: "好的，刚查了一下，延迟已回落到 24ms。", want: "延迟已回落到 24ms。"},
		{name: "zh_multiline_lead", in: "收到！\n\n已补齐单测并提交 PR。", want: "已补齐单测并提交 PR。"},
		{name: "zh_label_newline", in: "有条新的：\n发布检查单已更新。", want: "发布检查单已更新。"},
		{name: "en_heads_up", in: "Heads up: staging deploy passed 12/12 checks.", want: "Staging deploy passed 12/12 checks."},
		{name: "en_heads_up_bang", in: "Heads up! API latency spiked to 800ms. Investigating now.", want: "API latency spiked to 800ms."},
		{name: "en_sure", in: "Sure, I updated the cache config.", want: "I updated the cache config."},
		{name: "en_got_it", in: "Got it, composite index cut p99 to 24ms.", want: "Composite index cut p99 to 24ms."},
		{name: "en_preserve_token_case", in: "Sure, p99 latency dropped to 24ms.", want: "p99 latency dropped to 24ms."},
		{name: "en_clause", in: "I've gone ahead and merged PR #42 after CI passed.", want: "Merged PR #42 after CI passed."},
		{name: "md_residual_shells", in: "好的，详见 [Design Doc][ref1] 与 <https://docs.example.com/v2> 的 _fast_ 路径和 snake_case_var。", want: "详见 Design Doc 与 https://docs.example.com/v2 的 fast 路径和 snake_case_var。"},
		// Safe fallback guard: never wipe valid short replies into empty or tiny fragments.
		{name: "guard_zh_short", in: "好的，看", want: "好的，看"},
		{name: "guard_zh_action_short", in: "我来帮你看看", want: "我来帮你看看"},
		{name: "guard_zh_receipt", in: "好的，马上看。", want: "好的，马上看。"},
		{name: "guard_en_short", in: "Sure, ok.", want: "Sure, ok."},
		{name: "guard_zh_only_lead", in: "收到！", want: "收到！"},
		{name: "guard_en_only_lead", in: "Got it.", want: "Got it."},
		// P1-2: Must NEVER truncate hyphenated words, filenames, or Chinese compound hyphens.
		{name: "guard_en_right_click", in: "Right-click the tab to pin it.", want: "Right-click the tab to pin it."},
		{name: "guard_en_update_sh", in: "Update.sh completed with zero errors.", want: "Update.sh completed with zero errors."},
		{name: "guard_en_note_md", in: "Note.md synced to the release branch.", want: "Note.md synced to the release branch."},
		{name: "guard_en_hi_dpi", in: "Hi-DPI icons sharpened for Retina displays.", want: "Hi-DPI icons sharpened for Retina displays."},
		{name: "guard_zh_row_col_hyphen", in: "行-列转置在 10M 矩阵上提速 3 倍。", want: "行-列转置在 10M 矩阵上提速 3 倍。"},
		{name: "guard_zh_filename_dot", in: "行.csv 已导出并校验通过。", want: "行.csv 已导出并校验通过。"},
		// Space-delimited dash / period lead-ins still strip cleanly.
		{name: "en_spaced_dash", in: "Heads up - staging deploy passed 12/12 checks.", want: "Staging deploy passed 12/12 checks."},
		{name: "en_spaced_period", in: "Sure. Staging deploy passed 12/12 checks.", want: "Staging deploy passed 12/12 checks."},
		{name: "zh_spaced_dash", in: "好的 - 缓存命中率已提升到 94%。", want: "缓存命中率已提升到 94%。"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := todayGist(tc.in, todayFallbackMaxRunes); got != tc.want {
				t.Fatalf("todayGist(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestTodayFriendlyErrorMappingAndProseProtection(t *testing.T) {
	t.Parallel()

	errCases := []struct {
		name     string
		raw      string
		wantKind string
	}{
		{name: "rate_limit_429", raw: `API Error: 429 {"error":{"type":"rate_limit_error","message":"Rate limit reached"}}`, wantKind: "rate_limit"},
		{name: "quota_over_429", raw: `API Error: 429 {"error":{"type":"insufficient_quota","message":"You exceeded your current quota"}}`, wantKind: "quota"},
		{name: "quota_exceeded_underscore", raw: `API Error: 429 {"error":{"code":"quota_exceeded","message":"Monthly plan cap hit"}}`, wantKind: "quota"},
		{name: "budget_exhausted", raw: "Error: workspace budget exhausted for this billing cycle", wantKind: "quota"},
		{name: "auth_401", raw: "HTTP 401 Unauthorized: invalid_api_key provided", wantKind: "auth"},
		{name: "auth_403", raw: "status=403 Forbidden: permission_denied", wantKind: "auth"},
		{name: "timeout_deadline", raw: "rpc error: code = DeadlineExceeded desc = context deadline exceeded", wantKind: "timeout"},
		{name: "timeout_504", raw: "upstream 504 Gateway Timeout after 30s", wantKind: "timeout"},
		{name: "network_refused", raw: `Post "https://api.example.com/v1": dial tcp 10.0.0.1:443: connect: connection refused`, wantKind: "network"},
		{name: "network_dns", raw: "Error: lookup api.example.com: no such host", wantKind: "network"},
		{name: "context_length", raw: `{"error":{"code":"context_length_exceeded","message":"maximum context length exceeded"}}`, wantKind: "context_length"},
		{name: "overloaded_529", raw: `API Error: 529 {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, wantKind: "overloaded"},
		{name: "server_502", raw: "HTTP error 502 Bad Gateway from upstream proxy", wantKind: "server_error"},
		{name: "region", raw: "FAILED_PRECONDITION: User location is not supported for the API use.", wantKind: "region"},
		{name: "model_invalid", raw: "API Error: 404 model not found", wantKind: "model_invalid"},
		{name: "raw_panic_stack", raw: "panic: runtime error: invalid memory address\ngoroutine 1 [running]:\nmain.run()", wantKind: "unknown"},
		{name: "raw_json_unknown", raw: `{"error":{"code":999,"message":"unexpected internal glitch"}}`, wantKind: "unknown"},
	}
	for _, tc := range errCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kind, summary := todayFriendlyError(tc.raw)
			if kind != tc.wantKind {
				t.Fatalf("todayFriendlyError(%q) kind = %q, want %q", tc.raw, kind, tc.wantKind)
			}
			if summary == "" || strings.Contains(summary, "{") || strings.Contains(summary, "goroutine") {
				t.Fatalf("todayFriendlyError(%q) returned noisy/empty summary: %q", tc.raw, summary)
			}
		})
	}

	// Strict detector must NOT false-positive on normal engineering prose discussing errors,
	// Chinese prose leads, /login feature notes, or postmortems with fenced JSON/stack blocks.
	for _, prose := range []string{
		"Fixed the 429 rate limit bug in auth middleware and added unit tests.",
		"Reproduced timeout on CI and replaced wall-clock sleep with channel barrier.",
		"已修复 401 鉴权超时问题，回归全绿。",
		"Added retry backoff for 503 service unavailable responses.",
		"已修复 context deadline exceeded 超时重试逻辑。",
		"已修复上下文超限和额度用完的边界误判。",
		"排查了 quota_exceeded 与 429 限流并补齐回归测试。",
		"支持 /login 快捷登录和 OAuth 凭据刷新。",
		"新版客户端新增 /login 与 /logout 交互指令。",
		"### 限流复盘\n排查了昨日偶发 429，示例载荷：\n```json\n{\"error\":{\"type\":\"rate_limit_error\",\"message\":\"Rate limit reached\"}}\n```",
		"修复了空指针崩溃，原堆栈：\n```text\npanic: runtime error: invalid memory address\ngoroutine 1 [running]:\nmain.handle()\n```",
	} {
		if ek, sum := todayFriendlyErrorStrict(prose); ek != "" || sum != "" {
			t.Fatalf("todayFriendlyErrorStrict falsely flagged normal prose %q as (%q, %q)", prose, ek, sum)
		}
	}

	// Pure fenced JSON / stack trace with ZERO prose outside still maps to a friendly error.
	if ek, _ := todayFriendlyErrorStrict("```json\n{\"error\":{\"code\":\"quota_exceeded\",\"message\":\"limit\"}}\n```"); ek != "quota" {
		t.Fatalf("pure fenced quota_exceeded JSON kind = %q, want quota", ek)
	}
	if ek, _ := todayFriendlyErrorStrict("```\npanic: nil pointer\ngoroutine 1 [running]:\nmain.run()\n```"); ek != "unknown" {
		t.Fatalf("pure fenced panic stack kind = %q, want unknown", ek)
	}

	// End-to-end /api/super/today integration: blocked worker error, error event, and recovered topic.
	sp, _, call := newPendingTestEnv(t)
	loc := time.Local
	fixedNow := time.Date(2026, 12, 26, 14, 0, 0, 0, loc)
	sp.mu.Lock()
	sp.nowFn = func() time.Time { return fixedNow }
	sp.st.Seq = 20
	sp.st.Entries = append(sp.st.Entries,
		// Topic 1: live errored worker with raw 429 JSON in LastError.
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "Rate Sync", Text: "Run batch sync", At: fixedNow.Add(-20 * time.Minute)},
		// Topic 2: error event with raw deadline exceeded.
		&Entry{ID: "e2", Role: "user", Thread: mainThread, Topic: "Export Job", Text: "Export CSV", At: fixedNow.Add(-30 * time.Minute)},
		&Entry{ID: "e3", Role: "event", Tone: "error", Thread: mainThread, Topic: "Export Job", Re: &Quote{Entry: "e2"}, Text: "rpc error: code = DeadlineExceeded desc = context deadline exceeded", At: fixedNow.Add(-25 * time.Minute)},
		// Topic 3: earlier error event superseded by healthy Collie reply with opening pleasantry.
		&Entry{ID: "e4", Role: "user", Thread: mainThread, Topic: "Cache Warmup", Text: "Warm cache", At: fixedNow.Add(-45 * time.Minute)},
		&Entry{ID: "e5", Role: "event", Tone: "error", Thread: mainThread, Topic: "Cache Warmup", Re: &Quote{Entry: "e4"}, Text: "API Error: 503 Service Unavailable", At: fixedNow.Add(-40 * time.Minute)},
		&Entry{ID: "e6", Role: "collie", Thread: mainThread, Topic: "Cache Warmup", Re: &Quote{Entry: "e4"}, Text: "好的，刚查了一下，缓存预热已恢复并达到 96% 命中率。", At: fixedNow.Add(-10 * time.Minute)},
	)
	sp.st.Workers["wk-rate"] = &Worker{
		Name: "wk-rate", Kind: "claude", Status: "error", Topic: "Rate Sync", OriginEntry: "e1",
		LastError: `API Error: 429 {"error":{"type":"rate_limit_error","message":"Too many requests"}}`,
		CreatedAt: fixedNow.Add(-18 * time.Minute), ReportAt: fixedNow.Add(-15 * time.Minute),
	}
	sp.mu.Unlock()

	rec := call(http.MethodGet, "/api/super/today", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/super/today = %d: %s", rec.Code, rec.Body.String())
	}
	var tv todayView
	if err := json.Unmarshal(rec.Body.Bytes(), &tv); err != nil {
		t.Fatalf("unmarshal todayView: %v", err)
	}
	byTopic := map[string]todayTopicItem{}
	for _, it := range tv.Recent {
		byTopic[it.Topic] = it
	}
	if rs := byTopic["Rate Sync"]; rs.ErrorKind != "rate_limit" || rs.Status != "attn" || strings.Contains(rs.Summary, "{") {
		t.Fatalf("Rate Sync should map worker 429 JSON to friendly rate_limit: %+v", rs)
	}
	if ej := byTopic["Export Job"]; ej.ErrorKind != "timeout" || ej.Status != "attn" || strings.Contains(ej.Summary, "rpc error") {
		t.Fatalf("Export Job should map deadline exceeded event to friendly timeout: %+v", ej)
	}
	if cw := byTopic["Cache Warmup"]; cw.ErrorKind != "" || cw.Summary != "缓存预热已恢复并达到 96% 命中率。" {
		t.Fatalf("Cache Warmup should recover cleanly with pleasantry stripped: %+v", cw)
	}

	// End-to-end Done + wrapped_up preservation: deliverable postmortem containing fenced JSON/stack
	// and Chinese fix prose ("已修复 context deadline exceeded") must land in Done (NOT attn) and allow wrapped_up=true.
	sp2, _, call2 := newPendingTestEnv(t)
	tmpDir2 := t.TempDir()
	pmFile := filepath.Join(tmpDir2, "postmortem.md")
	if err := os.WriteFile(pmFile, []byte("# Postmortem\nFixed.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp2.mu.Lock()
	sp2.nowFn = func() time.Time { return fixedNow }
	sp2.st.Seq = 10
	sp2.st.Entries = append(sp2.st.Entries,
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "Gateway Fix", Text: "Write postmortem", At: fixedNow.Add(-20 * time.Minute)},
		&Entry{
			ID: "e2", Role: "collie", Thread: mainThread, Topic: "Gateway Fix", Re: &Quote{Entry: "e1"},
			Text:  "已修复 context deadline exceeded 与上下文超限问题，复盘附件已落盘。\n```json\n{\"error\":{\"type\":\"rate_limit_error\",\"message\":\"Rate limit reached\"}}\n```",
			Files: []string{pmFile}, At: fixedNow.Add(-10 * time.Minute),
		},
	)
	sp2.mu.Unlock()

	rec2 := call2(http.MethodGet, "/api/super/today", nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /api/super/today (postmortem) = %d: %s", rec2.Code, rec2.Body.String())
	}
	var tv2 todayView
	if err := json.Unmarshal(rec2.Body.Bytes(), &tv2); err != nil {
		t.Fatalf("unmarshal postmortem todayView: %v", err)
	}
	if len(tv2.Done) != 1 || len(tv2.Recent) != 0 {
		t.Fatalf("postmortem deliverable must stay in Done (not forced to Recent attn): done=%+v recent=%+v", tv2.Done, tv2.Recent)
	}
	if tv2.Done[0].ErrorKind != "" || !strings.Contains(tv2.Done[0].Summary, "已修复 context deadline exceeded") {
		t.Fatalf("postmortem summary corrupted or misclassified as error: %+v", tv2.Done[0])
	}
	if !tv2.Stats.WrappedUp {
		t.Fatalf("postmortem deliverable must preserve wrapped_up=true: %+v", tv2.Stats)
	}
}

func TestSuperTodayQuietBucketAggregationAndDateBoundaries(t *testing.T) {
	t.Parallel()
	sp, _, call := newPendingTestEnv(t)

	loc := time.Local
	fixedNow := time.Date(2026, 12, 26, 15, 0, 0, 0, loc)
	ydayLate := time.Date(2026, 12, 25, 23, 55, 0, 0, loc)
	today08 := time.Date(2026, 12, 26, 8, 30, 0, 0, loc)
	today09 := time.Date(2026, 12, 26, 9, 0, 0, 0, loc)
	today11 := time.Date(2026, 12, 26, 11, 15, 0, 0, loc)
	today13 := time.Date(2026, 12, 26, 13, 40, 0, 0, loc)
	endOf := func(ts time.Time) *time.Time { x := ts.Add(2 * time.Second); return &x }

	sp.mu.Lock()
	sp.nowFn = func() time.Time { return fixedNow }
	sp.st.Seq = 10
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "Ship v0.5.2", Text: "Tag release", At: today09},
		&Entry{ID: "e2", Role: "collie", Thread: mainThread, Topic: "Ship v0.5.2", Re: &Quote{Entry: "e1"}, Text: "Tagged and verified.", At: today09.Add(10 * time.Minute)},
	)
	sp.st.ClosedTopics = map[string]string{"ship v0.5.2": "e2"}
	sp.st.TopicMeta = map[string]TopicMeta{
		"ship v0.5.2": {Summary: "Tagged v0.5.2 release", UpdatedAt: today09.Add(15 * time.Minute).UTC(), ClosedAt: today09.Add(15 * time.Minute).UTC()},
	}
	sp.st.Timers = []*Timer{
		{
			ID: "tm-check", Spec: "every 2h", Text: "好的，检查 **依赖漂移** 状态", Enabled: true,
			NextRun: fixedNow.Add(24 * time.Hour), // tomorrow so remaining_timers stays 0
			Runs: []TimerRun{
				{FiredAt: today13, EndedAt: endOf(today13), Status: timerRunStatusSilent, Summary: "check_cmd 静默通过（退出码 0，无输出）"},
				{FiredAt: today11, EndedAt: endOf(today11), Status: timerRunStatusReplied, EntryID: "e2", Summary: "Reported drift"},
				{FiredAt: ydayLate, EndedAt: endOf(ydayLate), Status: timerRunStatusSilent, Summary: "check_cmd 静默通过（退出码 0，无输出）"},
			},
		},
		{
			ID: "tm-silent-noop", Spec: "daily 11:15", Text: "Service health probe", Enabled: false,
			Runs: []TimerRun{
				{FiredAt: today11, EndedAt: endOf(today11), Status: timerRunStatusSilent},
				// Custom skipped (canceled worker) must NOT enter quiet bucket.
				{FiredAt: today11.Add(-5 * time.Minute), EndedAt: endOf(today11), Status: timerRunStatusSkipped, Summary: "queued message canceled"},
			},
		},
		{
			// Card-linked reminder timer -> must NOT enter quiet bucket.
			ID: "tm-card", Spec: "in 1h", Text: "Remind card", For: "e2", Enabled: false,
			Runs: []TimerRun{{FiredAt: today11, EndedAt: endOf(today11), Status: timerRunStatusSilent, Summary: "linked card closed"}},
		},
		{
			// Non-main-thread timer -> must NOT enter quiet bucket.
			ID: "tm-peer", Spec: "every 1h", Text: "Peer probe", Thread: "peer:alice", Enabled: true,
			Runs: []TimerRun{{FiredAt: today11, EndedAt: endOf(today11), Status: timerRunStatusSilent}},
		},
	}
	sp.st.BuiltinTimers = map[string]*Timer{
		routineStaleFollow: {
			ID: builtinTimerID(routineStaleFollow), Builtin: true, Kind: routineStaleFollow,
			Runs: []TimerRun{{FiredAt: today09, EndedAt: endOf(today09), Status: timerRunStatusSkipped}},
		},
		routineDream: {
			ID: builtinTimerID(routineDream), Builtin: true, Kind: routineDream,
			Runs: []TimerRun{{FiredAt: today08, EndedAt: endOf(today08), Status: timerRunStatusSkipped}},
		},
		// Legacy migrated builtin timer (empty Runs, LastDate + LastOutcome == "skipped").
		routineMorningBrief: {
			ID: builtinTimerID(routineMorningBrief), Builtin: true, Kind: routineMorningBrief,
			LastDate: "2026-12-26", LastOutcome: "skipped", LastRun: &today09,
		},
	}
	sp.mu.Unlock()

	// 1. Today (2026-12-26): 5 quiet items sorted newest-first, zero noise/non-main/replied/yesterday leakage.
	rec := call(http.MethodGet, "/api/super/today", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/super/today = %d: %s", rec.Code, rec.Body.String())
	}
	var tv todayView
	if err := json.Unmarshal(rec.Body.Bytes(), &tv); err != nil {
		t.Fatalf("unmarshal todayView: %v", err)
	}
	if len(tv.Quiet) != 5 || tv.Stats.QuietCount != 5 {
		t.Fatalf("today quiet count = %d (stats=%d), want 5: %+v", len(tv.Quiet), tv.Stats.QuietCount, tv.Quiet)
	}
	if tv.Quiet[0].ID != "tm-check" || tv.Quiet[0].Time != "13:40" || tv.Quiet[0].ReasonKind != "check_cmd" || tv.Quiet[0].Title != "检查 依赖漂移 状态" {
		t.Fatalf("first quiet item mismatch: %+v", tv.Quiet[0])
	}
	if tv.Quiet[1].ID != "tm-silent-noop" || tv.Quiet[1].Time != "11:15" || tv.Quiet[1].ReasonKind != "silent_run" {
		t.Fatalf("second quiet item mismatch: %+v", tv.Quiet[1])
	}
	// Builtin items at 09:00 and 08:30.
	if tv.Quiet[4].Kind != routineDream || tv.Quiet[4].ReasonKind != "dream_skipped" || tv.Quiet[4].Time != "08:30" {
		t.Fatalf("oldest quiet item should be dream_skipped at 08:30: %+v", tv.Quiet[4])
	}
	// Quiet runs must NOT prevent wrapped_up=true when day is otherwise wrapped up.
	if !tv.Stats.WrappedUp {
		t.Fatalf("quiet runs must not block wrapped_up=true: %+v", tv.Stats)
	}

	// 2. Yesterday (2026-12-25): ONLY the 23:55 silent run from Dec 25 appears.
	recY := call(http.MethodGet, "/api/super/today?date=2026-12-25", nil)
	if recY.Code != http.StatusOK {
		t.Fatalf("GET yesterday = %d: %s", recY.Code, recY.Body.String())
	}
	var tvY todayView
	if err := json.Unmarshal(recY.Body.Bytes(), &tvY); err != nil {
		t.Fatalf("unmarshal yesterday: %v", err)
	}
	if len(tvY.Quiet) != 1 || tvY.Stats.QuietCount != 1 || tvY.Quiet[0].ID != "tm-check" || tvY.Quiet[0].Time != "23:55" {
		t.Fatalf("yesterday quiet date boundary mismatch: %+v", tvY.Quiet)
	}

	// 3. Earlier day (2026-12-20): empty non-nil quiet slice.
	recE := call(http.MethodGet, "/api/super/today?date=2026-12-20", nil)
	var tvE todayView
	if err := json.Unmarshal(recE.Body.Bytes(), &tvE); err != nil {
		t.Fatalf("unmarshal empty day: %v", err)
	}
	if tvE.Quiet == nil || len(tvE.Quiet) != 0 || tvE.Stats.QuietCount != 0 {
		t.Fatalf("empty day quiet must be empty non-nil slice: %+v", tvE.Quiet)
	}
}

func TestTodayViewStandalonePeerEventMovesToQuiet(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	loc := time.Local
	now := time.Date(2026, 12, 26, 15, 30, 0, 0, loc)
	dayStart := time.Date(2026, 12, 26, 0, 0, 0, 0, loc)
	sp.mu.Lock()
	sp.nowFn = func() time.Time { return now }
	sp.st.Entries = append(sp.st.Entries,
		&Entry{
			ID:     "e901",
			Role:   "event",
			Tone:   "done",
			Thread: mainThread,
			Text:   "已发协查给 Bob 的 Collie（免确认直发）：核实任务进度",
			At:     now.Add(-10 * time.Minute),
		},
		&Entry{
			ID:     "e902",
			Role:   "event",
			Tone:   "error",
			Thread: mainThread,
			Text:   "Background check failed: permission denied",
			At:     now.Add(-9 * time.Minute),
		},
		&Entry{
			ID:     "e903",
			Role:   "event",
			Tone:   "blocked",
			Thread: mainThread,
			Text:   "Waiting for approval before continuing",
			At:     now.Add(-8 * time.Minute),
		},
		&Entry{
			ID:     "e904",
			Role:   "event",
			Tone:   "done",
			Topic:  "Release Prep",
			Thread: mainThread,
			Text:   "Build check completed",
			At:     now.Add(-7 * time.Minute),
		},
		&Entry{
			ID:     "e905",
			Role:   "user",
			Thread: mainThread,
			Text:   "Quick status check",
			At:     now.Add(-6 * time.Minute),
		},
		&Entry{
			ID:     "e906",
			Role:   "collie",
			Thread: mainThread,
			Re:     &Quote{Entry: "e905"},
			Text:   "Everything is green.",
			At:     now.Add(-5 * time.Minute),
		},
	)
	sp.mu.Unlock()

	tv := sp.s.buildTodayView(context.Background(), now, dayStart, dayStart, "2026-12-26")

	recentByLatest := map[string]todayTopicItem{}
	for _, it := range tv.Recent {
		recentByLatest[it.LatestID] = it
	}
	quietByID := map[string]todayQuietItem{}
	for _, q := range tv.Quiet {
		quietByID[q.ID] = q
	}

	// Pure untagged done/peer receipt event moves to Quiet, NOT Recent.
	if _, inRecent := recentByLatest["e901"]; inRecent {
		t.Fatalf("pure untagged done/peer event e901 must NOT stay in Recent: %+v", tv.Recent)
	}
	if _, inQuiet := quietByID["e901"]; !inQuiet {
		t.Fatalf("expected pure untagged done/peer event e901 in Quiet, got %+v", tv.Quiet)
	}

	// Error and blocked pure untagged events MUST stay in Recent (with RootID cleared).
	for _, id := range []string{"e902", "e903"} {
		it, ok := recentByLatest[id]
		if !ok {
			t.Fatalf("alert event %s must stay in Recent, got %+v", id, tv.Recent)
		}
		if it.RootID != "" {
			t.Fatalf("standalone alert event %s must clear RootID, got %q", id, it.RootID)
		}
	}

	// Named topic event and untagged user/collie conversation MUST stay in Recent.
	if _, ok := recentByLatest["e904"]; !ok {
		t.Fatalf("named topic event e904 must stay in Recent, got %+v", tv.Recent)
	}
	if _, ok := recentByLatest["e906"]; !ok {
		t.Fatalf("untagged user/collie thread e906 must stay in Recent, got %+v", tv.Recent)
	}
}

func TestTodayViewRouterCLIAuthErrorRecovery(t *testing.T) {
	t.Parallel()
	loc := time.Local
	now := time.Date(2026, 12, 28, 19, 30, 0, 0, loc)
	dayStart := time.Date(2026, 12, 28, 0, 0, 0, 0, loc)

	t.Run("unresolved_auth_error_stays_attn", func(t *testing.T) {
		t.Parallel()
		sp, _, _ := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.nowFn = func() time.Time { return now }
		sp.routerErr = newCLIAuthRouterError("antigravity", "not logged in")
		sp.st.Entries = append(sp.st.Entries,
			&Entry{
				ID:     "e1",
				Role:   "event",
				Ref:    routerName,
				Tone:   "info",
				Thread: mainThread,
				Text:   "Collie 已唤醒（antigravity）",
				At:     now.Add(-20 * time.Minute),
			},
			&Entry{
				ID:     "e2",
				Role:   "event",
				Ref:    routerName,
				Tone:   "error",
				Thread: mainThread,
				Text:   formatRouterCLIAuthNotice("antigravity"),
				At:     now.Add(-19 * time.Minute),
			},
			// Same-engine retry wake-up without a normal reply must NOT prematurely clear attn.
			&Entry{
				ID:     "e3",
				Role:   "event",
				Ref:    routerName,
				Tone:   "info",
				Thread: mainThread,
				Text:   "Collie 已唤醒（antigravity）",
				At:     now.Add(-18 * time.Minute),
			},
			// Error-toned Collie reply must NOT clear attn either.
			&Entry{
				ID:     "e4",
				Role:   "collie",
				Tone:   "error",
				Thread: mainThread,
				Topic:  "Debug",
				Text:   "HTTP 401 Unauthorized: token expired",
				At:     now.Add(-17 * time.Minute),
			},
		)
		sp.mu.Unlock()

		tv := sp.s.buildTodayView(context.Background(), now, dayStart, dayStart, "2026-12-28")
		var found *todayTopicItem
		for i := range tv.Recent {
			if tv.Recent[i].LatestID == "e2" {
				found = &tv.Recent[i]
				break
			}
		}
		if found == nil {
			t.Fatalf("unresolved router CLI auth error e2 must stay in Recent: recent=%+v quiet=%+v", tv.Recent, tv.Quiet)
		}
		if found.Status != "attn" || found.ErrorKind != "auth" {
			t.Fatalf("unresolved router CLI auth error e2 = %+v, want status=attn error_kind=auth", *found)
		}
	})

	t.Run("recovered_by_collie_reply_and_engine_switch", func(t *testing.T) {
		t.Parallel()
		sp, _, _ := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.nowFn = func() time.Time { return now }
		sp.st.Entries = append(sp.st.Entries,
			// 14:38 Codex CLI auth error -> recovered by switching to codex-devinfra + Collie reply.
			&Entry{
				ID:     "e4",
				Role:   "event",
				Ref:    routerName,
				Tone:   "error",
				Thread: mainThread,
				Text:   formatRouterCLIAuthNotice("codex"),
				At:     time.Date(2026, 12, 28, 14, 38, 0, 0, loc),
			},
			&Entry{
				ID:     "e6",
				Role:   "event",
				Ref:    routerName,
				Tone:   "info",
				Thread: mainThread,
				Text:   "Collie 已唤醒（codex-devinfra）",
				At:     time.Date(2026, 12, 28, 14, 43, 0, 0, loc),
			},
			// 18:52 Antigravity CLI auth error -> recovered by subsequent normal Collie reply.
			&Entry{
				ID:     "e552",
				Role:   "event",
				Ref:    routerName,
				Tone:   "error",
				Thread: mainThread,
				Text:   formatRouterCLIAuthNotice("antigravity"),
				At:     time.Date(2026, 12, 28, 18, 52, 0, 0, loc),
			},
			&Entry{
				ID:     "e553",
				Role:   "user",
				Thread: mainThread,
				Text:   "我已登录，重试",
				At:     time.Date(2026, 12, 28, 18, 53, 0, 0, loc),
			},
			&Entry{
				ID:     "e561",
				Role:   "collie",
				Thread: mainThread,
				Re:     &Quote{Entry: "e553"},
				Text:   "已恢复正常，当前已切换到 Antigravity 引擎。",
				At:     time.Date(2026, 12, 28, 18, 56, 0, 0, loc),
			},
		)
		sp.mu.Unlock()

		tv := sp.s.buildTodayView(context.Background(), now, dayStart, dayStart, "2026-12-28")
		for _, it := range tv.Recent {
			if it.LatestID == "e4" || it.LatestID == "e552" {
				t.Fatalf("recovered router auth error %s must NOT stay in Recent/attn: %+v", it.LatestID, it)
			}
			if it.Status == "attn" {
				t.Fatalf("unexpected attn item after recovery: %+v", it)
			}
		}
		quietByID := map[string]todayQuietItem{}
		for _, q := range tv.Quiet {
			quietByID[q.ID] = q
		}
		for _, id := range []string{"e4", "e552"} {
			q, ok := quietByID[id]
			if !ok {
				t.Fatalf("expected recovered auth error %s to archive into Quiet, got %+v", id, tv.Quiet)
			}
			if q.ReasonKind != "recovered" || q.Reason != "" {
				t.Fatalf("recovered auth error %s quiet reason_kind=%q reason=%q, want reason_kind=recovered reason=\"\"", id, q.ReasonKind, q.Reason)
			}
		}
	})

	t.Run("engine_switch_alone_resolves_old_error_while_new_unresolved_stays_attn", func(t *testing.T) {
		t.Parallel()
		sp, _, _ := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.nowFn = func() time.Time { return now }
		sp.routerErr = newCLIAuthRouterError("antigravity", "not logged in")
		sp.st.Entries = append(sp.st.Entries,
			&Entry{
				ID:     "e10",
				Role:   "event",
				Ref:    routerName,
				Tone:   "error",
				Thread: mainThread,
				Text:   formatRouterCLIAuthNotice("codex"),
				At:     now.Add(-30 * time.Minute),
			},
			&Entry{
				ID:     "e11",
				Role:   "event",
				Ref:    routerName,
				Tone:   "info",
				Thread: mainThread,
				Text:   "Collie 已唤醒（antigravity）",
				At:     now.Add(-20 * time.Minute),
			},
			&Entry{
				ID:     "e12",
				Role:   "event",
				Ref:    routerName,
				Tone:   "error",
				Thread: mainThread,
				Text:   formatRouterCLIAuthNotice("antigravity"),
				At:     now.Add(-19 * time.Minute),
			},
		)
		sp.mu.Unlock()

		tv := sp.s.buildTodayView(context.Background(), now, dayStart, dayStart, "2026-12-28")
		recentByLatest := map[string]todayTopicItem{}
		for _, it := range tv.Recent {
			recentByLatest[it.LatestID] = it
		}
		if _, ok := recentByLatest["e10"]; ok {
			t.Fatalf("older codex auth error e10 superseded by engine switch must NOT stay in Recent: %+v", recentByLatest["e10"])
		}
		e12, ok := recentByLatest["e12"]
		if !ok || e12.Status != "attn" || e12.ErrorKind != "auth" {
			t.Fatalf("newer unresolved antigravity auth error e12 must stay in Recent as attn/auth, got %+v", tv.Recent)
		}
	})

	t.Run("active_deduped_router_auth_error_stays_attn_after_earlier_reply", func(t *testing.T) {
		t.Parallel()
		sp, _, _ := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.nowFn = func() time.Time { return now }
		// Simulates: auth notice -> normal reply -> repeated auth error (deduped in
		// chat:main, so no second event entry was emitted, but live sp.routerErr is set).
		sp.routerErr = newCLIAuthRouterError("antigravity", "token expired again")
		sp.st.Entries = append(sp.st.Entries,
			&Entry{
				ID:     "e20",
				Role:   "event",
				Ref:    routerName,
				Tone:   "error",
				Thread: mainThread,
				Text:   formatRouterCLIAuthNotice("antigravity"),
				At:     now.Add(-8 * time.Minute),
			},
			&Entry{
				ID:     "e21",
				Role:   "collie",
				Thread: mainThread,
				Text:   "短暂恢复后的一次正常回复。",
				At:     now.Add(-5 * time.Minute),
			},
		)
		sp.mu.Unlock()

		tv := sp.s.buildTodayView(context.Background(), now, dayStart, dayStart, "2026-12-28")
		var found *todayTopicItem
		for i := range tv.Recent {
			if tv.Recent[i].LatestID == "e20" {
				found = &tv.Recent[i]
				break
			}
		}
		if found == nil || found.Status != "attn" || found.ErrorKind != "auth" {
			t.Fatalf("deduped active auth error e20 must stay in Recent as attn/auth, got recent=%+v quiet=%+v", tv.Recent, tv.Quiet)
		}
	})

	t.Run("non_auth_router_error_not_archived_and_alias_normalization", func(t *testing.T) {
		t.Parallel()
		// Verify canonical alias normalization between agy/antigravity and cursor/cursor-agent.
		if !isSameRouterAuthEngine(formatRouterCLIAuthNotice("antigravity"), "agy") {
			t.Fatalf("expected antigravity auth notice to match wake kind agy")
		}
		if !isSameRouterAuthEngine("底层 CLI（antigravity）未登录", "agy") {
			t.Fatalf("expected CLI(antigravity) notice to match wake kind agy")
		}
		if !isSameRouterAuthEngine(formatRouterCLIAuthNotice("cursor"), "cursor-agent") {
			t.Fatalf("expected cursor auth notice to match wake kind cursor-agent")
		}

		// Non-auth standalone router error (no CLI auth bin / errorKind != "auth")
		// must NOT be archived by this CLI-auth recovery rule.
		sp, _, _ := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.nowFn = func() time.Time { return now }
		sp.st.Entries = append(sp.st.Entries,
			&Entry{
				ID:     "e30",
				Role:   "event",
				Ref:    routerName,
				Tone:   "error",
				Thread: mainThread,
				Text:   "HTTP 503 Service Unavailable: upstream timeout",
				At:     now.Add(-15 * time.Minute),
			},
			&Entry{
				ID:     "e31",
				Role:   "collie",
				Thread: mainThread,
				Text:   "后续正常回复。",
				At:     now.Add(-10 * time.Minute),
			},
		)
		sp.mu.Unlock()

		tv := sp.s.buildTodayView(context.Background(), now, dayStart, dayStart, "2026-12-28")
		var found *todayTopicItem
		for i := range tv.Recent {
			if tv.Recent[i].LatestID == "e30" {
				found = &tv.Recent[i]
				break
			}
		}
		if found == nil || found.Status != "attn" {
			t.Fatalf("non-auth standalone router error e30 must stay in Recent/attn, got recent=%+v quiet=%+v", tv.Recent, tv.Quiet)
		}
	})
}

func TestSuperTodayUntaggedUnreadCursorAlignment(t *testing.T) {
	t.Parallel()
	loc := time.Local
	fixedNow := time.Date(2026, 12, 28, 20, 30, 0, 0, loc)

	t.Run("untagged_reply_to_event_uses_chat_root_and_clears_unread", func(t *testing.T) {
		t.Parallel()
		sp, _, call := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.nowFn = func() time.Time { return fixedNow }
		sp.st.Seq = 20
		sp.st.LastReadEntryID = "e1"
		sp.st.TopicReadFloor = "e1"
		sp.st.Entries = append(sp.st.Entries,
			&Entry{ID: "e1", Role: "user", Thread: mainThread, Text: "Baseline message", At: fixedNow.Add(-2 * time.Hour)},
			&Entry{ID: "e2", Role: "event", Ref: "peer:demo:check", Tone: "info", Thread: mainThread, Text: "Peer assistant sent notice: verify build task", At: fixedNow.Add(-20 * time.Minute)},
			&Entry{ID: "e3", Role: "event", Ref: "peer:demo:check", Tone: "done", Thread: mainThread, Text: "Peer notice handled", At: fixedNow.Add(-19 * time.Minute)},
			&Entry{ID: "e4", Role: "collie", Ref: "peer:demo:check", Re: &Quote{Entry: "e2", Who: "Peer assistant", Text: "verify build task"}, Thread: mainThread, Text: "Completed read-only build check and replied.", At: fixedNow.Add(-19 * time.Minute)},
		)
		sp.changedLocked()
		sp.mu.Unlock()
		sp.flush()

		// resolveTodayEntryRoot must stop at chat entry e4 (never walk into event e2).
		sp.mu.Lock()
		if got := resolveTodayEntryRoot(sp.findEntryLocked("e4"), sp.findEntryLocked); got != "e4" {
			sp.mu.Unlock()
			t.Fatalf("resolveTodayEntryRoot(e4) = %q, want e4", got)
		}
		sp.mu.Unlock()

		// 1) Today view emits canonical root_id="e4" matching /api/super/topics/view, unread=true,
		//    and keeps the triggering event gist as title.
		recToday1 := call(http.MethodGet, "/api/super/today", nil)
		if recToday1.Code != http.StatusOK {
			t.Fatalf("GET /api/super/today = %d: %s", recToday1.Code, recToday1.Body.String())
		}
		var tv1 todayView
		if err := json.Unmarshal(recToday1.Body.Bytes(), &tv1); err != nil {
			t.Fatal(err)
		}
		var item *todayTopicItem
		for i := range tv1.Recent {
			if tv1.Recent[i].LatestID == "e4" {
				item = &tv1.Recent[i]
				break
			}
		}
		if item == nil {
			t.Fatalf("expected e4 in Today Recent, got %+v", tv1.Recent)
		}
		if item.RootID != "e4" {
			t.Fatalf("Today item root_id = %q, want e4 (must not use event id e2)", item.RootID)
		}
		if !item.Unread || item.Status != "unread" {
			t.Fatalf("expected e4 unread before click, got unread=%v status=%q", item.Unread, item.Status)
		}
		if !strings.Contains(item.Title, "Peer assistant sent notice") {
			t.Fatalf("expected triggering event gist in title, got %q", item.Title)
		}

		// 2) /api/super/topics/view?entry=e4 agrees on root_id="e4".
		recView := call(http.MethodGet, "/api/super/topics/view?entry=e4", nil)
		if recView.Code != http.StatusOK {
			t.Fatalf("GET /api/super/topics/view?entry=e4 = %d: %s", recView.Code, recView.Body.String())
		}
		var page topicPage
		if err := json.Unmarshal(recView.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if page.Topic.RootID != item.RootID {
			t.Fatalf("topics/view root_id %q != Today root_id %q", page.Topic.RootID, item.RootID)
		}

		// 3) Frontend markTopicRead posts topic_keys:[page.Topic.RootID] -> Today unread clears!
		recRead := call(http.MethodPost, "/api/chat/read", map[string]any{
			"entry_id":   "e4",
			"topic_keys": []string{page.Topic.RootID},
		})
		if recRead.Code != http.StatusOK {
			t.Fatalf("POST /api/chat/read = %d: %s", recRead.Code, recRead.Body.String())
		}

		recToday2 := call(http.MethodGet, "/api/super/today", nil)
		var tv2 todayView
		if err := json.Unmarshal(recToday2.Body.Bytes(), &tv2); err != nil {
			t.Fatal(err)
		}
		var itemAfter *todayTopicItem
		for i := range tv2.Recent {
			if tv2.Recent[i].LatestID == "e4" {
				itemAfter = &tv2.Recent[i]
				break
			}
		}
		if itemAfter == nil || itemAfter.Unread || itemAfter.Status != "active" {
			t.Fatalf("expected e4 to clear unread after POST /api/chat/read, got %+v", itemAfter)
		}
	})

	t.Run("untagged_branch_with_tagged_sibling_merges_into_topic_and_clears_unread", func(t *testing.T) {
		t.Parallel()
		sp, _, call := newPendingTestEnv(t)
		yday := fixedNow.AddDate(0, 0, -1)
		sp.mu.Lock()
		sp.nowFn = func() time.Time { return fixedNow }
		sp.st.Seq = 30
		sp.st.LastReadEntryID = "e2"
		sp.st.TopicReadFloor = "e2"
		// Simulate stale untagged root cursor older than untagged branch reply e14.
		sp.st.TopicReadCursors = map[string]string{
			"e10": "e13",
		}
		sp.st.Entries = append(sp.st.Entries,
			&Entry{ID: "e1", Role: "user", Thread: mainThread, Topic: "Cache Tuning", Text: "Start cache tuning", At: yday},
			&Entry{ID: "e2", Role: "collie", Thread: mainThread, Topic: "Cache Tuning", Re: &Quote{Entry: "e1"}, Text: "Initial cache baseline collected.", At: yday.Add(time.Minute)},
			// Today untagged chain with one untagged branch (e12->e14) and one tagged sibling (e13->e15).
			&Entry{ID: "e10", Role: "user", Thread: mainThread, Text: "Can we draw an architecture diagram?", At: fixedNow.Add(-4 * time.Hour)},
			&Entry{ID: "e11", Role: "collie", Thread: mainThread, Re: &Quote{Entry: "e10"}, Text: "Sure, here is an SVG prototype.", At: fixedNow.Add(-3*time.Hour - 55*time.Minute)},
			&Entry{ID: "e12", Role: "user", Thread: mainThread, Re: &Quote{Entry: "e11"}, Text: "Attachment: sample.png — does this layout look right?", At: fixedNow.Add(-3 * time.Hour)},
			&Entry{ID: "e13", Role: "user", Thread: mainThread, Topic: "Cache Tuning", Re: &Quote{Entry: "e11"}, Text: "Track follow-up adjustments under Cache Tuning.", At: fixedNow.Add(-2*time.Hour - 59*time.Minute)},
			&Entry{ID: "e14", Role: "collie", Thread: mainThread, Re: &Quote{Entry: "e12"}, Text: "Not quite expected; responsive sizing is needed.", At: fixedNow.Add(-2*time.Hour - 58*time.Minute)},
			&Entry{ID: "e15", Role: "collie", Thread: mainThread, Topic: "Cache Tuning", Re: &Quote{Entry: "e13"}, Text: "Updated cache layout and sizing notes.", At: fixedNow.Add(-2*time.Hour - 50*time.Minute)},
		)
		sp.changedLocked()
		sp.mu.Unlock()
		sp.flush()

		// Before marking Cache Tuning read: there must be ONLY 1 row (Cache Tuning, unread=true),
		// NEVER a second phantom untagged row for e10/e14!
		rec1 := call(http.MethodGet, "/api/super/today", nil)
		var tv1 todayView
		if err := json.Unmarshal(rec1.Body.Bytes(), &tv1); err != nil {
			t.Fatal(err)
		}
		if len(tv1.Recent) != 1 || tv1.Recent[0].Topic != "Cache Tuning" || !tv1.Recent[0].Unread {
			t.Fatalf("expected single unread Cache Tuning row (no phantom untagged e10/e14 row), got %+v", tv1.Recent)
		}

		// Opening e14 via /api/super/topics/view resolves to Cache Tuning (root_id=e1).
		recView := call(http.MethodGet, "/api/super/topics/view?entry=e14", nil)
		if recView.Code != http.StatusOK {
			t.Fatalf("GET /api/super/topics/view?entry=e14 = %d: %s", recView.Code, recView.Body.String())
		}
		var page topicPage
		if err := json.Unmarshal(recView.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if page.Topic.Topic != "Cache Tuning" || page.Topic.RootID != "e1" {
			t.Fatalf("expected topics/view(e14) to resolve Cache Tuning root e1, got %+v", page.Topic)
		}

		// Marking Cache Tuning read (topic key + e1, leaving stale e10=e13 untouched) clears Today unread completely.
		recRead := call(http.MethodPost, "/api/chat/read", map[string]any{
			"entry_id":   "e15",
			"topic_keys": []string{"cache tuning", "e1"},
		})
		if recRead.Code != http.StatusOK {
			t.Fatalf("POST /api/chat/read = %d: %s", recRead.Code, recRead.Body.String())
		}

		rec2 := call(http.MethodGet, "/api/super/today", nil)
		var tv2 todayView
		if err := json.Unmarshal(rec2.Body.Bytes(), &tv2); err != nil {
			t.Fatal(err)
		}
		if len(tv2.Recent) != 1 || tv2.Recent[0].Topic != "Cache Tuning" || tv2.Recent[0].Unread {
			t.Fatalf("expected Cache Tuning read with zero remaining unread rows, got %+v", tv2.Recent)
		}
	})

	t.Run("untagged_chain_with_cold_sqlite_tagged_sibling_merges_into_topic", func(t *testing.T) {
		t.Parallel()
		sp, _, call := newPendingTestEnv(t)
		yday := fixedNow.AddDate(0, 0, -1)
		sp.mu.Lock()
		sp.nowFn = func() time.Time { return fixedNow }
		sp.st.Seq = 30
		sp.st.LastReadEntryID = "e5"
		sp.st.TopicReadFloor = "e5"
		sp.st.TopicReadCursors = map[string]string{"migration": "e21"}
		sp.st.Entries = append(sp.st.Entries,
			&Entry{ID: "e10", Role: "user", Thread: mainThread, Text: "Untagged start yesterday", At: yday},
			&Entry{ID: "e11", Role: "collie", Thread: mainThread, Re: &Quote{Entry: "e10"}, Text: "Initial reply yesterday.", At: yday.Add(time.Minute)},
			&Entry{ID: "e12", Role: "user", Thread: mainThread, Topic: "Migration", Re: &Quote{Entry: "e11"}, Text: "Tagged sibling branch yesterday", At: yday.Add(2 * time.Minute)},
			&Entry{ID: "e20", Role: "user", Thread: mainThread, Re: &Quote{Entry: "e11"}, Text: "Untagged follow-up today", At: fixedNow.Add(-15 * time.Minute)},
			&Entry{ID: "e21", Role: "collie", Thread: mainThread, Re: &Quote{Entry: "e20"}, Text: "Answered untagged follow-up today.", At: fixedNow.Add(-10 * time.Minute)},
		)
		sp.changedLocked()
		sp.mu.Unlock()
		sp.flush()

		// Evict yesterday's entries from RAM so e12 (tagged sibling) lives only in cold SQLite.
		sp.mu.Lock()
		sp.st.Entries = sp.st.Entries[3:]
		sp.mu.Unlock()

		rec := call(http.MethodGet, "/api/super/today", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/super/today = %d: %s", rec.Code, rec.Body.String())
		}
		var tv todayView
		if err := json.Unmarshal(rec.Body.Bytes(), &tv); err != nil {
			t.Fatal(err)
		}
		if len(tv.Recent) != 1 || tv.Recent[0].Topic != "Migration" || tv.Recent[0].Unread {
			t.Fatalf("expected cold sibling tag Migration to attribute e21 and clear unread, got %+v", tv.Recent)
		}
	})

	t.Run("linear_untagged_turn_later_tagged_no_ghost_unread_row", func(t *testing.T) {
		t.Parallel()
		sp, _, call := newPendingTestEnv(t)
		sp.mu.Lock()
		sp.nowFn = func() time.Time { return fixedNow }
		sp.st.Seq = 30
		sp.st.LastReadEntryID = "e1"
		sp.st.TopicReadFloor = "e1"
		sp.st.Entries = append(sp.st.Entries,
			&Entry{ID: "e1", Role: "user", Thread: mainThread, Text: "Old baseline", At: fixedNow.AddDate(0, 0, -1)},
			&Entry{ID: "e10", Role: "user", Thread: mainThread, Text: "Check search latency", At: fixedNow.Add(-2 * time.Hour)},
			&Entry{ID: "e11", Role: "collie", Thread: mainThread, Re: &Quote{Entry: "e10"}, Text: "Found high tail latency.", At: fixedNow.Add(-110 * time.Minute)},
			&Entry{ID: "e12", Role: "user", Thread: mainThread, Topic: "Search Index", Re: &Quote{Entry: "e11"}, Text: "Let us optimize the index.", At: fixedNow.Add(-90 * time.Minute)},
			&Entry{ID: "e13", Role: "collie", Thread: mainThread, Topic: "Search Index", Re: &Quote{Entry: "e12"}, Text: "Index rebuild finished.", At: fixedNow.Add(-80 * time.Minute)},
		)
		sp.changedLocked()
		sp.mu.Unlock()
		sp.flush()

		recRead := call(http.MethodPost, "/api/chat/read", map[string]any{
			"entry_id":   "e13",
			"topic_keys": []string{"search index", "e10"},
		})
		if recRead.Code != http.StatusOK {
			t.Fatalf("POST /api/chat/read = %d: %s", recRead.Code, recRead.Body.String())
		}

		rec := call(http.MethodGet, "/api/super/today", nil)
		var tv todayView
		if err := json.Unmarshal(rec.Body.Bytes(), &tv); err != nil {
			t.Fatal(err)
		}
		if len(tv.Recent) != 1 || tv.Recent[0].Topic != "Search Index" || tv.Recent[0].Unread {
			t.Fatalf("expected single read Search Index row without ghost untagged e11 row, got %+v", tv.Recent)
		}
	})
}
