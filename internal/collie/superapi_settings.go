package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"reflect"
	"strings"
	"time"
)

// Hub settings and local Lark CLI readiness endpoints.

func (s *Server) superSettings(w http.ResponseWriter, r *http.Request) {
	sp := s.sup
	sp.mu.Lock()
	st := sp.settingsSnapshotLocked()
	sp.mu.Unlock()
	writeJSONETag(w, r, map[string]any{
		"settings": st,
		"hook_key": s.hookKey(), "router_dir": sp.routerDir(), "bin": sp.bin,
	})
}

// superLark says whom the hub's local lark-cli fallback would write to.
func (s *Server) superLark(w http.ResponseWriter, r *http.Request) {
	if s.sup != nil && s.sup.integrations != nil && (s.sup.integrations.IsLocalOnly() || s.sup.integrations.IsKindDisabled(feishuKind) || s.sup.integrations.IsKindDisabled("lark")) {
		writeJSON(w, 200, map[string]any{"ready": false, "who": "", "problem": "disabled by deployment policy"})
		return
	}
	_, _, who, problem := lark.get(r.URL.Query().Has("fresh"))
	writeJSON(w, 200, map[string]any{"ready": problem == "", "who": who, "problem": problem})
}

type settingsWriteMode int

const (
	patchSettings settingsWriteMode = iota
	legacyPostSettings
	legacyPatchUIPrefs
)

// settingsPatch carries typed values and their top-level field presence.
// Use the Settings JSON tags for both decoding and applying these values.
type settingsPatch struct {
	values        Settings
	fields        map[string]bool
	clearFallback bool
	resetUIPrefs  bool
	touchUIPrefs  bool
}

var settingsFieldIndexes = func() map[string]int {
	fields := map[string]int{}
	typ := reflect.TypeFor[Settings]()
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" && name != "ui_prefs_updated_at" && name != "reply_words" {
			fields[name] = i
		}
	}
	return fields
}()

func (p settingsPatch) merge(prev Settings) Settings {
	if p.resetUIPrefs {
		prev.Coat = DefaultCoatID
		prev.PhrasePack = DefaultThinkingPackID
		prev.PhraseCustom = ""
		prev.DelegateDecisionEnabled = newBool(true)
		prev.DelegateDecisionLabel = newString("")
		prev.ComposerDispatchBarEnabled = false
	}
	next := reflect.ValueOf(&prev).Elem()
	values := reflect.ValueOf(p.values)
	for name := range p.fields {
		i := settingsFieldIndexes[name]
		next.Field(i).Set(values.Field(i))
	}
	return prev
}

// PATCH accepts a JSON object of top-level Settings fields. Object and array
// values replace the named field as a unit. Use explicit empty values to clear
// fields (e.g. "" or {}); omitted fields are kept and null is rejected.
// Like POST, this route requires an owner credential or a paired browser.
func (s *Server) superPatchSettings(w http.ResponseWriter, r *http.Request) {
	s.handleSettingsPatch(w, r, patchSettings)
}

func (s *Server) superSaveSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Settings                *Settings `json:"settings"`
		ClearFallback           bool      `json:"clear_fallback"`
		AutoUpdate              *bool     `json:"auto_update"`
		DelegateDecisionEnabled *bool     `json:"delegate_decision_enabled"`
		DelegateDecisionLabel   *string   `json:"delegate_decision_label"`
	}
	if !decode(w, r, &body) {
		return
	}

	// Keep the legacy settings envelope's replacement semantics for ordinary
	// settings. Optional pointers omitted by older clients retain their values.
	patch := settingsPatch{fields: map[string]bool{}}
	if body.Settings != nil {
		patch.values = *body.Settings
		values := reflect.ValueOf(patch.values)
		for name, i := range settingsFieldIndexes {
			field := values.Field(i)
			if !isUIPrefField(name) && (field.Kind() != reflect.Pointer || !field.IsNil()) {
				patch.fields[name] = true
			}
		}
		patch.clearFallback = body.ClearFallback
	}
	if body.AutoUpdate != nil {
		patch.values.AutoUpdate = body.AutoUpdate
		patch.fields["auto_update"] = true
	}
	if body.DelegateDecisionEnabled != nil {
		patch.values.DelegateDecisionEnabled = body.DelegateDecisionEnabled
	}
	if body.DelegateDecisionLabel != nil {
		patch.values.DelegateDecisionLabel = body.DelegateDecisionLabel
	}
	if patch.values.DelegateDecisionEnabled != nil {
		patch.fields["delegate_decision_enabled"] = true
	}
	if patch.values.DelegateDecisionLabel != nil {
		patch.fields["delegate_decision_label"] = true
	}
	patch.touchUIPrefs = body.DelegateDecisionEnabled != nil || body.DelegateDecisionLabel != nil
	s.writeSettings(w, patch, legacyPostSettings)
}

func (s *Server) handleSettingsPatch(w http.ResponseWriter, r *http.Request, mode settingsWriteMode) {
	if s.sup == nil {
		message := "settings unavailable"
		if mode == legacyPatchUIPrefs {
			message = "ui prefs unavailable"
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": message})
		return
	}
	limit := int64(1 << 20)
	if mode == legacyPatchUIPrefs {
		limit = uiPrefsMaxBodyBytes
	}
	raw := decodeSettingsPatch(w, r, limit)
	if raw == nil {
		return
	}

	patch := settingsPatch{fields: map[string]bool{}}
	if mode == legacyPatchUIPrefs {
		if v, ok := raw["reset"]; ok {
			var reset *bool
			if json.Unmarshal(v, &reset) != nil || reset == nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "reset must be a boolean", "code": "invalid_field"})
				return
			}
			patch.resetUIPrefs = *reset
			patch.touchUIPrefs = *reset
			delete(raw, "reset")
		}
	} else if v, ok := raw["clear_fallback"]; ok {
		var clear *bool
		if json.Unmarshal(v, &clear) != nil || clear == nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "clear_fallback must be a boolean", "code": "invalid_field"})
			return
		}
		patch.clearFallback = *clear
		delete(raw, "clear_fallback")
	}

	values := reflect.ValueOf(&patch.values).Elem()
	for name, rawValue := range raw {
		i, known := settingsFieldIndexes[name]
		uiField := isUIPrefField(name)
		if !known || (mode == legacyPatchUIPrefs && !uiField) {
			label := "settings"
			if mode == legacyPatchUIPrefs {
				label = "ui-prefs"
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error": fmt.Sprintf("unknown %s field %q", label, name),
				"code":  "unknown_field",
				"field": name,
			})
			return
		}
		field := values.Field(i)
		if bytes.Equal(rawValue, []byte("null")) || json.Unmarshal(rawValue, field.Addr().Interface()) != nil {
			errBody := map[string]any{
				"error": fmt.Sprintf("invalid value for %q", name),
				"code":  "invalid_field",
				"field": name,
			}
			if uiField {
				errBody = invalidUIPrefType(name, field.Type())
			}
			writeJSON(w, http.StatusBadRequest, errBody)
			return
		}
		patch.fields[name] = true
		patch.touchUIPrefs = patch.touchUIPrefs || uiField
	}
	s.writeSettings(w, patch, mode)
}

func decodeSettingsPatch(w http.ResponseWriter, r *http.Request, limit int64) map[string]json.RawMessage {
	if r.Body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body", "code": "invalid_json"})
		return nil
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	var raw map[string]json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "request body too large", "code": "body_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON body", "code": "invalid_json"})
		}
		return nil
	}
	if raw == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "JSON object required", "code": "invalid_json"})
		return nil
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unexpected trailing JSON data", "code": "invalid_json"})
		return nil
	}
	return raw
}

func (s *Server) writeSettings(w http.ResponseWriter, patch settingsPatch, mode settingsWriteMode) {
	if errBody := patch.normalizeUIPrefs(); errBody != nil {
		writeJSON(w, http.StatusBadRequest, errBody)
		return
	}
	if patch.fields["engine_overrides"] {
		ov, err := normalizeAndValidateEngineOverrides(patch.values.EngineOverrides)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_engine_override"})
			return
		}
		patch.values.EngineOverrides = ov
	}
	if patch.fields["engine_default_efforts"] {
		effs, err := normalizeAndValidateEngineDefaultEfforts(patch.values.EngineDefaultEfforts)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_engine_default_effort"})
			return
		}
		patch.values.EngineDefaultEfforts = effs
	}
	if patch.fields["engine_max_concurrent"] {
		caps, err := normalizeAndValidateEngineMaxConcurrent(patch.values.EngineMaxConcurrent)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_engine_max_concurrent"})
			return
		}
		patch.values.EngineMaxConcurrent = caps
	}
	if patch.fields["default_web_plugin"] {
		id := strings.ToLower(strings.TrimSpace(patch.values.DefaultWebPlugin))
		patch.values.DefaultWebPlugin = id
		if id != "" {
			if err := s.validateDefaultWebPlugin(id); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "invalid_default_web_plugin"})
				return
			}
		}
	}

	sp := s.sup
	var resolvedSwitchIDs []string
	var resolvedSwitchSummary string
	var syncMgr *IntegrationManager
	var wakeRouter bool
	var restartRouter bool
	var restartIfDown bool
	sp.mu.Lock()
	prev := sp.st.Settings
	if sp.integrations != nil {
		if patch.fields["notify_webhook"] {
			nextHook := strings.TrimSpace(patch.values.NotifyWebhook)
			if nextHook != "" && (mode == patchSettings || nextHook != strings.TrimSpace(prev.NotifyWebhook)) {
				if sp.integrations.IsLocalOnly() {
					sp.mu.Unlock()
					writeIntegrationPolicyError(w, fmt.Errorf("outbound webhook notifications are disabled by %s=1 policy", collieLocalOnlyEnv))
					return
				}
				if err := sp.integrations.DisabledError("webhook"); err != nil {
					sp.mu.Unlock()
					writeIntegrationPolicyError(w, err)
					return
				}
			}
		}
		if patch.fields["notify_lark"] && patch.values.NotifyLark && (mode == patchSettings || !prev.NotifyLark) {
			if sp.integrations.IsLocalOnly() {
				sp.mu.Unlock()
				writeIntegrationPolicyError(w, fmt.Errorf("lark fallback notifications are disabled by %s=1 policy", collieLocalOnlyEnv))
				return
			}
			if err := sp.integrations.DisabledError(feishuKind); err != nil {
				sp.mu.Unlock()
				writeIntegrationPolicyError(w, err)
				return
			}
			if err := sp.integrations.DisabledError("lark"); err != nil {
				sp.mu.Unlock()
				writeIntegrationPolicyError(w, err)
				return
			}
		}
	}
	ns := patch.merge(prev)
	if mode != legacyPatchUIPrefs && (len(patch.fields) > 0 || patch.clearFallback || patch.resetUIPrefs) {
		s.normalizeMergedSettings(&ns, prev)
	}
	if patch.touchUIPrefs || ns.delegateDecisionEnabled() != prev.delegateDecisionEnabled() ||
		ns.delegateDecisionLabel() != prev.delegateDecisionLabel() {
		ns.bumpUIPrefsUpdatedAt(sp.now())
	}

	dirty := len(patch.fields) != 0 || patch.clearFallback || patch.resetUIPrefs
	if dirty {
		effPrev := sp.effectiveRouterSettingsLocked()
		routerPrimaryChanged := ns.RouterKind != prev.RouterKind || ns.RouterModel != prev.RouterModel || ns.RouterEffort != prev.RouterEffort
		wasRouterFaultOrRetry := sp.routerInFaultOrRetryLocked()
		wasLaunchFailed := sp.routerErr != nil && sp.routerErr.Code == "launch_failed"
		if ns.RouterKind != prev.RouterKind {
			sp.pendingEngineSwitch = nil
		}
		if routerPrimaryChanged || patch.clearFallback {
			sp.clearRouterFallbackLocked()
			sp.routerErr = nil
			sp.routerLaunchAt = time.Time{}
			sp.routerRetries = 0
			sp.cancelRouterRetryLocked()
			resolvedSwitchSummary = "已切至 " + sp.formatRouterTargetLabel(ns.RouterKind, ns.RouterModel)
			resolvedSwitchIDs = sp.resolveOpenSwitchCardsLocked(resolvedSwitchSummary, time.Now())
			syncMgr = sp.integrations
		}
		// If a pre-upgrade router is already running without a saved router_launch
		// snapshot, remember the settings it was running with so changes to
		// router_args or ask_permissions also surface router.pending accurately.
		sp.st.Settings = ns
		effNext := sp.effectiveRouterSettingsLocked()
		if !routerLaunchEqual(sp.routerLaunchConfigFor(effPrev), sp.routerLaunchConfigFor(effNext)) {
			wakeRouter = true
			if sp.routerLaunchLocked() == nil {
				prevLaunch := sp.routerLaunchConfigFor(effPrev)
				if run := sp.routerRunLocked(); run != nil {
					prevLaunch.Model, prevLaunch.Effort = run[0], run[1]
				}
				sp.setRouterLaunch(prevLaunch)
			}
			restartAllowed := !ns.Paused && !sp.isHubUpdatingLocked() &&
				!sp.handoverBusyLocked() && sp.dream == nil &&
				!sp.routerLaunching && sp.routerOverlappedClosings == 0 &&
				sp.s != nil && sp.s.herdr != nil
			switch {
			case wasRouterFaultOrRetry && restartAllowed:
				restartRouter = true
				// Hold the single-writer barrier across unlocked file/SQLite I/O
				// so checkHandoverAt cannot start a handover or race RestartRouter.
				sp.routerOverlappedClosings++
				sp.pendingHandoverRetryAfter = sp.now().Add(30 * time.Second)
			case wasLaunchFailed && restartAllowed:
				restartIfDown = true
				sp.pendingHandoverRetryAfter = time.Time{}
			default:
				sp.pendingHandoverRetryAfter = time.Time{}
			}
		}
		if prev.Paused && !ns.Paused {
			wakeRouter = true
		}
		if patch.fields["engine_max_concurrent"] || (prev.Paused && !ns.Paused) {
			sp.notifyEngineSlotLocked()
		}
		sp.changedLocked()
	}
	prevAutoUpdate, nextAutoUpdate := prev.autoUpdateEnabled(), ns.autoUpdateEnabled()
	prevPluginAutoUpdate, nextPluginAutoUpdate := prev.pluginSafeAutoUpdateEnabled(), ns.pluginSafeAutoUpdateEnabled()
	if !prevAutoUpdate && nextAutoUpdate {
		sp.resetAutoUpdateBackoffLocked()
	}
	var respSettings Settings
	var uiPrefs UIPrefsView
	if mode != legacyPatchUIPrefs {
		respSettings = sp.settingsSnapshotLocked()
	}
	if mode != legacyPostSettings {
		uiPrefs = ns.uiPrefsView()
	}
	sp.mu.Unlock()

	barrierHeld := restartRouter
	releaseRestartBarrier := func() {
		if !barrierHeld {
			return
		}
		barrierHeld = false
		sp.mu.Lock()
		if sp.routerOverlappedClosings > 0 {
			sp.routerOverlappedClosings--
		}
		sp.notifyPendingUpdateWakeLocked()
		sp.mu.Unlock()
	}
	defer releaseRestartBarrier()

	routerDocDirty := patch.fields["reply_chars"] || patch.fields["worker_kind"] || patch.fields["worker_cwd"] ||
		patch.fields["worker_machine"] || patch.fields["worker_model"] || patch.fields["worker_effort"] ||
		patch.fields["engine_default_efforts"] || patch.fields["ask_permissions"] ||
		ns.ReplyChars != prev.ReplyChars || ns.WorkerKind != prev.WorkerKind || ns.WorkerCwd != prev.WorkerCwd ||
		ns.WorkerMachine != prev.WorkerMachine || ns.WorkerModel != prev.WorkerModel || ns.WorkerEffort != prev.WorkerEffort ||
		ns.AskPermissions != prev.AskPermissions
	if routerDocDirty {
		// ROUTER.md quotes the reply length, worker defaults, and permission mode.
		if err := sp.writeRouterFiles(); err != nil {
			log.Printf("router files: %v", err)
		}
	}
	if wakeRouter && !restartRouter && !restartIfDown {
		sp.wakeRouterLoop()
	}
	if prevAutoUpdate && !nextAutoUpdate {
		sp.cancelPendingUpdate(true, false)
	} else if !prevAutoUpdate && nextAutoUpdate {
		sp.wakeAutoUpdate()
	}
	if prevPluginAutoUpdate != nextPluginAutoUpdate && sp.plugins != nil {
		if nextPluginAutoUpdate {
			sp.plugins.WakeAutoUpdate()
		}
		sp.plugins.refreshSummaryIfChanged()
	}
	if syncMgr != nil && len(resolvedSwitchIDs) > 0 {
		for _, rid := range resolvedSwitchIDs {
			rid := rid
			go syncMgr.SyncResolved(context.Background(), rid, resolvedSwitchSummary, "")
		}
	}
	if mode != legacyPostSettings && dirty {
		if err := sp.flushErr(); err != nil {
			message := "persist settings failed"
			if mode == legacyPatchUIPrefs {
				message = "persist ui prefs failed"
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": message})
			return
		}
	}
	if restartRouter {
		sp.mu.Lock()
		canRestart := !sp.handoverBusyLocked() && sp.dream == nil &&
			!sp.isHubUpdatingLocked() && !sp.st.Settings.Paused &&
			!sp.routerLaunching && sp.s != nil && sp.s.herdr != nil
		sp.mu.Unlock()
		if canRestart {
			rctx, rcancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := sp.RestartRouter(rctx); err != nil {
				log.Printf("settings model switch restart: %v", err)
			}
			rcancel()
		}
		releaseRestartBarrier()
	} else if restartIfDown {
		rctx, rcancel := context.WithTimeout(context.Background(), 10*time.Second)
		live, _, ok := sp.routerTickSnapshot(rctx)
		a, alive := live[routerName]
		restarted := false
		if ok && (!alive || isRouterDeadStatus(a.Status)) {
			sp.mu.Lock()
			canRestart := !sp.handoverBusyLocked() && sp.dream == nil &&
				!sp.isHubUpdatingLocked() && !sp.st.Settings.Paused &&
				!sp.routerLaunching && sp.routerOverlappedClosings == 0 &&
				sp.s != nil && sp.s.herdr != nil
			if canRestart {
				sp.routerOverlappedClosings++
				sp.pendingHandoverRetryAfter = sp.now().Add(30 * time.Second)
				barrierHeld = true
			}
			sp.mu.Unlock()
			if canRestart {
				restarted = true
				if err := sp.RestartRouter(rctx); err != nil {
					log.Printf("settings launch-failed restart: %v", err)
				}
				releaseRestartBarrier()
			}
		}
		rcancel()
		if !restarted && wakeRouter {
			sp.wakeRouterLoop()
		}
	}
	switch mode {
	case legacyPatchUIPrefs:
		if dirty {
			w.Header().Set("Cache-Control", "no-cache")
		}
		writeJSON(w, http.StatusOK, uiPrefs)
	case legacyPostSettings:
		writeJSON(w, http.StatusOK, map[string]any{"settings": respSettings})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"settings": respSettings, "ui_prefs": uiPrefs})
	}
}

func (s *Server) validateDefaultWebPlugin(id string) error {
	sp := s.sup
	if sp.plugins != nil && id != sp.defaultWebPlugin() {
		return sp.plugins.ValidateDefaultWebPlugin(id)
	}
	if err := validateLocalPluginID(id); err != nil {
		return fmt.Errorf("invalid default_web_plugin: %w", err)
	}
	return nil
}

// Normalize the merged settings holistically, including every cross-field
// invariant (machine -> worker kind & cwd, fallback kind -> fallback model,
// engine/model -> effort, reply chars, and routine configs). Runs under sp.mu.
func (s *Server) normalizeMergedSettings(ns *Settings, prev Settings) {
	ns.WorkerMachine = s.machineByName(ns.WorkerMachine)
	ns.RouterKind = s.settingsRouterKind(ns.RouterKind, prev.RouterKind)
	ns.RouterFallbackKind = s.settingsRouterKind(ns.RouterFallbackKind, "")

	normalizeWorkerKind := func(raw string) (string, bool) {
		if _, ok := kinds[raw]; ok {
			return raw, true
		}
		wk := strings.ToLower(strings.TrimSpace(raw))
		if wk == "" {
			return "", false
		}
		if p := s.localStandalonePlugin(wk); p != nil {
			return p.ID, true
		}
		if ns.WorkerMachine != "" && pluginIDRe.MatchString(wk) && !pluginReservedID[wk] {
			return wk, true
		}
		return "", false
	}
	if wk, ok := normalizeWorkerKind(ns.WorkerKind); ok {
		ns.WorkerKind = wk
	} else if wk, ok := normalizeWorkerKind(prev.WorkerKind); ok {
		ns.WorkerKind = wk
	} else if wk, ok := normalizeWorkerKind(ns.RouterKind); ok {
		ns.WorkerKind = wk
	} else if prev.WorkerKind != "" {
		ns.WorkerKind = "claude"
	}

	if ns.NotifyLevel != "normal" {
		ns.NotifyLevel = "quiet"
	}
	for _, v := range []*string{
		&ns.RouterModel, &ns.RouterEffort,
		&ns.RouterFallbackModel,
		&ns.WorkerModel, &ns.WorkerEffort,
	} {
		if *v = strings.TrimSpace(*v); !modelNameRe.MatchString(*v) {
			*v = ""
		}
	}
	if ns.RouterFallbackKind == "" {
		ns.RouterFallbackModel = ""
	}
	ns.RouterFallbackOn = normalizeRouterFallbackOn(ns.RouterFallbackOn)
	if s.sup != nil {
		ns.RouterEffort = s.sup.clampSettingsEffortLocked(ns.RouterKind, ns.RouterModel, ns.RouterEffort)
		ns.WorkerEffort = s.sup.clampSettingsEffortLocked(ns.WorkerKind, ns.WorkerModel, ns.WorkerEffort)
	} else {
		ns.RouterEffort = effectiveEffort(ns.RouterKind, ns.RouterModel, ns.RouterEffort)
		ns.WorkerEffort = effectiveEffort(ns.WorkerKind, ns.WorkerModel, ns.WorkerEffort)
	}
	if len(ns.EngineDefaultEfforts) > 0 {
		if norm, err := normalizeAndValidateEngineDefaultEfforts(ns.EngineDefaultEfforts); err == nil {
			ns.EngineDefaultEfforts = norm
		}
	}
	if len(ns.EngineMaxConcurrent) > 0 {
		if norm, err := normalizeAndValidateEngineMaxConcurrent(ns.EngineMaxConcurrent); err == nil {
			ns.EngineMaxConcurrent = norm
		}
	}
	ns.migrateReply()
	if ns.DreamAt != "off" {
		var h, m int
		if _, err := fmt.Sscanf(ns.DreamAt, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
			ns.DreamAt = ""
		} else {
			ns.DreamAt = fmt.Sprintf("%02d:%02d", h, m)
		}
	}
	ns.normalizeRoutines(prev)
	if ns.RotatePct > 95 || (ns.RotatePct > 0 && ns.RotatePct < 20) {
		ns.RotatePct = 0
	} else if ns.RotatePct < 0 {
		ns.RotatePct = -1
	}
	if ns.RotateMaxTokens < 0 {
		ns.RotateMaxTokens = -1
	} else if ns.RotateMaxTokens > 0 && !validContextWindowTokens(ns.RotateMaxTokens) {
		ns.RotateMaxTokens = 0
	}
	if ns.WorkerIdleGCMinutes < 0 {
		ns.WorkerIdleGCMinutes = -1
	}
	if ns.WorkerMaxLivePerMachine < 0 {
		ns.WorkerMaxLivePerMachine = -1
	}
	if ns.WorkerMachine == "" {
		// Paths on other computers are resolved there, against their home.
		ns.WorkerCwd = s.expand(ns.WorkerCwd)
	} else if ns.WorkerCwd == "" {
		ns.WorkerCwd = "~"
	}
}

func (s *Server) settingsRouterKind(raw, fallback string) string {
	kind := normalizeRouterWebKind(raw)
	if kind == "" {
		return fallback
	}
	if canon, ok := kinds[kind]; ok && isRouterKind(canon) {
		return kind
	}
	if p := s.localStandalonePlugin(kind); p != nil {
		return p.ID
	}
	return fallback
}
