package collie

import (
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

// ApprovePeer approves an incoming `pending_incoming` friend request on Side A,
// mints Side A's fresh inbound token for Side B, activates Side B over
// `POST /api/peer/pair/activate` (or probes `/api/peer/ping` for legacy v0.3.0-v0.3.2
// requesters), and transitions Side A to `active`.
func (pm *PeerManager) ApprovePeer(ctx context.Context, id, nameOverride, modeOverride string, noteOverride *string, selfAddrs []string) (*PeerView, int, error) {
	p, err := pm.GetPeer(id)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if p == nil {
		return nil, http.StatusNotFound, fmt.Errorf("未找到好友申请 %q", id)
	}
	stagedRepair, err := pm.getPendingRepair(p.ID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if p.Status != "pending_incoming" && stagedRepair == nil {
		return nil, http.StatusConflict, fmt.Errorf("%s 当前不在待审批状态", p.Name)
	}
	if stagedRepair != nil {
		return pm.approvePendingRepair(ctx, p, stagedRepair, nameOverride, modeOverride, noteOverride, selfAddrs)
	}

	if strings.TrimSpace(modeOverride) != "" {
		m, ok := normalizePeerMode(modeOverride)
		if !ok {
			return nil, http.StatusBadRequest, fmt.Errorf("不支持的接待级别 %q（可选 notify | advise | propose）", modeOverride)
		}
		p.Mode = m
	}
	if n := strings.TrimSpace(nameOverride); n != "" {
		if r := []rune(n); len(r) > 40 {
			n = string(r[:40])
		}
		p.Name = n
	}
	// A non-nil note override applies the approval-card edit (an explicit ""
	// clears the handshake-seeded note); nil keeps the seeded note.
	if noteOverride != nil {
		if err := validatePeerNoteLength(*noteOverride); err != nil {
			return nil, http.StatusBadRequest, err
		}
		p.Note = normalizePeerNote(*noteOverride)
	}

	selfHubID, selfHubName, _ := pm.Identity()
	selfHubBio := pm.HubBio()
	cleanSelfAddrs := selectPeerAddrs(selfAddrs, 4)
	now := pm.now()
	nowUnix := now.Unix()

	if normalizePeerLinkMode(p.LinkMode) == peerLinkPullServer {
		if p.InboundHash == "" {
			return nil, http.StatusConflict, fmt.Errorf("缺少对端握手凭证，请拒绝后让对方重新发起申请")
		}
		actPayload, _ := json.Marshal(peerPairActivateReq{
			HubID:       selfHubID,
			HubName:     selfHubName,
			Bio:         selfHubBio,
			Avatar:      pm.localAssistantAvatar(),
			Addrs:       cleanSelfAddrs,
			ProtocolVer: peerProtocolVer,
		})
		tx, err := pm.db.Begin()
		if err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("激活好友状态失败：%w", err)
		}
		defer tx.Rollback()
		res, err := tx.Exec(`
			UPDATE peers
			SET name=?, note=?, mode=?, status='active', last_error='', last_error_at=0, revoked_reason='', last_ok_at=?, last_active_at=?, updated_at=?
			WHERE id=? AND status='pending_incoming'`,
			p.Name, p.Note, p.Mode, nowUnix, nowUnix, nowUnix, p.ID)
		if err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("激活好友状态失败：%w", err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, http.StatusConflict, fmt.Errorf("%s 当前不在待审批状态", p.Name)
		}
		expUnix := now.Add(peerOutboxTTL).Unix()
		if _, err := tx.Exec(`
			INSERT INTO peer_outbox(id, peer_id, event_type, msg_id, payload, created_at, expires_at)
			VALUES(?,?,?,?,?,?,?)`,
			newPeerOutboxID(), p.ID, "activate", "", string(actPayload), nowUnix, expUnix); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("写入激活事件失败：%w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("激活好友状态失败：%w", err)
		}
		pm.invalidateSummaryCache()

		p.Status = "active"
		p.LastError = ""
		p.LastErrorAt = 0
		p.RevokedReason = ""
		p.LastOKAt = nowUnix
		p.LastActiveAt = nowUnix
		p.UpdatedAt = nowUnix
		pm.clearAuthFailState(p.ID)
		pm.wakePollWaiter(p.ID, pollWakeSignal{kind: pollWakeEvent})
		if pm.sp != nil {
			pm.sp.mu.Lock()
			reqEntryID := pm.sp.latestEntryIDByRefLocked("peer-req:" + p.ID)
			pm.sp.addEntryLocked("event", mainThread, fmt.Sprintf("已通过 %s 的好狗友申请", p.Name), "peer:"+p.ID, "done")
			mgr := pm.sp.integrations
			pm.sp.mu.Unlock()
			if reqEntryID != "" && mgr != nil {
				go mgr.SyncResolved(context.Background(), reqEntryID, fmt.Sprintf("已通过 %s 的好狗友申请", p.Name), "")
			}
		}
		pm.notifyChanged()
		counts := pm.todayCountsByPeer()
		v := peerToView(p, counts[p.ID])
		pm.enrichPeerView(&v, p, pm.outboxPendingForPeer(p.ID))
		return &v, http.StatusOK, nil
	}

	tokAtoB := ""
	if pm.secrets != nil {
		tokAtoB = pm.secrets.GetKey("peer:"+p.ID, "outbound_token")
	}
	if tokAtoB == "" {
		return nil, http.StatusConflict, fmt.Errorf("缺少对端握手凭证，请拒绝后让对方重新发起申请")
	}

	if p.InboundHash != "" {
		// Legacy v0.3.0-v0.3.2 requester already holds the gated token; verify reachability before activating.
		chosenAddr, probeErr := probeRemotePing(ctx, p.Addrs, tokAtoB, 4*time.Second)
		if probeErr != nil {
			return nil, http.StatusBadGateway, fmt.Errorf("无法联系对方完成激活（对方 Hub 可能不在线或已取消申请）：%v", probeErr)
		}
		p.Addrs = moveAddrFirst(p.Addrs, chosenAddr)
	} else {
		// Modern v0.3.3+ requester: mint fresh 256-bit token and push activation to Side B.
		tokForB := newPeerToken()
		actBody, _ := json.Marshal(peerPairActivateReq{
			HubID:             selfHubID,
			HubName:           selfHubName,
			Bio:               selfHubBio,
			Avatar:            pm.localAssistantAvatar(),
			Addrs:             cleanSelfAddrs,
			OutboundTokenForB: tokForB,
			ProtocolVer:       peerProtocolVer,
		})
		chosenAddr, actResp, errCode, err := activateRemotePeer(ctx, p.Addrs, p.HubID, tokAtoB, actBody, "对方已撤回好友申请或拒绝连接，请点击「拒绝」清理该条记录", "无法联系对方完成激活（对方 Hub 当前不在线），请待对方在线后重试")
		if err != nil {
			return nil, errCode, err
		}
		p.InboundHash = hashToken(tokForB)
		p.Addrs = moveAddrFirst(selectPeerAddrs(append(p.Addrs, actResp.Addrs...), 6), chosenAddr)
		if actResp.ProtocolVer > 0 {
			p.ProtocolVer = actResp.ProtocolVer
		}
		// The activate response carries the activated peer's freshest avatar;
		// an empty value from an older peer keeps the avatar from its accept.
		if av := SanitizePeerAvatar(actResp.Avatar); av != "" {
			p.Avatar = av
		}
	}

	p.Status = "active"
	p.LastError = ""
	p.LastErrorAt = 0
	p.RevokedReason = ""
	p.LastOKAt = nowUnix
	p.LastActiveAt = nowUnix
	p.UpdatedAt = nowUnix
	if err := pm.savePeer(p); err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("激活好友状态失败：%w", err)
	}
	pm.clearAuthFailState(p.ID)
	if pm.sp != nil {
		pm.sp.mu.Lock()
		reqEntryID := pm.sp.latestEntryIDByRefLocked("peer-req:" + p.ID)
		pm.sp.addEntryLocked("event", mainThread, fmt.Sprintf("已通过 %s 的好狗友申请，双方已直连", p.Name), "peer:"+p.ID, "done")
		mgr := pm.sp.integrations
		pm.sp.mu.Unlock()
		if reqEntryID != "" && mgr != nil {
			go mgr.SyncResolved(context.Background(), reqEntryID, fmt.Sprintf("已通过 %s 的好狗友申请", p.Name), "")
		}
	}
	pm.notifyChanged()
	counts := pm.todayCountsByPeer()
	v := peerToView(p, counts[p.ID])
	return &v, http.StatusOK, nil
}

// ActivateOutgoingPeer handles Side B's `POST /api/peer/pair/activate` once
// Side A approves the friend request and delivers Side B's outbound token.
func (pm *PeerManager) ActivateOutgoingPeer(p *Peer, req peerPairActivateReq, selfAddrs []string) (*peerPairActivateResp, int, error) {
	if p == nil || p.Status != "pending_outgoing" {
		return nil, http.StatusConflict, fmt.Errorf("当前没有等待通过的好友申请")
	}
	if strings.TrimSpace(req.HubID) != p.HubID {
		return nil, http.StatusBadRequest, fmt.Errorf("Hub 标识不匹配")
	}
	tokForB := strings.TrimSpace(req.OutboundTokenForB)
	if !isValidPeerTokenFormat(tokForB) {
		return nil, http.StatusBadRequest, fmt.Errorf("激活令牌格式无效")
	}

	nowUnix := pm.now().Unix()
	if len(req.Addrs) > 0 {
		p.Addrs = selectPeerAddrs(append(p.Addrs, req.Addrs...), 6)
	}
	if req.ProtocolVer > 0 {
		p.ProtocolVer = req.ProtocolVer
	}
	// The activate push carries the approver's bio as a late seed for older
	// accept responses; only fill an empty note so owner edits are preserved.
	if p.Note == "" {
		if b := normalizePeerBio(req.Bio); b != "" {
			p.Note = normalizePeerNote(b)
		}
	}
	// The approver's avatar in this push is the authoritative fresh snapshot
	// (an empty/absent value means the default mark, including older senders
	// that never carry the field).
	p.Avatar = SanitizePeerAvatar(req.Avatar)
	p.Status = "active"
	p.LastError = ""
	p.LastErrorAt = 0
	p.RevokedReason = ""
	p.LastOKAt = nowUnix
	p.LastActiveAt = nowUnix
	p.UpdatedAt = nowUnix
	if err := pm.savePeer(p); err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("激活好友状态失败：%w", err)
	}
	pm.clearAuthFailState(p.ID)
	if pm.secrets != nil {
		if err := pm.secrets.Update("peer:"+p.ID, map[string]string{"outbound_token": tokForB}); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("保存出站令牌失败：%w", err)
		}
	}
	if pm.sp != nil {
		pm.sp.mu.Lock()
		pm.sp.addEntryLocked("event", mainThread, fmt.Sprintf("%s 已通过你的好狗友申请，现在可以双向协作了", p.Name), "peer:"+p.ID, "done")
		pm.sp.mu.Unlock()
	}
	pm.notifyChanged()

	selfHubID, selfHubName, _ := pm.Identity()
	return &peerPairActivateResp{
		OK:          true,
		HubID:       selfHubID,
		HubName:     selfHubName,
		Avatar:      pm.localAssistantAvatar(),
		Addrs:       selectPeerAddrs(selfAddrs, 4),
		ProtocolVer: peerProtocolVer,
	}, http.StatusOK, nil
}

// approvePendingRepair atomically promotes a staged renewal from
// peer_pending_repairs onto an existing peer row after explicit owner approval,
// preserving local name/note/mode/auto_approve_send and Pal Circle memberships.
func (pm *PeerManager) approvePendingRepair(ctx context.Context, p *Peer, repair *peerPendingRepair, nameOverride, modeOverride string, noteOverride *string, selfAddrs []string) (*PeerView, int, error) {
	if strings.TrimSpace(modeOverride) != "" {
		m, ok := normalizePeerMode(modeOverride)
		if !ok {
			return nil, http.StatusBadRequest, fmt.Errorf("不支持的接待级别 %q（可选 notify | advise | propose）", modeOverride)
		}
		p.Mode = m
	}
	if n := strings.TrimSpace(nameOverride); n != "" {
		if r := []rune(n); len(r) > 40 {
			n = string(r[:40])
		}
		p.Name = n
	}
	if noteOverride != nil {
		if err := validatePeerNoteLength(*noteOverride); err != nil {
			return nil, http.StatusBadRequest, err
		}
		p.Note = normalizePeerNote(*noteOverride)
	} else if p.Note == "" && repair.RemoteBio != "" {
		p.Note = normalizePeerNote(repair.RemoteBio)
	}

	selfHubID, selfHubName, _ := pm.Identity()
	selfHubBio := pm.HubBio()
	cleanSelfAddrs := selectPeerAddrs(selfAddrs, 4)
	now := pm.now()
	nowUnix := now.Unix()
	prevLinkMode := normalizePeerLinkMode(p.LinkMode)
	nextLinkMode := normalizePeerLinkMode(repair.LinkMode)
	nextAvatar := SanitizePeerAvatar(repair.RemoteAvatar)
	if nextAvatar == "" {
		nextAvatar = p.Avatar
	}

	if nextLinkMode == peerLinkPullServer {
		if repair.InboundHash == "" {
			return nil, http.StatusConflict, fmt.Errorf("缺少对端重配握手凭证，请忽略后让对方重新发起申请")
		}
		actPayload, _ := json.Marshal(peerPairActivateReq{
			HubID:       selfHubID,
			HubName:     selfHubName,
			Bio:         selfHubBio,
			Avatar:      pm.localAssistantAvatar(),
			Addrs:       cleanSelfAddrs,
			ProtocolVer: peerProtocolVer,
		})
		tx, err := pm.db.Begin()
		if err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("激活重配状态失败：%w", err)
		}
		defer tx.Rollback()
		if _, err := tx.Exec(`
			UPDATE peers
			SET name=?, note=?, mode=?, avatar=?, addrs='[]', status='active', link_mode='pull_server',
			    inbound_hash=?, protocol_ver=?, last_error='', last_error_at=0, revoked_reason='',
			    last_ok_at=?, last_active_at=?, updated_at=?
			WHERE id=?`,
			p.Name, p.Note, p.Mode, nextAvatar, repair.InboundHash, repair.ProtocolVer, nowUnix, nowUnix, nowUnix, p.ID); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("激活重配状态失败：%w", err)
		}
		if _, err := tx.Exec(`DELETE FROM peer_pending_repairs WHERE peer_id = ?`, p.ID); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("清理暂存重配记录失败：%w", err)
		}
		if _, err := tx.Exec(`DELETE FROM peer_outbox WHERE peer_id = ? AND event_type = 'activate'`, p.ID); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("更新激活事件失败：%w", err)
		}
		expUnix := now.Add(peerOutboxTTL).Unix()
		if _, err := tx.Exec(`
			INSERT INTO peer_outbox(id, peer_id, event_type, msg_id, payload, created_at, expires_at)
			VALUES(?,?,?,?,?,?,?)`,
			newPeerOutboxID(), p.ID, "activate", "", string(actPayload), nowUnix, expUnix); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("写入激活事件失败：%w", err)
		}
		if err := tx.Commit(); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("激活重配状态失败：%w", err)
		}
		if pm.secrets != nil {
			_ = pm.secrets.Delete("peer:" + p.ID)
			_ = pm.secrets.Delete("peer-repair:" + p.ID)
		}
		pm.invalidateSummaryCache()
		p.Status = "active"
		p.LinkMode = peerLinkPullServer
		p.Addrs = []string{}
		p.Avatar = nextAvatar
		p.InboundHash = repair.InboundHash
		p.ProtocolVer = repair.ProtocolVer
		p.LastError = ""
		p.LastErrorAt = 0
		p.RevokedReason = ""
		p.LastOKAt = nowUnix
		p.LastActiveAt = nowUnix
		p.UpdatedAt = nowUnix
		pm.clearAuthFailState(p.ID)
		pm.closePollWaiter(p.ID)
		pm.wakePollWaiter(repairPollWaiterKey(p.ID), pollWakeSignal{kind: pollWakeEvent})
		if prevLinkMode == peerLinkPullClient {
			pm.reconcilePollers()
		}
		if pm.sp != nil {
			pm.sp.mu.Lock()
			reqEntryID := pm.sp.latestEntryIDByRefLocked("peer-req:" + p.ID)
			pm.sp.addEntryLocked("event", mainThread, fmt.Sprintf("已通过 %s 的好狗友重配申请", p.Name), "peer:"+p.ID, "done")
			mgr := pm.sp.integrations
			pm.sp.mu.Unlock()
			if reqEntryID != "" && mgr != nil {
				go mgr.SyncResolved(context.Background(), reqEntryID, fmt.Sprintf("已通过 %s 的好狗友重配申请", p.Name), "")
			}
		}
		pm.notifyChanged()
		counts := pm.todayCountsByPeer()
		v := peerToView(p, counts[p.ID])
		pm.enrichPeerView(&v, p, pm.outboxPendingForPeer(p.ID))
		return &v, http.StatusOK, nil
	}

	tokAtoB := ""
	if pm.secrets != nil {
		tokAtoB = pm.secrets.GetKey("peer-repair:"+p.ID, "outbound_token")
	}
	if tokAtoB == "" {
		return nil, http.StatusConflict, fmt.Errorf("缺少对端重配握手凭证，请忽略后让对方重新发起申请")
	}

	nextAddrs := append([]string(nil), repair.Addrs...)
	nextInboundHash := repair.InboundHash
	nextProtoVer := repair.ProtocolVer

	if nextInboundHash != "" {
		chosenAddr, probeErr := probeRemotePing(ctx, nextAddrs, tokAtoB, 4*time.Second)
		if probeErr != nil {
			return nil, http.StatusBadGateway, fmt.Errorf("无法联系对方完成重配激活（对方 Hub 可能不在线或已取消申请）：%v", probeErr)
		}
		nextAddrs = moveAddrFirst(nextAddrs, chosenAddr)
	} else {
		tokForB := newPeerToken()
		actBody, _ := json.Marshal(peerPairActivateReq{
			HubID:             selfHubID,
			HubName:           selfHubName,
			Bio:               selfHubBio,
			Avatar:            pm.localAssistantAvatar(),
			Addrs:             cleanSelfAddrs,
			OutboundTokenForB: tokForB,
			ProtocolVer:       peerProtocolVer,
		})
		chosenAddr, actResp, errCode, err := activateRemotePeer(ctx, nextAddrs, p.HubID, tokAtoB, actBody, "对方已撤回重配申请或拒绝连接，请点击「忽略」清理该条请求", "无法联系对方完成重配激活（对方 Hub 当前不在线），请待对方在线后重试")
		if err != nil {
			return nil, errCode, err
		}
		nextInboundHash = hashToken(tokForB)
		nextAddrs = moveAddrFirst(selectPeerAddrs(append(nextAddrs, actResp.Addrs...), 6), chosenAddr)
		if actResp.ProtocolVer > 0 {
			nextProtoVer = actResp.ProtocolVer
		}
		if av := SanitizePeerAvatar(actResp.Avatar); av != "" {
			nextAvatar = av
		}
	}

	tx, err := pm.db.Begin()
	if err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("激活重配状态失败：%w", err)
	}
	defer tx.Rollback()
	addrsJSON, _ := json.Marshal(selectPeerAddrs(nextAddrs, 6))
	if _, err := tx.Exec(`
		UPDATE peers
		SET name=?, note=?, mode=?, avatar=?, addrs=?, status='active', link_mode='direct',
		    inbound_hash=?, protocol_ver=?, last_error='', last_error_at=0, revoked_reason='',
		    last_ok_at=?, last_active_at=?, updated_at=?
		WHERE id=?`,
		p.Name, p.Note, p.Mode, nextAvatar, string(addrsJSON), nextInboundHash, nextProtoVer, nowUnix, nowUnix, nowUnix, p.ID); err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("激活重配状态失败：%w", err)
	}
	if _, err := tx.Exec(`DELETE FROM peer_pending_repairs WHERE peer_id = ?`, p.ID); err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("清理暂存重配记录失败：%w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("激活重配状态失败：%w", err)
	}
	if pm.secrets != nil {
		if err := pm.secrets.Update("peer:"+p.ID, map[string]string{"outbound_token": tokAtoB}); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("保存出站令牌失败：%w", err)
		}
		_ = pm.secrets.Delete("peer-repair:" + p.ID)
	}
	pm.invalidateSummaryCache()
	p.Status = "active"
	p.LinkMode = peerLinkDirect
	p.Addrs = selectPeerAddrs(nextAddrs, 6)
	p.Avatar = nextAvatar
	p.InboundHash = nextInboundHash
	p.ProtocolVer = nextProtoVer
	p.LastError = ""
	p.LastErrorAt = 0
	p.RevokedReason = ""
	p.LastOKAt = nowUnix
	p.LastActiveAt = nowUnix
	p.UpdatedAt = nowUnix
	pm.clearAuthFailState(p.ID)
	pm.closePollWaiter(repairPollWaiterKey(p.ID))
	if prevLinkMode == peerLinkPullServer {
		pm.closePollWaiter(p.ID)
	} else if prevLinkMode == peerLinkPullClient {
		pm.reconcilePollers()
	}
	if pm.sp != nil {
		pm.sp.mu.Lock()
		reqEntryID := pm.sp.latestEntryIDByRefLocked("peer-req:" + p.ID)
		pm.sp.addEntryLocked("event", mainThread, fmt.Sprintf("已通过 %s 的好狗友重配申请，双方已直连", p.Name), "peer:"+p.ID, "done")
		mgr := pm.sp.integrations
		pm.sp.mu.Unlock()
		if reqEntryID != "" && mgr != nil {
			go mgr.SyncResolved(context.Background(), reqEntryID, fmt.Sprintf("已通过 %s 的好狗友重配申请", p.Name), "")
		}
	}
	pm.notifyChanged()
	counts := pm.todayCountsByPeer()
	v := peerToView(p, counts[p.ID])
	pm.enrichPeerView(&v, p, pm.outboxPendingForPeer(p.ID))
	return &v, http.StatusOK, nil
}

// RejectPeer rejects an incoming `pending_incoming` friend request (or discards
// a staged pending renewal in `peer_pending_repairs` without modifying or
// deleting the existing peer or its Pal Circle memberships).
func (pm *PeerManager) RejectPeer(ctx context.Context, id string, block bool) (bool, int, error) {
	p, err := pm.GetPeer(id)
	if err != nil {
		return false, http.StatusInternalServerError, err
	}
	if p == nil {
		return false, http.StatusNotFound, fmt.Errorf("未找到好友申请 %q", id)
	}
	stagedRepair, err := pm.getPendingRepair(p.ID)
	if err != nil {
		return false, http.StatusInternalServerError, err
	}
	if stagedRepair != nil {
		repairOutTok := ""
		if pm.secrets != nil {
			repairOutTok = pm.secrets.GetKey("peer-repair:"+p.ID, "outbound_token")
		}
		if err := pm.deletePendingRepair(p.ID); err != nil {
			return false, http.StatusInternalServerError, err
		}
		if pm.secrets != nil {
			_ = pm.secrets.Delete("peer-repair:" + p.ID)
		}
		pm.wakePollWaiter(repairPollWaiterKey(p.ID), pollWakeSignal{kind: pollWakeRevoke, reason: "rejected"})
		if pm.sp != nil {
			pm.sp.mu.Lock()
			reqEntryID := pm.sp.latestEntryIDByRefLocked("peer-req:" + p.ID)
			mgr := pm.sp.integrations
			pm.sp.mu.Unlock()
			if reqEntryID != "" && mgr != nil {
				go mgr.SyncResolved(context.Background(), reqEntryID, fmt.Sprintf("已忽略 %s 的好狗友重配申请（保留原连接）", p.Name), "")
			}
		}
		pm.notifyChanged()
		if repairOutTok != "" && len(stagedRepair.Addrs) > 0 {
			addrs := append([]string(nil), stagedRepair.Addrs...)
			go notifyRemoteRevoke(addrs, p.HubID, repairOutTok, "rejected")
		}
		return false, http.StatusOK, nil
	}
	if p.Status != "pending_incoming" {
		return false, http.StatusConflict, fmt.Errorf("%s 当前不在待审批状态", p.Name)
	}

	outTok := ""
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
	pm.mu.Lock()
	delete(pm.peerBuckets, p.ID)
	delete(pm.autoSendLimiters, p.ID)
	delete(pm.authFailStates, p.ID)
	delete(pm.lastPollAt, p.ID)
	delete(pm.lastPollDBSync, p.ID)
	delete(pm.pendingLastOK, p.ID)
	delete(pm.clientPollOnline, p.ID)
	pm.invalidateSummaryCacheLocked()
	pm.mu.Unlock()
	reason := "rejected"
	if block {
		reason = "blocked"
	}
	if normalizePeerLinkMode(p.LinkMode) == peerLinkPullServer {
		pm.wakePollWaiter(p.ID, pollWakeSignal{kind: pollWakeRevoke, reason: reason})
	}
	if pm.sp != nil {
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

	if outTok != "" && len(p.Addrs) > 0 {
		addrs := append([]string(nil), p.Addrs...)
		go notifyRemoteRevoke(addrs, p.HubID, outTok, reason)
	}
	return block, http.StatusOK, nil
}

func probeRemotePing(ctx context.Context, addrs []string, bearerTok string, timeout time.Duration) (string, error) {
	client := newPeerHTTPClient(timeout)
	var lastErr error
	for _, addr := range addrs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr+"/api/peer/ping", nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Authorization", "Bearer "+bearerTok)
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, peerMaxReqBytes))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var pr struct {
				OK bool `json:"ok"`
			}
			if json.Unmarshal(raw, &pr) == nil && pr.OK {
				return addr, nil
			}
		}
		lastErr = fmt.Errorf("%s 返回 HTTP %d", addr, resp.StatusCode)
	}
	if lastErr == nil {
		lastErr = errors.New("无可用地址")
	}
	return "", lastErr
}

func moveAddrFirst(addrs []string, target string) []string {
	out := make([]string, 0, len(addrs)+1)
	if target != "" {
		out = append(out, target)
	}
	for _, a := range addrs {
		if a != "" && a != target && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}
