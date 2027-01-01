package collie

import (
	"context"
	"fmt"
	"strings"
	"time"
)

func (sp *Super) reconcileWorkersTickLocked(live, liveByPane map[string]liveAgent, answered map[string]bool, snapAt, now time.Time, plan *tickPlan) {
	for _, w := range sp.st.Workers {
		sp.reconcileWorkerTickLocked(w, live, liveByPane, answered, snapAt, now, plan)
	}
}

func workerPaneMatches(w *Worker, a liveAgent, machine string, restoring bool) bool {
	if a.Pane == w.PaneID {
		return a.Pane != ""
	}
	if a.Pane == "" || machineOf(a.Pane) != machine {
		return false
	}
	if w.WorkspaceID != "" && w.WorkspaceID == a.Workspace {
		return true
	}
	if w.Session != "" && w.Session == a.Session {
		return true
	}
	// A restored local CLI can appear in a new workspace before reporting
	// a session. Keep this recovery path scoped to the same engine.
	return restoring && machine == "" && (w.Session == "" || a.Session == "") &&
		a.Kind != "" && canonicalSessionKind(a.Kind) == canonicalSessionKind(w.Kind)
}

func (sp *Super) reconcileWorkerTickLocked(w *Worker, live, liveByPane map[string]liveAgent, answered map[string]bool, snapAt, now time.Time, plan *tickPlan) {
	if w == nil || sp.isQuarantinedWorkerLocked(w) || sp.workerStopLocked(w) != nil {
		return
	}
	readyAt := sp.workerReadyAt[w.Name]
	if (!snapAt.IsZero() && (snapAt.Before(w.CreatedAt) || snapAt.Before(w.bindingAt))) || snapAt.Before(readyAt) {
		delete(live, w.Name)
		return
	}
	wMachine := w.Machine
	if wMachine == "" && w.PaneID != "" {
		wMachine = machineOf(w.PaneID)
	}
	if !answered[wMachine] {
		// That machine's herdr is restarting or unreachable right now:
		// leave worker state and queued triggers intact until it answers again.
		return
	}
	if w.Hibernating {
		if !sp.isWorkerGCClosingLocked(w) {
			a, alive := liveByPane[w.PaneID]
			if !alive {
				a, alive = live[w.Name]
			}
			if !alive {
				if folded := herdrAgentName(w.Name); folded != w.Name {
					a, alive = live[folded]
				}
			}
			alive = alive && a.Pane == w.PaneID
			plan.reconcile = append(plan.reconcile, gcReconcile{ref: sp.workerRefLocked(w), alive: alive})
		}
		return
	}
	if w.Stopped {
		sp.clearWorkerEndedRuntimeLocked(w.Name)
		return
	}
	if w.Ended {
		// herdr restored its pane (a herdr restart or update): it's back.
		a, alive := workerTickAgent(w.Name, w.PaneID, live, liveByPane)
		if alive && workerCanRestorePane(w) &&
			!sp.isRecentlyClosedPaneLocked(a.Pane, now) && workerPaneMatches(w, a, wMachine, true) {
			restoredStatus, okStatus := normalizeLiveWorkerStatus(a.Status)
			if !okStatus {
				restoredStatus = workerStatusUnknown
			}
			if !sp.transitionWorkerLiveLocked(w, restoredStatus, workerTransitionHerdrPaneRestored, a.Pane, now) {
				return
			}
			if live != nil {
				live[w.Name] = a
			}
			if a.Name != w.Name {
				plan.rememberPanes = append(plan.rememberPanes, sp.workerRefLocked(w))
			}
			if restoredStatus == workerStatusBlocked {
				sp.planBlockedWorkerLocked(w, plan, now)
			}
			const restored = "回来了（herdr 恢复了它的窗格）"
			sp.ingestWorkerEventLocked(w, workerTriggerRestored,
				fmt.Sprintf("worker %s is back: herdr restored its pane (status %s).", w.Name, restoredStatus), restored, w.Name+" "+restored, "info")
			sp.changedLocked()
		}
		return
	}
	a, alive := live[w.Name]
	if !alive {
		if folded := herdrAgentName(w.Name); folded != w.Name {
			if fa, ok := live[folded]; ok {
				a, alive = fa, true
				if live != nil {
					live[w.Name] = fa
				}
			}
		}
	}
	rememberPane := alive && a.Name != w.Name
	if w.PaneID != "" {
		if pa, ok := liveByPane[w.PaneID]; ok && (pa.Name == "" || herdrNameMatches(pa.Name, w.Name)) {
			a, alive = pa, true
			if live != nil {
				live[w.Name] = pa
			}
			rememberPane = pa.Name != w.Name
		} else if alive && !workerPaneMatches(w, a, wMachine, plan.herdrRecovered) {
			delete(live, w.Name)
			alive = false
			rememberPane = false
		}
	}
	if !alive {
		sp.reconcileMissingWorkerLocked(w, snapAt, now, plan)
		return
	}
	defer func() {
		if rememberPane && w.PaneID != "" {
			plan.rememberPanes = append(plan.rememberPanes, sp.workerRefLocked(w))
		}
	}()
	if w.Status == "starting" {
		if sp.isWorkerSpawningLocked(w) {
			return
		}
		if a.Kind == "" || a.Status == "" || a.Status == "unknown" || a.Status == "starting" {
			return
		}
	}
	if sp.bypassRelaunching[w.Name] && a.Pane != w.PaneID {
		return
	}
	if sp.workerSeenLive == nil {
		sp.workerSeenLive = map[string]bool{}
	}
	sp.workerSeenLive[w.Name] = true
	delete(sp.workerMissed, w.Name)
	// No agent in the pane for a while: cross-check liveness outside the
	// lock before marking failed, so a transient herdr detector drop never
	// kills or misreports a still-running worker.
	if a.Kind == "" {
		since, seen := sp.noAgent[w.Name]
		if !seen {
			sp.noAgent[w.Name], since = now, now
		}
		if now.Sub(since) > 30*time.Second && now.Sub(w.CreatedAt) > 45*time.Second {
			plan.noAgentChecks = append(plan.noAgentChecks, tickNoAgentCheck{worker: sp.observeWorkerLocked(w), a: a, since: since})
		}
		return
	}
	delete(sp.noAgent, w.Name)
	if a.Status != "working" {
		delete(sp.workerStaleWorking, w.Name)
		delete(sp.workerBridgeIdleProbe, w.Name)
	}
	session := ""
	if a.Session != "" && a.Session != w.Session && !sp.sessionOwnedByOtherWorkerLocked(wMachine, w.Kind, a.Session, w.Name) {
		session = a.Session
	}
	if session != "" || (a.Pane != "" && a.Pane != w.PaneID) || (a.Workspace != "" && a.Workspace != w.WorkspaceID) {
		sp.bindWorkerLocked(w, a.Pane, a.Workspace, session)
		sp.changedLocked()
	}
	prev := w.Status
	if a.Status == "blocked" && now.Sub(sp.lastAnswer[a.Pane]) < 2*time.Second {
		return // give a just-answered dialog a moment to clear (or show the next one)
	}
	if prev == "error" || prev == "retrying" {
		sp.reconcileWorkerErrorOrRetryingLocked(w, a, prev, now, plan)
		return
	}
	if prev == "waiting" {
		sp.reconcileWorkerWaitingLocked(w, a, now, plan)
		return
	}
	if a.Status != prev {
		if prev == workerStatusDone && a.Status == workerStatusIdle {
			if _, hasAck := sp.workerPendingAck[w.Name]; !hasAck && sp.workerPromptAt[w.Name].IsZero() {
				// Keep sticky "done" across idle-prompt polls after a closing
				// `collie report` until a new prompt or turn begins.
				sp.reconcileWorkerSteadyStateLocked(w, a, now, plan)
				return
			}
		}
		sp.reconcileWorkerStatusChangeLocked(w, a, prev, now, plan)
		return
	}
	sp.reconcileWorkerSteadyStateLocked(w, a, now, plan)
}

func (sp *Super) reconcileMissingWorkerLocked(w *Worker, snapAt, now time.Time, plan *tickPlan) {
	if sp.bypassRelaunching[w.Name] || (w.Status == workerStatusRetrying && sp.workerRetryTimers[w.Name] != nil) {
		return
	}
	if w.Status == "starting" {
		if !w.CreatedAt.IsZero() && !snapAt.Before(w.CreatedAt) && now.Sub(w.CreatedAt) >= sp.startupSoftTimeout() {
			plan.startingChecks = append(plan.startingChecks, sp.workerRefLocked(w))
		}
		return
	}
	if w.Status == "failed" {
		return
	}
	readyAt := sp.workerReadyAt[w.Name]
	// Causality guard: if this live snapshot started before the worker
	// was created or before startAgent completed, the snapshot cannot
	// prove the pane is gone.
	if (!w.CreatedAt.IsZero() && snapAt.Before(w.CreatedAt)) ||
		(!readyAt.IsZero() && snapAt.Before(readyAt)) {
		return
	}
	// Startup grace: before we have seen a new worker alive at least
	// once, allow a brief window for herdr/remote nodes to surface it.
	if !sp.workerSeenLive[w.Name] {
		ref := readyAt
		if ref.IsZero() {
			ref = w.CreatedAt
		}
		if !ref.IsZero() && now.Sub(ref) < workerStartGrace {
			return
		}
	}
	// Consecutive-miss debounce (3 ticks ≈ 4.5s) absorbs single-frame
	// herdr/tunnel glitches without falsely emitting exited -> is back.
	if sp.workerMissed == nil {
		sp.workerMissed = map[string]int{}
	}
	sp.workerMissed[w.Name]++
	if sp.workerMissed[w.Name] < workerMissThreshold {
		return
	}
	if !sp.endWorkerLocked(w, workerTransitionPaneMissing, w.PaneID, w.WorkspaceID, w.WorkspaceHistory, "", now) {
		return
	}
	if strings.TrimSpace(w.Session) != "" {
		plan.goneArchives = append(plan.goneArchives, tickGoneArchive{ref: sp.workerRefLocked(w), wk: *cloneWorker(w), subs: sp.workerSubscribersLocked(w.Name)})
	}
	sp.ingestWorkerEventLocked(w, workerTriggerExited,
		fmt.Sprintf("worker %s exited (its herdr pane is gone).", w.Name), "已退出", w.Name+" 已退出", "info")
}

func (sp *Super) reconcileWorkerErrorOrRetryingLocked(w *Worker, a liveAgent, prev string, now time.Time, plan *tickPlan) {
	staleMark, hasStale := sp.workerStaleWorking[w.Name]
	validStale := hasStale && (staleMark.paneID == "" || a.Pane == "" || staleMark.paneID == a.Pane)
	if hasStale && !validStale {
		delete(sp.workerStaleWorking, w.Name)
	}
	switch a.Status {
	case "working":
		if validStale {
			plan.staleWorkingChecks = append(plan.staleWorkingChecks, tickStaleWorkingCheck{
				worker:   sp.observeWorkerLocked(w),
				a:        a,
				mark:     staleMark,
				retryGen: sp.workerRetryGen[w.Name],
				sentAt:   sp.workerRetrySentAt[w.Name],
				inFlight: sp.workerRetryInFlight[w.Name],
				hasTimer: sp.workerRetryTimers[w.Name] != nil,
			})
			return
		}
		if prev == workerStatusError && isQuotaExhaustedError(w.LastError) && a.Pane != "" && sp.s != nil && sp.s.herdr != nil {
			sp.initWorkerRetryMapsLocked()
			mark := workerStaleWorkingMark{
				paneID:     a.Pane,
				since:      now,
				lastErr:    w.LastError,
				bgDebounce: true,
			}
			sp.workerStaleWorking[w.Name] = mark
			plan.staleWorkingChecks = append(plan.staleWorkingChecks, tickStaleWorkingCheck{
				worker:   sp.observeWorkerLocked(w),
				a:        a,
				mark:     mark,
				retryGen: sp.workerRetryGen[w.Name],
			})
			return
		}
		sp.resumeWorkerFromLiveLocked(w, workerStatusWorking, now, plan)
	case "blocked":
		if prev == workerStatusError && isQuotaExhaustedError(w.LastError) {
			// Keep a quota-exhausted worker in "error" instead of letting a
			// lingering quota popup drag it back into "blocked" + 28s grace.
			plan.blockedQuotaErrorWorkers = append(plan.blockedQuotaErrorWorkers, sp.observeWorkerLocked(w))
			return
		}
		sp.resumeWorkerFromLiveLocked(w, workerStatusBlocked, now, plan)
	default:
		// Keep "error" or "retrying" sticky while herdr reports "idle"/"done"/"unknown"
		// so an errored worker is never mislabeled as "done".
		if prev == "retrying" {
			sentAt := sp.workerRetrySentAt[w.Name]
			if !sentAt.IsZero() && now.Sub(sentAt) >= sp.fastSettleDelay() && (a.Status == "idle" || a.Status == "done") {
				// Always route through workerSettled so API error detection and
				// post-report work verification are never bypassed by `collie report`.
				plan.fin = append(plan.fin, tickFinishedWorker{worker: sp.observeWorkerLocked(w), settledStatus: a.Status})
			} else if sentAt.IsZero() && !sp.workerRetryInFlight[w.Name] && sp.workerRetryTimers[w.Name] == nil && !plan.paused {
				// Orphaned "retrying" restored across a hub restart: resume backoff or fail cleanly.
				cls := classifyWorkerAPIError(w.LastError)
				waits := sp.workerRetryWaitsFor(cls)
				if !cls.ContentBlocked && w.RetryCount > 0 && w.RetryCount <= len(waits) {
					sp.scheduleWorkerRetryLocked(w.Name, waits[w.RetryCount-1], w.LastError)
				} else {
					sp.failWorkerAPIErrorLocked(w, w.LastError, "", w.RetryCount)
				}
			}
		}
	}
}

func (sp *Super) reconcileWorkerWaitingLocked(w *Worker, a liveAgent, now time.Time, plan *tickPlan) {
	switch a.Status {
	case workerStatusWorking, workerStatusBlocked:
		sp.resumeWorkerFromLiveLocked(w, a.Status, now, plan)
	case "idle", "done":
		if clearAt := sp.workerWaitingClearAt[w.Name]; !clearAt.IsZero() {
			if now.Sub(clearAt) >= sp.waitingConfirmDelay() {
				plan.fin = append(plan.fin, tickFinishedWorker{worker: sp.observeWorkerLocked(w), settledStatus: a.Status})
			}
			return
		}
		if lastCheck := sp.workerBgCheckAt[w.Name]; lastCheck.IsZero() || now.Sub(lastCheck) >= sp.bgRecheckInterval() {
			// Background task/timer may have finished without starting a new turn.
			// Re-check the footer via workerSettled so genuine completion is never missed.
			plan.fin = append(plan.fin, tickFinishedWorker{worker: sp.observeWorkerLocked(w), settledStatus: a.Status})
		}
	}
}

func (sp *Super) resumeWorkerFromLiveLocked(w *Worker, status string, now time.Time, plan *tickPlan) {
	reason := workerTransitionLiveWorking
	if status == workerStatusBlocked {
		reason = workerTransitionLiveBlocked
	}
	if sp.transitionWorkerLiveLocked(w, status, reason, "", now) {
		sp.changedLocked()
		if status == workerStatusBlocked {
			plan.fin = append(plan.fin, tickFinishedWorker{worker: sp.observeWorkerLocked(w), blocked: true})
		}
	}
}

const queuedSendErrorGrace = 15 * time.Second

func (sp *Super) hasFreshQueuedTriggerForWorkerLocked(name string, now time.Time) bool {
	if sp == nil || sp.st == nil || name == "" {
		return false
	}
	for _, t := range sp.st.Triggers {
		if t != nil && t.Status == "queued" && !sp.isQuarantinedTriggerLocked(t) && contains(t.Targets, name) {
			if t.At.IsZero() || now.Sub(t.At) < queuedSendErrorGrace {
				return true
			}
		}
	}
	return false
}

// workerPendingReportReadyLocked reports whether workerReportState holds a
// closing report for the CURRENT turn that has not been superseded by a newer
// delivered prompt or active turn, and no queued send is pending.
func (sp *Super) workerPendingReportReadyLocked(name string) bool {
	rt, ok := sp.workerReportState[name]
	if !ok || rt.reportAt.IsZero() {
		return false
	}
	if sp.workerTurnAt[name].After(rt.reportAt) || sp.workerPromptAt[name].After(rt.reportAt) {
		return false
	}
	return !sp.hasQueuedTriggerForWorkerLocked(name)
}

func (sp *Super) reconcileWorkerStatusChangeLocked(w *Worker, a liveAgent, prev string, now time.Time, plan *tickPlan) {
	nextStatus, ok := normalizeLiveWorkerStatus(a.Status)
	if !ok {
		return
	}
	if nextStatus == prev {
		return
	}
	pendingReportReady := sp.workerPendingReportReadyLocked(w.Name)
	if (prev == workerStatusWorking || ((prev == workerStatusStarting || prev == workerStatusIdle) && pendingReportReady)) &&
		(nextStatus == workerStatusDone || nextStatus == workerStatusIdle) {
		delete(sp.workerPromptAt, w.Name)
		delete(sp.workerPendingAck, w.Name)
		if base, hasBase := sp.workerBaseline[w.Name]; hasBase && base.resumed && base.deliveredAt.IsZero() {
			// Startup/reconnect jitter during `spawn --resume` before the new
			// brief has even been delivered must never settle and emit a prior
			// turn's final message.
			if sp.transitionWorkerLiveLocked(w, nextStatus, workerTransitionResumedJitter, "", now) {
				sp.changedLocked()
			}
			return
		}
		// Always defer settlement to workerSettled so model API error detection
		// always runs (never swallowed by `collie report`) and Hub can verify
		// whether `collie report` genuinely closed the turn or was followed by more work.
		plan.fin = append(plan.fin, tickFinishedWorker{worker: sp.observeWorkerLocked(w), settledStatus: nextStatus})
		return
	}
	errorOnly := false
	if nextStatus == workerStatusDone && !sp.hasFreshQueuedTriggerForWorkerLocked(w.Name, now) {
		base, hasBase := sp.workerBaseline[w.Name]
		errorOnly = !(hasBase && base.resumed && base.deliveredAt.IsZero())
	}
	if errorOnly {
		// Keep the transition pending until the error scan completes. A worker
		// that times out here still has a status change to check next tick.
		plan.fin = append(plan.fin, tickFinishedWorker{worker: sp.observeWorkerLocked(w), settledStatus: nextStatus, errorOnly: true, syncStatus: true})
		return
	}
	if !sp.transitionWorkerLiveLocked(w, nextStatus, workerTransitionLiveSync, "", now) {
		return
	}
	if nextStatus == workerStatusBlocked {
		plan.fin = append(plan.fin, tickFinishedWorker{worker: sp.observeWorkerLocked(w), blocked: true})
	}
	sp.changedLocked()
}

func (sp *Super) reconcileWorkerSteadyStateLocked(w *Worker, a liveAgent, now time.Time, plan *tickPlan) {
	if a.Status != "blocked" {
		sp.clearWorkerBlockedLocked(w.Name)
	}
	if (a.Status == "idle" || a.Status == "done") && w.IdleSince == nil {
		sp.setWorkerIdleSinceLocked(w, &now)
		sp.markDirtyLocked()
	} else if (a.Status == "working" || a.Status == "blocked" || a.Status == "starting") && w.IdleSince != nil {
		sp.setWorkerIdleSinceLocked(w, nil)
		sp.markDirtyLocked()
	}
	if a.Status == "blocked" {
		sp.planBlockedWorkerLocked(w, plan, now)
	}
	if a.Status == "idle" || a.Status == "done" {
		if sp.workerPendingReportReadyLocked(w.Name) {
			rt := sp.workerReportState[w.Name]
			if a.Status == workerStatusDone || now.Sub(rt.reportAt) >= sp.fastSettleDelay() {
				base, hasBase := sp.workerBaseline[w.Name]
				if !(hasBase && base.resumed && base.deliveredAt.IsZero()) {
					delete(sp.workerPromptAt, w.Name)
					delete(sp.workerPendingAck, w.Name)
					plan.fin = append(plan.fin, tickFinishedWorker{worker: sp.observeWorkerLocked(w), settledStatus: a.Status})
				}
			}
		} else if asked := sp.workerPromptAt[w.Name]; !asked.IsZero() && now.Sub(asked) >= sp.fastSettleDelay() && !sp.hasFreshQueuedTriggerForWorkerLocked(w.Name, now) {
			plan.fin = append(plan.fin, tickFinishedWorker{worker: sp.observeWorkerLocked(w), settledStatus: a.Status, errorOnly: true})
		}
		if ack, ok := sp.workerPendingAck[w.Name]; ok && !plan.paused && sp.agentReadyForAckLocked(w.Name, a) {
			if sp.workerReportedSinceLocked(w, ack.deliveredAt, now) {
				delete(sp.workerPendingAck, w.Name)
			} else if now.Sub(ack.deliveredAt) >= sp.ackDelay() {
				plan.pendingAcks = append(plan.pendingAcks, tickWorkerAckCheck{worker: sp.observeWorkerLocked(w), ack: ack, a: a})
			}
		}
	}
}

func (sp *Super) planBlockedWorkerLocked(w *Worker, plan *tickPlan, now time.Time) {
	obs := sp.observeWorkerLocked(w)
	plan.blockedAuthWorkers = append(plan.blockedAuthWorkers, obs)
	sp.recordWorkerBlockedAtLocked(w.Name, now)
	if !plan.askPermissions {
		plan.trustWorkers = append(plan.trustWorkers, obs)
	}
	// Defer surfacing ("等你确认") to Phase 2 after handleWorkerScreenAuthWall
	// and handleWorkerQuotaDialog inspect the screen, even when AskPermissions
	// is enabled, so quota/auth popups never leak a transient blocked card.
	plan.blockedSurfaceWorkers = append(plan.blockedSurfaceWorkers, obs)
}

func (sp *Super) routeQueuedTriggersLocked(plan *tickPlan) {
	// Route queued triggers to sessions: subscribed workers first (fast path), router otherwise.
	if plan.deliveries == nil {
		plan.deliveries = make(map[string][]*Trigger)
	}
	plan.workerDeliveries = make(map[string]workerRef)
	now := sp.now()
	for _, t := range sp.st.Triggers {
		if t == nil || t.Status != "queued" {
			continue
		}
		if sp.isQuarantinedTriggerLocked(t) {
			continue
		}
		if sp.isChatDeleteHeldLocked(t, now) {
			continue
		}
		if len(t.Targets) == 0 {
			if t.Source != "worker" && t.Source != "chat" {
				if th := sp.st.Threads[t.Thread]; th != nil {
					for _, sub := range th.Subscribers {
						if w := sp.st.Workers[sub]; w != nil && !w.Ended && !w.Stopped && !sp.isQuarantinedWorkerLocked(w) && sub != t.From {
							t.Targets = append(t.Targets, sub)
						}
					}
				}
			}
			if len(t.Targets) == 0 {
				t.Targets = []string{routerName}
			}
		}
		for _, target := range t.Targets {
			if target != routerName {
				w := sp.st.Workers[target]
				if sp.isQuarantinedWorkerLocked(w) || sp.workerStopLocked(w) != nil {
					continue
				}
				if w != nil {
					switch {
					case w.Stopped:
						sp.discardWorkerTriggerTargetLocked(t, target, timerRunStatusSkipped, "目标任务已停止："+target, now)
						continue
					case w.Hibernating || sp.workerSendResuming[target] || sp.isWorkerSpawningLocked(w):
						continue
					case w.Ended && !workerCanRestorePane(w):
						// A completed hibernation requires an explicit resume.
						sp.discardWorkerTriggerTargetLocked(t, target, timerRunStatusFailed, "目标任务无法运行："+target, now)
						continue
					}
				}
				if !workerBriefMatches(t, w) {
					t.Status = "ignored"
					sp.changedLocked()
					break
				}
				if _, ok := plan.workerDeliveries[target]; !ok {
					plan.workerDeliveries[target] = sp.workerRefLocked(w)
				}
			}
			plan.deliveries[target] = append(plan.deliveries[target], t)
		}
	}
}

func (sp *Super) captureRouterPresenceLocked(live map[string]liveAgent, localOK, herdrRecovered bool, now time.Time, plan *tickPlan) {
	ra, routerAlive := live[routerName]
	if routerAlive {
		sp.routerWasAlive = true
		if ra.Status == "blocked" {
			plan.blockedRouterPane = ra.Pane
			plan.blockedRouterKind = ra.Kind
		}
		if ra.Status == "working" && !sp.routerStaleWorking {
			sp.routerIdleSince = time.Time{}
		} else if (ra.Status == "idle" || ra.Status == "done") && sp.routerAskedAt.IsZero() && len(sp.routerPendingAck) == 0 && !sp.routerLaunching && !sp.routerRetrying && !sp.handoverBusyLocked() && sp.dream == nil && sp.routerNudgeInFlight == nil {
			if sp.routerIdleSince.IsZero() {
				sp.routerIdleSince = now
			}
		}
	} else {
		sp.routerIdleSince = time.Time{}
		if localOK && herdrRecovered && sp.routerWasAlive && !sp.workerRecoveryBlocked {
			plan.wakeRouterAfterHerdr = true
		}
	}
	if !sp.routerDebounceDueAt.IsZero() && !now.Before(sp.routerDebounceDueAt) {
		sp.routerDebounceDueAt = time.Time{}
	}
}

func (sp *Super) processBlockedRouterPane(ctx context.Context, live map[string]liveAgent, plan *tickPlan, now time.Time) {
	// Detect CLI sign-in before offering folder trust or submitting a prompt.
	routerAuthStopped := false
	routerAuthPending := false
	if plan.blockedRouterPane != "" {
		if rr, rerr := sp.s.herdr.Read(ctx, plan.blockedRouterPane, "detection", "text", 0); rerr == nil {
			opts := sp.routerScreenOptions(ctx, plan.blockedRouterPane, rr.Text)
			if wall, ok := detectCLIAuthWallEx(rr.Text, opts); ok {
				if sp.confirmAuthWall(routerName, plan.blockedRouterPane, wall, now) {
					sp.handleRouterAuthWall(ctx, plan.blockedRouterPane, plan.blockedRouterKind, wall)
					routerAuthStopped = true
					delete(live, routerName)
				} else {
					routerAuthPending = true
				}
			} else {
				sp.clearAuthWallPending(routerName)
				if qdlg, qok := detectQuotaExhaustedDialog(rr.Text, opts); qok {
					sp.dismissQuotaExhaustedDialog(ctx, plan.blockedRouterPane, qdlg)
					sp.mu.Lock()
					curKind, curModel := sp.activeRouterTargetLocked()
					sp.mu.Unlock()
					matchMsg := firstNonEmpty(qdlg.Context, qdlg.Reason)
					if sp.confirmRouterQuotaErrorMatchesActivePool(curKind, curModel, matchMsg) {
						sp.handleRouterQuotaExhausted(ctx, plan.blockedRouterPane, matchMsg, qdlg.ResetHint)
						delete(live, routerName)
					}
					return
				}
				if handled, escalated := sp.handleRouterRefusalFallbackDialog(ctx, plan.blockedRouterPane, rr.Text, opts, now); handled {
					if escalated {
						delete(live, routerName)
					}
					return
				}
			}
		}
		if !routerAuthStopped && !routerAuthPending {
			sp.trustOwnDir(ctx, plan.blockedRouterPane)
		}
	}
}

func (sp *Super) processBlockedWorkers(ctx context.Context, plan *tickPlan, now time.Time) {
	sp.processBlockedWorkersAt(ctx, plan, now, false)
}

func (sp *Super) processBlockedWorkersAt(ctx context.Context, plan *tickPlan, now time.Time, useLiveClock bool) {
	for _, ref := range plan.rememberPanes {
		sp.rememberActiveWorkerPane(ref)
	}
	authStoppedWorkers := map[string]bool{}
	for _, obs := range plan.blockedQuotaErrorWorkers {
		if obs.paneID == "" {
			continue
		}
		if rr, rerr := sp.s.herdr.Read(ctx, obs.paneID, "detection", "text", 0); rerr == nil {
			sp.handleWorkerQuotaDialog(ctx, obs, obs.paneID, rr.Text, "turn")
		}
	}
	for _, obs := range plan.blockedAuthWorkers {
		if obs.paneID == "" {
			continue
		}
		if rr, rerr := sp.s.herdr.Read(ctx, obs.paneID, "detection", "text", 0); rerr == nil {
			sampleAt := now
			if useLiveClock {
				sampleAt = sp.now()
			}
			if matched, _ := sp.handleWorkerScreenAuthWall(obs, obs.paneID, rr.Text, sampleAt); matched {
				authStoppedWorkers[obs.name] = true
			} else if sp.handleWorkerQuotaDialog(ctx, obs, obs.paneID, rr.Text, "turn") {
				authStoppedWorkers[obs.name] = true
			} else {
				sp.mu.Lock()
				if w := sp.observedWorkerLocked(obs); w != nil {
					sp.observeWorkerBlockedScreenLocked(w.Name, w.PaneID, rr, sampleAt)
				}
				sp.mu.Unlock()
			}
		}
	}
	for _, obs := range plan.trustWorkers {
		if authStoppedWorkers[obs.name] {
			continue
		}
		sp.answerWorkerTrust(ctx, obs)
	}
	for _, obs := range plan.blockedSurfaceWorkers {
		if authStoppedWorkers[obs.name] {
			continue
		}
		surfaceAt := now
		if useLiveClock {
			surfaceAt = sp.now()
		}
		sp.mu.Lock()
		if w := sp.observedWorkerLocked(obs); w != nil {
			if sp.markWorkerBlockedLocked(w.Name, surfaceAt, sp.st.Settings.AskPermissions) {
				sp.addEntryLocked("event", w.Thread, w.Name+" 等你确认", w.Name, "blocked")
				sp.changedLocked()
			}
		}
		sp.mu.Unlock()
	}
}
