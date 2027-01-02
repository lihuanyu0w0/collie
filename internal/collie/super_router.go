package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// ---------------------------------------------------------------- router

func (sp *Super) routerDir() string { return filepath.Join(sp.dir, "router") }

func (sp *Super) ensureRouter(ctx context.Context) {
	sp.ensureRouterOpts(ctx, false)
}

func (sp *Super) ensureRouterOpts(ctx context.Context, silent bool) {
	sp.ensureRouterLaunch(ctx, silent, nil, nil, false, false)
}

func (sp *Super) ensureRouterLaunch(ctx context.Context, silent bool, closeDone <-chan struct{}, closeClean *atomic.Bool, skipStaleClose, ownsBarrier bool) bool {
	if sp.s == nil || sp.s.herdr == nil {
		return false
	}
	sp.mu.Lock()
	if sp.routerLaunching || sp.isHubUpdatingLocked() || time.Since(sp.routerLaunchAt) < 45*time.Second {
		sp.mu.Unlock()
		return false
	}
	// Do not auto-respawn every 45s while paused on an underlying CLI auth
	// failure: wait for explicit retry, engine switch, or a fresh message.
	if sp.routerErr != nil && sp.routerErr.Code == "auth" {
		sp.mu.Unlock()
		return false
	}
	sp.routerLaunching, sp.routerLaunchAt = true, time.Now()
	launchName := routerName
	if closeDone != nil {
		// Launch under a unique temporary name while the previous router
		// workspace is still closing in Herdr so agent.start / agent.rename
		// never collide with "collie" (agent_name_taken), then atomically
		// rename to routerName after closeDone completes.
		sp.routerLaunchSeq++
		launchName = fmt.Sprintf("%s-next-%d", routerName, sp.routerLaunchSeq)
	}
	eff := sp.effectiveRouterSettingsLocked()
	kind := eff.RouterKind
	args := sp.routerArgsLocked()
	routerEffort := sp.resolveRouterEffortLocked(eff)
	sp.setRouterRun([2]string{eff.RouterModel, routerEffort})
	sp.setRouterLaunch(sp.routerLaunchConfigFor(eff))
	sp.changedLocked()
	sp.mu.Unlock()

	go func() {
		defer sp.finishRouterLaunchWithBarrier(ownsBarrier)
		waitOldClosed := func() {
			if closeDone == nil {
				return
			}
			select {
			case <-closeDone:
			case <-time.After(10 * time.Second):
				log.Printf("router overlapped close wait timed out")
			}
		}
		if !skipStaleClose {
			sp.closeStaleRouterWorkspaces(context.Background())
			sp.s.herdr.ForgetName(routerName)
		}
		if err := sp.writeRouterFiles(); err != nil {
			log.Printf("router files: %v", err)
		}
		sp.routerReadsFresh()
		lctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		rkind := kinds[kind]
		if rkind == "" {
			rkind = kind
		}
		if closeDone != nil && closeClean != nil {
			select {
			case <-closeDone:
				if closeClean.Load() {
					// Previous router workspaces already finished closing cleanly
					// before launch started; boot directly under canonical
					// routerName so no post-start agent.rename is needed.
					launchName = routerName
				}
			default:
			}
		}
		paneID, wsID, err := sp.startRouterProcessWithName(lctx, rkind, eff, routerEffort, args, launchName)
		// Single-writer barrier: NEVER rename or expose the fresh router for
		// Turn-1 delivery before the previous router workspace has fully closed.
		waitOldClosed()
		cleanupLeakedWorkspace := func() {
			if wsID != "" {
				cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
				if cerr := sp.s.herdr.Call(cctx, "workspace.close", map[string]any{"workspace_id": wsID}, nil); cerr != nil && !isHerdrNotFoundErr(cerr) {
					log.Printf("router launch cleanup workspace %s: %v", wsID, cerr)
				}
				ccancel()
			} else if paneID != "" {
				sp.closeRouterWorkspaces(context.Background(), paneID)
			}
			if paneID != "" {
				sp.s.herdr.ForgetPane(paneID)
			}
			if launchName != "" {
				sp.s.herdr.ForgetName(launchName)
			}
		}
		var authErr *CLIAuthRequiredError
		var he *HerdrError
		if errors.As(err, &authErr) {
			cleanupLeakedWorkspace()
			sp.mu.Lock()
			sp.recordRouterCLIAuthLocked(kind, authErr.Reason)
			sp.mu.Unlock()
			log.Printf("router launch paused: underlying %s CLI not signed in (rule=%s)", kind, firstNonEmpty(authErr.Rule, classifyCLIAuthRule(authErr.Reason)))
			return
		}
		routerAuthPending := false
		if err != nil && errors.As(err, &he) && he.Code == "agent_not_ready" && paneID != "" {
			rctx, rcancel := context.WithTimeout(context.Background(), 3*time.Second)
			rr, rerr := sp.s.herdr.Read(rctx, paneID, "detection", "text", 0)
			rcancel()
			if rerr == nil {
				if wall, ok := detectCLIAuthWallEx(rr.Text, sp.routerScreenOptions(lctx, paneID, rr.Text)); ok {
					if sp.confirmAuthWall(routerName, paneID, wall, sp.now()) {
						cleanupLeakedWorkspace()
						sp.mu.Lock()
						sp.recordRouterCLIAuthLocked(kind, wall.Reason)
						sp.mu.Unlock()
						log.Printf("router launch paused on agent_not_ready auth wall (%s, rule=%s)", kind, firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason)))
						return
					}
					routerAuthPending = true
				} else {
					sp.clearAuthWallPending(routerName)
				}
			}
		}
		he = nil
		if err != nil && !(errors.As(err, &he) && he.Code == "agent_not_ready") {
			cleanupLeakedWorkspace()
			sp.mu.Lock()
			if isHerdrUnavailableErr(err) {
				// Transient herdr restart: retry soon instead of burning the full 45s cooldown.
				sp.routerLaunchAt = time.Now().Add(-40 * time.Second)
				sp.herdrWasDown = true
				sp.mu.Unlock()
				log.Printf("router launch deferred while herdr unavailable: %v", err)
				return
			}
			msg := "Collie 启动失败：" + err.Error()
			if strings.Contains(err.Error(), "没装") {
				msg += "。装上它，或在 自动化 → 设置 → Collie 自己 里换一个 agent"
			}
			sp.routerErr = classifyRouterError(kind, msg, 0)
			sp.addEntryLocked("event", mainThread, msg, routerName, "error")
			sp.mu.Unlock()
			return
		}
		if paneID != "" && launchName != routerName {
			if rerr := sp.renameLaunchedRouterToCanonical(lctx, paneID, wsID, launchName); rerr != nil {
				cleanupLeakedWorkspace()
				sp.mu.Lock()
				if isHerdrUnavailableErr(rerr) {
					sp.routerLaunchAt = time.Now().Add(-40 * time.Second)
					sp.herdrWasDown = true
					sp.mu.Unlock()
					log.Printf("router canonical rename deferred while herdr unavailable: %v", rerr)
					return
				}
				msg := "Collie 启动失败：" + rerr.Error()
				sp.routerErr = classifyRouterError(kind, msg, 0)
				sp.addEntryLocked("event", mainThread, msg, routerName, "error")
				sp.mu.Unlock()
				return
			}
		}
		var explicitSess string
		var launchWin contextWindowSpec
		var launchWinFromProc bool
		if paneID != "" && sp.s != nil {
			explicitSess = sp.s.boundSessionFor(rkind, paneID)
			he = nil
			if err == nil || (errors.As(err, &he) && he.Code == "agent_not_ready") {
				launchWin, launchWinFromProc = sp.resolveLaunchedRouterWindow(lctx, paneID, rkind, eff)
			}
		}
		sp.mu.Lock()
		defer sp.mu.Unlock()
		sp.clearRouterDeliveryBackoffLocked(paneID)
		sp.resetRouterTurnStateLocked()
		sp.resetRouterBaselineLocked(true)
		sp.routerErr = nil
		sp.routerNeedsNetRebuild = false
		sp.routerFresh = true
		sp.routerLastPrompts = nil
		if !routerAuthPending {
			delete(sp.authWallPending, routerName)
		}
		sp.routerWasAlive = true
		if paneID != "" {
			now := sp.now()
			sp.armPaneStartupGateLocked(paneID, rkind, now)
			persistedWin := launchWin
			if err != nil && !launchWinFromProc {
				persistedWin = contextWindowSpec{}
			}
			sp.recordCanonicalRouterLaunchWithWindowLocked(paneID, rkind, explicitSess, persistedWin, now)
			if launchWinFromProc && launchWin.effectiveWindow() > 0 {
				sp.routerWindowProbe = &routerWindowProbeCache{
					paneID:  paneID,
					session: explicitSess,
					at:      now,
					found:   true,
					spec:    launchWin,
				}
			}
			if !eff.AskPermissions {
				if sp.bypassVerified == nil {
					sp.bypassVerified = map[string]bool{}
				}
				sp.bypassVerified[paneID] = true
				delete(sp.bypassVerifiedPID, paneID)
				if sp.bypassCheckedAt == nil {
					sp.bypassCheckedAt = map[string]time.Time{}
				}
				sp.bypassCheckedAt[paneID] = now
			}
		}
		if !silent {
			sp.addEntryLocked("event", mainThread, "Collie 已唤醒（"+kind+"）", routerName, "info")
		} else {
			sp.changedLocked()
			log.Printf("router woken silently (%s, pane=%s)", kind, paneID)
		}
	}()
	return true
}

const (
	defaultRouterRenamePollInterval         = 150 * time.Millisecond
	defaultRouterRenameLaunchPendingTimeout = 65 * time.Second
	maxRouterRenameNameTakenAttempts        = 6
)

func (sp *Super) routerRenameTimings() (pollInterval, launchPendingTimeout time.Duration) {
	pollInterval = defaultRouterRenamePollInterval
	launchPendingTimeout = defaultRouterRenameLaunchPendingTimeout
	if sp == nil {
		return pollInterval, launchPendingTimeout
	}
	sp.mu.Lock()
	if sp.routerRenamePoll > 0 {
		pollInterval = sp.routerRenamePoll
	}
	if sp.routerRenamePendingMax > 0 {
		launchPendingTimeout = sp.routerRenamePendingMax
	}
	sp.mu.Unlock()
	return pollInterval, launchPendingTimeout
}

// waitRouterLaunchPendingCleared polls read-only agent.get while Herdr reports
// launch_pending=true on paneID so renameLaunchedRouterToCanonical waits for
// startup to settle before issuing agent.rename. Non-availability RPC errors
// fall through to agent.rename so Herdr returns the authoritative error.
func (sp *Super) waitRouterLaunchPendingCleared(ctx context.Context, paneID string, deadline time.Time, pollInterval time.Duration) error {
	for {
		var info struct {
			Agent struct {
				LaunchPending bool `json:"launch_pending"`
			} `json:"agent"`
		}
		gctx, gcancel := context.WithTimeout(ctx, 5*time.Second)
		err := sp.s.herdr.Call(gctx, "agent.get", map[string]any{"target": paneID}, &info)
		gcancel()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if isHerdrUnavailableErr(err) {
				return err
			}
			return nil
		}
		if !info.Agent.LaunchPending || !time.Now().Before(deadline) {
			return nil
		}
		wait := pollInterval
		if rem := time.Until(deadline); rem < wait {
			wait = rem
		}
		if wait <= 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// renameLaunchedRouterToCanonical atomically promotes a freshly launched
// temporary router pane (collie-next-<n>) to the canonical routerName once
// old router workspace teardown has finished. If Herdr still marks startup as
// pending (launch_pending / agent_launch_pending), it waits cleanly for startup
// to settle before retrying. On transient agent_name_taken (e.g. a lingering
// stale router workspace), it closes other local router workspaces (never wsID)
// and retries briefly before failing.
func (sp *Super) renameLaunchedRouterToCanonical(ctx context.Context, paneID, wsID, tempName string) error {
	if sp == nil || sp.s == nil || sp.s.herdr == nil || paneID == "" {
		return nil
	}
	pollInterval, launchPendingTimeout := sp.routerRenameTimings()
	launchPendingDeadline := time.Now().Add(launchPendingTimeout)

	if err := sp.waitRouterLaunchPendingCleared(ctx, paneID, launchPendingDeadline, pollInterval); err != nil {
		return err
	}

	nameTakenAttempts := 0
	for {
		rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
		err := sp.s.herdr.Call(rctx, "agent.rename", map[string]any{"target": paneID, "name": routerName}, nil)
		rcancel()
		if err == nil {
			sp.s.herdr.ForgetName(tempName)
			sp.s.herdr.Remember(paneID, routerName)
			sp.s.setObservedPaneName(paneID, routerName)
			return nil
		}
		var he *HerdrError
		if !errors.As(err, &he) {
			return err
		}
		switch he.Code {
		case "agent_launch_pending":
			if !time.Now().Before(launchPendingDeadline) {
				return err
			}
			wait := pollInterval
			if rem := time.Until(launchPendingDeadline); rem < wait {
				wait = rem
			}
			if wait > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(wait):
				}
			}
			if werr := sp.waitRouterLaunchPendingCleared(ctx, paneID, launchPendingDeadline, pollInterval); werr != nil {
				return werr
			}
		case "agent_name_taken":
			if nameTakenAttempts >= maxRouterRenameNameTakenAttempts-1 {
				return err
			}
			if nameTakenAttempts == 0 || nameTakenAttempts == 2 {
				cctx, ccancel := context.WithTimeout(context.Background(), 4*time.Second)
				if wss, werr := sp.s.herdr.workspacesOnMachine(cctx, ""); werr == nil {
					for _, ws := range wss {
						if _, m := split(ws.ID); ws.Label == routerLabel && m == "" && ws.ID != wsID {
							_ = sp.s.herdr.Call(cctx, "workspace.close", map[string]any{"workspace_id": ws.ID}, nil)
						}
					}
				}
				ccancel()
			}
			nameTakenAttempts++
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pollInterval):
			}
		default:
			return err
		}
	}
}

func (sp *Super) finishRouterLaunch() {
	sp.finishRouterLaunchWithBarrier(false)
}

func (sp *Super) finishRouterLaunchWithBarrier(ownsBarrier bool) {
	var queuedRestart bool
	var queuedSilent bool
	sp.mu.Lock()
	sp.routerLaunching = false
	if ownsBarrier && sp.routerOverlappedClosings > 0 {
		sp.routerOverlappedClosings--
	}
	if sp.routerRestartQueued && !sp.isHubUpdatingLocked() {
		queuedRestart = true
		queuedSilent = sp.routerRestartQueuedSilent
		sp.routerRestartQueued = false
		sp.routerRestartQueuedSilent = false
		// Hold the single-writer barrier continuously across handoff to the
		// queued restart so no Turn-1 delivery slips through in between.
		sp.routerOverlappedClosings++
	}
	sp.notifyPendingUpdateWakeLocked()
	sp.mu.Unlock()
	if queuedRestart {
		go func(silent bool) {
			defer func() {
				sp.mu.Lock()
				if sp.routerOverlappedClosings > 0 {
					sp.routerOverlappedClosings--
				}
				sp.notifyPendingUpdateWakeLocked()
				sp.mu.Unlock()
				sp.wakeRouterLoop()
			}()
			rctx, rcancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer rcancel()
			if err := sp.restartRouter(rctx, silent); err != nil {
				log.Printf("queued router restart: %v", err)
			}
		}(queuedSilent)
		return
	}
	sp.wakeRouterLoop()
}

func (sp *Super) routerIsOverlappedClosing() bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.routerOverlappedClosings > 0
}

// recordRouterCLIAuthLocked records an underlying CLI sign-in block, posts a
// single deduplicated plain-language notice in chat:main, and keeps queued
// messages intact until the user signs in and retries or switches engines.
func (sp *Super) recordRouterCLIAuthLocked(kind, detail string) {
	eff := sp.effectiveRouterSettingsLocked()
	if kind == "" {
		kind = eff.RouterKind
	}
	if expected := sp.routerExpectedLiveKindLocked(kind, eff); expected != "" {
		if _, isBuiltin := kinds[expected]; isBuiltin {
			kind = expected
		}
	}
	if len(sp.routerTurnTriggers) > 0 {
		sp.recordBlockedTriggersLocked(sp.routerTurnTriggers)
	}
	var authFailedIDs []string
	authFailedIDs = append(authFailedIDs, sp.routerTurnTriggers...)
	for _, ack := range sp.routerPendingAck {
		authFailedIDs = append(authFailedIDs, ack.TriggerIDs...)
	}
	if len(authFailedIDs) > 0 {
		sp.settleRunningTimerTriggersLocked(authFailedIDs, timerRunStatusFailed, firstLine(detail), sp.now())
	}
	sp.resetRouterTurnStateLocked()
	sp.routerLastPrompts = nil
	delete(sp.authWallPending, routerName)
	sp.routerErr = newCLIAuthRouterError(kind, detail)
	text := formatRouterCLIAuthNotice(kind)
	dup := false
	for i := len(sp.st.Entries) - 1; i >= 0 && i >= len(sp.st.Entries)-6; i-- {
		if e := sp.st.Entries[i]; e.Role == "event" && e.Ref == routerName && e.Tone == "error" && e.Text == text && time.Since(e.At) < 10*time.Minute {
			dup = true
			break
		}
	}
	if !dup {
		e := sp.addEntryLocked("event", mainThread, text, routerName, "error")
		sp.pinEntryChannelLocked(e, sp.resolveTriggersIMChannelLocked(authFailedIDs))
		return
	}
	sp.changedLocked()
}

// handleRouterAuthWall stops a live router pane that is sitting on an
// interactive CLI sign-in prompt or OAuth browser redirect so it never hangs
// indefinitely or loops on watchdog Esc interrupts.
func (sp *Super) handleRouterAuthWall(ctx context.Context, pane, kind string, wall cliAuthWall) {
	if sp == nil {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	sp.closeRouterWorkspaces(closeCtx, pane)
	cancel()
	sp.mu.Lock()
	if kind == "" {
		kind = sp.effectiveRouterSettingsLocked().RouterKind
	}
	sp.recordRouterCLIAuthLocked(kind, wall.Reason)
	sp.mu.Unlock()
	sp.flush()
	log.Printf("router stopped on underlying %s CLI sign-in wall (waiting=%v, rule=%s)", kind, wall.Waiting, firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason)))
}

func (sp *Super) stopChannelTyping() {
	if sp == nil || sp.integrations == nil {
		return
	}
	sp.integrations.StopTyping()
}

func (sp *Super) clearRouterActiveTurnLocked() {
	sp.routerAskedAt = time.Time{}
	sp.routerAskedChat = false
	sp.routerTurnTriggers = nil
	sp.routerTurnDeliverAfter = nil
	sp.routerRestoredTurn = nil
	sp.routerTurnPane = ""
	sp.routerTurnSession = ""
	sp.routerTurnPreUserCnt = 0
	sp.routerInstructionsGuard = nil
	sp.stopChannelTyping()
}

// resetRouterTurnStateLocked clears ephemeral per-session turn and stale-working
// tracking whenever the router session is closed, rotated, or freshly launched.
func (sp *Super) resetRouterTurnStateLocked() {
	sp.clearRouterActiveTurnLocked()
	sp.routerPendingAck = nil
	sp.routerNudged = false
	sp.routerNudgeInFlight = nil
	sp.routerRetries = 0
	sp.cancelRouterRetryLocked()
	sp.clearActiveTurnCheckpointLocked()
	sp.routerWorkingSince = time.Time{}
	sp.routerWorkingPane = ""
	sp.routerIdleScreen = screenMark{}
	sp.routerIdleCheckedAt = time.Time{}
	sp.routerStaleWorking = false
	sp.routerIdleSince = time.Time{}
	sp.routerNeedsBypassRelaunch = false
	sp.routerBypassPane = ""
	sp.routerBypassSession = ""
	sp.routerRefusalDialogPane = ""
	sp.routerRefusalDialogAt = time.Time{}
	sp.routerRefusalDialogCount = 0
	sp.routerRefusalNotifiedPane = ""
	delete(sp.authWallPending, routerName)
	sp.resetRouterWatchdogLocked()
}

const routerCanonicalKVKey = "router_canonical"

// routerCanonicalState tracks the active canonical router pane and session
// across Hub restarts and handovers so self-healing recovery never resurrects
// an obsolete generation into a duplicate router pane, and resolved session
// context windows survive Hub restarts.
type routerCanonicalState struct {
	PaneID            string    `json:"pane_id,omitempty"`
	Kind              string    `json:"kind,omitempty"`
	Session           string    `json:"session,omitempty"`
	ContextWindow     int       `json:"context_window,omitempty"`
	AutoCompactWindow int       `json:"auto_compact_window,omitempty"`
	Generation        uint64    `json:"generation,omitempty"`
	UpdatedAt         time.Time `json:"updated_at,omitempty"`
}

func (sp *Super) routerCanonicalLocked() *routerCanonicalState {
	if sp == nil {
		return nil
	}
	if !sp.routerCanonicalLoaded && sp.st != nil {
		sp.routerCanonicalLoaded = true
		var st routerCanonicalState
		if json.Unmarshal([]byte(sp.st.routerKV[routerCanonicalKVKey]), &st) == nil &&
			(st.PaneID != "" || st.Session != "") {
			st.Kind = canonicalSessionKind(normalizeRouterLiveKind(st.Kind))
			sp.routerCanonical = &st
		}
	}
	return sp.routerCanonical
}

func (sp *Super) setRouterCanonicalLocked(st *routerCanonicalState) {
	if sp == nil {
		return
	}
	sp.routerCanonicalLoaded = true
	if st == nil || (strings.TrimSpace(st.PaneID) == "" && strings.TrimSpace(st.Session) == "") {
		sp.routerCanonical = nil
		sp.setRouterKVLocked(routerCanonicalKVKey, "")
		return
	}
	cp := *st
	cp.PaneID = strings.TrimSpace(cp.PaneID)
	cp.Kind = canonicalSessionKind(normalizeRouterLiveKind(cp.Kind))
	cp.Session = strings.TrimSpace(cp.Session)
	sp.routerCanonical = &cp
	if b, err := json.Marshal(&cp); err == nil {
		sp.setRouterKVLocked(routerCanonicalKVKey, string(b))
	}
}

func (sp *Super) recordCanonicalRouterLaunchLocked(paneID, kind, session string, now time.Time) {
	sp.recordCanonicalRouterLaunchWithWindowLocked(paneID, kind, session, contextWindowSpec{}, now)
}

func (sp *Super) recordCanonicalRouterLaunchWithWindowLocked(paneID, kind, session string, win contextWindowSpec, now time.Time) {
	if sp == nil {
		return
	}
	paneID = strings.TrimSpace(paneID)
	session = strings.TrimSpace(session)
	if paneID == "" && session == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	win = sanitizeContextWindowSpec(win.ContextWindow, win.AutoCompactWindow)
	var gen uint64
	if prev := sp.routerCanonicalLocked(); prev != nil {
		gen = prev.Generation
	}
	sp.routerWindowProbe = nil
	sp.setRouterCanonicalLocked(&routerCanonicalState{
		PaneID:            paneID,
		Kind:              kind,
		Session:           session,
		ContextWindow:     win.ContextWindow,
		AutoCompactWindow: win.AutoCompactWindow,
		Generation:        gen + 1,
		UpdatedAt:         now,
	})
}

func (sp *Super) setRouterCanonicalWindowLocked(pane, kind, session string, win contextWindowSpec, now time.Time) {
	if sp == nil {
		return
	}
	win = sanitizeContextWindowSpec(win.ContextWindow, win.AutoCompactWindow)
	if win.effectiveWindow() <= 0 {
		return
	}
	pane = strings.TrimSpace(pane)
	session = strings.TrimSpace(session)
	if pane == "" && session == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	normKind := canonicalSessionKind(normalizeRouterLiveKind(kind))
	cur := sp.routerCanonicalLocked()
	if cur == nil {
		sp.setRouterCanonicalLocked(&routerCanonicalState{
			PaneID:            pane,
			Kind:              normKind,
			Session:           session,
			ContextWindow:     win.ContextWindow,
			AutoCompactWindow: win.AutoCompactWindow,
			Generation:        1,
			UpdatedAt:         now,
		})
		return
	}
	matched := (cur.PaneID != "" && pane != "" && cur.PaneID == pane) ||
		(cur.Session != "" && session != "" && cur.Session == session)
	if !matched {
		return
	}
	if cur.ContextWindow == win.ContextWindow && cur.AutoCompactWindow == win.AutoCompactWindow {
		return
	}
	next := *cur
	if pane != "" && next.PaneID == "" {
		next.PaneID = pane
	}
	if session != "" && next.Session == "" {
		next.Session = session
	}
	if normKind != "" && next.Kind == "" {
		next.Kind = normKind
	}
	next.ContextWindow = win.ContextWindow
	next.AutoCompactWindow = win.AutoCompactWindow
	next.UpdatedAt = now
	sp.setRouterCanonicalLocked(&next)
}
