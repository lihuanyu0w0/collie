package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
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
	telegramDedupTTL            = 5 * time.Minute
	telegramDedupMaxEntries     = 256
	telegramMaxRespBytes        = 1 << 20
)

var (
	telegramChatIDRe       = regexp.MustCompile(`^(?:-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,63})$`)
	telegramBotTokenPathRe = regexp.MustCompile(`/bot[^/\s]+/`)
	urlUserinfoRe          = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s@]+)@`)
)

// TelegramConfig holds non-sensitive settings for the Telegram Bot notification
// channel. BotToken (and optional authenticated ProxyURL with credentials) are
// strictly stored in SecretStore (~/.collie/secrets.json, 0600) and never
// persisted in SQLite.
type TelegramConfig struct {
	ChatID              string `json:"chat_id"`
	MessageThreadID     int64  `json:"message_thread_id,omitempty"`
	ProxyURL            string `json:"proxy_url,omitempty"`
	DisableNotification bool   `json:"disable_notification,omitempty"`
	DisableLinkPreview  bool   `json:"disable_link_preview"`
	BotUsername         string `json:"bot_username,omitempty"`
	BotName             string `json:"bot_name,omitempty"`
}

func defaultTelegramConfig() TelegramConfig {
	return TelegramConfig{
		DisableLinkPreview: true,
	}
}

func parseTelegramConfig(raw json.RawMessage) TelegramConfig {
	cfg := defaultTelegramConfig()
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return cfg
	}
	var wire struct {
		ChatID              *string         `json:"chat_id"`
		MessageThreadID     json.RawMessage `json:"message_thread_id"`
		ProxyURL            *string         `json:"proxy_url"`
		DisableNotification *bool           `json:"disable_notification"`
		DisableLinkPreview  *bool           `json:"disable_link_preview"`
		BotUsername         *string         `json:"bot_username"`
		BotName             *string         `json:"bot_name"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return cfg
	}
	if wire.ChatID != nil {
		cfg.ChatID = strings.TrimSpace(*wire.ChatID)
	}
	if len(bytes.TrimSpace(wire.MessageThreadID)) > 0 && string(bytes.TrimSpace(wire.MessageThreadID)) != "null" {
		var n int64
		if err := json.Unmarshal(wire.MessageThreadID, &n); err == nil && n > 0 {
			cfg.MessageThreadID = n
		} else {
			var s string
			if err := json.Unmarshal(wire.MessageThreadID, &s); err == nil {
				if parsed, perr := strconv.ParseInt(strings.TrimSpace(s), 10, 64); perr == nil && parsed > 0 {
					cfg.MessageThreadID = parsed
				}
			}
		}
	}
	if wire.ProxyURL != nil {
		cfg.ProxyURL = strings.TrimSpace(*wire.ProxyURL)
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
	return cfg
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

func maskProxyURLForDisplay(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return urlUserinfoRe.ReplaceAllString(s, "${1}***@")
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
	out = urlUserinfoRe.ReplaceAllString(out, "${1}***@")
	return out
}

// noticeDedupTracker prevents duplicate notice delivery by entryID within a
// bounded time window and entry count.
type noticeDedupTracker struct {
	mu      sync.Mutex
	ttl     time.Duration
	maxSize int
	seen    map[string]time.Time
	order   []string
}

func newNoticeDedupTracker(ttl time.Duration, maxSize int) *noticeDedupTracker {
	if ttl <= 0 {
		ttl = telegramDedupTTL
	}
	if maxSize <= 0 {
		maxSize = telegramDedupMaxEntries
	}
	return &noticeDedupTracker{
		ttl:     ttl,
		maxSize: maxSize,
		seen:    make(map[string]time.Time),
	}
}

func (d *noticeDedupTracker) filter(ns []notice, now time.Time) []notice {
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

func (d *noticeDedupTracker) markSent(ns []notice, now time.Time) {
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

func (d *noticeDedupTracker) pruneLocked(now time.Time) {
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

// TelegramAdapter implements Integration, IntegrationDescriptor, and
// NoticeIntegration for Telegram Bot outbound notifications.
type TelegramAdapter struct {
	sp  *Super
	mgr *IntegrationManager

	mu          sync.RWMutex
	botUsername string
	botName     string

	dedup *noticeDedupTracker

	// Overridable seams for deterministic unit tests.
	apiBaseURL   string
	httpClient   *http.Client
	chunkSpacing time.Duration
	healthPeriod time.Duration
	retryBase    time.Duration
	nowFn        func() time.Time
	sleepFn      func(ctx context.Context, d time.Duration) error
}

func newTelegramAdapter(sp *Super, mgr *IntegrationManager) *TelegramAdapter {
	return &TelegramAdapter{
		sp:           sp,
		mgr:          mgr,
		dedup:        newNoticeDedupTracker(telegramDedupTTL, telegramDedupMaxEntries),
		chunkSpacing: telegramDefaultChunkSpacing,
		healthPeriod: telegramDefaultHealthPeriod,
		retryBase:    500 * time.Millisecond,
		nowFn:        time.Now,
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
		Subtitle:    "Bot API 通知推送 · 支持单聊/群组/Topic 与代理",
		Description: "通过 Telegram Bot 推送待拍板、任务完成与异常提醒；原生遵循网页在线静默、始终推送与免打扰级别，凭据 0600 隔离保存。",
		Order:       12,
	}
}

func (t *TelegramAdapter) IsConfigured(cfg IntegrationConfig) bool {
	tc := parseTelegramConfig(cfg.Config)
	return strings.TrimSpace(tc.ChatID) != "" && strings.TrimSpace(cfg.Secrets["bot_token"]) != ""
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
	proxyDisplay := maskProxyURLForDisplay(tc.ProxyURL)
	proxySecretSet := proxyDisplay != "" && proxySecretMatchesHost(cfg.Secrets["proxy_url"], proxyDisplay)
	return map[string]any{
		"chat_id":              tc.ChatID,
		"message_thread_id":    tc.MessageThreadID,
		"proxy_url":            proxyDisplay,
		"proxy_secret_set":     proxySecretSet,
		"disable_notification": tc.DisableNotification,
		"disable_link_preview": tc.DisableLinkPreview,
		"bot_username":         botUser,
		"bot_name":             botName,
	}
}

func (t *TelegramAdapter) ValidateSave(raw json.RawMessage) (json.RawMessage, error) {
	tc := parseTelegramConfig(raw)
	// Allow clearing config completely (e.g. reset).
	if tc.ChatID != "" && !telegramChatIDRe.MatchString(tc.ChatID) {
		return nil, errors.New("Chat ID 格式无效，请填写数字 ID（如 123456789 / -1001234567890）或 @channel_name")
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
	return map[string]any{
		"channel_type": "notify",
		"bot_username": botUser,
		"bot_name":     botName,
	}
}

func (t *TelegramAdapter) baseURL() string {
	if strings.TrimSpace(t.apiBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(t.apiBaseURL), "/")
	}
	return telegramDefaultAPIBase
}

func proxySecretMatchesHost(secretRaw, cfgProxy string) bool {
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
		// Explicit empty proxy_url disables proxying even if an older secret exists.
		return "", nil
	}
	if secProxy := strings.TrimSpace(secrets["proxy_url"]); secProxy != "" && proxySecretMatchesHost(secProxy, cfgProxy) {
		return validateTelegramProxyURL(secProxy, true)
	}
	return validateTelegramProxyURL(cfgProxy, false)
}

func (t *TelegramAdapter) buildHTTPClient(proxyRaw string) (*http.Client, error) {
	if t.httpClient != nil && strings.TrimSpace(proxyRaw) == "" {
		return t.httpClient, nil
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if strings.TrimSpace(proxyRaw) != "" {
		u, err := url.Parse(strings.TrimSpace(proxyRaw))
		if err != nil {
			return nil, fmt.Errorf("代理地址解析失败：%w", err)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &http.Client{
		Transport: tr,
		Timeout:   20 * time.Second,
	}, nil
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

func (e *telegramHTTPError) isParseError() bool {
	return (e.statusCode == http.StatusBadRequest || e.errorCode == http.StatusBadRequest) &&
		strings.Contains(strings.ToLower(e.description), "can't parse entities")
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

func (t *TelegramAdapter) sendMessageWithRetry(ctx context.Context, client *http.Client, token string, tc TelegramConfig, htmlText, plainText string) error {
	useHTML := strings.TrimSpace(htmlText) != ""
	var lastErr error
	for attempt := 0; attempt < telegramMaxRetryAttempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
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
		if useHTML {
			body["text"] = htmlText
			body["parse_mode"] = "HTML"
		} else {
			body["text"] = plainText
		}
		_, err := t.callAPI(ctx, client, token, "sendMessage", body)
		if err == nil {
			return nil
		}
		var tgErr *telegramHTTPError
		if errors.As(err, &tgErr) {
			if tgErr.isParseError() && useHTML && strings.TrimSpace(plainText) != "" {
				// Immediate safe downgrade to plain text without counting against transient retries.
				useHTML = false
				continue
			}
			if tgErr.isAuthError() {
				return fmt.Errorf("%w: Telegram Bot Token 无效或已失效，请检查 @BotFather 令牌", ErrAuthFailed)
			}
			if !tgErr.isRetryable() {
				return tgErr
			}
			lastErr = tgErr
			wait := tgErr.retryAfter
			if wait <= 0 {
				wait = t.retryBase * time.Duration(1<<attempt)
			}
			if attempt+1 < telegramMaxRetryAttempts {
				if serr := t.sleep(ctx, wait); serr != nil {
					return serr
				}
			}
			continue
		}
		// Network / timeout error: retry with backoff.
		lastErr = err
		if attempt+1 < telegramMaxRetryAttempts {
			wait := t.retryBase * time.Duration(1<<attempt)
			if serr := t.sleep(ctx, wait); serr != nil {
				return serr
			}
		}
	}
	return lastErr
}

// Run verifies Telegram Bot Token via getMe and keeps periodic health checks alive.
func (t *TelegramAdapter) Run(ctx context.Context, cfg IntegrationConfig, sink EventSink) error {
	tc := parseTelegramConfig(cfg.Config)
	token := strings.TrimSpace(cfg.Secrets["bot_token"])
	if token == "" || strings.TrimSpace(tc.ChatID) == "" {
		return fmt.Errorf("%w: 请先填写 Telegram Bot Token 和 Chat ID", ErrAuthFailed)
	}
	proxyURL, err := t.effectiveProxyURL(tc, cfg.Secrets)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAuthFailed, err)
	}
	client, err := t.buildHTTPClient(proxyURL)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAuthFailed, err)
	}

	check := func() error {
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
		t.botUsername = strings.TrimPrefix(strings.TrimSpace(info.Username), "@")
		t.botName = strings.TrimSpace(info.FirstName)
		t.mu.Unlock()
		detail := "通知通路就绪"
		if info.Username != "" {
			detail = fmt.Sprintf("已连通 @%s · 通知通路就绪", info.Username)
		}
		sink.ReportHealth(HealthConnected, detail)
		return nil
	}

	if err := check(); err != nil {
		return err
	}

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
			if err := check(); err != nil {
				return err
			}
		}
	}
}

// Test verifies the Bot Token via getMe and sends a harmless test message to
// the target chat_id (and optional message_thread_id) without polluting chat.
func (t *TelegramAdapter) Test(ctx context.Context, cfg IntegrationConfig) TestResult {
	start := t.now()
	tc := parseTelegramConfig(cfg.Config)
	token := strings.TrimSpace(cfg.Secrets["bot_token"])
	if token == "" {
		return TestResult{OK: false, Message: "请先填写 Telegram Bot Token"}
	}
	if strings.TrimSpace(tc.ChatID) == "" {
		return TestResult{OK: false, Message: "请先填写目标 Chat ID"}
	}
	proxyURL, err := t.effectiveProxyURL(tc, cfg.Secrets)
	if err != nil {
		return TestResult{OK: false, Message: err.Error()}
	}
	client, err := t.buildHTTPClient(proxyURL)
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

	testHTML := "<b>Collie · 测试提醒</b>\nTelegram 通知通路正常。"
	testPlain := "Collie · 测试提醒：Telegram 通知通路正常。"
	if err := t.sendMessageWithRetry(ctx, client, token, tc, testHTML, testPlain); err != nil {
		msg := scrubTelegramSecrets(err.Error(), token)
		if strings.Contains(strings.ToLower(msg), "chat not found") || strings.Contains(strings.ToLower(msg), "bot was blocked") {
			msg += "（请确认已向机器人发送 /start 或已将机器人加入目标群组）"
		}
		return TestResult{OK: false, Message: "测试消息发送失败：" + msg}
	}

	t.mu.Lock()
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
func (t *TelegramAdapter) SendNotices(ctx context.Context, ns []notice, link string) error {
	if t == nil || t.mgr == nil || len(ns) == 0 {
		return nil
	}
	snap := t.mgr.ConfigSnapshot(telegramKind)
	if !snap.Enabled || !t.IsConfigured(snap) {
		return nil
	}
	tc := parseTelegramConfig(snap.Config)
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
	client, err := t.buildHTTPClient(proxyURL)
	if err != nil {
		return err
	}

	chunks := formatTelegramNoticeChunks(fresh, link, telegramMaxMessageRunes)
	for i, ch := range chunks {
		if i > 0 && t.chunkSpacing > 0 {
			if err := t.sleep(ctx, t.chunkSpacing); err != nil {
				return err
			}
		}
		if err := t.sendMessageWithRetry(ctx, client, token, tc, ch.html, ch.plain); err != nil {
			if errors.Is(err, ErrAuthFailed) {
				t.mgr.reportHealthError(telegramKind, cleanAuthError(err))
			}
			return err
		}
	}
	t.dedup.markSent(fresh, now)
	return nil
}

type telegramFormattedChunk struct {
	html  string
	plain string
}

type telegramNoticePiece struct {
	html  string
	plain string
}

// formatTelegramNoticeChunks formats notices into HTML and plain-text chunks
// strictly bounded by maxRunes, preserving valid balanced HTML tags in every
// chunk.
func formatTelegramNoticeChunks(ns []notice, link string, maxRunes int) []telegramFormattedChunk {
	if maxRunes < 200 {
		maxRunes = 200
	}
	cleanLink := sanitizeExternalLink(link)

	var pieces []telegramNoticePiece
	for _, n := range ns {
		pieces = append(pieces, splitSingleNoticeForTelegram(n, maxRunes-80)...)
	}
	if len(pieces) == 0 {
		return nil
	}

	var chunks []telegramFormattedChunk
	var curHTML, curPlain strings.Builder
	curRunes := 0

	flush := func() {
		if curRunes == 0 {
			return
		}
		chunks = append(chunks, telegramFormattedChunk{
			html:  curHTML.String(),
			plain: curPlain.String(),
		})
		curHTML.Reset()
		curPlain.Reset()
		curRunes = 0
	}

	for _, p := range pieces {
		pRunes := utf8.RuneCountInString(p.plain)
		sepRunes := 0
		if curRunes > 0 {
			sepRunes = 2
		}
		if curRunes > 0 && curRunes+sepRunes+pRunes > maxRunes {
			flush()
		}
		if curRunes > 0 {
			curHTML.WriteString("\n\n")
			curPlain.WriteString("\n\n")
			curRunes += 2
		}
		curHTML.WriteString(p.html)
		curPlain.WriteString(p.plain)
		curRunes += pRunes
	}
	flush()

	if cleanLink != "" && len(chunks) > 0 {
		last := &chunks[len(chunks)-1]
		linkPlain := "\n\n打开 Collie：" + cleanLink
		linkHTML := "\n\n<a href=\"" + html.EscapeString(cleanLink) + "\">打开 Collie</a>"
		if utf8.RuneCountInString(last.plain)+utf8.RuneCountInString(linkPlain) <= maxRunes+120 {
			last.plain += linkPlain
			last.html += linkHTML
		} else {
			chunks = append(chunks, telegramFormattedChunk{
				html:  "<a href=\"" + html.EscapeString(cleanLink) + "\">打开 Collie</a>",
				plain: "打开 Collie：" + cleanLink,
			})
		}
	}

	if len(chunks) > 1 {
		total := len(chunks)
		for i := range chunks {
			prefix := fmt.Sprintf("(%d/%d)\n", i+1, total)
			chunks[i].plain = prefix + chunks[i].plain
			chunks[i].html = "<i>" + html.EscapeString(fmt.Sprintf("(%d/%d)", i+1, total)) + "</i>\n" + chunks[i].html
		}
	}
	return chunks
}

func splitSingleNoticeForTelegram(n notice, maxBodyRunes int) []telegramNoticePiece {
	if maxBodyRunes < 120 {
		maxBodyRunes = 120
	}
	headerPlain := n.label()
	headerHTML := "<b>" + html.EscapeString(n.label()) + "</b>"
	var tags []string
	if tp := cleanTopic(n.topic); tp != "" {
		tags = append(tags, "#"+tp)
	}
	if wl := strings.TrimSpace(n.workerLabel); wl != "" {
		tags = append(tags, wl)
	}
	if len(tags) > 0 {
		tagText := strings.Join(tags, " · ")
		headerPlain += " [" + tagText + "]"
		headerHTML += " <code>" + html.EscapeString(tagText) + "</code>"
	}

	var quotePlain, quoteHTML string
	if n.re != nil {
		ql := strings.TrimSpace(n.re.line())
		if ql != "" {
			quotePlain = "↩ " + ql + "\n"
			quoteHTML = "↩ <i>" + html.EscapeString(ql) + "</i>\n"
		}
	}

	var optsPlain, optsHTML string
	if len(n.options) > 0 {
		cleanOpts := make([]string, 0, len(n.options))
		for i, o := range n.options {
			o = strings.TrimSpace(o)
			if o != "" {
				cleanOpts = append(cleanOpts, fmt.Sprintf("%d. %s", i+1, o))
			}
		}
		if len(cleanOpts) > 0 {
			optsPlain = "\n可选：\n" + strings.Join(cleanOpts, "\n")
			optsHTML = "\n<b>可选：</b>\n" + html.EscapeString(strings.Join(cleanOpts, "\n"))
		}
	}

	body := strings.TrimSpace(n.text)
	overhead := utf8.RuneCountInString(quotePlain) + utf8.RuneCountInString(headerPlain) + utf8.RuneCountInString(optsPlain) + 4
	bodyLimit := maxBodyRunes - overhead
	if bodyLimit < 120 {
		bodyLimit = 120
	}
	parts := splitTextByRunes(body, bodyLimit)
	if len(parts) == 0 {
		parts = []string{""}
	}
	out := make([]telegramNoticePiece, 0, len(parts))
	for i, part := range parts {
		var pHTML, pPlain strings.Builder
		if i == 0 {
			pHTML.WriteString(quoteHTML)
			pPlain.WriteString(quotePlain)
			pHTML.WriteString(headerHTML)
			pPlain.WriteString(headerPlain)
		} else {
			pHTML.WriteString("<b>" + html.EscapeString(n.label()+"（续）") + "</b>")
			pPlain.WriteString(n.label() + "（续）")
		}
		if part != "" {
			pHTML.WriteString("\n")
			pHTML.WriteString(html.EscapeString(part))
			pPlain.WriteString("\n")
			pPlain.WriteString(part)
		}
		if i == len(parts)-1 && optsPlain != "" {
			pHTML.WriteString(optsHTML)
			pPlain.WriteString(optsPlain)
		}
		out = append(out, telegramNoticePiece{
			html:  pHTML.String(),
			plain: pPlain.String(),
		})
	}
	return out
}

func sanitizeExternalLink(raw string) string {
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

// splitTextByRunes divides text into chunks of at most maxRunes runes,
// preferring paragraph breaks, newlines, and whitespace boundaries.
func splitTextByRunes(text string, maxRunes int) []string {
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
		// Prefer double-newline paragraph break.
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
