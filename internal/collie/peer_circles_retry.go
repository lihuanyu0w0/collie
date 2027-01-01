package collie

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

func (pm *PeerManager) acquireBroadcastRetryLock(broadcastID string) func() {
	pm.mu.Lock()
	if pm.broadcastRetryLocks == nil {
		pm.broadcastRetryLocks = map[string]*broadcastRetryLockEntry{}
	}
	entry := pm.broadcastRetryLocks[broadcastID]
	if entry == nil {
		entry = &broadcastRetryLockEntry{}
		pm.broadcastRetryLocks[broadcastID] = entry
	}
	entry.refs++
	pm.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		pm.mu.Lock()
		entry.refs--
		if entry.refs <= 0 && pm.broadcastRetryLocks[broadcastID] == entry {
			delete(pm.broadcastRetryLocks, broadcastID)
		}
		pm.mu.Unlock()
	}
}

func (pm *PeerManager) allowBroadcastRetry(broadcastID string, now time.Time) (bool, time.Duration) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if pm.broadcastRetryLimiters == nil {
		pm.broadcastRetryLimiters = map[string]*peerAutoSendLimiter{}
	}
	cutoff := now.Add(-peerBroadcastRetryRateWin)
	for k, lim := range pm.broadcastRetryLimiters {
		kept := lim.timestamps[:0]
		for _, ts := range lim.timestamps {
			if ts.After(cutoff) {
				kept = append(kept, ts)
			}
		}
		lim.timestamps = kept
		if len(lim.timestamps) == 0 && k != broadcastID {
			delete(pm.broadcastRetryLimiters, k)
		}
	}
	lim := pm.broadcastRetryLimiters[broadcastID]
	if lim == nil {
		lim = &peerAutoSendLimiter{}
		pm.broadcastRetryLimiters[broadcastID] = lim
	}
	if len(lim.timestamps) >= peerBroadcastRetryRateMax {
		retryAfter := lim.timestamps[0].Add(peerBroadcastRetryRateWin).Sub(now)
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		return false, retryAfter
	}
	lim.timestamps = append(lim.timestamps, now)
	return true, 0
}

func (pm *PeerManager) loadOutboundBroadcastRows(broadcastID string) ([]PeerMessage, error) {
	if pm == nil || pm.db == nil {
		return nil, errors.New("peer db unavailable")
	}
	rows, err := pm.db.Query(`
		SELECT msg_id, peer_id, topic_id, thread, direction, kind, subject, body, in_reply_to, trigger_id, entry_id, status, hop, broadcast_id, meta_json, created_at
		FROM peer_messages
		WHERE broadcast_id = ? AND direction = 'out'
		ORDER BY peer_id ASC, msg_id ASC`, strings.TrimSpace(broadcastID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPeerMessageRows(rows)
}

func (pm *PeerManager) GetBroadcastView(broadcastID string) (*PeerBroadcastView, int, error) {
	broadcastID = strings.TrimSpace(broadcastID)
	if !peerBroadcastIDRe.MatchString(broadcastID) {
		return nil, http.StatusBadRequest, fmt.Errorf("无效的广播 ID %q", broadcastID)
	}
	msgs, err := pm.loadOutboundBroadcastRows(broadcastID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if len(msgs) == 0 {
		return nil, http.StatusNotFound, fmt.Errorf("未找到广播记录 %q", broadcastID)
	}
	peers, _ := pm.ListPeers()
	byID := make(map[string]*Peer, len(peers))
	for _, p := range peers {
		if p != nil {
			byID[p.ID] = p
		}
	}

	first := msgs[0]
	meta := decodePeerBroadcastMetaJSON(first.MetaJSON)
	circleID, circleName := "", ""
	var rawAudience []PeerBroadcastAudience
	if meta != nil && meta.Broadcast != nil {
		circleID = meta.Broadcast.CircleID
		circleName = meta.Broadcast.CircleName
		rawAudience = meta.Broadcast.Audience
	}

	delivered, queued, failed := 0, 0, 0
	recipients := make([]PeerBroadcastRecipientView, 0, len(msgs))
	for _, m := range msgs {
		name := m.PeerID
		hubID := ""
		linkMode := ""
		if p := byID[m.PeerID]; p != nil {
			name = orStr(strings.TrimSpace(p.Name), p.ID)
			hubID = p.HubID
			linkMode = normalizePeerLinkMode(p.LinkMode)
		}
		errTxt := ""
		if mm := decodePeerBroadcastMetaJSON(m.MetaJSON); mm != nil {
			errTxt = mm.Error
		}
		switch m.Status {
		case "delivered":
			delivered++
		case "queued":
			queued++
		case "failed":
			failed++
		}
		recipients = append(recipients, PeerBroadcastRecipientView{
			PeerID:   m.PeerID,
			HubID:    hubID,
			PeerName: name,
			MsgID:    m.MsgID,
			Status:   m.Status,
			LinkMode: linkMode,
			Error:    errTxt,
		})
	}
	createdAt := first.CreatedAt
	retryable := failed > 0 && pm.now().Sub(createdAt) <= peerBroadcastRetryWindow
	return &PeerBroadcastView{
		BroadcastID:    broadcastID,
		CircleID:       circleID,
		CircleName:     orStr(circleName, circleID),
		TopicID:        first.TopicID,
		Kind:           first.Kind,
		Subject:        cleanPeerMessageTitle(first.Subject),
		Body:           cleanPeerMessageBody(first.Body),
		ReplyPolicy:    peerBroadcastReplyPolicy,
		AudienceCount:  len(msgs),
		Audience:       pm.resolveBroadcastAudienceViews(rawAudience, ""),
		Recipients:     recipients,
		DeliveredCount: delivered,
		QueuedCount:    queued,
		FailedCount:    failed,
		Retryable:      retryable,
		CreatedAt:      &createdAt,
	}, http.StatusOK, nil
}

// RetryBroadcast retries ONLY status='failed' recipients of an existing
// broadcast within peerBroadcastRetryWindow (2h), reusing the exact same
// deterministic msg_id per recipient and never touching delivered/queued peers.
// Concurrent retries for the same broadcast_id are serialized per broadcast_id,
// rate-limited, and guarded with atomic `AND status='failed'` transitions.
func (pm *PeerManager) RetryBroadcast(ctx context.Context, broadcastID, masterToken string) (PeerCircleSendResult, int, error) {
	broadcastID = strings.TrimSpace(broadcastID)
	if !peerBroadcastIDRe.MatchString(broadcastID) {
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("无效的广播 ID %q", broadcastID)
	}
	unlock := pm.acquireBroadcastRetryLock(broadcastID)
	defer unlock()

	msgs, err := pm.loadOutboundBroadcastRows(broadcastID)
	if err != nil {
		return PeerCircleSendResult{}, http.StatusInternalServerError, err
	}
	if len(msgs) == 0 {
		return PeerCircleSendResult{}, http.StatusNotFound, fmt.Errorf("未找到广播记录 %q", broadcastID)
	}

	first := msgs[0]
	now := pm.now()
	if now.Sub(first.CreatedAt) > peerBroadcastRetryWindow {
		return PeerCircleSendResult{}, http.StatusGone, fmt.Errorf("广播局部重试窗口（2 小时）已过，请重新发起广播并确认")
	}

	if kindLabel, leaked := detectOutboundSecretLeak(first.Subject+"\n"+first.Body, pm.secrets, masterToken); leaked {
		logOutboundDLPBlocked("peer:circle_retry", kindLabel, broadcastID)
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("出站安全拦截：检测到疑似%s，已阻止重试", kindLabel)
	}

	meta := decodePeerBroadcastMetaJSON(first.MetaJSON)
	var bcMeta *PeerBroadcastMeta
	if meta != nil && meta.Broadcast != nil {
		cp := *meta.Broadcast
		bcMeta = &cp
	} else {
		bcMeta = &PeerBroadcastMeta{
			ID:          broadcastID,
			CircleID:    "circle",
			CircleName:  "狗友圈",
			ReplyPolicy: peerBroadcastReplyPolicy,
			AudienceCnt: len(msgs),
		}
	}

	peers, err := pm.ListPeers()
	if err != nil {
		return PeerCircleSendResult{}, http.StatusInternalServerError, err
	}
	byID := make(map[string]*Peer, len(peers))
	for _, p := range peers {
		if p != nil {
			byID[p.ID] = p
		}
	}

	type failedItem struct {
		rowIdx int
		msg    PeerMessage
		peer   *Peer
	}
	var toRetry []failedItem
	results := make([]PeerBroadcastRecipientView, len(msgs))
	for i, m := range msgs {
		p := byID[m.PeerID]
		name := m.PeerID
		hubID := ""
		linkMode := ""
		if p != nil {
			name = orStr(strings.TrimSpace(p.Name), p.ID)
			hubID = p.HubID
			linkMode = normalizePeerLinkMode(p.LinkMode)
		}
		errTxt := ""
		if mm := decodePeerBroadcastMetaJSON(m.MetaJSON); mm != nil {
			errTxt = mm.Error
		}
		results[i] = PeerBroadcastRecipientView{
			PeerID:   m.PeerID,
			HubID:    hubID,
			PeerName: name,
			MsgID:    m.MsgID,
			Status:   m.Status,
			LinkMode: linkMode,
			Error:    errTxt,
		}
		if m.Status == "failed" {
			toRetry = append(toRetry, failedItem{rowIdx: i, msg: m, peer: p})
		}
	}

	if len(toRetry) == 0 {
		delivered, queued := 0, 0
		for _, r := range results {
			if r.Status == "delivered" {
				delivered++
			} else if r.Status == "queued" {
				queued++
			}
		}
		return PeerCircleSendResult{
			OK:             true,
			BroadcastID:    broadcastID,
			CircleID:       bcMeta.CircleID,
			CircleName:     bcMeta.CircleName,
			TopicID:        first.TopicID,
			Kind:           first.Kind,
			Subject:        first.Subject,
			DeliveredCount: delivered,
			QueuedCount:    queued,
			FailedCount:    0,
			RetriedCount:   0,
			Recipients:     results,
			EntryID:        first.EntryID,
		}, http.StatusOK, nil
	}

	if allowed, retryAfter := pm.allowBroadcastRetry(broadcastID, now); !allowed {
		retrySec := int((retryAfter + time.Second - 1) / time.Second)
		if retrySec < 1 {
			retrySec = 1
		}
		return PeerCircleSendResult{}, http.StatusTooManyRequests, &peerAutoSendRateLimitError{
			code:          peerErrCodeAutoSendRateLimited,
			retryAfterSec: retrySec,
			msg:           fmt.Sprintf("该广播局部重试过于频繁（过去 %s 已重试 %d 次），请 %s 后再试", formatPeerDurationZH(peerBroadcastRetryRateWin), peerBroadcastRetryRateMax, formatPeerDurationZH(retryAfter)),
		}
	}

	baseMetaJSON := encodePeerBroadcastMetaJSON(bcMeta, "", "")
	avatarSnap := pm.localAssistantAvatar()
	sentAtStr := now.Format(time.RFC3339)

	sem := make(chan struct{}, peerBroadcastFanoutWorkers)
	var wg sync.WaitGroup
	for _, item := range toRetry {
		wg.Add(1)
		go func(it failedItem) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if it.peer == nil {
				results[it.rowIdx].Status = "failed"
				results[it.rowIdx].Error = "好友已移除"
				return
			}
			if it.peer.Status != "active" {
				results[it.rowIdx].Status = "failed"
				results[it.rowIdx].Error = "好友当前状态不可发信（" + it.peer.Status + "）"
				return
			}
			env := PeerInboxPayload{
				MsgID:     it.msg.MsgID, // exact deterministic msg_id preserved
				TopicID:   it.msg.TopicID,
				Kind:      it.msg.Kind,
				Hop:       1,
				Subject:   it.msg.Subject,
				Body:      it.msg.Body,
				SentAt:    sentAtStr,
				Avatar:    avatarSnap,
				Broadcast: bcMeta,
			}
			results[it.rowIdx] = pm.deliverOneBroadcastRecipient(ctx, it.peer, env, baseMetaJSON, now)
		}(item)
	}
	wg.Wait()

	for _, item := range toRetry {
		r := results[item.rowIdx]
		if r.Status == "queued" {
			// enqueueOutboxInbox already upgraded status='failed'->'queued' atomically.
			continue
		}
		rowMeta := baseMetaJSON
		if r.Status == "failed" && r.Error != "" {
			rowMeta = encodePeerBroadcastMetaJSON(bcMeta, "", r.Error)
		}
		// Strictly guard status transitions so a late failure never overwrites
		// a recipient already marked delivered or queued.
		_, _ = pm.db.Exec(`UPDATE peer_messages SET status=?, meta_json=? WHERE msg_id=? AND status='failed'`, r.Status, rowMeta, item.msg.MsgID)
	}

	// Re-read authoritative DB state so returned summary & timeline receipt
	// never regress against concurrent deliveries or ACKs.
	if freshMsgs, ferr := pm.loadOutboundBroadcastRows(broadcastID); ferr == nil && len(freshMsgs) == len(results) {
		freshByID := make(map[string]PeerMessage, len(freshMsgs))
		for _, fm := range freshMsgs {
			freshByID[fm.MsgID] = fm
		}
		for i := range results {
			if fm, ok := freshByID[results[i].MsgID]; ok {
				results[i].Status = fm.Status
				if fm.Status != "failed" {
					results[i].Error = ""
				} else if mm := decodePeerBroadcastMetaJSON(fm.MetaJSON); mm != nil {
					results[i].Error = mm.Error
				}
			}
		}
	}

	delivered, queued, failed := 0, 0, 0
	for _, r := range results {
		switch r.Status {
		case "delivered":
			delivered++
		case "queued":
			queued++
		default:
			failed++
		}
	}

	// Refresh consolidated main-chat event entry if present.
	if first.EntryID != "" && pm.sp != nil {
		tone := "done"
		if failed > 0 {
			tone = "blocked"
		}
		receipt := formatPeerBroadcastOutboundReceipt(bcMeta.CircleName, first.Kind, first.Subject, delivered, queued, failed, false)
		pm.sp.mu.Lock()
		if e := pm.sp.findEntryLocked(first.EntryID); e != nil && e.Ref == "peer-bc:"+broadcastID {
			e.Text = receipt
			e.Tone = tone
			pm.sp.changedLocked()
		}
		pm.sp.mu.Unlock()
		pm.sp.flush()
	}
	pm.invalidateSummaryCache()
	pm.notifyChanged()

	return PeerCircleSendResult{
		OK:             true,
		BroadcastID:    broadcastID,
		CircleID:       bcMeta.CircleID,
		CircleName:     bcMeta.CircleName,
		TopicID:        first.TopicID,
		Kind:           first.Kind,
		Subject:        first.Subject,
		DeliveredCount: delivered,
		QueuedCount:    queued,
		FailedCount:    failed,
		RetriedCount:   len(toRetry),
		Recipients:     results,
		EntryID:        first.EntryID,
	}, http.StatusOK, nil
}
