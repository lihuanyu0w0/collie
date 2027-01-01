package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ---------------------------------------------------------------- SQLite CRUD

func scanPeer(scan func(dest ...any) error) (*Peer, error) {
	var p Peer
	var addrsRaw string
	var autoApproveInt int
	if err := scan(
		&p.ID, &p.HubID, &p.Name, &addrsRaw, &p.Mode, &p.Status,
		&p.InboundHash, &p.ProtocolVer, &p.LastOKAt, &p.LastActiveAt, &p.CreatedAt, &p.UpdatedAt,
		&p.Note, &p.Avatar, &p.LinkMode, &autoApproveInt,
		&p.LastError, &p.LastErrorAt, &p.RevokedReason,
	); err != nil {
		return nil, err
	}
	p.AutoApproveSend = autoApproveInt != 0
	_ = json.Unmarshal([]byte(addrsRaw), &p.Addrs)
	if p.Addrs == nil {
		p.Addrs = []string{}
	}
	// Defense-in-depth: every inbound avatar is sanitized before write, but a
	// hand-edited/legacy row must never reach the UI as SVG or an external URL.
	p.Avatar = SanitizePeerAvatar(p.Avatar)
	if p.Mode == "" {
		p.Mode = "advise"
	}
	if p.Status == "" {
		p.Status = "active"
	}
	p.LinkMode = normalizePeerLinkMode(p.LinkMode)
	return &p, nil
}

const peerSelectCols = `id, hub_id, name, addrs, mode, status, inbound_hash, protocol_ver,
		       last_ok_at, last_active_at, created_at, updated_at, note, avatar, link_mode, auto_approve_send,
		       last_error, last_error_at, revoked_reason`

func (pm *PeerManager) overlayPendingLastOKLocked(p *Peer) {
	if p == nil {
		return
	}
	if ts := pm.pendingLastOK[p.ID]; ts > p.LastOKAt {
		p.LastOKAt = ts
	}
	if ts := pm.inFlightLastOK[p.ID]; ts > p.LastOKAt {
		p.LastOKAt = ts
	}
}

func (pm *PeerManager) overlayPendingLastOK(p *Peer) {
	if pm == nil || p == nil {
		return
	}
	pm.mu.Lock()
	pm.overlayPendingLastOKLocked(p)
	pm.mu.Unlock()
}

func (pm *PeerManager) ListPeers() ([]*Peer, error) {
	if pm == nil || pm.db == nil {
		return nil, nil
	}
	rows, err := pm.readDB().Query(`SELECT ` + peerSelectCols + ` FROM peers ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Peer
	for rows.Next() {
		p, err := scanPeer(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	pm.mu.Lock()
	if len(pm.pendingLastOK) > 0 || len(pm.inFlightLastOK) > 0 {
		for _, p := range out {
			pm.overlayPendingLastOKLocked(p)
		}
	}
	pm.mu.Unlock()
	return out, nil
}

func (pm *PeerManager) GetPeer(id string) (*Peer, error) {
	if pm == nil || pm.db == nil {
		return nil, nil
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, nil
	}
	row := pm.readDB().QueryRow(`SELECT `+peerSelectCols+` FROM peers WHERE id = ?`, id)
	p, err := scanPeer(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err == nil {
		pm.overlayPendingLastOK(p)
	}
	return p, err
}

func (pm *PeerManager) GetPeerByHubID(hubID string) (*Peer, error) {
	if pm == nil || pm.db == nil {
		return nil, nil
	}
	hubID = strings.TrimSpace(hubID)
	if hubID == "" {
		return nil, nil
	}
	row := pm.readDB().QueryRow(`SELECT `+peerSelectCols+` FROM peers WHERE hub_id = ?`, hubID)
	p, err := scanPeer(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err == nil {
		pm.overlayPendingLastOK(p)
	}
	return p, err
}

func (pm *PeerManager) uniquePeerID(name, hubID string) string {
	base := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-"), "-")
	if len(base) > 20 {
		base = strings.Trim(base[:20], "-")
	}
	if base == "" {
		short := strings.TrimPrefix(strings.ToLower(hubID), "hub_")
		short = strings.Trim(slugRe.ReplaceAllString(short, ""), "-")
		if len(short) > 8 {
			short = short[:8]
		}
		if short != "" {
			base = "peer-" + short
		} else {
			base = "peer"
		}
	}
	taken := map[string]bool{}
	if list, err := pm.ListPeers(); err == nil {
		for _, p := range list {
			taken[p.ID] = true
		}
	}
	id := base
	for i := 2; taken[id]; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	return id
}

func (pm *PeerManager) savePeer(p *Peer) error {
	addrsJSON, _ := json.Marshal(selectPeerAddrs(p.Addrs, 6))
	avatar := SanitizePeerAvatar(p.Avatar)
	linkMode := normalizePeerLinkMode(p.LinkMode)
	_, err := pm.db.Exec(`
		INSERT INTO peers(id, hub_id, name, note, avatar, addrs, mode, status, link_mode, auto_approve_send, inbound_hash, protocol_ver,
		                  last_ok_at, last_active_at, last_error, last_error_at, revoked_reason, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(hub_id) DO UPDATE SET
			name=excluded.name,
			note=excluded.note,
			avatar=excluded.avatar,
			addrs=excluded.addrs,
			mode=excluded.mode,
			status=excluded.status,
			link_mode=excluded.link_mode,
			auto_approve_send=excluded.auto_approve_send,
			inbound_hash=excluded.inbound_hash,
			protocol_ver=excluded.protocol_ver,
			last_ok_at=excluded.last_ok_at,
			last_active_at=excluded.last_active_at,
			last_error=excluded.last_error,
			last_error_at=excluded.last_error_at,
			revoked_reason=excluded.revoked_reason,
			updated_at=excluded.updated_at`,
		p.ID, p.HubID, p.Name, p.Note, avatar, string(addrsJSON), p.Mode, p.Status, linkMode, boolToInt(p.AutoApproveSend), p.InboundHash, p.ProtocolVer,
		p.LastOKAt, p.LastActiveAt, p.LastError, p.LastErrorAt, p.RevokedReason, p.CreatedAt, p.UpdatedAt)
	if err == nil {
		pm.invalidateSummaryCache()
	}
	return err
}

// SetPeerAvatar stores a peer-synced avatar snapshot (already sanitized by the
// caller or re-sanitized here) and notifies UI subscribers when it changes.
func (pm *PeerManager) SetPeerAvatar(id, avatar string) error {
	if pm == nil || pm.db == nil {
		return nil
	}
	canonical := SanitizePeerAvatar(avatar)
	nowUnix := pm.now().Unix()
	res, err := pm.db.Exec(
		`UPDATE peers SET avatar=?, updated_at=? WHERE id=? AND avatar<>?`,
		canonical, nowUnix, id, canonical,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		pm.notifyChanged()
	}
	return nil
}

func (pm *PeerManager) IsHubBlocked(hubID string) bool {
	if pm == nil || strings.TrimSpace(hubID) == "" {
		return false
	}
	rdb := pm.readDB()
	if rdb == nil {
		return false
	}
	var hit string
	return rdb.QueryRow(`SELECT hub_id FROM peer_blocklist WHERE hub_id = ?`, strings.TrimSpace(hubID)).Scan(&hit) == nil
}

func (pm *PeerManager) ListBlocklist() ([]PeerBlockEntry, error) {
	if pm == nil {
		return []PeerBlockEntry{}, nil
	}
	rdb := pm.readDB()
	if rdb == nil {
		return []PeerBlockEntry{}, nil
	}
	rows, err := rdb.Query(`SELECT hub_id, name, blocked_at FROM peer_blocklist ORDER BY blocked_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PeerBlockEntry{}
	for rows.Next() {
		var e PeerBlockEntry
		var ts int64
		if err := rows.Scan(&e.HubID, &e.Name, &ts); err != nil {
			return nil, err
		}
		e.BlockedAt = time.Unix(ts, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (pm *PeerManager) UnblockHub(hubID string) (bool, error) {
	if pm == nil || pm.db == nil {
		return false, nil
	}
	res, err := pm.db.Exec(`DELETE FROM peer_blocklist WHERE hub_id = ?`, strings.TrimSpace(hubID))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		pm.notifyChanged()
	}
	return n > 0, nil
}

func (pm *PeerManager) todayCountsByPeer() map[string]int {
	out := map[string]int{}
	if pm == nil {
		return out
	}
	rdb := pm.readDB()
	if rdb == nil {
		return out
	}
	now := pm.now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	rows, err := rdb.Query(`SELECT peer_id, COUNT(*) FROM peer_messages WHERE created_at >= ? GROUP BY peer_id`, dayStart)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var pid string
		var cnt int
		if rows.Scan(&pid, &cnt) == nil {
			out[pid] = cnt
		}
	}
	return out
}

func peerToView(p *Peer, todayCount int) PeerView {
	v := PeerView{
		ID:              p.ID,
		HubID:           p.HubID,
		Name:            p.Name,
		Note:            p.Note,
		Avatar:          p.Avatar,
		Addrs:           append([]string{}, p.Addrs...),
		Mode:            p.Mode,
		Status:          p.Status,
		LinkMode:        normalizePeerLinkMode(p.LinkMode),
		AutoApproveSend: p.AutoApproveSend,
		ProtocolVer:     p.ProtocolVer,
		TodayCount:      todayCount,
		LastError:       p.LastError,
		RevokedReason:   p.RevokedReason,
		CreatedAt:       time.Unix(p.CreatedAt, 0),
		UpdatedAt:       time.Unix(p.UpdatedAt, 0),
	}
	if len(p.Addrs) > 0 {
		v.PrimaryAddr = p.Addrs[0]
	}
	if p.LastOKAt > 0 {
		t := time.Unix(p.LastOKAt, 0)
		v.LastOKAt = &t
	}
	if p.LastActiveAt > 0 {
		t := time.Unix(p.LastActiveAt, 0)
		v.LastActiveAt = &t
	}
	if p.LastErrorAt > 0 {
		t := time.Unix(p.LastErrorAt, 0)
		v.LastErrorAt = &t
	}
	return v
}

func (pm *PeerManager) enrichPeerView(v *PeerView, p *Peer, outboxPending int) {
	if pm == nil || v == nil || p == nil {
		return
	}
	mode := normalizePeerLinkMode(p.LinkMode)
	v.LinkMode = mode
	if mode == peerLinkPullServer || mode == peerLinkPullClient {
		v.PullOnline = p.Status == "active" && pm.isPullOnline(p.ID)
	}
	if mode == peerLinkPullServer {
		v.OutboxPending = outboxPending
	}
	if pm.sp != nil && peerStatusAllowsAutoApprove(p) && pm.sp.autoApproveAllowlist().matchPeer(p.ID, p) {
		v.AutoApproveByEnv = true
	}
}

func scanPendingRepair(scan func(dest ...any) error) (*peerPendingRepair, error) {
	var r peerPendingRepair
	var addrsRaw string
	var reqAppInt int
	if err := scan(
		&r.PeerID, &r.HubID, &r.RemoteName, &r.RemoteBio, &r.RemoteAvatar,
		&addrsRaw, &r.LinkMode, &r.InboundHash, &r.ProtocolVer, &reqAppInt, &r.CreatedAt,
	); err != nil {
		return nil, err
	}
	r.RequestApproval = reqAppInt != 0
	_ = json.Unmarshal([]byte(addrsRaw), &r.Addrs)
	if r.Addrs == nil {
		r.Addrs = []string{}
	}
	r.RemoteAvatar = SanitizePeerAvatar(r.RemoteAvatar)
	r.LinkMode = normalizePeerLinkMode(r.LinkMode)
	if r.ProtocolVer <= 0 {
		r.ProtocolVer = 1
	}
	return &r, nil
}

const peerPendingRepairCols = `peer_id, hub_id, remote_name, remote_bio, remote_avatar, addrs, link_mode, inbound_hash, protocol_ver, request_approval, created_at`

func (pm *PeerManager) getPendingRepair(peerID string) (*peerPendingRepair, error) {
	if pm == nil || strings.TrimSpace(peerID) == "" {
		return nil, nil
	}
	rdb := pm.readDB()
	if rdb == nil {
		return nil, nil
	}
	row := rdb.QueryRow(`SELECT `+peerPendingRepairCols+` FROM peer_pending_repairs WHERE peer_id = ?`, strings.TrimSpace(peerID))
	r, err := scanPendingRepair(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

func (pm *PeerManager) getPendingRepairByInboundHash(ctx context.Context, rdb *sql.DB, hash string) (*peerPendingRepair, error) {
	if rdb == nil || strings.TrimSpace(hash) == "" {
		return nil, nil
	}
	row := rdb.QueryRowContext(ctx, `SELECT `+peerPendingRepairCols+` FROM peer_pending_repairs WHERE inbound_hash = ?`, hash)
	r, err := scanPendingRepair(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

func (pm *PeerManager) listPendingRepairs() map[string]*peerPendingRepair {
	out := map[string]*peerPendingRepair{}
	if pm == nil {
		return out
	}
	rdb := pm.readDB()
	if rdb == nil {
		return out
	}
	rows, err := rdb.Query(`SELECT ` + peerPendingRepairCols + ` FROM peer_pending_repairs`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		if r, err := scanPendingRepair(rows.Scan); err == nil && r != nil {
			out[r.PeerID] = r
		}
	}
	return out
}

func (pm *PeerManager) savePendingRepair(r *peerPendingRepair) error {
	if pm == nil || pm.db == nil || r == nil {
		return errors.New("peer db unavailable")
	}
	addrsJSON, _ := json.Marshal(selectPeerAddrs(r.Addrs, 6))
	avatar := SanitizePeerAvatar(r.RemoteAvatar)
	linkMode := normalizePeerLinkMode(r.LinkMode)
	_, err := pm.db.Exec(`
		INSERT INTO peer_pending_repairs(peer_id, hub_id, remote_name, remote_bio, remote_avatar, addrs, link_mode, inbound_hash, protocol_ver, request_approval, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(peer_id) DO UPDATE SET
			hub_id=excluded.hub_id,
			remote_name=excluded.remote_name,
			remote_bio=excluded.remote_bio,
			remote_avatar=excluded.remote_avatar,
			addrs=excluded.addrs,
			link_mode=excluded.link_mode,
			inbound_hash=excluded.inbound_hash,
			protocol_ver=excluded.protocol_ver,
			request_approval=excluded.request_approval,
			created_at=excluded.created_at`,
		r.PeerID, r.HubID, r.RemoteName, r.RemoteBio, avatar, string(addrsJSON), linkMode, r.InboundHash, r.ProtocolVer, boolToInt(r.RequestApproval), r.CreatedAt)
	if err == nil {
		pm.invalidateSummaryCache()
	}
	return err
}

func (pm *PeerManager) deletePendingRepair(peerID string) error {
	if pm == nil || pm.db == nil || strings.TrimSpace(peerID) == "" {
		return nil
	}
	_, err := pm.db.Exec(`DELETE FROM peer_pending_repairs WHERE peer_id = ?`, strings.TrimSpace(peerID))
	if err == nil {
		pm.invalidateSummaryCache()
	}
	return err
}

func applyPendingRepairToView(v *PeerView, repair *peerPendingRepair) {
	if v == nil || repair == nil {
		return
	}
	v.PendingRepair = true
	if repair.CreatedAt > 0 {
		t := time.Unix(repair.CreatedAt, 0)
		v.PendingRepairAt = &t
	}
}

func (pm *PeerManager) ListViews() ([]PeerView, error) {
	list, err := pm.ListPeers()
	if err != nil {
		return nil, err
	}
	counts := pm.todayCountsByPeer()
	outboxCounts := pm.outboxCountsByPeer()
	repairs := pm.listPendingRepairs()
	out := make([]PeerView, 0, len(list))
	for _, p := range list {
		v := peerToView(p, counts[p.ID])
		pm.enrichPeerView(&v, p, outboxCounts[p.ID])
		applyPendingRepairToView(&v, repairs[p.ID])
		out = append(out, v)
	}
	return out, nil
}

func (pm *PeerManager) Summary() PeersSummary {
	if pm == nil {
		return PeersSummary{}
	}
	now := pm.now()
	ttl := pm.summaryCacheTTL()
	pm.mu.Lock()
	if pm.summaryCached && !now.Before(pm.summaryCachedAt) && now.Sub(pm.summaryCachedAt) < ttl {
		s := pm.summaryCache
		pm.mu.Unlock()
		return s
	}
	enabled := pm.enabled
	gen := pm.summaryGen
	pm.mu.Unlock()

	s := PeersSummary{Enabled: enabled}
	list, err := pm.ListPeers()
	if err != nil {
		return s
	}
	repairs := pm.listPendingRepairs()
	cutoff := now.Add(-15 * time.Minute).Unix()
	s.Total = len(list)
	pm.mu.Lock()
	s.Enabled = pm.enabled
	for _, p := range list {
		switch p.Status {
		case "active":
			s.Active++
			mode := normalizePeerLinkMode(p.LinkMode)
			if mode == peerLinkPullServer || mode == peerLinkPullClient {
				if pm.isPullOnlineLocked(p.ID, now) {
					s.Online++
				}
			} else if p.LastOKAt >= cutoff {
				s.Online++
			}
		case "paused":
			s.Paused++
		case "auth_failed":
			s.AuthFailed++
		case "revoked_by_peer":
			s.Revoked++
		case "pending_incoming":
			s.PendingIncoming++
		case "pending_outgoing":
			s.PendingOutgoing++
		}
		if p.Status != "pending_incoming" && repairs[p.ID] != nil {
			s.PendingIncoming++
		}
	}
	if pm.summaryGen == gen {
		pm.summaryCache = s
		pm.summaryCachedAt = now
		pm.summaryCached = true
	}
	pm.mu.Unlock()
	return s
}

func (pm *PeerManager) GetPeerView(peerID string) (*PeerView, error) {
	if pm == nil || pm.db == nil || strings.TrimSpace(peerID) == "" {
		return nil, nil
	}
	p, err := pm.GetPeer(peerID)
	if err != nil || p == nil {
		return nil, err
	}
	counts := pm.todayCountsByPeer()
	v := peerToView(p, counts[p.ID])
	pm.enrichPeerView(&v, p, pm.outboxPendingForPeer(p.ID))
	if r, _ := pm.getPendingRepair(p.ID); r != nil {
		applyPendingRepairToView(&v, r)
	}
	return &v, nil
}

func (pm *PeerManager) insertPeerMessage(m PeerMessage) error {
	if pm == nil || pm.db == nil {
		return nil
	}
	_, err := pm.writePeerMessage(pm.db, m)
	return err
}

func (pm *PeerManager) writePeerMessage(db sqlExecer, m PeerMessage) (sql.Result, error) {
	if m.CreatedAt.IsZero() {
		m.CreatedAt = pm.now()
	}
	return db.Exec(`INSERT INTO peer_messages(msg_id, peer_id, topic_id, thread, direction, kind, subject, body, in_reply_to, trigger_id, entry_id, status, hop, broadcast_id, meta_json, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(msg_id) DO NOTHING`,
		m.MsgID, m.PeerID, m.TopicID, m.Thread, m.Direction, m.Kind, m.Subject,
		m.Body, m.InReplyTo, m.TriggerID, m.EntryID, m.Status, m.Hop, m.BroadcastID, m.MetaJSON, m.CreatedAt.Unix())
}

func (pm *PeerManager) hasPeerMessage(msgID string) bool {
	if pm == nil || strings.TrimSpace(msgID) == "" {
		return false
	}
	rdb := pm.readDB()
	if rdb == nil {
		return false
	}
	var hit string
	return rdb.QueryRow(`SELECT msg_id FROM peer_messages WHERE msg_id = ?`, strings.TrimSpace(msgID)).Scan(&hit) == nil
}

func (pm *PeerManager) findPeerMessage(msgID string) (*PeerMessage, error) {
	if pm == nil || strings.TrimSpace(msgID) == "" {
		return nil, nil
	}
	rdb := pm.readDB()
	if rdb == nil {
		return nil, nil
	}
	var m PeerMessage
	var ts int64
	err := rdb.QueryRow(`
		SELECT msg_id, peer_id, topic_id, thread, direction, kind, subject, body, in_reply_to, trigger_id, entry_id, status, hop, broadcast_id, meta_json, created_at
		FROM peer_messages WHERE msg_id = ?`, strings.TrimSpace(msgID)).Scan(
		&m.MsgID, &m.PeerID, &m.TopicID, &m.Thread, &m.Direction, &m.Kind, &m.Subject, &m.Body,
		&m.InReplyTo, &m.TriggerID, &m.EntryID, &m.Status, &m.Hop, &m.BroadcastID, &m.MetaJSON, &ts)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.CreatedAt = time.Unix(ts, 0)
	return &m, nil
}
