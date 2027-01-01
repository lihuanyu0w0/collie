package collie

import (
	"context"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"
)

func (sp *Super) now() time.Time {
	if sp != nil && sp.nowFn != nil {
		return sp.nowFn()
	}
	return time.Now()
}

const (
	routerName  = "collie"
	routerLabel = "collie · router"
)

const mainThread = "chat:main"

var detectInitialSettingsFn = func(s *Server, home string) Settings {
	return s.detectInitialSettings(home)
}

func newSuper(s *Server, dir string) (*Super, error) {
	bin, _ := os.Executable()
	if r, err := filepath.EvalSymlinks(bin); err == nil {
		bin = r
	}
	bin = stableBin(bin, dir)
	sp := &Super{
		s: s, dir: dir, bin: bin,
		subs:       map[chan struct{}]bool{},
		hubStartAt: time.Now(),
		workerRuntime: workerRuntime{
			lastScreen:            map[string]screenMark{},
			workerWatchdog:        map[string]workerWatchdogState{},
			workerStaleWorking:    map[string]workerStaleWorkingMark{},
			transcripts:           map[string]*transcript{},
			noAgent:               map[string]time.Time{},
			workerReadyAt:         map[string]time.Time{},
			workerSeenLive:        map[string]bool{},
			workerMissed:          map[string]int{},
			workerRetryGen:        map[string]uint64{},
			workerRetryTimers:     map[string]*time.Timer{},
			workerRetryInFlight:   map[string]bool{},
			workerRetrySentAt:     map[string]time.Time{},
			workerTurnAt:          map[string]time.Time{},
			workerPromptAt:        map[string]time.Time{},
			workerBlockedActivity: map[string]workerBlockedActivity{},
			workerBaseline:        map[string]workerTurnBaseline{},
			workerPendingAck:      map[string]pendingWorkerDelivery{},
			workerReportState:     map[string]workerReportTrack{},
			gc:                    workerGCState{startedAt: time.Now()},
		},
		deliveryQueue: deliveryQueue{
			routerWakeCh: make(chan struct{}, 1),
			sayDedup:     map[string]sayReceipt{},
		},
		searchSync: searchSync{
			searchStop: make(chan struct{}),
		},
		autoApprove: loadAutoApproveAllowlistFromEnv(),
	}
	if len(sp.autoApprove.feishuChats) > 0 || len(sp.autoApprove.peers) > 0 {
		log.Printf("collie: unattended approval allowlist enabled (feishu_chats=%d, peers=%d)", len(sp.autoApprove.feishuChats), len(sp.autoApprove.peers))
	}
	dbPath := filepath.Join(dir, "herd.db") // ~/.collie/collie.db belongs to another app
	db, err := openDB(dbPath)
	if err != nil {
		return nil, err
	}
	sp.db = db
	if sp.st, err = initState(db, s.home, func(home string) Settings { return detectInitialSettingsFn(s, home) }); err != nil {
		_ = db.Close()
		return nil, err
	}
	var bindSock string
	var isolated, adopt bool
	if s != nil {
		if s.herdr != nil {
			bindSock = s.herdr.LocalSocket()
		}
		isolated = s.isolated
		adopt = s.adoptDB
	}
	if !adopt {
		adopt = envTruthy(os.Getenv(collieAdoptDBEnv))
	}
	if !isolated {
		isolated = envTruthy(os.Getenv(collieIsolatedEnv))
	}
	bindDec, err := evaluateHubDBBinding(db, dir, bindSock, isolated, adopt, sp.st)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if roDB, roErr := openReadOnlyDB(dbPath); roErr == nil {
		sp.roDB = roDB
	} else {
		log.Printf("db: open read-only pool (%s): %v (falling back to primary handle)", dbPath, roErr)
	}
	sp.applyHubBindingDecision(bindDec)
	sp.loadLastDBMaint()
	if !sp.workerRecoveryBlocked {
		_, sp.activeDreamPending = sp.loadActiveDream()
		hm, ok := sp.loadActiveHandover()
		sp.activeHandoverLoaded = true
		sp.activeHandoverPresent = ok
		if ok {
			sp.handover = hm.toHandover()
		}
	} else {
		sp.activeHandoverLoaded = true
	}
	sec, err := openSecretStore(dir)
	if err != nil {
		sp.closeReadDB()
		_ = db.Close()
		return nil, err
	}
	sp.secrets = sec
	sp.integrations = newIntegrationManager(sp, db, sec)
	if !sp.integrations.IsKindDisabled(feishuKind) {
		sp.feishu = newFeishuAdapter(sp, sp.integrations)
		sp.feishuOnboard = newFeishuOnboarder(sp, sp.integrations)
		sp.integrations.Register(sp.feishu)
	}
	if !sp.integrations.IsKindDisabled(telegramKind) {
		sp.telegram = newTelegramAdapter(sp, sp.integrations)
		sp.integrations.Register(sp.telegram)
	}
	if !sp.integrations.IsKindDisabled(wechatKind) {
		sp.wechat = newWeChatAdapter(sp, sp.integrations)
		sp.wechatOnboard = newWeChatOnboarder(sp, sp.integrations)
		sp.integrations.Register(sp.wechat)
	}
	if !sp.integrations.IsKindDisabled("github") {
		sp.integrations.Register(newGitForgeAdapter(sp, sp.integrations, newGitHubProvider()))
	}
	for _, cliProv := range DiscoverCLIProviders(dir) {
		sp.integrations.Register(newGitForgeAdapter(sp, sp.integrations, cliProv))
	}
	sp.peers = newPeerManager(sp, db, sec)
	sp.plugins = newLocalPluginManager(dir, s.home, sec, sp.integrations, func() {
		sp.mu.Lock()
		sp.changedLocked()
		sp.mu.Unlock()
	})
	sp.plugins.defaultWebPluginFn = sp.defaultWebPlugin
	sp.plugins.safeAutoUpdateFn = sp.pluginSafeAutoUpdateEnabled
	sp.plugins.hasActiveWorkersFn = sp.hasActiveWorkers
	// #t17087: collapse duplicate open option groups already in the loaded
	// state (stacks accumulated before this feature or cards written through
	// direct entry paths) so the first snapshot after upgrade is clean.
	dirtyGen := sp.dirtyGen
	if !sp.workerRecoveryBlocked {
		if !sp.loadHubRestartCheckpointLocked() {
			sp.loadActiveTurnCheckpointLocked()
		}
	}
	reconciledIDs := sp.reconcileDuplicateOptionsLocked(time.Now())
	startupDirty := sp.dirtyGen != dirtyGen
	if startupDirty || len(reconciledIDs) > 0 {
		sp.flush()
	}
	if len(reconciledIDs) > 0 {
		if sp.integrations != nil {
			summary := "相同选项组已被更新的重复提问自动顶替"
			for _, id := range reconciledIDs {
				id := id
				go sp.integrations.SyncResolved(context.Background(), id, summary, "")
			}
		}
	}
	// First boot after the FTS5 upgrade builds the unified index in the
	// background (500 rows/batch, 10ms yield) so startup never blocks on it.
	sp.startSearchBackfill()
	return sp, nil
}

// ---------------------------------------------------------------- state plumbing

func (sp *Super) changedLocked() {
	sp.markDirtyLocked()
	if sp.humanWrite == nil {
		sp.broadcastSSELocked()
	}
}

func (sp *Super) markDirtyLocked() {
	sp.dirty = true
	sp.dirtyGen++
}

// broadcastSSELocked wakes live /api/super/events SSE subscribers for ephemeral
// UI-only state updates (such as router micro-status) without dirtying persisted
// SQLite state or emitting chat/Feishu notifications.
func (sp *Super) broadcastSSELocked() {
	sp.sseGen.Add(1)
	for ch := range sp.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (sp *Super) sseGeneration() uint64 {
	if sp == nil {
		return 0
	}
	return sp.sseGen.Load()
}

func (sp *Super) subscribe() (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	sp.mu.Lock()
	sp.subs[ch] = true
	sp.mu.Unlock()
	return ch, func() { sp.mu.Lock(); delete(sp.subs, ch); sp.mu.Unlock() }
}

func cloneEntry(e *Entry) *Entry {
	if e == nil {
		return nil
	}
	ec := *e
	if e.Re != nil {
		re := *e.Re
		ec.Re = &re
	}
	ec.Options = slices.Clone(e.Options)
	ec.SwitchOptions = slices.Clone(e.SwitchOptions)
	if e.Pick != nil {
		pk := *e.Pick
		ec.Pick = &pk
	}
	ec.Files = slices.Clone(e.Files)
	ec.ReportWorkers = slices.Clone(e.ReportWorkers)
	normalizeEntryReportWorkers(&ec)
	ec.Reactions = cloneEntryReactions(e.Reactions)
	ec.Grounding = cloneEntryGrounding(e.Grounding)
	ec.feishuOriginChain = nil
	return &ec
}

func cloneWorker(w *Worker) *Worker {
	if w == nil {
		return nil
	}
	wc := *w
	wc.WorkspaceHistory = slices.Clone(w.WorkspaceHistory)
	if w.Run != nil {
		r := *w.Run
		wc.Run = &r
	}
	if w.IdleSince != nil {
		ts := *w.IdleSince
		wc.IdleSince = &ts
	}
	return &wc
}

func cloneTimer(tm *Timer) *Timer {
	cp := *tm
	if tm.LastRun != nil {
		at := *tm.LastRun
		cp.LastRun = &at
	}
	if tm.LastTriggeredAt != nil {
		at := *tm.LastTriggeredAt
		cp.LastTriggeredAt = &at
	}
	cp.StandingKeys = slices.Clone(tm.StandingKeys)
	cp.Runs = cloneTimerRuns(tm.Runs)
	return &cp
}

func cloneEntryMap(m map[string]*Entry) map[string]*Entry {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]*Entry, len(m))
	for k, e := range m {
		if e != nil {
			out[k] = cloneEntry(e)
		}
	}
	return out
}

func cloneApprovalTokenMap(m map[string]*approvalToken) map[string]*approvalToken {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]*approvalToken, len(m))
	for k, rec := range m {
		if rec != nil {
			out[k] = cloneApprovalToken(rec)
		}
	}
	return out
}

func cloneStateForFlushFiltered(st *State, cache *flushCache, workerStops map[string]*workerStop) *State {
	if st == nil {
		return nil
	}
	cp := &State{
		routerKV:              cloneStringMap(st.routerKV),
		offWindowAcks:         maps.Clone(st.offWindowAcks),
		offWindowEntries:      cloneEntryMap(st.offWindowEntries),
		pendingApprovalWrites: cloneApprovalTokenMap(st.pendingApprovalWrites),
		approvalPruneBefore:   st.approvalPruneBefore,
		Seq:                   st.Seq,
		ChatRevision:          st.ChatRevision,
		Pinned:                slices.Clone(st.Pinned),
		PinnedTopics:          slices.Clone(st.PinnedTopics),
		ClosedTopics:          cloneStringMap(st.ClosedTopics),
		TopicMeta:             cloneTopicMeta(st.TopicMeta),
		PendingIDs:            slices.Clone(st.PendingIDs),
		LastReadEntryID:       st.LastReadEntryID,
		TopicReadFloor:        st.TopicReadFloor,
		TopicReadCursors:      cloneStringMap(st.TopicReadCursors),
		Settings:              cloneSettingsForFlush(st.Settings),
	}
	var h flushSigHasher
	if st.Triggers != nil {
		cp.Triggers = make([]*Trigger, 0)
		for _, t := range st.Triggers {
			if t == nil {
				continue
			}
			if prev, ok := cache.triggers[t.ID]; ok && prev == h.trigger(t) {
				continue
			}
			tc := *t
			tc.Targets = slices.Clone(t.Targets)
			cp.Triggers = append(cp.Triggers, &tc)
		}
	}
	if st.Threads != nil {
		cp.Threads = make(map[string]*Thread, len(st.Threads))
		for k, th := range st.Threads {
			if th == nil {
				continue
			}
			thc := *th
			thc.Subscribers = slices.Clone(th.Subscribers)
			thc.Triggers = slices.Clone(th.Triggers)
			cp.Threads[k] = &thc
		}
	}
	if st.Workers != nil {
		cp.Workers = make(map[string]*Worker)
		for k, w := range st.Workers {
			if w == nil {
				continue
			}
			if workerStops[k] == nil {
				if prev, ok := cache.workers[k]; ok && prev == h.worker(w) {
					continue
				}
			}
			cp.Workers[k] = cloneWorker(w)
		}
	}
	if st.Entries != nil {
		cp.Entries = make([]*Entry, 0, len(st.Entries))
		for _, e := range st.Entries {
			if e == nil {
				continue
			}
			cp.Entries = append(cp.Entries, cloneEntry(e))
		}
	}
	if st.Dismissed != nil {
		cp.Dismissed = make(map[string]bool, len(st.Dismissed))
		for k, v := range st.Dismissed {
			cp.Dismissed[k] = v
		}
	}
	if st.Timers != nil {
		cp.Timers = make([]*Timer, 0)
		for _, tm := range st.Timers {
			if tm == nil {
				continue
			}
			if prev, ok := cache.timers[tm.ID]; ok && prev == h.timer(tm) {
				continue
			}
			cp.Timers = append(cp.Timers, cloneTimer(tm))
		}
	}
	if len(st.BuiltinTimers) > 0 {
		cp.BuiltinTimers = make(map[string]*Timer, len(st.BuiltinTimers))
		for k, tm := range st.BuiltinTimers {
			if tm != nil {
				cp.BuiltinTimers[k] = cloneTimer(tm)
			}
		}
	}
	if cache.workerTopics == nil || len(cp.Workers) > 0 || cache.workerTopicsCount != len(st.Workers) {
		wt := make(map[string]*topicAgg)
		for _, w := range st.Workers {
			if isTopicAggWorker(w) {
				addTopicAgg(wt, w.Topic, w.CreatedAt, w.Thread, w.Name)
			}
		}
		flat := make(map[string]topicAgg, len(wt))
		for k, a := range wt {
			flat[k] = *a
		}
		cache.workerTopics = flat
		cache.workerTopicsCount = len(st.Workers)
	}
	aggs := make(map[string]*topicAgg, len(cache.workerTopics)+8)
	for k, a := range cache.workerTopics {
		cpAgg := a
		aggs[k] = &cpAgg
	}
	for _, e := range st.Entries {
		if isTopicAggEntry(e) {
			addTopicAgg(aggs, e.Topic, e.At, e.Thread, e.ID)
		}
	}
	cp.flushDelta = &flushStateDelta{
		totalWorkers:  len(st.Workers),
		totalTimers:   len(st.Timers),
		totalTriggers: len(st.Triggers),
		topicAggs:     aggs,
	}
	return cp
}

func cloneStateForFlush(st *State) *State {
	if st == nil {
		return nil
	}
	cp := &State{
		routerKV:              cloneStringMap(st.routerKV),
		offWindowAcks:         maps.Clone(st.offWindowAcks),
		offWindowEntries:      cloneEntryMap(st.offWindowEntries),
		pendingApprovalWrites: cloneApprovalTokenMap(st.pendingApprovalWrites),
		approvalPruneBefore:   st.approvalPruneBefore,
		Seq:                   st.Seq,
		ChatRevision:          st.ChatRevision,
		Pinned:                slices.Clone(st.Pinned),
		PinnedTopics:          slices.Clone(st.PinnedTopics),
		ClosedTopics:          cloneStringMap(st.ClosedTopics),
		TopicMeta:             cloneTopicMeta(st.TopicMeta),
		PendingIDs:            slices.Clone(st.PendingIDs),
		LastReadEntryID:       st.LastReadEntryID,
		TopicReadFloor:        st.TopicReadFloor,
		TopicReadCursors:      cloneStringMap(st.TopicReadCursors),
		Settings:              cloneSettingsForFlush(st.Settings),
	}
	if st.Triggers != nil {
		cp.Triggers = make([]*Trigger, 0, len(st.Triggers))
		for _, t := range st.Triggers {
			if t == nil {
				continue
			}
			tc := *t
			tc.Targets = slices.Clone(t.Targets)
			cp.Triggers = append(cp.Triggers, &tc)
		}
	}
	if st.Threads != nil {
		cp.Threads = make(map[string]*Thread, len(st.Threads))
		for k, th := range st.Threads {
			if th == nil {
				continue
			}
			thc := *th
			thc.Subscribers = slices.Clone(th.Subscribers)
			thc.Triggers = slices.Clone(th.Triggers)
			cp.Threads[k] = &thc
		}
	}
	if st.Workers != nil {
		cp.Workers = make(map[string]*Worker, len(st.Workers))
		for k, w := range st.Workers {
			if w == nil {
				continue
			}
			cp.Workers[k] = cloneWorker(w)
		}
	}
	if st.Entries != nil {
		cp.Entries = make([]*Entry, 0, len(st.Entries))
		for _, e := range st.Entries {
			if e == nil {
				continue
			}
			cp.Entries = append(cp.Entries, cloneEntry(e))
		}
	}
	if st.Dismissed != nil {
		cp.Dismissed = make(map[string]bool, len(st.Dismissed))
		for k, v := range st.Dismissed {
			cp.Dismissed[k] = v
		}
	}
	if st.Timers != nil {
		cp.Timers = make([]*Timer, 0, len(st.Timers))
		for _, tm := range st.Timers {
			if tm == nil {
				continue
			}
			cp.Timers = append(cp.Timers, cloneTimer(tm))
		}
	}
	if len(st.BuiltinTimers) > 0 {
		cp.BuiltinTimers = make(map[string]*Timer, len(st.BuiltinTimers))
		for k, tm := range st.BuiltinTimers {
			if tm != nil {
				cp.BuiltinTimers[k] = cloneTimer(tm)
			}
		}
	}
	return cp
}

func cloneSettingsForFlush(s Settings) Settings {
	s.RouterArgs = slices.Clone(s.RouterArgs)
	s.EngineOverrides = cloneEngineOverrides(s.EngineOverrides)
	s.MorningBrief = cloneRoutineConfig(s.MorningBrief)
	s.WeeklyReview = cloneRoutineConfig(s.WeeklyReview)
	s.StaleFollow = cloneRoutineConfig(s.StaleFollow)
	s.ProactiveCheckin = cloneRoutineConfig(s.ProactiveCheckin)
	if s.AutoUpdate != nil {
		s.AutoUpdate = newBool(*s.AutoUpdate)
	}
	if s.PluginSafeAutoUpdate != nil {
		s.PluginSafeAutoUpdate = newBool(*s.PluginSafeAutoUpdate)
	}
	if s.DelegateDecisionEnabled != nil {
		s.DelegateDecisionEnabled = newBool(*s.DelegateDecisionEnabled)
	}
	if s.DelegateDecisionLabel != nil {
		s.DelegateDecisionLabel = newString(*s.DelegateDecisionLabel)
	}
	return s
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// stateSilentlyChangedSinceSnapshot catches rare in-place mutations that set
// sp.dirty = true directly without bumping sp.dirtyGen via sp.changedLocked()
// (e.g. worker Session/IdleSince updates in super_loop.go or topic backbinding),
// ensuring flush never drops their dirty flag or trims unflushed state.
func stateSilentlyChangedSinceSnapshot(snap, cur *State, saved *flushCache) bool {
	if snap == nil || cur == nil {
		return snap != cur
	}
	expectedWorkers := len(snap.Workers)
	expectedTimers := len(snap.Timers)
	expectedTriggers := len(snap.Triggers)
	if snap.flushDelta != nil {
		expectedWorkers = snap.flushDelta.totalWorkers
		expectedTimers = snap.flushDelta.totalTimers
		expectedTriggers = snap.flushDelta.totalTriggers
	}
	if cur.Seq != snap.Seq ||
		cur.LastReadEntryID != snap.LastReadEntryID ||
		cur.TopicReadFloor != snap.TopicReadFloor ||
		!maps.Equal(cur.TopicReadCursors, snap.TopicReadCursors) ||
		len(cur.Triggers) != expectedTriggers ||
		len(cur.Threads) != len(snap.Threads) ||
		len(cur.Workers) != expectedWorkers ||
		len(cur.Entries) != len(snap.Entries) ||
		len(cur.Timers) != expectedTimers ||
		len(cur.Pinned) != len(snap.Pinned) ||
		!slices.Equal(cur.PinnedTopics, snap.PinnedTopics) ||
		!maps.Equal(cur.ClosedTopics, snap.ClosedTopics) ||
		!topicMetaEqual(cur.TopicMeta, snap.TopicMeta) ||
		len(cur.PendingIDs) != len(snap.PendingIDs) ||
		len(cur.Dismissed) != len(snap.Dismissed) {
		return true
	}
	if snap.flushDelta != nil && saved != nil {
		for name, cw := range cur.Workers {
			if cw == nil {
				continue
			}
			if sw, ok := snap.Workers[name]; ok {
				if cw.Session != sw.Session || !timePtrEqual(cw.IdleSince, sw.IdleSince) || cw.Status != sw.Status || cw.Topic != sw.Topic {
					return true
				}
				continue
			}
			if q, ok := saved.workerQuicks[name]; !ok || !q.matches(cw) {
				return true
			}
		}
	} else {
		for name, sw := range snap.Workers {
			cw := cur.Workers[name]
			if cw == nil || cw.Session != sw.Session || !timePtrEqual(cw.IdleSince, sw.IdleSince) || cw.Status != sw.Status || cw.Topic != sw.Topic {
				return true
			}
		}
	}
	for i, se := range snap.Entries {
		ce := cur.Entries[i]
		if se == nil || ce == nil {
			if se != ce {
				return true
			}
			continue
		}
		if ce.ID != se.ID || ce.Topic != se.Topic || ce.SilentAck != se.SilentAck || !slices.Equal(ce.Reactions, se.Reactions) || ce.clapCount() != se.clapCount() || ce.isDownvoted() != se.isDownvoted() {
			return true
		}
	}
	return false
}

func (sp *Super) flush() {
	_ = sp.flushErr()
}

func (sp *Super) flushErr() error {
	if sp == nil || sp.db == nil {
		return nil
	}
	sp.flushMu.Lock()
	defer sp.flushMu.Unlock()
	return sp.flushLocked(false, nil, nil)
}

// flushLocked persists sp.st to SQLite while the caller holds sp.flushMu (and
// NOT sp.mu). When force is false it skips clean state. Optional mutateSnap
// stages a candidate change onto the flushed snapshot without exposing
// uncommitted state in sp.st, and applyOnSuccess commits that change under
// sp.mu only after the save succeeds.
func (sp *Super) flushLocked(force bool, mutateSnap func(*State), applyOnSuccess func()) error {
	sp.mu.Lock()
	if sp.st == nil || (!force && !sp.dirty) {
		sp.mu.Unlock()
		return nil
	}
	if sp.saved == nil {
		sp.saved = newFlushCache()
	} else {
		sp.saved.ensureMaps()
	}
	saveFn := sp.flushSaveFn
	var snap *State
	if !force && mutateSnap == nil && saveFn == nil && len(sp.saved.workers) > 0 {
		snap = cloneStateForFlushFiltered(sp.st, sp.saved, sp.workerStops)
	} else {
		snap = cloneStateForFlush(sp.st)
	}
	for name, stop := range sp.workerStops {
		if w := sp.st.Workers[name]; w != nil && w.generation == stop.ref.generation && w.stopEpoch == stop.ref.stopEpoch {
			// A hub restart during close uses the last committed lifecycle.
			// Normal pane reconciliation handles a workspace already closed.
			restoreWorkerBeforeStopForFlush(snap.Workers[name], stop)
		}
	}
	if mutateSnap != nil {
		mutateSnap(snap)
	}
	delTimers := slices.Clone(sp.deletedTimers)
	delCount := len(sp.deletedTimers)
	gen := sp.dirtyGen
	snapOffEntries := maps.Clone(sp.st.offWindowEntries)
	snapPendingApprovals := maps.Clone(sp.st.pendingApprovalWrites)
	snapApprovalPruneBefore := sp.st.approvalPruneBefore
	// Non-search maps in sp.saved are exclusively accessed under sp.flushMu.
	// Only sp.saved.search is shared with search_index.go under sp.mu, so pass
	// a snapshot copy and merge newly indexed hashes back under sp.mu after commit.
	workCache := &flushCache{
		kv:                sp.saved.kv,
		triggers:          sp.saved.triggers,
		threads:           sp.saved.threads,
		workers:           sp.saved.workers,
		workerQuicks:      sp.saved.workerQuicks,
		entries:           sp.saved.entries,
		timers:            sp.saved.timers,
		search:            cloneStringMap(sp.saved.search),
		workerTopics:      sp.saved.workerTopics,
		workerTopicsCount: sp.saved.workerTopicsCount,
		topicAggs:         sp.saved.topicAggs,
	}
	if workCache.search == nil {
		workCache.search = map[string]string{}
	}
	sp.mu.Unlock()

	if saveFn == nil {
		saveFn = saveStateCachedWithSearchDelta
	}
	searchDelta, err := saveFn(sp.db, snap, delTimers, workCache)
	if err != nil {
		log.Printf("save state: %v", err)
		return err
	}

	sp.mu.Lock()
	if sp.saved == nil {
		sp.saved = newFlushCache()
	} else {
		sp.saved.ensureMaps()
	}
	for k, v := range searchDelta {
		sp.saved.search[k] = v
	}
	if workCache.topicAggs != nil && sp.saved.topicAggs != nil {
		sp.saved.topicAggs = workCache.topicAggs
	}
	for id, ack := range snap.offWindowAcks {
		if current, ok := sp.st.offWindowAcks[id]; ok && current == ack {
			delete(sp.st.offWindowAcks, id)
		}
	}
	for id, orig := range snapOffEntries {
		if sp.st.offWindowEntries[id] == orig {
			delete(sp.st.offWindowEntries, id)
		}
	}
	for tok, orig := range snapPendingApprovals {
		if sp.st.pendingApprovalWrites[tok] == orig {
			delete(sp.st.pendingApprovalWrites, tok)
		}
	}
	if snapApprovalPruneBefore > 0 && sp.st.approvalPruneBefore == snapApprovalPruneBefore {
		sp.st.approvalPruneBefore = 0
	}
	if delCount > 0 {
		if len(sp.deletedTimers) <= delCount {
			sp.deletedTimers = nil
		} else {
			sp.deletedTimers = append([]string(nil), sp.deletedTimers[delCount:]...)
		}
	}
	if applyOnSuccess != nil {
		applyOnSuccess()
	}
	sp.flushGen++
	if sp.dirtyGen == gen &&
		len(sp.st.offWindowEntries) == 0 &&
		len(sp.st.pendingApprovalWrites) == 0 &&
		sp.st.approvalPruneBefore == 0 &&
		!stateSilentlyChangedSinceSnapshot(snap, sp.st, sp.saved) {
		sp.st.trim() // history beyond the working set stays in SQLite
		sp.saved.prune(sp.st)
		sp.dirty = false
	}
	sp.mu.Unlock()
	return nil
}
