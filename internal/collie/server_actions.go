package collie

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ---------------------------------------------------------------- actions

// verifyPaneApprovalBinding validates optional session_id and dialog_id fields
// submitted with interactive ask-before-tool pane actions, enforcing current
// session alignment, live dialog match, and atomic single-use replay protection.
func (s *Server) verifyPaneApprovalBinding(ctx context.Context, paneID, wantSession, wantDialog string) (func(), error) {
	wantSession = strings.TrimSpace(wantSession)
	wantDialog = strings.TrimSpace(wantDialog)
	if wantSession == "" && wantDialog == "" {
		return nil, nil
	}
	liveSession := s.paneCurrentSessionID(ctx, paneID)
	if wantSession != "" && wantSession != liveSession {
		return nil, &ApprovalError{
			Code:    "session_mismatch",
			Status:  http.StatusConflict,
			Message: "pane session changed; refusing cross-session interactive approval",
		}
	}
	if wantDialog == "" {
		return nil, nil
	}
	rr, err := s.herdr.Read(ctx, paneID, "detection", "text", 0)
	if err != nil {
		return nil, err
	}
	if !screenAsks(rr.Text) {
		return nil, &ApprovalError{
			Code:    "dialog_mismatch",
			Status:  http.StatusConflict,
			Message: "pane is no longer showing an interactive approval dialog",
		}
	}
	liveDialog := approvalDialogID(paneID, liveSession, parseApproval(rr.Text))
	if liveDialog != wantDialog {
		return nil, &ApprovalError{
			Code:    "dialog_mismatch",
			Status:  http.StatusConflict,
			Message: "interactive approval dialog changed; refusing stale approval",
		}
	}
	if s.sup != nil {
		return s.sup.reserveAnsweredDialog(paneID, wantDialog)
	}
	return nil, nil
}

func (s *Server) sendText(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text      string `json:"text"`
		Enter     bool   `json:"enter"`
		SessionID string `json:"session_id,omitempty"`
		DialogID  string `json:"dialog_id,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	id := r.PathValue("id")
	ctx := r.Context()
	rollback, bindErr := s.verifyPaneApprovalBinding(ctx, id, body.SessionID, body.DialogID)
	if bindErr != nil {
		if approvalErrCode(bindErr) != "" {
			writeApprovalError(w, bindErr)
		} else {
			fail(w, bindErr)
		}
		return
	}
	if body.Text != "" {
		if err := s.herdr.Call(ctx, "pane.send_text", map[string]any{"pane_id": id, "text": body.Text}, nil); err != nil {
			if rollback != nil {
				rollback()
			}
			fail(w, err)
			return
		}
	}
	if body.Enter {
		if err := s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": id, "keys": []string{"enter"}}, nil); err != nil {
			if rollback != nil {
				rollback()
			}
			fail(w, err)
			return
		}
	}
	if s.sup != nil {
		s.sup.touchPaneActivity(id)
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) sendKeys(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Keys      []string `json:"keys"`
		SessionID string   `json:"session_id,omitempty"`
		DialogID  string   `json:"dialog_id,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.Keys) == 0 || len(body.Keys) > 64 {
		writeJSON(w, 400, map[string]any{"error": "keys required"})
		return
	}
	id := r.PathValue("id")
	rollback, bindErr := s.verifyPaneApprovalBinding(r.Context(), id, body.SessionID, body.DialogID)
	if bindErr != nil {
		if approvalErrCode(bindErr) != "" {
			writeApprovalError(w, bindErr)
		} else {
			fail(w, bindErr)
		}
		return
	}
	if err := s.herdr.Call(r.Context(), "pane.send_keys", map[string]any{"pane_id": id, "keys": body.Keys}, nil); err != nil {
		if rollback != nil {
			rollback()
		}
		fail(w, err)
		return
	}
	if s.sup != nil {
		s.sup.touchPaneActivity(id)
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) promptAgent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Text string `json:"text"`
	}
	if !decode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, 400, map[string]any{"error": "empty prompt"})
		return
	}
	target := r.PathValue("target")
	if err := s.herdr.Prompt(r.Context(), target, body.Text); err != nil {
		var he *HerdrError
		if s.sup != nil && errors.As(err, &he) && (isAgentBlockedWorkingErr(he) || he.Code == "agent_not_ready") {
			if pane, stale := s.sup.workerStalePane(target); stale && pane != "" {
				err = s.herdr.PromptPaneDirect(r.Context(), pane, body.Text)
			}
		}
		if err != nil {
			fail(w, err)
			return
		}
	}
	if s.sup != nil {
		s.sup.touchPaneActivity(target)
		s.sup.noteWorkerPrompted(target)
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// launchAgent opens a fresh herdr workspace in cwd and starts an agent in its
// shell pane, optionally handing it a first task.
func (s *Server) launchAgent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind   string   `json:"kind"`
		Name   string   `json:"name"`
		Cwd    string   `json:"cwd"`
		Prompt string   `json:"prompt"`
		Label  string   `json:"label"`
		Args   []string `json:"args"`
		Model  string   `json:"model"`  // "" = the agent's own default
		Effort string   `json:"effort"` // likewise
		Bypass bool     `json:"bypass"` // default false for legacy nodes / manual Web launches
	}
	if !decode(w, r, &body) {
		return
	}
	if !modelNameRe.MatchString(body.Model) || !modelNameRe.MatchString(body.Effort) {
		writeJSON(w, 400, map[string]any{"error": "invalid model or effort"})
		return
	}
	if body.Kind == "shell" {
		s.openShell(w, r, body.Cwd, body.Label)
		return
	}
	kind, plugin, ok := s.canonicalAgentKind(body.Kind)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "unsupported agent kind"})
		return
	}
	if body.Name == "" {
		body.Name = s.freeName(r.Context(), kind)
	}
	if !nameRe.MatchString(body.Name) || (body.Name == routerName && !s.node) {
		writeJSON(w, 400, map[string]any{"error": "name must be lowercase letters, digits, - or _ (max 64), starting with a letter; 'collie' is reserved"})
		return
	}
	cwd := s.expand(body.Cwd)
	if !isDir(cwd) {
		writeJSON(w, 400, map[string]any{"error": "directory not found: " + cwd})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	label := body.Label
	if label == "" {
		label = body.Name
	}
	var effort string
	var mArgs []string
	var paneID, wsID string
	var err error
	initialPrompt := strings.TrimSpace(body.Prompt)
	var engDefaults map[string]string
	if s.sup != nil {
		s.sup.mu.Lock()
		if s.sup.st != nil {
			engDefaults = cloneStringMap(s.sup.st.Settings.EngineDefaultEfforts)
		}
		s.sup.mu.Unlock()
	}
	if plugin != nil {
		if strings.TrimSpace(body.Model) == "" && !contains(body.Args, "--resume") {
			body.Model = s.pluginDefaultModel(ctx, plugin)
		}
		effort = resolveEffortWithCapabilities(kind, body.Model, body.Effort, plugin, cachedPluginModelInfo(plugin), engDefaults)
		if !(plugin.Protocol == "acp" && body.Model == "" && body.Effort == "" && effort == "" && contains(body.Args, "--resume")) {
			mArgs = modelArgsForPluginResolved(plugin, body.Model, effort)
		}
		mArgs = withBypassPlugin(mArgs, plugin, !body.Bypass)
		args := append(slices.Clone(body.Args), mArgs...)
		if plugin.Protocol == "tui" {
			if err = s.agentMissing("", kind); err == nil {
				ov := applyTUIPluginEnvResolved(plugin.toLaunchOverride(), plugin, body.Model, effort, body.Bypass)
				paneID, wsID, err = s.startCustomCommandAgentWithPrompt(ctx, "", kind, ov, body.Name, cwd, label, args, initialPrompt)
			}
		} else {
			paneID, wsID, err = s.startAgentWithPrompt(ctx, "", kind, body.Name, cwd, label, args, initialPrompt)
		}
	} else {
		var cachedInfo *ModelInfo
		if s.sup != nil {
			_, cachedInfo = s.sup.cachedModelInfoForKind(body.Kind)
		}
		effort = resolveEffortWithCapabilities(body.Kind, body.Model, body.Effort, nil, cachedInfo, engDefaults)
		if !(isBridgeKind(kind) && body.Model == "" && body.Effort == "" && effort == "" && contains(body.Args, "--resume")) {
			mArgs = modelArgsResolved(body.Kind, body.Model, effort)
		}
		args := append(mArgs, body.Args...)
		paneID, wsID, err = s.startAgentWithPrompt(ctx, "", kind, body.Name, cwd, label, args, initialPrompt)
	}
	if paneID != "" {
		s.herdr.RememberRun(paneID, body.Model, effort)
	}
	if err != nil {
		var he *HerdrError
		if errors.As(err, &he) && he.Code == "agent_not_ready" {
			writeJSON(w, 202, map[string]any{"pane_id": paneID, "workspace_id": wsID, "warning": "agent 启动时停在了一个对话框上，请在页面里处理"})
			return
		}
		writeJSON(w, 502, map[string]any{"error": err.Error(), "pane_id": paneID, "workspace_id": wsID})
		return
	}
	if p := strings.TrimSpace(body.Prompt); p != "" {
		// A fresh agent takes a few seconds before it takes input.
		var err error
		for wait := time.Now().Add(20 * time.Second); ; {
			err = s.herdr.Prompt(ctx, paneID, p)
			var he *HerdrError
			if err == nil || !errors.As(err, &he) || (he.Code != "agent_not_ready" && he.Code != "agent_not_found") || time.Now().After(wait) || ctx.Err() != nil {
				break
			}
			time.Sleep(1500 * time.Millisecond)
		}
		if err != nil {
			writeJSON(w, 202, map[string]any{"pane_id": paneID, "workspace_id": wsID, "warning": "已启动，但第一个任务发送失败：" + err.Error()})
			return
		}
	}
	writeJSON(w, 200, map[string]any{"pane_id": paneID, "workspace_id": wsID})
}

// openShell opens a plain terminal: a herdr workspace in cwd, no agent.
func (s *Server) openShell(w http.ResponseWriter, r *http.Request, dir, label string) {
	cwd := s.expand(dir)
	if !isDir(cwd) {
		writeJSON(w, 400, map[string]any{"error": "directory not found: " + cwd})
		return
	}
	if label == "" {
		label = filepath.Base(cwd)
		if cwd == s.home {
			label = "~"
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	wsID, paneID, err := s.herdr.CreateWorkspace(ctx, "", cwd, label)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"pane_id": paneID, "workspace_id": wsID})
}

func (s *Server) closeWorkspace(w http.ResponseWriter, r *http.Request) {
	if err := s.herdr.Call(r.Context(), "workspace.close", map[string]any{"workspace_id": r.PathValue("id")}, nil); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
