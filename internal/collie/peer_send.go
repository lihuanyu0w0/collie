package collie

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ---------------------------------------------------------------- outbound double-latch & secret leak guard

func detectOutboundSecretLeak(text string, secrets *SecretStore, masterToken string) (string, bool) {
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	if secrets != nil && secrets.Redact(text) != text {
		return "本机已注册凭据/密钥", true
	}
	if mt := strings.TrimSpace(masterToken); len(mt) >= 8 && strings.Contains(text, mt) {
		return "Hub 访问令牌", true
	}
	for _, pat := range peerSecretLeakPatterns {
		if pat.re.MatchString(text) {
			return pat.label, true
		}
	}
	return "", false
}

func normalizePeerTopicID(raw, subject string) string {
	s := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(raw)), "-"), "-")
	if len(s) > 48 {
		s = strings.Trim(s[:48], "-")
	}
	if s != "" && peerTopicRe.MatchString(s) {
		return s
	}
	if subject != "" {
		sub := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(subject)), "-"), "-")
		if len(sub) > 32 {
			sub = strings.Trim(sub[:32], "-")
		}
		if sub != "" && peerTopicRe.MatchString(sub) {
			return sub
		}
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "topic-" + hex.EncodeToString(b)
}

func (pm *PeerManager) SendToPeer(ctx context.Context, id string, req PeerSendRequest, masterToken string) (PeerSendResult, int, error) {
	if pm != nil && pm.sp != nil {
		if err := pm.sp.assertHAWritable(); err != nil {
			return PeerSendResult{}, http.StatusServiceUnavailable, err
		}
	}
	p, err := pm.GetPeer(id)
	if err != nil {
		return PeerSendResult{}, http.StatusInternalServerError, err
	}
	if p == nil {
		bin := "collie"
		if pm.sp != nil {
			bin = orStr(strings.TrimSpace(pm.sp.cliBin()), "collie")
		}
		return PeerSendResult{}, http.StatusNotFound, fmt.Errorf("未找到好友 %q（peer not found，请运行 `%s peer ls` 核对 peer_id）", id, bin)
	}
	approvalTok := strings.TrimSpace(req.ApprovalToken)
	if !req.Confirm && approvalTok == "" {
		return PeerSendResult{}, http.StatusBadRequest, fmt.Errorf("必须先获主人明确确认并传入有效审批令牌（confirm / approval_token）才能向好狗友发信")
	}
	payloadSHA := sha256HexString(strings.TrimSpace(req.Body))
	actx := approvalContext{
		SessionID: strings.TrimSpace(req.ApprovalSession),
		PaneID:    strings.TrimSpace(req.ApprovalPane),
		Thread:    strings.TrimSpace(req.ApprovalThread),
	}
	autoApproved := pm.sp != nil && req.Confirm && approvalTok == "" && pm.sp.isPeerAutoApproved(id, p)
	if pm.sp != nil && !autoApproved {
		if err := pm.sp.validateApprovalTokenWithContext(approvalTok, approvalActionPeerSend, strings.TrimSpace(id), payloadSHA, actx); err != nil {
			return PeerSendResult{}, approvalHTTPStatus(err), err
		}
	}
	if p.Status == "pending_incoming" || p.Status == "pending_outgoing" {
		return PeerSendResult{}, http.StatusForbidden, fmt.Errorf("与 %s 的好友申请尚未通过，暂不能发信", p.Name)
	}
	if p.Status == "revoked_by_peer" {
		return PeerSendResult{}, http.StatusConflict, fmt.Errorf("%s 已解除好友连接，无法发信", p.Name)
	}
	if p.Status == "auth_failed" {
		return PeerSendResult{}, http.StatusConflict, fmt.Errorf("%s 当前连接鉴权异常，请先测试连通、更新地址或重新配对", p.Name)
	}
	isPullServer := normalizePeerLinkMode(p.LinkMode) == peerLinkPullServer
	outTok := ""
	if !isPullServer {
		if pm.secrets != nil {
			outTok = pm.secrets.GetKey("peer:"+p.ID, "outbound_token")
		}
		if outTok == "" {
			return PeerSendResult{}, http.StatusBadRequest, fmt.Errorf("缺少发往 %s 的出站令牌，请重新配对", p.Name)
		}
	}

	rawKind := strings.ToLower(strings.TrimSpace(req.Kind))
	if rawKind == "" {
		if strings.TrimSpace(req.InReplyTo) != "" {
			rawKind = "reply"
		} else {
			rawKind = "ask"
		}
	}
	kind, ok := canonicalPeerKind(rawKind)
	if !ok {
		return PeerSendResult{}, http.StatusBadRequest, fmt.Errorf("不支持的消息类型 %q（可选 ask | assist | fyi | reply | ack）", rawKind)
	}
	bodyText := strings.TrimSpace(req.Body)
	subject := strings.TrimSpace(req.Subject)
	if kind != "ack" && bodyText == "" {
		return PeerSendResult{}, http.StatusBadRequest, fmt.Errorf("消息正文不能为空")
	}
	if len(bodyText) > peerMaxBodyBytes {
		return PeerSendResult{}, http.StatusBadRequest, fmt.Errorf("消息正文超过 16 KB 限制")
	}
	if req.Hop < 0 || req.Hop > peerMaxHop {
		return PeerSendResult{}, http.StatusBadRequest, fmt.Errorf("hop 超出允许范围（0–%d）", peerMaxHop)
	}

	// Outbound credential / secret leak prevention: block instead of silently redacting.
	if kindLabel, leaked := detectOutboundSecretLeak(subject+"\n"+bodyText, pm.secrets, masterToken); leaked {
		return PeerSendResult{}, http.StatusBadRequest, fmt.Errorf("出站安全拦截：检测到疑似%s，已阻止发送，请脱敏后重新确认", kindLabel)
	}

	topicID := strings.TrimSpace(req.TopicID)
	inReplyTo := strings.TrimSpace(req.InReplyTo)
	var replyBroadcastID string
	if inReplyTo != "" {
		if prev, _ := pm.findPeerMessage(inReplyTo); prev != nil {
			if topicID == "" && prev.TopicID != "" {
				topicID = prev.TopicID
				if subject == "" {
					subject = prev.Subject
				}
			}
			if prev.Direction == "in" && prev.BroadcastID != "" {
				replyBroadcastID = prev.BroadcastID
			}
		}
	}
	if topicID == "" {
		// Backward-compatible fallback for legacy callers passing `topic` without `topic_id`:
		// route peer:<id>:<topicID> only, never stamp chat:main system receipt e.Topic.
		topicID = strings.TrimSpace(req.Topic)
	}
	topicID = normalizePeerTopicID(topicID, subject)
	if subject == "" {
		subject = clip(oneLine(bodyText), 80)
	}
	if r := []rune(subject); len(r) > 200 {
		subject = string(r[:200])
	}

	now := pm.now()
	msgID := newPeerMsgID()
	thread := "peer:" + p.ID + ":" + topicID
	env := PeerInboxPayload{
		MsgID:     msgID,
		TopicID:   topicID,
		Kind:      kind,
		InReplyTo: inReplyTo,
		Hop:       req.Hop,
		Subject:   subject,
		Body:      bodyText,
		SentAt:    now.Format(time.RFC3339),
		// Server-attached current identity snapshot; never taken from the
		// owner request body. Older receivers ignore the unknown field.
		Avatar: pm.localAssistantAvatar(),
	}
	wireEnv := env
	usedFallback := false
	if p.ProtocolVer < peerProtocolVer {
		if degraded, changed := degradePeerPayloadForV1(env); changed {
			wireEnv = degraded
			usedFallback = true
		}
	}
	rawPayload, _ := json.Marshal(wireEnv)

	var lease *approvalLease
	defer func() { _ = lease.Release() }()
	if pm.sp != nil && !autoApproved {
		var leaseErr error
		lease, leaseErr = pm.sp.acquireApprovalLeaseWithContext(approvalTok, approvalActionPeerSend, p.ID, payloadSHA, actx)
		if leaseErr != nil {
			return PeerSendResult{}, approvalHTTPStatus(leaseErr), leaseErr
		}
	} else if autoApproved {
		// Collect broadcast IDs from both explicit in_reply_to and the active
		// router turn triggers so omitting --in-reply-to cannot bypass the
		// single-shot 1v1 clarify cap or fan out to non-sender pals.
		var activeBCIDs []string
		var activeSenders map[string]bool
		var pureExternalTurn bool
		if pm.sp != nil {
			activeBCIDs, activeSenders, pureExternalTurn = pm.sp.activeTurnBroadcasts()
		}
		if len(activeBCIDs) > 0 && pureExternalTurn && !activeSenders[p.ID] {
			return PeerSendResult{}, http.StatusForbidden, &ApprovalError{
				Code:    "approval_required",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("防风暴保护：单向狗友圈广播轮次禁止免确认向非发起人 %s 发信，请通过审批卡由主人确认", p.Name),
			}
		}
		var clarifyBCIDs []string
		seenBC := map[string]bool{}
		if replyBroadcastID != "" {
			clarifyBCIDs = append(clarifyBCIDs, replyBroadcastID)
			seenBC[replyBroadcastID] = true
		}
		for _, bcID := range activeBCIDs {
			if !seenBC[bcID] {
				clarifyBCIDs = append(clarifyBCIDs, bcID)
				seenBC[bcID] = true
			}
		}
		if len(clarifyBCIDs) > 0 {
			if blockedBCID := pm.allowBroadcastClarifyAutoSendBatch(p.ID, clarifyBCIDs, now); blockedBCID != "" {
				return PeerSendResult{}, http.StatusTooManyRequests, &peerAutoSendRateLimitError{
					code:          peerErrCodeAutoSendRateLimited,
					retryAfterSec: 60,
					msg:           fmt.Sprintf("防风暴保护：针对同一条狗友圈广播（%s），免确认模式下最多允许向发起人 %s 发起 1 次 1v1 澄清；如需继续沟通请通过审批卡由主人确认", blockedBCID, p.Name),
				}
			}
		}
		allowed, retryAfter, shouldAlert, maxCount, win := pm.allowAutoSend(p.ID, now)
		if !allowed {
			retrySec := int((retryAfter + time.Second - 1) / time.Second)
			if retrySec < 1 {
				retrySec = 1
			}
			winLabel := formatPeerDurationZH(win)
			waitLabel := formatPeerDurationZH(retryAfter)
			if shouldAlert && pm.sp != nil {
				alertText := fmt.Sprintf("已触发免确认发信防刷屏保护：过去 %s内向 %s 自动直发已达上限（%d 次），已暂停免确认直发；如需继续请手动确认，或随时在「好狗友」中关闭免确认开关", winLabel, p.Name, maxCount)
				winBucket := int64(win / time.Second)
				if winBucket < 1 {
					winBucket = 1
				}
				pm.sp.IngestNotify("peer:"+p.ID, "peer:"+p.ID, p.Name, alertText,
					fmt.Sprintf("peer-auto-rl:%s:%d", p.ID, now.Unix()/winBucket),
					"peer:"+p.ID, alertText, "blocked")
			}
			return PeerSendResult{}, http.StatusTooManyRequests, &peerAutoSendRateLimitError{
				code:          peerErrCodeAutoSendRateLimited,
				retryAfterSec: retrySec,
				msg:           fmt.Sprintf("已触发免确认发信频控保护：过去 %s 内已向 %s 自动直发 %d 次（上限 %d 次），已暂停本次直发；请 %s 后重试，或通过审批卡请主人手动确认发送", winLabel, p.Name, maxCount, maxCount, waitLabel),
			}
		}
	}

	if isPullServer {
		msgRec := PeerMessage{
			MsgID:     msgID,
			PeerID:    p.ID,
			TopicID:   topicID,
			Thread:    thread,
			Direction: "out",
			Kind:      kind,
			Subject:   subject,
			Body:      bodyText,
			InReplyTo: inReplyTo,
			Status:    "queued",
			Hop:       req.Hop,
			CreatedAt: now,
		}
		if err := pm.enqueueOutboxInbox(p.ID, msgID, rawPayload, msgRec); err != nil {
			if errors.Is(err, errPeerOutboxFull) {
				return PeerSendResult{}, http.StatusTooManyRequests, err
			}
			return PeerSendResult{}, http.StatusInternalServerError, fmt.Errorf("写入暂存队列失败：%w", err)
		}
		_ = lease.Commit()
		nowUnix := now.Unix()
		_, _ = pm.db.Exec(`UPDATE peers SET last_active_at=?, updated_at=? WHERE id=?`, nowUnix, nowUnix, p.ID)
		pm.invalidateSummaryCache()

		var entryID string
		if pm.sp != nil {
			online := pm.isPullOnline(p.ID)
			pm.sp.mu.Lock()
			th := pm.sp.threadLocked(thread)
			th.LastAt = now
			if th.Title == "" && subject != "" {
				th.Title = subject
			}
			receipt := formatPeerOutboundReceiptWithOptions(kind, p.Name, subject, !online, autoApproved)
			e := pm.sp.addEntryLocked("event", mainThread, receipt, thread, "done")
			entryID = e.ID
			pm.sp.mu.Unlock()
		}
		if entryID != "" && pm.db != nil {
			_, _ = pm.db.Exec(`UPDATE peer_messages SET entry_id=? WHERE msg_id=?`, entryID, msgID)
		}
		pm.notifyChanged()
		return PeerSendResult{
			OK:       true,
			MsgID:    msgID,
			PeerID:   p.ID,
			PeerName: p.Name,
			TopicID:  topicID,
			Thread:   thread,
			Delivery: "queued",
		}, http.StatusOK, nil
	}

	client := newPeerHTTPClient(4 * time.Second)
	var (
		lastDialErr        error
		confirmed401Addr   string
		confirmed401Detail string
		mismatchAddr       string
		mismatchDetail     string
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
			_ = lease.Commit()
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
			pm.invalidateSummaryCache()

			var entryID string
			if pm.sp != nil {
				pm.sp.mu.Lock()
				th := pm.sp.threadLocked(thread)
				th.LastAt = now
				if th.Title == "" && subject != "" {
					th.Title = subject
				}
				receipt := formatPeerOutboundReceiptWithOptions(kind, p.Name, subject, false, autoApproved)
				e := pm.sp.addEntryLocked("event", mainThread, receipt, thread, "done")
				entryID = e.ID
				pm.sp.mu.Unlock()
			}
			_ = pm.insertPeerMessage(PeerMessage{
				MsgID:     msgID,
				PeerID:    p.ID,
				TopicID:   topicID,
				Thread:    thread,
				Direction: "out",
				Kind:      kind,
				Subject:   subject,
				Body:      bodyText,
				InReplyTo: inReplyTo,
				EntryID:   entryID,
				Status:    "delivered",
				Hop:       req.Hop,
				CreatedAt: now,
			})
			if !isPullServer && normalizePeerLinkMode(p.LinkMode) == peerLinkDirect {
				pm.maybeFlushPendingRebind(ctx, p.ID)
			}
			pm.notifyChanged()
			return PeerSendResult{
				OK:        true,
				MsgID:     msgID,
				PeerID:    p.ID,
				PeerName:  p.Name,
				TopicID:   topicID,
				Thread:    thread,
				Addr:      addr,
				LatencyMs: lat,
				Delivery:  remoteResp.Delivery,
				Duplicate: remoteResp.Duplicate,
			}, http.StatusOK, nil
		}

		if statusCode == http.StatusUnauthorized {
			cls, detail := classifyPeer401(respHdr, respBytes, p.HubID)
			if cls == peer401ConfirmedCollie {
				if confirmed401Addr == "" {
					confirmed401Addr = addr
					confirmed401Detail = detail
				}
			} else if mismatchAddr == "" {
				mismatchAddr = addr
				mismatchDetail = detail
			}
			continue
		}
		if isRemoteHubMismatch(respHdr, p.HubID) {
			if mismatchAddr == "" {
				mismatchAddr = addr
				mismatchDetail = "hub_id mismatch"
			}
			continue
		}

		// Remote explicitly rejected (paused / blocked / rate limited / bad request).
		msg := strings.TrimSpace(remoteResp.Error)
		switch statusCode {
		case http.StatusForbidden:
			if blocked, mismatch := isConfirmedPeerBlocked403(respHdr, respBytes, p.HubID); blocked {
				_ = pm.handleRemoteRevokeWithAddr(p, peerReasonRemoteBlocked, addr)
				return PeerSendResult{}, http.StatusForbidden, fmt.Errorf("%s 已拉黑当前连接，无法发信", p.Name)
			} else if mismatch {
				if mismatchAddr == "" {
					mismatchAddr = addr
					mismatchDetail = "hub_id mismatch"
				}
				continue
			}
			if confirmed, _ := isConfirmedPeer403(respHdr, respBytes, p.HubID); !confirmed {
				if mismatchAddr == "" {
					mismatchAddr = addr
					mismatchDetail = "proxy/gateway 403"
				}
				continue
			}
			return PeerSendResult{}, http.StatusForbidden, fmt.Errorf("%s 当前已暂停接收好友来信", p.Name)
		case http.StatusTooManyRequests:
			return PeerSendResult{}, http.StatusTooManyRequests, fmt.Errorf("%s 收件箱触发限流，请稍后再试", p.Name)
		default:
			if msg == "" {
				msg = fmt.Sprintf("对端返回 HTTP %d", statusCode)
			}
			return PeerSendResult{}, statusCode, fmt.Errorf("发往 %s 失败：%s", p.Name, msg)
		}
	}

	if confirmed401Addr != "" {
		// Map remote peer 401 to 502 so the local browser never mistakes a peer
		// auth failure for local hub session expiration.
		degraded, count := pm.recordInferredAuth401(p, peerReasonSend401, confirmed401Addr, confirmed401Detail)
		if degraded {
			return PeerSendResult{}, http.StatusBadGateway, fmt.Errorf("%s 连续 %d 次鉴权失败（%s），已标记为鉴权异常（保留凭据，可测试连通、更新地址或重新配对）", p.Name, count, confirmed401Addr)
		}
		if count == 0 {
			return PeerSendResult{}, http.StatusBadGateway, fmt.Errorf("%s 返回鉴权失败（%s），当前状态（%s）保持不变", p.Name, confirmed401Addr, p.Status)
		}
		return PeerSendResult{}, http.StatusBadGateway, fmt.Errorf("%s 返回鉴权失败（第 %d/%d 次，%s），暂保留连接，请稍后重试", p.Name, count, peerAuthFailThreshold, confirmed401Addr)
	}
	if mismatchAddr != "" {
		pm.recordTransientPeerError(p.ID, fmt.Sprintf("peer addr mismatch (%s) @ %s", mismatchDetail, mismatchAddr))
		return PeerSendResult{}, http.StatusBadGateway, fmt.Errorf("发往 %s 失败：地址失配或非 Collie 网关拦截（%s）", p.Name, mismatchAddr)
	}

	errDetail := ""
	if lastDialErr != nil {
		errDetail = "：" + lastDialErr.Error()
	}
	return PeerSendResult{}, http.StatusBadGateway, fmt.Errorf("%s当前不在线（已探测 %d 个地址）%s", p.Name, len(p.Addrs), errDetail)
}

// sanitizePeerNotePlain strips HTML tags (including script/style/svg/details
// blocks), control characters, and Markdown code-fence markers from untrusted
// peer content before rendering it in a notify-mode chat note or Feishu notice.
func sanitizePeerNotePlain(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var clean strings.Builder
	clean.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\t' {
			clean.WriteRune(r)
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			continue
		}
		clean.WriteRune(r)
	}
	s = clean.String()
	for i := 0; i < 6; i++ {
		prev := s
		s = peerNoteDangerousBlockRe.ReplaceAllString(s, "")
		s = peerNoteHTMLTagRe.ReplaceAllString(s, "")
		s = peerNoteUnclosedDangerRe.ReplaceAllString(s, "")
		if s == prev {
			break
		}
	}
	s = peerNoteFenceLineRe.ReplaceAllString(s, "")
	s = peerNoteMultiFenceRe.ReplaceAllString(s, "")
	s = peerNoteBlankLinesRe.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// escapePeerNoteMarkdown backslash-escapes Markdown syntax characters so
// Collie's renderer displays untrusted peer text strictly as plain prose
// (preventing forged html-card/svg/mermaid/callout/image/link/details/math).
// Deliberately leaves '[' and '(' unescaped (after escaping '\' and ']') so
// it never synthesizes LaTeX '\[' / '\(' delimiters.
func escapePeerNoteMarkdown(plain string) string {
	lines := strings.Split(plain, "\n")
	for i, line := range lines {
		var b strings.Builder
		b.Grow(len(line) + 8)
		for _, r := range line {
			switch r {
			case '\\', '`', '~', '*', '_', '=', '$', '!', ']', '<', '>', '#', '|', '-', '+':
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		escaped := b.String()
		escaped = peerNoteOrderedListRe.ReplaceAllString(escaped, `$1\.$2`)
		lines[i] = escaped
	}
	return strings.Join(lines, "\n")
}

func quotePeerNoteLines(plain string) string {
	escaped := escapePeerNoteMarkdown(plain)
	lines := strings.Split(escaped, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + line
		}
	}
	return strings.Join(lines, "\n")
}

// buildPeerNotifyNote constructs a sanitized, visible main-chat note for
// notify-mode peers (auto-folding long messages >260 runes in <details>)
// along with a clean plain-text summary for away Feishu batch notices.
func buildPeerNotifyNote(p *Peer, kind, topicID, rawSubject, rawBody string) (entryMarkdown, feishuSummary string) {
	cleanName := oneLine(sanitizePeerNotePlain(p.Name))
	if cleanName == "" {
		cleanName = p.ID
	}
	safeName := escapePeerNoteMarkdown(cleanName)
	kindLbl := peerKindLabel(kind)
	_ = topicID // kept in signature and peer thread ref; omitted from human-facing copy
	header := fmt.Sprintf("**%s** 发来%s · *仅留便签，未自动查证*", safeName, kindLbl)

	plainSub := oneLine(sanitizePeerNotePlain(rawSubject))
	plainBody := sanitizePeerNotePlain(rawBody)
	if plainBody == "" {
		plainBody = plainSub
	}
	if plainBody == "" {
		plainBody = "（原文仅含已过滤标签，无可见正文）"
	}

	displayPlain := plainBody
	if plainSub != "" && !strings.HasPrefix(plainBody, plainSub) && !strings.HasPrefix(oneLine(plainBody), plainSub) {
		displayPlain = "主题：" + plainSub + "\n" + plainBody
	}

	bodyRunes := []rune(displayPlain)
	if len(bodyRunes) > peerNotifyFoldRunes {
		preview := strings.TrimSpace(string(bodyRunes[:peerNotifyPreviewRunes])) + "…"
		entryMarkdown = fmt.Sprintf(
			"%s\n\n%s\n\n<details><summary>展开全文（共 %d 字）</summary>\n%s\n</details>",
			header,
			quotePeerNoteLines(preview),
			len(bodyRunes),
			quotePeerNoteLines(displayPlain),
		)
	} else {
		entryMarkdown = fmt.Sprintf("%s\n\n%s", header, quotePeerNoteLines(displayPlain))
	}

	feishuSummary = fmt.Sprintf("%s（仅留便签）：%s", joinPeerNameBeforeCN(cleanName, "发来"+kindLbl), clip(oneLine(displayPlain), 220))
	return entryMarkdown, feishuSummary
}

// stripPeerNoteMarkup cleans hub-added <details>/<summary>/blockquote wrappers
// when recording a notify-mode peer note in memory/messages.md.
func stripPeerNoteMarkup(mdText string) string {
	s := peerNoteDetailsTagRe.ReplaceAllString(mdText, " ")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "> ")
		line = strings.TrimPrefix(line, ">")
		lines[i] = strings.TrimSpace(line)
	}
	return oneLine(strings.Join(lines, " "))
}

// peerTriggerKind returns the canonical inbound kind, also used by reply routing.
func peerTriggerKind(t *Trigger) string {
	if t == nil || !strings.HasPrefix(t.Source, "peer:") {
		return ""
	}
	if len(t.Meta) > 0 {
		kind, _ := canonicalPeerKind(t.Meta[triggerMetaKind])
		return kind
	}
	// Older rows encoded the kind in the first line. Match only that header.
	header := firstLine(strings.TrimSpace(t.Text))
	if !strings.HasPrefix(header, peerGuardTagPrefix) {
		return ""
	}
	_, label, _ := strings.Cut(header, "类型：")
	label = strings.TrimSpace(strings.SplitN(label, " · ", 2)[0])
	switch strings.TrimRight(label, "]）") {
	case "协查":
		return "ask"
	case "协助", "交接":
		return "assist"
	case "知会":
		return "fyi"
	case "回信":
		return "reply"
	case "回执":
		return "ack"
	}
	return ""
}

func formatPeerTriggerQuote(t *Trigger) *Quote {
	if t == nil || !strings.HasPrefix(t.Source, "peer:") {
		return nil
	}
	who := orStr(strings.TrimSpace(t.From), strings.TrimPrefix(t.Source, "peer:"))
	subject := t.Meta[triggerMetaSubject]
	if len(t.Meta) == 0 {
		header, body := legacyPeerGuard(t.Text)
		_, subject, _ = strings.Cut(header, "主题：")
		subject = orStr(strings.TrimSpace(strings.TrimSuffix(subject, "）---")), body)
	}
	text := oneLine(subject)
	if kind := peerTriggerKind(t); kind != "" && text != "" {
		tag := "[" + peerKindLabel(kind) + "]"
		if !strings.HasPrefix(text, tag) {
			text = tag + " " + text
		}
	}
	return &Quote{Entry: t.Entry, Who: who, Text: clip(text, 300)}
}
