package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"strings"
	"time"
)

func (sp *Super) workerStalePane(paneOrName string) (string, bool) {
	if sp == nil || paneOrName == "" {
		return "", false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil || len(sp.workerStaleWorking) == 0 {
		return "", false
	}
	if w := sp.st.Workers[paneOrName]; w != nil && !w.Ended {
		if mark, ok := sp.workerStaleWorking[w.Name]; ok && (mark.paneID == "" || w.PaneID == "" || mark.paneID == w.PaneID) {
			pane := firstNonEmpty(mark.paneID, w.PaneID)
			return pane, pane != ""
		}
	}
	for _, w := range sp.st.Workers {
		if w == nil || w.Ended {
			continue
		}
		if w.PaneID == paneOrName {
			if mark, ok := sp.workerStaleWorking[w.Name]; ok && (mark.paneID == "" || mark.paneID == w.PaneID) {
				pane := firstNonEmpty(mark.paneID, w.PaneID)
				return pane, pane != ""
			}
			break
		}
	}
	return "", false
}

// handleWorkerStaleWorkingErrorLocked records the stale-working override mark
// for w and delegates to handleWorkerAPIErrorLocked for bounded backoff retry
// or terminal error transition + router notification. Caller holds sp.mu.
func (sp *Super) handleWorkerStaleWorkingErrorLocked(w *Worker, paneID string, errInfo workerAPIError, screenHash string, now time.Time) {
	if !sp.handleWorkerAPIErrorLocked(w, errInfo, errInfo.Message) {
		return
	}
	sp.initWorkerRetryMapsLocked()
	if paneID == "" {
		paneID = w.PaneID
	}
	sp.workerStaleWorking[w.Name] = workerStaleWorkingMark{
		paneID:  paneID,
		since:   now,
		hash:    screenHash,
		lastErr: errInfo.Message,
	}
	delete(sp.workerWatchdog, w.Name)
	delete(sp.lastScreen, w.Name)
	delete(sp.workerReportState, w.Name)
}

func (sp *Super) retryWaits() []time.Duration {
	if sp != nil && len(sp.workerRetryWaits) > 0 {
		return sp.workerRetryWaits
	}
	return workerRetryWait
}

func (sp *Super) rateLimitRetryWaits() []time.Duration {
	if sp != nil && len(sp.workerRateLimitRetryWaits) > 0 {
		return sp.workerRateLimitRetryWaits
	}
	return workerRateLimitRetryWait
}

func (sp *Super) workerRetryWaitsFor(errInfo workerAPIError) []time.Duration {
	waits := sp.retryWaits()
	if errInfo.RateLimit {
		waits = sp.rateLimitRetryWaits()
	}
	if errInfo.MaxRetries > 0 && len(waits) > errInfo.MaxRetries {
		return waits[:errInfo.MaxRetries]
	}
	return waits
}

// jitterRateLimitWait spreads HTTP 429 retry delays by ±25% so concurrent
// workers throttled by the same upstream endpoint do not retry in lockstep.
func (sp *Super) jitterRateLimitWait(base time.Duration) time.Duration {
	if base <= 0 {
		return base
	}
	u := rand.Float64()
	if sp != nil && sp.workerJitterFloat64 != nil {
		u = sp.workerJitterFloat64()
	}
	if u < 0 {
		u = 0
	} else if u > 1 {
		u = 1
	}
	wait := time.Duration(float64(base) * (0.75 + 0.5*u))
	if wait <= 0 {
		return 1
	}
	return wait
}

func (sp *Super) handleWorkerAPIErrorLocked(w *Worker, errInfo workerAPIError, summary string) bool {
	if !sp.workerAcceptsLiveEventLocked(w) || sp.isQuarantinedWorkerLocked(w) || errInfo.Message == "" {
		return false
	}
	waits := sp.workerRetryWaitsFor(errInfo)
	if errInfo.Retryable && !sp.st.Settings.Paused && w.RetryCount >= 0 && w.RetryCount < len(waits) &&
		isAllowedWorkerStatusTransition(w.Status, workerStatusRetrying, workerTransitionAPIErrorRetry) {
		wait := waits[w.RetryCount]
		if errInfo.RateLimit {
			wait = sp.jitterRateLimitWait(wait)
		}
		if !sp.transitionWorkerAPIErrorLocked(w, errInfo.Message, true, wait) {
			return false
		}
		sp.changedLocked()
		log.Printf("worker %s: transient API error (%s); scheduling retry %d/%d in %s", w.Name, errInfo.Message, w.RetryCount, len(waits), wait)
		return true
	}
	return sp.failWorkerAPIErrorLocked(w, errInfo.Message, summary, w.RetryCount)
}

func (sp *Super) fastSettleDelay() time.Duration {
	if sp != nil && sp.workerFastSettleDelay > 0 {
		return sp.workerFastSettleDelay
	}
	return defaultWorkerFastSettleDelay
}

func (sp *Super) bgRecheckInterval() time.Duration {
	if sp != nil && sp.workerBgRecheckInterval > 0 {
		return sp.workerBgRecheckInterval
	}
	return defaultWorkerBgRecheckInterval
}

func (sp *Super) waitingConfirmDelay() time.Duration {
	if sp != nil && sp.workerWaitingConfirmDelay > 0 {
		return sp.workerWaitingConfirmDelay
	}
	if sp != nil && sp.workerWaitingConfirmDelay < 0 {
		return 0
	}
	return defaultWorkerWaitingConfirmDelay
}

func (sp *Super) initWorkerRetryMapsLocked() {
	if sp.workerRetryGen == nil {
		sp.workerRetryGen = map[string]uint64{}
	}
	if sp.workerRetryTimers == nil {
		sp.workerRetryTimers = map[string]*time.Timer{}
	}
	if sp.workerRetryInFlight == nil {
		sp.workerRetryInFlight = map[string]bool{}
	}
	if sp.workerRetrySentAt == nil {
		sp.workerRetrySentAt = map[string]time.Time{}
	}
	if sp.workerTurnAt == nil {
		sp.workerTurnAt = map[string]time.Time{}
	}
	if sp.workerPromptAt == nil {
		sp.workerPromptAt = map[string]time.Time{}
	}
	if sp.workerBgCheckAt == nil {
		sp.workerBgCheckAt = map[string]time.Time{}
	}
	if sp.workerWaitingClearAt == nil {
		sp.workerWaitingClearAt = map[string]time.Time{}
	}
	if sp.workerBaseline == nil {
		sp.workerBaseline = map[string]workerTurnBaseline{}
	}
	if sp.workerPendingAck == nil {
		sp.workerPendingAck = map[string]pendingWorkerDelivery{}
	}
	if sp.workerReportState == nil {
		sp.workerReportState = map[string]workerReportTrack{}
	}
	if sp.workerStaleWorking == nil {
		sp.workerStaleWorking = map[string]workerStaleWorkingMark{}
	}
}

func (sp *Super) cancelWorkerRetryLocked(name string) {
	if name == "" {
		return
	}
	sp.initWorkerRetryMapsLocked()
	sp.workerRetryGen[name]++
	if t := sp.workerRetryTimers[name]; t != nil {
		t.Stop()
		delete(sp.workerRetryTimers, name)
	}
	delete(sp.workerRetryInFlight, name)
	delete(sp.workerRetrySentAt, name)
}

func (sp *Super) cancelAllWorkerRetries() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for name := range sp.workerRetryTimers {
		sp.cancelWorkerRetryLocked(name)
	}
	for name := range sp.workerRetryInFlight {
		sp.cancelWorkerRetryLocked(name)
	}
	clear(sp.workerRetrySentAt)
}

func (sp *Super) scheduleWorkerRetryLocked(name string, wait time.Duration, errMsg string) {
	if sp.st == nil {
		return
	}
	w := sp.st.Workers[name]
	if !sp.workerCanRetryLocked(w) {
		return
	}
	ref := sp.workerRefLocked(w)
	sp.initWorkerRetryMapsLocked()
	sp.workerRetryGen[name]++
	gen := sp.workerRetryGen[name]
	if prev := sp.workerRetryTimers[name]; prev != nil {
		prev.Stop()
	}
	delete(sp.workerRetryInFlight, name)
	delete(sp.workerRetrySentAt, name)
	if wait < 0 {
		wait = 0
	}
	sp.workerRetryTimers[name] = time.AfterFunc(wait, func() {
		sp.runWorkerRetry(ref, gen, errMsg)
	})
}

func (sp *Super) runWorkerRetry(ref workerRef, gen uint64, errMsg string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	name := ref.name

	sp.mu.Lock()
	if sp.workerRetryGen[name] != gen {
		sp.mu.Unlock()
		return
	}
	w := sp.workerForBindingLocked(ref)
	for stop := sp.workerStopLocked(w); stop != nil; stop = sp.workerStopLocked(w) {
		sp.mu.Unlock()
		select {
		case <-stop.done:
		case <-ctx.Done():
		}
		sp.mu.Lock()
		if sp.workerRetryGen[name] != gen {
			sp.mu.Unlock()
			return
		}
		w = sp.workerForBindingLocked(ref)
		if w == nil || ctx.Err() != nil {
			delete(sp.workerRetryTimers, name)
			sp.mu.Unlock()
			return
		}
	}
	delete(sp.workerRetryTimers, name)
	if !sp.workerCanRetryLocked(w) || sp.s == nil || sp.s.herdr == nil {
		sp.mu.Unlock()
		return
	}
	ref = sp.workerRefLocked(w)
	retryAttempt := w.RetryCount
	sessionID := strings.TrimSpace(w.Session)
	wKind := w.Kind
	needsRebuild := retryAttempt >= 2 && sessionID != "" && classifyWorkerAPIError(errMsg).Network
	staleMark, hasStale := sp.workerStaleWorking[name]
	stalePane := ""
	if hasStale && (staleMark.paneID == "" || w.PaneID == "" || staleMark.paneID == w.PaneID) {
		stalePane = firstNonEmpty(staleMark.paneID, w.PaneID)
	}
	sp.workerRetryInFlight[name] = true
	sp.mu.Unlock()

	if needsRebuild {
		canon := firstNonEmpty(kinds[wKind], wKind)
		if len(resumeArgs(canon, sessionID)) > 0 {
			rctx, rcancel := context.WithTimeout(context.Background(), 2*time.Minute)
			newRef, rebuilt := sp.relaunchWorkerLossless(rctx, ref, canon, sessionID, true)
			rcancel()
			if !rebuilt {
				sp.handleWorkerRebuildFailure(ref, gen, errMsg, retryAttempt)
				return
			}
			ref, stalePane = newRef, ""
			if !sp.workerRetryCurrent(ref, gen) {
				sp.mu.Lock()
				if sp.workerRetryGen[name] == gen {
					delete(sp.workerRetryInFlight, name)
				}
				sp.mu.Unlock()
				return
			}
			// Refresh prompt timeout after a lossless rebuild so Prompt has a full 30s.
			ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
		}
	}

	err := sp.s.herdr.Prompt(ctx, firstNonEmpty(ref.paneID, stalePane, name), workerRetryPrompt)
	var directHash string
	if err != nil && stalePane != "" {
		var he *HerdrError
		if errors.As(err, &he) && (isAgentBlockedWorkingErr(he) || he.Code == "agent_not_ready") && sp.workerRetryCurrent(ref, gen) {
			if res, rerr := sp.s.herdr.Read(ctx, stalePane, "detection", "text", 0); rerr == nil {
				directHash = progressHash(res.Text)
			}
			if !sp.workerRetryCurrent(ref, gen) {
				err = &HerdrError{Code: "agent_not_ready", Message: "worker binding changed during retry"}
			} else if derr := sp.s.herdr.PromptPaneDirect(ctx, stalePane, workerRetryPrompt); derr == nil {
				log.Printf("worker %s: auto-retry #%d recovered from stale working on %s via direct dispatch", name, retryAttempt, stalePane)
				err = nil
			} else {
				err = derr
			}
		}
	}

	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.workerRetryGen[name] != gen {
		return
	}
	w = sp.workerForBindingLocked(ref)
	for stop := sp.workerStopLocked(w); stop != nil; stop = sp.workerStopLocked(w) {
		sp.mu.Unlock()
		select {
		case <-stop.done:
		case <-ctx.Done():
		}
		sp.mu.Lock()
		if sp.workerRetryGen[name] != gen {
			return
		}
		if ctx.Err() != nil {
			delete(sp.workerRetryInFlight, name)
			return
		}
		w = sp.workerForBindingLocked(ref)
	}
	// An already submitted retry may finish while a failed stop is rolling
	// back. Its result still belongs to this binding and retry generation.
	if w == nil || w.Ended || w.Stopped || w.Hibernating || w.Status != "retrying" {
		delete(sp.workerRetryInFlight, name)
		return
	}
	if err != nil {
		delete(sp.workerRetryInFlight, name)
		var he *HerdrError
		if errors.As(err, &he) && (he.Code == "agent_blocked" || he.Code == "agent_not_ready") {
			// Let the next tick observe the blocked/starting state instead of
			// falsely failing it.
			return
		}
		log.Printf("worker %s: auto-retry #%d prompt failed: %v", name, retryAttempt, err)
		sp.failWorkerAPIErrorLocked(w, errMsg, "", retryAttempt)
		return
	}
	sp.recordWorkerRetrySentLocked(w, directHash, sp.now())
	sp.changedLocked()
}

func (sp *Super) handleWorkerRebuildFailure(ref workerRef, gen uint64, errMsg string, retryAttempt int) {
	name := ref.name
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.workerRetryGen[name] != gen {
		return
	}
	delete(sp.workerRetryInFlight, name)
	w := sp.workerForBindingLocked(ref)
	if w == nil || w.Ended || w.Stopped || w.Hibernating || w.Status != workerStatusRetrying {
		return
	}
	waits := sp.workerRetryWaitsFor(classifyWorkerAPIError(errMsg))
	if !sp.st.Settings.Paused && w.RetryCount >= 0 && w.RetryCount < len(waits) {
		wait := waits[w.RetryCount]
		w.RetryCount++
		sp.scheduleWorkerRetryLocked(w.Name, wait, errMsg)
		sp.changedLocked()
		log.Printf("worker %s: network-retry lossless rebuild failed; scheduling retry %d/%d in %s", name, w.RetryCount, len(waits), wait)
		return
	}
	log.Printf("worker %s: auto-retry #%d lossless rebuild failed; retries exhausted", name, retryAttempt)
	sp.failWorkerAPIErrorLocked(w, errMsg, "", retryAttempt)
}

func (sp *Super) workerRetryCurrent(ref workerRef, gen uint64) bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.workerCanRetryLocked(sp.activeWorkerForRefLocked(ref)) && sp.workerRetryGen[ref.name] == gen
}

// failWorkerAPIErrorLocked transitions a worker into the explicit "error"
// status, records its clipped last_error (surfaced in the worker drawer,
// sidebar, and inline spawn status), and delivers a router trigger archived in
// the inbox so Collie can take over, switch engines, or summarize for the human
// in plain language — without injecting raw error cards into chat:main.
func (sp *Super) failWorkerAPIErrorLocked(w *Worker, errMsg, summary string, retriesAttempted int) bool {
	errMsg = clip(strings.TrimSpace(errMsg), 200)
	if errMsg == "" {
		errMsg = "model API error"
	}
	if !sp.transitionWorkerAPIErrorLocked(w, errMsg, false, 0) {
		return false
	}

	retryNote := ""
	if retriesAttempted > 0 {
		retryNote = fmt.Sprintf(" (after %d automatic retries)", retriesAttempted)
	}
	var body string
	if isWorkerCLIAuthError(errMsg) {
		spec := cliAuthSpecFor(w.Kind)
		rule := classifyCLIAuthRule(errMsg)
		body = fmt.Sprintf(
			"worker %s stopped on an underlying CLI auth gate (summary: rule=%s, kind=%s; %s/%s; this is the CLI account, NOT Collie itself)%s. Do not retry; terminal login: `%s`.",
			w.Name, rule, spec.WebKind, spec.DisplayName, spec.Bin, retryNote, spec.LoginCmd,
		)
	} else {
		safeSummary := strings.TrimSpace(summary)
		if wall, ok := detectCLIAuthWall(safeSummary); ok {
			spec := cliAuthSpecFor(w.Kind)
			safeSummary = fmt.Sprintf("(redacted CLI auth screen: rule=%s, kind=%s)", firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason)), spec.WebKind)
		}
		if isRegionRestrictedError(errMsg) {
			spec := cliAuthSpecFor(w.Kind)
			body = fmt.Sprintf(
				"worker %s stopped on an error: region-restricted API%s (kind=%s; likely proxy egress drift):\n%s\nLast:\n%s",
				w.Name, retryNote, spec.WebKind, errMsg, orStr(safeSummary, "(no output captured)"),
			)
		} else if isWorkerContentBlockedError(errMsg) {
			spec := cliAuthSpecFor(w.Kind)
			body = fmt.Sprintf(
				"worker %s stopped on an error: upstream content/safety block%s (kind=%s). Do NOT retry or --resume this tainted session prefix; use a fresh worker session or another engine.\n%s\nLast:\n%s",
				w.Name, retryNote, spec.WebKind, errMsg, orStr(safeSummary, "(no output captured)"),
			)
		} else if isWorkerPayloadTooLargeError(errMsg) {
			spec := cliAuthSpecFor(w.Kind)
			body = fmt.Sprintf(
				"worker %s stopped on an error: request payload too large (413)%s (kind=%s; non-retryable). Do NOT retry the same oversized payload; trim/split the input or spawn a fresh worker session.\n%s\nLast:\n%s",
				w.Name, retryNote, spec.WebKind, errMsg, orStr(safeSummary, "(no output captured)"),
			)
		} else if isWorkerEncryptedReasoningError(errMsg) {
			spec := cliAuthSpecFor(w.Kind)
			body = fmt.Sprintf(
				"worker %s stopped on an error: encrypted reasoning / session tainted%s (kind=%s; non-retryable, e.g. cross-account or incompatible session state). Do NOT retry or --resume this session; spawn a fresh worker session.\n%s\nLast:\n%s",
				w.Name, retryNote, spec.WebKind, errMsg, orStr(safeSummary, "(no output captured)"),
			)
		} else if isQuotaExhaustedError(errMsg) {
			spec := cliAuthSpecFor(w.Kind)
			reset := extractQuotaResetHint(errMsg)
			resetNote := ""
			if reset.Text != "" {
				resetNote = " (resets " + reset.Text + ")"
			}
			body = fmt.Sprintf(
				"worker %s stopped on an error: quota limit reached%s (kind=%s, %s%s; non-retryable):\n%s\nLast:\n%s\nSwitch model/engine or inform human.",
				w.Name, retryNote, spec.WebKind, spec.DisplayName, resetNote, errMsg, orStr(safeSummary, "(no output captured)"),
			)
			meta := workerQuotaTriggerMeta(w, w.Kind, errMsg, reset, "turn")
			meta["failure_class"] = engineFailQuota
			sp.ingestLocked("worker", w.Thread, w.Name, body, "", "", w.Name, meta)
			sp.changedLocked()
			return true
		} else {
			body = fmt.Sprintf(
				"worker %s stopped on an error%s:\n%s\nLast:\n%s",
				w.Name, retryNote, errMsg, orStr(safeSummary, "(no output captured)"),
			)
		}
	}
	if failClass := classifyEngineFailureKind(errMsg); failClass != "" {
		classified := classifyWorkerAPIError(errMsg)
		sp.ingestLocked("worker", w.Thread, w.Name, body, "", "", w.Name,
			workerFailureTriggerMeta(w, w.Kind, failClass, "出错了："+errMsg, classified.Retryable, retriesAttempted))
		sp.changedLocked()
		return true
	}
	sp.ingestWorkerTriggerLocked(w, workerTriggerError, body, "出错了："+errMsg)
	sp.changedLocked()
	return true
}

// failWorkerCLIAuthWall cleanly terminates a worker pane stuck on an underlying
// CLI sign-in wall or OAuth browser redirect so Collie never hangs in blocked/
// working state, never tries to click OAuth with `collie answer`, and gives
// both the Router and the UI a plain-language terminal login hint.
func (sp *Super) failWorkerCLIAuthWall(obs workerObservation, wall cliAuthWall) {
	sp.mu.Lock()
	w := sp.observedWorkerLocked(obs)
	if w == nil {
		sp.mu.Unlock()
		return
	}
	wsID, paneID, kind, name := w.WorkspaceID, w.PaneID, w.Kind, w.Name
	errMsg := formatWorkerCLIAuthError(kind)
	now := sp.now()
	if !sp.endWorkerLocked(w, workerTransitionCLIAuthWall, paneID, wsID, w.WorkspaceHistory, errMsg, now) {
		sp.mu.Unlock()
		return
	}
	delete(sp.workerLastPrompts, name)
	rule := firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason))
	sp.ingestWorkerTriggerLocked(w, workerTriggerError, formatWorkerCLIAuthTrigger(name, kind, rule), errMsg)
	sp.changedLocked()
	sp.mu.Unlock()

	if sp.s == nil || sp.s.herdr == nil {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !sp.workerRefCurrent(obs.workerRef) {
		return
	}
	if wsID == "" && paneID != "" {
		var p Pane
		if err := sp.s.herdr.Call(closeCtx, "pane.get", map[string]any{"pane_id": paneID}, &struct {
			Pane *Pane `json:"pane"`
		}{&p}); err == nil {
			wsID = p.WorkspaceID
		}
	}
	if !sp.workerRefCurrent(obs.workerRef) {
		return
	}
	if wsID != "" {
		_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil)
	}
	sp.forgetWorkerPaneName(obs.workerRef)
	log.Printf("worker %s: stopped on underlying %s CLI sign-in wall (rule=%s)", name, kind, rule)
}

func (sp *Super) workerReportedSinceLocked(w *Worker, turnAt time.Time, now time.Time) bool {
	if w == nil || w.ReportAt.IsZero() {
		return false
	}
	if !turnAt.IsZero() {
		return !w.ReportAt.Before(turnAt)
	}
	return now.Sub(w.ReportAt) <= 90*time.Second
}

// workerPersistedDoneCrossRestartLocked reports whether a worker without an
// in-memory report tracker (e.g. across a Hub restart, including non-Claude
// engines such as Codex that stay in working rather than waiting) is proven
// already completed by its persisted non-BLOCKED `--done` timestamp plus a
// clean local transcript with no newer external send or prompt, bypassing the
// 90s TTL fallback in workerReportedSinceLocked.
func (sp *Super) workerPersistedDoneCrossRestartLocked(
	w *Worker,
	turnAt time.Time,
	hasTranscript, txPostReportWorked, foundNew bool,
	turnAct workerTurnActivity,
) bool {
	if sp == nil || w == nil || !isHubLocalPane(w.PaneID) || !hasTranscript || txPostReportWorked {
		return false
	}
	if w.ReportAt.IsZero() || w.ReportDoneAt.IsZero() || !w.ReportDoneAt.Equal(w.ReportAt) {
		return false
	}
	if isBlockedWorkerReport(w.LastReport) {
		return false
	}
	if !turnAt.IsZero() && w.ReportAt.Before(turnAt) {
		return false
	}
	if sp.workerTurnAt[w.Name].After(w.ReportAt) {
		return false
	}
	if !sp.workerDoneWithoutPostReportSendLocked(w) {
		return false
	}
	// If an in-process baseline already exists (Turn 1 already settled in this
	// Hub process), genuine post-baseline output, user input, or activity
	// belongs to a newer turn and must wake the router.
	if sp.workerBaseline[w.Name].active() && (foundNew || turnAct.hasActivity || turnAct.tools > 0 || turnAct.hasUserTurn) {
		return false
	}
	return true
}

// noteWorkerPrompted records an interactive manual prompt to a worker pane
// (e.g. via Web UI), cancelling any pending automatic retry and clearing a
// previous error state so the fresh turn runs cleanly.
func (sp *Super) noteWorkerPrompted(paneOrName string) {
	if sp == nil || paneOrName == "" {
		return
	}
	now := time.Now()
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.st == nil {
		return
	}
	var w *Worker
	if cand := sp.st.Workers[paneOrName]; cand != nil && !cand.Ended {
		w = cand
	} else {
		for _, cand := range sp.st.Workers {
			if cand != nil && !cand.Ended && cand.PaneID == paneOrName {
				w = cand
				break
			}
		}
	}
	if w == nil {
		return
	}
	before, retries, lastError := w.Status, w.RetryCount, w.LastError
	if sp.transitionWorkerPromptLocked(w, workerTransitionManualPrompt, now) &&
		(w.Status != before || w.RetryCount != retries || w.LastError != lastError) {
		sp.changedLocked()
	}
}
