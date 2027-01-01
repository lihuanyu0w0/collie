package collie

import (
	"context"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Get returns the current cached snapshot immediately (0ms non-blocking).
// When the cache is missing or stale (> 3m or past a window reset), it starts a
// background singleflight refresh unless syncMode is true.
func (qm *quotaManager) Get(ctx context.Context, syncMode bool) QuotaSnapshot {
	qm.mu.Lock()
	qm.ensureLoadedLocked()
	now := qm.now()
	stale := qm.isStaleLocked(now)
	if !stale {
		snap := qm.viewLocked(now)
		qm.mu.Unlock()
		qm.attachUsage(&snap, now, true)
		return snap
	}
	if syncMode {
		qm.mu.Unlock()
		return qm.runAllSingleflight(ctx)
	}
	if qm.inFlight == nil {
		fl := &quotaFlight{done: make(chan struct{})}
		qm.inFlight = fl
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), qm.getAllRefreshTimeout())
			defer cancel()
			qm.executeAllRefresh(bgCtx, fl)
		}()
	}
	snap := qm.viewLocked(now)
	snap.Stale = true
	snap.Refreshing = true
	qm.mu.Unlock()
	qm.attachUsage(&snap, now, false)
	return snap
}

// Refresh forces a singleflight refresh subject to the 30s manual cooldown.
// Within cooldown, returns the current cached snapshot with refresh_cooldown_sec
// without spawning subprocesses.
func (qm *quotaManager) Refresh(ctx context.Context) QuotaSnapshot {
	qm.mu.Lock()
	qm.ensureLoadedLocked()
	now := qm.now()
	if rem := qm.cooldownRemainingLocked(now); rem > 0 && qm.fetchedAt.After(time.Time{}) {
		snap := qm.viewLocked(now)
		snap.RefreshCooldownSec = rem
		qm.mu.Unlock()
		qm.attachUsage(&snap, now, true)
		return snap
	}
	qm.lastManualAt = now
	qm.mu.Unlock()

	snap := qm.runAllSingleflight(ctx)
	qm.mu.Lock()
	snap.RefreshCooldownSec = qm.cooldownRemainingLocked(qm.now())
	qm.mu.Unlock()
	return snap
}

// OnWorkerSettled refreshes quota for the settled worker kind without blocking
// the caller. Codex and Claude try 0ms local reads first; Antigravity and local
// plugins are debounced to at least quotaWorkerDebounce (5m) between automatic probes.
func (qm *quotaManager) OnWorkerSettled(kind string) {
	k := normalizeQuotaKind(kind)
	if k == "" {
		return
	}
	qm.tokenUsage.TriggerAsync(qm.nowTime(), qm.notifyAsync)
	qm.mu.Lock()
	qm.ensureLoadedLocked()
	now := qm.now()
	_, isBuiltin := qm.collectors[k]
	if !isBuiltin && qm.pluginCollectOne == nil && qm.effectivePluginManager() == nil {
		qm.mu.Unlock()
		return
	}
	// Fast 0ms local path for codex/claude, or debounced CLI/plugin probe for agy/codex/plugins.
	lastAuto := qm.lastWorkerRefresh[k]
	canProbeCLI := now.Sub(lastAuto) >= qm.workerDebounce
	if (k == "agy" || !isBuiltin) && !canProbeCLI {
		qm.mu.Unlock()
		return
	}
	if qm.agentFlights[k] != nil || qm.inFlight != nil {
		qm.mu.Unlock()
		return
	}
	fl := &quotaFlight{done: make(chan struct{})}
	qm.agentFlights[k] = fl
	if canProbeCLI {
		qm.lastWorkerRefresh[k] = now
	}
	qm.mu.Unlock()

	go func() {
		defer func() {
			qm.mu.Lock()
			if qm.agentFlights[k] == fl {
				delete(qm.agentFlights, k)
			}
			close(fl.done)
			qm.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), qm.getWorkerRefreshTimeout())
		defer cancel()
		if !isBuiltin {
			start := time.Now()
			pr, ok := qm.collectPluginOne(ctx, k, true)
			attempts := 1
			if ok && pr.TimedOut && pr.ProbeFailed && !pr.HasQuota && ctx.Err() == nil {
				if qm.sleepRetryBackoff(ctx) {
					attempts = 2
					rctx, rcancel := context.WithTimeout(ctx, qm.getRetryTimeout())
					pr, ok = qm.collectPluginOne(rctx, k, true)
					rcancel()
				}
			}
			if !ok || !pr.HasQuota {
				return
			}
			keptCache := qm.mergeAgentResult(pr.Quota.Kind, pr.Quota)
			log.Printf("quota collect trigger=worker kind=%s status=%s source=%s dur=%s attempts=%d timed_out=%v kept_cache=%v",
				pr.Quota.Kind, pr.Quota.Status, pr.Quota.Source, time.Since(start).Round(time.Millisecond), attempts, pr.TimedOut, keptCache)
			return
		}
		var (
			res      AgentQuota
			dur      time.Duration
			attempts int
			timedOut bool
		)
		switch k {
		case "codex":
			if local, ok := qm.collectCodexRolloutOnly(); ok {
				res, attempts = local, 1
			} else if canProbeCLI {
				res, dur, attempts, timedOut = qm.runCollectorWithRetry(ctx, k, qm.collectors[k])
			} else {
				return
			}
		case "claude":
			if local, ok := qm.collectClaudeLocalOnly(); ok {
				res, attempts = local, 1
			} else if canProbeCLI {
				res, dur, attempts, timedOut = qm.runCollectorWithRetry(ctx, k, qm.collectors[k])
			} else {
				return
			}
		default:
			res, dur, attempts, timedOut = qm.runCollectorWithRetry(ctx, k, qm.collectors[k])
		}
		if res.Kind == "" {
			return
		}
		keptCache := qm.mergeAgentResult(k, res)
		log.Printf("quota collect trigger=worker kind=%s status=%s source=%s dur=%s attempts=%d timed_out=%v kept_cache=%v",
			k, res.Status, res.Source, dur.Round(time.Millisecond), attempts, timedOut, keptCache)
	}()
}

func (qm *quotaManager) runAllSingleflight(ctx context.Context) QuotaSnapshot {
	qm.mu.Lock()
	qm.ensureLoadedLocked()
	if fl := qm.inFlight; fl != nil {
		qm.mu.Unlock()
		select {
		case <-fl.done:
		case <-ctx.Done():
		}
		qm.mu.Lock()
		now := qm.now()
		snap := qm.viewLocked(now)
		qm.mu.Unlock()
		qm.attachUsage(&snap, now, false)
		return snap
	}
	fl := &quotaFlight{done: make(chan struct{})}
	qm.inFlight = fl
	qm.mu.Unlock()

	// Run with a bounded context decoupled from short client disconnects so
	// singleflight completes cleanly, while still respecting caller cancellation.
	runCtx, cancel := context.WithTimeout(context.Background(), qm.getAllRefreshTimeout())
	done := make(chan struct{})
	go func() {
		defer cancel()
		defer close(done)
		qm.executeAllRefresh(runCtx, fl)
	}()

	select {
	case <-done:
	case <-ctx.Done():
	}

	qm.mu.Lock()
	now := qm.now()
	snap := qm.viewLocked(now)
	qm.mu.Unlock()
	qm.attachUsage(&snap, now, false)
	return snap
}

func isQuotaTimeoutResult(ag AgentQuota) bool {
	if ag.timedOut {
		return true
	}
	if ag.Status != "error" {
		return false
	}
	low := strings.ToLower(ag.Note)
	return strings.Contains(low, "timeout") || strings.Contains(low, "timed out") ||
		strings.Contains(low, "deadline") || strings.Contains(ag.Note, "超时")
}

func (qm *quotaManager) sleepRetryBackoff(ctx context.Context) bool {
	delay := qm.getRetryBackoff()
	if delay <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (qm *quotaManager) runCollectorWithRetry(ctx context.Context, kind string, collect quotaCollectorFunc) (AgentQuota, time.Duration, int, bool) {
	start := time.Now()
	res := collect(ctx)
	attempts := 1
	timedOut := isQuotaTimeoutResult(res)
	if res.Status == "error" && timedOut && !res.fromBackoff && ctx.Err() == nil {
		log.Printf("quota collect retry kind=%s attempt=1 dur=%s timed_out=true", kind, time.Since(start).Round(time.Millisecond))
		if qm.sleepRetryBackoff(ctx) {
			attempts = 2
			rctx, cancel := context.WithTimeout(ctx, qm.getRetryTimeout())
			retryRes := collect(rctx)
			cancel()
			if retryRes.Kind != "" {
				res = retryRes
			}
			timedOut = isQuotaTimeoutResult(res)
		}
	}
	return res, time.Since(start), attempts, timedOut
}

func (qm *quotaManager) executeAllRefresh(ctx context.Context, fl *quotaFlight) {
	defer func() {
		qm.mu.Lock()
		if qm.inFlight == fl {
			qm.inFlight = nil
		}
		close(fl.done)
		qm.mu.Unlock()
	}()

	installed := qm.detect()

	type collectOutcome struct {
		agent    AgentQuota
		dur      time.Duration
		attempts int
		timedOut bool
	}
	outcomes := make([]collectOutcome, len(installed))
	var pluginResults []pluginQuotaProbeResult

	var wg sync.WaitGroup
	for i, k := range installed {
		fn, ok := qm.collectors[k]
		if !ok {
			continue
		}
		wg.Add(1)
		go func(idx int, kind string, collect quotaCollectorFunc) {
			defer wg.Done()
			ag, dur, attempts, timedOut := qm.runCollectorWithRetry(ctx, kind, collect)
			outcomes[idx] = collectOutcome{agent: ag, dur: dur, attempts: attempts, timedOut: timedOut}
		}(i, k, fn)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		pluginResults = qm.collectPlugins(ctx, true)
		// Perform 1 short retry for timed-out local plugin probes.
		for i := range pluginResults {
			pr := pluginResults[i]
			if !pr.TimedOut || !pr.ProbeFailed || pr.HasQuota || ctx.Err() != nil {
				continue
			}
			log.Printf("quota collect retry kind=%s source=plugin attempt=1 dur=%s timed_out=true", pr.Kind, pr.Duration.Round(time.Millisecond))
			if !qm.sleepRetryBackoff(ctx) {
				break
			}
			rctx, cancel := context.WithTimeout(ctx, qm.getRetryTimeout())
			retried, ok := qm.collectPluginOne(rctx, pr.Kind, true)
			cancel()
			if ok {
				retried.Duration += pr.Duration
				pluginResults[i] = retried
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		if qm.tokenUsage != nil {
			tctx, tcancel := context.WithTimeout(ctx, qm.tokenUsage.effectiveScanTimeout())
			defer tcancel()
			_ = qm.tokenUsage.Refresh(tctx)
		}
	}()
	wg.Wait()

	now := qm.now().UTC()
	qm.mu.Lock()
	prevByKind := make(map[string]AgentQuota, len(qm.snapshot.Agents))
	for _, a := range qm.snapshot.Agents {
		prevByKind[a.Kind] = a
	}

	type pendingEntry struct {
		cur      AgentQuota
		dur      time.Duration
		attempts int
		timedOut bool
	}
	byKind := make(map[string]int, len(outcomes)+len(pluginResults))
	pending := make([]pendingEntry, 0, len(outcomes)+len(pluginResults))

	for _, oc := range outcomes {
		if oc.agent.Kind == "" {
			continue
		}
		byKind[oc.agent.Kind] = len(pending)
		pending = append(pending, pendingEntry{
			cur:      oc.agent,
			dur:      oc.dur,
			attempts: oc.attempts,
			timedOut: oc.timedOut,
		})
	}

	for _, pr := range pluginResults {
		if pr.HasQuota && pr.Quota.Kind != "" {
			if idx, exists := byKind[pr.Quota.Kind]; exists {
				// Allow a plugin returning live numeric quota to enrich a degraded/optin/external/error built-in entry,
				// while always preserving associated agent_kinds across plugins sharing the same quota kind.
				existing := pending[idx].cur
				mergedKinds := mergeQuotaAgentKinds(pr.Quota.Kind, existing.AgentKinds, pr.Quota.AgentKinds)
				if (existing.Status != "ok" || len(existing.Pools) == 0) && pr.Quota.Status == "ok" && len(pr.Quota.Pools) > 0 {
					next := pr.Quota
					next.AgentKinds = mergedKinds
					pending[idx] = pendingEntry{cur: next, dur: pr.Duration, attempts: 1, timedOut: pr.TimedOut}
				} else {
					pending[idx].cur.AgentKinds = mergedKinds
				}
				continue
			}
			byKind[pr.Quota.Kind] = len(pending)
			pending = append(pending, pendingEntry{cur: pr.Quota, dur: pr.Duration, attempts: 1, timedOut: pr.TimedOut})
			continue
		}
		if pr.ProbeFailed && pr.Kind != "" {
			if _, exists := byKind[pr.Kind]; exists {
				continue
			}
			if prev, hadPrev := prevByKind[pr.Kind]; hadPrev && prev.Source == "plugin" && prev.Status == "ok" && len(prev.Pools) > 0 {
				errNote := orStr(pr.ErrNote, "读取插件额度超时")
				byKind[pr.Kind] = len(pending)
				pending = append(pending, pendingEntry{
					cur: AgentQuota{
						Kind:       pr.Kind,
						Name:       orStr(prev.Name, pr.Name),
						Status:     "error",
						Source:     "plugin",
						UpdatedAt:  now.Format(time.RFC3339),
						Note:       errNote,
						AgentKinds: slices.Clone(prev.AgentKinds),
						timedOut:   pr.TimedOut,
					},
					dur:      pr.Duration,
					attempts: 1,
					timedOut: pr.TimedOut,
				})
			}
		}
	}

	declaredKinds := qm.declaredAgentKindsByQuotaKind()
	merged := make([]AgentQuota, 0, len(pending))
	for _, pe := range pending {
		if extra := declaredKinds[pe.cur.Kind]; len(extra) > 0 {
			pe.cur.AgentKinds = mergeQuotaAgentKinds(pe.cur.Kind, pe.cur.AgentKinds, extra)
		}
		reconciled, keptCache := reconcileQuotaAgent(prevByKind[pe.cur.Kind], pe.cur, now)
		if extra := declaredKinds[reconciled.Kind]; len(extra) > 0 {
			reconciled.AgentKinds = mergeQuotaAgentKinds(reconciled.Kind, reconciled.AgentKinds, extra)
		}
		merged = append(merged, reconciled)
		log.Printf("quota collect trigger=all kind=%s status=%s source=%s dur=%s attempts=%d timed_out=%v kept_cache=%v",
			reconciled.Kind, reconciled.Status, reconciled.Source, pe.dur.Round(time.Millisecond), pe.attempts, pe.timedOut, keptCache)
	}
	sortAgentQuotas(merged)

	qm.snapshot = QuotaSnapshot{
		UpdatedAt: now.Format(time.RFC3339),
		Agents:    merged,
	}
	qm.fetchedAt = now
	qm.saveDiskLocked()
	qm.notifyLocked()
	qm.mu.Unlock()
}

func (qm *quotaManager) mergeAgentResult(kind string, cur AgentQuota) bool {
	if cur.Kind == "" {
		return false
	}
	now := qm.now().UTC()
	qm.mu.Lock()
	defer qm.mu.Unlock()
	qm.ensureLoadedLocked()
	idx := -1
	for i, a := range qm.snapshot.Agents {
		if a.Kind == kind {
			idx = i
			break
		}
	}
	var prev AgentQuota
	if idx >= 0 {
		prev = qm.snapshot.Agents[idx]
	}
	declaredKinds := qm.declaredAgentKindsByQuotaKind()
	if cur.Source == "plugin" && prev.Source == "plugin" {
		cur.AgentKinds = mergeQuotaAgentKinds(cur.Kind, prev.AgentKinds, cur.AgentKinds, declaredKinds[cur.Kind])
	} else if len(cur.AgentKinds) > 0 || len(declaredKinds[cur.Kind]) > 0 {
		cur.AgentKinds = mergeQuotaAgentKinds(cur.Kind, cur.AgentKinds, declaredKinds[cur.Kind])
	}
	next, keptCache := reconcileQuotaAgent(prev, cur, now)
	if idx >= 0 {
		qm.snapshot.Agents[idx] = next
	} else {
		qm.snapshot.Agents = append(qm.snapshot.Agents, next)
		sortAgentQuotas(qm.snapshot.Agents)
	}
	qm.snapshot.UpdatedAt = now.Format(time.RFC3339)
	qm.fetchedAt = now
	qm.saveDiskLocked()
	qm.notifyLocked()
	return keptCache
}

// reconcileQuotaAgent preserves previous valid pools on transient errors so a
// CLI or plugin timeout never wipes known quota numbers, while explicitly
// flagging the preserved cache as stale.
func reconcileQuotaAgent(prev, cur AgentQuota, now time.Time) (AgentQuota, bool) {
	if cur.UpdatedAt == "" {
		cur.UpdatedAt = now.Format(time.RFC3339)
	}
	if cur.Status == "error" && prev.Status == "ok" && len(prev.Pools) > 0 {
		kept := cloneAgentQuota(prev)
		kept.Stale = true
		if kept.Note == "" {
			if isQuotaTimeoutResult(cur) {
				kept.Note = "最近刷新超时，保留上次缓存"
			} else {
				kept.Note = "最近刷新失败，保留上次缓存"
			}
		}
		return kept, true
	}
	if cur.Status == "ok" {
		cur.Stale = false
	}
	return cur, false
}

func sortAgentQuotas(agents []AgentQuota) {
	sort.SliceStable(agents, func(i, j int) bool {
		ri, rj := quotaKindRank(agents[i].Kind), quotaKindRank(agents[j].Kind)
		if ri != rj {
			return ri < rj
		}
		return agents[i].Kind < agents[j].Kind
	})
}

func quotaKindRank(kind string) int {
	for i, k := range quotaAgentOrder {
		if k == kind {
			return i
		}
	}
	return len(quotaAgentOrder) + 1
}

func normalizeQuotaKind(kind string) string {
	low := strings.ToLower(strings.TrimSpace(kind))
	switch low {
	case "agy", "antigravity":
		return "agy"
	case "codex":
		return "codex"
	case "claude":
		return "claude"
	case "cursor", "cursor-agent":
		return "cursor"
	default:
		if low != "" && pluginIDRe.MatchString(low) && !pluginReservedID[low] {
			return low
		}
		return ""
	}
}
