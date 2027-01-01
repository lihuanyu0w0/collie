package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// allowCircleAutoSend atomically checks the circle-level auto-send rate limit
// (4 / 10m) AND every active recipient's individual auto-send quota before
// recording any timestamps, so a rejection never burns partial quotas.
func (pm *PeerManager) allowCircleAutoSend(circleID string, peerIDs []string, now time.Time) (bool, time.Duration, string) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	if pm.circleAutoSendLimiters == nil {
		pm.circleAutoSendLimiters = map[string]*peerAutoSendLimiter{}
	}
	cLim := pm.circleAutoSendLimiters[circleID]
	if cLim == nil {
		cLim = &peerAutoSendLimiter{}
		pm.circleAutoSendLimiters[circleID] = cLim
	}
	cCutoff := now.Add(-peerCircleAutoSendWindow)
	cKept := cLim.timestamps[:0]
	for _, ts := range cLim.timestamps {
		if ts.After(cCutoff) {
			cKept = append(cKept, ts)
		}
	}
	cLim.timestamps = cKept
	if len(cLim.timestamps) >= peerCircleAutoSendMax {
		retryAfter := cLim.timestamps[0].Add(peerCircleAutoSendWindow).Sub(now)
		if retryAfter < time.Second {
			retryAfter = time.Second
		}
		return false, retryAfter, fmt.Sprintf("已触发狗友圈免确认广播防刷屏保护：过去 %s 内该圈子自动广播已达上限（%d 次），请 %s 后重试或通过批量审批卡手动确认",
			formatPeerDurationZH(peerCircleAutoSendWindow), peerCircleAutoSendMax, formatPeerDurationZH(retryAfter))
	}

	pWin, pMax := pm.autoSendLimitParamsLocked()
	pCutoff := now.Add(-pWin)
	if pm.autoSendLimiters == nil {
		pm.autoSendLimiters = map[string]*peerAutoSendLimiter{}
	}
	for _, pid := range peerIDs {
		lim := pm.autoSendLimiters[pid]
		if lim == nil {
			continue
		}
		kept := lim.timestamps[:0]
		for _, ts := range lim.timestamps {
			if ts.After(pCutoff) {
				kept = append(kept, ts)
			}
		}
		lim.timestamps = kept
		if len(lim.timestamps) >= pMax {
			retryAfter := lim.timestamps[0].Add(pWin).Sub(now)
			if retryAfter < time.Second {
				retryAfter = time.Second
			}
			return false, retryAfter, fmt.Sprintf("成员 %s 已达免确认发信频控上限（%d 次 / %s），本次广播已暂停免确认直发；请 %s 后重试或通过审批卡手动确认",
				pid, pMax, formatPeerDurationZH(pWin), formatPeerDurationZH(retryAfter))
		}
	}

	cLim.timestamps = append(cLim.timestamps, now)
	for _, pid := range peerIDs {
		lim := pm.autoSendLimiters[pid]
		if lim == nil {
			lim = &peerAutoSendLimiter{}
			pm.autoSendLimiters[pid] = lim
		}
		lim.timestamps = append(lim.timestamps, now)
	}
	return true, 0, ""
}

// ---------------------------------------------------------------- fan-out broadcast & targeted retry

func (pm *PeerManager) deliverOneBroadcastRecipient(ctx context.Context, p *Peer, env PeerInboxPayload, metaJSON string, now time.Time) PeerBroadcastRecipientView {
	recView := PeerBroadcastRecipientView{
		PeerID:   p.ID,
		HubID:    p.HubID,
		PeerName: orStr(strings.TrimSpace(p.Name), p.ID),
		MsgID:    env.MsgID,
		LinkMode: normalizePeerLinkMode(p.LinkMode),
	}
	thread := "peer:" + p.ID + ":" + env.TopicID
	wireEnv := env
	usedFallback := false
	if p.ProtocolVer < peerProtocolVer {
		if degraded, changed := degradePeerPayloadForV1(env); changed {
			wireEnv = degraded
			usedFallback = true
		}
	}
	rawPayload, _ := json.Marshal(wireEnv)

	if recView.LinkMode == peerLinkPullServer {
		msgRec := PeerMessage{
			MsgID:       env.MsgID,
			PeerID:      p.ID,
			TopicID:     env.TopicID,
			Thread:      thread,
			Direction:   "out",
			Kind:        env.Kind,
			Subject:     env.Subject,
			Body:        env.Body,
			Status:      "queued",
			Hop:         env.Hop,
			BroadcastID: env.Broadcast.ID,
			MetaJSON:    metaJSON,
			CreatedAt:   now,
		}
		if err := pm.enqueueOutboxInbox(p.ID, env.MsgID, rawPayload, msgRec); err != nil {
			recView.Status = "failed"
			recView.Error = err.Error()
			return recView
		}
		nowUnix := now.Unix()
		_, _ = pm.db.Exec(`UPDATE peers SET last_active_at=?, updated_at=? WHERE id=?`, nowUnix, nowUnix, p.ID)
		recView.Status = "queued"
		return recView
	}

	outTok := ""
	if pm.secrets != nil {
		outTok = pm.secrets.GetKey("peer:"+p.ID, "outbound_token")
	}
	if outTok == "" {
		recView.Status = "failed"
		recView.Error = "缺少出站令牌，请重新配对"
		return recView
	}
	if len(p.Addrs) == 0 {
		recView.Status = "failed"
		recView.Error = "无可用直连地址"
		return recView
	}

	client := newPeerHTTPClient(4 * time.Second)
	var (
		lastDialErr        error
		confirmed401Addr   string
		confirmed401Detail string
		confirmed401Lat    int64
		mismatchAddr       string
		mismatchDetail     string
		mismatchLat        int64
	)
	for _, addr := range p.Addrs {
		postOnce := func(payload []byte) (int, http.Header, []byte, int64, struct {
			OK        bool   `json:"ok"`
			Delivery  string `json:"delivery"`
			Duplicate bool   `json:"duplicate"`
			Error     string `json:"error"`
		}, error) {
			var remoteResp struct {
				OK        bool   `json:"ok"`
				Delivery  string `json:"delivery"`
				Duplicate bool   `json:"duplicate"`
				Error     string `json:"error"`
			}
			start := time.Now()
			httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, addr+"/api/peer/inbox", bytes.NewReader(payload))
			if err != nil {
				return 0, nil, nil, 0, remoteResp, err
			}
			httpReq.Header.Set("Authorization", "Bearer "+outTok)
			httpReq.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(httpReq)
			if err != nil {
				return 0, nil, nil, 0, remoteResp, err
			}
			respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
			resp.Body.Close()
			lat := time.Since(start).Milliseconds()
			_ = json.Unmarshal(respBytes, &remoteResp)
			return resp.StatusCode, resp.Header, respBytes, lat, remoteResp, nil
		}

		statusCode, respHdr, respBytes, lat, remoteResp, err := postOnce(rawPayload)
		if err != nil {
			lastDialErr = err
			continue
		}
		if statusCode >= 500 {
			lastDialErr = fmt.Errorf("HTTP %d", statusCode)
			continue
		}
		downgradedOn400 := false
		if statusCode == http.StatusBadRequest && !usedFallback && strings.Contains(strings.ToLower(remoteResp.Error), "invalid kind") {
			if degraded, changed := degradePeerPayloadForV1(env); changed {
				degradedBytes, _ := json.Marshal(degraded)
				if retryCode, retryHdr, retryBytes, retryLat, retryResp, retryErr := postOnce(degradedBytes); retryErr == nil {
					statusCode, respHdr, respBytes, lat, remoteResp = retryCode, retryHdr, retryBytes, retryLat, retryResp
					downgradedOn400 = true
				}
			}
		}
		if statusCode == http.StatusOK || statusCode == http.StatusAccepted {
			nowUnix := pm.now().Unix()
			reordered := moveAddrFirst(p.Addrs, addr)
			addrsJSON, _ := json.Marshal(reordered)
			if downgradedOn400 {
				_, _ = pm.db.Exec(`UPDATE peers SET addrs=?, protocol_ver=1, last_ok_at=?, last_active_at=?, updated_at=? WHERE id=?`,
					string(addrsJSON), nowUnix, nowUnix, nowUnix, p.ID)
			} else {
				_, _ = pm.db.Exec(`UPDATE peers SET addrs=?, last_ok_at=?, last_active_at=?, updated_at=? WHERE id=?`,
					string(addrsJSON), nowUnix, nowUnix, nowUnix, p.ID)
			}
			pm.markPeerAuthHealthy(p.ID)
			recView.Status = "delivered"
			recView.Addr = addr
			recView.LatencyMs = lat
			recView.Duplicate = remoteResp.Duplicate
			return recView
		}

		if statusCode == http.StatusUnauthorized {
			cls, detail := classifyPeer401(respHdr, respBytes, p.HubID)
			if cls == peer401ConfirmedCollie {
				if confirmed401Addr == "" {
					confirmed401Addr = addr
					confirmed401Detail = detail
					confirmed401Lat = lat
				}
			} else if mismatchAddr == "" {
				mismatchAddr = addr
				mismatchDetail = detail
				mismatchLat = lat
			}
			continue
		}
		if isRemoteHubMismatch(respHdr, p.HubID) {
			if mismatchAddr == "" {
				mismatchAddr = addr
				mismatchDetail = "hub_id mismatch"
				mismatchLat = lat
			}
			continue
		}

		msg := strings.TrimSpace(remoteResp.Error)
		switch statusCode {
		case http.StatusForbidden:
			if blocked, mismatch := isConfirmedPeerBlocked403(respHdr, respBytes, p.HubID); blocked {
				_ = pm.handleRemoteRevokeWithAddr(p, peerReasonRemoteBlocked, addr)
				recView.Error = "对方已拉黑当前连接"
			} else if mismatch {
				if mismatchAddr == "" {
					mismatchAddr = addr
					mismatchDetail = "hub_id mismatch"
					mismatchLat = lat
				}
				continue
			} else if confirmed, _ := isConfirmedPeer403(respHdr, respBytes, p.HubID); !confirmed {
				if mismatchAddr == "" {
					mismatchAddr = addr
					mismatchDetail = "proxy/gateway 403"
					mismatchLat = lat
				}
				continue
			} else {
				recView.Error = "对方已暂停接收好友来信"
			}
		case http.StatusTooManyRequests:
			recView.Error = "对方收件箱触发限流"
		default:
			if msg == "" {
				msg = fmt.Sprintf("对端返回 HTTP %d", statusCode)
			}
			recView.Error = msg
		}
		recView.Status = "failed"
		recView.Addr = addr
		recView.LatencyMs = lat
		return recView
	}

	recView.Status = "failed"
	if confirmed401Addr != "" {
		degraded, count := pm.recordInferredAuth401(p, peerReasonBroadcast401, confirmed401Addr, confirmed401Detail)
		recView.Addr = confirmed401Addr
		recView.LatencyMs = confirmed401Lat
		if degraded {
			recView.Error = fmt.Sprintf("连续 %d 次鉴权失败，已标记为鉴权异常（保留凭据，可测试连通或更新地址）", count)
		} else if count > 0 {
			recView.Error = fmt.Sprintf("对端鉴权失败（第 %d/%d 次），暂保留连接，请稍后重试", count, peerAuthFailThreshold)
		} else {
			recView.Error = "对端鉴权失败（当前状态未变更），请稍后重试"
		}
		return recView
	}
	if mismatchAddr != "" {
		pm.recordTransientPeerError(p.ID, fmt.Sprintf("peer addr mismatch (%s) @ %s", mismatchDetail, mismatchAddr))
		recView.Addr = mismatchAddr
		recView.LatencyMs = mismatchLat
		recView.Error = fmt.Sprintf("地址失配或非 Collie 网关拦截（%s）", mismatchAddr)
		return recView
	}
	if lastDialErr != nil {
		recView.Error = "连接不可达：" + lastDialErr.Error()
	} else {
		recView.Error = "所有地址均不可达"
	}
	return recView
}

func (pm *PeerManager) SendToCircle(ctx context.Context, circleID string, req PeerCircleSendRequest, masterToken string) (PeerCircleSendResult, int, error) {
	if pm == nil || pm.db == nil {
		return PeerCircleSendResult{}, http.StatusServiceUnavailable, errors.New("peer manager unavailable")
	}
	circle, err := pm.GetCircle(circleID)
	if err != nil {
		return PeerCircleSendResult{}, http.StatusInternalServerError, err
	}
	if circle == nil {
		return PeerCircleSendResult{}, http.StatusNotFound, fmt.Errorf("未找到狗友圈 %q", circleID)
	}

	// Anti-storm outbound hard locks.
	if strings.TrimSpace(req.InReplyTo) != "" {
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("狗友圈广播为单向通知，禁止携带 in_reply_to（如需澄清请 1v1 回复发起人）")
	}
	if req.Hop != 0 && req.Hop != 1 {
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("狗友圈广播强锁单跳（hop=1），禁止多跳转播")
	}
	rawKind := strings.ToLower(strings.TrimSpace(req.Kind))
	if rawKind == "" {
		rawKind = "fyi"
	}
	kind, ok := canonicalPeerKind(rawKind)
	if !ok || (kind != "fyi" && kind != "ask") {
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("狗友圈广播仅允许 fyi（知会）或 ask（协查），不支持 %q", rawKind)
	}
	bodyText := strings.TrimSpace(req.Body)
	subject := strings.TrimSpace(req.Subject)
	if strings.ContainsAny(subject, "\r\n") {
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("广播主题（subject）必须为单行，不允许包含换行符")
	}
	if bodyText == "" {
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("广播正文不能为空")
	}
	if len(bodyText) > peerMaxBodyBytes {
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("广播正文超过 16 KB 限制")
	}
	if kindLabel, leaked := detectOutboundSecretLeak(subject+"\n"+bodyText, pm.secrets, masterToken); leaked {
		logOutboundDLPBlocked("peer:circle", kindLabel, circle.ID)
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("出站安全拦截：检测到疑似%s，整批广播已中止（0 人发出），请脱敏后重新确认", kindLabel)
	}

	topicID := strings.TrimSpace(req.TopicID)
	if topicID != "" && isReservedPeerNoteTopic(strings.TrimPrefix(topicID, "#")) {
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("广播话题不能使用保留名称 %q（避免覆盖顶层笔记索引）", strings.TrimPrefix(topicID, "#"))
	}
	if topicID == "" {
		topicID = circle.Topic
	}
	topicID = normalizePeerTopicID(topicID, orStr(subject, circle.ID))
	if isReservedPeerNoteTopic(topicID) {
		topicID = safeBroadcastNoteTopic(topicID, circle.ID)
	}
	if subject == "" {
		subject = clip(oneLine(bodyText), 80)
	}
	if r := []rune(subject); len(r) > 200 {
		subject = string(r[:200])
	}

	// Resolve active vs skipped members.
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
	var activePeers []*Peer
	var activeIDs []string
	var skipped []PeerCircleMemberView
	for _, mid := range circle.MemberIDs {
		p := byID[mid]
		if p == nil {
			skipped = append(skipped, PeerCircleMemberView{ID: mid, Name: mid, Status: "missing"})
			continue
		}
		if p.Status != "active" {
			skipped = append(skipped, PeerCircleMemberView{
				ID: p.ID, HubID: p.HubID, Name: orStr(p.Name, p.ID), Status: p.Status, LinkMode: normalizePeerLinkMode(p.LinkMode),
			})
			continue
		}
		activePeers = append(activePeers, p)
		activeIDs = append(activeIDs, p.ID)
	}
	if len(activePeers) == 0 {
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("狗友圈「%s」当前没有可发送的活跃成员（已跳过 %d 位）", circle.Name, len(skipped))
	}
	sort.Slice(activePeers, func(i, j int) bool { return activePeers[i].ID < activePeers[j].ID })
	sort.Strings(activeIDs)

	payloadSHA := PeerBroadcastPayloadSHA256(circle.ID, topicID, kind, activeIDs, subject, bodyText)
	approvalTarget := "circle:" + circle.ID

	// Fail-closed All-or-Nothing auto-send eligibility check:
	// 100% active recipients must have auto_approve_send enabled AND current turn
	// must NOT be an external/untrusted turn.
	allAutoApproved := pm.sp != nil && !pm.sp.isExternalUntrustedTurnActive()
	if allAutoApproved {
		for _, p := range activePeers {
			if !pm.sp.isPeerAutoApproved(p.ID, p) {
				allAutoApproved = false
				break
			}
		}
	}

	if req.Preview {
		previewRecipients := make([]PeerBroadcastRecipientView, 0, len(activePeers))
		for _, p := range activePeers {
			previewRecipients = append(previewRecipients, PeerBroadcastRecipientView{
				PeerID:   p.ID,
				HubID:    p.HubID,
				PeerName: orStr(p.Name, p.ID),
				Status:   "pending",
				LinkMode: normalizePeerLinkMode(p.LinkMode),
			})
		}
		return PeerCircleSendResult{
			OK:               true,
			Preview:          true,
			CircleID:         circle.ID,
			CircleName:       circle.Name,
			TopicID:          topicID,
			Kind:             kind,
			Subject:          subject,
			ApprovalAction:   approvalActionPeerBroadcast,
			ApprovalTarget:   approvalTarget,
			PayloadSHA256:    payloadSHA,
			AutoSendEligible: allAutoApproved,
			SkippedCount:     len(skipped),
			Recipients:       previewRecipients,
			Skipped:          skipped,
		}, http.StatusOK, nil
	}

	approvalTok := strings.TrimSpace(req.ApprovalToken)
	if !req.Confirm && approvalTok == "" {
		return PeerCircleSendResult{}, http.StatusBadRequest, fmt.Errorf("必须先获主人批审确认并传入审批令牌（--confirm=<token>）才能向狗友圈广播")
	}
	autoApproved := req.Confirm && approvalTok == "" && allAutoApproved

	now := pm.now()
	var lease *approvalLease
	defer func() { _ = lease.Release() }()

	if pm.sp != nil && !autoApproved {
		if approvalTok == "" {
			msg := "狗友圈包含未开启免确认的好狗友（或当前为外部触发轮次），必须先通过单张批量审批卡（--approval-action peer_broadcast --approval-target " + approvalTarget + " --approval-payload-sha256 " + payloadSHA + "）请主人一次性确认"
			return PeerCircleSendResult{}, http.StatusForbidden, &ApprovalError{
				Code:    "approval_required",
				Status:  http.StatusForbidden,
				Message: msg,
			}
		}
		actx := approvalContext{
			SessionID: strings.TrimSpace(req.ApprovalSession),
			PaneID:    strings.TrimSpace(req.ApprovalPane),
			Thread:    strings.TrimSpace(req.ApprovalThread),
		}
		var leaseErr error
		lease, leaseErr = pm.sp.acquireApprovalLeaseWithContext(approvalTok, approvalActionPeerBroadcast, approvalTarget, payloadSHA, actx)
		if leaseErr != nil {
			return PeerCircleSendResult{}, approvalHTTPStatus(leaseErr), leaseErr
		}
	} else if autoApproved {
		allowed, retryAfter, errMsg := pm.allowCircleAutoSend(circle.ID, activeIDs, now)
		if !allowed {
			retrySec := int((retryAfter + time.Second - 1) / time.Second)
			if retrySec < 1 {
				retrySec = 1
			}
			return PeerCircleSendResult{}, http.StatusTooManyRequests, &peerAutoSendRateLimitError{
				code:          peerErrCodeAutoSendRateLimited,
				retryAfterSec: retrySec,
				msg:           errMsg,
			}
		}
	}

	broadcastID := newPeerBroadcastID()
	selfHubID, selfHubName, _ := pm.Identity()
	audience := make([]PeerBroadcastAudience, 0, len(activePeers)+1)
	if selfHubID != "" {
		audience = append(audience, PeerBroadcastAudience{
			HubID: selfHubID,
			Name:  normalizeOneLineText(selfHubName, peerCircleNameMaxRunes),
		})
	}
	for _, p := range activePeers {
		if len(audience) >= peerBroadcastMaxAudience {
			break
		}
		audience = append(audience, PeerBroadcastAudience{
			HubID: p.HubID,
			Name:  normalizeOneLineText(orStr(p.Name, p.ID), peerCircleNameMaxRunes),
		})
	}
	bcMeta := &PeerBroadcastMeta{
		ID:          broadcastID,
		CircleID:    circle.ID,
		CircleName:  circle.Name,
		ReplyPolicy: peerBroadcastReplyPolicy,
		AudienceCnt: len(activePeers),
		Audience:    audience,
	}
	baseMetaJSON := encodePeerBroadcastMetaJSON(bcMeta, "", "")
	avatarSnap := pm.localAssistantAvatar()
	sentAtStr := now.Format(time.RFC3339)

	// Bounded concurrent fan-out (max 4 workers).
	results := make([]PeerBroadcastRecipientView, len(activePeers))
	sem := make(chan struct{}, peerBroadcastFanoutWorkers)
	var wg sync.WaitGroup
	for i, p := range activePeers {
		wg.Add(1)
		go func(idx int, peerRec *Peer) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			msgID := deterministicBroadcastMsgID(broadcastID, peerRec.HubID)
			env := PeerInboxPayload{
				MsgID:     msgID,
				TopicID:   topicID,
				Kind:      kind,
				Hop:       1,
				Subject:   subject,
				Body:      bodyText,
				SentAt:    sentAtStr,
				Avatar:    avatarSnap,
				Broadcast: bcMeta,
			}
			results[idx] = pm.deliverOneBroadcastRecipient(ctx, peerRec, env, baseMetaJSON, now)
		}(i, p)
	}
	wg.Wait()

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

	// Two-phase lease settlement:
	// - 0 delivered and 0 queued -> release lease so owner can retry after fixing network.
	// - >= 1 delivered or queued -> commit lease permanently and record all rows for partial retry.
	if delivered+queued == 0 {
		var errs []string
		for _, r := range results {
			errs = append(errs, fmt.Sprintf("%s(%s)", r.PeerName, orStr(r.Error, "发送失败")))
		}
		return PeerCircleSendResult{
			OK:            false,
			BroadcastID:   broadcastID,
			CircleID:      circle.ID,
			CircleName:    circle.Name,
			TopicID:       topicID,
			Kind:          kind,
			Subject:       subject,
			PayloadSHA256: payloadSHA,
			FailedCount:   failed,
			SkippedCount:  len(skipped),
			Recipients:    results,
			Skipped:       skipped,
		}, http.StatusBadGateway, fmt.Errorf("狗友圈「%s」广播全部失败（已释放审批令牌，可排查后重试）：%s", circle.Name, strings.Join(errs, "；"))
	}

	_ = lease.Commit()
	pm.invalidateSummaryCache()

	var entryID string
	if pm.sp != nil {
		tone := "done"
		if failed > 0 {
			tone = "blocked"
		}
		receipt := formatPeerBroadcastOutboundReceipt(circle.Name, kind, subject, delivered, queued, failed, autoApproved)
		pm.sp.mu.Lock()
		e := pm.sp.addEntryLocked("event", mainThread, receipt, "peer-bc:"+broadcastID, tone)
		entryID = e.ID
		pm.sp.mu.Unlock()
	}

	for i, r := range results {
		p := activePeers[i]
		thread := "peer:" + p.ID + ":" + topicID
		if r.Status == "queued" {
			// Already inserted by enqueueOutboxInbox; stamp the shared entry_id.
			if entryID != "" {
				_, _ = pm.db.Exec(`UPDATE peer_messages SET entry_id=? WHERE msg_id=?`, entryID, r.MsgID)
			}
			continue
		}
		rowMeta := baseMetaJSON
		if r.Status == "failed" && r.Error != "" {
			rowMeta = encodePeerBroadcastMetaJSON(bcMeta, "", r.Error)
		}
		_ = pm.insertPeerMessage(PeerMessage{
			MsgID:       r.MsgID,
			PeerID:      p.ID,
			TopicID:     topicID,
			Thread:      thread,
			Direction:   "out",
			Kind:        kind,
			Subject:     subject,
			Body:        bodyText,
			EntryID:     entryID,
			Status:      r.Status,
			Hop:         1,
			BroadcastID: broadcastID,
			MetaJSON:    rowMeta,
			CreatedAt:   now,
		})
	}
	pm.notifyChanged()

	return PeerCircleSendResult{
		OK:             true,
		BroadcastID:    broadcastID,
		CircleID:       circle.ID,
		CircleName:     circle.Name,
		TopicID:        topicID,
		Kind:           kind,
		Subject:        subject,
		PayloadSHA256:  payloadSHA,
		AutoApproved:   autoApproved,
		DeliveredCount: delivered,
		QueuedCount:    queued,
		FailedCount:    failed,
		SkippedCount:   len(skipped),
		Recipients:     results,
		Skipped:        skipped,
		EntryID:        entryID,
	}, http.StatusOK, nil
}
