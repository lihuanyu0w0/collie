package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// ---------------------------------------------------------------- management (update / ping / revoke / block)

type peerUpdateOptions struct {
	Name            *string
	Mode            *string
	Status          *string
	Note            *string
	Addrs           *[]string
	AutoApproveSend *bool
}

func (pm *PeerManager) UpdatePeer(ctx context.Context, id string, name, mode, status, note *string) (*PeerView, bool, int, error) {
	return pm.UpdatePeerFull(ctx, id, name, mode, status, note, nil)
}

func (pm *PeerManager) UpdatePeerFull(ctx context.Context, id string, name, mode, status, note *string, addrs *[]string) (*PeerView, bool, int, error) {
	return pm.UpdatePeerWithOptions(ctx, id, peerUpdateOptions{
		Name:   name,
		Mode:   mode,
		Status: status,
		Note:   note,
		Addrs:  addrs,
	})
}

func (pm *PeerManager) UpdatePeerWithOptions(ctx context.Context, id string, opts peerUpdateOptions) (*PeerView, bool, int, error) {
	name, mode, status, note, addrs, autoApproveSend := opts.Name, opts.Mode, opts.Status, opts.Note, opts.Addrs, opts.AutoApproveSend
	p, err := pm.GetPeer(id)
	if err != nil {
		return nil, false, http.StatusInternalServerError, err
	}
	if p == nil {
		return nil, false, http.StatusNotFound, fmt.Errorf("未找到好友 %q", id)
	}
	if status != nil {
		st := strings.ToLower(strings.TrimSpace(*status))
		switch st {
		case "blocked":
			if _, code, err := pm.RevokePeer(ctx, id, true); err != nil {
				return nil, false, code, err
			}
			return nil, true, http.StatusOK, nil
		case "active", "paused":
			if p.Status == "pending_incoming" || p.Status == "pending_outgoing" {
				return nil, false, http.StatusConflict, fmt.Errorf("好友申请尚未通过，请使用「通过」或「拒绝」操作")
			}
			if p.Status == "revoked_by_peer" && st == "active" {
				return nil, false, http.StatusConflict, fmt.Errorf("对方已解除连接，请重新扫码或粘贴邀请码配对")
			}
			if p.Status == "auth_failed" && st == "active" {
				p.LastError = ""
				p.LastErrorAt = 0
				p.RevokedReason = ""
				pm.clearAuthFailState(p.ID)
			}
			p.Status = st
		default:
			return nil, false, http.StatusBadRequest, fmt.Errorf("无效的状态 %q（可选 active | paused | blocked）", *status)
		}
	}
	if mode != nil {
		m, ok := normalizePeerMode(*mode)
		if !ok {
			return nil, false, http.StatusBadRequest, fmt.Errorf("无效的接待级别 %q（可选 notify | advise | propose）", *mode)
		}
		p.Mode = m
	}
	if name != nil {
		n := strings.TrimSpace(*name)
		if n == "" {
			return nil, false, http.StatusBadRequest, fmt.Errorf("备注名不能为空")
		}
		if r := []rune(n); len(r) > peerHubNameMaxRunes {
			return nil, false, http.StatusBadRequest, fmt.Errorf("备注名最长 %d 个字符（当前 %d 个 rune）", peerHubNameMaxRunes, len(r))
		}
		p.Name = n
	}
	if note != nil {
		if err := validatePeerNoteLength(*note); err != nil {
			return nil, false, http.StatusBadRequest, err
		}
		p.Note = normalizePeerNote(*note)
	}
	addrsChanged := false
	if addrs != nil {
		if p.Status == "revoked_by_peer" {
			return nil, false, http.StatusConflict, fmt.Errorf("对方已解除连接，请重新扫码或粘贴邀请码配对")
		}
		if normalizePeerLinkMode(p.LinkMode) == peerLinkPullServer {
			return nil, false, http.StatusConflict, fmt.Errorf("该好友当前为反向长轮询模式（pull_server），由对方主动连接本机，无需配置对端地址")
		}
		cleanAddrs, err := validatePeerAddrs(*addrs)
		if err != nil {
			return nil, false, http.StatusBadRequest, err
		}
		addrsChanged = !slices.Equal(p.Addrs, cleanAddrs)
		p.Addrs = cleanAddrs
	}
	if autoApproveSend != nil {
		if *autoApproveSend && !peerStatusAllowsAutoApprove(p) {
			if p.Status == "revoked_by_peer" {
				return nil, false, http.StatusConflict, fmt.Errorf("对方已解除连接，不能开启发信免确认")
			}
			if p.Status == "auth_failed" {
				return nil, false, http.StatusConflict, fmt.Errorf("当前连接鉴权异常，请先恢复连通后再开启发信免确认")
			}
			return nil, false, http.StatusConflict, fmt.Errorf("好友申请尚未通过，不能开启发信免确认")
		}
		p.AutoApproveSend = *autoApproveSend
	}
	p.UpdatedAt = pm.now().Unix()
	if err := pm.savePeer(p); err != nil {
		return nil, false, http.StatusInternalServerError, err
	}
	if addrsChanged {
		pm.clearAuthFailState(p.ID)
	}
	if status != nil {
		if normalizePeerLinkMode(p.LinkMode) == peerLinkPullServer && p.Status == "paused" {
			pm.closePollWaiter(p.ID)
			pm.mu.Lock()
			delete(pm.lastPollAt, p.ID)
			pm.invalidateSummaryCacheLocked()
			pm.mu.Unlock()
		}
	}
	if addrsChanged && normalizePeerLinkMode(p.LinkMode) == peerLinkPullClient {
		pm.restartPoller(p.ID)
	} else if status != nil {
		pm.reconcilePollers()
	}
	pm.notifyChanged()
	counts := pm.todayCountsByPeer()
	v := peerToView(p, counts[p.ID])
	pm.enrichPeerView(&v, p, pm.outboxPendingForPeer(p.ID))
	return &v, false, http.StatusOK, nil
}

// RevokePeer immediately wipes local inbound hash & outbound token (and optionally
// adds hub_id to peer_blocklist), then best-effort notifies the remote hub.
func (pm *PeerManager) RevokePeer(ctx context.Context, id string, block bool) (bool, int, error) {
	p, err := pm.GetPeer(id)
	if err != nil {
		return false, http.StatusInternalServerError, err
	}
	if p == nil {
		return false, http.StatusNotFound, fmt.Errorf("未找到好友 %q", id)
	}

	var outTok string
	if pm.secrets != nil {
		outTok = pm.secrets.GetKey("peer:"+p.ID, "outbound_token")
	}

	tx, err := pm.db.Begin()
	if err != nil {
		return false, http.StatusInternalServerError, err
	}
	defer tx.Rollback()

	if block {
		if _, err := tx.Exec(`
			INSERT INTO peer_blocklist(hub_id, name, blocked_at, token_hash)
			VALUES(?,?,?,?)
			ON CONFLICT(hub_id) DO UPDATE SET name=excluded.name, blocked_at=excluded.blocked_at, token_hash=excluded.token_hash`,
			p.HubID, p.Name, pm.now().Unix(), p.InboundHash); err != nil {
			return false, http.StatusInternalServerError, err
		}
	}
	if _, err := tx.Exec(`DELETE FROM peer_pending_repairs WHERE peer_id = ?`, p.ID); err != nil {
		return false, http.StatusInternalServerError, err
	}
	if _, err := tx.Exec(`DELETE FROM peer_outbox WHERE peer_id = ?`, p.ID); err != nil {
		return false, http.StatusInternalServerError, err
	}
	if _, err := tx.Exec(`UPDATE peers SET inbound_hash = '' WHERE id = ?`, p.ID); err != nil {
		return false, http.StatusInternalServerError, err
	}
	if _, err := tx.Exec(`DELETE FROM peers WHERE id = ?`, p.ID); err != nil {
		return false, http.StatusInternalServerError, err
	}
	if err := tx.Commit(); err != nil {
		return false, http.StatusInternalServerError, err
	}

	if pm.secrets != nil {
		_ = pm.secrets.Delete("peer:" + p.ID)
		_ = pm.secrets.Delete("peer-repair:" + p.ID)
	}
	pm.closePollWaiter(repairPollWaiterKey(p.ID))
	pm.prunePeerFromCircles(p.ID)
	pm.clearPendingRebind(p.ID)
	pm.mu.Lock()
	delete(pm.peerBuckets, p.ID)
	delete(pm.autoSendLimiters, p.ID)
	delete(pm.authFailStates, p.ID)
	delete(pm.rebindLimiters, p.ID)
	delete(pm.lastPollAt, p.ID)
	delete(pm.lastPollDBSync, p.ID)
	delete(pm.pendingLastOK, p.ID)
	delete(pm.clientPollOnline, p.ID)
	pm.invalidateSummaryCacheLocked()
	pm.mu.Unlock()
	reason := "revoked"
	if block {
		reason = "blocked"
	}
	switch normalizePeerLinkMode(p.LinkMode) {
	case peerLinkPullServer:
		pm.wakePollWaiter(p.ID, pollWakeSignal{kind: pollWakeRevoke, reason: reason})
	case peerLinkPullClient:
		pm.reconcilePollers()
	}
	if pm.sp != nil && p.Status == "pending_incoming" {
		pm.sp.mu.Lock()
		reqEntryID := pm.sp.latestEntryIDByRefLocked("peer-req:" + p.ID)
		mgr := pm.sp.integrations
		pm.sp.mu.Unlock()
		if reqEntryID != "" && mgr != nil {
			summary := fmt.Sprintf("已拒绝 %s 的好狗友申请", p.Name)
			if block {
				summary = fmt.Sprintf("已拒绝并拉黑 %s 的好狗友申请", p.Name)
			}
			go mgr.SyncResolved(context.Background(), reqEntryID, summary, "")
		}
	}
	pm.notifyChanged()

	// Best-effort remote revoke notification (3s timeout, never blocks local revocation).
	if outTok != "" && len(p.Addrs) > 0 {
		addrs := append([]string(nil), p.Addrs...)
		go notifyRemoteRevoke(addrs, p.HubID, outTok, reason)
	}
	return block, http.StatusOK, nil
}

func activateRemotePeer(ctx context.Context, addrs []string, expectedHubID, tokAtoB string, actBody []byte, conflictMsg, offlinePrefix string) (string, peerPairActivateResp, int, error) {
	client := newPeerHTTPClient(6 * time.Second)
	var (
		lastDialErr error
		gatewayHit  bool
	)
	for _, addr := range addrs {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, addr+"/api/peer/pair/activate", bytes.NewReader(actBody))
		if err != nil {
			lastDialErr = err
			continue
		}
		req.Header.Set("Authorization", "Bearer "+tokAtoB)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			if errors.Is(err, errPeerRedirectBlocked) {
				gatewayHit = true
			}
			lastDialErr = err
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, peerMaxReqBytes))
		resp.Body.Close()
		var parsed peerPairActivateResp
		jsonOK := json.Unmarshal(raw, &parsed) == nil
		ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
		isHTML := ct != "" && !strings.Contains(ct, "application/json")
		if resp.StatusCode == http.StatusOK && !isHTML && jsonOK && parsed.OK && !isRemoteHubMismatch(resp.Header, expectedHubID) {
			return addr, parsed, http.StatusOK, nil
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 || strings.TrimSpace(resp.Header.Get("WWW-Authenticate")) != "" {
			gatewayHit = true
			lastDialErr = fmt.Errorf("对端候选地址被网关拦截（HTTP %d）", resp.StatusCode)
			continue
		}
		if resp.StatusCode == http.StatusOK && (isHTML || !jsonOK || !parsed.OK) {
			gatewayHit = true
			lastDialErr = fmt.Errorf("命中非 JSON 网关响应或缺少 Collie 协议标识（HTTP %d）", resp.StatusCode)
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			confirmed, gwAuth := isConfirmedPeerPairAuthError(resp.StatusCode, resp.Header, raw, expectedHubID)
			if confirmed {
				return "", peerPairActivateResp{}, http.StatusConflict, fmt.Errorf("%s", conflictMsg)
			}
			if gwAuth {
				gatewayHit = true
			}
			lastDialErr = fmt.Errorf("对端候选地址被网关拦截（HTTP %d）", resp.StatusCode)
			continue
		}
		msg := strings.TrimSpace(parsed.Error)
		if msg == "" {
			msg = fmt.Sprintf("对端返回 HTTP %d", resp.StatusCode)
		}
		lastDialErr = errors.New(msg)
	}
	if gatewayHit {
		return "", peerPairActivateResp{}, http.StatusBadGateway, newGatewayAuthFallbackError(addrs, lastDialErr)
	}
	return "", peerPairActivateResp{}, http.StatusBadGateway, fmt.Errorf("%s：%v", offlinePrefix, lastDialErr)
}

func notifyRemoteRevoke(addrs []string, expectedHubID, outTok, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"reason": reason})
	client := newPeerHTTPClient(3 * time.Second)
	for _, addr := range addrs {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, addr+"/api/peer/revoke", bytes.NewReader(body))
		if err != nil {
			continue
		}
		req.Header.Set("Authorization", "Bearer "+outTok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err == nil {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if isRemoteHubMismatch(resp.Header, expectedHubID) {
				continue
			}
			if resp.StatusCode == http.StatusOK {
				var ack struct {
					OK bool `json:"ok"`
				}
				if json.Unmarshal(raw, &ack) == nil && ack.OK {
					return
				}
			} else if resp.StatusCode == http.StatusUnauthorized {
				if cls, _ := classifyPeer401(resp.Header, raw, expectedHubID); cls == peer401ConfirmedCollie {
					return
				}
			} else if resp.StatusCode == http.StatusForbidden {
				if confirmed, _ := isConfirmedPeer403(resp.Header, raw, expectedHubID); confirmed {
					return
				}
			}
		}
	}
}

// ReloadAfterImport refreshes in-memory hub peer identity/card state and
// reconciles pull pollers after peer pairing configuration is restored via
// memory import.
func (pm *PeerManager) ReloadAfterImport() {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	pm.initIdentity()
	pm.pendingRebindLoaded = false
	pm.pendingRebindCache = nil
	pm.rebindLimiters = nil
	pm.invalidateSummaryCacheLocked()
	pm.mu.Unlock()
	pm.reconcilePollers()
	pm.notifyChanged()
}

func (pm *PeerManager) HandleRemoteRevoke(p *Peer, reason string) error {
	return pm.handleRemoteRevokeWithAddr(p, reason, "")
}

func (pm *PeerManager) handleRemoteRevokeWithAddr(p *Peer, reason, addr string) error {
	if p == nil || pm == nil || pm.db == nil {
		return nil
	}
	nowUnix := pm.now().Unix()
	normReason := strings.ToLower(strings.TrimSpace(reason))
	revokedReason := peerReasonRemoteRevoke
	errSummary := "对方已解除连接"
	if normReason == "blocked" || normReason == peerReasonRemoteBlocked {
		revokedReason = peerReasonRemoteBlocked
		errSummary = "对方已拉黑当前连接"
	} else if normReason == "rejected" {
		errSummary = "对方拒绝了好友申请"
	}
	lastError := formatPeerErrorWithAddr(errSummary, addr)
	_, _ = pm.db.Exec(`DELETE FROM peer_pending_repairs WHERE peer_id = ?`, p.ID)
	_, _ = pm.db.Exec(`DELETE FROM peer_outbox WHERE peer_id = ?`, p.ID)
	if _, err := pm.db.Exec(`
		UPDATE peers
		SET status='revoked_by_peer', inbound_hash='', auto_approve_send=0,
		    last_error=?, last_error_at=?, revoked_reason=?, updated_at=?
		WHERE id=?`,
		lastError, nowUnix, revokedReason, nowUnix, p.ID); err != nil {
		return err
	}
	if pm.secrets != nil {
		_ = pm.secrets.Delete("peer:" + p.ID)
		_ = pm.secrets.Delete("peer-repair:" + p.ID)
	}
	pm.closePollWaiter(p.ID)
	pm.closePollWaiter(repairPollWaiterKey(p.ID))
	pm.clearPendingRebind(p.ID)
	pm.mu.Lock()
	delete(pm.autoSendLimiters, p.ID)
	delete(pm.authFailStates, p.ID)
	delete(pm.rebindLimiters, p.ID)
	delete(pm.lastPollAt, p.ID)
	delete(pm.lastPollDBSync, p.ID)
	delete(pm.pendingLastOK, p.ID)
	delete(pm.clientPollOnline, p.ID)
	pm.invalidateSummaryCacheLocked()
	pm.mu.Unlock()
	pm.reconcilePollers()
	if pm.sp != nil {
		msg := fmt.Sprintf("%s 已解除好狗友连接", p.Name)
		if revokedReason == peerReasonRemoteBlocked {
			msg = fmt.Sprintf("%s 已拉黑当前好狗友连接", p.Name)
		} else if p.Status == "pending_outgoing" && normReason == "rejected" {
			msg = fmt.Sprintf("%s 拒绝了你的好狗友申请", p.Name)
		}
		pm.sp.mu.Lock()
		pm.sp.addEntryLocked("event", mainThread, msg, "peer:"+p.ID, "info")
		pm.sp.mu.Unlock()
	}
	pm.notifyChanged()
	return nil
}

func (pm *PeerManager) PingPeer(ctx context.Context, id string) (PeerPingResult, int) {
	p, err := pm.GetPeer(id)
	if err != nil {
		return PeerPingResult{OK: false, PeerID: id, Error: err.Error()}, http.StatusInternalServerError
	}
	if p == nil {
		return PeerPingResult{OK: false, PeerID: id, Error: fmt.Sprintf("未找到好友 %q", id)}, http.StatusNotFound
	}
	linkMode := normalizePeerLinkMode(p.LinkMode)
	if p.Status == "pending_incoming" {
		return PeerPingResult{OK: false, PeerID: p.ID, LinkMode: linkMode, Error: "好友申请待你审批"}, http.StatusOK
	}
	if p.Status == "pending_outgoing" {
		return PeerPingResult{OK: false, PeerID: p.ID, LinkMode: linkMode, Error: "已发送好友申请，等待对方通过"}, http.StatusOK
	}
	if p.Status == "revoked_by_peer" {
		return PeerPingResult{OK: false, PeerID: p.ID, LinkMode: linkMode, Error: "对方已解除连接"}, http.StatusOK
	}
	if linkMode == peerLinkPullServer {
		pending := pm.outboxPendingForPeer(p.ID)
		if p.Status == "paused" {
			return PeerPingResult{
				OK:            false,
				PeerID:        p.ID,
				LinkMode:      peerLinkPullServer,
				PullOnline:    false,
				OutboxPending: pending,
				RemoteName:    p.Name,
				Avatar:        p.Avatar,
				ProtocolVer:   p.ProtocolVer,
				Paused:        true,
				Error:         "已暂停接收该好友连接",
			}, http.StatusOK
		}
		if pm.isPullOnline(p.ID) {
			return PeerPingResult{
				OK:            true,
				PeerID:        p.ID,
				LinkMode:      peerLinkPullServer,
				PullOnline:    true,
				OutboxPending: pending,
				RemoteName:    p.Name,
				Avatar:        p.Avatar,
				ProtocolVer:   p.ProtocolVer,
			}, http.StatusOK
		}
		errMsg := "对方当前离线，消息会暂存待其上线自动送达"
		if p.LastOKAt > 0 {
			ago := pm.now().Sub(time.Unix(p.LastOKAt, 0))
			if ago < 0 {
				ago = 0
			}
			errMsg = fmt.Sprintf("对方当前离线（上次在线于 %s），消息会暂存待其上线自动送达", formatPeerOfflineAgo(ago))
		}
		return PeerPingResult{
			OK:            false,
			PeerID:        p.ID,
			LinkMode:      peerLinkPullServer,
			PullOnline:    false,
			OutboxPending: pending,
			RemoteName:    p.Name,
			Avatar:        p.Avatar,
			ProtocolVer:   p.ProtocolVer,
			Error:         errMsg,
		}, http.StatusOK
	}
	outTok := ""
	if pm.secrets != nil {
		outTok = pm.secrets.GetKey("peer:"+p.ID, "outbound_token")
	}
	if outTok == "" {
		return PeerPingResult{OK: false, PeerID: p.ID, LinkMode: linkMode, Error: "缺少出站令牌，请重新配对"}, http.StatusOK
	}

	client := newPeerHTTPClient(4 * time.Second)
	var (
		lastErr            string
		confirmed401Addr   string
		confirmed401Detail string
		confirmed401Lat    int64
		mismatchAddr       string
		mismatchDetail     string
		mismatchLat        int64
	)
	for _, addr := range p.Addrs {
		start := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr+"/api/peer/ping", nil)
		if err != nil {
			lastErr = err.Error()
			continue
		}
		req.Header.Set("Authorization", "Bearer "+outTok)
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err.Error()
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, peerMaxReqBytes))
		resp.Body.Close()
		lat := time.Since(start).Milliseconds()

		var pr struct {
			OK          bool   `json:"ok"`
			HubID       string `json:"hub_id"`
			HubName     string `json:"hub_name"`
			Version     string `json:"version"`
			ProtocolVer int    `json:"protocol_ver"`
			Paused      bool   `json:"paused"`
			Avatar      string `json:"avatar"`
			Error       string `json:"error"`
		}
		_ = json.Unmarshal(raw, &pr)

		if resp.StatusCode >= 500 {
			lastErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized {
			cls, detail := classifyPeer401(resp.Header, raw, p.HubID)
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
			lastErr = fmt.Sprintf("HTTP 401 (%s)", detail)
			continue
		}
		if isRemoteHubMismatch(resp.Header, p.HubID) || (strings.TrimSpace(pr.HubID) != "" && p.HubID != "" && strings.TrimSpace(pr.HubID) != p.HubID) {
			if mismatchAddr == "" {
				mismatchAddr = addr
				mismatchDetail = "hub_id mismatch"
				mismatchLat = lat
			}
			lastErr = "hub_id mismatch"
			continue
		}
		if resp.StatusCode == http.StatusOK && pr.OK {
			nowUnix := pm.now().Unix()
			reordered := moveAddrFirst(p.Addrs, addr)
			addrsJSON, _ := json.Marshal(reordered)
			remoteVer := pr.ProtocolVer
			if remoteVer <= 0 {
				remoteVer = 1
			}
			// Ping is a fresh identity snapshot: sanitize and store the avatar
			// (empty clears to the default mark, including older peers).
			remoteAvatar := SanitizePeerAvatar(pr.Avatar)
			wasAuthFailed := p.Status == "auth_failed"
			_, _ = pm.db.Exec(`
				UPDATE peers
				SET addrs=?, protocol_ver=?, avatar=?, last_ok_at=?, updated_at=?,
				    status=CASE WHEN status='auth_failed' THEN 'active' ELSE status END,
				    last_error=CASE WHEN status IN ('active','auth_failed') THEN '' ELSE last_error END,
				    last_error_at=CASE WHEN status IN ('active','auth_failed') THEN 0 ELSE last_error_at END,
				    revoked_reason=CASE WHEN status IN ('active','auth_failed') THEN '' ELSE revoked_reason END
				WHERE id=?`,
				string(addrsJSON), remoteVer, remoteAvatar, nowUnix, nowUnix, p.ID)
			pm.clearAuthFailState(p.ID)
			pm.invalidateSummaryCache()
			if wasAuthFailed {
				if pm.sp != nil {
					pm.sp.mu.Lock()
					pm.sp.addEntryLocked("event", mainThread, fmt.Sprintf("%s 的好狗友连接鉴权已恢复", p.Name), "peer:"+p.ID, "done")
					pm.sp.mu.Unlock()
				}
				if linkMode == peerLinkPullClient {
					pm.restartPoller(p.ID)
				}
			}
			if linkMode == peerLinkDirect {
				pm.maybeFlushPendingRebind(ctx, p.ID)
			}
			pm.notifyChanged()
			finalStatus := p.Status
			if wasAuthFailed {
				finalStatus = "active"
			}
			return PeerPingResult{
				OK:            true,
				PeerID:        p.ID,
				Addr:          addr,
				LatencyMs:     lat,
				RemoteName:    pr.HubName,
				RemoteVersion: pr.Version,
				Avatar:        remoteAvatar,
				ProtocolVer:   remoteVer,
				Paused:        pr.Paused,
				LinkMode:      linkMode,
				PullOnline:    linkMode == peerLinkPullClient && pm.isPullOnline(p.ID),
				Status:        finalStatus,
			}, http.StatusOK
		}
		if resp.StatusCode == http.StatusForbidden {
			if blocked, mismatch := isConfirmedPeerBlocked403(resp.Header, raw, p.HubID); blocked {
				_ = pm.handleRemoteRevokeWithAddr(p, peerReasonRemoteBlocked, addr)
				return PeerPingResult{
					OK:        false,
					PeerID:    p.ID,
					Addr:      addr,
					LatencyMs: lat,
					LinkMode:  linkMode,
					Status:    "revoked_by_peer",
					Degraded:  true,
					Error:     "对方已拉黑当前连接",
				}, http.StatusOK
			} else if mismatch {
				if mismatchAddr == "" {
					mismatchAddr = addr
					mismatchDetail = "hub_id mismatch"
					mismatchLat = lat
				}
				lastErr = "hub_id mismatch"
				continue
			}
			if confirmed, _ := isConfirmedPeer403(resp.Header, raw, p.HubID); !confirmed {
				if mismatchAddr == "" {
					mismatchAddr = addr
					mismatchDetail = "proxy/gateway 403"
					mismatchLat = lat
				}
				lastErr = "HTTP 403 (proxy/gateway)"
				continue
			}
			return PeerPingResult{OK: false, PeerID: p.ID, Addr: addr, LatencyMs: lat, Paused: true, LinkMode: linkMode, Error: "对方已暂停接收"}, http.StatusOK
		}
		lastErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	if confirmed401Addr != "" {
		degraded, count := pm.recordInferredAuth401(p, peerReasonPing401, confirmed401Addr, confirmed401Detail)
		if degraded {
			return PeerPingResult{
				OK:        false,
				PeerID:    p.ID,
				Addr:      confirmed401Addr,
				LatencyMs: confirmed401Lat,
				LinkMode:  linkMode,
				Status:    "auth_failed",
				Degraded:  true,
				Error:     fmt.Sprintf("连续 %d 次鉴权失败（%s），已标记为鉴权异常（保留凭据，可重试、更新地址或重新配对）", count, confirmed401Addr),
			}, http.StatusOK
		}
		if count == 0 {
			return PeerPingResult{
				OK:        false,
				PeerID:    p.ID,
				Addr:      confirmed401Addr,
				LatencyMs: confirmed401Lat,
				LinkMode:  linkMode,
				Status:    p.Status,
				Degraded:  false,
				Error:     fmt.Sprintf("对端鉴权失败（%s），当前状态（%s）保持不变", confirmed401Addr, p.Status),
			}, http.StatusOK
		}
		return PeerPingResult{
			OK:        false,
			PeerID:    p.ID,
			Addr:      confirmed401Addr,
			LatencyMs: confirmed401Lat,
			LinkMode:  linkMode,
			Status:    p.Status,
			Degraded:  false,
			Error:     fmt.Sprintf("对端鉴权失败（第 %d/%d 次，%s），暂保留连接；请稍后重试或检查地址", count, peerAuthFailThreshold, confirmed401Addr),
		}, http.StatusOK
	}
	if mismatchAddr != "" {
		pm.recordTransientPeerError(p.ID, fmt.Sprintf("peer addr mismatch (%s) @ %s", mismatchDetail, mismatchAddr))
		return PeerPingResult{
			OK:        false,
			PeerID:    p.ID,
			Addr:      mismatchAddr,
			LatencyMs: mismatchLat,
			LinkMode:  linkMode,
			Status:    p.Status,
			Error:     fmt.Sprintf("地址失配或非 Collie 网关拦截（%s：%s）", mismatchAddr, mismatchDetail),
		}, http.StatusOK
	}
	if lastErr == "" {
		lastErr = "所有地址均不可达"
	}
	return PeerPingResult{OK: false, PeerID: p.ID, LinkMode: linkMode, Status: p.Status, Error: fmt.Sprintf("%s当前不在线（已探测 %d 个地址）：%s", p.Name, len(p.Addrs), lastErr)}, http.StatusOK
}
