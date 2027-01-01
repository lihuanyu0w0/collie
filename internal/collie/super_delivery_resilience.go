package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

const (
	defaultPaneStartupSettleDelay       = 1500 * time.Millisecond
	defaultPaneStartupMaxWait           = 45 * time.Second
	defaultHandoverPromptTimeout        = 8 * time.Second
	defaultDeliveryCircuitThreshold     = 3
	defaultDeliveryCircuitProbeInterval = 30 * time.Second
	deliveryCircuitNotifyDedupWindow    = 10 * time.Minute
)

var (
	defaultDeliveryTimeoutBackoffs = []time.Duration{
		5 * time.Second,
		15 * time.Second,
		60 * time.Second,
	}
	defaultDeliveryRejectBackoffs = []time.Duration{
		3 * time.Second,
		6 * time.Second,
		12 * time.Second,
		24 * time.Second,
		30 * time.Second,
	}
)

// paneStartupGate holds cold-start TUI readiness state for freshly launched
// slow-init CLIs (such as Antigravity CLI, which may spend 10-20s loading
// conversation indexes after herdr already marks the pane ready).
type paneStartupGate struct {
	kind         string
	launchedAt   time.Time
	firstReadyAt time.Time
	sawNotReady  bool
}

// panePromptBackoff tracks consecutive prompt timeouts or rejections on one
// pane so a frozen/wedged TUI pane backs off exponentially and circuit-breaks
// instead of looping every tick and concatenating events into a stuck composer.
type panePromptBackoff struct {
	paneID              string
	consecutiveTimeouts int
	consecutiveRejects  int
	rejectStatus        string
	rejectReady         bool
	rejectStateSeq      uint64
	nextRetryAt         time.Time
	circuitOpen         bool
	circuitHalfOpen     bool
	circuitStuckPaste   bool
	circuitProbeCount   int
	circuitOpenedAt     time.Time
	circuitScreenHash   string
	lastErr             string
	notifiedAt          time.Time
}

// isSlowInitNativeTUIKind reports whether a canonical native CLI kind requires
// positive on-screen TUI composer confirmation after launch before receiving
// large prompts.
func isSlowInitNativeTUIKind(kind string) bool {
	return canonicalSessionKind(normalizeRouterLiveKind(kind)) == "agy"
}

func (sp *Super) paneStartupSettleDuration() time.Duration {
	if sp == nil {
		return defaultPaneStartupSettleDelay
	}
	sp.mu.Lock()
	d := sp.paneStartupSettleDelay
	sp.mu.Unlock()
	if d > 0 {
		return d
	}
	return defaultPaneStartupSettleDelay
}

func (sp *Super) paneStartupMaxWaitDuration() time.Duration {
	if sp == nil {
		return defaultPaneStartupMaxWait
	}
	sp.mu.Lock()
	d := sp.paneStartupMaxWait
	sp.mu.Unlock()
	if d > 0 {
		return d
	}
	return defaultPaneStartupMaxWait
}

func (sp *Super) handoverPromptBudget() time.Duration {
	if sp == nil {
		return defaultHandoverPromptTimeout
	}
	sp.mu.Lock()
	d := sp.handoverPromptTimeout
	sp.mu.Unlock()
	if d > 0 {
		return d
	}
	return defaultHandoverPromptTimeout
}

// handoverPromptContext returns a bounded context for delivering a handover
// prompt so an unresponsive old engine fails fast instead of blocking the
// caller for the default 30s socket read timeout.
func (sp *Super) handoverPromptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	budget := sp.handoverPromptBudget()
	if ctx == nil {
		return context.WithTimeout(context.Background(), budget)
	}
	return context.WithTimeout(ctx, budget)
}

func (sp *Super) deliveryTimeoutBackoffLocked(n int) time.Duration {
	schedule := defaultDeliveryTimeoutBackoffs
	if len(sp.deliveryTimeoutBackoffs) > 0 {
		schedule = sp.deliveryTimeoutBackoffs
	}
	if n <= 0 || len(schedule) == 0 {
		return 0
	}
	if n > len(schedule) {
		return schedule[len(schedule)-1]
	}
	return schedule[n-1]
}

func (sp *Super) deliveryRejectBackoffLocked(n int) time.Duration {
	schedule := defaultDeliveryRejectBackoffs
	if len(sp.deliveryRejectBackoffs) > 0 {
		schedule = sp.deliveryRejectBackoffs
	}
	// Allow one immediate retry for a single transient rejection; back off
	// exponentially from the 2nd consecutive unchanged rejection onward.
	idx := n - 2
	if idx < 0 || len(schedule) == 0 {
		return 0
	}
	if idx >= len(schedule) {
		return schedule[len(schedule)-1]
	}
	return schedule[idx]
}

func (sp *Super) deliveryCircuitThresholdLocked() int {
	if sp != nil && sp.deliveryCircuitThreshold > 0 {
		return sp.deliveryCircuitThreshold
	}
	return defaultDeliveryCircuitThreshold
}

func (sp *Super) deliveryCircuitProbeIntervalLocked() time.Duration {
	if sp != nil && sp.deliveryCircuitProbeInterval > 0 {
		return sp.deliveryCircuitProbeInterval
	}
	return defaultDeliveryCircuitProbeInterval
}

// armPaneStartupGateLocked records a freshly launched slow-init TUI pane so
// delivery waits until its interactive composer is visibly rendered on screen.
// Caller holds sp.mu.
func (sp *Super) armPaneStartupGateLocked(paneID, kind string, now time.Time) {
	if sp == nil {
		return
	}
	paneID = strings.TrimSpace(paneID)
	canon := canonicalSessionKind(normalizeRouterLiveKind(kind))
	if paneID == "" || !isSlowInitNativeTUIKind(canon) {
		return
	}
	if now.IsZero() {
		now = sp.now()
	}
	if sp.paneStartupGates == nil {
		sp.paneStartupGates = map[string]*paneStartupGate{}
	}
	sp.paneStartupGates[paneID] = &paneStartupGate{
		kind:       canon,
		launchedAt: now,
	}
}

func (sp *Super) clearPaneStartupGateLocked(paneID string) {
	if sp == nil || sp.paneStartupGates == nil {
		return
	}
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return
	}
	delete(sp.paneStartupGates, paneID)
}

func (sp *Super) clearPaneDeliveryBackoffLocked(paneID string) {
	if sp == nil || sp.paneDeliveryBackoff == nil {
		return
	}
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return
	}
	delete(sp.paneDeliveryBackoff, paneID)
}

// clearRouterDeliveryBackoffLocked clears backoff/circuit and startup-gate
// state for all pane IDs currently associated with the resident router.
// Caller holds sp.mu.
func (sp *Super) clearRouterDeliveryBackoffLocked(extraPanes ...string) {
	if sp == nil {
		return
	}
	clearBoth := func(p string) {
		sp.clearPaneDeliveryBackoffLocked(p)
		sp.clearPaneStartupGateLocked(p)
	}
	for _, p := range extraPanes {
		clearBoth(p)
	}
	clearBoth(sp.routerTurnPane)
	clearBoth(sp.routerWorkingPane)
	if c := sp.routerCanonicalLocked(); c != nil {
		clearBoth(c.PaneID)
	}
	sp.liveMu.Lock()
	lastPane := sp.lastRouterPane
	sp.liveMu.Unlock()
	clearBoth(lastPane)
	clearBoth(routerName)
}

func (sp *Super) isPaneDeliveryCircuitOpenLocked(paneID string) bool {
	if sp == nil || sp.paneDeliveryBackoff == nil {
		return false
	}
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return false
	}
	st := sp.paneDeliveryBackoff[paneID]
	return st != nil && st.circuitOpen
}

// isPaneDeliveryUnresponsiveForHandoverLocked reports whether paneID is
// currently circuit-broken or cooling down after a recent prompt timeout so a
// handover attempt fails fast into cold-switch fallback instead of being
// misclassified as ErrHandoverRouterBusy. Caller holds sp.mu.
func (sp *Super) isPaneDeliveryUnresponsiveForHandoverLocked(paneID string, now time.Time) bool {
	if sp == nil || sp.paneDeliveryBackoff == nil {
		return false
	}
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return false
	}
	st := sp.paneDeliveryBackoff[paneID]
	if st == nil {
		return false
	}
	if st.circuitOpen {
		return true
	}
	return st.consecutiveTimeouts > 0 && !st.nextRetryAt.IsZero() && now.Before(st.nextRetryAt)
}

// routerDeliveryUnresponsiveLocked reports whether the active router pane has
// tripped the delivery timeout circuit breaker or is cooling down after a
// recent prompt timeout, so cold-switch / restart paths never deadlock behind
// a frozen pane. Caller holds sp.mu.
func (sp *Super) routerDeliveryUnresponsiveLocked() bool {
	if sp == nil || len(sp.paneDeliveryBackoff) == 0 {
		return false
	}
	now := sp.now()
	check := func(p string) bool {
		return p != "" && sp.isPaneDeliveryUnresponsiveForHandoverLocked(p, now)
	}
	if check(sp.routerWorkingPane) || check(sp.routerTurnPane) || check(routerName) {
		return true
	}
	if c := sp.routerCanonicalLocked(); c != nil && check(c.PaneID) {
		return true
	}
	sp.liveMu.Lock()
	lastPane := sp.lastRouterPane
	sp.liveMu.Unlock()
	return check(lastPane)
}

// checkHandoverTargetReadiness verifies whether a live router pane can accept
// a memory-flush handover prompt. It distinguishes genuinely busy/transient
// states (dialog, active turn, launch_pending -> ErrHandoverRouterBusy) from
// wedged/unusable states (timeout backoff/circuit open, stuck unsent paste,
// bare shell, booting TUI, auth wall, repeated reject backoff on idle pane ->
// ErrHandoverPromptFailed wrapping ErrHandoverPaneUnresponsive) so callers
// cold-fallback cleanly instead of looping 409 or 1.5s re-queues.
func (sp *Super) checkHandoverTargetReadiness(ctx context.Context, a liveAgent, stale bool) error {
	if a.Kind == "" || a.Status == "blocked" || a.LaunchPending {
		return ErrHandoverRouterBusy
	}
	now := sp.now()
	canonKind := canonicalSessionKind(normalizeRouterLiveKind(a.Kind))
	nativeChecked := isNativeBypassCheckedKind(a.Kind) || canonKind == "agy"

	if a.Pane != "" {
		sp.mu.Lock()
		st := sp.paneDeliveryBackoff[a.Pane]
		unresponsive := sp.isPaneDeliveryUnresponsiveForHandoverLocked(a.Pane, now)
		rejectCooling := st != nil && !st.circuitOpen && st.consecutiveTimeouts == 0 && st.consecutiveRejects > 0 &&
			!st.nextRetryAt.IsZero() && now.Before(st.nextRetryAt) &&
			a.Status == st.rejectStatus && a.Ready == st.rejectReady &&
			(a.StateSeq == 0 || st.rejectStateSeq == 0 || a.StateSeq == st.rejectStateSeq)
		sp.mu.Unlock()
		if unresponsive {
			return fmt.Errorf("%w: %w (%s)", ErrHandoverPromptFailed, ErrHandoverPaneUnresponsive, a.Pane)
		}
		if rejectCooling && routerAtIdleBoundary(a.Status, stale) {
			return fmt.Errorf("%w: %w (%s: repeated prompt rejection)", ErrHandoverPromptFailed, ErrHandoverPaneUnresponsive, a.Pane)
		}
	}

	if nativeChecked && a.Pane != "" {
		screen, hasScreen, readPresent := sp.readDetectionScreenWithPresence(ctx, a.Pane)
		if hasScreen && screenAsks(screen) {
			sp.s.herdr.invalidateScreenProbe(a.Pane)
			return ErrHandoverRouterBusy
		}
		if canonKind == "agy" && sp.hasPaneStartupGate(a.Pane) {
			if !sp.evaluatePaneStartupGate(routerName, a, screen, hasScreen, readPresent, now) {
				return fmt.Errorf("%w: %w (%s: agy still booting)", ErrHandoverPromptFailed, ErrHandoverPaneUnresponsive, a.Pane)
			}
		}
		if hasScreen && routerAtIdleBoundary(a.Status, stale) {
			if screenHasUnsentPasteBanner(screen) {
				return fmt.Errorf("%w: %w (%s: unsent paste stuck in composer)", ErrHandoverPromptFailed, ErrHandoverPaneUnresponsive, a.Pane)
			}
			if (!a.Ready && screenLooksLikeBareShell(screen)) || screenHasStrictBareShellPrompt(screen) {
				return fmt.Errorf("%w: %w (%s: bare shell prompt)", ErrHandoverPromptFailed, ErrHandoverPaneUnresponsive, a.Pane)
			}
			if ((!a.Ready || canonKind == "agy") && screenLooksTUIBooting(screen)) || screenHasStartupFooter(screen) {
				return fmt.Errorf("%w: %w (%s: TUI still booting)", ErrHandoverPromptFailed, ErrHandoverPaneUnresponsive, a.Pane)
			}
			if canonKind == "agy" || canonKind == "codex" {
				if _, isAuth := detectCLIAuthWallEx(screen, sp.routerScreenOptions(ctx, a.Pane, screen)); isAuth {
					return fmt.Errorf("%w: %w (%s: CLI auth wall)", ErrHandoverPromptFailed, ErrHandoverPaneUnresponsive, a.Pane)
				}
			}
			if canonKind == "agy" && !a.Ready && !hasBackground(screen) && !screenLooksActivelyWorking(screen) && !screenLooksAgyReady(screen) {
				return fmt.Errorf("%w: %w (%s: agy composer not ready)", ErrHandoverPromptFailed, ErrHandoverPaneUnresponsive, a.Pane)
			}
		}
	}

	if !sp.agentReadyForDelivery(ctx, routerName, a, stale) {
		return ErrHandoverRouterBusy
	}
	return nil
}

func (sp *Super) hasPaneStartupGate(paneID string) bool {
	if sp == nil || strings.TrimSpace(paneID) == "" {
		return false
	}
	sp.mu.Lock()
	_, ok := sp.paneStartupGates[strings.TrimSpace(paneID)]
	sp.mu.Unlock()
	return ok
}

// checkPaneDeliveryCooldown performs a lock-only fast check before reading the
// pane screen. When skipNow is true, delivery is suppressed with zero RPCs;
// when needScreen is true, the caller must run evaluatePaneDeliveryBackoff with
// the live detection screen.
func (sp *Super) checkPaneDeliveryCooldown(target string, a liveAgent, now time.Time) (skipNow, needScreen bool) {
	if sp == nil || strings.TrimSpace(a.Pane) == "" {
		return false, false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	st := sp.paneDeliveryBackoff[a.Pane]
	if st == nil {
		return false, false
	}
	if !st.circuitOpen && st.consecutiveTimeouts == 0 && st.consecutiveRejects > 0 {
		if a.Status != st.rejectStatus || a.Ready != st.rejectReady ||
			(a.StateSeq != 0 && st.rejectStateSeq != 0 && a.StateSeq != st.rejectStateSeq) {
			delete(sp.paneDeliveryBackoff, a.Pane)
			return false, false
		}
	}
	if !st.nextRetryAt.IsZero() && now.Before(st.nextRetryAt) {
		if target == routerName && !st.circuitOpen {
			sp.scheduleRouterDebounceWakeLocked(st.nextRetryAt.Sub(now), now)
		}
		return true, false
	}
	return false, st.circuitOpen || st.consecutiveTimeouts > 0
}

// readDetectionScreenWithPresence reads a pane's live detection screen within
// a short bounded timeout, distinguishing an implemented read response
// (present=true, even if text is currently blank) from an unimplemented mock
// or read failure.
func (sp *Super) readDetectionScreenWithPresence(ctx context.Context, pane string) (screen string, hasScreen bool, present bool) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || strings.TrimSpace(pane) == "" {
		return "", false, false
	}
	rctx, rcancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	rr, ok, err := sp.s.herdr.readWithPresence(rctx, pane, "detection", "text", 0)
	rcancel()
	if err != nil {
		return "", false, false
	}
	return rr.Text, strings.TrimSpace(rr.Text) != "", ok
}

// evaluatePaneStartupGate verifies that a freshly launched slow-init TUI pane
// (e.g. Antigravity CLI) has visibly rendered its live interactive composer on
// screen and completed a brief settle grace before receiving prompts.
func (sp *Super) evaluatePaneStartupGate(target string, a liveAgent, screen string, hasScreen, readPresent bool, now time.Time) bool {
	if sp == nil || strings.TrimSpace(a.Pane) == "" {
		return true
	}
	canon := canonicalSessionKind(normalizeRouterLiveKind(a.Kind))
	settle := sp.paneStartupSettleDuration()
	maxWait := sp.paneStartupMaxWaitDuration()

	sp.mu.Lock()
	gate := sp.paneStartupGates[a.Pane]
	if gate == nil {
		sp.mu.Unlock()
		return true
	}
	elapsed := now.Sub(gate.launchedAt)
	// If the pane read endpoint is not supported (e.g. minimal mock), never stall.
	if !readPresent {
		delete(sp.paneStartupGates, a.Pane)
		sp.mu.Unlock()
		return true
	}

	readyNow := hasScreen && screenLooksAgyReady(screen)
	if !readyNow {
		gate.sawNotReady = true
		gate.firstReadyAt = time.Time{}
		if elapsed >= maxWait {
			// Even past maxWait, never inject into a clearly booting, shell,
			// dialog, auth-wall, or stuck-paste screen.
			if hasScreen && (screenLooksLikeBareShell(screen) || screenLooksTUIBooting(screen) ||
				screenAsks(screen) || screenHasUnsentPasteBanner(screen)) {
				sp.mu.Unlock()
				return false
			}
			delete(sp.paneStartupGates, a.Pane)
			sp.mu.Unlock()
			log.Printf("pane startup gate released after max wait: target=%s pane=%s kind=%s elapsed=%s",
				target, a.Pane, canon, elapsed.Round(time.Millisecond))
			return true
		}
		sp.mu.Unlock()
		return false
	}

	// Screen positively displays the live TUI composer. If we previously saw
	// the pane booting/blank, require a short settle grace so the TUI finishes
	// mounting input/paste handlers before accepting a large prompt.
	if gate.sawNotReady && settle > 0 {
		if gate.firstReadyAt.IsZero() {
			gate.firstReadyAt = now
			if target == routerName {
				sp.scheduleRouterDebounceWakeLocked(settle, now)
			}
			sp.mu.Unlock()
			return false
		}
		if rem := settle - now.Sub(gate.firstReadyAt); rem > 0 {
			if target == routerName {
				sp.scheduleRouterDebounceWakeLocked(rem, now)
			}
			sp.mu.Unlock()
			return false
		}
	}

	delete(sp.paneStartupGates, a.Pane)
	sp.mu.Unlock()
	if gate.sawNotReady {
		log.Printf("pane startup ready: target=%s pane=%s kind=%s elapsed=%s",
			target, a.Pane, canon, elapsed.Round(time.Millisecond))
	}
	return true
}

// evaluatePaneDeliveryBackoff checks per-pane timeout backoff and circuit
// breaker state before attempting herdr.Prompt. While a circuit is open, it
// suppresses prompt writes and only performs periodic read-only screen probes
// to detect genuine recovery (half-open).
func (sp *Super) evaluatePaneDeliveryBackoff(target string, a liveAgent, screen string, hasScreen bool, now time.Time) bool {
	if sp == nil || strings.TrimSpace(a.Pane) == "" {
		return true
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()

	st := sp.paneDeliveryBackoff[a.Pane]
	if st == nil {
		return true
	}
	if !st.circuitOpen {
		// Reject-only backoff clears immediately if herdr reports a live state
		// transition on the pane (status, ready flag, or state_change_seq).
		if st.consecutiveTimeouts == 0 && st.consecutiveRejects > 0 {
			if a.Status != st.rejectStatus || a.Ready != st.rejectReady ||
				(a.StateSeq != 0 && st.rejectStateSeq != 0 && a.StateSeq != st.rejectStateSeq) {
				delete(sp.paneDeliveryBackoff, a.Pane)
				return true
			}
		}
		if !st.nextRetryAt.IsZero() && now.Before(st.nextRetryAt) {
			if target == routerName {
				sp.scheduleRouterDebounceWakeLocked(st.nextRetryAt.Sub(now), now)
			}
			return false
		}
		// Even after backoff expires following a timeout, never inject another
		// prompt if the composer visibly still holds an unsent paste block.
		if st.consecutiveTimeouts > 0 && hasScreen && screenHasUnsentPasteBanner(screen) {
			sp.openPaneDeliveryCircuitLocked(target, a.Pane, st, screen, true, "unsent paste still stuck in composer", now)
			return false
		}
		return true
	}

	// Circuit is open: suppress all prompt retries until the read-only probe
	// interval elapses.
	if !st.nextRetryAt.IsZero() && now.Before(st.nextRetryAt) {
		return false
	}

	probeInterval := sp.deliveryCircuitProbeIntervalLocked()
	nextProbeWait := sp.circuitProbeDelayLocked(st.circuitProbeCount, probeInterval)
	if hasScreen && screenHasUnsentPasteBanner(screen) {
		st.circuitStuckPaste = true
		st.circuitScreenHash = progressHash(screen)
		st.nextRetryAt = now.Add(nextProbeWait)
		return false
	}

	// Passive read-only recovery probe:
	// - Dirty/stuck-paste circuits strictly require the stuck paste to vanish
	//   AND the screen to have visibly changed to a clean idle prompt (ignoring
	//   background tasks like "1 shell" or "1 subagent").
	// - Clean-idle circuits (transient timeouts on an otherwise healthy idle
	//   prompt) do NOT require the idle screen to spontaneously mutate; once
	//   the timed cooldown elapses and the screen remains a clean idle prompt
	//   (ignoring background tasks), allow a single bounded half-open probe.
	canonKind := canonicalSessionKind(normalizeRouterLiveKind(a.Kind))
	nativeChecked := isNativeBypassCheckedKind(a.Kind) || canonKind == "agy"
	screenCleanIdle := !hasScreen ||
		(!screenAsks(screen) &&
			!screenLooksActivelyWorking(screen) &&
			!screenLooksTUIBooting(screen) &&
			((nativeChecked && !screenLooksLikeBareShell(screen) &&
				(screenHasIdlePromptIgnoringBg(screen) || hasBareAgentPromptBottom(bottomNonEmptyLines(screen, 8)))) ||
				(!nativeChecked && !screenHasStrictBareShellPrompt(screen))))
	if st.circuitStuckPaste {
		if hasScreen && screenCleanIdle {
			h := progressHash(screen)
			if st.circuitScreenHash == "" || h != st.circuitScreenHash {
				st.circuitOpen = false
				st.circuitHalfOpen = true
				st.circuitStuckPaste = false
				st.nextRetryAt = time.Time{}
				log.Printf("delivery circuit half-open (stuck paste cleared): target=%s pane=%s", target, a.Pane)
				return true
			}
		}
		st.nextRetryAt = now.Add(nextProbeWait)
		return false
	}
	if screenCleanIdle {
		st.circuitOpen = false
		st.circuitHalfOpen = true
		st.nextRetryAt = time.Time{}
		log.Printf("delivery circuit half-open (timed clean-idle probe): target=%s pane=%s", target, a.Pane)
		return true
	}
	st.nextRetryAt = now.Add(nextProbeWait)
	return false
}

func (sp *Super) circuitProbeDelayLocked(probeCount int, base time.Duration) time.Duration {
	if base <= 0 {
		base = defaultDeliveryCircuitProbeInterval
	}
	shift := probeCount
	if shift < 0 {
		shift = 0
	}
	if shift > 2 {
		shift = 2
	}
	return base << shift
}

// openPaneDeliveryCircuitLocked transitions a pane into open-circuit state.
// Router circuit breaks emit a deduplicated error notice in the human main chat
// (human intervention required). Single-worker circuit breaks never inject a
// red error card into main chat: they record LastError / error status on the
// worker (for the worker drawer & terminal inspection) and notify the router
// via workerTriggerError so the router can self-heal or stop-loss.
// Caller holds sp.mu.
func (sp *Super) openPaneDeliveryCircuitLocked(target, paneID string, st *panePromptBackoff, screen string, stuckPaste bool, reason string, now time.Time) {
	wasOpen := st.circuitOpen
	wasHalfOpen := st.circuitHalfOpen
	st.circuitOpen = true
	st.circuitHalfOpen = false
	if stuckPaste || (strings.TrimSpace(screen) != "" && screenHasUnsentPasteBanner(screen)) {
		st.circuitStuckPaste = true
	}
	if wasHalfOpen {
		st.circuitProbeCount++
	}
	if st.circuitOpenedAt.IsZero() {
		st.circuitOpenedAt = now
	}
	if strings.TrimSpace(screen) != "" {
		st.circuitScreenHash = progressHash(screen)
	}
	if reason != "" {
		st.lastErr = reason
	}
	st.nextRetryAt = now.Add(sp.circuitProbeDelayLocked(st.circuitProbeCount, sp.deliveryCircuitProbeIntervalLocked()))
	if !wasOpen {
		log.Printf("delivery circuit open: target=%s pane=%s timeouts=%d stuck_paste=%v reason=%s",
			target, paneID, st.consecutiveTimeouts, st.circuitStuckPaste, clip(oneLine(st.lastErr), 180))
	}
	if !st.notifiedAt.IsZero() && now.Sub(st.notifiedAt) < deliveryCircuitNotifyDedupWindow {
		return
	}
	st.notifiedAt = now
	if target == routerName {
		text := "Collie 终端连续投递超时（可能已卡死），已暂停继续向该终端发送消息以免拼串；可以直接切换引擎或重启 Collie（磁盘记忆不会丢失）"
		dup := false
		for i := len(sp.st.Entries) - 1; i >= 0 && i >= len(sp.st.Entries)-6; i-- {
			if e := sp.st.Entries[i]; e.Role == "event" && e.Ref == routerName && e.Tone == "error" && e.Text == text && now.Sub(e.At) < deliveryCircuitNotifyDedupWindow {
				dup = true
				break
			}
		}
		if !dup {
			sp.addEntryLocked("event", mainThread, text, routerName, "error")
		} else {
			sp.changedLocked()
		}
		return
	}
	w := sp.st.Workers[target]
	if w == nil || w.Ended || w.Stopped {
		return
	}
	if w.PaneID != "" && paneID != "" && w.PaneID != paneID {
		return
	}
	errMsg := "终端连续投递超时，已暂停投递"
	if detail := clip(oneLine(st.lastErr), 160); detail != "" {
		errMsg = clip(errMsg+"："+detail, 200)
	}
	sp.transitionWorkerDeliveryCircuitLocked(w, errMsg)
	body := fmt.Sprintf("worker %s terminal timed out on prompt delivery (%d consecutive timeouts, pane %s); paused further prompt injection to avoid composer corruption — inspect, restart, or switch engine.", target, st.consecutiveTimeouts, paneID)
	sp.ingestWorkerTriggerLocked(w, workerTriggerError, body, "终端连续投递超时，已暂停投递")
}

func (sp *Super) recordPaneDeliverySuccess(paneID string) {
	if sp == nil {
		return
	}
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return
	}
	sp.mu.Lock()
	wasRecovered := false
	if st := sp.paneDeliveryBackoff[paneID]; st != nil && (st.circuitOpen || st.circuitHalfOpen || st.consecutiveTimeouts > 0) {
		wasRecovered = true
	}
	delete(sp.paneDeliveryBackoff, paneID)
	delete(sp.paneStartupGates, paneID)
	sp.mu.Unlock()
	if wasRecovered {
		log.Printf("delivery recovered: pane=%s", paneID)
	}
}

// recordPaneDeliveryError updates exponential backoff / circuit breaker state
// after a failed herdr.Prompt call. Must be called WITHOUT holding sp.mu.
func (sp *Super) recordPaneDeliveryError(ctx context.Context, target, paneID string, live *liveAgent, err error, now time.Time) {
	if sp == nil || err == nil {
		return
	}
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		if live != nil {
			paneID = strings.TrimSpace(live.Pane)
		}
	}
	if paneID == "" {
		return
	}
	if now.IsZero() {
		now = sp.now()
	}

	if isHerdrPromptTimeoutErr(err) {
		probeCtx := ctx
		if probeCtx == nil || errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
			probeCtx = context.Background()
		}
		screen, hasScreen, _ := sp.readDetectionScreenWithPresence(probeCtx, paneID)
		unsentPaste := hasScreen && screenHasUnsentPasteBanner(screen)

		sp.mu.Lock()
		if sp.paneDeliveryBackoff == nil {
			sp.paneDeliveryBackoff = map[string]*panePromptBackoff{}
		}
		st := sp.paneDeliveryBackoff[paneID]
		if st == nil {
			st = &panePromptBackoff{paneID: paneID}
			sp.paneDeliveryBackoff[paneID] = st
		}
		st.consecutiveTimeouts++
		st.consecutiveRejects = 0
		st.lastErr = err.Error()
		if hasScreen {
			st.circuitScreenHash = progressHash(screen)
		}
		threshold := sp.deliveryCircuitThresholdLocked()
		shouldOpen := st.circuitHalfOpen || st.consecutiveTimeouts >= threshold || unsentPaste
		if shouldOpen {
			reason := err.Error()
			if unsentPaste {
				reason = fmt.Sprintf("%s (unsent paste stuck in composer)", err.Error())
			}
			sp.openPaneDeliveryCircuitLocked(target, paneID, st, screen, unsentPaste, reason, now)
		} else {
			wait := sp.deliveryTimeoutBackoffLocked(st.consecutiveTimeouts)
			st.nextRetryAt = now.Add(wait)
			if target == routerName && wait > 0 {
				sp.scheduleRouterDebounceWakeLocked(wait, now)
			}
			log.Printf("delivery timeout backoff: target=%s pane=%s timeouts=%d next_retry=%s",
				target, paneID, st.consecutiveTimeouts, wait)
		}
		sp.mu.Unlock()
		return
	}

	var he *HerdrError
	if errors.As(err, &he) && (he.Code == "agent_not_ready" || he.Code == "agent_blocked") {
		sp.mu.Lock()
		if sp.paneDeliveryBackoff == nil {
			sp.paneDeliveryBackoff = map[string]*panePromptBackoff{}
		}
		st := sp.paneDeliveryBackoff[paneID]
		if st == nil {
			st = &panePromptBackoff{paneID: paneID}
			sp.paneDeliveryBackoff[paneID] = st
		}
		st.consecutiveRejects++
		if live != nil {
			st.rejectStatus = live.Status
			st.rejectReady = live.Ready
			st.rejectStateSeq = live.StateSeq
		}
		st.lastErr = err.Error()
		if wait := sp.deliveryRejectBackoffLocked(st.consecutiveRejects); wait > 0 {
			st.nextRetryAt = now.Add(wait)
			if target == routerName {
				sp.scheduleRouterDebounceWakeLocked(wait, now)
			}
		}
		sp.mu.Unlock()
	}
}
