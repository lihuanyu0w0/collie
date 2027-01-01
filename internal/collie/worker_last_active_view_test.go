package collie

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSuperStatePopulatesEphemeralLastActiveAt(t *testing.T) {
	t.Parallel()

	sp, _, _ := newPendingTestEnv(t)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	created := now.Add(-30 * time.Minute)
	turnAt := now.Add(-12 * time.Minute)
	screenAt := now.Add(-7 * time.Minute)
	endedAt := now.Add(-5 * time.Minute)

	sp.mu.Lock()
	sp.st.Workers["wk-live"] = &Worker{
		Name:      "wk-live",
		Kind:      "claude",
		PaneID:    "w1:p1",
		Status:    "working",
		CreatedAt: created,
	}
	sp.st.Workers["wk-done"] = &Worker{
		Name:      "wk-done",
		Kind:      "claude",
		PaneID:    "w2:p1",
		Status:    "done",
		Ended:     true,
		EndedAt:   endedAt,
		CreatedAt: created,
	}
	sp.workerTurnAt = map[string]time.Time{"wk-live": turnAt}
	sp.lastScreen = map[string]screenMark{"wk-live": {since: screenAt}}
	wantLive := sp.workerLastActiveLocked(sp.st.Workers["wk-live"])
	sp.mu.Unlock()

	if !wantLive.Equal(screenAt) {
		t.Fatalf("workerLastActiveLocked(wk-live) = %v, want %v", wantLive, screenAt)
	}

	srv := &Server{sup: sp}
	view := srv.superStateFromLive(context.Background(), map[string]liveAgent{}, workerLiveSnapshot{}, superStateOpts{now: now}, nil)
	byName := map[string]*Worker{}
	for _, w := range view.Workers {
		byName[w.Name] = w
	}

	liveView := byName["wk-live"]
	if liveView == nil {
		t.Fatalf("wk-live missing from superStateFromLive workers")
	}
	if !liveView.LastActiveAt.Equal(wantLive) {
		t.Fatalf("wk-live LastActiveAt = %v, want %v", liveView.LastActiveAt, wantLive)
	}
	rawLive, err := json.Marshal(liveView)
	if err != nil {
		t.Fatalf("marshal wk-live: %v", err)
	}
	if !strings.Contains(string(rawLive), `"last_active_at"`) {
		t.Fatalf("wk-live JSON missing last_active_at: %s", rawLive)
	}

	doneView := byName["wk-done"]
	if doneView == nil {
		t.Fatalf("wk-done missing from superStateFromLive workers")
	}
	if !doneView.LastActiveAt.IsZero() {
		t.Fatalf("wk-done LastActiveAt = %v, want zero", doneView.LastActiveAt)
	}
	rawDone, err := json.Marshal(doneView)
	if err != nil {
		t.Fatalf("marshal wk-done: %v", err)
	}
	if strings.Contains(string(rawDone), `"last_active_at"`) {
		t.Fatalf("wk-done JSON must omit last_active_at: %s", rawDone)
	}

	sp.mu.Lock()
	persisted := sp.st.Workers["wk-live"].LastActiveAt
	sp.mu.Unlock()
	if !persisted.IsZero() {
		t.Fatalf("sp.st.Workers[wk-live].LastActiveAt was mutated to %v; must stay ephemeral", persisted)
	}
}
