package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// activeTurnBroadcasts inspects triggers bound to the active router turn
// (both routerTurnTriggers and any armed instructionsGuardSnapshot) and
// returns the unique inbound broadcast IDs, their sender peer IDs, and whether
// the active turn is purely external/untrusted.
func (sp *Super) activeTurnBroadcasts() (bcIDs []string, senderPeerIDs map[string]bool, pureExternal bool) {
	if sp == nil {
		return nil, nil, false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	seenTrig := map[string]bool{}
	seenBC := map[string]bool{}
	senderPeerIDs = map[string]bool{}
	var trigList []*Trigger
	collect := func(tid string) {
		tid = strings.TrimSpace(tid)
		if tid == "" || seenTrig[tid] {
			return
		}
		seenTrig[tid] = true
		t := sp.findTriggerLocked(tid)
		if t == nil {
			return
		}
		trigList = append(trigList, t)
		if bcID := strings.TrimSpace(t.Meta[triggerMetaBroadcastID]); bcID != "" {
			if !seenBC[bcID] {
				seenBC[bcID] = true
				bcIDs = append(bcIDs, bcID)
			}
			if strings.HasPrefix(t.Source, "peer:") {
				if pid := strings.TrimSpace(strings.TrimPrefix(t.Source, "peer:")); pid != "" {
					senderPeerIDs[pid] = true
				}
			}
		}
	}
	for _, tid := range sp.routerTurnTriggers {
		collect(tid)
	}
	if sp.routerInstructionsGuard != nil {
		for _, tid := range sp.routerInstructionsGuard.TriggerIDs {
			collect(tid)
		}
	}
	pureExternal = sp.routerInstructionsGuard != nil || (len(trigList) > 0 && isPureExternalUntrustedBatch(trigList))
	return bcIDs, senderPeerIDs, pureExternal
}

// isExternalUntrustedTurnActive reports whether the router is currently
// processing an untrusted external turn (such as an inbound peer/broadcast
// message or webhook), so unattended auto-broadcasts fail closed.
func (sp *Super) isExternalUntrustedTurnActive() bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.routerInstructionsGuard != nil {
		return true
	}
	for _, tid := range sp.routerTurnTriggers {
		if t := sp.findTriggerLocked(tid); t != nil && isExternalUntrustedTrigger(t) {
			return true
		}
	}
	return false
}

func (sp *Super) isPeerFYIEntry(entryID string) bool {
	if sp == nil || strings.TrimSpace(entryID) == "" {
		return false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	_, suppress := sp.peerReplyMetaLocked("", &Quote{Entry: entryID})
	return suppress
}

func (sp *Super) ingestLocked(source, thread, from, text, key, target, ref string, meta ...map[string]string) *Trigger {
	if key != "" {
		for i := len(sp.st.Triggers) - 1; i >= 0 && i > len(sp.st.Triggers)-400; i-- {
			if sp.st.Triggers[i].Key == key {
				return nil
			}
		}
	}
	if thread == "" {
		thread = mainThread
	}
	t := sp.newTriggerLocked(source, thread, from, text, key, target, ref)
	if len(meta) > 0 {
		t.Meta = maps.Clone(meta[0])
	}
	t.ID = sp.st.nextID("t")
	sp.st.Triggers = append(sp.st.Triggers, t)
	th := sp.threadLocked(thread)
	th.LastAt = t.At
	th.Triggers = append(th.Triggers, t.ID)
	sp.wakeForTriggerLocked(t)
	sp.changedLocked()
	return t
}

func (sp *Super) wakeForTriggerLocked(t *Trigger) {
	if t.Status == "queued" && (len(t.Targets) == 0 || slices.Contains(t.Targets, routerName)) && t.Source != "chat" {
		sp.scheduleRouterDebounceWakeLocked(routerDebounceBackground, t.At)
	}
}

func (sp *Super) newTriggerLocked(source, thread, from, text, key, target, ref string) *Trigger {
	action := triggerActionForSource(source)
	topic := ""
	if target == "" {
		topic = sp.workerEventTopicLocked(source, from, ref)
	}
	entry := ""
	if source == "chat" {
		entry = ref
	}
	t := &Trigger{
		Source: source, Thread: thread, From: from, Topic: topic, Text: strings.ToValidUTF8(text, "\ufffd"),
		At: sp.now(), Action: action, Status: "queued", Key: key, Ref: ref, Entry: entry,
	}
	if action == "ignore" {
		t.Status = "ignored"
	} else if target != "" {
		t.Targets = []string{target}
	}
	return t
}

// ingestWorkerEventLocked queues a worker trigger and records the hidden
// timeline row it stands for, linking t.Entry back to that row. Without this
// link, --re dereferencing cannot tell that a trigger represents an invisible
// chatter/error/exit row once the worker also has a visible spawn row.
func (sp *Super) ingestWorkerEventLocked(w *Worker, kind, text, summary, entryText, tone string) *Trigger {
	t := sp.ingestWorkerTriggerLocked(w, kind, text, summary)
	t.Entry = sp.addEntryLocked("event", w.Thread, entryText, w.Name, tone).ID
	return t
}

func (sp *Super) ingestWorkerTriggerLocked(w *Worker, kind, text, summary string) *Trigger {
	return sp.ingestLocked("worker", w.Thread, w.Name, text, "", "", w.Name, workerTriggerMeta(w, kind, summary))
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (sp *Super) findEntryInMemLocked(eid string) *Entry {
	if eid == "" || sp == nil || sp.st == nil {
		return nil
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		if e := sp.st.Entries[i]; e != nil && e.ID == eid {
			return e
		}
	}
	if sp.humanWrite != nil {
		if e := sp.humanWrite.entries[eid]; e != nil {
			return e
		}
	}
	if e := sp.st.offWindowEntries[eid]; e != nil {
		return e
	}
	if sp.humanWrite != nil {
		if e := sp.entryCache[eid]; e != nil {
			return e
		}
	}
	return nil
}

func loadTriggerFromDB(db *sql.DB, tid string) *Trigger {
	if db == nil || tid == "" {
		return nil
	}
	var raw string
	var t Trigger
	if db.QueryRow(`SELECT data FROM triggers WHERE id = ?`, tid).Scan(&raw) == nil &&
		json.Unmarshal([]byte(raw), &t) == nil {
		return &t
	}
	return nil
}

func cloneTrigger(t *Trigger) *Trigger {
	if t == nil {
		return nil
	}
	tc := *t
	tc.Targets = slices.Clone(t.Targets)
	tc.Meta = maps.Clone(t.Meta)
	return &tc
}

func (sp *Super) findEntryLocked(eid string) *Entry {
	if eid == "" {
		return nil
	}
	if e := sp.findEntryInMemLocked(eid); e != nil {
		return e
	}
	if rdb := sp.readDB(); rdb != nil {
		var raw string
		var e Entry
		if rdb.QueryRow(`SELECT data FROM entries WHERE id = ?`, eid).Scan(&raw) == nil &&
			json.Unmarshal([]byte(raw), &e) == nil {
			sp.applyPendingSilentAckLocked(&e)
			return &e
		}
	}
	return nil
}

func (sp *Super) findTriggerLocked(tid string) *Trigger {
	if tid == "" {
		return nil
	}
	if t := sp.st.trigger(tid); t != nil {
		return t
	}
	return loadTriggerFromDB(sp.readDB(), tid)
}

func (sp *Super) cliBin() string {
	if sp != nil && strings.TrimSpace(sp.bin) != "" {
		return sp.bin
	}
	return "collie"
}

func (sp *Super) isLocalMachine(machine string) bool {
	m := strings.TrimSpace(machine)
	if m == "" || m == "hub" {
		return true
	}
	if sp != nil && sp.s != nil && sp.s.herdr != nil {
		if mc, err := sp.s.herdr.machine(m); err == nil {
			return mc.Local
		}
	}
	return false
}

func (sp *Super) binForTarget(target string) string {
	if sp == nil || target == "" || target == routerName {
		return sp.cliBin()
	}
	sp.mu.Lock()
	var machine string
	if sp.st != nil {
		if w := sp.st.Workers[target]; w != nil {
			machine = w.Machine
		}
	}
	sp.mu.Unlock()
	if machine != "" && sp.s != nil && sp.s.herdr != nil {
		if m, err := sp.s.herdr.machine(machine); err == nil && !m.Local {
			return orStr(strings.TrimSpace(m.Bin), "collie")
		}
	}
	return sp.cliBin()
}

// stableBin returns a path to this binary that agents can keep calling. A
// `go run` build lives in a temp dir that vanishes on restart, so in that case
// copy the executable to ~/.collie/bin/collie and hand out that path instead.
func stableBin(exe, dir string) string {
	if !strings.Contains(exe, "go-build") {
		return exe
	}
	dst := filepath.Join(dir, "bin", "collie")
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return exe
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		return exe
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, b, 0o755); err != nil {
		return exe
	}
	if err := os.Rename(tmp, dst); err != nil {
		return exe
	}
	return dst
}

func (sp *Super) settings() Settings {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.st.Settings
}

// ---------------------------------------------------------------- narrow cross-file accessors

func (sp *Super) dataDir() string {
	if sp == nil {
		return ""
	}
	return sp.dir
}

func (sp *Super) executableBin() string {
	if sp == nil {
		return ""
	}
	return sp.bin
}

func (sp *Super) readDB() *sql.DB {
	if sp == nil {
		return nil
	}
	if sp.roDB != nil {
		return sp.roDB
	}
	return sp.db
}

func (sp *Super) closeReadDB() {
	if sp != nil && sp.roDB != nil {
		_ = sp.roDB.Close()
	}
}

func (sp *Super) hasDB() bool {
	return sp != nil && sp.db != nil
}

func (sp *Super) loadKV(key string) (string, bool) {
	rdb := sp.readDB()
	if rdb == nil || key == "" {
		return "", false
	}
	var raw string
	if err := rdb.QueryRow(`SELECT v FROM kv WHERE k = ?`, key).Scan(&raw); err != nil {
		return "", false
	}
	return raw, true
}

func (sp *Super) saveKV(key, val string) error {
	if sp == nil || sp.db == nil {
		return fmt.Errorf("kv store unavailable")
	}
	_, err := sp.db.Exec(
		`INSERT INTO kv(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`,
		key, val,
	)
	return err
}

func (sp *Super) peerManager() *PeerManager {
	if sp == nil {
		return nil
	}
	return sp.peers
}

func (sp *Super) localPlugins() *LocalPluginManager {
	if sp == nil {
		return nil
	}
	return sp.plugins
}

func (sp *Super) secretStore() *SecretStore {
	if sp == nil {
		return nil
	}
	return sp.secrets
}

func (sp *Super) redactSecret(s string) string {
	if sp == nil || sp.secrets == nil {
		return s
	}
	return sp.secrets.Redact(s)
}

func (sp *Super) memoryGeneration() uint64 {
	if sp == nil {
		return 0
	}
	return sp.memGen.Load()
}

func (sp *Super) markChanged() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	sp.changedLocked()
	sp.mu.Unlock()
}

func (sp *Super) workerMatchesGenerationLocked(name string, old *Worker, createdAt time.Time) (*Worker, bool) {
	if sp == nil || sp.st == nil || name == "" || old == nil {
		return nil, false
	}
	cur := sp.st.Workers[name]
	if cur == nil || cur != old || !cur.CreatedAt.Equal(createdAt) {
		return nil, false
	}
	return cur, true
}

func (sp *Super) feishuOwnerDisplayName() (string, bool) {
	if sp == nil || sp.feishu == nil {
		return "", false
	}
	return sp.feishu.ownerDisplayName(), true
}

func (sp *Super) effectiveRouterKind() string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.effectiveRouterSettingsLocked().RouterKind
}

func (sp *Super) defaultWebPlugin() string {
	if sp == nil {
		return ""
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(sp.st.Settings.DefaultWebPlugin))
}

func (sp *Super) pluginSafeAutoUpdateEnabled() bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return false
	}
	return sp.st.Settings.pluginSafeAutoUpdateEnabled()
}

func (sp *Super) hasActiveWorkers() bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return false
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended || w.Stopped {
			continue
		}
		switch w.Status {
		case "working", "blocked", "starting":
			return true
		}
	}
	return false
}

func (sp *Super) engineOverride(canonKind string) (EngineLaunchOverride, bool) {
	if sp == nil {
		return EngineLaunchOverride{}, false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return EngineLaunchOverride{}, false
	}
	raw, exists := sp.st.Settings.EngineOverrides[canonKind]
	if !exists || strings.TrimSpace(raw.Command) == "" {
		return EngineLaunchOverride{}, false
	}
	return EngineLaunchOverride{
		Command:           raw.Command,
		Args:              slices.Clone(raw.Args),
		Env:               cloneStringMap(raw.Env),
		DetectAs:          raw.DetectAs,
		QuotaKind:         raw.QuotaKind,
		ContextWindow:     raw.ContextWindow,
		AutoCompactWindow: raw.AutoCompactWindow,
		CacheTTL:          raw.CacheTTL,
	}, true
}

func (sp *Super) activeThreadSubscribers(thread string) []string {
	if sp == nil || thread == "" {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return nil
	}
	th := sp.st.Threads[thread]
	if th == nil || len(th.Subscribers) == 0 {
		return nil
	}
	var active []string
	for _, sub := range th.Subscribers {
		if w := sp.st.Workers[sub]; w != nil && !w.Ended {
			active = append(active, sub)
		}
	}
	return active
}

func (sp *Super) notebookSnapshot(ctx context.Context, now time.Time, extraEntryIDs, extraTriggerIDs []string, mentionedWorkerNames map[string]struct{}) (entries []*Entry, pending []PendingItem, workers []*Worker, timers []*Timer, pinnedTopics []string, memDir string, history messageHistory) {
	if sp == nil {
		return nil, nil, nil, nil, []string{}, "", messageHistory{
			entry:   func(string) *Entry { return nil },
			trigger: func(string) *Trigger { return nil },
			topic:   func(*Entry) string { return "" },
		}
	}
	sp.mu.Lock()
	if sp.st == nil {
		sp.mu.Unlock()
		return nil, nil, nil, nil, []string{}, sp.memDir(), messageHistory{
			entry:   func(string) *Entry { return nil },
			trigger: func(string) *Trigger { return nil },
			topic:   func(*Entry) string { return "" },
		}
	}
	st, cached := sp.snapshotMessagesLocked()
	workers = make([]*Worker, 0, 32)
	for _, wk := range sp.st.Workers {
		if wk == nil {
			continue
		}
		if isNotebookInactiveWorker(wk) && mentionedWorkerNames != nil {
			if _, ok := mentionedWorkerNames[wk.Name]; !ok {
				continue
			}
		}
		workers = append(workers, cloneWorker(wk))
	}
	for _, timer := range sp.st.Timers {
		if timer == nil || !timer.Enabled || timer.NextRun.IsZero() || strings.TrimSpace(timer.For) != "" {
			continue
		}
		timers = append(timers, &Timer{
			ID:      timer.ID,
			Spec:    timer.Spec,
			Text:    timer.Text,
			For:     timer.For,
			NextRun: timer.NextRun,
			Target:  timer.Target,
			Topic:   timer.Topic,
			Owner:   timer.Owner,
			Enabled: true,
		})
	}
	pinnedTopics = sp.pinnedTopicsLocked()
	sp.mu.Unlock()

	h := indexHistory(st, cached)
	if len(extraTriggerIDs) > 0 {
		_ = h.loadTriggers(ctx, sp.readDB(), extraTriggerIDs)
	}
	roots := pendingHistoryRoots(st)
	if len(extraEntryIDs) > 0 {
		roots = append(roots, extraEntryIDs...)
	}
	for _, tid := range extraTriggerIDs {
		if tr := h.triggers[tid]; tr != nil && strings.TrimSpace(tr.Entry) != "" {
			roots = append(roots, strings.TrimSpace(tr.Entry))
		}
	}
	for _, wk := range workers {
		if wk != nil && cleanTopic(wk.Topic) == "" && strings.TrimSpace(wk.OriginEntry) != "" {
			roots = append(roots, strings.TrimSpace(wk.OriginEntry))
		}
	}
	_ = h.loadEntryLinks(ctx, sp.readDB(), st, roots)
	hr := h.reader(st.Workers)
	pending, _ = pendingForThread(st, mainThread, now, pendingMaxAge, hr.entry)
	return st.Entries, pending, workers, sortedTimers(timers), pinnedTopics, sp.memDir(), hr
}
