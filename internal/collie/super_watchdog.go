package collie

import (
	"context"
	"fmt"
	"log"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// ---------------------------------------------------------------- watchdog

type queueTarget struct {
	trigger *Trigger
	target  string
}

type queueTimeoutCounts struct {
	Worker   map[string]int `json:"worker"`
	MainChat int            `json:"main_chat"`
}

const defaultQueueStallNotifyThreshold = 3 * time.Minute

func queueTimeoutThreshold() time.Duration {
	seconds := envInt("COLLIE_QUEUE_TIMEOUT_SEC", 45)
	if seconds <= 0 || int64(seconds) > math.MaxInt64/int64(time.Second) {
		return 45 * time.Second
	}
	return time.Duration(seconds) * time.Second
}

func (sp *Super) queueStallNotifyThresholdLocked() time.Duration {
	if sp != nil && sp.queueStallThreshold > 0 {
		return sp.queueStallThreshold
	}
	seconds := envInt("COLLIE_QUEUE_STALL_NOTIFY_SEC", int(defaultQueueStallNotifyThreshold/time.Second))
	if seconds <= 0 || int64(seconds) > math.MaxInt64/int64(time.Second) {
		return defaultQueueStallNotifyThreshold
	}
	return time.Duration(seconds) * time.Second
}

func queueStallNotifyKey(triggerID, target string) string {
	return triggerID + "\x00" + target
}

func triggerQueueStalledNotified(t *Trigger, target string) bool {
	if t == nil || target == "" || len(t.Meta) == 0 {
		return false
	}
	raw := strings.TrimSpace(t.Meta[triggerMetaQueueStalledNotified])
	if raw == "" {
		return false
	}
	for _, part := range strings.Split(raw, ",") {
		if strings.TrimSpace(part) == target {
			return true
		}
	}
	return false
}

// markTriggerQueueStalledNotified records that target has already received a
// one-time queue_stalled alert for t, using copy-on-write on t.Meta so
// concurrent flush snapshots never race on the prior map.
func markTriggerQueueStalledNotified(t *Trigger, target string) bool {
	if t == nil || target == "" || triggerQueueStalledNotified(t, target) {
		return false
	}
	nextMeta := maps.Clone(t.Meta)
	if nextMeta == nil {
		nextMeta = make(map[string]string, 1)
	}
	if prev := strings.TrimSpace(nextMeta[triggerMetaQueueStalledNotified]); prev != "" {
		nextMeta[triggerMetaQueueStalledNotified] = prev + "," + target
	} else {
		nextMeta[triggerMetaQueueStalledNotified] = target
	}
	t.Meta = nextMeta
	return true
}

func (sp *Super) scanQueueTimeouts() {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.queueTimeoutsLocked(true)
}

// Count only outstanding targets. A scan also remembers which waits have
// already been logged and injects a one-time lightweight `queue_stalled` notice
// to the Router when a queued worker message waits past the stall threshold
// (default 3m). Reading the queue never schedules work or writes state.
func (sp *Super) queueTimeoutsLocked(scan bool) queueTimeoutCounts {
	now, threshold := sp.now(), queueTimeoutThreshold()
	stallThreshold := sp.queueStallNotifyThresholdLocked()
	stats := queueTimeoutCounts{Worker: make(map[string]int)}
	due := make(map[queueTarget]bool)
	activeQueued := make(map[string]bool)
	type stalledNotice struct {
		trigger *Trigger
		worker  *Worker
		waited  time.Duration
	}
	var stalled []stalledNotice
	for _, t := range sp.st.Triggers {
		if t == nil || t.Status != "queued" || sp.isQuarantinedTriggerLocked(t) {
			continue
		}
		if sp.st.Settings.Paused || t.At.IsZero() {
			continue
		}
		waited := now.Sub(t.At)
		if scan && t.ID != "" {
			for _, target := range t.Targets {
				if target != "" && target != routerName {
					activeQueued[queueStallNotifyKey(t.ID, target)] = true
				}
			}
		}
		if waited < threshold {
			continue
		}
		if routerTriggerPriority(t) == routerTriggerPrioHumanMain &&
			(len(t.Targets) == 0 || slices.Contains(t.Targets, routerName)) &&
			!sp.isChatDeleteHeldLocked(t, now) && !sp.routerDelivering[t.ID] && !sp.isRouterTriggerHandledLocked(t.ID) {
			due[queueTarget{t, routerName}] = true
			stats.MainChat++
		}
		for _, target := range t.Targets {
			key := queueTarget{t, target}
			w := sp.st.Workers[target]
			if target == "" || target == routerName || due[key] || sp.workerQueueDelivering[key] > 0 ||
				(w != nil && (w.Stopped || (w.Ended && !workerCanRestorePane(w)) || sp.workerStopLocked(w) != nil || sp.isQuarantinedWorkerLocked(w))) {
				continue
			}
			due[key] = true
			stats.Worker[target]++
			if scan && stallThreshold > 0 && waited >= stallThreshold && t.ID != "" &&
				w != nil && !w.Ended && !w.Hibernating && !sp.isWorkerSlotWaitingLocked(w) {
				nkey := queueStallNotifyKey(t.ID, target)
				if !sp.queueStalledNotified[nkey] && !triggerQueueStalledNotified(t, target) {
					stalled = append(stalled, stalledNotice{trigger: t, worker: w, waited: waited})
				}
			}
		}
	}
	if scan && !sp.st.Settings.Paused {
		for key := range due {
			if !sp.queueTimedOut[key] {
				log.Printf("queue timeout: target=%q trigger=%q waited_sec=%d", key.target, key.trigger.ID, now.Sub(key.trigger.At)/time.Second)
			}
		}
		sp.queueTimedOut = due
		for k := range sp.queueStalledNotified {
			if !activeQueued[k] {
				delete(sp.queueStalledNotified, k)
			}
		}
		if len(stalled) > 0 {
			if sp.queueStalledNotified == nil {
				sp.queueStalledNotified = map[string]bool{}
			}
			bin := sp.cliBin()
			for _, st := range stalled {
				nkey := queueStallNotifyKey(st.trigger.ID, st.worker.Name)
				if sp.queueStalledNotified[nkey] || triggerQueueStalledNotified(st.trigger, st.worker.Name) {
					sp.queueStalledNotified[nkey] = true
					continue
				}
				sp.queueStalledNotified[nkey] = true
				markTriggerQueueStalledNotified(st.trigger, st.worker.Name)
				summary := fmt.Sprintf("queued message %s for worker %s waited %s (%s).", st.trigger.ID, st.worker.Name, st.waited.Round(time.Second), orStr(st.worker.Status, workerStatusUnknown))
				preview := clip(oneLine(st.trigger.Text), 120)
				text := fmt.Sprintf("queue_stalled: %s Preview: %q. Use `%s send --interrupt %s ...` to steer immediately, `%s queue cancel %s` to drop, or wait.",
					summary, preview, bin, st.worker.Name, bin, st.trigger.ID)
				meta := workerTriggerMeta(st.worker, workerTriggerQueueStalled, summary)
				meta["queued_trigger_id"] = st.trigger.ID
				sp.ingestLocked("system", orStr(st.worker.Thread, st.trigger.Thread), "watchdog", text, "", "", st.worker.Name, meta)
			}
		}
	}
	return stats
}

// workerWatchdogThreshold returns the stall threshold for a worker's Nth
// reminder within the same continuous working turn, backing off exponentially
// (for the default 12m base: 12m → 30m → 60m, capped at 60m).
func workerWatchdogThreshold(base time.Duration, alerts int) time.Duration {
	if base <= 0 {
		return 0
	}
	switch {
	case alerts <= 0:
		return base
	case alerts == 1:
		return base * 5 / 2
	default:
		return base * 5
	}
}

func isExtendedThinkingEffort(effort string) bool {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "xhigh", "max":
		return true
	default:
		return false
	}
}

// workerWatchdogUsesExtendedQuiet reports whether a worker legitimately spends
// longer quiet stretches without terminal output (high-reasoning xhigh/max
// thinking runs or ACP/bridge remote-orchestrated turns) and should start its
// silent stall check at 2.5× base (30m → 60m for the default 12m setting).
// Fast API error / hard-quota / auth-wall checks and dead-pane checks remain
// unaffected.
func workerWatchdogUsesExtendedQuiet(s *Server, w *Worker, liveKind string) bool {
	if w == nil {
		return false
	}
	if isBridgeOrACPWorkerKind(s, firstNonEmpty(liveKind, w.Kind)) {
		return true
	}
	model, effort, _ := resolveWorkerEffectiveRun(w)
	if isExtendedThinkingEffort(effort) {
		return true
	}
	if _, baked, ok := splitAgyModelEffort(model); ok && isExtendedThinkingEffort(baked) {
		return true
	}
	if _, baked, ok := splitPiModelThinking(model); ok && isExtendedThinkingEffort(baked) {
		return true
	}
	if baked, ok := cursorModelBakedEffort(model); ok && isExtendedThinkingEffort(baked) {
		return true
	}
	return false
}

// workerWatchdogThresholdFor returns the silent stall threshold for a worker's
// Nth reminder. Extended-quiet workers (xhigh/max thinking or ACP/bridge) start
// at 2.5× base (30m → 60m), while standard native TUIs keep the 1× base
// (12m → 30m → 60m) curve.
func workerWatchdogThresholdFor(base time.Duration, alerts int, extended bool) time.Duration {
	if base <= 0 {
		return 0
	}
	if extended {
		if alerts <= 0 {
			return base * 5 / 2
		}
		return base * 5
	}
	return workerWatchdogThreshold(base, alerts)
}

// workerWatchdogActiveThreshold returns the deadlock safety threshold when a
// working worker has live execution activity (an active background shell,
// monitor, or local child process), eliminating 12m/30m false alarms during
// legitimate long-running commands while still surfacing deadlocks after 5×
// base (60m for the default 12m setting).
func workerWatchdogActiveThreshold(base time.Duration, alerts int) time.Duration {
	if base <= 0 {
		return 0
	}
	th := workerWatchdogThreshold(base, alerts)
	if floor := base * 5; floor > th {
		return floor
	}
	return th
}

func (sp *Super) workerHasLocalProcessWork(ctx context.Context, paneID, kind string) bool {
	if sp != nil && sp.watchdogLocalWorkFn != nil {
		return sp.watchdogLocalWorkFn(ctx, paneID, kind)
	}
	if sp == nil || sp.s == nil {
		return false
	}
	return sp.s.paneHasLocalWork(ctx, paneID, kind)
}

// workerTranscriptHasActiveTool reports whether parsed transcript messages for
// the latest turn show an in-flight tool call without a subsequent terminal error.
func workerTranscriptHasActiveTool(msgs []*Message) bool {
	if len(msgs) == 0 {
		return false
	}
	turnStart := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i] != nil && (msgs[i].Kind == "user" || msgs[i].Kind == "retry") {
			turnStart = i + 1
			break
		}
	}
	hasRunningTool := false
	for _, m := range msgs[turnStart:] {
		if m == nil {
			continue
		}
		switch m.Kind {
		case "tool":
			switch strings.ToLower(strings.TrimSpace(m.Status)) {
			case "running", "in_progress", "pending":
				hasRunningTool = true
			}
		case "assistant":
			if m.Error {
				hasRunningTool = false
			}
		}
	}
	return hasRunningTool
}

// screenHasActiveACPTool checks an ACP bridge pane screen for an in-flight
// `● <tool>` indicator when no local transcript file is available.
func screenHasActiveACPTool(screen string) bool {
	lines := strings.Split(strings.ReplaceAll(screen, "\r\n", "\n"), "\n")
	start := 0
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "> ") {
			start = i + 1
			break
		}
	}
	openTools := 0
	for _, raw := range lines[start:] {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		if t == "❯" || strings.HasPrefix(t, "⚠ Error:") {
			return false
		}
		switch {
		case strings.HasPrefix(t, "● "):
			openTools++
		case strings.HasPrefix(t, "✓ "), strings.HasPrefix(t, "✗ "):
			if openTools > 0 {
				openTools--
			}
		}
	}
	return openTools > 0
}

// workerHasActiveACPTool reports whether an ACP/bridge worker is currently
// executing an in-flight tool call (e.g. a long-running remote/sandboxed tool
// whose process does not appear under the local PTY shell).
func (sp *Super) workerHasActiveACPTool(w *Worker, sess, paneID, screen string) bool {
	if sp == nil || sp.s == nil || w == nil {
		return false
	}
	if !isBridgeOrACPWorkerKind(sp.s, w.Kind) {
		return false
	}
	if workerMachineID(w) == "" && isHubLocalPane(paneID) {
		txKind := sp.s.resolveTranscriptKind(w.Kind)
		localPane, _ := split(paneID)
		var txPath, txFormat string
		if sess != "" {
			txPath, txFormat = sp.s.findTranscript(txKind, "id", sess, localPane, w.Cwd)
		}
		if txPath == "" && localPane != "" {
			txPath, txFormat = sp.s.findTranscript(txKind, "", "", localPane, w.Cwd)
		}
		if txPath != "" {
			tr := newTranscript(txPath, txFormat)
			tr.openTail()
			if msgs := tr.view(); len(msgs) > 0 {
				return workerTranscriptHasActiveTool(msgs)
			}
		}
	}
	return screenHasActiveACPTool(screen)
}

// watchdog is the external control loop: it restarts the router when work is
// waiting and flags workers that look stuck (screen unchanged while working).
func (sp *Super) watchdog(ctx context.Context, live map[string]liveAgent, routerAlive, routerStale bool) {
	sp.watchdogAt(ctx, live, routerAlive, routerStale, sp.now())
}

func (sp *Super) watchdogAt(ctx context.Context, live map[string]liveAgent, routerAlive, routerStale bool, now time.Time) {
	sp.mu.Lock()
	stall := time.Duration(sp.st.Settings.StallMinutes) * time.Minute
	var watch []workerObservation
	for _, w := range sp.st.Workers {
		if w != nil && !w.Ended && !w.Stopped && w.Status == workerStatusWorking && !sp.isQuarantinedWorkerLocked(w) {
			watch = append(watch, sp.observeWorkerLocked(w))
		}
	}
	sp.mu.Unlock()
	for _, obs := range watch {
		sp.watchWorker(ctx, obs, live[obs.name], stall, now)
	}
	sp.watchStartingWorkersAt(ctx, live, now)
	sp.watchRouter(ctx, live, stall, routerStale, now)
}

const workerWatchdogRescanInterval = 15 * time.Second

func (sp *Super) watchWorker(ctx context.Context, obs workerObservation, a liveAgent, stall time.Duration, now time.Time) {
	sp.watchWorkerAt(ctx, obs, a, stall, now, false)
}

func (sp *Super) watchWorkerAt(ctx context.Context, obs workerObservation, a liveAgent, stall time.Duration, now time.Time, useLiveClock bool) {
	if a.Pane == "" || (obs.paneID != "" && a.Pane != "" && obs.paneID != a.Pane) {
		return
	}
	res, err := sp.s.herdr.Read(ctx, a.Pane, "detection", "text", 0)
	if err != nil {
		return
	}
	if useLiveClock {
		now = sp.now()
	}
	h, workingHint := progressHashWithHint(res.Text)
	sp.mu.Lock()
	w := sp.observedWorkerLocked(obs)
	if w == nil {
		sp.mu.Unlock()
		return
	}
	snapshot := *cloneWorker(w)
	prevMark := sp.lastScreen[obs.name]
	_, hasPendingWall := sp.authWallPending[obs.name]
	skipRegexScan := h != "" &&
		prevMark.hash == h &&
		!hasPendingWall &&
		!prevMark.scanAt.IsZero() &&
		prevMark.paneID == a.Pane &&
		prevMark.title == a.TerminalTitle &&
		prevMark.workingHint == workingHint &&
		!now.Before(prevMark.scanAt) &&
		now.Sub(prevMark.scanAt) < workerWatchdogRescanInterval
	sp.mu.Unlock()
	if !skipRegexScan {
		sp.watchdogRegexScans.Add(1)
		lines := strings.Split(strings.ReplaceAll(res.Text, "\r\n", "\n"), "\n")
		boundary := analyzeCollieInputBoundary(lines, sp.workerAuthDetectOptions(&snapshot))
		start := workerRetryStart(lines, boundary)
		if wall, ok := detectCLIAuthWallWithBoundary(lines, boundary, start); ok {
			if sp.confirmWorkerAuthWall(obs, a.Pane, wall, now) {
				sp.failWorkerCLIAuthWall(obs, wall)
			}
			return
		}
		tail := workerActiveDiagnosticTail(workerScreenLines(lines, boundary, start))
		if !hasBackground(res.Text) {
			if msg, ok := workerHardQuotaLine(tail); ok {
				// Hard quota exhaustion cannot be fixed by the CLI's built-in retries;
				// abort early so the Router can switch to a backup engine.
				if sp.confirmWorkerAuthWall(obs, a.Pane, cliAuthWall{Rule: workerHardQuotaRule, Reason: msg}, now) {
					sp.failWorkerHardQuota(obs, msg)
				}
				return
			}
		}
		if errInfo, ok := sp.detectWorkerStaleAPIErrorWithLines(ctx, &snapshot, res.Text, a.TerminalTitle, tail); ok {
			if sp.confirmWorkerAuthWall(obs, a.Pane, cliAuthWall{Rule: workerStaleAPIErrorRule, Reason: errInfo.Message}, now) {
				sp.mu.Lock()
				if w := sp.observedWorkerLocked(obs); w != nil {
					sp.handleWorkerStaleWorkingErrorLocked(w, a.Pane, errInfo, h, now)
				}
				sp.mu.Unlock()
			}
			return
		}
	}
	txMod, hasTxMod := sp.s.workerTranscriptModTime(snapshot.Kind, firstNonEmpty(snapshot.Session, a.Session), a.Pane, workerMachineID(&snapshot), snapshot.Cwd)
	sp.mu.Lock()
	w = sp.observedWorkerLocked(obs)
	if w == nil {
		sp.mu.Unlock()
		return
	}
	if !skipRegexScan {
		delete(sp.authWallPending, obs.name)
	}
	sp.observeWorkerPostReportScreenLocked(obs.name, a.Pane, res, now)
	if sp.lastScreen == nil {
		sp.lastScreen = map[string]screenMark{}
	}
	if sp.workerWatchdog == nil {
		sp.workerWatchdog = map[string]workerWatchdogState{}
	}
	turnAt := sp.workerTurnAt[obs.name]
	ws := sp.workerWatchdog[obs.name]
	if (!turnAt.IsZero() && !ws.turnAt.Equal(turnAt)) || (!w.ReportAt.IsZero() && !ws.lastAlertAt.IsZero() && w.ReportAt.After(ws.lastAlertAt)) {
		ws = workerWatchdogState{turnAt: turnAt}
	} else if ws.turnAt.IsZero() && !turnAt.IsZero() {
		ws.turnAt = turnAt
	}
	m := sp.lastScreen[obs.name]
	if m.hash != h {
		sp.lastScreen[obs.name] = screenMark{
			hash:        h,
			since:       now,
			txMod:       txMod,
			scanAt:      now,
			paneID:      a.Pane,
			title:       a.TerminalTitle,
			workingHint: workingHint,
		}
		sp.workerWatchdog[obs.name] = ws
		sp.mu.Unlock()
		sp.maybeSelfHealBridgeStaleWorking(ctx, obs, &snapshot, a, res.Text, h, now)
		return
	}
	if !skipRegexScan {
		m.scanAt = now
		m.paneID = a.Pane
		m.title = a.TerminalTitle
		m.workingHint = workingHint
		sp.lastScreen[obs.name] = m
	}
	if hasTxMod && !txMod.IsZero() {
		if !m.txMod.IsZero() && txMod.After(m.txMod) {
			// Active transcript/output stream progress resets the stall clock
			// even when the bottom terminal viewport looks unchanged.
			m.since = now
			m.txMod = txMod
			m.flag = false
			sp.lastScreen[obs.name] = m
			sp.workerWatchdog[obs.name] = ws
			delete(sp.workerBridgeIdleProbe, obs.name)
			sp.mu.Unlock()
			return
		}
		if m.txMod.IsZero() {
			m.txMod = txMod
			sp.lastScreen[obs.name] = m
		}
	}
	extendedQuiet := workerWatchdogUsesExtendedQuiet(sp.s, &snapshot, a.Kind)
	baseThreshold := workerWatchdogThresholdFor(stall, ws.alerts, extendedQuiet)
	if baseThreshold <= 0 || now.Sub(m.since) < baseThreshold || (!ws.lastAlertAt.IsZero() && now.Sub(ws.lastAlertAt) < baseThreshold) {
		sp.workerWatchdog[obs.name] = ws
		sp.mu.Unlock()
		sp.maybeSelfHealBridgeStaleWorking(ctx, obs, &snapshot, a, res.Text, h, now)
		return
	}
	if isBridgeOrACPWorkerKind(sp.s, firstNonEmpty(a.Kind, snapshot.Kind)) && workerMachineID(&snapshot) == "" && isHubLocalPane(a.Pane) {
		sp.workerWatchdog[obs.name] = ws
		sp.mu.Unlock()
		if sp.maybeSelfHealBridgeStaleWorking(ctx, obs, &snapshot, a, res.Text, h, now) {
			return
		}
		sp.mu.Lock()
		w = sp.observedWorkerLocked(obs)
		if w == nil {
			sp.mu.Unlock()
			return
		}
		turnAt = sp.workerTurnAt[obs.name]
		ws = sp.workerWatchdog[obs.name]
		if (!turnAt.IsZero() && !ws.turnAt.Equal(turnAt)) || (!w.ReportAt.IsZero() && !ws.lastAlertAt.IsZero() && w.ReportAt.After(ws.lastAlertAt)) {
			ws = workerWatchdogState{turnAt: turnAt}
		} else if ws.turnAt.IsZero() && !turnAt.IsZero() {
			ws.turnAt = turnAt
		}
		m = sp.lastScreen[obs.name]
		if m.hash != h {
			sp.workerWatchdog[obs.name] = ws
			sp.mu.Unlock()
			return
		}
	}
	activeReason := ""
	if hasBackground(res.Text) {
		activeReason = "active background shell/monitor"
	} else {
		isLocal := workerMachineID(&snapshot) == ""
		isBridgeACP := isBridgeOrACPWorkerKind(sp.s, firstNonEmpty(a.Kind, snapshot.Kind))
		if isLocal || isBridgeACP {
			acpSess := firstNonEmpty(snapshot.Session, a.Session)
			acpSnap := snapshot
			acpSnap.Kind = firstNonEmpty(a.Kind, snapshot.Kind)
			sp.mu.Unlock()
			hasChild := false
			if isLocal {
				hasChild = sp.workerHasLocalProcessWork(ctx, a.Pane, snapshot.Kind)
			}
			hasACPTool := false
			if !hasChild && isBridgeACP {
				hasACPTool = sp.workerHasActiveACPTool(&acpSnap, acpSess, a.Pane, res.Text)
			}
			sp.mu.Lock()
			w = sp.observedWorkerLocked(obs)
			if w == nil {
				sp.mu.Unlock()
				return
			}
			turnAt = sp.workerTurnAt[obs.name]
			ws = sp.workerWatchdog[obs.name]
			if (!turnAt.IsZero() && !ws.turnAt.Equal(turnAt)) || (!w.ReportAt.IsZero() && !ws.lastAlertAt.IsZero() && w.ReportAt.After(ws.lastAlertAt)) {
				ws = workerWatchdogState{turnAt: turnAt}
			} else if ws.turnAt.IsZero() && !turnAt.IsZero() {
				ws.turnAt = turnAt
			}
			m = sp.lastScreen[obs.name]
			if m.hash != h {
				sp.workerWatchdog[obs.name] = ws
				sp.mu.Unlock()
				return
			}
			if hasChild {
				activeReason = "active child process"
			} else if hasACPTool {
				activeReason = "active ACP tool call"
			}
		}
	}
	threshold := baseThreshold
	if activeReason != "" {
		threshold = workerWatchdogActiveThreshold(stall, ws.alerts)
	}
	var fireMins int
	if threshold > 0 && now.Sub(m.since) >= threshold && (ws.lastAlertAt.IsZero() || now.Sub(ws.lastAlertAt) >= threshold) {
		ws.alerts++
		ws.lastAlertAt = now
		sp.workerWatchdog[obs.name] = ws
		m.flag = true
		sp.lastScreen[obs.name] = m
		fireMins = int(now.Sub(m.since).Minutes())
		if minTh := int(threshold.Minutes()); fireMins < minTh {
			fireMins = minTh
		}
	} else {
		sp.workerWatchdog[obs.name] = ws
	}
	if fireMins > 0 {
		summary := fmt.Sprintf("worker %s no progress for %dm ('working').", w.Name, fireMins)
		if activeReason != "" {
			summary = fmt.Sprintf("worker %s no output progress for %dm ('working', %s — verify not deadlocked).", w.Name, fireMins, activeReason)
		}
		text := fmt.Sprintf("watchdog: %s Check `%s show %s`.", summary, sp.cliBin(), w.Name)
		sp.ingestLocked("system", w.Thread, "watchdog", text, "", "", w.Name, workerTriggerMeta(w, workerTriggerWatchdog, summary))
	}
	sp.mu.Unlock()
}
