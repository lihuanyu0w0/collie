package collie

import (
	"bufio"
	"context"
	crand "crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// herdr-core backend adapter.
//
// Collie was written against herdr 0.9.x (workspace.*/pane.*/agent.* RPC).
// herdr-core 0.1.x speaks a smaller JSON-RPC surface built around terminals,
// machines and free-form labels. This file translates the subset Collie uses
// onto that surface and reshapes the results into the legacy envelopes the rest
// of the hub already decodes. It is deliberately local-hub only: collie's
// yamux fleet nodes still speak the legacy protocol and are routed separately.

const (
	coreSocketRelDir = ".local/state/herdr-core/default"
	coreSocketFile   = "default.sock"

	coreLabelSpace   = "herdr.space"
	coreLabelTab     = "herdr.tab"
	coreLabelManaged = "collie.managed"
	coreLabelName    = "collie.agent-name"
	coreLabelTitle   = "collie.label"
)

// coreBackendCache remembers the detected generation per socket. A process
// restart is the supported way to switch a socket between generations.
var coreBackendCache sync.Map // socket -> bool

// pendingEnter absorbs the single Enter that the legacy HTTP layer sends right
// after pane.send_text (core's terminal.send already submits). It is one-shot,
// keyed by both the raw target and the resolved terminal address.
var pendingEnter sync.Map // key -> time.Time

const textSendEnterGrace = 3 * time.Second

func armEnterAbsorb(keys ...string) {
	now := time.Now()
	for _, k := range keys {
		if k != "" {
			pendingEnter.Store(k, now)
		}
	}
}

func consumeEnterAbsorb(keys ...string) bool {
	for _, k := range keys {
		if k == "" {
			continue
		}
		if v, ok := pendingEnter.LoadAndDelete(k); ok {
			if ts, ok := v.(time.Time); ok && time.Since(ts) < textSendEnterGrace {
				return true
			}
		}
	}
	return false
}

// readRevisions keeps a monotonic revision per terminal: it increments only
// when the rendered text changes, so Collie's revision comparisons do not see
// a random hash going backwards.
var (
	readRevMu     sync.Mutex
	readRevisions = map[string]readRevState{}
)

type readRevState struct {
	hash uint64
	rev  uint64
}

func readRevision(addr, text string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(text))
	hash := h.Sum64()
	readRevMu.Lock()
	defer readRevMu.Unlock()
	st := readRevisions[addr]
	if st.rev == 0 {
		st.rev = 1
		st.hash = hash
	} else if st.hash != hash {
		st.rev++
		st.hash = hash
	}
	readRevisions[addr] = st
	return st.rev
}

func coreDefaultSocketPath(userHome string) string {
	if strings.TrimSpace(userHome) == "" {
		userHome, _ = os.UserHomeDir()
	}
	if userHome == "" {
		return ""
	}
	return filepath.Join(userHome, coreSocketRelDir, coreSocketFile)
}

// defaultHerdrSocketPath prefers a live herdr-core socket when the operator has
// not explicitly selected HERDR_SOCKET_PATH (callers apply envOr first). It
// falls back to the legacy path so old installations keep working.
func defaultHerdrSocketPath(userHome string) string {
	core := coreDefaultSocketPath(userHome)
	if core != "" {
		if fi, err := os.Stat(core); err == nil && !fi.IsDir() {
			return core
		}
	}
	if userHome == "" {
		userHome, _ = os.UserHomeDir()
	}
	return filepath.Join(userHome, ".config", "herdr", "herdr.sock")
}

// isCoreSocketPath reports whether socket points at the standard core socket.
func isCoreSocketPath(socket string) bool {
	core := coreDefaultSocketPath("")
	if core == "" || socket == "" {
		return false
	}
	return filepath.Clean(socket) == filepath.Clean(core) ||
		strings.Contains(filepath.Clean(socket), filepath.Join("herdr-core", "default"))
}

type coreProbeState int

const (
	coreProbeUnknown coreProbeState = iota
	coreProbeLegacy
	coreProbeYes
)

// probeCore asks hello and distinguishes core from a legacy server or an
// unreachable/unknown endpoint. A timeout must not be cached as "legacy".
func probeCore(ctx context.Context, socket string) (string, coreProbeState) {
	d := net.Dialer{Timeout: 2 * time.Second}
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return "", coreProbeUnknown
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	}
	req, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": "co-core-probe", "method": "hello",
	})
	if _, err := conn.Write(append(req, '\n')); err != nil {
		return "", coreProbeUnknown
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return "", coreProbeUnknown
	}
	var env struct {
		Result json.RawMessage `json:"result"`
		Error  *HerdrError     `json:"error"`
	}
	if json.Unmarshal(line, &env) != nil {
		return "", coreProbeUnknown
	}
	if env.Error != nil {
		// A JSON-RPC error response means a non-core server answered.
		return "", coreProbeLegacy
	}
	var hello struct {
		Generation *int   `json:"generation"`
		Version    string `json:"version"`
	}
	if len(env.Result) > 0 && json.Unmarshal(env.Result, &hello) == nil {
		if hello.Generation != nil || strings.HasPrefix(hello.Version, "0.1.") {
			return hello.Version, coreProbeYes
		}
	}
	return "", coreProbeLegacy
}

// coreServerVersion returns the core version when the socket is herdr-core.
func coreServerVersion(ctx context.Context, socket string) (string, bool) {
	version, state := probeCore(ctx, socket)
	return version, state == coreProbeYes
}

func (h *herdrConn) isCoreBackend(ctx context.Context) bool {
	if h == nil || h.socket == "" {
		return false
	}
	if v, ok := coreBackendCache.Load(h.socket); ok {
		return v.(bool)
	}
	_, state := probeCore(ctx, h.socket)
	switch state {
	case coreProbeYes:
		coreBackendCache.Store(h.socket, true)
		return true
	case coreProbeLegacy:
		coreBackendCache.Store(h.socket, false)
		return false
	default:
		// Transient timeout/parse failure: do not poison the cache.
		return false
	}
}

// ---- core JSON-RPC transport ----

type coreRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Kind string `json:"kind"`
	} `json:"data"`
}

func (h *herdrConn) coreCall(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	conn, err := h.dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	} else {
		conn.SetDeadline(time.Now().Add(30 * time.Second))
	}
	id := "co-core-" + strconv.FormatUint(h.seq.Add(1), 10)
	req := map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method,
	}
	if params != nil {
		req["params"] = params
	}
	raw, _ := json.Marshal(req)
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return nil, err
	}
	r := bufio.NewReaderSize(conn, 512*1024)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("herdr-core %s: connection closed", method)
			}
			return nil, fmt.Errorf("herdr-core %s: %w", method, err)
		}
		var env struct {
			ID     string          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *coreRPCError   `json:"error"`
		}
		if json.Unmarshal(line, &env) != nil || env.ID != id {
			continue
		}
		if env.Error != nil {
			return nil, coreErrorToHerdr(method, env.Error)
		}
		return env.Result, nil
	}
}

func coreErrorToHerdr(method string, e *coreRPCError) error {
	code := e.Data.Kind
	if code == "" {
		switch e.Code {
		case -32601:
			code = "unknown_method"
		case -32602:
			code = "invalid_params"
		default:
			code = "core_error"
		}
	}
	// Collie branches on a few legacy code substrings. Keep not_found visible.
	switch code {
	case "not_found", "machine_unknown":
		if strings.Contains(method, "agent") {
			code = "agent_not_found"
		} else {
			code = "not_found"
		}
	case "blocked":
		code = "agent_blocked"
	case "name_taken":
		code = "agent_name_taken"
	}
	return &HerdrError{Code: code, Message: e.Message}
}

// ---- core data shapes (only fields Collie reads) ----

type coreTerminal struct {
	Address   string             `json:"address"`
	State     string             `json:"state"`
	Title     string             `json:"title"`
	Cwd       string             `json:"cwd"`
	PID       int                `json:"pid"`
	Cols      int                `json:"cols"`
	Rows      int                `json:"rows"`
	Labels    map[string]string  `json:"labels"`
	Turn      uint64             `json:"turn"`
	StatusMS  uint64             `json:"status_ms"`
	Status    *coreStatus        `json:"status"`
	Foreground *coreForeground   `json:"foreground"`
}

type coreStatus struct {
	State string `json:"state"`
	App   string `json:"app"`
	Title string `json:"title"`
}

type coreForeground struct {
	PID  int      `json:"pid"`
	Name string   `json:"name"`
	Argv []string `json:"argv"`
	Cwd  string   `json:"cwd"`
}

type coreListResult struct {
	Terminals []coreTerminal `json:"terminals"`
}

type coreReadResult struct {
	Text      string `json:"text"`
	How       string `json:"how"`
	Complete  bool   `json:"complete"`
	Why       string `json:"why"`
}

// coreFetcher provides the terminal snapshot for one legacy request.
func (h *herdrConn) coreTerminals(ctx context.Context) ([]coreTerminal, error) {
	raw, err := h.coreCall(ctx, "terminal.list", map[string]any{"all": true})
	if err != nil {
		return nil, err
	}
	var res coreListResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Terminals, nil
}

// localCoreTerminals drops addresses owned by connected remote machines
// ("machine/tN"); collie's yamux fleet owns remote routing separately.
func localCoreTerminals(all []coreTerminal) []coreTerminal {
	out := make([]coreTerminal, 0, len(all))
	for _, t := range all {
		if !strings.Contains(t.Address, "/") {
			out = append(out, t)
		}
	}
	return out
}

func coreLabel(t coreTerminal, key string) string {
	if t.Labels == nil {
		return ""
	}
	return t.Labels[key]
}

func coreSpaceID(t coreTerminal) string {
	if id := coreLabel(t, coreLabelSpace); id != "" {
		return id
	}
	return "sp-synthetic-" + shortHash(t.Address)
}

func coreTabID(t coreTerminal) string {
	if id := coreLabel(t, coreLabelTab); id != "" {
		return id
	}
	return "tb-synthetic-" + shortHash(coreSpaceID(t))
}

func shortHash(s string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return fmt.Sprintf("%08x", h.Sum32())
}

var sessionIDRe = regexp.MustCompile(`--session-id(?:=|\s+)([0-9a-fA-F-]{8,})`)

func coreSessionID(t coreTerminal) (kind, value string) {
	argv := ""
	if t.Foreground != nil {
		argv = strings.Join(t.Foreground.Argv, " ")
	}
	if m := sessionIDRe.FindStringSubmatch(argv); len(m) == 2 {
		return "id", m[1]
	}
	return "", ""
}

func coreAgentKind(t coreTerminal) string {
	app := ""
	if t.Status != nil && t.Status.App != "" {
		app = strings.ToLower(t.Status.App)
	}
	cmd := ""
	if t.Foreground != nil && len(t.Foreground.Argv) > 0 {
		cmd = strings.ToLower(filepath.Base(t.Foreground.Argv[0]))
	}
	for _, candidate := range []string{app, cmd} {
		switch {
		case strings.Contains(candidate, "claude"):
			return "claude"
		case strings.Contains(candidate, "codex"):
			return "codex"
		case strings.Contains(candidate, "agy"), strings.Contains(candidate, "antigravity"):
			return "agy"
		case strings.Contains(candidate, "cursor"):
			return "cursor"
		case strings.Contains(candidate, "doubao"):
			return "doubao"
		case candidate == "pi" || strings.HasPrefix(candidate, "pi-"):
			return "pi"
		case strings.Contains(candidate, "omp"):
			return "omp"
		}
	}
	return ""
}

func coreAgentState(t coreTerminal) string {
	if t.Status == nil || t.Status.State == "" {
		return ""
	}
	switch t.Status.State {
	case "idle":
		return "idle"
	case "working":
		return "working"
	case "done":
		return "done"
	case "blocked":
		return "blocked"
	case "error":
		return "blocked"
	default:
		return "unknown"
	}
}

func coreRevision(t coreTerminal) uint64 {
	if t.StatusMS > 0 {
		return t.StatusMS
	}
	return t.Turn
}

func coreTitle(t coreTerminal) string {
	if t.Title != "" {
		return t.Title
	}
	if w := coreLabel(t, "where"); w != "" {
		return w
	}
	return t.Address
}

// ---- shaping into legacy collie structs ----

func coreWorkspace(t coreTerminal, number int) Workspace {
	label := coreLabel(t, coreLabelName)
	if label == "" {
		label = coreLabel(t, coreLabelTitle)
	}
	if label == "" {
		label = coreLabel(t, "where")
	}
	if label == "" {
		label = coreSpaceID(t)
	}
	return Workspace{
		ID:     coreSpaceID(t),
		Label:  label,
		Number: number,
	}
}

func corePane(t coreTerminal) Pane {
	kind := coreAgentKind(t)
	var agent *string
	if kind != "" {
		agent = &kind
	}
	cwd := t.Cwd
	var fgCwd *string
	if t.Foreground != nil && t.Foreground.Cwd != "" {
		fg := t.Foreground.Cwd
		fgCwd = &fg
	}
	title := coreTitle(t)
	return Pane{
		ID:            t.Address,
		WorkspaceID:   coreSpaceID(t),
		TabID:         coreTabID(t),
		Agent:         agent,
		DisplayAgent:  agent,
		AgentStatus:   coreAgentState(t),
		Cwd:           &cwd,
		ForegroundCwd: fgCwd,
		Title:         &title,
		Revision:      coreRevision(t),
	}
}

func coreAgent(t coreTerminal) Agent {
	kind := coreAgentKind(t)
	agent := kind
	name := coreLabel(t, coreLabelName)
	if name == "" && t.Status != nil && t.Status.App != "" {
		name = t.Status.App
	}
	if name == "" && t.Foreground != nil && len(t.Foreground.Argv) > 0 {
		name = filepath.Base(t.Foreground.Argv[0])
	}
	var namePtr *string
	if name != "" {
		n := name
		namePtr = &n
	}
	cwd := t.Cwd
	var cwdPtr *string
	if cwd != "" {
		cwdPtr = &cwd
	}
	ready := false
	pending := false
	state := coreAgentState(t)
	managed := coreLabel(t, coreLabelManaged) == "1"
	if t.Status != nil {
		switch t.Status.State {
		case "idle", "done":
			ready = true
		}
	} else if managed {
		pending = true
	}
	var session *struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	}
	if k, v := coreSessionID(t); v != "" {
		session = &struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
		}{Kind: k, Value: v}
	}
	return Agent{
		Name:          namePtr,
		PaneID:        t.Address,
		WorkspaceID:   coreSpaceID(t),
		Agent:         &agent,
		DisplayAgent:  &agent,
		AgentStatus:   state,
		Cwd:           cwdPtr,
		Ready:         ready,
		LaunchPending: pending,
		TerminalTitle: coreTitle(t),
		Session:       session,
	}
}

// coreIsAgent decides whether a terminal should appear in agent.list. Core
// auto-detects via OSC 7501; collie-managed terminals are included while they
// are still launching. Plain user shells without any agent are not agents.
func coreIsAgent(t coreTerminal) bool {
	if coreAgentKind(t) != "" {
		return true
	}
	return coreLabel(t, coreLabelManaged) == "1"
}

// groupWorkspaces dedupes terminals by space id preserving first-seen order.
func groupWorkspaces(ts []coreTerminal) []Workspace {
	seen := map[string]bool{}
	out := []Workspace{}
	n := 0
	for _, t := range ts {
		id := coreSpaceID(t)
		if seen[id] {
			continue
		}
		seen[id] = true
		n++
		out = append(out, coreWorkspace(t, n))
	}
	return out
}

func findTerminal(ts []coreTerminal, target string) (coreTerminal, bool) {
	for _, t := range ts {
		if t.Address == target {
			return t, true
		}
		if n := coreLabel(t, coreLabelName); n != "" && n == target {
			return t, true
		}
		if t.Status != nil && t.Status.App == target {
			return t, true
		}
	}
	return coreTerminal{}, false
}

// ---- method translation ----

func (h *herdrConn) callCoreTranslated(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	// Read-heavy methods share one terminal snapshot per call.
	switch method {
	case "workspace.list":
		ts, err := h.coreTerminals(ctx)
		if err != nil {
			return nil, err
		}
		ws := groupWorkspaces(localCoreTerminals(ts))
		return json.Marshal(map[string]any{"workspaces": ws})

	case "pane.list":
		ts, err := h.coreTerminals(ctx)
		if err != nil {
			return nil, err
		}
		all := localCoreTerminals(ts)
		panes := make([]Pane, 0, len(all))
		for _, t := range all {
			panes = append(panes, corePane(t))
		}
		return json.Marshal(map[string]any{"panes": panes})

	case "agent.list":
		ts, err := h.coreTerminals(ctx)
		if err != nil {
			return nil, err
		}
		all := localCoreTerminals(ts)
		agents := make([]Agent, 0, len(all))
		for _, t := range all {
			if coreIsAgent(t) {
				agents = append(agents, coreAgent(t))
			}
		}
		return json.Marshal(map[string]any{"agents": agents})

	case "pane.get", "agent.get", "pane.layout", "pane.process_info":
		paneID, _ := params["pane_id"].(string)
		if paneID == "" {
			paneID, _ = params["target"].(string)
		}
		ts, err := h.coreTerminals(ctx)
		if err != nil {
			return nil, err
		}
		t, ok := findTerminal(ts, paneID)
		if !ok {
			return nil, &HerdrError{Code: "not_found", Message: "terminal not found: " + paneID}
		}
		switch method {
		case "pane.get":
			return json.Marshal(map[string]any{"pane": corePane(t)})
		case "agent.get":
			return json.Marshal(map[string]any{"agent": coreAgent(t)})
		case "pane.layout":
			return json.Marshal(map[string]any{
				"layout": map[string]any{
					"panes": []map[string]any{{
						"pane_id": t.Address,
						"rect":    map[string]int{"width": t.Cols, "height": t.Rows},
					}},
				},
			})
		case "pane.process_info":
			info := map[string]any{
				"pane_id":    t.Address,
				"shell_pid":  t.PID,
			}
			procs := []map[string]any{}
			if t.Foreground != nil {
				procs = append(procs, map[string]any{
					"pid": t.Foreground.PID, "name": t.Foreground.Name,
					"argv": t.Foreground.Argv, "cwd": t.Foreground.Cwd,
				})
			}
			info["foreground_processes"] = procs
			return json.Marshal(map[string]any{"process_info": info})
		}
		return nil, &HerdrError{Code: "unsupported_method", Message: "unmapped read method " + method}

	case "pane.read":
		paneID, _ := params["pane_id"].(string)
		lines := 0
		if v, ok := params["lines"].(float64); ok {
			lines = int(v)
		}
		res, err := h.coreCall(ctx, "terminal.read", map[string]any{
			"terminal": paneID,
			"lines":    lines,
		})
		if err != nil {
			return nil, err
		}
		var read coreReadResult
		if err := json.Unmarshal(res, &read); err != nil {
			return nil, err
		}
		rev := readRevision(paneID, read.Text)
		return json.Marshal(map[string]any{
			"read": map[string]any{
				"text":      read.Text,
				"revision":  rev,
				"truncated": !read.Complete,
			},
		})

	case "workspace.create":
		label, _ := params["label"].(string)
		cwd, _ := params["cwd"].(string)
		env, _ := params["env"].(map[string]any)
		sp := "sp" + randomHex(16)
		tb := "tb" + randomHex(16)
		labels := map[string]string{
			coreLabelSpace: sp,
			coreLabelTab:   tb,
			coreLabelManaged: "1",
		}
		if label != "" {
			labels[coreLabelTitle] = label
		}
		coreEnv := map[string]string{}
		for k, v := range env {
			if s, ok := v.(string); ok {
				coreEnv[k] = s
			}
		}
		runParams := map[string]any{
			"labels":        labels,
			"env":           coreEnv,
			"no_parent":     true,
			"outlive_parent": true,
			"keep":          true,
		}
		if cwd != "" {
			runParams["cwd"] = cwd
		}
		res, err := h.coreCall(ctx, "terminal.run", runParams)
		if err != nil {
			return nil, err
		}
		var t coreTerminal
		if err := json.Unmarshal(res, &t); err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{
			"workspace":   map[string]any{"workspace_id": sp},
			"root_pane":   map[string]any{"pane_id": t.Address},
		})

	case "workspace.close":
		wsID, _ := params["workspace_id"].(string)
		ts, err := h.coreTerminals(ctx)
		if err != nil {
			return nil, err
		}
		// Only close local terminals Collie created for this workspace. A
		// shared GUI space may contain tabs/panes the user owns; killing by
		// space label alone would take those down too.
		for _, t := range localCoreTerminals(ts) {
			if coreSpaceID(t) != wsID || coreLabel(t, coreLabelManaged) != "1" {
				continue
			}
			if _, err := h.coreCall(ctx, "terminal.kill", map[string]any{"terminal": t.Address}); err != nil {
				// Already gone is the desired end state.
				if !isNotFoundErr(err) {
					return nil, err
				}
				continue
			}
			_, _ = h.coreCall(ctx, "terminal.rm", map[string]any{"terminal": t.Address})
		}
		return json.RawMessage(`{}`), nil

	case "pane.send_text", "agent.prompt":
		target := firstString(params, "pane_id", "target")
		text, _ := params["text"].(string)
		addr, err := h.resolveAddress(ctx, target)
		if err != nil {
			return nil, err
		}
		if _, err := h.coreCall(ctx, "terminal.send", map[string]any{
			"terminal": addr, "text": text, "force": true,
		}); err != nil {
			return nil, err
		}
		armEnterAbsorb(target, addr)
		return json.RawMessage(`{}`), nil

	case "pane.send_keys":
		paneID, _ := params["pane_id"].(string)
		keys := toStringSlice(params["keys"])
		for i, k := range keys {
			keys[i] = strings.ToLower(strings.TrimSpace(k))
		}
		// send_text already submitted via terminal.send; absorb only the
		// immediately following legacy Enter (one-shot, address-aware).
		if len(keys) == 1 && keys[0] == "enter" {
			if consumeEnterAbsorb(paneID) {
				return json.RawMessage(`{}`), nil
			}
			if addr, err := h.resolveAddress(ctx, paneID); err == nil && consumeEnterAbsorb(addr) {
				return json.RawMessage(`{}`), nil
			}
		}
		if _, err := h.coreCall(ctx, "terminal.keys", map[string]any{
			"terminal": paneID,
			"keys":     keys,
		}); err != nil {
			return nil, err
		}
		return json.RawMessage(`{}`), nil

	case "pane.send_input":
		// Core's terminal.send already pastes and submits.
		paneID, _ := params["pane_id"].(string)
		text, _ := params["text"].(string)
		if _, err := h.coreCall(ctx, "terminal.send", map[string]any{
			"terminal": paneID, "text": text, "force": true,
		}); err != nil {
			return nil, err
		}
		return json.RawMessage(`{}`), nil

	case "agent.start":
		// Collie creates a shell first and then asks herdr to launch the agent.
		// In core the agent is an ordinary foreground process; type its command
		// line into the managed shell.
		paneID, _ := params["pane_id"].(string)
		name, _ := params["name"].(string)
		kind, _ := params["kind"].(string)
		args := toStringSlice(params["args"])
		cmd := agentCommandLine(kind, name, args)
		if cmd == "" {
			return json.RawMessage(`{}`), nil
		}
		_, _ = h.coreCall(ctx, "terminal.label", map[string]any{
			"terminal": paneID,
			"labels":   map[string]string{coreLabelName: firstNonEmpty(name, kind)},
		})
		if err := h.resolveTerminalAndSend(ctx, paneID, cmd, true); err != nil {
			return nil, err
		}
		return json.RawMessage(`{}`), nil

	case "agent.rename":
		target := firstString(params, "target", "pane_id")
		name, _ := params["name"].(string)
		addr, err := h.resolveAddress(ctx, target)
		if err != nil {
			return nil, err
		}
		if _, err := h.coreCall(ctx, "terminal.label", map[string]any{
			"terminal": addr,
			"labels":   map[string]string{coreLabelName: name},
		}); err != nil {
			return nil, err
		}
		return json.RawMessage(`{}`), nil

	// Bridge state reports are pushed by pi/acp/codex helper processes. Core
	// discovers agent state itself via OSC 7501, so accept and drop them.
	case "pane.report_agent", "pane.report_agent_session", "pane.release_agent":
		return json.RawMessage(`{}`), nil

	default:
		// Unknown legacy method: try a best-effort no-op success for the
		// fire-and-forget paths, but list/control methods must be explicitly
		// mapped above.
		return nil, &HerdrError{Code: "unsupported_method", Message: "herdr-core adapter does not implement " + method}
	}
}

func (h *herdrConn) resolveAddress(ctx context.Context, target string) (string, error) {
	ts, err := h.coreTerminals(ctx)
	if err != nil {
		return "", err
	}
	if t, ok := findTerminal(ts, target); ok {
		return t.Address, nil
	}
	// Core also accepts addresses directly (machine/tN).
	if target != "" {
		return target, nil
	}
	return "", &HerdrError{Code: "agent_not_found", Message: "agent not found: " + target}
}

func (h *herdrConn) resolveTerminalAndSend(ctx context.Context, target, text string, submit bool) error {
	addr, err := h.resolveAddress(ctx, target)
	if err != nil {
		return err
	}
	params := map[string]any{"terminal": addr, "text": text, "force": true}
	if !submit {
		// No raw "type without enter" RPC; fall back to keys. Rare path.
		if _, err := h.coreCall(ctx, "terminal.keys", map[string]any{
			"terminal": addr, "keys": []string{"ctrl+c"},
		}); err != nil {
			return err
		}
		return nil
	}
	if _, err := h.coreCall(ctx, "terminal.send", params); err != nil {
		return err
	}
	return nil
}

func isNotFoundErr(err error) bool {
	var he *HerdrError
	if errors.As(err, &he) {
		return strings.Contains(he.Code, "not_found")
	}
	return false
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func toStringSlice(v any) []string {
	switch arr := v.(type) {
	case []string:
		return append([]string(nil), arr...)
	case []any:
		out := make([]string, 0, len(arr))
		for _, x := range arr {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func agentCommandLine(kind, name string, args []string) string {
	bin := firstNonEmpty(kind, name)
	if bin == "" {
		return ""
	}
	// Collie passes agent kinds (claude/codex/...); core resolves PATH.
	parts := append([]string{bin}, args...)
	return strings.Join(parts, " ")
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := crand.Read(b); err != nil {
		return strings.Repeat("0", n*2)
	}
	var sb strings.Builder
	for _, x := range b {
		sb.WriteString(fmt.Sprintf("%02x", x))
	}
	return sb.String()
}
