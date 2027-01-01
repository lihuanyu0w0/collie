package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// preparePaneLaunch records pre-launch birth time, retires any previous claims
// for a reused pane ID, binds explicit session IDs (or initial prompt
// fingerprints), and pushes the same guard context to remote nodes BEFORE the
// agent process starts.
func (s *Server) preparePaneLaunch(ctx context.Context, machine, kind, paneID, name, cwd, initialPrompt string, args []string) string {
	kind = canonicalSessionKind(kind)
	s.markStarted(paneID)
	s.rememberPaneKind(paneID, kind)
	explicitSess := explicitSessionArg(kind, args)
	promptForMatch := ""
	if explicitSess != "" {
		s.rememberPaneSession(paneID, kind, explicitSess)
		if machine == "" && kind == "agy" {
			s.rememberAgySession(paneID, explicitSess)
		}
		if machine == "" {
			if p, _ := s.findTranscriptByExplicitID(kind, explicitSess); p != "" {
				claimTranscript(p, paneID)
			}
		}
	} else if p := strings.TrimSpace(initialPrompt); p != "" {
		promptForMatch = p
		s.rememberPanePrompt(paneID, p)
	}
	if name != "" {
		s.setObservedPaneName(paneID, name)
	}
	if machine == "" && name != "" && !isHubSystemName(name) {
		s.raiseWorkerPaneOOMScoreAdj(ctx, paneID, name)
	}
	if machine != "" {
		localPane, _ := split(paneID)
		s.syncRemotePaneContext(ctx, machine, nodePaneContext{
			PaneID:          localPane,
			Name:            name,
			Kind:            kind,
			Cwd:             cwd,
			Prompt:          promptForMatch,
			ExplicitSession: explicitSess,
			MarkStarted:     true,
			ExcludeSessions: s.collectRemoteExcludeSessions(machine),
		})
	}
	return explicitSess
}

type workspaceCreatedCtxKey struct{}

// withWorkspaceCreatedCallback attaches a hook invoked immediately after
// CreateWorkspace returns a pane and workspace ID, before readiness polling
// begins, so callers can persist IDs and react to concurrent stops right away.
func withWorkspaceCreatedCallback(ctx context.Context, fn func(paneID, wsID string)) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, workspaceCreatedCtxKey{}, fn)
}

func notifyWorkspaceCreated(ctx context.Context, paneID, wsID string) {
	if ctx == nil || (paneID == "" && wsID == "") {
		return
	}
	if fn, ok := ctx.Value(workspaceCreatedCtxKey{}).(func(paneID, wsID string)); ok && fn != nil {
		fn(paneID, wsID)
	}
}

// startAgent creates a workspace in cwd and starts a herdr agent in its pane.
// An "agent_not_ready" error means the agent is up but sitting on a dialog.
func (s *Server) startAgent(ctx context.Context, machine, herdrKind, name, cwd, label string, args []string) (paneID, wsID string, err error) {
	return s.startAgentWithPrompt(ctx, machine, herdrKind, name, cwd, label, args, "")
}

func (s *Server) startAgentWithPrompt(ctx context.Context, machine, herdrKind, name, cwd, label string, args []string, initialPrompt string) (paneID, wsID string, err error) {
	paneID, wsID, _, err = s.startAgentWithAnchor(ctx, machine, herdrKind, name, cwd, label, args, initialPrompt, startAgentAnchor{})
	return paneID, wsID, err
}

func claudeWorkspaceDefaultEnv(machine, kind string) map[string]string {
	if !isClaudeFamilyLaunch(kind) {
		return nil
	}
	if machine == "" {
		if _, explicitlySet := os.LookupEnv(claudeDisableAutoMemoryEnv); explicitlySet {
			return nil
		}
	}
	// Remote machines must never consult the Hub's local process env.
	return map[string]string{claudeDisableAutoMemoryEnv: "1"}
}

// claudeWorkspaceEnvForAgent builds the Herdr workspace environment for
// launching a Claude-family agent. In addition to claudeWorkspaceDefaultEnv,
// it injects DISABLE_AUTO_COMPACT=1 strictly for Collie's local managed router
// process (never Dream in router/, never ordinary workers, and never modifying
// ~/.claude/settings.json). Opt out with COLLIE_ROUTER_ALLOW_AUTO_COMPACT=1.
func claudeWorkspaceEnvForAgent(machine, kind, name string) map[string]string {
	env := cloneStringMap(claudeWorkspaceDefaultEnv(machine, kind))
	if machine == "" && isManagedRouterName(name) && isClaudeFamilyLaunch(kind) &&
		!parseTruthyEnv(os.Getenv(routerAllowAutoCompactEnv)) {
		if env == nil {
			env = map[string]string{}
		}
		env["DISABLE_AUTO_COMPACT"] = "1"
	}
	return env
}

func (s *Server) startAgentWithAnchor(ctx context.Context, machine, herdrKind, name, cwd, label string, args []string, initialPrompt string, anchor startAgentAnchor) (paneID, wsID string, rebound bool, err error) {
	if err := s.agentMissing(machine, herdrKind); err != nil {
		return "", "", false, err
	}
	if isBridgeKind(herdrKind) {
		paneID, wsID, err = s.startBridgeAgent(ctx, machine, herdrKind, name, cwd, label, args)
		return paneID, wsID, false, err
	}
	if machine == "" {
		if p := s.localStandalonePlugin(herdrKind); p != nil {
			if p.Protocol == "acp" {
				paneID, wsID, err = s.startBridgeAgent(ctx, "", p.ID, name, cwd, label, args)
				return paneID, wsID, false, err
			}
			paneID, wsID, err = s.startCustomCommandAgentWithPrompt(ctx, "", p.ID, p.toLaunchOverride(), name, cwd, label, args, initialPrompt)
			return paneID, wsID, false, err
		}
		if ov, _, ok := s.effectiveEngineOverride(herdrKind); ok {
			paneID, wsID, err = s.startCustomCommandAgentWithPrompt(ctx, "", herdrKind, ov, name, cwd, label, args, initialPrompt)
			return paneID, wsID, false, err
		}
	} else {
		if ov, src, ok := s.effectiveEngineOverride(herdrKind); ok && src == "settings" {
			paneID, wsID, err = s.startCustomCommandAgentWithPrompt(ctx, machine, herdrKind, ov, name, cwd, label, args, initialPrompt)
			return paneID, wsID, false, err
		}
	}
	launchArgs := append([]string(nil), args...)
	if herdrKind == "claude" && !hasClaudeSessionFlag(launchArgs) {
		// Pin fresh Claude Code sessions to an explicit UUID so concurrent
		// sessions in the same directory never need heuristic matching.
		launchArgs = append(launchArgs, "--session-id", newUUIDv4())
	}
	if herdrKind == "codex" {
		launchArgs = withCodexNoUpdateCheck(launchArgs)
	}
	s.trustForStart(ctx, machine, herdrKind, cwd, launchArgs)
	wsID, paneID, err = s.herdr.CreateWorkspaceWithEnv(ctx, machine, cwd, label, claudeWorkspaceEnvForAgent(machine, herdrKind, name))
	if err != nil {
		return "", "", false, err
	}
	if name != "" && paneID != "" {
		s.herdr.Remember(paneID, name)
	}
	notifyWorkspaceCreated(ctx, paneID, wsID)
	if ctx.Err() != nil {
		return paneID, wsID, false, ctx.Err()
	}
	explicitSess := s.preparePaneLaunch(ctx, machine, herdrKind, paneID, name, cwd, initialPrompt, launchArgs)
	// A brand-new shell needs a moment to reach its prompt; retry until herdr
	// accepts the pane or we run out of patience. Fold names >32 chars at the
	// Collie -> Herdr boundary while keeping the canonical name in Remember().
	params := map[string]any{"name": herdrAgentName(name), "kind": herdrKind, "pane_id": paneID, "timeout_ms": 60000}
	if len(launchArgs) > 0 {
		params["args"] = launchArgs
	}
	retryInterval := s.startRetryInterval
	if retryInterval <= 0 {
		retryInterval = 600 * time.Millisecond
	}
	startCtx, cancelStart := context.WithCancel(ctx)
	defer cancelStart()
	watchCtx, cancelWatch := context.WithCancel(ctx)
	var authMu sync.Mutex
	var detectedAuth *cliAuthWall
	var detectedQuota *WorkerQuotaExhaustedError
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		initDelay := s.authWatchInitialDelay
		if initDelay <= 0 {
			initDelay = 2500 * time.Millisecond
		}
		pollEvery := s.authWatchPollInterval
		if pollEvery <= 0 {
			pollEvery = 1500 * time.Millisecond
		}
		confirmWait := coldStartAuthWallConfirmDelay
		if s.authWatchPollInterval > 0 {
			confirmWait = pollEvery
		}
		timer := time.NewTimer(initDelay)
		defer timer.Stop()
		var firstRule string
		var firstAt time.Time
		quotaOpts := cliAuthDetectOptions{IgnoreSpans: []string{initialPrompt}}
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-timer.C:
			}
			rctx, rcancel := context.WithTimeout(watchCtx, 2*time.Second)
			rr, rerr := s.herdr.Read(rctx, paneID, "detection", "text", 0)
			rcancel()
			if rerr == nil {
				if wall, ok := detectCLIAuthWall(rr.Text); ok {
					rule := firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason))
					now := time.Now()
					if firstRule == "" || firstRule != rule {
						firstRule = rule
						firstAt = now
					} else if now.Sub(firstAt) >= confirmWait {
						authMu.Lock()
						wcopy := wall
						detectedAuth = &wcopy
						authMu.Unlock()
						cancelStart()
						return
					}
				} else if qMsg, qReset, qOK := detectWorkerStartupQuotaScreen(rr.Text, quotaOpts); qOK {
					now := time.Now()
					if firstRule != workerHardQuotaRule {
						firstRule = workerHardQuotaRule
						firstAt = now
					} else if now.Sub(firstAt) >= confirmWait {
						authMu.Lock()
						detectedQuota = &WorkerQuotaExhaustedError{
							Kind:      herdrKind,
							Reason:    qMsg,
							ResetHint: qReset,
							Phase:     "init",
						}
						authMu.Unlock()
						cancelStart()
						return
					}
				} else {
					firstRule = ""
					firstAt = time.Time{}
				}
			}
			timer.Reset(pollEvery)
		}
	}()
	startLoop := func(loopCtx context.Context, limit time.Duration) error {
		deadline := time.Now().Add(limit)
		var callErr error
		for {
			callErr = s.herdr.Call(loopCtx, "agent.start", params, nil)
			var he *HerdrError
			if callErr == nil || !errors.As(callErr, &he) || isNonRetryableAgentStartErrCode(he.Code) ||
				time.Now().After(deadline) || loopCtx.Err() != nil {
				return callErr
			}
			select {
			case <-loopCtx.Done():
				return loopCtx.Err()
			case <-time.After(retryInterval):
			}
		}
	}
	err = startLoop(startCtx, 10*time.Second)
	cancelWatch()
	<-watchDone
	authMu.Lock()
	foundAuth := detectedAuth
	foundQuota := detectedQuota
	authMu.Unlock()
	if foundAuth != nil {
		return paneID, wsID, false, &CLIAuthRequiredError{
			Kind:    herdrKind,
			Reason:  foundAuth.Reason,
			Rule:    foundAuth.Rule,
			Waiting: foundAuth.Waiting,
		}
	}
	if foundQuota != nil {
		return paneID, wsID, false, foundQuota
	}
	var he *HerdrError
	if err != nil && errors.As(err, &he) && he.Code == "agent_name_taken" {
		if rPane, rWS, ok, retryStart := s.resolveAgentNameTaken(ctx, machine, herdrKind, name, cwd, paneID, wsID, anchor, he); ok {
			if wsID != "" && wsID != rWS {
				closeCtx, closeCancel := context.WithTimeout(context.Background(), 5*time.Second)
				if cerr := s.herdr.Call(closeCtx, "workspace.close", map[string]any{"workspace_id": wsID}, nil); cerr != nil && !isHerdrNotFoundErr(cerr) {
					log.Printf("startAgent %s: close unused workspace %s after re-bind: %v", name, wsID, cerr)
				}
				closeCancel()
			}
			if paneID != "" && paneID != rPane {
				s.herdr.ForgetPane(paneID)
			}
			s.herdr.Remember(rPane, name)
			notifyWorkspaceCreated(ctx, rPane, rWS)
			return rPane, rWS, true, nil
		} else if retryStart {
			delay := s.nameTakenDelay
			if delay <= 0 {
				delay = 150 * time.Millisecond
			}
			select {
			case <-ctx.Done():
				return paneID, wsID, false, ctx.Err()
			case <-time.After(delay):
			}
			err = startLoop(ctx, 3*time.Second)
		}
	}
	he = nil
	if err != nil && errors.As(err, &he) && he.Code == "agent_not_ready" && ctx.Err() == nil && s.sup == nil {
		rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
		rr, rerr := s.herdr.Read(rctx, paneID, "detection", "text", 0)
		rcancel()
		if rerr == nil {
			if wall, ok := detectCLIAuthWall(rr.Text); ok {
				return paneID, wsID, false, &CLIAuthRequiredError{
					Kind:    herdrKind,
					Reason:  wall.Reason,
					Rule:    wall.Rule,
					Waiting: wall.Waiting,
				}
			}
		}
	}
	he = nil
	if err == nil || (errors.As(err, &he) && he.Code == "agent_not_ready") {
		if machine == "" && explicitSess != "" {
			if p, _ := s.findTranscriptByExplicitID(herdrKind, explicitSess); p != "" {
				claimTranscript(p, paneID)
			}
		}
		s.herdr.Remember(paneID, name)
		if machine == "" && name != "" && !isHubSystemName(name) {
			s.raiseWorkerPaneOOMScoreAdj(ctx, paneID, name)
		}
	}
	return paneID, wsID, false, err
}

// isNonRetryableAgentStartErrCode reports whether a HerdrError code from
// `agent.start` is terminal (state handoff or deterministic argument/config
// error) and must fail fast instead of burning the 10s readiness retry loop.
func isNonRetryableAgentStartErrCode(code string) bool {
	switch code {
	case "agent_not_ready", "agent_name_taken",
		"invalid_agent_name", "unsupported_agent_kind", "invalid_agent_argument":
		return true
	default:
		return false
	}
}

func (s *Server) collieBinFor(machine string) string {
	if machine != "" {
		if mc, err := s.herdr.machine(machine); err == nil && mc.Bin != "" {
			return mc.Bin
		}
		return "collie"
	}
	if bin := s.sup.executableBin(); bin != "" {
		return bin
	}
	bin, _ := os.Executable()
	if r, err := filepath.EvalSymlinks(bin); err == nil {
		bin = r
	}
	if bin == "" {
		return "collie"
	}
	return stableBin(bin, collieDir())
}

func (s *Server) bridgeTranscriptDir(kind string) string {
	return filepath.Join(s.collieDataDir(), "transcripts", kind)
}

// startCustomCommandAgent launches a built-in engine command override (such as
// a wrapper script) or a standalone TUI plugin inside a fresh Herdr pane via
// shell input, injecting `HERDR_AGENT=<detect_as>` so Herdr identifies the
// foreground process and applies the expected screen manifest.
func (s *Server) startCustomCommandAgent(ctx context.Context, machine, herdrKind string, ov EngineLaunchOverride, name, cwd, label string, args []string) (paneID, wsID string, err error) {
	return s.startCustomCommandAgentWithPrompt(ctx, machine, herdrKind, ov, name, cwd, label, args, "")
}

const routerAllowAutoCompactEnv = "COLLIE_ROUTER_ALLOW_AUTO_COMPACT"

// applyManagedClaudeRouterEnv disables Claude CLI's native in-turn
// auto-compaction strictly for Collie's managed router process (never ordinary
// workers) unless explicitly overridden in ov.Env or opted out via
// COLLIE_ROUTER_ALLOW_AUTO_COMPACT=1. Collie already manages router rotation
// via handover + memory/ and Dream, so native auto-compact mid-handover only
// stalls turns and drops context.
func applyManagedClaudeRouterEnv(ov EngineLaunchOverride, detectKind, name string) EngineLaunchOverride {
	if !isManagedRouterName(name) || !strings.EqualFold(strings.TrimSpace(detectKind), "claude") {
		return ov
	}
	if parseTruthyEnv(os.Getenv(routerAllowAutoCompactEnv)) {
		return ov
	}
	if ov.Env != nil {
		if _, explicit := ov.Env["DISABLE_AUTO_COMPACT"]; explicit {
			return ov
		}
	}
	env := cloneStringMap(ov.Env)
	if env == nil {
		env = map[string]string{}
	}
	env["DISABLE_AUTO_COMPACT"] = "1"
	ov.Env = env
	return ov
}

func (s *Server) startCustomCommandAgentWithPrompt(ctx context.Context, machine, herdrKind string, ov EngineLaunchOverride, name, cwd, label string, args []string, initialPrompt string) (paneID, wsID string, err error) {
	detectKind := customCommandDetectKind(ov, herdrKind)
	ov = applyManagedClaudeRouterEnv(ov, detectKind, name)
	trustKind := herdrKind
	if !strings.EqualFold(detectKind, "none") && detectKind != "" {
		trustKind = detectKind
	}
	launchArgs := append([]string(nil), args...)
	isCodexTarget := (herdrKind == "codex" && !strings.EqualFold(detectKind, "none")) || strings.EqualFold(detectKind, "codex")
	if isCodexTarget && !hasCodexConfigKey(ov.Args, codexNoUpdateCheckKey) {
		launchArgs = withCodexNoUpdateCheck(launchArgs)
	}
	s.trustForStart(ctx, machine, trustKind, cwd, launchArgs)

	wsID, paneID, err = s.herdr.CreateWorkspace(ctx, machine, cwd, label)
	if err != nil {
		return "", "", err
	}
	if name != "" && paneID != "" {
		s.herdr.Remember(paneID, name)
	}
	notifyWorkspaceCreated(ctx, paneID, wsID)
	if ctx.Err() != nil {
		return paneID, wsID, ctx.Err()
	}
	explicitSess := s.preparePaneLaunch(ctx, machine, trustKind, paneID, name, cwd, initialPrompt, launchArgs)
	s.markCustomCommandPane(paneID)

	targetHome := s.home
	if machine != "" {
		if mc, merr := s.herdr.machine(machine); merr == nil && mc.Home != "" {
			targetHome = mc.Home
		} else {
			targetHome = ""
		}
	}
	cmdLine := buildCustomCommandLine(ov, herdrKind, launchArgs, targetHome)

	// Wait briefly for the shell PTY to initialize, then submit the launch command.
	select {
	case <-ctx.Done():
		return paneID, wsID, ctx.Err()
	case <-time.After(150 * time.Millisecond):
	}
	sendErr := s.herdr.Call(ctx, "pane.send_input", map[string]any{
		"pane_id": paneID,
		"text":    cmdLine,
		"keys":    []string{"Enter"},
	}, nil)
	if sendErr != nil {
		if e1 := s.herdr.Call(ctx, "pane.send_text", map[string]any{"pane_id": paneID, "text": cmdLine}, nil); e1 != nil {
			return paneID, wsID, e1
		}
		if e2 := s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": paneID, "keys": []string{"enter"}}, nil); e2 != nil {
			return paneID, wsID, e2
		}
	}

	expectDetect := !strings.EqualFold(detectKind, "none")
	finish := func(blocked bool) (string, string, error) {
		_ = s.herdr.Call(ctx, "agent.rename", map[string]any{"target": paneID, "name": herdrAgentName(name)}, nil)
		if machine == "" && explicitSess != "" {
			if p, _ := s.findTranscriptByExplicitID(trustKind, explicitSess); p != "" {
				claimTranscript(p, paneID)
			}
		}
		s.herdr.Remember(paneID, name)
		if machine == "" && name != "" && !isHubSystemName(name) {
			s.raiseWorkerPaneOOMScoreAdj(ctx, paneID, name)
		}
		if blocked {
			return paneID, wsID, &HerdrError{Code: "agent_not_ready", Message: herdrKind + " custom command blocked on startup"}
		}
		return paneID, wsID, nil
	}

	readyTimeout := s.customCommandReadyTimeout
	if readyTimeout <= 0 {
		readyTimeout = 60 * time.Second
	}
	pollInterval := s.customCommandPollInterval
	if pollInterval <= 0 {
		pollInterval = 250 * time.Millisecond
	}
	deadline := time.Now().Add(readyTimeout)
	for poll := 0; ; poll++ {
		var info struct {
			Agent struct {
				Agent         *string `json:"agent"`
				Status        string  `json:"agent_status"`
				Ready         bool    `json:"interactive_ready"`
				LaunchPending bool    `json:"launch_pending"`
			} `json:"agent"`
		}
		if callErr := s.herdr.Call(ctx, "agent.get", map[string]any{"target": paneID}, &info); callErr == nil &&
			info.Agent.Agent != nil && *info.Agent.Agent != "" {
			got := *info.Agent.Agent
			if !expectDetect || got == detectKind || got == herdrKind {
				if info.Agent.Status == "blocked" {
					return finish(true)
				}
				if got == "codex" || detectKind == "codex" || got == "agy" || detectKind == "agy" {
					if info.Agent.Ready || (!info.Agent.LaunchPending && (info.Agent.Status == "idle" || info.Agent.Status == "done")) {
						return finish(false)
					}
				} else {
					return finish(false)
				}
			}
		}
		if poll > 0 && poll%6 == 0 {
			if rr, rerr := s.herdr.Read(ctx, paneID, "recent_unwrapped", "text", 20); rerr == nil {
				if why := isCustomCommandFatalLine(rr.Text); why != "" {
					return paneID, wsID, errors.New(why)
				}
				if wall, ok := detectCLIAuthWall(rr.Text); ok {
					return paneID, wsID, &CLIAuthRequiredError{
						Kind:    herdrKind,
						Reason:  wall.Reason,
						Rule:    wall.Rule,
						Waiting: wall.Waiting,
					}
				}
				if qMsg, qReset, ok := detectWorkerStartupQuotaScreen(rr.Text, cliAuthDetectOptions{IgnoreSpans: []string{initialPrompt}}); ok {
					return paneID, wsID, &WorkerQuotaExhaustedError{
						Kind:      herdrKind,
						Reason:    qMsg,
						ResetHint: qReset,
						Phase:     "init",
					}
				}
			}
			// Standalone custom TUI without a Herdr detection hint: settle after ~1.5s if no shell error appeared.
			if !expectDetect && poll >= 6 {
				return finish(false)
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			if !time.Now().After(deadline) && errors.Is(ctx.Err(), context.Canceled) {
				return paneID, wsID, ctx.Err()
			}
			return paneID, wsID, s.customCommandTimeoutErr(ctx, paneID, herdrKind, readyTimeout)
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return paneID, wsID, s.customCommandTimeoutErr(ctx, paneID, herdrKind, readyTimeout)
			}
			return paneID, wsID, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func (s *Server) customCommandTimeoutErr(ctx context.Context, paneID, herdrKind string, timeout time.Duration) error {
	rctx := ctx
	var cancel context.CancelFunc
	if rctx == nil || rctx.Err() != nil {
		rctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
	}
	if rr, rerr := s.herdr.Read(rctx, paneID, "recent_unwrapped", "text", 20); rerr == nil {
		if why := isCustomCommandFatalLine(rr.Text); why != "" {
			return errors.New(why)
		}
		if wall, ok := detectCLIAuthWall(rr.Text); ok {
			return &CLIAuthRequiredError{
				Kind:    herdrKind,
				Reason:  wall.Reason,
				Rule:    wall.Rule,
				Waiting: wall.Waiting,
			}
		}
		if qMsg, qReset, ok := detectWorkerStartupQuotaScreen(rr.Text, cliAuthDetectOptions{}); ok {
			return &WorkerQuotaExhaustedError{
				Kind:      herdrKind,
				Reason:    qMsg,
				ResetHint: qReset,
				Phase:     "init",
			}
		}
		if why := deathReason(rr.Text); why != "" {
			return errors.New(why)
		}
	}
	durLabel := timeout.String()
	if timeout >= time.Second && timeout%time.Second == 0 {
		durLabel = fmt.Sprintf("%ds", int(timeout/time.Second))
	}
	return fmt.Errorf("%s custom command did not become ready in time (%s)", herdrKind, durLabel)
}

// startBridgeAgent starts `collie _bridge <kind>` inside a fresh Herdr pane
// without modifying Herdr's built-in agent kinds. The bridge drives the agent's
// ACP stdio server and reports lifecycle state back to Herdr via
// `pane.report_agent`.
func (s *Server) startBridgeAgent(ctx context.Context, machine, kind, name, cwd, label string, args []string) (paneID, wsID string, err error) {
	wsID, paneID, err = s.herdr.CreateWorkspace(ctx, machine, cwd, label)
	if err != nil {
		return "", "", err
	}
	if name != "" && paneID != "" {
		s.herdr.Remember(paneID, name)
	}
	notifyWorkspaceCreated(ctx, paneID, wsID)
	if ctx.Err() != nil {
		return paneID, wsID, ctx.Err()
	}
	s.preparePaneLaunch(ctx, machine, kind, paneID, name, cwd, "", args)
	cmdArgs := []string{s.collieBinFor(machine), "_bridge", kind, "--name", name}
	if machine == "" {
		if dir := s.bridgeTranscriptDir(kind); dir != "" {
			if home := filepath.Dir(filepath.Dir(dir)); home != "" {
				cmdArgs = append(cmdArgs, "--collie-home", home)
			}
		}
	}
	cmdArgs = append(cmdArgs, args...)
	quoted := make([]string, len(cmdArgs))
	for i, a := range cmdArgs {
		quoted[i] = shellQuote(a)
	}
	cmdLine := strings.Join(quoted, " ")

	// Wait briefly for the shell PTY to initialize, then launch the bridge.
	select {
	case <-ctx.Done():
		return paneID, wsID, ctx.Err()
	case <-time.After(150 * time.Millisecond):
	}
	sendErr := s.herdr.Call(ctx, "pane.send_input", map[string]any{
		"pane_id": paneID,
		"text":    cmdLine,
		"keys":    []string{"Enter"},
	}, nil)
	if sendErr != nil {
		if e1 := s.herdr.Call(ctx, "pane.send_text", map[string]any{"pane_id": paneID, "text": cmdLine}, nil); e1 != nil {
			return paneID, wsID, e1
		}
		if e2 := s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": paneID, "keys": []string{"enter"}}, nil); e2 != nil {
			return paneID, wsID, e2
		}
	}

	fatalPrefix := "[" + kind + "-bridge] fatal:"
	deadline := time.Now().Add(45 * time.Second)
	for poll := 0; ; poll++ {
		var info struct {
			Agent struct {
				Agent  *string `json:"agent"`
				Status string  `json:"agent_status"`
			} `json:"agent"`
		}
		if callErr := s.herdr.Call(ctx, "agent.get", map[string]any{"target": paneID}, &info); callErr == nil &&
			info.Agent.Agent != nil && *info.Agent.Agent == kind {
			_ = s.herdr.Call(ctx, "agent.rename", map[string]any{"target": paneID, "name": herdrAgentName(name)}, nil)
			s.herdr.Remember(paneID, name)
			if machine == "" && name != "" && !isHubSystemName(name) {
				s.raiseWorkerPaneOOMScoreAdj(ctx, paneID, name)
			}
			if info.Agent.Status == "blocked" {
				return paneID, wsID, &HerdrError{Code: "agent_not_ready", Message: kind + " agent blocked on startup"}
			}
			return paneID, wsID, nil
		}
		if poll > 0 && poll%6 == 0 {
			if rr, rerr := s.herdr.Read(ctx, paneID, "recent_unwrapped", "text", 20); rerr == nil {
				for _, l := range strings.Split(rr.Text, "\n") {
					if i := strings.Index(l, fatalPrefix); i >= 0 {
						fatalLine := strings.TrimSpace(l[i:])
						if hardQuotaLineMatches(fatalLine) && !transientRateBurstRe.MatchString(fatalLine) {
							return paneID, wsID, &WorkerQuotaExhaustedError{
								Kind:      kind,
								Reason:    clip(fatalLine, 200),
								ResetHint: extractQuotaResetHint(fatalLine),
								Phase:     "init",
							}
						}
						return paneID, wsID, errors.New(fatalLine)
					}
				}
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			if rr, rerr := s.herdr.Read(ctx, paneID, "recent_unwrapped", "text", 20); rerr == nil {
				if why := deathReason(rr.Text); why != "" {
					return paneID, wsID, errors.New(why)
				}
			}
			return paneID, wsID, errors.New(kind + " bridge did not become ready in time")
		}
		select {
		case <-ctx.Done():
			return paneID, wsID, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}
