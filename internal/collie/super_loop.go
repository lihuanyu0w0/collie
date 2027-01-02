package collie

import (
	"context"
	"crypto/sha256"
	"log"
	"path/filepath"
	"regexp"
	"sort"
	"sync/atomic"
	"time"
)

// ---------------------------------------------------------------- run loop

func (sp *Super) hubContextLocked() context.Context {
	if sp != nil && sp.runCtx != nil {
		return sp.runCtx
	}
	return context.Background()
}

func (sp *Super) Run(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	sp.mu.Lock()
	sp.runCtx = ctx
	sp.mu.Unlock()
	sp.liveLoopRunning.Store(true)
	defer sp.liveLoopRunning.Store(false)
	// A new build may change the router's instructions: the next session
	// (a handover, a dream, a restart) reads them fresh.
	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router files: %v", err)
	}
	recoverCtx, cancelRecovery := context.WithTimeout(ctx, 3*time.Second)
	sp.recoverActiveDream(recoverCtx)
	cancelRecovery()
	sp.mu.Lock()
	sp.startingRecoveryPending = true
	sp.resumeRouterRetryLocked()
	sp.mu.Unlock()
	if sp.integrations != nil {
		sp.integrations.Start(ctx)
	}
	if sp.peers != nil {
		sp.peers.Start(ctx)
	}
	if sp.plugins != nil {
		sp.plugins.StartWarmup(ctx)
	}
	tick := time.NewTicker(1500 * time.Millisecond)
	defer tick.Stop()
	save := time.NewTicker(2 * time.Second)
	defer save.Stop()
	walTick := time.NewTicker(walPassiveInterval)
	defer walTick.Stop()
	latestCh, unsubLatest := subscribeLatestTag()
	defer unsubLatest()
	autoUpdWakeCh := sp.ensureAutoUpdateWakeCh()
	autoInterval := autoUpdateCheckInterval
	if autoInterval <= 0 {
		autoInterval = time.Minute
	}
	autoUpdTick := time.NewTicker(autoInterval)
	defer autoUpdTick.Stop()
	if sp.s != nil && !sp.s.node {
		ensureLatestLoop()
	}
	// Only one worker pass can be in flight. The Router and flush do not join
	// it until shutdown. Periodic ticks pick up any work it had to yield.
	var workerDone, notifyDone <-chan struct{}
	var herdrRecovered bool
	runTick := func(startWorkers bool) {
		runTickSafely("router", func() { herdrRecovered = sp.tickRouter(ctx) || herdrRecovered })
		if startWorkers && workerDone == nil && ctx.Err() == nil {
			done := make(chan struct{})
			workerDone = done
			go func(recovered bool) {
				defer close(done)
				runTickSafely("workers", func() { sp.tickWorkers(ctx, recovered) })
			}(herdrRecovered)
			herdrRecovered = false
		}
	}
	runTick(true)
	for {
		select {
		case <-ctx.Done():
			if workerDone != nil {
				<-workerDone
			}
			if notifyDone != nil {
				<-notifyDone
			}
			sp.cancelPendingUpdate(false, false)
			sp.stopRouterDebounceTimer()
			sp.cancelAllWorkerRetries()
			sp.cancelAllWorkerOneShotRetires()
			sp.stopWorkerSendResumes()
			sp.cancelAllWorkerSpawns()
			sp.waitTimerChecks()
			sp.cancelRouterRetry()
			// Abort a running index backfill so shutdown never waits on it and a
			// half-built index is never marked complete.
			sp.stopSearchBackfill()
			if sp.feishuOnboard != nil {
				sp.feishuOnboard.Close()
			}
			if sp.wechatOnboard != nil {
				sp.wechatOnboard.Close()
			}
			if sp.integrations != nil {
				sp.integrations.Stop(3 * time.Second)
			}
			if sp.peers != nil {
				sp.peers.Stop(3 * time.Second)
			}
			if sp.plugins != nil {
				sp.plugins.Stop(2 * time.Second)
			}
			sp.flush()
			if sp.s != nil {
				_ = sp.s.seen.flush()
			}
			snapWaitCtx, snapWaitCancel := context.WithTimeout(context.Background(), 10*time.Second)
			sp.waitMemorySnapshots(snapWaitCtx)
			snapWaitCancel()
			sp.waitDBMaintenance()
			if !sp.isDraining() {
				sp.closeReadDB()
			}
			if sp.db != nil {
				_, _ = walCheckpointBounded(context.Background(), sp.db, "TRUNCATE", walCheckpointMaxWait)
			}
			return
		case <-save.C:
			sp.flush()
			if sp.s != nil {
				sp.s.seen.schedulePersist()
			}
			if notifyDone == nil {
				done := make(chan struct{})
				notifyDone = done
				go func() {
					defer close(done)
					runTickSafely("notifications", sp.sendNotifications)
				}()
			}
		case <-workerDone:
			workerDone = nil
		case <-notifyDone:
			notifyDone = nil
		case <-walTick.C:
			now := sp.now()
			if !sp.maybeRunScheduledDBMaintenance(now) {
				sp.startWALCheckpointAsync(now)
			}
		case tag := <-latestCh:
			if sp.s != nil && !sp.s.node {
				sp.s.maybeAutoUpdate(ctx, tag)
			}
		case <-autoUpdWakeCh:
			if sp.s != nil && !sp.s.node {
				sp.s.maybeAutoUpdate(ctx, latestVersion(false))
			}
		case <-autoUpdTick.C:
			if sp.s != nil && !sp.s.node {
				sp.s.maybeAutoUpdate(ctx, latestVersion(false))
			}
			if sp.plugins != nil && sp.plugins.hasDeferredSafeAutoUpdate() && !sp.hasActiveWorkers() {
				sp.plugins.WakeAutoUpdate()
			}
		case <-sp.routerWakeCh:
			runTick(false)
		case <-tick.C:
			runTick(true)
		}
	}
}

func runTickSafely(phase string, run func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("super %s tick panic: %v", phase, r)
		}
	}()
	run()
}

const (
	workerStartGrace              = 8 * time.Second
	workerMissThreshold           = 3
	workerTickBudget              = 4 * time.Second
	workerTickListBudget          = 2 * time.Second
	workerRecoveryListBudget      = 750 * time.Millisecond
	workerSendProbeBudget         = 750 * time.Millisecond
	workerProbeBudget             = 2 * time.Second
	remoteWorkerProbeBudget       = 6 * time.Second
	workerProbeExpiredLogInterval = 30 * time.Second
	workerTickProbeLimit          = 16
	slowWorkerProbe               = 500 * time.Millisecond
)

func isRemoteWorkerTarget(w *Worker, paneID string) bool {
	return workerMachineID(w) != "" || (paneID != "" && !isHubLocalPane(paneID))
}

func (sp *Super) logWorkerProbeExpired(ref workerRef, paneID, stage string, elapsed time.Duration, now time.Time) {
	if sp == nil || ref.name == "" {
		return
	}
	sp.mu.Lock()
	w := sp.activeWorkerForRefLocked(ref)
	if w == nil || sp.workerStopLocked(w) != nil {
		sp.mu.Unlock()
		return
	}
	if sp.workerProbeExpiredAt == nil {
		sp.workerProbeExpiredAt = map[string]map[string]time.Time{}
	}
	stages := sp.workerProbeExpiredAt[ref.name]
	if stages == nil {
		stages = map[string]time.Time{}
		sp.workerProbeExpiredAt[ref.name] = stages
	}
	if last := stages[stage]; !last.IsZero() && !now.Before(last) && now.Sub(last) < workerProbeExpiredLogInterval {
		sp.mu.Unlock()
		return
	}
	stages[stage] = now
	sp.mu.Unlock()
	log.Printf("worker %s: %s probe expired after %s (pane=%s)", ref.name, stage, elapsed.Round(time.Millisecond), paneID)
}

type superTickStats struct {
	priorityDeliveries atomic.Uint64
	probeYields        atomic.Uint64
	slowProbes         atomic.Uint64
	slowProbeNanos     atomic.Uint64
}

type liveAgent struct {
	Name          string
	Pane          string
	Workspace     string
	Status        string
	Ready         bool
	Kind          string
	Session       string
	TerminalTitle string
	LaunchPending bool
	StateSeq      uint64
	cwd           string
}

var uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// sessionID is what an agent's conversation is resumed by. herdr gives some
// (Codex) as the path of their log, whose name ends in the id.
func sessionID(kind, value string) string {
	if kind != "path" {
		return value
	}
	ids := uuidRe.FindAllString(filepath.Base(value), -1)
	if len(ids) == 0 {
		return ""
	}
	return ids[len(ids)-1]
}

func (sp *Super) liveAgents(ctx context.Context) (map[string]liveAgent, bool) {
	live, _, ok := sp.liveAgentsWithStatus(ctx)
	return live, ok
}

func (sp *Super) liveAgentsWithStatus(ctx context.Context) (map[string]liveAgent, map[string]bool, bool) {
	live, _, answered, ok := sp.liveSnapshot(ctx)
	return live, answered, ok
}

func (sp *Super) liveSnapshot(ctx context.Context) (map[string]liveAgent, map[string]liveAgent, map[string]bool, bool) {
	live, byPane, _, answered, ok := sp.liveSnapshotWithRouters(ctx)
	return live, byPane, answered, ok
}

func (sp *Super) liveSnapshotWithRouters(ctx context.Context) (map[string]liveAgent, map[string]liveAgent, []liveAgent, map[string]bool, bool) {
	if sp.s == nil || sp.s.herdr == nil {
		return nil, nil, nil, nil, false
	}
	list, answered, err := sp.s.herdr.AgentsWithStatus(ctx)
	if err != nil {
		return nil, nil, nil, answered, false
	}
	m, byPane, routerCandidates := sp.liveAgentsFromList(ctx, list)
	return m, byPane, routerCandidates, answered, true
}

func (sp *Super) liveAgentsFromList(_ context.Context, list []Agent) (map[string]liveAgent, map[string]liveAgent, []liveAgent) {
	sp.s.recordLiveHerdrSessions(list)
	live, byPane, candidates := indexLiveAgents(list, func(a liveAgent) liveAgent { return sp.resolveLiveSession(a, true) })
	sp.selectLiveRouter(live, candidates)
	sp.recordLiveDigest(live, byPane)
	return live, byPane, candidates
}

func computeAllLiveDigest(live, byPane map[string]liveAgent) [16]byte {
	h := sha256.New()
	writeAgent := func(prefix, key string, a liveAgent) {
		h.Write([]byte(prefix))
		h.Write([]byte(key))
		h.Write([]byte{0})
		h.Write([]byte(a.Name))
		h.Write([]byte{0})
		h.Write([]byte(a.Pane))
		h.Write([]byte{0})
		h.Write([]byte(a.Workspace))
		h.Write([]byte{0})
		h.Write([]byte(a.Status))
		h.Write([]byte{0})
		h.Write([]byte(a.Kind))
		h.Write([]byte{0})
		h.Write([]byte(a.Session))
		h.Write([]byte{0})
		if a.Ready {
			h.Write([]byte{'1'})
		} else {
			h.Write([]byte{'0'})
		}
		if a.LaunchPending {
			h.Write([]byte{'1'})
		} else {
			h.Write([]byte{'0'})
		}
		h.Write([]byte{0})
		h.Write([]byte(a.TerminalTitle))
		h.Write([]byte{'\n'})
	}
	if len(live) > 0 {
		keys := make([]string, 0, len(live))
		for k := range live {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			writeAgent("L:", k, live[k])
		}
	}
	if len(byPane) > 0 {
		keys := make([]string, 0, len(byPane))
		for k := range byPane {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			writeAgent("P:", k, byPane[k])
		}
	}
	var out [16]byte
	copy(out[:], h.Sum(nil)[:16])
	return out
}

func (sp *Super) currentLiveDigestGen() uint64 {
	if sp == nil {
		return 0
	}
	sp.liveMu.Lock()
	gen := sp.liveDigestGen
	sp.liveMu.Unlock()
	return gen
}

func (sp *Super) recordLiveDigest(live, byPane map[string]liveAgent) [16]byte {
	return sp.recordLiveDigestAt(live, byPane, sp.now(), 0, false)
}

func (sp *Super) recordLiveDigestAt(live, byPane map[string]liveAgent, at time.Time, expectedGen uint64, checkGen bool) [16]byte {
	digest := computeAllLiveDigest(live, byPane)
	if sp == nil {
		return digest
	}
	lr, alive := live[routerName]
	sp.liveMu.Lock()
	if checkGen && sp.liveDigestGen != expectedGen {
		sp.liveMu.Unlock()
		return digest
	}
	sp.lastLiveDigest = digest
	sp.lastRouterAlive = alive
	sp.lastRouterStatus = lr.Status
	sp.lastRouterPane = lr.Pane
	sp.lastRouterSession = lr.Session
	sp.lastRouterKind = lr.Kind
	sp.lastLiveAt = at
	sp.hasLastLive = true
	sp.liveDigestGen++
	sp.liveMu.Unlock()
	return digest
}

// syncRouterLiveDigest keeps router live status aligned between tickRouter and
// the full fleet digest so router status transitions invalidate stale 304
// caches immediately even without an SSE subscriber.
func (sp *Super) syncRouterLiveDigest(router liveAgent, alive bool) {
	if sp == nil {
		return
	}
	sp.liveMu.Lock()
	defer sp.liveMu.Unlock()
	changed := sp.lastRouterAlive != alive || sp.lastRouterStatus != router.Status ||
		(alive && (sp.lastRouterPane != router.Pane || sp.lastRouterSession != router.Session || sp.lastRouterKind != router.Kind))
	if changed {
		sp.lastRouterAlive = alive
		sp.lastRouterStatus = router.Status
		sp.lastRouterPane = router.Pane
		sp.lastRouterSession = router.Session
		sp.lastRouterKind = router.Kind
		sp.hasLastLive = false
		sp.liveDigestGen++
	}
}

func (sp *Super) recordTickWorkersLiveDigest(list []Agent, probedByPane map[string]liveAgent, snapAt time.Time, expectedGen uint64) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil {
		return
	}
	h := sp.s.herdr
	live, byPane, candidates := indexLiveAgents(list, func(a liveAgent) liveAgent {
		if p, ok := probedByPane[a.Pane]; ok && p.Pane == a.Pane {
			if p.Status != "" {
				a.Status = p.Status
			}
			if p.Session != "" {
				a.Session = p.Session
			}
		}
		a.Status = h.cachedScreenStatus(a.Pane, a.Status, a.Kind)
		return sp.resolveLiveSession(a, false)
	})
	for pane, a := range byPane {
		if a.Name == "" {
			if st := h.cachedScreenStatus(a.Pane, a.Status, a.Kind); st != a.Status {
				a.Status = st
				byPane[pane] = a
			}
		}
	}
	sp.selectLiveRouter(live, candidates)
	sp.recordLiveDigestAt(live, byPane, snapAt, expectedGen, true)
}

func (sp *Super) freshLiveDigest(now time.Time, maxAge time.Duration) ([16]byte, bool) {
	digest, _, _, ok := sp.freshLiveDigestWithRouter(now, maxAge)
	return digest, ok
}

func (sp *Super) freshLiveDigestWithRouter(now time.Time, maxAge time.Duration) ([16]byte, bool, string, bool) {
	if sp == nil {
		return [16]byte{}, false, "", false
	}
	sp.liveMu.Lock()
	defer sp.liveMu.Unlock()
	if !sp.hasLastLive {
		return [16]byte{}, false, "", false
	}
	if maxAge > 0 && (now.Sub(sp.lastLiveAt) >= maxAge || now.Before(sp.lastLiveAt)) {
		return [16]byte{}, false, "", false
	}
	return sp.lastLiveDigest, sp.lastRouterAlive, sp.lastRouterStatus, true
}

func indexLiveAgents(list []Agent, resolve func(liveAgent) liveAgent) (map[string]liveAgent, map[string]liveAgent, []liveAgent) {
	live := make(map[string]liveAgent, len(list))
	byPane := make(map[string]liveAgent, len(list))
	var candidates []liveAgent
	for _, a := range list {
		la := liveAgent{
			Name:          deref(a.Name),
			Pane:          a.PaneID,
			Workspace:     a.WorkspaceID,
			Status:        a.AgentStatus,
			Ready:         a.Ready,
			Kind:          deref(a.Agent),
			TerminalTitle: a.TerminalTitle,
			LaunchPending: a.LaunchPending,
			StateSeq:      a.StateSeq,
			cwd:           deref(a.Cwd),
		}
		// Router and Dream are strictly Hub-local system sessions.
		if isHubSystemName(la.Name) && !isHubLocalPane(la.Pane) {
			continue
		}
		if a.Session != nil {
			la.Session = sessionID(a.Session.Kind, a.Session.Value)
		}
		if resolve != nil && la.Name != "" {
			la = resolve(la)
		}
		if la.Pane != "" {
			byPane[la.Pane] = la
		}
		if la.Name == routerName {
			candidates = append(candidates, la)
		} else if la.Name != "" {
			live[la.Name] = la
		}
	}
	return live, byPane, candidates
}

func (sp *Super) resolveLiveSession(a liveAgent, waitForTitles bool) liveAgent {
	if a.Session != "" || a.Pane == "" || a.Kind == "" || a.Name == "" {
		return a
	}
	local, machine := split(a.Pane)
	if machine != "" {
		a.Session = sp.s.machineTitles(machine, waitForTitles)[local].Session
		return a
	}
	if waitForTitles && a.Kind != "claude" {
		a.Session = sp.s.machineTitles("", true)[local].Session
		if a.Session != "" || a.Kind == "agy" || a.Kind == "antigravity" {
			return a
		}
	}
	switch a.Kind {
	case "claude":
		if path, _ := sp.s.findTranscript(a.Kind, "", "", local, a.cwd); path != "" {
			a.Session = claudeSessionID(path)
		}
	case "codex":
		if !waitForTitles {
			a.Session, _ = sp.s.codexSessionFromAgentTitle(Agent{PaneID: local, TerminalTitle: a.TerminalTitle, Cwd: &a.cwd})
		}
		if a.Session == "" {
			if path, _ := sp.s.findTranscript(a.Kind, "", "", local, a.cwd); path != "" {
				a.Session = codexSessionID(path)
			}
		}
	case "agy", "antigravity":
		if path, _ := sp.s.findTranscript("agy", "", "", local, a.cwd); path != "" {
			a.Session = filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(path))))
		}
	default:
		if meta, ok := readACPPaneMeta(sp.s.bridgeTranscriptDir(a.Kind), local); ok {
			a.Session = meta.SessionID
		}
	}
	return a
}

func (sp *Super) selectLiveRouter(live map[string]liveAgent, candidates []liveAgent) {
	if len(candidates) == 1 {
		live[routerName] = candidates[0]
	} else if len(candidates) > 1 {
		winner, _ := sp.partitionRouterCandidates(candidates)
		if winner.Pane != "" {
			live[routerName] = winner
			sp.s.herdr.Remember(winner.Pane, routerName)
		}
	}
}

func (sp *Super) routerTickSnapshot(ctx context.Context) (map[string]liveAgent, []liveAgent, bool) {
	if sp.s == nil || sp.s.herdr == nil {
		return nil, nil, false
	}
	list, _, err := sp.s.herdr.listAgents(ctx, true, false)
	if err != nil {
		return nil, nil, false
	}
	sp.s.recordLiveSessionIDs(list, false)
	all, _, candidates := indexLiveAgents(list, nil)
	live := make(map[string]liveAgent, 2)
	for i, a := range candidates {
		a.Status = sp.s.herdr.screenStatus(ctx, a.Pane, a.Status, a.Kind)
		candidates[i] = sp.resolveLiveSession(a, false)
	}
	if a, ok := all[dreamName]; ok {
		a.Status = sp.s.herdr.screenStatus(ctx, a.Pane, a.Status, a.Kind)
		live[dreamName] = sp.resolveLiveSession(a, false)
	}
	sp.selectLiveRouter(live, candidates)
	return live, candidates, ctx.Err() == nil
}

// partitionRouterCandidates selects the canonical router winner among multiple
// local router panes, demoting already-handed-over and stale handover panes so
// duplicate router panes never hijack routing. Must be called WITHOUT sp.mu.
func (sp *Super) partitionRouterCandidates(candidates []liveAgent) (winner liveAgent, obsolete []liveAgent) {
	if len(candidates) == 0 {
		return liveAgent{}, nil
	}
	ended := make([]bool, len(candidates))
	for i, c := range candidates {
		if c.Session != "" && sp.isEndedRouterSession(c.Kind, c.Session) {
			ended[i] = true
		}
	}

	sp.mu.Lock()
	var hCopy *handover
	if sp.handover != nil {
		cp := *sp.handover
		hCopy = &cp
	}
	needPersistedHandover := hCopy == nil && (!sp.activeHandoverLoaded || sp.activeHandoverPresent)
	var canonCopy *routerCanonicalState
	if c := sp.routerCanonicalLocked(); c != nil {
		cp := *c
		canonCopy = &cp
	}
	verified := make(map[string]bool, len(sp.bypassVerified))
	for k, v := range sp.bypassVerified {
		verified[k] = v
	}
	sp.mu.Unlock()

	if needPersistedHandover {
		if hm, ok := sp.maybeLoadActiveHandover(); ok {
			hCopy = hm.toHandover()
		}
	}

	bestIdx := -1
	bestScore := -1
	for i, c := range candidates {
		if ended[i] {
			continue
		}
		score := 1000
		if hCopy == nil || !hCopy.matchesPaneOrSession(c.Pane, c.Kind, c.Session) {
			score += 500
		}
		if canonCopy != nil {
			if canonCopy.PaneID != "" && c.Pane == canonCopy.PaneID {
				score += 200
			}
			if canonCopy.Session != "" && c.Session != "" && c.Session == canonCopy.Session {
				score += 150
			}
		}
		if verified[c.Pane] {
			score += 80
		}
		if c.Ready {
			score += 20
		}
		if c.Status != "" && c.Status != "unknown" {
			score += 10
		}
		score += i
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}

	if bestIdx >= 0 {
		winner = candidates[bestIdx]
	}
	for i, c := range candidates {
		if i == bestIdx {
			continue
		}
		obsolete = append(obsolete, c)
	}
	return winner, obsolete
}
