package collie

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func reportedInTurn(reportAt, turnAt time.Time) bool {
	if reportAt.IsZero() {
		return false
	}
	return turnAt.IsZero() || !reportAt.Before(turnAt)
}

func shouldAlertEmptyTurn(act workerTurnActivity, fromWorking, hasTranscript bool, reportAt, turnAt time.Time, base workerTurnBaseline) bool {
	if act.hasActivity {
		return true
	}
	if !fromWorking || reportedInTurn(reportAt, turnAt) || base.emptyAlerted {
		return false
	}
	if act.hasUserTurn {
		return true
	}
	return !hasTranscript && (!turnAt.IsZero() || !base.deliveredAt.IsZero())
}

func formatWorkerEmptyTurnActivity(act workerTurnActivity, hasTranscript bool) string {
	var parts []string
	if act.thoughts > 0 {
		unit := "thought block"
		if act.thoughts > 1 {
			unit = "thought blocks"
		}
		parts = append(parts, fmt.Sprintf("%d %s", act.thoughts, unit))
	}
	if act.tools > 0 {
		unit := "tool call"
		if act.tools > 1 {
			unit = "tool calls"
		}
		s := fmt.Sprintf("%d %s", act.tools, unit)
		if act.lastTool != "" {
			s += fmt.Sprintf(" (last: %s)", clip(act.lastTool, 40))
		}
		parts = append(parts, s)
	}
	if act.asks > 0 {
		unit := "prompt"
		if act.asks > 1 {
			unit = "prompts"
		}
		parts = append(parts, fmt.Sprintf("%d %s", act.asks, unit))
	}
	if len(parts) > 0 {
		return "transcript recorded " + strings.Join(parts, ", ") + " after baseline"
	}
	if act.lastInterim != "" {
		return "transcript recorded only an interim note with no final assistant reply after baseline"
	}
	if act.rawAssistant {
		return "transcript recorded an assistant response with no visible text after baseline"
	}
	if act.hasUserTurn {
		return "prompt was consumed in transcript but the turn ended with no assistant output"
	}
	if !hasTranscript {
		return "settled from working without a readable transcript or report"
	}
	return "settled from working without visible output"
}

type workerTranscriptSnap struct {
	hasTranscript bool
	userCount     int
	recentUsers   []routerUserMsg
}

func (sp *Super) readLocalWorkerTranscriptSnap(ctx context.Context, w *Worker) (workerTurnBaseline, workerTranscriptSnap) {
	var base workerTurnBaseline
	var snap workerTranscriptSnap
	if sp == nil || w == nil || w.PaneID == "" || sp.s == nil || sp.s.herdr == nil {
		return base, snap
	}
	if _, machine := split(w.PaneID); machine != "" {
		return base, snap
	}
	var info struct {
		Agent agentDetail `json:"agent"`
	}
	if sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": w.PaneID}, &info) != nil {
		return base, snap
	}
	if (info.Agent.Agent == nil || strings.TrimSpace(*info.Agent.Agent) == "") && w.Kind != "" {
		k := w.Kind
		info.Agent.Agent = &k
	}
	if w.Session != "" && (info.Agent.Session == nil || sessionID(info.Agent.Session.Kind, info.Agent.Session.Value) != w.Session) {
		info.Agent.Session = &struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
		}{Kind: "id", Value: w.Session}
	}
	tr := sp.lockWorkerTranscript(*w, w.PaneID, info.Agent)
	defer sp.transcriptsMu.Unlock()
	if tr == nil {
		return base, snap
	}
	tr.update()
	msgs := tr.view()
	base.msgCount = len(msgs)
	base.rawAssistantCount = tr.rawAssistantCount
	base.lastActivityAt = max(tr.lastRawAssistantAt, tr.lastBackgroundAt)
	inViewUsers := 0
	for _, m := range msgs {
		if m == nil {
			continue
		}
		if m.Kind == "user" {
			inViewUsers++
		}
		if m.TurnID != "" {
			base.lastTurnID = m.TurnID
		}
		if m.Kind == "assistant" && m.StartedAt > base.lastAssistantAt {
			base.lastAssistantAt = m.StartedAt
		}
		if (m.Kind == "assistant" || m.Kind == "thought" || m.Kind == "tool" || m.Kind == "ask") && m.StartedAt > base.lastActivityAt {
			base.lastActivityAt = m.StartedAt
		}
	}
	totalUsers := tr.userCount
	if totalUsers < inViewUsers {
		totalUsers = inViewUsers
	}
	base.userCount = totalUsers
	recent := make([]routerUserMsg, 0, inViewUsers)
	seq := totalUsers - inViewUsers
	for _, m := range msgs {
		if m != nil && m.Kind == "user" {
			seq++
			recent = append(recent, routerUserMsg{seq: seq, text: m.Text, startedAt: m.StartedAt})
		}
	}
	snap = workerTranscriptSnap{
		hasTranscript: true,
		userCount:     totalUsers,
		recentUsers:   recent,
	}
	return base, snap
}

func (sp *Super) captureLocalWorkerBaseline(ctx context.Context, w *Worker) workerTurnBaseline {
	base, _ := sp.readLocalWorkerTranscriptSnap(ctx, w)
	return base
}

// workerSnapConfirmsAck reports whether a worker's local transcript snapshot
// proves that ack's prompt was consumed. Trigger-ID content matching
// (userMsgMatchesAnyTrigger, matching "ref #t..." carried by follow-ups) is
// checked first so a skewed count or shifted tail window still confirms
// consumption; monotonic userCount growth is checked second while skipping
// messages that clearly belong to another Collie trigger batch.
func workerSnapConfirmsAck(snap workerTranscriptSnap, ack pendingWorkerDelivery) (string, bool) {
	if !snap.hasTranscript {
		return "", false
	}
	if len(ack.triggerIDs) > 0 {
		for i := len(snap.recentUsers) - 1; i >= 0; i-- {
			if userMsgMatchesAnyTrigger(snap.recentUsers[i].text, ack.triggerIDs) {
				return "transcript-id", true
			}
		}
	}
	if snap.userCount > ack.preUserCnt {
		promptCarriesTriggerID := len(ack.triggerIDs) > 0 && userMsgMatchesAnyTrigger(ack.prompt, ack.triggerIDs)
		if !promptCarriesTriggerID || len(snap.recentUsers) == 0 {
			return "transcript-count", true
		}
		for i := len(snap.recentUsers) - 1; i >= 0; i-- {
			u := snap.recentUsers[i]
			if u.seq <= ack.preUserCnt {
				break
			}
			if !looksLikeOtherCollieBatch(u.text, ack.triggerIDs) {
				return "transcript-count", true
			}
		}
	}
	return "", false
}

func (sp *Super) lastAssistant(ctx context.Context, w *Worker) string {
	var base workerTurnBaseline
	if sp != nil && w != nil {
		sp.mu.Lock()
		base = sp.workerBaseline[w.Name]
		sp.mu.Unlock()
	}
	txt, _, _, _ := sp.lastAssistantWithBaseline(ctx, w, base, false)
	return txt
}

func (sp *Super) lastAssistantWithBaseline(ctx context.Context, w *Worker, base workerTurnBaseline, allowFlushRetry bool) (string, bool, string, int64) {
	txt, ok, tid, sat, _, _ := sp.lastAssistantWithReportCheck(ctx, w, base, time.Time{}, time.Time{}, allowFlushRetry)
	return txt, ok, tid, sat
}

func (sp *Super) lastAssistantWithReportCheck(ctx context.Context, w *Worker, base workerTurnBaseline, reportAt, turnAt time.Time, allowFlushRetry bool) (string, bool, string, int64, bool, bool) {
	out := sp.inspectWorkerTurnOutcome(ctx, w, base, reportAt, turnAt, allowFlushRetry)
	return out.summary, out.foundNew, out.newTurnID, out.newAssistantAt, out.hasTranscript, out.txPostReportWorked
}

func (sp *Super) inspectWorkerTurnOutcome(ctx context.Context, w *Worker, base workerTurnBaseline, reportAt, turnAt time.Time, allowFlushRetry bool) workerTurnOutcome {
	if sp == nil || w == nil || sp.s == nil || sp.s.herdr == nil {
		if base.active() {
			return workerTurnOutcome{summary: "(no new output captured for this turn)"}
		}
		return workerTurnOutcome{summary: "(no output captured)"}
	}
	bin := sp.cliBin()
	if !base.active() && !turnAt.IsZero() && sp.s.resolveTranscriptKind(w.Kind) == "claude" {
		// Direct input and monitor notifications can start a Claude turn
		// without a Collie delivery. Use the observed turn as its lower bound.
		base.deliveredAt = turnAt
	}
	if pane, machine := split(w.PaneID); machine != "" {
		// Its transcript lives on that computer: ask its node.
		if c, err := sp.s.herdr.Client(machine); err == nil {
			q := url.Values{}
			if k := strings.TrimSpace(w.Kind); k != "" {
				q.Set("kind", k)
			}
			if sess := strings.TrimSpace(w.Session); sess != "" {
				q.Set("session", sess)
			}
			if !base.deliveredAt.IsZero() {
				q.Set("since_ms", strconv.FormatInt(base.deliveredAt.UnixMilli(), 10))
			}
			if base.lastTurnID != "" {
				q.Set("after_turn", base.lastTurnID)
			}
			if base.lastAssistantAt > 0 {
				q.Set("after_ms", strconv.FormatInt(base.lastAssistantAt, 10))
			}
			if base.lastActivityAt > 0 {
				q.Set("after_activity_ms", strconv.FormatInt(base.lastActivityAt, 10))
			}
			if base.msgCount > 0 {
				q.Set("after_count", strconv.Itoa(base.msgCount))
			}
			if base.rawAssistantCount > 0 {
				q.Set("after_raw_assistant", strconv.Itoa(base.rawAssistantCount))
			}
			u := "http://node/api/panes/" + url.PathEscape(pane) + "/last"
			if enc := q.Encode(); enc != "" {
				u += "?" + enc
			}
			fetch := func() workerTurnOutcome {
				req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
				resp, err := c.Do(req)
				if err != nil {
					return workerTurnOutcome{}
				}
				var out struct {
					Text              string `json:"text"`
					TurnID            string `json:"turn_id"`
					StartedAt         int64  `json:"started_at"`
					Stale             bool   `json:"stale"`
					HasTranscript     bool   `json:"has_transcript"`
					HasActivity       bool   `json:"has_activity"`
					HasUserTurn       bool   `json:"has_user_turn"`
					ThoughtCount      int    `json:"thought_count"`
					ToolCount         int    `json:"tool_count"`
					AskCount          int    `json:"ask_count"`
					RawAssistant      bool   `json:"raw_assistant"`
					LastTool          string `json:"last_tool"`
					LastInterim       string `json:"last_interim"`
					ActivityAt        int64  `json:"activity_at"`
					ActivityTurnID    string `json:"activity_turn_id"`
					MsgCount          int    `json:"msg_count"`
					UserCount         int    `json:"user_count"`
					RawAssistantCount int    `json:"raw_assistant_count"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&out)
				resp.Body.Close()
				res := workerTurnOutcome{
					newTurnID:      out.TurnID,
					newAssistantAt: out.StartedAt,
					hasTranscript:  out.HasTranscript,
					activity: workerTurnActivity{
						hasActivity:       out.HasActivity,
						hasUserTurn:       out.HasUserTurn,
						thoughts:          out.ThoughtCount,
						tools:             out.ToolCount,
						asks:              out.AskCount,
						rawAssistant:      out.RawAssistant,
						lastTool:          out.LastTool,
						lastInterim:       out.LastInterim,
						latestTurnID:      out.ActivityTurnID,
						latestAt:          out.ActivityAt,
						msgCount:          out.MsgCount,
						userCount:         out.UserCount,
						rawAssistantCount: out.RawAssistantCount,
					},
				}
				if out.Text != "" {
					res.summary = clipWorkerTurnSummary(out.Text, w.Name, bin, "")
					res.foundNew = true
				}
				return res
			}
			res := fetch()
			if res.foundNew {
				return res
			}
			if allowFlushRetry && base.active() {
				if grace := sp.flushGrace(); grace > 0 {
					select {
					case <-ctx.Done():
					case <-time.After(grace):
						res = fetch()
						if res.foundNew {
							return res
						}
					}
				}
			}
			if base.active() || res.hasTranscript {
				res.summary = "(no new output captured for this turn)"
				return res
			}
		}
	} else if w.PaneID != "" {
		var info struct {
			Agent agentDetail `json:"agent"`
		}
		target := w.PaneID
		if target == "" {
			target = w.Name
		}
		var lastRes workerTurnOutcome
		if sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": target}, &info) == nil {
			if (info.Agent.Agent == nil || strings.TrimSpace(*info.Agent.Agent) == "") && w.Kind != "" {
				k := w.Kind
				info.Agent.Agent = &k
			}
			if w.Session != "" && (info.Agent.Session == nil || sessionID(info.Agent.Session.Kind, info.Agent.Session.Value) != w.Session) {
				info.Agent.Session = &struct {
					Kind  string `json:"kind"`
					Value string `json:"value"`
				}{Kind: "id", Value: w.Session}
			}
			authOpts := sp.workerAuthDetectOptions(w)
			sp.mu.Lock()
			retrySentAt := sp.workerRetrySentAt[w.Name]
			reportDone := false
			if sp.st != nil {
				if liveW := sp.st.Workers[w.Name]; liveW != nil {
					reportDone = sp.workerReportDoneActiveLocked(liveW)
				}
			}
			if !reportDone {
				reportDone = sp.workerReportDoneActiveLocked(w)
			}
			sp.mu.Unlock()
			readLocal := func() workerTurnOutcome {
				tr := sp.lockWorkerTranscript(*w, w.PaneID, info.Agent)
				defer sp.transcriptsMu.Unlock()
				if tr == nil {
					return workerTurnOutcome{}
				}
				tr.update()
				msgs := tr.view()
				turnEnded := tr.turnEndClean && tr.turnEndUserCount == tr.userCount && (tr.userCount > 0 || tr.sawExplicitTurnEnd)
				worked := !reportAt.IsZero() && transcriptHasPostReportWorkWithTurnState(msgs, reportAt, turnAt, turnEnded)
				cleanLocal, cleanSum := workerTranscriptTailIsClean(msgs, base, turnAt, retrySentAt, reportAt, reportDone, worked, turnEnded, authOpts)
				act := selectTurnActivityAfterBaseline(msgs, tr, base)
				txt, tid, sat, bgReply, errReply, ok := selectAssistantAfterBaselineWithMeta(msgs, base)
				if ok && bgReply && !errReply {
					act.bgReplyOnly = true
				}
				res := workerTurnOutcome{
					hasTranscript:        true,
					cleanLocalTranscript: cleanLocal,
					cleanLocalSummary:    cleanSum,
					txPostReportWorked:   worked,
					activity:             act,
				}
				if ok {
					res.summary = clipWorkerTurnSummary(txt, w.Name, bin, tr.path)
					res.foundNew = true
					res.newTurnID = tid
					res.newAssistantAt = sat
				}
				return res
			}
			lastRes = readLocal()
			if lastRes.foundNew {
				return lastRes
			}
			if lastRes.hasTranscript && allowFlushRetry && base.active() {
				if grace := sp.flushGrace(); grace > 0 {
					select {
					case <-ctx.Done():
					case <-time.After(grace):
						lastRes = readLocal()
						if lastRes.foundNew {
							return lastRes
						}
					}
				}
			}
		}
		if (base.active() && (lastRes.hasTranscript || base.resumed)) || lastRes.activity.hasBackground || (lastRes.hasTranscript && lastRes.activity.hasActivity) {
			// Do not fall back to raw terminal lines when a transcript exists or the
			// session was resumed: the screen still holds previous-turn output.
			lastRes.summary = "(no new output captured for this turn)"
			return lastRes
		}
		if res, err := sp.s.herdr.Read(ctx, w.PaneID, "detection", "text", 0); err == nil {
			lastRes.summary = tailLines(res.Text, 14)
			lastRes.foundNew = true
			return lastRes
		}
	}
	if base.active() {
		return workerTurnOutcome{summary: "(no new output captured for this turn)"}
	}
	return workerTurnOutcome{summary: "(no output captured)"}
}

// screenHasUnsentPrompt detects whether a delivered prompt was pasted into the
// agent's composer box without being submitted (Enter swallowed), without ever
// matching empty/placeholder prompt text.
func screenHasUnsentPrompt(screen, prompt string) bool {
	if screenHasUnsentPasteBanner(screen) {
		return true
	}
	activeLines, _ := activeComposerLines(screen)
	if len(activeLines) == 0 {
		return false
	}
	first := strings.TrimSpace(firstLine(prompt))
	runes := []rune(first)
	if len(runes) > 16 {
		runes = runes[:16]
	}
	snippet := strings.TrimSpace(string(runes))
	if len([]rune(snippet)) >= 6 {
		for _, l := range activeLines {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "›") || strings.HasPrefix(t, "❯") || strings.HasPrefix(t, ">") {
				if strings.Contains(t, snippet) {
					return true
				}
			}
		}
	}
	return false
}

// verifyWorkerPendingAck checks whether a delivered prompt was actually picked
// up by the worker. Consumption is confirmed via transcript content matching
// (trigger IDs) or monotonic user count; if Enter was swallowed it sends a
// single Enter; if the composer is already empty it grants a short grace window
// (~14s) for delayed transcript flush / mid-turn transitions and re-checks the
// transcript once more right before re-delivering (up to 2 times); otherwise it
// alerts the router instead of silently dropping work.
func (sp *Super) verifyWorkerPendingAck(ctx context.Context, obs workerObservation, ack pendingWorkerDelivery, a liveAgent) {
	if sp == nil || sp.s == nil || sp.s.herdr == nil {
		return
	}
	currentLocked := func() (*Worker, pendingWorkerDelivery) {
		w := sp.observedWorkerLocked(obs)
		cur, ok := sp.workerPendingAck[obs.name]
		if w == nil || !ok || !cur.deliveredAt.Equal(ack.deliveredAt) ||
			cur.paneID != ack.paneID || cur.prompt != ack.prompt {
			return nil, pendingWorkerDelivery{}
		}
		return w, cur
	}
	sp.mu.Lock()
	w, _ := currentLocked()
	pane := firstNonEmpty(a.Pane, ack.paneID, obs.paneID)
	if sp.isHubUpdatingLocked() || w == nil || pane == "" || (obs.paneID != "" && obs.paneID != pane) || (ack.paneID != "" && ack.paneID != pane) {
		sp.mu.Unlock()
		return
	}
	snapshot := *cloneWorker(w)
	base := sp.workerBaseline[w.Name]
	sp.hubDeliveries++
	sp.mu.Unlock()
	defer sp.finishHubDelivery()

	clearAck := func() {
		sp.mu.Lock()
		if w, _ := currentLocked(); w != nil {
			delete(sp.workerPendingAck, obs.name)
		}
		sp.mu.Unlock()
	}
	canSend := func() bool {
		sp.mu.Lock()
		defer sp.mu.Unlock()
		w, _ := currentLocked()
		return w != nil && !probeExpired(ctx) && !sp.isHubUpdatingLocked() && !sp.st.Settings.Paused
	}
	now := sp.now()
	_, machine := split(pane)
	isLocal := machine == ""

	checkConsumed := func() (reason string, ok bool, hasTranscript bool) {
		if isLocal {
			_, snap := sp.readLocalWorkerTranscriptSnap(ctx, &snapshot)
			reason, ok := workerSnapConfirmsAck(snap, ack)
			return reason, ok, snap.hasTranscript
		}
		// Remote worker: if post-baseline assistant output or turn activity already arrived, it was consumed.
		out := sp.inspectWorkerTurnOutcome(ctx, &snapshot, base, time.Time{}, time.Time{}, false)
		if out.foundNew || out.activity.hasUserTurn || out.activity.hasActivity {
			return "remote-assistant", true, false
		}
		return "", false, false
	}

	// 1. Transcript consumption check (trigger ID content match first, then userCount).
	reason, ok, hasTranscript := checkConsumed()
	if ok {
		log.Printf("worker %s: delivery acked (%s): triggers=%v pane=%s attempt=%d", obs.name, reason, ack.triggerIDs, pane, ack.attempts)
		clearAck()
		return
	}
	txBacked := hasTranscript || ack.preUserCnt > 0

	// 2. Inspect detection screen to distinguish auth walls, fatal API errors, working/dialog, unsent composer text, or dropped brief.
	rr, err := sp.s.herdr.Read(ctx, pane, "detection", "text", 0)
	if err != nil {
		return
	}
	wall, hasWall, stopLine := inspectWorkerScreen(rr.Text, "", sp.workerAuthDetectOptions(&snapshot, ack.prompt))
	if hasWall {
		if canSend() {
			sp.failWorkerCLIAuthWall(obs, wall)
		}
		return
	}
	hasUnsent := screenHasUnsentPrompt(rr.Text, ack.prompt)
	// If the composer still visibly holds our prompt, press Enter before treating
	// any error line in the scrollback as this delivery's outcome: a retryable
	// stop line may just be an earlier turn's error that has not scrolled away.
	sendEnterIfUnsent := func() bool {
		if !hasUnsent || ack.enterSent || !canSend() {
			return false
		}
		if e := sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": pane, "keys": []string{"enter"}}, nil); e != nil {
			return false
		}
		log.Printf("worker %s: detected unsent prompt in composer on %s; sent enter", obs.name, pane)
		sp.mu.Lock()
		if w, cur := currentLocked(); w != nil {
			cur.enterSent = true
			cur.deliveredAt = now
			cur.emptyGraceUntil = time.Time{}
			sp.workerPendingAck[obs.name] = cur
		}
		sp.mu.Unlock()
		return true
	}
	if stopLine != "" {
		errInfo := classifyWorkerAPIError(stopLine)
		if errInfo.Message != "" {
			if errInfo.Retryable && sendEnterIfUnsent() {
				return
			}
			errInfo = sp.enrichWorkerAPIError(&snapshot, errInfo)
			sp.mu.Lock()
			if w, _ := currentLocked(); w != nil {
				sp.handleWorkerAPIErrorLocked(w, errInfo, "")
			}
			sp.mu.Unlock()
			return
		}
	}
	if screenAsks(rr.Text) {
		log.Printf("worker %s: delivery ack deferred (dialog): triggers=%v pane=%s attempt=%d", obs.name, ack.triggerIDs, pane, ack.attempts)
		sp.s.herdr.invalidateScreenProbe(pane)
		return
	}
	if screenLooksActivelyWorking(rr.Text) {
		if !isLocal || !txBacked {
			clearAck()
			return
		}
		log.Printf("worker %s: delivery ack deferred (screen-active, awaiting transcript): triggers=%v pane=%s attempt=%d", obs.name, ack.triggerIDs, pane, ack.attempts)
		return
	}
	if sendEnterIfUnsent() {
		return
	}

	// 3. Ambiguous empty-composer mid-turn window: when the composer has already
	// cleared (!hasUnsent), keep ack armed for a grace window (~14s) so delayed
	// transcript writes can confirm consumption before we re-deliver.
	if !hasUnsent {
		if grace := sp.ackEmptyGrace(); grace > 0 {
			if ack.emptyGraceUntil.IsZero() {
				until := now.Add(grace)
				log.Printf("worker %s: composer empty without transcript confirmation yet; deferring re-delivery for %s (triggers=%v)",
					obs.name, grace, ack.triggerIDs)
				sp.mu.Lock()
				if w, cur := currentLocked(); w != nil {
					cur.emptyGraceUntil = until
					sp.workerPendingAck[obs.name] = cur
				}
				sp.mu.Unlock()
				return
			}
			if now.Before(ack.emptyGraceUntil) {
				return
			}
		}
	}

	// 4. Final transcript refresh right before re-delivering via herdr.Prompt.
	if reason, ok, _ := checkConsumed(); ok {
		log.Printf("worker %s: delivery acked before retry (%s): triggers=%v pane=%s attempt=%d", obs.name, reason, ack.triggerIDs, pane, ack.attempts)
		clearAck()
		return
	}

	if !canSend() {
		return
	}
	if ack.attempts < 2 {
		stuckPaste := screenHasUnsentPasteBanner(rr.Text)
		sp.mu.Lock()
		circuitOpen := sp.isPaneDeliveryCircuitOpenLocked(pane)
		if stuckPaste || circuitOpen {
			if w, _ := currentLocked(); w != nil && !probeExpired(ctx) {
				delete(sp.workerPendingAck, w.Name)
				if sp.paneDeliveryBackoff == nil {
					sp.paneDeliveryBackoff = map[string]*panePromptBackoff{}
				}
				st := sp.paneDeliveryBackoff[pane]
				if st == nil {
					st = &panePromptBackoff{paneID: pane}
					sp.paneDeliveryBackoff[pane] = st
				}
				reason := "unsent paste stuck in worker composer after Enter"
				if !stuckPaste {
					reason = "worker delivery circuit open while awaiting ACK"
				}
				sp.openPaneDeliveryCircuitLocked(w.Name, pane, st, rr.Text, stuckPaste, reason, now)
			}
			sp.mu.Unlock()
			sp.flush()
			return
		}
		sp.mu.Unlock()

		pctx, pcancel := sp.deliveryPromptContext(ctx)
		e := sp.s.herdr.Prompt(pctx, pane, ack.prompt)
		pcancel()
		if e == nil {
			sp.recordPaneDeliverySuccess(pane)
			retryAt := sp.now()
			log.Printf("worker %s: prompt appeared unconsumed after %s; re-delivered (attempt %d/2)", obs.name, retryAt.Sub(ack.deliveredAt).Round(time.Millisecond), ack.attempts+1)
			sp.mu.Lock()
			if w, cur := currentLocked(); w != nil {
				cur.attempts++
				cur.enterSent = false
				cur.emptyGraceUntil = time.Time{}
				cur.deliveredAt = retryAt
				sp.workerPendingAck[obs.name] = cur
				if b, ok := sp.workerBaseline[obs.name]; ok {
					b.deliveredAt = retryAt
					sp.workerBaseline[obs.name] = b
				}
				sp.workerPromptAt[obs.name] = retryAt
			}
			sp.mu.Unlock()
			return
		}
		sp.recordPaneDeliveryError(ctx, obs.name, pane, &a, e, sp.now())
	}
	// Retries exhausted without confirmation. Alert only while this delivery
	// still belongs to the observed worker and turn.
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if w, _ := currentLocked(); w != nil && !probeExpired(ctx) {
		delete(sp.workerPendingAck, w.Name)
		log.Printf("worker %s: prompt still unconsumed after retries on %s", w.Name, pane)
		sp.ingestWorkerTriggerLocked(w, workerTriggerError,
			formatWorkerPromptRetryExhaustedTrigger(w.Name, ack.attempts), "重试后任务仍未启动")
	}
}

func formatWorkerPromptRetryExhaustedTrigger(workerName string, attempts int) string {
	return fmt.Sprintf("worker %s did not start after %d prompt retries; inspect or resend.", workerName, attempts)
}
