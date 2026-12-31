package collie

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Worker lifecycle, dialog answer, inspection, and thread/trigger listing APIs.

func (s *Server) superSpawn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind          string  `json:"kind"`
		Cwd           string  `json:"cwd"`
		Task          string  `json:"task"`
		Thread        string  `json:"thread"`
		Name          string  `json:"name"`
		Label         string  `json:"label"`
		By            string  `json:"by"`
		Machine       *string `json:"machine"`
		Model         string  `json:"model"`
		Effort        string  `json:"effort"`
		Subscribe     *bool   `json:"subscribe"`
		OneShot       bool    `json:"oneshot"`
		NoTurnEndWake *bool   `json:"no_turn_end_wake"`
		Resume        string  `json:"resume"`  // a stopped worker to carry on from
		OrSend        bool    `json:"or_send"` // with --resume: send directly if the worker is still online
		Origin        string  `json:"origin"`  // optional originating trigger or entry id
		Topic         string  `json:"topic"`   // optional short topic title for thread grouping
	}
	if !decode(w, r, &body) {
		return
	}
	if body.OrSend && strings.TrimSpace(body.Resume) == "" {
		writeJSON(w, 400, map[string]any{"error": "or_send requires resume"})
		return
	}
	body.Label = cleanWorkerLabel(body.Label)
	topic, err := normalizeTopicInput(body.Topic)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	body.Topic = topic
	if !modelNameRe.MatchString(body.Model) || !modelNameRe.MatchString(body.Effort) {
		writeJSON(w, 400, map[string]any{"error": "invalid model or effort"})
		return
	}
	session := ""
	inheritedNoTurnEndWake := false
	if body.Resume != "" {
		const maxOrSendAttempts = 2
		for attempt := 0; attempt < maxOrSendAttempts; attempt++ {
			old, err := s.sup.resumeFrom(body.Resume)
			if err != nil {
				// Implicitly route steady-state done/idle warm workers to `send`
				// even when `--or-send` was omitted (e.g. during the 5m grace
				// window), while rejecting conflicting cold-resume overrides and
				// using strict IfBusy:"fail" so concurrent double-sends or stale
				// cached status never queue onto an active/errored pane.
				implicitSend := !body.OrSend && errors.Is(err, errWorkerOnlineIdle)
				if (body.OrSend && errors.Is(err, errWorkerStillRunning)) || implicitSend {
					var warmMeta *warmSendMetaUpdate
					if implicitSend {
						conflicts, warmStatus, stillWarm := s.sup.checkImplicitWarmSendOverrides(body.Resume, implicitWarmSendParams{
							Name:    body.Name,
							Model:   body.Model,
							Effort:  body.Effort,
							Thread:  body.Thread,
							Cwd:     body.Cwd,
							Kind:    body.Kind,
							Machine: body.Machine,
						})
						if !stillWarm {
							// Worker left steady idle/done between resumeFrom and override check; retry.
							continue
						}
						if len(conflicts) > 0 {
							writeJSON(w, 400, map[string]any{
								"error": fmt.Sprintf(
									"%s is still online (%s) and requested overrides (%s) cannot be applied to a warm send; run `collie stop %s` before `collie spawn --resume %s`, or pass `--or-send` to send without overrides",
									body.Resume, warmStatus, strings.Join(conflicts, ", "), body.Resume, body.Resume,
								),
							})
							return
						}
						warmMeta = &warmSendMetaUpdate{
							Origin:        body.Origin,
							Label:         body.Label,
							Topic:         body.Topic,
							OneShot:       body.OneShot,
							NoTurnEndWake: body.NoTurnEndWake,
							Subscribe:     body.Subscribe,
						}
					}
					if strings.TrimSpace(body.Task) == "" {
						writeJSON(w, 400, map[string]any{"error": "task is required"})
						return
					}
					if err := validateWorkerBrief(body.Task); err != nil {
						writeJSON(w, 400, map[string]any{"error": err.Error()})
						return
					}
					ifBusy := "warn"
					if implicitSend {
						ifBusy = "fail"
					}
					if s.superSendRequest(w, r, superSendBody{
						To:       body.Resume,
						Text:     body.Task,
						Thread:   body.Thread,
						IfBusy:   ifBusy,
						warmMeta: warmMeta,
					}, map[string]any{
						"worker": body.Resume,
						"action": "send",
						"sent":   true,
					}, true) {
						return
					}
					// Worker transitioned offline between resumeFrom and send; retry resumeFrom
					// so we fall back to superSpawn's own resume path with all caller overrides.
					continue
				}
				writeJSON(w, 400, map[string]any{"error": err.Error()})
				return
			}
			// Its own computer, directory and agent: that is where the conversation is.
			body.Kind, body.Cwd, session = old.Kind, old.Cwd, old.Session
			m := old.Machine
			body.Machine = &m
			if body.Name == "" {
				body.Name = old.Name
			}
			if body.Label == "" {
				body.Label = old.Label
			}
			if body.Topic == "" && strings.TrimSpace(body.Origin) == "" {
				body.Topic = cleanTopic(old.Topic)
			}
			if body.Model == "" && body.Effort == "" {
				body.Model, body.Effort = old.Model, old.Effort
				if body.Model == "" && body.Effort == "" && old.Run != nil {
					body.Model, body.Effort = old.Run[0], old.Run[1]
				}
			}
			if body.Thread == "" {
				body.Thread = old.Thread
			}
			inheritedNoTurnEndWake = old.NoTurnEndWake
			break
		}
		if session == "" {
			writeJSON(w, 409, map[string]any{"error": "worker state changed, retry spawn --resume --or-send"})
			return
		}
	}
	if strings.TrimSpace(body.Task) == "" {
		writeJSON(w, 400, map[string]any{"error": "task is required"})
		return
	}
	if err := validateWorkerBrief(body.Task); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	if !modelNameRe.MatchString(body.Model) || !modelNameRe.MatchString(body.Effort) {
		writeJSON(w, 400, map[string]any{"error": "invalid model or effort"})
		return
	}
	body.By = normalizeWorkerCreatedBy(body.By)
	if body.By == "" {
		body.By = routerName
	}
	if body.Thread == "" {
		body.Thread = mainThread
	}
	// Workers subscribe to their own thread unless it is the shared main chat,
	// which always stays with the router.
	sub := body.Thread != mainThread
	if body.Subscribe != nil {
		sub = *body.Subscribe
	}
	machine := s.sup.settings().WorkerMachine
	if session != "" {
		machine = *body.Machine // an id already
	} else if body.Machine != nil {
		machine = s.machineByName(*body.Machine)
	}
	noTurnEndWake := inheritedNoTurnEndWake
	if body.NoTurnEndWake != nil {
		noTurnEndWake = *body.NoTurnEndWake
	}
	wk, started, err := s.sup.spawnWithOptions(body.Kind, body.Cwd, body.Task, body.Thread, body.Name, body.Label, body.By, machine, body.Model, body.Effort, sub, session, body.Origin, body.Topic, spawnOpts{oneShot: body.OneShot, noTurnEndWake: noTurnEndWake})
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	// Most failures (the computer's herdr down, a bad directory) show in the
	// first seconds: say them now, so nobody hears "started" first.
	// When queued for an engine concurrency slot, return 202 immediately so the
	// caller is not stalled waiting 8s per excess spawn.
	status := "starting"
	waitingSlot := s.sup.isWorkerSlotWaiting(wk.Name)
	if !waitingSlot {
		select {
		case err := <-started:
			if err != nil {
				var he *HerdrError
				if errors.As(err, &he) && he.Code == "agent_name_taken" {
					res := map[string]any{
						"error": "worker " + wk.Name + " failed to start: " + err.Error(),
						"code":  he.Code,
					}
					if cands := parseNameTakenCandidates(he.Message, wk.Machine); len(cands) > 0 {
						res["candidates"] = cands
					}
					writeJSON(w, 409, res)
					return
				}
				writeJSON(w, 502, map[string]any{"error": "worker " + wk.Name + " failed to start: " + err.Error()})
				return
			}
			status = "started"
		case <-time.After(8 * time.Second):
		}
	}
	s.sup.mu.Lock()
	wkCwd, cwdFallback, cwdCreatedEmpty, wkTopic, wkMachine := wk.Cwd, wk.cwdFallbackNote, wk.cwdCreatedEmpty, wk.Topic, wk.Machine
	waitingSlot = s.sup.isWorkerSlotWaitingLocked(wk)
	s.sup.mu.Unlock()
	machineResp := wkMachine
	if machineResp == "" {
		machineResp = "hub"
	}
	res := map[string]any{"worker": wk.Name, "kind": wk.Kind, "machine": machineResp, "status": status, "thread": wk.Thread, "cwd": wkCwd}
	if body.Resume != "" {
		res["action"] = "resume"
	}
	if waitingSlot {
		res["waiting_slot"] = true
	}
	if cwdFallback != "" {
		res["cwd_fallback"] = cwdFallback
	}
	if cwdCreatedEmpty {
		res["cwd_created_empty"] = true
	}
	if wk.Label != "" {
		res["label"] = wk.Label
	}
	if wkTopic != "" {
		res["topic"] = wkTopic
	}
	if wk.OriginEntry != "" {
		res["origin_entry"] = wk.OriginEntry
	}
	if wk.OneShot {
		res["oneshot"] = true
	}
	if wk.NoTurnEndWake {
		res["no_turn_end_wake"] = true
	}
	writeJSON(w, 202, res)
}

func validSendBusyPolicy(policy string) bool {
	return policy == "warn" || policy == "fail" || policy == "queue"
}

type superSendBody struct {
	To        string              `json:"to"`
	Text      string              `json:"text"`
	Thread    string              `json:"thread"`
	IfBusy    string              `json:"if_busy"`
	Interrupt bool                `json:"interrupt"`
	warmMeta  *warmSendMetaUpdate `json:"-"`
}

func (s *Server) superSend(w http.ResponseWriter, r *http.Request) {
	var body superSendBody
	if !decode(w, r, &body) {
		return
	}
	s.superSendRequest(w, r, body, nil, false)
}

func (s *Server) superSendRequest(w http.ResponseWriter, r *http.Request, body superSendBody, extraResp map[string]any, allowResumeFallback bool) bool {
	body.IfBusy = firstNonEmpty(body.IfBusy, "warn")
	if !validSendBusyPolicy(body.IfBusy) {
		writeJSON(w, 400, map[string]any{"error": "if_busy must be fail, warn, or queue"})
		return true
	}
	if strings.TrimSpace(body.Text) == "" {
		writeJSON(w, 400, map[string]any{"error": "text is required"})
		return true
	}
	if err := validateWorkerBrief(body.Text); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return true
	}
	sp := s.sup
	sp.mu.Lock()
	wk := sp.st.Workers[body.To]
	if wk == nil || sp.isQuarantinedWorkerLocked(wk) {
		sp.mu.Unlock()
		if allowResumeFallback {
			return false
		}
		writeJSON(w, 404, map[string]any{"error": "no running worker named " + body.To})
		return true
	}
	if allowResumeFallback && wk.Hibernating {
		sp.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "worker is hibernating, retry in a moment"})
		return true
	}
	if (wk.Ended || wk.Stopped || wk.Status == workerStatusGone || wk.Status == workerStatusFailed) && sp.workerStopLocked(wk) == nil {
		if allowResumeFallback {
			sp.mu.Unlock()
			return false
		}
		return s.superSendHandleOfflineLocked(w, body, extraResp, wk)
	}
	var live liveAgent
	probeFailed := false
	if s.herdr != nil && wk.PaneID != "" && !strings.EqualFold(wk.Kind, "shell") && !wk.Hibernating && !sp.isWorkerSpawningLocked(wk) && sp.workerStopLocked(wk) == nil {
		obs := sp.observeWorkerLocked(wk)
		sp.mu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), workerSendProbeBudget)
		var info struct{ Agent Agent }
		err := s.herdr.Call(ctx, "agent.get", map[string]any{"target": obs.paneID}, &info)
		cancel()
		sp.mu.Lock()
		wk = sp.workerForRefLocked(obs.workerRef)
		if allowResumeFallback {
			if wk == nil || sp.isQuarantinedWorkerLocked(wk) {
				sp.mu.Unlock()
				if wk == nil {
					return false
				}
				writeJSON(w, 409, map[string]any{"error": "worker changed, retry send"})
				return true
			}
			if wk.Hibernating {
				sp.mu.Unlock()
				writeJSON(w, http.StatusConflict, map[string]any{"error": "worker is hibernating, retry in a moment"})
				return true
			}
			if !isWorkerOnlineForFollowUp(wk) {
				sp.mu.Unlock()
				return false
			}
		} else if wk == nil || wk.Hibernating || !isWorkerOnlineForFollowUp(wk) || sp.isQuarantinedWorkerLocked(wk) {
			nextWk, handled := s.superSendResolveProbeTransitionLocked(w, body, extraResp, obs.workerRef)
			if handled {
				return true
			}
			wk = nextWk
		}
		if wk != nil && !wk.Hibernating && sp.observedWorkerLocked(obs) != nil {
			probeFailed = err != nil || info.Agent.PaneID == ""
			if !probeFailed {
				_, panes, _ := indexLiveAgents([]Agent{info.Agent}, nil)
				live = panes[info.Agent.PaneID]
			}
			if !probeFailed && !workerMatchesLivePane(wk, live, time.Time{}) {
				sp.mu.Unlock()
				writeJSON(w, 409, map[string]any{"error": "worker binding changed, retry send"})
				return true
			}
		}
	}
	now := sp.now()
	status, queued, busySec := sp.workerSendBusySnapshotLocked(wk, live, probeFailed, now)
	busy := queued > 0 || (status != workerStatusIdle && status != workerStatusDone && status != "hibernating")
	const acpSerialTurnHint = "ACP engine is single-turn serial; queued until turn ends (use send --interrupt to steer now)"
	serialACPWorking := !body.Interrupt && status == workerStatusWorking && isBridgeOrACPWorkerKind(s, firstNonEmpty(live.Kind, wk.Kind))
	result := map[string]any{"worker_status": status, "busy": busy, "busy_for_sec": busySec, "queued": queued}
	if status == "stopping" {
		result["error"] = "worker is stopping, message not queued"
	} else if !body.Interrupt && busy && body.IfBusy != "queue" {
		hint := fmt.Sprintf("worker %s is %s (busy for %ds, %d queued)", body.To, status, busySec, queued)
		if body.IfBusy == "fail" {
			result["error"] = hint + ", message not queued"
		} else if serialACPWorking {
			result["busy_warning"] = hint + ", message queued; " + acpSerialTurnHint
		} else {
			result["busy_warning"] = hint + ", message queued"
		}
	}
	if result["error"] != nil {
		sp.mu.Unlock()
		writeJSON(w, 409, result)
		return true
	}
	if serialACPWorking {
		result["serial_turn"] = true
		result["serial_turn_hint"] = acpSerialTurnHint
	}

	if body.Interrupt && !wk.Hibernating && !sp.isWorkerSpawningLocked(wk) && wk.PaneID != "" && s.herdr != nil {
		sp.cancelWorkerRetryLocked(wk.Name)
		sp.cancelWorkerOneShotRetireLocked(wk.Name)
		obs := sp.observeWorkerLocked(wk)
		paneID := wk.PaneID
		kind := firstNonEmpty(live.Kind, wk.Kind)
		needInterrupt := status == workerStatusWorking || status == workerStatusWaiting || status == workerStatusRetrying ||
			live.Status == "working" || live.Status == "waiting"
		interruptMode := "soft_esc"
		if isBridgeOrACPWorkerKind(s, kind) {
			interruptMode = "acp_cancel"
		}
		pollBudget := sp.workerInterruptPollBudget
		if pollBudget <= 0 {
			pollBudget = 2500 * time.Millisecond
		}
		sp.mu.Unlock()

		interrupted := false
		var interruptErr error
		liveAfter := live
		settledIdle := !needInterrupt
		if needInterrupt {
			ictx, icancel := context.WithTimeout(r.Context(), 5*time.Second)
			// Both ACP/Pi bridges and native TUIs handle Esc safely:
			// ACP bridge translates Esc -> JSON-RPC session/cancel, Pi bridge -> abort,
			// and native TUIs perform a soft Esc turn interrupt.
			interruptErr = s.herdr.Call(ictx, "pane.send_keys", map[string]any{"pane_id": paneID, "keys": []string{"esc"}}, nil)
			icancel()
			if interruptErr == nil {
				interrupted = true
				step := 150 * time.Millisecond
				if pollBudget < 500*time.Millisecond {
					step = 20 * time.Millisecond
				}
				deadline := time.Now().Add(pollBudget)
				for {
					pctx, pcancel := context.WithTimeout(r.Context(), workerSendProbeBudget)
					var info struct{ Agent Agent }
					perr := s.herdr.Call(pctx, "agent.get", map[string]any{"target": paneID}, &info)
					pcancel()
					if perr == nil && info.Agent.PaneID != "" {
						_, panes, _ := indexLiveAgents([]Agent{info.Agent}, nil)
						if la, ok := panes[info.Agent.PaneID]; ok {
							liveAfter = la
							if la.Status == workerStatusIdle || la.Status == workerStatusDone {
								settledIdle = true
								break
							}
						}
					}
					if time.Now().After(deadline) || r.Context().Err() != nil {
						break
					}
					timer := time.NewTimer(step)
					select {
					case <-timer.C:
					case <-r.Context().Done():
						timer.Stop()
					}
				}
			}
		}

		sp.mu.Lock()
		wk = sp.workerForRefLocked(obs.workerRef)
		if wk == nil || !sp.isWorkerOnlineSendableLocked(wk) || sp.workerStopLocked(wk) != nil {
			if !allowResumeFallback {
				nextWk, handled := s.superSendResolveProbeTransitionLocked(w, body, extraResp, obs.workerRef)
				if handled {
					return true
				}
				wk = nextWk
				now = sp.now()
				status, queuedBefore, busySec := sp.workerSendBusySnapshotLocked(wk, liveAgent{}, false, now)
				busy := queuedBefore > 0 || (status != workerStatusIdle && status != workerStatusDone && status != "hibernating")
				sp.cancelWorkerOneShotRetireLocked(wk.Name)
				if wk.Hibernating {
					sp.recordWorkerActivityLocked(wk.Name, now)
				} else {
					sp.transitionWorkerPromptLocked(wk, workerTransitionManualSend, now)
				}
				sp.reviveWorkerSendTopicLocked(wk, body.Thread)
				t := sp.ingestLocked("router", orStr(body.Thread, wk.Thread), routerName, body.Text, "", body.To, "")
				queuedAfter := sp.countQueuedWorkerTriggersLocked(wk.Name)
				sp.mu.Unlock()
				delete(result, "busy_warning")
				result["worker_status"] = status
				result["busy"] = busy
				result["busy_for_sec"] = busySec
				result["trigger"], result["status"], result["queued"] = t.ID, "queued", queuedAfter
				result["interrupted"] = interrupted
				if interrupted {
					result["interrupt_mode"] = interruptMode
				}
				if interruptErr != nil {
					result["interrupt_error"] = interruptErr.Error()
				}
				for k, v := range extraResp {
					result[k] = v
				}
				writeJSON(w, 202, result)
				return true
			}
			sp.mu.Unlock()
			writeJSON(w, 409, map[string]any{"error": "worker changed, retry send"})
			return true
		}
		now = sp.now()
		spawning := sp.isWorkerSpawningLocked(wk)
		sp.cancelWorkerOneShotRetireLocked(wk.Name)
		sp.transitionWorkerPromptLocked(wk, workerTransitionManualSend, now)
		sp.reviveWorkerSendTopicLocked(wk, body.Thread)
		t := sp.ingestLocked("router", orStr(body.Thread, wk.Thread), routerName, body.Text, "", body.To, "")
		ref := sp.workerRefLocked(wk)
		sp.mu.Unlock()

		if interruptErr == nil && settledIdle && !spawning {
			dctx, dcancel := context.WithTimeout(r.Context(), 5*time.Second)
			var livePtr *liveAgent
			if liveAfter.Pane != "" {
				cp := liveAfter
				livePtr = &cp
			}
			sp.deliverToSnapshot(dctx, ref.name, []*Trigger{t}, livePtr, false, ref)
			dcancel()
		}
		sp.mu.Lock()
		trigStatus := t.Status
		sp.mu.Unlock()

		result["trigger"] = t.ID
		result["interrupted"] = interrupted
		if interrupted {
			result["interrupt_mode"] = interruptMode
		}
		if interruptErr != nil {
			result["interrupt_error"] = interruptErr.Error()
		}
		if trigStatus == "delivered" {
			result["status"] = "delivered"
		} else {
			result["status"] = "queued"
			result["queued"] = queued + 1
		}
		for k, v := range extraResp {
			result[k] = v
		}
		writeJSON(w, 202, result)
		return true
	}

	sp.cancelWorkerOneShotRetireLocked(wk.Name)
	if wk.Hibernating {
		sp.recordWorkerActivityLocked(wk.Name, now)
	} else {
		sp.transitionWorkerPromptLocked(wk, workerTransitionManualSend, now)
	}
	topicUpdated := sp.applyWarmSendMetaLocked(wk, body.Thread, body.warmMeta)
	sp.reviveWorkerSendTopicLocked(wk, body.Thread)
	t := sp.ingestLocked("router", orStr(body.Thread, wk.Thread), routerName, body.Text, "", body.To, "")
	if body.warmMeta != nil {
		if wk.Label != "" {
			result["label"] = wk.Label
		}
		if wk.Topic != "" {
			result["topic"] = wk.Topic
		}
		if wk.OriginEntry != "" {
			result["origin_entry"] = wk.OriginEntry
		}
		if wk.OneShot {
			result["oneshot"] = true
		}
		if wk.NoTurnEndWake {
			result["no_turn_end_wake"] = true
		}
	}
	spDir := sp.dir
	hasOffWindow := len(sp.st.offWindowEntries) > 0
	sp.mu.Unlock()
	if hasOffWindow && sp.db != nil {
		sp.flush()
	}
	if topicUpdated && spDir != "" {
		sp.writeMessages()
	}
	result["trigger"], result["status"], result["queued"] = t.ID, "queued", queued+1
	for k, v := range extraResp {
		result[k] = v
	}
	writeJSON(w, 202, result)
	return true
}

func (sp *Super) reviveWorkerSendTopicLocked(wk *Worker, reqThread string) {
	if sp == nil || wk == nil || normalizeThreadID(orStr(reqThread, wk.Thread)) != mainThread {
		return
	}
	reviveRoot := wk.OriginEntry
	if wk.Topic != "" && reviveRoot != "" {
		if orig := sp.findEntryLocked(reviveRoot); orig != nil && topicsConflict(sp.entryExplicitTopicLocked(orig), wk.Topic) {
			reviveRoot = ""
		}
	}
	sp.reviveClosedTopicLocked(wk.Topic, reviveRoot, "", true)
}

func (sp *Super) countQueuedWorkerTriggersLocked(name string) int {
	if sp == nil || sp.st == nil || name == "" {
		return 0
	}
	queued := 0
	for _, t := range sp.st.Triggers {
		if t != nil && t.Status == "queued" && slices.Contains(t.Targets, name) && !sp.isQuarantinedTriggerLocked(t) {
			queued++
		}
	}
	return queued
}

// pendingQueuedSendTriggersLocked counts non-brief queued triggers targeting
// name that should survive hibernation completion into an auto-resumed worker.
func (sp *Super) pendingQueuedSendTriggersLocked(name string) (count int, firstTask, firstThread string) {
	if sp == nil || sp.st == nil || name == "" {
		return 0, "", ""
	}
	for _, t := range sp.st.Triggers {
		if t == nil || t.Status != "queued" || !slices.Contains(t.Targets, name) || sp.isQuarantinedTriggerLocked(t) {
			continue
		}
		if t.Meta[triggerMetaKind] == workerTriggerBrief {
			continue
		}
		if count == 0 {
			firstTask = t.Text
			firstThread = t.Thread
		}
		count++
	}
	return count, firstTask, firstThread
}

// superSendHandleOfflineLocked handles POST /api/super/send for an offline
// worker under sp.mu, unlocking sp.mu before returning. Explicit Stopped and
// Failed/Error workers are never auto-resumed; concurrent sends while an
// auto-resume is in flight are absorbed into the worker's delivery queue.
func (s *Server) superSendHandleOfflineLocked(w http.ResponseWriter, body superSendBody, extraResp map[string]any, wk *Worker) bool {
	sp := s.sup
	if !sp.canAutoResumeWorkerLocked(wk) {
		sp.mu.Unlock()
		writeJSON(w, 404, map[string]any{"error": "no running worker named " + body.To})
		return true
	}
	if sp.workerSendResuming[wk.Name] {
		queued := sp.countQueuedWorkerTriggersLocked(wk.Name)
		result := map[string]any{"worker_status": "resuming", "busy": true, "busy_for_sec": int64(0), "queued": queued}
		if !body.Interrupt && body.IfBusy != "queue" {
			hint := fmt.Sprintf("worker %s is resuming (busy for 0s, %d queued)", body.To, queued)
			if body.IfBusy == "fail" {
				result["error"] = hint + ", message not queued"
				sp.mu.Unlock()
				writeJSON(w, http.StatusConflict, result)
				return true
			}
			result["busy_warning"] = hint + ", message queued"
		}
		sp.reviveWorkerSendTopicLocked(wk, body.Thread)
		t := sp.ingestLocked("router", orStr(body.Thread, wk.Thread), routerName, body.Text, "", body.To, "")
		sp.mu.Unlock()
		result["trigger"], result["status"], result["queued"] = t.ID, "queued", queued+1
		for k, v := range extraResp {
			result[k] = v
		}
		writeJSON(w, http.StatusAccepted, result)
		return true
	}
	if sp.workerSendResuming == nil {
		sp.workerSendResuming = map[string]bool{}
	}
	sp.workerSendResuming[wk.Name] = true
	sess := strings.TrimSpace(wk.Session)
	old := *cloneWorker(wk)
	sp.mu.Unlock()
	s.superSendResumeHibernated(w, &old, sess, body.Text, body.Thread)
	return true
}

// superSendResolveProbeTransitionLocked reconciles a worker state transition
// observed after unlocking sp.mu for an agent.get or interrupt probe. It
// absorbs hibernation/resume transitions atomically while preserving explicit
// Stopped/Failed/stopping rejections. When handled is true, sp.mu has been
// unlocked and the HTTP response written.
func (s *Server) superSendResolveProbeTransitionLocked(w http.ResponseWriter, body superSendBody, extraResp map[string]any, ref workerRef) (*Worker, bool) {
	sp := s.sup
	if sameGen := sp.workerForGenerationLocked(ref); sameGen != nil && !sp.isQuarantinedWorkerLocked(sameGen) && sp.workerStopLocked(sameGen) == nil {
		if sameGen.Hibernating && !sameGen.Ended && !sameGen.Stopped {
			return sameGen, false
		}
		if sp.canAutoResumeWorkerLocked(sameGen) {
			return nil, s.superSendHandleOfflineLocked(w, body, extraResp, sameGen)
		}
	}
	if cur := sp.st.Workers[body.To]; cur != nil && cur.generation != 0 && cur.generation != ref.generation &&
		!sp.isQuarantinedWorkerLocked(cur) && sp.workerStopLocked(cur) == nil &&
		ref.session != "" && strings.TrimSpace(cur.Session) == ref.session && sp.isWorkerOnlineSendableLocked(cur) {
		return cur, false
	}
	sp.mu.Unlock()
	writeJSON(w, http.StatusConflict, map[string]any{"error": "worker changed, retry send"})
	return nil, true
}

func (sp *Super) notifyPendingSendResumeFailureLocked(fallback *Worker, err error) {
	if sp == nil || fallback == nil || err == nil {
		return
	}
	cur := sp.st.Workers[fallback.Name]
	if cur != nil && (cur.Stopped || (!cur.Ended && !cur.Hibernating)) {
		return
	}
	pending, _, _ := sp.pendingQueuedSendTriggersLocked(fallback.Name)
	if pending == 0 {
		return
	}
	targetWk := fallback
	if cur != nil {
		targetWk = cur
	}
	body := fmt.Sprintf("worker %s failed to auto-resume for %d queued send(s): %v", targetWk.Name, pending, err)
	summary := "自动唤醒失败：" + clip(err.Error(), 160)
	sp.ingestWorkerTriggerLocked(targetWk, workerTriggerStartFailure, body, summary)
}
