package collie

import (
	"context"
	"errors"
	"log"
	"slices"
	"sort"
	"strings"
	"time"
)

// deliver submits pending triggers for one session as a single prompt.
func (sp *Super) deliver(ctx context.Context, target string, list []*Trigger) {
	sp.deliverWithLive(ctx, target, list, nil, false)
}

func (sp *Super) deliverWithLive(ctx context.Context, target string, list []*Trigger, routerLive *liveAgent, routerStale bool) {
	var ref workerRef
	if target != routerName {
		sp.mu.Lock()
		ref = sp.workerRefLocked(sp.st.Workers[target])
		sp.mu.Unlock()
	}
	sp.deliverToSnapshot(ctx, target, list, routerLive, routerStale, ref)
}

func (sp *Super) deliverToSnapshot(ctx context.Context, target string, list []*Trigger, live *liveAgent, routerStale bool, ref workerRef) {
	if target == routerName {
		list = routerBatchForDelivery(list, sp.now(), maxDeliverBatchSize)
	}
	if len(list) == 0 {
		return
	}
	sp.mu.Lock()
	if sp.isHubUpdatingLocked() || (target == routerName && sp.routerDeliveryBlockedLocked()) {
		sp.mu.Unlock()
		return
	}
	var targetWorker *Worker
	var prevBase workerTurnBaseline
	if target != routerName {
		w := sp.activeWorkerForRefLocked(ref)
		if !sp.workerDeliveryCurrentLocked(target, ref, w) {
			sp.mu.Unlock()
			return
		}
		targetWorker = cloneWorker(w)
		prevBase = sp.workerBaseline[target]
	}
	filtered := make([]*Trigger, 0, len(list))
	seenID := make(map[string]bool, len(list))
	for _, t := range list {
		if t == nil {
			continue
		}
		if t.ID != "" {
			if seenID[t.ID] {
				continue
			}
			seenID[t.ID] = true
		}
		if t.Status != "" && t.Status != "queued" {
			continue
		}
		if len(t.Targets) > 0 && !contains(t.Targets, target) {
			continue
		}
		if target != routerName && !workerBriefMatches(t, targetWorker) {
			continue
		}
		if target == routerName && sp.isChatDeleteHeldLocked(t, sp.now()) {
			continue
		}
		if target == routerName && t.ID != "" {
			if sp.routerDelivering[t.ID] || sp.isRouterTriggerHandledLocked(t.ID) {
				continue
			}
		}
		filtered = append(filtered, t)
	}
	if target != routerName && len(filtered) > 1 {
		sort.SliceStable(filtered, func(i, j int) bool {
			ib := filtered[i].Meta[triggerMetaKind] == workerTriggerBrief
			jb := filtered[j].Meta[triggerMetaKind] == workerTriggerBrief
			if ib != jb {
				return ib
			}
			return filtered[i].At.Before(filtered[j].At)
		})
	}
	if target != routerName && len(filtered) > maxDeliverBatchSize {
		filtered = filtered[:maxDeliverBatchSize]
	}
	list = filtered
	if len(list) == 0 {
		sp.mu.Unlock()
		return
	}
	sp.hubDeliveries++
	defer sp.finishHubDelivery()
	fresh := target == routerName && sp.routerFresh
	words := sp.st.Settings.ReplyChars
	promptList := list
	var routerPane, routerKind, routerSession, routerDir string
	var wasMidTurn bool
	var freshRouterTurnBoundary bool
	var deliverAfterEntryNum int64
	var reservedRouterIDs []string
	var meter routerMeter
	var meterWorkingByMachine map[string]int
	var reuseHints map[int]routerReuseCandidate
	if target == routerName {
		if n := len(sp.st.Entries); n > 0 && sp.st.Entries[n-1] != nil {
			deliverAfterEntryNum = idNum(sp.st.Entries[n-1].ID)
		}
		if sp.routerDelivering == nil {
			sp.routerDelivering = map[string]bool{}
		}
		promptList = make([]*Trigger, len(list))
		for i, t := range list {
			if t.ID != "" {
				sp.routerDelivering[t.ID] = true
				reservedRouterIDs = append(reservedRouterIDs, t.ID)
			}
			cp := *t
			if cleanTopic(cp.Topic) == "" {
				if tp := sp.workerTopicForTriggerLocked(&cp); tp != "" {
					cp.Topic = tp
				}
			}
			if osState := sp.resolveRouterReportOneShotStateLocked(&cp); osState != "" {
				cp.Meta = cloneStringMap(cp.Meta)
				if cp.Meta == nil {
					cp.Meta = map[string]string{}
				}
				cp.Meta[triggerMetaOneShotState] = osState
			} else if cp.Meta != nil && cp.Meta[triggerMetaOneShotState] != "" {
				cp.Meta = cloneStringMap(cp.Meta)
				delete(cp.Meta, triggerMetaOneShotState)
			}
			if tok := strings.TrimSpace(cp.ApprovalToken); tok != "" && (cp.Meta == nil || cp.Meta[triggerMetaApprovalAction] == "") {
				if rec := sp.lookupApprovalTokenLocked(tok); rec != nil {
					cp.Meta = cloneStringMap(cp.Meta)
					setApprovalMetaOnTrigger(&cp, rec.Action, rec.Target, rec.PayloadSHA256)
				}
			}
			promptList[i] = &cp
		}
		routerDir = sp.routerDir()
		routerKind = sp.effectiveRouterSettingsLocked().RouterKind
		routerPane = sp.routerWorkingPane
		if live != nil {
			if live.Pane != "" {
				routerPane = live.Pane
			}
			if live.Kind != "" {
				routerKind = live.Kind
			}
			routerSession = live.Session
			wasMidTurn = (live.Status == "working" || sp.routerNudgeGraceActiveLocked()) && !routerStale
			freshRouterTurnBoundary = !wasMidTurn && routerAtIdleBoundary(live.Status, routerStale)
		}
		routerKind = normalizeRouterLiveKind(routerKind)
		meter = sp.snapshotRouterMeterLocked(fresh)
		meterWorkingByMachine = sp.snapshotActiveWorkersByMachineLocked()
		reuseHints = sp.snapshotRouterReuseCandidatesLocked(promptList, sp.now())
	} else {
		if sp.workerQueueDelivering == nil {
			sp.workerQueueDelivering = make(map[queueTarget]int)
		}
		promptList = make([]*Trigger, 0, len(list))
		for _, t := range list {
			cp := *t
			sp.workerQueueDelivering[queueTarget{t, target}]++
			cp.Targets = slices.Clone(t.Targets)
			promptList = append(promptList, &cp)
		}
		// Keep reservations through the prompt RPC, even if a stop changes the batch.
		defer func(reserved []*Trigger) {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			for _, t := range reserved {
				key := queueTarget{t, target}
				if sp.workerQueueDelivering[key]--; sp.workerQueueDelivering[key] == 0 {
					delete(sp.workerQueueDelivering, key)
				}
			}
		}(slices.Clone(list))
	}
	sp.mu.Unlock()
	if len(reservedRouterIDs) > 0 {
		defer func() {
			sp.mu.Lock()
			for _, id := range reservedRouterIDs {
				delete(sp.routerDelivering, id)
			}
			if len(sp.routerDelivering) == 0 {
				sp.notifyPendingUpdateWakeLocked()
			}
			sp.mu.Unlock()
		}()
	}

	preRouterUserCnt := 0
	if target == routerName {
		sp.populateRouterMeterNodes(&meter, meterWorkingByMachine)
		sp.resolveRouterReuseCandidateMachines(reuseHints)
		snap := sp.readRouterTranscriptSnapBounded(ctx, sp.s, routerKind, routerSession, routerPane, routerDir)
		preRouterUserCnt = snap.userCount
		if fresh {
			meter.Turn = 1
		} else if snap.hasTranscript && snap.userCountExact {
			meter.Turn = snap.userCount + 1
		}
	}
	var preBase workerTurnBaseline
	if targetWorker != nil {
		preBase = sp.captureLocalWorkerBaselineBounded(ctx, targetWorker)
		if preBase.lastTurnID == "" && prevBase.lastTurnID != "" {
			preBase.lastTurnID = prevBase.lastTurnID
		}
		if preBase.lastAssistantAt == 0 && prevBase.lastAssistantAt > 0 {
			preBase.lastAssistantAt = prevBase.lastAssistantAt
		}
		if preBase.lastActivityAt == 0 && prevBase.lastActivityAt > 0 {
			preBase.lastActivityAt = prevBase.lastActivityAt
		}
		if preBase.msgCount == 0 && prevBase.msgCount > 0 {
			preBase.msgCount = prevBase.msgCount
		}
		if preBase.rawAssistantCount == 0 && prevBase.rawAssistantCount > 0 {
			preBase.rawAssistantCount = prevBase.rawAssistantCount
		}
	}

	preamble := ""
	if fresh {
		preamble = sp.sessionStart()
	}
	bin := sp.binForTarget(target)
	prompt := formatDeliverPromptWithHints(target, fresh, preamble, words, bin, promptList, meter, wasMidTurn, reuseHints)

	var (
		preInstructionsGuard    *instructionsGuardSnapshot
		preInstructionsGuardGen uint64
	)
	if target == routerName {
		// Before starting a fresh turn or letting a mid-turn human message disarm
		// an active pure-external guard, verify & restore any prior external tamper.
		var prevGuard *instructionsGuardSnapshot
		sp.mu.Lock()
		preInstructionsGuardGen = sp.instructionsGuardGen
		if (sp.routerAskedAt.IsZero() || (freshRouterTurnBoundary && len(sp.routerPendingAck) == 0) || !isPureExternalUntrustedBatch(list)) && sp.routerInstructionsGuard != nil {
			prevGuard = sp.takeInstructionsGuardLocked()
		}
		sp.mu.Unlock()
		sp.enforceInstructionsGuard(prevGuard)
		if isPureExternalUntrustedBatch(list) {
			preInstructionsGuard = sp.captureInstructionsGuardSnapshot(list, sp.now())
		}
	}

	routerDelivery := routerDeliveryAttempt{
		PaneID: strings.TrimSpace(routerPane), Kind: routerKind, Session: strings.TrimSpace(routerSession),
		PreUserCnt: preRouterUserCnt, Triggers: reservedRouterIDs, DeliverAfter: deliverAfterEntryNum,
	}
	if len(reservedRouterIDs) > 0 {
		routerDelivery.At = sp.now()
		sp.mu.Lock()
		routerDelivery.NewTurn = freshRouterTurnBoundary && len(sp.routerPendingAck) == 0
		attempt := routerDelivery
		sp.routerInterruptedDelivery = &attempt
		sp.saveActiveTurnCheckpointLocked()
		sp.mu.Unlock()
		if err := sp.flushErr(); err != nil {
			// Prompt has not been sent. Leave the triggers queued and clear the
			// preparation in memory so the next flush can persist the queue.
			sp.mu.Lock()
			sp.routerInterruptedDelivery = nil
			sp.saveActiveTurnCheckpointLocked()
			sp.mu.Unlock()
			return
		}
	}

	pctx, pcancel := sp.deliveryPromptContext(ctx)
	defer pcancel()

	promptTarget := target
	if live != nil {
		promptTarget = firstNonEmpty(live.Pane, target)
	}
	if target != routerName {
		sp.mu.Lock()
		current := sp.workerDeliveryCurrentLocked(target, ref, sp.activeWorkerForRefLocked(ref))
		sp.mu.Unlock()
		if !current {
			return
		}
		promptTarget = firstNonEmpty(ref.paneID, promptTarget)
	}
	dialogPane := routerPane
	dialogKind := routerKind
	if target != routerName {
		dialogPane = ref.paneID
		if dialogPane == "" && live != nil {
			dialogPane = live.Pane
		}
		if live != nil && live.Kind != "" {
			dialogKind = live.Kind
		} else if targetWorker != nil {
			dialogKind = targetWorker.Kind
		}
	}
	var err error
	if (isNativeBypassCheckedKind(dialogKind) || canonicalSessionKind(normalizeRouterLiveKind(dialogKind)) == "agy") && dialogPane != "" {
		if screen, hasScreen, _ := sp.readDetectionScreenWithPresence(pctx, dialogPane); hasScreen {
			idleTarget := live == nil ||
				(target == routerName && routerAtIdleBoundary(live.Status, routerStale)) ||
				(target != routerName && (live.Status == "idle" || live.Status == "done"))
			if screenAsks(screen) {
				sp.s.herdr.invalidateScreenProbe(dialogPane)
				err = &HerdrError{Code: "agent_blocked", Message: "agent is showing a question"}
			} else if !wasMidTurn && idleTarget && screenHasUnsentPasteBanner(screen) {
				err = &HerdrError{Code: "agent_blocked", Message: "agent composer holds an unsent paste"}
			}
		}
	}
	if err == nil {
		err = sp.s.herdr.Prompt(pctx, promptTarget, prompt)
	}
	var he *HerdrError
	directRouterPrompt := false
	if err != nil && target == routerName && errors.As(err, &he) && isAgentBlockedWorkingErr(he) {
		if pane, stale := sp.routerStalePane(); stale && pane != "" {
			directRouterPrompt = true
			directPrompt := prompt
			if wasMidTurn {
				directPrompt = formatDeliverPromptWithHints(target, fresh, preamble, words, bin, promptList, meter, false, reuseHints)
			}
			if err2 := sp.s.herdr.PromptPaneDirect(pctx, pane, directPrompt); err2 == nil {
				log.Printf("deliver to %s: recovered from stale working status on %s via direct dispatch", target, pane)
				prompt = directPrompt
				routerPane = pane
				wasMidTurn = false
				freshRouterTurnBoundary = true
				err = nil
			} else {
				err = err2
			}
		}
	} else if err != nil && target != routerName && errors.As(err, &he) && (isAgentBlockedWorkingErr(he) || he.Code == "agent_not_ready") {
		if pane, stale := sp.workerStalePane(target); stale && pane != "" && (pane == ref.paneID || ref.paneID == "") && sp.workerRefCurrent(ref) {
			if err2 := sp.s.herdr.PromptPaneDirect(pctx, pane, prompt); err2 == nil {
				log.Printf("deliver to %s: recovered from stale working status on %s via direct dispatch", target, pane)
				err = nil
			} else {
				err = err2
			}
		}
	}
	if target == routerName {
		// Keep the reservation through the post-send SQLite commit. An
		// interrupted commit leaves the recorded attempt for recovery.
		defer func() {
			if sp.flushErr() == nil && err == nil && slices.ContainsFunc(list, isPriorityTrigger) {
				sp.tickStats.priorityDeliveries.Add(1)
			}
		}()
	}
	if err != nil {
		if target == routerName {
			sp.mu.Lock()
			// A transport failure can occur after Prompt was accepted.
			// Leave its attempt for reconciliation on the next tick.
			if !directRouterPrompt && errors.As(err, &he) {
				sp.routerInterruptedDelivery = nil
				sp.saveActiveTurnCheckpointLocked()
			}
			sp.mu.Unlock()
		}
		backoffPane := firstNonEmpty(dialogPane, routerPane)
		if backoffPane == "" && strings.Contains(promptTarget, ":") {
			backoffPane = promptTarget
		}
		sp.recordPaneDeliveryError(ctx, target, backoffPane, live, err, sp.now())
		if !errors.As(err, &he) || (he.Code != "agent_blocked" && he.Code != "agent_not_ready") {
			log.Printf("deliver to %s: %v", target, err)
		}
		return
	}
	sp.recordPaneDeliverySuccess(firstNonEmpty(dialogPane, routerPane))
	consumeHandoffAfterUnlock := false
	defer func() {
		if consumeHandoffAfterUnlock {
			sp.consumeHandoffFile()
		}
	}()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if target == routerName {
		now := sp.now()
		routerDelivery.At = now
		routerDelivery.PaneID = strings.TrimSpace(routerPane)
		routerDelivery.NewTurn = freshRouterTurnBoundary && len(sp.routerPendingAck) == 0
		if fresh {
			sp.clearRouterFreshLocked()
			consumeHandoffAfterUnlock = true
		}
		startNewTurn := sp.recordRouterDeliveryLocked(list, &routerDelivery, sp.messageHistoryLocked())
		sp.updateInstructionsGuardLocked(list, startNewTurn, preInstructionsGuard, preInstructionsGuardGen)
		deliveredIDs := routerDelivery.Triggers
		sp.recordRouterPromptLocked(prompt)
		sp.routerAckSeq++
		sp.routerPendingAck = append(sp.routerPendingAck, pendingRouterDelivery{
			Seq:         sp.routerAckSeq,
			DeliveredAt: now,
			PaneID:      routerPane,
			Kind:        routerKind,
			Session:     routerSession,
			Prompt:      prompt,
			TriggerIDs:  append([]string(nil), deliveredIDs...),
			PreUserCnt:  preRouterUserCnt,
			WasMidTurn:  wasMidTurn,
		})
		log.Printf("router delivered: triggers=%v pane=%s mid_turn=%v pre_user=%d", deliveredIDs, routerPane, wasMidTurn, preRouterUserCnt)
	}
	if target != routerName {
		w := sp.activeWorkerForRefLocked(ref)
		if w == nil && ref.generation != 0 {
			// This prompt was accepted before its completion could be recorded.
			// Consume its queue targets on the same binding, even if Stop
			// overlaps the RPC and later rolls back.
			if sp.workerForBindingLocked(ref) != nil {
				for _, t := range list {
					if t.Status == "queued" && contains(t.Targets, target) {
						if t.Source == "timer" {
							sp.markTimerRunDispatchedLocked(t, target, firstLine(t.Text), sp.now())
						}
						removeTriggerTarget(t, target)
					}
				}
				sp.changedLocked()
			}
			return
		}
		if !sp.workerDeliveryCurrentLocked(target, ref, w) {
			return
		}
		// A concurrent stop or startup failure may have cancelled queued work
		// while the prompt RPC was in flight. Keep that terminal state.
		list = slices.DeleteFunc(list, func(t *Trigger) bool { return t.Status == "ignored" })
		if len(list) == 0 {
			return
		}
		now := sp.now()
		if w != nil && !sp.transitionWorkerPromptLocked(w, workerTransitionPromptDelivered, now) {
			return
		}
		sp.initWorkerRetryMapsLocked()
		if w == nil {
			sp.workerPromptAt[target], sp.workerTurnAt[target] = now, now
		}
		preBase.deliveredAt = now
		preBase.resumed = false
		sp.workerBaseline[target] = preBase
		deliveredIDs := make([]string, 0, len(list))
		for _, t := range list {
			if t != nil && t.ID != "" {
				deliveredIDs = append(deliveredIDs, t.ID)
				if t.Source == "timer" {
					sp.markTimerRunDispatchedLocked(t, target, firstLine(t.Text), now)
				}
			}
		}
		sp.recordWorkerPromptLocked(target, prompt)
		sp.workerPendingAck[target] = pendingWorkerDelivery{
			deliveredAt: now,
			prompt:      prompt,
			paneID:      ref.paneID,
			preUserCnt:  preBase.userCount,
			triggerIDs:  deliveredIDs,
		}
	}
	for _, t := range list {
		removeTriggerTarget(t, target)
	}
	if target == routerName {
		sp.routerInterruptedDelivery = nil
		sp.saveActiveTurnCheckpointLocked()
	}
	sp.changedLocked()
}

func (sp *Super) workerDeliveryCurrentLocked(target string, ref workerRef, w *Worker) bool {
	if ref.generation == 0 {
		// Explicit timer targets may address a live agent outside Workers.
		return sp.st.Workers[target] == nil
	}
	return w != nil
}

func (sp *Super) routerDeliveryBlockedLocked() bool {
	restoring := sp.routerRestoredTurn != nil && (!sp.routerRestoredTurn.hotRestart || len(sp.routerPendingAck) > 0)
	return sp.handoverBusyLocked() || sp.routerOverlappedClosings > 0 || sp.dream != nil || restoring ||
		sp.routerInterruptedDelivery != nil || sp.routerNudgeInFlight != nil || len(sp.routerDelivering) > 0
}

func (sp *Super) clearRouterFreshLocked() {
	sp.routerFresh = false
	sp.routerPrevUnflushed = nil
	sp.setLastHandoverSessionLocked("")
	sp.resetRouterBaselineLocked(true)
}

func (sp *Super) recordRouterDeliveryLocked(list []*Trigger, delivery *routerDeliveryAttempt, history messageHistory) bool {
	sp.cancelRouterRetryLocked()
	sp.routerRetries = 0
	sp.routerStaleWorking = false
	sp.routerIdleScreen = screenMark{}
	sp.routerIdleSince = time.Time{}
	sp.routerWorkingSince = delivery.At
	deliveredIDs := delivery.Triggers
	hasChat := false
	for _, t := range list {
		if t.Source == "chat" {
			hasChat = true
			break
		}
	}
	if hasChat {
		sp.routerSilentAck = nil
		sp.clearMissedForTriggersWithHistoryLocked(deliveredIDs, history)
	}
	sp.routerRestoredTurn = nil
	startNewTurn := sp.routerAskedAt.IsZero() || delivery.NewTurn
	if startNewTurn {
		sp.routerAskedAt = delivery.At // a message mid-turn keeps the turn's start
		sp.routerAskedChat = hasChat
		sp.routerTurnTriggers = nil
		sp.routerTurnDeliverAfter = make(map[string]int64, len(deliveredIDs))
		sp.routerTurnPane = delivery.PaneID
		sp.routerTurnSession = delivery.Session
		sp.routerTurnPreUserCnt = delivery.PreUserCnt
		sp.resetRouterWatchdogLocked()
	} else {
		sp.routerAskedChat = sp.routerAskedChat || hasChat
		sp.routerTurnPane = firstNonEmpty(delivery.PaneID, sp.routerTurnPane)
		sp.routerTurnSession = firstNonEmpty(delivery.Session, sp.routerTurnSession)
		if sp.routerTurnDeliverAfter == nil {
			sp.routerTurnDeliverAfter = make(map[string]int64, len(deliveredIDs))
		}
	}
	sp.routerTurnTriggers = append(sp.routerTurnTriggers, deliveredIDs...)
	if len(sp.routerTurnTriggers) > 40 {
		sp.routerTurnTriggers = append([]string(nil), sp.routerTurnTriggers[len(sp.routerTurnTriggers)-40:]...)
	}
	for _, id := range deliveredIDs {
		sp.routerTurnDeliverAfter[id] = delivery.DeliverAfter
	}
	return startNewTurn
}

func removeTriggerTarget(t *Trigger, target string) {
	t.Targets = remove(t.Targets, target)
	if len(t.Targets) == 0 {
		t.Status = "delivered"
	}
}

func remove(list []string, v string) []string {
	out := list[:0:0]
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func indent(s, p string) string {
	return p + strings.ReplaceAll(s, "\n", "\n"+p)
}
