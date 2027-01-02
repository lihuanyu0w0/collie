package collie

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"time"
)

// routerRetryWait: how long to wait before each retry of a turn that ended
// on an upstream API / rate-limit transient error.
var routerRetryWait = []time.Duration{20 * time.Second, time.Minute, 3 * time.Minute}

// routerNetworkRetryWait: faster network-switch-friendly backoff delays
// (10s -> 25s -> 60s) for code == "network" failures, covering VPN/Wi-Fi
// transitions without a 4m20s stall.
var routerNetworkRetryWait = []time.Duration{10 * time.Second, 25 * time.Second, 60 * time.Second}

// routerQuickRetryWait: short retry delays for transient local cancellation or
// executor state glitches that are not upstream rate-limits or outages.
var routerQuickRetryWait = []time.Duration{2 * time.Second, 5 * time.Second}

// routerRegionRetryWait: a single short retry (2.5s) for region-restricted 400
// errors caused by transient proxy node drift.
var routerRegionRetryWait = []time.Duration{2500 * time.Millisecond}

// routerRetryMark starts the retry prompt; the error scan reads from there.
// The prompt deliberately omits raw error text so wrapped terminal lines never
// self-trigger routerScreenError.
const (
	routerRetryMark   = "[collie] Your last turn stopped"
	routerRetryPrompt = routerRetryMark + " after a temporary interruption. Carry on with what you were doing; the events you had are still yours to handle."
)

func (sp *Super) routerRetryScheduleLocked(class routerErrorClass) []time.Duration {
	return sp.routerRetryScheduleForLocked(class, "")
}

func (sp *Super) routerRetryScheduleForLocked(class routerErrorClass, errCode string) []time.Duration {
	switch class {
	case routerErrQuickTransient:
		if sp != nil && len(sp.routerQuickRetryWaits) > 0 {
			return sp.routerQuickRetryWaits
		}
		return routerQuickRetryWait
	case routerErrRegionTransient:
		if sp != nil && len(sp.routerRegionRetryWaits) > 0 {
			return sp.routerRegionRetryWaits
		}
		return routerRegionRetryWait
	}
	if errCode == "network" {
		if sp != nil && len(sp.routerNetworkRetryWaits) > 0 {
			return sp.routerNetworkRetryWaits
		}
		if sp != nil && len(sp.routerRetryWaits) > 0 {
			return sp.routerRetryWaits
		}
		return routerNetworkRetryWait
	}
	if sp != nil && len(sp.routerRetryWaits) > 0 {
		return sp.routerRetryWaits
	}
	return routerRetryWait
}

// routerInFaultOrRetryLocked reports whether the router is currently waiting in
// a retry backoff, holding a residual retry failure with no in-flight turn, or
// holding an unrecovered session/turn error where relying on an idle
// memory-flush handover to apply a model change would deadlock on the broken
// session. An active turn (routerAskedAt != 0 and not in retry backoff) is not
// treated as faulted solely because of a prior retry count, and a stale
// launch_failed error is excluded because a genuinely failed launch has no live
// pane (handled by routerDown).
func (sp *Super) routerInFaultOrRetryLocked() bool {
	if sp.routerRetrying || (sp.routerRetries > 0 && sp.routerAskedAt.IsZero()) {
		return true
	}
	if sp.routerDeliveryUnresponsiveLocked() {
		return true
	}
	return sp.routerErr != nil && sp.routerErr.Code != "launch_failed"
}

func (sp *Super) cancelRouterRetryLocked() {
	if sp == nil {
		return
	}
	sp.routerRetryGen++
	if sp.routerRetryTimer != nil {
		sp.routerRetryTimer.Stop()
		sp.routerRetryTimer = nil
	}
	wasRetrying := sp.routerRetrying
	sp.routerRetrying = false
	sp.routerRetryWasChat = false
	sp.routerRetryNextAt = time.Time{}
	if wasRetrying {
		sp.broadcastSSELocked()
	}
}

func (sp *Super) cancelRouterRetry() {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	sp.cancelRouterRetryLocked()
	sp.mu.Unlock()
}

func (sp *Super) scheduleRouterRetryLocked(wait time.Duration, wasChat bool) {
	if wait < 0 {
		wait = 0
	}
	sp.routerRetryGen++
	gen := sp.routerRetryGen
	if sp.routerRetryTimer != nil {
		sp.routerRetryTimer.Stop()
	}
	sp.routerRetrying = true
	sp.routerRetryWasChat = wasChat
	sp.routerRetryNextAt = time.Now().Add(wait)
	sp.routerRetryTimer = time.AfterFunc(wait, func() {
		sp.runRouterRetry(gen, wasChat)
	})
	sp.broadcastSSELocked()
}

func (sp *Super) recordRouterErrorNoticeLocked(text string, errView *RouterErrorView) *Entry {
	sp.routerErr = errView
	for i := len(sp.st.Entries) - 1; i >= 0 && i >= len(sp.st.Entries)-6; i-- {
		if e := sp.st.Entries[i]; e.Role == "event" && e.Ref == routerName && e.Tone == "error" && e.Text == text && time.Since(e.At) < 10*time.Minute {
			sp.changedLocked()
			sp.notifyPendingUpdateWakeLocked()
			return nil
		}
	}
	errEntry := sp.addEntryLocked("event", mainThread, text, routerName, "error")
	sp.notifyPendingUpdateWakeLocked()
	return errEntry
}

func (sp *Super) surfaceRouterNetRebuildExhaustedLocked(rebuildErr error) {
	attempts := sp.routerRetries
	sp.routerRetries = 0
	sp.cancelRouterRetryLocked()
	sp.routerNeedsNetRebuild = true
	detail := "network rebuild failed"
	if rebuildErr != nil && strings.TrimSpace(rebuildErr.Error()) != "" {
		detail = strings.TrimSpace(rebuildErr.Error())
	}
	classifiedErr := classifyRouterError(sp.effectiveRouterSettingsLocked().RouterKind, detail, attempts)
	classifiedErr.Code = "network"
	if len(sp.routerTurnTriggers) > 0 {
		ids := append([]string(nil), sp.routerTurnTriggers...)
		da := cloneDeliverAfter(sp.routerTurnDeliverAfter)
		sp.recordBlockedTriggersLocked(ids)
		now := sp.now()
		sp.markMissedChatTriggersLocked(ids, time.Time{}, da, "error", now)
		sp.settleRunningTimerTriggersLocked(ids, timerRunStatusFailed, firstLine(detail), now)
	}
	sp.routerTurnTriggers = nil
	sp.routerTurnDeliverAfter = nil
	sp.routerTurnPreUserCnt = 0
	sp.clearActiveTurnCheckpointLocked()
	sp.recordRouterErrorNoticeLocked(formatRouterErrorNotice("network error: "+detail, routerErrServerTransient, attempts), classifiedErr)
}

// runRouterRetry nudges Collie to carry on after a transient error, unless
// another turn, reply, restart, or switch has already superseded it.
func (sp *Super) runRouterRetry(gen uint64, wasChat bool) {
	sp.mu.Lock()
	if sp.routerRetryGen != gen {
		sp.mu.Unlock()
		return
	}
	sp.routerRetryTimer = nil
	if sp.isHubUpdatingLocked() {
		sp.cancelRouterRetryLocked()
		sp.mu.Unlock()
		return
	}
	sp.routerRetryNextAt = time.Time{}
	needsRebuild := sp.routerNeedsNetRebuild && sp.routerRetries >= 2
	rebuildPane := sp.routerTurnPane
	rebuildSession := sp.routerTurnSession
	busy := !sp.routerAskedAt.IsZero() || sp.routerLaunching || sp.hasQueuedRouterChatLocked()
	if busy {
		sp.routerRetrying = false
		sp.routerRetryWasChat = false
		sp.broadcastSSELocked()
		sp.notifyPendingUpdateWakeLocked()
		sp.mu.Unlock()
		return
	}
	srv := sp.s
	sp.hubDeliveries++
	sp.mu.Unlock()
	defer sp.finishHubDelivery()

	if srv == nil || srv.herdr == nil {
		sp.mu.Lock()
		if sp.routerRetryGen == gen {
			sp.routerRetrying = false
			sp.routerRetryWasChat = false
			if sp.routerAskedAt.IsZero() && len(sp.routerTurnTriggers) > 0 {
				ids := append([]string(nil), sp.routerTurnTriggers...)
				da := cloneDeliverAfter(sp.routerTurnDeliverAfter)
				sp.routerTurnTriggers = nil
				sp.routerTurnDeliverAfter = nil
				sp.clearActiveTurnCheckpointLocked()
				now := sp.now()
				sp.markMissedChatTriggersLocked(ids, time.Time{}, da, "error", now)
				sp.settleRunningTimerTriggersLocked(ids, timerRunStatusFailed, "", now)
			}
			sp.broadcastSSELocked()
			sp.notifyPendingUpdateWakeLocked()
		}
		sp.mu.Unlock()
		sp.flush()
		return
	}
	timeout := 30 * time.Second
	if needsRebuild {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	promptTarget := routerName
	if needsRebuild {
		rebuilt, retired, keepPane, rebuildErr := sp.relaunchRouterLossless(ctx, rebuildPane, "", rebuildSession, "network-retry", true)
		sp.mu.Lock()
		superseded := sp.routerRetryGen != gen || sp.isHubUpdatingLocked() || !sp.routerAskedAt.IsZero()
		var authErr *CLIAuthRequiredError
		if superseded || (!rebuilt && (retired || keepPane != "" || errors.As(rebuildErr, &authErr) || sp.handover != nil || sp.dream != nil)) {
			if sp.routerRetryGen == gen {
				sp.cancelRouterRetryLocked()
				if !superseded && (retired || keepPane != "") {
					sp.routerNeedsNetRebuild = false
				}
				sp.notifyPendingUpdateWakeLocked()
			}
			sp.mu.Unlock()
			return
		}
		if !rebuilt {
			waits := sp.routerRetryScheduleForLocked(routerErrServerTransient, "network")
			if n := sp.routerRetries; n < len(waits) {
				sp.routerRetries++
				sp.routerNeedsNetRebuild = true
				log.Printf("router network-retry lossless rebuild failed (%d/%d), retrying silently in %s: %v", sp.routerRetries, len(waits), waits[n], rebuildErr)
				sp.scheduleRouterRetryLocked(waits[n], wasChat)
				sp.mu.Unlock()
				return
			}
			sp.surfaceRouterNetRebuildExhaustedLocked(rebuildErr)
			sp.mu.Unlock()
			sp.flush()
			return
		}
		sp.mu.Unlock()
		if keepPane != "" {
			promptTarget = keepPane
		}
	}
	if err := srv.herdr.Prompt(ctx, promptTarget, routerRetryPrompt); err != nil {
		log.Printf("router retry: %v", err)
		sp.mu.Lock()
		if sp.routerRetryGen == gen {
			sp.routerRetrying = false
			sp.routerRetryWasChat = false
			if sp.routerAskedAt.IsZero() && len(sp.routerTurnTriggers) > 0 {
				ids := append([]string(nil), sp.routerTurnTriggers...)
				da := cloneDeliverAfter(sp.routerTurnDeliverAfter)
				sp.routerTurnTriggers = nil
				sp.routerTurnDeliverAfter = nil
				sp.clearActiveTurnCheckpointLocked()
				now := sp.now()
				sp.markMissedChatTriggersLocked(ids, time.Time{}, da, "error", now)
				sp.settleRunningTimerTriggersLocked(ids, timerRunStatusFailed, "", now)
			}
			sp.broadcastSSELocked()
			sp.notifyPendingUpdateWakeLocked()
		}
		sp.mu.Unlock()
		sp.flush()
		return
	}
	sp.mu.Lock()
	if sp.routerRetryGen == gen {
		sp.routerRetrying = false
		sp.routerRetryWasChat = false
		sp.recordRouterPromptLocked(routerRetryPrompt)
		if sp.routerAskedAt.IsZero() {
			sp.routerAskedAt = time.Now() // so this turn is checked like any other
			sp.routerAskedChat = wasChat
		}
		sp.broadcastSSELocked()
	}
	sp.mu.Unlock()
}

// collieAllow is the Claude Code permission rule set for calling the collie
// CLI, by its absolute path and by name.
func collieAllow(bin string, extra ...string) []string {
	rules := []string{"Bash(collie:*)", "Bash(collie *)", "Read(~/.collie/uploads/**)"}
	// Claude matches the resolved path too; home is often a symlink.
	if up, err := filepath.EvalSymlinks(filepath.Join(collieDir(), "uploads")); err == nil {
		rules = append(rules, "Read(/"+up+"/**)")
	}
	if bin != "" && bin != "collie" {
		rules = append(rules, "Bash("+bin+":*)", "Bash("+bin+" *)")
	}
	return append(rules, extra...)
}

// localStandalonePluginFor resolves a local standalone engine plugin manifest
// for kind when kind is not a built-in engine.
func (sp *Super) localStandalonePluginFor(kind string) *AgentPluginSpec {
	if sp == nil || strings.TrimSpace(kind) == "" {
		return nil
	}
	norm := normalizeKindToken(kind)
	if norm == "" {
		return nil
	}
	if _, isBuiltin := kinds[norm]; isBuiltin {
		return nil
	}
	if sp.s != nil {
		return sp.s.localStandalonePlugin(norm)
	}
	if sp.dir != "" {
		for _, p := range DiscoverAgentPlugins(sp.dir).Plugins {
			if !p.BuiltinOverride && p.ID == norm {
				return p
			}
		}
	}
	return nil
}

// resolveEffortForEngine resolves the effective thinking effort across both
// built-in engines and local standalone plugins using:
// explicitEffort > Settings.EngineDefaultEfforts[kind] > manifest default,
// clamping against declared model/plugin capabilities and strictly returning ""
// when a plugin or target model declares no effort support.
func (sp *Super) resolveEffortForEngine(kind, model, explicitEffort string, configured map[string]string) string {
	p, info := sp.cachedModelInfoForKind(kind)
	return resolveEffortWithCapabilities(kind, model, explicitEffort, p, info, configured)
}

func (sp *Super) startRouterProcess(ctx context.Context, rkind string, eff Settings, resolvedEffort string, args []string) (paneID, wsID string, err error) {
	return sp.startRouterProcessWithName(ctx, rkind, eff, resolvedEffort, args, routerName)
}

func (sp *Super) startRouterProcessWithName(ctx context.Context, rkind string, eff Settings, resolvedEffort string, args []string, launchName string) (paneID, wsID string, err error) {
	if strings.TrimSpace(launchName) == "" {
		launchName = routerName
	}
	if sp.s != nil {
		if p := sp.s.localStandalonePlugin(rkind); p != nil && p.Protocol == "tui" {
			if err := sp.s.agentMissing("", p.ID); err != nil {
				return "", "", err
			}
			ov := applyTUIPluginEnvResolved(p.toLaunchOverride(), p, eff.RouterModel, resolvedEffort, !eff.AskPermissions)
			return sp.s.startCustomCommandAgentWithPrompt(ctx, "", p.ID, ov, launchName, sp.routerDir(), routerLabel, args, "")
		}
	}
	return sp.s.startAgent(ctx, "", rkind, launchName, sp.routerDir(), routerLabel, args)
}

// isClaudeRouterArgsTarget reports whether routerKind (or its local TUI plugin)
// launches a Claude Code CLI process that accepts Claude-specific flags like
// --fallback-model.
func (sp *Super) isClaudeRouterArgsTargetLocked(kind string, plugin *AgentPluginSpec) bool {
	if kinds[kind] == "claude" {
		return true
	}
	if plugin != nil && plugin.Protocol == "tui" {
		return normalizeKindToken(customCommandDetectKind(plugin.toLaunchOverride(), plugin.ID)) == "claude"
	}
	return false
}

// filterFallbackModelCSV prunes empty entries, duplicates, and any model token
// matching activeModel (which Claude Code rejects as a self-fallback conflict).
func filterFallbackModelCSV(raw, activeModel string) string {
	active := strings.TrimSpace(activeModel)
	parts := strings.Split(raw, ",")
	kept := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, p := range parts {
		m := strings.TrimSpace(p)
		if m == "" {
			continue
		}
		if active != "" && strings.EqualFold(m, active) {
			continue
		}
		low := strings.ToLower(m)
		if seen[low] {
			continue
		}
		seen[low] = true
		kept = append(kept, m)
	}
	return strings.Join(kept, ",")
}

// sanitizeClaudeFallbackModelArgs preserves user-configured --fallback-model
// flags cleanly for Claude targets (pruning values that collide with
// activeModel) while stripping the Claude-only flag for non-Claude engines so
// switching/falling back to Codex/Agy/Cursor never fails on unknown flags.
// Returns the sanitized extra args and whether an explicit --fallback-model
// flag was present in extraArgs.
func sanitizeClaudeFallbackModelArgs(extraArgs []string, isClaude bool, activeModel string) (out []string, hasExplicit bool) {
	if len(extraArgs) == 0 {
		return nil, false
	}
	out = make([]string, 0, len(extraArgs))
	for i := 0; i < len(extraArgs); i++ {
		a := strings.TrimSpace(extraArgs[i])
		switch {
		case a == "--fallback-model":
			hasExplicit = true
			val := ""
			if i+1 < len(extraArgs) {
				i++
				val = extraArgs[i]
			}
			if !isClaude {
				continue
			}
			if cleaned := filterFallbackModelCSV(val, activeModel); cleaned != "" {
				out = append(out, "--fallback-model", cleaned)
			}
		case strings.HasPrefix(a, "--fallback-model="):
			hasExplicit = true
			val := strings.TrimPrefix(a, "--fallback-model=")
			if !isClaude {
				continue
			}
			if cleaned := filterFallbackModelCSV(val, activeModel); cleaned != "" {
				out = append(out, "--fallback-model="+cleaned)
			}
		default:
			out = append(out, extraArgs[i])
		}
	}
	return out, hasExplicit
}

// routerArgsLocked: the extra launch flags plus the chosen model, effort, and
// bypass flag. All router engines share the same clean launch model without
// engine-layer tool/directory hard-locks.
func (sp *Super) routerArgsLocked() []string {
	st := sp.effectiveRouterSettingsLocked()
	p := sp.localStandalonePluginFor(st.RouterKind)
	isClaude := sp.isClaudeRouterArgsTargetLocked(st.RouterKind, p)
	extra, hasExplicitFallback := sanitizeClaudeFallbackModelArgs(st.RouterArgs, isClaude, st.RouterModel)
	fb := sp.routerFallbackLocked()
	fbActive := fb != nil && fb.Active
	autoFallbackModel := ""
	if isClaude && !hasExplicitFallback && !fbActive &&
		normalizeRouterWebKind(st.RouterFallbackKind) == "claude" &&
		strings.TrimSpace(st.RouterModel) != "" {
		if fm := filterFallbackModelCSV(st.RouterFallbackModel, st.RouterModel); fm != "" && modelNameRe.MatchString(fm) {
			autoFallbackModel = fm
		}
	}
	effort := sp.resolveRouterEffortLocked(st)
	if p != nil {
		args := append(extra, modelArgsForPluginResolved(p, st.RouterModel, effort)...)
		if autoFallbackModel != "" {
			args = append(args, "--fallback-model", autoFallbackModel)
		}
		return withBypassPlugin(args, p, st.AskPermissions)
	}
	args := append(extra, modelArgsResolved(st.RouterKind, st.RouterModel, effort)...)
	if autoFallbackModel != "" {
		args = append(args, "--fallback-model", autoFallbackModel)
	}
	return withBypass(args, st.RouterKind, st.AskPermissions)
}

// relaunchRouterWithFlags losslessly relaunches a live router pane whose
// process argv drifted from the configured bypass/model flags (for example
// after herdr restarts and restores a bare `agy --conversation <id>` pane).
// Before resurrecting oldPane/sessionID, it verifies that the session has not
// completed handover or been superseded by a newer canonical router.
func (sp *Super) relaunchRouterWithFlags(ctx context.Context, oldPane, canonKind, sessionID string) bool {
	relaunched, _, _ := sp.relaunchRouterWithFlagsResult(ctx, oldPane, canonKind, sessionID)
	return relaunched
}

func (sp *Super) relaunchRouterWithFlagsResult(ctx context.Context, oldPane, canonKind, sessionID string) (relaunched bool, retired bool, keepPane string) {
	relaunched, retired, keepPane, _ = sp.relaunchRouterLossless(ctx, oldPane, canonKind, sessionID, "bypass", false)
	return relaunched, retired, keepPane
}

func (sp *Super) relaunchRouterLossless(ctx context.Context, oldPane, canonKind, sessionID, logTag string, network bool) (relaunched bool, retired bool, keepPane string, retErr error) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || (!network && oldPane == "") {
		return false, false, "", nil
	}
	oldPane, sessionID = strings.TrimSpace(oldPane), strings.TrimSpace(sessionID)
	if network {
		snapCtx, snapCancel := context.WithTimeout(ctx, 3*time.Second)
		if live, _, ok := sp.routerTickSnapshot(snapCtx); ok {
			if ra, alive := live[routerName]; alive {
				oldPane = firstNonEmpty(strings.TrimSpace(ra.Pane), oldPane)
				sessionID = firstNonEmpty(strings.TrimSpace(ra.Session), sessionID)
			}
		}
		snapCancel()
	}
	now := sp.now()
	sp.mu.Lock()
	if sp.routerLaunching || sp.handover != nil || sp.dream != nil || sp.isHubUpdatingLocked() {
		sp.mu.Unlock()
		return false, false, "", nil
	}
	if sp.bypassRelaunchAt == nil {
		sp.bypassRelaunchAt = map[string]time.Time{}
	}
	prevRelaunchAt := sp.bypassRelaunchAt[routerName]
	if !network && !prevRelaunchAt.IsZero() && now.Sub(prevRelaunchAt) < 45*time.Second {
		sp.mu.Unlock()
		return false, false, "", nil
	}
	eff := sp.effectiveRouterSettingsLocked()
	rkind := kinds[eff.RouterKind]
	if rkind == "" {
		rkind = firstNonEmpty(canonKind, eff.RouterKind)
	}
	if !network && !isNativeBypassCheckedKind(rkind) {
		sp.mu.Unlock()
		return false, false, "", nil
	}
	if network && sessionID == "" {
		if c := sp.routerCanonicalLocked(); c != nil {
			sessionID = strings.TrimSpace(c.Session)
		}
		if sessionID == "" {
			sessionID = strings.TrimSpace(sp.routerTurnSession)
		}
	}
	sp.routerLaunching = true
	if !network {
		sp.bypassRelaunchAt[routerName] = now
		sp.routerNeedsBypassRelaunch = false
		sp.routerBypassPane = ""
		sp.routerBypassSession = ""
	}
	routerArgs := sp.routerArgsLocked()
	routerEffort := sp.resolveRouterEffortLocked(eff)
	launchCfg := sp.routerLaunchConfigFor(eff)
	runCfg := [2]string{eff.RouterModel, routerEffort}
	sp.mu.Unlock()

	defer sp.finishRouterLaunch()

	obsolete, reason, keep := sp.checkRouterSessionObsolete(ctx, oldPane, rkind, sessionID)
	skipCloseOld := obsolete && network && reason == "pane_no_longer_live" && keep == ""
	if obsolete && !skipCloseOld {
		log.Printf("router %s self-heal skipped (obsolete=%s): pane=%s kind=%s session=%s keep=%s", logTag, reason, oldPane, rkind, sessionID, keep)
		retiredOld := false
		switch reason {
		case "pane_no_longer_live":
			if oldPane != "" && oldPane != keep {
				sp.s.herdr.ForgetPane(oldPane)
			}
			sp.clearRouterBypassState(oldPane)
			retiredOld = true
		case "session_changed":
			sp.clearRouterBypassState(oldPane)
		case "handover_in_progress":
			// Handover is still finishing or waiting to retire cleanly; clear stale
			// bypass self-heal flags without killing a pane that may still be flushing
			// memory unless a newer canonical router already replaced it.
			if keep != "" && keep != oldPane {
				sp.closeRouterPaneOnly(ctx, oldPane, keep)
				retiredOld = true
			} else {
				sp.clearRouterBypassState(oldPane)
			}
		default:
			if oldPane != "" && oldPane != keep {
				sp.closeRouterPaneOnly(ctx, oldPane, keep)
				retiredOld = true
			} else {
				sp.clearRouterBypassState(oldPane)
			}
		}
		if keep != "" {
			sp.s.herdr.Remember(keep, routerName)
		}
		if !network {
			sp.mu.Lock()
			if sp.bypassRelaunchAt != nil && sp.bypassRelaunchAt[routerName].Equal(now) {
				if prevRelaunchAt.IsZero() {
					delete(sp.bypassRelaunchAt, routerName)
				} else {
					sp.bypassRelaunchAt[routerName] = prevRelaunchAt
				}
			}
			sp.mu.Unlock()
		}
		return false, retiredOld, keep, nil
	}

	sp.mu.Lock()
	if sp.handover != nil || sp.dream != nil || sp.isHubUpdatingLocked() {
		sp.mu.Unlock()
		return false, false, "", nil
	}
	sp.mu.Unlock()

	if err := sp.s.agentMissing("", rkind); err != nil {
		log.Printf("router %s relaunch skipped (kind=%s): %v", logTag, rkind, err)
		return false, false, "", err
	}
	if err := sp.writeRouterFiles(); err != nil {
		log.Printf("router %s relaunch: writeRouterFiles: %v", logTag, err)
	}
	if !skipCloseOld {
		closeCtx, closeCancel := context.WithTimeout(ctx, 8*time.Second)
		if oldPane != "" {
			sp.closeRouterPaneOnly(closeCtx, oldPane, "")
			if network {
				sp.s.herdr.ForgetName(routerName)
			}
		} else {
			sp.closeRouterWorkspaces(closeCtx, "")
		}
		closeCancel()
	}

	args := append(resumeArgs(rkind, sessionID), routerArgs...)
	lctx, lcancel := context.WithTimeout(ctx, 90*time.Second)
	paneID, wsID, err := sp.startRouterProcess(lctx, rkind, eff, routerEffort, args)
	lcancel()

	var he *HerdrError
	if err != nil && !(errors.As(err, &he) && he.Code == "agent_not_ready") {
		var authErr *CLIAuthRequiredError
		if network && errors.As(err, &authErr) {
			sp.closeRouterWorkspaces(context.Background(), paneID)
			sp.mu.Lock()
			sp.recordRouterCLIAuthLocked(eff.RouterKind, authErr.Reason)
			sp.mu.Unlock()
			log.Printf("router %s lossless rebuild paused on CLI auth wall (%s)", logTag, eff.RouterKind)
			return false, false, "", err
		}
		if wsID != "" {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = sp.s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil)
			closeCancel()
		}
		if paneID != "" {
			sp.s.herdr.ForgetPane(paneID)
		}
		log.Printf("router %s relaunch failed (kind=%s session=%s): %v", logTag, rkind, sessionID, err)
		if !network {
			sp.mu.Lock()
			sp.routerNeedsBypassRelaunch = true
			sp.routerBypassPane = oldPane
			sp.routerBypassSession = sessionID
			sp.mu.Unlock()
		}
		return false, false, "", err
	}

	var launchWin contextWindowSpec
	var launchWinFromProc bool
	if paneID != "" {
		if sessionID == "" {
			sessionID = strings.TrimSpace(sp.s.boundSessionFor(rkind, paneID))
		}
		launchWin, launchWinFromProc = sp.resolveLaunchedRouterWindow(ctx, paneID, rkind, eff)
	}

	sp.mu.Lock()
	sp.setRouterRun(runCfg)
	sp.setRouterLaunch(launchCfg)
	sp.routerWasAlive = true
	if network {
		sp.routerStaleWorking = false
		sp.routerIdleScreen = screenMark{}
		sp.routerNeedsNetRebuild = false
	}
	if sessionID == "" {
		sp.routerFresh = true
		sp.resetRouterBaselineLocked(true)
	}
	if sp.bypassVerified == nil {
		sp.bypassVerified = map[string]bool{}
	}
	delete(sp.bypassVerified, oldPane)
	delete(sp.bypassVerifiedPID, oldPane)
	delete(sp.bypassCheckedAt, oldPane)
	if paneID != "" {
		sp.bypassVerified[paneID] = true
		delete(sp.bypassVerifiedPID, paneID)
		nowLaunch := sp.now()
		if sp.bypassCheckedAt == nil {
			sp.bypassCheckedAt = map[string]time.Time{}
		}
		sp.bypassCheckedAt[paneID] = nowLaunch
		sp.clearRouterDeliveryBackoffLocked(oldPane)
		sp.armPaneStartupGateLocked(paneID, rkind, nowLaunch)
		if network && eff.AskPermissions {
			delete(sp.bypassVerified, paneID)
			delete(sp.bypassCheckedAt, paneID)
		}
		sp.recordCanonicalRouterLaunchWithWindowLocked(paneID, rkind, sessionID, launchWin, nowLaunch)
		if launchWinFromProc && launchWin.effectiveWindow() > 0 {
			sp.routerWindowProbe = &routerWindowProbeCache{
				paneID:  paneID,
				session: sessionID,
				at:      nowLaunch,
				found:   true,
				spec:    launchWin,
			}
		}
		if network {
			if sp.routerTurnPane == "" || sp.routerTurnPane == oldPane {
				sp.routerTurnPane = paneID
			}
			if sessionID != "" {
				sp.routerTurnSession = sessionID
			}
		}
	}
	if network {
		sp.changedLocked()
	}
	sp.mu.Unlock()
	log.Printf("router %s relaunch succeeded: kind=%s pane=%s->%s resumed=%v", logTag, rkind, oldPane, paneID, sessionID != "")
	return true, false, paneID, nil
}
