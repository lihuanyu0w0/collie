package collie

import (
	"context"
	"sort"
	"strings"
	"time"
)

// ---------------------------------------------------------------- trigger delivery & debounce

// isStandaloneCustomKind reports whether rawKind names a non-built-in
// standalone agent plugin (e.g. a derived custom TUI plugin with detect_as="codex").
func isStandaloneCustomKind(rawKind string) bool {
	k := strings.ToLower(strings.TrimSpace(rawKind))
	if k == "" {
		return false
	}
	_, builtin := kinds[k]
	return !builtin
}

// isCustomCodexTargetLocked reports whether target (router or worker) runs
// Codex through a custom TUI plugin or built-in engine command override rather
// than Herdr's native `agent.start --kind codex` path. Caller holds sp.mu.
func (sp *Super) isCustomCodexTargetLocked(target string, a liveAgent) (custom bool, needLocalOverrideCheck bool) {
	if sp == nil {
		return false, false
	}
	if sp.s != nil && sp.s.isCustomCommandPane(a.Pane) {
		return true, false
	}
	if target == routerName {
		rk := strings.ToLower(strings.TrimSpace(sp.effectiveRouterSettingsLocked().RouterKind))
		if isStandaloneCustomKind(rk) {
			return true, false
		}
		if kinds[rk] == "codex" {
			if ov, ok := sp.st.Settings.EngineOverrides["codex"]; ok && strings.TrimSpace(ov.Command) != "" {
				return true, false
			}
			return false, true
		}
		return false, false
	}
	if w := sp.st.Workers[target]; w != nil {
		if sp.s != nil && sp.s.isCustomCommandPane(w.PaneID) {
			return true, false
		}
		if isStandaloneCustomKind(w.Kind) {
			return true, false
		}
		if kinds[strings.ToLower(strings.TrimSpace(w.Kind))] == "codex" {
			if ov, ok := sp.st.Settings.EngineOverrides["codex"]; ok && strings.TrimSpace(ov.Command) != "" {
				return true, false
			}
			if w.Machine == "" && machineOf(firstNonEmpty(a.Pane, w.PaneID)) == "" {
				return false, true
			}
		}
	}
	return false, false
}

func (sp *Super) isCustomCodexTarget(target string, a liveAgent) bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	custom, checkLocal := sp.isCustomCodexTargetLocked(target, a)
	sp.mu.Unlock()
	if custom {
		return true
	}
	if checkLocal && sp.s != nil && sp.s.localBuiltinOverridePlugin("codex") != nil {
		return true
	}
	return false
}

// agentReadyForAckLocked is the lock-only readiness check for worker ACKs.
func (sp *Super) agentReadyForAckLocked(target string, a liveAgent) bool {
	if a.Kind == "" || a.Status == "blocked" || a.LaunchPending {
		return false
	}
	if a.Ready {
		return true
	}
	if a.Status == "unknown" || a.Status == "starting" || a.Status == "" {
		return false
	}
	if a.Kind != "codex" {
		return true
	}
	if a.Status == "done" {
		return true
	}
	custom, checkLocal := sp.isCustomCodexTargetLocked(target, a)
	if custom {
		return true
	}
	if checkLocal && sp.s != nil && sp.s.localBuiltinOverridePlugin("codex") != nil {
		return true
	}
	return false
}

// nativePaneShowingDialog performs an uncached live detection-screen check so
// neither the 3s status-probe cache nor a mid-turn dialog allows prompt text +
// Enter to be pasted into an interactive confirmation prompt.
func (sp *Super) nativePaneShowingDialog(ctx context.Context, pane string) bool {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || strings.TrimSpace(pane) == "" {
		return false
	}
	rctx, rcancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	rr, err := sp.s.herdr.Read(rctx, pane, "detection", "text", 0)
	rcancel()
	if err != nil || strings.TrimSpace(rr.Text) == "" {
		return false
	}
	if screenAsks(rr.Text) {
		sp.s.herdr.invalidateScreenProbe(pane)
		return true
	}
	return false
}

type deliveryReadyOpts struct {
	allowUnsentPaste      bool
	ignoreDeliveryBackoff bool
}

// agentReadyForDelivery reports whether a live agent pane can safely receive a
// queued prompt on this tick. In addition to dialog, auth-wall, and Codex boot
// checks, it enforces per-pane timeout backoff / circuit breaking and a live
// TUI composer readiness gate for slow-init native CLIs (such as Antigravity
// CLI) so large prompts are never injected before the TUI finishes booting or
// concatenated into a frozen composer.
func (sp *Super) agentReadyForDelivery(ctx context.Context, target string, a liveAgent, stale bool) bool {
	return sp.agentReadyForDeliveryOpts(ctx, target, a, stale, deliveryReadyOpts{})
}

// agentReadyForAck verifies liveness for post-delivery ACK checks without
// short-circuiting on unsent paste banners or delivery backoff, so swallowed
// Enter self-heal and circuit-open requeue can always drain routerPendingAck.
func (sp *Super) agentReadyForAck(ctx context.Context, target string, a liveAgent, stale bool) bool {
	return sp.agentReadyForDeliveryOpts(ctx, target, a, stale, deliveryReadyOpts{
		allowUnsentPaste:      true,
		ignoreDeliveryBackoff: true,
	})
}

func (sp *Super) agentReadyForDeliveryOpts(ctx context.Context, target string, a liveAgent, stale bool, opts deliveryReadyOpts) bool {
	if a.Kind == "" || a.Status == "blocked" || a.LaunchPending {
		return false
	}
	now := sp.now()
	canonKind := canonicalSessionKind(normalizeRouterLiveKind(a.Kind))
	nativeChecked := isNativeBypassCheckedKind(a.Kind) || canonKind == "agy"

	var screen string
	var hasScreen, readPresent, screenLoaded bool
	ensureScreen := func() {
		if screenLoaded {
			return
		}
		screenLoaded = true
		screen, hasScreen, readPresent = sp.readDetectionScreenWithPresence(ctx, a.Pane)
	}

	if a.Pane != "" && !opts.ignoreDeliveryBackoff {
		skipNow, needScreen := sp.checkPaneDeliveryCooldown(target, a, now)
		if skipNow {
			return false
		}
		if needScreen {
			ensureScreen()
			if !sp.evaluatePaneDeliveryBackoff(target, a, screen, hasScreen, now) {
				return false
			}
		}
	}

	authOptsForTarget := func(scr string) cliAuthDetectOptions {
		if target == routerName {
			return sp.routerScreenOptions(ctx, a.Pane, scr)
		}
		sp.mu.Lock()
		w := cloneWorker(sp.st.Workers[target])
		sp.mu.Unlock()
		return sp.workerAuthDetectOptions(w)
	}

	if nativeChecked && a.Pane != "" {
		ensureScreen()
		if hasScreen && screenAsks(screen) {
			sp.s.herdr.invalidateScreenProbe(a.Pane)
			if canonKind == "agy" && sp.hasPaneStartupGate(a.Pane) {
				_ = sp.evaluatePaneStartupGate(target, a, screen, hasScreen, readPresent, now)
			}
			return false
		}
		gated := canonKind == "agy" && sp.hasPaneStartupGate(a.Pane)
		if gated {
			if !sp.evaluatePaneStartupGate(target, a, screen, hasScreen, readPresent, now) {
				return false
			}
		}
		if hasScreen {
			idleBoundary := routerAtIdleBoundary(a.Status, stale)
			if idleBoundary {
				if !opts.allowUnsentPaste && screenHasUnsentPasteBanner(screen) {
					return false
				}
				if (!a.Ready || gated) && screenLooksLikeBareShell(screen) {
					return false
				}
				if a.Ready && !gated && screenHasStrictBareShellPrompt(screen) {
					return false
				}
				if ((!a.Ready || gated || canonKind == "agy") && screenLooksTUIBooting(screen)) || screenHasStartupFooter(screen) {
					return false
				}
				if canonKind == "agy" {
					if _, isAuth := detectCLIAuthWallEx(screen, authOptsForTarget(screen)); isAuth {
						return false
					}
				}
			} else if !a.Ready && screenLooksLikeBareShell(screen) {
				return false
			}
		}
	}

	if a.Ready {
		return true
	}
	if a.Status == "unknown" || a.Status == "starting" || a.Status == "" {
		return false
	}
	if canonKind != "codex" {
		if canonKind == "agy" && routerAtIdleBoundary(a.Status, stale) && hasScreen && !hasBackground(screen) && !screenLooksAgyReady(screen) {
			return false
		}
		return true
	}
	isCustom := sp.isCustomCodexTarget(target, a)
	if isCustom && sp.s != nil && sp.s.herdr != nil && a.Pane != "" {
		sp.s.herdr.MarkCustomCommand(a.Pane)
	}
	if isCustom && a.Status == "working" {
		return true
	}
	if target != routerName && a.Status == "working" {
		if _, stale := sp.workerStalePane(target); stale {
			return !sp.nativePaneShowingDialog(ctx, a.Pane)
		}
	}
	if !routerAtIdleBoundary(a.Status, stale) {
		return false
	}
	// Check live detection screen when Herdr leaves interactive_ready=false so
	// we never paste into a trust/approval dialog, auth wall, or booting TUI.
	ensureScreen()
	if hasScreen {
		if screenAsks(screen) {
			sp.s.herdr.invalidateScreenProbe(a.Pane)
			return false
		}
		if _, isAuth := detectCLIAuthWallEx(screen, authOptsForTarget(screen)); isAuth {
			return false
		}
		if screenLooksCodexBooting(screen) {
			return false
		}
	}
	if isCustom || a.Status == "done" {
		return true
	}
	// Native Codex idle (including stale "working") with interactive_ready=false:
	// require positive screen confirmation of the live interactive composer.
	return hasScreen && screenLooksCodexReady(screen)
}

// fromHuman keeps chat messages and immediate actions eligible to interrupt a turn.
func fromHuman(list []*Trigger) []*Trigger {
	var out []*Trigger
	for _, t := range list {
		if isPriorityTrigger(t) {
			out = append(out, t)
		}
	}
	return out
}

func isPriorityTrigger(t *Trigger) bool {
	return t != nil && (t.Source == "chat" || t.Immediate)
}

func isMainHumanTrigger(t *Trigger) bool {
	return t != nil && t.Source == "chat" && (t.Thread == "" || t.Thread == mainThread)
}

func mainHumanTriggers(list []*Trigger) []*Trigger {
	var out []*Trigger
	for _, t := range list {
		if isMainHumanTrigger(t) {
			out = append(out, t)
		}
	}
	return out
}

const (
	routerTriggerPrioHumanMain  = 0
	routerTriggerPrioHumanOther = 1
	routerTriggerPrioNormal     = 2
	routerTriggerPrioLow        = 3

	routerLowPrioDeferMaxAge = 3 * time.Minute
	maxDeliverBatchSize      = 20

	// Dual-track & typing-aware router coalescing windows:
	// - Option picks: 0ms immediate dispatch
	// - Web human: ~1s quiet window, auto-extended while typing/uploading (cap 7s)
	// - External channel human (Feishu, bridges): 1.8s quiet window (cap 4.5s)
	// - Non-human events (worker/timer/watchdog/peer/webhook): 3.5s quiet window (cap 6s)
	routerDebounceBackground       = 3500 * time.Millisecond
	routerDebounceBackgroundMax    = 6 * time.Second
	routerDebounceExternalHuman    = 1800 * time.Millisecond
	routerDebounceExternalHumanMax = 4500 * time.Millisecond
	routerDebounceWebHuman         = 1000 * time.Millisecond
	routerDebounceWebHumanMax      = 7 * time.Second
	routerTypingTTL                = 2200 * time.Millisecond
)

type routerDeliveryTrack int

const (
	routerTrackOptionPick routerDeliveryTrack = iota
	routerTrackWebHuman
	routerTrackExternalHuman
	routerTrackBackground
)

func routerTriggerTrack(t *Trigger) routerDeliveryTrack {
	if t != nil && t.Immediate {
		return routerTrackOptionPick
	}
	if t == nil || t.Source != "chat" {
		return routerTrackBackground
	}
	if strings.HasPrefix(t.Text, silentPickTriggerPrefix) || strings.HasPrefix(t.Text, silentDelegateTriggerPrefix) {
		return routerTrackOptionPick
	}
	if t.Channel != "" || cleanSourceLabel(t.SourceLabel) != "" || (t.From != "" && t.From != "you" && t.From != "human") {
		return routerTrackExternalHuman
	}
	return routerTrackWebHuman
}

// routerDeliveryWait returns how long the router should hold a queued batch to
// coalesce bursts before waking up, or 0 when ready to deliver immediately.
func routerDeliveryWait(list []*Trigger, typingUntil, now time.Time) time.Duration {
	if len(list) == 0 {
		return 0
	}
	var (
		hasWeb, hasExt, hasBg bool
		webFirst, webLast     time.Time
		extFirst, extLast     time.Time
		bgFirst, bgLast       time.Time
	)
	updateBounds := func(ts time.Time, has *bool, first, last *time.Time) {
		if ts.IsZero() {
			return
		}
		if !*has {
			*has = true
			*first, *last = ts, ts
			return
		}
		if ts.Before(*first) {
			*first = ts
		}
		if ts.After(*last) {
			*last = ts
		}
	}
	for _, t := range list {
		if t == nil {
			continue
		}
		switch routerTriggerTrack(t) {
		case routerTrackOptionPick:
			return 0
		case routerTrackWebHuman:
			updateBounds(t.At, &hasWeb, &webFirst, &webLast)
		case routerTrackExternalHuman:
			updateBounds(t.At, &hasExt, &extFirst, &extLast)
		default:
			updateBounds(t.At, &hasBg, &bgFirst, &bgLast)
		}
	}
	windowWait := func(first, last time.Time, quiet, maxWait time.Duration, activeUntil time.Time) time.Duration {
		capAt := first.Add(maxWait)
		if !now.Before(capAt) {
			return 0
		}
		due := last.Add(quiet)
		if !activeUntil.IsZero() && activeUntil.After(due) {
			due = activeUntil
		}
		if due.After(capAt) {
			due = capAt
		}
		if !now.Before(due) {
			return 0
		}
		return due.Sub(now)
	}
	if hasWeb || hasExt {
		best := time.Duration(-1)
		if hasWeb {
			best = windowWait(webFirst, webLast, routerDebounceWebHuman, routerDebounceWebHumanMax, typingUntil)
		}
		if hasExt {
			w := windowWait(extFirst, extLast, routerDebounceExternalHuman, routerDebounceExternalHumanMax, time.Time{})
			if best < 0 || w < best {
				best = w
			}
		}
		if best < 0 {
			return 0
		}
		return best
	}
	if hasBg {
		return windowWait(bgFirst, bgLast, routerDebounceBackground, routerDebounceBackgroundMax, time.Time{})
	}
	return 0
}

func (sp *Super) routerDebounceRemaining(list []*Trigger, now time.Time) time.Duration {
	if sp == nil || len(list) == 0 {
		return 0
	}
	sp.mu.Lock()
	disabled := sp.routerDebounceDisabled
	typingUntil := sp.webTypingUntil
	sp.mu.Unlock()
	if disabled {
		return 0
	}
	return routerDeliveryWait(list, typingUntil, now)
}

func (sp *Super) wakeRouterLoop() {
	if sp == nil || sp.routerWakeCh == nil {
		return
	}
	select {
	case sp.routerWakeCh <- struct{}{}:
	default:
	}
}

func (sp *Super) scheduleRouterDebounceWakeLocked(wait time.Duration, now time.Time) {
	if sp == nil || sp.routerWakeCh == nil || sp.routerDebounceDisabled {
		return
	}
	if wait <= 0 {
		sp.wakeRouterLoop()
		return
	}
	due := now.Add(wait)
	if sp.routerDebounceTimer != nil && !sp.routerDebounceDueAt.IsZero() && !due.Before(sp.routerDebounceDueAt) {
		return
	}
	if sp.routerDebounceTimer != nil {
		sp.routerDebounceTimer.Stop()
	}
	sp.routerDebounceDueAt = due
	sp.routerDebounceTimer = time.AfterFunc(wait, sp.wakeRouterLoop)
}

func (sp *Super) stopRouterDebounceTimer() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	if sp.routerDebounceTimer != nil {
		sp.routerDebounceTimer.Stop()
		sp.routerDebounceTimer = nil
	}
	if sp.chatDeleteHoldTimer != nil {
		sp.chatDeleteHoldTimer.Stop()
		sp.chatDeleteHoldTimer = nil
	}
	sp.routerDebounceDueAt = time.Time{}
	sp.mu.Unlock()
}

func (sp *Super) hasQueuedWebHumanLocked() bool {
	if sp == nil || sp.st == nil {
		return false
	}
	now := sp.now()
	for _, t := range sp.st.Triggers {
		if t != nil && t.Status == "queued" && routerTriggerTrack(t) == routerTrackWebHuman && !sp.isChatDeleteHeldLocked(t, now) {
			return true
		}
	}
	return false
}

// SetWebTyping updates the browser's active typing/uploading signal used to
// extend the Web human coalescing window (up to routerDebounceWebHumanMax).
// Clearing active while a Web human message is queued immediately pokes the
// router loop so dispatch happens without waiting for the next periodic tick.
func (sp *Super) SetWebTyping(active bool) {
	sp.setWebTypingAt(active, sp.now())
}

func (sp *Super) setWebTypingAt(active bool, now time.Time) {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	wasActive := now.Before(sp.webTypingUntil)
	if active {
		sp.webTypingUntil = now.Add(routerTypingTTL)
		sp.mu.Unlock()
		return
	}
	sp.webTypingUntil = time.Time{}
	shouldWake := wasActive && sp.hasQueuedWebHumanLocked()
	sp.mu.Unlock()
	if shouldWake {
		sp.wakeRouterLoop()
	}
}

func isWorkerTurnFinishedTrigger(t *Trigger) bool {
	if t == nil || t.Source != "worker" {
		return false
	}
	kind := t.Meta[triggerMetaKind]
	if len(t.Meta) == 0 {
		kind, _ = legacyWorkerTriggerDetails(t, workerTriggerName(t))
	}
	return kind == workerTriggerTurn
}

func routerTriggerPriority(t *Trigger) int {
	if t == nil {
		return routerTriggerPrioLow
	}
	if t.Source == "chat" {
		if t.Thread == "" || t.Thread == mainThread {
			return routerTriggerPrioHumanMain
		}
		return routerTriggerPrioHumanOther
	}
	if t.Immediate {
		return routerTriggerPrioHumanOther
	}
	if t.Action == "candidate" || t.Source == "timer" || isWorkerTurnFinishedTrigger(t) {
		return routerTriggerPrioLow
	}
	return routerTriggerPrioNormal
}

// routerBatchForDelivery orders queued router triggers by priority (human chat:main
// first, then other human chat, then urgent/actionable events such as worker reports,
// BLOCKED, exits and system notices, and finally low-priority background pings) before
// applying the batch size cap. Whenever the router is being woken, ready low-priority
// events already sitting in the queue are piggybacked into the same batch rather than
// deferred into an artificial extra LLM turn; aged low-priority pings (>=
// routerLowPrioDeferMaxAge) sort ahead of fresh low-priority pings so burst truncation
// never starves them.
func routerBatchForDelivery(list []*Trigger, now time.Time, maxBatch int) []*Trigger {
	if len(list) == 0 {
		return nil
	}
	out := make([]*Trigger, 0, len(list))
	for _, t := range list {
		if t == nil {
			continue
		}
		out = append(out, t)
	}
	effPrio := func(t *Trigger) int {
		p := routerTriggerPriority(t)
		if p == routerTriggerPrioLow && !t.At.IsZero() && now.Sub(t.At) >= routerLowPrioDeferMaxAge {
			return routerTriggerPrioNormal
		}
		return p
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := effPrio(out[i]), effPrio(out[j])
		if pi != pj {
			return pi < pj
		}
		return out[i].At.Before(out[j].At)
	})
	if maxBatch > 0 && len(out) > maxBatch {
		out = out[:maxBatch]
	}
	return out
}

func (sp *Super) rerouteToRouter(target string, list []*Trigger, ref workerRef) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	w := sp.st.Workers[target]
	if sp.st.Settings.Paused || (ref.generation != 0 && sp.workerForRefLocked(ref) == nil) ||
		(ref.generation == 0 && w != nil) {
		return
	}
	// Known workers can be starting, reconnecting, or rolling back a close.
	// Reconciliation must confirm the worker has ended before falling back.
	if w != nil && (!w.Ended || w.Stopped || w.Hibernating || !workerCanRestorePane(w) || sp.isQuarantinedWorkerLocked(w)) {
		return
	}
	changed := false
	for _, t := range list {
		if t.Status == "queued" && contains(t.Targets, target) {
			t.Targets = replace(t.Targets, target, routerName)
			changed = true
		}
	}
	if changed {
		sp.changedLocked()
	}
}

func replace(list []string, from, to string) []string {
	out := []string{}
	for _, x := range list {
		if x == from {
			x = to
		}
		if !contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}
