package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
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
	telegramKind                = "telegram"
	telegramDefaultAPIBase      = "https://api.telegram.org"
	telegramMaxMessageRunes     = 3800 // Safe headroom under Telegram's 4096-character limit for HTML tags and chunk headers.
	telegramMaxRetryAttempts    = 3
	telegramMaxRetryAfter       = 15 * time.Second
	telegramDefaultChunkSpacing = 350 * time.Millisecond
	telegramDefaultHealthPeriod = 10 * time.Minute
	telegramDefaultPollTimeout  = 30 // seconds for Bot API getUpdates long-polling
	telegramPollHTTPTimeout     = 45 * time.Second
	telegramAPIHTTPTimeout      = 20 * time.Second
	telegramSetupAPITimeout     = 15 * time.Second
	telegramTypingTimeout       = 5 * time.Second
	telegramTypingInterval      = 4 * time.Second
	telegramTypingMaxTTL        = 3 * time.Minute
	telegramDedupTTL            = 5 * time.Minute
	telegramDedupMaxEntries     = 256
	telegramInboundDedupMax     = 512
	telegramMaxRespBytes        = 2 << 20
)

var (
	telegramChatIDRe       = regexp.MustCompile(`^(?:-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,63})$`)
	telegramBotTokenPathRe = regexp.MustCompile(`/bot[^/\s]+/`)
	telegramOptionIndexRe  = regexp.MustCompile(`^(?:(?:#|选|选项)\s*)?([1-9])(?:\s*[.)、。])?$`)
	telegramURLUserinfoRe  = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s@]+)@`)
)

// TelegramConfig holds non-sensitive settings for the Telegram Bot channel.
// BotToken (and optional authenticated ProxyURL with credentials) are strictly
// stored in SecretStore (~/.collie/secrets.json, 0600) and never persisted in
// SQLite.
type TelegramConfig struct {
	ChatID              string  `json:"chat_id"`
	AllowedUserIDs      []int64 `json:"allowed_user_ids,omitempty"`
	MessageThreadID     int64   `json:"message_thread_id,omitempty"`
	ProxyURL            string  `json:"proxy_url,omitempty"`
	Bidirectional       bool    `json:"bidirectional"`
	SyncHubMessages     bool    `json:"sync_hub_messages"`
	DisableNotification bool    `json:"disable_notification,omitempty"`
	DisableLinkPreview  bool    `json:"disable_link_preview"`
	BotUsername         string  `json:"bot_username,omitempty"`
	BotName             string  `json:"bot_name,omitempty"`
}

// TelegramCursor persists the getUpdates offset in SQLite's integrations.cursor
// so Hub restarts do not replay previously processed updates.
type TelegramCursor struct {
	NextUpdateID int64 `json:"next_update_id,omitempty"`
}

func defaultTelegramConfig() TelegramConfig {
	return TelegramConfig{
		Bidirectional:      true,
		SyncHubMessages:    false,
		DisableLinkPreview: true,
	}
}

func parseTelegramAllowedUserIDs(raw json.RawMessage) ([]int64, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil
	}
	parseOne := func(s string) (int64, error) {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0, nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil || v <= 0 {
			return 0, fmt.Errorf("allowed_user_ids 包含无效用户 ID %q（必须为正整数 Telegram From.ID）", s)
		}
		return v, nil
	}
	seen := make(map[int64]struct{})
	var out []int64
	add := func(id int64) {
		if id <= 0 {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}

	if trimmed[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, errors.New("allowed_user_ids 格式无效，请填写正整数 Telegram 用户 ID 列表")
		}
		for _, item := range items {
			it := bytes.TrimSpace(item)
			if len(it) == 0 || string(it) == "null" {
				continue
			}
			var n int64
			if err := json.Unmarshal(it, &n); err == nil {
				if n <= 0 {
					return nil, fmt.Errorf("allowed_user_ids 包含无效用户 ID %d（必须为正整数）", n)
				}
				add(n)
				continue
			}
			var s string
			if err := json.Unmarshal(it, &s); err == nil {
				id, err := parseOne(s)
				if err != nil {
					return nil, err
				}
				add(id)
				continue
			}
			return nil, errors.New("allowed_user_ids 格式无效，请填写正整数 Telegram 用户 ID")
		}
		return out, nil
	}

	var str string
	if err := json.Unmarshal(trimmed, &str); err == nil {
		fields := strings.FieldsFunc(str, func(r rune) bool {
			return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '，' || r == '；'
		})
		for _, f := range fields {
			id, err := parseOne(f)
			if err != nil {
				return nil, err
			}
			add(id)
		}
		return out, nil
	}

	var single int64
	if err := json.Unmarshal(trimmed, &single); err == nil {
		if single <= 0 {
			return nil, fmt.Errorf("allowed_user_ids 包含无效用户 ID %d（必须为正整数）", single)
		}
		add(single)
		return out, nil
	}
	return nil, errors.New("allowed_user_ids 格式无效，请填写正整数 Telegram 用户 ID")
}

func parseTelegramConfigWithErr(raw json.RawMessage) (TelegramConfig, error) {
	cfg := defaultTelegramConfig()
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return cfg, nil
	}
	var wire struct {
		ChatID              *string         `json:"chat_id"`
		AllowedUserIDs      json.RawMessage `json:"allowed_user_ids"`
		MessageThreadID     json.RawMessage `json:"message_thread_id"`
		ProxyURL            *string         `json:"proxy_url"`
		Bidirectional       *bool           `json:"bidirectional"`
		SyncHubMessages     *bool           `json:"sync_hub_messages"`
		DisableNotification *bool           `json:"disable_notification"`
		DisableLinkPreview  *bool           `json:"disable_link_preview"`
		BotUsername         *string         `json:"bot_username"`
		BotName             *string         `json:"bot_name"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return cfg, err
	}
	if wire.ChatID != nil {
		cfg.ChatID = strings.TrimSpace(*wire.ChatID)
	}
	if len(bytes.TrimSpace(wire.AllowedUserIDs)) > 0 {
		ids, err := parseTelegramAllowedUserIDs(wire.AllowedUserIDs)
		if err != nil {
			return cfg, err
		}
		cfg.AllowedUserIDs = ids
	}
	if len(bytes.TrimSpace(wire.MessageThreadID)) > 0 && string(bytes.TrimSpace(wire.MessageThreadID)) != "null" {
		var n int64
		if err := json.Unmarshal(wire.MessageThreadID, &n); err == nil {
			if n < 0 {
				return cfg, errors.New("message_thread_id 必须为正整数")
			}
			cfg.MessageThreadID = n
		} else {
			var s string
			if err := json.Unmarshal(wire.MessageThreadID, &s); err == nil {
				s = strings.TrimSpace(s)
				if s != "" {
					parsed, perr := strconv.ParseInt(s, 10, 64)
					if perr != nil || parsed <= 0 {
						return cfg, errors.New("message_thread_id 必须为正整数")
					}
					cfg.MessageThreadID = parsed
				}
			}
		}
	}
	if wire.ProxyURL != nil {
		cfg.ProxyURL = strings.TrimSpace(*wire.ProxyURL)
	}
	if wire.Bidirectional != nil {
		cfg.Bidirectional = *wire.Bidirectional
	}
	if wire.SyncHubMessages != nil {
		cfg.SyncHubMessages = *wire.SyncHubMessages
	}
	if wire.DisableNotification != nil {
		cfg.DisableNotification = *wire.DisableNotification
	}
	if wire.DisableLinkPreview != nil {
		cfg.DisableLinkPreview = *wire.DisableLinkPreview
	}
	if wire.BotUsername != nil {
		cfg.BotUsername = strings.TrimPrefix(strings.TrimSpace(*wire.BotUsername), "@")
	}
	if wire.BotName != nil {
		cfg.BotName = strings.TrimSpace(*wire.BotName)
	}
	return cfg, nil
}

func parseTelegramConfig(raw json.RawMessage) TelegramConfig {
	cfg, err := parseTelegramConfigWithErr(raw)
	if err != nil {
		return defaultTelegramConfig()
	}
	return cfg
}

func parseTelegramCursor(raw json.RawMessage) TelegramCursor {
	var cur TelegramCursor
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return cur
	}
	_ = json.Unmarshal(raw, &cur)
	return cur
}

func validateTelegramProxyURL(raw string, allowCredentials bool) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if strings.ContainsAny(s, " \t\r\n\x00") {
		return "", errors.New("代理地址不能包含空格或控制字符")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Hostname() == "" {
		return "", errors.New("代理地址格式无效，示例：http://127.0.0.1:7890 或 socks5://127.0.0.1:1080")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return "", errors.New("代理协议仅支持 http://、https://、socks5:// 或 socks5h://")
	}
	if !allowCredentials && u.User != nil {
		return "", errors.New("带用户名/密码的代理地址请通过凭据字段提交，禁止明文写入非敏感配置")
	}
	return s, nil
}

func maskTelegramProxyURLForDisplay(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return telegramURLUserinfoRe.ReplaceAllString(s, "${1}***@")
	}
	if u.User != nil {
		u.User = nil
	}
	return u.String()
}

func scrubTelegramSecrets(s, token string) string {
	if s == "" {
		return ""
	}
	out := s
	if tok := strings.TrimSpace(token); tok != "" {
		out = strings.ReplaceAll(out, tok, "***")
	}
	out = telegramBotTokenPathRe.ReplaceAllString(out, "/bot***/")
	out = telegramURLUserinfoRe.ReplaceAllString(out, "${1}***@")
	return out
}

// telegramDedupTracker prevents duplicate notice delivery by entryID within a
// bounded time window and entry count.
type telegramDedupTracker struct {
	mu      sync.Mutex
	ttl     time.Duration
	maxSize int
	seen    map[string]time.Time
	order   []string
}

func newTelegramDedupTracker(ttl time.Duration, maxSize int) *telegramDedupTracker {
	if ttl <= 0 {
		ttl = telegramDedupTTL
	}
	if maxSize <= 0 {
		maxSize = telegramDedupMaxEntries
	}
	return &telegramDedupTracker{
		ttl:     ttl,
		maxSize: maxSize,
		seen:    make(map[string]time.Time),
	}
}

func (d *telegramDedupTracker) filter(ns []notice, now time.Time) []notice {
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

func (d *telegramDedupTracker) markSent(ns []notice, now time.Time) {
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

func (d *telegramDedupTracker) pruneLocked(now time.Time) {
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

// telegramTypingKeepalive tracks one active background typing indicator loop.
type telegramTypingKeepalive struct {
	cancel   context.CancelFunc
	replaced atomic.Bool
	done     chan struct{}
}

// telegramClientPool caches a single reusable *http.Transport and paired
// API / long-poll *http.Client instances for the active proxy configuration.
type telegramClientPool struct {
	proxyURL   string
	transport  *http.Transport
	apiClient  *http.Client
	pollClient *http.Client
}

// TelegramAdapter implements Integration, IntegrationDescriptor,
// OutboundIntegration, NoticeIntegration, InstantOutboundIntegration, and
// TypingIntegration for Telegram Bot two-way chat and outbound notifications.
type TelegramAdapter struct {
	sp  *Super
	mgr *IntegrationManager

	mu            sync.RWMutex
	botID         int64
	botUsername   string
	botName       string
	lastInboundAt time.Time
	inboundSeen   map[string]struct{}
	inboundOrder  []string

	clientMu   sync.Mutex
	clientPool *telegramClientPool

	typingMu   sync.Mutex
	typingSess *telegramTypingKeepalive
	typingWG   sync.WaitGroup

	dedup *telegramDedupTracker

	// Overridable seams for deterministic unit tests.
	apiBaseURL     string
	httpClient     *http.Client
	pollClient     *http.Client
	chunkSpacing   time.Duration
	healthPeriod   time.Duration
	pollTimeoutSec int
	pollIdleDelay  time.Duration
	retryBase      time.Duration
	typingInterval time.Duration
	typingMaxTTL   time.Duration
	nowFn          func() time.Time
	sleepFn        func(ctx context.Context, d time.Duration) error
}

func newTelegramAdapter(sp *Super, mgr *IntegrationManager) *TelegramAdapter {
	return &TelegramAdapter{
		sp:             sp,
		mgr:            mgr,
		inboundSeen:    make(map[string]struct{}),
		dedup:          newTelegramDedupTracker(telegramDedupTTL, telegramDedupMaxEntries),
		chunkSpacing:   telegramDefaultChunkSpacing,
		healthPeriod:   telegramDefaultHealthPeriod,
		pollTimeoutSec: telegramDefaultPollTimeout,
		pollIdleDelay:  300 * time.Millisecond,
		retryBase:      500 * time.Millisecond,
		typingInterval: telegramTypingInterval,
		typingMaxTTL:   telegramTypingMaxTTL,
		nowFn:          time.Now,
	}
}

func (t *TelegramAdapter) Kind() string { return telegramKind }

func (t *TelegramAdapter) now() time.Time {
	if t.nowFn != nil {
		return t.nowFn()
	}
	return time.Now()
}

func (t *TelegramAdapter) sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	if t.sleepFn != nil {
		return t.sleepFn(ctx, d)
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

func (t *TelegramAdapter) Meta() IntegrationMeta {
	return IntegrationMeta{
		Kind:        telegramKind,
		Name:        "Telegram 机器人",
		Subtitle:    "双向对话与通知推送 · 支持单聊/群组/Topic 与代理",
		Description: "通过 Telegram Bot 与 Collie 双向对话或接收通知：仅允许白名单用户派活与点击按钮，回复与选项按钮实时同步；支持代理与 0600 凭据隔离。",
		Order:       12,
	}
}

func (t *TelegramAdapter) IsConfigured(cfg IntegrationConfig) bool {
	tc := parseTelegramConfig(cfg.Config)
	if strings.TrimSpace(tc.ChatID) == "" || strings.TrimSpace(cfg.Secrets["bot_token"]) == "" {
		return false
	}
	if tc.Bidirectional && len(tc.AllowedUserIDs) == 0 {
		return false
	}
	return true
}

func (t *TelegramAdapter) SecretSet(cfg IntegrationConfig) bool {
	return strings.TrimSpace(cfg.Secrets["bot_token"]) != ""
}

func (t *TelegramAdapter) SanitizeConfig(cfg IntegrationConfig) map[string]any {
	tc := parseTelegramConfig(cfg.Config)
	t.mu.RLock()
	botUser := t.botUsername
	botName := t.botName
	t.mu.RUnlock()
	if botUser == "" {
		botUser = tc.BotUsername
	}
	if botName == "" {
		botName = tc.BotName
	}
	proxyDisplay := maskTelegramProxyURLForDisplay(tc.ProxyURL)
	proxySecretSet := proxyDisplay != "" && telegramProxySecretMatchesHost(cfg.Secrets["proxy_url"], proxyDisplay)
	allowedIDs := tc.AllowedUserIDs
	if allowedIDs == nil {
		allowedIDs = []int64{}
	}
	return map[string]any{
		"chat_id":              tc.ChatID,
		"allowed_user_ids":     allowedIDs,
		"message_thread_id":    tc.MessageThreadID,
		"proxy_url":            proxyDisplay,
		"proxy_secret_set":     proxySecretSet,
		"bidirectional":        tc.Bidirectional,
		"sync_hub_messages":    tc.SyncHubMessages,
		"disable_notification": tc.DisableNotification,
		"disable_link_preview": tc.DisableLinkPreview,
		"bot_username":         botUser,
		"bot_name":             botName,
	}
}

func (t *TelegramAdapter) ValidateSave(raw json.RawMessage) (json.RawMessage, error) {
	tc, err := parseTelegramConfigWithErr(raw)
	if err != nil {
		return nil, err
	}
	if tc.ChatID != "" && !telegramChatIDRe.MatchString(tc.ChatID) {
		return nil, errors.New("Chat ID 格式无效，请填写数字 ID（如 123456789 / -1001234567890）或 @channel_name")
	}
	if tc.Bidirectional && tc.ChatID != "" && len(tc.AllowedUserIDs) == 0 {
		return nil, errors.New("双向对话模式必须填写至少一个允许的用户 ID（allowed_user_ids），防止群聊非白名单成员越权")
	}
	if tc.MessageThreadID < 0 {
		return nil, errors.New("message_thread_id 必须为正整数")
	}
	if tc.ProxyURL != "" {
		cleanProxy, err := validateTelegramProxyURL(tc.ProxyURL, false)
		if err != nil {
			return nil, err
		}
		tc.ProxyURL = cleanProxy
	}
	return json.Marshal(tc)
}

func (t *TelegramAdapter) Health() IntegrationHealth {
	if t.mgr != nil {
		return t.mgr.Health(telegramKind)
	}
	return IntegrationHealth{State: HealthUnconfigured}
}

func (t *TelegramAdapter) ExtraView() map[string]any {
	t.mu.RLock()
	botUser := t.botUsername
	botName := t.botName
	t.mu.RUnlock()
	bidir := true
	if t.mgr != nil {
		bidir = parseTelegramConfig(t.mgr.ConfigSnapshot(telegramKind).Config).Bidirectional
	}
	chType := "notify"
	if bidir {
		chType = "chat"
	}
	return map[string]any{
		"channel_type":  chType,
		"bidirectional": bidir,
		"bot_username":  botUser,
		"bot_name":      botName,
	}
}

func (t *TelegramAdapter) baseURL() string {
	if strings.TrimSpace(t.apiBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(t.apiBaseURL), "/")
	}
	return telegramDefaultAPIBase
}

func telegramProxySecretMatchesHost(secretRaw, cfgProxy string) bool {
	s := strings.TrimSpace(secretRaw)
	c := strings.TrimSpace(cfgProxy)
	if s == "" || c == "" {
		return false
	}
	su, err1 := url.Parse(s)
	cu, err2 := url.Parse(c)
	if err1 != nil || err2 != nil {
		return false
	}
	return strings.EqualFold(su.Scheme, cu.Scheme) && strings.EqualFold(su.Host, cu.Host)
}

func (t *TelegramAdapter) effectiveProxyURL(tc TelegramConfig, secrets map[string]string) (string, error) {
	cfgProxy := strings.TrimSpace(tc.ProxyURL)
	if cfgProxy == "" {
		return "", nil
	}
	if secProxy := strings.TrimSpace(secrets["proxy_url"]); secProxy != "" && telegramProxySecretMatchesHost(secProxy, cfgProxy) {
		return validateTelegramProxyURL(secProxy, true)
	}
	return validateTelegramProxyURL(cfgProxy, false)
}

// getHTTPClient returns a shared, connection-pooled *http.Client for the
// active proxyURL. Both short API calls and long-poll getUpdates share one
// underlying *http.Transport; a new Transport is created only on first use or
// when proxyURL changes (closing idle connections on the superseded pool).
func (t *TelegramAdapter) getHTTPClient(proxyRaw string, forPoll bool) (*http.Client, error) {
	normProxy := strings.TrimSpace(proxyRaw)
	if forPoll && t.pollClient != nil && normProxy == "" {
		return t.pollClient, nil
	}
	if !forPoll && t.httpClient != nil && normProxy == "" {
		return t.httpClient, nil
	}

	t.clientMu.Lock()
	defer t.clientMu.Unlock()

	if t.clientPool != nil && t.clientPool.proxyURL == normProxy {
		if forPoll {
			return t.clientPool.pollClient, nil
		}
		return t.clientPool.apiClient, nil
	}

	tr := http.DefaultTransport.(*http.Transport).Clone()
	if normProxy != "" {
		u, err := url.Parse(normProxy)
		if err != nil {
			return nil, fmt.Errorf("代理地址解析失败：%w", err)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	if t.clientPool != nil && t.clientPool.transport != nil {
		t.clientPool.transport.CloseIdleConnections()
	}
	t.clientPool = &telegramClientPool{
		proxyURL:   normProxy,
		transport:  tr,
		apiClient:  &http.Client{Transport: tr, Timeout: telegramAPIHTTPTimeout},
		pollClient: &http.Client{Transport: tr, Timeout: telegramPollHTTPTimeout},
	}
	if forPoll {
		return t.clientPool.pollClient, nil
	}
	return t.clientPool.apiClient, nil
}

type telegramAPIResponse struct {
	OK          bool            `json:"ok"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Result      json.RawMessage `json:"result"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

type telegramBotInfo struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

type telegramSentMsgResult struct {
	MessageID int64 `json:"message_id"`
}

type telegramUser struct {
	ID       int64  `json:"id"`
	IsBot    bool   `json:"is_bot"`
	Username string `json:"username"`
}

type telegramChat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"` // "private" | "group" | "supergroup" | "channel"
	Username string `json:"username"`
}

type telegramMessage struct {
	MessageID       int64         `json:"message_id"`
	MessageThreadID int64         `json:"message_thread_id"`
	From            *telegramUser `json:"from"`
	Chat            telegramChat  `json:"chat"`
	Date            int64         `json:"date"`
	Text            string        `json:"text"`
	Caption         string        `json:"caption"`
}

type telegramCallbackQuery struct {
	ID      string           `json:"id"`
	From    *telegramUser    `json:"from"`
	Message *telegramMessage `json:"message"`
	Data    string           `json:"data"`
}

type telegramUpdate struct {
	UpdateID      int64                  `json:"update_id"`
	Message       *telegramMessage       `json:"message"`
	CallbackQuery *telegramCallbackQuery `json:"callback_query"`
}

type telegramHTTPError struct {
	statusCode  int
	errorCode   int
	description string
	retryAfter  time.Duration
}

func (e *telegramHTTPError) Error() string {
	if e.description != "" {
		return fmt.Sprintf("Telegram API 错误 (%d): %s", e.errorCode, e.description)
	}
	return fmt.Sprintf("Telegram HTTP %d", e.statusCode)
}

func (e *telegramHTTPError) isAuthError() bool {
	return e.statusCode == http.StatusUnauthorized || e.errorCode == http.StatusUnauthorized
}

func (e *telegramHTTPError) isConflictError() bool {
	return e.statusCode == http.StatusConflict || e.errorCode == http.StatusConflict
}

func (e *telegramHTTPError) isParseError() bool {
	if e.statusCode != http.StatusBadRequest && e.errorCode != http.StatusBadRequest {
		return false
	}
	desc := strings.ToLower(e.description)
	return strings.Contains(desc, "parse") || strings.Contains(desc, "entities")
}

func (e *telegramHTTPError) isRetryable() bool {
	return e.statusCode == http.StatusTooManyRequests || e.errorCode == http.StatusTooManyRequests || e.statusCode >= 500
}

func (t *TelegramAdapter) callAPI(ctx context.Context, client *http.Client, token, method string, payload any) (json.RawMessage, error) {
	endpoint := t.baseURL() + "/bot" + token + "/" + method
	var bodyReader io.Reader
	httpMethod := http.MethodGet
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(b)
		httpMethod = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, httpMethod, endpoint, bodyReader)
	if err != nil {
		return nil, errors.New(scrubTelegramSecrets(err.Error(), token))
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New(scrubTelegramSecrets(err.Error(), token))
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, telegramMaxRespBytes))
	if err != nil {
		return nil, errors.New(scrubTelegramSecrets(err.Error(), token))
	}
	var apiResp telegramAPIResponse
	if err := json.Unmarshal(raw, &apiResp); err != nil {
		if resp.StatusCode >= 300 {
			return nil, &telegramHTTPError{statusCode: resp.StatusCode, description: clip(scrubTelegramSecrets(string(raw), token), 200)}
		}
		return nil, fmt.Errorf("Telegram 响应解析失败：%w", err)
	}
	if !apiResp.OK || resp.StatusCode >= 300 {
		code := apiResp.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		retryAfter := time.Duration(apiResp.Parameters.RetryAfter) * time.Second
		if retryAfter > telegramMaxRetryAfter {
			retryAfter = telegramMaxRetryAfter
		}
		return nil, &telegramHTTPError{
			statusCode:  resp.StatusCode,
			errorCode:   code,
			description: scrubTelegramSecrets(strings.TrimSpace(apiResp.Description), token),
			retryAfter:  retryAfter,
		}
	}
	return apiResp.Result, nil
}

func (t *TelegramAdapter) getMe(ctx context.Context, client *http.Client, token string) (telegramBotInfo, error) {
	raw, err := t.callAPI(ctx, client, token, "getMe", nil)
	if err != nil {
		return telegramBotInfo{}, err
	}
	var info telegramBotInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return telegramBotInfo{}, fmt.Errorf("解析 Telegram getMe 响应失败：%w", err)
	}
	return info, nil
}

func (t *TelegramAdapter) deleteWebhook(ctx context.Context, client *http.Client, token string, dropPending bool) error {
	cctx, cancel := context.WithTimeout(ctx, telegramSetupAPITimeout)
	defer cancel()
	_, err := t.callAPI(cctx, client, token, "deleteWebhook", map[string]any{
		"drop_pending_updates": dropPending,
	})
	return err
}

func (t *TelegramAdapter) getUpdates(ctx context.Context, client *http.Client, token string, offset int64, timeoutSec int) ([]telegramUpdate, error) {
	body := map[string]any{
		"timeout":         timeoutSec,
		"allowed_updates": []string{"message", "callback_query"},
	}
	if offset > 0 {
		body["offset"] = offset
	}
	raw, err := t.callAPI(ctx, client, token, "getUpdates", body)
	if err != nil {
		return nil, err
	}
	var updates []telegramUpdate
	if err := json.Unmarshal(raw, &updates); err != nil {
		return nil, fmt.Errorf("解析 Telegram getUpdates 响应失败：%w", err)
	}
	return updates, nil
}

func (t *TelegramAdapter) sendChatActionTyping(ctx context.Context, client *http.Client, token string, tc TelegramConfig) {
	tctx, cancel := context.WithTimeout(ctx, telegramTypingTimeout)
	defer cancel()
	body := map[string]any{
		"chat_id": tc.ChatID,
		"action":  "typing",
	}
	if tc.MessageThreadID > 0 {
		body["message_thread_id"] = tc.MessageThreadID
	}
	_, _ = t.callAPI(tctx, client, token, "sendChatAction", body)
}

// startTyping launches (or smoothly resets) a lightweight background goroutine
// that sends sendChatAction("typing") immediately and refreshes it every
// typingInterval (default 4s) until StopTyping is called, maxTTL (default 3m)
// expires, or parentCtx is cancelled.
func (t *TelegramAdapter) startTyping(parentCtx context.Context, client *http.Client, token string, tc TelegramConfig) {
	if t == nil || client == nil || strings.TrimSpace(token) == "" || strings.TrimSpace(tc.ChatID) == "" {
		return
	}
	interval := t.typingInterval
	if interval <= 0 {
		interval = telegramTypingInterval
	}
	maxTTL := t.typingMaxTTL
	if maxTTL <= 0 {
		maxTTL = telegramTypingMaxTTL
	}
	tctx, cancel := context.WithTimeout(parentCtx, maxTTL)
	sess := &telegramTypingKeepalive{cancel: cancel, done: make(chan struct{})}

	t.typingMu.Lock()
	if prev := t.typingSess; prev != nil {
		prev.replaced.Store(true)
		prev.cancel()
	}
	t.typingSess = sess
	t.typingWG.Add(1)
	t.typingMu.Unlock()

	go func() {
		defer t.typingWG.Done()
		defer close(sess.done)
		defer cancel()
		defer func() {
			t.typingMu.Lock()
			if t.typingSess == sess {
				t.typingSess = nil
			}
			t.typingMu.Unlock()
		}()

		if tctx.Err() != nil {
			return
		}
		t.sendChatActionTyping(tctx, client, token, tc)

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
				t.sendChatActionTyping(tctx, client, token, tc)
			}
		}
	}()
}

// StopTyping immediately cancels any active Telegram typing keepalive loop.
// It is non-blocking and safe to call while holding external locks.
func (t *TelegramAdapter) StopTyping() {
	if t == nil {
		return
	}
	t.typingMu.Lock()
	sess := t.typingSess
	t.typingSess = nil
	t.typingMu.Unlock()
	if sess != nil {
		sess.cancel()
	}
}

func (t *TelegramAdapter) sendMessageWithRetry(ctx context.Context, client *http.Client, token string, tc TelegramConfig, htmlText, plainText string) (string, error) {
	return t.sendMessageWithMarkupAndRetry(ctx, client, token, tc, htmlText, plainText, nil)
}

func (t *TelegramAdapter) sendMessageWithMarkupAndRetry(ctx context.Context, client *http.Client, token string, tc TelegramConfig, htmlText, plainText string, markup *telegramInlineKeyboardMarkup) (string, error) {
	useHTML := strings.TrimSpace(htmlText) != ""
	var lastErr error
	for attempt := 0; attempt < telegramMaxRetryAttempts; attempt++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		body := map[string]any{
			"chat_id":              tc.ChatID,
			"disable_notification": tc.DisableNotification,
		}
		if tc.MessageThreadID > 0 {
			body["message_thread_id"] = tc.MessageThreadID
		}
		if tc.DisableLinkPreview {
			body["link_preview_options"] = map[string]any{"is_disabled": true}
		}
		if markup != nil && len(markup.InlineKeyboard) > 0 {
			body["reply_markup"] = markup
		}
		if useHTML {
			body["text"] = htmlText
			body["parse_mode"] = "HTML"
		} else {
			body["text"] = plainText
		}
		resRaw, err := t.callAPI(ctx, client, token, "sendMessage", body)
		if err == nil {
			var res telegramSentMsgResult
			if json.Unmarshal(resRaw, &res) == nil && res.MessageID > 0 {
				return strconv.FormatInt(res.MessageID, 10), nil
			}
			return "tg-sent", nil
		}
		var tgErr *telegramHTTPError
		if errors.As(err, &tgErr) {
			if tgErr.isParseError() && useHTML && strings.TrimSpace(plainText) != "" {
				useHTML = false
				continue
			}
			if tgErr.isAuthError() {
				return "", fmt.Errorf("%w: Telegram Bot Token 无效或已失效，请检查 @BotFather 令牌", ErrAuthFailed)
			}
			if !tgErr.isRetryable() {
				return "", tgErr
			}
			lastErr = tgErr
			wait := tgErr.retryAfter
			if wait <= 0 {
				wait = t.retryBase * time.Duration(1<<attempt)
			}
			if attempt+1 < telegramMaxRetryAttempts {
				if serr := t.sleep(ctx, wait); serr != nil {
					return "", serr
				}
			}
			continue
		}
		lastErr = err
		if attempt+1 < telegramMaxRetryAttempts {
			wait := t.retryBase * time.Duration(1<<attempt)
			if serr := t.sleep(ctx, wait); serr != nil {
				return "", serr
			}
		}
	}
	return "", lastErr
}

func (t *TelegramAdapter) answerCallbackQuery(ctx context.Context, client *http.Client, token, callbackID, text string) {
	if strings.TrimSpace(callbackID) == "" {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, telegramTypingTimeout)
	defer cancel()
	body := map[string]any{
		"callback_query_id": callbackID,
	}
	if s := strings.TrimSpace(text); s != "" {
		body["text"] = clip(s, 180)
	}
	if _, err := t.callAPI(cctx, client, token, "answerCallbackQuery", body); err != nil {
		log.Printf("telegram answerCallbackQuery: %s", scrubTelegramSecrets(err.Error(), token))
	}
}

func (t *TelegramAdapter) clearMessageReplyMarkup(ctx context.Context, client *http.Client, token string, chatID string, messageID int64) {
	if strings.TrimSpace(chatID) == "" || messageID <= 0 {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, telegramTypingTimeout)
	defer cancel()
	body := map[string]any{
		"chat_id":      chatID,
		"message_id":   messageID,
		"reply_markup": telegramInlineKeyboardMarkup{InlineKeyboard: [][]telegramInlineKeyboardButton{}},
	}
	if _, err := t.callAPI(cctx, client, token, "editMessageReplyMarkup", body); err != nil {
		log.Printf("telegram editMessageReplyMarkup: %s", scrubTelegramSecrets(err.Error(), token))
	}
}

// telegramIsAllowedSender strictly validates the sender's numeric Telegram
// From.ID against the configured owner allowlist. Bots, missing senders
// (anonymous admins/channel posts), and any non-whitelisted group member are
// unconditionally rejected.
func telegramIsAllowedSender(tc TelegramConfig, from *telegramUser, selfBotID int64) bool {
	if from == nil || from.IsBot || from.ID <= 0 {
		return false
	}
	if selfBotID > 0 && from.ID == selfBotID {
		return false
	}
	if len(tc.AllowedUserIDs) == 0 {
		return false
	}
	for _, allowed := range tc.AllowedUserIDs {
		if allowed > 0 && allowed == from.ID {
			return true
		}
	}
	return false
}

func (t *TelegramAdapter) handleCallbackQuery(ctx context.Context, client *http.Client, token string, liveCfg TelegramConfig, selfBotID int64, upd telegramUpdate, sink EventSink) bool {
	cq := upd.CallbackQuery
	if cq == nil {
		return false
	}
	if cq.From != nil && (cq.From.IsBot || (selfBotID > 0 && cq.From.ID == selfBotID)) {
		return false
	}
	if cq.Message == nil || !telegramMatchesTargetChat(liveCfg, cq.Message) || !telegramIsAllowedSender(liveCfg, cq.From, selfBotID) {
		t.answerCallbackQuery(ctx, client, token, cq.ID, "Unauthorized")
		return false
	}
	entryID, idx, ok := parseTelegramOptionCallbackData(cq.Data)
	if !ok {
		t.answerCallbackQuery(ctx, client, token, cq.ID, "Invalid option")
		return false
	}
	dedupKey := "cb:" + strings.TrimSpace(cq.ID)
	if strings.TrimSpace(cq.ID) == "" {
		dedupKey = fmt.Sprintf("cb:%d:%s:%d", upd.UpdateID, entryID, idx)
	}
	if !t.claimInboundDedup(dedupKey) {
		t.answerCallbackQuery(ctx, client, token, cq.ID, "Already handled")
		return false
	}

	chatIDStr := strconv.FormatInt(cq.Message.Chat.ID, 10)
	if t.sp == nil {
		t.answerCallbackQuery(ctx, client, token, cq.ID, "Service unavailable")
		return false
	}

	t.sp.mu.Lock()
	target := t.sp.findEntryLocked(entryID)
	if target == nil || target.Role != "collie" {
		t.sp.mu.Unlock()
		t.answerCallbackQuery(ctx, client, token, cq.ID, "Option expired")
		t.clearMessageReplyMarkup(ctx, client, token, chatIDStr, cq.Message.MessageID)
		return false
	}
	if t.sp.st.Dismissed[target.ID] || (target.Pick != nil && target.Pick.State != PickStateReceded) {
		t.sp.mu.Unlock()
		t.answerCallbackQuery(ctx, client, token, cq.ID, "Already resolved")
		t.clearMessageReplyMarkup(ctx, client, token, chatIDStr, cq.Message.MessageID)
		return false
	}
	opts := cleanOptions(target.Options)
	if idx < 1 || idx > len(opts) {
		t.sp.mu.Unlock()
		t.answerCallbackQuery(ctx, client, token, cq.ID, "Option out of range")
		return false
	}
	chosenText := opts[idx-1]
	t.sp.mu.Unlock()

	// Answer immediately to dismiss Telegram's button loading spinner.
	t.answerCallbackQuery(ctx, client, token, cq.ID, "Selected: "+clip(chosenText, 60))
	t.recordInboundTime(t.now())

	emitted := false
	if liveCfg.Bidirectional && sink != nil {
		chatType := "p2p"
		if cq.Message.Chat.Type == "group" || cq.Message.Chat.Type == "supergroup" || cq.Message.Chat.Type == "channel" {
			chatType = "group"
		}
		ev := HumanEvent{
			Source:    telegramKind,
			DedupKey:  dedupKey,
			Thread:    mainThread,
			From:      telegramKind,
			Text:      chosenText,
			ReEntryID: entryID,
			Pick:      true,
			ChatID:    chatIDStr,
			MessageID: strconv.FormatInt(cq.Message.MessageID, 10),
			ChatType:  chatType,
		}
		if err := sink.EmitHuman(ctx, ev); err != nil {
			log.Printf("telegram emit callback pick: %s", scrubTelegramSecrets(err.Error(), token))
		} else {
			emitted = true
		}
	}

	// Remove buttons to prevent duplicate clicks and mark DB record resolved.
	t.clearMessageReplyMarkup(ctx, client, token, chatIDStr, cq.Message.MessageID)
	if t.mgr != nil && t.mgr.db != nil {
		_, _ = markIntegrationMessageResolved(t.mgr.db, entryID, telegramKind)
	}
	return emitted
}

func (t *TelegramAdapter) saveCursor(cur TelegramCursor) {
	if t.mgr == nil {
		return
	}
	if b, err := json.Marshal(cur); err == nil {
		_ = t.mgr.SaveCursor(telegramKind, b)
	}
}

func (t *TelegramAdapter) claimInboundDedup(key string) bool {
	if key == "" {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.inboundSeen == nil {
		t.inboundSeen = make(map[string]struct{})
	}
	if _, dup := t.inboundSeen[key]; dup {
		return false
	}
	t.inboundSeen[key] = struct{}{}
	t.inboundOrder = append(t.inboundOrder, key)
	for len(t.inboundOrder) > telegramInboundDedupMax {
		drop := t.inboundOrder[0]
		t.inboundOrder = t.inboundOrder[1:]
		delete(t.inboundSeen, drop)
	}
	return true
}

func (t *TelegramAdapter) recordInboundTime(now time.Time) {
	t.mu.Lock()
	if now.After(t.lastInboundAt) {
		t.lastInboundAt = now
	}
	t.mu.Unlock()
}

func telegramMatchesTargetChat(tc TelegramConfig, msg *telegramMessage) bool {
	if msg == nil {
		return false
	}
	wantChat := strings.TrimSpace(tc.ChatID)
	if wantChat == "" {
		return false
	}
	if strings.HasPrefix(wantChat, "@") {
		if msg.Chat.Username == "" || !strings.EqualFold("@"+strings.TrimPrefix(msg.Chat.Username, "@"), wantChat) {
			return false
		}
	} else {
		if strconv.FormatInt(msg.Chat.ID, 10) != wantChat {
			return false
		}
	}
	if tc.MessageThreadID > 0 && msg.MessageThreadID != tc.MessageThreadID {
		return false
	}
	return true
}

func matchTelegramPendingOption(sp *Super, now time.Time, text string) (string, string, bool) {
	if sp == nil {
		return "", "", false
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", "", false
	}
	sp.mu.Lock()
	if sp.st == nil {
		sp.mu.Unlock()
		return "", "", false
	}
	pending := sp.pendingLocked(now)
	sp.mu.Unlock()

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
	if m := telegramOptionIndexRe.FindStringSubmatch(trimmed); len(m) == 2 {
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

// Run verifies the Telegram Bot Token via getMe and, when Bidirectional is
// enabled, runs the getUpdates long-polling loop to route configured-chat
// messages from allowlisted From.ID senders into Collie's chat:main pipeline.
func (t *TelegramAdapter) Run(ctx context.Context, cfg IntegrationConfig, sink EventSink) error {
	tc := parseTelegramConfig(cfg.Config)
	token := strings.TrimSpace(cfg.Secrets["bot_token"])
	if token == "" || strings.TrimSpace(tc.ChatID) == "" {
		return fmt.Errorf("%w: 请先填写 Telegram Bot Token 和 Chat ID", ErrAuthFailed)
	}
	if tc.Bidirectional && len(tc.AllowedUserIDs) == 0 {
		return fmt.Errorf("%w: 双向对话模式必须配置 allowed_user_ids 白名单", ErrAuthFailed)
	}
	proxyURL, err := t.effectiveProxyURL(tc, cfg.Secrets)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAuthFailed, err)
	}
	client, err := t.getHTTPClient(proxyURL, false)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAuthFailed, err)
	}

	verifyBot := func(bidirectional bool) error {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		info, err := t.getMe(cctx, client, token)
		if err != nil {
			var tgErr *telegramHTTPError
			if errors.As(err, &tgErr) && tgErr.isAuthError() {
				return fmt.Errorf("%w: Bot Token 无效或已被吊销", ErrAuthFailed)
			}
			return err
		}
		t.mu.Lock()
		t.botID = info.ID
		t.botUsername = strings.TrimPrefix(strings.TrimSpace(info.Username), "@")
		t.botName = strings.TrimSpace(info.FirstName)
		t.mu.Unlock()
		modeLabel := "单向通知就绪"
		if bidirectional {
			modeLabel = "双向对话就绪"
		}
		detail := modeLabel
		if info.Username != "" {
			detail = fmt.Sprintf("已连通 @%s · %s", info.Username, modeLabel)
		}
		sink.ReportHealth(HealthConnected, detail)
		return nil
	}

	if err := verifyBot(tc.Bidirectional); err != nil {
		return err
	}

	// One-way notify mode: periodic getMe health check only (no getUpdates polling).
	if !tc.Bidirectional {
		period := t.healthPeriod
		if period <= 0 {
			period = telegramDefaultHealthPeriod
		}
		ticker := time.NewTicker(period)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
				if err := verifyBot(false); err != nil {
					return err
				}
			}
		}
	}

	// Bidirectional mode: clear any stale webhook so getUpdates does not 409.
	if err := t.deleteWebhook(ctx, client, token, false); err != nil {
		var tgErr *telegramHTTPError
		if errors.As(err, &tgErr) && tgErr.isAuthError() {
			return fmt.Errorf("%w: Bot Token 无效或已被吊销", ErrAuthFailed)
		}
		log.Printf("telegram deleteWebhook: %s", scrubTelegramSecrets(err.Error(), token))
	}

	pollClient, err := t.getHTTPClient(proxyURL, true)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAuthFailed, err)
	}
	cur := parseTelegramCursor(cfg.Cursor)
	timeoutSec := t.pollTimeoutSec
	if timeoutSec < 0 {
		timeoutSec = 0
	}

	defer func() {
		t.StopTyping()
		t.typingWG.Wait()
	}()

	for {
		if ctx.Err() != nil {
			return nil
		}
		updates, err := t.getUpdates(ctx, pollClient, token, cur.NextUpdateID, timeoutSec)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			var tgErr *telegramHTTPError
			if errors.As(err, &tgErr) {
				if tgErr.isAuthError() {
					return fmt.Errorf("%w: Bot Token 无效或已被吊销", ErrAuthFailed)
				}
				if tgErr.isConflictError() {
					return errors.New("Telegram getUpdates 冲突（409）：可能存在另一套进程在拉取同一机器人，或机器人已配置 Webhook")
				}
			}
			return err
		}

		// Reload latest config flags in case user updated chat_id / allowed_user_ids / thread_id.
		liveCfg := tc
		if t.mgr != nil {
			liveCfg = parseTelegramConfig(t.mgr.ConfigSnapshot(telegramKind).Config)
		}

		t.mu.RLock()
		selfBotID := t.botID
		t.mu.RUnlock()

		cursorDirty := false
		emittedAny := false
		for _, upd := range updates {
			if upd.UpdateID+1 > cur.NextUpdateID {
				cur.NextUpdateID = upd.UpdateID + 1
				cursorDirty = true
			}
			if upd.CallbackQuery != nil {
				if t.handleCallbackQuery(ctx, client, token, liveCfg, selfBotID, upd, sink) {
					emittedAny = true
				}
				continue
			}
			msg := upd.Message
			if msg == nil {
				continue
			}
			// Strict dual allowlist: target chat_id (+ thread_id) AND sender From.ID.
			if !telegramMatchesTargetChat(liveCfg, msg) {
				continue
			}
			if !telegramIsAllowedSender(liveCfg, msg.From, selfBotID) {
				continue
			}
			text := strings.TrimSpace(msg.Text)
			if text == "" {
				text = strings.TrimSpace(msg.Caption)
			}
			if text == "" {
				continue
			}
			dedupKey := fmt.Sprintf("upd:%d", upd.UpdateID)
			if msg.MessageID > 0 {
				dedupKey = fmt.Sprintf("msg:%d:%d", msg.Chat.ID, msg.MessageID)
			}
			if !t.claimInboundDedup(dedupKey) {
				continue
			}

			t.recordInboundTime(t.now())
			if liveCfg.Bidirectional && sink != nil {
				chatType := "p2p"
				if msg.Chat.Type == "group" || msg.Chat.Type == "supergroup" || msg.Chat.Type == "channel" {
					chatType = "group"
				}
				ev := HumanEvent{
					Source:    telegramKind,
					DedupKey:  dedupKey,
					Thread:    mainThread,
					From:      telegramKind,
					Text:      text,
					ChatID:    strconv.FormatInt(msg.Chat.ID, 10),
					MessageID: strconv.FormatInt(msg.MessageID, 10),
					ChatType:  chatType,
				}
				if reID, optText, picked := matchTelegramPendingOption(t.sp, t.now(), text); picked {
					ev.Pick = true
					ev.ReEntryID = reID
					ev.Text = optText
				}
				if err := sink.EmitHuman(ctx, ev); err != nil {
					log.Printf("telegram emit human: %s", scrubTelegramSecrets(err.Error(), token))
				} else {
					emittedAny = true
				}
			}
		}

		if cursorDirty {
			t.saveCursor(cur)
		}
		if emittedAny {
			t.startTyping(ctx, client, token, liveCfg)
		}
		if t.pollIdleDelay > 0 {
			if err := t.sleep(ctx, t.pollIdleDelay); err != nil {
				return nil
			}
		}
	}
}

// ShouldInstantSync reports whether Collie's reply should be forwarded
// immediately to Telegram (bypassing the 20s notification batch and 75s
// Web-active silence). Strict source-channel affinity ensures replies pinned to
// another channel or unpinned Web UI / timer replies are never hijacked onto
// Telegram.
func (t *TelegramAdapter) ShouldInstantSync(e *Entry, fromChannel bool) bool {
	if t == nil || e == nil || t.mgr == nil {
		return false
	}
	if e.replyChannel != "" && e.replyChannel != telegramKind {
		return false
	}
	snap := t.mgr.ConfigSnapshot(telegramKind)
	if !snap.Enabled || !t.IsConfigured(snap) {
		return false
	}
	tc := parseTelegramConfig(snap.Config)
	if !tc.Bidirectional {
		return false
	}
	if fromChannel || e.replyChannel == telegramKind {
		return true
	}
	return e.replyChannel == "" && e.instantBroadcast && tc.SyncHubMessages
}

// SyncHubMessages reports whether Collie Hub messages (Web UI, timers, and
// proactive notifications with no specific channel origin) should be pushed to
// Telegram. Defaults to false.
func (t *TelegramAdapter) SyncHubMessages() bool {
	if t == nil || t.mgr == nil {
		return false
	}
	return parseTelegramConfig(t.mgr.ConfigSnapshot(telegramKind).Config).SyncHubMessages
}

// CanInstantSend reports whether Telegram bidirectional chat is enabled and
// configured for immediate urgent system events.
func (t *TelegramAdapter) CanInstantSend() bool {
	if t == nil || t.mgr == nil {
		return false
	}
	snap := t.mgr.ConfigSnapshot(telegramKind)
	if !snap.Enabled || !t.IsConfigured(snap) {
		return false
	}
	return parseTelegramConfig(snap.Config).Bidirectional
}

// SendReply implements OutboundIntegration, forwarding Collie's reply and
// decision options immediately to Telegram without duplicating into batched
// SendNotices.
func (t *TelegramAdapter) SendReply(ctx context.Context, e *Entry, _ string) (OutboundReceipt, error) {
	if t == nil || e == nil || t.mgr == nil {
		return OutboundReceipt{}, nil
	}
	if !t.ShouldInstantSync(e, e.replyChannel == telegramKind) {
		return OutboundReceipt{}, nil
	}
	defer t.StopTyping()
	snap := t.mgr.ConfigSnapshot(telegramKind)
	now := t.now()
	nProbe := []notice{{entryID: e.ID}}
	if e.ID != "" && len(t.dedup.filter(nProbe, now)) == 0 {
		return OutboundReceipt{}, nil
	}
	tc := parseTelegramConfig(snap.Config)
	token := strings.TrimSpace(snap.Secrets["bot_token"])
	proxyURL, err := t.effectiveProxyURL(tc, snap.Secrets)
	if err != nil {
		return OutboundReceipt{}, err
	}
	client, err := t.getHTTPClient(proxyURL, false)
	if err != nil {
		return OutboundReceipt{}, err
	}
	chunks := formatTelegramEntryChunks(e, telegramMaxMessageRunes)
	if len(chunks) == 0 {
		return OutboundReceipt{}, nil
	}
	var lastMsgID string
	for i, ch := range chunks {
		if i > 0 && t.chunkSpacing > 0 {
			if err := t.sleep(ctx, t.chunkSpacing); err != nil {
				return OutboundReceipt{}, err
			}
		}
		mid, err := t.sendMessageWithMarkupAndRetry(ctx, client, token, tc, ch.html, ch.plain, ch.replyMarkup)
		if err != nil {
			if errors.Is(err, ErrAuthFailed) {
				t.mgr.reportHealthError(telegramKind, cleanAuthError(err))
			}
			return OutboundReceipt{}, err
		}
		lastMsgID = mid
	}
	if e.ID != "" {
		t.dedup.markSent(nProbe, now)
	}
	return OutboundReceipt{
		Kind:       telegramKind,
		ChatID:     tc.ChatID,
		ExternalID: lastMsgID,
	}, nil
}

// SyncResolved implements OutboundIntegration, removing stale inline keyboard
// buttons from the Telegram message when an option card is resolved from Web UI
// or a text reply (best-effort, non-fatal).
func (t *TelegramAdapter) SyncResolved(ctx context.Context, receipt OutboundReceipt, _ string) error {
	if t == nil || t.mgr == nil || strings.TrimSpace(receipt.ExternalID) == "" {
		return nil
	}
	msgID, err := strconv.ParseInt(strings.TrimSpace(receipt.ExternalID), 10, 64)
	if err != nil || msgID <= 0 {
		return nil
	}
	snap := t.mgr.ConfigSnapshot(telegramKind)
	if !snap.Enabled || !t.IsConfigured(snap) {
		return nil
	}
	tc := parseTelegramConfig(snap.Config)
	token := strings.TrimSpace(snap.Secrets["bot_token"])
	chatID := firstNonEmpty(strings.TrimSpace(receipt.ChatID), tc.ChatID)
	proxyURL, err := t.effectiveProxyURL(tc, snap.Secrets)
	if err != nil {
		return nil
	}
	client, err := t.getHTTPClient(proxyURL, false)
	if err != nil {
		return nil
	}
	t.clearMessageReplyMarkup(ctx, client, token, chatID, msgID)
	return nil
}

// Test verifies the Bot Token via getMe and sends a harmless test message to
// the target chat_id (and optional message_thread_id) without polluting chat.
func (t *TelegramAdapter) Test(ctx context.Context, cfg IntegrationConfig) TestResult {
	start := t.now()
	tc, perr := parseTelegramConfigWithErr(cfg.Config)
	if perr != nil {
		return TestResult{OK: false, Message: perr.Error()}
	}
	token := strings.TrimSpace(cfg.Secrets["bot_token"])
	if token == "" {
		return TestResult{OK: false, Message: "请先填写 Telegram Bot Token"}
	}
	if strings.TrimSpace(tc.ChatID) == "" {
		return TestResult{OK: false, Message: "请先填写目标 Chat ID"}
	}
	if tc.Bidirectional && len(tc.AllowedUserIDs) == 0 {
		return TestResult{OK: false, Message: "双向对话模式请先填写允许的用户 ID（allowed_user_ids）"}
	}
	proxyURL, err := t.effectiveProxyURL(tc, cfg.Secrets)
	if err != nil {
		return TestResult{OK: false, Message: err.Error()}
	}
	client, err := t.getHTTPClient(proxyURL, false)
	if err != nil {
		return TestResult{OK: false, Message: err.Error()}
	}

	info, err := t.getMe(ctx, client, token)
	if err != nil {
		var tgErr *telegramHTTPError
		if errors.As(err, &tgErr) && tgErr.isAuthError() {
			return TestResult{OK: false, Message: "Bot Token 无效，请核对 @BotFather 生成的令牌"}
		}
		return TestResult{OK: false, Message: "连接 Telegram 失败：" + scrubTelegramSecrets(err.Error(), token)}
	}

	testPlain := "Telegram 通知通路正常。"
	if tc.Bidirectional {
		testPlain = "Telegram 双向对话与通知通路正常。"
	}
	testHTML := html.EscapeString(testPlain)
	if _, err := t.sendMessageWithRetry(ctx, client, token, tc, testHTML, testPlain); err != nil {
		msg := scrubTelegramSecrets(err.Error(), token)
		if strings.Contains(strings.ToLower(msg), "chat not found") || strings.Contains(strings.ToLower(msg), "bot was blocked") {
			msg += "（请确认已向机器人发送 /start 或已将机器人加入目标群组）"
		}
		return TestResult{OK: false, Message: "测试消息发送失败：" + msg}
	}

	t.mu.Lock()
	t.botID = info.ID
	t.botUsername = strings.TrimPrefix(strings.TrimSpace(info.Username), "@")
	t.botName = strings.TrimSpace(info.FirstName)
	t.mu.Unlock()

	lat := t.now().Sub(start).Milliseconds()
	botLabel := info.FirstName
	if info.Username != "" {
		botLabel = "@" + info.Username
	}
	return TestResult{
		OK:        true,
		LatencyMs: lat,
		Message:   fmt.Sprintf("已通过 %s 发送测试提醒（%dms）", botLabel, lat),
		Detail: map[string]any{
			"bot_username": info.Username,
			"bot_name":     info.FirstName,
			"chat_id":      tc.ChatID,
		},
	}
}

// CanSendNotices reports whether Telegram is enabled and configured for
// outbound notifications.
func (t *TelegramAdapter) CanSendNotices() bool {
	if t == nil || t.mgr == nil {
		return false
	}
	snap := t.mgr.ConfigSnapshot(telegramKind)
	return snap.Enabled && t.IsConfigured(snap)
}

// SendNotices formats, chunks, and delivers batched Collie notices to Telegram.
func (t *TelegramAdapter) SendNotices(ctx context.Context, ns []notice, _ string) error {
	if t == nil || t.mgr == nil || len(ns) == 0 {
		return nil
	}
	snap := t.mgr.ConfigSnapshot(telegramKind)
	if !snap.Enabled || !t.IsConfigured(snap) {
		return nil
	}
	tc := parseTelegramConfig(snap.Config)
	ns = filterNoticesForChannel(ns, telegramKind, tc.SyncHubMessages)
	if len(ns) == 0 {
		return nil
	}
	token := strings.TrimSpace(snap.Secrets["bot_token"])
	now := t.now()
	fresh := t.dedup.filter(ns, now)
	if len(fresh) == 0 {
		return nil
	}
	proxyURL, err := t.effectiveProxyURL(tc, snap.Secrets)
	if err != nil {
		return err
	}
	client, err := t.getHTTPClient(proxyURL, false)
	if err != nil {
		return err
	}

	chunks := formatTelegramNoticeChunks(fresh, telegramMaxMessageRunes)
	for i, ch := range chunks {
		if i > 0 && t.chunkSpacing > 0 {
			if err := t.sleep(ctx, t.chunkSpacing); err != nil {
				return err
			}
		}
		mid, err := t.sendMessageWithMarkupAndRetry(ctx, client, token, tc, ch.html, ch.plain, ch.replyMarkup)
		if err != nil {
			if errors.Is(err, ErrAuthFailed) {
				t.mgr.reportHealthError(telegramKind, cleanAuthError(err))
			}
			return err
		}
		if ch.replyMarkup != nil && ch.entryID != "" && mid != "" && t.mgr.db != nil {
			_ = saveIntegrationMessage(t.mgr.db, IntegrationMessage{
				EntryID:    ch.entryID,
				Kind:       telegramKind,
				ChatID:     tc.ChatID,
				ExternalID: mid,
				CreatedAt:  now.Unix(),
			})
		}
	}
	t.dedup.markSent(fresh, now)
	return nil
}

func sanitizeTelegramExternalLink(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return ""
	}
	return s
}

// splitTelegramTextByRunes divides text into chunks of at most maxRunes runes,
// preferring paragraph breaks, newlines, and whitespace boundaries.
func splitTelegramTextByRunes(text string, maxRunes int) []string {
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
