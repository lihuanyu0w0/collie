package collie

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ACP v1 JSON-RPC 2.0 bridge runtime used by `collie _bridge <provider> [flags]`.
// Shared PTY/paste input, pane metadata, JSONL transcript helpers, Herdr socket
// reporting, and numbered approval menus live in bridge_common.go.

type acpProvider interface {
	Kind() string
	DisplayName() string
	Source() string
	LogPrefix() string
	BinName() string
	BinFlag() string
	BypassFlag() string
	SupportsEffort() bool
	BuildACPArgs(cfg acpBridgeConfig) []string
	BuildEnv(base []string, cfg acpBridgeConfig) []string
	FilterStderrLine(line string) (string, bool)
	PlaceholderToolTitle() string
	DefaultBannerModel(cfg acpBridgeConfig) string
	DefaultBannerEffort(cfg acpBridgeConfig) string
	FormatSessionOpenError(op string, err error) error
}

// acpModelSetter is optionally implemented by providers (such as local ACP
// plugins) that wish to apply the chosen model via ACP `session/set_config_option`
// when the server's reported model differs from the requested model.
type acpModelSetter interface {
	RequestedModel(cfg acpBridgeConfig) string
}

// acpEffortSetter opts a provider into ACP reasoning configuration.
type acpEffortSetter interface {
	RequestedEffort(cfg acpBridgeConfig) string
}

// ACP plugins without a launch-time effort transport can apply their declared
// effort through the session's advertised config options. Keep the opt-in
// alongside the protocol implementation; the plugin manifest is unchanged.
func (p *pluginProvider) RequestedEffort(cfg acpBridgeConfig) string {
	if p.spec.EffortFlag != "" || p.spec.EffortEnv != "" {
		return ""
	}
	return p.effectiveEffort(cfg)
}

func acpProviderFor(kind string) acpProvider {
	switch kind {
	case "doubao":
		return doubaoProvider{}
	case "cursor":
		return cursorProvider{}
	case "omp", "oh-my-pi":
		return ompProvider{}
	}
	return nil
}

// ---------------------------------------------------------------- JSON-RPC wire types

type rpcFrame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	if len(e.Data) > 0 && string(e.Data) != "null" {
		return fmt.Sprintf("rpc error %d: %s (%s)", e.Code, e.Message, string(e.Data))
	}
	return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message)
}

type acpPermOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type acpPermRequest struct {
	ID         json.RawMessage
	Title      string
	Kind       string
	Command    string
	IsQuestion bool
	Options    []acpPermOption
	Lines      int // number of terminal lines printed for the prompt menu
}

// ---------------------------------------------------------------- bridge runtime

type acpBridge struct {
	provider      acpProvider
	cfg           acpBridgeConfig
	herdrSock     string
	paneID        string
	transcriptDir string
	stdin         io.Reader
	stdout        io.Writer
	stderr        io.Writer
	tty           bool

	cmd      *exec.Cmd
	acpIn    io.WriteCloser
	acpOut   io.ReadCloser
	acpErr   io.ReadCloser
	writeMu  sync.Mutex
	outMu    sync.Mutex
	permMu   sync.Mutex
	reportMu sync.Mutex
	nextID   atomic.Int64
	herdrSeq atomic.Int64

	pendMu     sync.Mutex
	pending    map[int64]chan rpcFrame
	readClosed bool
	requestWG  sync.WaitGroup
	loopWG     sync.WaitGroup

	childDone           chan struct{}
	childErr            error
	caps                acpAgentCapabilities
	sessionOpened       bool
	maxFrameBytes       int           // optional test override (0 = acpMaxFrameBytes)
	cancelTimeout       time.Duration // optional test override (0 = defaultBridgeCancelTimeout)
	cancelNotifyTimeout time.Duration // optional test override (0 = defaultACPCancelNotifyTimeout)
	cancelWD            bridgeCancelWatchdog

	stateMu            sync.Mutex
	sessionID          string
	unsettledSessionID string // sessionID with a started prompt not yet closed by a normal stopReason
	unsettledTurnSeq   int64
	sessionTitle       string
	logPath            string
	logFile            *os.File
	modelLabel         string
	effortLabel        string
	replaying          bool
	skipReplayLog      bool
	working            bool
	streamedText       bool
	turnHadOutput      bool
	turnUsageSeen      bool
	turnSeq            int64
	msgSeq             int64
	curMsgID           string
	thoughtSeq         int64
	curThoughtID       string
	curThoughtRawID    string
	activePerm         *acpPermRequest
	toolTitles         map[string]string
	toolInputs         map[string]string
	lastCtrlC          time.Time

	promptQueue chan string
	permReply   chan string
	done        chan struct{}
}

func (b *acpBridge) run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	if b.provider == nil {
		return errors.New("acp bridge missing provider")
	}
	// ACP session methods require an absolute working directory. Normalize it
	// once so child launch, session RPCs, and pane metadata all agree.
	cwd, err := filepath.Abs(b.cfg.Cwd)
	if err != nil {
		return fmt.Errorf("resolve acp cwd: %w", err)
	}
	b.cfg.Cwd = cwd
	if b.pending == nil {
		b.pending = map[int64]chan rpcFrame{}
	}
	if b.promptQueue == nil {
		b.promptQueue = make(chan string, 64)
	}
	if b.permReply == nil {
		b.permReply = make(chan string, 4)
	}
	b.done = make(chan struct{})
	defer func() {
		cancel()
		close(b.done)
		if b.cmd != nil {
			b.cleanup()
		}
	}()

	if err := os.MkdirAll(b.transcriptDir, 0o700); err != nil {
		return fmt.Errorf("create transcript dir: %w", err)
	}
	b.toolTitles = map[string]string{}
	b.toolInputs = map[string]string{}

	if err := b.startACP(ctx); err != nil {
		return err
	}
	b.childDone = make(chan struct{})
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		b.copyStderr()
	}()
	go func() {
		b.readACPLoop()
		<-stderrDone
		b.childErr = b.cmd.Wait()
		close(b.childDone)
	}()

	// 1) ACP initialize (must include non-empty clientInfo.name).
	// Intentionally skip `authenticate` and go straight to session/new|load:
	// pre-authenticated CLIs are already ready, while calling `authenticate`
	// when logged out can spawn a blocking browser OAuth flow.
	initCtx, initCancel := context.WithTimeout(ctx, 30*time.Second)
	initRaw, err := b.callACP(initCtx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{
			"name":    "collie",
			"version": version,
		},
	})
	initCancel()
	if err != nil {
		return fmt.Errorf("acp initialize: %w", err)
	}

	var initResult struct {
		AgentCapabilities acpAgentCapabilities `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initRaw, &initResult)
	b.caps = initResult.AgentCapabilities

	// 2) session/new, session/load or session/resume
	if err := b.openSession(ctx); err != nil {
		return err
	}

	// 3) Persist local pane metadata, render the ready banner, and start the
	//    stdin reader BEFORE advertising idle readiness to Herdr so an immediate
	//    first prompt written after startBridgeAgent returns can never outrace
	//    banner output, local transcript discovery, or the PTY input loop.
	b.writePaneMeta()
	b.printBanner()

	inputReady := make(chan struct{})
	b.loopWG.Add(1)
	go func() {
		defer b.loopWG.Done()
		b.inputLoop(ctx, cancel, inputReady)
	}()
	<-inputReady

	// 4) Report active agent first, then session metadata, to Herdr.
	//    Start promptLoop right after so the initial idle+session lifecycle
	//    reports always precede the first working report, even on pre-buffered stdin.
	b.reportAgent("idle", "")
	b.reportSession()

	promptDone := make(chan struct{})
	b.loopWG.Add(1)
	go func() {
		defer b.loopWG.Done()
		defer close(promptDone)
		b.promptLoop(ctx)
	}()

	var runErr error
	select {
	case <-ctx.Done():
	case <-promptDone:
	case <-b.childDone:
		if b.childErr != nil && ctx.Err() == nil {
			runErr = fmt.Errorf("%s acp exited: %w", b.provider.Kind(), b.childErr)
		}
	}
	cancel()
	select {
	case <-promptDone:
	case <-time.After(2 * time.Second):
	}
	if runErr == nil && b.cancelWD.expired() {
		runErr = fmt.Errorf("%s cancel timed out after %s", b.provider.Kind(), b.cancelWD.timeoutOrDefault(b.cancelTimeout))
	}
	return runErr
}

func (b *acpBridge) startACP(ctx context.Context) error {
	acpArgs := b.provider.BuildACPArgs(b.cfg)
	if err := ctx.Err(); err != nil {
		return err
	}
	// The bridge owns shutdown: CommandContext would SIGKILL the child as
	// soon as the input loop cancels ctx, before close/EOF can flush sessions.
	cmd := exec.Command(b.cfg.Bin, acpArgs...)
	cmd.Dir = b.cfg.Cwd
	cmd.Env = stripHerdrHookEnv(b.provider.BuildEnv(os.Environ(), b.cfg))
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	errPipe, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s acp: %w", b.provider.Kind(), err)
	}
	if !isHubSystemName(b.cfg.Name) && cmd.Process != nil {
		bumpProcessOOMScoreAdj(cmd.Process.Pid, workerOOMScoreAdj)
	}
	b.cmd, b.acpIn, b.acpOut, b.acpErr = cmd, in, out, errPipe
	return nil
}

func (b *acpBridge) copyStderr() {
	r := bufio.NewReaderSize(b.acpErr, 64*1024)
	for {
		line, err := r.ReadString('\n')
		if s := strings.TrimSpace(line); s != "" {
			if cleaned, ok := b.provider.FilterStderrLine(s); ok && cleaned != "" {
				b.printf("\x1b[33m%s\x1b[0m\n", cleaned)
			}
		}
		if err != nil {
			return
		}
	}
}

func (b *acpBridge) openSession(ctx context.Context) error {
	sessCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	var raw json.RawMessage
	var err error
	if b.cfg.Resume != "" {
		sid := b.cfg.Resume
		lp := filepath.Join(b.transcriptDir, sid+".jsonl")
		hadExisting := fileNonEmpty(lp)
		f, ferr := os.OpenFile(lp, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if ferr != nil {
			return fmt.Errorf("open transcript %s: %w", lp, ferr)
		}
		b.stateMu.Lock()
		b.sessionID = sid
		b.logPath = lp
		b.logFile = f
		method := "session/load"
		if b.caps.SessionCapabilities.Resume != nil {
			method = "session/resume"
		}
		b.replaying = method == "session/load"
		b.skipReplayLog = b.replaying && hadExisting
		b.stateMu.Unlock()

		params := map[string]any{
			"sessionId": sid, "cwd": b.cfg.Cwd, "mcpServers": []any{},
		}
		raw, err = b.callACP(sessCtx, method, params)
		if acpMethodMissing(err) {
			// Legacy agents may omit capabilities, and some agents advertise
			// a method they do not actually implement. Retry only when the
			// method is missing, never on a genuine session error.
			if method == "session/resume" {
				method = "session/load"
			} else {
				method = "session/resume"
			}
			b.stateMu.Lock()
			b.replaying = method == "session/load"
			b.skipReplayLog = b.replaying && hadExisting
			b.stateMu.Unlock()
			raw, err = b.callACP(sessCtx, method, params)
		}
		b.stateMu.Lock()
		b.replaying = false
		b.skipReplayLog = false
		b.curMsgID = ""
		b.curThoughtID = ""
		b.curThoughtRawID = ""
		b.stateMu.Unlock()
		if err != nil {
			return b.provider.FormatSessionOpenError(method+" "+sid, err)
		}
	} else {
		raw, err = b.callACP(sessCtx, "session/new", map[string]any{
			"cwd":        b.cfg.Cwd,
			"mcpServers": []any{},
		})
		if err != nil {
			return b.provider.FormatSessionOpenError("session/new", err)
		}
	}

	var res struct {
		SessionID string `json:"sessionId"`
		Models    *struct {
			CurrentModelID  string `json:"currentModelId"`
			AvailableModels []struct {
				ModelID string `json:"modelId"`
				Name    string `json:"name"`
			} `json:"availableModels"`
		} `json:"models"`
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	_ = json.Unmarshal(raw, &res)

	b.stateMu.Lock()
	if b.sessionID == "" {
		b.sessionID = res.SessionID
	}
	if b.sessionID == "" {
		b.stateMu.Unlock()
		return errors.New("acp session/new returned empty sessionId")
	}
	b.sessionOpened = true
	if b.logFile == nil {
		lp := filepath.Join(b.transcriptDir, b.sessionID+".jsonl")
		f, ferr := os.OpenFile(lp, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if ferr != nil {
			b.stateMu.Unlock()
			return fmt.Errorf("open transcript %s: %w", lp, ferr)
		}
		b.logPath = lp
		b.logFile = f
	}
	// Resolve human-friendly model & effort labels for the banner.
	currentModelID := ""
	if res.Models != nil {
		currentModelID = res.Models.CurrentModelID
		b.modelLabel = res.Models.CurrentModelID
		for _, m := range res.Models.AvailableModels {
			if m.ModelID == res.Models.CurrentModelID && m.Name != "" {
				b.modelLabel = m.Name
				break
			}
		}
	}
	for _, opt := range res.ConfigOptions {
		if b.provider.SupportsEffort() && opt.isEffort() && opt.CurrentValue != "" {
			b.effortLabel = opt.CurrentValue
		}
		if (opt.ID == "model" || opt.Category == "model") && opt.CurrentValue != "" {
			if currentModelID == "" {
				currentModelID = opt.CurrentValue
			}
			if b.modelLabel == "" {
				b.modelLabel = opt.label(opt.CurrentValue)
			}
		}
	}
	sid := b.sessionID
	b.stateMu.Unlock()

	// Apply model before effort: a model change can replace the effort options.
	// Retain best-effort configuration for agents that use launch-time settings
	// or do not implement either config method.
	if ms, ok := b.provider.(acpModelSetter); ok {
		if want := strings.TrimSpace(ms.RequestedModel(b.cfg)); want != "" {
			modelOpt := acpConfigOption{ID: "model", CurrentValue: currentModelID}
			for _, opt := range res.ConfigOptions {
				if opt.isModel() {
					modelOpt = opt
					if modelOpt.CurrentValue == "" {
						modelOpt.CurrentValue = currentModelID
					}
					break
				}
			}
			value := resolveACPConfigValue(want, modelOpt)
			if value != modelOpt.CurrentValue {
				updated, err := b.setACPConfig(ctx, sid, modelOpt.ID, value)
				if err != nil {
					b.warnConfigSetError(modelOpt.ID, want, err)
				} else {
					label := modelOpt.label(value)
					if res.Models != nil {
						for _, m := range res.Models.AvailableModels {
							if m.ModelID == value && m.Name != "" {
								label = m.Name
								break
							}
						}
					}
					if len(updated) > 0 {
						res.ConfigOptions = updated
						for _, opt := range updated {
							if opt.isModel() && opt.CurrentValue != "" {
								label = opt.label(opt.CurrentValue)
							}
						}
					}
					b.stateMu.Lock()
					b.modelLabel = label
					b.stateMu.Unlock()
				}
			}
		}
	}
	if b.provider.SupportsEffort() {
		want := ""
		if es, ok := b.provider.(acpEffortSetter); ok {
			want = strings.TrimSpace(es.RequestedEffort(b.cfg))
		}
		// Use the effort option returned by the model setter, if any. Do not
		// guess a config ID when the agent has not advertised an effort option.
		for _, effortOpt := range res.ConfigOptions {
			if !effortOpt.isEffort() {
				continue
			}
			if value := resolveACPConfigValue(want, effortOpt); want != "" && value != effortOpt.CurrentValue {
				updated, err := b.setACPConfig(ctx, sid, effortOpt.ID, value)
				if err != nil {
					b.warnConfigSetError(effortOpt.ID, want, err)
				} else {
					effortOpt.CurrentValue = value
					for _, opt := range updated {
						if opt.isEffort() {
							effortOpt = opt
							break
						}
					}
				}
			}
			b.stateMu.Lock()
			b.effortLabel = effortOpt.CurrentValue
			b.stateMu.Unlock()
			break
		}
	}
	return nil
}

func (b *acpBridge) printBanner() {
	b.stateMu.Lock()
	sid, model, effort := b.sessionID, b.modelLabel, b.effortLabel
	b.stateMu.Unlock()
	if model == "" {
		model = b.provider.DefaultBannerModel(b.cfg)
	}
	if b.provider.SupportsEffort() {
		if effort == "" {
			effort = b.provider.DefaultBannerEffort(b.cfg)
		}
	} else {
		effort = ""
	}
	mode := "default"
	if b.cfg.Bypass {
		mode = "bypass"
	} else if b.cfg.PermissionMode != "" {
		mode = b.cfg.PermissionMode
	}
	shortID := sid
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	action := "ready"
	if b.cfg.Resume != "" {
		action = "resumed"
	}
	if effort != "" {
		b.printf("\x1b[1m%s\x1b[0m \x1b[2m(%s · %s · %s · %s · %s)\x1b[0m\n❯ ", b.provider.DisplayName(), model, effort, mode, action, shortID)
	} else {
		b.printf("\x1b[1m%s\x1b[0m \x1b[2m(%s · %s · %s · %s)\x1b[0m\n❯ ", b.provider.DisplayName(), model, mode, action, shortID)
	}
}

const defaultACPCancelNotifyTimeout = 500 * time.Millisecond

func (b *acpBridge) cancelNotifyTimeoutOrDefault() time.Duration {
	if b.cancelNotifyTimeout > 0 {
		return b.cancelNotifyTimeout
	}
	return defaultACPCancelNotifyTimeout
}

func (b *acpBridge) childExited() bool {
	if b.childDone == nil {
		return false
	}
	select {
	case <-b.childDone:
		return true
	default:
		return false
	}
}

// sendCancelBounded writes a standard ACP v1 session/cancel notification to
// acpIn without waiting for any JSON-RPC response. Running the write on a
// bounded goroutine prevents a wedged child pipe from stalling promptLoop,
// inputLoop, or cleanup while preserving strict wire ordering before any
// queued next prompt. Before writing under writeMu, the pre-write guard checks
// !aborted and (when clearTurnSeq > 0) turnSeq == clearTurnSeq &&
// unsettledTurnSeq == clearTurnSeq (lock order: writeMu -> stateMu) so an
// abandoned timed-out cancel goroutine can never cancel a newer turn.
// Returns skipClose=true when the write failed or timed out so cleanup() skips
// session/close and falls straight through to EOF->SIGTERM->SIGKILL.
func (b *acpBridge) sendCancelBounded(sid string, clearTurnSeq int64, closePipeOnTimeout bool) bool {
	if sid == "" || b.acpIn == nil || b.childExited() {
		return sid != ""
	}
	timeout := b.cancelNotifyTimeoutOrDefault()
	var aborted atomic.Bool
	resCh := make(chan error, 1)
	sent := make(chan struct{})
	b.requestWG.Add(1)
	go func() {
		defer close(sent)
		defer b.requestWG.Done()
		var clearOnWrote func()
		if clearTurnSeq > 0 {
			clearOnWrote = func() {
				b.stateMu.Lock()
				if b.unsettledTurnSeq == clearTurnSeq {
					b.unsettledSessionID = ""
					b.unsettledTurnSeq = 0
				}
				b.stateMu.Unlock()
			}
		}
		_, err := b.sendJSONWithGuard(map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/cancel",
			"params":  map[string]any{"sessionId": sid},
		}, timeout, func() bool {
			if aborted.Load() {
				return false
			}
			if clearTurnSeq > 0 {
				b.stateMu.Lock()
				ok := b.turnSeq == clearTurnSeq && b.unsettledTurnSeq == clearTurnSeq
				b.stateMu.Unlock()
				if !ok {
					return false
				}
			}
			return true
		}, clearOnWrote)
		resCh <- err
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-sent:
		return <-resCh != nil
	case <-timer.C:
		aborted.Store(true)
		if closePipeOnTimeout {
			// Closing the pipe releases a blocked write if the child stopped
			// reading stdin; stopBridgeChildProcess then escalates EOF->SIGTERM->SIGKILL.
			_ = b.acpIn.Close()
			<-sent
		}
		return true
	}
}

// cancelUnsettledForCleanup sends a bounded best-effort ACP v1 session/cancel
// notification before teardown when the last prompt did not finish with a
// normal stopReason. Returns true when the write failed or timed out so
// cleanup() skips session/close and escalates directly to EOF->SIGTERM->SIGKILL.
func (b *acpBridge) cancelUnsettledForCleanup(timedOut bool) bool {
	b.stateMu.Lock()
	sid := b.unsettledSessionID
	b.unsettledSessionID = ""
	b.unsettledTurnSeq = 0
	b.stateMu.Unlock()
	if timedOut || sid == "" {
		return false
	}
	return b.sendCancelBounded(sid, 0, true)
}

func (b *acpBridge) cleanup() {
	b.cancelWD.disarm()
	if b.cmd != nil {
		timedOut := b.cancelWD.expired()
		skipClose := b.cancelUnsettledForCleanup(timedOut)
		if !skipClose && !timedOut && b.sessionOpened && b.caps.SessionCapabilities.Close != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			closed := make(chan struct{})
			go func() {
				defer close(closed)
				_, _ = b.callACP(ctx, "session/close", map[string]any{"sessionId": b.sessionID})
			}()
			select {
			case <-closed:
			case <-ctx.Done():
				// Closing the pipe also releases a blocked write if the
				// server has stopped reading (or another RPC holds writeMu).
				_ = b.acpIn.Close()
				<-closed
			}
			cancel()
		}
		stopBridgeChildProcess(b.cmd, b.acpIn, b.acpOut, b.acpErr, b.childDone, timedOut)
	}
	b.loopWG.Wait()
	b.requestWG.Wait()
	b.reportRelease()
	removeACPPaneMeta(b.transcriptDir, b.paneID, os.Getpid())
	b.stateMu.Lock()
	if b.logFile != nil {
		_ = b.logFile.Close()
		b.logFile = nil
	}
	b.stateMu.Unlock()
}
