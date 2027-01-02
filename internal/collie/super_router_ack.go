package collie

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ---------------------------------------------------------------- router micro-status

const routerActivityRetrying = "retrying"

func (sp *Super) hasQueuedRouterChatLocked() bool {
	now := sp.now()
	for _, t := range sp.st.Triggers {
		if t.Status == "queued" && t.Source == "chat" && !sp.isChatDeleteHeldLocked(t, now) && (len(t.Targets) == 0 || slices.Contains(t.Targets, routerName)) {
			return true
		}
	}
	return false
}

type pendingRouterDelivery struct {
	Seq             uint64    `json:"seq"`
	DeliveredAt     time.Time `json:"delivered_at"`
	PaneID          string    `json:"pane_id"`
	Kind            string    `json:"kind"`
	Session         string    `json:"session"`
	Prompt          string    `json:"prompt"`
	TriggerIDs      []string  `json:"trigger_ids"`
	PreUserCnt      int       `json:"pre_user_cnt"`
	WasMidTurn      bool      `json:"was_mid_turn"`
	MidTurnSettled  bool      `json:"mid_turn_settled"`
	ObservedWorking bool      `json:"observed_working"`
	EnterSent       bool      `json:"enter_sent"`
	Attempts        int       `json:"attempts"`
}

const (
	defaultRouterAckDelay    = 5 * time.Second
	maxRouterDeliveryRetries = 2
)

func (sp *Super) routerAckWait() time.Duration {
	if sp != nil && sp.routerAckDelay > 0 {
		return sp.routerAckDelay
	}
	return defaultRouterAckDelay
}

type routerUserMsg struct {
	seq       int
	text      string
	startedAt int64
}

type routerTranscriptSnap struct {
	hasTranscript  bool
	userCount      int
	userCountExact bool
	recentUsers    []routerUserMsg
}

func (sp *Super) loadRouterTranscript(srv *Server, kind, sess, pane, routerDir string) ([]*Message, int, bool) {
	msgs, userCount, _, ok := sp.loadRouterTranscriptDetailed(srv, kind, sess, pane, routerDir)
	return msgs, userCount, ok
}

func (sp *Super) loadRouterTranscriptDetailed(srv *Server, kind, sess, pane, routerDir string) ([]*Message, int, bool, bool) {
	snap := sp.loadRouterTranscriptSnapshot(srv, kind, sess, pane, routerDir)
	return snap.msgs, snap.userCount, snap.exact, snap.ok
}

type routerTranscriptSnapshot struct {
	msgs               []*Message
	userCount          int
	exact              bool
	format             string
	turnEndClean       bool
	sawExplicitTurnEnd bool
	ok                 bool
}

func (sp *Super) loadRouterTranscriptSnapshot(srv *Server, kind, sess, pane, routerDir string) routerTranscriptSnapshot {
	if sp == nil || srv == nil {
		return routerTranscriptSnapshot{}
	}
	kind = normalizeRouterLiveKind(kind)
	path, format := srv.findTranscript(kind, "id", sess, pane, routerDir)
	if path == "" && sess != "" {
		path, format = srv.findTranscript(kind, "", "", pane, routerDir)
	}
	if path == "" {
		return routerTranscriptSnapshot{}
	}
	sp.transcriptsMu.Lock()
	defer sp.transcriptsMu.Unlock()
	if sp.transcripts == nil {
		sp.transcripts = map[string]*transcript{}
	}
	ck := "router-act|" + path + "|" + format
	tr := sp.transcripts[ck]
	if tr == nil {
		tr = newTranscript(path, format)
		tr.openTail()
		for k := range sp.transcripts {
			if strings.HasPrefix(k, "router-act|") && k != ck {
				delete(sp.transcripts, k)
			}
		}
		sp.transcripts[ck] = tr
	} else {
		tr.update()
	}
	view := tr.view()
	out := make([]*Message, len(view))
	for i, m := range view {
		if m != nil {
			cp := *m
			out[i] = &cp
		}
	}
	exact := (tr.format == "cursor-store" && tr.storeMod != 0) ||
		(tr.format != "cursor-store" && tr.began == 0 && !tr.partial)
	turnEndClean := tr.turnEndClean && tr.turnEndUserCount > 0 && tr.turnEndUserCount == tr.userCount
	return routerTranscriptSnapshot{
		msgs:               out,
		userCount:          tr.userCount,
		exact:              exact,
		format:             tr.format,
		turnEndClean:       turnEndClean,
		sawExplicitTurnEnd: tr.sawExplicitTurnEnd,
		ok:                 true,
	}
}

func (sp *Super) readRouterTranscriptSnap(srv *Server, kind, sess, pane, routerDir string) routerTranscriptSnap {
	msgs, userCount, exact, ok := sp.loadRouterTranscriptDetailed(srv, kind, sess, pane, routerDir)
	if !ok {
		return routerTranscriptSnap{}
	}
	inView := 0
	for _, m := range msgs {
		if m != nil && m.Kind == "user" {
			inView++
		}
	}
	recent := make([]routerUserMsg, 0, inView)
	seq := userCount - inView
	for _, m := range msgs {
		if m != nil && m.Kind == "user" {
			seq++
			recent = append(recent, routerUserMsg{seq: seq, text: m.Text, startedAt: m.StartedAt})
		}
	}
	return routerTranscriptSnap{
		hasTranscript:  true,
		userCount:      userCount,
		userCountExact: exact,
		recentUsers:    recent,
	}
}

var collieTriggerTagRe = regexp.MustCompile(`#t\d+\b`)

func isTriggerIDChar(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b == '-'
}

func hasTriggerIDMarker(text, triggerID string) bool {
	tid := strings.TrimPrefix(strings.TrimSpace(triggerID), "#")
	if tid == "" || text == "" {
		return false
	}
	needle := "#" + tid
	for off := 0; off < len(text); {
		idx := strings.Index(text[off:], needle)
		if idx < 0 {
			return false
		}
		end := off + idx + len(needle)
		if end == len(text) || !isTriggerIDChar(text[end]) {
			return true
		}
		off = end
	}
	return false
}

func userMsgMatchesAnyTrigger(text string, triggerIDs []string) bool {
	for _, tid := range triggerIDs {
		if hasTriggerIDMarker(text, tid) {
			return true
		}
	}
	return false
}

func looksLikeOtherCollieBatch(text string, wantIDs []string) bool {
	if !collieTriggerTagRe.MatchString(text) {
		return false
	}
	return !userMsgMatchesAnyTrigger(text, wantIDs)
}

func (sp *Super) routerHasCollieReplySinceLocked(since time.Time) bool {
	if since.IsZero() {
		return false
	}
	for i := len(sp.st.Entries) - 1; i >= 0; i-- {
		e := sp.st.Entries[i]
		if e.At.Before(since) {
			break
		}
		if e.Role == "collie" && len(e.SwitchOptions) == 0 && e.Tone != "peer-note" && e.Tone != "quota-switch" {
			return true
		}
	}
	return false
}

// verifyRouterPendingAck verifies that prompts delivered to the router were
// actually consumed into a turn. It returns true when it took a recovery action
// (sent Enter, re-delivered, handed off to error handling, or requeued) so the
// same tick skips overlapping router deliveries.
func (sp *Super) verifyRouterPendingAck(ctx context.Context, live map[string]liveAgent, routerStale bool, now time.Time) bool {
	if sp == nil || sp.s == nil || sp.s.herdr == nil {
		return false
	}
	sp.mu.Lock()
	if len(sp.routerPendingAck) == 0 || sp.st.Settings.Paused || sp.handoverBusyLocked() || sp.dream != nil || sp.isHubUpdatingLocked() {
		sp.mu.Unlock()
		return false
	}
	a, alive := live[routerName]
	if !alive {
		sp.mu.Unlock()
		return false
	}
	pending := append([]pendingRouterDelivery(nil), sp.routerPendingAck...)
	routerDir := sp.routerDir()
	effKind := sp.effectiveRouterSettingsLocked().RouterKind
	restoring := sp.routerRestoredTurn != nil && sp.routerRestoredTurn.hotRestart
	sp.hubDeliveries++
	sp.mu.Unlock()
	defer sp.finishHubDelivery()
	if !sp.agentReadyForAck(ctx, routerName, a, routerStale) {
		return false
	}

	pane := firstNonEmpty(a.Pane, pending[0].PaneID)
	kind := normalizeRouterLiveKind(firstNonEmpty(a.Kind, pending[0].Kind, effKind))
	sess := firstNonEmpty(a.Session, pending[0].Session)
	snap := sp.readRouterTranscriptSnapBounded(ctx, sp.s, kind, sess, pane, routerDir)

	confirmed := make([]string, len(pending))
	claimedSeq := map[int]bool{}
	maxClaimedSeq := 0
	if snap.hasTranscript {
		for i, ack := range pending {
			if len(ack.TriggerIDs) == 0 {
				continue
			}
			minMs := ack.DeliveredAt.Add(-5 * time.Second).UnixMilli()
			for _, u := range snap.recentUsers {
				if u.seq <= ack.PreUserCnt && (u.startedAt == 0 || u.startedAt < minMs) {
					continue
				}
				if userMsgMatchesAnyTrigger(u.text, ack.TriggerIDs) {
					confirmed[i] = "transcript-id"
					claimedSeq[u.seq] = true
					if u.seq > maxClaimedSeq {
						maxClaimedSeq = u.seq
					}
					break
				}
			}
		}
		for i, ack := range pending {
			if confirmed[i] != "" || snap.userCount <= ack.PreUserCnt {
				continue
			}
			matched := false
			for _, u := range snap.recentUsers {
				if u.seq <= ack.PreUserCnt || claimedSeq[u.seq] {
					continue
				}
				if len(ack.TriggerIDs) > 0 && looksLikeOtherCollieBatch(u.text, ack.TriggerIDs) {
					continue
				}
				claimedSeq[u.seq] = true
				if u.seq > maxClaimedSeq {
					maxClaimedSeq = u.seq
				}
				matched = true
				break
			}
			if !matched && len(snap.recentUsers) == 0 {
				matched = true
				if snap.userCount > maxClaimedSeq {
					maxClaimedSeq = snap.userCount
				}
			}
			if matched {
				confirmed[i] = "transcript-count"
			}
		}
	}

	routerWorking := a.Status == "working" && !routerStale
	routerIdle := routerAtIdleBoundary(a.Status, routerStale)

	var due *pendingRouterDelivery
	sp.mu.Lock()
	askPermissions := sp.st.Settings.AskPermissions
	confirmedBySeq := map[uint64]string{}
	for i, ack := range pending {
		reason := confirmed[i]
		txBacked := snap.hasTranscript || ack.PreUserCnt > 0
		if reason == "" {
			if !txBacked && sp.routerHasCollieReplySinceLocked(ack.DeliveredAt) {
				reason = "collie-reply"
			} else if !txBacked && routerWorking && (!ack.WasMidTurn || ack.MidTurnSettled) {
				reason = "working"
			}
		}
		if reason != "" {
			confirmedBySeq[ack.Seq] = reason
			log.Printf("router delivery acked (%s): triggers=%v pane=%s mid_turn=%v attempt=%d elapsed=%s",
				reason, ack.TriggerIDs, firstNonEmpty(pane, ack.PaneID), ack.WasMidTurn, ack.Attempts, now.Sub(ack.DeliveredAt).Round(time.Millisecond))
		}
	}
	kept := sp.routerPendingAck[:0]
	for _, cur := range sp.routerPendingAck {
		if _, ok := confirmedBySeq[cur.Seq]; ok {
			continue
		}
		if maxClaimedSeq > 0 && cur.PreUserCnt < maxClaimedSeq {
			cur.PreUserCnt = maxClaimedSeq
		}
		if routerWorking {
			if !cur.WasMidTurn || cur.MidTurnSettled {
				cur.ObservedWorking = true
			} else {
				// Still finishing the turn that was already active on mid-turn send;
				// defer the idle ack timer until that turn completes.
				cur.DeliveredAt = now
			}
		} else if routerIdle && cur.WasMidTurn {
			cur.MidTurnSettled = true
		}
		kept = append(kept, cur)
	}
	if len(kept) == 0 {
		sp.clearRouterPendingAcksLocked()
	} else {
		sp.routerPendingAck = kept
		if routerIdle {
			wait := sp.routerAckWait()
			for i := range sp.routerPendingAck {
				if now.Sub(sp.routerPendingAck[i].DeliveredAt) >= wait {
					cp := sp.routerPendingAck[i]
					due = &cp
					break
				}
				if restoring {
					break // let the oldest unfinished delivery settle first
				}
			}
		}
	}
	sp.mu.Unlock()

	if due == nil {
		return false
	}
	checkPane := firstNonEmpty(pane, due.PaneID)
	if checkPane == "" {
		return false
	}
	rr, err := sp.s.herdr.Read(ctx, checkPane, "detection", "text", 0)
	if err != nil {
		return false
	}
	wall, hasWall, screenErr := sp.inspectRouterScreen(ctx, checkPane, rr.Text, due.Prompt)
	if hasWall {
		log.Printf("router delivery ack: auth wall on %s (rule=%s); hand off to router error path (triggers=%v)", checkPane, firstNonEmpty(wall.Rule, classifyCLIAuthRule(wall.Reason)), due.TriggerIDs)
		sp.mu.Lock()
		sp.clearRouterPendingAcksLocked()
		sp.mu.Unlock()
		return true
	}
	if screenErr != "" {
		log.Printf("router delivery ack: screen error on %s; hand off to router error path (triggers=%v)", checkPane, due.TriggerIDs)
		sp.mu.Lock()
		sp.clearRouterPendingAcksLocked()
		sp.mu.Unlock()
		return true
	}
	if screenAsks(rr.Text) {
		log.Printf("router delivery ack deferred (dialog): triggers=%v pane=%s mid_turn=%v attempt=%d elapsed=%s",
			due.TriggerIDs, checkPane, due.WasMidTurn, due.Attempts, now.Sub(due.DeliveredAt).Round(time.Millisecond))
		sp.s.herdr.invalidateScreenProbe(checkPane)
		if handled, _ := sp.handleRouterRefusalFallbackDialog(ctx, checkPane, rr.Text, sp.routerScreenOptions(ctx, checkPane, rr.Text, due.Prompt), now); handled {
			return true
		}
		if !askPermissions {
			sp.trustOwnDir(ctx, checkPane)
		}
		return true
	}
	if screenLooksActivelyWorking(rr.Text) {
		dueTxBacked := snap.hasTranscript || due.PreUserCnt > 0
		if !dueTxBacked {
			log.Printf("router delivery acked (screen-active): triggers=%v pane=%s mid_turn=%v attempt=%d elapsed=%s",
				due.TriggerIDs, checkPane, due.WasMidTurn, due.Attempts, now.Sub(due.DeliveredAt).Round(time.Millisecond))
			sp.mu.Lock()
			sp.removeRouterPendingAckLocked(due.Seq)
			sp.mu.Unlock()
			return false
		}
		log.Printf("router delivery ack deferred (screen-active, awaiting transcript): triggers=%v pane=%s mid_turn=%v attempt=%d elapsed=%s",
			due.TriggerIDs, checkPane, due.WasMidTurn, due.Attempts, now.Sub(due.DeliveredAt).Round(time.Millisecond))
		return true
	}
	if screenHasUnsentPrompt(rr.Text, due.Prompt) && !due.EnterSent {
		if e := sp.s.herdr.Call(ctx, "pane.send_keys", map[string]any{"pane_id": checkPane, "keys": []string{"enter"}}, nil); e == nil {
			sentAt := sp.now()
			log.Printf("router delivery send-enter: triggers=%v pane=%s mid_turn=%v attempt=%d elapsed=%s",
				due.TriggerIDs, checkPane, due.WasMidTurn, due.Attempts, now.Sub(due.DeliveredAt).Round(time.Millisecond))
			sp.mu.Lock()
			if idx := sp.findRouterPendingAckLocked(due.Seq); idx >= 0 {
				sp.routerPendingAck[idx].EnterSent = true
				sp.routerPendingAck[idx].DeliveredAt = sentAt
				sp.routerPendingAck[idx].MidTurnSettled = true
			}
			sp.mu.Unlock()
			return true
		}
	}
	if due.Attempts < maxRouterDeliveryRetries {
		stuckPaste := screenHasUnsentPasteBanner(rr.Text)
		sp.mu.Lock()
		circuitAlreadyOpen := sp.isPaneDeliveryCircuitOpenLocked(checkPane)
		timeoutBackingOff := !circuitAlreadyOpen && sp.isPaneDeliveryUnresponsiveForHandoverLocked(checkPane, now)
		if stuckPaste || circuitAlreadyOpen {
			if !sp.removeRouterPendingAckLocked(due.Seq) {
				sp.mu.Unlock()
				return false
			}
			requeued := sp.requeueRouterPendingAckLocked(due, now)
			if sp.paneDeliveryBackoff == nil {
				sp.paneDeliveryBackoff = map[string]*panePromptBackoff{}
			}
			st := sp.paneDeliveryBackoff[checkPane]
			if st == nil {
				st = &panePromptBackoff{paneID: checkPane}
				sp.paneDeliveryBackoff[checkPane] = st
			}
			reason := "unsent paste stuck in composer after Enter"
			if !stuckPaste {
				reason = "delivery circuit open while awaiting ACK"
			}
			sp.openPaneDeliveryCircuitLocked(routerName, checkPane, st, rr.Text, stuckPaste, reason, now)
			sp.mu.Unlock()
			log.Printf("router delivery circuit requeued: triggers=%v requeued=%d pane=%s stuck_paste=%v attempt=%d/%d",
				due.TriggerIDs, requeued, checkPane, stuckPaste, due.Attempts+1, maxRouterDeliveryRetries)
			sp.flush()
			return true
		}
		sp.mu.Unlock()
		if timeoutBackingOff {
			return true
		}
		pctx, pcancel := sp.deliveryPromptContext(ctx)
		e := sp.s.herdr.Prompt(pctx, routerName, due.Prompt)
		if e != nil && routerStale && isAgentBlockedWorkingErr(e) {
			e = sp.s.herdr.PromptPaneDirect(pctx, checkPane, due.Prompt)
		}
		pcancel()
		if e == nil {
			sp.recordPaneDeliverySuccess(checkPane)
			retryAt := sp.now()
			log.Printf("router delivery retry: triggers=%v pane=%s mid_turn=%v attempt=%d/%d elapsed=%s",
				due.TriggerIDs, checkPane, due.WasMidTurn, due.Attempts+1, maxRouterDeliveryRetries, now.Sub(due.DeliveredAt).Round(time.Millisecond))
			sp.mu.Lock()
			if idx := sp.findRouterPendingAckLocked(due.Seq); idx >= 0 {
				cur := &sp.routerPendingAck[idx]
				cur.Attempts++
				cur.EnterSent = false
				cur.DeliveredAt = retryAt
				cur.MidTurnSettled = true
				cur.ObservedWorking = false
				cur.PaneID = checkPane
				if cur.Kind == "" {
					cur.Kind = kind
				}
				if cur.Session == "" {
					cur.Session = sess
				}
			}
			sp.routerStaleWorking = false
			sp.routerIdleScreen = screenMark{}
			sp.mu.Unlock()
			return true
		}
		sp.recordPaneDeliveryError(ctx, routerName, checkPane, &a, e, sp.now())
		sp.mu.Lock()
		openedNow := sp.isPaneDeliveryCircuitOpenLocked(checkPane)
		if openedNow {
			if sp.removeRouterPendingAckLocked(due.Seq) {
				requeued := sp.requeueRouterPendingAckLocked(due, now)
				sp.mu.Unlock()
				log.Printf("router delivery retry tripped circuit and requeued: triggers=%v requeued=%d pane=%s err=%v",
					due.TriggerIDs, requeued, checkPane, e)
				sp.flush()
				return true
			}
		}
		sp.mu.Unlock()
		var he *HerdrError
		if errors.As(e, &he) && (he.Code == "agent_blocked" || he.Code == "agent_not_ready") {
			log.Printf("router delivery retry deferred (%s): triggers=%v pane=%s attempt=%d/%d", he.Code, due.TriggerIDs, checkPane, due.Attempts+1, maxRouterDeliveryRetries)
			return false
		}
		log.Printf("router delivery retry failed: triggers=%v pane=%s attempt=%d/%d err=%v", due.TriggerIDs, checkPane, due.Attempts+1, maxRouterDeliveryRetries, e)
		sp.mu.Lock()
		if idx := sp.findRouterPendingAckLocked(due.Seq); idx >= 0 {
			sp.routerPendingAck[idx].Attempts++
			sp.routerPendingAck[idx].EnterSent = false
			sp.routerPendingAck[idx].DeliveredAt = sp.now()
		}
		sp.mu.Unlock()
		return true
	}

	// Retries exhausted: restore queued triggers and surface an explicit alert in chat:main.
	sp.mu.Lock()
	if !sp.removeRouterPendingAckLocked(due.Seq) {
		sp.mu.Unlock()
		return false
	}
	requeued := sp.requeueRouterPendingAckLocked(due, now)
	log.Printf("router delivery requeued: triggers=%v requeued=%d pane=%s mid_turn=%v attempts=%d elapsed=%s",
		due.TriggerIDs, requeued, checkPane, due.WasMidTurn, due.Attempts, now.Sub(due.DeliveredAt).Round(time.Millisecond))
	text := fmt.Sprintf("Collie 投递消息后连续 %d 次未被终端消费，已将消息放回队列等待重投；可以在终端里检查 Collie 会话，或在 自动化 → 设置 里重启/切换引擎", due.Attempts)
	dup := false
	for i := len(sp.st.Entries) - 1; i >= 0 && i >= len(sp.st.Entries)-6; i-- {
		if e := sp.st.Entries[i]; e.Role == "event" && e.Ref == routerName && e.Tone == "error" && e.Text == text && time.Since(e.At) < 10*time.Minute {
			dup = true
			break
		}
	}
	if !dup {
		e := sp.addEntryLocked("event", mainThread, text, routerName, "error")
		sp.pinEntryChannelLocked(e, sp.resolveTriggersIMChannelLocked(due.TriggerIDs))
	}
	sp.mu.Unlock()
	sp.flush()
	return true
}

func (sp *Super) findRouterPendingAckLocked(seq uint64) int {
	for i := range sp.routerPendingAck {
		if sp.routerPendingAck[i].Seq == seq {
			return i
		}
	}
	return -1
}

func (sp *Super) isTriggerPendingRouterAckLocked(tid string) bool {
	tid = strings.TrimPrefix(strings.TrimSpace(tid), "#")
	if sp == nil || tid == "" {
		return false
	}
	for _, ack := range sp.routerPendingAck {
		for _, id := range ack.TriggerIDs {
			if strings.TrimPrefix(strings.TrimSpace(id), "#") == tid {
				return true
			}
		}
	}
	return false
}

func (sp *Super) removeRouterPendingAckLocked(seq uint64) bool {
	idx := sp.findRouterPendingAckLocked(seq)
	if idx < 0 {
		return false
	}
	sp.routerPendingAck = append(sp.routerPendingAck[:idx], sp.routerPendingAck[idx+1:]...)
	if len(sp.routerPendingAck) == 0 {
		sp.clearRouterPendingAcksLocked()
	}
	return true
}

func (sp *Super) clearRouterPendingAcksLocked() {
	sp.routerPendingAck = nil
	if sp.routerRestoredTurn != nil && sp.routerRestoredTurn.hotRestart {
		sp.routerRestoredTurn = nil
	}
	sp.notifyPendingUpdateWakeLocked()
}

// requeueRouterPendingAckLocked restores an unconsumed pending ACK batch's
// triggers back to the router queue and trims them from the active turn state.
// Caller holds sp.mu and has already removed due from sp.routerPendingAck.
func (sp *Super) requeueRouterPendingAckLocked(due *pendingRouterDelivery, now time.Time) int {
	requeued := sp.requeueTriggersForRouterLocked(due.TriggerIDs)
	sp.settleRunningTimerTriggersLocked(due.TriggerIDs, timerRunStatusFailed, "", now)
	if len(due.TriggerIDs) > 0 && len(sp.routerTurnTriggers) > 0 {
		dropSet := map[string]bool{}
		for _, id := range due.TriggerIDs {
			dropSet[id] = true
			delete(sp.routerTurnDeliverAfter, id)
		}
		rem := sp.routerTurnTriggers[:0]
		for _, id := range sp.routerTurnTriggers {
			if !dropSet[id] {
				rem = append(rem, id)
			}
		}
		sp.routerTurnTriggers = rem
		if len(rem) > 0 {
			hasChat := false
			for _, id := range rem {
				if t := sp.findTriggerLocked(id); t != nil && t.Source == "chat" {
					hasChat = true
					break
				}
			}
			sp.routerAskedChat = hasChat
		}
	}
	if len(sp.routerPendingAck) == 0 && len(sp.routerTurnTriggers) == 0 {
		sp.clearRouterActiveTurnLocked()
	}
	// A consumed batch can share this turn with the requeued batch. Keep its
	// turn open so routerSettled records the outcome and releases recovery.
	sp.saveActiveTurnCheckpointLocked()
	return requeued
}
