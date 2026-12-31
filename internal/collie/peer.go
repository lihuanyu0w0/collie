package collie

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"regexp"
	"sync"
	"time"
)

// Peer Hub controlled inbox: zero-relay peer-to-peer messaging between private
// Collie Hubs. Inbound peer tokens (prefix "clp_", 256-bit) are stored ONLY as
// SHA-256 hashes in SQLite's isolated `peers` table and NEVER enter Auth.devices
// or hubs.json. Outbound peer tokens are stored ONLY in SecretStore
// (~/.collie/secrets.json, 0600) under "peer:<id>".

const (
	peerProtocolVer           = 2
	peerInvitePrefix          = "collie-peer://v1/"
	peerInvitePrefixV2        = "collie-peer://v2/"
	peerJoinBaseURL           = "https://lihuanyu0w0.github.io/collie/join/#"
	peerTokenPrefix           = "clp_"
	peerInviteTTL             = 10 * time.Minute
	peerPendingPairTTL        = 20 * time.Second
	peerMaxBodyBytes          = 16 << 10  // 16 KB message body limit
	peerMaxReqBytes           = 256 << 10 // 256 KB HTTP envelope limit (room for a <=64 KiB decoded avatar data URL)
	peerClockSkewMax          = 10 * time.Minute
	peerMaxHop                = 2
	peerMaxQueuedPerPeer      = 10
	peerGuardTagPrefix        = "[狗友来信 · "
	peerNotifyFoldRunes       = 260
	peerNotifyPreviewRunes    = 160
	peerSummaryCacheTTL       = 5 * time.Second
	peerAutoSendWindow        = 5 * time.Minute
	peerAutoSendMaxPerWin     = 12
	peerAutoSendMaxEnv        = "COLLIE_PEER_AUTO_SEND_MAX"
	peerAutoSendWindowEnv     = "COLLIE_PEER_AUTO_SEND_WINDOW"
	peerAutoSendMaxUpperBound = 1000

	// Stable machine-readable error codes surfaced to the web UI (and any
	// other client) so the loopback-card guidance can be localized instead of
	// pattern-matching Chinese error text.
	peerErrCodeSelfAdd              = "peer_self_add"
	peerErrCodeLoopbackCard         = "peer_loopback_card"
	peerErrCodeLoopbackOnlyGenerate = "peer_loopback_only_generate"
	peerErrCodeGatewayAuthRequired  = "peer_gateway_auth_required"
	peerErrCodeHumanUIRequired      = "human_ui_required"
	peerErrCodeAutoSendRateLimited  = "peer_auto_send_rate_limited"

	// Narrow /api/peer/* anti-spoofing headers so clients distinguish genuine
	// Collie auth rejections from proxy/WAF 401s or a different Collie Hub at
	// a stale candidate address.
	peerAuthHeaderName      = "X-Collie-Auth"
	peerHubIDHeaderName     = "X-Collie-Hub-ID"
	peerAuthValUnauthorized = "peer_unauthorized"
	peerAuthValRevoked      = "peer_revoked"
	peerAuthValBlocked      = "peer_blocked"
	peerAuthValPaused       = "peer_paused"
	peerAuthValPending      = "peer_pending"

	// Canonical peer degradation / revocation reasons stored in peers.revoked_reason.
	peerReasonRemoteRevoke  = "remote_revoke"
	peerReasonRemoteBlocked = "remote_blocked"
	peerReasonPoll401       = "poll_401"
	peerReasonPing401       = "ping_401"
	peerReasonSend401       = "send_401"
	peerReasonBroadcast401  = "broadcast_401"

	// Inferred 401 confirmation & self-healing thresholds.
	peerAuthFailThreshold      = 3
	peerAuthFailMinGap         = 2 * time.Second
	peerAuthFailResetWindow    = 15 * time.Minute
	peerAuthFailRetryBase      = 5 * time.Second
	peerPollAuthFailedInterval = 3 * time.Minute
)

// peerCodedError carries a stable code alongside a human-readable message.
// Handlers serialize both so the web UI can translate the code while CLI and
// older clients still get the Chinese message.
type peerCodedError struct {
	code string
	msg  string
}

func (e *peerCodedError) Error() string { return e.msg }

type peerAutoSendRateLimitError struct {
	code          string
	msg           string
	retryAfterSec int
}

func (e *peerAutoSendRateLimitError) Error() string { return e.msg }

func peerErrorCode(err error) string {
	var ce *peerCodedError
	if errors.As(err, &ce) {
		return ce.code
	}
	var rl *peerAutoSendRateLimitError
	if errors.As(err, &rl) {
		return rl.code
	}
	return ""
}

func peerRetryAfterSeconds(err error) int {
	var rl *peerAutoSendRateLimitError
	if errors.As(err, &rl) && rl.retryAfterSec > 0 {
		return rl.retryAfterSec
	}
	return 0
}

var (
	errPeerSelfAdd           = &peerCodedError{code: peerErrCodeSelfAdd, msg: "不能添加自己的 Collie"}
	errPeerLoopbackCard      = &peerCodedError{code: peerErrCodeLoopbackCard, msg: "这张名片只包含本机回环地址，连接会回到你自己的 Collie，无法跨机配对。请让对方配置可达的局域网或公网地址后重新生成名片。"}
	errPeerRedirectBlocked   = errors.New("HTTP redirects are disabled for peer requests")
	peerNoteDangerousBlockRe = regexp.MustCompile(`(?is)<(?:script|style|iframe|object|embed|svg)\b[^>]*>.*?</(?:script|style|iframe|object|embed|svg)>`)
	peerNoteUnclosedDangerRe = regexp.MustCompile(`(?i)<(?:script|style|iframe|object|embed|svg)\b[^\n]*`)
	peerNoteHTMLTagRe        = regexp.MustCompile(`(?is)</?[a-z][a-z0-9:_-]*(?:\s[^<>]*)?/?>`)
	peerNoteFenceLineRe      = regexp.MustCompile("(?m)^[ \\t]*(?:`{3,}|~{3,})[^\\n]*$")
	peerNoteMultiFenceRe     = regexp.MustCompile("(?:`{3,}|~{3,})")
	peerNoteBlankLinesRe     = regexp.MustCompile(`\n{3,}`)
	peerNoteOrderedListRe    = regexp.MustCompile(`^(\s*\d+)\.(\s+)`)
	peerNoteDetailsTagRe     = regexp.MustCompile(`(?i)</?(?:details(?:\s+open)?|summary)>`)
	peerLegacySlugParenRe    = regexp.MustCompile(`(?i)\s*[（(]\s*#[a-z0-9][a-z0-9_-]{0,63}(?:\s*·\s*\d+\s*ms)?\s*[）)]`)
	peerRawInternalRefRe     = regexp.MustCompile(`\bpeer:[A-Za-z0-9._-]+(?::[A-Za-z0-9._-]+)?`)
	peerNoteHeaderLineRe     = regexp.MustCompile(`^\*\*[^\n]+\*\*\s*发来(?:协查|协助|交接|知会|回信|回执)(?:（#[^）\n]+）)?\s*·\s*\*仅留便签[^*\n]*\*$`)
	peerNoteUnescapeRe       = regexp.MustCompile("\\\\([\\\\`~*_=\\$!\\]<>#|\\-+\\.])")
	peerTopicRe              = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	peerMsgIDRe              = regexp.MustCompile(`^[A-Za-z0-9._:-]{4,128}$`)
	peerDirectInviteRe       = regexp.MustCompile(`collie-peer://(v[12])/([A-Za-z0-9_-]{16,}=*)`)
	peerWebProtoInviteRe     = regexp.MustCompile(`(?i)web\+collie://(?:join/)?([^\s]+)`)
	peerJoinHashRe           = regexp.MustCompile(`(?i)/join/?#([^\s]+)`)
	peerQueryInviteRe        = regexp.MustCompile(`(?i)[?&#]peer_invite=([^&\s]+)`)
	peerV2FragRe             = regexp.MustCompile(`^2\.([A-Za-z0-9_-]{16,}=*)$`)
	peerRawB64Re             = regexp.MustCompile(`^[A-Za-z0-9_-]{16,}=*$`)
	peerSecretLeakPatterns   = []struct {
		label string
		re    *regexp.Regexp
	}{
		{"私钥内容", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
		{"好狗友令牌", regexp.MustCompile(`\bclp_[A-Za-z0-9_-]{32,}\b`)},
		{"GitHub 令牌", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`)},
		{"API 密钥", regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{20,}|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9-]{10,})\b`)},
		{"Bearer 凭据", regexp.MustCompile(`(?i)\bAuthorization:\s*Bearer\s+[A-Za-z0-9._-]{20,}`)},
	}
)

// Peer represents one paired friend's Collie Hub stored in SQLite `peers`.
type Peer struct {
	ID              string   `json:"id"`
	HubID           string   `json:"hub_id"`
	Name            string   `json:"name"`
	Note            string   `json:"note"`             // local one-line remark for this pal (seeded from the peer's bio)
	Avatar          string   `json:"avatar,omitempty"` // peer-synced assistant bitmap data URL (sanitized; "" = default border collie)
	Addrs           []string `json:"addrs"`
	Mode            string   `json:"mode"`              // notify | advise | propose
	Status          string   `json:"status"`            // active | paused | auth_failed | revoked_by_peer | pending_incoming | pending_outgoing
	LinkMode        string   `json:"link_mode"`         // direct | pull_server | pull_client
	AutoApproveSend bool     `json:"auto_approve_send"` // human-UI-only toggle: skip send confirmation card for this peer (default false)
	InboundHash     string   `json:"-"`                 // SHA-256 hex of remote's inbound clp_ token
	ProtocolVer     int      `json:"protocol_ver"`
	LastOKAt        int64    `json:"last_ok_at"`
	LastActiveAt    int64    `json:"last_active_at"`
	LastError       string   `json:"last_error,omitempty"`
	LastErrorAt     int64    `json:"last_error_at,omitempty"`
	RevokedReason   string   `json:"revoked_reason,omitempty"`
	CreatedAt       int64    `json:"created_at"`
	UpdatedAt       int64    `json:"updated_at"`
}

// PeerView is the sanitized HTTP/CLI representation of a paired peer.
// It never exposes any inbound hash or outbound token.
type PeerView struct {
	ID               string     `json:"id"`
	HubID            string     `json:"hub_id"`
	Name             string     `json:"name"`
	Note             string     `json:"note"`
	Avatar           string     `json:"avatar,omitempty"`
	Addrs            []string   `json:"addrs"`
	PrimaryAddr      string     `json:"primary_addr"`
	Mode             string     `json:"mode"`
	Status           string     `json:"status"`
	LinkMode         string     `json:"link_mode,omitempty"`
	AutoApproveSend  bool       `json:"auto_approve_send"`
	AutoApproveByEnv bool       `json:"auto_approve_by_env,omitempty"`
	PullOnline       bool       `json:"pull_online,omitempty"`
	OutboxPending    int        `json:"outbox_pending,omitempty"`
	ProtocolVer      int        `json:"protocol_ver"`
	TodayCount       int        `json:"today_count"`
	LastOKAt         *time.Time `json:"last_ok_at,omitempty"`
	LastActiveAt     *time.Time `json:"last_active_at,omitempty"`
	LastError        string     `json:"last_error,omitempty"`
	LastErrorAt      *time.Time `json:"last_error_at,omitempty"`
	RevokedReason    string     `json:"revoked_reason,omitempty"`
	PendingRepair    bool       `json:"pending_repair,omitempty"`
	PendingRepairAt  *time.Time `json:"pending_repair_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// PeersSummary is embedded in superView so the UI badge and card update over SSE.
type PeersSummary struct {
	Total           int  `json:"total"`
	Active          int  `json:"active"`
	Online          int  `json:"online"`
	Paused          int  `json:"paused"`
	AuthFailed      int  `json:"auth_failed,omitempty"`
	Revoked         int  `json:"revoked,omitempty"`
	PendingIncoming int  `json:"pending_incoming,omitempty"`
	PendingOutgoing int  `json:"pending_outgoing,omitempty"`
	Enabled         bool `json:"enabled"`
}

type PeerBlockEntry struct {
	HubID     string    `json:"hub_id"`
	Name      string    `json:"name"`
	BlockedAt time.Time `json:"blocked_at"`
}

type PeerMessage struct {
	MsgID       string             `json:"msg_id"`
	PeerID      string             `json:"peer_id"`
	TopicID     string             `json:"topic_id"`
	Thread      string             `json:"thread"`
	Direction   string             `json:"direction"` // in | out
	Kind        string             `json:"kind"`      // ask | assist | handoff | fyi | reply | ack
	Subject     string             `json:"subject,omitempty"`
	Title       string             `json:"title,omitempty"` // cleaned human-readable title (no #slug / peer:id / ms)
	Body        string             `json:"body,omitempty"`  // cleaned human-readable body
	InReplyTo   string             `json:"in_reply_to,omitempty"`
	TriggerID   string             `json:"trigger_id,omitempty"`
	EntryID     string             `json:"entry_id,omitempty"`
	Status      string             `json:"status"` // received | delivered | queued | expired | failed
	Hop         int                `json:"hop"`
	BroadcastID string             `json:"broadcast_id,omitempty"`
	MetaJSON    string             `json:"-"`
	Broadcast   *PeerBroadcastView `json:"broadcast,omitempty"`
	CreatedAt   time.Time          `json:"created_at"`
}

// PeerMessagesQuery configures paginated per-peer correspondence listing.
type PeerMessagesQuery struct {
	Limit   int
	Before  string // msg_id cursor (or unix seconds fallback) for loading older messages
	EntryID string // optional main-chat entry_id to ensure is included and anchored
	TopicID string // optional topic_id fallback when entry_id has no direct row match
}

// PeerMessagesPage is the backwards-compatible response for GET /api/super/peers/{id}/messages.
type PeerMessagesPage struct {
	Peer        *PeerView     `json:"peer,omitempty"`
	Messages    []PeerMessage `json:"messages"`
	Total       int           `json:"total"`
	HasMore     bool          `json:"has_more"`
	NextBefore  string        `json:"next_before,omitempty"`
	AnchorMsgID string        `json:"anchor_msg_id,omitempty"`
}

type PeerInvitePayload struct {
	V       int      `json:"v"`
	Code    string   `json:"code"`
	HubID   string   `json:"hub_id"`
	HubName string   `json:"hub_name"`
	Bio     string   `json:"bio,omitempty"` // optional one-line self intro, seeds the other side's note
	Addrs   []string `json:"addrs"`
	Kind    string   `json:"kind,omitempty"` // "card" (default) | "once"
	Exp     int64    `json:"exp,omitempty"`  // 0 / omitted = permanent business card; >0 = expiring invite
}

// peerInviteCompactV2 is the compact v2 wire JSON encoded inside collie-peer://v2/<b64url>
// and /join/#2.<b64url>, cutting QR payload length by ~60% while staying lossless.
type peerInviteCompactV2 struct {
	H string   `json:"h,omitempty"` // hub_id
	N string   `json:"n,omitempty"` // hub_name
	B string   `json:"b,omitempty"` // one-line self intro (bio)
	A []string `json:"a,omitempty"` // compact addrs ("http://" stripped, "https://" kept)
	T string   `json:"t,omitempty"` // token / card secret
	K string   `json:"k,omitempty"` // kind: omitted for "card", "once" for one-time invite
	E int64    `json:"e,omitempty"` // expires_at unix seconds, omitted when 0
}

type PeerInviteResult struct {
	InviteCode string     `json:"invite_code"`
	JoinURL    string     `json:"join_url"`
	Code       string     `json:"code"`
	HubID      string     `json:"hub_id"`
	HubName    string     `json:"hub_name"`
	HubBio     string     `json:"hub_bio,omitempty"`
	Mode       string     `json:"mode"`
	Addrs      []string   `json:"addrs"`
	Permanent  bool       `json:"permanent"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

type peerInviteRecord struct {
	code     string
	mode     string
	expires  time.Time
	usedAt   time.Time
	inFlight bool
}

type peerPendingToken struct {
	hubID   string
	expires time.Time
}

type peerPairAcceptReq struct {
	Code               string   `json:"code"`
	HubID              string   `json:"hub_id"`
	HubName            string   `json:"hub_name"`
	Bio                string   `json:"bio,omitempty"`
	Avatar             string   `json:"avatar,omitempty"` // sender's custom assistant avatar (whitelist-validated)
	Addrs              []string `json:"addrs"`
	OutboundTokenForA  string   `json:"outbound_token_for_a"`
	ProtocolVer        int      `json:"protocol_ver"`
	RequestApproval    bool     `json:"request_approval,omitempty"`
	AcceptPullFallback bool     `json:"accept_pull_fallback,omitempty"`
}

type peerPairAcceptResp struct {
	OK                bool     `json:"ok"`
	Status            string   `json:"status,omitempty"` // "pending" for approval-first; "" / "active" for legacy immediate
	HubID             string   `json:"hub_id"`
	HubName           string   `json:"hub_name"`
	Bio               string   `json:"bio,omitempty"`
	Avatar            string   `json:"avatar,omitempty"` // responder's custom assistant avatar
	Addrs             []string `json:"addrs,omitempty"`
	ChosenAddr        string   `json:"chosen_addr"`
	OutboundTokenForB string   `json:"outbound_token_for_b,omitempty"`
	LinkMode          string   `json:"link_mode,omitempty"`
	ProtocolVer       int      `json:"protocol_ver"`
	Error             string   `json:"error,omitempty"`
	Code              string   `json:"code,omitempty"` // stable error code on failures
}

type peerPairActivateReq struct {
	HubID             string   `json:"hub_id"`
	HubName           string   `json:"hub_name"`
	Bio               string   `json:"bio,omitempty"`
	Avatar            string   `json:"avatar,omitempty"` // approver's fresh assistant avatar
	Addrs             []string `json:"addrs,omitempty"`
	OutboundTokenForB string   `json:"outbound_token_for_b"`
	ProtocolVer       int      `json:"protocol_ver"`
}

type peerPairActivateResp struct {
	OK          bool     `json:"ok"`
	HubID       string   `json:"hub_id"`
	HubName     string   `json:"hub_name"`
	Avatar      string   `json:"avatar,omitempty"` // activated peer's fresh assistant avatar
	Addrs       []string `json:"addrs,omitempty"`
	ProtocolVer int      `json:"protocol_ver"`
	Error       string   `json:"error,omitempty"`
}

type PeerInboxPayload struct {
	MsgID     string             `json:"msg_id"`
	TopicID   string             `json:"topic_id"`
	Kind      string             `json:"kind"` // ask | assist | handoff | fyi | reply | ack
	InReplyTo string             `json:"in_reply_to,omitempty"`
	Hop       int                `json:"hop"`
	Subject   string             `json:"subject,omitempty"`
	Body      string             `json:"body"`
	SentAt    string             `json:"sent_at"`
	Avatar    string             `json:"avatar,omitempty"`    // sender's current assistant avatar snapshot
	Broadcast *PeerBroadcastMeta `json:"broadcast,omitempty"` // optional Pal Circle broadcast metadata (strictly additive)
}

type PeerSendRequest struct {
	TopicID         string `json:"topic_id,omitempty"`
	Topic           string `json:"topic,omitempty"` // legacy alias for TopicID when TopicID/InReplyTo are empty; routes peer thread only, never chat:main e.Topic
	Kind            string `json:"kind,omitempty"`
	Subject         string `json:"subject,omitempty"`
	Body            string `json:"body"`
	InReplyTo       string `json:"in_reply_to,omitempty"`
	Hop             int    `json:"hop,omitempty"`
	Confirm         bool   `json:"confirm"`
	ApprovalToken   string `json:"approval_token,omitempty"`
	ApprovalSession string `json:"session_id,omitempty"`
	ApprovalPane    string `json:"pane_id,omitempty"`
	ApprovalThread  string `json:"thread,omitempty"`
}

type PeerSendResult struct {
	OK        bool   `json:"ok"`
	MsgID     string `json:"msg_id"`
	PeerID    string `json:"peer_id"`
	PeerName  string `json:"peer_name"`
	TopicID   string `json:"topic_id"`
	Thread    string `json:"thread"`
	Addr      string `json:"addr"`
	LatencyMs int64  `json:"latency_ms"`
	Delivery  string `json:"delivery,omitempty"`
	Duplicate bool   `json:"duplicate,omitempty"`
}

type PeerPingResult struct {
	OK            bool   `json:"ok"`
	PeerID        string `json:"peer_id"`
	Addr          string `json:"addr,omitempty"`
	LatencyMs     int64  `json:"latency_ms"`
	RemoteName    string `json:"remote_name,omitempty"`
	RemoteVersion string `json:"remote_version,omitempty"`
	Avatar        string `json:"avatar,omitempty"`
	ProtocolVer   int    `json:"protocol_ver,omitempty"`
	Paused        bool   `json:"paused,omitempty"`
	LinkMode      string `json:"link_mode,omitempty"`
	PullOnline    bool   `json:"pull_online,omitempty"`
	OutboxPending int    `json:"outbox_pending,omitempty"`
	Status        string `json:"status,omitempty"`
	Degraded      bool   `json:"degraded,omitempty"`
	Error         string `json:"error,omitempty"`
}

type peerAuthScope int

const (
	peerAuthInbox peerAuthScope = iota
	peerAuthPing
	peerAuthActivate
	peerAuthRevoke
	peerAuthPoll
	peerAuthRebind
)

// peerAuthOutcome classifies an incoming /api/peer/* Bearer token check.
type peerAuthOutcome struct {
	peer          *Peer
	pending       bool
	pendingRepair bool
	statusCode    int
	errMsg        string
	authHeader    string
}

// peerPendingRepair stages an incoming re-pair / credential-renewal request for
// an already-paired peer so an unapproved request never overwrites or disrupts
// live credentials, status, outbox, or Pal Circle memberships until the owner
// explicitly clicks Approve.
type peerPendingRepair struct {
	PeerID          string
	HubID           string
	RemoteName      string
	RemoteBio       string
	RemoteAvatar    string
	Addrs           []string
	LinkMode        string
	InboundHash     string
	ProtocolVer     int
	RequestApproval bool
	CreatedAt       int64
}

type peerAuthFailState struct {
	count      int
	firstAt    time.Time
	lastAt     time.Time
	lastSource string
	lastAddr   string
}

type peerAutoSendLimiter struct {
	timestamps []time.Time
	lastAlert  time.Time
}

type PeerManager struct {
	sp      *Super
	db      *sql.DB
	roDB    *sql.DB // dedicated read-only WAL pool for Authenticate; nil falls back to db
	secrets *SecretStore

	mu      sync.Mutex
	hubID   string
	hubName string
	// hubNameConfirmed is true once the user has explicitly saved a card
	// nickname (or a legacy persisted peer_hub_name predates the marker).
	// While false the current hubName is an auto-generated generic seed and
	// the UI shows the first-run rename guidance.
	hubNameConfirmed bool
	hubBio           string
	enabled          bool
	cardSecret       string
	cardMode         string
	// allowLoopbackInvite is a TEST-ONLY escape hatch: httptest hubs listen on
	// 127.0.0.1, so their E2E pairing cards must keep loopback addrs. Production
	// never sets it, and cards whose only addresses are loopback are refused.
	allowLoopbackInvite bool
	// allowLoopbackRebind and rebindLookupIP are TEST-ONLY hooks for E2E and
	// DNS-rebinding tests. Production always blocks loopback rebind targets.
	allowLoopbackRebind    bool
	rebindLookupIP         func(ctx context.Context, host string) ([]net.IP, error)
	rebindLimiters         map[string]*peerRebindRateLimiter
	rebindRateMax          int
	rebindRateWindow       time.Duration
	lastRebindTSMs         int64
	pendingRebindCache     map[string]peerRebindPendingEntry
	pendingRebindLoaded    bool
	invites                map[string]*peerInviteRecord
	pendingTokens          map[string]peerPendingToken // sha256(tok) -> pending handshake token
	peerBuckets            map[string]*tokenBucket
	autoSendLimiters       map[string]*peerAutoSendLimiter
	circleAutoSendLimiters map[string]*peerAutoSendLimiter
	broadcastRetryLimiters map[string]*peerAutoSendLimiter
	broadcastRetryLocks    map[string]*broadcastRetryLockEntry
	broadcastClarifyOnce   map[string]time.Time
	circlesMu              sync.Mutex
	autoSendWindow         time.Duration
	autoSendMax            int
	globalBucket           *tokenBucket
	pairAcceptBucket       *tokenBucket
	peerRatePerMin         float64
	peerBurst              float64
	foldWindow             time.Duration
	nowFn                  func() time.Time
	pollWaiters            map[string]*pollWaiter
	lastPollAt             map[string]time.Time
	lastPollDBSync         map[string]time.Time
	lastOKWriteMu          sync.Mutex // lock order: lastOKWriteMu -> mu
	lastOKDone             chan struct{}
	pendingLastOK          map[string]int64
	inFlightLastOK         map[string]int64
	lastOKWriteFn          func(db *sql.DB, batch map[string]int64) error // optional test hook
	lastOKLoopHook         func(wrote bool)                               // optional test hook called after writePendingLastOK
	clientPollOnline       map[string]bool
	pollers                map[string]*peerPoller
	pollerCtx              context.Context
	pollerCancel           context.CancelFunc
	pollerWG               sync.WaitGroup
	started                bool
	stopped                bool
	pollWaitSec            int
	pollOnlineWindow       time.Duration
	pollRetry429           time.Duration
	pollPausedInterval     time.Duration
	pollBackoffBase        time.Duration
	pollAuthFailedInterval time.Duration
	authFailStates         map[string]*peerAuthFailState
	authFailMinGap         time.Duration // 0 => peerAuthFailMinGap; < 0 => 0 (tests)
	authFailBackoffBase    time.Duration
	summaryCache           PeersSummary
	summaryCached          bool
	summaryCachedAt        time.Time
	summaryGen             uint64
	summaryTTL             time.Duration // optional test override; defaults to peerSummaryCacheTTL
}
