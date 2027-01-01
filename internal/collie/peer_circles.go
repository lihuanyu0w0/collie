package collie

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	peerCirclesKVKey           = "peer_circles_v1"
	peerCircleMaxCount         = 32
	peerCircleMaxMembers       = 16
	peerBroadcastMaxAudience   = peerCircleMaxMembers + 1 // sender + up to 16 active circle members
	peerCircleNameMaxRunes     = 40
	peerBroadcastReplyPolicy   = "sender_only"
	peerBroadcastRetryWindow   = 2 * time.Hour
	peerBroadcastRetryRateWin  = 5 * time.Minute
	peerBroadcastRetryRateMax  = 6
	peerBroadcastContentDedup  = 24 * time.Hour
	peerBroadcastFanoutWorkers = 4
	peerCircleAutoSendWindow   = 10 * time.Minute
	peerCircleAutoSendMax      = 4
	peerBroadcastClarifyTTL    = 24 * time.Hour
)

type broadcastRetryLockEntry struct {
	mu   sync.Mutex
	refs int
}

var (
	peerCircleIDRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	peerBroadcastIDRe = regexp.MustCompile(`^bc_[a-f0-9]{8,32}$`)
)

// PeerCircle is a local named pal list with an optional default topic anchor.
// Persisted as JSON in SQLite kv['peer_circles_v1'] (zero extra tables).
type PeerCircle struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Topic     string   `json:"topic,omitempty"`
	MemberIDs []string `json:"member_ids"`
	CreatedAt int64    `json:"created_at"`
	UpdatedAt int64    `json:"updated_at"`
}

// PeerCircleMemberView summarizes a circle member's local status for UI/CLI.
type PeerCircleMemberView struct {
	ID              string `json:"id"`
	HubID           string `json:"hub_id,omitempty"`
	Name            string `json:"name"`
	Status          string `json:"status"`
	LinkMode        string `json:"link_mode,omitempty"`
	PullOnline      bool   `json:"pull_online,omitempty"`
	AutoApproveSend bool   `json:"auto_approve_send,omitempty"`
}

// PeerCircleView is the enriched HTTP/CLI representation of a local circle.
type PeerCircleView struct {
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Topic       string                 `json:"topic,omitempty"`
	Note        string                 `json:"note,omitempty"`
	MemberIDs   []string               `json:"member_ids"`
	Members     []PeerCircleMemberView `json:"members"`
	MemberCount int                    `json:"member_count"`
	ActiveCount int                    `json:"active_count"`
	CreatedAt   time.Time              `json:"created_at"`
	UpdatedAt   time.Time              `json:"updated_at"`
}

// PeerBroadcastAudience identifies a recipient on the wire without leaking
// addresses, tokens, or local private remarks.
type PeerBroadcastAudience struct {
	HubID string `json:"hub_id"`
	Name  string `json:"name,omitempty"`
}

// PeerBroadcastMeta is the strictly additive optional wire block on
// PeerInboxPayload for one-way 1-to-N Pal Circle broadcasts.
type PeerBroadcastMeta struct {
	ID          string                  `json:"id"`
	CircleID    string                  `json:"circle_id"`
	CircleName  string                  `json:"circle_name"`
	ReplyPolicy string                  `json:"reply_policy"` // always "sender_only"
	AudienceCnt int                     `json:"audience_count"`
	Audience    []PeerBroadcastAudience `json:"audience,omitempty"`
}

type peerMessageBroadcastMeta struct {
	Broadcast     *PeerBroadcastMeta `json:"broadcast,omitempty"`
	ContentSHA256 string             `json:"content_sha256,omitempty"`
	Error         string             `json:"error,omitempty"`
}

// PeerBroadcastAudienceView maps a wire audience entry to local peer names.
type PeerBroadcastAudienceView struct {
	HubID    string `json:"hub_id"`
	PeerID   string `json:"peer_id,omitempty"`
	Name     string `json:"name"`
	IsSelf   bool   `json:"is_self,omitempty"`
	IsSender bool   `json:"is_sender,omitempty"`
	Paired   bool   `json:"paired,omitempty"`
}

// PeerBroadcastRecipientView reports per-recipient fan-out delivery status.
type PeerBroadcastRecipientView struct {
	PeerID    string `json:"peer_id"`
	HubID     string `json:"hub_id,omitempty"`
	PeerName  string `json:"peer_name"`
	MsgID     string `json:"msg_id,omitempty"`
	Status    string `json:"status"` // delivered | queued | failed | pending
	LinkMode  string `json:"link_mode,omitempty"`
	Addr      string `json:"addr,omitempty"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
	Duplicate bool   `json:"duplicate,omitempty"`
	Error     string `json:"error,omitempty"`
}

// PeerBroadcastView is returned by GET /api/super/peers/broadcasts/{id} and
// hydrated onto inbound broadcast PeerMessage entries for UI inspection.
type PeerBroadcastView struct {
	BroadcastID    string                       `json:"broadcast_id"`
	CircleID       string                       `json:"circle_id"`
	CircleName     string                       `json:"circle_name"`
	TopicID        string                       `json:"topic_id"`
	Kind           string                       `json:"kind"`
	Subject        string                       `json:"subject,omitempty"`
	Body           string                       `json:"body,omitempty"`
	ReplyPolicy    string                       `json:"reply_policy"`
	AudienceCount  int                          `json:"audience_count"`
	Audience       []PeerBroadcastAudienceView  `json:"audience,omitempty"`
	Recipients     []PeerBroadcastRecipientView `json:"recipients,omitempty"`
	DeliveredCount int                          `json:"delivered_count,omitempty"`
	QueuedCount    int                          `json:"queued_count,omitempty"`
	FailedCount    int                          `json:"failed_count,omitempty"`
	Retryable      bool                         `json:"retryable,omitempty"`
	CreatedAt      *time.Time                   `json:"created_at,omitempty"`
}

type PeerCircleSendRequest struct {
	TopicID         string `json:"topic_id,omitempty"`
	Kind            string `json:"kind,omitempty"` // fyi | ask (default fyi)
	Subject         string `json:"subject,omitempty"`
	Body            string `json:"body"`
	Hop             int    `json:"hop,omitempty"`         // must be 0 or 1
	InReplyTo       string `json:"in_reply_to,omitempty"` // must be empty for broadcasts
	Confirm         bool   `json:"confirm"`
	ApprovalToken   string `json:"approval_token,omitempty"`
	ApprovalSession string `json:"session_id,omitempty"`
	ApprovalPane    string `json:"pane_id,omitempty"`
	ApprovalThread  string `json:"thread,omitempty"`
	Preview         bool   `json:"preview,omitempty"`
}

type PeerCircleSendResult struct {
	OK               bool                         `json:"ok"`
	Preview          bool                         `json:"preview,omitempty"`
	BroadcastID      string                       `json:"broadcast_id,omitempty"`
	CircleID         string                       `json:"circle_id"`
	CircleName       string                       `json:"circle_name"`
	TopicID          string                       `json:"topic_id"`
	Kind             string                       `json:"kind"`
	Subject          string                       `json:"subject"`
	ApprovalAction   string                       `json:"approval_action,omitempty"`
	ApprovalTarget   string                       `json:"approval_target,omitempty"`
	PayloadSHA256    string                       `json:"payload_sha256,omitempty"`
	AutoApproved     bool                         `json:"auto_approved,omitempty"`
	AutoSendEligible bool                         `json:"auto_send_eligible,omitempty"`
	DeliveredCount   int                          `json:"delivered_count"`
	QueuedCount      int                          `json:"queued_count"`
	FailedCount      int                          `json:"failed_count"`
	SkippedCount     int                          `json:"skipped_count"`
	RetriedCount     int                          `json:"retried_count,omitempty"`
	Recipients       []PeerBroadcastRecipientView `json:"recipients"`
	Skipped          []PeerCircleMemberView       `json:"skipped,omitempty"`
	EntryID          string                       `json:"entry_id,omitempty"`
}

func newPeerBroadcastID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "bc_" + hex.EncodeToString(b)
}

// deterministicBroadcastMsgID derives a stable per-recipient msg_id so
// retries and network jitter reuse existing receiver-side idempotency.
func deterministicBroadcastMsgID(broadcastID, hubID string) string {
	return "pm_" + sha256HexString(strings.TrimSpace(broadcastID) + ":" + strings.TrimSpace(hubID))[:20]
}

// CanonicalPeerBroadcastPayload produces an unambiguous structured JSON array
// hashed by approval_payload_sha256, binding sorted active recipients and
// exact field boundaries (immune to newline/delimiter smuggling between
// subject and body) to prevent TOCTOU tampering between approval and fan-out.
func CanonicalPeerBroadcastPayload(circleID, topicID, kind string, activePeerIDs []string, subject, body string) string {
	ids := make([]string, len(activePeerIDs))
	copy(ids, activePeerIDs)
	sort.Strings(ids)
	raw, _ := json.Marshal([]any{
		approvalActionPeerBroadcast,
		strings.TrimSpace(circleID),
		strings.TrimSpace(topicID),
		strings.ToLower(strings.TrimSpace(kind)),
		ids,
		strings.TrimSpace(subject),
		strings.TrimSpace(body),
	})
	return string(raw)
}

// PeerBroadcastPayloadSHA256 computes the 64-hex SHA-256 digest locked by a
// single batch approval card for Pal Circle broadcasts.
func PeerBroadcastPayloadSHA256(circleID, topicID, kind string, activePeerIDs []string, subject, body string) string {
	return sha256HexString(CanonicalPeerBroadcastPayload(circleID, topicID, kind, activePeerIDs, subject, body))
}

func peerBroadcastContentSHA256(circleID, topicID, body string) string {
	return sha256HexString(strings.Join([]string{
		strings.TrimSpace(circleID),
		strings.TrimSpace(topicID),
		strings.TrimSpace(body),
	}, "\n"))
}

func encodePeerBroadcastMetaJSON(bc *PeerBroadcastMeta, contentSHA, errMsg string) string {
	m := peerMessageBroadcastMeta{
		Broadcast:     bc,
		ContentSHA256: strings.TrimSpace(contentSHA),
		Error:         strings.TrimSpace(errMsg),
	}
	if m.Broadcast == nil && m.ContentSHA256 == "" && m.Error == "" {
		return ""
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return string(raw)
}

func decodePeerBroadcastMetaJSON(raw string) *peerMessageBroadcastMeta {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var m peerMessageBroadcastMeta
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil
	}
	return &m
}

// ---------------------------------------------------------------- local circles CRUD

func (pm *PeerManager) loadCirclesLocked() ([]PeerCircle, error) {
	if pm == nil || pm.db == nil {
		return []PeerCircle{}, nil
	}
	var raw string
	err := pm.db.QueryRow(`SELECT v FROM kv WHERE k = ?`, peerCirclesKVKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || strings.TrimSpace(raw) == "" {
		return []PeerCircle{}, nil
	}
	if err != nil {
		return nil, err
	}
	var out []PeerCircle
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []PeerCircle{}, nil
	}
	if out == nil {
		out = []PeerCircle{}
	}
	return out, nil
}

func (pm *PeerManager) saveCirclesLocked(circles []PeerCircle) error {
	if pm == nil || pm.db == nil {
		return errors.New("peer db unavailable")
	}
	if circles == nil {
		circles = []PeerCircle{}
	}
	raw, err := json.Marshal(circles)
	if err != nil {
		return err
	}
	_, err = pm.db.Exec(`INSERT INTO kv(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, peerCirclesKVKey, string(raw))
	return err
}

func (pm *PeerManager) ListCircles() ([]PeerCircle, error) {
	if pm == nil {
		return []PeerCircle{}, nil
	}
	pm.circlesMu.Lock()
	defer pm.circlesMu.Unlock()
	list, err := pm.loadCirclesLocked()
	if err != nil {
		return nil, err
	}
	cp := make([]PeerCircle, len(list))
	for i := range list {
		cp[i] = list[i]
		cp[i].MemberIDs = append([]string{}, list[i].MemberIDs...)
	}
	return cp, nil
}

func (pm *PeerManager) GetCircle(id string) (*PeerCircle, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if pm == nil || id == "" {
		return nil, nil
	}
	list, err := pm.ListCircles()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			c := list[i]
			return &c, nil
		}
	}
	return nil, nil
}

func (pm *PeerManager) buildCircleView(c PeerCircle, peerByID map[string]*Peer) PeerCircleView {
	members := make([]PeerCircleMemberView, 0, len(c.MemberIDs))
	activeCnt := 0
	for _, mid := range c.MemberIDs {
		p := peerByID[mid]
		if p == nil {
			members = append(members, PeerCircleMemberView{
				ID:     mid,
				Name:   mid,
				Status: "missing",
			})
			continue
		}
		linkMode := normalizePeerLinkMode(p.LinkMode)
		pullOnline := false
		if (linkMode == peerLinkPullServer || linkMode == peerLinkPullClient) && p.Status == "active" {
			pullOnline = pm.isPullOnline(p.ID)
		}
		autoSend := pm.sp != nil && pm.sp.isPeerAutoApproved(p.ID, p)
		if p.Status == "active" {
			activeCnt++
		}
		members = append(members, PeerCircleMemberView{
			ID:              p.ID,
			HubID:           p.HubID,
			Name:            orStr(strings.TrimSpace(p.Name), p.ID),
			Status:          p.Status,
			LinkMode:        linkMode,
			PullOnline:      pullOnline,
			AutoApproveSend: autoSend,
		})
	}
	var noteParts []string
	if c.Topic != "" {
		noteParts = append(noteParts, "#"+c.Topic)
	}
	noteParts = append(noteParts, fmt.Sprintf("%d 位成员", len(c.MemberIDs)))
	return PeerCircleView{
		ID:          c.ID,
		Name:        c.Name,
		Topic:       c.Topic,
		Note:        strings.Join(noteParts, " · "),
		MemberIDs:   append([]string{}, c.MemberIDs...),
		Members:     members,
		MemberCount: len(c.MemberIDs),
		ActiveCount: activeCnt,
		CreatedAt:   time.Unix(c.CreatedAt, 0),
		UpdatedAt:   time.Unix(c.UpdatedAt, 0),
	}
}

func (pm *PeerManager) ListCircleViews() ([]PeerCircleView, error) {
	circles, err := pm.ListCircles()
	if err != nil {
		return nil, err
	}
	peers, err := pm.ListPeers()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*Peer, len(peers))
	for _, p := range peers {
		if p != nil {
			byID[p.ID] = p
		}
	}
	out := make([]PeerCircleView, 0, len(circles))
	for _, c := range circles {
		out = append(out, pm.buildCircleView(c, byID))
	}
	return out, nil
}

func (pm *PeerManager) GetCircleView(id string) (*PeerCircleView, error) {
	c, err := pm.GetCircle(id)
	if err != nil || c == nil {
		return nil, err
	}
	peers, err := pm.ListPeers()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*Peer, len(peers))
	for _, p := range peers {
		if p != nil {
			byID[p.ID] = p
		}
	}
	v := pm.buildCircleView(*c, byID)
	return &v, nil
}

func isReservedPeerNoteTopic(topic string) bool {
	switch strings.ToLower(strings.TrimSpace(topic)) {
	case "index", "instructions", "messages":
		return true
	default:
		return false
	}
}

func safeBroadcastNoteTopic(topicID, circleID string) string {
	t := strings.ToLower(strings.TrimSpace(topicID))
	if t != "" && !isReservedPeerNoteTopic(t) && peerTopicRe.MatchString(t) {
		return t
	}
	c := strings.ToLower(strings.TrimSpace(circleID))
	if c != "" && !isReservedPeerNoteTopic(c) && peerTopicRe.MatchString(c) {
		return c
	}
	return "circle-notes"
}

func normalizePeerCircleTopic(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	s = strings.TrimPrefix(s, "#")
	s = strings.ToLower(strings.TrimSpace(s))
	if isReservedPeerNoteTopic(s) {
		return "", fmt.Errorf("默认话题锚点不能使用保留名称 %q（避免覆盖顶层笔记索引）", s)
	}
	if !peerTopicRe.MatchString(s) {
		return "", fmt.Errorf("默认话题锚点格式无效（需以小写字母或数字开头，仅含小写字母、数字、-、_，最多 64 位）")
	}
	return s, nil
}

func uniqueCircleID(explicit, name string, existing []PeerCircle) (string, int, error) {
	used := make(map[string]bool, len(existing))
	for _, c := range existing {
		used[c.ID] = true
	}
	if s := strings.ToLower(strings.TrimSpace(explicit)); s != "" {
		if !peerCircleIDRe.MatchString(s) {
			return "", http.StatusBadRequest, fmt.Errorf("圈子 ID %q 无效（需以小写字母或数字开头，仅含小写字母、数字、-、_，最多 48 位）", explicit)
		}
		if used[s] {
			return "", http.StatusConflict, fmt.Errorf("圈子 ID %q 已存在", s)
		}
		return s, 0, nil
	}
	base := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-"), "-")
	if len(base) > 36 {
		base = strings.Trim(base[:36], "-")
	}
	if base == "" || !peerCircleIDRe.MatchString(base) {
		b := make([]byte, 3)
		_, _ = rand.Read(b)
		base = "circle-" + hex.EncodeToString(b)
	}
	cand := base
	for i := 2; used[cand]; i++ {
		cand = fmt.Sprintf("%s-%d", base, i)
		if len(cand) > 48 {
			b := make([]byte, 3)
			_, _ = rand.Read(b)
			cand = "circle-" + hex.EncodeToString(b)
		}
	}
	return cand, 0, nil
}

func (pm *PeerManager) validateCircleMembers(rawIDs []string, peerByID map[string]*Peer) ([]string, error) {
	seen := make(map[string]bool, len(rawIDs))
	out := make([]string, 0, len(rawIDs))
	for _, raw := range rawIDs {
		mid := strings.TrimSpace(raw)
		if mid == "" || seen[mid] {
			continue
		}
		p := peerByID[mid]
		if p == nil {
			return nil, fmt.Errorf("未找到好狗友 %q", mid)
		}
		if p.Status == "pending_incoming" || p.Status == "pending_outgoing" {
			return nil, fmt.Errorf("好狗友 %s（%s）尚未完成配对，暂不能加入圈子", p.Name, p.ID)
		}
		seen[mid] = true
		out = append(out, mid)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("圈子至少需要 1 位已配对好狗友")
	}
	if len(out) > peerCircleMaxMembers {
		return nil, fmt.Errorf("单个圈子最多包含 %d 位成员", peerCircleMaxMembers)
	}
	return out, nil
}

func (pm *PeerManager) CreateCircle(name, id, topic string, memberIDs []string) (*PeerCircleView, int, error) {
	if pm == nil || pm.db == nil {
		return nil, http.StatusServiceUnavailable, errors.New("peer manager unavailable")
	}
	cleanName := normalizeOneLineText(name, peerCircleNameMaxRunes)
	if cleanName == "" {
		return nil, http.StatusBadRequest, fmt.Errorf("圈子名称不能为空")
	}
	normTopic, err := normalizePeerCircleTopic(topic)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	peers, err := pm.ListPeers()
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	byID := make(map[string]*Peer, len(peers))
	for _, p := range peers {
		if p != nil {
			byID[p.ID] = p
		}
	}
	validMembers, err := pm.validateCircleMembers(memberIDs, byID)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	pm.circlesMu.Lock()
	circles, err := pm.loadCirclesLocked()
	if err != nil {
		pm.circlesMu.Unlock()
		return nil, http.StatusInternalServerError, err
	}
	if len(circles) >= peerCircleMaxCount {
		pm.circlesMu.Unlock()
		return nil, http.StatusBadRequest, fmt.Errorf("本地圈子数量已达上限（%d 个）", peerCircleMaxCount)
	}
	cid, code, err := uniqueCircleID(id, cleanName, circles)
	if err != nil {
		pm.circlesMu.Unlock()
		return nil, code, err
	}
	nowUnix := pm.now().Unix()
	created := PeerCircle{
		ID:        cid,
		Name:      cleanName,
		Topic:     normTopic,
		MemberIDs: validMembers,
		CreatedAt: nowUnix,
		UpdatedAt: nowUnix,
	}
	circles = append(circles, created)
	if err := pm.saveCirclesLocked(circles); err != nil {
		pm.circlesMu.Unlock()
		return nil, http.StatusInternalServerError, err
	}
	pm.circlesMu.Unlock()

	pm.notifyChanged()
	v := pm.buildCircleView(created, byID)
	return &v, http.StatusOK, nil
}

func (pm *PeerManager) UpdateCircle(id string, name, topic *string, memberIDs *[]string, addMembers, removeMembers []string) (*PeerCircleView, int, error) {
	if pm == nil || pm.db == nil {
		return nil, http.StatusServiceUnavailable, errors.New("peer manager unavailable")
	}
	cid := strings.ToLower(strings.TrimSpace(id))
	if cid == "" {
		return nil, http.StatusBadRequest, fmt.Errorf("圈子 ID 不能为空")
	}
	peers, err := pm.ListPeers()
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	byID := make(map[string]*Peer, len(peers))
	for _, p := range peers {
		if p != nil {
			byID[p.ID] = p
		}
	}

	pm.circlesMu.Lock()
	circles, err := pm.loadCirclesLocked()
	if err != nil {
		pm.circlesMu.Unlock()
		return nil, http.StatusInternalServerError, err
	}
	idx := -1
	for i := range circles {
		if circles[i].ID == cid {
			idx = i
			break
		}
	}
	if idx < 0 {
		pm.circlesMu.Unlock()
		return nil, http.StatusNotFound, fmt.Errorf("未找到狗友圈 %q", id)
	}

	cur := circles[idx]
	cur.MemberIDs = append([]string{}, cur.MemberIDs...)

	if name != nil {
		n := normalizeOneLineText(*name, peerCircleNameMaxRunes)
		if n == "" {
			pm.circlesMu.Unlock()
			return nil, http.StatusBadRequest, fmt.Errorf("圈子名称不能为空")
		}
		cur.Name = n
	}
	if topic != nil {
		nt, terr := normalizePeerCircleTopic(*topic)
		if terr != nil {
			pm.circlesMu.Unlock()
			return nil, http.StatusBadRequest, terr
		}
		cur.Topic = nt
	}
	if memberIDs != nil {
		valid, verr := pm.validateCircleMembers(*memberIDs, byID)
		if verr != nil {
			pm.circlesMu.Unlock()
			return nil, http.StatusBadRequest, verr
		}
		cur.MemberIDs = valid
	}
	if len(addMembers) > 0 || len(removeMembers) > 0 {
		rmSet := make(map[string]bool, len(removeMembers))
		for _, r := range removeMembers {
			if s := strings.TrimSpace(r); s != "" {
				rmSet[s] = true
			}
		}
		next := make([]string, 0, len(cur.MemberIDs)+len(addMembers))
		for _, m := range cur.MemberIDs {
			if !rmSet[m] {
				next = append(next, m)
			}
		}
		for _, a := range addMembers {
			if s := strings.TrimSpace(a); s != "" && !rmSet[s] {
				next = append(next, s)
			}
		}
		valid, verr := pm.validateCircleMembers(next, byID)
		if verr != nil {
			pm.circlesMu.Unlock()
			return nil, http.StatusBadRequest, verr
		}
		cur.MemberIDs = valid
	}
	cur.UpdatedAt = pm.now().Unix()
	circles[idx] = cur
	if err := pm.saveCirclesLocked(circles); err != nil {
		pm.circlesMu.Unlock()
		return nil, http.StatusInternalServerError, err
	}
	pm.circlesMu.Unlock()

	pm.notifyChanged()
	v := pm.buildCircleView(cur, byID)
	return &v, http.StatusOK, nil
}

func (pm *PeerManager) DeleteCircle(id string) (int, error) {
	if pm == nil || pm.db == nil {
		return http.StatusServiceUnavailable, errors.New("peer manager unavailable")
	}
	cid := strings.ToLower(strings.TrimSpace(id))
	pm.circlesMu.Lock()
	circles, err := pm.loadCirclesLocked()
	if err != nil {
		pm.circlesMu.Unlock()
		return http.StatusInternalServerError, err
	}
	next := make([]PeerCircle, 0, len(circles))
	found := false
	for _, c := range circles {
		if c.ID == cid {
			found = true
			continue
		}
		next = append(next, c)
	}
	if !found {
		pm.circlesMu.Unlock()
		return http.StatusNotFound, fmt.Errorf("未找到狗友圈 %q", id)
	}
	if err := pm.saveCirclesLocked(next); err != nil {
		pm.circlesMu.Unlock()
		return http.StatusInternalServerError, err
	}
	pm.circlesMu.Unlock()

	pm.mu.Lock()
	delete(pm.circleAutoSendLimiters, cid)
	pm.mu.Unlock()

	pm.notifyChanged()
	return http.StatusOK, nil
}

func (pm *PeerManager) prunePeerFromCircles(peerID string) {
	peerID = strings.TrimSpace(peerID)
	if pm == nil || pm.db == nil || peerID == "" {
		return
	}
	pm.circlesMu.Lock()
	defer pm.circlesMu.Unlock()
	circles, err := pm.loadCirclesLocked()
	if err != nil || len(circles) == 0 {
		return
	}
	changed := false
	nowUnix := pm.now().Unix()
	for i := range circles {
		orig := circles[i].MemberIDs
		kept := orig[:0]
		for _, mid := range orig {
			if mid == peerID {
				changed = true
				continue
			}
			kept = append(kept, mid)
		}
		if len(kept) != len(orig) {
			circles[i].MemberIDs = append([]string{}, kept...)
			circles[i].UpdatedAt = nowUnix
		}
	}
	if changed {
		_ = pm.saveCirclesLocked(circles)
	}
}
