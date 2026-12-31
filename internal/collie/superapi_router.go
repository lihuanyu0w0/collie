package collie

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// ---------------------------------------------------------------- router control

type recoverRouterRequest struct {
	EntryID        string `json:"entry_id,omitempty"`
	OptionIndex    *int   `json:"option_index,omitempty"`
	RestorePrimary bool   `json:"restore_primary,omitempty"`
}

// superRecoverRouter handles one-click router recovery from a quota-switch card
// (entry_id + option_index) as well as restoring the user's primary model from
// an active temporary fallback override (restore_primary: true).
func (s *Server) superRecoverRouter(w http.ResponseWriter, r *http.Request) {
	var body recoverRouterRequest
	if !decode(w, r, &body) {
		return
	}
	sp := s.sup
	ctx := r.Context()
	if body.RestorePrimary {
		kind, model, mode, err := sp.RestorePrimaryRouter(ctx)
		if err != nil {
			if errors.Is(err, ErrHandoverInProgress) || errors.Is(err, ErrHandoverRouterBusy) ||
				errors.Is(err, ErrHandoverHubUpdating) || errors.Is(err, ErrHandoverRouterDown) {
				writeHandoverError(w, err)
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "restore_failed"})
			return
		}
		sp.mu.Lock()
		sp.pendingEngineSwitch = nil
		respSettings := sp.settingsSnapshotLocked()
		sp.mu.Unlock()
		writeJSON(w, http.StatusAccepted, map[string]any{
			"ok":       true,
			"mode":     mode,
			"kind":     kind,
			"model":    model,
			"label":    sp.formatRouterTargetLabel(kind, model),
			"settings": respSettings,
		})
		return
	}
	if strings.TrimSpace(body.EntryID) == "" || body.OptionIndex == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "entry_id and option_index are required", "code": "invalid_request"})
		return
	}
	opt, requeued, err := sp.ApplyQuotaSwitchRecovery(ctx, body.EntryID, *body.OptionIndex)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "recover_failed"})
		return
	}
	sp.mu.Lock()
	respSettings := sp.settingsSnapshotLocked()
	sp.mu.Unlock()
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":       true,
		"mode":     "restart",
		"kind":     opt.Kind,
		"model":    opt.Model,
		"effort":   opt.Effort,
		"label":    opt.Label,
		"target":   sp.formatRouterTargetLabel(opt.Kind, opt.Model),
		"requeued": requeued,
		"settings": respSettings,
	})
}

type restartRouterRequest struct {
	Handover bool `json:"handover,omitempty"`
}

func (s *Server) superNudgeRouter(w http.ResponseWriter, r *http.Request) {
	if err := s.sup.NudgeRouter(r.Context()); err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, errRouterNotLive) || errors.Is(err, errRouterNotWorking) ||
			errors.Is(err, errRouterNudgeBusy) || errors.Is(err, errRouterNudgeBlocked) {
			code = http.StatusConflict
		}
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": "nudge"})
}

func (s *Server) superRestartRouter(w http.ResponseWriter, r *http.Request) {
	var body restartRouterRequest
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	if !body.Handover {
		s.sup.RestartRouter(ctx)
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "restart"})
		return
	}
	// Applying pending settings (e.g. same-engine model switch) prefers a
	// memory handover first so finishHandover relaunches the new model without
	// losing in-session context. Direct RestartRouter remains the fallback when
	// no live router can accept a handover prompt (and remains the sole path
	// when handover is omitted for fault-recovery/force restarts).
	preflightErr := s.sup.handoverPreflight(ctx)
	s.sup.mu.Lock()
	unresponsive := s.sup.routerDeliveryUnresponsiveLocked()
	launchOrOverlapBusy := s.sup.routerLaunching || s.sup.routerOverlappedClosings > 0
	s.sup.mu.Unlock()
	switch {
	case errors.Is(preflightErr, ErrHandoverInProgress),
		errors.Is(preflightErr, ErrHandoverHubUpdating):
		writeHandoverError(w, preflightErr)
		return
	case errors.Is(preflightErr, ErrHandoverRouterBusy):
		if !unresponsive || launchOrOverlapBusy {
			writeHandoverError(w, preflightErr)
			return
		}
		archiveCtx, archiveCancel := context.WithTimeout(ctx, 3*time.Second)
		s.sup.archiveRouterSessionBeforeSwitch(archiveCtx, "Collie · 重启冷切前的会话（"+s.sup.now().Format("01-02 15:04")+"）")
		archiveCancel()
		s.sup.RestartRouter(ctx)
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "restart", "handover_skipped": true})
		return
	case errors.Is(preflightErr, ErrHandoverRouterDown):
		s.sup.RestartRouter(ctx)
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "restart"})
		return
	}
	if unresponsive {
		archiveCtx, archiveCancel := context.WithTimeout(ctx, 3*time.Second)
		s.sup.archiveRouterSessionBeforeSwitch(archiveCtx, "Collie · 重启冷切前的会话（"+s.sup.now().Format("01-02 15:04")+"）")
		archiveCancel()
		s.sup.RestartRouter(ctx)
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "restart", "handover_skipped": true})
		return
	}
	pct, err := s.sup.RequestHandover(ctx)
	if err != nil {
		if errors.Is(err, ErrHandoverRouterDown) {
			s.sup.RestartRouter(ctx)
			writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "restart"})
			return
		}
		if errors.Is(err, ErrHandoverPromptFailed) || isHandoverPromptTimeoutOrTransportErr(err) {
			archiveCtx, archiveCancel := context.WithTimeout(ctx, 3*time.Second)
			s.sup.archiveRouterSessionBeforeSwitch(archiveCtx, "Collie · 重启冷切前的会话（"+s.sup.now().Format("01-02 15:04")+"）")
			archiveCancel()
			s.sup.RestartRouter(ctx)
			writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "restart", "handover_skipped": true})
			return
		}
		writeHandoverError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "mode": "handover", "pct": pct})
}

// superHandover starts a human-requested memory handover immediately. The
// guards in RequestHandover map to 409 (state conflict) or 503 (dependency
// unavailable); the prompt delivery failure maps to 502.
func (s *Server) superHandover(w http.ResponseWriter, r *http.Request) {
	pct, err := s.sup.RequestHandover(r.Context())
	if err != nil {
		writeHandoverError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "pct": pct})
}
