package collie

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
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
	wechatMaxMessageRunes        = 1800
	wechatMaxRetryAttempts       = 3
	wechatPollTimeout            = 45 * time.Second
	wechatSendTimeout            = 15 * time.Second
	wechatDefaultChunkSpacing    = 350 * time.Millisecond
	wechatMaxRespBytes           = 2 << 20
	wechatSessionExpiredCode     = -2
	wechatSessionTimeoutCode     = -14
	wechatMaxConsecutiveConflict = 3

	wechatSessionUnbound            = "unbound"
	wechatSessionAwaitingActivation = "awaiting_activation"
	wechatSessionActive             = "active"
	wechatSessionExpiringSoon       = "expiring_soon"
	wechatSessionExpired            = "expired"
)

// WeChatConfig holds non-sensitive settings for the Personal WeChat ClawBot
// (iLink Bot API) channel. Sensitive bot_token and context_token are stored
// exclusively in SecretStore (~/.collie/secrets.json, 0600) and never written
// to SQLite.
type WeChatConfig struct {
	BaseURL       string `json:"base_url,omitempty"`
	ILinkBotID    string `json:"ilink_bot_id,omitempty"`
	ILinkUserID   string `json:"ilink_user_id,omitempty"`
	AckOnActivate bool   `json:"ack_on_activate"`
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
		BaseURL:       wechatDefaultBaseURL,
		AckOnActivate: true,
	}
}

func parseWeChatConfig(raw json.RawMessage) WeChatConfig {
	cfg := defaultWeChatConfig()
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return cfg
	}
	var wire struct {
		BaseURL       *string `json:"base_url"`
		ILinkBotID    *string `json:"ilink_bot_id"`
		ILinkUserID   *string `json:"ilink_user_id"`
		AckOnActivate *bool   `json:"ack_on_activate"`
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

func validateWeChatBaseURL(raw string, allowHTTP bool) (string, error) {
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
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(allowHTTP && scheme == "http") {
		return "", errors.New("iLink Base URL 仅允许 https:// 地址")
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
	FromUserID   string         `json:"from_user_id"`
	ToUserID     string         `json:"to_user_id"`
	ContextToken string         `json:"context_token"`
	MessageType  int            `json:"message_type"`
	CreateTimeMs int64          `json:"create_time_ms"`
	ItemList     []ilinkMsgItem `json:"item_list"`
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

// WeChatAdapter implements Integration, IntegrationDescriptor, and
// NoticeIntegration for Personal WeChat ClawBot (iLink Bot API).
type WeChatAdapter struct {
	sp  *Super
	mgr *IntegrationManager

	mu    sync.RWMutex
	dedup *noticeDedupTracker

	// Overridable seams for deterministic unit tests.
	baseURLOverride string
	httpClient      *http.Client
	pollClient      *http.Client
	chunkSpacing    time.Duration
	retryBase       time.Duration
	pollIdleDelay   time.Duration
	nowFn           func() time.Time
	sleepFn         func(ctx context.Context, d time.Duration) error
}

func newWeChatAdapter(sp *Super, mgr *IntegrationManager) *WeChatAdapter {
	return &WeChatAdapter{
		sp:            sp,
		mgr:           mgr,
		dedup:         newNoticeDedupTracker(telegramDedupTTL, telegramDedupMaxEntries),
		chunkSpacing:  wechatDefaultChunkSpacing,
		retryBase:     500 * time.Millisecond,
		pollIdleDelay: 300 * time.Millisecond,
		nowFn:         time.Now,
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
		Subtitle:    "个人微信 AI 机器人（iLink 协议）· 扫码直绑",
		Description: "扫码绑定个人微信 ClawBot，将 Collie 待拍板、任务完成与异常提醒推送到个人微信；遵循 iLink 24h 会话窗口规则，凭据 0600 隔离保存。",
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
		"base_url":        wc.BaseURL,
		"ilink_bot_id":    maskIdentifier(wc.ILinkBotID),
		"ilink_user_id":   maskIdentifier(wc.ILinkUserID),
		"ack_on_activate": wc.AckOnActivate,
	}
}

func (w *WeChatAdapter) ValidateSave(raw json.RawMessage) (json.RawMessage, error) {
	wc := parseWeChatConfig(raw)
	var wire struct {
		ILinkBotID   *string `json:"ilink_bot_id"`
		ILinkUserID  *string `json:"ilink_user_id"`
		ClearBinding bool    `json:"clear_binding"`
	}
	_ = json.Unmarshal(raw, &wire)
	if wire.ClearBinding {
		wc.ILinkBotID = ""
		wc.ILinkUserID = ""
	} else if w.mgr != nil {
		// Preserve bound identifiers when updating non-binding options (e.g.
		// ack_on_activate) because SanitizeConfig only returns masked IDs to UI.
		prev := parseWeChatConfig(w.mgr.ConfigSnapshot(wechatKind).Config)
		if wire.ILinkBotID == nil {
			wc.ILinkBotID = prev.ILinkBotID
		}
		if wire.ILinkUserID == nil {
			wc.ILinkUserID = prev.ILinkUserID
		}
	}
	allowHTTP := strings.TrimSpace(w.baseURLOverride) != ""
	cleanBase, err := validateWeChatBaseURL(wc.BaseURL, allowHTTP)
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

func formatWeChatSessionDetail(s wechatSessionSnapshot) string {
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
			return fmt.Sprintf("已激活 · 24h 会话窗口剩余约 %d 小时", hrs)
		}
		return "已激活 · 可推送微信通知"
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
	out := map[string]any{
		"channel_type":          "notify",
		"bound":                 sess.Bound,
		"bot_id_masked":         maskIdentifier(wc.ILinkBotID),
		"user_id_masked":        maskIdentifier(wc.ILinkUserID),
		"session_state":         sess.State,
		"session_detail":        formatWeChatSessionDetail(sess),
		"context_token_set":     strings.TrimSpace(cfg.Secrets["context_token"]) != "",
		"context_remaining_sec": sess.RemainingSec,
		"context_expired":       sess.ContextExpired,
		"conflict_warning":      "请勿将同一微信 ClawBot 账号同时挂载在另一套 OpenClaw 实例上，否则并发长轮询会触发会话冲突（-14）。",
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

func (w *WeChatAdapter) effectiveBaseURL(wc WeChatConfig) string {
	if strings.TrimSpace(w.baseURLOverride) != "" {
		return strings.TrimRight(strings.TrimSpace(w.baseURLOverride), "/")
	}
	if strings.TrimSpace(wc.BaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(wc.BaseURL), "/")
	}
	return wechatDefaultBaseURL
}

func (w *WeChatAdapter) apiClient(forPoll bool) *http.Client {
	if forPoll {
		if w.pollClient != nil {
			return w.pollClient
		}
		return &http.Client{Timeout: wechatPollTimeout}
	}
	if w.httpClient != nil {
		return w.httpClient
	}
	return &http.Client{Timeout: wechatSendTimeout}
}

func (w *WeChatAdapter) postILinkJSON(ctx context.Context, forPoll bool, baseURL, path, botToken string, reqBody any, respOut any, extraSecrets ...string) error {
	b, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(baseURL, "/") + path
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
	if err != nil {
		return errors.New(scrubWeChatSecrets(err.Error(), append([]string{botToken}, extraSecrets...)...))
	}
	defer resp.Body.Close()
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

func (w *WeChatAdapter) sendTextMessage(ctx context.Context, baseURL, botToken, toUserID, contextToken, text string) error {
	req := ilinkSendMessageReq{
		Msg: ilinkSendMsgBody{
			FromUserID:   "",
			ToUserID:     toUserID,
			ClientID:     randomWeChatClientID(),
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
			return ctx.Err()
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
				return nil
			}
		}
		var apiErr *ilinkAPIError
		if errors.As(err, &apiErr) {
			if apiErr.isContextExpired() {
				w.markContextExpired()
				return apiErr
			}
			if apiErr.isSessionConflict() {
				w.recordConflict("sendmessage 返回 -14：检测到微信长连接会话冲突或失效，请检查是否与其它 OpenClaw 实例共用账号")
				return apiErr
			}
			if apiErr.isAuthError() {
				return fmt.Errorf("%w: 微信 ClawBot 凭据失效，请重新扫码绑定", ErrAuthFailed)
			}
			if !apiErr.isRetryable() {
				return apiErr
			}
		}
		lastErr = err
		if attempt+1 < wechatMaxRetryAttempts {
			wait := w.retryBase * time.Duration(1<<attempt)
			if serr := w.sleep(ctx, wait); serr != nil {
				return serr
			}
		}
	}
	return lastErr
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
	cur := parseWeChatCursor(w.mgr.Cursor(wechatKind))
	if !cur.ContextExpired {
		cur.ContextExpired = true
		w.saveCursor(cur)
	}
	w.mgr.reportHealth(wechatKind, HealthConnected, formatWeChatSessionDetail(wechatSessionSnapshot{
		Bound:          true,
		State:          wechatSessionExpired,
		ContextExpired: true,
	}))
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

// Run maintains the iLink getupdates long-polling loop so user messages
// automatically capture and renew context_token (keeping the 24h push window
// alive and reporting accurate activation/expiration health).
func (w *WeChatAdapter) Run(ctx context.Context, cfg IntegrationConfig, sink EventSink) error {
	wc := parseWeChatConfig(cfg.Config)
	botToken := strings.TrimSpace(cfg.Secrets["bot_token"])
	if botToken == "" || strings.TrimSpace(wc.ILinkUserID) == "" {
		return fmt.Errorf("%w: 尚未扫码绑定个人微信 ClawBot", ErrAuthFailed)
	}
	baseURL := w.effectiveBaseURL(wc)
	cur := parseWeChatCursor(cfg.Cursor)

	reportSessionHealth := func() {
		snap := cfg
		if w.mgr != nil {
			snap = w.mgr.ConfigSnapshot(wechatKind)
		}
		sess := w.evaluateSession(snap, w.now())
		sink.ReportHealth(HealthConnected, formatWeChatSessionDetail(sess))
	}

	reportSessionHealth()
	consecutiveConflicts := 0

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
					consecutiveConflicts++
					conflictMsg := "检测到微信长连接会话冲突或过期（-14）：请确认未与其它 OpenClaw 实例共用同一 ClawBot 账号，或重新扫码绑定"
					w.recordConflict(conflictMsg)
					if consecutiveConflicts >= wechatMaxConsecutiveConflict {
						return fmt.Errorf("%w: %s", ErrAuthFailed, conflictMsg)
					}
					return errors.New(conflictMsg)
				}
			}
			return err
		}
		consecutiveConflicts = 0

		cursorDirty := false
		if resp.GetUpdatesBuf != "" && resp.GetUpdatesBuf != cur.GetUpdatesBuf {
			cur.GetUpdatesBuf = resp.GetUpdatesBuf
			cursorDirty = true
		}

		// Track whether we should send a brief activation/renewal confirmation ACK.
		var latestToken string
		var latestText string
		for _, m := range resp.Msgs {
			from := strings.TrimSpace(m.FromUserID)
			if wc.ILinkUserID != "" && from != "" && from != wc.ILinkUserID {
				continue
			}
			if tok := strings.TrimSpace(m.ContextToken); tok != "" {
				latestToken = tok
				latestText = extractWeChatText(m)
			}
		}

		if latestToken != "" {
			prevSnap := cfg
			if w.mgr != nil {
				prevSnap = w.mgr.ConfigSnapshot(wechatKind)
			}
			prevSess := w.evaluateSession(prevSnap, w.now())

			if w.mgr != nil && w.mgr.secrets != nil {
				_ = w.mgr.secrets.Update(wechatKind, map[string]string{"context_token": latestToken})
			}
			now := w.now().UTC()
			cur.ContextUpdatedAt = now.Format(time.RFC3339)
			cur.ContextExpired = false
			cur.LastConflictMsg = ""
			cursorDirty = true
			w.saveCursor(cur)
			cursorDirty = false

			reportSessionHealth()

			needAck := wc.AckOnActivate && (prevSess.State == wechatSessionAwaitingActivation ||
				prevSess.State == wechatSessionExpired ||
				prevSess.State == wechatSessionExpiringSoon ||
				isWeChatKeepalivePing(latestText))
			if needAck {
				ackCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				ackText := "Collie 微信通知会话已激活/续期（有效窗口约 24 小时）。"
				_ = w.sendTextMessage(ackCtx, baseURL, botToken, wc.ILinkUserID, latestToken, ackText)
				cancel()
			}
		} else {
			// Refresh health even on quiet polls so 20h / 24h transitions surface promptly.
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
	baseURL := w.effectiveBaseURL(wc)
	testText := "Collie · 测试提醒：个人微信 ClawBot 通知通路正常。"
	if err := w.sendTextMessage(ctx, baseURL, botToken, wc.ILinkUserID, ctxTok, testText); err != nil {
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
				Message: "微信返回会话冲突或超时（-14）：请确认没有与其他 OpenClaw 实例共用同一 ClawBot 账号，或重新扫码绑定。",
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
func (w *WeChatAdapter) SendNotices(ctx context.Context, ns []notice, link string) error {
	if w == nil || w.mgr == nil || len(ns) == 0 {
		return nil
	}
	snap := w.mgr.ConfigSnapshot(wechatKind)
	if !snap.Enabled || !w.IsConfigured(snap) {
		return nil
	}
	now := w.now()
	sess := w.evaluateSession(snap, now)
	switch sess.State {
	case wechatSessionAwaitingActivation:
		w.mgr.reportHealth(wechatKind, HealthConnected, formatWeChatSessionDetail(sess))
		return errors.New("微信 ClawBot 尚未激活：请先在微信向机器人发送任意消息获取 context_token")
	case wechatSessionExpired:
		w.markContextExpired()
		return errors.New("微信 ClawBot 24h 会话窗口已过期：请先在微信向机器人发送任意消息续期")
	}

	fresh := w.dedup.filter(ns, now)
	if len(fresh) == 0 {
		return nil
	}
	wc := parseWeChatConfig(snap.Config)
	botToken := strings.TrimSpace(snap.Secrets["bot_token"])
	ctxTok := strings.TrimSpace(snap.Secrets["context_token"])
	baseURL := w.effectiveBaseURL(wc)

	chunks := formatWeChatNoticeChunks(fresh, link, wechatMaxMessageRunes)
	for i, text := range chunks {
		if i > 0 && w.chunkSpacing > 0 {
			if err := w.sleep(ctx, w.chunkSpacing); err != nil {
				return err
			}
		}
		if err := w.sendTextMessage(ctx, baseURL, botToken, wc.ILinkUserID, ctxTok, text); err != nil {
			if errors.Is(err, ErrAuthFailed) {
				w.mgr.reportHealthError(wechatKind, cleanAuthError(err))
			}
			return err
		}
	}
	w.dedup.markSent(fresh, now)
	return nil
}

// formatWeChatNoticeChunks builds concise plain-text notification chunks for
// WeChat iLink sendmessage.
func formatWeChatNoticeChunks(ns []notice, link string, maxRunes int) []string {
	if maxRunes < 200 {
		maxRunes = 200
	}
	cleanLink := sanitizeExternalLink(link)

	var blocks []string
	for _, n := range ns {
		var sb strings.Builder
		if n.re != nil {
			if ql := strings.TrimSpace(n.re.line()); ql != "" {
				sb.WriteString("↩ ")
				sb.WriteString(ql)
				sb.WriteString("\n")
			}
		}
		sb.WriteString(n.label())
		var tags []string
		if tp := cleanTopic(n.topic); tp != "" {
			tags = append(tags, "#"+tp)
		}
		if wl := strings.TrimSpace(n.workerLabel); wl != "" {
			tags = append(tags, wl)
		}
		if len(tags) > 0 {
			sb.WriteString(" [")
			sb.WriteString(strings.Join(tags, " · "))
			sb.WriteString("]")
		}
		if body := strings.TrimSpace(n.text); body != "" {
			sb.WriteString("：\n")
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
				sb.WriteString("\n可选：\n")
				sb.WriteString(strings.Join(opts, "\n"))
			}
		}
		blocks = append(blocks, splitTextByRunes(sb.String(), maxRunes-40)...)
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

	if cleanLink != "" && len(chunks) > 0 {
		suffix := "\n\n打开 Collie：" + cleanLink
		last := &chunks[len(chunks)-1]
		if utf8.RuneCountInString(*last)+utf8.RuneCountInString(suffix) <= maxRunes+120 {
			*last += suffix
		} else {
			chunks = append(chunks, "打开 Collie："+cleanLink)
		}
	}

	if len(chunks) > 1 {
		total := len(chunks)
		for i := range chunks {
			chunks[i] = fmt.Sprintf("(%d/%d)\n%s", i+1, total, chunks[i])
		}
	}
	return chunks
}
