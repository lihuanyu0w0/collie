package collie

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const (
	wechatKind                   = "wechat"
	wechatDefaultBaseURL         = "https://ilinkai.weixin.qq.com"
	wechatChannelVersion         = "1.0.2"
	wechatClientVersionHeader    = "1"
	wechatBotTypePersonal        = "3"
	wechatContextWindow          = 24 * time.Hour
	wechatContextWarnThreshold   = 20 * time.Hour
	wechatTypingTicketTTL        = 20 * time.Hour
	wechatTypingStatusOn         = 1
	wechatTypingStatusOff        = 2
	wechatMaxMessageRunes        = 1800
	wechatMaxRetryAttempts       = 3
	wechatPollTimeout            = 45 * time.Second
	wechatSendTimeout            = 15 * time.Second
	wechatTypingTimeout          = 5 * time.Second
	wechatTypingInterval         = 15 * time.Second
	wechatTypingMaxTTL           = 3 * time.Minute
	wechatDefaultChunkSpacing    = 350 * time.Millisecond
	wechatMaxRespBytes           = 2 << 20
	wechatDedupTTL               = 5 * time.Minute
	wechatDedupMaxEntries        = 256
	wechatInboundDedupMaxEntries = 512
	wechatSessionExpiredCode     = -2
	wechatSessionTimeoutCode     = -14
	wechatMaxConsecutiveConflict = 3

	wechatSessionUnbound            = "unbound"
	wechatSessionAwaitingActivation = "awaiting_activation"
	wechatSessionActive             = "active"
	wechatSessionExpiringSoon       = "expiring_soon"
	wechatSessionExpired            = "expired"
)

var wechatOptionIndexRe = regexp.MustCompile(`^(?:(?:#|选|选项)\s*)?([1-9])(?:\s*[.)、。])?$`)

// WeChatConfig holds non-sensitive settings for the Personal WeChat ClawBot
// (iLink Bot API) channel. Sensitive bot_token and context_token are stored
// exclusively in SecretStore (~/.collie/secrets.json, 0600) and never written
// to SQLite.
type WeChatConfig struct {
	BaseURL         string `json:"base_url,omitempty"`
	ILinkBotID      string `json:"ilink_bot_id,omitempty"`
	ILinkUserID     string `json:"ilink_user_id,omitempty"`
	Bidirectional   bool   `json:"bidirectional"`
	SyncHubMessages bool   `json:"sync_hub_messages"`
	AckOnActivate   bool   `json:"ack_on_activate"`
}

// WeChatCursor persists non-sensitive synchronization and session-window
// metadata in SQLite's integrations.cursor column.
type WeChatCursor struct {
	GetUpdatesBuf    string `json:"get_updates_buf,omitempty"`
	ContextUpdatedAt string `json:"context_updated_at,omitempty"`
	ContextExpired   bool   `json:"context_expired,omitempty"`
	LastConflictAt   string `json:"last_conflict_at,omitempty"`
	LastConflictMsg  string `json:"last_conflict_msg,omitempty"`
}

func defaultWeChatConfig() WeChatConfig {
	return WeChatConfig{
		BaseURL:         wechatDefaultBaseURL,
		Bidirectional:   true,
		SyncHubMessages: false,
		AckOnActivate:   true,
	}
}

func parseWeChatConfig(raw json.RawMessage) WeChatConfig {
	cfg := defaultWeChatConfig()
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return cfg
	}
	var wire struct {
		BaseURL         *string `json:"base_url"`
		ILinkBotID      *string `json:"ilink_bot_id"`
		ILinkUserID     *string `json:"ilink_user_id"`
		Bidirectional   *bool   `json:"bidirectional"`
		SyncHubMessages *bool   `json:"sync_hub_messages"`
		AckOnActivate   *bool   `json:"ack_on_activate"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return cfg
	}
	if wire.BaseURL != nil && strings.TrimSpace(*wire.BaseURL) != "" {
		cfg.BaseURL = strings.TrimRight(strings.TrimSpace(*wire.BaseURL), "/")
	}
	if wire.ILinkBotID != nil {
		cfg.ILinkBotID = strings.TrimSpace(*wire.ILinkBotID)
	}
	if wire.ILinkUserID != nil {
		cfg.ILinkUserID = strings.TrimSpace(*wire.ILinkUserID)
	}
	if wire.Bidirectional != nil {
		cfg.Bidirectional = *wire.Bidirectional
	}
	if wire.SyncHubMessages != nil {
		cfg.SyncHubMessages = *wire.SyncHubMessages
	}
	if wire.AckOnActivate != nil {
		cfg.AckOnActivate = *wire.AckOnActivate
	}
	return cfg
}

func parseWeChatCursor(raw json.RawMessage) WeChatCursor {
	var cur WeChatCursor
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return cur
	}
	_ = json.Unmarshal(raw, &cur)
	return cur
}

func isOfficialWeChatHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" || strings.HasPrefix(h, ".") || strings.Contains(h, "..") {
		return false
	}
	if h == "ilinkai.weixin.qq.com" {
		return true
	}
	if !strings.HasSuffix(h, ".weixin.qq.com") {
		return false
	}
	prefix := strings.TrimSuffix(h, ".weixin.qq.com")
	if prefix == "" {
		return false
	}
	for _, lbl := range strings.Split(prefix, ".") {
		if len(lbl) == 0 || len(lbl) > 63 || lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}

func isWeChatLoopbackTestHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// validateWeChatBaseURL strictly restricts outbound iLink requests and persisted
// base URLs to the official WeChat domain allowlist (ilinkai.weixin.qq.com and
// *.weixin.qq.com over HTTPS) to prevent SSRF and bot_token exfiltration.
// When allowLoopbackTest is true (unit tests with an injected loopback test
// server), loopback hosts are also accepted.
func validateWeChatBaseURL(raw string, allowLoopbackTest bool) (string, error) {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	if s == "" {
		return wechatDefaultBaseURL, nil
	}
	if strings.ContainsAny(s, " \t\r\n\x00") {
		return "", errors.New("iLink Base URL 不能包含空格或控制字符")
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return "", errors.New("iLink Base URL 格式无效")
	}
	if u.Path != "" || u.RawPath != "" || u.Opaque != "" {
		return "", errors.New("iLink Base URL 不能包含路径或非标准 URI")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("iLink Base URL 不能包含查询参数或片段")
	}
	scheme := strings.ToLower(u.Scheme)
	host := u.Hostname()
	if allowLoopbackTest && isWeChatLoopbackTestHost(host) {
		if scheme != "http" && scheme != "https" {
			return "", errors.New("iLink Base URL 仅允许 https:// 官方域名")
		}
		return s, nil
	}
	if scheme != "https" {
		return "", errors.New("iLink Base URL 仅允许 https:// 官方域名（ilinkai.weixin.qq.com 或 *.weixin.qq.com）")
	}
	if port := u.Port(); port != "" && port != "443" {
		return "", errors.New("iLink Base URL 仅允许标准 443 端口的官方域名")
	}
	if !isOfficialWeChatHost(host) {
		return "", errors.New("iLink Base URL 仅允许官方域名 ilinkai.weixin.qq.com 或 *.weixin.qq.com")
	}
	return s, nil
}

func randomWeChatUIN() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return base64.StdEncoding.EncodeToString([]byte("1000001"))
	}
	v := binary.BigEndian.Uint32(b[:])
	if v == 0 {
		v = 1
	}
	return base64.StdEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(v), 10)))
}

func randomWeChatClientID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "collie-" + hex.EncodeToString(b[:])
}

func scrubWeChatSecrets(s string, secrets ...string) string {
	out := s
	for _, sec := range secrets {
		sec = strings.TrimSpace(sec)
		if len(sec) >= 4 {
			out = strings.ReplaceAll(out, sec, "***")
		}
	}
	return out
}

// wechatDedupTracker prevents duplicate notice delivery by entryID within a
// bounded time window and entry count.
type wechatDedupTracker struct {
	mu      sync.Mutex
	ttl     time.Duration
	maxSize int
	seen    map[string]time.Time
	order   []string
}

func newWeChatDedupTracker(ttl time.Duration, maxSize int) *wechatDedupTracker {
	if ttl <= 0 {
		ttl = wechatDedupTTL
	}
	if maxSize <= 0 {
		maxSize = wechatDedupMaxEntries
	}
	return &wechatDedupTracker{
		ttl:     ttl,
		maxSize: maxSize,
		seen:    make(map[string]time.Time),
	}
}

func (d *wechatDedupTracker) filter(ns []notice, now time.Time) []notice {
	if len(ns) == 0 {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pruneLocked(now)
	batchSeen := make(map[string]struct{}, len(ns))
	out := make([]notice, 0, len(ns))
	for _, n := range ns {
		id := strings.TrimSpace(n.entryID)
		if id != "" {
			if _, dup := batchSeen[id]; dup {
				continue
			}
			if at, ok := d.seen[id]; ok && now.Sub(at) < d.ttl {
				continue
			}
			batchSeen[id] = struct{}{}
		}
		out = append(out, n)
	}
	return out
}

func (d *wechatDedupTracker) markSent(ns []notice, now time.Time) {
	if len(ns) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pruneLocked(now)
	for _, n := range ns {
		id := strings.TrimSpace(n.entryID)
		if id == "" {
			continue
		}
		if _, exists := d.seen[id]; !exists {
			d.order = append(d.order, id)
		}
		d.seen[id] = now
	}
	for len(d.order) > d.maxSize {
		drop := d.order[0]
		d.order = d.order[1:]
		delete(d.seen, drop)
	}
}

func (d *wechatDedupTracker) pruneLocked(now time.Time) {
	if len(d.order) == 0 {
		return
	}
	keep := d.order[:0]
	for _, id := range d.order {
		if at, ok := d.seen[id]; ok && now.Sub(at) < d.ttl {
			keep = append(keep, id)
		} else {
			delete(d.seen, id)
		}
	}
	d.order = keep
}

// wechatTypingKeepalive tracks one active background typing indicator loop.
type wechatTypingKeepalive struct {
	cancel   context.CancelFunc
	replaced atomic.Bool
	done     chan struct{}
}

// ilinkFlexString unmarshals JSON strings or numbers (iLink message_id may be
// serialized as either a numeric ID or a string).
type ilinkFlexString string

func (f *ilinkFlexString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = ilinkFlexString(strings.TrimSpace(s))
		return nil
	}
	*f = ilinkFlexString(strings.TrimSpace(string(trimmed)))
	return nil
}

type ilinkBaseInfo struct {
	ChannelVersion string `json:"channel_version"`
}

type ilinkGetUpdatesReq struct {
	GetUpdatesBuf string        `json:"get_updates_buf"`
	BaseInfo      ilinkBaseInfo `json:"base_info"`
}

type ilinkTextItem struct {
	Text string `json:"text"`
}

type ilinkMsgItem struct {
	Type     int            `json:"type"`
	TextItem *ilinkTextItem `json:"text_item,omitempty"`
}

type ilinkInboundMessage struct {
	Seq          int64           `json:"seq,omitempty"`
	MessageID    ilinkFlexString `json:"message_id,omitempty"`
	FromUserID   string          `json:"from_user_id"`
	ToUserID     string          `json:"to_user_id"`
	ContextToken string          `json:"context_token"`
	MessageType  int             `json:"message_type"`
	CreateTimeMs int64           `json:"create_time_ms"`
	ItemList     []ilinkMsgItem  `json:"item_list"`
}

type ilinkGetUpdatesResp struct {
	Ret           int                   `json:"ret"`
	ErrCode       int                   `json:"errcode"`
	ErrMsg        string                `json:"errmsg"`
	Msgs          []ilinkInboundMessage `json:"msgs"`
	GetUpdatesBuf string                `json:"get_updates_buf"`
}

type ilinkSendMsgBody struct {
	FromUserID   string         `json:"from_user_id"`
	ToUserID     string         `json:"to_user_id"`
	ClientID     string         `json:"client_id"`
	MessageType  int            `json:"message_type"`
	MessageState int            `json:"message_state"`
	ItemList     []ilinkMsgItem `json:"item_list"`
	ContextToken string         `json:"context_token"`
}

type ilinkSendMessageReq struct {
	Msg      ilinkSendMsgBody `json:"msg"`
	BaseInfo ilinkBaseInfo    `json:"base_info"`
}

type ilinkSendMessageResp struct {
	Ret     int    `json:"ret"`
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}

type ilinkGetConfigReq struct {
	ILinkUserID  string        `json:"ilink_user_id"`
	ContextToken string        `json:"context_token"`
	BaseInfo     ilinkBaseInfo `json:"base_info"`
}

type ilinkGetConfigResp struct {
	Ret          int    `json:"ret"`
	ErrCode      int    `json:"errcode"`
	ErrMsg       string `json:"errmsg"`
	TypingTicket string `json:"typing_ticket"`
}

type ilinkSendTypingReq struct {
	ILinkUserID  string        `json:"ilink_user_id"`
	TypingTicket string        `json:"typing_ticket"`
	Status       int           `json:"status"`
	BaseInfo     ilinkBaseInfo `json:"base_info"`
}

type ilinkSendTypingResp struct {
	Ret     int    `json:"ret"`
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}

type ilinkAPIError struct {
	statusCode int
	code       int
	msg        string
}

func (e *ilinkAPIError) Error() string {
	if e.msg != "" {
		return fmt.Sprintf("微信 iLink 接口返回错误 (code=%d): %s", e.code, e.msg)
	}
	if e.code != 0 {
		return fmt.Sprintf("微信 iLink 接口返回错误码 %d", e.code)
	}
	return fmt.Sprintf("微信 iLink HTTP %d", e.statusCode)
}

func (e *ilinkAPIError) isContextExpired() bool {
	return e.code == wechatSessionExpiredCode
}

func (e *ilinkAPIError) isSessionConflict() bool {
	return e.code == wechatSessionTimeoutCode
}

func (e *ilinkAPIError) isAuthError() bool {
	return e.statusCode == http.StatusUnauthorized || e.statusCode == http.StatusForbidden
}

func (e *ilinkAPIError) isRetryable() bool {
	if e.isContextExpired() || e.isSessionConflict() || e.isAuthError() {
		return false
	}
	return e.statusCode == http.StatusTooManyRequests || e.statusCode >= 500
}

type wechatTypingCache struct {
	userID       string
	contextToken string
	ticket       string
	fetchedAt    time.Time
}

// WeChatAdapter implements Integration, IntegrationDescriptor,
// OutboundIntegration, NoticeIntegration, InstantOutboundIntegration, and
// TypingIntegration for Personal WeChat ClawBot (iLink Bot API).
type WeChatAdapter struct {
	sp  *Super
	mgr *IntegrationManager

	mu                   sync.RWMutex
	lastInboundAt        time.Time
	typingCache          wechatTypingCache
	inboundSeen          map[string]struct{}
	inboundOrder         []string
	consecutiveConflicts int
	conflictTokenHash    string
	dedup                *wechatDedupTracker

	typingMu   sync.Mutex
	typingSess *wechatTypingKeepalive
	typingWG   sync.WaitGroup

	defaultHTTPClient *http.Client
	defaultPollClient *http.Client

	// Overridable seams for deterministic unit tests.
	baseURLOverride string
	httpClient      *http.Client
	pollClient      *http.Client
	chunkSpacing    time.Duration
	retryBase       time.Duration
	pollIdleDelay   time.Duration
	typingInterval  time.Duration
	typingMaxTTL    time.Duration
	nowFn           func() time.Time
	sleepFn         func(ctx context.Context, d time.Duration) error
}

// newWeChatHTTPClient returns an HTTP client for WeChat iLink requests that
// strictly disallows HTTP redirects so 3xx responses (including 307/308 POST
// redirects) cannot bypass the *.weixin.qq.com host allowlist or leak
// bot_token, context_token, or message payloads to an off-domain host.
func newWeChatHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return errors.New("wechat iLink redirects are disallowed")
		},
	}
}

func newWeChatAdapter(sp *Super, mgr *IntegrationManager) *WeChatAdapter {
	return &WeChatAdapter{
		sp:                sp,
		mgr:               mgr,
		inboundSeen:       make(map[string]struct{}),
		dedup:             newWeChatDedupTracker(wechatDedupTTL, wechatDedupMaxEntries),
		defaultHTTPClient: newWeChatHTTPClient(wechatSendTimeout),
		defaultPollClient: newWeChatHTTPClient(wechatPollTimeout),
		chunkSpacing:      wechatDefaultChunkSpacing,
		retryBase:         500 * time.Millisecond,
		pollIdleDelay:     300 * time.Millisecond,
		typingInterval:    wechatTypingInterval,
		typingMaxTTL:      wechatTypingMaxTTL,
		nowFn:             time.Now,
	}
}

func (w *WeChatAdapter) Kind() string { return wechatKind }

func (w *WeChatAdapter) now() time.Time {
	if w.nowFn != nil {
		return w.nowFn()
	}
	return time.Now()
}

func (w *WeChatAdapter) sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	if w.sleepFn != nil {
		return w.sleepFn(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (w *WeChatAdapter) Meta() IntegrationMeta {
	return IntegrationMeta{
		Kind:        wechatKind,
		Name:        "微信 ClawBot",
		Subtitle:    "个人微信双向对话与通知 · 扫码直绑",
		Description: "扫码直绑个人微信 ClawBot：在微信直接给 Collie 发消息干活，回复与拍板选项实时回发（回复序号即可拍板）；遵循 24h 会话窗口，凭据 0600 隔离保存。",
		Order:       14,
	}
}

func (w *WeChatAdapter) IsConfigured(cfg IntegrationConfig) bool {
	wc := parseWeChatConfig(cfg.Config)
	return strings.TrimSpace(cfg.Secrets["bot_token"]) != "" && strings.TrimSpace(wc.ILinkUserID) != ""
}

func (w *WeChatAdapter) SecretSet(cfg IntegrationConfig) bool {
	return strings.TrimSpace(cfg.Secrets["bot_token"]) != ""
}

func (w *WeChatAdapter) SanitizeConfig(cfg IntegrationConfig) map[string]any {
	wc := parseWeChatConfig(cfg.Config)
	return map[string]any{
		"base_url":          wc.BaseURL,
		"ilink_bot_id":      maskIdentifier(wc.ILinkBotID),
		"ilink_user_id":     maskIdentifier(wc.ILinkUserID),
		"bidirectional":     wc.Bidirectional,
		"sync_hub_messages": wc.SyncHubMessages,
		"ack_on_activate":   wc.AckOnActivate,
	}
}

func (w *WeChatAdapter) ValidateSave(raw json.RawMessage) (json.RawMessage, error) {
	wc := parseWeChatConfig(raw)
	var wire struct {
		BaseURL         *string `json:"base_url"`
		ILinkBotID      *string `json:"ilink_bot_id"`
		ILinkUserID     *string `json:"ilink_user_id"`
		SyncHubMessages *bool   `json:"sync_hub_messages"`
		ClearBinding    bool    `json:"clear_binding"`
	}
	_ = json.Unmarshal(raw, &wire)
	if wire.ClearBinding {
		wc.ILinkBotID = ""
		wc.ILinkUserID = ""
		w.resetConsecutiveConflicts()
	}
	if w.mgr != nil {
		// Preserve bound identifiers, base URL, and omitted toggles when updating
		// partial options because SanitizeConfig only returns masked IDs to UI.
		prev := parseWeChatConfig(w.mgr.ConfigSnapshot(wechatKind).Config)
		if wire.BaseURL == nil {
			wc.BaseURL = prev.BaseURL
		}
		if !wire.ClearBinding {
			if wire.ILinkBotID == nil {
				wc.ILinkBotID = prev.ILinkBotID
			}
			if wire.ILinkUserID == nil {
				wc.ILinkUserID = prev.ILinkUserID
			}
		}
		if wire.SyncHubMessages == nil {
			wc.SyncHubMessages = prev.SyncHubMessages
		}
	}
	allowLoopback := strings.TrimSpace(w.baseURLOverride) != ""
	cleanBase, err := validateWeChatBaseURL(wc.BaseURL, allowLoopback)
	if err != nil {
		return nil, err
	}
	wc.BaseURL = cleanBase
	return json.Marshal(wc)
}

func (w *WeChatAdapter) Health() IntegrationHealth {
	if w.mgr != nil {
		return w.mgr.Health(wechatKind)
	}
	return IntegrationHealth{State: HealthUnconfigured}
}

type wechatSessionSnapshot struct {
	Bound           bool
	State           string
	ContextUpdated  time.Time
	RemainingSec    int64
	ContextExpired  bool
	LastConflictAt  string
	LastConflictMsg string
}

func (w *WeChatAdapter) evaluateSession(cfg IntegrationConfig, now time.Time) wechatSessionSnapshot {
	snap := wechatSessionSnapshot{
		Bound: w.IsConfigured(cfg),
		State: wechatSessionUnbound,
	}
	if !snap.Bound {
		return snap
	}
	cur := parseWeChatCursor(cfg.Cursor)
	snap.ContextExpired = cur.ContextExpired
	snap.LastConflictAt = cur.LastConflictAt
	snap.LastConflictMsg = cur.LastConflictMsg

	ctxTok := strings.TrimSpace(cfg.Secrets["context_token"])
	if ctxTok == "" {
		snap.State = wechatSessionAwaitingActivation
		return snap
	}
	var updatedAt time.Time
	if cur.ContextUpdatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, cur.ContextUpdatedAt); err == nil {
			updatedAt = parsed
			snap.ContextUpdated = parsed
		}
	}
	if cur.ContextExpired {
		snap.State = wechatSessionExpired
		return snap
	}
	if !updatedAt.IsZero() {
		age := now.Sub(updatedAt)
		if age < 0 {
			age = 0
		}
		rem := wechatContextWindow - age
		if rem <= 0 {
			snap.State = wechatSessionExpired
			snap.RemainingSec = 0
			return snap
		}
		snap.RemainingSec = int64(rem.Seconds())
		if age >= wechatContextWarnThreshold {
			snap.State = wechatSessionExpiringSoon
			return snap
		}
	}
	snap.State = wechatSessionActive
	return snap
}

func formatWeChatSessionDetail(s wechatSessionSnapshot, bidirectional bool) string {
	modeLabel := "单向通知"
	if bidirectional {
		modeLabel = "双向对话"
	}
	switch s.State {
	case wechatSessionUnbound:
		return "尚未扫码绑定个人微信 ClawBot"
	case wechatSessionAwaitingActivation:
		return "已绑定 · 待激活：请用微信给 ClawBot 发任意消息获取 context_token"
	case wechatSessionExpired:
		return "24h 会话窗口已过期 · 请用微信给 ClawBot 发任意消息续期"
	case wechatSessionExpiringSoon:
		mins := max(1, int(s.RemainingSec/60))
		return fmt.Sprintf("会话即将过期（剩余约 %d 分钟）· 请给 ClawBot 发消息保活", mins)
	default:
		if s.RemainingSec > 0 {
			hrs := max(1, int((s.RemainingSec+1800)/3600))
			return fmt.Sprintf("%s就绪 · 24h 会话窗口剩余约 %d 小时", modeLabel, hrs)
		}
		return modeLabel + "就绪"
	}
}

func (w *WeChatAdapter) ExtraView() map[string]any {
	now := w.now()
	var cfg IntegrationConfig
	if w.mgr != nil {
		cfg = w.mgr.ConfigSnapshot(wechatKind)
	}
	wc := parseWeChatConfig(cfg.Config)
	sess := w.evaluateSession(cfg, now)
	chType := "notify"
	if wc.Bidirectional {
		chType = "chat"
	}
	out := map[string]any{
		"channel_type":          chType,
		"bidirectional":         wc.Bidirectional,
		"bound":                 sess.Bound,
		"bot_id_masked":         maskIdentifier(wc.ILinkBotID),
		"user_id_masked":        maskIdentifier(wc.ILinkUserID),
		"session_state":         sess.State,
		"session_detail":        formatWeChatSessionDetail(sess, wc.Bidirectional),
		"context_token_set":     strings.TrimSpace(cfg.Secrets["context_token"]) != "",
		"context_remaining_sec": sess.RemainingSec,
		"context_expired":       sess.ContextExpired,
		"conflict_warning":      "请勿将同一微信 ClawBot 账号同时挂载在多个客户端实例上，否则并发长轮询会触发会话冲突（-14）。",
	}
	if !sess.ContextUpdated.IsZero() {
		out["context_updated_at"] = sess.ContextUpdated.UTC().Format(time.RFC3339)
	}
	if sess.LastConflictMsg != "" {
		out["last_conflict_msg"] = sess.LastConflictMsg
		out["last_conflict_at"] = sess.LastConflictAt
	}
	return out
}

func (w *WeChatAdapter) effectiveBaseURL(wc WeChatConfig) (string, error) {
	if strings.TrimSpace(w.baseURLOverride) != "" {
		return validateWeChatBaseURL(w.baseURLOverride, true)
	}
	return validateWeChatBaseURL(wc.BaseURL, false)
}

func (w *WeChatAdapter) apiClient(forPoll bool) *http.Client {
	if forPoll {
		if w.pollClient != nil {
			return w.pollClient
		}
		if w.defaultPollClient != nil {
			return w.defaultPollClient
		}
		return newWeChatHTTPClient(wechatPollTimeout)
	}
	if w.httpClient != nil {
		return w.httpClient
	}
	if w.defaultHTTPClient != nil {
		return w.defaultHTTPClient
	}
	return newWeChatHTTPClient(wechatSendTimeout)
}

func (w *WeChatAdapter) postILinkJSON(ctx context.Context, forPoll bool, baseURL, path, botToken string, reqBody any, respOut any, extraSecrets ...string) error {
	cleanBase, err := validateWeChatBaseURL(baseURL, strings.TrimSpace(w.baseURLOverride) != "")
	if err != nil {
		return err
	}
	b, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}
	endpoint := cleanBase + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return errors.New(scrubWeChatSecrets(err.Error(), append([]string{botToken}, extraSecrets...)...))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("AuthorizationType", "ilink_bot_token")
	req.Header.Set("Authorization", "Bearer "+botToken)
	req.Header.Set("X-WECHAT-UIN", randomWeChatUIN())
	req.Header.Set("iLink-App-ClientVersion", wechatClientVersionHeader)

	resp, err := w.apiClient(forPoll).Do(req)
	if resp != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return errors.New(scrubWeChatSecrets(err.Error(), append([]string{botToken}, extraSecrets...)...))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, wechatMaxRespBytes))
	if err != nil {
		return errors.New(scrubWeChatSecrets(err.Error(), append([]string{botToken}, extraSecrets...)...))
	}
	if resp.StatusCode >= 300 {
		return &ilinkAPIError{
			statusCode: resp.StatusCode,
			msg:        clip(scrubWeChatSecrets(string(raw), append([]string{botToken}, extraSecrets...)...), 200),
		}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if respOut != nil {
		if err := json.Unmarshal(raw, respOut); err != nil {
			return fmt.Errorf("解析微信 iLink 响应失败：%w", err)
		}
	}
	return nil
}

func ilinkResultCode(ret, errcode int) int {
	if errcode != 0 {
		return errcode
	}
	return ret
}

func (w *WeChatAdapter) getUpdates(ctx context.Context, baseURL, botToken, buf string) (ilinkGetUpdatesResp, error) {
	var resp ilinkGetUpdatesResp
	req := ilinkGetUpdatesReq{
		GetUpdatesBuf: buf,
		BaseInfo:      ilinkBaseInfo{ChannelVersion: wechatChannelVersion},
	}
	if err := w.postILinkJSON(ctx, true, baseURL, "/ilink/bot/getupdates", botToken, req, &resp); err != nil {
		return ilinkGetUpdatesResp{}, err
	}
	if code := ilinkResultCode(resp.Ret, resp.ErrCode); code != 0 {
		return resp, &ilinkAPIError{
			statusCode: http.StatusOK,
			code:       code,
			msg:        scrubWeChatSecrets(strings.TrimSpace(resp.ErrMsg), botToken),
		}
	}
	return resp, nil
}

func (w *WeChatAdapter) sendTextMessage(ctx context.Context, baseURL, botToken, toUserID, contextToken, text string) (string, error) {
	clientID := randomWeChatClientID()
	req := ilinkSendMessageReq{
		Msg: ilinkSendMsgBody{
			FromUserID:   "",
			ToUserID:     toUserID,
			ClientID:     clientID,
			MessageType:  2,
			MessageState: 2,
			ItemList: []ilinkMsgItem{
				{
					Type:     1,
					TextItem: &ilinkTextItem{Text: text},
				},
			},
			ContextToken: contextToken,
		},
		BaseInfo: ilinkBaseInfo{ChannelVersion: wechatChannelVersion},
	}
	var lastErr error
	for attempt := 0; attempt < wechatMaxRetryAttempts; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var resp ilinkSendMessageResp
		err := w.postILinkJSON(ctx, false, baseURL, "/ilink/bot/sendmessage", botToken, req, &resp, contextToken)
		if err == nil {
			if code := ilinkResultCode(resp.Ret, resp.ErrCode); code != 0 {
				err = &ilinkAPIError{
					statusCode: http.StatusOK,
					code:       code,
					msg:        scrubWeChatSecrets(strings.TrimSpace(resp.ErrMsg), botToken, contextToken),
				}
			} else {
				return clientID, nil
			}
		}
		var apiErr *ilinkAPIError
		if errors.As(err, &apiErr) {
			if apiErr.isContextExpired() {
				w.markContextExpired()
				return "", apiErr
			}
			if apiErr.isSessionConflict() {
				w.recordConflict("sendmessage 返回 -14：检测到微信长连接会话冲突或失效，请检查是否与其他客户端实例共用同一账号")
				return "", apiErr
			}
			if apiErr.isAuthError() {
				return "", fmt.Errorf("%w: 微信 ClawBot 凭据失效，请重新扫码绑定", ErrAuthFailed)
			}
			if !apiErr.isRetryable() {
				return "", apiErr
			}
		}
		lastErr = err
		if attempt+1 < wechatMaxRetryAttempts {
			wait := w.retryBase * time.Duration(1<<attempt)
			if serr := w.sleep(ctx, wait); serr != nil {
				return "", serr
			}
		}
	}
	return "", lastErr
}

func (w *WeChatAdapter) getTypingTicket(ctx context.Context, baseURL, botToken, userID, contextToken string) (string, error) {
	now := w.now()
	w.mu.RLock()
	cached := w.typingCache
	w.mu.RUnlock()
	if cached.ticket != "" && cached.userID == userID && cached.contextToken == contextToken && now.Sub(cached.fetchedAt) < wechatTypingTicketTTL {
		return cached.ticket, nil
	}

	req := ilinkGetConfigReq{
		ILinkUserID:  userID,
		ContextToken: contextToken,
		BaseInfo:     ilinkBaseInfo{ChannelVersion: wechatChannelVersion},
	}
	var resp ilinkGetConfigResp
	if err := w.postILinkJSON(ctx, false, baseURL, "/ilink/bot/getconfig", botToken, req, &resp, contextToken); err != nil {
		return "", err
	}
	if code := ilinkResultCode(resp.Ret, resp.ErrCode); code != 0 {
		return "", &ilinkAPIError{statusCode: http.StatusOK, code: code, msg: scrubWeChatSecrets(strings.TrimSpace(resp.ErrMsg), botToken, contextToken)}
	}
	ticket := strings.TrimSpace(resp.TypingTicket)
	if ticket == "" {
		return "", errors.New("empty typing_ticket")
	}
	w.mu.Lock()
	w.typingCache = wechatTypingCache{
		userID:       userID,
		contextToken: contextToken,
		ticket:       ticket,
		fetchedAt:    now,
	}
	w.mu.Unlock()
	return ticket, nil
}

func (w *WeChatAdapter) sendTyping(ctx context.Context, baseURL, botToken, userID, contextToken string, status int) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(contextToken) == "" || strings.TrimSpace(botToken) == "" {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, wechatTypingTimeout)
	defer cancel()
	ticket, err := w.getTypingTicket(tctx, baseURL, botToken, userID, contextToken)
	if err != nil || ticket == "" {
		return err
	}
	req := ilinkSendTypingReq{
		ILinkUserID:  userID,
		TypingTicket: ticket,
		Status:       status,
		BaseInfo:     ilinkBaseInfo{ChannelVersion: wechatChannelVersion},
	}
	var resp ilinkSendTypingResp
	if err := w.postILinkJSON(tctx, false, baseURL, "/ilink/bot/sendtyping", botToken, req, &resp, contextToken, ticket); err != nil {
		return err
	}
	if code := ilinkResultCode(resp.Ret, resp.ErrCode); code != 0 {
		w.mu.Lock()
		if w.typingCache.ticket == ticket {
			w.typingCache = wechatTypingCache{}
		}
		w.mu.Unlock()
		return &ilinkAPIError{statusCode: http.StatusOK, code: code, msg: scrubWeChatSecrets(strings.TrimSpace(resp.ErrMsg), botToken, contextToken, ticket)}
	}
	return nil
}

func (w *WeChatAdapter) startTyping(parentCtx context.Context, baseURL, botToken, userID, contextToken string) {
	if w == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(contextToken) == "" || strings.TrimSpace(botToken) == "" {
		return
	}
	interval := w.typingInterval
	if interval <= 0 {
		interval = wechatTypingInterval
	}
	maxTTL := w.typingMaxTTL
	if maxTTL <= 0 {
		maxTTL = wechatTypingMaxTTL
	}
	tctx, cancel := context.WithTimeout(parentCtx, maxTTL)
	sess := &wechatTypingKeepalive{cancel: cancel, done: make(chan struct{})}

	w.typingMu.Lock()
	if prev := w.typingSess; prev != nil {
		prev.replaced.Store(true)
		prev.cancel()
	}
	w.typingSess = sess
	w.typingWG.Add(1)
	w.typingMu.Unlock()

	go func() {
		defer w.typingWG.Done()
		defer close(sess.done)
		defer cancel()
		defer func() {
			w.typingMu.Lock()
			if w.typingSess == sess {
				w.typingSess = nil
			}
			w.typingMu.Unlock()
		}()

		if tctx.Err() != nil {
			return
		}
		_ = w.sendTyping(tctx, baseURL, botToken, userID, contextToken, wechatTypingStatusOn)
		defer func() {
			if !sess.replaced.Load() {
				offCtx, offCancel := context.WithTimeout(context.Background(), wechatTypingTimeout)
				defer offCancel()
				_ = w.sendTyping(offCtx, baseURL, botToken, userID, contextToken, wechatTypingStatusOff)
			}
		}()

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-tctx.Done():
				return
			case <-ticker.C:
				if tctx.Err() != nil {
					return
				}
				_ = w.sendTyping(tctx, baseURL, botToken, userID, contextToken, wechatTypingStatusOn)
			}
		}
	}()
}

// StopTyping immediately cancels any active WeChat typing keepalive loop
// (which then sends status=2 cancel on exit). Non-blocking and safe under locks.
func (w *WeChatAdapter) StopTyping() {
	if w == nil {
		return
	}
	w.typingMu.Lock()
	sess := w.typingSess
	w.typingSess = nil
	w.typingMu.Unlock()
	if sess != nil {
		sess.cancel()
	}
}

func wechatTokenDigest(tok string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(tok)))
	return hex.EncodeToString(sum[:8])
}

func (w *WeChatAdapter) noteConsecutiveConflict(botToken string) int {
	h := wechatTokenDigest(botToken)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.conflictTokenHash != h {
		w.conflictTokenHash = h
		w.consecutiveConflicts = 0
	}
	w.consecutiveConflicts++
	return w.consecutiveConflicts
}

func (w *WeChatAdapter) resetConsecutiveConflicts() {
	w.mu.Lock()
	w.consecutiveConflicts = 0
	w.mu.Unlock()
}

func (w *WeChatAdapter) saveCursor(cur WeChatCursor) {
	if w.mgr == nil {
		return
	}
	if b, err := json.Marshal(cur); err == nil {
		_ = w.mgr.SaveCursor(wechatKind, b)
	}
}

func (w *WeChatAdapter) markContextExpired() {
	if w.mgr == nil {
		return
	}
	snap := w.mgr.ConfigSnapshot(wechatKind)
	wc := parseWeChatConfig(snap.Config)
	cur := parseWeChatCursor(w.mgr.Cursor(wechatKind))
	if !cur.ContextExpired {
		cur.ContextExpired = true
		w.saveCursor(cur)
	}
	w.mgr.reportHealth(wechatKind, HealthConnected, formatWeChatSessionDetail(wechatSessionSnapshot{
		Bound:          true,
		State:          wechatSessionExpired,
		ContextExpired: true,
	}, wc.Bidirectional))
}

func (w *WeChatAdapter) recordConflict(msg string) {
	if w.mgr == nil {
		return
	}
	cur := parseWeChatCursor(w.mgr.Cursor(wechatKind))
	cur.LastConflictAt = w.now().UTC().Format(time.RFC3339)
	cur.LastConflictMsg = msg
	w.saveCursor(cur)
}

func isWeChatKeepalivePing(text string) bool {
	s := strings.ToLower(strings.TrimSpace(text))
	switch s {
	case "ping", "/ping", "激活", "保活", "续期", "hi", "hello", "你好", "1", "#":
		return true
	default:
		return false
	}
}

func extractWeChatText(m ilinkInboundMessage) string {
	var parts []string
	for _, it := range m.ItemList {
		if it.Type == 1 && it.TextItem != nil {
			if t := strings.TrimSpace(it.TextItem.Text); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func wechatInboundDedupKey(m ilinkInboundMessage, text string) string {
	if id := strings.TrimSpace(string(m.MessageID)); id != "" && id != "0" {
		return "msg:" + id
	}
	if m.Seq > 0 {
		return "seq:" + strconv.FormatInt(m.Seq, 10)
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(m.FromUserID) + "\x00" + strconv.FormatInt(m.CreateTimeMs, 10) + "\x00" + text))
	return "hash:" + hex.EncodeToString(sum[:8])
}

func (w *WeChatAdapter) claimInboundDedup(key string) bool {
	if key == "" {
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.inboundSeen == nil {
		w.inboundSeen = make(map[string]struct{})
	}
	if _, dup := w.inboundSeen[key]; dup {
		return false
	}
	w.inboundSeen[key] = struct{}{}
	w.inboundOrder = append(w.inboundOrder, key)
	for len(w.inboundOrder) > wechatInboundDedupMaxEntries {
		drop := w.inboundOrder[0]
		w.inboundOrder = w.inboundOrder[1:]
		delete(w.inboundSeen, drop)
	}
	return true
}

func (w *WeChatAdapter) recordInboundTime(now time.Time) {
	w.mu.Lock()
	if now.After(w.lastInboundAt) {
		w.lastInboundAt = now
	}
	w.mu.Unlock()
}

func (w *WeChatAdapter) matchPendingOption(text string) (string, string, bool) {
	if w == nil || w.sp == nil {
		return "", "", false
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", "", false
	}
	w.sp.mu.Lock()
	if w.sp.st == nil {
		w.sp.mu.Unlock()
		return "", "", false
	}
	pending := w.sp.pendingLocked(w.now())
	w.sp.mu.Unlock()

	var latest *PendingItem
	for i := range pending {
		p := &pending[i]
		if len(cleanOptions(p.Options)) == 0 {
			continue
		}
		if latest == nil || !p.At.Before(latest.At) {
			latest = p
		}
	}
	if latest == nil {
		return "", "", false
	}
	opts := cleanOptions(latest.Options)
	if m := wechatOptionIndexRe.FindStringSubmatch(trimmed); len(m) == 2 {
		idx, err := strconv.Atoi(m[1])
		if err == nil && idx >= 1 && idx <= len(opts) {
			return latest.ID, opts[idx-1], true
		}
	}
	for _, opt := range opts {
		if strings.EqualFold(trimmed, strings.TrimSpace(opt)) {
			return latest.ID, opt, true
		}
	}
	return "", "", false
}

// Run maintains the iLink getupdates long-polling loop. Bound-user messages
// continuously refresh context_token (keeping the 24h session window alive)
// and, when Bidirectional is enabled, enter Collie's chat:main pipeline with
// pending-option quick picking and typing indicators.
func (w *WeChatAdapter) Run(ctx context.Context, cfg IntegrationConfig, sink EventSink) error {
	wc := parseWeChatConfig(cfg.Config)
	botToken := strings.TrimSpace(cfg.Secrets["bot_token"])
	boundUserID := strings.TrimSpace(wc.ILinkUserID)
	if botToken == "" || boundUserID == "" {
		return fmt.Errorf("%w: 尚未扫码绑定个人微信 ClawBot", ErrAuthFailed)
	}
	baseURL, err := w.effectiveBaseURL(wc)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAuthFailed, err)
	}
	cur := parseWeChatCursor(cfg.Cursor)
	defer func() {
		w.StopTyping()
		w.typingWG.Wait()
	}()

	reportSessionHealth := func() {
		if sink == nil {
			return
		}
		snap := cfg
		if w.mgr != nil {
			snap = w.mgr.ConfigSnapshot(wechatKind)
		}
		curCfg := parseWeChatConfig(snap.Config)
		sess := w.evaluateSession(snap, w.now())
		sink.ReportHealth(HealthConnected, formatWeChatSessionDetail(sess, curCfg.Bidirectional))
	}

	reportSessionHealth()

	for {
		if ctx.Err() != nil {
			return nil
		}
		resp, err := w.getUpdates(ctx, baseURL, botToken, cur.GetUpdatesBuf)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			var apiErr *ilinkAPIError
			if errors.As(err, &apiErr) {
				if apiErr.isAuthError() {
					return fmt.Errorf("%w: 微信 ClawBot 登录凭据已失效，请重新扫码绑定", ErrAuthFailed)
				}
				if apiErr.isSessionConflict() {
					conflicts := w.noteConsecutiveConflict(botToken)
					conflictMsg := "检测到微信长连接会话冲突或过期（-14）：请确认未与其他客户端实例共用同一 ClawBot 账号，或重新扫码绑定"
					w.recordConflict(conflictMsg)
					if conflicts >= wechatMaxConsecutiveConflict {
						w.resetConsecutiveConflicts()
						return fmt.Errorf("%w: %s", ErrAuthFailed, conflictMsg)
					}
					return errors.New(conflictMsg)
				}
			}
			return err
		}
		w.resetConsecutiveConflicts()

		cursorDirty := false
		if resp.GetUpdatesBuf != "" && resp.GetUpdatesBuf != cur.GetUpdatesBuf {
			cur.GetUpdatesBuf = resp.GetUpdatesBuf
			cursorDirty = true
		}

		prevSnap := cfg
		if w.mgr != nil {
			prevSnap = w.mgr.ConfigSnapshot(wechatKind)
		}
		prevSess := w.evaluateSession(prevSnap, w.now())

		liveCfg := parseWeChatConfig(prevSnap.Config)
		if liveCfg.ILinkUserID != "" {
			boundUserID = strings.TrimSpace(liveCfg.ILinkUserID)
		}

		var latestToken string
		var latestText string
		var emittedAny bool
		for _, m := range resp.Msgs {
			if m.MessageType == 2 {
				continue
			}
			from := strings.TrimSpace(m.FromUserID)
			if liveCfg.ILinkBotID != "" && from == strings.TrimSpace(liveCfg.ILinkBotID) {
				continue
			}
			// Strict sender whitelist: only the bound personal WeChat user is allowed.
			if boundUserID == "" || from != boundUserID {
				continue
			}

			text := extractWeChatText(m)
			dedupKey := wechatInboundDedupKey(m, text)
			if !w.claimInboundDedup(dedupKey) {
				continue
			}

			now := w.now()
			w.recordInboundTime(now)
			tok := strings.TrimSpace(m.ContextToken)
			if tok != "" {
				latestToken = tok
				latestText = text
				if w.mgr != nil && w.mgr.secrets != nil {
					_ = w.mgr.secrets.Update(wechatKind, map[string]string{"context_token": tok})
				}
				cur.ContextUpdatedAt = now.UTC().Format(time.RFC3339)
				cur.ContextExpired = false
				cur.LastConflictMsg = ""
				w.saveCursor(cur)
				cursorDirty = false
			}

			if liveCfg.Bidirectional && text != "" && sink != nil {
				ev := HumanEvent{
					Source:    wechatKind,
					DedupKey:  dedupKey,
					Thread:    mainThread,
					From:      wechatKind,
					Text:      text,
					ChatID:    from,
					MessageID: strings.TrimSpace(string(m.MessageID)),
					ChatType:  "p2p",
				}
				if reID, optText, picked := w.matchPendingOption(text); picked {
					ev.Pick = true
					ev.ReEntryID = reID
					ev.Text = optText
				}
				if err := sink.EmitHuman(ctx, ev); err != nil {
					log.Printf("wechat emit human: %s", scrubWeChatSecrets(err.Error(), botToken, tok))
				} else {
					emittedAny = true
				}
			}
		}

		if emittedAny && latestToken != "" {
			w.startTyping(ctx, baseURL, botToken, boundUserID, latestToken)
		}

		if latestToken != "" {
			reportSessionHealth()

			if !liveCfg.Bidirectional && liveCfg.AckOnActivate {
				needAck := prevSess.State == wechatSessionAwaitingActivation ||
					prevSess.State == wechatSessionExpired ||
					prevSess.State == wechatSessionExpiringSoon ||
					isWeChatKeepalivePing(latestText)
				if needAck {
					ackCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
					ackText := "Collie 微信通知会话已激活/续期（有效窗口约 24 小时）。"
					_, _ = w.sendTextMessage(ackCtx, baseURL, botToken, boundUserID, latestToken, ackText)
					cancel()
				}
			}
		} else {
			reportSessionHealth()
		}

		if cursorDirty {
			w.saveCursor(cur)
		}

		if w.pollIdleDelay > 0 {
			if err := w.sleep(ctx, w.pollIdleDelay); err != nil {
				return nil
			}
		}
	}
}

// ShouldInstantSync reports whether Collie's reply should be forwarded
// immediately to personal WeChat (bypassing the 20s notification batch and 75s
// Web-active silence). Strict source-channel affinity ensures replies pinned to
// another channel or unpinned Web UI / timer replies are never hijacked onto
// WeChat.
func (w *WeChatAdapter) ShouldInstantSync(e *Entry, fromChannel bool) bool {
	if w == nil || e == nil || w.mgr == nil {
		return false
	}
	if e.replyChannel != "" && e.replyChannel != wechatKind {
		return false
	}
	snap := w.mgr.ConfigSnapshot(wechatKind)
	if !snap.Enabled || !w.IsConfigured(snap) {
		return false
	}
	wc := parseWeChatConfig(snap.Config)
	if !wc.Bidirectional {
		return false
	}
	now := w.now()
	sess := w.evaluateSession(snap, now)
	if sess.State != wechatSessionActive && sess.State != wechatSessionExpiringSoon {
		return false
	}
	if fromChannel || e.replyChannel == wechatKind {
		return true
	}
	return e.replyChannel == "" && e.instantBroadcast && wc.SyncHubMessages
}

// SyncHubMessages reports whether Collie Hub messages (Web UI, timers, and
// proactive notifications with no specific channel origin) should be pushed to
// WeChat. Defaults to false.
func (w *WeChatAdapter) SyncHubMessages() bool {
	if w == nil || w.mgr == nil {
		return false
	}
	return parseWeChatConfig(w.mgr.ConfigSnapshot(wechatKind).Config).SyncHubMessages
}

// CanInstantSend reports whether WeChat bidirectional chat is enabled, bound,
// and has an active 24h context_token for urgent immediate system events.
func (w *WeChatAdapter) CanInstantSend() bool {
	if w == nil || w.mgr == nil {
		return false
	}
	snap := w.mgr.ConfigSnapshot(wechatKind)
	if !snap.Enabled || !w.IsConfigured(snap) {
		return false
	}
	wc := parseWeChatConfig(snap.Config)
	if !wc.Bidirectional {
		return false
	}
	sess := w.evaluateSession(snap, w.now())
	return sess.State == wechatSessionActive || sess.State == wechatSessionExpiringSoon
}

// SendReply implements OutboundIntegration, immediately forwarding Collie's
// reply and decision options to personal WeChat during active bidirectional
// conversations without duplicating into the 20s notification batch.
func (w *WeChatAdapter) SendReply(ctx context.Context, e *Entry, _ string) (OutboundReceipt, error) {
	if w == nil || e == nil || w.mgr == nil {
		return OutboundReceipt{}, nil
	}
	if !w.ShouldInstantSync(e, e.replyChannel == wechatKind) {
		return OutboundReceipt{}, nil
	}
	defer w.StopTyping()
	snap := w.mgr.ConfigSnapshot(wechatKind)
	now := w.now()
	sess := w.evaluateSession(snap, now)
	if sess.State == wechatSessionAwaitingActivation {
		return OutboundReceipt{}, errors.New("微信 ClawBot 尚未激活：请先在微信向机器人发送任意消息获取 context_token")
	}
	if sess.State == wechatSessionExpired {
		w.markContextExpired()
		return OutboundReceipt{}, errors.New("微信 ClawBot 24h 会话窗口已过期：请先在微信向机器人发送任意消息续期")
	}

	nProbe := []notice{{entryID: e.ID}}
	if e.ID != "" && len(w.dedup.filter(nProbe, now)) == 0 {
		return OutboundReceipt{}, nil
	}

	wc := parseWeChatConfig(snap.Config)
	botToken := strings.TrimSpace(snap.Secrets["bot_token"])
	ctxTok := strings.TrimSpace(snap.Secrets["context_token"])
	baseURL, err := w.effectiveBaseURL(wc)
	if err != nil {
		return OutboundReceipt{}, err
	}

	chunks := formatWeChatEntryChunks(e, wechatMaxMessageRunes)
	if len(chunks) == 0 {
		return OutboundReceipt{}, nil
	}
	var lastClientID string
	for i, text := range chunks {
		if i > 0 && w.chunkSpacing > 0 {
			if err := w.sleep(ctx, w.chunkSpacing); err != nil {
				return OutboundReceipt{}, err
			}
		}
		cid, err := w.sendTextMessage(ctx, baseURL, botToken, wc.ILinkUserID, ctxTok, text)
		if err != nil {
			if errors.Is(err, ErrAuthFailed) {
				w.mgr.reportHealthError(wechatKind, cleanAuthError(err))
			}
			return OutboundReceipt{}, err
		}
		lastClientID = cid
	}
	if e.ID != "" {
		w.dedup.markSent(nProbe, now)
	}
	return OutboundReceipt{
		Kind:       wechatKind,
		ChatID:     wc.ILinkUserID,
		ExternalID: lastClientID,
	}, nil
}

// SyncResolved implements OutboundIntegration. Because iLink Bot API has no
// in-place message edit endpoint, resolved Web/other-channel decisions are
// acknowledged silently to avoid extra chat noise in personal WeChat.
func (w *WeChatAdapter) SyncResolved(_ context.Context, _ OutboundReceipt, _ string) error {
	return nil
}

// Test validates binding, context_token activation, and 24h session window,
// then sends a harmless test notification via iLink sendmessage.
func (w *WeChatAdapter) Test(ctx context.Context, cfg IntegrationConfig) TestResult {
	start := w.now()
	wc := parseWeChatConfig(cfg.Config)
	botToken := strings.TrimSpace(cfg.Secrets["bot_token"])
	if botToken == "" || strings.TrimSpace(wc.ILinkUserID) == "" {
		return TestResult{OK: false, Message: "尚未扫码绑定个人微信 ClawBot，请先点击「生成绑定二维码」完成扫码登录。"}
	}
	sess := w.evaluateSession(cfg, start)
	switch sess.State {
	case wechatSessionAwaitingActivation:
		return TestResult{
			OK:      false,
			Message: "已完成扫码绑定，但尚未获取 context_token：请打开个人微信向该 ClawBot 发送任意一条消息（如「你好」）激活后再测试。",
			Detail:  map[string]any{"session_state": sess.State},
		}
	case wechatSessionExpired:
		return TestResult{
			OK:      false,
			Message: "24 小时会话窗口已过期，微信服务端会拦截主动推送：请打开微信向该 ClawBot 发送任意一条消息续期后再测试。",
			Detail:  map[string]any{"session_state": sess.State},
		}
	}
	ctxTok := strings.TrimSpace(cfg.Secrets["context_token"])
	baseURL, err := w.effectiveBaseURL(wc)
	if err != nil {
		return TestResult{OK: false, Message: err.Error()}
	}
	testText := "Collie · 测试提醒：个人微信 ClawBot 通知通路正常。"
	if wc.Bidirectional {
		testText = "Collie · 测试提醒：个人微信 ClawBot 双向对话与通知通路正常。"
	}
	if _, err := w.sendTextMessage(ctx, baseURL, botToken, wc.ILinkUserID, ctxTok, testText); err != nil {
		var apiErr *ilinkAPIError
		if errors.As(err, &apiErr) && apiErr.isContextExpired() {
			return TestResult{
				OK:      false,
				Message: "微信返回会话已过期（ret: -2）：请打开个人微信向该 ClawBot 发送任意一条消息刷新 context_token 后重试。",
				Detail:  map[string]any{"session_state": wechatSessionExpired},
			}
		}
		if errors.As(err, &apiErr) && apiErr.isSessionConflict() {
			return TestResult{
				OK:      false,
				Message: "微信返回会话冲突或超时（-14）：请确认没有与其他客户端实例共用同一 ClawBot 账号，或重新扫码绑定。",
				Detail:  map[string]any{"session_state": sess.State},
			}
		}
		return TestResult{OK: false, Message: "发送测试消息失败：" + scrubWeChatSecrets(err.Error(), botToken, ctxTok)}
	}
	lat := w.now().Sub(start).Milliseconds()
	hrs := max(1, int((sess.RemainingSec+1800)/3600))
	return TestResult{
		OK:        true,
		LatencyMs: lat,
		Message:   fmt.Sprintf("测试提醒已发送到个人微信（%dms · 24h 会话窗口剩余约 %d 小时）", lat, hrs),
		Detail: map[string]any{
			"session_state":         sess.State,
			"context_remaining_sec": sess.RemainingSec,
		},
	}
}

// CanSendNotices reports whether Personal WeChat ClawBot is enabled and bound.
func (w *WeChatAdapter) CanSendNotices() bool {
	if w == nil || w.mgr == nil {
		return false
	}
	snap := w.mgr.ConfigSnapshot(wechatKind)
	return snap.Enabled && w.IsConfigured(snap)
}

// SendNotices delivers batched Collie notices to personal WeChat via iLink
// sendmessage when an active (<24h) context_token is available.
func (w *WeChatAdapter) SendNotices(ctx context.Context, ns []notice, _ string) error {
	if w == nil || w.mgr == nil || len(ns) == 0 {
		return nil
	}
	snap := w.mgr.ConfigSnapshot(wechatKind)
	if !snap.Enabled || !w.IsConfigured(snap) {
		return nil
	}
	wc := parseWeChatConfig(snap.Config)
	ns = filterNoticesForChannel(ns, wechatKind, wc.SyncHubMessages)
	if len(ns) == 0 {
		return nil
	}
	now := w.now()
	sess := w.evaluateSession(snap, now)
	switch sess.State {
	case wechatSessionAwaitingActivation:
		w.mgr.reportHealth(wechatKind, HealthConnected, formatWeChatSessionDetail(sess, wc.Bidirectional))
		return errors.New("微信 ClawBot 尚未激活：请先在微信向机器人发送任意消息获取 context_token")
	case wechatSessionExpired:
		w.markContextExpired()
		return errors.New("微信 ClawBot 24h 会话窗口已过期：请先在微信向机器人发送任意消息续期")
	}

	fresh := w.dedup.filter(ns, now)
	if len(fresh) == 0 {
		return nil
	}
	botToken := strings.TrimSpace(snap.Secrets["bot_token"])
	ctxTok := strings.TrimSpace(snap.Secrets["context_token"])
	baseURL, err := w.effectiveBaseURL(wc)
	if err != nil {
		return err
	}

	chunks := formatWeChatNoticeChunks(fresh, wechatMaxMessageRunes)
	for i, text := range chunks {
		if i > 0 && w.chunkSpacing > 0 {
			if err := w.sleep(ctx, w.chunkSpacing); err != nil {
				return err
			}
		}
		if _, err := w.sendTextMessage(ctx, baseURL, botToken, wc.ILinkUserID, ctxTok, text); err != nil {
			if errors.Is(err, ErrAuthFailed) {
				w.mgr.reportHealthError(wechatKind, cleanAuthError(err))
			}
			return err
		}
	}
	w.dedup.markSent(fresh, now)
	return nil
}

func formatWeChatEntryChunks(e *Entry, maxRunes int) []string {
	if e == nil {
		return nil
	}
	n := notice{
		tone:    e.Tone,
		text:    e.Text,
		options: cleanOptions(e.Options),
		check:   e.Check,
		entryID: e.ID,
	}
	if strings.TrimSpace(n.text) == "" && len(n.options) == 0 {
		return nil
	}
	return formatWeChatNoticeChunks([]notice{n}, maxRunes)
}

func formatWeChatNoticeChunks(ns []notice, maxRunes int) []string {
	if maxRunes < 200 {
		maxRunes = 200
	}

	var blocks []string
	for _, n := range ns {
		var sb strings.Builder
		body := strings.TrimSpace(n.text)
		if body != "" {
			sb.WriteString(body)
		}
		if len(n.options) > 0 {
			var opts []string
			for i, o := range n.options {
				o = strings.TrimSpace(o)
				if o != "" {
					opts = append(opts, fmt.Sprintf("%d. %s", i+1, o))
				}
			}
			if len(opts) > 0 {
				if sb.Len() > 0 {
					sb.WriteString("\n\n")
				}
				sb.WriteString(strings.Join(opts, "\n"))
				sb.WriteString("\n（回复序号即可拍板）")
			}
		}
		if sb.Len() > 0 {
			blocks = append(blocks, splitWeChatTextByRunes(sb.String(), maxRunes-40)...)
		}
	}
	if len(blocks) == 0 {
		return nil
	}

	var chunks []string
	var cur strings.Builder
	curRunes := 0
	flush := func() {
		if curRunes == 0 {
			return
		}
		chunks = append(chunks, cur.String())
		cur.Reset()
		curRunes = 0
	}
	for _, blk := range blocks {
		r := utf8.RuneCountInString(blk)
		sep := 0
		if curRunes > 0 {
			sep = 2
		}
		if curRunes > 0 && curRunes+sep+r > maxRunes {
			flush()
		}
		if curRunes > 0 {
			cur.WriteString("\n\n")
			curRunes += 2
		}
		cur.WriteString(blk)
		curRunes += r
	}
	flush()

	if len(chunks) > 1 {
		total := len(chunks)
		for i := range chunks {
			chunks[i] = fmt.Sprintf("(%d/%d)\n%s", i+1, total, chunks[i])
		}
	}
	return chunks
}

func splitWeChatTextByRunes(text string, maxRunes int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if maxRunes <= 0 || utf8.RuneCountInString(text) <= maxRunes {
		return []string{text}
	}
	runes := []rune(text)
	var out []string
	for len(runes) > 0 {
		if len(runes) <= maxRunes {
			part := strings.TrimSpace(string(runes))
			if part != "" {
				out = append(out, part)
			}
			break
		}
		cut := maxRunes
		minBreak := maxRunes / 2
		found := -1
		for i := cut; i > minBreak; i-- {
			if i >= 2 && runes[i-1] == '\n' && runes[i-2] == '\n' {
				found = i
				break
			}
		}
		if found < 0 {
			for i := cut; i > minBreak; i-- {
				if runes[i-1] == '\n' {
					found = i
					break
				}
			}
		}
		if found < 0 {
			for i := cut; i > minBreak; i-- {
				if runes[i-1] == ' ' || runes[i-1] == '\t' {
					found = i
					break
				}
			}
		}
		if found > 0 {
			cut = found
		}
		part := strings.TrimSpace(string(runes[:cut]))
		if part != "" {
			out = append(out, part)
		}
		runes = runes[cut:]
		for len(runes) > 0 && (runes[0] == '\n' || runes[0] == ' ' || runes[0] == '\t') {
			runes = runes[1:]
		}
	}
	return out
}
