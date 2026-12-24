package collie

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestEntityMetaValidation(t *testing.T) {
	t.Parallel()

	// Valid keys & values
	valid := map[string]string{
		"a":                "1",
		"project":          "alpha",
		"plugin_a.item-id": "id-42",
		"ns.sub_key.v2":    "中文值-ok",
	}
	if err := validateEntityMeta(valid, false); err != nil {
		t.Fatalf("expected valid meta, got error: %v", err)
	}

	// Invalid keys
	badKeys := []string{
		"",
		"Project",
		".leading-dot",
		"-leading-dash",
		"_leading-underscore",
		"has space",
		"has/slash",
		strings.Repeat("a", 65),
		"collie.reserved",
	}
	for _, k := range badKeys {
		if err := validateEntityMetaKey(k, false); err == nil {
			t.Errorf("expected key %q to fail validation", k)
		}
	}
	if err := validateEntityMetaKey("collie.internal", true); err != nil {
		t.Errorf("expected collie.* key to be allowed when allowCorePrefix=true, got: %v", err)
	}

	// Invalid values
	badVals := []string{
		"",
		"line1\nline2",
		"line1\rline2",
		"has\x00nul",
		"has\ttab",
		string([]byte{0xff, 0xfe}),
		strings.Repeat("x", entityMetaMaxValueBytes+1),
	}
	for _, v := range badVals {
		if err := validateEntityMetaValue("k", v); err == nil {
			t.Errorf("expected value %q to fail validation", v)
		}
	}
	if err := validateEntityMetaValue("k", strings.Repeat("x", entityMetaMaxValueBytes)); err != nil {
		t.Errorf("expected 128-byte value to pass, got: %v", err)
	}

	// Max 8 keys
	nine := map[string]string{
		"k1": "v", "k2": "v", "k3": "v", "k4": "v",
		"k5": "v", "k6": "v", "k7": "v", "k8": "v", "k9": "v",
	}
	if err := validateEntityMeta(nine, false); err == nil {
		t.Fatal("expected >8 keys to fail validation")
	}

	// Max 1 KiB total serialized JSON
	oversized := map[string]string{}
	for i := 0; i < 8; i++ {
		oversized[strings.Repeat("k", 20)+string(rune('a'+i))] = strings.Repeat("v", 120)
	}
	if err := validateEntityMeta(oversized, false); err == nil {
		t.Fatal("expected >1KiB serialized meta to fail validation")
	}

	// Actor normalization
	for _, okActor := range []string{"", "human", "collie", "plugin:tracker_1", "PLUGIN:My-Plugin"} {
		if _, err := normalizeEntityMetaActor(okActor); err != nil {
			t.Errorf("expected actor %q to pass, got: %v", okActor, err)
		}
	}
	for _, badActor := range []string{"bot", "plugin:", "plugin:bad/id", "plugin:a:b"} {
		if _, err := normalizeEntityMetaActor(badActor); err == nil {
			t.Errorf("expected actor %q to fail", badActor)
		}
	}
}

func TestEntityMetaCLIParsing(t *testing.T) {
	t.Parallel()

	// reply --meta repeatable
	replyBody, err := parseReply([]string{"--meta", "ns.id=x-1", "--meta", "env=staging", "hello"}, strings.NewReader(""), true)
	if err != nil {
		t.Fatalf("parseReply with --meta failed: %v", err)
	}
	rm, ok := replyBody["meta"].(map[string]string)
	if !ok || rm["ns.id"] != "x-1" || rm["env"] != "staging" {
		t.Fatalf("unexpected reply meta: %#v", replyBody["meta"])
	}
	replyNoMeta, err := parseReply([]string{"hello"}, strings.NewReader(""), true)
	if err != nil {
		t.Fatalf("parseReply without --meta failed: %v", err)
	}
	if _, exists := replyNoMeta["meta"]; exists {
		t.Fatalf("expected reply without --meta to omit meta key, got %#v", replyNoMeta["meta"])
	}
	if _, err := parseReply([]string{"--meta", "badformat", "hello"}, strings.NewReader(""), true); err == nil {
		t.Fatal("expected parseReply with malformed --meta to fail")
	}

	// spawn --meta repeatable
	spawnBody, err := parseSpawn([]string{"--meta", "ns.id=x-2", "--meta", "tier=p1", "do work"}, strings.NewReader(""), true)
	if err != nil {
		t.Fatalf("parseSpawn with --meta failed: %v", err)
	}
	sm, ok := spawnBody["meta"].(map[string]string)
	if !ok || sm["ns.id"] != "x-2" || sm["tier"] != "p1" {
		t.Fatalf("unexpected spawn meta: %#v", spawnBody["meta"])
	}
	if _, err := parseSpawn([]string{"--meta", "collie.core=1", "do work"}, strings.NewReader(""), true); err == nil {
		t.Fatal("expected parseSpawn with reserved collie.* prefix to fail")
	}

	// timer add --meta repeatable
	timerBody, err := parseTimerAdd([]string{"--meta", "ns.id=x-3", "--meta", "prio=high", "in 10m", "check status"})
	if err != nil {
		t.Fatalf("parseTimerAdd with --meta failed: %v", err)
	}
	tm, ok := timerBody["meta"].(map[string]string)
	if !ok || tm["ns.id"] != "x-3" || tm["prio"] != "high" {
		t.Fatalf("unexpected timer meta: %#v", timerBody["meta"])
	}

	// list & timer ls --meta filter
	listPath, err := parseListPath([]string{"--meta", "ns.id=x-1", "--meta", "env=prod"})
	if err != nil {
		t.Fatalf("parseListPath failed: %v", err)
	}
	if !strings.HasPrefix(listPath, "/api/super/list?") || !strings.Contains(listPath, "meta=ns.id%3Dx-1") || !strings.Contains(listPath, "meta=env%3Dprod") {
		t.Fatalf("unexpected listPath: %s", listPath)
	}
	timerListPath, err := parseTimerListPath([]string{"--meta", "ns.id=x-3"})
	if err != nil {
		t.Fatalf("parseTimerListPath failed: %v", err)
	}
	if timerListPath != "/api/super/timers?meta=ns.id%3Dx-3" {
		t.Fatalf("unexpected timerListPath: %s", timerListPath)
	}
}

func TestEntityMetaInheritance(t *testing.T) {
	t.Parallel()

	// 1. Spawn inheritance: resumed worker > non-main thread, explicit overrides non-protected keys
	resumedSrc := struct {
		meta map[string]string
		prov map[string]string
	}{
		meta: map[string]string{"ns.id": "from-resume", "owner_tag": "human-locked"},
		prov: map[string]string{"ns.id": "collie", "owner_tag": "human"},
	}
	threadSrc := struct {
		meta map[string]string
		prov map[string]string
	}{
		meta: map[string]string{"ns.id": "from-thread", "thread_tag": "t1"},
		prov: map[string]string{"ns.id": "collie", "thread_tag": "collie"},
	}
	gotMeta, gotProv, protected, err := mergeInheritedEntityMeta(
		map[string]string{"explicit": "yes", "ns.id": "override"},
		"collie",
		resumedSrc,
		threadSrc,
	)
	if err != nil || len(protected) != 0 {
		t.Fatalf("mergeInheritedEntityMeta failed: err=%v protected=%v", err, protected)
	}
	if gotMeta["ns.id"] != "override" || gotMeta["owner_tag"] != "human-locked" || gotMeta["thread_tag"] != "t1" || gotMeta["explicit"] != "yes" {
		t.Fatalf("unexpected merged meta: %#v", gotMeta)
	}
	if gotProv["owner_tag"] != "human" || gotProv["ns.id"] != "collie" {
		t.Fatalf("unexpected merged provenance: %#v", gotProv)
	}

	// Non-human cannot override inherited human-protected key
	_, _, protected, err = mergeInheritedEntityMeta(
		map[string]string{"owner_tag": "agent-attempt"},
		"collie",
		resumedSrc,
	)
	if err != nil || !slices.Equal(protected, []string{"owner_tag"}) {
		t.Fatalf("expected owner_tag to be human-protected, got err=%v protected=%v", err, protected)
	}

	// 2. Trigger ingestion inherits from Worker / Timer / non-main Thread without overriding explicit keys
	sp := &Super{
		st: &State{
			Threads: map[string]*Thread{
				mainThread: {
					ID:   mainThread,
					Meta: map[string]string{"main_only": "should-not-leak"},
				},
				"topic:alpha": {
					ID:   "topic:alpha",
					Meta: map[string]string{"ns.id": "from-thread", "scope": "alpha"},
				},
			},
			Workers: map[string]*Worker{
				"w1": {
					Name:   "w1",
					Thread: "topic:alpha",
					Meta:   map[string]string{"ns.id": "from-worker", "tier": "p0"},
				},
			},
			Timers: []*Timer{
				{
					ID:     "m1",
					Thread: "topic:alpha",
					Meta:   map[string]string{"ns.id": "from-timer"},
				},
			},
		},
	}

	// Worker trigger: worker meta beats thread meta; explicit trigger meta beats both
	wt := sp.Ingest("worker", "topic:alpha", "w1", "done", "", "", "w1", map[string]string{
		triggerMetaKind: workerTriggerReport,
		"tier":          "explicit-tier",
	})
	if wt.Meta["ns.id"] != "from-worker" || wt.Meta["scope"] != "alpha" || wt.Meta["tier"] != "explicit-tier" {
		t.Fatalf("unexpected worker trigger meta: %#v", wt.Meta)
	}

	// Timer trigger: inherits timer meta + non-main thread meta
	tt := sp.Ingest("timer", "topic:alpha", "m1", "tick", "", "", "m1")
	if tt.Meta["ns.id"] != "from-timer" || tt.Meta["scope"] != "alpha" {
		t.Fatalf("unexpected timer trigger meta: %#v", tt.Meta)
	}

	// Main-thread plain trigger: does NOT inherit chat:main meta and keeps Meta nil
	mt := sp.Ingest("chat", mainThread, "you", "hi", "", "", "e1")
	if mt.Meta != nil {
		t.Fatalf("expected nil meta for plain main-thread trigger, got %#v", mt.Meta)
	}

	// 3. PendingItem inherits Entry.Meta -> Worker.Meta -> Thread.Meta
	now := time.Now()
	st := &State{
		Threads: map[string]*Thread{
			"topic:alpha": {
				ID:   "topic:alpha",
				Meta: map[string]string{"scope": "alpha", "ns.id": "from-thread"},
			},
		},
		Workers: map[string]*Worker{
			"w1": {
				ID:        "wid-1",
				Name:      "w1",
				CreatedAt: now.Add(-time.Minute),
				Meta:      map[string]string{"ns.id": "from-worker", "tier": "p0"},
			},
		},
		Entries: []*Entry{
			{
				ID:      "e10",
				Role:    "collie",
				Thread:  "topic:alpha",
				Text:    "Choose an option",
				At:      now,
				Options: []string{"Approve", "Reject"},
				Re:      &Quote{Worker: "w1", WorkerID: "wid-1"},
				Meta:    map[string]string{"tier": "from-entry"},
			},
			{
				ID:     "e11",
				Role:   "collie",
				Thread: mainThread,
				Text:   "Plain check",
				At:     now,
				Check:  true,
			},
		},
	}
	pendingAlpha, _ := pendingForThread(st, "topic:alpha", now, pendingMaxAge, nil)
	if len(pendingAlpha) != 1 {
		t.Fatalf("expected 1 pending item on topic:alpha, got %d", len(pendingAlpha))
	}
	pm := pendingAlpha[0].Meta
	if pm["tier"] != "from-entry" || pm["ns.id"] != "from-worker" || pm["scope"] != "alpha" {
		t.Fatalf("unexpected PendingItem meta inheritance: %#v", pm)
	}
	pendingMain, _ := pendingForThread(st, mainThread, now, pendingMaxAge, nil)
	if len(pendingMain) != 1 || pendingMain[0].Meta != nil {
		t.Fatalf("expected nil PendingItem.Meta when untagged, got %#v", pendingMain)
	}
}

func TestEntityMetaDeliveryHeader(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 24, 10, 30, 0, 0, time.UTC)

	// 1. Only internal trigger meta keys -> NO "· meta" suffix (backward compatible)
	internalOnly := &Trigger{
		ID:     "t1",
		Thread: mainThread,
		Source: "worker",
		From:   "w1",
		Text:   "finished build",
		At:     now,
		Meta: map[string]string{
			triggerMetaKind:     workerTriggerReport,
			triggerMetaWorkerID: "wid-1",
			triggerMetaSummary:  "finished build",
		},
	}
	promptPlain := formatDeliverPromptWithMeter(routerName, false, "", 0, "collie", []*Trigger{internalOnly}, routerMeter{})
	if strings.Contains(promptPlain, "· meta ") {
		t.Fatalf("internal trigger meta must not appear in delivery header:\n%s", promptPlain)
	}

	// 2. Entity meta keys appear sorted and compact
	withMeta := &Trigger{
		ID:     "t2",
		Thread: "topic:alpha",
		Source: "worker",
		From:   "w1",
		Text:   "finished build",
		At:     now,
		Meta: map[string]string{
			triggerMetaKind: workerTriggerReport,
			"ns.id":         "x-3",
			"env":           "prod",
		},
	}
	promptMeta := formatDeliverPromptWithMeter(routerName, false, "", 0, "collie", []*Trigger{withMeta}, routerMeter{})
	if !strings.Contains(promptMeta, "· meta env=prod,ns.id=x-3 · 10:30") {
		t.Fatalf("expected sorted meta summary in delivery header, got:\n%s", promptMeta)
	}

	// 3. Long entity meta truncated at 120 runes with ellipsis
	longMeta := map[string]string{
		"a": strings.Repeat("1", 60),
		"b": strings.Repeat("2", 60),
		"c": strings.Repeat("3", 60),
	}
	summary := formatTriggerDeliveryMeta(longMeta)
	if utf8.RuneCountInString(summary) != entityMetaDeliveryMaxChars || !strings.HasSuffix(summary, "…") {
		t.Fatalf("expected truncated summary of %d runes ending with ellipsis, got %d runes: %q",
			entityMetaDeliveryMaxChars, utf8.RuneCountInString(summary), summary)
	}
}

func TestEntityMetaHumanProvenanceGuardAndAPI(t *testing.T) {
	hub := newTestPeerHub(t, "meta-hub")

	// Seed a worker and a non-main thread
	hub.sup.mu.Lock()
	hub.sup.st.Workers["w-alpha"] = &Worker{
		ID:        "wid-alpha",
		Name:      "w-alpha",
		Kind:      "claude",
		Thread:    "topic:alpha",
		Task:      "implement feature",
		Status:    "working",
		CreatedAt: time.Now(),
	}
	hub.sup.st.Threads["topic:alpha"] = &Thread{
		ID:     "topic:alpha",
		LastAt: time.Now(),
	}
	hub.sup.changedLocked()
	hub.sup.mu.Unlock()

	doReq := func(method, path, bearer string, headers map[string]string, body any) (*http.Response, []byte) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			rd = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, hub.http.URL+path, rd)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("do request: %v", err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp, out
	}

	// 1. Human sets meta on worker via PATCH
	resp, raw := doReq("PATCH", "/api/super/entities/worker/w-alpha/meta", hub.token, nil, map[string]any{
		"set": map[string]string{"ns.id": "item-1", "tier": "p0"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("human PATCH worker meta status=%d body=%s", resp.StatusCode, raw)
	}
	var patchRes struct {
		OK             bool              `json:"ok"`
		Meta           map[string]string `json:"meta"`
		MetaProvenance map[string]string `json:"meta_provenance"`
	}
	if err := json.Unmarshal(raw, &patchRes); err != nil {
		t.Fatalf("decode patch response: %v", err)
	}
	if patchRes.Meta["ns.id"] != "item-1" || patchRes.MetaProvenance["ns.id"] != "human" {
		t.Fatalf("unexpected human patch result: %+v", patchRes)
	}

	// 2. Agent (collie) tries to overwrite human-written key -> 409 Conflict
	resp, raw = doReq("PATCH", "/api/super/entities/worker/w-alpha/meta", hub.token, map[string]string{"X-Collie-Actor": "collie"}, map[string]any{
		"set": map[string]string{"ns.id": "item-2"},
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on agent overwrite of human key, got status=%d body=%s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "meta_human_protected") {
		t.Fatalf("expected meta_human_protected code, got: %s", raw)
	}

	// 3. Plugin tries to unset human-written key -> 409 Conflict
	resp, raw = doReq("PATCH", "/api/super/entities/worker/w-alpha/meta", hub.token, nil, map[string]any{
		"actor": "plugin:tracker",
		"unset": []string{"ns.id"},
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on plugin unset of human key, got status=%d body=%s", resp.StatusCode, raw)
	}

	// 4. Agent idempotent write of same value + adding a new key -> 200 OK, preserves human provenance
	resp, raw = doReq("PATCH", "/api/super/entities/worker/w-alpha/meta", hub.token, map[string]string{"X-Collie-Actor": "collie"}, map[string]any{
		"set": map[string]string{"ns.id": "item-1", "agent_note": "ok"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on idempotent+new key write, got status=%d body=%s", resp.StatusCode, raw)
	}
	patchRes = struct {
		OK             bool              `json:"ok"`
		Meta           map[string]string `json:"meta"`
		MetaProvenance map[string]string `json:"meta_provenance"`
	}{}
	_ = json.Unmarshal(raw, &patchRes)
	if patchRes.MetaProvenance["ns.id"] != "human" || patchRes.MetaProvenance["agent_note"] != "collie" {
		t.Fatalf("unexpected provenance after mixed write: %+v", patchRes.MetaProvenance)
	}

	// 5. Agent with force=true but NO approval_token -> 409 approval_required
	resp, raw = doReq("PATCH", "/api/super/entities/worker/w-alpha/meta", hub.token, map[string]string{"X-Collie-Actor": "collie"}, map[string]any{
		"set":   map[string]string{"ns.id": "item-2"},
		"force": true,
	})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(raw), "approval_required") {
		t.Fatalf("expected 409 approval_required without token, got status=%d body=%s", resp.StatusCode, raw)
	}

	// 6. Agent with force=true AND activated approval_token -> 200 OK, token consumed
	entryID, _ := createReplyApprovalCard(t, hub, map[string]any{
		"text":    "Approve metadata change?",
		"options": []string{"Approve", "Cancel"},
		"meta":    map[string]string{"ns.id": "item-1"},
	})
	activeRec := activateReplyApprovalCard(t, hub, entryID, "Approve")

	resp, raw = doReq("PATCH", "/api/super/entities/worker/w-alpha/meta", hub.token, map[string]string{"X-Collie-Actor": "collie"}, map[string]any{
		"set":            map[string]string{"ns.id": "item-2"},
		"force":          true,
		"approval_token": activeRec.Token,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with force+approval_token, got status=%d body=%s", resp.StatusCode, raw)
	}
	// Reusing the same token must fail
	resp, raw = doReq("PATCH", "/api/super/entities/worker/w-alpha/meta", hub.token, map[string]string{"X-Collie-Actor": "collie"}, map[string]any{
		"unset":          []string{"tier"},
		"force":          true,
		"approval_token": activeRec.Token,
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on reused approval token, got status=%d body=%s", resp.StatusCode, raw)
	}

	// 7. Paired machine device cannot spoof actor="human" -> 403 Forbidden
	if hub.srv.auths == nil {
		hub.srv.auths = newAuth(hub.sup.db, hub.token)
	}
	pairCode, _ := hub.srv.auths.newCode("machine")
	machineDev, machineTok, err := hub.srv.auths.redeem(pairCode, "machine", "worker-node", "linux")
	if err != nil || machineDev == nil {
		t.Fatalf("redeem machine device: %v", err)
	}
	resp, raw = doReq("PATCH", "/api/super/entities/worker/w-alpha/meta", machineTok, nil, map[string]any{
		"actor": "human",
		"set":   map[string]string{"ns.id": "spoofed"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 when paired machine claims human actor, got status=%d body=%s", resp.StatusCode, raw)
	}

	// 8. POST /api/super/timers with meta + GET /api/super/timers?meta=... filter
	resp, raw = doReq("POST", "/api/super/timers", hub.token, nil, map[string]any{
		"spec":   "in 30m",
		"text":   "check meta timer",
		"thread": "topic:alpha",
		"meta":   map[string]string{"ns.id": "item-2"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/super/timers status=%d body=%s", resp.StatusCode, raw)
	}
	var createdTimer Timer
	if err := json.Unmarshal(raw, &createdTimer); err != nil {
		t.Fatalf("decode timer: %v", err)
	}
	if createdTimer.Meta["ns.id"] != "item-2" || createdTimer.MetaProvenance["ns.id"] != "human" {
		t.Fatalf("unexpected created timer meta: %+v / %+v", createdTimer.Meta, createdTimer.MetaProvenance)
	}

	// Add second timer with different meta
	resp, raw = doReq("POST", "/api/super/timers", hub.token, nil, map[string]any{
		"spec": "in 40m",
		"text": "other timer",
		"meta": map[string]string{"ns.id": "item-99"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST second timer status=%d body=%s", resp.StatusCode, raw)
	}

	resp, raw = doReq("GET", "/api/super/timers?meta=ns.id%3Ditem-2", hub.token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/super/timers?meta=... status=%d body=%s", resp.StatusCode, raw)
	}
	var timerList struct {
		Timers []*Timer `json:"timers"`
	}
	if err := json.Unmarshal(raw, &timerList); err != nil {
		t.Fatalf("decode timer list: %v", err)
	}
	if len(timerList.Timers) != 1 || timerList.Timers[0].ID != createdTimer.ID {
		t.Fatalf("expected 1 filtered timer (%s), got %d", createdTimer.ID, len(timerList.Timers))
	}

	// 9. PATCH thread meta and query GET /api/super/entities/meta
	resp, raw = doReq("PATCH", "/api/super/entities/thread/topic:alpha/meta", hub.token, nil, map[string]any{
		"set": map[string]string{"ns.id": "item-2"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH thread meta status=%d body=%s", resp.StatusCode, raw)
	}

	resp, raw = doReq("GET", "/api/super/entities/meta?key=ns.id&value=item-2", hub.token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/super/entities/meta status=%d body=%s", resp.StatusCode, raw)
	}
	var queryRes struct {
		Key     string   `json:"key"`
		Value   string   `json:"value"`
		Workers []string `json:"workers"`
		Threads []string `json:"threads"`
		Entries []string `json:"entries"`
		Timers  []string `json:"timers"`
	}
	if err := json.Unmarshal(raw, &queryRes); err != nil {
		t.Fatalf("decode entity meta query: %v", err)
	}
	if !slices.Equal(queryRes.Workers, []string{"w-alpha"}) ||
		!slices.Equal(queryRes.Threads, []string{"topic:alpha"}) ||
		!slices.Equal(queryRes.Timers, []string{createdTimer.ID}) {
		t.Fatalf("unexpected entity meta query result: %+v", queryRes)
	}

	// 10. GET /api/super/list?meta=ns.id=item-2 filters output
	resp, raw = doReq("GET", "/api/super/list?meta=ns.id%3Ditem-2", hub.token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/super/list?meta=... status=%d body=%s", resp.StatusCode, raw)
	}
	listText := string(raw)
	if !strings.Contains(listText, "w-alpha") || !strings.Contains(listText, "topic:alpha") || !strings.Contains(listText, createdTimer.ID) || strings.Contains(listText, "other timer") {
		t.Fatalf("unexpected filtered list output:\n%s", listText)
	}
}

func TestEntityMetaDeserializationCompatAndFlushSig(t *testing.T) {
	t.Parallel()

	// Legacy JSON without meta / meta_provenance deserializes cleanly and re-marshals without meta keys
	legacyWorkerJSON := `{"name":"w1","kind":"claude","cwd":"/tmp","task":"hi","thread":"chat:main","created_by":"collie","created_at":"2026-12-24T00:00:00Z","status":"idle"}`
	var w Worker
	if err := json.Unmarshal([]byte(legacyWorkerJSON), &w); err != nil {
		t.Fatalf("unmarshal legacy worker: %v", err)
	}
	if w.Meta != nil || w.MetaProvenance != nil {
		t.Fatalf("expected nil meta maps on legacy worker, got %#v / %#v", w.Meta, w.MetaProvenance)
	}
	reEncoded, err := json.Marshal(&w)
	if err != nil {
		t.Fatalf("marshal legacy worker: %v", err)
	}
	if strings.Contains(string(reEncoded), `"meta"`) || strings.Contains(string(reEncoded), `"meta_provenance"`) {
		t.Fatalf("expected omitempty on empty meta fields, got: %s", reEncoded)
	}

	// SQLite round-trip persistence for Worker, Thread, Entry, Timer metadata
	dbPath := filepath.Join(t.TempDir(), "meta.db")
	db, err := openDB(dbPath)
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()

	now := time.Now().UTC().Truncate(time.Second)
	st := &State{
		Threads: map[string]*Thread{
			"topic:meta": {
				ID:             "topic:meta",
				LastAt:         now,
				Meta:           map[string]string{"ns.id": "th-1"},
				MetaProvenance: map[string]string{"ns.id": "human"},
			},
		},
		Workers: map[string]*Worker{
			"w-persist": {
				ID:             "wid-p",
				Name:           "w-persist",
				Kind:           "claude",
				Cwd:            "/tmp",
				Task:           "persist test",
				Thread:         "topic:meta",
				CreatedBy:      "collie",
				CreatedAt:      now,
				Status:         "idle",
				Meta:           map[string]string{"ns.id": "wk-1"},
				MetaProvenance: map[string]string{"ns.id": "collie"},
			},
		},
		Entries: []*Entry{
			{
				ID:             "e1",
				Role:           "collie",
				Thread:         "topic:meta",
				Text:           "hello",
				At:             now,
				Meta:           map[string]string{"ns.id": "en-1"},
				MetaProvenance: map[string]string{"ns.id": "collie"},
			},
		},
		Timers: []*Timer{
			{
				ID:             "m1",
				Spec:           "in 1h",
				Thread:         "topic:meta",
				Text:           "ping",
				NextRun:        now.Add(time.Hour),
				Enabled:        true,
				Meta:           map[string]string{"ns.id": "tm-1"},
				MetaProvenance: map[string]string{"ns.id": "human"},
			},
		},
	}
	if err := saveState(db, st, nil); err != nil {
		t.Fatalf("saveState: %v", err)
	}
	loaded, err := loadState(db, "")
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if loaded.Threads["topic:meta"].Meta["ns.id"] != "th-1" || loaded.Threads["topic:meta"].MetaProvenance["ns.id"] != "human" {
		t.Fatalf("thread meta lost after reload: %+v", loaded.Threads["topic:meta"])
	}
	if loaded.Workers["w-persist"].Meta["ns.id"] != "wk-1" || loaded.Workers["w-persist"].MetaProvenance["ns.id"] != "collie" {
		t.Fatalf("worker meta lost after reload: %+v", loaded.Workers["w-persist"])
	}
	if len(loaded.Entries) != 1 || loaded.Entries[0].Meta["ns.id"] != "en-1" {
		t.Fatalf("entry meta lost after reload: %+v", loaded.Entries)
	}
	if len(loaded.Timers) != 1 || loaded.Timers[0].Meta["ns.id"] != "tm-1" || loaded.Timers[0].MetaProvenance["ns.id"] != "human" {
		t.Fatalf("timer meta lost after reload: %+v", loaded.Timers)
	}

	// flushSigHasher detects Worker/Timer meta & provenance mutations
	var h flushSigHasher
	w1 := cloneWorker(st.Workers["w-persist"])
	sig1 := h.worker(w1)
	w1.Meta["ns.id"] = "wk-2"
	sig2 := h.worker(w1)
	if sig1 == sig2 {
		t.Fatal("flushSigHasher.worker failed to detect Meta change")
	}
	w1.MetaProvenance["ns.id"] = "human"
	sig3 := h.worker(w1)
	if sig2 == sig3 {
		t.Fatal("flushSigHasher.worker failed to detect MetaProvenance change")
	}

	tm1 := cloneTimer(st.Timers[0])
	tsig1 := h.timer(tm1)
	tm1.Meta["ns.id"] = "tm-2"
	tsig2 := h.timer(tm1)
	if tsig1 == tsig2 {
		t.Fatal("flushSigHasher.timer failed to detect Meta change")
	}
}
